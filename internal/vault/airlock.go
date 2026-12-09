package vault

import (
	"fmt"
	"net"

	"routehelm/internal/lazyre"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// AirlockDetectedSpan represents a secret span identified by an optional local small model (Phase-2 hook).
// Modeled after yetone/magpie internal/redact/model.go (MIT) so future ONNX/SLM detectors plug in cleanly
// without touching rule or Vault persistence logic.
type AirlockDetectedSpan struct {
	Start int
	End   int
	Label string
	Score float64 `json:"score,omitempty"`
}

// AirlockModelDetector is the reserved pluggable function signature for Phase-2 local small-model detection.
// Note: When implemented in Phase 2, invoke ONLY on newly typed user prompt text (~hundreds of bytes),
// never on full multi-turn history, and keep post-filtering via airlockModelTakes.
type AirlockModelDetector func(texts []string) [][]AirlockDetectedSpan

// AirlockOptions configures inbound Airlock scanning and tokenization behavior.
type AirlockOptions struct {
	PromoteSuspicious bool                 // Promote unlabeled high-entropy suspicious spans near public IPv4 into sealed {{SSH_PASSWORD_N}} + ••••••••
	Model             AirlockModelDetector // Optional Phase-2 local small-model detector (default nil)
}

// AirlockHit describes one detected credential span without exposing the full plaintext secret.
type AirlockHit struct {
	Kind         string `json:"kind"`                   // "ssh_password" | "ssh_private_key" | "api_key" | "generic_secret"
	Confidence   string `json:"confidence"`             // "high" | "suspicious"
	Hint         string `json:"hint"`                   // pure-ASCII masked preview e.g. "Hk****8q"
	Length       int    `json:"length"`                 // rune count of the raw secret
	HostHint     string `json:"hostHint,omitempty"`     // nearby IPv4/host if present
	Placeholder  string `json:"placeholder,omitempty"`  // Option B semantic placeholder e.g. "{{SSH_PASSWORD_1}}"
	EphemeralRef string `json:"ephemeralRef,omitempty"` // legacy optional field kept for binding compatibility
}

// AirlockResult holds dual views of an inbound user prompt:
//   - DisplayText: secrets masked as "••••••••" for UI chat bubbles & SQLite persistence (zero plaintext on disk)
//   - LLMText:     secrets replaced with deterministic session-scoped Option B semantic placeholders
//     ("{{SSH_PASSWORD_1}}", "{{SSH_PRIVATE_KEY_1}}", "{{SECRET_TOKEN_1}}") so the LLM can pass
//     them directly to whitelisted vps_create_host / vps_update_host without ever seeing plaintext
//   - Hits:        non-sensitive metadata for pre-send composer preview & suspicious-span confirmation
type AirlockResult struct {
	DisplayText   string       `json:"displayText"`
	LLMText       string       `json:"llmText"`
	Hits          []AirlockHit `json:"hits"`
	HasSecrets    bool         `json:"hasSecrets"`
	HasSuspicious bool         `json:"hasSuspicious"`
}

type rawSecretSpan struct {
	start      int
	end        int
	kind       string
	confidence string // "high" | "suspicious"
}

const (
	airlockAlnum    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	airlockDigits   = "0123456789"
	airlockSecretCh = `[^\s"'` + "`" + `，。！？；：、“”‘’「」『』（）【】《》]`
)

var (
	reAirlockFencedCode   = lazyre.Regexp{Pattern: "(?s)```.*?```"}
	reAirlockIPv4         = lazyre.Regexp{Pattern: `\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})\b`}
	reAirlockIPv6Cand     = lazyre.Regexp{Pattern: `(?i)\[?([0-9a-f:]{3,39})\]?`}
	reAirlockTruncatedPEM = lazyre.Regexp{Pattern: `(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[^\r\n]*\r?\n[A-Za-z0-9+/=\s]{16,}`}
	reAirlockSSHPassCLI   = lazyre.Regexp{Pattern: `(?i)\bsshpass\s+-p\s*(?:"([^"]+)"|'([^']+)'|(\S+))`}
	reAirlockKnownAPI     = lazyre.Regexp{Pattern: `\b(?:sk-(?:ant-|proj-|or-|svcacct-|admin-)?[A-Za-z0-9_-]{16,}|[a-z]{2,4}_sk_[A-Za-z0-9_-]{16,}|ark-[A-Za-z0-9][A-Za-z0-9_-]{15,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{24,}|glpat-[A-Za-z0-9_-]{16,}|AIza[0-9A-Za-z_-]{20,}|cf(?:ut|at|k|oat)_[A-Za-z0-9_-]{20,}|xox[abposr]-[0-9A-Za-z-]{12,}|eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})\b`}

	// Adapted from yetone/magpie internal/redact (MIT): CJK & English password/key assignments in natural messages.
	reAirlockCJKPass = lazyre.Regexp{Pattern: `(?i)(?:root[ \t]*|ssh[ \t]*|登录|初始|默认|服务器|主机|系统|面板|账号)?` +
		`(?:密码|密碼|口令|私钥密码|密码短语|PIN[ \t]*码|PIN[ \t]*碼|安全码|安全碼)` +
		`[ \t]*(?:[:：=][ \t]*|(?:(?:修?改|设|設|换|換)[成为為]|(?:更新|重置)[为為]|[为為是])[ \t]*[:：]?[ \t]*|[ \t]+)` +
		`(?:"([^"\r\n]{4,128})"|'([^'\r\n]{4,128})'|「([^」\r\n]{4,128})」|“([^”\r\n]{4,128})”|(` + airlockSecretCh + `{4,96}))`}

	reAirlockCJKKey = lazyre.Regexp{Pattern: `(?i)(?:密钥|密鑰|秘钥|秘鑰|私钥|私鑰|金钥|金鑰|访问令牌|令牌|授权码|授權碼)` +
		`[ \t]*(?:[:：=][ \t]*|(?:(?:修?改|设|設|换|換)[成为為]|(?:更新|重置)[为為]|[为為是])[ \t]*[:：]?[ \t]*|[ \t]+)` +
		`(?:"([^"\r\n]{6,128})"|'([^'\r\n]{6,128})'|「([^」\r\n]{6,128})」|“([^”\r\n]{6,128})”|(` + airlockSecretCh + `{6,128}))`}

	reAirlockEngNamed = lazyre.Regexp{Pattern: `(?i)\b([A-Za-z0-9_.-]*(?:password|passwd|passphrase|pwd|secret|api[_-]?key|access[_-]?key|secret[_-]?key|private[_-]?key|priv[_-]?key|token)|pass)` +
		`["']?[ \t]*(?:[:=][ \t]*|[为為是][ \t]*[:：]?[ \t]*|：)[ \t]*` +
		`(?:"([^"\r\n]{4,128})"|'([^'\r\n]{4,128})'|「([^」\r\n]{4,128})」|(` + airlockSecretCh + `{4,128}))`}

	// Bare VPS tuple common in merchant/secondhand pastes:
	// e.g. "103.214.16.9 22 root Hk9#mP2$vL8q", "2001:db8::1 22 root Hk9#mP2$vL8q", or "103.214.16.9:22:root:Hk9#mP2$vL8q"
	reAirlockColonTuple     = lazyre.Regexp{Pattern: `\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})(?:[:/](\d{1,5}))?[:/](root|ubuntu|debian|alpine|centos|admin|ec2-user)[:/]([^\s:/，。；]{5,96})`}
	reAirlockSpaceTuple     = lazyre.Regexp{Pattern: `\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})(?:[:\s]+(\d{1,5}))?\s+(root|ubuntu|debian|alpine|centos|admin|ec2-user)\s+([^\s，。；]{5,96})`}
	reAirlockIPv6SpaceTuple = lazyre.Regexp{Pattern: `(?i)(?:^|[\s,;(])\[?([0-9a-f:]{3,39})\]?(?:(?::|\s+)(\d{1,5}))?\s+(root|ubuntu|debian|alpine|centos|admin|ec2-user)\s+([^\s，。；]{5,96})`}

	airlockShellVerbs = map[string]bool{
		"systemctl": true, "docker": true, "podman": true, "journalctl": true, "service": true,
		"rc-service": true, "rc-update": true, "apt": true, "apt-get": true, "apk": true, "yum": true, "dnf": true,
		"nginx": true, "caddy": true, "sing-box": true, "xray": true, "curl": true, "wget": true,
		"cat": true, "ls": true, "cd": true, "grep": true, "awk": true, "sed": true,
		"chmod": true, "chown": true, "mkdir": true, "rm": true, "cp": true, "mv": true, "tar": true, "git": true,
		"ufw": true, "iptables": true, "nft": true, "ss": true, "netstat": true, "ping": true,
		"top": true, "htop": true, "ps": true, "df": true, "free": true, "uname": true, "uptime": true,
		"tail": true, "head": true, "echo": true, "bash": true, "sh": true, "zsh": true, "sudo": true, "su": true,
		"reboot": true, "shutdown": true, "poweroff": true, "passwd": true, "ssh": true, "scp": true, "sftp": true,
		"rsync": true, "vi": true, "vim": true, "nano": true, "python": true, "python3": true, "node": true, "go": true,
		"lsblk": true, "fdisk": true, "mount": true, "umount": true, "kill": true, "pkill": true, "nohup": true,
		"cron": true, "crontab": true, "ip": true, "ifconfig": true, "sysctl": true, "status": true, "restart": true,
		"start": true, "stop": true, "reload": true, "check": true, "logs": true, "exec": true,
	}

	// Anti-false-positive patterns adapted from yetone/magpie internal/redact/fieldvalue.go & model.go (MIT).
	reAirlockVersion   = lazyre.Regexp{Pattern: `^(?:[~^]|[<>=!~]=?|==)?[vV]?\d+(?:\.\d+)+(?:[-+._]?(?:(?i:alpha|beta|rc|pre|preview|post|dev|canary|next|nightly|snapshot|release|final|ga|stable|build)\d*|[abcmABCM]\d+|\d+))*$`}
	reAirlockTimestamp = lazyre.Regexp{Pattern: `^\d{4}[-/.]\d{1,2}[-/.]\d{1,2}(?:[Tt ]\d{1,2}(?::\d{1,2}){0,2}(?:\.\d+)?(?:[Zz]|[+-]\d{2}:?\d{2})?)?$`}
	reAirlockLineRef   = lazyre.Regexp{Pattern: `^L?\d+(?:[-–:]L?\d+)*[.,;:]?$`}
	reAirlockIdent     = lazyre.Regexp{Pattern: `^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*$`}
	reAirlockNextField = lazyre.Regexp{Pattern: `^(?:[A-Z_][A-Z0-9_]*|[a-z_][a-z0-9_-]*|--?[A-Za-z][A-Za-z0-9_-]*)=[^=]`}
	reAirlockUUID      = lazyre.Regexp{Pattern: `^(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`}
	reAirlockCountUnit = lazyre.Regexp{Pattern: `^[ \t]*(?:位|字节|毫秒|秒|分钟|小时|天|月|年|台|个|次|bit|bits|byte|bytes|ms|s|sec|mbps|gbps|gb|gib|tb|tib|mb|mib)\b`}

	airlockSourceExt = map[string]bool{
		"go": true, "ts": true, "tsx": true, "js": true, "jsx": true, "py": true, "rs": true,
		"sh": true, "bash": true, "zsh": true, "ps1": true, "md": true, "json": true, "yaml": true, "yml": true, "toml": true,
	}
	airlockSecretIdentWords = map[string]bool{
		"token": true, "tokens": true, "secret": true, "secrets": true,
		"password": true, "passwords": true, "passwd": true, "pwd": true,
		"key": true, "keys": true, "apikey": true, "credential": true, "credentials": true,
	}
	airlockKnownNonSecretWords = map[string]bool{
		"true": true, "false": true, "null": true, "none": true, "nil": true, "empty": true,
		"expired": true, "value": true, "default": true, "required": true, "optional": true,
		"systemd": true, "openrc": true, "ubuntu": true, "debian": true, "alpine": true, "centos": true,
		"x86_64": true, "amd64": true, "arm64": true, "aarch64": true, "cubic": true, "bbr": true,
		"publickey": true, "password": true, "keyboard-interactive": true, "bearer": true, "basic": true,
	}
)

func asciiHintEdge(rs []rune) string {
	var sb strings.Builder
	sb.Grow(len(rs))
	for _, ch := range rs {
		if ch >= 0x21 && ch <= 0x7e {
			sb.WriteRune(ch)
		} else {
			sb.WriteByte('*')
		}
	}
	return sb.String()
}

// MaskSecretPreview builds a compact pure-ASCII human-verifiable preview (e.g. "Hk****8q") without exposing the secret.
func MaskSecretPreview(secret string) string {
	trimmed := strings.TrimSpace(secret)
	r := []rune(trimmed)
	n := len(r)
	if n == 0 {
		return ""
	}
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		return "PEM **** KEY"
	}
	if n <= 4 {
		return "****"
	}
	if n <= 7 {
		return asciiHintEdge(r[:1]) + "****" + asciiHintEdge(r[n-1:])
	}
	return asciiHintEdge(r[:2]) + "****" + asciiHintEdge(r[n-2:])
}

