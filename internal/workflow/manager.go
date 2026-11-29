package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
	"routehelm/internal/workflow/blocks"
)

type runResumeLock struct {
	mu   sync.Mutex
	refs int
}

type Manager struct {
	store      *store.Store
	vault      *vault.Vault
	cfg        *config.Manager
	i18nEng    *i18n.Engine
	sshMgr     *ssh.Manager
	agentMgr   *agent.Manager
	httpClient *http.Client
	reg        *blocks.Registry
	emitFn     func(event string, data any)
	logFn      func(category, level, source, message string, meta map[string]any)

	mu          sync.Mutex
	activeRuns  map[string]context.CancelFunc
	activeRunWF map[string]string
	pausedRuns  map[string]*pausedRunCtx
	runResumeMu map[string]*runResumeLock
	cronJobs    map[string]*cronEntry
	cronStopCh  chan struct{}
	cronStarted bool
	cronCtx     context.Context
	cronCancel  context.CancelFunc
	cronSem     chan struct{}
	cronWg      sync.WaitGroup
}

type cronEntry struct {
	workflowID string
	sched      *CronSchedule
	lastMinute string
}

type pausedHostCtx struct {
	hostID        string
	nodeID        string
	pendingHITLID string
	stage         string
	vars          map[string]any
	upstream      map[string]map[string]any
	pending       []string
	executed      map[string]bool
}

type pausedRunCtx struct {
	hostQueue   []string
	pausedHosts map[string]*pausedHostCtx
	pauseOrder  []string
}

type hostRunSyncMeta struct {
	runID         string
	workflowID    string
	workflowName  string
	triggerSource string
	isMultiHost   bool
}

type dagRunContext struct {
	runID        string
	workflowID   string
	workflowName string
	hostIDs      []string
	def          Definition
}

func makeHostRunSyncMeta(detail RunDetail) hostRunSyncMeta {
	return hostRunSyncMeta{
		runID:         detail.ID,
		workflowID:    detail.WorkflowID,
		workflowName:  detail.WorkflowName,
		triggerSource: detail.TriggerSource,
		isMultiHost:   len(detail.HostIDs) > 1,
	}
}

func makeDAGRunContext(detail RunDetail) dagRunContext {
	return dagRunContext{
		runID:        detail.ID,
		workflowID:   detail.WorkflowID,
		workflowName: detail.WorkflowName,
		hostIDs:      append([]string(nil), detail.HostIDs...),
		def:          detail.DefinitionSnapshot,
	}
}

func NewManager(
	st *store.Store,
	v *vault.Vault,
	cfg *config.Manager,
	eng *i18n.Engine,
	sshMgr *ssh.Manager,
	agentMgr *agent.Manager,
	httpClient *http.Client,
	emitFn func(event string, data any),
	logFn func(category, level, source, message string, meta map[string]any),
) *Manager {
	if httpClient == nil {
		httpClient = netsec.NewSafeHTTPClient(30*time.Second, false, nil, nil)
	}
	cronCtx, cronCancel := context.WithCancel(context.Background())
	m := &Manager{
		store:       st,
		vault:       v,
		cfg:         cfg,
		i18nEng:     eng,
		sshMgr:      sshMgr,
		agentMgr:    agentMgr,
		httpClient:  httpClient,
		reg:         blocks.NewRegistry(),
		emitFn:      emitFn,
		logFn:       logFn,
		activeRuns:  make(map[string]context.CancelFunc),
		activeRunWF: make(map[string]string),
		pausedRuns:  make(map[string]*pausedRunCtx),
		runResumeMu: make(map[string]*runResumeLock),
		cronJobs:    make(map[string]*cronEntry),
		cronStopCh:  make(chan struct{}),
		cronCtx:     cronCtx,
		cronCancel:  cronCancel,
		cronSem:     make(chan struct{}, 8),
	}
	if st != nil {
		if n, err := st.ReconcileOrphanedWorkflowRuns(context.Background()); err == nil && n > 0 {
			m.logEvent("workflow", "warn", "workflow.recovery", fmt.Sprintf("Reconciled %d orphaned workflow run(s) after restart", n), map[string]any{"count": n})
		}
	}
	if v != nil && st != nil {
		v.AddRefScanner(m.VaultRefScanner())
	}
	m.syncCronFromStore(context.Background())
	return m
}

// VaultRefScanner inspects all persisted workflow definitions for vault:// credential references
// (e.g. action.probe_deploy secretRef, action.notify_export r2SecretRef) so Vault Delete/CleanupOrphans
// never destroys active workflow secrets.
func (m *Manager) VaultRefScanner() vault.SettingsRefScanner {
	return func(ctx context.Context) (map[string][]vault.CredentialRefUsage, error) {
		out := make(map[string][]vault.CredentialRefUsage)
		if m == nil || m.store == nil {
			return out, nil
		}
		rows, err := m.store.ListWorkflows(ctx)
		if err != nil {
			return out, err
		}
		for _, r := range rows {
			def := recordToDefinition(r)
			for _, n := range def.Nodes {
				collectWorkflowVaultRefs(out, def.ID, n.ID, "", n.Params, r.UpdatedAt)
			}
		}
		return out, nil
	}
}

func collectWorkflowVaultRefs(out map[string][]vault.CredentialRefUsage, wfID, nodeID, path string, val any, updatedAt string) {
	switch tv := val.(type) {
	case string:
		s := strings.TrimSpace(tv)
		if vault.IsValidVaultRef(s) {
			field := nodeID
			if path != "" {
				field = nodeID + "." + path
			}
			out[s] = append(out[s], vault.CredentialRefUsage{
				CredRef:   s,
				OwnerType: "workflow",
				OwnerID:   wfID,
				Field:     field,
				CreatedAt: updatedAt,
			})
		}
	case map[string]any:
		for k, v := range tv {
			nextPath := k
			if path != "" {
				nextPath = path + "." + k
			}
			collectWorkflowVaultRefs(out, wfID, nodeID, nextPath, v, updatedAt)
		}
	case []any:
		for i, v := range tv {
			nextPath := fmt.Sprintf("%s[%d]", path, i)
			collectWorkflowVaultRefs(out, wfID, nodeID, nextPath, v, updatedAt)
		}
	}
}

// ReloadCronFromStore clears stale in-memory cron registrations and reloads them from SQLite
// (e.g. immediately after an updater snapshot rollback).
func (m *Manager) ReloadCronFromStore(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.cronJobs = make(map[string]*cronEntry)
	m.mu.Unlock()
	m.syncCronFromStore(ctx)
}

func (m *Manager) lockRunResume(runID string) func() {
	m.mu.Lock()
	rl := m.runResumeMu[runID]
	if rl == nil {
		rl = &runResumeLock{}
		m.runResumeMu[runID] = rl
	}
	rl.refs++
	m.mu.Unlock()
	rl.mu.Lock()
	return func() {
		rl.mu.Unlock()
		m.mu.Lock()
		rl.refs--
		if rl.refs <= 0 {
			if _, isActive := m.activeRuns[runID]; !isActive {
				if _, isPaused := m.pausedRuns[runID]; !isPaused {
					delete(m.runResumeMu, runID)
				}
			}
		}
		m.mu.Unlock()
	}
}

func copyStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func copyBoolMap(in map[string]bool) map[string]bool {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]bool, len(in))
	for k, v := range in {
		if v {
			out[k] = true
		}
	}
	return out
}

func (m *Manager) savePausedHost(
	runID, hostID, nodeID, hitlID, stage string,
	vars map[string]any,
	upstream map[string]map[string]any,
	pending []string,
	executed map[string]bool,
	hostQueue []string,
	setQueue bool,
) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pr := m.pausedRuns[runID]
	if pr == nil {
		pr = &pausedRunCtx{pausedHosts: make(map[string]*pausedHostCtx)}
		m.pausedRuns[runID] = pr
	}
	if _, exists := pr.pausedHosts[hostID]; !exists {
		pr.pauseOrder = append(pr.pauseOrder, hostID)
	}
	pr.pausedHosts[hostID] = &pausedHostCtx{
		hostID:        hostID,
		nodeID:        nodeID,
		pendingHITLID: hitlID,
		stage:         stage,
		vars:          vars,
		upstream:      upstream,
		pending:       copyStringSlice(pending),
		executed:      copyBoolMap(executed),
	}
	if setQueue {
		pr.hostQueue = append([]string(nil), hostQueue...)
	}
}

func (m *Manager) setPausedHostQueue(runID string, hostQueue []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pr := m.pausedRuns[runID]; pr != nil {
		pr.hostQueue = append([]string(nil), hostQueue...)
	}
}

func (m *Manager) StartCronLoop() {
	m.mu.Lock()
	if m.cronStarted {
		m.mu.Unlock()
		return
	}
	m.cronStarted = true
	stopCh := m.cronStopCh
	m.mu.Unlock()

	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case now := <-ticker.C:
				m.evaluateCronTick(now.In(time.Local))
			}
		}
	}()
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if m.cronCancel != nil {
		m.cronCancel()
	}
	if m.cronStopCh != nil {
		select {
		case <-m.cronStopCh:
		default:
			close(m.cronStopCh)
		}
	}
	cancels := make([]context.CancelFunc, 0, len(m.activeRuns))
	for _, fn := range m.activeRuns {
		cancels = append(cancels, fn)
	}
	m.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	m.cronWg.Wait()
	return nil
}

