package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// EffectDeps holds optional ports used by the controlled effects dispatcher.
type EffectDeps struct {
	Hosts  HostPort
	Subs   SubscriptionPort
	Probes ProbePort
	Vault  VaultPort
	Emit   EventEmitter
}

// ParseStepOutputEnvelope parses $RH_OUTPUT_FILE JSON into StepOutputEnvelope,
// gracefully falling back to the last non-empty stdout line if a script didn't emit JSON.
func ParseStepOutputEnvelope(raw []byte, fallbackStdout string) StepOutputEnvelope {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 {
		var env StepOutputEnvelope
		if err := json.Unmarshal(trimmed, &env); err == nil {
			if env.Summary == "" {
				env.Summary = summarizeLastStdoutLine(fallbackStdout)
			}
			return env
		}
	}
	return StepOutputEnvelope{
		Summary: summarizeLastStdoutLine(fallbackStdout),
	}
}

func summarizeLastStdoutLine(stdout string) string {
	lines := strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l != "" {
			if len(l) > 240 {
				return l[:240] + "…"
			}
			return l
		}
	}
	return ""
}

// DispatchEffects executes ONLY allowlisted declarative effects emitted by a step.
// Unknown effect types are explicitly rejected without failing host safety boundaries.
func DispatchEffects(
	ctx context.Context,
	deps EffectDeps,
	runID string,
	slug string,
	stepID string,
	host HostInfo,
	stepStartedAt time.Time,
	stepParams map[string]any,
	plainSecrets []string,
	effects []StepEffect,
) ([]EffectExecutionResult, []map[string]any) {
	if len(effects) == 0 {
		return nil, nil
	}
	results := make([]EffectExecutionResult, 0, len(effects))
	var artifacts []map[string]any

	for _, eff := range effects {
		effType := strings.TrimSpace(eff.Type)
		payload, _ := ScrubAnyValue(eff.Payload, plainSecrets, deps.Vault).(map[string]any)
		if payload == nil {
			payload = map[string]any{}
		}

		switch effType {
		case EffectHostUpdateFacts:
			if deps.Hosts == nil || host.ID == "" {
				results = append(results, EffectExecutionResult{Type: effType, Status: "degraded", Message: "host port unavailable"})
				continue
			}
			if err := deps.Hosts.UpdateHostFacts(ctx, host.ID, payload); err != nil {
				results = append(results, EffectExecutionResult{Type: effType, Status: "error", Message: ScrubPlainValues(err.Error(), plainSecrets, deps.Vault)})
				continue
			}
			results = append(results, EffectExecutionResult{Type: effType, Status: "ok", Message: "host facts updated"})

		case EffectHostUpdateIPQuality:
			if deps.Hosts == nil || host.ID == "" {
				results = append(results, EffectExecutionResult{Type: effType, Status: "degraded", Message: "host port unavailable"})
				continue
			}
			if err := deps.Hosts.UpdateHostIPQuality(ctx, host.ID, payload); err != nil {
				results = append(results, EffectExecutionResult{Type: effType, Status: "error", Message: ScrubPlainValues(err.Error(), plainSecrets, deps.Vault)})
				continue
			}
			results = append(results, EffectExecutionResult{Type: effType, Status: "ok", Message: "host IP quality updated"})

		case EffectHostSetTags:
			if deps.Hosts == nil || host.ID == "" {
				results = append(results, EffectExecutionResult{Type: effType, Status: "degraded", Message: "host port unavailable"})
				continue
			}
			dimTags := make(map[string]string, len(payload))
			for k, v := range payload {
				ck := strings.TrimSpace(k)
				cv := strings.TrimSpace(toStringValue(v))
				if ck != "" && cv != "" {
					dimTags[ck] = cv
				}
			}
			if len(dimTags) == 0 {
				results = append(results, EffectExecutionResult{Type: effType, Status: "ok", Message: "no tags to update"})
				continue
			}
			// Strictly uses UpsertHostAutoTags — NEVER overwrites user's manual tags_json!
			if err := deps.Hosts.UpsertHostAutoTags(ctx, host.ID, dimTags); err != nil {
				results = append(results, EffectExecutionResult{Type: effType, Status: "error", Message: ScrubPlainValues(err.Error(), plainSecrets, deps.Vault)})
				continue
			}
			results = append(results, EffectExecutionResult{Type: effType, Status: "ok", Message: "auto-tags merged"})

		case EffectNodeUpsert:
			if deps.Subs == nil || host.ID == "" {
				results = append(results, EffectExecutionResult{Type: effType, Status: "degraded", Message: "subscription port unavailable"})
				continue
			}
			out, err := deps.Subs.UpsertFlowNode(ctx, host.ID, payload)
			if err != nil {
				results = append(results, EffectExecutionResult{Type: effType, Status: "error", Message: ScrubPlainValues(err.Error(), plainSecrets, deps.Vault)})
				continue
			}
			results = append(results, EffectExecutionResult{Type: effType, Status: "ok", Message: "node registered", Data: out})

		case EffectProbeVerifyHB:
			if deps.Probes == nil {
				results = append(results, EffectExecutionResult{Type: effType, Status: "degraded", Message: "probe verifier port unavailable"})
				continue
			}
			panelURL := strings.TrimSpace(toStringValue(payload["panelUrl"]))
			if panelURL == "" {
				panelURL = strings.TrimSpace(toStringValue(stepParams["cfsm_panel_url"]))
			}
			secretRef := strings.TrimSpace(toStringValue(payload["apiSecretRef"]))
			if secretRef == "" {
				secretRef = strings.TrimSpace(toStringValue(stepParams["cfsm_api_secret"]))
			}
			hostName := strings.TrimSpace(toStringValue(payload["hostName"]))
			if hostName == "" {
				hostName = host.Name
			}
			verifyHostID := strings.TrimSpace(toStringValue(payload["hostId"]))
			if verifyHostID == "" {
				verifyHostID = host.ID
			}
			verifyReq := CFSMVerifyRequest{
				PanelURL:     panelURL,
				APISecretRef: secretRef,
				HostID:       verifyHostID,
				HostName:     hostName,
				PublicIP:     host.Host,
				StartedAt:    stepStartedAt,
				TimeoutSec:   30,
				PollInterval: 3,
			}
			res, err := deps.Probes.VerifyCFSMMonitorHeartbeat(ctx, verifyReq)
			if err != nil {
				if deps.Hosts != nil && host.ID != "" {
					_ = deps.Hosts.UpsertHostAutoTags(ctx, host.ID, map[string]string{"probe": "探针待上报"})
				}
				results = append(results, EffectExecutionResult{
					Type:    effType,
					Status:  "degraded",
					Message: ScrubPlainValues(err.Error(), plainSecrets, deps.Vault),
					Data:    map[string]any{"online": false, "probeTag": "探针待上报"},
				})
				continue
			}
			probeTag := "探针待上报"
			status := "degraded"
			msg := "探针已安装，暂未在面板检测到新心跳（已标记 探针待上报）"
			if res.Online {
				probeTag = "探针在线"
				status = "ok"
				msg = fmt.Sprintf("CF-Server-Monitor 实时心跳已核验在线 (CPU=%.1f%%, Mem=%.1f%%)", res.CPU, res.Mem)
			}
			if deps.Hosts != nil && host.ID != "" {
				_ = deps.Hosts.UpsertHostAutoTags(ctx, host.ID, map[string]string{"probe": probeTag})
			}
			results = append(results, EffectExecutionResult{
				Type:    effType,
				Status:  status,
				Message: msg,
				Data: map[string]any{
					"online":            res.Online,
					"matchedBy":         res.MatchedBy,
					"hostName":          res.HostName,
					"latencyMs":         res.LatencyMs,
					"cpu":               res.CPU,
					"mem":               res.Mem,
					"reportedAt":        res.ReportedAt,
					"sourceEndpoint":    res.SourceEndpoint,
					"probeTag":          probeTag,
					"troubleshootHints": res.TroubleshootHints,
				},
			})

		case EffectArtifactEmit:
			art := map[string]any{
				"runId":   runID,
				"slug":    slug,
				"stepId":  stepID,
				"hostId":  host.ID,
				"payload": payload,
			}
			artifacts = append(artifacts, art)
			if deps.Emit != nil {
				deps.Emit("flow:artifact", art)
			}
			results = append(results, EffectExecutionResult{Type: effType, Status: "ok", Message: "artifact emitted", Data: payload})

		default:
			results = append(results, EffectExecutionResult{
				Type:    effType,
				Status:  "rejected",
				Message: fmt.Sprintf("unsupported effect type %q rejected by allowlist", effType),
			})
		}
	}
	return results, artifacts
}
