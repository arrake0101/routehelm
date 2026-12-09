package flow

import (
	"bytes"
	"encoding/json"
	"path"

	"routehelm/internal/lazyre"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// RiskEvalInput provides all deterministic signals needed to classify a Flow run or edit into L0 / L1 / L2.
type RiskEvalInput struct {
	Slug                      string
	Spec                      FlowSpec
	LiveDigest                string
	LiveSnap                  TrustSnapshot
	Trust                     FlowTrust
	HasTrustRow               bool
	Diff                      TrustDiffReport
	ResolvedHostCount         int
	OnlyStepID                string
	TriggerSource             string
	AllowBuiltinTemplateTrust bool
}

// FlowRiskReport is the deterministic 3-tier classification returned by EvaluateFlowRisk.
type FlowRiskReport struct {
	RiskTier          string   `json:"riskTier"` // "L0" | "L1" | "L2"
	EscalationReasons []string `json:"escalationReasons,omitempty"`
	ExternalDrift     bool     `json:"externalDrift,omitempty"`
	ImportUnreviewed  bool     `json:"importUnreviewed,omitempty"`
	DowngradeOnly     bool     `json:"downgradeOnly,omitempty"`
	VerifiedReadOnly  bool     `json:"verifiedReadOnly,omitempty"`
	CodeTrusted       bool     `json:"codeTrusted,omitempty"`
}

// Canonical skeleton structs mirroring MarshalCanonicalSkeleton for deterministic diff & capability inspection.
type canonicalSkeletonParam struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Default  any    `json:"default,omitempty"`
	Required bool   `json:"required,omitempty"`
	Secret   bool   `json:"secret,omitempty"`
}

type canonicalSkeletonStep struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"`
	Enabled       bool           `json:"enabled"`
	ReadOnly      bool           `json:"read_only,omitempty"`
	When          string         `json:"when,omitempty"`
	OnError       string         `json:"on_error"`
	RetryCount    int            `json:"retry_count,omitempty"`
	RetryDelaySec int            `json:"retry_delay_sec,omitempty"`
	TimeoutSec    int            `json:"timeout_sec,omitempty"`
	ScriptDir     string         `json:"script_dir,omitempty"`
	Entry         string         `json:"entry,omitempty"`
	Uses          string         `json:"uses,omitempty"`
	AgentScope    string         `json:"agent_scope,omitempty"`
	AgentRule     string         `json:"agent_rule,omitempty"`
	Effects       []string       `json:"effects,omitempty"`
	Params        map[string]any `json:"params,omitempty"`
}

type canonicalSkeletonFlow struct {
	Version  int                      `json:"version"`
	ReadOnly bool                     `json:"read_only,omitempty"`
	Params   []canonicalSkeletonParam `json:"params,omitempty"`
	Steps    []canonicalSkeletonStep  `json:"steps"`
}

