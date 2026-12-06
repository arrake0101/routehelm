package subscription

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unsafe"
)

// --- 1. URI Parser ---

func parseURIList(text string) ([]ParsedNode, []string) {
	est := strings.Count(text, "\n") + 1
	if len(text) > 0 && text[len(text)-1] == '\n' && est > 1 {
		est--
	}
	nodes := make([]ParsedNode, 0, est)
	strArena := make([]byte, 0, est*60)
	boxArena := make([]string, 0, est+est/3)
	var fpScratch [256]byte
	var ssScratch [192]byte
	var warnings []string
	for rest := text; rest != ""; {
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
		idx := len(nodes)
		if idx < cap(nodes) {
			nodes = nodes[:idx+1]
		} else {
			nodes = append(nodes, ParsedNode{})
		}
		dst := &nodes[idx]
		multDone, err := parseSingleURIInto(dst, line, &strArena, &boxArena, &fpScratch, &ssScratch)
		if err != nil {
			*dst = ParsedNode{}
			nodes = nodes[:idx]
			warnings = append(warnings, err.Error())
			continue
		}
		if !multDone && dst.Multiplier == "" {
			dst.Multiplier = ExtractRateMultiplier(dst.Name)
		}
	}
	return nodes, warnings
}

func equalsFoldASCII(a, lowerB string) bool {
	if len(a) != len(lowerB) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerB[i] {
			return false
		}
	}
	return true
}

func parseSingleURI(raw string) (ParsedNode, error) {
	var pn ParsedNode
	_, err := parseSingleURIInto(&pn, raw, nil, nil, nil, nil)
	return pn, err
}

func parseSingleURIInto(dst *ParsedNode, raw string, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte, ssScratch *[192]byte) (bool, error) {
	if len(raw) >= 5 {
		switch raw[0] {
		case 'v':
			if len(raw) >= 8 && raw[:8] == "vless://" {
				return true, parseVLESSInto(dst, raw, 5, fpArena, boxArena, fpScratch)
			}
			if len(raw) >= 8 && raw[:8] == "vmess://" {
				pn, err := parseVMessURI(raw)
				if err == nil {
					*dst = pn
				}
				return false, err
			}
		case 't':
			if len(raw) >= 9 && raw[:9] == "trojan://" {
				return true, parseTrojanInto(dst, raw, 6, fpArena, boxArena, fpScratch)
			}
			if len(raw) >= 7 && raw[:7] == "tuic://" {
				pn, err := parseTUICURI(raw)
				if err == nil {
					*dst = pn
				}
				return false, err
			}
		case 'h':
			if len(raw) >= 12 && raw[:12] == "hysteria2://" {
				return true, parseHysteria2Into(dst, raw, 9, fpArena, boxArena, fpScratch)
			}
			if len(raw) >= 6 && raw[:6] == "hy2://" {
				return true, parseHysteria2Into(dst, raw, 3, fpArena, boxArena, fpScratch)
			}
			if len(raw) >= 7 && (raw[:7] == "http://" || (len(raw) >= 8 && raw[:8] == "https://")) {
				pn, err := parseHTTPProxyURI(raw)
				if err == nil {
					*dst = pn
				}
				return false, err
			}
		case 's':
			if raw[:5] == "ss://" {
				return true, parseShadowsocksInto(dst, raw, 2, fpArena, boxArena, fpScratch, ssScratch)
			}
			if (len(raw) >= 8 && raw[:8] == "socks://") || (len(raw) >= 9 && raw[:9] == "socks5://") || (len(raw) >= 10 && raw[:10] == "socks5h://") {
				pn, err := parseSOCKSProxyURI(raw)
				if err == nil {
					*dst = pn
				}
				return false, err
			}
		case 'a':
			if len(raw) >= 9 && raw[:9] == "anytls://" {
				return true, parseAnyTLSInto(dst, raw, 6, fpArena, boxArena, fpScratch)
			}
		}
	}
	idx := strings.Index(raw, "://")
	if idx <= 0 {
		return false, fmt.Errorf("skip non-URI line")
	}
	sc := trimSpaceFast(raw[:idx])
	switch len(sc) {
	case 2:
		if equalsFoldASCII(sc, "ss") {
			return true, parseShadowsocksInto(dst, raw, idx, fpArena, boxArena, fpScratch, ssScratch)
		}
	case 3:
		if equalsFoldASCII(sc, "hy2") {
			return true, parseHysteria2Into(dst, raw, idx, fpArena, boxArena, fpScratch)
		}
	case 4:
		if equalsFoldASCII(sc, "tuic") {
			pn, err := parseTUICURI(raw)
			if err == nil {
				*dst = pn
			}
			return false, err
		}
		if equalsFoldASCII(sc, "http") {
			pn, err := parseHTTPProxyURI(raw)
			if err == nil {
				*dst = pn
			}
			return false, err
		}
	case 5:
		if equalsFoldASCII(sc, "vless") {
			return true, parseVLESSInto(dst, raw, idx, fpArena, boxArena, fpScratch)
		}
		if equalsFoldASCII(sc, "vmess") {
			pn, err := parseVMessURI(raw)
			if err == nil {
				*dst = pn
			}
			return false, err
		}
		if equalsFoldASCII(sc, "https") {
			pn, err := parseHTTPProxyURI(raw)
			if err == nil {
				*dst = pn
			}
			return false, err
		}
		if equalsFoldASCII(sc, "socks") {
			pn, err := parseSOCKSProxyURI(raw)
			if err == nil {
				*dst = pn
			}
			return false, err
		}
	case 6:
		if equalsFoldASCII(sc, "trojan") {
			return true, parseTrojanInto(dst, raw, idx, fpArena, boxArena, fpScratch)
		}
		if equalsFoldASCII(sc, "anytls") {
			return true, parseAnyTLSInto(dst, raw, idx, fpArena, boxArena, fpScratch)
		}
		if equalsFoldASCII(sc, "socks5") {
			pn, err := parseSOCKSProxyURI(raw)
			if err == nil {
				*dst = pn
			}
			return false, err
		}
	case 7:
		if equalsFoldASCII(sc, "socks5h") {
			pn, err := parseSOCKSProxyURI(raw)
			if err == nil {
				*dst = pn
			}
			return false, err
		}
	case 9:
		if equalsFoldASCII(sc, "hysteria2") {
			return true, parseHysteria2Into(dst, raw, idx, fpArena, boxArena, fpScratch)
		}
	}
	return false, fmt.Errorf("unsupported URI scheme %q", strings.ToLower(sc))
}

