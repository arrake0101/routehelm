package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"routehelm/internal/vault"
)

func (r *CapabilityRegistry) execSubOverviewRead(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}

	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	if action != "" && action != "overview" && action != "test_connectivity" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_overview_read action %q (must be overview|test_connectivity)", action)
	}

	if action == "test_connectivity" {
		pid := nonEmptyStr(
			stringArg(args, "profileId"),
			nonEmptyStr(stringArg(args, "testConnectivityProfileId"), stringArg(args, "id")),
		)
		if pid == "" {
			if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
				for _, m := range extractMapSlice(ov, "subscriptionProfiles", "profiles") {
					if cand := stringArg(m, "id"); cand != "" {
						pid = cand
						break
					}
				}
			}
		}
		if pid == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: profileId is required for test_connectivity")
		}
		connPort, ok := r.subscriptionPort.(SubscriptionConnectivityPort)
		if !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("subscription connectivity tester unavailable")
		}
		connRes, cerr := connPort.TestProfileConnectivity(ctx, pid)
		if cerr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(cerr.Error()))
		}
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"profileId":    pid,
				"connectivity": connRes,
			}),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	overview, err := r.subscriptionPort.GetOverview(ctx)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	out := make(map[string]any, len(overview)+2)
	for k, v := range overview {
		out[k] = v
	}

	if simTarget := strings.TrimSpace(stringArg(args, "simulateTarget")); simTarget != "" {
		if utf8.RuneCountInString(simTarget) > 256 || strings.ContainsAny(simTarget, "\r\n\x00") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: simulateTarget must be <=256 chars with no control characters")
		}
		qType := strings.ToUpper(strings.TrimSpace(stringArg(args, "simulateQueryType")))
		if qType == "" {
			qType = "A"
		}
		switch qType {
		case "A", "AAAA", "HTTPS", "QUIC":
		default:
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: unsupported simulateQueryType %q (must be A|AAAA|HTTPS|QUIC)", qType)
		}
		rpID := nonEmptyStr(stringArg(args, "routingProfileId"), "rp_official_tiered")
		routePort := r.resolveSubRouteTestPort()
		if routePort == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("subscription route tester unavailable")
		}
		simRes, serr := routePort.SimulateRoute(ctx, map[string]any{
			"routingProfileId": rpID,
			"target":           simTarget,
			"queryType":        qType,
		})
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
		}
		out["routeSimulation"] = simRes
	}

	if connPID := strings.TrimSpace(stringArg(args, "testConnectivityProfileId")); connPID != "" {
		connPort, ok := r.subscriptionPort.(SubscriptionConnectivityPort)
		if !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("subscription connectivity tester unavailable")
		}
		connRes, cerr := connPort.TestProfileConnectivity(ctx, connPID)
		if cerr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(cerr.Error()))
		}
		out["connectivity"] = connRes
	}

	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(out),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSubPreviewCompile(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	profileID := stringArg(args, "profileId")
	if profileID == "" {
		profileID = stringArg(args, "id")
	}
	if profileID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required")
	}
	res, err := r.subscriptionPort.PreviewCompile(ctx, profileID)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(err.Error()))
	}
	enriched := make(map[string]any, len(res)+1)
	for k, v := range res {
		enriched[k] = v
	}
	if summary := r.buildSubscriptionHITLPreview(ctx, "preview", profileID, nil, res); summary != nil {
		enriched["assemblySummary"] = summary
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(enriched),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSubSourceManage(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	switch action {
	case "save":
		// Reject any raw plaintext URL parameter to enforce zero-trust Vault capture.
		if rawURL := stringArg(args, "url"); rawURL != "" {
			return toolExecOutcome{
				Result: map[string]any{
					"status":          "needs_secret",
					"recommendedTool": "vault_request_secret",
					"secretKind":      "subscription_url",
					"message":         "Never pass plaintext subscription URLs directly. Call vault_request_secret(kind=\"subscription_url\", label=\"...\") first, then pass the returned vault://sub/* handle in urlSecretRef.",
				},
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		sourceID := stringArg(args, "id")
		if sourceID == "" {
			sourceID = stringArg(args, "sourceId")
		}
		name := stringArg(args, "name")
		if name == "" && sourceID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: name is required when creating a subscription source")
		}
		defaultTier := strings.ToLower(strings.TrimSpace(stringArg(args, "defaultTier")))
		if defaultTier == "" {
			defaultTier = "proxy"
		}
		if defaultTier != "proxy" && defaultTier != "download" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: external subscription source defaultTier %q forbidden (must be proxy or download; strict is strictly disallowed)", defaultTier)
		}
		urlRef := strings.TrimSpace(stringArg(args, "urlSecretRef"))
		if urlRef == "" && sourceID == "" {
			return toolExecOutcome{
				Result: map[string]any{
					"status":          "needs_secret",
					"recommendedTool": "vault_request_secret",
					"secretKind":      "subscription_url",
					"label":           "Subscription URL (" + name + ")",
					"message":         "Subscription URL secret handle is missing. Call vault_request_secret(kind=\"subscription_url\") to collect the URL locally into Vault (vault://sub/*), then retry sub_source_manage with urlSecretRef.",
				},
				DurationMs: time.Since(start).Milliseconds(),
			}, nil
		}
		if urlRef != "" && (!vault.IsValidVaultRef(urlRef) || !vault.HasScopePrefix(urlRef, vault.ScopeSub)) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: urlSecretRef must be an opaque vault://sub/* handle (plaintext URLs and cross-scope handles are forbidden)")
		}
		sourceObj := map[string]any{
			"id":                 sourceID,
			"name":               name,
			"urlSecretRef":       urlRef,
			"userAgent":          stringArg(args, "userAgent"),
			"syncCron":           stringArg(args, "syncCron"),
			"filterIncludeRegex": stringArg(args, "filterIncludeRegex"),
			"filterExcludeRegex": stringArg(args, "filterExcludeRegex"),
			"namePrefix":         stringArg(args, "namePrefix"),
			"defaultTier":        defaultTier,
		}
		summary := fmt.Sprintf("Save external subscription source %q (defaultTier=%s)", nonEmptyStr(name, sourceID), defaultTier)
		cmd := fmt.Sprintf("sub_source_manage save name=%q defaultTier=%s urlSecretRef=%s", nonEmptyStr(name, sourceID), defaultTier, nonEmptyStr(urlRef, "(keep)"))
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_source_manage", summary, cmd, map[string]any{
			"action": "save",
			"source": sourceObj,
		}, map[string]any{"action": "save", "defaultTier": defaultTier}, start)

	case "delete":
		sourceID := nonEmptyStr(stringArg(args, "sourceId"), stringArg(args, "id"))
		if sourceID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sourceId is required for delete")
		}
		summary := fmt.Sprintf("Delete external subscription source %q and clean up its imported nodes", sourceID)
		cmd := fmt.Sprintf("sub_source_manage delete sourceId=%s", sourceID)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_source_manage", summary, cmd, map[string]any{
			"action":   "delete",
			"sourceId": sourceID,
		}, map[string]any{"action": "delete", "sourceId": sourceID}, start)

	case "sync":
		sourceID := nonEmptyStr(stringArg(args, "sourceId"), stringArg(args, "id"))
		if sourceID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sourceId is required for sync")
		}
		summary := fmt.Sprintf("Sync external subscription source %q (diff pool & refresh quota)", sourceID)
		cmd := fmt.Sprintf("sub_source_manage sync sourceId=%s", sourceID)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_source_manage", summary, cmd, map[string]any{
			"action":   "sync",
			"sourceId": sourceID,
		}, map[string]any{"action": "sync", "sourceId": sourceID}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_source_manage action %q (must be save|delete|sync)", action)
	}
}

