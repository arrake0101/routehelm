package agent

import (
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	reL2CurlPipeShell = regexp.MustCompile(`(?i)(\b(curl|wget)\b[^|;\n]*\|\s*(?:sudo\s+)?(?:env\s+)?(?:/[a-z0-9/_.-]*/)?(sh|bash|dash|zsh|ash|ksh|python|python3|perl|ruby|node)\b|\b(?:sh|bash|dash|zsh|ash|source|\.)\s+<\(\s*(?:curl|wget)\b|\beval\s+["']?\$\(\s*(?:curl|wget)\b)`)
	reL2FirewallWipe  = regexp.MustCompile(`(?i)\b(ip6?tables\b[^\n;|&]*(?:-[FX]\b|--flush\b|-P\s+INPUT\s+DROP)|ip6?tables-restore\b|ufw\b[^\n;|&]*\b(?:disable|reset)\b|nft\s+(?:flush|delete)\b|firewall-cmd\b[^\n;|&]*--panic-on\b|systemctl\s+(?:stop|disable|mask)\s+(?:ssh|sshd)(?:\.service)?\b)`)
	reL2PowerReboot   = regexp.MustCompile(`(?im)(^|[;&|\n` + "`" + `({]\s*)(?:(?:sudo(?:\s+-[a-zA-Z]+(?:\s+\S+)?)*|doas|env|command|nohup|nice(?:\s+-n\s+-?\d+)?|timeout\s+\S+)\s+)*(?:/[a-z0-9/_.-]*/)?(reboot|shutdown|poweroff|halt)\b|\binit\s+[06]\b|\bsystemctl\s+(?:reboot|poweroff|halt)\b`)
	reL2AuthTamper    = regexp.MustCompile(`(?i)(sshd_config|authorized_keys|/etc/sudoers(?:\.d)?|/etc/shadow|/etc/gshadow|/etc/passwd|/etc/pam\.d(?:/|$)|\b(?:passwd|chpasswd|usermod|userdel|groupdel|visudo)\b)`)
	reL2DiskDestroy   = regexp.MustCompile(`(?i)\b(mkfs(?:\.[a-z0-9]+)?|wipefs|shred|sfdisk|fdisk|parted|lvremove|vgremove|pvremove)\b|\bzpool\s+destroy\b|\bdd\b[^\n;|&]*\bof=|>\s*/dev/(?:sd|vd|nvme|hd|xvd|mmcblk|md)[a-z0-9]*\b|\bfind\b[^\n;|&]*(?:-delete\b|-exec(?:dir)?\b[^\n;|&]*\brm\b)`)
	reL2RmRecursive   = regexp.MustCompile(`(?im)(^|[;&|\n` + "`" + `({"']\s*)(?:(?:sudo(?:\s+-[a-zA-Z]+(?:\s+\S+)?)*|doas|env|command|nohup|nice(?:\s+-n\s+-?\d+)?|timeout\s+\S+)\s+)*(?:/[a-z0-9/_.-]*/)?rm\b`)
	reProcSensitive   = regexp.MustCompile(`(?i)^/proc/[^/]+/(environ|mem|kcore|cmdline|fd(?:/|$)|root(?:/|$))`)
	reEnvAssignPrefix = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	reSafeServiceName = regexp.MustCompile(`^[a-zA-Z0-9._@-]{1,64}$`)
	reShellInlineCmd  = regexp.MustCompile(`(?i)\b(?:sudo\s+)?(?:/[a-z0-9/_.-]*/)?(?:sh|bash|dash|zsh|ash|ksh)\s+-[a-z]*c\s+(?:"([^"]+)"|'([^']+)'|(\S+))`)
)

// IsSafeReadOnlySSHCommand performs strict lexical & syntactic validation to
// determine whether an SSH command (single-line or pure-L0 multi-line) is 100%
// read-only (D8 L0 — always safe to auto-execute on a single host without HITL approval).
//
// Any parser ambiguity, unauthorized redirection (only literal 2>/dev/null and 2>&1 are allowed),
// command/process substitution, subshell, awk/sed, non-whitelisted command, mutating flag,
// SSRF/metadata curl target, or sensitive credential/key path reference returns false.
func IsSafeReadOnlySSHCommand(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	if strings.ContainsAny(raw, "\x00\r") {
		return false
	}
	// Hard invariant: NO L2 red-line command may ever be classified as L0!
	if isL2, _ := IsHighRiskL2SSHCommand(raw); isL2 {
		return false
	}
	lines := strings.Split(raw, "\n")
	if len(lines) > 32 {
		return false
	}
	nonEmpty := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		nonEmpty++
		segments, ok := tokenizeSafeReadOnlyPipeline(trimmed)
		if !ok || len(segments) == 0 {
			return false
		}
		for _, seg := range segments {
			if !isReadOnlySegment(seg) {
				return false
			}
		}
	}
	return nonEmpty > 0
}

