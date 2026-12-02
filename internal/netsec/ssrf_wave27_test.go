package netsec

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWave27_NewPooledSafeHTTPClient_ReusesKeepAliveAndBlocksSSRF(t *testing.T) {
	var connOpens atomic.Int64
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	ts.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connOpens.Add(1)
		}
	}
	ts.Start()
	defer ts.Close()

	// 1. Pooled client reuses 1 TCP connection across 5 sequential requests.
	pooled := NewPooledSafeHTTPClient(10*time.Second, true, nil, nil)
	defer pooled.CloseIdleConnections()

	for i := 0; i < 5; i++ {
		resp, err := pooled.Get(ts.URL + "/ping")
		if err != nil {
			t.Fatalf("req %d failed: %v", i, err)
		}
		_, _ = resp.Body.Read(make([]byte, 16))
		_ = resp.Body.Close()
	}
	if got := connOpens.Load(); got != 1 {
		t.Fatalf("expected pooled keep-alive client to open 1 TCP connection for 5 requests, got %d", got)
	}

	// 2. SSRF protection remains strictly enforced when allowLoopback=false.
	strictPooled := NewPooledSafeHTTPClient(5*time.Second, false, nil, nil)
	defer strictPooled.CloseIdleConnections()
	if _, err := strictPooled.Get(ts.URL + "/ping"); err == nil {
		t.Fatalf("expected strict pooled client to block loopback SSRF target")
	}
}
