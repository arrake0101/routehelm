package probe

import (
	"net"
	"strings"
	"time"

	"routehelm/internal/store"
)

// ExtractHostFactsAutoTags derives the canonical `net_env` auto-tag from collected HostFacts.
// It is shared identically by HostService one-click inspections, TestStep, and workflow runs.
func ExtractHostFactsAutoTags(facts HostFacts, source string) (map[string]store.AutoTagEntry, []string) {
	if strings.TrimSpace(source) == "" {
		source = "official.host.facts"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	patch := make(map[string]store.AutoTagEntry)

	// 1. Abnormal DNS takes highest priority so operators see broken resolvers immediately;
	// once fixed on re-probe, the next condition cleanly replaces `dns_warning`.
	hasBadDNS := strings.TrimSpace(facts.DNSWarning) != ""
	if !hasBadDNS {
		for _, srv := range facts.DNSServers {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(srv)), "fd91:") {
				hasBadDNS = true
				break
			}
		}
	}
	if hasBadDNS {
		patch[store.AutoTagDimNetEnv] = store.AutoTagEntry{
			Value:     "dns_warning",
			LabelZh:   "DNS异常",
			LabelEn:   "DNS Issue",
			Tone:      "danger",
			Source:    source,
			UpdatedAt: now,
		}
		return patch, nil
	}

	// 2. NAT egress / NAT port-range hosts
	if facts.IsNatEgress || strings.EqualFold(strings.TrimSpace(facts.NetworkMode), "nat") || strings.TrimSpace(facts.PortRange) != "" {
		patch[store.AutoTagDimNetEnv] = store.AutoTagEntry{
			Value:     "nat",
			LabelZh:   "NAT",
			LabelEn:   "NAT",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}
		return patch, nil
	}

	// 3. Container virtualization
	switch strings.ToLower(strings.TrimSpace(facts.Virt)) {
	case "docker", "podman", "lxc", "lxd", "openvz", "container", "systemd-nspawn":
		patch[store.AutoTagDimNetEnv] = store.AutoTagEntry{
			Value:     "container",
			LabelZh:   "容器",
			LabelEn:   "Container",
			Tone:      "neutral",
			Source:    source,
			UpdatedAt: now,
		}
		return patch, nil
	}

	// 4. Dual-stack vs IPv4-only public egress
	hasV4 := strings.TrimSpace(facts.PublicIPv4) != ""
	hasV6 := strings.TrimSpace(facts.PublicIPv6) != ""
	if !hasV4 && !hasV6 && strings.TrimSpace(facts.PublicIP) != "" {
		if ip := net.ParseIP(strings.TrimSpace(facts.PublicIP)); ip != nil {
			if ip.To4() != nil {
				hasV4 = true
			} else {
				hasV6 = true
			}
		}
	}
	if hasV4 && hasV6 {
		patch[store.AutoTagDimNetEnv] = store.AutoTagEntry{
			Value:     "dual_stack",
			LabelZh:   "公网双栈",
			LabelEn:   "Dual-Stack",
			Tone:      "primary",
			Source:    source,
			UpdatedAt: now,
		}
		return patch, nil
	}
	if hasV4 {
		patch[store.AutoTagDimNetEnv] = store.AutoTagEntry{
			Value:     "ipv4_only",
			LabelZh:   "仅IPv4",
			LabelEn:   "IPv4 Only",
			Tone:      "neutral",
			Source:    source,
			UpdatedAt: now,
		}
		return patch, nil
	}

	return patch, []string{store.AutoTagDimNetEnv}
}