// deobfuscateShellCommand strips benign single/double quotes and inline backslash
// escapes (e.g. r\m, 'rm', "reboot") and extracts sh/bash -c inner payloads so
// obfuscated L2 commands cannot evade L2 red-line detection.
func deobfuscateShellCommand(cmd string) []string {
	candidates := []string{cmd}
	// Strip simple quote/backslash tricks from command tokens: r\m -> rm, 'rm' -> rm
	var b strings.Builder
	b.Grow(len(cmd))
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if c == '\\' && i+1 < len(cmd) && cmd[i+1] != '\n' {
			b.WriteByte(cmd[i+1])
			i++
			continue
		}
		if c == '\'' || c == '"' {
			continue
		}
		b.WriteByte(c)
	}
	deob := b.String()
	if deob != cmd {
		candidates = append(candidates, deob)
	}
	// Extract inline shell -c payloads (e.g. bash -c "rm -rf /" or sh -c 'reboot')
	for _, m := range reShellInlineCmd.FindAllStringSubmatch(cmd, 8) {
		for _, sub := range m[1:] {
			if strings.TrimSpace(sub) != "" {
				candidates = append(candidates, sub)
			}
		}
	}
	return candidates
}

// IsHighRiskL2SSHCommand detects irreversible / high-risk L2 SSH commands that
// MUST ALWAYS require explicit human approval regardless of autonomy mode
// ("auto_ops" included) or in-memory session host grants.
func IsHighRiskL2SSHCommand(raw string) (bool, string) {
	cmd := strings.TrimSpace(raw)
	if cmd == "" {
		return false, ""
	}
	for _, cand := range deobfuscateShellCommand(cmd) {
		if reL2CurlPipeShell.MatchString(cand) {
			return true, "remote_pipe_to_shell"
		}
		if reL2DiskDestroy.MatchString(cand) {
			return true, "destructive_disk_op"
		}
		if reL2PowerReboot.MatchString(cand) {
			return true, "system_power_control"
		}
		if reL2FirewallWipe.MatchString(cand) {
			return true, "firewall_lockout_or_flush"
		}
		if reL2AuthTamper.MatchString(cand) {
			return true, "auth_or_privilege_config"
		}
		if hasDestructiveRm(cand) {
			return true, "destructive_rm"
		}
		// Any direct reference to sensitive credential/key/vault files is L2!
		for _, tok := range looseShellTokens(cand) {
			if isSensitivePathToken(tok) {
				return true, "sensitive_credential_path"
			}
		}
	}
	return false, ""
}

// IsSensitiveRemotePath checks whether an SFTP path (for sftp_write / sftp_chmod / sftp_read)
// touches authentication, privilege, or credential files that MUST be L2.
func IsSensitiveRemotePath(remotePath string) bool {
	p := strings.TrimSpace(remotePath)
	if p == "" {
		return false
	}
	if reL2AuthTamper.MatchString(p) {
		return true
	}
	return isSensitivePathToken(p)
}

func skipWrapperTokens(toks []string) int {
	idx := 0
	for idx < len(toks) {
		base := path.Base(strings.Trim(toks[idx], `"'`))
		switch base {
		case "sudo":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if (fl == "-u" || fl == "-g" || fl == "-h" || fl == "-p" || fl == "-C" || fl == "-T") && idx < len(toks) {
					idx++
				}
			}
		case "doas", "env", "command", "nohup":
			idx++
			for idx < len(toks) && (strings.HasPrefix(toks[idx], "-") || reEnvAssignPrefix.MatchString(toks[idx])) {
				idx++
			}
		case "nice":
			idx++
			if idx < len(toks) && (toks[idx] == "-n" || toks[idx] == "--adjustment") {
				idx += 2
			} else if idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				idx++
			}
		case "timeout":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if (fl == "-s" || fl == "-k") && idx < len(toks) {
					idx++
				}
			}
			if idx < len(toks) {
				idx++ // duration token
			}
		default:
			return idx
		}
	}
	return idx
}

func hasDestructiveRm(cmd string) bool {
	if !reL2RmRecursive.MatchString(cmd) {
		return false
	}
	// Split roughly by chain operators to inspect each rm invocation accurately.
	parts := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ';' || r == '|' || r == '&' || r == '\n' || r == '(' || r == ')' || r == '`'
	})
	for _, part := range parts {
		toks := strings.Fields(strings.TrimSpace(part))
		if len(toks) == 0 {
			continue
		}
		idx := skipWrapperTokens(toks)
		if idx >= len(toks) {
			continue
		}
		bin := path.Base(strings.Trim(toks[idx], `"'`))
		if bin != "rm" {
			continue
		}
		hasR := false
		hasF := false
		for _, a := range toks[idx+1:] {
			clean := strings.Trim(a, `"'`)
			if strings.HasPrefix(clean, "--") {
				switch clean {
				case "--recursive":
					hasR = true
				case "--force":
					hasF = true
				case "--no-preserve-root":
					return true
				}
				continue
			}
			if strings.HasPrefix(clean, "-") && len(clean) > 1 {
				for _, ch := range clean[1:] {
					if ch == 'r' || ch == 'R' {
						hasR = true
					}
					if ch == 'f' {
						hasF = true
					}
				}
				continue
			}
			// Targeting root or critical system roots even without -f is L2
			normTarget := path.Clean(clean)
			if clean == "/" || clean == "/*" || normTarget == "/" || normTarget == "/etc" || strings.HasPrefix(clean, "/etc/") || normTarget == "/usr" || normTarget == "/var" || normTarget == "/boot" || normTarget == "/root" || normTarget == "/home" {
				return true
			}
		}
		if hasR && hasF {
			return true
		}
	}
	return false
}

