package agent

// SetAllowLoopbackForTest enables loopback targets on the connector runtime strictly during `go test`.
// This file is excluded from all production builds by the `_test.go` suffix.
func SetAllowLoopbackForTest(m *Manager, allow bool) {
	if m == nil || m.connectors == nil {
		return
	}
	m.connectors.allowLoopbackForTest = allow
}
