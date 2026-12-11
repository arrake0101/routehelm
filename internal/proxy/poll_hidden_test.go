package proxy

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"routehelm/internal/proxyservice"
)

type stubLogServiceClient struct {
	logsCalls atomic.Int32
}

func (s *stubLogServiceClient) IsInstalled() bool { return true }
func (s *stubLogServiceClient) Health(ctx context.Context) (proxyservice.HealthResponse, error) {
	return proxyservice.HealthResponse{OK: true}, nil
}
func (s *stubLogServiceClient) Start(ctx context.Context, req proxyservice.StartRequest) (proxyservice.StartResponse, error) {
	return proxyservice.StartResponse{}, nil
}
func (s *stubLogServiceClient) Stop(ctx context.Context, graceMs int) error {
	return nil
}
func (s *stubLogServiceClient) Status(ctx context.Context) proxyservice.ServiceStatus {
	return proxyservice.ServiceStatus{Installed: true, Running: true}
}
func (s *stubLogServiceClient) Logs(ctx context.Context, since uint64) (proxyservice.LogsResponse, error) {
	c := s.logsCalls.Add(1)
	return proxyservice.LogsResponse{
		Entries: []proxyservice.LogEntry{{Seq: since + 1, Level: "info", Payload: "log-line"}},
		LastSeq: since + uint64(c),
	}, nil
}

func TestPollServiceLogsSkipsWhileWindowHiddenAndWakesOnShow(t *testing.T) {
	stub := &stubLogServiceClient{}
	mgr := NewManager(ManagerConfig{
		DataDir:           t.TempDir(),
		CacheDir:          t.TempDir(),
		CoreServiceClient: stub,
	})
	clash := NewClashClient(ClashClientOptions{BaseURL: "http://127.0.0.1:0"})
	mgr.SetWindowHidden(true)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		mgr.pollServiceLogs(ctx, clash, 0)
	}()

	time.Sleep(950 * time.Millisecond)
	if got := stub.logsCalls.Load(); got != 0 {
		cancel()
		<-done
		t.Fatalf("expected 0 IPC Logs() calls while window hidden, got %d", got)
	}

	// Showing the window must immediately wake pollServiceLogs and fetch buffered logs.
	mgr.SetWindowHidden(false)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && stub.logsCalls.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done
	if got := stub.logsCalls.Load(); got == 0 {
		t.Fatalf("expected immediate IPC Logs() catch-up after SetWindowHidden(false)")
	}
}