// tokenizeSafeReadOnlyPipeline lexes a single-line command into chained argv segments
// separated by |, &&, ||, or ; while strictly rejecting ALL redirections, command
// substitutions, process substitutions, subshells, backgrounding, and unclosed quotes.
func tokenizeSafeReadOnlyPipeline(raw string) ([][]string, bool) {
	var segments [][]string
	var curSeg []string
	var curTok strings.Builder
	inTok := false

	flushTok := func() {
		if inTok {
			curSeg = append(curSeg, curTok.String())
			curTok.Reset()
			inTok = false
		}
	}
	flushSeg := func() bool {
		flushTok()
		if len(curSeg) == 0 {
			return false
		}
		segments = append(segments, curSeg)
		curSeg = nil
		return true
	}

	n := len(raw)
	i := 0
	for i < n {
		ch := raw[i]

		// Whitespace separates tokens
		if ch == ' ' || ch == '\t' {
			flushTok()
			i++
			continue
		}

		// Single-quoted literal: no shell expansion inside
		if ch == '\'' {
			inTok = true
			i++
			closed := false
			for i < n {
				if raw[i] == '\'' {
					closed = true
					i++
					break
				}
				curTok.WriteByte(raw[i])
				i++
			}
			if !closed {
				return nil, false
			}
			continue
		}

		// Double-quoted string: strictly reject command substitution (`...` and $(...))
		if ch == '"' {
			inTok = true
			i++
			closed := false
			for i < n {
				c := raw[i]
				if c == '\\' {
					if i+1 >= n {
						return nil, false
					}
					curTok.WriteByte(raw[i+1])
					i += 2
					continue
				}
				if c == '`' {
					return nil, false
				}
				if c == '$' && i+1 < n {
					nxt := raw[i+1]
					// Reject ALL shell expansions inside double quotes: $(...), ${...}, $VAR, $0, $?, $@, $*, $#, $$, $!, $-
					// (Allows literal regex end-anchor like grep "error$" where '$' is followed by closing quote or whitespace.)
					if nxt == '(' || nxt == '{' || nxt == '\'' || nxt == '"' ||
						(nxt >= 'A' && nxt <= 'Z') || (nxt >= 'a' && nxt <= 'z') ||
						(nxt >= '0' && nxt <= '9') || nxt == '_' || nxt == '@' ||
						nxt == '*' || nxt == '#' || nxt == '?' || nxt == '$' || nxt == '!' || nxt == '-' {
						return nil, false
					}
				}
				if c == '"' {
					closed = true
					i++
					break
				}
				curTok.WriteByte(c)
				i++
			}
			if !closed {
				return nil, false
			}
			continue
		}

		// Allow ONLY literal stderr redirects `2>/dev/null` (optional space after >) and `2>&1` at token boundary!
		if !inTok && ch == '2' && i+1 < n && raw[i+1] == '>' {
			if nextIdx, ok := matchSafeStderrRedirect(raw, i); ok {
				i = nextIdx
				continue
			}
			return nil, false
		}

		// Outside quotes: strictly reject dangerous shell syntax!
		switch ch {
		case '`', '>', '<', '(', ')', '{', '}', '#', '!':
			// Rejects backticks, ALL redirections (> >> &> <> < << <<<),
			// process substitution (<( >(), subshells ( ), brace groups { }, comments, history expansion!
			return nil, false
		case '$':
			// Reject $(...) command substitution, ${...} expansion, and variable indirection!
			if i+1 < n && (raw[i+1] == '(' || raw[i+1] == '{' || raw[i+1] == '\'' || raw[i+1] == '"') {
				return nil, false
			}
			// Also reject $VAR expansion outside quotes (could hold sensitive env vars or hidden commands)
			return nil, false
		case ';':
			if !flushSeg() {
				return nil, false
			}
			i++
			continue
		case '|':
			if !flushSeg() {
				return nil, false
			}
			if i+1 < n && raw[i+1] == '|' {
				i += 2
			} else {
				i++
			}
			continue
		case '&':
			// Allow ONLY '&&'; reject single '&' (background) and '&>' (redirect)
			if i+1 >= n || raw[i+1] != '&' {
				return nil, false
			}
			if !flushSeg() {
				return nil, false
			}
			i += 2
			continue
		case '\\':
			if i+1 >= n {
				return nil, false
			}
			inTok = true
			curTok.WriteByte(raw[i+1])
			i += 2
			continue
		default:
			inTok = true
			curTok.WriteByte(ch)
			i++
		}
	}

	if !flushSeg() {
		return nil, false
	}
	return segments, true
}