func (r *CapabilityRegistry) execSubNodeManage(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	switch action {
	case "update_tier":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		tier := strings.ToLower(strings.TrimSpace(stringArg(args, "tier")))
		if nodeID == "" || tier == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: update_tier requires nodeId and tier")
		}
		switch tier {
		case "strict", "quality", "proxy", "download", "disabled":
		default:
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: invalid node tier %q", tier)
		}
		confirmStrict := boolArg(args, "confirmStrict")
		allowExternalStrict := boolArg(args, "allowExternalStrict")
		if tier == "strict" && !confirmStrict {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("STRICT_CONFIRM_REQUIRED: promoting a node to strict tier requires confirmStrict=true and explicit user approval")
		}
		// Anti-contamination check: inspect node sourceType in overview when promoting to strict
		var nodeSourceType string
		if tier == "strict" {
			if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
				if rawNodes, ok := ov["nodes"].([]any); ok {
					for _, rn := range rawNodes {
						if nm, ok := rn.(map[string]any); ok && stringArg(nm, "id") == nodeID {
							nodeSourceType = strings.ToLower(stringArg(nm, "sourceType"))
							break
						}
					}
				} else if typedNodes, ok := ov["nodes"].([]map[string]any); ok {
					for _, nm := range typedNodes {
						if stringArg(nm, "id") == nodeID {
							nodeSourceType = strings.ToLower(stringArg(nm, "sourceType"))
							break
						}
					}
				}
			}
			if nodeSourceType == "subscription" && !allowExternalStrict {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("STRICT_GUARD_BLOCKED: node %q comes from an external subscription source and cannot be promoted to strict tier without explicit allowExternalStrict=true", nodeID)
			}
		}
		summary := fmt.Sprintf("Update node %q tier to %s", nodeID, tier)
		if tier == "strict" {
			summary = fmt.Sprintf("[STRICT TIER CONFIRM] Promote node %q to strict tier", nodeID)
		}
		cmd := fmt.Sprintf("sub_node_manage update_tier nodeId=%s tier=%s confirmStrict=%t", nodeID, tier, confirmStrict)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action":        "update_tier",
			"nodeId":        nodeID,
			"tier":          tier,
			"confirmStrict": confirmStrict,
		}, map[string]any{"action": "update_tier", "nodeId": nodeID, "tier": tier}, start)

	case "set_primary":
		hostID := stringArg(args, "hostId")
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if hostID == "" || nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: set_primary requires hostId and nodeId")
		}
		summary := fmt.Sprintf("Set node %q as primary protocol for host %q", nodeID, hostID)
		cmd := fmt.Sprintf("sub_node_manage set_primary hostId=%s nodeId=%s", hostID, nodeID)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action": "set_primary",
			"hostId": hostID,
			"nodeId": nodeID,
		}, map[string]any{"action": "set_primary", "hostId": hostID, "nodeId": nodeID}, start)

	case "set_enabled":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: set_enabled requires nodeId")
		}
		enabled := boolArg(args, "enabled")
		if rawStatus := strings.ToLower(strings.TrimSpace(stringArg(args, "status"))); rawStatus != "" {
			switch rawStatus {
			case "active", "enabled":
				enabled = true
			case "disabled":
				enabled = false
			default:
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: set_enabled status must be active or disabled (got %q)", rawStatus)
			}
		}
		nextTier := "disabled"
		if enabled {
			explicitTier := strings.ToLower(strings.TrimSpace(stringArg(args, "tier")))
			if explicitTier != "" {
				switch explicitTier {
				case "strict":
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						errors.New("STRICT_CONFIRM_REQUIRED: use action=update_tier with confirmStrict=true to enable into strict tier")
				case "quality", "proxy", "download":
					nextTier = explicitTier
				default:
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("INVALID_ARGS: invalid active node tier %q", explicitTier)
				}
			} else {
				nextTier = "proxy"
				if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
					if existing := findNodeInOverview(ov, nodeID); existing != nil {
						curTier := strings.ToLower(strings.TrimSpace(stringArg(existing, "tier")))
						if curTier == "quality" || curTier == "proxy" || curTier == "download" {
							nextTier = curTier
						}
					}
				}
			}
		}
		nodeStatus := ternaryStr(enabled, "active", "disabled")
		summary := fmt.Sprintf("%s proxy node %q (status=%s, tier=%s)", ternaryStr(enabled, "Enable", "Disable"), nodeID, nodeStatus, nextTier)
		cmd := fmt.Sprintf("sub_node_manage set_enabled nodeId=%s status=%s tier=%s", nodeID, nodeStatus, nextTier)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action":  "set_enabled",
			"nodeId":  nodeID,
			"enabled": enabled,
			"status":  nodeStatus,
			"tier":    nextTier,
		}, map[string]any{"action": "set_enabled", "nodeId": nodeID, "enabled": enabled, "status": nodeStatus}, start)

	case "set_detour":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: set_detour requires nodeId")
		}
		_, hasDetourID := args["detourNodeId"]
		_, hasDetour := args["detour"]
		if !hasDetourID && !hasDetour {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: set_detour requires detourNodeId (\"none\" | \"__relay_group__\" | <nodeId>)")
		}
		rawDetour := strings.TrimSpace(nonEmptyStr(stringArg(args, "detourNodeId"), stringArg(args, "detour")))
		detourNodeID := normalizeSubDetourNodeID(rawDetour)
		if detourNodeID != "" && detourNodeID == nodeID {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: node cannot reference itself as detourNodeId")
		}
		if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
			if existing := findNodeInOverview(ov, nodeID); existing != nil {
				proto := strings.ToLower(strings.TrimSpace(stringArg(existing, "protocol")))
				curTier := strings.ToLower(strings.TrimSpace(stringArg(existing, "tier")))
				curStatus := strings.ToLower(strings.TrimSpace(stringArg(existing, "status")))
				if isPlaintextResidentialProto(proto) && detourNodeID == "" && curTier != "disabled" && curStatus != "disabled" {
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("EXIT_RELAY_GUARD: active %s residential node %q cannot dial direct without an encrypted detour relay (use \"__relay_group__\" or a transit nodeId)", proto, nodeID)
				}
			}
		}
		detourLabel := detourNodeID
		if detourLabel == "" {
			detourLabel = "none (direct)"
		}
		payloadMap := map[string]any{
			"action":       "set_detour",
			"nodeId":       nodeID,
			"detourNodeId": detourNodeID,
		}
		if ipq := strings.TrimSpace(stringArg(args, "ipQualitySummary")); ipq != "" {
			payloadMap["ipQualitySummary"] = ipq
		}
		summary := fmt.Sprintf("Set detour relay for proxy node %q to %s", nodeID, detourLabel)
		cmd := fmt.Sprintf("sub_node_manage set_detour nodeId=%s detourNodeId=%q", nodeID, detourLabel)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, payloadMap, map[string]any{
			"action":       "set_detour",
			"nodeId":       nodeID,
			"detourNodeId": detourNodeID,
		}, start)

	case "save":
		nodeObj, _ := args["node"].(map[string]any)
		if nodeObj == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: save requires node object")
		}
		for _, forbidden := range []string{"password", "proxyPassword", "proxy_password", "username", "proxyUsername", "proxy_username", "uuid", "secret", "passphrase", "privateKey", "private_key", "token", "obfsPassword", "obfs_password"} {
			if raw, exists := nodeObj[forbidden]; exists && strings.TrimSpace(fmt.Sprint(raw)) != "" {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("PLAINTEXT_SECRET_FORBIDDEN: node.%s cannot contain plaintext secrets in action=save; use action=upsert_nodes (which auto-stashes into vault://node/*) or pass a vault://node/* secretRef", forbidden)
			}
		}
		if secRef := stringArg(nodeObj, "secretRef"); secRef != "" {
			if !vault.IsValidVaultRef(secRef) || !vault.HasScopePrefix(secRef, vault.ScopeNode) {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("INVALID_ARGS: node.secretRef must be a valid vault://node/* handle")
			}
		}
		confirmStrict := boolArg(args, "confirmStrict")
		if strings.EqualFold(stringArg(nodeObj, "tier"), "strict") && !confirmStrict {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("STRICT_CONFIRM_REQUIRED: saving a node in strict tier requires confirmStrict=true")
		}
		nodeCopy := cloneStringAnyMap(nodeObj)
		if rawProto := stringArg(nodeCopy, "protocol"); rawProto != "" {
			normProto, perr := normalizeSubNodeProtocol(rawProto)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, perr
			}
			nodeCopy["protocol"] = normProto
			rawDetour := strings.TrimSpace(stringArg(nodeCopy, "detourNodeId"))
			if isPlaintextResidentialProto(normProto) {
				if isExplicitDirectDetour(rawDetour) && !strings.EqualFold(stringArg(nodeCopy, "tier"), "disabled") && !strings.EqualFold(stringArg(nodeCopy, "status"), "disabled") {
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("EXIT_RELAY_GUARD: active %s residential proxy node cannot dial direct without an encrypted detour relay", normProto)
				}
				if rawDetour == "" {
					nodeCopy["detourNodeId"] = "__relay_group__"
				} else {
					nodeCopy["detourNodeId"] = normalizeSubDetourNodeID(rawDetour)
				}
			} else if rawDetour != "" {
				nodeCopy["detourNodeId"] = normalizeSubDetourNodeID(rawDetour)
			}
		}
		if ipq := strings.TrimSpace(stringArg(args, "ipQualitySummary")); ipq != "" && stringArg(nodeCopy, "ipQualitySummary") == "" {
			nodeCopy["ipQualitySummary"] = ipq
		}
		nodeID := nonEmptyStr(stringArg(nodeCopy, "id"), stringArg(nodeCopy, "name"))
		summary := fmt.Sprintf("Save proxy node %q", nodeID)
		cmd := fmt.Sprintf("sub_node_manage save node=%s", nodeID)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action":        "save",
			"node":          nodeCopy,
			"confirmStrict": confirmStrict,
		}, map[string]any{"action": "save", "nodeId": nodeID}, start)

	case "delete":
		nodeID := nonEmptyStr(stringArg(args, "nodeId"), stringArg(args, "id"))
		if nodeID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: delete requires nodeId")
		}
		summary := fmt.Sprintf("Delete proxy node %q from node pool", nodeID)
		cmd := fmt.Sprintf("sub_node_manage delete nodeId=%s", nodeID)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, map[string]any{
			"action": "delete",
			"nodeId": nodeID,
		}, map[string]any{"action": "delete", "nodeId": nodeID}, start)

	case "import_uri":
		rawText := strings.TrimSpace(nonEmptyStr(stringArg(args, "rawText"), stringArg(args, "text")))
		if rawText == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: import_uri requires non-empty rawText")
		}
		// Immediately register URI credentials into Vault's ephemeral scrubber so LLM history,
		// HITL summaries, and error messages can never leak user:pass / UUIDs!
		hasResidentialURI := r.trackSecretsFromRawURIText(sessionID, rawText)

		defaultTier := strings.ToLower(strings.TrimSpace(stringArg(args, "defaultTier")))
		if defaultTier == "" {
			defaultTier = "proxy"
		}
		confirmStrict := boolArg(args, "confirmStrict")
		switch defaultTier {
		case "proxy", "download", "quality":
		case "strict":
			if !confirmStrict {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("STRICT_CONFIRM_REQUIRED: importing nodes directly into strict tier requires confirmStrict=true")
			}
		default:
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: import_uri defaultTier %q invalid (must be proxy, download, quality, or strict)", defaultTier)
		}
		rawDetour := strings.TrimSpace(nonEmptyStr(stringArg(args, "detourNodeId"), stringArg(args, "detour")))
		if hasResidentialURI && isExplicitDirectDetour(rawDetour) {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("EXIT_RELAY_GUARD: http/socks residential proxy URIs cannot be imported with detour=none (plaintext direct-dial forbidden)")
		}
		effectiveDetour := normalizeSubDetourNodeID(rawDetour)
		if hasResidentialURI && effectiveDetour == "" {
			effectiveDetour = "__relay_group__"
		}
		ipQualitySummary := strings.TrimSpace(stringArg(args, "ipQualitySummary"))
		namePrefix := stringArg(args, "namePrefix")
		lineCount := 0
		for _, ln := range strings.Split(rawText, "\n") {
			if strings.TrimSpace(ln) != "" && !strings.HasPrefix(strings.TrimSpace(ln), "#") {
				lineCount++
			}
		}
		if lineCount == 0 {
			lineCount = 1
		}
		// Zero-trust: stash raw URI payload encrypted inside Vault instead of storing plaintext credentials in SQLite HITL payload!
		payloadMap := map[string]any{
			"action":        "import_uri",
			"defaultTier":   defaultTier,
			"confirmStrict": confirmStrict,
			"namePrefix":    namePrefix,
		}
		if effectiveDetour != "" {
			payloadMap["detourNodeId"] = effectiveDetour
		}
		if ipQualitySummary != "" {
			payloadMap["ipQualitySummary"] = ipQualitySummary
		}
		if r.vault != nil {
			meta, verr := r.vault.Store(ctx, vault.ScopeNode, "Pending URI Import Payload", vault.KindNodeSecret, vault.SecretPayload{
				Secret: rawText,
			})
			if verr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(verr.Error()))
			}
			payloadMap["rawTextVaultRef"] = meta.Ref
		} else {
			payloadMap["rawText"] = rawText
		}
		summary := fmt.Sprintf("Import %d proxy URI line(s) into node pool (defaultTier=%s; credentials stripped into Vault)", lineCount, defaultTier)
		if effectiveDetour != "" {
			summary = fmt.Sprintf("Import %d proxy URI line(s) into node pool (defaultTier=%s, detour=%s; credentials stripped into Vault)", lineCount, defaultTier, effectiveDetour)
		}
		cmd := fmt.Sprintf("sub_node_manage import_uri lines=%d defaultTier=%s detour=%q prefix=%q", lineCount, defaultTier, effectiveDetour, namePrefix)
		extra := map[string]any{
			"action":      "import_uri",
			"lineCount":   lineCount,
			"defaultTier": defaultTier,
		}
		if effectiveDetour != "" {
			extra["detourNodeId"] = effectiveDetour
		}
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, payloadMap, extra, start)

	case "upsert_nodes", "batch_import":
		return r.execSubNodeUpsertBatch(ctx, sessionID, runID, args, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_node_manage action %q", action)
	}
}

