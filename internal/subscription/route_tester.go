package subscription

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path"
	"strings"
)

type ruleSetHeuristic struct {
	tags    []string
	domains []string
	cidrs   []string
}

var builtinRuleSetHeuristics = []ruleSetHeuristic{
	{
		tags:    []string{"geosite-anthropic"},
		domains: []string{"claude.ai", "anthropic.com", "claude.com", "claudeusercontent.com"},
	},
	{
		tags:    []string{"geosite-openai"},
		domains: []string{"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com"},
	},
	{
		tags:    []string{"geosite-google-gemini", "geosite-google"},
		domains: []string{"gemini.google.com", "aistudio.google.com", "googleapis.com", "google.com", "youtube.com", "googlevideo.com"},
	},
	{
		tags:    []string{"geosite-twitter"},
		domains: []string{"x.com", "twitter.com", "twimg.com", "t.co"},
	},
	{
		tags:    []string{"geosite-telegram", "geoip-telegram"},
		domains: []string{"t.me", "telegram.org", "telegram.me", "telegra.ph"},
		cidrs:   []string{"91.108.4.0/22", "91.108.8.0/22", "91.108.56.0/22", "149.154.160.0/20"},
	},
	{
		tags:    []string{"geosite-github", "geosite-docker", "geosite-pypi", "geosite-python", "geosite-npm"},
		domains: []string{"github.com", "githubusercontent.com", "githubassets.com", "docker.io", "docker.com", "ghcr.io", "pypi.org", "files.pythonhosted.org", "npmjs.org", "registry.npmjs.org"},
	},
	{
		tags:    []string{"geosite-huggingface"},
		domains: []string{"huggingface.co", "hf.co"},
	},
	{
		tags:    []string{"geosite-netflix", "geosite-disney", "geosite-spotify"},
		domains: []string{"netflix.com", "nflxvideo.net", "disneyplus.com", "spotify.com"},
	},
	{
		tags:    []string{"geosite-cn", "geoip-cn"},
		domains: []string{"baidu.com", "qq.com", "weixin.qq.com", "taobao.com", "tmall.com", "jd.com", "aliyun.com", "aliyuncs.com", "bilibili.com", "zhihu.com", "douyin.com", "163.com", "sina.com.cn", "weibo.com", "csdn.net", "meituan.com", "12306.cn", "gov.cn", "edu.cn"},
		cidrs:   []string{"223.5.5.0/24", "223.6.6.0/24", "114.114.114.0/24", "119.29.29.0/24", "180.76.76.0/24"},
	},
	{
		tags:  []string{"geoip-private", "geosite-private"},
		cidrs: []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10"},
	},
}

// SimulateRoute evaluates a target (domain, IPv4, IPv6, or process name) deterministically
// against a RoutingProfile's L0 -> L1 -> ScenarioPresets/L2 -> ECS -> FINAL pipeline and reports
// the matched rule, target slot, DNS/FakeIP/ECS path, hop chain (including 跟随「中转」组),
// mobile process-stripping status, and active candidate nodes from the local proxy pool.
func (m *Manager) SimulateRoute(ctx context.Context, in SimulateRouteInput) (SimulateRouteResult, error) {
	rawTarget := strings.TrimSpace(in.Target)
	if rawTarget == "" {
		return SimulateRouteResult{}, fmt.Errorf("%w: target is required", ErrInvalidInput)
	}
	if cleanTarget, _, _ := classifyRouteTarget(rawTarget); strings.TrimSpace(cleanTarget) == "" {
		return SimulateRouteResult{}, fmt.Errorf("%w: target is required", ErrInvalidInput)
	}
	queryType := strings.ToUpper(strings.TrimSpace(in.QueryType))
	if queryType == "" {
		queryType = "A"
	}
	switch queryType {
	case "A", "AAAA", "HTTPS", "QUIC":
	default:
		return SimulateRouteResult{}, fmt.Errorf("%w: queryType must be A, AAAA, HTTPS, or QUIC, got %q", ErrInvalidInput, in.QueryType)
	}

	profileID := strings.TrimSpace(in.RoutingProfileID)
	if profileID == "" {
		profileID = OfficialRoutingProfileID
	}
	rpRec, err := m.store.GetRoutingProfile(ctx, profileID)
	if err != nil {
		return SimulateRouteResult{}, fmt.Errorf("load routing profile %q: %w", profileID, err)
	}
	routing := routingProfileRecordToDTO(rpRec)

	allNodes, err := m.listAllNodes(ctx)
	if err != nil {
		return SimulateRouteResult{}, err
	}

	return EvaluateRouteSimulation(routing, allNodes, rawTarget, queryType), nil
}