var (
	reFlowSecretsFileRef   = lazyre.Regexp{Pattern: `(?i)(\bRH_SECRETS_FILE\b|\.sec_[A-Za-z0-9_]+)`}
	reFlowL2CurlPipeShell  = lazyre.Regexp{Pattern: `(?i)(\b(curl|wget)\b[^|;\n]*\|\s*(?:sudo\s+)?(?:env\s+)?(?:/[a-z0-9/_.-]*/)?(sh|bash|dash|zsh|ash|ksh|python|python3|perl|ruby|node)\b|\b(?:sh|bash|dash|zsh|ash|source|\.)\s+<\(\s*(?:curl|wget)\b|\beval\s+["']?\$\(\s*(?:curl|wget)\b)`}
	reFlowL2FirewallWipe   = lazyre.Regexp{Pattern: `(?i)\b(ip6?tables\b[^\n;|&]*(?:-[FX]\b|--flush\b|-P\s+INPUT\s+DROP)|ip6?tables-restore\b|ufw\b[^\n;|&]*\b(?:disable|reset)\b|nft\s+(?:flush|delete)\b|firewall-cmd\b[^\n;|&]*--panic-on\b|systemctl\s+(?:stop|disable|mask)\s+(?:ssh|sshd)(?:\.service)?\b)`}
	reFlowL2PowerReboot    = lazyre.Regexp{Pattern: `(?im)(^|[;&|\n` + "`" + `({]\s*)(?:(?:sudo(?:\s+-[a-zA-Z]+(?:\s+\S+)?)*|doas|env|command|nohup|nice(?:\s+-n\s+-?\d+)?|timeout\s+\S+)\s+)*(?:/[a-z0-9/_.-]*/)?(reboot|shutdown|poweroff|halt)\b|\binit\s+[06]\b|\bsystemctl\s+(?:reboot|poweroff|halt)\b`}
	reFlowL2AuthTamper     = lazyre.Regexp{Pattern: `(?i)(sshd_config|authorized_keys|/etc/sudoers(?:\.d)?|/etc/shadow|/etc/gshadow|/etc/passwd|/etc/pam\.d(?:/|$)|\b(?:passwd|chpasswd|usermod|userdel|groupdel|visudo)\b)`}
	reFlowL2DiskDestroy    = lazyre.Regexp{Pattern: `(?i)\b(mkfs(?:\.[a-z0-9]+)?|wipefs|shred|sfdisk|fdisk|parted|lvremove|vgremove|pvremove)\b|\bzpool\s+destroy\b|\bdd\b[^\n;|&]*\bof=|>\s*/dev/(?:sd|vd|nvme|hd|xvd|mmcblk|md)[a-z0-9]*\b|\bfind\b[^\n;|&]*(?:-delete\b|-exec(?:dir)?\b[^\n;|&]*\brm\b)`}
	reFlowL2RmCmd          = lazyre.Regexp{Pattern: `(?im)(^|[;&|\n` + "`" + `({"']\s*)(?:(?:sudo(?:\s+-[a-zA-Z]+(?:\s+\S+)?)*|doas|env|command|nohup|nice(?:\s+-n\s+-?\d+)?|timeout\s+\S+)\s+)*(?:/[a-z0-9/_.-]*/)?rm\b`}
	reFlowShellInlineCmd   = lazyre.Regexp{Pattern: `(?i)\b(?:sudo\s+)?(?:/[a-z0-9/_.-]*/)?(?:sh|bash|dash|zsh|ash|ksh)\s+-[a-z]*c\s+(?:"([^"]+)"|'([^']+)'|(\S+))`}
	reFlowL2InlineInterp   = lazyre.Regexp{Pattern: `(?i)\b(?:python3?|perl|ruby|node)\b[^\n;|&]*\s-[a-z]*[ce]\b|\bphp\b[^\n;|&]*\s-r\b`}
	reFlowL2Eval           = lazyre.Regexp{Pattern: `(?im)(^|[;&|\n` + "`" + `({]\s*)(?:(?:sudo|doas|env|command)\s+)*eval\b`}
	reFlowL2Base64Pipe     = lazyre.Regexp{Pattern: `(?i)\bbase64\b[^\n;|&]*(?:-d|--decode)\b[^\n;]*\|\s*(?:sudo\s+)?(?:/[a-z0-9/_.-]*/)?(?:sh|bash|dash|zsh|ash|ksh|python3?|perl|ruby|node)\b`}
	reFlowL2NetShell       = lazyre.Regexp{Pattern: `(?i)/dev/(?:tcp|udp)/|\b(?:nc|ncat|netcat|socat)\b`}
	reFlowL2NetUpload      = lazyre.Regexp{Pattern: `(?i)\bcurl\b[^\n;|&]*(?:\s-(?:d|F|T)\b|\s--data(?:-[a-z]+)?\b|\s--form\b|\s--upload-file\b|\s-X\s*(?:POST|PUT)\b)|\bwget\b[^\n;|&]*--post-(?:data|file)\b`}
	reFlowL2SecretInShell  = lazyre.Regexp{Pattern: `(?i)(\$\{?RH_PARAM_[A-Za-z0-9_]+\}?|\$\{?RH_SECRETS_FILE\}?|\.sec_[A-Za-z0-9_]+|/etc/shadow|\.ssh/id_|vault://)`}
	reFlowEnvAssignPrefix  = lazyre.Regexp{Pattern: `^[A-Za-z_][A-Za-z0-9_]*=`}
	reFlowProcSensitive    = lazyre.Regexp{Pattern: `(?i)^/proc/[^/]+/(environ|mem|kcore|cmdline|fd(?:/|$)|root(?:/|$))`}
	reFlowShellVarRef      = lazyre.Regexp{Pattern: `\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`}
	reFlowVarAssign        = lazyre.Regexp{Pattern: `(?:^|[;&|]\s*)(?:(?:export|local|declare|readonly|typeset)\s+(?:-[a-zA-Z]+\s+)*)?([A-Za-z_][A-Za-z0-9_]*)\s*=(.*)$`}
	reFlowPrintfReadAssign = lazyre.Regexp{Pattern: `\b(?:printf\s+-v|read(?:\s+-[a-zA-Z]+)*)\s+([A-Za-z_][A-Za-z0-9_]*)\b`}
	reFlowSafeMktempDir    = lazyre.Regexp{Pattern: `^"?\$\(\s*mktemp\s+-d(?:\s+["']?/tmp/[A-Za-z0-9._Xx-]+["']?)?\s*\)"?$`}
)

func computeCapabilityProfile(spec FlowSpec, files map[string]string, effects []string) CapabilityProfile {
	var caps CapabilityProfile
	appUsesSet := make(map[string]bool)
	secretSet := make(map[string]bool)
	mutatingSet := make(map[string]bool)

	for _, p := range spec.Params {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		if p.Secret || strings.EqualFold(strings.TrimSpace(p.Type), "secret_ref") || containsVaultRefValue(p.Default) {
			secretSet[name] = true
		}
	}

	for _, st := range spec.Steps {
		if !st.IsEnabled() {
			continue
		}
		switch st.Kind {
		case KindLocalScript:
			caps.HasLocalScript = true
			mutatingSet[st.ID] = true
		case KindApp:
			if u := strings.TrimSpace(st.Uses); u != "" {
				appUsesSet[u] = true
			}
			mutatingSet[st.ID] = true
		case KindScript:
			if !st.ReadOnly && !spec.ReadOnly {
				mutatingSet[st.ID] = true
			}
		case KindAgent:
			// always read-only
		}
		collectVaultRefsFromMap(st.ID, st.Params, secretSet)
	}

	for _, txt := range files {
		if strings.HasPrefix(txt, "<binary ") {
			continue
		}
		if reFlowSecretsFileRef.MatchString(txt) {
			caps.UsesSecretsFile = true
			break
		}
	}

	caps.AppUses = sortedBoolMapKeys(appUsesSet)
	caps.SecretParamNames = sortedBoolMapKeys(secretSet)
	caps.MutatingSteps = sortedBoolMapKeys(mutatingSet)
	if len(effects) > 0 {
		caps.DeclaredEffects = append([]string(nil), effects...)
		sort.Strings(caps.DeclaredEffects)
	}
	return caps
}

