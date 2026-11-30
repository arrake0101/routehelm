package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/netsec"
	"routehelm/internal/vault"
)

const (
	defaultMagpieEndpoint     = config.DefaultMagpieEndpoint
	legacyMagpieEndpoint4190  = "http://127.0.0.1:4190/v1"
	legacyMagpieEndpoint11435 = "http://127.0.0.1:11435/v1"

	magpieProbeTimeout  = 1800 * time.Millisecond
	magpieDialTimeout   = 1200 * time.Millisecond
	maxGatewayFileBytes = 64 * 1024
	maxModelsRespBytes  = 4 * 1024 * 1024
)

// ProbeMagpie probes local Magpie endpoints in priority order.
// When ROUTEHELM_MAGPIE_URL is set, only that URL is probed so isolated test fixtures never collide.
func ProbeMagpie(ctx context.Context, cfg config.Settings) MagpieStatus {
	return probeMagpieWithVault(ctx, cfg, nil)
}

func probeMagpieWithVault(ctx context.Context, cfg config.Settings, v *vault.Vault) MagpieStatus {
	candidates := magpieProbeCandidates(cfg)
	if len(candidates) == 0 {
		return MagpieStatus{Detected: false, Endpoint: defaultMagpieEndpoint}
	}

	tr := newLoopbackDirectTransport(magpieDialTimeout)
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Timeout:   magpieProbeTimeout,
		Transport: tr,
	}

	resolveBearer := func(endpoint string) string {
		return resolveMagpieProbeBearer(ctx, cfg, v, endpoint)
	}
	scrub := func(s string) string {
		if v != nil {
			return v.ScrubText(s)
		}
		return s
	}

	if len(candidates) == 1 {
		st, ok := probeSingleMagpie(ctx, client, candidates[0], resolveBearer(candidates[0]))
		st.Error = scrub(st.Error)
		if ok {
			return st
		}
		return MagpieStatus{
			Detected: false,
			Endpoint: candidates[0],
			Error:    st.Error,
		}
	}

	type probeResult struct {
		idx int
		st  MagpieStatus
		ok  bool
	}

	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan probeResult, len(candidates))
	var wg sync.WaitGroup
	for i, base := range candidates {
		wg.Add(1)
		go func(idx int, endpoint string) {
			defer wg.Done()
			st, ok := probeSingleMagpie(probeCtx, client, endpoint, resolveBearer(endpoint))
			ch <- probeResult{idx: idx, st: st, ok: ok}
		}(i, base)
	}

	done := make([]bool, len(candidates))
	results := make([]probeResult, len(candidates))
	received := 0

	for received < len(candidates) {
		r := <-ch
		received++
		done[r.idx] = true
		results[r.idx] = r

		// Select the highest-priority candidate that succeeded once all higher-priority probes have settled.
		for j := 0; j < len(candidates); j++ {
			if !done[j] {
				break
			}
			if results[j].ok {
				cancel()
				wg.Wait()
				st := results[j].st
				st.Error = scrub(st.Error)
				return st
			}
		}
	}

	wg.Wait()
	var firstErr string
	for _, r := range results {
		if r.st.Error != "" {
			firstErr = scrub(r.st.Error)
			break
		}
	}
	return MagpieStatus{
		Detected: false,
		Endpoint: candidates[0],
		Error:    firstErr,
	}
}

func resolveMagpieProbeBearer(ctx context.Context, cfg config.Settings, v *vault.Vault, candidate string) string {
	if v == nil {
		return ""
	}
	providers := sortedMagpieProviders(cfg)
	for _, p := range providers {
		ref := strings.TrimSpace(p.cfg.SecretRef)
		if ref == "" {
			continue
		}
		ep := normalizeOpenAIBase(p.cfg.Endpoint)
		envEP := normalizeOpenAIBase(strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")))
		// Send the configured Vault secret ONLY to its exact configured endpoint (or explicit env override),
		// never blindly to arbitrary discovered local loopback ports.
		if ep == candidate || (envEP != "" && envEP == candidate) {
			payload, _, err := v.Resolve(ctx, ref)
			if err == nil && payload.Secret != "" {
				return payload.Secret
			}
		}
	}
	return ""
}

func sortedMagpieProviders(cfg config.Settings) []providerCandidate {
	var list []providerCandidate
	for id, p := range cfg.Agent.Providers {
		if p.Kind == "magpie" {
			list = append(list, providerCandidate{id: id, cfg: p})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].cfg.Priority != list[j].cfg.Priority {
			return list[i].cfg.Priority < list[j].cfg.Priority
		}
		return list[i].id < list[j].id
	})
	return list
}

