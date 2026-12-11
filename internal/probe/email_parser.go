package probe

import (
	"errors"
	"fmt"
	"math"
	"net"

	"routehelm/internal/lazyre"
	"strconv"
	"strings"
	"time"
)

type ParsedHostEmail struct {
	Name        string   `json:"name"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Username    string   `json:"username"`
	Password    string   `json:"password,omitempty"`
	PrivateKey  string   `json:"privateKey,omitempty"`
	Passphrase  string   `json:"passphrase,omitempty"`
	Role        string   `json:"role"`
	Tags        []string `json:"tags"`
	Provider    string   `json:"provider"`
	Region      string   `json:"region"`
	ExpireDate  string   `json:"expireDate,omitempty"`
	MonthlyBwGB float64  `json:"monthlyBwGb"`
	NetworkMode string   `json:"networkMode"`
	PortRange   string   `json:"portRange"`
	InternalIP  string   `json:"internalIp"`
	Missing     []string `json:"missing,omitempty"`
	Valid       bool     `json:"valid"`
}

var (
	reUserAtHost           = lazyre.Regexp{Pattern: `\b([a-zA-Z0-9._-]+)@(\d{1,3}(?:\.\d{1,3}){3}|[a-zA-Z0-9.-]+\.[a-zA-Z]{2,})(?::(\d+))?\b`}
	reIPv4                 = lazyre.Regexp{Pattern: `\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})\b`}
	reBandwidth            = lazyre.Regexp{Pattern: `(?i)(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB)\b`}
	rePortRange            = lazyre.Regexp{Pattern: `\b(\d{2,5}\s*[-~:]\s*\d{2,5})\b`}
	reHostnameStr          = lazyre.Regexp{Pattern: `^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`}
	reYMDDate              = lazyre.Regexp{Pattern: `(\d{4})\s*[-/.年]\s*(\d{1,2})\s*[-/.月]\s*(\d{1,2})`}
	reDateTimeVal          = lazyre.Regexp{Pattern: `^\d{4}[-/.年]\d{1,2}[-/.月]\d{1,2}`}
	reVaultRefToken        = lazyre.Regexp{Pattern: `^(vault://[a-z0-9_-]+/[A-Za-z0-9._-]+|\{\{(?:SSH_PASSWORD|SSH_PRIVATE_KEY|SECRET_TOKEN)_[1-9][0-9]*\}\})`}
	reAirlockPrivKeyHolder = lazyre.Regexp{Pattern: `\{\{SSH_PRIVATE_KEY_[1-9][0-9]*\}\}`}
	reAirlockPassHolder    = lazyre.Regexp{Pattern: `\{\{SSH_PASSWORD_[1-9][0-9]*\}\}`}
	reInlineKeySplit       = lazyre.Regexp{Pattern: `(?:[ \t]{1,}|[，,;；][ \t]*)((?:root[ \t]*|ssh[ \t]*|内网[ \t]*|公网[ \t]*|登录[ \t]*|初始[ \t]*|默认[ \t]*)?(?:IPv4[ \t]*Address|IP[ \t]*Address|IP地址|IP|主机地址|主机|服务器地址|端口范围|可用端口|映射端口|转发端口|SSH[ \t]*Port|SSH端口|端口|Port|Username|User|用户名|登录账号|账号|用户|Root[ \t]*Password|SSH[ \t]*Password|Initial[ \t]*Password|Password|Passwd|Pass|Pwd|Private[ \t]*Key|SSH[ \t]*Private[ \t]*Key|密码|口令|密钥|私钥|到期时间|到期日期|到期|流量|月流量|带宽|地区|机房|节点|名称))[ \t]*[:：=][ \t]*`}
	reSSHPassFlag          = lazyre.Regexp{Pattern: `(?i)\bsshpass\s+-p\s*(?:"([^"]+)"|'([^']+)'|(\S+))`}
	reNaturalPass          = lazyre.Regexp{Pattern: `(?i)(?:(root)[ \t]*)?(?:密码|密碼|口令|password|passwd|pass)[ \t]*(?:[为為是][ \t]*[:：]?[ \t]*)(?:"([^"\r\n]+)"|'([^'\r\n]+)'|([^\s"'，。！？；：、“”‘’「」『』（）]+))`}
	reColonTuple           = lazyre.Regexp{Pattern: `\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})(?:[:/](\d{1,5}))?[:/](root|ubuntu|debian|alpine|centos|admin|ec2-user)[:/](vault://[a-z0-9_-]+/[A-Za-z0-9._-]+|\{\{(?:SSH_PASSWORD|SSH_PRIVATE_KEY|SECRET_TOKEN)_[1-9][0-9]*\}\}|[^\s，。；]{4,96})`}
	reSpaceTuple           = lazyre.Regexp{Pattern: `\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})(?:[:\s]+(\d{1,5}))?\s+(root|ubuntu|debian|alpine|centos|admin|ec2-user)\s+(vault://[a-z0-9_-]+/[A-Za-z0-9._-]+|\{\{(?:SSH_PASSWORD|SSH_PRIVATE_KEY|SECRET_TOKEN)_[1-9][0-9]*\}\}|[^\s，。；]{4,96})`}
)

