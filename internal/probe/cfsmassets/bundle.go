package cfsmassets

import (
	"bytes"
	"compress/gzip"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const packedAssetMagic = "RHPK"

//go:embed cfsm_bundle.rhpack.gz manifest.json
var embeddedFS embed.FS

var reSafeThemeID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type UpstreamPanelInfo struct {
	Repo    string `json:"repo"`
	Commit  string `json:"commit"`
	Version string `json:"version"`
	License string `json:"license"`
}

type ThemeManifestEntry struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Author      string            `json:"author,omitempty"`
	Description map[string]string `json:"description,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	Repo        string            `json:"repo"`
	Branch      string            `json:"branch"`
	Commit      string            `json:"commit,omitempty"`
	License     string            `json:"license,omitempty"`
	Bundled     bool              `json:"bundled"`
	Official    bool              `json:"official,omitempty"`
	ThemeURL    string            `json:"themeUrl"`
	PreviewURL  string            `json:"previewUrl,omitempty"`
	FileCount   int               `json:"fileCount"`
	RawBytes    int64             `json:"rawBytes"`
}

type BundleManifest struct {
	Schema        int                  `json:"schema"`
	GeneratedAt   string               `json:"generatedAt"`
	UpstreamPanel UpstreamPanelInfo    `json:"upstreamPanel"`
	Themes        []ThemeManifestEntry `json:"themes"`
}

var (
	manifestOnce   sync.Once
	parsedManifest BundleManifest
	bundledThemeID map[string]bool

	packOnce  sync.Once
	packFiles map[string][]byte
	packErr   error
)

func loadManifest() {
	manifestOnce.Do(func() {
		bundledThemeID = make(map[string]bool)
		raw, err := embeddedFS.ReadFile("manifest.json")
		if err != nil {
			return
		}
		var m BundleManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return
		}
		parsedManifest = m
		for _, t := range m.Themes {
			id := strings.ToLower(strings.TrimSpace(t.ID))
			if id != "" && t.Bundled {
				bundledThemeID[id] = true
			}
		}
	})
}

func loadPack() error {
	packOnce.Do(func() {
		raw, err := embeddedFS.ReadFile("cfsm_bundle.rhpack.gz")
		if err != nil {
			packErr = err
			return
		}
		files, err := unpackRHPK(raw)
		if err != nil {
			packErr = err
			return
		}
		packFiles = files
	})
	return packErr
}

func unpackRHPK(gz []byte) (map[string][]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	if len(data) < 4 || string(data[:4]) != packedAssetMagic {
		return nil, errors.New("invalid cfsm packed asset bundle header")
	}

	files := make(map[string][]byte)
	pos := 4
	for pos < len(data) {
		if pos+4 > len(data) {
			return nil, io.ErrUnexpectedEOF
		}
		nameLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if pos+nameLen+4 > len(data) {
			return nil, io.ErrUnexpectedEOF
		}
		name := string(data[pos : pos+nameLen])
		pos += nameLen
		bodyLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if pos+bodyLen > len(data) {
			return nil, io.ErrUnexpectedEOF
		}
		body := data[pos : pos+bodyLen : pos+bodyLen]
		pos += bodyLen

		clean := path.Clean(strings.TrimPrefix(name, "/"))
		if !fs.ValidPath(clean) || clean == "." {
			continue
		}
		files[clean] = body
	}
	return files, nil
}

func cloneThemeEntry(in ThemeManifestEntry) ThemeManifestEntry {
	out := in
	if len(in.Tags) > 0 {
		out.Tags = append([]string(nil), in.Tags...)
	}
	if len(in.Description) > 0 {
		desc := make(map[string]string, len(in.Description))
		for k, v := range in.Description {
			desc[k] = v
		}
		out.Description = desc
	}
	return out
}

func Manifest() BundleManifest {
	loadManifest()
	out := parsedManifest
	if len(parsedManifest.Themes) > 0 {
		out.Themes = make([]ThemeManifestEntry, len(parsedManifest.Themes))
		for i, t := range parsedManifest.Themes {
			out.Themes[i] = cloneThemeEntry(t)
		}
	} else {
		out.Themes = []ThemeManifestEntry{}
	}
	return out
}

func ThemeList() []ThemeManifestEntry {
	return Manifest().Themes
}

func HasTheme(themeID string) bool {
	loadManifest()
	id := strings.ToLower(strings.TrimSpace(themeID))
	if !reSafeThemeID.MatchString(id) {
		return false
	}
	return bundledThemeID[id]
}

func sanitizeRelPath(relPath string) (string, bool) {
	if strings.ContainsAny(relPath, "\\\x00") {
		return "", false
	}
	trimmed := strings.TrimPrefix(relPath, "/")
	if trimmed == "" || trimmed == "." {
		return "", true
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", false
		}
	}
	clean := path.Clean(trimmed)
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." || !fs.ValidPath(clean) {
		return "", false
	}
	return clean, true
}

func OpenThemeFile(themeID, relPath string) ([]byte, string, bool) {
	id := strings.ToLower(strings.TrimSpace(themeID))
	if !HasTheme(id) {
		return nil, "", false
	}
	clean, ok := sanitizeRelPath(relPath)
	if !ok {
		return nil, "", false
	}
	if clean == "" {
		clean = "index.html"
	}
	if err := loadPack(); err != nil {
		return nil, "", false
	}
	body, exists := packFiles["themes/"+id+"/"+clean]
	if !exists {
		return nil, "", false
	}
	cp := make([]byte, len(body))
	copy(cp, body)
	return cp, ContentTypeForPath(clean), true
}

func OpenSharedFile(relPath string) ([]byte, string, bool) {
	clean, ok := sanitizeRelPath(relPath)
	if !ok || clean == "" {
		return nil, "", false
	}
	if err := loadPack(); err != nil {
		return nil, "", false
	}
	body, exists := packFiles["shared/"+clean]
	if !exists {
		return nil, "", false
	}
	cp := make([]byte, len(body))
	copy(cp, body)
	return cp, ContentTypeForPath(clean), true
}

func ListBundlePaths() []string {
	if err := loadPack(); err != nil {
		return nil
	}
	out := make([]string, 0, len(packFiles))
	for k := range packFiles {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func ContentTypeForPath(relPath string) string {
	clean := strings.ToLower(strings.Split(relPath, "?")[0])
	switch path.Ext(clean) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map", ".webmanifest":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".ico":
		return "image/x-icon"
	case ".avif":
		return "image/avif"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".otf":
		return "font/otf"
	case ".ogg":
		return "audio/ogg"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".wasm":
		return "application/wasm"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
