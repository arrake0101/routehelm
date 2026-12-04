package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/flow"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/vault"
)

// ============================================================
// Wave 29 Flow v2 Domain Adapters (Zero Circular Dependencies)
// ============================================================

// flowEventBridge normalizes internal/flow Runner events onto the 5 canonical
// Flow v2 Wails/SSE event channels (flow:updated, flow:run, flow:step, flow:step_log, flow:artifact).
func makeFlowEventEmitter(d *Deps) flow.EventEmitter {
	return func(rawEvent string, data any) {
		if d == nil {
			return
		}
		switch rawEvent {
		case "flow:run_started", "flow:canary_paused", "flow:run_finished", "flow:rescue_required":
			payload := map[string]any{"event": rawEvent}
			if m, err := toJSONMap(data); err == nil {
				for k, v := range m {
					payload[k] = v
				}
			} else {
				payload["data"] = data
			}
			d.Emit("flow:run", payload)
		case "flow:step_update":
			d.Emit("flow:step", data)
		case "flow:step_log", "flow:artifact", "flow:updated", "flow:run", "flow:step":
			d.Emit(rawEvent, data)
		default:
			d.Emit(rawEvent, data)
		}
	}
}

// --- 1. flow.FlowStorePort adapter -> SQLite v15 internal/store ---

type flowStoreAdapter struct {
	store *store.Store
	vault *vault.Vault
}

func (a flowStoreAdapter) GetTrust(ctx context.Context, slug string) (flow.FlowTrust, bool, error) {
	if a.store == nil {
		return flow.FlowTrust{}, false, nil
	}
	rec, err := a.store.GetFlowTrust(ctx, slug)
	if errors.Is(err, store.ErrFlowTrustNotFound) {
		return flow.FlowTrust{}, false, nil
	}
	if err != nil {
		return flow.FlowTrust{}, false, err
	}
	return flow.FlowTrust{
		Slug:                rec.Slug,
		CodeDigest:          rec.CodeDigest,
		TrustedAt:           rec.TrustedAt,
		TrustedSnapshotJSON: rec.TrustedSnapshotJSON,
	}, true, nil
}

func (a flowStoreAdapter) SaveTrust(ctx context.Context, trust flow.FlowTrust) error {
	if a.store == nil {
		return nil
	}
	_, err := a.store.UpsertFlowTrust(ctx, store.FlowTrustRecord{
		Slug:                trust.Slug,
		CodeDigest:          trust.CodeDigest,
		TrustedAt:           trust.TrustedAt,
		TrustedSnapshotJSON: trust.TrustedSnapshotJSON,
	})
	return err
}

func (a flowStoreAdapter) DeleteTrust(ctx context.Context, slug string) error {
	if a.store == nil {
		return nil
	}
	return a.store.DeleteFlowTrust(ctx, slug)
}

func (a flowStoreAdapter) GetBinding(ctx context.Context, slug string) (flow.FlowBinding, bool, error) {
	if a.store == nil {
		return flow.FlowBinding{}, false, nil
	}
	rec, err := a.store.GetFlowBinding(ctx, slug)
	if errors.Is(err, store.ErrFlowBindingNotFound) {
		return flow.FlowBinding{}, false, nil
	}
	if err != nil {
		return flow.FlowBinding{}, false, err
	}
	return storeFlowBindingToDTO(rec), true, nil
}

func (a flowStoreAdapter) SaveBinding(ctx context.Context, binding flow.FlowBinding) error {
	if a.store == nil {
		return nil
	}
	hostIDsBytes, _ := json.Marshal(nonNilStrings(binding.HostIDs))
	selBytes, _ := json.Marshal(nonNilMap(binding.Selector))
	paramsBytes, _ := json.Marshal(nonNilMap(binding.Params))
	_, err := a.store.UpsertFlowBinding(ctx, a.vault, store.FlowBindingRecord{
		Slug:         binding.Slug,
		Mode:         binding.Mode,
		HostIDsJSON:  string(hostIDsBytes),
		SelectorJSON: string(selBytes),
		ParamsJSON:   string(paramsBytes),
		CanaryFirst:  binding.CanaryFirst,
	})
	return err
}

func (a flowStoreAdapter) ListSchedules(ctx context.Context, slug string) ([]flow.FlowSchedule, error) {
	if a.store == nil {
		return nil, nil
	}
	recs, err := a.store.ListFlowSchedules(ctx, slug)
	if err != nil {
		return nil, err
	}
	out := make([]flow.FlowSchedule, 0, len(recs))
	for _, rec := range recs {
		out = append(out, storeFlowScheduleToDTO(rec))
	}
	return out, nil
}

func (a flowStoreAdapter) SaveSchedule(ctx context.Context, sched flow.FlowSchedule) error {
	if a.store == nil {
		return nil
	}
	bindingJSON := "{}"
	if sched.Binding != nil {
		if b, err := json.Marshal(sched.Binding); err == nil {
			bindingJSON = string(b)
		}
	}
	_, err := a.store.UpsertFlowSchedule(ctx, store.FlowScheduleRecord{
		ID:          sched.ID,
		Slug:        sched.Slug,
		Name:        sched.Name,
		CronExpr:    sched.CronExpr,
		Enabled:     sched.Enabled,
		BindingJSON: bindingJSON,
		LastRunAt:   sched.LastRunAt,
		NextRunAt:   sched.NextRunAt,
	})
	return err
}

func (a flowStoreAdapter) DeleteSchedule(ctx context.Context, id string) error {
	if a.store == nil {
		return nil
	}
	return a.store.DeleteFlowSchedule(ctx, id)
}

func (a flowStoreAdapter) CreateRun(ctx context.Context, run flow.FlowRunRecord) error {
	return a.UpdateRun(ctx, run)
}

func (a flowStoreAdapter) UpdateRun(ctx context.Context, run flow.FlowRunRecord) error {
	if a.store == nil {
		return nil
	}
	hostIDsBytes, _ := json.Marshal(nonNilStrings(run.HostIDs))
	_, err := a.store.UpsertFlowRun(ctx, a.vault, store.FlowRunRecord{
		ID:            run.ID,
		Slug:          run.Slug,
		FlowName:      run.FlowName,
		TriggerSource: run.TriggerSource,
		Status:        run.Status,
		CodeDigest:    run.CodeDigest,
		HostIDsJSON:   string(hostIDsBytes),
		Summary:       run.Summary,
		ErrorMessage:  run.ErrorMessage,
		StartedAt:     run.StartedAt,
		FinishedAt:    run.FinishedAt,
		CreatedAt:     run.CreatedAt,
	})
	return err
}

func (a flowStoreAdapter) GetRun(ctx context.Context, runID string) (flow.FlowRunRecord, error) {
	if a.store == nil {
		return flow.FlowRunRecord{}, flow.ErrRunNotFound
	}
	rec, err := a.store.GetFlowRun(ctx, runID)
	if errors.Is(err, store.ErrFlowRunNotFound) {
		return flow.FlowRunRecord{}, fmt.Errorf("%w: %s", flow.ErrRunNotFound, runID)
	}
	if err != nil {
		return flow.FlowRunRecord{}, err
	}
	return storeFlowRunToDTO(rec), nil
}

func (a flowStoreAdapter) ListRuns(ctx context.Context, slug string, limit int) ([]flow.FlowRunRecord, error) {
	if a.store == nil {
		return nil, nil
	}
	recs, err := a.store.ListFlowRuns(ctx, slug, limit)
	if err != nil {
		return nil, err
	}
	out := make([]flow.FlowRunRecord, 0, len(recs))
	for _, rec := range recs {
		out = append(out, storeFlowRunToDTO(rec))
	}
	return out, nil
}

