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

	"runtime"
	"sort"
	"strings"

	"routehelm/internal/lazyre"
	"routehelm/internal/proxy"
	"routehelm/internal/vault"
)

const (
	defaultSidecarMixedHost = "127.0.0.1"
	defaultSidecarMixedPort = 7897
	maxSidecarExternalBytes = 4 << 20 // 4 MiB
	defaultSidecarTunStack  = "mixed"
	defaultSidecarTunMTU    = 9000
	defaultSidecarTunAddr   = "172.19.0.1/30"
	defaultSidecarTunAddrV6 = "fdfe:dcba:9876::1/126"
)

var reDarwinUtunInterface = lazyre.Regexp{Pattern: `^utun[0-9]+$`}

// SidecarCompileOptions configures compilation of a sing-box Sidecar runtime config
// from either a managed RouteHelm SubscriptionProfile or a user-imported external JSON/JSONC file.
type SidecarCompileOptions struct {
	SourceKind          string   `json:"sourceKind"` // "subscription_profile" | "external_file"
	ProfileID           string   `json:"profileId,omitempty"`
	ExternalFilePath    string   `json:"externalFilePath,omitempty"`
	SnapshotFilePath    string   `json:"snapshotFilePath,omitempty"`
	ProfileNameOverride string   `json:"profileNameOverride,omitempty"`
	MixedListenHost     string   `json:"mixedListenHost,omitempty"` // default "127.0.0.1", or "0.0.0.0" if AllowLAN
	MixedPort           int      `json:"mixedPort,omitempty"`       // default 7897
	AllowLAN            bool     `json:"allowLan,omitempty"`
	ClashAPIAddr        string   `json:"clashApiAddr,omitempty"` // "127.0.0.1:<port>"
	ClashAPISecret      string   `json:"clashApiSecret,omitempty"`
	DefaultMode         string   `json:"defaultMode,omitempty"` // "Rule" | "Global" | "Direct" or custom clash_mode
	CacheFilePath       string   `json:"cacheFilePath,omitempty"`
	RuleSetCacheDir     string   `json:"ruleSetCacheDir,omitempty"`
	MirrorURL           string   `json:"mirrorUrl,omitempty"` // optional GitHub mirror proxy for remote .srs rule-sets
	DirectBypassIPs     []string `json:"directBypassIps,omitempty"`
	DirectBypassDomains []string `json:"directBypassDomains,omitempty"`
	CustomSingBoxPath   string   `json:"customSingBoxPath,omitempty"`
	TunEnabled          bool     `json:"tunEnabled,omitempty"`
	TunStack            string   `json:"tunStack,omitempty"`
	TunMTU              int      `json:"tunMtu,omitempty"`
	TunStrictRoute      bool     `json:"tunStrictRoute,omitempty"`
	TunAutoRoute        bool     `json:"tunAutoRoute,omitempty"`
	TunInterfaceName    string   `json:"tunInterfaceName,omitempty"`
	TunAddress          string   `json:"tunAddress,omitempty"`
	TunEnableIPv6       bool     `json:"tunEnableIpv6,omitempty"`
	TunExcludeProcesses []string `json:"tunExcludeProcesses,omitempty"`
	TargetOS            string   `json:"targetOs,omitempty"`
}

