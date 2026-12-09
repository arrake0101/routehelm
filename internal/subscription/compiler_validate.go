package subscription

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
	"unsafe"

	"routehelm/internal/probe"
)

// ValidateSingBox112Config enforces sing-box 1.12+ / 1.14+ structural compliance:
//   - valid JSON with non-empty unique-tagged outbounds;
//   - ZERO `"detour": "direct"` anywhere (fatal in sing-box 1.12+!);
//   - ZERO legacy `block` / `dns` outbound types;
//   - non-empty selector outbounds;
//   - valid detour target references;
//   - mobile TUN inbound enforces MTU == 1400 (or explicitly configured positive MTU <= 1500).
func ValidateSingBox112Config(rawJSON []byte, expectMobileMTU bool) error {
	if validateSingBox112ConfigFast(rawJSON, expectMobileMTU) {
		return nil
	}
	return validateSingBox112ConfigSlow(rawJSON, expectMobileMTU)
}

func validateSingBox112ConfigSlow(rawJSON []byte, expectMobileMTU bool) error {
	var doc map[string]any
	if err := json.Unmarshal(rawJSON, &doc); err != nil {
		return fmt.Errorf("invalid sing-box JSON: %w", err)
	}
	if err := checkNoDirectDetour(doc); err != nil {
		return err
	}
	rawOutbounds, ok := doc["outbounds"].([]any)
	if !ok || len(rawOutbounds) == 0 {
		return errors.New("sing-box config must contain at least one outbound")
	}
	tags := make(map[string]bool, len(rawOutbounds))
	for i, item := range rawOutbounds {
		ob, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("outbound[%d] must be an object", i)
		}
		tp := strings.ToLower(strings.TrimSpace(strFromAny(ob["type"])))
		tag := strings.TrimSpace(strFromAny(ob["tag"]))
		if tag == "" {
			return fmt.Errorf("outbound[%d] missing tag", i)
		}
		if tags[tag] {
			return fmt.Errorf("duplicate outbound tag %q", tag)
		}
		tags[tag] = true
		if tp == "block" || tp == "dns" {
			return fmt.Errorf("outbound %q uses deprecated sing-box 1.11 type %q (use route rule action instead)", tag, tp)
		}
		if tp == "selector" || tp == "urltest" {
			members, _ := ob["outbounds"].([]any)
			if len(members) == 0 {
				return fmt.Errorf("selector outbound %q cannot have empty outbounds list", tag)
			}
		}
	}
	for _, item := range rawOutbounds {
		ob, _ := item.(map[string]any)
		if det := strings.TrimSpace(strFromAny(ob["detour"])); det != "" && !tags[det] {
			return fmt.Errorf("outbound %q references unknown detour tag %q", strFromAny(ob["tag"]), det)
		}
	}
	if dnsObj, ok := doc["dns"].(map[string]any); ok {
		if servers, ok := dnsObj["servers"].([]any); ok {
			for i, item := range servers {
				srv, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if _, hasAddr := srv["address"]; hasAddr {
					return fmt.Errorf(`sing-box 1.14+ violation: dns.servers[%d] uses legacy "address" field (use typed "type"/"server" format instead)`, i)
				}
			}
		}
	}
	if expectMobileMTU {
		if inbs, ok := doc["inbounds"].([]any); ok {
			for _, it := range inbs {
				inb, _ := it.(map[string]any)
				if strings.EqualFold(strFromAny(inb["type"]), "tun") {
					mtu := intFromAny(inb["mtu"])
					if mtu < 1280 || mtu > 1500 {
						return fmt.Errorf("singbox_mobile tun inbound must set mtu in [1280..1500], got %d", mtu)
					}
				}
			}
		}
	}
	return nil
}

var jsonStrClass = func() [256]uint8 {
	var t [256]uint8
	for i := 0; i < 0x20; i++ {
		t[i] = 3
	}
	t['"'] = 1
	t['\\'] = 2
	for i := 0x80; i < 256; i++ {
		t[i] = 4
	}
	return t
}()

type tagSet struct {
	slots    [128]string
	count    int
	overflow map[string]struct{}
}

