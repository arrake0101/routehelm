package subscription

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"routehelm/internal/vault"
)

const (
	defaultSidecarMixedHost = "127.0.0.1"
	defaultSidecarMixedPort = 7897
	maxSidecarExternalBytes = 4 << 20 // 4 MiB
)

// SidecarCompileOptions configures compilation of a sing-box Sidecar runtime config
// from either a managed RouteHelm SubscriptionProfile or a user-imported external JSON/JSONC file.
type SidecarCompileOptions struct {
	SourceKind          string   `json:"sourceKind"` // "subscription_profile" | "external_file"
	ProfileID           string   `json:"profileId,omitempty"`
	ExternalFilePath    string   `json:"externalFilePath,omitempty"`
	MixedListenHost     string   `json:"mixedListenHost,omitempty"` // default "127.0.0.1", or "0.0.0.0" if AllowLAN
	MixedPort           int      `json:"mixedPort,omitempty"`       // default 7897
	AllowLAN            bool     `json:"allowLan,omitempty"`
	ClashAPIAddr        string   `json:"clashApiAddr,omitempty"` // "127.0.0.1:<port>"
	ClashAPISecret      string   `json:"clashApiSecret,omitempty"`
	DefaultMode         string   `json:"defaultMode,omitempty"` // "rule" | "global" | "direct"
	CacheFilePath       string   `json:"cacheFilePath,omitempty"`
	DirectBypassIPs     []string `json:"directBypassIps,omitempty"`
	DirectBypassDomains []string `json:"directBypassDomains,omitempty"`
	CustomSingBoxPath   string   `json:"customSingBoxPath,omitempty"`
}

// SidecarCompileResult holds the sanitized, anti-loop-hardened Sidecar sing-box JSON strictly in memory.
type SidecarCompileResult struct {
	ConfigJSON        []byte   `json:"-"`
	ExtraSecrets      []string `json:"-"`
	DirectIPCount     int      `json:"directIpCount"`
	DirectDomainCount int      `json:"directDomainCount"`
	NodeCount         int      `json:"nodeCount"`
	ProfileName       string   `json:"profileName"`
}

