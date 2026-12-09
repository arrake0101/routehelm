package subscription

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type mihomoCompiler struct {
	sources []SubscriptionSource
}

func (mihomoCompiler) Format() string { return "clash_mihomo" }

type mihomoTunConfig struct {
	Enable              bool     `yaml:"enable"`
	Stack               string   `yaml:"stack"`
	MTU                 int      `yaml:"mtu"`
	AutoRoute           bool     `yaml:"auto-route"`
	AutoDetectInterface bool     `yaml:"auto-detect-interface"`
	DNSHijack           []string `yaml:"dns-hijack"`
	StrictRoute         bool     `yaml:"strict-route"`
}

type mihomoSniffProto struct {
	Ports []any `yaml:"ports"`
}

type mihomoSnifferConfig struct {
	Enable              bool                        `yaml:"enable"`
	ForceDNSMapping     bool                        `yaml:"force-dns-mapping,omitempty"`
	ParsePureIP         bool                        `yaml:"parse-pure-ip,omitempty"`
	OverrideDestination bool                        `yaml:"override-destination,omitempty"`
	Sniff               map[string]mihomoSniffProto `yaml:"sniff,omitempty"`
	SkipDomain          []string                    `yaml:"skip-domain,omitempty"`
}

type mihomoDNSConfig struct {
	Enable             bool              `yaml:"enable"`
	IPv6               bool              `yaml:"ipv6"`
	EnhancedMode       string            `yaml:"enhanced-mode"`
	FakeIPRange        string            `yaml:"fake-ip-range"`
	FakeIPFilter       []string          `yaml:"fake-ip-filter,omitempty"`
	RespectRules       bool              `yaml:"respect-rules"`
	DefaultNameserver  []string          `yaml:"default-nameserver"`
	Nameserver         []string          `yaml:"nameserver"`
	ProxyServerNamesrv []string          `yaml:"proxy-server-nameserver"`
	Fallback           []string          `yaml:"fallback,omitempty"`
	NameserverPolicy   map[string]string `yaml:"nameserver-policy,omitempty"`
}

type mihomoProxyGroup struct {
	Name      string   `yaml:"name"`
	Type      string   `yaml:"type"`
	Proxies   []string `yaml:"proxies"`
	URL       string   `yaml:"url,omitempty"`
	Interval  int      `yaml:"interval,omitempty"`
	Tolerance int      `yaml:"tolerance,omitempty"`
}

type mihomoRuleProvider struct {
	Type     string `yaml:"type"`
	Behavior string `yaml:"behavior"`
	Format   string `yaml:"format"`
	URL      string `yaml:"url"`
	Path     string `yaml:"path"`
	Interval int    `yaml:"interval"`
	Proxy    string `yaml:"proxy,omitempty"`
}

type mihomoDocument struct {
	MixedPort     int                           `yaml:"mixed-port"`
	AllowLan      bool                          `yaml:"allow-lan"`
	Mode          string                        `yaml:"mode"`
	LogLevel      string                        `yaml:"log-level"`
	IPv6          bool                          `yaml:"ipv6"`
	UnifiedDelay  bool                          `yaml:"unified-delay"`
	TCPConcurrent bool                          `yaml:"tcp-concurrent"`
	Sniffer       *mihomoSnifferConfig          `yaml:"sniffer,omitempty"`
	Tun           mihomoTunConfig               `yaml:"tun"`
	DNS           mihomoDNSConfig               `yaml:"dns"`
	Proxies       []map[string]any              `yaml:"proxies"`
	ProxyGroups   []mihomoProxyGroup            `yaml:"proxy-groups"`
	RuleProviders map[string]mihomoRuleProvider `yaml:"rule-providers,omitempty"`
	Rules         []string                      `yaml:"rules"`
}

