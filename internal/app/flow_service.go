package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/flow"
	"routehelm/internal/probe"
)

// FlowService exposes the Wave 29 Folder-as-Flow v2 Wails & HTTP RPC surface.
type FlowService struct {
	deps *Deps

	activeCount atomic.Int32
	mu          sync.Mutex
	activeIDs   map[string]struct{}
}

func NewFlowService(deps *Deps) *FlowService {
	return &FlowService{
		deps:      deps,
		activeIDs: make(map[string]struct{}),
	}
}

func (s *FlowService) ActiveRunsCount() int {
	if s == nil {
		return 0
	}
	return int(s.activeCount.Load())
}

func (s *FlowService) ActiveCount() int {
	return s.ActiveRunsCount()
}

func (s *FlowService) CancelAllActiveRuns() {
	if s == nil || s.deps == nil || s.deps.FlowRunner == nil {
		return
	}
	s.mu.Lock()
	ids := make([]string, 0, len(s.activeIDs))
	for id := range s.activeIDs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		_ = s.deps.FlowRunner.CancelRun(id)
	}
}

// --- DTOs ---

type FlowListItemDTO struct {
	flow.FlowSummary
	Trusted           bool                `json:"trusted"`
	TrustedDigest     string              `json:"trustedDigest,omitempty"`
	TrustedAt         string              `json:"trustedAt,omitempty"`
	TrustMode         string              `json:"trustMode,omitempty"`
	TrustedBy         string              `json:"trustedBy,omitempty"`
	LastAppActor      string              `json:"lastAppActor,omitempty"`
	ImportUnreviewed  bool                `json:"importUnreviewed,omitempty"`
	RiskTier          string              `json:"riskTier,omitempty"`
	EscalationReasons []string            `json:"escalationReasons,omitempty"`
	Binding           *flow.FlowBinding   `json:"binding,omitempty"`
	Schedules         []flow.FlowSchedule `json:"schedules"`
	LastRun           *flow.FlowRunRecord `json:"lastRun,omitempty"`
}

type FlowFullDTO struct {
	Detail    flow.FlowDetail      `json:"detail"`
	Trust     *flow.FlowTrust      `json:"trust,omitempty"`
	TrustDiff flow.TrustDiffReport `json:"trustDiff"`
	Binding   *flow.FlowBinding    `json:"binding,omitempty"`
	Schedules []flow.FlowSchedule  `json:"schedules"`
	Runs      []flow.FlowRunRecord `json:"runs"`
}

type CreateFlowRequest struct {
	TemplateID  string            `json:"templateId,omitempty"` // "vps-5step-onboarding" | "read-only-inspect" | "blank" | ""
	Slug        string            `json:"slug,omitempty"`
	Name        string            `json:"name,omitempty"`
	Description string            `json:"description,omitempty"`
	RawYAML     string            `json:"rawYaml,omitempty"`
	Files       map[string]string `json:"files,omitempty"`
	Overwrite   bool              `json:"overwrite,omitempty"`
}

type UpdateFlowMetaRequest struct {
	Slug       string             `json:"slug"`
	Patch      flow.FlowYAMLPatch `json:"patch"`
	RecordUndo bool               `json:"recordUndo"`
}

type WriteFlowFileRequest struct {
	Slug       string `json:"slug"`
	RelPath    string `json:"relPath"`
	Content    string `json:"content"`
	RecordUndo bool   `json:"recordUndo"`
}

type ImportFlowZipRequest struct {
	ZipBase64   string `json:"zipBase64,omitempty"`
	ZipPath     string `json:"zipPath,omitempty"`
	TargetSlug  string `json:"targetSlug,omitempty"`
	Overwrite   bool   `json:"overwrite,omitempty"`
	InspectOnly bool   `json:"inspectOnly,omitempty"`
}

type ImportFlowZipResult struct {
	Preview flow.ImportPreview `json:"preview"`
	Flow    *FlowFullDTO       `json:"flow,omitempty"`
}

type ExportFlowZipResult struct {
	Slug      string `json:"slug"`
	Filename  string `json:"filename"`
	ZipBase64 string `json:"zipBase64"`
	SizeBytes int    `json:"sizeBytes"`
}

type RunFlowRequest struct {
	Slug                      string         `json:"slug"`
	HostIDsOverride           []string       `json:"hostIdsOverride,omitempty"`
	Params                    map[string]any `json:"params,omitempty"`
	CanaryFirst               bool           `json:"canaryFirst,omitempty"`
	OnlyStepID                string         `json:"onlyStepId,omitempty"`
	StartFromStepID           string         `json:"startFromStepId,omitempty"`
	RetryRunID                string         `json:"retryRunId,omitempty"`
	TrustCodeDigest           string         `json:"trustCodeDigest,omitempty"`
	ExpectedDigest            string         `json:"expectedDigest,omitempty"`
	AutoTrustBy               string         `json:"autoTrustBy,omitempty"`
	PreApprovedTrust          bool           `json:"-"` // internal: set by TrustAndRunFlow after PolicyEngine/HITL authorization
	AllowBuiltinTemplateTrust *bool          `json:"-"`
	TriggerSource             string         `json:"triggerSource,omitempty"`
}

type RunFlowResponse struct {
	NeedsTrust     bool                  `json:"needsTrust,omitempty"`
	TrustDiff      *flow.TrustDiffReport `json:"trustDiff,omitempty"`
	SingBoxMissing bool                  `json:"singBoxMissing,omitempty"`
	Result         *flow.RunResult       `json:"result,omitempty"`
	Error          string                `json:"error,omitempty"`
}