func extractCapabilityProfileFromSnapshot(snap TrustSnapshot) CapabilityProfile {
	if snap.Capabilities.HasLocalScript ||
		len(snap.Capabilities.AppUses) > 0 ||
		len(snap.Capabilities.DeclaredEffects) > 0 ||
		len(snap.Capabilities.SecretParamNames) > 0 ||
		snap.Capabilities.UsesSecretsFile ||
		len(snap.Capabilities.MutatingSteps) > 0 {
		return snap.Capabilities
	}
	var skel canonicalSkeletonFlow
	if strings.TrimSpace(snap.SkeletonYAML) != "" {
		if err := json.Unmarshal([]byte(snap.SkeletonYAML), &skel); err == nil {
			spec := FlowSpec{
				Version:  skel.Version,
				ReadOnly: skel.ReadOnly,
			}
			for _, p := range skel.Params {
				spec.Params = append(spec.Params, FlowParam{
					Name:     p.Name,
					Type:     p.Type,
					Default:  p.Default,
					Required: p.Required,
					Secret:   p.Secret,
				})
			}
			for _, st := range skel.Steps {
				en := st.Enabled
				spec.Steps = append(spec.Steps, FlowStep{
					ID:            st.ID,
					Kind:          st.Kind,
					Enabled:       &en,
					ReadOnly:      st.ReadOnly,
					When:          st.When,
					OnError:       st.OnError,
					RetryCount:    st.RetryCount,
					RetryDelaySec: st.RetryDelaySec,
					TimeoutSec:    st.TimeoutSec,
					ScriptDir:     st.ScriptDir,
					Entry:         st.Entry,
					Uses:          st.Uses,
					AgentScope:    st.AgentScope,
					AgentRule:     st.AgentRule,
					Effects:       st.Effects,
					Params:        st.Params,
				})
			}
			return computeCapabilityProfile(spec, snap.Files, snap.DeclaredEffects)
		}
	}
	return CapabilityProfile{DeclaredEffects: append([]string(nil), snap.DeclaredEffects...)}
}

func containsVaultRefValue(v any) bool {
	switch tv := v.(type) {
	case string:
		return strings.Contains(strings.ToLower(tv), "vault://")
	case map[string]any:
		for _, sub := range tv {
			if containsVaultRefValue(sub) {
				return true
			}
		}
	case []any:
		for _, sub := range tv {
			if containsVaultRefValue(sub) {
				return true
			}
		}
	}
	return false
}

func collectVaultRefsFromMap(stepID string, m map[string]any, out map[string]bool) {
	for k, v := range m {
		if containsVaultRefValue(v) {
			out["step:"+stepID+":"+k] = true
		}
	}
}

func sortedBoolMapKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	officialRODigestOnce sync.Once
	officialRODigestSet  map[string]bool
)

func isOfficialReadOnlyTemplateDigest(digest string) bool {
	if strings.TrimSpace(digest) == "" {
		return false
	}
	officialRODigestOnce.Do(func() {
		officialRODigestSet = make(map[string]bool)
		rawYAML, files := buildReadOnlyInspectTemplateFiles("")
		spec, err := ParseFlowYAML([]byte(rawYAML))
		if err != nil {
			return
		}
		skel, err := MarshalCanonicalSkeleton(spec)
		if err != nil {
			return
		}
		normFiles := make(map[string][]byte, len(files))
		for k, v := range files {
			data := v
			if !bytesContainsNUL(data) && utf8.Valid(data) {
				data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
			}
			normFiles[k] = data
		}
		if d, _, derr := computeDigestFromParts(spec, skel, normFiles); derr == nil && d != "" {
			officialRODigestSet[d] = true
		}
	})
	return officialRODigestSet[digest]
}

func unmarshalTrustSnapshot(raw string) TrustSnapshot {
	var snap TrustSnapshot
	_ = json.Unmarshal([]byte(raw), &snap)
	return snap
}

