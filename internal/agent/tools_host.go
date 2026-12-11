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
	"routehelm/internal/lazyre"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func (r *CapabilityRegistry) execVPSCreateHost(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName string,
	caps config.AgentCapabilities,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	in := CreateHostInput{
		Port:        22,
		Username:    "root",
		Role:        "general",
		Tags:        []string{},
		NetworkMode: "public_ip",
		SkipProbe:   true,
	}

	// 1. Parse rawText first if provided, then overlay explicit fields.
	if rawText := stringArg(args, "rawText"); rawText != "" {
		parsed := probe.ParseMerchantEmail(rawText)
		if parsed.Name != "" {
			in.Name = parsed.Name
		}
		if parsed.Host != "" {
			in.Host = parsed.Host
		}
		if parsed.Port > 0 {
			in.Port = parsed.Port
		}
		if parsed.Username != "" {
			in.Username = parsed.Username
		}
		if parsed.Password != "" {
			in.Secret = parsed.Password
		} else if parsed.PrivateKey != "" {
			in.Secret = parsed.PrivateKey
			in.AuthKind = vault.KindSSHPrivateKey
		}
		if parsed.Passphrase != "" {
			in.Passphrase = parsed.Passphrase
		}
		if len(parsed.Tags) > 0 {
			in.Tags = append([]string(nil), parsed.Tags...)
			if parsed.Role != "" {
				in.Role = parsed.Role
			}
		}
		if parsed.Provider != "" {
			in.Provider = parsed.Provider
		}
		if parsed.Region != "" {
			in.Region = parsed.Region
		}
		if parsed.ExpireDate != "" {
			in.ExpireDate = parsed.ExpireDate
		}
		if parsed.MonthlyBwGB > 0 {
			in.MonthlyBwGB = parsed.MonthlyBwGB
		}
		if parsed.NetworkMode != "" {
			in.NetworkMode = parsed.NetworkMode
		}
		if parsed.PortRange != "" {
			in.PortRange = parsed.PortRange
		}
		if parsed.InternalIP != "" {
			in.InternalIP = parsed.InternalIP
		}
	}

	// 2. Overlay explicit arguments.
	if v := stringArg(args, "name"); v != "" {
		in.Name = v
	}
	if v := stringArg(args, "host"); v != "" {
		in.Host = v
	}
	if p := intArg(args, "port", 0); p > 0 {
		in.Port = p
	}
	if v := stringArg(args, "username"); v != "" {
		in.Username = v
	}
	if v := stringArg(args, "role"); v != "" {
		in.Role = v
	}
	if tags := stringSliceArg(args, "tags"); len(tags) > 0 {
		in.Tags = tags
	}
	if v := stringArg(args, "provider"); v != "" {
		in.Provider = v
	}
	if v := stringArg(args, "region"); v != "" {
		in.Region = v
	}
	if v := stringArg(args, "expireDate"); v != "" {
		if norm := probe.NormalizeExpireDate(v); norm != "" {
			in.ExpireDate = norm
		} else {
			in.ExpireDate = v
		}
	}
	if bw := floatArg(args, "monthlyBwGb"); bw > 0 {
		in.MonthlyBwGB = bw
	}
	if v := stringArg(args, "networkMode"); v != "" {
		in.NetworkMode = v
	}
	if v := stringArg(args, "portRange"); v != "" {
		in.PortRange = v
		if stringArg(args, "networkMode") == "" {
			in.NetworkMode = "nat"
		}
	}
	if v := stringArg(args, "internalIp"); v != "" {
		in.InternalIP = v
	}
	if v := stringArg(args, "notes"); v != "" {
		in.Notes = v
	}
	routeArgs, rerr := extractSSHRouteArgs(args)
	if rerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, rerr
	}
	if routeArgs.Provided {
		validatedMode, verr := r.validateSSHRouteWithStore(
			ctx,
			"",
			routeArgs.Mode,
			routeArgs.ProxyURL,
			routeArgs.JumpHostID,
			routeArgs.BindNIC,
			routeArgs.ConsoleURL,
		)
		if verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		in.SSHRouteMode = validatedMode
		in.SSHProxyURL = routeArgs.ProxyURL
		in.SSHJumpHostID = routeArgs.JumpHostID
		in.SSHBindNIC = routeArgs.BindNIC
		in.ConsoleURL = routeArgs.ConsoleURL
		in.ConsoleNote = routeArgs.ConsoleNote
	}
	if v := stringArg(args, "authKind"); v != "" {
		in.AuthKind = v
	}
	if v := stringArg(args, "secret"); v != "" {
		in.Secret = v
	}
	if v := stringArg(args, "passphrase"); v != "" {
		in.Passphrase = v
	}
	if v := stringArg(args, "credRef"); v != "" {
		in.CredRef = v
	}
	// Default SkipProbe=true for Agent-created hosts so immediate vps-onboarding
	// runs do not race against a concurrent background SSH probe.
	in.SkipProbe = true
	if rawSkip, hasSkip := args["skipProbe"]; hasSkip && rawSkip != nil {
		in.SkipProbe = boolArg(args, "skipProbe")
	}

	if in.Port <= 0 {
		in.Port = 22
	}
	if strings.TrimSpace(in.Username) == "" {
		in.Username = "root"
	}
	if strings.TrimSpace(in.Role) == "" {
		in.Role = "general"
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	if strings.TrimSpace(in.NetworkMode) == "" {
		if in.PortRange != "" {
			in.NetworkMode = "nat"
		} else {
			in.NetworkMode = "public_ip"
		}
	}

	if strings.TrimSpace(in.Host) == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: host IP or hostname is required to create a VPS host record")
	}
	if err := probe.ValidateHostTarget(in.Host, in.Port); err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: %w", err)
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = in.Host
	}

	// Never persist a redacted placeholder as a real credential; fall back to Path B inline Vault card instead.
	if strings.Contains(in.Secret, vault.RedactedPlaceholder) {
		in.Secret = ""
	}
	if strings.Contains(in.Passphrase, vault.RedactedPlaceholder) {
		in.Passphrase = ""
	}

	// Path B: No credential provided -> pause turn with blocking inline Vault secret-input card (requires vaultInput).
	if strings.TrimSpace(in.Secret) == "" && strings.TrimSpace(in.CredRef) == "" {
		if !caps.VaultInput {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		draft := &SecretPromptHostDraft{
			Name:          in.Name,
			Host:          in.Host,
			Port:          in.Port,
			Username:      in.Username,
			Role:          in.Role,
			Tags:          append([]string(nil), in.Tags...),
			Provider:      in.Provider,
			Region:        in.Region,
			ExpireDate:    in.ExpireDate,
			MonthlyBwGB:   in.MonthlyBwGB,
			NetworkMode:   in.NetworkMode,
			PortRange:     in.PortRange,
			InternalIP:    in.InternalIP,
			SSHRouteMode:  in.SSHRouteMode,
			SSHProxyURL:   in.SSHProxyURL,
			SSHJumpHostID: in.SSHJumpHostID,
			SSHBindNIC:    in.SSHBindNIC,
			ConsoleURL:    in.ConsoleURL,
			ConsoleNote:   in.ConsoleNote,
			Notes:         in.Notes,
		}
		return r.createPendingSecretPrompt(
			ctx,
			sessionID,
			runID,
			toolCallID,
			toolName,
			"host_create",
			in.Name,
			fmt.Sprintf("%s@%s:%d", in.Username, in.Host, in.Port),
			"vault://ssh/",
			true,
			draft,
			start,
		)
	}

	if strings.TrimSpace(in.CredRef) == "" && vault.IsAirlockOrEphemeralRef(strings.TrimSpace(in.Secret)) {
		in.CredRef = strings.TrimSpace(in.Secret)
		in.Secret = ""
	}
	if trimmedPP := strings.TrimSpace(in.Passphrase); trimmedPP != "" {
		if vault.IsAirlockPlaceholder(trimmedPP) {
			if r.vault == nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable for airlock passphrase resolution")
			}
			plainPP, _, _, perr := r.vault.ResolveAirlockPlaceholder(sessionID, trimmedPP)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("resolve airlock passphrase failed: %w", perr)
			}
			in.Passphrase = plainPP
		} else if vault.IsEphemeralVaultRef(trimmedPP) {
			if r.vault == nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable for ephemeral passphrase resolution")
			}
			plainPP, _, perr := r.vault.ResolveEphemeralScoped(trimmedPP, sessionID, "", false)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("resolve ephemeral passphrase failed: %w", perr)
			}
			in.Passphrase = plainPP
		}
	}

	promotedFromEphemeral := false
	promotedNewlyCreated := false
	sourceEphemeralRef := ""
	trimmedCredRef := strings.TrimSpace(in.CredRef)
	if vault.IsAirlockPlaceholder(trimmedCredRef) {
		if r.vault == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("vault unavailable for airlock credential promotion")
		}
		sourceEphemeralRef = trimmedCredRef
		meta, newlyCreated, perr := r.vault.PromoteAirlockPlaceholderToSSHWithPassphrase(ctx, sessionID, sourceEphemeralRef, in.Passphrase, in.Name+" SSH", in.Username)
		if perr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("promote airlock credential failed: %w", perr)
		}
		in.CredRef = meta.Ref
		in.Secret = ""
		in.Passphrase = ""
		promotedFromEphemeral = true
		promotedNewlyCreated = newlyCreated
	} else if vault.IsEphemeralVaultRef(trimmedCredRef) {
		if r.vault == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("vault unavailable for ephemeral credential promotion")
		}
		sourceEphemeralRef = trimmedCredRef
		meta, perr := r.vault.PromoteEphemeralToSSHForSession(ctx, sessionID, sourceEphemeralRef, in.Name+" SSH", in.Username)
		if perr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("promote ephemeral credential failed: %w", perr)
		}
		in.CredRef = meta.Ref
		in.Secret = ""
		in.Passphrase = ""
		promotedFromEphemeral = true
		promotedNewlyCreated = true
	}

	// Path A: Credential provided (secret or credRef) -> encrypt into Vault and create host record immediately.
	created, err := r.createHostDirect(ctx, in)
	// Wipe plaintext secret copies immediately.
	in.Secret = ""
	in.Passphrase = ""
	if err != nil {
		if promotedNewlyCreated && in.CredRef != "" && r.vault != nil {
			_ = r.vault.Delete(ctx, in.CredRef)
		}
		cleanErrStr := r.scrubText(err.Error())
		lowErr := strings.ToLower(cleanErrStr)
		if strings.Contains(lowErr, "permission denied") || strings.Contains(lowErr, "unable to authenticate") || strings.Contains(lowErr, "authentication failed") {
			cleanErrStr = "AUTH_FAILED (0-retry anti-fail2ban: DO NOT retry SSH automatically; ask user to verify/update credential): " + cleanErrStr
		}
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New(cleanErrStr)
	}

	// Grant L1 session host scope on the newly onboarded host (in smart/auto_ops modes; never in strict)
	// so immediate standardized Runbook execution (vps-onboarding) and closed-loop repair run seamlessly.
	if r.grantSessionHost != nil && strings.TrimSpace(sessionID) != "" && strings.TrimSpace(created.HostID) != "" && r.currentAutonomy() != "strict" {
		r.grantSessionHost(sessionID, created.HostID)
	}

	resultMap := map[string]any{
		"status":       "created",
		"hostId":       created.HostID,
		"name":         created.Name,
		"host":         created.Host,
		"port":         created.Port,
		"username":     created.Username,
		"credRef":      created.CredRef,
		"sshRouteMode": nonEmptyStr(created.SSHRouteMode, nonEmptyStr(in.SSHRouteMode, "system")),
		"vaultStored":  true,
	}
	if promotedFromEphemeral {
		resultMap["promotedFromEphemeral"] = true
		resultMap["sourceRef"] = sourceEphemeralRef
	}
	return toolExecOutcome{
		Result:     r.scrubAny(resultMap),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execVPSUpdateHost(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName string,
	defaultHostIDs []string,
	caps config.AgentCapabilities,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if boolArg(args, "rotateCredential") {
		if !caps.VaultInput {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				fmt.Errorf("%w: CAPABILITY_DISABLED (vaultInput)", ErrCapabilityDisabled)
		}
		return r.execVPSRotateCredential(ctx, sessionID, runID, toolCallID, toolName, defaultHostIDs, args, start)
	}

	hostID := stringArg(args, "hostId")
	if hostID == "" {
		hostID = stringArg(args, "id")
	}
	if hostID == "" && len(defaultHostIDs) > 0 {
		hostID = defaultHostIDs[0]
	}
	if hostID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: hostId is required")
	}

	mutedDims, hasMutedAutoTags, merr := validateMutedAutoTagDims(args["mutedAutoTags"])
	if merr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, merr
	}

	// Support updating ONLY mutedAutoTags without touching manual tags or host metadata!
	hasCredArgs := stringArg(args, "credRef") != "" || stringArg(args, "secret") != "" || stringArg(args, "passphrase") != ""
	if hasMutedAutoTags && !hasOtherHostUpdateFields(args) && !hasCredArgs {
		if r.store == nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("host store unavailable")
		}
		rec, serr := r.store.SetHostMutedAutoTags(ctx, hostID, mutedDims)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
		}
		if r.emitFn != nil {
			r.emitFn("vps:updated", rec)
		}
		autoTagsView, nextMuted := buildAgentAutoTagsView(rec.AutoTagsJSON)
		return toolExecOutcome{
			Result: r.sanitizeAgentResult(map[string]any{
				"status":        "updated",
				"hostId":        rec.ID,
				"name":          rec.Name,
				"host":          rec.Host,
				"port":          rec.Port,
				"username":      rec.Username,
				"credRef":       rec.CredRef,
				"sshRouteMode":  rec.SSHRouteMode,
				"tags":          parseManualTagsJSON(rec.TagsJSON),
				"autoTags":      autoTagsView,
				"mutedAutoTags": nextMuted,
			}),
			ReadOnly:   false,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}

	in := UpdateHostPortInput{
		ID:          hostID,
		Name:        stringArg(args, "name"),
		Host:        stringArg(args, "host"),
		Port:        intArg(args, "port", 0),
		Username:    stringArg(args, "username"),
		CredMode:    "keep",
		Role:        stringArg(args, "role"),
		Tags:        stringSliceArg(args, "tags"),
		Provider:    stringArg(args, "provider"),
		Region:      stringArg(args, "region"),
		ExpireDate:  stringArg(args, "expireDate"),
		MonthlyBwGB: floatArg(args, "monthlyBwGb"),
		NetworkMode: stringArg(args, "networkMode"),
		PortRange:   stringArg(args, "portRange"),
		InternalIP:  stringArg(args, "internalIp"),
	}
	if _, hasNotes := args["notes"]; hasNotes {
		in.Notes = stringArg(args, "notes")
		in.HasNotes = true
	}
	routeArgs, rerr := extractSSHRouteArgs(args)
	if rerr != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, rerr
	}
	if routeArgs.Provided {
		nextMode := routeArgs.Mode
		nextProxy := routeArgs.ProxyURL
		nextJump := routeArgs.JumpHostID
		nextNIC := routeArgs.BindNIC
		nextConsoleURL := routeArgs.ConsoleURL
		nextConsoleNote := routeArgs.ConsoleNote
		if r.store != nil {
			if cur, gerr := r.store.GetHost(ctx, hostID); gerr == nil {
				if nextMode == "" {
					nextMode = cur.SSHRouteMode
				}
				if nextProxy == "" && args["sshProxyUrl"] == nil && args["sshRouteConfig"] == nil {
					nextProxy = cur.SSHProxyURL
				}
				if nextJump == "" && args["sshJumpHostId"] == nil && args["sshRouteConfig"] == nil {
					nextJump = cur.SSHJumpHostID
				}
				if nextNIC == "" && args["sshBindNic"] == nil && args["sshRouteConfig"] == nil {
					nextNIC = cur.SSHBindNIC
				}
				if nextConsoleURL == "" && args["consoleUrl"] == nil && args["sshRouteConfig"] == nil {
					nextConsoleURL = cur.ConsoleURL
				}
				if nextConsoleNote == "" && args["consoleNote"] == nil && args["sshRouteConfig"] == nil {
					nextConsoleNote = cur.ConsoleNote
				}
			}
		}
		validatedMode, verr := r.validateSSHRouteWithStore(ctx, hostID, nextMode, nextProxy, nextJump, nextNIC, nextConsoleURL)
		if verr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, verr
		}
		in.HasSSHRoute = true
		in.SSHRouteMode = validatedMode
		in.SSHProxyURL = nextProxy
		in.SSHJumpHostID = nextJump
		in.SSHBindNIC = nextNIC
		in.ConsoleURL = nextConsoleURL
		in.ConsoleNote = nextConsoleNote
	}
	if in.ExpireDate != "" {
		if norm := probe.NormalizeExpireDate(in.ExpireDate); norm != "" {
			in.ExpireDate = norm
		}
	}

	rawCredRef := stringArg(args, "credRef")
	rawSecret := stringArg(args, "secret")
	rawPassphrase := stringArg(args, "passphrase")
	if strings.Contains(rawSecret, vault.RedactedPlaceholder) {
		rawSecret = ""
	}
	if strings.Contains(rawPassphrase, vault.RedactedPlaceholder) {
		rawPassphrase = ""
	}
	if rawCredRef == "" && vault.IsAirlockOrEphemeralRef(rawSecret) {
		rawCredRef = rawSecret
		rawSecret = ""
	}
	if rawPassphrase != "" {
		if vault.IsAirlockPlaceholder(rawPassphrase) {
			if r.vault == nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable for airlock passphrase resolution")
			}
			plainPP, _, _, perr := r.vault.ResolveAirlockPlaceholder(sessionID, rawPassphrase)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("resolve airlock passphrase failed: %w", perr)
			}
			rawPassphrase = plainPP
		} else if vault.IsEphemeralVaultRef(rawPassphrase) {
			if r.vault == nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable for ephemeral passphrase resolution")
			}
			plainPP, _, perr := r.vault.ResolveEphemeralScoped(rawPassphrase, sessionID, "", false)
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("resolve ephemeral passphrase failed: %w", perr)
			}
			rawPassphrase = plainPP
		}
	}

	promotedFromEphemeral := false
	promotedNewlyCreated := false
	sourceEphemeralRef := ""
	if rawCredRef != "" || rawSecret != "" {
		targetName := in.Name
		targetUser := in.Username
		if r.store != nil && (targetName == "" || targetUser == "") {
			if cur, gerr := r.store.GetHost(ctx, hostID); gerr == nil {
				if targetName == "" {
					targetName = cur.Name
				}
				if targetUser == "" {
					targetUser = cur.Username
				}
			}
		}
		if targetName == "" {
			targetName = hostID
		}
		if targetUser == "" {
			targetUser = "root"
		}

		switch {
		case vault.IsAirlockPlaceholder(rawCredRef):
			if r.vault == nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable for airlock credential promotion")
			}
			sourceEphemeralRef = rawCredRef
			meta, newlyCreated, perr := r.vault.PromoteAirlockPlaceholderToSSHWithPassphrase(ctx, sessionID, sourceEphemeralRef, rawPassphrase, targetName+" SSH", targetUser)
			rawPassphrase = ""
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("promote airlock credential failed: %w", perr)
			}
			in.CredMode = "existing"
			in.CredRef = meta.Ref
			in.Secret = ""
			in.Passphrase = ""
			promotedFromEphemeral = true
			promotedNewlyCreated = newlyCreated
		case vault.IsEphemeralVaultRef(rawCredRef):
			if r.vault == nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					errors.New("vault unavailable for ephemeral credential promotion")
			}
			sourceEphemeralRef = rawCredRef
			meta, perr := r.vault.PromoteEphemeralToSSHForSession(ctx, sessionID, sourceEphemeralRef, targetName+" SSH", targetUser)
			rawPassphrase = ""
			if perr != nil {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
					fmt.Errorf("promote ephemeral credential failed: %w", perr)
			}
			in.CredMode = "existing"
			in.CredRef = meta.Ref
			in.Secret = ""
			in.Passphrase = ""
			promotedFromEphemeral = true
			promotedNewlyCreated = true
		case vault.HasScopePrefix(rawCredRef, vault.ScopeSSH):
			in.CredMode = "existing"
			in.CredRef = rawCredRef
		default:
			rawSecret = ""
			rawPassphrase = ""
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
				errors.New("INVALID_ARGS: vps_update_host only accepts session Airlock placeholders ({{SSH_PASSWORD_N}}/{{SSH_PRIVATE_KEY_N}}), vault://ssh/<id> refs, or rotateCredential=true")
		}
	}
	rawSecret = ""
	rawPassphrase = ""

	updated, err := r.updateHostDirect(ctx, in)
	in.Secret = ""
	in.Passphrase = ""
	if err != nil {
		if promotedNewlyCreated && in.CredRef != "" && r.vault != nil {
			_ = r.vault.Delete(ctx, in.CredRef)
		}
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New(r.scrubText(err.Error()))
	}
	resMap := map[string]any{
		"status":       "updated",
		"hostId":       updated.HostID,
		"name":         updated.Name,
		"host":         updated.Host,
		"port":         updated.Port,
		"username":     updated.Username,
		"credRef":      updated.CredRef,
		"sshRouteMode": nonEmptyStr(updated.SSHRouteMode, in.SSHRouteMode),
	}
	if promotedFromEphemeral {
		resMap["promotedFromEphemeral"] = true
		resMap["sourceRef"] = sourceEphemeralRef
	}
	if hasMutedAutoTags && r.store != nil {
		rec, serr := r.store.SetHostMutedAutoTags(ctx, updated.HostID, mutedDims)
		if serr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New(r.scrubText(serr.Error()))
		}
		if r.emitFn != nil {
			r.emitFn("vps:updated", rec)
		}
		autoTagsView, nextMuted := buildAgentAutoTagsView(rec.AutoTagsJSON)
		resMap["tags"] = parseManualTagsJSON(rec.TagsJSON)
		resMap["autoTags"] = autoTagsView
		resMap["mutedAutoTags"] = nextMuted
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(resMap),
		ReadOnly:   false,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execVPSRotateCredential(
	ctx context.Context,
	sessionID, runID, toolCallID, toolName string,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	hostID := stringArg(args, "hostId")
	if hostID == "" {
		hostID = stringArg(args, "id")
	}
	if hostID == "" && len(defaultHostIDs) > 0 {
		hostID = defaultHostIDs[0]
	}
	if hostID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			errors.New("INVALID_ARGS: hostId is required to rotate host credential")
	}
	h, err := r.store.GetHost(ctx, hostID)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
	}
	draft := &SecretPromptHostDraft{
		HostID:   h.ID,
		HostName: h.Name,
		Name:     h.Name,
		Host:     h.Host,
		Port:     h.Port,
		Username: h.Username,
	}
	return r.createPendingSecretPrompt(
		ctx,
		sessionID,
		runID,
		toolCallID,
		toolName,
		"host_credential_update",
		h.Name,
		fmt.Sprintf("%s@%s:%d", h.Username, h.Host, h.Port),
		"vault://ssh/",
		true,
		draft,
		start,
	)
}