func (a flowStoreAdapter) RecordRunStep(ctx context.Context, step flow.FlowRunStepRecord) error {
	if a.store == nil {
		return nil
	}
	outBytes, _ := json.Marshal(nonNilMap(step.Output))
	secBytes, _ := json.Marshal(nonNilStringMap(step.SecretsRefs))
	effBytes, _ := json.Marshal(step.Effects)
	if len(step.Effects) == 0 {
		effBytes = []byte("[]")
	}
	_, err := a.store.InsertFlowRunStep(ctx, a.vault, store.FlowRunStepRecord{
		RunID:           step.RunID,
		Slug:            step.Slug,
		HostID:          step.HostID,
		StepID:          step.StepID,
		StepIndex:       step.StepIndex,
		Kind:            step.Kind,
		Status:          step.Status,
		Summary:         step.Summary,
		OutputJSON:      string(outBytes),
		SecretsRefsJSON: string(secBytes),
		EffectsJSON:     string(effBytes),
		LogText:         step.LogText,
		DurationMs:      step.DurationMs,
		StartedAt:       step.StartedAt,
		FinishedAt:      step.FinishedAt,
	})
	return err
}

func (a flowStoreAdapter) ListRunSteps(ctx context.Context, runID, hostID string) ([]flow.FlowRunStepRecord, error) {
	if a.store == nil {
		return nil, nil
	}
	recs, err := a.store.ListFlowRunSteps(ctx, runID, hostID)
	if err != nil {
		return nil, err
	}
	out := make([]flow.FlowRunStepRecord, 0, len(recs))
	for _, rec := range recs {
		out = append(out, storeFlowRunStepToDTO(rec))
	}
	return out, nil
}

func (a flowStoreAdapter) ListLatestSuccessfulSteps(ctx context.Context, slug, hostID string) ([]flow.FlowRunStepRecord, error) {
	if a.store == nil {
		return nil, nil
	}
	byStep, err := a.store.GetLatestSucceededFlowStepsForHost(ctx, slug, hostID)
	if err != nil {
		return nil, err
	}
	out := make([]flow.FlowRunStepRecord, 0, len(byStep))
	for _, rec := range byStep {
		out = append(out, storeFlowRunStepToDTO(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StepIndex != out[j].StepIndex {
			return out[i].StepIndex < out[j].StepIndex
		}
		return out[i].StepID < out[j].StepID
	})
	return out, nil
}

func storeFlowBindingToDTO(rec store.FlowBindingRecord) flow.FlowBinding {
	var hostIDs []string
	_ = json.Unmarshal([]byte(rec.HostIDsJSON), &hostIDs)
	var sel map[string]any
	_ = json.Unmarshal([]byte(rec.SelectorJSON), &sel)
	var params map[string]any
	_ = json.Unmarshal([]byte(rec.ParamsJSON), &params)
	return flow.FlowBinding{
		Slug:        rec.Slug,
		Mode:        rec.Mode,
		HostIDs:     nonNilStrings(hostIDs),
		Selector:    sel,
		Params:      params,
		CanaryFirst: rec.CanaryFirst,
		UpdatedAt:   rec.UpdatedAt,
	}
}

func storeFlowScheduleToDTO(rec store.FlowScheduleRecord) flow.FlowSchedule {
	var b *flow.FlowBinding
	if trimmed := strings.TrimSpace(rec.BindingJSON); trimmed != "" && trimmed != "{}" {
		var tmp flow.FlowBinding
		if err := json.Unmarshal([]byte(trimmed), &tmp); err == nil {
			b = &tmp
		}
	}
	return flow.FlowSchedule{
		ID:        rec.ID,
		Slug:      rec.Slug,
		Name:      rec.Name,
		CronExpr:  rec.CronExpr,
		Enabled:   rec.Enabled,
		Binding:   b,
		LastRunAt: rec.LastRunAt,
		NextRunAt: rec.NextRunAt,
		UpdatedAt: rec.UpdatedAt,
	}
}

func storeFlowRunToDTO(rec store.FlowRunRecord) flow.FlowRunRecord {
	var hostIDs []string
	_ = json.Unmarshal([]byte(rec.HostIDsJSON), &hostIDs)
	return flow.FlowRunRecord{
		ID:            rec.ID,
		Slug:          rec.Slug,
		FlowName:      rec.FlowName,
		TriggerSource: rec.TriggerSource,
		Status:        rec.Status,
		CodeDigest:    rec.CodeDigest,
		HostIDs:       nonNilStrings(hostIDs),
		Summary:       rec.Summary,
		ErrorMessage:  rec.ErrorMessage,
		StartedAt:     rec.StartedAt,
		FinishedAt:    rec.FinishedAt,
		CreatedAt:     rec.CreatedAt,
	}
}

func storeFlowRunStepToDTO(rec store.FlowRunStepRecord) flow.FlowRunStepRecord {
	var output map[string]any
	_ = json.Unmarshal([]byte(rec.OutputJSON), &output)
	var secretRefs map[string]string
	_ = json.Unmarshal([]byte(rec.SecretsRefsJSON), &secretRefs)
	var effects []flow.EffectExecutionResult
	_ = json.Unmarshal([]byte(rec.EffectsJSON), &effects)
	return flow.FlowRunStepRecord{
		ID:          rec.ID,
		RunID:       rec.RunID,
		Slug:        rec.Slug,
		HostID:      rec.HostID,
		StepID:      rec.StepID,
		StepIndex:   rec.StepIndex,
		Kind:        rec.Kind,
		Status:      rec.Status,
		Summary:     rec.Summary,
		Output:      output,
		SecretsRefs: secretRefs,
		Effects:     effects,
		LogText:     rec.LogText,
		DurationMs:  rec.DurationMs,
		StartedAt:   rec.StartedAt,
		FinishedAt:  rec.FinishedAt,
	}
}

// --- 2. flow.SSHPort adapter -> internal/ssh ---

type flowSSHAdapter struct {
	ssh *ssh.Manager
}

func (a flowSSHAdapter) ExecStream(ctx context.Context, hostID, command string, timeout time.Duration, mutating bool, onChunk func(stream, chunk string)) (flow.SSHExecResult, error) {
	if a.ssh == nil {
		return flow.SSHExecResult{}, errors.New("ssh manager unavailable")
	}
	res, err := a.ssh.ExecStream(ctx, hostID, command, ssh.ExecOptions{
		Timeout:        timeout,
		MaxOutputBytes: 2 << 20,
		Mutating:       mutating,
	}, onChunk)
	return flow.SSHExecResult{
		Stdout:   res.Stdout,
		Stderr:   res.Stderr,
		ExitCode: res.ExitCode,
	}, err
}

func (a flowSSHAdapter) ExecStreamFast(ctx context.Context, hostID, command string, stdin io.Reader, suppressMarker string, timeout time.Duration, mutating bool, onChunk func(stream, chunk string)) (flow.SSHExecResult, error) {
	if a.ssh == nil {
		return flow.SSHExecResult{}, errors.New("ssh manager unavailable")
	}
	res, err := a.ssh.ExecStream(ctx, hostID, command, ssh.ExecOptions{
		Timeout:            timeout,
		MaxOutputBytes:     2 << 20,
		Mutating:           mutating,
		Stdin:              stdin,
		SuppressFromMarker: suppressMarker,
	}, onChunk)
	return flow.SSHExecResult{
		Stdout:     res.Stdout,
		Stderr:     res.Stderr,
		MetaOutput: res.MetaOutput,
		ExitCode:   res.ExitCode,
	}, err
}

func (a flowSSHAdapter) UploadBytes(ctx context.Context, hostID, remotePath string, data []byte, mode uint32) error {
	if a.ssh == nil {
		return errors.New("ssh manager unavailable")
	}
	if mode != 0 && (mode&0o077) == 0 {
		return a.ssh.UploadSecretBytesMode(ctx, hostID, remotePath, data, os.FileMode(mode&0o700))
	}
	if err := a.ssh.UploadBytes(ctx, hostID, remotePath, data); err != nil {
		return err
	}
	if mode != 0 && (mode&0o111) != 0 {
		_, _ = a.ssh.Chmod(ctx, hostID, remotePath, fmt.Sprintf("%04o", mode&0o777))
	}
	return nil
}

func (a flowSSHAdapter) ReadFile(ctx context.Context, hostID, remotePath string, maxBytes int64) ([]byte, error) {
	if a.ssh == nil {
		return nil, errors.New("ssh manager unavailable")
	}
	return a.ssh.ReadBytes(ctx, hostID, remotePath, maxBytes)
}

func (a flowSSHAdapter) RemovePath(ctx context.Context, hostID, remotePath string) error {
	if a.ssh == nil {
		return errors.New("ssh manager unavailable")
	}
	if strings.HasPrefix(strings.TrimSpace(remotePath), "/tmp/rh-") {
		return a.ssh.RemoveTempPath(ctx, hostID, remotePath)
	}
	return a.ssh.Remove(ctx, hostID, remotePath)
}

// --- 3. flow.VaultPort adapter -> internal/vault ---

type flowVaultAdapter struct {
	vault *vault.Vault
}

func (a flowVaultAdapter) StoreFlowSecret(ctx context.Context, scope, label, secret string) (string, error) {
	if a.vault == nil {
		return "", errors.New("vault unavailable")
	}
	sc := strings.TrimSpace(scope)
	if sc == "" {
		sc = vault.ScopeFlow
	}
	meta, err := a.vault.Store(ctx, sc, strings.TrimSpace(label), vault.KindFlowSecret, vault.SecretPayload{
		Secret: secret,
	})
	if err != nil {
		return "", err
	}
	return meta.Ref, nil
}

func (a flowVaultAdapter) ResolveSecret(ctx context.Context, vaultRef string) (string, error) {
	if a.vault == nil {
		return "", errors.New("vault unavailable")
	}
	payload, _, err := a.vault.Resolve(ctx, strings.TrimSpace(vaultRef))
	if err != nil {
		return "", err
	}
	return payload.Secret, nil
}

func (a flowVaultAdapter) ScrubText(s string) string {
	if a.vault == nil {
		return s
	}
	return a.vault.ScrubText(s)
}

func (a flowVaultAdapter) ScrubAny(v any) any {
	if a.vault == nil {
		return v
	}
	return a.vault.ScrubAny(v)
}

// --- 4. flow.HostPort adapter -> internal/store + vps:updated ---

type flowHostAdapter struct {
	deps *Deps
}

func (a flowHostAdapter) GetHost(ctx context.Context, hostID string) (flow.HostInfo, error) {
	if a.deps == nil || a.deps.Store == nil {
		return flow.HostInfo{}, errors.New("host store unavailable")
	}
	rec, err := a.deps.Store.GetHost(ctx, strings.TrimSpace(hostID))
	if err != nil {
		return flow.HostInfo{}, err
	}
	return hostRecordToFlowHostInfo(rec), nil
}

func (a flowHostAdapter) ListHosts(ctx context.Context) ([]flow.HostInfo, error) {
	if a.deps == nil || a.deps.Store == nil {
		return nil, nil
	}
	recs, err := a.deps.Store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]flow.HostInfo, 0, len(recs))
	for _, r := range recs {
		out = append(out, hostRecordToFlowHostInfo(r))
	}
	return out, nil
}

