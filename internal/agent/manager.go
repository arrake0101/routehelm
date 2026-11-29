package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type activeRun struct {
	id             string
	sessionID      string
	isContinuation bool
	cancel         context.CancelFunc
	done           chan struct{}
}

type WorkflowHITLCallback func(ctx context.Context, approvalID, workflowRunID, workflowNodeID string, approved bool, editedCommand, reason string)

type Manager struct {
	homeDir        string
	store          *store.Store
	vault          *vault.Vault
	cfg            *config.Manager
	i18nEng        *i18n.Engine
	sshPort        SSHPort
	workflowPort   WorkflowPort
	workflowHITLCb WorkflowHITLCallback
	emitFn         func(event string, data any)
	logFn          func(category, level, source, message string, meta map[string]any)
	syncer         *ModelsDevSyncer
	llm            *LLMClient
	caps           *CapabilityRegistry
	connectors     *ConnectorRuntime
	skills         []SkillSOP

	mu                  sync.Mutex
	closed              bool
	continuationTimeout time.Duration
	activeRuns          map[string]*activeRun
}

func (m *Manager) SetContinuationTimeout(d time.Duration) {
	m.mu.Lock()
	m.continuationTimeout = d
	m.mu.Unlock()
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
	connRt := NewConnectorRuntime()
	caps := NewCapabilityRegistry(st, v, cfg, sshPort, listLogs, emitFn)
	caps.homeDir = homeDir
	caps.connectors = connRt
	m := &Manager{
		homeDir:    homeDir,
		store:      st,
		vault:      v,
		cfg:        cfg,
		i18nEng:    i18nEng,
		sshPort:    sshPort,
		emitFn:     emitFn,
		logFn:      logFn,
		syncer:     NewModelsDevSyncer(homeDir),
		llm:        NewLLMClient(v),
		caps:       caps,
		connectors: connRt,
		skills:     LoadSkillsWithUserDir(homeDir),
		activeRuns: make(map[string]*activeRun),
	}
	m.caps.renameSessionFn = m.renameSessionWithSource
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

func (m *Manager) reloadSkills() []SkillSOP {
	loaded := LoadSkillsWithUserDir(m.homeDir)
	m.mu.Lock()
	m.skills = loaded
	m.mu.Unlock()
	return loaded
}

func (m *Manager) ListSkills() []SkillSOP {
	return append([]SkillSOP(nil), m.reloadSkills()...)
}

func (m *Manager) ActiveRunsCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, r := range m.activeRuns {
		if !r.isContinuation {
			count++
		}
	}
	return count
}

func (m *Manager) PendingHITLCount(ctx context.Context) int {
	n, err := m.store.CountPendingHITLRequests(ctx)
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

func (m *Manager) ResolveSecretInput(
	ctx context.Context,
	sessionID, requestID string,
	payload ResolveSecretInputPayload,
) (SecretPromptState, error) {
	// Zero-trust defense in depth: always wipe in-memory secret copies before returning.
	defer func() {
		payload.Secret = ""
		payload.Passphrase = ""
	}()

	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return SecretPromptState{}, fmt.Errorf("%w: requestId is required", ErrInvalidInput)
	}
	rec, err := m.store.GetSecretPrompt(ctx, reqID)
	if err != nil {
		return SecretPromptState{}, fmt.Errorf("%w: %s", ErrSecretPromptNotFound, reqID)
	}
	if sid := strings.TrimSpace(sessionID); sid != "" && rec.SessionID != "" && sid != rec.SessionID {
		return SecretPromptState{}, fmt.Errorf("%w: %s", ErrSecretPromptNotFound, reqID)
	}
	if rec.Status == "completed" || rec.Status == "cancelled" {
		return secretPromptRecordToState(rec), nil
	}

	action := strings.ToLower(strings.TrimSpace(payload.Action))
	if action == "" {
		action = "submit"
	}

	if action == "cancel" {
		resObj := map[string]any{
			"status":    "cancelled",
			"requestId": rec.ID,
			"kind":      rec.Kind,
		}
		resJSON, _ := json.Marshal(resObj)
		rec, err = m.store.ResolveSecretPrompt(ctx, m.vault, rec.ID, "cancelled", string(resJSON))
		if err != nil {
			return SecretPromptState{}, err
		}
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "cancelled", "")
		}
		st := secretPromptRecordToState(rec)
		m.emit("agent:secret_prompt", st)
		m.updateSecretPromptPartInSession(ctx, rec.SessionID, st)
		m.startPostSecretContinuation(rec, st, resObj)
		return st, nil
	}
	if action != "submit" {
		return SecretPromptState{}, fmt.Errorf("%w: unsupported action %q", ErrInvalidInput, payload.Action)
	}

	var storedPayload struct {
		HostDraft      *SecretPromptHostDraft      `json:"hostDraft,omitempty"`
		ConnectorDraft *SecretPromptConnectorDraft `json:"connectorDraft,omitempty"`
	}
	_ = json.Unmarshal([]byte(rec.PayloadJSON), &storedPayload)

	credMode := strings.ToLower(strings.TrimSpace(payload.CredMode))
	existingRef := strings.TrimSpace(payload.ExistingRef)
	secretVal := payload.Secret
	passphraseVal := strings.TrimSpace(payload.Passphrase)
	useExisting := credMode == "existing" || (existingRef != "" && strings.TrimSpace(secretVal) == "")

	var resObj map[string]any
	switch rec.Kind {
	case "host_create":
		draft := SecretPromptHostDraft{
			Port:        22,
			Username:    "root",
			Role:        "general",
			NetworkMode: "public_ip",
		}
		if storedPayload.HostDraft != nil {
			draft = *storedPayload.HostDraft
		}
		if payload.HostDraft != nil {
			d := payload.HostDraft
			if strings.TrimSpace(d.Name) != "" {
				draft.Name = strings.TrimSpace(d.Name)
			}
			if strings.TrimSpace(d.Host) != "" {
				draft.Host = strings.TrimSpace(d.Host)
			}
			if d.Port > 0 {
				draft.Port = d.Port
			}
			if strings.TrimSpace(d.Username) != "" {
				draft.Username = strings.TrimSpace(d.Username)
			}
			if strings.TrimSpace(d.Role) != "" {
				draft.Role = strings.TrimSpace(d.Role)
			}
			if d.Tags != nil {
				draft.Tags = append([]string(nil), d.Tags...)
			}
			if strings.TrimSpace(d.Provider) != "" {
				draft.Provider = strings.TrimSpace(d.Provider)
			}
			if strings.TrimSpace(d.Region) != "" {
				draft.Region = strings.TrimSpace(d.Region)
			}
			if strings.TrimSpace(d.ExpireDate) != "" {
				draft.ExpireDate = strings.TrimSpace(d.ExpireDate)
			}
			if d.MonthlyBwGB > 0 {
				draft.MonthlyBwGB = d.MonthlyBwGB
			}
			if strings.TrimSpace(d.NetworkMode) != "" {
				draft.NetworkMode = strings.TrimSpace(d.NetworkMode)
			}
			if strings.TrimSpace(d.PortRange) != "" {
				draft.PortRange = strings.TrimSpace(d.PortRange)
			}
			if strings.TrimSpace(d.InternalIP) != "" {
				draft.InternalIP = strings.TrimSpace(d.InternalIP)
			}
			if d.Notes != "" {
				draft.Notes = d.Notes
			}
		}
		if !useExisting && strings.TrimSpace(secretVal) == "" {
			return SecretPromptState{}, fmt.Errorf("%w: credential secret or existingRef is required", ErrInvalidInput)
		}
		createIn := CreateHostInput{
			Name:        draft.Name,
			Host:        draft.Host,
			Port:        draft.Port,
			Username:    draft.Username,
			Role:        draft.Role,
			Tags:        draft.Tags,
			Provider:    draft.Provider,
			Region:      draft.Region,
			ExpireDate:  draft.ExpireDate,
			MonthlyBwGB: draft.MonthlyBwGB,
			NetworkMode: draft.NetworkMode,
			PortRange:   draft.PortRange,
			InternalIP:  draft.InternalIP,
			Notes:       draft.Notes,
			SkipProbe:   false, // HostService.AddHost returns immediately and runs probe asynchronously!
		}
		if useExisting {
			createIn.CredRef = existingRef
		} else {
			createIn.Secret = secretVal
			createIn.Passphrase = passphraseVal
			if credMode == "ssh_private_key" || strings.Contains(secretVal, "-----BEGIN ") {
				createIn.AuthKind = vault.KindSSHPrivateKey
			} else {
				createIn.AuthKind = vault.KindSSHPassword
			}
		}
		created, cerr := m.caps.createHostDirect(ctx, createIn)
		createIn.Secret = ""
		createIn.Passphrase = ""
		if cerr != nil {
			return SecretPromptState{}, errors.New(m.scrubText(cerr.Error()))
		}
		resObj = map[string]any{
			"status":      "created",
			"hostId":      created.HostID,
			"name":        created.Name,
			"host":        created.Host,
			"port":        created.Port,
			"username":    created.Username,
			"credRef":     created.CredRef,
			"vaultRef":    created.CredRef,
			"vaultStored": true,
		}

	case "host_credential_update":
		if storedPayload.HostDraft == nil || strings.TrimSpace(storedPayload.HostDraft.HostID) == "" {
			return SecretPromptState{}, fmt.Errorf("%w: missing target hostId on secret prompt", ErrInvalidInput)
		}
		if !useExisting && strings.TrimSpace(secretVal) == "" {
			return SecretPromptState{}, fmt.Errorf("%w: new credential secret or existingRef is required", ErrInvalidInput)
		}
		updateIn := UpdateHostPortInput{
			ID: storedPayload.HostDraft.HostID,
		}
		if useExisting {
			updateIn.CredMode = "existing"
			updateIn.CredRef = existingRef
		} else {
			if credMode == "ssh_private_key" || strings.Contains(secretVal, "-----BEGIN ") {
				updateIn.CredMode = "ssh_private_key"
			} else {
				updateIn.CredMode = "ssh_password"
			}
			updateIn.Secret = secretVal
			updateIn.Passphrase = passphraseVal
		}
		updated, uerr := m.caps.updateHostDirect(ctx, updateIn)
		updateIn.Secret = ""
		updateIn.Passphrase = ""
		if uerr != nil {
			return SecretPromptState{}, errors.New(m.scrubText(uerr.Error()))
		}
		resObj = map[string]any{
			"status":      "updated",
			"hostId":      updated.HostID,
			"name":        updated.Name,
			"credRef":     updated.CredRef,
			"vaultRef":    updated.CredRef,
			"vaultStored": true,
		}

	case "connector_secret":
		if storedPayload.ConnectorDraft == nil || strings.TrimSpace(storedPayload.ConnectorDraft.ConnectorID) == "" {
			return SecretPromptState{}, fmt.Errorf("%w: missing connector draft on secret prompt", ErrInvalidInput)
		}
		draft := *storedPayload.ConnectorDraft
		var vaultRef string
		if useExisting {
			if existingRef == "" || !strings.HasPrefix(existingRef, "vault://connector/") {
				return SecretPromptState{}, fmt.Errorf("%w: existingRef must be a valid vault://connector/<id> handle", ErrInvalidInput)
			}
			if _, _, rerr := m.vault.Resolve(ctx, existingRef); rerr != nil {
				return SecretPromptState{}, fmt.Errorf("invalid vault ref %s: %w", existingRef, rerr)
			}
			vaultRef = existingRef
		} else {
			if strings.TrimSpace(secretVal) == "" {
				return SecretPromptState{}, fmt.Errorf("%w: connector API key / secret is required", ErrInvalidInput)
			}
			targetRef := "vault://connector/" + strings.ToLower(strings.TrimSpace(draft.ConnectorID))
			label := strings.TrimSpace(payload.Label)
			if label == "" {
				label = draft.Name + " API Key"
			}
			meta, serr := m.vault.StoreWithRef(ctx, targetRef, label, vault.KindConnectorSecret, "", vault.SecretPayload{
				Secret: secretVal,
			})
			secretVal = ""
			passphraseVal = ""
			if serr != nil {
				return SecretPromptState{}, errors.New(m.scrubText(serr.Error()))
			}
			vaultRef = meta.Ref
			m.emit("vault:updated", map[string]string{"credRef": vaultRef, "connectorId": draft.ConnectorID})
		}
		nextSettings, savedConn, _, uerr := m.cfg.UpsertConnectorWithRev(config.ConnectorConfig{
			ID:              draft.ConnectorID,
			Name:            draft.Name,
			BaseURL:         draft.BaseURL,
			AllowedHosts:    draft.AllowedHosts,
			AuthType:        draft.AuthType,
			AuthDescription: draft.AuthDescription,
			DefaultHeaders:  draft.DefaultHeaders,
			SecretRef:       vaultRef,
			SecretPaths:     draft.SecretPaths,
			Enabled:         true,
			Notes:           draft.Notes,
		})
		if uerr != nil {
			return SecretPromptState{}, errors.New(m.scrubText(uerr.Error()))
		}
		m.emit("settings:updated", nextSettings)
		resObj = map[string]any{
			"status":       "registered",
			"connectorId":  savedConn.ID,
			"name":         savedConn.Name,
			"baseUrl":      savedConn.BaseURL,
			"allowedHosts": savedConn.AllowedHosts,
			"secretRef":    savedConn.SecretRef,
			"vaultRef":     savedConn.SecretRef,
			"vaultStored":  true,
		}

	default:
		// Generic Vault secret capture: api_key | ssh_password | ssh_private_key | proxy_secret | generic_secret
		label := strings.TrimSpace(payload.Label)
		if label == "" {
			label = rec.Label
		}
		var vaultRef string
		if useExisting {
			if existingRef == "" {
				return SecretPromptState{}, fmt.Errorf("%w: existingRef is required", ErrInvalidInput)
			}
			if _, _, rerr := m.vault.Resolve(ctx, existingRef); rerr != nil {
				return SecretPromptState{}, fmt.Errorf("invalid vault ref %s: %w", existingRef, rerr)
			}
			vaultRef = existingRef
		} else {
			if strings.TrimSpace(secretVal) == "" {
				return SecretPromptState{}, fmt.Errorf("%w: secret value is required", ErrInvalidInput)
			}
			scope, kind := vaultScopeAndKindForPrompt(rec.Kind, credMode, secretVal)
			meta, serr := m.vault.Store(ctx, scope, label, kind, vault.SecretPayload{
				Secret:     secretVal,
				Passphrase: passphraseVal,
			})
			if serr != nil {
				return SecretPromptState{}, errors.New(m.scrubText(serr.Error()))
			}
			vaultRef = meta.Ref
			m.emit("vault:updated", map[string]string{"credRef": vaultRef})
		}
		resObj = map[string]any{
			"status":      "stored",
			"vaultRef":    vaultRef,
			"kind":        rec.Kind,
			"label":       label,
			"vaultStored": true,
		}
	}

	secretVal = ""
	passphraseVal = ""
	resJSON, _ := json.Marshal(m.scrubAny(resObj))
	rec, err = m.store.ResolveSecretPrompt(ctx, m.vault, rec.ID, "completed", string(resJSON))
	if err != nil {
		return SecretPromptState{}, err
	}
	if rec.RunID != "" {
		_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
	}
	st := secretPromptRecordToState(rec)
	m.emit("agent:secret_prompt", st)
	m.updateSecretPromptPartInSession(ctx, rec.SessionID, st)
	m.startPostSecretContinuation(rec, st, resObj)
	return st, nil
}