type kvPair struct {
	key string
	val string
}

// CanonicalizeHost trims whitespace and normalizes IPv4/IPv6 addresses (stripping enclosing brackets
// from IPv6 literals and collapsing to net.IP.String() canonical form). Hostnames are returned trimmed.
func CanonicalizeHost(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	candidate := h
	if strings.HasPrefix(candidate, "[") && strings.HasSuffix(candidate, "]") && len(candidate) > 2 {
		candidate = candidate[1 : len(candidate)-1]
	}
	if ip := net.ParseIP(candidate); ip != nil {
		return ip.String()
	}
	return h
}

// ValidateHostOptionalFields validates optional host metadata fields on backend ingress.
func ValidateHostOptionalFields(expireDate string, monthlyBwGB float64) error {
	cleanExpire := strings.TrimSpace(expireDate)
	if cleanExpire != "" {
		if len(cleanExpire) != 10 {
			return fmt.Errorf("invalid expireDate %q: expected YYYY-MM-DD", expireDate)
		}
		if _, err := time.Parse("2006-01-02", cleanExpire); err != nil {
			return fmt.Errorf("invalid expireDate %q: expected valid calendar date YYYY-MM-DD", expireDate)
		}
	}
	if math.IsNaN(monthlyBwGB) || math.IsInf(monthlyBwGB, 0) || monthlyBwGB < 0 {
		return fmt.Errorf("invalid monthlyBwGb %v: must be >= 0", monthlyBwGB)
	}
	return nil
}

func ValidateHostTarget(host string, port int) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return errors.New("host address cannot be empty")
	}
	if strings.ContainsAny(h, " \t\r\n/\\@") {
		return fmt.Errorf("invalid host address %q", host)
	}
	// Reject malformed/unbalanced brackets before parsing IPv6 literals.
	hasOpen := strings.Contains(h, "[")
	hasClose := strings.Contains(h, "]")
	if hasOpen || hasClose {
		if !(strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") && strings.Count(h, "[") == 1 && strings.Count(h, "]") == 1) {
			return fmt.Errorf("invalid host address %q", host)
		}
		if ip := net.ParseIP(h[1 : len(h)-1]); ip == nil {
			return fmt.Errorf("invalid IPv6 host %q", host)
		}
	} else if ip := net.ParseIP(h); ip == nil {
		if !reHostnameStr.MatchString(h) {
			return fmt.Errorf("invalid hostname or IP %q", host)
		}
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("port %d out of range (1-65535)", port)
	}
	return nil
}

