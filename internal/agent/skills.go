package agent

import (
	"embed"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"routehelm/internal/lazyre"
	"sort"
	"strings"
)

//go:embed builtin_skills/*/SKILL.md
var embeddedBuiltinSkillsFS embed.FS

const MaxSkillFileBytes = 64 * 1024 // 64 KiB cap per SKILL.md to prevent OOM & prompt bloat

var reSkillSlug = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9_-]{1,48}$`}

// IsValidSkillSlug validates a strict lowercase slug with zero path traversal risk.
func IsValidSkillSlug(slug string) bool {
	return reSkillSlug.MatchString(strings.TrimSpace(slug))
}

// LoadSkillsReadOnly reads embedded built-in SKILL.md files and overlays any disk data/skills/*/SKILL.md
// without mutating any files. Works even when bin/routehelm.exe is launched outside the repo cwd.
func LoadSkillsReadOnly() []SkillSOP {
	byID := make(map[string]SkillSOP)
	if sub, err := fs.Sub(embeddedBuiltinSkillsFS, "builtin_skills"); err == nil {
		for _, s := range loadSkillsFromEmbedFS(sub, "builtin") {
			byID[s.ID] = s
		}
	}
	if skillsDir := resolveSkillsDir(); skillsDir != "" {
		for _, s := range loadSkillsFromDir(skillsDir, "builtin") {
			byID[s.ID] = s
		}
	}
	if len(byID) == 0 {
		return nil
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]SkillSOP, 0, len(ids))
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out
}

// LoadSkillsWithUserDir loads both built-in read-only skills and user-saved <homeDir>/skills/*/SKILL.md.
// User skills override built-in skills with the same slug and are sorted deterministically by ID.
func LoadSkillsWithUserDir(homeDir string) []SkillSOP {
	byID := make(map[string]SkillSOP)
	for _, s := range LoadSkillsReadOnly() {
		byID[s.ID] = s
	}
	cleanHome := strings.TrimSpace(homeDir)
	if cleanHome != "" {
		userDir := filepath.Join(cleanHome, "skills")
		for _, s := range loadSkillsFromDir(userDir, "user") {
			byID[s.ID] = s
		}
	}
	if len(byID) == 0 {
		return nil
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]SkillSOP, 0, len(ids))
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out
}

// SaveUserSkill writes a validated user skill strictly inside <homeDir>/skills/<slug>/SKILL.md.
func SaveUserSkill(homeDir, slug, title, description, content string) (string, error) {
	cleanHome := strings.TrimSpace(homeDir)
	if cleanHome == "" {
		return "", fmt.Errorf("%w: homeDir is not configured", ErrInvalidInput)
	}
	cleanSlug := strings.ToLower(strings.TrimSpace(slug))
	if !IsValidSkillSlug(cleanSlug) {
		return "", fmt.Errorf("%w: invalid skill slug %q (must match ^[a-z0-9][a-z0-9_-]{1,48}$)", ErrInvalidInput, slug)
	}
	cleanContent := strings.TrimSpace(content)
	if cleanContent == "" {
		return "", fmt.Errorf("%w: skill content cannot be empty", ErrInvalidInput)
	}
	rendered := FormatSkillMarkdown(cleanSlug, title, description, cleanContent)
	if len(rendered)+1 > MaxSkillFileBytes {
		return "", fmt.Errorf("%w: skill content exceeds max size (%d bytes)", ErrInvalidInput, MaxSkillFileBytes)
	}

	absBase, err := filepath.Abs(filepath.Join(cleanHome, "skills"))
	if err != nil {
		return "", err
	}
	skillDir := filepath.Join(absBase, cleanSlug)
	absSkillDir, err := filepath.Abs(skillDir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absBase, absSkillDir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.ContainsAny(rel, `/\`) {
		return "", fmt.Errorf("%w: skill path escapes skills directory", ErrInvalidInput)
	}
	if err := os.MkdirAll(absSkillDir, 0o700); err != nil {
		return "", fmt.Errorf("create skill dir: %w", err)
	}
	target := filepath.Join(absSkillDir, "SKILL.md")
	tmpFile, err := os.CreateTemp(absSkillDir, "SKILL.*.tmp")
	if err != nil {
		return "", fmt.Errorf("create skill temp: %w", err)
	}
	tmp := tmpFile.Name()
	if _, err := tmpFile.WriteString(rendered + "\n"); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return "", fmt.Errorf("write skill temp: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return "", fmt.Errorf("sync skill temp: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("close skill temp: %w", err)
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("commit skill file: %w", err)
	}
	return target, nil
}

// FormatSkillMarkdown ensures the saved SKILL.md carries standard YAML frontmatter.
func FormatSkillMarkdown(slug, title, description, content string) string {
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "---\n") || strings.HasPrefix(trimmed, "---\r\n") {
		return trimmed
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = strings.TrimSpace(slug)
	}
	cleanDesc := strings.TrimSpace(description)
	cleanTitle = strings.NewReplacer("\r", " ", "\n", " ", `"`, "'").Replace(cleanTitle)
	cleanDesc = strings.NewReplacer("\r", " ", "\n", " ", `"`, "'").Replace(cleanDesc)

	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString(fmt.Sprintf("name: %q\n", cleanTitle))
	if cleanDesc != "" {
		sb.WriteString(fmt.Sprintf("description: %q\n", cleanDesc))
	}
	sb.WriteString("---\n\n")
	sb.WriteString(trimmed)
	return sb.String()
}