func (c mihomoCompiler) Compile(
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
	selected, idRemap, compatWarnings := adaptNodesForNonRealityAnyTLSClient(selected, allNodes, "clash_mihomo")
	preview.Warnings = append(preview.Warnings, compatWarnings...)
	if len(idRemap) > 0 {
		routing = applyNodeIDRemapToRouting(routing, idRemap)
		for _, n := range selected {
			byID[n.ID] = n
		}
	}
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

	var quotaStatusLabels []string
	if profile.InjectRemoteQuotaNodes {
		quotaStatusLabels = BuildRemoteQuotaStatusLabels(selected, c.sources)
	}
	reservedTags := append(collectCustomGroupReservedTags(routing.PolicyGroups), collectReservedRegionTags(selected, profile.RegionAutoGroups)...)
	reservedTags = append(reservedTags, quotaStatusLabels...)
	tagByID := assignUniqueTags(selected, reservedTags...)
	relayTags := buildRelayGroupTags(selected, tagByID, defaultRelayNodeIDFromGroups(routing.PolicyGroups))

	// Gate 0: Exit Relay Guard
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
		if _, ok := preview.SlotCounts[n.Tier]; ok {
			preview.SlotCounts[n.Tier]++
		}
	}

	// Honor explicitly pinned non-subscription DefaultNodeID on the strict PolicyGroup
	effectiveStrictTier := make(map[string]string, len(tierByTag))
	for k, v := range tierByTag {
		effectiveStrictTier[k] = v
	}
	var strictExternalSubErr string
	for _, g := range routing.PolicyGroups {
		if strings.EqualFold(g.Role, "strict") && g.DefaultNodeID != "" {
			if pinned, ok := nodeByID[g.DefaultNodeID]; ok && pinned.Status != "dead" && pinned.Status != "disabled" && pinned.Tier != "disabled" {
				if pinned.SourceType == "subscription" {
					strictExternalSubErr = fmt.Sprintf("Strict isolation blocked publish: external subscription node %q cannot be pinned to strict group %q", pinned.Name, g.Name)
				} else {
					ptag := tagByID[pinned.ID]
					effectiveStrictTier[ptag] = "strict"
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

	// Gate 1: Fail-Closed Strict Isolation (0 strict nodes -> auto-REJECT Strict slot, never block whole compile!)
	strictNeeded := routingReferencesSlot(routing, "strict")
	if strictExternalSubErr != "" {
		preview.StrictGuardPassed = false
		preview.OK = false
		preview.Errors = append(preview.Errors, strictExternalSubErr)
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "strict_guard",
			Passed:   false,
			Message:  strictExternalSubErr,
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrStrictGuardBlocked, strictExternalSubErr)
	}
	preview.StrictGuardPassed = true
	if strictNeeded && len(strictTags) == 0 {
		preview.StrictLocked = true
		msg := "Strict (Claude) slot locked to REJECT: 0 strict nodes available (other channels compile and run normally; add Webshare residential IP or promote a node to 'strict' to unlock)"
		preview.Warnings = append(preview.Warnings, msg)
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "strict_guard",
			Passed:   true,
			Message:  msg,
			Severity: "warn",
		})
	} else {
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "strict_guard",
			Passed:   true,
			Message:  fmt.Sprintf("Strict (Claude) slot ready (%d strict, %d quality, %d proxy, %d download)", len(strictTags), len(qualityTags), len(proxyTags), len(downloadTags)),
			Severity: "info",
		})
	}

	allProxyTags := make([]string, 0, len(selected))
	for _, n := range selected {
		allProxyTags = append(allProxyTags, tagByID[n.ID])
	}

	var regionGroups []regionAutoGroupSpec
	if profile.RegionAutoGroups {
		regionGroups = buildRegionAutoGroupSpecs(selected, tagByID)
	}

	// Build proxy-groups first so we know whether "中转" group was emitted
	groups, groupSlotMap, hasRelayGroup := buildMihomoGroupsWithPolicyAndExtras(
		routing, selected, tagByID,
		strictTags, qualityTags, proxyTags, downloadTags, allProxyTags, relayTags,
		regionGroups, quotaStatusLabels, true,
	)

	// Build full (in-memory secrets) and redacted Mihomo proxies
	fullProxies := make([]map[string]any, 0, len(quotaStatusLabels)+len(selected))
	redactedProxies := make([]map[string]any, 0, len(quotaStatusLabels)+len(selected))
	var extraSecrets []string

	for _, label := range quotaStatusLabels {
		infoProxy := map[string]any{
			"name":     label,
			"type":     "ss",
			"server":   "127.0.0.1",
			"port":     1,
			"cipher":   "aes-128-gcm",
			"password": "info",
		}
		fullProxies = append(fullProxies, infoProxy)
		redactedProxies = append(redactedProxies, cloneMapShallow(infoProxy))
	}

	for _, n := range selected {
		tag := tagByID[n.ID]
		var secMap map[string]string
		if strings.TrimSpace(n.SecretRef) != "" && resolveSecret != nil {
			smap, rawVals, rerr := resolveSecret(ctx, n.SecretRef)
			if rerr != nil {
				preview.OK = false
				preview.Errors = append(preview.Errors, fmt.Sprintf("resolve secret for node %q failed", n.Name))
				return CompileArtifact{Preview: preview}, fmt.Errorf("resolve secret for node %q: %w", n.Name, rerr)
			}
			secMap = smap
			extraSecrets = append(extraSecrets, rawVals...)
		}
		detourTag := resolveDetourTagForNode(n, tag, tagByID, hasRelayGroup)
		fullP, redP := buildMihomoProxy(n, tag, detourTag, secMap)
		fullProxies = append(fullProxies, fullP)
		redactedProxies = append(redactedProxies, redP)
	}

	// Hard defensive assertion: verify Strict group contains ONLY allowed strict nodes!
	for _, g := range groups {
		if g.Name == "Strict" {
			for _, m := range g.Proxies {
				if effectiveStrictTier[m] != "strict" || sourceByTag[m] == "subscription" {
					msg := fmt.Sprintf("Strict isolation invariant violated: node %q (tier=%q, source=%q) cannot enter Strict group", m, tierByTag[m], sourceByTag[m])
					preview.StrictGuardPassed = false
					preview.OK = false
					preview.Errors = append(preview.Errors, msg)
					return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrStrictGuardBlocked, msg)
				}
			}
		}
	}

	fullDoc := assembleMihomoDocumentWithGroups(routing, selected, groups, groupSlotMap, fullProxies)
	redDoc := assembleMihomoDocumentWithGroups(routing, selected, groups, groupSlotMap, redactedProxies)

	rawBytes, err := marshalMihomoYAML(fullDoc)
	if err != nil {
		return CompileArtifact{Preview: preview}, err
	}
	redBytes, err := marshalMihomoYAML(redDoc)
	if err != nil {
		return CompileArtifact{Preview: preview}, err
	}

	sum := sha256.Sum256(rawBytes)
	preview.SHA256 = hex.EncodeToString(sum[:])

	// Gate 2: Mihomo structural + optional binary validation
	valMode, valOK, valMsg := runMihomoValidationGate(ctx, rawBytes, true, effectiveStrictTier, scrubFn, extraSecrets)
	preview.ValidatorMode = valMode
	preview.ValidatorMessage = valMsg
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "mihomo_validator",
		Passed:   valOK,
		Message:  valMsg,
		Severity: map[bool]string{true: "info", false: "error"}[valOK],
	})
	if !valOK {
		preview.OK = false
		preview.Errors = append(preview.Errors, valMsg)
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrInvalidInput, valMsg)
	}

	// Gate 3: Secret Redaction verification (100% zero plaintext secrets in preview!)
	redStr := string(redBytes)
	if scrubFn != nil {
		redStr = scrubFn(redStr, extraSecrets...)
	}
	for _, sec := range extraSecrets {
		if len(sec) >= 4 && strings.Contains(redStr, sec) {
			redStr = strings.ReplaceAll(redStr, sec, "[REDACTED]")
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

func marshalMihomoYAML(doc mihomoDocument) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("marshal mihomo YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close mihomo YAML encoder: %w", err)
	}
	return buf.Bytes(), nil
}

func buildMihomoGroupsWithPolicy(
	routing RoutingProfile,
	selected []ProxyNode,
	tagByID map[string]string,
	strictTags, qualityTags, proxyTags, downloadTags, allTags, relayTags []string,
	strictGuard bool,
) ([]mihomoProxyGroup, map[string]string, bool) {
	return buildMihomoGroupsWithPolicyAndExtras(
		routing, selected, tagByID,
		strictTags, qualityTags, proxyTags, downloadTags, allTags, relayTags,
		nil, nil, strictGuard,
	)
}