// EvaluateRouteSimulation is the pure deterministic core of SimulateRoute (also directly unit-testable).
func EvaluateRouteSimulation(routing RoutingProfile, allNodes []ProxyNode, rawTarget, queryType string) SimulateRouteResult {
	target, targetKind, parsedAddr := classifyRouteTarget(rawTarget)
	lower := strings.ToLower(target)
	qType := strings.ToUpper(strings.TrimSpace(queryType))
	if qType == "" {
		qType = "A"
	}

	byID := make(map[string]ProxyNode, len(allNodes))
	for _, n := range allNodes {
		n.DetourNodeID = NormalizeDetourNodeID(n.DetourNodeID)
		byID[n.ID] = n
	}
	relayCands := selectRelayCandidateNodes(allNodes)
	defaultRelayName := ""
	defRelayID := defaultRelayNodeIDFromGroups(routing.PolicyGroups)
	if defRelayID != "" {
		for _, rc := range relayCands {
			if rc.ID == defRelayID {
				defaultRelayName = rc.Name
				break
			}
		}
	}
	if defaultRelayName == "" && len(relayCands) > 0 {
		defaultRelayName = relayCands[0].Name
	}

	build := func(layer, matchedRule, slot, ruleID, presetID, kindOverride, customDNSNote string, isProcessRule bool) SimulateRouteResult {
		kind := targetKind
		if kindOverride != "" {
			kind = kindOverride
		}
		cleanSlot := normalizeSlotPreserveCase(slot, routing.PolicyGroups)
		if cleanSlot == "" {
			cleanSlot = "proxy"
		}

		// Active QUIC rejection check on non-direct overseas / HTTP-proxy slots
		if qType == "QUIC" && !strings.EqualFold(cleanSlot, "direct") && !strings.EqualFold(cleanSlot, "block") {
			if routing.L0Baseline.RejectQUIC || slotUsesHTTPProxy(cleanSlot, routing.PolicyGroups, allNodes) {
				return SimulateRouteResult{
					RoutingProfileID:   routing.ID,
					Target:             target,
					TargetKind:         kind,
					QueryType:          qType,
					MatchedLayer:       "L0",
					MatchedRule:        "l0.rejectQuic (ICMP no_drop -> fallback TCP)",
					TargetSlot:         "block",
					TargetGroupName:    "Block",
					DNSRouteNote:       "QUIC/UDP actively rejected (no_drop: true) -> client falls back to TCP immediately",
					HopChain:           []string{"Reject QUIC (ICMP no_drop -> TCP)"},
					CandidateNodeCount: 0,
					CandidateSample:    []string{},
				}
			}
		}

		groupSpec, hasGroupSpec := findPolicyGroupForSlot(routing.PolicyGroups, cleanSlot)
		var cands []ProxyNode
		if strings.EqualFold(cleanSlot, "direct") || strings.EqualFold(cleanSlot, "block") {
			cands = nil
		} else if hasGroupSpec {
			cands = candidateNodesForPolicyGroup(allNodes, groupSpec)
			if groupSpec.DefaultNodeID != "" {
				for idx, cn := range cands {
					if cn.ID == groupSpec.DefaultNodeID && idx > 0 {
						reordered := make([]ProxyNode, 0, len(cands))
						reordered = append(reordered, cn)
						reordered = append(reordered, cands[:idx]...)
						reordered = append(reordered, cands[idx+1:]...)
						cands = reordered
						break
					}
				}
			}
		} else {
			cands = candidateNodesForRouteSlot(allNodes, strings.ToLower(cleanSlot))
		}

		sampleLimit := 5
		if len(cands) < sampleLimit {
			sampleLimit = len(cands)
		}
		sample := make([]string, 0, sampleLimit)
		for i := 0; i < sampleLimit; i++ {
			sample = append(sample, cands[i].Name)
		}

		groupDisplay := resolveDisplayGroupName(cleanSlot, groupSpec, hasGroupSpec)
		isLockedStrict := (strings.EqualFold(cleanSlot, "strict") || (hasGroupSpec && strings.EqualFold(groupSpec.Role, "strict"))) && len(cands) == 0
		if isLockedStrict {
			cleanSlot = "block"
			groupDisplay = groupDisplay + " (Auto-Blocked · 0 Strict)"
		}
		hopChain := buildSimulationHopChain(cleanSlot, groupDisplay, cands, byID, defaultRelayName)
		if isLockedStrict {
			hopChain = []string{groupDisplay, "Block (REJECT · 0 Strict Nodes)"}
		}

		dnsNote := customDNSNote
		if dnsNote == "" {
			if isLockedStrict {
				dnsNote = "dns_reject (Strict slot locked: 0 strict nodes available)"
			} else {
				dnsNote = routeDNSNoteV4(cleanSlot, groupDisplay, kind, routing.L0Baseline)
			}
		}

		mobileFallback := ""
		if isProcessRule {
			mobileFallback = "Desktop-only process rule; auto-stripped on singbox_mobile (domain rules remain active)"
		}

		return SimulateRouteResult{
			RoutingProfileID:      routing.ID,
			Target:                target,
			TargetKind:            kind,
			QueryType:             qType,
			MatchedLayer:          layer,
			MatchedRule:           matchedRule,
			MatchedRuleID:         ruleID,
			MatchedPresetID:       presetID,
			TargetSlot:            cleanSlot,
			TargetGroupName:       groupDisplay,
			DNSRouteNote:          dnsNote,
			HopChain:              hopChain,
			MobileStrippedProcess: isProcessRule,
			MobileFallbackNote:    mobileFallback,
			CandidateNodeCount:    len(cands),
			CandidateSample:       sample,
		}
	}

	// 1. L0 Baseline guards (blockAAAA / blockHttpsSvcb)
	if routing.L0Baseline.BlockAAAA && (qType == "AAAA" || targetKind == "ipv6") {
		dnsNote := "dns_block (NXDOMAIN / RCODE_REFUSED)"
		ruleName := "l0.blockAAAA"
		if routing.L0Baseline.PredefinedNoErrorAAAA {
			dnsNote = "predefined NOERROR (empty AAAA answer; instant IPv4 fallback)"
		}
		return build("L0", ruleName, "block", "", "", "", dnsNote, false)
	}
	if routing.L0Baseline.BlockHttpsSvcb && qType == "HTTPS" {
		dnsNote := "dns_block (NXDOMAIN / RCODE_REFUSED)"
		ruleName := "l0.blockHttpsSvcb"
		if routing.L0Baseline.PredefinedNoErrorAAAA {
			dnsNote = "predefined NOERROR (empty HTTPS/SVCB answer; blocks ECH/H3 stall)"
		}
		return build("L0", ruleName, "block", "", "", "", dnsNote, false)
	}

	// 2. L1 Custom Rules (evaluated strictly top-to-bottom)
	for _, rule := range routing.L1CustomRules {
		if !rule.Enabled || len(rule.Values) == 0 {
			continue
		}
		mt := strings.ToLower(strings.TrimSpace(rule.MatchType))
		for _, rawVal := range rule.Values {
			val := strings.TrimSpace(rawVal)
			if val == "" {
				continue
			}
			valLow := strings.ToLower(val)
			switch mt {
			case "domain":
				if targetKind == "domain" && lower == valLow {
					return build("L1", fmt.Sprintf("domain:%s", val), rule.Slot, rule.ID, "", "", "", false)
				}
			case "domain_suffix":
				cleanSfx := strings.TrimPrefix(valLow, ".")
				if targetKind == "domain" && (lower == cleanSfx || strings.HasSuffix(lower, "."+cleanSfx)) {
					return build("L1", fmt.Sprintf("domain_suffix:%s", val), rule.Slot, rule.ID, "", "", "", false)
				}
			case "domain_keyword":
				if targetKind == "domain" && strings.Contains(lower, valLow) {
					return build("L1", fmt.Sprintf("domain_keyword:%s", val), rule.Slot, rule.ID, "", "", "", false)
				}
			case "ip_cidr":
				if parsedAddr.IsValid() && matchIPOrCIDR(parsedAddr, val) {
					return build("L1", fmt.Sprintf("ip_cidr:%s", val), rule.Slot, rule.ID, "", "", "", false)
				}
			case "process_name", "process_path":
				if targetKind != "ipv4" && targetKind != "ipv6" && matchProcessName(target, val) {
					return build("L1", fmt.Sprintf("%s:%s", mt, val), rule.Slot, rule.ID, "", "process", "process rule (no DNS query; stripped on singbox_mobile)", true)
				}
			case "geosite":
				tag := valLow
				if !strings.HasPrefix(tag, "geosite-") {
					tag = "geosite-" + tag
				}
				if matchHeuristicTag(tag, lower, targetKind, parsedAddr) {
					return build("L1", fmt.Sprintf("geosite:%s", val), rule.Slot, rule.ID, "", "", "", false)
				}
			case "geoip":
				tag := valLow
				if !strings.HasPrefix(tag, "geoip-") {
					tag = "geoip-" + tag
				}
				if matchHeuristicTag(tag, lower, targetKind, parsedAddr) {
					return build("L1", fmt.Sprintf("geoip:%s", val), rule.Slot, rule.ID, "", "", "", false)
				}
			}
		}
	}

	// Pre-index enabled ScenarioPresets by inline tag for ExcludeRuleSetTags evaluation
	scenarioByInlineTag := make(map[string]ScenarioPreset, len(routing.ScenarioPresets))
	for _, sc := range routing.ScenarioPresets {
		if sc.Enabled {
			scenarioByInlineTag[inlineTagForScenario(sc.ID)] = sc
		}
	}

	matchesScenario := func(sc ScenarioPreset) (matched bool, detail string, isProc bool) {
		if !sc.Enabled {
			return false, "", false
		}
		// Check exclusions first (e.g. sc_ai_split excludes "scene-download")
		for _, rawEx := range sc.ExcludeRuleSetTags {
			exTag := strings.TrimSpace(rawEx)
			if exTag == "" {
				continue
			}
			if exSc, ok := scenarioByInlineTag[exTag]; ok {
				if m, _, _ := matchScenarioInlineOnly(exSc, target, lower, targetKind, parsedAddr); m {
					return false, "", false
				}
			} else if matchHeuristicTag(strings.ToLower(exTag), lower, targetKind, parsedAddr) {
				return false, "", false
			}
		}
		return matchScenarioPrimitives(sc, target, lower, targetKind, parsedAddr)
	}

	// 3a. Direct Scenario Presets (ToDesk / WeChat / CN Mirrors)
	for _, sc := range routing.ScenarioPresets {
		if sc.Enabled && strings.EqualFold(sc.Slot, "direct") && !strings.EqualFold(sc.ID, "sc_cn_base") {
			if ok, detail, isProc := matchesScenario(sc); ok {
				dnsOverride := ""
				kindOverride := ""
				if isProc {
					kindOverride = "process"
					dnsOverride = "dns_direct (223.5.5.5; desktop process bypass, stripped on mobile)"
				}
				return build("L2", fmt.Sprintf("scenario:%s (%s)", sc.ID, detail), sc.Slot, "", sc.ID, kindOverride, dnsOverride, isProc)
			}
		}
	}

	// 3b. Remaining Scenario Presets (Claude, AI Split, Dev Downloads, CN Base)
	for _, sc := range routing.ScenarioPresets {
		if !sc.Enabled || (strings.EqualFold(sc.Slot, "direct") && !strings.EqualFold(sc.ID, "sc_cn_base")) {
			continue
		}
		if ok, detail, isProc := matchesScenario(sc); ok {
			dnsOverride := ""
			kindOverride := ""
			if isProc {
				kindOverride = "process"
			}
			return build("L2", fmt.Sprintf("scenario:%s (%s)", sc.ID, detail), sc.Slot, "", sc.ID, kindOverride, dnsOverride, isProc)
		}
	}

	// 3c. L2 RuleSet Presets (evaluated top-to-bottom)
	for _, rs := range routing.L2RuleSets {
		if !rs.Enabled {
			continue
		}
		excluded := false
		for _, ex := range rs.ExcludeRuleSetTags {
			exClean := strings.TrimSpace(ex)
			if exSc, ok := scenarioByInlineTag[exClean]; ok {
				if m, _, _ := matchScenarioInlineOnly(exSc, target, lower, targetKind, parsedAddr); m {
					excluded = true
					break
				}
			} else if matchHeuristicTag(strings.ToLower(exClean), lower, targetKind, parsedAddr) {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		for _, p := range rs.ProcessNames {
			if targetKind != "ipv4" && targetKind != "ipv6" && matchProcessName(target, p) {
				return build("L2", fmt.Sprintf("process_name:%s", p), rs.Slot, "", rs.ID, "process", "", true)
			}
		}
		for _, d := range rs.Domains {
			cleanSfx := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), ".")
			if targetKind == "domain" && cleanSfx != "" && (lower == cleanSfx || strings.HasSuffix(lower, "."+cleanSfx)) {
				return build("L2", fmt.Sprintf("domain_suffix:%s", cleanSfx), rs.Slot, "", rs.ID, "", "", false)
			}
		}
		for _, rawTag := range rs.RuleSetTags {
			tag := strings.ToLower(strings.TrimSpace(rawTag))
			if tag == "" {
				continue
			}
			if matchHeuristicTag(tag, lower, targetKind, parsedAddr) {
				return build("L2", fmt.Sprintf("rule_set:%s", rawTag), rs.Slot, "", rs.ID, "", "", false)
			}
		}
	}

	// 4. Built-in private/loopback IP fallback to direct (mirrors sing-box ip_is_private & Mihomo LAN direct)
	if parsedAddr.IsValid() && (parsedAddr.IsPrivate() || parsedAddr.IsLoopback() || parsedAddr.IsLinkLocalUnicast()) {
		return build("L0", "l0.private_ip_direct", "direct", "", "", "", "local LAN/loopback IP (no DNS query)", false)
	}

	// 5. Unknown domestic .cn domain under ECSEvaluate (223.5.5.0/24 + match_response geoip-cn -> direct)
	if targetKind == "domain" && (strings.HasSuffix(lower, ".cn") || strings.HasSuffix(lower, ".xn--fiqs8s")) {
		if routing.L0Baseline.ECSEvaluate {
			return build(
				"L2",
				"ecs_evaluate:geoip-cn (223.5.5.0/24)",
				"direct",
				"",
				"",
				"",
				"ECS 223.5.5.0/24 evaluate -> match_response geoip-cn -> dns_direct (223.5.5.5)",
				false,
			)
		}
		finalSlot := firstNonEmpty(routing.FinalSlot, "proxy")
		return build(
			"FINAL",
			fmt.Sprintf("final:%s", strings.ToLower(strings.TrimSpace(finalSlot))),
			finalSlot,
			"",
			"",
			"",
			"ECS disabled -> unknown .cn domain resolved via remote DoH ("+routeDNSNoteForSlot(strings.ToLower(strings.TrimSpace(finalSlot)), routing.L0Baseline.DNSSplitBySlot)+")",
			false,
		)
	}

	// 6. FINAL catch-all slot
	finalSlot := firstNonEmpty(routing.FinalSlot, "proxy")
	return build("FINAL", fmt.Sprintf("final:%s", strings.ToLower(strings.TrimSpace(finalSlot))), finalSlot, "", "", "", "", false)
}

