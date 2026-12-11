package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"routehelm/internal/agent"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/vault"
)

type sshPortBridge struct {
	deps *Deps
}

func (b sshPortBridge) ExecCommand(ctx context.Context, hostID, command string, opts agent.ExecBridgeOpts) (agent.ExecBridgeResult, error) {
	res, err := b.deps.SSH.ExecCommand(ctx, hostID, command, ssh.ExecOptions{
		Timeout:        opts.Timeout,
		MaxOutputBytes: opts.MaxOutputBytes,
		Mutating:       opts.Mutating,
	})
	return agent.ExecBridgeResult{
		HostID:     res.HostID,
		Command:    res.Command,
		ExitCode:   res.ExitCode,
		Stdout:     res.Stdout,
		Stderr:     res.Stderr,
		DurationMs: res.DurationMs,
		Truncated:  res.Truncated,
	}, err
}

func (b sshPortBridge) ReadTextPreview(ctx context.Context, hostID, remotePath string) (agent.SFTPPreviewResult, error) {
	res, err := b.deps.SSH.ReadTextPreview(ctx, hostID, remotePath, 64*1024)
	return agent.SFTPPreviewResult{
		Path:     res.Path,
		Size:     res.Size,
		Content:  res.Content,
		IsBinary: res.IsBinary,
		TooLarge: res.TooLarge,
	}, err
}

func (b sshPortBridge) SaveTextFile(ctx context.Context, hostID, remotePath, content string, createBackup bool) (agent.SFTPSaveResult, error) {
	res, err := b.deps.SSH.SaveTextFile(ctx, hostID, remotePath, content, createBackup)
	return agent.SFTPSaveResult{
		Path:       res.Path,
		BackupPath: res.BackupPath,
		Bytes:      res.Bytes,
	}, err
}

func (b sshPortBridge) RunProbe(ctx context.Context, hostID string) (any, error) {
	return probe.RunHostProbe(ctx, b.deps.SSH, b.deps.Store, hostID)
}

func (b sshPortBridge) Chmod(ctx context.Context, hostID, remotePath, modeOctal string) (map[string]any, error) {
	entry, err := b.deps.SSH.Chmod(ctx, hostID, remotePath, modeOctal)
	if err != nil {
		return nil, err
	}
	return toJSONMap(entry)
}

type agentHostCreatorBridge struct {
	deps *Deps
}

func (b agentHostCreatorBridge) CreateHost(_ context.Context, in agent.CreateHostInput) (agent.CreateHostOutput, error) {
	res, err := b.deps.HostSvc.AddHost(AddHostInput{
		Name:          in.Name,
		Host:          in.Host,
		Port:          in.Port,
		Username:      in.Username,
		AuthKind:      in.AuthKind,
		Secret:        in.Secret,
		Passphrase:    in.Passphrase,
		CredRef:       in.CredRef,
		Role:          in.Role,
		Tags:          in.Tags,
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
		SkipProbe:     in.SkipProbe,
	})
	if err != nil {
		return agent.CreateHostOutput{}, err
	}
	return agent.CreateHostOutput{
		HostID:       res.Host.ID,
		Name:         res.Host.Name,
		Host:         res.Host.Host,
		Port:         res.Host.Port,
		Username:     res.Host.Username,
		CredRef:      res.Host.CredRef,
		SSHRouteMode: res.Host.SSHRouteMode,
	}, nil
}