func buildMihomoGroupsWithPolicyAndExtras(
	routing RoutingProfile,
	selected []ProxyNode,
	tagByID map[string]string,
	strictTags, qualityTags, proxyTags, downloadTags, allTags, relayTags []string,
	regionGroups []regionAutoGroupSpec,
	quotaStatusLabels []string,
	strictGuard bool,
) ([]mihomoProxyGroup, map[string]string, bool) {
	groupSlotMap := make(map[string]string)
	hasRelayGroup := false

	regionTagList := make([]string, 0, len(regionGroups))
	regionMihomoGroups := make([]mihomoProxyGroup, 0, len(regionGroups))
	for _, rg := range regionGroups {
		if len(rg.MemberTags) < 2 || rg.Tag == "" {
			continue
		}
		regionTagList = append(regionTagList, rg.Tag)
		regionMihomoGroups = append(regionMihomoGroups, mihomoProxyGroup{
			Name:      rg.Tag,
			Type:      "url-test",
			Proxies:   append([]string(nil), rg.MemberTags...),
			URL:       "https://www.gstatic.com/generate_204",
			Interval:  300,
			Tolerance: 50,
		})
	}

	if len(routing.PolicyGroups) == 0 {
		groups := buildMihomoProxyGroups(strictTags, qualityTags, proxyTags, downloadTags, allTags, strictGuard)
		for i := range groups {
			if groups[i].Name == "Proxy" {
				if len(regionTagList) > 0 {
					groups[i].Proxies = append(groups[i].Proxies, regionTagList...)
				}
				if len(quotaStatusLabels) > 0 {
					groups[i].Proxies = append(groups[i].Proxies, quotaStatusLabels...)
				}
			} else if (groups[i].Name == "Quality" || groups[i].Name == "Download") && len(regionTagList) > 0 {
				groups[i].Proxies = append(groups[i].Proxies, regionTagList...)
			}
		}
		directGrp := groups[len(groups)-1]
		groups = groups[:len(groups)-1]
		groups = append(groups, regionMihomoGroups...)
		if anyNodeUsesRelaySentinel(selected) && len(relayTags) > 0 {
			groups = append(groups, mihomoProxyGroup{
				Name:    RelaySelectorTag,
				Type:    "select",
				Proxies: append([]string(nil), relayTags...),
			})
			hasRelayGroup = true
		}
		groups = append(groups, directGrp)
		return groups, groupSlotMap, hasRelayGroup
	}

	var bizGroups []mihomoProxyGroup
	var bizNames []string
	emitted := make(map[string]bool)
	strictGroupNames := make(map[string]bool)
	hasRelaySpec := false
	quotaAttached := false

	for _, g := range routing.PolicyGroups {
		role := strings.ToLower(strings.TrimSpace(g.Role))
		if role == "relay" {
			hasRelaySpec = true
			continue
		}
		gName := compiledGroupOutboundTag(g)
		if gName == "" || emitted[gName] {
			continue
		}
		cands := candidateNodesForPolicyGroup(selected, g)
		members := make([]string, 0, len(cands)+len(regionTagList)+len(quotaStatusLabels))
		for _, cn := range cands {
			if t := tagByID[cn.ID]; t != "" {
				members = append(members, t)
			}
		}
		if len(members) == 0 {
			continue
		}
		if g.DefaultNodeID != "" {
			if dt := tagByID[g.DefaultNodeID]; dt != "" {
				for idx, m := range members {
					if m == dt && idx > 0 {
						reordered := make([]string, 0, len(members))
						reordered = append(reordered, dt)
						reordered = append(reordered, members[:idx]...)
						reordered = append(reordered, members[idx+1:]...)
						members = reordered
						break
					}
				}
			}
		}
		if len(regionTagList) > 0 && role != "strict" && !g.StrictNoExternalSub {
			members = append(members, regionTagList...)
		}
		if len(quotaStatusLabels) > 0 && role == "proxy" && !g.StrictNoExternalSub {
			members = append(members, quotaStatusLabels...)
			quotaAttached = true
		}
		if role == "strict" || g.StrictNoExternalSub {
			strictGroupNames[gName] = true
		}
		bizGroups = append(bizGroups, mihomoProxyGroup{
			Name:    gName,
			Type:    "select",
			Proxies: members,
		})
		bizNames = append(bizNames, gName)
		emitted[gName] = true
		if g.ID != "" {
			groupSlotMap[strings.ToLower(strings.TrimSpace(g.ID))] = gName
		}
		if g.Name != "" {
			groupSlotMap[strings.ToLower(strings.TrimSpace(g.Name))] = gName
		}
		if g.NameEN != "" {
			groupSlotMap[strings.ToLower(strings.TrimSpace(g.NameEN))] = gName
		}
	}
	if len(quotaStatusLabels) > 0 && !quotaAttached {
		for i := range bizGroups {
			if !strictGroupNames[bizGroups[i].Name] && bizGroups[i].Name != "Strict" {
				bizGroups[i].Proxies = append(bizGroups[i].Proxies, quotaStatusLabels...)
				break
			}
		}
	}

	var groups []mihomoProxyGroup
	if len(bizNames) > 0 && !emitted[GlobalSelectorTag] {
		globalMembers := make([]string, 0, len(bizNames)+1)
		// Put Proxy first in 全局 so default mode picks Proxy cleanly
		for _, bn := range bizNames {
			if bn == "Proxy" {
				globalMembers = append(globalMembers, "Proxy")
				break
			}
		}
		for _, bn := range bizNames {
			if bn != "Proxy" {
				globalMembers = append(globalMembers, bn)
			}
		}
		globalMembers = append(globalMembers, "DIRECT")
		groups = append(groups, mihomoProxyGroup{
			Name:    GlobalSelectorTag,
			Type:    "select",
			Proxies: globalMembers,
		})
	}

	groups = append(groups, bizGroups...)
	for _, rg := range regionMihomoGroups {
		if !emitted[rg.Name] {
			groups = append(groups, rg)
			emitted[rg.Name] = true
		}
	}

	if (hasRelaySpec || anyNodeUsesRelaySentinel(selected)) && len(relayTags) > 0 && !emitted[RelaySelectorTag] {
		groups = append(groups, mihomoProxyGroup{
			Name:    RelaySelectorTag,
			Type:    "select",
			Proxies: append([]string(nil), relayTags...),
		})
		hasRelayGroup = true
	}

	groups = append(groups, mihomoProxyGroup{
		Name:    "Direct",
		Type:    "select",
		Proxies: []string{"DIRECT"},
	})
	return groups, groupSlotMap, hasRelayGroup
}

