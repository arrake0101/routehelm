package flow

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	defaultStepTimeoutSec     = 120
	defaultMaxHostConcurrency = 4
	maxAgentPerHostConcurrent = 2
	maxOutputFileReadBytes    = 4 << 20   // 4 MiB (SFTP pull hard cap)
	maxSecretsFileReadBytes   = 256 << 10 // 256 KiB
	fastInlineScriptMaxBytes  = 16 << 10  // 16 KiB raw script -> Fast Path A (direct exec, 0 stdin RTT)
	fastInlineCmdMaxBytes     = 64 << 10  // 64 KiB total exec command safety cap for Fast Path A
	fastStdinBundleMaxBytes   = 512 << 10 // 512 KiB packed tar.gz -> Fast Path B (sh -s stdin)
	fastInlineOutputMaxBytes  = 2 << 20   // 2 MiB output.json inline base64 cap (fits inside 5 MiB MetaOutput)
)

// RunnerDeps wires external domain ports into the unified linear Flow execution engine.
type RunnerDeps struct {
	Repo       *Repo
	Store      FlowStorePort
	SSH        SSHPort
	Vault      VaultPort
	Hosts      HostPort
	Subs       SubscriptionPort
	Probes     ProbePort
	AgentJudge AgentJudgePort
	Connectors ConnectorPort
	Emit       EventEmitter
	// BashPreflightFn can be overridden in unit tests to simulate missing bash.exe on Windows.
	BashPreflightFn func() LocalPreflightResult
	// ExternalPreflightFn optionally overrides post-reinstall TCP reachability checks in unit tests.
	ExternalPreflightFn func(ctx context.Context, host string, port int) bool
	// ResolvePhysicalLocalIPFn optionally returns a local physical NIC IP for direct TUN-bypass preflight dials.
	ResolvePhysicalLocalIPFn func(targetHost string) net.IP
}

type activeFlowRun struct {
	id       string
	hostIDs  []string
	cancel   context.CancelFunc
	canaryCh chan bool // buffered(1): true=approve remaining hosts, false=abort batch
}

type hostLockEntry struct {
	sem  chan struct{}
	refs int
}

// Runner is the single pure-Go linear execution engine for RouteHelm Flow v2.
// Handles single-host, multi-host concurrent (Hosts × Steps), canaryFirst pause/resume,
// single-step test with prior-output backfill, resume-from-step, retry failed hosts, and Cron.
type Runner struct {
	repo                *Repo
	store               FlowStorePort
	ssh                 SSHPort
	vault               VaultPort
	hosts               HostPort
	subs                SubscriptionPort
	probes              ProbePort
	agentJudge          AgentJudgePort
	connectors          ConnectorPort
	emit                EventEmitter
	bashPreflightFn          func() LocalPreflightResult
	externalPreflightFn      func(ctx context.Context, host string, port int) bool
	resolvePhysicalLocalIPFn func(targetHost string) net.IP

	mu              sync.Mutex
	localNICSem     chan struct{}
	activeRuns      map[string]*activeFlowRun
	hostLocks       map[string]*hostLockEntry
	agentPerHostSem chan struct{}
}

// NewRunner constructs a Flow v2 Runner with clean port interfaces.
func NewRunner(deps RunnerDeps) *Runner {
	preflight := deps.BashPreflightFn
	if preflight == nil {
		preflight = CheckLocalBashPreflight
	}
	return &Runner{
		repo:                deps.Repo,
		store:               deps.Store,
		ssh:                 deps.SSH,
		vault:               deps.Vault,
		hosts:               deps.Hosts,
		subs:                deps.Subs,
		probes:              deps.Probes,
		agentJudge:          deps.AgentJudge,
		connectors:          deps.Connectors,
		emit:                deps.Emit,
		bashPreflightFn:          preflight,
		externalPreflightFn:      deps.ExternalPreflightFn,
		resolvePhysicalLocalIPFn: deps.ResolvePhysicalLocalIPFn,
		localNICSem:         make(chan struct{}, 1),
		activeRuns:          make(map[string]*activeFlowRun),
		hostLocks:           make(map[string]*hostLockEntry),
		agentPerHostSem:     make(chan struct{}, maxAgentPerHostConcurrent),
	}
}

func (r *Runner) lockHostCtx(ctx context.Context, hostID string) (func(), error) {
	id := strings.TrimSpace(hostID)
	if id == "" || id == "local" {
		return func() {}, nil
	}
	r.mu.Lock()
	if r.hostLocks == nil {
		r.hostLocks = make(map[string]*hostLockEntry)
	}
	entry, ok := r.hostLocks[id]
	if !ok {
		entry = &hostLockEntry{sem: make(chan struct{}, 1)}
		r.hostLocks[id] = entry
	}
	entry.refs++
	r.mu.Unlock()

	releaseRef := func() {
		r.mu.Lock()
		entry.refs--
		if entry.refs <= 0 {
			if cur, exists := r.hostLocks[id]; exists && cur == entry {
				delete(r.hostLocks, id)
			}
		}
		r.mu.Unlock()
	}

	select {
	case entry.sem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-entry.sem
				releaseRef()
			})
		}, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}

func (r *Runner) acquireLocalNICCtx(ctx context.Context, onWait func()) (func(), error) {
	r.mu.Lock()
	if r.localNICSem == nil {
		r.localNICSem = make(chan struct{}, 1)
	}
	sem := r.localNICSem
	r.mu.Unlock()

	select {
	case sem <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-sem }) }, nil
	default:
	}

	if onWait != nil {
		onWait()
	}
	select {
	case sem <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-sem }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *Runner) emitEvent(event string, data any) {
	if r.emit == nil {
		return
	}
	payload := data
	if r.vault != nil {
		payload = r.vault.ScrubAny(data)
	}
	r.emit(event, payload)
}

// ResolveTargetHosts resolves the effective target hosts for slug given explicit overrides,
// retryRunID, or the flow's saved SQLite static/dynamic binding.
func (r *Runner) ResolveTargetHosts(ctx context.Context, slug string, hostIDs []string, retryRunID string) ([]HostInfo, error) {
	if r.repo == nil {
		return nil, fmt.Errorf("flow repo unavailable")
	}
	cleanSlug := strings.TrimSpace(slug)
	det, err := r.repo.GetFlow(cleanSlug)
	if err != nil {
		return nil, err
	}
	var binding FlowBinding
	if r.store != nil {
		if b, ok, berr := r.store.GetBinding(ctx, cleanSlug); berr == nil && ok {
			binding = b
		}
	}
	return r.resolveTargetHosts(ctx, det.Spec, binding, RunOptions{
		Slug:       cleanSlug,
		HostIDs:    hostIDs,
		RetryRunID: retryRunID,
	})
}

// CheckTrustWithOptions evaluates slug's live codeDigest against the stored trust anchor
// and returns both the line-level TrustDiffReport and deterministic 3-tier FlowRiskReport.
func (r *Runner) CheckTrustWithOptions(
	ctx context.Context,
	slug string,
	resolvedHostCount int,
	onlyStepID string,
	allowBuiltinTemplateTrust bool,
) (TrustDiffReport, FlowRiskReport, error) {
	det, err := r.repo.GetFlow(slug)
	if err != nil {
		return TrustDiffReport{}, FlowRiskReport{}, err
	}
	flowDir := det.Summary.DirPath
	digest, snap, err := ComputeCodeDigest(flowDir)
	if err != nil {
		return TrustDiffReport{}, FlowRiskReport{}, err
	}

	var tr FlowTrust
	hasTrustRow := false
	var prevJSON string
	if r.store != nil {
		if got, ok, gerr := r.store.GetTrust(ctx, slug); gerr == nil && ok {
			tr = got
			hasTrustRow = true
			if strings.TrimSpace(got.CodeDigest) != "" {
				prevJSON = got.TrustedSnapshotJSON
			}
		}
	}

	rep, err := BuildTrustDiff(flowDir, slug, prevJSON)
	if err != nil {
		return TrustDiffReport{}, FlowRiskReport{}, err
	}

	if resolvedHostCount <= 0 {
		if hosts, herr := r.ResolveTargetHosts(ctx, slug, nil, ""); herr == nil && len(hosts) > 0 {
			resolvedHostCount = len(hosts)
		} else {
			resolvedHostCount = 1
		}
	}

	risk := EvaluateFlowRisk(RiskEvalInput{
		Slug:                      slug,
		Spec:                      det.Spec,
		LiveDigest:                digest,
		LiveSnap:                  snap,
		Trust:                     tr,
		HasTrustRow:               hasTrustRow,
		Diff:                      rep,
		ResolvedHostCount:         resolvedHostCount,
		OnlyStepID:                onlyStepID,
		AllowBuiltinTemplateTrust: allowBuiltinTemplateTrust,
	})

	rep.RiskTier = risk.RiskTier
	rep.EscalationReasons = risk.EscalationReasons
	rep.ExternalDrift = risk.ExternalDrift
	rep.ImportUnreviewed = risk.ImportUnreviewed
	rep.DowngradeOnly = risk.DowngradeOnly
	if hasTrustRow {
		rep.TrustMode = tr.TrustMode
		rep.TrustedBy = tr.TrustedBy
		rep.LastAppActor = tr.LastAppActor
	}
	if strings.TrimSpace(rep.TrustMode) == "" {
		rep.TrustMode = TrustModeDigest
	}
	rep.Trusted = risk.RiskTier == FlowRiskL0
	if rep.Trusted {
		rep.FirstTrust = false
	}
	return rep, risk, nil
}

// CheckTrust evaluates whether slug's live codeDigest matches the stored trust anchor.
func (r *Runner) CheckTrust(ctx context.Context, slug string) (TrustDiffReport, error) {
	rep, _, err := r.CheckTrustWithOptions(ctx, slug, 0, "", true)
	return rep, err
}

// TrustFlowWithMeta records the current executable codeDigest & snapshot as trusted in local SQLite
// with explicit provenance metadata (trustedBy, optional trustMode, lastAppActor).
// If expectedDigest is non-empty, verifies the live disk digest matches to prevent TOCTOU drift.
func (r *Runner) TrustFlowWithMeta(ctx context.Context, slug, expectedDigest, trustedBy, trustMode, actor string) (FlowTrust, error) {
	flowDir, err := r.repo.FlowDir(slug)
	if err != nil {
		return FlowTrust{}, err
	}
	digest, snap, err := ComputeCodeDigest(flowDir)
	if err != nil {
		return FlowTrust{}, err
	}
	if exp := strings.TrimSpace(expectedDigest); exp != "" && exp != digest {
		return FlowTrust{}, fmt.Errorf("%w: flow %q changed on disk during review (expected %s, live %s)", ErrUntrustedFlow, slug, exp[:minInt(12, len(exp))], digest[:minInt(12, len(digest))])
	}
	snapJSON, err := json.Marshal(snap)
	if err != nil {
		return FlowTrust{}, err
	}
	cleanBy := strings.TrimSpace(trustedBy)
	if cleanBy == "" {
		cleanBy = TrustedByUser
	}
	cleanActor := strings.TrimSpace(actor)
	if cleanActor == "" {
		switch {
		case cleanBy == TrustedByBuiltinTemplate:
			cleanActor = AppActorTemplate
		case strings.HasPrefix(cleanBy, "agent_"):
			cleanActor = AppActorAgent
		default:
			cleanActor = AppActorUser
		}
	}
	trust := FlowTrust{
		Slug:                slug,
		CodeDigest:          digest,
		TrustedAt:           time.Now().UTC().Format(time.RFC3339),
		TrustedSnapshotJSON: string(snapJSON),
		TrustMode:           strings.TrimSpace(trustMode),
		TrustedBy:           cleanBy,
		LastAppDigest:       digest,
		LastAppActor:        cleanActor,
		ImportReviewed:      cleanBy == TrustedByUser || cleanBy == TrustedByBuiltinTemplate,
	}
	if r.store != nil {
		if err := r.store.SaveTrust(ctx, trust); err != nil {
			return FlowTrust{}, err
		}
		if saved, ok, gerr := r.store.GetTrust(ctx, slug); gerr == nil && ok {
			return saved, nil
		}
	}
	if trust.TrustMode == "" {
		trust.TrustMode = TrustModeDigest
	}
	return trust, nil
}

// TrustFlow records the current executable codeDigest & snapshot as trusted by the human user in local SQLite.
// If expectedDigest is non-empty, verifies the live disk digest matches to prevent TOCTOU drift.
func (r *Runner) TrustFlow(ctx context.Context, slug, expectedDigest string) (FlowTrust, error) {
	return r.TrustFlowWithMeta(ctx, slug, expectedDigest, TrustedByUser, "", AppActorUser)
}

// ResumeCanary unblocks a canaryFirst run waiting after host #1 succeeded.
func (r *Runner) ResumeCanary(runID string, approve bool) error {
	r.mu.Lock()
	ar := r.activeRuns[strings.TrimSpace(runID)]
	r.mu.Unlock()
	if ar == nil {
		return fmt.Errorf("%w: %s", ErrRunNotFound, runID)
	}
	select {
	case ar.canaryCh <- approve:
		return nil
	default:
		return fmt.Errorf("canary decision already delivered for run %s", runID)
	}
}

// CancelRun cancels an in-flight run cleanly.
func (r *Runner) CancelRun(runID string) error {
	r.mu.Lock()
	ar := r.activeRuns[strings.TrimSpace(runID)]
	r.mu.Unlock()
	if ar == nil {
		return fmt.Errorf("%w: %s", ErrRunNotFound, runID)
	}
	ar.cancel()
	return nil
}

// CancelRunsForOnlyHost cancels any active flow run whose target set is exclusively hostID.
func (r *Runner) CancelRunsForOnlyHost(hostID string) int {
	cleanID := strings.TrimSpace(hostID)
	if cleanID == "" {
		return 0
	}
	r.mu.Lock()
	var toCancel []context.CancelFunc
	for _, ar := range r.activeRuns {
		if ar != nil && len(ar.hostIDs) == 1 && strings.TrimSpace(ar.hostIDs[0]) == cleanID && ar.cancel != nil {
			toCancel = append(toCancel, ar.cancel)
		}
	}
	r.mu.Unlock()
	for _, cancel := range toCancel {
		cancel()
	}
	return len(toCancel)
}

