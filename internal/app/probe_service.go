package app

import (
	"context"
	"encoding/json"
	"strings"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/subscription"
	"routehelm/internal/workflow"
)

// ProbeService exposes the Wave 21 Dual-Mode Probe Hub & Real-Time Telemetry module (13th Wails service, 10 RPCs).
type ProbeService struct {
	deps *Deps
}

func NewProbeService(deps *Deps) *ProbeService {
	return &ProbeService{deps: deps}
}

func (p *ProbeService) GetHubStatus() probe.ProbeHubStatus {
	return p.deps.ProbeHub.GetHubStatus()
}

func (p *ProbeService) GetAllTelemetry() []probe.HostTelemetryFrame {
	return p.deps.ProbeHub.GetAllTelemetry()
}

func (p *ProbeService) GetHostTelemetry(hostID string) *probe.HostTelemetryFrame {
	return p.deps.ProbeHub.GetHostTelemetry(strings.TrimSpace(hostID))
}

func (p *ProbeService) SaveHubConfig(cfg config.ProbeHubSettings) (config.ProbeHubSettings, error) {
	res, err := p.deps.ProbeHub.SaveHubConfig(context.Background(), cfg)
	return res, p.deps.scrubErr(err)
}

func (p *ProbeService) DeployCloudflareHub(req probe.DeployCloudflareHubRequest) (probe.DeployCloudflareHubResult, error) {
	res, err := p.deps.ProbeHub.DeployCloudflareHub(context.Background(), req)
	return res, p.deps.scrubErr(err)
}

func (p *ProbeService) DeployHostHub(req probe.DeployHostHubRequest) (probe.DeployHostHubResult, error) {
	res, err := p.deps.ProbeHub.DeployHostHub(context.Background(), req)
	return res, p.deps.scrubErr(err)
}

func (p *ProbeService) TestHubConnection() (probe.TestHubConnectionResult, error) {
	res, err := p.deps.ProbeHub.TestHubConnection(context.Background())
	return res, p.deps.scrubErr(err)
}

func (p *ProbeService) ReconnectHub() probe.ProbeHubStatus {
	return p.deps.ProbeHub.Reconnect()
}

func (p *ProbeService) RotateHubTokens(confirm bool) (probe.RotateHubTokensResult, error) {
	res, err := p.deps.ProbeHub.RotateHubTokens(context.Background(), confirm)
	return res, p.deps.scrubErr(err)
}

func (p *ProbeService) DeployProbeToHosts(req probe.DeployProbeToHostsRequest) (probe.DeployProbeToHostsResult, error) {
	res, err := p.deps.ProbeHub.DeployProbeToHosts(context.Background(), req)
	return res, p.deps.scrubErr(err)
}

// ============================================================
// Wave 21 Agent Port Adapters (4 Ports -> internal/agent)
// ============================================================

func toJSONMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func toJSONMapSlice(v any) ([]map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out, nil
}

func decodeFromMap(raw map[string]any, dst any) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// 1. agent.SubscriptionPort adapter
type agentSubscriptionPortBridge struct {
	deps *Deps
}

func (b agentSubscriptionPortBridge) GetOverview(ctx context.Context) (map[string]any, error) {
	sources, err := b.deps.Subscription.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := b.deps.Subscription.ListNodes(ctx, subscription.SubscriptionNodeFilter{})
	if err != nil {
		return nil, err
	}
	routings, err := b.deps.Subscription.ListRoutingProfiles(ctx)
	if err != nil {
		return nil, err
	}
	profiles, err := b.deps.Subscription.ListSubscriptionProfiles(ctx)
	if err != nil {
		return nil, err
	}
	return toJSONMap(map[string]any{
		"sources":              sources,
		"nodes":                nodes,
		"routingProfiles":      routings,
		"subscriptionProfiles": profiles,
	})
}

