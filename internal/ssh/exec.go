package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

type ExecOptions struct {
	Timeout        time.Duration
	MaxOutputBytes int
	Mutating       bool
}

type ExecResult struct {
	HostID     string `json:"hostId"`
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	DurationMs int64  `json:"durationMs"`
	Truncated  bool   `json:"truncated"`
}

type boundedBuffer struct {
	limit     int
	buf       bytes.Buffer
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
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

func (m *Manager) ExecCommand(ctx context.Context, hostID, command string, opts ExecOptions) (ExecResult, error) {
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

	sess, err := client.NewSession()
	if err != nil {
		// Stale pooled connection retry (1x)
		m.evictStaleClient(hostID, client, "ssh exec session init failed: "+err.Error())

		client, _, err = m.GetOrDialClient(execCtx, hostID)
		if err != nil {
			return ExecResult{}, err
		}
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
	sess.Stdout = io.Writer(stdoutBuf)
	sess.Stderr = io.Writer(stderrBuf)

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

	res := ExecResult{
		HostID:     hostID,
		Command:    m.scrub(cmd),
		ExitCode:   exitCode,
		Stdout:     m.scrub(stdoutBuf.buf.String()),
		Stderr:     m.scrub(stderrBuf.buf.String()),
		DurationMs: time.Since(start).Milliseconds(),
		Truncated:  stdoutBuf.truncated || stderrBuf.truncated,
	}

	if opts.Mutating && m.store != nil {
		_ = m.store.MarkHostMutated(context.Background(), hostID)
		m.emit("vps:updated", map[string]any{"hostId": hostID, "mutated": true})
	}

	level := "info"
	if exitCode != 0 || retErr != nil {
		level = "warn"
	}
	m.logEvent(context.Background(), hostID, "agent_audit", level, "ssh.exec",
		fmt.Sprintf("Executed command on %s (exit=%d, mutating=%v): %s", hostID, exitCode, opts.Mutating, res.Command), nil)

	return res, retErr
}