func tagHash(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

func (ts *tagSet) add(tag string) bool {
	if ts.overflow != nil {
		if _, exists := ts.overflow[tag]; exists {
			return false
		}
		ts.overflow[tag] = struct{}{}
		return true
	}
	idx := tagHash(tag) & 127
	for {
		cur := ts.slots[idx]
		if cur == "" {
			if ts.count >= 80 {
				ts.overflow = make(map[string]struct{}, 128)
				for _, existing := range ts.slots {
					if existing != "" {
						ts.overflow[existing] = struct{}{}
					}
				}
				ts.overflow[tag] = struct{}{}
				ts.count++
				return true
			}
			ts.slots[idx] = tag
			ts.count++
			return true
		}
		if cur == tag {
			return false
		}
		idx = (idx + 1) & 127
	}
}

func (ts *tagSet) has(tag string) bool {
	if ts.overflow != nil {
		_, ok := ts.overflow[tag]
		return ok
	}
	idx := tagHash(tag) & 127
	for {
		cur := ts.slots[idx]
		if cur == "" {
			return false
		}
		if cur == tag {
			return true
		}
		idx = (idx + 1) & 127
	}
}

type singBox112Scanner struct {
	b     []byte
	pos   int
	depth int
}

const maxSingBoxScanDepth = 512

func validateSingBox112ConfigFast(rawJSON []byte, expectMobileMTU bool) bool {
	s := singBox112Scanner{b: rawJSON}
	s.skipWS()
	if s.pos >= len(s.b) || s.b[s.pos] != '{' {
		return false
	}
	s.pos++
	s.skipWS()
	if s.pos >= len(s.b) || s.b[s.pos] == '}' {
		return false
	}

	var (
		badDetour, badDownloadDetour, badExtUIDetour bool
		sawOutbounds, sawDNS, sawInbounds            bool
		outboundCount                                int
		tags                                         tagSet
		detours                                      []string
	)

	for {
		s.skipWS()
		key, failed := s.readString()
		if failed {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) || s.b[s.pos] != ':' {
			return false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}

		switch key {
		case "outbounds":
			if sawOutbounds || s.b[s.pos] != '[' {
				return false
			}
			sawOutbounds = true
			var ok bool
			outboundCount, detours, ok = s.scanOutboundsArray(&tags, detours)
			if !ok {
				return false
			}
		case "dns":
			if sawDNS {
				return false
			}
			sawDNS = true
			if !s.scanDNSValue() {
				return false
			}
		case "inbounds":
			if sawInbounds {
				return false
			}
			sawInbounds = true
			if expectMobileMTU && s.b[s.pos] == '[' {
				if !s.scanMobileInboundsArray() {
					return false
				}
			} else if !s.scanValueForDetour() {
				return false
			}
		case "detour", "download_detour", "external_ui_download_detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			switch key {
			case "detour":
				badDetour = isBad
			case "download_detour":
				badDownloadDetour = isBad
			case "external_ui_download_detour":
				badExtUIDetour = isBad
			}
		default:
			if !s.scanValueForDetour() {
				return false
			}
		}

		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != '}' {
			return false
		}
		s.pos++
		break
	}

	s.skipWS()
	if s.pos != len(s.b) {
		return false
	}
	if badDetour || badDownloadDetour || badExtUIDetour {
		return false
	}
	if !sawOutbounds || outboundCount == 0 {
		return false
	}
	for _, det := range detours {
		if !tags.has(det) {
			return false
		}
	}
	return true
}

func (s *singBox112Scanner) skipWS() {
	if s.pos < len(s.b) && s.b[s.pos] > ' ' {
		return
	}
	s.skipWSSlow()
}

func (s *singBox112Scanner) skipWSSlow() {
	b := s.b
	i := s.pos
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	s.pos = i
}

func isJSONHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func (s *singBox112Scanner) skipString() bool {
	b := s.b
	start := s.pos
	if start >= len(b) || b[start] != '"' {
		return false
	}
	i := start + 1
	for i < len(b) && jsonStrClass[b[i]] == 0 {
		i++
	}
	if i < len(b) && b[i] == '"' {
		s.pos = i + 1
		return true
	}
	return s.skipStringSlow(start+1, i)
}

