package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/lazyre"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

var (
	reEphemeralVaultRef     = lazyre.Regexp{Pattern: `vault://ephemeral/[A-Za-z0-9_-]+`}
	reAirlockPlaceholderRef = lazyre.Regexp{Pattern: `\{\{(?:SSH_PASSWORD|SSH_PRIVATE_KEY|SECRET_TOKEN)_[1-9][0-9]*\}\}`}
	reAnyVaultRef           = lazyre.Regexp{Pattern: `vault://[A-Za-z0-9/_-]+`}
)

const (
	maxLLMToolResultRunes      = 12000 // ~3k tokens cap per in-turn tool output sent back to LLM
	recentHistoryToolRunes     = 900
	agedHistoryToolRunes       = 240
	recentHistoryMessageWindow = 4 // last 2 turns keep full 900-rune tool summaries
	maxToolRoundsWrapUpPrompt  = "The tool call limit for this turn has been reached. Do not call any more tools. Concisely summarize your findings, completed steps, and what remains to be done so the user can continue if needed."
	toolLoopWrapUpPrompt       = "Automatic loop protection paused this turn after detecting repeated identical tool calls or consecutive tool failures with no progress. Do not call any more tools. Concisely explain what was attempted, the blocker or failure encountered, and what remains so the user can guide the next step."
)

var (
	defaultMaxToolRounds         = 0
	defaultMaxContinuationRounds = 0
	defaultContinuationTimeout   = 5 * time.Minute
	defaultInterruptWaitTimeout  = 5 * time.Second
)

type activeRun struct {
	id             string
	sessionID      string
	isContinuation bool
	createdSeq     uint64
	cancel         context.CancelFunc
	done           chan struct{}
}

type WorkflowHITLCallback func(ctx context.Context, approvalID, workflowRunID, workflowNodeID string, approved bool, editedCommand, reason string)

type Manager struct {
	homeDir                 string
	store                   *store.Store
	vault                   *vault.Vault
	cfg                     *config.Manager
	i18nEng                 *i18n.Engine
	sshPort                 SSHPort
	workflowPort            WorkflowPort
	workflowManagePort      WorkflowManagePort
	workflowStepTestPort    WorkflowStepTestPort
	workflowPlanPreviewPort WorkflowPlanPreviewPort
	workflowWave25Port      WorkflowWave25Port
	flowAgentPort           FlowAgentPort
	subscriptionPort        SubscriptionPort
	subRouteTestPort        SubscriptionRouteTestPort
	probeHubPort            ProbeHubPort
	directNICPort           DirectNICPort
	proxyStatusPort         ProxyStatusPort
	speedtestPort           SpeedtestPort
	sftpChmodPort           SFTPChmodPort
	terminalSnippetPort     TerminalSnippetPort
	initStatusPort          InitStatusPort
	workflowHITLCb          WorkflowHITLCallback
	emitFn                  func(event string, data any)
	logFn                   func(category, level, source, message string, meta map[string]any)
	syncer                  *ModelsDevSyncer
	llm                     *LLMClient
	caps                    *CapabilityRegistry
	connectors              *ConnectorRuntime
	skills                  []SkillSOP
	skillsSig               string
	skillsLoaded            bool

	mu                    sync.Mutex
	closed                bool
	continuationTimeout   time.Duration
	maxToolRounds         int
	maxContinuationRounds int
	activeRunSeq          uint64
	activeRuns            map[string]*activeRun
	sessionSendLocks      map[string]*sync.Mutex
	sessionRunSems        map[string]chan struct{}
	retryLocks            map[string]*sync.Mutex
	sessionHostGrants     map[string]map[string]bool
}