func (r *CapabilityRegistry) execSubProfilePublish(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	profileID := nonEmptyStr(stringArg(args, "profileId"), stringArg(args, "id"))

	switch action {
	case "save":
		profObj, _ := args["profile"].(map[string]any)
		if profObj == nil {
			// Allow flat profile arguments as convenience
			profObj = map[string]any{}
			for _, key := range []string{
				"id", "name", "targetFormat", "routingProfileId", "nodeFilter", "strictGuard",
				"regionAutoGroups", "remoteQuotaHeaderMode", "injectRemoteQuotaNodes",
				"publishMode", "publishHostId", "publicBaseUrl", "remoteDir", "fileSlug",
				"cloudflareConnectorId", "cloudflareWorkerName", "cloudflareCustomDomain",
			} {
				if v, ok := args[key]; ok {
					profObj[key] = v
				}
			}
		} else {
			// Clone shallowly and merge any top-level override fields when omitted in nested profile
			cloned := make(map[string]any, len(profObj)+10)
			for k, v := range profObj {
				cloned[k] = v
			}
			for _, key := range []string{
				"name", "targetFormat", "routingProfileId", "nodeFilter", "strictGuard",
				"regionAutoGroups", "remoteQuotaHeaderMode", "injectRemoteQuotaNodes",
				"publishMode", "publishHostId", "publicBaseUrl", "remoteDir", "fileSlug",
				"cloudflareConnectorId", "cloudflareWorkerName", "cloudflareCustomDomain",
			} {
				if _, exists := cloned[key]; !exists {
					if v, ok := args[key]; ok {
						cloned[key] = v
					}
				}
			}
			profObj = cloned
		}
		// Always honor top-level profileId/id when nested profile omits id so saves update in place instead of duplicating!
		if stringArg(profObj, "id") == "" && profileID != "" {
			profObj["id"] = profileID
		}
		explicitCustomDomain := normalizeCloudflareSubFields(profObj, args)
		if stringArg(profObj, "name") == "" && stringArg(profObj, "id") == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: save requires profile.name")
		}
		if stringArg(profObj, "targetFormat") == "" {
			if topTF := stringArg(args, "targetFormat"); topTF != "" {
				profObj["targetFormat"] = topTF
			}
		}
		if tf := strings.ToLower(strings.TrimSpace(stringArg(profObj, "targetFormat"))); tf != "" {
			switch tf {
			case "singbox_mobile", "singbox_desktop", "clash_mihomo", "uri_list":
				profObj["targetFormat"] = tf
			default:
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: unsupported targetFormat %q (must be singbox_mobile|singbox_desktop|clash_mihomo|uri_list)", tf)
			}
		}
		if pm := strings.ToLower(strings.TrimSpace(stringArg(profObj, "publishMode"))); pm != "" {
			switch pm {
			case "cloudflare_worker", "sftp_static", "local_export":
				profObj["publishMode"] = pm
			default:
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: unsupported publishMode %q (must be cloudflare_worker|sftp_static|local_export)", pm)
			}
		}
		// In cloudflare_worker mode, if the caller passed a custom publicBaseUrl (not *.workers.dev / placeholder)
		// without explicitly supplying cloudflareCustomDomain, promote it so custom domains never revert to workers.dev.
		if strings.EqualFold(stringArg(profObj, "publishMode"), "cloudflare_worker") && !explicitCustomDomain {
			if pubURL := stringArg(profObj, "publicBaseUrl"); isPromotableCloudflareCustomDomain(pubURL) {
				profObj["cloudflareCustomDomain"] = pubURL
			}
		}
		// Never allow plaintext token injection
		delete(profObj, "token")
		delete(profObj, "cfApiToken")
		label := nonEmptyStr(stringArg(profObj, "name"), stringArg(profObj, "id"))
		subPreview := r.buildSubscriptionHITLPreview(ctx, "save", stringArg(profObj, "id"), profObj, nil)
		summary := fmt.Sprintf("Save subscription publish profile %q", label)
		if subPreview != nil && len(subPreview.SummaryLines) > 0 {
			summary = fmt.Sprintf("Save subscription profile %q (%s)", label, strings.Join(subPreview.SummaryLines, " · "))
		}
		cmd := fmt.Sprintf("sub_profile_publish save name=%q mode=%s format=%s", label, nonEmptyStr(stringArg(profObj, "publishMode"), "sftp_static"), nonEmptyStr(stringArg(profObj, "targetFormat"), "singbox_mobile"))
		payload := map[string]any{
			"action":  "save",
			"profile": profObj,
		}
		extra := map[string]any{"action": "save", "name": label}
		if subPreview != nil {
			payload["subscriptionPreview"] = subPreview
			extra["subscriptionPreview"] = subPreview
		}
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, payload, extra, start)

	case "delete":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required for delete")
		}
		summary := fmt.Sprintf("Delete subscription profile %q", profileID)
		cmd := fmt.Sprintf("sub_profile_publish delete profileId=%s", profileID)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":    "delete",
			"profileId": profileID,
		}, map[string]any{"action": "delete", "profileId": profileID}, start)

	case "init_host":
		hostID := stringArg(args, "hostId")
		if hostID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: init_host requires hostId")
		}
		remoteDir := stringArg(args, "remoteDir")
		if strings.Contains(remoteDir, "..") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: remoteDir cannot contain path traversal (..)")
		}
		publicBaseURL := stringArg(args, "publicBaseUrl")
		confirmed := true
		if _, has := args["confirmed"]; has {
			confirmed = boolArg(args, "confirmed")
		}
		summary := fmt.Sprintf("Initialize static subscription publish host %q (Caddy /s/* read-only)", hostID)
		cmd := fmt.Sprintf("sub_profile_publish init_host hostId=%s remoteDir=%q baseUrl=%q", hostID, remoteDir, publicBaseURL)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":        "init_host",
			"hostId":        hostID,
			"remoteDir":     remoteDir,
			"publicBaseUrl": publicBaseURL,
			"confirmed":     confirmed,
		}, map[string]any{"action": "init_host", "hostId": hostID}, start)

	case "publish", "rotate_token", "revoke":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: profileId is required for %s", action)
		}
		var publishOverrides map[string]any
		if action == "publish" {
			ovMap := map[string]any{}
			explicitCD := normalizeCloudflareSubFields(ovMap, args)
			if pm := strings.ToLower(strings.TrimSpace(stringArg(args, "publishMode"))); pm != "" {
				switch pm {
				case "cloudflare_worker", "sftp_static", "local_export":
					ovMap["publishMode"] = pm
				default:
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("INVALID_ARGS: unsupported publishMode %q (must be cloudflare_worker|sftp_static|local_export)", pm)
				}
			}
			if tf := strings.ToLower(strings.TrimSpace(stringArg(args, "targetFormat"))); tf != "" {
				switch tf {
				case "singbox_mobile", "singbox_desktop", "clash_mihomo", "uri_list":
					ovMap["targetFormat"] = tf
				default:
					return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
						fmt.Errorf("INVALID_ARGS: unsupported targetFormat %q (must be singbox_mobile|singbox_desktop|clash_mihomo|uri_list)", tf)
				}
			}
			if pubURL := strings.TrimSpace(stringArg(args, "publicBaseUrl")); pubURL != "" {
				ovMap["publicBaseUrl"] = pubURL
				if !explicitCD && isPromotableCloudflareCustomDomain(pubURL) {
					effMode := strings.ToLower(strings.TrimSpace(stringArg(ovMap, "publishMode")))
					if effMode == "" {
						if overview, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil && overview != nil {
							for _, cand := range extractMapSlice(overview, "subscriptionProfiles") {
								if strings.EqualFold(stringArg(cand, "id"), profileID) {
									effMode = strings.ToLower(strings.TrimSpace(stringArg(cand, "publishMode")))
									break
								}
							}
						}
					}
					if effMode == "cloudflare_worker" {
						ovMap["cloudflareCustomDomain"] = pubURL
					}
				}
			}
			if len(ovMap) > 0 {
				publishOverrides = ovMap
			}
		}
		var preflight map[string]any
		if action == "publish" || action == "rotate_token" {
			if prev, perr := r.subscriptionPort.PreviewCompile(ctx, profileID); perr == nil {
				preflight = prev
			}
		}
		subPreview := r.buildSubscriptionHITLPreview(ctx, action, profileID, publishOverrides, preflight)
		displayTarget := profileID
		if subPreview != nil && subPreview.ProfileName != "" {
			displayTarget = subPreview.ProfileName
		}
		descMap := map[string]string{
			"publish":      fmt.Sprintf("Compile, validate (3 gates), and atomically publish subscription %q", displayTarget),
			"rotate_token": fmt.Sprintf("Rotate publish URL token for %q and invalidate old endpoint immediately", displayTarget),
			"revoke":       fmt.Sprintf("Revoke & remove published remote subscription artifact for %q", displayTarget),
		}
		summary := descMap[action]
		if subPreview != nil && len(subPreview.SummaryLines) > 0 {
			summary = fmt.Sprintf("%s (%s)", summary, strings.Join(subPreview.SummaryLines, " · "))
		}
		cmd := fmt.Sprintf("sub_profile_publish %s profileId=%s", action, profileID)
		if cd := stringArg(publishOverrides, "cloudflareCustomDomain"); cd != "" {
			cmd = fmt.Sprintf("sub_profile_publish %s profileId=%s customDomain=%q", action, profileID, cd)
		}
		payload := map[string]any{
			"action":    action,
			"profileId": profileID,
		}
		if len(publishOverrides) > 0 {
			payload["profileOverrides"] = publishOverrides
		}
		extra := map[string]any{"action": action, "profileId": profileID}
		if subPreview != nil {
			payload["subscriptionPreview"] = subPreview
			extra["subscriptionPreview"] = subPreview
		}
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, payload, extra, start)

	case "export_local":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required for export_local")
		}
		destPath := stringArg(args, "destPath")
		if destPath != "" && strings.Contains(filepath.ToSlash(destPath), "..") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: destPath must not contain path traversal (..)")
		}
		var preflight map[string]any
		if prev, perr := r.subscriptionPort.PreviewCompile(ctx, profileID); perr == nil {
			preflight = prev
		}
		subPreview := r.buildSubscriptionHITLPreview(ctx, "export_local", profileID, nil, preflight)
		summary := fmt.Sprintf("Compile & export local subscription file for profile %q", profileID)
		cmd := fmt.Sprintf("sub_profile_publish export_local profileId=%s destPath=%q", profileID, destPath)
		payload := map[string]any{
			"action":    "export_local",
			"profileId": profileID,
			"destPath":  destPath,
		}
		extra := map[string]any{"action": "export_local", "profileId": profileID}
		if subPreview != nil {
			payload["subscriptionPreview"] = subPreview
			extra["subscriptionPreview"] = subPreview
		}
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, payload, extra, start)

	case "test_connectivity":
		if profileID == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: profileId is required for test_connectivity")
		}
		if _, ok := r.subscriptionPort.(SubscriptionConnectivityPort); !ok {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription connectivity tester unavailable")
		}
		summary := fmt.Sprintf("Run on-demand connectivity & policy group reachability check for profile %q", profileID)
		cmd := fmt.Sprintf("sub_profile_publish test_connectivity profileId=%s", profileID)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_profile_publish", summary, cmd, map[string]any{
			"action":    "test_connectivity",
			"profileId": profileID,
		}, map[string]any{"action": "test_connectivity", "profileId": profileID}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_profile_publish action %q", action)
	}
}

