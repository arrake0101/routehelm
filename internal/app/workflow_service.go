package app

import (
	"context"
	"strings"

	"routehelm/internal/workflow"
	"routehelm/internal/workflow/blocks"
)

type WorkflowService struct {
	deps *Deps
}

func NewWorkflowService(deps *Deps) *WorkflowService {
	return &WorkflowService{deps: deps}
}

func (w *WorkflowService) ListBlocks() []blocks.BlockMeta {
	return w.deps.Workflow.ListBlocks()
}

func (w *WorkflowService) ListTemplates() []workflow.OfficialTemplateMeta {
	return w.deps.Workflow.ListTemplates()
}

func (w *WorkflowService) ListWorkflows() ([]workflow.Definition, error) {
	res, err := w.deps.Workflow.ListWorkflows(context.Background())
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) GetWorkflow(id string) (workflow.Definition, error) {
	res, err := w.deps.Workflow.GetWorkflow(context.Background(), strings.TrimSpace(id))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) CloneTemplate(templateID, customName string, targetHostIDs []string) (workflow.Definition, error) {
	res, err := w.deps.Workflow.CloneTemplate(context.Background(), templateID, customName, targetHostIDs)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) SaveWorkflow(def workflow.Definition) (workflow.Definition, error) {
	res, err := w.deps.Workflow.SaveWorkflow(context.Background(), def)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) DeleteWorkflow(id string) error {
	return w.deps.scrubErr(w.deps.Workflow.DeleteWorkflow(context.Background(), id))
}