// CompileForSidecar builds a safe, unprivileged sing-box 1.12+/1.14+ Sidecar configuration
// with TUN/privileged inbounds stripped, a single Mixed inbound enforced, Clash API and cache_file
// injected, sing-box 1.12+ invariants verified, and RouteHelm Anti-Loop SSH/Probe Direct rules
// prepended at the top of route.rules.
func (m *Manager) CompileForSidecar(ctx context.Context, opts SidecarCompileOptions) (SidecarCompileResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	sourceKind := strings.ToLower(strings.TrimSpace(opts.SourceKind))
	if sourceKind == "" {
		if strings.TrimSpace(opts.ExternalFilePath) != "" {
			sourceKind = "external_file"
		} else {
			sourceKind = "subscription_profile"
		}
	}
	if sourceKind != "subscription_profile" && sourceKind != "external_file" {
		return SidecarCompileResult{}, fmt.Errorf("%w: unsupported sidecar sourceKind %q", ErrInvalidInput, opts.SourceKind)
	}

	mixedPort := opts.MixedPort
	if mixedPort == 0 {
		mixedPort = defaultSidecarMixedPort
	}
	if mixedPort < 1 || mixedPort > 65535 {
		return SidecarCompileResult{}, fmt.Errorf("%w: mixedPort must be between 1 and 65535", ErrInvalidInput)
	}

	mixedHost := strings.TrimSpace(opts.MixedListenHost)
	if opts.AllowLAN {
		if mixedHost == "" || mixedHost == "127.0.0.1" {
			mixedHost = "0.0.0.0"
		}
	} else if mixedHost == "" {
		mixedHost = defaultSidecarMixedHost
	}

	defaultMode := strings.ToLower(strings.TrimSpace(opts.DefaultMode))
	if defaultMode == "" {
		defaultMode = "rule"
	}
	switch defaultMode {
	case "rule", "global", "direct":
	default:
		return SidecarCompileResult{}, fmt.Errorf("%w: unsupported defaultMode %q", ErrInvalidInput, opts.DefaultMode)
	}

	clashAPIAddr := strings.TrimSpace(opts.ClashAPIAddr)
	if clashAPIAddr != "" {
		if err := validateLoopbackHostPort(clashAPIAddr); err != nil {
			return SidecarCompileResult{}, fmt.Errorf("%w: invalid clashApiAddr: %v", ErrInvalidInput, err)
		}
	}

	var (
		doc          map[string]any
		extraSecrets []string
		nodeCount    int
		profileName  string
	)

	homeDir := ""
	if m != nil {
		homeDir = m.homeDir
	}

	switch sourceKind {
	case "subscription_profile":
		if m == nil || m.store == nil {
			return SidecarCompileResult{}, errors.New("subscription manager unavailable")
		}
		profileID := strings.TrimSpace(opts.ProfileID)
		if profileID == "" {
			return SidecarCompileResult{}, fmt.Errorf("%w: profileId is required for subscription_profile source", ErrInvalidInput)
		}
		rec, err := m.store.GetSubscriptionProfile(ctx, profileID)
		if err != nil {
			return SidecarCompileResult{}, err
		}
		profile := subProfileRecordToDTO(rec)
		profileName = profile.Name
		profile.TargetFormat = "singbox_desktop"

		rpRec, err := m.store.GetRoutingProfile(ctx, firstNonEmpty(profile.RoutingProfileID, OfficialRoutingProfileID))
		if err != nil {
			return SidecarCompileResult{}, err
		}
		routing := routingProfileRecordToDTO(rpRec)
		allNodes, err := m.listAllNodes(ctx)
		if err != nil {
			return SidecarCompileResult{}, err
		}

		resolver := m.buildNodeSecretResolver()
		scrub := func(s string, extras ...string) string {
			return m.scrubWithExtras(s, extras)
		}
		compiler := singBoxCompiler{
			mobile:            false,
			homeDir:           m.homeDir,
			customSingBoxPath: strings.TrimSpace(opts.CustomSingBoxPath),
		}
		art, err := compiler.Compile(ctx, profile, routing, allNodes, resolver, scrub)
		if err != nil {
			wipeSecrets(art.ExtraSecrets)
			clear(art.Content)
			return SidecarCompileResult{}, err
		}
		defer clear(art.Content)
		if err := json.Unmarshal(art.Content, &doc); err != nil {
			wipeSecrets(art.ExtraSecrets)
			return SidecarCompileResult{}, fmt.Errorf("parse compiled subscription profile: %w", err)
		}
		extraSecrets = append(extraSecrets, art.ExtraSecrets...)
		nodeCount = art.Preview.NodeCount

	case "external_file":
		cleanPath, err := validateSidecarExternalFilePath(opts.ExternalFilePath, homeDir)
		if err != nil {
			return SidecarCompileResult{}, err
		}
		rawBytes, err := readBoundedRegularFile(cleanPath, maxSidecarExternalBytes)
		if err != nil {
			return SidecarCompileResult{}, err
		}
		stripped := StripJSONC(string(rawBytes))
		if err := json.Unmarshal([]byte(stripped), &doc); err != nil {
			return SidecarCompileResult{}, fmt.Errorf("%w: parse external sing-box JSONC: %v", ErrInvalidInput, err)
		}
		if doc == nil {
			return SidecarCompileResult{}, fmt.Errorf("%w: external sing-box config must be a JSON object", ErrInvalidInput)
		}
		profileName = filepath.Base(cleanPath)
		nodeCount = countConcreteProxyOutbounds(doc)
	}

	if doc == nil {
		doc = map[string]any{}
	}

	// 1. Strip ALL tun / privileged inbounds and ensure/replace a single mixed inbound.
	sanitizeSidecarInbounds(doc, mixedHost, mixedPort)

	// 2. Ensure a direct outbound exists (reusing existing direct tag if present) and strip any legacy "detour": "direct".
	directTag := ensureDirectOutbound(doc)
	stripDirectDetours(doc, directTag)

	// 3. Inject experimental.clash_api and optional experimental.cache_file.
	injectSidecarExperimental(doc, clashAPIAddr, opts.ClashAPISecret, defaultMode, strings.TrimSpace(opts.CacheFilePath))
	if sec := strings.TrimSpace(opts.ClashAPISecret); sec != "" {
		extraSecrets = append(extraSecrets, sec)
	}

	// 4. Canonicalize and prepend RouteHelm Anti-Loop Direct rules at the top of route.rules.
	bypassCIDRs, bypassDomains := normalizeAntiLoopTargets(opts.DirectBypassIPs, opts.DirectBypassDomains)
	injectAntiLoopRouteRules(doc, directTag, bypassCIDRs, bypassDomains)

	finalBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		wipeSecrets(extraSecrets)
		return SidecarCompileResult{}, fmt.Errorf("marshal sidecar sing-box config: %w", err)
	}
	finalBytes = append(finalBytes, '\n')

	// Final hard invariant gate: sing-box 1.12+/1.14+ structural compliance (zero "detour": "direct", etc.)
	if err := ValidateSingBox112Config(finalBytes, false); err != nil {
		wipeSecrets(extraSecrets)
		clear(finalBytes)
		return SidecarCompileResult{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	return SidecarCompileResult{
		ConfigJSON:        finalBytes,
		ExtraSecrets:      extraSecrets,
		DirectIPCount:     len(bypassCIDRs),
		DirectDomainCount: len(bypassDomains),
		NodeCount:         nodeCount,
		ProfileName:       profileName,
	}, nil
}

func (m *Manager) buildNodeSecretResolver() SecretResolverFunc {
	return func(rctx context.Context, ref string) (map[string]string, []string, error) {
		if m == nil || m.vault == nil {
			return nil, nil, errors.New("vault unavailable")
		}
		if !vault.IsValidVaultRef(ref) || !strings.HasPrefix(ref, "vault://node/") {
			return nil, nil, fmt.Errorf("%w: cross-scope secretRef %q rejected", ErrInvalidInput, ref)
		}
		payload, meta, rerr := m.vault.Resolve(rctx, ref)
		if rerr != nil {
			return nil, nil, rerr
		}
		if meta.Kind != "" && meta.Kind != vault.KindNodeSecret {
			return nil, nil, fmt.Errorf("%w: secretRef %q has unexpected kind %q", ErrInvalidInput, ref, meta.Kind)
		}
		secMap := map[string]string{}
		var rawVals []string
		if json.Unmarshal([]byte(payload.Secret), &secMap) == nil && len(secMap) > 0 {
			for _, v := range secMap {
				if strings.TrimSpace(v) != "" {
					rawVals = append(rawVals, v)
				}
			}
		} else if payload.Secret != "" {
			secMap["password"] = payload.Secret
			secMap["uuid"] = payload.Secret
			rawVals = append(rawVals, payload.Secret)
		}
		return secMap, rawVals, nil
	}
}

func wipeSecrets(secrets []string) {
	for i := range secrets {
		secrets[i] = ""
	}
}

func validateLoopbackHostPort(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if port == "" {
		return errors.New("port is required")
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return nil
	}
	ip, err := netip.ParseAddr(strings.Trim(h, "[]"))
	if err != nil || !ip.IsLoopback() {
		return fmt.Errorf("host %q must be a loopback address", host)
	}
	return nil
}

// validateSidecarExternalFilePath ensures an external sing-box config path is a safe local
// .json/.jsonc file (rejecting UNC paths, NUL bytes, and RouteHelm internal state files).
func validateSidecarExternalFilePath(rawPath, homeDir string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", fmt.Errorf("%w: externalFilePath is required", ErrInvalidInput)
	}
	if strings.ContainsRune(p, 0) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return "", fmt.Errorf("%w: externalFilePath must be a local file path", ErrInvalidInput)
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("%w: invalid externalFilePath: %v", ErrInvalidInput, err)
	}
	baseLower := strings.ToLower(filepath.Base(absPath))
	if baseLower == "settings.json" ||
		baseLower == "vault.key" ||
		baseLower == "sysproxy-backup.json" ||
		baseLower == "runtime-config.json" ||
		strings.HasSuffix(baseLower, ".db") ||
		strings.HasSuffix(baseLower, ".db-wal") ||
		strings.HasSuffix(baseLower, ".db-shm") ||
		strings.HasSuffix(baseLower, ".sqlite") ||
		strings.HasSuffix(baseLower, ".sqlite3") {
		return "", fmt.Errorf("%w: externalFilePath cannot target RouteHelm internal file %q", ErrInvalidInput, filepath.Base(absPath))
	}

	if home := strings.TrimSpace(homeDir); home != "" {
		if absHome, herr := filepath.Abs(home); herr == nil {
			rel, rerr := filepath.Rel(absHome, absPath)
			if rerr == nil && rel != "" && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
				lowRel := strings.ToLower(filepath.ToSlash(rel))
				if lowRel == "settings.json" ||
					lowRel == "vault.key" ||
					strings.HasSuffix(lowRel, ".db") ||
					strings.HasPrefix(lowRel, "backups/") {
					return "", fmt.Errorf("%w: externalFilePath cannot target RouteHelm internal state path", ErrInvalidInput)
				}
			}
		}
	}

	// Also reject any path containing a "/backups/" segment inside a RouteHelm home-like layout if explicitly targeting backups
	slashPath := strings.ToLower(filepath.ToSlash(absPath))
	if strings.Contains(slashPath, "/backups/") && strings.TrimSpace(homeDir) == "" {
		return "", fmt.Errorf("%w: externalFilePath cannot target RouteHelm backups directory", ErrInvalidInput)
	}

	ext := strings.ToLower(filepath.Ext(absPath))
	if ext != ".json" && ext != ".jsonc" {
		return "", fmt.Errorf("%w: externalFilePath must end with .json or .jsonc", ErrInvalidInput)
	}
	return absPath, nil
}