func matchScenarioInlineOnly(sc ScenarioPreset, target, lower, targetKind string, parsedAddr netip.Addr) (bool, string, bool) {
	if targetKind != "ipv4" && targetKind != "ipv6" {
		for _, p := range sc.ProcessNames {
			if pt := strings.TrimSpace(p); pt != "" && matchProcessName(target, pt) {
				return true, "process_name:" + pt, true
			}
		}
	}
	if targetKind == "domain" {
		for _, d := range sc.Domains {
			cleanSfx := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), ".")
			if cleanSfx != "" && (lower == cleanSfx || strings.HasSuffix(lower, "."+cleanSfx)) {
				return true, "domain_suffix:" + cleanSfx, false
			}
		}
	}
	if parsedAddr.IsValid() {
		for _, c := range sc.IPCIDRs {
			if ct := strings.TrimSpace(c); ct != "" && matchIPOrCIDR(parsedAddr, ct) {
				return true, "ip_cidr:" + ct, false
			}
		}
	}
	return false, "", false
}

func matchScenarioPrimitives(sc ScenarioPreset, target, lower, targetKind string, parsedAddr netip.Addr) (bool, string, bool) {
	if ok, detail, isProc := matchScenarioInlineOnly(sc, target, lower, targetKind, parsedAddr); ok {
		return true, detail, isProc
	}
	for _, rawTag := range sc.RuleSetTags {
		tag := strings.ToLower(strings.TrimSpace(rawTag))
		if tag != "" && matchHeuristicTag(tag, lower, targetKind, parsedAddr) {
			return true, "rule_set:" + strings.TrimSpace(rawTag), false
		}
	}
	return false, "", false
}

