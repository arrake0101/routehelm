package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	reValidSlug   = regexp.MustCompile(`^[a-z0-9_][a-z0-9_-]{0,63}$`)
	reValidStepID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
)

// ValidateSlug checks that a flow slug is safe for use as a directory name under <DataDir>/flows/.
func ValidateSlug(slug string) error {
	s := strings.TrimSpace(slug)
	if !reValidSlug.MatchString(s) {
		return fmt.Errorf("%w: %q must match %s", ErrInvalidSlug, slug, reValidSlug.String())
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
	if !reValidSlug.MatchString(out) {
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

// ValidateSafeRelPath validates a forward-slash relative path inside a flow directory.
func ValidateSafeRelPath(rel string) (string, error) {
	raw := strings.TrimSpace(rel)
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
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains("/"+cleaned+"/", "/../") {
		return "", fmt.Errorf("%w: traversal in %q", ErrPathEscape, rel)
	}
	if cleaned == ".rh-undo" || strings.HasPrefix(cleaned, ".rh-undo/") {
		return "", fmt.Errorf("%w: internal undo directory %q is protected", ErrPathEscape, rel)
	}
	return cleaned, nil
}

// ParseFlowYAML unmarshals and validates a Schema v2 flow.yaml.
func ParseFlowYAML(raw []byte) (FlowSpec, error) {
	var spec FlowSpec
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&spec); err != nil {
		return FlowSpec{}, fmt.Errorf("%w: parse yaml: %v", ErrFlowInvalid, err)
	}
	if err := ValidateFlowSpec(spec); err != nil {
		return FlowSpec{}, err
	}
	return spec, nil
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
	seenParam := make(map[string]bool, len(spec.Params))
	for _, p := range spec.Params {
		name := strings.TrimSpace(p.Name)
		if name == "" || !reValidStepID.MatchString(name) {
			return fmt.Errorf("%w: invalid param name %q", ErrFlowInvalid, p.Name)
		}
		if seenParam[name] {
			return fmt.Errorf("%w: duplicate param %q", ErrFlowInvalid, name)
		}
		seenParam[name] = true
	}

	seenSteps := make(map[string]bool, len(spec.Steps))
	for idx, st := range spec.Steps {
		id := strings.TrimSpace(st.ID)
		if !reValidStepID.MatchString(id) {
			return fmt.Errorf("%w: step[%d] invalid id %q", ErrFlowInvalid, idx, st.ID)
		}
		if seenSteps[id] {
			return fmt.Errorf("%w: duplicate step id %q", ErrFlowInvalid, id)
		}
		seenSteps[id] = true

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
			case AppSpeedtestAndRegister, AppSingBoxReconcile, AppSubPublish, AppAPICall:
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
			if _, err := ParseWhen(st.When); err != nil {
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
