package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/netsec"
	"routehelm/internal/vault"
)

const (
	defaultCFSMMonitorVerifyTimeout = 25 * time.Second
	defaultCFSMMonitorPollInterval  = 2 * time.Second
	maxCFSMMonitorBodyBytes         = 2 << 20
)

// CFSMMonitorVerifyRequest configures real heartbeat verification against an upstream
// huilang-me/CF-Server-Monitor panel (GET /api/servers, fallback /api/server and /api/ws?subscribe=all).
type CFSMMonitorVerifyRequest struct {
	PanelURL     string        `json:"panelUrl"`
	APISecret    string        `json:"apiSecret,omitempty"`
	APISecretRef string        `json:"apiSecretRef,omitempty"`
	HostID       string        `json:"hostId,omitempty"`
	HostName     string        `json:"hostName,omitempty"`
	HostIP       string        `json:"hostIp,omitempty"`
	StartedAt    time.Time     `json:"startedAt,omitempty"`
	Timeout      time.Duration `json:"timeout,omitempty"`
	PollInterval time.Duration `json:"pollInterval,omitempty"`
	HTTPClient   *http.Client  `json:"-"`
}

// CFSMMonitorVerifyResult captures the live verification status of a cfsm-agent host on CF-Server-Monitor.
type CFSMMonitorVerifyResult struct {
	Online            bool     `json:"online"`
	MatchedBy         string   `json:"matchedBy,omitempty"` // "id" | "name" | "ip"
	HostID            string   `json:"hostId,omitempty"`
	HostName          string   `json:"hostName,omitempty"`
	LatencyMs         int64    `json:"latencyMs"`
	CPU               float64  `json:"cpu"`
	Mem               float64  `json:"mem"`
	ReportedAt        string   `json:"reportedAt,omitempty"`
	SourceEndpoint    string   `json:"sourceEndpoint,omitempty"` // "/api/servers" | "/api/server" | "/api/ws"
	TroubleshootHints []string `json:"troubleshootHints,omitempty"`
	Error             string   `json:"error,omitempty"`
}

