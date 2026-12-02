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

	"github.com/cloudwego/eino/compose"
	"github.com/google/uuid"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/netsec"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
	"routehelm/internal/workflow/blocks"
)

type runResumeLock struct {
	mu   sync.Mutex
	refs int
}

type cronEntry struct {
	workflowID string
	sched      *CronSchedule
	lastMinute string
}

type SubscriptionSyncPort interface {
	SyncAndPublishForWorkflow(ctx context.Context, profileID string, syncExternalSources bool) (map[string]any, error)
}

type ProbeHubInjectionPort interface {
	ResolveHostProbeInjection(ctx context.Context, hostID string) (endpoint, hostWriteToken string, ok bool)
}

// ProbeHubWave26Port extends ProbeHubInjectionPort with Wave 26 pre-flight hub health inspection
// and post-install real telemetry heartbeat verification. *probe.HubManager implements it directly.
type ProbeHubWave26Port interface {
	ProbeHubInjectionPort
	CheckHubHealthForPreFlight(ctx context.Context) probe.HubPreFlightHealth
	WaitForFreshHostTelemetry(ctx context.Context, hostID string, since time.Time, timeout time.Duration) (*probe.HostTelemetryFrame, bool)
}

type Manager struct {
	store                 *store.Store
	vault                 *vault.Vault
	cfg                   *config.Manager
	i18nEng               *i18n.Engine
	sshMgr                *ssh.Manager
	agentMgr              *agent.Manager
	subPort               SubscriptionSyncPort
	probePort             ProbeHubInjectionPort
	hostUpdatedFn         func(host store.HostRecord)
	probeHeartbeatTimeout time.Duration
	httpClient            *http.Client
	reg         *blocks.Registry
	customNodes *CustomNodeRegistry
	lockPool    *ResourceLockPool
	emitFn      func(event string, data any)
	logFn      func(category, level, source, message string, meta map[string]any)

	mu            sync.Mutex
	activeRuns    map[string]context.CancelFunc
	activeRunWF   map[string]string
	runResumeMu   map[string]*runResumeLock
	testApprovals map[string]pendingTestStepApproval
	cronJobs      map[string]*cronEntry
	cronStopCh  chan struct{}
	cronStarted bool
	cronCtx     context.Context
	cronCancel  context.CancelFunc
	cronSem     chan struct{}
	cronWg      sync.WaitGroup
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
		customNodes: NewCustomNodeRegistry(""),
		lockPool:    NewResourceLockPool(),
		emitFn:      emitFn,
		logFn:       logFn,
		activeRuns:    make(map[string]context.CancelFunc),
		activeRunWF:   make(map[string]string),
		runResumeMu:   make(map[string]*runResumeLock),
		testApprovals: make(map[string]pendingTestStepApproval),
		cronJobs:      make(map[string]*cronEntry),
		cronStopCh:  make(chan struct{}),
		cronCtx:     cronCtx,
		cronCancel:  cronCancel,
		cronSem:     make(chan struct{}, 8),
	}
	if st != nil {
		if n, err := st.ReconcileOrphanedWorkflowRuns(context.Background()); err == nil && n > 0 {
			m.logEvent("workflow", "warn", "workflow.recovery", fmt.Sprintf("Reconciled %d orphaned running workflow run(s) after restart", n), map[string]any{"count": n})
		}
	}
	if v != nil && st != nil {
		v.AddRefScanner(m.VaultRefScanner())
	}
	m.syncCronFromStore(context.Background())
	return m
}

// VaultRefScanner inspects persisted workflow definitions for vault:// credential references
// so Vault deletion/orphan cleanup never destroys active workflow secrets.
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
				collectWorkflowVaultRefs(out, def.ID, n.ID, "", n.Config, r.UpdatedAt)
				if n.InlineDef != nil {
					for _, inp := range n.InlineDef.Inputs {
						if s, ok := inp.DefaultValue.(string); ok {
							collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.inputs."+inp.Key, s, r.UpdatedAt)
						}
					}
					for envK, envV := range n.InlineDef.Runner.EnvMap {
						collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.runner.envMap."+envK, envV, r.UpdatedAt)
					}
					for idx, arg := range n.InlineDef.Runner.Args {
						collectWorkflowVaultRefs(out, def.ID, n.ID, fmt.Sprintf("inlineDef.runner.args[%d]", idx), arg, r.UpdatedAt)
					}
					if n.InlineDef.Runner.Template != "" {
						collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.runner.template", n.InlineDef.Runner.Template, r.UpdatedAt)
					}
					if n.InlineDef.Runner.HTTPPath != "" {
						collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.runner.httpPath", n.InlineDef.Runner.HTTPPath, r.UpdatedAt)
					}
					for sk, sv := range n.InlineDef.Runner.SubflowInputMap {
						collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.runner.subflowInputMap."+sk, sv, r.UpdatedAt)
					}
					if src := n.InlineDef.Runner.Source; src != nil {
						if src.InlineScript != "" {
							collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.runner.source.inlineScript", src.InlineScript, r.UpdatedAt)
						}
						if src.URL != "" {
							collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.runner.source.url", src.URL, r.UpdatedAt)
						}
						if src.EntryCommand != "" {
							collectWorkflowVaultRefs(out, def.ID, n.ID, "inlineDef.runner.source.entryCommand", src.EntryCommand, r.UpdatedAt)
						}
					}
				}
			}
		}
		if cnReg := m.CustomNodes(); cnReg != nil {
			for _, cn := range cnReg.List() {
				for _, inp := range cn.Inputs {
					if s, ok := inp.DefaultValue.(string); ok {
						collectWorkflowVaultRefs(out, "custom_node:"+cn.ID, inp.Key, "defaultValue", s, cn.UpdatedAt)
					}
				}
				for envK, envV := range cn.Runner.EnvMap {
					collectWorkflowVaultRefs(out, "custom_node:"+cn.ID, envK, "envMap", envV, cn.UpdatedAt)
				}
				for idx, arg := range cn.Runner.Args {
					collectWorkflowVaultRefs(out, "custom_node:"+cn.ID, fmt.Sprintf("args[%d]", idx), "args", arg, cn.UpdatedAt)
				}
				if cn.Runner.Template != "" {
					collectWorkflowVaultRefs(out, "custom_node:"+cn.ID, "template", "template", cn.Runner.Template, cn.UpdatedAt)
				}
				if cn.Runner.HTTPPath != "" {
					collectWorkflowVaultRefs(out, "custom_node:"+cn.ID, "httpPath", "httpPath", cn.Runner.HTTPPath, cn.UpdatedAt)
				}
				for sk, sv := range cn.Runner.SubflowInputMap {
					collectWorkflowVaultRefs(out, "custom_node:"+cn.ID, sk, "subflowInputMap", sv, cn.UpdatedAt)
				}
			}
		}
		return out, nil
	}
}

// SetNodesDir configures persistent local JSON storage (<homeDir>/nodes/*.json) for CustomNodeRegistry.
func (m *Manager) SetNodesDir(nodesDir string) {
	if m == nil {
		return
	}
	reg := NewCustomNodeRegistry(nodesDir)
	m.mu.Lock()
	m.customNodes = reg
	m.mu.Unlock()
}

func (m *Manager) CustomNodes() *CustomNodeRegistry {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.customNodes
}

func (m *Manager) SetSubscriptionPort(p SubscriptionSyncPort) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.subPort = p
	m.mu.Unlock()
}

func (m *Manager) SubscriptionPort() SubscriptionSyncPort {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.subPort
}

func (m *Manager) SetProbeHubPort(p ProbeHubInjectionPort) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.probePort = p
	m.mu.Unlock()
}

func (m *Manager) ProbeHubPort() ProbeHubInjectionPort {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.probePort
}