func buildMihomoProxyGroups(strictTags, qualityTags, proxyTags, downloadTags, allTags []string, strictGuard bool) []mihomoProxyGroup {
	var groups []mihomoProxyGroup

	if len(strictTags) > 0 {
		groups = append(groups, mihomoProxyGroup{
			Name:    "Strict",
			Type:    "select",
			Proxies: append([]string(nil), strictTags...),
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
		groups = append(groups, mihomoProxyGroup{
			Name:    "Quality",
			Type:    "select",
			Proxies: append([]string(nil), qList...),
		})
	}

	pList := proxyTags
	if len(pList) == 0 {
		pList = allTags
	}
	if len(pList) > 0 {
		groups = append(groups, mihomoProxyGroup{
			Name:    "Proxy",
			Type:    "select",
			Proxies: append([]string(nil), pList...),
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
		groups = append(groups, mihomoProxyGroup{
			Name:    "Download",
			Type:    "select",
			Proxies: append([]string(nil), dList...),
		})
	}

	groups = append(groups, mihomoProxyGroup{
		Name:    "Direct",
		Type:    "select",
		Proxies: []string{"DIRECT"},
	})
	return groups
}

func buildMihomoProxy(n ProxyNode, tag, detourTag string, secrets map[string]string) (full map[string]any, redacted map[string]any) {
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
		p := map[string]any{
			"name":   tag,
			"server": n.Server,
			"port":   n.Port,
			"udp":    proto != "http",
		}
		if proto == "http" {
			delete(p, "udp")
		}
		if detourTag != "" && detourTag != "Direct" && detourTag != "DIRECT" && detourTag != "direct" {
			p["dialer-proxy"] = detourTag
		}
		switch proto {
		case "vless":
			p["type"] = "vless"
			p["uuid"] = sec("uuid")
			p["tls"] = true
			if flow := strFromAny(pub["flow"]); flow != "" {
				p["flow"] = flow
			}
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["servername"] = sni
			}
			p["client-fingerprint"] = firstNonEmpty(strFromAny(pub["fp"]), "chrome")
			if strings.EqualFold(strFromAny(pub["security"]), "reality") || strFromAny(pub["pbk"]) != "" {
				rOpts := map[string]any{
					"public-key": strFromAny(pub["pbk"]),
				}
				if sid := strFromAny(pub["shortId"]); sid != "" {
					rOpts["short-id"] = sid
				}
				p["reality-opts"] = rOpts
			}
			applyMihomoTransport(p, pub)
		case "anytls":
			p["type"] = "anytls"
			p["password"] = sec("password")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if fp := strFromAny(pub["fp"]); fp != "" {
				p["client-fingerprint"] = fp
			}
			if ins, _ := pub["insecure"].(bool); ins {
				p["skip-cert-verify"] = true
			}
		case "hysteria2":
			p["type"] = "hysteria2"
			p["password"] = sec("password")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if certSha := strings.TrimSpace(strFromAny(pub["certSha256"])); certSha != "" {
				p["fingerprint"] = certSha
			} else if ins, _ := pub["insecure"].(bool); ins || strings.TrimSpace(strFromAny(pub["certPem"])) != "" {
				p["skip-cert-verify"] = true
			}
			if obfs := strFromAny(pub["obfs"]); obfs != "" {
				p["obfs"] = obfs
				if op := sec("obfs_password"); op != "" {
					p["obfs-password"] = op
				}
			}
		case "trojan":
			p["type"] = "trojan"
			p["password"] = sec("password")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				p["skip-cert-verify"] = true
			}
			applyMihomoTransport(p, pub)
		case "shadowsocks":
			p["type"] = "ss"
			p["cipher"] = firstNonEmpty(strFromAny(pub["method"]), "2022-blake3-aes-128-gcm")
			p["password"] = sec("password")
		case "vmess":
			p["type"] = "vmess"
			p["uuid"] = sec("uuid")
			p["alterId"] = intFromAny(pub["alterId"])
			p["cipher"] = firstNonEmpty(strFromAny(pub["security"]), "auto")
			if tlsFlag, _ := pub["tls"].(bool); tlsFlag {
				p["tls"] = true
				if sni := strFromAny(pub["sni"]); sni != "" {
					p["servername"] = sni
				}
			}
			applyMihomoTransport(p, pub)
		case "tuic":
			p["type"] = "tuic"
			p["uuid"] = sec("uuid")
			p["password"] = sec("password")
			p["congestion-controller"] = firstNonEmpty(strFromAny(pub["congestionControl"]), "bbr")
			p["udp-relay-mode"] = firstNonEmpty(strFromAny(pub["udpRelayMode"]), "native")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				p["skip-cert-verify"] = true
			}
		case "http":
			p["type"] = "http"
			if u := sec("username"); u != "" {
				p["username"] = u
			}
			if pw := sec("password"); pw != "" {
				p["password"] = pw
			}
			if tlsFlag, _ := pub["tls"].(bool); tlsFlag {
				p["tls"] = true
				if sni := strFromAny(pub["sni"]); sni != "" {
					p["sni"] = sni
				}
				if ins, _ := pub["insecure"].(bool); ins {
					p["skip-cert-verify"] = true
				}
			}
		case "socks":
			p["type"] = "socks5"
			if u := sec("username"); u != "" {
				p["username"] = u
			}
			if pw := sec("password"); pw != "" {
				p["password"] = pw
			}
			if tlsFlag, _ := pub["tls"].(bool); tlsFlag {
				p["tls"] = true
				if ins, _ := pub["insecure"].(bool); ins {
					p["skip-cert-verify"] = true
				}
			}
		default:
			p["type"] = proto
		}
		return p
	}
	return build(false), build(true)
}

func applyMihomoTransport(p map[string]any, pub map[string]any) {
	trType := strings.ToLower(strings.TrimSpace(strFromAny(pub["type"])))
	switch trType {
	case "ws":
		p["network"] = "ws"
		wsOpts := map[string]any{}
		if pathVal := strFromAny(pub["path"]); pathVal != "" {
			wsOpts["path"] = pathVal
		}
		if hostVal := strFromAny(pub["host"]); hostVal != "" {
			wsOpts["headers"] = map[string]any{"Host": hostVal}
		}
		if len(wsOpts) > 0 {
			p["ws-opts"] = wsOpts
		}
	case "grpc":
		p["network"] = "grpc"
		if sn := strFromAny(pub["serviceName"]); sn != "" {
			p["grpc-opts"] = map[string]any{"grpc-service-name": sn}
		}
	case "http", "h2":
		p["network"] = "h2"
		h2Opts := map[string]any{}
		if pathVal := strFromAny(pub["path"]); pathVal != "" {
			h2Opts["path"] = pathVal
		}
		if hostVal := strFromAny(pub["host"]); hostVal != "" {
			h2Opts["host"] = []string{hostVal}
		}
		if len(h2Opts) > 0 {
			p["h2-opts"] = h2Opts
		}
	}
}

