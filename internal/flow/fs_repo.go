package flow

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	flowManifestFilename = "flow.yaml"
	undoDirName          = ".rh-undo"
	maxUndoSnapshots     = 10
	maxEditableFileBytes = 4 << 20 // 4 MiB per editable text file
)

// Repo manages Folder-as-Flow directories under <DataDir>/flows/.
type Repo struct {
	dataDir  string
	flowsDir string
	mu       sync.RWMutex
}

// NewRepo creates a Flow disk repository rooted at <dataDir>/flows.
func NewRepo(dataDir string) (*Repo, error) {
	trimmed := strings.TrimSpace(dataDir)
	if trimmed == "" {
		return nil, fmt.Errorf("dataDir is required")
	}
	absData, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, err
	}
	flowsDir := filepath.Join(absData, "flows")
	if err := os.MkdirAll(flowsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create flows dir: %w", err)
	}
	return &Repo{
		dataDir:  absData,
		flowsDir: flowsDir,
	}, nil
}

// DataDir returns the root application DataDir.
func (r *Repo) DataDir() string { return r.dataDir }

// FlowsDir returns <DataDir>/flows.
func (r *Repo) FlowsDir() string { return r.flowsDir }

// WorkspaceBinDir returns <DataDir>/workspace/bin.
func (r *Repo) WorkspaceBinDir() string { return filepath.Join(r.dataDir, "workspace", "bin") }

// WorkspaceRunsDir returns <DataDir>/workspace/runs.
func (r *Repo) WorkspaceRunsDir() string { return filepath.Join(r.dataDir, "workspace", "runs") }

// FlowDir returns the validated directory path for slug (<DataDir>/flows/<slug>).
func (r *Repo) FlowDir(slug string) (string, error) {
	if err := ValidateSlug(slug); err != nil {
		return "", err
	}
	target := filepath.Join(r.flowsDir, slug)
	if !isSubPath(r.flowsDir, target) {
		return "", fmt.Errorf("%w: slug %q", ErrPathEscape, slug)
	}
	return target, nil
}

// SafeJoin resolves relPath inside flowDir and blocks path traversal and symlink escapes.
func SafeJoin(flowDir, relPath string) (string, string, error) {
	cleanRel, err := ValidateSafeRelPath(relPath)
	if err != nil {
		return "", "", err
	}
	absRoot, err := filepath.Abs(flowDir)
	if err != nil {
		return "", "", err
	}
	resolvedRoot := absRoot
	if eval, eerr := filepath.EvalSymlinks(absRoot); eerr == nil {
		resolvedRoot = eval
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleanRel))
	if !isSubPath(absRoot, target) {
		return "", "", fmt.Errorf("%w: %q", ErrPathEscape, relPath)
	}
	// Check existing ancestors/target for symlink escapes outside resolvedRoot.
	cur := target
	for {
		if _, serr := os.Lstat(cur); serr == nil {
			eval, eerr := filepath.EvalSymlinks(cur)
			if eerr != nil || !isSubPath(resolvedRoot, eval) {
				return "", "", fmt.Errorf("%w: symlink escape at %q", ErrPathEscape, relPath)
			}
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur || parent == absRoot {
			break
		}
		cur = parent
	}
	return target, cleanRel, nil
}

// ListFlows scans <DataDir>/flows/*/flow.yaml and returns live summaries sorted by slug.
func (r *Repo) ListFlows() ([]FlowSummary, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entries, err := os.ReadDir(r.flowsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var summaries []FlowSummary
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		slug := ent.Name()
		if ValidateSlug(slug) != nil {
			continue
		}
		flowDir := filepath.Join(r.flowsDir, slug)
		manifestPath := filepath.Join(flowDir, flowManifestFilename)
		if _, err := os.Stat(manifestPath); err != nil {
			continue
		}
		det, err := r.loadFlowDetailLocked(slug)
		if err != nil {
			continue
		}
		summaries = append(summaries, det.Summary)
	}
	sort.Slice(summaries, func(i, j int) bool { return summaries[i].Slug < summaries[j].Slug })
	return summaries, nil
}