// normalizeCloudflareSubFields canonicalizes Cloudflare profile field aliases (customDomain,
// custom_domain, cloudflare_custom_domain, workerName, cloudflare_worker_name, etc.) into dst
// and returns true if a custom domain key was explicitly supplied in dst or src.
func normalizeCloudflareSubFields(dst, src map[string]any) (explicitCustomDomain bool) {
	pickAlias := func(canonical string, aliases ...string) (hasKey bool) {
		if _, ok := dst[canonical]; ok {
			hasKey = true
		}
		for _, a := range aliases {
			if v, ok := dst[a]; ok {
				if !hasKey {
					dst[canonical] = v
					hasKey = true
				}
				delete(dst, a)
			}
		}
		if !hasKey && src != nil {
			if v, ok := src[canonical]; ok {
				dst[canonical] = v
				hasKey = true
			} else {
				for _, a := range aliases {
					if v, ok := src[a]; ok {
						dst[canonical] = v
						hasKey = true
						break
					}
				}
			}
		}
		return hasKey
	}

	explicitCustomDomain = pickAlias(
		"cloudflareCustomDomain",
		"customDomain", "custom_domain", "cloudflare_custom_domain", "customHostname", "custom_hostname",
	)
	_ = pickAlias("cloudflareWorkerName", "workerName", "worker_name", "cloudflare_worker_name")
	_ = pickAlias("cloudflareConnectorId", "connectorId", "cloudflare_connector_id")
	return explicitCustomDomain
}

