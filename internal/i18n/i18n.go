package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
)

//go:embed locales/en-US.json locales/zh-CN.json
var builtinFS embed.FS

type LocaleInfo struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	BuiltIn  bool    `json:"builtIn"`
	Coverage float64 `json:"coverage"`
	Valid    bool    `json:"valid"`
	Error    string  `json:"error,omitempty"`
}

type Engine struct {
	mu         sync.RWMutex
	localesDir string
	onWarn     func(string)
	builtin    map[string]map[string]string
	external   map[string]map[string]string
	infos      map[string]LocaleInfo
}

func NewEngine(localesDir string, onWarn func(string)) (*Engine, error) {
	e := &Engine{
		localesDir: strings.TrimSpace(localesDir),
		onWarn:     onWarn,
		builtin:    make(map[string]map[string]string),
		external:   make(map[string]map[string]string),
		infos:      make(map[string]LocaleInfo),
	}
	if err := e.loadBuiltins(); err != nil {
		return nil, err
	}
	if err := e.ReloadExternal(); err != nil {
		e.warn(err.Error())
	}
	return e, nil
}

func (e *Engine) loadBuiltins() error {
	for _, code := range []string{"en-US", "zh-CN"} {
		raw, err := builtinFS.ReadFile("locales/" + code + ".json")
		if err != nil {
			return fmt.Errorf("read builtin locale %s: %w", code, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			return fmt.Errorf("parse builtin locale %s: %w", code, err)
		}
		e.builtin[code] = m
	}
	return nil
}

func (e *Engine) ReloadExternal() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.external = make(map[string]map[string]string)
	e.infos = make(map[string]LocaleInfo)

	baseKeys := e.nonMetaKeys(e.builtin["en-US"])
	baseCount := len(baseKeys)

	for code, cat := range e.builtin {
		cov := computeCoverage(baseKeys, cat)
		name := cat["_meta.name"]
		if name == "" {
			name = code
		}
		e.infos[code] = LocaleInfo{
			Code:     code,
			Name:     name,
			BuiltIn:  true,
			Coverage: cov,
			Valid:    true,
		}
	}

	if e.localesDir == "" {
		return nil
	}
	entries, err := os.ReadDir(e.localesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read locales dir %s: %w", e.localesDir, err)
	}

	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".json") {
			continue
		}
		code := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
		fullPath := filepath.Join(e.localesDir, ent.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			msg := fmt.Sprintf("read external locale %s: %v", ent.Name(), err)
			e.warn(msg)
			e.infos[code] = LocaleInfo{Code: code, Name: code, BuiltIn: false, Valid: false, Error: msg}
			continue
		}
		var parsed map[string]string
		if err := json.Unmarshal(raw, &parsed); err != nil {
			msg := fmt.Sprintf("malformed external locale %s: %v", ent.Name(), err)
			e.warn(msg)
			e.infos[code] = LocaleInfo{Code: code, Name: code, BuiltIn: false, Valid: false, Error: msg}
			continue
		}
		e.external[code] = parsed
		name := parsed["_meta.name"]
		if name == "" {
			name = code
		}
		cov := 0.0
		if baseCount > 0 {
			cov = computeCoverage(baseKeys, parsed)
		}
		e.infos[code] = LocaleInfo{
			Code:     code,
			Name:     name,
			BuiltIn:  false,
			Coverage: cov,
			Valid:    true,
		}
	}
	return nil
}

func (e *Engine) ListLocales() []LocaleInfo {
	e.mu.RLock()
	defer e.mu.RUnlock()

	out := make([]LocaleInfo, 0, len(e.infos))
	for _, info := range e.infos {
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].BuiltIn != out[j].BuiltIn {
			return out[i].BuiltIn
		}
		return out[i].Code < out[j].Code
	})
	return out
}

func (e *Engine) Catalog(locale string) map[string]string {
	e.mu.RLock()
	defer e.mu.RUnlock()

	merged := make(map[string]string, len(e.builtin["en-US"]))
	for k, v := range e.builtin["en-US"] {
		if !strings.HasPrefix(k, "_meta.") {
			merged[k] = v
		}
	}

	resolved := e.matchLocaleLocked(locale)
	if base, ok := e.builtin[resolved]; ok {
		for k, v := range base {
			if !strings.HasPrefix(k, "_meta.") && v != "" {
				merged[k] = v
			}
		}
	}
	if ext, ok := e.external[resolved]; ok {
		for k, v := range ext {
			if !strings.HasPrefix(k, "_meta.") && v != "" {
				merged[k] = v
			}
		}
	}
	return merged
}

