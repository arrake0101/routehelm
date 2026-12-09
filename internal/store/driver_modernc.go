//go:build !cgo || !sqlite_cgo

package store

import _ "modernc.org/sqlite"