func (m *Manager) Registry() *blocks.Registry {
	return m.reg
}

func (m *Manager) ListBlocks() []blocks.BlockMeta {
	return m.reg.ListMeta()
}

func (m *Manager) ListTemplates() []OfficialTemplateMeta {
	return OfficialTemplates()
}

func (m *Manager) emit(event string, data any) {
	if m.emitFn == nil {
		return
	}
	if m.vault != nil {
		data = m.vault.ScrubAny(data)
	}
	m.emitFn(event, data)
}

func (m *Manager) logEvent(cat, level, source, msg string, meta map[string]any) {
	if m.logFn == nil {
		return
	}
	if m.vault != nil {
		msg = m.vault.ScrubText(msg)
	}
	m.logFn(cat, level, source, msg, meta)
}

func (m *Manager) ActiveRunsCount() int {
	m.mu.Lock()
	seen := make(map[string]struct{}, len(m.activeRuns)+len(m.pausedRuns))
	for runID := range m.activeRuns {
		seen[runID] = struct{}{}
	}
	for runID := range m.pausedRuns {
		seen[runID] = struct{}{}
	}
	memCount := len(seen)
	m.mu.Unlock()
	if m.store != nil {
		runs, err := m.store.ListWorkflowRuns(context.Background(), "", 50)
		if err == nil {
			dbCount := 0
			for _, r := range runs {
				if r.Status == "running" || r.Status == "waiting_hitl" || r.Status == "waiting_gate" || r.Status == "canary_pending" {
					dbCount++
				}
			}
			if dbCount > memCount {
				return dbCount
			}
		}
	}
	return memCount
}

func (m *Manager) ListActiveCronSessions() []map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []map[string]string
	for wfID, entry := range m.cronJobs {
		name := wfID
		if wf, err := m.store.GetWorkflow(context.Background(), wfID); err == nil && wf.Name != "" {
			name = wf.Name
		}
		out = append(out, map[string]string{
			"workflowId": wfID,
			"name":       name,
			"cronExpr":   entry.sched.Expr,
			"kind":       "CRON",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["workflowId"] < out[j]["workflowId"] })
	return out
}

// --- Workflow CRUD & Template Cloning ---

func (m *Manager) ListWorkflows(ctx context.Context) ([]Definition, error) {
	rows, err := m.store.ListWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Definition, 0, len(rows))
	for _, r := range rows {
		def := recordToDefinition(r)
		out = append(out, def)
	}
	return out, nil
}

func (m *Manager) GetWorkflow(ctx context.Context, id string) (Definition, error) {
	if tpl, ok := FindOfficialTemplate(id); ok {
		return tpl.Definition, nil
	}
	rec, err := m.store.GetWorkflow(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrWorkflowNotFound) {
			return Definition{}, fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
		}
		return Definition{}, err
	}
	return recordToDefinition(rec), nil
}

func (m *Manager) CloneTemplate(ctx context.Context, templateID, customName string, targetHostIDs []string) (Definition, error) {
	tpl, ok := FindOfficialTemplate(templateID)
	if !ok {
		return Definition{}, fmt.Errorf("%w: official template %q", ErrWorkflowNotFound, templateID)
	}
	def := cloneDefinition(tpl.Definition)
	def.ID = "wf_" + uuid.NewString()[:12]
	def.IsOfficial = false
	def.TemplateID = tpl.ID
	if strings.TrimSpace(customName) != "" {
		def.Name = strings.TrimSpace(customName)
	} else {
		def.Name = tpl.NameZH
	}
	if len(targetHostIDs) > 0 {
		def.TargetHostIDs = append([]string(nil), targetHostIDs...)
	}
	return m.SaveWorkflow(ctx, def)
}

func (m *Manager) SaveWorkflow(ctx context.Context, def Definition) (Definition, error) {
	if def.IsOfficial {
		return Definition{}, ErrOfficialImmutable
	}
	if _, isTpl := FindOfficialTemplate(def.ID); isTpl {
		return Definition{}, ErrOfficialImmutable
	}
	if strings.TrimSpace(def.ID) == "" {
		def.ID = "wf_" + uuid.NewString()[:12]
	} else {
		if existing, err := m.store.GetWorkflow(ctx, def.ID); err == nil && existing.IsOfficial {
			return Definition{}, ErrOfficialImmutable
		}
	}
	if strings.TrimSpace(def.Name) == "" {
		def.Name = "Untitled Workflow"
	}
	// Deduplicate workflow name across distinct IDs (T2-F15-02)
	def.Name = m.ensureUniqueName(ctx, def.ID, def.Name)

	if strings.TrimSpace(def.DefaultMode) == "" {
		def.DefaultMode = "canary"
	}
	if strings.TrimSpace(def.DefaultFailPolicy) == "" {
		def.DefaultFailPolicy = "stop_on_error"
	}
	// Sync trigger.cron node params.cronExpr <-> top-level def.CronExpr so edits in NodeInspector take effect.
	for i := range def.Nodes {
		if def.Nodes[i].BlockType != "trigger.cron" || def.Nodes[i].Policy.Disabled {
			continue
		}
		nodeExpr := strings.TrimSpace(strAnyParam(def.Nodes[i].Params, "cronExpr"))
		if strings.TrimSpace(def.CronExpr) == "" && nodeExpr != "" {
			def.CronExpr = nodeExpr
		} else if nodeExpr != "" && nodeExpr != strings.TrimSpace(def.CronExpr) {
			// If top-level CronExpr matches previous stored value, prefer the newly edited node param;
			// otherwise propagate top-level CronExpr down to the trigger node.
			prevStoredExpr := ""
			if existing, gerr := m.store.GetWorkflow(ctx, def.ID); gerr == nil {
				prevStoredExpr = strings.TrimSpace(existing.CronExpr)
			}
			if strings.TrimSpace(def.CronExpr) == prevStoredExpr {
				def.CronExpr = nodeExpr
			} else {
				if def.Nodes[i].Params == nil {
					def.Nodes[i].Params = map[string]any{}
				}
				def.Nodes[i].Params["cronExpr"] = strings.TrimSpace(def.CronExpr)
			}
		} else if strings.TrimSpace(def.CronExpr) != "" {
			if def.Nodes[i].Params == nil {
				def.Nodes[i].Params = map[string]any{}
			}
			def.Nodes[i].Params["cronExpr"] = strings.TrimSpace(def.CronExpr)
		}
	}

	if strings.TrimSpace(def.CronExpr) != "" {
		if _, err := ParseCron(def.CronExpr); err != nil {
			return Definition{}, err
		}
	} else if def.CronEnabled {
		return Definition{}, fmt.Errorf("%w: cron expression cannot be empty when enabled", ErrInvalidCron)
	}

	report := ValidateDAG(def, m.reg)
	if !report.Valid {
		return Definition{}, fmt.Errorf("%w: %s", ErrDAGInvalid, report.Issues[0].Message)
	}

	defBytes, _ := json.Marshal(def)
	rec, err := m.store.UpsertWorkflow(ctx, m.vault, store.WorkflowRecord{
		ID:                def.ID,
		Name:              def.Name,
		Description:       def.Description,
		IsOfficial:        false,
		TemplateID:        def.TemplateID,
		CronExpr:          strings.TrimSpace(def.CronExpr),
		CronEnabled:       def.CronEnabled,
		LastCronAt:        def.LastCronAt,
		DefaultMode:       def.DefaultMode,
		DefaultFailPolicy: def.DefaultFailPolicy,
		DefinitionJSON:    string(defBytes),
	})
	if err != nil {
		return Definition{}, err
	}
	saved := recordToDefinition(rec)
	m.registerOrRemoveCron(saved)
	m.emit("workflow:event", map[string]any{"action": "saved", "workflow": saved})
	return saved, nil
}

func (m *Manager) DeleteWorkflow(ctx context.Context, id string) error {
	if _, isTpl := FindOfficialTemplate(id); isTpl {
		return ErrOfficialImmutable
	}
	if rec, err := m.store.GetWorkflow(ctx, id); err == nil && rec.IsOfficial {
		return ErrOfficialImmutable
	}
	m.unregisterCron(id)

	// Cancel any active runs and drop paused states belonging to this workflow before deletion.
	m.mu.Lock()
	var cancels []context.CancelFunc
	for runID, wfID := range m.activeRunWF {
		if wfID == id {
			if cancel, ok := m.activeRuns[runID]; ok {
				cancels = append(cancels, cancel)
			}
			delete(m.pausedRuns, runID)
			delete(m.runResumeMu, runID)
		}
	}
	m.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}

	if err := m.store.DeleteWorkflow(ctx, id); err != nil {
		if errors.Is(err, store.ErrWorkflowNotFound) {
			return fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
		}
		return err
	}
	m.emit("workflow:event", map[string]any{"action": "deleted", "workflowId": id})
	return nil
}