func vaultScopeAndKindForPrompt(promptKind, credMode, secretVal string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(promptKind)) {
	case "api_key":
		return vault.ScopeAPI, vault.KindAPIKey
	case "ssh_password":
		if strings.EqualFold(credMode, "ssh_private_key") || strings.Contains(secretVal, "-----BEGIN ") {
			return vault.ScopeSSH, vault.KindSSHPrivateKey
		}
		return vault.ScopeSSH, vault.KindSSHPassword
	case "ssh_private_key":
		return vault.ScopeSSH, vault.KindSSHPrivateKey
	case "proxy_secret":
		return vault.ScopeProxy, vault.KindProxySecret
	default:
		return vault.ScopeSecret, vault.KindGenericSecret
	}
}

func secretPromptRecordToState(r store.AgentSecretPromptRecord) SecretPromptState {
	st := SecretPromptState{
		RequestID:     r.ID,
		RunID:         r.RunID,
		SessionID:     r.SessionID,
		ToolCallID:    r.ToolCallID,
		ToolName:      r.ToolName,
		Kind:          r.Kind,
		Status:        r.Status,
		Label:         r.Label,
		Description:   r.Description,
		VaultPrefix:   r.VaultPrefix,
		AllowExisting: r.AllowExisting,
	}
	var rawPayload struct {
		HostDraft      *SecretPromptHostDraft      `json:"hostDraft,omitempty"`
		ConnectorDraft *SecretPromptConnectorDraft `json:"connectorDraft,omitempty"`
	}
	if json.Unmarshal([]byte(r.PayloadJSON), &rawPayload) == nil {
		if rawPayload.HostDraft != nil {
			st.HostDraft = rawPayload.HostDraft
		}
		if rawPayload.ConnectorDraft != nil {
			st.ConnectorDraft = rawPayload.ConnectorDraft
		}
	}
	var rawResult map[string]any
	if json.Unmarshal([]byte(r.ResultJSON), &rawResult) == nil && rawResult != nil {
		if v, ok := rawResult["vaultRef"].(string); ok && v != "" {
			st.VaultRef = v
		} else if v, ok := rawResult["credRef"].(string); ok && v != "" {
			st.VaultRef = v
		}
		if v, ok := rawResult["hostId"].(string); ok && v != "" {
			st.HostID = v
		}
		if v, ok := rawResult["error"].(string); ok && v != "" {
			st.Error = v
		}
	}
	return st
}

func (m *Manager) updateSecretPromptPartInSession(ctx context.Context, sessionID string, st SecretPromptState) {
	if strings.TrimSpace(sessionID) == "" || m.store == nil {
		return
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msg.PartsJSON), &parts); err != nil {
			continue
		}
		updated := false
		for j := range parts {
			if parts[j].Type == "secret-input-request" && parts[j].SecretPrompt != nil && parts[j].SecretPrompt.RequestID == st.RequestID {
				cp := st
				parts[j].SecretPrompt = &cp
				updated = true
			}
		}
		if updated {
			b, _ := json.Marshal(m.scrubAny(parts))
			msg.PartsJSON = string(b)
			_ = m.store.UpdateChatMessage(ctx, m.vault, msg)
			return
		}
	}
}

func (m *Manager) startPostSecretContinuation(rec store.AgentSecretPromptRecord, st SecretPromptState, outcomeObj map[string]any) {
	if strings.TrimSpace(rec.SessionID) == "" || strings.TrimSpace(rec.RunID) == "" {
		return
	}
	contID := "cont_sec_" + uuid.NewString()[:12]
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	timeout := m.continuationTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	ar := &activeRun{
		id:             contID,
		sessionID:      rec.SessionID,
		isContinuation: true,
		cancel:         cancel,
		done:           make(chan struct{}),
	}
	m.activeRuns[contID] = ar
	m.mu.Unlock()

	go m.executePostSecretContinuation(runCtx, ar, rec, st, outcomeObj)
}

func (m *Manager) executePostSecretContinuation(
	ctx context.Context,
	ar *activeRun,
	rec store.AgentSecretPromptRecord,
	st SecretPromptState,
	outcomeObj map[string]any,
) {
	defer func() {
		ar.cancel()
		m.mu.Lock()
		delete(m.activeRuns, ar.id)
		m.mu.Unlock()
		close(ar.done)
	}()

	start := time.Now()
	if m.isClosed() {
		return
	}

	cfg := m.cfg.Get()
	sessionID := rec.SessionID
	var providerID, modelID string
	var lastUserPrompt string
	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil {
		providerID = sess.ProviderID
		modelID = sess.ModelID
	}
	if msgs, err := m.store.ListChatMessages(ctx, sessionID, false); err == nil {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" && strings.TrimSpace(msgs[i].PlainText) != "" {
				lastUserPrompt = msgs[i].PlainText
				break
			}
		}
	}

	replyLocale := "en-US"
	if m.i18nEng != nil {
		replyLocale = m.i18nEng.ResolveAgentReplyLocale(cfg.Agent.ReplyLanguage, cfg.UI.Locale, lastUserPrompt)
	}

	assistantMsg, err := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID:  sessionID,
		Role:       "assistant",
		PartsJSON:  "[]",
		PlainText:  "",
		ProviderID: providerID,
		ModelID:    modelID,
	})
	if err != nil {
		return
	}

	m.emit("agent:stream", StreamEvent{
		SessionID: sessionID,
		RunID:     ar.id,
		MessageID: assistantMsg.ID,
		EventType: "start",
	})

	llmMsgs := m.buildLLMMessages(ctx, sessionID, replyLocale, nil)
	toolCallID := strings.TrimSpace(rec.ToolCallID)
	if toolCallID == "" {
		toolCallID = "sec_" + st.RequestID
	}
	toolName := strings.TrimSpace(rec.ToolName)
	if toolName == "" {
		switch rec.Kind {
		case "host_create":
			toolName = "vps_create_host"
		case "host_credential_update":
			toolName = "vps_rotate_credential"
		case "connector_secret":
			toolName = "connector_register"
		default:
			toolName = "vault_request_secret"
		}
	}
	toolArgs := m.scrubText(strings.TrimSpace(rec.PayloadJSON))
	if toolArgs == "" {
		toolArgs = "{}"
	}
	outcomeBytes, _ := json.Marshal(m.scrubAny(outcomeObj))

	llmMsgs = append(llmMsgs,
		LLMMessage{
			Role: "assistant",
			ToolCalls: []LLMToolCall{{
				ID:        toolCallID,
				Name:      toolName,
				Arguments: toolArgs,
			}},
		},
		LLMMessage{
			Role:       "tool",
			ToolCallID: toolCallID,
			Content:    m.scrubText(string(outcomeBytes)),
		},
	)

	var textAccum strings.Builder
	var parts []UIMessagePart
	var textPartIdx = -1
	finalProvider, finalModel := providerID, modelID

	turnRes, llmErr := m.llm.StreamWithFailover(
		ctx,
		cfg,
		providerID,
		modelID,
		"chat",
		llmMsgs,
		nil,
		func(kind, delta string) {
			if kind != "text" || delta == "" {
				return
			}
			cleanDelta := m.scrubText(delta)
			textAccum.WriteString(cleanDelta)
			if textPartIdx < 0 {
				parts = append(parts, UIMessagePart{Type: "text", Text: cleanDelta})
				textPartIdx = len(parts) - 1
			} else {
				parts[textPartIdx].Text += cleanDelta
			}
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &UIMessagePart{Type: "text", Text: cleanDelta},
			})
		},
		nil,
	)
	if turnRes.ProviderID != "" {
		finalProvider = turnRes.ProviderID
		finalModel = turnRes.ModelID
	}

	if m.isClosed() {
		if strings.TrimSpace(textAccum.String()) == "" {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = m.store.DeleteChatMessage(cleanCtx, assistantMsg.ID)
			cleanCancel()
		}
		return
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer persistCancel()
		if strings.TrimSpace(textAccum.String()) == "" {
			_ = m.store.DeleteChatMessage(persistCtx, assistantMsg.ID)
		} else {
			b, _ := json.Marshal(m.scrubAny(parts))
			assistantMsg.PartsJSON = string(b)
			assistantMsg.PlainText = m.scrubText(textAccum.String())
			assistantMsg.ProviderID = finalProvider
			assistantMsg.ModelID = finalModel
			assistantMsg.LatencyMs = time.Since(start).Milliseconds()
			_ = m.store.UpdateChatMessage(persistCtx, m.vault, assistantMsg)
		}
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "aborted",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  time.Since(start).Milliseconds(),
		})
		return
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) || llmErr != nil || strings.TrimSpace(textAccum.String()) == "" {
		fallback := m.buildPostSecretFallbackSummary(replyLocale, st)
		textAccum.Reset()
		textAccum.WriteString(fallback)
		parts = []UIMessagePart{{Type: "text", Text: fallback}}
		m.emit("agent:stream", StreamEvent{
			SessionID: sessionID,
			RunID:     ar.id,
			MessageID: assistantMsg.ID,
			EventType: "part",
			Part:      &UIMessagePart{Type: "text", Text: fallback},
		})
	}

	persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer persistCancel()
	b, _ := json.Marshal(m.scrubAny(parts))
	assistantMsg.PartsJSON = string(b)
	assistantMsg.PlainText = m.scrubText(textAccum.String())
	assistantMsg.ProviderID = finalProvider
	assistantMsg.ModelID = finalModel
	assistantMsg.LatencyMs = time.Since(start).Milliseconds()
	_ = m.store.UpdateChatMessage(persistCtx, m.vault, assistantMsg)

	m.emit("agent:stream", StreamEvent{
		SessionID:  sessionID,
		RunID:      ar.id,
		MessageID:  assistantMsg.ID,
		EventType:  "finish",
		ProviderID: finalProvider,
		ModelID:    finalModel,
		LatencyMs:  assistantMsg.LatencyMs,
	})
}