// GetFlow loads full parsed spec, raw YAML, file tree, live codeDigest, and undo availability from disk.
func (r *Repo) GetFlow(slug string) (FlowDetail, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.loadFlowDetailLocked(slug)
}

func (r *Repo) loadFlowDetailLocked(slug string) (FlowDetail, error) {
	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return FlowDetail{}, err
	}
	manifestPath := filepath.Join(flowDir, flowManifestFilename)
	rawYAML, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return FlowDetail{}, fmt.Errorf("%w: %s", ErrFlowNotFound, slug)
		}
		return FlowDetail{}, err
	}
	spec, err := ParseFlowYAML(rawYAML)
	if err != nil {
		return FlowDetail{}, err
	}
	digest, snap, err := ComputeCodeDigest(flowDir)
	if err != nil {
		return FlowDetail{}, err
	}
	files, latestMod, err := listFlowFiles(flowDir)
	if err != nil {
		return FlowDetail{}, err
	}
	hasUndo := hasUndoSnapshot(flowDir)
	origin := spec.Origin
	if origin == "" {
		origin = OriginUser
	}
	return FlowDetail{
		Summary: FlowSummary{
			Slug:            slug,
			Name:            spec.Name,
			Description:     spec.Description,
			Origin:          origin,
			ReadOnly:        snap.ReadOnly,
			StepCount:       len(spec.Steps),
			FileCount:       len(files),
			CodeDigest:      digest,
			DeclaredEffects: snap.DeclaredEffects,
			HasUndo:         hasUndo,
			ModTime:         latestMod.UTC().Format(time.RFC3339),
			DirPath:         flowDir,
		},
		Spec:    spec,
		RawYAML: string(rawYAML),
		Files:   files,
	}, nil
}

// CreateFlow materializes a new flow directory with flow.yaml and any script/data files.
func (r *Repo) CreateFlow(slug string, rawYAML []byte, files map[string][]byte, overwrite bool) (FlowDetail, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return FlowDetail{}, err
	}
	if _, err := ParseFlowYAML(rawYAML); err != nil {
		return FlowDetail{}, err
	}
	if _, err := os.Stat(flowDir); err == nil {
		if !overwrite {
			return FlowDetail{}, fmt.Errorf("%w: %s", ErrFlowExists, slug)
		}
		_ = r.recordUndoSnapshotLocked(flowDir)
	}
	if err := os.MkdirAll(flowDir, 0o755); err != nil {
		return FlowDetail{}, err
	}
	if err := atomicWriteFile(filepath.Join(flowDir, flowManifestFilename), rawYAML, 0o644); err != nil {
		return FlowDetail{}, err
	}
	for rel, content := range files {
		cleanRel, verr := ValidateSafeRelPath(rel)
		if verr != nil {
			return FlowDetail{}, verr
		}
		if cleanRel == flowManifestFilename {
			continue
		}
		absPath, _, serr := SafeJoin(flowDir, cleanRel)
		if serr != nil {
			return FlowDetail{}, serr
		}
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			return FlowDetail{}, err
		}
		mode := os.FileMode(0o644)
		ext := strings.ToLower(filepath.Ext(cleanRel))
		if ext == ".sh" || ext == ".bash" || ext == ".py" {
			mode = 0o755
		}
		if err := atomicWriteFile(absPath, content, mode); err != nil {
			return FlowDetail{}, err
		}
	}
	return r.loadFlowDetailLocked(slug)
}

