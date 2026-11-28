package sshserver

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

type ptyState struct {
	mu       sync.Mutex
	cwd      string
	env      map[string]string
	cols     int
	rows     int
	echo     bool
	cancelCh chan struct{}
}

func (s *Server) handleSessionChannel(rt *profileRuntime, ch gossh.Channel, reqs <-chan *gossh.Request) {
	home := "/root"
	if rt.profile.Username != "root" {
		home = "/home/" + rt.profile.Username
	}
	st := &ptyState{
		cwd:  home,
		cols: 80,
		rows: 24,
		echo: true,
		env: map[string]string{
			"USER": rt.profile.Username,
			"HOME": home,
			"TERM": "xterm-256color",
		},
	}

	var (
		hasPTY     bool
		wg         sync.WaitGroup
		cancelOnce sync.Once
		execCancel = make(chan struct{})
	)
	cancelExec := func() {
		cancelOnce.Do(func() { close(execCancel) })
	}
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			hasPTY = true
			if cols, rows, ok := parsePtyReqDims(req.Payload); ok {
				st.mu.Lock()
				st.cols = cols
				st.rows = rows
				st.mu.Unlock()
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "window-change":
			if cols, rows, ok := parseWindowChangeDims(req.Payload); ok {
				st.mu.Lock()
				st.cols = cols
				st.rows = rows
				st.mu.Unlock()
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "env":
			if k, v, ok := parseEnvReq(req.Payload); ok {
				st.mu.Lock()
				st.env[k] = v
				st.mu.Unlock()
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "signal":
			cancelExec()
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "shell":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer ch.Close()
				runShellLoop(rt, st, ch, hasPTY)
			}()
		case "exec":
			cmd := parseStringPayload(req.Payload)
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer ch.Close()
				code := s.handleExec(rt, cmd, ch, execCancel)
				sendExitStatus(ch, code)
			}()
		case "subsystem":
			sub := parseStringPayload(req.Payload)
			if sub == "sftp" {
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer ch.Close()
					serveJailedSFTP(rt, ch)
				}()
			} else if req.WantReply {
				_ = req.Reply(false, nil)
			}
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
	cancelExec()
	wg.Wait()
}

type syncChannel struct {
	gossh.Channel
	writeMu sync.Mutex
}

func (s *syncChannel) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.Channel.Write(p)
}

func runShellLoop(rt *profileRuntime, st *ptyState, rawCh gossh.Channel, hasPTY bool) {
	ch := &syncChannel{Channel: rawCh}
	writePrompt := func() {
		st.mu.Lock()
		cwd := st.cwd
		st.mu.Unlock()
		_, _ = fmt.Fprintf(ch, "%s@%s:%s# ", rt.profile.Username, rt.profile.HostID, cwd)
	}

	_, _ = fmt.Fprintf(ch, "Welcome to %s (%s)\r\n", rt.profile.Name, rt.profile.OS)
	writePrompt()

	cmdCh := make(chan string, 16)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		for cmdLine := range cmdCh {
			if cmdLine == "__EXIT__" {
				sendExitStatus(ch, 0)
				_ = ch.Close()
				return
			}
			if cmdLine != "" {
				execShellLine(rt, st, ch, cmdLine)
			}
			writePrompt()
		}
	}()

	var lineBuf []byte
	buf := make([]byte, 256)
	for {
		n, err := ch.Read(buf)
		if n > 0 {
			for _, b := range buf[:n] {
				switch b {
				case 0x03: // Ctrl+C
					st.mu.Lock()
					cancel := st.cancelCh
					st.cancelCh = nil
					st.mu.Unlock()
					lineBuf = lineBuf[:0]
					if cancel != nil {
						close(cancel)
						_, _ = io.WriteString(ch, "^C\r\n")
					} else {
						_, _ = io.WriteString(ch, "^C\r\n")
						writePrompt()
					}
				case '\r', '\n':
					if b == '\n' && len(lineBuf) == 0 {
						continue
					}
					cmdLine := strings.TrimSpace(string(lineBuf))
					lineBuf = lineBuf[:0]
					if hasPTY {
						_, _ = io.WriteString(ch, "\r\n")
					}
					if cmdLine == "exit" || cmdLine == "logout" {
						cmdCh <- "__EXIT__"
						<-doneCh
						return
					}
					cmdCh <- cmdLine
				case 0x7f, '\b':
					if len(lineBuf) > 0 {
						lineBuf = lineBuf[:len(lineBuf)-1]
						if hasPTY {
							_, _ = io.WriteString(ch, "\b \b")
						}
					}
				default:
					if b >= 0x20 || b == '\t' {
						lineBuf = append(lineBuf, b)
						if hasPTY && st.echo {
							_, _ = ch.Write([]byte{b})
						}
					}
				}
			}
		}
		if err != nil {
			close(cmdCh)
			<-doneCh
			return
		}
	}
}