func (a flowHostAdapter) UpdateHostFacts(ctx context.Context, hostID string, facts map[string]any) error {
	if a.deps == nil || a.deps.Store == nil {
		return errors.New("host store unavailable")
	}
	cleanID := strings.TrimSpace(hostID)
	scrubbed := facts
	if a.deps.Vault != nil {
		if m, ok := a.deps.Vault.ScrubAny(facts).(map[string]any); ok {
			scrubbed = m
		}
	}
	factsBytes, _ := json.Marshal(scrubbed)
	if _, err := a.deps.Store.MergeHostProbeDimensions(
		ctx, a.deps.Vault, cleanID, "online", -1, string(factsBytes),
		map[string]any{"hostfacts": scrubbed}, -1,
	); err != nil {
		return err
	}
	if rec, gerr := a.deps.Store.GetHost(ctx, cleanID); gerr == nil {
		a.deps.Emit("vps:updated", rec)
	}
	return nil
}

func (a flowHostAdapter) UpdateHostIPQuality(ctx context.Context, hostID string, report map[string]any) error {
	if a.deps == nil || a.deps.Store == nil {
		return errors.New("host store unavailable")
	}
	cleanID := strings.TrimSpace(hostID)
	scrubbed := report
	if a.deps.Vault != nil {
		if m, ok := a.deps.Vault.ScrubAny(report).(map[string]any); ok {
			scrubbed = m
		}
	}
	if _, err := a.deps.Store.MergeHostProbeDimensions(
		ctx, a.deps.Vault, cleanID, "", -1, "",
		map[string]any{"ipQuality": scrubbed}, -1,
	); err != nil {
		return err
	}
	if rec, gerr := a.deps.Store.GetHost(ctx, cleanID); gerr == nil {
		a.deps.Emit("vps:updated", rec)
	}
	return nil
}

func (a flowHostAdapter) UpsertHostAutoTags(ctx context.Context, hostID string, dimTags map[string]string) error {
	if a.deps == nil || a.deps.Store == nil {
		return errors.New("host store unavailable")
	}
	cleanID := strings.TrimSpace(hostID)
	now := time.Now().UTC().Format(time.RFC3339)
	patch := make(map[string]store.AutoTagEntry, len(dimTags))
	for rawDim, rawVal := range dimTags {
		dim := strings.ToLower(strings.TrimSpace(rawDim))
		val := strings.TrimSpace(rawVal)
		if !store.IsValidAutoTagDim(dim) || val == "" {
			continue
		}
		patch[dim] = buildAutoTagEntry(dim, val, now)
	}
	if len(patch) == 0 {
		return nil
	}
	rec, err := a.deps.Store.UpsertHostAutoTags(ctx, cleanID, patch, nil)
	if err != nil {
		return err
	}
	a.deps.Emit("vps:updated", rec)
	return nil
}