func (s *singBox112Scanner) skipStringSlow(start, i int) bool {
	b := s.b
	hasNonASCII := false
	for i < len(b) {
		cls := jsonStrClass[b[i]]
		if cls == 0 {
			i++
			continue
		}
		if cls == 1 {
			if hasNonASCII && !utf8.Valid(b[start:i]) {
				return false
			}
			s.pos = i + 1
			return true
		}
		if cls == 4 {
			hasNonASCII = true
			i++
			continue
		}
		if cls == 3 {
			return false
		}
		i++
		if i >= len(b) {
			return false
		}
		switch b[i] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i++
		case 'u':
			if i+4 >= len(b) || !isJSONHex(b[i+1]) || !isJSONHex(b[i+2]) || !isJSONHex(b[i+3]) || !isJSONHex(b[i+4]) {
				return false
			}
			i += 5
		default:
			return false
		}
	}
	return false
}

func (s *singBox112Scanner) skipNumber() bool {
	b := s.b
	i := s.pos
	start := i
	if i < len(b) && b[i] == '-' {
		i++
	}
	if i >= len(b) {
		return false
	}
	if b[i] == '0' {
		i++
	} else if b[i] >= '1' && b[i] <= '9' {
		i++
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(b) && b[i] == '.' {
		i++
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	hasExp := false
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		hasExp = true
		i++
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			i++
		}
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	if hasExp || i-start > 300 {
		if _, err := strconv.ParseFloat(string(b[start:i]), 64); err != nil {
			return false
		}
	}
	s.pos = i
	return true
}

func (s *singBox112Scanner) skipNull() bool {
	b := s.b
	i := s.pos
	if i+4 <= len(b) && b[i] == 'n' && b[i+1] == 'u' && b[i+2] == 'l' && b[i+3] == 'l' {
		s.pos = i + 4
		return true
	}
	return false
}

func (s *singBox112Scanner) skipLiteral() bool {
	b := s.b
	i := s.pos
	switch b[i] {
	case 't':
		if i+4 <= len(b) && b[i+1] == 'r' && b[i+2] == 'u' && b[i+3] == 'e' {
			s.pos = i + 4
			return true
		}
	case 'f':
		if i+5 <= len(b) && b[i+1] == 'a' && b[i+2] == 'l' && b[i+3] == 's' && b[i+4] == 'e' {
			s.pos = i + 5
			return true
		}
	case 'n':
		return s.skipNull()
	}
	return false
}

func (s *singBox112Scanner) readString() (string, bool) {
	b := s.b
	start := s.pos
	if start >= len(b) || b[start] != '"' {
		return "", true
	}
	i := start + 1
	for i < len(b) && jsonStrClass[b[i]] == 0 {
		i++
	}
	if i < len(b) && b[i] == '"' {
		s.pos = i + 1
		if i == start+1 {
			return "", false
		}
		return unsafe.String(&b[start+1], i-start-1), false
	}
	return s.readStringSlow(start, i)
}

func (s *singBox112Scanner) readStringSlow(start, i int) (string, bool) {
	b := s.b
	hasEscape := false
	hasNonASCII := false
	for i < len(b) {
		cls := jsonStrClass[b[i]]
		if cls == 0 {
			i++
			continue
		}
		if cls == 1 {
			s.pos = i + 1
			if !hasEscape {
				if i == start+1 {
					return "", false
				}
				inner := b[start+1 : i]
				if !hasNonASCII || utf8.Valid(inner) {
					return unsafe.String(&inner[0], len(inner)), false
				}
				return "", true
			}
			var out string
			if err := json.Unmarshal(b[start:i+1], &out); err != nil {
				return "", true
			}
			return out, false
		}
		if cls == 4 {
			hasNonASCII = true
			i++
			continue
		}
		if cls == 3 {
			return "", true
		}
		hasEscape = true
		i++
		if i >= len(b) {
			return "", true
		}
		switch b[i] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i++
		case 'u':
			if i+4 >= len(b) || !isJSONHex(b[i+1]) || !isJSONHex(b[i+2]) || !isJSONHex(b[i+3]) || !isJSONHex(b[i+4]) {
				return "", true
			}
			i += 5
		default:
			return "", true
		}
	}
	return "", true
}