// ExtractIPQualityAutoTags derives canonical `ip_type`, `ip_risk`, and `unlock` auto-tags
// from a privacy-mode IPQualityReport.
func ExtractIPQualityAutoTags(rep IPQualityReport, source string) (map[string]store.AutoTagEntry, []string) {
	if strings.TrimSpace(source) == "" {
		source = "official.ip.quality"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	patch := make(map[string]store.AutoTagEntry)
	var remove []string

	// Dimension 2: ip_type (家宽 / 原生IP / 广播IP)
	usageLow := strings.ToLower(strings.TrimSpace(rep.UsageType))
	ipTypeLow := strings.ToLower(strings.TrimSpace(rep.IPType))
	nativeLabelLow := strings.ToLower(strings.TrimSpace(rep.NativeLabel))

	switch {
	case usageLow == "residential" || strings.Contains(usageLow, "isp"):
		patch[store.AutoTagDimIPType] = store.AutoTagEntry{
			Value:     "residential",
			LabelZh:   "家宽",
			LabelEn:   "Residential",
			Tone:      "success",
			Source:    source,
			UpdatedAt: now,
		}
	case (rep.IsNative != nil && *rep.IsNative) || ipTypeLow == "native" || nativeLabelLow == "native":
		patch[store.AutoTagDimIPType] = store.AutoTagEntry{
			Value:     "native",
			LabelZh:   "原生IP",
			LabelEn:   "Native IP",
			Tone:      "success",
			Source:    source,
			UpdatedAt: now,
		}
	case (rep.IsNative != nil && !*rep.IsNative) || ipTypeLow == "broadcast" || nativeLabelLow == "broadcast":
		patch[store.AutoTagDimIPType] = store.AutoTagEntry{
			Value:     "broadcast",
			LabelZh:   "广播IP",
			LabelEn:   "Broadcast IP",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}
	case strings.TrimSpace(rep.Error) == "":
		remove = append(remove, store.AutoTagDimIPType)
	}

	// Dimension 3: ip_risk (低风控 / 中风控 / 高风控)
	highestRisk := ""
	hasValidRisk := false
	for _, src := range rep.RiskSources {
		if src.Degraded {
			continue
		}
		lvl := strings.ToLower(strings.TrimSpace(src.RiskLevel))
		if lvl == "" || lvl == "unknown" {
			if src.Score >= 70 {
				lvl = "high"
			} else if src.Score >= 30 {
				lvl = "medium"
			} else if src.Score >= 0 {
				lvl = "low"
			}
		}
		switch lvl {
		case "high":
			highestRisk = "high"
			hasValidRisk = true
		case "medium":
			if highestRisk != "high" {
				highestRisk = "medium"
			}
			hasValidRisk = true
		case "low":
			if highestRisk == "" {
				highestRisk = "low"
			}
			hasValidRisk = true
		}
	}
	listed := rep.Blacklist.Listed
	if rep.BlacklistCount > listed {
		listed = rep.BlacklistCount
	}
	if listed >= 3 {
		highestRisk = "high"
		hasValidRisk = true
	} else if listed > 0 {
		if highestRisk != "high" {
			highestRisk = "medium"
		}
		hasValidRisk = true
	} else if !hasValidRisk && (rep.BlacklistChecked > 0 || rep.Blacklist.Total > 0) && rep.BlacklistClean {
		highestRisk = "low"
		hasValidRisk = true
	}
	if hasValidRisk {
		patch[store.AutoTagDimIPRisk] = buildIPRiskAutoTag(highestRisk, source, now)
	}

	// Dimension 4: unlock (全解锁 / AI解锁 / 流媒体受限)
	if entry, ok := extractUnlockAutoTag(rep.Unlock, source, now); ok {
		patch[store.AutoTagDimUnlock] = entry
	} else if strings.TrimSpace(rep.Error) == "" && len(rep.Unlock) > 0 {
		remove = append(remove, store.AutoTagDimUnlock)
	}

	return patch, remove
}

func buildIPRiskAutoTag(level, source, now string) store.AutoTagEntry {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "high":
		return store.AutoTagEntry{
			Value:     "high",
			LabelZh:   "高风控",
			LabelEn:   "High Risk",
			Tone:      "danger",
			Source:    source,
			UpdatedAt: now,
		}
	case "medium":
		return store.AutoTagEntry{
			Value:     "medium",
			LabelZh:   "中风控",
			LabelEn:   "Medium Risk",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}
	default:
		return store.AutoTagEntry{
			Value:     "low",
			LabelZh:   "低风控",
			LabelEn:   "Low Risk",
			Tone:      "success",
			Source:    source,
			UpdatedAt: now,
		}
	}
}

