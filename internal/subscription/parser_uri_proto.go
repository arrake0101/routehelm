package subscription

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func parseHysteria2URI(raw string) (ParsedNode, error) {
	var pn ParsedNode
	err := parseHysteria2Into(&pn, raw, -1, nil, nil, nil)
	return pn, err
}

func parseHysteria2Into(dst *ParsedNode, raw string, sep int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) error {
	var h parsedFastHead
	if tail, ok := parseFastURIHead(raw, sep, &h); ok {
		if buildHysteria2IntoFast(dst, &h, raw, sep, tail, fpArena, boxArena, fpScratch) {
			return nil
		}
	}
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return err
	}
	pw, hasPw := u.User.Password()
	*dst = buildHysteria2NodeSlow(u.User.Username(), pw, hasPw, host, port, name, u.RawQuery, fpArena, boxArena)
	return nil
}

type hy2QueryFields struct {
	sni, obfs, insecureStr, alpn, obfsPwd string
}

//go:noinline
func scanHysteria2Query(q string, out *hy2QueryFields) (int, bool, bool) {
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
		case "obfs":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				out.obfs = v
			}
		case "insecure":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				out.insecureStr = v
			}
		case "alpn":
			if seen&(1<<3) == 0 {
				seen |= 1 << 3
				out.alpn = v
			}
		case "obfs-password":
			if seen&(1<<4) == 0 {
				seen |= 1 << 4
				out.obfsPwd = v
			}
		}
	}
	return j, queryLower, true
}

func buildHysteria2IntoFast(dst *ParsedNode, h *parsedFastHead, raw string, sep, i int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) bool {
	password := h.user
	if !h.userSafe {
		password = trimSpaceFast(password)
	}
	if h.hasPass && h.pass != "" {
		password = password + ":" + h.pass
	}
	var qf hy2QueryFields
	queryLower := true
	if i < len(raw) && raw[i] == '?' {
		j, ql, ok := scanHysteria2Query(raw[i+1:], &qf)
		if !ok {
			return false
		}
		queryLower = ql
		i = i + 1 + j
	}
	scheme := "hysteria2"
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
	if qf.obfs != "" {
		pub["obfs"] = internPubStringArena(qf.obfs, boxArena)
	}
	if qf.alpn != "" {
		pub["alpn"] = internPubStringArena(qf.alpn, boxArena)
	}
	var secretPayload string
	if qf.obfsPwd == "" {
		if h.userSafe {
			secretPayload = buildSecretJSON1PwdVerifiedArena(password, fpArena)
		} else {
			secretPayload = buildSecretJSON1Arena("password", password, fpArena)
		}
	} else {
		secretPayload = buildSecretJSON2("obfs_password", qf.obfsPwd, "password", password)
	}
	dst.Protocol = "hysteria2"
	dst.Server = h.host
	dst.Port = h.port
	dst.StableFingerprint = computeFP3(2, h.host, qf.sni, h.port, fpArena, fpScratch, h.hostLower && queryLower)
	dst.PublicConfig = pub
	dst.SecretPayload = secretPayload
	return true
}

func buildHysteria2NodeSlow(rawUser, rawPass string, hasPass bool, host string, port int, name, rawQuery string, fpArena *[]byte, boxArena *[]string) ParsedNode {
	password := trimSpaceFast(rawUser)
	if hasPass && rawPass != "" {
		password = password + ":" + rawPass
	}
	var (
		seen                                  uint8
		sni, obfs, insecureStr, alpn, obfsPwd string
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
		case "obfs":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				obfs = v
			}
		case "insecure":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				insecureStr = v
			}
		case "alpn":
			if seen&(1<<3) == 0 {
				seen |= 1 << 3
				alpn = v
			}
		case "obfs-password":
			if seen&(1<<4) == 0 {
				seen |= 1 << 4
				obfsPwd = v
			}
		}
	}
	sniVal := trimSpaceFast(sni)
	pub := make(map[string]any)
	pub["insecure"] = insecureStr == "1" || equalsFoldASCII(insecureStr, "true")
	if sniVal != "" {
		pub["sni"] = boxStringArena(sniVal, boxArena)
	}
	if obfs != "" {
		if obfsVal := trimSpaceFast(obfs); obfsVal != "" {
			pub["obfs"] = internPubStringArena(obfsVal, boxArena)
		}
	}
	if alpn != "" {
		if alpnVal := trimSpaceFast(alpn); alpnVal != "" {
			pub["alpn"] = internPubStringArena(alpnVal, boxArena)
		}
	}
	var secretPayload string
	if obfsPwd == "" {
		secretPayload = buildSecretJSON1Arena("password", password, fpArena)
	} else {
		secretPayload = buildSecretJSON2("obfs_password", trimSpaceFast(obfsPwd), "password", password)
	}
	return ParsedNode{
		Name:              name,
		Protocol:          "hysteria2",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		Multiplier:        ExtractRateMultiplier(name),
		StableFingerprint: computeStableFingerprintArena("hysteria2", host, port, sniVal, "", "", "", "", "", fpArena, true, false),
		PublicConfig:      pub,
		SecretPayload:     secretPayload,
	}
}