func (m *Manager) SetHostUpdatedHook(fn func(host store.HostRecord)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.hostUpdatedFn = fn
	m.mu.Unlock()
}

func (m *Manager) notifyHostUpdated(rec store.HostRecord) {
	if m == nil || strings.TrimSpace(rec.ID) == "" {
		return
	}
	m.mu.Lock()
	hook := m.hostUpdatedFn
	m.mu.Unlock()
	if hook != nil {
		hook(rec)
		return
	}
	m.emit("vps:updated", rec)
}

func (m *Manager) SetProbeHeartbeatTimeoutForTest(d time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.probeHeartbeatTimeout = d
	m.mu.Unlock()
}

func (m *Manager) getProbeHeartbeatTimeout(overrideSec int) time.Duration {
	if overrideSec > 0 {
		if overrideSec > 60 {
			overrideSec = 60
		}
		return time.Duration(overrideSec) * time.Second
	}
	m.mu.Lock()
	d := m.probeHeartbeatTimeout
	m.mu.Unlock()
	if d > 0 {
		return d
	}
	return 20 * time.Second
}

func (m *Manager) ListCustomNodes() []CustomNodeDef {
	if cn := m.CustomNodes(); cn != nil {
		return cn.List()
	}
	return OfficialCustomNodes()
}

func (m *Manager) GetCustomNode(id string) (CustomNodeDef, error) {
	cn := m.CustomNodes()
	if cn == nil {
		return CustomNodeDef{}, ErrCustomNodeNotFound
	}
	return cn.Get(id)
}

// GetOfficialCustomNodeDefault returns the pristine built-in official step definition
// without mutating any saved copy in ~/.routehelm/nodes/*.json (for Wave 23 inline "Reset to Default").
func (m *Manager) GetOfficialCustomNodeDefault(id string) (CustomNodeDef, error) {
	def, ok := OfficialCustomNodeDefault(id)
	if !ok {
		return CustomNodeDef{}, fmt.Errorf("%w: %s is not an official preset step", ErrCustomNodeNotFound, strings.TrimSpace(id))
	}
	return def, nil
}

func (m *Manager) SaveCustomNode(def CustomNodeDef) (CustomNodeDef, error) {
	cn := m.CustomNodes()
	if cn == nil {
		return CustomNodeDef{}, errors.New("custom node registry unavailable")
	}
	saved, err := cn.Save(def)
	if err != nil {
		return CustomNodeDef{}, err
	}
	payload := map[string]any{"action": "saved", "customNode": saved}
	m.emit("workflow:custom_node", payload)
	m.emit("workflow:event", map[string]any{"action": "custom_node_saved", "customNode": saved})
	return saved, nil
}

func (m *Manager) DeleteCustomNode(id string) error {
	cn := m.CustomNodes()
	if cn == nil {
		return errors.New("custom node registry unavailable")
	}
	if err := cn.Delete(id); err != nil {
		return err
	}
	m.emit("workflow:custom_node", map[string]any{"action": "deleted", "customNodeId": id})
	m.emit("workflow:event", map[string]any{"action": "custom_node_deleted", "customNodeId": id})
	return nil
}

func (m *Manager) DuplicateCustomNode(id, newName string) (CustomNodeDef, error) {
	cn := m.CustomNodes()
	if cn == nil {
		return CustomNodeDef{}, errors.New("custom node registry unavailable")
	}
	cloned, err := cn.Duplicate(id, newName)
	if err != nil {
		return CustomNodeDef{}, err
	}
	m.emit("workflow:custom_node", map[string]any{"action": "saved", "customNode": cloned})
	m.emit("workflow:event", map[string]any{"action": "custom_node_saved", "customNode": cloned})
	return cloned, nil
}

func (m *Manager) ResetOfficialCustomNode(id string) (CustomNodeDef, error) {
	cn := m.CustomNodes()
	if cn == nil {
		return CustomNodeDef{}, errors.New("custom node registry unavailable")
	}
	reset, err := cn.ResetOfficial(id)
	if err != nil {
		return CustomNodeDef{}, err
	}
	m.emit("workflow:custom_node", map[string]any{"action": "saved", "customNode": reset})
	m.emit("workflow:event", map[string]any{"action": "custom_node_saved", "customNode": reset})
	return reset, nil
}

func (m *Manager) ImportCustomNodeJSON(rawJSON string) (CustomNodeDef, error) {
	cn := m.CustomNodes()
	if cn == nil {
		return CustomNodeDef{}, errors.New("custom node registry unavailable")
	}
	saved, err := cn.ImportJSON(rawJSON)
	if err != nil {
		return CustomNodeDef{}, err
	}
	m.emit("workflow:custom_node", map[string]any{"action": "saved", "customNode": saved})
	m.emit("workflow:event", map[string]any{"action": "custom_node_saved", "customNode": saved})
	return saved, nil
}

func (m *Manager) ExportCustomNodeJSON(id string) (string, error) {
	cn := m.CustomNodes()
	if cn == nil {
		return "", ErrCustomNodeNotFound
	}
	return cn.ExportJSON(id)
}

func (m *Manager) InspectLocalScriptMeta(targetPath string, isDir bool) LocalScriptMeta {
	return InspectLocalScriptMeta(targetPath, isDir, m.scrubStr)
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
				delete(m.runResumeMu, runID)
			}
		}
		m.mu.Unlock()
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

func (m *Manager) Registry() *blocks.Registry        { return m.reg }
func (m *Manager) ListBlocks() []blocks.BlockMeta    { return m.reg.ListMeta() }
func (m *Manager) ListTemplates() []OfficialTemplateMeta { return OfficialTemplates() }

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
	memCount := len(m.activeRuns)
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
		if m.store != nil {
			if wf, err := m.store.GetWorkflow(context.Background(), wfID); err == nil && wf.Name != "" {
				name = wf.Name
			}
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
		out = append(out, m.enrichDefinitionTrust(ctx, recordToDefinition(r)))
	}
	return out, nil
}

func (m *Manager) GetWorkflow(ctx context.Context, id string) (Definition, error) {
	if tpl, ok := FindOfficialTemplate(id); ok {
		return m.enrichDefinitionTrust(ctx, tpl.Definition), nil
	}
	rec, err := m.store.GetWorkflow(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrWorkflowNotFound) {
			return Definition{}, fmt.Errorf("%w: %s", ErrWorkflowNotFound, id)
		}
		return Definition{}, err
	}
	return m.enrichDefinitionTrust(ctx, recordToDefinition(rec)), nil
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
	var cleanedHosts []string
	seenHosts := make(map[string]bool, len(targetHostIDs))
	for _, rawH := range targetHostIDs {
		h := strings.TrimSpace(rawH)
		if h != "" && !seenHosts[h] {
			seenHosts[h] = true
			cleanedHosts = append(cleanedHosts, h)
		}
	}
	if len(cleanedHosts) > 0 {
		def.TargetHostIDs = cleanedHosts
	}
	// Wave 24: strip legacy {{inputs.targetHostId}} boilerplate and materialize sensible concrete defaults
	// so newly cloned playbooks cleanly inherit Definition.TargetHostIDs and display exact executable values.
	defaultReplacements := map[string]any{
		"{{inputs.anytlsPort}}":    10443,
		"{{inputs.vlessPort}}":     11443,
		"{{inputs.realityServer}}": "www.apple.com",
		"{{inputs.ipVersion}}":     "dual",
		"{{inputs.preferredNic}}":  "",
		"{{inputs.cfsmWorkerUrl}}": "",
		"{{inputs.cfsmSecretRef}}": "",
	}
	for i := range def.Nodes {
		cfg := def.Nodes[i].Config
		if cfg != nil {
			for _, hostKey := range []string{"targetHostId", "hostRef"} {
				if rawVal, ok := cfg[hostKey].(string); ok && strings.TrimSpace(rawVal) == "{{inputs.targetHostId}}" {
					delete(cfg, hostKey)
				}
			}
			for k, rawVal := range cfg {
				if s, ok := rawVal.(string); ok {
					if repl, hit := defaultReplacements[strings.TrimSpace(s)]; hit {
						cfg[k] = repl
					}
				}
			}
		}
		if def.Nodes[i].ConcurrencyKey == "host:{{inputs.targetHostId}}" && len(cleanedHosts) > 0 {
			def.Nodes[i].ConcurrencyKey = "host:" + cleanedHosts[0]
		}
	}
	return m.SaveWorkflow(ctx, def)
}

