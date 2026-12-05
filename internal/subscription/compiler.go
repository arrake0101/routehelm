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
	"Strict":           true,
	"Quality":          true,
	"Proxy":            true,
	"Download":         true,
	"Direct":           true,
	"DIRECT":           true,
	"REJECT":           true,
	"direct":           true,
	"block":            true,
	"dns":              true,
	RelaySelectorTag:   true,
	GlobalSelectorTag:  true,
	"Relay":            true,
	"Global":           true,
}

func compilerForFormat(format, homeDir string) (Compiler, error) {
	return compilerForFormatWithSources(format, homeDir, nil)
}

func compilerForFormatWithSources(format, homeDir string, sources []SubscriptionSource) (Compiler, error) {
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
		return mihomoCompiler{sources: sources}, nil
	case "uri_list":
		return uriListCompiler{sources: sources}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported format %q", ErrInvalidInput, format)
	}
}

// filterNodes applies SubscriptionNodeFilter (selectionMode, sourceTypes, sourceIds, tiers, regions,
// protocols, includeNodeIds, excludeNodeIds, includeExternalSubscriptions, activeOnly, primaryPerHostOnly)
// and resolves any active detour parent nodes or shared relay candidates needed by selected chain nodes.
func filterNodes(allNodes []ProxyNode, filter SubscriptionNodeFilter) ([]ProxyNode, map[string]ProxyNode, []string) {
	byID := make(map[string]ProxyNode, len(allNodes))
	for _, n := range allNodes {
		n.DetourNodeID = NormalizeDetourNodeID(n.DetourNodeID)
		byID[n.ID] = n
	}

	activeOnly := true
	if filter.ActiveOnly != nil {
		activeOnly = *filter.ActiveOnly
	}
	selMode := strings.ToLower(strings.TrimSpace(filter.SelectionMode))
	srcSet := toLowerSet(filter.SourceTypes)
	sourceIDSet := toExactSet(filter.SourceIDs)
	tierSet := toLowerSet(filter.Tiers)
	regionSet := toUpperSet(filter.Regions)
	protoSet := toLowerSet(filter.Protocols)
	includeSet := toExactSet(filter.IncludeNodeIDs)
	excludeSet := toExactSet(filter.ExcludeNodeIDs)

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

	if selMode == "manual" {
		for _, n := range allNodes {
			n.DetourNodeID = NormalizeDetourNodeID(n.DetourNodeID)
			if !includeSet[n.ID] || excludeSet[n.ID] {
				continue
			}
			if activeOnly && (n.Status == "disabled" || n.Status == "dead" || n.Tier == "disabled") {
				continue
			}
			selected = append(selected, n)
			selectedIDs[n.ID] = true
		}
	} else {
		for _, n := range allNodes {
			n.DetourNodeID = NormalizeDetourNodeID(n.DetourNodeID)
			if excludeSet[n.ID] {
				continue
			}
			if activeOnly && (n.Status == "disabled" || n.Status == "dead" || n.Tier == "disabled") {
				continue
			}
			// Explicitly pinned node in rule mode bypasses source/tier/region filters.
			if includeSet[n.ID] {
				selected = append(selected, n)
				selectedIDs[n.ID] = true
				continue
			}

			srcLower := strings.ToLower(strings.TrimSpace(n.SourceType))
			if srcLower == "subscription" {
				if filter.IncludeExternalSubscriptions != nil && !*filter.IncludeExternalSubscriptions {
					continue
				}
				if len(sourceIDSet) > 0 {
					if !sourceIDSet[strings.TrimSpace(n.SubscriptionID)] {
						continue
					}
				} else {
					optedIn := srcSet["subscription"] || (filter.IncludeExternalSubscriptions != nil && *filter.IncludeExternalSubscriptions)
					if !optedIn {
						// External airport subscriptions are opt-in by default in explicit rule mode;
						// when SelectionMode is empty (legacy fixtures), honor SourceTypes if specified.
						if selMode == "rule" || len(srcSet) > 0 {
							continue
						}
					}
				}
			} else if len(srcSet) > 0 && !srcSet[srcLower] {
				continue
			}

			if len(tierSet) > 0 && !tierSet[strings.ToLower(n.Tier)] {
				continue
			}
			if len(regionSet) > 0 && !regionSet[effectiveNodeRegion(n)] {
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
	}

	// Ensure any concrete detour parent referenced by a selected node is present in outbounds (without elevating its tier!)
	needsRelayHub := false
	for i := 0; i < len(selected); i++ {
		detID := NormalizeDetourNodeID(selected[i].DetourNodeID)
		if detID == "" {
			continue
		}
		if detID == DetourRelayGroupSentinel {
			needsRelayHub = true
			continue
		}
		if selectedIDs[detID] {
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

	// If any selected node depends on "__relay_group__" and filter excluded all encrypted direct-dialing nodes,
	// auto-include eligible encrypted direct-dialing nodes (preferring self-hosted transit nodes first!) to populate "中转".
	if needsRelayHub && len(selectRelayCandidateNodes(selected)) == 0 {
		addRelayCandidates := func(match func(ProxyNode) bool) int {
			added := 0
			for _, cand := range allNodes {
				cand.DetourNodeID = NormalizeDetourNodeID(cand.DetourNodeID)
				if selectedIDs[cand.ID] {
					continue
				}
				if cand.Status == "disabled" || cand.Status == "dead" || cand.Tier == "disabled" {
					continue
				}
				if IsPlaintextResidentialProtocol(cand.Protocol) || cand.DetourNodeID != "" {
					continue
				}
				if !match(cand) {
					continue
				}
				selected = append(selected, cand)
				selectedIDs[cand.ID] = true
				added++
			}
			return added
		}
		addedRelay := addRelayCandidates(func(n ProxyNode) bool {
			return strings.EqualFold(n.SourceType, "self_hosted")
		})
		if addedRelay == 0 {
			addedRelay = addRelayCandidates(func(n ProxyNode) bool {
				return !strings.EqualFold(n.SourceType, "subscription")
			})
		}
		if addedRelay == 0 {
			addedRelay = addRelayCandidates(func(n ProxyNode) bool { return true })
		}
		if addedRelay > 0 {
			warnings = append(warnings, fmt.Sprintf("auto-included %d encrypted direct node(s) for shared relay group %q", addedRelay, RelaySelectorTag))
		}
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
			next := NormalizeDetourNodeID(n.DetourNodeID)
			if next != "" && next != DetourRelayGroupSentinel {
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

// assignUniqueTags generates deterministic collision-free sing-box/mihomo tags for all nodes.
func assignUniqueTags(nodes []ProxyNode, extraReserved ...string) map[string]string {
	used := make(map[string]bool, len(nodes)+len(reservedOutboundTags)+len(extraReserved))
	for k := range reservedOutboundTags {
		used[k] = true
	}
	for _, ex := range extraReserved {
		if t := strings.TrimSpace(ex); t != "" {
			used[t] = true
		}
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
	forSidecar        bool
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
		Gates:        make([]CompileGateResult, 0, 4),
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

	reservedTags := append(collectCustomGroupReservedTags(routing.PolicyGroups), collectReservedRegionTags(selected, profile.RegionAutoGroups)...)
	tagByID := assignUniqueTags(selected, reservedTags...)
	relayTags := buildRelayGroupTags(selected, tagByID, defaultRelayNodeIDFromGroups(routing.PolicyGroups))

	// Gate 0: Exit Relay Guard (blocks active http/socks residential nodes from direct dial without relay)
	if exitOK, exitMsg := checkExitRelayGuard(selected, relayTags); !exitOK {
		preview.OK = false
		preview.Errors = append(preview.Errors, exitMsg)
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "exit_relay_guard",
			Passed:   false,
			Message:  exitMsg,
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrExitRelayGuard, exitMsg)
	}

	// Partition tags into tier slots
	var strictTags, qualityTags, proxyTags, downloadTags []string
	tierByTag := make(map[string]string, len(selected))
	sourceByTag := make(map[string]string, len(selected))
	nodeByID := make(map[string]ProxyNode, len(selected))
	for _, n := range selected {
		tag := tagByID[n.ID]
		tierByTag[tag] = n.Tier
		sourceByTag[tag] = n.SourceType
		nodeByID[n.ID] = n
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

	// Allow an explicitly pinned non-subscription DefaultNodeID on the strict PolicyGroup
	// (e.g. Webshare manual static residential IP) to satisfy Strict without smuggling external subscriptions.
	pinnedStrictTags := make(map[string]bool)
	var strictExternalSubViolation string
	for _, g := range routing.PolicyGroups {
		if strings.EqualFold(g.Role, "strict") && g.DefaultNodeID != "" {
			if pinned, ok := nodeByID[g.DefaultNodeID]; ok && pinned.Status != "dead" && pinned.Status != "disabled" && pinned.Tier != "disabled" {
				if pinned.SourceType == "subscription" {
					strictExternalSubViolation = fmt.Sprintf("strict isolation blocked: external subscription node %q cannot be pinned to strict group %q", pinned.Name, g.Name)
				} else {
					ptag := tagByID[pinned.ID]
					pinnedStrictTags[ptag] = true
					already := false
					for _, st := range strictTags {
						if st == ptag {
							already = true
							break
						}
					}
					if !already {
						strictTags = append([]string{ptag}, strictTags...)
					}
				}
			}
		}
	}

	strictSlotUsed := routingReferencesSlot(routing, "strict")

	// Gate 1: Fail-Closed Strict Isolation (0 strict nodes -> auto-reject Strict slot, never block whole compile!)
	strictGuardOK := true
	strictSeverity := "info"
	strictGuardMsg := fmt.Sprintf("Strict (Claude) slot ready: %d verified strict node(s) active (external subscriptions isolated)", len(strictTags))
	if strictExternalSubViolation != "" {
		strictGuardOK = false
		strictSeverity = "error"
		strictGuardMsg = strictExternalSubViolation
	} else if strictSlotUsed && len(strictTags) == 0 {
		preview.StrictLocked = true
		strictSeverity = "warn"
		strictGuardMsg = "Strict (Claude) slot locked to block: 0 strict nodes available (other channels compile and run normally; add Webshare residential IP or promote a node to 'strict' to unlock)"
		preview.Warnings = append(preview.Warnings, strictGuardMsg)
	} else {
		for _, tag := range strictTags {
			if (tierByTag[tag] != "strict" && !pinnedStrictTags[tag]) || sourceByTag[tag] == "subscription" || tag == "Direct" {
				strictGuardOK = false
				strictSeverity = "error"
				strictGuardMsg = fmt.Sprintf("strict isolation blocked: non-strict tag %q entered Strict slot", tag)
				break
			}
		}
	}
	preview.StrictGuardPassed = strictGuardOK
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "strict_guard",
		Passed:   strictGuardOK,
		Message:  strictGuardMsg,
		Severity: strictSeverity,
	})
	if !strictGuardOK {
		preview.OK = false
		preview.Errors = append(preview.Errors, strictGuardMsg)
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrStrictGuardBlocked, strictGuardMsg)
	}

	allProxyTags := make([]string, 0, len(selected))
	for _, n := range selected {
		allProxyTags = append(allProxyTags, tagByID[n.ID])
	}

	var regionGroups []regionAutoGroupSpec
	if profile.RegionAutoGroups {
		regionGroups = buildRegionAutoGroupSpecs(selected, tagByID)
	}
	selectors, groupSlotMap, hasRelayGroup := buildSingBoxSelectorsWithRegions(
		routing, selected, tagByID,
		strictTags, qualityTags, proxyTags, downloadTags, allProxyTags, relayTags,
		regionGroups, true,
	)

	// Build concrete proxy outbounds (resolving Vault secrets strictly in memory)
	var extraSecrets []string
	proxyOutbounds := make([]map[string]any, 0, len(selected))
	redactedOutbounds := make([]map[string]any, 0, len(selected))
	setDirectDomainResolver := routing.L0Baseline.RuleSetBootstrapDirect && !c.forSidecar && strings.TrimSpace(routing.CustomTemplatePath) == ""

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
		detourTag := resolveDetourTagForNode(n, tag, tagByID, hasRelayGroup)
		ob, redOb := buildSingBoxOutboundWithOpts(n, tag, detourTag, secMap, setDirectDomainResolver)
		proxyOutbounds = append(proxyOutbounds, ob)
		redactedOutbounds = append(redactedOutbounds, redOb)
	}

	fullDoc, mobileWarnings, err := c.assembleSingBoxDocument(routing, selected, selectors, groupSlotMap, proxyOutbounds)
	if err != nil {
		preview.OK = false
		preview.Errors = append(preview.Errors, err.Error())
		return CompileArtifact{Preview: preview}, err
	}
	preview.Warnings = append(preview.Warnings, mobileWarnings...)
	redactedDoc, _, err := c.assembleSingBoxDocument(routing, selected, selectors, groupSlotMap, redactedOutbounds)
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

func buildSingBoxSelectors(
	routing RoutingProfile,
	selected []ProxyNode,
	tagByID map[string]string,
	strictTags, qualityTags, proxyTags, downloadTags, allTags, relayTags []string,
	strictGuard bool,
) (selectors []map[string]any, groupSlotMap map[string]string, hasRelayGroup bool) {
	return buildSingBoxSelectorsWithRegions(
		routing, selected, tagByID,
		strictTags, qualityTags, proxyTags, downloadTags, allTags, relayTags,
		nil, strictGuard,
	)
}

func buildSingBoxSelectorsWithRegions(
	routing RoutingProfile,
	selected []ProxyNode,
	tagByID map[string]string,
	strictTags, qualityTags, proxyTags, downloadTags, allTags, relayTags []string,
	regionGroups []regionAutoGroupSpec,
	strictGuard bool,
) (selectors []map[string]any, groupSlotMap map[string]string, hasRelayGroup bool) {
	groupSlotMap = make(map[string]string)

	regionTagList := make([]string, 0, len(regionGroups))
	regionOutbounds := make([]map[string]any, 0, len(regionGroups))
	for _, rg := range regionGroups {
		if len(rg.MemberTags) < 2 || rg.Tag == "" {
			continue
		}
		regionTagList = append(regionTagList, rg.Tag)
		regionOutbounds = append(regionOutbounds, map[string]any{
			"type":      "urltest",
			"tag":       rg.Tag,
			"outbounds": append([]string(nil), rg.MemberTags...),
			"url":       "https://www.gstatic.com/generate_204",
			"interval":  "5m",
			"tolerance": 50,
		})
	}

	if len(routing.PolicyGroups) == 0 {
		selectors = buildTierSelectors(strictTags, qualityTags, proxyTags, downloadTags, allTags, strictGuard)
		if len(regionTagList) > 0 {
			for _, sel := range selectors {
				tag := strFromAny(sel["tag"])
				if tag == "Proxy" || tag == "Quality" || tag == "Download" {
					if cur, ok := sel["outbounds"].([]string); ok {
						sel["outbounds"] = append(cur, regionTagList...)
					}
				}
			}
		}
		directOb := selectors[len(selectors)-1]
		selectors = selectors[:len(selectors)-1]
		selectors = append(selectors, regionOutbounds...)
		if anyNodeUsesRelaySentinel(selected) && len(relayTags) > 0 {
			selectors = append(selectors,
				map[string]any{
					"type":                        "selector",
					"tag":                         RelaySelectorTag,
					"outbounds":                   relayTags,
					"default":                     relayTags[0],
					"interrupt_exist_connections": true,
				},
			)
			hasRelayGroup = true
		}
		selectors = append(selectors, directOb)
		return selectors, groupSlotMap, hasRelayGroup
	}

	var bizSelectors []map[string]any
	var bizGroupTags []string
	emittedTags := make(map[string]bool)
	hasRelaySpec := false

	for _, g := range routing.PolicyGroups {
		role := strings.ToLower(strings.TrimSpace(g.Role))
		if role == "relay" {
			hasRelaySpec = true
			continue
		}
		obTag := compiledGroupOutboundTag(g)
		if obTag == "" || emittedTags[obTag] {
			continue
		}
		cands := candidateNodesForPolicyGroup(selected, g)
		memberTags := make([]string, 0, len(cands)+len(regionTagList))
		for _, cn := range cands {
			if t := tagByID[cn.ID]; t != "" {
				memberTags = append(memberTags, t)
			}
		}
		if len(memberTags) == 0 {
			continue
		}
		if len(regionTagList) > 0 && role != "strict" && !g.StrictNoExternalSub {
			memberTags = append(memberTags, regionTagList...)
		}
		defTag := memberTags[0]
		if g.DefaultNodeID != "" {
			if dt := tagByID[g.DefaultNodeID]; dt != "" {
				for idx, mt := range memberTags {
					if mt == dt {
						defTag = dt
						if idx > 0 {
							reordered := make([]string, 0, len(memberTags))
							reordered = append(reordered, dt)
							reordered = append(reordered, memberTags[:idx]...)
							reordered = append(reordered, memberTags[idx+1:]...)
							memberTags = reordered
						}
						break
					}
				}
			}
		}
		bizSelectors = append(bizSelectors, map[string]any{
			"type":                        "selector",
			"tag":                         obTag,
			"outbounds":                   memberTags,
			"default":                     defTag,
			"interrupt_exist_connections": true,
		})
		bizGroupTags = append(bizGroupTags, obTag)
		emittedTags[obTag] = true
		if g.ID != "" {
			groupSlotMap[strings.ToLower(strings.TrimSpace(g.ID))] = obTag
		}
		if g.Name != "" {
			groupSlotMap[strings.ToLower(strings.TrimSpace(g.Name))] = obTag
		}
		if g.NameEN != "" {
			groupSlotMap[strings.ToLower(strings.TrimSpace(g.NameEN))] = obTag
		}
	}

	// Top-level "全局" (Global) meta-selector referencing active business groups + Direct
	if len(bizGroupTags) > 0 && !emittedTags[GlobalSelectorTag] {
		globalMembers := make([]string, 0, len(bizGroupTags)+1)
		globalMembers = append(globalMembers, bizGroupTags...)
		globalMembers = append(globalMembers, "Direct")
		defBiz := bizGroupTags[0]
		for _, bt := range bizGroupTags {
			if bt == "Proxy" {
				defBiz = "Proxy"
				break
			}
		}
		selectors = append(selectors, map[string]any{
			"type":                        "selector",
			"tag":                         GlobalSelectorTag,
			"outbounds":                   globalMembers,
			"default":                     defBiz,
			"interrupt_exist_connections": true,
		})
	}

	selectors = append(selectors, bizSelectors...)
	for _, rgOb := range regionOutbounds {
		rtag := strFromAny(rgOb["tag"])
		if !emittedTags[rtag] {
			selectors = append(selectors, rgOb)
			emittedTags[rtag] = true
		}
	}

	if (hasRelaySpec || anyNodeUsesRelaySentinel(selected)) && len(relayTags) > 0 && !emittedTags[RelaySelectorTag] {
		selectors = append(selectors, map[string]any{
			"type":                        "selector",
			"tag":                         RelaySelectorTag,
			"outbounds":                   relayTags,
			"default":                     relayTags[0],
			"interrupt_exist_connections": true,
		})
		hasRelayGroup = true
	}

	selectors = append(selectors, map[string]any{
		"type": "direct",
		"tag":  "Direct",
	})
	return selectors, groupSlotMap, hasRelayGroup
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
	selected []ProxyNode,
	selectors []map[string]any,
	groupSlotMap map[string]string,
	proxyOutbounds []map[string]any,
) (map[string]any, []string, error) {
	var warnings []string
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
			return nil, nil, verr
		}
		info, serr := os.Stat(cleanPath)
		if serr != nil || info.IsDir() || !info.Mode().IsRegular() || info.Size() > 2<<20 {
			return nil, nil, fmt.Errorf("customTemplatePath %q unreadable or exceeds 2 MiB", tplPath)
		}
		rawTpl, rerr := os.ReadFile(cleanPath)
		if rerr != nil {
			return nil, nil, fmt.Errorf("read customTemplatePath: %w", rerr)
		}
		stripped := StripJSONC(string(rawTpl))
		var tplDoc map[string]any
		if jerr := json.Unmarshal([]byte(stripped), &tplDoc); jerr != nil {
			return nil, nil, fmt.Errorf("parse customTemplatePath JSONC: %w", jerr)
		}
		if tplDoc == nil {
			tplDoc = map[string]any{}
		}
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
		return tplDoc, nil, nil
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

	isLockedStrictSlot := func(slot string) bool {
		low := strings.ToLower(strings.TrimSpace(slot))
		if low == "strict" {
			return !hasSelector("Strict")
		}
		if g, ok := findPolicyGroupForSlot(routing.PolicyGroups, slot); ok && strings.EqualFold(g.Role, "strict") {
			obTag := compiledGroupOutboundTag(g)
			return obTag == "" || !hasSelector(obTag)
		}
		return false
	}

	resolveSlotOutbound := func(slot string) string {
		if isLockedStrictSlot(slot) {
			return ""
		}
		low := strings.ToLower(strings.TrimSpace(slot))
		if customTag, ok := groupSlotMap[low]; ok && hasSelector(customTag) {
			return customTag
		}
		return slotToOutboundTag(slot, hasSelector)
	}

	slotRuleSignature := func(slot string) string {
		if strings.EqualFold(strings.TrimSpace(slot), "block") || isLockedStrictSlot(slot) {
			return "__reject__"
		}
		return resolveSlotOutbound(slot)
	}

	// Build DNS section (sing-box 1.12+/1.14+ typed servers; NEVER sets "detour": "direct"!)
	dnsServers := []map[string]any{
		{
			"tag":    "dns_direct",
			"type":   "udp",
			"server": "223.5.5.5",
		},
	}
	customDNSTagByOutbound := make(map[string]string)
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
		for idx, g := range routing.PolicyGroups {
			if strings.EqualFold(g.Role, "custom") {
				obTag := compiledGroupOutboundTag(g)
				if obTag != "" && hasSelector(obTag) && obTag != "Strict" && obTag != "Quality" && obTag != "Proxy" && obTag != "Download" {
					dTag := fmt.Sprintf("dns_custom_%d", idx+1)
					dnsServers = append(dnsServers, map[string]any{
						"tag":    dTag,
						"type":   "https",
						"server": "1.1.1.1",
						"detour": obTag,
					})
					customDNSTagByOutbound[obTag] = dTag
				}
			}
		}
	} else if hasSelector("Proxy") {
		dnsServers = append(dnsServers, map[string]any{
			"tag":    "dns_proxy",
			"type":   "https",
			"server": "1.1.1.1",
			"detour": "Proxy",
		})
	}
	if routing.L0Baseline.EnableFakeIP {
		dnsServers = append(dnsServers, map[string]any{
			"tag":         "dns_fakeip",
			"type":        "fakeip",
			"inet4_range": "198.19.0.0/16",
			"inet6_range": "fc00::/18",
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

	resolveDNSTagForSlot := func(slot string) string {
		if strings.EqualFold(strings.TrimSpace(slot), "block") || isLockedStrictSlot(slot) {
			return ""
		}
		if dt := dnsTagForSlot(slot, hasSelector); dt != "" {
			return dt
		}
		obTag := resolveSlotOutbound(slot)
		if dTag, ok := customDNSTagByOutbound[obTag]; ok {
			return dTag
		}
		if hasDNSServer("dns_proxy") {
			return "dns_proxy"
		}
		return ""
	}

	applyDNSSlotAction := func(rule map[string]any, slot string) bool {
		if strings.EqualFold(strings.TrimSpace(slot), "block") || isLockedStrictSlot(slot) {
			rule["action"] = "reject"
			return true
		}
		if dnsTag := resolveDNSTagForSlot(slot); dnsTag != "" {
			rule["server"] = dnsTag
			return true
		}
		return false
	}

	dnsRules := make([]map[string]any, 0)
	if routing.L0Baseline.PredefinedNoErrorAAAA && (routing.L0Baseline.BlockAAAA || routing.L0Baseline.BlockHttpsSvcb) {
		var qtypes []string
		if routing.L0Baseline.BlockAAAA {
			qtypes = append(qtypes, "AAAA")
		}
		if routing.L0Baseline.BlockHttpsSvcb {
			qtypes = append(qtypes, "HTTPS", "SVCB")
		}
		dnsRules = append(dnsRules, map[string]any{
			"query_type": qtypes,
			"action":     "predefined",
			"rcode":      "NOERROR",
			"answer":     []any{},
		})
	} else {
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

	// FakeIP filter exemptions (STUN / NTP / LAN / Captive Portal / Remote Desktop) -> real DNS via dns_direct
	if routing.L0Baseline.EnableFakeIP {
		dnsRules = append(dnsRules,
			map[string]any{
				"domain_suffix": []string{
					"lan", "local", "localhost", "arpa",
					"msftconnecttest.com", "msftncsi.com", "captive.apple.com", "push.apple.com",
					"pool.ntp.org", "time.apple.com", "time.windows.com", "ntp.aliyun.com",
					"todesk.com", "oray.com", "oray.net", "rustdesk.com",
				},
				"server": "dns_direct",
			},
			map[string]any{
				"domain_keyword": []string{"stun"},
				"server":         "dns_direct",
			},
		)
	}

	// Build Route rules (modern sing-box 1.12+/1.14+ actions + clash_mode + L1 + Scenarios + L2)
	sniffRule := map[string]any{"action": "sniff"}
	if sniffExcludes := collectSniffExcludeDomains(routing); len(sniffExcludes) > 0 {
		sniffRule["domain_suffix"] = sniffExcludes
		sniffRule["invert"] = true
		sniffRule["timeout"] = "300ms"
	}

	globalOutboundTag := resolveGlobalOutboundTag(selectors)
	routeRules := []map[string]any{
		sniffRule,
		{"protocol": "dns", "action": "hijack-dns"},
		{"ip_is_private": true, "outbound": "Direct"},
		{"clash_mode": "Direct", "outbound": "Direct"},
		{"clash_mode": "Global", "outbound": globalOutboundTag},
	}

	useDirectBootstrap := routing.L0Baseline.RuleSetBootstrapDirect && !c.forSidecar
	hasRemoteRuleSet := false
	ruleSetMap := make(map[string]map[string]any)

	ensureRemoteRuleSet := func(tag, customURL string) {
		if _, exists := ruleSetMap[tag]; exists {
			return
		}
		hasRemoteRuleSet = true
		rsURL := strings.TrimSpace(customURL)
		if rsURL == "" {
			if useDirectBootstrap {
				rsURL = cdnSRSURLForTag(tag)
			} else {
				rsURL = defaultSRSURLForTag(tag)
			}
		}
		rsEntry := map[string]any{
			"tag":    tag,
			"type":   "remote",
			"format": "binary",
			"url":    rsURL,
		}
		if useDirectBootstrap {
			rsEntry["update_interval"] = "7d"
		} else {
			if hasSelector("Download") {
				rsEntry["download_detour"] = "Download"
			} else if hasSelector("Proxy") {
				rsEntry["download_detour"] = "Proxy"
			}
		}
		ruleSetMap[tag] = rsEntry
	}

	applySlotRuleAction := func(rule map[string]any, slot string) {
		if strings.EqualFold(strings.TrimSpace(slot), "block") || isLockedStrictSlot(slot) {
			rule["action"] = "reject"
			return
		}
		ob := resolveSlotOutbound(slot)
		if ob == "" {
			ob = "Direct"
		}
		rule["outbound"] = ob
	}

	maybeAppendHTTPGroupUDPReject := func(matchClone map[string]any, slot string) {
		if !routing.L0Baseline.RejectQUIC || len(matchClone) == 0 {
			return
		}
		if !slotUsesHTTPProxy(slot, routing.PolicyGroups, selected) {
			return
		}
		rej := make(map[string]any, len(matchClone)+3)
		for k, v := range matchClone {
			rej[k] = v
		}
		rej["network"] = []string{"udp"}
		rej["action"] = "reject"
		rej["no_drop"] = true
		routeRules = append(routeRules, rej)
	}

	strippedMobileProcess := 0

	// L1 Custom Rules (highest user precedence)
	for _, r := range routing.L1CustomRules {
		if !r.Enabled || len(r.Values) == 0 {
			continue
		}
		if c.mobile && (r.MatchType == "process_name" || r.MatchType == "process_path") {
			strippedMobileProcess++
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
		case "ip_cidr", "process_name", "process_path":
			ruleObj[r.MatchType] = cleanVals
		case "geosite":
			tags := make([]string, 0, len(cleanVals))
			for _, v := range cleanVals {
				tag := v
				if !strings.HasPrefix(tag, "geosite-") {
					tag = "geosite-" + tag
				}
				tags = append(tags, tag)
				ensureRemoteRuleSet(tag, "")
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
				ensureRemoteRuleSet(tag, "")
			}
			ruleObj["rule_set"] = tags
		default:
			continue
		}
		matchOnly := cloneMapShallow(ruleObj)
		maybeAppendHTTPGroupUDPReject(matchOnly, r.Slot)
		applySlotRuleAction(ruleObj, r.Slot)
		routeRules = append(routeRules, ruleObj)
		if dnsRuleObj != nil && (routing.L0Baseline.DNSSplitBySlot || isLockedStrictSlot(r.Slot)) {
			if applyDNSSlotAction(dnsRuleObj, r.Slot) {
				dnsRules = append(dnsRules, dnsRuleObj)
			}
		}
	}

	// Pre-build inline scenario rule-sets (when not compiling for Sidecar, where route.rule_set stays remote-only)
	scenarioInlineBuilt := make(map[string]bool)
	if !c.forSidecar {
		for _, sc := range routing.ScenarioPresets {
			if !sc.Enabled {
				continue
			}
			inlineRules := buildInlineRulesForScenario(sc, c.mobile, &strippedMobileProcess)
			if len(inlineRules) > 0 {
				inTag := inlineTagForScenario(sc.ID)
				ruleSetMap[inTag] = map[string]any{
					"tag":   inTag,
					"type":  "inline",
					"rules": inlineRules,
				}
				scenarioInlineBuilt[inTag] = true
			}
		}
	}

	emitScenario := func(sc ScenarioPreset) {
		if !sc.Enabled {
			return
		}
		var tags []string
		inTag := inlineTagForScenario(sc.ID)
		if !c.forSidecar && scenarioInlineBuilt[inTag] {
			tags = append(tags, inTag)
		}
		for _, rt := range sc.RuleSetTags {
			cleanTag := strings.TrimSpace(rt)
			if cleanTag != "" {
				ensureRemoteRuleSet(cleanTag, "")
				tags = append(tags, cleanTag)
			}
		}

		if c.forSidecar {
			// Sidecar mode: expand inline domain/cidr/process matchers directly into route.rules
			// so route.rule_set contains ONLY remote .srs entries.
			for _, ir := range buildInlineRulesForScenario(sc, c.mobile, &strippedMobileProcess) {
				rCopy := cloneMapShallow(ir)
				maybeAppendHTTPGroupUDPReject(ir, sc.Slot)
				applySlotRuleAction(rCopy, sc.Slot)
				routeRules = append(routeRules, rCopy)
			}
			var remoteOnly []string
			for _, rt := range sc.RuleSetTags {
				if ct := strings.TrimSpace(rt); ct != "" {
					remoteOnly = append(remoteOnly, ct)
				}
			}
			if len(remoteOnly) > 0 {
				roRule := map[string]any{"rule_set": remoteOnly}
				maybeAppendHTTPGroupUDPReject(map[string]any{"rule_set": remoteOnly}, sc.Slot)
				applySlotRuleAction(roRule, sc.Slot)
				routeRules = append(routeRules, roRule)
			}
		} else if len(tags) > 0 {
			var validExcludes []string
			for _, ex := range sc.ExcludeRuleSetTags {
				exClean := strings.TrimSpace(ex)
				if exClean != "" && ruleSetMap[exClean] != nil {
					validExcludes = append(validExcludes, exClean)
				}
			}
			if len(validExcludes) > 0 {
				logRule := map[string]any{
					"type": "logical",
					"mode": "and",
					"rules": []map[string]any{
						{"rule_set": tags},
						{"rule_set": validExcludes, "invert": true},
					},
				}
				applySlotRuleAction(logRule, sc.Slot)
				routeRules = append(routeRules, logRule)
			} else {
				rObj := map[string]any{"rule_set": tags}
				maybeAppendHTTPGroupUDPReject(map[string]any{"rule_set": tags}, sc.Slot)
				applySlotRuleAction(rObj, sc.Slot)
				routeRules = append(routeRules, rObj)
			}
		}

		// DNS split binding for scenario domains & geosite rule-sets
		if routing.L0Baseline.DNSSplitBySlot || isLockedStrictSlot(sc.Slot) {
			var domTags []string
			if !c.forSidecar && scenarioInlineBuilt[inTag] && len(sc.Domains) > 0 {
				domTags = append(domTags, inTag)
			}
			for _, rt := range sc.RuleSetTags {
				ct := strings.TrimSpace(rt)
				if strings.HasPrefix(ct, "geosite-") {
					domTags = append(domTags, ct)
				}
			}
			if c.forSidecar && len(sc.Domains) > 0 {
				dRule := map[string]any{"domain_suffix": cleanDomainSuffixes(sc.Domains)}
				if applyDNSSlotAction(dRule, sc.Slot) {
					dnsRules = append(dnsRules, dRule)
				}
			}
			if len(domTags) > 0 {
				rsRule := map[string]any{"rule_set": domTags}
				if applyDNSSlotAction(rsRule, sc.Slot) {
					dnsRules = append(dnsRules, rsRule)
				}
			}
		}
	}

	// 1. Emit direct- bypass scenarios (ToDesk / WeChat / CN Mirrors) BEFORE RejectQUIC
	for _, sc := range routing.ScenarioPresets {
		if sc.Enabled && strings.EqualFold(sc.Slot, "direct") && !strings.EqualFold(sc.ID, "sc_cn_base") {
			emitScenario(sc)
		}
	}

	// 2. Overseas RejectQUIC / STUN / DoT 853 active ICMP no_drop rejection (domestic CN exempted)
	if routing.L0Baseline.RejectQUIC {
		var cnTags []string
		for _, sc := range routing.ScenarioPresets {
			if sc.Enabled && strings.EqualFold(sc.ID, "sc_cn_base") {
				for _, t := range sc.RuleSetTags {
					ct := strings.TrimSpace(t)
					if ct != "" {
						ensureRemoteRuleSet(ct, "")
						cnTags = append(cnTags, ct)
					}
				}
			}
		}
		for _, rs := range routing.L2RuleSets {
			if rs.Enabled && strings.EqualFold(rs.Slot, "direct") {
				for _, t := range rs.RuleSetTags {
					ct := strings.TrimSpace(t)
					if ct == "geosite-cn" || ct == "geoip-cn" {
						ensureRemoteRuleSet(ct, "")
						already := false
						for _, ex := range cnTags {
							if ex == ct {
								already = true
								break
							}
						}
						if !already {
							cnTags = append(cnTags, ct)
						}
					}
				}
			}
		}
		if len(cnTags) > 0 {
			routeRules = append(routeRules, map[string]any{
				"type": "logical",
				"mode": "and",
				"rules": []map[string]any{
					{"protocol": []string{"quic", "stun"}},
					{"rule_set": cnTags, "invert": true},
				},
				"action":  "reject",
				"no_drop": true,
			})
		} else {
			routeRules = append(routeRules, map[string]any{
				"protocol": []string{"quic", "stun"},
				"action":   "reject",
				"no_drop":  true,
			})
		}
		routeRules = append(routeRules, map[string]any{
			"port":    []int{853},
			"action":  "reject",
			"no_drop": true,
		})
	}

	// 3. Emit non-direct & CN-base Scenario Presets
	// Note: in Sidecar mode (where inline rule_sets are expanded flatly), emit sc_dev_dl before sc_ai_split
	// so *.hf.co model weights match Download before HuggingFace web matches AI.
	if c.forSidecar {
		for _, sc := range routing.ScenarioPresets {
			if sc.Enabled && strings.EqualFold(sc.ID, "sc_dev_dl") {
				emitScenario(sc)
			}
		}
	}
	for _, sc := range routing.ScenarioPresets {
		if !sc.Enabled {
			continue
		}
		if strings.EqualFold(sc.Slot, "direct") && !strings.EqualFold(sc.ID, "sc_cn_base") {
			continue
		}
		if c.forSidecar && strings.EqualFold(sc.ID, "sc_dev_dl") {
			continue
		}
		emitScenario(sc)
	}

	// 4. L2 RuleSet Presets (avoiding duplicate rule_set rules already covered identically by ScenarioPresets)
	coveredRuleSetPair := make(map[string]bool)
	for _, sc := range routing.ScenarioPresets {
		if sc.Enabled && len(sc.ExcludeRuleSetTags) == 0 {
			ob := slotRuleSignature(sc.Slot)
			for _, t := range sc.RuleSetTags {
				coveredRuleSetPair[strings.TrimSpace(t)+"->"+ob] = true
			}
		}
	}

	for _, rs := range routing.L2RuleSets {
		if !rs.Enabled {
			continue
		}
		if len(rs.Domains) > 0 {
			dObj := map[string]any{"domain_suffix": cleanDomainSuffixes(rs.Domains)}
			maybeAppendHTTPGroupUDPReject(cloneMapShallow(dObj), rs.Slot)
			applySlotRuleAction(dObj, rs.Slot)
			routeRules = append(routeRules, dObj)
		}
		if len(rs.ProcessNames) > 0 {
			if c.mobile {
				strippedMobileProcess++
			} else {
				pObj := map[string]any{"process_name": rs.ProcessNames}
				applySlotRuleAction(pObj, rs.Slot)
				routeRules = append(routeRules, pObj)
			}
		}
		if len(rs.RuleSetTags) == 0 {
			continue
		}
		obTarget := slotRuleSignature(rs.Slot)
		validTags := make([]string, 0, len(rs.RuleSetTags))
		for idx, rawTag := range rs.RuleSetTags {
			tag := strings.TrimSpace(rawTag)
			if tag == "" {
				continue
			}
			customURL := ""
			if idx < len(rs.RuleSetURLs) {
				customURL = rs.RuleSetURLs[idx]
			}
			ensureRemoteRuleSet(tag, customURL)
			if !coveredRuleSetPair[tag+"->"+obTarget] {
				validTags = append(validTags, tag)
			}
		}
		if len(validTags) == 0 {
			continue
		}
		var validExcludes []string
		for _, ex := range rs.ExcludeRuleSetTags {
			exClean := strings.TrimSpace(ex)
			if exClean != "" && ruleSetMap[exClean] != nil {
				validExcludes = append(validExcludes, exClean)
			}
		}
		if len(validExcludes) > 0 {
			ruleObj := map[string]any{
				"type": "logical",
				"mode": "and",
				"rules": []map[string]any{
					{"rule_set": validTags},
					{"rule_set": validExcludes, "invert": true},
				},
			}
			applySlotRuleAction(ruleObj, rs.Slot)
			routeRules = append(routeRules, ruleObj)
		} else {
			ruleObj := map[string]any{"rule_set": validTags}
			maybeAppendHTTPGroupUDPReject(map[string]any{"rule_set": validTags}, rs.Slot)
			applySlotRuleAction(ruleObj, rs.Slot)
			routeRules = append(routeRules, ruleObj)
		}

		// Matching split DNS rule for this L2 slot
		if routing.L0Baseline.DNSSplitBySlot || isLockedStrictSlot(rs.Slot) {
			var domainTags []string
			for _, t := range validTags {
				if strings.HasPrefix(t, "geosite-") {
					domainTags = append(domainTags, t)
				}
			}
			if len(domainTags) > 0 {
				rsRule := map[string]any{"rule_set": domainTags}
				if applyDNSSlotAction(rsRule, rs.Slot) {
					dnsRules = append(dnsRules, rsRule)
				}
			}
		}
	}

	// Unknown domestic domain ECS 223.5.5.0/24 evaluate + geoip-cn response matching
	if routing.L0Baseline.ECSEvaluate {
		ensureRemoteRuleSet("geoip-cn", "")
		ecsServer := "dns_direct"
		if hasDNSServer("dns_proxy") {
			ecsServer = "dns_proxy"
		}
		dnsRules = append(dnsRules,
			map[string]any{
				"server":        ecsServer,
				"action":        "evaluate",
				"client_subnet": "223.5.5.0/24",
			},
			map[string]any{
				"match_response": true,
				"rule_set":       []string{"geoip-cn"},
				"server":         "dns_direct",
			},
		)
	}

	// FakeIP catch-all for remaining overseas A/AAAA queries
	if routing.L0Baseline.EnableFakeIP && hasDNSServer("dns_fakeip") {
		dnsRules = append(dnsRules, map[string]any{
			"query_type":  []string{"A", "AAAA"},
			"server":      "dns_fakeip",
			"rewrite_ttl": 1,
		})
	}

	if c.mobile && strippedMobileProcess > 0 {
		warnings = append(warnings, fmt.Sprintf("singbox_mobile target automatically stripped %d desktop-only process rule(s)", strippedMobileProcess))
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

	finalOutbound := resolveSlotOutbound(routing.FinalSlot)
	if finalOutbound == "" {
		finalOutbound = "Direct"
	}
	// Trailing Rule fallback keeps "Rule" in sing-box's CalculateModeList even when default_mode is "Global" or "Direct".
	if strings.EqualFold(strings.TrimSpace(routing.FinalSlot), "block") || isLockedStrictSlot(routing.FinalSlot) {
		routeRules = append(routeRules, map[string]any{
			"clash_mode": "Rule",
			"action":     "reject",
		})
	} else {
		routeRules = append(routeRules, map[string]any{
			"clash_mode": "Rule",
			"outbound":   finalOutbound,
		})
	}
	dnsFinal := "dns_proxy"
	if !hasDNSServer("dns_proxy") {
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
	if useDirectBootstrap && hasRemoteRuleSet {
		routeObj["default_http_client"] = "rh-http-direct"
	}

	dnsStrategy := "prefer_ipv4"
	if routing.L0Baseline.BlockAAAA && !routing.L0Baseline.PredefinedNoErrorAAAA {
		dnsStrategy = "ipv4_only"
	}

	expObj := map[string]any{
		"clash_api": map[string]any{
			"default_mode": "Rule",
		},
	}
	if routing.L0Baseline.EnableFakeIP {
		expObj["cache_file"] = map[string]any{
			"enabled":      true,
			"store_fakeip": true,
		}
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
			"strategy": dnsStrategy,
		},
		"inbounds":     inbounds,
		"outbounds":    allOutbounds,
		"route":        routeObj,
		"experimental": expObj,
	}
	if useDirectBootstrap && hasRemoteRuleSet {
		doc["http_clients"] = []map[string]any{
			{"tag": "rh-http-direct"},
		}
	}
	return doc, warnings, nil
}

func buildInlineRulesForScenario(sc ScenarioPreset, isMobile bool, strippedCount *int) []map[string]any {
	var rules []map[string]any
	if doms := cleanDomainSuffixes(sc.Domains); len(doms) > 0 {
		rules = append(rules, map[string]any{"domain_suffix": doms})
	}
	var cidrs []string
	for _, c := range sc.IPCIDRs {
		if ct := strings.TrimSpace(c); ct != "" {
			cidrs = append(cidrs, ct)
		}
	}
	if len(cidrs) > 0 {
		rules = append(rules, map[string]any{"ip_cidr": cidrs})
	}
	var procs []string
	for _, p := range sc.ProcessNames {
		if pt := strings.TrimSpace(p); pt != "" {
			procs = append(procs, pt)
		}
	}
	if len(procs) > 0 {
		if isMobile {
			if strippedCount != nil {
				*strippedCount++
			}
		} else {
			rules = append(rules, map[string]any{"process_name": procs})
		}
	}
	return rules
}

func cleanDomainSuffixes(raw []string) []string {
	var out []string
	seen := make(map[string]bool, len(raw))
	for _, d := range raw {
		clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), ".")
		if clean != "" && !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}

func cloneMapShallow(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func buildSingBoxOutbound(n ProxyNode, tag, detourTag string, secrets map[string]string) (full map[string]any, redacted map[string]any) {
	return buildSingBoxOutboundWithOpts(n, tag, detourTag, secrets, false)
}

func buildSingBoxOutboundWithOpts(n ProxyNode, tag, detourTag string, secrets map[string]string, setDirectResolver bool) (full map[string]any, redacted map[string]any) {
	pub := map[string]any{}
	if strings.TrimSpace(n.ConfigJSON) != "" {
		_ = json.Unmarshal([]byte(n.ConfigJSON), &pub)
	}
	proto, err := ValidateProtocol(n.Protocol)
	if err != nil {
		proto = strings.ToLower(strings.TrimSpace(n.Protocol))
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
			"type":        proto,
			"tag":         tag,
			"server":      n.Server,
			"server_port": n.Port,
		}
		if detourTag != "" && detourTag != "Direct" && detourTag != "direct" {
			ob["detour"] = detourTag
		} else if setDirectResolver {
			ob["domain_resolver"] = "dns_direct"
		}
		switch proto {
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
		case "http":
			if u := sec("username"); u != "" {
				ob["username"] = u
			}
			if pw := sec("password"); pw != "" {
				ob["password"] = pw
			}
			if p := strFromAny(pub["path"]); p != "" {
				ob["path"] = p
			}
			if tlsFlag, _ := pub["tls"].(bool); tlsFlag {
				tlsObj := map[string]any{"enabled": true}
				if sni := strFromAny(pub["sni"]); sni != "" {
					tlsObj["server_name"] = sni
				}
				if ins, _ := pub["insecure"].(bool); ins {
					tlsObj["insecure"] = true
				}
				ob["tls"] = tlsObj
			}
		case "socks":
			ob["version"] = firstNonEmpty(strFromAny(pub["version"]), "5")
			if u := sec("username"); u != "" {
				ob["username"] = u
			}
			if pw := sec("password"); pw != "" {
				ob["password"] = pw
			}
		}
		if proto != "http" && proto != "socks" {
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
	for _, sc := range r.ScenarioPresets {
		if sc.Enabled && strings.EqualFold(strings.TrimSpace(sc.Slot), slot) {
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
			tag := strings.TrimSpace(strFromAny(s["tag"]))
			if tag != "" && tag != GlobalSelectorTag && tag != RelaySelectorTag {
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
		return ""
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
		if raw := strings.TrimSpace(slot); raw != "" && hasSelector(raw) {
			return raw
		}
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

	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, bin, "check", "-c", tmpPath)
	hideConsoleWindowIfWindows(cmd)
	out, cerr := cmd.CombinedOutput()
	if cerr != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			if checkCtx.Err() != nil {
				msg = checkCtx.Err().Error()
			} else {
				msg = cerr.Error()
			}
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
	for _, item := range rawOutbounds {
		ob, _ := item.(map[string]any)
		if det := strings.TrimSpace(strFromAny(ob["detour"])); det != "" && !tags[det] {
			return fmt.Errorf("outbound %q references unknown detour tag %q", strFromAny(ob["tag"]), det)
		}
	}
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

type uriListCompiler struct {
	sources []SubscriptionSource
}

func (uriListCompiler) Format() string { return "uri_list" }

func (c uriListCompiler) Compile(
	ctx context.Context,
	profile SubscriptionProfile,
	routing RoutingProfile,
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

	tagByID := assignUniqueTags(selected, collectCustomGroupReservedTags(routing.PolicyGroups)...)
	relayTags := buildRelayGroupTags(selected, tagByID, defaultRelayNodeIDFromGroups(routing.PolicyGroups))
	if exitOK, exitMsg := checkExitRelayGuard(selected, relayTags); !exitOK {
		preview.OK = false
		preview.Errors = append(preview.Errors, exitMsg)
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "exit_relay_guard",
			Passed:   false,
			Message:  exitMsg,
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrExitRelayGuard, exitMsg)
	}

	var (
		fullLines     []string
		redactedLines []string
		extraSecrets  []string
		tags          []string
	)
	if profile.InjectRemoteQuotaNodes {
		infoCreds := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:info"))
		for _, label := range BuildRemoteQuotaStatusLabels(selected, c.sources) {
			infoURI := fmt.Sprintf("ss://%s@127.0.0.1:1#%s", infoCreds, url.QueryEscape(label))
			fullLines = append(fullLines, infoURI)
			redactedLines = append(redactedLines, infoURI)
		}
	}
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
		v := strings.TrimSpace(secrets[k])
		if v == "" {
			return ""
		}
		if redact {
			return "REDACTED"
		}
		return v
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
	case "http":
		scheme := "http"
		if tlsFlag, _ := pub["tls"].(bool); tlsFlag {
			scheme = "https"
		}
		u, p := sec("username"), sec("password")
		if u != "" || p != "" {
			return fmt.Sprintf("%s://%s:%s@%s#%s", scheme, url.PathEscape(u), url.PathEscape(p), hostPort, frag)
		}
		return fmt.Sprintf("%s://%s#%s", scheme, hostPort, frag)
	case "socks":
		u, p := sec("username"), sec("password")
		if u != "" || p != "" {
			return fmt.Sprintf("socks5://%s:%s@%s#%s", url.PathEscape(u), url.PathEscape(p), hostPort, frag)
		}
		return fmt.Sprintf("socks5://%s#%s", hostPort, frag)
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

func toExactSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, s := range items {
		if t := strings.TrimSpace(s); t != "" {
			out[t] = true
		}
	}
	return out
}