func isPromotableCloudflareCustomDomain(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "https://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || host == "localhost" || host == "sub.example.com" || host == "example.com" || strings.HasSuffix(host, ".example.com") {
		return false
	}
	if host == "workers.dev" || strings.HasSuffix(host, ".workers.dev") {
		return false
	}
	if !strings.Contains(host, ".") {
		return false
	}
	return true
}

func isPlaintextResidentialProto(proto string) bool {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "http", "https", "socks", "socks5", "socks5h":
		return true
	default:
		return false
	}
}

func isExplicitDirectDetour(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none", "__none__", "direct", "直连":
		return true
	default:
		return false
	}
}

func normalizeSubDetourNodeID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "none", "__none__", "direct", "直连":
		return ""
	case "__relay_group__", "relay_group", "relay", "__relay__", "中转":
		return "__relay_group__"
	default:
		return s
	}
}

func normalizeSubNodeProtocol(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case "vless", "anytls", "hysteria2", "trojan", "shadowsocks", "vmess", "tuic", "http", "socks":
		return p, nil
	case "hy2":
		return "hysteria2", nil
	case "ss":
		return "shadowsocks", nil
	case "socks5", "socks5h":
		return "socks", nil
	case "https":
		return "http", nil
	default:
		return "", fmt.Errorf("INVALID_ARGS: unsupported proxy protocol %q", raw)
	}
}

