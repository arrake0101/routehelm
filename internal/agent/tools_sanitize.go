package agent

import (
	"encoding/json"
	"maps"
	"strings"

	"routehelm/internal/probe"
	"routehelm/internal/vault"
)

func trimASCIIOrSpace(s string) string {
	start := 0
	for start < len(s) {
		c := s[start]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			start++
			continue
		}
		if c >= 0x80 {
			return strings.TrimSpace(s[start:])
		}
		break
	}
	end := len(s)
	for end > start {
		c := s[end-1]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
			end--
			continue
		}
		if c >= 0x80 {
			return strings.TrimSpace(s[start:end])
		}
		break
	}
	return s[start:end]
}

func asciiEqualFold(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func isCreateHostToolName(raw string) bool {
	s := raw
	if len(s) > 0 && (s[0] <= ' ' || s[0] >= 0x80 || s[len(s)-1] <= ' ' || s[len(s)-1] >= 0x80) {
		s = trimASCIIOrSpace(s)
	}
	const target = "vps_create_host"
	if s == target {
		return true
	}
	if len(s) != len(target) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '.' {
			c = '_'
		} else if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != target[i] {
			return false
		}
	}
	return true
}

var (
	sensLastMask = buildSensLastMask()
	sensPrevMask = buildSensPrevMask()
)

func buildSensLastMask() [256]uint8 {
	var m [256]uint8
	m['d'], m['D'] = 1<<0, 1<<0
	m['e'], m['E'] = 1<<1, 1<<1
	m['l'], m['L'] = 1<<2, 1<<2
	m['n'], m['N'] = 1<<3, 1<<3
	m['s'], m['S'] = 1<<4, 1<<4
	m['t'], m['T'] = 1<<5, 1<<5
	m['y'], m['Y'] = 1<<6, 1<<6
	for _, b := range []byte{'_', '-', '.', ' ', '/', '\t', '\n', '\r', '\v', '\f'} {
		m[b] = 0xFF
	}
	for i := 0x80; i < 256; i++ {
		m[i] = 0xFF
	}
	return m
}

func buildSensPrevMask() [256]uint8 {
	var m [256]uint8
	m['r'], m['R'] = 1<<0, 1<<0
	m['w'], m['W'] = 1<<0, 1<<0
	m['s'], m['S'] = 1<<1|1<<4, 1<<1|1<<4
	m['i'], m['I'] = 1<<1, 1<<1
	m['a'], m['A'] = 1<<2, 1<<2
	m['e'], m['E'] = 1<<3|1<<4|1<<5|1<<6, 1<<3|1<<4|1<<5|1<<6
	m['o'], m['O'] = 1<<3, 1<<3
	for _, b := range []byte{'t', 'T', 'd', 'D', 'n', 'N', 'l', 'L', 'y', 'Y'} {
		m[b] |= 1 << 4
	}
	for _, b := range []byte{'_', '-', '.', ' ', '/', '\t', '\n', '\r', '\v', '\f'} {
		m[b] = 0xFF
	}
	for i := 0x80; i < 256; i++ {
		m[i] = 0xFF
	}
	return m
}

func isSensitiveToolArgKey(key string) bool {
	if len(key) < 3 {
		return false
	}
	if sensLastMask[key[len(key)-1]]&sensPrevMask[key[len(key)-2]] == 0 {
		return false
	}
	return isSensitiveToolArgKeySlow(key)
}

