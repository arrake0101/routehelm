package ssh_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"routehelm/internal/ssh"
	"routehelm/internal/testfixtures/sshserver"
)

func TestExecCommandAlongsidePTYZeroWriteAndScrub(t *testing.T) {
	srv, st, v, mgr := setupSSHTestEnv(t)
	ctx := context.Background()

	// Open an interactive PTY session on jp-tokyo-01 first
	ptySess, err := mgr.OpenOrAttachPTY(ctx, "jp-tokyo-01", 80, 24)
	if err != nil {
		t.Fatalf("OpenOrAttachPTY: %v", err)
	}
	waitForScrollback(t, mgr, ptySess.SessionID, "jp-tokyo-01")

	// Read-only ExecCommand should reuse pooled client without breaking PTY and leave ZeroWrite=true
	res, err := mgr.ExecCommand(ctx, "jp-tokyo-01", "sing-box check -c /etc/sing-box/config.json", ssh.ExecOptions{
		Timeout:  5 * time.Second,
		Mutating: false,
	})
	if err != nil {
		t.Fatalf("ExecCommand sing-box check: %v", err)
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "sing-box check passed") {
		t.Fatalf("unexpected sing-box check result: %+v", res)
	}
	mutated, err := st.HasHostMutated(ctx, "jp-tokyo-01")
	if err != nil || mutated {
		t.Fatalf("expected zero-write after non-mutating exec, mutated=%v err=%v", mutated, err)
	}

	// Secret in command/stdout must be scrubbed
	hRec, err := st.GetHost(ctx, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	_, _, _ = v.Resolve(ctx, hRec.CredRef)

	jRes, err := mgr.ExecCommand(ctx, "jp-tokyo-01", "echo sk-test-secret-TOKEN12345 "+sshserver.DefaultTestPassword, ssh.ExecOptions{})
	if err != nil {
		t.Fatalf("ExecCommand scrub: %v", err)
	}
	if strings.Contains(jRes.Stdout, "sk-test-secret-TOKEN12345") ||
		strings.Contains(jRes.Stdout, sshserver.DefaultTestPassword) ||
		strings.Contains(jRes.Command, sshserver.DefaultTestPassword) {
		t.Fatalf("secret leaked in ExecCommand result: %+v", jRes)
	}

	// Verify PTY session is still alive and unaffected
	if err := mgr.SendInput(ptySess.SessionID, "pwd\n"); err != nil {
		t.Fatalf("SendInput after ExecCommand: %v", err)
	}
	waitForScrollback(t, mgr, ptySess.SessionID, "/root")

	// Non-zero exit code returns ExitCode without Go error
	srv.SetServiceActionFault("jp-tokyo-01", true, false)
	failRes, err := mgr.ExecCommand(ctx, "jp-tokyo-01", "systemctl restart sing-box", ssh.ExecOptions{Mutating: true})
	if err != nil {
		t.Fatalf("expected non-zero exit without transport err, got %v", err)
	}
	if failRes.ExitCode == 0 || !strings.Contains(failRes.Stderr, "failed") {
		t.Fatalf("expected non-zero exit code & stderr for faulted service, got %+v", failRes)
	}
	mutatedAfter, _ := st.HasHostMutated(ctx, "jp-tokyo-01")
	if !mutatedAfter {
		t.Fatalf("expected Mutating=true to mark host mutated")
	}

	// Output truncation check
	truncRes, err := mgr.ExecCommand(ctx, "jp-tokyo-01", "sing-box check -c /etc/sing-box/config.json", ssh.ExecOptions{MaxOutputBytes: 8})
	if err != nil {
		t.Fatalf("ExecCommand truncated: %v", err)
	}
	if !truncRes.Truncated || len(truncRes.Stdout) > 8 {
		t.Fatalf("expected truncated <= 8 bytes, got %+v", truncRes)
	}
}

func TestExecStreamStdinAndSuppressFromMarkerZeroLeak(t *testing.T) {
	_, st, _, mgr := setupSSHTestEnv(t)
	ctx := context.Background()

	marker := "__RH_META_BEGIN_aabbccddeeff00112233445566778899"
	secretB64 := "c3VwZXItc2VjcmV0LWZsb3ctdG9rZW4="
	stdinPayload := "visible line 1\nvisible line 2\n" + marker + "\n__RH_SEC_B64:" + secretB64 + "\n__RH_EXIT:0\n"

	var mu sync.Mutex
	var chunks strings.Builder
	res, err := mgr.ExecStream(ctx, "jp-tokyo-01", "sh -s", ssh.ExecOptions{
		Timeout:            5 * time.Second,
		Mutating:           false,
		Stdin:              strings.NewReader(stdinPayload),
		SuppressFromMarker: marker,
	}, func(stream, chunk string) {
		mu.Lock()
		if stream == "stdout" {
			chunks.WriteString(chunk)
		}
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("ExecStream sh -s: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %d", res.ExitCode)
	}
	if res.Command != "sh -s" {
		t.Fatalf("expected clean command 'sh -s', got %q", res.Command)
	}
	if res.Stdout != "visible line 1\nvisible line 2\n" {
		t.Fatalf("unexpected stdout: %q", res.Stdout)
	}
	if chunks.String() != "visible line 1\nvisible line 2\n" {
		t.Fatalf("unexpected streamed chunks: %q", chunks.String())
	}
	if strings.Contains(res.Stdout, marker) || strings.Contains(res.Stdout, secretB64) ||
		strings.Contains(chunks.String(), marker) || strings.Contains(chunks.String(), secretB64) {
		t.Fatalf("suppressed trailer leaked into stdout/chunks")
	}
	if !strings.Contains(res.MetaOutput, "__RH_SEC_B64:"+secretB64) {
		t.Fatalf("expected MetaOutput to capture suppressed trailer, got %q", res.MetaOutput)
	}

	// ExecResult JSON marshaling MUST omit MetaOutput (`json:"-"`)
	encoded, jerr := json.Marshal(res)
	if jerr != nil {
		t.Fatalf("json.Marshal(ExecResult): %v", jerr)
	}
	if strings.Contains(string(encoded), secretB64) || strings.Contains(string(encoded), marker) {
		t.Fatalf("MetaOutput leaked into ExecResult JSON: %s", string(encoded))
	}

	// RemoveTempPath refuses paths outside /tmp/rh- and does NOT mark host mutated
	if rerr := mgr.RemoveTempPath(ctx, "jp-tokyo-01", "/etc/passwd"); rerr == nil {
		t.Fatalf("expected RemoveTempPath to reject path outside /tmp/rh-")
	}
	if rerr := mgr.RemoveTempPath(ctx, "jp-tokyo-01", "/tmp/rh-run-test/01-step"); rerr != nil {
		t.Fatalf("RemoveTempPath valid temp dir: %v", rerr)
	}
	mutated, merr := st.HasHostMutated(ctx, "jp-tokyo-01")
	if merr != nil || mutated {
		t.Fatalf("expected RemoveTempPath to leave host non-mutated, mutated=%v err=%v", mutated, merr)
	}
}