// skillsDirSignature computes a lightweight stat-only cache key across both built-in
// and user skills directories so reloadSkills() skips file reads & Markdown parsing
// whenever no SKILL.md files were added, removed, or modified.
func skillsDirSignature(homeDir string) string {
	var b strings.Builder
	writeDirSig := func(prefix, dir string) {
		b.WriteString(prefix)
		b.WriteByte('=')
		b.WriteString(dir)
		b.WriteByte(';')
		if dir == "" {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			b.WriteString("err;")
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			mdPath := filepath.Join(dir, ent.Name(), "SKILL.md")
			info, serr := os.Stat(mdPath)
			if serr != nil {
				continue
			}
			fmt.Fprintf(&b, "%s:%d:%d;", ent.Name(), info.Size(), info.ModTime().UnixNano())
		}
	}
	b.WriteString("embed=v1;")
	writeDirSig("b", resolveSkillsDir())
	cleanHome := strings.TrimSpace(homeDir)
	if cleanHome != "" {
		writeDirSig("u", filepath.Join(cleanHome, "skills"))
	} else {
		writeDirSig("u", "")
	}
	return b.String()
}

func loadSkillsFromDir(skillsDir, source string) []SkillSOP {
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	var out []SkillSOP
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		mdPath := filepath.Join(skillsDir, ent.Name(), "SKILL.md")
		f, err := os.Open(mdPath)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, MaxSkillFileBytes))
		_ = f.Close()
		if err != nil || len(raw) == 0 {
			continue
		}
		name, desc, body := parseSkillMarkdown(ent.Name(), string(raw))
		out = append(out, SkillSOP{
			ID:          ent.Name(),
			Name:        name,
			Description: desc,
			Content:     body,
			Source:      source,
		})
	}
	return out
}

func loadSkillsFromEmbedFS(fsys fs.FS, source string) []SkillSOP {
	if fsys == nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []SkillSOP
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		raw, rerr := fs.ReadFile(fsys, ent.Name()+"/SKILL.md")
		if rerr != nil || len(raw) == 0 {
			continue
		}
		if len(raw) > MaxSkillFileBytes {
			raw = raw[:MaxSkillFileBytes]
		}
		name, desc, body := parseSkillMarkdown(ent.Name(), string(raw))
		out = append(out, SkillSOP{
			ID:          ent.Name(),
			Name:        name,
			Description: desc,
			Content:     body,
			Source:      source,
		})
	}
	return out
}

func resolveSkillsDir() string {
	candidates := []string{
		strings.TrimSpace(os.Getenv("ROUTEHELM_SKILLS_DIR")),
	}
	if legacy := strings.TrimSpace(os.Getenv("ROUTEHELM_LEGACY_DATA_DIR")); legacy != "" {
		candidates = append(candidates, filepath.Join(legacy, "skills"))
	}
	candidates = append(candidates, filepath.Join("data", "skills"))
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "data", "skills"),
			filepath.Join(exeDir, "..", "data", "skills"),
		)
	}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}

func parseSkillMarkdown(fallbackID, raw string) (name, desc, body string) {
	name = fallbackID
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if strings.HasPrefix(trimmed, "---") {
		rest := strings.TrimPrefix(trimmed, "---")
		if end := strings.Index(rest, "\n---"); end >= 0 {
			fm := rest[:end]
			body = strings.TrimSpace(rest[end+4:])
			for _, line := range strings.Split(fm, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "name:") {
					if parsed := strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "name:")), `"'`); parsed != "" {
						name = parsed
					}
				} else if strings.HasPrefix(line, "description:") {
					desc = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "description:")), `"'`)
				}
			}
			return name, desc, body
		}
	}
	return name, desc, trimmed
}