func (r *CapabilityRegistry) createHostDirect(ctx context.Context, in CreateHostInput) (CreateHostOutput, error) {
	if strings.TrimSpace(in.Secret) != "" {
		switch strings.ToLower(strings.TrimSpace(in.AuthKind)) {
		case "ssh_private_key", "private_key":
			in.AuthKind = vault.KindSSHPrivateKey
		case "password", "ssh_password":
			if strings.Contains(in.Secret, "-----BEGIN ") {
				in.AuthKind = vault.KindSSHPrivateKey
			} else {
				in.AuthKind = vault.KindSSHPassword
			}
		default:
			if strings.Contains(in.Secret, "-----BEGIN ") {
				in.AuthKind = vault.KindSSHPrivateKey
			} else {
				in.AuthKind = vault.KindSSHPassword
			}
		}
	}
	if r.hostCreator != nil {
		return r.hostCreator.CreateHost(ctx, in)
	}
	return r.createHostFallback(ctx, in)
}

func (r *CapabilityRegistry) updateHostDirect(ctx context.Context, in UpdateHostPortInput) (CreateHostOutput, error) {
	if r.hostCreator != nil {
		return r.hostCreator.UpdateHost(ctx, in)
	}
	return r.updateHostFallback(ctx, in)
}

func (r *CapabilityRegistry) updateHostFallback(ctx context.Context, in UpdateHostPortInput) (CreateHostOutput, error) {
	if r.store == nil || r.vault == nil {
		return CreateHostOutput{}, errors.New("host store or vault unavailable")
	}
	cur, err := r.store.GetHost(ctx, in.ID)
	if err != nil {
		return CreateHostOutput{}, err
	}
	origCur := cur
	oldCredRef := cur.CredRef

	// Validate host target fields BEFORE mutating Vault so invalid updates never leave orphan Vault entries.
	if strings.TrimSpace(in.Name) != "" {
		cur.Name = strings.TrimSpace(in.Name)
	}
	if strings.TrimSpace(in.Host) != "" {
		cur.Host = probe.CanonicalizeHost(in.Host)
	}
	if in.Port > 0 {
		cur.Port = in.Port
	}
	if err := probe.ValidateHostTarget(cur.Host, cur.Port); err != nil {
		return CreateHostOutput{}, err
	}
	checkExpire := cur.ExpireDate
	if in.ExpireDate != "" {
		checkExpire = strings.TrimSpace(in.ExpireDate)
	}
	checkBw := cur.MonthlyBwGB
	if in.MonthlyBwGB != 0 {
		checkBw = in.MonthlyBwGB
	}
	if err := probe.ValidateHostOptionalFields(checkExpire, checkBw); err != nil {
		return CreateHostOutput{}, err
	}
	if strings.TrimSpace(in.Username) != "" {
		cur.Username = strings.TrimSpace(in.Username)
	}

	newCredRef := oldCredRef
	createdNewVaultEntry := false
	mode := strings.ToLower(strings.TrimSpace(in.CredMode))
	switch mode {
	case "", "keep":
		if strings.TrimSpace(in.CredRef) != "" && strings.TrimSpace(in.CredRef) != oldCredRef {
			newCredRef = strings.TrimSpace(in.CredRef)
			if !vault.HasScopePrefix(newCredRef, vault.ScopeSSH) {
				return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: must be under vault://ssh/", newCredRef)
			}
			if _, _, rerr := r.vault.Resolve(ctx, newCredRef); rerr != nil {
				return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: %w", newCredRef, rerr)
			}
		}
	case "existing":
		newCredRef = strings.TrimSpace(in.CredRef)
		if newCredRef == "" {
			return CreateHostOutput{}, errors.New("credRef is required when credMode=existing")
		}
		if !vault.HasScopePrefix(newCredRef, vault.ScopeSSH) {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: must be under vault://ssh/", newCredRef)
		}
		if _, _, rerr := r.vault.Resolve(ctx, newCredRef); rerr != nil {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: %w", newCredRef, rerr)
		}
	case "ssh_password", "ssh_private_key":
		if strings.TrimSpace(in.Secret) == "" {
			return CreateHostOutput{}, errors.New("secret is required for credential rotation")
		}
		kind := vault.KindSSHPassword
		if mode == "ssh_private_key" || strings.Contains(in.Secret, "-----BEGIN ") {
			kind = vault.KindSSHPrivateKey
		}
		meta, verr := r.vault.Store(ctx, vault.ScopeSSH, cur.Name+" SSH", kind, vault.SecretPayload{
			Secret:     in.Secret,
			Passphrase: in.Passphrase,
			Username:   cur.Username,
		})
		in.Secret = ""
		in.Passphrase = ""
		if verr != nil {
			return CreateHostOutput{}, verr
		}
		newCredRef = meta.Ref
		createdNewVaultEntry = true
	default:
		return CreateHostOutput{}, fmt.Errorf("unsupported credMode %q", in.CredMode)
	}

	if in.Tags != nil {
		tb, _ := json.Marshal(in.Tags)
		cur.TagsJSON = string(tb)
	}
	if strings.TrimSpace(in.Role) != "" {
		cur.Role = strings.TrimSpace(in.Role)
	}
	if in.Provider != "" {
		cur.Provider = strings.TrimSpace(in.Provider)
	}
	if in.Region != "" {
		cur.Region = strings.TrimSpace(in.Region)
	}
	if in.ExpireDate != "" {
		cur.ExpireDate = strings.TrimSpace(in.ExpireDate)
	}
	if in.MonthlyBwGB > 0 {
		cur.MonthlyBwGB = in.MonthlyBwGB
	}
	if in.NetworkMode != "" {
		cur.NetworkMode = strings.TrimSpace(in.NetworkMode)
	}
	if in.PortRange != "" {
		cur.PortRange = strings.TrimSpace(in.PortRange)
	}
	if in.InternalIP != "" {
		cur.InternalIP = strings.TrimSpace(in.InternalIP)
	}
	if in.HasSSHRoute {
		cur.SSHRouteMode = nonEmptyStr(in.SSHRouteMode, "system")
		cur.SSHProxyURL = strings.TrimSpace(in.SSHProxyURL)
		cur.SSHJumpHostID = strings.TrimSpace(in.SSHJumpHostID)
		cur.SSHBindNIC = strings.TrimSpace(in.SSHBindNIC)
		cur.ConsoleURL = strings.TrimSpace(in.ConsoleURL)
		cur.ConsoleNote = strings.TrimSpace(in.ConsoleNote)
	}
	if in.HasNotes {
		cur.Notes = in.Notes
	}
	cur.CredRef = newCredRef

	// Preserve live SQLite hosts.auto_tags_json on metadata/manual-tag updates so concurrent
	// probe/heartbeat/workflow auto-tag writes are never clobbered by a stale snapshot.
	cur.AutoTagsJSON = ""
	origCur.AutoTagsJSON = ""
	if err := r.store.UpsertHost(ctx, cur); err != nil {
		if createdNewVaultEntry {
			_ = r.vault.Delete(ctx, newCredRef)
		}
		return CreateHostOutput{}, err
	}
	if newCredRef != oldCredRef {
		if berr := r.vault.BindReference(ctx, newCredRef, "host", cur.ID, "credRef"); berr != nil {
			_ = r.store.UpsertHost(ctx, origCur)
			if createdNewVaultEntry {
				_ = r.vault.Delete(ctx, newCredRef)
			}
			return CreateHostOutput{}, berr
		}
		if oldCredRef != "" {
			_ = r.vault.UnbindReference(ctx, oldCredRef, "host", cur.ID, "credRef")
		}
	}
	targetChanged := !strings.EqualFold(probe.CanonicalizeHost(origCur.Host), probe.CanonicalizeHost(cur.Host)) || origCur.Port != cur.Port
	authChanged := origCur.Username != cur.Username || newCredRef != oldCredRef
	routeChanged := strings.ToLower(strings.TrimSpace(origCur.SSHRouteMode)) != strings.ToLower(strings.TrimSpace(cur.SSHRouteMode)) ||
		strings.TrimSpace(origCur.SSHProxyURL) != strings.TrimSpace(cur.SSHProxyURL) ||
		strings.TrimSpace(origCur.SSHJumpHostID) != strings.TrimSpace(cur.SSHJumpHostID) ||
		strings.TrimSpace(origCur.SSHBindNIC) != strings.TrimSpace(cur.SSHBindNIC)
	if targetChanged || authChanged || routeChanged {
		if targetChanged || authChanged {
			_ = r.store.ResetHostProbeState(ctx, cur.ID, targetChanged)
		}
		if closer, ok := r.sshPort.(interface{ CloseHostClient(string) }); ok {
			closer.CloseHostClient(cur.ID)
		}
		if refreshed, gerr := r.store.GetHost(ctx, cur.ID); gerr == nil {
			cur = refreshed
		}
	}
	if r.emitFn != nil {
		if newCredRef != oldCredRef {
			r.emitFn("vault:updated", map[string]string{"hostId": cur.ID, "credRef": cur.CredRef})
		}
		r.emitFn("vps:updated", cur)
	}
	return CreateHostOutput{
		HostID:       cur.ID,
		Name:         cur.Name,
		Host:         cur.Host,
		Port:         cur.Port,
		Username:     cur.Username,
		CredRef:      cur.CredRef,
		SSHRouteMode: cur.SSHRouteMode,
	}, nil
}