func magpieProbeCandidates(cfg config.Settings) []string {
	if env := strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")); env != "" {
		return []string{normalizeOpenAIBase(env)}
	}
	seen := make(map[string]bool)
	var out []string
	add := func(u string) {
		n := normalizeOpenAIBase(u)
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}

	var customCfg []string
	var defaultCfg []string
	var legacyCfg []string
	for _, item := range sortedMagpieProviders(cfg) {
		ep := strings.TrimSpace(item.cfg.Endpoint)
		if ep == "" {
			continue
		}
		switch {
		case isLegacyMagpieEndpoint(ep):
			legacyCfg = append(legacyCfg, ep)
		case isDefaultOrLegacyMagpieEndpoint(ep):
			defaultCfg = append(defaultCfg, ep)
		default:
			customCfg = append(customCfg, ep)
		}
	}

	// 1. User's explicit custom Magpie endpoint (non-default port or remote host).
	for _, ep := range customCfg {
		add(ep)
	}
	// 2. Magpie's own environment variables.
	for _, envKey := range []string{"MAGPIE_ADDR", "MAGPIE_URL"} {
		if raw := strings.TrimSpace(os.Getenv(envKey)); raw != "" {
			if norm := normalizeMagpieAddr(raw, false); norm != "" {
				add(norm)
			}
		}
	}
	// 3. Active local Magpie gateway.json discovery (supports custom/dynamic ports & Scoop installs).
	for _, ep := range discoverMagpieGatewayEndpoints() {
		add(ep)
	}
	// 4. Configured default endpoint (e.g. localhost:3425) + official Magpie default port 3425.
	for _, ep := range defaultCfg {
		add(ep)
	}
	add(defaultMagpieEndpoint)
	// 5. Legacy fallback endpoints preserved for backwards compatibility.
	for _, ep := range legacyCfg {
		add(ep)
	}
	add(legacyMagpieEndpoint4190)
	add(legacyMagpieEndpoint11435)
	return out
}

func discoverMagpieGatewayEndpoints() []string {
	paths := magpieGatewayFilePaths()
	seen := make(map[string]bool)
	var out []string
	for _, path := range paths {
		ep := readGatewayEndpoint(path)
		if ep != "" && !seen[ep] {
			seen[ep] = true
			out = append(out, ep)
		}
	}
	return out
}

func magpieGatewayFilePaths() []string {
	seen := make(map[string]bool)
	var out []string
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		cleaned := filepath.Clean(p)
		key := strings.ToLower(cleaned)
		if !seen[key] {
			seen[key] = true
			out = append(out, cleaned)
		}
	}

	// 1. Explicit Magpie data directory env vars.
	for _, envKey := range []string{"MAGPIE_DATA_DIR", "MAGPIE_HOME"} {
		if dir := strings.TrimSpace(os.Getenv(envKey)); dir != "" {
			addPath(filepath.Join(dir, "gateway.json"))
			addPath(filepath.Join(dir, "data", "gateway.json"))
		}
	}

	// 2. Standard OS config/home directories (macOS, Linux, Windows).
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		addPath(filepath.Join(cfgDir, "magpie", "gateway.json"))
		addPath(filepath.Join(cfgDir, "magpie-ai", "gateway.json"))
	}
	home, _ := os.UserHomeDir()
	if strings.TrimSpace(home) != "" {
		addPath(filepath.Join(home, ".config", "magpie", "gateway.json"))
		addPath(filepath.Join(home, ".magpie", "gateway.json"))
	}
	if xdgCfg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdgCfg != "" {
		addPath(filepath.Join(xdgCfg, "magpie", "gateway.json"))
	}
	if xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdgData != "" {
		addPath(filepath.Join(xdgData, "magpie", "gateway.json"))
	}

	// 3. Windows AppData / LocalAppData / Scoop portable installations.
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		addPath(filepath.Join(appData, "magpie", "gateway.json"))
		addPath(filepath.Join(appData, "magpie-ai", "gateway.json"))
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		addPath(filepath.Join(localAppData, "magpie", "gateway.json"))
		addPath(filepath.Join(localAppData, "magpie", "data", "gateway.json"))
		addPath(filepath.Join(localAppData, "magpie-ai", "gateway.json"))
		addPath(filepath.Join(localAppData, "magpie-ai", "data", "gateway.json"))
	}
	var scoopRoots []string
	for _, envKey := range []string{"SCOOP", "SCOOP_GLOBAL"} {
		if r := strings.TrimSpace(os.Getenv(envKey)); r != "" {
			scoopRoots = append(scoopRoots, r)
		}
	}
	if strings.TrimSpace(home) != "" {
		scoopRoots = append(scoopRoots, filepath.Join(home, "scoop"))
	}
	for _, root := range scoopRoots {
		for _, appName := range []string{"magpie-ai", "magpie-ai-latest", "magpie"} {
			addPath(filepath.Join(root, "persist", appName, "data", "gateway.json"))
			addPath(filepath.Join(root, "apps", appName, "current", "data", "gateway.json"))
		}
	}

	// 4. Portable magpie binary discovered via PATH.
	if binPath, err := exec.LookPath("magpie"); err == nil && strings.TrimSpace(binPath) != "" {
		binDir := filepath.Dir(binPath)
		addPath(filepath.Join(binDir, "data", "gateway.json"))
		addPath(filepath.Join(binDir, "gateway.json"))
		if resolved, err := filepath.EvalSymlinks(binPath); err == nil && resolved != "" {
			resDir := filepath.Dir(resolved)
			addPath(filepath.Join(resDir, "data", "gateway.json"))
			addPath(filepath.Join(resDir, "gateway.json"))
		}
	}

	return out
}