// PreviewPromptAirlock scans a draft prompt locally without mutating Vault state,
// powering pre-send credential preview & suspicious-span confirmation in the composer.
func PreviewPromptAirlock(raw string, model AirlockModelDetector) AirlockResult {
	return PreviewPromptAirlockWithOptions(raw, AirlockOptions{Model: model})
}

// PreviewPromptAirlockWithOptions scans a draft prompt locally without mutating Vault state,
// optionally promoting suspicious spans when opts.PromoteSuspicious is true.
func PreviewPromptAirlockWithOptions(raw string, opts AirlockOptions) AirlockResult {
	return processPromptAirlock(nil, "", raw, false, opts)
}

// TokenizePromptAirlock intercepts literal secrets in an inbound user prompt BEFORE SQLite persistence
// or LLM dispatch, sealing each unique secret into a session-scoped Option B semantic placeholder
// ({{SSH_PASSWORD_N}}, {{SSH_PRIVATE_KEY_N}}, {{SECRET_TOKEN_N}}).
func (v *Vault) TokenizePromptAirlock(sessionID, raw string) AirlockResult {
	return v.TokenizePromptAirlockWithOptions(sessionID, raw, AirlockOptions{})
}

// TokenizePromptAirlockWithOptions intercepts literal secrets in an inbound user prompt BEFORE SQLite persistence
// or LLM dispatch. When opts.PromoteSuspicious is true, suspicious unlabeled high-entropy tokens adjacent to a
// public IPv4 are promoted and sealed identically to high-confidence secrets; when false, suspicious spans are
// neither stored in Vault nor scrubbed.
func (v *Vault) TokenizePromptAirlockWithOptions(sessionID, raw string, opts AirlockOptions) AirlockResult {
	return processPromptAirlock(v, sessionID, raw, true, opts)
}

