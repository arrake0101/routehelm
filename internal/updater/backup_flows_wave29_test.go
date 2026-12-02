package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotAndRollbackFlowsTarGzAtomic(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// Seed a Flow v2 bundle under <DataDir>/flows/
	flowDir := filepath.Join(env.paths.FlowsDir, "vps-proxy-suite")
	scriptsDir := filepath.Join(flowDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o700); err != nil {
		t.Fatalf("mkdir scripts: %v", err)
	}
	origFlowYAML := "apiVersion: routehelm/flow/v2\nslug: vps-proxy-suite\nname: VPS Proxy Suite\n"
	origScript := "#!/usr/bin/env bash\nset -euo pipefail\necho ok\n"
	if err := os.WriteFile(filepath.Join(flowDir, "flow.yaml"), []byte(origFlowYAML), 0o600); err != nil {
		t.Fatalf("write flow.yaml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(scriptsDir, "install.sh"), []byte(origScript), 0o600); err != nil {
		t.Fatalf("write install.sh: %v", err)
	}

	snap, err := env.mgr.CreateSnapshot(ctx, "2.0.0", "wave29-flows-test")
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	if snap.FlowsSHA256 == "" {
		t.Fatalf("expected non-empty FlowsSHA256 in snapshot: %+v", snap)
	}
	tarPath := filepath.Join(snap.Dir, "flows.tar.gz")
	if _, err := os.Stat(tarPath); err != nil {
		t.Fatalf("expected flows.tar.gz in snapshot dir: %v", err)
	}

	// Mutate live flows directory: overwrite flow.yaml, delete install.sh, add rogue file
	if err := os.WriteFile(filepath.Join(flowDir, "flow.yaml"), []byte("corrupted\n"), 0o600); err != nil {
		t.Fatalf("corrupt flow.yaml: %v", err)
	}
	if err := os.Remove(filepath.Join(scriptsDir, "install.sh")); err != nil {
		t.Fatalf("remove install.sh: %v", err)
	}
	rogueFile := filepath.Join(env.paths.FlowsDir, "rogue-flow", "flow.yaml")
	if err := os.MkdirAll(filepath.Dir(rogueFile), 0o700); err != nil {
		t.Fatalf("mkdir rogue-flow: %v", err)
	}
	if err := os.WriteFile(rogueFile, []byte("rogue\n"), 0o600); err != nil {
		t.Fatalf("write rogue: %v", err)
	}

	// Rollback MUST restore original flows atomically and remove rogue additions
	if _, err := env.mgr.RollbackSnapshot(ctx, snap.ID); err != nil {
		t.Fatalf("RollbackSnapshot: %v", err)
	}
	gotYAML, err := os.ReadFile(filepath.Join(flowDir, "flow.yaml"))
	if err != nil || string(gotYAML) != origFlowYAML {
		t.Fatalf("restored flow.yaml mismatch: %q err=%v", string(gotYAML), err)
	}
	gotScript, err := os.ReadFile(filepath.Join(scriptsDir, "install.sh"))
	if err != nil || string(gotScript) != origScript {
		t.Fatalf("restored install.sh mismatch: %q err=%v", string(gotScript), err)
	}
	if _, err := os.Stat(rogueFile); !os.IsNotExist(err) {
		t.Fatalf("rogue file should have been removed by atomic rollback")
	}

	// Tamper with flows.tar.gz -> RollbackSnapshot MUST fail BEFORE mutating live flows!
	if err := os.WriteFile(filepath.Join(flowDir, "flow.yaml"), []byte("live-before-tamper\n"), 0o600); err != nil {
		t.Fatalf("write live marker: %v", err)
	}
	rawTar, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatalf("read flows.tar.gz: %v", err)
	}
	rawTar[len(rawTar)-1] ^= 0xff
	if err := os.WriteFile(tarPath, rawTar, 0o600); err != nil {
		t.Fatalf("write tampered flows.tar.gz: %v", err)
	}

	_, err = env.mgr.RollbackSnapshot(ctx, snap.ID)
	if err == nil || !strings.Contains(err.Error(), "flows.tar.gz integrity check failed") {
		t.Fatalf("expected flows.tar.gz integrity failure, got %v", err)
	}
	// Live flows must remain untouched when rollback fails integrity check
	stillLive, err := os.ReadFile(filepath.Join(flowDir, "flow.yaml"))
	if err != nil || string(stillLive) != "live-before-tamper\n" {
		t.Fatalf("live flows were mutated despite failed rollback: %q err=%v", string(stillLive), err)
	}
}

func TestVerifyFlowsTarGzRejectsZipSlipAndSymlinks(t *testing.T) {
	dir := t.TempDir()

	writeTar := func(name string, hdr *tar.Header, body []byte) string {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader: %v", err)
		}
		if len(body) > 0 {
			if _, err := tw.Write(body); err != nil {
				t.Fatalf("Write: %v", err)
			}
		}
		_ = tw.Close()
		_ = gz.Close()
		_ = f.Close()
		return p
	}

	// 1. Path traversal (zip-slip)
	pTraversal := writeTar("traversal.tar.gz", &tar.Header{
		Name:     "../escaped.txt",
		Typeflag: tar.TypeReg,
		Mode:     0o600,
		Size:     4,
	}, []byte("evil"))
	if err := verifyFlowsTarGzSafe(pTraversal); err == nil {
		t.Fatalf("expected zip-slip tar.gz to be rejected")
	}

	// 2. Symlink entry
	pSymlink := writeTar("symlink.tar.gz", &tar.Header{
		Name:     "demo/link",
		Typeflag: tar.TypeSymlink,
		Linkname: "/etc/passwd",
		Mode:     0o777,
	}, nil)
	if err := verifyFlowsTarGzSafe(pSymlink); err == nil {
		t.Fatalf("expected symlink entry in flows.tar.gz to be rejected")
	}
}