func (m *Manager) buildPostSecretFallbackSummary(replyLocale string, st SecretPromptState) string {
	isZh := strings.HasPrefix(strings.ToLower(strings.TrimSpace(replyLocale)), "zh")
	if st.Status == "cancelled" {
		if isZh {
			return "已取消本地凭据录入，未写入任何敏感信息。"
		}
		return "Credential input was cancelled; no secrets were stored."
	}
	switch st.Kind {
	case "host_create":
		if isZh {
			return fmt.Sprintf("主机已创建，凭据已本地加密存入凭据保险箱（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("Host created and credential encrypted into Vault (%s).", st.VaultRef)
	case "host_credential_update":
		if isZh {
			return fmt.Sprintf("主机 SSH 凭据已更新并加密存入凭据保险箱（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("Host SSH credential rotated and stored in Vault (%s).", st.VaultRef)
	case "connector_secret":
		if isZh {
			return fmt.Sprintf("外部 API 连接器已注册并绑定本地保险箱密钥（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("External API connector registered and bound to Vault (%s).", st.VaultRef)
	default:
		if isZh {
			return fmt.Sprintf("敏感凭据已本地加密存入凭据保险箱（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("Secret encrypted into Vault (%s).", st.VaultRef)
	}
}

// --- Sessions ---

func (m *Manager) CreateSession(ctx context.Context, in CreateSessionInput) (SessionDTO, error) {
	rec, err := m.store.CreateChatSession(ctx, m.vault, store.ChatSessionRecord{
		Title:          in.Title,
		Category:       in.Category,
		Unread:         in.Unread,
		HostIDsJSON:    store.MarshalStringListJSON(in.HostIDs),
		WorkflowID:     in.WorkflowID,
		WorkflowRunID:  in.WorkflowRunID,
		WorkflowNodeID: in.WorkflowNodeID,
		ProviderID:     in.ProviderID,
		ModelID:        in.ModelID,
	})
	if err != nil {
		return SessionDTO{}, err
	}
	dto := sessionRecordToDTO(rec)
	m.emit("agent:session", map[string]any{"action": "created", "session": dto})
	return dto, nil
}

func (m *Manager) ListSessions(ctx context.Context, filter SessionFilter) ([]SessionDTO, error) {
	rows, err := m.store.ListChatSessions(ctx, store.ChatSessionFilter{
		Category:        filter.Category,
		Query:           filter.Query,
		IncludeArchived: filter.IncludeArchived,
		OnlyArchived:    filter.OnlyArchived,
		Limit:           filter.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]SessionDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, sessionRecordToDTO(r))
	}
	return out, nil
}

func (m *Manager) GetSession(ctx context.Context, sessionID string) (SessionDetail, error) {
	rec, err := m.store.GetChatSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, false)
	if err != nil {
		return SessionDetail{}, err
	}
	dtoMsgs := make([]MessageDTO, 0, len(msgs))
	for _, msg := range msgs {
		dtoMsgs = append(dtoMsgs, messageRecordToDTO(msg))
	}
	return SessionDetail{
		Session:  sessionRecordToDTO(rec),
		Messages: dtoMsgs,
	}, nil
}

const maxSessionTitleRunes = 80

func sanitizeSessionTitle(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	runes := []rune(clean)
	if len(runes) > maxSessionTitleRunes {
		clean = strings.TrimSpace(string(runes[:maxSessionTitleRunes]))
	}
	return clean
}

func (m *Manager) RenameSession(ctx context.Context, sessionID, title string) (SessionDTO, error) {
	return m.renameSessionWithSource(ctx, sessionID, title, "user")
}

func (m *Manager) renameSessionWithSource(ctx context.Context, sessionID, title, source string) (SessionDTO, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return SessionDTO{}, fmt.Errorf("%w: sessionId cannot be empty", ErrInvalidInput)
	}
	cleanTitle := sanitizeSessionTitle(m.scrubText(title))
	if cleanTitle == "" {
		return SessionDTO{}, fmt.Errorf("%w: session title cannot be empty", ErrInvalidInput)
	}
	if source != "agent" {
		source = "user"
	}
	rec, err := m.store.UpdateChatSessionMeta(ctx, m.vault, sid, store.UpdateChatSessionMetaInput{
		Title: &cleanTitle,
	})
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDTO{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sid)
		}
		return SessionDTO{}, err
	}
	dto := sessionRecordToDTO(rec)
	m.emit("agent:session_updated", SessionUpdatedEvent{
		SessionID: dto.ID,
		Title:     dto.Title,
		UpdatedAt: dto.UpdatedAt,
		Source:    source,
	})
	m.emit("agent:session", map[string]any{"action": "updated", "session": dto})
	return dto, nil
}

func (m *Manager) UpdateSession(ctx context.Context, in UpdateSessionInput) (SessionDTO, error) {
	var sanitizedTitle *string
	if in.Title != nil {
		clean := sanitizeSessionTitle(m.scrubText(*in.Title))
		if clean != "" {
			sanitizedTitle = &clean
		}
	}
	rec, err := m.store.UpdateChatSessionMeta(ctx, m.vault, in.SessionID, store.UpdateChatSessionMetaInput{
		Title:    sanitizedTitle,
		Pinned:   in.Pinned,
		Archived: in.Archived,
		Unread:   in.Unread,
	})
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDTO{}, fmt.Errorf("%w: %s", ErrSessionNotFound, in.SessionID)
		}
		return SessionDTO{}, err
	}
	dto := sessionRecordToDTO(rec)
	if sanitizedTitle != nil {
		m.emit("agent:session_updated", SessionUpdatedEvent{
			SessionID: dto.ID,
			Title:     dto.Title,
			UpdatedAt: dto.UpdatedAt,
			Source:    "user",
		})
	}
	m.emit("agent:session", map[string]any{"action": "updated", "session": dto})
	return dto, nil
}

func (m *Manager) DeleteSession(ctx context.Context, sessionID string) error {
	if err := m.store.DeleteChatSession(ctx, sessionID); err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return err
	}
	m.emit("agent:session", map[string]any{"action": "deleted", "sessionId": sessionID})
	return nil
}

func (m *Manager) ForkSession(ctx context.Context, sessionID, messageID, newTitle string) (SessionDetail, error) {
	rec, err := m.store.ForkChatSession(ctx, m.vault, sessionID, messageID, newTitle)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	m.emit("agent:session", map[string]any{"action": "forked", "session": sessionRecordToDTO(rec)})
	return m.GetSession(ctx, rec.ID)
}