func assembleMihomoDocument(routing RoutingProfile, groups []mihomoProxyGroup, proxies []map[string]any) mihomoDocument {
	return assembleMihomoDocumentWithGroups(routing, nil, groups, nil, proxies)
}

func assembleMihomoDocumentWithGroups(
	routing RoutingProfile,
	selected []ProxyNode,
	groups []mihomoProxyGroup,
	groupSlotMap map[string]string,
	proxies []map[string]any,
) mihomoDocument {
	hasGroup := func(name string) bool {
		for _, g := range groups {
			if g.Name == name {
				return true
			}
		}
		return false
	}

	resolveSlot := func(slot string) string {
		if groupSlotMap != nil {
			if custom, ok := groupSlotMap[strings.ToLower(strings.TrimSpace(slot))]; ok && hasGroup(custom) {
				return custom
			}
		}
		if g, ok := findPolicyGroupForSlot(routing.PolicyGroups, slot); ok && strings.EqualFold(g.Role, "strict") {
			gName := compiledGroupOutboundTag(g)
			if gName != "" && hasGroup(gName) {
				return gName
			}
			return "REJECT"
		}
		return mihomoSlotToTarget(slot, hasGroup)
	}

	mtu := routing.L0Baseline.MobileMTU
	if mtu <= 0 {
		mtu = DefaultMobileMTU
	}

	ruleProviders := make(map[string]mihomoRuleProvider)
	providerProxy := "Proxy"
	if routing.L0Baseline.RuleSetBootstrapDirect {
		providerProxy = "DIRECT"
	} else if hasGroup("Download") {
		providerProxy = "Download"
	} else if !hasGroup("Proxy") {
		providerProxy = "Direct"
	}

	intervalSec := 86400
	if routing.L0Baseline.RuleSetBootstrapDirect {
		intervalSec = 604800 // 7d
	}

	ensureProvider := func(tag, customURL string) {
		if _, ok := ruleProviders[tag]; ok {
			return
		}
		behavior := "domain"
		if strings.HasPrefix(tag, "geoip-") {
			behavior = "ipcidr"
		}
		format := "mrs"
		ext := ".mrs"
		provURL := defaultMihomoRuleSetURL(tag, routing.L0Baseline.RuleSetBootstrapDirect)
		if u := strings.TrimSpace(customURL); u != "" && !strings.HasSuffix(strings.ToLower(u), ".srs") {
			provURL = u
			low := strings.ToLower(u)
			switch {
			case strings.HasSuffix(low, ".yaml"), strings.HasSuffix(low, ".yml"):
				format = "yaml"
				ext = ".yaml"
			case strings.HasSuffix(low, ".list"), strings.HasSuffix(low, ".txt"):
				format = "text"
				ext = ".list"
			}
		}
		ruleProviders[tag] = mihomoRuleProvider{
			Type:     "http",
			Behavior: behavior,
			Format:   format,
			URL:      provURL,
			Path:     "./ruleset/" + tag + ext,
			Interval: intervalSec,
			Proxy:    providerProxy,
		}
	}

	// L0 private / loopback LAN direct rules
	rules := []string{
		"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
	}

	nameserverPolicy := map[string]string{}
	if routing.L0Baseline.ECSEvaluate {
		nameserverPolicy["+.cn"] = "https://dns.alidns.com/dns-query"
	}

	// L1 Custom Rules (highest precedence)
	for _, r := range routing.L1CustomRules {
		if !r.Enabled || len(r.Values) == 0 {
			continue
		}
		target := resolveSlot(r.Slot)
		mt := strings.ToLower(strings.TrimSpace(r.MatchType))
		for _, rawVal := range r.Values {
			val := strings.TrimSpace(rawVal)
			if val == "" || strings.ContainsAny(val, ",\r\n\x00") {
				continue
			}
			switch mt {
			case "domain":
				rules = append(rules, fmt.Sprintf("DOMAIN,%s,%s", val, target))
			case "domain_suffix":
				clean := strings.TrimPrefix(val, ".")
				rules = append(rules, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", clean, target))
			case "domain_keyword":
				rules = append(rules, fmt.Sprintf("DOMAIN-KEYWORD,%s,%s", val, target))
			case "ip_cidr":
				if strings.Contains(val, ":") {
					rules = append(rules, fmt.Sprintf("IP-CIDR6,%s,%s,no-resolve", val, target))
				} else {
					rules = append(rules, fmt.Sprintf("IP-CIDR,%s,%s,no-resolve", val, target))
				}
			case "process_name":
				rules = append(rules, fmt.Sprintf("PROCESS-NAME,%s,%s", val, target))
			case "process_path":
				rules = append(rules, fmt.Sprintf("PROCESS-PATH,%s,%s", val, target))
			case "geosite":
				tag := val
				if !strings.HasPrefix(tag, "geosite-") {
					tag = "geosite-" + tag
				}
				ensureProvider(tag, "")
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s", tag, target))
				if routing.L0Baseline.DNSSplitBySlot || routing.L0Baseline.ECSEvaluate {
					nameserverPolicy["rule-set:"+tag] = mihomoDNSForSlot(r.Slot)
				}
			case "geoip":
				tag := val
				if !strings.HasPrefix(tag, "geoip-") {
					tag = "geoip-" + tag
				}
				ensureProvider(tag, "")
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s,no-resolve", tag, target))
			}
		}
	}

	emittedRuleSetPairs := make(map[string]bool)
	emitScenarioMihomo := func(sc ScenarioPreset) {
		if !sc.Enabled {
			return
		}
		target := resolveSlot(sc.Slot)
		for _, rawProc := range sc.ProcessNames {
			p := strings.TrimSpace(rawProc)
			if p != "" && !strings.ContainsAny(p, ",\r\n\x00") {
				rules = append(rules, fmt.Sprintf("PROCESS-NAME,%s,%s", p, target))
			}
		}
		for _, rawDom := range sc.Domains {
			d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(rawDom)), ".")
			if d != "" && !strings.ContainsAny(d, ",\r\n\x00") {
				if routing.L0Baseline.RejectQUIC && slotUsesHTTPProxy(sc.Slot, routing.PolicyGroups, selected) {
					rules = append(rules, fmt.Sprintf("AND,((NETWORK,UDP),(DOMAIN-SUFFIX,%s)),REJECT", d))
				}
				rules = append(rules, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", d, target))
				if (routing.L0Baseline.DNSSplitBySlot || routing.L0Baseline.ECSEvaluate) && strings.EqualFold(sc.Slot, "direct") {
					nameserverPolicy["+."+d] = "https://dns.alidns.com/dns-query"
				}
			}
		}
		for _, rawCIDR := range sc.IPCIDRs {
			c := strings.TrimSpace(rawCIDR)
			if c != "" && !strings.ContainsAny(c, ",\r\n\x00") {
				if strings.Contains(c, ":") {
					rules = append(rules, fmt.Sprintf("IP-CIDR6,%s,%s,no-resolve", c, target))
				} else {
					rules = append(rules, fmt.Sprintf("IP-CIDR,%s,%s,no-resolve", c, target))
				}
			}
		}
		for _, rawTag := range sc.RuleSetTags {
			tag := strings.TrimSpace(rawTag)
			if tag == "" || strings.ContainsAny(tag, ",\r\n\x00") {
				continue
			}
			ensureProvider(tag, "")
			pairKey := tag + "->" + target
			if emittedRuleSetPairs[pairKey] {
				continue
			}
			emittedRuleSetPairs[pairKey] = true
			if strings.HasPrefix(tag, "geoip-") {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s,no-resolve", tag, target))
			} else {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s", tag, target))
				if routing.L0Baseline.DNSSplitBySlot || routing.L0Baseline.ECSEvaluate {
					nameserverPolicy["rule-set:"+tag] = mihomoDNSForSlot(sc.Slot)
				}
			}
		}
	}

	// 1. Direct Scenarios (ToDesk / WeChat / CN Mirrors)
	for _, sc := range routing.ScenarioPresets {
		if sc.Enabled && strings.EqualFold(sc.Slot, "direct") && !strings.EqualFold(sc.ID, "sc_cn_base") {
			emitScenarioMihomo(sc)
		}
	}

	// 2. RejectQUIC / DoT 853 guard
	if routing.L0Baseline.RejectQUIC {
		rules = append(rules, "DST-PORT,853,REJECT")
		hasCN := false
		for _, sc := range routing.ScenarioPresets {
			if sc.Enabled && strings.EqualFold(sc.ID, "sc_cn_base") {
				ensureProvider("geosite-cn", "")
				hasCN = true
			}
		}
		for _, rs := range routing.L2RuleSets {
			if rs.Enabled {
				for _, t := range rs.RuleSetTags {
					if strings.TrimSpace(t) == "geosite-cn" {
						ensureProvider("geosite-cn", "")
						hasCN = true
					}
				}
			}
		}
		if hasCN {
			rules = append(rules, "AND,((NETWORK,UDP),(DST-PORT,443),(NOT,((RULE-SET,geosite-cn)))),REJECT")
		} else {
			rules = append(rules, "AND,((NETWORK,UDP),(DST-PORT,443)),REJECT")
		}
	}

	// 3. Emit Claude + scene-download (sc_dev_dl) BEFORE scene-ai (sc_ai_split) so *.hf.co weights hit Download!
	for _, sc := range routing.ScenarioPresets {
		if sc.Enabled && strings.EqualFold(sc.ID, "sc_claude") {
			emitScenarioMihomo(sc)
		}
	}
	for _, sc := range routing.ScenarioPresets {
		if sc.Enabled && strings.EqualFold(sc.ID, "sc_dev_dl") {
			emitScenarioMihomo(sc)
		}
	}
	for _, sc := range routing.ScenarioPresets {
		if !sc.Enabled {
			continue
		}
		if (strings.EqualFold(sc.Slot, "direct") && !strings.EqualFold(sc.ID, "sc_cn_base")) ||
			strings.EqualFold(sc.ID, "sc_claude") ||
			strings.EqualFold(sc.ID, "sc_dev_dl") {
			continue
		}
		emitScenarioMihomo(sc)
	}

	// 4. L2 RuleSet Presets
	for _, rs := range routing.L2RuleSets {
		if !rs.Enabled {
			continue
		}
		target := resolveSlot(rs.Slot)
		for _, rawProc := range rs.ProcessNames {
			p := strings.TrimSpace(rawProc)
			if p != "" && !strings.ContainsAny(p, ",\r\n\x00") {
				rules = append(rules, fmt.Sprintf("PROCESS-NAME,%s,%s", p, target))
			}
		}
		for _, rawDom := range rs.Domains {
			d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(rawDom)), ".")
			if d != "" && !strings.ContainsAny(d, ",\r\n\x00") {
				rules = append(rules, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", d, target))
			}
		}
		for idx, rawTag := range rs.RuleSetTags {
			tag := strings.TrimSpace(rawTag)
			if tag == "" || strings.ContainsAny(tag, ",\r\n\x00") {
				continue
			}
			customURL := ""
			if idx < len(rs.RuleSetURLs) {
				customURL = rs.RuleSetURLs[idx]
			}
			ensureProvider(tag, customURL)
			pairKey := tag + "->" + target
			if emittedRuleSetPairs[pairKey] {
				continue
			}
			emittedRuleSetPairs[pairKey] = true
			if strings.HasPrefix(tag, "geoip-") {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s,no-resolve", tag, target))
			} else {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s", tag, target))
				if routing.L0Baseline.DNSSplitBySlot || routing.L0Baseline.ECSEvaluate {
					nameserverPolicy["rule-set:"+tag] = mihomoDNSForSlot(rs.Slot)
				}
			}
		}
	}

	// Final catch-all MATCH
	finalTarget := resolveSlot(routing.FinalSlot)
	rules = append(rules, "MATCH,"+finalTarget)

	fakeIPRange := "198.18.0.1/16"
	var fakeIPFilter []string
	if routing.L0Baseline.EnableFakeIP {
		fakeIPRange = "198.19.0.1/16"
		fakeIPFilter = []string{
			"*.lan",
			"+.local",
			"localhost.ptlogin2.qq.com",
			"time.*.com",
			"ntp.*.com",
			"+.stun.*.*",
			"+.msftconnecttest.com",
			"+.msftncsi.com",
			"+.todesk.com",
			"+.oray.com",
			"+.oray.net",
			"+.rustdesk.com",
			"+.push.apple.com",
		}
		if _, hasCNProv := ruleProviders["geosite-cn"]; hasCNProv {
			fakeIPFilter = append(fakeIPFilter, "rule-set:geosite-cn")
		}
	}

	dnsCfg := mihomoDNSConfig{
		Enable:             true,
		IPv6:               !routing.L0Baseline.BlockAAAA,
		EnhancedMode:       "fake-ip",
		FakeIPRange:        fakeIPRange,
		FakeIPFilter:       fakeIPFilter,
		RespectRules:       routing.L0Baseline.DNSSplitBySlot || routing.L0Baseline.ECSEvaluate,
		DefaultNameserver:  []string{"223.5.5.5", "119.29.29.29"},
		Nameserver:         []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
		ProxyServerNamesrv: []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
		Fallback:           []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"},
	}
	if len(nameserverPolicy) > 0 {
		dnsCfg.NameserverPolicy = nameserverPolicy
	}

	var snifferCfg *mihomoSnifferConfig
	if sniffExcludes := collectSniffExcludeDomains(routing); len(sniffExcludes) > 0 {
		skipList := make([]string, 0, len(sniffExcludes))
		for _, d := range sniffExcludes {
			skipList = append(skipList, "+."+d)
		}
		snifferCfg = &mihomoSnifferConfig{
			Enable:              true,
			ForceDNSMapping:     true,
			ParsePureIP:         true,
			OverrideDestination: true,
			Sniff: map[string]mihomoSniffProto{
				"HTTP": {Ports: []any{80, "8080-8880"}},
				"TLS":  {Ports: []any{443, 8443}},
				"QUIC": {Ports: []any{443, 8443}},
			},
			SkipDomain: skipList,
		}
	}

	var orderedProviders map[string]mihomoRuleProvider
	if len(ruleProviders) > 0 {
		orderedProviders = ruleProviders
	}

	return mihomoDocument{
		MixedPort:     7890,
		AllowLan:      false,
		Mode:          "rule",
		LogLevel:      "warning",
		IPv6:          !routing.L0Baseline.BlockAAAA,
		UnifiedDelay:  true,
		TCPConcurrent: true,
		Sniffer:       snifferCfg,
		Tun: mihomoTunConfig{
			Enable:              true,
			Stack:               "system",
			MTU:                 mtu,
			AutoRoute:           true,
			AutoDetectInterface: true,
			DNSHijack:           []string{"any:53", "tcp://any:53"},
			StrictRoute:         true,
		},
		DNS:           dnsCfg,
		Proxies:       proxies,
		ProxyGroups:   groups,
		RuleProviders: orderedProviders,
		Rules:         rules,
	}
}

