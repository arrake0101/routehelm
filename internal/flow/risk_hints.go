package flow

const (
	hintCurlPipe uint32 = 1 << iota
	hintDiskDestroy
	hintPowerReboot
	hintFirewallWipe
	hintAuthTamper
	hintRm
	hintInlineInterp
	hintEval
	hintBase64Pipe
	hintNetShell
	hintSensitive
	hintNetUpload
	hintSecretInShell
	hintInlineShellCmd
	hintQuoteOrSlash

	hintAll uint32 = (1 << 15) - 1
)

var asciiWordLower = func() [256]byte {
	var tbl [256]byte
	for c := byte('a'); c <= 'z'; c++ {
		tbl[c] = c
	}
	for c := byte('A'); c <= 'Z'; c++ {
		tbl[c] = c + ('a' - 'A')
	}
	for c := byte('0'); c <= '9'; c++ {
		tbl[c] = c
	}
	tbl['_'] = '_'
	return tbl
}()

func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func isRE2Space(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func equalFoldASCII(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if asciiLower(s[i]) != lower[i] {
			return false
		}
	}
	return true
}

func hasPrefixFoldASCII(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	return equalFoldASCII(s[:len(lowerPrefix)], lowerPrefix)
}

func hasSuffixFoldASCII(s, lowerSuffix string) bool {
	if len(s) < len(lowerSuffix) {
		return false
	}
	return equalFoldASCII(s[len(s)-len(lowerSuffix):], lowerSuffix)
}

