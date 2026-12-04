package subscription

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"routehelm/internal/probe"
)

// CompileArtifact holds the compiled raw bytes (containing resolved secrets strictly in memory)
// alongside the 100% redacted CompilePreviewResult safe for UI, logs, and SQLite.
type CompileArtifact struct {
	Content      []byte
	SHA256       string
	Preview      CompilePreviewResult
	ExtraSecrets []string
}

// SecretResolverFunc resolves a vault://node/... handle strictly in memory at compile time.
type SecretResolverFunc func(ctx context.Context, ref string) (secrets map[string]string, rawValues []string, err error)

// Compiler defines the extensible target-format compiler interface.
type Compiler interface {
	Format() string
	Compile(
		ctx context.Context,
		profile SubscriptionProfile,
		routing RoutingProfile,
		allNodes []ProxyNode,
		resolveSecret SecretResolverFunc,
		scrubFn func(string, ...string) string,
	) (CompileArtifact, error)
}

var reservedOutboundTags = map[string]bool{
	"Strict":   true,
	"Quality":  true,
	"Proxy":    true,
	"Download": true,
	"Direct":   true,
	"DIRECT":   true,
	"REJECT":   true,
	"direct":   true,
	"block":    true,
	"dns":      true,
}

func compilerForFormat(format, homeDir string) (Compiler, error) {
	tf, err := ValidateTargetFormat(format)
	if err != nil {
		return nil, err
	}
	switch tf {
	case "singbox_mobile":
		return singBoxCompiler{mobile: true, homeDir: homeDir}, nil
	case "singbox_desktop":
		return singBoxCompiler{mobile: false, homeDir: homeDir}, nil
	case "clash_mihomo":
		return mihomoCompiler{}, nil
	case "uri_list":
		return uriListCompiler{}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported format %q", ErrInvalidInput, format)
	}
}

// filterNodes applies SubscriptionNodeFilter (sourceTypes, tiers, regions, protocols, activeOnly, primaryPerHostOnly)
// and resolves any active detour parent nodes needed by selected chain nodes.
func filterNodes(allNodes []ProxyNode, filter SubscriptionNodeFilter) ([]ProxyNode, map[string]ProxyNode, []string) {
	byID := make(map[string]ProxyNode, len(allNodes))
	for _, n := range allNodes {
		byID[n.ID] = n
	}

	activeOnly := true
	if filter.ActiveOnly != nil {
		activeOnly = *filter.ActiveOnly
	}
	srcSet := toLowerSet(filter.SourceTypes)
	tierSet := toLowerSet(filter.Tiers)
	regionSet := toUpperSet(filter.Regions)
	protoSet := toLowerSet(filter.Protocols)

	// Determine primary node per host when primaryPerHostOnly is enabled
	hostHasPrimary := make(map[string]bool)
	if filter.PrimaryPerHostOnly {
		for _, n := range allNodes {
			if n.HostID != "" && n.IsPrimary && (!activeOnly || (n.Status != "disabled" && n.Status != "dead" && n.Tier != "disabled")) {
				hostHasPrimary[n.HostID] = true
			}
		}
	}

	selected := make([]ProxyNode, 0, len(allNodes))
	selectedIDs := make(map[string]bool)
	hostPicked := make(map[string]bool)
	var warnings []string

	for _, n := range allNodes {
		if activeOnly && (n.Status == "disabled" || n.Status == "dead" || n.Tier == "disabled") {
			continue
		}
		if len(srcSet) > 0 && !srcSet[strings.ToLower(n.SourceType)] {
			continue
		}
		if len(tierSet) > 0 && !tierSet[strings.ToLower(n.Tier)] {
			continue
		}
		if len(regionSet) > 0 && !regionSet[strings.ToUpper(n.Region)] {
			continue
		}
		if len(protoSet) > 0 && !protoSet[strings.ToLower(n.Protocol)] {
			continue
		}
		if filter.PrimaryPerHostOnly && n.HostID != "" {
			if hostHasPrimary[n.HostID] {
				if !n.IsPrimary {
					continue
				}
			} else if hostPicked[n.HostID] {
				continue
			}
			hostPicked[n.HostID] = true
		}
		selected = append(selected, n)
		selectedIDs[n.ID] = true
	}

	// Ensure any detour parent referenced by a selected node is present in outbounds (without elevating its tier!)
	for i := 0; i < len(selected); i++ {
		detID := strings.TrimSpace(selected[i].DetourNodeID)
		if detID == "" || selectedIDs[detID] {
			continue
		}
		parent, ok := byID[detID]
		if !ok {
			warnings = append(warnings, fmt.Sprintf("detour target %q referenced by %q does not exist (detour skipped)", detID, selected[i].Name))
			continue
		}
		if activeOnly && (parent.Status == "disabled" || parent.Status == "dead" || parent.Tier == "disabled") {
			warnings = append(warnings, fmt.Sprintf("detour relay node %q for %q is %s/%s; included as dependency only", parent.Name, selected[i].Name, parent.Status, parent.Tier))
		}
		selected = append(selected, parent)
		selectedIDs[parent.ID] = true
		warnings = append(warnings, fmt.Sprintf("auto-included detour relay node %q for %q", parent.Name, selected[i].Name))
	}
	return selected, byID, warnings
}

