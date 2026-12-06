package subscription

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strconv"
	"strings"
	"unsafe"
)

func tryDecodeBase64Text(s string) (string, bool) {
	if len(s) < 8 {
		return "", false
	}
	return tryDecodeBase64Bytes(unsafe.Slice(unsafe.StringData(s), len(s)))
}

var (
	b64StdDec  [4][256]uint32
	b64URLDec  [4][256]uint32
	hexPairU16 [256]uint16
)

func init() {
	const inv uint32 = 0x80000000
	for i := 0; i < 256; i++ {
		b64StdDec[0][i], b64StdDec[1][i], b64StdDec[2][i], b64StdDec[3][i] = inv, inv, inv, inv
		b64URLDec[0][i], b64URLDec[1][i], b64URLDec[2][i], b64URLDec[3][i] = inv, inv, inv, inv
		hexPairU16[i] = uint16(fpHexDigits[i>>4]) | uint16(fpHexDigits[i&0x0f])<<8
	}
	const stdAlpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	const urlAlpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	for i := 0; i < 64; i++ {
		v := uint32(i)
		cs := stdAlpha[i]
		b64StdDec[0][cs] = v << 18
		b64StdDec[1][cs] = v << 12
		b64StdDec[2][cs] = v << 6
		b64StdDec[3][cs] = v
		cu := urlAlpha[i]
		b64URLDec[0][cu] = v << 18
		b64URLDec[1][cu] = v << 12
		b64URLDec[2][cu] = v << 6
		b64URLDec[3][cu] = v
	}
}

//go:noinline
func decodeB64Blocks16(dst, src []byte, t *[4][256]uint32) uint32 {
	var bad uint32
	s, d := src, dst
	for len(s) >= 16 {
		_ = s[15]
		_ = d[11]
		v0 := t[0][s[0]] | t[1][s[1]] | t[2][s[2]] | t[3][s[3]]
		v1 := t[0][s[4]] | t[1][s[5]] | t[2][s[6]] | t[3][s[7]]
		v2 := t[0][s[8]] | t[1][s[9]] | t[2][s[10]] | t[3][s[11]]
		v3 := t[0][s[12]] | t[1][s[13]] | t[2][s[14]] | t[3][s[15]]
		bad |= v0 | v1 | v2 | v3
		binary.BigEndian.PutUint64(d[0:8], uint64(v0)<<40|uint64(v1)<<16|uint64(v2>>8))
		binary.BigEndian.PutUint32(d[8:12], v2<<24|v3)
		s = s[16:]
		d = d[12:]
	}
	return bad
}

func fastDecodeBase64Table(dst, src []byte, t *[4][256]uint32) (int, bool) {
	n := len(src)
	if n < 8 {
		return 0, false
	}
	if src[n-1] == '=' {
		if n&3 != 0 {
			return 0, false
		}
		n--
		if src[n-1] == '=' {
			n--
		}
	}
	rem := n & 3
	if rem == 1 {
		return 0, false
	}
	full := n - rem
	needOut := (full / 4) * 3
	if rem >= 2 {
		needOut += rem - 1
	}
	if len(dst) < needOut {
		return 0, false
	}
	bulk := full &^ 15
	si, di := 0, 0
	var bad uint32
	if bulk > 0 {
		outBulk := (bulk / 4) * 3
		bad = decodeB64Blocks16(dst[:outBulk], src[:bulk], t)
		si = bulk
		di = outBulk
	}
	for si+4 <= full {
		v := t[0][src[si]] | t[1][src[si+1]] | t[2][src[si+2]] | t[3][src[si+3]]
		bad |= v
		dst[di] = byte(v >> 16)
		dst[di+1] = byte(v >> 8)
		dst[di+2] = byte(v)
		si += 4
		di += 3
	}
	if rem == 2 {
		v := t[0][src[full]] | t[1][src[full+1]]
		bad |= v
		dst[di] = byte(v >> 16)
		di++
	} else if rem == 3 {
		v := t[0][src[full]] | t[1][src[full+1]] | t[2][src[full+2]]
		bad |= v
		dst[di] = byte(v >> 16)
		dst[di+1] = byte(v >> 8)
		di += 2
	}
	if bad >= 0x80000000 || di == 0 {
		return 0, false
	}
	return di, true
}

func fastDecodeStdBase64(dst, src []byte) (int, bool) {
	return fastDecodeBase64Table(dst, src, &b64StdDec)
}

func fastDecodeURLBase64(dst, src []byte) (int, bool) {
	return fastDecodeBase64Table(dst, src, &b64URLDec)
}

func tryDecodeBase64Bytes(raw []byte) (string, bool) {
	if len(raw) < 8 {
		return "", false
	}
	if (b64StdDec[0][raw[0]] | b64StdDec[1][raw[1]] | b64StdDec[2][raw[2]] | b64StdDec[3][raw[3]]) < 0x80000000 {
		decLen := (len(raw) / 4) * 3
		if rem := len(raw) & 3; rem >= 2 {
			decLen += rem - 1
		}
		if decLen <= 192 {
			var decBuf [192]byte
			if m, ok := fastDecodeStdBase64(decBuf[:decLen], raw); ok {
				return string(decBuf[:m]), true
			}
		} else {
			dst := make([]byte, decLen)
			if m, ok := fastDecodeStdBase64(dst, raw); ok {
				return unsafe.String(&dst[0], m), true
			}
		}
	}
	if bytes.IndexByte(raw, '\n') < 0 && bytes.IndexByte(raw, '\r') < 0 && bytes.IndexByte(raw, ' ') < 0 && bytes.IndexByte(raw, '\t') < 0 {
		return decodeCompactBase64(raw)
	}
	return tryDecodeBase64BytesWithWS(raw)
}

