package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"

	"sort"
	"strconv"
	"strings"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/flow"
	"routehelm/internal/lazyre"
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
		case "flow:run_started", "flow:canary_paused", "flow:run_finished", "flow:rescue_required", "flow:choice_required":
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
		TrustMode:           rec.TrustMode,
		TrustedBy:           rec.TrustedBy,
		LastAppDigest:       rec.LastAppDigest,
		LastAppActor:        rec.LastAppActor,
		ImportReviewed:      rec.ImportReviewed,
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
		TrustMode:           trust.TrustMode,
		TrustedBy:           trust.TrustedBy,
		LastAppDigest:       trust.LastAppDigest,
		LastAppActor:        trust.LastAppActor,
		ImportReviewed:      trust.ImportReviewed,
	})
	return err
}

func (a flowStoreAdapter) DeleteTrust(ctx context.Context, slug string) error {
	if a.store == nil {
		return nil
	}
	return a.store.DeleteFlowTrust(ctx, slug)
}

func (a flowStoreAdapter) RecordAppWrite(ctx context.Context, slug, digest, actor string, importReviewed *bool) error {
	if a.store == nil {
		return nil
	}
	return a.store.RecordFlowAppWrite(ctx, slug, digest, actor, importReviewed)
}

func (a flowStoreAdapter) SetTrustMode(ctx context.Context, slug, mode string) (flow.FlowTrust, error) {
	if a.store == nil {
		return flow.FlowTrust{}, errors.New("store unavailable")
	}
	rec, err := a.store.SetFlowTrustMode(ctx, slug, mode)
	if err != nil {
		return flow.FlowTrust{}, err
	}
	return flow.FlowTrust{
		Slug:                rec.Slug,
		CodeDigest:          rec.CodeDigest,
		TrustedAt:           rec.TrustedAt,
		TrustedSnapshotJSON: rec.TrustedSnapshotJSON,
		TrustMode:           rec.TrustMode,
		TrustedBy:           rec.TrustedBy,
		LastAppDigest:       rec.LastAppDigest,
		LastAppActor:        rec.LastAppActor,
		ImportReviewed:      rec.ImportReviewed,
	}, nil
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

func (a flowHostAdapter) CancelHostProbe(hostID string) {
	if a.deps != nil && a.deps.HostSvc != nil {
		a.deps.HostSvc.CancelAsyncProbe(hostID)
	}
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
	now := time.Now().UTC().Format(time.RFC3339)
	canonical := normalizeFlowHostFacts(scrubbed, now)
	factsBytes, _ := json.Marshal(canonical)
	if _, err := a.deps.Store.MergeHostProbeDimensions(
		ctx, a.deps.Vault, cleanID, "online", -1, string(factsBytes),
		map[string]any{
			"facts":     canonical,
			"hostfacts": canonical,
			"probedAt":  canonical.CollectedAt,
		}, canonical.UsedBwGB,
	); err != nil {
		return err
	}
	if rec, gerr := a.deps.Store.GetHost(ctx, cleanID); gerr == nil {
		syncChanged := false
		if canonical.PortRange != "" && rec.PortRange != canonical.PortRange {
			rec.PortRange = canonical.PortRange
			syncChanged = true
		}
		if canonical.NetworkMode != "" && rec.NetworkMode != canonical.NetworkMode {
			curMode := strings.ToLower(strings.TrimSpace(rec.NetworkMode))
			if curMode == "" || curMode == "dedicated" ||
				(curMode == "public_ip" && (canonical.NetworkMode == "nat" || canonical.NetworkMode == "ipv6_only")) ||
				(canonical.NetworkMode == "nat" && (canonical.IsNatEgress || canonical.PortRange != "")) {
				rec.NetworkMode = canonical.NetworkMode
				syncChanged = true
			}
		}
		if syncChanged {
			rec.AutoTagsJSON = ""
			if uerr := a.deps.Store.UpsertHost(ctx, rec); uerr == nil {
				if refreshed, rerr := a.deps.Store.GetHost(ctx, cleanID); rerr == nil {
					rec = refreshed
				}
			}
		}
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
	now := time.Now().UTC().Format(time.RFC3339)
	canonical := normalizeFlowIPQualityReport(scrubbed, now)
	dims := map[string]any{
		"ipQuality": canonical,
		"probedAt":  canonical.ProbedAt,
	}
	if len(canonical.Unlock) > 0 {
		dims["unlock"] = canonical.Unlock
	}
	for _, src := range canonical.RiskSources {
		if !src.Degraded && src.Score >= 0 {
			dims["fraud"] = probe.FraudReport{
				Score:     src.Score,
				RiskLevel: src.RiskLevel,
				Provider:  src.Provider,
				PublicIP:  canonical.IPv4,
			}
			break
		}
	}
	if _, err := a.deps.Store.MergeHostProbeDimensions(
		ctx, a.deps.Vault, cleanID, "", -1, "",
		dims, -1,
	); err != nil {
		return err
	}
	if rec, gerr := a.deps.Store.GetHost(ctx, cleanID); gerr == nil {
		a.deps.Emit("vps:updated", rec)
	}
	return nil
}

var reLeadingASN = lazyre.Regexp{Pattern: `(?i)^(AS\d+)(?:\s+(.*))?$`}
var reDigitsOnly = lazyre.Regexp{Pattern: `^\d+$`}

func normalizeFlowNetworkMode(raw string, isNat bool, portRange, pubV4, pubV6 string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "nat":
		return "nat"
	case "ipv6_only", "ipv6":
		return "ipv6_only"
	case "public_ip", "dedicated", "public":
		if isNat || strings.TrimSpace(portRange) != "" {
			return "nat"
		}
		if strings.TrimSpace(pubV4) == "" && strings.TrimSpace(pubV6) != "" {
			return "ipv6_only"
		}
		return "public_ip"
	}
	if isNat || strings.TrimSpace(portRange) != "" {
		return "nat"
	}
	if strings.TrimSpace(pubV4) == "" && strings.TrimSpace(pubV6) != "" {
		return "ipv6_only"
	}
	if strings.TrimSpace(pubV4) != "" {
		return "public_ip"
	}
	return ""
}

func normalizeFlowHostFacts(raw map[string]any, now string) probe.HostFacts {
	cleanVal := func(keys ...string) string {
		for _, k := range keys {
			if s := strings.TrimSpace(mapStr(raw, k)); s != "" && !strings.EqualFold(s, "unknown") && !strings.EqualFold(s, "null") {
				return s
			}
		}
		return ""
	}
	pubIP := cleanVal("publicIp", "publicIP")
	pubV4 := cleanVal("publicIPv4", "publicIpv4")
	pubV6 := cleanVal("publicIPv6", "publicIpv6")
	if pubIP != "" {
		if ip := net.ParseIP(pubIP); ip != nil {
			if ip.To4() != nil && pubV4 == "" {
				pubV4 = ip.To4().String()
			} else if ip.To4() == nil && pubV6 == "" {
				pubV6 = ip.String()
			}
		}
	}
	if pubIP == "" {
		pubIP = firstNonEmptyStr(pubV4, pubV6)
	}
	isNat := mapBool(raw, "isNatEgress")
	portRange := cleanVal("portRange")
	netMode := normalizeFlowNetworkMode(cleanVal("networkMode"), isNat, portRange, pubV4, pubV6)
	if netMode == "nat" {
		isNat = true
	}

	var dnsServers []string
	if v, ok := raw["dnsServers"]; ok && v != nil {
		dnsServers = toCleanStringSlice(v)
	}
	if len(dnsServers) == 0 {
		if dnsRaw := cleanVal("dns"); dnsRaw != "" {
			for _, part := range strings.FieldsFunc(dnsRaw, func(r rune) bool {
				return r == ',' || r == ' ' || r == '\t' || r == ';'
			}) {
				if t := strings.TrimSpace(part); t != "" {
					dnsServers = append(dnsServers, t)
				}
			}
		}
	}

	var tools map[string]bool
	if rawTools, ok := raw["tools"].(map[string]any); ok && len(rawTools) > 0 {
		tools = make(map[string]bool, len(rawTools))
		for k, v := range rawTools {
			tools[k] = anyToBool(v)
		}
	} else if rawToolsBool, ok := raw["tools"].(map[string]bool); ok && len(rawToolsBool) > 0 {
		tools = rawToolsBool
	}

	collectedAt := cleanVal("collectedAt")
	if collectedAt == "" {
		collectedAt = now
	}
	virt := strings.TrimSpace(firstNonEmptyStr(mapStr(raw, "virt"), mapStr(raw, "virtualization")))
	svcMgr := strings.TrimSpace(firstNonEmptyStr(mapStr(raw, "serviceManager"), mapStr(raw, "initSystem"), mapStr(raw, "init")))

	return probe.HostFacts{
		OS:             firstNonEmptyStr(mapStr(raw, "os"), mapStr(raw, "distro"), mapStr(raw, "prettyName")),
		Kernel:         strings.TrimSpace(mapStr(raw, "kernel")),
		Arch:           strings.TrimSpace(mapStr(raw, "arch")),
		Virt:           virt,
		ServiceManager: svcMgr,
		PrivilegeCmd:   strings.TrimSpace(mapStr(raw, "privilegeCmd")),
		CPUCores:       mapInt(raw, "cpuCores"),
		CPUModel:       strings.TrimSpace(mapStr(raw, "cpuModel")),
		CPUUsagePct:    mapFloat(raw, "cpuUsagePct"),
		RAMUsedMB:      mapInt(raw, "ramUsedMb"),
		RAMTotalMB:     mapInt(raw, "ramTotalMb"),
		SwapUsedMB:     mapInt(raw, "swapUsedMb"),
		SwapTotalMB:    mapInt(raw, "swapTotalMb"),
		DiskUsedGB:     mapFloat(raw, "diskUsedGb"),
		DiskTotalGB:    mapFloat(raw, "diskTotalGb"),
		BBRStatus:      strings.TrimSpace(mapStr(raw, "bbrStatus")),
		PublicIP:       pubIP,
		PublicIPv4:     pubV4,
		PublicIPv6:     pubV6,
		LocalIPv4:      cleanVal("localIpv4", "localIPv4"),
		IsNatEgress:    isNat,
		DNSServers:     dnsServers,
		DNSWarning:     strings.TrimSpace(mapStr(raw, "dnsWarning")),
		Tools:          tools,
		UsedBwGB:       mapFloat(raw, "usedBwGb"),
		MonthlyBwGB:    mapFloat(raw, "monthlyBwGb"),
		NetworkMode:    netMode,
		PortRange:      portRange,
		CollectedAt:    collectedAt,
	}
}

func normalizeFlowIPQualityReport(raw map[string]any, now string) probe.IPQualityReport {
	cleanVal := func(keys ...string) string {
		for _, k := range keys {
			s := strings.TrimSpace(mapStr(raw, k))
			if s != "" && !strings.EqualFold(s, "unknown") && !strings.EqualFold(s, "n/a") && !strings.EqualFold(s, "null") {
				return s
			}
		}
		return ""
	}

	country := cleanVal("country", "countryCode")
	region := cleanVal("region")
	if region == "" {
		region = country
	}
	city := cleanVal("city")
	org := cleanVal("org", "asOrganization", "isp")
	asn := cleanVal("asn")
	if asn != "" {
		if reDigitsOnly.MatchString(asn) {
			asn = "AS" + asn
		} else {
			asn = strings.ToUpper(asn)
		}
	} else if m := reLeadingASN.FindStringSubmatch(org); len(m) >= 2 {
		asn = strings.ToUpper(m[1])
		if len(m) >= 3 && strings.TrimSpace(m[2]) != "" {
			org = strings.TrimSpace(m[2])
		}
	}

	isRes := mapBool(raw, "isResidential")
	isBroad := mapBool(raw, "isBroadcast")
	ipTypeTag := strings.TrimSpace(firstNonEmptyStr(mapStr(raw, "ipTypeTag"), mapStr(raw, "lineType")))
	rawIPType := strings.ToLower(strings.TrimSpace(mapStr(raw, "ipType")))
	rawUsage := strings.ToLower(strings.TrimSpace(mapStr(raw, "usageType")))

	var isNativePtr *bool
	if b, ok := raw["isNative"].(bool); ok {
		v := b
		isNativePtr = &v
	}

	ipType := rawIPType
	usageType := rawUsage
	switch {
	case isRes || ipTypeTag == "住宅原生" || ipTypeTag == "家宽" || usageType == "residential":
		usageType = "residential"
		if ipType == "" || ipType == "unknown" {
			ipType = "native"
		}
		if isNativePtr == nil {
			v := true
			isNativePtr = &v
		}
	case isBroad || ipTypeTag == "广播IP" || ipType == "broadcast":
		ipType = "broadcast"
		if isNativePtr == nil {
			v := false
			isNativePtr = &v
		}
		if usageType == "" {
			usageType = "datacenter"
		}
	case ipTypeTag == "原生IP" || ipType == "native" || (isNativePtr != nil && *isNativePtr):
		ipType = "native"
		if isNativePtr == nil {
			v := true
			isNativePtr = &v
		}
		if usageType == "" {
			usageType = "isp"
		}
	case ipTypeTag == "机房IP" || usageType == "datacenter" || usageType == "hosting":
		if usageType == "" {
			usageType = "datacenter"
		}
		if ipType == "" {
			ipType = "unknown"
		}
	}
	if ipType == "" {
		ipType = "unknown"
	}
	if usageType == "" {
		usageType = "unknown"
	}
	nativeLabel := strings.TrimSpace(mapStr(raw, "nativeLabel"))
	if nativeLabel == "" {
		switch ipType {
		case "native":
			nativeLabel = "Native"
		case "broadcast":
			nativeLabel = "Broadcast"
		default:
			nativeLabel = "Unknown"
		}
	}

	riskSources := make([]probe.IPRiskSource, 0, 2)
	if rawList, ok := raw["riskSources"].([]any); ok && len(rawList) > 0 {
		for _, el := range rawList {
			m, ok := el.(map[string]any)
			if !ok {
				continue
			}
			prov := strings.TrimSpace(mapStr(m, "provider"))
			if prov == "" {
				continue
			}
			sc, hasSc := mapIntPresent(m, "score")
			if !hasSc {
				sc = -1
			}
			deg := mapBool(m, "degraded") || sc < 0
			lvl := strings.ToLower(strings.TrimSpace(mapStr(m, "riskLevel")))
			if lvl == "" || lvl == "unknown" {
				lvl = fraudScoreToRiskLevel(sc)
			}
			riskSources = append(riskSources, probe.IPRiskSource{
				Provider:  prov,
				Score:     sc,
				RiskLevel: lvl,
				Degraded:  deg,
				Error:     strings.TrimSpace(mapStr(m, "error")),
			})
		}
	} else if typedList, ok := raw["riskSources"].([]probe.IPRiskSource); ok && len(typedList) > 0 {
		riskSources = append(riskSources, typedList...)
	}

	fraudScore, hasFraudScore := mapIntPresent(raw, "fraudScore")
	if len(riskSources) == 0 && hasFraudScore {
		if fraudScore >= 0 {
			if fraudScore > 100 {
				fraudScore = 100
			}
			riskSources = append(riskSources, probe.IPRiskSource{
				Provider:  "IPPure",
				Score:     fraudScore,
				RiskLevel: fraudScoreToRiskLevel(fraudScore),
				Degraded:  false,
			})
		} else {
			riskSources = append(riskSources, probe.IPRiskSource{
				Provider:  "IPPure",
				Score:     -1,
				RiskLevel: "unknown",
				Degraded:  true,
				Error:     "source unavailable",
			})
		}
	}

	var blacklist probe.IPBlacklistSummary
	blacklistClean := false
	blacklistCount := mapInt(raw, "blacklistCount")
	blacklistChecked := mapInt(raw, "blacklistChecked")
	if blMap, ok := raw["blacklist"].(map[string]any); ok {
		blacklist = probe.IPBlacklistSummary{
			Total:    mapInt(blMap, "total"),
			Clean:    mapInt(blMap, "clean"),
			Listed:   mapInt(blMap, "listed"),
			Degraded: mapBool(blMap, "degraded"),
		}
		if blacklistChecked == 0 {
			blacklistChecked = blacklist.Total
		}
		if blacklistCount == 0 {
			blacklistCount = blacklist.Listed
		}
		if explicitClean, ok := raw["blacklistClean"].(bool); ok {
			blacklistClean = explicitClean
		} else {
			blacklistClean = !blacklist.Degraded && blacklist.Listed == 0
		}
	} else if explicitClean, ok := raw["blacklistClean"].(bool); ok {
		blacklistClean = explicitClean
		if blacklistChecked == 0 {
			blacklistChecked = 1
		}
		if !blacklistClean && blacklistCount == 0 {
			blacklistCount = 1
		}
		blacklist = probe.IPBlacklistSummary{
			Total:  blacklistChecked,
			Clean:  blacklistChecked - blacklistCount,
			Listed: blacklistCount,
		}
	} else if hasFraudScore && fraudScore >= 0 {
		blacklistClean = fraudScore < 70
		blacklistChecked = 1
		if blacklistClean {
			blacklistCount = 0
			blacklist = probe.IPBlacklistSummary{Total: 1, Clean: 1, Listed: 0}
		} else {
			blacklistCount = 1
			blacklist = probe.IPBlacklistSummary{Total: 1, Clean: 0, Listed: 1}
		}
	} else {
		blacklist = probe.IPBlacklistSummary{Degraded: true}
	}

	unlock := make([]probe.UnlockStatus, 0, 6)
	if rawUnlockSlice, ok := raw["unlock"].([]any); ok && len(rawUnlockSlice) > 0 {
		for _, el := range rawUnlockSlice {
			m, ok := el.(map[string]any)
			if !ok {
				continue
			}
			svc := canonicalUnlockServiceName(mapStr(m, "service"))
			if svc == "" {
				continue
			}
			st := normalizeFlowUnlockStatus(m["status"])
			reg := strings.TrimSpace(mapStr(m, "region"))
			if reg == "" && st == "Unlocked" {
				reg = country
			}
			unlock = append(unlock, probe.UnlockStatus{
				Service: svc,
				Status:  st,
				Region:  reg,
				Detail:  strings.TrimSpace(mapStr(m, "detail")),
			})
		}
	} else if typedUnlock, ok := raw["unlock"].([]probe.UnlockStatus); ok && len(typedUnlock) > 0 {
		unlock = append(unlock, typedUnlock...)
	} else {
		nestedUnlock, _ := raw["unlock"].(map[string]any)
		type svcSpec struct {
			name string
			keys []string
		}
		specs := []svcSpec{
			{name: "ChatGPT", keys: []string{"chatgpt", "openai", "ChatGPT", "OpenAI"}},
			{name: "Claude", keys: []string{"claude", "Claude"}},
			{name: "Gemini", keys: []string{"gemini", "Gemini"}},
			{name: "Netflix", keys: []string{"netflix", "Netflix"}},
			{name: "YouTube", keys: []string{"youtube", "YouTube"}},
			{name: "Disney+", keys: []string{"disney", "disney+", "disneyplus", "Disney+"}},
		}
		for _, sp := range specs {
			var foundVal any
			found := false
			for _, k := range sp.keys {
				if v, ok := raw[k]; ok && v != nil {
					foundVal = v
					found = true
					break
				}
				if nestedUnlock != nil {
					if v, ok := nestedUnlock[k]; ok && v != nil {
						foundVal = v
						found = true
						break
					}
				}
			}
			if !found {
				continue
			}
			st := normalizeFlowUnlockStatus(foundVal)
			reg := ""
			if st == "Unlocked" {
				reg = country
			}
			unlock = append(unlock, probe.UnlockStatus{
				Service: sp.name,
				Status:  st,
				Region:  reg,
			})
		}
	}

	probedAt := cleanVal("probedAt", "collectedAt")
	if probedAt == "" {
		probedAt = now
	}
	rawSource := cleanVal("rawSource")
	if rawSource == "" {
		rawSource = "flow_v2"
	}

	return probe.IPQualityReport{
		IPv4:             cleanVal("ipv4", "ip", "publicIp"),
		IPv6:             cleanVal("ipv6"),
		ASN:              asn,
		Org:              org,
		Country:          country,
		Region:           region,
		City:             city,
		IPType:           ipType,
		UsageType:        usageType,
		IsNative:         isNativePtr,
		NativeLabel:      nativeLabel,
		RiskSources:      riskSources,
		Blacklist:        blacklist,
		BlacklistClean:   blacklistClean,
		BlacklistCount:   blacklistCount,
		BlacklistChecked: blacklistChecked,
		Unlock:           unlock,
		DegradedFields:   toCleanStringSlice(raw["degradedFields"]),
		DegradedSources:  toCleanStringSlice(raw["degradedSources"]),
		PrivacyMode:      true,
		RawSource:        rawSource,
		CollectedAt:      probedAt,
		ProbedAt:         probedAt,
		Error:            strings.TrimSpace(mapStr(raw, "error")),
	}
}

func fraudScoreToRiskLevel(score int) string {
	switch {
	case score < 0:
		return "unknown"
	case score >= 70:
		return "high"
	case score >= 30:
		return "medium"
	default:
		return "low"
	}
}

func canonicalUnlockServiceName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "openai", "chatgpt":
		return "ChatGPT"
	case "claude":
		return "Claude"
	case "gemini":
		return "Gemini"
	case "netflix":
		return "Netflix"
	case "youtube":
		return "YouTube"
	case "disney", "disney+", "disneyplus":
		return "Disney+"
	default:
		return strings.TrimSpace(raw)
	}
}

