package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"sort"
	"strings"
)

type LoopGuardAction int

const (
	LoopGuardContinue LoopGuardAction = iota
	LoopGuardSoftNudge
	LoopGuardHardBreak
)

const (
	identicalRepeatSoftConsecutive = 3
	identicalRepeatHardConsecutive = 5
	identicalRepeatSoftWindow      = 10
	identicalRepeatSoftWindowHits  = 4
	identicalRepeatHardWindow      = 12
	identicalRepeatHardWindowHits  = 6

	consecutiveErrorSoftRounds = 5
	consecutiveErrorHardRounds = 8

	longTurnCompactMinRound      = 12
	longTurnKeepRecentRounds     = 4
	longTurnOlderToolBudgetBytes = 48 * 1024
	longTurnElidedToolRunes      = 320

	identicalRepeatSoftNudgeHint = "<system_hint>You are repeating an identical tool call with identical output. Do NOT invoke the same call again. Change strategy, inspect a different signal, or summarize the blocker for the user.</system_hint>"
	consecutiveErrorsSoftNudgeHint = "<system_hint>Multiple consecutive tool rounds have all failed. Stop retrying the same failing action. Inspect the root cause, change approach, or summarize the blocker for the user.</system_hint>"
)

type ToolRoundRecord struct {
	ToolName   string
	ArgsJSON   string
	ResultText string
	IsError    bool
}

type LoopGuardDecision struct {
	Action LoopGuardAction
	Reason string
	Hint   string
}

// ToolLoopGuard tracks per-turn tool-call signatures and consecutive all-error rounds
// to nudge or pause stuck loops while allowing arbitrarily long progressing runs.
type ToolLoopGuard struct {
	lastRoundSig      string
	consecutiveSame   int
	window            []string
	consecutiveErrors int
}

func NewToolLoopGuard() *ToolLoopGuard {
	return &ToolLoopGuard{
		window: make([]string, 0, identicalRepeatHardWindow),
	}
}

func (g *ToolLoopGuard) RecordRound(calls []ToolRoundRecord) LoopGuardDecision {
	if g == nil || len(calls) == 0 {
		return LoopGuardDecision{Action: LoopGuardContinue}
	}

	allErrors := true
	for _, c := range calls {
		if !c.IsError {
			allErrors = false
			break
		}
	}
	if allErrors {
		g.consecutiveErrors++
	} else {
		g.consecutiveErrors = 0
	}

	sig := computeRoundSignature(calls)
	if sig == g.lastRoundSig {
		g.consecutiveSame++
	} else {
		g.lastRoundSig = sig
		g.consecutiveSame = 1
	}

	g.window = append(g.window, sig)
	if len(g.window) > identicalRepeatHardWindow {
		g.window = g.window[len(g.window)-identicalRepeatHardWindow:]
	}

	hits12 := countInTail(g.window, identicalRepeatHardWindow, sig)
	hits10 := countInTail(g.window, identicalRepeatSoftWindow, sig)

	if g.consecutiveSame >= identicalRepeatHardConsecutive || hits12 >= identicalRepeatHardWindowHits {
		return LoopGuardDecision{
			Action: LoopGuardHardBreak,
			Reason: "identical_repeat",
		}
	}
	if g.consecutiveErrors >= consecutiveErrorHardRounds {
		return LoopGuardDecision{
			Action: LoopGuardHardBreak,
			Reason: "consecutive_errors",
		}
	}
	if g.consecutiveSame >= identicalRepeatSoftConsecutive || hits10 >= identicalRepeatSoftWindowHits {
		return LoopGuardDecision{
			Action: LoopGuardSoftNudge,
			Reason: "identical_repeat",
			Hint:   identicalRepeatSoftNudgeHint,
		}
	}
	if g.consecutiveErrors >= consecutiveErrorSoftRounds {
		return LoopGuardDecision{
			Action: LoopGuardSoftNudge,
			Reason: "consecutive_errors",
			Hint:   consecutiveErrorsSoftNudgeHint,
		}
	}
	return LoopGuardDecision{Action: LoopGuardContinue}
}

func computeRoundSignature(calls []ToolRoundRecord) string {
	callSigs := make([]string, len(calls))
	for i, c := range calls {
		name := canonicalToolName(c.ToolName)
		argsHash := hashCanonicalJSON(c.ArgsJSON, true)
		resultHash := hashCanonicalJSON(c.ResultText, false)
		callSigs[i] = sha256Hex(name + "\x00" + argsHash + "\x00" + resultHash)
	}
	sort.Strings(callSigs)
	return sha256Hex(strings.Join(callSigs, "\n"))
}

