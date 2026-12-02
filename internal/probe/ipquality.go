package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/ssh"
)

// IPRiskSource captures one individual risk-scoring provider from IPQuality (or graceful fallback).
type IPRiskSource struct {
	Provider  string `json:"provider"`
	Score     int    `json:"score"`     // -1 when degraded/unavailable
	RiskLevel string `json:"riskLevel"` // low | medium | high | unknown
	Degraded  bool   `json:"degraded"`
	Error     string `json:"error,omitempty"`
}

// IPBlacklistSummary summarizes RBL / blacklist query checks from IPQuality.
type IPBlacklistSummary struct {
	Total    int  `json:"total"`
	Clean    int  `json:"clean"`
	Listed   int  `json:"listed"`
	Degraded bool `json:"degraded"`
}

// IPQualityReport is the Wave 17 Step ② read-only IP quality, multi-source risk, blacklist & unlock report.
// Single rate-limited risk sources or missing IPv6 stack degrade ONLY that sub-field — NEVER aborting the audit.
type IPQualityReport struct {
	IPv4             string             `json:"ipv4,omitempty"`
	IPv6             string             `json:"ipv6,omitempty"`
	ASN              string             `json:"asn,omitempty"`
	Org              string             `json:"org,omitempty"`
	Country          string             `json:"country,omitempty"`
	Region           string             `json:"region,omitempty"`
	City             string             `json:"city,omitempty"`
	IPType           string             `json:"ipType"`                // native | broadcast | unknown
	UsageType        string             `json:"usageType"`             // residential | isp | datacenter | hosting | unknown
	IsNative         *bool              `json:"isNative,omitempty"`    // true=native, false=broadcast
	NativeLabel      string             `json:"nativeLabel,omitempty"` // Native | Broadcast | Unknown
	RiskSources      []IPRiskSource     `json:"riskSources"`
	Blacklist        IPBlacklistSummary `json:"blacklist"`
	BlacklistClean   bool               `json:"blacklistClean"`
	BlacklistCount   int                `json:"blacklistCount"`
	BlacklistChecked int                `json:"blacklistChecked"`
	Unlock           []UnlockStatus     `json:"unlock"`
	DegradedFields   []string           `json:"degradedFields,omitempty"`
	DegradedSources  []string           `json:"degradedSources,omitempty"`
	PrivacyMode      bool               `json:"privacyMode"` // always true (-p: never uploads public report)
	RawSource        string             `json:"rawSource"`   // xykt/IPQuality | fallback
	CollectedAt      string             `json:"collectedAt,omitempty"`
	ProbedAt         string             `json:"probedAt"`
	Error            string             `json:"error,omitempty"`
}

type IPQualityOptions struct {
	IPVersion string // "" (dual-stack) | "4" | "6"
	PublicIP  string // optional hint for graceful fallback
}

// BuildIPQualityCommand generates a strictly read-only, privacy-mode (-p) command that executes
// xykt/IPQuality, writes JSON to a random /tmp file, prints it between markers, and always removes the temp file.
func BuildIPQualityCommand(opts IPQualityOptions) string {
	if override := strings.TrimSpace(os.Getenv("ROUTEHELM_IPQUALITY_CMD")); override != "" {
		return override
	}
	vFlag := ""
	switch strings.TrimSpace(opts.IPVersion) {
	case "4", "-4":
		vFlag = " -4"
	case "6", "-6":
		vFlag = " -6"
	}
	// Privacy mode (-p): never uploads public report; -j writes structured JSON; trap removes temp file cleanly.
	script := fmt.Sprintf(
		`TMP_IPQ="/tmp/rh_ipq_$$.json"; trap 'rm -f "$TMP_IPQ"' EXIT INT TERM; `+
			`if command -v bash >/dev/null 2>&1 && command -v curl >/dev/null 2>&1; then `+
			`bash <(curl -fsSL --connect-timeout 6 -m 20 https://Check.Place) -I -p -y%s -j "$TMP_IPQ" >/dev/null 2>&1 || true; `+
			`if [ -s "$TMP_IPQ" ]; then printf '__RH_IPQ_START__\n'; cat "$TMP_IPQ"; printf '\n__RH_IPQ_END__\n'; fi; `+
			`fi`,
		vFlag,
	)
	return "sh -c " + ssh.ShellQuote(script)
}