func ParseMerchantEmail(raw string) ParsedHostEmail {
	out := ParsedHostEmail{
		Port:        22,
		Role:        "direct",
		Tags:        []string{},
		NetworkMode: "public_ip",
	}
	text := strings.ReplaceAll(raw, "\r\n", "\n")

	if user, host, port, ok := extractSSHCommandFromText(text); ok {
		if user != "" {
			out.Username = user
		}
		if host != "" {
			out.Host = host
		}
		if port > 0 {
			out.Port = port
		}
	}

	if idx := strings.Index(text, "-----BEGIN "); idx >= 0 {
		if end := strings.Index(text[idx:], "PRIVATE KEY-----"); end > 0 {
			tail := text[idx+end:]
			if endLine := strings.Index(tail, "-----END "); endLine >= 0 {
				if finish := strings.Index(tail[endLine:], "\n"); finish > 0 {
					out.PrivateKey = strings.TrimSpace(text[idx : idx+end+endLine+finish])
				} else {
					out.PrivateKey = strings.TrimSpace(text[idx:])
				}
			}
		}
	}
	if out.PrivateKey == "" {
		if ph := reAirlockPrivKeyHolder.FindString(text); ph != "" {
			out.PrivateKey = ph
		}
	}

	pairs := extractKeyValPairs(text)
	for _, pair := range pairs {
		kl := normalizeKey(pair.key)
		v := strings.TrimSpace(pair.val)
		if v == "" {
			continue
		}
		switch canonicalKeyKind(kl) {
		case "ssh":
			if user, host, port, ok := extractSSHCommandLine(v); ok {
				if out.Username == "" && user != "" {
					out.Username = user
				}
				if out.Host == "" && host != "" {
					out.Host = host
				}
				if port > 0 && out.Port == 22 {
					out.Port = port
				}
			}
		case "host":
			if out.Host == "" {
				hostPart, portPart := splitHostPortLoose(v)
				out.Host = hostPart
				if portPart > 0 {
					out.Port = portPart
				}
			}
		case "port":
			if fields := strings.Fields(v); len(fields) > 0 {
				if p, err := strconv.Atoi(fields[0]); err == nil && p > 0 && p <= 65535 {
					out.Port = p
				}
			}
		case "username":
			if fields := strings.Fields(v); len(fields) > 0 {
				out.Username = strings.TrimRight(fields[0], "，,。;；")
			}
		case "password":
			if out.Username == "" && strings.HasPrefix(kl, "root") {
				out.Username = "root"
			}
			if cleaned := cleanPasswordValue(v); cleaned != "" {
				if strings.HasPrefix(cleaned, "{{SSH_PRIVATE_KEY_") {
					out.PrivateKey = cleaned
				} else {
					out.Password = cleaned
				}
			}
		case "private_key":
			if cleaned := cleanPasswordValue(v); cleaned != "" {
				out.PrivateKey = cleaned
			}
		case "passphrase":
			if cleaned := cleanPasswordValue(v); cleaned != "" {
				out.Passphrase = cleaned
			}
		case "name":
			out.Name = v
		case "provider":
			if out.Provider == "" {
				out.Provider = v
			}
			if out.Name == "" && !strings.Contains(kl, "provider") && !strings.Contains(kl, "vendor") &&
				kl != "商家" && kl != "服务商" && kl != "供应商" {
				out.Name = v
			}
		case "region":
			out.Region = v
		case "expire":
			if norm := NormalizeExpireDate(v); norm != "" {
				out.ExpireDate = norm
			}
		case "bandwidth":
			if bm := reBandwidth.FindStringSubmatch(v); len(bm) == 3 {
				if val, err := strconv.ParseFloat(bm[1], 64); err == nil {
					unit := strings.ToUpper(bm[2])
					if strings.HasPrefix(unit, "T") {
						val *= 1000
					}
					out.MonthlyBwGB = val
				}
			}
		case "tags":
			for _, t := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '，' || r == '/' }) {
				t = strings.TrimSpace(t)
				if t != "" {
					out.Tags = append(out.Tags, t)
				}
			}
			out.Role = inferRoleFromTags(out.Tags, v)
		case "port_range":
			if pm := rePortRange.FindStringSubmatch(v); len(pm) >= 2 {
				out.PortRange = strings.ReplaceAll(pm[1], " ", "")
				out.NetworkMode = "nat"
			}
		case "internal_ip":
			out.InternalIP = v
		}
	}

	// Fallback extraction for sshpass CLI, natural "密码是/口令是 ...", and bare VPS tuples ("IP 22 root pass").
	if out.Password == "" {
		if m := reSSHPassFlag.FindStringSubmatch(text); len(m) >= 4 {
			for _, g := range m[1:4] {
				if g != "" {
					out.Password = cleanPasswordValue(g)
					break
				}
			}
		}
	}
	if out.Password == "" {
		if m := reNaturalPass.FindStringSubmatch(text); len(m) >= 5 {
			if out.Username == "" && strings.EqualFold(m[1], "root") {
				out.Username = "root"
			}
			for _, g := range m[2:5] {
				if g != "" {
					out.Password = cleanPasswordValue(g)
					break
				}
			}
		}
	}
	if out.Host == "" || out.Username == "" || (out.Password == "" && out.PrivateKey == "") {
		applyTuple := func(m []string) {
			if len(m) < 5 {
				return
			}
			candPass := cleanPasswordValue(m[4])
			if candPass == "" || (!strings.HasPrefix(candPass, "vault://") && !strings.HasPrefix(candPass, "{{") && strings.ContainsAny(candPass, ":：=")) {
				return
			}
			if out.Host == "" {
				out.Host = m[1]
			}
			if m[2] != "" && out.Port == 22 {
				if p, err := strconv.Atoi(m[2]); err == nil && p > 0 && p <= 65535 {
					out.Port = p
				}
			}
			if out.Username == "" {
				out.Username = m[3]
			}
			if strings.HasPrefix(candPass, "{{SSH_PRIVATE_KEY_") {
				if out.PrivateKey == "" {
					out.PrivateKey = candPass
				}
			} else if out.Password == "" {
				out.Password = candPass
			}
		}
		if m := reColonTuple.FindStringSubmatch(text); len(m) >= 5 {
			applyTuple(m)
		} else if m := reSpaceTuple.FindStringSubmatch(text); len(m) >= 5 {
			applyTuple(m)
		}
	}
	if out.Password == "" && out.PrivateKey == "" {
		if ph := reAirlockPassHolder.FindString(text); ph != "" {
			out.Password = ph
		}
	}

	if out.Host == "" {
		if m := reIPv4.FindStringSubmatch(text); len(m) >= 2 {
			out.Host = m[1]
		}
	}
	if out.Host == "" {
		for _, line := range strings.Split(text, "\n") {
			seg := strings.TrimSpace(line)
			if seg == "" {
				continue
			}
			if k, _, ok := splitKeyVal(seg); ok && isMailHeaderKey(normalizeKey(k)) {
				continue
			}
			if m := reUserAtHost.FindStringSubmatch(seg); len(m) >= 3 {
				if out.Username == "" {
					out.Username = strings.TrimSpace(m[1])
				}
				out.Host = strings.TrimSpace(m[2])
				if len(m) >= 4 && m[3] != "" {
					if p, err := strconv.Atoi(m[3]); err == nil && p > 0 {
						out.Port = p
					}
				}
				break
			}
		}
	}
	if out.MonthlyBwGB == 0 {
		if bm := reBandwidth.FindStringSubmatch(text); len(bm) == 3 {
			if val, err := strconv.ParseFloat(bm[1], 64); err == nil {
				if strings.HasPrefix(strings.ToUpper(bm[2]), "T") {
					val *= 1000
				}
				out.MonthlyBwGB = val
			}
		}
	}
	if out.Name == "" && out.Host != "" {
		out.Name = out.Host
	}

	if out.Host == "" {
		out.Missing = append(out.Missing, "host")
	} else {
		out.Host = CanonicalizeHost(out.Host)
		if err := ValidateHostTarget(out.Host, out.Port); err != nil {
			out.Missing = append(out.Missing, "host_or_port")
		}
	}
	if out.Username == "" {
		out.Missing = append(out.Missing, "username")
	}
	if out.Password == "" && out.PrivateKey == "" {
		out.Missing = append(out.Missing, "credential")
	}
	out.Valid = len(out.Missing) == 0
	return out
}

