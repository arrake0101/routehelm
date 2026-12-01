package workflow

import (
	"encoding/json"
	"fmt"
	"strings"

	"routehelm/internal/workflow/blocks"
)

func ValidateDAG(rawDef Definition, reg *blocks.Registry) ValidationReport {
	return ValidateDAGWithCustomNodes(rawDef, reg, nil)
}

func ValidateDAGWithCustomNodes(rawDef Definition, reg *blocks.Registry, customReg *CustomNodeRegistry) ValidationReport {
	def := NormalizeDefinition(rawDef)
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

		if n.Type == CustomNodeType {
			if n.InlineDef != nil {
				cdef, _, cerr := ResolveNodeCustomDef(n, customReg)
				if cerr != nil {
					issues = append(issues, ValidationIssue{
						NodeID:  id,
						Code:    "INVALID_BLOCK_PARAMS",
						Message: fmt.Sprintf("inlineDef invalid: %v", cerr),
					})
				} else if cdef.Category == "trigger" {
					triggers = append(triggers, id)
				}
			} else {
				cid := strings.TrimSpace(n.CustomNodeID)
				if cid == "" {
					if rawCID, ok := n.Config["customNodeId"].(string); ok {
						cid = strings.TrimSpace(rawCID)
					}
				}
				if cid == "" {
					issues = append(issues, ValidationIssue{
						NodeID:  id,
						Code:    "INVALID_BLOCK_PARAMS",
						Message: "custom.node requires inlineDef or customNodeId",
					})
				} else if customReg != nil {
					cdef, cerr := customReg.Get(cid)
					if cerr != nil {
						issues = append(issues, ValidationIssue{
							NodeID:  id,
							Code:    "UNKNOWN_CUSTOM_NODE",
							Message: fmt.Sprintf("custom node %q not found", cid),
						})
					} else if cdef.Category == "trigger" {
						triggers = append(triggers, id)
					}
				}
			}
			metaMap[id] = blocks.BlockMeta{
				Type:  CustomNodeType,
				Ports: []string{"out", "error"},
			}
			continue
		}

		if reg != nil {
			ex, ok := reg.Get(n.Type)
			if !ok {
				issues = append(issues, ValidationIssue{
					NodeID:  id,
					Code:    "UNKNOWN_BLOCK_TYPE",
					Message: fmt.Sprintf("unknown node type %q", n.Type),
				})
			} else {
				metaMap[id] = ex.Meta()
				if err := ex.Validate(n.Config); err != nil {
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

	// Validate parentId (must point to an existing top-level logic.batch container)
	for _, n := range def.Nodes {
		if strings.TrimSpace(n.ParentID) == "" {
			continue
		}
		p, ok := nodeMap[n.ParentID]
		if !ok {
			issues = append(issues, ValidationIssue{
				NodeID:  n.ID,
				Code:    "UNKNOWN_PARENT_CONTAINER",
				Message: fmt.Sprintf("node %q references unknown parentId %q", n.ID, n.ParentID),
			})
			continue
		}
		if p.Type != "logic.batch" {
			issues = append(issues, ValidationIssue{
				NodeID:  n.ID,
				Code:    "INVALID_PARENT_CONTAINER",
				Message: fmt.Sprintf("node %q parentId %q must be a logic.batch container", n.ID, n.ParentID),
			})
		}
		if strings.TrimSpace(p.ParentID) != "" {
			issues = append(issues, ValidationIssue{
				NodeID:  n.ID,
				Code:    "NESTED_BATCH_FORBIDDEN",
				Message: fmt.Sprintf("nested logic.batch container %q is not supported", p.ID),
			})
		}
		if n.Type == "logic.batch" {
			issues = append(issues, ValidationIssue{
				NodeID:  n.ID,
				Code:    "NESTED_BATCH_FORBIDDEN",
				Message: fmt.Sprintf("logic.batch node %q cannot be placed inside another batch container", n.ID),
			})
		}
	}

	if len(triggers) == 0 {
		issues = append(issues, ValidationIssue{
			Code:    "MISSING_TRIGGER",
			Message: "workflow must include at least one trigger node",
		})
	}

	adj := make(map[string][]Edge, len(def.Nodes))
	for _, e := range def.Edges {
		from := strings.TrimSpace(e.Source)
		to := strings.TrimSpace(e.Target)
		if from == "" || to == "" {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				Code:    "EMPTY_EDGE_ENDPOINT",
				Message: "edge source and target cannot be empty",
			})
			continue
		}
		srcNode, ok1 := nodeMap[from]
		if !ok1 {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				Code:    "UNKNOWN_SOURCE_NODE",
				Message: fmt.Sprintf("edge references unknown source node %q", from),
			})
			continue
		}
		dstNode, ok2 := nodeMap[to]
		if !ok2 {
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
		if strings.TrimSpace(srcNode.ParentID) != strings.TrimSpace(dstNode.ParentID) {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				Code:    "CROSS_BATCH_BOUNDARY_EDGE",
				Message: fmt.Sprintf("edge %q -> %q cannot cross logic.batch container boundary", from, to),
			})
			continue
		}

		port := strings.TrimSpace(e.SourceHandle)
		if port == "" {
			port = "out"
		}
		validPorts := allowedPortsForNode(srcNode, metaMap[from])
		if len(validPorts) > 0 && !validPorts[port] {
			issues = append(issues, ValidationIssue{
				EdgeID:  e.ID,
				NodeID:  from,
				Code:    "INVALID_PORT",
				Message: fmt.Sprintf("node %q (%s) has no output port %q", from, srcNode.Type, port),
			})
		}
		adj[from] = append(adj[from], e)
	}

	// Cycle detection: reject illegal cycles while permitting controlled bounded Eino loop-back
	// cycles where EVERY cycle passes through an ai.step node (bounded by WithMaxRunSteps / maxLoopIterations).
	order, cycleNodes := topoSortAndDetectCycles(def.Nodes, nodeMap, adj)
	if len(cycleNodes) > 0 && !isControlledAILoopCycle(def.Nodes, cycleNodes, nodeMap, adj) {
		issues = append(issues, ValidationIssue{
			Code:    "DAG_CYCLE",
			Message: ErrDAGCycle.Error(),
		})
	}

	// Reachability from trigger nodes (top-level nodes reachable from triggers; batch children reachable inside batch)
	if len(triggers) > 0 {
		visited := make(map[string]bool, len(nodeMap))
		bfs := append([]string(nil), triggers...)
		for _, t := range triggers {
			visited[t] = true
		}
		for len(bfs) > 0 {
			cur := bfs[0]
			bfs = bfs[1:]
			// Entering a logic.batch container marks its internal child subgraph reachable too
			if nodeMap[cur].Type == "logic.batch" {
				for _, child := range def.Nodes {
					if child.ParentID == cur && !visited[child.ID] {
						visited[child.ID] = true
						bfs = append(bfs, child.ID)
					}
				}
			}
			for _, e := range adj[cur] {
				if !visited[e.Target] {
					visited[e.Target] = true
					bfs = append(bfs, e.Target)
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

	// Branch completeness check
	for _, n := range def.Nodes {
		if n.Type == "logic.branch" && len(adj[n.ID]) == 0 {
			issues = append(issues, ValidationIssue{
				NodeID:  n.ID,
				Code:    "INCOMPLETE_GATE_BRANCH",
				Message: fmt.Sprintf("branch node %q has no outgoing branch targets", n.ID),
			})
		}
	}

	// Validate {{ }} expressions against upstream ancestors (including parent batch container's ancestors!)
	ancestors := computeAncestors(def, nodeMap)
	for _, n := range def.Nodes {
		if _, ok := nodeMap[n.ID]; !ok {
			continue
		}
		allowed := ancestors[n.ID]
		validateNodeExpressions(n.ID, n.Config, allowed, &issues)
		if n.ConcurrencyKey != "" {
			if err := ValidateTemplateReferences(n.ConcurrencyKey, allowed); err != nil {
				issues = append(issues, ValidationIssue{
					NodeID:  n.ID,
					Code:    "INVALID_EXPRESSION",
					Message: fmt.Sprintf("concurrencyKey: %v", err),
				})
			}
		}
	}

	return ValidationReport{
		Valid:  len(issues) == 0,
		Issues: issues,
		Order:  order,
	}
}

func allowedPortsForNode(n Node, meta blocks.BlockMeta) map[string]bool {
	out := make(map[string]bool)
	if n.Type == "logic.branch" {
		out["default"] = true
		if raw, ok := n.Config["cases"]; ok && raw != nil {
			if b, err := json.Marshal(raw); err == nil {
				var cases []BranchCase
				if json.Unmarshal(b, &cases) == nil {
					for _, c := range cases {
						if p := strings.TrimSpace(c.Port); p != "" {
							out[p] = true
						}
					}
				}
			}
		}
		if len(out) == 1 {
			out["pass"] = true
		}
		return out
	}
	for _, p := range meta.Ports {
		out[p] = true
	}
	// Accept common fallback handle aliases
	if out["out"] {
		out["pass"] = true
	}
	return out
}

func topoSortAndDetectCycles(nodes []Node, nodeMap map[string]Node, adj map[string][]Edge) (order []string, cycleNodes []string) {
	inDegree := make(map[string]int, len(nodeMap))
	for id := range nodeMap {
		inDegree[id] = 0
	}
	for _, edges := range adj {
		for _, e := range edges {
			inDegree[e.Target]++
		}
	}
	queue := make([]string, 0, len(nodeMap))
	for _, n := range nodes {
		if _, ok := nodeMap[n.ID]; ok && inDegree[n.ID] == 0 {
			queue = append(queue, n.ID)
		}
	}
	inOrder := make(map[string]bool, len(nodeMap))
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		inOrder[cur] = true
		for _, e := range adj[cur] {
			inDegree[e.Target]--
			if inDegree[e.Target] == 0 {
				queue = append(queue, e.Target)
			}
		}
	}
	if len(order) < len(nodeMap) {
		for _, n := range nodes {
			if _, ok := nodeMap[n.ID]; ok && !inOrder[n.ID] {
				cycleNodes = append(cycleNodes, n.ID)
			}
		}
	}
	return order, cycleNodes
}

func isControlledAILoopCycle(nodes []Node, cycleNodes []string, nodeMap map[string]Node, adj map[string][]Edge) bool {
	hasAI := false
	hasBranch := false
	for _, id := range cycleNodes {
		switch nodeMap[id].Type {
		case "ai.step":
			hasAI = true
		case "logic.branch":
			hasBranch = true
		}
	}
	if !hasAI || !hasBranch {
		return false
	}
	// Cut outgoing edges of bounded ai.step nodes (maxLoopIterations > 0 or default 2);
	// if any cycle still survives in the cut graph, an illegal non-AI cycle exists!
	cutAdj := make(map[string][]Edge, len(adj))
	for src, edges := range adj {
		if n, ok := nodeMap[src]; ok && n.Type == "ai.step" {
			if maxIter := intFromMap(n.Config, "maxLoopIterations", 2); maxIter > 0 {
				continue
			}
		}
		cutAdj[src] = edges
	}
	_, remainingCycles := topoSortAndDetectCycles(nodes, nodeMap, cutAdj)
	return len(remainingCycles) == 0
}

func computeAncestors(def Definition, nodeMap map[string]Node) map[string]map[string]bool {
	anc := make(map[string]map[string]bool, len(nodeMap))
	parents := make(map[string][]string, len(nodeMap))
	for id := range nodeMap {
		anc[id] = make(map[string]bool)
	}
	for _, e := range def.Edges {
		if _, ok := nodeMap[e.Source]; ok {
			if _, ok2 := nodeMap[e.Target]; ok2 {
				parents[e.Target] = append(parents[e.Target], e.Source)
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
		// Child nodes inside a logic.batch container inherit the container's upstream ancestors
		if parentBatch := strings.TrimSpace(nodeMap[id].ParentID); parentBatch != "" && !seen[parentBatch] {
			seen[parentBatch] = true
			collect(parentBatch, seen)
		}
	}
	for id := range nodeMap {
		seen := make(map[string]bool)
		collect(id, seen)
		delete(seen, id)
		anc[id] = seen
	}
	return anc
}

func validateNodeExpressions(nodeID string, val any, allowed map[string]bool, issues *[]ValidationIssue) {
	switch tv := val.(type) {
	case string:
		if strings.Contains(tv, "{{") || strings.Contains(tv, "}}") {
			if err := ValidateTemplateReferences(tv, allowed); err != nil {
				*issues = append(*issues, ValidationIssue{
					NodeID:  nodeID,
					Code:    "INVALID_EXPRESSION",
					Message: err.Error(),
				})
			}
		}
	case map[string]any:
		for k, v := range tv {
			if (k == "expression" || k == "expr") && v != nil {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					if err := ValidateBooleanExpr(s, allowed); err != nil {
						*issues = append(*issues, ValidationIssue{
							NodeID:  nodeID,
							Code:    "INVALID_EXPRESSION",
							Message: err.Error(),
						})
					}
					continue
				}
			}
			if (k == "rowsExpr" || k == "jsonSchemaHint") && v != nil {
				continue
			}
			validateNodeExpressions(nodeID, v, allowed, issues)
		}
	case []any:
		for _, item := range tv {
			validateNodeExpressions(nodeID, item, allowed, issues)
		}
	}
}