func (m *Manager) CompactSession(ctx context.Context, sessionID string) (SessionDetail, error) {
	msgs, err := m.store.ListChatMessages(ctx, sessionID, false)
	if err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	var lines []string
	for _, msg := range msgs {
		if msg.PlainText != "" {
			snippet := truncateRunes(msg.PlainText, 160)
			lines = append(lines, fmt.Sprintf("[%s] %s", msg.Role, snippet))
		}
	}
	summary := truncateRunes("Compacted conversation context:\n"+strings.Join(lines, "\n"), 1200)
	if _, err := m.store.CompactChatSession(ctx, m.vault, sessionID, summary, 4); err != nil {
		if errors.Is(err, store.ErrSessionNotFound) {
			return SessionDetail{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		return SessionDetail{}, err
	}
	m.emit("agent:session", map[string]any{"action": "compacted", "sessionId": sessionID})
	return m.GetSession(ctx, sessionID)
}

func (m *Manager) ExportSession(ctx context.Context, sessionID, format string) (ExportResult, error) {
	detail, err := m.GetSession(ctx, sessionID)
	if err != nil {
		return ExportResult{}, err
	}
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		f = "md"
	}

	if f == "json" {
		scrubbedDetail := m.scrubAny(detail)
		b, err := json.MarshalIndent(scrubbedDetail, "", "  ")
		if err != nil {
			return ExportResult{}, err
		}
		return ExportResult{
			SessionID: sessionID,
			Format:    "json",
			Filename:  fmt.Sprintf("routehelm-session-%s.json", sessionID),
			Content:   m.scrubText(string(b)) + "\n",
		}, nil
	}

	var md strings.Builder
	fmt.Fprintf(&md, "# %s\n\n", detail.Session.Title)
	fmt.Fprintf(&md, "- Session ID: `%s`\n", detail.Session.ID)
	fmt.Fprintf(&md, "- Category: `%s`\n", detail.Session.Category)
	fmt.Fprintf(&md, "- Created: `%s`\n\n", detail.Session.CreatedAt)
	for _, msg := range detail.Messages {
		fmt.Fprintf(&md, "## %s (%s)\n\n", strings.ToUpper(msg.Role), msg.CreatedAt)
		if len(msg.ContextRefs) > 0 {
			for _, ref := range msg.ContextRefs {
				fmt.Fprintf(&md, "- Context: `@%s`\n", m.scrubText(ref.Label))
			}
			md.WriteString("\n")
		}
		for _, part := range msg.Parts {
			switch part.Type {
			case "text":
				md.WriteString(m.scrubText(part.Text) + "\n\n")
			case "tool-call":
				argsJSON, _ := json.Marshal(m.scrubAny(part.Args))
				fmt.Fprintf(&md, "- Tool Call: `%s(%s)`\n", part.ToolName, m.scrubText(string(argsJSON)))
			case "tool-result":
				resJSON, _ := json.Marshal(m.scrubAny(part.Result))
				fmt.Fprintf(&md, "- Tool Result: `%s`\n\n", m.scrubText(string(resJSON)))
			case "approval-request":
				fmt.Fprintf(&md, "- HITL Approval (%s): `%s` [%s]\n\n", part.ApprovalKind, m.scrubText(part.Summary), part.ApprovalStatus)
			}
		}
	}
	return ExportResult{
		SessionID: sessionID,
		Format:    "md",
		Filename:  fmt.Sprintf("routehelm-session-%s.md", sessionID),
		Content:   m.scrubText(md.String()),
	}, nil
}

func (m *Manager) MarkSessionRead(ctx context.Context, sessionID string) error {
	return m.store.MarkSessionRead(ctx, sessionID)
}

func (m *Manager) UnreadCronCount(ctx context.Context) int {
	n, err := m.store.CountUnreadCronReports(ctx)
	if err != nil {
		return 0
	}
	return n
}

// --- Chat & Runs ---

func (m *Manager) SendMessage(ctx context.Context, in SendMessageInput) (SendMessageAck, error) {
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return SendMessageAck{}, fmt.Errorf("%w: prompt cannot be empty", ErrInvalidInput)
	}

	hostIDs := append([]string(nil), in.HostIDs...)
	for _, ref := range in.ContextRefs {
		if ref.HostID != "" {
			hostIDs = append(hostIDs, ref.HostID)
		}
	}
	hostIDs = uniqueStrings(hostIDs)

	category := in.Category
	if category == "" {
		if len(hostIDs) > 1 {
			category = store.CategoryMultihost
		} else {
			category = store.CategoryManual
		}
	}

	cleanPrompt := m.scrubText(prompt)
	persistPrompt := redactRawHostText(m.vault, cleanPrompt)
	cleanRefs := m.scrubContextRefs(in.ContextRefs)

	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" {
		title := truncateRunes(persistPrompt, 42)
		sess, err := m.CreateSession(ctx, CreateSessionInput{
			Title:      title,
			Category:   category,
			HostIDs:    hostIDs,
			ProviderID: in.ProviderID,
			ModelID:    in.ModelID,
			Unread:     store.NormalizeSessionCategory(category) == store.CategoryCronReport,
		})
		if err != nil {
			return SendMessageAck{}, err
		}
		sessionID = sess.ID
	} else {
		if _, err := m.store.GetChatSession(ctx, sessionID); err != nil {
			return SendMessageAck{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
	}

	var userMsgID string
	var retryAssistant *store.ChatMessageRecord
	if retryID := strings.TrimSpace(in.RetryFromMessageID); retryID != "" {
		existingMsgs, lerr := m.store.ListChatMessages(ctx, sessionID, false)
		if lerr == nil {
			for i := range existingMsgs {
				if existingMsgs[i].ID == retryID && existingMsgs[i].Role == "assistant" {
					cp := existingMsgs[i]
					cp.PartsJSON = "[]"
					cp.PlainText = ""
					cp.ProviderID = in.ProviderID
					cp.ModelID = in.ModelID
					cp.LatencyMs = 0
					if uerr := m.store.UpdateChatMessage(ctx, m.vault, cp); uerr == nil {
						retryAssistant = &cp
						for j := i - 1; j >= 0; j-- {
							if existingMsgs[j].Role == "user" {
								userMsgID = existingMsgs[j].ID
								break
							}
						}
					}
					break
				}
			}
		}
	}

	if retryAssistant == nil {
		userParts := []UIMessagePart{{Type: "text", Text: persistPrompt}}
		userPartsJSON, _ := json.Marshal(m.scrubAny(userParts))
		refsJSON, _ := json.Marshal(cleanRefs)

		userMsg, err := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
			SessionID:       sessionID,
			Role:            "user",
			PartsJSON:       string(userPartsJSON),
			PlainText:       persistPrompt,
			ContextRefsJSON: string(refsJSON),
			ProviderID:      in.ProviderID,
			ModelID:         in.ModelID,
		})
		if err != nil {
			return SendMessageAck{}, err
		}
		userMsgID = userMsg.ID
	}

	runID := "run_" + uuid.NewString()[:12]
	_, _ = m.store.CreateAgentRun(ctx, m.vault, store.AgentRunRecord{
		ID:            runID,
		SessionID:     sessionID,
		TriggerSource: category,
		Status:        "running",
		ProviderID:    in.ProviderID,
		ModelID:       in.ModelID,
		HostIDsJSON:   store.MarshalStringListJSON(hostIDs),
	})

	runCtx, cancel := context.WithCancel(context.Background())
	ar := &activeRun{
		id:        runID,
		sessionID: sessionID,
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	m.mu.Lock()
	m.activeRuns[runID] = ar
	m.mu.Unlock()

	cleanInput := in
	cleanInput.Prompt = cleanPrompt
	cleanInput.ContextRefs = cleanRefs
	go m.executeRun(runCtx, ar, sessionID, userMsgID, hostIDs, cleanInput, retryAssistant)

	return SendMessageAck{
		SessionID: sessionID,
		RunID:     runID,
		MessageID: userMsgID,
	}, nil
}

func (m *Manager) WaitRun(ctx context.Context, runID string) error {
	m.mu.Lock()
	ar := m.activeRuns[runID]
	m.mu.Unlock()
	if ar == nil {
		return nil
	}
	select {
	case <-ar.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) StopRun(runID string) error {
	m.mu.Lock()
	ar := m.activeRuns[strings.TrimSpace(runID)]
	m.mu.Unlock()
	if ar == nil {
		return fmt.Errorf("%w: %s", ErrRunNotFound, runID)
	}
	ar.cancel()
	<-ar.done
	return nil
}

func (m *Manager) executeRun(ctx context.Context, ar *activeRun, sessionID, userMsgID string, hostIDs []string, in SendMessageInput, existingAssistant *store.ChatMessageRecord) {
	defer func() {
		m.mu.Lock()
		delete(m.activeRuns, ar.id)
		m.mu.Unlock()
		close(ar.done)
	}()

	start := time.Now()
	cfg := m.cfg.Get()
	scenario := in.Scenario
	if scenario == "" && store.NormalizeSessionCategory(in.Category) == store.CategoryCronReport {
		scenario = "patrol"
	}

	replyLocale := "en-US"
	if m.i18nEng != nil {
		replyLocale = m.i18nEng.ResolveAgentReplyLocale(cfg.Agent.ReplyLanguage, cfg.UI.Locale, in.Prompt)
	}

	var assistantMsg store.ChatMessageRecord
	if existingAssistant != nil {
		assistantMsg = *existingAssistant
	} else {
		var err error
		assistantMsg, err = m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
			SessionID:  sessionID,
			Role:       "assistant",
			PartsJSON:  "[]",
			PlainText:  "",
			ProviderID: in.ProviderID,
			ModelID:    in.ModelID,
		})
		if err != nil {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", err.Error())
			return
		}
	}

	m.emit("agent:stream", StreamEvent{
		SessionID: sessionID,
		RunID:     ar.id,
		MessageID: assistantMsg.ID,
		EventType: "start",
	})

	llmMsgs := m.buildLLMMessages(ctx, sessionID, replyLocale, in.ContextRefs)
	if in.Prompt != "" && len(llmMsgs) > 0 && llmMsgs[len(llmMsgs)-1].Role == "user" && !strings.Contains(llmMsgs[len(llmMsgs)-1].Content, in.Prompt) {
		// Preserve current-turn raw host paste in memory only (already redacted on disk in SQLite)
		// so the LLM can pass credentials to vps_create_host for direct Vault encryption.
		curText := m.scrubText(in.Prompt)
		if idx := strings.Index(llmMsgs[len(llmMsgs)-1].Content, "\nAttached context references:\n"); idx >= 0 {
			llmMsgs[len(llmMsgs)-1].Content = curText + llmMsgs[len(llmMsgs)-1].Content[idx:]
		} else {
			llmMsgs[len(llmMsgs)-1].Content = curText
		}
	}
	var parts []UIMessagePart
	var textAccum strings.Builder

	persistParts := func(providerID, modelID string) {
		b, _ := json.Marshal(m.scrubAny(parts))
		assistantMsg.PartsJSON = string(b)
		assistantMsg.PlainText = m.scrubText(textAccum.String())
		assistantMsg.ProviderID = providerID
		assistantMsg.ModelID = modelID
		assistantMsg.LatencyMs = time.Since(start).Milliseconds()
		_ = m.store.UpdateChatMessage(context.Background(), m.vault, assistantMsg)
	}

	var finalProvider, finalModel string
	var runErr error

	const maxToolRounds = 6
	for round := 0; round < maxToolRounds; round++ {
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		// Refresh settings & advertised tools before every turn (live capability revocation!)
		curCfg := m.cfg.Get()
		tools := m.caps.ToolDefinitions(curCfg)

		var reasoningPartIdx = -1
		var textPartIdx = -1
		turnRes, err := m.llm.StreamWithFailover(
			ctx,
			curCfg,
			in.ProviderID,
			in.ModelID,
			scenario,
			llmMsgs,
			tools,
			func(kind, delta string) {
				if kind == "reasoning" {
					if reasoningPartIdx < 0 {
						parts = append(parts, UIMessagePart{Type: "reasoning", Text: delta})
						reasoningPartIdx = len(parts) - 1
					} else {
						parts[reasoningPartIdx].Text += delta
					}
					m.emit("agent:stream", StreamEvent{
						SessionID: sessionID,
						RunID:     ar.id,
						MessageID: assistantMsg.ID,
						EventType: "part",
						Part:      &UIMessagePart{Type: "reasoning", Text: delta},
					})
				} else if kind == "text" {
					textAccum.WriteString(delta)
					if textPartIdx < 0 {
						parts = append(parts, UIMessagePart{Type: "text", Text: delta})
						textPartIdx = len(parts) - 1
					} else {
						parts[textPartIdx].Text += delta
					}
					m.emit("agent:stream", StreamEvent{
						SessionID: sessionID,
						RunID:     ar.id,
						MessageID: assistantMsg.ID,
						EventType: "part",
						Part:      &UIMessagePart{Type: "text", Text: delta},
					})
				}
			},
			func(fromP, toP, reason string) {
				m.logEvent("warn", "agent.failover", fmt.Sprintf("Provider %s failed (%s); failing over to %s", fromP, reason, toP), nil)
			},
		)

		if turnRes.ProviderID != "" {
			finalProvider = turnRes.ProviderID
			finalModel = turnRes.ModelID
		}
		if err != nil {
			runErr = err
			break
		}

		if len(turnRes.ToolCalls) == 0 {
			break
		}

		sanitizedToolCalls := make([]LLMToolCall, len(turnRes.ToolCalls))
		for i, tc := range turnRes.ToolCalls {
			stc := tc
			var rawArgs map[string]any
			if json.Unmarshal([]byte(tc.Arguments), &rawArgs) == nil && rawArgs != nil {
				cleanArgs := sanitizeToolCallArgs(m.vault, tc.Name, rawArgs)
				if b, err := json.Marshal(cleanArgs); err == nil {
					stc.Arguments = string(b)
				}
			} else {
				stc.Arguments = m.scrubText(tc.Arguments)
			}
			sanitizedToolCalls[i] = stc
		}

		llmMsgs = append(llmMsgs, LLMMessage{
			Role:      "assistant",
			Content:   turnRes.Text,
			ToolCalls: sanitizedToolCalls,
		})

		pausedForHITL := false
		pausedForSecret := false
		for _, tc := range turnRes.ToolCalls {
			var argsMap map[string]any
			_ = json.Unmarshal([]byte(tc.Arguments), &argsMap)
			argsMap = sanitizeToolCallArgs(m.vault, tc.Name, argsMap)

			callPart := UIMessagePart{
				Type:       "tool-call",
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Args:       argsMap,
				Status:     "running",
			}
			parts = append(parts, callPart)
			callIdx := len(parts) - 1
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &callPart,
			})

			outcome, toolErr := m.caps.ExecuteTool(ctx, sessionID, ar.id, hostIDs, tc)
			parts[callIdx].DurationMs = outcome.DurationMs
			parts[callIdx].ReadOnly = outcome.ReadOnly

			if canonicalToolName(tc.Name) == "vps_create_host" && toolErr == nil {
				parts[callIdx].Args = sanitizeToolCallArgs(m.vault, tc.Name, parts[callIdx].Args)
				m.scrubSessionStoredCredentials(ctx, sessionID, userMsgID)
				for mi := range llmMsgs {
					llmMsgs[mi].Content = m.scrubText(llmMsgs[mi].Content)
					for ti := range llmMsgs[mi].ToolCalls {
						llmMsgs[mi].ToolCalls[ti].Arguments = m.scrubText(llmMsgs[mi].ToolCalls[ti].Arguments)
					}
				}
			}

			var resPayload any
			if toolErr != nil {
				parts[callIdx].Status = "error"
				resPayload = map[string]any{"error": m.scrubText(toolErr.Error())}
			} else {
				parts[callIdx].Status = "ok"
				resPayload = outcome.Result
			}

			resPart := UIMessagePart{
				Type:       "tool-result",
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Result:     resPayload,
				DurationMs: outcome.DurationMs,
				ReadOnly:   outcome.ReadOnly,
			}
			parts = append(parts, resPart)
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &resPart,
			})

			if outcome.ApprovalPart != nil && outcome.PendingHITL != nil {
				parts = append(parts, *outcome.ApprovalPart)
				m.emit("agent:stream", StreamEvent{
					SessionID: sessionID,
					RunID:     ar.id,
					MessageID: assistantMsg.ID,
					EventType: "part",
					Part:      outcome.ApprovalPart,
				})
				m.emit("agent:hitl", *outcome.PendingHITL)
				pausedForHITL = true
			}

			if outcome.SecretPart != nil && outcome.PendingSecret != nil {
				parts = append(parts, *outcome.SecretPart)
				m.emit("agent:stream", StreamEvent{
					SessionID: sessionID,
					RunID:     ar.id,
					MessageID: assistantMsg.ID,
					EventType: "part",
					Part:      outcome.SecretPart,
				})
				m.emit("agent:secret_prompt", *outcome.PendingSecret)
				pausedForSecret = true
			}

			resBytes, _ := json.Marshal(m.scrubAny(resPayload))
			llmMsgs = append(llmMsgs, LLMMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    m.scrubText(string(resBytes)),
			})
		}

		persistParts(finalProvider, finalModel)
		if pausedForHITL {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "waiting_hitl", "")
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "finish",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
			})
			return
		}
		if pausedForSecret {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "awaiting_secret_input", "")
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "finish",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
			})
			return
		}
	}

	persistParts(finalProvider, finalModel)

	if runErr != nil {
		if errors.Is(runErr, context.Canceled) {
			_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "aborted", "")
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				MessageID:  assistantMsg.ID,
				EventType:  "aborted",
				ProviderID: finalProvider,
				ModelID:    finalModel,
				LatencyMs:  time.Since(start).Milliseconds(),
			})
			return
		}
		cleanErr := m.scrubText(runErr.Error())
		_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "failed", cleanErr)
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "error",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  time.Since(start).Milliseconds(),
			Error:      cleanErr,
		})
		return
	}

	_ = m.store.UpdateAgentRunStatus(context.Background(), m.vault, ar.id, "completed", "")
	m.emit("agent:stream", StreamEvent{
		SessionID:  sessionID,
		RunID:      ar.id,
		MessageID:  assistantMsg.ID,
		EventType:  "finish",
		ProviderID: finalProvider,
		ModelID:    finalModel,
		LatencyMs:  time.Since(start).Milliseconds(),
	})
}

