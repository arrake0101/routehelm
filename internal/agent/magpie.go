package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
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
	magpieCLITimeout    = 800 * time.Millisecond
	maxGatewayFileBytes = 64 * 1024
	maxShimFileBytes    = 8 * 1024
	maxModelsRespBytes  = 4 * 1024 * 1024
)

const (
	MagpieDiscoveryCustom   = "custom"
	MagpieDiscoveryEnv      = "env"
	MagpieDiscoveryMetadata = "metadata"
	MagpieDiscoveryProcess  = "process"
	MagpieDiscoveryCLI      = "cli"
	MagpieDiscoveryFallback = "fallback"
)

type magpieCandidate struct {
	Endpoint       string
	Source         string // "custom" | "env" | "metadata" | "process" | "cli" | "fallback"
	PID            int
	Version        string
	ExplicitPinned bool // true for ROUTEHELM_MAGPIE_URL, user custom endpoint, or MAGPIE_URL/MAGPIE_ADDR/MAGPIE_PORT
}

type magpieProcessListener struct {
	Endpoint string
	PID      int
	ExePath  string
}

var (
	magpieProcDiscoverMu sync.RWMutex
	magpieProcDiscoverFn = discoverMagpieProcessListenersOS

	magpieCLIDiscoverMu sync.RWMutex
	magpieCLIDiscoverFn = discoverMagpieCLIGatewaysOS
)