func normalizeSlotPreserveCase(slot string, groups []PolicyGroupSpec) string {
	raw := strings.TrimSpace(slot)
	low := strings.ToLower(raw)
	switch low {
	case "strict", "quality", "proxy", "download", "direct", "block":
		return low
	}
	for _, g := range groups {
		if strings.EqualFold(g.ID, raw) || strings.EqualFold(g.Name, raw) || strings.EqualFold(g.NameEN, raw) {
			switch strings.ToLower(strings.TrimSpace(g.Role)) {
			case "strict", "quality", "proxy", "download":
				if g.ID == "" || strings.EqualFold(g.ID, g.Role) {
					return strings.ToLower(strings.TrimSpace(g.Role))
				}
			}
			return firstNonEmpty(g.ID, g.Name)
		}
	}
	return low
}

func findPolicyGroupForSlot(groups []PolicyGroupSpec, slot string) (PolicyGroupSpec, bool) {
	for _, g := range groups {
		if strings.EqualFold(g.Role, "relay") {
			continue
		}
		if strings.EqualFold(g.ID, slot) || strings.EqualFold(g.Name, slot) || strings.EqualFold(g.NameEN, slot) || strings.EqualFold(g.Role, slot) {
			return g, true
		}
	}
	return PolicyGroupSpec{}, false
}