func processPromptAirlock(v *Vault, sessionID, raw string, storeInVault bool, opts AirlockOptions) AirlockResult {
	if strings.TrimSpace(raw) == "" {
		return AirlockResult{DisplayText: raw, LLMText: raw}
	}

	spans := detectAirlockSpans(raw, opts.Model)
	if len(spans) == 0 {
		return AirlockResult{DisplayText: raw, LLMText: raw}
	}

	hostHint := findFirstHostHint(raw)

	// Deduplicate identical secret values within the same prompt (and across turns when storeInVault && v != nil).
	placeholderBySecret := make(map[string]string, len(spans))
	previewCounters := make(map[string]int, 3)
	seenSuspicious := make(map[string]bool)

	var dispBuilder strings.Builder
	var llmBuilder strings.Builder
	dispBuilder.Grow(len(raw))
	llmBuilder.Grow(len(raw) + len(spans)*24)

	var hits []AirlockHit
	hasSecrets := false
	hasSuspicious := false
	cursor := 0

	for _, sp := range spans {
		if sp.start < cursor || sp.end <= sp.start || sp.end > len(raw) {
			continue
		}
		secretVal := raw[sp.start:sp.end]
		if IsAnyVaultRef(secretVal) || IsAirlockPlaceholder(secretVal) || strings.HasPrefix(secretVal, "[REDACTED") || secretVal == "••••••••" {
			continue
		}

		shouldSeal := sp.confidence == "high" || opts.PromoteSuspicious
		if !shouldSeal {
			// Unpromoted suspicious spans are NEVER stored in Vault or masked in DisplayText/LLMText.
			// In preview mode (!storeInVault), surface them in Hits so the pre-send UI can ask the user
			// whether to seal them as a password or send as plain text.
			dispBuilder.WriteString(raw[cursor:sp.end])
			llmBuilder.WriteString(raw[cursor:sp.end])
			cursor = sp.end
			hasSuspicious = true
			if !storeInVault && !seenSuspicious[secretVal] {
				seenSuspicious[secretVal] = true
				hits = append(hits, AirlockHit{
					Kind:       sp.kind,
					Confidence: "suspicious",
					Hint:       MaskSecretPreview(secretVal),
					Length:     utf8.RuneCountInString(secretVal),
					HostHint:   hostHint,
				})
			}
			continue
		}

		dispBuilder.WriteString(raw[cursor:sp.start])
		llmBuilder.WriteString(raw[cursor:sp.start])

		prefix := AirlockPlaceholderPrefix(sp.kind)
		dedupKey := prefix + "\x00" + secretVal
		placeholder := placeholderBySecret[dedupKey]
		if placeholder == "" {
			if storeInVault && v != nil {
				storedPH, err := v.StoreAirlockSecret(sessionID, sp.kind, secretVal)
				if err != nil {
					// K-12: NEVER emit an unbacked semantic placeholder if Vault storage failed;
					// mask plaintext safely with RedactedPlaceholder instead.
					placeholder = RedactedPlaceholder
				} else {
					placeholder = storedPH
				}
			} else {
				previewCounters[prefix]++
				placeholder = fmt.Sprintf("{{%s_%d}}", prefix, previewCounters[prefix])
			}
			placeholderBySecret[dedupKey] = placeholder

			hitPH := placeholder
			if hitPH == RedactedPlaceholder {
				hitPH = ""
			}
			hits = append(hits, AirlockHit{
				Kind:        sp.kind,
				Confidence:  "high",
				Hint:        MaskSecretPreview(secretVal),
				Length:      utf8.RuneCountInString(secretVal),
				HostHint:    hostHint,
				Placeholder: hitPH,
			})
		}

		hasSecrets = true
		dispBuilder.WriteString("••••••••")
		llmBuilder.WriteString(placeholder)
		cursor = sp.end
	}

	dispBuilder.WriteString(raw[cursor:])
	llmBuilder.WriteString(raw[cursor:])

	if !hasSecrets && !hasSuspicious {
		return AirlockResult{DisplayText: raw, LLMText: raw}
	}

	return AirlockResult{
		DisplayText:   dispBuilder.String(),
		LLMText:       llmBuilder.String(),
		Hits:          hits,
		HasSecrets:    hasSecrets,
		HasSuspicious: hasSuspicious,
	}
}