const (
	uFlagUserSafe       uint8 = 1 << 0
	uFlagUserInfo       uint8 = 1 << 1
	uFlagLowerHost      uint8 = 1 << 2
	uFlagHost           uint8 = 1 << 3
	uFlagFragPlain      uint8 = 1 << 4
	uFlagFragASCIIPlain uint8 = 1 << 5
	uFlagRegionDelim    uint8 = 1 << 6
)

var uriFlags = func() [256]uint8 {
	var t [256]uint8
	for c := 'a'; c <= 'z'; c++ {
		t[c] |= uFlagUserSafe | uFlagUserInfo | uFlagLowerHost | uFlagHost
	}
	for c := 'A'; c <= 'Z'; c++ {
		t[c] |= uFlagUserSafe | uFlagUserInfo | uFlagHost
	}
	for c := '0'; c <= '9'; c++ {
		t[c] |= uFlagUserSafe | uFlagUserInfo | uFlagLowerHost | uFlagHost
	}
	t['.'] |= uFlagLowerHost | uFlagHost
	t['-'] |= uFlagLowerHost | uFlagHost | uFlagRegionDelim
	t['_'] |= uFlagLowerHost | uFlagHost | uFlagRegionDelim
	t[' '] |= uFlagRegionDelim
	t['['] |= uFlagRegionDelim
	for _, c := range []byte("-._~!$'()*+,;=") {
		t[c] |= uFlagUserSafe | uFlagUserInfo
	}
	t[':'] |= uFlagUserInfo
	t['&'] |= uFlagUserInfo
	for c := 0x20; c < 256; c++ {
		if c == 0x7f || c == '%' || c == '+' {
			continue
		}
		t[c] |= uFlagFragPlain
		if c < 0x7f {
			t[c] |= uFlagFragASCIIPlain
		}
	}
	return t
}()

var qClass = func() [256]uint8 {
	var t [256]uint8
	for i := 0; i < 256; i++ {
		t[i] = 4
	}
	for c := 0x21; c <= 0x7e; c++ {
		t[c] = 0
	}
	for c := 'A'; c <= 'Z'; c++ {
		t[c] = 3
	}
	t['&'] = 1
	t['#'] = 1
	t['='] = 2
	t['%'] = 4
	t['+'] = 4
	t[';'] = 4
	return t
}()

type efaceHeader struct {
	typ  unsafe.Pointer
	data unsafe.Pointer
}

var efaceStringType = (*efaceHeader)(unsafe.Pointer(&anyValTCP)).typ

func boxStringArena(s string, arena *[]string) any {
	if arena != nil && len(*arena) < cap(*arena) {
		i := len(*arena)
		sl := (*arena)[:i+1]
		sl[i] = s
		*arena = sl
		h := efaceHeader{typ: efaceStringType, data: unsafe.Pointer(&sl[i])}
		return *(*any)(unsafe.Pointer(&h))
	}
	return s
}