func extractUnlockAutoTag(unlocks []UnlockStatus, source, now string) (store.AutoTagEntry, bool) {
	if len(unlocks) == 0 {
		return store.AutoTagEntry{}, false
	}
	aiUnlocked := 0
	streamUnlocked := 0
	streamBlocked := 0
	totalUnlocked := 0
	totalBlocked := 0

	for _, u := range unlocks {
		svc := strings.ToLower(strings.TrimSpace(u.Service))
		st := strings.ToLower(strings.TrimSpace(u.Status))
		isUnlocked := st == "unlocked" || st == "yes" || st == "full" || strings.HasPrefix(st, "unlock")
		isBlocked := st == "blocked" || st == "no" || st == "failed" || strings.HasPrefix(st, "block")

		isAI := strings.Contains(svc, "openai") || strings.Contains(svc, "chatgpt") ||
			strings.Contains(svc, "claude") || strings.Contains(svc, "gemini") || strings.Contains(svc, "copilot")
		isStream := strings.Contains(svc, "netflix") || strings.Contains(svc, "disney") ||
			strings.Contains(svc, "youtube") || strings.Contains(svc, "tiktok") ||
			strings.Contains(svc, "spotify") || strings.Contains(svc, "hbo") ||
			strings.Contains(svc, "prime") || strings.Contains(svc, "bbc") || strings.Contains(svc, "dazn")

		if isUnlocked {
			totalUnlocked++
			if isAI {
				aiUnlocked++
			}
			if isStream {
				streamUnlocked++
			}
		} else if isBlocked {
			totalBlocked++
			if isStream {
				streamBlocked++
			}
		}
	}

	if totalUnlocked == 0 && totalBlocked == 0 {
		return store.AutoTagEntry{}, false
	}
	if (streamUnlocked > 0 && aiUnlocked > 0 && streamBlocked == 0) || (totalUnlocked >= 3 && totalBlocked == 0) {
		return store.AutoTagEntry{
			Value:     "full",
			LabelZh:   "全解锁",
			LabelEn:   "Full Unlock",
			Tone:      "primary",
			Source:    source,
			UpdatedAt: now,
		}, true
	}
	if aiUnlocked > 0 {
		return store.AutoTagEntry{
			Value:     "ai_only",
			LabelZh:   "AI解锁",
			LabelEn:   "AI Unlock",
			Tone:      "primary",
			Source:    source,
			UpdatedAt: now,
		}, true
	}
	if streamBlocked > 0 || totalBlocked > 0 {
		return store.AutoTagEntry{
			Value:     "restricted",
			LabelZh:   "流媒体受限",
			LabelEn:   "Restricted",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}, true
	}
	return store.AutoTagEntry{}, false
}

