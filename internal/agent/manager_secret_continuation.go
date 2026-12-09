package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func (m *Manager) checkCapabilityForSecretPrompt(kind string) error {
	caps := m.cfg.Get().Agent.Capabilities
	if !caps.VaultInput {
		return fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "host_create", "host_credential_update":
		if !caps.VPSManage {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (vpsManage)", ErrCapabilityDisabled)
		}
	case "connector_secret":
		if !caps.APIConnectors {
			return fmt.Errorf("%w: CAPABILITY_DISABLED (apiConnectors)", ErrCapabilityDisabled)
		}
	}
	return nil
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
	if action != "cancel" && action != "submit" {
		return SecretPromptState{}, fmt.Errorf("%w: unsupported action %q", ErrInvalidInput, payload.Action)
	}
	if action == "submit" {
		if err := m.checkCapabilityForSecretPrompt(rec.Kind); err != nil {
			return SecretPromptState{}, err
		}
	}

	// Atomically claim the prompt so concurrent double-clicks can never double-create hosts/secrets.
	var claimed store.AgentSecretPromptRecord
	var claimErr error
	if action == "cancel" {
		claimed, claimErr = m.store.ClaimSecretPromptForCancel(ctx, rec.ID)
	} else {
		claimed, claimErr = m.store.ClaimSecretPrompt(ctx, rec.ID, time.Now().UTC())
	}
	if claimErr != nil {
		if errors.Is(claimErr, store.ErrSecretPromptAlreadyClaimed) {
			if cur, gerr := m.store.GetSecretPrompt(ctx, rec.ID); gerr == nil {
				if cur.Status == "completed" || cur.Status == "cancelled" {
					return secretPromptRecordToState(cur), nil
				}
				if cur.Status == "expired" {
					st := secretPromptRecordToState(cur)
					m.emit("agent:secret_prompt", st)
					m.updateSecretPromptPartInSession(ctx, cur.SessionID, st)
				}
			}
			return SecretPromptState{}, fmt.Errorf("%w: %s", store.ErrSecretPromptAlreadyClaimed, rec.ID)
		}
		return SecretPromptState{}, claimErr
	}
	rec = claimed

	if action == "cancel" {
		resObj := map[string]any{
			"status":    "cancelled",
			"requestId": rec.ID,
			"kind":      rec.Kind,
		}
		resJSON, _ := json.Marshal(resObj)
		rec, err = m.store.ResolveSecretPrompt(ctx, m.vault, rec.ID, "cancelled", string(resJSON))
		if err != nil {
			_ = m.store.RevertSecretPromptClaim(ctx, rec.ID)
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

	// Revert claim if validation or side-effect fails before terminal resolution.
	resolved := false
	defer func() {
		if !resolved {
			_ = m.store.RevertSecretPromptClaim(context.Background(), rec.ID)
		}
	}()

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
			if strings.TrimSpace(d.SSHRouteMode) != "" {
				draft.SSHRouteMode = strings.TrimSpace(d.SSHRouteMode)
			}
			if strings.TrimSpace(d.SSHProxyURL) != "" {
				draft.SSHProxyURL = strings.TrimSpace(d.SSHProxyURL)
			}
			if strings.TrimSpace(d.SSHJumpHostID) != "" {
				draft.SSHJumpHostID = strings.TrimSpace(d.SSHJumpHostID)
			}
			if strings.TrimSpace(d.SSHBindNIC) != "" {
				draft.SSHBindNIC = strings.TrimSpace(d.SSHBindNIC)
			}
			if strings.TrimSpace(d.ConsoleURL) != "" {
				draft.ConsoleURL = strings.TrimSpace(d.ConsoleURL)
			}
			if strings.TrimSpace(d.ConsoleNote) != "" {
				draft.ConsoleNote = strings.TrimSpace(d.ConsoleNote)
			}
			if d.Notes != "" {
				draft.Notes = d.Notes
			}
		}
		if useExisting {
			if !vault.HasScopePrefix(existingRef, vault.ScopeSSH) {
				return SecretPromptState{}, fmt.Errorf("%w: existingRef must be under vault://ssh/", ErrInvalidInput)
			}
		} else if strings.TrimSpace(secretVal) == "" {
			return SecretPromptState{}, fmt.Errorf("%w: credential secret or existingRef is required", ErrInvalidInput)
		}
		createIn := CreateHostInput{
			Name:          draft.Name,
			Host:          draft.Host,
			Port:          draft.Port,
			Username:      draft.Username,
			Role:          draft.Role,
			Tags:          draft.Tags,
			Provider:      draft.Provider,
			Region:        draft.Region,
			ExpireDate:    draft.ExpireDate,
			MonthlyBwGB:   draft.MonthlyBwGB,
			NetworkMode:   draft.NetworkMode,
			PortRange:     draft.PortRange,
			InternalIP:    draft.InternalIP,
			SSHRouteMode:  draft.SSHRouteMode,
			SSHProxyURL:   draft.SSHProxyURL,
			SSHJumpHostID: draft.SSHJumpHostID,
			SSHBindNIC:    draft.SSHBindNIC,
			ConsoleURL:    draft.ConsoleURL,
			ConsoleNote:   draft.ConsoleNote,
			Notes:         draft.Notes,
			SkipProbe:     false, // HostService.AddHost returns immediately and runs probe asynchronously!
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
		if useExisting {
			if !vault.HasScopePrefix(existingRef, vault.ScopeSSH) {
				return SecretPromptState{}, fmt.Errorf("%w: existingRef must be under vault://ssh/", ErrInvalidInput)
			}
		} else if strings.TrimSpace(secretVal) == "" {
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
		if err := m.ValidateConnectorNetworkPolicy(draft.BaseURL, draft.AllowedHosts); err != nil {
			return SecretPromptState{}, err
		}
		var vaultRef string
		createdNewSecret := false
		if useExisting {
			if !vault.HasScopePrefix(existingRef, vault.ScopeConnector) {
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
			_, _, existedErr := m.vault.Resolve(ctx, targetRef)
			existedBefore := existedErr == nil
			label := strings.TrimSpace(payload.Label)
			if label == "" {
				label = FormatConnectorSecretLabel(draft.Name)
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
			createdNewSecret = !existedBefore
		}
		playbookSkill := strings.ToLower(strings.TrimSpace(draft.PlaybookSkill))
		if strings.TrimSpace(draft.Playbook) != "" {
			if playbookSkill == "" && IsValidSkillSlug(draft.ConnectorID) {
				playbookSkill = draft.ConnectorID
			}
			if IsValidSkillSlug(playbookSkill) {
				cleanPlaybook := m.scrubText(strings.TrimSpace(draft.Playbook))
				title := strings.TrimSpace(draft.Name)
				if title == "" {
					title = playbookSkill
				}
				if _, serr := SaveUserSkill(m.homeDir, playbookSkill, title+" Playbook", "Reusable connector playbook for "+title, cleanPlaybook); serr != nil {
					if createdNewSecret && vaultRef != "" {
						_ = m.vault.Delete(ctx, vaultRef)
					}
					return SecretPromptState{}, errors.New(m.scrubText(serr.Error()))
				}
				m.invalidateSkillsCache()
				m.reloadSkills()
			}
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
			DocURL:          draft.DocURL,
			PlaybookSkill:   playbookSkill,
			Endpoints:       draft.Endpoints,
			Enabled:         true,
			Notes:           draft.Notes,
		})
		if uerr != nil {
			if createdNewSecret && vaultRef != "" {
				_ = m.vault.Delete(ctx, vaultRef)
			}
			return SecretPromptState{}, errors.New(m.scrubText(uerr.Error()))
		}
		if !useExisting {
			m.emit("vault:updated", map[string]string{"credRef": vaultRef, "connectorId": draft.ConnectorID})
		}
		m.emit("settings:updated", nextSettings)
		resObj = map[string]any{
			"status":        "registered",
			"connectorId":   savedConn.ID,
			"name":          savedConn.Name,
			"baseUrl":       savedConn.BaseURL,
			"allowedHosts":  savedConn.AllowedHosts,
			"secretRef":     savedConn.SecretRef,
			"vaultRef":      savedConn.SecretRef,
			"vaultStored":   true,
			"docUrl":        savedConn.DocURL,
			"playbookSkill": savedConn.PlaybookSkill,
			"endpointCount": len(savedConn.Endpoints),
		}

	default:
		// Generic Vault secret capture: api_key | ssh_password | ssh_private_key | proxy_secret | generic_secret
		label := strings.TrimSpace(payload.Label)
		if label == "" {
			label = rec.Label
		}
		var vaultRef string
		if useExisting {
			if existingRef == "" || !vault.IsValidVaultRef(existingRef) || vault.IsEphemeralVaultRef(existingRef) {
				return SecretPromptState{}, fmt.Errorf("%w: existingRef must be a valid permanent vault:// handle", ErrInvalidInput)
			}
			if prefix := strings.TrimSpace(rec.VaultPrefix); prefix != "" && !strings.HasPrefix(existingRef, prefix) {
				return SecretPromptState{}, fmt.Errorf("%w: existingRef %q must match required scope %q", ErrInvalidInput, existingRef, prefix)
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
	resolved = true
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
	case "subscription_url":
		return vault.ScopeSub, vault.KindSubscriptionURL
	case "probe_secret":
		return vault.ScopeProbe, vault.KindProbeSecret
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
		timeout = defaultContinuationTimeout
	}
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	m.activeRunSeq++
	ar := &activeRun{
		id:             contID,
		sessionID:      rec.SessionID,
		isContinuation: true,
		createdSeq:     m.activeRunSeq,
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
	releaseSem, semErr := m.acquireSessionRunSem(ctx, rec.SessionID)
	if semErr != nil {
		if errors.Is(semErr, context.Canceled) && !m.isClosed() {
			m.emit("agent:stream", StreamEvent{
				SessionID:  rec.SessionID,
				RunID:      ar.id,
				EventType:  "aborted",
				StopReason: "aborted",
			})
		}
		return
	}
	defer releaseSem()
	if m.isClosed() {
		return
	}

	cfg := m.cfg.Get()
	sessionID := rec.SessionID
	var providerID, modelID string
	var sessionHostIDs []string
	var lastUserPrompt string
	if sess, err := m.store.GetChatSession(ctx, sessionID); err == nil {
		providerID = sess.ProviderID
		modelID = sess.ModelID
		_ = json.Unmarshal([]byte(sess.HostIDsJSON), &sessionHostIDs)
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
		if errors.Is(err, context.Canceled) && !m.isClosed() {
			m.emit("agent:stream", StreamEvent{
				SessionID:  sessionID,
				RunID:      ar.id,
				EventType:  "aborted",
				StopReason: "aborted",
			})
		}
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

	m.runContinuationToolLoop(
		ctx,
		ar,
		sessionID,
		providerID,
		modelID,
		sessionHostIDs,
		assistantMsg,
		llmMsgs,
		start,
		func() string { return m.buildPostSecretFallbackSummary(replyLocale, st) },
	)
}

func (m *Manager) runContinuationToolLoop(
	ctx context.Context,
	ar *activeRun,
	sessionID, providerID, modelID string,
	sessionHostIDs []string,
	assistantMsg store.ChatMessageRecord,
	llmMsgs []LLMMessage,
	start time.Time,
	fallbackFn func() string,
) {
	var textAccum strings.Builder
	var parts []UIMessagePart
	var totalUsage TokenUsage
	finalProvider, finalModel := providerID, modelID
	var llmErr error
	pausedForHITL := false
	pausedForSecret := false

	usageSnapshot := func() *TokenUsage {
		if totalUsage.IsZero() {
			return nil
		}
		cp := totalUsage
		return &cp
	}

	persistMsg := func(persistCtx context.Context) {
		b, _ := json.Marshal(m.scrubPartsForPersistence(parts))
		assistantMsg.PartsJSON = string(b)
		assistantMsg.PlainText = m.scrubText(textAccum.String())
		assistantMsg.ProviderID = finalProvider
		assistantMsg.ModelID = finalModel
		assistantMsg.LatencyMs = time.Since(start).Milliseconds()
		if !totalUsage.IsZero() {
			if ub, uerr := json.Marshal(totalUsage); uerr == nil {
				assistantMsg.TokenUsageJSON = string(ub)
			}
		}
		_ = m.store.UpdateChatMessage(persistCtx, m.vault, assistantMsg)
	}

	maxContinuationRounds := m.effectiveMaxContinuationRounds()
	var lastStopReason string
	truncated := false
	exhaustedToolRounds := false
	toolLoopBroken := false
	loopGuard := NewToolLoopGuard()
	var roundToolMsgIndices [][]int

	for round := 0; maxContinuationRounds <= 0 || round < maxContinuationRounds; round++ {
		if ctx.Err() != nil {
			llmErr = ctx.Err()
			break
		}
		if round >= longTurnCompactMinRound {
			compactOlderInTurnToolOutputs(
				llmMsgs,
				roundToolMsgIndices,
				longTurnCompactMinRound,
				longTurnKeepRecentRounds,
				longTurnOlderToolBudgetBytes,
			)
		}
		curCfg := m.currentSettings()
		tools := m.caps.ToolDefinitions(curCfg)
		textPartIdx := -1
		reasoningPartIdx := -1

		turnRes, err := m.llm.StreamWithFailover(
			ctx,
			curCfg,
			providerID,
			modelID,
			"chat",
			llmMsgs,
			tools,
			func(kind, delta string) {
				if delta == "" {
					return
				}
				cleanDelta := m.scrubText(delta)
				if kind == "reasoning" {
					if reasoningPartIdx < 0 {
						parts = append(parts, UIMessagePart{Type: "reasoning", Text: cleanDelta})
						reasoningPartIdx = len(parts) - 1
					} else {
						parts[reasoningPartIdx].Text += cleanDelta
					}
					m.emit("agent:stream", StreamEvent{
						SessionID: sessionID,
						RunID:     ar.id,
						MessageID: assistantMsg.ID,
						EventType: "part",
						Part:      &UIMessagePart{Type: "reasoning", Text: cleanDelta},
					})
					return
				}
				if kind != "text" {
					return
				}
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
		if !turnRes.Usage.IsZero() {
			totalUsage.Add(turnRes.Usage)
		}
		if err != nil {
			llmErr = err
			break
		}
		lastStopReason = turnRes.StopReason
		if turnRes.StopReason == "length" && hasMalformedToolCallArgs(turnRes.ToolCalls) {
			truncated = true
			break
		}
		if len(turnRes.ToolCalls) == 0 {
			if turnRes.StopReason == "length" {
				truncated = true
			}
			break
		}

		sanitizedToolCalls := make([]LLMToolCall, len(turnRes.ToolCalls))
		for i, tc := range turnRes.ToolCalls {
			stc := tc
			var rawArgs map[string]any
			if json.Unmarshal([]byte(tc.Arguments), &rawArgs) == nil && rawArgs != nil {
				cleanArgs := sanitizeToolCallArgs(m.vault, tc.Name, rawArgs)
				if b, merr := json.Marshal(cleanArgs); merr == nil {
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

		roundRecords := make([]ToolRoundRecord, 0, len(turnRes.ToolCalls))
		msgIndices := make([]int, 0, len(turnRes.ToolCalls))
		for i, tc := range turnRes.ToolCalls {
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

			outcome, toolErr := m.caps.ExecuteTool(ctx, sessionID, ar.id, sessionHostIDs, tc)
			parts[callIdx].DurationMs = outcome.DurationMs
			parts[callIdx].ReadOnly = outcome.ReadOnly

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
				Status:     parts[callIdx].Status,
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

			var resBytes []byte
			var toolResultContent string
			if canonicalToolName(tc.Name) == "flow_inspect" {
				resBytes, _ = json.Marshal(m.vault.ScrubSourceAny(resPayload))
				toolResultContent = boundToolResultForLLM(m.vault.ScrubSourceCode(string(resBytes)), maxLLMToolResultRunes)
			} else {
				resBytes, _ = json.Marshal(m.scrubAny(resPayload))
				toolResultContent = boundToolResultForLLM(m.scrubText(string(resBytes)), maxLLMToolResultRunes)
			}
			llmMsgs = append(llmMsgs, LLMMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    toolResultContent,
			})
			msgIndices = append(msgIndices, len(llmMsgs)-1)
			roundRecords = append(roundRecords, ToolRoundRecord{
				ToolName:   tc.Name,
				ArgsJSON:   sanitizedToolCalls[i].Arguments,
				ResultText: toolResultContent,
				IsError:    toolErr != nil,
			})
		}

		persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
		persistMsg(persistCtx)
		persistCancel()
		if pausedForHITL || pausedForSecret {
			break
		}
		roundToolMsgIndices = append(roundToolMsgIndices, msgIndices)
		decision := loopGuard.RecordRound(roundRecords)
		if decision.Action == LoopGuardHardBreak {
			toolLoopBroken = true
			m.logEvent("warn", "agent.loop_guard", fmt.Sprintf("Continuation tool loop guard tripped (%s) at round %d; pausing with wrap-up", decision.Reason, round+1), nil)
			break
		}
		if maxContinuationRounds > 0 && round == maxContinuationRounds-1 {
			exhaustedToolRounds = true
			break
		}
		if decision.Action == LoopGuardSoftNudge && decision.Hint != "" && len(msgIndices) > 0 {
			lastIdx := msgIndices[len(msgIndices)-1]
			llmMsgs[lastIdx].Content = llmMsgs[lastIdx].Content + "\n\n" + decision.Hint
			m.logEvent("warn", "agent.loop_guard", fmt.Sprintf("Continuation tool loop guard soft nudge (%s) at round %d", decision.Reason, round+1), nil)
		}
	}

	if llmErr == nil && !pausedForHITL && !pausedForSecret && (exhaustedToolRounds || toolLoopBroken) {
		if ctx.Err() != nil {
			llmErr = ctx.Err()
		} else {
			curCfg := m.currentSettings()
			if len(roundToolMsgIndices) >= longTurnCompactMinRound {
				compactOlderInTurnToolOutputs(
					llmMsgs,
					roundToolMsgIndices,
					longTurnCompactMinRound,
					longTurnKeepRecentRounds,
					longTurnOlderToolBudgetBytes,
				)
			}
			wrapPrompt := maxToolRoundsWrapUpPrompt
			if toolLoopBroken {
				wrapPrompt = toolLoopWrapUpPrompt
			}
			wrapUpMsgs := append(append([]LLMMessage(nil), llmMsgs...), LLMMessage{
				Role:    "user",
				Content: wrapPrompt,
			})
			textPartIdx := -1
			reasoningPartIdx := -1
			wrapRes, wrapErr := m.llm.StreamWithFailover(
				ctx,
				curCfg,
				providerID,
				modelID,
				"chat",
				wrapUpMsgs,
				nil,
				func(kind, delta string) {
					if delta == "" {
						return
					}
					cleanDelta := m.scrubText(delta)
					if kind == "reasoning" {
						if reasoningPartIdx < 0 {
							parts = append(parts, UIMessagePart{Type: "reasoning", Text: cleanDelta})
							reasoningPartIdx = len(parts) - 1
						} else {
							parts[reasoningPartIdx].Text += cleanDelta
						}
						m.emit("agent:stream", StreamEvent{
							SessionID: sessionID,
							RunID:     ar.id,
							MessageID: assistantMsg.ID,
							EventType: "part",
							Part:      &UIMessagePart{Type: "reasoning", Text: cleanDelta},
						})
						return
					}
					if kind != "text" {
						return
					}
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
			if wrapRes.ProviderID != "" {
				finalProvider = wrapRes.ProviderID
				finalModel = wrapRes.ModelID
			}
			if !wrapRes.Usage.IsZero() {
				totalUsage.Add(wrapRes.Usage)
			}
			if wrapErr != nil && errors.Is(wrapErr, context.Canceled) {
				llmErr = wrapErr
			} else {
				truncated = true
				if toolLoopBroken {
					lastStopReason = StopReasonToolLoop
				} else if wrapRes.StopReason == "length" {
					lastStopReason = "length"
				} else {
					lastStopReason = "max_tool_rounds"
				}
			}
		}
	}

	if m.isClosed() {
		if strings.TrimSpace(textAccum.String()) == "" && len(parts) == 0 {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = m.store.DeleteChatMessage(cleanCtx, assistantMsg.ID)
			cleanCancel()
		}
		return
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer persistCancel()
		if strings.TrimSpace(textAccum.String()) == "" && len(parts) == 0 {
			_ = m.store.DeleteChatMessage(persistCtx, assistantMsg.ID)
		} else {
			persistMsg(persistCtx)
		}
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "aborted",
			StopReason: "aborted",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  time.Since(start).Milliseconds(),
			Usage:      usageSnapshot(),
		})
		return
	}

	if !pausedForHITL && !pausedForSecret && llmErr != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) && len(parts) > 0 {
		// Preserve partial streamed text/tool parts and emit explicit error instead of disguising a mid-stream failure as clean finish.
		persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer persistCancel()
		persistMsg(persistCtx)
		m.emit("agent:stream", StreamEvent{
			SessionID:  sessionID,
			RunID:      ar.id,
			MessageID:  assistantMsg.ID,
			EventType:  "error",
			StopReason: "error",
			ProviderID: finalProvider,
			ModelID:    finalModel,
			LatencyMs:  assistantMsg.LatencyMs,
			Error:      m.scrubText(llmErr.Error()),
			Usage:      usageSnapshot(),
		})
		return
	}

	if !pausedForHITL && !pausedForSecret && (errors.Is(ctx.Err(), context.DeadlineExceeded) || (llmErr != nil && len(parts) == 0) || (strings.TrimSpace(textAccum.String()) == "" && len(parts) == 0)) {
		fallback := fallbackFn()
		if len(parts) == 0 {
			textAccum.Reset()
			textAccum.WriteString(fallback)
			parts = []UIMessagePart{{Type: "text", Text: fallback}}
		} else {
			// Preserve already-executed tool-call/tool-result parts and append a fallback summary.
			if strings.TrimSpace(textAccum.String()) != "" {
				textAccum.WriteString("\n\n")
			}
			textAccum.WriteString(fallback)
			parts = append(parts, UIMessagePart{Type: "text", Text: fallback})
		}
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
	persistMsg(persistCtx)

	finalStopReason := "stop"
	switch {
	case pausedForHITL:
		finalStopReason = "waiting_hitl"
	case pausedForSecret:
		finalStopReason = "awaiting_secret_input"
	case toolLoopBroken:
		finalStopReason = StopReasonToolLoop
		truncated = true
	case truncated && lastStopReason == "length":
		finalStopReason = "length"
	case exhaustedToolRounds:
		finalStopReason = "max_tool_rounds"
		truncated = true
	}

	m.emit("agent:stream", StreamEvent{
		SessionID:  sessionID,
		RunID:      ar.id,
		MessageID:  assistantMsg.ID,
		EventType:  "finish",
		StopReason: finalStopReason,
		Truncated:  truncated,
		ProviderID: finalProvider,
		ModelID:    finalModel,
		LatencyMs:  assistantMsg.LatencyMs,
		Usage:      usageSnapshot(),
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
			return fmt.Sprintf("主机已创建，SSH 凭据已本地加密存入凭据保险箱（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("Host created and SSH credential encrypted into Credential Vault (%s).", st.VaultRef)
	case "host_credential_update":
		if isZh {
			return fmt.Sprintf("主机 SSH 凭据已更新并加密存入凭据保险箱（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("Host SSH credential rotated and stored in Credential Vault (%s).", st.VaultRef)
	case "connector_secret":
		if isZh {
			return fmt.Sprintf("外部服务连接器已注册并绑定本地加密密钥（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("External API connector registered and bound to Credential Vault (%s).", st.VaultRef)
	default:
		if isZh {
			return fmt.Sprintf("敏感凭据已本地加密存入凭据保险箱（%s）。", st.VaultRef)
		}
		return fmt.Sprintf("Secret encrypted into Credential Vault (%s).", st.VaultRef)
	}
}