func resolveDisplayGroupName(slot string, g PolicyGroupSpec, hasGroup bool) string {
	if strings.EqualFold(slot, "direct") {
		return "Direct"
	}
	if strings.EqualFold(slot, "block") {
		return "Block"
	}
	if hasGroup && strings.TrimSpace(g.Name) != "" {
		return strings.TrimSpace(g.Name)
	}
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "strict":
		return "Strict"
	case "quality":
		return "Quality"
	case "proxy":
		return "Proxy"
	case "download":
		return "Download"
	default:
		return slot
	}
}

func buildSimulationHopChain(slot, groupDisplay string, cands []ProxyNode, byID map[string]ProxyNode, defaultRelayName string) []string {
	if strings.EqualFold(slot, "direct") {
		return []string{"Direct"}
	}
	if strings.EqualFold(slot, "block") {
		return []string{"Block (REJECT)"}
	}
	if len(cands) == 0 {
		return []string{groupDisplay}
	}
	picked := cands[0]
	det := NormalizeDetourNodeID(picked.DetourNodeID)
	if det == DetourRelayGroupSentinel {
		if defaultRelayName != "" {
			return []string{groupDisplay, fmt.Sprintf("跟随「中转」组 (%s)", defaultRelayName), picked.Name}
		}
		return []string{groupDisplay, "跟随「中转」组", picked.Name}
	}
	if det != "" {
		if parent, ok := byID[det]; ok {
			return []string{groupDisplay, parent.Name, picked.Name}
		}
	}
	return []string{groupDisplay, picked.Name}
}