// Execute runs a flow linearly across one or more target hosts, returning the complete structured RunResult.
func (r *Runner) Execute(ctx context.Context, opts RunOptions) (RunResult, error) {
	if r.repo == nil {
		return RunResult{}, fmt.Errorf("flow repo unavailable")
	}
	slug := strings.TrimSpace(opts.Slug)
	det, err := r.repo.GetFlow(slug)
	if err != nil {
		return RunResult{}, err
	}
	flowDir := det.Summary.DirPath
	digest, _, err := ComputeCodeDigest(flowDir)
	if err != nil {
		return RunResult{}, err
	}

	// Optional TOCTOU Digest Verification (enforced only when caller explicitly pins ExpectedDigest).
	if exp := strings.TrimSpace(opts.ExpectedDigest); exp != "" && exp != digest {
		return RunResult{}, fmt.Errorf("%w: flow %q changed on disk before execution (expected %s, live %s)", ErrUntrustedFlow, slug, exp[:minInt(12, len(exp))], digest[:minInt(12, len(digest))])
	}

	// 1. Load saved host/param binding & resolve effective parameters and target hosts directly
	// (zero mandatory code-review or trust-blocking execution gate).
	binding := FlowBinding{}
	if r.store != nil {
		if b, ok, berr := r.store.GetBinding(ctx, slug); berr == nil && ok {
			binding = b
		}
	}
	effParams := mergeFlowParams(det.Spec.Params, binding.Params, opts.Params)

	hostInfos, err := r.resolveTargetHosts(ctx, det.Spec, binding, opts)
	if err != nil {
		return RunResult{}, err
	}
	if canceler, ok := r.hosts.(HostProbeCancelPort); ok {
		for _, h := range hostInfos {
			if id := strings.TrimSpace(h.ID); id != "" && id != "local" {
				canceler.CancelHostProbe(id)
			}
		}
	}
	hostIDs := make([]string, 0, len(hostInfos))
	for _, h := range hostInfos {
		hostIDs = append(hostIDs, h.ID)
	}

	// 3. Determine step range (full run, single-step test, or resume from step index/ID).
	startIdx, endIdx, err := resolveStepWindow(det.Spec.Steps, opts)
	if err != nil {
		return RunResult{}, err
	}

	runID := strings.TrimSpace(opts.RunID)
	if runID == "" {
		runID = "flr_" + uuid.NewString()[:12]
	}
	triggerSource := strings.TrimSpace(opts.TriggerSource)
	if triggerSource == "" {
		switch {
		case strings.TrimSpace(opts.OnlyStepID) != "":
			triggerSource = "step_test"
		case strings.TrimSpace(opts.RetryRunID) != "":
			triggerSource = "retry"
		case startIdx > 0:
			triggerSource = "resume"
		default:
			triggerSource = "manual"
		}
	}

	stepIndexByID := make(map[string]int, len(det.Spec.Steps))
	for i, s := range det.Spec.Steps {
		stepIndexByID[s.ID] = i
	}
	hostScopes := make(map[string]*hostExecState, len(hostInfos))
	reusedPrior := false
	for _, hi := range hostInfos {
		st := newHostExecState(hi)
		if (opts.OnlyStepID != "" || startIdx > 0) && r.store != nil {
			priorSteps, perr := r.resolvePriorCheckpoints(ctx, slug, runID, opts.RetryRunID, hi.ID, det.Spec.Steps, stepIndexByID, startIdx, opts.OnlyStepID, opts.OverridePriorOutputs)
			if perr != nil {
				return RunResult{}, perr
			}
			for _, ps := range priorSteps {
				if ps.Output != nil {
					st.stepData[ps.StepID] = ps.Output
					st.mergeHostFacts(ps.Output)
				}
				if len(ps.SecretsRefs) > 0 {
					st.stepSecrets[ps.StepID] = ps.SecretsRefs
				}
				st.stepStatus[ps.StepID] = ps.Status
				st.result.PriorSteps = append(st.result.PriorSteps, ps)
				reusedPrior = true
			}
		}
		for sid, ov := range opts.OverridePriorOutputs {
			if ov != nil {
				st.stepData[sid] = ov
				st.mergeHostFacts(ov)
				if st.stepStatus[sid] == "" {
					st.stepStatus[sid] = StepStatusPassed
				}
				reusedPrior = true
			}
		}
		hostScopes[hi.ID] = st
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	runRec := FlowRunRecord{
		ID:            runID,
		Slug:          slug,
		FlowName:      det.Spec.Name,
		TriggerSource: triggerSource,
		Status:        RunStatusRunning,
		CodeDigest:    digest,
		HostIDs:       hostIDs,
		StartedAt:     nowStr,
		CreatedAt:     nowStr,
	}
	if r.store != nil {
		if err := r.store.CreateRun(ctx, runRec); err != nil {
			return RunResult{}, err
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	ar := &activeFlowRun{
		id:       runID,
		hostIDs:  append([]string(nil), hostIDs...),
		cancel:   cancel,
		canaryCh: make(chan bool, 1),
	}
	r.mu.Lock()
	r.activeRuns[runID] = ar
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		delete(r.activeRuns, runID)
		r.mu.Unlock()
	}()

	r.emitEvent("flow:run_started", map[string]any{
		"runId":         runID,
		"slug":          slug,
		"flowName":      det.Spec.Name,
		"triggerSource": triggerSource,
		"hostIds":       hostIDs,
	})

	// 5. Partition steps by aggregate agent barriers so `agent_scope: aggregate` runs ONCE across all hosts!
	segments := splitStepSegments(det.Spec.Steps, startIdx, endIdx)

	canaryFirst := opts.CanaryFirst || (opts.OnlyStepID == "" && opts.RetryRunID == "" && !opts.CanaryFirst && binding.CanaryFirst && triggerSource == "manual")
	maxConc := opts.MaxConcurrency
	if maxConc <= 0 {
		maxConc = defaultMaxHostConcurrency
	}

	var allArtifacts []map[string]any
	var aggSteps []FlowRunStepRecord
	var artMu sync.Mutex
	canaryAborted := false
	aggregateStopped := false

	appendArtifacts := func(arts []map[string]any) {
		if len(arts) == 0 {
			return
		}
		artMu.Lock()
		allArtifacts = append(allArtifacts, arts...)
		artMu.Unlock()
	}

	// Execute segments sequentially; inside each non-aggregate segment, execute hosts concurrently (or canaryFirst on segment 0).
	for segIdx, seg := range segments {
		if runCtx.Err() != nil || canaryAborted || aggregateStopped {
			break
		}

		if seg.aggregateStepIdx >= 0 {
			// Single aggregate AI judge step across all active hosts (1 LLM call total!)
			step := det.Spec.Steps[seg.aggregateStepIdx]
			if !step.IsEnabled() {
				continue
			}
			rec, decision, serr := r.execAggregateAgentStep(runCtx, runID, det, step, seg.aggregateStepIdx, hostInfos, hostScopes, effParams)
			aggSteps = append(aggSteps, rec)
			if r.store != nil {
				_ = r.store.RecordRunStep(context.Background(), rec)
			}
			if serr != nil || decision == AgentDecisionStop || decision == AgentDecisionPauseForHuman {
				aggregateStopped = true
				for _, hi := range hostInfos {
					hs := hostScopes[hi.ID]
					if hs.result.Status == RunStatusRunning {
						if decision == AgentDecisionPauseForHuman {
							hs.result.Status = RunStatusPaused
						} else {
							hs.result.Status = RunStatusFailed
							hs.result.Error = rec.Summary
						}
					}
				}
				break
			}
			if decision == AgentDecisionSkipNext && segIdx+1 < len(segments) {
				segments[segIdx+1].skipFirstStep = true
			}
			continue
		}

		// Per-host linear segment
		runHostBatch := func(batch []HostInfo) {
			sem := make(chan struct{}, maxConc)
			var wg sync.WaitGroup
			for _, hi := range batch {
				hs := hostScopes[hi.ID]
				if hs.halted {
					continue
				}
				wg.Add(1)
				go func(info HostInfo, state *hostExecState) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
					case <-runCtx.Done():
						state.halted = true
						state.result.Status = RunStatusAborted
						return
					}
					defer func() { <-sem }()

					unlockHost, lockErr := r.lockHostCtx(runCtx, info.ID)
					if lockErr != nil {
						state.halted = true
						state.result.Status = RunStatusAborted
						return
					}
					defer unlockHost()

					arts := r.execHostSegment(runCtx, runID, flowDir, det, seg, state, effParams)
					appendArtifacts(arts)
				}(hi, hs)
			}
			wg.Wait()
		}

		if segIdx == 0 && canaryFirst && len(hostInfos) > 1 {
			// Execute Canary host #1 alone first
			runHostBatch(hostInfos[:1])
			firstState := hostScopes[hostInfos[0].ID]
			if firstState.halted && (firstState.result.Status == RunStatusFailed || firstState.result.Status == RunStatusNeedsRescue || firstState.result.Status == RunStatusAborted) {
				canaryAborted = true
				for _, hi := range hostInfos[1:] {
					hostScopes[hi.ID].halted = true
					hostScopes[hi.ID].result.Status = RunStatusAborted
					hostScopes[hi.ID].result.Error = "canary host failed; remaining hosts skipped"
				}
				break
			}

			// Pause for explicit canary acceptance before fanning out to remaining hosts
			runRec.Status = RunStatusWaitingCanary
			if r.store != nil {
				_ = r.store.UpdateRun(context.Background(), runRec)
			}
			r.emitEvent("flow:canary_paused", map[string]any{
				"runId":          runID,
				"slug":           slug,
				"canaryHostId":   hostInfos[0].ID,
				"canaryHostName": hostInfos[0].Name,
				"remainingCount": len(hostInfos) - 1,
			})

			approved := false
			select {
			case approved = <-ar.canaryCh:
			case <-runCtx.Done():
				approved = false
			}
			if !approved {
				canaryAborted = true
				for _, hi := range hostInfos[1:] {
					hostScopes[hi.ID].halted = true
					hostScopes[hi.ID].result.Status = RunStatusAborted
					hostScopes[hi.ID].result.Error = "canary approval declined"
				}
				break
			}
			runRec.Status = RunStatusRunning
			if r.store != nil {
				_ = r.store.UpdateRun(context.Background(), runRec)
			}
			runHostBatch(hostInfos[1:])
		} else {
			runHostBatch(hostInfos)
		}
	}

	// 6. Aggregate final per-host & run-level statuses cleanly.
	hostsOut := make(map[string]HostRunResult, len(hostInfos))
	passedHosts, degradedHosts, failedHosts, rescueHosts, pausedHosts, waitingChoiceHosts, abortedHosts := 0, 0, 0, 0, 0, 0, 0
	for _, hi := range hostInfos {
		hs := hostScopes[hi.ID]
		if hs.result.Status == RunStatusRunning {
			if hs.hadDegraded {
				hs.result.Status = RunStatusDegraded
			} else {
				hs.result.Status = RunStatusPassed
			}
		}
		switch hs.result.Status {
		case RunStatusPassed:
			passedHosts++
		case RunStatusDegraded:
			degradedHosts++
		case RunStatusNeedsRescue:
			rescueHosts++
		case RunStatusWaitingChoice:
			waitingChoiceHosts++
		case RunStatusPaused:
			pausedHosts++
		case RunStatusAborted:
			abortedHosts++
		default:
			failedHosts++
		}
		hs.result.HostFacts = hs.snapshotHostFacts(r.vault)
		hostsOut[hi.ID] = hs.result
	}

	switch {
	case runCtx.Err() != nil && errors.Is(runCtx.Err(), context.Canceled):
		runRec.Status = RunStatusAborted
	case canaryAborted && failedHosts == 0 && rescueHosts == 0:
		runRec.Status = RunStatusAborted
	case rescueHosts > 0:
		runRec.Status = RunStatusNeedsRescue
	case failedHosts > 0:
		runRec.Status = RunStatusFailed
	case waitingChoiceHosts > 0:
		runRec.Status = RunStatusWaitingChoice
	case pausedHosts > 0:
		runRec.Status = RunStatusPaused
	case degradedHosts > 0:
		runRec.Status = RunStatusDegraded
	default:
		runRec.Status = RunStatusPassed
	}

	runRec.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	if runRec.Status == RunStatusWaitingChoice {
		runRec.Summary = fmt.Sprintf("检测到存量协议，等待确认复用或备份重装 (%d/%d 台主机)", waitingChoiceHosts, len(hostInfos))
	} else {
		runRec.Summary = fmt.Sprintf("完成 %d/%d 台主机 (通过:%d 降级:%d 失败:%d 需修复:%d 取消:%d)",
			passedHosts+degradedHosts, len(hostInfos), passedHosts, degradedHosts, failedHosts, rescueHosts, abortedHosts)
	}
	if r.store != nil {
		_ = r.store.UpdateRun(context.Background(), runRec)
	}

	r.emitEvent("flow:run_finished", map[string]any{
		"runId":   runID,
		"slug":    slug,
		"status":  runRec.Status,
		"summary": runRec.Summary,
	})

	return RunResult{
		Run:         runRec,
		Hosts:       hostsOut,
		Aggregate:   aggSteps,
		Artifacts:   allArtifacts,
		ReusedPrior: reusedPrior,
	}, nil
}

type hostExecState struct {
	host        HostInfo
	hostFacts   map[string]any
	stepData    map[string]map[string]any
	stepSecrets map[string]map[string]string
	stepStatus  map[string]string
	halted      bool
	hadDegraded bool
	skipNext    bool
	result      HostRunResult
}

func newHostExecState(hi HostInfo) *hostExecState {
	facts := make(map[string]any)
	if v := strings.TrimSpace(hi.NetworkMode); v != "" {
		facts["networkMode"] = v
	}
	if v := strings.TrimSpace(hi.PortRange); v != "" {
		facts["portRange"] = v
	}
	if v := strings.TrimSpace(hi.Host); v != "" {
		facts["publicIp"] = v
		facts["publicIpv4"] = v
	}
	if v := strings.TrimSpace(hi.InternalIP); v != "" {
		facts["internalIp"] = v
	}
	if v := strings.TrimSpace(hi.Region); v != "" {
		facts["region"] = v
	}
	if v := strings.TrimSpace(hi.Role); v != "" {
		facts["role"] = v
	}
	if v := strings.TrimSpace(hi.Provider); v != "" {
		facts["provider"] = v
	}
	if v := strings.TrimSpace(hi.Name); v != "" {
		facts["hostName"] = v
	}
	return &hostExecState{
		host:        hi,
		hostFacts:   facts,
		stepData:    make(map[string]map[string]any),
		stepSecrets: make(map[string]map[string]string),
		stepStatus:  make(map[string]string),
		result: HostRunResult{
			HostID:   hi.ID,
			HostName: hi.Name,
			Status:   RunStatusRunning,
		},
	}
}

func (s *hostExecState) mergeHostFacts(src map[string]any) {
	if s == nil || len(src) == 0 {
		return
	}
	if s.hostFacts == nil {
		s.hostFacts = make(map[string]any)
	}
	// Recursively pull nested "facts" or "hostFacts" sub-objects first.
	for _, nestedKey := range []string{"facts", "hostFacts"} {
		if sub, ok := src[nestedKey].(map[string]any); ok && len(sub) > 0 {
			s.mergeHostFacts(sub)
		}
	}

	setStr := func(val string, keys ...string) {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			return
		}
		for _, k := range keys {
			s.hostFacts[k] = trimmed
		}
	}
	pickNonEmpty := func(keys ...string) string {
		for _, k := range keys {
			if raw, ok := src[k]; ok && raw != nil {
				if str := strings.TrimSpace(toStringValue(raw)); str != "" {
					return str
				}
			}
		}
		return ""
	}

	setStr(pickNonEmpty("os", "distro", "prettyName"), "os")
	setStr(pickNonEmpty("kernel"), "kernel")
	setStr(pickNonEmpty("arch"), "arch")
	setStr(pickNonEmpty("virtualization", "virt"), "virtualization")
	if svc := pickNonEmpty("serviceManager", "initSystem", "init"); svc != "" {
		setStr(svc, "serviceManager", "initSystem")
	}
	if bbr := pickNonEmpty("bbrStatus", "bbr", "congestionControl"); bbr != "" {
		setStr(bbr, "bbrStatus", "bbr")
	}
	if nm := pickNonEmpty("networkMode"); nm != "" {
		setStr(nm, "networkMode")
	} else if rawNat, ok := src["isNatEgress"]; ok {
		s.hostFacts["isNatEgress"] = rawNat
		if strings.TrimSpace(toStringValue(s.hostFacts["networkMode"])) == "" {
			if isTruthy(rawNat) {
				s.hostFacts["networkMode"] = "nat"
			} else {
				s.hostFacts["networkMode"] = "dedicated"
			}
		}
	}
	if rawNat, ok := src["isNatEgress"]; ok {
		s.hostFacts["isNatEgress"] = rawNat
	}
	setStr(pickNonEmpty("portRange"), "portRange")
	if pub := pickNonEmpty("publicIp", "publicIpv4", "publicIPv4"); pub != "" {
		setStr(pub, "publicIp", "publicIpv4")
	}
	setStr(pickNonEmpty("publicIpv6", "publicIPv6"), "publicIpv6")
	setStr(pickNonEmpty("internalIp"), "internalIp")
	setStr(pickNonEmpty("dns"), "dns")
	setStr(pickNonEmpty("dnsWarning"), "dnsWarning")

	for _, numKey := range []string{"cpuCores", "ramUsedMb", "ramTotalMb", "diskUsedGb", "diskTotalGb"} {
		if raw, ok := src[numKey]; ok && raw != nil {
			s.hostFacts[numKey] = raw
		}
	}
}

func isBlockingPriorStepStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StepStatusFailed, StepStatusNeedsRescue, StepStatusWaitingChoice, StepStatusAborted:
		return true
	default:
		return false
	}
}

func isNewerStepRecord(a, b FlowRunStepRecord) bool {
	if a.ID != 0 && b.ID != 0 && a.ID != b.ID {
		return a.ID > b.ID
	}
	at := strings.TrimSpace(a.FinishedAt)
	if at == "" {
		at = strings.TrimSpace(a.StartedAt)
	}
	bt := strings.TrimSpace(b.FinishedAt)
	if bt == "" {
		bt = strings.TrimSpace(b.StartedAt)
	}
	if at != bt {
		return at > bt
	}
	return a.ID > b.ID
}

func (r *Runner) resolvePriorCheckpoints(
	ctx context.Context,
	slug, currentRunID, retryRunID, hostID string,
	steps []FlowStep,
	stepIndexByID map[string]int,
	startIdx int,
	onlyStepID string,
	overrides map[string]map[string]any,
) ([]FlowRunStepRecord, error) {
	if r.store == nil || startIdx <= 0 {
		return nil, nil
	}
	byStep := make(map[string]FlowRunStepRecord)
	if priorSteps, perr := r.store.ListLatestSuccessfulSteps(ctx, slug, hostID); perr == nil {
		for _, ps := range priorSteps {
			effIdx := ps.StepIndex
			if idx, ok := stepIndexByID[ps.StepID]; ok {
				effIdx = idx
			}
			if effIdx < startIdx {
				byStep[ps.StepID] = ps
			}
		}
	}

	blocked := make(map[string]string)
	cleanRetry := strings.TrimSpace(retryRunID)
	if cleanRetry != "" {
		if retrySteps, err := r.store.ListRunSteps(ctx, cleanRetry, hostID); err == nil {
			latestInRetry := make(map[string]FlowRunStepRecord)
			for _, rs := range retrySteps {
				effIdx := rs.StepIndex
				if idx, ok := stepIndexByID[rs.StepID]; ok {
					effIdx = idx
				}
				if effIdx >= startIdx {
					continue
				}
				if prev, ok := latestInRetry[rs.StepID]; !ok || isNewerStepRecord(rs, prev) {
					latestInRetry[rs.StepID] = rs
				}
			}
			for sid, rs := range latestInRetry {
				if rs.Status == StepStatusSucceeded {
					byStep[sid] = rs
				} else if isBlockingPriorStepStatus(rs.Status) {
					delete(byStep, sid)
					blocked[sid] = rs.Status
				}
			}
		}
	} else if runs, err := r.store.ListRuns(ctx, slug, 12); err == nil && len(runs) > 0 {
		latestAttempt := make(map[string]FlowRunStepRecord)
		for _, rr := range runs {
			if rr.ID == "" || rr.ID == currentRunID {
				continue
			}
			rSteps, serr := r.store.ListRunSteps(ctx, rr.ID, hostID)
			if serr != nil {
				continue
			}
			for _, rs := range rSteps {
				effIdx := rs.StepIndex
				if idx, ok := stepIndexByID[rs.StepID]; ok {
					effIdx = idx
				}
				if effIdx >= startIdx {
					continue
				}
				if prev, ok := latestAttempt[rs.StepID]; !ok || isNewerStepRecord(rs, prev) {
					latestAttempt[rs.StepID] = rs
				}
			}
		}
		for sid, newest := range latestAttempt {
			if isBlockingPriorStepStatus(newest.Status) {
				if prevOK, hasOK := byStep[sid]; !hasOK || isNewerStepRecord(newest, prevOK) {
					delete(byStep, sid)
					blocked[sid] = newest.Status
				}
			}
		}
	}

	if strings.TrimSpace(onlyStepID) != "" && len(blocked) > 0 {
		for i := 0; i < startIdx && i < len(steps); i++ {
			sid := steps[i].ID
			if st, isBlocked := blocked[sid]; isBlocked {
				if overrides != nil && overrides[sid] != nil {
					continue
				}
				return nil, fmt.Errorf("prerequisite step %s has non-succeeded status %q in latest run; resolve or re-run %s before running %s", sid, st, sid, onlyStepID)
			}
		}
	}

	out := make([]FlowRunStepRecord, 0, len(byStep))
	for _, ps := range byStep {
		out = append(out, ps)
	}
	sort.Slice(out, func(i, j int) bool {
		ai, aok := stepIndexByID[out[i].StepID]
		if !aok {
			ai = out[i].StepIndex
		}
		bi, bok := stepIndexByID[out[j].StepID]
		if !bok {
			bi = out[j].StepIndex
		}
		if ai != bi {
			return ai < bi
		}
		return out[i].StepID < out[j].StepID
	})
	return out, nil
}

func (s *hostExecState) mergeHostFactsFromEffects(effects []StepEffect, extraPlain []string, v VaultPort) {
	if s == nil || len(effects) == 0 {
		return
	}
	for _, eff := range effects {
		if strings.TrimSpace(eff.Type) == EffectHostUpdateFacts && len(eff.Payload) > 0 {
			if scrubbed, ok := ScrubAnyValue(eff.Payload, extraPlain, v).(map[string]any); ok {
				s.mergeHostFacts(scrubbed)
			} else {
				s.mergeHostFacts(eff.Payload)
			}
		}
	}
}

func (s *hostExecState) factString(keys ...string) string {
	if s == nil || len(s.hostFacts) == 0 {
		return ""
	}
	for _, k := range keys {
		if raw, ok := s.hostFacts[k]; ok && raw != nil {
			if v := strings.TrimSpace(toStringValue(raw)); v != "" {
				return v
			}
		}
	}
	return ""
}

func (s *hostExecState) snapshotHostFacts(v VaultPort) map[string]any {
	if s == nil {
		return nil
	}
	out := make(map[string]any, len(s.hostFacts)+4)
	for k, val := range s.hostFacts {
		out[k] = val
	}
	if insp, ok := s.stepData["01-inspect"]; ok && insp != nil {
		for _, k := range []string{"os", "kernel", "arch", "virtualization", "serviceManager", "initSystem", "bbrStatus", "networkMode", "portRange", "publicIp", "publicIpv4", "publicIpv6", "dns", "dnsWarning", "cpuCores", "ramTotalMb", "diskTotalGb", "isNatEgress"} {
			if _, exists := out[k]; !exists {
				if val, has := insp[k]; has && val != nil && strings.TrimSpace(toStringValue(val)) != "" {
					out[k] = val
				}
			}
		}
	}
	if _, ok := out["networkMode"]; !ok && strings.TrimSpace(s.host.NetworkMode) != "" {
		out["networkMode"] = strings.TrimSpace(s.host.NetworkMode)
	}
	if _, ok := out["portRange"]; !ok && strings.TrimSpace(s.host.PortRange) != "" {
		out["portRange"] = strings.TrimSpace(s.host.PortRange)
	}
	if _, ok := out["publicIp"]; !ok && strings.TrimSpace(s.host.Host) != "" {
		out["publicIp"] = strings.TrimSpace(s.host.Host)
	}
	if len(out) == 0 {
		return nil
	}
	if v != nil {
		if scrubbed, ok := v.ScrubAny(out).(map[string]any); ok {
			return scrubbed
		}
	}
	return out
}

func (s *hostExecState) factsEnvMap() map[string]string {
	if s == nil {
		return nil
	}
	netMode := s.factString("networkMode")
	if netMode == "" {
		netMode = strings.TrimSpace(s.host.NetworkMode)
	}
	if netMode == "" && isTruthy(s.hostFacts["isNatEgress"]) {
		netMode = "nat"
	}
	portRange := s.factString("portRange")
	if portRange == "" {
		portRange = strings.TrimSpace(s.host.PortRange)
	}
	pubIP := s.factString("publicIp", "publicIpv4", "publicIPv4")
	if pubIP == "" {
		pubIP = strings.TrimSpace(s.host.Host)
	}
	return map[string]string{
		"RH_FACTS_OS":           s.factString("os", "distro", "prettyName"),
		"RH_FACTS_ARCH":         s.factString("arch"),
		"RH_FACTS_INIT":         s.factString("serviceManager", "initSystem", "init"),
		"RH_FACTS_BBR":          s.factString("bbrStatus", "bbr", "congestionControl"),
		"RH_FACTS_NETWORK_MODE": netMode,
		"RH_FACTS_PORT_RANGE":   portRange,
		"RH_FACTS_PUBLIC_IP":    pubIP,
	}
}

func (s *hostExecState) appendFactsEnvLines(envLines []string) []string {
	m := s.factsEnvMap()
	for _, k := range []string{
		"RH_FACTS_OS",
		"RH_FACTS_ARCH",
		"RH_FACTS_INIT",
		"RH_FACTS_BBR",
		"RH_FACTS_NETWORK_MODE",
		"RH_FACTS_PORT_RANGE",
		"RH_FACTS_PUBLIC_IP",
	} {
		envLines = append(envLines, fmt.Sprintf("export %s=%s", k, ShellQuote(m[k])))
	}
	return envLines
}

func (s *hostExecState) appendFactsEnvSlice(env []string) []string {
	m := s.factsEnvMap()
	for _, k := range []string{
		"RH_FACTS_OS",
		"RH_FACTS_ARCH",
		"RH_FACTS_INIT",
		"RH_FACTS_BBR",
		"RH_FACTS_NETWORK_MODE",
		"RH_FACTS_PORT_RANGE",
		"RH_FACTS_PUBLIC_IP",
	} {
		env = append(env, k+"="+m[k])
	}
	return env
}

func (s *hostExecState) buildScope(params map[string]any) map[string]any {
	stepsMap := make(map[string]any, len(s.stepStatus)+len(s.stepData))
	seen := make(map[string]bool)
	for id := range s.stepStatus {
		seen[id] = true
	}
	for id := range s.stepData {
		seen[id] = true
	}
	for id := range s.stepSecrets {
		seen[id] = true
	}
	for id := range seen {
		secAny := make(map[string]any, len(s.stepSecrets[id]))
		for k, v := range s.stepSecrets[id] {
			secAny[k] = v
		}
		stepsMap[id] = map[string]any{
			"status":  s.stepStatus[id],
			"data":    s.stepData[id],
			"secrets": secAny,
		}
	}
	hostMap := map[string]any{
		"id":          s.host.ID,
		"name":        s.host.Name,
		"host":        s.host.Host,
		"publicIp":    s.host.Host,
		"port":        s.host.Port,
		"username":    s.host.Username,
		"role":        s.host.Role,
		"region":      s.host.Region,
		"provider":    s.host.Provider,
		"networkMode": s.host.NetworkMode,
		"portRange":   s.host.PortRange,
		"internalIp":  s.host.InternalIP,
		"tags":        s.host.Tags,
		"autoTags":    s.host.AutoTags,
	}
	factsMap := s.snapshotHostFacts(nil)
	if factsMap == nil {
		factsMap = map[string]any{}
	}
	return map[string]any{
		"params": params,
		"host":   hostMap,
		"facts":  factsMap,
		"steps":  stepsMap,
	}
}

type stepSegment struct {
	indices          []int
	aggregateStepIdx int // >=0 means this segment is a single aggregate agent step
	skipFirstStep    bool
}

func splitStepSegments(steps []FlowStep, startIdx, endIdx int) []stepSegment {
	var segs []stepSegment
	var cur []int
	for i := startIdx; i <= endIdx; i++ {
		st := steps[i]
		if st.Kind == KindAgent && strings.TrimSpace(st.AgentScope) == AgentScopeAggregate {
			if len(cur) > 0 {
				segs = append(segs, stepSegment{indices: cur, aggregateStepIdx: -1})
				cur = nil
			}
			segs = append(segs, stepSegment{aggregateStepIdx: i})
			continue
		}
		cur = append(cur, i)
	}
	if len(cur) > 0 {
		segs = append(segs, stepSegment{indices: cur, aggregateStepIdx: -1})
	}
	return segs
}