// VerifyCFSMMonitorHeartbeat polls a real upstream CF-Server-Monitor panel until the target host
// reports a fresh online heartbeat (or Timeout expires). Plaintext API secrets are scrubbed from
// all errors and never logged.
func VerifyCFSMMonitorHeartbeat(ctx context.Context, v *vault.Vault, req CFSMMonitorVerifyRequest) (CFSMMonitorVerifyResult, error) {
	res := CFSMMonitorVerifyResult{
		HostID:   strings.TrimSpace(req.HostID),
		HostName: strings.TrimSpace(req.HostName),
	}

	rawPanel := strings.TrimSpace(req.PanelURL)
	if rawPanel == "" {
		res.Error = "CF-Server-Monitor panelUrl is required"
		return res, errors.New(res.Error)
	}
	cleanPanel, err := validateProbeURL(rawPanel)
	if err != nil {
		res.Error = err.Error()
		return res, err
	}
	baseURL := normalizeCFSMPanelBaseURL(cleanPanel)

	allowLoop := allowLoopbackCFSMForTest.Load() || allowLoopbackProbeHub()
	if _, err := netsec.ValidatePublicURL(baseURL+"/api/servers", allowLoop); err != nil {
		res.Error = err.Error()
		return res, err
	}

	secret := strings.TrimSpace(req.APISecret)
	if secret == "" && strings.TrimSpace(req.APISecretRef) != "" {
		if v == nil {
			res.Error = "vault unavailable to resolve CF-Server-Monitor apiSecretRef"
			return res, errors.New(res.Error)
		}
		ref := strings.TrimSpace(req.APISecretRef)
		if !vault.IsAnyVaultRef(ref) {
			res.Error = fmt.Sprintf("invalid apiSecretRef %q", ref)
			return res, errors.New(res.Error)
		}
		p, _, rerr := v.Resolve(ctx, ref)
		if rerr != nil {
			res.Error = scrubCFSMVerifyErr(v, rerr.Error(), "")
			return res, errors.New(res.Error)
		}
		secret = strings.TrimSpace(p.Secret)
	}
	defer func() { secret = "" }()

	if strings.TrimSpace(req.HostID) == "" && strings.TrimSpace(req.HostName) == "" && strings.TrimSpace(req.HostIP) == "" {
		res.Error = "at least one target identifier (hostId, hostName, or hostIp) is required"
		return res, errors.New(res.Error)
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultCFSMMonitorVerifyTimeout
	}
	pollInterval := req.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultCFSMMonitorPollInterval
	}

	hc := req.HTTPClient
	if hc == nil {
		hc = netsec.NewPooledSafeHTTPClient(10*time.Second, allowLoop, []string{"X-API-Secret", "X-App-Password"}, nil)
		defer hc.CloseIdleConnections()
	}

	startedAt := req.StartedAt
	pollStart := time.Now().UTC()
	deadline := time.Now().Add(timeout)

	var (
		lastErr       string
		adminJWT      string
		triedJWTLogin bool
		knownIDs      []string
	)
	defer func() {
		secret = ""
		adminJWT = ""
	}()
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			res.Error = scrubCFSMVerifyErr(v, ctx.Err().Error(), secret, adminJWT)
			res.TroubleshootHints = defaultCFSMTroubleshootHints(baseURL)
			return res, ctx.Err()
		}

		// 1. Primary upstream endpoint: GET <panel>/api/servers
		matched, statusCode, seenIDs, epErr := checkCFSMRestEndpoint(ctx, hc, baseURL+"/api/servers", "/api/servers", secret, adminJWT, req, startedAt, pollStart)
		if len(seenIDs) > 0 {
			knownIDs = seenIDs
		}
		if matched != nil {
			return *matched, nil
		}
		if statusCode == http.StatusUnauthorized && secret != "" && !triedJWTLogin {
			triedJWTLogin = true
			if jwtTok, lerr := loginCFSMAdminJWT(ctx, hc, baseURL, secret); lerr == nil && jwtTok != "" {
				adminJWT = jwtTok
				if m2, _, ids2, err2 := checkCFSMRestEndpoint(ctx, hc, baseURL+"/api/servers", "/api/servers", secret, adminJWT, req, startedAt, pollStart); m2 != nil {
					return *m2, nil
				} else {
					if len(ids2) > 0 {
						knownIDs = ids2
					}
					if err2 != nil {
						lastErr = scrubCFSMVerifyErr(v, err2.Error(), secret, adminJWT)
					}
				}
			}
		} else if epErr != nil {
			lastErr = scrubCFSMVerifyErr(v, epErr.Error(), secret, adminJWT)
		}

		// 1b. If we have an admin JWT, also check POST /admin/api {"action":"list"} (includes is_hidden & is_online).
		if adminJWT != "" {
			if mAdmin, idsAdmin, aerr := checkCFSMAdminListEndpoint(ctx, hc, baseURL, adminJWT, req, startedAt, pollStart); mAdmin != nil {
				return *mAdmin, nil
			} else {
				if len(idsAdmin) > 0 {
					knownIDs = idsAdmin
				}
				if aerr != nil && lastErr == "" {
					lastErr = scrubCFSMVerifyErr(v, aerr.Error(), secret, adminJWT)
				}
			}
		}

		// 2. Fallback REST endpoint: GET <panel>/api/server?id=<uuid> (upstream requires ?id=, legacy fallback bare /api/server)
		serverEndpoint := baseURL + "/api/server"
		if targetID := strings.TrimSpace(req.HostID); targetID != "" {
			serverEndpoint += "?id=" + url.QueryEscape(targetID)
		}
		if matched, _, _, epErr := checkCFSMRestEndpoint(ctx, hc, serverEndpoint, "/api/server", secret, adminJWT, req, startedAt, pollStart); matched != nil {
			return *matched, nil
		} else if epErr != nil && lastErr == "" {
			lastErr = scrubCFSMVerifyErr(v, epErr.Error(), secret, adminJWT)
		}

		// 3. Fallback WS stream snapshot: GET/WS <panel>/api/ws?subscribe=all (+ upstream subscribe message)
		if matched, wsErr := checkCFSMWSEndpoint(ctx, hc, baseURL, secret, adminJWT, knownIDs, req, startedAt, pollStart); matched != nil {
			return *matched, nil
		} else if wsErr != nil && lastErr == "" {
			lastErr = scrubCFSMVerifyErr(v, wsErr.Error(), secret, adminJWT)
		}

		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		wait := pollInterval
		if remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			res.Error = scrubCFSMVerifyErr(v, ctx.Err().Error(), secret, adminJWT)
			res.TroubleshootHints = defaultCFSMTroubleshootHints(baseURL)
			return res, ctx.Err()
		case <-timer.C:
		}
	}

	res.Online = false
	res.Error = lastErr
	if res.Error == "" {
		res.Error = fmt.Sprintf("no fresh heartbeat observed from CF-Server-Monitor within %s", timeout)
	}
	res.TroubleshootHints = defaultCFSMTroubleshootHints(baseURL)
	return res, nil
}

func normalizeCFSMPanelBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	for _, suf := range []string{"/update", "/api/servers", "/api/server", "/api/ws", "/api/report"} {
		if strings.HasSuffix(strings.ToLower(trimmed), suf) {
			trimmed = strings.TrimRight(trimmed[:len(trimmed)-len(suf)], "/")
		}
	}
	return trimmed
}

func checkCFSMRestEndpoint(
	ctx context.Context,
	hc *http.Client,
	endpointURL string,
	sourceName string,
	secret string,
	adminJWT string,
	req CFSMMonitorVerifyRequest,
	startedAt time.Time,
	pollStart time.Time,
) (*CFSMMonitorVerifyResult, int, []string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpointURL, nil)
	if err != nil {
		return nil, 0, nil, err
	}
	httpReq.Header.Set("Accept", "application/json")
	if adminJWT != "" {
		httpReq.Header.Set("Authorization", "Bearer "+adminJWT)
	} else if secret != "" {
		httpReq.Header.Set("Authorization", "Bearer "+secret)
		httpReq.Header.Set("X-API-Secret", secret)
		httpReq.Header.Set("X-App-Password", secret)
	}
	resp, err := hc.Do(httpReq)
	if err != nil {
		return nil, 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCFSMMonitorBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, nil, err
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusBadRequest {
		return nil, resp.StatusCode, nil, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, nil, fmt.Errorf("%s returned HTTP %d", sourceName, resp.StatusCode)
	}
	matched, seenIDs := matchCFSMMonitorPayloadWithIDs(body, sourceName, req, startedAt, pollStart)
	return matched, resp.StatusCode, seenIDs, nil
}

func loginCFSMAdminJWT(ctx context.Context, hc *http.Client, baseURL, secret string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bodyBytes, err := json.Marshal(map[string]any{
		"action":   "login",
		"username": "admin",
		"password": secret,
	})
	if err != nil {
		return "", err
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/admin/api", bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	resp, err := hc.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("/admin/api login returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	tok := firstCFSMString(parsed, "token", "jwt", "access_token")
	if tok == "" {
		return "", errors.New("admin login response missing token")
	}
	return tok, nil
}

func checkCFSMAdminListEndpoint(
	ctx context.Context,
	hc *http.Client,
	baseURL string,
	adminJWT string,
	req CFSMMonitorVerifyRequest,
	startedAt time.Time,
	pollStart time.Time,
) (*CFSMMonitorVerifyResult, []string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/admin/api", bytes.NewReader([]byte(`{"action":"list"}`)))
	if err != nil {
		return nil, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+adminJWT)
	resp, err := hc.Do(httpReq)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("/admin/api list returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCFSMMonitorBodyBytes))
	if err != nil {
		return nil, nil, err
	}
	matched, seenIDs := matchCFSMMonitorPayloadWithIDs(body, "/admin/api", req, startedAt, pollStart)
	return matched, seenIDs, nil
}

func checkCFSMWSEndpoint(
	ctx context.Context,
	hc *http.Client,
	baseURL string,
	secret string,
	adminJWT string,
	knownIDs []string,
	req CFSMMonitorVerifyRequest,
	startedAt time.Time,
	pollStart time.Time,
) (*CFSMMonitorVerifyResult, error) {
	subScope := "all"
	wsPath := "/api/ws?subscribe=all"
	if adminJWT != "" {
		wsPath += "&token=" + url.QueryEscape(adminJWT)
	}
	wsURL, err := HTTPToWSURL(baseURL + wsPath)
	if err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	hdr := http.Header{}
	if adminJWT != "" {
		hdr.Set("Authorization", "Bearer "+adminJWT)
	} else if secret != "" {
		hdr.Set("Authorization", "Bearer "+secret)
		hdr.Set("X-API-Secret", secret)
		hdr.Set("X-App-Password", secret)
	}
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: hdr,
	})
	if err != nil {
		return nil, nil
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxCFSMMonitorBodyBytes)

	// Upstream CF-Server-Monitor /api/ws?subscribe=all requires an explicit subscribe message
	// before pushing batchUpdate frames. Send best-effort so servers that push immediately also work.
	subMsg := map[string]any{"type": "subscribe", "scope": subScope}
	ids := knownIDs
	if len(ids) == 0 && strings.TrimSpace(req.HostID) != "" {
		ids = []string{strings.TrimSpace(req.HostID)}
	}
	if len(ids) > 0 {
		if len(ids) > 500 {
			ids = ids[:500]
		}
		subMsg["ids"] = ids
	}
	if b, merr := json.Marshal(subMsg); merr == nil {
		_ = conn.Write(dialCtx, websocket.MessageText, b)
	}

	// Read up to 6 initial WS frames (skipping hello/subscribed control frames) looking for a live heartbeat.
	for i := 0; i < 6; i++ {
		_, data, rerr := conn.Read(dialCtx)
		if rerr != nil {
			return nil, nil
		}
		if matched := matchCFSMMonitorPayload(data, "/api/ws", req, startedAt, pollStart); matched != nil {
			return matched, nil
		}
	}
	return nil, nil
}