func (e *Engine) T(locale, key string, vars ...map[string]any) string {
	e.mu.RLock()
	resolved := e.matchLocaleLocked(locale)
	val := ""
	if ext, ok := e.external[resolved]; ok {
		val = ext[key]
	}
	if val == "" {
		if b, ok := e.builtin[resolved]; ok {
			val = b[key]
		}
	}
	if val == "" {
		val = e.builtin["en-US"][key]
	}
	e.mu.RUnlock()

	if val == "" {
		return key
	}
	if len(vars) > 0 && vars[0] != nil {
		for k, v := range vars[0] {
			val = strings.ReplaceAll(val, "{{"+k+"}}", fmt.Sprint(v))
		}
	}
	return val
}

func (e *Engine) ResolveEffectiveUILocale(setting, osLocale string) string {
	s := strings.TrimSpace(setting)
	if s == "" || strings.EqualFold(s, "auto") {
		s = strings.TrimSpace(osLocale)
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.matchLocaleLocked(s)
}

func (e *Engine) ResolveAgentReplyLocale(replyPolicy, uiLocale, promptText string) string {
	switch strings.TrimSpace(replyPolicy) {
	case "", "follow-prompt":
		if containsCJK(promptText) {
			return "zh-CN"
		}
		if strings.TrimSpace(promptText) != "" {
			return "en-US"
		}
		return e.ResolveEffectiveUILocale(uiLocale, "en-US")
	case "follow-ui":
		return e.ResolveEffectiveUILocale(uiLocale, "en-US")
	default:
		e.mu.RLock()
		defer e.mu.RUnlock()
		return e.matchLocaleLocked(replyPolicy)
	}
}

// RenderRefundTicketHeader renders export.refund.header obeying exportLocale independently of ui.locale.
func (e *Engine) RenderRefundTicketHeader(exportLocale, hostName, reason string) string {
	loc := strings.TrimSpace(exportLocale)
	if loc == "" {
		loc = "en-US"
	}
	return e.T(loc, "export.refund.header", map[string]any{
		"host":   hostName,
		"reason": reason,
	})
}

// IsPureASCII verifies every rune is <= 0x7F (used for protocol names, vault:// handles, diff headers, mono zones).
func IsPureASCII(s string) bool {
	for _, r := range s {
		if r > 0x7F {
			return false
		}
	}
	return true
}

func ValidateASCIIInvariant(zone, s string) error {
	if !IsPureASCII(s) {
		return fmt.Errorf("non-ASCII character detected in %s", zone)
	}
	return nil
}

func (e *Engine) matchLocaleLocked(code string) string {
	c := strings.TrimSpace(code)
	if c == "" {
		return "en-US"
	}
	if _, ok := e.external[c]; ok {
		return c
	}
	if _, ok := e.builtin[c]; ok {
		return c
	}
	for k := range e.external {
		if strings.EqualFold(k, c) {
			return k
		}
	}
	for k := range e.builtin {
		if strings.EqualFold(k, c) {
			return k
		}
	}
	lang := strings.ToLower(strings.SplitN(strings.ReplaceAll(c, "_", "-"), "-", 2)[0])
	switch lang {
	case "zh":
		return "zh-CN"
	case "en":
		return "en-US"
	}
	for k := range e.external {
		if strings.HasPrefix(strings.ToLower(k), lang+"-") {
			return k
		}
	}
	return "en-US"
}

func (e *Engine) nonMetaKeys(cat map[string]string) []string {
	keys := make([]string, 0, len(cat))
	for k := range cat {
		if !strings.HasPrefix(k, "_meta.") {
			keys = append(keys, k)
		}
	}
	return keys
}

func computeCoverage(baseKeys []string, target map[string]string) float64 {
	if len(baseKeys) == 0 {
		return 100
	}
	hits := 0
	for _, k := range baseKeys {
		if strings.TrimSpace(target[k]) != "" {
			hits++
		}
	}
	return float64(hits) * 100.0 / float64(len(baseKeys))
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han) {
			return true
		}
	}
	return false
}

func (e *Engine) warn(msg string) {
	if e.onWarn != nil {
		e.onWarn(msg)
	}
}