func (b agentHostCreatorBridge) UpdateHost(_ context.Context, in agent.UpdateHostPortInput) (agent.CreateHostOutput, error) {
	defer func() {
		in.Secret = ""
		in.Passphrase = ""
	}()
	notes := in.Notes
	if !in.HasNotes {
		if cur, gerr := b.deps.HostSvc.GetHost(in.ID); gerr == nil {
			notes = cur.Notes
		}
	}
	updated, err := b.deps.HostSvc.UpdateHost(UpdateHostInput{
		ID:              in.ID,
		Name:            in.Name,
		Host:            in.Host,
		Port:            in.Port,
		Username:        in.Username,
		CredMode:        in.CredMode,
		Secret:          in.Secret,
		Passphrase:      in.Passphrase,
		CredRef:         in.CredRef,
		Role:            in.Role,
		Tags:            in.Tags,
		Provider:        in.Provider,
		Region:          in.Region,
		ExpireDate:      in.ExpireDate,
		MonthlyBwGB:     in.MonthlyBwGB,
		NetworkMode:     in.NetworkMode,
		PortRange:       in.PortRange,
		InternalIP:      in.InternalIP,
		SSHRouteMode:    in.SSHRouteMode,
		SSHProxyURL:     in.SSHProxyURL,
		SSHJumpHostID:   in.SSHJumpHostID,
		SSHBindNIC:      in.SSHBindNIC,
		ConsoleURL:      in.ConsoleURL,
		ConsoleNote:     in.ConsoleNote,
		Notes:           notes,
		replaceSSHRoute: in.HasSSHRoute,
	})
	if err != nil {
		return agent.CreateHostOutput{}, err
	}
	return agent.CreateHostOutput{
		HostID:       updated.ID,
		Name:         updated.Name,
		Host:         updated.Host,
		Port:         updated.Port,
		Username:     updated.Username,
		CredRef:      updated.CredRef,
		SSHRouteMode: updated.SSHRouteMode,
	}, nil
}

// AgentService exposes Wave 3 Agent endpoints to Wails v3 bindings and HTTP RPC.
type AgentService struct {
	deps *Deps
}

func NewAgentService(deps *Deps) *AgentService {
	return &AgentService{deps: deps}
}

func (a *AgentService) ProbeMagpie() agent.MagpieStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.deps.Agent.ProbeMagpie(ctx)
}

func (a *AgentService) PreviewPromptSecrets(raw string) vault.AirlockResult {
	if a == nil || a.deps == nil || a.deps.Agent == nil {
		return vault.PreviewPromptAirlock(raw, nil)
	}
	return a.deps.Agent.PreviewPromptAirlock(raw)
}

func (a *AgentService) SyncModelsDev() agent.ModelsDevCatalog {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return a.deps.Agent.SyncModelsDev(ctx)
}

// ProbeProviderModels checks a provider endpoint + optional API key against
// GET {base}/models and returns the live model list. Used by the settings form
// so users never have to hand-type a comma-separated model list again.
func (a *AgentService) ProbeProviderModels(in agent.ProviderModelProbeInput) agent.ProviderModelProbeResult {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := a.deps.Agent.ProbeProviderModels(ctx, in)
	if res.Error != "" && a.deps != nil {
		res.Error = a.deps.scrubErr(errors.New(res.Error)).Error()
	}
	return res
}

func (a *AgentService) ListCatalogProviders() agent.ModelsDevCatalog {
	return a.deps.Agent.ListCatalogProviders()
}

func (a *AgentService) SearchModels(query, providerID string) []agent.CatalogModel {
	return a.deps.Agent.SearchModels(query, providerID)
}

func (a *AgentService) ListCapabilities() []agent.CapabilityMeta {
	return a.deps.Agent.ListCapabilities()
}

func (a *AgentService) ListSkills() []agent.SkillSOP {
	return a.deps.Agent.ListSkills()
}

func (a *AgentService) ListSessions(filter agent.SessionFilter) ([]agent.SessionDTO, error) {
	res, err := a.deps.Agent.ListSessions(context.Background(), filter)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) CreateSession(in agent.CreateSessionInput) (agent.SessionDTO, error) {
	res, err := a.deps.Agent.CreateSession(context.Background(), in)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) OpenOrResumeSetupSession(in OpenSetupSessionInput) (OpenSetupSessionResult, error) {
	res, err := a.deps.openOrResumeSetupSession(context.Background(), in)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) GetSession(sessionID string) (agent.SessionDetail, error) {
	res, err := a.deps.Agent.GetSession(context.Background(), sessionID)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) UpdateSession(in agent.UpdateSessionInput) (agent.SessionDTO, error) {
	res, err := a.deps.Agent.UpdateSession(context.Background(), in)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) RenameSession(sessionID, title string) (agent.SessionDTO, error) {
	res, err := a.deps.Agent.RenameSession(context.Background(), sessionID, title)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) DeleteSession(sessionID string) error {
	return a.deps.scrubErr(a.deps.Agent.DeleteSession(context.Background(), sessionID))
}

