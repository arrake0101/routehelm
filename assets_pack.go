package routehelm

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ulikunitz/xz/lzma"
)

const (
	packedAssetMagic          = "RHPK"
	packedLZMAHeaderMagic     = "RHLZ"
	maxPackedLZMA1DictCap     = 8 << 20
	maxPackedUncompressedSize = 64 << 20
)

type lazyPackedFS struct {
	src       fs.FS
	packPaths []string
	once      sync.Once
	files     map[string][]byte
	dirs      map[string][]fs.DirEntry
	initErr   error
}

func newLazyPackedFS(src fs.FS, packPaths ...string) *lazyPackedFS {
	return &lazyPackedFS{src: src, packPaths: packPaths}
}

func (p *lazyPackedFS) load() error {
	p.once.Do(func() {
		var f fs.File
		var err error
		for _, candidate := range p.packPaths {
			if candidate == "" {
				continue
			}
			f, err = p.src.Open(candidate)
			if err == nil {
				break
			}
		}
		if f == nil {
			p.files = map[string][]byte{}
			p.dirs = map[string][]fs.DirEntry{".": nil}
			return
		}
		defer f.Close()

		files, dirs, err := unpackAssetStream(f)
		if err != nil {
			p.initErr = err
			return
		}
		p.files = files
		p.dirs = dirs
	})
	return p.initErr
}

func decompressAssetStream(r io.Reader) ([]byte, error) {
	var hdr [lzma.HeaderLen]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if n < 2 {
		return nil, errors.New("unsupported packed asset compression header")
	}

	// Format 1: RHLZ + uint32BE(rawLen) + standard LZMA1 stream (dict <= 3MiB).
	if n >= 8 && string(hdr[:4]) == packedLZMAHeaderMagic {
		rawLen := binary.BigEndian.Uint32(hdr[4:8])
		if rawLen == 0 || rawLen > maxPackedUncompressedSize {
			return nil, errors.New("invalid packed asset uncompressed size")
		}
		stream := io.MultiReader(bytes.NewReader(hdr[8:n]), r)
		lr, err := (lzma.ReaderConfig{DictCap: maxPackedLZMA1DictCap}).NewReader(bufio.NewReaderSize(stream, 32*1024))
		if err != nil {
			return nil, err
		}
		data := make([]byte, int(rawLen))
		if _, err := io.ReadFull(lr, data); err != nil {
			return nil, err
		}
		var extra [1]byte
		nExtra, err := lr.Read(extra[:])
		if nExtra > 0 {
			return nil, errors.New("packed asset stream exceeds header uncompressed size")
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return data, nil
	}

	stream := io.MultiReader(bytes.NewReader(hdr[:n]), r)

	// Format 2: dual-magic gzip fallback (0x1f 0x8b).
	if hdr[0] == 0x1f && hdr[1] == 0x8b {
		zr, err := gzip.NewReader(stream)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		return io.ReadAll(zr)
	}

	// Format 3: raw classic LZMA1 stream (with optional uncompressed size in header bytes 5..12).
	if n == lzma.HeaderLen && hdr[0] < 225 {
		dictSize := binary.LittleEndian.Uint32(hdr[1:5])
		if dictSize >= lzma.MinDictCap && dictSize <= maxPackedLZMA1DictCap {
			lr, err := (lzma.ReaderConfig{DictCap: maxPackedLZMA1DictCap}).NewReader(bufio.NewReaderSize(stream, 32*1024))
			if err != nil {
				return nil, err
			}
			uncompressedSize := binary.LittleEndian.Uint64(hdr[5:13])
			if uncompressedSize > 0 && uncompressedSize <= maxPackedUncompressedSize {
				data := make([]byte, int(uncompressedSize))
				if _, err := io.ReadFull(lr, data); err != nil {
					return nil, err
				}
				var extra [1]byte
				nExtra, err := lr.Read(extra[:])
				if nExtra > 0 {
					return nil, errors.New("packed asset stream exceeds header uncompressed size")
				}
				if err != nil && !errors.Is(err, io.EOF) {
					return nil, err
				}
				return data, nil
			}
			return io.ReadAll(lr)
		}
	}

	return nil, errors.New("unsupported packed asset compression header")
}

func unpackAssetBundle(packed []byte) (map[string][]byte, map[string][]fs.DirEntry, error) {
	return unpackAssetStream(bytes.NewReader(packed))
}

func unpackAssetStream(r io.Reader) (map[string][]byte, map[string][]fs.DirEntry, error) {
	data, err := decompressAssetStream(r)
	if err != nil {
		return nil, nil, err
	}
	if len(data) < 4 || string(data[:4]) != packedAssetMagic {
		return nil, nil, errors.New("invalid packed asset bundle header")
	}

	files := make(map[string][]byte)
	dirChildren := map[string]map[string]bool{".": {}}
	pos := 4
	for pos < len(data) {
		if pos+4 > len(data) {
			return nil, nil, io.ErrUnexpectedEOF
		}
		nameLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if pos+nameLen+4 > len(data) {
			return nil, nil, io.ErrUnexpectedEOF
		}
		name := string(data[pos : pos+nameLen])
		pos += nameLen
		bodyLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		pos += 4
		if pos+bodyLen > len(data) {
			return nil, nil, io.ErrUnexpectedEOF
		}
		body := data[pos : pos+bodyLen : pos+bodyLen]
		pos += bodyLen

		clean := path.Clean(strings.TrimPrefix(name, "/"))
		if !fs.ValidPath(clean) || clean == "." {
			continue
		}
		files[clean] = body

		cur := clean
		for {
			parent := path.Dir(cur)
			if dirChildren[parent] == nil {
				dirChildren[parent] = make(map[string]bool)
			}
			isDir := cur != clean
			if prev, exists := dirChildren[parent][path.Base(cur)]; !exists || isDir {
				dirChildren[parent][path.Base(cur)] = prev || isDir
			}
			if parent == "." {
				break
			}
			cur = parent
		}
	}

	dirs := make(map[string][]fs.DirEntry, len(dirChildren))
	for dir, kids := range dirChildren {
		names := make([]string, 0, len(kids))
		for k := range kids {
			names = append(names, k)
		}
		sort.Strings(names)
		entries := make([]fs.DirEntry, 0, len(names))
		for _, k := range names {
			isDir := kids[k]
			var size int64
			if !isDir {
				full := k
				if dir != "." {
					full = dir + "/" + k
				}
				size = int64(len(files[full]))
			}
			entries = append(entries, packedFileInfo{name: k, size: size, isDir: isDir})
		}
		dirs[dir] = entries
	}
	return files, dirs, nil
}

func (p *lazyPackedFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if err := p.load(); err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if body, ok := p.files[name]; ok {
		return &packedFile{
			info:   packedFileInfo{name: path.Base(name), size: int64(len(body))},
			Reader: bytes.NewReader(body),
		}, nil
	}
	if entries, ok := p.dirs[name]; ok {
		base := "."
		if name != "." {
			base = path.Base(name)
		}
		return &packedDir{
			info:    packedFileInfo{name: base, isDir: true},
			entries: entries,
		}, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

func (p *lazyPackedFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	if err := p.load(); err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	if body, ok := p.files[name]; ok {
		return packedFileInfo{name: path.Base(name), size: int64(len(body))}, nil
	}
	if _, ok := p.dirs[name]; ok {
		base := "."
		if name != "." {
			base = path.Base(name)
		}
		return packedFileInfo{name: base, isDir: true}, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}

func (p *lazyPackedFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrInvalid}
	}
	if err := p.load(); err != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: err}
	}
	body, ok := p.files[name]
	if !ok {
		if _, isDir := p.dirs[name]; isDir {
			return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
		}
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]byte, len(body))
	copy(out, body)
	return out, nil
}

