package flow

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxFlowZipUnpackedBytes int64 = 32 << 20 // 32 MiB hard guard
	MaxZipImportBytes       int64 = maxFlowZipUnpackedBytes
	maxFlowZipFiles         int   = 2000
)

// ExportFlowZip packs a portable .rhflow.zip containing ONLY flow.yaml, scripts/**, and files/**.
// Strictly excludes local bindings, schedules, trust state, secrets, and .rh-undo/!
func ExportFlowZip(flowDir string) ([]byte, error) {
	absRoot, err := filepath.Abs(flowDir)
	if err != nil {
		return nil, err
	}
	resolvedRoot := absRoot
	if eval, eerr := filepath.EvalSymlinks(absRoot); eerr == nil {
		resolvedRoot = eval
	}

	rawYAML, err := os.ReadFile(filepath.Join(absRoot, flowManifestFilename))
	if err != nil {
		return nil, err
	}
	if _, err := ParseFlowYAML(rawYAML); err != nil {
		return nil, err
	}

	type zipEntry struct {
		rel  string
		mode fs.FileMode
		data []byte
	}
	entries := []zipEntry{
		{rel: flowManifestFilename, mode: 0o644, data: rawYAML},
	}
	totalBytes := int64(len(rawYAML))

	for _, sub := range []string{"scripts", "files"} {
		subDir := filepath.Join(absRoot, sub)
		info, serr := os.Stat(subDir)
		if serr != nil {
			if os.IsNotExist(serr) {
				continue
			}
			return nil, serr
		}
		if !info.IsDir() {
			continue
		}
		werr := filepath.WalkDir(subDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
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
			rel, rerr := filepath.Rel(absRoot, p)
			if rerr != nil {
				return rerr
			}
			relSlash := filepath.ToSlash(rel)
			if _, verr := ValidateSafeRelPath(relSlash); verr != nil {
				return verr
			}
			if len(entries)+1 > maxFlowZipFiles {
				return fmt.Errorf("%w: exceeds %d files", ErrBundleTooLarge, maxFlowZipFiles)
			}
			data, rberr := os.ReadFile(p)
			if rberr != nil {
				return rberr
			}
			totalBytes += int64(len(data))
			if totalBytes > maxFlowZipUnpackedBytes {
				return fmt.Errorf("%w: exceeds 32 MiB limit", ErrBundleTooLarge)
			}
			mode := fs.FileMode(0o644)
			ext := strings.ToLower(filepath.Ext(relSlash))
			if ext == ".sh" || ext == ".bash" || ext == ".py" {
				mode = 0o755
			}
			entries = append(entries, zipEntry{rel: relSlash, mode: mode, data: data})
			return nil
		})
		if werr != nil {
			return nil, werr
		}
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, ent := range entries {
		hdr := &zip.FileHeader{
			Name:     ent.rel,
			Method:   zip.Deflate,
			Modified: time.Unix(0, 0).UTC(),
		}
		hdr.SetMode(ent.mode)
		w, cerr := zw.CreateHeader(hdr)
		if cerr != nil {
			_ = zw.Close()
			return nil, cerr
		}
		if _, werr := w.Write(ent.data); werr != nil {
			_ = zw.Close()
			return nil, werr
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type parsedZipFlow struct {
	rawYAML  []byte
	spec     FlowSpec
	files    map[string][]byte // scripts/** and files/**
	preview  ImportPreview
}

func parseAndValidateFlowZip(zipBytes []byte) (parsedZipFlow, error) {
	if len(zipBytes) == 0 {
		return parsedZipFlow{}, fmt.Errorf("%w: empty zip archive", ErrFlowInvalid)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return parsedZipFlow{}, fmt.Errorf("%w: invalid zip: %v", ErrFlowInvalid, err)
	}

	rawFiles := make(map[string][]byte)
	var totalBytes int64
	fileCount := 0

	for _, f := range zr.File {
		// Reject symlinks inside zip archive.
		if f.Mode()&os.ModeSymlink != 0 {
			return parsedZipFlow{}, fmt.Errorf("%w: symlink %q rejected in zip", ErrPathEscape, f.Name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ReplaceAll(strings.TrimSpace(f.Name), "\\", "/")
		if name == "" || strings.HasPrefix(name, "/") || (len(name) >= 2 && name[1] == ':') || strings.ContainsRune(name, 0) {
			return parsedZipFlow{}, fmt.Errorf("%w: zip-slip path %q rejected", ErrPathEscape, f.Name)
		}
		cleaned := path.Clean(name)
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains("/"+cleaned+"/", "/../") {
			return parsedZipFlow{}, fmt.Errorf("%w: zip-slip traversal %q rejected", ErrPathEscape, f.Name)
		}
		// Skip macOS archive noise cleanly
		if strings.HasPrefix(cleaned, "__MACOSX/") || path.Base(cleaned) == ".DS_Store" {
			continue
		}

		fileCount++
		if fileCount > maxFlowZipFiles {
			return parsedZipFlow{}, fmt.Errorf("%w: zip exceeds %d files", ErrBundleTooLarge, maxFlowZipFiles)
		}
		remaining := maxFlowZipUnpackedBytes - totalBytes
		if remaining <= 0 {
			return parsedZipFlow{}, fmt.Errorf("%w: zip exceeds 32 MiB unpacked limit", ErrBundleTooLarge)
		}
		rc, oerr := f.Open()
		if oerr != nil {
			return parsedZipFlow{}, oerr
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, remaining+1))
		_ = rc.Close()
		if rerr != nil {
			return parsedZipFlow{}, rerr
		}
		if int64(len(data)) > remaining {
			return parsedZipFlow{}, fmt.Errorf("%w: zip exceeds 32 MiB unpacked limit", ErrBundleTooLarge)
		}
		totalBytes += int64(len(data))
		rawFiles[cleaned] = data
	}

	if len(rawFiles) == 0 {
		return parsedZipFlow{}, fmt.Errorf("%w: zip archive contains no files", ErrFlowInvalid)
	}

	// Support archives both with root flow.yaml and with single top-level folder <slug>/flow.yaml.
	prefix := ""
	suggestedFromDir := ""
	if _, ok := rawFiles[flowManifestFilename]; !ok {
		for p := range rawFiles {
			parts := strings.Split(p, "/")
			if len(parts) == 2 && parts[1] == flowManifestFilename {
				prefix = parts[0] + "/"
				suggestedFromDir = parts[0]
				break
			}
		}
	}
	if prefix != "" {
		stripped := make(map[string][]byte, len(rawFiles))
		for p, data := range rawFiles {
			if !strings.HasPrefix(p, prefix) {
				return parsedZipFlow{}, fmt.Errorf("%w: mixed root paths in zip (%q outside %q)", ErrFlowInvalid, p, prefix)
			}
			rel := strings.TrimPrefix(p, prefix)
			if rel != "" {
				stripped[rel] = data
			}
		}
		rawFiles = stripped
	}

	rawYAML, ok := rawFiles[flowManifestFilename]
	if !ok {
		return parsedZipFlow{}, fmt.Errorf("%w: archive missing %s", ErrFlowInvalid, flowManifestFilename)
	}
	spec, err := ParseFlowYAML(rawYAML)
	if err != nil {
		return parsedZipFlow{}, err
	}

	// Filter & validate only allowed portable paths (flow.yaml, scripts/**, files/**).
	execFiles := make(map[string][]byte)
	normExecFiles := make(map[string][]byte)
	fileList := []string{flowManifestFilename}
	for rel, data := range rawFiles {
		if rel == flowManifestFilename {
			continue
		}
		cleanRel, verr := ValidateSafeRelPath(rel)
		if verr != nil {
			return parsedZipFlow{}, verr
		}
		if !strings.HasPrefix(cleanRel, "scripts/") && !strings.HasPrefix(cleanRel, "files/") {
			return parsedZipFlow{}, fmt.Errorf("%w: unexpected top-level file %q (only flow.yaml, scripts/**, files/** allowed)", ErrFlowInvalid, cleanRel)
		}
		execFiles[cleanRel] = data
		normData := data
		if !bytesContainsNUL(normData) && utf8.Valid(normData) {
			normData = bytes.ReplaceAll(normData, []byte("\r\n"), []byte("\n"))
		}
		normExecFiles[cleanRel] = normData
		fileList = append(fileList, cleanRel)
	}
	sort.Strings(fileList)

	spec.Origin = OriginImported
	skeleton, err := MarshalCanonicalSkeleton(spec)
	if err != nil {
		return parsedZipFlow{}, err
	}
	digest, snap, err := computeDigestFromParts(spec, skeleton, normExecFiles)
	if err != nil {
		return parsedZipFlow{}, err
	}

	suggested := SanitizeSlug(suggestedFromDir)
	if suggestedFromDir == "" {
		suggested = SanitizeSlug(spec.Name)
	}

	return parsedZipFlow{
		rawYAML: rawYAML,
		spec:    spec,
		files:   execFiles,
		preview: ImportPreview{
			SuggestedSlug:   suggested,
			Name:            spec.Name,
			Description:     spec.Description,
			StepCount:       len(spec.Steps),
			FileCount:       len(fileList),
			TotalBytes:      totalBytes,
			CodeDigest:      digest,
			ReadOnly:        snap.ReadOnly,
			DeclaredEffects: snap.DeclaredEffects,
			Files:           fileList,
		},
	}, nil
}

// InspectFlowZip validates a .rhflow.zip archive without writing to disk and returns its security preview.
func InspectFlowZip(zipBytes []byte) (ImportPreview, error) {
	parsed, err := parseAndValidateFlowZip(zipBytes)
	if err != nil {
		return ImportPreview{}, err
	}
	return parsed.preview, nil
}

// ImportFlowZip safely unpacks a .rhflow.zip into <DataDir>/flows/<targetSlug>/ with origin: imported.
// Imported flows are intentionally NEVER auto-trusted; the user reviews TrustDiffReport on first run.
func ImportFlowZip(repo *Repo, zipBytes []byte, targetSlug string, overwrite bool) (FlowDetail, ImportPreview, error) {
	parsed, err := parseAndValidateFlowZip(zipBytes)
	if err != nil {
		return FlowDetail{}, ImportPreview{}, err
	}
	slug := strings.TrimSpace(targetSlug)
	if slug == "" {
		slug = parsed.preview.SuggestedSlug
	}
	if err := ValidateSlug(slug); err != nil {
		return FlowDetail{}, ImportPreview{}, err
	}

	// Ensure origin is marked "imported" via AST patch so comments stay intact; fail closed if patching fails.
	origin := OriginImported
	patchedYAML, perr := PatchFlowYAML(parsed.rawYAML, FlowYAMLPatch{Origin: &origin})
	if perr != nil {
		return FlowDetail{}, ImportPreview{}, perr
	}
	parsed.rawYAML = patchedYAML

	det, err := repo.CreateFlow(slug, parsed.rawYAML, parsed.files, overwrite)
	if err != nil {
		return FlowDetail{}, ImportPreview{}, err
	}
	parsed.preview.SuggestedSlug = slug
	return det, parsed.preview, nil
}
