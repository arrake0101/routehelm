package agent

import (
	"net/netip"
	"net/url"
	"path"

	"routehelm/internal/lazyre"
	"strconv"
	"strings"
)

var (
	reL2CurlPipeShell       = lazyre.Regexp{Pattern: `(?i)(\b(curl|wget)\b[^|;\n]*\|\s*(?:sudo\s+)?(?:env\s+)?(?:/[a-z0-9/_.-]*/)?(sh|bash|dash|zsh|ash|ksh|python|python3|perl|ruby|node)\b|\b(?:sh|bash|dash|zsh|ash|source|\.)\s+<\(\s*(?:curl|wget)\b|\beval\s+["']?\$\(\s*(?:curl|wget)\b)`}
	reL2FirewallWipe        = lazyre.Regexp{Pattern: `(?i)\b(ip6?tables\b[^\n;|&]*(?:-[FX]\b|--flush\b|-P\s+INPUT\s+DROP)|ip6?tables-restore\b|ufw\b[^\n;|&]*\b(?:disable|reset)\b|nft\s+(?:flush|delete)\b|firewall-cmd\b[^\n;|&]*--panic-on\b|systemctl\s+(?:stop|disable|mask)\s+(?:ssh|sshd)(?:\.service)?\b)`}
	reL2PowerReboot         = lazyre.Regexp{Pattern: `(?im)(^|[;&|\n` + "`" + `({]\s*)(?:(?:sudo(?:\s+-[a-zA-Z]+(?:\s+\S+)?)*|doas|env|command|nohup|nice(?:\s+-n\s+-?\d+)?|timeout\s+\S+)\s+)*(?:/[a-z0-9/_.-]*/)?(reboot|shutdown|poweroff|halt)\b|\binit\s+[06]\b|\bsystemctl\s+(?:reboot|poweroff|halt)\b`}
	reL2AuthTamper          = lazyre.Regexp{Pattern: `(?i)(sshd_config|authorized_keys|/etc/sudoers(?:\.d)?|/etc/shadow|/etc/gshadow|/etc/passwd|/etc/pam\.d(?:/|$)|\b(?:passwd|chpasswd|usermod|userdel|groupdel|visudo)\b)`}
	reL2DiskDestroy         = lazyre.Regexp{Pattern: `(?i)\b(mkfs(?:\.[a-z0-9]+)?|wipefs|shred|sfdisk|fdisk|parted|lvremove|vgremove|pvremove)\b|\bzpool\s+destroy\b|\bdd\b[^\n;|&]*\bof=|>\s*/dev/(?:sd|vd|nvme|hd|xvd|mmcblk|md)[a-z0-9]*\b|\bfind\b[^\n;|&]*(?:-delete\b|-(?:exec|ok)(?:dir)?\b[^\n;|&]*\brm\b)`}
	reL2RmRecursive         = lazyre.Regexp{Pattern: `(?im)(^|[;&|\n` + "`" + `({"']\s*)(?:(?:sudo(?:\s+-[a-zA-Z]+(?:\s+\S+)?)*|doas|env|command|nohup|nice(?:\s+-n\s+-?\d+)?|timeout\s+\S+)\s+)*(?:/[a-z0-9/_.-]*/)?rm\b`}
	reProcSensitive         = lazyre.Regexp{Pattern: `(?i)^/proc/[^/]+/(environ|mem|kcore|cmdline|fd(?:/|$)|root(?:/|$))`}
	reEnvAssignPrefix       = lazyre.Regexp{Pattern: `^[A-Za-z_][A-Za-z0-9_]*=`}
	reSafeServiceName       = lazyre.Regexp{Pattern: `^[a-zA-Z0-9._@-]{1,64}$`}
	reShellInlineCmd        = lazyre.Regexp{Pattern: `(?i)\b(?:sudo\s+)?(?:/[a-z0-9/_.-]*/)?(?:sh|bash|dash|zsh|ash|ksh)\s+-[a-z]*c\s+(?:"([^"]+)"|'([^']+)'|(\S+))`}
	reL2DmesgMutateFallback = lazyre.Regexp{Pattern: `(?im)(^|[;&|\n` + "`" + `({]\s*)(?:(?:[A-Za-z_][A-Za-z0-9_]*=\S+|sudo(?:\s+-[a-zA-Z-]+(?:\s+\S+)?)*|doas(?:\s+-[a-zA-Z]+(?:\s+\S+)?)*|env(?:\s+(?:-[a-zA-Z-]+(?:\s+\S+)?|[A-Za-z_][A-Za-z0-9_]*=\S+))*|command|nohup|nice(?:\s+-n\s+-?\d+)?|timeout(?:\s+-[a-zA-Z-]+(?:\s+\S+)?)*\s+\S+|exec(?:\s+-a\s+\S+)?|time(?:\s+-[a-zA-Z-]+(?:\s+\S+)?)*|busybox|setsid(?:\s+-[a-zA-Z-]+)*|stdbuf(?:\s+-[a-zA-Z-]+\S*(?:\s+\S+)?)*|ionice(?:\s+-[a-zA-Z-]+\S*(?:\s+\S+)?)*)\s+)*(?:/[a-z0-9/_.-]*/)?dmesg\b[^\n;|&]*(?:--(?:cl(?:e(?:a(?:r)?)?)?|rea(?:d(?:-c(?:l(?:e(?:a(?:r)?)?)?)?)?)?|console-of(?:f)?|console-on|console-l(?:e(?:v(?:e(?:l)?)?)?)?)(?:\b|=)|\s-[^-\s]*[cCDEn])`}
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
	}
	if hasHighRiskDmesgInCommand(cmd, 0) {
		return true, "kernel_log_tamper"
	}
	if hasSensitivePathInCommand(cmd, 0) {
		return true, "sensitive_credential_path"
	}
	for _, m := range reShellInlineCmd.FindAllStringSubmatch(cmd, 8) {
		for _, sub := range m[1:] {
			if strings.TrimSpace(sub) != "" {
				if hasHighRiskDmesgInCommand(sub, 1) {
					return true, "kernel_log_tamper"
				}
				if hasSensitivePathInCommand(sub, 1) {
					return true, "sensitive_credential_path"
				}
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

func shortFlagConsumesNextArg(fl, valChars string) bool {
	if !strings.HasPrefix(fl, "-") || strings.HasPrefix(fl, "--") || len(fl) < 2 {
		return false
	}
	for k := 1; k < len(fl); k++ {
		if strings.IndexByte(valChars, fl[k]) >= 0 {
			return k == len(fl)-1
		}
	}
	return false
}

func isEnvSplitStringLongFlag(flagName string) bool {
	return len(flagName) >= 4 && strings.HasPrefix("--split-string", flagName)
}

func skipWrapperTokens(toks []string) int {
	idx := 0
	for idx < len(toks) {
		rawTok := strings.Trim(toks[idx], `"'`)
		if reEnvAssignPrefix.MatchString(rawTok) {
			idx++
			continue
		}
		base := path.Base(rawTok)
		switch base {
		case "sudo":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
				if (shortFlagConsumesNextArg(fl, "ughpCTDRrt") ||
					fl == "--user" || fl == "--group" || fl == "--host" || fl == "--prompt" ||
					fl == "--close-from" || fl == "--chdir" || fl == "--chroot") && idx < len(toks) {
					idx++
				}
			}
		case "doas":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
				if shortFlagConsumesNextArg(fl, "uC") && idx < len(toks) {
					idx++
				}
			}
		case "env":
			idx++
			for idx < len(toks) {
				fl := toks[idx]
				if fl == "--" {
					idx++
					break
				}
				if reEnvAssignPrefix.MatchString(fl) {
					idx++
					continue
				}
				if !strings.HasPrefix(fl, "-") || fl == "-" {
					break
				}
				idx++
				if (shortFlagConsumesNextArg(fl, "uCPS") ||
					fl == "--unset" || fl == "--chdir" ||
					fl == "--block-signal" || fl == "--default-signal" || fl == "--ignore-signal" ||
					(!strings.ContainsRune(fl, '=') && isEnvSplitStringLongFlag(fl))) && idx < len(toks) {
					idx++
				}
			}
		case "command", "nohup", "builtin", "setsid":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
			}
		case "exec":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
				if shortFlagConsumesNextArg(fl, "a") && idx < len(toks) {
					idx++
				}
			}
		case "time":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
				if (shortFlagConsumesNextArg(fl, "fo") || fl == "--format" || fl == "--output") && idx < len(toks) {
					idx++
				}
			}
		case "stdbuf":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
				if (shortFlagConsumesNextArg(fl, "ioe") ||
					fl == "--input" || fl == "--output" || fl == "--error") && idx < len(toks) {
					idx++
				}
			}
		case "ionice":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
				if (shortFlagConsumesNextArg(fl, "cnpPu") ||
					fl == "--class" || fl == "--classdata") && idx < len(toks) {
					idx++
				}
			}
		case "busybox":
			if idx+1 < len(toks) {
				idx++
				continue
			}
			return idx
		case "nice":
			idx++
			if idx < len(toks) && (shortFlagConsumesNextArg(toks[idx], "n") || toks[idx] == "--adjustment") {
				idx += 2
			} else if idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				idx++
			}
		case "timeout":
			idx++
			for idx < len(toks) && strings.HasPrefix(toks[idx], "-") {
				fl := toks[idx]
				idx++
				if fl == "--" {
					break
				}
				if (shortFlagConsumesNextArg(fl, "sk") || fl == "--signal" || fl == "--kill-after") && idx < len(toks) {
					idx++
				}
			}
			if idx < len(toks) {
				idx++
			}
		default:
			return idx
		}
	}
	return idx
}

