package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	defaultDelayTestURL   = "https://www.gstatic.com/generate_204"
	defaultDelayTimeoutMs = 5000
	defaultLogBufferCap   = 400
	defaultClosedConnCap  = 100
)

// GenerateClashSecret creates a cryptographically random 32-byte hex secret (64 hex chars).
func GenerateClashSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate clash secret: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// ClashConfig is the subset of /configs returned by sing-box Clash API.
type ClashConfig struct {
	Mode      string   `json:"mode"`
	ModeList  []string `json:"mode-list"`
	MixedPort int      `json:"mixed-port"`
	AllowLAN  bool     `json:"allow-lan"`
	LogLevel  string   `json:"log-level"`
}

// ClashClientOptions configures a ClashClient instance.
type ClashClientOptions struct {
	BaseURL        string
	Secret         string
	ScrubFunc      func(string) string
	LogCapacity    int
	ClosedCapacity int
	HTTPTimeout    time.Duration
}

// ClashClient communicates with a local sing-box Clash API controller using
// Bearer authentication over a direct (non-proxied) loopback transport.
type ClashClient struct {
	baseURL      string
	baseHostPort string
	secret       string
	httpClient   *http.Client
	wsClient     *http.Client

	scrubMu   sync.RWMutex
	scrubFunc func(string) string

	logBuf *logRingBuffer

	connMu       sync.Mutex
	lastActive   map[string]ProxyConnectionDTO
	lastPollAt   time.Time
	closedBuf    []ProxyConnectionDTO
	closedCap    int
	windowHidden atomic.Bool
}

// NewClashClient constructs an authenticated Clash API client.
func NewClashClient(opts ClashClientOptions) *ClashClient {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base != "" && !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + base
	}
	baseHostPort := ""
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		baseHostPort = u.Host
	}
	logCap := opts.LogCapacity
	if logCap <= 0 {
		logCap = defaultLogBufferCap
	}
	closedCap := opts.ClosedCapacity
	if closedCap <= 0 {
		closedCap = defaultClosedConnCap
	}
	timeout := opts.HTTPTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	// Direct loopback transport that strictly bypasses any OS/environment proxy.
	newDirectTransport := func() *http.Transport {
		return &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:        16,
			IdleConnTimeout:     60 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second,
		}
	}

	return &ClashClient{
		baseURL:      base,
		baseHostPort: baseHostPort,
		secret:       opts.Secret,
		httpClient:   &http.Client{Transport: newDirectTransport(), Timeout: timeout},
		wsClient:     &http.Client{Transport: newDirectTransport()},
		scrubFunc:    opts.ScrubFunc,
		logBuf:       newLogRingBuffer(logCap),
		lastActive:   make(map[string]ProxyConnectionDTO),
		closedCap:    closedCap,
	}
}

// SetScrubFunc updates the secret-scrubbing function applied to all stored/streamed logs.
func (c *ClashClient) SetScrubFunc(fn func(string) string) {
	c.scrubMu.Lock()
	c.scrubFunc = fn
	c.scrubMu.Unlock()
}

func (c *ClashClient) scrub(s string) string {
	c.scrubMu.RLock()
	fn := c.scrubFunc
	c.scrubMu.RUnlock()
	out := s
	if c.secret != "" {
		out = strings.ReplaceAll(out, c.secret, "[REDACTED]")
	}
	if c.baseURL != "" {
		out = strings.ReplaceAll(out, c.baseURL, "[REDACTED]")
	}
	if c.baseHostPort != "" {
		out = strings.ReplaceAll(out, c.baseHostPort, "[REDACTED]")
	}
	if fn != nil {
		out = fn(out)
	}
	return out
}

// SetWindowHidden switches tray silent energy-saving mode.
func (c *ClashClient) SetWindowHidden(hidden bool) {
	c.windowHidden.Store(hidden)
}

// WindowHidden reports whether tray silent mode is active.
func (c *ClashClient) WindowHidden() bool {
	return c.windowHidden.Load()
}