type magpieGatewayFile struct {
	Addr string `json:"addr"`
	URL  string `json:"url"`
	Port int    `json:"port"`
}

func readGatewayEndpoint(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	var gw magpieGatewayFile
	if err := json.NewDecoder(io.LimitReader(f, maxGatewayFileBytes)).Decode(&gw); err != nil {
		return ""
	}
	if addr := strings.TrimSpace(gw.Addr); addr != "" {
		if norm := normalizeMagpieAddr(addr, true); norm != "" {
			return norm
		}
	}
	if rawURL := strings.TrimSpace(gw.URL); rawURL != "" {
		if norm := normalizeMagpieAddr(rawURL, true); norm != "" {
			return norm
		}
	}
	if gw.Port > 0 && gw.Port <= 65535 {
		return normalizeMagpieAddr(fmt.Sprintf("127.0.0.1:%d", gw.Port), true)
	}
	return ""
}

func normalizeMagpieAddr(raw string, requireLoopback bool) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	if !strings.Contains(s, "://") {
		if strings.HasPrefix(s, ":") {
			s = "http://127.0.0.1" + s
		} else {
			s = "http://" + s
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	host := u.Hostname()
	port := u.Port()
	switch host {
	case "", "0.0.0.0", "::":
		if port != "" {
			u.Host = net.JoinHostPort("127.0.0.1", port)
		} else {
			u.Host = "127.0.0.1"
		}
	default:
		if requireLoopback && !isLoopbackHost(host) {
			return ""
		}
	}
	u.RawQuery = ""
	u.Fragment = ""
	return normalizeOpenAIBase(u.String())
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if h == "" {
		return false
	}
	if strings.EqualFold(h, "localhost") || strings.HasSuffix(strings.ToLower(h), ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

func loopbackBypassProxy(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && isLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}
	return netsec.ResolveDesktopProxy(req)
}

func newLoopbackDirectTransport(dialTimeout time.Duration) *http.Transport {
	var tr *http.Transport
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = dt.Clone()
	} else {
		tr = &http.Transport{}
	}
	if dialTimeout > 0 {
		dialer := &net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}
		tr.DialContext = dialer.DialContext
	}
	tr.Proxy = loopbackBypassProxy
	return tr
}

func isLegacyMagpieEndpoint(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !isLoopbackHost(u.Hostname()) {
		return false
	}
	switch u.Port() {
	case "4190", "11435":
		p := strings.TrimRight(u.Path, "/")
		return p == "" || p == "/v1"
	default:
		return false
	}
}

func isDefaultOrLegacyMagpieEndpoint(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	if isLegacyMagpieEndpoint(s) {
		return true
	}
	u, err := url.Parse(s)
	if err != nil || !isLoopbackHost(u.Hostname()) {
		return false
	}
	if u.Port() == "3425" {
		p := strings.TrimRight(u.Path, "/")
		return p == "" || p == "/v1"
	}
	return false
}