func (m *Manager) SetCronEnabled(ctx context.Context, id, cronExpr string, enabled bool) (Definition, error) {
	def, err := m.GetWorkflow(ctx, id)
	if err != nil {
		return Definition{}, err
	}
	if def.IsOfficial {
		return Definition{}, ErrOfficialImmutable
	}
	if strings.TrimSpace(cronExpr) != "" {
		def.CronExpr = strings.TrimSpace(cronExpr)
	}
	if def.CronExpr != "" {
		if _, err := ParseCron(def.CronExpr); err != nil {
			return Definition{}, err
		}
	} else if enabled {
		return Definition{}, fmt.Errorf("%w: cron expression cannot be empty", ErrInvalidCron)
	}
	def.CronEnabled = enabled
	return m.SaveWorkflow(ctx, def)
}

func (m *Manager) ValidateWorkflow(def Definition) ValidationReport {
	if strings.TrimSpace(def.CronExpr) != "" {
		if _, err := ParseCron(def.CronExpr); err != nil {
			rep := ValidateDAG(def, m.reg)
			rep.Valid = false
			rep.Issues = append(rep.Issues, ValidationIssue{Code: "INVALID_CRON", Message: err.Error()})
			return rep
		}
	}
	return ValidateDAG(def, m.reg)
}

// --- Agent.WorkflowPort implementation ---

func (m *Manager) ValidateDraft(draft map[string]any) (bool, []string, error) {
	var def Definition
	b, err := json.Marshal(draft)
	if err != nil {
		return false, []string{err.Error()}, err
	}
	if err := json.Unmarshal(b, &def); err != nil {
		return false, []string{err.Error()}, err
	}
	if len(def.Nodes) == 0 {
		// Partial draft without nodes array yet
		return true, nil, nil
	}
	rep := ValidateDAG(def, m.reg)
	var msgs []string
	for _, iss := range rep.Issues {
		msgs = append(msgs, iss.Message)
	}
	return rep.Valid, msgs, nil
}

func (m *Manager) RunApprovedWorkflow(ctx context.Context, workflowID string, hostIDs []string, mode, failPolicy string) (map[string]any, error) {
	run, err := m.RunWorkflow(ctx, RunRequest{
		WorkflowID:    workflowID,
		HostIDs:       hostIDs,
		Mode:          mode,
		FailPolicy:    failPolicy,
		TriggerSource: "agent",
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"runId":      run.ID,
		"workflowId": run.WorkflowID,
		"status":     run.Status,
		"summary":    run.Summary,
	}, nil
}

// --- Cron Management ---

func (m *Manager) syncCronFromStore(ctx context.Context) {
	if m.store == nil {
		return
	}
	rows, err := m.store.ListWorkflows(ctx)
	if err != nil {
		return
	}
	for _, r := range rows {
		def := recordToDefinition(r)
		m.registerOrRemoveCron(def)
	}
}

func (m *Manager) registerOrRemoveCron(def Definition) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !def.CronEnabled || strings.TrimSpace(def.CronExpr) == "" {
		delete(m.cronJobs, def.ID)
		return
	}
	sched, err := ParseCron(def.CronExpr)
	if err != nil {
		delete(m.cronJobs, def.ID)
		return
	}
	m.cronJobs[def.ID] = &cronEntry{
		workflowID: def.ID,
		sched:      sched,
	}
}

func (m *Manager) unregisterCron(workflowID string) {
	m.mu.Lock()
	delete(m.cronJobs, workflowID)
	m.mu.Unlock()
}

func (m *Manager) evaluateCronTick(nowUTC time.Time) {
	minuteKey := nowUTC.Format("2006-01-02T15:04")
	m.mu.Lock()
	var due []string
	for id, entry := range m.cronJobs {
		if entry.lastMinute != minuteKey && entry.sched.Matches(nowUTC) {
			entry.lastMinute = minuteKey
			due = append(due, id)
		}
	}
	cronCtx := m.cronCtx
	sem := m.cronSem
	m.mu.Unlock()

	if cronCtx == nil {
		cronCtx = context.Background()
	}
	for _, id := range due {
		if cronCtx.Err() != nil {
			return
		}
		m.cronWg.Add(1)
		go func(wfID string) {
			defer m.cronWg.Done()
			if sem != nil {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-cronCtx.Done():
					return
				}
			}
			_, _ = m.TriggerCronNow(cronCtx, wfID)
		}(id)
	}
}