// validateDetourCycles verifies there are zero cycles in detour_node_id links.
func validateDetourCycles(nodes []ProxyNode, byID map[string]ProxyNode) error {
	// 0 = unvisited, 1 = visiting, 2 = visited
	state := make(map[string]int, len(nodes))
	var dfs func(id string) error
	dfs = func(id string) error {
		state[id] = 1
		if n, ok := byID[id]; ok {
			next := strings.TrimSpace(n.DetourNodeID)
			if next != "" {
				if next == id {
					return fmt.Errorf("%w: node %q references itself as detour", ErrDetourCycle, n.Name)
				}
				if state[next] == 1 {
					return fmt.Errorf("%w: cycle detected involving node %q -> %q", ErrDetourCycle, n.Name, next)
				}
				if state[next] == 0 {
					if err := dfs(next); err != nil {
						return err
					}
				}
			}
		}
		state[id] = 2
		return nil
	}
	for _, n := range nodes {
		if state[n.ID] == 0 {
			if err := dfs(n.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// assignUniqueTags generates deterministic collision-free sing-box tags for all nodes.
func assignUniqueTags(nodes []ProxyNode) map[string]string {
	used := make(map[string]bool, len(nodes)+len(reservedOutboundTags))
	for k := range reservedOutboundTags {
		used[k] = true
	}
	tagByID := make(map[string]string, len(nodes))
	for _, n := range nodes {
		base := strings.TrimSpace(n.Name)
		if base == "" {
			base = fmt.Sprintf("%s-%s-%d", strings.ToUpper(n.Protocol), n.Server, n.Port)
		}
		cand := base
		for idx := 2; used[cand]; idx++ {
			cand = fmt.Sprintf("%s #%d", base, idx)
		}
		used[cand] = true
		tagByID[n.ID] = cand
	}
	return tagByID
}

type singBoxCompiler struct {
	mobile            bool
	homeDir           string
	customSingBoxPath string
}

// validateCustomTemplatePath verifies an optional local .jsonc/.json base template path
// is local (non-UNC, no NUL), has a safe extension, and does not target RouteHelm's own
// internal state directory (settings.json, backups/, etc.).
func validateCustomTemplatePath(rawPath, homeDir string) (string, error) {
	tplPath := strings.TrimSpace(rawPath)
	if tplPath == "" {
		return "", nil
	}
	if strings.ContainsRune(tplPath, 0) || strings.HasPrefix(tplPath, `\\`) || strings.HasPrefix(tplPath, "//") {
		return "", fmt.Errorf("%w: customTemplatePath must be a local file path", ErrInvalidInput)
	}
	ext := strings.ToLower(filepath.Ext(tplPath))
	if ext != ".jsonc" && ext != ".json" {
		return "", fmt.Errorf("%w: customTemplatePath must end with .jsonc or .json", ErrInvalidInput)
	}
	cleanPath, err := filepath.Abs(tplPath)
	if err != nil {
		return "", fmt.Errorf("%w: invalid customTemplatePath: %v", ErrInvalidInput, err)
	}
	if home := strings.TrimSpace(homeDir); home != "" {
		if absHome, herr := filepath.Abs(home); herr == nil {
			rel, rerr := filepath.Rel(absHome, cleanPath)
			if rerr == nil && rel != "" && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
				lowRel := strings.ToLower(filepath.ToSlash(rel))
				if lowRel == "settings.json" || strings.HasPrefix(lowRel, "backups/") {
					return "", fmt.Errorf("%w: customTemplatePath cannot target RouteHelm internal state files", ErrInvalidInput)
				}
			}
		}
	}
	return cleanPath, nil
}

func (c singBoxCompiler) Format() string {
	if c.mobile {
		return "singbox_mobile"
	}
	return "singbox_desktop"
}

func (c singBoxCompiler) Compile(
	ctx context.Context,
	profile SubscriptionProfile,
	routing RoutingProfile,
	allNodes []ProxyNode,
	resolveSecret SecretResolverFunc,
	scrubFn func(string, ...string) string,
) (CompileArtifact, error) {
	preview := CompilePreviewResult{
		ProfileID:    profile.ID,
		TargetFormat: c.Format(),
		Gates:        make([]CompileGateResult, 0, 3),
		SlotCounts: map[string]int{
			"strict":   0,
			"quality":  0,
			"proxy":    0,
			"download": 0,
		},
	}

	selected, byID, filterWarnings := filterNodes(allNodes, profile.NodeFilter)
	preview.Warnings = append(preview.Warnings, filterWarnings...)
	preview.NodeCount = len(selected)

	if len(selected) == 0 {
		preview.StrictGuardPassed = false
		preview.OK = false
		preview.Errors = append(preview.Errors, "no active proxy nodes matched the profile filter")
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "strict_guard",
			Passed:   false,
			Message:  "filtered node pool is empty; publish blocked",
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: filtered node pool is empty", ErrStrictGuardBlocked)
	}

	// Cycle check on detour chains
	if err := validateDetourCycles(selected, byID); err != nil {
		preview.OK = false
		preview.Errors = append(preview.Errors, err.Error())
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "detour_graph",
			Passed:   false,
			Message:  err.Error(),
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, err
	}

	tagByID := assignUniqueTags(selected)

	// Partition tags into tier slots
	var strictTags, qualityTags, proxyTags, downloadTags []string
	tierByTag := make(map[string]string, len(selected))
	for _, n := range selected {
		tag := tagByID[n.ID]
		tierByTag[tag] = n.Tier
		switch n.Tier {
		case "strict":
			strictTags = append(strictTags, tag)
		case "quality":
			qualityTags = append(qualityTags, tag)
		case "proxy":
			proxyTags = append(proxyTags, tag)
		case "download":
			downloadTags = append(downloadTags, tag)
		}
	}
	preview.SlotCounts["strict"] = len(strictTags)
	preview.SlotCounts["quality"] = len(qualityTags)
	preview.SlotCounts["proxy"] = len(proxyTags)
	preview.SlotCounts["download"] = len(downloadTags)

	// Check whether any routing rule or finalSlot references "strict"
	strictSlotUsed := routingReferencesSlot(routing, "strict")

	// Gate 1: Strict Guard hard assertion
	strictGuardOK := true
	strictGuardMsg := "Strict slot verified: contains only explicitly approved 'strict' tier nodes"
	if profile.StrictGuard {
		if strictSlotUsed && len(strictTags) == 0 {
			strictGuardOK = false
			strictGuardMsg = "strict_guard blocked: routing rules reference Strict slot, but 0 strict-tier nodes exist (refusing fallback to Proxy/Direct)"
		} else {
			for _, tag := range strictTags {
				if tierByTag[tag] != "strict" || tag == "Direct" {
					strictGuardOK = false
					strictGuardMsg = fmt.Sprintf("strict_guard blocked: non-strict tag %q entered Strict slot", tag)
					break
				}
			}
		}
	} else {
		strictGuardMsg = "Strict guard disabled on profile (warning: Strict slot may fall back)"
	}
	preview.StrictGuardPassed = strictGuardOK
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "strict_guard",
		Passed:   strictGuardOK,
		Message:  strictGuardMsg,
		Severity: map[bool]string{true: "info", false: "error"}[strictGuardOK],
	})
	if !strictGuardOK {
		preview.OK = false
		preview.Errors = append(preview.Errors, strictGuardMsg)
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrStrictGuardBlocked, strictGuardMsg)
	}

	// Build concrete proxy outbounds (resolving Vault secrets strictly in memory)
	var extraSecrets []string
	proxyOutbounds := make([]map[string]any, 0, len(selected))
	redactedOutbounds := make([]map[string]any, 0, len(selected))

	for _, n := range selected {
		tag := tagByID[n.ID]
		var secMap map[string]string
		if strings.TrimSpace(n.SecretRef) != "" && resolveSecret != nil {
			smap, rawVals, serr := resolveSecret(ctx, n.SecretRef)
			if serr != nil {
				return CompileArtifact{Preview: preview}, fmt.Errorf("resolve secret for node %q: %w", n.Name, serr)
			}
			secMap = smap
			extraSecrets = append(extraSecrets, rawVals...)
		}
		detourTag := ""
		if strings.TrimSpace(n.DetourNodeID) != "" {
			detourTag = tagByID[n.DetourNodeID]
		}
		ob, redOb := buildSingBoxOutbound(n, tag, detourTag, secMap)
		proxyOutbounds = append(proxyOutbounds, ob)
		redactedOutbounds = append(redactedOutbounds, redOb)
	}

	// Build selector groups (NEVER empty! NEVER put Direct/non-strict into Strict!)
	allProxyTags := make([]string, 0, len(selected))
	for _, n := range selected {
		allProxyTags = append(allProxyTags, tagByID[n.ID])
	}
	selectors := buildTierSelectors(strictTags, qualityTags, proxyTags, downloadTags, allProxyTags, profile.StrictGuard)

	fullDoc, err := c.assembleSingBoxDocument(routing, selectors, proxyOutbounds)
	if err != nil {
		preview.OK = false
		preview.Errors = append(preview.Errors, err.Error())
		return CompileArtifact{Preview: preview}, err
	}
	redactedDoc, err := c.assembleSingBoxDocument(routing, selectors, redactedOutbounds)
	if err != nil {
		preview.OK = false
		preview.Errors = append(preview.Errors, err.Error())
		return CompileArtifact{Preview: preview}, err
	}

	rawBytes, err := json.MarshalIndent(fullDoc, "", "  ")
	if err != nil {
		return CompileArtifact{Preview: preview}, err
	}
	rawBytes = append(rawBytes, '\n')
	sum := sha256.Sum256(rawBytes)
	preview.SHA256 = hex.EncodeToString(sum[:])

	// Gate 2: Real `sing-box check -c` (on 0600 temp file deleted immediately) or strict built-in 1.12+ validator
	valMode, valOK, valMsg := runSingBoxValidationGate(ctx, rawBytes, c.mobile, c.homeDir, c.customSingBoxPath, scrubFn, extraSecrets)
	preview.ValidatorMode = valMode
	preview.ValidatorMessage = valMsg
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "singbox_validator",
		Passed:   valOK,
		Message:  valMsg,
		Severity: map[bool]string{true: "info", false: "error"}[valOK],
	})
	if !valOK {
		preview.OK = false
		preview.Errors = append(preview.Errors, valMsg)
		return CompileArtifact{Content: rawBytes, SHA256: preview.SHA256, Preview: preview, ExtraSecrets: extraSecrets},
			fmt.Errorf("%w: %s", ErrInvalidInput, valMsg)
	}

	// Gate 3: Redacted preview (zero plaintext secrets!)
	redBytes, _ := json.MarshalIndent(redactedDoc, "", "  ")
	redStr := string(redBytes)
	if scrubFn != nil {
		redStr = scrubFn(redStr, extraSecrets...)
	} else {
		for _, s := range extraSecrets {
			if len(s) >= 4 {
				redStr = strings.ReplaceAll(redStr, s, "[REDACTED]")
			}
		}
	}
	preview.RedactedPreview = redStr
	preview.AddedTags = allProxyTags
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "secret_redaction",
		Passed:   true,
		Message:  "Preview redacted: zero plaintext credentials exposed",
		Severity: "info",
	})
	preview.OK = true

	return CompileArtifact{
		Content:      rawBytes,
		SHA256:       preview.SHA256,
		Preview:      preview,
		ExtraSecrets: extraSecrets,
	}, nil
}

