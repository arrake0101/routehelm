package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"routehelm/internal/lazyre"
	"sort"
	"strings"
)

var (
	reSecretKey     = lazyre.Regexp{Pattern: `^[A-Za-z0-9_.-]{1,64}$`}
	reTemplateToken = lazyre.Regexp{Pattern: `\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`}
)

// ParseSecretsFile parses the contents of $RH_SECRETS_FILE (0600).
// Supports BOTH JSON object (`{"vless_uuid":"..."}`) and KEY=VALUE dotenv lines.
func ParseSecretsFile(raw []byte) (map[string]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	out := make(map[string]string)

	if trimmed[0] == '{' {
		var obj map[string]any
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return nil, fmt.Errorf("parse RH_SECRETS_FILE json: %w", err)
		}
		for k, v := range obj {
			ck := strings.TrimSpace(k)
			if !reSecretKey.MatchString(ck) {
				return nil, fmt.Errorf("invalid secret key %q in RH_SECRETS_FILE", k)
			}
			val := strings.TrimSpace(toStringValue(v))
			if val != "" {
				out[ck] = val
			}
		}
		return out, nil
	}

	// Fallback: KEY=VALUE dotenv lines
	lines := strings.Split(strings.ReplaceAll(string(trimmed), "\r\n", "\n"), "\n")
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		eq := strings.IndexByte(l, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(l[:eq])
		v := strings.TrimSpace(l[eq+1:])
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if !reSecretKey.MatchString(k) {
			return nil, fmt.Errorf("invalid secret key %q in RH_SECRETS_FILE", k)
		}
		if v != "" {
			out[k] = v
		}
	}
	return out, nil
}

// SealSecretsIntoVault parses raw $RH_SECRETS_FILE bytes, seals every non-empty secret into VaultPort,
// and returns opaque vault:// refs (for downstream {{steps.<id>.secrets.<key>}}) plus the plaintext list
// strictly for immediate in-memory log scrubbing.
func SealSecretsIntoVault(
	ctx context.Context,
	vault VaultPort,
	slug, hostID, stepID string,
	rawSecrets []byte,
) (refs map[string]string, plainValues []string, err error) {
	parsed, err := ParseSecretsFile(rawSecrets)
	if err != nil {
		return nil, nil, err
	}
	if len(parsed) == 0 {
		return nil, nil, nil
	}
	if vault == nil {
		return nil, nil, fmt.Errorf("vault port unavailable to seal %d secrets from step %s", len(parsed), stepID)
	}

	keys := make([]string, 0, len(parsed))
	for k := range parsed {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	refs = make(map[string]string, len(keys))
	plainValues = make([]string, 0, len(keys))
	scope := fmt.Sprintf("flow/%s/%s/%s", slug, hostID, stepID)

	for _, k := range keys {
		val := parsed[k]
		plainValues = append(plainValues, val)
		ref, serr := vault.StoreFlowSecret(ctx, scope, k, val)
		if serr != nil {
			return nil, plainValues, fmt.Errorf("seal flow secret %s: %w", k, serr)
		}
		refs[k] = ref
	}
	return refs, plainValues, nil
}

// ScrubPlainValues strips both explicit per-step secrets and all Vault-managed secrets from text.
func ScrubPlainValues(text string, plainValues []string, vault VaultPort) string {
	out := text
	for _, pv := range plainValues {
		if len(pv) >= 4 {
			out = strings.ReplaceAll(out, pv, "[REDACTED:FLOW_SECRET]")
		}
	}
	if vault != nil {
		out = vault.ScrubText(out)
	}
	return out
}

// ScrubAnyValue recursively scrubs secrets out of arbitrary maps/slices/strings.
func ScrubAnyValue(v any, plainValues []string, vault VaultPort) any {
	switch t := v.(type) {
	case string:
		return ScrubPlainValues(t, plainValues, vault)
	case []string:
		cp := make([]string, len(t))
		for i, s := range t {
			cp[i] = ScrubPlainValues(s, plainValues, vault)
		}
		return cp
	case []any:
		cp := make([]any, len(t))
		for i, item := range t {
			cp[i] = ScrubAnyValue(item, plainValues, vault)
		}
		return cp
	case map[string]any:
		cp := make(map[string]any, len(t))
		for k, val := range t {
			cp[k] = ScrubAnyValue(val, plainValues, vault)
		}
		return cp
	case map[string]string:
		cp := make(map[string]string, len(t))
		for k, val := range t {
			cp[k] = ScrubPlainValues(val, plainValues, vault)
		}
		return cp
	default:
		if vault != nil {
			return vault.ScrubAny(v)
		}
		return v
	}
}

// RenderTemplate resolves {{params.x}}, {{host.x}}, {{steps.<id>.data.x}}, and {{steps.<id>.secrets.x}}
// strictly into non-secret strings or opaque vault:// handles (NEVER plaintext secret values!).
func RenderTemplate(raw string, scope map[string]any) string {
	if !strings.Contains(raw, "{{") {
		return raw
	}
	return reTemplateToken.ReplaceAllStringFunc(raw, func(match string) string {
		sub := reTemplateToken.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		segs := strings.Split(sub[1], ".")
		val := lookupPath(scope, segs)
		if val == nil {
			return ""
		}
		return toStringValue(val)
	})
}

// ResolveTemplateMap expands template placeholders across a step's params map.
func ResolveTemplateMap(in map[string]any, scope map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch tv := v.(type) {
		case string:
			out[k] = RenderTemplate(tv, scope)
		case map[string]any:
			out[k] = ResolveTemplateMap(tv, scope)
		default:
			out[k] = v
		}
	}
	return out
}

// IsVaultRef returns true when s is an opaque vault:// reference.
func IsVaultRef(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), "vault://")
}
