package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

const maxMetaOutputBytes = 5 << 20 // 5 MiB bounded cap for suppressed metadata trailer

type ExecOptions struct {
	Timeout            time.Duration
	MaxOutputBytes     int
	Mutating           bool
	Stdin              io.Reader
	SuppressFromMarker string
}

type ExecResult struct {
	HostID     string `json:"hostId"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	MetaOutput string `json:"-"`
	DurationMs int64  `json:"durationMs"`
	Truncated  bool   `json:"truncated"`
}

type boundedBuffer struct {
	mu        sync.Mutex
	limit     int
	buf       bytes.Buffer
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	rem := b.limit - b.buf.Len()
	if rem <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		_, _ = b.buf.Write(p[:rem])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *boundedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

// streamingOutputWriter records bounded output while flushing scrubbed lines/chunks
// in real time via onChunk (with PEM private-key block buffering so multi-line keys
// are redacted as a unit before ever hitting the event bus).
// When suppressMarker is non-empty, the first occurrence of suppressMarker and all
// subsequent bytes are routed strictly into metaBuf — never into buf or onChunk.
type streamingOutputWriter struct {
	buf            *boundedBuffer
	metaBuf        *boundedBuffer
	suppressMarker []byte
	stream         string
	scrubFn        func(string) string
	onChunk        func(stream, chunk string)
	cbMu           *sync.Mutex
	mu             sync.Mutex
	pending        bytes.Buffer
	inMeta         bool
	inPEM          bool
	pemTruncated   bool
	pemBuffer      bytes.Buffer
}

func (w *streamingOutputWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(w.suppressMarker) == 0 {
		_, _ = w.buf.Write(p)
		if w.onChunk == nil {
			return len(p), nil
		}
		var toEmit []string
		w.mu.Lock()
		w.pending.Write(p)
		toEmit = w.drainPendingNoMarkerLocked()
		w.mu.Unlock()
		w.emitChunks(toEmit)
		return len(p), nil
	}

	var toEmit []string
	w.mu.Lock()
	if w.inMeta {
		if w.metaBuf != nil {
			_, _ = w.metaBuf.Write(p)
		}
		w.mu.Unlock()
		return len(p), nil
	}
	w.pending.Write(p)
	toEmit = w.drainPendingWithMarkerLocked(false)
	w.mu.Unlock()
	w.emitChunks(toEmit)
	return len(p), nil
}

func (w *streamingOutputWriter) drainPendingNoMarkerLocked() []string {
	var toEmit []string
	for {
		data := w.pending.Bytes()
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			// Bound pending memory even on huge single-line output (including malformed PEM blocks).
			if w.inPEM && w.pending.Len() >= 16384 {
				w.pending.Reset()
				if !w.pemTruncated {
					toEmit = append(toEmit, "[REDACTED_SECRET]\n")
					w.pemTruncated = true
				}
				w.pemBuffer.Reset()
			} else if !w.inPEM && w.pending.Len() >= 2048 {
				chunk := w.pending.String()
				w.pending.Reset()
				w.processPartialChunkForEmitLocked(chunk, &toEmit)
			}
			break
		}
		line := string(data[:idx+1])
		w.pending.Next(idx + 1)
		w.processLineForEmitLocked(line, &toEmit)
	}
	return toEmit
}

func (w *streamingOutputWriter) drainPendingWithMarkerLocked(flushing bool) []string {
	var toEmit []string
	marker := w.suppressMarker
	for w.pending.Len() > 0 {
		data := w.pending.Bytes()
		if mIdx := bytes.Index(data, marker); mIdx >= 0 {
			var prefix []byte
			if mIdx > 0 {
				prefix = append([]byte(nil), data[:mIdx]...)
			}
			metaPart := append([]byte(nil), data[mIdx:]...)
			w.pending.Reset()
			w.inMeta = true
			if len(prefix) > 0 {
				_, _ = w.buf.Write(prefix)
				w.collectEmitBytesLocked(prefix, &toEmit)
			}
			w.flushPEMLocked(&toEmit)
			if w.metaBuf != nil {
				_, _ = w.metaBuf.Write(metaPart)
			}
			break
		}

		nlIdx := bytes.IndexByte(data, '\n')
		if nlIdx >= 0 {
			line := append([]byte(nil), data[:nlIdx+1]...)
			w.pending.Next(nlIdx + 1)
			_, _ = w.buf.Write(line)
			if w.onChunk != nil {
				w.processLineForEmitLocked(string(line), &toEmit)
			}
			continue
		}

		if flushing {
			rem := append([]byte(nil), data...)
			w.pending.Reset()
			_, _ = w.buf.Write(rem)
			w.collectEmitBytesLocked(rem, &toEmit)
			break
		}

		// Bound memory on gigantic single-line output without newlines while holding
		// len(marker)-1 trailing bytes so a marker straddling the 2048B boundary can never leak.
		const partialLimit = 2048
		if len(data) >= partialLimit {
			keep := len(marker) - 1
			if keep < 0 {
				keep = 0
			}
			safeLen := len(data) - keep
			if safeLen > 0 {
				chunk := append([]byte(nil), data[:safeLen]...)
				w.pending.Next(safeLen)
				_, _ = w.buf.Write(chunk)
				if w.onChunk != nil {
					w.processPartialChunkForEmitLocked(string(chunk), &toEmit)
				}
			}
		}
		break
	}
	return toEmit
}

func (w *streamingOutputWriter) collectEmitBytesLocked(b []byte, toEmit *[]string) {
	if w.onChunk == nil || len(b) == 0 {
		return
	}
	rem := b
	for len(rem) > 0 {
		nl := bytes.IndexByte(rem, '\n')
		if nl >= 0 {
			w.processLineForEmitLocked(string(rem[:nl+1]), toEmit)
			rem = rem[nl+1:]
			continue
		}
		if w.inPEM {
			if !w.pemTruncated {
				w.pemBuffer.Write(rem)
			}
		} else {
			*toEmit = append(*toEmit, string(rem))
		}
		break
	}
}

func (w *streamingOutputWriter) processPartialChunkForEmitLocked(chunk string, toEmit *[]string) {
	if w.inPEM {
		if !w.pemTruncated {
			w.pemBuffer.WriteString(chunk)
			if w.pemBuffer.Len() >= 16384 {
				*toEmit = append(*toEmit, "[REDACTED_SECRET]\n")
				w.pemBuffer.Reset()
				w.pemTruncated = true
			}
		}
		return
	}
	if strings.Contains(chunk, "-----BEGIN ") {
		w.inPEM = true
		w.pemTruncated = false
		w.pemBuffer.Reset()
		w.pemBuffer.WriteString(chunk)
		return
	}
	*toEmit = append(*toEmit, chunk)
}

func (w *streamingOutputWriter) processLineForEmitLocked(line string, toEmit *[]string) {
	if !w.inPEM && strings.Contains(line, "-----BEGIN ") {
		w.inPEM = true
		w.pemTruncated = false
		w.pemBuffer.Reset()
		w.pemBuffer.WriteString(line)
		return
	}
	if w.inPEM {
		if strings.Contains(line, "-----END ") {
			if !w.pemTruncated {
				w.pemBuffer.WriteString(line)
				*toEmit = append(*toEmit, w.pemBuffer.String())
			}
			w.pemBuffer.Reset()
			w.inPEM = false
			w.pemTruncated = false
		} else if !w.pemTruncated {
			w.pemBuffer.WriteString(line)
			if w.pemBuffer.Len() >= 16384 {
				*toEmit = append(*toEmit, "[REDACTED_SECRET]\n")
				w.pemBuffer.Reset()
				w.pemTruncated = true
			}
		}
		return
	}
	*toEmit = append(*toEmit, line)
}

func (w *streamingOutputWriter) flushPEMLocked(toEmit *[]string) {
	if !w.inPEM {
		return
	}
	if w.onChunk != nil && !w.pemTruncated && w.pemBuffer.Len() > 0 {
		*toEmit = append(*toEmit, w.pemBuffer.String())
	}
	w.pemBuffer.Reset()
	w.inPEM = false
	w.pemTruncated = false
}

func (w *streamingOutputWriter) Flush() {
	var toEmit []string
	w.mu.Lock()
	if len(w.suppressMarker) > 0 {
		if !w.inMeta && w.pending.Len() > 0 {
			toEmit = w.drainPendingWithMarkerLocked(true)
		}
		w.flushPEMLocked(&toEmit)
		w.mu.Unlock()
		w.emitChunks(toEmit)
		return
	}
	if w.onChunk == nil {
		w.mu.Unlock()
		return
	}
	if w.inPEM {
		if !w.pemTruncated {
			if w.pending.Len() > 0 {
				w.pemBuffer.Write(w.pending.Bytes())
			}
			if w.pemBuffer.Len() > 0 {
				toEmit = append(toEmit, w.pemBuffer.String())
			}
		}
		w.pending.Reset()
		w.pemBuffer.Reset()
		w.inPEM = false
		w.pemTruncated = false
	} else if w.pending.Len() > 0 {
		toEmit = append(toEmit, w.pending.String())
		w.pending.Reset()
	}
	w.mu.Unlock()
	w.emitChunks(toEmit)
}

func (w *streamingOutputWriter) emitChunks(chunks []string) {
	if w.onChunk == nil || len(chunks) == 0 {
		return
	}
	for _, raw := range chunks {
		if raw == "" {
			continue
		}
		clean := raw
		if w.scrubFn != nil {
			clean = w.scrubFn(raw)
		}
		if w.cbMu != nil {
			w.cbMu.Lock()
			w.onChunk(w.stream, clean)
			w.cbMu.Unlock()
		} else {
			w.onChunk(w.stream, clean)
		}
	}
}

func (m *Manager) ExecCommand(ctx context.Context, hostID, command string, opts ExecOptions) (ExecResult, error) {
	return m.ExecStream(ctx, hostID, command, opts, nil)
}

// ExecStream runs a remote command over SSH and streams scrubbed stdout/stderr chunks
// via onChunk in real time while also collecting bounded ExecResult outputs.
func (m *Manager) ExecStream(ctx context.Context, hostID, command string, opts ExecOptions, onChunk func(stream, chunk string)) (ExecResult, error) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return ExecResult{}, errors.New("command cannot be empty")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	maxBytes := opts.MaxOutputBytes
	if maxBytes <= 0 {
		maxBytes = 256 * 1024
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	client, _, err := m.GetOrDialClient(execCtx, hostID)
	if err != nil {
		return ExecResult{}, err
	}
	releaseOp := m.acquirePooledOp(hostID, client)
	defer func() {
		if releaseOp != nil {
			releaseOp()
		}
	}()

	sess, err := client.NewSession()
	if err != nil {
		// Stale pooled connection retry (1x)
		releaseOp()
		releaseOp = nil
		m.evictStaleClient(hostID, client, "ssh exec session init failed: "+err.Error())

		client, _, err = m.GetOrDialClient(execCtx, hostID)
		if err != nil {
			return ExecResult{}, err
		}
		releaseOp = m.acquirePooledOp(hostID, client)
		sess, err = client.NewSession()
		if err != nil {
			if isClosedTransportErr(err) {
				m.evictStaleClient(hostID, client, "ssh exec session retry failed: "+err.Error())
				return ExecResult{}, fmt.Errorf("%w: new ssh exec session: %s", ErrConnectionLost, m.scrub(err.Error()))
			}
			return ExecResult{}, fmt.Errorf("new ssh exec session: %s", m.scrub(err.Error()))
		}
	}
	defer sess.Close()

	stdoutBuf := &boundedBuffer{limit: maxBytes}
	stderrBuf := &boundedBuffer{limit: maxBytes}
	suppressMarker := strings.Trim(opts.SuppressFromMarker, "\r\n")
	var metaBuf *boundedBuffer
	if suppressMarker != "" {
		metaBuf = &boundedBuffer{limit: maxMetaOutputBytes}
	}
	var cbMu sync.Mutex
	stdoutWriter := &streamingOutputWriter{
		buf:            stdoutBuf,
		metaBuf:        metaBuf,
		suppressMarker: []byte(suppressMarker),
		stream:         "stdout",
		scrubFn:        m.scrub,
		onChunk:        onChunk,
		cbMu:           &cbMu,
	}
	stderrWriter := &streamingOutputWriter{
		buf:     stderrBuf,
		stream:  "stderr",
		scrubFn: m.scrub,
		onChunk: onChunk,
		cbMu:    &cbMu,
	}
	sess.Stdout = io.Writer(stdoutWriter)
	sess.Stderr = io.Writer(stderrWriter)
	if opts.Stdin != nil {
		sess.Stdin = opts.Stdin
	}

	if err := sess.Start(cmd); err != nil {
		if isClosedTransportErr(err) {
			m.evictStaleClient(hostID, client, "start ssh command failed: "+err.Error())
			return ExecResult{}, fmt.Errorf("%w: start ssh command: %s", ErrConnectionLost, m.scrub(err.Error()))
		}
		return ExecResult{}, fmt.Errorf("start ssh command: %s", m.scrub(err.Error()))
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- sess.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-execCtx.Done():
		_ = sess.Signal(gossh.SIGKILL)
		_ = sess.Close()
		<-waitDone
		waitErr = execCtx.Err()
	}

	stdoutWriter.Flush()
	stderrWriter.Flush()

	exitCode := 0
	var retErr error
	if waitErr != nil {
		var exitErr *gossh.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitStatus()
		} else {
			exitCode = -1
			if execCtx.Err() == nil && isClosedTransportErr(waitErr) {
				m.evictStaleClient(hostID, client, "exec wait failed: "+waitErr.Error())
				retErr = fmt.Errorf("%w: exec command: %s", ErrConnectionLost, m.scrub(waitErr.Error()))
			} else if errors.Is(waitErr, context.DeadlineExceeded) || errors.Is(waitErr, context.Canceled) {
				retErr = fmt.Errorf("exec command: %w", waitErr)
			} else {
				retErr = fmt.Errorf("exec command: %s", m.scrub(waitErr.Error()))
			}
		}
	}

	metaOut := ""
	if metaBuf != nil {
		metaOut = metaBuf.String()
	}

	res := ExecResult{
		HostID:     hostID,
		Command:    m.scrub(cmd),
		ExitCode:   exitCode,
		Stdout:     m.scrub(stdoutBuf.String()),
		Stderr:     m.scrub(stderrBuf.String()),
		MetaOutput: metaOut,
		DurationMs: time.Since(start).Milliseconds(),
		Truncated:  stdoutBuf.Truncated() || stderrBuf.Truncated(),
	}

	if opts.Mutating && m.store != nil {
		_ = m.store.MarkHostMutated(context.Background(), hostID)
		m.emit("vps:updated", map[string]any{"hostId": hostID, "mutated": true})
	}

	level := "info"
	if exitCode != 0 || retErr != nil {
		level = "warn"
	}
	auditCmd := res.Command
	if len(auditCmd) > 512 {
		auditCmd = auditCmd[:512] + "...[truncated]"
	}
	m.logEvent(context.Background(), hostID, "agent_audit", level, "ssh.exec",
		fmt.Sprintf("Executed command on %s (exit=%d, mutating=%v): %s", hostID, exitCode, opts.Mutating, auditCmd), nil)

	return res, retErr
}