func (m *Manager) buildLLMMessages(ctx context.Context, sessionID, replyLocale string, refs []ContextRef) []LLMMessage {
	var sys strings.Builder
	sys.WriteString("You are RouteHelm v1 Operations Agent. Follow zero-trust security: never print or request plaintext secrets in chat; rely on read-only tools for diagnostics, HITL approvals for mutating commands, and blocking inline Vault input cards whenever sensitive credentials are needed. ")
	sys.WriteString("Host & Vault tools: (1) When adding a new VPS host via vps_create_host, prefer omitting secret so RouteHelm pauses the turn and renders an inline local Vault credential card directly inside chat; if the user already pasted a password/key or provider snippet, pass secret and/or rawText so RouteHelm encrypts it directly into Vault without echoing plaintext; if an external connector returned an intercepted password handle vault://ephemeral/<uuid>, pass credRef=\"vault://ephemeral/<uuid>\" directly to vps_create_host so Go promotes it into permanent vault://ssh/<id> with zero plaintext exposure. (2) Use vps_update_host to edit existing host metadata and vps_rotate_credential (or vps_update_host with rotateCredential=true) to open the inline Vault card for rotating a host's SSH password/key. (3) Use vault_request_secret(kind, label, description) whenever you need ANY other sensitive secret (API key, proxy secret, SSH password/key, generic token) so the user enters it locally into Vault and you receive only an opaque vault:// handle. ")
	sys.WriteString("External API Connector tools (when apiConnectors capability is manually enabled): (1) Use doc_fetch(url, query, offset, limit) to read Swagger/OpenAPI YAML/JSON or HTML API docs without overflowing context. (2) Use connector_register(name, baseUrl, allowedHosts, authType, authDescription, secretPaths) to propose a domain-locked connector — HITL approves allowedHosts and then captures the API key via an inline Vault card (vault://connector/<id>). (3) Use connector_http_call(connectorId, method, path, query, headers, body) with {{vault://connector/<id>}} placeholders for Go-side auth injection; GET/HEAD/OPTIONS auto-run while POST/PUT/PATCH/DELETE require HITL approval; sensitive response fields are intercepted automatically into vault://ephemeral/<uuid>. Never attempt to bypass CAPTCHA/Turnstile challenges — relay them verbatim to the user. (4) Use connector_save_skill(slug, title, description, content) to save a reusable provider playbook to ~/.routehelm/skills/<slug>/SKILL.md (HITL required, zero plaintext secrets). ")
	sys.WriteString("You may also call session_rename(title) whenever the user asks to rename the conversation, and once proactively when a generic/default title (e.g. \"hi\", \"你好\", \"新对话\") becomes clear from the user's real topic — do not spam renames on every turn. Reply locale: ")
	sys.WriteString(replyLocale)
	sys.WriteString(".\n")
	skills := m.reloadSkills()
	if len(skills) > 0 {
		sys.WriteString("Operational SOP constraints loaded from skills:\n")
		for _, sk := range skills {
			fmt.Fprintf(&sys, "- %s: %s\n", sk.ID, sk.Description)
		}
	}

	out := []LLMMessage{{Role: "system", Content: sys.String()}}

	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil && sess.CompactedSummary != "" {
		out = append(out, LLMMessage{
			Role:    "system",
			Content: "Compacted earlier session summary:\n" + m.scrubText(sess.CompactedSummary),
		})
	}

	msgs, err := m.store.ListChatMessages(ctx, sessionID, false)
	if err == nil {
		for _, msg := range msgs {
			if msg.Role != "user" && msg.Role != "assistant" {
				continue
			}
			txt := m.scrubText(msg.PlainText)
			if txt == "" {
				continue
			}
			out = append(out, LLMMessage{Role: msg.Role, Content: txt})
		}
	}

	if len(refs) > 0 && len(out) > 0 {
		var ctxNote strings.Builder
		ctxNote.WriteString("\nAttached context references:\n")
		for _, ref := range refs {
			fmt.Fprintf(&ctxNote, "- [%s] %s", ref.Type, ref.Label)
			if ref.Path != "" {
				fmt.Fprintf(&ctxNote, " (path: %s)", ref.Path)
			}
			if ref.Excerpt != "" {
				fmt.Fprintf(&ctxNote, "\n```\n%s\n```", m.scrubText(ref.Excerpt))
			}
			ctxNote.WriteByte('\n')
		}
		lastIdx := len(out) - 1
		if out[lastIdx].Role == "user" {
			out[lastIdx].Content += ctxNote.String()
		}
	}
	return out
}

// --- HITL Approval / Rejection ---

