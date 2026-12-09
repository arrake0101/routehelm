//go:build !windows

package probe

import "context"

func hasWintunOverrideForTest() bool {
	return false
}

// EnsureWintunDLL is a no-op on non-Windows platforms.
func EnsureWintunDLL(_ context.Context, _, _ string) error {
	return nil
}