func (a *AgentService) ForkSession(sessionID, messageID, newTitle string) (agent.SessionDetail, error) {
	res, err := a.deps.Agent.ForkSession(context.Background(), sessionID, messageID, newTitle)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) RewindSession(sessionID, fromMessageID string) (agent.SessionDetail, error) {
	res, err := a.deps.Agent.RewindSession(context.Background(), sessionID, fromMessageID)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) CompactSession(sessionID string) (agent.SessionDetail, error) {
	res, err := a.deps.Agent.CompactSession(context.Background(), sessionID)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) ExportSession(sessionID, format string) (agent.ExportResult, error) {
	res, err := a.deps.Agent.ExportSession(context.Background(), sessionID, format)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) MarkSessionRead(sessionID string) error {
	return a.deps.scrubErr(a.deps.Agent.MarkSessionRead(context.Background(), sessionID))
}

func (a *AgentService) UnreadCronCount() int {
	return a.deps.Agent.UnreadCronCount(context.Background())
}

func (a *AgentService) ListPendingHITL() ([]agent.HITLState, error) {
	res, err := a.deps.Agent.ListPendingHITL(context.Background())
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) ListPendingSecretPrompts() ([]agent.SecretPromptState, error) {
	res, err := a.deps.Agent.ListPendingSecretPrompts(context.Background())
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) ResolveSecretInput(sessionID, requestID string, payload agent.ResolveSecretInputPayload) (agent.SecretPromptState, error) {
	defer func() {
		payload.Secret = ""
		payload.Passphrase = ""
	}()
	res, err := a.deps.Agent.ResolveSecretInput(context.Background(), sessionID, requestID, payload)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) SendMessage(in agent.SendMessageInput) (agent.SendMessageAck, error) {
	res, err := a.deps.Agent.SendMessage(context.Background(), in)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) StopRun(runID string) error {
	return a.deps.scrubErr(a.deps.Agent.StopRun(strings.TrimSpace(runID)))
}

func (a *AgentService) ApproveHITL(approvalID, editedCommand, mode, failPolicy string) (agent.HITLState, error) {
	res, err := a.deps.Agent.ApproveHITL(context.Background(), approvalID, editedCommand, mode, failPolicy)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) RejectHITL(approvalID, reason string) (agent.HITLState, error) {
	res, err := a.deps.Agent.RejectHITL(context.Background(), approvalID, reason)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) RetryMultiHost(approvalID, hostID string) (agent.HITLState, error) {
	res, err := a.deps.Agent.RetryHost(context.Background(), approvalID, hostID)
	return res, a.deps.scrubErr(err)
}

// --- Wave 25 D8: Scoped Session-Host Approval & Batch HITL Actions ---

func (a *AgentService) ApproveHITLWithScope(approvalID, editedCommand string, grantSessionHost bool) (agent.HITLState, error) {
	res, err := a.deps.Agent.ApproveHITLWithScope(context.Background(), approvalID, editedCommand, "", "", grantSessionHost)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) ApproveHITLBatch(approvalIDs []string, grantSessionHost bool) ([]agent.HITLState, error) {
	res, err := a.deps.Agent.ApproveHITLBatch(context.Background(), approvalIDs, grantSessionHost)
	return res, a.deps.scrubErr(err)
}

func (a *AgentService) RejectHITLBatch(approvalIDs []string, reason string) ([]agent.HITLState, error) {
	res, err := a.deps.Agent.RejectHITLBatch(context.Background(), approvalIDs, reason)
	return res, a.deps.scrubErr(err)
}

var _ agent.SubscriptionConnectivityPort = (*agentSubscriptionPortBridge)(nil)

func (b agentSubscriptionPortBridge) TestProfileConnectivity(ctx context.Context, profileID string) (map[string]any, error) {
	res, err := b.deps.Subscription.TestProfileConnectivity(ctx, strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}