func parseTrojanURI(raw string) (ParsedNode, error) {
	var pn ParsedNode
	err := parseTrojanInto(&pn, raw, -1, nil, nil, nil)
	return pn, err
}

func parseTrojanInto(dst *ParsedNode, raw string, sep int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) error {
	var h parsedFastHead
	if tail, ok := parseFastURIHead(raw, sep, &h); ok && h.user != "" {
		if buildTrojanIntoFast(dst, &h, raw, sep, tail, fpArena, boxArena, fpScratch) {
			return nil
		}
	}
	u, host, port, name, err := parseCommonURL(raw)
	if err != nil {
		return err
	}
	pn, err := buildTrojanNodeSlow(u.User.Username(), host, port, name, u.RawQuery, fpArena, boxArena)
	if err == nil {
		*dst = pn
	}
	return err
}

type trojanQueryFields struct {
	sni, peer, netType, path, hostHdr, allowIns, insStr, alpn string
}

//go:noinline
func scanTrojanQuery(q string, out *trojanQueryFields) (int, bool, bool) {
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
		case "peer":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				out.peer = v
			}
		case "type":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				out.netType = v
			}
		case "path":
			if seen&(1<<3) == 0 {
				seen |= 1 << 3
				out.path = v
			}
		case "host":
			if seen&(1<<4) == 0 {
				seen |= 1 << 4
				out.hostHdr = v
			}
		case "allowInsecure":
			if seen&(1<<5) == 0 {
				seen |= 1 << 5
				out.allowIns = v
			}
		case "insecure":
			if seen&(1<<6) == 0 {
				seen |= 1 << 6
				out.insStr = v
			}
		case "alpn":
			if seen&(1<<7) == 0 {
				seen |= 1 << 7
				out.alpn = v
			}
		}
	}
	return j, queryLower, true
}