func (r *Runner) execHostSegment(
	ctx context.Context,
	runID string,
	flowDir string,
	det FlowDetail,
	seg stepSegment,
	state *hostExecState,
	effParams map[string]any,
) []map[string]any {
	var artifacts []map[string]any
	for pos, stepIdx := range seg.indices {
		if ctx.Err() != nil {
			state.halted = true
			state.result.Status = RunStatusAborted
			return artifacts
		}
		step := det.Spec.Steps[stepIdx]
		now := time.Now().UTC()

		if !step.IsEnabled() || (pos == 0 && seg.skipFirstStep) || state.skipNext {
			state.skipNext = false
			rec := FlowRunStepRecord{
				RunID:      runID,
				Slug:       det.Summary.Slug,
				HostID:     state.host.ID,
				StepID:     step.ID,
				StepIndex:  stepIdx,
				Kind:       step.Kind,
				Status:     StepStatusSkipped,
				Summary:    "已跳过",
				StartedAt:  now.Format(time.RFC3339),
				FinishedAt: now.Format(time.RFC3339),
			}
			state.stepStatus[step.ID] = StepStatusSkipped
			state.result.Steps = append(state.result.Steps, rec)
			if r.store != nil {
				_ = r.store.RecordRunStep(context.Background(), rec)
			}
			r.emitEvent("flow:step_update", rec)
			continue
		}

		// Safe AST `when` condition evaluation
		if strings.TrimSpace(step.When) != "" {
			matched, werr := EvalWhen(step.When, state.buildScope(effParams))
			if werr != nil || !matched {
				reason := "条件不满足，已跳过"
				if werr != nil {
					reason = "条件解析错误: " + werr.Error()
				}
				rec := FlowRunStepRecord{
					RunID:      runID,
					Slug:       det.Summary.Slug,
					HostID:     state.host.ID,
					StepID:     step.ID,
					StepIndex:  stepIdx,
					Kind:       step.Kind,
					Status:     StepStatusSkipped,
					Summary:    reason,
					StartedAt:  now.Format(time.RFC3339),
					FinishedAt: now.Format(time.RFC3339),
				}
				state.stepStatus[step.ID] = StepStatusSkipped
				state.result.Steps = append(state.result.Steps, rec)
				if r.store != nil {
					_ = r.store.RecordRunStep(context.Background(), rec)
				}
				r.emitEvent("flow:step_update", rec)
				continue
			}
		}

		r.emitEvent("flow:step_update", FlowRunStepRecord{
			RunID:     runID,
			Slug:      det.Summary.Slug,
			HostID:    state.host.ID,
			StepID:    step.ID,
			StepIndex: stepIdx,
			Kind:      step.Kind,
			Status:    StepStatusRunning,
			StartedAt: now.Format(time.RFC3339),
		})

		// Execute step with on_error retry support
		policy := step.EffectiveOnError()
		maxAttempts := 1
		if policy == OnErrorRetry {
			retries := step.RetryCount
			if retries <= 0 {
				retries = 2
			}
			maxAttempts = 1 + retries
		}

		var rec FlowRunStepRecord
		var stepArts []map[string]any
		var agentDecision string
		var stepErr error

		for attempt := 1; attempt <= maxAttempts; attempt++ {
			rec, stepArts, agentDecision, stepErr = r.execSingleHostStep(ctx, runID, flowDir, det, step, stepIdx, state, effParams)
			if stepErr == nil || ctx.Err() != nil {
				break
			}
			if attempt < maxAttempts {
				delay := time.Duration(step.RetryDelaySec) * time.Second
				if delay <= 0 {
					delay = 200 * time.Millisecond
				}
				timer := time.NewTimer(delay)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					stepErr = ctx.Err()
				}
				if ctx.Err() != nil {
					break
				}
			}
		}

		artifacts = append(artifacts, stepArts...)

		if stepErr != nil {
			if errors.Is(stepErr, errWaitingSingBoxChoice) {
				rec.Status = StepStatusWaitingChoice
				state.halted = true
				state.result.Status = RunStatusWaitingChoice
				state.result.FailedStep = step.ID
				r.emitEvent("flow:choice_required", map[string]any{
					"runId":    runID,
					"slug":     det.Summary.Slug,
					"hostId":   state.host.ID,
					"hostName": state.host.Name,
					"stepId":   step.ID,
					"summary":  rec.Summary,
					"output":   rec.Output,
				})
			} else if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
				rec.Status = StepStatusAborted
				state.halted = true
				state.result.Status = RunStatusAborted
			} else {
				if rec.Output == nil {
					rec.Output = map[string]any{}
				}
				if _, hasDiag := rec.Output["diagnostics"]; !hasDiag {
					errDetail := strings.TrimSpace(rec.LogText)
					if errDetail == "" {
						errDetail = strings.TrimSpace(stepErr.Error())
					}
					rec.Output["diagnostics"] = r.buildStepDiagnostics(step.ID, 1, errDetail, state)
				}
				if diagMap, ok := rec.Output["diagnostics"].(map[string]any); ok {
					state.result.Diagnostics = diagMap
				}
				switch policy {
				case OnErrorContinue:
					rec.Status = StepStatusDegraded
					state.hadDegraded = true
				case OnErrorAgentRescue:
					rec.Status = StepStatusNeedsRescue
					state.halted = true
					state.result.Status = RunStatusNeedsRescue
					state.result.FailedStep = step.ID
					state.result.Error = rec.Summary
					r.emitEvent("flow:rescue_required", map[string]any{
						"runId":   runID,
						"slug":    det.Summary.Slug,
						"hostId":  state.host.ID,
						"stepId":  step.ID,
						"summary": rec.Summary,
						"logText": rec.LogText,
					})
				default:
					rec.Status = StepStatusFailed
					state.halted = true
					state.result.Status = RunStatusFailed
					state.result.FailedStep = step.ID
					state.result.Error = rec.Summary
				}
			}
		} else if step.Kind == KindAgent {
			switch agentDecision {
			case AgentDecisionStop:
				rec.Status = StepStatusFailed
				state.halted = true
				state.result.Status = RunStatusFailed
				state.result.FailedStep = step.ID
				state.result.Error = rec.Summary
			case AgentDecisionPauseForHuman:
				rec.Status = StepStatusPaused
				state.halted = true
				state.result.Status = RunStatusPaused
				state.result.FailedStep = step.ID
			case AgentDecisionSkipNext:
				state.skipNext = true
			}
		}

		state.stepStatus[step.ID] = rec.Status
		if rec.Output != nil {
			state.stepData[step.ID] = rec.Output
			state.mergeHostFacts(rec.Output)
		}
		if len(rec.SecretsRefs) > 0 {
			state.stepSecrets[step.ID] = rec.SecretsRefs
		}
		state.result.Steps = append(state.result.Steps, rec)
		if r.store != nil {
			_ = r.store.RecordRunStep(context.Background(), rec)
		}
		r.emitEvent("flow:step_update", rec)

		if state.halted {
			return artifacts
		}
	}
	return artifacts
}

func (r *Runner) execSingleHostStep(
	ctx context.Context,
	runID string,
	flowDir string,
	det FlowDetail,
	step FlowStep,
	stepIdx int,
	state *hostExecState,
	effParams map[string]any,
) (FlowRunStepRecord, []map[string]any, string, error) {
	started := time.Now().UTC()
	timeout := time.Duration(step.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultStepTimeoutSec * time.Second
	}
	stepCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	scope := state.buildScope(effParams)
	resolvedStepParams := ResolveTemplateMap(step.Params, scope)
	mergedParams := make(map[string]any, len(effParams)+len(resolvedStepParams))
	for k, v := range effParams {
		mergedParams[k] = v
	}
	for k, v := range resolvedStepParams {
		mergedParams[k] = v
	}

	rec := FlowRunStepRecord{
		RunID:     runID,
		Slug:      det.Summary.Slug,
		HostID:    state.host.ID,
		StepID:    step.ID,
		StepIndex: stepIdx,
		Kind:      step.Kind,
		Status:    StepStatusPassed,
		StartedAt: started.Format(time.RFC3339),
	}

	var arts []map[string]any
	var decision string
	var err error

	switch step.Kind {
	case KindScript:
		arts, err = r.execRemoteScriptStep(stepCtx, runID, flowDir, det, step, state, mergedParams, started, &rec)
	case KindLocalScript:
		arts, err = r.execLocalScriptStep(stepCtx, runID, flowDir, det, step, state, mergedParams, started, &rec)
	case KindApp:
		arts, err = r.execAppStep(stepCtx, runID, det, step, state, mergedParams, &rec)
	case KindAgent:
		decision, err = r.execPerHostAgentStep(stepCtx, runID, det, step, state, scope, &rec)
	default:
		err = fmt.Errorf("unsupported step kind %q", step.Kind)
	}

	rec.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	rec.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		if errors.Is(err, errWaitingSingBoxChoice) {
			rec.Status = StepStatusWaitingChoice
		} else {
			rec.Status = StepStatusFailed
			if rec.Summary == "" {
				rec.Summary = ScrubPlainValues(err.Error(), nil, r.vault)
			}
		}
	}
	return rec, arts, decision, err
}

type secretParamFile struct {
	envKey     string
	remotePath string
	plain      string
}

type fastExecMeta struct {
	HasMeta     bool
	RawSec      []byte
	RawOut      []byte
	NeedSFTP    bool
	NeedSFTPSec bool
	NeedSFTPOut bool
	HasExitCode bool
	ExitCode    int
}

func newFastExecNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strings.ReplaceAll(uuid.NewString(), "-", "")
}