// EvaluateFlowRisk deterministically classifies a flow execution or edit into L0, L1, or L2,
// enforcing all 6 hard L2 security red lines while eliminating friction for safe routine edits.
func EvaluateFlowRisk(in RiskEvalInput) FlowRiskReport {
	var rep FlowRiskReport
	addReason := func(code string) {
		rep.EscalationReasons = appendUniqueReason(rep.EscalationReasons, code)
	}

	// Red line #1: Sticky unreviewed external .rhflow.zip import.
	importUnreviewed := (in.HasTrustRow && !in.Trust.ImportReviewed) ||
		(!in.HasTrustRow && in.Spec.Origin == OriginImported)
	rep.ImportUnreviewed = importUnreviewed
	if importUnreviewed {
		addReason("import_unreviewed")
	}

	// Parse previous trusted snapshot if present.
	var prevSnap TrustSnapshot
	hasSignedDigest := in.HasTrustRow && strings.TrimSpace(in.Trust.CodeDigest) != ""
	if hasSignedDigest && strings.TrimSpace(in.Trust.TrustedSnapshotJSON) != "" {
		prevSnap = unmarshalTrustSnapshot(in.Trust.TrustedSnapshotJSON)
	}

	// Code-trusted check (exact digest match against stored signature).
	// - builtin_template grants L0 only when AllowBuiltinTemplateTrust is true (human UI/Cron, never Agent dispatch).
	// - agent_* auto-trust NEVER grants L0 for Agent dispatch (must re-enter PolicyEngine to enforce host/flow/strict
	//   boundaries) and NEVER grants L0 for multi-host runs (multi-host always requires explicit human sign-off).
	digestMatches := hasSignedDigest && in.Trust.CodeDigest == in.LiveDigest && !importUnreviewed
	isBuiltinTemplate := in.HasTrustRow && in.Trust.TrustedBy == TrustedByBuiltinTemplate
	isAgentAutoTrusted := in.HasTrustRow && strings.HasPrefix(in.Trust.TrustedBy, "agent_")
	allowStoredProvenance := (!isBuiltinTemplate || in.AllowBuiltinTemplateTrust) &&
		(!isAgentAutoTrusted || (in.AllowBuiltinTemplateTrust && in.ResolvedHostCount <= 1))
	codeTrusted := digestMatches && allowStoredProvenance
	rep.CodeTrusted = codeTrusted

	// Red line #2: External out-of-band disk drift (bypassed RouteHelm app writes).
	// Note: freshly created pure read-only flows (e.g. read-only-inspect) without a trust row yet
	// are still scanned for L2 destructive patterns below so a hand-dropped malicious read_only flow
	// cannot slip through, while legitimate untouched read-only flows stay L0.
	if !digestMatches {
		if !in.HasTrustRow {
			if !in.LiveSnap.ReadOnly {
				rep.ExternalDrift = true
			}
		} else if strings.TrimSpace(in.Trust.LastAppDigest) == "" || in.Trust.LastAppDigest != in.LiveDigest {
			rep.ExternalDrift = true
		}
		if rep.ExternalDrift && !importUnreviewed {
			addReason("external_disk_drift")
		}
	}

	// Scan newly added/modified executable files up front so even a self-declared read_only flow
	// containing destructive L2 commands is never treated as verified read-only L0.
	var scriptL2Reasons []string
	if !codeTrusted && len(in.Diff.ChangedFiles) > 0 {
		scriptL2Reasons = scanChangedFilesForL2(in.LiveSnap, in.Diff)
	}

	// Verified Read-Only check (full flow OR verified read-only single-step OnlyStepID).
	verifiedRO := false
	if !importUnreviewed {
		if in.LiveSnap.ReadOnly && !rep.ExternalDrift && (len(scriptL2Reasons) == 0 || isOfficialReadOnlyTemplateDigest(in.LiveDigest)) {
			verifiedRO = true
		} else if len(scriptL2Reasons) == 0 {
			if stepID := strings.TrimSpace(in.OnlyStepID); stepID != "" {
				verifiedRO = isVerifiedReadOnlySingleStep(in.Spec, stepID, codeTrusted, rep.ExternalDrift, in.Diff)
			}
		}
	}
	rep.VerifiedReadOnly = verifiedRO

	// Non-executable / privilege-downgrade-only diff on an already-trusted flow (L0).
	downgradeOnly := false
	if !codeTrusted && hasSignedDigest && !importUnreviewed && !rep.ExternalDrift && allowStoredProvenance {
		downgradeOnly = isDowngradeOnlyDiff(prevSnap, in.LiveSnap, in.Diff)
	}
	rep.DowngradeOnly = downgradeOnly

	// Short-circuit L0 if exact human-trusted code, verified read-only, or downgrade-only with zero L2 triggers.
	if (codeTrusted || verifiedRO || downgradeOnly) && len(rep.EscalationReasons) == 0 {
		rep.RiskTier = FlowRiskL0
		return rep
	}

	curCaps := extractCapabilityProfileFromSnapshot(in.LiveSnap)
	var prevCaps CapabilityProfile
	if hasSignedDigest {
		prevCaps = extractCapabilityProfileFromSnapshot(prevSnap)
	}

	// Red line #3: Untrusted local_script (local-machine execution).
	if !codeTrusted && hasUntrustedLocalScriptChange(hasSignedDigest, prevSnap, in.LiveSnap, prevCaps, curCaps, in.Diff) {
		addReason("local_script_untrusted")
	}

	// Red line #4: Multi-host untrusted write (evaluated AFTER Runner.ResolveTargetHosts).
	if !codeTrusted && !verifiedRO && !downgradeOnly && in.ResolvedHostCount > 1 {
		addReason("multihost_untrusted_write")
	}

	// Red line #5: Capability escalation (newly added kind:app, mutating effects, vault:// or $RH_SECRETS_FILE).
	if !codeTrusted && hasCapabilityEscalation(prevCaps, curCaps) {
		addReason("capability_escalation")
	}

	// Red line #6: High-risk newly added/modified script/file changes (destructive ops, binary files,
	// inline interpreters/obfuscation, secret exfil, and $VAR rm -rf poisoning guard).
	for _, reason := range scriptL2Reasons {
		addReason(reason)
	}

	if len(rep.EscalationReasons) > 0 {
		rep.RiskTier = FlowRiskL2
		return rep
	}
	rep.RiskTier = FlowRiskL1
	return rep
}

func isVerifiedReadOnlySingleStep(spec FlowSpec, onlyStepID string, codeTrusted, externalDrift bool, diff TrustDiffReport) bool {
	if externalDrift {
		return false
	}
	for _, st := range spec.Steps {
		if st.ID != onlyStepID {
			continue
		}
		if st.Kind == KindAgent {
			return true
		}
		if st.Kind == KindScript && (st.ReadOnly || spec.ReadOnly) && spec.Origin != OriginImported && spec.Origin != OriginAgent {
			if codeTrusted {
				return true
			}
			// If script's own files did not change since trust, single-step read-only test is safe.
			if !diff.FirstTrust && !stepFilesChanged(st, diff) {
				return true
			}
		}
		return false
	}
	return false
}

func stepFilesChanged(st FlowStep, diff TrustDiffReport) bool {
	entry := strings.TrimSpace(st.Entry)
	dir := strings.TrimRight(strings.TrimSpace(st.ScriptDir), "/")
	for _, fd := range diff.ChangedFiles {
		if fd.Path == flowManifestFilename {
			continue
		}
		if entry != "" && fd.Path == entry {
			return true
		}
		if dir != "" && (fd.Path == dir || strings.HasPrefix(fd.Path, dir+"/")) {
			return true
		}
	}
	return false
}

