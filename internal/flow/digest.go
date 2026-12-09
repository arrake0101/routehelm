package flow

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"routehelm/internal/lazyre"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var knownEffectsOrder = []string{
	EffectHostUpdateFacts,
	EffectHostUpdateIPQuality,
	EffectHostSetTags,
	EffectNodeUpsert,
	EffectProbeVerifyHB,
	EffectArtifactEmit,
}

var reEffectLiteral = lazyre.Regexp{Pattern: `\b(host\.update_facts|host\.update_ip_quality|host\.set_tags|node\.upsert|probe\.verify_heartbeat|artifact\.emit)\b`}

// ComputeCodeDigest computes the pure executable fingerprint:
// SHA256(canonical flow.yaml executable skeleton + sorted scripts/** + files/**).
// Strictly excludes host bindings, schedules, display name/description, origin, and .rh-undo/.
func ComputeCodeDigest(flowDir string) (string, TrustSnapshot, error) {
	absRoot, err := filepath.Abs(flowDir)
	if err != nil {
		return "", TrustSnapshot{}, err
	}
	resolvedRoot := absRoot
	if eval, eerr := filepath.EvalSymlinks(absRoot); eerr == nil {
		resolvedRoot = eval
	}

	rawYAML, err := os.ReadFile(filepath.Join(absRoot, flowManifestFilename))
	if err != nil {
		return "", TrustSnapshot{}, err
	}
	spec, err := ParseFlowYAML(rawYAML)
	if err != nil {
		return "", TrustSnapshot{}, err
	}
	skeletonBytes, err := MarshalCanonicalSkeleton(spec)
	if err != nil {
		return "", TrustSnapshot{}, err
	}

	fileBytes := make(map[string][]byte)
	werr := filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == absRoot {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == undoDirName || defaultBundleIgnoreNames[name] {
				return filepath.SkipDir
			}
		}
		if d.Type()&os.ModeSymlink != 0 {
			eval, eerr := filepath.EvalSymlinks(p)
			if eerr != nil || !isSubPath(resolvedRoot, eval) {
				return fmt.Errorf("%w: symlink escape at %q", ErrPathEscape, p)
			}
		}
		if d.IsDir() {
			return nil
		}
		if defaultBundleIgnoreNames[name] {
			return nil
		}
		rel, rerr := filepath.Rel(absRoot, p)
		if rerr != nil {
			return rerr
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == flowManifestFilename {
			return nil
		}
		if _, verr := ValidateSafeRelPath(relSlash); verr != nil {
			return verr
		}
		data, rberr := os.ReadFile(p)
		if rberr != nil {
			return rberr
		}
		if !bytesContainsNUL(data) && utf8.Valid(data) {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
		fileBytes[relSlash] = data
		return nil
	})
	if werr != nil {
		return "", TrustSnapshot{}, werr
	}

	return computeDigestFromParts(spec, skeletonBytes, fileBytes)
}