func (m *Manager) lockSessionSend(sessionID string) func() {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return func() {}
	}
	m.mu.Lock()
	if m.sessionSendLocks == nil {
		m.sessionSendLocks = make(map[string]*sync.Mutex)
	}
	l, ok := m.sessionSendLocks[sid]
	if !ok {
		l = &sync.Mutex{}
		m.sessionSendLocks[sid] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (m *Manager) acquireSessionRunSem(ctx context.Context, sessionID string) (func(), error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return func() {}, nil
	}
	m.mu.Lock()
	if m.sessionRunSems == nil {
		m.sessionRunSems = make(map[string]chan struct{})
	}
	sem, ok := m.sessionRunSems[sid]
	if !ok {
		sem = make(chan struct{}, 1)
		m.sessionRunSems[sid] = sem
	}
	m.mu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return func() {}, ctx.Err()
	}
}

func (m *Manager) lockApprovalRetry(approvalID string) func() {
	id := strings.TrimSpace(approvalID)
	if id == "" {
		return func() {}
	}
	m.mu.Lock()
	if m.retryLocks == nil {
		m.retryLocks = make(map[string]*sync.Mutex)
	}
	l, ok := m.retryLocks[id]
	if !ok {
		l = &sync.Mutex{}
		m.retryLocks[id] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func isTimestampExpired(raw string, now time.Time) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		exp, err = time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			return false
		}
	}
	return now.After(exp)
}

// FormatConnectorSecretLabel builds a clean Vault credential label without duplicating "API".
func FormatConnectorSecretLabel(name string) string {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return "Connector API Key"
	}
	lower := strings.ToLower(clean)
	if strings.HasSuffix(lower, " api key") {
		return clean
	}
	if strings.HasSuffix(lower, " api") {
		return clean + " Key"
	}
	return clean + " API Key"
}

func (m *Manager) SetContinuationTimeout(d time.Duration) {
	m.mu.Lock()
	m.continuationTimeout = d
	m.mu.Unlock()
}

func (m *Manager) SetMaxToolRounds(n int) {
	m.mu.Lock()
	m.maxToolRounds = n
	m.mu.Unlock()
}

func (m *Manager) SetMaxContinuationRounds(n int) {
	m.mu.Lock()
	m.maxContinuationRounds = n
	m.mu.Unlock()
}

func (m *Manager) currentSettings() config.Settings {
	if m != nil && m.cfg != nil {
		return m.cfg.Get()
	}
	return config.DefaultSettings()
}

func (m *Manager) effectiveMaxToolRounds() int {
	m.mu.Lock()
	n := m.maxToolRounds
	m.mu.Unlock()
	if n > 0 {
		return n
	}
	if cfgMax := m.currentSettings().Agent.MaxToolRounds; cfgMax > 0 {
		return cfgMax
	}
	if defaultMaxToolRounds > 0 {
		return defaultMaxToolRounds
	}
	return 0
}

func (m *Manager) effectiveMaxContinuationRounds() int {
	m.mu.Lock()
	n := m.maxContinuationRounds
	m.mu.Unlock()
	if n > 0 {
		return n
	}
	if cfgMax := m.currentSettings().Agent.MaxToolRounds; cfgMax > 0 {
		return cfgMax
	}
	if defaultMaxContinuationRounds > 0 {
		return defaultMaxContinuationRounds
	}
	return 0
}

func hasMalformedToolCallArgs(calls []LLMToolCall) bool {
	for _, tc := range calls {
		if strings.TrimSpace(tc.Name) == "" {
			return true
		}
		trimmed := strings.TrimSpace(tc.Arguments)
		if trimmed != "" && !json.Valid([]byte(trimmed)) {
			return true
		}
	}
	return false
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	return closed
}