func isDowngradeOnlyDiff(prevSnap, curSnap TrustSnapshot, diff TrustDiffReport) bool {
	if prevSnap.CodeDigest == "" || len(diff.ChangedFiles) == 0 {
		return false
	}

	// 1. Check non-manifest files: only removed files OR pure comment/whitespace edits in text scripts allowed.
	for _, fd := range diff.ChangedFiles {
		if fd.Path == flowManifestFilename {
			continue
		}
		if fd.Status == "removed" {
			continue
		}
		if fd.Status != "modified" {
			return false
		}
		oldText := prevSnap.Files[fd.Path]
		newText := curSnap.Files[fd.Path]
		if strings.HasPrefix(oldText, "<binary ") || strings.HasPrefix(newText, "<binary ") {
			return false
		}
		if !isPureShellCommentOrWhitespaceDiff(oldText, newText) {
			return false
		}
	}

	// 2. If skeleton changed, verify ONLY operational tuning (timeout/retry/on_error) or strict privilege downgrade
	//    (disabling/removing steps, read_only false->true) occurred.
	if prevSnap.SkeletonYAML != curSnap.SkeletonYAML {
		var prevSkel, curSkel canonicalSkeletonFlow
		if err := json.Unmarshal([]byte(prevSnap.SkeletonYAML), &prevSkel); err != nil {
			return false
		}
		if err := json.Unmarshal([]byte(curSnap.SkeletonYAML), &curSkel); err != nil {
			return false
		}
		if prevSkel.Version != curSkel.Version {
			return false
		}
		// read_only: true -> false is an escalation, not a downgrade
		if prevSkel.ReadOnly && !curSkel.ReadOnly {
			return false
		}
		// Params must not add or change any parameter definition (only removing params is allowed)
		prevParamMap := make(map[string]canonicalSkeletonParam, len(prevSkel.Params))
		for _, p := range prevSkel.Params {
			prevParamMap[p.Name] = p
		}
		for _, p := range curSkel.Params {
			pp, ok := prevParamMap[p.Name]
			if !ok {
				return false
			}
			if !jsonDeepEqual(pp, p) {
				return false
			}
		}

		prevStepIdx := make(map[string]int, len(prevSkel.Steps))
		for i, st := range prevSkel.Steps {
			prevStepIdx[st.ID] = i
		}
		lastPrevEnabledOrder := -1
		for _, curSt := range curSkel.Steps {
			pIdx, ok := prevStepIdx[curSt.ID]
			if !ok {
				// Added a new step -> NOT downgrade-only
				return false
			}
			prevSt := prevSkel.Steps[pIdx]
			// Enabling a previously disabled step is NOT a downgrade
			if !prevSt.Enabled && curSt.Enabled {
				return false
			}
			// Preserving relative order of enabled steps
			if curSt.Enabled {
				if pIdx <= lastPrevEnabledOrder {
					return false
				}
				lastPrevEnabledOrder = pIdx
			}
			// Dropping read_only on a step is NOT a downgrade
			if prevSt.ReadOnly && !curSt.ReadOnly {
				return false
			}
			// Weakening on_error (e.g. stop -> continue) weakens a preflight/failure gate and is NOT downgrade-only;
			// only unchanged on_error or tightening to "stop" qualifies.
			if prevSt.OnError != curSt.OnError && curSt.OnError != OnErrorStop {
				return false
			}
			// All executable identity/code/effect/param fields must match identically
			if prevSt.Kind != curSt.Kind ||
				prevSt.When != curSt.When ||
				prevSt.ScriptDir != curSt.ScriptDir ||
				prevSt.Entry != curSt.Entry ||
				prevSt.Uses != curSt.Uses ||
				prevSt.AgentScope != curSt.AgentScope ||
				prevSt.AgentRule != curSt.AgentRule ||
				!jsonDeepEqual(prevSt.Effects, curSt.Effects) ||
				!jsonDeepEqual(prevSt.Params, curSt.Params) {
				return false
			}
		}
	}

	return true
}

func isPureShellCommentOrWhitespaceDiff(oldText, newText string) bool {
	// Refuse heuristic if heredoc is present, since '#' inside heredocs is literal data, not a comment.
	if strings.Contains(oldText, "<<") || strings.Contains(newText, "<<") {
		return false
	}
	norm := func(s string) []string {
		lines := splitNormalizedLines(s)
		out := make([]string, 0, len(lines))
		for _, l := range lines {
			t := strings.TrimSpace(l)
			if t == "" {
				continue
			}
			if strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#!") {
				continue
			}
			out = append(out, l)
		}
		return out
	}
	a, b := norm(oldText), norm(newText)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func jsonDeepEqual(a, b any) bool {
	ba, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return string(ba) == string(bb)
}

func hasUntrustedLocalScriptChange(hasSignedDigest bool, prevSnap, curSnap TrustSnapshot, prevCaps, curCaps CapabilityProfile, diff TrustDiffReport) bool {
	if !curCaps.HasLocalScript {
		return false
	}
	if !hasSignedDigest || !prevCaps.HasLocalScript {
		return true
	}
	var prevSkel, curSkel canonicalSkeletonFlow
	if err := json.Unmarshal([]byte(prevSnap.SkeletonYAML), &prevSkel); err != nil {
		return true
	}
	if err := json.Unmarshal([]byte(curSnap.SkeletonYAML), &curSkel); err != nil {
		return true
	}
	prevMap := make(map[string]canonicalSkeletonStep, len(prevSkel.Steps))
	for _, st := range prevSkel.Steps {
		prevMap[st.ID] = st
	}
	for _, st := range curSkel.Steps {
		if !st.Enabled || st.Kind != KindLocalScript {
			continue
		}
		prevSt, ok := prevMap[st.ID]
		if !ok || !prevSt.Enabled || prevSt.Kind != KindLocalScript {
			return true
		}
		if prevSt.Entry != st.Entry || prevSt.ScriptDir != st.ScriptDir || prevSt.When != st.When || !jsonDeepEqual(prevSt.Params, st.Params) {
			return true
		}
		// Check whether any referenced file for this local_script changed
		dummy := FlowStep{Entry: st.Entry, ScriptDir: st.ScriptDir}
		if stepFilesChanged(dummy, diff) {
			return true
		}
	}
	return false
}