// AppendLog scrubs and appends a log entry to the bounded ring buffer, returning the scrubbed entry.
func (c *ClashClient) AppendLog(level, payload string) ProxyLogEntry {
	entry := ProxyLogEntry{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Level:     normalizeLogLevel(level),
		Payload:   c.scrub(payload),
	}
	c.logBuf.Append(entry)
	return entry
}

// Logs returns up to limit most recent log entries (all if limit <= 0).
func (c *ClashClient) Logs(limit int) []ProxyLogEntry {
	return c.logBuf.List(limit)
}

// ClearLogs empties the bounded log ring buffer.
func (c *ClashClient) ClearLogs() {
	c.logBuf.Clear()
}

// GetConfigs fetches GET /configs.
func (c *ClashClient) GetConfigs(ctx context.Context) (ClashConfig, error) {
	var cfg ClashConfig
	if err := c.doJSON(ctx, http.MethodGet, "/configs", nil, &cfg); err != nil {
		return ClashConfig{}, err
	}
	return cfg, nil
}

// PatchMode hot-switches routing mode via PATCH /configs, preserving canonical casing.
func (c *ClashClient) PatchMode(ctx context.Context, mode string) error {
	validMode, err := ValidateMode(mode)
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPatch, "/configs", map[string]string{"mode": validMode}, nil)
}

type clashProxyRaw struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Now     string   `json:"now"`
	All     []string `json:"all"`
	History []struct {
		Time  string `json:"time"`
		Delay int    `json:"delay"`
	} `json:"history"`
}

type clashProxiesResp struct {
	Proxies map[string]clashProxyRaw `json:"proxies"`
}

// GetProxies fetches GET /proxies and builds sorted ProxyGroupDTO records.
func (c *ClashClient) GetProxies(ctx context.Context) ([]ProxyGroupDTO, error) {
	var resp clashProxiesResp
	if err := c.doJSON(ctx, http.MethodGet, "/proxies", nil, &resp); err != nil {
		return nil, err
	}

	groups := make([]ProxyGroupDTO, 0)
	for name, raw := range resp.Proxies {
		if len(raw.All) == 0 {
			continue
		}
		gName := raw.Name
		if gName == "" {
			gName = name
		}
		// Real sing-box 1.12+/1.14+ always synthesizes a virtual "GLOBAL" Fallback entry in GET /proxies
		// even when the config defines zero selector/urltest groups.
		if strings.EqualFold(gName, "GLOBAL") && strings.EqualFold(strings.TrimSpace(raw.Type), "Fallback") {
			continue
		}
		nodes := make([]ProxyGroupNodeDTO, 0, len(raw.All))
		for _, memberName := range raw.All {
			member := resp.Proxies[memberName]
			delay := 0
			if len(member.History) > 0 {
				delay = member.History[len(member.History)-1].Delay
			}
			mType := member.Type
			if mType == "" {
				mType = "Unknown"
			}
			nodes = append(nodes, ProxyGroupNodeDTO{
				Name:    memberName,
				Type:    mType,
				DelayMs: delay,
			})
		}
		allCopy := make([]string, len(raw.All))
		copy(allCopy, raw.All)
		groups = append(groups, ProxyGroupDTO{
			Name:  gName,
			Type:  raw.Type,
			Now:   raw.Now,
			All:   allCopy,
			Nodes: nodes,
		})
	}

	sort.Slice(groups, func(i, j int) bool {
		gi, gj := groups[i].Name, groups[j].Name
		if gi == "GLOBAL" && gj != "GLOBAL" {
			return false
		}
		if gj == "GLOBAL" && gi != "GLOBAL" {
			return true
		}
		return strings.ToLower(gi) < strings.ToLower(gj)
	})
	return groups, nil
}

func isProxyGroupType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "selector", "urltest", "url-test", "fallback", "loadbalance", "load-balance":
		return true
	default:
		return false
	}
}

// SelectOutbound switches the selected outbound node of a selector group via PUT /proxies/{group}.
func (c *ClashClient) SelectOutbound(ctx context.Context, group, node string) error {
	group = strings.TrimSpace(group)
	node = strings.TrimSpace(node)
	if group == "" || node == "" {
		return fmt.Errorf("group and node are required")
	}
	path := "/proxies/" + url.PathEscape(group)
	return c.doJSON(ctx, http.MethodPut, path, map[string]string{"name": node}, nil)
}