func (w *WorkflowService) SetCronEnabled(id, cronExpr string, enabled bool) (workflow.Definition, error) {
	res, err := w.deps.Workflow.SetCronEnabled(context.Background(), id, cronExpr, enabled)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ValidateWorkflow(def workflow.Definition) workflow.ValidationReport {
	return w.deps.Workflow.ValidateWorkflow(def)
}

func (w *WorkflowService) RunWorkflow(req workflow.RunRequest) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.RunWorkflow(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) StartRun(req workflow.RunRequest) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.RunWorkflow(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) StartBatchRun(req workflow.BatchRunRequest) (workflow.BatchRunResult, error) {
	res, err := w.deps.Workflow.StartBatchRun(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) RerunFromNode(req workflow.RerunFromNodeRequest) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.RerunFromNode(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ResolveApproval(req workflow.ResolveApprovalRequest) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.ResolveApproval(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) GetRunArtifacts(runID string) ([]workflow.WorkflowArtifact, error) {
	res, err := w.deps.Workflow.GetRunArtifacts(context.Background(), strings.TrimSpace(runID))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) RetryRunHost(runID, hostID string) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.RetryRunHost(context.Background(), runID, hostID)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ResolveManualGate(runID, nodeID, optionID string) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.ResolveManualGate(context.Background(), runID, nodeID, optionID)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) TriggerCronNow(workflowID string) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.TriggerCronNow(context.Background(), workflowID)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ListRuns(workflowID string, limit int) ([]workflow.RunDetail, error) {
	res, err := w.deps.Workflow.ListRuns(context.Background(), workflowID, limit)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) GetRunDetail(runID string) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.GetRunDetail(context.Background(), runID)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ListActiveCronSessions() []map[string]string {
	return w.deps.Workflow.ListActiveCronSessions()
}

// --- Wave 19: Custom Node Registry & Local Script Inspector ---

func (w *WorkflowService) ListCustomNodes() []workflow.CustomNodeDef {
	return w.deps.Workflow.ListCustomNodes()
}

func (w *WorkflowService) GetCustomNode(id string) (workflow.CustomNodeDef, error) {
	res, err := w.deps.Workflow.GetCustomNode(strings.TrimSpace(id))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) SaveCustomNode(def workflow.CustomNodeDef) (workflow.CustomNodeDef, error) {
	res, err := w.deps.Workflow.SaveCustomNode(def)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) DeleteCustomNode(id string) error {
	return w.deps.scrubErr(w.deps.Workflow.DeleteCustomNode(strings.TrimSpace(id)))
}

func (w *WorkflowService) DuplicateCustomNode(id, newName string) (workflow.CustomNodeDef, error) {
	res, err := w.deps.Workflow.DuplicateCustomNode(strings.TrimSpace(id), newName)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ResetOfficialCustomNode(id string) (workflow.CustomNodeDef, error) {
	res, err := w.deps.Workflow.ResetOfficialCustomNode(strings.TrimSpace(id))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ImportCustomNodeJSON(rawJSON string) (workflow.CustomNodeDef, error) {
	res, err := w.deps.Workflow.ImportCustomNodeJSON(rawJSON)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) ExportCustomNodeJSON(id string) (string, error) {
	res, err := w.deps.Workflow.ExportCustomNodeJSON(strings.TrimSpace(id))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) InspectLocalScriptMeta(path string, isDir bool) workflow.LocalScriptMeta {
	return w.deps.Workflow.InspectLocalScriptMeta(path, isDir)
}

func (w *WorkflowService) PickLocalScriptPath(mode string) (string, error) {
	p, err := w.deps.PickLocalPath(mode)
	return p, w.deps.scrubErr(err)
}

// --- Wave 23: Live Runbook Single-Step Testing & Official Default Lookup ---

func (w *WorkflowService) TestStep(req workflow.TestStepRequest) (workflow.TestStepResult, error) {
	res, err := w.deps.Workflow.TestStep(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) GetOfficialCustomNodeDefault(id string) (workflow.CustomNodeDef, error) {
	res, err := w.deps.Workflow.GetOfficialCustomNodeDefault(strings.TrimSpace(id))
	return res, w.deps.scrubErr(err)
}

// --- Wave 24: Transparent Ops Playbook Execution Plan Preview ---

func (w *WorkflowService) PreviewStepPlan(req workflow.PreviewStepPlanRequest) (workflow.StepExecutionPlan, error) {
	res, err := w.deps.Workflow.PreviewStepPlan(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) PreviewWorkflowPlan(req workflow.PreviewWorkflowPlanRequest) (map[string]workflow.StepExecutionPlan, error) {
	res, err := w.deps.Workflow.PreviewWorkflowPlan(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

// --- Wave 25: Ultimate Playbook Workbench (HostSelector, TrustDigest, RetryFailedHosts, AI Generate & /flow Distill) ---

func (w *WorkflowService) ResolveHostSelector(sel workflow.HostSelector) ([]workflow.ResolvedHostTarget, error) {
	res, err := w.deps.Workflow.ResolveHostSelector(context.Background(), sel)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) GetTrustOverview(def workflow.Definition, locale string) (workflow.TrustOverview, error) {
	res, err := w.deps.Workflow.GetTrustOverview(context.Background(), def, locale)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) TrustWorkflow(workflowID, expectedDigest string) (workflow.Definition, error) {
	res, err := w.deps.Workflow.TrustWorkflow(context.Background(), strings.TrimSpace(workflowID), strings.TrimSpace(expectedDigest))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) RevokeWorkflowTrust(workflowID string) (workflow.Definition, error) {
	res, err := w.deps.Workflow.RevokeWorkflowTrust(context.Background(), strings.TrimSpace(workflowID))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) RetryFailedHosts(runID string) (workflow.RunDetail, error) {
	res, err := w.deps.Workflow.RetryFailedHosts(context.Background(), strings.TrimSpace(runID))
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) GenerateStepFromPrompt(req workflow.GenerateStepRequest) (workflow.GenerateStepDraft, error) {
	res, err := w.deps.Workflow.GenerateStepFromPrompt(context.Background(), req)
	return res, w.deps.scrubErr(err)
}

func (w *WorkflowService) DistillWorkflowFromSession(req workflow.DistillWorkflowRequest) (workflow.DistillWorkflowResult, error) {
	res, err := w.deps.Workflow.DistillWorkflowFromSession(context.Background(), req)
	return res, w.deps.scrubErr(err)
}