func isSensitiveToolArgKeySlow(key string) bool {
	k := key
	n := len(k)
	if k[0] <= ' ' || k[0] >= 0x80 || k[n-1] <= ' ' || k[n-1] >= 0x80 {
		k = trimASCIIOrSpace(k)
		n = len(k)
	}
	if n < 3 {
		return false
	}
	end := n
	if c := k[end-1]; c == '_' || c == '-' || c == '.' || c == ' ' || c == '/' {
		for end > 0 {
			c = k[end-1]
			if c == '_' || c == '-' || c == '.' || c == ' ' || c == '/' {
				end--
				continue
			}
			break
		}
		if end < 3 {
			return false
		}
	}
	last := k[end-1]
	prev := k[end-2]
	if last >= 0x80 || prev >= 0x80 {
		return vault.IsSensitiveFieldName(k)
	}
	if sensLastMask[last]&sensPrevMask[prev] == 0 {
		return false
	}
	if end == n {
		switch last | 0x20 {
		case 'd':
			if (n == 8 && asciiEqualFold(k, "password")) ||
				(n == 6 && asciiEqualFold(k, "passwd")) ||
				(n == 3 && asciiEqualFold(k, "pwd")) {
				return true
			}
		case 'e':
			if (n == 10 && asciiEqualFold(k, "passphrase")) ||
				(n == 6 && asciiEqualFold(k, "cookie")) {
				return true
			}
		case 'n':
			if prev|0x20 == 'o' {
				if n < 13 {
					return false
				}
				if n == 13 && asciiEqualFold(k, "authorization") {
					return true
				}
			} else if n == 5 && asciiEqualFold(k, "token") {
				return true
			}
		case 's':
			if n == 4 && asciiEqualFold(k, "pass") {
				return true
			}
		case 't':
			if n == 6 && asciiEqualFold(k, "secret") {
				return true
			}
		case 'y':
			switch n {
			case 6:
				if asciiEqualFold(k, "apikey") {
					return true
				}
			case 7:
				if asciiEqualFold(k, "api_key") {
					return true
				}
			case 10:
				if asciiEqualFold(k, "privatekey") {
					return true
				}
			case 11:
				if asciiEqualFold(k, "private_key") {
					return true
				}
			}
		}
	} else if (last|0x20 == 'n') && (prev|0x20 == 'o') && end < 13 {
		return false
	}
	return vault.IsSensitiveFieldName(k)
}

func shouldRedactToolArgString(s string) bool {
	n := len(s)
	if n == 0 {
		return false
	}
	if s[0] > ' ' && s[0] < 0x80 && s[n-1] > ' ' && s[n-1] < 0x80 &&
		s[0] != 'v' && s[0] != '{' && strings.IndexByte(s, '{') < 0 {
		return true
	}
	return shouldRedactToolArgStringSlow(s)
}

func shouldRedactToolArgStringSlow(s string) bool {
	trimmed := trimASCIIOrSpace(s)
	if len(trimmed) == 0 {
		return false
	}
	if len(s) >= 8 && s[0] == 'v' && strings.HasPrefix(s, "vault://") && vault.IsAnyVaultRef(s) {
		return false
	}
	if len(trimmed) >= 6 && trimmed[0] == '{' && trimmed[1] == '{' &&
		trimmed[len(trimmed)-1] == '}' && trimmed[len(trimmed)-2] == '}' &&
		vault.IsAirlockPlaceholder(trimmed) {
		return false
	}
	if strings.IndexByte(s, '{') >= 0 && strings.Contains(s, "{{vault://") {
		return false
	}
	return true
}

func redactRawHostText(v *vault.Vault, raw string) string {
	out := raw
	parsed := probe.ParseMerchantEmail(raw)
	secrets := [3]string{parsed.PrivateKey, parsed.Password, parsed.Passphrase}
	for _, s := range secrets {
		if trimmed := trimASCIIOrSpace(s); trimmed != "" {
			if !shouldRedactToolArgString(trimmed) {
				continue
			}
			out = strings.ReplaceAll(out, trimmed, vault.RedactedPlaceholder)
		}
	}
	if v != nil {
		out = v.ScrubText(out)
	}
	return out
}

var redactedSecretAny any = vault.RedactedPlaceholder

func sanitizeToolCallArgs(v *vault.Vault, toolName string, args map[string]any) map[string]any {
	if args == nil {
		return nil
	}
	isCreateHost := isCreateHostToolName(toolName)
	clean, _ := sanitizeToolCallArgsMap(v, isCreateHost, false, args)
	return clean
}