func readBoundedRegularFile(absPath string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("%w: external file unreadable: %v", ErrInvalidInput, err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: externalFilePath must reference a regular file", ErrInvalidInput)
	}
	if info.Size() == 0 {
		return nil, fmt.Errorf("%w: external config file is empty", ErrInvalidInput)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: external config file exceeds %d MiB limit", ErrInvalidInput, maxBytes>>20)
	}
	f, err := os.Open(absPath)
	if err != nil {
		return nil, fmt.Errorf("%w: open external config: %v", ErrInvalidInput, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read external config: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: external config file exceeds %d MiB limit", ErrInvalidInput, maxBytes>>20)
	}
	return data, nil
}

func sanitizeSidecarInbounds(doc map[string]any, mixedHost string, mixedPort int) {
	mixedInbound := map[string]any{
		"type":        "mixed",
		"tag":         "mixed-in",
		"listen":      mixedHost,
		"listen_port": mixedPort,
	}

	cleaned := make([]any, 0, 2)
	cleaned = append(cleaned, mixedInbound)

	if existing, ok := doc["inbounds"].([]any); ok {
		for _, item := range existing {
			inb, ok := item.(map[string]any)
			if !ok {
				continue
			}
			tp := strings.ToLower(strings.TrimSpace(strFromAny(inb["type"])))
			tag := strings.TrimSpace(strFromAny(inb["tag"]))
			// Strip all privileged/TUN inbounds and replace any existing mixed inbound with our managed one.
			if tp == "tun" || tp == "redirect" || tp == "tproxy" || tp == "mixed" || tag == "mixed-in" {
				continue
			}
			cleaned = append(cleaned, inb)
		}
	}
	doc["inbounds"] = cleaned
}

func ensureDirectOutbound(doc map[string]any) string {
	outbounds, _ := doc["outbounds"].([]any)
	for _, item := range outbounds {
		ob, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(strFromAny(ob["type"])), "direct") {
			tag := strings.TrimSpace(strFromAny(ob["tag"]))
			if tag == "" {
				tag = "Direct"
				ob["tag"] = tag
			}
			return tag
		}
	}
	outbounds = append(outbounds, map[string]any{
		"type": "direct",
		"tag":  "Direct",
	})
	doc["outbounds"] = outbounds
	return "Direct"
}

