package subscription

import (
	"fmt"
	"strings"
)

// checkExitRelayGuard enforces that active plaintext residential proxy nodes (http / socks)
// NEVER dial directly without an encrypted detour relay, and that "__relay_group__" has >= 1
// active encrypted direct-dialing candidate node when referenced.
func checkExitRelayGuard(selected []ProxyNode, relayTags []string) (bool, string) {
	usesRelayGroup := false
	for _, n := range selected {
		if n.Status == "disabled" || n.Status == "dead" || n.Tier == "disabled" {
			continue
		}
		det := NormalizeDetourNodeID(n.DetourNodeID)
		if det == DetourRelayGroupSentinel {
			usesRelayGroup = true
		}
		if IsPlaintextResidentialProtocol(n.Protocol) && det == "" {
			return false, fmt.Sprintf(
				"exit_relay_guard blocked: active %s residential node %q has empty detourNodeId (plaintext credential leak refused)",
				n.Protocol, n.Name,
			)
		}
	}
	if usesRelayGroup && len(relayTags) == 0 {
		return false, fmt.Sprintf(
			"exit_relay_guard blocked: one or more nodes depend on %q (%s), but 0 active encrypted direct-dialing relay nodes are available",
			RelaySelectorTag, DetourRelayGroupSentinel,
		)
	}
	return true, "Exit relay guard passed: residential nodes protected by encrypted relay"
}

// compiledGroupOutboundTag maps a PolicyGroupSpec to its deterministic outbound selector tag
// while preserving canonical "Strict" / "Quality" / "Proxy" / "Download" tags for the 4 core roles
// so existing callers, rules, and Sidecar/Mihomo invariants remain 100% compatible.
func compiledGroupOutboundTag(g PolicyGroupSpec) string {
	role := strings.ToLower(strings.TrimSpace(g.Role))
	id := strings.TrimSpace(g.ID)
	switch role {
	case "relay":
		return RelaySelectorTag
	case "strict":
		if id == "" || strings.EqualFold(id, "strict") {
			return "Strict"
		}
	case "quality":
		if id == "" || strings.EqualFold(id, "quality") {
			return "Quality"
		}
	case "proxy":
		if id == "" || strings.EqualFold(id, "proxy") {
			return "Proxy"
		}
	case "download":
		if id == "" || strings.EqualFold(id, "download") {
			return "Download"
		}
	}
	return firstNonEmpty(strings.TrimSpace(g.Name), id)
}

func collectCustomGroupReservedTags(groups []PolicyGroupSpec) []string {
	out := []string{RelaySelectorTag, GlobalSelectorTag, "Relay", "Global"}
	for _, g := range groups {
		if t := compiledGroupOutboundTag(g); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func resolveDetourTagForNode(n ProxyNode, selfTag string, tagByID map[string]string, hasRelayGroup bool) string {
	det := NormalizeDetourNodeID(n.DetourNodeID)
	if det == "" {
		return ""
	}
	if det == DetourRelayGroupSentinel {
		if hasRelayGroup {
			return RelaySelectorTag
		}
		return ""
	}
	if dt, ok := tagByID[det]; ok && dt != selfTag {
		return dt
	}
	return ""
}

func buildRelayGroupTags(selected []ProxyNode, tagByID map[string]string, defaultRelayNodeID string) []string {
	cands := selectRelayCandidateNodes(selected)
	if len(cands) == 0 {
		return nil
	}
	tags := make([]string, 0, len(cands))
	defTag := ""
	if defaultRelayNodeID != "" {
		defTag = tagByID[strings.TrimSpace(defaultRelayNodeID)]
	}
	if defTag != "" {
		for _, c := range cands {
			if tagByID[c.ID] == defTag {
				tags = append(tags, defTag)
				break
			}
		}
	}
	for _, c := range cands {
		t := tagByID[c.ID]
		if t != "" && t != defTag {
			tags = append(tags, t)
		}
	}
	return tags
}

func defaultRelayNodeIDFromGroups(groups []PolicyGroupSpec) string {
	for _, g := range groups {
		if strings.EqualFold(g.Role, "relay") && strings.TrimSpace(g.DefaultNodeID) != "" {
			return strings.TrimSpace(g.DefaultNodeID)
		}
	}
	return ""
}

func anyNodeUsesRelaySentinel(nodes []ProxyNode) bool {
	for _, n := range nodes {
		if NormalizeDetourNodeID(n.DetourNodeID) == DetourRelayGroupSentinel {
			return true
		}
	}
	return false
}

func inlineTagForScenario(scID string) string {
	id := strings.ToLower(strings.TrimSpace(scID))
	switch id {
	case "sc_remote_desktop":
		return "scene-remote-desktop"
	case "sc_wechat_meeting":
		return "scene-wechat-meeting"
	case "sc_cn_mirrors":
		return "scene-cn-mirrors"
	case "sc_claude":
		return "scene-claude"
	case "sc_ai_split":
		return "scene-ai"
	case "sc_dev_dl":
		return "scene-download"
	case "sc_cn_base":
		return "scene-cn-base"
	default:
		clean := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, id)
		clean = strings.Trim(clean, "-")
		if clean == "" {
			return "scene-custom"
		}
		if !strings.HasPrefix(clean, "scene-") {
			return "scene-" + clean
		}
		return clean
	}
}

func cdnSRSURLForTag(tag string) string {
	switch tag {
	case "geosite-npm":
		return "https://testingcf.jsdelivr.net/gh/SagerNet/sing-geosite@rule-set/geosite-npmjs.srs"
	case "geoip-telegram":
		return "https://testingcf.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/geoip/telegram.srs"
	}
	if strings.HasPrefix(tag, "geoip-") {
		return "https://testingcf.jsdelivr.net/gh/SagerNet/sing-geoip@rule-set/" + tag + ".srs"
	}
	return "https://testingcf.jsdelivr.net/gh/SagerNet/sing-geosite@rule-set/" + tag + ".srs"
}

func collectSniffExcludeDomains(routing RoutingProfile) []string {
	seen := make(map[string]bool)
	var out []string
	for _, sc := range routing.ScenarioPresets {
		if !sc.Enabled {
			continue
		}
		for _, d := range sc.SniffExcludeDomains {
			clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), ".")
			if clean != "" && !seen[clean] {
				seen[clean] = true
				out = append(out, clean)
			}
		}
	}
	return out
}

func slotUsesHTTPProxy(slot string, groups []PolicyGroupSpec, selected []ProxyNode) bool {
	s := strings.ToLower(strings.TrimSpace(slot))
	if s == "direct" || s == "block" {
		return false
	}
	var cands []ProxyNode
	matchedGroup := false
	for _, g := range groups {
		if strings.EqualFold(g.ID, slot) || strings.EqualFold(g.Name, slot) || strings.EqualFold(g.Role, slot) {
			cands = candidateNodesForPolicyGroup(selected, g)
			matchedGroup = true
			if g.DefaultNodeID != "" {
				for _, cn := range cands {
					if cn.ID == g.DefaultNodeID {
						return strings.EqualFold(cn.Protocol, "http")
					}
				}
			}
			break
		}
	}
	if !matchedGroup {
		cands = candidateNodesForRouteSlot(selected, s)
	}
	if len(cands) == 0 {
		return false
	}
	return strings.EqualFold(cands[0].Protocol, "http")
}
