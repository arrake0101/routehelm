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