var (
	anyValTCP            any = "tcp"
	anyValWS             any = "ws"
	anyValGRPC           any = "grpc"
	anyValHTTP           any = "http"
	anyValH2             any = "h2"
	anyValHTTP11         any = "http/1.1"
	anyValH2HTTP11       any = "h2,http/1.1"
	anyValH3             any = "h3"
	anyValReality        any = "reality"
	anyValTLS            any = "tls"
	anyValNone           any = "none"
	anyValAuto           any = "auto"
	anyValChrome         any = "chrome"
	anyValFirefox        any = "firefox"
	anyValSafari         any = "safari"
	anyValIOS            any = "ios"
	anyValAndroid        any = "android"
	anyValEdge           any = "edge"
	anyValRandom         any = "random"
	anyValRandomized     any = "randomized"
	anyValVision         any = "xtls-rprx-vision"
	anyValSalamander     any = "salamander"
	anyValSS2022AES128   any = "2022-blake3-aes-128-gcm"
	anyValSS2022AES256   any = "2022-blake3-aes-256-gcm"
	anyValSS2022Chacha20 any = "2022-blake3-chacha20-poly1305"
	anyValSSAES128GCM    any = "aes-128-gcm"
	anyValSSAES256GCM    any = "aes-256-gcm"
	anyValSSChacha20IETF any = "chacha20-ietf-poly1305"
)

func internPubStringArena(s string, boxArena *[]string) any {
	switch s {
	case "tcp":
		return anyValTCP
	case "ws":
		return anyValWS
	case "grpc":
		return anyValGRPC
	case "http":
		return anyValHTTP
	case "h2":
		return anyValH2
	case "http/1.1":
		return anyValHTTP11
	case "h2,http/1.1":
		return anyValH2HTTP11
	case "h3":
		return anyValH3
	case "reality":
		return anyValReality
	case "tls":
		return anyValTLS
	case "none":
		return anyValNone
	case "auto":
		return anyValAuto
	case "chrome":
		return anyValChrome
	case "firefox":
		return anyValFirefox
	case "safari":
		return anyValSafari
	case "ios":
		return anyValIOS
	case "android":
		return anyValAndroid
	case "edge":
		return anyValEdge
	case "random":
		return anyValRandom
	case "randomized":
		return anyValRandomized
	case "xtls-rprx-vision":
		return anyValVision
	case "salamander":
		return anyValSalamander
	default:
		return boxStringArena(s, boxArena)
	}
}

func internSSMethodArena(b []byte, boxArena *[]string) (string, any, bool) {
	s := unsafe.String(unsafe.SliceData(b), len(b))
	switch s {
	case "2022-blake3-aes-128-gcm":
		return "2022-blake3-aes-128-gcm", anyValSS2022AES128, true
	case "2022-blake3-aes-256-gcm":
		return "2022-blake3-aes-256-gcm", anyValSS2022AES256, true
	case "2022-blake3-chacha20-poly1305":
		return "2022-blake3-chacha20-poly1305", anyValSS2022Chacha20, true
	case "aes-128-gcm":
		return "aes-128-gcm", anyValSSAES128GCM, true
	case "aes-256-gcm":
		return "aes-256-gcm", anyValSSAES256GCM, true
	case "chacha20-ietf-poly1305":
		return "chacha20-ietf-poly1305", anyValSSChacha20IETF, true
	case "none":
		return "none", anyValNone, true
	default:
		copied := string(b)
		return copied, boxStringArena(copied, boxArena), false
	}
}

type parsedFastHead struct {
	user      string
	pass      string
	host      string
	port      int
	hasPass   bool
	userSafe  bool
	hostLower bool
}

func splitFastHostPort(hostPort string) (string, int, bool, bool) {
	colon := strings.LastIndexByte(hostPort, ':')
	if colon <= 0 || colon == len(hostPort)-1 {
		return "", 0, false, false
	}
	host := hostPort[:colon]
	hostLower := true
	i := 0
	for i < len(host) && uriFlags[host[i]]&uFlagLowerHost != 0 {
		i++
	}
	if i < len(host) {
		hostLower = false
		for ; i < len(host); i++ {
			if uriFlags[host[i]]&uFlagHost == 0 {
				return "", 0, false, false
			}
		}
	}
	portStr := hostPort[colon+1:]
	if len(portStr) == 0 || len(portStr) > 5 {
		return "", 0, false, false
	}
	port := 0
	for j := 0; j < len(portStr); j++ {
		c := portStr[j]
		if c < '0' || c > '9' {
			return "", 0, false, false
		}
		port = port*10 + int(c-'0')
	}
	if port <= 0 || port > 65535 {
		return "", 0, false, false
	}
	return host, port, hostLower, true
}