func extractSSHCommandFromText(text string) (user, host string, port int, ok bool) {
	for _, line := range strings.Split(text, "\n") {
		if u, h, p, found := extractSSHCommandLine(line); found {
			return u, h, p, true
		}
	}
	return "", "", 0, false
}

func extractSSHCommandLine(line string) (user, host string, port int, ok bool) {
	fields := strings.Fields(line)
	sshIdx := -1
	for i, f := range fields {
		if strings.EqualFold(f, "ssh") {
			sshIdx = i
			break
		}
	}
	if sshIdx < 0 || sshIdx+1 >= len(fields) {
		return "", "", 0, false
	}

	skipNextFlags := map[string]bool{
		"-b": true, "-c": true, "-D": true, "-E": true, "-e": true,
		"-F": true, "-I": true, "-i": true, "-J": true, "-L": true,
		"-m": true, "-O": true, "-o": true, "-Q": true, "-R": true,
		"-S": true, "-W": true, "-w": true,
	}

	var explicitUser string
	var target string
	for i := sshIdx + 1; i < len(fields); i++ {
		tok := fields[i]
		switch {
		case tok == "-p" && i+1 < len(fields):
			if p, err := strconv.Atoi(fields[i+1]); err == nil && p > 0 && p <= 65535 {
				port = p
			}
			i++
		case strings.HasPrefix(tok, "-p") && len(tok) > 2:
			if p, err := strconv.Atoi(tok[2:]); err == nil && p > 0 && p <= 65535 {
				port = p
			}
		case tok == "-l" && i+1 < len(fields):
			explicitUser = strings.TrimSpace(fields[i+1])
			i++
		case strings.HasPrefix(tok, "-l") && len(tok) > 2:
			explicitUser = strings.TrimSpace(tok[2:])
		case skipNextFlags[tok]:
			i++
		case strings.HasPrefix(tok, "-"):
			continue
		default:
			if target == "" {
				target = tok
			}
		}
	}

	if target == "" {
		return "", "", 0, false
	}
	target = strings.Trim(target, `"'`+"`")
	if at := strings.LastIndex(target, "@"); at > 0 && at+1 < len(target) {
		user = strings.TrimSpace(target[:at])
		h, p := splitHostPortLoose(target[at+1:])
		host = h
		if p > 0 && port == 0 {
			port = p
		}
	} else if explicitUser != "" {
		user = explicitUser
		h, p := splitHostPortLoose(target)
		host = h
		if p > 0 && port == 0 {
			port = p
		}
	} else {
		return "", "", 0, false
	}
	if host == "" {
		return "", "", 0, false
	}
	return user, host, port, true
}

