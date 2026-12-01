package agent

import "context"

// SubscriptionRouteTestPort extends SubscriptionPort with Wave 22 deterministic
// L0 -> L1 -> L2 -> FINAL routing hit simulation (read-only).
// Adapters may either implement SimulateRoute directly on SubscriptionPort
// or register explicitly via Manager.SetSubscriptionRouteTestPort.
type SubscriptionRouteTestPort interface {
	SimulateRoute(ctx context.Context, raw map[string]any) (map[string]any, error)
}

// SFTPChmodPort extends SSHPort with Wave 22 SFTP chmod (strict 3-digit octal,
// zero SUID/SGID, no "/" root or ".." traversal).
// Adapters may either implement Chmod directly on SSHPort or register explicitly
// via Manager.SetSFTPChmodPort.
type SFTPChmodPort interface {
	Chmod(ctx context.Context, hostID, remotePath, modeOctal string) (map[string]any, error)
}

// TerminalSnippetPort optionally bridges SSH terminal snippet persistence through
// the app layer so settings revisions and events stay synchronized. When unset,
// internal/agent falls back to config.Manager directly (with full validation and
// zero-plaintext-secret enforcement).
type TerminalSnippetPort interface {
	ListSnippets(ctx context.Context) ([]map[string]any, error)
	SaveSnippets(ctx context.Context, snippets []map[string]any) ([]map[string]any, error)
}

func (m *Manager) SetSubscriptionRouteTestPort(p SubscriptionRouteTestPort) {
	m.mu.Lock()
	m.subRouteTestPort = p
	if m.caps != nil {
		m.caps.subRouteTestPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetSFTPChmodPort(p SFTPChmodPort) {
	m.mu.Lock()
	m.sftpChmodPort = p
	if m.caps != nil {
		m.caps.sftpChmodPort = p
	}
	m.mu.Unlock()
}

func (m *Manager) SetTerminalSnippetPort(p TerminalSnippetPort) {
	m.mu.Lock()
	m.terminalSnippetPort = p
	if m.caps != nil {
		m.caps.terminalSnippetPort = p
	}
	m.mu.Unlock()
}