// ReadFlowFile reads any UTF-8 file inside a flow directory with strict path sandbox validation.
func (r *Repo) ReadFlowFile(slug, relPath string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return "", err
	}
	absPath, _, err := SafeJoin(flowDir, relPath)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%w: %s/%s", ErrFlowNotFound, slug, relPath)
		}
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%w: %s is a directory", ErrFlowInvalid, relPath)
	}
	if info.Size() > maxEditableFileBytes {
		return "", fmt.Errorf("%w: file %s exceeds 4 MiB", ErrBundleTooLarge, relPath)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// WriteFlowFile atomically writes a file inside a flow directory, optionally recording an Undo snapshot first.
func (r *Repo) WriteFlowFile(slug, relPath string, content []byte, recordUndo bool) (FlowDetail, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return FlowDetail{}, err
	}
	if _, err := os.Stat(filepath.Join(flowDir, flowManifestFilename)); err != nil {
		if os.IsNotExist(err) {
			return FlowDetail{}, fmt.Errorf("%w: %s", ErrFlowNotFound, slug)
		}
		return FlowDetail{}, err
	}
	if int64(len(content)) > maxEditableFileBytes {
		return FlowDetail{}, fmt.Errorf("%w: file %s exceeds 4 MiB", ErrBundleTooLarge, relPath)
	}
	absPath, cleanRel, err := SafeJoin(flowDir, relPath)
	if err != nil {
		return FlowDetail{}, err
	}
	if cleanRel == flowManifestFilename {
		if _, perr := ParseFlowYAML(content); perr != nil {
			return FlowDetail{}, perr
		}
	}
	if recordUndo {
		_ = r.recordUndoSnapshotLocked(flowDir)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return FlowDetail{}, err
	}
	mode := os.FileMode(0o644)
	ext := strings.ToLower(filepath.Ext(cleanRel))
	if ext == ".sh" || ext == ".bash" || ext == ".py" {
		mode = 0o755
	}
	if err := atomicWriteFile(absPath, content, mode); err != nil {
		return FlowDetail{}, err
	}
	return r.loadFlowDetailLocked(slug)
}

// DeleteFlowFile removes a non-manifest file inside a flow directory (recording Undo snapshot first).
func (r *Repo) DeleteFlowFile(slug, relPath string, recordUndo bool) (FlowDetail, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return FlowDetail{}, err
	}
	absPath, cleanRel, err := SafeJoin(flowDir, relPath)
	if err != nil {
		return FlowDetail{}, err
	}
	if cleanRel == flowManifestFilename {
		return FlowDetail{}, fmt.Errorf("%w: cannot delete flow.yaml directly", ErrFlowInvalid)
	}
	if recordUndo {
		_ = r.recordUndoSnapshotLocked(flowDir)
	}
	if err := os.Remove(absPath); err != nil && !os.IsNotExist(err) {
		return FlowDetail{}, err
	}
	return r.loadFlowDetailLocked(slug)
}

// PatchFlowYAMLFile performs a comment-preserving YAML AST patch on flow.yaml with automatic Undo snapshot.
func (r *Repo) PatchFlowYAMLFile(slug string, patch FlowYAMLPatch, recordUndo bool) (FlowDetail, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return FlowDetail{}, err
	}
	manifestPath := filepath.Join(flowDir, flowManifestFilename)
	existingRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return FlowDetail{}, fmt.Errorf("%w: %s", ErrFlowNotFound, slug)
		}
		return FlowDetail{}, err
	}
	patched, err := PatchFlowYAML(existingRaw, patch)
	if err != nil {
		return FlowDetail{}, err
	}
	if recordUndo {
		_ = r.recordUndoSnapshotLocked(flowDir)
	}
	if err := atomicWriteFile(manifestPath, patched, 0o644); err != nil {
		return FlowDetail{}, err
	}
	return r.loadFlowDetailLocked(slug)
}