func (b agentSubscriptionPortBridge) PreviewCompile(ctx context.Context, profileID string) (map[string]any, error) {
	res, err := b.deps.Subscription.PreviewCompile(ctx, strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) SaveSource(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var in subscription.SaveSourceInput
	if err := decodeFromMap(raw, &in); err != nil {
		return nil, err
	}
	res, err := b.deps.Subscription.SaveSource(ctx, in)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) DeleteSource(ctx context.Context, id string) error {
	return b.deps.Subscription.DeleteSource(ctx, strings.TrimSpace(id))
}

func (b agentSubscriptionPortBridge) SyncSource(ctx context.Context, sourceID string) (map[string]any, error) {
	res, err := b.deps.Subscription.SyncSource(ctx, strings.TrimSpace(sourceID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) UpdateNodeTier(ctx context.Context, nodeID, tier string, confirmStrict bool) (map[string]any, error) {
	res, err := b.deps.Subscription.UpdateNodeTier(ctx, strings.TrimSpace(nodeID), tier, confirmStrict)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) SetHostPrimaryNode(ctx context.Context, hostID, nodeID string) (map[string]any, error) {
	list, err := b.deps.Subscription.SetHostPrimaryNode(ctx, strings.TrimSpace(hostID), strings.TrimSpace(nodeID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(map[string]any{"hostId": hostID, "nodeId": nodeID, "nodes": list})
}

func (b agentSubscriptionPortBridge) SaveNode(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var in subscription.ProxyNode
	if err := decodeFromMap(raw, &in); err != nil {
		return nil, err
	}
	res, err := b.deps.Subscription.SaveNode(ctx, in)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) DeleteNode(ctx context.Context, id string) error {
	return b.deps.Subscription.DeleteNode(ctx, strings.TrimSpace(id))
}

func (b agentSubscriptionPortBridge) ImportNodesFromText(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var in subscription.ImportNodesInput
	if err := decodeFromMap(raw, &in); err != nil {
		return nil, err
	}
	res, err := b.deps.Subscription.ImportNodesFromText(ctx, in)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) SaveRoutingProfile(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var in subscription.RoutingProfile
	if err := decodeFromMap(raw, &in); err != nil {
		return nil, err
	}
	res, err := b.deps.Subscription.SaveRoutingProfile(ctx, in)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) DeleteRoutingProfile(ctx context.Context, id string) error {
	return b.deps.Subscription.DeleteRoutingProfile(ctx, strings.TrimSpace(id))
}

func (b agentSubscriptionPortBridge) SaveSubscriptionProfile(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var in subscription.SubscriptionProfile
	if err := decodeFromMap(raw, &in); err != nil {
		return nil, err
	}
	res, err := b.deps.Subscription.SaveSubscriptionProfile(ctx, in)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) DeleteSubscriptionProfile(ctx context.Context, id string) error {
	return b.deps.Subscription.DeleteSubscriptionProfile(ctx, strings.TrimSpace(id))
}

func (b agentSubscriptionPortBridge) InitPublishHost(ctx context.Context, hostID, remoteDir, publicBaseURL string, confirmed bool) (map[string]any, error) {
	res, err := b.deps.Subscription.InitPublishHost(ctx, strings.TrimSpace(hostID), remoteDir, publicBaseURL, confirmed)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) PublishSubscription(ctx context.Context, profileID string) (map[string]any, error) {
	res, err := b.deps.Subscription.PublishSubscription(ctx, strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) SimulateRoute(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var in subscription.SimulateRouteInput
	if err := decodeFromMap(raw, &in); err != nil {
		return nil, err
	}
	res, err := b.deps.Subscription.SimulateRoute(ctx, in)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

type agentTerminalSnippetPortBridge struct {
	deps *Deps
}

func (b agentTerminalSnippetPortBridge) ListSnippets(_ context.Context) ([]map[string]any, error) {
	if b.deps == nil || b.deps.Config == nil {
		return []map[string]any{}, nil
	}
	list := b.deps.Config.ListTerminalSnippets()
	out := make([]map[string]any, 0, len(list))
	for _, sn := range list {
		m, err := toJSONMap(sn)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (b agentTerminalSnippetPortBridge) SaveSnippets(_ context.Context, snippets []map[string]any) ([]map[string]any, error) {
	if b.deps == nil || b.deps.Config == nil {
		return []map[string]any{}, nil
	}
	typed := make([]config.TerminalSnippet, 0, len(snippets))
	for _, raw := range snippets {
		var sn config.TerminalSnippet
		if err := decodeFromMap(raw, &sn); err != nil {
			return nil, err
		}
		typed = append(typed, sn)
	}
	settings, saved, rev, err := b.deps.Config.SaveTerminalSnippetsWithRev(typed)
	if err != nil {
		return nil, err
	}
	b.deps.emitSettingsUpdated(rev, settings)
	out := make([]map[string]any, 0, len(saved))
	for _, sn := range saved {
		m, merr := toJSONMap(sn)
		if merr != nil {
			return nil, merr
		}
		out = append(out, m)
	}
	return out, nil
}

func (b agentSubscriptionPortBridge) RotatePublishToken(ctx context.Context, profileID string) (map[string]any, error) {
	res, err := b.deps.Subscription.RotatePublishToken(ctx, strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) RevokeSubscription(ctx context.Context, profileID string) (map[string]any, error) {
	res, err := b.deps.Subscription.RevokeSubscription(ctx, strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentSubscriptionPortBridge) ExportLocalSubscription(ctx context.Context, profileID, _ string) (map[string]any, error) {
	// Confined strictly to <homeDir>/exports/ for zero arbitrary local path writes
	res, err := b.deps.Subscription.ExportLocalSubscription(ctx, strings.TrimSpace(profileID), "")
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

// 2. agent.ProbeHubPort adapter
type agentProbeHubPortBridge struct {
	deps *Deps
}

func (b agentProbeHubPortBridge) GetHubStatus(_ context.Context) (map[string]any, error) {
	return toJSONMap(b.deps.ProbeHub.GetHubStatus())
}

func (b agentProbeHubPortBridge) GetAllTelemetry(_ context.Context) ([]map[string]any, error) {
	return toJSONMapSlice(b.deps.ProbeHub.GetAllTelemetry())
}

func (b agentProbeHubPortBridge) GetHostTelemetry(_ context.Context, hostID string) (map[string]any, error) {
	frame := b.deps.ProbeHub.GetHostTelemetry(strings.TrimSpace(hostID))
	if frame == nil {
		return nil, nil
	}
	return toJSONMap(frame)
}

func (b agentProbeHubPortBridge) SaveHubConfig(ctx context.Context, raw map[string]any) (map[string]any, error) {
	cfg := b.deps.Config.Get().ProbeHub
	if err := decodeFromMap(raw, &cfg); err != nil {
		return nil, err
	}
	saved, err := b.deps.ProbeHub.SaveHubConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return toJSONMap(saved)
}

func (b agentProbeHubPortBridge) DeployCloudflareHub(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var req probe.DeployCloudflareHubRequest
	if err := decodeFromMap(raw, &req); err != nil {
		return nil, err
	}
	res, err := b.deps.ProbeHub.DeployCloudflareHub(ctx, req)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentProbeHubPortBridge) DeployHostHub(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var req probe.DeployHostHubRequest
	if err := decodeFromMap(raw, &req); err != nil {
		return nil, err
	}
	res, err := b.deps.ProbeHub.DeployHostHub(ctx, req)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentProbeHubPortBridge) TestHubConnection(ctx context.Context) (map[string]any, error) {
	res, err := b.deps.ProbeHub.TestHubConnection(ctx)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentProbeHubPortBridge) ReconnectHub(_ context.Context) (map[string]any, error) {
	return toJSONMap(b.deps.ProbeHub.Reconnect())
}

func (b agentProbeHubPortBridge) RotateHubTokens(ctx context.Context, confirm bool) (map[string]any, error) {
	res, err := b.deps.ProbeHub.RotateHubTokens(ctx, confirm)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentProbeHubPortBridge) DeployProbeToHosts(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var req probe.DeployProbeToHostsRequest
	if err := decodeFromMap(raw, &req); err != nil {
		return nil, err
	}
	res, err := b.deps.ProbeHub.DeployProbeToHosts(ctx, req)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

// 3. agent.DirectNICPort adapter
type agentDirectNICPortBridge struct {
	deps *Deps
}

func (b agentDirectNICPortBridge) ListPhysicalNICs(_ context.Context) ([]map[string]any, error) {
	nics, err := b.deps.HostSvc.ListPhysicalNICs()
	if err != nil {
		return nil, err
	}
	return toJSONMapSlice(nics)
}

func (b agentDirectNICPortBridge) ProbePhysicalDirect(_ context.Context, hostID, preferredNIC string) (map[string]any, error) {
	res, err := b.deps.HostSvc.ProbePhysicalDirect(strings.TrimSpace(hostID), strings.TrimSpace(preferredNIC))
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

// 4. agent.WorkflowManagePort adapter
type agentWorkflowManagePortBridge struct {
	deps *Deps
}

func (b agentWorkflowManagePortBridge) CloneTemplate(ctx context.Context, templateID, customName string, targetHostIDs []string) (map[string]any, error) {
	def, err := b.deps.Workflow.CloneTemplate(ctx, templateID, customName, targetHostIDs)
	if err != nil {
		return nil, err
	}
	return toJSONMap(def)
}

func (b agentWorkflowManagePortBridge) SaveWorkflow(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var def workflow.Definition
	if err := decodeFromMap(raw, &def); err != nil {
		return nil, err
	}
	saved, err := b.deps.Workflow.SaveWorkflow(ctx, def)
	if err != nil {
		return nil, err
	}
	return toJSONMap(saved)
}

func (b agentWorkflowManagePortBridge) SetCronEnabled(ctx context.Context, workflowID, cronExpr string, enabled bool) (map[string]any, error) {
	saved, err := b.deps.Workflow.SetCronEnabled(ctx, workflowID, cronExpr, enabled)
	if err != nil {
		return nil, err
	}
	return toJSONMap(saved)
}

func (b agentWorkflowManagePortBridge) DeleteCustomNode(_ context.Context, id string) error {
	return b.deps.Workflow.DeleteCustomNode(strings.TrimSpace(id))
}

func (b agentWorkflowManagePortBridge) ResetOfficialCustomNode(_ context.Context, id string) (map[string]any, error) {
	cn, err := b.deps.Workflow.ResetOfficialCustomNode(strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	return toJSONMap(cn)
}

func (b agentWorkflowManagePortBridge) TestStep(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var req workflow.TestStepRequest
	if err := decodeFromMap(raw, &req); err != nil {
		return nil, err
	}
	res, err := b.deps.Workflow.TestStep(ctx, req)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentWorkflowManagePortBridge) PreviewStepPlan(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var req workflow.PreviewStepPlanRequest
	if err := decodeFromMap(raw, &req); err != nil {
		return nil, err
	}
	res, err := b.deps.Workflow.PreviewStepPlan(ctx, req)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentWorkflowManagePortBridge) PreviewWorkflowPlan(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var req workflow.PreviewWorkflowPlanRequest
	if err := decodeFromMap(raw, &req); err != nil {
		return nil, err
	}
	res, err := b.deps.Workflow.PreviewWorkflowPlan(ctx, req)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

// Wave 25 agent.WorkflowWave25Port methods
func (b agentWorkflowManagePortBridge) GetWorkflowDefinition(ctx context.Context, workflowID string) (map[string]any, error) {
	def, err := b.deps.Workflow.GetWorkflow(ctx, strings.TrimSpace(workflowID))
	if err != nil {
		return nil, err
	}
	return toJSONMap(def)
}

func (b agentWorkflowManagePortBridge) GetTrustOverview(ctx context.Context, workflowID string) (map[string]any, error) {
	res, err := b.deps.Workflow.GetTrustOverview(ctx, workflow.Definition{ID: strings.TrimSpace(workflowID)}, "zh-CN")
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentWorkflowManagePortBridge) RunTrustedWorkflow(ctx context.Context, workflowID string, inputs map[string]any, hostIDs []string, mode, failPolicy string) (map[string]any, error) {
	res, err := b.deps.Workflow.RunWorkflow(ctx, workflow.RunRequest{
		WorkflowID:    strings.TrimSpace(workflowID),
		Inputs:        inputs,
		HostIDs:       hostIDs,
		Mode:          mode,
		FailPolicy:    failPolicy,
		TriggerSource: "agent",
		TrustAndRun:   false,
	})
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}

func (b agentWorkflowManagePortBridge) DistillWorkflowFromSession(ctx context.Context, raw map[string]any) (map[string]any, error) {
	var req workflow.DistillWorkflowRequest
	if err := decodeFromMap(raw, &req); err != nil {
		return nil, err
	}
	res, err := b.deps.Workflow.DistillWorkflowFromSession(ctx, req)
	if err != nil {
		return nil, err
	}
	return toJSONMap(res)
}