func mihomoSlotToTarget(slot string, hasGroup func(string) bool) string {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "block":
		return "REJECT"
	case "direct":
		if hasGroup("Direct") {
			return "Direct"
		}
		return "DIRECT"
	case "strict":
		if hasGroup("Strict") {
			return "Strict"
		}
		return "REJECT"
	case "quality":
		if hasGroup("Quality") {
			return "Quality"
		}
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	case "download":
		if hasGroup("Download") {
			return "Download"
		}
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	case "proxy":
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	default:
		if raw := strings.TrimSpace(slot); raw != "" && hasGroup(raw) {
			return raw
		}
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	}
}

func mihomoDNSForSlot(slot string) string {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "direct":
		return "https://dns.alidns.com/dns-query"
	default:
		return "https://1.1.1.1/dns-query"
	}
}

func defaultMihomoRuleSetURL(tag string, useCDN bool) string {
	if strings.HasPrefix(tag, "geoip-") {
		name := strings.TrimPrefix(tag, "geoip-")
		if useCDN {
			return "https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geoip/" + name + ".mrs"
		}
		return "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/" + name + ".mrs"
	}
	name := strings.TrimPrefix(tag, "geosite-")
	if name == "npm" {
		name = "npmjs"
	}
	if useCDN {
		return "https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geosite/" + name + ".mrs"
	}
	return "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/" + name + ".mrs"
}