// TestNodeDelay measures RTT to testURL through the given proxy node via GET /proxies/{node}/delay.
func (c *ClashClient) TestNodeDelay(ctx context.Context, node, testURL string, timeoutMs int) (int, error) {
	node = strings.TrimSpace(node)
	if node == "" {
		return 0, fmt.Errorf("node name is required")
	}
	if strings.TrimSpace(testURL) == "" {
		testURL = defaultDelayTestURL
	}
	if timeoutMs <= 0 {
		timeoutMs = defaultDelayTimeoutMs
	}
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", strconv.Itoa(timeoutMs))
	path := "/proxies/" + url.PathEscape(node) + "/delay?" + q.Encode()

	var resp struct {
		Delay int `json:"delay"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return 0, err
	}
	return resp.Delay, nil
}

// TestGroupDelay measures RTT for all members in a proxy group via GET /group/{group}/delay,
// falling back to bounded concurrent per-node delay tests if the group endpoint is unavailable.
func (c *ClashClient) TestGroupDelay(ctx context.Context, group, testURL string, timeoutMs int) (map[string]int, error) {
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, fmt.Errorf("group name is required")
	}
	if strings.TrimSpace(testURL) == "" {
		testURL = defaultDelayTestURL
	}
	if timeoutMs <= 0 {
		timeoutMs = defaultDelayTimeoutMs
	}
	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", strconv.Itoa(timeoutMs))
	path := "/group/" + url.PathEscape(group) + "/delay?" + q.Encode()

	var delays map[string]int
	err := c.doJSON(ctx, http.MethodGet, path, nil, &delays)
	if err == nil {
		return delays, nil
	}

	var statusErr *clashHTTPStatusError
	if !errors.As(err, &statusErr) || (statusErr.StatusCode != http.StatusNotFound && statusErr.StatusCode != http.StatusMethodNotAllowed) {
		return nil, err
	}

	// Fallback: inspect group members and test each node concurrently.
	groups, gerr := c.GetProxies(ctx)
	if gerr != nil {
		return nil, gerr
	}
	var members []string
	for _, g := range groups {
		if g.Name == group {
			members = g.All
			break
		}
	}
	out := make(map[string]int, len(members))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, m := range members {
		wg.Add(1)
		go func(nodeName string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if d, derr := c.TestNodeDelay(ctx, nodeName, testURL, timeoutMs); derr == nil {
				mu.Lock()
				out[nodeName] = d
				mu.Unlock()
			}
		}(m)
	}
	wg.Wait()
	return out, nil
}

type clashConnectionsResp struct {
	DownloadTotal int64 `json:"downloadTotal"`
	UploadTotal   int64 `json:"uploadTotal"`
	Connections   []struct {
		ID          string   `json:"id"`
		Upload      int64    `json:"upload"`
		Download    int64    `json:"download"`
		Start       string   `json:"start"`
		Chains      []string `json:"chains"`
		Rule        string   `json:"rule"`
		RulePayload string   `json:"rulePayload"`
		Metadata    struct {
			Network         string `json:"network"`
			Type            string `json:"type"`
			SourceIP        string `json:"sourceIP"`
			SourcePort      string `json:"sourcePort"`
			Inbound         string `json:"inbound"`
			InboundName     string `json:"inboundName"`
			InboundType     string `json:"inboundType"`
			Host            string `json:"host"`
			DestinationIP   string `json:"destinationIP"`
			DestinationPort string `json:"destinationPort"`
			Process         string `json:"process"`
			ProcessPath     string `json:"processPath"`
		} `json:"metadata"`
	} `json:"connections"`
}

func resolveConnectionInbound(metaType, metaInbound, metaInboundName, metaInboundType string) (inbound, inboundType string) {
	inbound = strings.TrimSpace(metaInbound)
	if inbound == "" {
		inbound = strings.TrimSpace(metaInboundName)
	}
	inboundType = strings.TrimSpace(metaInboundType)
	rawType := strings.TrimSpace(metaType)
	if left, right, hasSlash := strings.Cut(rawType, "/"); hasSlash {
		if inboundType == "" {
			inboundType = strings.TrimSpace(left)
		}
		if inbound == "" {
			inbound = strings.TrimSpace(right)
		}
	}
	if inboundType == "" {
		inboundType = rawType
	}
	return inbound, inboundType
}

func formatConnectionSource(sourceIP, sourcePort string) string {
	ip := strings.TrimSpace(sourceIP)
	port := strings.TrimSpace(sourcePort)
	if ip == "" {
		return ""
	}
	if port != "" {
		return net.JoinHostPort(ip, port)
	}
	return ip
}

// GetConnections fetches GET /connections, computes per-connection upload/download rates
// across consecutive polls, and merges active connections with the bounded closed-connections
// ring buffer (last 100 closed connections) with ClosedAt stamped on close transitions.
func (c *ClashClient) GetConnections(ctx context.Context) (ConnectionsSnapshotDTO, error) {
	var resp clashConnectionsResp
	if err := c.doJSON(ctx, http.MethodGet, "/connections", nil, &resp); err != nil {
		return ConnectionsSnapshotDTO{}, err
	}

	now := time.Now().UTC()
	active := make([]ProxyConnectionDTO, 0, len(resp.Connections))
	for _, item := range resp.Connections {
		host := strings.TrimSpace(item.Metadata.Host)
		if host == "" {
			host = strings.TrimSpace(item.Metadata.DestinationIP)
		}
		chains := make([]string, len(item.Chains))
		copy(chains, item.Chains)
		inbound, inboundType := resolveConnectionInbound(
			item.Metadata.Type,
			item.Metadata.Inbound,
			item.Metadata.InboundName,
			item.Metadata.InboundType,
		)
		outbound := ""
		if len(chains) > 0 {
			outbound = chains[0]
		}
		dto := ProxyConnectionDTO{
			ID:              item.ID,
			Host:            host,
			DestinationIP:   item.Metadata.DestinationIP,
			DestinationPort: item.Metadata.DestinationPort,
			Network:         item.Metadata.Network,
			Type:            item.Metadata.Type,
			Inbound:         inbound,
			InboundType:     inboundType,
			Outbound:        outbound,
			Source:          formatConnectionSource(item.Metadata.SourceIP, item.Metadata.SourcePort),
			Process:         item.Metadata.Process,
			ProcessPath:     item.Metadata.ProcessPath,
			Rule:            item.Rule,
			RulePayload:     item.RulePayload,
			Chains:          chains,
			UploadBytes:     item.Upload,
			DownloadBytes:   item.Download,
			Start:           item.Start,
			Closed:          false,
		}
		active = append(active, dto)
	}

	active, closed := c.reconcileConnectionsLocked(active, now)
	return ConnectionsSnapshotDTO{
		UploadTotal:   resp.UploadTotal,
		DownloadTotal: resp.DownloadTotal,
		Active:        active,
		Closed:        closed,
	}, nil
}

func (c *ClashClient) reconcileConnectionsLocked(active []ProxyConnectionDTO, now time.Time) ([]ProxyConnectionDTO, []ProxyConnectionDTO) {
	c.connMu.Lock()
	defer c.connMu.Unlock()

	elapsedSec := 0.0
	if !c.lastPollAt.IsZero() {
		elapsedSec = now.Sub(c.lastPollAt).Seconds()
	}

	curMap := make(map[string]ProxyConnectionDTO, len(active))
	for i := range active {
		dto := active[i]
		if dto.ID != "" {
			if prev, ok := c.lastActive[dto.ID]; ok && elapsedSec > 0 {
				upDelta := dto.UploadBytes - prev.UploadBytes
				if upDelta < 0 {
					upDelta = 0
				}
				downDelta := dto.DownloadBytes - prev.DownloadBytes
				if downDelta < 0 {
					downDelta = 0
				}
				dto.UpRateBps = int64(math.Round(float64(upDelta) / elapsedSec))
				dto.DownRateBps = int64(math.Round(float64(downDelta) / elapsedSec))
			}
			active[i] = dto
			curMap[dto.ID] = dto
		}
	}

	closedAt := now.Format(time.RFC3339)
	var newlyClosed []ProxyConnectionDTO
	for id, prev := range c.lastActive {
		if _, stillActive := curMap[id]; !stillActive {
			prev.Closed = true
			prev.ClosedAt = closedAt
			prev.UpRateBps = 0
			prev.DownRateBps = 0
			newlyClosed = append(newlyClosed, prev)
		}
	}
	if len(newlyClosed) > 0 {
		// Deterministic order by Start desc then ID for stable tests/UI.
		sort.Slice(newlyClosed, func(i, j int) bool {
			if newlyClosed[i].Start != newlyClosed[j].Start {
				return newlyClosed[i].Start > newlyClosed[j].Start
			}
			return newlyClosed[i].ID < newlyClosed[j].ID
		})
		// Prepend newest closed connections and cap at c.closedCap.
		combined := make([]ProxyConnectionDTO, 0, len(newlyClosed)+len(c.closedBuf))
		combined = append(combined, newlyClosed...)
		combined = append(combined, c.closedBuf...)
		if len(combined) > c.closedCap {
			combined = combined[:c.closedCap]
		}
		c.closedBuf = combined
	}
	c.lastActive = curMap
	c.lastPollAt = now

	out := make([]ProxyConnectionDTO, len(c.closedBuf))
	copy(out, c.closedBuf)
	return active, out
}

// CloseConnection closes a single connection via DELETE /connections/{id}.
func (c *ClashClient) CloseConnection(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("connection id is required")
	}
	return c.doJSON(ctx, http.MethodDelete, "/connections/"+url.PathEscape(id), nil, nil)
}

// CloseAllConnections closes all active connections via DELETE /connections.
func (c *ClashClient) CloseAllConnections(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodDelete, "/connections", nil, nil)
}

type clashRulesResp struct {
	Rules []struct {
		Type    string `json:"type"`
		Payload string `json:"payload"`
		Proxy   string `json:"proxy"`
	} `json:"rules"`
}

// GetRules fetches GET /rules.
func (c *ClashClient) GetRules(ctx context.Context) ([]ProxyRuleDTO, error) {
	var resp clashRulesResp
	if err := c.doJSON(ctx, http.MethodGet, "/rules", nil, &resp); err != nil {
		return nil, err
	}
	rules := make([]ProxyRuleDTO, 0, len(resp.Rules))
	for i, r := range resp.Rules {
		rules = append(rules, ProxyRuleDTO{
			Index:   i,
			Type:    r.Type,
			Payload: r.Payload,
			Proxy:   r.Proxy,
		})
	}
	return rules, nil
}

// StreamTraffic streams /traffic (WebSocket or HTTP NDJSON fallback).
func (c *ClashClient) StreamTraffic(ctx context.Context, onTick func(upBps, downBps int64)) error {
	return c.streamJSONLines(ctx, "/traffic", func(line []byte) {
		var msg struct {
			Up   int64 `json:"up"`
			Down int64 `json:"down"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			return
		}
		if onTick != nil {
			onTick(msg.Up, msg.Down)
		}
	})
}

