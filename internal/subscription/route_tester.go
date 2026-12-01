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
		domains: []string{"claude.ai", "anthropic.com", "claude.com"},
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
		tags:    []string{"geosite-github", "geosite-docker", "geosite-huggingface", "geosite-pypi", "geosite-python", "geosite-npm"},
		domains: []string{"github.com", "githubusercontent.com", "githubassets.com", "docker.io", "docker.com", "ghcr.io", "huggingface.co", "hf.co", "pypi.org", "files.pythonhosted.org", "npmjs.org", "registry.npmjs.org"},
	},
	{
		tags:    []string{"geosite-netflix", "geosite-disney", "geosite-spotify"},
		domains: []string{"netflix.com", "nflxvideo.net", "disneyplus.com", "spotify.com"},
	},
	{
		tags:    []string{"geosite-cn", "geoip-cn"},
		domains: []string{"cn", "baidu.com", "qq.com", "weixin.qq.com", "taobao.com", "tmall.com", "jd.com", "aliyun.com", "aliyuncs.com", "bilibili.com", "zhihu.com", "douyin.com", "163.com", "sina.com.cn"},
		cidrs:   []string{"223.5.5.0/24", "223.6.6.0/24", "114.114.114.0/24", "119.29.29.0/24", "180.76.76.0/24"},
	},
	{
		tags:  []string{"geoip-private", "geosite-private"},
		cidrs: []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10"},
	},
}

// SimulateRoute evaluates a target (domain, IPv4, IPv6, or process name) deterministically
// against a RoutingProfile's L0 -> L1 -> L2 -> FINAL pipeline and reports the matched rule,
// target slot, DNS split note, and active candidate nodes from the local proxy pool.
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
	case "A", "AAAA", "HTTPS":
	default:
		return SimulateRouteResult{}, fmt.Errorf("%w: queryType must be A, AAAA, or HTTPS, got %q", ErrInvalidInput, in.QueryType)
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

	build := func(layer, matchedRule, slot, ruleID, presetID, kindOverride string) SimulateRouteResult {
		kind := targetKind
		if kindOverride != "" {
			kind = kindOverride
		}
		cleanSlot := strings.ToLower(strings.TrimSpace(slot))
		if cleanSlot == "" {
			cleanSlot = "proxy"
		}
		cands := candidateNodesForRouteSlot(allNodes, cleanSlot)
		sampleLimit := 5
		if len(cands) < sampleLimit {
			sampleLimit = len(cands)
		}
		sample := make([]string, 0, sampleLimit)
		for i := 0; i < sampleLimit; i++ {
			sample = append(sample, cands[i].Name)
		}
		return SimulateRouteResult{
			RoutingProfileID:   routing.ID,
			Target:             target,
			TargetKind:         kind,
			QueryType:          queryType,
			MatchedLayer:       layer,
			MatchedRule:        matchedRule,
			MatchedRuleID:      ruleID,
			MatchedPresetID:    presetID,
			TargetSlot:         cleanSlot,
			DNSRouteNote:       routeDNSNoteForSlot(cleanSlot, routing.L0Baseline.DNSSplitBySlot),
			CandidateNodeCount: len(cands),
			CandidateSample:    sample,
		}
	}

	// 1. L0 Baseline guards (blockAAAA / blockHttpsSvcb)
	if routing.L0Baseline.BlockAAAA && (queryType == "AAAA" || targetKind == "ipv6") {
		return build("L0", "l0.blockAAAA", "block", "", "", "")
	}
	if routing.L0Baseline.BlockHttpsSvcb && queryType == "HTTPS" {
		return build("L0", "l0.blockHttpsSvcb", "block", "", "", "")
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
					return build("L1", fmt.Sprintf("domain:%s", val), rule.Slot, rule.ID, "", "")
				}
			case "domain_suffix":
				cleanSfx := strings.TrimPrefix(valLow, ".")
				if targetKind == "domain" && (lower == cleanSfx || strings.HasSuffix(lower, "."+cleanSfx)) {
					return build("L1", fmt.Sprintf("domain_suffix:%s", val), rule.Slot, rule.ID, "", "")
				}
			case "domain_keyword":
				if targetKind == "domain" && strings.Contains(lower, valLow) {
					return build("L1", fmt.Sprintf("domain_keyword:%s", val), rule.Slot, rule.ID, "", "")
				}
			case "ip_cidr":
				if parsedAddr.IsValid() && matchIPOrCIDR(parsedAddr, val) {
					return build("L1", fmt.Sprintf("ip_cidr:%s", val), rule.Slot, rule.ID, "", "")
				}
			case "process_name":
				if targetKind != "ipv4" && targetKind != "ipv6" && matchProcessName(target, val) {
					return build("L1", fmt.Sprintf("process_name:%s", val), rule.Slot, rule.ID, "", "process")
				}
			case "geosite":
				tag := valLow
				if !strings.HasPrefix(tag, "geosite-") {
					tag = "geosite-" + tag
				}
				if matchHeuristicTag(tag, lower, targetKind, parsedAddr) {
					return build("L1", fmt.Sprintf("geosite:%s", val), rule.Slot, rule.ID, "", "")
				}
			case "geoip":
				tag := valLow
				if !strings.HasPrefix(tag, "geoip-") {
					tag = "geoip-" + tag
				}
				if matchHeuristicTag(tag, lower, targetKind, parsedAddr) {
					return build("L1", fmt.Sprintf("geoip:%s", val), rule.Slot, rule.ID, "", "")
				}
			}
		}
	}

	// 3. L2 RuleSet Presets (evaluated top-to-bottom)
	for _, rs := range routing.L2RuleSets {
		if !rs.Enabled || len(rs.RuleSetTags) == 0 {
			continue
		}
		for _, rawTag := range rs.RuleSetTags {
			tag := strings.ToLower(strings.TrimSpace(rawTag))
			if tag == "" {
				continue
			}
			if matchHeuristicTag(tag, lower, targetKind, parsedAddr) {
				return build("L2", fmt.Sprintf("rule_set:%s", rawTag), rs.Slot, "", rs.ID, "")
			}
		}
	}

	// 4. Built-in private/loopback IP fallback to direct (mirrors sing-box ip_is_private & Mihomo LAN direct)
	if parsedAddr.IsValid() && (parsedAddr.IsPrivate() || parsedAddr.IsLoopback() || parsedAddr.IsLinkLocalUnicast()) {
		return build("L0", "l0.private_ip_direct", "direct", "", "", "")
	}

	// 5. FINAL catch-all slot
	finalSlot := strings.ToLower(strings.TrimSpace(routing.FinalSlot))
	if finalSlot == "" {
		finalSlot = "proxy"
	}
	return build("FINAL", fmt.Sprintf("final:%s", finalSlot), finalSlot, "", "", "")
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
