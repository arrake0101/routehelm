package subscription

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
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

// regionAutoGroupSpec describes a per-region urltest auto-selection group emitted when RegionAutoGroups is enabled.
type regionAutoGroupSpec struct {
	Region     string
	Tag        string
	MemberTags []string
}

var canonicalRegionOrder = []struct {
	code  string
	label string
}{
	{"JP", "🇯🇵 日本自动"},
	{"SG", "🇸🇬 新加坡自动"},
	{"HK", "🇭🇰 香港自动"},
	{"US", "🇺🇸 美国自动"},
	{"TW", "🇹🇼 台湾自动"},
	{"KR", "🇰🇷 韩国自动"},
	{"GB", "🇬🇧 英国自动"},
	{"DE", "🇩🇪 德国自动"},
	{"FR", "🇫🇷 法国自动"},
	{"NL", "🇳🇱 荷兰自动"},
	{"CA", "🇨🇦 加拿大自动"},
	{"AU", "🇦🇺 澳大利亚自动"},
}

func regionAutoGroupTag(regionCode string) string {
	code := strings.ToUpper(strings.TrimSpace(regionCode))
	if code == "" {
		return ""
	}
	for _, r := range canonicalRegionOrder {
		if r.code == code {
			return r.label
		}
	}
	return fmt.Sprintf("🌐 %s 自动", code)
}

func effectiveNodeRegion(n ProxyNode) string {
	r := strings.ToUpper(strings.TrimSpace(n.Region))
	if r == "" {
		r = strings.ToUpper(strings.TrimSpace(inferRegion(n.Name)))
	}
	return r
}

func collectReservedRegionTags(selected []ProxyNode, enabled bool) []string {
	if !enabled {
		return nil
	}
	counts := make(map[string]int)
	for _, n := range selected {
		if n.Status == "dead" || n.Status == "disabled" || n.Tier == "disabled" {
			continue
		}
		if r := effectiveNodeRegion(n); r != "" {
			counts[r]++
		}
	}
	var out []string
	for r, cnt := range counts {
		if cnt >= 2 {
			if tag := regionAutoGroupTag(r); tag != "" {
				out = append(out, tag)
			}
		}
	}
	return out
}

// buildRegionAutoGroupSpecs returns deterministic per-region urltest specs for every region
// having >= 2 active assembled nodes.
func buildRegionAutoGroupSpecs(selected []ProxyNode, tagByID map[string]string) []regionAutoGroupSpec {
	byRegion := make(map[string][]string)
	for _, n := range selected {
		if n.Status == "dead" || n.Status == "disabled" || n.Tier == "disabled" {
			continue
		}
		r := effectiveNodeRegion(n)
		if r == "" {
			continue
		}
		if tag := tagByID[n.ID]; tag != "" {
			byRegion[r] = append(byRegion[r], tag)
		}
	}

	seen := make(map[string]bool)
	var specs []regionAutoGroupSpec
	for _, canon := range canonicalRegionOrder {
		members := byRegion[canon.code]
		if len(members) >= 2 {
			specs = append(specs, regionAutoGroupSpec{
				Region:     canon.code,
				Tag:        canon.label,
				MemberTags: members,
			})
			seen[canon.code] = true
		}
	}
	var extras []string
	for r, members := range byRegion {
		if !seen[r] && len(members) >= 2 {
			extras = append(extras, r)
		}
	}
	sort.Strings(extras)
	for _, r := range extras {
		specs = append(specs, regionAutoGroupSpec{
			Region:     r,
			Tag:        regionAutoGroupTag(r),
			MemberTags: byRegion[r],
		})
	}
	return specs
}