var reAgentHostSlug = lazyre.Regexp{Pattern: `[^a-z0-9-]+`}

func (r *CapabilityRegistry) createHostFallback(ctx context.Context, in CreateHostInput) (CreateHostOutput, error) {
	if r.store == nil || r.vault == nil {
		return CreateHostOutput{}, errors.New("host store or vault unavailable")
	}
	if err := probe.ValidateHostTarget(in.Host, in.Port); err != nil {
		return CreateHostOutput{}, err
	}
	if err := probe.ValidateHostOptionalFields(in.ExpireDate, in.MonthlyBwGB); err != nil {
		return CreateHostOutput{}, err
	}
	in.Host = probe.CanonicalizeHost(in.Host)
	existing, err := r.store.ListHosts(ctx)
	if err != nil {
		return CreateHostOutput{}, err
	}
	for _, ex := range existing {
		if strings.EqualFold(ex.Name, in.Name) {
			return CreateHostOutput{}, fmt.Errorf("duplicate host alias %q already exists", in.Name)
		}
		if strings.EqualFold(probe.CanonicalizeHost(ex.Host), in.Host) && ex.Port == in.Port {
			return CreateHostOutput{}, fmt.Errorf("duplicate host target %s:%d already exists", in.Host, in.Port)
		}
	}

	slug := strings.ToLower(strings.TrimSpace(in.Name))
	slug = strings.ReplaceAll(slug, " ", "-")
	slug = reAgentHostSlug.ReplaceAllString(slug, "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "vps-" + uuid.NewString()[:8]
	}
	for _, ex := range existing {
		if ex.ID == slug {
			slug = slug + "-" + uuid.NewString()[:6]
			break
		}
	}

	credRef := strings.TrimSpace(in.CredRef)
	createdNewVaultEntry := false
	if credRef == "" {
		meta, verr := r.vault.Store(ctx, vault.ScopeSSH, in.Name+" SSH", in.AuthKind, vault.SecretPayload{
			Secret:     in.Secret,
			Passphrase: in.Passphrase,
			Username:   in.Username,
		})
		if verr != nil {
			return CreateHostOutput{}, verr
		}
		credRef = meta.Ref
		createdNewVaultEntry = true
	} else {
		if !vault.HasScopePrefix(credRef, vault.ScopeSSH) {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: must be under vault://ssh/", credRef)
		}
		if _, _, rerr := r.vault.Resolve(ctx, credRef); rerr != nil {
			return CreateHostOutput{}, fmt.Errorf("invalid vault credRef %s: %w", credRef, rerr)
		}
	}

	tagsBytes, _ := json.Marshal(in.Tags)
	rec := store.HostRecord{
		ID:            slug,
		Name:          in.Name,
		Host:          in.Host,
		Port:          in.Port,
		Username:      in.Username,
		CredRef:       credRef,
		TagsJSON:      string(tagsBytes),
		Role:          in.Role,
		Provider:      in.Provider,
		Region:        in.Region,
		ExpireDate:    in.ExpireDate,
		MonthlyBwGB:   in.MonthlyBwGB,
		Status:        "unknown",
		LastRTTMs:     -1,
		FactsJSON:     "{}",
		ProbeJSON:     "{}",
		ZeroWrite:     true,
		NetworkMode:   in.NetworkMode,
		PortRange:     in.PortRange,
		InternalIP:    in.InternalIP,
		SSHRouteMode:  nonEmptyStr(in.SSHRouteMode, "system"),
		SSHProxyURL:   strings.TrimSpace(in.SSHProxyURL),
		SSHJumpHostID: strings.TrimSpace(in.SSHJumpHostID),
		SSHBindNIC:    strings.TrimSpace(in.SSHBindNIC),
		ConsoleURL:    strings.TrimSpace(in.ConsoleURL),
		ConsoleNote:   strings.TrimSpace(in.ConsoleNote),
		Notes:         in.Notes,
	}
	if err := r.store.UpsertHost(ctx, rec); err != nil {
		if createdNewVaultEntry {
			_ = r.vault.Delete(ctx, credRef)
		}
		return CreateHostOutput{}, err
	}
	if err := r.vault.BindReference(ctx, credRef, "host", rec.ID, "credRef"); err != nil {
		_ = r.store.DeleteHost(ctx, rec.ID)
		if createdNewVaultEntry {
			_ = r.vault.Delete(ctx, credRef)
		}
		return CreateHostOutput{}, err
	}
	if r.emitFn != nil {
		r.emitFn("vault:updated", map[string]string{"hostId": rec.ID, "credRef": rec.CredRef})
		r.emitFn("vps:updated", rec)
	}
	return CreateHostOutput{
		HostID:       rec.ID,
		Name:         rec.Name,
		Host:         rec.Host,
		Port:         rec.Port,
		Username:     rec.Username,
		CredRef:      rec.CredRef,
		SSHRouteMode: rec.SSHRouteMode,
	}, nil
}

