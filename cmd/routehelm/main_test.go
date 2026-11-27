package main

import "testing"

func TestEnvOrFallback(t *testing.T) {
	if got := envOr("ROUTEHELM_UNSET_TEST_ENV_KEY", "127.0.0.1:18490"); got != "127.0.0.1:18490" {
		t.Fatalf("unexpected fallback: %q", got)
	}
	t.Setenv("ROUTEHELM_TEST_ENV_KEY", "127.0.0.1:19999")
	if got := envOr("ROUTEHELM_TEST_ENV_KEY", "127.0.0.1:18490"); got != "127.0.0.1:19999" {
		t.Fatalf("unexpected env value: %q", got)
	}
}
