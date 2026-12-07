package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const validSlugPattern = `^[a-z0-9_][a-z0-9_-]{0,63}$`

func isValidSlug(s string) bool {
	n := len(s)
	if n == 0 || n > 64 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9') || c0 == '_') {
		return false
	}
	for i := 1; i < n; i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isValidStepID(s string) bool {
	n := len(s)
	if n == 0 || n > 64 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < n; i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// ValidateSlug checks that a flow slug is safe for use as a directory name under <DataDir>/flows/.
func ValidateSlug(slug string) error {
	s := strings.TrimSpace(slug)
	if !isValidSlug(s) {
		return fmt.Errorf("%w: %q must match %s", ErrInvalidSlug, slug, validSlugPattern)
	}
	if s == "." || s == ".." || strings.HasPrefix(s, ".") {
		return fmt.Errorf("%w: %q", ErrInvalidSlug, slug)
	}
	return nil
}

// SanitizeSlug turns an arbitrary display name into a valid flow slug.
func SanitizeSlug(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range lower {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_':
			if b.Len() > 0 && !lastDash {
				b.WriteRune(r)
				lastDash = true
			}
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "flow"
	}
	if !isValidSlug(out) {
		out = "flow-" + out
	}
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-_")
	}
	if out == "" {
		return "flow"
	}
	return out
}

func isSimpleCleanRelPath(raw string) bool {
	n := len(raw)
	if n == 0 || raw[0] == '/' || raw[0] == '.' || raw[n-1] == '/' {
		return false
	}
	for i := 0; i < n; i++ {
		c := raw[i]
		if c == 0 || c == '\\' || c == ':' {
			return false
		}
		if c == '/' && (raw[i+1] == '/' || raw[i+1] == '.') {
			return false
		}
	}
	return true
}

// ValidateSafeRelPath validates a forward-slash relative path inside a flow directory.
func ValidateSafeRelPath(rel string) (string, error) {
	raw := strings.TrimSpace(rel)
	if isSimpleCleanRelPath(raw) {
		return raw, nil
	}
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%w: empty or NUL path", ErrPathEscape)
	}
	if strings.Contains(raw, "\\") {
		raw = strings.ReplaceAll(raw, "\\", "/")
	}
	if strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, ':') {
		return "", fmt.Errorf("%w: absolute or drive/ADS path %q rejected", ErrPathEscape, rel)
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") || strings.HasSuffix(cleaned, "/..") {
		return "", fmt.Errorf("%w: traversal in %q", ErrPathEscape, rel)
	}
	if cleaned == ".rh-undo" || strings.HasPrefix(cleaned, ".rh-undo/") {
		return "", fmt.Errorf("%w: internal undo directory %q is protected", ErrPathEscape, rel)
	}
	return cleaned, nil
}

func parseFlowYAMLFallback(raw []byte) (FlowSpec, error) {
	var spec FlowSpec
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&spec); err != nil {
		return FlowSpec{}, fmt.Errorf("%w: parse yaml: %v", ErrFlowInvalid, err)
	}
	return spec, nil
}

// ParseFlowYAML unmarshals and validates a Schema v2 flow.yaml.
func ParseFlowYAML(raw []byte) (FlowSpec, error) {
	spec, ok := tryParseFlowYAMLFast(raw)
	if !ok {
		var err error
		spec, err = parseFlowYAMLFallback(raw)
		if err != nil {
			return FlowSpec{}, err
		}
	}
	if err := ValidateFlowSpec(spec); err != nil {
		return FlowSpec{}, err
	}
	return spec, nil
}

type fastYAMLUnknownTracker struct {
	keys  [4]string
	count int
}

func (u *fastYAMLUnknownTracker) record(key string) bool {
	for i := 0; i < u.count; i++ {
		if u.keys[i] == key {
			return false
		}
	}
	if u.count >= len(u.keys) {
		return false
	}
	u.keys[u.count] = key
	u.count++
	return true
}

func (u *fastYAMLUnknownTracker) reset() {
	u.count = 0
}

