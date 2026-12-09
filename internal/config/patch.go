package config

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

type RiskTier string

const (
	RiskLow  RiskTier = "low"
	RiskHigh RiskTier = "high"
)

var (
	ErrHITLRequired      = errors.New("HITL confirmation required for high-risk settings patch")
	ErrInvalidToken      = errors.New("invalid or expired HITL approval token")
	ErrNothingUndo       = errors.New("no previous settings snapshot available for undo")
	ErrDanglingSecretRef = errors.New("cannot undo: referenced Vault secret no longer exists")
)

type PatchOp struct {
	Path  string `json:"path"`
	Value any    `json:"value"`
}

type PatchRequest struct {
	Caller        string    `json:"caller"` // "user" | "agent"
	Ops           []PatchOp `json:"ops"`
	PreviewOnly   bool      `json:"previewOnly"`
	ApprovalToken string    `json:"approvalToken,omitempty"`
}

type DiffEntry struct {
	Path     string   `json:"path"`
	OldValue any      `json:"oldValue"`
	NewValue any      `json:"newValue"`
	Risk     RiskTier `json:"risk"`
}

type HITLApprovalCard struct {
	Token       string      `json:"token"`
	ExpiresAt   string      `json:"expiresAt"`
	Summary     string      `json:"summary"`
	Diffs       []DiffEntry `json:"diffs"`
	UnifiedDiff string      `json:"unifiedDiff"`
}

type PatchOutcome struct {
	Applied  bool              `json:"applied"`
	Settings Settings          `json:"settings"`
	Diffs    []DiffEntry       `json:"diffs"`
	HITLCard *HITLApprovalCard `json:"hitlCard,omitempty"`
}

type pendingApproval struct {
	token     string
	opsHash   string
	ops       []PatchOp
	next      Settings
	expiresAt time.Time
}

// ClassifyPath enforces fail-closed risk classification for settings paths.
func ClassifyPath(path string) RiskTier {
	p := strings.TrimSpace(path)
	switch {
	case p == "appearance" || strings.HasPrefix(p, "appearance."):
		return RiskLow
	case p == "terminal.snippets" || strings.HasPrefix(p, "terminal.snippets."):
		return RiskHigh
	case p == "terminal" || strings.HasPrefix(p, "terminal."):
		return RiskLow
	case p == "ui" || strings.HasPrefix(p, "ui."):
		return RiskLow
	case p == "agent.replyLanguage" || p == "agent.maxToolRounds":
		return RiskLow
	case p == "export" || strings.HasPrefix(p, "export."):
		return RiskLow
	case p == "localProxy" || strings.HasPrefix(p, "localProxy."):
		return RiskHigh
	case p == "agent.capabilities" || strings.HasPrefix(p, "agent.capabilities."):
		return RiskHigh
	case p == "agent.autonomy":
		return RiskHigh
	case p == "agent.providers" || strings.HasPrefix(p, "agent.providers."):
		return RiskHigh
	case p == "agent.routing" || strings.HasPrefix(p, "agent.routing."):
		return RiskHigh
	case p == "connectors" || strings.HasPrefix(p, "connectors."):
		return RiskHigh
	case p == "workflow" || strings.HasPrefix(p, "workflow."):
		return RiskHigh
	case p == "updater" || strings.HasPrefix(p, "updater."):
		return RiskHigh
	case p == "probeHub.dashboardLayout" || p == "probeHub.dashboardTheme" || p == "probeHub.localThemeUrl":
		return RiskLow
	case p == "probeHub" || strings.HasPrefix(p, "probeHub."):
		return RiskHigh
	default:
		return RiskHigh
	}
}

func (m *Manager) Patch(req PatchRequest) (PatchOutcome, error) {
	out, _, err := m.PatchWithRev(req)
	return out, err
}

func (m *Manager) PatchWithRev(req PatchRequest) (PatchOutcome, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.patchLocked(req)
}