func matchCFSMMonitorPayload(
	body []byte,
	sourceEndpoint string,
	req CFSMMonitorVerifyRequest,
	startedAt time.Time,
	pollStart time.Time,
) *CFSMMonitorVerifyResult {
	res, _ := matchCFSMMonitorPayloadWithIDs(body, sourceEndpoint, req, startedAt, pollStart)
	return res
}

func matchCFSMMonitorPayloadWithIDs(
	body []byte,
	sourceEndpoint string,
	req CFSMMonitorVerifyRequest,
	startedAt time.Time,
	pollStart time.Time,
) (*CFSMMonitorVerifyResult, []string) {
	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, nil
	}
	// Ignore pure WS control frames (hello / subscribed / pong).
	if m, ok := parsed.(map[string]any); ok {
		if typ := strings.ToLower(firstCFSMString(m, "type")); typ == "hello" || typ == "subscribed" || typ == "pong" || typ == "error" {
			return nil, nil
		}
	}
	servers := extractCFSMServerList(parsed)
	if len(servers) == 0 {
		return nil, nil
	}

	seenIDs := make([]string, 0, len(servers))
	seenSet := make(map[string]struct{}, len(servers))
	for _, item := range servers {
		if sid := firstCFSMString(item, "id", "server_id", "serverId"); sid != "" {
			if _, dup := seenSet[sid]; !dup {
				seenSet[sid] = struct{}{}
				seenIDs = append(seenIDs, sid)
			}
		}
	}

	wantID := strings.ToLower(strings.TrimSpace(req.HostID))
	wantName := strings.ToLower(strings.TrimSpace(req.HostName))
	wantIP := strings.ToLower(strings.TrimSpace(req.HostIP))

	for _, item := range servers {
		matchedBy := matchCFSMServerEntry(item, wantID, wantName, wantIP)
		if matchedBy == "" {
			continue
		}
		onlineFlag, hasOnlineFlag := extractCFSMOnlineFlag(item)
		var ts time.Time
		hasExplicitLastUpdated := false
		if rawLU, hasLU := item["last_updated"]; hasLU {
			// Upstream CF-Server-Monitor sets `timestamp` to row creation time and `last_updated`
			// to the latest metric heartbeat time (ms). Never fall back from an empty/zero
			// `last_updated` to creation `timestamp`, and never treat explicit `last_updated: 0`
			// as online even if a stale `is_online`/`online` boolean is present.
			hasExplicitLastUpdated = true
			ts = parseFlexibleCFSMTime(rawLU)
		} else {
			ts = extractNodeTimestamp(item)
			if ts.IsZero() {
				ts = extractCFSMNestedTimestamp(item)
			}
		}

		// Enforce freshness: if StartedAt is specified and server reports a timestamp,
		// reject stale pre-install timestamps so we never falsely report 探针在线.
		if hasOnlineFlag && !onlineFlag {
			continue
		}
		if hasExplicitLastUpdated && ts.IsZero() {
			continue
		}
		if !startedAt.IsZero() {
			if !ts.IsZero() {
				if ts.Before(startedAt.Add(-2 * time.Second)) {
					continue
				}
			} else if !hasOnlineFlag {
				continue
			}
		} else {
			if !ts.IsZero() && time.Since(ts) > 90*time.Second {
				continue
			}
			if ts.IsZero() && !hasOnlineFlag {
				continue
			}
		}

		reportedAt := ""
		if !ts.IsZero() {
			reportedAt = ts.UTC().Format(time.RFC3339)
		} else {
			reportedAt = time.Now().UTC().Format(time.RFC3339)
		}

		refStart := startedAt
		if refStart.IsZero() {
			refStart = pollStart
		}
		latMs := time.Since(refStart).Milliseconds()
		if latMs < 1 {
			latMs = 1
		}

		hostID := firstCFSMString(item, "id", "server_id", "serverId", "host_id", "hostId", "node_key", "nodeKey")
		if hostID == "" {
			hostID = strings.TrimSpace(req.HostID)
		}
		hostName := firstCFSMString(item, "name", "hostname", "host_name", "label")
		if hostName == "" {
			hostName = strings.TrimSpace(req.HostName)
		}
		cpuPct, memPct := extractCFSMMetrics(item)

		return &CFSMMonitorVerifyResult{
			Online:         true,
			MatchedBy:      matchedBy,
			HostID:         hostID,
			HostName:       hostName,
			LatencyMs:      latMs,
			CPU:            cpuPct,
			Mem:            memPct,
			ReportedAt:     reportedAt,
			SourceEndpoint: sourceEndpoint,
		}, seenIDs
	}
	return nil, seenIDs
}