type parsedSSHRouteArgs struct {
	Provided    bool
	Mode        string
	ProxyURL    string
	JumpHostID  string
	BindNIC     string
	ConsoleURL  string
	ConsoleNote string
}

func extractSSHRouteArgs(args map[string]any) (parsedSSHRouteArgs, error) {
	var out parsedSSHRouteArgs
	if v := stringArg(args, "sshRouteMode"); v != "" {
		out.Provided = true
		out.Mode = v
	}
	if _, ok := args["sshProxyUrl"]; ok {
		out.Provided = true
		out.ProxyURL = stringArg(args, "sshProxyUrl")
	}
	if _, ok := args["sshJumpHostId"]; ok {
		out.Provided = true
		out.JumpHostID = stringArg(args, "sshJumpHostId")
	}
	if _, ok := args["sshBindNic"]; ok {
		out.Provided = true
		out.BindNIC = stringArg(args, "sshBindNic")
	}
	if _, ok := args["consoleUrl"]; ok {
		out.Provided = true
		out.ConsoleURL = stringArg(args, "consoleUrl")
	}
	if _, ok := args["consoleNote"]; ok {
		out.Provided = true
		out.ConsoleNote = stringArg(args, "consoleNote")
	}

	if rawCfg, ok := args["sshRouteConfig"]; ok && rawCfg != nil {
		cfgMap, ok := rawCfg.(map[string]any)
		if !ok {
			return out, errors.New("INVALID_ARGS: sshRouteConfig must be an object")
		}
		for _, forbidden := range []string{"password", "proxyPassword", "secret", "token", "passphrase", "privateKey", "apiKey"} {
			if raw, exists := cfgMap[forbidden]; exists && strings.TrimSpace(fmt.Sprint(raw)) != "" {
				return out, fmt.Errorf("PLAINTEXT_SECRET_FORBIDDEN: sshRouteConfig.%s is not allowed; store credentials in Vault and pass a vault://proxy/* handle", forbidden)
			}
		}
		out.Provided = true
		if v := stringArg(cfgMap, "mode"); v != "" && out.Mode == "" {
			out.Mode = v
		}
		if v := stringArg(cfgMap, "proxyUrl"); v != "" {
			out.ProxyURL = v
		} else if v := stringArg(cfgMap, "sshProxyUrl"); v != "" {
			out.ProxyURL = v
		}
		if ref := stringArg(cfgMap, "proxySecretRef"); ref != "" {
			if !vault.IsValidVaultRef(ref) || !vault.HasScopePrefix(ref, vault.ScopeProxy) {
				return out, errors.New("INVALID_ARGS: sshRouteConfig.proxySecretRef must be an opaque vault://proxy/* handle")
			}
		}
		if v := stringArg(cfgMap, "jumpHostId"); v != "" {
			out.JumpHostID = v
		} else if v := stringArg(cfgMap, "sshJumpHostId"); v != "" {
			out.JumpHostID = v
		}
		if v := stringArg(cfgMap, "bindNic"); v != "" {
			out.BindNIC = v
		} else if v := stringArg(cfgMap, "sshBindNic"); v != "" {
			out.BindNIC = v
		}
		if v := stringArg(cfgMap, "consoleUrl"); v != "" {
			out.ConsoleURL = v
		}
		if v := stringArg(cfgMap, "consoleNote"); v != "" {
			out.ConsoleNote = v
		}
	}
	return out, nil
}

