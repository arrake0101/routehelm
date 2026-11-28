package workflow

import (
	"fmt"
	"strings"

	"routehelm/internal/workflow/blocks"
)

func ValidateDAG(def Definition, reg *blocks.Registry) ValidationReport {
	var issues []ValidationIssue

	if len(def.Nodes) == 0 {
		issues = append(issues, ValidationIssue{
			Code:    "EMPTY_WORKFLOW",
			Message: "workflow must contain at least one node",
		})
		return ValidationReport{Valid: false, Issues: issues}
	}

	nodeMap := make(map[string]Node, len(def.Nodes))
	metaMap := make(map[string]blocks.BlockMeta, len(def.Nodes))
	var triggers []string

	for _, n := range def.Nodes {
		id := strings.TrimSpace(n.ID)
		if id == "" {
			issues = append(issues, ValidationIssue{
				Code:    "EMPTY_NODE_ID",
				Message: "node id cannot be empty",
			})
			continue
		}
		if _, dup := nodeMap[id]; dup {
			issues = append(issues, ValidationIssue{
				NodeID:  id,
				Code:    "DUPLICATE_NODE_ID",
				Message: fmt.Sprintf("duplicate node id %q", id),
			})
			continue
		}
		nodeMap[id] = n

		if reg != nil {
			ex, ok := reg.Get(n.BlockType)
			if !ok {
				issues = append(issues, ValidationIssue{
					NodeID:  id,
					Code:    "UNKNOWN_BLOCK_TYPE",
					Message: fmt.Sprintf("unknown block type %q", n.BlockType),
				})
			} else {
				metaMap[id] = ex.Meta()
				if err := ex.Validate(n.Params); err != nil {
					issues = append(issues, ValidationIssue{
						NodeID:  id,
						Code:    "INVALID_BLOCK_PARAMS",
						Message: err.Error(),
					})
				}
				if ex.Meta().Category == "trigger" {
					triggers = append(triggers, id)
				}
			}
		}
	}

	if len(triggers) == 0 {
		issues = append(issues, ValidationIssue{
			Code:    "MISSING_TRIGGER",
			Message: "workflow must include at least one trigger node",
		})
	}

	adj := make(map[string][]Edge, len(def.Nodes))
	inDegree := make(map[string]int, len(def.Nodes))
	for id := range nodeMap {
		inDegree[id] = 0
	}

	for _, e := range def.Edges {
		from := strings.TrimSpace(e.FromNodeID)
		to := strings.TrimSpace(e.ToNodeID)
		if from == "" || to == "" {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				Code:    "EMPTY_EDGE_ENDPOINT",
				Message: "edge source and target cannot be empty",
			})
			continue
		}
		if _, ok := nodeMap[from]; !ok {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				Code:    "UNKNOWN_SOURCE_NODE",
				Message: fmt.Sprintf("edge references unknown source node %q", from),
			})
			continue
		}
		if _, ok := nodeMap[to]; !ok {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				Code:    "UNKNOWN_TARGET_NODE",
				Message: fmt.Sprintf("edge references unknown target node %q", to),
			})
			continue
		}
		if from == to {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				NodeID:  from,
				Code:    "SELF_LOOP",
				Message: fmt.Sprintf("self-loop edge on node %q is not allowed", from),
			})
			continue
		}
		port := strings.TrimSpace(e.FromPort)
		if port == "" {
			port = "pass"
		}
		if meta, ok := metaMap[from]; ok && len(meta.Ports) > 0 {
			portValid := false
			for _, p := range meta.Ports {
				if p == port {
					portValid = true
					break
				}
			}
			if !portValid {
				issues = append(issues, ValidationIssue{
					EdgeID:  e.ID,
					NodeID:  from,
					Code:    "INVALID_PORT",
					Message: fmt.Sprintf("node %q (%s) has no output port %q", from, meta.Type, port),
				})
			}
		}
		adj[from] = append(adj[from], e)
		inDegree[to]++
	}

	// Kahn's topological sort for cycle detection
	queue := make([]string, 0, len(nodeMap))
	for _, n := range def.Nodes {
		if _, ok := nodeMap[n.ID]; ok && inDegree[n.ID] == 0 {
			queue = append(queue, n.ID)
		}
	}
	var order []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		for _, e := range adj[cur] {
			inDegree[e.ToNodeID]--
			if inDegree[e.ToNodeID] == 0 {
				queue = append(queue, e.ToNodeID)
			}
		}
	}
	if len(order) < len(nodeMap) {
		issues = append(issues, ValidationIssue{
			Code:    "DAG_CYCLE",
			Message: ErrDAGCycle.Error(),
		})
	}

	// Reachability from trigger nodes (detect orphan/disconnected nodes)
	if len(triggers) > 0 {
		visited := make(map[string]bool, len(nodeMap))
		bfs := append([]string(nil), triggers...)
		for _, t := range triggers {
			visited[t] = true
		}
		for len(bfs) > 0 {
			cur := bfs[0]
			bfs = bfs[1:]
			for _, e := range adj[cur] {
				if !visited[e.ToNodeID] {
					visited[e.ToNodeID] = true
					bfs = append(bfs, e.ToNodeID)
				}
			}
		}
		for _, n := range def.Nodes {
			if _, ok := nodeMap[n.ID]; ok && !visited[n.ID] {
				issues = append(issues, ValidationIssue{
					NodeID:  n.ID,
					Code:    "ORPHAN_NODE",
					Message: fmt.Sprintf("node %q is disconnected/unreachable from any trigger", n.ID),
				})
			}
		}
	}

	// Gate branch completeness check (gate.if_switch must have at least one outgoing branch; warn/require target)
	for _, n := range def.Nodes {
		if n.BlockType == "gate.if_switch" && len(adj[n.ID]) == 0 {
			issues = append(issues, ValidationIssue{
				NodeID:  n.ID,
				Code:    "INCOMPLETE_GATE_BRANCH",
				Message: fmt.Sprintf("gate node %q has no outgoing branch targets", n.ID),
			})
		}
	}

	// Validate {{ }} expressions against topological ancestors
	ancestors := computeAncestors(def, nodeMap)
	for _, n := range def.Nodes {
		if _, ok := nodeMap[n.ID]; !ok {
			continue
		}
		allowed := ancestors[n.ID]
		validateNodeExpressions(n.ID, n.Params, allowed, &issues)
	}

	return ValidationReport{
		Valid:  len(issues) == 0,
		Issues: issues,
		Order:  order,
	}
}