func (m *Manager) patchLocked(req PatchRequest) (PatchOutcome, uint64, error) {
	if len(req.Ops) == 0 {
		return PatchOutcome{Applied: false, Settings: cloneSettings(m.current)}, m.rev, nil
	}

	cur := cloneSettings(m.current)
	curMap, err := structToMap(cur)
	if err != nil {
		return PatchOutcome{}, m.rev, err
	}

	diffs := make([]DiffEntry, 0, len(req.Ops))
	hasHighRisk := false
	for _, op := range req.Ops {
		cleanPath := strings.TrimSpace(op.Path)
		if cleanPath == "" {
			return PatchOutcome{}, m.rev, &ValidationError{Path: "$", Code: "empty_patch_path", Message: "patch path cannot be empty"}
		}
		risk := ClassifyPath(cleanPath)
		if risk == RiskHigh {
			hasHighRisk = true
		}
		oldVal, _ := getPath(curMap, cleanPath)
		if err := setPath(curMap, cleanPath, op.Value); err != nil {
			return PatchOutcome{}, m.rev, &ValidationError{Path: cleanPath, Code: "invalid_patch_path", Message: err.Error()}
		}
		diffs = append(diffs, DiffEntry{
			Path:     cleanPath,
			OldValue: oldVal,
			NewValue: op.Value,
			Risk:     risk,
		})
	}

	candidateBytes, err := json.Marshal(curMap)
	if err != nil {
		return PatchOutcome{}, m.rev, err
	}
	candidate, err := ParseAndValidateJSON(candidateBytes)
	if err != nil {
		return PatchOutcome{}, m.rev, err
	}

	// High-risk paths NEVER allow silent preview or disk write without HITL token.
	if hasHighRisk {
		m.prunePendingHITLLocked(time.Now().UTC())
		opsHash := hashOps(req.Ops)
		if req.ApprovalToken != "" {
			pend, ok := m.pendingHITL[req.ApprovalToken]
			if !ok || time.Now().UTC().After(pend.expiresAt) || pend.opsHash != opsHash {
				return PatchOutcome{}, m.rev, ErrInvalidToken
			}
			delete(m.pendingHITL, req.ApprovalToken)
		} else {
			card, pend, cerr := buildHITLCard(diffs, req.Ops, candidate)
			if cerr != nil {
				return PatchOutcome{}, m.rev, cerr
			}
			m.pendingHITL[card.Token] = pend
			return PatchOutcome{
				Applied:  false,
				Settings: cloneSettings(m.current),
				Diffs:    diffs,
				HITLCard: &card,
			}, m.rev, ErrHITLRequired
		}
	}

	if req.PreviewOnly {
		return PatchOutcome{
			Applied:  false,
			Settings: candidate,
			Diffs:    diffs,
		}, m.rev, nil
	}

	m.pushUndoLocked(cloneSettings(m.current))
	if err := m.persistLocked(candidate); err != nil {
		m.undoStack = m.undoStack[:len(m.undoStack)-1]
		return PatchOutcome{}, m.rev, err
	}
	m.current = candidate
	m.rev++
	return PatchOutcome{
		Applied:  true,
		Settings: cloneSettings(candidate),
		Diffs:    diffs,
	}, m.rev, nil
}

// SaveRawJSON validates raw settings.json and enforces HITL if any high-risk path changed without approvalToken.
func (m *Manager) SaveRawJSON(raw string, caller string, approvalToken string) (PatchOutcome, error) {
	out, _, err := m.SaveRawJSONWithRev(raw, caller, approvalToken)
	return out, err
}