func buildAutoTagEntry(dim, label, now string) store.AutoTagEntry {
	tone := "neutral"
	labelEn := label
	switch label {
	case "探针在线", "Probe Online":
		tone = "success"
		label = "探针在线"
		labelEn = "Probe Online"
	case "探针待上报", "Awaiting Heartbeat":
		tone = "warning"
		label = "探针待上报"
		labelEn = "Awaiting Heartbeat"
	case "待装探针", "Needs Probe":
		tone = "muted"
		label = "待装探针"
		labelEn = "Needs Probe"
	case "高速", "Fast":
		tone = "success"
		label = "高速"
		labelEn = "Fast"
	case "中速", "Medium", "可用", "Usable":
		tone = "primary"
		if label == "可用" || label == "Usable" {
			label = "可用"
			labelEn = "Usable"
		} else {
			label = "中速"
			labelEn = "Medium"
		}
	case "低速", "Slow", "偏慢":
		tone = "warning"
		if label == "偏慢" {
			labelEn = "Slow"
		} else {
			label = "低速"
			labelEn = "Slow"
		}
	case "原生IP", "Native IP":
		tone = "success"
		label = "原生IP"
		labelEn = "Native IP"
	case "广播IP", "Broadcast IP":
		tone = "warning"
		label = "广播IP"
		labelEn = "Broadcast IP"
	case "低风险", "Low Risk":
		tone = "success"
		label = "低风险"
		labelEn = "Low Risk"
	case "高风险", "High Risk":
		tone = "danger"
		label = "高风险"
		labelEn = "High Risk"
	case "公网双栈", "Dual-Stack":
		tone = "primary"
		label = "公网双栈"
		labelEn = "Dual-Stack"
	case "NAT共享", "NAT Shared":
		tone = "warning"
		label = "NAT共享"
		labelEn = "NAT Shared"
	default:
		if strings.Contains(label, "解锁") || strings.Contains(strings.ToLower(label), "unlock") {
			tone = "primary"
		}
	}
	return store.AutoTagEntry{
		Value:     label,
		LabelZh:   label,
		LabelEn:   labelEn,
		Tone:      tone,
		Source:    "flow_v2",
		UpdatedAt: now,
	}
}

func hostRecordToFlowHostInfo(rec store.HostRecord) flow.HostInfo {
	var tags []string
	_ = json.Unmarshal([]byte(rec.TagsJSON), &tags)
	activeAuto := store.ActiveAutoTags(rec.AutoTagsJSON)
	autoMap := make(map[string]string, len(activeAuto))
	for dim, entry := range activeAuto {
		if entry.LabelZh != "" {
			autoMap[dim] = entry.LabelZh
		} else {
			autoMap[dim] = entry.Value
		}
	}
	return flow.HostInfo{
		ID:          rec.ID,
		Name:        rec.Name,
		Host:        rec.Host,
		Port:        rec.Port,
		Username:    rec.Username,
		Role:        rec.Role,
		Region:      rec.Region,
		Provider:    rec.Provider,
		NetworkMode: rec.NetworkMode,
		PortRange:   rec.PortRange,
		InternalIP:  rec.InternalIP,
		Tags:        tags,
		AutoTags:    autoMap,
	}
}

// --- 5. flow.SubscriptionPort adapter -> internal/subscription ---

type flowSubscriptionAdapter struct {
	deps *Deps
}

func (a flowSubscriptionAdapter) UpsertFlowNode(ctx context.Context, hostID string, nodePayload map[string]any) (map[string]any, error) {
	if a.deps == nil || a.deps.Subscription == nil {
		return nil, errors.New("subscription manager unavailable")
	}
	cleanHostID := strings.TrimSpace(hostID)
	hostName := strings.TrimSpace(mapStr(nodePayload, "hostName"))
	publicHost := strings.TrimSpace(mapStr(nodePayload, "publicHost"))
	region := strings.TrimSpace(mapStr(nodePayload, "region"))
	if a.deps.Store != nil && cleanHostID != "" {
		if hr, err := a.deps.Store.GetHost(ctx, cleanHostID); err == nil {
			if hostName == "" {
				hostName = hr.Name
			}
			if publicHost == "" {
				publicHost = hr.Host
			}
			if region == "" {
				region = hr.Region
			}
		}
	}
	if hostName == "" {
		hostName = cleanHostID
	}

	resolveRef := func(ref string) (string, error) {
		trimmed := strings.TrimSpace(ref)
		if trimmed == "" {
			return "", nil
		}
		if vault.IsAnyVaultRef(trimmed) {
			if a.deps.Vault == nil {
				return "", errors.New("vault unavailable to resolve node secret ref")
			}
			p, _, err := a.deps.Vault.Resolve(ctx, trimmed)
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(p.Secret), nil
		}
		return trimmed, nil
	}

	recPrimary := strings.ToLower(strings.TrimSpace(mapStr(nodePayload, "recommendedPrimary")))
	vlessPort := mapInt(nodePayload, "vlessPublicPort")
	if vlessPort <= 0 {
		vlessPort = mapInt(nodePayload, "vlessPort")
	}
	anytlsPort := mapInt(nodePayload, "anytlsPublicPort")
	if anytlsPort <= 0 {
		anytlsPort = mapInt(nodePayload, "anytlsPort")
	}
	realityServer := strings.TrimSpace(mapStr(nodePayload, "realityServer"))
	realityPub := strings.TrimSpace(mapStr(nodePayload, "realityPublicKey"))
	realityShort := strings.TrimSpace(mapStr(nodePayload, "realityShortId"))

	var specs []subscription.SelfHostedNodeSpec

	if vlessPort > 0 && strings.TrimSpace(mapStr(nodePayload, "vlessUuidRef")) != "" {
		uuidVal, err := resolveRef(mapStr(nodePayload, "vlessUuidRef"))
		if err != nil {
			return nil, fmt.Errorf("resolve vlessUuidRef: %w", err)
		}
		if uuidVal != "" {
			specs = append(specs, subscription.SelfHostedNodeSpec{
				Name:             hostName + "-VLESS",
				Protocol:         "vless",
				Server:           publicHost,
				Port:             vlessPort,
				UUID:             uuidVal,
				Flow:             "xtls-rprx-vision",
				RealityServer:    realityServer,
				RealityPublicKey: realityPub,
				RealityShortID:   realityShort,
				IsPrimary:        recPrimary == "" || recPrimary == "vless",
				Region:           region,
				Tier:             "quality",
			})
		}
	}
	if anytlsPort > 0 && strings.TrimSpace(mapStr(nodePayload, "anytlsPassRef")) != "" {
		passVal, err := resolveRef(mapStr(nodePayload, "anytlsPassRef"))
		if err != nil {
			return nil, fmt.Errorf("resolve anytlsPassRef: %w", err)
		}
		if passVal != "" {
			specs = append(specs, subscription.SelfHostedNodeSpec{
				Name:             hostName + "-AnyTLS",
				Protocol:         "anytls",
				Server:           publicHost,
				Port:             anytlsPort,
				Password:         passVal,
				RealityServer:    realityServer,
				RealityPublicKey: realityPub,
				RealityShortID:   realityShort,
				IsPrimary:        recPrimary == "anytls" || len(specs) == 0,
				Region:           region,
				Tier:             "quality",
			})
		}
	}
	if len(specs) == 0 {
		return nil, errors.New("no valid protocol specs found in nodePayload")
	}

	nodes, err := a.deps.Subscription.UpsertSelfHostedNodes(ctx, cleanHostID, specs)
	if err != nil {
		return nil, err
	}

	// Sync per-protocol speedtest metrics (falling back to aggregate downloadMbps / latencyMs)
	protoMetrics := map[string]subscription.SpeedtestNodeMetric{}
	if rawProtos, ok := nodePayload["protocols"]; ok && rawProtos != nil {
		var pList []map[string]any
		switch v := rawProtos.(type) {
		case []map[string]any:
			pList = v
		case []any:
			for _, el := range v {
				if m, ok := el.(map[string]any); ok {
					pList = append(pList, m)
				}
			}
		}
		for _, pm := range pList {
			pName := strings.ToLower(strings.TrimSpace(mapStr(pm, "protocol")))
			if pName == "" {
				continue
			}
			mbps := mapFloat(pm, "concurrentMbps")
			if mbps <= 0 {
				mbps = mapFloat(pm, "singleStreamMbps")
			}
			rtt := int(mapFloat(pm, "ttfbMs"))
			st := "active"
			if reach, hasReach := pm["reachable"].(bool); hasReach && !reach {
				st = "degraded"
			}
			protoMetrics[pName] = subscription.SpeedtestNodeMetric{
				HostID:         cleanHostID,
				Protocol:       pName,
				RTTMs:          rtt,
				ThroughputMbps: mbps,
				Status:         st,
			}
		}
	}
	dlMbps := mapFloat(nodePayload, "downloadMbps")
	latMs := int(mapFloat(nodePayload, "latencyMs"))
	if len(protoMetrics) > 0 || dlMbps > 0 || latMs > 0 {
		metrics := make([]subscription.SpeedtestNodeMetric, 0, len(specs))
		for _, sp := range specs {
			if pm, ok := protoMetrics[strings.ToLower(sp.Protocol)]; ok && (pm.ThroughputMbps > 0 || pm.RTTMs > 0 || pm.Status != "") {
				metrics = append(metrics, pm)
				continue
			}
			if dlMbps > 0 || latMs > 0 {
				metrics = append(metrics, subscription.SpeedtestNodeMetric{
					HostID:         cleanHostID,
					Protocol:       sp.Protocol,
					RTTMs:          latMs,
					ThroughputMbps: dlMbps,
				})
			}
		}
		if len(metrics) > 0 {
			_ = a.deps.Subscription.SyncSpeedtestMetricsToNodes(ctx, metrics)
		}
	}

	nodeIDs := make([]string, 0, len(nodes))
	for _, n := range nodes {
		nodeIDs = append(nodeIDs, n.ID)
	}
	return map[string]any{
		"hostId":  cleanHostID,
		"count":   len(nodes),
		"nodeIds": nodeIDs,
	}, nil
}

