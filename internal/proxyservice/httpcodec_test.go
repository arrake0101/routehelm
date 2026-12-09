package proxyservice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServerStdlibHTTPClientInterop(t *testing.T) {
	ipcAddr := testIPCAddr(t)
	tokenPath := filepath.Join(t.TempDir(), "service.token")

	srv, err := NewServer(ServerConfig{
		IPCAddr:   ipcAddr,
		TokenPath: tokenPath,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return DialIPC(ctx, ipcAddr)
			},
		},
		Timeout: 5 * time.Second,
	}

	// 1. Standard net/http GET /v1/health with valid token
	req, _ := http.NewRequest(http.MethodGet, "http://routehelm.service/v1/health", nil)
	req.Header.Set(HeaderToken, srv.Token())
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("stdlib http GET /v1/health: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", resp.StatusCode, string(body))
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("unexpected Content-Type: %q", resp.Header.Get("Content-Type"))
	}
	var h HealthResponse
	if err := json.Unmarshal(body, &h); err != nil || !h.OK || h.Version != ServiceVersion {
		t.Fatalf("unexpected health body: %s (err=%v)", string(body), err)
	}

	// 2. Method enforcement -> 405
	req405, _ := http.NewRequest(http.MethodPost, "http://routehelm.service/v1/health", nil)
	req405.Header.Set(HeaderToken, srv.Token())
	resp405, err := httpClient.Do(req405)
	if err != nil {
		t.Fatalf("POST /v1/health: %v", err)
	}
	_ = resp405.Body.Close()
	if resp405.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", resp405.StatusCode)
	}

	// 3. Unknown route -> 404
	req404, _ := http.NewRequest(http.MethodGet, "http://routehelm.service/v1/does-not-exist", nil)
	req404.Header.Set(HeaderToken, srv.Token())
	resp404, err := httpClient.Do(req404)
	if err != nil {
		t.Fatalf("GET /v1/does-not-exist: %v", err)
	}
	_ = resp404.Body.Close()
	if resp404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp404.StatusCode)
	}

	// 4. Chunked POST /v1/stop from stdlib http.Client (unknown length reader forces chunked)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte(`{"graceMs":500}`))
		_ = pw.Close()
	}()
	reqStop, _ := http.NewRequest(http.MethodPost, "http://routehelm.service/v1/stop", pr)
	reqStop.Header.Set(HeaderToken, srv.Token())
	respStop, err := httpClient.Do(reqStop)
	if err != nil {
		t.Fatalf("chunked POST /v1/stop: %v", err)
	}
	stopBody, _ := io.ReadAll(respStop.Body)
	_ = respStop.Body.Close()
	if respStop.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on chunked stop, got %d (%s)", respStop.StatusCode, string(stopBody))
	}
}

func TestClientStdlibHTTPServerInteropAndTokenReload(t *testing.T) {
	ipcAddr := testIPCAddr(t)
	tokenPath := filepath.Join(t.TempDir(), "service.token")
	const newToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := os.WriteFile(tokenPath, []byte(newToken+"\n"), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}

	ln, err := ListenIPC(ipcAddr)
	if err != nil {
		t.Fatalf("ListenIPC: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(HeaderToken) != newToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"code":"unauthorized","error":"bad token"}`))
			return
		}
		// Force chunked transfer encoding by flushing headers without Content-Length.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		_ = json.NewEncoder(w).Encode(HealthResponse{OK: true, Version: ServiceVersion, PID: 42})
	})
	httpSrv := &http.Server{Handler: mux}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
		_ = ln.Close()
	}()

	client := NewClientWithConfig(ipcAddr, tokenPath, "")
	// Seed a stale cached token to verify 401 -> reload from disk -> retry succeeds.
	client.mu.Lock()
	client.cachedToken = "stale-token-0000000000000000000000000000"
	client.mu.Unlock()

	h, err := client.Health(context.Background())
	if err != nil {
		t.Fatalf("Client.Health against stdlib http.Server: %v", err)
	}
	if !h.OK || h.Version != ServiceVersion || h.PID != 42 {
		t.Fatalf("unexpected health response: %+v", h)
	}
}