// StreamMemory streams /memory (WebSocket or HTTP NDJSON fallback).
func (c *ClashClient) StreamMemory(ctx context.Context, onTick func(inuseBytes int64)) error {
	return c.streamJSONLines(ctx, "/memory", func(line []byte) {
		var msg struct {
			Inuse int64 `json:"inuse"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			return
		}
		if onTick != nil {
			onTick(msg.Inuse)
		}
	})
}

// StreamLogs streams /logs?level=<level> (WebSocket or HTTP NDJSON fallback),
// scrubbing every payload via ScrubFunc and storing it in the bounded ring buffer.
func (c *ClashClient) StreamLogs(ctx context.Context, level string, onLog func(ProxyLogEntry)) error {
	if strings.TrimSpace(level) == "" {
		level = "info"
	}
	path := "/logs?level=" + url.QueryEscape(level)
	return c.streamJSONLines(ctx, path, func(line []byte) {
		var msg struct {
			Type    string `json:"type"`
			Payload string `json:"payload"`
		}
		if err := json.Unmarshal(line, &msg); err != nil {
			return
		}
		entry := c.AppendLog(msg.Type, msg.Payload)
		if onLog != nil {
			onLog(entry)
		}
	})
}

// streamJSONLines tries WebSocket first and falls back transparently to HTTP NDJSON streaming
// if the endpoint serves chunked JSON lines instead of a WebSocket upgrade.
func (c *ClashClient) streamJSONLines(ctx context.Context, path string, onLine func([]byte)) error {
	wsURL, err := toWebSocketURL(c.baseURL + path)
	if err != nil {
		return err
	}
	headers := http.Header{}
	if c.secret != "" {
		headers.Set("Authorization", "Bearer "+c.secret)
	}

	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: c.wsClient,
		HTTPHeader: headers,
	})
	if err == nil {
		defer func() { _ = conn.CloseNow() }()
		conn.SetReadLimit(1 << 20)
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return rerr
			}
			for _, part := range bytes.Split(data, []byte("\n")) {
				trimmed := bytes.TrimSpace(part)
				if len(trimmed) > 0 {
					onLine(trimmed)
				}
			}
		}
	}

	// Ensure any failed WebSocket upgrade response body is drained and closed so connections aren't leaked.
	statusCode := 0
	if resp != nil {
		statusCode = resp.StatusCode
		if resp.Body != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
	}

	// If server rejected WebSocket upgrade with HTTP 200 (chunked NDJSON) or upgrade not supported,
	// fall back to streaming HTTP GET.
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return &clashHTTPStatusError{StatusCode: statusCode, Path: path}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	return c.streamHTTPNDJSON(ctx, path, onLine)
}

func (c *ClashClient) streamHTTPNDJSON(ctx context.Context, path string, onLine func([]byte)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.wsClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &clashHTTPStatusError{StatusCode: resp.StatusCode, Path: path, Body: strings.TrimSpace(string(body))}
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) > 0 {
			onLine(line)
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return nil
}

type clashHTTPStatusError struct {
	StatusCode int
	Path       string
	Body       string
}

func (e *clashHTTPStatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("clash api %s returned HTTP %d: %s", e.Path, e.StatusCode, e.Body)
	}
	return fmt.Sprintf("clash api %s returned HTTP %d", e.Path, e.StatusCode)
}

func (c *ClashClient) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &clashHTTPStatusError{
			StatusCode: resp.StatusCode,
			Path:       path,
			Body:       strings.TrimSpace(string(rawErr)),
		}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

func toWebSocketURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	return u.String(), nil
}

func normalizeLogLevel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "trace":
		return "TRACE"
	case "debug":
		return "DEBUG"
	case "warn", "warning":
		return "WARN"
	case "error", "fatal", "panic":
		return "ERROR"
	default:
		return "INFO"
	}
}

// logRingBuffer is a thread-safe bounded FIFO ring buffer for ProxyLogEntry.
type logRingBuffer struct {
	mu      sync.RWMutex
	entries []ProxyLogEntry
	cap     int
	head    int
	count   int
}

func newLogRingBuffer(capacity int) *logRingBuffer {
	if capacity <= 0 {
		capacity = defaultLogBufferCap
	}
	return &logRingBuffer{
		entries: make([]ProxyLogEntry, capacity),
		cap:     capacity,
	}
}

func (b *logRingBuffer) Append(entry ProxyLogEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.count < b.cap {
		idx := (b.head + b.count) % b.cap
		b.entries[idx] = entry
		b.count++
		return
	}
	b.entries[b.head] = entry
	b.head = (b.head + 1) % b.cap
}

func (b *logRingBuffer) List(limit int) []ProxyLogEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.count == 0 {
		return []ProxyLogEntry{}
	}
	n := b.count
	startOffset := 0
	if limit > 0 && limit < n {
		startOffset = n - limit
		n = limit
	}
	out := make([]ProxyLogEntry, n)
	for i := 0; i < n; i++ {
		idx := (b.head + startOffset + i) % b.cap
		out[i] = b.entries[idx]
	}
	return out
}

func (b *logRingBuffer) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.head = 0
	b.count = 0
	for i := range b.entries {
		b.entries[i] = ProxyLogEntry{}
	}
}
