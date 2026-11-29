package agent

import "routehelm/internal/config"

// SetAllowLoopbackForTest enables loopback targets on the connector runtime and config schema strictly during `go test`.
// This file is excluded from all production builds by the `_test.go` suffix.
func SetAllowLoopbackForTest(m *Manager, allow bool) {
	config.SetAllowLoopbackConnectorsForTest(allow)
	if m == nil || m.connectors == nil {
		return
	}
	m.connectors.allowLoopbackForTest = allow
}

func SetRuntimeAllowLoopbackForTest(rt *ConnectorRuntime, allow bool) {
	if rt != nil {
		rt.allowLoopbackForTest = allow
	}
}