func decodeCompactBase64(src []byte) (string, bool) {
	if len(src) < 8 {
		return "", false
	}
	hasURL := bytes.IndexByte(src, '-') >= 0 || bytes.IndexByte(src, '_') >= 0
	hasPad := src[len(src)-1] == '='
	if !hasPad {
		hasPad = bytes.IndexByte(src, '=') >= 0
	}
	var padBuf [196]byte
	if hasPad && len(src)%4 != 0 {
		needPad := 4 - (len(src) % 4)
		total := len(src) + needPad
		var padded []byte
		if total <= len(padBuf) {
			padded = append(padBuf[:0], src...)
		} else {
			padded = make([]byte, 0, total)
			padded = append(padded, src...)
		}
		for i := 0; i < needPad; i++ {
			padded = append(padded, '=')
		}
		src = padded
	}
	var enc *base64.Encoding
	if hasPad {
		if hasURL {
			enc = base64.URLEncoding
		} else {
			enc = base64.StdEncoding
		}
	} else {
		if hasURL {
			enc = base64.RawURLEncoding
		} else {
			enc = base64.RawStdEncoding
		}
	}
	decLen := enc.DecodedLen(len(src))
	if decLen <= 192 {
		var decBuf [192]byte
		m, err := enc.Decode(decBuf[:decLen], src)
		if err != nil || m == 0 {
			return "", false
		}
		return string(decBuf[:m]), true
	}
	dst := make([]byte, decLen)
	m, err := enc.Decode(dst, src)
	if err != nil || m == 0 {
		return "", false
	}
	return unsafe.String(&dst[0], m), true
}

func tryDecodeBase64Fixed(dst *[192]byte, s string) (int, bool) {
	if len(s) < 8 || len(s) > 256 {
		return 0, false
	}
	raw := unsafe.Slice(unsafe.StringData(s), len(s))
	if m, ok := fastDecodeURLBase64(dst[:], raw); ok {
		return m, true
	}
	if m, ok := fastDecodeStdBase64(dst[:], raw); ok {
		return m, true
	}
	return 0, false
}

func tryDecodeBase64BytesWithWS(raw []byte) (string, bool) {
	var (
		n      int
		hasStd bool
		hasURL bool
		hasPad bool
	)
	for _, c := range raw {
		switch b64CharClass[c] {
		case 1:
			n++
		case 2:
			hasStd = true
			n++
		case 3:
			hasURL = true
			n++
		case 4:
			hasPad = true
			n++
		case 5:
		default:
			return "", false
		}
	}
	if n < 8 || (hasStd && hasURL) {
		return "", false
	}
	needPad := 0
	if hasPad && n%4 != 0 {
		needPad = 4 - (n % 4)
	}
	var compactBuf [196]byte
	total := n + needPad
	var src []byte
	if total <= len(compactBuf) {
		src = compactBuf[:0]
	} else {
		src = make([]byte, 0, total)
	}
	for _, c := range raw {
		if b64CharClass[c] != 5 {
			src = append(src, c)
		}
	}
	for i := 0; i < needPad; i++ {
		src = append(src, '=')
	}

	var enc *base64.Encoding
	if hasPad {
		if hasURL {
			enc = base64.URLEncoding
		} else {
			enc = base64.StdEncoding
		}
	} else {
		if hasURL {
			enc = base64.RawURLEncoding
		} else {
			enc = base64.RawStdEncoding
		}
	}

	decLen := enc.DecodedLen(len(src))
	if decLen <= 192 {
		var decBuf [192]byte
		m, err := enc.Decode(decBuf[:decLen], src)
		if err != nil || m == 0 {
			return "", false
		}
		return string(decBuf[:m]), true
	}
	dst := make([]byte, decLen)
	m, err := enc.Decode(dst, src)
	if err != nil || m == 0 {
		return "", false
	}
	return unsafe.String(&dst[0], m), true
}

var asciiLowerTable = func() [256]byte {
	var t [256]byte
	for i := 0; i < 256; i++ {
		c := byte(i)
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		t[i] = c
	}
	return t
}()

func computeStableFingerprint(proto, server string, port int, pub map[string]any) string {
	return computeStableFingerprintWithUser(proto, server, port, pub, "")
}

func computeStableFingerprintWithUser(proto, server string, port int, pub map[string]any, username string) string {
	return computeStableFingerprintDirect(
		proto,
		server,
		port,
		strFromAny(pub["sni"]),
		strFromAny(pub["path"]),
		strFromAny(pub["shortId"]),
		strFromAny(pub["serviceName"]),
		strFromAny(pub["method"]),
		username,
	)
}

const fpHexDigits = "0123456789abcdef"

func formatFP12(sum [32]byte, arena *[]byte) string {
	w0 := uint64(hexPairU16[sum[0]]) | uint64(hexPairU16[sum[1]])<<16 | uint64(hexPairU16[sum[2]])<<32 | uint64(hexPairU16[sum[3]])<<48
	w1 := uint64(hexPairU16[sum[4]]) | uint64(hexPairU16[sum[5]])<<16 | uint64(hexPairU16[sum[6]])<<32 | uint64(hexPairU16[sum[7]])<<48
	w2 := uint64(hexPairU16[sum[8]]) | uint64(hexPairU16[sum[9]])<<16 | uint64(hexPairU16[sum[10]])<<32 | uint64(hexPairU16[sum[11]])<<48
	if arena != nil && len(*arena)+24 <= cap(*arena) {
		start := len(*arena)
		buf := (*arena)[:start+24]
		out := buf[start : start+24]
		binary.LittleEndian.PutUint64(out[0:8], w0)
		binary.LittleEndian.PutUint64(out[8:16], w1)
		binary.LittleEndian.PutUint64(out[16:24], w2)
		*arena = buf
		return unsafe.String(&out[0], 24)
	}
	var out [24]byte
	binary.LittleEndian.PutUint64(out[0:8], w0)
	binary.LittleEndian.PutUint64(out[8:16], w1)
	binary.LittleEndian.PutUint64(out[16:24], w2)
	return string(out[:])
}