func routeDNSNoteV4(slot, groupDisplay, targetKind string, l0 RoutingBaseline) string {
	low := strings.ToLower(strings.TrimSpace(slot))
	if low == "block" {
		return "dns_block (NXDOMAIN / RCODE_REFUSED)"
	}
	if low == "direct" {
		if targetKind == "ipv4" || targetKind == "ipv6" {
			return "direct IP (no DNS query)"
		}
		return "dns_direct (223.5.5.5 real IP)"
	}
	base := routeDNSNoteForSlot(low, l0.DNSSplitBySlot)
	if low != "strict" && low != "quality" && low != "proxy" && low != "download" && l0.DNSSplitBySlot {
		base = fmt.Sprintf("dns_custom (1.1.1.1 via %s)", groupDisplay)
	}
	if l0.EnableFakeIP && targetKind == "domain" {
		return "FakeIP (198.19.0.0/16) -> " + base
	}
	return base
}

func classifyRouteTarget(raw string) (clean string, kind string, addr netip.Addr) {
	t := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(t), "process:") {
		return strings.TrimSpace(t[len("process:"):]), "process", netip.Addr{}
	}
	if strings.Contains(t, "://") {
		if u, err := url.Parse(t); err == nil && u.Hostname() != "" {
			t = u.Hostname()
		}
	}
	// Try bare IP first (handles IPv4 & IPv6 without brackets)
	if ip, err := netip.ParseAddr(strings.Trim(t, "[]")); err == nil {
		ip = ip.Unmap()
		if ip.Is4() {
			return ip.String(), "ipv4", ip
		}
		return ip.String(), "ipv6", ip
	}
	// Try host:port
	if h, _, err := net.SplitHostPort(t); err == nil && h != "" {
		if ip, perr := netip.ParseAddr(strings.Trim(h, "[]")); perr == nil {
			ip = ip.Unmap()
			if ip.Is4() {
				return ip.String(), "ipv4", ip
			}
			return ip.String(), "ipv6", ip
		}
		t = h
	}
	// Strip trailing path if user typed e.g. "claude.ai/chat"
	if slash := strings.IndexByte(t, '/'); slash > 0 && !strings.HasPrefix(t, "/") {
		t = t[:slash]
	}

	low := strings.ToLower(t)
	if !strings.Contains(t, ".") ||
		strings.HasSuffix(low, ".exe") ||
		strings.HasSuffix(low, ".app") ||
		strings.HasSuffix(low, ".bin") ||
		strings.HasSuffix(low, ".sh") ||
		strings.HasSuffix(low, ".bat") ||
		strings.HasSuffix(low, ".cmd") ||
		strings.Contains(t, "\\") ||
		strings.HasPrefix(t, "/") {
		return t, "process", netip.Addr{}
	}

	dom := strings.TrimSuffix(t, ".")
	return dom, "domain", netip.Addr{}
}

