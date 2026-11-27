package probe

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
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
	MonthlyBwGB float64  `json:"monthlyBwGb"`
	NetworkMode string   `json:"networkMode"`
	PortRange   string   `json:"portRange"`
	InternalIP  string   `json:"internalIp"`
	Missing     []string `json:"missing,omitempty"`
	Valid       bool     `json:"valid"`
}

var (
	reSSHCli      = regexp.MustCompile(`(?i)\bssh\s+(?:-[^\s]+\s+)*([a-zA-Z0-9._-]+)@([a-zA-Z0-9._:-]+)(?:\s+-p\s+(\d+))?`)
	reUserAtHost  = regexp.MustCompile(`\b([a-zA-Z0-9._-]+)@(\d{1,3}(?:\.\d{1,3}){3}|[a-zA-Z0-9.-]+\.[a-zA-Z]{2,})(?::(\d+))?\b`)
	reIPv4        = regexp.MustCompile(`\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})\b`)
	reBandwidth   = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(TB|TiB|GB|GiB)\b`)
	rePortRange   = regexp.MustCompile(`\b(\d{2,5}\s*[-~:]\s*\d{2,5})\b`)
	reHostnameStr = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)
)

func ValidateHostTarget(host string, port int) error {
	h := strings.TrimSpace(host)
	if h == "" {
		return errors.New("host address cannot be empty")
	}
	if strings.ContainsAny(h, " \t\r\n/\\@") {
		return fmt.Errorf("invalid host address %q", host)
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip == nil {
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

	if m := reSSHCli.FindStringSubmatch(text); len(m) >= 3 {
		out.Username = strings.TrimSpace(m[1])
		out.Host = strings.TrimSpace(m[2])
		if len(m) >= 4 && m[3] != "" {
			if p, err := strconv.Atoi(m[3]); err == nil && p > 0 {
				out.Port = p
			}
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

	// Split lines and also split pipe-delimited segments (e.g. "Plan: Tokyo KVM | Bandwidth: 1000GB/mo")
	var segments []string
	for _, line := range strings.Split(text, "\n") {
		for _, part := range strings.Split(line, "|") {
			p := strings.TrimSpace(part)
			if p != "" {
				segments = append(segments, p)
			}
		}
	}

	for _, seg := range segments {
		k, v, ok := splitKeyVal(seg)
		if !ok {
			continue
		}
		kl := strings.ToLower(k)
		switch {
		case matchesAnyKey(kl, "ip", "ip address", "server ip", "host", "hostname", "address", "主机", "地址", "ip地址", "服务器ip"):
			if out.Host == "" {
				hostPart, portPart := splitHostPortLoose(v)
				out.Host = hostPart
				if portPart > 0 {
					out.Port = portPart
				}
			}
		case matchesAnyKey(kl, "port", "ssh port", "端口", "ssh端口"):
			if p, err := strconv.Atoi(strings.Fields(v)[0]); err == nil {
				out.Port = p
			}
		case matchesAnyKey(kl, "user", "username", "login", "ssh user", "用户", "用户名", "登录用户"):
			out.Username = strings.Fields(v)[0]
		case matchesAnyKey(kl, "pass", "password", "passwd", "root password", "ssh password", "密码", "口令", "root密码"):
			out.Password = strings.TrimSpace(v)
		case matchesAnyKey(kl, "name", "alias", "node", "label", "节点", "别名", "主机名"):
			out.Name = strings.TrimSpace(v)
		case matchesAnyKey(kl, "plan", "package", "product", "provider", "vendor", "套餐", "商家", "服务商"):
			if out.Provider == "" {
				out.Provider = strings.TrimSpace(v)
			}
			if out.Name == "" && !strings.Contains(kl, "provider") && !strings.Contains(kl, "vendor") {
				out.Name = strings.TrimSpace(v)
			}
		case matchesAnyKey(kl, "region", "location", "datacenter", "dc", "地区", "机房"):
			out.Region = strings.TrimSpace(v)
		case matchesAnyKey(kl, "bandwidth", "traffic", "quota", "月流量", "流量", "配额"):
			if bm := reBandwidth.FindStringSubmatch(v); len(bm) == 3 {
				if val, err := strconv.ParseFloat(bm[1], 64); err == nil {
					unit := strings.ToUpper(bm[2])
					if strings.HasPrefix(unit, "T") {
						val *= 1000
					}
					out.MonthlyBwGB = val
				}
			}
		case matchesAnyKey(kl, "tag", "tags", "role", "group", "标签", "分组", "用途"):
			for _, t := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '，' || r == '/' }) {
				t = strings.TrimSpace(t)
				if t != "" {
					out.Tags = append(out.Tags, t)
				}
			}
			out.Role = inferRoleFromTags(out.Tags, v)
		case matchesAnyKey(kl, "port range", "nat port", "nat_port_range", "端口范围", "nat端口"):
			if pm := rePortRange.FindStringSubmatch(v); len(pm) >= 2 {
				out.PortRange = strings.ReplaceAll(pm[1], " ", "")
				out.NetworkMode = "nat"
			}
		case matchesAnyKey(kl, "internal ip", "private ip", "lan ip", "内网ip"):
			out.InternalIP = strings.TrimSpace(v)
		}
	}

	if out.Host == "" {
		if m := reIPv4.FindStringSubmatch(text); len(m) >= 2 {
			out.Host = m[1]
		}
	}
	if out.Host == "" {
		for _, seg := range segments {
			if k, _, ok := splitKeyVal(seg); ok && isMailHeaderKey(strings.ToLower(k)) {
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
	} else if err := ValidateHostTarget(out.Host, out.Port); err != nil {
		out.Missing = append(out.Missing, "host_or_port")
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

func splitKeyVal(line string) (string, string, bool) {
	for _, sep := range []string{":", "：", "="} {
		idx := strings.Index(line, sep)
		if idx > 0 {
			k := strings.TrimSpace(line[:idx])
			v := strings.TrimSpace(line[idx+len(sep):])
			if k != "" && v != "" && len(k) <= 32 {
				return k, v, true
			}
		}
	}
	return "", "", false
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
	first := strings.Fields(v)[0]
	if h, p, err := net.SplitHostPort(first); err == nil {
		if pn, err := strconv.Atoi(p); err == nil {
			return h, pn
		}
		return h, 0
	}
	return first, 0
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
