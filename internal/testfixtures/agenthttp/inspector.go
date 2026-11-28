package agenthttp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type CapturedRequest struct {
	ID        string              `json:"id"`
	Target    string              `json:"target"`
	Method    string              `json:"method"`
	Path      string              `json:"path"`
	Headers   map[string][]string `json:"headers"`
	BodyRaw   string              `json:"bodyRaw"`
	BodyJSON  any                 `json:"bodyJson,omitempty"`
	Timestamp string              `json:"timestamp"`
}

type SecretRule struct {
	Value         string `json:"value"`
	AllowedTarget string `json:"allowedTarget"` // e.g. "oai" | "anthropic" | "magpie" | "" (never allowed)
	AllowedHeader string `json:"allowedHeader"` // e.g. "Authorization" | "x-api-key" | ""
}

type LeakViolation struct {
	RequestID string `json:"requestId"`
	Target    string `json:"target"`
	Path      string `json:"path"`
	Location  string `json:"location"` // "body" | "path" | "header:<name>"
	Reason    string `json:"reason"`
}

type inspectorStore struct {
	mu       sync.Mutex
	seq      int
	requests []CapturedRequest
	secrets  []SecretRule
}

func newInspectorStore() *inspectorStore {
	return &inspectorStore{}
}

func (is *inspectorStore) wrap(target string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/__test__/") {
			next.ServeHTTP(w, r)
			return
		}
		var bodyBytes []byte
		if r.Body != nil {
			bodyBytes, _ = io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}
		var bodyJSON any
		if len(bytes.TrimSpace(bodyBytes)) > 0 {
			_ = json.Unmarshal(bodyBytes, &bodyJSON)
		}
		headersCopy := make(map[string][]string, len(r.Header))
		for k, vals := range r.Header {
			headersCopy[k] = append([]string(nil), vals...)
		}
		fullPath := r.URL.Path
		if r.URL.RawQuery != "" {
			fullPath += "?" + r.URL.RawQuery
		}

		is.mu.Lock()
		is.seq++
		is.requests = append(is.requests, CapturedRequest{
			ID:        fmt.Sprintf("req-%d", is.seq),
			Target:    target,
			Method:    r.Method,
			Path:      fullPath,
			Headers:   headersCopy,
			BodyRaw:   string(bodyBytes),
			BodyJSON:  bodyJSON,
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		})
		is.mu.Unlock()

		next.ServeHTTP(w, r)
	})
}

func (s *Server) RegisterSecrets(rules []SecretRule) {
	s.inspector.mu.Lock()
	defer s.inspector.mu.Unlock()
	for _, r := range rules {
		if len(r.Value) >= 4 {
			s.inspector.secrets = append(s.inspector.secrets, r)
		}
	}
}

func (s *Server) ClearSecrets() {
	s.inspector.mu.Lock()
	defer s.inspector.mu.Unlock()
	s.inspector.secrets = nil
}

func (s *Server) Requests() []CapturedRequest {
	s.inspector.mu.Lock()
	defer s.inspector.mu.Unlock()
	out := make([]CapturedRequest, len(s.inspector.requests))
	copy(out, s.inspector.requests)
	return out
}

func (s *Server) ClearRequests() {
	s.inspector.mu.Lock()
	defer s.inspector.mu.Unlock()
	s.inspector.requests = nil
}

func (s *Server) AssertNoLeaks() []LeakViolation {
	s.inspector.mu.Lock()
	reqs := append([]CapturedRequest(nil), s.inspector.requests...)
	secrets := append([]SecretRule(nil), s.inspector.secrets...)
	s.inspector.mu.Unlock()

	var violations []LeakViolation
	for _, req := range reqs {
		for _, sec := range secrets {
			if len(sec.Value) < 4 {
				continue
			}
			if strings.Contains(req.BodyRaw, sec.Value) {
				violations = append(violations, LeakViolation{
					RequestID: req.ID,
					Target:    req.Target,
					Path:      req.Path,
					Location:  "body",
					Reason:    "registered secret appeared in request bodyRaw",
				})
			}
			if strings.Contains(req.Path, sec.Value) {
				violations = append(violations, LeakViolation{
					RequestID: req.ID,
					Target:    req.Target,
					Path:      req.Path,
					Location:  "path",
					Reason:    "registered secret appeared in URL path/query",
				})
			}
			for hName, vals := range req.Headers {
				for _, hv := range vals {
					if strings.Contains(hv, sec.Value) {
						allowed := sec.AllowedTarget != "" &&
							sec.AllowedTarget == req.Target &&
							sec.AllowedHeader != "" &&
							strings.EqualFold(hName, sec.AllowedHeader)
						if !allowed {
							violations = append(violations, LeakViolation{
								RequestID: req.ID,
								Target:    req.Target,
								Path:      req.Path,
								Location:  "header:" + hName,
								Reason:    fmt.Sprintf("secret leaked to disallowed target=%s header=%s", req.Target, hName),
							})
						}
					}
				}
			}
		}
	}
	return violations
}

func (s *Server) handleInspectorRegisterSecrets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		Secrets []SecretRule `json:"secrets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.RegisterSecrets(body.Secrets)
	writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "registered": len(body.Secrets)})
}

func (s *Server) handleInspectorRequests(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSONResp(w, http.StatusOK, map[string]any{"requests": s.Requests()})
	case http.MethodDelete:
		s.ClearRequests()
		writeJSONResp(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or DELETE required"})
	}
}

func (s *Server) handleInspectorAssertNoLeaks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		return
	}
	violations := s.AssertNoLeaks()
	if len(violations) > 0 {
		writeJSONResp(w, http.StatusBadRequest, map[string]any{"ok": false, "violations": violations})
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "violations": []LeakViolation{}})
}
