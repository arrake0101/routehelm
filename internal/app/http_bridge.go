package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/vault"
)

type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

type rpcResponse struct {
	Result any       `json:"result,omitempty"`
	Error  *rpcError `json:"error,omitempty"`
}

func NewHTTPHandler(deps *Deps, assets fs.FS) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"mode": "headless",
		})
	})

	mux.HandleFunc("/wails/custom.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("// RouteHelm headless bridge runtime\n"))
		}
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("Access-Control-Allow-Origin", "*")

		ch, unsub := deps.SubscribeEvents()
		defer unsub()

		_, _ = fmt.Fprintf(w, "event: ready\ndata: {\"ok\":true}\n\n")
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				payload, _ := json.Marshal(ev.Data)
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Event, payload)
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("/api/rpc/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST", nil)
			return
		}
		methodName := strings.TrimPrefix(r.URL.Path, "/api/rpc/")
		body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			writeRPCError(w, http.StatusBadRequest, "bad_request", err.Error(), nil)
			return
		}
		res, code, rErr := dispatchRPC(deps, methodName, body)
		if rErr != nil {
			writeRPCError(w, code, rErr.Code, rErr.Message, rErr.Details)
			return
		}
		writeJSON(w, http.StatusOK, rpcResponse{Result: res})
	})

	if assets != nil {
		subFS := assets
		if sub, err := fs.Sub(assets, "frontend/dist"); err == nil {
			subFS = sub
		}
		fileServer := http.FileServer(http.FS(subFS))
		serveIndexWithBridge := func(w http.ResponseWriter) {
			raw, err := fs.ReadFile(subFS, "index.html")
			if err != nil {
				http.Error(w, "index.html not found", http.StatusNotFound)
				return
			}
			html := string(raw)
			snippet := `<script>window.__ROUTEHELM_HTTP_API__=window.location.origin;</script>`
			if strings.Contains(html, "</head>") {
				html = strings.Replace(html, "</head>", "  "+snippet+"\n  </head>", 1)
			} else {
				html = snippet + html
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(html))
		}
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeRPCError(w, http.StatusNotFound, "not_found", "unknown api route", nil)
				return
			}
			clean := strings.TrimPrefix(r.URL.Path, "/")
			if clean == "" || clean == "index.html" {
				serveIndexWithBridge(w)
				return
			}
			if _, err := fs.Stat(subFS, clean); err != nil {
				serveIndexWithBridge(w)
				return
			}
			fileServer.ServeHTTP(w, r)
		})
	}

	return withCORS(mux)
}