func (m *Manager) SaveWorkflow(ctx context.Context, rawDef Definition) (Definition, error) {
	def := NormalizeDefinition(rawDef)
	if def.IsOfficial {
		return Definition{}, ErrOfficialImmutable
	}
	if _, isTpl := FindOfficialTemplate(def.ID); isTpl {
		return Definition{}, ErrOfficialImmutable
	}
	if strings.TrimSpace(def.ID) == "" {
		def.ID = "wf_" + uuid.NewString()[:12]
	} else if m.store != nil {
		if existing, err := m.store.GetWorkflow(ctx, def.ID); err == nil && existing.IsOfficial {
			return Definition{}, ErrOfficialImmutable
		}
	}
	if strings.TrimSpace(def.Name) == "" {
		def.Name = "Untitled Workflow"
	}
	def.Name = m.ensureUniqueName(ctx, def.ID, def.Name)

	// Sync trigger.cron config.cronExpr <-> def.CronExpr
	for i := range def.Nodes {
		if def.Nodes[i].Type != "trigger.cron" || def.Nodes[i].Policy.Disabled {
			continue
		}
		nodeExpr := strings.TrimSpace(strAnyParam(def.Nodes[i].Config, "cronExpr"))
		if strings.TrimSpace(def.CronExpr) == "" && nodeExpr != "" {
			def.CronExpr = nodeExpr
		} else if nodeExpr != "" && nodeExpr != strings.TrimSpace(def.CronExpr) {
			prevStoredExpr := ""
			if existing, gerr := m.store.GetWorkflow(ctx, def.ID); gerr == nil {
				prevStoredExpr = strings.TrimSpace(existing.CronExpr)
			}
			if strings.TrimSpace(def.CronExpr) == prevStoredExpr {
				def.CronExpr = nodeExpr
			} else {
				def.Nodes[i].Config["cronExpr"] = strings.TrimSpace(def.CronExpr)
			}
		} else if strings.TrimSpace(def.CronExpr) != "" {
			def.Nodes[i].Config["cronExpr"] = strings.TrimSpace(def.CronExpr)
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

	// Wave 25: preserve TrustedDigest ONLY if executable content digest is unchanged (e.g. rename/cron toggle);
	// ANY modification to steps, commands, scripts, or target hosts automatically invalidates prior trust!
	newDigest, _, _ := m.ComputeWorkflowTrustDigest(ctx, def)
	if m.store != nil {
		if existing, gerr := m.store.GetWorkflow(ctx, def.ID); gerr == nil {
			if existing.TrustedDigest != "" && existing.TrustedDigest == newDigest && !def.IsDraftFromChat {
				def.TrustedDigest = existing.TrustedDigest
				def.TrustedAt = existing.TrustedAt
			} else {
				def.TrustedDigest = ""
				def.TrustedAt = ""
			}
		} else {
			def.TrustedDigest = ""
			def.TrustedAt = ""
		}
	}

	defBytes, _ := json.Marshal(def)
	selJSON := ""
	if def.HostSelector != nil {
		if sb, serr := json.Marshal(def.HostSelector); serr == nil {
			selJSON = string(sb)
		}
	}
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
		TrustedDigest:     def.TrustedDigest,
		TrustedAt:         def.TrustedAt,
		HostSelectorJSON:  selJSON,
		IsDraftFromChat:   def.IsDraftFromChat,
		BatchFirstGuard:   def.BatchFirstGuard,
	})
	if err != nil {
		return Definition{}, err
	}
	saved := m.enrichDefinitionTrust(ctx, recordToDefinition(rec))
	m.registerOrRemoveCron(saved)
	m.emitWorkflowUpdated("saved", saved.ID, &saved)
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

	m.mu.Lock()
	var cancels []context.CancelFunc
	for runID, wfID := range m.activeRunWF {
		if wfID == id {
			if cancel, ok := m.activeRuns[runID]; ok {
				cancels = append(cancels, cancel)
			}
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
	m.emitWorkflowUpdated("deleted", id, nil)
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
	cleanExpr := strings.TrimSpace(cronExpr)
	if cleanExpr == "" {
		cleanExpr = strings.TrimSpace(def.CronExpr)
	}
	if enabled || cleanExpr != "" {
		if _, err := ParseCron(cleanExpr); err != nil {
			return Definition{}, err
		}
	}
	if err := m.store.UpdateWorkflowCron(ctx, id, cleanExpr, enabled, ""); err != nil {
		return Definition{}, err
	}
	updated, err := m.GetWorkflow(ctx, id)
	if err != nil {
		return Definition{}, err
	}
	m.registerOrRemoveCron(updated)
	m.emitWorkflowUpdated("cron_updated", updated.ID, &updated)
	return updated, nil
}

func (m *Manager) ValidateWorkflow(def Definition) ValidationReport {
	return ValidateDAGWithCustomNodes(def, m.reg, m.CustomNodes())
}

// --- Agent WorkflowPort Integration ---

func (m *Manager) ValidateDraft(draft map[string]any) (bool, []string, error) {
	b, err := json.Marshal(draft)
	if err != nil {
		return false, []string{err.Error()}, err
	}
	var def Definition
	if err := json.Unmarshal(b, &def); err != nil {
		return false, []string{err.Error()}, err
	}
	rep := ValidateDAGWithCustomNodes(def, m.reg, m.CustomNodes())
	var msgs []string
	for _, iss := range rep.Issues {
		msgs = append(msgs, iss.Message)
	}
	return rep.Valid, msgs, nil
}

func (m *Manager) ListCustomNodesSummary(_ context.Context) ([]map[string]any, error) {
	items := m.ListCustomNodes()
	out := make([]map[string]any, 0, len(items))
	for _, cn := range items {
		sourceKind := ""
		if cn.Runner.Source != nil {
			sourceKind = cn.Runner.Source.Kind
		}
		out = append(out, map[string]any{
			"id":            cn.ID,
			"name":          cn.Name,
			"nameEn":        cn.NameEN,
			"description":   cn.Description,
			"category":      cn.Category,
			"origin":        cn.Origin,
			"riskLevel":     cn.RiskLevel,
			"defaultTarget": cn.DefaultTarget,
			"runnerKind":    cn.Runner.Kind,
			"sourceKind":    sourceKind,
			"inputs":        cn.Inputs,
			"outputs":       cn.Outputs,
		})
	}
	return out, nil
}

func (m *Manager) SaveAgentCustomNode(_ context.Context, raw map[string]any) (map[string]any, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCustomNodeInvalid, err)
	}
	var def CustomNodeDef
	if err := json.Unmarshal(b, &def); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCustomNodeInvalid, err)
	}
	if def.Origin == "" || def.Origin == "official" {
		def.Origin = "agent"
	}
	if isOfficialCustomNodeID(strings.TrimSpace(def.ID)) {
		return nil, fmt.Errorf("%w: agent cannot overwrite official preset node %q", ErrOfficialImmutable, def.ID)
	}
	saved, err := m.SaveCustomNode(def)
	if err != nil {
		return nil, err
	}
	sb, _ := json.Marshal(saved)
	var out map[string]any
	_ = json.Unmarshal(sb, &out)
	return out, nil
}