func tryParseFlowYAMLFast(raw []byte) (FlowSpec, bool) {
	if len(raw) == 0 || len(raw) > 64*1024 {
		return FlowSpec{}, false
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		return FlowSpec{}, false
	}
	if bytes.IndexByte(raw, '\t') >= 0 || bytes.IndexByte(raw, 0) >= 0 {
		return FlowSpec{}, false
	}

	src := string(raw)
	const (
		secRoot = iota
		secParams
		secSteps
	)

	var (
		spec           FlowSpec
		sec            = secRoot
		rootSeen       uint32
		itemSeen       uint32
		rootUnknown    fastYAMLUnknownTracker
		itemUnknown    fastYAMLUnknownTracker
		seqItemIndent  = -1
		seqFieldIndent = -1
	)

	n := len(src)
	pos := 0
	for pos < n {
		lineStart := pos
		nl := strings.IndexByte(src[pos:], '\n')
		var lineEnd int
		if nl < 0 {
			lineEnd = n
			pos = n
		} else {
			lineEnd = pos + nl
			pos = lineEnd + 1
		}
		if lineEnd > lineStart && src[lineEnd-1] == '\r' {
			lineEnd--
		}

		indent := 0
		for lineStart+indent < lineEnd && src[lineStart+indent] == ' ' {
			indent++
		}
		rest := src[lineStart+indent : lineEnd]
		if len(rest) == 0 || rest[0] == '#' {
			continue
		}
		if indent == 0 {
			if rest[0] == '%' || (len(rest) >= 3 && (rest[:3] == "---" || rest[:3] == "...")) {
				return FlowSpec{}, false
			}
		}

		if sec != secRoot {
			isDashItem := len(rest) >= 2 && rest[0] == '-' && rest[1] == ' '
			if indent == 0 && !(isDashItem && (seqItemIndent == -1 || seqItemIndent == 0)) {
				sec = secRoot
				seqItemIndent = -1
				seqFieldIndent = -1
			} else if isDashItem {
				if seqItemIndent == -1 {
					seqItemIndent = indent
				} else if indent != seqItemIndent {
					return FlowSpec{}, false
				}
				gap := 1
				for 1+gap < len(rest) && rest[1+gap] == ' ' {
					gap++
				}
				inlineRest := rest[1+gap:]
				if len(inlineRest) == 0 || inlineRest[0] == '#' {
					return FlowSpec{}, false
				}
				seqFieldIndent = indent + 1 + gap
				itemSeen = 0
				itemUnknown.reset()
				key, val, quoted, empty, ok := parseFastYAMLLineKV(inlineRest)
				if !ok {
					return FlowSpec{}, false
				}
				if sec == secParams {
					if spec.Params == nil {
						spec.Params = make([]FlowParam, 0, 4)
					}
					spec.Params = append(spec.Params, FlowParam{})
					if !applyFastYAMLParamField(&spec.Params[len(spec.Params)-1], key, val, quoted, empty, &itemSeen, &itemUnknown) {
						return FlowSpec{}, false
					}
				} else {
					if spec.Steps == nil {
						spec.Steps = make([]FlowStep, 0, 8)
					}
					spec.Steps = append(spec.Steps, FlowStep{})
					if !applyFastYAMLStepField(&spec.Steps[len(spec.Steps)-1], key, val, quoted, empty, &itemSeen, &itemUnknown) {
						return FlowSpec{}, false
					}
				}
				continue
			} else if seqItemIndent >= 0 && indent == seqFieldIndent {
				key, val, quoted, empty, ok := parseFastYAMLLineKV(rest)
				if !ok {
					return FlowSpec{}, false
				}
				if sec == secParams {
					if !applyFastYAMLParamField(&spec.Params[len(spec.Params)-1], key, val, quoted, empty, &itemSeen, &itemUnknown) {
						return FlowSpec{}, false
					}
				} else {
					if !applyFastYAMLStepField(&spec.Steps[len(spec.Steps)-1], key, val, quoted, empty, &itemSeen, &itemUnknown) {
						return FlowSpec{}, false
					}
				}
				continue
			} else {
				return FlowSpec{}, false
			}
		}

		if indent != 0 {
			return FlowSpec{}, false
		}
		key, val, quoted, empty, ok := parseFastYAMLLineKV(rest)
		if !ok {
			return FlowSpec{}, false
		}
		switch key {
		case "version":
			if rootSeen&(1<<0) != 0 || empty || quoted {
				return FlowSpec{}, false
			}
			v, ok := parseStrictBase10Int(val)
			if !ok {
				return FlowSpec{}, false
			}
			rootSeen |= 1 << 0
			spec.Version = v
		case "name":
			if rootSeen&(1<<1) != 0 || empty || (!quoted && isYAMLNullLiteral(val)) {
				return FlowSpec{}, false
			}
			rootSeen |= 1 << 1
			spec.Name = val
		case "description":
			if rootSeen&(1<<2) != 0 || empty || (!quoted && isYAMLNullLiteral(val)) {
				return FlowSpec{}, false
			}
			rootSeen |= 1 << 2
			spec.Description = val
		case "origin":
			if rootSeen&(1<<3) != 0 || empty || (!quoted && isYAMLNullLiteral(val)) {
				return FlowSpec{}, false
			}
			rootSeen |= 1 << 3
			spec.Origin = val
		case "read_only":
			if rootSeen&(1<<4) != 0 || empty || quoted {
				return FlowSpec{}, false
			}
			v, ok := parseYAMLBoolLiteral(val)
			if !ok {
				return FlowSpec{}, false
			}
			rootSeen |= 1 << 4
			spec.ReadOnly = v
		case "params":
			if rootSeen&(1<<5) != 0 || !empty {
				return FlowSpec{}, false
			}
			rootSeen |= 1 << 5
			sec = secParams
			seqItemIndent = -1
			seqFieldIndent = -1
		case "steps":
			if rootSeen&(1<<6) != 0 || !empty {
				return FlowSpec{}, false
			}
			rootSeen |= 1 << 6
			sec = secSteps
			seqItemIndent = -1
			seqFieldIndent = -1
		default:
			if empty || !rootUnknown.record(key) {
				return FlowSpec{}, false
			}
		}
	}

	if rootSeen == 0 && rootUnknown.count == 0 {
		return FlowSpec{}, false
	}
	return spec, true
}

