package agent

import "context"

// WorkflowPlanPreviewPort bridges Wave 24 transparent playbook execution-plan
// preview (Workflow.PreviewStepPlan & Workflow.PreviewWorkflowPlan) into
// internal/agent without creating circular imports or breaking existing mocks.
// Adapters may either implement these methods directly on WorkflowManagePort
// or WorkflowPort (auto-detected via interface assertion) or register explicitly
// via Manager.SetWorkflowPlanPreviewPort.
type WorkflowPlanPreviewPort interface {
	PreviewStepPlan(ctx context.Context, raw map[string]any) (map[string]any, error)
	PreviewWorkflowPlan(ctx context.Context, raw map[string]any) (map[string]any, error)
}

func (m *Manager) SetWorkflowPlanPreviewPort(p WorkflowPlanPreviewPort) {
	m.mu.Lock()
	m.workflowPlanPreviewPort = p
	if m.caps != nil {
		m.caps.workflowPlanPreviewPort = p
	}
	m.mu.Unlock()
}