func (m *Manager) ListWorkflowsSummary(ctx context.Context) ([]map[string]any, error) {
	out := make([]map[string]any, 0)
	for _, tpl := range OfficialTemplates() {
		out = append(out, map[string]any{
			"id":           tpl.ID,
			"name":         tpl.NameZH,
			"nameEn":       tpl.NameEN,
			"description":  tpl.DescZH,
			"isOfficial":   true,
			"inputsSchema": tpl.Definition.InputsSchema,
		})
	}
	if m.store != nil {
		wfs, err := m.ListWorkflows(ctx)
		if err != nil {
			return out, err
		}
		for _, wf := range wfs {
			out = append(out, map[string]any{
				"id":            wf.ID,
				"name":          wf.Name,
				"description":   wf.Description,
				"isOfficial":    false,
				"cronEnabled":   wf.CronEnabled,
				"cronExpr":      wf.CronExpr,
				"targetHostIds": wf.TargetHostIDs,
				"inputsSchema":  wf.InputsSchema,
			})
		}
	}
	return out, nil
}

func (m *Manager) RunApprovedWorkflow(ctx context.Context, workflowID string, hostIDs []string, mode, failPolicy string) (map[string]any, error) {
	return m.RunApprovedWorkflowWithInputs(ctx, workflowID, nil, hostIDs, mode, failPolicy)
}

func (m *Manager) RunApprovedWorkflowWithInputs(ctx context.Context, workflowID string, inputs map[string]any, hostIDs []string, mode, failPolicy string) (map[string]any, error) {
	expDigest := ""
	if def, ok := m.loadRawDefinitionNoEnrich(ctx, workflowID); ok {
		expDigest, _, _ = m.ComputeWorkflowTrustDigest(ctx, def)
	}
	det, err := m.RunWorkflow(ctx, RunRequest{
		WorkflowID:     workflowID,
		Inputs:         inputs,
		HostIDs:        hostIDs,
		Mode:           mode,
		FailPolicy:     failPolicy,
		TriggerSource:  "agent",
		TrustAndRun:    true,
		ExpectedDigest: expDigest,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"runId":        det.ID,
		"workflowId":   det.WorkflowID,
		"workflowName": det.WorkflowName,
		"status":       det.Status,
		"summary":      det.Summary,
		"artifacts":    len(det.Artifacts),
		"resumable":    det.Resumable,
	}, nil
}

// --- Eino Execution: RunWorkflow, ResolveApproval, RerunFromNode, StartBatchRun ---

func (m *Manager) RunWorkflow(ctx context.Context, req RunRequest) (RunDetail, error) {
	return m.executeGraphRun(ctx, req, "", 0, 0, nil, nil, nil)
}

func (m *Manager) StartBatchRun(ctx context.Context, req BatchRunRequest) (BatchRunResult, error) {
	if len(req.BatchInputs) == 0 {
		return BatchRunResult{}, fmt.Errorf("%w: batchInputs cannot be empty", ErrDAGInvalid)
	}
	batchID := "wfb_" + uuid.NewString()[:12]
	total := len(req.BatchInputs)
	runs := make([]RunDetail, total)
	errs := make([]error, total)

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, inp := range req.BatchInputs {
		wg.Add(1)
		go func(idx int, inputs map[string]any) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r, err := m.executeGraphRun(ctx, RunRequest{
				WorkflowID:    req.WorkflowID,
				Inputs:        inputs,
				TriggerSource: "batch",
				Definition:    req.Definition,
			}, batchID, idx, total, nil, nil, nil)
			runs[idx] = r
			errs[idx] = err
		}(i, inp)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return BatchRunResult{BatchID: batchID, Runs: runs}, err
		}
	}
	return BatchRunResult{BatchID: batchID, Runs: runs}, nil
}