func (s *singBox112Scanner) scanDetourFieldValue() (isBad bool, ok bool) {
	if s.pos < len(s.b) && s.b[s.pos] == '"' {
		val, failed := s.readString()
		if failed {
			return false, false
		}
		return isDirectDetourValue(val), true
	}
	return false, s.scanValueForDetour()
}

func (s *singBox112Scanner) scanValueForDetour() bool {
	s.skipWS()
	if s.pos >= len(s.b) {
		return false
	}
	c := s.b[s.pos]
	if c == '"' {
		return s.skipString()
	}
	if c == '{' {
		return s.scanObjectForDetour()
	}
	if c == '[' {
		return s.scanArrayForDetour()
	}
	if c == '-' || (c >= '0' && c <= '9') {
		return s.skipNumber()
	}
	return s.skipLiteral()
}

func (s *singBox112Scanner) scanArrayForDetour() bool {
	s.depth++
	if s.depth > maxSingBoxScanDepth {
		return false
	}
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == ']' {
		s.pos++
		s.depth--
		return true
	}
	for {
		if !s.scanValueForDetour() {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != ']' {
			return false
		}
		s.pos++
		s.depth--
		return true
	}
}

func (s *singBox112Scanner) scanObjectForDetour() bool {
	s.depth++
	if s.depth > maxSingBoxScanDepth {
		return false
	}
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == '}' {
		s.pos++
		s.depth--
		return true
	}
	var badDetour, badDownloadDetour, badExtUIDetour bool
	for {
		s.skipWS()
		key, failed := s.readString()
		if failed {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) || s.b[s.pos] != ':' {
			return false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}

		switch detourKeyKind(key) {
		case 1:
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDetour = isBad
		case 2:
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDownloadDetour = isBad
		case 3:
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badExtUIDetour = isBad
		default:
			if !s.scanValueForDetour() {
				return false
			}
		}

		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != '}' {
			return false
		}
		s.pos++
		break
	}
	s.depth--
	return !(badDetour || badDownloadDetour || badExtUIDetour)
}

func (s *singBox112Scanner) scanOutboundsArray(tags *tagSet, detours []string) (int, []string, bool) {
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == ']' {
		s.pos++
		return 0, detours, true
	}
	count := 0
	for {
		s.skipWS()
		if s.pos >= len(s.b) || s.b[s.pos] != '{' {
			return 0, detours, false
		}
		var det string
		var ok bool
		det, ok = s.scanOutboundObject(tags)
		if !ok {
			return 0, detours, false
		}
		if det != "" {
			detours = append(detours, det)
		}
		count++
		s.skipWS()
		if s.pos >= len(s.b) {
			return 0, detours, false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != ']' {
			return 0, detours, false
		}
		s.pos++
		return count, detours, true
	}
}

func (s *singBox112Scanner) scanOutboundObject(tags *tagSet) (string, bool) {
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == '}' {
		s.pos++
		return "", false
	}
	var (
		badDetour, badDownloadDetour, badExtUIDetour bool
		obType, obTag, obDetour                      string
		hasMembers                                   bool
	)
	for {
		s.skipWS()
		key, failed := s.readString()
		if failed {
			return "", false
		}
		s.skipWS()
		if s.pos >= len(s.b) || s.b[s.pos] != ':' {
			return "", false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.b) {
			return "", false
		}

		switch key {
		case "type":
			switch s.b[s.pos] {
			case '"':
				v, f := s.readString()
				if f {
					return "", false
				}
				obType = v
			case 'n':
				if !s.skipNull() {
					return "", false
				}
				obType = ""
			default:
				return "", false
			}
		case "tag":
			switch s.b[s.pos] {
			case '"':
				v, f := s.readString()
				if f {
					return "", false
				}
				obTag = v
			case 'n':
				if !s.skipNull() {
					return "", false
				}
				obTag = ""
			default:
				return "", false
			}
		case "detour":
			switch s.b[s.pos] {
			case '"':
				v, f := s.readString()
				if f {
					return "", false
				}
				obDetour = v
				badDetour = isDirectDetourValue(v)
			case 'n':
				if !s.skipNull() {
					return "", false
				}
				obDetour = ""
				badDetour = false
			default:
				return "", false
			}
		case "download_detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return "", false
			}
			badDownloadDetour = isBad
		case "external_ui_download_detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return "", false
			}
			badExtUIDetour = isBad
		case "outbounds":
			if s.b[s.pos] == '[' {
				n, ok := s.scanCountedArrayForDetour()
				if !ok {
					return "", false
				}
				hasMembers = n > 0
			} else {
				hasMembers = false
				if !s.scanValueForDetour() {
					return "", false
				}
			}
		default:
			if !s.scanValueForDetour() {
				return "", false
			}
		}

		s.skipWS()
		if s.pos >= len(s.b) {
			return "", false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != '}' {
			return "", false
		}
		s.pos++
		break
	}

	if badDetour || badDownloadDetour || badExtUIDetour {
		return "", false
	}
	tag := trimSpaceFast(obTag)
	if tag == "" || !tags.add(tag) {
		return "", false
	}

	tp := trimSpaceFast(obType)
	switch len(tp) {
	case 3:
		if (tp[0]|0x20) == 'd' && (tp[1]|0x20) == 'n' && (tp[2]|0x20) == 's' {
			return "", false
		}
	case 5:
		if (tp[0]|0x20) == 'b' && (tp[1]|0x20) == 'l' && (tp[2]|0x20) == 'o' && (tp[3]|0x20) == 'c' && (tp[4]|0x20) == 'k' {
			return "", false
		}
	case 7:
		if tp[4] >= 0x80 && strings.ToLower(tp) == "block" {
			return "", false
		}
		if !hasMembers && (tp[0]|0x20) == 'u' && (tp[1]|0x20) == 'r' && (tp[2]|0x20) == 'l' && (tp[3]|0x20) == 't' && (tp[4]|0x20) == 'e' && (tp[5]|0x20) == 's' && (tp[6]|0x20) == 't' {
			return "", false
		}
	case 8:
		if !hasMembers && (tp[0]|0x20) == 's' && (tp[1]|0x20) == 'e' && (tp[2]|0x20) == 'l' && (tp[3]|0x20) == 'e' && (tp[4]|0x20) == 'c' && (tp[5]|0x20) == 't' && (tp[6]|0x20) == 'o' && (tp[7]|0x20) == 'r' {
			return "", false
		}
	}
	if obDetour != "" {
		return trimSpaceFast(obDetour), true
	}
	return "", true
}

func (s *singBox112Scanner) scanCountedArrayForDetour() (int, bool) {
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == ']' {
		s.pos++
		return 0, true
	}
	count := 0
	for {
		if !s.scanValueForDetour() {
			return 0, false
		}
		count++
		s.skipWS()
		if s.pos >= len(s.b) {
			return 0, false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != ']' {
			return 0, false
		}
		s.pos++
		return count, true
	}
}

func (s *singBox112Scanner) scanDNSValue() bool {
	if s.pos >= len(s.b) || s.b[s.pos] != '{' {
		return s.scanValueForDetour()
	}
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == '}' {
		s.pos++
		return true
	}
	var badDetour, badDownloadDetour, badExtUIDetour, sawServers bool
	for {
		s.skipWS()
		key, failed := s.readString()
		if failed {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) || s.b[s.pos] != ':' {
			return false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}

		switch key {
		case "servers":
			if sawServers {
				return false
			}
			sawServers = true
			if s.b[s.pos] == '[' {
				if !s.scanDNSServersArray() {
					return false
				}
			} else if !s.scanValueForDetour() {
				return false
			}
		case "detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDetour = isBad
		case "download_detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDownloadDetour = isBad
		case "external_ui_download_detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badExtUIDetour = isBad
		default:
			if !s.scanValueForDetour() {
				return false
			}
		}

		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != '}' {
			return false
		}
		s.pos++
		break
	}
	return !(badDetour || badDownloadDetour || badExtUIDetour)
}

func (s *singBox112Scanner) scanDNSServersArray() bool {
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == ']' {
		s.pos++
		return true
	}
	for {
		s.skipWS()
		if s.pos < len(s.b) && s.b[s.pos] == '{' {
			if !s.scanDNSServerObject() {
				return false
			}
		} else if !s.scanValueForDetour() {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != ']' {
			return false
		}
		s.pos++
		return true
	}
}

func (s *singBox112Scanner) scanDNSServerObject() bool {
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == '}' {
		s.pos++
		return true
	}
	var badDetour, badDownloadDetour, badExtUIDetour bool
	for {
		s.skipWS()
		key, failed := s.readString()
		if failed {
			return false
		}
		if key == "address" {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) || s.b[s.pos] != ':' {
			return false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}

		switch detourKeyKind(key) {
		case 1:
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDetour = isBad
		case 2:
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDownloadDetour = isBad
		case 3:
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badExtUIDetour = isBad
		default:
			if !s.scanValueForDetour() {
				return false
			}
		}

		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != '}' {
			return false
		}
		s.pos++
		break
	}
	return !(badDetour || badDownloadDetour || badExtUIDetour)
}

func (s *singBox112Scanner) scanMobileInboundsArray() bool {
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == ']' {
		s.pos++
		return true
	}
	for {
		s.skipWS()
		if s.pos < len(s.b) && s.b[s.pos] == '{' {
			if !s.scanMobileInboundObject() {
				return false
			}
		} else if !s.scanValueForDetour() {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != ']' {
			return false
		}
		s.pos++
		return true
	}
}

func (s *singBox112Scanner) scanMobileInboundObject() bool {
	s.pos++
	s.skipWS()
	if s.pos < len(s.b) && s.b[s.pos] == '}' {
		s.pos++
		return true
	}
	var (
		badDetour, badDownloadDetour, badExtUIDetour bool
		inbType                                      string
		inbMTU                                       int
	)
	for {
		s.skipWS()
		key, failed := s.readString()
		if failed {
			return false
		}
		s.skipWS()
		if s.pos >= len(s.b) || s.b[s.pos] != ':' {
			return false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}

		switch key {
		case "type":
			switch s.b[s.pos] {
			case '"':
				v, f := s.readString()
				if f {
					return false
				}
				inbType = v
			case 'n':
				if !s.skipNull() {
					return false
				}
				inbType = ""
			default:
				return false
			}
		case "mtu":
			c := s.b[s.pos]
			if c == '"' {
				v, f := s.readString()
				if f {
					return false
				}
				n, _ := strconv.Atoi(trimSpaceFast(v))
				inbMTU = n
			} else if c == '-' || (c >= '0' && c <= '9') {
				start := s.pos
				if !s.skipNumber() {
					return false
				}
				inbMTU = parseJSONNumberToInt(s.b[start:s.pos])
			} else {
				inbMTU = 0
				if !s.scanValueForDetour() {
					return false
				}
			}
		case "detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDetour = isBad
		case "download_detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badDownloadDetour = isBad
		case "external_ui_download_detour":
			isBad, ok := s.scanDetourFieldValue()
			if !ok {
				return false
			}
			badExtUIDetour = isBad
		default:
			if !s.scanValueForDetour() {
				return false
			}
		}

		s.skipWS()
		if s.pos >= len(s.b) {
			return false
		}
		c := s.b[s.pos]
		if c == ',' {
			s.pos++
			continue
		}
		if c != '}' {
			return false
		}
		s.pos++
		break
	}
	if badDetour || badDownloadDetour || badExtUIDetour {
		return false
	}
	if len(inbType) == 3 && (inbType[0]|0x20) == 't' && (inbType[1]|0x20) == 'u' && (inbType[2]|0x20) == 'n' {
		if inbMTU < 1280 || inbMTU > 1500 {
			return false
		}
	}
	return true
}

func trimSpaceFast(s string) string {
	if len(s) == 0 {
		return s
	}
	if s[0] > ' ' && s[0] < 0x80 && s[len(s)-1] > ' ' && s[len(s)-1] < 0x80 {
		return s
	}
	return strings.TrimSpace(s)
}

func detourKeyKind(key string) int {
	switch len(key) {
	case 6:
		if key == "detour" {
			return 1
		}
	case 15:
		if key == "download_detour" {
			return 2
		}
	case 27:
		if key == "external_ui_download_detour" {
			return 3
		}
	}
	return 0
}

func isDirectDetourValue(val string) bool {
	if len(val) < 6 {
		return false
	}
	if len(val) > 6 {
		val = trimSpaceFast(val)
		if len(val) != 6 {
			return false
		}
	}
	return (val[0]|0x20) == 'd' &&
		(val[1]|0x20) == 'i' &&
		(val[2]|0x20) == 'r' &&
		(val[3]|0x20) == 'e' &&
		(val[4]|0x20) == 'c' &&
		(val[5]|0x20) == 't'
}

func parseJSONNumberToInt(raw []byte) int {
	if len(raw) > 0 && len(raw) <= 15 {
		n := 0
		simple := true
		for _, c := range raw {
			if c < '0' || c > '9' {
				simple = false
				break
			}
			n = n*10 + int(c-'0')
		}
		if simple {
			return n
		}
	}
	f, err := strconv.ParseFloat(string(raw), 64)
	if err != nil {
		return 0
	}
	return int(f)
}

func checkNoDirectDetour(v any) error {
	switch x := v.(type) {
	case map[string]any:
		for _, key := range []string{"detour", "download_detour", "external_ui_download_detour"} {
			if det, ok := x[key].(string); ok {
				if strings.EqualFold(strings.TrimSpace(det), "direct") {
					return fmt.Errorf(`sing-box 1.12+ violation: forbidden %q: "direct" detected`, key)
				}
			}
		}
		for _, child := range x {
			if err := checkNoDirectDetour(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range x {
			if err := checkNoDirectDetour(child); err != nil {
				return err
			}
		}
	}
	return nil
}

const maxSingBoxValidationCacheEntries = 32

var (
	singBoxCheckCacheMu    sync.RWMutex
	singBoxCheckCache      = make(map[[32]byte]struct{}, maxSingBoxValidationCacheEntries)
	singBoxCheckCacheOrder [][32]byte
)

func computeSingBoxCheckCacheKey(binPath string, size, modTimeNano int64, rawJSON []byte) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(binPath))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strconv.FormatInt(size, 10)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strconv.FormatInt(modTimeNano, 10)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(rawJSON)
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func runCachedSingBoxValidationGate(
	ctx context.Context,
	rawJSON []byte,
	expectMobileMTU bool,
	homeDir string,
	customSingBoxPath string,
	scrubFn func(string, ...string) string,
	extraSecrets []string,
) (mode string, ok bool, message string) {
	if err := ValidateSingBox112Config(rawJSON, expectMobileMTU); err != nil {
		return "builtin", false, err.Error()
	}
	bin, src := probe.ResolveSingBoxBinary(homeDir, customSingBoxPath)
	if strings.TrimSpace(bin) == "" {
		return "builtin", true, "Validated with built-in sing-box 1.12+ compliance checker (local sing-box binary not found)"
	}

	var (
		cacheKey   [32]byte
		hasStatKey bool
	)
	if st, err := os.Stat(bin); err == nil && !st.IsDir() {
		cacheKey = computeSingBoxCheckCacheKey(bin, st.Size(), st.ModTime().UnixNano(), rawJSON)
		hasStatKey = true
		singBoxCheckCacheMu.RLock()
		_, hit := singBoxCheckCache[cacheKey]
		singBoxCheckCacheMu.RUnlock()
		if hit {
			return "sing-box", true, fmt.Sprintf("Verified by cached `sing-box check -c` (%s)", src)
		}
	}

	mode, ok, message = runSingBoxValidationGate(ctx, rawJSON, expectMobileMTU, homeDir, customSingBoxPath, scrubFn, extraSecrets)
	if ok && mode == "sing-box" && hasStatKey {
		singBoxCheckCacheMu.Lock()
		if _, exists := singBoxCheckCache[cacheKey]; !exists {
			if len(singBoxCheckCacheOrder) >= maxSingBoxValidationCacheEntries {
				evict := singBoxCheckCacheOrder[0]
				singBoxCheckCacheOrder = singBoxCheckCacheOrder[1:]
				delete(singBoxCheckCache, evict)
			}
			singBoxCheckCache[cacheKey] = struct{}{}
			singBoxCheckCacheOrder = append(singBoxCheckCacheOrder, cacheKey)
		}
		singBoxCheckCacheMu.Unlock()
	}
	return mode, ok, message
}