func extractEnvSplitStringPayloads(vals []string) []string {
	var out []string
	for i := 0; i < len(vals); i++ {
		rawTok := strings.Trim(vals[i], `"'`)
		if path.Base(rawTok) != "env" {
			continue
		}
		for j := i + 1; j < len(vals); j++ {
			fl := vals[j]
			if fl == "--" {
				break
			}
			if reEnvAssignPrefix.MatchString(fl) {
				continue
			}
			if !strings.HasPrefix(fl, "-") || fl == "-" {
				break
			}
			if strings.HasPrefix(fl, "--") {
				flagName := fl
				flagVal := ""
				hasEq := false
				if eq := strings.IndexByte(fl, '='); eq > 0 {
					flagName = fl[:eq]
					flagVal = fl[eq+1:]
					hasEq = true
				}
				if isEnvSplitStringLongFlag(flagName) {
					if hasEq {
						out = append(out, flagVal)
					} else if j+1 < len(vals) {
						out = append(out, vals[j+1])
						j++
					}
					continue
				}
				if !hasEq && (flagName == "--unset" || flagName == "--chdir" ||
					flagName == "--block-signal" || flagName == "--default-signal" || flagName == "--ignore-signal") {
					if j+1 < len(vals) {
						j++
					}
				}
				continue
			}
			for k := 1; k < len(fl); k++ {
				switch fl[k] {
				case 'S':
					if k+1 < len(fl) {
						out = append(out, fl[k+1:])
					} else if j+1 < len(vals) {
						out = append(out, vals[j+1])
						j++
					}
					k = len(fl)
				case 'u', 'C', 'P':
					if k+1 == len(fl) && j+1 < len(vals) {
						j++
					}
					k = len(fl)
				}
			}
		}
	}
	return out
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
			if isCatastrophicRmTarget(clean, normTarget) {
				return true
			}
		}
		if hasR && hasF {
			return true
		}
	}
	return false
}