func computeSubNodeFingerprint(proto, server string, port int, pub map[string]any, username string) string {
	strVal := func(k string) string {
		if pub == nil {
			return ""
		}
		v, ok := pub[k]
		if !ok || v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
	cleanProto := strings.ToLower(strings.TrimSpace(proto))
	raw := fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s|%s",
		cleanProto,
		strings.ToLower(strings.TrimSpace(server)),
		port,
		strings.ToLower(strVal("sni")),
		strVal("path"),
		strings.ToLower(strVal("shortId")),
		strVal("serviceName"),
		strings.ToLower(strVal("method")),
	)
	if isPlaintextResidentialProto(cleanProto) && strings.TrimSpace(username) != "" {
		uSum := sha256.Sum256([]byte(strings.TrimSpace(username)))
		raw += "|" + hex.EncodeToString(uSum[:8])
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func (r *CapabilityRegistry) trackEphemeralNodeSecrets(sessionID string, values ...string) {
	if r == nil || r.vault == nil {
		return
	}
	for _, raw := range values {
		val := strings.TrimSpace(raw)
		if len(val) < 4 || vault.IsAnyVaultRef(val) || vault.IsAirlockPlaceholder(val) {
			continue
		}
		_, _ = r.vault.StoreEphemeral(val, 15*time.Minute, vault.EphemeralMeta{
			SessionID: strings.TrimSpace(sessionID),
		})
	}
}

func (r *CapabilityRegistry) trackSecretsFromRawURIText(sessionID, rawText string) (hasResidential bool) {
	for _, rawLine := range strings.Split(rawText, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.Index(line, "://")
		if idx <= 0 {
			continue
		}
		scheme := strings.ToLower(strings.TrimSpace(line[:idx]))
		if isPlaintextResidentialProto(scheme) {
			hasResidential = true
		}
		if u, err := url.Parse(line); err == nil && u != nil {
			if u.User != nil {
				uname := strings.TrimSpace(u.User.Username())
				pw, _ := u.User.Password()
				r.trackEphemeralNodeSecrets(sessionID, uname, pw)
			}
			q := u.Query()
			r.trackEphemeralNodeSecrets(sessionID, q.Get("password"), q.Get("secret"), q.Get("token"), q.Get("obfs-password"))
		}
	}
	return hasResidential
}

func (r *CapabilityRegistry) execSubNodeUpsertBatch(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	rawItems := extractMapSlice(args, "nodes")
	if len(rawItems) == 0 {
		if single, ok := args["node"].(map[string]any); ok && single != nil {
			rawItems = []map[string]any{single}
		}
	}
	if len(rawItems) == 0 {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: upsert_nodes requires a non-empty nodes array")
	}
	if len(rawItems) > 100 {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: upsert_nodes supports at most 100 nodes per batch")
	}

	topDefaultTier := strings.ToLower(strings.TrimSpace(stringArg(args, "defaultTier")))
	if topDefaultTier == "" {
		topDefaultTier = "proxy"
	}
	topConfirmStrict := boolArg(args, "confirmStrict")
	topPrefix := stringArg(args, "namePrefix")
	topIPQuality := strings.TrimSpace(stringArg(args, "ipQualitySummary"))
	topDetourRaw := strings.TrimSpace(nonEmptyStr(stringArg(args, "detourNodeId"), stringArg(args, "detour")))

	var createdVaultRefs []string
	rollbackStashes := func() {
		if r.vault == nil {
			return
		}
		for _, ref := range createdVaultRefs {
			_ = r.vault.Delete(context.Background(), ref)
		}
	}

	preparedNodes := make([]map[string]any, 0, len(rawItems))
	nodeNames := make([]string, 0, len(rawItems))

	for idx, rawItem := range rawItems {
		item := cloneStringAnyMap(rawItem)

		// Optional inline URI shorthand inside nodes[] item (e.g. {"uri": "http://user:pass@ip:port#Name", "tier": "strict"})
		if rawURI := strings.TrimSpace(stringArg(item, "uri")); rawURI != "" {
			delete(item, "uri")
			_ = r.trackSecretsFromRawURIText(sessionID, rawURI)
			u, uerr := url.Parse(rawURI)
			if uerr != nil || strings.TrimSpace(u.Hostname()) == "" {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("INVALID_ARGS: nodes[%d].uri is malformed", idx)
			}
			if stringArg(item, "protocol") == "" {
				item["protocol"] = u.Scheme
			}
			if stringArg(item, "server") == "" {
				item["server"] = u.Hostname()
			}
			if intArg(item, "port", 0) <= 0 {
				if p, perr := strconv.Atoi(u.Port()); perr == nil && p > 0 {
					item["port"] = p
				}
			}
			if stringArg(item, "name") == "" && strings.TrimSpace(u.Fragment) != "" {
				if frag, ferr := url.QueryUnescape(strings.TrimSpace(u.Fragment)); ferr == nil && frag != "" {
					item["name"] = frag
				}
			}
			if u.User != nil {
				uname := strings.TrimSpace(u.User.Username())
				pw, hasPw := u.User.Password()
				if stringArg(item, "protocol") == "vless" || stringArg(item, "protocol") == "vmess" || stringArg(item, "protocol") == "tuic" {
					if uname != "" && stringArg(item, "uuid") == "" {
						item["uuid"] = uname
					}
					if hasPw && pw != "" && stringArg(item, "password") == "" {
						item["password"] = pw
					}
				} else if isPlaintextResidentialProto(u.Scheme) {
					if uname != "" && stringArg(item, "username") == "" {
						item["username"] = uname
					}
					if pw != "" && stringArg(item, "password") == "" {
						item["password"] = pw
					}
				} else {
					if hasPw && pw != "" {
						item["password"] = pw
					} else if uname != "" && stringArg(item, "password") == "" {
						item["password"] = uname
					}
				}
			}
		}

		proto, perr := normalizeSubNodeProtocol(stringArg(item, "protocol"))
		if perr != nil {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d]: %v", idx, perr)
		}
		server := strings.TrimSpace(nonEmptyStr(stringArg(item, "server"), nonEmptyStr(stringArg(item, "ip"), stringArg(item, "host"))))
		port := intArg(item, "port", 0)
		if server == "" || port <= 0 || port > 65535 {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d] requires valid server and port (1..65535)", idx)
		}

		nodeTier := strings.ToLower(strings.TrimSpace(nonEmptyStr(stringArg(item, "tier"), topDefaultTier)))
		switch nodeTier {
		case "strict", "quality", "proxy", "download", "disabled":
		default:
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d] invalid tier %q", idx, nodeTier)
		}
		nodeConfirmStrict := topConfirmStrict || boolArg(item, "confirmStrict")
		if nodeTier == "strict" && !nodeConfirmStrict {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("STRICT_CONFIRM_REQUIRED: nodes[%d] tier=strict requires confirmStrict=true", idx)
		}

		nodeID := strings.TrimSpace(stringArg(item, "id"))
		rawDetour := strings.TrimSpace(nonEmptyStr(stringArg(item, "detourNodeId"), nonEmptyStr(stringArg(item, "detour"), topDetourRaw)))
		isRes := isPlaintextResidentialProto(proto)
		statusStr := strings.ToLower(strings.TrimSpace(stringArg(item, "status")))
		if statusStr == "" {
			if nodeTier == "disabled" {
				statusStr = "disabled"
			} else {
				statusStr = "active"
			}
		}
		var detourNodeID string
		if isRes {
			if isExplicitDirectDetour(rawDetour) && nodeTier != "disabled" && statusStr != "disabled" {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("EXIT_RELAY_GUARD: nodes[%d] (%s) is a plaintext residential proxy and cannot dial direct without an encrypted detour relay (use \"__relay_group__\" or a transit nodeId)", idx, proto)
			}
			if rawDetour == "" {
				detourNodeID = "__relay_group__"
			} else {
				detourNodeID = normalizeSubDetourNodeID(rawDetour)
			}
		} else {
			detourNodeID = normalizeSubDetourNodeID(rawDetour)
		}
		if detourNodeID != "" && nodeID != "" && detourNodeID == nodeID {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d] cannot detour through itself", idx)
		}

		name := strings.TrimSpace(stringArg(item, "name"))
		if name == "" {
			name = fmt.Sprintf("%s-%s:%d", strings.ToUpper(proto), server, port)
		}
		if topPrefix != "" && !strings.HasPrefix(name, topPrefix) {
			name = topPrefix + name
		}

		// Extract & strip all credentials from item and nested config
		pubCfg := map[string]any{}
		if rawCfgStr := strings.TrimSpace(stringArg(item, "configJson")); rawCfgStr != "" {
			_ = json.Unmarshal([]byte(rawCfgStr), &pubCfg)
		}
		if cfgMap, ok := item["config"].(map[string]any); ok {
			for k, v := range cfgMap {
				pubCfg[k] = v
			}
		}
		if proto == "socks" && pubCfg["version"] == nil {
			pubCfg["version"] = "5"
		}

		pickSecret := func(keys ...string) string {
			for _, k := range keys {
				if v := strings.TrimSpace(stringArg(item, k)); v != "" {
					delete(item, k)
					delete(pubCfg, k)
					return v
				}
				if v := strings.TrimSpace(stringArg(pubCfg, k)); v != "" {
					delete(pubCfg, k)
					return v
				}
			}
			return ""
		}

		username := pickSecret("username", "proxyUsername", "proxy_username", "user")
		password := pickSecret("password", "proxyPassword", "proxy_password", "pass")
		uuidStr := pickSecret("uuid")
		secretVal := pickSecret("secret", "token")
		passphrase := pickSecret("passphrase")
		privateKey := pickSecret("privateKey", "private_key")
		obfsPassword := pickSecret("obfsPassword", "obfs_password")

		// Strip any residual secret keys from pubCfg defensively
		for k := range pubCfg {
			low := strings.ToLower(strings.TrimSpace(k))
			if sensitiveResultFieldKeys[low] || low == "username" || low == "user" || low == "pass" {
				delete(pubCfg, k)
			}
		}

		r.trackEphemeralNodeSecrets(sessionID, username, password, uuidStr, secretVal, passphrase, privateKey, obfsPassword)

		secRef := strings.TrimSpace(stringArg(item, "secretRef"))
		if secRef != "" && (!vault.IsValidVaultRef(secRef) || !vault.HasScopePrefix(secRef, vault.ScopeNode)) {
			rollbackStashes()
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("INVALID_ARGS: nodes[%d].secretRef must be a valid vault://node/* handle", idx)
		}

		secFields := map[string]string{}
		if username != "" {
			secFields["username"] = username
		}
		if password != "" {
			secFields["password"] = password
		} else if secretVal != "" && uuidStr == "" {
			secFields["password"] = secretVal
		}
		if uuidStr != "" {
			secFields["uuid"] = uuidStr
		}
		if obfsPassword != "" {
			secFields["obfsPassword"] = obfsPassword
		}
		if privateKey != "" {
			secFields["privateKey"] = privateKey
		}
		if passphrase != "" {
			secFields["passphrase"] = passphrase
		}

		if len(secFields) > 0 {
			if r.vault == nil {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable to encrypt proxy node credentials")
			}
			secBytes, _ := json.Marshal(secFields)
			primaryTrack := nonEmptyStr(password, nonEmptyStr(uuidStr, nonEmptyStr(secretVal, obfsPassword)))
			meta, verr := r.vault.Store(ctx, vault.ScopeNode, "Manual: "+name, vault.KindNodeSecret, vault.SecretPayload{
				Secret:     string(secBytes),
				Passphrase: primaryTrack,
				Username:   username,
			})
			if verr != nil {
				rollbackStashes()
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(verr.Error()))
			}
			secRef = meta.Ref
			createdVaultRefs = append(createdVaultRefs, meta.Ref)
		}

		cfgBytes, _ := json.Marshal(pubCfg)
		if len(pubCfg) == 0 {
			cfgBytes = []byte("{}")
		}
		fp := strings.TrimSpace(stringArg(item, "stableFingerprint"))
		if fp == "" {
			fp = computeSubNodeFingerprint(proto, server, port, pubCfg, username)
		}
		tags := stringSliceArg(item, "tags")
		if tags == nil {
			tags = []string{}
		}
		cleanNode := map[string]any{
			"name":              name,
			"sourceType":        "manual",
			"stableFingerprint": fp,
			"protocol":          proto,
			"server":            server,
			"port":              port,
			"configJson":        string(cfgBytes),
			"secretRef":         secRef,
			"detourNodeId":      detourNodeID,
			"tier":              nodeTier,
			"status":            statusStr,
			"tags":              tags,
			"confirmStrict":     nodeConfirmStrict,
		}
		if nodeID != "" {
			cleanNode["id"] = nodeID
		}
		if reg := strings.TrimSpace(stringArg(item, "region")); reg != "" {
			cleanNode["region"] = reg
		}
		if ipq := nonEmptyStr(stringArg(item, "ipQualitySummary"), topIPQuality); ipq != "" {
			cleanNode["ipQualitySummary"] = ipq
		}
		preparedNodes = append(preparedNodes, cleanNode)
		nodeNames = append(nodeNames, name)
	}

	payloadMap := map[string]any{
		"action":         "upsert_nodes",
		"nodes":          preparedNodes,
		"confirmStrict":  topConfirmStrict,
		"stashVaultRefs": createdVaultRefs,
	}
	previewNames := strings.Join(nodeNames, ", ")
	if len(nodeNames) > 3 {
		previewNames = strings.Join(nodeNames[:3], ", ") + fmt.Sprintf(" (+%d more)", len(nodeNames)-3)
	}
	summary := fmt.Sprintf("Import/upsert %d proxy node(s) into node pool [%s] (credentials encrypted in Vault)", len(preparedNodes), previewNames)
	cmd := fmt.Sprintf("sub_node_manage upsert_nodes count=%d", len(preparedNodes))
	return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_node_manage", summary, cmd, payloadMap, map[string]any{
		"action":    "upsert_nodes",
		"nodeCount": len(preparedNodes),
		"nodeNames": nodeNames,
	}, start)
}