func (a flowSubscriptionAdapter) SyncAndPublish(ctx context.Context, profileID string, syncExternal bool) (map[string]any, error) {
	if a.deps == nil || a.deps.Subscription == nil {
		return nil, errors.New("subscription manager unavailable")
	}
	return a.deps.Subscription.SyncAndPublishForWorkflow(ctx, strings.TrimSpace(profileID), syncExternal)
}

// --- 6. flow.ProbePort adapter -> internal/probe (Managed sing-box + Real CFSM) ---

type flowProbeAdapter struct {
	deps *Deps
}

func (a flowProbeAdapter) RunManagedSingBoxSpeedtest(ctx context.Context, req flow.ManagedSpeedtestRequest) (flow.ManagedSpeedtestResult, error) {
	var v *vault.Vault
	dataDir := strings.TrimSpace(req.DataDir)
	if a.deps != nil {
		v = a.deps.Vault
		if dataDir == "" {
			dataDir = a.deps.Paths.DataDir
		}
	}

	targets := make([]probe.SpeedtestProtocolTarget, 0, 2)
	if req.VLESSPort > 0 && strings.TrimSpace(req.VLESSUUIDRef) != "" {
		targets = append(targets, probe.SpeedtestProtocolTarget{
			Protocol:         "vless",
			Host:             req.PublicHost,
			Port:             req.VLESSPort,
			ServerName:       req.RealityServer,
			RealityPublicKey: req.RealityPublicKey,
			RealityShortID:   req.RealityShortID,
			UUIDSecretRef:    req.VLESSUUIDRef,
			NodeName:         req.HostName,
		})
	}
	if req.AnyTLSPort > 0 && strings.TrimSpace(req.AnyTLSPassRef) != "" {
		hasReality := strings.TrimSpace(req.RealityPublicKey) != "" && strings.TrimSpace(req.RealityShortID) != ""
		targets = append(targets, probe.SpeedtestProtocolTarget{
			Protocol:          "anytls",
			Host:              req.PublicHost,
			Port:              req.AnyTLSPort,
			ServerName:        req.RealityServer,
			RealityPublicKey:  req.RealityPublicKey,
			RealityShortID:    req.RealityShortID,
			PasswordSecretRef: req.AnyTLSPassRef,
			Insecure:          !hasReality,
			NodeName:          req.HostName,
		})
	}

	customBin := ""
	if a.deps != nil && a.deps.Config != nil {
		customBin = strings.TrimSpace(a.deps.Config.Get().LocalProxy.CustomBinPath)
	}
	rep, err := probe.RunManagedSingBoxSpeedtest(ctx, v, probe.ManagedSpeedtestRequest{
		HostID:            req.HostID,
		HostName:          req.HostName,
		DataDir:           dataDir,
		CustomSingBoxPath: customBin,
		PreferredNIC:      req.PreferredNIC,
		Protocols:         targets,
		TimeoutSec:        req.TimeoutSec,
	})
	if err != nil {
		return flow.ManagedSpeedtestResult{}, err
	}

	out := flow.ManagedSpeedtestResult{
		RecommendedPrimary: rep.RecommendedProto,
		PhysicalNIC:        rep.PhysicalNicName,
		TunBypassVerified:  rep.TunBypassVerified,
		Summary:            rep.Summary,
	}

	bestMbps := 0.0
	bestLat := 0.0
	protos := make([]map[string]any, 0, len(rep.Results))
	for _, r := range rep.Results {
		if r.Reachable {
			out.Reachable = true
			mbps := r.ConcurrentMbps
			if mbps <= 0 {
				mbps = r.SingleStreamMbps
			}
			if mbps > bestMbps {
				bestMbps = mbps
				bestLat = float64(r.TTFBMs)
			}
		}
		protos = append(protos, map[string]any{
			"protocol":         r.Protocol,
			"port":             r.Port,
			"reachable":        r.Reachable,
			"ttfbMs":           r.TTFBMs,
			"singleStreamMbps": r.SingleStreamMbps,
			"concurrentMbps":   r.ConcurrentMbps,
			"recommended":      r.Recommended,
			"error":            r.Error,
		})
	}
	out.DownloadMbps = bestMbps
	out.LatencyMs = bestLat
	out.Protocols = protos
	if out.Reachable {
		switch {
		case bestMbps >= 100:
			out.SpeedTag = "高速"
		case bestMbps >= 20:
			out.SpeedTag = "中速"
		default:
			out.SpeedTag = "低速"
		}
	}

	for _, sn := range rep.ShareNodes {
		switch strings.ToLower(sn.Protocol) {
		case "vless":
			out.VLESSURI = sn.ShareURI
		case "anytls":
			out.AnyTLSURI = sn.ShareURI
		}
		if sn.Recommended && sn.QRPayload != "" {
			out.QRPayload = sn.QRPayload
		}
	}
	if out.QRPayload == "" {
		if out.VLESSURI != "" {
			out.QRPayload = out.VLESSURI
		} else if out.AnyTLSURI != "" {
			out.QRPayload = out.AnyTLSURI
		}
	}

	// Merge speedtest metrics onto host probe_json cleanly
	if a.deps != nil && a.deps.Store != nil && strings.TrimSpace(req.HostID) != "" {
		_, _ = a.deps.Store.MergeHostProbeDimensions(
			ctx, a.deps.Vault, req.HostID, "", -1, "",
			map[string]any{"speedtest": rep.SpeedtestV1Report}, -1,
		)
		if hr, gerr := a.deps.Store.GetHost(ctx, req.HostID); gerr == nil {
			a.deps.Emit("vps:updated", hr)
		}
	}

	return out, nil
}