func isCatastrophicRmTarget(clean, normTarget string) bool {
	if clean == "/" || clean == "/*" || normTarget == "/" ||
		clean == "~" || clean == "~/" || clean == "~/*" ||
		clean == "*" || clean == "./*" || clean == "." ||
		strings.HasPrefix(clean, "/etc/") {
		return true
	}
	switch normTarget {
	case "/etc", "/usr", "/var", "/boot", "/root", "/home", "/bin", "/sbin", "/lib", "/lib64", "/opt":
		return true
	}
	switch clean {
	case "/etc/*", "/usr/*", "/var/*", "/boot/*", "/root/*", "/home/*", "/bin/*", "/sbin/*", "/lib/*", "/lib64/*", "/opt/*":
		return true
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
	return isSensitivePathTokenWithGlob(raw, true)
}

func isSensitivePathTokenWithGlob(raw string, checkGlob bool) bool {
	tok := strings.Trim(strings.TrimSpace(raw), `"'`)
	if tok == "" {
		return false
	}
	if eq := strings.IndexByte(tok, '='); eq > 0 && eq < len(tok)-1 {
		if isSensitivePathTokenWithGlob(tok[eq+1:], checkGlob) {
			return true
		}
	}
	low := strings.ToLower(tok)
	low = strings.TrimPrefix(low, "file://")
	clean := path.Clean(strings.ReplaceAll(low, "\\", "/"))
	base := path.Base(clean)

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

	if checkGlob && hasShellGlobWildcard(low) {
		if strings.HasPrefix(base, ".") {
			return true
		}
		dir := path.Dir(clean)
		if dir != "." && dir != "/" && hasShellGlobWildcard(dir) {
			return true
		}
		if (strings.HasPrefix(clean, "/etc/") && !isSafeNonSecretEtcDir(clean)) || strings.HasPrefix(clean, "/proc/") ||
			strings.HasPrefix(clean, "/root/") || strings.HasPrefix(clean, "/home/") ||
			strings.HasPrefix(clean, "/sys/") || (strings.HasPrefix(low, "~") && strings.Contains(low, "/")) ||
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

func isSafeNonSecretEtcDir(clean string) bool {
	if strings.Contains(clean, "..") || strings.Contains(clean, "/.") {
		return false
	}
	for _, blocked := range []string{"/ssl", "/cert", "/pki", "/private", "/secret", "/key", "/ssh", "/pam", "/cron", "/sudoers", "/security"} {
		if strings.Contains(clean, blocked) {
			return false
		}
	}
	for _, prefix := range []string{
		"/etc/systemd/system/",
		"/etc/systemd/system.control/",
		"/etc/systemd/network/",
		"/etc/sing-box/",
		"/etc/nginx/",
		"/etc/caddy/",
		"/etc/xray/",
		"/etc/v2ray/",
		"/etc/haproxy/",
		"/etc/supervisor/",
		"/etc/sysctl.d/",
		"/etc/logrotate.d/",
		"/etc/apt/",
		"/etc/yum.repos.d/",
	} {
		if strings.HasPrefix(clean, prefix) {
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

	var grepPatArgs map[int]string
	var findPatArgs map[int]string
	var findSafeReadOnly bool
	if bin == "grep" || bin == "rg" {
		var attachedFiles []string
		grepPatArgs, attachedFiles = extractGrepPatternArgs(bin, args)
		for _, fp := range attachedFiles {
			if hasSensitiveTokenOrSubtokens(fp) {
				return false
			}
		}
	}
	if bin == "find" {
		var startPaths []string
		var attachedFiles []string
		var hasUnsafeAction bool
		findPatArgs, startPaths, attachedFiles, hasUnsafeAction, findSafeReadOnly = extractFindArgs(args)
		if hasUnsafeAction || !findSafeReadOnly {
			return false
		}
		for _, fp := range attachedFiles {
			if hasSensitiveTokenOrSubtokens(fp) {
				return false
			}
		}
		for _, sp := range startPaths {
			if isSensitiveFindStartPath(sp, true) {
				return false
			}
		}
	}
	isMetadataListingBin := bin == "ls" || bin == "stat" || bin == "readlink"
	for i, a := range args {
		if pat, ok := grepPatArgs[i]; ok {
			if isSensitivePathTokenWithGlob(pat, false) {
				return false
			}
			continue
		}
		if pat, ok := findPatArgs[i]; ok {
			if isSensitiveFindPattern(pat) {
				return false
			}
			continue
		}
		if isMetadataListingBin && isSafeMetadataPrefixedGlob(a) {
			continue
		}
		if hasSensitiveTokenOrSubtokens(a) {
			return false
		}
	}

	switch bin {
	case "true":
		return len(args) == 0

	case "uname", "df", "free", "uptime", "ps", "ss", "netstat",
		"ls", "stat", "readlink", "realpath", "basename", "dirname", "head",
		"whoami", "id", "nproc", "lscpu", "lsblk", "nslookup", "cut", "tr", "column", "echo":
		return true

	case "find":
		return findSafeReadOnly

	case "lsmod", "arch":
		return len(args) == 0

	case "pwd":
		for _, a := range args {
			if a != "-P" && a != "-L" {
				return false
			}
		}
		return true

	case "which":
		hasName := false
		for _, a := range args {
			if a == "-a" {
				continue
			}
			if strings.HasPrefix(a, "-") {
				return false
			}
			hasName = true
		}
		return hasName

	case "command":
		if len(args) < 2 || (args[0] != "-v" && args[0] != "-V") {
			return false
		}
		for _, a := range args[1:] {
			if a == "" || strings.HasPrefix(a, "-") || strings.Contains(a, "/") {
				return false
			}
		}
		return true

	case "type":
		hasName := false
		for _, a := range args {
			if strings.HasPrefix(a, "-") && len(a) > 1 {
				for k := 1; k < len(a); k++ {
					switch a[k] {
					case 'a', 't', 'p', 'P', 'f':
					default:
						return false
					}
				}
				continue
			}
			if a == "" || a == "-" {
				return false
			}
			hasName = true
		}
		return hasName

	case "file":
		for _, a := range args {
			if a == "--" {
				break
			}
			if hasBundledShortFlag(a, 'C') || hasBundledShortFlag(a, 'f') || hasBundledShortFlag(a, 'm') ||
				a == "--compile" || a == "--files-from" || strings.HasPrefix(a, "--files-from=") ||
				a == "--magic-file" || strings.HasPrefix(a, "--magic-file=") {
				return false
			}
		}
		return len(args) > 0

	case "du":
		for _, a := range args {
			if a == "--" {
				break
			}
			if hasBundledShortFlag(a, 'X') ||
				a == "--files0-from" || strings.HasPrefix(a, "--files0-from=") ||
				a == "--exclude-from" || strings.HasPrefix(a, "--exclude-from=") {
				return false
			}
		}
		return true

	case "printf":
		if len(args) == 0 {
			return false
		}
		if args[0] == "-v" || strings.HasPrefix(args[0], "-v") {
			return false
		}
		return true

	case "getent":
		dbIdx := 0
		for dbIdx < len(args) && strings.HasPrefix(args[dbIdx], "-") {
			if args[dbIdx] == "-i" || args[dbIdx] == "--no-idn" {
				dbIdx++
				continue
			}
			return false
		}
		if dbIdx >= len(args) {
			return false
		}
		switch args[dbIdx] {
		case "hosts", "ahosts", "ahostsv4", "ahostsv6", "services", "protocols", "networks", "group", "ethers", "rpc":
			return true
		default:
			return false
		}

	case "dmesg":
		return isSafeReadOnlyDmesg(args)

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
		case "addr", "address", "a", "route", "r", "link", "l", "neigh", "n", "rule", "ru":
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
		case "status", "is-active", "is-enabled", "is-failed", "list-units", "list-unit-files", "list-timers", "list-sockets", "show", "cat":
		default:
			return false
		}
		for _, a := range args[subIdx+1:] {
			if a == "--root" || strings.HasPrefix(a, "--root=") ||
				a == "-H" || strings.HasPrefix(a, "-H") || hasBundledShortFlag(a, 'H') ||
				a == "--host" || strings.HasPrefix(a, "--host=") ||
				a == "-M" || strings.HasPrefix(a, "-M") || hasBundledShortFlag(a, 'M') ||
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

var reJQEnvAccess = lazyre.Regexp{Pattern: `(^|[^.\w$])(\$ENV\b|env\b)`}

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

type shellL2Token struct {
	val               string
	isRedirectTarget  bool
	cmdSubstFragments []string
}

func hasSensitiveTokenOrSubtokens(a string) bool {
	if isSensitivePathToken(a) {
		return true
	}
	for _, sub := range looseShellTokens(a) {
		if sub != a && isSensitivePathToken(sub) {
			return true
		}
	}
	return false
}

var (
	metadataGlobBlockedKeywords = []string{
		"shadow", "passwd", "gshadow", "sudoers", "ssh", "key", "env", "cred",
		"vault", "secret", "token", "cron", "pam", "id_rsa", "id_ed2551",
		"id_ecdsa", "id_dsa", "pem", "p12", "pfx", "jks", "kdbx", "sqlite",
		"routehelm", "authorized", "known_hosts", "kubeconfig", "netrc",
		"pgpass", "history",
	}
	metadataGlobSensitiveNames = []string{
		"shadow", "shadow-", "gshadow", "gshadow-", "passwd", "passwd-",
		"sudoers", "sudoers.d", "pam.d", "cron", "crontab", "cron.d",
		"cron.daily", "cron.hourly", "cron.weekly", "cron.monthly",
		"ssh", "sshd_config", "ssh_config", "authorized_keys", "authorized_keys2",
		"known_hosts", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa",
		"vault.key", "master.key", "secret.key", "private.key", "kubeconfig",
		"credentials", "credentials.json", "routehelm.db", "routehelm",
		"secret", "secrets", "token", "tokens", "vault", "key", "keys",
		"env", "ssl", "pki",
	}
)

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// isSafeMetadataPrefixedGlob permits tightly-scoped prefixed globs under /root/, /etc/, /home/, or ~/
// strictly for metadata-only listing commands (ls, stat, readlink).
func isSafeMetadataPrefixedGlob(raw string) bool {
	tok := strings.TrimSpace(raw)
	if tok == "" || strings.ContainsAny(tok, " \t\r\n;|&()<>`$\\'\"={}") {
		return false
	}
	if strings.Contains(tok, "..") {
		return false
	}
	low := strings.ToLower(tok)
	if !hasShellGlobWildcard(low) {
		return false
	}
	if isSensitivePathTokenWithGlob(tok, false) {
		return false
	}
	clean := path.Clean(low)
	inAllowedRoot := strings.HasPrefix(clean, "/root/") ||
		strings.HasPrefix(clean, "/etc/") ||
		strings.HasPrefix(clean, "/home/") ||
		strings.HasPrefix(low, "~/")
	if !inAllowedRoot {
		return false
	}
	if strings.HasPrefix(clean, "/proc/") || strings.HasPrefix(clean, "/sys/") ||
		strings.HasPrefix(clean, "/etc/pam.d") || strings.HasPrefix(clean, "/etc/cron") ||
		strings.HasPrefix(clean, "/etc/sudoers") || strings.HasPrefix(clean, "/etc/ssh") ||
		strings.HasPrefix(clean, "/etc/ssl") || strings.HasPrefix(clean, "/etc/pki") ||
		strings.HasPrefix(clean, "/etc/security") || strings.HasPrefix(clean, "/var/spool/cron") {
		return false
	}
	dir := path.Dir(clean)
	if dir == "" || hasShellGlobWildcard(dir) || strings.HasPrefix(dir, ".") || strings.Contains(dir, "/.") {
		return false
	}
	base := path.Base(clean)
	if base == "" || base == "." || base == ".." || base == "/" || strings.HasPrefix(base, ".") {
		return false
	}
	firstGlob := strings.IndexAny(base, "*?[")
	if firstGlob < 2 {
		return false
	}
	prefix := base[:firstGlob]
	if !isASCIIAlnum(prefix[0]) {
		return false
	}
	alnumCount := 0
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if isASCIIAlnum(c) {
			alnumCount++
		} else if c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	if alnumCount < 2 {
		return false
	}
	for _, kw := range metadataGlobBlockedKeywords {
		if strings.Contains(low, kw) {
			return false
		}
	}
	for _, sens := range metadataGlobSensitiveNames {
		if matched, err := path.Match(base, sens); err != nil || matched {
			return false
		}
		if strings.HasPrefix(sens, prefix) {
			return false
		}
	}
	return true
}

func isSafeReadOnlyDmesg(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return i+1 == len(args)
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return false
		}
		if strings.HasPrefix(a, "--") {
			flagName := a
			hasEq := false
			flagVal := ""
			if eq := strings.IndexByte(a, '='); eq > 0 {
				flagName = a[:eq]
				flagVal = a[eq+1:]
				hasEq = true
			}
			switch flagName {
			case "--human", "--ctime", "--notime", "--show-delta", "--reltime",
				"--kernel", "--userspace", "--decode", "--raw", "--nopager", "--no-pager",
				"--syslog", "--force-prefix", "--json", "--help", "--version":
				if hasEq {
					return false
				}
			case "--color":
				if hasEq {
					switch flagVal {
					case "auto", "never", "always":
					default:
						return false
					}
				}
			case "--facility", "--level", "--buffer-size", "--since", "--until", "--time-format":
				if !hasEq {
					if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
						return false
					}
					i++
				}
			default:
				return false
			}
			continue
		}
		for k := 1; k < len(a); k++ {
			switch a[k] {
			case 'H', 'T', 't', 'd', 'e', 'k', 'u', 'x', 'r', 'P', 'S', 'L', 'h', 'V':
			case 'f', 'l', 's':
				if k+1 == len(a) {
					if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
						return false
					}
					i++
				}
				k = len(a)
			default:
				return false
			}
		}
	}
	return true
}

func isDmesgLongFlagPrefix(flagName, full string, minLen int) bool {
	return len(flagName) >= minLen && strings.HasPrefix(full, flagName)
}

func isMutatingDmesgArgs(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") {
			low := strings.ToLower(a)
			flagName := low
			hasEq := false
			if eq := strings.IndexByte(low, '='); eq > 0 {
				flagName = low[:eq]
				hasEq = true
			}
			if isDmesgLongFlagPrefix(flagName, "--clear", 4) ||
				isDmesgLongFlagPrefix(flagName, "--read-clear", 5) ||
				isDmesgLongFlagPrefix(flagName, "--console-off", 12) ||
				flagName == "--console-on" ||
				isDmesgLongFlagPrefix(flagName, "--console-level", 11) {
				return true
			}
			if !hasEq && (flagName == "--facility" || flagName == "--level" || flagName == "--buffer-size" ||
				flagName == "--since" || flagName == "--until" || flagName == "--time-format" ||
				isDmesgLongFlagPrefix(flagName, "--file", 4) ||
				isDmesgLongFlagPrefix(flagName, "--kmsg-file", 4)) {
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
				}
			}
			continue
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			for k := 1; k < len(a); k++ {
				switch a[k] {
				case 'c', 'C', 'D', 'E', 'n':
					return true
				case 'f', 'l', 's', 'F', 'K':
					if k+1 == len(a) && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
						i++
					}
					k = len(a)
				}
			}
		}
	}
	return false
}

