package ssh

import "strings"

// ShellQuote safely wraps a string in POSIX single quotes, escaping internal single quotes as '\''.
// It is shared across ssh, probe, and workflow remote shell builders to prevent shell injection.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