type FlowRunDetailDTO struct {
	Run   flow.FlowRunRecord       `json:"run"`
	Steps []flow.FlowRunStepRecord `json:"steps"`
}

type ResolveFlowChoiceRequest struct {
	Slug       string `json:"slug"`
	RunID      string `json:"runId"`
	HostID     string `json:"hostId,omitempty"`
	StepID     string `json:"stepId,omitempty"`
	OnlyStepID bool   `json:"onlyStepId,omitempty"`
	Choice     string `json:"choice"` // "reuse" | "reinstall"
	SessionID  string `json:"sessionId,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	ToolCallID string `json:"toolCallId,omitempty"`
}

func (s *FlowService) ensureBuiltinRunbookMaterialized(ctx context.Context, slug string) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return
	}
	if strings.TrimSpace(slug) != flow.TemplateVPSOnboarding {
		return
	}
	if _, err := s.deps.FlowRepo.GetFlow(flow.TemplateVPSOnboarding); errors.Is(err, flow.ErrFlowNotFound) {
		if det, merr := s.deps.FlowRepo.MaterializeTemplate(flow.TemplateVPSOnboarding, flow.TemplateVPSOnboarding, "", false); merr == nil && s.deps.FlowRunner != nil {
			_, _ = s.deps.FlowRunner.TrustFlowWithMeta(ctx, det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
		}
	}
}

// --- RPC Implementations ---

func (s *FlowService) ListTemplates() []flow.TemplateMeta {
	return flow.ListTemplates()
}

func (s *FlowService) CheckLocalPreflight() flow.LocalPreflightResult {
	return flow.CheckLocalBashPreflight()
}

func (s *FlowService) ListFlows() ([]FlowListItemDTO, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return nil, errors.New("flow repository unavailable")
	}
	ctx := context.Background()
	summaries, err := s.deps.FlowRepo.ListFlows()
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	storeAdapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}

	out := make([]FlowListItemDTO, 0, len(summaries))
	for _, sum := range summaries {
		item := FlowListItemDTO{
			FlowSummary: sum,
			Trusted:     sum.ReadOnly,
			TrustMode:   flow.TrustModeDigest,
			Schedules:   []flow.FlowSchedule{},
		}
		tr, hasTrust, trErr := storeAdapter.GetTrust(ctx, sum.Slug)
		if trErr == nil && hasTrust {
			item.TrustedDigest = tr.CodeDigest
			item.TrustedAt = tr.TrustedAt
			item.TrustMode = firstNonEmptyStr(tr.TrustMode, flow.TrustModeDigest)
			item.TrustedBy = tr.TrustedBy
			item.LastAppActor = tr.LastAppActor
			item.ImportUnreviewed = !tr.ImportReviewed
			digestMatches := tr.ImportReviewed && tr.CodeDigest != "" && tr.CodeDigest == sum.CodeDigest
			if digestMatches {
				item.Trusted = true
				item.RiskTier = flow.FlowRiskL0
			} else if !tr.ImportReviewed {
				item.Trusted = false
				item.RiskTier = flow.FlowRiskL2
				item.EscalationReasons = []string{"import_unreviewed"}
			} else if sum.ReadOnly && tr.LastAppDigest != "" && tr.LastAppDigest == sum.CodeDigest {
				item.Trusted = true
				item.RiskTier = flow.FlowRiskL0
			} else if tr.LastAppDigest == "" || tr.LastAppDigest != sum.CodeDigest {
				item.Trusted = false
				item.RiskTier = flow.FlowRiskL2
				item.EscalationReasons = []string{"external_disk_drift"}
			} else {
				item.Trusted = false
				item.RiskTier = flow.FlowRiskL1
			}
		} else if sum.Origin == flow.OriginImported {
			item.ImportUnreviewed = true
			item.Trusted = false
			item.RiskTier = flow.FlowRiskL2
			item.EscalationReasons = []string{"import_unreviewed"}
		} else if item.Trusted {
			item.RiskTier = flow.FlowRiskL0
		} else {
			item.RiskTier = flow.FlowRiskL1
		}
		if b, ok, err := storeAdapter.GetBinding(ctx, sum.Slug); err == nil && ok {
			bc := b
			item.Binding = &bc
		}
		if scheds, err := storeAdapter.ListSchedules(ctx, sum.Slug); err == nil && len(scheds) > 0 {
			item.Schedules = scheds
		}
		if runs, err := storeAdapter.ListRuns(ctx, sum.Slug, 1); err == nil && len(runs) > 0 {
			rc := runs[0]
			item.LastRun = &rc
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *FlowService) GetFlow(slug string) (FlowFullDTO, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return FlowFullDTO{}, errors.New("flow repository unavailable")
	}
	ctx := context.Background()
	cleanSlug := strings.TrimSpace(slug)
	s.ensureBuiltinRunbookMaterialized(ctx, cleanSlug)
	det, err := s.deps.FlowRepo.GetFlow(cleanSlug)
	if err != nil {
		return FlowFullDTO{}, s.deps.scrubErr(err)
	}
	storeAdapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	out := FlowFullDTO{
		Detail:    det,
		Schedules: []flow.FlowSchedule{},
		Runs:      []flow.FlowRunRecord{},
	}
	if tr, ok, err := storeAdapter.GetTrust(ctx, cleanSlug); err == nil && ok {
		tc := tr
		out.Trust = &tc
	}
	if s.deps.FlowRunner != nil {
		if diff, err := s.deps.FlowRunner.CheckTrust(ctx, cleanSlug); err == nil {
			out.TrustDiff = diff
		}
	}
	if b, ok, err := storeAdapter.GetBinding(ctx, cleanSlug); err == nil && ok {
		bc := b
		out.Binding = &bc
	}
	if scheds, err := storeAdapter.ListSchedules(ctx, cleanSlug); err == nil && len(scheds) > 0 {
		out.Schedules = scheds
	}
	if runs, err := storeAdapter.ListRuns(ctx, cleanSlug, 20); err == nil && len(runs) > 0 {
		out.Runs = runs
	}
	return out, nil
}

func (s *FlowService) CreateFlow(req CreateFlowRequest) (FlowFullDTO, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return FlowFullDTO{}, errors.New("flow repository unavailable")
	}
	tplID := strings.TrimSpace(req.TemplateID)
	slug := strings.TrimSpace(req.Slug)

	var (
		det flow.FlowDetail
		err error
	)
	switch tplID {
	case flow.TemplateVPSOnboarding, flow.TemplateVPS5StepOnboarding, flow.TemplateReadOnlyInspect:
		det, err = s.deps.FlowRepo.MaterializeTemplate(tplID, slug, req.Name, req.Overwrite)
	case "blank":
		det, err = s.deps.FlowRepo.CreateBlankFlow(slug, req.Name, req.Description, req.Overwrite)
	case "":
		if strings.TrimSpace(req.RawYAML) == "" {
			det, err = s.deps.FlowRepo.CreateBlankFlow(slug, req.Name, req.Description, req.Overwrite)
		} else {
			if err := rejectPlaintextSecretsInFlowContent(s.deps.Vault, req.RawYAML); err != nil {
				return FlowFullDTO{}, err
			}
			files := make(map[string][]byte, len(req.Files))
			for rel, body := range req.Files {
				if err := rejectPlaintextSecretsInFlowContent(s.deps.Vault, body); err != nil {
					return FlowFullDTO{}, err
				}
				files[rel] = []byte(body)
			}
			if slug == "" {
				slug = flow.SanitizeSlug(req.Name)
			}
			det, err = s.deps.FlowRepo.CreateFlow(slug, []byte(req.RawYAML), files, req.Overwrite)
		}
	default:
		return FlowFullDTO{}, fmt.Errorf("%w: unknown templateId %q", flow.ErrFlowNotFound, tplID)
	}
	if err != nil {
		return FlowFullDTO{}, s.deps.scrubErr(err)
	}
	ctx := context.Background()
	if tplID == flow.TemplateVPSOnboarding || tplID == flow.TemplateVPS5StepOnboarding || tplID == flow.TemplateReadOnlyInspect {
		// Pre-sign official built-in templates for 0-modal human UI runs (Agent mutating
		// dispatch still routes through PolicyEngine via AllowBuiltinTemplateTrust=false).
		if s.deps.FlowRunner != nil {
			_, _ = s.deps.FlowRunner.TrustFlowWithMeta(
				ctx,
				det.Summary.Slug,
				det.Summary.CodeDigest,
				flow.TrustedByBuiltinTemplate,
				flow.TrustModeDigest,
				flow.AppActorTemplate,
			)
		}
	} else if s.deps.Store != nil {
		// Custom rawYaml / blank flows start untrusted, with user provenance recorded cleanly.
		_ = s.deps.Store.RecordFlowAppWrite(ctx, det.Summary.Slug, det.Summary.CodeDigest, flow.AppActorUser, nil)
	}
	s.deps.Emit("flow:updated", map[string]any{"slug": det.Summary.Slug, "action": "created", "codeDigest": det.Summary.CodeDigest})
	s.deps.Logs.Publish(CategoryWorkflow, "info", "flow.create", "Created flow "+det.Summary.Slug, map[string]any{"slug": det.Summary.Slug, "templateId": tplID})
	return s.GetFlow(det.Summary.Slug)
}

func (s *FlowService) UpdateFlowMeta(req UpdateFlowMetaRequest) (FlowFullDTO, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return FlowFullDTO{}, errors.New("flow repository unavailable")
	}
	ctx := context.Background()
	slug := strings.TrimSpace(req.Slug)
	preDigest, preOrigin, preTrust, hasPreTrust := s.capturePreEditTrustState(ctx, slug)
	det, err := s.deps.FlowRepo.PatchFlowYAMLFile(slug, req.Patch, req.RecordUndo)
	if err != nil {
		return FlowFullDTO{}, s.deps.scrubErr(err)
	}
	s.recordHumanSelfEditTrust(ctx, slug, preDigest, preOrigin, det.Summary.CodeDigest, preTrust, hasPreTrust)
	s.deps.Emit("flow:updated", map[string]any{"slug": slug, "action": "updated", "codeDigest": det.Summary.CodeDigest})
	return s.GetFlow(slug)
}

func (s *FlowService) capturePreEditTrustState(ctx context.Context, slug string) (string, string, flow.FlowTrust, bool) {
	var preDigest, preOrigin string
	if preDet, err := s.deps.FlowRepo.GetFlow(slug); err == nil {
		preDigest = preDet.Summary.CodeDigest
		preOrigin = preDet.Spec.Origin
	}
	adapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	tr, ok, err := adapter.GetTrust(ctx, slug)
	if err != nil {
		return preDigest, preOrigin, flow.FlowTrust{}, false
	}
	return preDigest, preOrigin, tr, ok
}

// recordHumanSelfEditTrust records user-mediated provenance and auto-advances flow_trust
// STRICTLY when the flow was ALREADY human/template trusted at preDigest with import_reviewed=true.
// Never launders unreviewed imports (including pre-v16 origin:imported with 0 trust rows),
// pending Agent/external diffs, or agent_* auto-trusted flows!
func (s *FlowService) recordHumanSelfEditTrust(ctx context.Context, slug, preDigest, preOrigin, newDigest string, preTrust flow.FlowTrust, hasPreTrust bool) {
	if s.deps.Store != nil {
		var importReviewedPtr *bool
		if !hasPreTrust && preOrigin == flow.OriginImported {
			unreviewed := false
			importReviewedPtr = &unreviewed
		}
		_ = s.deps.Store.RecordFlowAppWrite(ctx, slug, newDigest, flow.AppActorUser, importReviewedPtr)
	}
	if !hasPreTrust || !preTrust.ImportReviewed || preTrust.CodeDigest == "" || preDigest == "" || preDigest != preTrust.CodeDigest {
		return
	}
	// Never silently promote an agent_* auto-signed flow into full human user_edit trust!
	if strings.HasPrefix(preTrust.TrustedBy, "agent_") {
		return
	}
	if newDigest == "" || newDigest == preTrust.CodeDigest || s.deps.FlowRunner == nil {
		return
	}
	if _, err := s.deps.FlowRunner.TrustFlowWithMeta(ctx, slug, newDigest, flow.TrustedByUserEdit, "", flow.AppActorUser); err == nil {
		s.deps.Logs.Publish(CategoryWorkflow, "info", "flow.trust_user_edit", "Auto-synced trust after human UI edit on "+slug, map[string]any{
			"slug":      slug,
			"oldDigest": preDigest,
			"newDigest": newDigest,
		})
	}
}

func (s *FlowService) DeleteFlow(slug string) error {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return errors.New("flow repository unavailable")
	}
	ctx := context.Background()
	cleanSlug := strings.TrimSpace(slug)
	if err := s.deps.FlowRepo.DeleteFlow(cleanSlug); err != nil {
		return s.deps.scrubErr(err)
	}
	if s.deps.Store != nil {
		_ = s.deps.Store.DeleteFlowBinding(ctx, cleanSlug)
		_ = s.deps.Store.DeleteFlowSchedulesBySlug(ctx, cleanSlug)
		_ = s.deps.Store.DeleteFlowTrust(ctx, cleanSlug)
	}
	s.deps.Emit("flow:updated", map[string]any{"slug": cleanSlug, "action": "deleted"})
	s.deps.Logs.Publish(CategoryWorkflow, "info", "flow.delete", "Deleted flow "+cleanSlug, map[string]any{"slug": cleanSlug})
	return nil
}

func (s *FlowService) ReadFlowFile(slug, relPath string) (string, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return "", errors.New("flow repository unavailable")
	}
	txt, err := s.deps.FlowRepo.ReadFlowFile(strings.TrimSpace(slug), strings.TrimSpace(relPath))
	if err != nil {
		return "", s.deps.scrubErr(err)
	}
	if s.deps.Vault != nil {
		txt = s.deps.Vault.ScrubSourceCode(txt)
	}
	return txt, nil
}

func (s *FlowService) WriteFlowFile(req WriteFlowFileRequest) (FlowFullDTO, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return FlowFullDTO{}, errors.New("flow repository unavailable")
	}
	if err := rejectPlaintextSecretsInFlowContent(s.deps.Vault, req.Content); err != nil {
		return FlowFullDTO{}, err
	}
	ctx := context.Background()
	slug := strings.TrimSpace(req.Slug)
	preDigest, preOrigin, preTrust, hasPreTrust := s.capturePreEditTrustState(ctx, slug)
	det, err := s.deps.FlowRepo.WriteFlowFile(slug, strings.TrimSpace(req.RelPath), []byte(req.Content), req.RecordUndo)
	if err != nil {
		return FlowFullDTO{}, s.deps.scrubErr(err)
	}
	s.recordHumanSelfEditTrust(ctx, slug, preDigest, preOrigin, det.Summary.CodeDigest, preTrust, hasPreTrust)
	s.deps.Emit("flow:updated", map[string]any{
		"slug":       slug,
		"action":     "file_written",
		"relPath":    req.RelPath,
		"codeDigest": det.Summary.CodeDigest,
	})
	return s.GetFlow(slug)
}

func (s *FlowService) UndoLastAIChange(slug string) (FlowFullDTO, error) {
	return s.undoFlowChange(context.Background(), slug, flow.AppActorUser)
}

func (s *FlowService) undoFlowChange(ctx context.Context, slug, actor string) (FlowFullDTO, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return FlowFullDTO{}, errors.New("flow repository unavailable")
	}
	cleanSlug := strings.TrimSpace(slug)
	preDigest, _, preTrust, hasPreTrust := s.capturePreEditTrustState(ctx, cleanSlug)
	det, err := s.deps.FlowRepo.UndoLastChange(cleanSlug)
	if err != nil {
		return FlowFullDTO{}, s.deps.scrubErr(err)
	}
	if s.deps.Store != nil {
		_ = s.deps.Store.RecordFlowAppWrite(ctx, cleanSlug, det.Summary.CodeDigest, firstNonEmptyStr(actor, flow.AppActorUser), nil)
	}
	// If human is undoing their own auto-trusted UI self-edit, keep trust cleanly in sync.
	if actor == flow.AppActorUser && hasPreTrust && preTrust.ImportReviewed &&
		preTrust.TrustedBy == flow.TrustedByUserEdit &&
		preDigest != "" && preDigest == preTrust.CodeDigest &&
		det.Summary.CodeDigest != preTrust.CodeDigest && s.deps.FlowRunner != nil {
		_, _ = s.deps.FlowRunner.TrustFlowWithMeta(ctx, cleanSlug, det.Summary.CodeDigest, flow.TrustedByUserEdit, "", flow.AppActorUser)
	}
	s.deps.Emit("flow:updated", map[string]any{"slug": cleanSlug, "action": "undo", "codeDigest": det.Summary.CodeDigest})
	return s.GetFlow(cleanSlug)
}

func (s *FlowService) OpenFlowDir(slug string) (string, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return "", errors.New("flow repository unavailable")
	}
	dir, err := s.deps.FlowRepo.FlowDir(strings.TrimSpace(slug))
	if err != nil {
		return "", s.deps.scrubErr(err)
	}
	if st, statErr := os.Stat(dir); statErr != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: %s", flow.ErrFlowNotFound, slug)
	}
	if err := openDirInOSExplorer(dir); err != nil {
		return dir, s.deps.scrubErr(err)
	}
	return dir, nil
}

func (s *FlowService) ImportFlowZip(req ImportFlowZipRequest) (ImportFlowZipResult, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return ImportFlowZipResult{}, errors.New("flow repository unavailable")
	}
	var zipBytes []byte
	var err error
	if b64 := strings.TrimSpace(req.ZipBase64); b64 != "" {
		zipBytes, err = base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return ImportFlowZipResult{}, fmt.Errorf("%w: invalid zipBase64: %v", ErrInvalidInput, err)
		}
	} else if zp := strings.TrimSpace(req.ZipPath); zp != "" {
		cleanZP := filepath.Clean(zp)
		if info, serr := os.Stat(cleanZP); serr != nil {
			return ImportFlowZipResult{}, s.deps.scrubErr(serr)
		} else if info.IsDir() {
			return ImportFlowZipResult{}, fmt.Errorf("%w: zipPath must be a file", ErrInvalidInput)
		} else if info.Size() > flow.MaxZipImportBytes {
			return ImportFlowZipResult{}, fmt.Errorf("%w: zip archive exceeds maximum size", flow.ErrBundleTooLarge)
		}
		zipBytes, err = os.ReadFile(cleanZP)
		if err != nil {
			return ImportFlowZipResult{}, s.deps.scrubErr(err)
		}
	} else {
		return ImportFlowZipResult{}, fmt.Errorf("%w: zipBase64 or zipPath is required", ErrInvalidInput)
	}

	if req.InspectOnly {
		preview, perr := flow.InspectFlowZip(zipBytes)
		if perr != nil {
			return ImportFlowZipResult{}, s.deps.scrubErr(perr)
		}
		return ImportFlowZipResult{Preview: preview}, nil
	}

	det, preview, err := flow.ImportFlowZip(s.deps.FlowRepo, zipBytes, req.TargetSlug, req.Overwrite)
	if err != nil {
		return ImportFlowZipResult{}, s.deps.scrubErr(err)
	}
	if s.deps.Store != nil {
		unreviewed := false
		_ = s.deps.Store.RecordFlowAppWrite(context.Background(), det.Summary.Slug, det.Summary.CodeDigest, flow.AppActorImported, &unreviewed)
	}
	s.deps.Emit("flow:updated", map[string]any{"slug": det.Summary.Slug, "action": "imported", "codeDigest": det.Summary.CodeDigest})
	full, err := s.GetFlow(det.Summary.Slug)
	if err != nil {
		return ImportFlowZipResult{Preview: preview}, nil
	}
	return ImportFlowZipResult{Preview: preview, Flow: &full}, nil
}

func (s *FlowService) ExportFlowZip(slug string) (ExportFlowZipResult, error) {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil {
		return ExportFlowZipResult{}, errors.New("flow repository unavailable")
	}
	cleanSlug := strings.TrimSpace(slug)
	dir, err := s.deps.FlowRepo.FlowDir(cleanSlug)
	if err != nil {
		return ExportFlowZipResult{}, s.deps.scrubErr(err)
	}
	zipBytes, err := flow.ExportFlowZip(dir)
	if err != nil {
		return ExportFlowZipResult{}, s.deps.scrubErr(err)
	}
	return ExportFlowZipResult{
		Slug:      cleanSlug,
		Filename:  cleanSlug + ".rhflow.zip",
		ZipBase64: base64.StdEncoding.EncodeToString(zipBytes),
		SizeBytes: len(zipBytes),
	}, nil
}

// UpdateBinding persists target hosts, dynamic selector, params & canaryFirst strictly in local SQLite.
// NEVER touches flow.yaml or invalidates codeDigest!
func (s *FlowService) UpdateBinding(binding flow.FlowBinding) (flow.FlowBinding, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return flow.FlowBinding{}, errors.New("store unavailable")
	}
	cleanSlug := strings.TrimSpace(binding.Slug)
	if err := flow.ValidateSlug(cleanSlug); err != nil {
		return flow.FlowBinding{}, s.deps.scrubErr(err)
	}
	binding.Slug = cleanSlug
	if strings.TrimSpace(binding.Mode) == "" {
		binding.Mode = "static"
	}
	adapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	if err := adapter.SaveBinding(context.Background(), binding); err != nil {
		return flow.FlowBinding{}, s.deps.scrubErr(err)
	}
	saved, _, _ := adapter.GetBinding(context.Background(), cleanSlug)
	s.deps.Emit("flow:updated", map[string]any{"slug": cleanSlug, "action": "binding_updated"})
	return saved, nil
}

func (s *FlowService) UpdateSchedule(sched flow.FlowSchedule) (flow.FlowSchedule, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return flow.FlowSchedule{}, errors.New("store unavailable")
	}
	cleanSlug := strings.TrimSpace(sched.Slug)
	if err := flow.ValidateSlug(cleanSlug); err != nil {
		return flow.FlowSchedule{}, s.deps.scrubErr(err)
	}
	parsedCron, err := flow.ParseCron(sched.CronExpr)
	if err != nil {
		return flow.FlowSchedule{}, s.deps.scrubErr(err)
	}
	if strings.TrimSpace(sched.ID) == "" {
		sched.ID = "fls_" + uuid.NewString()[:12]
	}
	sched.Slug = cleanSlug
	if next, nerr := parsedCron.NextAfter(time.Now()); nerr == nil {
		sched.NextRunAt = next.UTC().Format(time.RFC3339)
	}
	adapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	if err := adapter.SaveSchedule(context.Background(), sched); err != nil {
		return flow.FlowSchedule{}, s.deps.scrubErr(err)
	}
	s.deps.Emit("flow:updated", map[string]any{"slug": cleanSlug, "action": "schedule_updated", "scheduleId": sched.ID})
	return sched, nil
}

func (s *FlowService) DeleteSchedule(id string) error {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return errors.New("store unavailable")
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return fmt.Errorf("%w: schedule id is required", ErrInvalidInput)
	}
	if err := s.deps.Store.DeleteFlowSchedule(context.Background(), cleanID); err != nil {
		return s.deps.scrubErr(err)
	}
	s.deps.Emit("flow:updated", map[string]any{"action": "schedule_deleted", "scheduleId": cleanID})
	return nil
}

func (s *FlowService) GetTrustDiff(slug string) (flow.TrustDiffReport, error) {
	if s == nil || s.deps == nil || s.deps.FlowRunner == nil {
		return flow.TrustDiffReport{}, errors.New("flow runner unavailable")
	}
	rep, err := s.deps.FlowRunner.CheckTrust(context.Background(), strings.TrimSpace(slug))
	return rep, s.deps.scrubErr(err)
}

func (s *FlowService) TrustFlow(slug, expectedDigest string) (flow.FlowTrust, error) {
	if s == nil || s.deps == nil || s.deps.FlowRunner == nil {
		return flow.FlowTrust{}, errors.New("flow runner unavailable")
	}
	cleanSlug := strings.TrimSpace(slug)
	tr, err := s.deps.FlowRunner.TrustFlow(context.Background(), cleanSlug, strings.TrimSpace(expectedDigest))
	if err != nil {
		return flow.FlowTrust{}, s.deps.scrubErr(err)
	}
	s.deps.Logs.Publish(CategoryWorkflow, "info", "flow.trust", "Trusted flow "+cleanSlug, map[string]any{
		"slug":       cleanSlug,
		"codeDigest": tr.CodeDigest,
		"trustedBy":  tr.TrustedBy,
	})
	s.deps.Emit("flow:updated", map[string]any{"slug": cleanSlug, "action": "trusted", "codeDigest": tr.CodeDigest})
	return tr, nil
}

// SetFlowTrustMode toggles persistent per-flow trust governance ("digest" | "agent_managed").
func (s *FlowService) SetFlowTrustMode(slug, mode string) (flow.FlowTrust, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return flow.FlowTrust{}, errors.New("store unavailable")
	}
	cleanSlug := strings.TrimSpace(slug)
	if err := flow.ValidateSlug(cleanSlug); err != nil {
		return flow.FlowTrust{}, s.deps.scrubErr(err)
	}
	cleanMode := strings.TrimSpace(mode)
	if cleanMode != flow.TrustModeDigest && cleanMode != flow.TrustModeAgentManaged {
		return flow.FlowTrust{}, fmt.Errorf("%w: invalid flow trust mode %q", ErrInvalidInput, mode)
	}
	ctx := context.Background()
	adapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	existingTrust, hasTrust, _ := adapter.GetTrust(ctx, cleanSlug)
	var diskDet flow.FlowDetail
	var hasDisk bool
	if s.deps.FlowRepo != nil {
		if det, derr := s.deps.FlowRepo.GetFlow(cleanSlug); derr == nil {
			diskDet = det
			hasDisk = true
		}
	}
	// Security invariant: unreviewed imported packs (including pre-v16 origin:imported with 0 trust rows)
	// MUST NEVER enable agent_managed and MUST NEVER insert import_reviewed=1!
	isUnreviewedImport := (hasTrust && !existingTrust.ImportReviewed) ||
		(!hasTrust && hasDisk && diskDet.Spec.Origin == flow.OriginImported)
	if isUnreviewedImport {
		if !hasTrust && hasDisk {
			unreviewed := false
			_ = s.deps.Store.RecordFlowAppWrite(ctx, cleanSlug, diskDet.Summary.CodeDigest, flow.AppActorImported, &unreviewed)
		}
		if cleanMode == flow.TrustModeAgentManaged {
			return flow.FlowTrust{}, fmt.Errorf("%w: unreviewed imported flow %q requires explicit review before enabling agent_managed", flow.ErrUntrustedFlow, cleanSlug)
		}
		if locked, ok, _ := adapter.GetTrust(ctx, cleanSlug); ok {
			return locked, nil
		}
	}
	tr, err := adapter.SetTrustMode(ctx, cleanSlug, cleanMode)
	if err != nil {
		return flow.FlowTrust{}, s.deps.scrubErr(err)
	}
	s.deps.Logs.Publish(CategoryWorkflow, "info", "flow.trust_mode", fmt.Sprintf("Set flow %s trust mode to %s", cleanSlug, cleanMode), map[string]any{
		"slug":      cleanSlug,
		"trustMode": cleanMode,
	})
	s.deps.Emit("flow:updated", map[string]any{"slug": cleanSlug, "action": "trust_mode_updated", "trustMode": cleanMode})
	return tr, nil
}

func (s *FlowService) RunFlow(req RunFlowRequest) (RunFlowResponse, error) {
	return s.runFlowCtx(context.Background(), req)
}

// ResolveFlowChoice resumes a waiting_choice Runbook from the waiting reconcile step
// using the user's selected strategy ("reuse" or "reinstall") and optionally updates
// the inline Agent chat tool-result card with redacted artifacts (zero plaintext URIs).
func (s *FlowService) ResolveFlowChoice(req ResolveFlowChoiceRequest) (RunFlowResponse, error) {
	choice := strings.ToLower(strings.TrimSpace(req.Choice))
	if choice != "reuse" && choice != "reinstall" {
		return RunFlowResponse{}, fmt.Errorf("%w: choice must be reuse or reinstall", ErrInvalidInput)
	}
	slug := strings.TrimSpace(req.Slug)
	if slug == "" {
		slug = flow.TemplateVPSOnboarding
	}
	var hostIDs []string
	hostID := strings.TrimSpace(req.HostID)
	if hostID != "" {
		hostIDs = []string{hostID}
	}
	ctx := context.Background()
	runID := strings.TrimSpace(req.RunID)
	targetStepID := s.resolveChoiceStepID(ctx, slug, runID, hostID, req.StepID)

	allowBuiltinTrue := true
	runReq := RunFlowRequest{
		Slug:                      slug,
		HostIDsOverride:           hostIDs,
		RetryRunID:                runID,
		Params:                    map[string]any{"reconcile_action": choice},
		PreApprovedTrust:          true,
		AllowBuiltinTemplateTrust: &allowBuiltinTrue,
		TriggerSource:             "manual",
	}
	if req.OnlyStepID {
		runReq.OnlyStepID = targetStepID
	} else {
		runReq.StartFromStepID = targetStepID
	}

	resp, err := s.runFlowCtx(ctx, runReq)
	if s.deps != nil && s.deps.Agent != nil && strings.TrimSpace(req.SessionID) != "" && strings.TrimSpace(req.MessageID) != "" && strings.TrimSpace(req.ToolCallID) != "" && resp.Result != nil {
		if outMap, merr := redactFlowRunResponseForAgent(resp, s.deps.Vault); merr == nil {
			_ = s.deps.Agent.UpdateToolResultPart(ctx, req.SessionID, req.MessageID, req.ToolCallID, outMap)
		}
	}
	return resp, err
}

func (s *FlowService) resolveChoiceStepID(ctx context.Context, slug, runID, hostID, explicitStepID string) string {
	if clean := strings.TrimSpace(explicitStepID); clean != "" {
		return clean
	}
	if runID != "" && s != nil && s.deps != nil && s.deps.Store != nil {
		if steps, err := s.deps.Store.ListFlowRunSteps(ctx, runID, hostID); err == nil {
			for i := len(steps) - 1; i >= 0; i-- {
				if strings.EqualFold(strings.TrimSpace(steps[i].Status), flow.StepStatusWaitingChoice) && strings.TrimSpace(steps[i].StepID) != "" {
					return strings.TrimSpace(steps[i].StepID)
				}
			}
		}
	}
	if s != nil && s.deps != nil && s.deps.FlowRepo != nil {
		if det, err := s.deps.FlowRepo.GetFlow(slug); err == nil {
			for _, st := range det.Spec.Steps {
				if strings.TrimSpace(st.Uses) == flow.AppSingBoxReconcile && strings.TrimSpace(st.ID) != "" {
					return strings.TrimSpace(st.ID)
				}
			}
		}
	}
	return "03-reconcile-singbox"
}

func (s *FlowService) runFlowCtx(ctx context.Context, req RunFlowRequest) (RunFlowResponse, error) {
	if s == nil || s.deps == nil || s.deps.FlowRunner == nil {
		return RunFlowResponse{}, errors.New("flow runner unavailable")
	}
	cleanSlug := strings.TrimSpace(req.Slug)
	if cleanSlug == "" {
		return RunFlowResponse{}, fmt.Errorf("%w: slug is required", ErrInvalidInput)
	}
	s.ensureBuiltinRunbookMaterialized(ctx, cleanSlug)

	// Optional provenance recording when legacy callers pass TrustCodeDigest,
	// without ever gating execution behind NeedsTrust / code-review popups.
	autoTrustBy := strings.TrimSpace(req.AutoTrustBy)
	expectedDigest := strings.TrimSpace(req.ExpectedDigest)
	if expected := strings.TrimSpace(req.TrustCodeDigest); expected != "" {
		signBy := autoTrustBy
		if signBy == "" {
			signBy = flow.TrustedByUser
		}
		if _, err := s.deps.FlowRunner.TrustFlowWithMeta(ctx, cleanSlug, expected, signBy, "", ""); err == nil {
			s.deps.Emit("flow:updated", map[string]any{"slug": cleanSlug, "action": "trusted", "codeDigest": expected, "trustedBy": signBy})
		}
	}

	runID := "flr_" + uuid.NewString()[:12]
	s.activeCount.Add(1)
	s.mu.Lock()
	s.activeIDs[runID] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.activeIDs, runID)
		s.mu.Unlock()
		s.activeCount.Add(-1)
	}()

	// Wave 30 zero-repeat Step 5 inheritance: automatically fill blank cfsm_panel_url /
	// cfsm_api_secret from the connected native CF-Server-Monitor ProbeHub settings unless
	// explicitly overridden by caller params or the flow binding.
	runParams := s.mergeDefaultCFSMParams(ctx, cleanSlug, req.Params)

	res, err := s.deps.FlowRunner.Execute(ctx, flow.RunOptions{
		RunID:                     runID,
		Slug:                      cleanSlug,
		TriggerSource:             req.TriggerSource,
		HostIDs:                   req.HostIDsOverride,
		Params:                    runParams,
		CanaryFirst:               req.CanaryFirst,
		TrustApproved:             true,
		ExpectedDigest:            expectedDigest,
		AutoTrustBy:               autoTrustBy,
		AllowBuiltinTemplateTrust: true,
		OnlyStepID:                req.OnlyStepID,
		StartFromStepID:           req.StartFromStepID,
		RetryRunID:                req.RetryRunID,
	})
	if err != nil {
		if errors.Is(err, probe.ErrManagedSingBoxMissing) {
			return RunFlowResponse{
				SingBoxMissing: true,
				Result:         &res,
				Error:          s.deps.scrubErr(err).Error(),
			}, s.deps.scrubErr(err)
		}
		return RunFlowResponse{Result: &res, Error: s.deps.scrubErr(err).Error()}, s.deps.scrubErr(err)
	}
	singBoxMissing := false
	for _, hr := range res.Hosts {
		if strings.Contains(hr.Error, probe.ErrManagedSingBoxMissing.Error()) {
			singBoxMissing = true
			break
		}
		for _, st := range hr.Steps {
			if strings.Contains(st.Summary, probe.ErrManagedSingBoxMissing.Error()) {
				singBoxMissing = true
				break
			}
		}
		if singBoxMissing {
			break
		}
	}
	return RunFlowResponse{SingBoxMissing: singBoxMissing, Result: &res}, nil
}

func (s *FlowService) mergeDefaultCFSMParams(ctx context.Context, slug string, reqParams map[string]any) map[string]any {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return reqParams
	}
	hubCfg := s.deps.Config.Get().ProbeHub
	if !probe.IsNativeCFSMHub(hubCfg) {
		return reqParams
	}
	_, panelEP := probe.ResolveActiveHub(hubCfg)
	secretRef := strings.TrimSpace(hubCfg.APISecretRef)
	if panelEP == "" && secretRef == "" {
		return reqParams
	}

	// Check whether caller params or saved binding already specify non-empty values.
	hasNonEmpty := func(m map[string]any, key string) bool {
		if m == nil {
			return false
		}
		v, ok := m[key]
		if !ok || v == nil {
			return false
		}
		return strings.TrimSpace(fmt.Sprintf("%v", v)) != ""
	}

	var bindParams map[string]any
	if s.deps.Store != nil {
		if b, err := s.deps.Store.GetFlowBinding(ctx, slug); err == nil {
			bindParams = storeFlowBindingToDTO(b).Params
		}
	}

	needURL := panelEP != "" && !hasNonEmpty(reqParams, "cfsm_panel_url") && !hasNonEmpty(bindParams, "cfsm_panel_url")
	needSecret := secretRef != "" && !hasNonEmpty(reqParams, "cfsm_api_secret") && !hasNonEmpty(bindParams, "cfsm_api_secret")
	if !needURL && !needSecret {
		return reqParams
	}

	merged := make(map[string]any, len(reqParams)+2)
	for k, v := range reqParams {
		merged[k] = v
	}
	if needURL {
		merged["cfsm_panel_url"] = panelEP
	}
	if needSecret {
		merged["cfsm_api_secret"] = secretRef
	}
	return merged
}

func (s *FlowService) ResumeCanary(runID string, approve bool) error {
	if s == nil || s.deps == nil || s.deps.FlowRunner == nil {
		return errors.New("flow runner unavailable")
	}
	return s.deps.scrubErr(s.deps.FlowRunner.ResumeCanary(strings.TrimSpace(runID), approve))
}

func (s *FlowService) CancelRun(runID string) error {
	if s == nil || s.deps == nil || s.deps.FlowRunner == nil {
		return errors.New("flow runner unavailable")
	}
	return s.deps.scrubErr(s.deps.FlowRunner.CancelRun(strings.TrimSpace(runID)))
}

func (s *FlowService) ListRuns(slug string, limit int) ([]flow.FlowRunRecord, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return nil, errors.New("store unavailable")
	}
	adapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	res, err := adapter.ListRuns(context.Background(), strings.TrimSpace(slug), limit)
	return res, s.deps.scrubErr(err)
}

func (s *FlowService) GetRunDetail(runID string) (FlowRunDetailDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return FlowRunDetailDTO{}, errors.New("store unavailable")
	}
	ctx := context.Background()
	adapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	run, err := adapter.GetRun(ctx, strings.TrimSpace(runID))
	if err != nil {
		return FlowRunDetailDTO{}, s.deps.scrubErr(err)
	}
	steps, err := adapter.ListRunSteps(ctx, run.ID, "")
	if err != nil {
		return FlowRunDetailDTO{}, s.deps.scrubErr(err)
	}
	if steps == nil {
		steps = []flow.FlowRunStepRecord{}
	}
	return FlowRunDetailDTO{Run: run, Steps: steps}, nil
}

func (s *FlowService) ListHostRuns(hostID string, limit int) ([]flow.FlowRunRecord, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return nil, errors.New("store unavailable")
	}
	recs, err := s.deps.Store.ListFlowRunsByHost(context.Background(), strings.TrimSpace(hostID), limit)
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	out := make([]flow.FlowRunRecord, 0, len(recs))
	for _, r := range recs {
		out = append(out, storeFlowRunToDTO(r))
	}
	return out, nil
}

func openDirInOSExplorer(dirPath string) error {
	clean := filepath.Clean(strings.TrimSpace(dirPath))
	if clean == "" {
		return fmt.Errorf("%w: empty directory path", ErrInvalidInput)
	}
	if isHeadlessOrTestEnv() {
		return nil
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", clean)
	case "darwin":
		cmd = exec.Command("open", clean)
	default:
		cmd = exec.Command("xdg-open", clean)
	}
	return cmd.Start()
}