func detectAirlockSpans(raw string, model AirlockModelDetector) []rawSecretSpan {
	// Exclude fenced code blocks, existing vault:// handles, and Option B placeholders from prose heuristics.
	var protected [][]int
	protected = append(protected, reVaultHandle.FindAllStringIndex(raw, -1)...)
	protected = append(protected, reLegacyCred.FindAllStringIndex(raw, -1)...)
	protected = append(protected, reAirlockPlaceholder.FindAllStringIndex(raw, -1)...)
	codeBlocks := reAirlockFencedCode.FindAllStringIndex(raw, -1)

	overlapsAny := func(a, b int, list [][]int) bool {
		for _, p := range list {
			if a < p[1] && b > p[0] {
				return true
			}
		}
		return false
	}

	var candidates []rawSecretSpan
	addSpan := func(a, b int, kind, confidence string, trimTrailingPunct bool) {
		if a < 0 || b <= a || b > len(raw) {
			return
		}
		if trimTrailingPunct {
			b = trimSentenceStop(raw, a, b)
		}
		if b <= a || overlapsAny(a, b, protected) {
			return
		}
		val := raw[a:b]
		if !isPlausibleLiteralSecret(raw, a, b, kind, val) {
			return
		}
		candidates = append(candidates, rawSecretSpan{
			start:      a,
			end:        b,
			kind:       kind,
			confidence: confidence,
		})
	}

	// 1. PEM private keys (always high confidence, even inside code blocks).
	// Also flag truncated/unclosed PEM pastes as suspicious so PreviewPromptAirlock warns the user (K-12).
	if containsASCIIFold(raw, "-----begin ") {
		var fullPEMLocs [][]int
		for _, loc := range rePEMBlock.FindAllStringIndex(raw, -1) {
			fullPEMLocs = append(fullPEMLocs, loc)
			addSpan(loc[0], loc[1], KindSSHPrivateKey, "high", false)
		}
		for _, loc := range reAirlockTruncatedPEM.FindAllStringIndex(raw, -1) {
			if overlapsAny(loc[0], loc[1], fullPEMLocs) {
				continue
			}
			snippet := raw[loc[0]:loc[1]]
			if !containsASCIIFold(snippet, "-----end ") {
				addSpan(loc[0], loc[1], KindSSHPrivateKey, "suspicious", false)
			}
		}
	}

	// 2. URI credentials (e.g. ssh://root:pass@1.2.3.4:22).
	if strings.Contains(raw, "://") && strings.Contains(raw, "@") {
		for _, sub := range reURLCreds.FindAllStringSubmatchIndex(raw, -1) {
			if len(sub) >= 8 && sub[6] >= 0 && sub[7] > sub[6] {
				addSpan(sub[6], sub[7], KindSSHPassword, "high", false)
			}
		}
	}

	// 3. Known vendor API keys & JWTs.
	for _, loc := range reAirlockKnownAPI.FindAllStringIndex(raw, -1) {
		addSpan(loc[0], loc[1], KindAPIKey, "high", false)
	}

	// 4. sshpass -p '...' CLI flags.
	if containsASCIIFold(raw, "sshpass") {
		for _, sub := range reAirlockSSHPassCLI.FindAllStringSubmatchIndex(raw, -1) {
			for g := 2; g+1 < len(sub); g += 2 {
				if sub[g] >= 0 && sub[g+1] > sub[g] {
					addSpan(sub[g], sub[g+1], KindSSHPassword, "high", g == 6)
					break
				}
			}
		}
	}

	// 5. CJK & English named password/secret fields (skipped inside fenced code blocks unless real literal).
	for _, sub := range reAirlockCJKPass.FindAllStringSubmatchIndex(raw, -1) {
		a, b, unquoted := firstSubgroup(sub, 2, 10)
		if a >= 0 && !overlapsAny(a, b, codeBlocks) {
			addSpan(a, b, KindSSHPassword, "high", unquoted)
		}
	}
	for _, sub := range reAirlockCJKKey.FindAllStringSubmatchIndex(raw, -1) {
		a, b, unquoted := firstSubgroup(sub, 2, 10)
		if a >= 0 && !overlapsAny(a, b, codeBlocks) {
			// Skip pure-digit counts followed by units ("RSA 密钥为 2048 位", "令牌是 300000 毫秒")
			val := raw[a:b]
			if isAllDigits(val) && (len(val) < 6 || reAirlockCountUnit.MatchString(strings.ToLower(raw[b:]))) {
				continue
			}
			addSpan(a, b, KindGenericSecret, "high", unquoted)
		}
	}
	for _, sub := range scanEngNamedMatches(raw) {
		keyName := raw[sub[2]:sub[3]]
		if shouldSkipSecretFieldName(keyName, raw, sub[2]) {
			continue
		}
		a, b, unquoted := firstSubgroup(sub, 4, 10)
		if a >= 0 && !overlapsAny(a, b, codeBlocks) {
			if isAllDigits(raw[a:b]) && (len(raw[a:b]) < 6 || reAirlockCountUnit.MatchString(strings.ToLower(raw[b:]))) {
				continue
			}
			kind := KindGenericSecret
			lk := strings.ToLower(keyName)
			if strings.Contains(lk, "pass") || lk == "pwd" {
				kind = KindSSHPassword
			}
			addSpan(a, b, kind, "high", unquoted)
		}
	}

	// 5b. Two-line VPS panel copy-paste labels (e.g. "密码\nU465465476" or "Initial Password\nTab#Pass:2026=ok").
	for _, sp := range scanTwoLineSecretLabels(raw, codeBlocks) {
		addSpan(sp.start, sp.end, sp.kind, "high", false)
	}

	// 6. Bare VPS onboarding tuples ("103.214.16.9 22 root Hk9#mP2$vL8q" / "103.214.16.9:22:root:pass").
	for _, sub := range reAirlockColonTuple.FindAllStringSubmatchIndex(raw, -1) {
		if len(sub) >= 10 && sub[8] >= 0 && !overlapsAny(sub[8], sub[9], codeBlocks) {
			addSpan(sub[8], sub[9], KindSSHPassword, "high", true)
		}
	}
	for _, sub := range reAirlockSpaceTuple.FindAllStringSubmatchIndex(raw, -1) {
		if len(sub) >= 10 && sub[8] >= 0 && !overlapsAny(sub[8], sub[9], codeBlocks) {
			cand := raw[sub[8]:sub[9]]
			// K-12: skip label keywords, CLI flags, and normal shell commands (e.g. "103.214.16.9 root systemctl").
			if strings.ContainsAny(cand, ":：=") || hasNonASCII(cand) || strings.HasPrefix(cand, "-") || airlockShellVerbs[strings.ToLower(cand)] {
				continue
			}
			addSpan(sub[8], sub[9], KindSSHPassword, "high", true)
		}
	}
	for _, sub := range reAirlockIPv6SpaceTuple.FindAllStringSubmatchIndex(raw, -1) {
		if len(sub) >= 10 && sub[2] >= 0 && sub[8] >= 0 && !overlapsAny(sub[8], sub[9], codeBlocks) {
			ipCand := raw[sub[2]:sub[3]]
			if strings.Count(ipCand, ":") < 2 {
				continue
			}
			ip := net.ParseIP(ipCand)
			if ip == nil || ip.To4() != nil {
				continue
			}
			cand := raw[sub[8]:sub[9]]
			if strings.ContainsAny(cand, ":：=") || hasNonASCII(cand) || strings.HasPrefix(cand, "-") || airlockShellVerbs[strings.ToLower(cand)] {
				continue
			}
			addSpan(sub[8], sub[9], KindSSHPassword, "high", true)
		}
	}

	// 7. Suspicious unlabeled high-entropy token adjacent to a public IPv4 or IPv6 address in prose
	// (e.g. "兄弟机器开好了 103.214.16.9 先用 MyPass2026!登上去").
	if hasPublicIPv4(raw) || hasPublicIPv6(raw) {
		for _, sp := range scanSuspiciousUnlabeledTokens(raw, candidates, codeBlocks) {
			addSpan(sp.start, sp.end, KindSSHPassword, "suspicious", false)
		}
	}

	// 8. Optional Phase-2 local small-model hook (default nil).
	if model != nil {
		modelHits := model([]string{raw})
		if len(modelHits) > 0 {
			for _, f := range modelHits[0] {
				if f.Score >= 0.75 && f.Start >= 0 && f.End <= len(raw) && f.Start < f.End {
					if airlockModelTakes(raw[f.Start:f.End]) && !overlapsAny(f.Start, f.End, codeBlocks) {
						addSpan(f.Start, f.End, KindGenericSecret, "suspicious", true)
					}
				}
			}
		}
	}

	if len(candidates) == 0 {
		return nil
	}

	// Sort by start ascending, and at equal start prefer longer span & "high" over "suspicious".
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].start != candidates[j].start {
			return candidates[i].start < candidates[j].start
		}
		if candidates[i].confidence != candidates[j].confidence {
			return candidates[i].confidence == "high"
		}
		return (candidates[i].end - candidates[i].start) > (candidates[j].end - candidates[j].start)
	})

	var merged []rawSecretSpan
	lastEnd := -1
	for _, c := range candidates {
		if c.start < lastEnd {
			continue
		}
		merged = append(merged, c)
		lastEnd = c.end
	}
	return merged
}