// RunIPQuality runs read-only Step ② IPQuality inspection over SSH with strict privacy mode (-p)
// and graceful degradation when individual sources are rate-limited or IPQuality is unavailable.
func RunIPQuality(ctx context.Context, client *gossh.Client, opts IPQualityOptions) (IPQualityReport, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if client == nil {
		return IPQualityReport{
			IPType:         "unknown",
			UsageType:      "unknown",
			RiskSources:    []IPRiskSource{},
			Unlock:         []UnlockStatus{},
			DegradedFields: []string{"ssh_unavailable"},
			PrivacyMode:    true,
			RawSource:      "fallback",
			ProbedAt:       now,
			Error:          "ssh client is nil",
		}, fmt.Errorf("ssh client is nil")
	}

	cmd := BuildIPQualityCommand(opts)
	rawOut, cmdErr := runSSHReadOnlyCmd(ctx, client, cmd)

	if payload := extractIPQualityPayload(rawOut); payload != "" {
		if rep, perr := ParseIPQualityJSON(payload); perr == nil {
			rep.PrivacyMode = true
			rep.RawSource = "xykt/IPQuality"
			rep.ProbedAt = now
			rep.CollectedAt = now
			// Supplement unlock matrix if IPQuality omitted unlock entries
			if len(rep.Unlock) == 0 {
				rep.Unlock = ProbeUnlockMatrix(ctx, client)
			}
			finalizeIPQualityReport(&rep)
			return rep, nil
		}
	}

	// Graceful fallback: never abort host inspection if Check.Place is unreachable or rate-limited.
	// Run unlock matrix and fraud score concurrently over the already-open multiplexed SSH client.
	var (
		unlock []UnlockStatus
		fraud  FraudReport
		wg     sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		unlock = ProbeUnlockMatrix(ctx, client)
	}()
	go func() {
		defer wg.Done()
		fraud = ProbeFraudScore(ctx, client, opts.PublicIP)
	}()
	wg.Wait()
	degraded := []string{"ipquality_script_unavailable"}
	scamSrc := IPRiskSource{
		Provider:  "Scamalytics",
		Score:     fraud.Score,
		RiskLevel: fraud.RiskLevel,
		Degraded:  fraud.Score < 0,
		Error:     fraud.Error,
	}
	if scamSrc.Degraded {
		degraded = append(degraded, "scamalytics")
	}
	if cmdErr != nil && !strings.Contains(strings.ToLower(cmdErr.Error()), "exit status") {
		degraded = append(degraded, "remote_exec")
	}
	rep := IPQualityReport{
		IPv4:           firstIPv4(fraud.PublicIP, opts.PublicIP),
		IPv6:           firstIPv6(fraud.PublicIP, opts.PublicIP),
		IPType:         "unknown",
		UsageType:      "unknown",
		RiskSources:    []IPRiskSource{scamSrc},
		Blacklist:      IPBlacklistSummary{Degraded: true},
		Unlock:         unlock,
		DegradedFields: dedupeStrings(degraded),
		PrivacyMode:    true,
		RawSource:      "fallback",
		CollectedAt:    now,
		ProbedAt:       now,
	}
	finalizeIPQualityReport(&rep)
	return rep, nil
}

func finalizeIPQualityReport(rep *IPQualityReport) {
	if rep == nil {
		return
	}
	if rep.CollectedAt == "" {
		rep.CollectedAt = rep.ProbedAt
	}
	switch rep.IPType {
	case "native":
		b := true
		rep.IsNative = &b
		rep.NativeLabel = "Native"
	case "broadcast":
		b := false
		rep.IsNative = &b
		rep.NativeLabel = "Broadcast"
	default:
		rep.NativeLabel = "Unknown"
	}
	rep.BlacklistChecked = rep.Blacklist.Total
	rep.BlacklistCount = rep.Blacklist.Listed
	rep.BlacklistClean = !rep.Blacklist.Degraded && rep.Blacklist.Listed == 0 && rep.Blacklist.Total > 0
	rep.DegradedSources = append([]string(nil), rep.DegradedFields...)
}