func runMihomoValidationGate(
	ctx context.Context,
	rawYAML []byte,
	strictGuard bool,
	tierByTag map[string]string,
	scrubFn func(string, ...string) string,
	extraSecrets []string,
) (mode string, ok bool, message string) {
	if err := ValidateMihomoConfig(rawYAML, strictGuard, tierByTag); err != nil {
		return "builtin", false, err.Error()
	}
	bin, err := exec.LookPath("mihomo")
	if err != nil || strings.TrimSpace(bin) == "" {
		return "builtin", true, "Validated with built-in Clash/Mihomo structural checker (local mihomo binary not in PATH)"
	}
	tmp, err := os.CreateTemp("", "rh-mihomo-check-*.yaml")
	if err != nil {
		return "builtin", true, "Built-in Mihomo structural check passed (temp file creation skipped)"
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	_ = tmp.Chmod(0o600)
	if _, werr := tmp.Write(rawYAML); werr != nil {
		_ = tmp.Close()
		return "mihomo", false, "failed to stage temp config for mihomo -t"
	}
	_ = tmp.Close()

	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, bin, "-t", "-f", tmpPath)
	out, cerr := cmd.CombinedOutput()
	if cerr != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = cerr.Error()
		}
		if scrubFn != nil {
			msg = scrubFn(msg, extraSecrets...)
		}
		return "mihomo", false, "mihomo -t failed: " + msg
	}
	return "mihomo", true, "Verified by local `mihomo -t -f`"
}

