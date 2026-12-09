package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"routehelm/internal/store"
)

func isManagedHITLKind(kind string) bool {
	switch kind {
	case "sub_source_manage",
		"sub_node_manage",
		"sub_routing_save",
		"sub_profile_publish",
		"probe_hub_manage",
		"workflow_save",
		"custom_node_manage":
		return true
	default:
		return false
	}
}

func (r *CapabilityRegistry) createManagedHITLProposal(
	ctx context.Context,
	sessionID, runID, kind, summary, commandPreview string,
	payload map[string]any,
	extraResult map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.store == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("agent store unavailable for HITL approval")
	}

	// Unified PolicyEngine evaluation: L1 reversible ops honor auto_ops / smart session grant; L2 stays hard-gated!
	policyDec := EvaluateToolPolicy(PolicyRequest{
		Autonomy:  r.currentAutonomy(),
		SessionID: sessionID,
		ToolKind:  kind,
		Payload:   payload,
	}, r.hasSessionGrant)

	if policyDec.AutoExecute {
		var autoRes map[string]any
		var autoErr error
		switch kind {
		case "terminal_snippet_manage":
			if r.autoExecWave22Fn != nil {
				autoRes, autoErr = r.autoExecWave22Fn(ctx, kind, payload)
			}
		default:
			if r.autoExecManagedFn != nil {
				autoRes, autoErr = r.autoExecManagedFn(ctx, kind, payload)
			}
		}
		if autoRes != nil || autoErr != nil {
			if autoErr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, autoErr
			}
			out := map[string]any{
				"autoExecuted": true,
				"riskTier":     policyDec.Tier,
				"summary":      r.scrubText(summary),
			}
			for k, v := range extraResult {
				out[k] = v
			}
			for k, v := range autoRes {
				out[k] = v
			}
			return toolExecOutcome{
				Result:     r.sanitizeAgentResult(out),
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
	}

	approvalID := "hitl_" + uuid.NewString()[:12]
	scrubbedSummary := r.scrubText(summary)
	scrubbedCmd := r.scrubText(commandPreview)
	if payload != nil {
		payload["riskTier"] = policyDec.Tier
		if policyDec.Reason != "" {
			payload["riskReason"] = policyDec.Reason
		}
		payload["canGrantSessionHost"] = policyDec.CanGrantSessionHost
		if policyDec.GrantHostID != "" {
			payload["grantScope"] = policyDec.GrantHostID
		}
	}
	payloadBytes, _ := json.Marshal(r.scrubAny(payload))
	if _, err := r.store.UpsertHITLRequest(ctx, r.vault, store.AgentHITLRecord{
		ID:          approvalID,
		SessionID:   sessionID,
		RunID:       runID,
		Kind:        kind,
		Status:      "pending",
		Summary:     scrubbedSummary,
		PayloadJSON: string(payloadBytes),
		ExpiresAt:   time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339),
	}); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	var subPreview *SubscriptionPublishHITLPreview
	if payload != nil {
		if rawSP, ok := payload["subscriptionPreview"]; ok && rawSP != nil {
			if typed, ok2 := rawSP.(*SubscriptionPublishHITLPreview); ok2 && typed != nil {
				cp := *typed
				subPreview = &cp
			} else if typedVal, ok2 := rawSP.(SubscriptionPublishHITLPreview); ok2 {
				cp := typedVal
				subPreview = &cp
			} else if b, merr := json.Marshal(rawSP); merr == nil && string(b) != "null" {
				var parsed SubscriptionPublishHITLPreview
				if json.Unmarshal(b, &parsed) == nil {
					subPreview = &parsed
				}
			}
		}
	}
	state := &HITLState{
		ApprovalID:          approvalID,
		RunID:               runID,
		SessionID:           sessionID,
		Kind:                kind,
		Status:              "pending",
		Summary:             scrubbedSummary,
		RiskTier:            policyDec.Tier,
		RiskReason:          policyDec.Reason,
		CanGrantSessionHost: policyDec.CanGrantSessionHost,
		Command:             scrubbedCmd,
		SubscriptionPreview: subPreview,
	}
	part := &UIMessagePart{
		Type:                "approval-request",
		ApprovalID:          approvalID,
		ApprovalKind:        kind,
		Summary:             scrubbedSummary,
		Command:             scrubbedCmd,
		Risk:                "high",
		RiskTier:            policyDec.Tier,
		RiskReason:          policyDec.Reason,
		CanGrantSessionHost: policyDec.CanGrantSessionHost,
		ApprovalStatus:      "pending",
		SubscriptionPreview: subPreview,
	}
	res := map[string]any{
		"status":       "awaiting_approval",
		"approvalId":   approvalID,
		"approvalKind": kind,
		"summary":      scrubbedSummary,
	}
	for k, v := range extraResult {
		res[k] = v
	}
	return toolExecOutcome{
		Result:       r.sanitizeAgentResult(res),
		PendingHITL:  state,
		ApprovalPart: part,
		DurationMs:   time.Since(start).Milliseconds(),
	}, nil
}