func (r *CapabilityRegistry) validateSSHRouteWithStore(
	ctx context.Context,
	hostID, mode, proxyURL, jumpHostID, bindNIC, consoleURL string,
) (string, error) {
	validatedMode, err := ssh.ValidateSSHRoute(hostID, mode, proxyURL, jumpHostID, bindNIC, consoleURL)
	if err != nil {
		return "", fmt.Errorf("INVALID_ARGS: %w", err)
	}
	if validatedMode == "jump" && r.store != nil {
		hosts, lerr := r.store.ListHosts(ctx)
		if lerr != nil {
			return "", lerr
		}
		byID := make(map[string]store.HostRecord, len(hosts))
		for _, h := range hosts {
			byID[h.ID] = h
		}
		cleanJump := strings.TrimSpace(jumpHostID)
		if _, exists := byID[cleanJump]; !exists {
			return "", fmt.Errorf("INVALID_ARGS: jump host %q does not exist", cleanJump)
		}
		// Multi-hop cycle check (e.g. A -> B -> A) and max 3 hops limit (matches HostService.UpdateHost).
		visited := map[string]bool{}
		if strings.TrimSpace(hostID) != "" {
			visited[strings.TrimSpace(hostID)] = true
		}
		curHop := cleanJump
		for hops := 1; curHop != ""; hops++ {
			if visited[curHop] {
				return "", fmt.Errorf("INVALID_ARGS: %w (%s)", ssh.ErrJumpCycle, curHop)
			}
			if hops > 3 {
				return "", fmt.Errorf("INVALID_ARGS: %w (max 3 jump hops exceeded)", ssh.ErrJumpCycle)
			}
			visited[curHop] = true
			hopHost, ok := byID[curHop]
			if !ok || strings.ToLower(strings.TrimSpace(hopHost.SSHRouteMode)) != "jump" {
				break
			}
			curHop = strings.TrimSpace(hopHost.SSHJumpHostID)
		}
	}
	return validatedMode, nil
}