// ValidateMihomoConfig enforces deterministic Clash/Mihomo YAML structural invariants:
//   - valid YAML document containing non-empty proxies, proxy-groups, and rules;
//   - unique proxy names, supported types (including http & socks5), valid server/port, and zero dangling dialer-proxy refs;
//   - unique proxy-group names with non-empty member lists and valid member targets;
//   - when strictGuard is true, zero non-strict nodes inside the "Strict" proxy-group;
//   - every RULE-SET references a declared rule-provider, and rules terminate with MATCH,<target>.
func ValidateMihomoConfig(rawYAML []byte, strictGuard bool, tierByTag map[string]string) error {
	var doc map[string]any
	if err := yaml.Unmarshal(rawYAML, &doc); err != nil {
		return fmt.Errorf("invalid Mihomo YAML: %w", err)
	}
	if len(doc) == 0 {
		return errors.New("Mihomo YAML document is empty")
	}

	rawProxies, ok := doc["proxies"].([]any)
	if !ok || len(rawProxies) == 0 {
		return errors.New("Mihomo config must contain at least one proxy")
	}

	validProxyTypes := map[string]bool{
		"vless": true, "anytls": true, "hysteria2": true,
		"trojan": true, "ss": true, "vmess": true, "tuic": true,
		"http": true, "socks5": true,
	}
	proxyNames := make(map[string]bool, len(rawProxies))
	dialerRefs := make(map[string]string)
	for i, item := range rawProxies {
		pm, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("proxies[%d] must be a mapping", i)
		}
		name := strings.TrimSpace(strFromAny(pm["name"]))
		tp := strings.ToLower(strings.TrimSpace(strFromAny(pm["type"])))
		srv := strings.TrimSpace(strFromAny(pm["server"]))
		port := intFromAny(pm["port"])
		if name == "" {
			return fmt.Errorf("proxies[%d] missing name", i)
		}
		if proxyNames[name] {
			return fmt.Errorf("duplicate Mihomo proxy name %q", name)
		}
		if !validProxyTypes[tp] {
			return fmt.Errorf("proxy %q has unsupported Mihomo type %q", name, tp)
		}
		if srv == "" || port <= 0 || port > 65535 {
			return fmt.Errorf("proxy %q has invalid server/port (%q:%d)", name, srv, port)
		}
		proxyNames[name] = true
		if dp := strings.TrimSpace(strFromAny(pm["dialer-proxy"])); dp != "" {
			dialerRefs[name] = dp
		}
	}

	rawGroups, ok := doc["proxy-groups"].([]any)
	if !ok || len(rawGroups) == 0 {
		return errors.New("Mihomo config must contain at least one proxy-group")
	}
	validGroupTypes := map[string]bool{
		"select": true, "url-test": true, "fallback": true, "load-balance": true, "relay": true,
	}
	groupNames := make(map[string]bool, len(rawGroups))
	for i, item := range rawGroups {
		gm, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("proxy-groups[%d] must be a mapping", i)
		}
		gname := strings.TrimSpace(strFromAny(gm["name"]))
		if gname == "" {
			return fmt.Errorf("proxy-groups[%d] missing name", i)
		}
		gtype := strings.ToLower(strings.TrimSpace(strFromAny(gm["type"])))
		if !validGroupTypes[gtype] {
			return fmt.Errorf("proxy-group %q has unsupported Mihomo type %q", gname, gtype)
		}
		if groupNames[gname] {
			return fmt.Errorf("duplicate Mihomo proxy-group %q", gname)
		}
		if proxyNames[gname] {
			return fmt.Errorf("Mihomo proxy-group %q collides with proxy name %q", gname, gname)
		}
		groupNames[gname] = true
	}

	// Verify dialer-proxy references exist (proxy or group) and contain zero cycles (A -> A or A -> B -> A)
	for pName, dp := range dialerRefs {
		if !proxyNames[dp] && !groupNames[dp] {
			return fmt.Errorf("proxy %q references unknown dialer-proxy %q", pName, dp)
		}
		visited := map[string]bool{pName: true}
		cur := dp
		for hops := 0; cur != "" && hops <= len(dialerRefs)+1; hops++ {
			if visited[cur] {
				return fmt.Errorf("Mihomo dialer-proxy cycle detected involving %q", cur)
			}
			visited[cur] = true
			next, ok := dialerRefs[cur]
			if !ok {
				break
			}
			cur = next
		}
	}

	builtinTargets := map[string]bool{"DIRECT": true, "REJECT": true}
	for _, item := range rawGroups {
		gm, _ := item.(map[string]any)
		gname := strings.TrimSpace(strFromAny(gm["name"]))
		members, _ := gm["proxies"].([]any)
		if len(members) == 0 {
			return fmt.Errorf("proxy-group %q cannot have empty proxies list", gname)
		}
		for _, rawM := range members {
			m := strings.TrimSpace(strFromAny(rawM))
			if !builtinTargets[m] && !proxyNames[m] && !groupNames[m] {
				return fmt.Errorf("proxy-group %q references unknown member %q", gname, m)
			}
			if strictGuard && gname == "Strict" && len(tierByTag) > 0 {
				if tierByTag[m] != "strict" {
					return fmt.Errorf("Strict Guard violation: non-strict node %q present in Strict proxy-group", m)
				}
			}
		}
	}

	if snifferMap, ok := doc["sniffer"].(map[string]any); ok {
		if enabled, _ := snifferMap["enable"].(bool); enabled {
			sniffProtoMap, _ := snifferMap["sniff"].(map[string]any)
			if len(sniffProtoMap) == 0 {
				return errors.New("Mihomo sniffer.enable=true requires a non-empty sniff protocol block")
			}
		}
	}

	declaredProviders := make(map[string]bool)
	if rpMap, ok := doc["rule-providers"].(map[string]any); ok {
		for k, rawProv := range rpMap {
			declaredProviders[strings.TrimSpace(k)] = true
			if pm, ok := rawProv.(map[string]any); ok {
				if provURL := strings.ToLower(strings.TrimSpace(strFromAny(pm["url"]))); strings.HasSuffix(provURL, "/geo/geosite/npm.mrs") {
					return fmt.Errorf("rule-provider %q points to 404 path /geo/geosite/npm.mrs (must use npmjs.mrs)", k)
				}
			}
		}
	}

	rawRules, ok := doc["rules"].([]any)
	if !ok || len(rawRules) == 0 {
		return errors.New("Mihomo config must contain at least one routing rule")
	}
	var lastRule string
	for i, item := range rawRules {
		r := strings.TrimSpace(strFromAny(item))
		if r == "" {
			return fmt.Errorf("rules[%d] cannot be empty", i)
		}
		parts := strings.Split(r, ",")
		kind := strings.ToUpper(strings.TrimSpace(parts[0]))
		if kind == "RULE-SET" {
			if len(parts) < 3 {
				return fmt.Errorf("rules[%d] invalid RULE-SET syntax %q", i, r)
			}
			prov := strings.TrimSpace(parts[1])
			if !declaredProviders[prov] {
				return fmt.Errorf("rules[%d] references undeclared rule-provider %q", i, prov)
			}
			tgt := strings.TrimSpace(parts[2])
			if !builtinTargets[tgt] && !groupNames[tgt] && !proxyNames[tgt] {
				return fmt.Errorf("rules[%d] references unknown target %q", i, tgt)
			}
		} else if kind == "MATCH" {
			if len(parts) < 2 {
				return fmt.Errorf("rules[%d] invalid MATCH syntax %q", i, r)
			}
			tgt := strings.TrimSpace(parts[1])
			if !builtinTargets[tgt] && !groupNames[tgt] && !proxyNames[tgt] {
				return fmt.Errorf("rules[%d] MATCH references unknown target %q", i, tgt)
			}
		}
		lastRule = r
	}
	if !strings.HasPrefix(strings.ToUpper(lastRule), "MATCH,") {
		return fmt.Errorf("Mihomo rules must terminate with MATCH,<target>, got %q", lastRule)
	}

	_ = sort.StringsAreSorted
	return nil
}