// SidecarCompileResult holds the sanitized, anti-loop-hardened Sidecar sing-box JSON strictly in memory.
type SidecarCompileResult struct {
	ConfigJSON        []byte   `json:"-"`
	ExtraSecrets      []string `json:"-"`
	DirectTag         string   `json:"directTag,omitempty"`
	DirectIPCount     int      `json:"directIpCount"`
	DirectDomainCount int      `json:"directDomainCount"`
	NodeCount         int      `json:"nodeCount"`
	ProfileName       string   `json:"profileName"`
	RemoteRuleSetURLs []string `json:"remoteRuleSetUrls,omitempty"`
	TunInterface      string   `json:"tunInterface,omitempty"`
	TunStack          string   `json:"tunStack,omitempty"`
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

	rawDefaultMode := strings.TrimSpace(opts.DefaultMode)
	if strings.ContainsAny(rawDefaultMode, "\r\n\x00") {
		return SidecarCompileResult{}, fmt.Errorf("%w: defaultMode contains invalid control characters", ErrInvalidInput)
	}

	clashAPIAddr := strings.TrimSpace(opts.ClashAPIAddr)
	if clashAPIAddr != "" {
		if err := validateLoopbackHostPort(clashAPIAddr); err != nil {
			return SidecarCompileResult{}, fmt.Errorf("%w: invalid clashApiAddr: %v", ErrInvalidInput, err)
		}
	}

	mirrorURL := strings.TrimSpace(opts.MirrorURL)
	if mirrorURL != "" && strings.ContainsAny(mirrorURL, "\r\n\x00 \t") {
		return SidecarCompileResult{}, fmt.Errorf("%w: mirrorUrl contains invalid whitespace or control characters", ErrInvalidInput)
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
		if snapPath := strings.TrimSpace(opts.SnapshotFilePath); snapPath != "" {
			cleanPath, err := validateSidecarExternalFilePath(snapPath, homeDir)
			if err != nil {
				return SidecarCompileResult{}, err
			}
			rawBytes, err := readBoundedRegularFile(cleanPath, maxSidecarExternalBytes)
			if err != nil {
				return SidecarCompileResult{}, err
			}
			if err := json.Unmarshal(rawBytes, &doc); err != nil {
				return SidecarCompileResult{}, fmt.Errorf("%w: parse pinned built-in snapshot: %v", ErrInvalidInput, err)
			}
			if doc == nil {
				return SidecarCompileResult{}, fmt.Errorf("%w: pinned built-in snapshot must be a JSON object", ErrInvalidInput)
			}
			profileName = strings.TrimSpace(opts.ProfileNameOverride)
			if profileName == "" && m != nil && m.store != nil && strings.TrimSpace(opts.ProfileID) != "" {
				if rec, gerr := m.store.GetSubscriptionProfile(ctx, strings.TrimSpace(opts.ProfileID)); gerr == nil {
					profileName = rec.Name
				}
			}
			if profileName == "" {
				profileName = filepath.Base(cleanPath)
			}
			nodeCount = countConcreteProxyOutbounds(doc)
			extraSecrets = append(extraSecrets, extractSnapshotOutboundSecrets(doc)...)
			break
		}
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
			forSidecar:        true,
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

	bypassCIDRs, bypassDomains := normalizeAntiLoopTargets(opts.DirectBypassIPs, opts.DirectBypassDomains)

	tunInterface, tunStack := sanitizeSidecarInbounds(doc, mixedHost, mixedPort, opts, bypassCIDRs)

	directTag := ensureDirectOutbound(doc)
	stripDirectDetours(doc, directTag)

	remoteRuleSetURLs := sanitizeSidecarRuleSets(doc, mirrorURL, strings.TrimSpace(opts.RuleSetCacheDir))

	if sourceKind == "external_file" {
		migrateSimpleLegacyDNSServers(doc)
	}
	if opts.TunEnabled {
		ensureTunDNSSection(doc)
	}

	if err := injectSidecarExperimental(doc, sourceKind, clashAPIAddr, opts.ClashAPISecret, rawDefaultMode, strings.TrimSpace(opts.CacheFilePath)); err != nil {
		wipeSecrets(extraSecrets)
		return SidecarCompileResult{}, err
	}
	if sec := strings.TrimSpace(opts.ClashAPISecret); sec != "" {
		extraSecrets = append(extraSecrets, sec)
	}

	injectAntiLoopRouteRules(doc, directTag, bypassCIDRs, bypassDomains, opts)
	injectAntiLoopDNSRules(doc, bypassDomains)
	ensureSidecarDefaultDomainResolver(doc)

	finalBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		wipeSecrets(extraSecrets)
		return SidecarCompileResult{}, fmt.Errorf("marshal sidecar sing-box config: %w", err)
	}
	finalBytes = append(finalBytes, '\n')

	scrubFn := func(s string, extras ...string) string {
		if m != nil {
			return m.scrubWithExtras(s, extras)
		}
		out := s
		for _, sec := range extras {
			if sec != "" {
				out = strings.ReplaceAll(out, sec, "[REDACTED]")
			}
		}
		return out
	}
	if _, validOK, validMsg := runCachedSingBoxValidationGate(
		ctx,
		finalBytes,
		false,
		homeDir,
		strings.TrimSpace(opts.CustomSingBoxPath),
		scrubFn,
		extraSecrets,
	); !validOK {
		wipeSecrets(extraSecrets)
		clear(finalBytes)
		return SidecarCompileResult{}, fmt.Errorf("%w: %s", ErrInvalidInput, validMsg)
	}

	return SidecarCompileResult{
		ConfigJSON:        finalBytes,
		ExtraSecrets:      extraSecrets,
		DirectTag:         directTag,
		DirectIPCount:     len(bypassCIDRs),
		DirectDomainCount: len(bypassDomains),
		NodeCount:         nodeCount,
		ProfileName:       profileName,
		RemoteRuleSetURLs: remoteRuleSetURLs,
		TunInterface:      tunInterface,
		TunStack:          tunStack,
	}, nil
}