func extractDmesgAttachedFiles(args []string) []string {
	var files []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") {
			low := strings.ToLower(a)
			flagName := low
			flagVal := ""
			hasEq := false
			if eq := strings.IndexByte(a, '='); eq > 0 {
				flagName = low[:eq]
				flagVal = a[eq+1:]
				hasEq = true
			}
			if isDmesgLongFlagPrefix(flagName, "--file", 4) || isDmesgLongFlagPrefix(flagName, "--kmsg-file", 4) {
				if hasEq {
					files = append(files, flagVal)
				} else if i+1 < len(args) {
					files = append(files, args[i+1])
					i++
				}
				continue
			}
			continue
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			for k := 1; k < len(a); k++ {
				switch a[k] {
				case 'F', 'K':
					if k+1 < len(a) {
						files = append(files, a[k+1:])
					} else if i+1 < len(args) {
						files = append(files, args[i+1])
						i++
					}
					k = len(a)
				case 'f', 'l', 's', 'n':
					if k+1 == len(a) {
						i++
					}
					k = len(a)
				}
			}
		}
	}
	return files
}

func hasHighRiskDmesgInCommand(cmd string, depth int) bool {
	if depth > 4 {
		return true
	}
	if strings.TrimSpace(cmd) == "" {
		return false
	}
	segs, _, ok := tokenizeShellSegmentsForL2(cmd)
	if !ok {
		for _, cand := range deobfuscateShellCommand(cmd) {
			if reL2DmesgMutateFallback.MatchString(cand) {
				return true
			}
		}
		return false
	}
	hasShellSink := false
	for _, seg := range segs {
		vals := extractNonRedirectSegmentVals(seg)
		idx := skipWrapperTokens(vals)
		if len(extractEnvSplitStringPayloads(vals[:idx])) > 0 {
			hasShellSink = true
		}
		if idx < len(vals) {
			switch path.Base(vals[idx]) {
			case "sh", "bash", "dash", "zsh", "ash", "ksh", "su", "eval":
				hasShellSink = true
			}
		}
	}
	for _, seg := range segs {
		for _, tok := range seg {
			for _, frag := range tok.cmdSubstFragments {
				if hasHighRiskDmesgInCommand(frag, depth+1) {
					return true
				}
			}
			if hasShellSink && strings.Contains(strings.ToLower(tok.val), "dmesg") && tok.val != cmd {
				if hasHighRiskDmesgInCommand(tok.val, depth+1) {
					return true
				}
			}
		}
		vals := extractNonRedirectSegmentVals(seg)
		idx := skipWrapperTokens(vals)
		for _, payload := range extractEnvSplitStringPayloads(vals[:idx]) {
			if hasHighRiskDmesgInCommand(payload, depth+1) {
				return true
			}
		}
		if idx >= len(vals) {
			continue
		}
		bin := path.Base(vals[idx])
		args := vals[idx+1:]
		switch bin {
		case "dmesg":
			if isMutatingDmesgArgs(args) {
				return true
			}
		case "echo", "printf":
			if hasShellSink && len(args) > 0 {
				joined := strings.Join(args, " ")
				if strings.Contains(strings.ToLower(joined), "dmesg") {
					if joined != cmd && hasHighRiskDmesgInCommand(joined, depth+1) {
						return true
					}
					for j, a := range args {
						if path.Base(a) == "dmesg" {
							if isMutatingDmesgArgs(args[j+1:]) {
								return true
							}
							sub := strings.Join(args[j:], " ")
							if sub != cmd && hasHighRiskDmesgInCommand(sub, depth+1) {
								return true
							}
						}
					}
				}
			}
		case "sh", "bash", "dash", "zsh", "ash", "ksh", "su":
			hasInlineFlag := false
			afterDashDash := false
			for i := 0; i < len(args); i++ {
				a := args[i]
				if !afterDashDash {
					if a == "--" {
						afterDashDash = true
						continue
					}
					if hasBundledShortFlag(a, 'c') || (bin == "su" && a == "--command") {
						hasInlineFlag = true
						continue
					}
					if bin == "su" && strings.HasPrefix(a, "--command=") {
						if hasHighRiskDmesgInCommand(a[len("--command="):], depth+1) {
							return true
						}
						continue
					}
					if hasInlineFlag && strings.HasPrefix(a, "-") && a != "-" {
						if a == "-o" && i+1 < len(args) {
							i++
						}
						continue
					}
				}
				if hasInlineFlag && hasHighRiskDmesgInCommand(a, depth+1) {
					return true
				}
			}
		case "eval":
			if len(args) > 0 && hasHighRiskDmesgInCommand(strings.Join(args, " "), depth+1) {
				return true
			}
		}
	}
	return false
}

func extractNonRedirectSegmentVals(seg []shellL2Token) []string {
	vals := make([]string, 0, len(seg))
	for _, tok := range seg {
		if !tok.isRedirectTarget {
			vals = append(vals, tok.val)
		}
	}
	return vals
}