func isYAMLNullLiteral(val string) bool {
	return val == "~" || val == "null" || val == "Null" || val == "NULL"
}

func parseYAMLBoolLiteral(val string) (bool, bool) {
	switch val {
	case "true", "True", "TRUE":
		return true, true
	case "false", "False", "FALSE":
		return false, true
	default:
		return false, false
	}
}

func applyFastYAMLParamField(p *FlowParam, key, val string, quoted, empty bool, seen *uint32, unknown *fastYAMLUnknownTracker) bool {
	if empty {
		return false
	}
	switch key {
	case "name":
		if *seen&(1<<0) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 0
		p.Name = val
	case "label":
		if *seen&(1<<1) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 1
		p.Label = val
	case "type":
		if *seen&(1<<2) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 2
		p.Type = val
	case "default":
		if *seen&(1<<3) != 0 {
			return false
		}
		v, ok := parseFastYAMLAnyVal(val, quoted)
		if !ok {
			return false
		}
		*seen |= 1 << 3
		p.Default = v
	case "required":
		if *seen&(1<<4) != 0 || quoted {
			return false
		}
		v, ok := parseYAMLBoolLiteral(val)
		if !ok {
			return false
		}
		*seen |= 1 << 4
		p.Required = v
	case "secret":
		if *seen&(1<<5) != 0 || quoted {
			return false
		}
		v, ok := parseYAMLBoolLiteral(val)
		if !ok {
			return false
		}
		*seen |= 1 << 5
		p.Secret = v
	case "description":
		if *seen&(1<<6) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 6
		p.Description = val
	case "options":
		return false
	default:
		return unknown.record(key)
	}
	return true
}

func applyFastYAMLStepField(st *FlowStep, key, val string, quoted, empty bool, seen *uint32, unknown *fastYAMLUnknownTracker) bool {
	if empty {
		return false
	}
	switch key {
	case "id":
		if *seen&(1<<0) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 0
		st.ID = val
	case "title":
		if *seen&(1<<1) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 1
		st.Title = val
	case "description":
		if *seen&(1<<2) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 2
		st.Description = val
	case "kind":
		if *seen&(1<<3) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 3
		st.Kind = val
	case "enabled":
		if *seen&(1<<4) != 0 || quoted {
			return false
		}
		v, ok := parseYAMLBoolLiteral(val)
		if !ok {
			return false
		}
		*seen |= 1 << 4
		b := v
		st.Enabled = &b
	case "read_only":
		if *seen&(1<<5) != 0 || quoted {
			return false
		}
		v, ok := parseYAMLBoolLiteral(val)
		if !ok {
			return false
		}
		*seen |= 1 << 5
		st.ReadOnly = v
	case "when":
		if *seen&(1<<6) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 6
		st.When = val
	case "on_error":
		if *seen&(1<<7) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 7
		st.OnError = val
	case "retry_count":
		if *seen&(1<<8) != 0 || quoted {
			return false
		}
		v, ok := parseStrictBase10Int(val)
		if !ok {
			return false
		}
		*seen |= 1 << 8
		st.RetryCount = v
	case "retry_delay_sec":
		if *seen&(1<<9) != 0 || quoted {
			return false
		}
		v, ok := parseStrictBase10Int(val)
		if !ok {
			return false
		}
		*seen |= 1 << 9
		st.RetryDelaySec = v
	case "timeout_sec":
		if *seen&(1<<10) != 0 || quoted {
			return false
		}
		v, ok := parseStrictBase10Int(val)
		if !ok {
			return false
		}
		*seen |= 1 << 10
		st.TimeoutSec = v
	case "script_dir":
		if *seen&(1<<11) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 11
		st.ScriptDir = val
	case "entry":
		if *seen&(1<<12) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 12
		st.Entry = val
	case "uses":
		if *seen&(1<<13) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 13
		st.Uses = val
	case "agent_scope":
		if *seen&(1<<14) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 14
		st.AgentScope = val
	case "agent_rule":
		if *seen&(1<<15) != 0 || (!quoted && isYAMLNullLiteral(val)) {
			return false
		}
		*seen |= 1 << 15
		st.AgentRule = val
	case "effects", "params":
		return false
	default:
		return unknown.record(key)
	}
	return true
}