func extractCFSMServerList(parsed any) []map[string]any {
	switch v := parsed.(type) {
	case []any:
		out := make([]map[string]any, 0, len(v))
		for _, el := range v {
			if m, ok := el.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case map[string]any:
		// Upstream CF-Server-Monitor WS batchUpdate frame:
		// {"type":"batchUpdate","ts":...,"updates":[{"serverId":"...","samples":[{"ts":...,"data":{...}}]}]}
		if strings.EqualFold(firstCFSMString(v, "type"), "batchUpdate") {
			if updates, ok := v["updates"].([]any); ok && len(updates) > 0 {
				return flattenCFSMReportUpdates(updates)
			}
		}
		for _, k := range []string{"servers", "nodes", "hosts", "items", "list", "result", "data"} {
			if sub, ok := v[k]; ok {
				if _, isArr := sub.([]any); isArr {
					list := extractCFSMServerList(sub)
					// Explicit array key found: even when empty (brand-new panel), NEVER fall through
					// to the generic map loop which would misclassify sysConfig/stats/regionStats as servers!
					if lru, hasLRU := v["latestReportUpdates"].([]any); hasLRU && len(lru) > 0 {
						if len(list) > 0 {
							return overlayCFSMLatestReportUpdates(list, lru)
						}
						return flattenCFSMReportUpdates(lru)
					}
					return list
				}
				if m, ok := sub.(map[string]any); ok {
					// Some CF-Server-Monitor WS/REST shapes return {"data": {"servers": [...]}} or {"data": {"host-a": {...}}}
					if nested := extractCFSMServerList(m); len(nested) > 0 {
						if lru, hasLRU := v["latestReportUpdates"].([]any); hasLRU && len(lru) > 0 {
							return overlayCFSMLatestReportUpdates(nested, lru)
						}
						return nested
					}
				}
			}
		}
		if lru, hasLRU := v["latestReportUpdates"].([]any); hasLRU && len(lru) > 0 {
			return flattenCFSMReportUpdates(lru)
		}
		// Single server object (e.g. WS single server push or /api/server?id=<uuid>)
		if firstCFSMString(v, "id", "server_id", "serverId", "name", "hostname", "ip", "ipv4") != "" {
			return []map[string]any{v}
		}
		// Map keyed by server ID: {"jp-01": {"name": ...}, ...}
		out := make([]map[string]any, 0, len(v))
		for key, val := range v {
			if m, ok := val.(map[string]any); ok {
				cp := make(map[string]any, len(m)+1)
				for mk, mv := range m {
					cp[mk] = mv
				}
				if _, hasID := cp["id"]; !hasID {
					cp["id"] = key
				}
				out = append(out, cp)
			}
		}
		return out
	default:
		return nil
	}
}

func flattenCFSMReportUpdates(updates []any) []map[string]any {
	out := make([]map[string]any, 0, len(updates))
	for _, raw := range updates {
		u, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		sid := firstCFSMString(u, "serverId", "server_id", "id")
		if sid == "" {
			continue
		}
		entry := map[string]any{"id": sid}
		bestTs := parseFlexibleCFSMTime(firstNonNil(u["reportTs"], u["report_ts"], u["ts"]))
		var latestData map[string]any
		if samples, ok := u["samples"].([]any); ok {
			for _, sr := range samples {
				sm, ok := sr.(map[string]any)
				if !ok {
					continue
				}
				st := parseFlexibleCFSMTime(sm["ts"])
				if !st.IsZero() && (bestTs.IsZero() || st.After(bestTs)) {
					bestTs = st
				}
				if dm, ok := sm["data"].(map[string]any); ok {
					latestData = dm
				} else if dm, ok := sm["metrics"].(map[string]any); ok {
					latestData = dm
				}
			}
		}
		for dk, dv := range latestData {
			entry[dk] = dv
		}
		if !bestTs.IsZero() {
			entry["last_updated"] = float64(bestTs.UnixMilli())
		}
		out = append(out, entry)
	}
	return out
}

func overlayCFSMLatestReportUpdates(servers []map[string]any, updates []any) []map[string]any {
	byID := make(map[string]map[string]any, len(updates))
	for _, u := range flattenCFSMReportUpdates(updates) {
		if sid := strings.ToLower(firstCFSMString(u, "id")); sid != "" {
			byID[sid] = u
		}
	}
	if len(byID) == 0 {
		return servers
	}
	out := make([]map[string]any, 0, len(servers))
	for _, srv := range servers {
		sid := strings.ToLower(firstCFSMString(srv, "id", "server_id", "serverId"))
		upd, ok := byID[sid]
		if !ok {
			out = append(out, srv)
			continue
		}
		cp := make(map[string]any, len(srv)+len(upd))
		for k, val := range srv {
			cp[k] = val
		}
		srvTs := extractNodeTimestamp(srv)
		updTs := extractNodeTimestamp(upd)
		if !updTs.IsZero() && (srvTs.IsZero() || updTs.After(srvTs)) {
			for k, val := range upd {
				if k == "id" {
					continue
				}
				cp[k] = val
			}
		}
		out = append(out, cp)
	}
	return out
}

func matchCFSMServerEntry(m map[string]any, wantID, wantName, wantIP string) string {
	if wantID != "" {
		for _, k := range []string{"id", "server_id", "serverId", "host_id", "hostId", "node_key", "nodeKey"} {
			if strings.EqualFold(firstCFSMString(m, k), wantID) {
				return "id"
			}
		}
	}
	if wantName != "" {
		for _, k := range []string{"name", "hostname", "host_name", "label"} {
			if strings.EqualFold(firstCFSMString(m, k), wantName) {
				return "name"
			}
		}
	}
	if wantIP != "" {
		for _, k := range []string{"ip", "ipv4", "ipv6", "public_ip", "publicIp", "host", "address"} {
			if strings.EqualFold(firstCFSMString(m, k), wantIP) {
				return "ip"
			}
		}
		if hostObj, ok := m["host"].(map[string]any); ok {
			for _, k := range []string{"ip", "ipv4", "ipv6"} {
				if strings.EqualFold(firstCFSMString(hostObj, k), wantIP) {
					return "ip"
				}
			}
		}
	}
	return ""
}

func extractCFSMOnlineFlag(m map[string]any) (bool, bool) {
	for _, k := range []string{"online", "is_online", "isOnline", "alive", "connected"} {
		if raw, ok := m[k]; ok {
			switch b := raw.(type) {
			case bool:
				return b, true
			case float64:
				return b != 0, true
			case string:
				low := strings.ToLower(strings.TrimSpace(b))
				if low == "true" || low == "1" || low == "online" {
					return true, true
				}
				if low == "false" || low == "0" || low == "offline" {
					return false, true
				}
			}
		}
	}
	if st := strings.ToLower(firstCFSMString(m, "status", "state")); st != "" {
		if st == "online" || st == "up" || st == "active" {
			return true, true
		}
		if st == "offline" || st == "down" || st == "dead" {
			return false, true
		}
	}
	return false, false
}

func extractCFSMNestedTimestamp(m map[string]any) time.Time {
	for _, subKey := range []string{"state", "status", "metrics", "report", "last_report"} {
		if sub, ok := m[subKey].(map[string]any); ok {
			if ts := extractNodeTimestamp(sub); !ts.IsZero() {
				return ts
			}
		}
	}
	for _, k := range []string{"last_updated", "lastUpdated", "reportTs", "report_ts", "last_active", "lastActive", "reported_at", "reportedAt", "ts", "time"} {
		if raw, ok := m[k]; ok {
			if ts := parseFlexibleCFSMTime(raw); !ts.IsZero() {
				return ts
			}
		}
	}
	return time.Time{}
}

func parseFlexibleCFSMTime(raw any) time.Time {
	switch tv := raw.(type) {
	case string:
		s := strings.TrimSpace(tv)
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
			if parsed, err := time.Parse(layout, s); err == nil {
				return parsed
			}
		}
		if iv, err := strconv.ParseInt(s, 10, 64); err == nil {
			if iv > 1e12 {
				return time.UnixMilli(iv).UTC()
			}
			if iv > 1e9 {
				return time.Unix(iv, 0).UTC()
			}
		}
	case float64:
		iv := int64(tv)
		if iv > 1e12 {
			return time.UnixMilli(iv).UTC()
		}
		if iv > 1e9 {
			return time.Unix(iv, 0).UTC()
		}
	}
	return time.Time{}
}