func parseFastURIHead(raw string, sep int, h *parsedFastHead) (int, bool) {
	if sep < 0 {
		sep = strings.Index(raw, "://")
		if sep <= 0 {
			return 0, false
		}
		for i := 0; i < sep; i++ {
			if raw[i] < 0x20 || raw[i] == 0x7f {
				return 0, false
			}
		}
	}
	base := sep + 3
	s := raw[base:]
	n := len(s)
	tbl := &uriFlags
	i := 0
	firstColon := -1
	for i+4 <= n {
		_ = s[i+3]
		if (tbl[s[i]]&tbl[s[i+1]]&tbl[s[i+2]]&tbl[s[i+3]])&uFlagUserSafe == 0 {
			break
		}
		i += 4
	}
	for i < n && tbl[s[i]]&uFlagUserSafe != 0 {
		i++
	}
	userSafe := true
	if i < n && s[i] != '@' {
		userSafe = false
		if s[i] == ':' {
			firstColon = i
			i++
			for i < n && tbl[s[i]]&uFlagUserInfo != 0 {
				i++
			}
		} else if tbl[s[i]]&uFlagUserInfo != 0 {
			for i < n && tbl[s[i]]&uFlagUserInfo != 0 {
				if s[i] == ':' && firstColon < 0 {
					firstColon = i
				}
				i++
			}
		}
	}
	if i < n && s[i] == '@' {
		if firstColon >= 0 {
			h.user = s[:firstColon]
			h.pass = s[firstColon+1 : i]
			h.hasPass = true
			h.userSafe = false
		} else {
			h.user = s[:i]
			h.hasPass = false
			h.userSafe = userSafe && i > 0
		}
		i++
		hostStart := i
		for i+4 <= n {
			_ = s[i+3]
			if (tbl[s[i]]&tbl[s[i+1]]&tbl[s[i+2]]&tbl[s[i+3]])&uFlagLowerHost == 0 {
				break
			}
			i += 4
		}
		for i < n && tbl[s[i]]&uFlagLowerHost != 0 {
			i++
		}
		hostLower := true
		if i < n && s[i] != ':' {
			hostLower = false
			for i < n && tbl[s[i]]&uFlagHost != 0 {
				i++
			}
		}
		if i == hostStart || i >= n || s[i] != ':' {
			return 0, false
		}
		h.host = s[hostStart:i]
		h.hostLower = hostLower
		i++
		portStart := i
		port := 0
		for i < n && s[i] >= '0' && s[i] <= '9' {
			port = port*10 + int(s[i]-'0')
			i++
		}
		if i == portStart || i-portStart > 5 || port <= 0 || port > 65535 {
			return 0, false
		}
		h.port = port
		if i < n && s[i] != '/' && s[i] != '?' && s[i] != '#' {
			return 0, false
		}
	} else {
		if i < n && s[i] != '/' && s[i] != '?' && s[i] != '#' {
			return 0, false
		}
		host, port, hostLower, ok := splitFastHostPort(s[:i])
		if !ok {
			return 0, false
		}
		h.user = ""
		h.pass = ""
		h.hasPass = false
		h.userSafe = false
		h.host = host
		h.hostLower = hostLower
		h.port = port
	}
	if i < n && s[i] == '/' {
		i++
		for i < n {
			c := s[i]
			if c < 0x20 || c == 0x7f || c == '%' {
				return 0, false
			}
			if c == '?' || c == '#' {
				break
			}
			i++
		}
	}
	return base + i, true
}

func parseFastFragRegionMult(dst *ParsedNode, raw string, i int, scheme, host string, port int) bool {
	if i < len(raw) && raw[i] == '#' {
		frag := raw[i+1:]
		n := len(frag)
		if n >= 3 && frag[0] > ' ' && frag[0] < 0x80 && frag[n-1] > ' ' && frag[n-1] < 0x80 {
			var mask uint32
			bestTag := len(regionRules)
			hasX := false
			plainASCII := true
			tbl := &uriFlags
			for j := 0; j < n; j++ {
				c := frag[j]
				f := tbl[c]
				if f&uFlagFragASCIIPlain == 0 {
					plainASCII = false
					break
				}
				if u := (c | 0x20) - 'a'; u < 26 {
					mask |= 1 << u
					if u == 'x'-'a' {
						hasX = true
					}
				} else if f&uFlagRegionDelim != 0 {
					switch c {
					case '-':
						mask |= 1 << 27
						if bestTag != 0 && j >= 2 {
							idx := regionTagCodeIdx(frag[j-2], frag[j-1])
							if idx == 13 {
								idx = 6
							}
							if idx < bestTag {
								bestTag = idx
							}
						}
					case ' ':
						mask |= 1 << 26
						if bestTag != 0 && j+2 < n {
							if idx := regionTagCodeIdx(frag[j+1], frag[j+2]); idx < bestTag {
								bestTag = idx
							}
						}
					case '_':
						mask |= 1 << 28
						if bestTag != 0 && j >= 2 {
							idx := regionTagCodeIdx(frag[j-2], frag[j-1])
							if idx <= 5 && idx < bestTag {
								bestTag = idx
							}
						}
					case '[':
						mask |= 1 << 29
						if bestTag != 0 && j+3 < n && frag[j+3] == ']' {
							idx := regionTagCodeIdx(frag[j+1], frag[j+2])
							if idx == 13 {
								idx = 6
							}
							if idx < bestTag {
								bestTag = idx
							}
						}
					}
				}
			}
			if plainASCII {
				dst.Name = frag
				dst.Region = resolveASCIIRegion(frag, mask, bestTag)
				if hasX {
					dst.Multiplier = extractRateMultiplierSlow(frag)
				}
				return true
			}
		}
	}
	name, ok := parseSlowFragmentOrDefault(raw, i, scheme, host, port)
	if !ok {
		return false
	}
	dst.Name = name
	dst.Region = inferRegion(name)
	dst.Multiplier = ExtractRateMultiplier(name)
	return true
}