func appendPort(b []byte, port int) []byte {
	if port < 0 || port > 65535 {
		return strconv.AppendInt(b, int64(port), 10)
	}
	switch port {
	case 443:
		return append(b, '4', '4', '3')
	case 8443:
		return append(b, '8', '4', '4', '3')
	case 80:
		return append(b, '8', '0')
	}
	var tmp [5]byte
	pos := 5
	for port > 0 {
		pos--
		tmp[pos] = byte('0' + port%10)
		port /= 10
	}
	return append(b, tmp[pos:]...)
}

func computeStableFingerprintDirect(proto, server string, port int, sni, path, shortID, svc, method, username string) string {
	return computeStableFingerprintArena(proto, server, port, sni, path, shortID, svc, method, username, nil, false, false)
}

func appendLowerFast(b []byte, s string, alreadyTrimmed bool) []byte {
	if !alreadyTrimmed {
		s = trimSpaceFast(s)
	}
	if s == "" {
		return b
	}
	origLen := len(b)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return append(b[:origLen], strings.ToLower(s)...)
		}
		b = append(b, asciiLowerTable[c])
	}
	return b
}

func writeLowerASCII(dst []byte, pos int, s string) (int, bool) {
	if len(s) == 0 {
		return pos, true
	}
	out := dst[pos : pos+len(s)]
	_ = out[len(s)-1]
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return pos, false
		}
		if c-'A' <= 'Z'-'A' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return pos + len(s), true
}

func writePortBytesSlow(dst []byte, pos int, port int) int {
	if port >= 10000 {
		q := port / 10000
		r := port - q*10000
		q2 := r / 1000
		r -= q2 * 1000
		q3 := r / 100
		r -= q3 * 100
		q4 := r / 10
		dst[pos] = byte('0' + q)
		dst[pos+1] = byte('0' + q2)
		dst[pos+2] = byte('0' + q3)
		dst[pos+3] = byte('0' + q4)
		dst[pos+4] = byte('0' + r - q4*10)
		return pos + 5
	}
	if port >= 1000 {
		q := port / 1000
		r := port - q*1000
		q2 := r / 100
		r -= q2 * 100
		q3 := r / 10
		dst[pos] = byte('0' + q)
		dst[pos+1] = byte('0' + q2)
		dst[pos+2] = byte('0' + q3)
		dst[pos+3] = byte('0' + r - q3*10)
		return pos + 4
	}
	if port >= 100 {
		q := port / 100
		r := port - q*100
		q2 := r / 10
		dst[pos] = byte('0' + q)
		dst[pos+1] = byte('0' + q2)
		dst[pos+2] = byte('0' + r - q2*10)
		return pos + 3
	}
	if port >= 10 {
		q := port / 10
		dst[pos] = byte('0' + q)
		dst[pos+1] = byte('0' + port - q*10)
		return pos + 2
	}
	dst[pos] = byte('0' + port)
	return pos + 1
}

func computeFP3(protoKind uint8, server, sni string, port int, arena *[]byte, scratch *[256]byte, allLowerASCII bool) string {
	if scratch != nil && port >= 0 && port <= 65535 && len(server)+len(sni)+24 <= len(*scratch) {
		buf := scratch
		var pos int
		switch protoKind {
		case 1:
			pos = copy(buf[:], "trojan|")
		case 2:
			pos = copy(buf[:], "hysteria2|")
		default:
			pos = copy(buf[:], "anytls|")
		}
		ok := true
		if allLowerASCII {
			pos += copy(buf[pos:], server)
		} else {
			pos, ok = writeLowerASCII(buf[:], pos, server)
		}
		if ok {
			buf[pos] = '|'
			pos++
			if port == 443 {
				buf[pos], buf[pos+1], buf[pos+2] = '4', '4', '3'
				pos += 3
			} else if port == 8443 {
				buf[pos], buf[pos+1], buf[pos+2], buf[pos+3] = '8', '4', '4', '3'
				pos += 4
			} else {
				pos = writePortBytesSlow(buf[:], pos, port)
			}
			buf[pos] = '|'
			pos++
			if sni != "" {
				if allLowerASCII {
					pos += copy(buf[pos:], sni)
				} else {
					pos, ok = writeLowerASCII(buf[:], pos, sni)
				}
			}
			if ok {
				pos += copy(buf[pos:], "||||")
				return formatFP12(sha256.Sum256(buf[:pos]), arena)
			}
		}
	}
	proto := "anytls|"
	if protoKind == 1 {
		proto = "trojan|"
	} else if protoKind == 2 {
		proto = "hysteria2|"
	}
	return computeStableFingerprintFast(proto, server, port, sni, "", "", "", "", arena, scratch, allLowerASCII)
}

func computeFPSS(server, method string, port int, arena *[]byte, scratch *[256]byte, allLowerASCII bool) string {
	if scratch != nil && port >= 0 && port <= 65535 && len(server)+len(method)+24 <= len(*scratch) {
		buf := scratch
		pos := copy(buf[:], "shadowsocks|")
		ok := true
		if allLowerASCII {
			pos += copy(buf[pos:], server)
		} else {
			pos, ok = writeLowerASCII(buf[:], pos, server)
		}
		if ok {
			buf[pos] = '|'
			pos++
			if port == 443 {
				buf[pos], buf[pos+1], buf[pos+2] = '4', '4', '3'
				pos += 3
			} else if port == 8443 {
				buf[pos], buf[pos+1], buf[pos+2], buf[pos+3] = '8', '4', '4', '3'
				pos += 4
			} else {
				pos = writePortBytesSlow(buf[:], pos, port)
			}
			pos += copy(buf[pos:], "|||||")
			if method != "" {
				if allLowerASCII {
					pos += copy(buf[pos:], method)
				} else {
					pos, ok = writeLowerASCII(buf[:], pos, method)
				}
			}
			if ok {
				return formatFP12(sha256.Sum256(buf[:pos]), arena)
			}
		}
	}
	return computeStableFingerprintFast("shadowsocks|", server, port, "", "", "", "", method, arena, scratch, allLowerASCII)
}