// ExtractSpeedtestAutoTags derives canonical `speed` auto-tag (`高速` / `可用` / `偏慢`)
// from a local physical-NIC isolated SpeedtestV1Report.
func ExtractSpeedtestAutoTags(rep SpeedtestV1Report, source string) (map[string]store.AutoTagEntry, []string) {
	if strings.TrimSpace(source) == "" {
		source = "official.speedtest.nic"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	patch := make(map[string]store.AutoTagEntry)

	results := rep.Results
	if len(results) == 0 {
		results = rep.Protocols
	}
	if len(results) == 0 {
		return patch, nil
	}

	anyReachable := false
	bestMbps := 0.0
	bestTTFB := -1
	for _, r := range results {
		if !r.Reachable {
			continue
		}
		anyReachable = true
		for _, m := range []float64{r.ConcurrentMbps, r.MultiMbps, r.SingleStreamMbps, r.SingleMbps} {
			if m > bestMbps {
				bestMbps = m
			}
		}
		if r.TTFBMs > 0 && (bestTTFB < 0 || r.TTFBMs < bestTTFB) {
			bestTTFB = r.TTFBMs
		}
	}

	if !anyReachable {
		patch[store.AutoTagDimSpeed] = store.AutoTagEntry{
			Value:     "slow",
			LabelZh:   "偏慢",
			LabelEn:   "Slow",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}
		return patch, nil
	}

	switch {
	case bestMbps >= 100 || (bestMbps == 0 && bestTTFB > 0 && bestTTFB <= 120):
		patch[store.AutoTagDimSpeed] = store.AutoTagEntry{
			Value:     "fast",
			LabelZh:   "高速",
			LabelEn:   "Fast",
			Tone:      "success",
			Source:    source,
			UpdatedAt: now,
		}
	case bestMbps >= 20 || (bestMbps == 0 && bestTTFB > 0 && bestTTFB <= 350):
		patch[store.AutoTagDimSpeed] = store.AutoTagEntry{
			Value:     "usable",
			LabelZh:   "可用",
			LabelEn:   "Usable",
			Tone:      "primary",
			Source:    source,
			UpdatedAt: now,
		}
	default:
		patch[store.AutoTagDimSpeed] = store.AutoTagEntry{
			Value:     "slow",
			LabelZh:   "偏慢",
			LabelEn:   "Slow",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}
	}
	return patch, nil
}

// BuildProbeAutoTag constructs the canonical `probe` dimension auto-tag:
//   - "online"                -> 探针在线 / Probe Online
//   - "pending_report"        -> 探针待上报 / Probe Pending
//   - "offline"               -> 探针离线 / Probe Offline
//   - "needs_probe" / skipped -> 待装探针 / Needs Probe
func BuildProbeAutoTag(state, source string) store.AutoTagEntry {
	if strings.TrimSpace(source) == "" {
		source = "official.probe.cfsm"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "online":
		return store.AutoTagEntry{
			Value:     "online",
			LabelZh:   "探针在线",
			LabelEn:   "Probe Online",
			Tone:      "success",
			Source:    source,
			UpdatedAt: now,
		}
	case "pending_report":
		return store.AutoTagEntry{
			Value:     "pending_report",
			LabelZh:   "探针待上报",
			LabelEn:   "Probe Pending",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}
	case "offline":
		return store.AutoTagEntry{
			Value:     "offline",
			LabelZh:   "探针离线",
			LabelEn:   "Probe Offline",
			Tone:      "danger",
			Source:    source,
			UpdatedAt: now,
		}
	default:
		return store.AutoTagEntry{
			Value:     "needs_probe",
			LabelZh:   "待装探针",
			LabelEn:   "Needs Probe",
			Tone:      "warn",
			Source:    source,
			UpdatedAt: now,
		}
	}
}

// ExtractProbeSnapshotAutoTags extracts all applicable auto-tag dimensions from a combined HostService ProbeSnapshot
// so single-host one-click inspection produces 100% identical tags to workflow runs and TestStep.
func ExtractProbeSnapshotAutoTags(snap ProbeSnapshot, source string) (map[string]store.AutoTagEntry, []string) {
	if strings.TrimSpace(source) == "" {
		source = "host.probe"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	patch := make(map[string]store.AutoTagEntry)
	removeSet := make(map[string]bool)

	facts := snap.Facts
	if snap.HostFacts != nil {
		facts = *snap.HostFacts
	}
	if facts.OS != "" || facts.PublicIP != "" || facts.PublicIPv4 != "" || facts.PublicIPv6 != "" ||
		facts.DNSWarning != "" || len(facts.DNSServers) > 0 || facts.IsNatEgress ||
		strings.EqualFold(strings.TrimSpace(facts.NetworkMode), "nat") || strings.TrimSpace(facts.PortRange) != "" ||
		facts.Virt != "" {
		fp, fr := ExtractHostFactsAutoTags(facts, source)
		for k, v := range fp {
			patch[k] = v
		}
		for _, d := range fr {
			removeSet[d] = true
		}
	}

	if snap.IPQuality != nil {
		ipPatch, ipRem := ExtractIPQualityAutoTags(*snap.IPQuality, source)
		for k, v := range ipPatch {
			patch[k] = v
			delete(removeSet, k)
		}
		for _, d := range ipRem {
			removeSet[d] = true
		}
	} else {
		// Legacy HostProbe path using FraudReport + Unlock matrix
		lvl := strings.ToLower(strings.TrimSpace(snap.Fraud.RiskLevel))
		if lvl == "low" || lvl == "medium" || lvl == "high" {
			patch[store.AutoTagDimIPRisk] = buildIPRiskAutoTag(lvl, source, now)
		} else if snap.Fraud.Error == "" && snap.Fraud.Score >= 0 && snap.Fraud.Provider != "" {
			if snap.Fraud.Score >= 70 {
				patch[store.AutoTagDimIPRisk] = buildIPRiskAutoTag("high", source, now)
			} else if snap.Fraud.Score >= 30 {
				patch[store.AutoTagDimIPRisk] = buildIPRiskAutoTag("medium", source, now)
			} else {
				patch[store.AutoTagDimIPRisk] = buildIPRiskAutoTag("low", source, now)
			}
		}
		if entry, ok := extractUnlockAutoTag(snap.Unlock, source, now); ok {
			patch[store.AutoTagDimUnlock] = entry
		}
	}

	if snap.Speedtest != nil {
		spPatch, spRem := ExtractSpeedtestAutoTags(*snap.Speedtest, source)
		for k, v := range spPatch {
			patch[k] = v
			delete(removeSet, k)
		}
		for _, d := range spRem {
			removeSet[d] = true
		}
	}

	var remove []string
	for d := range removeSet {
		if _, ok := patch[d]; !ok {
			remove = append(remove, d)
		}
	}
	return patch, remove
}