func (a flowProbeAdapter) VerifyCFSMMonitorHeartbeat(ctx context.Context, req flow.CFSMVerifyRequest) (flow.CFSMVerifyResult, error) {
	var v *vault.Vault
	panelURL := strings.TrimSpace(req.PanelURL)
	secretRef := strings.TrimSpace(req.APISecretRef)
	if a.deps != nil {
		v = a.deps.Vault
		if a.deps.Config != nil && (panelURL == "" || secretRef == "") {
			hubCfg := a.deps.Config.Get().ProbeHub
			if probe.IsNativeCFSMHub(hubCfg) {
				if panelURL == "" {
					_, panelURL = probe.ResolveActiveHub(hubCfg)
				}
				if secretRef == "" {
					secretRef = strings.TrimSpace(hubCfg.APISecretRef)
				}
			}
		}
	}
	res, err := probe.VerifyCFSMMonitorHeartbeat(ctx, v, probe.CFSMMonitorVerifyRequest{
		PanelURL:     panelURL,
		APISecretRef: secretRef,
		HostID:       req.HostID,
		HostName:     req.HostName,
		HostIP:       req.PublicIP,
		StartedAt:    req.StartedAt,
		Timeout:      time.Duration(req.TimeoutSec) * time.Second,
		PollInterval: time.Duration(req.PollInterval) * time.Second,
	})
	return flow.CFSMVerifyResult{
		Online:            res.Online,
		MatchedBy:         res.MatchedBy,
		HostID:            res.HostID,
		HostName:          res.HostName,
		LatencyMs:         res.LatencyMs,
		CPU:               res.CPU,
		Mem:               res.Mem,
		ReportedAt:        res.ReportedAt,
		SourceEndpoint:    res.SourceEndpoint,
		TroubleshootHints: res.TroubleshootHints,
		Error:             res.Error,
	}, err
}

// --- 7. flow.AgentJudgePort adapter -> internal/agent (Read-only Judge) ---

type flowAgentJudgeAdapter struct {
	deps *Deps
}

func (a flowAgentJudgeAdapter) Judge(ctx context.Context, req flow.AgentJudgeRequest) (flow.AgentJudgeResult, error) {
	if a.deps == nil || a.deps.Agent == nil {
		return flow.AgentJudgeResult{
			Decision: flow.AgentDecisionContinue,
			Reason:   "agent unavailable; defaulting to continue",
		}, nil
	}
	prompt := fmt.Sprintf(
		"Evaluate Flow %q (%s) step %q (scope=%s, host=%s).\nRule:\n%s\n\nReturn ONLY a strict JSON object: {\"decision\":\"continue|stop|skip_next|pause_for_human\",\"reason\":\"concise explanation\",\"vars\":{}}.",
		req.FlowName, req.FlowSlug, req.StepID, req.Scope, req.HostID, req.Rule,
	)
	res, err := a.deps.Agent.RunWorkflowAIStep(ctx, agent.WorkflowAIStepRequest{
		Prompt:         prompt,
		ContextData:    req.Context,
		MaxToolSteps:   1,
		JSONSchemaHint: `{"decision":"continue|stop|skip_next|pause_for_human","reason":"string","vars":{}}`,
	})
	if err != nil {
		return flow.AgentJudgeResult{}, err
	}
	parsed := parseAgentJudgeJSON(res.Text)
	parsed.ModelID = res.ModelID
	return parsed, nil
}

func parseAgentJudgeJSON(raw string) flow.AgentJudgeResult {
	trimmed := strings.TrimSpace(raw)
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		var obj struct {
			Decision string         `json:"decision"`
			Reason   string         `json:"reason"`
			Vars     map[string]any `json:"vars"`
		}
		if err := json.Unmarshal([]byte(trimmed[start:end+1]), &obj); err == nil {
			dec := strings.ToLower(strings.TrimSpace(obj.Decision))
			switch dec {
			case flow.AgentDecisionContinue, flow.AgentDecisionStop, flow.AgentDecisionSkipNext, flow.AgentDecisionPauseForHuman:
				return flow.AgentJudgeResult{
					Decision: dec,
					Reason:   strings.TrimSpace(obj.Reason),
					Vars:     obj.Vars,
				}
			}
		}
	}
	return flow.AgentJudgeResult{
		Decision: flow.AgentDecisionContinue,
		Reason:   trimmed,
	}
}

// --- 8. flow.ConnectorPort adapter -> internal/agent ConnectorRuntime ---

type flowConnectorAdapter struct {
	deps *Deps
	rt   *agent.ConnectorRuntime
}

func (a flowConnectorAdapter) CallAPI(ctx context.Context, connectorID, endpointID string, params map[string]any) (map[string]any, error) {
	if a.deps == nil || a.deps.Config == nil || a.deps.Vault == nil {
		return nil, errors.New("connector runtime dependencies unavailable")
	}
	conn, ok := a.deps.Config.GetConnector(strings.TrimSpace(connectorID))
	if !ok {
		return nil, fmt.Errorf("connector %q not found", connectorID)
	}
	method := strings.ToUpper(strings.TrimSpace(mapStr(params, "method")))
	rawPath := strings.TrimSpace(mapStr(params, "path"))
	if epID := strings.TrimSpace(endpointID); epID != "" {
		for _, ep := range conn.Endpoints {
			if strings.EqualFold(ep.Path, epID) || strings.EqualFold(ep.Summary, epID) || strings.EqualFold(ep.Method+" "+ep.Path, epID) {
				if method == "" {
					method = ep.Method
				}
				if rawPath == "" {
					rawPath = ep.Path
				}
				break
			}
		}
		if rawPath == "" && strings.HasPrefix(epID, "/") {
			rawPath = epID
		}
	}
	if method == "" {
		method = "GET"
	}
	query := mapStringString(params["query"])
	headers := mapStringString(params["headers"])
	body := params["body"]

	rt := a.rt
	if rt == nil {
		rt = agent.NewConnectorRuntime()
	}
	prep, err := rt.PrepareHTTPCall(a.deps.Vault, "flow_runtime", conn, method, rawPath, query, headers, body)
	if err != nil {
		return nil, err
	}
	res, err := rt.ExecuteHTTPCall(ctx, a.deps.Vault, conn, prep)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

// --- 9. flow.LegacyWorkflowStorePort adapter (One-Time Startup Migration) ---

type flowLegacyWorkflowAdapter struct {
	store *store.Store
}

func (a flowLegacyWorkflowAdapter) ListLegacyWorkflows(ctx context.Context) ([]flow.LegacyWorkflowRecord, error) {
	if a.store == nil {
		return nil, nil
	}
	recs, err := a.store.ListWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]flow.LegacyWorkflowRecord, 0, len(recs))
	for _, r := range recs {
		out = append(out, flow.LegacyWorkflowRecord{
			ID:             r.ID,
			Name:           r.Name,
			Description:    r.Description,
			IsOfficial:     r.IsOfficial,
			TemplateID:     r.TemplateID,
			DefinitionJSON: r.DefinitionJSON,
		})
	}
	return out, nil
}

// --- 10. agent.FlowAgentPort adapter (Connects Track B2 5 Orthogonal Tools + /flow Distillation) ---

type flowAgentPortAdapter struct {
	deps *Deps
}

func (a flowAgentPortAdapter) ListFlows(ctx context.Context) ([]map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	items, err := a.deps.FlowSvc.ListFlows()
	if err != nil {
		return nil, err
	}
	return toJSONMapSlice(items)
}