func hasDangerousMetadataPipeSink(segs [][]shellL2Token) bool {
	for _, seg := range segs {
		vals := extractNonRedirectSegmentVals(seg)
		idx := skipWrapperTokens(vals)
		if len(extractEnvSplitStringPayloads(vals[:idx])) > 0 {
			return true
		}
		for i, v := range vals {
			if v == "{" || v == "}" {
				return true
			}
			if i <= idx && path.Base(strings.Trim(v, `"'`)) == "busybox" {
				return true
			}
		}
		if idx >= len(vals) {
			continue
		}
		bin := path.Base(strings.TrimLeft(vals[idx], "{"))
		args := vals[idx+1:]
		switch bin {
		case "xargs", "parallel", "sh", "bash", "dash", "zsh", "ash", "ksh", "su", "eval",
			"exec", "source", ".", "python", "python3", "perl", "ruby", "node", "php", "lua",
			"awk", "gawk", "mawk", "nawk", "while", "until", "for", "read", "coproc", "busybox":
			return true
		case "sed":
			scriptArgs, attachedFiles := extractSedScriptArgs(args)
			if len(attachedFiles) > 0 || len(scriptArgs) == 0 {
				return true
			}
			for _, a := range args {
				if a == "-f" || a == "--file" || strings.HasPrefix(a, "--file=") || hasBundledShortFlag(a, 'f') {
					return true
				}
			}
			for _, expr := range scriptArgs {
				if !isBenignSedSubstitutionExpr(expr) {
					return true
				}
			}
		}
	}
	return false
}

func hasSensitivePathInCommand(cmd string, depth int) bool {
	if depth > 4 {
		return true
	}
	if strings.TrimSpace(cmd) == "" {
		return false
	}
	segs, hasSubst, ok := tokenizeShellSegmentsForL2(cmd)
	if !ok {
		for _, cand := range deobfuscateShellCommand(cmd) {
			for _, tok := range looseShellTokens(cand) {
				if isSensitivePathToken(tok) {
					return true
				}
			}
		}
		return false
	}
	allowMetadataGlob := depth == 0 && !hasSubst && !hasDangerousMetadataPipeSink(segs)
	for _, seg := range segs {
		if hasSensitivePathInSegment(seg, depth, allowMetadataGlob) {
			return true
		}
	}
	return false
}

func hasSensitivePathInSegment(seg []shellL2Token, depth int, allowMetadataGlob bool) bool {
	if len(seg) == 0 {
		return false
	}
	vals := make([]string, 0, len(seg))
	for _, tok := range seg {
		for _, frag := range tok.cmdSubstFragments {
			if hasSensitivePathInCommand(frag, depth+1) {
				return true
			}
		}
		if tok.isRedirectTarget {
			if hasSensitiveTokenOrSubtokens(tok.val) {
				return true
			}
			continue
		}
		vals = append(vals, tok.val)
	}
	if len(vals) == 0 {
		return false
	}
	idx := skipWrapperTokens(vals)
	for _, payload := range extractEnvSplitStringPayloads(vals[:idx]) {
		if hasSensitivePathInCommand(payload, depth+1) {
			return true
		}
	}
	for i := 0; i < idx && i < len(vals); i++ {
		if hasSensitiveTokenOrSubtokens(vals[i]) {
			return true
		}
	}
	if idx >= len(vals) {
		return false
	}
	binTok := vals[idx]
	if hasSensitiveTokenOrSubtokens(binTok) {
		return true
	}
	bin := path.Base(binTok)
	args := vals[idx+1:]

	switch bin {
	case "sh", "bash", "dash", "zsh", "ash", "ksh", "su":
		hasInlineFlag := false
		afterDashDash := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			if !afterDashDash {
				if a == "--" {
					afterDashDash = true
					continue
				}
				if hasBundledShortFlag(a, 'c') || (bin == "su" && a == "--command") {
					hasInlineFlag = true
					continue
				}
				if bin == "su" && strings.HasPrefix(a, "--command=") {
					if hasSensitivePathInCommand(a[len("--command="):], depth+1) {
						return true
					}
					continue
				}
				if hasInlineFlag && strings.HasPrefix(a, "-") && a != "-" {
					if a == "-o" && i+1 < len(args) {
						i++
					}
					continue
				}
			}
			if hasInlineFlag {
				if hasSensitivePathInCommand(a, depth+1) {
					return true
				}
			}
		}
	case "eval":
		if len(args) > 0 && hasSensitivePathInCommand(strings.Join(args, " "), depth+1) {
			return true
		}
	case "find":
		patArgs, startPaths, attachedFiles, hasUnsafeAction, _ := extractFindArgs(args)
		for _, fp := range attachedFiles {
			if hasSensitiveTokenOrSubtokens(fp) {
				return true
			}
		}
		for _, sp := range startPaths {
			if isSensitiveFindStartPath(sp, false) {
				return true
			}
		}
		for i, a := range args {
			if !hasUnsafeAction && allowMetadataGlob {
				if pat, isPat := patArgs[i]; isPat {
					if isSensitiveFindPattern(pat) {
						return true
					}
					continue
				}
			}
			if hasSensitiveTokenOrSubtokens(a) {
				return true
			}
		}
		return false
	case "ls", "stat", "readlink":
		for _, a := range args {
			if allowMetadataGlob && isSafeMetadataPrefixedGlob(a) {
				continue
			}
			if hasSensitiveTokenOrSubtokens(a) {
				return true
			}
		}
		return false
	case "dmesg":
		for _, fp := range extractDmesgAttachedFiles(args) {
			if hasSensitiveTokenOrSubtokens(fp) {
				return true
			}
		}
	case "sed":
		scriptArgs, attachedFiles := extractSedScriptArgs(args)
		for _, fp := range attachedFiles {
			if hasSensitiveTokenOrSubtokens(fp) {
				return true
			}
		}
		for i, a := range args {
			if expr, isScript := scriptArgs[i]; isScript {
				if isBenignSedSubstitutionExpr(expr) {
					continue
				}
				if hasSensitivePathInNonBenignSedScript(expr) || hasSensitiveTokenOrSubtokens(a) {
					return true
				}
				continue
			}
			if hasSensitiveTokenOrSubtokens(a) {
				return true
			}
		}
		return false
	case "grep", "egrep", "fgrep", "rg":
		patArgs, attachedFiles := extractGrepPatternArgs(bin, args)
		for _, fp := range attachedFiles {
			if hasSensitiveTokenOrSubtokens(fp) {
				return true
			}
		}
		for i, a := range args {
			if pat, isPat := patArgs[i]; isPat {
				if isSensitivePathTokenWithGlob(pat, false) {
					return true
				}
				continue
			}
			if hasSensitiveTokenOrSubtokens(a) {
				return true
			}
		}
		return false
	}

	for _, a := range args {
		if hasSensitiveTokenOrSubtokens(a) {
			return true
		}
	}
	return false
}