func wrapBase6476(b []byte) string {
	enc := base64.StdEncoding.EncodeToString(b)
	if len(enc) <= 76 {
		return enc
	}
	var sb strings.Builder
	sb.Grow(len(enc) + len(enc)/76 + 2)
	for i := 0; i < len(enc); i += 76 {
		end := i + 76
		if end > len(enc) {
			end = len(enc)
		}
		sb.WriteString(enc[i:end])
		if end < len(enc) {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func parseFastExecMeta(marker, meta string) fastExecMeta {
	var out fastExecMeta
	if marker == "" || meta == "" {
		return out
	}
	idx := strings.Index(meta, marker)
	if idx < 0 {
		return out
	}
	out.HasMeta = true
	rest := meta[idx+len(marker):]
	for _, rawLine := range strings.Split(rest, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		switch {
		case strings.HasPrefix(line, "__RH_SEC_B64:"):
			b64 := strings.TrimSpace(strings.TrimPrefix(line, "__RH_SEC_B64:"))
			if b64 != "" {
				if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil {
					out.RawSec = decoded
				}
			}
		case strings.HasPrefix(line, "__RH_OUT_B64:"):
			b64 := strings.TrimSpace(strings.TrimPrefix(line, "__RH_OUT_B64:"))
			if b64 != "" {
				if decoded, err := base64.StdEncoding.DecodeString(b64); err == nil {
					out.RawOut = decoded
				}
			}
		case strings.HasPrefix(line, "__RH_NEED_SFTP:"):
			out.NeedSFTP = true
			spec := strings.TrimPrefix(line, "__RH_NEED_SFTP:")
			for _, tok := range strings.Split(spec, ":") {
				if tok == "sec=1" {
					out.NeedSFTPSec = true
				} else if tok == "out=1" {
					out.NeedSFTPOut = true
				}
			}
		case strings.HasPrefix(line, "__RH_EXIT:"):
			rcStr := strings.TrimSpace(strings.TrimPrefix(line, "__RH_EXIT:"))
			if rc, err := strconv.Atoi(rcStr); err == nil {
				out.HasExitCode = true
				out.ExitCode = rc
			}
		}
	}
	return out
}

func buildFastRemoteWrapper(
	nonce string,
	marker string,
	runDir string,
	workDir string,
	outputPath string,
	secretsPath string,
	entryRel string,
	isBundle bool,
	rawScript []byte,
	tarBytes []byte,
	inlineSingleLine bool,
	envLines []string,
	secretParams []secretParamFile,
) string {
	entryTarget := "./" + entryRel
	var b strings.Builder
	b.Grow(len(rawScript)*2 + len(tarBytes)*2 + 2048)

	b.WriteString("umask 077\n")
	b.WriteString("set -eu\n")
	b.WriteString("__rh_run_dir=" + ShellQuote(runDir) + "\n")
	b.WriteString("__rh_work_dir=" + ShellQuote(workDir) + "\n")
	b.WriteString("__rh_out_file=" + ShellQuote(outputPath) + "\n")
	b.WriteString("__rh_sec_file=" + ShellQuote(secretsPath) + "\n")
	b.WriteString("__rh_b64d() {\n")
	b.WriteString("  if command -v base64 >/dev/null 2>&1; then\n")
	b.WriteString("    base64 -d\n")
	b.WriteString("  elif command -v openssl >/dev/null 2>&1; then\n")
	b.WriteString("    tr -d '\\r\\n' | openssl base64 -d -A\n")
	b.WriteString("  elif command -v python3 >/dev/null 2>&1; then\n")
	b.WriteString("    python3 -c 'import sys,base64; sys.stdout.buffer.write(base64.b64decode(sys.stdin.read()))'\n")
	b.WriteString("  else\n")
	b.WriteString("    echo 'routehelm: base64 decoder unavailable' >&2\n")
	b.WriteString("    return 127\n")
	b.WriteString("  fi\n")
	b.WriteString("}\n")
	b.WriteString("__rh_b64e() {\n")
	b.WriteString("  if command -v base64 >/dev/null 2>&1; then\n")
	b.WriteString("    base64 | tr -d '\\r\\n'\n")
	b.WriteString("  elif command -v openssl >/dev/null 2>&1; then\n")
	b.WriteString("    openssl base64 -A | tr -d '\\r\\n'\n")
	b.WriteString("  elif command -v python3 >/dev/null 2>&1; then\n")
	b.WriteString("    python3 -c 'import sys,base64; sys.stdout.write(base64.b64encode(sys.stdin.buffer.read()).decode(\"ascii\"))'\n")
	b.WriteString("  else\n")
	b.WriteString("    return 127\n")
	b.WriteString("  fi\n")
	b.WriteString("}\n")
	b.WriteString("mkdir -p \"$__rh_work_dir\" && chmod 0700 \"$__rh_work_dir\" && cd \"$__rh_work_dir\"\n")
	b.WriteString("trap 'rm -rf \"$__rh_work_dir\" 2>/dev/null || true; rmdir \"$__rh_run_dir\" 2>/dev/null || true' INT TERM\n")

	if isBundle {
		delim := "__RH_BUNDLE_" + nonce + "__"
		b.WriteString("__rh_b64d <<'" + delim + "' | tar -xzf - -C \"$__rh_work_dir\"\n")
		b.WriteString(wrapBase6476(tarBytes) + "\n")
		b.WriteString(delim + "\n")
	} else {
		if parent := path.Dir(entryTarget); parent != "." && parent != "" {
			b.WriteString("mkdir -p " + ShellQuote(parent) + "\n")
		}
		if len(rawScript) == 0 {
			b.WriteString(": > " + ShellQuote(entryTarget) + "\n")
		} else if inlineSingleLine {
			b.WriteString("printf '%s' " + ShellQuote(base64.StdEncoding.EncodeToString(rawScript)) + " | __rh_b64d > " + ShellQuote(entryTarget) + "\n")
		} else {
			delim := "__RH_SCRIPT_" + nonce + "__"
			b.WriteString("__rh_b64d <<'" + delim + "' > " + ShellQuote(entryTarget) + "\n")
			b.WriteString(wrapBase6476(rawScript) + "\n")
			b.WriteString(delim + "\n")
		}
	}
	b.WriteString("chmod 0700 " + ShellQuote(entryTarget) + " 2>/dev/null || true\n")

	for idx, sp := range secretParams {
		if len(sp.plain) == 0 {
			b.WriteString(": > " + ShellQuote(sp.remotePath) + "\n")
		} else {
			delim := fmt.Sprintf("__RH_SEC_%s_%d__", nonce, idx)
			b.WriteString("__rh_b64d <<'" + delim + "' > " + ShellQuote(sp.remotePath) + "\n")
			b.WriteString(wrapBase6476([]byte(sp.plain)) + "\n")
			b.WriteString(delim + "\n")
		}
		b.WriteString("chmod 0600 " + ShellQuote(sp.remotePath) + "\n")
		b.WriteString(fmt.Sprintf("export %s_FILE=%s\n", sp.envKey, ShellQuote(sp.remotePath)))
		b.WriteString(fmt.Sprintf("export %s=\"$(cat %s)\"\n", sp.envKey, ShellQuote(sp.remotePath)))
	}

	for _, line := range envLines {
		b.WriteString(line + "\n")
	}

	b.WriteString("__rh_rc=0\n")
	b.WriteString("set +e\n")
	b.WriteString("sh " + ShellQuote(entryTarget) + "\n")
	b.WriteString("__rh_rc=$?\n")
	b.WriteString("rm -f \"$__rh_work_dir\"/.sec_* 2>/dev/null || true\n")

	b.WriteString("__rh_has_b64=0\n")
	b.WriteString("if command -v base64 >/dev/null 2>&1 || command -v openssl >/dev/null 2>&1 || command -v python3 >/dev/null 2>&1; then __rh_has_b64=1; fi\n")
	b.WriteString("__rh_sec_sz=0\n")
	b.WriteString("[ -f \"$__rh_sec_file\" ] && __rh_sec_sz=$(wc -c < \"$__rh_sec_file\" 2>/dev/null | tr -d ' \\t\\r\\n' || echo 0)\n")
	b.WriteString("__rh_out_sz=0\n")
	b.WriteString("[ -f \"$__rh_out_file\" ] && __rh_out_sz=$(wc -c < \"$__rh_out_file\" 2>/dev/null | tr -d ' \\t\\r\\n' || echo 0)\n")
	b.WriteString("[ -z \"$__rh_sec_sz\" ] && __rh_sec_sz=0\n")
	b.WriteString("[ -z \"$__rh_out_sz\" ] && __rh_out_sz=0\n")
	b.WriteString("printf '%s\\n' " + ShellQuote(marker) + "\n")
	b.WriteString(fmt.Sprintf("if [ \"$__rh_has_b64\" -eq 1 ] && [ \"$__rh_sec_sz\" -le %d ] && [ \"$__rh_out_sz\" -le %d ]; then\n", maxSecretsFileReadBytes, fastInlineOutputMaxBytes))
	b.WriteString("  if [ \"$__rh_sec_sz\" -gt 0 ]; then\n")
	b.WriteString("    printf '__RH_SEC_B64:'\n")
	b.WriteString("    __rh_b64e < \"$__rh_sec_file\"\n")
	b.WriteString("    printf '\\n'\n")
	b.WriteString("  fi\n")
	b.WriteString("  if [ \"$__rh_out_sz\" -gt 0 ]; then\n")
	b.WriteString("    printf '__RH_OUT_B64:'\n")
	b.WriteString("    __rh_b64e < \"$__rh_out_file\"\n")
	b.WriteString("    printf '\\n'\n")
	b.WriteString("  fi\n")
	b.WriteString("  printf '__RH_EXIT:%s\\n' \"$__rh_rc\"\n")
	b.WriteString("  rm -rf \"$__rh_work_dir\" 2>/dev/null || true\n")
	b.WriteString("  rmdir \"$__rh_run_dir\" 2>/dev/null || true\n")
	b.WriteString("else\n")
	b.WriteString("  __rh_need_sec=0; [ \"$__rh_sec_sz\" -gt 0 ] && __rh_need_sec=1\n")
	b.WriteString("  __rh_need_out=0; [ \"$__rh_out_sz\" -gt 0 ] && __rh_need_out=1\n")
	b.WriteString("  printf '__RH_NEED_SFTP:sec=%s:out=%s\\n' \"$__rh_need_sec\" \"$__rh_need_out\"\n")
	b.WriteString("  printf '__RH_EXIT:%s\\n' \"$__rh_rc\"\n")
	b.WriteString("fi\n")
	b.WriteString("exit \"$__rh_rc\"\n")
	return b.String()
}

func (r *Runner) execRemoteScriptStep(
	ctx context.Context,
	runID string,
	flowDir string,
	det FlowDetail,
	step FlowStep,
	state *hostExecState,
	stepParams map[string]any,
	started time.Time,
	rec *FlowRunStepRecord,
) ([]map[string]any, error) {
	if r.ssh == nil {
		return nil, fmt.Errorf("ssh port unavailable for remote script step %s", step.ID)
	}
	src, err := ResolveStepScriptSource(flowDir, step)
	if err != nil {
		return nil, err
	}

	safeStepSeg := SanitizeSlug(step.ID)
	runDir := fmt.Sprintf("/tmp/rh-run-%s", runID)
	workDir := fmt.Sprintf("%s/%s", runDir, safeStepSeg)
	outputPath := path.Join(workDir, "output.json")
	secretsPath := path.Join(workDir, "secrets.json")

	// Read local script or pack multi-file bundle once before deciding Fast Path vs SFTP fallback.
	var rawScript []byte
	var tarBytes []byte
	if src.IsBundle {
		var perr error
		tarBytes, _, _, _, perr = PackBundle(src.RootDir)
		if perr != nil {
			return nil, fmt.Errorf("pack bundle %s: %w", step.ID, perr)
		}
	} else {
		var rerr error
		rawScript, rerr = os.ReadFile(src.FilePath)
		if rerr != nil {
			return nil, rerr
		}
		rawScript = bytes.ReplaceAll(rawScript, []byte("\r\n"), []byte("\n"))
	}

	// Track any resolved input secret values strictly in memory for scrubbing + immediate cleanup.
	var tempSecretPlain []string
	var secretParams []secretParamFile
	var envLines []string
	envLines = append(envLines,
		"export RH_RUN_ID="+ShellQuote(runID),
		"export RH_FLOW_SLUG="+ShellQuote(det.Summary.Slug),
		"export RH_STEP_ID="+ShellQuote(step.ID),
		"export RH_WORK_DIR="+ShellQuote(workDir),
		"export RH_OUTPUT_FILE="+ShellQuote(outputPath),
		"export RH_SECRETS_FILE="+ShellQuote(secretsPath),
		"export RH_HOST_ID="+ShellQuote(state.host.ID),
		"export RH_HOST_NAME="+ShellQuote(state.host.Name),
		"export RH_HOST_ADDR="+ShellQuote(state.host.Host),
		"export RH_HOST_REGION="+ShellQuote(state.host.Region),
		"export RH_HOST_ROLE="+ShellQuote(state.host.Role),
		"export RH_HOST_NETWORK_MODE="+ShellQuote(state.host.NetworkMode),
		"export RH_HOST_PORT_RANGE="+ShellQuote(state.host.PortRange),
		"export RH_HOST_INTERNAL_IP="+ShellQuote(state.host.InternalIP),
	)
	envLines = state.appendFactsEnvLines(envLines)

	// Resolve RH_PARAM_* env vars & Vault secret refs before transport dispatch.
	paramKeys := sortedMapKeys(stepParams)
	for _, k := range paramKeys {
		envKey := "RH_PARAM_" + sanitizeEnvName(k)
		valStr := toStringValue(stepParams[k])
		if IsVaultRef(valStr) && r.vault != nil {
			plain, rerr := r.vault.ResolveSecret(ctx, valStr)
			if rerr != nil {
				return nil, fmt.Errorf("resolve secret param %s: %w", k, rerr)
			}
			tempSecretPlain = append(tempSecretPlain, plain)
			secFileRemote := path.Join(workDir, fmt.Sprintf(".sec_%s", sanitizeEnvName(k)))
			secretParams = append(secretParams, secretParamFile{
				envKey:     envKey,
				remotePath: secFileRemote,
				plain:      plain,
			})
			continue
		}
		envLines = append(envLines, fmt.Sprintf("export %s=%s", envKey, ShellQuote(valStr)))
	}

	timeout := time.Duration(step.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultStepTimeoutSec * time.Second
	}

	var logBuf strings.Builder
	onChunk := func(stream, chunk string) {
		cleanChunk := ScrubPlainValues(chunk, tempSecretPlain, r.vault)
		logBuf.WriteString(cleanChunk)
		r.emitEvent("flow:step_log", map[string]any{
			"runId":  runID,
			"slug":   det.Summary.Slug,
			"hostId": state.host.ID,
			"stepId": step.ID,
			"stream": stream,
			"chunk":  cleanChunk,
		})
	}

	var (
		res           SSHExecResult
		execErr       error
		rawSec        []byte
		rawOut        []byte
		usedFastPath  bool
		remoteCleaned bool
	)

	if fastPort, ok := r.ssh.(FastSSHPort); ok && (!src.IsBundle || len(tarBytes) <= fastStdinBundleMaxBytes) {
		nonce := newFastExecNonce()
		marker := "__RH_META_BEGIN_" + nonce
		preferInline := !src.IsBundle && len(rawScript) <= fastInlineScriptMaxBytes && len(secretParams) == 0
		wrapper := buildFastRemoteWrapper(
			nonce, marker, runDir, workDir, outputPath, secretsPath,
			src.EntryRel, src.IsBundle, rawScript, tarBytes,
			preferInline, envLines, secretParams,
		)
		if preferInline && len(wrapper) <= fastInlineCmdMaxBytes {
			// Fast Path A: non-secret small single-file script passed inline (0 SFTP, 0 stdin RTT).
			res, execErr = fastPort.ExecStreamFast(ctx, state.host.ID, wrapper, nil, marker, timeout, !step.ReadOnly, onChunk)
		} else {
			// Fast Path B: secrets, larger scripts, or bundles <= 512 KiB streamed via sh -s stdin (0 SFTP, 0 secrets in argv).
			if preferInline {
				// Rebuild with wrapped heredoc when non-secret env lines exceeded inline command cap.
				wrapper = buildFastRemoteWrapper(
					nonce, marker, runDir, workDir, outputPath, secretsPath,
					src.EntryRel, src.IsBundle, rawScript, tarBytes,
					false, envLines, secretParams,
				)
			}
			res, execErr = fastPort.ExecStreamFast(ctx, state.host.ID, "sh -s", strings.NewReader(wrapper), marker, timeout, !step.ReadOnly, onChunk)
		}

		// Ultra-rare fallback: remote host has none of base64/openssl/python3 -> retry via legacy SFTP path.
		if execErr == nil && res.ExitCode == 127 && !strings.Contains(res.MetaOutput, marker) && strings.Contains(res.Stderr, "base64 decoder unavailable") {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = r.ssh.RemovePath(cleanCtx, state.host.ID, workDir)
			cleanCancel()
			logBuf.Reset()
		} else {
			usedFastPath = true
			meta := parseFastExecMeta(marker, res.MetaOutput)
			res.MetaOutput = ""
			if meta.HasExitCode {
				res.ExitCode = meta.ExitCode
			}
			if meta.HasMeta && !meta.NeedSFTP {
				remoteCleaned = true
				rawSec = meta.RawSec
				rawOut = meta.RawOut
			} else {
				defer func() {
					cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
					_ = r.ssh.RemovePath(cleanCtx, state.host.ID, workDir)
					cleanCancel()
				}()
				if meta.HasMeta && meta.NeedSFTP {
					if meta.NeedSFTPSec {
						if b, rserr := r.ssh.ReadFile(ctx, state.host.ID, secretsPath, maxSecretsFileReadBytes); rserr == nil {
							_ = r.ssh.RemovePath(context.Background(), state.host.ID, secretsPath)
							rawSec = b
						}
					}
					if meta.NeedSFTPOut {
						rawOut, _ = r.ssh.ReadFile(ctx, state.host.ID, outputPath, maxOutputFileReadBytes)
					}
				} else if ctx.Err() == nil && execErr == nil {
					// Trailer missing (e.g. abnormal shell exit before marker); best-effort SFTP pull.
					if b, rserr := r.ssh.ReadFile(ctx, state.host.ID, secretsPath, maxSecretsFileReadBytes); rserr == nil {
						_ = r.ssh.RemovePath(context.Background(), state.host.ID, secretsPath)
						rawSec = b
					}
					rawOut, _ = r.ssh.ReadFile(ctx, state.host.ID, outputPath, maxOutputFileReadBytes)
				}
			}
		}
	}

	if !usedFastPath {
		// Legacy / oversized-bundle (>512 KiB) SFTP fallback path.
		if src.IsBundle {
			bundleRemote := path.Join(workDir, "bundle.tar.gz")
			if uerr := r.ssh.UploadBytes(ctx, state.host.ID, bundleRemote, tarBytes, 0o600); uerr != nil {
				return nil, fmt.Errorf("upload bundle: %w", uerr)
			}
		} else {
			entryRemote := path.Join(workDir, src.EntryRel)
			if uerr := r.ssh.UploadBytes(ctx, state.host.ID, entryRemote, rawScript, 0o700); uerr != nil {
				return nil, fmt.Errorf("upload script: %w", uerr)
			}
		}

		// Always remove the entire remote temp workdir (including secrets.json) once we pull outputs.
		defer func() {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = r.ssh.RemovePath(cleanCtx, state.host.ID, workDir)
			cleanCancel()
		}()

		sftpEnvLines := append([]string(nil), envLines...)
		for _, sp := range secretParams {
			if uerr := r.ssh.UploadBytes(ctx, state.host.ID, sp.remotePath, []byte(sp.plain), 0o600); uerr != nil {
				return nil, fmt.Errorf("upload 0600 secret param file: %w", uerr)
			}
			sftpEnvLines = append(sftpEnvLines, fmt.Sprintf("export %s_FILE=%s", sp.envKey, ShellQuote(sp.remotePath)))
			sftpEnvLines = append(sftpEnvLines, fmt.Sprintf("export %s=\"$(cat %s)\"", sp.envKey, ShellQuote(sp.remotePath)))
		}

		// Build remote shell invocation; remove temp bundle & secret inputs on exit, leave output/secrets for Go to pull & immediately wipe!
		var cmdBuilder strings.Builder
		cmdBuilder.WriteString("set -eu\n")
		cmdBuilder.WriteString("mkdir -p " + ShellQuote(workDir) + " && chmod 0700 " + ShellQuote(workDir) + "\n")
		cmdBuilder.WriteString("cd " + ShellQuote(workDir) + "\n")
		cmdBuilder.WriteString("trap 'rm -f " + ShellQuote(path.Join(workDir, "bundle.tar.gz")) + " " + ShellQuote(workDir) + "/.sec_*' EXIT INT TERM\n")
		if src.IsBundle {
			cmdBuilder.WriteString("tar -xzf " + ShellQuote(path.Join(workDir, "bundle.tar.gz")) + " -C " + ShellQuote(workDir) + "\n")
		}
		for _, line := range sftpEnvLines {
			cmdBuilder.WriteString(line + "\n")
		}
		entryTarget := "./" + src.EntryRel
		cmdBuilder.WriteString("chmod +x " + ShellQuote(entryTarget) + " 2>/dev/null || true\n")
		cmdBuilder.WriteString("sh " + ShellQuote(entryTarget) + "\n")

		res, execErr = r.ssh.ExecStream(ctx, state.host.ID, cmdBuilder.String(), timeout, !step.ReadOnly, onChunk)

		if b, rserr := r.ssh.ReadFile(ctx, state.host.ID, secretsPath, maxSecretsFileReadBytes); rserr == nil && len(bytes.TrimSpace(b)) > 0 {
			_ = r.ssh.RemovePath(context.Background(), state.host.ID, secretsPath)
			rawSec = b
		}
		rawOut, _ = r.ssh.ReadFile(ctx, state.host.ID, outputPath, maxOutputFileReadBytes)
	}
	_ = remoteCleaned

	// 1. Seal $RH_SECRETS_FILE into local Vault immediately and record plain values for scrubbing!
	var sealedPlain []string
	if len(bytes.TrimSpace(rawSec)) > 0 {
		refs, plainVals, serr := SealSecretsIntoVault(ctx, r.vault, det.Summary.Slug, state.host.ID, step.ID, rawSec)
		for i := range rawSec {
			rawSec[i] = 0
		}
		sealedPlain = append(sealedPlain, plainVals...)
		if serr != nil {
			return nil, serr
		}
		rec.SecretsRefs = refs
	}
	allPlain := append(tempSecretPlain, sealedPlain...)

	// 2. Parse $RH_OUTPUT_FILE / stdout envelope with full scrubbing.
	cleanStdout := ScrubPlainValues(res.Stdout, allPlain, r.vault)
	cleanStderr := ScrubPlainValues(res.Stderr, allPlain, r.vault)
	env := ParseStepOutputEnvelope(rawOut, cleanStdout)

	rec.Summary = ScrubPlainValues(env.Summary, allPlain, r.vault)
	if env.Data != nil {
		if scrubbedData, ok := ScrubAnyValue(env.Data, allPlain, r.vault).(map[string]any); ok {
			rec.Output = scrubbedData
		}
	}
	fullLog := logBuf.String()
	if fullLog == "" {
		fullLog = cleanStdout
		if cleanStderr != "" {
			if fullLog != "" {
				fullLog += "\n"
			}
			fullLog += cleanStderr
		}
	}
	rec.LogText = ScrubPlainValues(fullLog, allPlain, r.vault)

	if execErr != nil || res.ExitCode != 0 {
		if rec.Output == nil {
			rec.Output = map[string]any{}
		}
		errDetail := strings.TrimSpace(cleanStderr)
		if errDetail == "" {
			errDetail = strings.TrimSpace(rec.LogText)
		}
		if errDetail == "" && execErr != nil {
			errDetail = ScrubPlainValues(execErr.Error(), allPlain, r.vault)
		}
		exitCode := res.ExitCode
		if exitCode == 0 {
			exitCode = 1
		}
		rec.Output["diagnostics"] = r.buildStepDiagnostics(step.ID, exitCode, errDetail, state)
		if execErr != nil {
			return nil, fmt.Errorf("remote script %s failed: %w", step.ID, execErr)
		}
		return nil, fmt.Errorf("remote script %s exited with code %d", step.ID, res.ExitCode)
	}

	// 3. Dispatch allowlisted declarative effects (host.*, node.upsert, probe.verify_heartbeat, artifact.emit).
	effResults, arts := DispatchEffects(ctx, EffectDeps{
		Hosts:  r.hosts,
		Subs:   r.subs,
		Probes: r.probes,
		Vault:  r.vault,
		Emit:   r.emit,
	}, runID, det.Summary.Slug, step.ID, state.host, started, stepParams, allPlain, env.Effects)
	rec.Effects = effResults
	state.mergeHostFactsFromEffects(env.Effects, allPlain, r.vault)

	return arts, nil
}

func (r *Runner) execLocalScriptStep(
	ctx context.Context,
	runID string,
	flowDir string,
	det FlowDetail,
	step FlowStep,
	state *hostExecState,
	stepParams map[string]any,
	started time.Time,
	rec *FlowRunStepRecord,
) ([]map[string]any, error) {
	src, err := ResolveStepScriptSource(flowDir, step)
	if err != nil {
		return nil, err
	}

	// Preflight check on Windows / POSIX for .sh scripts
	ext := strings.ToLower(filepath.Ext(src.EntryRel))
	var interpreter string
	var interpArgs []string
	switch ext {
	case ".ps1":
		interpreter = "pwsh"
		if _, lerr := exec.LookPath("pwsh"); lerr != nil {
			interpreter = "powershell"
		}
		interpArgs = []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File"}
	case ".py":
		interpreter = "python3"
		if _, lerr := exec.LookPath("python3"); lerr != nil {
			interpreter = "python"
		}
	default:
		pf := r.bashPreflightFn()
		if !pf.Available {
			return nil, fmt.Errorf("%w: %s", ErrBashNotFound, pf.Message)
		}
		interpreter = pf.BashPath
	}

	safeStepSeg := SanitizeSlug(step.ID)
	workDir := filepath.Join(r.repo.WorkspaceRunsDir(), runID, safeStepSeg+"-"+SanitizeSlug(state.host.ID))
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	outputPath := filepath.Join(workDir, "output.json")
	secretsPath := filepath.Join(workDir, "secrets.json")
	var tempSecretFiles []string
	var tempSecretPlain []string
	defer func() {
		_ = os.Remove(secretsPath)
		for _, sf := range tempSecretFiles {
			_ = os.Remove(sf)
		}
	}()

	// Copy script or bundle files into isolated workspace/runs dir (CRLF -> LF for .sh).
	if src.IsBundle {
		if err := copyDirClean(src.RootDir, workDir); err != nil {
			return nil, err
		}
	} else {
		raw, rerr := os.ReadFile(src.FilePath)
		if rerr != nil {
			return nil, rerr
		}
		if ext == ".sh" || ext == ".bash" {
			raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
		}
		if werr := os.WriteFile(filepath.Join(workDir, src.EntryRel), raw, 0o700); werr != nil {
			return nil, werr
		}
	}

	entryAbs := filepath.Join(workDir, filepath.FromSlash(src.EntryRel))
	args := append(interpArgs, entryAbs)
	cmd := exec.CommandContext(ctx, interpreter, args...)
	cmd.Dir = workDir
	cmd.WaitDelay = 3 * time.Second

	// Prepend <DataDir>/workspace/bin to PATH so managed tools (sing-box, etc.) are first-class!
	binDir := r.repo.WorkspaceBinDir()
	_ = os.MkdirAll(binDir, 0o755)
	env := os.Environ()
	pathUpdated := false
	for i, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "PATH=") {
			idx := strings.IndexByte(kv, '=')
			env[i] = kv[:idx+1] + binDir + string(os.PathListSeparator) + kv[idx+1:]
			pathUpdated = true
			break
		}
	}
	if !pathUpdated {
		env = append(env, "PATH="+binDir)
	}
	env = append(env,
		"RH_RUN_ID="+runID,
		"RH_FLOW_SLUG="+det.Summary.Slug,
		"RH_STEP_ID="+step.ID,
		"RH_WORK_DIR="+workDir,
		"RH_OUTPUT_FILE="+outputPath,
		"RH_SECRETS_FILE="+secretsPath,
		"RH_HOST_ID="+state.host.ID,
		"RH_HOST_NAME="+state.host.Name,
		"RH_HOST_ADDR="+state.host.Host,
		"RH_HOST_NETWORK_MODE="+state.host.NetworkMode,
		"RH_HOST_PORT_RANGE="+state.host.PortRange,
		"RH_HOST_INTERNAL_IP="+state.host.InternalIP,
	)
	env = state.appendFactsEnvSlice(env)

	for _, k := range sortedMapKeys(stepParams) {
		envKey := "RH_PARAM_" + sanitizeEnvName(k)
		valStr := toStringValue(stepParams[k])
		if IsVaultRef(valStr) && r.vault != nil {
			plain, rerr := r.vault.ResolveSecret(ctx, valStr)
			if rerr != nil {
				return nil, fmt.Errorf("resolve secret param %s: %w", k, rerr)
			}
			tempSecretPlain = append(tempSecretPlain, plain)
			sf := filepath.Join(workDir, ".sec_"+sanitizeEnvName(k))
			if werr := os.WriteFile(sf, []byte(plain), 0o600); werr != nil {
				return nil, werr
			}
			tempSecretFiles = append(tempSecretFiles, sf)
			env = append(env, envKey+"_FILE="+sf, envKey+"="+plain)
			continue
		}
		env = append(env, envKey+"="+valStr)
	}
	cmd.Env = env

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	runErr := cmd.Run()

	// Pull & immediately wipe local $RH_SECRETS_FILE
	var sealedPlain []string
	if rawSec, rserr := os.ReadFile(secretsPath); rserr == nil && len(bytes.TrimSpace(rawSec)) > 0 {
		_ = os.Remove(secretsPath)
		refs, plainVals, serr := SealSecretsIntoVault(ctx, r.vault, det.Summary.Slug, state.host.ID, step.ID, rawSec)
		sealedPlain = append(sealedPlain, plainVals...)
		if serr != nil {
			return nil, serr
		}
		rec.SecretsRefs = refs
	}
	allPlain := append(tempSecretPlain, sealedPlain...)

	rawOut, _ := os.ReadFile(outputPath)
	cleanStdout := ScrubPlainValues(stdoutBuf.String(), allPlain, r.vault)
	cleanStderr := ScrubPlainValues(stderrBuf.String(), allPlain, r.vault)
	envOut := ParseStepOutputEnvelope(rawOut, cleanStdout)

	rec.Summary = ScrubPlainValues(envOut.Summary, allPlain, r.vault)
	if envOut.Data != nil {
		if scrubbedData, ok := ScrubAnyValue(envOut.Data, allPlain, r.vault).(map[string]any); ok {
			rec.Output = scrubbedData
		}
	}
	fullLog := cleanStdout
	if cleanStderr != "" {
		if fullLog != "" {
			fullLog += "\n"
		}
		fullLog += cleanStderr
	}
	rec.LogText = ScrubPlainValues(fullLog, allPlain, r.vault)

	if runErr != nil {
		if rec.Output == nil {
			rec.Output = map[string]any{}
		}
		exitCode := 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() != 0 {
			exitCode = exitErr.ExitCode()
		}
		errDetail := strings.TrimSpace(cleanStderr)
		if errDetail == "" {
			errDetail = strings.TrimSpace(rec.LogText)
		}
		if errDetail == "" {
			errDetail = ScrubPlainValues(runErr.Error(), allPlain, r.vault)
		}
		rec.Output["diagnostics"] = r.buildStepDiagnostics(step.ID, exitCode, errDetail, state)
		return nil, fmt.Errorf("local_script %s failed: %w", step.ID, runErr)
	}

	effResults, arts := DispatchEffects(ctx, EffectDeps{
		Hosts:  r.hosts,
		Subs:   r.subs,
		Probes: r.probes,
		Vault:  r.vault,
		Emit:   r.emit,
	}, runID, det.Summary.Slug, step.ID, state.host, started, stepParams, allPlain, envOut.Effects)
	rec.Effects = effResults
	state.mergeHostFactsFromEffects(envOut.Effects, allPlain, r.vault)

	return arts, nil
}

func (r *Runner) execAppStep(
	ctx context.Context,
	runID string,
	det FlowDetail,
	step FlowStep,
	state *hostExecState,
	stepParams map[string]any,
	rec *FlowRunStepRecord,
) ([]map[string]any, error) {
	switch strings.TrimSpace(step.Uses) {
	case AppSingBoxReconcile:
		return r.execSingBoxReconcileStep(ctx, runID, det, step, state, stepParams, rec)

	case AppSpeedtest:
		np, ok := r.probes.(NodeSpeedtestPort)
		if !ok || np == nil {
			return nil, fmt.Errorf("node speedtest port unavailable for %s", AppSpeedtest)
		}
		unlockNIC, nicErr := r.acquireLocalNICCtx(ctx, func() {
			r.emitEvent("flow:step_update", FlowRunStepRecord{
				RunID:     runID,
				Slug:      det.Summary.Slug,
				HostID:    state.host.ID,
				StepID:    step.ID,
				StepIndex: rec.StepIndex,
				Kind:      step.Kind,
				Status:    StepStatusRunning,
				Summary:   "等待本机网卡互斥测速队列...",
				StartedAt: rec.StartedAt,
			})
		})
		if nicErr != nil {
			return nil, nicErr
		}
		defer unlockNIC()

		mode := strings.ToLower(strings.TrimSpace(toStringValue(stepParams["mode"])))
		if mode != "multi" {
			mode = "single"
		}
		targetGroup := strings.TrimSpace(toStringValue(stepParams["targetGroup"]))
		if targetGroup == "" {
			targetGroup = strings.TrimSpace(toStringValue(stepParams["target_group"]))
		}
		if targetGroup == "" {
			targetGroup = "cloudflare"
		}
		upload := isTruthy(stepParams["upload"]) || isTruthy(stepParams["uploadEnabled"])
		quotaPct := float64(toIntValue(stepParams["quotaBreakPct"], 0))
		if quotaPct <= 0 {
			quotaPct = float64(toIntValue(stepParams["quota_break_pct"], 85))
		}
		var nodeIDs []string
		switch raw := stepParams["nodeIds"].(type) {
		case []string:
			nodeIDs = append(nodeIDs, raw...)
		case []any:
			for _, item := range raw {
				if s := strings.TrimSpace(toStringValue(item)); s != "" {
					nodeIDs = append(nodeIDs, s)
				}
			}
		case string:
			for _, part := range strings.Split(raw, ",") {
				if s := strings.TrimSpace(part); s != "" {
					nodeIDs = append(nodeIDs, s)
				}
			}
		}
		var hostIDs []string
		switch raw := stepParams["hostIds"].(type) {
		case []string:
			hostIDs = append(hostIDs, raw...)
		case []any:
			for _, item := range raw {
				if s := strings.TrimSpace(toStringValue(item)); s != "" {
					hostIDs = append(hostIDs, s)
				}
			}
		}
		scopeMode := strings.TrimSpace(toStringValue(stepParams["scopeMode"]))
		res, err := np.RunNodeSpeedtestBatch(ctx, FlowNodeSpeedtestRequest{
			HostID:         state.host.ID,
			HostIDs:        hostIDs,
			NodeIDs:        nodeIDs,
			ScopeMode:      scopeMode,
			Mode:           mode,
			TargetGroup:    targetGroup,
			CustomProbeURL: strings.TrimSpace(toStringValue(stepParams["customProbeUrl"])),
			UploadEnabled:  upload,
			TriggerSource:  "flow",
			QuotaBreakPct:  quotaPct,
		})
		if err != nil {
			return nil, err
		}
		rec.Summary = res.Summary
		if rec.Summary == "" {
			rec.Summary = fmt.Sprintf("节点测速完成 (%s): %d/%d 可达", strings.ToUpper(res.Mode), res.Reachable, res.TotalNodes)
		}
		rec.Output = map[string]any{
			"mode":       res.Mode,
			"totalNodes": res.TotalNodes,
			"reachable":  res.Reachable,
			"skipped":    res.Skipped,
			"items":      res.Items,
		}
		rows := make([]map[string]any, 0, len(res.Items))
		for _, it := range res.Items {
			rows = append(rows, map[string]any{
				"node":        it.NodeName,
				"protocol":    strings.ToUpper(it.Protocol),
				"mode":        strings.ToUpper(it.Mode),
				"idleRttMs":   it.IdleRTTMs,
				"jitterMs":    it.JitterMs,
				"downMbps":    it.SustainedDownMbps,
				"bloatDelta":  it.BufferbloatDownMs,
				"upMbps":      it.SustainedUpMbps,
				"skipped":     it.SkippedQuota,
				"error":       it.Error,
			})
		}
		art := map[string]any{
			"runId":  runID,
			"slug":   det.Summary.Slug,
			"stepId": step.ID,
			"hostId": state.host.ID,
			"kind":   "metrics_table",
			"payload": map[string]any{
				"title":   fmt.Sprintf("Node Speedtest (%s)", strings.ToUpper(res.Mode)),
				"columns": []string{"node", "protocol", "mode", "idleRttMs", "jitterMs", "downMbps", "bloatDelta", "upMbps", "error"},
				"rows":    rows,
			},
		}
		r.emitEvent("flow:artifact", art)
		rec.Effects = []EffectExecutionResult{
			{Type: EffectArtifactEmit, Status: "ok", Message: fmt.Sprintf("emitted %d node benchmark row(s)", len(rows))},
		}
		return []map[string]any{art}, nil

	case AppSpeedtestAndRegister:
		if r.probes == nil {
			return nil, fmt.Errorf("probe port unavailable for %s", AppSpeedtestAndRegister)
		}
		unlockNIC, nicErr := r.acquireLocalNICCtx(ctx, func() {
			r.emitEvent("flow:step_update", FlowRunStepRecord{
				RunID:     runID,
				Slug:      det.Summary.Slug,
				HostID:    state.host.ID,
				StepID:    step.ID,
				StepIndex: rec.StepIndex,
				Kind:      step.Kind,
				Status:    StepStatusRunning,
				Summary:   "等待本机网卡互斥测速锁...",
				StartedAt: rec.StartedAt,
			})
		})
		if nicErr != nil {
			return nil, nicErr
		}
		defer unlockNIC()

		publicHost := resolveEndpointPublicHost(stepParams, state)
		portRange := resolveEffectivePortRange(state)
		vlessUUIDRef := strings.TrimSpace(toStringValue(stepParams["vless_uuid_ref"]))
		anytlsPassRef := strings.TrimSpace(toStringValue(stepParams["anytls_pass_ref"]))
		hy2PassRef := strings.TrimSpace(toStringValue(stepParams["hy2_pass_ref"]))

		var priorSB map[string]any
		var priorSBStepID string
		if m, ok := state.stepData["03-reconcile-singbox"]; ok && len(m) > 0 {
			priorSB = m
			priorSBStepID = "03-reconcile-singbox"
		} else if m, ok := state.stepData["03-deploy-singbox"]; ok && len(m) > 0 {
			priorSB = m
			priorSBStepID = "03-deploy-singbox"
		} else {
			for sid, m := range state.stepData {
				if _, has := m["reconcileState"]; has {
					priorSB = m
					priorSBStepID = sid
					break
				}
			}
		}
		if priorSBStepID != "" {
			if secMap := state.stepSecrets[priorSBStepID]; len(secMap) > 0 {
				if vlessUUIDRef == "" {
					vlessUUIDRef = strings.TrimSpace(secMap["vless_uuid"])
				}
				if anytlsPassRef == "" {
					anytlsPassRef = strings.TrimSpace(secMap["anytls_password"])
				}
				if hy2PassRef == "" {
					hy2PassRef = strings.TrimSpace(secMap["hy2_password"])
				}
			}
		}
		pickSBInt := func(paramKey, priorKey string, fallback int) int {
			if raw, ok := stepParams[paramKey]; ok && strings.TrimSpace(toStringValue(raw)) != "" {
				return toIntValue(raw, fallback)
			}
			if priorSB != nil {
				if raw, ok := priorSB[priorKey]; ok && strings.TrimSpace(toStringValue(raw)) != "" {
					return toIntValue(raw, fallback)
				}
			}
			return fallback
		}
		hasExplicitParam := func(paramKey string) bool {
			raw, ok := stepParams[paramKey]
			return ok && strings.TrimSpace(toStringValue(raw)) != "" && toIntValue(raw, 0) > 0
		}

		defaultVLESS := 0
		if vlessUUIDRef != "" {
			defaultVLESS = 11443
		}
		vlessListenPort := pickSBInt("vless_port", "vlessPort", defaultVLESS)
		vlessPublicPort := pickSBInt("vless_public_port", "vlessPublicPort", 0)
		if !hasExplicitParam("vless_public_port") && (vlessPublicPort <= 0 || vlessPublicPort == vlessListenPort) {
			if mapped := parseExplicitMappedPublicPort(portRange, vlessListenPort); mapped > 0 {
				vlessPublicPort = mapped
			}
		}
		if vlessPublicPort <= 0 {
			vlessPublicPort = vlessListenPort
		}

		defaultAnyTLS := 0
		if anytlsPassRef != "" {
			defaultAnyTLS = 10443
		}
		anytlsListenPort := pickSBInt("anytls_port", "anytlsPort", defaultAnyTLS)
		anytlsPublicPort := pickSBInt("anytls_public_port", "anytlsPublicPort", 0)
		if !hasExplicitParam("anytls_public_port") && (anytlsPublicPort <= 0 || anytlsPublicPort == anytlsListenPort) {
			if mapped := parseExplicitMappedPublicPort(portRange, anytlsListenPort); mapped > 0 {
				anytlsPublicPort = mapped
			}
		}
		if anytlsPublicPort <= 0 {
			anytlsPublicPort = anytlsListenPort
		}

		defaultHy2 := 0
		if hy2PassRef != "" {
			defaultHy2 = 12443
		}
		hy2ListenPort := pickSBInt("hy2_port", "hy2Port", defaultHy2)
		hy2PublicPort := pickSBInt("hy2_public_port", "hy2PublicPort", 0)
		if !hasExplicitParam("hy2_public_port") && (hy2PublicPort <= 0 || hy2PublicPort == hy2ListenPort) {
			if mapped := parseExplicitMappedPublicPort(portRange, hy2ListenPort); mapped > 0 {
				hy2PublicPort = mapped
			}
		}
		if hy2PublicPort <= 0 {
			hy2PublicPort = hy2ListenPort
		}
		pickSBStr := func(paramKey, priorKey string) string {
			if s := strings.TrimSpace(toStringValue(stepParams[paramKey])); s != "" {
				return s
			}
			if priorSB != nil {
				return strings.TrimSpace(toStringValue(priorSB[priorKey]))
			}
			return ""
		}
		vlessFlow := pickSBStr("vless_flow", "vlessFlow")
		vlessFlowExplicit := false
		if _, ok := stepParams["vless_flow"]; ok {
			vlessFlowExplicit = true
		} else if priorSB != nil {
			if isTruthy(priorSB["vlessFlowExplicit"]) {
				vlessFlowExplicit = true
			} else if _, ok := priorSB["vlessFlow"]; ok {
				vlessFlowExplicit = true
			}
		}
		var anytlsRealityPtr *bool
		if rawVal, ok := stepParams["anytls_reality"]; ok && strings.TrimSpace(toStringValue(rawVal)) != "" {
			b := isTruthy(rawVal)
			anytlsRealityPtr = &b
		} else if priorSB != nil {
			if b, ok := priorSB["anytlsReality"].(bool); ok {
				v := b
				anytlsRealityPtr = &v
			}
		}

		req := ManagedSpeedtestRequest{
			DataDir:                r.repo.DataDir(),
			HostID:                 state.host.ID,
			HostName:               state.host.Name,
			PublicHost:             publicHost,
			PortRange:              portRange,
			PreferredNIC:           strings.TrimSpace(toStringValue(stepParams["preferred_nic"])),
			VLESSPort:              vlessPublicPort,
			VLESSFlow:              vlessFlow,
			VLESSFlowExplicit:      vlessFlowExplicit,
			VLESSSNI:               pickSBStr("vless_sni", "vlessSni"),
			VLESSRealityPublicKey:  pickSBStr("vless_reality_public_key", "vlessRealityPublicKey"),
			VLESSRealityShortID:    pickSBStr("vless_reality_short_id", "vlessRealityShortId"),
			AnyTLSPort:             anytlsPublicPort,
			AnyTLSSNI:              pickSBStr("anytls_sni", "anytlsSni"),
			AnyTLSReality:          anytlsRealityPtr,
			AnyTLSRealityPublicKey: pickSBStr("anytls_reality_public_key", "anytlsRealityPublicKey"),
			AnyTLSRealityShortID:   pickSBStr("anytls_reality_short_id", "anytlsRealityShortId"),
			Hy2Port:                hy2PublicPort,
			Hy2SNI:                 pickSBStr("hy2_sni", "hy2Sni"),
			Hy2CertPEM:             pickSBStr("hy2_cert_pem", "hy2CertPem"),
			Hy2CertSHA256:          pickSBStr("hy2_cert_sha256", "hy2CertSha256"),
			VLESSUUIDRef:           vlessUUIDRef,
			AnyTLSPassRef:          anytlsPassRef,
			Hy2PassRef:             hy2PassRef,
			RealityServer:          pickSBStr("reality_server", "realityServer"),
			RealityPublicKey:       pickSBStr("reality_public_key", "realityPublicKey"),
			RealityShortID:         pickSBStr("reality_short_id", "shortId"),
			TimeoutSec:             toIntValue(stepParams["timeout_sec"], 60),
		}
		var cmdTargets []string
		if anytlsPublicPort > 0 && anytlsPassRef != "" {
			cmdTargets = append(cmdTargets, fmt.Sprintf("anytls://%s:%d", publicHost, anytlsPublicPort))
		}
		if vlessPublicPort > 0 && vlessUUIDRef != "" {
			cmdTargets = append(cmdTargets, fmt.Sprintf("vless://%s:%d", publicHost, vlessPublicPort))
		}
		if hy2PublicPort > 0 && hy2PassRef != "" {
			cmdTargets = append(cmdTargets, fmt.Sprintf("hy2://%s:%d", publicHost, hy2PublicPort))
		}
		speedtestCmdLine := "speedtest-v2 --mode=single --target=cloudflare --bypass-tun"
		if len(cmdTargets) > 0 {
			speedtestCmdLine += " " + strings.Join(cmdTargets, " ")
		}

		res, err := r.probes.RunManagedSingBoxSpeedtest(ctx, req)
		if err != nil {
			cleanErr := ScrubPlainValues(err.Error(), nil, r.vault)
			rec.LogText = fmt.Sprintf("[speedtest] cmd=%s\n[speedtest] error=%s\n", speedtestCmdLine, cleanErr)
			rec.Output = map[string]any{
				"command":    speedtestCmdLine,
				"publicHost": publicHost,
			}
			return nil, err
		}
		if res.PhysicalNIC != "" {
			speedtestCmdLine = fmt.Sprintf("speedtest-v2 --mode=single --target=cloudflare --bypass-tun --nic=%s", res.PhysicalNIC)
			if len(cmdTargets) > 0 {
				speedtestCmdLine += " " + strings.Join(cmdTargets, " ")
			}
		}

		var speedLog strings.Builder
		engineTag := "speedtest-v2"
		if res.Details != nil {
			if eng := strings.TrimSpace(toStringValue(res.Details["engine"])); eng != "" {
				engineTag = eng
			}
		}
		fmt.Fprintf(&speedLog, "[speedtest] engine=%s mode=single target=cloudflare\n", engineTag)
		if res.PhysicalNIC != "" {
			physIP := ""
			if res.Details != nil {
				physIP = strings.TrimSpace(toStringValue(res.Details["physicalIp"]))
			}
			if physIP != "" {
				fmt.Fprintf(&speedLog, "[speedtest] nic=%s (%s) tun_bypass=%v\n", res.PhysicalNIC, physIP, res.TunBypassVerified)
			} else {
				fmt.Fprintf(&speedLog, "[speedtest] nic=%s tun_bypass=%v\n", res.PhysicalNIC, res.TunBypassVerified)
			}
		}
		for _, p := range res.Protocols {
			protoName := strings.ToUpper(strings.TrimSpace(toStringValue(p["protocol"])))
			if protoName == "" {
				protoName = "PROXY"
			}
			pPort := toIntValue(p["port"], 0)
			targetAddr := publicHost
			if pPort > 0 {
				targetAddr = fmt.Sprintf("%s:%d", publicHost, pPort)
			}
			if isTruthy(p["reachable"]) {
				down := toFloat64Value(p["singleMbps"])
				if down <= 0 {
					down = toFloat64Value(p["singleStreamMbps"])
				}
				if down <= 0 {
					down = toFloat64Value(p["concurrentMbps"])
				}
				rtt := toFloat64Value(p["idleRttMs"])
				if rtt <= 0 {
					rtt = toFloat64Value(p["ttfbMs"])
				}
				jitter := toFloat64Value(p["jitterMs"])
				if jitter > 0 {
					fmt.Fprintf(&speedLog, "[speedtest] %s %s -> OK | idle=%.1fms jitter=%.1fms down=%.1fMbps\n", protoName, targetAddr, rtt, jitter, down)
				} else {
					fmt.Fprintf(&speedLog, "[speedtest] %s %s -> OK | rtt=%.0fms down=%.1fMbps\n", protoName, targetAddr, rtt, down)
				}
			} else {
				errTxt := strings.TrimSpace(toStringValue(p["error"]))
				if errTxt == "" {
					errTxt = "unreachable"
				}
				fmt.Fprintf(&speedLog, "[speedtest] %s %s -> FAIL | %s\n", protoName, targetAddr, errTxt)
			}
		}
		rec.LogText = ScrubPlainValues(speedLog.String(), nil, r.vault)
		if rec.LogText != "" {
			r.emitEvent("flow:step_log", map[string]any{
				"runId":  runID,
				"slug":   det.Summary.Slug,
				"hostId": state.host.ID,
				"stepId": step.ID,
				"stream": "stdout",
				"chunk":  rec.LogText,
			})
		}

		rec.Summary = res.Summary
		if rec.Summary == "" {
			rec.Summary = fmt.Sprintf("本机网卡直连测速完成: %.1f Mbps / %.0f ms (%s)", res.DownloadMbps, res.LatencyMs, res.RecommendedPrimary)
		}
		speedtestObj := buildStructuredSpeedtestOutput(res, vlessPublicPort, anytlsPublicPort)
		rec.Output = map[string]any{
			"command":            speedtestCmdLine,
			"publicHost":         publicHost,
			"reachable":          res.Reachable,
			"recommendedPrimary": res.RecommendedPrimary,
			"physicalNic":        res.PhysicalNIC,
			"tunBypassVerified":  res.TunBypassVerified,
			"downloadMbps":       res.DownloadMbps,
			"latencyMs":          res.LatencyMs,
			"speedTag":           res.SpeedTag,
			"vlessPublicPort":    vlessPublicPort,
			"anytlsPublicPort":   anytlsPublicPort,
			"hy2PublicPort":      hy2PublicPort,
			"protocols":          speedtestObj["protocols"],
			"speedtest":          speedtestObj,
		}
		var effResults []EffectExecutionResult
		var arts []map[string]any

		// Auto-register self-hosted node in internal/subscription
		if r.subs != nil && res.Reachable {
			nodePayload := map[string]any{
				"hostId":                 state.host.ID,
				"hostName":               state.host.Name,
				"publicHost":             publicHost,
				"hostPortRange":          state.host.PortRange,
				"networkMode":            state.host.NetworkMode,
				"recommendedPrimary":     res.RecommendedPrimary,
				"vlessPort":              vlessPublicPort,
				"anytlsPort":             anytlsPublicPort,
				"hy2Port":                hy2PublicPort,
				"vlessListenPort":        vlessListenPort,
				"anytlsListenPort":       anytlsListenPort,
				"hy2ListenPort":          hy2ListenPort,
				"vlessPublicPort":        vlessPublicPort,
				"anytlsPublicPort":       anytlsPublicPort,
				"hy2PublicPort":          hy2PublicPort,
				"vlessFlow":              req.VLESSFlow,
				"vlessFlowExplicit":      req.VLESSFlowExplicit,
				"vlessSni":               req.VLESSSNI,
				"vlessRealityPublicKey":  req.VLESSRealityPublicKey,
				"vlessRealityShortId":    req.VLESSRealityShortID,
				"anytlsSni":              req.AnyTLSSNI,
				"anytlsRealityPublicKey": req.AnyTLSRealityPublicKey,
				"anytlsRealityShortId":   req.AnyTLSRealityShortID,
				"hy2Sni":                 req.Hy2SNI,
				"hy2CertPem":             req.Hy2CertPEM,
				"hy2CertSha256":          req.Hy2CertSHA256,
				"vlessUuidRef":           req.VLESSUUIDRef,
				"anytlsPassRef":          req.AnyTLSPassRef,
				"hy2PassRef":             req.Hy2PassRef,
				"realityServer":          req.RealityServer,
				"realityPublicKey":       req.RealityPublicKey,
				"realityShortId":         req.RealityShortID,
				"downloadMbps":           res.DownloadMbps,
				"latencyMs":              res.LatencyMs,
				"protocols":              res.Protocols,
			}
			if res.Details != nil {
				if v2ResMap, ok := res.Details["v2Results"]; ok && v2ResMap != nil {
					nodePayload["v2Results"] = v2ResMap
				}
			}
			if req.AnyTLSReality != nil {
				nodePayload["anytlsReality"] = *req.AnyTLSReality
			}
			nodeOut, nerr := r.subs.UpsertFlowNode(ctx, state.host.ID, nodePayload)
			if nerr != nil {
				effResults = append(effResults, EffectExecutionResult{Type: EffectNodeUpsert, Status: "error", Message: nerr.Error()})
			} else {
				effResults = append(effResults, EffectExecutionResult{Type: EffectNodeUpsert, Status: "ok", Message: "self-hosted node registered", Data: nodeOut})
			}
		}

		// Auto-tag speed dimension on host (preserving manual tags_json!)
		if r.hosts != nil && state.host.ID != "" && res.Reachable {
			speedTag := strings.TrimSpace(res.SpeedTag)
			if speedTag == "" {
				switch {
				case res.DownloadMbps >= 100:
					speedTag = "高速"
				case res.DownloadMbps >= 20:
					speedTag = "可用"
				default:
					speedTag = "偏慢"
				}
			}
			if terr := r.hosts.UpsertHostAutoTags(ctx, state.host.ID, map[string]string{"speed": speedTag}); terr == nil {
				effResults = append(effResults, EffectExecutionResult{Type: EffectHostSetTags, Status: "ok", Message: "speed tag: " + speedTag})
			}
		}

		// Emit offline VLESS/AnyTLS/Hysteria2 URI & QR artifact
		if res.VLESSURI != "" || res.AnyTLSURI != "" || res.Hy2URI != "" || res.QRPayload != "" {
			art := map[string]any{
				"runId":  runID,
				"slug":   det.Summary.Slug,
				"stepId": step.ID,
				"hostId": state.host.ID,
				"kind":   "singbox_share_bundle",
				"payload": map[string]any{
					"recommendedPrimary": res.RecommendedPrimary,
					"vlessUri":           res.VLESSURI,
					"anytlsUri":          res.AnyTLSURI,
					"hy2Uri":             res.Hy2URI,
					"qrPayload":          res.QRPayload,
				},
			}
			arts = append(arts, art)
			r.emitEvent("flow:artifact", art)
			effResults = append(effResults, EffectExecutionResult{Type: EffectArtifactEmit, Status: "ok", Message: "offline URI/QR emitted"})
		}

		rec.Effects = effResults
		if !res.Reachable {
			return arts, fmt.Errorf("managed sing-box speedtest failed: protocols unreachable on %s", publicHost)
		}
		return arts, nil

	case AppSubPublish:
		if r.subs == nil {
			return nil, fmt.Errorf("subscription port unavailable for %s", AppSubPublish)
		}
		profileID := strings.TrimSpace(toStringValue(stepParams["profile_id"]))
		syncExt := isTruthy(stepParams["sync_external"])
		out, err := r.subs.SyncAndPublish(ctx, profileID, syncExt)
		if err != nil {
			return nil, err
		}
		rec.Output = out
		rec.Summary = "订阅配置已同步并发布"
		return nil, nil

	case AppAPICall:
		if r.connectors == nil {
			return nil, fmt.Errorf("connector port unavailable for %s", AppAPICall)
		}
		connID := strings.TrimSpace(toStringValue(stepParams["connector_id"]))
		epID := strings.TrimSpace(toStringValue(stepParams["endpoint_id"]))
		out, err := r.connectors.CallAPI(ctx, connID, epID, stepParams)
		if err != nil {
			return nil, err
		}
		rec.Output = out
		rec.Summary = fmt.Sprintf("外部连接器 %s/%s 调用成功", connID, epID)
		return nil, nil

	default:
		return nil, fmt.Errorf("unsupported app uses %q", step.Uses)
	}
}

func (r *Runner) execPerHostAgentStep(
	ctx context.Context,
	runID string,
	det FlowDetail,
	step FlowStep,
	state *hostExecState,
	scope map[string]any,
	rec *FlowRunStepRecord,
) (string, error) {
	if r.agentJudge == nil {
		return AgentDecisionStop, fmt.Errorf("agent judge port unavailable for step %s", step.ID)
	}
	// Bound per-host agent concurrency to 2 to prevent LLM rate-limit bursts.
	select {
	case r.agentPerHostSem <- struct{}{}:
	case <-ctx.Done():
		return AgentDecisionStop, ctx.Err()
	}
	defer func() { <-r.agentPerHostSem }()

	res, err := r.agentJudge.Judge(ctx, AgentJudgeRequest{
		FlowSlug: det.Summary.Slug,
		FlowName: det.Spec.Name,
		RunID:    runID,
		StepID:   step.ID,
		Scope:    AgentScopePerHost,
		HostID:   state.host.ID,
		Rule:     step.AgentRule,
		Context:  scope,
	})
	if err != nil {
		return AgentDecisionStop, err
	}
	dec := normalizeAgentDecision(res.Decision)
	rec.Summary = res.Reason
	if rec.Summary == "" {
		rec.Summary = "Agent 决策: " + dec
	}
	out := map[string]any{
		"decision": dec,
		"reason":   res.Reason,
		"modelId":  res.ModelID,
	}
	for k, v := range res.Vars {
		out[k] = v
	}
	rec.Output = out
	return dec, nil
}

func (r *Runner) execAggregateAgentStep(
	ctx context.Context,
	runID string,
	det FlowDetail,
	step FlowStep,
	stepIdx int,
	hostInfos []HostInfo,
	hostScopes map[string]*hostExecState,
	effParams map[string]any,
) (FlowRunStepRecord, string, error) {
	started := time.Now().UTC()
	rec := FlowRunStepRecord{
		RunID:     runID,
		Slug:      det.Summary.Slug,
		HostID:    "aggregate",
		StepID:    step.ID,
		StepIndex: stepIdx,
		Kind:      step.Kind,
		Status:    StepStatusPassed,
		StartedAt: started.Format(time.RFC3339),
	}
	if r.agentJudge == nil {
		rec.Status = StepStatusFailed
		rec.Summary = "agent judge port unavailable"
		rec.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		return rec, AgentDecisionStop, fmt.Errorf("agent judge port unavailable")
	}

	hostsSummary := make(map[string]any, len(hostInfos))
	for _, hi := range hostInfos {
		hs := hostScopes[hi.ID]
		hostsSummary[hi.ID] = map[string]any{
			"hostName": hi.Name,
			"status":   hs.result.Status,
			"steps":    hs.stepData,
		}
	}
	res, err := r.agentJudge.Judge(ctx, AgentJudgeRequest{
		FlowSlug: det.Summary.Slug,
		FlowName: det.Spec.Name,
		RunID:    runID,
		StepID:   step.ID,
		Scope:    AgentScopeAggregate,
		Rule:     step.AgentRule,
		Context: map[string]any{
			"params": effParams,
			"hosts":  hostsSummary,
		},
	})
	rec.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	rec.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		rec.Status = StepStatusFailed
		rec.Summary = ScrubPlainValues(err.Error(), nil, r.vault)
		r.emitEvent("flow:step_update", rec)
		return rec, AgentDecisionStop, err
	}

	dec := normalizeAgentDecision(res.Decision)
	rec.Summary = res.Reason
	if rec.Summary == "" {
		rec.Summary = "汇总决策: " + dec
	}
	out := map[string]any{
		"decision": dec,
		"reason":   res.Reason,
		"modelId":  res.ModelID,
	}
	for k, v := range res.Vars {
		out[k] = v
	}
	rec.Output = out
	// Share aggregate vars into every host's stepData for downstream `when` / template access.
	for _, hi := range hostInfos {
		hs := hostScopes[hi.ID]
		hs.stepData[step.ID] = out
		hs.stepStatus[step.ID] = StepStatusPassed
	}
	if dec == AgentDecisionStop {
		rec.Status = StepStatusFailed
	} else if dec == AgentDecisionPauseForHuman {
		rec.Status = StepStatusPaused
	}
	r.emitEvent("flow:step_update", rec)
	return rec, dec, nil
}