// computeCodeDigestAndFiles computes both the executable code digest and the sorted
// FlowFileEntry listing in a single directory walk and single file read per file,
// reusing the already-parsed FlowSpec and rawYAML manifest.
func computeCodeDigestAndFiles(flowDir string, spec FlowSpec, rawYAML []byte) (string, TrustSnapshot, []FlowFileEntry, time.Time, error) {
	absRoot, err := filepath.Abs(flowDir)
	if err != nil {
		return "", TrustSnapshot{}, nil, time.Time{}, err
	}
	resolvedRoot := absRoot
	if eval, eerr := filepath.EvalSymlinks(absRoot); eerr == nil {
		resolvedRoot = eval
	}
	skeletonBytes, err := MarshalCanonicalSkeleton(spec)
	if err != nil {
		return "", TrustSnapshot{}, nil, time.Time{}, err
	}

	fileBytes := make(map[string][]byte)
	var files []FlowFileEntry
	var latest time.Time
	werr := filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == absRoot {
			return nil
		}
		rel, rerr := filepath.Rel(absRoot, p)
		if rerr != nil {
			return rerr
		}
		relSlash := filepath.ToSlash(rel)
		name := d.Name()
		if d.IsDir() {
			if name == undoDirName {
				return filepath.SkipDir
			}
			return nil
		}
		if relSlash == undoDirName || strings.HasPrefix(relSlash, undoDirName+"/") {
			return nil
		}
		// Determine whether this entry sits under or matches a bundle-ignored name
		// (excluded from codeDigest, matching ComputeCodeDigest).
		ignoredForDigest := defaultBundleIgnoreNames[name]
		if !ignoredForDigest {
			for _, seg := range strings.Split(relSlash, "/") {
				if defaultBundleIgnoreNames[seg] {
					ignoredForDigest = true
					break
				}
			}
		}
		if d.Type()&os.ModeSymlink != 0 {
			if !ignoredForDigest {
				eval, eerr := filepath.EvalSymlinks(p)
				if eerr != nil || !isSubPath(resolvedRoot, eval) {
					return fmt.Errorf("%w: symlink escape at %q", ErrPathEscape, p)
				}
			}
			// listFlowFiles excludes symlinks from FlowFileEntry listing.
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		var data []byte
		if relSlash == flowManifestFilename {
			data = rawYAML
		} else {
			data, err = os.ReadFile(p)
			if err != nil {
				return err
			}
		}
		sum := sha256.Sum256(data)
		files = append(files, FlowFileEntry{
			Path:    relSlash,
			Size:    info.Size(),
			SHA256:  hex.EncodeToString(sum[:]),
			ModTime: info.ModTime().UTC().Format(time.RFC3339),
		})
		if ignoredForDigest || relSlash == flowManifestFilename {
			return nil
		}
		if _, verr := ValidateSafeRelPath(relSlash); verr != nil {
			return verr
		}
		norm := data
		if !bytesContainsNUL(norm) && utf8.Valid(norm) {
			norm = bytes.ReplaceAll(norm, []byte("\r\n"), []byte("\n"))
		}
		fileBytes[relSlash] = norm
		return nil
	})
	if werr != nil {
		return "", TrustSnapshot{}, nil, time.Time{}, werr
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	digest, snap, err := computeDigestFromParts(spec, skeletonBytes, fileBytes)
	if err != nil {
		return "", TrustSnapshot{}, nil, time.Time{}, err
	}
	return digest, snap, files, latest, nil
}