// tokenizeShellSegmentsForL2 splits a shell command into quote-aware command segments
// while unwrapping single/double quotes and unquoted backslash escapes (e.g. /et'c'/sha'd'ow
// -> /etc/shadow). Returns (nil, false) on unbalanced quotes so callers fail closed.
func tokenizeShellSegmentsForL2(raw string) ([][]shellL2Token, bool, bool) {
	var segments [][]shellL2Token
	var curSeg []shellL2Token
	var curTok strings.Builder
	var curSubst []string
	inTok := false
	nextIsRedirect := false
	hasSubst := false

	flushTok := func() {
		if inTok {
			if len(curSubst) > 0 {
				hasSubst = true
			}
			curSeg = append(curSeg, shellL2Token{
				val:               curTok.String(),
				isRedirectTarget:  nextIsRedirect,
				cmdSubstFragments: curSubst,
			})
			curTok.Reset()
			curSubst = nil
			inTok = false
			nextIsRedirect = false
		}
	}
	flushSeg := func() {
		flushTok()
		nextIsRedirect = false
		if len(curSeg) > 0 {
			segments = append(segments, curSeg)
			curSeg = nil
		}
	}

	n := len(raw)
	i := 0
	for i < n {
		ch := raw[i]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			flushTok()
			i++
			continue
		}
		if ch == '\n' || ch == ';' || ch == '|' || ch == '(' || ch == ')' || ch == '`' {
			if ch == '`' {
				hasSubst = true
			}
			flushSeg()
			i++
			continue
		}
		if ch == '&' {
			if i+1 < n && raw[i+1] == '>' {
				flushTok()
				i += 2
				if i < n && raw[i] == '>' {
					i++
				}
				nextIsRedirect = true
				continue
			}
			flushSeg()
			i++
			continue
		}
		if ch == '$' && i+1 < n && raw[i+1] == '(' {
			hasSubst = true
			flushSeg()
			i += 2
			continue
		}
		if ch == '$' && i+1 < n && raw[i+1] == '\'' {
			inTok = true
			i += 2
			closed := false
			for i < n {
				c := raw[i]
				if c == '\'' {
					closed = true
					i++
					break
				}
				if c == '\\' {
					if i+1 >= n {
						return nil, false, false
					}
					decoded, nextIdx, ok := decodeANSICEscape(raw, i)
					if !ok {
						return nil, false, false
					}
					curTok.WriteString(decoded)
					i = nextIdx
					continue
				}
				curTok.WriteByte(c)
				i++
			}
			if !closed {
				return nil, false, false
			}
			continue
		}
		if ch == '$' && i+1 < n && raw[i+1] == '"' {
			i++
			ch = '"'
		}
		if !inTok && ch >= '0' && ch <= '9' && i+1 < n && (raw[i+1] == '<' || raw[i+1] == '>') {
			i++
			continue
		}
		if ch == '<' || ch == '>' {
			flushTok()
			if i+1 < n && (raw[i+1] == '(') {
				hasSubst = true
				i += 2
				flushSeg()
				continue
			}
			for i < n && (raw[i] == '<' || raw[i] == '>') {
				i++
			}
			if i < n && raw[i] == '&' {
				i++
			}
			nextIsRedirect = true
			continue
		}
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
				return nil, false, false
			}
			continue
		}
		if ch == '"' {
			inTok = true
			i++
			closed := false
			for i < n {
				c := raw[i]
				if c == '\\' {
					if i+1 >= n {
						return nil, false, false
					}
					nxt := raw[i+1]
					if nxt == '\n' {
						i += 2
						continue
					}
					if nxt == '"' || nxt == '\\' || nxt == '$' || nxt == '`' {
						curTok.WriteByte(nxt)
					} else {
						curTok.WriteByte('\\')
						curTok.WriteByte(nxt)
					}
					i += 2
					continue
				}
				if c == '`' {
					start := i + 1
					i++
					end := -1
					for i < n {
						if raw[i] == '\\' && i+1 < n {
							i += 2
							continue
						}
						if raw[i] == '`' {
							end = i
							i++
							break
						}
						i++
					}
					if end < 0 {
						return nil, false, false
					}
					frag := raw[start:end]
					curSubst = append(curSubst, frag)
					curTok.WriteByte('`')
					curTok.WriteString(frag)
					curTok.WriteByte('`')
					continue
				}
				if c == '$' && i+1 < n && raw[i+1] == '(' {
					start := i + 2
					i += 2
					depth := 1
					end := -1
					for i < n {
						if raw[i] == '\\' && i+1 < n {
							i += 2
							continue
						}
						if raw[i] == '\'' {
							i++
							for i < n && raw[i] != '\'' {
								i++
							}
							if i < n {
								i++
							}
							continue
						}
						if raw[i] == '(' {
							depth++
						} else if raw[i] == ')' {
							depth--
							if depth == 0 {
								end = i
								i++
								break
							}
						}
						i++
					}
					if end < 0 {
						return nil, false, false
					}
					frag := raw[start:end]
					curSubst = append(curSubst, frag)
					curTok.WriteString("$(")
					curTok.WriteString(frag)
					curTok.WriteByte(')')
					continue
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
				return nil, false, false
			}
			continue
		}
		if ch == '\\' {
			if i+1 >= n {
				return nil, false, false
			}
			if raw[i+1] == '\n' {
				i += 2
				continue
			}
			inTok = true
			curTok.WriteByte(raw[i+1])
			i += 2
			continue
		}
		inTok = true
		curTok.WriteByte(ch)
		i++
	}
	flushSeg()
	return segments, hasSubst, true
}

func decodeANSICEscape(raw string, i int) (string, int, bool) {
	n := len(raw)
	if i+1 >= n {
		return "", 0, false
	}
	esc := raw[i+1]
	switch esc {
	case '\'', '"', '\\', '?':
		return string(esc), i + 2, true
	case 'a':
		return "\a", i + 2, true
	case 'b':
		return "\b", i + 2, true
	case 'f':
		return "\f", i + 2, true
	case 'n':
		return "\n", i + 2, true
	case 'r':
		return "\r", i + 2, true
	case 't':
		return "\t", i + 2, true
	case 'v':
		return "\v", i + 2, true
	case 'e', 'E':
		return "\x1b", i + 2, true
	case 'x':
		j := i + 2
		for j < n && j < i+4 && isHexDigit(raw[j]) {
			j++
		}
		if j == i+2 {
			return "", 0, false
		}
		val, err := strconv.ParseUint(raw[i+2:j], 16, 8)
		if err != nil {
			return "", 0, false
		}
		return string(byte(val)), j, true
	case 'u', 'U':
		maxHex := 4
		if esc == 'U' {
			maxHex = 8
		}
		j := i + 2
		for j < n && j < i+2+maxHex && isHexDigit(raw[j]) {
			j++
		}
		if j == i+2 {
			return "", 0, false
		}
		val, err := strconv.ParseUint(raw[i+2:j], 16, 32)
		if err != nil {
			return "", 0, false
		}
		return string(rune(val)), j, true
	case '0', '1', '2', '3', '4', '5', '6', '7':
		j := i + 1
		for j < n && j < i+4 && raw[j] >= '0' && raw[j] <= '7' {
			j++
		}
		val, err := strconv.ParseUint(raw[i+1:j], 8, 8)
		if err != nil {
			return "", 0, false
		}
		return string(byte(val)), j, true
	case 'c':
		return "", 0, false
	default:
		return "\\" + string(esc), i + 2, true
	}
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func extractSedScriptArgs(args []string) (map[int]string, []string) {
	out := make(map[int]string)
	var attachedFiles []string
	hasExplicit := false
	firstPosIdx := -1
	afterDashDash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !afterDashDash {
			if a == "--" {
				afterDashDash = true
				continue
			}
			if a == "-e" || a == "--expression" {
				hasExplicit = true
				if i+1 < len(args) {
					out[i+1] = args[i+1]
					i++
				}
				continue
			}
			if strings.HasPrefix(a, "--expression=") {
				hasExplicit = true
				out[i] = a[len("--expression="):]
				continue
			}
			if a == "-f" || a == "--file" {
				hasExplicit = true
				if i+1 < len(args) {
					i++
				}
				continue
			}
			if strings.HasPrefix(a, "--file=") {
				hasExplicit = true
				attachedFiles = append(attachedFiles, a[len("--file="):])
				continue
			}
			if a == "-l" || a == "--line-length" {
				if i+1 < len(args) {
					i++
				}
				continue
			}
			if strings.HasPrefix(a, "--") {
				continue
			}
			if strings.HasPrefix(a, "-") && a != "-" {
				for k := 1; k < len(a); k++ {
					switch a[k] {
					case 'e':
						hasExplicit = true
						if k+1 < len(a) {
							out[i] = a[k+1:]
						} else if i+1 < len(args) {
							out[i+1] = args[i+1]
							i++
						}
						k = len(a)
					case 'f':
						hasExplicit = true
						if k+1 < len(a) {
							attachedFiles = append(attachedFiles, a[k+1:])
						} else if i+1 < len(args) {
							i++
						}
						k = len(a)
					case 'l':
						if k+1 == len(a) && i+1 < len(args) {
							i++
						}
						k = len(a)
					case 'i':
						k = len(a)
					}
				}
				continue
			}
		}
		if firstPosIdx < 0 {
			firstPosIdx = i
		}
	}
	if !hasExplicit && firstPosIdx >= 0 {
		out[firstPosIdx] = args[firstPosIdx]
	}
	return out, attachedFiles
}

