package blocks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ============================================================
// 6. local.exec — Sandboxed Local Command Runner (Mandatory Security Boundary)
// ============================================================

var localExecAllowedBins = map[string]bool{
	"curl":       true,
	"ping":       true,
	"dig":        true,
	"nslookup":   true,
	"traceroute": true,
	"tracert":    true,
	"mtr":        true,
	"ss":         true,
	"netstat":    true,
	"ip":         true,
	"ifconfig":   true,
	"hostname":   true,
	"whoami":     true,
	"uname":      true,
	"date":       true,
	"echo":       true,
	"iperf3":     true,
	"sing-box":   true,
	"xray":       true,
	"wg":         true,
	"tailscale":  true,
	"speedtest":  true,
	"hy2":        true,
	"hysteria":   true,
	"go":         false, // explicitly disallowed
}

var localExecReadOnlyBins = map[string]bool{
	"curl":       true,
	"ping":       true,
	"dig":        true,
	"nslookup":   true,
	"traceroute": true,
	"tracert":    true,
	"mtr":        true,
	"ss":         true,
	"netstat":    true,
	"hostname":   true,
	"uname":      true,
	"date":       true,
	"echo":       true,
}

var localExecShellMetaTokens = []string{";", "&&", "||", "|", "`", "$(", ">", "<", "\n", "\r"}

// ParseAndValidateLocalCommand splits a local.exec command without invoking any shell,
// enforces strict shell-metacharacter rejection and explicit binary allowlist, and reports
// whether it qualifies as a strictly read-only probe.
func ParseAndValidateLocalCommand(raw string) (bin string, args []string, isReadOnlySafe bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil, false, errors.New("local.exec: command cannot be empty")
	}
	for _, meta := range localExecShellMetaTokens {
		if strings.Contains(trimmed, meta) {
			return "", nil, false, fmt.Errorf("local.exec: shell metacharacter %q is forbidden", meta)
		}
	}
	tokens, err := tokenizeCommandArgs(trimmed)
	if err != nil {
		return "", nil, false, err
	}
	if len(tokens) == 0 {
		return "", nil, false, errors.New("local.exec: command cannot be empty")
	}
	rawBin := tokens[0]
	if strings.ContainsAny(rawBin, `/\:`) {
		return "", nil, false, fmt.Errorf("local.exec: explicit executable path %q is forbidden; use bare allowlisted binary name", rawBin)
	}
	base := strings.ToLower(strings.TrimSuffix(rawBin, ".exe"))
	if !localExecAllowedBins[base] {
		return "", nil, false, fmt.Errorf("local.exec: binary %q is not in the sandbox allowlist", rawBin)
	}

	args = tokens[1:]
	isReadOnlySafe = localExecReadOnlyBins[base]
	if base == "curl" && isReadOnlySafe {
		for i, a := range args {
			al := strings.ToLower(a)
			// Disallow @file reads anywhere and non-HTTP(S) schemes (e.g. file://, dict://, gopher://, ftp://)
			if strings.HasPrefix(a, "@") {
				isReadOnlySafe = false
				break
			}
			if idx := strings.Index(al, "://"); idx > 0 {
				scheme := al[:idx]
				if scheme != "http" && scheme != "https" {
					isReadOnlySafe = false
					break
				}
			}
			if a == "-w" || al == "--write-out" {
				if i+1 < len(args) && strings.HasPrefix(strings.TrimSpace(args[i+1]), "@") {
					isReadOnlySafe = false
					break
				}
			}
			if strings.HasPrefix(al, "--write-out=@") || strings.HasPrefix(a, "-w@") {
				isReadOnlySafe = false
				break
			}
			if a == "-o" || al == "--output" {
				// Allow writing strictly to /dev/null or NUL for timing probes
				if i+1 < len(args) {
					next := strings.ToLower(strings.TrimSpace(args[i+1]))
					if next == "/dev/null" || next == "nul" {
						continue
					}
				}
				isReadOnlySafe = false
				break
			}
			if strings.HasPrefix(al, "--output=") {
				val := strings.TrimSpace(strings.TrimPrefix(al, "--output="))
				if val == "/dev/null" || val == "nul" {
					continue
				}
				isReadOnlySafe = false
				break
			}
			if strings.HasPrefix(a, "-o") && len(a) > 2 {
				val := strings.ToLower(strings.TrimSpace(a[2:]))
				if val == "/dev/null" || val == "nul" {
					continue
				}
				isReadOnlySafe = false
				break
			}
			if a == "-O" || al == "--remote-name" || al == "--remote-name-all" ||
				al == "--output-dir" || strings.HasPrefix(al, "--output-dir=") ||
				al == "--json" || strings.HasPrefix(al, "--json=") ||
				al == "--next" || al == "--netrc" || al == "--netrc-file" || strings.HasPrefix(al, "--netrc-file=") ||
				al == "--trace" || strings.HasPrefix(al, "--trace=") || al == "--trace-ascii" || strings.HasPrefix(al, "--trace-ascii=") ||
				al == "--url-query" || strings.HasPrefix(al, "--url-query=") ||
				a == "-b" || strings.HasPrefix(a, "-b") || al == "--cookie" || strings.HasPrefix(al, "--cookie=") ||
				a == "-T" || strings.HasPrefix(a, "-T") || al == "--upload-file" || strings.HasPrefix(al, "--upload-file=") ||
				a == "-d" || strings.HasPrefix(a, "-d") || al == "--data" || strings.HasPrefix(al, "--data") ||
				a == "-F" || strings.HasPrefix(a, "-F") || al == "--form" || strings.HasPrefix(al, "--form") ||
				a == "-D" || strings.HasPrefix(a, "-D") || al == "--dump-header" || strings.HasPrefix(al, "--dump-header=") ||
				a == "-c" || strings.HasPrefix(a, "-c") || al == "--cookie-jar" || strings.HasPrefix(al, "--cookie-jar=") ||
				a == "-K" || strings.HasPrefix(a, "-K") || al == "--config" || strings.HasPrefix(al, "--config=") ||
				strings.HasPrefix(al, "--upload") {
				isReadOnlySafe = false
				break
			}
			if a == "-X" || al == "--request" {
				if i+1 >= len(args) {
					isReadOnlySafe = false
					break
				}
				m := strings.ToUpper(strings.TrimSpace(args[i+1]))
				if m != "GET" && m != "HEAD" {
					isReadOnlySafe = false
					break
				}
			} else if strings.HasPrefix(a, "-X") && len(a) > 2 {
				m := strings.ToUpper(strings.TrimSpace(a[2:]))
				if m != "GET" && m != "HEAD" {
					isReadOnlySafe = false
					break
				}
			} else if strings.HasPrefix(al, "--request=") {
				m := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(al, "--request=")))
				if m != "GET" && m != "HEAD" {
					isReadOnlySafe = false
					break
				}
			} else if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && len(a) > 2 {
				// Bundled short options (e.g. -sO, -so, -sd, -sK, -sT, -sF, -sD, -sc, -sb, -sX)
				if strings.ContainsAny(a[1:], "oOTdFDcKbX") {
					isReadOnlySafe = false
					break
				}
			}
		}
	}
	return rawBin, args, isReadOnlySafe, nil
}