func (m *Manager) RerunFromNode(ctx context.Context, req RerunFromNodeRequest) (RunDetail, error) {
	prevRec, err := m.store.GetWorkflowRun(ctx, strings.TrimSpace(req.RunID))
	if err != nil {
		return RunDetail{}, err
	}
	var def Definition
	if err := json.Unmarshal([]byte(prevRec.DefinitionSnapshotJSON), &def); err != nil {
		return RunDetail{}, fmt.Errorf("parse definition snapshot: %w", err)
	}
	def = NormalizeDefinition(def)

	targetID := strings.TrimSpace(req.NodeID)
	foundIdx := -1
	for i := range def.Nodes {
		if def.Nodes[i].ID == targetID {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		return RunDetail{}, fmt.Errorf("%w: node %q not found in run %s", ErrDAGInvalid, targetID, prevRec.ID)
	}
	if len(req.PatchedConfig) > 0 {
		if def.Nodes[foundIdx].Config == nil {
			def.Nodes[foundIdx].Config = map[string]any{}
		}
		for k, v := range req.PatchedConfig {
			def.Nodes[foundIdx].Config[k] = v
		}
	}

	skipNodes, preloadedSteps, preloadedNodeStates, prevInputs := collectCompletedUpstreamFromRun(ctx, m.store, prevRec, def, targetID)
	var prevHostIDs []string
	_ = json.Unmarshal([]byte(prevRec.HostIDsJSON), &prevHostIDs)

	trustAndRun := false
	expectedDigest := ""
	if prevRec.Status != "waiting_trust" {
		// Re-verify live local script integrity against saved workflow before auto-trusting rerun.
		checkDef := def
		if stored, ok := m.loadRawDefinitionNoEnrich(ctx, prevRec.WorkflowID); ok {
			checkDef.TrustedDigest = stored.TrustedDigest
			checkDef.TrustedAt = stored.TrustedAt
		}
		if fast, ferr := m.evaluateTrustDigestFast(ctx, checkDef); ferr == nil {
			if !fast.ScriptDrifted && !fast.HasMissing {
				trustAndRun = true
				expectedDigest = fast.CurrentDigest
			}
		}
	}

	return m.executeGraphRun(ctx, RunRequest{
		WorkflowID:     prevRec.WorkflowID,
		Inputs:         prevInputs,
		HostIDs:        prevHostIDs,
		Mode:           prevRec.Mode,
		FailPolicy:     prevRec.FailPolicy,
		TriggerSource:  "rerun",
		Definition:     &def,
		TrustAndRun:    trustAndRun,
		ExpectedDigest: expectedDigest,
	}, prevRec.BatchID, prevRec.BatchIndex, prevRec.BatchTotal, skipNodes, preloadedSteps, preloadedNodeStates)
}

func (m *Manager) ResolveApproval(ctx context.Context, req ResolveApprovalRequest) (RunDetail, error) {
	if strings.HasPrefix(strings.TrimSpace(req.ApprovalID), "wft_app_") && !req.Approve {
		m.cancelTestStepApproval(strings.TrimSpace(req.ApprovalID))
		return RunDetail{
			ID:     strings.TrimSpace(req.RunID),
			Status: "aborted",
		}, nil
	}
	runID := strings.TrimSpace(req.RunID)
	if runID == "" {
		return RunDetail{}, fmt.Errorf("%w: runId cannot be empty", ErrApprovalNotFound)
	}
	unlock := m.lockRunResume(runID)
	defer unlock()

	runRec, err := m.store.GetWorkflowRun(ctx, runID)
	if err != nil {
		return RunDetail{}, err
	}
	if runRec.Status != "waiting_hitl" && runRec.Status != "waiting_gate" && runRec.Status != "canary_pending" {
		return m.GetRunDetail(ctx, runID)
	}
	var pendingApp WorkflowApprovalRequest
	_ = json.Unmarshal([]byte(runRec.PendingApprovalJSON), &pendingApp)
	if strings.TrimSpace(req.ApprovalID) != "" && pendingApp.ApprovalID != "" && pendingApp.ApprovalID != strings.TrimSpace(req.ApprovalID) {
		return RunDetail{}, fmt.Errorf("%w: approvalId mismatch", ErrApprovalNotFound)
	}
	var def Definition
	if err := json.Unmarshal([]byte(runRec.DefinitionSnapshotJSON), &def); err != nil {
		return RunDetail{}, fmt.Errorf("parse workflow snapshot: %w", err)
	}
	def = NormalizeDefinition(def)

	// Wave 25: handle flat multi-host BatchFirstGuard resume cleanly
	if pendingApp.Kind == batchFirstGuardApprovalKind {
		return m.resumeBatchFirstGuard(ctx, runRec, def, req.Approve)
	}

	interruptID := strings.TrimSpace(pendingApp.InterruptID)
	if interruptID == "" {
		return RunDetail{}, fmt.Errorf("%w: checkpoint interrupt id missing for run %s", ErrCheckpointMissing, runID)
	}

	cpStore := &sqliteCheckPointStore{
		store:      m.store,
		vault:      m.vault,
		runID:      runID,
		workflowID: runRec.WorkflowID,
	}
	runnable, err := m.compileEinoGraph(ctx, def, "", cpStore, 64)
	if err != nil {
		return RunDetail{}, err
	}

	runCtx, cancel := context.WithCancel(ctx)
	m.registerActiveRun(runID, runRec.WorkflowID, cancel)
	defer m.unregisterActiveRun(runID, cancel)

	dec := einoResumeDecision{
		Approve:         req.Approve,
		TweakParamsJSON: marshalJSONDefault(req.TweakParams, "{}"),
		EditedCommand:   req.EditedCommand,
	}
	resumeCtx := compose.ResumeWithData(runCtx, interruptID, dec)
	cbHandler := m.buildEinoCallbackHandler(runID, runRec.WorkflowID)

	outSt, invokeErr := runnable.Invoke(
		resumeCtx,
		WorkflowState{},
		compose.WithCheckPointID(runID),
		compose.WithCallbacks(cbHandler),
	)
	return m.finalizeEinoInvocation(ctx, runRec, def, cpStore, outSt, invokeErr)
}

func (m *Manager) executeGraphRun(
	ctx context.Context,
	req RunRequest,
	batchID string,
	batchIdx, batchTotal int,
	skipNodes map[string]bool,
	preloadedSteps map[string]map[string]any,
	preloadedNodeStates map[string]NodeRunState,
) (RunDetail, error) {
	var def Definition
	if req.Definition != nil {
		def = NormalizeDefinition(*req.Definition)
		if def.ID == "" {
			def.ID = strings.TrimSpace(req.WorkflowID)
		}
	} else {
		wfID := strings.TrimSpace(req.WorkflowID)
		if tpl, ok := FindOfficialTemplate(wfID); ok {
			def = NormalizeDefinition(tpl.Definition)
		} else {
			rec, gerr := m.store.GetWorkflow(ctx, wfID)
			if gerr != nil {
				if errors.Is(gerr, store.ErrWorkflowNotFound) {
					return RunDetail{}, fmt.Errorf("%w: %s", ErrWorkflowNotFound, wfID)
				}
				return RunDetail{}, gerr
			}
			def = NormalizeDefinition(recordToDefinition(rec))
		}
	}

	report := ValidateDAG(def, m.reg)
	if !report.Valid {
		return RunDetail{}, fmt.Errorf("%w: %s", ErrDAGInvalid, report.Issues[0].Message)
	}

	// Merge inputsSchema defaults + req.Inputs + req.TriggerPayload + req.HostIDs
	inputs := make(map[string]any)
	for _, f := range def.InputsSchema {
		if f.DefaultValue != nil {
			inputs[f.Key] = f.DefaultValue
		}
	}
	for k, v := range req.TriggerPayload {
		inputs[k] = v
	}
	for k, v := range req.Inputs {
		inputs[k] = v
	}
	if req.SkipProbeIfUnready {
		inputs["skipProbeIfUnready"] = true
	}
	hostIDs := append([]string(nil), req.HostIDs...)
	if len(hostIDs) == 0 {
		hostIDs = extractHostIDsFromInputs(inputs)
	}
	if len(hostIDs) == 0 {
		_, resolvedIDs, _ := m.resolveDefinitionHosts(ctx, def, "zh-CN")
		hostIDs = resolvedIDs
	}
	if m.store != nil && len(req.HostIDs) > 0 {
		for _, hid := range req.HostIDs {
			clean := strings.TrimSpace(hid)
			if clean == "" {
				continue
			}
			if _, herr := m.store.GetHost(ctx, clean); herr != nil {
				return RunDetail{}, fmt.Errorf("%w: %s", ErrMissingHost, clean)
			}
		}
	}
	if _, hasHostIds := inputs["hostIds"]; !hasHostIds && len(hostIDs) > 0 {
		inputs["hostIds"] = hostIDs
	}
	if _, hasTarget := inputs["targetHostId"]; !hasTarget && len(hostIDs) > 0 {
		inputs["targetHostId"] = hostIDs[0]
	}

	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = def.DefaultMode
	}
	failPolicy := strings.TrimSpace(req.FailPolicy)
	if failPolicy == "" {
		failPolicy = def.DefaultFailPolicy
	}
	triggerSrc := strings.TrimSpace(req.TriggerSource)
	if triggerSrc == "" {
		triggerSrc = "manual"
	}

	// Wave 25/27: Canonical Content-Fingerprint TrustDigest Gate (single-pass digest fast path;
	// skips full PreviewWorkflowPlan rendering whenever the workflow is already trusted or read-only!).
	fast, _ := m.evaluateTrustDigestFast(ctx, def)
	missingScript := fast.HasMissing
	trustedRun := fast.IsTrusted && !missingScript
	exp := strings.TrimSpace(req.ExpectedDigest)
	if !trustedRun && (req.TrustAndRun || exp != "") {
		if !missingScript && exp != "" && exp == fast.CurrentDigest {
			if req.TrustAndRun && !def.IsOfficial && def.ID != "" && m.store != nil {
				if req.Definition == nil {
					_, _ = m.TrustWorkflow(ctx, def.ID, fast.CurrentDigest)
				} else if storedRec, gerr := m.store.GetWorkflow(ctx, def.ID); gerr == nil {
					storedDigest, _, _ := m.ComputeWorkflowTrustDigest(ctx, recordToDefinition(storedRec))
					if storedDigest == fast.CurrentDigest {
						_, _ = m.TrustWorkflow(ctx, def.ID, fast.CurrentDigest)
					}
				}
			}
			trustedRun = true
		} else {
			ovCopy, _ := m.GetTrustOverview(ctx, def, "zh-CN")
			return RunDetail{
				WorkflowID:         def.ID,
				WorkflowName:       def.Name,
				TriggerSource:      triggerSrc,
				Mode:               mode,
				FailPolicy:         failPolicy,
				Status:             "waiting_trust",
				HostIDs:            hostIDs,
				DefinitionSnapshot: def,
				HostStates:         map[string]HostRunState{},
				NodeStates:         map[string]NodeRunState{},
				Steps:              []StepLogDTO{},
				TrustOverview:      &ovCopy,
				Summary:            "Workflow content or bound script changed since review; re-confirm trust",
				ZeroTokens:         true,
			}, nil
		}
	}
	if !trustedRun && fast.RequiresTrust && triggerSrc == "cron" {
		m.logEvent("workflow", "warn", "workflow.cron.untrusted_skipped",
			fmt.Sprintf("Skipped scheduled run for untrusted workflow %q (%s, reason=%s)", def.Name, def.ID, fast.Reason),
			map[string]any{"workflowId": def.ID, "reason": fast.Reason})
		ovCopy, _ := m.GetTrustOverview(ctx, def, "zh-CN")
		return RunDetail{
			WorkflowID:         def.ID,
			WorkflowName:       def.Name,
			TriggerSource:      triggerSrc,
			Mode:               mode,
			FailPolicy:         failPolicy,
			Status:             "waiting_trust",
			HostIDs:            hostIDs,
			DefinitionSnapshot: def,
			HostStates:         map[string]HostRunState{},
			NodeStates:         map[string]NodeRunState{},
			Steps:              []StepLogDTO{},
			TrustOverview:      &ovCopy,
			Summary:            "Scheduled run skipped: workflow version requires trust review",
			ZeroTokens:         true,
		}, nil
	}
	if !trustedRun && fast.RequiresTrust {
		ovCopy, _ := m.GetTrustOverview(ctx, def, "zh-CN")
		return RunDetail{
			WorkflowID:         def.ID,
			WorkflowName:       def.Name,
			TriggerSource:      triggerSrc,
			Mode:               mode,
			FailPolicy:         failPolicy,
			Status:             "waiting_trust",
			HostIDs:            hostIDs,
			DefinitionSnapshot: def,
			HostStates:         map[string]HostRunState{},
			NodeStates:         map[string]NodeRunState{},
			Steps:              []StepLogDTO{},
			TrustOverview:      &ovCopy,
			Summary:            "Workflow requires version trust confirmation before executing write/local steps",
			ZeroTokens:         true,
		}, nil
	}

	// Wave 25: Flat multi-host playbook execution with strict per-host isolation & optional BatchFirstGuard
	if len(hostIDs) > 1 && len(skipNodes) == 0 && !hasLogicBatchNode(def) && hasHostTargetedNode(def) {
		return m.executeMultiHostPlaybookRun(ctx, def, req, inputs, hostIDs, mode, failPolicy, triggerSrc, trustedRun, fast.HasMutatingSteps)
	}

	runID := "wfr_" + uuid.NewString()[:12]
	now := time.Now().UTC().Format(time.RFC3339Nano)
	defBytes, _ := json.Marshal(def)

	runRec := store.WorkflowRunRecord{
		ID:                     runID,
		WorkflowID:             def.ID,
		WorkflowName:           def.Name,
		TriggerSource:          triggerSrc,
		Mode:                   mode,
		FailPolicy:             failPolicy,
		Status:                 "running",
		HostIDsJSON:            marshalJSONDefault(hostIDs, "[]"),
		DefinitionSnapshotJSON: string(defBytes),
		HostStatesJSON:         "{}",
		NodeStatesJSON:         marshalJSONDefault(preloadedNodeStates, "{}"),
		InputsJSON:             marshalJSONDefault(m.scrubAny(inputs), "{}"),
		PendingApprovalJSON:    "{}",
		CheckpointID:           runID,
		BatchID:                batchID,
		BatchIndex:             batchIdx,
		BatchTotal:             batchTotal,
		ZeroTokens:             true,
		StartedAt:              now,
		CreatedAt:              now,
	}
	if m.store != nil {
		if _, err := m.store.CreateWorkflowRun(ctx, m.vault, runRec); err != nil {
			return RunDetail{}, err
		}
	}

	initState := newInitialWorkflowState(
		runID, def.ID, def.Name, triggerSrc, failPolicy,
		inputs, hostIDs, skipNodes, preloadedSteps, preloadedNodeStates,
		batchID, batchIdx, batchTotal,
	)
	initState.TrustedRun = trustedRun
	scrubWorkflowState(m.vault, &initState)

	cpStore := &sqliteCheckPointStore{
		store:      m.store,
		vault:      m.vault,
		runID:      runID,
		workflowID: def.ID,
		latestState: initState,
	}

	runnable, err := m.compileEinoGraph(ctx, def, "", cpStore, 64)
	if err != nil {
		runRec.Status = "failed"
		runRec.Summary = m.scrubStr(err.Error())
		runRec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if m.store != nil {
			_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, runRec)
		}
		return RunDetail{}, err
	}

	runCtx, cancel := context.WithCancel(ctx)
	m.registerActiveRun(runID, def.ID, cancel)
	defer m.unregisterActiveRun(runID, cancel)

	cbHandler := m.buildEinoCallbackHandler(runID, def.ID)
	m.emit("workflow:run", runRecordToDetail(runRec, []StepLogDTO{}, []WorkflowArtifact{}))

	outSt, invokeErr := runnable.Invoke(
		runCtx,
		initState,
		compose.WithCheckPointID(runID),
		compose.WithCallbacks(cbHandler),
	)
	return m.finalizeEinoInvocation(ctx, runRec, def, cpStore, outSt, invokeErr)
}