func computeFPVLESS(server, sni, shortID string, port int, arena *[]byte, scratch *[256]byte, allLowerASCII bool) string {
	if scratch != nil && port >= 0 && port <= 65535 && len(server)+len(sni)+len(shortID)+20 <= len(*scratch) {
		buf := scratch
		pos := copy(buf[:], "vless|")
		ok := true
		if allLowerASCII {
			pos += copy(buf[pos:], server)
		} else {
			pos, ok = writeLowerASCII(buf[:], pos, server)
		}
		if ok {
			buf[pos] = '|'
			pos++
			if port == 443 {
				buf[pos], buf[pos+1], buf[pos+2] = '4', '4', '3'
				pos += 3
			} else if port == 8443 {
				buf[pos], buf[pos+1], buf[pos+2], buf[pos+3] = '8', '4', '4', '3'
				pos += 4
			} else {
				pos = writePortBytesSlow(buf[:], pos, port)
			}
			buf[pos] = '|'
			pos++
			if sni != "" {
				if allLowerASCII {
					pos += copy(buf[pos:], sni)
				} else {
					pos, ok = writeLowerASCII(buf[:], pos, sni)
				}
			}
			if ok {
				buf[pos], buf[pos+1] = '|', '|'
				pos += 2
				if shortID != "" {
					if allLowerASCII {
						pos += copy(buf[pos:], shortID)
					} else {
						pos, ok = writeLowerASCII(buf[:], pos, shortID)
					}
				}
				if ok {
					buf[pos], buf[pos+1] = '|', '|'
					pos += 2
					return formatFP12(sha256.Sum256(buf[:pos]), arena)
				}
			}
		}
	}
	return computeStableFingerprintFast("vless|", server, port, sni, "", shortID, "", "", arena, scratch, allLowerASCII)
}

func computeStableFingerprintNoScratch(protoWithPipe, server string, port int, sni, path, shortID, svc, method string, arena *[]byte, allLowerASCII bool) string {
	var localBuf [256]byte
	return computeStableFingerprintFast(protoWithPipe, server, port, sni, path, shortID, svc, method, arena, &localBuf, allLowerASCII)
}

func computeStableFingerprintFast(protoWithPipe, server string, port int, sni, path, shortID, svc, method string, arena *[]byte, scratch *[256]byte, allLowerASCII bool) string {
	if scratch == nil {
		return computeStableFingerprintNoScratch(protoWithPipe, server, port, sni, path, shortID, svc, method, arena, allLowerASCII)
	}
	buf := scratch
	if port >= 0 && port <= 65535 &&
		len(protoWithPipe)+len(server)+len(sni)+len(path)+len(shortID)+len(svc)+len(method)+13 <= len(*buf) {
		pos := copy(buf[:], protoWithPipe)
		ok := true
		if allLowerASCII {
			pos += copy(buf[pos:], server)
		} else {
			pos, ok = writeLowerASCII(buf[:], pos, server)
		}
		if ok {
			buf[pos] = '|'
			pos++
			if port == 443 {
				buf[pos], buf[pos+1], buf[pos+2] = '4', '4', '3'
				pos += 3
			} else if port == 8443 {
				buf[pos], buf[pos+1], buf[pos+2], buf[pos+3] = '8', '4', '4', '3'
				pos += 4
			} else {
				pos = writePortBytesSlow(buf[:], pos, port)
			}
			buf[pos] = '|'
			pos++
			if sni != "" {
				if allLowerASCII {
					pos += copy(buf[pos:], sni)
				} else {
					pos, ok = writeLowerASCII(buf[:], pos, sni)
				}
			}
			if ok {
				if path == "" && shortID == "" && svc == "" && method == "" {
					pos += copy(buf[pos:], "||||")
					return formatFP12(sha256.Sum256(buf[:pos]), arena)
				}
				if path == "" && svc == "" && method == "" {
					buf[pos], buf[pos+1] = '|', '|'
					pos += 2
					if allLowerASCII {
						pos += copy(buf[pos:], shortID)
					} else {
						pos, ok = writeLowerASCII(buf[:], pos, shortID)
					}
					if ok {
						buf[pos], buf[pos+1] = '|', '|'
						pos += 2
						return formatFP12(sha256.Sum256(buf[:pos]), arena)
					}
				} else if path == "" && shortID == "" && svc == "" {
					pos += copy(buf[pos:], "||||")
					if allLowerASCII {
						pos += copy(buf[pos:], method)
					} else {
						pos, ok = writeLowerASCII(buf[:], pos, method)
					}
					if ok {
						return formatFP12(sha256.Sum256(buf[:pos]), arena)
					}
				} else {
					buf[pos] = '|'
					pos++
					if path != "" {
						pos += copy(buf[pos:], path)
					}
					buf[pos] = '|'
					pos++
					if shortID != "" {
						if allLowerASCII {
							pos += copy(buf[pos:], shortID)
						} else {
							pos, ok = writeLowerASCII(buf[:], pos, shortID)
						}
					}
					if ok {
						buf[pos] = '|'
						pos++
						if svc != "" {
							pos += copy(buf[pos:], svc)
						}
						buf[pos] = '|'
						pos++
						if method != "" {
							if allLowerASCII {
								pos += copy(buf[pos:], method)
							} else {
								pos, ok = writeLowerASCII(buf[:], pos, method)
							}
						}
						if ok {
							return formatFP12(sha256.Sum256(buf[:pos]), arena)
						}
					}
				}
			}
		}
	}
	return computeStableFingerprintArena(protoWithPipe[:len(protoWithPipe)-1], server, port, sni, path, shortID, svc, method, "", arena, true, false)
}

