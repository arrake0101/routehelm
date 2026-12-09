//go:build windows

package proxyservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	pipeBufferSize = 64 * 1024
	pipeSDDL       = "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;AU)"
)

var (
	modKernel32       = windows.NewLazySystemDLL("kernel32.dll")
	procWaitNamedPipe = modKernel32.NewProc("WaitNamedPipeW")
)

func programDataDir() string {
	if pd := strings.TrimSpace(os.Getenv("ProgramData")); pd != "" {
		return pd
	}
	return `C:\ProgramData`
}

// DefaultIPCAddr returns the Windows named pipe path for routehelm-service.
func DefaultIPCAddr() string {
	return `\\.\pipe\routehelm-core-service`
}

// DefaultTokenPath returns the Windows local authentication token path.
func DefaultTokenPath() string {
	return filepath.Join(programDataDir(), "RouteHelm", "service.token")
}

// DefaultInstalledBinaryPath returns the Windows installed daemon binary path.
func DefaultInstalledBinaryPath() string {
	return filepath.Join(programDataDir(), "RouteHelm", "bin", "routehelm-service.exe")
}

func platformSupported() bool {
	return true
}

func platformElevationMethod() string {
	return "uac"
}

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

type pipeListener struct {
	addr       string
	nameUTF16  *uint16
	sd         *windows.SECURITY_DESCRIPTOR
	closeEvent windows.Handle

	mu       sync.Mutex
	nextPipe windows.Handle
	closed   bool
}

// ListenIPC creates a Windows Named Pipe listener wrapped as a standard net.Listener.
func ListenIPC(addr string) (net.Listener, error) {
	clean := strings.TrimSpace(addr)
	if clean == "" {
		clean = DefaultIPCAddr()
	}
	namePtr, err := windows.UTF16PtrFromString(clean)
	if err != nil {
		return nil, fmt.Errorf("invalid pipe name: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString(pipeSDDL)
	if err != nil {
		return nil, fmt.Errorf("build pipe security descriptor: %w", err)
	}
	closeEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("create close event: %w", err)
	}

	l := &pipeListener{
		addr:       clean,
		nameUTF16:  namePtr,
		sd:         sd,
		closeEvent: closeEv,
	}
	firstPipe, err := l.createPipeInstance(true)
	if err != nil {
		_ = windows.CloseHandle(closeEv)
		return nil, err
	}
	l.nextPipe = firstPipe
	return l, nil
}

func (l *pipeListener) createPipeInstance(first bool) (windows.Handle, error) {
	openMode := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		openMode |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	pipeMode := uint32(windows.PIPE_TYPE_BYTE | windows.PIPE_READMODE_BYTE | windows.PIPE_WAIT | windows.PIPE_REJECT_REMOTE_CLIENTS)
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: l.sd,
		InheritHandle:      0,
	}
	h, err := windows.CreateNamedPipe(
		l.nameUTF16,
		openMode,
		pipeMode,
		windows.PIPE_UNLIMITED_INSTANCES,
		pipeBufferSize,
		pipeBufferSize,
		0,
		&sa,
	)
	if err != nil {
		return 0, fmt.Errorf("CreateNamedPipe(%s): %w", l.addr, err)
	}
	return h, nil
}

func (l *pipeListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, net.ErrClosed
	}
	h := l.nextPipe
	l.nextPipe = 0
	l.mu.Unlock()

	if h == 0 {
		var err error
		h, err = l.createPipeInstance(false)
		if err != nil {
			return nil, err
		}
	}

	connEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(connEv) }()

	ov := windows.Overlapped{HEvent: connEv}
	err = windows.ConnectNamedPipe(h, &ov)
	if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
		if !errors.Is(err, windows.ERROR_IO_PENDING) {
			_ = windows.CloseHandle(h)
			return nil, err
		}
		waitIdx, werr := windows.WaitForMultipleObjects([]windows.Handle{connEv, l.closeEvent}, false, windows.INFINITE)
		if werr != nil {
			_ = windows.CancelIoEx(h, &ov)
			var dummy uint32
			_ = windows.GetOverlappedResult(h, &ov, &dummy, true)
			_ = windows.CloseHandle(h)
			return nil, werr
		}
		if waitIdx == windows.WAIT_OBJECT_0+1 {
			_ = windows.CancelIoEx(h, &ov)
			var dummy uint32
			_ = windows.GetOverlappedResult(h, &ov, &dummy, true)
			_ = windows.CloseHandle(h)
			return nil, net.ErrClosed
		}
		var dummy uint32
		if rerr := windows.GetOverlappedResult(h, &ov, &dummy, false); rerr != nil {
			_ = windows.CloseHandle(h)
			return nil, rerr
		}
	}

	l.mu.Lock()
	if !l.closed && l.nextPipe == 0 {
		if nextH, nerr := l.createPipeInstance(false); nerr == nil {
			l.nextPipe = nextH
		}
	}
	l.mu.Unlock()

	return newPipeConn(h, l.addr, true)
}