func computeDigestFromParts(spec FlowSpec, skeletonBytes []byte, fileBytes map[string][]byte) (string, TrustSnapshot, error) {
	paths := make([]string, 0, len(fileBytes))
	for p := range fileBytes {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	h := sha256.New()
	_, _ = h.Write([]byte("routehelm-flow-v2-digest\n"))
	skelSum := sha256.Sum256(skeletonBytes)
	_, _ = fmt.Fprintf(h, "skeleton:%x\n", skelSum)

	snapFiles := make(map[string]string, len(paths))
	effectSet := make(map[string]bool)

	for _, st := range spec.Steps {
		for _, eff := range st.Effects {
			if isKnownEffect(eff) {
				effectSet[eff] = true
			}
		}
		if st.Kind == KindApp {
			switch st.Uses {
			case AppSpeedtest:
				effectSet[EffectHostSetTags] = true
				effectSet[EffectArtifactEmit] = true
			case AppSpeedtestAndRegister:
				effectSet[EffectNodeUpsert] = true
				effectSet[EffectHostSetTags] = true
				effectSet[EffectArtifactEmit] = true
			}
		}
	}

	for _, rel := range paths {
		data := fileBytes[rel]
		fSum := sha256.Sum256(data)
		_, _ = fmt.Fprintf(h, "file:%s:%x\n", rel, fSum)
		if !bytesContainsNUL(data) && utf8.Valid(data) {
			txt := string(data)
			snapFiles[rel] = txt
			for _, m := range reEffectLiteral.FindAllString(txt, -1) {
				effectSet[m] = true
			}
		} else {
			snapFiles[rel] = fmt.Sprintf("<binary sha256:%x size:%d>", fSum, len(data))
		}
	}

	declaredEffects := make([]string, 0, len(effectSet))
	for _, eff := range knownEffectsOrder {
		if effectSet[eff] {
			declaredEffects = append(declaredEffects, eff)
		}
	}

	digest := hex.EncodeToString(h.Sum(nil))
	readOnly := computeEffectiveReadOnly(spec, declaredEffects)
	caps := computeCapabilityProfile(spec, snapFiles, declaredEffects)
	snap := TrustSnapshot{
		CodeDigest:      digest,
		SkeletonYAML:    string(skeletonBytes),
		Files:           snapFiles,
		DeclaredEffects: declaredEffects,
		ReadOnly:        readOnly,
		Capabilities:    caps,
	}
	return digest, snap, nil
}

func computeEffectiveReadOnly(spec FlowSpec, effects []string) bool {
	// Imported .rhflow.zip packs and AI-authored flows MUST ALWAYS pass explicit Trust Diff review
	// on first run — never auto-bypass via self-declared read_only: true!
	if spec.Origin == OriginImported || spec.Origin == OriginAgent {
		return false
	}
	// If any mutating effect is declared, the flow is never read-only.
	for _, eff := range effects {
		switch eff {
		case EffectNodeUpsert, EffectProbeVerifyHB:
			return false
		}
	}
	hasEnabledStep := false
	for _, st := range spec.Steps {
		if !st.IsEnabled() {
			continue
		}
		hasEnabledStep = true
		switch st.Kind {
		case KindAgent:
			// Agent judge is always read-only.
			continue
		case KindApp, KindLocalScript:
			// Local machine execution and app capabilities MUST NEVER auto-bypass Trust Gate.
			return false
		case KindScript:
			if !st.ReadOnly && !spec.ReadOnly {
				return false
			}
		default:
			return false
		}
	}
	return hasEnabledStep
}

func isKnownEffect(eff string) bool {
	for _, k := range knownEffectsOrder {
		if k == eff {
			return true
		}
	}
	return false
}

// BuildTrustDiff compares the current executable contents of flowDir against prevSnapshotJSON
// and returns line-level file diffs and declared effect permissions for the Trust Review Card.
func BuildTrustDiff(flowDir, slug, prevSnapshotJSON string) (TrustDiffReport, error) {
	newDigest, curSnap, err := ComputeCodeDigest(flowDir)
	if err != nil {
		return TrustDiffReport{}, err
	}

	report := TrustDiffReport{
		Slug:            slug,
		ReadOnly:        curSnap.ReadOnly,
		NewDigest:       newDigest,
		DeclaredEffects: curSnap.DeclaredEffects,
	}

	var prevSnap TrustSnapshot
	hasPrev := false
	if strings.TrimSpace(prevSnapshotJSON) != "" {
		if uerr := json.Unmarshal([]byte(prevSnapshotJSON), &prevSnap); uerr == nil && prevSnap.CodeDigest != "" {
			hasPrev = true
		}
	}

	if !hasPrev {
		report.FirstTrust = true
		report.Trusted = false
		report.ChangedFiles = append(report.ChangedFiles, FileDiff{
			Path:   flowManifestFilename,
			Status: "added",
			Lines:  diffLines("", curSnap.SkeletonYAML),
		})
		paths := sortedMapKeys(curSnap.Files)
		for _, p := range paths {
			report.ChangedFiles = append(report.ChangedFiles, FileDiff{
				Path:   p,
				Status: "added",
				Lines:  diffLines("", curSnap.Files[p]),
			})
		}
		report.Summary = fmt.Sprintf("首次信任审阅：共 %d 个可执行文件，声明权限 %d 项", len(report.ChangedFiles), len(curSnap.DeclaredEffects))
		return report, nil
	}

	report.OldDigest = prevSnap.CodeDigest
	if prevSnap.CodeDigest == newDigest {
		report.Trusted = true
		report.Summary = "代码指纹一致，无需重新信任"
		return report, nil
	}

	if prevSnap.SkeletonYAML != curSnap.SkeletonYAML {
		report.ChangedFiles = append(report.ChangedFiles, FileDiff{
			Path:   flowManifestFilename,
			Status: "modified",
			Lines:  diffLines(prevSnap.SkeletonYAML, curSnap.SkeletonYAML),
		})
	}

	allPathsSet := make(map[string]bool, len(prevSnap.Files)+len(curSnap.Files))
	for p := range prevSnap.Files {
		allPathsSet[p] = true
	}
	for p := range curSnap.Files {
		allPathsSet[p] = true
	}
	allPaths := make([]string, 0, len(allPathsSet))
	for p := range allPathsSet {
		allPaths = append(allPaths, p)
	}
	sort.Strings(allPaths)

	for _, p := range allPaths {
		oldContent, hadOld := prevSnap.Files[p]
		newContent, hasNew := curSnap.Files[p]
		switch {
		case !hadOld && hasNew:
			report.ChangedFiles = append(report.ChangedFiles, FileDiff{
				Path:   p,
				Status: "added",
				Lines:  diffLines("", newContent),
			})
		case hadOld && !hasNew:
			report.ChangedFiles = append(report.ChangedFiles, FileDiff{
				Path:   p,
				Status: "removed",
				Lines:  diffLines(oldContent, ""),
			})
		case oldContent != newContent:
			report.ChangedFiles = append(report.ChangedFiles, FileDiff{
				Path:   p,
				Status: "modified",
				Lines:  diffLines(oldContent, newContent),
			})
		}
	}

	report.Summary = fmt.Sprintf("检测到 %d 个可执行文件变更，需确认后执行", len(report.ChangedFiles))
	return report, nil
}

// diffLines computes a clean line-level LCS diff (bounded cleanly for large files).
func diffLines(oldText, newText string) []DiffLine {
	oldLines := splitNormalizedLines(oldText)
	newLines := splitNormalizedLines(newText)

	if len(oldLines) == 0 {
		out := make([]DiffLine, 0, len(newLines))
		for i, l := range newLines {
			out = append(out, DiffLine{Kind: "add", NewLine: i + 1, Text: l})
		}
		return out
	}
	if len(newLines) == 0 {
		out := make([]DiffLine, 0, len(oldLines))
		for i, l := range oldLines {
			out = append(out, DiffLine{Kind: "remove", OldLine: i + 1, Text: l})
		}
		return out
	}

	// Trim identical prefix & suffix before DP to stay O(1) fast on small edits to big scripts.
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}

	midOld := oldLines[prefix : len(oldLines)-suffix]
	midNew := newLines[prefix : len(newLines)-suffix]

	var full []DiffLine
	for i := 0; i < prefix; i++ {
		full = append(full, DiffLine{Kind: "context", OldLine: i + 1, NewLine: i + 1, Text: oldLines[i]})
	}

	// Guard DP matrix size against huge generated files (fallback to full replace hunk).
	if len(midOld)*len(midNew) > 250000 {
		for i, l := range midOld {
			full = append(full, DiffLine{Kind: "remove", OldLine: prefix + i + 1, Text: l})
		}
		for i, l := range midNew {
			full = append(full, DiffLine{Kind: "add", NewLine: prefix + i + 1, Text: l})
		}
	} else {
		m, n := len(midOld), len(midNew)
		dp := make([][]int, m+1)
		for i := range dp {
			dp[i] = make([]int, n+1)
		}
		for i := m - 1; i >= 0; i-- {
			for j := n - 1; j >= 0; j-- {
				if midOld[i] == midNew[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < m && j < n {
			if midOld[i] == midNew[j] {
				full = append(full, DiffLine{Kind: "context", OldLine: prefix + i + 1, NewLine: prefix + j + 1, Text: midOld[i]})
				i++
				j++
			} else if dp[i+1][j] >= dp[i][j+1] {
				full = append(full, DiffLine{Kind: "remove", OldLine: prefix + i + 1, Text: midOld[i]})
				i++
			} else {
				full = append(full, DiffLine{Kind: "add", NewLine: prefix + j + 1, Text: midNew[j]})
				j++
			}
		}
		for ; i < m; i++ {
			full = append(full, DiffLine{Kind: "remove", OldLine: prefix + i + 1, Text: midOld[i]})
		}
		for ; j < n; j++ {
			full = append(full, DiffLine{Kind: "add", NewLine: prefix + j + 1, Text: midNew[j]})
		}
	}

	oldTailStart := len(oldLines) - suffix
	newTailStart := len(newLines) - suffix
	for k := 0; k < suffix; k++ {
		full = append(full, DiffLine{
			Kind:    "context",
			OldLine: oldTailStart + k + 1,
			NewLine: newTailStart + k + 1,
			Text:    oldLines[oldTailStart+k],
		})
	}

	// Keep changed lines plus up to 2 lines of surrounding context for concise review cards.
	keep := make([]bool, len(full))
	for idx, dl := range full {
		if dl.Kind != "context" {
			lo := idx - 2
			if lo < 0 {
				lo = 0
			}
			hi := idx + 2
			if hi >= len(full) {
				hi = len(full) - 1
			}
			for k := lo; k <= hi; k++ {
				keep[k] = true
			}
		}
	}
	trimmed := make([]DiffLine, 0, len(full))
	for idx, dl := range full {
		if keep[idx] {
			trimmed = append(trimmed, dl)
		}
	}
	return trimmed
}

func splitNormalizedLines(s string) []string {
	if s == "" {
		return nil
	}
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	norm = strings.TrimSuffix(norm, "\n")
	if norm == "" {
		return nil
	}
	return strings.Split(norm, "\n")
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func bytesContainsNUL(b []byte) bool {
	return bytes.IndexByte(b, 0) >= 0
}