func (m *Manager) TriggerCronNow(ctx context.Context, workflowID string) (RunDetail, error) {
	def, err := m.GetWorkflow(ctx, workflowID)
	if err != nil {
		return RunDetail{}, err
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	_ = m.store.UpdateWorkflowCron(ctx, def.ID, def.CronExpr, def.CronEnabled, nowStr)
	m.logEvent("cron", "info", "workflow.cron", fmt.Sprintf("Cron triggered workflow=%s (%s)", def.ID, def.Name), nil)
	return m.RunWorkflow(ctx, RunRequest{
		WorkflowID:    def.ID,
		HostIDs:       def.TargetHostIDs,
		Mode:          def.DefaultMode,
		FailPolicy:    def.DefaultFailPolicy,
		TriggerSource: "cron",
	})
}

func (m *Manager) ensureUniqueName(ctx context.Context, selfID, base string) string {
	rows, err := m.store.ListWorkflows(ctx)
	if err != nil {
		return base
	}
	used := make(map[string]bool)
	for _, r := range rows {
		if r.ID != selfID {
			used[r.Name] = true
		}
	}
	if !used[base] {
		return base
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s (%d)", base, i)
		if !used[cand] {
			return cand
		}
	}
	return fmt.Sprintf("%s (%s)", base, uuid.NewString()[:4])
}

func recordToDefinition(r store.WorkflowRecord) Definition {
	var def Definition
	_ = json.Unmarshal([]byte(r.DefinitionJSON), &def)
	def.ID = r.ID
	def.Name = r.Name
	def.Description = r.Description
	def.IsOfficial = r.IsOfficial
	def.TemplateID = r.TemplateID
	def.CronExpr = r.CronExpr
	def.CronEnabled = r.CronEnabled
	def.LastCronAt = r.LastCronAt
	if r.DefaultMode != "" {
		def.DefaultMode = r.DefaultMode
	}
	if r.DefaultFailPolicy != "" {
		def.DefaultFailPolicy = r.DefaultFailPolicy
	}
	def.CreatedAt = r.CreatedAt
	def.UpdatedAt = r.UpdatedAt
	return def
}

func cloneDefinition(src Definition) Definition {
	b, _ := json.Marshal(src)
	var cp Definition
	_ = json.Unmarshal(b, &cp)
	return cp
}

// --- Execution Engine ---

func (m *Manager) RunWorkflow(ctx context.Context, req RunRequest) (RunDetail, error) {
	var def Definition
	var err error
	if req.Definition != nil && len(req.Definition.Nodes) > 0 {
		def = *req.Definition
		if def.ID == "" {
			def.ID = req.WorkflowID
		}
	} else {
		def, err = m.GetWorkflow(ctx, req.WorkflowID)
		if err != nil {
			return RunDetail{}, err
		}
	}

	rep := ValidateDAG(def, m.reg)
	if !rep.Valid {
		return RunDetail{}, fmt.Errorf("%w: %s", ErrDAGInvalid, rep.Issues[0].Message)
	}

	hostIDs := append([]string(nil), req.HostIDs...)
	if len(hostIDs) == 0 {
		hostIDs = append([]string(nil), def.TargetHostIDs...)
	}
	if len(hostIDs) == 0 {
		// Check enabled trigger.manual params
		for _, n := range def.Nodes {
			if n.Policy.Disabled {
				continue
			}
			if n.BlockType == "trigger.manual" {
				switch raw := n.Params["hostIds"].(type) {
				case []string:
					for _, s := range raw {
						if trimmed := strings.TrimSpace(s); trimmed != "" {
							hostIDs = append(hostIDs, trimmed)
						}
					}
				case []any:
					for _, it := range raw {
						if s := strings.TrimSpace(fmt.Sprintf("%v", it)); s != "" {
							hostIDs = append(hostIDs, s)
						}
					}
				case string:
					for _, s := range strings.Split(raw, ",") {
						if trimmed := strings.TrimSpace(s); trimmed != "" {
							hostIDs = append(hostIDs, trimmed)
						}
					}
				}
			}
		}
	}
	var enabledFilterNodes []Node
	for _, n := range def.Nodes {
		if n.Policy.Disabled {
			continue
		}
		if n.BlockType == "target.host_filter" {
			enabledFilterNodes = append(enabledFilterNodes, n)
		}
	}
	if len(hostIDs) == 0 && len(enabledFilterNodes) > 0 && m.store != nil {
		allHosts, lerr := m.store.ListHosts(ctx)
		if lerr == nil {
			seen := make(map[string]bool)
			for _, fn := range enabledFilterNodes {
				for _, h := range allHosts {
					if !blocks.MatchesHostFilter(h, fn.Params) {
						continue
					}
					if !seen[h.ID] {
						seen[h.ID] = true
						hostIDs = append(hostIDs, h.ID)
					}
				}
			}
		}
	}
	if len(hostIDs) == 0 {
		return RunDetail{}, fmt.Errorf("%w: no target hosts specified", ErrMissingHost)
	}

	hosts := make(map[string]store.HostRecord, len(hostIDs))
	for _, hid := range hostIDs {
		h, herr := m.store.GetHost(ctx, hid)
		if herr != nil {
			return RunDetail{}, fmt.Errorf("%w: %s", ErrMissingHost, hid)
		}
		hosts[hid] = h
	}

	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = strings.TrimSpace(def.DefaultMode)
	}
	// Check if an enabled target.multihost_strategy node specifies mode/failPolicy
	for _, n := range def.Nodes {
		if n.Policy.Disabled {
			continue
		}
		if n.BlockType == "target.multihost_strategy" {
			if req.Mode == "" {
				if sm, ok := n.Params["mode"].(string); ok && strings.TrimSpace(sm) != "" {
					mode = strings.TrimSpace(sm)
				}
			}
			if req.FailPolicy == "" {
				if sf, ok := n.Params["failPolicy"].(string); ok && strings.TrimSpace(sf) != "" {
					req.FailPolicy = strings.TrimSpace(sf)
				}
			}
		}
	}
	if mode == "" {
		mode = "canary"
	}
	failPolicy := strings.TrimSpace(req.FailPolicy)
	if failPolicy == "" {
		failPolicy = strings.TrimSpace(def.DefaultFailPolicy)
	}
	if failPolicy == "" {
		failPolicy = "stop_on_error"
	}

	trigSource := strings.TrimSpace(req.TriggerSource)
	if trigSource == "" {
		trigSource = "manual"
	}

	runID := "wfr_" + uuid.NewString()[:12]
	now := time.Now().UTC().Format(time.RFC3339Nano)
	hostStates := make(map[string]HostRunState, len(hostIDs))
	for i, hid := range hostIDs {
		stage := "single"
		if mode == "canary" && len(hostIDs) > 1 {
			if i == 0 {
				stage = "canary"
			} else {
				stage = "rollout"
			}
		}
		hostStates[hid] = HostRunState{
			HostID:    hid,
			HostName:  hosts[hid].Name,
			Stage:     stage,
			Status:    "pending",
			ZeroWrite: hosts[hid].ZeroWrite,
		}
	}

	canaryHost := ""
	if mode == "canary" && len(hostIDs) > 0 {
		canaryHost = hostIDs[0]
	}

	detail := RunDetail{
		ID:                 runID,
		WorkflowID:         def.ID,
		WorkflowName:       def.Name,
		TriggerSource:      trigSource,
		Mode:               mode,
		FailPolicy:         failPolicy,
		Status:             "running",
		HostIDs:            hostIDs,
		CanaryHostID:       canaryHost,
		DefinitionSnapshot: def,
		HostStates:         hostStates,
		Steps:              []StepLogDTO{},
		StartedAt:          now,
	}
	normalizeRunDetail(&detail)

	m.persistRun(ctx, &detail)
	m.emit("workflow:run_updated", detail)
	m.logEvent("workflow", "info", "workflow.run", fmt.Sprintf("Started workflow=%s run=%s mode=%s hosts=%d", def.ID, runID, mode, len(hostIDs)), nil)

	runCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.activeRuns[runID] = cancel
	m.activeRunWF[runID] = def.ID
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.activeRuns, runID)
		if _, stillPaused := m.pausedRuns[runID]; !stillPaused {
			delete(m.activeRunWF, runID)
			if rl := m.runResumeMu[runID]; rl != nil && rl.refs <= 0 {
				delete(m.runResumeMu, runID)
			}
		}
		m.mu.Unlock()
	}()

	runMeta := makeHostRunSyncMeta(detail)
	dagCtx := makeDAGRunContext(detail)

	var stateMu sync.Mutex
	runHost := func(hctx context.Context, hid string) HostRunState {
		h := hosts[hid]
		stateMu.Lock()
		hs := detail.HostStates[hid]
		stage := hs.Stage
		hs.Status = "running"
		hs.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
		detail.HostStates[hid] = hs
		stateMu.Unlock()
		m.emit("workflow:event", map[string]any{"type": "host_started", "runId": runID, "hostId": hid})

		resState, pausedNode, pausedVars, pausedUpstream, pausedPending, pausedExecuted := m.executeHostDAG(hctx, dagCtx, h, stage, req.TriggerPayload, "")
		stateMu.Lock()
		detail.HostStates[hid] = resState
		if resState.Status == "waiting_hitl" || resState.Status == "waiting_gate" {
			detail.Status = resState.Status
			if detail.PendingHITLID == "" {
				detail.PendingHITLID = resState.PendingHITLID
			}
			if detail.PendingNodeID == "" {
				detail.PendingNodeID = resState.PendingNodeID
			}
		}
		stateMu.Unlock()

		if resState.Status == "waiting_hitl" || resState.Status == "waiting_gate" {
			m.savePausedHost(runID, hid, pausedNode, resState.PendingHITLID, stage, pausedVars, pausedUpstream, pausedPending, pausedExecuted, nil, false)
		} else {
			m.syncHostWorkflowRunRecord(ctx, runMeta, resState)
		}
		return resState
	}

	switch mode {
	case "parallel":
		pctx, pcancel := context.WithCancel(runCtx)
		defer pcancel()
		var wg sync.WaitGroup
		for _, hid := range hostIDs {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				st := runHost(pctx, id)
				if isHostFailure(st.Status) && failPolicy == "stop_on_error" {
					pcancel()
				}
			}(hid)
		}
		wg.Wait()

	case "serial":
		halted := false
		for _, hid := range hostIDs {
			if halted {
				stateMu.Lock()
				hs := detail.HostStates[hid]
				hs.Status = "skipped"
				detail.HostStates[hid] = hs
				stateMu.Unlock()
				continue
			}
			st := runHost(runCtx, hid)
			if st.Status == "waiting_hitl" || st.Status == "waiting_gate" {
				idx := indexOfString(hostIDs, hid)
				if idx+1 < len(hostIDs) {
					m.setPausedHostQueue(runID, hostIDs[idx+1:])
				}
				m.persistRun(ctx, &detail)
				return m.emitAndGetRunDetail(ctx, runID, detail)
			}
			if isHostFailure(st.Status) && failPolicy == "stop_on_error" {
				halted = true
			}
		}

	default: // "canary"
		if len(hostIDs) > 0 {
			st0 := runHost(runCtx, hostIDs[0])
			if st0.Status == "waiting_hitl" || st0.Status == "waiting_gate" {
				if len(hostIDs) > 1 {
					m.setPausedHostQueue(runID, hostIDs[1:])
				}
				m.persistRun(ctx, &detail)
				return m.emitAndGetRunDetail(ctx, runID, detail)
			}
			if isHostFailure(st0.Status) && failPolicy == "stop_on_error" {
				for _, rem := range hostIDs[1:] {
					hs := detail.HostStates[rem]
					hs.Status = "skipped"
					hs.Summary = "Skipped after Stage 1 Canary failure"
					detail.HostStates[rem] = hs
				}
			} else {
				for _, rem := range hostIDs[1:] {
					st := runHost(runCtx, rem)
					if st.Status == "waiting_hitl" || st.Status == "waiting_gate" {
						idx := indexOfString(hostIDs, rem)
						if idx+1 < len(hostIDs) {
							m.setPausedHostQueue(runID, hostIDs[idx+1:])
						}
						m.persistRun(ctx, &detail)
						return m.emitAndGetRunDetail(ctx, runID, detail)
					}
					if isHostFailure(st.Status) && failPolicy == "stop_on_error" {
						idx := indexOfString(hostIDs, rem)
						for _, skipID := range hostIDs[idx+1:] {
							hs := detail.HostStates[skipID]
							hs.Status = "skipped"
							detail.HostStates[skipID] = hs
						}
						break
					}
				}
			}
		}
	}

	finalizeRunStatus(&detail)
	m.persistRun(ctx, &detail)
	outDetail, outErr := m.emitAndGetRunDetail(ctx, runID, detail)
	m.emit("vps:updated", map[string]any{"workflowRunId": detail.ID})
	return outDetail, outErr
}

func (m *Manager) RetryRunHost(ctx context.Context, runID, hostID string) (RunDetail, error) {
	unlock := m.lockRunResume(runID)
	defer unlock()

	detail, err := m.GetRunDetail(ctx, runID)
	if err != nil {
		return RunDetail{}, err
	}
	inRun := false
	for _, hid := range detail.HostIDs {
		if hid == hostID {
			inRun = true
			break
		}
	}
	if !inRun {
		return RunDetail{}, fmt.Errorf("%w: host %s is not part of run %s", ErrMissingHost, hostID, runID)
	}
	runMeta := makeHostRunSyncMeta(detail)
	dagCtx := makeDAGRunContext(detail)
	h, err := m.store.GetHost(ctx, hostID)
	if err != nil {
		return RunDetail{}, fmt.Errorf("%w: %s", ErrMissingHost, hostID)
	}

	retryCtx, retryCancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.activeRuns[runID] = retryCancel
	m.activeRunWF[runID] = detail.WorkflowID
	m.mu.Unlock()
	defer func() {
		retryCancel()
		m.mu.Lock()
		delete(m.activeRuns, runID)
		delete(m.activeRunWF, runID)
		m.mu.Unlock()
	}()

	hs := detail.HostStates[hostID]
	stage := hs.Stage
	hs.Status = "running"
	hs.Error = ""
	hs.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	detail.HostStates[hostID] = hs

	resState, pausedNode, pausedVars, pausedUpstream, pausedPending, pausedExecuted := m.executeHostDAG(retryCtx, dagCtx, h, stage, nil, "")
	resState.Stage = stage
	detail.HostStates[hostID] = resState
	if resState.Status == "waiting_hitl" || resState.Status == "waiting_gate" {
		m.savePausedHost(runID, hostID, pausedNode, resState.PendingHITLID, stage, pausedVars, pausedUpstream, pausedPending, pausedExecuted, nil, false)
		m.refreshPendingFromPaused(runID, &detail)
		m.persistRun(ctx, &detail)
		return m.emitAndGetRunDetail(ctx, runID, detail)
	}
	m.syncHostWorkflowRunRecord(ctx, runMeta, resState)
	m.refreshPendingFromPaused(runID, &detail)
	finalizeRunStatus(&detail)
	m.persistRun(ctx, &detail)
	return m.emitAndGetRunDetail(ctx, runID, detail)
}