func (a flowAgentPortAdapter) InspectFlow(ctx context.Context, slug string, includeFiles bool) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	full, err := a.deps.FlowSvc.GetFlow(slug)
	if err != nil {
		return nil, err
	}
	out, err := toJSONMap(full)
	if err != nil {
		return nil, err
	}
	if includeFiles && a.deps.FlowRepo != nil {
		fileContents := make(map[string]string, len(full.Detail.Files))
		for _, f := range full.Detail.Files {
			if f.Path == "flow.yaml" {
				continue
			}
			txt, rerr := a.deps.FlowRepo.ReadFlowFile(slug, f.Path)
			if rerr == nil {
				if a.deps.Vault != nil {
					txt = a.deps.Vault.ScrubSourceCode(txt)
				}
				fileContents[f.Path] = txt
			}
		}
		out["fileContents"] = fileContents
	}
	if a.deps.Vault != nil {
		if scrubbed, ok := a.deps.Vault.ScrubSourceAny(out).(map[string]any); ok {
			out = scrubbed
		}
	}
	return out, nil
}

func (a flowAgentPortAdapter) UpsertFlow(ctx context.Context, req agent.FlowAgentUpsertRequest) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowRepo == nil {
		return nil, errors.New("flow repo unavailable")
	}
	slug := strings.TrimSpace(req.Slug)
	rawYAML := req.FlowYAML
	if strings.TrimSpace(rawYAML) != "" {
		if err := rejectPlaintextSecretsInFlowContent(a.deps.Vault, rawYAML); err != nil {
			return nil, err
		}
		// Security invariant: Agent-authored flows ALWAYS carry origin: agent so AI cannot
		// forge origin: template/user + read_only: true to bypass the Trust Diff Gate!
		agentOrigin := flow.OriginAgent
		patchedYAML, perr := flow.PatchFlowYAML([]byte(rawYAML), flow.FlowYAMLPatch{Origin: &agentOrigin})
		if perr != nil {
			return nil, perr
		}
		rawYAML = string(patchedYAML)
	}
	files := make(map[string][]byte, len(req.Files))
	for rel, body := range req.Files {
		if err := rejectPlaintextSecretsInFlowContent(a.deps.Vault, body); err != nil {
			return nil, err
		}
		files[rel] = []byte(body)
	}

	var (
		det flow.FlowDetail
		err error
	)
	if strings.TrimSpace(rawYAML) != "" || len(files) > 0 {
		det, err = a.deps.FlowRepo.UpsertFlowFiles(slug, []byte(rawYAML), files, req.RecordUndo)
		if err != nil {
			return nil, err
		}
	} else if req.Name != "" || req.Description != "" {
		patch := flow.FlowYAMLPatch{}
		if req.Name != "" {
			n := req.Name
			patch.Name = &n
		}
		if req.Description != "" {
			d := req.Description
			patch.Description = &d
		}
		det, err = a.deps.FlowRepo.PatchFlowYAMLFile(slug, patch, req.RecordUndo)
		if err != nil {
			return nil, err
		}
	}

	for i, delPath := range req.DeleteFiles {
		recordUndo := req.RecordUndo && i == 0 && strings.TrimSpace(rawYAML) == "" && len(files) == 0
		det, err = a.deps.FlowRepo.DeleteFlowFile(slug, delPath, recordUndo)
		if err != nil {
			return nil, err
		}
	}
	if det.Summary.Slug == "" {
		det, err = a.deps.FlowRepo.GetFlow(slug)
		if err != nil {
			return nil, err
		}
	}
	a.deps.Emit("flow:updated", map[string]any{"slug": slug, "action": "upsert", "codeDigest": det.Summary.CodeDigest})
	return toJSONMap(det)
}

func (a flowAgentPortAdapter) UndoLastFlowChange(ctx context.Context, slug string) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	full, err := a.deps.FlowSvc.UndoLastAIChange(slug)
	if err != nil {
		return nil, err
	}
	return toJSONMap(full)
}

func (a flowAgentPortAdapter) GetTrustDiff(ctx context.Context, slug string) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowRunner == nil {
		return nil, errors.New("flow runner unavailable")
	}
	diff, err := a.deps.FlowRunner.CheckTrust(ctx, slug)
	if err != nil {
		return nil, err
	}
	return toJSONMap(diff)
}

func (a flowAgentPortAdapter) RunFlow(ctx context.Context, req agent.FlowAgentRunRequest) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	resp, err := a.deps.FlowSvc.runFlowCtx(ctx, RunFlowRequest{
		Slug:            req.Slug,
		HostIDsOverride: req.HostIDs,
		Params:          req.Params,
		OnlyStepID:      req.OnlyStepID,
		StartFromStepID: req.StartFromStepID,
		RetryRunID:      req.RetryRunID,
		CanaryFirst:     req.CanaryFirst,
		TrustCodeDigest: req.TrustCodeDigest,
		TriggerSource:   firstNonEmptyStr(req.TriggerSource, "agent"),
	})
	if err != nil {
		return nil, err
	}
	// Strip plaintext share URIs/QR payloads from LLM tool return (offline URIs already emitted to UI via flow:artifact).
	if resp.Result != nil && len(resp.Result.Artifacts) > 0 {
		redactedArts := make([]map[string]any, 0, len(resp.Result.Artifacts))
		for _, art := range resp.Result.Artifacts {
			cp := make(map[string]any, len(art))
			for k, v := range art {
				if k == "payload" {
					if pm, ok := v.(map[string]any); ok {
						pcp := make(map[string]any, len(pm))
						for pk, pv := range pm {
							switch pk {
							case "vlessUri", "anytlsUri", "qrPayload", "shareUri":
								if s, ok := pv.(string); ok && strings.TrimSpace(s) != "" {
									pcp[pk] = vault.RedactedPlaceholder
								}
							default:
								pcp[pk] = pv
							}
						}
						cp[k] = pcp
						continue
					}
				}
				cp[k] = v
			}
			redactedArts = append(redactedArts, cp)
		}
		resp.Result.Artifacts = redactedArts
	}
	out, merr := toJSONMap(resp)
	if merr != nil {
		return nil, merr
	}
	if a.deps.Vault != nil {
		if scrubbed, ok := a.deps.Vault.ScrubAny(out).(map[string]any); ok {
			out = scrubbed
		}
	}
	return out, nil
}

func (a flowAgentPortAdapter) TrustAndRunFlow(ctx context.Context, req agent.FlowAgentRunRequest) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil || a.deps.FlowRunner == nil {
		return nil, errors.New("flow service unavailable")
	}
	digest := strings.TrimSpace(req.TrustCodeDigest)
	if digest == "" {
		return nil, fmt.Errorf("%w: missing expected codeDigest for TrustAndRunFlow", flow.ErrUntrustedFlow)
	}
	if _, err := a.deps.FlowRunner.TrustFlow(ctx, req.Slug, digest); err != nil {
		return nil, err
	}
	req.TrustCodeDigest = digest
	return a.RunFlow(ctx, req)
}

func (a flowAgentPortAdapter) ListRuns(ctx context.Context, slug string, limit int) ([]map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	runs, err := a.deps.FlowSvc.ListRuns(slug, limit)
	if err != nil {
		return nil, err
	}
	return toJSONMapSlice(runs)
}

func (a flowAgentPortAdapter) GetRunDetail(ctx context.Context, runID string) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	det, err := a.deps.FlowSvc.GetRunDetail(runID)
	if err != nil {
		return nil, err
	}
	out, merr := toJSONMap(det)
	if merr != nil {
		return nil, merr
	}
	if a.deps.Vault != nil {
		if scrubbed, ok := a.deps.Vault.ScrubAny(out).(map[string]any); ok {
			out = scrubbed
		}
	}
	return out, nil
}

