package agent

import "context"

// SubscriptionPort bridges the internal/subscription domain into internal/agent
// without creating circular package imports. All outputs are scrubbed of secrets.
type SubscriptionPort interface {
	GetOverview(ctx context.Context) (map[string]any, error)
	PreviewCompile(ctx context.Context, profileID string) (map[string]any, error)
	SaveSource(ctx context.Context, raw map[string]any) (map[string]any, error)
	DeleteSource(ctx context.Context, id string) error
	SyncSource(ctx context.Context, sourceID string) (map[string]any, error)
	UpdateNodeTier(ctx context.Context, nodeID, tier string, confirmStrict bool) (map[string]any, error)
	SetHostPrimaryNode(ctx context.Context, hostID, nodeID string) (map[string]any, error)
	SaveNode(ctx context.Context, raw map[string]any) (map[string]any, error)
	DeleteNode(ctx context.Context, id string) error
	ImportNodesFromText(ctx context.Context, raw map[string]any) (map[string]any, error)
	SaveRoutingProfile(ctx context.Context, raw map[string]any) (map[string]any, error)
	DeleteRoutingProfile(ctx context.Context, id string) error
	SaveSubscriptionProfile(ctx context.Context, raw map[string]any) (map[string]any, error)
	DeleteSubscriptionProfile(ctx context.Context, id string) error
	InitPublishHost(ctx context.Context, hostID, remoteDir, publicBaseURL string, confirmed bool) (map[string]any, error)
	PublishSubscription(ctx context.Context, profileID string) (map[string]any, error)
	RotatePublishToken(ctx context.Context, profileID string) (map[string]any, error)
	RevokeSubscription(ctx context.Context, profileID string) (map[string]any, error)
	ExportLocalSubscription(ctx context.Context, profileID, destPath string) (map[string]any, error)
}

// SubscriptionConnectivityPort optionally extends SubscriptionPort with on-demand
// profile compile & outbound group reachability testing (TestProfileConnectivity).
// Type-asserted from SubscriptionPort so existing mocks stay 100% backward compatible.
type SubscriptionConnectivityPort interface {
	TestProfileConnectivity(ctx context.Context, profileID string) (map[string]any, error)
}

// ProbeHubPort bridges the Wave 21 dual-mode ProbeHub & passive WebSocket telemetry
// receiver into internal/agent (read-only telemetry + HITL-gated hub management).
type ProbeHubPort interface {
	GetHubStatus(ctx context.Context) (map[string]any, error)
	GetAllTelemetry(ctx context.Context) ([]map[string]any, error)
	GetHostTelemetry(ctx context.Context, hostID string) (map[string]any, error)
	SaveHubConfig(ctx context.Context, raw map[string]any) (map[string]any, error)
	DeployCloudflareHub(ctx context.Context, raw map[string]any) (map[string]any, error)
	DeployHostHub(ctx context.Context, raw map[string]any) (map[string]any, error)
	TestHubConnection(ctx context.Context) (map[string]any, error)
	ReconnectHub(ctx context.Context) (map[string]any, error)
	RotateHubTokens(ctx context.Context, confirm bool) (map[string]any, error)
	DeployProbeToHosts(ctx context.Context, raw map[string]any) (map[string]any, error)
}

// DirectNICPort exposes local NIC enumeration and direct-NIC TCP reachability testing
// (bypassing system TUN) to the read-only vps_direct_nic_probe Agent tool.
type DirectNICPort interface {
	ListPhysicalNICs(ctx context.Context) ([]map[string]any, error)
	ProbePhysicalDirect(ctx context.Context, hostID, preferredNIC string) (map[string]any, error)
}

// WorkflowManagePort extends WorkflowPort with Wave 21 HITL-gated persistent workflow
// saving/cloning/cron scheduling and custom node delete/reset operations.
type WorkflowManagePort interface {
	CloneTemplate(ctx context.Context, templateID, customName string, targetHostIDs []string) (map[string]any, error)
	SaveWorkflow(ctx context.Context, raw map[string]any) (map[string]any, error)
	SetCronEnabled(ctx context.Context, workflowID, cronExpr string, enabled bool) (map[string]any, error)
	DeleteCustomNode(ctx context.Context, id string) error
	ResetOfficialCustomNode(ctx context.Context, id string) (map[string]any, error)
}

func (m *Manager) SetSubscriptionPort(p SubscriptionPort) {
	m.mu.Lock()
	m.subscriptionPort = p
	if m.caps != nil {
		m.caps.subscriptionPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetProbeHubPort(p ProbeHubPort) {
	m.mu.Lock()
	m.probeHubPort = p
	if m.caps != nil {
		m.caps.probeHubPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetDirectNICPort(p DirectNICPort) {
	m.mu.Lock()
	m.directNICPort = p
	if m.caps != nil {
		m.caps.directNICPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetWorkflowManagePort(p WorkflowManagePort) {
	m.mu.Lock()
	m.workflowManagePort = p
	if m.caps != nil {
		m.caps.workflowManagePort = p
	}
	m.mu.Unlock()
}