func discoverMagpieProcessListeners() []magpieProcessListener {
	magpieProcDiscoverMu.RLock()
	fn := magpieProcDiscoverFn
	magpieProcDiscoverMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func discoverMagpieCLIGateways(ctx context.Context) []magpieCandidate {
	magpieCLIDiscoverMu.RLock()
	fn := magpieCLIDiscoverFn
	magpieCLIDiscoverMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(ctx)
}

// ProbeMagpie probes local Magpie endpoints using a 5-layer port-agnostic discovery engine:
//  1. Explicit test override / user custom config / env vars (ROUTEHELM_MAGPIE_URL, custom endpoint, MAGPIE_URL/ADDR/PORT)
//  2. Dynamic metadata files (gateway.json / config.json across env, Scoop + .shim, LookPath, OS config/data dirs)
//  3. Live magpie* process listening-socket inspection (native OS kernel TCP table, works on ANY port)
//  4. Optional read-only CLI data-path fallback (if magpie CLI is in PATH and Layers 1-3 did not detect a gateway)
//  5. Final fallback default port 3425 only if Layers 1-4 discover nothing (e.g., Docker/WSL2 port-forward)
func ProbeMagpie(ctx context.Context, cfg config.Settings) MagpieStatus {
	return probeMagpieWithVault(ctx, cfg, nil)
}

func probeMagpieWithVault(ctx context.Context, cfg config.Settings, v *vault.Vault) MagpieStatus {
	primary, fallback := magpieProbeCandidateTiers(cfg)
	if len(primary) == 0 && len(fallback) == 0 {
		return MagpieStatus{Detected: false, Endpoint: defaultMagpieEndpoint}
	}

	tr := newLoopbackDirectTransport(magpieDialTimeout)
	defer tr.CloseIdleConnections()
	client := newMagpieProbeHTTPClient(tr)

	scrub := func(s string) string {
		if v != nil {
			return v.ScrubText(s)
		}
		return s
	}

	probeTier := func(cands []magpieCandidate) (MagpieStatus, bool) {
		if len(cands) == 0 {
			return MagpieStatus{}, false
		}
		if len(cands) == 1 {
			st, ok := probeSingleMagpie(ctx, client, cfg, v, cands[0])
			st.Error = scrub(st.Error)
			return st, ok
		}

		type probeResult struct {
			idx int
			st  MagpieStatus
			ok  bool
		}
		probeCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		ch := make(chan probeResult, len(cands))
		var wg sync.WaitGroup
		for i, cand := range cands {
			wg.Add(1)
			go func(idx int, c magpieCandidate) {
				defer wg.Done()
				st, ok := probeSingleMagpie(probeCtx, client, cfg, v, c)
				ch <- probeResult{idx: idx, st: st, ok: ok}
			}(i, cand)
		}

		done := make([]bool, len(cands))
		results := make([]probeResult, len(cands))
		received := 0

		for received < len(cands) {
			r := <-ch
			received++
			done[r.idx] = true
			results[r.idx] = r

			for j := 0; j < len(cands); j++ {
				if !done[j] {
					break
				}
				if results[j].ok {
					cancel()
					wg.Wait()
					st := results[j].st
					st.Error = scrub(st.Error)
					return st, true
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
			Detected:        false,
			Endpoint:        cands[0].Endpoint,
			DiscoverySource: cands[0].Source,
			Error:           firstErr,
		}, false
	}

	// Layers 1-3: Explicit config/env, metadata files, and live OS process listening sockets.
	var firstErr string
	firstEndpoint := defaultMagpieEndpoint
	if len(primary) > 0 {
		firstEndpoint = primary[0].Endpoint
		if st, ok := probeTier(primary); ok {
			return st
		} else if st.Error != "" {
			firstErr = st.Error
		}
	}

	// Exclusive ROUTEHELM_MAGPIE_URL override must NEVER fall through to CLI or default fallback ports.
	if strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")) != "" {
		return MagpieStatus{
			Detected:        false,
			Endpoint:        firstEndpoint,
			DiscoverySource: MagpieDiscoveryEnv,
			Error:           firstErr,
		}
	}

	// Layer 4: Optional fast read-only CLI data-path discovery (only if Layers 1-3 found nothing).
	if cliCands := discoverMagpieCLIGateways(ctx); len(cliCands) > 0 {
		seenPrimary := make(map[string]bool, len(primary))
		for _, c := range primary {
			seenPrimary[c.Endpoint] = true
		}
		var novel []magpieCandidate
		for _, c := range cliCands {
			if !seenPrimary[c.Endpoint] {
				novel = append(novel, c)
			}
		}
		if st, ok := probeTier(novel); ok {
			return st
		} else if firstErr == "" && st.Error != "" {
			firstErr = st.Error
		}
	}

	// Layer 5: Final fallback port (default 3425 + any explicitly configured legacy endpoint) ONLY
	// when Layers 1-4 did not yield a running Magpie (e.g. Docker / WSL2 port-forwarding).
	if len(fallback) > 0 {
		if firstEndpoint == defaultMagpieEndpoint {
			firstEndpoint = fallback[0].Endpoint
		}
		if st, ok := probeTier(fallback); ok {
			return st
		} else if firstErr == "" && st.Error != "" {
			firstErr = st.Error
		}
	}

	return MagpieStatus{
		Detected: false,
		Endpoint: firstEndpoint,
		Error:    firstErr,
	}
}

func resolveMagpieProbeBearer(ctx context.Context, cfg config.Settings, v *vault.Vault, candidate string, verifiedMagpie bool) string {
	if v == nil {
		return ""
	}
	envEP := normalizeOpenAIBase(strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")))
	providers := sortedMagpieProviders(cfg)
	for _, p := range providers {
		ref := strings.TrimSpace(p.cfg.SecretRef)
		if ref == "" {
			continue
		}
		ep := normalizeOpenAIBase(p.cfg.Endpoint)
		// Send the configured Vault secret ONLY when:
		//  (a) the target exactly matches the configured endpoint or ROUTEHELM_MAGPIE_URL override, OR
		//  (b) the target is a local loopback endpoint whose unauthenticated GET / fingerprint ALREADY
		//      confirmed genuine {"name":"magpie"} identity (supporting dynamic ports with gateway auth).
		exactMatch := ep == candidate || (envEP != "" && envEP == candidate)
		verifiedLocalMatch := verifiedMagpie && isLoopbackURL(candidate) && isDefaultOrLegacyMagpieEndpoint(p.cfg.Endpoint)
		if exactMatch || verifiedLocalMatch {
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

// magpieProbeCandidates returns the full priority-ordered candidate list (Layers 1-3 followed by Layer 5 fallback).
func magpieProbeCandidates(cfg config.Settings) []magpieCandidate {
	primary, fallback := magpieProbeCandidateTiers(cfg)
	out := make([]magpieCandidate, 0, len(primary)+len(fallback))
	out = append(out, primary...)
	out = append(out, fallback...)
	return out
}

func magpieProbeCandidateTiers(cfg config.Settings) (primary []magpieCandidate, fallback []magpieCandidate) {
	if env := strings.TrimSpace(os.Getenv("ROUTEHELM_MAGPIE_URL")); env != "" {
		return []magpieCandidate{{
			Endpoint:       normalizeOpenAIBase(env),
			Source:         MagpieDiscoveryEnv,
			ExplicitPinned: true,
		}}, nil
	}

	seen := make(map[string]int) // endpoint -> index in primary (-1 if in fallback)
	addPrimary := func(c magpieCandidate) {
		n := normalizeOpenAIBase(c.Endpoint)
		if n == "" {
			return
		}
		c.Endpoint = n
		if idx, exists := seen[n]; exists {
			// Enrich existing primary candidate with PID/Version discovered from another layer.
			if idx >= 0 {
				if primary[idx].PID == 0 && c.PID > 0 {
					primary[idx].PID = c.PID
				}
				if primary[idx].Version == "" && c.Version != "" {
					primary[idx].Version = c.Version
				}
			}
			return
		}
		seen[n] = len(primary)
		primary = append(primary, c)
	}
	addFallback := func(ep string) {
		n := normalizeOpenAIBase(ep)
		if n == "" {
			return
		}
		if _, exists := seen[n]; exists {
			return
		}
		seen[n] = -1
		fallback = append(fallback, magpieCandidate{
			Endpoint: n,
			Source:   MagpieDiscoveryFallback,
		})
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

	// Layer 1a: User's explicit custom Magpie endpoint (non-default port or remote host).
	for _, ep := range customCfg {
		addPrimary(magpieCandidate{
			Endpoint:       ep,
			Source:         MagpieDiscoveryCustom,
			ExplicitPinned: true,
		})
	}

	// Layer 1b: Magpie's own environment variables (MAGPIE_URL, MAGPIE_ADDR, MAGPIE_PORT).
	for _, envKey := range []string{"MAGPIE_URL", "MAGPIE_ADDR"} {
		if raw := strings.TrimSpace(os.Getenv(envKey)); raw != "" {
			if norm := normalizeMagpieAddr(raw, false); norm != "" {
				addPrimary(magpieCandidate{
					Endpoint:       norm,
					Source:         MagpieDiscoveryEnv,
					ExplicitPinned: true,
				})
			}
		}
	}
	if rawPort := strings.TrimSpace(os.Getenv("MAGPIE_PORT")); rawPort != "" {
		if p, err := strconv.Atoi(rawPort); err == nil && p > 0 && p <= 65535 {
			addPrimary(magpieCandidate{
				Endpoint:       fmt.Sprintf("http://127.0.0.1:%d/v1", p),
				Source:         MagpieDiscoveryEnv,
				ExplicitPinned: true,
			})
		}
	}

	// Inspect live magpie* processes once so both Layer 2 (sibling gateway.json on arbitrary drives)
	// and Layer 3 (live kernel TCP listening sockets on ANY port) benefit without redundant syscalls.
	procListeners := discoverMagpieProcessListeners()
	var procExePaths []string
	for _, pl := range procListeners {
		if strings.TrimSpace(pl.ExePath) != "" {
			procExePaths = append(procExePaths, pl.ExePath)
		}
	}

	// Layer 2: Dynamic metadata discovery (gateway.json / config.json across env, Scoop + .shim,
	// LookPath, OS standard config/data dirs, and live magpie executable directories).
	for _, meta := range discoverMagpieMetadataCandidates(procExePaths) {
		addPrimary(meta)
	}

	// Layer 3: Live magpie* process listening sockets (works on ANY arbitrary port without gateway.json).
	for _, pl := range procListeners {
		addPrimary(magpieCandidate{
			Endpoint: pl.Endpoint,
			Source:   MagpieDiscoveryProcess,
			PID:      pl.PID,
		})
	}

	// Layer 5 (deferred): Final fallback default port 3425 (+ any explicitly configured legacy endpoint)
	// ONLY probed if Layers 1-4 fail to locate a live gateway (zero blind legacy port spam!).
	for _, ep := range defaultCfg {
		addFallback(ep)
	}
	addFallback(defaultMagpieEndpoint)
	for _, ep := range legacyCfg {
		addFallback(ep)
	}
	return primary, fallback
}

func discoverMagpieMetadataCandidates(procExePaths []string) []magpieCandidate {
	paths := magpieGatewayFilePaths(procExePaths)
	seen := make(map[string]bool)
	var out []magpieCandidate
	for _, path := range paths {
		cand, ok := readGatewayMetadata(path)
		if ok && cand.Endpoint != "" && !seen[cand.Endpoint] {
			seen[cand.Endpoint] = true
			out = append(out, cand)
		}
	}
	return out
}

func magpieGatewayFilePaths(procExePaths []string) []string {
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
	addDirCandidates := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		addPath(filepath.Join(dir, "gateway.json"))
		addPath(filepath.Join(dir, "data", "gateway.json"))
		addPath(filepath.Join(dir, "config.json"))
		addPath(filepath.Join(dir, "data", "config.json"))
	}

	// 1. Explicit Magpie data directory env vars (highest metadata priority for user overrides & tests).
	for _, envKey := range []string{"MAGPIE_DATA_DIR", "MAGPIE_HOME"} {
		if dir := strings.TrimSpace(os.Getenv(envKey)); dir != "" {
			addDirCandidates(dir)
		}
	}

	// 2. Sibling data directories of currently running magpie* executables (handles ANY drive/custom folder!).
	for _, exePath := range procExePaths {
		if dir := filepath.Dir(strings.TrimSpace(exePath)); dir != "" && dir != "." {
			addDirCandidates(dir)
			// If installed under <scoop>/apps/<app>/current/magpie.exe, also check <scoop>/persist/<app>/data.
			parent := filepath.Dir(dir)
			appName := filepath.Base(parent)
			appsDir := filepath.Dir(parent)
			if strings.EqualFold(filepath.Base(appsDir), "apps") && appName != "" {
				scoopRoot := filepath.Dir(appsDir)
				addDirCandidates(filepath.Join(scoopRoot, "persist", appName))
			}
		}
	}

	// 3. Standard OS config/home directories (macOS, Linux, Windows).
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		addDirCandidates(filepath.Join(cfgDir, "magpie"))
		addDirCandidates(filepath.Join(cfgDir, "magpie-ai"))
	}
	home, _ := os.UserHomeDir()
	if strings.TrimSpace(home) != "" {
		addDirCandidates(filepath.Join(home, ".config", "magpie"))
		addDirCandidates(filepath.Join(home, ".magpie"))
		addDirCandidates(filepath.Join(home, "Library", "Application Support", "magpie"))
		addDirCandidates(filepath.Join(home, "Library", "Application Support", "magpie-ai"))
	}
	if xdgCfg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdgCfg != "" {
		addDirCandidates(filepath.Join(xdgCfg, "magpie"))
	}
	if xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdgData != "" {
		addDirCandidates(filepath.Join(xdgData, "magpie"))
	}

	// 4. Windows AppData / LocalAppData / Scoop portable installations (zero hardcoded drive letters).
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		addDirCandidates(filepath.Join(appData, "magpie"))
		addDirCandidates(filepath.Join(appData, "magpie-ai"))
	}
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		addDirCandidates(filepath.Join(localAppData, "magpie"))
		addDirCandidates(filepath.Join(localAppData, "magpie-ai"))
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
			addPath(filepath.Join(root, "persist", appName, "data", "config.json"))
			addPath(filepath.Join(root, "apps", appName, "current", "data", "config.json"))
		}
	}

	// 5. Portable magpie binary discovered via PATH (including symlink and Windows Scoop .shim resolution!).
	for _, binName := range []string{"magpie", "magpie-ai"} {
		if binPath, err := exec.LookPath(binName); err == nil && strings.TrimSpace(binPath) != "" {
			addDirCandidates(filepath.Dir(binPath))
			if resolved, err := filepath.EvalSymlinks(binPath); err == nil && resolved != "" {
				addDirCandidates(filepath.Dir(resolved))
			}
			if shimTarget := resolveScoopShimTarget(binPath); shimTarget != "" {
				targetDir := filepath.Dir(shimTarget)
				addDirCandidates(targetDir)
				parent := filepath.Dir(targetDir)
				appName := filepath.Base(parent)
				appsDir := filepath.Dir(parent)
				if strings.EqualFold(filepath.Base(appsDir), "apps") && appName != "" {
					addDirCandidates(filepath.Join(filepath.Dir(appsDir), "persist", appName))
				}
			}
		}
	}

	return out
}

// resolveScoopShimTarget parses a sibling Windows Scoop `.shim` file (e.g. `path = "F:\Scoop\apps\magpie-ai\current\magpie.exe"`)
// to discover the real install directory on any drive without hardcoded drive letters.
func resolveScoopShimTarget(binPath string) string {
	ext := filepath.Ext(binPath)
	shimPath := strings.TrimSuffix(binPath, ext) + ".shim"
	f, err := os.Open(shimPath)
	if err != nil {
		return ""
	}
	defer f.Close()

	sc := bufio.NewScanner(io.LimitReader(f, maxShimFileBytes))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "path") {
			target := strings.TrimSpace(v)
			target = strings.Trim(target, `"'`)
			if target != "" {
				return filepath.Clean(target)
			}
		}
	}
	return ""
}