func sanitizeToolCallArgsMap(v *vault.Vault, isCreateHost, sourceMode bool, args map[string]any) (map[string]any, bool) {
	if len(args) == 0 {
		return args, false
	}
	if v == nil {
		return sanitizeToolCallArgsMapNoVault(isCreateHost, args)
	}
	var clean map[string]any
	mapSourceMode := sourceMode
	if !mapSourceMode {
		if tn, ok := args["toolName"].(string); ok && (tn == "flow_inspect" || tn == "flow_upsert") {
			mapSourceMode = true
		} else if ak, ok := args["approvalKind"].(string); ok && ak == "flow_run" {
			mapSourceMode = true
		}
	}
	for k, val := range args {
		isFilePathKey := mapSourceMode && (strings.IndexByte(k, '/') >= 0 || strings.IndexByte(k, '\\') >= 0)
		childSourceMode := mapSourceMode || k == "fileContents" || k == "rawYaml" || k == "flowYaml"
		if !isFilePathKey && len(k) >= 3 && sensLastMask[k[len(k)-1]]&sensPrevMask[k[len(k)-2]] != 0 && isSensitiveToolArgKeySlow(k) {
			if next, changed := sanitizeSensitiveToolArgValue(v, isCreateHost, childSourceMode, val); changed {
				if clean == nil {
					clean = maps.Clone(args)
				}
				clean[k] = next
			}
			continue
		}
		if isCreateHost && len(k) == 7 && (k[0] == 'r' || k[0] == 'R') && asciiEqualFold(k, "rawtext") {
			if s, ok := val.(string); ok && trimASCIIOrSpace(s) != "" {
				if next := redactRawHostText(v, s); next != s {
					if clean == nil {
						clean = maps.Clone(args)
					}
					clean[k] = next
				}
				continue
			}
		}
		if next, changed := sanitizeToolCallArgsValue(v, isCreateHost, childSourceMode, val); changed {
			if clean == nil {
				clean = maps.Clone(args)
			}
			clean[k] = next
		}
	}
	if clean == nil {
		return args, false
	}
	return clean, true
}

func sanitizeToolCallArgsMapNoVault(isCreateHost bool, args map[string]any) (map[string]any, bool) {
	var clean map[string]any
	for k, val := range args {
		if len(k) >= 3 && sensLastMask[k[len(k)-1]]&sensPrevMask[k[len(k)-2]] != 0 && isSensitiveToolArgKeySlow(k) {
			if s, ok := val.(string); ok {
				if s != vault.RedactedPlaceholder && shouldRedactToolArgString(s) {
					if clean == nil {
						clean = maps.Clone(args)
					}
					clean[k] = redactedSecretAny
				}
				continue
			}
			if next, changed := sanitizeSensitiveToolArgValue(nil, isCreateHost, false, val); changed {
				if clean == nil {
					clean = maps.Clone(args)
				}
				clean[k] = next
			}
			continue
		}
		if isCreateHost && len(k) == 7 && (k[0] == 'r' || k[0] == 'R') && asciiEqualFold(k, "rawtext") {
			if s, ok := val.(string); ok && trimASCIIOrSpace(s) != "" {
				if next := redactRawHostText(nil, s); next != s {
					if clean == nil {
						clean = maps.Clone(args)
					}
					clean[k] = next
				}
				continue
			}
		}
		switch tv := val.(type) {
		case map[string]any:
			if next, changed := sanitizeToolCallArgsMapNoVault(isCreateHost, tv); changed {
				if clean == nil {
					clean = maps.Clone(args)
				}
				clean[k] = next
			}
		case []any:
			if next, changed := sanitizeToolCallArgsSliceNoVault(isCreateHost, tv); changed {
				if clean == nil {
					clean = maps.Clone(args)
				}
				clean[k] = next
			}
		case []map[string]any:
			if next, changed := sanitizeToolCallArgsMapSlice(nil, isCreateHost, false, tv); changed {
				if clean == nil {
					clean = maps.Clone(args)
				}
				clean[k] = next
			}
		}
	}
	if clean == nil {
		return args, false
	}
	return clean, true
}