func hasCapabilityEscalation(prevCaps, curCaps CapabilityProfile) bool {
	if hasNewStringItem(prevCaps.AppUses, curCaps.AppUses) {
		return true
	}
	if hasNewStringItem(prevCaps.SecretParamNames, curCaps.SecretParamNames) {
		return true
	}
	if curCaps.UsesSecretsFile && !prevCaps.UsesSecretsFile {
		return true
	}
	prevMutEff := make(map[string]bool)
	for _, eff := range prevCaps.DeclaredEffects {
		if eff == EffectNodeUpsert || eff == EffectProbeVerifyHB {
			prevMutEff[eff] = true
		}
	}
	for _, eff := range curCaps.DeclaredEffects {
		if (eff == EffectNodeUpsert || eff == EffectProbeVerifyHB) && !prevMutEff[eff] {
			return true
		}
	}
	return false
}

func hasNewStringItem(prev, cur []string) bool {
	if len(cur) == 0 {
		return false
	}
	set := make(map[string]bool, len(prev))
	for _, item := range prev {
		set[item] = true
	}
	for _, item := range cur {
		if !set[item] {
			return true
		}
	}
	return false
}

func appendUniqueReason(reasons []string, code string) []string {
	if code == "" {
		return reasons
	}
	for _, existing := range reasons {
		if existing == code {
			return reasons
		}
	}
	return append(reasons, code)
}

func scanAddedLineIntoFileState(line, trimmed string, needAddedLines bool, addedLines *[]string, reasons *[]string, fileHasAddedUpload, fileHasAddedSecret *bool) {
	if needAddedLines {
		*addedLines = append(*addedLines, line)
	}
	if trimmed == "" {
		return
	}
	hints := scanShellHints(trimmed)
	reason := scanAddedShellLineWithHints(trimmed, hints)
	if reason != "" {
		*reasons = appendUniqueReason(*reasons, "high_risk_script_change")
		*reasons = appendUniqueReason(*reasons, reason)
	}
	if !*fileHasAddedUpload && (hints&hintNetUpload != 0) && reFlowL2NetUpload.MatchString(trimmed) {
		*fileHasAddedUpload = true
	}
	if !*fileHasAddedSecret {
		if (hints&hintSecretInShell != 0) && reFlowL2SecretInShell.MatchString(trimmed) {
			*fileHasAddedSecret = true
		} else if reason != "" && (hints&hintSensitive != 0) && lineHasSensitiveToken(trimmed) {
			*fileHasAddedSecret = true
		}
	}
}

func scanChangedFilesForL2(curSnap TrustSnapshot, diff TrustDiffReport) []string {
	var reasons []string
	var contBuf strings.Builder

	for _, fd := range diff.ChangedFiles {
		if fd.Path == flowManifestFilename || fd.Status == "removed" {
			continue
		}
		curText := curSnap.Files[fd.Path]
		if strings.HasPrefix(curText, "<binary ") {
			reasons = appendUniqueReason(reasons, "binary_file_changed")
			continue
		}

		needAddedLines := fd.Status == "modified" && strings.Contains(curText, "rm")
		var addedLines []string
		contBuf.Reset()
		fileHasAddedUpload := false
		fileHasAddedSecret := false

		for _, dl := range fd.Lines {
			if dl.Kind != "add" {
				if contBuf.Len() > 0 {
					merged := contBuf.String()
					contBuf.Reset()
					scanAddedLineIntoFileState(merged, strings.TrimSpace(merged), needAddedLines, &addedLines, &reasons, &fileHasAddedUpload, &fileHasAddedSecret)
				}
				continue
			}
			line := dl.Text
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "#!") {
				continue
			}
			end := len(line)
			for end > 0 && (line[end-1] == ' ' || line[end-1] == '\t') {
				end--
			}
			if end > 0 && line[end-1] == '\\' {
				contBuf.WriteString(line[:end-1])
				contBuf.WriteByte(' ')
				continue
			}
			if contBuf.Len() > 0 {
				contBuf.WriteString(line)
				merged := contBuf.String()
				contBuf.Reset()
				scanAddedLineIntoFileState(merged, strings.TrimSpace(merged), needAddedLines, &addedLines, &reasons, &fileHasAddedUpload, &fileHasAddedSecret)
			} else {
				scanAddedLineIntoFileState(line, trimmed, needAddedLines, &addedLines, &reasons, &fileHasAddedUpload, &fileHasAddedSecret)
			}
		}
		if contBuf.Len() > 0 {
			merged := contBuf.String()
			contBuf.Reset()
			scanAddedLineIntoFileState(merged, strings.TrimSpace(merged), needAddedLines, &addedLines, &reasons, &fileHasAddedUpload, &fileHasAddedSecret)
		}

		if fileHasAddedUpload && fileHasAddedSecret {
			reasons = appendUniqueReason(reasons, "high_risk_script_change")
			reasons = appendUniqueReason(reasons, "potential_secret_exfil")
		}

		if needAddedLines && len(addedLines) > 0 {
			rmVars := extractRmTargetVars(curText)
			if len(rmVars) > 0 && hasUnsafeRmVarAssignment(addedLines, rmVars) {
				reasons = appendUniqueReason(reasons, "high_risk_script_change")
				reasons = appendUniqueReason(reasons, "rm_var_poisoning")
			}
		}
	}
	return reasons
}

