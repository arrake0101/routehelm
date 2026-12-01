package agent

import "context"

// WorkflowWave25Port bridges Wave 25 TrustDigest verification, incremental
// workflow updates, session-to-workflow distillation (/flow), and trust-aware
// workflow runs into internal/agent without creating circular imports or
// breaking existing WorkflowPort / WorkflowManagePort mocks.
// Adapters may either implement these methods directly on WorkflowManagePort
// or WorkflowPort (auto-detected via interface assertion) or register explicitly
// via Manager.SetWorkflowWave25Port.
type WorkflowWave25Port interface {
	GetWorkflowDefinition(ctx context.Context, workflowID string) (map[string]any, error)
	GetTrustOverview(ctx context.Context, workflowID string) (map[string]any, error)
	RunTrustedWorkflow(ctx context.Context, workflowID string, inputs map[string]any, hostIDs []string, mode, failPolicy string) (map[string]any, error)
	DistillWorkflowFromSession(ctx context.Context, raw map[string]any) (map[string]any, error)
}

func (m *Manager) SetWorkflowWave25Port(p WorkflowWave25Port) {
	m.mu.Lock()
	m.workflowWave25Port = p
	if m.caps != nil {
		m.caps.workflowWave25Port = p
	}
	m.mu.Unlock()
}