func runSSHReadOnlyCmd(ctx context.Context, client *gossh.Client, cmd string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	type res struct {
		out []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		out, cerr := sess.CombinedOutput(cmd)
		ch <- res{out: out, err: cerr}
	}()
	select {
	case <-ctx.Done():
		_ = sess.Close()
		return "", ctx.Err()
	case r := <-ch:
		return string(r.out), r.err
	}
}

func extractIPQualityPayload(raw string) string {
	const startTag = "__RH_IPQ_START__"
	const endTag = "__RH_IPQ_END__"
	if s := strings.Index(raw, startTag); s >= 0 {
		rest := raw[s+len(startTag):]
		if e := strings.Index(rest, endTag); e >= 0 {
			return strings.TrimSpace(rest[:e])
		}
		return strings.TrimSpace(rest)
	}
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		return trimmed
	}
	return ""
}

// ParseIPQualityJSON parses xykt/IPQuality JSON output (both official nested schema and flat test fixtures)
// while degrading individual rate-limited/missing sub-fields without returning an error.
func ParseIPQualityJSON(raw string) (IPQualityReport, error) {
	var root map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &root); err != nil {
		return IPQualityReport{}, fmt.Errorf("parse ipquality json: %w", err)
	}
	if len(root) == 0 {
		return IPQualityReport{}, fmt.Errorf("empty ipquality json")
	}

	rep := IPQualityReport{
		IPType:      "unknown",
		UsageType:   "unknown",
		RiskSources: make([]IPRiskSource, 0),
		Unlock:      make([]UnlockStatus, 0),
		PrivacyMode: true,
		RawSource:   "xykt/IPQuality",
		ProbedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	var degraded []string

	// Dual-stack egress IPs
	rep.IPv4 = pickJSONString(root, "ipv4", "Head.IPv4", "Info.IPv4", "ip", "IP")
	rep.IPv6 = pickJSONString(root, "ipv6", "Head.IPv6", "Info.IPv6")
	if rep.IPv4 != "" && strings.Contains(rep.IPv4, ":") {
		if rep.IPv6 == "" {
			rep.IPv6 = rep.IPv4
		}
		rep.IPv4 = ""
	}
	if rep.IPv6 == "" {
		degraded = append(degraded, "ipv6_unavailable")
	}

	// ASN / Org / Geo
	rep.ASN = pickJSONString(root, "asn", "Info.ASN", "Info.asn", "Head.ASN")
	rep.Org = pickJSONString(root, "org", "Info.Org", "Info.Organization", "Info.ISP")
	rep.Country = pickJSONString(root, "country", "Info.Country", "Info.CountryCode")
	rep.Region = pickJSONString(root, "region", "Info.Region")
	rep.City = pickJSONString(root, "city", "Info.City")

	// Native vs Broadcast
	ipTypeRaw := strings.ToLower(pickJSONString(root, "ipType", "Type.IPType", "Factor.Native", "native"))
	switch {
	case strings.Contains(ipTypeRaw, "native") || strings.Contains(ipTypeRaw, "原生") || ipTypeRaw == "true" || ipTypeRaw == "yes":
		rep.IPType = "native"
	case strings.Contains(ipTypeRaw, "broadcast") || strings.Contains(ipTypeRaw, "广播") || ipTypeRaw == "false" || ipTypeRaw == "no":
		rep.IPType = "broadcast"
	default:
		degraded = append(degraded, "ipType")
	}

	// Residential vs ISP vs Datacenter
	usageRaw := strings.ToLower(pickJSONString(root, "usageType", "Type.Usage", "Type.UsageType", "Info.UsageType"))
	switch {
	case strings.Contains(usageRaw, "res") || strings.Contains(usageRaw, "家宽") || strings.Contains(usageRaw, "住宅"):
		rep.UsageType = "residential"
	case strings.Contains(usageRaw, "isp"):
		rep.UsageType = "isp"
	case strings.Contains(usageRaw, "host"):
		rep.UsageType = "hosting"
	case strings.Contains(usageRaw, "dc") || strings.Contains(usageRaw, "data") || strings.Contains(usageRaw, "机房") || strings.Contains(usageRaw, "commercial"):
		rep.UsageType = "datacenter"
	default:
		degraded = append(degraded, "usageType")
	}

	// Multi-source risk scores (Score map or riskSources array)
	if rawArr, ok := root["riskSources"].([]any); ok {
		for _, item := range rawArr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			prov := pickJSONString(m, "provider", "name")
			if prov == "" {
				continue
			}
			src := parseSingleRiskSource(prov, m)
			if src.Degraded {
				degraded = append(degraded, strings.ToLower(prov))
			}
			rep.RiskSources = append(rep.RiskSources, src)
		}
	}
	if scoreMap := firstMap(root["Score"], root["score"], root["scores"]); scoreMap != nil {
		orderedProviders := []string{"IPPure", "Scamalytics", "ipapi.is", "IPQS", "AbuseIPDB"}
		seen := make(map[string]bool)
		for _, prov := range orderedProviders {
			if val, ok := lookupCaseInsensitive(scoreMap, prov); ok {
				src := parseRiskValue(prov, val)
				if src.Degraded {
					degraded = append(degraded, strings.ToLower(prov))
				}
				rep.RiskSources = append(rep.RiskSources, src)
				seen[strings.ToLower(prov)] = true
			}
		}
		for k, val := range scoreMap {
			if seen[strings.ToLower(k)] {
				continue
			}
			src := parseRiskValue(k, val)
			if src.Degraded {
				degraded = append(degraded, strings.ToLower(k))
			}
			rep.RiskSources = append(rep.RiskSources, src)
		}
	}

	// Blacklist summary
	if bl := firstMap(root["Blacklist"], root["blacklist"], root["Mail"]); bl != nil {
		total := pickJSONInt(bl, "total", "Total")
		clean := pickJSONInt(bl, "clean", "Clean", "harmless")
		listed := pickJSONInt(bl, "listed", "Listed", "blacklisted", "marked")
		if total == 0 && (clean > 0 || listed > 0) {
			total = clean + listed
		}
		rep.Blacklist = IPBlacklistSummary{
			Total:    total,
			Clean:    clean,
			Listed:   listed,
			Degraded: total == 0,
		}
	} else {
		rep.Blacklist = IPBlacklistSummary{Degraded: true}
	}

	// Streaming & AI unlock matrix
	if rawUnlock, ok := root["unlock"].([]any); ok {
		for _, item := range rawUnlock {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			svc := pickJSONString(m, "service", "name")
			if svc == "" {
				continue
			}
			st := normalizeUnlockState(pickJSONString(m, "status"))
			rep.Unlock = append(rep.Unlock, UnlockStatus{
				Service: svc,
				Status:  st,
				Region:  pickJSONString(m, "region"),
				Detail:  pickJSONString(m, "detail"),
			})
		}
	} else if media := firstMap(root["Media"], root["media"]); media != nil {
		for svc, rawVal := range media {
			switch tv := rawVal.(type) {
			case string:
				rep.Unlock = append(rep.Unlock, UnlockStatus{
					Service: svc,
					Status:  normalizeUnlockState(tv),
					Detail:  tv,
				})
			case map[string]any:
				rep.Unlock = append(rep.Unlock, UnlockStatus{
					Service: svc,
					Status:  normalizeUnlockState(pickJSONString(tv, "status", "Status", "result")),
					Region:  pickJSONString(tv, "region", "Region"),
					Detail:  pickJSONString(tv, "type", "Type", "detail"),
				})
			}
		}
	}

	rep.DegradedFields = dedupeStrings(degraded)
	finalizeIPQualityReport(&rep)
	return rep, nil
}

