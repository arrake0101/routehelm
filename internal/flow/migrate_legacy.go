package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MigrationReport summarizes one-time startup migration of legacy SQLite workflows into <DataDir>/flows/_migrated-*.
type MigrationReport struct {
	Migrated []string `json:"migrated"`
	Skipped  []string `json:"skipped"`
	Errors   []string `json:"errors,omitempty"`
}

// MigrateLegacyWorkflows exports any user-created legacy SQLite workflows into <DataDir>/flows/_migrated-<slug>/.
// Strictly idempotent (skips already migrated folders) and read-only on the legacy SQLite table.
func MigrateLegacyWorkflows(ctx context.Context, legacyStore LegacyWorkflowStorePort, repo *Repo) (MigrationReport, error) {
	var rep MigrationReport
	if legacyStore == nil || repo == nil {
		return rep, nil
	}
	records, err := legacyStore.ListLegacyWorkflows(ctx)
	if err != nil {
		return rep, err
	}

	for _, rec := range records {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		// Skip official templates — Flow v2 materializes real editable templates on demand.
		if rec.IsOfficial {
			rep.Skipped = append(rep.Skipped, rec.ID)
			continue
		}
		base := SanitizeSlug(rec.Name)
		if base == "" || base == "flow" {
			base = SanitizeSlug(rec.ID)
		}
		slug := "_migrated-" + base
		if len(slug) > 64 {
			slug = strings.TrimRight(slug[:64], "-_")
		}
		flowDir, derr := repo.FlowDir(slug)
		if derr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %v", rec.ID, derr))
			continue
		}
		// Idempotent: if already migrated, do not touch user edits.
		if _, serr := os.Stat(filepath.Join(flowDir, flowManifestFilename)); serr == nil {
			rep.Skipped = append(rep.Skipped, slug)
			continue
		}

		spec, files := convertLegacyWorkflowToV2(rec)
		rawYAML, merr := MarshalFlowYAML(spec)
		if merr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: marshal v2 yaml: %v", rec.ID, merr))
			continue
		}
		header := fmt.Sprintf("# Migrated from legacy workflow %q (id=%s)\n", rec.Name, rec.ID)
		if _, cerr := repo.CreateFlow(slug, append([]byte(header), rawYAML...), files, false); cerr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: create flow %s: %v", rec.ID, slug, cerr))
			continue
		}
		rep.Migrated = append(rep.Migrated, slug)
	}
	return rep, nil
}

type legacyWorkflowDef struct {
	Nodes []struct {
		ID        string         `json:"id"`
		Title     string         `json:"title"`
		BlockType string         `json:"blockType"`
		Params    map[string]any `json:"params"`
	} `json:"nodes"`
}

func convertLegacyWorkflowToV2(rec LegacyWorkflowRecord) (FlowSpec, map[string][]byte) {
	name := strings.TrimSpace(rec.Name)
	if name == "" {
		name = "Migrated Flow " + rec.ID
	}
	desc := strings.TrimSpace(rec.Description)
	if desc == "" {
		desc = "从旧版工作流自动迁移（未自动信任，首次运行前请审阅脚本）"
	}

	files := make(map[string][]byte)
	var steps []FlowStep

	var def legacyWorkflowDef
	_ = json.Unmarshal([]byte(rec.DefinitionJSON), &def)

	stepIdx := 0
	for _, n := range def.Nodes {
		bt := strings.ToLower(strings.TrimSpace(n.BlockType))
		// Skip legacy trigger/scope/control pseudo-nodes that Flow v2 replaces with top-bar bindings & `when`.
		if strings.HasPrefix(bt, "trigger.") || strings.HasPrefix(bt, "scope.") || bt == "" {
			continue
		}
		stepIdx++
		stepID := fmt.Sprintf("%02d-%s", stepIdx, SanitizeSlug(n.ID))
		if len(stepID) > 48 {
			stepID = strings.TrimRight(stepID[:48], "-_")
		}
		title := strings.TrimSpace(n.Title)
		if title == "" {
			title = stepID
		}

		// Map known legacy block types cleanly to Flow v2 steps.
		switch {
		case strings.Contains(bt, "speedtest"):
			steps = append(steps, FlowStep{
				ID:      stepID,
				Title:   title,
				Kind:    KindApp,
				Uses:    AppSpeedtestAndRegister,
				OnError: OnErrorStop,
				Params:  n.Params,
			})
		case strings.Contains(bt, "sub.sync") || strings.Contains(bt, "sub_publish"):
			steps = append(steps, FlowStep{
				ID:      stepID,
				Title:   title,
				Kind:    KindApp,
				Uses:    AppSubPublish,
				OnError: OnErrorStop,
				Params:  n.Params,
			})
		case strings.Contains(bt, "ai.step") || strings.Contains(bt, "agent"):
			rule := toStringValue(n.Params["prompt"])
			if strings.TrimSpace(rule) == "" {
				rule = "Review prior step outputs and decide whether to continue."
			}
			steps = append(steps, FlowStep{
				ID:         stepID,
				Title:      title,
				Kind:       KindAgent,
				AgentScope: AgentScopePerHost,
				AgentRule:  rule,
				OnError:    OnErrorStop,
			})
		default:
			scriptBody := extractLegacyScript(n.BlockType, n.Params)
			relScript := fmt.Sprintf("scripts/%s/run.sh", stepID)
			files[relScript] = []byte(scriptBody)
			steps = append(steps, FlowStep{
				ID:      stepID,
				Title:   title,
				Kind:    KindScript,
				Entry:   relScript,
				OnError: OnErrorStop,
			})
		}
	}

	if len(steps) == 0 {
		relScript := "scripts/01-migrated/run.sh"
		files[relScript] = []byte("#!/usr/bin/env sh\nset -eu\necho 'Migrated legacy workflow placeholder — inspect and customize as needed'\n")
		steps = []FlowStep{{
			ID:      "01-migrated",
			Title:   "迁移步骤（请审阅）",
			Kind:    KindScript,
			Entry:   relScript,
			OnError: OnErrorStop,
		}}
	}

	return FlowSpec{
		Version:     SchemaVersionV2,
		Name:        name,
		Description: desc,
		Origin:      OriginImported,
		Steps:       steps,
	}, files
}

func extractLegacyScript(blockType string, params map[string]any) string {
	for _, key := range []string{"command", "script", "inlineScript", "cmd"} {
		if v, ok := params[key]; ok {
			if s := strings.TrimSpace(toStringValue(v)); s != "" {
				if strings.HasPrefix(s, "#!") {
					return s + "\n"
				}
				return "#!/usr/bin/env sh\nset -eu\n" + s + "\n"
			}
		}
	}
	return fmt.Sprintf("#!/usr/bin/env sh\n# Migrated from legacy block %q\nset -eu\necho 'Legacy block %s migrated'\n", blockType, blockType)
}