// LocalExecRequiresApproval returns true unless the node explicitly opted into readOnlyProbe
// with requiresApproval=false AND the command passes strict read-only probe verification.
func LocalExecRequiresApproval(params map[string]any) bool {
	if boolParam(params, "requiresApproval", true) {
		return true
	}
	if !boolParam(params, "readOnlyProbe", false) {
		return true
	}
	cmd := strings.TrimSpace(strParam(params, "command", ""))
	if cmd == "" || strings.Contains(cmd, "{{") {
		return true
	}
	_, _, roSafe, err := ParseAndValidateLocalCommand(cmd)
	return err != nil || !roSafe
}

func tokenizeCommandArgs(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote rune
	inToken := false
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			if r == '\\' && quote == '"' && i+1 < len(runes) {
				i++
				cur.WriteRune(runes[i])
				continue
			}
			cur.WriteRune(r)
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			inToken = true
			continue
		}
		if unicode.IsSpace(r) {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteRune(r)
		inToken = true
	}
	if quote != 0 {
		return nil, errors.New("local.exec: unterminated quote in command")
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}

type limitedBuffer struct {
	buf       bytes.Buffer
	maxBytes  int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.maxBytes <= 0 {
		l.maxBytes = 256 * 1024
	}
	rem := l.maxBytes - l.buf.Len()
	if rem <= 0 {
		l.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		_, _ = l.buf.Write(p[:rem])
		l.truncated = true
		return len(p), nil
	}
	return l.buf.Write(p)
}

type localExecBlock struct{}