// discoverMagpieCLIGatewaysOS is Layer 4: optional bounded read-only `magpie data` check when CLI is in PATH.
func discoverMagpieCLIGatewaysOS(ctx context.Context) []magpieCandidate {
	binPath, err := exec.LookPath("magpie")
	if err != nil || strings.TrimSpace(binPath) == "" {
		return nil
	}
	cliCtx, cancel := context.WithTimeout(ctx, magpieCLITimeout)
	defer cancel()
	cmd := exec.CommandContext(cliCtx, binPath, "data")
	hideConsoleWindow(cmd)
	raw, err := cmd.Output()
	if err != nil || len(raw) == 0 {
		return nil
	}
	var out []magpieCandidate
	seen := make(map[string]bool)
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		// Extract potential directory path from lines like "data: F:\Scoop\..." or bare path lines.
		candidates := []string{line}
		if _, rhs, ok := strings.Cut(line, ":"); ok && len(line) > 2 && line[1] != ':' {
			candidates = append(candidates, strings.TrimSpace(rhs))
		}
		for _, dir := range candidates {
			dir = strings.Trim(strings.TrimSpace(dir), `"'`)
			if dir == "" {
				continue
			}
			for _, name := range []string{"gateway.json", "config.json"} {
				p := filepath.Join(dir, name)
				if cand, ok := readGatewayMetadata(p); ok && !seen[cand.Endpoint] {
					seen[cand.Endpoint] = true
					cand.Source = MagpieDiscoveryCLI
					out = append(out, cand)
				}
			}
		}
	}
	return out
}

