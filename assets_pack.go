package routehelm

import (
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
)

const packedAssetMagic = "RHPK"

type lazyPackedFS struct {
	src      fs.FS
	packPath string
	once     sync.Once
	files    map[string][]byte
	dirs     map[string][]fs.DirEntry
	initErr  error
}

func newLazyPackedFS(src fs.FS, packPath string) *lazyPackedFS {
	return &lazyPackedFS{src: src, packPath: packPath}
}

func (p *lazyPackedFS) load() error {
	p.once.Do(func() {
		raw, err := fs.ReadFile(p.src, p.packPath)
		if err != nil {
			p.files = map[string][]byte{}
			p.dirs = map[string][]fs.DirEntry{".": nil}
			return
		}
		files, dirs, err := unpackAssetBundle(raw)
		if err != nil {
			p.initErr = err
			return
		}
		p.files = files
		p.dirs = dirs
	})
	return p.initErr
}

func unpackAssetBundle(gz []byte) (map[string][]byte, map[string][]fs.DirEntry, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, nil, err
	}
	defer zr.Close()

	data, err := io.ReadAll(zr)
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