func (localExecBlock) Meta() BlockMeta {
	defCfg := map[string]any{
		"command":          `curl -sS -o /dev/null -w "%{time_total}" https://example.com`,
		"workingDir":       "",
		"timeoutSec":       45,
		"requiresApproval": true,
		"readOnlyProbe":    false,
	}
	return BlockMeta{
		Type:          "local.exec",
		Code:          "LOC-EXEC",
		Category:      "local",
		Target:        "local",
		RiskBadge:     "local-exec",
		TitleZH:       "本机受控执行",
		TitleEN:       "Local Sandboxed Command",
		SummaryZH:     "在本机沙箱边界内执行测速或探测命令，默认强制人工确认",
		SummaryEN:     "Run local probe/speedtest command inside safety boundary with approval gate",
		Ports:         []string{"out", "error"},
		ZeroWrite:     true,
		DefaultConfig: defCfg,
		DefaultParams: defCfg,
	}
}

func (localExecBlock) Validate(params map[string]any) error {
	cmd := strings.TrimSpace(strParam(params, "command", ""))
	if cmd == "" {
		return errors.New("local.exec: command cannot be empty")
	}
	if !strings.Contains(cmd, "{{") {
		if _, _, _, err := ParseAndValidateLocalCommand(cmd); err != nil {
			return err
		}
	}
	if wd := strings.TrimSpace(strParam(params, "workingDir", "")); wd != "" && strings.Contains(wd, "..") {
		return fmt.Errorf("local.exec: workingDir %q must not contain traversal", wd)
	}
	return nil
}