func buildTrojanIntoFast(dst *ParsedNode, h *parsedFastHead, raw string, sep, i int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) bool {
	password := h.user
	if !h.userSafe {
		password = trimSpaceFast(password)
		if password == "" {
			return false
		}
	}
	var qf trojanQueryFields
	queryLower := true
	if i < len(raw) && raw[i] == '?' {
		j, ql, ok := scanTrojanQuery(raw[i+1:], &qf)
		if !ok {
			return false
		}
		queryLower = ql
		i = i + 1 + j
	}
	scheme := "trojan"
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
	pub["insecure"] = qf.allowIns == "1" || qf.insStr == "1"
	if sni != "" {
		pub["sni"] = boxStringArena(sni, boxArena)
	}
	if qf.path != "" {
		pub["path"] = boxStringArena(qf.path, boxArena)
	}
	if qf.hostHdr != "" {
		pub["host"] = boxStringArena(qf.hostHdr, boxArena)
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
	dst.Protocol = "trojan"
	dst.Server = h.host
	dst.Port = h.port
	if qf.path == "" {
		dst.StableFingerprint = computeFP3(1, h.host, sni, h.port, fpArena, fpScratch, h.hostLower && queryLower)
	} else {
		dst.StableFingerprint = computeStableFingerprintFast("trojan|", h.host, h.port, sni, qf.path, "", "", "", fpArena, fpScratch, h.hostLower && queryLower)
	}
	dst.PublicConfig = pub
	dst.SecretPayload = secret
	return true
}

func buildTrojanNodeSlow(rawUser, host string, port int, name, rawQuery string, fpArena *[]byte, boxArena *[]string) (ParsedNode, error) {
	password := trimSpaceFast(rawUser)
	if password == "" {
		return ParsedNode{}, fmt.Errorf("trojan URI missing password")
	}
	var (
		seen                                                      uint8
		sni, peer, netType, path, hostHdr, allowIns, insStr, alpn string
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
		case "peer":
			if seen&(1<<1) == 0 {
				seen |= 1 << 1
				peer = v
			}
		case "type":
			if seen&(1<<2) == 0 {
				seen |= 1 << 2
				netType = v
			}
		case "path":
			if seen&(1<<3) == 0 {
				seen |= 1 << 3
				path = v
			}
		case "host":
			if seen&(1<<4) == 0 {
				seen |= 1 << 4
				hostHdr = v
			}
		case "allowInsecure":
			if seen&(1<<5) == 0 {
				seen |= 1 << 5
				allowIns = v
			}
		case "insecure":
			if seen&(1<<6) == 0 {
				seen |= 1 << 6
				insStr = v
			}
		case "alpn":
			if seen&(1<<7) == 0 {
				seen |= 1 << 7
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
	pub["insecure"] = allowIns == "1" || insStr == "1"
	if sniVal != "" {
		pub["sni"] = boxStringArena(sniVal, boxArena)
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
	if alpn != "" {
		if alpnVal := trimSpaceFast(alpn); alpnVal != "" {
			pub["alpn"] = internPubStringArena(alpnVal, boxArena)
		}
	}
	return ParsedNode{
		Name:              name,
		Protocol:          "trojan",
		Server:            host,
		Port:              port,
		Region:            inferRegion(name),
		Multiplier:        ExtractRateMultiplier(name),
		StableFingerprint: computeStableFingerprintArena("trojan", host, port, sniVal, pathVal, "", "", "", "", fpArena, true, false),
		PublicConfig:      pub,
		SecretPayload:     buildSecretJSON1Arena("password", password, fpArena),
	}, nil
}

func stripURIScheme(raw string) string {
	if idx := strings.Index(raw, "://"); idx >= 0 {
		return raw[idx+3:]
	}
	return raw
}

func parseShadowsocksURI(raw string) (ParsedNode, error) {
	var pn ParsedNode
	var localDec [192]byte
	err := parseShadowsocksInto(&pn, raw, -1, nil, nil, nil, &localDec)
	return pn, err
}

func parseShadowsocksNoScratch(dst *ParsedNode, raw string, sep int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte) error {
	var localDec [192]byte
	return parseShadowsocksInto(dst, raw, sep, fpArena, boxArena, fpScratch, &localDec)
}

func parseShadowsocksInto(dst *ParsedNode, raw string, sep int, fpArena *[]byte, boxArena *[]string, fpScratch *[256]byte, ssScratch *[192]byte) error {
	if ssScratch == nil {
		return parseShadowsocksNoScratch(dst, raw, sep, fpArena, boxArena, fpScratch)
	}
	var rest string
	if sep >= 0 {
		rest = raw[sep+3:]
	} else {
		rest = stripURIScheme(raw)
	}
	var rawFrag string
	hasFrag := false
	if hashIdx := strings.IndexByte(rest, '#'); hashIdx >= 0 {
		rawFrag = rest[hashIdx+1:]
		hasFrag = true
		rest = rest[:hashIdx]
	}
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		rest = rest[:qIdx]
	}
	var (
		method        string
		methodAny     any
		secretPayload string
		hostPort      string
	)
	methodLower := false
	if atIdx := strings.LastIndexByte(rest, '@'); atIdx >= 0 {
		userPart := rest[:atIdx]
		hostPort = rest[atIdx+1:]
		if n, ok := tryDecodeBase64Fixed(ssScratch, userPart); ok {
			if colon := bytes.IndexByte(ssScratch[:n], ':'); colon >= 0 {
				mb := ssScratch[:colon]
				if len(mb) > 0 && (mb[0] <= ' ' || mb[0] >= 0x80 || mb[len(mb)-1] <= ' ' || mb[len(mb)-1] >= 0x80) {
					mb = bytes.TrimSpace(mb)
				}
				method, methodAny, methodLower = internSSMethodArena(mb, boxArena)
				secretPayload = buildSecretJSON1PwdBytesArena(ssScratch[colon+1:n], fpArena)
			} else {
				m, pw, ok2 := strings.Cut(userPart, ":")
				if !ok2 {
					return fmt.Errorf("invalid shadowsocks credentials")
				}
				method = trimSpaceFast(m)
				methodAny = internPubStringArena(method, boxArena)
				secretPayload = buildSecretJSON1Arena("password", pw, fpArena)
			}
		} else if dec, ok := tryDecodeBase64Text(userPart); ok && strings.IndexByte(dec, ':') >= 0 {
			m, pw, _ := strings.Cut(dec, ":")
			method = trimSpaceFast(m)
			methodAny = internPubStringArena(method, boxArena)
			secretPayload = buildSecretJSON1Arena("password", pw, fpArena)
		} else {
			m, pw, ok2 := strings.Cut(userPart, ":")
			if !ok2 {
				return fmt.Errorf("invalid shadowsocks credentials")
			}
			method = trimSpaceFast(m)
			methodAny = internPubStringArena(method, boxArena)
			secretPayload = buildSecretJSON1Arena("password", pw, fpArena)
		}
	} else {
		dec, ok := tryDecodeBase64Text(rest)
		if !ok {
			return fmt.Errorf("invalid legacy shadowsocks base64")
		}
		at := strings.LastIndexByte(dec, '@')
		if at < 0 {
			return fmt.Errorf("invalid legacy shadowsocks payload")
		}
		m, pw, ok2 := strings.Cut(dec[:at], ":")
		if !ok2 {
			return fmt.Errorf("invalid legacy shadowsocks credentials")
		}
		method, methodAny, methodLower = internSSMethodArena(bytes.TrimSpace([]byte(m)), boxArena)
		secretPayload = buildSecretJSON1Arena("password", pw, fpArena)
		hostPort = dec[at+1:]
	}
	host, port, hostLower, fastOK := splitFastHostPort(hostPort)
	if !fastOK {
		u, err := url.Parse("ss://" + hostPort)
		if err != nil {
			return fmt.Errorf("invalid shadowsocks host/port")
		}
		host = strings.TrimSpace(u.Hostname())
		port, err = strconv.Atoi(u.Port())
		if host == "" || err != nil || port <= 0 || port > 65535 {
			return fmt.Errorf("invalid shadowsocks host/port")
		}
	}
	fastFrag := false
	if hasFrag && len(rawFrag) >= 3 && rawFrag[0] > ' ' && rawFrag[0] < 0x80 && rawFrag[len(rawFrag)-1] > ' ' && rawFrag[len(rawFrag)-1] < 0x80 {
		var mask uint32
		bestTag := len(regionRules)
		hasX := false
		plainASCII := true
		tbl := &uriFlags
		fn := len(rawFrag)
		for j := 0; j < fn; j++ {
			c := rawFrag[j]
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
						idx := regionTagCodeIdx(rawFrag[j-2], rawFrag[j-1])
						if idx == 13 {
							idx = 6
						}
						if idx < bestTag {
							bestTag = idx
						}
					}
				case ' ':
					mask |= 1 << 26
					if bestTag != 0 && j+2 < fn {
						if idx := regionTagCodeIdx(rawFrag[j+1], rawFrag[j+2]); idx < bestTag {
							bestTag = idx
						}
					}
				case '_':
					mask |= 1 << 28
					if bestTag != 0 && j >= 2 {
						idx := regionTagCodeIdx(rawFrag[j-2], rawFrag[j-1])
						if idx <= 5 && idx < bestTag {
							bestTag = idx
						}
					}
				case '[':
					mask |= 1 << 29
					if bestTag != 0 && j+3 < fn && rawFrag[j+3] == ']' {
						idx := regionTagCodeIdx(rawFrag[j+1], rawFrag[j+2])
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
			dst.Name = rawFrag
			dst.Region = resolveASCIIRegion(rawFrag, mask, bestTag)
			if hasX {
				dst.Multiplier = extractRateMultiplierSlow(rawFrag)
			}
			fastFrag = true
		}
	}
	if !fastFrag {
		name := ""
		if hasFrag {
			trimmed := trimSpaceFast(rawFrag)
			if needsQueryUnescape(trimmed) {
				name, _ = url.QueryUnescape(trimmed)
			} else {
				name = trimmed
			}
		}
		if name == "" {
			name = formatDefaultURIName("SS", host, port)
		}
		dst.Name = name
		dst.Region = inferRegion(name)
		dst.Multiplier = ExtractRateMultiplier(name)
	}
	dst.Protocol = "shadowsocks"
	dst.Server = host
	dst.Port = port
	dst.StableFingerprint = computeFPSS(host, method, port, fpArena, fpScratch, hostLower && methodLower)
	dst.PublicConfig = map[string]any{"method": methodAny}
	dst.SecretPayload = secretPayload
	return nil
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
		"sni":               strings.TrimSpace(q.Get("sni")),
		"alpn":              strings.TrimSpace(q.Get("alpn")),
		"congestionControl": strings.TrimSpace(firstNonEmpty(q.Get("congestion_control"), "bbr")),
		"udpRelayMode":      strings.TrimSpace(firstNonEmpty(q.Get("udp_relay_mode"), "native")),
		"insecure":          q.Get("allow_insecure") == "1" || q.Get("insecure") == "1",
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