func includedExternalSources(selected []ProxyNode, sources []SubscriptionSource) []SubscriptionSource {
	if len(selected) == 0 || len(sources) == 0 {
		return nil
	}
	subIDs := make(map[string]bool)
	for _, n := range selected {
		if strings.EqualFold(strings.TrimSpace(n.SourceType), "subscription") && strings.TrimSpace(n.SubscriptionID) != "" {
			subIDs[strings.TrimSpace(n.SubscriptionID)] = true
		}
	}
	if len(subIDs) == 0 {
		return nil
	}
	out := make([]SubscriptionSource, 0, len(subIDs))
	for _, src := range sources {
		if subIDs[strings.TrimSpace(src.ID)] {
			out = append(out, src)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func parseSourceExpireTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func formatSubscriptionUserInfoHeader(upload, download, total int64, expireAt string) string {
	if upload < 0 {
		upload = 0
	}
	if download < 0 {
		download = 0
	}
	if total < 0 {
		total = 0
	}
	if upload == 0 && download == 0 && total == 0 && strings.TrimSpace(expireAt) == "" {
		return ""
	}
	parts := []string{
		fmt.Sprintf("upload=%d", upload),
		fmt.Sprintf("download=%d", download),
		fmt.Sprintf("total=%d", total),
	}
	if t, ok := parseSourceExpireTime(expireAt); ok && t.Unix() > 0 {
		parts = append(parts, fmt.Sprintf("expire=%d", t.Unix()))
	}
	return strings.Join(parts, "; ")
}

// ComputeSubscriptionUserInfoHeader computes the HTTP Subscription-Userinfo header value
// STRICTLY when the assembled node list includes >= 1 external subscription node AND mode != "off".
// Pure self-hosted / manual profiles ALWAYS return "".
func ComputeSubscriptionUserInfoHeader(mode string, selected []ProxyNode, sources []SubscriptionSource) string {
	cleanMode := strings.TrimSpace(mode)
	if strings.EqualFold(cleanMode, "off") {
		return ""
	}
	inc := includedExternalSources(selected, sources)
	if len(inc) == 0 {
		return ""
	}
	withMeta := make([]SubscriptionSource, 0, len(inc))
	for _, src := range inc {
		if src.TotalBytes > 0 || src.UploadBytes > 0 || src.DownloadBytes > 0 || strings.TrimSpace(src.ExpireAt) != "" {
			withMeta = append(withMeta, src)
		}
	}
	if len(withMeta) == 0 {
		return ""
	}

	lowMode := strings.ToLower(cleanMode)
	if lowMode != "" && lowMode != "auto" && lowMode != "tightest" {
		for _, src := range withMeta {
			if src.ID == cleanMode {
				return formatSubscriptionUserInfoHeader(src.UploadBytes, src.DownloadBytes, src.TotalBytes, src.ExpireAt)
			}
		}
		// Specified sourceId wasn't in assembled nodes -> do NOT leak unrelated source quota.
		return ""
	}

	if lowMode == "tightest" {
		bestIdx := 0
		bestRatio := math.MaxFloat64
		bestRem := int64(math.MaxInt64)
		var bestExp time.Time
		hasBestExp := false
		for i, src := range withMeta {
			used := src.UploadBytes + src.DownloadBytes
			rem := src.TotalBytes - used
			if rem < 0 {
				rem = 0
			}
			ratio := math.MaxFloat64
			if src.TotalBytes > 0 {
				ratio = float64(rem) / float64(src.TotalBytes)
			}
			exp, hasExp := parseSourceExpireTime(src.ExpireAt)
			better := false
			if i == 0 {
				better = true
			} else if ratio < bestRatio-1e-9 {
				better = true
			} else if math.Abs(ratio-bestRatio) <= 1e-9 && rem < bestRem {
				better = true
			} else if math.Abs(ratio-bestRatio) <= 1e-9 && rem == bestRem && hasExp && (!hasBestExp || exp.Before(bestExp)) {
				better = true
			}
			if better {
				bestIdx = i
				bestRatio = ratio
				bestRem = rem
				bestExp = exp
				hasBestExp = hasExp
			}
		}
		pick := withMeta[bestIdx]
		return formatSubscriptionUserInfoHeader(pick.UploadBytes, pick.DownloadBytes, pick.TotalBytes, pick.ExpireAt)
	}

	// Default ("auto" or ""): single source directly, or sum across included sources + earliest expiry
	if len(withMeta) == 1 {
		s := withMeta[0]
		return formatSubscriptionUserInfoHeader(s.UploadBytes, s.DownloadBytes, s.TotalBytes, s.ExpireAt)
	}
	var sumUp, sumDown, sumTotal int64
	var earliestExp time.Time
	hasEarliest := false
	for _, s := range withMeta {
		sumUp += s.UploadBytes
		sumDown += s.DownloadBytes
		sumTotal += s.TotalBytes
		if exp, ok := parseSourceExpireTime(s.ExpireAt); ok {
			if !hasEarliest || exp.Before(earliestExp) {
				earliestExp = exp
				hasEarliest = true
			}
		}
	}
	expStr := ""
	if hasEarliest {
		expStr = earliestExp.Format(time.RFC3339)
	}
	return formatSubscriptionUserInfoHeader(sumUp, sumDown, sumTotal, expStr)
}

func formatBytesShortQuota(b int64) string {
	if b <= 0 {
		return "0 GB"
	}
	const (
		gib = 1024 * 1024 * 1024
		tib = 1024 * gib
		mib = 1024 * 1024
	)
	switch {
	case b >= tib:
		return fmt.Sprintf("%.2f TB", float64(b)/float64(tib))
	case b >= gib:
		v := float64(b) / float64(gib)
		if v >= 100 {
			return fmt.Sprintf("%.0f GB", v)
		}
		return fmt.Sprintf("%.1f GB", v)
	default:
		return fmt.Sprintf("%.0f MB", float64(b)/float64(mib))
	}
}

// BuildRemoteQuotaStatusLabels returns read-only status line labels ONLY for included external
// subscription sources (NEVER self-hosted VPS or manual nodes).
func BuildRemoteQuotaStatusLabels(selected []ProxyNode, sources []SubscriptionSource) []string {
	inc := includedExternalSources(selected, sources)
	if len(inc) == 0 {
		return nil
	}
	labels := make([]string, 0, len(inc))
	for _, src := range inc {
		var parts []string
		if src.TotalBytes > 0 {
			used := src.UploadBytes + src.DownloadBytes
			rem := src.TotalBytes - used
			if rem < 0 {
				rem = 0
			}
			parts = append(parts, fmt.Sprintf("剩 %s/%s", formatBytesShortQuota(rem), formatBytesShortQuota(src.TotalBytes)))
		}
		if exp, ok := parseSourceExpireTime(src.ExpireAt); ok {
			parts = append(parts, "到期 "+exp.Format("2006-01-02"))
		}
		if len(parts) == 0 {
			continue
		}
		name := strings.TrimSpace(src.Name)
		if name == "" {
			name = src.ID
		}
		labels = append(labels, fmt.Sprintf("📊 %s · %s", name, strings.Join(parts, " · ")))
	}
	return labels
}

// isAnyTLSRealityNode returns true when an AnyTLS node requires sing-box's REALITY TLS layer
// (unsupported by Mihomo/Clash Meta and standard Base64 URI clients such as v2rayN/Shadowrocket).
func isAnyTLSRealityNode(n ProxyNode) bool {
	if !strings.EqualFold(strings.TrimSpace(n.Protocol), "anytls") {
		return false
	}
	if strings.TrimSpace(n.ConfigJSON) == "" {
		return false
	}
	var pub map[string]any
	if json.Unmarshal([]byte(n.ConfigJSON), &pub) != nil {
		return false
	}
	return strings.EqualFold(strFromAny(pub["security"]), "reality") || strings.TrimSpace(strFromAny(pub["pbk"])) != ""
}

func nonRealityAnyTLSProtoRank(proto string) int {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "vless":
		return 1
	case "hysteria2":
		return 2
	case "trojan":
		return 3
	case "tuic":
		return 4
	case "anytls":
		return 5
	case "shadowsocks":
		return 6
	case "vmess":
		return 7
	default:
		return 99
	}
}

// adaptNodesForNonRealityAnyTLSClient adapts AnyTLS+Reality nodes for clients that do not support
// AnyTLS over REALITY (Clash/Mihomo and Base64 URI clients). For self-hosted VPS nodes it substitutes
// an active compatible sibling protocol (preferring VLESS/Hysteria2) on the exact same host & server IP
// while preserving the node's tier assignment; standalone AnyTLS+Reality nodes without a sibling are
// skipped with a warning whenever other compatible nodes exist.
func adaptNodesForNonRealityAnyTLSClient(selected, allNodes []ProxyNode, formatLabel string) ([]ProxyNode, map[string]string, []string) {
	hasAnyTLSReality := false
	for _, n := range selected {
		if isAnyTLSRealityNode(n) {
			hasAnyTLSReality = true
			break
		}
	}
	if !hasAnyTLSReality {
		return selected, nil, nil
	}

	findSameHostSibling := func(orig ProxyNode) (ProxyNode, bool) {
		if strings.TrimSpace(orig.HostID) == "" || !strings.EqualFold(strings.TrimSpace(orig.SourceType), "self_hosted") {
			return ProxyNode{}, false
		}
		var best ProxyNode
		found := false
		for _, cand := range allNodes {
			if cand.ID == orig.ID {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(cand.SourceType), "self_hosted") {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(cand.HostID), strings.TrimSpace(orig.HostID)) {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(cand.Server), strings.TrimSpace(orig.Server)) {
				continue
			}
			if cand.Status == "disabled" || cand.Status == "dead" || cand.Tier == "disabled" {
				continue
			}
			if isAnyTLSRealityNode(cand) || IsPlaintextResidentialProtocol(cand.Protocol) {
				continue
			}
			if !found {
				best = cand
				found = true
				continue
			}
			rCand := nonRealityAnyTLSProtoRank(cand.Protocol)
			rBest := nonRealityAnyTLSProtoRank(best.Protocol)
			if rCand < rBest {
				best = cand
				continue
			}
			if rCand == rBest {
				if cand.RTTMs > 0 && (best.RTTMs <= 0 || cand.RTTMs < best.RTTMs) {
					best = cand
					continue
				}
				if cand.RTTMs == best.RTTMs && cand.ID < best.ID {
					best = cand
				}
			}
		}
		return best, found
	}

	adapted := make([]ProxyNode, 0, len(selected))
	idxByID := make(map[string]int, len(selected))
	idRemap := make(map[string]string)
	var warnings []string

	// First pass: index already-selected compatible nodes so substitutions can deduplicate cleanly.
	preSelectedCompat := make(map[string]bool, len(selected))
	for _, n := range selected {
		if !isAnyTLSRealityNode(n) {
			preSelectedCompat[n.ID] = true
		}
	}

	for _, n := range selected {
		if !isAnyTLSRealityNode(n) {
			if idx, exists := idxByID[n.ID]; exists {
				if n.Tier == "strict" && adapted[idx].Tier != "strict" {
					adapted[idx].Tier = "strict"
					adapted[idx].TierLocked = adapted[idx].TierLocked || n.TierLocked
				}
				continue
			}
			idxByID[n.ID] = len(adapted)
			adapted = append(adapted, n)
			continue
		}

		if sib, ok := findSameHostSibling(n); ok {
			idRemap[n.ID] = sib.ID
			if idx, exists := idxByID[sib.ID]; exists {
				if n.Tier == "strict" && adapted[idx].Tier != "strict" {
					adapted[idx].Tier = "strict"
					adapted[idx].TierLocked = adapted[idx].TierLocked || n.TierLocked
				}
				warnings = append(warnings, fmt.Sprintf("%s: skipped AnyTLS+Reality node %q (unsupported by %s; same-host sibling %q already included)", formatLabel, n.Name, formatLabel, sib.Name))
				continue
			}
			sibCopy := sib
			sibCopy.DetourNodeID = NormalizeDetourNodeID(sibCopy.DetourNodeID)
			if n.Tier == "strict" || !preSelectedCompat[sib.ID] {
				sibCopy.Tier = n.Tier
				sibCopy.TierLocked = n.TierLocked
			}
			if sibCopy.DetourNodeID == "" && n.DetourNodeID != "" {
				sibCopy.DetourNodeID = n.DetourNodeID
			}
			idxByID[sibCopy.ID] = len(adapted)
			adapted = append(adapted, sibCopy)
			warnings = append(warnings, fmt.Sprintf("%s: substituted AnyTLS+Reality node %q with same-host %s sibling %q (AnyTLS+Reality is unsupported by %s)", formatLabel, n.Name, strings.ToUpper(sibCopy.Protocol), sibCopy.Name, formatLabel))
			continue
		}

		warnings = append(warnings, fmt.Sprintf("%s: skipped AnyTLS+Reality node %q (unsupported by %s; use sing-box 1.12+ or deploy VLESS/Hysteria2 on this host)", formatLabel, n.Name, formatLabel))
	}

	if len(adapted) == 0 {
		warnings = append(warnings, fmt.Sprintf("%s: all selected nodes use AnyTLS+Reality without a compatible sibling; kept original nodes so multi-format publish can proceed for sing-box", formatLabel))
		return selected, nil, warnings
	}

	if len(idRemap) > 0 {
		for i := range adapted {
			if mapped, ok := idRemap[adapted[i].DetourNodeID]; ok && mapped != "" && mapped != adapted[i].ID {
				adapted[i].DetourNodeID = mapped
			}
		}
	}
	return adapted, idRemap, warnings
}

func applyNodeIDRemapToRouting(routing RoutingProfile, idRemap map[string]string) RoutingProfile {
	if len(idRemap) == 0 || len(routing.PolicyGroups) == 0 {
		return routing
	}
	groupsCopy := make([]PolicyGroupSpec, len(routing.PolicyGroups))
	copy(groupsCopy, routing.PolicyGroups)
	for i := range groupsCopy {
		if mapped, ok := idRemap[strings.TrimSpace(groupsCopy[i].DefaultNodeID)]; ok && mapped != "" {
			groupsCopy[i].DefaultNodeID = mapped
		}
	}
	routing.PolicyGroups = groupsCopy
	return routing
}
