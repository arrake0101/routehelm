//go:build cgo && sqlite_cgo

// Build with: CGO_ENABLED=1 and -tags "sqlite_cgo,sqlite_fts5" (plus sqlite_omit_load_extension for static release builds).
package store

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"net/url"
	"strings"

	sqlite3 "github.com/mattn/go-sqlite3"
)

func init() {
	for _, name := range sql.Drivers() {
		if name == "sqlite" {
			return
		}
	}
	sql.Register("sqlite", &cgoSQLiteDriver{base: &sqlite3.SQLiteDriver{}})
}

// cgoSQLiteDriver registers mattn/go-sqlite3 under the "sqlite" driver name used across RouteHelm
// and translates modernc-style `_pragma=name(value)` DSN query parameters so both drivers accept
// identical DSNs, pragmas, and WAL configurations.
type cgoSQLiteDriver struct {
	base *sqlite3.SQLiteDriver
}

func (d *cgoSQLiteDriver) Open(dsn string) (driver.Conn, error) {
	cleanDSN, pragmas, err := extractModerncPragmas(dsn)
	if err != nil {
		return nil, err
	}
	conn, err := d.base.Open(cleanDSN)
	if err != nil {
		return nil, err
	}
	if len(pragmas) > 0 {
		sc, ok := conn.(*sqlite3.SQLiteConn)
		if !ok {
			_ = conn.Close()
			return nil, fmt.Errorf("unexpected sqlite connection type %T", conn)
		}
		for _, p := range pragmas {
			if _, err := sc.Exec(p, nil); err != nil {
				_ = conn.Close()
				return nil, fmt.Errorf("apply dsn %s: %w", p, err)
			}
		}
	}
	return conn, nil
}

func extractModerncPragmas(dsn string) (string, []string, error) {
	pos := strings.IndexByte(dsn, '?')
	if pos < 0 || !strings.Contains(dsn[pos+1:], "_pragma=") {
		return dsn, nil, nil
	}
	q, err := url.ParseQuery(dsn[pos+1:])
	if err != nil {
		return "", nil, fmt.Errorf("parse sqlite dsn query: %w", err)
	}
	rawPragmas := q["_pragma"]
	if len(rawPragmas) == 0 {
		return dsn, nil, nil
	}
	pragmas := make([]string, 0, len(rawPragmas))
	for _, raw := range rawPragmas {
		stmt, err := moderncPragmaToSQL(raw)
		if err != nil {
			return "", nil, err
		}
		pragmas = append(pragmas, stmt)
	}
	q.Del("_pragma")
	encoded := q.Encode()
	if encoded == "" {
		return dsn[:pos], pragmas, nil
	}
	return dsn[:pos] + "?" + encoded, pragmas, nil
}

func moderncPragmaToSQL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("empty _pragma value")
	}
	var name, val string
	if idx := strings.IndexByte(s, '('); idx > 0 && strings.HasSuffix(s, ")") {
		name = strings.TrimSpace(s[:idx])
		val = strings.TrimSpace(s[idx+1 : len(s)-1])
	} else if idx := strings.IndexByte(s, '='); idx > 0 {
		name = strings.TrimSpace(s[:idx])
		val = strings.TrimSpace(s[idx+1:])
	} else {
		return "", fmt.Errorf("unsupported _pragma syntax %q", raw)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return "", fmt.Errorf("invalid pragma name %q", name)
		}
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return "", fmt.Errorf("invalid pragma value %q for %s", val, name)
		}
	}
	return fmt.Sprintf("PRAGMA %s = %s;", name, val), nil
}