func parseSlowFragmentOrDefault(raw string, i int, scheme, host string, port int) (string, bool) {
	n := len(raw)
	name := ""
	if i < n && raw[i] == '#' {
		fStart := i + 1
		rawFrag := raw[fStart:n]
		j := 0
		for j < len(rawFrag) && uriFlags[rawFrag[j]]&uFlagFragPlain != 0 {
			j++
		}
		if j == len(rawFrag) {
			if len(rawFrag) > 0 {
				name = trimSpaceFast(rawFrag)
			}
		} else {
			var ok bool
			name, ok = parseSlowFragment(rawFrag)
			if !ok {
				return "", false
			}
		}
	}
	if name == "" {
		name = formatDefaultURIName(scheme, host, port)
	}
	return name, true
}

func parseSlowFragment(rawFrag string) (string, bool) {
	hasPct := false
	for i := 0; i < len(rawFrag); i++ {
		c := rawFrag[i]
		if c < 0x20 || c == 0x7f {
			return "", false
		}
		if c == '%' {
			hasPct = true
		}
	}
	frag := rawFrag
	if hasPct {
		u1, err := url.PathUnescape(rawFrag)
		if err != nil {
			return "", false
		}
		frag = u1
	}
	frag = trimSpaceFast(frag)
	name, _ := url.QueryUnescape(frag)
	return name, true
}

func formatDefaultURIName(scheme, host string, port int) string {
	var buf [96]byte
	need := len(scheme) + 1 + len(host) + 6
	var b []byte
	if need <= len(buf) {
		b = buf[:0]
	} else {
		b = make([]byte, 0, need)
	}
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		b = append(b, c)
	}
	b = append(b, '-')
	b = append(b, host...)
	b = append(b, ':')
	b = strconv.AppendInt(b, int64(port), 10)
	return string(b)
}

func needsQueryUnescape(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '%' || s[i] == '+' {
			return true
		}
	}
	return false
}

func nextQueryParam(rest string, plain bool) (k, v, next string, ok bool) {
	for rest != "" {
		var seg string
		if amp := strings.IndexByte(rest, '&'); amp >= 0 {
			seg = rest[:amp]
			rest = rest[amp+1:]
		} else {
			seg = rest
			rest = ""
		}
		if seg == "" {
			continue
		}
		if !plain && strings.IndexByte(seg, ';') >= 0 {
			continue
		}
		if eq := strings.IndexByte(seg, '='); eq >= 0 {
			k = seg[:eq]
			v = seg[eq+1:]
		} else {
			k = seg
			v = ""
		}
		if !plain {
			if needsQueryUnescape(k) {
				var err error
				k, err = url.QueryUnescape(k)
				if err != nil {
					continue
				}
			}
			if needsQueryUnescape(v) {
				var err error
				v, err = url.QueryUnescape(v)
				if err != nil {
					continue
				}
			}
		}
		return k, v, rest, true
	}
	return "", "", "", false
}

func parseCommonURL(raw string) (*url.URL, string, int, string, error) {
	u, err := url.Parse(raw)
	if err != nil {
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
	var pn ParsedNode
	err := parseVLESSInto(&pn, raw, -1, nil, nil, nil)
	return pn, err
}

func parseVLESSInto(dst *ParsedNode, raw string, sep int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) error {
	var h parsedFastHead
	if tail, ok := parseFastURIHead(raw, sep, &h); ok && h.user != "" {
		if buildVLESSIntoFast(dst, &h, raw, sep, tail, fpArena, boxArena, fpScratch) {
			return nil
		}
	}
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return err
	}
	pn, err := buildVLESSNodeSlow(u.User.Username(), host, port, name, u.RawQuery, fpArena, boxArena)
	if err == nil {
		*dst = pn
	}
	return err
}

type vlessQueryFields struct {
	flow, security, sni, peer, fp, pbk             string
	shortID, netType, path, hostHdr, svcName, alpn string
}

