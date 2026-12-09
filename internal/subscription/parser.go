package subscription

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gopkg.in/yaml.v3"
	"math"
	"routehelm/internal/lazyre"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

// ParsedNode holds the normalized, secret-separated representation of one parsed proxy node.
// PublicConfig contains ONLY non-secret fields; SecretPayload is stored exclusively in Vault.
type ParsedNode struct {
	Name              string
	Protocol          string
	Server            string
	Port              int
	Region            string
	Multiplier        string
	StableFingerprint string
	PublicConfig      map[string]any
	SecretPayload     string // encrypted into vault://node/...; NEVER stored in SQLite config_json!
}

// UserInfoQuota represents parsed Subscription-Userinfo traffic/expiry header metadata.
type UserInfoQuota struct {
	UploadBytes   int64
	DownloadBytes int64
	TotalBytes    int64
	ExpireAt      string
}

// ParseSubscriptionUserInfo parses standard "upload=123; download=456; total=789; expire=1735689600".
func ParseSubscriptionUserInfo(headerVal string) UserInfoQuota {
	var q UserInfoQuota
	for _, part := range strings.Split(headerVal, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		v := strings.TrimSpace(kv[1])
		num, err := strconv.ParseInt(v, 10, 64)
		if err != nil || num < 0 {
			continue
		}
		switch k {
		case "upload":
			q.UploadBytes = num
		case "download":
			q.DownloadBytes = num
		case "total":
			q.TotalBytes = num
		case "expire":
			if num > 0 {
				q.ExpireAt = time.Unix(num, 0).UTC().Format(time.RFC3339)
			}
		}
	}
	return q
}

var (
	reNoticeNodeName = lazyre.Regexp{Pattern: `(?i)(剩余|流量|到期|过期|套餐|重置|可用|已用|官网|traffic|expire|remain|reset|quota)`}
	reQuotaPair      = lazyre.Regexp{Pattern: `(?i)(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB|MB|MiB|KB|KiB|T|G|M|K)B?\s*/\s*(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB|MB|MiB|KB|KiB|T|G|M|K)B?`}
	reQuotaSingle    = lazyre.Regexp{Pattern: `(?i)(?:剩余流量|剩余|可用流量|可用|流量|已用流量|已用|remain(?:ing)?|traffic|quota|used)[^0-9]{0,12}(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB|MB|MiB|KB|KiB|T|G|M|K)B?`}
	reExpireDate     = lazyre.Regexp{Pattern: `(?:20\d{2})[-/.年](\d{1,2})[-/.月](\d{1,2})日?`}
	reExpireDateFull = lazyre.Regexp{Pattern: `(20\d{2})[-/.年](\d{1,2})[-/.月](\d{1,2})日?(?:[T\s]+(\d{1,2}):(\d{2})(?::(\d{2}))?)?`}

	reMultiplierBei    = lazyre.Regexp{Pattern: `(?:^|[^0-9.])(\d+(?:\.\d+)?)\s*倍`}
	reMultiplierCrossL = lazyre.Regexp{Pattern: `×\s*(\d+(?:\.\d+)?)(?:$|[^0-9.])`}
	reMultiplierCrossT = lazyre.Regexp{Pattern: `(?:^|[^0-9.])(\d+(?:\.\d+)?)×(?:$|[^0-9.])`}
	reMultiplierLabel  = lazyre.Regexp{Pattern: `倍率\s*[:：]?\s*(\d+(?:\.\d+)?)`}
	reMultiplierXTrail = lazyre.Regexp{Pattern: `(?i)(?:^|[^0-9a-z.])(\d+(?:\.\d+)?)x(?:$|[^0-9a-z.])`}
	reMultiplierXLead  = lazyre.Regexp{Pattern: `(?i)(?:^|[^0-9a-z.])x(\d+(?:\.\d+)?)(?:$|[^0-9a-z.])`}

	multiplierRegexes = []*lazyre.Regexp{
		&reMultiplierLabel,
		&reMultiplierBei,
		&reMultiplierCrossL,
		&reMultiplierCrossT,
		&reMultiplierXTrail,
		&reMultiplierXLead,
	}
	multiplierASCIIRegexes = []*lazyre.Regexp{
		&reMultiplierXTrail,
		&reMultiplierXLead,
	}
)