func findNodeInOverview(ov map[string]any, nodeID string) map[string]any {
	cleanID := strings.TrimSpace(nodeID)
	if cleanID == "" || ov == nil {
		return nil
	}
	for _, nm := range extractMapSlice(ov, "nodes") {
		if stringArg(nm, "id") == cleanID {
			return nm
		}
	}
	return nil
}

func (r *CapabilityRegistry) buildSubscriptionHITLPreview(
	ctx context.Context,
	action, profileID string,
	overrideProf map[string]any,
	previewRes map[string]any,
) *SubscriptionPublishHITLPreview {
	if r == nil || r.subscriptionPort == nil {
		return nil
	}
	var prof map[string]any
	var allNodes []map[string]any
	if ov, err := r.subscriptionPort.GetOverview(ctx); err == nil && ov != nil {
		allNodes = extractMapSlice(ov, "nodes")
		for _, cand := range extractMapSlice(ov, "subscriptionProfiles") {
			if profileID != "" && strings.EqualFold(stringArg(cand, "id"), profileID) {
				prof = cand
				break
			}
		}
	}
	merged := map[string]any{}
	for k, v := range prof {
		merged[k] = v
	}
	for k, v := range overrideProf {
		merged[k] = v
	}
	if len(merged) == 0 && previewRes == nil {
		return nil
	}

	nf, _ := merged["nodeFilter"].(map[string]any)
	selMode := strings.ToLower(strings.TrimSpace(stringArg(nf, "selectionMode")))
	if selMode == "" {
		selMode = "rule"
	}
	pubMode := strings.ToLower(strings.TrimSpace(stringArg(merged, "publishMode")))
	if pubMode == "" {
		pubMode = "sftp_static"
	}
	quotaMode := strings.TrimSpace(stringArg(merged, "remoteQuotaHeaderMode"))
	if quotaMode == "" {
		quotaMode = "auto"
	}
	cfWorker := strings.TrimSpace(stringArg(merged, "cloudflareWorkerName"))
	if cfWorker == "" && pubMode == "cloudflare_worker" {
		cfWorker = "routehelm-sub"
	}

	extSrcIDs := map[string]bool{}
	for _, sid := range stringSliceFromMap(nf, "sourceIds") {
		extSrcIDs[sid] = true
	}
	if len(extSrcIDs) == 0 {
		incExt, hasIncExt := boolFromMap(nf, "includeExternalSubscriptions")
		incIDs := make(map[string]bool)
		for _, nid := range stringSliceFromMap(nf, "includeNodeIds") {
			incIDs[nid] = true
		}
		srcTypes := make(map[string]bool)
		for _, st := range stringSliceFromMap(nf, "sourceTypes") {
			srcTypes[strings.ToLower(st)] = true
		}
		for _, n := range allNodes {
			if strings.ToLower(stringArg(n, "sourceType")) != "subscription" {
				continue
			}
			sid := stringArg(n, "subscriptionId")
			if sid == "" {
				continue
			}
			if selMode == "manual" {
				if incIDs[stringArg(n, "id")] {
					extSrcIDs[sid] = true
				}
			} else if (hasIncExt && incExt) || srcTypes["subscription"] || incIDs[stringArg(n, "id")] {
				extSrcIDs[sid] = true
			}
		}
	}

	strictGuard, hasStrict := boolFromMap(merged, "strictGuard")
	if !hasStrict {
		strictGuard = true
	}
	regAuto, _ := boolFromMap(merged, "regionAutoGroups")
	injQuota, _ := boolFromMap(merged, "injectRemoteQuotaNodes")

	out := &SubscriptionPublishHITLPreview{
		Action:                 action,
		ProfileID:              nonEmptyStr(stringArg(merged, "id"), profileID),
		ProfileName:            nonEmptyStr(stringArg(merged, "name"), profileID),
		PublishMode:            pubMode,
		TargetFormat:           nonEmptyStr(stringArg(merged, "targetFormat"), "singbox_mobile"),
		SelectionMode:          selMode,
		ExternalSourceCount:    len(extSrcIDs),
		RegionAutoGroups:       regAuto,
		RemoteQuotaHeaderMode:  quotaMode,
		InjectRemoteQuotaNodes: injQuota,
		StrictLocked:           strictGuard,
		CloudflareWorkerName:   cfWorker,
		CloudflareCustomDomain: strings.TrimSpace(stringArg(merged, "cloudflareCustomDomain")),
		PublishVersion:         intFromMap(merged, "publishVersion"),
	}

	if previewRes != nil {
		out.NodeCount = intFromMap(previewRes, "nodeCount")
		if okVal, hasOK := boolFromMap(previewRes, "ok"); hasOK {
			okCopy := okVal
			out.CompileOK = &okCopy
		}
	}

	var lines []string
	if pubMode == "cloudflare_worker" {
		target := cfWorker
		if out.CloudflareCustomDomain != "" {
			target = out.CloudflareCustomDomain
		}
		lines = append(lines, fmt.Sprintf("Delivery: Cloudflare Worker (%s)", target))
	} else {
		lines = append(lines, fmt.Sprintf("Delivery: %s (%s)", pubMode, out.TargetFormat))
	}
	if out.NodeCount > 0 {
		lines = append(lines, fmt.Sprintf("Nodes: %d (mode=%s, externalSources=%d)", out.NodeCount, selMode, out.ExternalSourceCount))
	} else {
		lines = append(lines, fmt.Sprintf("Selection: %s (externalSources=%d)", selMode, out.ExternalSourceCount))
	}
	if regAuto {
		lines = append(lines, "Region auto urltest groups: enabled")
	}
	if out.ExternalSourceCount > 0 {
		lines = append(lines, fmt.Sprintf("Remote quota header: %s · status lines: %t", quotaMode, injQuota))
	}
	if out.CompileOK != nil {
		if *out.CompileOK {
			lines = append(lines, "Pre-flight 3-gate check: PASS")
		} else {
			lines = append(lines, "Pre-flight 3-gate check: FAILED")
		}
	}
	out.SummaryLines = lines
	return out
}