func (m *Manager) finalizeEinoInvocation(
	ctx context.Context,
	runRec store.WorkflowRunRecord,
	def Definition,
	cpStore *sqliteCheckPointStore,
	outSt WorkflowState,
	invokeErr error,
) (RunDetail, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)

	// 1. Check if CloudWeGo Eino interrupted for HITL / canary / local.exec approval!
	if info, isInt := compose.ExtractInterruptInfo(invokeErr); isInt && info != nil {
		var appReq WorkflowApprovalRequest
		interruptID := ""
		for _, ic := range info.InterruptContexts {
			if ic == nil {
				continue
			}
			interruptID = ic.ID
			switch tv := ic.Info.(type) {
			case WorkflowApprovalRequest:
				appReq = tv
			case *WorkflowApprovalRequest:
				if tv != nil {
					appReq = *tv
				}
			}
			if appReq.ApprovalID != "" {
				break
			}
		}
		if appReq.ApprovalID == "" {
			appReq.ApprovalID = "wfa_app_" + uuid.NewString()[:12]
		}
		appReq.InterruptID = interruptID
		appReq.RunID = runRec.ID
		appReq.WorkflowID = runRec.WorkflowID
		appReq.Status = "pending"

		cpStore.mu.Lock()
		snap := cpStore.latestState
		cpStore.mu.Unlock()
		scrubWorkflowState(m.vault, &snap)

		runRec.Status = "waiting_hitl"
		runRec.PendingHITLID = appReq.ApprovalID
		runRec.PendingNodeID = appReq.NodeID
		runRec.PendingApprovalJSON = marshalJSONDefault(m.scrubAny(appReq), "{}")
		runRec.NodeStatesJSON = snap.NodeStatesJSON
		runRec.HostStatesJSON = snap.HostStatesJSON
		runRec.InputsJSON = snap.InputsJSON
		runRec.Summary = m.scrubStr(appReq.Summary)
		runRec.ZeroTokens = snap.ZeroTokens
		runRec.FinishedAt = ""
		if m.store != nil {
			_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, runRec)
		}

		detail, _ := m.GetRunDetail(ctx, runRec.ID)
		m.emit("workflow:approval", appReq)
		m.emit("workflow:run", detail)
		m.emit("workflow:run_updated", detail)
		return detail, nil
	}

	// 2. Terminal completion (passed / failed / aborted)
	scrubWorkflowState(m.vault, &outSt)
	status := "passed"
	summary := "Workflow completed"
	if invokeErr != nil {
		if errors.Is(invokeErr, context.Canceled) {
			status = "aborted"
			summary = "Workflow aborted"
		} else {
			status = "failed"
			summary = m.scrubStr(invokeErr.Error())
		}
	} else if outSt.LastStatus == "error" || outSt.LastStatus == "fail" || strings.TrimSpace(outSt.ErrorText) != "" {
		status = "failed"
		if outSt.ErrorText != "" {
			summary = outSt.ErrorText
		} else {
			summary = "Workflow failed at node " + outSt.LastNodeID
		}
	} else {
		ns := decodeNodeStatesJSON(outSt.NodeStatesJSON)
		passedCount := 0
		failedCount := 0
		for _, s := range ns {
			if s.Status == "passed" {
				passedCount++
			} else if s.Status == "failed" {
				failedCount++
			}
		}
		if failedCount > 0 && passedCount == 0 {
			status = "failed"
		}
		summary = fmt.Sprintf("Completed %d node(s) (%d failed)", passedCount, failedCount)
	}

	// Persist final state_json into workflow_checkpoints (status="completed") so RerunFromNode can ALWAYS reuse upstream outputs!
	if m.store != nil {
		_, _ = m.store.UpsertWorkflowCheckpoint(ctx, m.vault, store.WorkflowCheckpointRecord{
			CheckpointID: runRec.ID,
			RunID:        runRec.ID,
			WorkflowID:   runRec.WorkflowID,
			NodeID:       outSt.LastNodeID,
			StateJSON:    marshalJSONDefault(outSt, "{}"),
			Data:         []byte{},
			Status:       "completed",
		})
	}

	runRec.Status = status
	runRec.PendingHITLID = ""
	runRec.PendingNodeID = ""
	runRec.PendingApprovalJSON = "{}"
	if strings.TrimSpace(outSt.NodeStatesJSON) != "" && outSt.NodeStatesJSON != "{}" {
		runRec.NodeStatesJSON = outSt.NodeStatesJSON
	}
	if strings.TrimSpace(outSt.HostStatesJSON) != "" && outSt.HostStatesJSON != "{}" {
		runRec.HostStatesJSON = outSt.HostStatesJSON
	}
	if strings.TrimSpace(outSt.InputsJSON) != "" && outSt.InputsJSON != "{}" {
		runRec.InputsJSON = outSt.InputsJSON
	}
	if outSt.StoppedEarlyByAI && !strings.Contains(summary, "stopped early by AI") {
		summary += " (stopped early by AI)"
	}
	runRec.Summary = m.scrubStr(summary)
	runRec.ZeroTokens = outSt.ZeroTokens
	runRec.FinishedAt = now
	if m.store != nil {
		_, _ = m.store.UpdateWorkflowRun(ctx, m.vault, runRec)
	}

	detail, err := m.GetRunDetail(ctx, runRec.ID)
	if err != nil {
		detail = runRecordToDetail(runRec, []StepLogDTO{}, []WorkflowArtifact{})
	}
	if outSt.StoppedEarlyByAI {
		detail.StoppedEarlyByAI = true
	}
	m.emit("workflow:run", detail)
	m.emit("workflow:run_updated", detail)
	return detail, nil
}