func stripDirectDetours(v any, directTag string) {
	switch x := v.(type) {
	case map[string]any:
		if det, ok := x["detour"].(string); ok {
			d := strings.TrimSpace(det)
			if strings.EqualFold(d, "direct") || (directTag != "" && strings.EqualFold(d, directTag)) {
				delete(x, "detour")
			}
		}
		for _, child := range x {
			stripDirectDetours(child, directTag)
		}
	case []any:
		for _, child := range x {
			stripDirectDetours(child, directTag)
		}
	}
}

func injectSidecarExperimental(doc map[string]any, clashAPIAddr, clashAPISecret, defaultMode, cacheFilePath string) {
	exp, _ := doc["experimental"].(map[string]any)
	if exp == nil {
		exp = map[string]any{}
	}

	clashAPI := map[string]any{}
	if existing, ok := exp["clash_api"].(map[string]any); ok {
		for k, v := range existing {
			clashAPI[k] = v
		}
	}
	if clashAPIAddr != "" {
		clashAPI["external_controller"] = clashAPIAddr
	}
	if clashAPISecret != "" {
		clashAPI["secret"] = clashAPISecret
	} else {
		delete(clashAPI, "secret")
	}
	clashAPI["default_mode"] = defaultMode
	exp["clash_api"] = clashAPI

	if cacheFilePath != "" {
		exp["cache_file"] = map[string]any{
			"enabled": true,
			"path":    cacheFilePath,
		}
	}
	doc["experimental"] = exp
}