func (m *Manager) ResolveManualGate(ctx context.Context, runID, nodeID, optionID string) (RunDetail, error) {
	return m.resumePausedHost(ctx, runID, nodeID, "", true, optionID, "", "")
}

func (m *Manager) ResumeFromHITL(ctx context.Context, runID, nodeID string, approved bool, editedCommand, reason string) (RunDetail, error) {
	return m.resumePausedHost(ctx, runID, nodeID, "", approved, "pass", editedCommand, reason)
}

func (m *Manager) ResumeFromHITLByApproval(ctx context.Context, runID, nodeID, approvalID string, approved bool, editedCommand, reason string) (RunDetail, error) {
	return m.resumePausedHost(ctx, runID, nodeID, approvalID, approved, "pass", editedCommand, reason)
}

func (m *Manager) refreshPendingFromPaused(runID string, detail *RunDetail) {
	m.mu.Lock()
	pr := m.pausedRuns[runID]
	var nextPH *pausedHostCtx
	if pr != nil {
		for _, hid := range pr.pauseOrder {
			if ph, ok := pr.pausedHosts[hid]; ok && ph != nil {
				nextPH = ph
				break
			}
		}
	}
	m.mu.Unlock()

	if nextPH != nil {
		detail.PendingHITLID = nextPH.pendingHITLID
		detail.PendingNodeID = nextPH.nodeID
		if hs, ok := detail.HostStates[nextPH.hostID]; ok && (hs.Status == "waiting_hitl" || hs.Status == "waiting_gate") {
			detail.Status = hs.Status
			if detail.PendingHITLID == "" {
				detail.PendingHITLID = hs.PendingHITLID
			}
			if detail.PendingNodeID == "" {
				detail.PendingNodeID = hs.PendingNodeID
			}
		}
		return
	}

	for _, hid := range detail.HostIDs {
		hs := detail.HostStates[hid]
		if hs.Status == "waiting_hitl" || hs.Status == "waiting_gate" {
			detail.Status = hs.Status
			detail.PendingHITLID = hs.PendingHITLID
			detail.PendingNodeID = hs.PendingNodeID
			return
		}
	}
	detail.PendingHITLID = ""
	detail.PendingNodeID = ""
}

func (m *Manager) resumePausedHost(
	ctx context.Context,
	runID, nodeID, approvalID string,
	approved bool,
	manualOption, editedCommand, reason string,
) (RunDetail, error) {
	unlock := m.lockRunResume(runID)
	defer unlock()

	detail, err := m.GetRunDetail(ctx, runID)
	if err != nil {
		return RunDetail{}, err
	}
	runMeta := makeHostRunSyncMeta(detail)
	dagCtx := makeDAGRunContext(detail)

	var hostID string
	var ph *pausedHostCtx
	var hostQueue []string

	m.mu.Lock()
	pr := m.pausedRuns[runID]
	if pr != nil {
		hostQueue = append([]string(nil), pr.hostQueue...)
		pr.hostQueue = nil
		if approvalID != "" {
			for _, hid := range pr.pauseOrder {
				if cand := pr.pausedHosts[hid]; cand != nil && cand.pendingHITLID == approvalID {
					hostID = hid
					ph = cand
					break
				}
			}
		}
		if hostID == "" && nodeID != "" {
			for _, hid := range pr.pauseOrder {
				if cand := pr.pausedHosts[hid]; cand != nil && cand.nodeID == nodeID {
					hostID = hid
					ph = cand
					break
				}
			}
		}
		if hostID == "" {
			for _, hid := range pr.pauseOrder {
				if cand := pr.pausedHosts[hid]; cand != nil {
					hostID = hid
					ph = cand
					break
				}
			}
		}
		if hostID != "" {
			delete(pr.pausedHosts, hostID)
			filtered := pr.pauseOrder[:0]
			for _, id := range pr.pauseOrder {
				if id != hostID {
					filtered = append(filtered, id)
				}
			}
			pr.pauseOrder = filtered
			if len(pr.pausedHosts) == 0 {
				delete(m.pausedRuns, runID)
			}
		}
	}
	m.mu.Unlock()

	if hostID == "" {
		if approvalID != "" {
			for _, hid := range detail.HostIDs {
				hs := detail.HostStates[hid]
				if (hs.Status == "waiting_hitl" || hs.Status == "waiting_gate") && hs.PendingHITLID == approvalID {
					hostID = hid
					break
				}
			}
		}
		if hostID == "" && nodeID != "" {
			for _, hid := range detail.HostIDs {
				hs := detail.HostStates[hid]
				if (hs.Status == "waiting_hitl" || hs.Status == "waiting_gate") && hs.PendingNodeID == nodeID {
					hostID = hid
					break
				}
			}
		}
		if hostID == "" {
			for hid, hs := range detail.HostStates {
				if hs.Status == "waiting_hitl" || hs.Status == "waiting_gate" {
					hostID = hid
					break
				}
			}
		}
	}
	if hostID == "" {
		return detail, nil
	}
	if nodeID == "" {
		if ph != nil && ph.nodeID != "" {
			nodeID = ph.nodeID
		} else {
			nodeID = detail.HostStates[hostID].PendingNodeID
		}
	}

	if !approved {
		hs := detail.HostStates[hostID]
		hs.Status = "aborted"
		hs.Error = "Human rejected HITL / manual gate: " + reason
		hs.PendingHITLID = ""
		hs.PendingNodeID = ""
		hs.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		detail.HostStates[hostID] = hs
		m.syncHostWorkflowRunRecord(ctx, runMeta, hs)

		m.refreshPendingFromPaused(runID, &detail)
		if detail.PendingHITLID != "" || detail.PendingNodeID != "" {
			if len(hostQueue) > 0 {
				m.setPausedHostQueue(runID, hostQueue)
			}
			m.persistRun(ctx, &detail)
			return m.emitAndGetRunDetail(ctx, runID, detail)
		}

		for _, rem := range hostQueue {
			rhs := detail.HostStates[rem]
			rhs.Status = "skipped"
			detail.HostStates[rem] = rhs
		}
		detail.Status = "aborted"
		detail.Summary = "Aborted by operator rejection"
		detail.FinishedAt = hs.FinishedAt
		detail.PendingHITLID = ""
		detail.PendingNodeID = ""
		m.persistRun(ctx, &detail)
		return m.emitAndGetRunDetail(ctx, runID, detail)
	}

	h, err := m.store.GetHost(ctx, hostID)
	if err != nil {
		return RunDetail{}, err
	}
	stage := detail.HostStates[hostID].Stage
	if stage == "" && ph != nil {
		stage = ph.stage
	}
	resState, pausedNode, pausedVars, pausedUpstream, pausedPending, pausedExecuted := m.executeHostDAGResume(ctx, dagCtx, h, stage, nodeID, manualOption, editedCommand, ph)
	detail.HostStates[hostID] = resState

	if resState.Status == "waiting_hitl" || resState.Status == "waiting_gate" {
		m.savePausedHost(runID, hostID, pausedNode, resState.PendingHITLID, stage, pausedVars, pausedUpstream, pausedPending, pausedExecuted, hostQueue, len(hostQueue) > 0)
		m.refreshPendingFromPaused(runID, &detail)
		m.persistRun(ctx, &detail)
		return m.emitAndGetRunDetail(ctx, runID, detail)
	}

	m.syncHostWorkflowRunRecord(ctx, runMeta, resState)

	if len(hostQueue) > 0 {
		if !isHostFailure(resState.Status) || detail.FailPolicy == "continue_on_error" {
			for i, rem := range hostQueue {
				rh, herr := m.store.GetHost(ctx, rem)
				if herr != nil {
					continue
				}
				remStage := detail.HostStates[rem].Stage
				rst, rPausedNode, rPausedVars, rPausedUpstream, rPausedPending, rPausedExecuted := m.executeHostDAG(ctx, dagCtx, rh, remStage, nil, "")
				detail.HostStates[rem] = rst
				if rst.Status == "waiting_hitl" || rst.Status == "waiting_gate" {
					remaining := hostQueue[i+1:]
					m.savePausedHost(runID, rem, rPausedNode, rst.PendingHITLID, remStage, rPausedVars, rPausedUpstream, rPausedPending, rPausedExecuted, remaining, true)
					m.refreshPendingFromPaused(runID, &detail)
					m.persistRun(ctx, &detail)
					return m.emitAndGetRunDetail(ctx, runID, detail)
				}
				m.syncHostWorkflowRunRecord(ctx, runMeta, rst)
				if isHostFailure(rst.Status) && detail.FailPolicy == "stop_on_error" {
					for _, skipID := range hostQueue[i+1:] {
						rhs := detail.HostStates[skipID]
						rhs.Status = "skipped"
						detail.HostStates[skipID] = rhs
					}
					break
				}
			}
		} else {
			for _, rem := range hostQueue {
				rhs := detail.HostStates[rem]
				rhs.Status = "skipped"
				detail.HostStates[rem] = rhs
			}
		}
	}

	m.refreshPendingFromPaused(runID, &detail)
	finalizeRunStatus(&detail)
	m.persistRun(ctx, &detail)
	outDetail, outErr := m.emitAndGetRunDetail(ctx, runID, detail)
	m.emit("vps:updated", map[string]any{"workflowRunId": detail.ID})
	return outDetail, outErr
}