// --- Backward-Compatible Helpers ---

func (m *Manager) RetryRunHost(ctx context.Context, runID, hostID string) (RunDetail, error) {
	prevRec, err := m.store.GetWorkflowRun(ctx, strings.TrimSpace(runID))
	if err != nil {
		return RunDetail{}, err
	}
	cleanHost := strings.TrimSpace(hostID)
	prevHostIDs := decodeStringSliceJSON(prevRec.HostIDsJSON)
	if len(prevHostIDs) > 0 && cleanHost != "" {
		found := false
		for _, h := range prevHostIDs {
			if h == cleanHost {
				found = true
				break
			}
		}
		if !found {
			return RunDetail{}, fmt.Errorf("%w: host %q not part of run %s", ErrMissingHost, cleanHost, runID)
		}
	}
	var def Definition
	_ = json.Unmarshal([]byte(prevRec.DefinitionSnapshotJSON), &def)
	def = NormalizeDefinition(def)
	inputs := decodeMapJSON(prevRec.InputsJSON)
	if cleanHost != "" {
		inputs["targetHostId"] = cleanHost
		inputs["hostIds"] = []string{cleanHost}
	}
	return m.RunWorkflow(ctx, RunRequest{
		WorkflowID:    prevRec.WorkflowID,
		Inputs:        inputs,
		HostIDs:       []string{cleanHost},
		Mode:          "serial",
		FailPolicy:    prevRec.FailPolicy,
		TriggerSource: "rerun",
		Definition:    &def,
	})
}

func (m *Manager) ResolveManualGate(ctx context.Context, runID, _ string, optionID string) (RunDetail, error) {
	opt := strings.ToLower(strings.TrimSpace(optionID))
	approve := opt != "reject" && opt != "rejected" && opt != "cancel" && opt != "abort"
	return m.ResolveApproval(ctx, ResolveApprovalRequest{
		RunID:   runID,
		Approve: approve,
	})
}

func (m *Manager) ResumeFromHITLByApproval(ctx context.Context, runID, _, approvalID string, approved bool, editedCommand, _ string) (RunDetail, error) {
	return m.ResolveApproval(ctx, ResolveApprovalRequest{
		RunID:         runID,
		ApprovalID:    approvalID,
		Approve:       approved,
		EditedCommand: editedCommand,
	})
}

// --- Queries ---

func (m *Manager) GetRunArtifacts(ctx context.Context, runID string) ([]WorkflowArtifact, error) {
	if m.store == nil {
		return []WorkflowArtifact{}, nil
	}
	rows, err := m.store.ListWorkflowArtifactsByRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	out := make([]WorkflowArtifact, 0, len(rows))
	for _, r := range rows {
		var cols []string
		var dataRows []map[string]any
		_ = json.Unmarshal([]byte(r.ColumnsJSON), &cols)
		_ = json.Unmarshal([]byte(r.RowsJSON), &dataRows)
		out = append(out, WorkflowArtifact{
			ID:        r.ID,
			RunID:     r.RunID,
			Kind:      r.Kind,
			Title:     r.Title,
			Subtitle:  r.Subtitle,
			Value:     r.Value,
			Columns:   cols,
			Rows:      dataRows,
			Filename:  r.Filename,
			NodeID:    r.NodeID,
			CreatedAt: r.CreatedAt,
		})
	}
	return out, nil
}

func (m *Manager) ListRuns(ctx context.Context, workflowID string, limit int) ([]RunDetail, error) {
	rows, err := m.store.ListWorkflowRuns(ctx, workflowID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]RunDetail, 0, len(rows))
	for _, r := range rows {
		arts, _ := m.GetRunArtifacts(ctx, r.ID)
		out = append(out, runRecordToDetail(r, []StepLogDTO{}, arts))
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
		inMap := decodeMapJSON(sr.InputJSON)
		outMap := decodeMapJSON(sr.OutputJSON)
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
	arts, _ := m.GetRunArtifacts(ctx, runID)
	return runRecordToDetail(rec, steps, arts), nil
}

// --- Cron Management ---

func (m *Manager) TriggerCronNow(ctx context.Context, workflowID string) (RunDetail, error) {
	def, err := m.GetWorkflow(ctx, workflowID)
	if err != nil {
		return RunDetail{}, err
	}
	if !def.IsOfficial && m.store != nil {
		_ = m.store.UpdateWorkflowCron(ctx, def.ID, def.CronExpr, def.CronEnabled, time.Now().UTC().Format(time.RFC3339))
	}
	return m.RunWorkflow(ctx, RunRequest{
		WorkflowID:    def.ID,
		HostIDs:       def.TargetHostIDs,
		Mode:          def.DefaultMode,
		FailPolicy:    def.DefaultFailPolicy,
		TriggerSource: "cron",
	})
}

