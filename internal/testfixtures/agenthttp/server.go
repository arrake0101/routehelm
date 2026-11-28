package agenthttp

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Server hosts Fixture #2: 4 independent ephemeral 127.0.0.1:0 HTTP listeners
// (FIX2-MAGPIE, FIX2-MODELSDEV, FIX2-LLM-OAI, FIX2-LLM-ANTHROPIC) wrapped by
// shared FIX2-INSPECTOR zero-leak middleware and /__test__/* control endpoints.
type Server struct {
	inspector *inspectorStore

	// Magpie listener & state (supports real TCP close/rebind via SetMagpieRunning)
	magpieMu        sync.Mutex
	magpiePort      int
	magpieLn        net.Listener
	magpieSrv       *http.Server
	magpieRunning   atomic.Bool
	magpieModels    []string
	magpieLatencyMs int

	// ModelsDev listener & state
	modelsDevLn   net.Listener
	modelsDevSrv  *http.Server
	modelsDevPort int
	modelsDevMu   sync.RWMutex
	modelsDevMode string
	modelsCatalog map[string]ModelsDevProvider

	// OpenAI-compatible + /__test__ control listener
	oaiLn   net.Listener
	oaiSrv  *http.Server
	oaiPort int

	// Anthropic-compatible listener
	anthLn   net.Listener
	anthSrv  *http.Server
	anthPort int

	// LLM scriptable rules
	llmMu    sync.Mutex
	llmRules []LLMRule

	closed atomic.Bool
}

func NewServer() (*Server, error) {
	s := &Server{
		inspector:     newInspectorStore(),
		magpieModels:  []string{"magpie/qwen3-32b", "magpie/llama3.3-8b"},
		modelsDevMode: "ok",
		modelsCatalog: defaultModelsDevCatalog(),
	}
	s.magpieRunning.Store(true)

	var err error
	if err = s.startMagpieListener(0); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("start magpie fixture: %w", err)
	}
	if s.modelsDevLn, s.modelsDevPort, s.modelsDevSrv, err = s.startServer("modelsdev", s.modelsDevHandler()); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("start modelsdev fixture: %w", err)
	}
	if s.oaiLn, s.oaiPort, s.oaiSrv, err = s.startServer("oai", s.oaiHandler()); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("start oai fixture: %w", err)
	}
	if s.anthLn, s.anthPort, s.anthSrv, err = s.startServer("anthropic", s.anthHandler()); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("start anthropic fixture: %w", err)
	}
	return s, nil
}

func (s *Server) startServer(target string, h http.Handler) (net.Listener, int, *http.Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{
		Handler:           s.inspector.wrap(target, h),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	return ln, port, srv, nil
}

func (s *Server) MagpieURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.magpiePort)
}

func (s *Server) ModelsDevURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/api.json", s.modelsDevPort)
}

func (s *Server) OpenAIURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/v1", s.oaiPort)
}

func (s *Server) AnthropicURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/v1", s.anthPort)
}

func (s *Server) ControlURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.oaiPort)
}

func (s *Server) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	s.magpieMu.Lock()
	if s.magpieSrv != nil {
		_ = s.magpieSrv.Shutdown(ctx)
		s.magpieSrv = nil
	}
	if s.magpieLn != nil {
		_ = s.magpieLn.Close()
		s.magpieLn = nil
	}
	s.magpieMu.Unlock()

	for _, pair := range []struct {
		srv *http.Server
		ln  net.Listener
	}{
		{s.modelsDevSrv, s.modelsDevLn},
		{s.oaiSrv, s.oaiLn},
		{s.anthSrv, s.anthLn},
	} {
		if pair.srv != nil {
			_ = pair.srv.Shutdown(ctx)
		}
		if pair.ln != nil {
			_ = pair.ln.Close()
		}
	}
	return nil
}

func (s *Server) registerControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/__test__/magpie/state", s.handleMagpieStateControl)
	mux.HandleFunc("/__test__/modelsdev/mode", s.handleModelsDevModeControl)
	mux.HandleFunc("/__test__/llm/rules", s.handleLLMRulesControl)
	mux.HandleFunc("/__test__/inspector/register-secrets", s.handleInspectorRegisterSecrets)
	mux.HandleFunc("/__test__/inspector/requests", s.handleInspectorRequests)
	mux.HandleFunc("/__test__/inspector/assert-no-leaks", s.handleInspectorAssertNoLeaks)
}

func writeJSONResp(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