func (r *Runner) resolveTargetHosts(ctx context.Context, spec FlowSpec, binding FlowBinding, opts RunOptions) ([]HostInfo, error) {
	var requestedIDs []string

	// 1. Retry failed or choice-paused hosts from a previous run
	if retryID := strings.TrimSpace(opts.RetryRunID); retryID != "" && r.store != nil {
		if steps, err := r.store.ListRunSteps(ctx, retryID, ""); err == nil {
			failedSet := make(map[string]bool)
			for _, st := range steps {
				if st.HostID != "" && st.HostID != "aggregate" && (st.Status == StepStatusFailed || st.Status == StepStatusNeedsRescue || st.Status == StepStatusAborted || st.Status == StepStatusWaitingChoice) {
					failedSet[st.HostID] = true
				}
			}
			for id := range failedSet {
				requestedIDs = append(requestedIDs, id)
			}
			sort.Strings(requestedIDs)
		}
	}

	// 2. Explicit RunOptions.HostIDs override saved binding
	if len(opts.HostIDs) > 0 {
		requestedIDs = opts.HostIDs
	} else if len(requestedIDs) == 0 {
		if strings.EqualFold(binding.Mode, "dynamic") && r.hosts != nil {
			all, err := r.hosts.ListHosts(ctx)
			if err != nil {
				return nil, err
			}
			for _, h := range all {
				if hostMatchesSelector(h, binding.Selector) {
					requestedIDs = append(requestedIDs, h.ID)
				}
			}
		} else {
			requestedIDs = binding.HostIDs
		}
	}

	// Deduplicate preserving order
	seen := make(map[string]bool, len(requestedIDs))
	cleanIDs := make([]string, 0, len(requestedIDs))
	for _, id := range requestedIDs {
		cid := strings.TrimSpace(id)
		if cid != "" && !seen[cid] {
			seen[cid] = true
			cleanIDs = append(cleanIDs, cid)
		}
	}

	if len(cleanIDs) == 0 {
		if flowRequiresRemoteHost(spec) {
			return nil, fmt.Errorf("%w: at least one target host is required", ErrFlowInvalid)
		}
		return []HostInfo{{ID: "local", Name: "localhost", Host: "127.0.0.1"}}, nil
	}

	out := make([]HostInfo, 0, len(cleanIDs))
	var firstMissingErr error
	for _, id := range cleanIDs {
		if r.hosts != nil && id != "local" {
			hi, err := r.hosts.GetHost(ctx, id)
			if err != nil {
				if firstMissingErr == nil {
					firstMissingErr = fmt.Errorf("resolve host %q: %w", id, err)
				}
				continue
			}
			out = append(out, hi)
		} else {
			out = append(out, HostInfo{ID: id, Name: id})
		}
	}
	if len(out) == 0 && firstMissingErr != nil {
		return nil, firstMissingErr
	}
	return out, nil
}