// UpsertFlowFiles atomically applies flow.yaml (optional) + multiple files under ONE Undo snapshot (ideal for AI flow_upsert).
func (r *Repo) UpsertFlowFiles(slug string, rawYAML []byte, files map[string][]byte, recordUndo bool) (FlowDetail, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return FlowDetail{}, err
	}
	manifestPath := filepath.Join(flowDir, flowManifestFilename)
	exists := false
	if _, serr := os.Stat(manifestPath); serr == nil {
		exists = true
	}
	if len(rawYAML) > 0 {
		if _, perr := ParseFlowYAML(rawYAML); perr != nil {
			return FlowDetail{}, perr
		}
	} else if !exists {
		return FlowDetail{}, fmt.Errorf("%w: flow.yaml required for new flow %q", ErrFlowInvalid, slug)
	}
	if exists && recordUndo {
		_ = r.recordUndoSnapshotLocked(flowDir)
	}
	if err := os.MkdirAll(flowDir, 0o755); err != nil {
		return FlowDetail{}, err
	}
	if len(rawYAML) > 0 {
		if err := atomicWriteFile(manifestPath, rawYAML, 0o644); err != nil {
			return FlowDetail{}, err
		}
	}
	for rel, content := range files {
		if int64(len(content)) > maxEditableFileBytes {
			return FlowDetail{}, fmt.Errorf("%w: file %s exceeds 4 MiB", ErrBundleTooLarge, rel)
		}
		absPath, cleanRel, serr := SafeJoin(flowDir, rel)
		if serr != nil {
			return FlowDetail{}, serr
		}
		if cleanRel == flowManifestFilename {
			if _, perr := ParseFlowYAML(content); perr != nil {
				return FlowDetail{}, perr
			}
		}
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			return FlowDetail{}, err
		}
		mode := os.FileMode(0o644)
		ext := strings.ToLower(filepath.Ext(cleanRel))
		if ext == ".sh" || ext == ".bash" || ext == ".py" {
			mode = 0o755
		}
		if err := atomicWriteFile(absPath, content, mode); err != nil {
			return FlowDetail{}, err
		}
	}
	return r.loadFlowDetailLocked(slug)
}

// DeleteFlow removes an entire flow directory from disk.
func (r *Repo) DeleteFlow(slug string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return err
	}
	if _, err := os.Stat(flowDir); os.IsNotExist(err) {
		return fmt.Errorf("%w: %s", ErrFlowNotFound, slug)
	}
	return os.RemoveAll(flowDir)
}

// HasExternalChanges checks whether the flow's live disk codeDigest differs from lastKnownDigest.
func (r *Repo) HasExternalChanges(slug, lastKnownDigest string) (changed bool, currentDigest string, err error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return false, "", err
	}
	digest, _, err := ComputeCodeDigest(flowDir)
	if err != nil {
		return false, "", err
	}
	return strings.TrimSpace(lastKnownDigest) != digest, digest, nil
}

// undoSnapshot stores all regular text/binary files before a mutation so UndoLastChange restores exact prior state.
type undoSnapshot struct {
	CreatedAt string            `json:"createdAt"`
	Files     map[string][]byte `json:"files"`
}

