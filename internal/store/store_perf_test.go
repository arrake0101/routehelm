package store

import (
	"path/filepath"
	"testing"
)

func BenchmarkStoreOpen_ExistingDB(b *testing.B) {
	dbPath := filepath.Join(b.TempDir(), "bench.db")
	st, err := Open(dbPath)
	if err != nil {
		b.Fatalf("seed Open: %v", err)
	}
	_ = st.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s, err := Open(dbPath)
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		_ = s.Close()
	}
}
