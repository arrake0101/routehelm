package blocks

import (
	"fmt"
	"sort"
	"strings"
)

type Registry struct {
	byType map[string]BlockExecutor
	order  []string
}

func NewRegistry() *Registry {
	r := &Registry{
		byType: make(map[string]BlockExecutor),
	}
	r.registerTriggerAndScope()
	r.registerInspect()
	r.registerGate()
	r.registerAction()
	r.registerAgent()
	return r
}

func (r *Registry) register(exec BlockExecutor) {
	m := exec.Meta()
	if _, dup := r.byType[m.Type]; dup {
		panic(fmt.Sprintf("duplicate block type %q", m.Type))
	}
	r.byType[m.Type] = exec
	r.order = append(r.order, m.Type)
}

func (r *Registry) Get(blockType string) (BlockExecutor, bool) {
	ex, ok := r.byType[strings.TrimSpace(blockType)]
	return ex, ok
}

func (r *Registry) ListMeta() []BlockMeta {
	out := make([]BlockMeta, 0, len(r.order))
	for _, tp := range r.order {
		out = append(out, r.byType[tp].Meta())
	}
	return out
}

func (r *Registry) CountSummary() map[string]int {
	counts := map[string]int{"total": len(r.order), "core": 0, "subVariants": 0}
	for _, tp := range r.order {
		m := r.byType[tp].Meta()
		if m.IsSubVariant {
			counts["subVariants"]++
		} else {
			counts["core"]++
		}
		counts["cat."+m.Category]++
	}
	return counts
}

func (r *Registry) AllTypes() []string {
	out := append([]string(nil), r.order...)
	sort.Strings(out)
	return out
}

func strParam(m map[string]any, key, def string) string {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	if s, ok := v.(string); ok {
		if strings.TrimSpace(s) == "" {
			return def
		}
		return s
	}
	return fmt.Sprintf("%v", v)
}

func intParam(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	default:
		return def
	}
}

func floatParam(m map[string]any, key string, def float64) float64 {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return def
	}
}

func boolParam(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

func strSliceParam(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	switch arr := v.(type) {
	case []string:
		return append([]string(nil), arr...)
	case []any:
		out := make([]string, 0, len(arr))
		for _, it := range arr {
			if s := strings.TrimSpace(fmt.Sprintf("%v", it)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		var out []string
		for _, part := range strings.Split(arr, ",") {
			if s := strings.TrimSpace(part); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func scrub(deps RuntimeDeps, s string) string {
	if deps != nil && deps.Vault() != nil {
		return deps.Vault().ScrubText(s)
	}
	return s
}

func scrubAny(deps RuntimeDeps, v any) any {
	if deps != nil && deps.Vault() != nil {
		return deps.Vault().ScrubAny(v)
	}
	return v
}