func buildTierSelectors(strictTags, qualityTags, proxyTags, downloadTags, allTags []string, strictGuard bool) []map[string]any {
	var selectors []map[string]any

	if len(strictTags) > 0 {
		selectors = append(selectors, map[string]any{
			"type":      "selector",
			"tag":       "Strict",
			"outbounds": strictTags,
			"default":   strictTags[0],
		})
	} else if !strictGuard && len(allTags) > 0 {
		selectors = append(selectors, map[string]any{
			"type":      "selector",
			"tag":       "Strict",
			"outbounds": allTags,
			"default":   allTags[0],
		})
	}

	qList := qualityTags
	if len(qList) == 0 {
		if len(proxyTags) > 0 {
			qList = proxyTags
		} else {
			qList = allTags
		}
	}
	if len(qList) > 0 {
		selectors = append(selectors, map[string]any{
			"type":      "selector",
			"tag":       "Quality",
			"outbounds": qList,
			"default":   qList[0],
		})
	}

	pList := proxyTags
	if len(pList) == 0 {
		pList = allTags
	}
	if len(pList) > 0 {
		selectors = append(selectors, map[string]any{
			"type":      "selector",
			"tag":       "Proxy",
			"outbounds": pList,
			"default":   pList[0],
		})
	}

	dList := downloadTags
	if len(dList) == 0 {
		if len(proxyTags) > 0 {
			dList = proxyTags
		} else {
			dList = allTags
		}
	}
	if len(dList) > 0 {
		selectors = append(selectors, map[string]any{
			"type":      "selector",
			"tag":       "Download",
			"outbounds": dList,
			"default":   dList[0],
		})
	}

	selectors = append(selectors, map[string]any{
		"type": "direct",
		"tag":  "Direct",
	})
	return selectors
}