func computeStableFingerprintArena(proto, server string, port int, sni, path, shortID, svc, method, username string, arena *[]byte, cleanLowerProto bool, allLowerASCII bool) string {
	var stackBuf [256]byte
	if cleanLowerProto && username == "" && port >= 0 && port <= 65535 &&
		len(proto)+len(server)+len(sni)+len(path)+len(shortID)+len(svc)+len(method)+14 <= len(stackBuf) {
		pos := copy(stackBuf[:], proto)
		stackBuf[pos] = '|'
		pos++
		ok := true
		if allLowerASCII {
			pos += copy(stackBuf[pos:], server)
		} else {
			pos, ok = writeLowerASCII(stackBuf[:], pos, server)
		}
		if ok {
			stackBuf[pos] = '|'
			pos++
			if port == 443 {
				stackBuf[pos], stackBuf[pos+1], stackBuf[pos+2] = '4', '4', '3'
				pos += 3
			} else {
				pos = writePortBytesSlow(stackBuf[:], pos, port)
			}
			stackBuf[pos] = '|'
			pos++
			if sni != "" {
				if allLowerASCII {
					pos += copy(stackBuf[pos:], sni)
				} else {
					pos, ok = writeLowerASCII(stackBuf[:], pos, sni)
				}
			}
			if ok {
				stackBuf[pos] = '|'
				pos++
				if path != "" {
					pos += copy(stackBuf[pos:], path)
				}
				stackBuf[pos] = '|'
				pos++
				if shortID != "" {
					if allLowerASCII {
						pos += copy(stackBuf[pos:], shortID)
					} else {
						pos, ok = writeLowerASCII(stackBuf[:], pos, shortID)
					}
				}
				if ok {
					stackBuf[pos] = '|'
					pos++
					if svc != "" {
						pos += copy(stackBuf[pos:], svc)
					}
					stackBuf[pos] = '|'
					pos++
					if method != "" {
						if allLowerASCII {
							pos += copy(stackBuf[pos:], method)
						} else {
							pos, ok = writeLowerASCII(stackBuf[:], pos, method)
						}
					}
					if ok {
						return formatFP12(sha256.Sum256(stackBuf[:pos]), arena)
					}
				}
			}
		}
	}

	b := stackBuf[:0]
	if cleanLowerProto {
		b = append(b, proto...)
	} else {
		b = appendLowerFast(b, proto, false)
	}
	protoEnd := len(b)
	b = append(b, '|')
	b = appendLowerFast(b, server, cleanLowerProto)
	b = append(b, '|')
	b = appendPort(b, port)
	b = append(b, '|')
	if sni != "" {
		b = appendLowerFast(b, sni, cleanLowerProto)
	}
	b = append(b, '|')
	if path != "" {
		if cleanLowerProto {
			b = append(b, path...)
		} else {
			b = append(b, trimSpaceFast(path)...)
		}
	}
	b = append(b, '|')
	if shortID != "" {
		b = appendLowerFast(b, shortID, cleanLowerProto)
	}
	b = append(b, '|')
	if svc != "" {
		if cleanLowerProto {
			b = append(b, svc...)
		} else {
			b = append(b, trimSpaceFast(svc)...)
		}
	}
	b = append(b, '|')
	if method != "" {
		b = appendLowerFast(b, method, cleanLowerProto)
	}

	if username != "" && ((protoEnd == 4 && string(b[:4]) == "http") || (protoEnd == 5 && string(b[:5]) == "socks")) {
		if u := trimSpaceFast(username); u != "" {
			uSum := sha256.Sum256(unsafe.Slice(unsafe.StringData(u), len(u)))
			b = append(b, '|')
			for i := 0; i < 8; i++ {
				v := uSum[i]
				b = append(b, fpHexDigits[v>>4], fpHexDigits[v&0x0f])
			}
		}
	}
	return formatFP12(sha256.Sum256(b), arena)
}

var simpleJSONChar = func() [256]bool {
	var t [256]bool
	for c := 0x20; c < 0x80; c++ {
		t[c] = true
	}
	t['"'] = false
	t['\\'] = false
	t['<'] = false
	t['>'] = false
	t['&'] = false
	return t
}()

func isSimpleJSONString(s string) bool {
	for i := 0; i < len(s); i++ {
		if !simpleJSONChar[s[i]] {
			return false
		}
	}
	return true
}

func isSimpleJSONBytes(b []byte) bool {
	for _, c := range b {
		if !simpleJSONChar[c] {
			return false
		}
	}
	return true
}

func buildSecretJSON1PwdBytesArena(v []byte, arena *[]byte) string {
	if len(v) == 0 {
		return ""
	}
	if (v[0] <= ' ' || v[0] >= 0x80 || v[len(v)-1] <= ' ' || v[len(v)-1] >= 0x80) && len(bytes.TrimSpace(v)) == 0 {
		return ""
	}
	need := 15 + len(v)
	if arena != nil && len(*arena)+need <= cap(*arena) {
		start := len(*arena)
		buf := (*arena)[:start+need]
		pos := start + copy(buf[start:], `{"password":"`)
		out := buf[pos : pos+len(v)]
		tbl := &simpleJSONChar
		for i, c := range v {
			if !tbl[c] {
				return buildSecretJSON(map[string]string{"password": string(v)})
			}
			out[i] = c
		}
		pos += len(v)
		buf[pos], buf[pos+1] = '"', '}'
		*arena = buf
		return unsafe.String(&buf[start], need)
	}
	return buildSecretJSON1Bytes("password", v)
}

