package ssh_test

import (
	"context"
	"strings"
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