func (m *Manager) executeHostDAG(
	ctx context.Context,
	dagCtx dagRunContext,
	host store.HostRecord,
	stage string,
	triggerPayload map[string]any,
	startNodeID string,
) (HostRunState, string, map[string]any, map[string]map[string]any, []string, map[string]bool) {
	return m.executeHostDAGInternal(ctx, dagCtx, host, stage, triggerPayload, startNodeID, false, "", "", nil)
}

func (m *Manager) executeHostDAGResume(
	ctx context.Context,
	dagCtx dagRunContext,
	host store.HostRecord,
	stage, resumeNodeID, manualOption, editedCmd string,
	ph *pausedHostCtx,
) (HostRunState, string, map[string]any, map[string]map[string]any, []string, map[string]bool) {
	var initVars map[string]any
	var initUp map[string]map[string]any
	var initPending []string
	var initExecuted map[string]bool
	if ph != nil {
		initVars = ph.vars
		initUp = ph.upstream
		initPending = copyStringSlice(ph.pending)
		initExecuted = copyBoolMap(ph.executed)
	}
	return m.executeHostDAGInternal(ctx, dagCtx, host, stage, nil, resumeNodeID, true, manualOption, editedCmd, &resumeState{
		vars:     initVars,
		upstream: initUp,
		pending:  initPending,
		executed: initExecuted,
	})
}

type resumeState struct {
	vars     map[string]any
	upstream map[string]map[string]any
	pending  []string
	executed map[string]bool
}

