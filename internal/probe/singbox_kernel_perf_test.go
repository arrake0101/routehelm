package probe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagedSingBoxFastAndVersionStatusDeferred(t *testing.T) {
	t.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	dataDir := t.TempDir()
	binPath := ManagedSingBoxPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Non-executable payload suffices to prove FastStatus never execs or hashes.
	if err := os.WriteFile(binPath, make([]byte, 1<<20), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	before := singBoxMetaCacheMisses.Load()
	fast := ManagedSingBoxFastStatusWithCustom(dataDir, "")
	if !fast.Installed || fast.Path != binPath || fast.Source != "managed" {
		t.Fatalf("fast status unexpected: %+v", fast)
	}
	if fast.Version != "" || fast.SHA256 != "" {
		t.Fatalf("expected empty version/sha on cold fast status, got %+v", fast)
	}
	if singBoxMetaCacheMisses.Load() != before {
		t.Fatalf("fast status must not trigger metadata cache miss")
	}

	// Pre-populate cache; FastStatus must now return cached metadata with 0 misses.
	storeSingBoxBinaryMetadataCache(binPath, "1.14.3", "deadbeef")
	fastCached := ManagedSingBoxFastStatusWithCustom(dataDir, "")
	if fastCached.Version != "1.14.3" || fastCached.SHA256 != "deadbeef" {
		t.Fatalf("expected cached metadata on fast status, got %+v", fastCached)
	}
	if singBoxMetaCacheMisses.Load() != before {
		t.Fatalf("cached fast status must not trigger cache miss")
	}

	// Partial cache entry (version only): VersionStatus hits cache, FullStatus fills SHA256.
	storeSingBoxBinaryMetadataCache(binPath, "1.14.3", "")
	verOnly := ManagedSingBoxVersionStatusWithCustom(dataDir, "")
	if verOnly.Version != "1.14.3" || verOnly.SHA256 != "" {
		t.Fatalf("expected version-only cache hit, got %+v", verOnly)
	}
	if singBoxMetaCacheMisses.Load() != before {
		t.Fatalf("version-only cache hit must not trigger miss")
	}
	full := ManagedSingBoxStatusWithCustom(dataDir, "")
	if full.Version != "1.14.3" || len(full.SHA256) != 64 {
		t.Fatalf("expected full status with version + 64-hex sha256, got %+v", full)
	}
	if singBoxMetaCacheMisses.Load() != before+1 {
		t.Fatalf("expected 1 miss to fill missing sha256, got delta %d", singBoxMetaCacheMisses.Load()-before)
	}
}

func BenchmarkManagedSingBoxFastStatus_40MB(b *testing.B) {
	b.Setenv("ROUTEHELM_SINGBOX_BIN", "")
	dataDir := b.TempDir()
	binPath := ManagedSingBoxPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		b.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(binPath, make([]byte, 40<<20), 0o644); err != nil {
		b.Fatalf("write: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := ManagedSingBoxFastStatusWithCustom(dataDir, "")
		if !st.Installed {
			b.Fatal("expected installed")
		}
	}
}
