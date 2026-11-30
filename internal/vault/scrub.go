package vault

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const RedactedPlaceholder = "[REDACTED_SECRET]"

var (
	reVaultHandle     = regexp.MustCompile(`vault://(?:ssh|providers|scripts|generic|api|proxy|secret|connector|probe|ephemeral)/[a-zA-Z0-9._-]+`)
	reLegacyCred      = regexp.MustCompile(`cred_[a-z]+_[a-f0-9]+`)
	rePEMBlock        = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reTruncatedPEM    = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*`)
	reURLCreds        = regexp.MustCompile(`((?:https?|socks5h?|ssh|postgres(?:ql)?|mysql|mariadb|rediss?|mongodb(?:\+srv)?|amqps?|s?ftp)://)([^:/\s@]*)?:([^\s/]+)@((?:\[[0-9a-fA-F:]+\]|[^\s/@?#:]+)(?::\d+)?)`)
	reAuthHeader      = regexp.MustCompile(`(?i)((?:Proxy-)?Authorization\s*:\s*(?:Bearer|Basic|Token|Digest|ApiKey)\s+|Bearer\s+)([A-Za-z0-9._~+/=-]{6,})`)
	reCookieHeader    = regexp.MustCompile(`(?i)(\b(?:Set-)?Cookie\s*:\s*)([^\r\n"'{}]+)`)
	reKnownTokens     = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{12,}|ghp_[A-Za-z0-9]{12,}|github_pat_[A-Za-z0-9_]{16,}|AIza[0-9A-Za-z_-]{16,}|cfat_[A-Za-z0-9_-]{12,}|xoxb-[A-Za-z0-9-]{12,}|km_(?:live|test)_[A-Za-z0-9_-]{4,})\b`)
	reKVSecret        = regexp.MustCompile(`(?i)(?:(["'])([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)["']|\b([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)\b)(\s*[:=]\s*|\s+is\s+)(?:"([^"]+)"|'([^']+)'|([^\s,;'"` + "`" + `}\]]+))`)
	reEscapedKVSecret = regexp.MustCompile(`(?i)(\\"([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|authorization|token|passphrase|set[_-]?cookie|cookie)|(?:[A-Za-z0-9_.-]*[_.-])?pass)\\"\s*:\s*\\")((?:[^"\\]|\\.)+)(\\")`)
	reCJKPassword     = regexp.MustCompile(`(密码|口令|密钥|秘钥|令牌)(?:为|是|[:：=])\s*([^\s，。,；;"'\]}]+)`)
)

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

	// Collect opaque vault:// / cred_* handle spans so we never corrupt handle references.
	preservedSpans := reVaultHandle.FindAllIndex(out, -1)
	preservedSpans = append(preservedSpans, reLegacyCred.FindAllIndex(out, -1)...)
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
		if IsAnyVaultRef(seg) || reLegacyCred.MatchString(seg) || strings.HasPrefix(seg, "[REDACTED") {
			return
		}
		for i := start; i < end; i++ {
			out[i] = '*'
		}
		scrubbed = true
	}

	var dynamicSecrets []string
	if v != nil {
		v.mu.RLock()
		for s := range v.activeSecrets {
			if len(s) >= 4 {
				dynamicSecrets = append(dynamicSecrets, s)
			}
		}
		v.mu.RUnlock()
		dynamicSecrets = append(dynamicSecrets, v.collectEphemeralScrubSecrets()...)
	}
	for _, ex := range extra {
		ex = strings.TrimSpace(ex)
		if len(ex) >= 4 && !IsAnyVaultRef(ex) && !reLegacyCred.MatchString(ex) {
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
			secBytes := []byte(sec)
			searchFrom := 0
			for searchFrom < len(out) {
				idx := strings.Index(string(out[searchFrom:]), sec)
				if idx < 0 {
					break
				}
				absStart := searchFrom + idx
				maskSpan(absStart, absStart+len(secBytes))
				searchFrom = absStart + len(secBytes)
			}
		}
	}

	// Same-length masking for well-known secret patterns (PEM, known tokens, auth headers, URL creds)
	for _, loc := range rePEMBlock.FindAllIndex(out, -1) {
		maskSpan(loc[0], loc[1])
	}
	for _, loc := range reKnownTokens.FindAllIndex(out, -1) {
		maskSpan(loc[0], loc[1])
	}
	for _, sub := range reAuthHeader.FindAllSubmatchIndex(out, -1) {
		if len(sub) >= 6 {
			maskSpan(sub[4], sub[5])
		}
	}
	for _, sub := range reURLCreds.FindAllSubmatchIndex(out, -1) {
		if len(sub) >= 8 {
			maskSpan(sub[6], sub[7])
		}
	}
	return out, scrubbed
}

// ScrubText removes all registered plaintext secrets, ephemeral secrets, extra secrets,
// and common secret patterns while preserving opaque vault:// and cred_* reference handles.
func (v *Vault) ScrubText(text string, extra ...string) string {
	if text == "" {
		return text
	}

	var dynamicSecrets []string
	if v != nil {
		v.mu.RLock()
		for s := range v.activeSecrets {
			if len(s) >= 4 {
				dynamicSecrets = append(dynamicSecrets, s)
			}
		}
		v.mu.RUnlock()
		dynamicSecrets = append(dynamicSecrets, v.collectEphemeralScrubSecrets()...)
	}
	for _, ex := range extra {
		ex = strings.TrimSpace(ex)
		if len(ex) >= 4 && !IsAnyVaultRef(ex) && !reLegacyCred.MatchString(ex) {
			dynamicSecrets = append(dynamicSecrets, ex)
		}
	}

	// Preserve opaque handles with temporary unique markers.
	preserved := make([]string, 0)
	masked := reVaultHandle.ReplaceAllStringFunc(text, func(m string) string {
		idx := len(preserved)
		preserved = append(preserved, m)
		return fmt.Sprintf("\x00RHV%d\x00", idx)
	})
	masked = reLegacyCred.ReplaceAllStringFunc(masked, func(m string) string {
		idx := len(preserved)
		preserved = append(preserved, m)
		return fmt.Sprintf("\x00RHV%d\x00", idx)
	})

	// Sort longest-first so compound secrets are redacted completely before substrings.
	if len(dynamicSecrets) > 0 {
		sort.Slice(dynamicSecrets, func(i, j int) bool {
			if len(dynamicSecrets[i]) != len(dynamicSecrets[j]) {
				return len(dynamicSecrets[i]) > len(dynamicSecrets[j])
			}
			return dynamicSecrets[i] < dynamicSecrets[j]
		})
		for _, sec := range dynamicSecrets {
			masked = strings.ReplaceAll(masked, sec, RedactedPlaceholder)
		}
	}

	masked = rePEMBlock.ReplaceAllString(masked, RedactedPlaceholder)
	masked = reTruncatedPEM.ReplaceAllString(masked, RedactedPlaceholder)
	masked = reURLCreds.ReplaceAllString(masked, "${1}${2}:"+RedactedPlaceholder+"@${4}")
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
	masked = reKnownTokens.ReplaceAllString(masked, RedactedPlaceholder)

	masked = reEscapedKVSecret.ReplaceAllStringFunc(masked, func(full string) string {
		m := reEscapedKVSecret.FindStringSubmatch(full)
		if len(m) < 5 {
			return full
		}
		keyName, val := m[2], m[3]
		if !isSensitiveFieldName(keyName) {
			return full
		}
		if strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") || strings.Contains(val, "{{vault://") {
			return full
		}
		return m[1] + RedactedPlaceholder + m[4]
	})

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
		if strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") || strings.Contains(val, "{{vault://") {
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

	masked = reCJKPassword.ReplaceAllStringFunc(masked, func(full string) string {
		m := reCJKPassword.FindStringSubmatch(full)
		if len(m) < 3 {
			return full
		}
		val := m[2]
		if strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") {
			return full
		}
		idx := strings.Index(full, val)
		if idx < 0 {
			return full
		}
		return full[:idx] + RedactedPlaceholder
	})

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
		v.mu.RLock()
		for s := range v.activeSecrets {
			if len(s) > hold {
				hold = len(s)
			}
		}
		v.mu.RUnlock()
		for _, s := range v.collectEphemeralScrubSecrets() {
			if len(s) > hold {
				hold = len(s)
			}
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
	if beginIdx := strings.Index(s.raw, "-----BEGIN "); beginIdx >= 0 {
		rest := s.raw[beginIdx:]
		if !strings.Contains(rest, "-----END ") && len(rest) < 16*1024 {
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

// ScrubAny recursively scrubs strings inside maps, slices, pointers, and structs.
func (v *Vault) ScrubAny(val any, extra ...string) any {
	if val == nil {
		return nil
	}
	return v.scrubAnyReflect(reflect.ValueOf(val), extra...).Interface()
}

func (v *Vault) scrubSensitiveCollection(rv reflect.Value, extra ...string) reflect.Value {
	if !rv.IsValid() {
		return rv
	}
	if rv.Kind() == reflect.Interface && !rv.IsNil() {
		elem := v.scrubSensitiveCollection(rv.Elem(), extra...)
		out := reflect.New(rv.Type()).Elem()
		out.Set(elem)
		return out
	}
	if rv.Kind() == reflect.Slice && !rv.IsNil() {
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			item := rv.Index(i)
			if strVal, ok := extractStringValue(item); ok && shouldRedactFieldString(strVal) {
				if item.Kind() == reflect.Interface {
					out.Index(i).Set(reflect.ValueOf(RedactedPlaceholder))
					continue
				}
				if item.Kind() == reflect.String {
					rep := reflect.New(item.Type()).Elem()
					rep.SetString(RedactedPlaceholder)
					out.Index(i).Set(rep)
					continue
				}
			}
			out.Index(i).Set(v.scrubAnyReflect(item, extra...))
		}
		return out
	}
	return v.scrubAnyReflect(rv, extra...)
}

func shouldRedactFieldString(s string) bool {
	return s != "" && !IsAnyVaultRef(s) && !strings.HasPrefix(s, "[REDACTED") && !strings.Contains(s, "{{vault://")
}

func (v *Vault) scrubAnyReflect(rv reflect.Value, extra ...string) reflect.Value {
	if !rv.IsValid() {
		return rv
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return rv
		}
		scrubbed := v.scrubAnyReflect(rv.Elem(), extra...)
		out := reflect.New(rv.Type()).Elem()
		out.Set(scrubbed)
		return out
	case reflect.Pointer:
		if rv.IsNil() {
			return rv
		}
		elem := v.scrubAnyReflect(rv.Elem(), extra...)
		ptr := reflect.New(rv.Type().Elem())
		ptr.Elem().Set(elem)
		return ptr
	case reflect.String:
		out := reflect.New(rv.Type()).Elem()
		out.SetString(v.ScrubText(rv.String(), extra...))
		return out
	case reflect.Slice:
		if rv.IsNil() {
			return rv
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(v.scrubAnyReflect(rv.Index(i), extra...))
		}
		return out
	case reflect.Array:
		out := reflect.New(rv.Type()).Elem()
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(v.scrubAnyReflect(rv.Index(i), extra...))
		}
		return out
	case reflect.Map:
		if rv.IsNil() {
			return rv
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			mk := iter.Key()
			mv := iter.Value()
			keyStr := ""
			if mk.Kind() == reflect.String {
				keyStr = mk.String()
			}
			if keyStr != "" && isSensitiveFieldName(keyStr) {
				if strVal, ok := extractStringValue(mv); ok && shouldRedactFieldString(strVal) {
					if mv.Kind() == reflect.Interface {
						out.SetMapIndex(mk, reflect.ValueOf(RedactedPlaceholder))
						continue
					}
					if mv.Kind() == reflect.String {
						rep := reflect.New(mv.Type()).Elem()
						rep.SetString(RedactedPlaceholder)
						out.SetMapIndex(mk, rep)
						continue
					}
				}
				out.SetMapIndex(mk, v.scrubSensitiveCollection(mv, extra...))
				continue
			}
			out.SetMapIndex(mk, v.scrubAnyReflect(mv, extra...))
		}
		return out
	case reflect.Struct:
		out := reflect.New(rv.Type()).Elem()
		out.Set(rv)
		rt := rv.Type()
		for i := 0; i < rv.NumField(); i++ {
			sf := rt.Field(i)
			fv := out.Field(i)
			if !fv.CanSet() {
				continue
			}
			jsonName := strings.Split(sf.Tag.Get("json"), ",")[0]
			sensitive := isSensitiveFieldName(sf.Name) || (jsonName != "" && jsonName != "-" && isSensitiveFieldName(jsonName))
			if sensitive {
				if fv.Kind() == reflect.String {
					s := fv.String()
					if shouldRedactFieldString(s) {
						fv.SetString(RedactedPlaceholder)
						continue
					}
				} else if fv.Kind() == reflect.Slice {
					fv.Set(v.scrubSensitiveCollection(rv.Field(i), extra...))
					continue
				}
			}
			fv.Set(v.scrubAnyReflect(rv.Field(i), extra...))
		}
		return out
	default:
		return rv
	}
}

func extractStringValue(rv reflect.Value) (string, bool) {
	if !rv.IsValid() {
		return "", false
	}
	if rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return "", false
		}
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.String {
		return rv.String(), true
	}
	return "", false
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