type magpieGatewayFile struct {
	Addr    string `json:"addr"`
	URL     string `json:"url"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
	Version string `json:"version"`
	Gateway *struct {
		Addr string `json:"addr"`
		URL  string `json:"url"`
		Host string `json:"host"`
		Port int    `json:"port"`
	} `json:"gateway"`
}

func readGatewayEndpoint(path string) string {
	cand, ok := readGatewayMetadata(path)
	if !ok {
		return ""
	}
	return cand.Endpoint
}

func readGatewayMetadata(path string) (magpieCandidate, bool) {
	f, err := os.Open(path)
	if err != nil {
		return magpieCandidate{}, false
	}
	defer f.Close()

	var gw magpieGatewayFile
	if err := json.NewDecoder(io.LimitReader(f, maxGatewayFileBytes)).Decode(&gw); err != nil {
		return magpieCandidate{}, false
	}

	extractAddr := func(addr, rawURL, host string, port int) string {
		if a := strings.TrimSpace(addr); a != "" {
			if norm := normalizeMagpieAddr(a, true); norm != "" {
				return norm
			}
		}
		if u := strings.TrimSpace(rawURL); u != "" {
			if norm := normalizeMagpieAddr(u, true); norm != "" {
				return norm
			}
		}
		if port > 0 && port <= 65535 {
			h := strings.TrimSpace(host)
			if h == "" || h == "0.0.0.0" || h == "::" || !isLoopbackHost(h) {
				// Note: real Magpie gateway.json uses "host" for machine hostname (e.g. "AD"),
				// so only combine host when it is a loopback address; otherwise bind 127.0.0.1.
				h = "127.0.0.1"
			}
			return normalizeMagpieAddr(net.JoinHostPort(h, strconv.Itoa(port)), true)
		}
		return ""
	}

	ep := extractAddr(gw.Addr, gw.URL, gw.Host, gw.Port)
	if ep == "" && gw.Gateway != nil {
		ep = extractAddr(gw.Gateway.Addr, gw.Gateway.URL, gw.Gateway.Host, gw.Gateway.Port)
	}
	if ep == "" {
		return magpieCandidate{}, false
	}
	return magpieCandidate{
		Endpoint: ep,
		Source:   MagpieDiscoveryMetadata,
		PID:      gw.PID,
		Version:  strings.TrimSpace(gw.Version),
	}, true
}

func isMagpieProcessName(name string) bool {
	normalized := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	base := strings.ToLower(filepath.Base(normalized))
	base = strings.TrimSuffix(base, ".exe")
	switch base {
	case "magpie", "magpie-ai", "magpie-gateway", "magpie-server":
		return true
	default:
		return false
	}
}

// normalizeProcessListenerEndpoint converts an OS TCP listening (IP, port) tuple into a
// loopback OpenAI base URL. Wildcard binds (0.0.0.0, ::) normalize to 127.0.0.1; non-loopback
// LAN/public interface binds are rejected for SSRF safety.
func normalizeProcessListenerEndpoint(ip net.IP, port int) string {
	if ip == nil || port <= 0 || port > 65535 {
		return ""
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4.Equal(net.IPv4zero) {
			return fmt.Sprintf("http://127.0.0.1:%d/v1", port)
		}
		if ip4.IsLoopback() {
			return fmt.Sprintf("http://%s:%d/v1", ip4.String(), port)
		}
		return ""
	}
	if ip.Equal(net.IPv6unspecified) {
		return fmt.Sprintf("http://127.0.0.1:%d/v1", port)
	}
	if ip.IsLoopback() {
		return fmt.Sprintf("http://[%s]:%d/v1", ip.String(), port)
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

func newMagpieProbeHTTPClient(tr *http.Transport) *http.Client {
	return &http.Client{
		Timeout:   magpieProbeTimeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			netsec.StripSensitiveHeadersOnRedirect(req, via, nil)
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects during Magpie probe")
			}
			if len(via) > 0 && via[0].URL != nil && req.URL != nil && !strings.EqualFold(via[0].URL.Host, req.URL.Host) {
				return fmt.Errorf("cross-host redirect blocked during Magpie probe: %s -> %s", via[0].URL.Host, req.URL.Host)
			}
			return nil
		},
	}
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

// probeSingleMagpie enforces strict Fingerprint-Before-Auth verification:
//  1. Probe GET / WITHOUT any Authorization header first to confirm genuine Magpie JSON identity
//     ({"name":"magpie", "version":..., "pid":...}) and reject non-Magpie HTML/JSON services immediately.
//  2. Only attach a configured Vault bearer token AFTER confirming genuine Magpie identity (or when
//     explicitly user-pinned and GET / returned 401/403/404, never to an unverified auto-discovered server).
//  3. Query GET /v1/models to populate the live model list; fall back to verified root identity or
//     unauthenticated GET /health compatibility fixtures.
func probeSingleMagpie(ctx context.Context, client *http.Client, cfg config.Settings, v *vault.Vault, cand magpieCandidate) (MagpieStatus, bool) {
	v1Endpoint := cand.Endpoint
	baseRoot := strings.TrimSuffix(v1Endpoint, "/v1")
	start := time.Now()

	doGet := func(target, bearer string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		return client.Do(req)
	}

	verifiedMagpie := false
	version := cand.Version
	pid := cand.PID
	rootStatus := ""
	rootWasAuthOrNotFound := false

	// Step 1: Unauthenticated GET / fingerprint probe (NEVER sends Authorization!).
	rootResp, rerr := doGet(baseRoot+"/", "")
	if rerr != nil {
		// Short-circuit immediately on dial/transport error instead of burning extra timeouts on a dead port.
		return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: rerr.Error()}, false
	}
	rootStatus = rootResp.Status
	if rootResp.StatusCode == http.StatusOK {
		ct := strings.ToLower(strings.TrimSpace(rootResp.Header.Get("Content-Type")))
		bodyBytes, _ := io.ReadAll(io.LimitReader(rootResp.Body, maxGatewayFileBytes))
		_ = rootResp.Body.Close()
		trimmedBody := strings.TrimSpace(string(bodyBytes))
		// Immediately reject HTML / SPA servers before sending any further requests or tokens!
		if strings.Contains(ct, "text/html") || strings.HasPrefix(strings.ToLower(trimmedBody), "<!doctype") || strings.HasPrefix(strings.ToLower(trimmedBody), "<html") {
			return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: "non-magpie HTML response"}, false
		}
		var rootInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
			PID     int    `json:"pid"`
		}
		if json.Unmarshal(bodyBytes, &rootInfo) == nil {
			name := strings.TrimSpace(rootInfo.Name)
			if strings.EqualFold(name, "magpie") {
				verifiedMagpie = true
				if vStr := strings.TrimSpace(rootInfo.Version); vStr != "" {
					version = vStr
				}
				if rootInfo.PID > 0 {
					pid = rootInfo.PID
				}
			} else if name != "" {
				// Explicit non-Magpie JSON service identity -> reject immediately without sending auth!
				return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: "non-magpie service: " + name}, false
			}
		} else {
			return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: "non-magpie root response"}, false
		}
	} else {
		_ = rootResp.Body.Close()
		if rootResp.StatusCode == http.StatusUnauthorized || rootResp.StatusCode == http.StatusForbidden || rootResp.StatusCode == http.StatusNotFound {
			rootWasAuthOrNotFound = true
		}
	}

	// On unpinned non-process candidates (stale metadata gateway.json, CLI dir, or fallback 3425),
	// require verified {"name":"magpie"} root identity before trusting /v1/models so unrelated
	// OpenAI-compatible servers (e.g. Ollama/vLLM/LM Studio) on a recycled port are never
	// falsely identified as Magpie.
	if !cand.ExplicitPinned && cand.Source != MagpieDiscoveryProcess && !verifiedMagpie {
		return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: "unverified magpie endpoint"}, false
	}

	// Step 2: Query GET /v1/models. Attach Vault bearer token ONLY if genuine Magpie identity was
	// verified OR this candidate was explicitly pinned by the user and returned 401/403/404 on /.
	var bearer string
	if verifiedMagpie || (cand.ExplicitPinned && rootWasAuthOrNotFound) {
		bearer = resolveMagpieProbeBearer(ctx, cfg, v, v1Endpoint, verifiedMagpie)
	}

	modelsResp, err := doGet(v1Endpoint+"/models", bearer)
	if err != nil {
		if verifiedMagpie {
			return MagpieStatus{
				Detected:        true,
				Endpoint:        v1Endpoint,
				Models:          []string{"magpie-default"},
				LatencyMs:       time.Since(start).Milliseconds(),
				DiscoverySource: cand.Source,
				Version:         version,
				PID:             pid,
			}, true
		}
		return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: err.Error()}, false
	}
	modelsStatus := modelsResp.Status
	if modelsResp.StatusCode == http.StatusOK {
		var parsed struct {
			Object string `json:"object"`
			Data   []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		decErr := json.NewDecoder(io.LimitReader(modelsResp.Body, maxModelsRespBytes)).Decode(&parsed)
		_ = modelsResp.Body.Close()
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
				Detected:        true,
				Endpoint:        v1Endpoint,
				Models:          models,
				LatencyMs:       time.Since(start).Milliseconds(),
				DiscoverySource: cand.Source,
				Version:         version,
				PID:             pid,
			}, true
		}
	} else {
		_ = modelsResp.Body.Close()
	}

	// If GET / already confirmed genuine Magpie identity, succeed even if /v1/models requires auth.
	if verifiedMagpie {
		return MagpieStatus{
			Detected:        true,
			Endpoint:        v1Endpoint,
			Models:          []string{"magpie-default"},
			LatencyMs:       time.Since(start).Milliseconds(),
			DiscoverySource: cand.Source,
			Version:         version,
			PID:             pid,
		}, true
	}

	// Step 3: Unauthenticated GET /health compatibility fallback (NEVER sends bearer token).
	hResp, herr := doGet(baseRoot+"/health", "")
	if herr != nil {
		return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: herr.Error()}, false
	}
	hStatus := hResp.Status
	if hResp.StatusCode == http.StatusOK {
		var healthInfo struct {
			OK      bool   `json:"ok"`
			Service string `json:"service"`
			Name    string `json:"name"`
			Status  string `json:"status"`
			Version string `json:"version"`
		}
		decErr := json.NewDecoder(io.LimitReader(hResp.Body, maxGatewayFileBytes)).Decode(&healthInfo)
		_ = hResp.Body.Close()
		isExplicitMagpieHealth := strings.EqualFold(strings.TrimSpace(healthInfo.Service), "magpie") ||
			strings.EqualFold(strings.TrimSpace(healthInfo.Name), "magpie")
		isPinnedGenericHealth := cand.ExplicitPinned && (healthInfo.OK || strings.EqualFold(strings.TrimSpace(healthInfo.Status), "ok"))
		if decErr == nil && (isExplicitMagpieHealth || isPinnedGenericHealth) {
			if vStr := strings.TrimSpace(healthInfo.Version); vStr != "" && version == "" {
				version = vStr
			}
			return MagpieStatus{
				Detected:        true,
				Endpoint:        v1Endpoint,
				Models:          []string{"magpie-default"},
				LatencyMs:       time.Since(start).Milliseconds(),
				DiscoverySource: cand.Source,
				Version:         version,
				PID:             pid,
			}, true
		}
	} else {
		_ = hResp.Body.Close()
	}

	if modelsStatus != "" && modelsStatus != "200 OK" {
		return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: modelsStatus}, false
	}
	if rootStatus != "" && rootStatus != "200 OK" {
		return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: rootStatus}, false
	}
	return MagpieStatus{Endpoint: v1Endpoint, DiscoverySource: cand.Source, Error: hStatus}, false
}
