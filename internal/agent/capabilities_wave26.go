package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"routehelm/internal/store"
)

func parseManualTagsJSON(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

// buildAgentAutoTagsView formats hosts.auto_tags_json into a compact, redacted
// structure for vps_facts_read, vps_update_host, and @host context hydration.
// Keeps the canonical active / activeLabels / dims keys while dropping UI-only
// styling metadata (tone, source, updatedAt) and duplicate object payloads.
func buildAgentAutoTagsView(rawAutoTagsJSON string) (map[string]any, []string) {
	parsed := store.ParseHostAutoTags(rawAutoTagsJSON)
	muted := append([]string(nil), parsed.Muted...)
	if muted == nil {
		muted = []string{}
	}
	mutedSet := make(map[string]bool, len(muted))
	for _, m := range muted {
		mutedSet[m] = true
	}

	activeList := make([]map[string]any, 0, len(parsed.Dims))
	activeLabels := make([]string, 0, len(parsed.Dims))
	dimsView := make(map[string]any, len(parsed.Dims))
	for _, dim := range store.CanonicalAutoTagDims {
		entry, ok := parsed.Dims[dim]
		if !ok {
			continue
		}
		isMuted := mutedSet[dim]
		dimItem := map[string]any{
			"value":   entry.Value,
			"labelZh": entry.LabelZh,
			"labelEn": entry.LabelEn,
		}
		if isMuted {
			dimItem["muted"] = true
		}
		dimsView[dim] = dimItem
		if !isMuted {
			activeList = append(activeList, map[string]any{
				"dim":   dim,
				"value": entry.Value,
				"label": entry.LabelZh,
			})
			activeLabels = append(activeLabels, entry.LabelZh)
		}
	}

	return map[string]any{
		"active":       activeList,
		"activeLabels": activeLabels,
		"dims":         dimsView,
	}, muted
}

// validateMutedAutoTagDims validates the optional mutedAutoTags array passed to
// vps_update_host. An explicit empty array [] is valid and restores all 6 dims.
func validateMutedAutoTagDims(raw any) ([]string, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	var items []string
	switch x := raw.(type) {
	case []string:
		items = x
	case []any:
		items = make([]string, 0, len(x))
		for i, v := range x {
			s, ok := v.(string)
			if !ok {
				return nil, true, fmt.Errorf("INVALID_ARGS: mutedAutoTags[%d] must be a string dimension key", i)
			}
			items = append(items, s)
		}
	default:
		return nil, true, errors.New("INVALID_ARGS: mutedAutoTags must be an array of dimension keys")
	}

	seen := make(map[string]bool, len(items))
	for i, rawDim := range items {
		d := strings.ToLower(strings.TrimSpace(rawDim))
		if d == "" || !store.IsValidAutoTagDim(d) {
			return nil, true, fmt.Errorf("INVALID_ARGS: unsupported auto-tag dimension mutedAutoTags[%d]=%q (must be net_env|ip_type|ip_risk|unlock|speed|probe)", i, rawDim)
		}
		seen[d] = true
	}
	out := make([]string, 0, len(seen))
	for _, dim := range store.CanonicalAutoTagDims {
		if seen[dim] {
			out = append(out, dim)
		}
	}
	return out, true, nil
}

func hasOtherHostUpdateFields(args map[string]any) bool {
	for _, k := range []string{
		"name", "host", "port", "username", "role", "tags", "provider", "region",
		"expireDate", "monthlyBwGb", "networkMode", "portRange", "internalIp",
		"sshRouteMode", "sshProxyUrl", "sshJumpHostId", "sshBindNic", "sshRouteConfig",
		"consoleUrl", "consoleNote", "notes",
	} {
		if v, exists := args[k]; exists && v != nil {
			return true
		}
	}
	return false
}

// copyPreFlightFields propagates Step 5 pre-flight readiness & fallback hub
// diagnostics from TrustOverview / RunDetail / StepExecutionPlan to top-level tool outputs.
func copyPreFlightFields(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	if checks, ok := src["preFlightChecks"]; ok && checks != nil {
		if arr, ok := checks.([]any); !ok || len(arr) > 0 {
			dst["preFlightChecks"] = checks
		}
	}
	if boolArg(src, "probeHubUnready") {
		dst["probeHubUnready"] = true
	}
	if boolArg(src, "probeFallbackEligible") {
		dst["probeFallbackEligible"] = true
	}
	if fh := strings.TrimSpace(stringArg(src, "probeFallbackHostId")); fh != "" {
		dst["probeFallbackHostId"] = fh
	}
}

func planHasBlockedServerCheck(plan map[string]any) bool {
	if boolArg(plan, "probeHubUnready") {
		return true
	}
	checks, ok := plan["preFlightChecks"].([]any)
	if !ok {
		return false
	}
	for _, raw := range checks {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(stringArg(cm, "scope"), "server") && strings.EqualFold(stringArg(cm, "status"), "blocked") {
			return true
		}
	}
	return false
}

func attachStepPlanPreFlight(out, plan map[string]any) {
	if out == nil || plan == nil {
		return
	}
	copyPreFlightFields(out, plan)
	if planHasBlockedServerCheck(plan) {
		out["probeHubUnready"] = true
	}
}

func attachWorkflowPlansPreFlight(out, plans map[string]any) {
	if out == nil || len(plans) == 0 {
		return
	}
	byNode := map[string]any{}
	var flat []map[string]any
	probeHubUnready := false
	fallbackEligible := false
	fallbackHostID := ""

	for nid, rawPlan := range plans {
		pm, ok := rawPlan.(map[string]any)
		if !ok || pm == nil {
			continue
		}
		if planHasBlockedServerCheck(pm) {
			probeHubUnready = true
		}
		if boolArg(pm, "probeFallbackEligible") {
			fallbackEligible = true
		}
		if fh := strings.TrimSpace(stringArg(pm, "probeFallbackHostId")); fh != "" && fallbackHostID == "" {
			fallbackHostID = fh
		}
		if checks, ok := pm["preFlightChecks"].([]any); ok && len(checks) > 0 {
			byNode[nid] = checks
			for _, rawCheck := range checks {
				if cm, ok := rawCheck.(map[string]any); ok {
					item := cloneAgentJSONMap(cm)
					item["nodeId"] = nid
					flat = append(flat, item)
				}
			}
		}
	}
	if len(flat) > 0 {
		out["preFlightChecks"] = flat
		out["preFlightChecksByNode"] = byNode
	}
	if probeHubUnready {
		out["probeHubUnready"] = true
	}
	if fallbackEligible {
		out["probeFallbackEligible"] = true
	}
	if fallbackHostID != "" {
		out["probeFallbackHostId"] = fallbackHostID
	}
}