func parseSingleRiskSource(provider string, m map[string]any) IPRiskSource {
	src := IPRiskSource{
		Provider:  provider,
		Score:     -1,
		RiskLevel: "unknown",
	}
	if errMsg := pickJSONString(m, "error"); errMsg != "" {
		src.Error = errMsg
		src.Degraded = true
	}
	if deg, ok := m["degraded"].(bool); ok && deg {
		src.Degraded = true
	}
	if rawScore, exists := m["score"]; exists && rawScore != nil {
		if sc, ok := anyToInt(rawScore); ok && sc >= 0 {
			src.Score = clampScore(sc)
			src.RiskLevel = normalizeRiskLevel(pickJSONString(m, "riskLevel", "risk"), src.Score)
			return src
		}
		src.Degraded = true
	}
	if !src.Degraded && src.Score < 0 {
		src.Degraded = true
	}
	return src
}

func parseRiskValue(provider string, val any) IPRiskSource {
	switch tv := val.(type) {
	case map[string]any:
		return parseSingleRiskSource(provider, tv)
	case float64:
		sc := int(tv)
		if sc < 0 {
			return IPRiskSource{Provider: provider, Score: -1, RiskLevel: "unknown", Degraded: true, Error: "source unavailable"}
		}
		clamped := clampScore(sc)
		return IPRiskSource{Provider: provider, Score: clamped, RiskLevel: normalizeRiskLevel("", clamped)}
	case string:
		trimmed := strings.TrimSpace(tv)
		if sc, err := strconv.Atoi(strings.TrimSuffix(trimmed, "%")); err == nil && sc >= 0 {
			clamped := clampScore(sc)
			return IPRiskSource{Provider: provider, Score: clamped, RiskLevel: normalizeRiskLevel("", clamped)}
		}
		return IPRiskSource{Provider: provider, Score: -1, RiskLevel: "unknown", Degraded: true, Error: trimmed}
	default:
		return IPRiskSource{Provider: provider, Score: -1, RiskLevel: "unknown", Degraded: true, Error: "unparseable score"}
	}
}