func (r *Repo) recordUndoSnapshotLocked(flowDir string) error {
	files := make(map[string][]byte)
	err := filepath.WalkDir(flowDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, rerr := filepath.Rel(flowDir, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == undoDirName || strings.HasPrefix(relSlash, undoDirName+"/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || info.Size() > maxEditableFileBytes {
			return nil
		}
		b, rberr := os.ReadFile(p)
		if rberr != nil {
			return rberr
		}
		files[relSlash] = b
		return nil
	})
	if err != nil || len(files) == 0 {
		return err
	}
	undoDir := filepath.Join(flowDir, undoDirName)
	if err := os.MkdirAll(undoDir, 0o755); err != nil {
		return err
	}
	snap := undoSnapshot{
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Files:     files,
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%020d.json", time.Now().UTC().UnixNano())
	if err := atomicWriteFile(filepath.Join(undoDir, name), raw, 0o600); err != nil {
		return err
	}
	pruneUndoSnapshots(undoDir, maxUndoSnapshots)
	return nil
}

// UndoLastChange restores the latest .rh-undo/ snapshot for 1-click Undo of AI/user modifications.
func (r *Repo) UndoLastChange(slug string) (FlowDetail, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	flowDir, err := r.FlowDir(slug)
	if err != nil {
		return FlowDetail{}, err
	}
	undoDir := filepath.Join(flowDir, undoDirName)
	entries, err := os.ReadDir(undoDir)
	if err != nil {
		return FlowDetail{}, ErrUndoEmpty
	}
	var names []string
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".json") {
			names = append(names, ent.Name())
		}
	}
	if len(names) == 0 {
		return FlowDetail{}, ErrUndoEmpty
	}
	sort.Strings(names)
	latestPath := filepath.Join(undoDir, names[len(names)-1])
	raw, err := os.ReadFile(latestPath)
	if err != nil {
		return FlowDetail{}, err
	}
	var snap undoSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return FlowDetail{}, err
	}

	// Remove current files outside .rh-undo that are not in the snapshot.
	_ = filepath.WalkDir(flowDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		rel, rerr := filepath.Rel(flowDir, p)
		if rerr != nil || rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == undoDirName || strings.HasPrefix(relSlash, undoDirName+"/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if _, ok := snap.Files[relSlash]; !ok {
			_ = os.Remove(p)
		}
		return nil
	})

	// Restore snapshot files cleanly.
	for rel, data := range snap.Files {
		absPath, cleanRel, serr := SafeJoin(flowDir, rel)
		if serr != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			return FlowDetail{}, err
		}
		mode := os.FileMode(0o644)
		ext := strings.ToLower(filepath.Ext(cleanRel))
		if ext == ".sh" || ext == ".bash" || ext == ".py" {
			mode = 0o755
		}
		if err := atomicWriteFile(absPath, data, mode); err != nil {
			return FlowDetail{}, err
		}
	}
	_ = os.Remove(latestPath)
	return r.loadFlowDetailLocked(slug)
}

func hasUndoSnapshot(flowDir string) bool {
	entries, err := os.ReadDir(filepath.Join(flowDir, undoDirName))
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".json") {
			return true
		}
	}
	return false
}

func pruneUndoSnapshots(undoDir string, keep int) {
	entries, err := os.ReadDir(undoDir)
	if err != nil {
		return
	}
	var names []string
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".json") {
			names = append(names, ent.Name())
		}
	}
	if len(names) <= keep {
		return
	}
	sort.Strings(names)
	for _, old := range names[:len(names)-keep] {
		_ = os.Remove(filepath.Join(undoDir, old))
	}
}

func listFlowFiles(flowDir string) ([]FlowFileEntry, time.Time, error) {
	var files []FlowFileEntry
	var latest time.Time
	err := filepath.WalkDir(flowDir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, rerr := filepath.Rel(flowDir, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == undoDirName || strings.HasPrefix(relSlash, undoDirName+"/") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		data, rberr := os.ReadFile(p)
		if rberr != nil {
			return rberr
		}
		sum := sha256.Sum256(data)
		files = append(files, FlowFileEntry{
			Path:    relSlash,
			Size:    info.Size(),
			SHA256:  hex.EncodeToString(sum[:]),
			ModTime: info.ModTime().UTC().Format(time.RFC3339),
		})
		return nil
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, latest, nil
}

func atomicWriteFile(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".rh-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	_ = os.Chmod(tmpName, perm)
	if err := os.Rename(tmpName, dst); err != nil {
		// Windows fallback if destination exists and Rename hits sharing violation
		_ = os.Remove(dst)
		if err2 := os.Rename(tmpName, dst); err2 != nil {
			_ = os.Remove(tmpName)
			return err2
		}
	}
	return nil
}

func isSubPath(root, target string) bool {
	absRoot, err1 := filepath.Abs(root)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