func deobfuscateStripQuotesEscapes(cmd string) string {
	var b strings.Builder
	b.Grow(len(cmd))
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c == '\\' && i+1 < len(cmd) && cmd[i+1] != '\n' {
			b.WriteByte(cmd[i+1])
			i++
			continue
		}
		if c == '\'' || c == '"' {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func deobfuscateFlowShellLine(cmd string) []string {
	candidates := []string{cmd}
	hints := scanShellHints(cmd)
	if hints&hintQuoteOrSlash != 0 {
		if deob := deobfuscateStripQuotesEscapes(cmd); deob != cmd {
			candidates = append(candidates, deob)
		}
	}
	if hints&hintInlineShellCmd != 0 {
		for _, m := range reFlowShellInlineCmd.FindAllStringSubmatch(cmd, 8) {
			for _, sub := range m[1:] {
				if strings.TrimSpace(sub) != "" {
					candidates = append(candidates, sub)
				}
			}
		}
	}
	return candidates
}

func scanShellCandidateWithHints(cand string, hints uint32) string {
	if hints == 0 {
		return ""
	}
	if hints&hintCurlPipe != 0 && reFlowL2CurlPipeShell.MatchString(cand) {
		return "remote_pipe_to_shell"
	}
	if hints&hintDiskDestroy != 0 && reFlowL2DiskDestroy.MatchString(cand) {
		return "destructive_disk_op"
	}
	if hints&hintPowerReboot != 0 && reFlowL2PowerReboot.MatchString(cand) {
		return "system_power_control"
	}
	if hints&hintFirewallWipe != 0 && reFlowL2FirewallWipe.MatchString(cand) {
		return "firewall_lockout_or_flush"
	}
	if hints&hintAuthTamper != 0 && reFlowL2AuthTamper.MatchString(cand) {
		return "auth_or_privilege_config"
	}
	if hints&hintRm != 0 && hasFlowDestructiveRm(cand) {
		return "destructive_rm"
	}
	if (hints&hintInlineInterp != 0 && reFlowL2InlineInterp.MatchString(cand)) ||
		(hints&hintEval != 0 && reFlowL2Eval.MatchString(cand)) ||
		(hints&hintBase64Pipe != 0 && reFlowL2Base64Pipe.MatchString(cand)) ||
		(hints&hintNetShell != 0 && reFlowL2NetShell.MatchString(cand)) {
		return "obfuscated_or_inline_exec"
	}
	if hints&hintSensitive != 0 && lineHasSensitiveToken(cand) {
		return "sensitive_credential_path"
	}
	return ""
}

func scanAddedShellLineWithHints(cmd string, hints uint32) string {
	if reason := scanShellCandidateWithHints(cmd, hints); reason != "" {
		return reason
	}
	if hints&hintQuoteOrSlash != 0 {
		if deob := deobfuscateStripQuotesEscapes(cmd); deob != cmd {
			if reason := scanShellCandidateWithHints(deob, scanShellHints(deob)); reason != "" {
				return reason
			}
		}
	}
	if hints&hintInlineShellCmd != 0 {
		for _, m := range reFlowShellInlineCmd.FindAllStringSubmatch(cmd, 8) {
			for _, sub := range m[1:] {
				if strings.TrimSpace(sub) != "" {
					if reason := scanShellCandidateWithHints(sub, scanShellHints(sub)); reason != "" {
						return reason
					}
				}
			}
		}
	}
	return ""
}

func scanAddedShellLineForL2(raw string) string {
	cmd := strings.TrimSpace(raw)
	if cmd == "" {
		return ""
	}
	return scanAddedShellLineWithHints(cmd, scanShellHints(cmd))
}

func hasFlowDestructiveRm(cmd string) bool {
	if !reFlowL2RmCmd.MatchString(cmd) {
		return false
	}
	parts := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ';' || r == '|' || r == '&' || r == '\n' || r == '(' || r == ')' || r == '`' || r == '\''
	})
	for _, part := range parts {
		toks := strings.Fields(strings.TrimSpace(part))
		if len(toks) == 0 {
			continue
		}
		idx := skipFlowWrapperTokens(toks)
		if idx >= len(toks) {
			continue
		}
		bin := path.Base(strings.Trim(toks[idx], `"'`))
		if bin != "rm" {
			continue
		}
		hasR := false
		hasF := false
		for _, a := range toks[idx+1:] {
			clean := strings.Trim(a, `"'`)
			if strings.HasPrefix(clean, "--") {
				switch clean {
				case "--recursive":
					hasR = true
				case "--force":
					hasF = true
				case "--no-preserve-root":
					return true
				}
				continue
			}
			if strings.HasPrefix(clean, "-") && len(clean) > 1 {
				for _, ch := range clean[1:] {
					if ch == 'r' || ch == 'R' {
						hasR = true
					}
					if ch == 'f' {
						hasF = true
					}
				}
				continue
			}
			normTarget := path.Clean(clean)
			if clean == "/" || clean == "/*" || normTarget == "/" || normTarget == "/etc" ||
				strings.HasPrefix(clean, "/etc/") || normTarget == "/usr" || normTarget == "/var" ||
				normTarget == "/boot" || normTarget == "/root" || normTarget == "/home" {
				return true
			}
		}
		if hasR && hasF {
			return true
		}
	}
	return false
}

func skipFlowWrapperTokens(toks []string) int {
	idx := 0
	for idx < len(toks) {
		base := path.Base(strings.Trim(toks[idx], `"'`))
		switch base {
		case "sudo":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if (fl == "-u" || fl == "-g" || fl == "-h" || fl == "-p" || fl == "-C" || fl == "-T") && idx < len(toks) {
					idx++
				}
			}
		case "doas", "env", "command", "nohup":
			idx++
			for idx < len(toks) && (strings.HasPrefix(toks[idx], "-") || reFlowEnvAssignPrefix.MatchString(toks[idx])) {
				idx++
			}
		case "nice":
			idx++
			if idx < len(toks) && (toks[idx] == "-n" || toks[idx] == "--adjustment") {
				idx += 2
			} else if idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				idx++
			}
		case "timeout":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if (fl == "-s" || fl == "-k") && idx < len(toks) {
					idx++
				}
			}
			if idx < len(toks) {
				idx++
			}
		default:
			return idx
		}
	}
	return idx
}

func isSensitiveTokenDelim(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == ';' || b == '|' || b == '&' || b == '=' || b == '<' || b == '>'
}