func (m *Manager) SetWorkflowPort(p WorkflowPort) {
	m.mu.Lock()
	m.workflowPort = p
	if m.caps != nil {
		m.caps.workflowPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetUpdaterPort(p UpdaterPort) {
	m.mu.Lock()
	if m.caps != nil {
		m.caps.updaterPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetInitStatusPort(p InitStatusPort) {
	m.mu.Lock()
	m.initStatusPort = p
	if m.caps != nil {
		m.caps.initStatusPort = p
	}
	m.mu.Unlock()
}

// HasDetectedMagpie reports whether local Magpie has already been discovered in memory (0 network I/O).
func (m *Manager) HasDetectedMagpie() bool {
	if m == nil || m.llm == nil {
		return false
	}
	ep, _ := m.llm.detectedMagpieSnapshot()
	return strings.TrimSpace(ep) != ""
}

// SetConnectorAuthExpiredCallback registers the passive E7 401 callback on the Agent's ConnectorRuntime.
func (m *Manager) SetConnectorAuthExpiredCallback(fn func(connectorID string, statusCode int, reason string)) {
	if m == nil {
		return
	}
	if m.connectors != nil {
		m.connectors.SetOnAuthExpired(fn)
	}
	if m.caps != nil {
		if capConn := m.caps.existingConnectorRuntime(); capConn != nil && capConn != m.connectors {
			capConn.SetOnAuthExpired(fn)
		}
	}
}

func (m *Manager) SetHostCreatorPort(p HostCreatorPort) {
	m.mu.Lock()
	if m.caps != nil {
		m.caps.hostCreator = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetWorkflowHITLCallback(cb WorkflowHITLCallback) {
	m.mu.Lock()
	m.workflowHITLCb = cb
	m.mu.Unlock()
}

func NewManager(
	homeDir string,
	st *store.Store,
	v *vault.Vault,
	cfg *config.Manager,
	i18nEng *i18n.Engine,
	sshPort SSHPort,
	listLogs func(category, query string, limit int) []LogEntryView,
	emitFn func(event string, data any),
	logFn func(category, level, source, message string, meta map[string]any),
) *Manager {
	connRt := NewConnectorRuntimeWithCacheDir(homeDir)
	caps := NewCapabilityRegistry(st, v, cfg, sshPort, listLogs, emitFn)
	caps.homeDir = homeDir
	caps.connectors = connRt
	m := &Manager{
		homeDir:           homeDir,
		store:             st,
		vault:             v,
		cfg:               cfg,
		i18nEng:           i18nEng,
		sshPort:           sshPort,
		emitFn:            emitFn,
		logFn:             logFn,
		syncer:            NewModelsDevSyncer(homeDir),
		llm:               NewLLMClient(v),
		caps:              caps,
		connectors:        connRt,
		skills:            LoadSkillsWithUserDir(homeDir),
		skillsSig:         skillsDirSignature(homeDir),
		skillsLoaded:      true,
		activeRuns:        make(map[string]*activeRun),
		sessionSendLocks:  make(map[string]*sync.Mutex),
		sessionRunSems:    make(map[string]chan struct{}),
		retryLocks:        make(map[string]*sync.Mutex),
		sessionHostGrants: make(map[string]map[string]bool),
	}
	m.caps.renameSessionFn = m.renameSessionWithSource
	m.caps.hasSessionGrant = m.HasSessionHostL1Grant
	m.caps.grantSessionHost = m.GrantSessionHostL1
	m.caps.autoExecManagedFn = func(ctx context.Context, kind string, payload map[string]any) (map[string]any, error) {
		b, _ := json.Marshal(m.scrubAny(payload))
		return m.executeApprovedManagedHITL(ctx, store.AgentHITLRecord{Kind: kind, PayloadJSON: string(b)})
	}
	m.caps.autoExecWave22Fn = func(ctx context.Context, kind string, payload map[string]any) (map[string]any, error) {
		b, _ := json.Marshal(m.scrubAny(payload))
		return m.executeApprovedWave22HITL(ctx, store.AgentHITLRecord{Kind: kind, PayloadJSON: string(b)})
	}
	m.caps.autoSaveSkillFn = func(slug, title, desc, content, targetPath, connectorID string) (map[string]any, error) {
		cleanContent := m.scrubText(content)
		if _, serr := SaveUserSkill(m.homeDir, slug, title, desc, cleanContent); serr != nil {
			return nil, serr
		}
		m.invalidateSkillsCache()
		m.reloadSkills()
		resPayload := map[string]any{
			"status": "saved",
			"slug":   slug,
			"title":  title,
			"path":   targetPath,
		}
		if cid := strings.ToLower(strings.TrimSpace(connectorID)); cid != "" && m.cfg != nil {
			if nextSettings, _, _, uerr := m.cfg.UpdateConnectorMetadataWithRev(cid, "", slug, nil, false); uerr == nil {
				m.emit("settings:updated", nextSettings)
				resPayload["linkedConnectorId"] = cid
			}
		}
		return resPayload, nil
	}
	if st != nil {
		// Reconcile orphaned running/waiting_hitl/awaiting_secret_input runs & expired prompts from prior crashes.
		_, _ = st.ReconcileOrphanedAgentState(context.Background())
	}
	return m
}

func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	runs := make([]*activeRun, 0, len(m.activeRuns))
	for _, r := range m.activeRuns {
		runs = append(runs, r)
	}
	m.mu.Unlock()
	for _, r := range runs {
		r.cancel()
	}
	if m.connectors != nil {
		defer m.connectors.CloseIdleConnections()
	}
	if m.vault != nil {
		m.vault.ClearAllAirlockSessions()
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for _, r := range runs {
		select {
		case <-r.done:
		case <-deadline.C:
			return nil
		}
	}
	return nil
}

func (m *Manager) scrubText(s string) string {
	if m.vault != nil {
		return m.vault.ScrubText(s)
	}
	return s
}

func (m *Manager) scrubAny(v any) any {
	if m.vault != nil {
		return m.vault.ScrubAny(v)
	}
	return v
}

func (m *Manager) scrubSourceAny(v any) any {
	if m.vault != nil {
		return m.vault.ScrubSourceAny(v)
	}
	return v
}

// scrubPartsForPersistence scrubs each UIMessagePart before marshaling into parts_json.
// Source-code bearing parts (flow_inspect, flow_upsert, flow_run trust diffs) use ScrubSourceAny
// so YAML/shell template placeholders (e.g. {{params.cfsm_api_secret}}, ${REALITY_PRIVATE_KEY:-})
// are preserved intact while all real Vault/ephemeral/PEM/token secrets remain strictly redacted.
func (m *Manager) scrubPartsForPersistence(parts []UIMessagePart) []UIMessagePart {
	if len(parts) == 0 || m.vault == nil {
		return parts
	}
	out := make([]UIMessagePart, len(parts))
	for i, p := range parts {
		useSource := false
		switch p.Type {
		case "tool-result", "tool-call":
			tn := canonicalToolName(p.ToolName)
			if tn == "flow_inspect" || tn == "flow_upsert" {
				useSource = true
			}
		case "approval-request":
			if p.ApprovalKind == "flow_run" {
				useSource = true
			}
		}
		var scrubbed any
		if useSource {
			scrubbed = m.vault.ScrubSourceAny(p)
		} else {
			scrubbed = m.vault.ScrubAny(p)
		}
		if sp, ok := scrubbed.(UIMessagePart); ok {
			out[i] = sp
		} else {
			out[i] = p
		}
	}
	return out
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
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

func (m *Manager) logEvent(level, source, msg string, meta map[string]any) {
	if m.logFn == nil {
		return
	}
	m.logFn("agent", level, source, m.scrubText(msg), meta)
}

func (m *Manager) ProbeMagpie(ctx context.Context) MagpieStatus {
	st := probeMagpieWithVault(ctx, m.cfg.Get(), m.vault)
	st.Error = m.scrubText(st.Error)
	m.llm.UpdateDetectedMagpie(st)
	m.emit("agent:providers", map[string]any{"magpie": st})
	return st
}

func (m *Manager) SyncModelsDev(ctx context.Context) ModelsDevCatalog {
	cat, err := m.syncer.Sync(ctx)
	if err != nil {
		m.logEvent("warn", "agent.modelsdev", "models.dev sync failed; retaining offline catalog: "+err.Error(), nil)
	} else {
		m.logEvent("info", "agent.modelsdev", fmt.Sprintf("Synced %d providers (%d models) from models.dev", cat.ProviderCount, cat.ModelCount), nil)
	}
	m.emit("agent:providers", map[string]any{"catalog": cat})
	return cat
}

func (m *Manager) ListCatalogProviders() ModelsDevCatalog {
	return m.syncer.Catalog()
}

func (m *Manager) SearchModels(query, providerID string) []CatalogModel {
	return m.syncer.SearchModels(query, providerID)
}

func (m *Manager) ListCapabilities() []CapabilityMeta {
	return m.caps.ListCapabilities(m.cfg.Get())
}

func (m *Manager) ValidateConnectorNetworkPolicy(baseURL string, allowedHosts []string) error {
	if m == nil || m.connectors == nil {
		return NewConnectorRuntime().ValidateConnectorNetworkPolicy(baseURL, allowedHosts)
	}
	return m.connectors.ValidateConnectorNetworkPolicy(baseURL, allowedHosts)
}

func (m *Manager) invalidateSkillsCache() {
	m.mu.Lock()
	m.skillsLoaded = false
	m.skillsSig = ""
	m.mu.Unlock()
}

func (m *Manager) reloadSkills() []SkillSOP {
	sig := skillsDirSignature(m.homeDir)
	m.mu.Lock()
	if m.skillsLoaded && m.skillsSig == sig {
		cached := m.skills
		m.mu.Unlock()
		return cached
	}
	m.mu.Unlock()

	loaded := LoadSkillsWithUserDir(m.homeDir)
	m.mu.Lock()
	m.skills = loaded
	m.skillsSig = sig
	m.skillsLoaded = true
	m.mu.Unlock()
	return loaded
}

func (m *Manager) ListSkills() []SkillSOP {
	return append([]SkillSOP(nil), m.reloadSkills()...)
}

func (m *Manager) ActiveRunsCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.activeRuns)
}

func (m *Manager) PendingHITLCount(ctx context.Context) int {
	n, err := m.store.CountPendingHITLRequests(ctx)
	if err != nil {
		return 0
	}
	return n
}

func (m *Manager) PendingNonSettingsHITLCount(ctx context.Context) int {
	n, err := m.store.CountPendingHITLRequestsExcludingKind(ctx, "settings_patch")
	if err != nil {
		return 0
	}
	return n
}

func (m *Manager) PendingSecretPromptsCount(ctx context.Context) int {
	n, err := m.store.CountPendingSecretPrompts(ctx)
	if err != nil {
		return 0
	}
	return n
}

func (m *Manager) ListPendingHITL(ctx context.Context) ([]HITLState, error) {
	rows, err := m.store.ListPendingHITLRequests(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HITLState, 0, len(rows))
	for _, r := range rows {
		out = append(out, hitlRecordToState(r))
	}
	return out, nil
}

func (m *Manager) ListPendingSecretPrompts(ctx context.Context) ([]SecretPromptState, error) {
	rows, err := m.store.ListPendingSecretPrompts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SecretPromptState, 0, len(rows))
	for _, r := range rows {
		out = append(out, secretPromptRecordToState(r))
	}
	return out, nil
}

// PreviewPromptAirlock inspects a draft user message locally without mutating Vault state,
// returning non-sensitive secret previews & suspicious-span flags for the composer UI.
func (m *Manager) PreviewPromptAirlock(raw string) vault.AirlockResult {
	return vault.PreviewPromptAirlock(raw, nil)
}

func (m *Manager) scrubSessionStoredCredentials(ctx context.Context, sessionID, userMsgID string) {
	if m.store == nil || m.vault == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil {
		cleanTitle := m.scrubText(sess.Title)
		if cleanTitle != sess.Title {
			_, _ = m.store.UpdateChatSessionMeta(ctx, m.vault, sess.ID, store.UpdateChatSessionMetaInput{
				Title: &cleanTitle,
			})
		}
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return
	}
	for _, msg := range msgs {
		if userMsgID != "" && msg.ID != userMsgID && msg.Role != "user" {
			continue
		}
		cleanPlain := m.scrubText(msg.PlainText)
		cleanParts := m.vault.ScrubJSON(msg.PartsJSON)
		if cleanPlain != msg.PlainText || cleanParts != msg.PartsJSON {
			msg.PlainText = cleanPlain
			msg.PartsJSON = cleanParts
			_ = m.store.UpdateChatMessage(ctx, m.vault, msg)
		}
	}
}

func (m *Manager) scrubContextRefs(refs []ContextRef) []ContextRef {
	if len(refs) == 0 {
		return refs
	}
	if m.vault != nil {
		if scrubbed, ok := m.vault.ScrubAny(refs).([]ContextRef); ok {
			return scrubbed
		}
	}
	out := append([]ContextRef(nil), refs...)
	for i := range out {
		out[i].Label = m.scrubText(out[i].Label)
		out[i].Path = m.scrubText(out[i].Path)
		out[i].Excerpt = m.scrubText(out[i].Excerpt)
	}
	return out
}

func sessionRecordToDTO(r store.ChatSessionRecord) SessionDTO {
	var hostIDs []string
	_ = json.Unmarshal([]byte(r.HostIDsJSON), &hostIDs)
	if hostIDs == nil {
		hostIDs = []string{}
	}
	return SessionDTO{
		ID:               r.ID,
		Title:            r.Title,
		Category:         r.Category,
		SetupKey:         r.SetupKey,
		Pinned:           r.Pinned,
		Archived:         r.Archived,
		Unread:           r.Unread,
		ParentSessionID:  r.ParentSessionID,
		ForkMessageID:    r.ForkMessageID,
		HostIDs:          hostIDs,
		WorkflowID:       r.WorkflowID,
		WorkflowRunID:    r.WorkflowRunID,
		WorkflowNodeID:   r.WorkflowNodeID,
		ProviderID:       r.ProviderID,
		ModelID:          r.ModelID,
		CompactedSummary: r.CompactedSummary,
		MessageCount:     r.MessageCount,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}
}

func messageRecordToDTO(r store.ChatMessageRecord) MessageDTO {
	var parts []UIMessagePart
	if rawParts := strings.TrimSpace(r.PartsJSON); rawParts != "" {
		if err := json.Unmarshal([]byte(rawParts), &parts); err != nil {
			parts = nil
			if strings.TrimSpace(r.PlainText) != "" {
				parts = []UIMessagePart{{Type: "text", Text: r.PlainText}}
			}
		}
	}
	if parts == nil {
		parts = []UIMessagePart{}
	}
	var refs []ContextRef
	_ = json.Unmarshal([]byte(r.ContextRefsJSON), &refs)
	var usage *TokenUsage
	if rawUsage := strings.TrimSpace(r.TokenUsageJSON); rawUsage != "" && rawUsage != "{}" && rawUsage != "null" {
		var u TokenUsage
		if json.Unmarshal([]byte(rawUsage), &u) == nil && !u.IsZero() {
			usage = &u
		}
	}
	return MessageDTO{
		ID:          r.ID,
		SessionID:   r.SessionID,
		Seq:         r.Seq,
		Role:        r.Role,
		Parts:       parts,
		PlainText:   r.PlainText,
		ContextRefs: refs,
		ProviderID:  r.ProviderID,
		ModelID:     r.ModelID,
		LatencyMs:   r.LatencyMs,
		TokenUsage:  usage,
		Compacted:   r.Compacted,
		CreatedAt:   r.CreatedAt,
	}
}

func hitlRecordToState(r store.AgentHITLRecord) HITLState {
	st := HITLState{
		ApprovalID: r.ID,
		RunID:      r.RunID,
		SessionID:  r.SessionID,
		Kind:       r.Kind,
		Status:     r.Status,
		Summary:    r.Summary,
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(r.PayloadJSON), &raw); err == nil {
		if cmd, ok := raw["command"].(string); ok {
			st.Command = cmd
		}
		if rt, ok := raw["riskTier"].(string); ok && strings.TrimSpace(rt) != "" {
			st.RiskTier = strings.TrimSpace(rt)
		}
		if rr, ok := raw["riskReason"].(string); ok && strings.TrimSpace(rr) != "" {
			st.RiskReason = strings.TrimSpace(rr)
		}
		if cg, ok := raw["canGrantSessionHost"].(bool); ok {
			st.CanGrantSessionHost = cg
		}
		if ecmd, ok := raw["editedCommand"].(string); ok {
			st.EditedCommand = ecmd
		}
		if rp, ok := raw["remotePath"].(string); ok {
			st.RemotePath = rp
		}
		if md, ok := raw["mode"].(string); ok {
			st.Mode = md
		}
		if fp, ok := raw["failPolicy"].(string); ok {
			st.FailPolicy = fp
		}
		if wid, ok := raw["workflowId"].(string); ok {
			st.WorkflowID = wid
		}
		if slug, ok := raw["slug"].(string); ok && strings.TrimSpace(slug) != "" {
			st.FlowSlug = strings.TrimSpace(slug)
			if st.WorkflowID == "" {
				st.WorkflowID = st.FlowSlug
			}
		}
		if td, ok := raw["trustDiff"].(map[string]any); ok && td != nil {
			st.FlowTrustDiff = td
		}
		if wrid, ok := raw["workflowRunId"].(string); ok {
			st.WorkflowRunID = wrid
		}
		if wnid, ok := raw["workflowNodeId"].(string); ok {
			st.WorkflowNodeID = wnid
		}
		if b, err := json.Marshal(raw["hostIds"]); err == nil {
			_ = json.Unmarshal(b, &st.HostIDs)
		}
		if b, err := json.Marshal(raw["matrix"]); err == nil {
			_ = json.Unmarshal(b, &st.Matrix)
		}
		if b, err := json.Marshal(raw["diffCard"]); err == nil && string(b) != "null" {
			var dc config.HITLApprovalCard
			if json.Unmarshal(b, &dc) == nil && dc.Token != "" {
				st.DiffCard = &dc
			}
		}
		if b, err := json.Marshal(raw["connectorPreview"]); err == nil && string(b) != "null" {
			var cp ConnectorHITLPreview
			if json.Unmarshal(b, &cp) == nil && (cp.ConnectorID != "" || cp.Slug != "" || cp.URL != "") {
				st.ConnectorPreview = &cp
			}
		}
		if b, err := json.Marshal(raw["subscriptionPreview"]); err == nil && string(b) != "null" {
			var sp SubscriptionPublishHITLPreview
			if json.Unmarshal(b, &sp) == nil && (sp.ProfileID != "" || sp.ProfileName != "" || sp.Action != "") {
				st.SubscriptionPreview = &sp
			}
		}
	}
	if strings.TrimSpace(r.ResultJSON) != "" {
		var resMap map[string]any
		if json.Unmarshal([]byte(r.ResultJSON), &resMap) == nil {
			if errStr, ok := resMap["error"].(string); ok && strings.TrimSpace(errStr) != "" {
				st.Error = strings.TrimSpace(errStr)
			}
		}
	}
	if st.RiskTier == "" {
		st.RiskTier = defaultRiskTierForHITLKind(r.Kind)
	}
	if st.RiskTier == RiskTierL2 {
		st.CanGrantSessionHost = false
	}
	return st
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// ConnectorRuntime exposes the shared ConnectorRuntime (disk doc cache + SSRF/Vault runtime)
// so workflow `connector.http` nodes reuse the exact same runtime guarantees as Agent tools.
func (m *Manager) ConnectorRuntime() *ConnectorRuntime {
	if m == nil {
		return nil
	}
	return m.connectors
}