func (l *pipeListener) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	pending := l.nextPipe
	l.nextPipe = 0
	l.mu.Unlock()

	_ = windows.SetEvent(l.closeEvent)
	if pending != 0 {
		_ = windows.CloseHandle(pending)
	}
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return pipeAddr(l.addr)
}

func waitNamedPipe(namePtr *uint16, timeoutMs uint32) error {
	r1, _, e1 := procWaitNamedPipe.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(timeoutMs))
	if r1 == 0 {
		if e1 != nil && e1 != windows.ERROR_SUCCESS {
			return e1
		}
		return windows.ERROR_SEM_TIMEOUT
	}
	return nil
}

// DialIPC connects to a Windows Named Pipe server and returns a net.Conn.
func DialIPC(ctx context.Context, addr string) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	clean := strings.TrimSpace(addr)
	if clean == "" {
		clean = DefaultIPCAddr()
	}
	namePtr, err := windows.UTF16PtrFromString(clean)
	if err != nil {
		return nil, fmt.Errorf("invalid pipe name: %w", err)
	}

	flags := uint32(windows.FILE_FLAG_OVERLAPPED | windows.SECURITY_SQOS_PRESENT | windows.SECURITY_IDENTIFICATION)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			flags,
			0,
		)
		if err == nil {
			return newPipeConn(h, clean, false)
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			return nil, err
		}
		waitMs := uint32(100)
		if dl, ok := ctx.Deadline(); ok {
			rem := time.Until(dl)
			if rem <= 0 {
				return nil, context.DeadlineExceeded
			}
			if rem < 100*time.Millisecond {
				waitMs = uint32(rem.Milliseconds())
				if waitMs == 0 {
					waitMs = 1
				}
			}
		}
		_ = waitNamedPipe(namePtr, waitMs)
	}
}

type pipeConn struct {
	h          windows.Handle
	addr       string
	isServer   bool
	closeEvent windows.Handle
	readEvent  windows.Handle
	writeEvent windows.Handle
	readWake   windows.Handle
	writeWake  windows.Handle

	readDeadline  atomic.Int64
	writeDeadline atomic.Int64

	readMu  sync.Mutex
	writeMu sync.Mutex

	stateMu sync.Mutex
	closed  bool
	ioWG    sync.WaitGroup
}

func newPipeConn(h windows.Handle, addr string, isServer bool) (*pipeConn, error) {
	closeEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	readEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(closeEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	writeEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(readEv)
		_ = windows.CloseHandle(closeEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	readWake, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(writeEv)
		_ = windows.CloseHandle(readEv)
		_ = windows.CloseHandle(closeEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	writeWake, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(readWake)
		_ = windows.CloseHandle(writeEv)
		_ = windows.CloseHandle(readEv)
		_ = windows.CloseHandle(closeEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return &pipeConn{
		h:          h,
		addr:       addr,
		isServer:   isServer,
		closeEvent: closeEv,
		readEvent:  readEv,
		writeEvent: writeEv,
		readWake:   readWake,
		writeWake:  writeWake,
	}, nil
}

func (c *pipeConn) acquireIO() bool {
	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		return false
	}
	c.ioWG.Add(1)
	c.stateMu.Unlock()
	return true
}

func (c *pipeConn) releaseIO() {
	c.ioWG.Done()
}

func deadlineWaitMs(dlNano int64) (uint32, bool) {
	if dlNano == 0 {
		return windows.INFINITE, false
	}
	rem := time.Until(time.Unix(0, dlNano))
	if rem <= 0 {
		return 0, true
	}
	ms := rem.Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	if ms > int64(windows.INFINITE-1) {
		return windows.INFINITE - 1, false
	}
	return uint32(ms), false
}

func isPipeEOF(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_NO_DATA) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)
}

func (c *pipeConn) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()

	if !c.acquireIO() {
		return 0, net.ErrClosed
	}
	defer c.releaseIO()

	if _, expired := deadlineWaitMs(c.readDeadline.Load()); expired {
		return 0, os.ErrDeadlineExceeded
	}
	_ = windows.ResetEvent(c.readEvent)
	ov := windows.Overlapped{HEvent: c.readEvent}
	var n uint32
	err := windows.ReadFile(c.h, b, &n, &ov)
	if err == nil {
		return int(n), nil
	}
	if errors.Is(err, windows.ERROR_MORE_DATA) {
		return int(n), nil
	}
	if isPipeEOF(err) {
		return 0, io.EOF
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return 0, err
	}

	for {
		waitMs, expired := deadlineWaitMs(c.readDeadline.Load())
		if expired {
			_ = windows.CancelIoEx(c.h, &ov)
			rerr := windows.GetOverlappedResult(c.h, &ov, &n, true)
			if rerr == nil || errors.Is(rerr, windows.ERROR_MORE_DATA) {
				return int(n), nil
			}
			return 0, os.ErrDeadlineExceeded
		}
		idx, werr := windows.WaitForMultipleObjects([]windows.Handle{c.readEvent, c.closeEvent, c.readWake}, false, waitMs)
		if werr != nil {
			_ = windows.CancelIoEx(c.h, &ov)
			_ = windows.GetOverlappedResult(c.h, &ov, &n, true)
			return 0, werr
		}
		switch idx {
		case windows.WAIT_OBJECT_0:
			rerr := windows.GetOverlappedResult(c.h, &ov, &n, false)
			if rerr == nil || errors.Is(rerr, windows.ERROR_MORE_DATA) {
				return int(n), nil
			}
			if isPipeEOF(rerr) {
				if n > 0 {
					return int(n), nil
				}
				return 0, io.EOF
			}
			return int(n), rerr
		case windows.WAIT_OBJECT_0 + 1:
			_ = windows.CancelIoEx(c.h, &ov)
			_ = windows.GetOverlappedResult(c.h, &ov, &n, true)
			return 0, net.ErrClosed
		case windows.WAIT_OBJECT_0 + 2:
			continue
		case uint32(windows.WAIT_TIMEOUT):
			_ = windows.CancelIoEx(c.h, &ov)
			rerr := windows.GetOverlappedResult(c.h, &ov, &n, true)
			if rerr == nil || errors.Is(rerr, windows.ERROR_MORE_DATA) {
				return int(n), nil
			}
			return 0, os.ErrDeadlineExceeded
		default:
			_ = windows.CancelIoEx(c.h, &ov)
			_ = windows.GetOverlappedResult(c.h, &ov, &n, true)
			return 0, io.EOF
		}
	}
}