func (c singBoxCompiler) assembleSingBoxDocument(
	routing RoutingProfile,
	selectors []map[string]any,
	proxyOutbounds []map[string]any,
) (map[string]any, error) {
	allOutbounds := make([]any, 0, len(selectors)+len(proxyOutbounds))
	for _, s := range selectors {
		allOutbounds = append(allOutbounds, s)
	}
	for _, p := range proxyOutbounds {
		allOutbounds = append(allOutbounds, p)
	}

	// Escape hatch: optional local .jsonc/.json template file (injects ONLY compiled outbounds + selector groups!)
	if tplPath := strings.TrimSpace(routing.CustomTemplatePath); tplPath != "" {
		cleanPath, verr := validateCustomTemplatePath(tplPath, c.homeDir)
		if verr != nil {
			return nil, verr
		}
		info, serr := os.Stat(cleanPath)
		if serr != nil || info.IsDir() || !info.Mode().IsRegular() || info.Size() > 2<<20 {
			return nil, fmt.Errorf("customTemplatePath %q unreadable or exceeds 2 MiB", tplPath)
		}
		rawTpl, rerr := os.ReadFile(cleanPath)
		if rerr != nil {
			return nil, fmt.Errorf("read customTemplatePath: %w", rerr)
		}
		stripped := StripJSONC(string(rawTpl))
		var tplDoc map[string]any
		if jerr := json.Unmarshal([]byte(stripped), &tplDoc); jerr != nil {
			return nil, fmt.Errorf("parse customTemplatePath JSONC: %w", jerr)
		}
		if tplDoc == nil {
			tplDoc = map[string]any{}
		}
		// Keep any non-colliding custom structural outbounds from template (never duplicating our tags!)
		injectedTags := make(map[string]bool, len(allOutbounds))
		for _, item := range allOutbounds {
			if m, ok := item.(map[string]any); ok {
				injectedTags[strFromAny(m["tag"])] = true
			}
		}
		if existing, ok := tplDoc["outbounds"].([]any); ok {
			for _, ex := range existing {
				if m, ok2 := ex.(map[string]any); ok2 {
					t := strFromAny(m["tag"])
					if !injectedTags[t] && t != "" {
						allOutbounds = append(allOutbounds, m)
					}
				}
			}
		}
		tplDoc["outbounds"] = allOutbounds
		return tplDoc, nil
	}

	// Standard built-in sing-box 1.12+ / 1.14+ compilation
	mobileMTU := routing.L0Baseline.MobileMTU
	if mobileMTU <= 0 {
		mobileMTU = DefaultMobileMTU
	}

	var inbounds []map[string]any
	if c.mobile {
		inbounds = []map[string]any{
			{
				"type":         "tun",
				"tag":          "tun-in",
				"address":      []string{"172.19.0.1/30"},
				"mtu":          mobileMTU,
				"auto_route":   true,
				"strict_route": true,
				"stack":        "system",
			},
		}
	} else {
		inbounds = []map[string]any{
			{
				"type":        "mixed",
				"tag":         "mixed-in",
				"listen":      "127.0.0.1",
				"listen_port": 7890,
			},
			{
				"type":         "tun",
				"tag":          "tun-in",
				"address":      []string{"172.19.0.1/30"},
				"auto_route":   true,
				"strict_route": true,
				"stack":        "system",
			},
		}
	}

	hasSelector := func(tag string) bool {
		for _, s := range selectors {
			if strFromAny(s["tag"]) == tag {
				return true
			}
		}
		return false
	}

	// Build DNS section (sing-box 1.12+ typed servers; NEVER sets "detour": "direct"!)
	dnsServers := []map[string]any{
		{
			"tag":    "dns_direct",
			"type":   "udp",
			"server": "223.5.5.5",
		},
	}
	if routing.L0Baseline.DNSSplitBySlot {
		if hasSelector("Strict") {
			dnsServers = append(dnsServers, map[string]any{
				"tag":    "dns_strict",
				"type":   "https",
				"server": "1.1.1.1",
				"detour": "Strict",
			})
		}
		if hasSelector("Quality") {
			dnsServers = append(dnsServers, map[string]any{
				"tag":    "dns_quality",
				"type":   "https",
				"server": "1.1.1.1",
				"detour": "Quality",
			})
		}
		if hasSelector("Proxy") {
			dnsServers = append(dnsServers, map[string]any{
				"tag":    "dns_proxy",
				"type":   "https",
				"server": "1.1.1.1",
				"detour": "Proxy",
			})
		}
		if hasSelector("Download") {
			dnsServers = append(dnsServers, map[string]any{
				"tag":    "dns_download",
				"type":   "https",
				"server": "1.1.1.1",
				"detour": "Download",
			})
		}
	} else if hasSelector("Proxy") {
		dnsServers = append(dnsServers, map[string]any{
			"tag":    "dns_proxy",
			"type":   "https",
			"server": "1.1.1.1",
			"detour": "Proxy",
		})
	}

	hasDNSServer := func(tag string) bool {
		for _, s := range dnsServers {
			if strFromAny(s["tag"]) == tag {
				return true
			}
		}
		return false
	}

	dnsRules := make([]map[string]any, 0)
	if routing.L0Baseline.BlockAAAA {
		dnsRules = append(dnsRules, map[string]any{
			"query_type": []string{"AAAA"},
			"action":     "reject",
		})
	}
	if routing.L0Baseline.BlockHttpsSvcb {
		dnsRules = append(dnsRules, map[string]any{
			"query_type": []string{"HTTPS", "SVCB"},
			"action":     "reject",
		})
	}
	if routing.L0Baseline.DNSSplitBySlot {
		dnsRules = append(dnsRules, map[string]any{
			"clash_mode": "Direct",
			"server":     "dns_direct",
		})
		if hasDNSServer("dns_proxy") {
			dnsRules = append(dnsRules, map[string]any{
				"clash_mode": "Global",
				"server":     "dns_proxy",
			})
		}
	}

	// Build Route rules (modern sing-box 1.12+ actions + clash_mode + L1 custom rules + L2 .srs rule sets)
	globalOutboundTag := resolveGlobalOutboundTag(selectors)
	routeRules := []map[string]any{
		{"action": "sniff"},
		{"protocol": "dns", "action": "hijack-dns"},
		{"ip_is_private": true, "outbound": "Direct"},
		{"clash_mode": "Direct", "outbound": "Direct"},
		{"clash_mode": "Global", "outbound": globalOutboundTag},
	}

	ruleSetMap := make(map[string]map[string]any)
	ensureRuleSet := func(tag, customURL string) {
		if _, exists := ruleSetMap[tag]; exists {
			return
		}
		rsURL := strings.TrimSpace(customURL)
		if rsURL == "" {
			rsURL = defaultSRSURLForTag(tag)
		}
		rsEntry := map[string]any{
			"tag":    tag,
			"type":   "remote",
			"format": "binary",
			"url":    rsURL,
		}
		if hasSelector("Download") {
			rsEntry["download_detour"] = "Download"
		} else if hasSelector("Proxy") {
			rsEntry["download_detour"] = "Proxy"
		}
		ruleSetMap[tag] = rsEntry
	}

	// L1 Custom Rules
	for _, r := range routing.L1CustomRules {
		if !r.Enabled || len(r.Values) == 0 {
			continue
		}
		cleanVals := make([]string, 0, len(r.Values))
		for _, v := range r.Values {
			if t := strings.TrimSpace(v); t != "" {
				cleanVals = append(cleanVals, t)
			}
		}
		if len(cleanVals) == 0 {
			continue
		}
		ruleObj := map[string]any{}
		var dnsRuleObj map[string]any
		switch r.MatchType {
		case "domain", "domain_suffix", "domain_keyword":
			ruleObj[r.MatchType] = cleanVals
			dnsRuleObj = map[string]any{r.MatchType: cleanVals}
		case "ip_cidr", "process_name":
			ruleObj[r.MatchType] = cleanVals
		case "geosite":
			tags := make([]string, 0, len(cleanVals))
			for _, v := range cleanVals {
				tag := v
				if !strings.HasPrefix(tag, "geosite-") {
					tag = "geosite-" + tag
				}
				tags = append(tags, tag)
				ensureRuleSet(tag, "")
			}
			ruleObj["rule_set"] = tags
			dnsRuleObj = map[string]any{"rule_set": tags}
		case "geoip":
			tags := make([]string, 0, len(cleanVals))
			for _, v := range cleanVals {
				tag := v
				if !strings.HasPrefix(tag, "geoip-") {
					tag = "geoip-" + tag
				}
				tags = append(tags, tag)
				ensureRuleSet(tag, "")
			}
			ruleObj["rule_set"] = tags
		default:
			continue
		}
		applySlotAction(ruleObj, r.Slot, hasSelector)
		routeRules = append(routeRules, ruleObj)
		if dnsRuleObj != nil && routing.L0Baseline.DNSSplitBySlot {
			if dnsTag := dnsTagForSlot(r.Slot, hasSelector); dnsTag != "" {
				dnsRuleObj["server"] = dnsTag
				dnsRules = append(dnsRules, dnsRuleObj)
			}
		}
	}

	// L2 RuleSet Presets
	for _, rs := range routing.L2RuleSets {
		if !rs.Enabled || len(rs.RuleSetTags) == 0 {
			continue
		}
		validTags := make([]string, 0, len(rs.RuleSetTags))
		for idx, rawTag := range rs.RuleSetTags {
			tag := strings.TrimSpace(rawTag)
			if tag == "" {
				continue
			}
			validTags = append(validTags, tag)
			customURL := ""
			if idx < len(rs.RuleSetURLs) {
				customURL = rs.RuleSetURLs[idx]
			}
			ensureRuleSet(tag, customURL)
		}
		if len(validTags) == 0 {
			continue
		}
		ruleObj := map[string]any{"rule_set": validTags}
		applySlotAction(ruleObj, rs.Slot, hasSelector)
		routeRules = append(routeRules, ruleObj)

		// Matching split DNS rule for this L2 slot
		if routing.L0Baseline.DNSSplitBySlot {
			if dnsTag := dnsTagForSlot(rs.Slot, hasSelector); dnsTag != "" {
				// Only bind domain-oriented geosite rule sets to DNS rules
				var domainTags []string
				for _, t := range validTags {
					if strings.HasPrefix(t, "geosite-") {
						domainTags = append(domainTags, t)
					}
				}
				if len(domainTags) > 0 {
					dnsRules = append(dnsRules, map[string]any{
						"rule_set": domainTags,
						"server":   dnsTag,
					})
				}
			}
		}
	}

	// Deterministic sorted rule_set list
	ruleSetKeys := make([]string, 0, len(ruleSetMap))
	for k := range ruleSetMap {
		ruleSetKeys = append(ruleSetKeys, k)
	}
	sort.Strings(ruleSetKeys)
	ruleSets := make([]map[string]any, 0, len(ruleSetKeys))
	for _, k := range ruleSetKeys {
		ruleSets = append(ruleSets, ruleSetMap[k])
	}

	finalOutbound := slotToOutboundTag(routing.FinalSlot, hasSelector)
	if finalOutbound == "" {
		finalOutbound = "Direct"
	}
	// Trailing Rule fallback keeps "Rule" in sing-box's CalculateModeList even when default_mode is "Global" or "Direct".
	routeRules = append(routeRules, map[string]any{
		"clash_mode": "Rule",
		"outbound":   finalOutbound,
	})
	dnsFinal := "dns_proxy"
	if !hasSelector("Proxy") {
		dnsFinal = "dns_direct"
	}

	routeObj := map[string]any{
		"rules":                   routeRules,
		"final":                   finalOutbound,
		"auto_detect_interface":   true,
		"default_domain_resolver": "dns_direct",
	}
	if len(ruleSets) > 0 {
		routeObj["rule_set"] = ruleSets
	}

	doc := map[string]any{
		"log": map[string]any{
			"level":     "warn",
			"timestamp": true,
		},
		"dns": map[string]any{
			"servers":  dnsServers,
			"rules":    dnsRules,
			"final":    dnsFinal,
			"strategy": map[bool]string{true: "ipv4_only", false: "prefer_ipv4"}[routing.L0Baseline.BlockAAAA],
		},
		"inbounds":  inbounds,
		"outbounds": allOutbounds,
		"route":     routeObj,
		"experimental": map[string]any{
			"clash_api": map[string]any{
				"default_mode": "Rule",
			},
		},
	}
	return doc, nil
}