func (m *Manager) executeApprovedManagedHITL(ctx context.Context, rec store.AgentHITLRecord) (map[string]any, error) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &payload); err != nil || payload == nil {
		return nil, fmt.Errorf("%w: malformed HITL payload for %s", ErrInvalidInput, rec.Kind)
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(payload, "action")))

	switch rec.Kind {
	case "sub_source_manage":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		switch action {
		case "save":
			srcObj, _ := payload["source"].(map[string]any)
			saved, err := m.subscriptionPort.SaveSource(ctx, srcObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "source": m.sanitizeAgentResult(saved)}, nil
		case "delete":
			sid := stringArg(payload, "sourceId")
			if err := m.subscriptionPort.DeleteSource(ctx, sid); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "sourceId": sid}, nil
		case "sync":
			sid := stringArg(payload, "sourceId")
			res, err := m.subscriptionPort.SyncSource(ctx, sid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "synced", "action": "sync", "result": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_source_manage action %q", ErrInvalidInput, action)
		}

	case "sub_node_manage":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		switch action {
		case "update_tier":
			node, err := m.subscriptionPort.UpdateNodeTier(ctx, stringArg(payload, "nodeId"), stringArg(payload, "tier"), boolArg(payload, "confirmStrict"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "updated", "action": "update_tier", "node": m.sanitizeAgentResult(node)}, nil
		case "set_primary":
			nodes, err := m.subscriptionPort.SetHostPrimaryNode(ctx, stringArg(payload, "hostId"), stringArg(payload, "nodeId"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "updated", "action": "set_primary", "result": m.sanitizeAgentResult(nodes)}, nil
		case "set_enabled":
			node, err := m.subscriptionPort.UpdateNodeTier(ctx, stringArg(payload, "nodeId"), stringArg(payload, "tier"), false)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			enabled := boolArg(payload, "enabled")
			return map[string]any{
				"status":     "updated",
				"action":     "set_enabled",
				"enabled":    enabled,
				"nodeStatus": nonEmptyStr(stringArg(payload, "status"), ternaryStr(enabled, "active", "disabled")),
				"node":       m.sanitizeAgentResult(node),
			}, nil
		case "set_detour":
			nid := stringArg(payload, "nodeId")
			detourID := stringArg(payload, "detourNodeId")
			var baseNode map[string]any
			if ov, oerr := m.subscriptionPort.GetOverview(ctx); oerr == nil {
				if found := findNodeInOverview(ov, nid); found != nil {
					baseNode = cloneStringAnyMap(found)
				}
			}
			if baseNode == nil {
				return nil, fmt.Errorf("proxy node %q not found in node pool", nid)
			}
			proto := strings.ToLower(strings.TrimSpace(stringArg(baseNode, "protocol")))
			curTier := strings.ToLower(strings.TrimSpace(stringArg(baseNode, "tier")))
			curStatus := strings.ToLower(strings.TrimSpace(stringArg(baseNode, "status")))
			if isPlaintextResidentialProto(proto) && detourID == "" && curTier != "disabled" && curStatus != "disabled" {
				return nil, fmt.Errorf("EXIT_RELAY_GUARD: active %s residential node %q requires an encrypted detour relay", proto, nid)
			}
			baseNode["detourNodeId"] = detourID
			if ipq := strings.TrimSpace(stringArg(payload, "ipQualitySummary")); ipq != "" {
				baseNode["ipQualitySummary"] = ipq
			}
			saved, err := m.subscriptionPort.SaveNode(ctx, baseNode)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{
				"status":       "updated",
				"action":       "set_detour",
				"nodeId":       nid,
				"detourNodeId": detourID,
				"node":         m.sanitizeAgentResult(saved),
			}, nil
		case "save":
			nodeObj, _ := payload["node"].(map[string]any)
			saved, err := m.saveOrPromoteSubNode(ctx, nodeObj, boolArg(payload, "confirmStrict"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "node": m.sanitizeAgentResult(saved)}, nil
		case "delete":
			nid := stringArg(payload, "nodeId")
			if err := m.subscriptionPort.DeleteNode(ctx, nid); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "nodeId": nid}, nil
		case "import_uri":
			rawText := stringArg(payload, "rawText")
			vaultRef := stringArg(payload, "rawTextVaultRef")
			if vaultRef != "" && m.vault != nil {
				sp, _, rerr := m.vault.Resolve(ctx, vaultRef)
				if rerr != nil {
					return nil, fmt.Errorf("failed to resolve stashed URI import payload: %w", rerr)
				}
				rawText = sp.Secret
			}
			reqTier := strings.ToLower(strings.TrimSpace(stringArg(payload, "defaultTier")))
			if reqTier == "" {
				reqTier = "proxy"
			}
			baseImportTier := reqTier
			if baseImportTier != "proxy" && baseImportTier != "download" {
				baseImportTier = "proxy"
			}
			res, err := m.subscriptionPort.ImportNodesFromText(ctx, map[string]any{
				"rawText":     rawText,
				"defaultTier": baseImportTier,
				"namePrefix":  stringArg(payload, "namePrefix"),
			})
			rawText = ""
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			if vaultRef != "" && m.vault != nil {
				_ = m.vault.Delete(context.Background(), vaultRef)
			}
			wantDetour := strings.TrimSpace(stringArg(payload, "detourNodeId"))
			wantIPQ := strings.TrimSpace(stringArg(payload, "ipQualitySummary"))
			confirmStrict := boolArg(payload, "confirmStrict")
			if res != nil && (reqTier == "quality" || reqTier == "strict" || wantDetour != "" || wantIPQ != "") {
				importedNodes := extractMapSlice(res, "nodes")
				updatedNodes := make([]map[string]any, 0, len(importedNodes))
				for _, impNode := range importedNodes {
					cur := cloneStringAnyMap(impNode)
					nid := stringArg(cur, "id")
					proto := strings.ToLower(strings.TrimSpace(stringArg(cur, "protocol")))
					needSave := false
					if wantIPQ != "" && stringArg(cur, "ipQualitySummary") == "" {
						cur["ipQualitySummary"] = wantIPQ
						needSave = true
					}
					if wantDetour != "" && stringArg(cur, "detourNodeId") != wantDetour {
						cur["detourNodeId"] = wantDetour
						needSave = true
					} else if isPlaintextResidentialProto(proto) && stringArg(cur, "detourNodeId") == "" {
						cur["detourNodeId"] = "__relay_group__"
						needSave = true
					}
					if needSave && nid != "" {
						if saved, serr := m.subscriptionPort.SaveNode(ctx, cur); serr == nil && saved != nil {
							cur = saved
						}
					}
					if (reqTier == "quality" || reqTier == "strict") && nid != "" {
						if promoted, perr := m.subscriptionPort.UpdateNodeTier(ctx, nid, reqTier, confirmStrict); perr == nil && promoted != nil {
							cur = promoted
						}
					}
					updatedNodes = append(updatedNodes, cur)
				}
				if len(updatedNodes) > 0 {
					res["nodes"] = updatedNodes
				}
			}
			return map[string]any{"status": "imported", "action": "import_uri", "result": m.sanitizeAgentResult(res)}, nil
		case "upsert_nodes", "batch_import":
			rawItems := extractMapSlice(payload, "nodes")
			if len(rawItems) == 0 {
				return nil, fmt.Errorf("%w: upsert_nodes payload has no nodes", ErrInvalidInput)
			}
			stashSet := map[string]bool{}
			for _, s := range stringSliceArg(payload, "stashVaultRefs") {
				stashSet[s] = true
			}
			topConfirmStrict := boolArg(payload, "confirmStrict")
			savedList := make([]map[string]any, 0, len(rawItems))
			for idx, item := range rawItems {
				confirmStrict := topConfirmStrict || boolArg(item, "confirmStrict")
				nodeCopy := cloneStringAnyMap(item)
				delete(nodeCopy, "confirmStrict")
				saved, serr := m.saveOrPromoteSubNode(ctx, nodeCopy, confirmStrict)
				if serr != nil {
					// Clean up unpersisted stash refs from idx onwards on failure
					if m.vault != nil {
						for j := idx; j < len(rawItems); j++ {
							ref := stringArg(rawItems[j], "secretRef")
							if stashSet[ref] {
								_ = m.vault.Delete(context.Background(), ref)
							}
						}
					}
					return nil, errors.New(m.scrubText(serr.Error()))
				}
				savedList = append(savedList, saved)
			}
			return map[string]any{
				"status":        "imported",
				"action":        "upsert_nodes",
				"importedCount": len(savedList),
				"nodes":         m.sanitizeAgentResult(savedList),
			}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_node_manage action %q", ErrInvalidInput, action)
		}

	case "sub_routing_save":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		switch action {
		case "delete":
			id := stringArg(payload, "id")
			if err := m.subscriptionPort.DeleteRoutingProfile(ctx, id); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "id": id}, nil
		case "patch":
			id := nonEmptyStr(stringArg(payload, "id"), "rp_official_tiered")
			patchMap, _ := payload["patch"].(map[string]any)
			saved, err := m.applyApprovedRoutingPatch(ctx, id, patchMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{
				"status":  "patched",
				"action":  "patch",
				"id":      id,
				"profile": m.sanitizeAgentResult(saved),
			}, nil
		default:
			profObj, _ := payload["profile"].(map[string]any)
			saved, err := m.subscriptionPort.SaveRoutingProfile(ctx, profObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "profile": m.sanitizeAgentResult(saved)}, nil
		}

	case "sub_profile_publish":
		if m.subscriptionPort == nil {
			return nil, errors.New("subscription manager unavailable")
		}
		pid := stringArg(payload, "profileId")
		switch action {
		case "save":
			profObj, _ := payload["profile"].(map[string]any)
			saved, err := m.subscriptionPort.SaveSubscriptionProfile(ctx, profObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "profile": m.sanitizeAgentResult(saved)}, nil
		case "delete":
			if err := m.subscriptionPort.DeleteSubscriptionProfile(ctx, pid); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "profileId": pid}, nil
		case "init_host":
			res, err := m.subscriptionPort.InitPublishHost(ctx, stringArg(payload, "hostId"), stringArg(payload, "remoteDir"), stringArg(payload, "publicBaseUrl"), boolArg(payload, "confirmed"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "initialized", "action": "init_host", "result": m.sanitizeAgentResult(res)}, nil
		case "publish":
			if overrides, ok := payload["profileOverrides"].(map[string]any); ok && len(overrides) > 0 {
				merged := map[string]any{"id": pid}
				if ov, oerr := m.subscriptionPort.GetOverview(ctx); oerr == nil && ov != nil {
					for _, cand := range extractMapSlice(ov, "subscriptionProfiles") {
						if strings.EqualFold(stringArg(cand, "id"), pid) {
							for k, v := range cand {
								merged[k] = v
							}
							break
						}
					}
				}
				for k, v := range overrides {
					merged[k] = v
				}
				merged["id"] = pid
				if _, serr := m.subscriptionPort.SaveSubscriptionProfile(ctx, merged); serr != nil {
					return nil, errors.New(m.scrubText(serr.Error()))
				}
			}
			res, err := m.subscriptionPort.PublishSubscription(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			sanitized := m.sanitizeAgentResult(res)
			delivery := buildSanitizedSubDelivery(pid, res)
			out := map[string]any{
				"status":   "published",
				"action":   "publish",
				"delivery": m.sanitizeAgentResult(delivery),
				"result":   sanitized,
			}
			for k, v := range delivery {
				out[k] = v
			}
			return out, nil
		case "rotate_token":
			res, err := m.subscriptionPort.RotatePublishToken(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			sanitized := m.sanitizeAgentResult(res)
			delivery := buildSanitizedSubDelivery(pid, res)
			out := map[string]any{
				"status":   "rotated",
				"action":   "rotate_token",
				"delivery": m.sanitizeAgentResult(delivery),
				"result":   sanitized,
			}
			for k, v := range delivery {
				out[k] = v
			}
			return out, nil
		case "revoke":
			res, err := m.subscriptionPort.RevokeSubscription(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "revoked", "action": "revoke", "result": m.sanitizeAgentResult(res)}, nil
		case "export_local":
			res, err := m.subscriptionPort.ExportLocalSubscription(ctx, pid, stringArg(payload, "destPath"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			sanitized := m.sanitizeAgentResult(res)
			delivery := buildSanitizedSubDelivery(pid, res)
			out := map[string]any{
				"status":   "exported",
				"action":   "export_local",
				"delivery": m.sanitizeAgentResult(delivery),
				"result":   sanitized,
			}
			for k, v := range delivery {
				out[k] = v
			}
			return out, nil
		case "test_connectivity":
			connPort, ok := m.subscriptionPort.(SubscriptionConnectivityPort)
			if !ok {
				return nil, errors.New("subscription connectivity tester unavailable")
			}
			res, err := connPort.TestProfileConnectivity(ctx, pid)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "tested", "action": "test_connectivity", "profileId": pid, "connectivity": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported sub_profile_publish action %q", ErrInvalidInput, action)
		}

	case "probe_hub_manage":
		if m.probeHubPort == nil {
			return nil, errors.New("probe hub manager unavailable")
		}
		switch action {
		case "connect_cfsm":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor panel connector unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.ConnectCFServerMonitor(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "connected", "action": "connect_cfsm", "result": m.sanitizeAgentResult(res)}, nil
		case "apply_theme":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor theme applier unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.ApplyCFSMTheme(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "applied", "action": "apply_theme", "result": m.sanitizeAgentResult(res)}, nil
		case "adopt_panel_server":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor server adoption unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.AdoptPanelServer(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "adopted", "action": "adopt_panel_server", "result": m.sanitizeAgentResult(res)}, nil
		case "deploy_cfsm":
			cfsm, ok := m.probeHubPort.(CFSMProbeHubPort)
			if !ok {
				return nil, errors.New("CF-Server-Monitor deployer unavailable")
			}
			reqMap, _ := payload["request"].(map[string]any)
			res, err := cfsm.DeployCFServerMonitor(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_cfsm", "result": m.sanitizeAgentResult(res)}, nil
		case "save_config":
			cfgMap, _ := payload["config"].(map[string]any)
			res, err := m.probeHubPort.SaveHubConfig(ctx, cfgMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save_config", "hub": m.sanitizeAgentResult(res)}, nil
		case "deploy_cloudflare":
			reqMap, _ := payload["request"].(map[string]any)
			res, err := m.probeHubPort.DeployCloudflareHub(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_cloudflare", "result": m.sanitizeAgentResult(res)}, nil
		case "deploy_host":
			reqMap, _ := payload["request"].(map[string]any)
			res, err := m.probeHubPort.DeployHostHub(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_host", "result": m.sanitizeAgentResult(res)}, nil
		case "deploy_probes":
			reqMap, _ := payload["request"].(map[string]any)
			res, err := m.probeHubPort.DeployProbeToHosts(ctx, reqMap)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deployed", "action": "deploy_probes", "result": m.sanitizeAgentResult(res)}, nil
		case "rotate_tokens":
			res, err := m.probeHubPort.RotateHubTokens(ctx, boolArg(payload, "confirm"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "rotated", "action": "rotate_tokens", "result": m.sanitizeAgentResult(res)}, nil
		case "reconnect":
			res, err := m.probeHubPort.ReconnectHub(ctx)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "reconnected", "action": "reconnect", "result": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported probe_hub_manage action %q", ErrInvalidInput, action)
		}

	case "workflow_save":
		if m.workflowManagePort == nil {
			return nil, errors.New("workflow manage port unavailable")
		}
		switch action {
		case "clone_template":
			res, err := m.workflowManagePort.CloneTemplate(ctx, stringArg(payload, "templateId"), stringArg(payload, "name"), stringSliceArg(payload, "targetHostIds"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "cloned", "action": "clone_template", "workflow": m.sanitizeAgentResult(res)}, nil
		case "save":
			defObj, _ := payload["definition"].(map[string]any)
			if verr := validateRunbookNodesInDefinition(m.scrubText, defObj); verr != nil {
				return nil, verr
			}
			if herr := validateWorkflowHostBindings(ctx, m.store, m.scrubText, defObj, true); herr != nil {
				return nil, herr
			}
			res, err := m.workflowManagePort.SaveWorkflow(ctx, defObj)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "saved", "action": "save", "workflow": m.sanitizeAgentResult(res)}, nil
		case "set_cron":
			res, err := m.workflowManagePort.SetCronEnabled(ctx, stringArg(payload, "workflowId"), stringArg(payload, "cronExpr"), boolArg(payload, "cronEnabled"))
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "updated", "action": "set_cron", "workflow": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported workflow_save action %q", ErrInvalidInput, action)
		}

	case "custom_node_manage":
		if m.workflowManagePort == nil {
			return nil, errors.New("workflow manage port unavailable")
		}
		id := stringArg(payload, "id")
		switch action {
		case "delete":
			if err := m.workflowManagePort.DeleteCustomNode(ctx, id); err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "deleted", "action": "delete", "id": id}, nil
		case "reset_official":
			res, err := m.workflowManagePort.ResetOfficialCustomNode(ctx, id)
			if err != nil {
				return nil, errors.New(m.scrubText(err.Error()))
			}
			return map[string]any{"status": "reset", "action": "reset_official", "customNode": m.sanitizeAgentResult(res)}, nil
		default:
			return nil, fmt.Errorf("%w: unsupported custom_node_manage action %q", ErrInvalidInput, action)
		}

	default:
		return nil, fmt.Errorf("%w: unsupported Wave 21 HITL kind %q", ErrInvalidInput, rec.Kind)
	}
}

func (m *Manager) cleanupRejectedManagedHITL(rec store.AgentHITLRecord) {
	if rec.Kind != "sub_node_manage" || m.vault == nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(rec.PayloadJSON), &payload); err == nil && payload != nil {
		if ref := stringArg(payload, "rawTextVaultRef"); ref != "" {
			_ = m.vault.Delete(context.Background(), ref)
		}
		for _, ref := range stringSliceArg(payload, "stashVaultRefs") {
			if strings.TrimSpace(ref) != "" {
				_ = m.vault.Delete(context.Background(), strings.TrimSpace(ref))
			}
		}
	}
}

func (m *Manager) saveOrPromoteSubNode(ctx context.Context, nodeObj map[string]any, confirmStrict bool) (map[string]any, error) {
	if nodeObj == nil {
		return nil, errors.New("node object cannot be nil")
	}
	wantTier := strings.ToLower(strings.TrimSpace(stringArg(nodeObj, "tier")))
	if wantTier != "strict" {
		return m.subscriptionPort.SaveNode(ctx, nodeObj)
	}
	if !confirmStrict {
		return nil, errors.New("STRICT_CONFIRM_REQUIRED: promoting node to strict tier requires confirmStrict=true")
	}
	// Check if already persisted in strict tier; otherwise SaveNode first in quality tier, then promote via UpdateNodeTier!
	nodeID := strings.TrimSpace(stringArg(nodeObj, "id"))
	alreadyStrict := false
	if nodeID != "" {
		if ov, oerr := m.subscriptionPort.GetOverview(ctx); oerr == nil {
			if existing := findNodeInOverview(ov, nodeID); existing != nil && strings.EqualFold(stringArg(existing, "tier"), "strict") {
				alreadyStrict = true
			}
		}
	}
	if alreadyStrict {
		return m.subscriptionPort.SaveNode(ctx, nodeObj)
	}
	initialCopy := cloneStringAnyMap(nodeObj)
	initialCopy["tier"] = "quality"
	saved, err := m.subscriptionPort.SaveNode(ctx, initialCopy)
	if err != nil {
		return nil, err
	}
	savedID := nonEmptyStr(stringArg(saved, "id"), nodeID)
	if savedID == "" {
		return saved, nil
	}
	promoted, perr := m.subscriptionPort.UpdateNodeTier(ctx, savedID, "strict", true)
	if perr != nil {
		return nil, perr
	}
	return promoted, nil
}