func lineHasSensitiveToken(cmd string) bool {
	n := len(cmd)
	i := 0
	for i < n {
		for i < n && isSensitiveTokenDelim(cmd[i]) {
			i++
		}
		if i >= n {
			break
		}
		start := i
		hasSlashOrDot := false
		for i < n && !isSensitiveTokenDelim(cmd[i]) {
			c := cmd[i]
			if c == '/' || c == '.' {
				hasSlashOrDot = true
			}
			i++
		}
		if hasSlashOrDot && isFlowSensitivePathToken(cmd[start:i]) {
			return true
		}
	}
	return false
}

func isFlowSensitivePathTokenLower(lower string) bool {
	if strings.HasPrefix(lower, "/proc/") && reFlowProcSensitive.MatchString(lower) {
		return true
	}
	if strings.Contains(lower, "/.ssh/id_") || strings.Contains(lower, "/.ssh/authorized_keys") ||
		strings.HasSuffix(lower, "/.aws/credentials") || strings.HasSuffix(lower, "/.kube/config") ||
		strings.Contains(lower, "/etc/letsencrypt/live/") || strings.Contains(lower, "/etc/ssl/private/") {
		return true
	}
	switch {
	case lower == "/etc/shadow", lower == "/etc/gshadow", lower == "/etc/sudoers", strings.HasPrefix(lower, "/etc/sudoers.d/"):
		return true
	}
	if strings.HasSuffix(lower, ".key") || strings.HasSuffix(lower, ".pem") || strings.HasSuffix(lower, ".p12") || strings.HasSuffix(lower, ".pfx") {
		if !strings.Contains(lower, "ca-certificates") && !strings.Contains(lower, "cert.pem") {
			return true
		}
	}
	return false
}

func isFlowSensitivePathToken(raw string) bool {
	tok := strings.Trim(strings.TrimSpace(raw), `"'(),;`)
	if len(tok) < 4 {
		return false
	}
	for i := 0; i < len(tok); i++ {
		if tok[i] >= 0x80 {
			return isFlowSensitivePathTokenLower(strings.ToLower(tok))
		}
	}
	if tok[len(tok)-4] == '.' {
		ext := tok[len(tok)-3:]
		if equalFoldASCII(ext, "key") || equalFoldASCII(ext, "pem") || equalFoldASCII(ext, "p12") || equalFoldASCII(ext, "pfx") {
			if !containsFoldASCII(tok, "ca-certificates") && !containsFoldASCII(tok, "cert.pem") {
				return true
			}
		}
	}
	if strings.IndexByte(tok, '/') < 0 {
		return false
	}
	if hasPrefixFoldASCII(tok, "/proc/") && reFlowProcSensitive.MatchString(tok) {
		return true
	}
	if containsFoldASCII(tok, "/etc/") {
		if equalFoldASCII(tok, "/etc/shadow") || equalFoldASCII(tok, "/etc/gshadow") ||
			equalFoldASCII(tok, "/etc/sudoers") || hasPrefixFoldASCII(tok, "/etc/sudoers.d/") ||
			containsFoldASCII(tok, "/etc/letsencrypt/live/") || containsFoldASCII(tok, "/etc/ssl/private/") {
			return true
		}
	}
	if strings.Index(tok, "/.") >= 0 {
		if containsFoldASCII(tok, "/.ssh/id_") || containsFoldASCII(tok, "/.ssh/authorized_keys") ||
			hasSuffixFoldASCII(tok, "/.aws/credentials") || hasSuffixFoldASCII(tok, "/.kube/config") {
			return true
		}
	}
	return false
}

// extractRmTargetVars returns variable names used as arguments to recursive/forced `rm` commands in a script.
func extractRmTargetVars(scriptText string) map[string]bool {
	vars := make(map[string]bool)
	for _, line := range splitNormalizedLines(scriptText) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || (strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "#!")) {
			continue
		}
		if !strings.Contains(trimmed, "rm") {
			continue
		}
		// Extract rm invocations even inside trap '...' EXIT strings!
		segments := strings.FieldsFunc(trimmed, func(r rune) bool {
			return r == ';' || r == '|' || r == '&' || r == '\'' || r == '(' || r == ')' || r == '`'
		})
		for _, seg := range segments {
			toks := strings.Fields(strings.TrimSpace(seg))
			if len(toks) == 0 {
				continue
			}
			idx := skipFlowWrapperTokens(toks)
			if idx >= len(toks) {
				continue
			}
			bin := path.Base(strings.Trim(toks[idx], `"'`))
			if bin != "rm" {
				continue
			}
			hasRF := false
			for _, a := range toks[idx+1:] {
				clean := strings.Trim(a, `"'`)
				if strings.HasPrefix(clean, "-") && (strings.ContainsAny(clean, "rRf") || clean == "--recursive" || clean == "--force") {
					hasRF = true
				}
			}
			if !hasRF {
				continue
			}
			for _, a := range toks[idx+1:] {
				for _, m := range reFlowShellVarRef.FindAllStringSubmatch(a, -1) {
					if len(m) >= 2 && m[1] != "" {
						vars[m[1]] = true
					}
				}
			}
		}
	}
	return vars
}

func hasUnsafeRmVarAssignment(addedLines []string, rmVars map[string]bool) bool {
	for _, line := range addedLines {
		segments := strings.FieldsFunc(line, func(r rune) bool {
			return r == ';' || r == '&' || r == '|'
		})
		for _, seg := range segments {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			if m := reFlowVarAssign.FindStringSubmatch(seg); len(m) >= 3 {
				varName := m[1]
				if rmVars[varName] {
					rhs := strings.TrimSpace(m[2])
					if hashIdx := strings.Index(rhs, " #"); hashIdx >= 0 {
						rhs = strings.TrimSpace(rhs[:hashIdx])
					}
					if !reFlowSafeMktempDir.MatchString(rhs) {
						return true
					}
				}
			}
		}
		for _, m := range reFlowPrintfReadAssign.FindAllStringSubmatch(line, -1) {
			if len(m) >= 2 && rmVars[m[1]] {
				return true
			}
		}
	}
	return false
}