func matchIPOrCIDR(addr netip.Addr, raw string) bool {
	s := strings.TrimSpace(raw)
	if pfx, err := netip.ParsePrefix(s); err == nil {
		return pfx.Contains(addr)
	}
	if single, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		return single.Unmap() == addr.Unmap()
	}
	return false
}

func matchProcessName(target, ruleVal string) bool {
	tNorm := strings.ReplaceAll(strings.TrimSpace(target), "\\", "/")
	rNorm := strings.ReplaceAll(strings.TrimSpace(ruleVal), "\\", "/")
	if strings.EqualFold(tNorm, rNorm) {
		return true
	}
	tBase := path.Base(tNorm)
	rBase := path.Base(rNorm)
	return tBase != "" && strings.EqualFold(tBase, rBase)
}

func matchHeuristicTag(tag, lowerTarget, targetKind string, addr netip.Addr) bool {
	for _, h := range builtinRuleSetHeuristics {
		tagMatch := false
		for _, ht := range h.tags {
			if ht == tag {
				tagMatch = true
				break
			}
		}
		if !tagMatch {
			continue
		}
		if targetKind == "domain" {
			for _, d := range h.domains {
				if lowerTarget == d || strings.HasSuffix(lowerTarget, "."+d) {
					return true
				}
			}
		}
		if addr.IsValid() {
			for _, c := range h.cidrs {
				if matchIPOrCIDR(addr, c) {
					return true
				}
			}
		}
	}
	return false
}