func hashCanonicalJSON(raw string, emptyAsObject bool) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if normalized == "" {
		if emptyAsObject {
			return sha256Hex("{}")
		}
		return sha256Hex("")
	}
	dec := json.NewDecoder(strings.NewReader(normalized))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err == nil {
		var trailing any
		if dec.Decode(&trailing) == io.EOF {
			if canonical, merr := json.Marshal(parsed); merr == nil {
				return sha256Hex(string(canonical))
			}
		}
	}
	return sha256Hex(normalized)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func countInTail(items []string, tailLen int, target string) int {
	start := 0
	if len(items) > tailLen {
		start = len(items) - tailLen
	}
	count := 0
	for i := start; i < len(items); i++ {
		if items[i] == target {
			count++
		}
	}
	return count
}

// compactOlderInTurnToolOutputs trims bulky tool results from older rounds in-place
// while keeping the latest keepRecentRounds verbatim and preserving vault:// handles.
func compactOlderInTurnToolOutputs(
	llmMsgs []LLMMessage,
	roundToolMsgIndices [][]int,
	minRound int,
	keepRecentRounds int,
	olderBudgetBytes int,
) int {
	if len(roundToolMsgIndices) < minRound || olderBudgetBytes <= 0 {
		return 0
	}
	olderCutoff := len(roundToolMsgIndices) - keepRecentRounds
	if olderCutoff <= 0 {
		return 0
	}

	totalOlderBytes := 0
	for r := 0; r < olderCutoff; r++ {
		for _, idx := range roundToolMsgIndices[r] {
			if idx >= 0 && idx < len(llmMsgs) && llmMsgs[idx].Role == "tool" {
				totalOlderBytes += len(llmMsgs[idx].Content)
			}
		}
	}
	if totalOlderBytes <= olderBudgetBytes {
		return 0
	}

	compactedCount := 0
	for r := 0; r < olderCutoff && totalOlderBytes > olderBudgetBytes; r++ {
		for _, idx := range roundToolMsgIndices[r] {
			if totalOlderBytes <= olderBudgetBytes {
				break
			}
			if idx < 0 || idx >= len(llmMsgs) || llmMsgs[idx].Role != "tool" {
				continue
			}
			cur := llmMsgs[idx].Content
			if len(cur) <= longTurnElidedToolRunes {
				continue
			}
			next := compactInTurnToolOutput(cur, longTurnElidedToolRunes)
			if len(next) < len(cur) {
				totalOlderBytes -= len(cur) - len(next)
				llmMsgs[idx].Content = next
				compactedCount++
			}
		}
	}

	if totalOlderBytes > olderBudgetBytes {
		for r := 0; r < olderCutoff && totalOlderBytes > olderBudgetBytes; r++ {
			for _, idx := range roundToolMsgIndices[r] {
				if totalOlderBytes <= olderBudgetBytes {
					break
				}
				if idx < 0 || idx >= len(llmMsgs) || llmMsgs[idx].Role != "tool" {
					continue
				}
				cur := llmMsgs[idx].Content
				next := compactInTurnToolStub(cur)
				if len(next) < len(cur) {
					totalOlderBytes -= len(cur) - len(next)
					llmMsgs[idx].Content = next
					compactedCount++
				}
			}
		}
	}

	return compactedCount
}

func compactInTurnToolOutput(raw string, maxRunes int) string {
	runes := []rune(raw)
	if len(runes) <= maxRunes {
		return raw
	}
	headLen := (maxRunes * 60) / 100
	tailLen := (maxRunes * 30) / 100
	if headLen < 48 {
		headLen = 48
	}
	if tailLen < 24 {
		tailLen = 24
	}
	if headLen+tailLen >= len(runes) {
		return raw
	}
	env := map[string]any{
		"compacted":     true,
		"originalRunes": len(runes),
		"head":          string(runes[:headLen]),
		"tail":          string(runes[len(runes)-tailLen:]),
	}
	liftCompactToolMetadata(raw, env, 160)
	if b, err := json.Marshal(env); err == nil {
		return string(b)
	}
	return string(runes[:headLen]) + "...[compacted]..." + string(runes[len(runes)-tailLen:])
}

func compactInTurnToolStub(raw string) string {
	runes := []rune(raw)
	env := map[string]any{
		"compacted":     true,
		"omitted":       true,
		"originalRunes": len(runes),
	}
	liftCompactToolMetadata(raw, env, 80)
	if b, err := json.Marshal(env); err == nil {
		return string(b)
	}
	return `{"compacted":true,"omitted":true}`
}

func liftCompactToolMetadata(raw string, env map[string]any, maxStrRunes int) {
	if preserved := extractUniqueVaultRefs(raw); len(preserved) > 0 {
		env["preservedVaultRefs"] = preserved
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return
	}
	var top map[string]any
	if json.Unmarshal([]byte(trimmed), &top) != nil || top == nil {
		return
	}
	for _, key := range []string{"ok", "error", "status", "exitCode", "runId", "hostId", "workflowId", "slug"} {
		v, exists := top[key]
		if !exists || v == nil {
			continue
		}
		switch tv := v.(type) {
		case bool, float64:
			env[key] = tv
		case string:
			tr := []rune(tv)
			if len(tr) > maxStrRunes {
				tv = string(tr[:maxStrRunes]) + "..."
			}
			env[key] = tv
		}
	}
}