func (m *Manager) SaveRawJSONWithRev(raw string, caller string, approvalToken string) (PatchOutcome, uint64, error) {
	parsed, err := ParseAndValidateJSON([]byte(raw))
	if err != nil {
		return PatchOutcome{}, m.Revision(), err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	cur := cloneSettings(m.current)
	curMap, _ := structToMap(cur)
	nextMap, _ := structToMap(parsed)
	ops := diffMaps("", curMap, nextMap)
	if len(ops) == 0 {
		return PatchOutcome{Applied: false, Settings: cur}, m.rev, nil
	}
	return m.patchLocked(PatchRequest{
		Caller:        caller,
		Ops:           ops,
		ApprovalToken: approvalToken,
	})
}

func (m *Manager) ApprovePatch(token string) (Settings, error) {
	next, _, err := m.ApprovePatchWithRev(token)
	return next, err
}

func (m *Manager) ApprovePatchWithRev(token string) (Settings, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	m.prunePendingHITLLocked(now)

	cleanTok := strings.TrimSpace(token)
	pend, ok := m.pendingHITL[cleanTok]
	if !ok || now.After(pend.expiresAt) {
		delete(m.pendingHITL, cleanTok)
		return cloneSettings(m.current), m.rev, ErrInvalidToken
	}
	delete(m.pendingHITL, pend.token)

	// Re-apply pend.ops onto current m.current so intervening low-risk saves are never clobbered.
	cur := cloneSettings(m.current)
	curMap, err := structToMap(cur)
	if err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	for _, op := range pend.ops {
		cleanPath := strings.TrimSpace(op.Path)
		if err := setPath(curMap, cleanPath, op.Value); err != nil {
			return cloneSettings(m.current), m.rev, &ValidationError{Path: cleanPath, Code: "invalid_patch_path", Message: err.Error()}
		}
	}
	candidateBytes, err := json.Marshal(curMap)
	if err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	next, err := ParseAndValidateJSON(candidateBytes)
	if err != nil {
		return cloneSettings(m.current), m.rev, err
	}

	m.pushUndoLocked(cloneSettings(m.current))
	if err := m.persistLocked(next); err != nil {
		m.undoStack = m.undoStack[:len(m.undoStack)-1]
		return cloneSettings(m.current), m.rev, err
	}
	m.current = next
	m.rev++
	return cloneSettings(m.current), m.rev, nil
}

const (
	maxPendingHITL = 64
	maxUndoStack   = 50
)

func (m *Manager) pushUndoLocked(prev Settings) {
	m.undoStack = append(m.undoStack, prev)
	if len(m.undoStack) > maxUndoStack {
		m.undoStack = append([]Settings(nil), m.undoStack[len(m.undoStack)-maxUndoStack:]...)
	}
}

func (m *Manager) prunePendingHITLLocked(now time.Time) {
	for tok, p := range m.pendingHITL {
		if now.After(p.expiresAt) {
			delete(m.pendingHITL, tok)
		}
	}
	for len(m.pendingHITL) >= maxPendingHITL {
		var oldestTok string
		var oldestExp time.Time
		first := true
		for tok, p := range m.pendingHITL {
			if first || p.expiresAt.Before(oldestExp) {
				oldestTok = tok
				oldestExp = p.expiresAt
				first = false
			}
		}
		if oldestTok == "" {
			break
		}
		delete(m.pendingHITL, oldestTok)
	}
}

func (m *Manager) RejectPatch(token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pendingHITL, strings.TrimSpace(token))
	return nil
}

func (m *Manager) PendingHITLCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prunePendingHITLLocked(time.Now().UTC())
	return len(m.pendingHITL)
}

func (m *Manager) UndoLast() (Settings, error) {
	prev, _, err := m.UndoLastWithRev()
	return prev, err
}

func (m *Manager) UndoLastWithRev() (Settings, uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.undoStack) == 0 {
		return cloneSettings(m.current), m.rev, ErrNothingUndo
	}
	prev := m.undoStack[len(m.undoStack)-1]

	// Guard against silently reverting high-risk settings (bypassing HITL) via one-click UndoLast.
	curMap, err := structToMap(m.current)
	if err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	prevMap, err := structToMap(prev)
	if err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	ops := diffMaps("", curMap, prevMap)
	var highPaths []string
	for _, op := range ops {
		if ClassifyPath(op.Path) == RiskHigh {
			highPaths = append(highPaths, op.Path)
		}
	}
	if len(highPaths) > 0 {
		return cloneSettings(m.current), m.rev, fmt.Errorf("%w: undo would revert high-risk path(s): %s", ErrHITLRequired, strings.Join(highPaths, ", "))
	}

	// Guard against resurrecting dangling vault:// secretRefs deleted after the snapshot was pushed.
	if m.secretExistsFn != nil {
		ctx := context.Background()
		for _, p := range prev.Agent.Providers {
			ref := strings.TrimSpace(p.SecretRef)
			if strings.HasPrefix(ref, "vault://") && !m.secretExistsFn(ctx, ref) {
				return cloneSettings(m.current), m.rev, fmt.Errorf("%w: %s", ErrDanglingSecretRef, ref)
			}
		}
		for _, c := range prev.Connectors {
			ref := strings.TrimSpace(c.SecretRef)
			if strings.HasPrefix(ref, "vault://") && !m.secretExistsFn(ctx, ref) {
				return cloneSettings(m.current), m.rev, fmt.Errorf("%w: %s", ErrDanglingSecretRef, ref)
			}
		}
	}

	if err := m.persistLocked(prev); err != nil {
		return cloneSettings(m.current), m.rev, err
	}
	m.undoStack = m.undoStack[:len(m.undoStack)-1]
	m.current = prev
	m.rev++
	return cloneSettings(prev), m.rev, nil
}