func (m *Manager) executeHostDAGInternal(
	ctx context.Context,
	dagCtx dagRunContext,
	host store.HostRecord,
	stage string,
	triggerPayload map[string]any,
	startNodeID string,
	isResume bool,
	manualOption, editedCmd string,
	resumed *resumeState,
) (HostRunState, string, map[string]any, map[string]map[string]any, []string, map[string]bool) {
	start := time.Now()
	def := dagCtx.def
	nodeMap := make(map[string]Node, len(def.Nodes))
	outEdges := make(map[string][]Edge, len(def.Nodes))
	var triggerNodes []string

	for _, n := range def.Nodes {
		nodeMap[n.ID] = n
		if ex, ok := m.reg.Get(n.BlockType); ok && ex.Meta().Category == "trigger" {
			triggerNodes = append(triggerNodes, n.ID)
		}
	}
	for _, e := range def.Edges {
		port := strings.TrimSpace(e.FromPort)
		if port == "" {
			port = "pass"
		}
		e.FromPort = port
		outEdges[e.FromNodeID] = append(outEdges[e.FromNodeID], e)
	}

	vars := map[string]any{
		"host": map[string]any{
			"id":          host.ID,
			"name":        host.Name,
			"alias":       host.Name,
			"host":        host.Host,
			"port":        host.Port,
			"role":        host.Role,
			"networkMode": host.NetworkMode,
			"portRange":   host.PortRange,
		},
		"slot": map[string]any{
			"hostId": host.ID,
			"runId":  dagCtx.runID,
		},
		"trigger": triggerPayload,
		"steps":   map[string]any{},
	}
	upstreamOutputs := make(map[string]map[string]any)
	if resumed != nil {
		if resumed.vars != nil {
			vars = resumed.vars
		}
		if resumed.upstream != nil {
			upstreamOutputs = resumed.upstream
		}
	}

	reachable := make(map[string]map[string]bool, len(nodeMap))
	for id := range nodeMap {
		seen := make(map[string]bool)
		var stack []string
		for _, e := range outEdges[id] {
			if _, ok := nodeMap[e.ToNodeID]; ok && !seen[e.ToNodeID] {
				seen[e.ToNodeID] = true
				stack = append(stack, e.ToNodeID)
			}
		}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, e := range outEdges[cur] {
				if _, ok := nodeMap[e.ToNodeID]; ok && !seen[e.ToNodeID] {
					seen[e.ToNodeID] = true
					stack = append(stack, e.ToNodeID)
				}
			}
		}
		reachable[id] = seen
	}

	pending := make([]string, 0, len(nodeMap))
	inPending := make(map[string]bool, len(nodeMap))
	executed := make(map[string]bool, len(nodeMap))
	if resumed != nil && len(resumed.executed) > 0 {
		for k, v := range resumed.executed {
			if v {
				executed[k] = true
			}
		}
	}
	enqueuePending := func(targetID string) {
		if targetID == "" || executed[targetID] || inPending[targetID] {
			return
		}
		if _, ok := nodeMap[targetID]; !ok {
			return
		}
		inPending[targetID] = true
		pending = append(pending, targetID)
	}
	if startNodeID != "" {
		delete(executed, startNodeID)
		enqueuePending(startNodeID)
		if resumed != nil {
			for _, pid := range resumed.pending {
				enqueuePending(pid)
			}
		}
	} else {
		for _, t := range triggerNodes {
			enqueuePending(t)
		}
	}

	popReady := func() (string, bool) {
		if len(pending) == 0 {
			return "", false
		}
		chosenIdx := -1
		for i, cand := range pending {
			blocked := false
			for j, other := range pending {
				if i == j {
					continue
				}
				if reachable[other][cand] {
					blocked = true
					break
				}
			}
			if !blocked {
				chosenIdx = i
				break
			}
		}
		if chosenIdx < 0 {
			chosenIdx = 0
		}
		nid := pending[chosenIdx]
		pending = append(pending[:chosenIdx], pending[chosenIdx+1:]...)
		delete(inPending, nid)
		return nid, true
	}

	hs := HostRunState{
		HostID:     host.ID,
		HostName:   host.Name,
		Stage:      stage,
		Status:     "pass",
		ZeroWrite:  host.ZeroWrite,
		ZeroTokens: true,
		StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
	}

	depsAdapter := m.runtimeDeps()
	circuitBroken := false

	for {
		nid, ok := popReady()
		if !ok {
			break
		}
		if executed[nid] {
			continue
		}
		node, ok := nodeMap[nid]
		if !ok {
			continue
		}
		executed[nid] = true

		if ctx.Err() != nil {
			hs.Status = "aborted"
			hs.Error = ctx.Err().Error()
			break
		}

		// Disabled node policy (T2-F16-04): disabled trigger.* short-circuits the DAG instead of firing downstream!
		if node.Policy.Disabled {
			nowStr := time.Now().UTC().Format(time.RFC3339Nano)
			_, _ = m.store.UpsertWorkflowStepLog(context.Background(), m.vault, store.WorkflowStepLogRecord{
				RunID:      dagCtx.runID,
				HostID:     host.ID,
				NodeID:     node.ID,
				BlockType:  node.BlockType,
				Status:     "skipped",
				OutPort:    "pass",
				InputJSON:  marshalMap(vars["host"]),
				OutputJSON: `{"skipped":true,"reason":"temporary_disable"}`,
				LogsText:   fmt.Sprintf("node %s disabled -> skipped", node.ID),
				ZeroWrite:  true,
				StartedAt:  nowStr,
				FinishedAt: nowStr,
			})
			if strings.HasPrefix(node.BlockType, "trigger.") {
				hs.Status = "skipped"
				hs.Summary = fmt.Sprintf("Trigger %s disabled", node.ID)
				break
			}
			for _, e := range outEdges[node.ID] {
				if e.FromPort == "pass" {
					enqueuePending(e.ToNodeID)
				}
			}
			continue
		}

		ex, ok := m.reg.Get(node.BlockType)
		if !ok {
			hs.Status = "fail"
			hs.Error = "unknown block: " + node.BlockType
			break
		}
		if circuitBroken && (ex.Meta().RiskBadge == "remote-write" || !ex.Meta().ZeroWrite) {
			continue
		}

		if ex.Meta().Category == "agent" && node.BlockType != "agent.rescue_hitl" {
			hs.ZeroTokens = false
		}

		// Centrally interpolate {{...}} across all block params (skipping boolean expression fields
		// that gate blocks evaluate directly via EvalBool).
		execParams, interpErr := interpolateNodeParams(node.Params, vars)

		resumingThisNode := isResume && nid == startNodeID
		maxAttempts := 1 + node.Policy.Retries
		if maxAttempts < 1 {
			maxAttempts = 1
		}

		var out blocks.StepOutput
		var execErr error
		stepStart := time.Now()
		if interpErr != nil {
			out = blocks.StepOutput{
				Status:    "error",
				OutPort:   "error",
				Error:     interpErr.Error(),
				ZeroWrite: true,
			}
			execErr = interpErr
		} else {
			for attempt := 1; attempt <= maxAttempts; attempt++ {
				stepCtx := ctx
				var cancel context.CancelFunc
				if node.Policy.TimeoutSec > 0 {
					stepCtx, cancel = context.WithTimeout(ctx, time.Duration(node.Policy.TimeoutSec)*time.Second)
				}
				ec := blocks.ExecContext{
					RunID:           dagCtx.runID,
					WorkflowID:      dagCtx.workflowID,
					WorkflowName:    dagCtx.workflowName,
					NodeID:          node.ID,
					Host:            host,
					AllHostIDs:      dagCtx.hostIDs,
					TriggerPayload:  triggerPayload,
					UpstreamOutputs: upstreamOutputs,
					Vars:               vars,
					Params:             execParams,
					ParamsInterpolated: true,
					TimeoutSec:         node.Policy.TimeoutSec,
					ProviderID:      node.Policy.ProviderID,
					ModelID:         node.Policy.ModelID,
					IsResumed:       resumingThisNode,
					ManualOption:    manualOption,
					RemediationCmd:  editedCmd,
				}
				out, execErr = ex.Execute(stepCtx, ec, depsAdapter)
				if cancel != nil {
					cancel()
				}
				if execErr == nil && out.Status != "error" {
					break
				}
				if ctx.Err() != nil {
					break
				}
			}
		}
		durMs := time.Since(stepStart).Milliseconds()
		if execErr != nil && out.Status == "" {
			out.Status = "error"
			out.OutPort = "error"
			out.Error = execErr.Error()
		}
		if !out.ZeroWrite {
			hs.ZeroWrite = false
		}

		// Record output into vars and Chinese aliases
		if out.Output == nil {
			out.Output = map[string]any{}
		}
		upstreamOutputs[node.ID] = out.Output
		vars[node.ID] = out.Output
		if stepsMap, ok := vars["steps"].(map[string]any); ok {
			stepsMap[node.ID] = map[string]any{"output": out.Output, "status": out.Status}
		}
		bindBlockAliases(node.BlockType, out.Output, vars)

		// Persist scrubbed step log
		_, _ = m.store.UpsertWorkflowStepLog(context.Background(), m.vault, store.WorkflowStepLogRecord{
			RunID:      dagCtx.runID,
			HostID:     host.ID,
			NodeID:     node.ID,
			BlockType:  node.BlockType,
			Status:     out.Status,
			OutPort:    out.OutPort,
			InputJSON:  marshalMap(node.Params),
			OutputJSON: marshalMap(out.Output),
			LogsText:   out.Logs,
			ErrorText:  out.Error,
			ZeroWrite:  out.ZeroWrite,
			DurationMs: durMs,
			Attempt:    maxAttempts,
			StartedAt:  stepStart.UTC().Format(time.RFC3339Nano),
			FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
		})

		m.emit("workflow:event", map[string]any{
			"type":      "step_finished",
			"runId":     dagCtx.runID,
			"hostId":    host.ID,
			"nodeId":    node.ID,
			"blockType": node.BlockType,
			"status":    out.Status,
			"outPort":   out.OutPort,
		})

		if out.Status == "waiting_hitl" || out.Status == "waiting_gate" {
			hs.Status = out.Status
			hs.PendingHITLID = out.PendingHITLID
			hs.PendingNodeID = node.ID
			hs.DurationMs = time.Since(start).Milliseconds()
			delete(executed, node.ID)
			return hs, node.ID, vars, upstreamOutputs, copyStringSlice(pending), copyBoolMap(executed)
		}

		if out.Status == "circuit_broken" {
			circuitBroken = true
			hs.Status = "circuit_broken"
			if hs.ZeroWrite && out.ZeroWrite {
				hs.Summary = "Hard circuit-breaker tripped (zero-write verified)"
			} else {
				hs.Summary = "Hard circuit-breaker tripped (prior host mutations present)"
			}
			hs.Error = strings.Join(strSliceAny(out.Output["reasons"]), "; ")
			// Only follow non-mutating fail edges (e.g. target.result_aggregator)
			pending = pending[:0]
			inPending = make(map[string]bool, len(nodeMap))
			for _, e := range outEdges[node.ID] {
				if e.FromPort == "fail" {
					if targetNode, ok := nodeMap[e.ToNodeID]; ok {
						if tex, ok2 := m.reg.Get(targetNode.BlockType); ok2 && tex.Meta().RiskBadge != "remote-write" && tex.Meta().ZeroWrite {
							enqueuePending(e.ToNodeID)
						}
					}
				}
			}
			continue
		}

		if out.Status == "skipped" && out.OutPort == "excluded" {
			hs.Status = "skipped"
			hs.Summary = fmt.Sprintf("Excluded by %s", node.ID)
			pending = pending[:0]
			inPending = make(map[string]bool, len(nodeMap))
			break
		}

		if out.Status == "error" {
			// Check for error port edges (e.g. A5 error -> AI3 rescue_hitl)
			var errTargets []string
			for _, e := range outEdges[node.ID] {
				if e.FromPort == "error" {
					errTargets = append(errTargets, e.ToNodeID)
				}
			}
			if len(errTargets) > 0 {
				for _, et := range errTargets {
					enqueuePending(et)
				}
				continue
			}
			if node.Policy.OnFail == "continue" {
				for _, e := range outEdges[node.ID] {
					if e.FromPort == "pass" {
						enqueuePending(e.ToNodeID)
					}
				}
				continue
			}
			hs.Status = "fail"
			if rolled, ok := out.Output["rolledBack"].(bool); ok && rolled {
				hs.Status = "rolled_back"
			}
			hs.Error = out.Error
			hs.Summary = fmt.Sprintf("Failed at %s: %s", node.ID, out.Error)
			break
		}

		// Follow matching output port edges
		targetPort := out.OutPort
		if targetPort == "" {
			targetPort = "pass"
		}
		if targetPort == "clean" && out.ZeroTokens {
			hs.ZeroTokens = true
		}
		for _, e := range outEdges[node.ID] {
			if e.FromPort == targetPort {
				enqueuePending(e.ToNodeID)
			}
		}
	}

	if hs.Status == "pass" && hs.Summary == "" {
		if hs.ZeroTokens {
			hs.Summary = "Completed cleanly"
		} else {
			hs.Summary = "Completed with AI summary"
		}
	}
	hs.DurationMs = time.Since(start).Milliseconds()
	hs.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return hs, "", vars, upstreamOutputs, nil, nil
}

func bindBlockAliases(blockType string, output map[string]any, vars map[string]any) {
	switch blockType {
	case "inspect.hostfacts":
		vars["画像"] = output
	case "inspect.rtt_loss":
		vars["延迟"] = output
	case "inspect.fraud_unlock":
		vars["欺诈"] = output
		vars["解锁"] = output
	case "inspect.return_route":
		vars["路由"] = output
	case "inspect.speedtest_capped":
		vars["测速"] = output
	case "inspect.logs_pull":
		vars["日志"] = output
	}
}

func interpolateNodeParams(params map[string]any, vars map[string]any) (map[string]any, error) {
	if len(params) == 0 {
		return params, nil
	}
	toInterp := make(map[string]any, len(params))
	skipped := make(map[string]any)
	for k, v := range params {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "expression", "expr", "condition":
			skipped[k] = v
		default:
			toInterp[k] = v
		}
	}
	out, err := InterpolateParams(toInterp, vars)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = make(map[string]any, len(params))
	}
	for k, v := range skipped {
		out[k] = v
	}
	return out, nil
}

func (m *Manager) syncHostWorkflowRunRecord(ctx context.Context, meta hostRunSyncMeta, hs HostRunState) {
	if m.store == nil {
		return
	}
	status := "passed"
	switch hs.Status {
	case "fail", "error":
		status = "failed"
	case "rolled_back":
		status = "rolled_back"
	case "aborted":
		status = "aborted"
	case "skipped":
		status = "skipped"
	case "circuit_broken":
		status = "circuit_broken"
	}
	summary := hs.Summary
	if summary == "" {
		summary = hs.Error
	}
	recID := meta.runID
	if meta.isMultiHost {
		recID = meta.runID + "::" + hs.HostID
	}
	_, _ = m.store.RecordHostWorkflowRun(ctx, m.vault, store.HostWorkflowRunRecord{
		ID:            recID,
		WorkflowRunID: meta.runID,
		HostID:        hs.HostID,
		WorkflowID:    meta.workflowID,
		WorkflowName:  meta.workflowName,
		Status:        status,
		TriggerSource: meta.triggerSource,
		Summary:       summary,
		ZeroWrite:     hs.ZeroWrite,
		StartedAt:     hs.StartedAt,
		FinishedAt:    hs.FinishedAt,
	})
}