func (p *lazyPackedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	if err := p.load(); err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	entries, ok := p.dirs[name]
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	out := make([]fs.DirEntry, len(entries))
	copy(out, entries)
	return out, nil
}

type packedFileInfo struct {
	name  string
	size  int64
	isDir bool
}

func (fi packedFileInfo) Name() string       { return fi.name }
func (fi packedFileInfo) Size() int64        { return fi.size }
func (fi packedFileInfo) ModTime() time.Time { return time.Time{} }
func (fi packedFileInfo) IsDir() bool        { return fi.isDir }
func (fi packedFileInfo) Sys() any           { return nil }
func (fi packedFileInfo) Type() fs.FileMode  { return fi.Mode().Type() }
func (fi packedFileInfo) Info() (fs.FileInfo, error) {
	return fi, nil
}
func (fi packedFileInfo) Mode() fs.FileMode {
	if fi.isDir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}

type packedFile struct {
	info packedFileInfo
	*bytes.Reader
}

func (f *packedFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *packedFile) Close() error               { return nil }

type packedDir struct {
	info    packedFileInfo
	entries []fs.DirEntry
	offset  int
}

func (d *packedDir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *packedDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.name, Err: errors.New("is a directory")}
}
func (d *packedDir) Close() error { return nil }
func (d *packedDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		rem := d.entries[d.offset:]
		d.offset = len(d.entries)
		return rem, nil
	}
	if d.offset >= len(d.entries) {
		return nil, io.EOF
	}
	end := d.offset + n
	if end > len(d.entries) {
		end = len(d.entries)
	}
	out := d.entries[d.offset:end]
	d.offset = end
	return out, nil
}