func firstSubgroup(sub []int, fromIdx, toIdx int) (int, int, bool) {
	for g := fromIdx; g+1 <= len(sub) && g <= toIdx; g += 2 {
		if sub[g] >= 0 && sub[g+1] > sub[g] {
			// Last capture group is the unquoted fallback.
			isUnquoted := (g == toIdx-1 || g+2 >= len(sub))
			return sub[g], sub[g+1], isUnquoted
		}
	}
	return -1, -1, false
}

// scanEngNamedMatches adapts Magpie's fieldMatches (fieldvalue.go) so an empty assignment
// like "UI_PASSWORD= UI_TOKEN=t0k3nValue2" advances cleanly to UI_TOKEN instead of swallowing it.
func scanEngNamedMatches(s string) [][]int {
	var out [][]int
	for at := 0; at < len(s); {
		again := -1
		for _, m := range reAirlockEngNamed.FindAllStringSubmatchIndex(s[at:], -1) {
			for x := range m {
				if m[x] >= 0 {
					m[x] += at
				}
			}
			valStart, valEnd, unquoted := firstSubgroup(m, 4, 10)
			if unquoted && valStart > at && valStart > 0 && (s[valStart-1] == ' ' || s[valStart-1] == '\t') && reAirlockNextField.MatchString(s[valStart:valEnd]) {
				again = valStart
				break
			}
			out = append(out, m)
		}
		if again < 0 {
			break
		}
		at = again
	}
	return out
}