func containsFoldASCII(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lowerNeedle[0]
	firstUp := first
	if first >= 'a' && first <= 'z' {
		firstUp = first - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != first && c != firstUp {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			if asciiLower(s[i+j]) != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func isShellInlineFlagAt(s string, pos int) bool {
	n := len(s)
	k := pos
	for k < n && isRE2Space(s[k]) {
		k++
	}
	if k == pos || k >= n || s[k] != '-' {
		return false
	}
	k++
	letterStart := k
	for k < n && ((s[k] >= 'a' && s[k] <= 'z') || (s[k] >= 'A' && s[k] <= 'Z')) {
		k++
	}
	if k == letterStart || (s[k-1] != 'c' && s[k-1] != 'C') {
		return false
	}
	return k < n && isRE2Space(s[k])
}

func hasInit06At(s string, pos int) bool {
	n := len(s)
	k := pos
	for k < n && isRE2Space(s[k]) {
		k++
	}
	return k > pos && k < n && (s[k] == '0' || s[k] == '6')
}

func scanShellHints(s string) uint32 {
	var hints uint32
	var (
		hasGT           bool
		hasPipe         bool
		hasDash         bool
		hasDevSlash     bool
		hasTcpUdpSlash  bool
		hasDD           bool
		hasOfEq         bool
		hasFind         bool
		hasDeleteOrExec bool
		hasSystemctl    bool
		hasStopDisMask  bool
		hasSSH          bool
		hasZpool        bool
		hasDestroy      bool
		hasInterp       bool
		hasBase64       bool
	)

	n := len(s)
	i := 0
	for i < n {
		c := s[i]
		firstLow := asciiWordLower[c]
		if firstLow == 0 {
			switch c {
			case '\\', '\'', '"':
				hints |= hintQuoteOrSlash
			case '>':
				hasGT = true
			case '|':
				hasPipe = true
			case '-':
				hasDash = true
			case 0xC5:
				// U+017F (ſ) case-folds to 's' under RE2 (?i).
				if i+1 < n && s[i+1] == 0xBF {
					return hintAll
				}
			case 0xE2:
				// U+212A (K) case-folds to 'k' under RE2 (?i) and strings.ToLower.
				if i+2 < n && s[i+1] == 0x84 && s[i+2] == 0xAA {
					return hintAll
				}
			}
			i++
			continue
		}

		start := i
		hasUnderscore := firstLow == '_'
		i++
		for i < n {
			wl := asciiWordLower[s[i]]
			if wl == 0 {
				break
			}
			if wl == '_' {
				hasUnderscore = true
			}
			i++
		}
		end := i
		word := s[start:end]
		wlen := end - start

		switch wlen {
		case 2:
			switch firstLow {
			case 'r':
				if asciiWordLower[s[start+1]] == 'm' {
					hints |= hintRm
				}
			case 's':
				if asciiWordLower[s[start+1]] == 'h' && isShellInlineFlagAt(s, end) {
					hints |= hintInlineShellCmd
				}
			case 'd':
				if asciiWordLower[s[start+1]] == 'd' {
					hasDD = true
				}
			case 'o':
				if asciiWordLower[s[start+1]] == 'f' && end < n && s[end] == '=' {
					hasOfEq = true
				}
			case 'n':
				if asciiWordLower[s[start+1]] == 'c' {
					hints |= hintNetShell
				}
			}
		case 3:
			switch firstLow {
			case 'a':
				if equalFoldASCII(word, "ash") {
					if isShellInlineFlagAt(s, end) {
						hints |= hintInlineShellCmd
					}
				} else if equalFoldASCII(word, "aws") && start >= 2 && s[start-2] == '/' && s[start-1] == '.' && end < n && s[end] == '/' {
					hints |= hintSensitive
				}
			case 'k':
				if equalFoldASCII(word, "ksh") {
					if isShellInlineFlagAt(s, end) {
						hints |= hintInlineShellCmd
					}
				} else if equalFoldASCII(word, "key") && start > 0 && s[start-1] == '.' {
					hints |= hintSensitive
				}
			case 'z':
				if equalFoldASCII(word, "zsh") && isShellInlineFlagAt(s, end) {
					hints |= hintInlineShellCmd
				}
			case 'u':
				if equalFoldASCII(word, "ufw") {
					hints |= hintFirewallWipe
				} else if equalFoldASCII(word, "udp") && start > 0 && s[start-1] == '/' && end < n && s[end] == '/' {
					hasTcpUdpSlash = true
				}
			case 'n':
				if equalFoldASCII(word, "nft") {
					hints |= hintFirewallWipe
				}
			case 'p':
				if equalFoldASCII(word, "php") {
					hasInterp = true
				} else if start > 0 && s[start-1] == '.' && (equalFoldASCII(word, "pem") || equalFoldASCII(word, "p12") || equalFoldASCII(word, "pfx")) {
					hints |= hintSensitive
				}
			case 'd':
				if equalFoldASCII(word, "dev") && start > 0 && s[start-1] == '/' && end < n && s[end] == '/' {
					hasDevSlash = true
				}
			case 't':
				if equalFoldASCII(word, "tcp") && start > 0 && s[start-1] == '/' && end < n && s[end] == '/' {
					hasTcpUdpSlash = true
				}
			case 'e':
				if equalFoldASCII(word, "etc") && start > 0 && s[start-1] == '/' && end < n && s[end] == '/' {
					hints |= hintAuthTamper | hintSensitive | hintSecretInShell
				}
			case 's':
				if equalFoldASCII(word, "ssh") {
					hasSSH = true
					if start > 0 && s[start-1] == '.' && end < n && s[end] == '/' {
						hints |= hintSecretInShell
						if start >= 2 && s[start-2] == '/' {
							hints |= hintSensitive
						}
					}
				}
			}
		case 4:
			switch firstLow {
			case 'b':
				if equalFoldASCII(word, "bash") && isShellInlineFlagAt(s, end) {
					hints |= hintInlineShellCmd
				}
			case 'd':
				if equalFoldASCII(word, "dash") && isShellInlineFlagAt(s, end) {
					hints |= hintInlineShellCmd
				}
			case 'c':
				if equalFoldASCII(word, "curl") {
					hints |= hintCurlPipe | hintNetUpload
				}
			case 'w':
				if equalFoldASCII(word, "wget") {
					hints |= hintCurlPipe | hintNetUpload
				}
			case 'm':
				if equalFoldASCII(word, "mkfs") {
					hints |= hintDiskDestroy
				} else if equalFoldASCII(word, "mask") {
					hasStopDisMask = true
				}
			case 'f':
				if equalFoldASCII(word, "find") {
					hasFind = true
				}
			case 'e':
				if equalFoldASCII(word, "eval") {
					hints |= hintEval
				} else if equalFoldASCII(word, "exec") && start > 0 && s[start-1] == '-' {
					hasDeleteOrExec = true
				}
			case 'h':
				if equalFoldASCII(word, "halt") {
					hints |= hintPowerReboot
				}
			case 'i':
				if equalFoldASCII(word, "init") && hasInit06At(s, end) {
					hints |= hintPowerReboot
				}
			case 's':
				if equalFoldASCII(word, "stop") {
					hasStopDisMask = true
				} else if equalFoldASCII(word, "sshd") {
					hasSSH = true
				}
			case 'p':
				if equalFoldASCII(word, "perl") {
					hasInterp = true
				} else if equalFoldASCII(word, "proc") && start > 0 && s[start-1] == '/' && end < n && s[end] == '/' {
					hints |= hintSensitive
				}
			case 'r':
				if equalFoldASCII(word, "ruby") {
					hasInterp = true
				}
			case 'n':
				if equalFoldASCII(word, "node") {
					hasInterp = true
				} else if equalFoldASCII(word, "ncat") {
					hints |= hintNetShell
				}
			case 'k':
				if equalFoldASCII(word, "kube") && start >= 2 && s[start-2] == '/' && s[start-1] == '.' && end < n && s[end] == '/' {
					hints |= hintSensitive
				}
			}
		case 5:
			switch firstLow {
			case 's':
				if equalFoldASCII(word, "shred") {
					hints |= hintDiskDestroy
				} else if equalFoldASCII(word, "socat") {
					hints |= hintNetShell
				}
			case 'f':
				if equalFoldASCII(word, "fdisk") {
					hints |= hintDiskDestroy
				}
			case 'z':
				if equalFoldASCII(word, "zpool") {
					hasZpool = true
				}
			}
		case 6:
			switch firstLow {
			case 'w':
				if equalFoldASCII(word, "wipefs") {
					hints |= hintDiskDestroy
				}
			case 's':
				if equalFoldASCII(word, "sfdisk") {
					hints |= hintDiskDestroy
				}
			case 'p':
				if equalFoldASCII(word, "parted") {
					hints |= hintDiskDestroy
				} else if equalFoldASCII(word, "passwd") {
					hints |= hintAuthTamper
				} else if equalFoldASCII(word, "python") {
					hasInterp = true
				}
			case 'd':
				if equalFoldASCII(word, "delete") && start > 0 && s[start-1] == '-' {
					hasDeleteOrExec = true
				}
			case 'r':
				if equalFoldASCII(word, "reboot") {
					hints |= hintPowerReboot
				}
			case 'v':
				if equalFoldASCII(word, "visudo") {
					hints |= hintAuthTamper
				}
			case 'b':
				if equalFoldASCII(word, "base64") {
					hasBase64 = true
				}
			case 'n':
				if equalFoldASCII(word, "netcat") {
					hints |= hintNetShell
				}
			}
		case 7:
			switch firstLow {
			case 'd':
				if equalFoldASCII(word, "destroy") {
					hasDestroy = true
				} else if equalFoldASCII(word, "disable") {
					hasStopDisMask = true
				}
			case 'e':
				if equalFoldASCII(word, "execdir") && start > 0 && s[start-1] == '-' {
					hasDeleteOrExec = true
				}
			case 'u':
				if equalFoldASCII(word, "usermod") || equalFoldASCII(word, "userdel") {
					hints |= hintAuthTamper
				}
			case 'p':
				if equalFoldASCII(word, "python3") {
					hasInterp = true
				}
			}
		case 8:
			switch firstLow {
			case 'l':
				if equalFoldASCII(word, "lvremove") {
					hints |= hintDiskDestroy
				}
			case 'v':
				if equalFoldASCII(word, "vgremove") {
					hints |= hintDiskDestroy
				}
			case 'p':
				if equalFoldASCII(word, "pvremove") {
					hints |= hintDiskDestroy
				} else if equalFoldASCII(word, "poweroff") {
					hints |= hintPowerReboot
				}
			case 's':
				if equalFoldASCII(word, "shutdown") {
					hints |= hintPowerReboot
				}
			case 'i':
				if equalFoldASCII(word, "iptables") {
					hints |= hintFirewallWipe
				}
			case 'f':
				if equalFoldASCII(word, "firewall") {
					hints |= hintFirewallWipe
				}
			case 'c':
				if equalFoldASCII(word, "chpasswd") {
					hints |= hintAuthTamper
				}
			case 'g':
				if equalFoldASCII(word, "groupdel") {
					hints |= hintAuthTamper
				}
			}
		case 9:
			switch firstLow {
			case 'i':
				if equalFoldASCII(word, "ip6tables") {
					hints |= hintFirewallWipe
				}
			case 's':
				if equalFoldASCII(word, "systemctl") {
					hasSystemctl = true
				}
			}
		}

		if wlen >= 5 {
			if end+2 < n && s[end] == ':' && s[end+1] == '/' && s[end+2] == '/' && hasSuffixFoldASCII(word, "vault") {
				hints |= hintSecretInShell
			}
			if hasUnderscore {
				if start > 0 && s[start-1] == '.' && hasPrefixFoldASCII(word, "sec_") {
					hints |= hintSecretInShell
				}
				if wlen > 9 && hasPrefixFoldASCII(word, "rh_param_") {
					hints |= hintSecretInShell
				}
				if wlen >= 15 && hasPrefixFoldASCII(word, "rh_secrets_file") {
					hints |= hintSecretInShell
				}
				if wlen >= 11 && containsFoldASCII(word, "sshd_config") {
					hints |= hintAuthTamper
				}
				if wlen >= 15 && containsFoldASCII(word, "authorized_keys") {
					hints |= hintAuthTamper
				}
			}
		}
	}

	if (hasGT && hasDevSlash) || (hasDD && hasOfEq) || (hasFind && hasDeleteOrExec) || (hasZpool && hasDestroy) {
		hints |= hintDiskDestroy
	}
	if hasSystemctl && hasStopDisMask && hasSSH {
		hints |= hintFirewallWipe
	}
	if hasInterp && hasDash {
		hints |= hintInlineInterp
	}
	if hasBase64 && hasPipe {
		hints |= hintBase64Pipe
	}
	if hasDevSlash && hasTcpUdpSlash {
		hints |= hintNetShell
	}
	return hints
}