func extractGrepPatternArgs(bin string, args []string) (map[int]string, []string) {
	out := make(map[int]string)
	var attachedFiles []string
	hasExplicit := false
	firstPosIdx := -1
	afterDashDash := false
	isRG := bin == "rg"
	isValShort := func(ch byte) bool {
		switch ch {
		case 'm', 'A', 'B', 'C':
			return true
		case 'd', 'D':
			return !isRG
		case 'g', 't', 'T', 'j', 'M':
			return isRG
		default:
			return false
		}
	}
	isLongValFlag := func(a string) bool {
		switch a {
		case "--max-count", "--after-context", "--before-context", "--context":
			return true
		}
		if isRG {
			switch a {
			case "--ignore-file", "--glob", "--iglob", "--type", "--type-not",
				"--threads", "--max-columns", "--max-depth", "--max-filesize",
				"--pre", "--pre-glob", "--encoding", "--replace", "--path-separator",
				"--sort", "--sortr", "--engine":
				return true
			}
			return false
		}
		switch a {
		case "--exclude-from", "--directories", "--devices", "--binary-files",
			"--label", "--include", "--exclude", "--exclude-dir":
			return true
		}
		return false
	}
	isRGColorMode := func(v string) bool {
		switch strings.ToLower(v) {
		case "never", "auto", "always", "ansi":
			return true
		default:
			return false
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !afterDashDash {
			if a == "--" {
				afterDashDash = true
				continue
			}
			if a == "-e" || a == "--regexp" {
				hasExplicit = true
				if i+1 < len(args) {
					out[i+1] = args[i+1]
					i++
				}
				continue
			}
			if strings.HasPrefix(a, "--regexp=") {
				hasExplicit = true
				out[i] = a[len("--regexp="):]
				continue
			}
			if a == "-f" || a == "--file" {
				hasExplicit = true
				if i+1 < len(args) {
					i++
				}
				continue
			}
			if strings.HasPrefix(a, "--file=") {
				hasExplicit = true
				attachedFiles = append(attachedFiles, a[len("--file="):])
				continue
			}
			if isRG && a == "--color" && i+1 < len(args) && isRGColorMode(args[i+1]) {
				i++
				continue
			}
			if isLongValFlag(a) {
				if i+1 < len(args) {
					i++
				}
				continue
			}
			if strings.HasPrefix(a, "--") {
				continue
			}
			if strings.HasPrefix(a, "-") && a != "-" {
				for k := 1; k < len(a); k++ {
					if a[k] == 'e' {
						hasExplicit = true
						if k+1 < len(a) {
							out[i] = a[k+1:]
						} else if i+1 < len(args) {
							out[i+1] = args[i+1]
							i++
						}
						break
					}
					if a[k] == 'f' {
						hasExplicit = true
						if k+1 < len(a) {
							attachedFiles = append(attachedFiles, a[k+1:])
						} else if i+1 < len(args) {
							i++
						}
						break
					}
					if isValShort(a[k]) {
						if isRG && a[k] == 'g' && k+1 < len(a) {
							attachedFiles = append(attachedFiles, a[k+1:])
						} else if k+1 == len(a) && i+1 < len(args) {
							i++
						}
						break
					}
				}
				continue
			}
		}
		if firstPosIdx < 0 {
			firstPosIdx = i
		}
	}
	if !hasExplicit && firstPosIdx >= 0 {
		out[firstPosIdx] = args[firstPosIdx]
	}
	return out, attachedFiles
}

func stripSedLeadingAddress(cl string) string {
	s := strings.TrimSpace(cl)
	for pass := 0; pass < 2; pass++ {
		s = strings.TrimLeft(s, "0123456789$ \t")
		if len(s) > 1 && s[0] == '/' {
			j := 1
			for j < len(s) {
				if s[j] == '\\' && j+1 < len(s) {
					j += 2
					continue
				}
				if s[j] == '/' {
					s = s[j+1:]
					break
				}
				j++
			}
		} else if len(s) > 2 && s[0] == '\\' && s[1] > ' ' {
			delim := s[1]
			j := 2
			for j < len(s) {
				if s[j] == '\\' && j+1 < len(s) {
					j += 2
					continue
				}
				if s[j] == delim {
					s = s[j+1:]
					break
				}
				j++
			}
		}
		s = strings.TrimLeft(s, " \t")
		if len(s) > 0 && s[0] == ',' {
			s = s[1:]
			continue
		}
		break
	}
	return strings.TrimLeft(s, "! \t")
}

func hasSensitivePathInNonBenignSedScript(script string) bool {
	if hasSensitiveTokenOrSubtokens(script) {
		return true
	}
	clauses := strings.FieldsFunc(script, func(r rune) bool {
		return r == ';' || r == '\n'
	})
	for _, rawClause := range clauses {
		cl := strings.TrimSpace(strings.Trim(rawClause, "{}"))
		if cl == "" {
			continue
		}
		if hasSensitiveTokenOrSubtokens(cl) {
			return true
		}
		trimmed := stripSedLeadingAddress(cl)
		if len(trimmed) > 1 {
			switch trimmed[0] {
			case 'r', 'R', 'w', 'W':
				target := strings.TrimSpace(trimmed[1:])
				if target != "" && hasSensitiveTokenOrSubtokens(target) {
					return true
				}
			case 's':
				if target := extractSedSubstWriteTarget(trimmed); target != "" && hasSensitiveTokenOrSubtokens(target) {
					return true
				}
			}
		}
	}
	return false
}

func extractSedSubstWriteTarget(s string) string {
	if len(s) < 4 || s[0] != 's' {
		return ""
	}
	delim := s[1]
	if delim <= ' ' || delim == '\\' {
		return ""
	}
	i := 2
	n := len(s)
	inBracket := false
	delims := 0
	for i < n && delims < 2 {
		c := s[i]
		if c == '\\' && !inBracket && i+1 < n {
			i += 2
			continue
		}
		if delims == 0 {
			if inBracket {
				if c == ']' {
					inBracket = false
				}
				i++
				continue
			}
			if c == '[' {
				inBracket = true
				i++
				if i < n && s[i] == '^' {
					i++
				}
				if i < n && s[i] == ']' {
					i++
				}
				continue
			}
		}
		if c == delim {
			delims++
		}
		i++
	}
	if delims < 2 || i >= n {
		return ""
	}
	flags := s[i:]
	for j := 0; j < len(flags); j++ {
		if flags[j] == 'w' || flags[j] == 'W' {
			return strings.TrimSpace(flags[j+1:])
		}
	}
	return ""
}

func isBenignSedSubstitutionExpr(expr string) bool {
	s := strings.TrimSpace(expr)
	if s == "" || strings.Contains(s, "..") {
		return false
	}
	low := strings.ToLower(strings.ReplaceAll(s, "\\", "/"))
	for _, marker := range []string{
		"/etc/shadow", "/etc/gshadow", "/etc/passwd", "/etc/sudoers",
		"/etc/pam.d", "/etc/cron", "/var/spool/cron", "sshd_config",
		"authorized_keys", "/.ssh", "id_rsa", "id_ed25519",
		"vault.key", "master.key", "private.key", "routehelm.db",
		"/.routehelm", "/proc/", "/.aws", "/.kube", "/.gnupg", ".env",
	} {
		if strings.Contains(low, marker) {
			return false
		}
	}
	if isSensitivePathTokenWithGlob(s, false) {
		return false
	}
	count := 0
	for len(s) > 0 {
		s = strings.TrimLeft(s, " \t")
		if s == "" {
			break
		}
		next, ok := parseSingleSedSubst(s)
		if !ok {
			return false
		}
		count++
		if next >= len(s) {
			break
		}
		if s[next] != ';' {
			return false
		}
		s = s[next+1:]
	}
	return count > 0
}

func parseSingleSedSubst(s string) (int, bool) {
	if len(s) < 4 || s[0] != 's' {
		return 0, false
	}
	delim := s[1]
	if delim <= ' ' || delim == '\\' || delim == '\n' || delim == '\r' || delim == '\'' || delim == '"' || delim == ';' || delim == '[' || delim == ']' {
		return 0, false
	}
	i := 2
	n := len(s)
	inBracket := false
	foundPatEnd := false
	for i < n {
		c := s[i]
		if c == '\n' || c == '\r' {
			return 0, false
		}
		if c == '\\' && !inBracket {
			if i+1 >= n {
				return 0, false
			}
			i += 2
			continue
		}
		if inBracket {
			if c == '[' && i+1 < n && (s[i+1] == ':' || s[i+1] == '.' || s[i+1] == '=') {
				closeTag := s[i+1]
				j := i + 2
				if closeTag == ':' {
					for j < n && j < i+2+16 && s[j] >= 'a' && s[j] <= 'z' {
						j++
					}
					if j == i+2 || j+1 >= n || s[j] != ':' || s[j+1] != ']' {
						return 0, false
					}
					i = j + 2
					continue
				}
				for j < n && j < i+2+2 {
					ch := s[j]
					if ch <= ' ' || ch == '\n' || ch == '\r' || ch == ';' || ch == ']' || ch == '[' || ch == '\\' || ch == delim || ch == closeTag {
						break
					}
					j++
				}
				if j == i+2 || j+1 >= n || s[j] != closeTag || s[j+1] != ']' {
					return 0, false
				}
				i = j + 2
				continue
			}
			if c == ']' {
				inBracket = false
			}
			i++
			continue
		}
		if c == '[' {
			inBracket = true
			i++
			if i < n && s[i] == '^' {
				i++
			}
			if i < n && s[i] == ']' {
				i++
			}
			continue
		}
		if c == delim {
			foundPatEnd = true
			i++
			break
		}
		i++
	}
	if !foundPatEnd || inBracket {
		return 0, false
	}
	foundReplEnd := false
	for i < n {
		c := s[i]
		if c == '\n' || c == '\r' {
			return 0, false
		}
		if c == '\\' {
			if i+1 >= n {
				return 0, false
			}
			i += 2
			continue
		}
		if c == delim {
			foundReplEnd = true
			i++
			break
		}
		i++
	}
	if !foundReplEnd {
		return 0, false
	}
	for i < n {
		c := s[i]
		if c == ';' {
			return i, true
		}
		if c == 'g' || c == 'i' || c == 'I' || c == 'p' || (c >= '0' && c <= '9') {
			i++
			continue
		}
		return 0, false
	}
	return i, true
}

var findSensitivePatternKeywords = []string{
	"shadow", "gshadow", "passwd", "sudoers", "sshd_config", "authorized_keys",
	"id_rsa", "id_ed2551", "id_ecdsa", "id_dsa",
	"vault.key", "master.key", "private.key", "secret.key",
	"routehelm", ".ssh", ".aws", ".kube", ".gnupg", ".env",
	"netrc", "pgpass", "bash_history", "zsh_history",
}

var findSensitiveExactFilenames = []string{
	"shadow", "gshadow", "passwd", "sudoers", "sshd_config", "authorized_keys",
	"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa",
	".env", "vault.key", "master.key", "private.key", "secret.key", "routehelm.db",
}

func extractFindArgs(args []string) (map[int]string, []string, []string, bool, bool) {
	patArgs := make(map[int]string)
	var startPaths []string
	var attachedFiles []string
	hasUnsafeAction := false
	safeReadOnly := true

	i := 0
	for i < len(args) {
		a := args[i]
		switch a {
		case "-H", "-L", "-P", "-O0", "-O1", "-O2", "-O3":
			i++
			continue
		case "-D":
			if i+1 >= len(args) {
				safeReadOnly = false
				return patArgs, startPaths, attachedFiles, hasUnsafeAction, false
			}
			i += 2
			continue
		}
		break
	}

	for i < len(args) {
		a := args[i]
		if a == "(" || a == ")" || a == "!" || a == "," || strings.HasPrefix(a, "-") {
			break
		}
		startPaths = append(startPaths, a)
		i++
	}

	for ; i < len(args); i++ {
		a := args[i]
		if a == "-files0-from" || a == "--files0-from" {
			safeReadOnly = false
			if i+1 < len(args) {
				attachedFiles = append(attachedFiles, args[i+1])
				i++
			}
			continue
		}
		if strings.HasPrefix(a, "-files0-from=") {
			safeReadOnly = false
			attachedFiles = append(attachedFiles, a[len("-files0-from="):])
			continue
		}
		if strings.HasPrefix(a, "--files0-from=") {
			safeReadOnly = false
			attachedFiles = append(attachedFiles, a[len("--files0-from="):])
			continue
		}
		switch a {
		case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
			hasUnsafeAction = true
			safeReadOnly = false
			continue
		case "-name", "-iname", "-path", "-ipath", "-wholename", "-iwholename", "-regex", "-iregex", "-lname", "-ilname", "-printf":
			if i+1 < len(args) {
				patArgs[i+1] = args[i+1]
				i++
			} else {
				safeReadOnly = false
			}
			continue
		case "-newer", "-anewer", "-cnewer", "-samefile":
			if i+1 < len(args) {
				i++
			} else {
				safeReadOnly = false
			}
			continue
		case "-maxdepth", "-mindepth", "-type", "-xtype", "-size", "-mtime", "-mmin",
			"-atime", "-amin", "-ctime", "-cmin", "-used", "-perm", "-user", "-uid",
			"-group", "-gid", "-inum", "-links", "-fstype", "-regextype", "-context":
			if i+1 < len(args) {
				i++
			} else {
				safeReadOnly = false
			}
			continue
		case "(", ")", "!", ",", "-not", "-a", "-and", "-o", "-or",
			"-xdev", "-mount", "-depth", "-d", "-daystart", "-follow",
			"-ignore_readdir_race", "-noignore_readdir_race", "-noleaf", "-nowarn", "-warn",
			"-empty", "-readable", "-writable", "-executable", "-nouser", "-nogroup",
			"-true", "-false", "-prune", "-quit", "-print", "-print0", "-ls",
			"-help", "--help", "-version", "--version":
			continue
		default:
			if len(a) == 8 && strings.HasPrefix(a, "-newer") {
				if i+1 < len(args) {
					i++
				} else {
					safeReadOnly = false
				}
				continue
			}
			safeReadOnly = false
		}
	}

	return patArgs, startPaths, attachedFiles, hasUnsafeAction, safeReadOnly
}

func isSensitiveFindStartPath(raw string, strictL0 bool) bool {
	if hasSensitiveTokenOrSubtokens(raw) {
		return true
	}
	tok := strings.Trim(strings.TrimSpace(raw), `"'`)
	if tok == "" {
		return false
	}
	clean := path.Clean(strings.ReplaceAll(strings.ToLower(tok), "\\", "/"))
	if clean == "/etc/ssh" || strings.HasPrefix(clean, "/etc/ssh/") ||
		clean == "/etc/ssl" || strings.HasPrefix(clean, "/etc/ssl/") ||
		clean == "/etc/pki" || strings.HasPrefix(clean, "/etc/pki/") ||
		clean == "/etc/security" || strings.HasPrefix(clean, "/etc/security/") {
		return true
	}
	if strictL0 && (clean == "/proc" || strings.HasPrefix(clean, "/proc/")) {
		return true
	}
	return false
}

func isSensitiveFindPattern(raw string) bool {
	if isSensitivePathTokenWithGlob(raw, false) {
		return true
	}
	tok := strings.Trim(strings.TrimSpace(raw), `"'`)
	if tok == "" {
		return false
	}
	low := strings.ToLower(strings.ReplaceAll(tok, "\\", "/"))
	clean := path.Clean(low)
	base := path.Base(clean)
	if !hasShellGlobWildcard(low) {
		return false
	}
	for _, kw := range findSensitivePatternKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	if strings.ContainsAny(base, "?[") && !strings.HasPrefix(base, "*") {
		for _, sens := range findSensitiveExactFilenames {
			if matched, err := path.Match(base, sens); err == nil && matched {
				return true
			}
		}
	}
	dir := path.Dir(clean)
	if dir != "." && dir != "/" && dir != "*" && !strings.HasPrefix(dir, "*/") && strings.ContainsAny(dir, "?[") {
		return true
	}
	return false
}