func TestServerRejectsMalformedFramesAndStaysHealthy(t *testing.T) {
	ipcAddr := testIPCAddr(t)
	tokenPath := filepath.Join(t.TempDir(), "service.token")

	srv, err := NewServer(ServerConfig{
		IPCAddr:   ipcAddr,
		TokenPath: tokenPath,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	cases := []struct {
		name       string
		raw        string
		wantStatus int
	}{
		{"garbage_line", "GARBAGE\r\n\r\n", statusBadRequest},
		{"bad_version", "GET /v1/health HTTP/2.0\r\nHost: x\r\n\r\n", statusBadRequest},
		{"bad_target", "GET http://evil/v1/health HTTP/1.1\r\nHost: x\r\n\r\n", statusBadRequest},
		{"missing_colon", "GET /v1/health HTTP/1.1\r\nBrokenHeader\r\n\r\n", statusBadRequest},
		{"obs_fold", "GET /v1/health HTTP/1.1\r\nX-A: 1\r\n folded\r\n\r\n", statusBadRequest},
		{"negative_cl", "POST /v1/start HTTP/1.1\r\nContent-Length: -5\r\n\r\n", statusBadRequest},
		{"non_numeric_cl", "POST /v1/start HTTP/1.1\r\nContent-Length: +12\r\n\r\n", statusBadRequest},
		{"duplicate_cl", "POST /v1/start HTTP/1.1\r\nContent-Length: 2\r\nContent-Length: 2\r\n\r\n{}", statusBadRequest},
		{"cl_and_te", "POST /v1/start HTTP/1.1\r\nContent-Length: 2\r\nTransfer-Encoding: chunked\r\n\r\n", statusBadRequest},
		{"unsupported_te", "POST /v1/start HTTP/1.1\r\nTransfer-Encoding: gzip\r\n\r\n", statusBadRequest},
		{"oversized_cl", "POST /v1/start HTTP/1.1\r\nContent-Length: 999999\r\n\r\n", statusPayloadTooLarge},
		{"chunked_int64_overflow", "POST /v1/start HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n1\r\na\r\n7fffffffffffffff\r\n", statusPayloadTooLarge},
		{"oversized_start_line", "GET /" + strings.Repeat("a", ipcMaxStartLineBytes+64) + " HTTP/1.1\r\n\r\n", statusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			conn, err := DialIPC(ctx, ipcAddr)
			if err != nil {
				t.Fatalf("DialIPC: %v", err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err := conn.Write([]byte(tc.raw)); err != nil {
				t.Fatalf("write raw frame: %v", err)
			}
			resp, err := readIPCResponse(bufio.NewReader(conn), ipcMaxResponseBody)
			if err != nil {
				t.Fatalf("readIPCResponse: %v", err)
			}
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("expected status %d, got %d (body=%s)", tc.wantStatus, resp.StatusCode, string(resp.Body))
			}
		})
	}

	// Verify server still serves valid requests after all malformed frames.
	client := NewClientWithConfig(ipcAddr, tokenPath, "")
	h, err := client.Health(context.Background())
	if err != nil || !h.OK {
		t.Fatalf("server unhealthy after malformed frames: h=%+v err=%v", h, err)
	}
}

func TestClientRespectsContextCancellation(t *testing.T) {
	ipcAddr := testIPCAddr(t)
	tokenPath := filepath.Join(t.TempDir(), "service.token")
	_ = os.WriteFile(tokenPath, []byte("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\n"), 0o600)

	ln, err := ListenIPC(ipcAddr)
	if err != nil {
		t.Fatalf("ListenIPC: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		// Stall until client closes.
		var b [16]byte
		_, _ = conn.Read(b[:])
		time.Sleep(500 * time.Millisecond)
	}()
	defer func() {
		_ = ln.Close()
		<-done
	}()

	client := NewClientWithConfig(ipcAddr, tokenPath, "")
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = client.Health(ctx)
	if !errors.Is(err, ErrServiceUnavailable) {
		t.Fatalf("expected ErrServiceUnavailable on timeout, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1*time.Second {
		t.Fatalf("client did not honor ctx deadline promptly: took %v", elapsed)
	}
}
