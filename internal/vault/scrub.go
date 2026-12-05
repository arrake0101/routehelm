package vault

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const RedactedPlaceholder = "[REDACTED_SECRET]"

type scrubSnapshot struct {
	sorted   []string
	bytes    [][]byte
	replacer *strings.Replacer
	maxLen   int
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
	maxLen := 0
	for i, s := range sorted {
		rawBytes[i] = []byte(s)
		pairs = append(pairs, s, RedactedPlaceholder)
		if len(s) > maxLen {
			maxLen = len(s)
		}
	}
	return &scrubSnapshot{
		sorted:   sorted,
		bytes:    rawBytes,
		replacer: strings.NewReplacer(pairs...),
		maxLen:   maxLen,
	}
}

func (s *scrubSnapshot) replaceString(text string) string {
	if s == nil || len(s.sorted) == 0 || text == "" {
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
		b0 := s[i]
		if b0 != 'i' && b0 != 'I' {
			continue
		}
		b1 := s[i+1]
		if b1 != 's' && b1 != 'S' {
			continue
		}
		if isASCIIWhitespace(s[i-1]) && isASCIIWhitespace(s[i+2]) {
			return true
		}
	}
	return false
}

func hasKnownTokenPrefix(s string) bool {
	return strings.Contains(s, "sk-") ||
		strings.Contains(s, "ghp_") ||
		strings.Contains(s, "github_pat_") ||
		strings.Contains(s, "AIza") ||
		strings.Contains(s, "cfat_") ||
		strings.Contains(s, "xoxb-") ||
		strings.Contains(s, "km_")
}