func isSafeCommandBinary(rawBin string) (string, bool) {
	if rawBin == "" || reEnvAssignPrefix.MatchString(rawBin) {
		return "", false
	}
	if strings.Contains(rawBin, "/") {
		switch {
		case strings.HasPrefix(rawBin, "/bin/"),
			strings.HasPrefix(rawBin, "/usr/bin/"),
			strings.HasPrefix(rawBin, "/sbin/"),
			strings.HasPrefix(rawBin, "/usr/sbin/"),
			strings.HasPrefix(rawBin, "/usr/local/bin/"):
			// Ensure no path traversal inside binary path
			if strings.Contains(rawBin, "..") {
				return "", false
			}
			return path.Base(rawBin), true
		default:
			return "", false
		}
	}
	return rawBin, true
}

func hasBundledShortFlag(arg string, target byte) bool {
	return strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && len(arg) > 1 && strings.IndexByte(arg[1:], target) >= 0
}

func isSensitivePathToken(raw string) bool {
	tok := strings.Trim(strings.TrimSpace(raw), `"'`)
	if tok == "" {
		return false
	}
	// Check right-hand side of --flag=value or -f=value as well
	if eq := strings.IndexByte(tok, '='); eq > 0 && eq < len(tok)-1 {
		if isSensitivePathToken(tok[eq+1:]) {
			return true
		}
	}
	low := strings.ToLower(tok)
	// Strip leading file:// or ~ prefix for path matching
	low = strings.TrimPrefix(low, "file://")
	clean := path.Clean(strings.ReplaceAll(low, "\\", "/"))
	base := path.Base(clean)

	// Hard blacklist of sensitive filenames & suffixes
	switch base {
	case "id_rsa", "id_rsa.pub", "id_ed25519", "id_ed25519.pub", "id_ecdsa", "id_dsa",
		"authorized_keys", "authorized_keys2", "known_hosts",
		"shadow", "shadow-", "gshadow", "gshadow-", "passwd", "passwd-", "sudoers", "crontab",
		"vault.key", "master.key", "secret.key", "private.key", "kubeconfig",
		".env", ".netrc", ".pgpass", ".my.cnf", ".bash_history", ".zsh_history", ".sh_history",
		"credentials", "credentials.json",
		"routehelm.db", "routehelm.db-wal", "routehelm.db-shm":
		return true
	}
	if strings.HasPrefix(base, ".env.") || strings.HasPrefix(base, "id_rsa") || strings.HasPrefix(base, "id_ed25519") {
		return true
	}
	if strings.Contains(base, "credentials") || (strings.Contains(base, "secret") && (strings.HasSuffix(base, ".json") || strings.HasSuffix(base, ".yaml") || strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".txt") || strings.HasSuffix(base, ".env"))) {
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".kdbx", ".db", ".sqlite", ".sqlite3", ".env"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}

	// Hard blacklist of sensitive directories & procfs entries
	if strings.Contains(clean, "/.ssh") || strings.HasPrefix(clean, ".ssh/") || clean == ".ssh" ||
		strings.Contains(clean, "/.aws") || strings.HasPrefix(clean, ".aws/") ||
		strings.Contains(clean, "/.kube") || strings.HasPrefix(clean, ".kube/") ||
		strings.Contains(clean, "/.gnupg") || strings.HasPrefix(clean, ".gnupg/") ||
		strings.Contains(clean, "/.docker/config.json") {
		return true
	}
	if strings.HasPrefix(clean, "/etc/shadow") || strings.HasPrefix(clean, "/etc/gshadow") ||
		strings.HasPrefix(clean, "/etc/passwd") || strings.HasPrefix(clean, "/etc/sudoers") ||
		strings.HasPrefix(clean, "/etc/pam.d") || strings.HasPrefix(clean, "/etc/cron") ||
		strings.HasPrefix(clean, "/var/spool/cron") || strings.Contains(clean, "sshd_config") {
		return true
	}
	if strings.Contains(clean, "/.routehelm") || strings.HasPrefix(clean, ".routehelm/") {
		return true
	}
	if reProcSensitive.MatchString(clean) || strings.Contains(clean, "/environ") {
		return true
	}

	// Block wildcard globbing inside directory segments (e.g. /e?c/sh?dow, /r??t/.s?h/*),
	// hidden files (.*), or sensitive roots (/etc/*, /proc/*, /root/*, /home/*, ~/*, /sys/*).
	// Exempt pure jq array/index expressions (e.g. .inbounds[].type, .items[0].name) that are not POSIX globs.
	if hasShellGlobWildcard(low) {
		if strings.HasPrefix(base, ".") {
			return true
		}
		dir := path.Dir(clean)
		if dir != "." && dir != "/" && hasShellGlobWildcard(dir) {
			return true
		}
		if strings.HasPrefix(clean, "/etc/") || strings.HasPrefix(clean, "/proc/") ||
			strings.HasPrefix(clean, "/root/") || strings.HasPrefix(clean, "/home/") ||
			strings.HasPrefix(clean, "/sys/") || strings.HasPrefix(low, "~/") ||
			strings.Contains(low, "shadow") || strings.Contains(low, "passwd") ||
			strings.Contains(low, "ssh") || strings.Contains(low, "key") ||
			strings.Contains(low, "env") || strings.Contains(low, "cred") ||
			strings.Contains(low, "vault") || strings.Contains(low, "secret") ||
			strings.Contains(low, "token") || strings.Contains(low, "cron") ||
			strings.Contains(low, "pam") || strings.Contains(low, "id_rsa") ||
			strings.Contains(low, "id_ed2551") {
			return true
		}
	}
	return false
}