// DistillFromTrajectory converts verified succeeded session tool steps into an editable
// Flow v2 draft folder (<DataDir>/flows/<slug>/) with flow.yaml + parameterized scripts/0X-*/run.sh.
func (a flowAgentPortAdapter) DistillFromTrajectory(ctx context.Context, req agent.FlowDistillRequest) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowRepo == nil {
		return nil, errors.New("flow repo unavailable")
	}
	if len(req.Steps) == 0 {
		return nil, errors.New("no verified succeeded steps available to distill into a flow")
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(req.Hint)
	}
	if name == "" {
		name = "AI 沉淀运维流程"
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		base := flow.SanitizeSlug(name)
		if base == "" || base == "flow" {
			base = "session-flow"
		}
		slug = base
		if _, err := a.deps.FlowRepo.GetFlow(slug); err == nil {
			slug = fmt.Sprintf("%s-%d", base, time.Now().UTC().Unix()%10000)
		}
	}
	if err := flow.ValidateSlug(slug); err != nil {
		slug = flow.SanitizeSlug(slug)
	}

	files := make(map[string][]byte)
	steps := make([]flow.FlowStep, 0, len(req.Steps))
	allReadOnly := true

	for i, st := range req.Steps {
		stepNum := i + 1
		toolSlug := flow.SanitizeSlug(st.ToolName)
		stepID := fmt.Sprintf("%02d-%s", stepNum, toolSlug)
		if len(stepID) > 48 {
			stepID = strings.TrimRight(stepID[:48], "-_")
		}
		title := strings.TrimSpace(st.Summary)
		if title == "" {
			title = fmt.Sprintf("Step %d: %s", stepNum, st.ToolName)
		}
		if len(title) > 80 {
			title = title[:80]
		}

		cmd := strings.TrimSpace(st.Command)
		if cmd == "" && st.Args != nil {
			cmd = strings.TrimSpace(mapStr(st.Args, "command"))
		}
		if a.deps.Vault != nil {
			cmd = a.deps.Vault.ScrubText(cmd)
		}

		if cmd != "" {
			relPath := fmt.Sprintf("scripts/%s/run.sh", stepID)
			scriptContent := fmt.Sprintf("#!/usr/bin/env sh\nset -eu\n# Distilled from %s\n%s\n", st.ToolName, cmd)
			files[relPath] = []byte(scriptContent)
			isRO := strings.HasSuffix(st.ToolName, "_read") || strings.Contains(st.ToolName, "inspect")
			if !isRO {
				allReadOnly = false
			}
			steps = append(steps, flow.FlowStep{
				ID:         stepID,
				Title:      title,
				Kind:       flow.KindScript,
				ReadOnly:   isRO,
				Entry:      relPath,
				OnError:    flow.OnErrorStop,
				TimeoutSec: 120,
			})
			continue
		}

		// Non-shell verified step (e.g. sftp write or probe) -> shell wrapper placeholder documenting action
		allReadOnly = false
		relPath := fmt.Sprintf("scripts/%s/run.sh", stepID)
		argsJSON, _ := json.Marshal(a.deps.Vault.ScrubAny(st.Args))
		scriptContent := fmt.Sprintf("#!/usr/bin/env sh\nset -eu\n# Distilled from tool %s\n# Args: %s\necho %q\n", st.ToolName, string(argsJSON), title)
		files[relPath] = []byte(scriptContent)
		steps = append(steps, flow.FlowStep{
			ID:         stepID,
			Title:      title,
			Kind:       flow.KindScript,
			Entry:      relPath,
			OnError:    flow.OnErrorStop,
			TimeoutSec: 120,
		})
	}

	desc := fmt.Sprintf("从会话 %s 沉淀的 %d 步线性流程草案（首次运行前请审阅脚本）", req.SessionID, len(steps))
	if hint := strings.TrimSpace(req.Hint); hint != "" {
		desc = hint + " — " + desc
	}
	spec := flow.FlowSpec{
		Version:     flow.SchemaVersionV2,
		Name:        name,
		Description: desc,
		Origin:      flow.OriginAgent,
		ReadOnly:    allReadOnly,
		Steps:       steps,
	}
	rawYAML, err := flow.MarshalFlowYAML(spec)
	if err != nil {
		return nil, err
	}
	header := fmt.Sprintf("# RouteHelm Flow v2 — Distilled from session %s\n", req.SessionID)
	det, err := a.deps.FlowRepo.CreateFlow(slug, append([]byte(header), rawYAML...), files, true)
	if err != nil {
		return nil, err
	}
	a.deps.Emit("flow:updated", map[string]any{"slug": slug, "action": "distilled", "codeDigest": det.Summary.CodeDigest})

	fileNames := make([]string, 0, len(det.Files))
	for _, f := range det.Files {
		fileNames = append(fileNames, f.Path)
	}
	return map[string]any{
		"slug":       det.Summary.Slug,
		"name":       det.Summary.Name,
		"dirPath":    det.Summary.DirPath,
		"stepCount":  det.Summary.StepCount,
		"codeDigest": det.Summary.CodeDigest,
		"readOnly":   det.Summary.ReadOnly,
		"files":      fileNames,
		"flowYaml":   det.RawYAML,
		"summary":    fmt.Sprintf("已沉淀流程草案 %s（%d 步，目录：%s）", det.Summary.Slug, det.Summary.StepCount, filepath.Base(det.Summary.DirPath)),
	}, nil
}

// --- Plaintext Secret Guard for Flow File Edits ---

var (
	reFlowFilePrivKey = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[ \t]*\r?\n[A-Za-z0-9+/=]`)
	reFlowFileToken   = regexp.MustCompile(`(?i)\b(?:sk-[a-z0-9_-]{20,}|ghp_[a-z0-9]{20,}|AKIA[0-9A-Z]{16})\b`)
)

func rejectPlaintextSecretsInFlowContent(v *vault.Vault, content string) error {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	if reFlowFilePrivKey.MatchString(content) || reFlowFileToken.MatchString(content) {
		return fmt.Errorf("%w: plaintext secret literal rejected in flow file; use vault:// reference or $RH_SECRETS_FILE", ErrInvalidInput)
	}
	// Use ScrubSourceCode so registered Vault secrets, PEM keys, URL creds, Authorization/Cookie tokens,
	// and known API token prefixes are strictly rejected WITHOUT false-positiving on legitimate shell syntax
	// (e.g. `${REALITY_PRIVATE_KEY:-}`, `awk '/PrivateKey:/{print $2}'`, `printf 'password=%s' "$PASS"`).
	if v.ScrubSourceCode(content) != content {
		return fmt.Errorf("%w: plaintext secret value rejected in flow file; use vault:// reference instead", ErrInvalidInput)
	}
	return nil
}

// --- Shared Small Conversion Helpers ---

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonNilMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	return in
}

func nonNilStringMap(in map[string]string) map[string]string {
	if in == nil {
		return map[string]string{}
	}
	return in
}

func mapStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch s := v.(type) {
	case string:
		return s
	default:
		return fmt.Sprint(v)
	}
}

func mapInt(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	default:
		return 0
	}
}

func mapFloat(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f
	default:
		return 0
	}
}

func mapStringString(raw any) map[string]string {
	if raw == nil {
		return nil
	}
	switch m := raw.(type) {
	case map[string]string:
		return m
	case map[string]any:
		out := make(map[string]string, len(m))
		for k, v := range m {
			out[k] = fmt.Sprint(v)
		}
		return out
	default:
		return nil
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, s := range vals {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return ""
}

// isHeadlessOrTestEnv suppresses GUI OS explorer spawns during headless/automated tests.
func isHeadlessOrTestEnv() bool {
	if os.Getenv("ROUTEHELM_HEADLESS") == "1" || os.Getenv("ROUTEHELM_NO_EXPLORER") == "1" {
		return true
	}
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "-test.") {
			return true
		}
	}
	return false
}