func normalizeAntiLoopTargets(rawIPs, rawDomains []string) (cidrs []string, domains []string) {
	cidrSet := make(map[string]struct{}, len(rawIPs))
	domainSet := make(map[string]struct{}, len(rawDomains))

	addIPOrCIDR := func(raw string) bool {
		s := strings.TrimSpace(raw)
		if s == "" {
			return false
		}
		s = strings.Trim(s, "[]")
		if p, err := netip.ParsePrefix(s); err == nil {
			cidrSet[p.Masked().String()] = struct{}{}
			return true
		}
		if addr, err := netip.ParseAddr(s); err == nil {
			addr = addr.Unmap()
			if addr.Is4() {
				cidrSet[addr.String()+"/32"] = struct{}{}
			} else {
				cidrSet[addr.String()+"/128"] = struct{}{}
			}
			return true
		}
		return false
	}

	normalizeDomain := func(raw string) string {
		s := strings.TrimSpace(raw)
		if s == "" {
			return ""
		}
		if strings.Contains(s, "://") {
			if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
				s = u.Hostname()
			}
		} else if h, _, err := net.SplitHostPort(s); err == nil && h != "" {
			s = h
		}
		s = strings.ToLower(strings.TrimSuffix(strings.Trim(strings.TrimSpace(s), "[]"), "."))
		if s == "" || strings.ContainsAny(s, " \t\r\n/\\?#") {
			return ""
		}
		return s
	}

	for _, raw := range rawIPs {
		if addIPOrCIDR(raw) {
			continue
		}
		if d := normalizeDomain(raw); d != "" {
			if !addIPOrCIDR(d) {
				domainSet[d] = struct{}{}
			}
		}
	}

	for _, raw := range rawDomains {
		d := normalizeDomain(raw)
		if d == "" {
			continue
		}
		if addIPOrCIDR(d) {
			continue
		}
		domainSet[d] = struct{}{}
	}

	if len(cidrSet) > 0 {
		cidrs = make([]string, 0, len(cidrSet))
		for c := range cidrSet {
			cidrs = append(cidrs, c)
		}
		sort.Strings(cidrs)
	}
	if len(domainSet) > 0 {
		domains = make([]string, 0, len(domainSet))
		for d := range domainSet {
			domains = append(domains, d)
		}
		sort.Strings(domains)
	}
	return cidrs, domains
}

func injectAntiLoopRouteRules(doc map[string]any, directTag string, bypassCIDRs, bypassDomains []string) {
	routeObj, _ := doc["route"].(map[string]any)
	if routeObj == nil {
		routeObj = map[string]any{
			"final": directTag,
		}
	}

	existingRules, _ := routeObj["rules"].([]any)
	prefixEnd := 0
	for prefixEnd < len(existingRules) {
		rule, ok := existingRules[prefixEnd].(map[string]any)
		if !ok {
			break
		}
		act := strings.ToLower(strings.TrimSpace(strFromAny(rule["action"])))
		if act == "sniff" || act == "hijack-dns" {
			prefixEnd++
			continue
		}
		break
	}

	antiLoopRules := make([]any, 0, 3)
	if len(bypassCIDRs) > 0 {
		antiLoopRules = append(antiLoopRules, map[string]any{
			"ip_cidr":  bypassCIDRs,
			"outbound": directTag,
		})
	}
	if len(bypassDomains) > 0 {
		antiLoopRules = append(antiLoopRules, map[string]any{
			"domain":   bypassDomains,
			"outbound": directTag,
		})
	}
	antiLoopRules = append(antiLoopRules, map[string]any{
		"ip_is_private": true,
		"outbound":      directTag,
	})

	merged := make([]any, 0, len(existingRules)+len(antiLoopRules))
	merged = append(merged, existingRules[:prefixEnd]...)
	merged = append(merged, antiLoopRules...)
	for _, item := range existingRules[prefixEnd:] {
		if isPurePrivateDirectRule(item, directTag) {
			continue
		}
		merged = append(merged, item)
	}

	routeObj["rules"] = merged
	doc["route"] = routeObj
}

func isPurePrivateDirectRule(item any, directTag string) bool {
	m, ok := item.(map[string]any)
	if !ok || len(m) != 2 {
		return false
	}
	priv, _ := m["ip_is_private"].(bool)
	ob := strings.TrimSpace(strFromAny(m["outbound"]))
	return priv && strings.EqualFold(ob, directTag)
}

func countConcreteProxyOutbounds(doc map[string]any) int {
	raw, ok := doc["outbounds"].([]any)
	if !ok {
		return 0
	}
	count := 0
	for _, item := range raw {
		ob, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tp := strings.ToLower(strings.TrimSpace(strFromAny(ob["type"])))
		switch tp {
		case "", "direct", "block", "dns", "selector", "urltest":
			continue
		default:
			count++
		}
	}
	return count
}