//go:noinline
func scanVLESSQuery(q string, out *vlessQueryFields) (int, bool, bool) {
	tbl := &qClass
	var seen uint16
	queryLower := true
	qn := len(q)
	j := 0
	for j < qn && q[j] != '#' {
		kStart := j
		for j < qn && tbl[q[j]] == 0 {
			j++
		}
		if j < qn && q[j] != '=' && q[j] != '&' && q[j] != '#' {
			for j < qn {
				cls := tbl[q[j]]
				if cls == 1 || cls == 2 {
					break
				}
				if cls == 4 {
					return 0, false, false
				}
				if cls == 3 {
					queryLower = false
				}
				j++
			}
		}
		k := q[kStart:j]
		var v string
		if j < qn && q[j] == '=' {
			j++
			vStart := j
			for j < qn && tbl[q[j]] == 0 {
				j++
			}
			if j < qn && q[j] != '&' && q[j] != '#' {
				for j < qn {
					cls := tbl[q[j]]
					if cls == 1 {
						break
					}
					if cls == 4 {
						return 0, false, false
					}
					if cls == 3 {
						queryLower = false
					}
					j++
				}
			}
			v = q[vStart:j]
		}
		if j < qn && q[j] == '&' {
			j++
		}
		switch k {
		case "flow":
			if seen&(1<<0) == 0 {
				seen |= 1 << 0
				out.flow = v
			}
		case "security":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				out.security = v
			}
		case "sni":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				out.sni = v
			}
		case "peer":
			if seen&(1<<3) == 0 {
				seen |= 1 << 3
				out.peer = v
			}
		case "fp":
			if seen&(1<<4) == 0 {
				seen |= 1 << 4
				out.fp = v
			}
		case "pbk":
			if seen&(1<<5) == 0 {
				seen |= 1 << 5
				out.pbk = v
			}
		case "sid":
			if seen&(1<<6) == 0 {
				seen |= 1 << 6
				out.shortID = v
			}
		case "type":
			if seen&(1<<7) == 0 {
				seen |= 1 << 7
				out.netType = v
			}
		case "path":
			if seen&(1<<8) == 0 {
				seen |= 1 << 8
				out.path = v
			}
		case "host":
			if seen&(1<<9) == 0 {
				seen |= 1 << 9
				out.hostHdr = v
			}
		case "serviceName":
			if seen&(1<<10) == 0 {
				seen |= 1 << 10
				out.svcName = v
			}
		case "alpn":
			if seen&(1<<11) == 0 {
				seen |= 1 << 11
				out.alpn = v
			}
		}
	}
	return j, queryLower, true
}

func buildVLESSIntoFast(dst *ParsedNode, h *parsedFastHead, raw string, sep, i int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) bool {
	uuidStr := h.user
	if !h.userSafe {
		uuidStr = trimSpaceFast(uuidStr)
		if uuidStr == "" {
			return false
		}
	}
	var qf vlessQueryFields
	queryLower := true
	if i < len(raw) && raw[i] == '?' {
		j, ql, ok := scanVLESSQuery(raw[i+1:], &qf)
		if !ok {
			return false
		}
		queryLower = ql
		i = i + 1 + j
	}
	scheme := "vless"
	if sep > 0 {
		scheme = raw[:sep]
	}
	if !parseFastFragRegionMult(dst, raw, i, scheme, h.host, h.port) {
		return false
	}
	sni := qf.sni
	if sni == "" {
		sni = qf.peer
	}
	pub := make(map[string]any)
	if qf.netType == "" {
		pub["type"] = anyValTCP
	} else {
		pub["type"] = internPubStringArena(qf.netType, boxArena)
	}
	if qf.flow != "" {
		pub["flow"] = internPubStringArena(qf.flow, boxArena)
	}
	if qf.security != "" {
		pub["security"] = internPubStringArena(qf.security, boxArena)
	}
	if sni != "" {
		pub["sni"] = boxStringArena(sni, boxArena)
	}
	if qf.fp != "" {
		pub["fp"] = internPubStringArena(qf.fp, boxArena)
	}
	if qf.pbk != "" {
		pub["pbk"] = boxStringArena(qf.pbk, boxArena)
	}
	if qf.shortID != "" {
		pub["shortId"] = boxStringArena(qf.shortID, boxArena)
	}
	if qf.path != "" {
		pub["path"] = boxStringArena(qf.path, boxArena)
	}
	if qf.hostHdr != "" {
		pub["host"] = boxStringArena(qf.hostHdr, boxArena)
	}
	if qf.svcName != "" {
		pub["serviceName"] = boxStringArena(qf.svcName, boxArena)
	}
	if qf.alpn != "" {
		pub["alpn"] = internPubStringArena(qf.alpn, boxArena)
	}
	var secret string
	if h.userSafe {
		secret = buildSecretJSON1UUIDVerifiedArena(uuidStr, fpArena)
	} else {
		secret = buildSecretJSON1Arena("uuid", uuidStr, fpArena)
	}
	dst.Protocol = "vless"
	dst.Server = h.host
	dst.Port = h.port
	if qf.path == "" && qf.svcName == "" {
		dst.StableFingerprint = computeFPVLESS(h.host, sni, qf.shortID, h.port, fpArena, fpScratch, h.hostLower && queryLower)
	} else {
		dst.StableFingerprint = computeStableFingerprintFast("vless|", h.host, h.port, sni, qf.path, qf.shortID, qf.svcName, "", fpArena, fpScratch, h.hostLower && queryLower)
	}
	dst.PublicConfig = pub
	dst.SecretPayload = secret
	return true
}