func parseTrafficSizeBytes(numStr, unitStr string) int64 {
	val, err := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0
	}
	u := strings.ToUpper(strings.TrimSpace(unitStr))
	var mult float64 = 1
	switch u {
	case "T", "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	case "G", "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "M", "MB", "MIB":
		mult = 1024 * 1024
	case "K", "KB", "KIB":
		mult = 1024
	default:
		return 0
	}
	return int64(math.Round(val * mult))
}

// ExtractQuotaFromNoticeNodes scans announcement/notice pseudo-nodes (e.g. "剩余流量：88GB", "套餐到期：2026-12-31")
// BEFORE regex exclusion removes them, backfilling missing TotalBytes or ExpireAt when the upstream HTTP
// Subscription-Userinfo header was absent or incomplete.
func ExtractQuotaFromNoticeNodes(nodes []ParsedNode, existing UserInfoQuota) UserInfoQuota {
	out := existing
	needQuota := out.TotalBytes <= 0
	needExpire := strings.TrimSpace(out.ExpireAt) == ""
	if !needQuota && !needExpire {
		return out
	}

	for _, pn := range nodes {
		name := strings.TrimSpace(pn.Name)
		if name == "" || !reNoticeNodeName.MatchString(name) {
			continue
		}
		low := strings.ToLower(name)

		if needQuota {
			if m := reQuotaPair.FindStringSubmatch(name); len(m) == 5 {
				v1 := parseTrafficSizeBytes(m[1], m[2])
				v2 := parseTrafficSizeBytes(m[3], m[4])
				if v2 > 0 {
					out.TotalBytes = v2
					if strings.Contains(name, "剩余") || strings.Contains(name, "可用") || strings.Contains(low, "remain") || strings.Contains(low, "left") {
						if v2 >= v1 {
							out.DownloadBytes = v2 - v1
						} else {
							out.DownloadBytes = 0
						}
						out.UploadBytes = 0
					} else {
						out.DownloadBytes = v1
						out.UploadBytes = 0
					}
					needQuota = false
				}
			} else if m := reQuotaSingle.FindStringSubmatch(name); len(m) == 3 {
				v := parseTrafficSizeBytes(m[1], m[2])
				if v > 0 {
					if strings.Contains(name, "已用") || strings.Contains(low, "used") {
						out.DownloadBytes = v
					} else {
						// Remaining/available single value: record as TotalBytes with 0 used so remaining == v.
						out.TotalBytes = v
						out.UploadBytes = 0
						out.DownloadBytes = 0
						needQuota = false
					}
				}
			}
		}

		if needExpire && (strings.Contains(name, "到期") || strings.Contains(name, "过期") || strings.Contains(name, "重置") || strings.Contains(name, "套餐") || strings.Contains(low, "expire") || strings.Contains(low, "reset")) {
			if m := reExpireDateFull.FindStringSubmatch(name); len(m) >= 4 {
				yr, _ := strconv.Atoi(m[1])
				mo, _ := strconv.Atoi(m[2])
				dy, _ := strconv.Atoi(m[3])
				hr, mi, sc := 0, 0, 0
				if len(m) >= 6 && m[4] != "" {
					hr, _ = strconv.Atoi(m[4])
					mi, _ = strconv.Atoi(m[5])
				}
				if len(m) >= 7 && m[6] != "" {
					sc, _ = strconv.Atoi(m[6])
				}
				if yr >= 2020 && yr <= 2100 && mo >= 1 && mo <= 12 && dy >= 1 && dy <= 31 {
					t := time.Date(yr, time.Month(mo), dy, hr, mi, sc, 0, time.UTC)
					if t.Year() == yr && int(t.Month()) == mo && t.Day() == dy {
						out.ExpireAt = t.Format(time.RFC3339)
						needExpire = false
					}
				}
			}
		}

		if !needQuota && !needExpire {
			break
		}
	}
	_ = &reExpireDate
	return out
}