// BuiltinSnapshotArtifact holds the compiled sing-box desktop JSON for a built-in SubscriptionProfile
// ready to be pinned under <dataDir>/proxy_profiles/builtin_<profileId>.json.
type BuiltinSnapshotArtifact struct {
	ConfigJSON     []byte
	ExtraSecrets   []string
	ProfileID      string
	ProfileName    string
	PublishVersion int
	NodeCount      int
}

// CompileBuiltinProfileSnapshot compiles a managed SubscriptionProfile into a clean sing-box desktop
// configuration snapshot decoupled from subsequent draft edits in the Node Pool.
func (m *Manager) CompileBuiltinProfileSnapshot(ctx context.Context, profileID, customSingBoxPath string) (BuiltinSnapshotArtifact, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil || m.store == nil {
		return BuiltinSnapshotArtifact{}, errors.New("subscription manager unavailable")
	}
	cleanID := strings.TrimSpace(profileID)
	if cleanID == "" {
		return BuiltinSnapshotArtifact{}, fmt.Errorf("%w: profileId is required", ErrInvalidInput)
	}
	rec, err := m.store.GetSubscriptionProfile(ctx, cleanID)
	if err != nil {
		return BuiltinSnapshotArtifact{}, err
	}
	profile := subProfileRecordToDTO(rec)
	profile.TargetFormat = "singbox_desktop"

	rpRec, err := m.store.GetRoutingProfile(ctx, firstNonEmpty(profile.RoutingProfileID, OfficialRoutingProfileID))
	if err != nil {
		return BuiltinSnapshotArtifact{}, err
	}
	routing := routingProfileRecordToDTO(rpRec)
	allNodes, err := m.listAllNodes(ctx)
	if err != nil {
		return BuiltinSnapshotArtifact{}, err
	}
	resolver := m.buildNodeSecretResolver()
	scrub := func(s string, extras ...string) string {
		return m.scrubWithExtras(s, extras)
	}
	compiler := singBoxCompiler{
		mobile:            false,
		forSidecar:        true,
		homeDir:           m.homeDir,
		customSingBoxPath: strings.TrimSpace(customSingBoxPath),
	}
	art, err := compiler.Compile(ctx, profile, routing, allNodes, resolver, scrub)
	if err != nil {
		wipeSecrets(art.ExtraSecrets)
		clear(art.Content)
		return BuiltinSnapshotArtifact{}, err
	}
	return BuiltinSnapshotArtifact{
		ConfigJSON:     art.Content,
		ExtraSecrets:   art.ExtraSecrets,
		ProfileID:      profile.ID,
		ProfileName:    profile.Name,
		PublishVersion: profile.PublishVersion,
		NodeCount:      art.Preview.NodeCount,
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

func resolveTunInterfaceName(targetOS, configured string) string {
	goos := strings.ToLower(strings.TrimSpace(targetOS))
	if goos == "" {
		goos = runtime.GOOS
	}
	name := strings.TrimSpace(configured)
	switch goos {
	case "windows":
		if name == "" {
			return "RouteHelmTun"
		}
		return name
	case "linux":
		if name == "" {
			return "rhtun0"
		}
		return name
	case "darwin":
		if reDarwinUtunInterface.MatchString(name) {
			return name
		}
		return ""
	default:
		return name
	}
}

func resolveTunStack(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "system", "gvisor", "mixed":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return defaultSidecarTunStack
	}
}

func buildTunExcludeAddresses(enableIPv6 bool, bypassCIDRs []string) []string {
	base := []string{
		"127.0.0.0/8",
		"169.254.0.0/16",
		"224.0.0.0/4",
		"255.255.255.255/32",
	}
	if enableIPv6 {
		base = append(base, "::1/128", "fe80::/10", "ff00::/8")
	}
	seen := make(map[string]struct{}, len(base)+len(bypassCIDRs))
	out := make([]string, 0, len(base)+len(bypassCIDRs))
	add := func(c string) {
		trimmed := strings.TrimSpace(c)
		if trimmed == "" {
			return
		}
		if _, dup := seen[trimmed]; dup {
			return
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	for _, c := range base {
		add(c)
	}
	for _, c := range bypassCIDRs {
		add(c)
	}
	return out
}

func buildTunExcludeProcesses(userProcesses []string) []string {
	defaults := []string{
		"routehelm.exe",
		"routehelm",
		"routehelm-service.exe",
		"routehelm-service",
	}
	seen := make(map[string]struct{}, len(defaults)+len(userProcesses))
	out := make([]string, 0, len(defaults)+len(userProcesses))
	add := func(p string) {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	for _, p := range defaults {
		add(p)
	}
	for _, p := range userProcesses {
		add(p)
	}
	return out
}

func sanitizeSidecarInbounds(doc map[string]any, mixedHost string, mixedPort int, opts SidecarCompileOptions, bypassCIDRs []string) (string, string) {
	mixedIn := map[string]any{
		"type":        "mixed",
		"tag":         "mixed-in",
		"listen":      mixedHost,
		"listen_port": mixedPort,
	}
	if !opts.TunEnabled {
		doc["inbounds"] = []any{mixedIn}
		return "", ""
	}

	tunStack := resolveTunStack(opts.TunStack)
	tunMTU := opts.TunMTU
	if tunMTU <= 0 {
		tunMTU = defaultSidecarTunMTU
	}
	tunAddr := strings.TrimSpace(opts.TunAddress)
	if tunAddr == "" {
		tunAddr = defaultSidecarTunAddr
	}
	addresses := []string{tunAddr}
	if opts.TunEnableIPv6 {
		addresses = append(addresses, defaultSidecarTunAddrV6)
	}
	tunIface := resolveTunInterfaceName(opts.TargetOS, opts.TunInterfaceName)
	tunIn := map[string]any{
		"type":                  "tun",
		"tag":                   "tun-in",
		"address":               addresses,
		"mtu":                   tunMTU,
		"auto_route":            opts.TunAutoRoute,
		"strict_route":          opts.TunStrictRoute,
		"stack":                 tunStack,
		"route_exclude_address": buildTunExcludeAddresses(opts.TunEnableIPv6, bypassCIDRs),
	}
	if tunIface != "" {
		tunIn["interface_name"] = tunIface
	}
	doc["inbounds"] = []any{mixedIn, tunIn}
	return tunIface, tunStack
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
		for _, key := range []string{"detour", "download_detour", "external_ui_download_detour"} {
			if det, ok := x[key].(string); ok {
				d := strings.TrimSpace(det)
				if strings.EqualFold(d, "direct") || (directTag != "" && strings.EqualFold(d, directTag)) {
					delete(x, key)
				}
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

func sanitizeSidecarRuleSets(doc map[string]any, mirrorURL, ruleSetCacheDir string) []string {
	routeObj, ok := doc["route"].(map[string]any)
	if !ok || routeObj == nil {
		return nil
	}
	ruleSets, ok := routeObj["rule_set"].([]any)
	if !ok {
		return nil
	}
	hasRemote := false
	seenURLs := make(map[string]struct{})
	var remoteURLs []string
	for _, item := range ruleSets {
		rs, ok := item.(map[string]any)
		if !ok {
			continue
		}
		delete(rs, "download_detour")
		if strings.EqualFold(strings.TrimSpace(strFromAny(rs["type"])), "remote") {
			delete(rs, "http_client")
			origURL := strings.TrimSpace(strFromAny(rs["url"]))
			if origURL != "" {
				if _, dup := seenURLs[origURL]; !dup {
					seenURLs[origURL] = struct{}{}
					remoteURLs = append(remoteURLs, origURL)
				}
				if ruleSetCacheDir != "" {
					if localPath, _, cached := proxy.LookupCachedRuleSet(ruleSetCacheDir, origURL); cached {
						format := strings.TrimSpace(strFromAny(rs["format"]))
						if format == "" {
							format = "binary"
						}
						rs["type"] = "local"
						rs["format"] = format
						rs["path"] = localPath
						delete(rs, "url")
						delete(rs, "update_interval")
						continue
					}
				}
			}
			hasRemote = true
			if mirrorURL != "" && origURL != "" {
				rs["url"] = rewriteSidecarRuleSetMirrorURL(origURL, mirrorURL)
			}
		}
	}
	if hasRemote {
		routeObj["default_http_client"] = ensureDirectHTTPClient(doc)
		doc["route"] = routeObj
	}
	return remoteURLs
}

func ensureTunDNSSection(doc map[string]any) {
	dnsObj, _ := doc["dns"].(map[string]any)
	if dnsObj != nil {
		if servers, ok := dnsObj["servers"].([]any); ok && len(servers) > 0 {
			return
		}
	}
	doc["dns"] = map[string]any{
		"servers": []any{
			map[string]any{
				"type": "local",
				"tag":  "dns_direct",
			},
		},
		"final": "dns_direct",
	}
}

func ensureDirectHTTPClient(doc map[string]any) string {
	clients, _ := doc["http_clients"].([]any)
	usedTags := make(map[string]bool, len(clients))
	for _, item := range clients {
		hc, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tag := strings.TrimSpace(strFromAny(hc["tag"]))
		if tag == "" {
			continue
		}
		usedTags[tag] = true
		if tag == "rh-http-direct" && strings.TrimSpace(strFromAny(hc["detour"])) == "" {
			return tag
		}
	}
	tag := "rh-http-direct"
	for suffix := 1; usedTags[tag]; suffix++ {
		tag = fmt.Sprintf("rh-http-direct-%d", suffix)
	}
	clients = append(clients, map[string]any{
		"tag": tag,
	})
	doc["http_clients"] = clients
	return tag
}

func rewriteSidecarRuleSetMirrorURL(rawURL, mirrorURL string) string {
	mirror := strings.TrimRight(strings.TrimSpace(mirrorURL), "/")
	if mirror == "" {
		return rawURL
	}
	lowerURL := strings.ToLower(rawURL)
	if !strings.HasPrefix(lowerURL, "https://raw.githubusercontent.com/") &&
		!strings.HasPrefix(lowerURL, "https://github.com/") {
		return rawURL
	}
	if strings.Contains(mirror, "{url}") {
		return strings.ReplaceAll(mirror, "{url}", rawURL)
	}
	if strings.HasSuffix(strings.ToLower(mirror), "/releases/download") {
		return rawURL
	}
	return mirror + "/" + rawURL
}

func migrateSimpleLegacyDNSServers(doc map[string]any) {
	dnsObj, ok := doc["dns"].(map[string]any)
	if !ok || dnsObj == nil {
		return
	}
	servers, ok := dnsObj["servers"].([]any)
	if !ok {
		return
	}
	for _, item := range servers {
		srv, ok := item.(map[string]any)
		if !ok {
			continue
		}
		addrVal, hasAddr := srv["address"]
		if !hasAddr || strings.TrimSpace(strFromAny(srv["type"])) != "" {
			continue
		}
		addr := strings.TrimSpace(strFromAny(addrVal))
		if strings.EqualFold(addr, "local") {
			srv["type"] = "local"
			delete(srv, "address")
			delete(srv, "address_resolver")
			continue
		}
		if ip, err := netip.ParseAddr(strings.Trim(addr, "[]")); err == nil {
			srv["type"] = "udp"
			srv["server"] = ip.Unmap().String()
			delete(srv, "address")
			delete(srv, "address_resolver")
		}
	}
}

func injectSidecarExperimental(doc map[string]any, sourceKind, clashAPIAddr, clashAPISecret, defaultMode, cacheFilePath string) error {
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
	delete(clashAPI, "external_ui")
	delete(clashAPI, "external_ui_download_url")
	delete(clashAPI, "external_ui_download_detour")
	if clashAPIAddr != "" {
		clashAPI["external_controller"] = clashAPIAddr
	}
	if clashAPISecret != "" {
		clashAPI["secret"] = clashAPISecret
	} else {
		delete(clashAPI, "secret")
	}

	resolvedDefaultMode, err := resolveSidecarDefaultMode(doc, sourceKind, defaultMode, strFromAny(clashAPI["default_mode"]))
	if err != nil {
		return err
	}
	if resolvedDefaultMode != "" {
		clashAPI["default_mode"] = resolvedDefaultMode
	} else {
		delete(clashAPI, "default_mode")
	}
	exp["clash_api"] = clashAPI

	if cacheFilePath != "" {
		cacheFile := map[string]any{}
		if existing, ok := exp["cache_file"].(map[string]any); ok {
			for k, v := range existing {
				cacheFile[k] = v
			}
		}
		cacheFile["enabled"] = true
		cacheFile["path"] = cacheFilePath
		exp["cache_file"] = cacheFile
	}
	doc["experimental"] = exp
	return nil
}

// collectDocClashModes scans route.rules and dns.rules (including nested logical rules)
// for non-empty clash_mode strings, preserving first-seen canonical casing.
func collectDocClashModes(doc map[string]any) []string {
	if doc == nil {
		return nil
	}
	var modes []string
	seen := make(map[string]struct{})
	addMode := func(raw string) {
		m := strings.TrimSpace(raw)
		if m == "" {
			return
		}
		if _, exists := seen[m]; exists {
			return
		}
		seen[m] = struct{}{}
		modes = append(modes, m)
	}

	var walkRules func(rules []any)
	walkRules = func(rules []any) {
		for _, item := range rules {
			rule, ok := item.(map[string]any)
			if !ok || rule == nil {
				continue
			}
			if cm, ok := rule["clash_mode"].(string); ok {
				addMode(cm)
			}
			if nested, ok := rule["rules"].([]any); ok {
				walkRules(nested)
			}
		}
	}

	if routeObj, ok := doc["route"].(map[string]any); ok && routeObj != nil {
		if rules, ok := routeObj["rules"].([]any); ok {
			walkRules(rules)
		}
	}
	if dnsObj, ok := doc["dns"].(map[string]any); ok && dnsObj != nil {
		if rules, ok := dnsObj["rules"].([]any); ok {
			walkRules(rules)
		}
	}
	return modes
}

func resolveSidecarDefaultMode(doc map[string]any, sourceKind, requestedMode, existingDefaultMode string) (string, error) {
	req := strings.TrimSpace(requestedMode)
	existing := strings.TrimSpace(existingDefaultMode)
	docModes := collectDocClashModes(doc)

	matchCanonical := func(target string, candidates []string) (string, bool) {
		for _, c := range candidates {
			if strings.EqualFold(c, target) {
				return c, true
			}
		}
		return "", false
	}

	if sourceKind == "external_file" {
		if req != "" {
			if canonical, ok := matchCanonical(req, docModes); ok {
				return canonical, nil
			}
			if existing != "" && strings.EqualFold(existing, req) {
				return existing, nil
			}
		}
		if existing != "" {
			return existing, nil
		}
		return "", nil
	}

	// subscription_profile: preserve canonical casing matching doc modes or ["Rule", "Global", "Direct"].
	if req == "" {
		if existing != "" {
			return existing, nil
		}
		return "Rule", nil
	}
	if canonical, ok := matchCanonical(req, docModes); ok {
		return canonical, nil
	}
	if existing != "" && strings.EqualFold(existing, req) {
		return existing, nil
	}
	if canonical, ok := matchCanonical(req, []string{"Rule", "Global", "Direct"}); ok {
		return canonical, nil
	}
	return "", fmt.Errorf("%w: unsupported defaultMode %q", ErrInvalidInput, requestedMode)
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

func injectAntiLoopRouteRules(doc map[string]any, directTag string, bypassCIDRs, bypassDomains []string, opts SidecarCompileOptions) {
	routeObj, _ := doc["route"].(map[string]any)
	if routeObj == nil {
		routeObj = map[string]any{
			"final": directTag,
		}
	}
	if opts.TunEnabled {
		routeObj["auto_detect_interface"] = true
	} else {
		delete(routeObj, "auto_detect_interface")
	}

	existingRules, _ := routeObj["rules"].([]any)
	prefixEnd := 0
	hasSniff := false
	hasHijackDNS := false
	for prefixEnd < len(existingRules) {
		rule, ok := existingRules[prefixEnd].(map[string]any)
		if !ok {
			break
		}
		act := strings.ToLower(strings.TrimSpace(strFromAny(rule["action"])))
		if act == "sniff" {
			hasSniff = true
			prefixEnd++
			continue
		}
		if act == "hijack-dns" {
			hasHijackDNS = true
			prefixEnd++
			continue
		}
		break
	}

	var tunPrefix []any
	if opts.TunEnabled {
		if !hasSniff {
			tunPrefix = append(tunPrefix, map[string]any{"action": "sniff"})
		}
		if !hasHijackDNS {
			tunPrefix = append(tunPrefix, map[string]any{"protocol": "dns", "action": "hijack-dns"})
		}
	}

	antiLoopRules := make([]any, 0, 4)
	if opts.TunEnabled {
		antiLoopRules = append(antiLoopRules, map[string]any{
			"process_name": buildTunExcludeProcesses(opts.TunExcludeProcesses),
			"outbound":     directTag,
		})
	}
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

	merged := make([]any, 0, len(existingRules)+len(tunPrefix)+len(antiLoopRules))
	merged = append(merged, existingRules[:prefixEnd]...)
	merged = append(merged, tunPrefix...)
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

func findOrEnsureDirectDNSTag(dnsObj map[string]any) string {
	servers, _ := dnsObj["servers"].([]any)
	usedTags := make(map[string]bool, len(servers))
	var (
		directDNSTag   string
		fallbackDirect string
	)
	for _, item := range servers {
		srv, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tag := strings.TrimSpace(strFromAny(srv["tag"]))
		if tag != "" {
			usedTags[tag] = true
		}
		if tag == "" {
			continue
		}
		if strings.TrimSpace(strFromAny(srv["detour"])) != "" {
			continue
		}
		tp := strings.ToLower(strings.TrimSpace(strFromAny(srv["type"])))
		if tp == "fakeip" || tp == "rcode" || tp == "hosts" {
			continue
		}
		if strings.EqualFold(tag, "dns_direct") || tp == "local" {
			directDNSTag = tag
			break
		}
		if fallbackDirect == "" {
			fallbackDirect = tag
		}
	}

	if directDNSTag == "" {
		directDNSTag = fallbackDirect
	}
	if directDNSTag == "" {
		tag := "rh-dns-direct"
		for suffix := 1; usedTags[tag]; suffix++ {
			tag = fmt.Sprintf("rh-dns-direct-%d", suffix)
		}
		servers = append(servers, map[string]any{
			"type": "local",
			"tag":  tag,
		})
		dnsObj["servers"] = servers
		directDNSTag = tag
	}
	return directDNSTag
}

func injectAntiLoopDNSRules(doc map[string]any, bypassDomains []string) {
	if len(bypassDomains) == 0 {
		return
	}
	dnsObj, ok := doc["dns"].(map[string]any)
	if !ok || dnsObj == nil {
		return
	}

	directDNSTag := findOrEnsureDirectDNSTag(dnsObj)

	existingRules, _ := dnsObj["rules"].([]any)
	antiLoopDNSRule := map[string]any{
		"domain": bypassDomains,
		"server": directDNSTag,
	}
	merged := make([]any, 0, len(existingRules)+1)
	merged = append(merged, antiLoopDNSRule)
	merged = append(merged, existingRules...)
	dnsObj["rules"] = merged
	doc["dns"] = dnsObj
}

func ensureSidecarDefaultDomainResolver(doc map[string]any) {
	dnsObj, ok := doc["dns"].(map[string]any)
	if !ok || dnsObj == nil {
		return
	}
	servers, _ := dnsObj["servers"].([]any)
	if len(servers) == 0 {
		return
	}
	routeObj, ok := doc["route"].(map[string]any)
	if !ok || routeObj == nil {
		return
	}
	if routeObj["default_domain_resolver"] != nil {
		if s, ok := routeObj["default_domain_resolver"].(string); !ok || strings.TrimSpace(s) != "" {
			return
		}
	}
	routeObj["default_domain_resolver"] = findOrEnsureDirectDNSTag(dnsObj)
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

func extractSnapshotOutboundSecrets(doc map[string]any) []string {
	raw, ok := doc["outbounds"].([]any)
	if !ok {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch node := v.(type) {
		case map[string]any:
			for k, val := range node {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "password", "uuid", "private_key", "auth_str", "token", "short_id", "pre_shared_key", "secret":
					if s, ok := val.(string); ok {
						if clean := strings.TrimSpace(s); clean != "" && clean != "info" {
							if _, dup := seen[clean]; !dup {
								seen[clean] = struct{}{}
								out = append(out, clean)
							}
						}
					}
				default:
					walk(val)
				}
			}
		case []any:
			for _, elem := range node {
				walk(elem)
			}
		}
	}
	walk(raw)
	return out
}