func parseFastYAMLLineKV(line string) (key, val string, quoted, empty, ok bool) {
	n := len(line)
	colon := -1
	for i := 0; i < n; i++ {
		c := line[i]
		if c == ':' {
			colon = i
			break
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return "", "", false, false, false
		}
	}
	if colon <= 0 {
		return "", "", false, false, false
	}
	if colon+1 < n && line[colon+1] != ' ' {
		return "", "", false, false, false
	}
	key = line[:colon]
	i := colon + 1
	for i < n && line[i] == ' ' {
		i++
	}
	if i == n || line[i] == '#' {
		return key, "", false, true, true
	}

	valRaw := line[i:]
	vn := len(valRaw)
	switch valRaw[0] {
	case '"':
		for j := 1; j < vn; j++ {
			c := valRaw[j]
			if c == '\\' || c < 0x20 {
				return "", "", false, false, false
			}
			if c == '"' {
				if !isTrailingYAMLCommentOrSpace(valRaw[j+1:]) {
					return "", "", false, false, false
				}
				return key, valRaw[1:j], true, false, true
			}
		}
		return "", "", false, false, false
	case '\'':
		for j := 1; j < vn; j++ {
			c := valRaw[j]
			if c < 0x20 {
				return "", "", false, false, false
			}
			if c == '\'' {
				if j+1 < vn && valRaw[j+1] == '\'' {
					return "", "", false, false, false
				}
				if !isTrailingYAMLCommentOrSpace(valRaw[j+1:]) {
					return "", "", false, false, false
				}
				return key, valRaw[1:j], true, false, true
			}
		}
		return "", "", false, false, false
	case '&', '*', '!', '|', '>', '@', '`', '?', '%', '{', '}', '[', ']', ',', ':':
		return "", "", false, false, false
	case '-':
		if vn < 2 || valRaw[1] < '0' || valRaw[1] > '9' {
			return "", "", false, false, false
		}
	}

	end := vn
	for j := 0; j < vn; j++ {
		c := valRaw[j]
		if c < 0x20 || c == 0x7F || c == '{' || c == '}' || c == '[' || c == ']' {
			return "", "", false, false, false
		}
		if c == '#' && j > 0 && valRaw[j-1] == ' ' {
			end = j - 1
			break
		}
		if c == ':' && (j+1 == vn || valRaw[j+1] == ' ') {
			return "", "", false, false, false
		}
	}
	for end > 0 && valRaw[end-1] == ' ' {
		end--
	}
	if end == 0 {
		return "", "", false, false, false
	}
	return key, valRaw[:end], false, false, true
}

func isTrailingYAMLCommentOrSpace(tail string) bool {
	if len(tail) == 0 {
		return true
	}
	if tail[0] != ' ' {
		return false
	}
	i := 1
	for i < len(tail) && tail[i] == ' ' {
		i++
	}
	return i == len(tail) || tail[i] == '#'
}