func buildVLESSNodeSlow(rawUser, host string, port int, name, rawQuery string, fpArena *[]byte, boxArena *[]string) (ParsedNode, error) {
	uuidStr := trimSpaceFast(rawUser)
	if uuidStr == "" {
		return ParsedNode{}, fmt.Errorf("vless URI missing uuid")
	}
	var (
		seen                                           uint16
		flow, security, sni, peer, fp, pbk             string
		shortID, netType, path, hostHdr, svcName, alpn string
	)
	for rest := rawQuery; rest != ""; {
		k, v, next, ok := nextQueryParam(rest, false)
		if !ok {
			break
		}
		rest = next
		switch k {
		case "flow":
			if seen&(1<<0) == 0 {
				seen |= 1 << 0
				flow = v
			}
		case "security":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				security = v
			}
		case "sni":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				sni = v
			}
		case "peer":
			if seen&(1<<3) == 0 {
				seen |= 1 << 3
				peer = v
			}
		case "fp":
			if seen&(1<<4) == 0 {
				seen |= 1 << 4
				fp = v
			}
		case "pbk":
			if seen&(1<<5) == 0 {
				seen |= 1 << 5
				pbk = v
			}
		case "sid":
			if seen&(1<<6) == 0 {
				seen |= 1 << 6
				shortID = v
			}
		case "type":
			if seen&(1<<7) == 0 {
				seen |= 1 << 7
				netType = v
			}
		case "path":
			if seen&(1<<8) == 0 {
				seen |= 1 << 8
				path = v
			}
		case "host":
			if seen&(1<<9) == 0 {
				seen |= 1 << 9
				hostHdr = v
			}
		case "serviceName":
			if seen&(1<<10) == 0 {
				seen |= 1 << 10
				svcName = v
			}
		case "alpn":
			if seen&(1<<11) == 0 {
				seen |= 1 << 11
				alpn = v
			}
		}
	}
	sniVal := trimSpaceFast(sni)
	if sniVal == "" && peer != "" {
		sniVal = trimSpaceFast(peer)
	}
	typeVal := trimSpaceFast(netType)
	if typeVal == "" {
		typeVal = "tcp"
	}
	pub := make(map[string]any)
	pub["type"] = internPubStringArena(typeVal, boxArena)
	if flow != "" {
		if flowVal := trimSpaceFast(flow); flowVal != "" {
			pub["flow"] = internPubStringArena(flowVal, boxArena)
		}
	}
	if security != "" {
		if secVal := trimSpaceFast(security); secVal != "" {
			pub["security"] = internPubStringArena(secVal, boxArena)
		}
	}
	if sniVal != "" {
		pub["sni"] = boxStringArena(sniVal, boxArena)
	}
	if fp != "" {
		if fpVal := trimSpaceFast(fp); fpVal != "" {
			pub["fp"] = internPubStringArena(fpVal, boxArena)
		}
	}
	if pbk != "" {
		if pbkVal := trimSpaceFast(pbk); pbkVal != "" {
			pub["pbk"] = boxStringArena(pbkVal, boxArena)
		}
	}
	sidVal := ""
	if shortID != "" {
		sidVal = trimSpaceFast(shortID)
		if sidVal != "" {
			pub["shortId"] = boxStringArena(sidVal, boxArena)
		}
	}
	pathVal := ""
	if path != "" {
		pathVal = trimSpaceFast(path)
		if pathVal != "" {
			pub["path"] = boxStringArena(pathVal, boxArena)
		}
	}
	if hostHdr != "" {
		if hostVal := trimSpaceFast(hostHdr); hostVal != "" {
			pub["host"] = boxStringArena(hostVal, boxArena)
		}
	}
	svcVal := ""
	if svcName != "" {
		svcVal = trimSpaceFast(svcName)
		if svcVal != "" {
			pub["serviceName"] = boxStringArena(svcVal, boxArena)
		}
	}
	if alpn != "" {
		if alpnVal := trimSpaceFast(alpn); alpnVal != "" {
			pub["alpn"] = internPubStringArena(alpnVal, boxArena)
		}
	}
	return ParsedNode{
		Name:              name,
		Protocol:          "vless",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		Multiplier:        ExtractRateMultiplier(name),
		StableFingerprint: computeStableFingerprintArena("vless", host, port, sniVal, pathVal, sidVal, svcVal, "", "", fpArena, true, false),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON1Arena("uuid", uuidStr, fpArena),
	}, nil
}

func parseAnyTLSURI(raw string) (ParsedNode, error) {
	var pn ParsedNode
	err := parseAnyTLSInto(&pn, raw, -1, nil, nil, nil)
	return pn, err
}

func parseAnyTLSInto(dst *ParsedNode, raw string, sep int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) error {
	var h parsedFastHead
	if tail, ok := parseFastURIHead(raw, sep, &h); ok && (h.user != "" || h.hasPass) {
		if buildAnyTLSIntoFast(dst, &h, raw, sep, tail, fpArena, boxArena, fpScratch) {
			return nil
		}
	}
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return err
	}
	pw, hasPw := u.User.Password()
	pn, err := buildAnyTLSNodeSlow(u.User.Username(), pw, hasPw, host, port, name, u.RawQuery, fpArena, boxArena)
	if err == nil {
		*dst = pn
	}
	return err
}

type anytlsQueryFields struct {
	sni, alpn, insecureStr string
}

