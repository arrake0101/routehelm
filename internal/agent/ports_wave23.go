package agent

import "context"

// WorkflowStepTestPort bridges Wave 23 single-step live runbook execution
// (Workflow.TestStep) into internal/agent without creating circular imports
// or breaking existing WorkflowPort / WorkflowManagePort mocks.
// Adapters may either implement TestStep directly on WorkflowManagePort or
// WorkflowPort (auto-detected via interface assertion) or register explicitly
// via Manager.SetWorkflowStepTestPort.
type WorkflowStepTestPort interface {
	TestStep(ctx context.Context, raw map[string]any) (map[string]any, error)
}

func (m *Manager) SetWorkflowStepTestPort(p WorkflowStepTestPort) {
	m.mu.Lock()
	m.workflowStepTestPort = p
	if m.caps != nil {
		m.caps.workflowStepTestPort = p
	}
	m.mu.Unlock()
}
