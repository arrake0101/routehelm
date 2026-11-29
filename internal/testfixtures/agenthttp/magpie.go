package agenthttp

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"
)

func (s *Server) startMagpieListener(port int) error {
	s.magpieMu.Lock()
	defer s.magpieMu.Unlock()

	if s.magpieLn != nil {
		return nil
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.magpiePort = ln.Addr().(*net.TCPAddr).Port
	s.magpieLn = ln
	srv := &http.Server{
		Handler:           s.inspector.wrap("magpie", s.magpieHandler()),
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.magpieSrv = srv
	s.magpieRunning.Store(true)
	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

// SetMagpieRunning toggles FIX2-MAGPIE TCP listener state.
// When running=false, the TCP listener is closed so callers experience real connection refused.
func (s *Server) SetMagpieRunning(running bool) error {
	if s.closed.Load() {
		return nil
	}
	if running {
		s.magpieMu.Lock()
		port := s.magpiePort
		alreadyUp := s.magpieLn != nil
		s.magpieMu.Unlock()
		if alreadyUp {
			s.magpieRunning.Store(true)
			return nil
		}
		return s.startMagpieListener(port)
	}

	s.magpieMu.Lock()
	srv := s.magpieSrv
	ln := s.magpieLn
	s.magpieSrv = nil
	s.magpieLn = nil
	s.magpieRunning.Store(false)
	s.magpieMu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	return nil
}

func (s *Server) SetMagpieModels(models []string) {
	s.magpieMu.Lock()
	defer s.magpieMu.Unlock()
	if len(models) > 0 {
		s.magpieModels = append([]string(nil), models...)
	}
}

func (s *Server) SetMagpieLatency(latencyMs int) {
	s.magpieMu.Lock()
	defer s.magpieMu.Unlock()
	if latencyMs < 0 {
		latencyMs = 0
	}
	s.magpieLatencyMs = latencyMs
}

func (s *Server) magpieHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		s.magpieMu.Lock()
		lat := s.magpieLatencyMs
		modelCount := len(s.magpieModels)
		s.magpieMu.Unlock()
		if lat > 0 {
			select {
			case <-time.After(time.Duration(lat) * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		writeJSONResp(w, http.StatusOK, map[string]any{
			"name":    "magpie",
			"version": "fixture",
			"serves":  "app",
			"models":  modelCount,
			"apis":    []string{"/v1/chat/completions", "/v1/models"},
		})
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		s.magpieMu.Lock()
		lat := s.magpieLatencyMs
		s.magpieMu.Unlock()
		if lat > 0 {
			select {
			case <-time.After(time.Duration(lat) * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		writeJSONResp(w, http.StatusOK, map[string]any{
			"ok":      true,
			"service": "magpie",
		})
	})

	modelsFn := func(w http.ResponseWriter, r *http.Request) {
		s.magpieMu.Lock()
		lat := s.magpieLatencyMs
		models := append([]string(nil), s.magpieModels...)
		s.magpieMu.Unlock()
		if lat > 0 {
			select {
			case <-time.After(time.Duration(lat) * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		data := make([]map[string]any, 0, len(models))
		for _, m := range models {
			data = append(data, map[string]any{
				"id":       m,
				"object":   "model",
				"owned_by": "magpie-local",
			})
		}
		writeJSONResp(w, http.StatusOK, map[string]any{
			"object": "list",
			"data":   data,
		})
	}
	mux.HandleFunc("/v1/models", modelsFn)
	mux.HandleFunc("/models", modelsFn)

	chatFn := func(w http.ResponseWriter, r *http.Request) {
		s.handleOpenAIChat("magpie", w, r)
	}
	mux.HandleFunc("/v1/chat/completions", chatFn)
	mux.HandleFunc("/chat/completions", chatFn)
	return mux
}

func (s *Server) handleMagpieStateControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		Running   *bool    `json:"running"`
		Models    []string `json:"models"`
		LatencyMs *int     `json:"latencyMs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(body.Models) > 0 {
		s.SetMagpieModels(body.Models)
	}
	if body.LatencyMs != nil {
		s.SetMagpieLatency(*body.LatencyMs)
	}
	if body.Running != nil {
		if err := s.SetMagpieRunning(*body.Running); err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":      true,
		"running": s.magpieRunning.Load(),
		"url":     s.MagpieURL(),
	})
}