func ServeHeadless(ctx context.Context, deps *Deps, assets fs.FS, addr string) error {
	if strings.TrimSpace(addr) == "" {
		addr = "127.0.0.1:18490"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           NewHTTPHandler(deps, assets),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	fmt.Printf("RouteHelm headless HTTP bridge listening on http://%s\n", ln.Addr().String())
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func dispatchRPC(deps *Deps, name string, raw []byte) (any, int, *rpcError) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		trimmed = "{}"
	}

	switch name {
	// ShellService
	case "ShellService.GetBootstrapState":
		return deps.Shell.GetBootstrapState(), http.StatusOK, nil
	case "ShellService.SetRailExpanded":
		var in struct {
			Expanded bool `json:"expanded"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Shell.SetRailExpanded(in.Expanded)
		return wrapRes(res, err)
	case "ShellService.ToggleThemeMode":
		res, err := deps.Shell.ToggleThemeMode()
		return wrapRes(res, err)
	case "ShellService.SearchCommandPalette":
		var in struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal([]byte(trimmed), &in)
		return deps.Shell.SearchCommandPalette(in.Query), http.StatusOK, nil
	case "ShellService.CanQuit":
		return deps.Shell.CanQuit(), http.StatusOK, nil

	// SettingsService
	case "SettingsService.GetSettings":
		return deps.Settings.GetSettings(), http.StatusOK, nil
	case "SettingsService.GetRawJSON":
		res, err := deps.Settings.GetRawJSON()
		return wrapRes(res, err)
	case "SettingsService.SaveRawJSON":
		var in struct {
			Raw           string `json:"raw"`
			Caller        string `json:"caller"`
			ApprovalToken string `json:"approvalToken"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.SaveRawJSON(in.Raw, in.Caller, in.ApprovalToken)
		if errors.Is(err, config.ErrHITLRequired) || (err == nil && res.HITLCard != nil) {
			return res, http.StatusOK, nil
		}
		return wrapRes(res, err)
	case "SettingsService.Patch":
		var in config.PatchRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.Patch(in)
		if errors.Is(err, config.ErrHITLRequired) || (err == nil && res.HITLCard != nil) {
			return res, http.StatusOK, nil
		}
		return wrapRes(res, err)
	case "SettingsService.ApprovePatch":
		var in struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.ApprovePatch(in.Token)
		return wrapRes(res, err)
	case "SettingsService.RejectPatch":
		var in struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.Settings.RejectPatch(in.Token)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SettingsService.UndoLast":
		res, err := deps.Settings.UndoLast()
		return wrapRes(res, err)
	case "SettingsService.GetThemePresets":
		return deps.Settings.GetThemePresets(), http.StatusOK, nil
	case "SettingsService.ExportThemeSlice":
		res, err := deps.Settings.ExportThemeSlice()
		return wrapRes(res, err)
	case "SettingsService.ImportThemeSlice":
		var in struct {
			RawJSON string `json:"rawJson"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.ImportThemeSlice(in.RawJSON)
		return wrapRes(res, err)
	case "SettingsService.AuditThemeWCAG":
		var in struct {
			Tokens map[string]string `json:"tokens"`
		}
		_ = json.Unmarshal([]byte(trimmed), &in)
		return deps.Settings.AuditThemeWCAG(in.Tokens), http.StatusOK, nil

	// VaultService
	case "VaultService.ListCredentials":
		var in struct {
			KindFilter string `json:"kindFilter"`
		}
		_ = json.Unmarshal([]byte(trimmed), &in)
		res, err := deps.VaultSvc.ListCredentials(in.KindFilter)
		return wrapRes(res, err)
	case "VaultService.StoreCredential":
		var in StoreCredentialInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.VaultSvc.StoreCredential(in)
		return wrapRes(res, err)
	case "VaultService.RotateCredential":
		var in struct {
			Ref   string               `json:"ref"`
			Input StoreCredentialInput `json:"input"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.VaultSvc.RotateCredential(in.Ref, in.Input)
		return wrapRes(res, err)
	case "VaultService.DeleteCredential":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.VaultSvc.DeleteCredential(in.Ref)
		if errors.Is(err, vault.ErrCredentialInUse) {
			return nil, http.StatusConflict, &rpcError{Code: "credential_in_use", Message: err.Error()}
		}
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "VaultService.ListReferences":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.VaultSvc.ListReferences(in.Ref)
		return wrapRes(res, err)
	case "VaultService.CleanupOrphans":
		res, err := deps.VaultSvc.CleanupOrphans()
		return wrapRes(res, err)
	case "VaultService.ExportEncryptedBackup":
		var in struct {
			Passphrase string `json:"passphrase"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.VaultSvc.ExportEncryptedBackup(in.Passphrase)
		return wrapRes(res, err)
	case "VaultService.ImportEncryptedBackup":
		var in struct {
			Base64Blob string `json:"base64Blob"`
			Passphrase string `json:"passphrase"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.VaultSvc.ImportEncryptedBackup(in.Base64Blob, in.Passphrase)
		return wrapRes(res, err)
	case "VaultService.ImportLegacyFromDataDir":
		var in struct {
			DataDir string `json:"dataDir"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.VaultSvc.ImportLegacyFromDataDir(in.DataDir)
		return wrapRes(res, err)

	// I18nService
	case "I18nService.ListLocales":
		return deps.I18nSvc.ListLocales(), http.StatusOK, nil
	case "I18nService.GetCatalog":
		var in struct {
			Locale string `json:"locale"`
		}
		_ = json.Unmarshal([]byte(trimmed), &in)
		return deps.I18nSvc.GetCatalog(in.Locale), http.StatusOK, nil
	case "I18nService.ReloadExternalLocales":
		res, err := deps.I18nSvc.ReloadExternalLocales()
		return wrapRes(res, err)
	case "I18nService.SetUILocale":
		var in struct {
			Locale string `json:"locale"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.I18nSvc.SetUILocale(in.Locale)
		return wrapRes(res, err)
	case "I18nService.SetAgentReplyLanguage":
		var in struct {
			Policy string `json:"policy"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.I18nSvc.SetAgentReplyLanguage(in.Policy)
		return wrapRes(res, err)
	case "I18nService.SetRefundTicketLocale":
		var in struct {
			Locale string `json:"locale"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.I18nSvc.SetRefundTicketLocale(in.Locale)
		return wrapRes(res, err)

	// LogService
	case "LogService.ListLogs":
		var in struct {
			Category string `json:"category"`
			Query    string `json:"query"`
			Limit    int    `json:"limit"`
		}
		_ = json.Unmarshal([]byte(trimmed), &in)
		return deps.LogSvc.ListLogs(in.Category, in.Query, in.Limit), http.StatusOK, nil
	case "LogService.ClearLogs":
		err := deps.LogSvc.ClearLogs()
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "LogService.PublishClientAudit":
		var in struct {
			Category string `json:"category"`
			Level    string `json:"level"`
			Source   string `json:"source"`
			Message  string `json:"message"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		return deps.LogSvc.PublishClientAudit(in.Category, in.Level, in.Source, in.Message), http.StatusOK, nil

	default:
		return nil, http.StatusNotFound, &rpcError{Code: "unknown_method", Message: "unknown rpc method: " + name}
	}
}

func wrapRes(res any, err error) (any, int, *rpcError) {
	if err == nil {
		return res, http.StatusOK, nil
	}
	var ve *config.ValidationError
	if errors.As(err, &ve) {
		return nil, http.StatusBadRequest, &rpcError{Code: ve.Code, Message: ve.Error(), Details: ve}
	}
	if errors.Is(err, config.ErrInvalidToken) {
		return nil, http.StatusBadRequest, &rpcError{Code: "invalid_token", Message: err.Error()}
	}
	if errors.Is(err, config.ErrNothingUndo) {
		return nil, http.StatusBadRequest, &rpcError{Code: "nothing_to_undo", Message: err.Error()}
	}
	if errors.Is(err, vault.ErrCredentialNotFound) {
		return nil, http.StatusNotFound, &rpcError{Code: "not_found", Message: err.Error()}
	}
	return nil, http.StatusInternalServerError, &rpcError{Code: "internal_error", Message: err.Error()}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeRPCError(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, rpcResponse{
		Error: &rpcError{
			Code:    code,
			Message: message,
			Details: details,
		},
	})
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		next.ServeHTTP(w, r)
	})
}