func buildHITLCard(diffs []DiffEntry, ops []PatchOp, next Settings) (HITLApprovalCard, pendingApproval, error) {
	buf := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return HITLApprovalCard{}, pendingApproval{}, err
	}
	token := "hitl_" + hex.EncodeToString(buf)
	exp := time.Now().UTC().Add(10 * time.Minute)

	var sb strings.Builder
	sb.WriteString("--- settings.json (current)\n+++ settings.json (proposed)\n")
	highPaths := make([]string, 0)
	for _, d := range diffs {
		if d.Risk == RiskHigh {
			highPaths = append(highPaths, d.Path)
		}
		sb.WriteString(fmt.Sprintf("@@ %s (%s) @@\n", d.Path, d.Risk))
		sb.WriteString(fmt.Sprintf("- %s: %v\n", d.Path, formatDiffValue(d.OldValue)))
		sb.WriteString(fmt.Sprintf("+ %s: %v\n", d.Path, formatDiffValue(d.NewValue)))
	}

	card := HITLApprovalCard{
		Token:       token,
		ExpiresAt:   exp.Format(time.RFC3339),
		Summary:     fmt.Sprintf("Approval required for settings change: %s", strings.Join(highPaths, ", ")),
		Diffs:       diffs,
		UnifiedDiff: sb.String(),
	}
	pend := pendingApproval{
		token:     token,
		opsHash:   hashOps(ops),
		ops:       ops,
		next:      next,
		expiresAt: exp,
	}
	return card, pend, nil
}

func formatDiffValue(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func hashOps(ops []PatchOp) string {
	norm := make([]PatchOp, len(ops))
	copy(norm, ops)
	sort.Slice(norm, func(i, j int) bool {
		return norm[i].Path < norm[j].Path
	})
	b, _ := json.Marshal(norm)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func structToMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func getPath(m map[string]any, path string) (any, bool) {
	parts := strings.Split(path, ".")
	var cur any = m
	for _, part := range parts {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := obj[part]
		if !exists {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func setPath(m map[string]any, path string, val any) error {
	parts := strings.Split(path, ".")
	cur := m
	for i := 0; i < len(parts)-1; i++ {
		part := parts[i]
		if part == "" {
			return errors.New("empty path segment")
		}
		next, exists := cur[part]
		if !exists {
			child := make(map[string]any)
			cur[part] = child
			cur = child
			continue
		}
		obj, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("segment %q is not an object", part)
		}
		cur = obj
	}
	last := parts[len(parts)-1]
	if last == "" {
		return errors.New("empty terminal path segment")
	}
	cur[last] = val
	return nil
}

func diffMaps(prefix string, oldMap, newMap map[string]any) []PatchOp {
	keysMap := make(map[string]struct{})
	for k := range oldMap {
		keysMap[k] = struct{}{}
	}
	for k := range newMap {
		keysMap[k] = struct{}{}
	}
	keys := make([]string, 0, len(keysMap))
	for k := range keysMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	ops := make([]PatchOp, 0)
	for _, k := range keys {
		full := k
		if prefix != "" {
			full = prefix + "." + k
		}
		ov, oOk := oldMap[k]
		nv, nOk := newMap[k]
		if !nOk {
			ops = append(ops, PatchOp{Path: full, Value: nil})
			continue
		}
		oSub, oIsMap := ov.(map[string]any)
		nSub, nIsMap := nv.(map[string]any)
		if oOk && oIsMap && nIsMap && full != "agent.providers" && full != "appearance.overrides" {
			ops = append(ops, diffMaps(full, oSub, nSub)...)
			continue
		}
		if oIsMap && nIsMap && (full == "agent.providers" || full == "appearance.overrides") {
			ob, _ := json.Marshal(ov)
			nb, _ := json.Marshal(nv)
			if string(ob) != string(nb) {
				ops = append(ops, PatchOp{Path: full, Value: nv})
			}
			continue
		}
		ob, _ := json.Marshal(ov)
		nb, _ := json.Marshal(nv)
		if !oOk || string(ob) != string(nb) {
			ops = append(ops, PatchOp{Path: full, Value: nv})
		}
	}
	return ops
}