//go:noinline
func scanAnyTLSQuery(q string, out *anytlsQueryFields) (int, bool, bool) {
	tbl := &qClass
	var seen uint8
	queryLower := true
	qn := len(q)
	j := 0
	for j < qn && q[j] != '#' {
		kStart := j
		for j < qn && tbl[q[j]] == 0 {
			j++
		}
		if j < qn && q[j] != '=' && q[j] != '&' && q[j] != '#' {
			for j < qn {
				cls := tbl[q[j]]
				if cls == 1 || cls == 2 {
					break
				}
				if cls == 4 {
					return 0, false, false
				}
				if cls == 3 {
					queryLower = false
				}
				j++
			}
		}
		k := q[kStart:j]
		var v string
		if j < qn && q[j] == '=' {
			j++
			vStart := j
			for j < qn && tbl[q[j]] == 0 {
				j++
			}
			if j < qn && q[j] != '&' && q[j] != '#' {
				for j < qn {
					cls := tbl[q[j]]
					if cls == 1 {
						break
					}
					if cls == 4 {
						return 0, false, false
					}
					if cls == 3 {
						queryLower = false
					}
					j++
				}
			}
			v = q[vStart:j]
		}
		if j < qn && q[j] == '&' {
			j++
		}
		switch k {
		case "sni":
			if seen&(1<<0) == 0 {
				seen |= 1 << 0
				out.sni = v
			}
		case "alpn":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				out.alpn = v
			}
		case "insecure":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				out.insecureStr = v
			}
		}
	}
	return j, queryLower, true
}

func buildAnyTLSIntoFast(dst *ParsedNode, h *parsedFastHead, raw string, sep, i int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) bool {
	password := h.user
	if !h.userSafe {
		password = trimSpaceFast(password)
	}
	if h.hasPass && h.pass != "" {
		password = h.pass
	}
	if password == "" {
		return false
	}
	var qf anytlsQueryFields
	queryLower := true
	if i < len(raw) && raw[i] == '?' {
		j, ql, ok := scanAnyTLSQuery(raw[i+1:], &qf)
		if !ok {
			return false
		}
		queryLower = ql
		i = i + 1 + j
	}
	scheme := "anytls"
	if sep > 0 {
		scheme = raw[:sep]
	}
	if !parseFastFragRegionMult(dst, raw, i, scheme, h.host, h.port) {
		return false
	}
	pub := make(map[string]any)
	pub["insecure"] = qf.insecureStr == "1" || equalsFoldASCII(qf.insecureStr, "true")
	if qf.sni != "" {
		pub["sni"] = boxStringArena(qf.sni, boxArena)
	}
	if qf.alpn != "" {
		pub["alpn"] = internPubStringArena(qf.alpn, boxArena)
	}
	var secret string
	if h.userSafe {
		secret = buildSecretJSON1PwdVerifiedArena(password, fpArena)
	} else {
		secret = buildSecretJSON1Arena("password", password, fpArena)
	}
	dst.Protocol = "anytls"
	dst.Server = h.host
	dst.Port = h.port
	dst.StableFingerprint = computeFP3(0, h.host, qf.sni, h.port, fpArena, fpScratch, h.hostLower && queryLower)
	dst.PublicConfig = pub
	dst.SecretPayload = secret
	return true
}

func buildAnyTLSNodeSlow(rawUser, rawPass string, hasPass bool, host string, port int, name, rawQuery string, fpArena *[]byte, boxArena *[]string) (ParsedNode, error) {
	password := trimSpaceFast(rawUser)
	if hasPass && rawPass != "" {
		password = rawPass
	}
	if password == "" {
		return ParsedNode{}, fmt.Errorf("anytls URI missing password")
	}
	var (
		seen                   uint8
		sni, alpn, insecureStr string
	)
	for rest := rawQuery; rest != ""; {
		k, v, next, ok := nextQueryParam(rest, false)
		if !ok {
			break
		}
		rest = next
		switch k {
		case "sni":
			if seen&(1<<0) == 0 {
				seen |= 1 << 0
				sni = v
			}
		case "alpn":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				alpn = v
			}
		case "insecure":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				insecureStr = v
			}
		}
	}
	sniVal := trimSpaceFast(sni)
	pub := make(map[string]any)
	pub["insecure"] = insecureStr == "1" || equalsFoldASCII(insecureStr, "true")
	if sniVal != "" {
		pub["sni"] = boxStringArena(sniVal, boxArena)
	}
	if alpn != "" {
		if alpnVal := trimSpaceFast(alpn); alpnVal != "" {
			pub["alpn"] = internPubStringArena(alpnVal, boxArena)
		}
	}
	return ParsedNode{
		Name:              name,
		Protocol:          "anytls",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		Multiplier:        ExtractRateMultiplier(name),
		StableFingerprint: computeStableFingerprintArena("anytls", host, port, sniVal, "", "", "", "", "", fpArena, true, false),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON1Arena("password", password, fpArena),
	}, nil
}
