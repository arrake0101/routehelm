package cfsmassets

import (
	"bufio"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ulikunitz/xz/lzma"

	"routehelm/internal/lazyre"
)

const (
	packedAssetMagic     = "RHPK"
	packedAssetV2Magic   = "RHP2"
	rhp2CodecRaw         = 0
	rhp2CodecLZMA1       = 1
	rhp2CodecGzip        = 2
	maxCFSMChunkRawBytes = 32 << 20
	maxCFSMDictCap       = 8 << 20
)

//go:embed cfsm_bundle.rhpack.gz
var embeddedBundle string

//go:embed manifest.json
var embeddedManifest []byte

var reSafeThemeID = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9_-]{0,63}$`}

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

type rhp2Chunk struct {
	codec   uint8
	dataOff uint32
	compLen uint32
	rawLen  uint32

	once        sync.Once
	decoded     []byte
	err         error
	wasDecoded  atomic.Bool
}

func (c *rhp2Chunk) decode(raw string) ([]byte, error) {
	c.once.Do(func() {
		payload := raw[c.dataOff : c.dataOff+c.compLen]
		switch c.codec {
		case rhp2CodecRaw:
			out := make([]byte, int(c.rawLen))
			copy(out, payload)
			c.decoded = out
			c.wasDecoded.Store(true)
		case rhp2CodecLZMA1:
			lr, err := (lzma.ReaderConfig{DictCap: maxCFSMDictCap}).NewReader(
				bufio.NewReaderSize(strings.NewReader(payload), 32*1024),
			)
			if err != nil {
				c.err = err
				return
			}
			out := make([]byte, int(c.rawLen))
			if _, err := io.ReadFull(lr, out); err != nil {
				c.err = err
				return
			}
			var extra [1]byte
			nExtra, err := lr.Read(extra[:])
			if nExtra > 0 {
				c.err = errors.New("cfsm rhp2 lzma chunk exceeds declared raw length")
				return
			}
			if err != nil && !errors.Is(err, io.EOF) {
				c.err = err
				return
			}
			c.decoded = out
			c.wasDecoded.Store(true)
		case rhp2CodecGzip:
			zr, err := gzip.NewReader(strings.NewReader(payload))
			if err != nil {
				c.err = err
				return
			}
			defer zr.Close()
			out := make([]byte, int(c.rawLen))
			if _, err := io.ReadFull(zr, out); err != nil {
				c.err = err
				return
			}
			c.decoded = out
			c.wasDecoded.Store(true)
		default:
			c.err = errors.New("unsupported cfsm rhp2 chunk codec")
		}
	})
	return c.decoded, c.err
}

type rhp2Entry struct {
	chunkIdx uint32
	blobOff  uint32
	blobLen  uint32
}

type bundleStore struct {
	raw         string
	chunks      []*rhp2Chunk
	entries     map[string]rhp2Entry
	sortedPaths []string
	legacyFiles map[string][]byte
}

func parseBundleStore(raw string) (*bundleStore, error) {
	if len(raw) >= 12 && raw[:4] == packedAssetV2Magic {
		return parseRHP2Store(raw)
	}
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		files, err := unpackLegacyRHPK(strings.NewReader(raw))
		if err != nil {
			return nil, err
		}
		paths := make([]string, 0, len(files))
		for k := range files {
			paths = append(paths, k)
		}
		sort.Strings(paths)
		return &bundleStore{
			legacyFiles: files,
			sortedPaths: paths,
		}, nil
	}
	return nil, errors.New("invalid cfsm packed asset bundle header")
}

func beUint16Str(s string, off int) uint16 {
	return uint16(s[off])<<8 | uint16(s[off+1])
}

func beUint32Str(s string, off int) uint32 {
	return uint32(s[off])<<24 | uint32(s[off+1])<<16 | uint32(s[off+2])<<8 | uint32(s[off+3])
}

func parseRHP2Store(raw string) (*bundleStore, error) {
	chunkCount := beUint32Str(raw, 4)
	entryCount := beUint32Str(raw, 8)
	rawLen64 := uint64(len(raw))
	pos := uint64(12)
	if pos+uint64(chunkCount)*13 > rawLen64 {
		return nil, io.ErrUnexpectedEOF
	}

	chunks := make([]*rhp2Chunk, int(chunkCount))
	for i := uint32(0); i < chunkCount; i++ {
		codec := raw[pos]
		dataOff := beUint32Str(raw, int(pos+1))
		compLen := beUint32Str(raw, int(pos+5))
		rawLen := beUint32Str(raw, int(pos+9))
		pos += 13

		if uint64(dataOff)+uint64(compLen) > rawLen64 {
			return nil, errors.New("cfsm rhp2 chunk out of bounds")
		}
		if rawLen > maxCFSMChunkRawBytes {
			return nil, errors.New("cfsm rhp2 chunk exceeds maximum raw size")
		}
		if codec == rhp2CodecRaw && compLen != rawLen {
			return nil, errors.New("cfsm rhp2 raw chunk length mismatch")
		}
		chunks[i] = &rhp2Chunk{
			codec:   codec,
			dataOff: dataOff,
			compLen: compLen,
			rawLen:  rawLen,
		}
	}

	entries := make(map[string]rhp2Entry, int(entryCount))
	paths := make([]string, 0, int(entryCount))
	for i := uint32(0); i < entryCount; i++ {
		if pos+2 > rawLen64 {
			return nil, io.ErrUnexpectedEOF
		}
		pathLen := uint64(beUint16Str(raw, int(pos)))
		pos += 2
		if pos+pathLen+12 > rawLen64 {
			return nil, io.ErrUnexpectedEOF
		}
		name := raw[pos : pos+pathLen]
		pos += pathLen
		chunkIdx := beUint32Str(raw, int(pos))
		blobOff := beUint32Str(raw, int(pos+4))
		blobLen := beUint32Str(raw, int(pos+8))
		pos += 12

		if chunkIdx >= chunkCount {
			return nil, errors.New("cfsm rhp2 entry chunk index out of range")
		}
		ch := chunks[chunkIdx]
		if uint64(blobOff)+uint64(blobLen) > uint64(ch.rawLen) {
			return nil, errors.New("cfsm rhp2 entry slice out of bounds")
		}
		clean := path.Clean(strings.TrimPrefix(name, "/"))
		if !fs.ValidPath(clean) || clean == "." {
			continue
		}
		entries[clean] = rhp2Entry{
			chunkIdx: chunkIdx,
			blobOff:  blobOff,
			blobLen:  blobLen,
		}
		paths = append(paths, clean)
	}

	if !sort.StringsAreSorted(paths) {
		sort.Strings(paths)
	}
	return &bundleStore{
		raw:         raw,
		chunks:      chunks,
		entries:     entries,
		sortedPaths: paths,
	}, nil
}

func (s *bundleStore) readFile(key string) ([]byte, bool) {
	if s.legacyFiles != nil {
		body, exists := s.legacyFiles[key]
		if !exists {
			return nil, false
		}
		cp := make([]byte, len(body))
		copy(cp, body)
		return cp, true
	}
	e, exists := s.entries[key]
	if !exists {
		return nil, false
	}
	ch := s.chunks[e.chunkIdx]
	if ch.codec == rhp2CodecRaw {
		start := int(ch.dataOff) + int(e.blobOff)
		cp := make([]byte, int(e.blobLen))
		copy(cp, s.raw[start:start+int(e.blobLen)])
		return cp, true
	}
	decoded, err := ch.decode(s.raw)
	if err != nil {
		return nil, false
	}
	cp := make([]byte, int(e.blobLen))
	copy(cp, decoded[e.blobOff:e.blobOff+e.blobLen])
	return cp, true
}

func (s *bundleStore) decodedChunkCount() int {
	n := 0
	for _, ch := range s.chunks {
		if ch.wasDecoded.Load() {
			n++
		}
	}
	return n
}

var (
	manifestOnce   sync.Once
	parsedManifest BundleManifest
	bundledThemeID map[string]bool

	packOnce  sync.Once
	packStore *bundleStore
	packErr   error
)

func loadManifest() {
	manifestOnce.Do(func() {
		bundledThemeID = make(map[string]bool)
		if len(embeddedManifest) == 0 {
			return
		}
		var m BundleManifest
		if err := json.Unmarshal(embeddedManifest, &m); err != nil {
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

func loadPack() (*bundleStore, error) {
	packOnce.Do(func() {
		store, err := parseBundleStore(embeddedBundle)
		if err != nil {
			packErr = err
			return
		}
		packStore = store
	})
	return packStore, packErr
}

func unpackLegacyRHPK(r io.Reader) (map[string][]byte, error) {
	zr, err := gzip.NewReader(r)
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
	store, err := loadPack()
	if err != nil {
		return nil, "", false
	}
	cp, exists := store.readFile("themes/" + id + "/" + clean)
	if !exists {
		return nil, "", false
	}
	return cp, ContentTypeForPath(clean), true
}

func OpenSharedFile(relPath string) ([]byte, string, bool) {
	clean, ok := sanitizeRelPath(relPath)
	if !ok || clean == "" {
		return nil, "", false
	}
	store, err := loadPack()
	if err != nil {
		return nil, "", false
	}
	cp, exists := store.readFile("shared/" + clean)
	if !exists {
		return nil, "", false
	}
	return cp, ContentTypeForPath(clean), true
}

func ListBundlePaths() []string {
	store, err := loadPack()
	if err != nil {
		return nil
	}
	out := make([]string, len(store.sortedPaths))
	copy(out, store.sortedPaths)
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