func hasSensitiveKVKeywordFold(s string) bool {
	return containsASCIIFold(s, "pass") ||
		containsASCIIFold(s, "pwd") ||
		containsASCIIFold(s, "secret") ||
		containsASCIIFold(s, "key") ||
		containsASCIIFold(s, "token") ||
		containsASCIIFold(s, "cookie") ||
		containsASCIIFold(s, "authorization")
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
	jsonRawMessageType   = reflect.TypeOf(json.RawMessage(nil))
	jsonNumberType       = reflect.TypeOf(json.Number(""))
	reVaultHandle        = regexp.MustCompile(`vault://(?:ssh|providers|scripts|generic|api|proxy|secret|connector|probe|sub|node|flow|ephemeral)/[a-zA-Z0-9._-]+`)
	reLegacyCred         = regexp.MustCompile(`cred_[a-z]+_[a-f0-9]+`)
	rePEMBlock           = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reTruncatedPEM       = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*`)
	reSourcePEMBlock     = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[ \t]*\r?\n[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reSourceTruncatedPEM = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[ \t]*\r?\n[A-Za-z0-9+/=\r\n-]{8,}[\s\S]*`)
	reURLCreds           = regexp.MustCompile(`(?i)((?:https?|socks5h?|ssh|postgres(?:ql)?|mysql|mariadb|rediss?|mongodb(?:\+srv)?|amqps?|s?ftp)://)([^:/\s@]*)?:([^\s/]+)@((?:\[[0-9a-fA-F:]+\]|[^\s/@?#:]+)(?::\d+)?)`)
	reAuthHeader         = regexp.MustCompile(`(?i)((?:Proxy-)?Authorization\s*:\s*(?:Bearer|Basic|Token|Digest|ApiKey)\s+|Bearer\s+)([A-Za-z0-9._~+/=-]{6,})`)
	reCookieHeader       = regexp.MustCompile(`(?i)(\b(?:Set-)?Cookie\s*:\s*)([^\r\n"'{}]+)`)
	reKnownTokens        = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{12,}|ghp_[A-Za-z0-9]{12,}|github_pat_[A-Za-z0-9_]{16,}|AIza[0-9A-Za-z_-]{16,}|cfat_[A-Za-z0-9_-]{12,}|xoxb-[A-Za-z0-9-]{12,}|km_(?:live|test)_[A-Za-z0-9_-]{4,})\b`)
	reKVSecret           = regexp.MustCompile(`(?i)(?:(["'])([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)["']|\b([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)\b)(\s*[:=]\s*|\s+is\s+)(?:"([^"]+)"|'([^']+)'|([^\s,;'"` + "`" + `}\]\\]+))`)
	reEscapedKVSecret    = regexp.MustCompile(`(?i)(\\"([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)\\"\s*:\s*\\")((?:[^"\\]|\\.)+)(\\")`)
	reCJKPassword        = regexp.MustCompile(`(密码|口令|密钥|秘钥|令牌)(?:为|是|[:：=])\s*([^\s，。,；;"'\]}]+)`)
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
		if snap := v.getCombinedSnapshot(activeSnap, ephSnap); snap != nil {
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
	return v.scrubText(text, true, extra...)
}

// ScrubSourceCode scrubs registered Vault/ephemeral/extra secrets and structured secrets
// (PEM private keys, URL credentials, Authorization/Cookie headers, known provider API tokens)
// while skipping greedy prose key-value heuristics (reKVSecret/reCJKPassword) so shell/YAML
// source code (e.g. `${REALITY_PRIVATE_KEY:-}`, `awk '/PrivateKey:/{print $2}'`) is never corrupted.
func (v *Vault) ScrubSourceCode(text string, extra ...string) string {
	return v.scrubText(text, false, extra...)
}

func (v *Vault) scrubText(text string, includeKVHeuristics bool, extra ...string) string {
	if text == "" {
		return text
	}

	var activeSnap, ephSnap *scrubSnapshot
	if v != nil {
		activeSnap = v.activeSnap.Load()
		ephSnap = v.getEphemeralScrubSnapshot()
	}

	// Preserve opaque handles and Option B semantic placeholders with temporary unique markers only when present.
	var preserved []string
	masked := text
	if strings.Contains(masked, "vault://") {
		masked = reVaultHandle.ReplaceAllStringFunc(masked, func(m string) string {
			idx := len(preserved)
			preserved = append(preserved, m)
			return fmt.Sprintf("\x00RHV%d\x00", idx)
		})
	}
	if strings.Contains(masked, "cred_") {
		masked = reLegacyCred.ReplaceAllStringFunc(masked, func(m string) string {
			idx := len(preserved)
			preserved = append(preserved, m)
			return fmt.Sprintf("\x00RHV%d\x00", idx)
		})
	}
	if strings.Contains(masked, "{{") {
		masked = reAirlockPlaceholder.ReplaceAllStringFunc(masked, func(m string) string {
			idx := len(preserved)
			preserved = append(preserved, m)
			return fmt.Sprintf("\x00RHV%d\x00", idx)
		})
	}

	// Apply dynamic secrets longest-first using lock-free pre-sorted snapshots when possible.
	if len(extra) == 0 {
		if snap := v.getCombinedSnapshot(activeSnap, ephSnap); snap != nil {
			masked = snap.replaceString(masked)
		}
	} else {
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
			for _, sec := range dynamicSecrets {
				if strings.Contains(masked, sec) {
					masked = strings.ReplaceAll(masked, sec, RedactedPlaceholder)
				}
			}
		}
	}

	if containsASCIIFold(masked, "-----begin ") {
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
	if strings.Contains(masked, "://") && strings.IndexByte(masked, '@') >= 0 {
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
	if containsASCIIFold(masked, "bearer") || containsASCIIFold(masked, "authorization") {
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
	if strings.IndexByte(masked, ':') >= 0 && containsASCIIFold(masked, "cookie") {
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
	if hasKnownTokenPrefix(masked) {
		masked = reKnownTokens.ReplaceAllString(masked, RedactedPlaceholder)
	}

	if includeKVHeuristics {
		hasColon := strings.IndexByte(masked, ':') >= 0
		hasSep := hasColon || strings.IndexByte(masked, '=') >= 0 || hasWordIsFold(masked)
		if hasSep && hasSensitiveKVKeywordFold(masked) {
			if hasColon && strings.Contains(masked, `\"`) {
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
				if keyQuote != "" && valQuote != "" {
					return keyPart + sep + valQuote + RedactedPlaceholder + valQuote
				}
				if valQuote != "" {
					return keyPart + sep + valQuote + RedactedPlaceholder + valQuote
				}
				return keyPart + sep + RedactedPlaceholder
			})
		}

		if hasNonASCII(masked) {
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

type structFieldScrub struct {
	index     int
	kind      reflect.Kind
	sensitive bool
}

type typeScrubInfo struct {
	needsScrub bool
	fields     []structFieldScrub
}

var scrubTypeCache sync.Map // map[reflect.Type]*typeScrubInfo

func getTypeScrubInfo(t reflect.Type) *typeScrubInfo {
	if cached, ok := scrubTypeCache.Load(t); ok {
		return cached.(*typeScrubInfo)
	}
	info := computeTypeScrubInfo(t, make(map[reflect.Type]bool))
	actual, _ := scrubTypeCache.LoadOrStore(t, info)
	return actual.(*typeScrubInfo)
}

func computeTypeScrubInfo(t reflect.Type, visiting map[reflect.Type]bool) *typeScrubInfo {
	if t == nil {
		return &typeScrubInfo{needsScrub: false}
	}
	if cached, ok := scrubTypeCache.Load(t); ok {
		return cached.(*typeScrubInfo)
	}
	switch t.Kind() {
	case reflect.String, reflect.Interface:
		return &typeScrubInfo{needsScrub: true}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return &typeScrubInfo{needsScrub: true}
		}
		if visiting[t] {
			return &typeScrubInfo{needsScrub: true}
		}
		visiting[t] = true
		elem := computeTypeScrubInfo(t.Elem(), visiting)
		delete(visiting, t)
		return &typeScrubInfo{needsScrub: elem.needsScrub}
	case reflect.Pointer, reflect.Array:
		if visiting[t] {
			return &typeScrubInfo{needsScrub: true}
		}
		visiting[t] = true
		elem := computeTypeScrubInfo(t.Elem(), visiting)
		delete(visiting, t)
		return &typeScrubInfo{needsScrub: elem.needsScrub}
	case reflect.Map:
		if visiting[t] {
			return &typeScrubInfo{needsScrub: true}
		}
		visiting[t] = true
		valInfo := computeTypeScrubInfo(t.Elem(), visiting)
		delete(visiting, t)
		return &typeScrubInfo{needsScrub: valInfo.needsScrub}
	case reflect.Struct:
		if visiting[t] {
			return &typeScrubInfo{needsScrub: true}
		}
		visiting[t] = true
		var fields []structFieldScrub
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			if !sf.IsExported() {
				continue
			}
			fInfo := computeTypeScrubInfo(sf.Type, visiting)
			if !fInfo.needsScrub {
				continue
			}
			jsonName := strings.Split(sf.Tag.Get("json"), ",")[0]
			sensitive := isSensitiveFieldName(sf.Name) || (jsonName != "" && jsonName != "-" && isSensitiveFieldName(jsonName))
			fields = append(fields, structFieldScrub{
				index:     i,
				kind:      sf.Type.Kind(),
				sensitive: sensitive,
			})
		}
		delete(visiting, t)
		return &typeScrubInfo{
			needsScrub: len(fields) > 0,
			fields:     fields,
		}
	default:
		return &typeScrubInfo{needsScrub: false}
	}
}

// ScrubAny recursively scrubs strings inside maps, slices, pointers, and structs using
// cached type metadata and copy-on-write semantics (zero heap allocations on clean values).
func (v *Vault) ScrubAny(val any, extra ...string) any {
	return v.scrubAnyMode(val, false, extra...)
}

// ScrubSourceAny recursively scrubs structured objects containing source files (such as FlowDetail
// and fileContents maps) using ScrubSourceCode instead of greedy key-value heuristics, and avoids
// treating file-path map keys (containing '/') as sensitive secret field names.
func (v *Vault) ScrubSourceAny(val any, extra ...string) any {
	return v.scrubAnyMode(val, true, extra...)
}

// ScrubJSON parses valid JSON (preserving exact numeric precision via json.Number), recursively
// scrubs string values via ScrubAny (and ScrubSourceCode for source-code fields like fileContents/rawYaml),
// and re-encodes valid JSON without corrupting JSON quotes or backslash escapes.
// Non-empty malformed non-JSON input safely falls back to ScrubText without panicking.
func (v *Vault) ScrubJSON(raw string, extra ...string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return v.ScrubText(raw, extra...)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return v.ScrubText(raw, extra...)
	}
	rv := reflect.ValueOf(parsed)
	if !rv.IsValid() || !getTypeScrubInfo(rv.Type()).needsScrub {
		return raw
	}
	scrubbedVal, changed := v.scrubAnyReflect(rv, false, extra...)
	if !changed {
		return raw
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(scrubbedVal.Interface()); err != nil {
		return v.ScrubText(raw, extra...)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func (v *Vault) scrubAnyMode(val any, sourceMode bool, extra ...string) any {
	if val == nil {
		return nil
	}
	rv := reflect.ValueOf(val)
	if !getTypeScrubInfo(rv.Type()).needsScrub {
		return val
	}
	out, changed := v.scrubAnyReflect(rv, sourceMode, extra...)
	if !changed {
		return val
	}
	return out.Interface()
}

func redactSensitiveValue(rv reflect.Value) (reflect.Value, bool, bool) {
	if !rv.IsValid() {
		return rv, false, false
	}
	switch rv.Kind() {
	case reflect.String:
		if rv.Type() == jsonNumberType {
			return rv, false, true
		}
		if shouldRedactFieldString(rv.String()) {
			rep := reflect.New(rv.Type()).Elem()
			rep.SetString(RedactedPlaceholder)
			return rep, true, true
		}
		return rv, false, true
	case reflect.Pointer:
		if rv.IsNil() || rv.Type().Elem().Kind() != reflect.String {
			return rv, false, false
		}
		elem, changed, handled := redactSensitiveValue(rv.Elem())
		if !handled {
			return rv, false, false
		}
		if !changed {
			return rv, false, true
		}
		ptr := reflect.New(rv.Type().Elem())
		ptr.Elem().Set(elem)
		return ptr, true, true
	case reflect.Interface:
		if rv.IsNil() {
			return rv, false, false
		}
		elem, changed, handled := redactSensitiveValue(rv.Elem())
		if !handled {
			return rv, false, false
		}
		if !changed {
			return rv, false, true
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(elem)
		return out, true, true
	case reflect.Slice:
		if rv.Type().Elem().Kind() != reflect.Uint8 || rv.Len() == 0 {
			return rv, false, false
		}
		raw := rv.Bytes()
		if rv.Type() == jsonRawMessageType {
			var str string
			if json.Unmarshal(raw, &str) == nil {
				if shouldRedactFieldString(str) {
					enc, _ := json.Marshal(RedactedPlaceholder)
					out := reflect.MakeSlice(rv.Type(), len(enc), len(enc))
					reflect.Copy(out, reflect.ValueOf(enc))
					return out, true, true
				}
				return rv, false, true
			}
			// Non-string JSON (object/array/number/bool): fall through to recursive JSON text scrubbing.
			return rv, false, false
		}
		if shouldRedactFieldString(string(raw)) {
			repBytes := []byte(RedactedPlaceholder)
			out := reflect.MakeSlice(rv.Type(), len(repBytes), len(repBytes))
			reflect.Copy(out, reflect.ValueOf(repBytes))
			return out, true, true
		}
		return rv, false, true
	default:
		return rv, false, false
	}
}

func (v *Vault) scrubSensitiveCollection(rv reflect.Value, sourceMode bool, extra ...string) (reflect.Value, bool) {
	if !rv.IsValid() {
		return rv, false
	}
	if rv.Kind() == reflect.Interface && !rv.IsNil() {
		elem, changed := v.scrubSensitiveCollection(rv.Elem(), sourceMode, extra...)
		if !changed {
			return rv, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(elem)
		return out, true
	}
	if rv.Kind() == reflect.Slice && !rv.IsNil() && rv.Type().Elem().Kind() != reflect.Uint8 {
		var out reflect.Value
		ensureCopy := func(upto int) {
			if !out.IsValid() {
				out = reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
				for j := 0; j < upto; j++ {
					out.Index(j).Set(rv.Index(j))
				}
			}
		}
		changed := false
		for i := 0; i < rv.Len(); i++ {
			item := rv.Index(i)
			if redItem, redChanged, handled := redactSensitiveValue(item); handled {
				if redChanged {
					ensureCopy(i)
					out.Index(i).Set(redItem)
					changed = true
				} else if changed {
					out.Index(i).Set(item)
				}
				continue
			}
			scItem, itemChanged := v.scrubAnyReflect(item, sourceMode, extra...)
			if itemChanged {
				ensureCopy(i)
				out.Index(i).Set(scItem)
				changed = true
			} else if changed {
				out.Index(i).Set(item)
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	}
	return v.scrubAnyReflect(rv, sourceMode, extra...)
}

func shouldRedactFieldString(s string) bool {
	return s != "" && !IsAnyVaultRef(s) && !strings.HasPrefix(s, "[REDACTED") && !isSafeTemplatePlaceholder(s) && !isAlreadyMaskedBullet(s)
}

func mapStringField(rv reflect.Value, key string) string {
	kv := reflect.ValueOf(key)
	if rv.Type().Key() != kv.Type() {
		kv = kv.Convert(rv.Type().Key())
	}
	v := rv.MapIndex(kv)
	if !v.IsValid() {
		return ""
	}
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.String && v.Type() != jsonNumberType {
		return v.String()
	}
	return ""
}

func (v *Vault) scrubAnyReflect(rv reflect.Value, sourceMode bool, extra ...string) (reflect.Value, bool) {
	if !rv.IsValid() {
		return rv, false
	}
	info := getTypeScrubInfo(rv.Type())
	if !info.needsScrub {
		return rv, false
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return rv, false
		}
		scrubbed, changed := v.scrubAnyReflect(rv.Elem(), sourceMode, extra...)
		if !changed {
			return rv, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(scrubbed)
		return out, true
	case reflect.Pointer:
		if rv.IsNil() {
			return rv, false
		}
		elem, changed := v.scrubAnyReflect(rv.Elem(), sourceMode, extra...)
		if !changed {
			return rv, false
		}
		ptr := reflect.New(rv.Type().Elem())
		ptr.Elem().Set(elem)
		return ptr, true
	case reflect.String:
		if rv.Type() == jsonNumberType {
			return rv, false
		}
		orig := rv.String()
		sc := v.scrubText(orig, !sourceMode, extra...)
		if sc == orig {
			return rv, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.SetString(sc)
		return out, true
	case reflect.Slice:
		if rv.IsNil() || rv.Len() == 0 {
			return rv, false
		}
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			raw := rv.Bytes()
			if rv.Type() == jsonRawMessageType && utf8.Valid(raw) {
				orig := string(raw)
				sc := v.ScrubJSON(orig, extra...)
				if sc == orig {
					return rv, false
				}
				scBytes := []byte(sc)
				out := reflect.MakeSlice(rv.Type(), len(scBytes), len(scBytes))
				reflect.Copy(out, reflect.ValueOf(scBytes))
				return out, true
			}
			if utf8.Valid(raw) {
				orig := string(raw)
				sc := v.scrubText(orig, !sourceMode, extra...)
				if sc == orig {
					return rv, false
				}
				scBytes := []byte(sc)
				out := reflect.MakeSlice(rv.Type(), len(scBytes), len(scBytes))
				reflect.Copy(out, reflect.ValueOf(scBytes))
				return out, true
			}
			scBytes, changed := v.ScrubBytesInPlace(raw, extra...)
			if !changed {
				return rv, false
			}
			out := reflect.MakeSlice(rv.Type(), len(scBytes), len(scBytes))
			reflect.Copy(out, reflect.ValueOf(scBytes))
			return out, true
		}
		var out reflect.Value
		changed := false
		for i := 0; i < rv.Len(); i++ {
			elem := rv.Index(i)
			scElem, elemChanged := v.scrubAnyReflect(elem, sourceMode, extra...)
			if elemChanged {
				if !changed {
					out = reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
					for j := 0; j < i; j++ {
						out.Index(j).Set(rv.Index(j))
					}
					changed = true
				}
				out.Index(i).Set(scElem)
			} else if changed {
				out.Index(i).Set(elem)
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	case reflect.Array:
		var out reflect.Value
		changed := false
		for i := 0; i < rv.Len(); i++ {
			elem := rv.Index(i)
			scElem, elemChanged := v.scrubAnyReflect(elem, sourceMode, extra...)
			if elemChanged {
				if !changed {
					out = reflect.New(rv.Type()).Elem()
					out.Set(rv)
					changed = true
				}
				out.Index(i).Set(scElem)
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	case reflect.Map:
		if rv.IsNil() || rv.Len() == 0 {
			return rv, false
		}
		var out reflect.Value
		ensureCopy := func() {
			if !out.IsValid() {
				out = reflect.MakeMapWithSize(rv.Type(), rv.Len())
				cpIter := rv.MapRange()
				for cpIter.Next() {
					out.SetMapIndex(cpIter.Key(), cpIter.Value())
				}
			}
		}
		changed := false
		mapSourceMode := sourceMode
		if !mapSourceMode && rv.Type().Key().Kind() == reflect.String {
			if tn := mapStringField(rv, "toolName"); tn == "flow_inspect" || tn == "flow_upsert" {
				mapSourceMode = true
			} else if ak := mapStringField(rv, "approvalKind"); ak == "flow_run" {
				mapSourceMode = true
			}
		}
		iter := rv.MapRange()
		for iter.Next() {
			mk := iter.Key()
			mv := iter.Value()
			keyStr := ""
			if mk.Kind() == reflect.String {
				keyStr = mk.String()
			}
			isFilePathKey := mapSourceMode && (strings.Contains(keyStr, "/") || strings.Contains(keyStr, "\\"))
			if keyStr != "" && !isFilePathKey && isSensitiveFieldName(keyStr) {
				if redVal, redChanged, handled := redactSensitiveValue(mv); handled {
					if redChanged {
						ensureCopy()
						out.SetMapIndex(mk, redVal)
						changed = true
					}
					continue
				}
				scVal, valChanged := v.scrubSensitiveCollection(mv, mapSourceMode, extra...)
				if valChanged {
					ensureCopy()
					out.SetMapIndex(mk, scVal)
					changed = true
				}
				continue
			}
			childSourceMode := mapSourceMode || keyStr == "fileContents" || keyStr == "rawYaml" || keyStr == "flowYaml"
			scVal, valChanged := v.scrubAnyReflect(mv, childSourceMode, extra...)
			if valChanged {
				ensureCopy()
				out.SetMapIndex(mk, scVal)
				changed = true
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	case reflect.Struct:
		var out reflect.Value
		changed := false
		ensureCopy := func() {
			if !changed {
				out = reflect.New(rv.Type()).Elem()
				out.Set(rv)
				changed = true
			}
		}
		for _, f := range info.fields {
			fv := rv.Field(f.index)
			if f.sensitive {
				if redVal, redChanged, handled := redactSensitiveValue(fv); handled {
					if redChanged {
						ensureCopy()
						out.Field(f.index).Set(redVal)
					}
					continue
				}
				if f.kind == reflect.Slice {
					scVal, fChanged := v.scrubSensitiveCollection(fv, sourceMode, extra...)
					if fChanged {
						ensureCopy()
						out.Field(f.index).Set(scVal)
					}
					continue
				}
			}
			scVal, fChanged := v.scrubAnyReflect(fv, sourceMode, extra...)
			if fChanged {
				ensureCopy()
				out.Field(f.index).Set(scVal)
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	default:
		return rv, false
	}
}

// IsSensitiveFieldName reports whether a JSON/header/struct field name holds secret material.
func IsSensitiveFieldName(key string) bool {
	return isSensitiveFieldName(key)
}

func isSensitiveFieldName(key string) bool {
	raw := strings.TrimSpace(key)
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	switch lower {
	case "patchtoken", "patch_token", "patch-token",
		"approvaltoken", "approval_token", "approval-token",
		"hitltoken", "hitl_token", "hitl-token",
		"tokenusage", "token_usage", "tokenusagejson", "token_usage_json",
		"zerotokens", "zero_tokens",
		"maxtokens", "max_tokens", "prompttokens", "prompt_tokens",
		"completiontokens", "completion_tokens", "totaltokens", "total_tokens":
		return false
	}

	tokens := splitKeyTokens(raw)
	if len(tokens) == 0 {
		return false
	}
	last := tokens[len(tokens)-1]
	switch last {
	case "ref", "refs", "path", "paths", "mode", "kind", "type", "status",
		"count", "counts", "len", "length", "usage", "usagejson",
		"description", "desc", "label", "hint", "prompt", "prompts",
		"enabled", "required", "id", "ids", "name", "field", "prefix",
		"source", "policy", "version", "at", "time", "ms", "fp":
		return false
	}

	switch last {
	case "secret", "secrets", "password", "passwords", "passwd", "pwd", "pass", "passphrase",
		"authorization", "token", "tokens", "cookie", "cookies", "credential", "credentials":
		return true
	case "key", "keys":
		if len(tokens) >= 2 {
			prev := tokens[len(tokens)-2]
			switch prev {
			case "api", "access", "secret", "private", "auth", "signing", "master",
				"client", "encryption", "ssh", "session", "bearer", "webhook", "r2":
				return true
			}
		}
	}

	joined := strings.Join(tokens, "")
	for _, suf := range []string{
		"password", "passwords", "passwd", "passphrase", "apikey", "accesskey",
		"secretkey", "privatekey", "clientsecret", "accesstoken", "refreshtoken",
		"authtoken", "apitoken", "bearertoken", "sessiontoken", "idtoken",
		"oauthtoken", "setcookie", "authorization",
	} {
		if strings.HasSuffix(joined, suf) {
			return true
		}
	}
	return false
}

func splitKeyTokens(s string) []string {
	var tokens []string
	var cur []rune
	runes := []rune(s)
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if r == '_' || r == '-' || r == '.' || r == ' ' || r == '/' {
			flush()
			continue
		}
		if unicode.IsUpper(r) && len(cur) > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, unicode.ToLower(r))
	}
	flush()
	return tokens
}