func buildSecretJSON1UUIDVerifiedArena(v string, arena *[]byte) string {
	need := 11 + len(v)
	if arena != nil && len(*arena)+need <= cap(*arena) {
		start := len(*arena)
		buf := (*arena)[:start+need]
		pos := start + copy(buf[start:], `{"uuid":"`)
		pos += copy(buf[pos:], v)
		buf[pos], buf[pos+1] = '"', '}'
		*arena = buf
		return unsafe.String(&buf[start], need)
	}
	return buildSecretJSON1VerifiedArena(`{"uuid":"`, v, nil)
}

func buildSecretJSON1PwdVerifiedArena(v string, arena *[]byte) string {
	need := 15 + len(v)
	if arena != nil && len(*arena)+need <= cap(*arena) {
		start := len(*arena)
		buf := (*arena)[:start+need]
		pos := start + copy(buf[start:], `{"password":"`)
		pos += copy(buf[pos:], v)
		buf[pos], buf[pos+1] = '"', '}'
		*arena = buf
		return unsafe.String(&buf[start], need)
	}
	return buildSecretJSON1VerifiedArena(`{"password":"`, v, nil)
}

func buildSecretJSON1VerifiedArena(prefix, v string, arena *[]byte) string {
	need := len(prefix) + len(v) + 2
	if arena != nil && len(*arena)+need <= cap(*arena) {
		start := len(*arena)
		buf := (*arena)[:start+need]
		pos := start + copy(buf[start:], prefix)
		pos += copy(buf[pos:], v)
		buf[pos], buf[pos+1] = '"', '}'
		*arena = buf
		return unsafe.String(&buf[start], need)
	}
	if need <= 128 {
		var buf [128]byte
		pos := copy(buf[:], prefix)
		pos += copy(buf[pos:], v)
		buf[pos], buf[pos+1] = '"', '}'
		return string(buf[:need])
	}
	var sb strings.Builder
	sb.Grow(need)
	sb.WriteString(prefix)
	sb.WriteString(v)
	sb.WriteString(`"}`)
	return sb.String()
}

func buildSecretJSON1Arena(k, v string, arena *[]byte) string {
	if trimSpaceFast(v) == "" {
		return ""
	}
	need := 7 + len(k) + len(v)
	if arena != nil && len(*arena)+need <= cap(*arena) {
		start := len(*arena)
		buf := (*arena)[:start+need]
		buf[start], buf[start+1] = '{', '"'
		pos := start + 2 + copy(buf[start+2:], k)
		buf[pos], buf[pos+1], buf[pos+2] = '"', ':', '"'
		pos += 3
		out := buf[pos : pos+len(v)]
		for i := 0; i < len(v); i++ {
			c := v[i]
			if !simpleJSONChar[c] {
				return buildSecretJSON(map[string]string{k: v})
			}
			out[i] = c
		}
		pos += len(v)
		buf[pos], buf[pos+1] = '"', '}'
		*arena = buf
		return unsafe.String(&buf[start], need)
	}
	return buildSecretJSON1(k, v)
}

func buildSecretJSON1Bytes(k string, v []byte) string {
	if len(v) == 0 || len(bytes.TrimSpace(v)) == 0 {
		return ""
	}
	need := 7 + len(k) + len(v)
	if need <= 128 {
		var buf [128]byte
		buf[0], buf[1] = '{', '"'
		pos := 2 + copy(buf[2:], k)
		buf[pos], buf[pos+1], buf[pos+2] = '"', ':', '"'
		pos += 3
		out := buf[pos : pos+len(v)]
		for i, c := range v {
			if !simpleJSONChar[c] {
				return buildSecretJSON(map[string]string{k: string(v)})
			}
			out[i] = c
		}
		pos += len(v)
		buf[pos], buf[pos+1] = '"', '}'
		return string(buf[:pos+2])
	}
	if !isSimpleJSONBytes(v) {
		return buildSecretJSON(map[string]string{k: string(v)})
	}
	var sb strings.Builder
	sb.Grow(need)
	sb.WriteString(`{"`)
	sb.WriteString(k)
	sb.WriteString(`":"`)
	sb.Write(v)
	sb.WriteString(`"}`)
	return sb.String()
}

func buildSecretJSON1(k, v string) string {
	if trimSpaceFast(v) == "" {
		return ""
	}
	need := 7 + len(k) + len(v)
	if need <= 128 {
		var buf [128]byte
		buf[0], buf[1] = '{', '"'
		pos := 2 + copy(buf[2:], k)
		buf[pos], buf[pos+1], buf[pos+2] = '"', ':', '"'
		pos += 3
		out := buf[pos : pos+len(v)]
		for i := 0; i < len(v); i++ {
			c := v[i]
			if !simpleJSONChar[c] {
				return buildSecretJSON(map[string]string{k: v})
			}
			out[i] = c
		}
		pos += len(v)
		buf[pos], buf[pos+1] = '"', '}'
		return string(buf[:pos+2])
	}
	if !isSimpleJSONString(v) {
		return buildSecretJSON(map[string]string{k: v})
	}
	var sb strings.Builder
	sb.Grow(need)
	sb.WriteString(`{"`)
	sb.WriteString(k)
	sb.WriteString(`":"`)
	sb.WriteString(v)
	sb.WriteString(`"}`)
	return sb.String()
}