// ExtractRateMultiplier extracts an optional billing rate multiplier (e.g. "0.5x", "1.5x", "2x", "x2", "2倍", "×2")
// from a remote proxy node name. Returns "" for 1x or unmarked nodes.
var multFastSkip = func() [256]bool {
	var t [256]bool
	for i := 0; i < 0x80; i++ {
		t[i] = true
	}
	t['x'] = false
	t['X'] = false
	return t
}()

func ExtractRateMultiplier(name string) string {
	for i := 0; i < len(name); i++ {
		if !multFastSkip[name[i]] {
			return extractRateMultiplierSlow(name)
		}
	}
	return ""
}

func extractRateMultiplierSlow(name string) string {
	s := trimSpaceFast(name)
	if s == "" {
		return ""
	}
	var hasDigit, hasNonASCII, hasAdjX bool
	for j := 0; j < len(s); j++ {
		c := s[j]
		if c >= '0' && c <= '9' {
			hasDigit = true
		} else if c >= 0x80 {
			hasNonASCII = true
		} else if c == 'x' || c == 'X' {
			if (j > 0 && s[j-1] >= '0' && s[j-1] <= '9') || (j+1 < len(s) && s[j+1] >= '0' && s[j+1] <= '9') {
				hasAdjX = true
			}
		}
	}
	if !hasDigit || (!hasNonASCII && !hasAdjX) {
		return ""
	}
	regexes := multiplierRegexes
	if !hasNonASCII {
		regexes = multiplierASCIIRegexes
	}
	for _, re := range regexes {
		if m := re.FindStringSubmatch(s); len(m) >= 2 {
			if formatted, ok := parseRateMultiplierCandidate(m[1]); ok {
				return formatted
			}
		}
	}
	return ""
}