func trimSentenceStop(s string, a, b int) int {
	for b > a {
		r, sz := utf8.DecodeLastRuneInString(s[a:b])
		// Keep ASCII '!' and '?' intact because VPS panel passwords routinely end with them (e.g. "MyPass2026!").
		// Keep trailing '>' whenever the token contains a matching '<' (so "Pass<123>" stays intact for
		// sealing AND "<placeholder>"/"<div>" stays intact for isPlausibleLiteralSecret's tag filter).
		if r == '>' {
			inner := s[a : b-sz]
			if strings.ContainsRune(inner, '<') {
				break
			}
			b -= sz
			continue
		}
		if strings.ContainsRune(".,;，。！？；：、”’」）]", r) {
			b -= sz
			continue
		}
		break
	}
	return b
}

func shouldSkipSecretFieldName(keyName, full string, keyStart int) bool {
	low := strings.ToLower(strings.TrimSpace(keyName))
	if strings.HasSuffix(low, "tokens") || strings.HasSuffix(low, "token_count") ||
		strings.HasSuffix(low, "sort_key") || strings.HasSuffix(low, "cache_key") ||
		strings.HasSuffix(low, "public_key") || strings.HasSuffix(low, "idempotency_key") ||
		strings.HasSuffix(low, "_path") || strings.HasSuffix(low, "_file") || strings.HasSuffix(low, "_dir") {
		return true
	}
	// File extension before colon: e.g. "internal/auth/token.go:L643-669"
	if keyStart > 0 && (full[keyStart-1] == '/' || full[keyStart-1] == '\\') {
		return true
	}
	if dot := strings.LastIndexByte(low, '.'); dot > 0 && airlockSourceExt[low[dot+1:]] {
		return true
	}
	return false
}

func isPlausibleLiteralSecret(full string, a, b int, kind, val string) bool {
	trimmed := strings.TrimSpace(val)
	if len(trimmed) < 4 {
		return false
	}
	if kind == KindSSHPrivateKey {
		return true
	}
	// Reject variables, templates, HTML/placeholder angle-bracket tags (e.g. <password>), and masks.
	if strings.HasPrefix(trimmed, "$") || strings.HasPrefix(trimmed, "{{") ||
		strings.Contains(trimmed, "${") || strings.Trim(trimmed, "*•.") == "" {
		return false
	}
	if len(trimmed) >= 2 && trimmed[0] == '<' && trimmed[len(trimmed)-1] == '>' {
		return false
	}
	low := strings.ToLower(trimmed)
	if airlockKnownNonSecretWords[low] {
		return false
	}
	// Reject file paths, line references, versions, timestamps, and code identifiers naming a secret.
	if airlockIsPathValue(trimmed) || reAirlockLineRef.MatchString(trimmed) ||
		reAirlockVersion.MatchString(trimmed) || reAirlockTimestamp.MatchString(trimmed) ||
		airlockNamesASecretInCode(trimmed) {
		return false
	}
	// Reject IPv4 literals or host:port endpoints mistaken as passwords.
	if ip := net.ParseIP(trimmed); ip != nil {
		return false
	}
	if h, p, err := net.SplitHostPort(trimmed); err == nil && net.ParseIP(h) != nil && p != "" {
		return false
	}
	// Reject Go ":=" short declarations (e.g. secretKey:=base64Encode(raw)).
	if trimmed[0] == '=' {
		return false
	}
	_ = full
	_ = a
	_ = b
	return true
}

func airlockIsPathValue(v string) bool {
	if strings.ContainsAny(v, "+=") {
		return false
	}
	for _, p := range []string{"~/", "./", "../", "/etc/", "/usr/", "/var/", "/tmp/", "/opt/", "/root/", "/home/"} {
		if strings.HasPrefix(v, p) && len(v) > len(p) {
			return true
		}
	}
	if len(v) > 3 && ((v[0] >= 'A' && v[0] <= 'Z') || (v[0] >= 'a' && v[0] <= 'z')) && v[1] == ':' && (v[2] == '\\' || v[2] == '/') {
		return true
	}
	return false
}