func sanitizeToolCallArgsSliceNoVault(isCreateHost bool, src []any) ([]any, bool) {
	var out []any
	for i, item := range src {
		switch tv := item.(type) {
		case map[string]any:
			if next, changed := sanitizeToolCallArgsMapNoVault(isCreateHost, tv); changed {
				if out == nil {
					out = make([]any, len(src))
					copy(out[:i], src[:i])
				}
				out[i] = next
			} else if out != nil {
				out[i] = item
			}
		case []any:
			if next, changed := sanitizeToolCallArgsSliceNoVault(isCreateHost, tv); changed {
				if out == nil {
					out = make([]any, len(src))
					copy(out[:i], src[:i])
				}
				out[i] = next
			} else if out != nil {
				out[i] = item
			}
		case []map[string]any:
			if next, changed := sanitizeToolCallArgsMapSlice(nil, isCreateHost, false, tv); changed {
				if out == nil {
					out = make([]any, len(src))
					copy(out[:i], src[:i])
				}
				out[i] = next
			} else if out != nil {
				out[i] = item
			}
		default:
			if out != nil {
				out[i] = item
			}
		}
	}
	if out == nil {
		return src, false
	}
	return out, true
}

func sanitizeSensitiveToolArgValue(v *vault.Vault, isCreateHost, sourceMode bool, val any) (any, bool) {
	switch tv := val.(type) {
	case string:
		if shouldRedactToolArgString(tv) {
			if tv == vault.RedactedPlaceholder {
				return val, false
			}
			return redactedSecretAny, true
		}
		if v != nil && strings.IndexByte(tv, '{') >= 0 && strings.Contains(tv, "{{vault://") {
			if sc := v.ScrubText(tv); sc != tv {
				return sc, true
			}
		}
		return val, false
	case *string:
		if tv == nil {
			return val, false
		}
		if shouldRedactToolArgString(*tv) {
			if *tv == vault.RedactedPlaceholder {
				return val, false
			}
			redacted := vault.RedactedPlaceholder
			return &redacted, true
		}
		if v != nil && strings.IndexByte(*tv, '{') >= 0 && strings.Contains(*tv, "{{vault://") {
			if sc := v.ScrubText(*tv); sc != *tv {
				return &sc, true
			}
		}
		return val, false
	case []byte:
		if len(tv) > 0 && shouldRedactToolArgString(string(tv)) {
			if string(tv) == vault.RedactedPlaceholder {
				return val, false
			}
			return []byte(vault.RedactedPlaceholder), true
		}
		return val, false
	case json.RawMessage:
		if len(tv) == 0 {
			return val, false
		}
		var str string
		if json.Unmarshal(tv, &str) == nil {
			if shouldRedactToolArgString(str) {
				if str == vault.RedactedPlaceholder {
					return val, false
				}
				enc, _ := json.Marshal(vault.RedactedPlaceholder)
				return json.RawMessage(enc), true
			}
			return val, false
		}
		if v != nil {
			orig := string(tv)
			if sc := v.ScrubJSON(orig); sc != orig {
				return json.RawMessage(sc), true
			}
		}
		return val, false
	case []any:
		out, changed := sanitizeSensitiveToolArgSlice(v, isCreateHost, sourceMode, tv)
		if !changed {
			return val, false
		}
		return out, true
	case []string:
		out, changed := sanitizeSensitiveStringSlice(v, tv)
		if !changed {
			return val, false
		}
		return out, true
	case map[string]any:
		out, changed := sanitizeToolCallArgsMap(v, isCreateHost, sourceMode, tv)
		if !changed {
			return val, false
		}
		return out, true
	case []map[string]any:
		out, changed := sanitizeToolCallArgsMapSlice(v, isCreateHost, sourceMode, tv)
		if !changed {
			return val, false
		}
		return out, true
	default:
		return sanitizeToolCallArgsValue(v, isCreateHost, sourceMode, val)
	}
}

func sanitizeSensitiveToolArgSlice(v *vault.Vault, isCreateHost, sourceMode bool, src []any) ([]any, bool) {
	var out []any
	for i, item := range src {
		var next any
		changed := false
		if s, ok := item.(string); ok {
			if shouldRedactToolArgString(s) {
				if s != vault.RedactedPlaceholder {
					next = redactedSecretAny
					changed = true
				}
			} else if v != nil && strings.IndexByte(s, '{') >= 0 && strings.Contains(s, "{{vault://") {
				if sc := v.ScrubText(s); sc != s {
					next = sc
					changed = true
				}
			}
		} else {
			next, changed = sanitizeToolCallArgsValue(v, isCreateHost, sourceMode, item)
		}
		if changed {
			if out == nil {
				out = make([]any, len(src))
				copy(out[:i], src[:i])
			}
			out[i] = next
		} else if out != nil {
			out[i] = item
		}
	}
	if out == nil {
		return src, false
	}
	return out, true
}

