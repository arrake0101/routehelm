package flow

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxBundleUnpackedBytes int64 = 32 << 20 // 32 MiB hard guard
	maxBundleFileCount     int   = 2000
)

var defaultBundleIgnoreNames = map[string]bool{
	".git":         true,
	".rh-undo":     true,
	"node_modules": true,
	".DS_Store":    true,
	"__pycache__":  true,
}

// PackBundle packs a local script directory into a deterministic tar.gz bundle for remote SSH execution.
// Enforces CRLF->LF conversion on UTF-8 text files, blocks '..' & symlink escapes, and caps size at 32 MiB.
func PackBundle(localDir string) (tarGz []byte, fileCount int, rawBytes int64, digestSHA256 string, err error) {
	trimmed := strings.TrimSpace(localDir)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return nil, 0, 0, "", fmt.Errorf("%w: empty bundle directory", ErrFlowInvalid)
	}
	absDir, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, 0, 0, "", err
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return nil, 0, 0, "", fmt.Errorf("stat bundle dir: %w", err)
	}
	if !info.IsDir() {
		return nil, 0, 0, "", fmt.Errorf("%w: %q is not a directory", ErrFlowInvalid, localDir)
	}
	resolvedRoot := absDir
	if eval, eerr := filepath.EvalSymlinks(absDir); eerr == nil {
		resolvedRoot = eval
	}

	type packedFile struct {
		rel  string
		mode int64
		data []byte
	}
	var files []packedFile

	werr := filepath.WalkDir(resolvedRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(resolvedRoot, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		if defaultBundleIgnoreNames[d.Name()] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		for _, seg := range strings.Split(relSlash, "/") {
			if seg == ".." {
				return fmt.Errorf("%w: traversal segment '..' in %q", ErrPathEscape, relSlash)
			}
		}
		if d.Type()&os.ModeSymlink != 0 {
			eval, eerr := filepath.EvalSymlinks(p)
			if eerr != nil || !isSubPath(resolvedRoot, eval) {
				return fmt.Errorf("%w: symlink %q escapes bundle root", ErrPathEscape, relSlash)
			}
			stInfo, serr := os.Stat(eval)
			if serr != nil {
				return serr
			}
			if stInfo.IsDir() {
				return fmt.Errorf("%w: directory symlink %q unsupported", ErrPathEscape, relSlash)
			}
		}
		if d.IsDir() {
			return nil
		}
		fi, ferr := os.Stat(p)
		if ferr != nil {
			return ferr
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file %q", ErrFlowInvalid, relSlash)
		}
		fileCount++
		if fileCount > maxBundleFileCount {
			return fmt.Errorf("%w: bundle exceeds %d files", ErrBundleTooLarge, maxBundleFileCount)
		}
		remaining := maxBundleUnpackedBytes - rawBytes
		if fi.Size() > remaining {
			return fmt.Errorf("%w: bundle exceeds 32 MiB limit", ErrBundleTooLarge)
		}
		f, oerr := os.Open(p)
		if oerr != nil {
			return oerr
		}
		data, rberr := io.ReadAll(io.LimitReader(f, remaining+1))
		_ = f.Close()
		if rberr != nil {
			return rberr
		}
		if int64(len(data)) > remaining {
			return fmt.Errorf("%w: bundle exceeds 32 MiB limit", ErrBundleTooLarge)
		}
		rawBytes += int64(len(data))
		if !bytesContainsNUL(data) && utf8.Valid(data) {
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
		}
		mode := int64(0o644)
		ext := strings.ToLower(filepath.Ext(relSlash))
		if fi.Mode().Perm()&0o111 != 0 || ext == ".sh" || ext == ".bash" || ext == ".py" {
			mode = 0o755
		}
		files = append(files, packedFile{rel: relSlash, mode: mode, data: data})
		return nil
	})
	if werr != nil {
		return nil, 0, 0, "", werr
	}

	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	manifestHash := sha256.New()

	for _, f := range files {
		fh := sha256.Sum256(f.data)
		_, _ = fmt.Fprintf(manifestHash, "%s:%x\n", f.rel, fh)
		hdr := &tar.Header{
			Name:     f.rel,
			Mode:     f.mode,
			Size:     int64(len(f.data)),
			Typeflag: tar.TypeReg,
			ModTime:  time.Unix(0, 0).UTC(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return nil, 0, 0, "", err
		}
		if _, err := tw.Write(f.data); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return nil, 0, 0, "", err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return nil, 0, 0, "", err
	}
	if err := gzw.Close(); err != nil {
		return nil, 0, 0, "", err
	}
	return buf.Bytes(), len(files), rawBytes, hex.EncodeToString(manifestHash.Sum(nil)), nil
}

// StepScriptSource describes whether a script step uploads a single file or packs a multi-file directory bundle.
type StepScriptSource struct {
	IsBundle  bool
	RootDir   string // directory when IsBundle==true
	FilePath  string // exact entry file absolute path
	EntryRel  string // relative entry path inside remote/local workdir (e.g., "run.sh")
}