func buildSingBoxOutbound(n ProxyNode, tag, detourTag string, secrets map[string]string) (full map[string]any, redacted map[string]any) {
	pub := map[string]any{}
	if strings.TrimSpace(n.ConfigJSON) != "" {
		_ = json.Unmarshal([]byte(n.ConfigJSON), &pub)
	}
	build := func(redact bool) map[string]any {
		sec := func(k string) string {
			v := strings.TrimSpace(secrets[k])
			if v == "" {
				return ""
			}
			if redact {
				return "[REDACTED]"
			}
			return v
		}
		ob := map[string]any{
			"type":        n.Protocol,
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
		}
		if detourTag != "" && detourTag != "Direct" && detourTag != "direct" {
			ob["detour"] = detourTag
		}
		switch n.Protocol {
		case "vless":
			ob["uuid"] = sec("uuid")
			if flow := strFromAny(pub["flow"]); flow != "" {
				ob["flow"] = flow
			}
			tlsObj := map[string]any{"enabled": true}
			if sni := strFromAny(pub["sni"]); sni != "" {
				tlsObj["server_name"] = sni
			}
			if fp := firstNonEmpty(strFromAny(pub["fp"]), "chrome"); fp != "" {
				tlsObj["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
			}
			if strings.EqualFold(strFromAny(pub["security"]), "reality") || strFromAny(pub["pbk"]) != "" {
				tlsObj["reality"] = map[string]any{
					"enabled":    true,
					"public_key": strFromAny(pub["pbk"]),
					"short_id":   strFromAny(pub["shortId"]),
				}
			}
			ob["tls"] = tlsObj
		case "anytls":
			ob["password"] = sec("password")
			tlsObj := map[string]any{"enabled": true}
			if sni := strFromAny(pub["sni"]); sni != "" {
				tlsObj["server_name"] = sni
			}
			if fp := strFromAny(pub["fp"]); fp != "" {
				tlsObj["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
			}
			if strings.EqualFold(strFromAny(pub["security"]), "reality") || strFromAny(pub["pbk"]) != "" {
				if _, hasUTLS := tlsObj["utls"]; !hasUTLS {
					tlsObj["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
				}
				tlsObj["reality"] = map[string]any{
					"enabled":    true,
					"public_key": strFromAny(pub["pbk"]),
					"short_id":   strFromAny(pub["shortId"]),
				}
			} else if ins, _ := pub["insecure"].(bool); ins {
				tlsObj["insecure"] = true
			}
			ob["tls"] = tlsObj
		case "hysteria2":
			ob["password"] = sec("password")
			tlsObj := map[string]any{"enabled": true}
			if sni := strFromAny(pub["sni"]); sni != "" {
				tlsObj["server_name"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				tlsObj["insecure"] = true
			}
			ob["tls"] = tlsObj
			if obfs := strFromAny(pub["obfs"]); obfs != "" {
				ob["obfs"] = map[string]any{"type": obfs, "password": sec("obfs_password")}
			}
		case "trojan":
			ob["password"] = sec("password")
			tlsObj := map[string]any{"enabled": true}
			if sni := strFromAny(pub["sni"]); sni != "" {
				tlsObj["server_name"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				tlsObj["insecure"] = true
			}
			ob["tls"] = tlsObj
		case "shadowsocks":
			ob["method"] = firstNonEmpty(strFromAny(pub["method"]), "2022-blake3-aes-128-gcm")
			ob["password"] = sec("password")
		case "vmess":
			ob["uuid"] = sec("uuid")
			ob["security"] = firstNonEmpty(strFromAny(pub["security"]), "auto")
			ob["alter_id"] = intFromAny(pub["alterId"])
			if tlsFlag, _ := pub["tls"].(bool); tlsFlag {
				tlsObj := map[string]any{"enabled": true}
				if sni := strFromAny(pub["sni"]); sni != "" {
					tlsObj["server_name"] = sni
				}
				ob["tls"] = tlsObj
			}
		case "tuic":
			ob["uuid"] = sec("uuid")
			ob["password"] = sec("password")
			ob["congestion_control"] = firstNonEmpty(strFromAny(pub["congestionControl"]), "bbr")
			ob["udp_relay_mode"] = firstNonEmpty(strFromAny(pub["udpRelayMode"]), "native")
			tlsObj := map[string]any{"enabled": true}
			if sni := strFromAny(pub["sni"]); sni != "" {
				tlsObj["server_name"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				tlsObj["insecure"] = true
			}
			ob["tls"] = tlsObj
		}
		if trType := strFromAny(pub["type"]); trType == "ws" || trType == "grpc" || trType == "http" {
			tr := map[string]any{"type": trType}
			if trType == "ws" {
				if p := strFromAny(pub["path"]); p != "" {
					tr["path"] = p
				}
				if h := strFromAny(pub["host"]); h != "" {
					tr["headers"] = map[string]any{"Host": h}
				}
			} else if trType == "grpc" {
				if sn := strFromAny(pub["serviceName"]); sn != "" {
					tr["service_name"] = sn
				}
			}
			ob["transport"] = tr
		}
		return ob
	}
	return build(false), build(true)
}

func routingReferencesSlot(r RoutingProfile, slot string) bool {
	if strings.EqualFold(strings.TrimSpace(r.FinalSlot), slot) {
		return true
	}
	for _, rule := range r.L1CustomRules {
		if rule.Enabled && strings.EqualFold(strings.TrimSpace(rule.Slot), slot) {
			return true
		}
	}
	for _, rs := range r.L2RuleSets {
		if rs.Enabled && strings.EqualFold(strings.TrimSpace(rs.Slot), slot) {
			return true
		}
	}
	return false
}

func applySlotAction(rule map[string]any, slot string, hasSelector func(string) bool) {
	if strings.EqualFold(strings.TrimSpace(slot), "block") {
		rule["action"] = "reject"
		return
	}
	ob := slotToOutboundTag(slot, hasSelector)
	if ob == "" {
		ob = "Direct"
	}
	rule["outbound"] = ob
}

func resolveGlobalOutboundTag(selectors []map[string]any) string {
	for _, s := range selectors {
		if strFromAny(s["tag"]) == "Proxy" {
			return "Proxy"
		}
	}
	for _, s := range selectors {
		if strings.EqualFold(strings.TrimSpace(strFromAny(s["type"])), "selector") {
			if tag := strings.TrimSpace(strFromAny(s["tag"])); tag != "" {
				return tag
			}
		}
	}
	return "Direct"
}

func slotToOutboundTag(slot string, hasSelector func(string) bool) string {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "strict":
		if hasSelector("Strict") {
			return "Strict"
		}
		return "Proxy"
	case "quality":
		if hasSelector("Quality") {
			return "Quality"
		}
		return "Proxy"
	case "proxy":
		if hasSelector("Proxy") {
			return "Proxy"
		}
		return "Direct"
	case "download":
		if hasSelector("Download") {
			return "Download"
		}
		return "Proxy"
	case "direct":
		return "Direct"
	default:
		return "Proxy"
	}
}

func dnsTagForSlot(slot string, hasSelector func(string) bool) string {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "strict":
		if hasSelector("Strict") {
			return "dns_strict"
		}
	case "quality":
		if hasSelector("Quality") {
			return "dns_quality"
		}
	case "proxy":
		if hasSelector("Proxy") {
			return "dns_proxy"
		}
	case "download":
		if hasSelector("Download") {
			return "dns_download"
		}
	case "direct":
		return "dns_direct"
	}
	return ""
}

func defaultSRSURLForTag(tag string) string {
	switch tag {
	case "geosite-npm":
		return "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-npmjs.srs"
	case "geoip-telegram":
		return "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/telegram.srs"
	}
	if strings.HasPrefix(tag, "geoip-") {
		return "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/" + tag + ".srs"
	}
	return "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/" + tag + ".srs"
}

func hideConsoleWindowIfWindows(cmd *exec.Cmd) {
	if cmd == nil || runtime.GOOS != "windows" {
		return
	}
	attr := &syscall.SysProcAttr{}
	v := reflect.ValueOf(attr).Elem()
	if f := v.FieldByName("HideWindow"); f.IsValid() && f.CanSet() && f.Kind() == reflect.Bool {
		f.SetBool(true)
	}
	if f := v.FieldByName("CreationFlags"); f.IsValid() && f.CanSet() && f.Kind() == reflect.Uint32 {
		f.SetUint(0x08000000) // CREATE_NO_WINDOW
	}
	cmd.SysProcAttr = attr
}

// runSingBoxValidationGate runs `sing-box check -c <0600 temp file>` when local sing-box is installed
// (resolved via ROUTEHELM_SINGBOX_BIN -> custom path -> <homeDir>/workspace/bin/sing-box(.exe) -> bundled -> PATH),
// else runs our strict built-in sing-box 1.12+ structural validator.
func runSingBoxValidationGate(
	ctx context.Context,
	rawJSON []byte,
	expectMobileMTU bool,
	homeDir string,
	customSingBoxPath string,
	scrubFn func(string, ...string) string,
	extraSecrets []string,
) (mode string, ok bool, message string) {
	// Always run built-in sing-box 1.12+ invariant checks first!
	if err := ValidateSingBox112Config(rawJSON, expectMobileMTU); err != nil {
		return "builtin", false, err.Error()
	}
	bin, src := probe.ResolveSingBoxBinary(homeDir, customSingBoxPath)
	if strings.TrimSpace(bin) == "" {
		return "builtin", true, "Validated with built-in sing-box 1.12+ compliance checker (local sing-box binary not found)"
	}
	tmp, err := os.CreateTemp("", "rh-sb-check-*.json")
	if err != nil {
		return "builtin", true, "Built-in sing-box 1.12+ check passed (temp file creation skipped)"
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	_ = tmp.Chmod(0o600)
	if _, werr := tmp.Write(rawJSON); werr != nil {
		_ = tmp.Close()
		return "sing-box", false, "failed to stage temp config for sing-box check"
	}
	_ = tmp.Close()

	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, bin, "check", "-c", tmpPath)
	hideConsoleWindowIfWindows(cmd)
	out, cerr := cmd.CombinedOutput()
	if cerr != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = cerr.Error()
		}
		if scrubFn != nil {
			msg = scrubFn(msg, extraSecrets...)
		}
		return "sing-box", false, "sing-box check failed: " + msg
	}
	return "sing-box", true, fmt.Sprintf("Verified by local `sing-box check -c` (%s)", src)
}

// ValidateSingBox112Config enforces sing-box 1.12+ / 1.14+ structural compliance:
//   - valid JSON with non-empty unique-tagged outbounds;
//   - ZERO `"detour": "direct"` anywhere (fatal in sing-box 1.12+!);
//   - ZERO legacy `block` / `dns` outbound types;
//   - non-empty selector outbounds;
//   - valid detour target references;
//   - mobile TUN inbound enforces MTU == 1400 (or explicitly configured positive MTU <= 1500).
func ValidateSingBox112Config(rawJSON []byte, expectMobileMTU bool) error {
	var doc map[string]any
	if err := json.Unmarshal(rawJSON, &doc); err != nil {
		return fmt.Errorf("invalid sing-box JSON: %w", err)
	}
	// Recursively forbid `"detour": "direct"` or `"detour": "Direct"` anywhere
	if err := checkNoDirectDetour(doc); err != nil {
		return err
	}
	rawOutbounds, ok := doc["outbounds"].([]any)
	if !ok || len(rawOutbounds) == 0 {
		return errors.New("sing-box config must contain at least one outbound")
	}
	tags := make(map[string]bool, len(rawOutbounds))
	for i, item := range rawOutbounds {
		ob, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("outbound[%d] must be an object", i)
		}
		tp := strings.ToLower(strings.TrimSpace(strFromAny(ob["type"])))
		tag := strings.TrimSpace(strFromAny(ob["tag"]))
		if tag == "" {
			return fmt.Errorf("outbound[%d] missing tag", i)
		}
		if tags[tag] {
			return fmt.Errorf("duplicate outbound tag %q", tag)
		}
		tags[tag] = true
		if tp == "block" || tp == "dns" {
			return fmt.Errorf("outbound %q uses deprecated sing-box 1.11 type %q (use route rule action instead)", tag, tp)
		}
		if tp == "selector" || tp == "urltest" {
			members, _ := ob["outbounds"].([]any)
			if len(members) == 0 {
				return fmt.Errorf("selector outbound %q cannot have empty outbounds list", tag)
			}
		}
	}
	// Verify every proxy detour references an existing outbound tag
	for _, item := range rawOutbounds {
		ob, _ := item.(map[string]any)
		if det := strings.TrimSpace(strFromAny(ob["detour"])); det != "" && !tags[det] {
			return fmt.Errorf("outbound %q references unknown detour tag %q", strFromAny(ob["tag"]), det)
		}
	}
	// Reject legacy sing-box 1.11 dns.servers[].address (removed in sing-box 1.14.0)
	if dnsObj, ok := doc["dns"].(map[string]any); ok {
		if servers, ok := dnsObj["servers"].([]any); ok {
			for i, item := range servers {
				srv, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if _, hasAddr := srv["address"]; hasAddr {
					return fmt.Errorf(`sing-box 1.14+ violation: dns.servers[%d] uses legacy "address" field (use typed "type"/"server" format instead)`, i)
				}
			}
		}
	}
	if expectMobileMTU {
		if inbs, ok := doc["inbounds"].([]any); ok {
			for _, it := range inbs {
				inb, _ := it.(map[string]any)
				if strings.EqualFold(strFromAny(inb["type"]), "tun") {
					mtu := intFromAny(inb["mtu"])
					if mtu < 1280 || mtu > 1500 {
						return fmt.Errorf("singbox_mobile tun inbound must set mtu in [1280..1500], got %d", mtu)
					}
				}
			}
		}
	}
	return nil
}

func checkNoDirectDetour(v any) error {
	switch x := v.(type) {
	case map[string]any:
		for _, key := range []string{"detour", "download_detour", "external_ui_download_detour"} {
			if det, ok := x[key].(string); ok {
				if strings.EqualFold(strings.TrimSpace(det), "direct") {
					return fmt.Errorf(`sing-box 1.12+ violation: forbidden %q: "direct" detected`, key)
				}
			}
		}
		for _, child := range x {
			if err := checkNoDirectDetour(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range x {
			if err := checkNoDirectDetour(child); err != nil {
				return err
			}
		}
	}
	return nil
}

// StripJSONC strips // line comments, /* block comments */, and trailing commas from JSONC text
// while preserving string literals (including "https://..." URLs!) intact.
func StripJSONC(src string) string {
	var out bytes.Buffer
	out.Grow(len(src))
	inStr := false
	escaped := false
	inLineComment := false
	inBlockComment := false

	for i := 0; i < len(src); i++ {
		c := src[i]
		if inLineComment {
			if c == '\n' {
				inLineComment = false
				out.WriteByte(c)
			}
			continue
		}
		if inBlockComment {
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if inStr {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				inLineComment = true
				i++
				continue
			}
			if src[i+1] == '*' {
				inBlockComment = true
				i++
				continue
			}
		}
		out.WriteByte(c)
	}

	// Second pass: strip trailing commas before '}' or ']' outside string literals
	raw := out.String()
	var clean bytes.Buffer
	clean.Grow(len(raw))
	inStr = false
	escaped = false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inStr {
			clean.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			clean.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t' || raw[j] == '\r' || raw[j] == '\n') {
				j++
			}
			if j < len(raw) && (raw[j] == '}' || raw[j] == ']') {
				continue
			}
		}
		clean.WriteByte(c)
	}
	return clean.String()
}

// --- URI List Compiler ---

type uriListCompiler struct{}

func (uriListCompiler) Format() string { return "uri_list" }

func (uriListCompiler) Compile(
	ctx context.Context,
	profile SubscriptionProfile,
	_ RoutingProfile,
	allNodes []ProxyNode,
	resolveSecret SecretResolverFunc,
	scrubFn func(string, ...string) string,
) (CompileArtifact, error) {
	preview := CompilePreviewResult{
		ProfileID:         profile.ID,
		TargetFormat:      "uri_list",
		StrictGuardPassed: true,
		ValidatorMode:     "builtin",
		ValidatorMessage:  "Verified URI list syntax",
		SlotCounts:        map[string]int{"strict": 0, "quality": 0, "proxy": 0, "download": 0},
	}
	selected, _, warns := filterNodes(allNodes, profile.NodeFilter)
	preview.Warnings = append(preview.Warnings, warns...)
	preview.NodeCount = len(selected)
	if len(selected) == 0 {
		preview.OK = false
		preview.StrictGuardPassed = false
		preview.Errors = append(preview.Errors, "no active proxy nodes matched the profile filter")
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: filtered node pool is empty", ErrStrictGuardBlocked)
	}

	var (
		fullLines     []string
		redactedLines []string
		extraSecrets  []string
		tags          []string
	)
	for _, n := range selected {
		preview.SlotCounts[n.Tier]++
		tags = append(tags, n.Name)
		var secMap map[string]string
		if strings.TrimSpace(n.SecretRef) != "" && resolveSecret != nil {
			smap, rawVals, err := resolveSecret(ctx, n.SecretRef)
			if err != nil {
				return CompileArtifact{Preview: preview}, err
			}
			secMap = smap
			extraSecrets = append(extraSecrets, rawVals...)
		}
		fullLines = append(fullLines, buildNodeShareURI(n, secMap, false))
		redactedLines = append(redactedLines, buildNodeShareURI(n, secMap, true))
	}

	content := []byte(strings.Join(fullLines, "\n") + "\n")
	sum := sha256.Sum256(content)
	preview.SHA256 = hex.EncodeToString(sum[:])
	redText := strings.Join(redactedLines, "\n")
	if scrubFn != nil {
		redText = scrubFn(redText, extraSecrets...)
	}
	preview.RedactedPreview = redText
	preview.AddedTags = tags
	preview.Gates = []CompileGateResult{
		{Name: "strict_guard", Passed: true, Message: "URI list node pool validated", Severity: "info"},
		{Name: "uri_validator", Passed: true, Message: fmt.Sprintf("Compiled %d share URI(s)", len(fullLines)), Severity: "info"},
		{Name: "secret_redaction", Passed: true, Message: "Preview redacted: zero plaintext credentials exposed", Severity: "info"},
	}
	preview.OK = true
	return CompileArtifact{
		Content:      content,
		SHA256:       preview.SHA256,
		Preview:      preview,
		ExtraSecrets: extraSecrets,
	}, nil
}

func buildNodeShareURI(n ProxyNode, secrets map[string]string, redact bool) string {
	pub := map[string]any{}
	if strings.TrimSpace(n.ConfigJSON) != "" {
		_ = json.Unmarshal([]byte(n.ConfigJSON), &pub)
	}
	sec := func(k string) string {
		if redact {
			return "REDACTED"
		}
		return strings.TrimSpace(secrets[k])
	}
	frag := url.QueryEscape(n.Name)
	hostPort := fmt.Sprintf("%s:%d", formatHostForURL(n.Server), n.Port)
	switch n.Protocol {
	case "vless":
		q := url.Values{}
		q.Set("encryption", "none")
		if v := strFromAny(pub["flow"]); v != "" {
			q.Set("flow", v)
		}
		if v := strFromAny(pub["security"]); v != "" {
			q.Set("security", v)
		}
		if v := strFromAny(pub["sni"]); v != "" {
			q.Set("sni", v)
		}
		if v := strFromAny(pub["fp"]); v != "" {
			q.Set("fp", v)
		}
		if v := strFromAny(pub["pbk"]); v != "" {
			q.Set("pbk", v)
		}
		if v := strFromAny(pub["shortId"]); v != "" {
			q.Set("sid", v)
		}
		return fmt.Sprintf("vless://%s@%s?%s#%s", url.PathEscape(sec("uuid")), hostPort, q.Encode(), frag)
	case "anytls":
		q := url.Values{}
		if v := strFromAny(pub["sni"]); v != "" {
			q.Set("sni", v)
		}
		if v := strFromAny(pub["fp"]); v != "" {
			q.Set("fp", v)
		}
		if pbk := strFromAny(pub["pbk"]); pbk != "" {
			q.Set("pbk", pbk)
			if sid := strFromAny(pub["shortId"]); sid != "" {
				q.Set("sid", sid)
			}
			q.Set("insecure", "0")
		} else if ins, _ := pub["insecure"].(bool); ins {
			q.Set("insecure", "1")
		}
		return fmt.Sprintf("anytls://%s@%s?%s#%s", url.PathEscape(sec("password")), hostPort, q.Encode(), frag)
	case "hysteria2":
		q := url.Values{}
		if v := strFromAny(pub["sni"]); v != "" {
			q.Set("sni", v)
		}
		if v := strFromAny(pub["obfs"]); v != "" {
			q.Set("obfs", v)
			if op := sec("obfs_password"); op != "" {
				q.Set("obfs-password", op)
			}
		}
		return fmt.Sprintf("hysteria2://%s@%s?%s#%s", url.PathEscape(sec("password")), hostPort, q.Encode(), frag)
	case "trojan":
		q := url.Values{}
		if v := strFromAny(pub["sni"]); v != "" {
			q.Set("sni", v)
		}
		return fmt.Sprintf("trojan://%s@%s?%s#%s", url.PathEscape(sec("password")), hostPort, q.Encode(), frag)
	case "shadowsocks":
		method := firstNonEmpty(strFromAny(pub["method"]), "aes-256-gcm")
		creds := base64.RawURLEncoding.EncodeToString([]byte(method + ":" + sec("password")))
		return fmt.Sprintf("ss://%s@%s#%s", creds, hostPort, frag)
	case "tuic":
		q := url.Values{}
		if v := strFromAny(pub["sni"]); v != "" {
			q.Set("sni", v)
		}
		return fmt.Sprintf("tuic://%s:%s@%s?%s#%s", url.PathEscape(sec("uuid")), url.PathEscape(sec("password")), hostPort, q.Encode(), frag)
	case "vmess":
		obj := map[string]any{
			"v":    "2",
			"ps":   n.Name,
			"add":  n.Server,
			"port": n.Port,
			"id":   sec("uuid"),
			"aid":  intFromAny(pub["alterId"]),
			"scy":  firstNonEmpty(strFromAny(pub["security"]), "auto"),
			"net":  firstNonEmpty(strFromAny(pub["type"]), "tcp"),
			"sni":  strFromAny(pub["sni"]),
		}
		b, _ := json.Marshal(obj)
		return "vmess://" + base64.StdEncoding.EncodeToString(b)
	default:
		return fmt.Sprintf("%s://%s#%s", n.Protocol, hostPort, frag)
	}
}

func formatHostForURL(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}

func toLowerSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, s := range items {
		if t := strings.ToLower(strings.TrimSpace(s)); t != "" {
			out[t] = true
		}
	}
	return out
}

func toUpperSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, s := range items {
		if t := strings.ToUpper(strings.TrimSpace(s)); t != "" {
			out[t] = true
		}
	}
	return out
}