func extractCFSMMetrics(m map[string]any) (cpuPct, memPct float64) {
	lookupSources := []map[string]any{m}
	for _, k := range []string{"state", "status", "metrics", "system"} {
		if sub, ok := m[k].(map[string]any); ok {
			lookupSources = append(lookupSources, sub)
		}
	}
	for _, src := range lookupSources {
		if cpuPct == 0 {
			for _, k := range []string{"cpu", "cpuPct", "cpu_pct", "cpu_usage", "cpuUsage"} {
				if f, ok := cfsmFloat(src[k]); ok && f >= 0 {
					cpuPct = math.Round(f*10) / 10
					break
				}
			}
		}
		if memPct == 0 {
			for _, k := range []string{"mem", "memPct", "mem_pct", "memory_usage", "memUsage", "mem_percent"} {
				if f, ok := cfsmFloat(src[k]); ok && f >= 0 && f <= 100 {
					memPct = math.Round(f*10) / 10
					break
				}
			}
			if memPct == 0 {
				used, okU := cfsmFloat(firstNonNil(src["ram_used"], src["ramUsed"], src["mem_used"], src["memUsed"], src["memUsedMb"], src["memory_used"]))
				total, okT := cfsmFloat(firstNonNil(src["ram_total"], src["ramTotal"], src["mem_total"], src["memTotal"], src["memTotalMb"], src["memory_total"]))
				if okU && okT && total > 0 {
					memPct = math.Round((used*100.0/total)*10) / 10
				}
			}
		}
	}
	return cpuPct, memPct
}

func firstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

func cfsmFloat(v any) (float64, bool) {
	switch tv := v.(type) {
	case float64:
		return tv, true
	case int:
		return float64(tv), true
	case int64:
		return float64(tv), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(tv), "%"), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func firstCFSMString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if raw, ok := m[k]; ok && raw != nil {
			switch s := raw.(type) {
			case string:
				if t := strings.TrimSpace(s); t != "" {
					return t
				}
			case float64:
				return strconv.FormatInt(int64(s), 10)
			}
		}
	}
	return ""
}

func scrubCFSMVerifyErr(v *vault.Vault, msg string, extras ...string) string {
	out := msg
	var scrubExtras []string
	for _, s := range extras {
		if len(s) >= 4 {
			out = strings.ReplaceAll(out, s, vault.RedactedPlaceholder)
			out = strings.ReplaceAll(out, url.QueryEscape(s), vault.RedactedPlaceholder)
			scrubExtras = append(scrubExtras, s)
		}
	}
	if v != nil {
		return v.ScrubText(out, scrubExtras...)
	}
	var nilV *vault.Vault
	return nilV.ScrubText(out, scrubExtras...)
}

func defaultCFSMTroubleshootHints(baseURL string) []string {
	return []string{
		fmt.Sprintf("确认目标主机可正常访问 CF-Server-Monitor 上报地址 (%s/update) 的 HTTPS 出站与 DNS 解析", baseURL),
		"确认目标主机防火墙 / 安全组未拦截 443 出站连接",
		"确认 CF-Server-Monitor 的 API_SECRET 与安装探针时传入的密钥一致",
		"确认 cfsm-agent 服务（systemd / systemd --user / OpenRC / procd）已启动且系统时间已 NTP 同步",
	}
}