func finalizeRunStatus(detail *RunDetail) {
	var passCount, failCount, cbCount, skipCount, abortCount int
	allZeroTokens := true
	for _, hid := range detail.HostIDs {
		hs := detail.HostStates[hid]
		if !hs.ZeroTokens {
			allZeroTokens = false
		}
		switch hs.Status {
		case "pass":
			passCount++
		case "circuit_broken":
			cbCount++
		case "skipped":
			skipCount++
		case "aborted":
			abortCount++
		case "waiting_hitl":
			detail.Status = "waiting_hitl"
			return
		case "waiting_gate":
			detail.Status = "waiting_gate"
			return
		default:
			failCount++
		}
	}
	detail.ZeroTokens = allZeroTokens
	detail.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	switch {
	case abortCount > 0 && passCount == 0 && failCount == 0 && cbCount == 0:
		detail.Status = "aborted"
	case cbCount > 0 && passCount == 0 && failCount == 0 && abortCount == 0:
		detail.Status = "circuit_broken"
	case passCount > 0 && (failCount > 0 || cbCount > 0 || skipCount > 0 || abortCount > 0):
		detail.Status = "partial"
	case abortCount > 0:
		detail.Status = "aborted"
	case failCount > 0 || cbCount > 0:
		detail.Status = "failed"
	case skipCount > 0 && passCount == 0:
		detail.Status = "skipped"
	default:
		detail.Status = "passed"
	}
	detail.Summary = fmt.Sprintf("%d/%d PASS, %d fail, %d circuit_broken, %d skipped, %d aborted",
		passCount, len(detail.HostIDs), failCount, cbCount, skipCount, abortCount)
}

func (m *Manager) emitAndGetRunDetail(ctx context.Context, runID string, fallback RunDetail) (RunDetail, error) {
	det, err := m.GetRunDetail(ctx, runID)
	if err != nil {
		normalizeRunDetail(&fallback)
		m.emit("workflow:run_updated", fallback)
		return fallback, err
	}
	m.emit("workflow:run_updated", det)
	return det, nil
}

func normalizeRunDetail(d *RunDetail) {
	if d == nil {
		return
	}
	if d.HostIDs == nil {
		d.HostIDs = []string{}
	}
	if d.HostStates == nil {
		d.HostStates = map[string]HostRunState{}
	}
	if d.Steps == nil {
		d.Steps = []StepLogDTO{}
	}
	if d.DefinitionSnapshot.Nodes == nil {
		d.DefinitionSnapshot.Nodes = []Node{}
	}
	if d.DefinitionSnapshot.Edges == nil {
		d.DefinitionSnapshot.Edges = []Edge{}
	}
}

func (m *Manager) persistRun(ctx context.Context, detail *RunDetail) {
	if m.store == nil {
		return
	}
	normalizeRunDetail(detail)
	hostIDsJSON, _ := json.Marshal(detail.HostIDs)
	defJSON, _ := json.Marshal(detail.DefinitionSnapshot)
	hsJSON, _ := json.Marshal(detail.HostStates)

	rec := store.WorkflowRunRecord{
		ID:                     detail.ID,
		WorkflowID:             detail.WorkflowID,
		WorkflowName:           detail.WorkflowName,
		TriggerSource:          detail.TriggerSource,
		Mode:                   detail.Mode,
		FailPolicy:             detail.FailPolicy,
		Status:                 detail.Status,
		HostIDsJSON:            string(hostIDsJSON),
		CanaryHostID:           detail.CanaryHostID,
		PendingHITLID:          detail.PendingHITLID,
		PendingNodeID:          detail.PendingNodeID,
		DefinitionSnapshotJSON: string(defJSON),
		HostStatesJSON:         string(hsJSON),
		Summary:                detail.Summary,
		ZeroTokens:             detail.ZeroTokens,
		StartedAt:              detail.StartedAt,
		FinishedAt:             detail.FinishedAt,
	}
	if _, err := m.store.GetWorkflowRun(ctx, detail.ID); err != nil {
		_, _ = m.store.CreateWorkflowRun(ctx, m.vault, rec)
	} else {
		_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, rec)
	}
}

func (m *Manager) ListRuns(ctx context.Context, workflowID string, limit int) ([]RunDetail, error) {
	rows, err := m.store.ListWorkflowRuns(ctx, workflowID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]RunDetail, 0, len(rows))
	for _, r := range rows {
		out = append(out, runRecordToDetail(r, []StepLogDTO{}))
	}
	return out, nil
}

func (m *Manager) GetRunDetail(ctx context.Context, runID string) (RunDetail, error) {
	if idx := strings.Index(runID, "::"); idx > 0 {
		runID = runID[:idx]
	}
	rec, err := m.store.GetWorkflowRun(ctx, runID)
	if err != nil {
		return RunDetail{}, err
	}
	stepRows, _ := m.store.ListWorkflowStepLogs(ctx, runID, "")
	steps := make([]StepLogDTO, 0, len(stepRows))
	for _, sr := range stepRows {
		var inMap, outMap map[string]any
		_ = json.Unmarshal([]byte(sr.InputJSON), &inMap)
		_ = json.Unmarshal([]byte(sr.OutputJSON), &outMap)
		if inMap == nil {
			inMap = map[string]any{}
		}
		if outMap == nil {
			outMap = map[string]any{}
		}
		steps = append(steps, StepLogDTO{
			ID:         sr.ID,
			RunID:      sr.RunID,
			HostID:     sr.HostID,
			NodeID:     sr.NodeID,
			BlockType:  sr.BlockType,
			Status:     sr.Status,
			OutPort:    sr.OutPort,
			Input:      inMap,
			Output:     outMap,
			LogsText:   sr.LogsText,
			ErrorText:  sr.ErrorText,
			ZeroWrite:  sr.ZeroWrite,
			DurationMs: sr.DurationMs,
			Attempt:    sr.Attempt,
			StartedAt:  sr.StartedAt,
			FinishedAt: sr.FinishedAt,
		})
	}
	return runRecordToDetail(rec, steps), nil
}

func runRecordToDetail(r store.WorkflowRunRecord, steps []StepLogDTO) RunDetail {
	var hostIDs []string
	_ = json.Unmarshal([]byte(r.HostIDsJSON), &hostIDs)
	var def Definition
	_ = json.Unmarshal([]byte(r.DefinitionSnapshotJSON), &def)
	var hostStates map[string]HostRunState
	_ = json.Unmarshal([]byte(r.HostStatesJSON), &hostStates)
	d := RunDetail{
		ID:                 r.ID,
		WorkflowID:         r.WorkflowID,
		WorkflowName:       r.WorkflowName,
		TriggerSource:      r.TriggerSource,
		Mode:               r.Mode,
		FailPolicy:         r.FailPolicy,
		Status:             r.Status,
		HostIDs:            hostIDs,
		CanaryHostID:       r.CanaryHostID,
		PendingHITLID:      r.PendingHITLID,
		PendingNodeID:      r.PendingNodeID,
		DefinitionSnapshot: def,
		HostStates:         hostStates,
		Steps:              steps,
		Summary:            r.Summary,
		ZeroTokens:         r.ZeroTokens,
		StartedAt:          r.StartedAt,
		FinishedAt:         r.FinishedAt,
	}
	normalizeRunDetail(&d)
	return d
}

func strAnyParam(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func isHostFailure(st string) bool {
	return st == "fail" || st == "error" || st == "circuit_broken" || st == "rolled_back" || st == "aborted"
}

func indexOfString(arr []string, target string) int {
	for i, s := range arr {
		if s == target {
			return i
		}
	}
	return -1
}

func marshalMap(v any) string {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return "{}"
	}
	return string(b)
}

func strSliceAny(v any) []string {
	switch arr := v.(type) {
	case []string:
		return arr
	case []any:
		out := make([]string, 0, len(arr))
		for _, it := range arr {
			out = append(out, fmt.Sprintf("%v", it))
		}
		return out
	default:
		return nil
	}
}

type managerRuntimeDeps struct{ m *Manager }

func (m *Manager) runtimeDeps() blocks.RuntimeDeps { return managerRuntimeDeps{m: m} }
func (d managerRuntimeDeps) Store() *store.Store  { return d.m.store }
func (d managerRuntimeDeps) Vault() *vault.Vault  { return d.m.vault }
func (d managerRuntimeDeps) Config() *config.Manager { return d.m.cfg }
func (d managerRuntimeDeps) I18n() *i18n.Engine    { return d.m.i18nEng }
func (d managerRuntimeDeps) SSH() *ssh.Manager     { return d.m.sshMgr }
func (d managerRuntimeDeps) Agent() *agent.Manager { return d.m.agentMgr }
func (d managerRuntimeDeps) HTTPClient() *http.Client { return d.m.httpClient }
func (d managerRuntimeDeps) Emit(event string, data any) { d.m.emit(event, data) }
func (d managerRuntimeDeps) Log(cat, lvl, src, msg string, meta map[string]any) {
	d.m.logEvent(cat, lvl, src, msg, meta)
}
func (d managerRuntimeDeps) EvalBool(expr string, vars map[string]any) (bool, error) {
	return EvalBool(expr, vars)
}
func (d managerRuntimeDeps) InterpolateParams(params map[string]any, vars map[string]any) (map[string]any, error) {
	return InterpolateParams(params, vars)
}
