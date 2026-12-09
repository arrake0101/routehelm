package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteDriverParity_PragmasWALFTS5BackupRestoreAndReadOnlyURI(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "parity.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q): %v", dbPath, err)
	}
	defer st.Close()

	var journalMode string
	if err := st.DB().QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var syncMode, busyTimeout, foreignKeys, tempStore, cacheSize int
	var journalSizeLimit int64
	for _, tc := range []struct {
		pragma string
		dest   any
		want   any
	}{
		{`PRAGMA synchronous;`, &syncMode, 1},
		{`PRAGMA busy_timeout;`, &busyTimeout, 5000},
		{`PRAGMA foreign_keys;`, &foreignKeys, 1},
		{`PRAGMA temp_store;`, &tempStore, 2},
		{`PRAGMA cache_size;`, &cacheSize, -16000},
		{`PRAGMA journal_size_limit;`, &journalSizeLimit, int64(67108864)},
	} {
		if err := st.DB().QueryRowContext(ctx, tc.pragma).Scan(tc.dest); err != nil {
			t.Fatalf("%s: %v", tc.pragma, err)
		}
		switch w := tc.want.(type) {
		case int:
			if got := *tc.dest.(*int); got != w {
				t.Fatalf("%s = %d, want %d", tc.pragma, got, w)
			}
		case int64:
			if got := *tc.dest.(*int64); got != w {
				t.Fatalf("%s = %d, want %d", tc.pragma, got, w)
			}
		}
	}

	// Verify FTS5 virtual table works on both drivers.
	if _, err := st.DB().ExecContext(ctx,
		`INSERT INTO chat_messages_fts(session_id, message_id, title, plain_text) VALUES (?, ?, ?, ?)`,
		"sess-1", "msg-1", "RouteHelm Parity", "fts5 driver parity check",
	); err != nil {
		t.Fatalf("insert into chat_messages_fts: %v", err)
	}
	var matchedSession string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT session_id FROM chat_messages_fts WHERE chat_messages_fts MATCH ?`,
		"parity",
	).Scan(&matchedSession); err != nil {
		t.Fatalf("FTS5 MATCH query: %v", err)
	}
	if matchedSession != "sess-1" {
		t.Fatalf("FTS5 MATCH session_id = %q, want sess-1", matchedSession)
	}

	// Verify WAL checkpoint + VACUUM INTO backup + RestoreFromFile.
	if err := st.CheckpointWAL(ctx); err != nil {
		t.Fatalf("CheckpointWAL: %v", err)
	}
	backupPath := filepath.Join(dir, "backup.db")
	if err := st.BackupTo(ctx, backupPath); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}
	if _, err := st.RestoreFromFile(ctx, backupPath); err != nil {
		t.Fatalf("RestoreFromFile: %v", err)
	}

	// Verify legacy_import-style immutable read-only file: URI works and never creates -wal/-shm.
	absBackup, err := filepath.Abs(backupPath)
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}
	roURI := "file:" + filepath.ToSlash(absBackup) + "?mode=ro&immutable=1"
	roDB, err := sql.Open("sqlite", roURI)
	if err != nil {
		t.Fatalf("sql.Open(%q): %v", roURI, err)
	}
	defer roDB.Close()

	var tblCount int
	if err := roDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='hosts'`).Scan(&tblCount); err != nil {
		t.Fatalf("immutable read-only query: %v", err)
	}
	if tblCount != 1 {
		t.Fatalf("hosts table count in backup = %d, want 1", tblCount)
	}
	if _, err := roDB.ExecContext(ctx, `CREATE TABLE should_fail (id INT)`); err == nil {
		t.Fatalf("expected write to immutable read-only DB to fail")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(backupPath + suffix); !os.IsNotExist(err) {
			t.Fatalf("unexpected sidecar file %s created on immutable read-only open", backupPath+suffix)
		}
	}

	// Verify modernc-style _pragma DSN query parameters work on both drivers.
	pragmaPath := filepath.Join(dir, "pragma_dsn.db")
	pragmaURI := "file:" + filepath.ToSlash(pragmaPath) + "?mode=rwc&_pragma=busy_timeout(4321)&_pragma=foreign_keys(1)"
	pDB, err := sql.Open("sqlite", pragmaURI)
	if err != nil {
		t.Fatalf("sql.Open(%q): %v", pragmaURI, err)
	}
	defer pDB.Close()
	var gotBusy, gotFK int
	if err := pDB.QueryRowContext(ctx, `PRAGMA busy_timeout;`).Scan(&gotBusy); err != nil {
		t.Fatalf("pragma dsn busy_timeout: %v", err)
	}
	if err := pDB.QueryRowContext(ctx, `PRAGMA foreign_keys;`).Scan(&gotFK); err != nil {
		t.Fatalf("pragma dsn foreign_keys: %v", err)
	}
	if gotBusy != 4321 || gotFK != 1 {
		t.Fatalf("pragma dsn got busy_timeout=%d foreign_keys=%d, want 4321 and 1", gotBusy, gotFK)
	}
}