func (m *Manager) ApproveHITL(ctx context.Context, approvalID, editedCommand, mode, failPolicy string) (HITLState, error) {
	rec, err := m.store.GetHITLRequest(ctx, approvalID)
	if err != nil {
		return HITLState{}, fmt.Errorf("%w: %s", ErrApprovalNotFound, approvalID)
	}
	if rec.Status == "rejected" || rec.Status == "completed" {
		return hitlRecordToState(rec), nil
	}

	switch rec.Kind {
	case "settings_patch":
		var payload struct {
			PatchToken string                   `json:"patchToken"`
			DiffCard   *config.HITLApprovalCard `json:"diffCard"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		tok := strings.TrimSpace(payload.PatchToken)
		if tok == "" && payload.DiffCard != nil && !strings.HasPrefix(payload.DiffCard.Token, "[REDACTED") {
			tok = strings.TrimSpace(payload.DiffCard.Token)
		}
		if tok == "" {
			return HITLState{}, fmt.Errorf("%w: missing settings diff card token", ErrInvalidInput)
		}
		next, err := m.cfg.ApprovePatch(tok)
		if err != nil {
			return HITLState{}, err
		}
		resJSON, _ := json.Marshal(map[string]any{"applied": true})
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		m.emit("settings:updated", next)
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		m.startPostHITLContinuation(rec, st, true, "")
		return st, nil

	case "sftp_transfer":
		var payload struct {
			HostIDs    []string `json:"hostIds"`
			RemotePath string   `json:"remotePath"`
			Content    string   `json:"content"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		if len(payload.HostIDs) == 0 {
			return HITLState{}, fmt.Errorf("%w: missing hostId", ErrInvalidInput)
		}
		saveRes, err := m.sshPort.SaveTextFile(ctx, payload.HostIDs[0], payload.RemotePath, payload.Content, true)
		if err != nil {
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "failed", m.scrubText(err.Error()))
			}
			return HITLState{}, err
		}
		resJSON, _ := json.Marshal(m.scrubAny(saveRes))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		m.startPostHITLContinuation(rec, st, true, "")
		return st, nil

	case "ssh_exec", "workflow_multihost":
		// Validate command is non-empty when edited
		var p struct {
			Command        string   `json:"command"`
			WorkflowID     string   `json:"workflowId"`
			WorkflowRunID  string   `json:"workflowRunId"`
			WorkflowNodeID string   `json:"workflowNodeId"`
			HostIDs        []string `json:"hostIds"`
			Mode           string   `json:"mode"`
			FailPolicy     string   `json:"failPolicy"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if p.WorkflowID != "" && m.workflowPort != nil {
			effMode := strings.TrimSpace(mode)
			if effMode == "" {
				effMode = p.Mode
			}
			effFP := strings.TrimSpace(failPolicy)
			if effFP == "" {
				effFP = p.FailPolicy
			}
			wfRes, werr := m.workflowPort.RunApprovedWorkflow(ctx, p.WorkflowID, p.HostIDs, effMode, effFP)
			if werr != nil {
				if rec.RunID != "" {
					_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "failed", m.scrubText(werr.Error()))
				}
				return HITLState{}, werr
			}
			resJSON, _ := json.Marshal(m.scrubAny(wfRes))
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
			}
			st := hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
			m.startPostHITLContinuation(rec, st, true, "")
			return st, nil
		}
		if editedCommand != "" && strings.TrimSpace(editedCommand) == "" {
			return HITLState{}, fmt.Errorf("%w: edited command cannot be whitespace", ErrInvalidInput)
		}
		if strings.TrimSpace(editedCommand) == "" && strings.TrimSpace(p.Command) == "" {
			return HITLState{}, fmt.Errorf("%w: command cannot be empty", ErrInvalidInput)
		}
		st, execErr := m.executeMultiHostHITL(ctx, rec, editedCommand, mode, failPolicy)
		if execErr == nil && !st.CanaryPending {
			if updatedRec, gerr := m.store.GetHITLRequest(ctx, rec.ID); gerr == nil {
				m.startPostHITLContinuation(updatedRec, st, true, "")
			} else {
				m.startPostHITLContinuation(rec, st, true, "")
			}
		}
		return st, execErr

	case "workflow_rescue":
		var p struct {
			Command        string   `json:"command"`
			WorkflowID     string   `json:"workflowId"`
			WorkflowRunID  string   `json:"workflowRunId"`
			WorkflowNodeID string   `json:"workflowNodeId"`
			HostIDs        []string `json:"hostIds"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if editedCommand != "" && strings.TrimSpace(editedCommand) == "" {
			return HITLState{}, fmt.Errorf("%w: edited command cannot be whitespace", ErrInvalidInput)
		}
		execCmd := strings.TrimSpace(editedCommand)
		if execCmd == "" {
			execCmd = strings.TrimSpace(p.Command)
		}
		var st HITLState
		var runErr error
		if execCmd != "" {
			st, runErr = m.executeMultiHostHITL(ctx, rec, editedCommand, mode, failPolicy)
			if runErr != nil {
				return st, runErr
			}
		} else {
			resJSON, _ := json.Marshal(map[string]any{"resumed": true})
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			st = hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		}
		m.mu.Lock()
		cb := m.workflowHITLCb
		m.mu.Unlock()
		if cb != nil && p.WorkflowRunID != "" {
			// Check whether command execution failed
			approvedOK := true
			for _, row := range st.Matrix {
				if row.Status == "fail" {
					approvedOK = false
					break
				}
			}
			cb(ctx, rec.ID, p.WorkflowRunID, p.WorkflowNodeID, approvedOK, execCmd, st.Error)
		}
		return st, nil

	case "connector_register":
		var p struct {
			ConnectorID     string            `json:"connectorId"`
			Name            string            `json:"name"`
			BaseURL         string            `json:"baseUrl"`
			AllowedHosts    []string          `json:"allowedHosts"`
			AuthType        string            `json:"authType"`
			AuthDescription string            `json:"authDescription"`
			DefaultHeaders  map[string]string `json:"defaultHeaders"`
			SecretPaths     []string          `json:"secretPaths"`
			RequiresSecret  bool              `json:"requiresSecret"`
			SecretRef       string            `json:"secretRef"`
			Notes           string            `json:"notes"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if err := m.ValidateConnectorNetworkPolicy(p.BaseURL, p.AllowedHosts); err != nil {
			return HITLState{}, err
		}

		// If connector does not require a secret (or already references a valid vault:// handle), persist immediately!
		if !p.RequiresSecret || strings.TrimSpace(p.SecretRef) != "" {
			if strings.TrimSpace(p.SecretRef) != "" {
				if _, _, rerr := m.vault.Resolve(ctx, p.SecretRef); rerr != nil {
					return HITLState{}, fmt.Errorf("invalid connector secretRef %s: %w", p.SecretRef, rerr)
				}
			}
			nextSettings, savedConn, _, uerr := m.cfg.UpsertConnectorWithRev(config.ConnectorConfig{
				ID:              p.ConnectorID,
				Name:            p.Name,
				BaseURL:         p.BaseURL,
				AllowedHosts:    p.AllowedHosts,
				AuthType:        p.AuthType,
				AuthDescription: p.AuthDescription,
				DefaultHeaders:  p.DefaultHeaders,
				SecretRef:       strings.TrimSpace(p.SecretRef),
				SecretPaths:     p.SecretPaths,
				Enabled:         true,
				Notes:           p.Notes,
			})
			if uerr != nil {
				return HITLState{}, uerr
			}
			resJSON, _ := json.Marshal(m.scrubAny(map[string]any{
				"status":       "registered",
				"connectorId":  savedConn.ID,
				"name":         savedConn.Name,
				"baseUrl":      savedConn.BaseURL,
				"allowedHosts": savedConn.AllowedHosts,
				"secretRef":    savedConn.SecretRef,
				"vaultStored":  savedConn.SecretRef != "",
			}))
			rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
			}
			m.emit("settings:updated", nextSettings)
			st := hitlRecordToState(rec)
			m.emit("agent:hitl", st)
			m.updateApprovalPartInSession(ctx, rec.SessionID, st)
			m.startPostHITLContinuation(rec, st, true, "")
			return st, nil
		}

		// Seamless blocking inline Vault capture: pause in awaiting_secret_input (kind: connector_secret)
		if !m.cfg.Get().Agent.Capabilities.VaultInput {
			return HITLState{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		resJSON, _ := json.Marshal(map[string]any{
			"status":      "awaiting_secret_input",
			"connectorId": p.ConnectorID,
			"name":        p.Name,
		})
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)

		draft := &SecretPromptConnectorDraft{
			ConnectorID:     p.ConnectorID,
			Name:            p.Name,
			BaseURL:         p.BaseURL,
			AllowedHosts:    p.AllowedHosts,
			AuthType:        p.AuthType,
			AuthDescription: p.AuthDescription,
			DefaultHeaders:  p.DefaultHeaders,
			SecretPaths:     p.SecretPaths,
			Notes:           p.Notes,
		}
		spPayload, _ := json.Marshal(m.scrubAny(map[string]any{
			"connectorDraft": draft,
		}))
		spRec, sperr := m.store.CreateSecretPrompt(ctx, m.vault, store.AgentSecretPromptRecord{
			RunID:         rec.RunID,
			SessionID:     rec.SessionID,
			ToolCallID:    "hitl_" + rec.ID,
			ToolName:      "connector_register",
			Kind:          "connector_secret",
			Status:        "awaiting_secret_input",
			Label:         p.Name + " API Key",
			Description:   p.AuthDescription,
			VaultPrefix:   "vault://connector/",
			AllowExisting: true,
			PayloadJSON:   string(spPayload),
		})
		if sperr != nil {
			return st, sperr
		}
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "awaiting_secret_input", "")
		}
		spState := secretPromptRecordToState(spRec)
		spPart := UIMessagePart{
			Type:         "secret-input-request",
			SecretPrompt: &spState,
		}
		msgID := m.appendPartToApprovalMessage(ctx, rec.SessionID, rec.ID, spPart)
		m.emit("agent:stream", StreamEvent{
			SessionID: rec.SessionID,
			RunID:     rec.RunID,
			MessageID: msgID,
			EventType: "part",
			Part:      &spPart,
		})
		m.emit("agent:secret_prompt", spState)
		return st, nil

	case "connector_http_call":
		var p struct {
			Prepared PreparedHTTPCall `json:"prepared"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		if p.Prepared.ConnectorID == "" || p.Prepared.URL == "" {
			return HITLState{}, fmt.Errorf("%w: missing prepared connector HTTP call", ErrInvalidInput)
		}
		conn, ok := m.cfg.GetConnector(p.Prepared.ConnectorID)
		if !ok {
			return HITLState{}, fmt.Errorf("%w: %s", config.ErrConnectorNotFound, p.Prepared.ConnectorID)
		}
		execRes, execErr := m.connectors.ExecuteHTTPCall(ctx, m.vault, conn, p.Prepared)
		if execErr != nil {
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "failed", m.scrubText(execErr.Error()))
			}
			return HITLState{}, execErr
		}
		resJSON, _ := json.Marshal(m.scrubAny(execRes))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		m.startPostHITLContinuation(rec, st, true, "")
		return st, nil

	case "connector_save_skill":
		var p struct {
			Slug        string `json:"slug"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Content     string `json:"content"`
			TargetPath  string `json:"targetPath"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		cleanContent := m.scrubText(p.Content)
		if _, serr := SaveUserSkill(m.homeDir, p.Slug, p.Title, p.Description, cleanContent); serr != nil {
			if rec.RunID != "" {
				_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "failed", m.scrubText(serr.Error()))
			}
			return HITLState{}, serr
		}
		m.reloadSkills()
		resJSON, _ := json.Marshal(m.scrubAny(map[string]any{
			"status": "saved",
			"slug":   p.Slug,
			"title":  p.Title,
			"path":   p.TargetPath,
		}))
		rec, _ = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "completed", string(resJSON))
		if rec.RunID != "" {
			_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "completed", "")
		}
		st := hitlRecordToState(rec)
		m.emit("agent:hitl", st)
		m.updateApprovalPartInSession(ctx, rec.SessionID, st)
		m.startPostHITLContinuation(rec, st, true, "")
		return st, nil

	default:
		return HITLState{}, fmt.Errorf("%w: unsupported HITL kind %s", ErrInvalidInput, rec.Kind)
	}
}

