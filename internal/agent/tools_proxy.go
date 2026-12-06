package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"routehelm/internal/config"
)

// ProxyStatusPort exposes read-only local proxy diagnostics to the Agent without
// ever leaking Clash API external_controller port or Bearer secret.
type ProxyStatusPort interface {
	GetDiagnosticSnapshot(ctx context.Context, logLimit int) (map[string]any, error)
}

var forbiddenProxyDiagnosticKeys = map[string]bool{
	"clashapiport":        true,
	"clash_api_port":      true,
	"clashapiaddr":        true,
	"clash_api_addr":      true,
	"clashapisecret":      true,
	"clash_api_secret":    true,
	"externalcontroller":  true,
	"external_controller": true,
	"bearer":              true,
	"authorization":       true,
}

func (m *Manager) SetProxyStatusPort(p ProxyStatusPort) {
	m.mu.Lock()
	m.proxyStatusPort = p
	if m.caps != nil {
		m.caps.proxyStatusPort = p
	}
	m.mu.Unlock()
}

var (
	proxyDiagToolDefOnce   sync.Once
	proxyStatusReadToolDef LLMToolDef
)

func initProxyDiagToolDef() {
	proxyDiagToolDefOnce.Do(func() {
		proxyStatusReadToolDef = LLMToolDef{
			Name:        "proxy_status_read",
			Description: "Read-only diagnostics for RouteHelm local sing-box proxy runtime: running state, kernel version/source, active connections count, Anti-Loop host/probe counts, and recent scrubbed warn/error logs (never exposes Clash API port or secret).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"logLimit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of recent warn/error log lines to include (default 20, max 50).",
					},
				},
			},
		}
	})
}

func (r *CapabilityRegistry) appendProxyDiagnosticToolDefs(defs []LLMToolDef, caps config.AgentCapabilities) []LLMToolDef {
	if caps.SubscriptionRead {
		initProxyDiagToolDef()
		defs = append(defs, proxyStatusReadToolDef)
	}
	return defs
}

func stripForbiddenProxyDiagnosticKeys(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if forbiddenProxyDiagnosticKeys[strings.ToLower(strings.TrimSpace(k))] {
				continue
			}
			out[k] = stripForbiddenProxyDiagnosticKeys(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = stripForbiddenProxyDiagnosticKeys(item)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, item := range x {
			if m, ok := stripForbiddenProxyDiagnosticKeys(item).(map[string]any); ok {
				out[i] = m
			}
		}
		return out
	default:
		return v
	}
}

func (r *CapabilityRegistry) execProxyStatusRead(ctx context.Context, args map[string]any, start time.Time) (toolExecOutcome, error) {
	if r.proxyStatusPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New("local proxy diagnostic port unavailable")
	}
	logLimit := intArg(args, "logLimit", 20)
	if logLimit <= 0 {
		logLimit = 20
	}
	if logLimit > 50 {
		logLimit = 50
	}
	snap, err := r.proxyStatusPort.GetDiagnosticSnapshot(ctx, logLimit)
	if err != nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds(), ReadOnly: true}, errors.New(r.scrubText(err.Error()))
	}
	cleaned := stripForbiddenProxyDiagnosticKeys(r.sanitizeAgentResult(snap))
	return toolExecOutcome{
		Result:     cleaned,
		DurationMs: time.Since(start).Milliseconds(),
		ReadOnly:   true,
	}, nil
}