func (c *pipeConn) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if !c.acquireIO() {
		return 0, net.ErrClosed
	}
	defer c.releaseIO()

	if _, expired := deadlineWaitMs(c.writeDeadline.Load()); expired {
		return 0, os.ErrDeadlineExceeded
	}
	_ = windows.ResetEvent(c.writeEvent)
	ov := windows.Overlapped{HEvent: c.writeEvent}
	var n uint32
	err := windows.WriteFile(c.h, b, &n, &ov)
	if err == nil {
		return int(n), nil
	}
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return 0, err
	}

	for {
		waitMs, expired := deadlineWaitMs(c.writeDeadline.Load())
		if expired {
			_ = windows.CancelIoEx(c.h, &ov)
			rerr := windows.GetOverlappedResult(c.h, &ov, &n, true)
			if rerr == nil {
				return int(n), nil
			}
			return 0, os.ErrDeadlineExceeded
		}
		idx, werr := windows.WaitForMultipleObjects([]windows.Handle{c.writeEvent, c.closeEvent, c.writeWake}, false, waitMs)
		if werr != nil {
			_ = windows.CancelIoEx(c.h, &ov)
			_ = windows.GetOverlappedResult(c.h, &ov, &n, true)
			return 0, werr
		}
		switch idx {
		case windows.WAIT_OBJECT_0:
			rerr := windows.GetOverlappedResult(c.h, &ov, &n, false)
			if rerr != nil {
				return int(n), rerr
			}
			return int(n), nil
		case windows.WAIT_OBJECT_0 + 1:
			_ = windows.CancelIoEx(c.h, &ov)
			_ = windows.GetOverlappedResult(c.h, &ov, &n, true)
			return 0, net.ErrClosed
		case windows.WAIT_OBJECT_0 + 2:
			continue
		case uint32(windows.WAIT_TIMEOUT):
			_ = windows.CancelIoEx(c.h, &ov)
			rerr := windows.GetOverlappedResult(c.h, &ov, &n, true)
			if rerr == nil {
				return int(n), nil
			}
			return 0, os.ErrDeadlineExceeded
		default:
			_ = windows.CancelIoEx(c.h, &ov)
			_ = windows.GetOverlappedResult(c.h, &ov, &n, true)
			return 0, net.ErrClosed
		}
	}
}

func (c *pipeConn) Close() error {
	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		return nil
	}
	c.closed = true
	c.stateMu.Unlock()

	_ = windows.SetEvent(c.closeEvent)
	_ = windows.CancelIoEx(c.h, nil)
	c.ioWG.Wait()

	if c.isServer {
		_ = windows.FlushFileBuffers(c.h)
		_ = windows.DisconnectNamedPipe(c.h)
	}
	err := windows.CloseHandle(c.h)
	_ = windows.CloseHandle(c.closeEvent)
	_ = windows.CloseHandle(c.readEvent)
	_ = windows.CloseHandle(c.writeEvent)
	_ = windows.CloseHandle(c.readWake)
	_ = windows.CloseHandle(c.writeWake)
	return err
}

func (c *pipeConn) LocalAddr() net.Addr  { return pipeAddr(c.addr) }
func (c *pipeConn) RemoteAddr() net.Addr { return pipeAddr(c.addr) }

func (c *pipeConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	_ = c.SetWriteDeadline(t)
	return nil
}

func (c *pipeConn) SetReadDeadline(t time.Time) error {
	if t.IsZero() {
		c.readDeadline.Store(0)
	} else {
		c.readDeadline.Store(t.UnixNano())
	}
	_ = windows.SetEvent(c.readWake)
	return nil
}

func (c *pipeConn) SetWriteDeadline(t time.Time) error {
	if t.IsZero() {
		c.writeDeadline.Store(0)
	} else {
		c.writeDeadline.Store(t.UnixNano())
	}
	_ = windows.SetEvent(c.writeWake)
	return nil
}