func computeAncestors(def Definition, nodeMap map[string]Node) map[string]map[string]bool {
	anc := make(map[string]map[string]bool, len(nodeMap))
	parents := make(map[string][]string, len(nodeMap))
	for id := range nodeMap {
		anc[id] = make(map[string]bool)
	}
	for _, e := range def.Edges {
		if _, ok := nodeMap[e.FromNodeID]; ok {
			if _, ok2 := nodeMap[e.ToNodeID]; ok2 {
				parents[e.ToNodeID] = append(parents[e.ToNodeID], e.FromNodeID)
			}
		}
	}
	var collect func(id string, seen map[string]bool)
	collect = func(id string, seen map[string]bool) {
		for _, p := range parents[id] {
			if !seen[p] {
				seen[p] = true
				collect(p, seen)
			}
		}
	}
	for id := range nodeMap {
		seen := make(map[string]bool)
		collect(id, seen)
		anc[id] = seen
	}
	return anc
}

func validateNodeExpressions(nodeID string, params map[string]any, allowed map[string]bool, issues *[]ValidationIssue) {
	if params == nil {
		return
	}
	for k, v := range params {
		validateParamValue(nodeID, k, v, allowed, issues)
	}
}

func validateParamValue(nodeID, key string, val any, allowed map[string]bool, issues *[]ValidationIssue) {
	switch x := val.(type) {
	case string:
		if key == "expression" && strings.TrimSpace(x) != "" {
			if err := ValidateBooleanExpr(x, allowed); err != nil {
				*issues = append(*issues, ValidationIssue{
					NodeID:  nodeID,
					Code:    "INVALID_EXPRESSION",
					Message: err.Error(),
				})
			}
			return
		}
		if strings.Contains(x, "{{") || strings.Contains(x, "}}") {
			if err := ValidateTemplateReferences(x, allowed); err != nil {
				*issues = append(*issues, ValidationIssue{
					NodeID:  nodeID,
					Code:    "INVALID_EXPRESSION",
					Message: err.Error(),
				})
			}
		}
	case []any:
		for _, item := range x {
			validateParamValue(nodeID, "", item, allowed, issues)
		}
	case map[string]any:
		for mk, mv := range x {
			validateParamValue(nodeID, mk, mv, allowed, issues)
		}
	}
}