func (m *Manager) RejectHITL(ctx context.Context, approvalID, reason string) (HITLState, error) {
	rec, err := m.store.GetHITLRequest(ctx, approvalID)
	if err != nil {
		return HITLState{}, fmt.Errorf("%w: %s", ErrApprovalNotFound, approvalID)
	}
	if rec.Status == "rejected" || rec.Status == "completed" {
		return hitlRecordToState(rec), nil
	}
	if rec.Kind == "settings_patch" {
		var payload struct {
			PatchToken string                   `json:"patchToken"`
			DiffCard   *config.HITLApprovalCard `json:"diffCard"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &payload)
		tok := strings.TrimSpace(payload.PatchToken)
		if tok == "" && payload.DiffCard != nil && !strings.HasPrefix(payload.DiffCard.Token, "[REDACTED") {
			tok = strings.TrimSpace(payload.DiffCard.Token)
		}
		if tok != "" {
			_ = m.cfg.RejectPatch(tok)
		}
	}
	resJSON, _ := json.Marshal(map[string]any{"rejected": true, "reason": m.scrubText(reason)})
	rec, err = m.store.ResolveHITLRequest(ctx, m.vault, rec.ID, "rejected", string(resJSON))
	if err != nil {
		return HITLState{}, err
	}
	if rec.RunID != "" {
		_ = m.store.UpdateAgentRunStatus(ctx, m.vault, rec.RunID, "rejected", "")
	}
	st := hitlRecordToState(rec)
	m.emit("agent:hitl", st)
	m.updateApprovalPartInSession(ctx, rec.SessionID, st)
	if rec.Kind == "workflow_rescue" || rec.Kind == "workflow_multihost" {
		var p struct {
			WorkflowRunID  string `json:"workflowRunId"`
			WorkflowNodeID string `json:"workflowNodeId"`
		}
		_ = json.Unmarshal([]byte(rec.PayloadJSON), &p)
		m.mu.Lock()
		cb := m.workflowHITLCb
		m.mu.Unlock()
		if cb != nil && p.WorkflowRunID != "" {
			cb(ctx, rec.ID, p.WorkflowRunID, p.WorkflowNodeID, false, "", reason)
		}
	}
	if rec.Kind == "ssh_exec" || rec.Kind == "sftp_transfer" || rec.Kind == "settings_patch" || rec.Kind == "workflow_multihost" ||
		rec.Kind == "connector_register" || rec.Kind == "connector_http_call" || rec.Kind == "connector_save_skill" {
		m.startPostHITLContinuation(rec, st, false, reason)
	}
	return st, nil
}

func (m *Manager) startPostHITLContinuation(rec store.AgentHITLRecord, st HITLState, approved bool, rejectReason string) {
	if strings.TrimSpace(rec.SessionID) == "" || strings.TrimSpace(rec.RunID) == "" {
		return
	}
	contID := "cont_" + uuid.NewString()[:12]
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	timeout := m.continuationTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	ar := &activeRun{
		id:             contID,
		sessionID:      rec.SessionID,
		isContinuation: true,
		cancel:         cancel,
		done:           make(chan struct{}),
	}
	m.activeRuns[contID] = ar
	m.mu.Unlock()

	go m.executePostHITLContinuation(runCtx, ar, rec, st, approved, rejectReason)
}

func (m *Manager) executePostHITLContinuation(
	ctx context.Context,
	ar *activeRun,
	rec store.AgentHITLRecord,
	st HITLState,
	approved bool,
	rejectReason string,
) {
	defer func() {
		ar.cancel()
		m.mu.Lock()
		delete(m.activeRuns, ar.id)
		m.mu.Unlock()
		close(ar.done)
	}()

	start := time.Now()
	if m.isClosed() {
		return
	}

	cfg := m.cfg.Get()
	sessionID := rec.SessionID
	var providerID, modelID string
	var lastUserPrompt string
	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil {
		providerID = sess.ProviderID
		modelID = sess.ModelID
	}
	if msgs, err := m.store.ListChatMessages(ctx, sessionID, false); err == nil {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "user" && strings.TrimSpace(msgs[i].PlainText) != "" {
				lastUserPrompt = msgs[i].PlainText
				break
			}
		}
	}

	replyLocale := "en-US"
	if m.i18nEng != nil {
		replyLocale = m.i18nEng.ResolveAgentReplyLocale(cfg.Agent.ReplyLanguage, cfg.UI.Locale, lastUserPrompt)
	}

	assistantMsg, err := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID:  sessionID,
		Role:       "assistant",
		PartsJSON:  "[]",
		PlainText:  "",
		ProviderID: providerID,
		ModelID:    modelID,
	})
	if err != nil {
		return
	}

	m.emit("agent:stream", StreamEvent{
		SessionID: sessionID,
		RunID:     ar.id,
		MessageID: assistantMsg.ID,
		EventType: "start",
	})

	llmMsgs := m.buildLLMMessages(ctx, sessionID, replyLocale, nil)
	toolCallID := "hitl_" + st.ApprovalID
	toolName := rec.Kind
	if toolName == "workflow_multihost" {
		toolName = "multihost_exec"
	} else if toolName == "sftp_transfer" {
		toolName = "sftp_write"
	}
	toolArgs := m.scrubText(strings.TrimSpace(rec.PayloadJSON))
	if toolArgs == "" {
		toolArgs = "{}"
	}
	var outcomeObj map[string]any
	if approved {
		outcomeObj = map[string]any{
			"approvalId": st.ApprovalID,
			"kind":       rec.Kind,
			"status":     st.Status,
			"summary":    m.scrubText(st.Summary),
		}
		if st.EditedCommand != "" {
			outcomeObj["command"] = m.scrubText(st.EditedCommand)
		} else if st.Command != "" {
			outcomeObj["command"] = m.scrubText(st.Command)
		}
		if st.RemotePath != "" {
			outcomeObj["remotePath"] = m.scrubText(st.RemotePath)
		}
		if len(st.Matrix) > 0 {
			outcomeObj["matrix"] = m.scrubAny(st.Matrix)
		}
		if rec.ResultJSON != "" {
			var parsed any
			if json.Unmarshal([]byte(rec.ResultJSON), &parsed) == nil {
				outcomeObj["result"] = m.scrubAny(parsed)
			}
		}
	} else {
		outcomeObj = map[string]any{
			"approvalId": st.ApprovalID,
			"kind":       rec.Kind,
			"status":     "rejected",
			"rejected":   true,
			"reason":     m.scrubText(rejectReason),
			"summary":    m.scrubText(st.Summary),
		}
	}
	outcomeBytes, _ := json.Marshal(m.scrubAny(outcomeObj))

	llmMsgs = append(llmMsgs,
		LLMMessage{
			Role: "assistant",
			ToolCalls: []LLMToolCall{{
				ID:        toolCallID,
				Name:      toolName,
				Arguments: toolArgs,
			}},
		},
		LLMMessage{
			Role:       "tool",
			ToolCallID: toolCallID,
			Content:    m.scrubText(string(outcomeBytes)),
		},
	)

	var textAccum strings.Builder
	var parts []UIMessagePart
	var textPartIdx = -1
	finalProvider, finalModel := providerID, modelID

	turnRes, llmErr := m.llm.StreamWithFailover(
		ctx,
		cfg,
		providerID,
		modelID,
		"chat",
		llmMsgs,
		nil,
		func(kind, delta string) {
			if kind != "text" || delta == "" {
				return
			}
			cleanDelta := m.scrubText(delta)
			textAccum.WriteString(cleanDelta)
			if textPartIdx < 0 {
				parts = append(parts, UIMessagePart{Type: "text", Text: cleanDelta})
				textPartIdx = len(parts) - 1
			} else {
				parts[textPartIdx].Text += cleanDelta
			}
			m.emit("agent:stream", StreamEvent{
				SessionID: sessionID,
				RunID:     ar.id,
				MessageID: assistantMsg.ID,
				EventType: "part",
				Part:      &UIMessagePart{Type: "text", Text: cleanDelta},
			})
		},
		nil,
	)
	if turnRes.ProviderID != "" {
		finalProvider = turnRes.ProviderID
		finalModel = turnRes.ModelID
	}

	if m.isClosed() {
		if strings.TrimSpace(textAccum.String()) == "" {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = m.store.DeleteChatMessage(cleanCtx, assistantMsg.ID)
			cleanCancel()
		}
		return
	}

	// User or caller explicitly canceled continuation -> persist partial text or remove blank row and emit aborted
	if errors.Is(ctx.Err(), context.Canceled) {
		persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer persistCancel()
		if strings.TrimSpace(textAccum.String()) == "" {
			_ = m.store.DeleteChatMessage(persistCtx, assistantMsg.ID)
		} else {
			b, _ := json.Marshal(m.scrubAny(parts))
			assistantMsg.PartsJSON = string(b)
			assistantMsg.PlainText = m.scrubText(textAccum.String())
			assistantMsg.ProviderID = finalProvider
			assistantMsg.ModelID = finalModel
			assistantMsg.LatencyMs = time.Since(start).Milliseconds()
			_ = m.store.UpdateChatMessage(persistCtx, m.vault, assistantMsg)
		}
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "aborted",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  time.Since(start).Milliseconds(),
		})
		return
	}

	// Deadline exceeded or upstream error or blank reply -> emit deterministic fallback summary and finish cleanly
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || llmErr != nil || strings.TrimSpace(textAccum.String()) == "" {
		fallback := m.buildPostHITLFallbackSummary(replyLocale, rec, st, approved, rejectReason)
		textAccum.Reset()
		textAccum.WriteString(fallback)
		parts = []UIMessagePart{{Type: "text", Text: fallback}}
		m.emit("agent:stream", StreamEvent{
			SessionID: sessionID,
			RunID:     ar.id,
			MessageID: assistantMsg.ID,
			EventType: "part",
			Part:      &UIMessagePart{Type: "text", Text: fallback},
		})
	}

	persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer persistCancel()
	b, _ := json.Marshal(m.scrubAny(parts))
	assistantMsg.PartsJSON = string(b)
	assistantMsg.PlainText = m.scrubText(textAccum.String())
	assistantMsg.ProviderID = finalProvider
	assistantMsg.ModelID = finalModel
	assistantMsg.LatencyMs = time.Since(start).Milliseconds()
	_ = m.store.UpdateChatMessage(persistCtx, m.vault, assistantMsg)

	m.emit("agent:stream", StreamEvent{
		SessionID:  sessionID,
		RunID:      ar.id,
		MessageID:  assistantMsg.ID,
		EventType:  "finish",
		ProviderID: finalProvider,
		ModelID:    finalModel,
		LatencyMs:  assistantMsg.LatencyMs,
	})
}

func (m *Manager) buildPostHITLFallbackSummary(
	replyLocale string,
	rec store.AgentHITLRecord,
	st HITLState,
	approved bool,
	rejectReason string,
) string {
	isZh := strings.HasPrefix(strings.ToLower(replyLocale), "zh")
	if !approved {
		if isZh {
			if strings.TrimSpace(rejectReason) != "" {
				return fmt.Sprintf("已拒绝此次操作（%s）。原因：%s。未对目标主机或配置做任何写入。", m.scrubText(st.Summary), m.scrubText(rejectReason))
			}
			return fmt.Sprintf("已拒绝此次操作（%s），未对目标主机或配置做任何写入。", m.scrubText(st.Summary))
		}
		if strings.TrimSpace(rejectReason) != "" {
			return fmt.Sprintf("Rejected action (%s): %s. No changes were written.", m.scrubText(st.Summary), m.scrubText(rejectReason))
		}
		return fmt.Sprintf("Rejected action (%s). No changes were written.", m.scrubText(st.Summary))
	}

	switch rec.Kind {
	case "settings_patch":
		if isZh {
			return "配置变更已批准并成功写入 `settings.json`。"
		}
		return "Configuration patch approved and saved to `settings.json`."
	case "sftp_transfer":
		target := m.scrubText(st.RemotePath)
		if isZh {
			return fmt.Sprintf("远端文件 `%s` 已写入完成（原文件已自动生成 `.bak` 备份）。", target)
		}
		return fmt.Sprintf("Remote file `%s` saved with automatic `.bak` backup.", target)
	case "connector_register":
		if isZh {
			return fmt.Sprintf("外部 API 连接器已注册完成（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("External API connector registered (%s).", m.scrubText(st.Summary))
	case "connector_http_call":
		if isZh {
			return fmt.Sprintf("已批准并完成外部 API 请求（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed external API request (%s).", m.scrubText(st.Summary))
	case "connector_save_skill":
		if isZh {
			return fmt.Sprintf("已批准并保存复用技能文件（%s）。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and saved reusable skill file (%s).", m.scrubText(st.Summary))
	default:
		if len(st.Matrix) > 0 {
			passed, failed, skipped := 0, 0, 0
			for _, row := range st.Matrix {
				switch row.Status {
				case "pass":
					passed++
				case "fail":
					failed++
				case "skipped":
					skipped++
				}
			}
			cmd := st.EditedCommand
			if cmd == "" {
				cmd = st.Command
			}
			cmd = m.scrubText(cmd)
			if isZh {
				return fmt.Sprintf("命令 `%s` 执行结束：通过 %d 台，失败 %d 台，跳过 %d 台。", cmd, passed, failed, skipped)
			}
			return fmt.Sprintf("Command `%s` finished: %d passed, %d failed, %d skipped.", cmd, passed, failed, skipped)
		}
		if isZh {
			return fmt.Sprintf("已批准并完成执行：%s。", m.scrubText(st.Summary))
		}
		return fmt.Sprintf("Approved and completed: %s.", m.scrubText(st.Summary))
	}
}

func (m *Manager) WaitAllContinuations(ctx context.Context) error {
	for {
		m.mu.Lock()
		var ch chan struct{}
		for _, r := range m.activeRuns {
			if r.isContinuation {
				ch = r.done
				break
			}
		}
		m.mu.Unlock()
		if ch == nil {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (m *Manager) updateApprovalPartInSession(ctx context.Context, sessionID string, st HITLState) {
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msg.PartsJSON), &parts); err != nil {
			continue
		}
		updated := false
		for j := range parts {
			if parts[j].Type == "approval-request" && parts[j].ApprovalID == st.ApprovalID {
				parts[j].ApprovalStatus = st.Status
				if st.EditedCommand != "" {
					parts[j].EditedCommand = st.EditedCommand
				}
				if st.Mode != "" {
					parts[j].Mode = st.Mode
				}
				if st.FailPolicy != "" {
					parts[j].FailPolicy = st.FailPolicy
				}
				if len(st.Matrix) > 0 {
					parts[j].Matrix = st.Matrix
				}
				updated = true
			}
		}
		if updated {
			b, _ := json.Marshal(m.scrubAny(parts))
			msg.PartsJSON = string(b)
			_ = m.store.UpdateChatMessage(ctx, m.vault, msg)
			return
		}
	}
}

func (m *Manager) findApprovalMessageID(ctx context.Context, sessionID, approvalID string) string {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(approvalID) == "" {
		return ""
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msgs[i].PartsJSON), &parts); err != nil {
			continue
		}
		for _, p := range parts {
			if p.Type == "approval-request" && p.ApprovalID == approvalID {
				return msgs[i].ID
			}
		}
	}
	return ""
}

func (m *Manager) appendPartToApprovalMessage(ctx context.Context, sessionID, approvalID string, newPart UIMessagePart) string {
	if strings.TrimSpace(sessionID) == "" || m.store == nil {
		return ""
	}
	msgs, err := m.store.ListChatMessages(ctx, sessionID, true)
	if err != nil {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		var parts []UIMessagePart
		if err := json.Unmarshal([]byte(msg.PartsJSON), &parts); err != nil {
			continue
		}
		found := false
		for _, p := range parts {
			if p.Type == "approval-request" && p.ApprovalID == approvalID {
				found = true
				break
			}
		}
		if found {
			parts = append(parts, newPart)
			b, _ := json.Marshal(m.scrubAny(parts))
			msg.PartsJSON = string(b)
			_ = m.store.UpdateChatMessage(ctx, m.vault, msg)
			return msg.ID
		}
	}
	// Fallback: append a fresh assistant message carrying the part so UI & DB stay consistent.
	b, _ := json.Marshal(m.scrubAny([]UIMessagePart{newPart}))
	created, cerr := m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID: sessionID,
		Role:      "assistant",
		PartsJSON: string(b),
	})
	if cerr != nil {
		return ""
	}
	return created.ID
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
		cleanParts := m.scrubText(msg.PartsJSON)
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

// --- Helpers ---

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
	_ = json.Unmarshal([]byte(r.PartsJSON), &parts)
	if parts == nil {
		parts = []UIMessagePart{}
	}
	var refs []ContextRef
	_ = json.Unmarshal([]byte(r.ContextRefsJSON), &refs)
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
	}
	return st
}

func scrubMap(v *vault.Vault, m map[string]any) map[string]any {
	if v == nil || m == nil {
		return m
	}
	scrubbed, ok := v.ScrubAny(m).(map[string]any)
	if ok {
		return scrubbed
	}
	return m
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

// --- Workflow AI Bridges (Blocks AI1 / AI2 / AI3) ---

func (m *Manager) AnalyzeWorkflowLogs(
	ctx context.Context,
	hostIDs []string,
	workflowID, runID, nodeID, providerID, modelID, logsText string,
) (WorkflowAIAnalysis, error) {
	scrubbedLogs := m.scrubText(logsText)
	curCfg := m.cfg.Get()
	msgs := []LLMMessage{
		{
			Role:    "system",
			Content: "You are RouteHelm v1 Ops Patrol Agent. Analyze the scrubbed VPS logs and summarize anomalies concisely. Never output secrets.",
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("Analyze logs for workflow=%s hosts=%s:\n%s", workflowID, strings.Join(hostIDs, ","), scrubbedLogs),
		},
	}

	var summary string
	var usedModel = modelID
	turnRes, err := m.llm.StreamWithFailover(ctx, curCfg, providerID, modelID, "patrol", msgs, nil, nil, nil)
	if err != nil {
		return WorkflowAIAnalysis{}, fmt.Errorf("agent log analysis failed: %s", m.scrubText(err.Error()))
	}
	summary = m.scrubText(strings.TrimSpace(turnRes.Text))
	if turnRes.ModelID != "" {
		usedModel = turnRes.ModelID
	}
	if summary == "" {
		summary = "Log analysis completed with no additional findings."
	}

	low := strings.ToLower(scrubbedLogs + "\n" + summary)
	severity := "low"
	cat := store.CategoryCronReport
	title := fmt.Sprintf("Cron Log Report · %s", workflowID)
	unread := true
	pinned := false
	if strings.Contains(low, "error") || strings.Contains(low, "fatal") || strings.Contains(low, "panic") || strings.Contains(low, "timeout") || strings.Contains(low, "refused") {
		severity = "high"
		title = fmt.Sprintf("Cron Log Alert · %s", workflowID)
		pinned = true
	}

	sess, err := m.store.CreateChatSession(ctx, m.vault, store.ChatSessionRecord{
		Title:          title,
		Category:       cat,
		Pinned:         pinned,
		Unread:         unread,
		HostIDsJSON:    store.MarshalStringListJSON(hostIDs),
		WorkflowID:     workflowID,
		WorkflowRunID:  runID,
		WorkflowNodeID: nodeID,
		ProviderID:     turnRes.ProviderID,
		ModelID:        usedModel,
	})
	if err == nil {
		partsBytes, _ := json.Marshal([]UIMessagePart{{Type: "text", Text: summary}})
		_, _ = m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
			SessionID:  sess.ID,
			Role:       "assistant",
			PartsJSON:  string(partsBytes),
			PlainText:  summary,
			ProviderID: turnRes.ProviderID,
			ModelID:    usedModel,
		})
		dto := sessionRecordToDTO(sess)
		dto.MessageCount = 1
		m.emit("agent:session", map[string]any{"action": "created", "session": dto})
	}

	return WorkflowAIAnalysis{
		SessionID: sess.ID,
		Severity:  severity,
		Summary:   summary,
		ModelID:   usedModel,
	}, nil
}

func (m *Manager) ExtractStructuredJSON(
	ctx context.Context,
	providerID, modelID, rawText, schemaHint string,
) (map[string]any, error) {
	scrubbedInput := m.scrubText(rawText)
	curCfg := m.cfg.Get()
	msgs := []LLMMessage{
		{
			Role:    "system",
			Content: "Extract structured JSON strictly matching the requested schema. Respond with valid JSON object only.",
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("Schema hint: %s\n\nInput text:\n%s", schemaHint, scrubbedInput),
		},
	}

	turnRes, err := m.llm.StreamWithFailover(ctx, curCfg, providerID, modelID, "chat", msgs, nil, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("agent structured extract failed: %s", m.scrubText(err.Error()))
	}
	rawOut := strings.TrimSpace(turnRes.Text)
	// Strip optional markdown code fences
	rawOut = strings.TrimPrefix(rawOut, "```json")
	rawOut = strings.TrimPrefix(rawOut, "```")
	rawOut = strings.TrimSuffix(rawOut, "```")
	rawOut = strings.TrimSpace(rawOut)

	var parsed map[string]any
	if jerr := json.Unmarshal([]byte(rawOut), &parsed); jerr != nil {
		// Try extracting first {...} JSON object from text
		start := strings.IndexByte(rawOut, '{')
		end := strings.LastIndexByte(rawOut, '}')
		if start >= 0 && end > start {
			if jerr2 := json.Unmarshal([]byte(rawOut[start:end+1]), &parsed); jerr2 != nil {
				return nil, fmt.Errorf("structured extract returned invalid JSON: %w", jerr)
			}
		} else {
			return nil, fmt.Errorf("structured extract returned invalid JSON: %w", jerr)
		}
	}
	if scrubbed, ok := m.scrubAny(parsed).(map[string]any); ok {
		parsed = scrubbed
	}
	return parsed, nil
}

func (m *Manager) CreateWorkflowRescueHITL(ctx context.Context, req WorkflowRescueRequest) (HITLState, error) {
	hostName := req.HostName
	if hostName == "" {
		hostName = req.HostID
	}
	sessTitle := fmt.Sprintf("Workflow Rescue · %s (%s)", req.WorkflowName, hostName)
	sess, err := m.store.CreateChatSession(ctx, m.vault, store.ChatSessionRecord{
		Title:          sessTitle,
		Category:       store.CategoryAutoDiag,
		Pinned:         true,
		Unread:         true,
		HostIDsJSON:    store.MarshalStringListJSON([]string{req.HostID}),
		WorkflowID:     req.WorkflowID,
		WorkflowRunID:  req.WorkflowRunID,
		WorkflowNodeID: req.WorkflowNodeID,
	})
	if err != nil {
		return HITLState{}, err
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	cmd := m.scrubText(strings.TrimSpace(req.ProposedCommand))
	if cmd == "" {
		cmd = "systemctl restart sing-box"
	}
	summary := fmt.Sprintf("Workflow rescue on %s (%s): %s", hostName, req.WorkflowNodeID, m.scrubText(req.ErrorSummary))
	matrix := []MultiHostHostStatus{{
		HostID:   req.HostID,
		HostName: hostName,
		Status:   "pending",
	}}
	payloadObj := map[string]any{
		"command":        cmd,
		"workflowId":     req.WorkflowID,
		"workflowRunId":  req.WorkflowRunID,
		"workflowNodeId": req.WorkflowNodeID,
		"hostIds":        []string{req.HostID},
		"mode":           "serial",
		"failPolicy":     "stop_on_error",
		"matrix":         matrix,
	}
	payloadJSON, _ := json.Marshal(m.scrubAny(payloadObj))
	rec, err := m.store.UpsertHITLRequest(ctx, m.vault, store.AgentHITLRecord{
		ID:          approvalID,
		SessionID:   sess.ID,
		Kind:        "workflow_rescue",
		Status:      "pending",
		Summary:     summary,
		PayloadJSON: string(payloadJSON),
		ExpiresAt:   time.Now().UTC().Add(60 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		return HITLState{}, err
	}

	parts := []UIMessagePart{
		{
			Type: "text",
			Text: fmt.Sprintf("Workflow `%s` paused at `%s` on `%s`: %s", req.WorkflowName, req.WorkflowNodeID, hostName, m.scrubText(req.ErrorSummary)),
		},
		{
			Type:           "approval-request",
			ApprovalID:     approvalID,
			ApprovalKind:   "workflow_rescue",
			Summary:        summary,
			Risk:           "high",
			ApprovalStatus: "pending",
			Command:        cmd,
			HostIDs:        []string{req.HostID},
			WorkflowID:     req.WorkflowID,
			WorkflowRunID:  req.WorkflowRunID,
			WorkflowNodeID: req.WorkflowNodeID,
			Mode:           "serial",
			FailPolicy:     "stop_on_error",
			Matrix:         matrix,
		},
	}
	partsBytes, _ := json.Marshal(m.scrubAny(parts))
	_, _ = m.store.AppendChatMessage(ctx, m.vault, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(partsBytes),
		PlainText: parts[0].Text,
	})

	st := hitlRecordToState(rec)
	m.emit("agent:session", map[string]any{"action": "created", "session": sessionRecordToDTO(sess)})
	m.emit("agent:hitl", st)
	return st, nil
}
