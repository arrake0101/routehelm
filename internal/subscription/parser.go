package subscription

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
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
	reNoticeNodeName = regexp.MustCompile(`(?i)(剩余|流量|到期|过期|套餐|重置|可用|已用|官网|traffic|expire|remain|reset|quota)`)
	reQuotaPair      = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB|MB|MiB|KB|KiB|T|G|M|K)B?\s*/\s*(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB|MB|MiB|KB|KiB|T|G|M|K)B?`)
	reQuotaSingle    = regexp.MustCompile(`(?i)(?:剩余流量|剩余|可用流量|可用|流量|已用流量|已用|remain(?:ing)?|traffic|quota|used)[^0-9]{0,12}(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB|MB|MiB|KB|KiB|T|G|M|K)B?`)
	reExpireDate     = regexp.MustCompile(`(?:20\d{2})[-/.年](\d{1,2})[-/.月](\d{1,2})日?`)
	reExpireDateFull = regexp.MustCompile(`(20\d{2})[-/.年](\d{1,2})[-/.月](\d{1,2})日?(?:[T\s]+(\d{1,2}):(\d{2})(?::(\d{2}))?)?`)

	reMultiplierBei    = regexp.MustCompile(`(?:^|[^0-9.])(\d+(?:\.\d+)?)\s*倍`)
	reMultiplierCrossL = regexp.MustCompile(`×\s*(\d+(?:\.\d+)?)(?:$|[^0-9.])`)
	reMultiplierCrossT = regexp.MustCompile(`(?:^|[^0-9.])(\d+(?:\.\d+)?)×(?:$|[^0-9.])`)
	reMultiplierLabel  = regexp.MustCompile(`倍率\s*[:：]?\s*(\d+(?:\.\d+)?)`)
	reMultiplierXTrail = regexp.MustCompile(`(?i)(?:^|[^0-9a-z.])(\d+(?:\.\d+)?)x(?:$|[^0-9a-z.])`)
	reMultiplierXLead  = regexp.MustCompile(`(?i)(?:^|[^0-9a-z.])x(\d+(?:\.\d+)?)(?:$|[^0-9a-z.])`)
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
	_ = reExpireDate
	return out
}

// ExtractRateMultiplier extracts an optional billing rate multiplier (e.g. "0.5x", "1.5x", "2x", "x2", "2倍", "×2")
// from a remote proxy node name. Returns "" for 1x or unmarked nodes.
func ExtractRateMultiplier(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return ""
	}
	parseCandidate := func(numStr string) (string, bool) {
		val, err := strconv.ParseFloat(strings.TrimSpace(numStr), 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 || val > 20 {
			return "", false
		}
		if math.Abs(val-1.0) < 1e-9 {
			return "", true
		}
		return strconv.FormatFloat(val, 'f', -1, 64) + "x", true
	}
	for _, re := range []*regexp.Regexp{
		reMultiplierLabel,
		reMultiplierBei,
		reMultiplierCrossL,
		reMultiplierCrossT,
		reMultiplierXTrail,
		reMultiplierXLead,
	} {
		if m := re.FindStringSubmatch(s); len(m) >= 2 {
			if formatted, ok := parseCandidate(m[1]); ok {
				return formatted
			}
		}
	}
	return ""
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
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, "", nil, fmt.Errorf("%w: subscription payload is empty", ErrInvalidInput)
	}

	// 1. Try sing-box JSON first when payload looks like a JSON object
	if strings.HasPrefix(trimmed, "{") {
		var sbDoc struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if json.Unmarshal([]byte(trimmed), &sbDoc) == nil && len(sbDoc.Outbounds) > 0 {
			parsed, warns := parseSingBoxOutbounds(sbDoc.Outbounds)
			return annotateParsedMultipliers(parsed), "singbox_json", warns, nil
		}
	}

	// 2. Try Clash / Mihomo YAML (proxies: [...])
	if looksLikeClashYAML(trimmed) {
		var clashDoc struct {
			Proxies []map[string]any `yaml:"proxies"`
		}
		if yerr := yaml.Unmarshal([]byte(trimmed), &clashDoc); yerr == nil && len(clashDoc.Proxies) > 0 {
			parsed, warns := parseClashProxies(clashDoc.Proxies)
			return annotateParsedMultipliers(parsed), "clash_yaml", warns, nil
		}
	}

	// 3. Try plain URI list or Base64-decoded URI list
	uriText := trimmed
	formatDetected = "uri_plain"
	if !containsAnyProxyScheme(trimmed) {
		if dec, ok := tryDecodeBase64Text(trimmed); ok && containsAnyProxyScheme(dec) {
			uriText = dec
			formatDetected = "uri_base64"
		}
	}
	if containsAnyProxyScheme(uriText) {
		parsed, warns := parseURIList(uriText)
		return annotateParsedMultipliers(parsed), formatDetected, warns, nil
	}

	// Last-resort Clash YAML parse (in case proxies key appeared later in YAML)
	var clashFallback struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if yerr := yaml.Unmarshal([]byte(trimmed), &clashFallback); yerr == nil && len(clashFallback.Proxies) > 0 {
		parsed, warns := parseClashProxies(clashFallback.Proxies)
		return annotateParsedMultipliers(parsed), "clash_yaml", warns, nil
	}

	return nil, "unknown", nil, fmt.Errorf("%w: unrecognized subscription payload format", ErrInvalidInput)
}

func looksLikeClashYAML(s string) bool {
	return strings.Contains(s, "\nproxies:") || strings.HasPrefix(s, "proxies:")
}

func containsAnyProxyScheme(s string) bool {
	low := strings.ToLower(s)
	for _, sc := range []string{
		"vless://", "anytls://", "hysteria2://", "hy2://",
		"trojan://", "ss://", "vmess://", "tuic://",
		"socks5://", "socks://", "socks5h://",
	} {
		if strings.Contains(low, sc) {
			return true
		}
	}
	return hasHTTPProxyURILine(s)
}

func hasHTTPProxyURILine(s string) bool {
	for _, rawLine := range strings.Split(s, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			if _, err := parseHTTPProxyURI(line); err == nil {
				return true
			}
		}
	}
	return false
}

func tryDecodeBase64Text(s string) (string, bool) {
	compact := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if len(compact) < 8 {
		return "", false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(compact); err == nil && len(b) > 0 {
			return string(b), true
		}
	}
	// Pad standard base64 if unpadded
	if rem := len(compact) % 4; rem != 0 {
		padded := compact + strings.Repeat("=", 4-rem)
		if b, err := base64.StdEncoding.DecodeString(padded); err == nil && len(b) > 0 {
			return string(b), true
		}
		if b, err := base64.URLEncoding.DecodeString(padded); err == nil && len(b) > 0 {
			return string(b), true
		}
	}
	return "", false
}

func computeStableFingerprint(proto, server string, port int, pub map[string]any) string {
	return computeStableFingerprintWithUser(proto, server, port, pub, "")
}

func computeStableFingerprintWithUser(proto, server string, port int, pub map[string]any, username string) string {
	sni := strings.ToLower(strings.TrimSpace(strFromAny(pub["sni"])))
	path := strings.TrimSpace(strFromAny(pub["path"]))
	shortID := strings.ToLower(strings.TrimSpace(strFromAny(pub["shortId"])))
	svc := strings.TrimSpace(strFromAny(pub["serviceName"]))
	method := strings.ToLower(strings.TrimSpace(strFromAny(pub["method"])))
	cleanProto := strings.ToLower(strings.TrimSpace(proto))
	raw := fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s|%s",
		cleanProto,
		strings.ToLower(strings.TrimSpace(server)),
		port, sni, path, shortID, svc, method,
	)
	if IsPlaintextResidentialProtocol(cleanProto) && strings.TrimSpace(username) != "" {
		uSum := sha256.Sum256([]byte(strings.TrimSpace(username)))
		raw += "|" + hex.EncodeToString(uSum[:8])
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func buildSecretJSON(fields map[string]string) string {
	clean := make(map[string]string)
	for k, v := range fields {
		if strings.TrimSpace(v) != "" {
			clean[k] = v
		}
	}
	if len(clean) == 0 {
		return ""
	}
	b, _ := json.Marshal(clean)
	return string(b)
}

func inferRegion(name string) string {
	up := strings.ToUpper(name)
	type regionPattern struct {
		code     string
		patterns []string
	}
	rules := []regionPattern{
		{"JP", []string{"🇯🇵", "日本", "TOKYO", "OSAKA", " JP", "JP-", "JP_", "[JP]"}},
		{"HK", []string{"🇭🇰", "香港", "HONG KONG", "HONGKONG", " HK", "HK-", "HK_", "[HK]"}},
		{"SG", []string{"🇸🇬", "新加坡", "狮城", "SINGAPORE", " SG", "SG-", "SG_", "[SG]"}},
		{"US", []string{"🇺🇸", "美国", "美西", "美东", "LOS ANGELES", "SAN JOSE", "NEW YORK", "SEATTLE", " US", "US-", "US_", "[US]"}},
		{"TW", []string{"🇹🇼", "台湾", "台北", "TAIWAN", "TAIPEI", " TW", "TW-", "TW_", "[TW]"}},
		{"KR", []string{"🇰🇷", "韩国", "首尔", "KOREA", "SEOUL", " KR", "KR-", "KR_", "[KR]"}},
		{"GB", []string{"🇬🇧", "英国", "伦敦", "LONDON", " UK", "UK-", "GB-", "[UK]", "[GB]"}},
		{"DE", []string{"🇩🇪", "德国", "法兰克福", "FRANKFURT", "GERMANY", " DE", "DE-", "[DE]"}},
		{"FR", []string{"🇫🇷", "法国", "巴黎", "PARIS", "FRANCE", " FR", "FR-", "[FR]"}},
		{"NL", []string{"🇳🇱", "荷兰", "阿姆斯特丹", "AMSTERDAM", " NL", "NL-", "[NL]"}},
		{"CA", []string{"🇨🇦", "加拿大", "多伦多", "TORONTO", "CANADA", " CA", "CA-", "[CA]"}},
		{"AU", []string{"🇦🇺", "澳大利亚", "悉尼", "SYDNEY", " AU", "AU-", "[AU]"}},
	}
	for _, r := range rules {
		for _, p := range r.patterns {
			if strings.Contains(up, p) || strings.Contains(name, p) {
				return r.code
			}
		}
	}
	return ""
}

// --- 1. URI Parser ---

func parseURIList(text string) ([]ParsedNode, []string) {
	var (
		nodes    []ParsedNode
		warnings []string
	)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pn, err := parseSingleURI(line)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		nodes = append(nodes, pn)
	}
	return nodes, warnings
}

func parseSingleURI(raw string) (ParsedNode, error) {
	idx := strings.Index(raw, "://")
	if idx <= 0 {
		return ParsedNode{}, fmt.Errorf("skip non-URI line")
	}
	scheme := strings.ToLower(strings.TrimSpace(raw[:idx]))
	switch scheme {
	case "vless":
		return parseVLESSURI(raw)
	case "anytls":
		return parseAnyTLSURI(raw)
	case "hysteria2", "hy2":
		return parseHysteria2URI(raw)
	case "trojan":
		return parseTrojanURI(raw)
	case "ss":
		return parseShadowsocksURI(raw)
	case "vmess":
		return parseVMessURI(raw)
	case "tuic":
		return parseTUICURI(raw)
	case "http", "https":
		return parseHTTPProxyURI(raw)
	case "socks", "socks5", "socks5h":
		return parseSOCKSProxyURI(raw)
	default:
		return ParsedNode{}, fmt.Errorf("unsupported URI scheme %q", scheme)
	}
}

func parseCommonURL(raw string) (*url.URL, string, int, string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// Never echo url.Parse error verbatim as it contains raw URI credentials.
		return nil, "", 0, "", fmt.Errorf("malformed proxy URI")
	}
	host := strings.TrimSpace(u.Hostname())
	port, err := strconv.Atoi(u.Port())
	if host == "" || err != nil || port <= 0 || port > 65535 {
		return nil, "", 0, "", fmt.Errorf("invalid host/port in URI")
	}
	name, _ := url.QueryUnescape(strings.TrimSpace(u.Fragment))
	if name == "" {
		name = fmt.Sprintf("%s-%s:%d", strings.ToUpper(u.Scheme), host, port)
	}
	return u, host, port, name, nil
}

func parseVLESSURI(raw string) (ParsedNode, error) {
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return ParsedNode{}, err
	}
	uuidStr := strings.TrimSpace(u.User.Username())
	if uuidStr == "" {
		return ParsedNode{}, fmt.Errorf("vless URI missing uuid")
	}
	q := u.Query()
	pub := map[string]any{
		"flow":        strings.TrimSpace(q.Get("flow")),
		"security":    strings.TrimSpace(q.Get("security")),
		"sni":         strings.TrimSpace(firstNonEmpty(q.Get("sni"), q.Get("peer"))),
		"fp":          strings.TrimSpace(q.Get("fp")),
		"pbk":         strings.TrimSpace(q.Get("pbk")),
		"shortId":     strings.TrimSpace(q.Get("sid")),
		"type":        strings.TrimSpace(firstNonEmpty(q.Get("type"), "tcp")),
		"path":        strings.TrimSpace(q.Get("path")),
		"host":        strings.TrimSpace(q.Get("host")),
		"serviceName": strings.TrimSpace(q.Get("serviceName")),
		"alpn":        strings.TrimSpace(q.Get("alpn")),
	}
	pruneEmptyStrings(pub)
	return ParsedNode{
		Name:              name,
		Protocol:          "vless",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprint("vless", host, port, pub),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"uuid": uuidStr}),
	}, nil
}

func parseAnyTLSURI(raw string) (ParsedNode, error) {
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return ParsedNode{}, err
	}
	password := strings.TrimSpace(u.User.Username())
	if pw, ok := u.User.Password(); ok && pw != "" {
		password = pw
	}
	if password == "" {
		return ParsedNode{}, fmt.Errorf("anytls URI missing password")
	}
	q := u.Query()
	pub := map[string]any{
		"sni":      strings.TrimSpace(q.Get("sni")),
		"alpn":     strings.TrimSpace(q.Get("alpn")),
		"insecure": q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true"),
	}
	pruneEmptyStrings(pub)
	return ParsedNode{
		Name:              name,
		Protocol:          "anytls",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprint("anytls", host, port, pub),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"password": password}),
	}, nil
}

func parseHysteria2URI(raw string) (ParsedNode, error) {
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return ParsedNode{}, err
	}
	password := strings.TrimSpace(u.User.Username())
	if pw, ok := u.User.Password(); ok && pw != "" {
		password = password + ":" + pw
	}
	q := u.Query()
	pub := map[string]any{
		"sni":      strings.TrimSpace(q.Get("sni")),
		"obfs":     strings.TrimSpace(q.Get("obfs")),
		"insecure": q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true"),
		"alpn":     strings.TrimSpace(q.Get("alpn")),
	}
	pruneEmptyStrings(pub)
	secrets := map[string]string{
		"password":      password,
		"obfs_password": strings.TrimSpace(q.Get("obfs-password")),
	}
	return ParsedNode{
		Name:              name,
		Protocol:          "hysteria2",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprint("hysteria2", host, port, pub),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(secrets),
	}, nil
}

func parseTrojanURI(raw string) (ParsedNode, error) {
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return ParsedNode{}, err
	}
	password := strings.TrimSpace(u.User.Username())
	if password == "" {
		return ParsedNode{}, fmt.Errorf("trojan URI missing password")
	}
	q := u.Query()
	pub := map[string]any{
		"sni":      strings.TrimSpace(firstNonEmpty(q.Get("sni"), q.Get("peer"))),
		"type":     strings.TrimSpace(firstNonEmpty(q.Get("type"), "tcp")),
		"path":     strings.TrimSpace(q.Get("path")),
		"host":     strings.TrimSpace(q.Get("host")),
		"insecure": q.Get("allowInsecure") == "1" || q.Get("insecure") == "1",
		"alpn":     strings.TrimSpace(q.Get("alpn")),
	}
	pruneEmptyStrings(pub)
	return ParsedNode{
		Name:              name,
		Protocol:          "trojan",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprint("trojan", host, port, pub),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"password": password}),
	}, nil
}

func stripURIScheme(raw string) string {
	if idx := strings.Index(raw, "://"); idx >= 0 {
		return raw[idx+3:]
	}
	return raw
}

func parseShadowsocksURI(raw string) (ParsedNode, error) {
	// Supports SIP002 ss://base64(method:password)@host:port#name and legacy ss://base64(method:password@host:port)#name
	rest := stripURIScheme(raw)
	name := ""
	if hashIdx := strings.IndexByte(rest, '#'); hashIdx >= 0 {
		name, _ = url.QueryUnescape(strings.TrimSpace(rest[hashIdx+1:]))
		rest = rest[:hashIdx]
	}
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		rest = rest[:qIdx]
	}
	var method, password, hostPort string
	if atIdx := strings.LastIndexByte(rest, '@'); atIdx >= 0 {
		userPart := rest[:atIdx]
		hostPort = rest[atIdx+1:]
		if dec, ok := tryDecodeBase64Text(userPart); ok && strings.Contains(dec, ":") {
			userPart = dec
		}
		kv := strings.SplitN(userPart, ":", 2)
		if len(kv) != 2 {
			return ParsedNode{}, fmt.Errorf("invalid shadowsocks credentials")
		}
		method, password = strings.TrimSpace(kv[0]), kv[1]
	} else {
		dec, ok := tryDecodeBase64Text(rest)
		if !ok {
			return ParsedNode{}, fmt.Errorf("invalid legacy shadowsocks base64")
		}
		at := strings.LastIndexByte(dec, '@')
		if at < 0 {
			return ParsedNode{}, fmt.Errorf("invalid legacy shadowsocks payload")
		}
		kv := strings.SplitN(dec[:at], ":", 2)
		if len(kv) != 2 {
			return ParsedNode{}, fmt.Errorf("invalid legacy shadowsocks credentials")
		}
		method, password = strings.TrimSpace(kv[0]), kv[1]
		hostPort = dec[at+1:]
	}
	u, err := url.Parse("ss://" + hostPort)
	if err != nil {
		return ParsedNode{}, fmt.Errorf("invalid shadowsocks host/port")
	}
	host := strings.TrimSpace(u.Hostname())
	port, err := strconv.Atoi(u.Port())
	if host == "" || err != nil || port <= 0 || port > 65535 {
		return ParsedNode{}, fmt.Errorf("invalid shadowsocks host/port")
	}
	if name == "" {
		name = fmt.Sprintf("SS-%s:%d", host, port)
	}
	pub := map[string]any{"method": method}
	return ParsedNode{
		Name:              name,
		Protocol:          "shadowsocks",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprint("shadowsocks", host, port, pub),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"password": password}),
	}, nil
}

func parseVMessURI(raw string) (ParsedNode, error) {
	b64 := strings.TrimSpace(stripURIScheme(raw))
	dec, ok := tryDecodeBase64Text(b64)
	if !ok {
		return ParsedNode{}, fmt.Errorf("invalid vmess base64 payload")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(dec), &m); err != nil {
		return ParsedNode{}, fmt.Errorf("invalid vmess JSON payload")
	}
	host := strings.TrimSpace(strFromAny(m["add"]))
	port := intFromAny(m["port"])
	uuidStr := strings.TrimSpace(strFromAny(m["id"]))
	if host == "" || port <= 0 || port > 65535 || uuidStr == "" {
		return ParsedNode{}, fmt.Errorf("vmess missing add/port/id")
	}
	name := strings.TrimSpace(strFromAny(m["ps"]))
	if name == "" {
		name = fmt.Sprintf("VMess-%s:%d", host, port)
	}
	pub := map[string]any{
		"security": strings.TrimSpace(firstNonEmpty(strFromAny(m["scy"]), "auto")),
		"type":     strings.TrimSpace(firstNonEmpty(strFromAny(m["net"]), "tcp")),
		"path":     strings.TrimSpace(strFromAny(m["path"])),
		"host":     strings.TrimSpace(strFromAny(m["host"])),
		"sni":      strings.TrimSpace(firstNonEmpty(strFromAny(m["sni"]), strFromAny(m["host"]))),
		"tls":      strings.EqualFold(strFromAny(m["tls"]), "tls"),
		"alterId":  intFromAny(m["aid"]),
	}
	pruneEmptyStrings(pub)
	return ParsedNode{
		Name:              name,
		Protocol:          "vmess",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprint("vmess", host, port, pub),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"uuid": uuidStr}),
	}, nil
}

func parseTUICURI(raw string) (ParsedNode, error) {
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return ParsedNode{}, err
	}
	uuidStr := strings.TrimSpace(u.User.Username())
	pw, _ := u.User.Password()
	q := u.Query()
	pub := map[string]any{
		"sni":                strings.TrimSpace(q.Get("sni")),
		"alpn":               strings.TrimSpace(q.Get("alpn")),
		"congestionControl":  strings.TrimSpace(firstNonEmpty(q.Get("congestion_control"), "bbr")),
		"udpRelayMode":       strings.TrimSpace(firstNonEmpty(q.Get("udp_relay_mode"), "native")),
		"insecure":           q.Get("allow_insecure") == "1" || q.Get("insecure") == "1",
	}
	pruneEmptyStrings(pub)
	return ParsedNode{
		Name:              name,
		Protocol:          "tuic",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprint("tuic", host, port, pub),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"uuid": uuidStr, "password": pw}),
	}, nil
}

func extractUserPassFromURL(u *url.URL) (string, string) {
	if u == nil || u.User == nil {
		return "", ""
	}
	username := strings.TrimSpace(u.User.Username())
	password, hasPw := u.User.Password()
	if !hasPw && username != "" && !strings.Contains(username, ":") {
		if dec, ok := tryDecodeBase64Text(username); ok && strings.Contains(dec, ":") {
			kv := strings.SplitN(dec, ":", 2)
			if len(kv) == 2 {
				return strings.TrimSpace(kv[0]), kv[1]
			}
		}
	}
	return username, password
}

func parseHTTPProxyURI(raw string) (ParsedNode, error) {
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return ParsedNode{}, err
	}
	username, password := extractUserPassFromURL(u)
	q := u.Query()
	pub := map[string]any{}
	if strings.EqualFold(u.Scheme, "https") || q.Get("tls") == "1" || strings.EqualFold(q.Get("tls"), "true") {
		pub["tls"] = true
	}
	if sni := strings.TrimSpace(q.Get("sni")); sni != "" {
		pub["sni"] = sni
	}
	if q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true") {
		pub["insecure"] = true
	}
	if p := strings.TrimSpace(u.Path); p != "" && p != "/" {
		pub["path"] = p
	}
	pruneEmptyStrings(pub)
	return ParsedNode{
		Name:              name,
		Protocol:          "http",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprintWithUser("http", host, port, pub, username),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"username": username, "password": password}),
	}, nil
}

func parseSOCKSProxyURI(raw string) (ParsedNode, error) {
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return ParsedNode{}, err
	}
	if strings.HasPrefix(name, "SOCKS5-") || strings.HasPrefix(name, "SOCKS5H-") {
		name = fmt.Sprintf("SOCKS5-%s:%d", host, port)
	}
	username, password := extractUserPassFromURL(u)
	q := u.Query()
	pub := map[string]any{
		"version": "5",
	}
	if q.Get("tls") == "1" || strings.EqualFold(q.Get("tls"), "true") {
		pub["tls"] = true
	}
	if q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true") {
		pub["insecure"] = true
	}
	pruneEmptyStrings(pub)
	return ParsedNode{
		Name:              name,
		Protocol:          "socks",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		StableFingerprint: computeStableFingerprintWithUser("socks", host, port, pub, username),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON(map[string]string{"username": username, "password": password}),
	}, nil
}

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