// hasShellGlobWildcard reports whether token s contains POSIX shell glob syntax (*, ?, or [...]),
// while exempting non-glob jq array/index selectors like `.inbounds[].type` or `.items[0].name`.
func hasShellGlobWildcard(s string) bool {
	if strings.ContainsAny(s, "*?") {
		return true
	}
	if !strings.ContainsRune(s, '[') {
		return false
	}
	isJQSelector := strings.HasPrefix(s, ".") && !strings.Contains(s, "/") && !strings.HasPrefix(s, ".env")
	for i := 0; i < len(s); i++ {
		if s[i] != '[' {
			continue
		}
		closeIdx := strings.IndexByte(s[i+1:], ']')
		if closeIdx < 0 {
			return true // unclosed bracket
		}
		inner := s[i+1 : i+1+closeIdx]
		if inner == "" {
			// Empty `[]` is never a valid POSIX character class (it is a jq array iterator).
			i = i + 1 + closeIdx
			continue
		}
		allDigits := true
		for j := 0; j < len(inner); j++ {
			if inner[j] < '0' || inner[j] > '9' {
				allDigits = false
				break
			}
		}
		if isJQSelector && allDigits {
			i = i + 1 + closeIdx
			continue
		}
		return true
	}
	return false
}

func isReadOnlySegment(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	bin, ok := isSafeCommandBinary(argv[0])
	if !ok {
		return false
	}
	args := argv[1:]

	// First pass: NO token in ANY read-only segment may reference a sensitive path!
	for _, a := range args {
		if isSensitivePathToken(a) {
			return false
		}
	}

	switch bin {
	case "true":
		return len(args) == 0

	case "uname", "df", "free", "uptime", "ps", "ss", "netstat",
		"ls", "stat", "head", "whoami", "id", "nproc",
		"lscpu", "lsblk", "nslookup", "cut", "tr", "column":
		return true

	case "jq":
		return isSafeReadOnlyJQ(args)

	case "curl":
		return isSafeReadOnlyCurl(args)

	case "wc":
		for _, a := range args {
			if a == "--files0-from" || strings.HasPrefix(a, "--files0-from=") {
				return false
			}
		}
		return true

	case "cat":
		// Require at least one argument (or stdin from pipe) — sensitive paths already blocked above.
		return true

	case "hostname":
		// Reject positional arguments (which SET the system hostname!).
		for _, a := range args {
			if !strings.HasPrefix(a, "-") {
				return false
			}
			switch a {
			case "-f", "--fqdn", "--long", "-s", "--short", "-i", "--ip-address", "-I", "--all-ip-addresses", "-d", "--domain", "-a", "--alias":
			default:
				return false
			}
		}
		return true

	case "date":
		for _, a := range args {
			if a == "--" {
				break
			}
			if hasBundledShortFlag(a, 's') || hasBundledShortFlag(a, 'f') ||
				a == "--set" || strings.HasPrefix(a, "--set=") ||
				a == "--file" || strings.HasPrefix(a, "--file=") {
				return false
			}
		}
		return true

	case "sort":
		for _, a := range args {
			if a == "--" {
				break
			}
			if hasBundledShortFlag(a, 'o') ||
				a == "--output" || strings.HasPrefix(a, "--output=") ||
				a == "--compress-program" || strings.HasPrefix(a, "--compress-program=") ||
				a == "--files0-from" || strings.HasPrefix(a, "--files0-from=") {
				return false
			}
		}
		return true

	case "uniq":
		// uniq [OPTION]... [INPUT [OUTPUT]]: forbid 2nd positional arg (which writes OUTPUT file!).
		pos := 0
		afterDashDash := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			if !afterDashDash {
				if a == "--" {
					afterDashDash = true
					continue
				}
				if a == "-f" || a == "-s" || a == "-w" {
					i++
					continue
				}
				if strings.HasPrefix(a, "-") && a != "-" {
					continue
				}
			}
			pos++
			if pos > 1 {
				return false
			}
		}
		return true

	case "tail":
		for _, a := range args {
			if a == "--" {
				break
			}
			if hasBundledShortFlag(a, 'f') || hasBundledShortFlag(a, 'F') ||
				a == "--follow" || strings.HasPrefix(a, "--follow=") {
				return false
			}
		}
		return true

	case "grep":
		for _, a := range args {
			if a == "--" {
				break
			}
			if hasBundledShortFlag(a, 'f') ||
				a == "--file" || strings.HasPrefix(a, "--file=") ||
				a == "--exclude-from" || strings.HasPrefix(a, "--exclude-from=") {
				return false
			}
		}
		return true

	case "rg":
		for _, a := range args {
			if a == "--" {
				break
			}
			if hasBundledShortFlag(a, 'f') ||
				a == "--pre" || strings.HasPrefix(a, "--pre=") ||
				a == "--pre-glob" || strings.HasPrefix(a, "--pre-glob=") ||
				a == "--file" || strings.HasPrefix(a, "--file=") ||
				a == "--ignore-file" || strings.HasPrefix(a, "--ignore-file=") {
				return false
			}
		}
		return true

	case "ip":
		// Allow ONLY known 0-arg display flags before object (addr|route|link); forbid -b/-batch and ALL mutating verbs!
		sub := ""
		subIdx := -1
		for i, a := range args {
			if strings.HasPrefix(a, "-") {
				switch a {
				case "-4", "-6", "-o", "-oneline", "--oneline", "-br", "-brief", "--brief",
					"-c", "-color", "--color", "-s", "-stats", "-statistics",
					"-d", "-details", "-h", "-human", "-human-readable", "-j", "-json", "-p", "-pretty", "-r", "-resolve":
					continue
				default:
					return false
				}
			}
			sub = a
			subIdx = i
			break
		}
		switch sub {
		case "addr", "address", "a", "route", "r", "link", "l":
		default:
			return false
		}
		for _, a := range args[subIdx+1:] {
			lowA := strings.ToLower(a)
			if lowA == "-b" || lowA == "-batch" || lowA == "--batch" || lowA == "-force" {
				return false
			}
			switch lowA {
			case "add", "del", "delete", "set", "change", "chg", "replace", "flush", "append", "prepend", "up", "down", "netns", "save", "restore":
				return false
			}
		}
		return true

	case "systemctl":
		// Allow ONLY known 0-arg boolean display flags before the read-only subcommand!
		// Rejects value-taking flags before subcommand (e.g. `systemctl -t status stop sing-box`).
		sub := ""
		subIdx := -1
		for i, a := range args {
			if strings.HasPrefix(a, "-") {
				switch a {
				case "--no-pager", "--full", "-l", "--no-legend", "--plain", "--quiet", "-q", "--system", "--user", "--all", "-a":
					continue
				default:
					return false
				}
			}
			sub = a
			subIdx = i
			break
		}
		switch sub {
		case "status", "is-active", "is-enabled", "is-failed", "list-units", "list-unit-files", "list-timers", "list-sockets", "show":
		default:
			return false
		}
		for _, a := range args[subIdx+1:] {
			if a == "--root" || strings.HasPrefix(a, "--root=") || a == "-H" || strings.HasPrefix(a, "-H") ||
				a == "--host" || strings.HasPrefix(a, "--host=") || a == "-M" || strings.HasPrefix(a, "-M") ||
				a == "--machine" || strings.HasPrefix(a, "--machine=") {
				return false
			}
		}
		return true

	case "rc-service":
		// Strictly read-only OpenRC status check: `rc-service <service> status`
		return len(args) == 2 && reSafeServiceName.MatchString(args[0]) && args[1] == "status"

	case "journalctl":
		for i := 0; i < len(args); i++ {
			a := args[i]
			if a == "--" {
				break
			}
			low := strings.ToLower(a)
			if strings.HasPrefix(low, "--vacuum") ||
				low == "--flush" || low == "--rotate" || low == "--relinquish-var" ||
				low == "--sync" || low == "--update-catalog" || low == "--setup-keys" ||
				low == "--follow" || hasBundledShortFlag(a, 'f') {
				return false
			}
			// Skip value arg of -u / -n / -t / -p / -S / -U / -o / -g so unit names aren't inspected as flags
			if a == "-u" || a == "-n" || a == "-t" || a == "-p" || a == "-S" || a == "-U" || a == "-o" || a == "-g" {
				i++
			}
		}
		return true

	case "sing-box":
		// Subcommand MUST be args[0] so flags like `sing-box -c version run` cannot smuggle `run`!
		return len(args) >= 1 && (args[0] == "version" || args[0] == "check")

	case "caddy":
		// Subcommand MUST be args[0] so flags like `caddy --config version run` cannot smuggle `run`!
		return len(args) >= 1 && (args[0] == "version" || args[0] == "validate")

	case "nginx":
		hasReadFlag := false
		for _, a := range args {
			if hasBundledShortFlag(a, 's') || hasBundledShortFlag(a, 'g') || hasBundledShortFlag(a, 'p') || hasBundledShortFlag(a, 'e') {
				return false
			}
			if a == "-t" || a == "-T" || a == "-v" || a == "-V" {
				hasReadFlag = true
			}
		}
		return hasReadFlag

	case "sysctl":
		// Strictly read-only `sysctl <key>` (no -w, -p, --load, --system, or key=value assignment).
		hasKey := false
		for _, a := range args {
			if strings.Contains(a, "=") {
				return false
			}
			if strings.HasPrefix(a, "-") {
				switch a {
				case "-n", "-e", "-a", "--all", "-N", "-b", "--values":
				default:
					return false
				}
				continue
			}
			hasKey = true
		}
		return hasKey || containsArg(args, "-a") || containsArg(args, "--all")

	case "ping":
		hasValidCount := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			if hasBundledShortFlag(a, 'f') || a == "--flood" || hasBundledShortFlag(a, 'A') || hasBundledShortFlag(a, 'l') {
				return false
			}
			if a == "-i" && i+1 < len(args) {
				if iv, err := strconv.ParseFloat(args[i+1], 64); err != nil || iv < 0.2 {
					return false
				}
				i++
				continue
			}
			if a == "-c" && i+1 < len(args) {
				if cnt, err := strconv.Atoi(args[i+1]); err == nil && cnt >= 1 && cnt <= 20 {
					hasValidCount = true
				} else {
					return false
				}
				i++
			} else if strings.HasPrefix(a, "-c") && len(a) > 2 {
				if cnt, err := strconv.Atoi(a[2:]); err == nil && cnt >= 1 && cnt <= 20 {
					hasValidCount = true
				} else {
					return false
				}
			}
		}
		return hasValidCount

	case "dig":
		for _, a := range args {
			if a == "-f" || strings.HasPrefix(a, "-f") {
				return false
			}
		}
		return true

	default:
		return false
	}
}

