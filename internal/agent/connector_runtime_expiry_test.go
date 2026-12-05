package agent

import (
	"net/http"
	"testing"

	"routehelm/internal/config"
)

func TestDetectPassiveAuthExpiry_CloudflarePathScoped(t *testing.T) {
	cfConn := config.ConnectorConfig{
		ID:      "cloudflare",
		BaseURL: "https://api.cloudflare.com/client/v4",
	}
	disabledBody := []byte(`{"success":true,"result":{"id":"z1","status":"disabled"}}`)

	if expired, _ := detectPassiveAuthExpiry(cfConn, "/client/v4/zones/z1", http.StatusOK, disabledBody); expired {
		t.Fatalf("non-verify Cloudflare endpoint with status=disabled must not mark token expired")
	}
	if expired, reason := detectPassiveAuthExpiry(cfConn, "/client/v4/user/tokens/verify", http.StatusOK, disabledBody); !expired || reason == "" {
		t.Fatalf("verify endpoint with status=disabled must mark token expired, got expired=%v reason=%q", expired, reason)
	}
	if expired, _ := detectPassiveAuthExpiry(cfConn, "/client/v4/zones/z1", http.StatusUnauthorized, []byte(`{"success":false}`)); !expired {
		t.Fatalf("HTTP 401 must always trigger passive expiry")
	}
}