func normalizeFlowUnlockStatus(v any) string {
	switch tv := v.(type) {
	case bool:
		if tv {
			return "Unlocked"
		}
		return "Blocked"
	case string:
		low := strings.ToLower(strings.TrimSpace(tv))
		switch {
		case low == "true" || low == "yes" || low == "ok" || low == "unlocked" || strings.HasPrefix(low, "unlock"):
			return "Unlocked"
		case low == "false" || low == "no" || low == "blocked" || strings.HasPrefix(low, "block"):
			return "Blocked"
		default:
			return "Unknown"
		}
	default:
		return "Unknown"
	}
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

func buildAutoTagEntry(dim, rawLabel, now string) store.AutoTagEntry {
	trimmed := strings.TrimSpace(rawLabel)
	low := strings.ToLower(trimmed)

	if dim == store.AutoTagDimProbe {
		var state string
		switch {
		case low == "online" || trimmed == "探针在线" || low == "probe online":
			state = "online"
		case low == "offline" || trimmed == "探针离线" || low == "probe offline":
			state = "offline"
		case low == "pending_report" || trimmed == "探针待上报" || low == "probe pending" || low == "awaiting heartbeat":
			state = "pending_report"
		default:
			state = "needs_probe"
		}
		entry := probe.BuildProbeAutoTag(state, "flow_v2")
		if now != "" {
			entry.UpdatedAt = now
		}
		return entry
	}

	makeEntry := func(value, zh, en, tone string) store.AutoTagEntry {
		return store.AutoTagEntry{
			Value:     value,
			LabelZh:   zh,
			LabelEn:   en,
			Tone:      tone,
			Source:    "flow_v2",
			UpdatedAt: now,
		}
	}

	switch dim {
	case store.AutoTagDimNetEnv:
		switch {
		case trimmed == "独立IP" || low == "public_ip" || low == "dedicated" || low == "public ip" || low == "dedicated ip":
			return makeEntry("public_ip", "独立IP", "Public IP", "primary")
		case trimmed == "NAT主机" || trimmed == "NAT" || trimmed == "NAT共享" || low == "nat" || low == "nat host" || low == "nat shared":
			return makeEntry("nat", "NAT主机", "NAT Host", "warn")
		case trimmed == "纯IPv6" || low == "ipv6_only" || low == "ipv6 only":
			return makeEntry("ipv6_only", "纯IPv6", "IPv6 Only", "primary")
		case trimmed == "公网双栈" || low == "dual_stack" || low == "dual-stack":
			return makeEntry("dual_stack", "公网双栈", "Dual-Stack", "primary")
		case trimmed == "仅IPv4" || low == "ipv4_only" || low == "ipv4 only":
			return makeEntry("ipv4_only", "仅IPv4", "IPv4 Only", "neutral")
		case trimmed == "容器" || low == "container":
			return makeEntry("container", "容器", "Container", "neutral")
		case trimmed == "DNS异常" || low == "dns_warning" || low == "dns issue":
			return makeEntry("dns_warning", "DNS异常", "DNS Issue", "danger")
		}
	case store.AutoTagDimIPType:
		switch {
		case trimmed == "住宅原生" || trimmed == "家宽" || low == "residential" || low == "residential native":
			return makeEntry("residential", "住宅原生", "Residential", "success")
		case trimmed == "原生IP" || low == "native" || low == "native ip":
			return makeEntry("native", "原生IP", "Native IP", "success")
		case trimmed == "广播IP" || low == "broadcast" || low == "broadcast ip":
			return makeEntry("broadcast", "广播IP", "Broadcast IP", "warn")
		case trimmed == "机房IP" || low == "datacenter" || low == "hosting" || low == "datacenter ip":
			return makeEntry("datacenter", "机房IP", "Datacenter IP", "neutral")
		}
	case store.AutoTagDimIPRisk:
		switch {
		case trimmed == "低风险" || trimmed == "低风控" || low == "low" || low == "low risk":
			return makeEntry("low", "低风控", "Low Risk", "success")
		case trimmed == "中风险" || trimmed == "中风控" || low == "medium" || low == "medium risk":
			return makeEntry("medium", "中风控", "Medium Risk", "warn")
		case trimmed == "高风险" || trimmed == "高风控" || low == "high" || low == "high risk":
			return makeEntry("high", "高风控", "High Risk", "danger")
		}
	case store.AutoTagDimUnlock:
		switch {
		case trimmed == "AI+流媒体解锁" || trimmed == "全解锁" || low == "full" || low == "ai_streaming" || low == "full unlock" || low == "ai & streaming":
			return makeEntry("full", "AI+流媒体解锁", "AI & Streaming", "primary")
		case trimmed == "AI解锁" || low == "ai_only" || low == "ai unlock":
			return makeEntry("ai_only", "AI解锁", "AI Unlock", "primary")
		case trimmed == "流媒体解锁" || low == "streaming_only" || low == "streaming" || low == "streaming unlock":
			return makeEntry("streaming_only", "流媒体解锁", "Streaming Unlock", "primary")
		case trimmed == "基础连通" || low == "basic" || low == "basic access":
			return makeEntry("basic", "基础连通", "Basic Access", "neutral")
		case trimmed == "流媒体受限" || low == "restricted":
			return makeEntry("restricted", "流媒体受限", "Restricted", "warn")
		}
	case store.AutoTagDimSpeed:
		switch {
		case trimmed == "高速" || low == "fast":
			return makeEntry("fast", "高速", "Fast", "success")
		case trimmed == "中速" || low == "medium":
			return makeEntry("usable", "中速", "Medium", "primary")
		case trimmed == "可用" || low == "usable":
			return makeEntry("usable", "可用", "Usable", "primary")
		case trimmed == "低速":
			return makeEntry("slow", "低速", "Slow", "warn")
		case trimmed == "偏慢" || low == "slow":
			return makeEntry("slow", "偏慢", "Slow", "warn")
		}
	}

	tone := "neutral"
	if strings.Contains(trimmed, "解锁") || strings.Contains(low, "unlock") {
		tone = "primary"
	}
	return makeEntry(low, trimmed, trimmed, tone)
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

func (a flowSubscriptionAdapter) LookupHostPublicPorts(ctx context.Context, hostID string) map[string]int {
	if a.deps == nil || a.deps.Store == nil {
		return nil
	}
	cleanHostID := strings.TrimSpace(hostID)
	if cleanHostID == "" {
		return nil
	}
	nodes, err := a.deps.Store.ListProxyNodesByHost(ctx, cleanHostID)
	if err != nil || len(nodes) == 0 {
		return nil
	}
	out := make(map[string]int, len(nodes))
	for _, n := range nodes {
		if !strings.EqualFold(strings.TrimSpace(n.SourceType), "self_hosted") {
			continue
		}
		if n.Port <= 0 || n.Port > 65535 {
			continue
		}
		proto := strings.ToLower(strings.TrimSpace(n.Protocol))
		if proto == "" {
			continue
		}
		if _, exists := out[proto]; !exists || n.IsPrimary {
			out[proto] = n.Port
		}
	}
	return out
}

func (a flowSubscriptionAdapter) UpsertFlowNode(ctx context.Context, hostID string, nodePayload map[string]any) (map[string]any, error) {
	if a.deps == nil || a.deps.Subscription == nil {
		return nil, errors.New("subscription manager unavailable")
	}
	cleanHostID := strings.TrimSpace(hostID)
	hostName := strings.TrimSpace(mapStr(nodePayload, "hostName"))
	publicHost := strings.TrimSpace(mapStr(nodePayload, "publicHost"))
	region := strings.TrimSpace(mapStr(nodePayload, "region"))
	ipQualitySummary := strings.TrimSpace(mapStr(nodePayload, "ipQualitySummary"))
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
			if ipQualitySummary == "" {
				ipQualitySummary = buildIPQualitySummaryFromProbeJSON(hr.ProbeJSON)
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
	if recPrimary == "hy2" {
		recPrimary = "hysteria2"
	}
	vlessPort := mapInt(nodePayload, "vlessPublicPort")
	if vlessPort <= 0 {
		vlessPort = mapInt(nodePayload, "vlessPort")
	}
	anytlsPort := mapInt(nodePayload, "anytlsPublicPort")
	if anytlsPort <= 0 {
		anytlsPort = mapInt(nodePayload, "anytlsPort")
	}
	hy2Port := mapInt(nodePayload, "hy2PublicPort")
	if hy2Port <= 0 {
		hy2Port = mapInt(nodePayload, "hy2Port")
	}
	realityServer := strings.TrimSpace(mapStr(nodePayload, "realityServer"))
	realityPub := strings.TrimSpace(mapStr(nodePayload, "realityPublicKey"))
	realityShort := strings.TrimSpace(mapStr(nodePayload, "realityShortId"))

	vlessSNI := firstNonEmptyStr(mapStr(nodePayload, "vlessSni"), realityServer)
	vlessPub := firstNonEmptyStr(mapStr(nodePayload, "vlessRealityPublicKey"), realityPub)
	vlessShort := firstNonEmptyStr(mapStr(nodePayload, "vlessRealityShortId"), realityShort)
	vlessFlow := strings.TrimSpace(mapStr(nodePayload, "vlessFlow"))
	if vlessFlow == "" {
		if mapBool(nodePayload, "vlessFlowExplicit") {
			vlessFlow = "none"
		} else if _, hasFlow := nodePayload["vlessFlow"]; hasFlow {
			vlessFlow = "none"
		} else {
			vlessFlow = "xtls-rprx-vision"
		}
	}

	anytlsSNI := firstNonEmptyStr(mapStr(nodePayload, "anytlsSni"), realityServer)
	anytlsPub := strings.TrimSpace(mapStr(nodePayload, "anytlsRealityPublicKey"))
	anytlsShort := strings.TrimSpace(mapStr(nodePayload, "anytlsRealityShortId"))
	if rawAR, hasAR := nodePayload["anytlsReality"]; hasAR && rawAR != nil {
		if anyToBool(rawAR) {
			anytlsPub = firstNonEmptyStr(anytlsPub, realityPub)
			anytlsShort = firstNonEmptyStr(anytlsShort, realityShort)
		} else {
			anytlsPub = ""
			anytlsShort = ""
		}
	} else if anytlsPub == "" && anytlsShort == "" {
		anytlsPub = realityPub
		anytlsShort = realityShort
	}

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
				Flow:             vlessFlow,
				RealityServer:    vlessSNI,
				RealityPublicKey: vlessPub,
				RealityShortID:   vlessShort,
				IsPrimary:        recPrimary == "vless",
				Region:           region,
				Tier:             "quality",
				IPQualitySummary: ipQualitySummary,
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
				RealityServer:    anytlsSNI,
				RealityPublicKey: anytlsPub,
				RealityShortID:   anytlsShort,
				IsPrimary:        recPrimary == "anytls",
				Region:           region,
				Tier:             "quality",
				IPQualitySummary: ipQualitySummary,
			})
		}
	}
	if hy2Port > 0 && strings.TrimSpace(mapStr(nodePayload, "hy2PassRef")) != "" {
		hy2PassVal, err := resolveRef(mapStr(nodePayload, "hy2PassRef"))
		if err != nil {
			return nil, fmt.Errorf("resolve hy2PassRef: %w", err)
		}
		if hy2PassVal != "" {
			hy2SNI := firstNonEmptyStr(mapStr(nodePayload, "hy2Sni"), "www.bing.com")
			specs = append(specs, subscription.SelfHostedNodeSpec{
				Name:             hostName + "-Hysteria2",
				Protocol:         "hysteria2",
				Server:           publicHost,
				Port:             hy2Port,
				Password:         hy2PassVal,
				RealityServer:    hy2SNI,
				CertPEM:          strings.TrimSpace(mapStr(nodePayload, "hy2CertPem")),
				CertSHA256:       strings.TrimSpace(mapStr(nodePayload, "hy2CertSha256")),
				IsPrimary:        recPrimary == "hysteria2",
				Region:           region,
				Tier:             "quality",
				IPQualitySummary: ipQualitySummary,
			})
		}
	}
	if len(specs) == 0 {
		return nil, errors.New("no valid protocol specs found in nodePayload")
	}
	hasPrimary := false
	for _, sp := range specs {
		if sp.IsPrimary {
			hasPrimary = true
			break
		}
	}
	if !hasPrimary {
		specs[0].IsPrimary = true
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
				mbps = mapFloat(pm, "multiMbps")
			}
			if mbps <= 0 {
				mbps = mapFloat(pm, "singleStreamMbps")
			}
			if mbps <= 0 {
				mbps = mapFloat(pm, "singleMbps")
			}
			rtt := int(mapFloat(pm, "ttfbMs"))
			if rtt <= 0 {
				rtt = int(mapFloat(pm, "latencyMs"))
			}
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

	// Persist onboarding speedtest_v2 runs into speedtest_runs history so Speedtest workbench immediately reflects them.
	if a.deps.Store != nil {
		if v2Map, ok := nodePayload["v2Results"].(map[string]probe.SpeedtestV2Result); ok && len(v2Map) > 0 {
			nowStr := time.Now().UTC().Format(time.RFC3339Nano)
			for _, n := range nodes {
				v2Res, exists := v2Map[strings.ToLower(strings.TrimSpace(n.Protocol))]
				if !exists {
					continue
				}
				pingsBytes, _ := json.Marshal(nonNilFloats(v2Res.Pings))
				downBytes, _ := json.Marshal(nonNilFloats(v2Res.DownTrend))
				upBytes, _ := json.Marshal(nonNilFloats(v2Res.UpTrend))
				mode := v2Res.Mode
				if mode == "" {
					mode = probe.SpeedtestModeSingle
				}
				tg := v2Res.TargetGroup
				if tg == "" {
					tg = probe.SpeedtestTargetCloudflare
				}
				_, _ = a.deps.Store.InsertSpeedtestRun(ctx, a.deps.Vault, store.SpeedtestRunRecord{
					NodeID:            n.ID,
					NodeName:          n.Name,
					HostID:            cleanHostID,
					SourceType:        n.SourceType,
					Protocol:          n.Protocol,
					ChainSummary:      fmt.Sprintf("%s (%s)", n.Name, strings.ToUpper(n.Protocol)),
					TriggerSource:     "flow_onboarding",
					Mode:              mode,
					TargetGroup:       tg,
					UploadEnabled:     v2Res.UploadEnabled,
					PhysicalNIC:       v2Res.PhysicalNIC,
					PhysicalIP:        v2Res.PhysicalIP,
					Reachable:         v2Res.Reachable,
					IdleRTTMs:         v2Res.IdleRTTMs,
					JitterMs:          v2Res.JitterMs,
					LossPct:           v2Res.LossPct,
					ColdTTFBMs:        v2Res.ColdTTFBMs,
					WarmTTFBMs:        v2Res.WarmTTFBMs,
					SustainedDownMbps: v2Res.SustainedDownMbps,
					LoadedDownRTTMs:   v2Res.LoadedDownRTTMs,
					SustainedUpMbps:   v2Res.SustainedUpMbps,
					LoadedUpRTTMs:     v2Res.LoadedUpRTTMs,
					BytesUsed:         v2Res.BytesUsed,
					DurationMs:        v2Res.DurationMs,
					PingsJSON:         string(pingsBytes),
					DownTrendJSON:     string(downBytes),
					UpTrendJSON:       string(upBytes),
					Error:             v2Res.Error,
					CreatedAt:         nowStr,
				})
				rttInt := int(math.Round(v2Res.IdleRTTMs))
				if rttInt <= 0 && v2Res.ColdTTFBMs > 0 {
					rttInt = v2Res.ColdTTFBMs
				}
				_ = a.deps.Store.UpdateProxyNodeSpeedtestMetrics(ctx, n.ID, v2Res.Reachable, rttInt, v2Res.SustainedDownMbps, nowStr)
			}
			a.deps.Emit("subscription:updated", map[string]any{"kind": "node", "action": "speedtest", "hostId": cleanHostID})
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

func buildIPQualitySummaryFromProbeJSON(probeJSON string) string {
	trimmed := strings.TrimSpace(probeJSON)
	if trimmed == "" || trimmed == "{}" {
		return ""
	}
	var snap struct {
		IPQuality *probe.IPQualityReport `json:"ipQuality"`
	}
	if err := json.Unmarshal([]byte(trimmed), &snap); err != nil || snap.IPQuality == nil {
		return ""
	}
	ipq := snap.IPQuality
	var parts []string

	label := ""
	switch strings.ToLower(strings.TrimSpace(ipq.UsageType)) {
	case "residential":
		label = "Residential"
	default:
		if (ipq.IsNative != nil && *ipq.IsNative) || strings.EqualFold(ipq.IPType, "native") {
			label = "Native"
		} else if (ipq.IsNative != nil && !*ipq.IsNative) || strings.EqualFold(ipq.IPType, "broadcast") {
			label = "Broadcast"
		} else if strings.EqualFold(ipq.UsageType, "datacenter") || strings.EqualFold(ipq.UsageType, "hosting") {
			label = "Datacenter"
		}
	}
	loc := firstNonEmptyStr(ipq.Country, ipq.Region)
	if label != "" && loc != "" {
		parts = append(parts, label+" "+loc)
	} else if label != "" {
		parts = append(parts, label)
	} else if loc != "" {
		parts = append(parts, loc)
	}

	bestScore := -1
	for _, src := range ipq.RiskSources {
		if !src.Degraded && src.Score >= 0 {
			bestScore = src.Score
			break
		}
	}
	if bestScore >= 0 {
		parts = append(parts, fmt.Sprintf("Risk %d", bestScore))
	}
	return strings.Join(parts, " · ")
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
		if a.deps.SpeedtestSvc != nil {
			a.deps.SpeedtestSvc.WaitForNICIdle(ctx, 30*time.Second)
		}
		v = a.deps.Vault
		if dataDir == "" {
			dataDir = a.deps.Paths.DataDir
		}
	}

	targets := make([]probe.SpeedtestProtocolTarget, 0, 3)
	if req.VLESSPort > 0 && strings.TrimSpace(req.VLESSUUIDRef) != "" {
		targets = append(targets, probe.SpeedtestProtocolTarget{
			Protocol:         "vless",
			Host:             req.PublicHost,
			Port:             req.VLESSPort,
			Flow:             req.VLESSFlow,
			FlowExplicit:     req.VLESSFlowExplicit,
			ServerName:       firstNonEmptyStr(req.VLESSSNI, req.RealityServer),
			RealityPublicKey: firstNonEmptyStr(req.VLESSRealityPublicKey, req.RealityPublicKey),
			RealityShortID:   firstNonEmptyStr(req.VLESSRealityShortID, req.RealityShortID),
			UUIDSecretRef:    req.VLESSUUIDRef,
			NodeName:         req.HostName,
		})
	}
	if req.AnyTLSPort > 0 && strings.TrimSpace(req.AnyTLSPassRef) != "" {
		anytlsPub := strings.TrimSpace(req.AnyTLSRealityPublicKey)
		anytlsSid := strings.TrimSpace(req.AnyTLSRealityShortID)
		if req.AnyTLSReality != nil {
			if *req.AnyTLSReality {
				anytlsPub = firstNonEmptyStr(anytlsPub, req.RealityPublicKey)
				anytlsSid = firstNonEmptyStr(anytlsSid, req.RealityShortID)
			} else {
				anytlsPub = ""
				anytlsSid = ""
			}
		} else if anytlsPub == "" && anytlsSid == "" {
			anytlsPub = strings.TrimSpace(req.RealityPublicKey)
			anytlsSid = strings.TrimSpace(req.RealityShortID)
		}
		hasReality := anytlsPub != "" && anytlsSid != ""
		targets = append(targets, probe.SpeedtestProtocolTarget{
			Protocol:          "anytls",
			Host:              req.PublicHost,
			Port:              req.AnyTLSPort,
			ServerName:        firstNonEmptyStr(req.AnyTLSSNI, req.RealityServer),
			RealityPublicKey:  anytlsPub,
			RealityShortID:    anytlsSid,
			PasswordSecretRef: req.AnyTLSPassRef,
			Insecure:          !hasReality,
			NodeName:          req.HostName,
		})
	}
	if req.Hy2Port > 0 && strings.TrimSpace(req.Hy2PassRef) != "" {
		hy2Cert := strings.TrimSpace(req.Hy2CertPEM)
		targets = append(targets, probe.SpeedtestProtocolTarget{
			Protocol:          "hysteria2",
			Host:              req.PublicHost,
			Port:              req.Hy2Port,
			ServerName:        firstNonEmptyStr(req.Hy2SNI, "www.bing.com"),
			CertPEM:           hy2Cert,
			CertSHA256:        strings.TrimSpace(req.Hy2CertSHA256),
			PasswordSecretRef: req.Hy2PassRef,
			Insecure:          hy2Cert == "",
			NodeName:          req.HostName,
		})
	}

	customBin := ""
	if a.deps != nil && a.deps.Config != nil {
		customBin = strings.TrimSpace(a.deps.Config.Get().LocalProxy.CustomBinPath)
	}

	// Prefer the unified local SpeedtestService (speed.skk.moe 1:1 v2 engine + single-flight NIC worker)
	// whenever available and no legacy v1 unit-test mock runner is installed.
	if a.deps != nil && a.deps.SpeedtestSvc != nil && !probe.HasSpeedtestRunnerForTest() {
		return a.runManagedSpeedtestViaV2Service(ctx, v, req, targets, dataDir, customBin)
	}

	if a.deps != nil && !probe.HasSpeedtestRunnerForTest() {
		if dlErr := a.deps.ensureManagedSingBoxForSpeedtest(ctx, dataDir, customBin); dlErr != nil {
			return flow.ManagedSpeedtestResult{}, dlErr
		}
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
			"latencyMs":        r.TTFBMs,
			"singleMbps":       r.SingleStreamMbps,
			"multiMbps":        r.ConcurrentMbps,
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
		case "hysteria2", "hy2":
			out.Hy2URI = sn.ShareURI
		}
		if sn.Recommended && sn.QRPayload != "" {
			out.QRPayload = sn.QRPayload
		}
	}
	if out.QRPayload == "" {
		if out.AnyTLSURI != "" {
			out.QRPayload = out.AnyTLSURI
		} else if out.VLESSURI != "" {
			out.QRPayload = out.VLESSURI
		} else if out.Hy2URI != "" {
			out.QRPayload = out.Hy2URI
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

func (a flowProbeAdapter) runManagedSpeedtestViaV2Service(
	ctx context.Context,
	v *vault.Vault,
	req flow.ManagedSpeedtestRequest,
	targets []probe.SpeedtestProtocolTarget,
	dataDir string,
	customBin string,
) (flow.ManagedSpeedtestResult, error) {
	if len(targets) == 0 {
		return flow.ManagedSpeedtestResult{}, errors.New("no protocol targets supplied for managed speedtest")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	out := flow.ManagedSpeedtestResult{
		Protocols: make([]map[string]any, 0, len(targets)),
		Details: map[string]any{
			"engine": "speedtest-v2",
		},
	}

	v2Results := make(map[string]probe.SpeedtestV2Result, len(targets))
	hostProbeResults := make([]probe.SpeedtestProtocolResult, 0, len(targets))
	shareByProto := make(map[string]string, len(targets))
	summaryParts := make([]string, 0, len(targets))

	bestProto := ""
	bestScore := -1.0
	bestMbps := 0.0
	bestLat := 0.0
	physNIC := ""
	physIP := ""
	tunVerified := false

	for _, rawTgt := range targets {
		tgt, _, rerr := probe.ResolveProtocolTargetSecrets(ctx, v, rawTgt)
		if rerr != nil {
			errMsg := a.deps.scrubErr(rerr).Error()
			protoName := strings.ToLower(strings.TrimSpace(rawTgt.Protocol))
			out.Protocols = append(out.Protocols, map[string]any{
				"protocol":  protoName,
				"port":      rawTgt.Port,
				"reachable": false,
				"ttfbMs":    -1,
				"latencyMs": -1,
				"error":     errMsg,
			})
			hostProbeResults = append(hostProbeResults, probe.SpeedtestProtocolResult{
				Protocol: protoName,
				Host:     probe.CanonicalizeHost(rawTgt.Host),
				Port:     rawTgt.Port,
				TTFBMs:   -1,
				Error:    errMsg,
			})
			summaryParts = append(summaryParts, fmt.Sprintf("%s=unreachable", strings.ToUpper(protoName)))
			continue
		}

		var fatalErr error
		func() {
			defer func() {
				tgt.UUID = ""
				tgt.Password = ""
			}()

			nodeName := strings.TrimSpace(tgt.NodeName)
			if nodeName == "" {
				nodeName = strings.TrimSpace(req.HostName)
			}
			if nodeName == "" {
				nodeName = tgt.Host
			}
			fullURI, _ := probe.BuildProtocolShareURIs(tgt, nodeName)
			if fullURI != "" {
				shareByProto[tgt.Protocol] = fullURI
				switch tgt.Protocol {
				case "vless":
					out.VLESSURI = fullURI
				case "anytls":
					out.AnyTLSURI = fullURI
				case "hysteria2", "hy2":
					out.Hy2URI = fullURI
				}
			}

			if !probe.CanBuildSingBoxOutbound(tgt) {
				errMsg := fmt.Sprintf("incomplete %s credentials or endpoint parameters for sing-box outbound", tgt.Protocol)
				out.Protocols = append(out.Protocols, map[string]any{
					"protocol":  tgt.Protocol,
					"port":      tgt.Port,
					"reachable": false,
					"ttfbMs":    -1,
					"latencyMs": -1,
					"error":     errMsg,
				})
				hostProbeResults = append(hostProbeResults, probe.SpeedtestProtocolResult{
					Protocol: tgt.Protocol,
					Host:     tgt.Host,
					Port:     tgt.Port,
					TTFBMs:   -1,
					Error:    errMsg,
				})
				summaryParts = append(summaryParts, fmt.Sprintf("%s=unreachable", strings.ToUpper(tgt.Protocol)))
				return
			}

			label := probe.FormatProtocolNodeLabel(nodeName, tgt.Protocol)
			v2Res, v2Err := a.deps.SpeedtestSvc.RunAdHocProtocolSpeedtest(ctx, probe.SpeedtestV2Request{
				NodeID:            fmt.Sprintf("onboarding:%s:%s", req.HostID, tgt.Protocol),
				NodeName:          label,
				HostID:            req.HostID,
				Protocol:          tgt.Protocol,
				EntryServer:       tgt.Host,
				ChainSummary:      fmt.Sprintf("%s (%s)", label, strings.ToUpper(tgt.Protocol)),
				TriggerSource:     "flow_onboarding",
				Mode:              probe.SpeedtestModeSingle,
				TargetGroup:       probe.SpeedtestTargetCloudflare,
				UploadEnabled:     false,
				DataDir:           dataDir,
				CustomSingBoxPath: customBin,
				PreferredNIC:      req.PreferredNIC,
				CompileConfig: func(cctx context.Context, socksPort int, nicName string, localIP net.IP) ([]byte, []string, error) {
					return probe.BuildIsolatedSingBoxConfigJSON(cctx, tgt, socksPort, nicName, localIP)
				},
			})
			if errors.Is(v2Err, probe.ErrManagedSingBoxMissing) || (v2Err != nil && ctx.Err() != nil) {
				fatalErr = v2Err
				return
			}

			if v2Res.PhysicalNIC != "" && physNIC == "" {
				physNIC = v2Res.PhysicalNIC
			}
			if v2Res.PhysicalIP != "" && physIP == "" {
				physIP = v2Res.PhysicalIP
			}
			if v2Res.TunBypassVerified {
				tunVerified = true
			}

			v2Results[tgt.Protocol] = v2Res

			errMsg := strings.TrimSpace(v2Res.Error)
			if errMsg == "" && v2Err != nil {
				errMsg = a.deps.scrubErr(v2Err).Error()
			}
			downMbps := math.Round(v2Res.SustainedDownMbps*10) / 10
			rttMs := int(math.Round(v2Res.IdleRTTMs))
			if rttMs <= 0 && v2Res.ColdTTFBMs > 0 {
				rttMs = v2Res.ColdTTFBMs
			}
			if !v2Res.Reachable {
				rttMs = -1
			}
			bbDownMs := 0.0
			if v2Res.LoadedDownRTTMs > 0 && v2Res.IdleRTTMs > 0 {
				bbDownMs = math.Max(0, math.Round((v2Res.LoadedDownRTTMs-v2Res.IdleRTTMs)*10)/10)
			}

			if v2Res.Reachable {
				out.Reachable = true
				score := downMbps
				if score <= 0 && rttMs > 0 {
					score = 1000.0 / float64(rttMs)
				}
				if score > bestScore {
					bestScore = score
					bestProto = tgt.Protocol
					bestMbps = downMbps
					if v2Res.IdleRTTMs > 0 {
						bestLat = math.Round(v2Res.IdleRTTMs*10) / 10
					} else {
						bestLat = float64(rttMs)
					}
				}
				if downMbps > 0 {
					summaryParts = append(summaryParts, fmt.Sprintf("%s=%dms/%.1fMbps", strings.ToUpper(tgt.Protocol), rttMs, downMbps))
				} else {
					summaryParts = append(summaryParts, fmt.Sprintf("%s=%dms", strings.ToUpper(tgt.Protocol), rttMs))
				}
			} else {
				summaryParts = append(summaryParts, fmt.Sprintf("%s=unreachable", strings.ToUpper(tgt.Protocol)))
			}

			out.Protocols = append(out.Protocols, map[string]any{
				"protocol":          tgt.Protocol,
				"port":              tgt.Port,
				"reachable":         v2Res.Reachable,
				"ttfbMs":            rttMs,
				"latencyMs":         rttMs,
				"idleRttMs":         math.Round(v2Res.IdleRTTMs*10) / 10,
				"jitterMs":          math.Round(v2Res.JitterMs*10) / 10,
				"lossPct":           math.Round(v2Res.LossPct*10) / 10,
				"coldTtfbMs":        v2Res.ColdTTFBMs,
				"loadedDownRttMs":   math.Round(v2Res.LoadedDownRTTMs*10) / 10,
				"bufferbloatDownMs": bbDownMs,
				"singleMbps":        downMbps,
				"multiMbps":         downMbps,
				"singleStreamMbps":  downMbps,
				"concurrentMbps":    downMbps,
				"recommended":       false,
				"error":             errMsg,
			})
			hostProbeResults = append(hostProbeResults, probe.SpeedtestProtocolResult{
				Protocol:         tgt.Protocol,
				Host:             tgt.Host,
				Port:             tgt.Port,
				Reachable:        v2Res.Reachable,
				TTFBMs:           rttMs,
				SingleStreamMbps: downMbps,
				SingleMbps:       downMbps,
				ConcurrentMbps:   downMbps,
				MultiMbps:        downMbps,
				Error:            errMsg,
			})
		}()
		if fatalErr != nil {
			return flow.ManagedSpeedtestResult{}, fatalErr
		}
	}

	if bestProto != "" {
		out.RecommendedPrimary = bestProto
		for i := range out.Protocols {
			if strings.EqualFold(mapStr(out.Protocols[i], "protocol"), bestProto) && anyToBool(out.Protocols[i]["reachable"]) {
				out.Protocols[i]["recommended"] = true
				break
			}
		}
		for i := range hostProbeResults {
			if strings.EqualFold(hostProbeResults[i].Protocol, bestProto) && hostProbeResults[i].Reachable {
				hostProbeResults[i].Recommended = true
				break
			}
		}
		if uri := shareByProto[bestProto]; uri != "" {
			out.QRPayload = uri
		}
	}
	if out.QRPayload == "" {
		if out.AnyTLSURI != "" {
			out.QRPayload = out.AnyTLSURI
		} else if out.VLESSURI != "" {
			out.QRPayload = out.VLESSURI
		} else if out.Hy2URI != "" {
			out.QRPayload = out.Hy2URI
		}
	}

	out.PhysicalNIC = physNIC
	out.TunBypassVerified = tunVerified
	out.DownloadMbps = bestMbps
	out.LatencyMs = bestLat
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

	nicTag := "direct"
	if physNIC != "" && physIP != "" {
		nicTag = fmt.Sprintf("%s/%s", physNIC, physIP)
	} else if physNIC != "" {
		nicTag = physNIC
	}
	out.Summary = fmt.Sprintf("[speedtest-v2 | %s] %s", nicTag, strings.Join(summaryParts, ", "))
	out.Details["physicalIp"] = physIP
	out.Details["v2Results"] = v2Results

	if a.deps != nil && a.deps.Store != nil && strings.TrimSpace(req.HostID) != "" {
		probeRep := probe.SpeedtestV1Report{
			HostID:            strings.TrimSpace(req.HostID),
			PhysicalNicName:   physNIC,
			PhysicalLocalIP:   physIP,
			TunBypassVerified: tunVerified,
			RunnerMode:        "speedtest-v2",
			Results:           hostProbeResults,
			Protocols:         append([]probe.SpeedtestProtocolResult(nil), hostProbeResults...),
			RecommendedProto:  bestProto,
			Degraded:          !tunVerified,
			Summary:           out.Summary,
			TestedAt:          now,
			ProbedAt:          now,
		}
		_, _ = a.deps.Store.MergeHostProbeDimensions(
			ctx, a.deps.Vault, req.HostID, "", -1, "",
			map[string]any{"speedtest": probeRep}, -1,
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

func (a flowProbeAdapter) RunNodeSpeedtestBatch(ctx context.Context, req flow.FlowNodeSpeedtestRequest) (flow.FlowNodeSpeedtestResult, error) {
	if a.deps == nil || a.deps.SpeedtestSvc == nil || a.deps.Store == nil {
		return flow.FlowNodeSpeedtestResult{}, errors.New("speedtest service unavailable")
	}
	mode := normalizeSpeedtestMode(req.Mode)
	targetIDs := make([]string, 0)
	seen := make(map[string]bool)
	addID := func(id string) {
		c := strings.TrimSpace(id)
		if c != "" && !seen[c] {
			seen[c] = true
			targetIDs = append(targetIDs, c)
		}
	}
	for _, nid := range req.NodeIDs {
		addID(nid)
	}
	if len(targetIDs) == 0 {
		allNodes, err := a.deps.Store.ListProxyNodes(ctx)
		if err != nil {
			return flow.FlowNodeSpeedtestResult{}, err
		}
		hostSet := make(map[string]bool)
		if hid := strings.TrimSpace(req.HostID); hid != "" && hid != "local" {
			hostSet[hid] = true
		}
		for _, hid := range req.HostIDs {
			if c := strings.TrimSpace(hid); c != "" && c != "local" {
				hostSet[c] = true
			}
		}
		for _, n := range allNodes {
			if n.Status == "disabled" || n.Status == "dead" || n.Tier == "disabled" {
				continue
			}
			if len(hostSet) > 0 {
				if hostSet[n.HostID] {
					addID(n.ID)
				}
				continue
			}
			if n.SourceType == "self_hosted" {
				addID(n.ID)
			}
		}
	}

	out := flow.FlowNodeSpeedtestResult{
		Mode:       mode,
		TotalNodes: len(targetIDs),
		Items:      make([]flow.FlowNodeSpeedtestItem, 0, len(targetIDs)),
	}
	for _, nid := range targetIDs {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		trig := strings.TrimSpace(req.TriggerSource)
		if trig == "" {
			trig = "flow"
		}
		dto, _ := a.deps.SpeedtestSvc.RunSpeedtestContext(ctx, RunSpeedtestRequest{
			NodeID:         nid,
			Mode:           mode,
			TargetGroup:    req.TargetGroup,
			CustomProbeURL: req.CustomProbeURL,
			UploadEnabled:  req.UploadEnabled,
			TriggerSource:  trig,
			QuotaBreakPct:  req.QuotaBreakPct,
		})
		if dto.SkippedQuota {
			out.Skipped++
		} else if dto.Reachable {
			out.Reachable++
		}
		out.Items = append(out.Items, flow.FlowNodeSpeedtestItem{
			NodeID:            dto.NodeID,
			NodeName:          dto.NodeName,
			HostID:            dto.HostID,
			Protocol:          dto.Protocol,
			Mode:              dto.Mode,
			Reachable:         dto.Reachable,
			SkippedQuota:      dto.SkippedQuota,
			IdleRTTMs:         dto.IdleRTTMs,
			JitterMs:          dto.JitterMs,
			LossPct:           dto.LossPct,
			SustainedDownMbps: dto.SustainedDownMbps,
			BufferbloatDownMs: dto.BufferbloatDownMs,
			SustainedUpMbps:   dto.SustainedUpMbps,
			BytesUsed:         dto.BytesUsed,
			Error:             dto.Error,
		})
	}
	out.Summary = fmt.Sprintf("Single-flight speedtest (%s): %d/%d reachable, %d quota-skipped", strings.ToUpper(mode), out.Reachable, out.TotalNodes, out.Skipped)
	return out, nil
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
	if a.deps.FlowSvc != nil {
		a.deps.FlowSvc.ensureBuiltinRunbookMaterialized(ctx, slug)
	}

	// Security invariant (pre-v16 origin:imported anti-laundering): BEFORE rewriting origin:agent,
	// check whether an existing flow on disk is an unreviewed import (including pre-v16 folders with
	// 0 rows in flow_trust). If so, lock sticky import_reviewed=0 permanently until explicit human TrustFlow!
	lockUnreviewedImport := false
	if prevDet, perr := a.deps.FlowRepo.GetFlow(slug); perr == nil && prevDet.Spec.Origin == flow.OriginImported {
		if a.deps.Store == nil {
			lockUnreviewedImport = true
		} else if tr, terr := a.deps.Store.GetFlowTrust(ctx, slug); terr != nil || !tr.ImportReviewed {
			lockUnreviewedImport = true
		}
	}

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
	// Record app-mediated Agent provenance (preserving or locking sticky import_reviewed=0!).
	if a.deps.Store != nil {
		var importReviewedPtr *bool
		if lockUnreviewedImport {
			unreviewed := false
			importReviewedPtr = &unreviewed
		}
		_ = a.deps.Store.RecordFlowAppWrite(ctx, slug, det.Summary.CodeDigest, flow.AppActorAgent, importReviewedPtr)
	}
	a.deps.Emit("flow:updated", map[string]any{"slug": slug, "action": "upsert", "codeDigest": det.Summary.CodeDigest})
	return toJSONMap(det)
}

func (a flowAgentPortAdapter) UndoLastFlowChange(ctx context.Context, slug string) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	full, err := a.deps.FlowSvc.undoFlowChange(ctx, slug, flow.AppActorAgent)
	if err != nil {
		return nil, err
	}
	return toJSONMap(full)
}

func (a flowAgentPortAdapter) GetTrustDiff(ctx context.Context, slug string) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowRunner == nil {
		return nil, errors.New("flow runner unavailable")
	}
	diff, _, err := a.deps.FlowRunner.CheckTrustWithOptions(ctx, slug, 0, "", false)
	if err != nil {
		return nil, err
	}
	return toJSONMap(diff)
}

// EvaluateFlowRun resolves effective target hosts & saved binding hosts and runs the
// deterministic 3-tier flow risk classifier (with AllowBuiltinTemplateTrust=false for Agent dispatch).
func (a flowAgentPortAdapter) EvaluateFlowRun(ctx context.Context, req agent.FlowAgentRunRequest) (agent.FlowRunEvaluation, error) {
	if a.deps == nil || a.deps.FlowRunner == nil {
		return agent.FlowRunEvaluation{}, errors.New("flow runner unavailable")
	}
	slug := strings.TrimSpace(req.Slug)
	if a.deps.FlowSvc != nil {
		a.deps.FlowSvc.ensureBuiltinRunbookMaterialized(ctx, slug)
	}

	var resolvedHostIDs []string
	if hosts, herr := a.deps.FlowRunner.ResolveTargetHosts(ctx, slug, req.HostIDs, req.RetryRunID); herr == nil {
		for _, h := range hosts {
			if strings.TrimSpace(h.ID) != "" {
				resolvedHostIDs = append(resolvedHostIDs, h.ID)
			}
		}
	} else if errors.Is(herr, flow.ErrFlowInvalid) {
		resolvedHostIDs = append([]string(nil), req.HostIDs...)
	} else if errors.Is(herr, store.ErrHostNotFound) && len(req.HostIDs) == 0 {
		resolvedHostIDs = nil
	} else {
		return agent.FlowRunEvaluation{}, herr
	}

	var boundHostIDs []string
	if bHosts, berr := a.deps.FlowRunner.ResolveTargetHosts(ctx, slug, nil, ""); berr == nil {
		for _, h := range bHosts {
			if strings.TrimSpace(h.ID) != "" && h.ID != "local" {
				boundHostIDs = append(boundHostIDs, h.ID)
			}
		}
	}

	hostCount := len(resolvedHostIDs)
	if hostCount <= 0 {
		hostCount = 1
	}
	diff, risk, err := a.deps.FlowRunner.CheckTrustWithOptions(ctx, slug, hostCount, req.OnlyStepID, false)
	if err != nil {
		return agent.FlowRunEvaluation{}, err
	}
	diffMap, merr := toJSONMap(diff)
	if merr != nil {
		return agent.FlowRunEvaluation{}, merr
	}
	if a.deps.Vault != nil {
		if scrubbed, ok := a.deps.Vault.ScrubSourceAny(diffMap).(map[string]any); ok {
			diffMap = scrubbed
		}
	}
	return agent.FlowRunEvaluation{
		Slug:              slug,
		CodeDigest:        diff.NewDigest,
		RiskTier:          risk.RiskTier,
		EscalationReasons: risk.EscalationReasons,
		ReadOnly:          diff.ReadOnly,
		Trusted:           diff.Trusted,
		TrustMode:         firstNonEmptyStr(diff.TrustMode, flow.TrustModeDigest),
		TrustedBy:         diff.TrustedBy,
		ResolvedHostIDs:   resolvedHostIDs,
		BoundHostIDs:      boundHostIDs,
		TrustDiff:         diffMap,
	}, nil
}

func (a flowAgentPortAdapter) RunFlow(ctx context.Context, req agent.FlowAgentRunRequest) (map[string]any, error) {
	return a.runFlowWithPreApproval(ctx, req, true)
}

func (a flowAgentPortAdapter) runFlowWithPreApproval(ctx context.Context, req agent.FlowAgentRunRequest, preApproved bool) (map[string]any, error) {
	if a.deps == nil || a.deps.FlowSvc == nil {
		return nil, errors.New("flow service unavailable")
	}
	allowBuiltinTrue := true
	resp, err := a.deps.FlowSvc.runFlowCtx(ctx, RunFlowRequest{
		Slug:                      req.Slug,
		HostIDsOverride:           req.HostIDs,
		Params:                    req.Params,
		OnlyStepID:                req.OnlyStepID,
		StartFromStepID:           req.StartFromStepID,
		RetryRunID:                req.RetryRunID,
		CanaryFirst:               req.CanaryFirst,
		TrustCodeDigest:           req.TrustCodeDigest,
		ExpectedDigest:            req.ExpectedDigest,
		AutoTrustBy:               req.AutoTrustBy,
		PreApprovedTrust:          preApproved,
		AllowBuiltinTemplateTrust: &allowBuiltinTrue,
		TriggerSource:             firstNonEmptyStr(req.TriggerSource, "agent"),
	})
	if err != nil {
		return nil, err
	}
	return redactFlowRunResponseForAgent(resp, a.deps.Vault)
}

func redactFlowRunResponseForAgent(resp RunFlowResponse, v *vault.Vault) (map[string]any, error) {
	safeResp := resp
	if resp.Result != nil && len(resp.Result.Artifacts) > 0 {
		resCopy := *resp.Result
		redactedArts := make([]map[string]any, 0, len(resp.Result.Artifacts))
		for _, art := range resp.Result.Artifacts {
			cp := make(map[string]any, len(art))
			for k, val := range art {
				if k == "payload" {
					if pm, ok := val.(map[string]any); ok {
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
				cp[k] = val
			}
			redactedArts = append(redactedArts, cp)
		}
		resCopy.Artifacts = redactedArts
		safeResp.Result = &resCopy
	}
	out, merr := toJSONMap(safeResp)
	if merr != nil {
		return nil, merr
	}
	if v != nil {
		if scrubbed, ok := v.ScrubAny(out).(map[string]any); ok {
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
	trustedBy := strings.TrimSpace(req.AutoTrustBy)
	if trustedBy == "" {
		trustedBy = flow.TrustedByUser
	}
	if digest != "" {
		if _, err := a.deps.FlowRunner.TrustFlowWithMeta(ctx, req.Slug, digest, trustedBy, "", ""); err != nil {
			return nil, err
		}
		if strings.HasPrefix(trustedBy, "agent_") {
			a.deps.Logs.Publish(CategoryWorkflow, "info", "flow.trust_auto", "Auto-trusted flow "+req.Slug, map[string]any{
				"slug":       req.Slug,
				"codeDigest": digest,
				"trustedBy":  trustedBy,
				"hostIds":    req.HostIDs,
			})
		} else {
			a.deps.Logs.Publish(CategoryWorkflow, "info", "flow.trust", "Trusted flow "+req.Slug, map[string]any{
				"slug":       req.Slug,
				"codeDigest": digest,
				"trustedBy":  trustedBy,
			})
		}
		a.deps.Emit("flow:updated", map[string]any{"slug": req.Slug, "action": "trusted", "codeDigest": digest, "trustedBy": trustedBy})
		req.TrustCodeDigest = ""
		req.ExpectedDigest = digest
	}
	req.AutoTrustBy = trustedBy
	return a.runFlowWithPreApproval(ctx, req, true)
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
	if a.deps.FlowSvc != nil {
		a.deps.FlowSvc.ensureBuiltinRunbookMaterialized(ctx, slug)
	}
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
	if a.deps.Store != nil {
		_ = a.deps.Store.RecordFlowAppWrite(ctx, slug, det.Summary.CodeDigest, flow.AppActorAgent, nil)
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
	reFlowFilePrivKey = lazyre.Regexp{Pattern: `(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[ \t]*\r?\n[A-Za-z0-9+/=]`}
	reFlowFileToken   = lazyre.Regexp{Pattern: `(?i)\b(?:sk-[a-z0-9_-]{20,}|ghp_[a-z0-9]{20,}|AKIA[0-9A-Z]{16})\b`}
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

func mapBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	return anyToBool(v)
}

func anyToBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case int:
		return b != 0
	case int64:
		return b != 0
	case float64:
		return b != 0
	case string:
		low := strings.ToLower(strings.TrimSpace(b))
		return low == "true" || low == "1" || low == "yes"
	default:
		return false
	}
}

func mapIntPresent(m map[string]any, key string) (int, bool) {
	if m == nil {
		return 0, false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
		return 0, false
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i, true
		}
		return 0, false
	default:
		return 0, false
	}
}

func toCleanStringSlice(raw any) []string {
	if raw == nil {
		return nil
	}
	switch s := raw.(type) {
	case []string:
		out := make([]string, 0, len(s))
		for _, el := range s {
			if t := strings.TrimSpace(el); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(s))
		for _, el := range s {
			if t := strings.TrimSpace(fmt.Sprint(el)); t != "" {
				out = append(out, t)
			}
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