func execShellLine(rt *profileRuntime, st *ptyState, ch gossh.Channel, line string) {
	parts := splitShellAndOrSemi(line)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !execSingleShellCmd(rt, st, ch, part) {
			return
		}
	}
}

func splitShellAndOrSemi(line string) []string {
	line = strings.ReplaceAll(line, "&&", ";")
	return strings.Split(line, ";")
}

func execSingleShellCmd(rt *profileRuntime, st *ptyState, ch gossh.Channel, cmd string) bool {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return true
	}
	verb := fields[0]

	switch verb {
	case "pwd":
		st.mu.Lock()
		cwd := st.cwd
		st.mu.Unlock()
		_, _ = fmt.Fprintf(ch, "%s\r\n", cwd)
		return true

	case "cd":
		target := "/root"
		if len(fields) > 1 {
			target = fields[1]
		}
		st.mu.Lock()
		next := target
		if !strings.HasPrefix(next, "/") {
			next = path.Join(st.cwd, next)
		}
		next = path.Clean(next)
		st.cwd = next
		st.mu.Unlock()
		return true

	case "export":
		for _, arg := range fields[1:] {
			if eq := strings.IndexByte(arg, '='); eq > 0 {
				k := arg[:eq]
				v := strings.Trim(arg[eq+1:], `"'`)
				st.mu.Lock()
				st.env[k] = v
				st.mu.Unlock()
			}
		}
		return true

	case "echo":
		rest := strings.TrimSpace(strings.TrimPrefix(cmd, "echo"))
		st.mu.Lock()
		for k, v := range st.env {
			rest = strings.ReplaceAll(rest, "$"+k, v)
		}
		st.mu.Unlock()
		rest = strings.Trim(rest, `"'`)
		_, _ = fmt.Fprintf(ch, "%s\r\n", rest)
		return true

	case "whoami":
		_, _ = fmt.Fprintf(ch, "%s\r\n", rt.profile.Username)
		return true

	case "uname":
		if len(fields) > 1 && fields[1] == "-r" {
			_, _ = fmt.Fprintf(ch, "%s\r\n", rt.profile.Kernel)
		} else {
			_, _ = fmt.Fprintf(ch, "Linux %s %s %s\r\n", rt.profile.HostID, rt.profile.Kernel, rt.profile.Arch)
		}
		return true

	case "stty":
		st.mu.Lock()
		rows, cols := st.rows, st.cols
		st.mu.Unlock()
		_, _ = fmt.Fprintf(ch, "%d %d\r\n", rows, cols)
		return true

	case "ss":
		_, _ = io.WriteString(ch, "Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port\r\n")
		_, _ = io.WriteString(ch, "tcp   LISTEN 0      128    0.0.0.0:443        0.0.0.0:*\r\n")
		_, _ = io.WriteString(ch, "tcp   LISTEN 0      128    127.0.0.1:22       0.0.0.0:*\r\n")
		return true

	case "df":
		_, _ = fmt.Fprintf(ch, "Filesystem      Size  Used Avail Use%% Mounted on\r\n/dev/vda1       %.0fG  %.1fG  %.1fG  16%% /\r\n",
			rt.profile.DiskTotalGB, rt.profile.DiskUsedGB, rt.profile.DiskTotalGB-rt.profile.DiskUsedGB)
		return true

	case "journalctl":
		if rt.journalErrors.Load() {
			_, _ = io.WriteString(ch, "ERROR[0194] inbound/vless: TLS handshake timeout from 198.51.100.7\r\n")
			_, _ = io.WriteString(ch, "ERROR[0195] outbound/direct: TLS handshake timeout token=sk-test-secret-TOKEN12345\r\n")
			_, _ = io.WriteString(ch, "ERROR[0196] probe/komari: TLS handshake timeout KomariToken=km_live_998877\r\n")
		} else {
			_, _ = io.WriteString(ch, "INFO[0001] sing-box started cleanly\r\n")
		}
		return true

	case "cat":
		if len(fields) > 1 {
			st.mu.Lock()
			cwd := st.cwd
			st.mu.Unlock()
			p := fields[1]
			if !strings.HasPrefix(p, "/") {
				p = path.Join(cwd, p)
			}
			p = path.Clean(p)
			diskPath := filepath.Join(rt.fsRoot, filepath.FromSlash(strings.TrimPrefix(p, "/")))
			data, err := os.ReadFile(diskPath)
			if err != nil {
				_, _ = fmt.Fprintf(ch, "cat: %s: %v\r\n", p, err)
				return false
			}
			_, _ = fmt.Fprintf(ch, "%s\r\n", strings.ReplaceAll(string(data), "\n", "\r\n"))
		}
		return true

	case "stream", "tail", "yes":
		cancel := make(chan struct{})
		st.mu.Lock()
		st.cancelCh = cancel
		st.mu.Unlock()
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; i < 200; i++ {
			select {
			case <-cancel:
				return false
			case <-ticker.C:
				_, _ = fmt.Fprintf(ch, "streaming tick %d\r\n", i)
			}
		}
		return true

	default:
		_, _ = fmt.Fprintf(ch, "executed: %s\r\n", cmd)
		return true
	}
}