func (localExecBlock) Execute(ctx context.Context, ec ExecContext, deps RuntimeDeps) (StepOutput, error) {
	params, err := resolveParams(ec, deps)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}
	cmdStr := strings.TrimSpace(strParam(params, "command", ""))
	if strings.TrimSpace(ec.EditedCommand) != "" {
		cmdStr = strings.TrimSpace(ec.EditedCommand)
	}
	bin, args, roSafe, err := ParseAndValidateLocalCommand(cmdStr)
	if err != nil {
		return StepOutput{Status: "error", OutPort: "error", Error: scrub(deps, err.Error()), ZeroWrite: true}, nil
	}

	// Built-in pure-Go cross-platform echo so Windows & Linux tests/probes never need cmd.exe!
	if strings.EqualFold(strings.TrimSuffix(bin, ".exe"), "echo") {
		stdout := scrub(deps, strings.Join(args, " ")+"\n")
		if deps != nil {
			deps.Emit("workflow:step_log", map[string]any{
				"runId":  ec.RunID,
				"nodeId": ec.NodeID,
				"stream": "stdout",
				"chunk":  stdout,
				"ts":     time.Now().UTC().Format(time.RFC3339Nano),
			})
		}
		return StepOutput{
			Status:    "pass",
			OutPort:   "out",
			Output:    map[string]any{"stdout": stdout, "stderr": "", "exitCode": 0, "command": scrub(deps, cmdStr)},
			Logs:      scrub(deps, fmt.Sprintf("local.exec (builtin echo) exit=0\n%s", strings.TrimSpace(stdout))),
			ZeroWrite: true,
		}, nil
	}

	// On Windows map /dev/null to NUL for curl probes automatically.
	if runtime.GOOS == "windows" && strings.EqualFold(strings.TrimSuffix(bin, ".exe"), "curl") {
		for i, a := range args {
			if a == "/dev/null" {
				args[i] = "NUL"
			}
		}
	}

	timeoutSec := intParam(params, "timeoutSec", 45)
	if timeoutSec <= 0 {
		timeoutSec = 45
	}
	if timeoutSec > 300 {
		timeoutSec = 300
	}
	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(execCtx, bin, args...)
	if wd := strings.TrimSpace(strParam(params, "workingDir", "")); wd != "" {
		cleanWD := filepath.Clean(wd)
		if info, serr := os.Stat(cleanWD); serr != nil || !info.IsDir() {
			return StepOutput{Status: "error", OutPort: "error", Error: fmt.Sprintf("local.exec: invalid workingDir %q", wd), ZeroWrite: true}, nil
		}
		cmd.Dir = cleanWD
	}

	stdoutBuf := &limitedBuffer{maxBytes: 256 * 1024}
	stderrBuf := &limitedBuffer{maxBytes: 256 * 1024}
	stdoutPipe, errOut := cmd.StdoutPipe()
	stderrPipe, errErr := cmd.StderrPipe()
	if errOut != nil || errErr != nil {
		cmd.Stdout = stdoutBuf
		cmd.Stderr = stderrBuf
	}

	var runErr error
	if errOut == nil && errErr == nil {
		if startErr := cmd.Start(); startErr != nil {
			runErr = startErr
		} else {
			var wg sync.WaitGroup
			pump := func(r io.Reader, buf *limitedBuffer, streamName string) {
				defer wg.Done()
				var (
					pending      bytes.Buffer
					inPEM        bool
					pemTruncated bool
					pemBuffer    bytes.Buffer
					readBuf      = make([]byte, 4096)
				)
				emit := func(chunk string) {
					if chunk == "" || deps == nil {
						return
					}
					deps.Emit("workflow:step_log", map[string]any{
						"runId":  ec.RunID,
						"nodeId": ec.NodeID,
						"stream": streamName,
						"chunk":  scrub(deps, chunk),
						"ts":     time.Now().UTC().Format(time.RFC3339Nano),
					})
				}
				for {
					n, rerr := r.Read(readBuf)
					if n > 0 {
						p := readBuf[:n]
						_, _ = buf.Write(p)
						pending.Write(p)
						for {
							data := pending.Bytes()
							idx := bytes.IndexByte(data, '\n')
							if idx < 0 {
								if inPEM && pending.Len() >= 16384 {
									pending.Reset()
									if !pemTruncated {
										emit("[REDACTED_SECRET]\n")
										pemTruncated = true
									}
									pemBuffer.Reset()
								} else if !inPEM && pending.Len() >= 2048 {
									chunk := pending.String()
									pending.Reset()
									if strings.Contains(chunk, "-----BEGIN ") {
										inPEM = true
										pemTruncated = false
										pemBuffer.Reset()
										pemBuffer.WriteString(chunk)
									} else {
										emit(chunk)
									}
								}
								break
							}
							line := string(data[:idx+1])
							pending.Next(idx + 1)
							if !inPEM && strings.Contains(line, "-----BEGIN ") {
								inPEM = true
								pemTruncated = false
								pemBuffer.Reset()
								pemBuffer.WriteString(line)
								continue
							}
							if inPEM {
								if strings.Contains(line, "-----END ") {
									if !pemTruncated {
										pemBuffer.WriteString(line)
										emit(pemBuffer.String())
									}
									pemBuffer.Reset()
									inPEM = false
									pemTruncated = false
								} else if !pemTruncated {
									pemBuffer.WriteString(line)
									if pemBuffer.Len() >= 16384 {
										emit("[REDACTED_SECRET]\n")
										pemBuffer.Reset()
										pemTruncated = true
									}
								}
								continue
							}
							emit(line)
						}
					}
					if rerr != nil {
						if inPEM {
							if !pemTruncated {
								if pending.Len() > 0 {
									pemBuffer.Write(pending.Bytes())
								}
								if pemBuffer.Len() > 0 {
									emit(pemBuffer.String())
								}
							}
						} else if pending.Len() > 0 {
							emit(pending.String())
						}
						return
					}
				}
			}
			wg.Add(2)
			go pump(stdoutPipe, stdoutBuf, "stdout")
			go pump(stderrPipe, stderrBuf, "stderr")
			wg.Wait()
			runErr = cmd.Wait()
		}
	} else {
		runErr = cmd.Run()
	}
	exitCode := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
	}

	stdout := scrub(deps, stdoutBuf.buf.String())
	stderr := scrub(deps, stderrBuf.buf.String())
	out := map[string]any{
		"stdout":    stdout,
		"stderr":    stderr,
		"exitCode":  exitCode,
		"command":   scrub(deps, cmdStr),
		"truncated": stdoutBuf.truncated || stderrBuf.truncated,
	}
	logs := scrub(deps, fmt.Sprintf("local.exec bin=%s exit=%d\n%s", bin, exitCode, strings.TrimSpace(stdout+"\n"+stderr)))
	if runErr != nil || exitCode != 0 {
		errText := stderr
		if strings.TrimSpace(errText) == "" && runErr != nil {
			errText = runErr.Error()
		}
		return StepOutput{
			Status:    "error",
			OutPort:   "error",
			Output:    out,
			Logs:      logs,
			Error:     scrub(deps, errText),
			ZeroWrite: roSafe,
		}, nil
	}
	return StepOutput{
		Status:    "pass",
		OutPort:   "out",
		Output:    out,
		Logs:      logs,
		ZeroWrite: roSafe,
	}, nil
}