func buildSecretJSON2(k1, v1, k2, v2 string) string {
	has1 := trimSpaceFast(v1) != ""
	has2 := trimSpaceFast(v2) != ""
	if !has1 {
		if !has2 {
			return ""
		}
		return buildSecretJSON1(k2, v2)
	}
	if !has2 {
		return buildSecretJSON1(k1, v1)
	}
	if !isSimpleJSONString(v1) || !isSimpleJSONString(v2) {
		return buildSecretJSON(map[string]string{k1: v1, k2: v2})
	}
	need := 13 + len(k1) + len(v1) + len(k2) + len(v2)
	if need <= 160 {
		var buf [160]byte
		b := buf[:0]
		b = append(b, '{', '"')
		b = append(b, k1...)
		b = append(b, '"', ':', '"')
		b = append(b, v1...)
		b = append(b, '"', ',', '"')
		b = append(b, k2...)
		b = append(b, '"', ':', '"')
		b = append(b, v2...)
		b = append(b, '"', '}')
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(need)
	sb.WriteString(`{"`)
	sb.WriteString(k1)
	sb.WriteString(`":"`)
	sb.WriteString(v1)
	sb.WriteString(`","`)
	sb.WriteString(k2)
	sb.WriteString(`":"`)
	sb.WriteString(v2)
	sb.WriteString(`"}`)
	return sb.String()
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

type asciiRegionPat struct {
	pat  string
	mask uint32
}

type regionPattern struct {
	code          string
	fastMaskA     uint32
	fastMaskB     uint32
	fastMaskC     uint32
	unicodePats   []string
	asciiUpperPat []asciiRegionPat
}

func asciiRegionMask(s string) uint32 {
	var m uint32
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			m |= 1 << (c - 'A')
		} else {
			switch c {
			case ' ':
				m |= 1 << 26
			case '-':
				m |= 1 << 27
			case '_':
				m |= 1 << 28
			case '[':
				m |= 1 << 29
			}
		}
	}
	return m
}

func makeASCIIPats(pats ...string) []asciiRegionPat {
	out := make([]asciiRegionPat, len(pats))
	for i, p := range pats {
		out[i] = asciiRegionPat{pat: p, mask: asciiRegionMask(p)}
	}
	return out
}

var regionRules = []regionPattern{
	{"JP", asciiRegionMask("JP"), asciiRegionMask("OK"), asciiRegionMask("OK"), []string{"🇯🇵", "日本"}, makeASCIIPats("JP-", " JP", "JP_", "[JP]", "TOKYO", "OSAKA")},
	{"HK", asciiRegionMask("HK"), asciiRegionMask("HK"), asciiRegionMask("HK"), []string{"🇭🇰", "香港"}, makeASCIIPats("HK-", " HK", "HK_", "[HK]", "HONG KONG", "HONGKONG")},
	{"SG", asciiRegionMask("SG"), asciiRegionMask("SG"), asciiRegionMask("SG"), []string{"🇸🇬", "新加坡", "狮城"}, makeASCIIPats("SG-", " SG", "SG_", "[SG]", "SINGAPORE")},
	{"US", asciiRegionMask("US"), asciiRegionMask(" "), asciiRegionMask("SEAT"), []string{"🇺🇸", "美国", "美西", "美东"}, makeASCIIPats("US-", " US", "US_", "[US]", "LOS ANGELES", "SAN JOSE", "NEW YORK", "SEATTLE")},
	{"TW", asciiRegionMask("TW"), asciiRegionMask("TAI"), asciiRegionMask("TAI"), []string{"🇹🇼", "台湾", "台北"}, makeASCIIPats("TW-", " TW", "TW_", "[TW]", "TAIWAN", "TAIPEI")},
	{"KR", asciiRegionMask("KR"), asciiRegionMask("SEOUL"), asciiRegionMask("SEOUL"), []string{"🇰🇷", "韩国", "首尔"}, makeASCIIPats("KR-", " KR", "KR_", "[KR]", "KOREA", "SEOUL")},
	{"GB", asciiRegionMask("UK"), asciiRegionMask("GB"), asciiRegionMask("LOND"), []string{"🇬🇧", "英国", "伦敦"}, makeASCIIPats("UK-", "GB-", " UK", "[UK]", "[GB]", "LONDON")},
	{"DE", asciiRegionMask("DE"), asciiRegionMask("FRA"), asciiRegionMask("GER"), []string{"🇩🇪", "德国", "法兰克福"}, makeASCIIPats("DE-", " DE", "[DE]", "FRANKFURT", "GERMANY")},
	{"FR", asciiRegionMask("FR"), asciiRegionMask("PAR"), asciiRegionMask("PAR"), []string{"🇫🇷", "法国", "巴黎"}, makeASCIIPats("FR-", " FR", "[FR]", "PARIS", "FRANCE")},
	{"NL", asciiRegionMask("NL"), asciiRegionMask("AMST"), asciiRegionMask("AMST"), []string{"🇳🇱", "荷兰", "阿姆斯特丹"}, makeASCIIPats("NL-", " NL", "[NL]", "AMSTERDAM")},
	{"CA", asciiRegionMask("CA"), asciiRegionMask("TOR"), asciiRegionMask("TOR"), []string{"🇨🇦", "加拿大", "多伦多"}, makeASCIIPats("CA-", " CA", "[CA]", "TORONTO", "CANADA")},
	{"AU", asciiRegionMask("AU"), asciiRegionMask("SYD"), asciiRegionMask("SYD"), []string{"🇦🇺", "澳大利亚", "悉尼"}, makeASCIIPats("AU-", " AU", "[AU]", "SYDNEY")},
}

const (
	regionCityNecessaryMask uint32 = (1 << ('A' - 'A')) | (1 << ('O' - 'A')) | (1 << ('Y' - 'A'))
	regionMaskJP            uint32 = (1 << ('J' - 'A')) | (1 << ('P' - 'A'))
	regionMaskOK            uint32 = (1 << ('O' - 'A')) | (1 << ('K' - 'A'))
	regionMaskHK            uint32 = (1 << ('H' - 'A')) | (1 << ('K' - 'A'))
	regionMaskSG            uint32 = (1 << ('S' - 'A')) | (1 << ('G' - 'A'))
)