func (m *Manager) syncCronFromStore(ctx context.Context) {
	if m.store == nil {
		return
	}
	rows, err := m.store.ListWorkflows(ctx)
	if err != nil {
		return
	}
	for _, r := range rows {
		m.registerOrRemoveCron(recordToDefinition(r))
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
	lastMin := ""
	if prev, ok := m.cronJobs[def.ID]; ok {
		lastMin = prev.lastMinute
	}
	m.cronJobs[def.ID] = &cronEntry{workflowID: def.ID, sched: sched, lastMinute: lastMin}
}

func (m *Manager) unregisterCron(workflowID string) {
	m.mu.Lock()
	delete(m.cronJobs, workflowID)
	m.mu.Unlock()
}

func (m *Manager) evaluateCronTick(now time.Time) {
	minuteKey := now.Format("2006-01-02 15:04")
	var due []string
	m.mu.Lock()
	for wfID, entry := range m.cronJobs {
		if entry.lastMinute == minuteKey {
			continue
		}
		if entry.sched.Matches(now) {
			entry.lastMinute = minuteKey
			due = append(due, wfID)
		}
	}
	m.mu.Unlock()

	for _, wfID := range due {
		select {
		case m.cronSem <- struct{}{}:
		default:
			continue
		}
		m.cronWg.Add(1)
		go func(id string) {
			defer m.cronWg.Done()
			defer func() { <-m.cronSem }()
			runCtx, cancel := context.WithTimeout(m.cronCtx, 10*time.Minute)
			defer cancel()
			_, _ = m.TriggerCronNow(runCtx, id)
		}(wfID)
	}
}

// --- Internal Helpers ---

func (m *Manager) registerActiveRun(runID, wfID string, cancel context.CancelFunc) {
	m.mu.Lock()
	m.activeRuns[runID] = cancel
	m.activeRunWF[runID] = wfID
	m.mu.Unlock()
}

func (m *Manager) unregisterActiveRun(runID string, cancel context.CancelFunc) {
	cancel()
	m.mu.Lock()
	delete(m.activeRuns, runID)
	delete(m.activeRunWF, runID)
	m.mu.Unlock()
}

func (m *Manager) ensureUniqueName(ctx context.Context, selfID, baseName string) string {
	if m.store == nil {
		return baseName
	}
	rows, err := m.store.ListWorkflows(ctx)
	if err != nil {
		return baseName
	}
	taken := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.ID != selfID {
			taken[strings.ToLower(strings.TrimSpace(r.Name))] = true
		}
	}
	if !taken[strings.ToLower(strings.TrimSpace(baseName))] {
		return baseName
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s (%d)", baseName, i)
		if !taken[strings.ToLower(strings.TrimSpace(cand))] {
			return cand
		}
	}
	return baseName
}

func recordToDefinition(r store.WorkflowRecord) Definition {
	var def Definition
	if strings.TrimSpace(r.DefinitionJSON) != "" {
		_ = json.Unmarshal([]byte(r.DefinitionJSON), &def)
	}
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
	def.TrustedDigest = strings.TrimSpace(r.TrustedDigest)
	def.TrustedAt = strings.TrimSpace(r.TrustedAt)
	def.IsDraftFromChat = r.IsDraftFromChat
	def.BatchFirstGuard = r.BatchFirstGuard
	if strings.TrimSpace(r.HostSelectorJSON) != "" && strings.TrimSpace(r.HostSelectorJSON) != "{}" {
		var sel HostSelector
		if json.Unmarshal([]byte(r.HostSelectorJSON), &sel) == nil && strings.TrimSpace(sel.Mode) != "" {
			def.HostSelector = &sel
		}
	}
	def.CreatedAt = r.CreatedAt
	def.UpdatedAt = r.UpdatedAt
	return NormalizeDefinition(def)
}

func runRecordToDetail(r store.WorkflowRunRecord, steps []StepLogDTO, artifacts []WorkflowArtifact) RunDetail {
	hostIDs := decodeStringSliceJSON(r.HostIDsJSON)
	if hostIDs == nil {
		hostIDs = []string{}
	}
	var def Definition
	_ = json.Unmarshal([]byte(r.DefinitionSnapshotJSON), &def)
	def = NormalizeDefinition(def)
	hostStates := decodeHostStatesJSON(r.HostStatesJSON)
	nodeStates := decodeNodeStatesJSON(r.NodeStatesJSON)
	inputs := decodeMapJSON(r.InputsJSON)
	if steps == nil {
		steps = []StepLogDTO{}
	}
	if artifacts == nil {
		artifacts = []WorkflowArtifact{}
	}

	var pendingApp *WorkflowApprovalRequest
	if strings.TrimSpace(r.PendingApprovalJSON) != "" && r.PendingApprovalJSON != "{}" {
		var tmp WorkflowApprovalRequest
		if json.Unmarshal([]byte(r.PendingApprovalJSON), &tmp) == nil && tmp.ApprovalID != "" {
			pendingApp = &tmp
		}
	}
	resumable := (r.Status == "waiting_hitl" || r.Status == "waiting_gate" || r.Status == "canary_pending") && pendingApp != nil && pendingApp.InterruptID != ""
	stoppedEarly := strings.Contains(r.Summary, "stopped early by AI") || strings.Contains(r.Summary, "stopped_early_by_ai")

	return RunDetail{
		ID:                 r.ID,
		WorkflowID:         r.WorkflowID,
		WorkflowName:       r.WorkflowName,
		TriggerSource:      r.TriggerSource,
		Mode:               r.Mode,
		FailPolicy:         r.FailPolicy,
		Status:             r.Status,
		Inputs:             inputs,
		HostIDs:            hostIDs,
		CanaryHostID:       r.CanaryHostID,
		PendingHITLID:      r.PendingHITLID,
		PendingNodeID:      r.PendingNodeID,
		PendingApproval:    pendingApp,
		DefinitionSnapshot: def,
		HostStates:         hostStates,
		NodeStates:         nodeStates,
		Steps:              steps,
		Artifacts:          artifacts,
		BatchID:            r.BatchID,
		BatchIndex:         r.BatchIndex,
		BatchTotal:         r.BatchTotal,
		Resumable:          resumable,
		StoppedEarlyByAI:   stoppedEarly,
		FailedHostIDs:      extractFailedHostIDs(hostStates),
		Summary:            r.Summary,
		ZeroTokens:         r.ZeroTokens,
		StartedAt:          r.StartedAt,
		FinishedAt:         r.FinishedAt,
	}
}

func extractHostIDsFromInputs(inputs map[string]any) []string {
	if inputs == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	add := func(s string) {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, k := range []string{"hostIds", "targetHostIds"} {
		switch arr := inputs[k].(type) {
		case []string:
			for _, s := range arr {
				add(s)
			}
		case []any:
			for _, it := range arr {
				if s, ok := it.(string); ok {
					add(s)
				}
			}
		}
	}
	for _, k := range []string{"targetHostId", "hostId", "hubHostId"} {
		if s, ok := inputs[k].(string); ok {
			add(s)
		}
	}
	return out
}

func strAnyParam(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

type managerRuntimeDeps struct{ m *Manager }

func (m *Manager) runtimeDeps() blocks.RuntimeDeps    { return managerRuntimeDeps{m: m} }
func (d managerRuntimeDeps) Store() *store.Store      { return d.m.store }
func (d managerRuntimeDeps) Vault() *vault.Vault      { return d.m.vault }
func (d managerRuntimeDeps) Config() *config.Manager  { return d.m.cfg }
func (d managerRuntimeDeps) I18n() *i18n.Engine       { return d.m.i18nEng }
func (d managerRuntimeDeps) SSH() *ssh.Manager        { return d.m.sshMgr }
func (d managerRuntimeDeps) Agent() *agent.Manager    { return d.m.agentMgr }
func (d managerRuntimeDeps) HTTPClient() *http.Client { return d.m.httpClient }
func (d managerRuntimeDeps) Emit(event string, data any) {
	d.m.emit(event, data)
}
func (d managerRuntimeDeps) Log(cat, lvl, src, msg string, meta map[string]any) {
	d.m.logEvent(cat, lvl, src, msg, meta)
}
func (d managerRuntimeDeps) EvalBool(expr string, vars map[string]any) (bool, error) {
	return EvalBool(expr, vars)
}
func (d managerRuntimeDeps) InterpolateParams(params map[string]any, vars map[string]any) (map[string]any, error) {
	return InterpolateParams(params, vars)
}
func (d managerRuntimeDeps) InterpolateString(src string, vars map[string]any) (string, error) {
	return InterpolateString(src, vars)
}
