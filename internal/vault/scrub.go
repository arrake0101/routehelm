package vault

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

const RedactedPlaceholder = "[REDACTED_SECRET]"

var (
	reVaultHandle  = regexp.MustCompile(`vault://(?:ssh|providers|scripts|generic|api|proxy|secret|connector|ephemeral)/[a-zA-Z0-9._-]+`)
	reLegacyCred   = regexp.MustCompile(`cred_[a-z]+_[a-f0-9]+`)
	rePEMBlock     = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reTruncatedPEM = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*`)
	reURLCreds     = regexp.MustCompile(`((?:https?|socks5h?|ssh)://)([^:/\s@]+):([^\s/]+)@((?:\[[0-9a-fA-F:]+\]|[^\s/@?#:]+)(?::\d+)?)`)
	reBearerAuth   = regexp.MustCompile(`(?i)(Authorization\s*:\s*Bearer\s+|Bearer\s+)([A-Za-z0-9._~+/=-]{8,})`)
	reKnownTokens  = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9_-]{12,}|ghp_[A-Za-z0-9]{12,}|github_pat_[A-Za-z0-9_]{16,}|AIza[0-9A-Za-z_-]{16,}|cfat_[A-Za-z0-9_-]{12,}|xoxb-[A-Za-z0-9-]{12,}|km_(?:live|test)_[A-Za-z0-9_-]{4,})\b`)
	reKVSecret     = regexp.MustCompile(`(?i)(?:(["'])([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|authorization|token|passphrase))["']|\b([A-Za-z0-9_.-]*(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|authorization|token|passphrase))\b)(\s*[:=]\s*|\s+is\s+)(?:"([^"]+)"|'([^']+)'|([^\s,;'"` + "`" + `}\]]+))`)
	reCJKPassword  = regexp.MustCompile(`(密码|口令|密钥|令牌)(?:为|是|[:：=]\s*)([^\s，。,；;]+)`)
)

// ScrubText removes all registered plaintext secrets, extra secrets, and common secret patterns
// while preserving opaque vault:// and cred_* reference handles.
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
	masked = reBearerAuth.ReplaceAllString(masked, "${1}"+RedactedPlaceholder)
	masked = reKnownTokens.ReplaceAllString(masked, RedactedPlaceholder)

	masked = reKVSecret.ReplaceAllStringFunc(masked, func(full string) string {
		m := reKVSecret.FindStringSubmatch(full)
		if len(m) < 8 {
			return full
		}
		keyQuote, quotedKey, unquotedKey, sep := m[1], m[2], m[3], m[4]
		keyPart := unquotedKey
		if quotedKey != "" {
			keyPart = keyQuote + quotedKey + keyQuote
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
		if strings.Contains(val, "\x00RHV") || strings.HasPrefix(val, "[REDACTED") {
			return full
		}
		if valQuote == "" {
			lv := strings.ToLower(val)
			if lv == "true" || lv == "false" || lv == "null" || lv == "bearer" || lv == "basic" || strings.HasPrefix(val, "[") || strings.HasPrefix(val, "{") {
				return full
			}
		}
		if keyQuote != "" && valQuote != "" {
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

// ScrubAny recursively scrubs strings inside maps, slices, pointers, and structs.
func (v *Vault) ScrubAny(val any, extra ...string) any {
	if val == nil {
		return nil
	}
	return v.scrubAnyReflect(reflect.ValueOf(val), extra...).Interface()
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
				if strVal, ok := extractStringValue(mv); ok && strVal != "" && !IsAnyVaultRef(strVal) && !strings.HasPrefix(strVal, "[REDACTED") && !strings.Contains(strVal, "{{vault://") {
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
			if sensitive && fv.Kind() == reflect.String {
				s := fv.String()
				if s != "" && !IsAnyVaultRef(s) && !strings.HasPrefix(s, "[REDACTED") && !strings.Contains(s, "{{vault://") {
					fv.SetString(RedactedPlaceholder)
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

func isSensitiveFieldName(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	switch lower {
	case "secret", "password", "passwd", "pwd", "passphrase",
		"apikey", "api_key", "api-key", "x-api-key", "x_api_key",
		"accesskey", "access_key", "access-key",
		"secretkey", "secret_key", "secret-key",
		"authorization", "token", "privatekey", "private_key", "private-key":
		return true
	default:
		return false
	}
}