func extractKeyValPairs(text string) []kvPair {
	lines := strings.Split(text, "\n")
	var out []kvPair
	inPEM := false

	for i := 0; i < len(lines); i++ {
		rawLine := lines[i]
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "-----BEGIN ") {
			inPEM = true
			continue
		}
		if inPEM {
			if strings.HasPrefix(trimmed, "-----END ") {
				inPEM = false
			}
			continue
		}

		// 1. Pipe-delimited multi-field line (e.g. "Plan: Tokyo KVM | Bandwidth: 1000GB/mo").
		// Only split on '|' when it actually carries structured key/value segments so passwords containing '|' stay intact.
		if strings.Contains(trimmed, "|") {
			parts := strings.Split(trimmed, "|")
			var pipePairs []kvPair
			for _, part := range parts {
				p := strings.TrimSpace(part)
				if p == "" {
					continue
				}
				if k, v, ok := splitKeyVal(p); ok {
					pipePairs = append(pipePairs, kvPair{key: k, val: v})
				}
			}
			if len(pipePairs) >= 2 || (len(pipePairs) == 1 && canonicalKeyKind(normalizeKey(pipePairs[0].key)) != "") {
				out = append(out, pipePairs...)
				continue
			}
		}

		// 2. Tab-separated table line (e.g. "IP\t45.207.153.189" or "到期时间\t2026-12-10 13:49:51").
		if strings.Contains(trimmed, "\t") {
			if tabPairs := parseTabLine(trimmed); len(tabPairs) > 0 {
				out = append(out, tabPairs...)
				continue
			}
		}

		// 2.5. Space/comma-separated inline multi-field line (e.g. "IP: 103.214.16.9  端口: 22  root 密码: Hk9#mP2$vL8q").
		if inlinePairs := parseInlineMultiFieldLine(trimmed); len(inlinePairs) >= 2 {
			out = append(out, inlinePairs...)
			continue
		}

		// 3. Single-line key: val / key：val / key=val.
		if k, v, ok := splitKeyVal(trimmed); ok {
			out = append(out, kvPair{key: k, val: v})
			continue
		}

		// 4. Two-line label/value layout: standalone known label on line i, value on the next non-empty line.
		label := trimTrailingKeySep(trimmed)
		if canonicalKeyKind(normalizeKey(label)) == "" {
			continue
		}
		// Look ahead for the immediately following non-empty line (allowing at most 1 blank line between label and value).
		nextIdx := -1
		for j := i + 1; j < len(lines) && j <= i+2; j++ {
			if strings.TrimSpace(lines[j]) != "" {
				nextIdx = j
				break
			}
		}
		if nextIdx < 0 {
			continue
		}
		nextTrimmed := strings.TrimSpace(lines[nextIdx])
		if isStandaloneKnownLabel(nextTrimmed) || isStructuredKnownLine(nextTrimmed) || strings.HasPrefix(nextTrimmed, "-----BEGIN ") {
			continue
		}
		out = append(out, kvPair{key: label, val: nextTrimmed})
		i = nextIdx
	}

	return out
}