// ResolveStepScriptSource resolves a step's script_dir / entry safely within flowDir.
func ResolveStepScriptSource(flowDir string, step FlowStep) (StepScriptSource, error) {
	scriptDir := strings.TrimSpace(step.ScriptDir)
	entry := strings.TrimSpace(step.Entry)

	if scriptDir != "" {
		dirAbs, cleanDir, err := SafeJoin(flowDir, scriptDir)
		if err != nil {
			return StepScriptSource{}, err
		}
		info, err := os.Stat(dirAbs)
		if err != nil || !info.IsDir() {
			return StepScriptSource{}, fmt.Errorf("%w: script_dir %q not found", ErrFlowNotFound, scriptDir)
		}
		if entry == "" {
			entry = "run.sh"
		}
		// Allow entry specified either relative to scriptDir ("run.sh") or full relative ("scripts/03-deploy/run.sh").
		entryInDir := strings.TrimPrefix(path.Clean(strings.ReplaceAll(entry, "\\", "/")), cleanDir+"/")
		entryAbs, cleanEntryInDir, err := SafeJoin(dirAbs, entryInDir)
		if err != nil {
			return StepScriptSource{}, err
		}
		if st, serr := os.Stat(entryAbs); serr != nil || st.IsDir() {
			return StepScriptSource{}, fmt.Errorf("%w: entry %q not found in %q", ErrFlowNotFound, entryInDir, scriptDir)
		}
		return StepScriptSource{
			IsBundle: true,
			RootDir:  dirAbs,
			FilePath: entryAbs,
			EntryRel: cleanEntryInDir,
		}, nil
	}

	if entry == "" {
		return StepScriptSource{}, fmt.Errorf("%w: step %q missing entry", ErrFlowInvalid, step.ID)
	}
	entryAbs, cleanRel, err := SafeJoin(flowDir, entry)
	if err != nil {
		return StepScriptSource{}, err
	}
	if st, serr := os.Stat(entryAbs); serr != nil || st.IsDir() {
		return StepScriptSource{}, fmt.Errorf("%w: script entry %q not found", ErrFlowNotFound, cleanRel)
	}
	// If entry lives inside a dedicated step subdir (scripts/<step>/run.sh) with sibling files, pack the whole subdir automatically!
	parentRel := path.Dir(cleanRel)
	if strings.HasPrefix(parentRel, "scripts/") && parentRel != "scripts" {
		parentAbs := filepath.Dir(entryAbs)
		if countRegularFiles(parentAbs) > 1 {
			return StepScriptSource{
				IsBundle: true,
				RootDir:  parentAbs,
				FilePath: entryAbs,
				EntryRel: path.Base(cleanRel),
			}, nil
		}
	}
	return StepScriptSource{
		IsBundle: false,
		RootDir:  filepath.Dir(entryAbs),
		FilePath: entryAbs,
		EntryRel: path.Base(cleanRel),
	}, nil
}

func countRegularFiles(dir string) int {
	count := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if defaultBundleIgnoreNames[d.Name()] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	return count
}

// CheckLocalBashPreflight verifies whether bash/sh is available for local_script execution.
// On Windows, explicitly checks Git Bash installations and flags NeedsAgentRewriteHint when missing.
func CheckLocalBashPreflight() LocalPreflightResult {
	if runtime.GOOS != "windows" {
		if p, err := exec.LookPath("bash"); err == nil {
			return LocalPreflightResult{Available: true, OS: runtime.GOOS, BashPath: p}
		}
		if p, err := exec.LookPath("sh"); err == nil {
			return LocalPreflightResult{Available: true, OS: runtime.GOOS, BashPath: p}
		}
		return LocalPreflightResult{
			Available:             false,
			OS:                    runtime.GOOS,
			NeedsAgentRewriteHint: true,
			Message:               "No POSIX sh/bash interpreter found in PATH.",
		}
	}

	candidates := []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	}
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return LocalPreflightResult{Available: true, OS: "windows", BashPath: cand}
		}
	}
	if p, err := exec.LookPath("bash.exe"); err == nil {
		// Avoid Windows System32 WSL stub when WSL isn't installed by checking it's not System32 unless verified.
		lower := strings.ToLower(p)
		if !strings.Contains(lower, `\system32\bash.exe`) {
			return LocalPreflightResult{Available: true, OS: "windows", BashPath: p}
		}
	}
	return LocalPreflightResult{
		Available:             false,
		OS:                    "windows",
		NeedsAgentRewriteHint: true,
		Message:               "未检测到 Git Bash (bash.exe)；请安装 Git for Windows 或让 Agent 将本机脚本改写为 PowerShell/Python。",
	}
}

// ShellQuote safely single-quotes an argument for POSIX sh.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// packInMemoryTarGz packs a deterministic in-memory map of POSIX shell/template files into a tar.gz archive.
func packInMemoryTarGz(files map[string][]byte) ([]byte, error) {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	fixedTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	for _, rel := range keys {
		raw := bytes.ReplaceAll(files[rel], []byte("\r\n"), []byte("\n"))
		mode := int64(0o644)
		if strings.HasSuffix(rel, ".sh") {
			mode = 0o755
		}
		hdr := &tar.Header{
			Name:    rel,
			Mode:    mode,
			Size:    int64(len(raw)),
			ModTime: fixedTime,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return nil, err
		}
		if _, err := tw.Write(raw); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