func parseStrictBase10Int(val string) (int, bool) {
	if len(val) == 0 || len(val) > 10 {
		return 0, false
	}
	neg := false
	i := 0
	if val[0] == '-' {
		neg = true
		i = 1
		if len(val) == 1 {
			return 0, false
		}
	}
	if val[i] == '0' && len(val)-i > 1 {
		return 0, false
	}
	var acc int64
	for ; i < len(val); i++ {
		c := val[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		acc = acc*10 + int64(c-'0')
		if acc > 1<<31-1 {
			return 0, false
		}
	}
	if neg {
		return int(-acc), true
	}
	return int(acc), true
}

func parseFastYAMLAnyVal(val string, quoted bool) (any, bool) {
	if quoted {
		return val, true
	}
	switch val {
	case "true", "True", "TRUE":
		return true, true
	case "false", "False", "FALSE":
		return false, true
	case "~", "null", "Null", "NULL",
		"y", "Y", "yes", "Yes", "YES",
		"n", "N", "no", "No", "NO",
		"on", "On", "ON", "off", "Off", "OFF":
		return nil, false
	}
	if iv, ok := parseStrictBase10Int(val); ok {
		return iv, true
	}
	c0 := val[0]
	if (c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_' {
		return val, true
	}
	return nil, false
}

// ValidateFlowSpec enforces Schema v2 invariants.
func ValidateFlowSpec(spec FlowSpec) error {
	if spec.Version != SchemaVersionV2 {
		return fmt.Errorf("%w: unsupported version %d (expected %d)", ErrFlowInvalid, spec.Version, SchemaVersionV2)
	}
	if strings.TrimSpace(spec.Name) == "" {
		return fmt.Errorf("%w: flow name is required", ErrFlowInvalid)
	}
	switch spec.Origin {
	case "", OriginTemplate, OriginUser, OriginImported, OriginAgent:
	default:
		return fmt.Errorf("%w: invalid origin %q", ErrFlowInvalid, spec.Origin)
	}
	if len(spec.Steps) == 0 {
		return fmt.Errorf("%w: flow must declare at least one step", ErrFlowInvalid)
	}
	var seenParamArr [8]string
	var seenParamMap map[string]bool
	if len(spec.Params) > len(seenParamArr) {
		seenParamMap = make(map[string]bool, len(spec.Params))
	}
	for i, p := range spec.Params {
		name := strings.TrimSpace(p.Name)
		if name == "" || !isValidStepID(name) {
			return fmt.Errorf("%w: invalid param name %q", ErrFlowInvalid, p.Name)
		}
		if seenParamMap != nil {
			if seenParamMap[name] {
				return fmt.Errorf("%w: duplicate param %q", ErrFlowInvalid, name)
			}
			seenParamMap[name] = true
		} else {
			for j := 0; j < i; j++ {
				if seenParamArr[j] == name {
					return fmt.Errorf("%w: duplicate param %q", ErrFlowInvalid, name)
				}
			}
			seenParamArr[i] = name
		}
	}

	var seenStepArr [8]string
	var seenStepsMap map[string]bool
	if len(spec.Steps) > len(seenStepArr) {
		seenStepsMap = make(map[string]bool, len(spec.Steps))
	}
	for idx, st := range spec.Steps {
		id := strings.TrimSpace(st.ID)
		if !isValidStepID(id) {
			return fmt.Errorf("%w: step[%d] invalid id %q", ErrFlowInvalid, idx, st.ID)
		}
		if seenStepsMap != nil {
			if seenStepsMap[id] {
				return fmt.Errorf("%w: duplicate step id %q", ErrFlowInvalid, id)
			}
			seenStepsMap[id] = true
		} else {
			for j := 0; j < idx; j++ {
				if seenStepArr[j] == id {
					return fmt.Errorf("%w: duplicate step id %q", ErrFlowInvalid, id)
				}
			}
			seenStepArr[idx] = id
		}

		switch st.Kind {
		case KindScript, KindLocalScript:
			if strings.TrimSpace(st.Entry) == "" && strings.TrimSpace(st.ScriptDir) == "" {
				return fmt.Errorf("%w: step %q (%s) requires entry or script_dir", ErrFlowInvalid, id, st.Kind)
			}
			if strings.TrimSpace(st.ScriptDir) != "" {
				if _, err := ValidateSafeRelPath(st.ScriptDir); err != nil {
					return fmt.Errorf("%w: step %q script_dir: %v", ErrFlowInvalid, id, err)
				}
			}
			if strings.TrimSpace(st.Entry) != "" {
				if _, err := ValidateSafeRelPath(st.Entry); err != nil {
					return fmt.Errorf("%w: step %q entry: %v", ErrFlowInvalid, id, err)
				}
			}
		case KindApp:
			switch strings.TrimSpace(st.Uses) {
			case AppSpeedtest, AppSpeedtestAndRegister, AppSingBoxReconcile, AppSubPublish, AppAPICall:
			default:
				return fmt.Errorf("%w: step %q unsupported app uses %q", ErrFlowInvalid, id, st.Uses)
			}
		case KindAgent:
			switch strings.TrimSpace(st.AgentScope) {
			case "", AgentScopePerHost, AgentScopeAggregate:
			default:
				return fmt.Errorf("%w: step %q invalid agent_scope %q", ErrFlowInvalid, id, st.AgentScope)
			}
			if strings.TrimSpace(st.AgentRule) == "" {
				return fmt.Errorf("%w: step %q (agent) requires agent_rule", ErrFlowInvalid, id)
			}
		default:
			return fmt.Errorf("%w: step %q unsupported kind %q (must be script|app|agent|local_script)", ErrFlowInvalid, id, st.Kind)
		}

		switch strings.TrimSpace(st.OnError) {
		case "", OnErrorStop, OnErrorContinue, OnErrorRetry, OnErrorAgentRescue:
		default:
			return fmt.Errorf("%w: step %q invalid on_error %q", ErrFlowInvalid, id, st.OnError)
		}
		if st.RetryCount < 0 || st.RetryCount > 10 {
			return fmt.Errorf("%w: step %q retry_count %d out of range [0..10]", ErrFlowInvalid, id, st.RetryCount)
		}
		if st.RetryDelaySec < 0 || st.RetryDelaySec > 300 {
			return fmt.Errorf("%w: step %q retry_delay_sec %d out of range [0..300]", ErrFlowInvalid, id, st.RetryDelaySec)
		}
		if strings.TrimSpace(st.When) != "" {
			if err := ValidateWhen(st.When); err != nil {
				return fmt.Errorf("%w: step %q: %v", ErrFlowInvalid, id, err)
			}
		}
	}
	return nil
}

// MarshalFlowYAML serializes a FlowSpec cleanly with 2-space indentation.
func MarshalFlowYAML(spec FlowSpec) ([]byte, error) {
	if err := ValidateFlowSpec(spec); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(spec); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// MarshalCanonicalSkeleton produces a deterministic JSON/YAML executable skeleton
// that strictly EXCLUDES non-executable metadata (name, description, origin, step title/description)
// so renaming or editing display copy NEVER invalidates a flow's codeDigest!
func MarshalCanonicalSkeleton(spec FlowSpec) ([]byte, error) {
	type canonicalParam struct {
		Name     string `json:"name"`
		Type     string `json:"type,omitempty"`
		Default  any    `json:"default,omitempty"`
		Required bool   `json:"required,omitempty"`
		Secret   bool   `json:"secret,omitempty"`
	}
	type canonicalStep struct {
		ID            string         `json:"id"`
		Kind          string         `json:"kind"`
		Enabled       bool           `json:"enabled"`
		ReadOnly      bool           `json:"read_only,omitempty"`
		When          string         `json:"when,omitempty"`
		OnError       string         `json:"on_error"`
		RetryCount    int            `json:"retry_count,omitempty"`
		RetryDelaySec int            `json:"retry_delay_sec,omitempty"`
		TimeoutSec    int            `json:"timeout_sec,omitempty"`
		ScriptDir     string         `json:"script_dir,omitempty"`
		Entry         string         `json:"entry,omitempty"`
		Uses          string         `json:"uses,omitempty"`
		AgentScope    string         `json:"agent_scope,omitempty"`
		AgentRule     string         `json:"agent_rule,omitempty"`
		Effects       []string       `json:"effects,omitempty"`
		Params        map[string]any `json:"params,omitempty"`
	}
	type canonicalFlow struct {
		Version  int              `json:"version"`
		ReadOnly bool             `json:"read_only,omitempty"`
		Params   []canonicalParam `json:"params,omitempty"`
		Steps    []canonicalStep  `json:"steps"`
	}

	cf := canonicalFlow{
		Version:  spec.Version,
		ReadOnly: spec.ReadOnly,
	}
	for _, p := range spec.Params {
		cf.Params = append(cf.Params, canonicalParam{
			Name:     strings.TrimSpace(p.Name),
			Type:     strings.TrimSpace(p.Type),
			Default:  p.Default,
			Required: p.Required,
			Secret:   p.Secret,
		})
	}
	for _, st := range spec.Steps {
		eff := append([]string(nil), st.Effects...)
		sort.Strings(eff)
		scriptDir := strings.TrimSpace(st.ScriptDir)
		if scriptDir != "" {
			if c, err := ValidateSafeRelPath(scriptDir); err == nil {
				scriptDir = c
			}
		}
		entry := strings.TrimSpace(st.Entry)
		if entry != "" {
			if c, err := ValidateSafeRelPath(entry); err == nil {
				entry = c
			}
		}
		cf.Steps = append(cf.Steps, canonicalStep{
			ID:            strings.TrimSpace(st.ID),
			Kind:          strings.TrimSpace(st.Kind),
			Enabled:       st.IsEnabled(),
			ReadOnly:      st.ReadOnly,
			When:          strings.TrimSpace(st.When),
			OnError:       st.EffectiveOnError(),
			RetryCount:    st.RetryCount,
			RetryDelaySec: st.RetryDelaySec,
			TimeoutSec:    st.TimeoutSec,
			ScriptDir:     scriptDir,
			Entry:         entry,
			Uses:          strings.TrimSpace(st.Uses),
			AgentScope:    strings.TrimSpace(st.AgentScope),
			AgentRule:     strings.TrimSpace(st.AgentRule),
			Effects:       eff,
			Params:        st.Params,
		})
	}
	// encoding/json deterministically sorts all map keys recursively.
	return json.MarshalIndent(cf, "", "  ")
}

// PatchFlowYAML mutates existing flow.yaml via gopkg.in/yaml.v3 *yaml.Node AST,
// preserving existing user/AI comments, formatting, and key ordering!
func PatchFlowYAML(existingRaw []byte, patch FlowYAMLPatch) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(existingRaw, &doc); err != nil {
		return nil, fmt.Errorf("%w: unmarshal AST: %v", ErrFlowInvalid, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: root YAML document must be a mapping", ErrFlowInvalid)
	}
	root := doc.Content[0]

	if patch.Name != nil {
		setMappingScalar(root, "name", *patch.Name)
	}
	if patch.Description != nil {
		setMappingScalar(root, "description", *patch.Description)
	}
	if patch.Origin != nil {
		setMappingScalar(root, "origin", *patch.Origin)
	}
	if patch.ReadOnly != nil {
		setMappingBool(root, "read_only", *patch.ReadOnly)
	}
	if patch.Params != nil {
		node, err := encodeToYAMLNode(*patch.Params)
		if err != nil {
			return nil, err
		}
		setMappingNode(root, "params", node)
	}

	stepsNode := findMappingValue(root, "steps")
	if stepsNode == nil && (len(patch.AddSteps) > 0 || len(patch.StepPatches) > 0) {
		stepsNode = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		setMappingNode(root, "steps", stepsNode)
	}

	if stepsNode != nil && stepsNode.Kind == yaml.SequenceNode {
		// 1. Apply per-step partial patches in-place preserving step comments and key order.
		for _, sp := range patch.StepPatches {
			stepMap := findStepMappingByID(stepsNode, sp.ID)
			if stepMap == nil {
				return nil, fmt.Errorf("%w: step %q not found for patch", ErrFlowInvalid, sp.ID)
			}
			if sp.Title != nil {
				setMappingScalar(stepMap, "title", *sp.Title)
			}
			if sp.Description != nil {
				setMappingScalar(stepMap, "description", *sp.Description)
			}
			if sp.Enabled != nil {
				setMappingBool(stepMap, "enabled", *sp.Enabled)
			}
			if sp.ReadOnly != nil {
				setMappingBool(stepMap, "read_only", *sp.ReadOnly)
			}
			if sp.When != nil {
				if strings.TrimSpace(*sp.When) == "" {
					deleteMappingKey(stepMap, "when")
				} else {
					setMappingScalar(stepMap, "when", *sp.When)
				}
			}
			if sp.OnError != nil {
				setMappingScalar(stepMap, "on_error", *sp.OnError)
			}
			if sp.RetryCount != nil {
				setMappingInt(stepMap, "retry_count", *sp.RetryCount)
			}
			if sp.RetryDelaySec != nil {
				setMappingInt(stepMap, "retry_delay_sec", *sp.RetryDelaySec)
			}
			if sp.TimeoutSec != nil {
				setMappingInt(stepMap, "timeout_sec", *sp.TimeoutSec)
			}
			if sp.ScriptDir != nil {
				setMappingScalar(stepMap, "script_dir", *sp.ScriptDir)
			}
			if sp.Entry != nil {
				setMappingScalar(stepMap, "entry", *sp.Entry)
			}
			if sp.Uses != nil {
				setMappingScalar(stepMap, "uses", *sp.Uses)
			}
			if sp.AgentScope != nil {
				setMappingScalar(stepMap, "agent_scope", *sp.AgentScope)
			}
			if sp.AgentRule != nil {
				setMappingScalar(stepMap, "agent_rule", *sp.AgentRule)
			}
			if sp.Params != nil {
				if sp.ReplaceParams {
					pNode, err := encodeToYAMLNode(sp.Params)
					if err != nil {
						return nil, err
					}
					setMappingNode(stepMap, "params", pNode)
				} else {
					existingParams := findMappingValue(stepMap, "params")
					if existingParams == nil || existingParams.Kind != yaml.MappingNode {
						existingParams = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
						setMappingNode(stepMap, "params", existingParams)
					}
					keys := make([]string, 0, len(sp.Params))
					for k := range sp.Params {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						v := sp.Params[k]
						if v == nil {
							deleteMappingKey(existingParams, k)
							continue
						}
						vNode, err := encodeToYAMLNode(v)
						if err != nil {
							return nil, err
						}
						setMappingNode(existingParams, k, vNode)
					}
				}
			}
		}

		// 2. Remove requested steps.
		if len(patch.RemoveSteps) > 0 {
			rmSet := make(map[string]bool, len(patch.RemoveSteps))
			for _, id := range patch.RemoveSteps {
				rmSet[strings.TrimSpace(id)] = true
			}
			kept := make([]*yaml.Node, 0, len(stepsNode.Content))
			for _, item := range stepsNode.Content {
				if rmSet[stepNodeID(item)] {
					continue
				}
				kept = append(kept, item)
			}
			stepsNode.Content = kept
		}

		// 3. Append new steps.
		for _, add := range patch.AddSteps {
			n, err := encodeToYAMLNode(add)
			if err != nil {
				return nil, err
			}
			stepsNode.Content = append(stepsNode.Content, n)
		}

		// 4. Reorder steps cleanly while preserving each step's YAML AST & comments.
		if len(patch.ReorderIDs) > 0 {
			byID := make(map[string]*yaml.Node, len(stepsNode.Content))
			for _, item := range stepsNode.Content {
				byID[stepNodeID(item)] = item
			}
			reordered := make([]*yaml.Node, 0, len(stepsNode.Content))
			seen := make(map[string]bool, len(stepsNode.Content))
			for _, id := range patch.ReorderIDs {
				if n, ok := byID[id]; ok && !seen[id] {
					reordered = append(reordered, n)
					seen[id] = true
				}
			}
			for _, item := range stepsNode.Content {
				id := stepNodeID(item)
				if !seen[id] {
					reordered = append(reordered, item)
				}
			}
			stepsNode.Content = reordered
		}
	}

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}

	// Re-validate the patched YAML against Schema v2 before accepting!
	if _, err := ParseFlowYAML(out.Bytes()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func findMappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func setMappingNode(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			// Preserve existing line/head/foot comments on the value node if caller didn't attach any.
			prev := m.Content[i+1]
			if val.LineComment == "" {
				val.LineComment = prev.LineComment
			}
			if val.HeadComment == "" {
				val.HeadComment = prev.HeadComment
			}
			if val.FootComment == "" {
				val.FootComment = prev.FootComment
			}
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		val,
	)
}

func setMappingScalar(m *yaml.Node, key, value string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1].Kind = yaml.ScalarNode
			m.Content[i+1].Tag = "!!str"
			m.Content[i+1].Value = value
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value},
	)
}

func setMappingBool(m *yaml.Node, key string, value bool) {
	strVal := "false"
	if value {
		strVal = "true"
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1].Kind = yaml.ScalarNode
			m.Content[i+1].Tag = "!!bool"
			m.Content[i+1].Value = strVal
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strVal},
	)
}

func setMappingInt(m *yaml.Node, key string, value int) {
	strVal := strconv.Itoa(value)
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1].Kind = yaml.ScalarNode
			m.Content[i+1].Tag = "!!int"
			m.Content[i+1].Value = strVal
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strVal},
	)
}

func deleteMappingKey(m *yaml.Node, key string) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func stepNodeID(item *yaml.Node) string {
	v := findMappingValue(item, "id")
	if v == nil {
		return ""
	}
	return strings.TrimSpace(v.Value)
}

func findStepMappingByID(stepsSeq *yaml.Node, id string) *yaml.Node {
	target := strings.TrimSpace(id)
	for _, item := range stepsSeq.Content {
		if item.Kind == yaml.MappingNode && stepNodeID(item) == target {
			return item
		}
	}
	return nil
}

func encodeToYAMLNode(v any) (*yaml.Node, error) {
	raw, err := yaml.Marshal(v)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		return doc.Content[0], nil
	}
	return &doc, nil
}