// airlockNamesASecretInCode adapts Magpie's namesASecret (fieldvalue.go):
// multi-word code identifiers like get_access_token_v2, refreshToken2, env.SECRET_V2 are code names,
// whereas Passw0rd123 or hunter22 are single-word passwords.
func airlockNamesASecretInCode(v string) bool {
	if !reAirlockIdent.MatchString(v) {
		return false
	}
	if !unicode.IsLower(rune(v[0])) && !strings.ContainsAny(v, "_.") {
		return false
	}
	words := 0
	named := false
	for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == '_' || r == '.' }) {
		start := 0
		for i := 1; i < len(part); i++ {
			if part[i] >= 'A' && part[i] <= 'Z' && part[i-1] >= 'a' && part[i-1] <= 'z' {
				words, named = countIdentWord(part[start:i], words, named)
				start = i
			}
		}
		words, named = countIdentWord(part[start:], words, named)
	}
	return words >= 2 && named
}

func countIdentWord(w string, words int, named bool) (int, bool) {
	if strings.IndexFunc(w, unicode.IsLetter) < 0 {
		return words, named
	}
	words++
	if i := strings.IndexAny(w, airlockDigits); i >= 0 {
		w = w[:i]
	}
	if airlockSecretIdentWords[strings.ToLower(w)] {
		named = true
	}
	return words, named
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

var airlockTwoLinePassLabels = map[string]bool{
	"密码": true, "密碼": true, "口令": true,
	"root密码": true, "root 密码": true, "ssh密码": true, "ssh 密码": true,
	"ssh登录密码": true, "ssh 登录密码": true, "初始密码": true, "默认密码": true,
	"登录密码": true, "系统密码": true, "主机密码": true, "私钥密码": true, "密码短语": true,
	"password": true, "passwd": true, "pwd": true, "passphrase": true,
	"root password": true, "root pass": true, "ssh password": true, "ssh pass": true,
	"initial password": true, "default password": true, "login password": true, "server password": true,
}

var airlockTwoLineNextStopLabels = map[string]bool{
	"ssh": true, "ip": true, "ipv4": true, "ipv4 address": true, "main ip": true,
	"port": true, "ssh port": true, "端口": true, "ssh端口": true,
	"user": true, "username": true, "用户": true, "用户名": true, "账号": true, "登录账号": true,
	"带宽": true, "流量": true, "月流量": true, "到期": true, "到期时间": true, "到期日期": true, "续费价格": true,
}

func scanTwoLineSecretLabels(raw string, codeBlocks [][]int) []rawSecretSpan {
	type lineSpan struct {
		start int
		end   int
		text  string
	}
	var lines []lineSpan
	pos := 0
	for pos <= len(raw) {
		nl := strings.IndexByte(raw[pos:], '\n')
		var lineEnd int
		if nl < 0 {
			lineEnd = len(raw)
		} else {
			lineEnd = pos + nl
		}
		trimmedEnd := lineEnd
		if trimmedEnd > pos && raw[trimmedEnd-1] == '\r' {
			trimmedEnd--
		}
		lines = append(lines, lineSpan{start: pos, end: trimmedEnd, text: raw[pos:trimmedEnd]})
		if nl < 0 {
			break
		}
		pos = pos + nl + 1
	}

	var out []rawSecretSpan
	for i := 0; i < len(lines); i++ {
		lbl := strings.ToLower(strings.Join(strings.Fields(strings.TrimRight(strings.TrimSpace(lines[i].text), ":：=")), " "))
		if !airlockTwoLinePassLabels[lbl] {
			continue
		}
		nextIdx := -1
		for j := i + 1; j < len(lines) && j <= i+2; j++ {
			if strings.TrimSpace(lines[j].text) != "" {
				nextIdx = j
				break
			}
		}
		if nextIdx < 0 {
			continue
		}
		candRaw := lines[nextIdx].text
		candTrim := strings.TrimSpace(candRaw)
		candNorm := strings.ToLower(strings.Join(strings.Fields(strings.TrimRight(candTrim, ":：=")), " "))
		if airlockTwoLinePassLabels[candNorm] || airlockTwoLineNextStopLabels[candNorm] || strings.HasPrefix(candTrim, "-----BEGIN ") {
			continue
		}
		// Skip if next line is an obvious structured label like "SSH: ssh root@..." or "IP: 1.2.3.4"
		if idx := strings.IndexAny(candTrim, ":："); idx > 0 {
			kNorm := strings.ToLower(strings.Join(strings.Fields(candTrim[:idx]), " "))
			if airlockTwoLineNextStopLabels[kNorm] {
				continue
			}
		}
		lead := strings.Index(candRaw, candTrim)
		if lead < 0 {
			continue
		}
		vStart := lines[nextIdx].start + lead
		vEnd := vStart + len(candTrim)
		inCode := false
		for _, cb := range codeBlocks {
			if vStart < cb[1] && vEnd > cb[0] {
				inCode = true
				break
			}
		}
		if !inCode {
			out = append(out, rawSecretSpan{
				start:      vStart,
				end:        vEnd,
				kind:       KindSSHPassword,
				confidence: "high",
			})
			i = nextIdx
		}
	}
	return out
}

func findFirstHostHint(raw string) string {
	if m := reAirlockIPv4.FindStringSubmatch(raw); len(m) >= 2 {
		return m[1]
	}
	for _, m := range reAirlockIPv6Cand.FindAllStringSubmatch(raw, -1) {
		if len(m) < 2 || strings.Count(m[1], ":") < 2 {
			continue
		}
		if ip := net.ParseIP(m[1]); ip != nil && ip.To4() == nil {
			return m[1]
		}
	}
	return ""
}

func hasPublicIPv4(raw string) bool {
	for _, m := range reAirlockIPv4.FindAllStringSubmatch(raw, -1) {
		if len(m) < 2 {
			continue
		}
		ip := net.ParseIP(m[1])
		if ip == nil {
			continue
		}
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.Equal(net.IPv4bcast) {
			continue
		}
		return true
	}
	return false
}

func hasPublicIPv6(raw string) bool {
	for _, m := range reAirlockIPv6Cand.FindAllStringSubmatch(raw, -1) {
		if len(m) < 2 || strings.Count(m[1], ":") < 2 {
			continue
		}
		ip := net.ParseIP(m[1])
		if ip == nil || ip.To4() != nil {
			continue
		}
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
			continue
		}
		return true
	}
	return false
}