func flowRequiresRemoteHost(spec FlowSpec) bool {
	for _, st := range spec.Steps {
		if !st.IsEnabled() {
			continue
		}
		if st.Kind == KindScript || (st.Kind == KindApp && strings.TrimSpace(st.Uses) == AppSingBoxReconcile) {
			return true
		}
	}
	return false
}

func hostMatchesSelector(h HostInfo, sel map[string]any) bool {
	if len(sel) == 0 {
		return true
	}
	if role := strings.TrimSpace(toStringValue(sel["role"])); role != "" && !strings.EqualFold(h.Role, role) {
		return false
	}
	if region := strings.TrimSpace(toStringValue(sel["region"])); region != "" && !strings.EqualFold(h.Region, region) {
		return false
	}
	if tag := strings.TrimSpace(toStringValue(sel["tag"])); tag != "" {
		found := false
		for _, t := range h.Tags {
			if strings.EqualFold(t, tag) {
				found = true
				break
			}
		}
		if !found {
			for _, v := range h.AutoTags {
				if strings.EqualFold(v, tag) {
					found = true
					break
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func resolveStepWindow(steps []FlowStep, opts RunOptions) (int, int, error) {
	if len(steps) == 0 {
		return 0, 0, fmt.Errorf("%w: flow has no steps", ErrFlowInvalid)
	}
	if onlyID := strings.TrimSpace(opts.OnlyStepID); onlyID != "" {
		for i, st := range steps {
			if st.ID == onlyID {
				return i, i, nil
			}
		}
		return 0, 0, fmt.Errorf("%w: step %q not found", ErrFlowNotFound, onlyID)
	}
	startIdx := opts.StartFromIndex
	if fromID := strings.TrimSpace(opts.StartFromStepID); fromID != "" {
		found := -1
		for i, st := range steps {
			if st.ID == fromID {
				found = i
				break
			}
		}
		if found < 0 {
			return 0, 0, fmt.Errorf("%w: start step %q not found", ErrFlowNotFound, fromID)
		}
		startIdx = found
	}
	if startIdx < 0 || startIdx >= len(steps) {
		return 0, 0, fmt.Errorf("%w: start index %d out of range", ErrFlowInvalid, startIdx)
	}
	return startIdx, len(steps) - 1, nil
}

func mergeFlowParams(decls []FlowParam, bound map[string]any, override map[string]any) map[string]any {
	out := make(map[string]any)
	for _, p := range decls {
		if p.Default != nil {
			out[p.Name] = p.Default
		}
	}
	for k, v := range bound {
		if v != nil {
			out[k] = v
		}
	}
	for k, v := range override {
		if v != nil {
			out[k] = v
		}
	}
	return out
}

func normalizeAgentDecision(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AgentDecisionContinue:
		return AgentDecisionContinue
	case AgentDecisionStop:
		return AgentDecisionStop
	case AgentDecisionSkipNext:
		return AgentDecisionSkipNext
	case AgentDecisionPauseForHuman:
		return AgentDecisionPauseForHuman
	default:
		return AgentDecisionContinue
	}
}

func sanitizeEnvName(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "PARAM"
	}
	return b.String()
}

func toIntValue(v any, def int) int {
	switch t := v.(type) {
	case int:
		if t > 0 {
			return t
		}
	case int64:
		if t > 0 {
			return int(t)
		}
	case float64:
		if t > 0 {
			return int(t)
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func copyDirClean(srcDir, dstDir string) error {
	return filepath.Walk(srcDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(srcDir, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		if defaultBundleIgnoreNames[info.Name()] {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dstDir, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, rberr := os.ReadFile(p)
		if rberr != nil {
			return rberr
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if ext == ".sh" || ext == ".bash" {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
		mode := os.FileMode(0o644)
		if runtime.GOOS != "windows" && (ext == ".sh" || ext == ".bash" || ext == ".py") {
			mode = 0o755
		}
		return os.WriteFile(target, data, mode)
	})
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