func parseTabLine(line string) []kvPair {
	rawCells := strings.Split(line, "\t")
	cells := make([]string, 0, len(rawCells))
	for _, c := range rawCells {
		c = strings.TrimSpace(c)
		if c != "" {
			cells = append(cells, c)
		}
	}
	if len(cells) < 2 {
		return nil
	}

	// If every cell is itself a "Key: Value" pair (e.g. "IP: 1.2.3.4\tPort: 22"), parse each cell individually.
	allKV := true
	cellPairs := make([]kvPair, 0, len(cells))
	for _, c := range cells {
		k, v, ok := splitKeyValNoTab(c)
		if !ok {
			allKV = false
			break
		}
		cellPairs = append(cellPairs, kvPair{key: k, val: v})
	}
	if allKV {
		return cellPairs
	}

	if len(cells) == 2 {
		k := trimTrailingKeySep(cells[0])
		if k != "" && len(k) <= 40 {
			return []kvPair{{key: k, val: cells[1]}}
		}
		return nil
	}

	// Multi-column even table: "IP\t1.2.3.4\tPort\t22"
	if len(cells)%2 == 0 && canonicalKeyKind(normalizeKey(trimTrailingKeySep(cells[0]))) != "" {
		pairs := make([]kvPair, 0, len(cells)/2)
		for i := 0; i < len(cells); i += 2 {
			k := trimTrailingKeySep(cells[i])
			if k != "" && cells[i+1] != "" {
				pairs = append(pairs, kvPair{key: k, val: cells[i+1]})
			}
		}
		if len(pairs) > 0 {
			return pairs
		}
	}

	k := trimTrailingKeySep(cells[0])
	if canonicalKeyKind(normalizeKey(k)) != "" {
		return []kvPair{{key: k, val: strings.Join(cells[1:], " ")}}
	}
	return nil
}

func isStandaloneKnownLabel(line string) bool {
	if strings.Contains(line, "\t") {
		return false
	}
	label := trimTrailingKeySep(line)
	return label != "" && canonicalKeyKind(normalizeKey(label)) != ""
}

func isStructuredKnownLine(line string) bool {
	if strings.Contains(line, "\t") {
		if pairs := parseTabLine(line); len(pairs) > 0 && canonicalKeyKind(normalizeKey(pairs[0].key)) != "" {
			return true
		}
	}
	if k, _, ok := splitKeyValNoTab(line); ok {
		kl := normalizeKey(k)
		if canonicalKeyKind(kl) != "" || isMailHeaderKey(kl) {
			return true
		}
	}
	return false
}

func splitKeyVal(line string) (string, string, bool) {
	if idx := strings.IndexByte(line, '\t'); idx > 0 {
		k := trimTrailingKeySep(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		if k != "" && v != "" && len(k) <= 40 {
			return k, v, true
		}
	}
	return splitKeyValNoTab(line)
}

func splitKeyValNoTab(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || reDateTimeVal.MatchString(trimmed) {
		return "", "", false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "", "", false
	}
	if ip := net.ParseIP(strings.Trim(trimmed, "[]")); ip != nil {
		return "", "", false
	}

	bestIdx := -1
	bestSepLen := 0
	for _, sep := range []string{":", "：", "="} {
		idx := strings.Index(trimmed, sep)
		if idx > 0 && (bestIdx < 0 || idx < bestIdx) {
			bestIdx = idx
			bestSepLen = len(sep)
		}
	}
	if bestIdx <= 0 {
		return "", "", false
	}
	k := strings.TrimSpace(trimmed[:bestIdx])
	v := strings.TrimSpace(trimmed[bestIdx+bestSepLen:])
	if k != "" && v != "" && len(k) <= 40 {
		return k, v, true
	}
	return "", "", false
}

func trimTrailingKeySep(s string) string {
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), ":：="))
}