// buildSanitizedSubDelivery builds the redacted delivery card payload for chat UI (ZERO raw token/URL).
func buildSanitizedSubDelivery(fallbackProfileID string, res map[string]any) map[string]any {
	profMap, _ := res["profile"].(map[string]any)
	previewMap, _ := res["preview"].(map[string]any)
	logMap, _ := res["log"].(map[string]any)

	nodeCount := intFromMap(previewMap, "nodeCount")
	if nodeCount == 0 {
		nodeCount = intFromMap(logMap, "nodeCount")
	}
	if nodeCount == 0 {
		nodeCount = intFromMap(res, "nodeCount")
	}
	verifyStatus := strings.ToLower(strings.TrimSpace(stringArg(res, "verifyStatus")))
	verified := verifyStatus == "verified" || verifyStatus == "exported"
	publishMode := stringArg(profMap, "publishMode")
	targetFormat := stringArg(profMap, "targetFormat")

	return map[string]any{
		"profileId":      nonEmptyStr(stringArg(profMap, "id"), fallbackProfileID),
		"profileName":    stringArg(profMap, "name"),
		"publishVersion": intFromMap(profMap, "publishVersion"),
		"publishMode":    publishMode,
		"deployMode":     publishMode,
		"targetFormat":   targetFormat,
		"maskedUrl":      stringArg(res, "maskedUrl"),
		"nodeCount":      nodeCount,
		"verified":       verified,
	}
}