func normalizeUnlockState(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(low, "unlock") || low == "yes" || low == "ok" || low == "native" || low == "dns":
		return "Unlocked"
	case strings.Contains(low, "block") || low == "no" || strings.Contains(low, "ban") || strings.Contains(low, "forbid"):
		return "Blocked"
	default:
		return "Unknown"
	}
}

func pickJSONString(root map[string]any, paths ...string) string {
	for _, p := range paths {
		if v := lookupPath(root, p); v != nil {
			switch tv := v.(type) {
			case string:
				if s := strings.TrimSpace(tv); s != "" && !strings.EqualFold(s, "n/a") && !strings.EqualFold(s, "null") {
					return s
				}
			case bool:
				return strconv.FormatBool(tv)
			case float64:
				return strconv.FormatFloat(tv, 'f', -1, 64)
			}
		}
	}
	return ""
}

func pickJSONInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if n, ok2 := anyToInt(v); ok2 {
				return n
			}
		}
	}
	return 0
}

func anyToInt(v any) (int, bool) {
	switch tv := v.(type) {
	case int:
		return tv, true
	case int64:
		return int(tv), true
	case float64:
		return int(tv), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(tv, "%")))
		return n, err == nil
	default:
		return 0, false
	}
}

func lookupPath(root map[string]any, path string) any {
	cur := any(root)
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		v, exists := m[seg]
		if !exists {
			return nil
		}
		cur = v
	}
	return cur
}

func lookupCaseInsensitive(m map[string]any, key string) (any, bool) {
	if v, ok := m[key]; ok {
		return v, true
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return nil, false
}

func firstMap(vals ...any) map[string]any {
	for _, v := range vals {
		if m, ok := v.(map[string]any); ok {
			return m
		}
	}
	return nil
}

func firstIPv4(cands ...string) string {
	for _, c := range cands {
		if s := CanonicalizeHost(c); s != "" && !strings.Contains(s, ":") {
			return s
		}
	}
	return ""
}

func firstIPv6(cands ...string) string {
	for _, c := range cands {
		if s := CanonicalizeHost(c); s != "" && strings.Contains(s, ":") {
			return s
		}
	}
	return ""
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