func matchSafeStderrRedirect(raw string, start int) (int, bool) {
	n := len(raw)
	isBoundary := func(idx int) bool {
		if idx >= n {
			return true
		}
		switch raw[idx] {
		case ' ', '\t', ';', '|', '&':
			return true
		default:
			return false
		}
	}
	// Exact `2>&1`
	if strings.HasPrefix(raw[start:], "2>&1") && isBoundary(start+4) {
		return start + 4, true
	}
	// Exact `2>/dev/null` or `2> /dev/null`
	if strings.HasPrefix(raw[start:], "2>") {
		j := start + 2
		for j < n && (raw[j] == ' ' || raw[j] == '\t') {
			j++
		}
		if strings.HasPrefix(raw[j:], "/dev/null") && isBoundary(j+len("/dev/null")) {
			return j + len("/dev/null"), true
		}
	}
	return 0, false
}

var reJQEnvAccess = regexp.MustCompile(`(^|[^.\w$])(\$ENV\b|env\b)`)

// isSafeReadOnlyJQ allows pure jq filter expressions while strictly blocking all file-loading flags
// and process environment dumps (`env` / `$ENV`).
func isSafeReadOnlyJQ(args []string) bool {
	afterDashDash := false
	for _, a := range args {
		if !afterDashDash && a == "--" {
			afterDashDash = true
			continue
		}
		if !afterDashDash {
			low := strings.ToLower(a)
			if low == "--argfile" || strings.HasPrefix(low, "--argfile=") ||
				low == "--slurpfile" || strings.HasPrefix(low, "--slurpfile=") ||
				low == "--rawfile" || strings.HasPrefix(low, "--rawfile=") ||
				low == "--from-file" || strings.HasPrefix(low, "--from-file=") ||
				low == "--library-path" || strings.HasPrefix(low, "--library-path=") ||
				hasBundledShortFlag(a, 'f') || hasBundledShortFlag(a, 'L') {
				return false
			}
		}
		if reJQEnvAccess.MatchString(a) {
			return false
		}
	}
	return true
}