func parseStringPayload(payload []byte) string {
	if len(payload) < 4 {
		return ""
	}
	l := binary.BigEndian.Uint32(payload[:4])
	if int(4+l) > len(payload) {
		return ""
	}
	return string(payload[4 : 4+l])
}

func parsePtyReqDims(payload []byte) (cols, rows int, ok bool) {
	if len(payload) < 4 {
		return 0, 0, false
	}
	termLen := int(binary.BigEndian.Uint32(payload[:4]))
	off := 4 + termLen
	if len(payload) < off+8 {
		return 0, 0, false
	}
	cols = int(binary.BigEndian.Uint32(payload[off : off+4]))
	rows = int(binary.BigEndian.Uint32(payload[off+4 : off+8]))
	return cols, rows, cols > 0 && rows > 0
}

func parseWindowChangeDims(payload []byte) (cols, rows int, ok bool) {
	if len(payload) < 8 {
		return 0, 0, false
	}
	cols = int(binary.BigEndian.Uint32(payload[0:4]))
	rows = int(binary.BigEndian.Uint32(payload[4:8]))
	return cols, rows, cols > 0 && rows > 0
}

func parseEnvReq(payload []byte) (k, v string, ok bool) {
	if len(payload) < 4 {
		return "", "", false
	}
	kl := int(binary.BigEndian.Uint32(payload[:4]))
	if len(payload) < 4+kl+4 {
		return "", "", false
	}
	k = string(payload[4 : 4+kl])
	vl := int(binary.BigEndian.Uint32(payload[4+kl : 8+kl]))
	if len(payload) < 8+kl+vl {
		return "", "", false
	}
	v = string(payload[8+kl : 8+kl+vl])
	return k, v, true
}

func sendExitStatus(ch gossh.Channel, code uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], code)
	_, _ = ch.SendRequest("exit-status", false, b[:])
}