func normalizeKey(raw string) string {
	s := strings.ToLower(trimTrailingKeySep(raw))
	return strings.Join(strings.Fields(s), " ")
}

func canonicalKeyKind(kl string) string {
	switch {
	case matchesAnyKey(kl,
		"ssh", "ssh command", "ssh cmd", "ssh connect", "ssh connection",
		"ssh连接", "ssh 连接", "ssh命令", "ssh 命令", "连接命令",
	):
		return "ssh"
	case matchesAnyKey(kl,
		"ip", "ip address", "ipv4", "ipv4 address", "main ip", "primary ip", "public ip",
		"server ip", "vps ip", "host", "hostname", "address", "ip/host",
		"主机", "主机地址", "地址", "ip地址", "ip 地址", "主ip", "主 ip",
		"公网ip", "公网 ip", "公网地址", "服务器ip", "服务器 ip", "服务器地址",
		"连接地址", "登录地址",
	):
		return "host"
	case matchesAnyKey(kl,
		"port", "ssh port", "ssh_port", "端口", "ssh端口", "ssh 端口", "连接端口", "登录端口",
	):
		return "port"
	case matchesAnyKey(kl,
		"user", "username", "login", "login user", "login username", "account",
		"ssh user", "ssh username", "root user",
		"用户", "用户名", "登录用户", "登录名", "登录账号", "账号", "ssh用户", "ssh 用户名",
	):
		return "username"
	case matchesAnyKey(kl,
		"pass", "password", "passwd", "pwd",
		"root password", "root pass", "ssh password", "ssh pass",
		"initial password", "default password", "login password", "server password",
		"密码", "口令", "root密码", "root 密码", "ssh密码", "ssh 密码",
		"ssh登录密码", "ssh 登录密码", "初始密码", "默认密码", "登录密码", "系统密码", "主机密码",
	):
		return "password"
	case matchesAnyKey(kl, "private key", "ssh private key", "ssh key", "私钥", "ssh私钥", "ssh 私钥"):
		return "private_key"
	case matchesAnyKey(kl, "passphrase", "key passphrase", "私钥密码", "密码短语"):
		return "passphrase"
	case matchesAnyKey(kl, "name", "alias", "node", "label", "节点", "节点名称", "别名", "主机名", "实例名称", "名称"):
		return "name"
	case matchesAnyKey(kl, "plan", "package", "product", "provider", "vendor", "套餐", "商家", "服务商", "供应商", "产品"):
		return "provider"
	case matchesAnyKey(kl, "region", "location", "datacenter", "dc", "area", "地区", "区域", "机房", "数据中心", "位置"):
		return "region"
	case matchesAnyKey(kl,
		"expire", "expires", "expiry", "expire date", "expiry date",
		"expiration", "expiration date", "expired at", "expires at",
		"due date", "next due date", "renewal date", "valid until",
		"到期", "到期时间", "到期日期", "过期时间", "有效期", "有效期至", "续费日期", "下次到期",
	):
		return "expire"
	case matchesAnyKey(kl,
		"bandwidth", "traffic", "monthly traffic", "monthly bandwidth", "quota", "data transfer", "transfer",
		"月流量", "流量", "流量配额", "配额", "带宽",
	):
		return "bandwidth"
	case matchesAnyKey(kl, "tag", "tags", "role", "group", "标签", "分组", "用途", "角色"):
		return "tags"
	case matchesAnyKey(kl,
		"port range", "nat port", "nat ports", "nat port range", "nat_port_range",
		"端口范围", "内网端口范围", "nat端口", "nat 端口", "nat端口范围", "nat 端口范围", "可用端口", "映射端口", "转发端口",
	):
		return "port_range"
	case matchesAnyKey(kl, "internal ip", "private ip", "lan ip", "intranet ip", "内网ip", "内网 ip", "内网地址", "私有ip"):
		return "internal_ip"
	case matchesAnyKey(kl,
		"续费价格", "价格", "price", "renewal price", "billing cycle", "计费周期",
		"状态", "status", "cpu", "内存", "memory", "ram", "硬盘", "磁盘", "disk", "storage",
		"操作系统", "系统", "os", "ipv6", "ipv6地址", "ipv6 address", "子网掩码", "netmask", "网关", "gateway",
	):
		return "ignored_label"
	default:
		return ""
	}
}

func NormalizeExpireDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := reYMDDate.FindStringSubmatch(s); len(m) == 4 {
		y, err1 := strconv.Atoi(m[1])
		mo, err2 := strconv.Atoi(m[2])
		d, err3 := strconv.Atoi(m[3])
		if err1 == nil && err2 == nil && err3 == nil {
			cand := fmt.Sprintf("%04d-%02d-%02d", y, mo, d)
			if _, err := time.Parse("2006-01-02", cand); err == nil {
				return cand
			}
		}
	}
	for _, layout := range []string{
		"Jan 2, 2006",
		"January 2, 2006",
		"2 Jan 2006",
		"2 January 2006",
		"Jan 02 2006",
		time.RFC3339,
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

func matchesAnyKey(k string, cands ...string) bool {
	for _, c := range cands {
		if k == c {
			return true
		}
	}
	return false
}

func isMailHeaderKey(k string) bool {
	return matchesAnyKey(
		k,
		"from", "to", "cc", "bcc", "reply-to", "return-path", "sender",
		"support", "email", "e-mail", "mail", "contact", "billing",
		"发件人", "收件人", "邮箱", "客服", "客服邮箱", "联系邮箱",
	)
}

func splitHostPortLoose(v string) (string, int) {
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return "", 0
	}
	first := fields[0]
	if ip, _, err := net.ParseCIDR(first); err == nil {
		return ip.String(), 0
	}
	if h, p, err := net.SplitHostPort(first); err == nil {
		if pn, err := strconv.Atoi(p); err == nil {
			return h, pn
		}
		return h, 0
	}
	return first, 0
}

func parseInlineMultiFieldLine(line string) []kvPair {
	if strings.Contains(line, "\t") {
		return nil
	}
	firstK, _, ok := splitKeyValNoTab(line)
	if !ok || canonicalKeyKind(normalizeKey(firstK)) == "" {
		return nil
	}
	// Find subsequent known keys preceded by whitespace or comma/semicolon.
	padded := " " + line
	locs := reInlineKeySplit.FindAllStringSubmatchIndex(padded, -1)
	if len(locs) < 2 {
		return nil
	}
	var pairs []kvPair
	for idx, loc := range locs {
		keyStr := strings.TrimSpace(padded[loc[2]:loc[3]])
		if canonicalKeyKind(normalizeKey(keyStr)) == "" {
			continue
		}
		valStart := loc[1]
		valEnd := len(padded)
		if idx+1 < len(locs) {
			valEnd = locs[idx+1][0]
		}
		valStr := strings.TrimSpace(strings.TrimRight(padded[valStart:valEnd], "，,;；"))
		if valStr != "" {
			pairs = append(pairs, kvPair{key: keyStr, val: valStr})
		}
	}
	return pairs
}

func cleanPasswordValue(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if (strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`)) || (strings.HasPrefix(v, `'`) && strings.HasSuffix(v, `'`)) {
		if len(v) >= 2 {
			return v[1 : len(v)-1]
		}
	}
	if m := reVaultRefToken.FindStringSubmatch(v); len(m) >= 2 {
		return m[1]
	}
	// Stop at whitespace or CJK sentence delimiters (e.g. "Hk9#mP2$vL8q，卖家说之前装过协议").
	for i, r := range v {
		if r == ' ' || r == '\t' || strings.ContainsRune("，。！？；、“”‘’「」『』（）", r) {
			v = v[:i]
			break
		}
	}
	v = strings.TrimRight(v, ".,;")
	if strings.Trim(v, "*•") == "" {
		return ""
	}
	return v
}

func inferRoleFromTags(tags []string, raw string) string {
	all := strings.ToLower(strings.Join(tags, " ") + " " + raw)
	switch {
	case strings.Contains(all, "中转") || strings.Contains(all, "relay") || strings.Contains(all, "entry"):
		return "relay"
	case strings.Contains(all, "落地") || strings.Contains(all, "landing") || strings.Contains(all, "exit"):
		return "landing"
	case strings.Contains(all, "直连") || strings.Contains(all, "direct"):
		return "direct"
	case strings.Contains(all, "通用") || strings.Contains(all, "general") || strings.Contains(all, "nat"):
		return "general"
	default:
		return "direct"
	}
}