func candidateNodesForRouteSlot(allNodes []ProxyNode, slot string) []ProxyNode {
	if slot == "direct" || slot == "block" {
		return nil
	}
	var strict, quality, proxy, download, active []ProxyNode
	for _, n := range allNodes {
		if n.Status == "dead" || n.Status == "disabled" || n.Tier == "disabled" {
			continue
		}
		active = append(active, n)
		switch strings.ToLower(strings.TrimSpace(n.Tier)) {
		case "strict":
			strict = append(strict, n)
		case "quality":
			quality = append(quality, n)
		case "proxy":
			proxy = append(proxy, n)
		case "download":
			download = append(download, n)
		}
	}
	switch slot {
	case "strict":
		return strict
	case "quality":
		if len(quality) > 0 {
			return quality
		}
		if len(proxy) > 0 {
			return proxy
		}
		return active
	case "download":
		if len(download) > 0 {
			return download
		}
		if len(proxy) > 0 {
			return proxy
		}
		return active
	case "proxy":
		if len(proxy) > 0 {
			return proxy
		}
		return active
	default:
		return active
	}
}

func routeDNSNoteForSlot(slot string, split bool) string {
	switch slot {
	case "block":
		return "dns_block (NXDOMAIN / RCODE_REFUSED)"
	case "direct":
		return "dns_direct (223.5.5.5)"
	}
	if !split {
		return "dns_proxy (shared)"
	}
	switch slot {
	case "strict":
		return "dns_strict (1.1.1.1 via Strict)"
	case "quality":
		return "dns_quality (1.1.1.1 via Quality)"
	case "download":
		return "dns_download (1.1.1.1 via Download)"
	default:
		return "dns_proxy (1.1.1.1 via Proxy)"
	}
}