func normalizeOpenAIBase(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return ""
	}
	if !strings.HasSuffix(u, "/v1") {
		u += "/v1"
	}
	return u
}

func probeSingleMagpie(ctx context.Context, client *http.Client, v1Endpoint, bearerToken string) (MagpieStatus, bool) {
	baseRoot := strings.TrimSuffix(v1Endpoint, "/v1")
	start := time.Now()

	doGet := func(target string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if bearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+bearerToken)
		}
		return client.Do(req)
	}

	// 1. Try GET /v1/models (supported by real Magpie and OpenAI-compatible fixtures).
	resp, err := doGet(v1Endpoint + "/models")
	if err != nil {
		// Short-circuit immediately on dial/transport error instead of burning extra timeouts on a dead port.
		return MagpieStatus{Endpoint: v1Endpoint, Error: err.Error()}, false
	}
	modelsStatus := resp.Status
	if resp.StatusCode == http.StatusOK {
		var parsed struct {
			Object string `json:"object"`
			Data   []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		decErr := json.NewDecoder(io.LimitReader(resp.Body, maxModelsRespBytes)).Decode(&parsed)
		_ = resp.Body.Close()
		if decErr == nil && (parsed.Data != nil || parsed.Object == "list") {
			seenModels := make(map[string]bool, len(parsed.Data))
			models := make([]string, 0, len(parsed.Data))
			for _, m := range parsed.Data {
				id := strings.TrimSpace(m.ID)
				if id != "" && !seenModels[id] {
					seenModels[id] = true
					models = append(models, id)
				}
			}
			if len(models) == 0 {
				models = []string{"magpie-default"}
			}
			return MagpieStatus{
				Detected:  true,
				Endpoint:  v1Endpoint,
				Models:    models,
				LatencyMs: time.Since(start).Milliseconds(),
			}, true
		}
	} else {
		_ = resp.Body.Close()
	}

	// 2. Fallback to GET / (real Magpie's root discovery endpoint returns {"name":"magpie",...}).
	rootResp, rerr := doGet(baseRoot + "/")
	if rerr != nil {
		return MagpieStatus{Endpoint: v1Endpoint, Error: rerr.Error()}, false
	}
	if rootResp.StatusCode == http.StatusOK {
		var rootInfo struct {
			Name string `json:"name"`
		}
		decErr := json.NewDecoder(io.LimitReader(rootResp.Body, maxGatewayFileBytes)).Decode(&rootInfo)
		_ = rootResp.Body.Close()
		if decErr == nil && strings.EqualFold(strings.TrimSpace(rootInfo.Name), "magpie") {
			return MagpieStatus{
				Detected:  true,
				Endpoint:  v1Endpoint,
				Models:    []string{"magpie-default"},
				LatencyMs: time.Since(start).Milliseconds(),
			}, true
		}
	} else {
		_ = rootResp.Body.Close()
	}

	// 3. Fallback to GET /health (compatibility with health-only proxies and test fixtures).
	hResp, herr := doGet(baseRoot + "/health")
	if herr != nil {
		return MagpieStatus{Endpoint: v1Endpoint, Error: herr.Error()}, false
	}
	hStatus := hResp.Status
	if hResp.StatusCode == http.StatusOK {
		var healthInfo struct {
			OK      bool   `json:"ok"`
			Service string `json:"service"`
			Name    string `json:"name"`
			Status  string `json:"status"`
		}
		decErr := json.NewDecoder(io.LimitReader(hResp.Body, maxGatewayFileBytes)).Decode(&healthInfo)
		_ = hResp.Body.Close()
		if decErr == nil && (healthInfo.OK ||
			strings.EqualFold(strings.TrimSpace(healthInfo.Service), "magpie") ||
			strings.EqualFold(strings.TrimSpace(healthInfo.Name), "magpie") ||
			strings.EqualFold(strings.TrimSpace(healthInfo.Status), "ok")) {
			return MagpieStatus{
				Detected:  true,
				Endpoint:  v1Endpoint,
				Models:    []string{"magpie-default"},
				LatencyMs: time.Since(start).Milliseconds(),
			}, true
		}
	} else {
		_ = hResp.Body.Close()
	}

	if modelsStatus != "" && modelsStatus != "200 OK" {
		return MagpieStatus{Endpoint: v1Endpoint, Error: modelsStatus}, false
	}
	return MagpieStatus{Endpoint: v1Endpoint, Error: hStatus}, false
}