func parseRateMultiplierCandidate(numStr string) (string, bool) {
	val, err := strconv.ParseFloat(trimSpaceFast(numStr), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 || val > 20 {
		return "", false
	}
	if math.Abs(val-1.0) < 1e-9 {
		return "", true
	}
	return strconv.FormatFloat(val, 'f', -1, 64) + "x", true
}

func annotateParsedMultipliers(nodes []ParsedNode) []ParsedNode {
	for i := range nodes {
		if nodes[i].Multiplier == "" {
			nodes[i].Multiplier = ExtractRateMultiplier(nodes[i].Name)
		}
	}
	return nodes
}

// ParseSubscriptionPayload auto-detects and normalizes all 3 subscription formats:
//  1. sing-box JSON ({"outbounds": [...]})
//  2. Clash / Mihomo YAML (proxies: [...])
//  3. Base64-encoded or plain-text URI list (vless/anytls/hysteria2/hy2/trojan/ss/vmess/tuic)
func ParseSubscriptionPayload(raw []byte) (nodes []ParsedNode, formatDetected string, warnings []string, err error) {
	rawTrim := raw
	if len(rawTrim) > 0 && (rawTrim[0] <= ' ' || rawTrim[0] >= 0x80 || rawTrim[len(rawTrim)-1] <= ' ' || rawTrim[len(rawTrim)-1] >= 0x80) {
		rawTrim = bytes.TrimSpace(rawTrim)
	}
	if len(rawTrim) == 0 {
		return nil, "", nil, fmt.Errorf("%w: subscription payload is empty", ErrInvalidInput)
	}

	if rawTrim[0] == '{' {
		var sbDoc struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if json.Unmarshal(rawTrim, &sbDoc) == nil && len(sbDoc.Outbounds) > 0 {
			parsed, warns := parseSingBoxOutbounds(sbDoc.Outbounds)
			return annotateParsedMultipliers(parsed), "singbox_json", warns, nil
		}
	}

	hasColon := bytes.IndexByte(rawTrim, ':') >= 0
	if hasColon && looksLikeClashYAMLBytes(rawTrim) {
		var clashDoc struct {
			Proxies []map[string]any `yaml:"proxies"`
		}
		if yerr := yaml.Unmarshal(rawTrim, &clashDoc); yerr == nil && len(clashDoc.Proxies) > 0 {
			parsed, warns := parseClashProxies(clashDoc.Proxies)
			return annotateParsedMultipliers(parsed), "clash_yaml", warns, nil
		}
	}

	if hasColon {
		rawStr := unsafe.String(&rawTrim[0], len(rawTrim))
		if containsAnyProxyScheme(rawStr) {
			parsed, warns := parseURIList(string(rawTrim))
			return parsed, "uri_plain", warns, nil
		}
	}
	if dec, ok := tryDecodeBase64Bytes(rawTrim); ok && containsAnyProxyScheme(dec) {
		parsed, warns := parseURIList(dec)
		return parsed, "uri_base64", warns, nil
	}

	var clashFallback struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if yerr := yaml.Unmarshal(rawTrim, &clashFallback); yerr == nil && len(clashFallback.Proxies) > 0 {
		parsed, warns := parseClashProxies(clashFallback.Proxies)
		return annotateParsedMultipliers(parsed), "clash_yaml", warns, nil
	}

	return nil, "unknown", nil, fmt.Errorf("%w: unrecognized subscription payload format", ErrInvalidInput)
}

var (
	clashYAMLPrefix = []byte("proxies:")
	clashYAMLMarker = []byte("\nproxies:")
)

func looksLikeClashYAMLBytes(b []byte) bool {
	return bytes.HasPrefix(b, clashYAMLPrefix) || bytes.Contains(b, clashYAMLMarker)
}

var nonHTTPProxySchemes = [...]string{
	"vless", "anytls", "hysteria2", "hy2",
	"trojan", "ss", "vmess", "tuic",
	"socks5", "socks", "socks5h",
}

func hasSuffixFoldASCII(s, lowerSuffix string) bool {
	n := len(lowerSuffix)
	if len(s) < n {
		return false
	}
	off := len(s) - n
	for i := 0; i < n; i++ {
		c := s[off+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerSuffix[i] {
			return false
		}
	}
	return true
}

func hasPrefixFoldASCII(s, lowerPrefix string) bool {
	n := len(lowerPrefix)
	if len(s) < n {
		return false
	}
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func containsAnyProxyScheme(s string) bool {
	pos := 0
	foundSep := false
	for pos < len(s) {
		rel := strings.Index(s[pos:], "://")
		if rel < 0 {
			break
		}
		foundSep = true
		idx := pos + rel
		prefix := s[:idx]
		for _, sc := range nonHTTPProxySchemes {
			if hasSuffixFoldASCII(prefix, sc) {
				return true
			}
		}
		pos = idx + 3
	}
	if !foundSep {
		return false
	}
	return hasHTTPProxyURILine(s)
}

func hasHTTPProxyURILine(s string) bool {
	for rest := s; rest != ""; {
		var rawLine string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rawLine = rest[:nl]
			rest = rest[nl+1:]
		} else {
			rawLine = rest
			rest = ""
		}
		line := trimSpaceFast(rawLine)
		if line == "" || line[0] == '#' {
			continue
		}
		if hasPrefixFoldASCII(line, "http://") || hasPrefixFoldASCII(line, "https://") {
			if _, err := parseHTTPProxyURI(line); err == nil {
				return true
			}
		}
	}
	return false
}

var b64CharClass = func() [256]uint8 {
	var t [256]uint8
	for c := 'A'; c <= 'Z'; c++ {
		t[c] = 1
	}
	for c := 'a'; c <= 'z'; c++ {
		t[c] = 1
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = 1
	}
	t['+'] = 2
	t['/'] = 2
	t['-'] = 3
	t['_'] = 3
	t['='] = 4
	t['\r'] = 5
	t['\n'] = 5
	t[' '] = 5
	t['\t'] = 5
	return t
}()

// --- 2. Clash / Mihomo YAML Parser ---

func parseClashProxies(proxies []map[string]any) ([]ParsedNode, []string) {
	var (
		nodes    []ParsedNode
		warnings []string
	)
	for _, p := range proxies {
		rawType := strings.ToLower(strings.TrimSpace(strFromAny(p["type"])))
		proto, err := ValidateProtocol(rawType)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skip unsupported Clash proxy type %q", rawType))
			continue
		}
		server := strings.TrimSpace(strFromAny(p["server"]))
		port := intFromAny(p["port"])
		if server == "" || port <= 0 || port > 65535 {
			warnings = append(warnings, fmt.Sprintf("skip Clash proxy with invalid server/port"))
			continue
		}
		name := strings.TrimSpace(strFromAny(p["name"]))
		if name == "" {
			name = fmt.Sprintf("%s-%s:%d", strings.ToUpper(proto), server, port)
		}

		pub := map[string]any{}
		secrets := map[string]string{}

		if sni := firstNonEmpty(strFromAny(p["servername"]), strFromAny(p["sni"])); sni != "" {
			pub["sni"] = sni
		}
		if netType := strFromAny(p["network"]); netType != "" {
			pub["type"] = netType
		}
		if flow := strFromAny(p["flow"]); flow != "" {
			pub["flow"] = flow
		}
		if fp := strFromAny(p["client-fingerprint"]); fp != "" {
			pub["fp"] = fp
		}
		if skip, ok := p["skip-cert-verify"].(bool); ok && skip {
			pub["insecure"] = true
		}
		if tlsFlag, ok := p["tls"].(bool); ok && tlsFlag {
			pub["tls"] = true
		}
		if ro, ok := p["reality-opts"].(map[string]any); ok {
			pub["security"] = "reality"
			if pbk := strFromAny(ro["public-key"]); pbk != "" {
				pub["pbk"] = pbk
			}
			if sid := strFromAny(ro["short-id"]); sid != "" {
				pub["shortId"] = sid
			}
		}
		if ws, ok := p["ws-opts"].(map[string]any); ok {
			if path := strFromAny(ws["path"]); path != "" {
				pub["path"] = path
			}
			if hdrs, ok2 := ws["headers"].(map[string]any); ok2 {
				if h := strFromAny(hdrs["Host"]); h != "" {
					pub["host"] = h
				}
			}
		}
		if grpc, ok := p["grpc-opts"].(map[string]any); ok {
			if sn := strFromAny(grpc["grpc-service-name"]); sn != "" {
				pub["serviceName"] = sn
			}
		}

		switch proto {
		case "vless":
			secrets["uuid"] = strFromAny(p["uuid"])
			if cipher := strFromAny(p["cipher"]); cipher != "" && pub["security"] == nil {
				pub["security"] = cipher
			}
		case "vmess":
			secrets["uuid"] = strFromAny(p["uuid"])
			if cipher := strFromAny(p["cipher"]); cipher != "" {
				pub["security"] = cipher
			}
		case "anytls", "trojan":
			secrets["password"] = strFromAny(p["password"])
		case "hysteria2":
			secrets["password"] = strFromAny(p["password"])
			if obfs := strFromAny(p["obfs"]); obfs != "" {
				pub["obfs"] = obfs
			}
			secrets["obfs_password"] = strFromAny(p["obfs-password"])
		case "shadowsocks":
			pub["method"] = firstNonEmpty(strFromAny(p["cipher"]), strFromAny(p["method"]))
			secrets["password"] = strFromAny(p["password"])
		case "tuic":
			secrets["uuid"] = strFromAny(p["uuid"])
			secrets["password"] = strFromAny(p["password"])
			if cc := strFromAny(p["congestion-controller"]); cc != "" {
				pub["congestionControl"] = cc
			}
		case "http":
			secrets["username"] = strFromAny(p["username"])
			secrets["password"] = strFromAny(p["password"])
		case "socks":
			pub["version"] = "5"
			secrets["username"] = strFromAny(p["username"])
			secrets["password"] = strFromAny(p["password"])
		}
		pruneEmptyStrings(pub)
		nodes = append(nodes, ParsedNode{
			Name:              name,
			Protocol:          proto,
			Server:            server,
			Port:              port,
			Region:            inferRegion(name),
			StableFingerprint: computeStableFingerprintWithUser(proto, server, port, pub, secrets["username"]),
			PublicConfig:      pub,
			SecretPayload:     buildSecretJSON(secrets),
		})
	}
	return nodes, warnings
}

// --- 3. sing-box JSON Outbounds Parser ---

func parseSingBoxOutbounds(outbounds []map[string]any) ([]ParsedNode, []string) {
	var (
		nodes    []ParsedNode
		warnings []string
	)
	for _, ob := range outbounds {
		rawType := strings.ToLower(strings.TrimSpace(strFromAny(ob["type"])))
		switch rawType {
		case "direct", "block", "dns", "selector", "urltest":
			continue // skip non-proxy structural outbounds
		}
		proto, err := ValidateProtocol(rawType)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skip unsupported sing-box outbound type %q", rawType))
			continue
		}
		server := strings.TrimSpace(strFromAny(ob["server"]))
		port := intFromAny(ob["server_port"])
		if server == "" || port <= 0 || port > 65535 {
			warnings = append(warnings, "skip sing-box outbound with invalid server/server_port")
			continue
		}
		name := strings.TrimSpace(strFromAny(ob["tag"]))
		if name == "" {
			name = fmt.Sprintf("%s-%s:%d", strings.ToUpper(proto), server, port)
		}

		pub := map[string]any{}
		secrets := map[string]string{}
		if flow := strFromAny(ob["flow"]); flow != "" {
			pub["flow"] = flow
		}
		if method := strFromAny(ob["method"]); method != "" {
			pub["method"] = method
		}
		if sec := strFromAny(ob["security"]); sec != "" {
			pub["security"] = sec
		}
		if tlsMap, ok := ob["tls"].(map[string]any); ok {
			if en, _ := tlsMap["enabled"].(bool); en {
				pub["tls"] = true
			}
			if sn := strFromAny(tlsMap["server_name"]); sn != "" {
				pub["sni"] = sn
			}
			if ins, _ := tlsMap["insecure"].(bool); ins {
				pub["insecure"] = true
			}
			if utls, ok2 := tlsMap["utls"].(map[string]any); ok2 {
				if fp := strFromAny(utls["fingerprint"]); fp != "" {
					pub["fp"] = fp
				}
			}
			if realMap, ok2 := tlsMap["reality"].(map[string]any); ok2 {
				if en, _ := realMap["enabled"].(bool); en {
					pub["security"] = "reality"
				}
				if pbk := strFromAny(realMap["public_key"]); pbk != "" {
					pub["pbk"] = pbk
				}
				if sid := strFromAny(realMap["short_id"]); sid != "" {
					pub["shortId"] = sid
				}
			}
		}
		if tr, ok := ob["transport"].(map[string]any); ok {
			if tp := strFromAny(tr["type"]); tp != "" {
				pub["type"] = tp
			}
			if p := strFromAny(tr["path"]); p != "" {
				pub["path"] = p
			}
			if sn := strFromAny(tr["service_name"]); sn != "" {
				pub["serviceName"] = sn
			}
		}
		if obfs, ok := ob["obfs"].(map[string]any); ok {
			if tp := strFromAny(obfs["type"]); tp != "" {
				pub["obfs"] = tp
			}
			secrets["obfs_password"] = strFromAny(obfs["password"])
		}
		if ver := strFromAny(ob["version"]); ver != "" && proto == "socks" {
			pub["version"] = ver
		} else if proto == "socks" {
			pub["version"] = "5"
		}
		if pathVal := strFromAny(ob["path"]); pathVal != "" && proto == "http" {
			pub["path"] = pathVal
		}
		secrets["username"] = strFromAny(ob["username"])
		secrets["uuid"] = strFromAny(ob["uuid"])
		secrets["password"] = strFromAny(ob["password"])
		pruneEmptyStrings(pub)

		nodes = append(nodes, ParsedNode{
			Name:              name,
			Protocol:          proto,
			Server:            server,
			Port:              port,
			Region:            inferRegion(name),
			StableFingerprint: computeStableFingerprintWithUser(proto, server, port, pub, secrets["username"]),
			PublicConfig:      pub,
			SecretPayload:     buildSecretJSON(secrets),
		})
	}
	return nodes, warnings
}

func pruneEmptyStrings(m map[string]any) {
	for k, v := range m {
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			delete(m, k)
		}
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func strFromAny(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func intFromAny(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}