func (r *CapabilityRegistry) execVPSFactsRead(ctx context.Context, name string, defaultHostIDs []string, caps config.AgentCapabilities, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if !caps.VPSRead {
		return toolExecOutcome{}, fmt.Errorf("%w: CAPABILITY_DISABLED (vpsRead)", ErrCapabilityDisabled)
	}
	hostID := stringArg(args, "hostId")
	if hostID == "" && len(defaultHostIDs) > 0 {
		hostID = defaultHostIDs[0]
	}
	if hostID != "" {
		h, err := r.store.GetHost(ctx, hostID)
		if err != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, err
		}
		var probeRes any
		if (boolArg(args, "probe") || name == "probe_doh") && r.sshPort != nil {
			pr, perr := r.sshPort.RunProbe(ctx, hostID)
			if perr == nil {
				probeRes = pr
				if refreshed, rerr := r.store.GetHost(ctx, hostID); rerr == nil && refreshed.ID != "" {
					h = refreshed
				}
			}
		}
		autoTagsView, mutedAutoTags := buildAgentAutoTagsView(h.AutoTagsJSON)
		out := map[string]any{
			"hostId":        h.ID,
			"name":          h.Name,
			"status":        h.Status,
			"lastRttMs":     h.LastRTTMs,
			"zeroWrite":     h.ZeroWrite,
			"tags":          parseManualTagsJSON(h.TagsJSON),
			"autoTags":      autoTagsView,
			"mutedAutoTags": mutedAutoTags,
			"facts":         json.RawMessage(nonEmptyJSON(h.FactsJSON)),
			"probe":         probeRes,
		}
		return toolExecOutcome{
			Result:     r.sanitizeAgentResult(out),
			ReadOnly:   true,
			DurationMs: time.Since(start).Milliseconds(),
		}, nil
	}
	hosts, err := r.store.ListHosts(ctx)
	if err != nil {
		return toolExecOutcome{}, err
	}
	summaries := make([]map[string]any, 0, len(hosts))
	for _, h := range hosts {
		autoTagsView, mutedAutoTags := buildAgentAutoTagsView(h.AutoTagsJSON)
		summaries = append(summaries, map[string]any{
			"hostId":        h.ID,
			"name":          h.Name,
			"status":        h.Status,
			"lastRttMs":     h.LastRTTMs,
			"zeroWrite":     h.ZeroWrite,
			"tags":          parseManualTagsJSON(h.TagsJSON),
			"autoTags":      autoTagsView,
			"mutedAutoTags": mutedAutoTags,
		})
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(map[string]any{"hosts": summaries}),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}