var (
	prefixCGNAT  = netip.MustParsePrefix("100.64.0.0/10")
	prefixBench  = netip.MustParsePrefix("198.18.0.0/15")
	prefixIETF   = netip.MustParsePrefix("192.0.0.0/24")
	prefixIPv6UL = netip.MustParsePrefix("fc00::/7")
)

// isSafeReadOnlyCurl allows ONLY public HTTP/HTTPS GET/HEAD diagnostic curls without redirect following.
// Strictly blocks write/upload/output/config/redirect flags, file://, URL globbing, and cloud metadata/loopback/private IPs.
func isSafeReadOnlyCurl(args []string) bool {
	if len(args) == 0 {
		return false
	}
	urlCount := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			for _, rest := range args[i+1:] {
				if !isSafePublicCurlURL(rest) {
					return false
				}
				urlCount++
			}
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			// Long flags
			if strings.HasPrefix(a, "--") {
				flagName := a
				flagVal := ""
				hasEq := false
				if eq := strings.IndexByte(a, '='); eq > 0 {
					flagName = a[:eq]
					flagVal = a[eq+1:]
					hasEq = true
				}
				switch flagName {
				case "--silent", "--show-error", "--fail", "--head", "--include",
					"--ipv4", "--ipv6", "--verbose", "--insecure", "--http1.1", "--http2",
					"--globoff", "--compressed", "--no-buffer":
					if hasEq {
						return false
					}
					continue
				case "--request":
					if !hasEq {
						if i+1 >= len(args) {
							return false
						}
						i++
						flagVal = args[i]
					}
					m := strings.ToUpper(strings.TrimSpace(flagVal))
					if m != "GET" && m != "HEAD" {
						return false
					}
					continue
				case "--max-time", "--connect-timeout":
					if !hasEq {
						if i+1 >= len(args) {
							return false
						}
						i++
						flagVal = args[i]
					}
					if _, err := strconv.ParseFloat(strings.TrimSpace(flagVal), 64); err != nil {
						return false
					}
					continue
				case "--write-out", "--header", "--user-agent":
					if !hasEq {
						if i+1 >= len(args) {
							return false
						}
						i++
						flagVal = args[i]
					}
					if strings.HasPrefix(strings.TrimSpace(flagVal), "@") {
						return false
					}
					continue
				default:
					return false
				}
			}

			// Short flags (single or bundled)
			switch a {
			case "-X":
				if i+1 >= len(args) {
					return false
				}
				i++
				m := strings.ToUpper(strings.TrimSpace(args[i]))
				if m != "GET" && m != "HEAD" {
					return false
				}
				continue
			case "-m":
				if i+1 >= len(args) {
					return false
				}
				i++
				if _, err := strconv.ParseFloat(strings.TrimSpace(args[i]), 64); err != nil {
					return false
				}
				continue
			case "-w", "-H", "-A":
				if i+1 >= len(args) {
					return false
				}
				i++
				if strings.HasPrefix(strings.TrimSpace(args[i]), "@") {
					return false
				}
				continue
			}

			// Check bundled zero-arg short flags ONLY (e.g. -fsS, -sS, -4fsS, -I; forbid -L redirects!)
			for j := 1; j < len(a); j++ {
				switch a[j] {
				case 's', 'S', 'f', 'I', 'i', '4', '6', 'v', 'k', 'g', 'N':
				default:
					return false
				}
			}
			continue
		}

		if !isSafePublicCurlURL(a) {
			return false
		}
		urlCount++
	}
	return urlCount > 0
}

func isSafePublicCurlURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n{}\\\x00") {
		return false
	}
	if !strings.Contains(s, "://") {
		// Reject bare/ambiguous hosts or file paths; require explicit http:// or https://
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	if u.User != nil {
		return false
	}
	// Reject curl URL globbing brackets `[a-z]` anywhere outside a valid IPv6 literal host.
	if strings.ContainsAny(u.Path+u.RawQuery+u.Fragment, "[]") {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" {
		return false
	}
	if strings.ContainsAny(u.Host, "[]") {
		if _, perr := netip.ParseAddr(host); perr != nil {
			return false
		}
	}
	// Block known internal/metadata hostnames
	if host == "localhost" || host == "metadata" || host == "metadata.google.internal" ||
		host == "instance-data" || host == "ip6-localhost" || host == "ip6-loopback" ||
		strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".lan") ||
		strings.HasSuffix(host, ".home.arpa") {
		return false
	}
	// Parse IP literals (including IPv6 & IPv4-mapped IPv6)
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
			addr.IsLinkLocalMulticast() || addr.IsUnspecified() || addr.IsMulticast() ||
			prefixCGNAT.Contains(addr) || prefixBench.Contains(addr) ||
			prefixIETF.Contains(addr) || prefixIPv6UL.Contains(addr) {
			return false
		}
		return true
	}
	// Reject obfuscated integer/octal/hex IPv4 literals (e.g. 2130706433, 0x7f000001, 0177.0.0.1)
	if looksLikeObfuscatedIPLiteral(host) {
		return false
	}
	// Must contain at least one dot for a public FQDN
	return strings.Contains(host, ".")
}

func looksLikeObfuscatedIPLiteral(host string) bool {
	parts := strings.Split(host, ".")
	allNum := true
	for _, p := range parts {
		if p == "" {
			return true
		}
		if _, err := strconv.ParseUint(p, 0, 64); err != nil {
			allNum = false
			break
		}
	}
	return allNum
}

func containsArg(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

func looseShellTokens(cmd string) []string {
	return strings.FieldsFunc(cmd, func(r rune) bool {
		switch r {
		case ' ', '\t', '\r', '\n', ';', '|', '&', '(', ')', '<', '>', '`':
			return true
		default:
			return false
		}
	})
}