func regionTagCodeIdx(a, b byte) int {
	if a-'a' <= 'z'-'a' {
		a -= 'a' - 'A'
	}
	if b-'a' <= 'z'-'a' {
		b -= 'a' - 'A'
	}
	switch uint16(a)<<8 | uint16(b) {
	case 'J'<<8 | 'P':
		return 0
	case 'H'<<8 | 'K':
		return 1
	case 'S'<<8 | 'G':
		return 2
	case 'U'<<8 | 'S':
		return 3
	case 'T'<<8 | 'W':
		return 4
	case 'K'<<8 | 'R':
		return 5
	case 'U'<<8 | 'K':
		return 6
	case 'G'<<8 | 'B':
		return 13
	case 'D'<<8 | 'E':
		return 7
	case 'F'<<8 | 'R':
		return 8
	case 'N'<<8 | 'L':
		return 9
	case 'C'<<8 | 'A':
		return 10
	case 'A'<<8 | 'U':
		return 11
	}
	return 12
}

func resolveASCIIRegion(name string, mask uint32, bestTag int) string {
	switch bestTag {
	case 0:
		return "JP"
	case 1:
		if mask&regionMaskJP != regionMaskJP && mask&regionMaskOK != regionMaskOK {
			return "HK"
		}
		if res := inferRegionASCIIRange(name, mask, 0, 1); res != "" {
			return res
		}
		return "HK"
	case 2:
		if mask&regionMaskJP != regionMaskJP && mask&regionMaskOK != regionMaskOK && mask&regionMaskHK != regionMaskHK {
			return "SG"
		}
		if res := inferRegionASCIIRange(name, mask, 0, 2); res != "" {
			return res
		}
		return "SG"
	case 3:
		if mask&regionMaskJP != regionMaskJP && mask&regionMaskOK != regionMaskOK && mask&regionMaskHK != regionMaskHK && mask&regionMaskSG != regionMaskSG {
			return "US"
		}
		if res := inferRegionASCIIRange(name, mask, 0, 3); res != "" {
			return res
		}
		return "US"
	}
	if bestTag < len(regionRules) {
		for i := 0; i < bestTag; i++ {
			r := &regionRules[i]
			if mask&r.fastMaskA == r.fastMaskA || mask&r.fastMaskB == r.fastMaskB || mask&r.fastMaskC == r.fastMaskC {
				if res := inferRegionASCIIRange(name, mask, i, bestTag); res != "" {
					return res
				}
				break
			}
		}
		return regionRules[bestTag].code
	}
	if mask&regionCityNecessaryMask == 0 {
		return ""
	}
	for i := range regionRules {
		r := &regionRules[i]
		if mask&r.fastMaskA == r.fastMaskA || mask&r.fastMaskB == r.fastMaskB || mask&r.fastMaskC == r.fastMaskC {
			return inferRegionASCIIRange(name, mask, i, len(regionRules))
		}
	}
	return ""
}

func inferRegion(name string) string {
	n := len(name)
	if n < 3 {
		return ""
	}
	if name[2] == '-' && (name[0]|0x20) == 'j' && (name[1]|0x20) == 'p' {
		return "JP"
	}
	var mask uint32
	bestTag := len(regionRules)
	for i := 0; i < n; i++ {
		c := name[i]
		if c >= 0x80 {
			return inferRegionSlow(name, true)
		}
		if u := (c | 0x20) - 'a'; u < 26 {
			mask |= 1 << u
		} else if c == '-' {
			mask |= 1 << 27
			if i >= 2 {
				idx := regionTagCodeIdx(name[i-2], name[i-1])
				if idx == 0 {
					return "JP"
				}
				if idx == 13 {
					idx = 6
				}
				if idx < bestTag {
					bestTag = idx
				}
			}
		} else if c == ' ' {
			mask |= 1 << 26
			if i+2 < n {
				if idx := regionTagCodeIdx(name[i+1], name[i+2]); idx < bestTag {
					if idx == 0 {
						return "JP"
					}
					bestTag = idx
				}
			}
		} else if c == '_' {
			mask |= 1 << 28
			if i >= 2 {
				idx := regionTagCodeIdx(name[i-2], name[i-1])
				if idx == 0 {
					return "JP"
				}
				if idx <= 5 && idx < bestTag {
					bestTag = idx
				}
			}
		} else if c == '[' {
			mask |= 1 << 29
			if i+3 < n && name[i+3] == ']' {
				idx := regionTagCodeIdx(name[i+1], name[i+2])
				if idx == 0 {
					return "JP"
				}
				if idx == 13 {
					idx = 6
				}
				if idx < bestTag {
					bestTag = idx
				}
			}
		}
	}
	return resolveASCIIRegion(name, mask, bestTag)
}

func inferRegionASCIIRange(name string, mask uint32, startIdx, endIdx int) string {
	if len(name) > 128 {
		return inferRegionSlow(name, false)
	}
	var upBuf [128]byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c-'a' <= 'z'-'a' {
			c -= 'a' - 'A'
		}
		upBuf[i] = c
	}
	up := unsafe.String(&upBuf[0], len(name))
	for i := startIdx; i < endIdx; i++ {
		r := &regionRules[i]
		if mask&r.fastMaskA != r.fastMaskA && mask&r.fastMaskB != r.fastMaskB && mask&r.fastMaskC != r.fastMaskC {
			continue
		}
		for _, p := range r.asciiUpperPat {
			if mask&p.mask == p.mask && strings.Contains(up, p.pat) {
				return r.code
			}
		}
	}
	return ""
}

func inferRegionSlow(name string, hasNonASCII bool) string {
	up := strings.ToUpper(name)
	for i := range regionRules {
		r := &regionRules[i]
		if hasNonASCII {
			for _, p := range r.unicodePats {
				if strings.Contains(name, p) || strings.Contains(up, p) {
					return r.code
				}
			}
		}
		for _, p := range r.asciiUpperPat {
			if strings.Contains(up, p.pat) {
				return r.code
			}
		}
	}
	return ""
}
