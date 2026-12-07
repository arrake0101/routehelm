package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
)

// SpeedtestPort bridges single-flight ProxyNode speedtests, historical speedtest analytics,
// and privacy-masked real outbound/return route trajectory diagnostics into the Agent runtime.
type SpeedtestPort interface {
	RunSpeedtest(ctx context.Context, nodeID, mode, targetGroup string, upload bool, toolCallID string) (map[string]any, error)
	ReadSpeedtestLogs(ctx context.Context, nodeID, hostID string, limit int) (map[string]any, error)
	RunRouteTrace(ctx context.Context, targetType, targetID string, outboundOnly bool, toolCallID string) (map[string]any, error)
}

func (m *Manager) SetSpeedtestPort(p SpeedtestPort) {
	m.mu.Lock()
	m.speedtestPort = p
	if m.caps != nil {
		m.caps.speedtestPort = p
	}
	m.mu.Unlock()
}

var (
	speedtestToolDefsOnce sync.Once
	speedtestRunDef       LLMToolDef
	speedtestLogsReadDef  LLMToolDef
	routeTraceRunDef      LLMToolDef
)

func initSpeedtestToolDefs() {
	speedtestToolDefsOnce.Do(func() {
		speedtestRunDef = LLMToolDef{
			Name:        "speedtest_run",
			Description: "Run 1:1 speed.skk.moe single-flight ProxyNode speedtest (default mode=single, upload=false; streams live card in chat).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"nodeId":      map[string]any{"type": "string"},
					"hostId":      map[string]any{"type": "string"},
					"mode":        map[string]any{"type": "string", "enum": []string{"single", "multi"}},
					"targetGroup": map[string]any{"type": "string", "enum": []string{"cloudflare", "cachefly"}},
					"upload":      map[string]any{"type": "boolean"},
				},
			},
		}
		speedtestLogsReadDef = LLMToolDef{
			Name:        "speedtest_logs_read",
			Description: "Read ProxyNode speedtest history and daytime vs evening-peak Single Mbps analytics.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"nodeId": map[string]any{"type": "string"},
					"hostId": map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		}
		routeTraceRunDef = LLMToolDef{
			Name:        "route_trace_run",
			Description: "Trace real hop-by-hop outbound & SSH return route (CN2 GIA/9929/CMIN2/163/4837/CMI/IIJ/NTT, CoPP fake-loss stripped) for hostId (incl. bare VPS) or nodeId, then give a 3-part verdict.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"targetId":     map[string]any{"type": "string"},
					"hostId":       map[string]any{"type": "string"},
					"nodeId":       map[string]any{"type": "string"},
					"outboundOnly": map[string]any{"type": "boolean"},
				},
			},
		}
	})
}

func (r *CapabilityRegistry) appendSpeedtestAndRouteToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	initSpeedtestToolDefs()
	if caps.SubscriptionRead {
		defs = append(defs, speedtestRunDef, speedtestLogsReadDef)
	}
	if caps.VPSRead || caps.SubscriptionRead {
		defs = append(defs, routeTraceRunDef)
	}
	return defs
}

func (r *CapabilityRegistry) execSpeedtestRun(
	ctx context.Context,
	toolCallID string,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.speedtestPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New("speedtest port unavailable")
	}
	nodeID := strings.TrimSpace(stringArg(args, "nodeId"))
	hostID := strings.TrimSpace(stringArg(args, "hostId"))
	if nodeID == "" && hostID == "" && len(defaultHostIDs) > 0 {
		hostID = strings.TrimSpace(defaultHostIDs[0])
	}
	if nodeID == "" && hostID != "" && r.store != nil {
		if nodes, err := r.store.ListProxyNodesByHost(ctx, hostID); err == nil && len(nodes) > 0 {
			nodeID = nodes[0].ID
		}
	}
	if nodeID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true},
			errors.New("INVALID_ARGS: speedtest_run requires nodeId (or hostId with an existing deployed ProxyNode; for bare VPS without proxy nodes, call route_trace_run instead)")
	}
	mode := strings.ToLower(strings.TrimSpace(stringArg(args, "mode")))
	if mode != "multi" {
		mode = "single"
	}
	targetGroup := strings.ToLower(strings.TrimSpace(stringArg(args, "targetGroup")))
	if targetGroup == "" {
		targetGroup = "cloudflare"
	}
	upload := boolArg(args, "upload")

	res, err := r.speedtestPort.RunSpeedtest(ctx, nodeID, mode, targetGroup, upload, toolCallID)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execSpeedtestLogsRead(
	ctx context.Context,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.speedtestPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New("speedtest port unavailable")
	}
	nodeID := strings.TrimSpace(stringArg(args, "nodeId"))
	hostID := strings.TrimSpace(stringArg(args, "hostId"))
	if nodeID == "" && hostID == "" && len(defaultHostIDs) == 1 {
		hostID = strings.TrimSpace(defaultHostIDs[0])
	}
	limit := intArg(args, "limit", 25)
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	res, err := r.speedtestPort.ReadSpeedtestLogs(ctx, nodeID, hostID, limit)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func (r *CapabilityRegistry) execRouteTraceRun(
	ctx context.Context,
	toolCallID string,
	defaultHostIDs []string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.speedtestPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New("route trace port unavailable")
	}
	targetType := ""
	targetID := strings.TrimSpace(stringArg(args, "targetId"))
	if hid := strings.TrimSpace(stringArg(args, "hostId")); hid != "" {
		targetType = "host"
		targetID = hid
	} else if nid := strings.TrimSpace(stringArg(args, "nodeId")); nid != "" {
		targetType = "node"
		targetID = nid
	}
	if targetID == "" && len(defaultHostIDs) > 0 {
		targetType = "host"
		targetID = strings.TrimSpace(defaultHostIDs[0])
	}
	if targetID == "" {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true},
			fmt.Errorf("INVALID_ARGS: route_trace_run requires hostId, nodeId, or targetId")
	}
	res, err := r.speedtestPort.RunRouteTrace(ctx, targetType, targetID, boolArg(args, "outboundOnly"), toolCallID)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
	}
	return toolExecOutcome{
		Result:     r.sanitizeAgentResult(res),
		ReadOnly:   true,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}
