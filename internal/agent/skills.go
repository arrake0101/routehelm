package agent

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LoadSkillsReadOnly reads data/skills/*/SKILL.md without mutating any files.
func LoadSkillsReadOnly() []SkillSOP {
	skillsDir := resolveSkillsDir()
	if skillsDir == "" {
		return nil
	}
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
		raw, err := os.ReadFile(mdPath)
		if err != nil {
			continue
		}
		name, desc, body := parseSkillMarkdown(ent.Name(), string(raw))
		out = append(out, SkillSOP{
			ID:          ent.Name(),
			Name:        name,
			Description: desc,
			Content:     body,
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
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "---") {
		rest := strings.TrimPrefix(trimmed, "---")
		if end := strings.Index(rest, "\n---"); end >= 0 {
			fm := rest[:end]
			body = strings.TrimSpace(rest[end+4:])
			for _, line := range strings.Split(fm, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "name:") {
					name = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "name:")), `"'`)
				} else if strings.HasPrefix(line, "description:") {
					desc = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "description:")), `"'`)
				}
			}
			return name, desc, body
		}
	}
	return name, desc, trimmed
}