func sanitizeSensitiveStringSlice(v *vault.Vault, src []string) ([]string, bool) {
	var out []string
	for i, s := range src {
		next := s
		if shouldRedactToolArgString(s) {
			next = vault.RedactedPlaceholder
		} else if v != nil && strings.IndexByte(s, '{') >= 0 && strings.Contains(s, "{{vault://") {
			next = v.ScrubText(s)
		}
		if next != s {
			if out == nil {
				out = make([]string, len(src))
				copy(out[:i], src[:i])
			}
			out[i] = next
		} else if out != nil {
			out[i] = s
		}
	}
	if out == nil {
		return src, false
	}
	return out, true
}

func sanitizeToolCallArgsSlice(v *vault.Vault, isCreateHost, sourceMode bool, src []any) ([]any, bool) {
	if v == nil {
		return sanitizeToolCallArgsSliceNoVault(isCreateHost, src)
	}
	var out []any
	for i, item := range src {
		next, changed := sanitizeToolCallArgsValue(v, isCreateHost, sourceMode, item)
		if changed {
			if out == nil {
				out = make([]any, len(src))
				copy(out[:i], src[:i])
			}
			out[i] = next
		} else if out != nil {
			out[i] = item
		}
	}
	if out == nil {
		return src, false
	}
	return out, true
}

func sanitizeToolCallArgsMapSlice(v *vault.Vault, isCreateHost, sourceMode bool, src []map[string]any) ([]map[string]any, bool) {
	var out []map[string]any
	for i, item := range src {
		if item == nil {
			continue
		}
		if next, changed := sanitizeToolCallArgsMap(v, isCreateHost, sourceMode, item); changed {
			if out == nil {
				out = make([]map[string]any, len(src))
				copy(out[:i], src[:i])
			}
			out[i] = next
		} else if out != nil {
			out[i] = item
		}
	}
	if out == nil {
		return src, false
	}
	return out, true
}

func sanitizeToolCallArgsValue(v *vault.Vault, isCreateHost, sourceMode bool, val any) (any, bool) {
	switch tv := val.(type) {
	case string:
		if v == nil {
			return val, false
		}
		var sc string
		if sourceMode {
			sc = v.ScrubSourceCode(tv)
		} else {
			sc = v.ScrubText(tv)
		}
		if sc == tv {
			return val, false
		}
		return sc, true
	case map[string]any:
		out, changed := sanitizeToolCallArgsMap(v, isCreateHost, sourceMode, tv)
		if !changed {
			return val, false
		}
		return out, true
	case []any:
		out, changed := sanitizeToolCallArgsSlice(v, isCreateHost, sourceMode, tv)
		if !changed {
			return val, false
		}
		return out, true
	case []map[string]any:
		out, changed := sanitizeToolCallArgsMapSlice(v, isCreateHost, sourceMode, tv)
		if !changed {
			return val, false
		}
		return out, true
	case []string:
		if v == nil {
			return val, false
		}
		var out []string
		for i, s := range tv {
			var sc string
			if sourceMode {
				sc = v.ScrubSourceCode(s)
			} else {
				sc = v.ScrubText(s)
			}
			if sc != s {
				if out == nil {
					out = make([]string, len(tv))
					copy(out[:i], tv[:i])
				}
				out[i] = sc
			} else if out != nil {
				out[i] = s
			}
		}
		if out == nil {
			return val, false
		}
		return out, true
	case nil, bool, int, int64, float64, float32, uint, uint64, json.Number:
		return val, false
	default:
		if v == nil {
			return val, false
		}
		var sc any
		if sourceMode {
			sc = v.ScrubSourceAny(val)
		} else {
			sc = v.ScrubAny(val)
		}
		return sc, true
	}
}
