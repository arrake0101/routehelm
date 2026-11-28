package agenthttp

import (
	"encoding/json"
	"net/http"
	"time"
)

type ModelsDevModel struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	ToolCall   bool            `json:"tool_call"`
	Reasoning  bool            `json:"reasoning"`
	Attachment bool            `json:"attachment,omitempty"`
	Limit      ModelsDevLimit  `json:"limit"`
	Cost       *ModelsDevCost  `json:"cost,omitempty"`
}

type ModelsDevLimit struct {
	Context int `json:"context"`
	Output  int `json:"output"`
}

type ModelsDevCost struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
}

type ModelsDevProvider struct {
	ID     string                    `json:"id"`
	Name   string                    `json:"name"`
	API    string                    `json:"api,omitempty"`
	Env    []string                  `json:"env,omitempty"`
	Models map[string]ModelsDevModel `json:"models"`
}

func defaultModelsDevCatalog() map[string]ModelsDevProvider {
	return map[string]ModelsDevProvider{
		"opencode-go": {
			ID:   "opencode-go",
			Name: "OpenCode Go",
			API:  "https://opencode.ai/zen/v1",
			Env:  []string{"OPENCODE_API_KEY"},
			Models: map[string]ModelsDevModel{
				"glm-5": {
					ID: "glm-5", Name: "GLM-5", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 128000, Output: 16384},
					Cost:  &ModelsDevCost{Input: 0.5, Output: 1.5},
				},
				"kimi-k2.5": {
					ID: "kimi-k2.5", Name: "Kimi K2.5", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 200000, Output: 32768},
					Cost:  &ModelsDevCost{Input: 0.8, Output: 2.4},
				},
				"claude-sonnet-4": {
					ID: "claude-sonnet-4", Name: "Claude Sonnet 4", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 200000, Output: 16384},
					Cost:  &ModelsDevCost{Input: 3.0, Output: 15.0},
				},
			},
		},
		"ollama-cloud": {
			ID:   "ollama-cloud",
			Name: "Ollama Cloud",
			API:  "https://ollama.com/v1",
			Env:  []string{"OLLAMA_API_KEY"},
			Models: map[string]ModelsDevModel{
				"qwen2.5-72b": {
					ID: "qwen2.5-72b", Name: "Qwen 2.5 72B", ToolCall: true, Reasoning: false,
					Limit: ModelsDevLimit{Context: 128000, Output: 8192},
					Cost:  &ModelsDevCost{Input: 0.4, Output: 0.9},
				},
				"llama3.3-70b": {
					ID: "llama3.3-70b", Name: "Llama 3.3 70B", ToolCall: true, Reasoning: false,
					Limit: ModelsDevLimit{Context: 128000, Output: 8192},
					Cost:  &ModelsDevCost{Input: 0.35, Output: 0.8},
				},
			},
		},
		"openrouter": {
			ID:   "openrouter",
			Name: "OpenRouter",
			API:  "https://openrouter.ai/api/v1",
			Env:  []string{"OPENROUTER_API_KEY"},
			Models: map[string]ModelsDevModel{
				"anthropic/claude-sonnet-4": {
					ID: "anthropic/claude-sonnet-4", Name: "Claude Sonnet 4 (OR)", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 200000, Output: 16384},
					Cost:  &ModelsDevCost{Input: 3.0, Output: 15.0},
				},
				"openai/gpt-4.1": {
					ID: "openai/gpt-4.1", Name: "GPT-4.1 (OR)", ToolCall: true, Reasoning: false,
					Limit: ModelsDevLimit{Context: 1000000, Output: 32768},
					Cost:  &ModelsDevCost{Input: 2.0, Output: 8.0},
				},
			},
		},
		"openai": {
			ID:   "openai",
			Name: "OpenAI",
			API:  "https://api.openai.com/v1",
			Env:  []string{"OPENAI_API_KEY"},
			Models: map[string]ModelsDevModel{
				"gpt-4.1": {
					ID: "gpt-4.1", Name: "GPT-4.1", ToolCall: true, Reasoning: false,
					Limit: ModelsDevLimit{Context: 1000000, Output: 32768},
					Cost:  &ModelsDevCost{Input: 2.0, Output: 8.0},
				},
				"o3-mini": {
					ID: "o3-mini", Name: "o3-mini", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 200000, Output: 100000},
					Cost:  &ModelsDevCost{Input: 1.1, Output: 4.4},
				},
			},
		},
		"anthropic": {
			ID:   "anthropic",
			Name: "Anthropic",
			API:  "https://api.anthropic.com/v1",
			Env:  []string{"ANTHROPIC_API_KEY"},
			Models: map[string]ModelsDevModel{
				"claude-sonnet-4-20250514": {
					ID: "claude-sonnet-4-20250514", Name: "Claude Sonnet 4", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 200000, Output: 16384},
					Cost:  &ModelsDevCost{Input: 3.0, Output: 15.0},
				},
				"claude-3-5-haiku-20241022": {
					ID: "claude-3-5-haiku-20241022", Name: "Claude 3.5 Haiku", ToolCall: true, Reasoning: false,
					Limit: ModelsDevLimit{Context: 200000, Output: 8192},
					Cost:  &ModelsDevCost{Input: 0.8, Output: 4.0},
				},
			},
		},
		"deepseek": {
			ID:   "deepseek",
			Name: "DeepSeek",
			API:  "https://api.deepseek.com/v1",
			Env:  []string{"DEEPSEEK_API_KEY"},
			Models: map[string]ModelsDevModel{
				"deepseek-chat": {
					ID: "deepseek-chat", Name: "DeepSeek V3", ToolCall: true, Reasoning: false,
					Limit: ModelsDevLimit{Context: 128000, Output: 8192},
					Cost:  &ModelsDevCost{Input: 0.27, Output: 1.1},
				},
				"deepseek-reasoner": {
					ID: "deepseek-reasoner", Name: "DeepSeek R1", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 128000, Output: 16384},
					Cost:  &ModelsDevCost{Input: 0.55, Output: 2.19},
				},
			},
		},
		"google": {
			ID:   "google",
			Name: "Google",
			API:  "https://generativelanguage.googleapis.com/v1beta/openai",
			Env:  []string{"GEMINI_API_KEY"},
			Models: map[string]ModelsDevModel{
				"gemini-2.5-pro": {
					ID: "gemini-2.5-pro", Name: "Gemini 2.5 Pro", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 1000000, Output: 65536},
					Cost:  &ModelsDevCost{Input: 1.25, Output: 10.0},
				},
				"gemini-2.5-flash": {
					ID: "gemini-2.5-flash", Name: "Gemini 2.5 Flash", ToolCall: true, Reasoning: true,
					Limit: ModelsDevLimit{Context: 1000000, Output: 65536},
					Cost:  &ModelsDevCost{Input: 0.15, Output: 0.6},
				},
			},
		},
	}
}

func (s *Server) SetModelsDevMode(mode string) {
	s.modelsDevMu.Lock()
	defer s.modelsDevMu.Unlock()
	if mode == "" {
		mode = "ok"
	}
	s.modelsDevMode = mode
}

func (s *Server) modelsDevHandler() http.Handler {
	mux := http.NewServeMux()
	serveFn := func(w http.ResponseWriter, r *http.Request) {
		s.modelsDevMu.RLock()
		mode := s.modelsDevMode
		cat := s.modelsCatalog
		s.modelsDevMu.RUnlock()

		switch mode {
		case "http500":
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": "models.dev upstream 500"})
			return
		case "malformed_json":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"opencode-go": {broken_json`))
			return
		case "timeout":
			select {
			case <-time.After(30 * time.Second):
			case <-r.Context().Done():
			}
			return
		default:
			writeJSONResp(w, http.StatusOK, cat)
		}
	}
	mux.HandleFunc("/api.json", serveFn)
	mux.HandleFunc("/models.json", serveFn)
	return mux
}

func (s *Server) handleModelsDevModeControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.SetModelsDevMode(body.Mode)
	writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "mode": body.Mode})
}