// scanSuspiciousUnlabeledTokens flags high-complexity ASCII tokens (length >= 8, >= 3 character classes)
// sitting in the same message as an IPv4 address when no explicit label matched them.
// For example: "兄弟机器开好了 103.214.16.9 先用 MyPass2026!登上去".
func scanSuspiciousUnlabeledTokens(raw string, already []rawSecretSpan, codeBlocks [][]int) []rawSecretSpan {
	var out []rawSecretSpan
	i := 0
	for i < len(raw) {
		b := raw[i]
		if b <= 0x20 || b >= 0x7f {
			i++
			continue
		}
		start := i
		for i < len(raw) && raw[i] > 0x20 && raw[i] < 0x7f {
			i++
		}
		end := trimSentenceStop(raw, start, i)
		// Trim leading ASCII quotes/brackets
		for start < end && strings.ContainsRune(`"'([<`, rune(raw[start])) {
			start++
		}
		if end-start < 8 || end-start > 64 {
			continue
		}
		overlaps := false
		for _, ex := range already {
			if start < ex.end && end > ex.start {
				overlaps = true
				break
			}
		}
		for _, cb := range codeBlocks {
			if start < cb[1] && end > cb[0] {
				overlaps = true
				break
			}
		}
		if overlaps {
			continue
		}
		tok := raw[start:end]
		if strings.Contains(tok, "://") || strings.Contains(tok, "/") || strings.Contains(tok, "@") {
			continue
		}
		// Skip explicit non-secret KEY=VALUE assignments & CLI flags (secret keys are already matched by step 5).
		if reAirlockNextField.MatchString(tok) {
			continue
		}
		if net.ParseIP(tok) != nil {
			continue
		}
		if h, _, err := net.SplitHostPort(tok); err == nil && net.ParseIP(h) != nil {
			continue
		}
		if _, err := strconv.Atoi(tok); err == nil {
			continue
		}
		// Exclude port ranges like "30100-30120"
		if parts := strings.Split(tok, "-"); len(parts) == 2 && isAllDigits(parts[0]) && isAllDigits(parts[1]) {
			continue
		}
		if !airlockModelTakes(tok) {
			continue
		}
		if isHyphenatedHostSlug(tok) {
			continue
		}
		classes, hasSym := charClassSummary(tok)
		if classes >= 3 && (hasSym || len(tok) >= 12) {
			out = append(out, rawSecretSpan{
				start:      start,
				end:        end,
				kind:       KindSSHPassword,
				confidence: "suspicious",
			})
		}
	}
	return out
}

func isHyphenatedHostSlug(s string) bool {
	if len(s) >= 24 || !strings.Contains(s, "-") {
		return false
	}
	if s[0] == '-' || s[len(s)-1] == '-' || strings.Contains(s, "--") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func charClassSummary(s string) (classes int, hasSym bool) {
	var hasLo, hasHi, hasDig, sym int
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			hasLo = 1
		case c >= 'A' && c <= 'Z':
			hasHi = 1
		case c >= '0' && c <= '9':
			hasDig = 1
		case c == '-' || c == '_' || c == '.':
			// Host aliases & slugs (e.g. "SG-NoCred-02", "HK-Panel-01") use '-', '_', '.' as separators, not password symbols.
		default:
			sym = 1
		}
	}
	return hasLo + hasHi + hasDig + sym, sym == 1
}

// airlockModelTakes adapts Magpie's modelTakes & namesThing (model.go):
// prevents UUIDs, tool/request IDs (req_..., toolu_...), model names (claude-3-5-sonnet-20241022),
// versions, and file paths from being misclassified as secrets.
func airlockModelTakes(v string) bool {
	if len(v) < 8 || reAirlockUUID.MatchString(v) || reAirlockVersion.MatchString(v) ||
		reAirlockTimestamp.MatchString(v) || airlockIsPathValue(v) {
		return false
	}
	// Vendor/tool IDs like req_011CS..., toolu_01A..., call_x9...
	if p, rest, ok := strings.Cut(v, "_"); ok && len(p) >= 2 && len(p) <= 8 && len(rest) >= 6 {
		allLower := true
		for i := 0; i < len(p); i++ {
			if p[i] < 'a' || p[i] > 'z' {
				allLower = false
				break
			}
		}
		if allLower && p != "sk" && p != "rk" && p != "pk" {
			return false
		}
	}
	// Model slugs like claude-3-5-sonnet-20241022 or llama3-70b-8192
	if strings.Contains(v, "-") && strings.ToLower(v) == v {
		return false
	}
	// Preserve existing time-like check
	if _, err := time.Parse(time.RFC3339, v); err == nil {
		return false
	}
	return true
}
