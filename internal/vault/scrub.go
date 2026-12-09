package vault

import (
	"bytes"
	"fmt"

	"routehelm/internal/lazyre"
	"sort"
	"strings"
	"unicode/utf8"
)

const RedactedPlaceholder = "[REDACTED_SECRET]"

type scrubSnapshot struct {
	sorted   []string
	bytes    [][]byte
	replacer *strings.Replacer
	minLen   int
	maxLen   int
	step     int
	bloom    [512]uint64
}

func trigramHash(a, b, c byte) uint32 {
	v := uint32(a) | uint32(b)<<8 | uint32(c)<<16
	return (v * 0x9e3779b1) >> 17
}

func (v *Vault) loadScrubSnapshot() *scrubSnapshot {
	if v == nil {
		return nil
	}
	active := v.activeSnap.Load()
	if v.ephemeralScrubCount.Load() == 0 {
		return active
	}
	return v.loadCombinedSnapshot(active)
}

func (v *Vault) loadCombinedSnapshot(active *scrubSnapshot) *scrubSnapshot {
	return v.getCombinedSnapshot(active, v.getEphemeralScrubSnapshot())
}

type mergedScrubCache struct {
	active *scrubSnapshot
	eph    *scrubSnapshot
	merged *scrubSnapshot
}

func (v *Vault) getCombinedSnapshot(active, eph *scrubSnapshot) *scrubSnapshot {
	if active == nil {
		return eph
	}
	if eph == nil {
		return active
	}
	if v != nil {
		if mc := v.mergedSnap.Load(); mc != nil && mc.active == active && mc.eph == eph {
			return mc.merged
		}
	}
	combined := make([]string, 0, len(active.sorted)+len(eph.sorted))
	combined = append(combined, active.sorted...)
	combined = append(combined, eph.sorted...)
	merged := buildScrubSnapshot(combined)
	if v != nil {
		v.mergedSnap.Store(&mergedScrubCache{active: active, eph: eph, merged: merged})
	}
	return merged
}

func buildScrubSnapshot(secrets []string) *scrubSnapshot {
	if len(secrets) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(secrets))
	sorted := make([]string, 0, len(secrets))
	for _, s := range secrets {
		if len(s) < 4 {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		sorted = append(sorted, s)
	}
	if len(sorted) == 0 {
		return nil
	}
	sort.Slice(sorted, func(i, j int) bool {
		if len(sorted[i]) != len(sorted[j]) {
			return len(sorted[i]) > len(sorted[j])
		}
		return sorted[i] < sorted[j]
	})
	rawBytes := make([][]byte, len(sorted))
	pairs := make([]string, 0, len(sorted)*2)
	maxLen := len(sorted[0])
	minLen := len(sorted[len(sorted)-1])
	step := minLen - 2
	snap := &scrubSnapshot{
		sorted: sorted,
		bytes:  rawBytes,
		minLen: minLen,
		maxLen: maxLen,
		step:   step,
	}
	for i, s := range sorted {
		rawBytes[i] = []byte(s)
		pairs = append(pairs, s, RedactedPlaceholder)
		for j := 0; j < step; j++ {
			h := trigramHash(s[j], s[j+1], s[j+2])
			snap.bloom[h>>6] |= 1 << (h & 63)
		}
	}
	snap.replacer = strings.NewReplacer(pairs...)
	return snap
}

func (s *scrubSnapshot) mayContain(text string) bool {
	if s == nil || len(text) < s.minLen {
		return false
	}
	return s.mayContainChecked(text)
}

func (s *scrubSnapshot) mayContainChecked(text string) bool {
	step := s.step
	for i := step - 1; i+2 < len(text); i += step {
		h := ((uint32(text[i]) | uint32(text[i+1])<<8 | uint32(text[i+2])<<16) * 0x9e3779b1) >> 17
		if s.bloom[h>>6]&(1<<(h&63)) != 0 {
			return true
		}
	}
	return false
}

func (s *scrubSnapshot) mayContainBytes(data []byte) bool {
	if s == nil || len(data) < s.minLen {
		return false
	}
	step := s.step
	limit := len(data) - 2
	for i := step - 1; i < limit; i += step {
		h := trigramHash(data[i], data[i+1], data[i+2])
		if s.bloom[h>>6]&(1<<(h&63)) != 0 {
			return true
		}
	}
	return false
}

func (s *scrubSnapshot) replaceString(text string) string {
	if !s.mayContain(text) {
		return text
	}
	if len(s.sorted) <= 16 {
		matched := false
		for _, sec := range s.sorted {
			if strings.Contains(text, sec) {
				matched = true
				break
			}
		}
		if !matched {
			return text
		}
	}
	return s.replacer.Replace(text)
}

func indexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 || len(s) < n {
		return -1
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func containsASCIIFold(s, lowerNeedle string) bool {
	return indexASCIIFold(s, lowerNeedle) >= 0
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func hasWordIsFold(s string) bool {
	if len(s) < 4 {
		return false
	}
	for i := 1; i <= len(s)-3; i++ {
		if (s[i]|0x20) != 'i' || (s[i+1]|0x20) != 's' {
			continue
		}
		if isASCIIWhitespace(s[i-1]) && isASCIIWhitespace(s[i+2]) {
			return true
		}
	}
	return false
}

const (
	cmNonASCII uint64 = 1 << iota
	cmColon
	cmEqual
	cmAt
	cmBrace
	cmUnderscore
	cmDash
	cmSlash
	cmSpace
	cmBackslash
	cmQuote
	cmLowV
	cmLowX

	cmA
	cmB
	cmC
	cmD
	cmE
	cmG
	cmH
	cmI
	cmK
	cmN
	cmO
	cmP
	cmR
	cmS
	cmT
	cmU
	cmW
	cmY
	cmZ

	cmUA
	cmUB
	cmUC
	cmUD
	cmUE
	cmUG
	cmUH
	cmUI
	cmUK
	cmUN
	cmUO
	cmUP
	cmUR
	cmUS
	cmUT
	cmUU
	cmUW
	cmUY
	cmUZ

	cmLowA
	cmLowC
	cmLowF
	cmLowG
	cmLowK
	cmLowM
	cmLowS
	cmLowT
	cmLowZ
)

const (
	cmAnyPossibleTrigger = cmNonASCII | cmBrace | cmUnderscore | cmAt |
		cmA | cmB | cmC | cmK | cmP | cmS | cmLowV | cmLowX
	cmOtherTriggers = cmNonASCII | cmBrace | cmUnderscore | cmAt |
		cmA | cmI | cmN | cmR | cmW | cmD | cmLowV | cmLowX

	cmMaskVault        = cmLowV | cmLowA | cmU | cmLowT | cmColon | cmSlash
	cmMaskCred         = cmLowC | cmR | cmE | cmD | cmUnderscore
	cmMaskPEM          = cmDash | cmB | cmE | cmG | cmI | cmN | cmSpace
	cmUpperPEM         = cmUB | cmUE | cmUG | cmUI | cmUN
	cmMaskURL          = cmColon | cmSlash | cmAt
	cmMaskBearer       = cmB | cmE | cmA | cmR | cmSpace
	cmUpperBearer      = cmUB | cmUE | cmUA | cmUR
	cmMaskKVAuth       = cmA | cmU | cmT | cmH | cmO | cmR | cmI | cmZ | cmN
	cmMaskAuthHeader   = cmMaskKVAuth | cmColon | cmSpace
	cmUpperAuth        = cmUA | cmUU | cmUT | cmUH | cmUO | cmUR | cmUI | cmUZ | cmUN
	cmMaskCookie       = cmC | cmO | cmK | cmI | cmE
	cmMaskCookieHeader = cmMaskCookie | cmColon
	cmUpperCookie      = cmUC | cmUO | cmUK | cmUI | cmUE

	cmMaskTokSK    = cmLowS | cmLowK | cmDash
	cmMaskTokGHP   = cmLowG | cmH | cmP | cmUnderscore
	cmMaskTokGHPat = cmLowG | cmI | cmLowT | cmH | cmU | cmB | cmUnderscore | cmP | cmLowA
	cmMaskTokAIza  = cmUA | cmUI | cmLowZ | cmLowA
	cmMaskTokCFAT  = cmLowC | cmLowF | cmLowA | cmLowT | cmUnderscore
	cmMaskTokXoxb  = cmLowX | cmO | cmB | cmDash
	cmMaskTokKM    = cmLowK | cmLowM | cmUnderscore

	cmMaskWordIs   = cmSpace | cmI | cmS
	cmMaskEscQuote = cmBackslash | cmQuote

	cmMaskKVPass   = cmP | cmA | cmS
	cmUpperPass    = cmUP | cmUA | cmUS
	cmMaskKVPwd    = cmP | cmW | cmD
	cmUpperPwd     = cmUP | cmUW | cmUD
	cmMaskKVSecret = cmS | cmE | cmC | cmR | cmT
	cmUpperSecret  = cmUS | cmUE | cmUC | cmUR | cmUT
	cmMaskKVKey    = cmK | cmE | cmY
	cmUpperKey     = cmUK | cmUE | cmUY
	cmMaskKVToken  = cmT | cmO | cmK | cmE | cmN
	cmUpperToken   = cmUT | cmUO | cmUK | cmUE | cmUN
)

var scrubCharMask = func() [256]uint64 {
	var t [256]uint64
	for b := 0x80; b < 256; b++ {
		t[b] = cmNonASCII
	}
	t[':'] = cmColon
	t['='] = cmEqual
	t['@'] = cmAt
	t['{'] = cmBrace
	t['_'] = cmUnderscore
	t['-'] = cmDash
	t['/'] = cmSlash
	t[' '] = cmSpace
	t['\t'] = cmSpace
	t['\n'] = cmSpace
	t['\r'] = cmSpace
	t['\f'] = cmSpace
	t['\v'] = cmSpace
	t['\\'] = cmBackslash
	t['"'] = cmQuote

	t['a'], t['A'] = cmA|cmLowA, cmA|cmUA
	t['b'], t['B'] = cmB, cmB|cmUB
	t['c'], t['C'] = cmC|cmLowC, cmC|cmUC
	t['d'], t['D'] = cmD, cmD|cmUD
	t['e'], t['E'] = cmE, cmE|cmUE
	t['f'] = cmLowF
	t['g'], t['G'] = cmG|cmLowG, cmG|cmUG
	t['h'], t['H'] = cmH, cmH|cmUH
	t['i'], t['I'] = cmI, cmI|cmUI
	t['k'], t['K'] = cmK|cmLowK, cmK|cmUK
	t['m'] = cmLowM
	t['n'], t['N'] = cmN, cmN|cmUN
	t['o'], t['O'] = cmO, cmO|cmUO
	t['p'], t['P'] = cmP, cmP|cmUP
	t['r'], t['R'] = cmR, cmR|cmUR
	t['s'], t['S'] = cmS|cmLowS, cmS|cmUS
	t['t'], t['T'] = cmT|cmLowT, cmT|cmUT
	t['u'], t['U'] = cmU, cmU|cmUU
	t['v'] = cmLowV
	t['w'], t['W'] = cmW, cmW|cmUW
	t['x'] = cmLowX
	t['y'], t['Y'] = cmY, cmY|cmUY
	t['z'], t['Z'] = cmZ|cmLowZ, cmZ|cmUZ
	return t
}()

func scanScrubMask(s string) uint64 {
	var mask uint64
	i := 0
	for n := len(s) - 3; i < n; i += 4 {
		mask |= (scrubCharMask[s[i+3]] | scrubCharMask[s[i+2]]) | (scrubCharMask[s[i+1]] | scrubCharMask[s[i]])
	}
	for ; i < len(s); i++ {
		mask |= scrubCharMask[s[i]]
	}
	return mask
}

func containsASCIIFoldMasked(s, lowerNeedle string, mask, upperBits uint64) bool {
	if mask&upperBits == 0 {
		return strings.Contains(s, lowerNeedle)
	}
	return containsASCIIFold(s, lowerNeedle)
}

func hasSKDash(s string) bool {
	for i := 1; i+1 < len(s); {
		off := strings.IndexByte(s[i:len(s)-1], 'k')
		if off < 0 {
			return false
		}
		pos := i + off
		if s[pos-1] == 's' && s[pos+1] == '-' {
			return true
		}
		i = pos + 1
	}
	return false
}

func hasKeyLower(s string) bool {
	for i := 0; i+2 < len(s); {
		off := strings.IndexByte(s[i:len(s)-2], 'k')
		if off < 0 {
			return false
		}
		pos := i + off
		if s[pos+1] == 'e' && s[pos+2] == 'y' {
			return true
		}
		i = pos + 1
	}
	return false
}

func hasSKDashOrKeyLower(s string) (sk, key bool) {
	n := len(s)
	for i := 0; i < n-1; {
		off := strings.IndexByte(s[i:n-1], 'k')
		if off < 0 {
			return sk, key
		}
		pos := i + off
		if !sk && pos > 0 && s[pos-1] == 's' && s[pos+1] == '-' {
			sk = true
			if key {
				return true, true
			}
		}
		if !key && pos+2 < n && s[pos+1] == 'e' && s[pos+2] == 'y' {
			key = true
			if sk {
				return true, true
			}
		}
		i = pos + 1
	}
	return sk, key
}

type scrubTriggerFlags uint16

const (
	trigVaultHandle scrubTriggerFlags = 1 << iota
	trigLegacyCred
	trigAirlock
	trigPEM
	trigURLCreds
	trigAuthHeader
	trigCookieHeader
	trigKnownToken
	trigEscapedKV
	trigKVSecret
	trigCJKPassword

	trigPreserveAll = trigVaultHandle | trigLegacyCred | trigAirlock
)

func matchScrubTriggers(s string, mask uint64, includeKVHeuristics bool) scrubTriggerFlags {
	if mask&cmAnyPossibleTrigger == 0 {
		return 0
	}
	if mask&cmOtherTriggers == 0 {
		wantSK := mask&cmMaskTokSK == cmMaskTokSK
		wantKey := includeKVHeuristics && mask&(cmColon|cmEqual) != 0 && mask&cmMaskKVKey == cmMaskKVKey
		if !wantSK && !wantKey {
			return 0
		}
		var trigs scrubTriggerFlags
		if wantSK && wantKey && mask&cmUpperKey == 0 {
			sk, key := hasSKDashOrKeyLower(s)
			if sk {
				trigs |= trigKnownToken
			}
			if key {
				trigs |= trigKVSecret
				if mask&cmColon != 0 && mask&cmMaskEscQuote == cmMaskEscQuote && strings.Contains(s, `\"`) {
					trigs |= trigEscapedKV
				}
			}
			return trigs
		}
		if wantSK && hasSKDash(s) {
			trigs |= trigKnownToken
		}
		if wantKey && ((mask&cmUpperKey == 0 && hasKeyLower(s)) || (mask&cmUpperKey != 0 && containsASCIIFold(s, "key"))) {
			trigs |= trigKVSecret
			if mask&cmColon != 0 && mask&cmMaskEscQuote == cmMaskEscQuote && strings.Contains(s, `\"`) {
				trigs |= trigEscapedKV
			}
		}
		return trigs
	}
	var trigs scrubTriggerFlags
	if mask&cmColon != 0 {
		if mask&cmMaskVault == cmMaskVault && strings.Contains(s, "vault://") {
			trigs |= trigVaultHandle
		}
		if mask&cmMaskURL == cmMaskURL && strings.Contains(s, "://") {
			trigs |= trigURLCreds
		}
		if mask&cmMaskCookieHeader == cmMaskCookieHeader && containsASCIIFoldMasked(s, "cookie", mask, cmUpperCookie) {
			trigs |= trigCookieHeader
		}
	}
	if mask&cmUnderscore != 0 {
		if mask&cmMaskCred == cmMaskCred && strings.Contains(s, "cred_") {
			trigs |= trigLegacyCred
		}
		if (mask&cmMaskTokGHP == cmMaskTokGHP && strings.Contains(s, "ghp_")) ||
			(mask&cmMaskTokGHPat == cmMaskTokGHPat && strings.Contains(s, "github_pat_")) ||
			(mask&cmMaskTokCFAT == cmMaskTokCFAT && strings.Contains(s, "cfat_")) ||
			(mask&cmMaskTokKM == cmMaskTokKM && strings.Contains(s, "km_")) {
			trigs |= trigKnownToken
		}
	}
	if mask&cmBrace != 0 && strings.Contains(s, "{{") {
		trigs |= trigAirlock
	}
	if mask&cmSpace != 0 {
		if mask&cmMaskPEM == cmMaskPEM && strings.Contains(s, "-----") && containsASCIIFoldMasked(s, "-----begin ", mask, cmUpperPEM) {
			trigs |= trigPEM
		}
		if (mask&cmMaskBearer == cmMaskBearer && containsASCIIFoldMasked(s, "bearer", mask, cmUpperBearer)) ||
			(mask&cmMaskAuthHeader == cmMaskAuthHeader && containsASCIIFoldMasked(s, "authorization", mask, cmUpperAuth)) {
			trigs |= trigAuthHeader
		}
	}
	if trigs&trigKnownToken == 0 {
		if (mask&cmMaskTokAIza == cmMaskTokAIza && strings.Contains(s, "AIza")) ||
			(mask&cmMaskTokXoxb == cmMaskTokXoxb && strings.Contains(s, "xoxb-")) {
			trigs |= trigKnownToken
		}
	}

	wantSK := trigs&trigKnownToken == 0 && mask&cmMaskTokSK == cmMaskTokSK
	if !includeKVHeuristics {
		if wantSK && hasSKDash(s) {
			trigs |= trigKnownToken
		}
		return trigs
	}

	hasColon := mask&cmColon != 0
	hasSep := hasColon || mask&cmEqual != 0
	if !hasSep && mask&cmMaskWordIs == cmMaskWordIs {
		hasSep = hasWordIsFold(s)
	}
	if hasSep {
		hasKV := trigs&trigCookieHeader != 0
		checkedKey := false
		if !hasKV && wantSK && mask&cmMaskKVKey == cmMaskKVKey && mask&cmUpperKey == 0 {
			sk, key := hasSKDashOrKeyLower(s)
			if sk {
				trigs |= trigKnownToken
			}
			wantSK = false
			checkedKey = true
			hasKV = key
		}
		if !hasKV {
			hasKV = (mask&cmMaskKVPass == cmMaskKVPass && containsASCIIFoldMasked(s, "pass", mask, cmUpperPass)) ||
				(mask&cmMaskKVPwd == cmMaskKVPwd && containsASCIIFoldMasked(s, "pwd", mask, cmUpperPwd)) ||
				(mask&cmMaskKVSecret == cmMaskKVSecret && containsASCIIFoldMasked(s, "secret", mask, cmUpperSecret)) ||
				(!checkedKey && mask&cmMaskKVKey == cmMaskKVKey && ((mask&cmUpperKey == 0 && hasKeyLower(s)) || (mask&cmUpperKey != 0 && containsASCIIFold(s, "key")))) ||
				(mask&cmMaskKVToken == cmMaskKVToken && containsASCIIFoldMasked(s, "token", mask, cmUpperToken)) ||
				(!hasColon && mask&cmMaskCookie == cmMaskCookie && containsASCIIFoldMasked(s, "cookie", mask, cmUpperCookie)) ||
				(mask&cmMaskKVAuth == cmMaskKVAuth && containsASCIIFoldMasked(s, "authorization", mask, cmUpperAuth))
		}
		if hasKV {
			trigs |= trigKVSecret
			if hasColon && mask&cmMaskEscQuote == cmMaskEscQuote && strings.Contains(s, `\"`) {
				trigs |= trigEscapedKV
			}
		}
	}
	if wantSK && hasSKDash(s) {
		trigs |= trigKnownToken
	}
	if mask&cmNonASCII != 0 {
		trigs |= trigCJKPassword
	}
	return trigs
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

func containsBytesASCIIFold(b []byte, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 || len(b) < n {
		return false
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	limit := len(b) - n
	for i := 0; i <= limit; i++ {
		c := b[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			ch := b[i+j]
			if ch >= 'A' && ch <= 'Z' {
				ch += 'a' - 'A'
			}
			if ch != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func hasKnownTokenPrefixBytes(b []byte) bool {
	return bytes.Contains(b, []byte("sk-")) ||
		bytes.Contains(b, []byte("ghp_")) ||
		bytes.Contains(b, []byte("github_pat_")) ||
		bytes.Contains(b, []byte("AIza")) ||
		bytes.Contains(b, []byte("cfat_")) ||
		bytes.Contains(b, []byte("xoxb-")) ||
		bytes.Contains(b, []byte("km_"))
}

var (
	reVaultHandle        = lazyre.Regexp{Pattern: `vault://(?:ssh|providers|scripts|generic|api|proxy|secret|connector|probe|sub|node|flow|ephemeral)/[a-zA-Z0-9._-]+`}
	reLegacyCred         = lazyre.Regexp{Pattern: `cred_[a-z]+_[a-f0-9]+`}
	rePEMBlock           = lazyre.Regexp{Pattern: `(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`}
	reTruncatedPEM       = lazyre.Regexp{Pattern: `(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*`}
	reSourcePEMBlock     = lazyre.Regexp{Pattern: `(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[ \t]*\r?\n[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`}
	reSourceTruncatedPEM = lazyre.Regexp{Pattern: `(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[ \t]*\r?\n[A-Za-z0-9+/=\r\n-]{8,}[\s\S]*`}
	reURLCreds           = lazyre.Regexp{Pattern: `(?i)((?:https?|socks5h?|ssh|postgres(?:ql)?|mysql|mariadb|rediss?|mongodb(?:\+srv)?|amqps?|s?ftp)://)([^:/\s@]*)?:([^\s/]+)@((?:\[[0-9a-fA-F:]+\]|[^\s/@?#:]+)(?::\d+)?)`}
	reAuthHeader         = lazyre.Regexp{Pattern: `(?i)((?:Proxy-)?Authorization\s*:\s*(?:Bearer|Basic|Token|Digest|ApiKey)\s+|Bearer\s+)([A-Za-z0-9._~+/=-]{6,})`}
	reCookieHeader       = lazyre.Regexp{Pattern: `(?i)(\b(?:Set-)?Cookie\s*:\s*)([^\r\n"'{}]+)`}
	reKnownTokens        = lazyre.Regexp{Pattern: `\b(?:sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{12,}|ghp_[A-Za-z0-9]{12,}|github_pat_[A-Za-z0-9_]{16,}|AIza[0-9A-Za-z_-]{16,}|cfat_[A-Za-z0-9_-]{12,}|xoxb-[A-Za-z0-9-]{12,}|km_(?:live|test)_[A-Za-z0-9_-]{4,})\b`}
	reKVSecret           = lazyre.Regexp{Pattern: `(?i)(?:(["'])([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)["']|\b([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)\b)(\s*[:=]\s*|\s+is\s+)(?:"([^"]+)"|'([^']+)'|([^\s,;'"` + "`" + `}\]\\]+))`}
	reEscapedKVSecret    = lazyre.Regexp{Pattern: `(?i)(\\"([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)\\"\s*:\s*\\")((?:[^"\\]|\\.)+)(\\")`}
	reCJKPassword        = lazyre.Regexp{Pattern: `(密码|口令|密钥|秘钥|令牌)(?:为|是|[:：=])\s*([^\s，。,；;"'\]}]+)`}
)

func isSafeTemplatePlaceholder(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "{{") && strings.HasSuffix(trimmed, "}}") {
		return true
	}
	return strings.Contains(trimmed, "{{vault://")
}

func isAlreadyMaskedBullet(val string) bool {
	trimmed := strings.TrimSpace(val)
	return trimmed != "" && strings.Trim(trimmed, "•") == ""
}

// ScrubBytesInPlace redacts any registered plaintext secrets, ephemeral secrets, PEM blocks,
// URL credentials, Authorization/Cookie tokens, or known API tokens inside a binary buffer
// (such as encoding/gob checkpoint bytes) using EXACT equal-byte-length '*' masks so binary
// length-prefixed framing is never corrupted while guaranteeing zero plaintext secret bytes remain.
func (v *Vault) ScrubBytesInPlace(data []byte, extra ...string) ([]byte, bool) {
	if len(data) == 0 {
		return data, false
	}
	out := make([]byte, len(data))
	copy(out, data)
	scrubbed := false

	// Collect opaque vault:// / cred_* / Option B Airlock placeholder spans only when prefixes appear in buffer.
	var preservedSpans [][]int
	if bytes.Contains(out, []byte("vault://")) {
		preservedSpans = reVaultHandle.FindAllIndex(out, -1)
	}
	if bytes.Contains(out, []byte("cred_")) {
		preservedSpans = append(preservedSpans, reLegacyCred.FindAllIndex(out, -1)...)
	}
	if bytes.Contains(out, []byte("{{")) {
		preservedSpans = append(preservedSpans, reAirlockPlaceholder.FindAllIndex(out, -1)...)
	}
	overlapsPreserved := func(start, end int) bool {
		for _, sp := range preservedSpans {
			if start < sp[1] && end > sp[0] {
				return true
			}
		}
		return false
	}

	maskSpan := func(start, end int) {
		if start < 0 || end <= start || end > len(out) {
			return
		}
		if overlapsPreserved(start, end) {
			return
		}
		seg := string(out[start:end])
		if IsAnyVaultRef(seg) || IsAirlockPlaceholder(seg) || reLegacyCred.MatchString(seg) || strings.HasPrefix(seg, "[REDACTED") {
			return
		}
		for i := start; i < end; i++ {
			out[i] = '*'
		}
		scrubbed = true
	}

	maskBytesList := func(list [][]byte) {
		for _, secBytes := range list {
			searchFrom := 0
			for searchFrom < len(out) {
				idx := bytes.Index(out[searchFrom:], secBytes)
				if idx < 0 {
					break
				}
				absStart := searchFrom + idx
				maskSpan(absStart, absStart+len(secBytes))
				searchFrom = absStart + len(secBytes)
			}
		}
	}

	var activeSnap, ephSnap *scrubSnapshot
	if v != nil {
		activeSnap = v.activeSnap.Load()
		ephSnap = v.getEphemeralScrubSnapshot()
	}
	if len(extra) == 0 {
		if snap := v.getCombinedSnapshot(activeSnap, ephSnap); snap != nil && snap.mayContainBytes(out) {
			maskBytesList(snap.bytes)
		}
	} else {
		var combined []string
		if activeSnap != nil {
			combined = append(combined, activeSnap.sorted...)
		}
		if ephSnap != nil {
			combined = append(combined, ephSnap.sorted...)
		}
		for _, ex := range extra {
			ex = strings.TrimSpace(ex)
			if len(ex) >= 4 && !IsAnyVaultRef(ex) && !IsAirlockPlaceholder(ex) && !reLegacyCred.MatchString(ex) {
				combined = append(combined, ex)
			}
		}
		if len(combined) > 0 {
			sort.Slice(combined, func(i, j int) bool {
				if len(combined[i]) != len(combined[j]) {
					return len(combined[i]) > len(combined[j])
				}
				return combined[i] < combined[j]
			})
			byteList := make([][]byte, len(combined))
			for i, sec := range combined {
				byteList[i] = []byte(sec)
			}
			maskBytesList(byteList)
		}
	}

	// Same-length masking for well-known secret patterns (prefiltered by cheap byte scans).
	if containsBytesASCIIFold(out, "-----begin ") {
		for _, loc := range rePEMBlock.FindAllIndex(out, -1) {
			maskSpan(loc[0], loc[1])
		}
	}
	if hasKnownTokenPrefixBytes(out) {
		for _, loc := range reKnownTokens.FindAllIndex(out, -1) {
			maskSpan(loc[0], loc[1])
		}
	}
	if containsBytesASCIIFold(out, "bearer") || containsBytesASCIIFold(out, "authorization") {
		for _, sub := range reAuthHeader.FindAllSubmatchIndex(out, -1) {
			if len(sub) >= 6 {
				maskSpan(sub[4], sub[5])
			}
		}
	}
	if bytes.Contains(out, []byte("://")) && bytes.IndexByte(out, '@') >= 0 {
		for _, sub := range reURLCreds.FindAllSubmatchIndex(out, -1) {
			if len(sub) >= 8 {
				maskSpan(sub[6], sub[7])
			}
		}
	}
	return out, scrubbed
}

// ScrubText removes all registered plaintext secrets, ephemeral secrets, extra secrets,
// and common secret patterns while preserving opaque vault:// and cred_* reference handles.
func (v *Vault) ScrubText(text string, extra ...string) string {
	if len(extra) == 0 {
		var snap *scrubSnapshot
		if v != nil {
			if v.ephemeralScrubCount.Load() == 0 {
				snap = v.activeSnap.Load()
			} else {
				snap = v.loadScrubSnapshot()
			}
		}
		return v.scrubTextNoExtra(text, true, snap)
	}
	return v.scrubTextWithExtra(text, true, extra)
}

// ScrubSourceCode scrubs registered Vault/ephemeral/extra secrets and structured secrets
// (PEM private keys, URL credentials, Authorization/Cookie headers, known provider API tokens)
// while skipping greedy prose key-value heuristics (reKVSecret/reCJKPassword) so shell/YAML
// source code (e.g. `${REALITY_PRIVATE_KEY:-}`, `awk '/PrivateKey:/{print $2}'`) is never corrupted.
func (v *Vault) ScrubSourceCode(text string, extra ...string) string {
	if len(extra) == 0 {
		var snap *scrubSnapshot
		if v != nil {
			if v.ephemeralScrubCount.Load() == 0 {
				snap = v.activeSnap.Load()
			} else {
				snap = v.loadScrubSnapshot()
			}
		}
		return v.scrubTextNoExtra(text, false, snap)
	}
	return v.scrubTextWithExtra(text, false, extra)
}

func (v *Vault) scrubTextNoExtra(text string, includeKVHeuristics bool, snap *scrubSnapshot) string {
	if text == "" {
		return text
	}
	mask := scanScrubMask(text)
	if snap != nil && len(text) >= snap.minLen && snap.mayContainChecked(text) {
		trigs := matchScrubTriggers(text, mask, includeKVHeuristics)
		return applyScrubTriggers(text, includeKVHeuristics, snap, nil, trigs)
	}
	if mask&cmAnyPossibleTrigger == 0 {
		return text
	}
	trigs := matchScrubTriggers(text, mask, includeKVHeuristics)
	if trigs&^trigPreserveAll == 0 {
		return text
	}
	return applyScrubTriggers(text, includeKVHeuristics, nil, nil, trigs)
}

func (v *Vault) scrubTextNoExtraFromMask(text string, mask uint64, includeKVHeuristics bool, snap *scrubSnapshot) (string, bool) {
	if snap != nil && len(text) >= snap.minLen && snap.mayContainChecked(text) {
		trigs := matchScrubTriggers(text, mask, includeKVHeuristics)
		out := applyScrubTriggers(text, includeKVHeuristics, snap, nil, trigs)
		return out, out != text
	}
	if mask&cmAnyPossibleTrigger == 0 {
		return text, false
	}
	trigs := matchScrubTriggers(text, mask, includeKVHeuristics)
	if trigs&^trigPreserveAll == 0 {
		return text, false
	}
	out := applyScrubTriggers(text, includeKVHeuristics, nil, nil, trigs)
	return out, out != text
}

func (v *Vault) scrubStringFast(text string, includeKVHeuristics bool, snap *scrubSnapshot, extra []string) string {
	if len(extra) == 0 {
		return v.scrubTextNoExtra(text, includeKVHeuristics, snap)
	}
	return v.scrubTextWithExtra(text, includeKVHeuristics, extra)
}

func (v *Vault) scrubTextWithExtra(text string, includeKVHeuristics bool, extra []string) string {
	if text == "" {
		return text
	}
	var activeSnap, ephSnap *scrubSnapshot
	if v != nil {
		activeSnap = v.activeSnap.Load()
		ephSnap = v.getEphemeralScrubSnapshot()
	}
	var dynamicSecrets []string
	if activeSnap != nil {
		dynamicSecrets = append(dynamicSecrets, activeSnap.sorted...)
	}
	if ephSnap != nil {
		dynamicSecrets = append(dynamicSecrets, ephSnap.sorted...)
	}
	for _, ex := range extra {
		ex = strings.TrimSpace(ex)
		if len(ex) >= 4 && !IsAnyVaultRef(ex) && !IsAirlockPlaceholder(ex) && !reLegacyCred.MatchString(ex) {
			dynamicSecrets = append(dynamicSecrets, ex)
		}
	}
	if len(dynamicSecrets) > 0 {
		sort.Slice(dynamicSecrets, func(i, j int) bool {
			if len(dynamicSecrets[i]) != len(dynamicSecrets[j]) {
				return len(dynamicSecrets[i]) > len(dynamicSecrets[j])
			}
			return dynamicSecrets[i] < dynamicSecrets[j]
		})
	}
	mask := scanScrubMask(text)
	trigs := matchScrubTriggers(text, mask, includeKVHeuristics)
	if len(dynamicSecrets) == 0 && trigs&^trigPreserveAll == 0 {
		return text
	}
	return applyScrubTriggers(text, includeKVHeuristics, nil, dynamicSecrets, trigs)
}

func applyScrubTriggers(text string, includeKVHeuristics bool, snap *scrubSnapshot, dynamicSecrets []string, trigs scrubTriggerFlags) string {
	var preserved []string
	masked := text
	if trigs&trigVaultHandle != 0 {
		masked = reVaultHandle.ReplaceAllStringFunc(masked, func(m string) string {
			idx := len(preserved)
			preserved = append(preserved, m)
			return fmt.Sprintf("\x00RHV%d\x00", idx)
		})
	}
	if trigs&trigLegacyCred != 0 {
		masked = reLegacyCred.ReplaceAllStringFunc(masked, func(m string) string {
			idx := len(preserved)
			preserved = append(preserved, m)
			return fmt.Sprintf("\x00RHV%d\x00", idx)
		})
	}
	if trigs&trigAirlock != 0 {
		masked = reAirlockPlaceholder.ReplaceAllStringFunc(masked, func(m string) string {
			idx := len(preserved)
			preserved = append(preserved, m)
			return fmt.Sprintf("\x00RHV%d\x00", idx)
		})
	}

	if snap != nil {
		masked = snap.replaceString(masked)
	} else if len(dynamicSecrets) > 0 {
		for _, sec := range dynamicSecrets {
			if strings.Contains(masked, sec) {
				masked = strings.ReplaceAll(masked, sec, RedactedPlaceholder)
			}
		}
	}

	if masked != text {
		trigs = matchScrubTriggers(masked, scanScrubMask(masked), includeKVHeuristics)
	} else if trigs&^trigPreserveAll == 0 {
		return text
	}

	if trigs&trigPEM != 0 {
		if includeKVHeuristics {
			masked = rePEMBlock.ReplaceAllString(masked, RedactedPlaceholder)
			if containsASCIIFold(masked, "-----begin ") {
				masked = reTruncatedPEM.ReplaceAllString(masked, RedactedPlaceholder)
			}
		} else {
			masked = reSourcePEMBlock.ReplaceAllString(masked, RedactedPlaceholder)
			if containsASCIIFold(masked, "-----begin ") {
				masked = reSourceTruncatedPEM.ReplaceAllString(masked, RedactedPlaceholder)
			}
		}
	}
	if trigs&trigURLCreds != 0 {
		masked = reURLCreds.ReplaceAllStringFunc(masked, func(full string) string {
			m := reURLCreds.FindStringSubmatch(full)
			if len(m) < 5 {
				return full
			}
			pass := m[3]
			if strings.Contains(pass, "\x00RHV") || strings.HasPrefix(pass, "[REDACTED") || isAlreadyMaskedBullet(pass) {
				return full
			}
			if !includeKVHeuristics && (strings.Contains(pass, "$") || strings.Contains(pass, "{{")) {
				return full
			}
			return m[1] + m[2] + ":" + RedactedPlaceholder + "@" + m[4]
		})
	}
	if trigs&trigAuthHeader != 0 {
		masked = reAuthHeader.ReplaceAllStringFunc(masked, func(full string) string {
			m := reAuthHeader.FindStringSubmatch(full)
			if len(m) < 3 {
				return full
			}
			if strings.Contains(m[2], "\x00RHV") || strings.HasPrefix(m[2], "[REDACTED") {
				return full
			}
			return m[1] + RedactedPlaceholder
		})
	}
	if trigs&trigCookieHeader != 0 {
		masked = reCookieHeader.ReplaceAllStringFunc(masked, func(full string) string {
			m := reCookieHeader.FindStringSubmatch(full)
			if len(m) < 3 {
				return full
			}
			val := strings.TrimSpace(m[2])
			if val == "" || strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") {
				return full
			}
			return m[1] + RedactedPlaceholder
		})
	}
	if trigs&trigKnownToken != 0 {
		masked = reKnownTokens.ReplaceAllString(masked, RedactedPlaceholder)
	}

	if includeKVHeuristics {
		if trigs&trigEscapedKV != 0 {
			masked = reEscapedKVSecret.ReplaceAllStringFunc(masked, func(full string) string {
				m := reEscapedKVSecret.FindStringSubmatch(full)
				if len(m) < 5 {
					return full
				}
				keyName, val := m[2], m[3]
				if !isSensitiveFieldName(keyName) {
					return full
				}
				if strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") || isSafeTemplatePlaceholder(val) || isAlreadyMaskedBullet(val) {
					return full
				}
				return m[1] + RedactedPlaceholder + m[4]
			})
		}
		if trigs&trigKVSecret != 0 {
			masked = reKVSecret.ReplaceAllStringFunc(masked, func(full string) string {
				m := reKVSecret.FindStringSubmatch(full)
				if len(m) < 8 {
					return full
				}
				keyQuote, quotedKey, unquotedKey, sep := m[1], m[2], m[3], m[4]
				rawKey := unquotedKey
				keyPart := unquotedKey
				if quotedKey != "" {
					rawKey = quotedKey
					keyPart = keyQuote + quotedKey + keyQuote
				}
				if !isSensitiveFieldName(rawKey) {
					return full
				}
				val := m[5]
				valQuote := ""
				if val != "" {
					valQuote = `"`
				} else if m[6] != "" {
					val = m[6]
					valQuote = `'`
				} else {
					val = m[7]
				}
				if strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") || isSafeTemplatePlaceholder(val) || isAlreadyMaskedBullet(val) {
					return full
				}
				lv := strings.ToLower(strings.TrimSpace(val))
				if valQuote == "" {
					if lv == "true" || lv == "false" || lv == "null" || lv == "bearer" || lv == "basic" || strings.HasPrefix(val, "[") || strings.HasPrefix(val, "{") {
						return full
					}
				}
				if strings.EqualFold(rawKey, "pass") && (lv == "pass" || lv == "fail" || lv == "true" || lv == "false") {
					return full
				}
				if valQuote != "" {
					return keyPart + sep + valQuote + RedactedPlaceholder + valQuote
				}
				return keyPart + sep + RedactedPlaceholder
			})
		}
		if trigs&trigCJKPassword != 0 {
			masked = reCJKPassword.ReplaceAllStringFunc(masked, func(full string) string {
				m := reCJKPassword.FindStringSubmatch(full)
				if len(m) < 3 {
					return full
				}
				val := m[2]
				if strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") || isAlreadyMaskedBullet(val) {
					return full
				}
				idx := strings.Index(full, val)
				if idx < 0 {
					return full
				}
				return full[:idx] + RedactedPlaceholder
			})
		}
	}

	for idx, orig := range preserved {
		masked = strings.ReplaceAll(masked, fmt.Sprintf("\x00RHV%d\x00", idx), orig)
	}
	return masked
}

// StreamScrubber buffers a rolling lookback tail across streaming deltas so secrets
// split across two or more SSE chunks are still completely redacted before emission.
type StreamScrubber struct {
	vault *Vault
	raw   string
	hold  int
}

// NewStreamScrubber creates a chunk-boundary-safe scrubber for streaming output.
func NewStreamScrubber(v *Vault) *StreamScrubber {
	hold := 128
	if v != nil {
		if snap := v.activeSnap.Load(); snap != nil && snap.maxLen > hold {
			hold = snap.maxLen
		}
		if eph := v.getEphemeralScrubSnapshot(); eph != nil && eph.maxLen > hold {
			hold = eph.maxLen
		}
		if hold > 256 {
			hold = 256
		}
	}
	return &StreamScrubber{
		vault: v,
		hold:  hold,
	}
}

// Push appends a raw delta and returns the safe-to-emit scrubbed prefix.
func (s *StreamScrubber) Push(delta string) string {
	if s == nil || delta == "" {
		return ""
	}
	s.raw += delta
	return s.drain(false)
}

// Flush scrubs and returns all remaining buffered bytes at stream end.
func (s *StreamScrubber) Flush() string {
	if s == nil || s.raw == "" {
		return ""
	}
	return s.drain(true)
}

func (s *StreamScrubber) scrub(text string) string {
	if s.vault != nil {
		return s.vault.ScrubText(text)
	}
	var nilVault *Vault
	return nilVault.ScrubText(text)
}

func (s *StreamScrubber) drain(flushAll bool) string {
	if flushAll {
		out := s.scrub(s.raw)
		s.raw = ""
		return out
	}
	// If an unclosed PEM private key block is streaming in, hold until END or 16KB cap.
	if beginIdx := indexASCIIFold(s.raw, "-----begin "); beginIdx >= 0 {
		rest := s.raw[beginIdx:]
		if !containsASCIIFold(rest, "-----end ") && len(rest) < 16*1024 {
			if beginIdx > s.hold {
				cut := walkBackUTF8Boundary(s.raw, beginIdx)
				if cut > 0 {
					prefix := s.raw[:cut]
					s.raw = s.raw[cut:]
					return s.scrub(prefix)
				}
			}
			return ""
		}
	}

	if len(s.raw) <= s.hold {
		return ""
	}
	limit := len(s.raw) - s.hold

	// Prefer splitting right after the latest newline inside [1..limit] so line-scoped
	// secrets (Authorization headers, KV pairs, URLs, JSON fields) are scrubbed intact.
	if nl := strings.LastIndexByte(s.raw[:limit], '\n'); nl >= 0 {
		cut := nl + 1
		prefix := s.raw[:cut]
		s.raw = s.raw[cut:]
		return s.scrub(prefix)
	}

	// For long single-line outputs, wait up to 2*hold before splitting on a safe boundary.
	if len(s.raw) < s.hold*2 {
		return ""
	}
	cut := findSafeInlineSplit(s.raw, limit)
	if cut <= 0 {
		if len(s.raw) < 4096 {
			return ""
		}
		cut = walkBackUTF8Boundary(s.raw, limit)
	}
	if cut <= 0 {
		return ""
	}
	prefix := s.raw[:cut]
	s.raw = s.raw[cut:]
	return s.scrub(prefix)
}

func walkBackUTF8Boundary(s string, pos int) int {
	if pos > len(s) {
		pos = len(s)
	}
	for pos > 0 && !utf8.RuneStart(s[pos]) {
		pos--
	}
	return pos
}

func findSafeInlineSplit(s string, limit int) int {
	if limit > len(s) {
		limit = len(s)
	}
	for i := limit; i > 0; i-- {
		ch := s[i-1]
		if ch == ' ' || ch == '\t' || ch == ',' || ch == ';' {
			before := strings.TrimSpace(s[:i-1])
			if strings.HasSuffix(before, ":") || strings.HasSuffix(before, "=") {
				continue
			}
			lowBefore := strings.ToLower(before)
			if strings.HasSuffix(lowBefore, "bearer") ||
				strings.HasSuffix(lowBefore, "basic") ||
				strings.HasSuffix(lowBefore, "token") ||
				strings.HasSuffix(lowBefore, "password") ||
				strings.HasSuffix(lowBefore, "secret") ||
				strings.HasSuffix(lowBefore, "is") {
				continue
			}
			return walkBackUTF8Boundary(s, i)
		}
	}
	return 0
}
