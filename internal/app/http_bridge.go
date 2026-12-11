package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/flow"
	"routehelm/internal/netsec"
	"routehelm/internal/probe"
	"routehelm/internal/proxy"
	"routehelm/internal/proxyservice"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
	"routehelm/internal/updater"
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

type authenticatedHTTPHandler struct {
	handler http.Handler
	token   string
}

func (a *authenticatedHTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.handler.ServeHTTP(w, r)
}

func (a *authenticatedHTTPHandler) BridgeToken() string {
	return a.token
}

// BridgeTokenOf extracts the per-instance bearer token from a handler returned by NewHTTPHandler.
func BridgeTokenOf(h http.Handler) string {
	if b, ok := h.(interface{ BridgeToken() string }); ok {
		return b.BridgeToken()
	}
	return ""
}

func generateBridgeToken() string {
	var raw [32]byte
	if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
		// crypto/rand should never fail on supported OSes; panic rather than running with a weak/empty auth token.
		panic("generate headless bridge token: " + err.Error())
	}
	return hex.EncodeToString(raw[:])
}

func constantTimeTokenMatch(got, want string) bool {
	if got == "" || want == "" || len(got) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func checkBridgeAuth(r *http.Request, expectedToken string, allowQuery bool) bool {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			tok := strings.TrimSpace(auth[7:])
			if constantTimeTokenMatch(tok, expectedToken) {
				return true
			}
		}
	}
	if allowQuery {
		if tok := strings.TrimSpace(r.URL.Query().Get("token")); tok != "" {
			if constantTimeTokenMatch(tok, expectedToken) {
				return true
			}
		}
	}
	return false
}

func isAllowedBridgeOrigin(origin, reqHost string) bool {
	trimmed := strings.TrimSpace(origin)
	if trimmed == "" {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if scheme == "wails" {
		return host == "" || host == "wails.localhost" || host == "localhost"
	}
	if scheme != "http" && scheme != "https" {
		return false
	}
	switch host {
	case "localhost", "127.0.0.1", "::1", "wails.localhost":
		return true
	}
	// Also allow exact same loopback host if served on an explicit local address
	if reqHost != "" {
		rh := reqHost
		if h, _, err := net.SplitHostPort(reqHost); err == nil {
			rh = h
		}
		rh = strings.ToLower(strings.Trim(rh, "[]"))
		if rh == host && (rh == "127.0.0.1" || rh == "::1" || rh == "localhost") {
			return true
		}
	}
	return false
}

func NewHTTPHandler(deps *Deps, assets fs.FS) http.Handler {
	bridgeToken := generateBridgeToken()
	mux := http.NewServeMux()

	requireAuth := func(w http.ResponseWriter, r *http.Request, allowQuery bool) bool {
		if !checkBridgeAuth(r, bridgeToken, allowQuery) {
			writeRPCError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bridge bearer token", nil)
			return false
		}
		return true
	}

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"mode": "headless",
		})
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r, true) {
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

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
				payload := ev.RawJSON
				if len(payload) == 0 {
					payload, _ = json.Marshal(ev.Data)
				}
				if ev.ID != "" {
					_, _ = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", ev.ID, ev.Event, payload)
				} else {
					_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Event, payload)
				}
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("/api/rpc/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST", nil)
			return
		}
		if !requireAuth(w, r, false) {
			return
		}
		methodName := strings.TrimPrefix(r.URL.Path, "/api/rpc/")
		body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
		if err != nil {
			writeRPCError(w, http.StatusBadRequest, "bad_request", err.Error(), nil)
			return
		}
		res, code, settingsRev, rErr := dispatchRPCWithRev(deps, methodName, body)
		if settingsRev > 0 {
			w.Header().Set("X-RouteHelm-Settings-Rev", strconv.FormatUint(settingsRev, 10))
		}
		if rErr != nil {
			msg := rErr.Message
			details := rErr.Details
			if deps != nil && deps.Vault != nil {
				msg = deps.Vault.ScrubText(msg)
				if details != nil {
					details = deps.Vault.ScrubAny(details)
				}
			}
			writeRPCError(w, code, rErr.Code, msg, details)
			return
		}
		writeJSON(w, http.StatusOK, rpcResponse{Result: res})
	})

	mux.HandleFunc("/api/ws/ssh/", func(w http.ResponseWriter, r *http.Request) {
		if !requireAuth(w, r, true) {
			return
		}
		sessionID := strings.TrimPrefix(r.URL.Path, "/api/ws/ssh/")
		if sessionID == "" {
			sessionID = r.URL.Query().Get("sessionId")
		}
		if sessionID == "" {
			http.Error(w, "missing sessionId", http.StatusBadRequest)
			return
		}
		ch, unsub, err := deps.SSH.SubscribeSession(sessionID)
		if err != nil {
			http.Error(w, deps.scrubErr(err).Error(), http.StatusNotFound)
			return
		}
		defer unsub()

		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			OriginPatterns: []string{
				"localhost", "localhost:*",
				"127.0.0.1", "127.0.0.1:*",
				"[::1]", "[::1]:*",
				"wails.localhost", "wails.localhost:*",
			},
		})
		if err != nil {
			return
		}
		defer conn.CloseNow()

		wsCtx, wsCancel := context.WithCancel(r.Context())
		defer wsCancel()
		if r.URL.Query().Get("scrollback") == "1" {
			if sb, hid, seq, sberr := deps.SSH.GetScrollbackWithSeq(sessionID); sberr == nil && sb != "" {
				payload, _ := json.Marshal(ssh.StreamChunk{
					Type:      "data",
					SessionID: sessionID,
					HostID:    hid,
					Data:      sb,
					Seq:       seq,
				})
				_ = conn.Write(wsCtx, websocket.MessageText, payload)
			}
		}

		go func() {
			defer wsCancel()
			for {
				_, raw, rerr := conn.Read(wsCtx)
				if rerr != nil {
					return
				}
				var msg struct {
					Type string `json:"type"`
					Data string `json:"data"`
					Cols int    `json:"cols"`
					Rows int    `json:"rows"`
				}
				if err := json.Unmarshal(raw, &msg); err != nil {
					continue
				}
				switch msg.Type {
				case "input":
					_ = deps.SSH.SendInput(sessionID, msg.Data)
				case "resize":
					_ = deps.SSH.ResizePTY(sessionID, msg.Cols, msg.Rows)
				}
			}
		}()

		for {
			select {
			case <-wsCtx.Done():
				return
			case chunk, ok := <-ch:
				if !ok {
					_ = conn.Close(websocket.StatusNormalClosure, "session closed")
					return
				}
				payload, _ := json.Marshal(chunk)
				if werr := conn.Write(wsCtx, websocket.MessageText, payload); werr != nil {
					return
				}
			}
		}
	})

	mux.HandleFunc("/api/sftp/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST", nil)
			return
		}
		if !requireAuth(w, r, false) {
			return
		}
		hostID := strings.TrimSpace(r.URL.Query().Get("hostId"))
		remotePath := strings.TrimSpace(r.URL.Query().Get("path"))
		if hostID == "" || remotePath == "" {
			writeRPCError(w, http.StatusBadRequest, "bad_request", "hostId and path are required", nil)
			return
		}
		var (
			reader io.Reader = r.Body
			size             = r.ContentLength
		)
		if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
			if err := r.ParseMultipartForm(64 << 20); err != nil {
				writeRPCError(w, http.StatusBadRequest, "bad_multipart", err.Error(), nil)
				return
			}
			file, hdr, err := r.FormFile("file")
			if err != nil {
				writeRPCError(w, http.StatusBadRequest, "missing_file", err.Error(), nil)
				return
			}
			defer file.Close()
			reader = file
			size = hdr.Size
		}
		if err := deps.SSH.Upload(r.Context(), hostID, remotePath, reader, size, nil); err != nil {
			_, code, rErr := wrapRes(deps, nil, deps.scrubErr(err))
			writeRPCError(w, code, rErr.Code, rErr.Message, rErr.Details)
			return
		}
		writeJSON(w, http.StatusOK, rpcResponse{Result: map[string]bool{"ok": true}})
	})

	mux.HandleFunc("/api/sftp/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET", nil)
			return
		}
		if !requireAuth(w, r, true) {
			return
		}
		hostID := strings.TrimSpace(r.URL.Query().Get("hostId"))
		remotePath := strings.TrimSpace(r.URL.Query().Get("path"))
		if hostID == "" || remotePath == "" {
			writeRPCError(w, http.StatusBadRequest, "bad_request", "hostId and path are required", nil)
			return
		}
		data, err := deps.SSH.DownloadBytes(r.Context(), hostID, remotePath)
		if err != nil {
			_, code, rErr := wrapRes(deps, nil, deps.scrubErr(err))
			writeRPCError(w, code, rErr.Code, rErr.Message, rErr.Details)
			return
		}
		name := path.Base(remotePath)
		if name == "" || name == "/" || name == "." {
			name = "download.bin"
		}
		safeName := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(name)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeName))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/api/probe/local-panel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET", nil)
			return
		}
		if !requireAuth(w, r, false) {
			return
		}
		res, err := deps.ProbeSvc.GetLocalPanelInfo()
		wrapped, code, rErr := wrapRes(deps, res, err)
		if rErr != nil {
			writeRPCError(w, code, rErr.Code, rErr.Message, rErr.Details)
			return
		}
		writeJSON(w, http.StatusOK, rpcResponse{Result: wrapped})
	})

	mux.HandleFunc("/api/probe/local-panel/theme", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeRPCError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use POST", nil)
			return
		}
		if !requireAuth(w, r, false) {
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeRPCError(w, http.StatusBadRequest, "bad_request", err.Error(), nil)
			return
		}
		trimmed := strings.TrimSpace(string(body))
		if trimmed == "" {
			trimmed = "{}"
		}
		var in probe.SetLocalCFSMThemeRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			writeRPCError(w, http.StatusBadRequest, "bad_json", err.Error(), nil)
			return
		}
		res, rev, err := deps.ProbeSvc.setLocalCFSMThemeWithRev(in)
		if rev > 0 {
			w.Header().Set("X-RouteHelm-Settings-Rev", strconv.FormatUint(rev, 10))
		}
		wrapped, code, rErr := wrapRes(deps, res, err)
		if rErr != nil {
			writeRPCError(w, code, rErr.Code, rErr.Message, rErr.Details)
			return
		}
		writeJSON(w, http.StatusOK, rpcResponse{Result: wrapped})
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
			snippet := fmt.Sprintf(`<meta name="rh-bridge-token" content="%s">`+"\n  "+`<script>window.__ROUTEHELM_HTTP_API__=window.location.origin;</script>`, bridgeToken)
			if strings.Contains(html, "</head>") {
				html = strings.Replace(html, "</head>", "  "+snippet+"\n  </head>", 1)
			} else {
				html = snippet + html
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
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
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
		})
	}

	return &authenticatedHTTPHandler{
		handler: withStrictCORS(mux),
		token:   bridgeToken,
	}
}

func ServeHeadless(ctx context.Context, deps *Deps, assets fs.FS, addr string) error {
	prewarmFrontendAssets(assets)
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

func dispatchRPCWithRev(deps *Deps, name string, raw []byte) (any, int, uint64, *rpcError) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		trimmed = "{}"
	}

	wrap := func(res any, err error) (any, int, uint64, *rpcError) {
		r, c, re := wrapRes(deps, res, err)
		return r, c, 0, re
	}
	wrapWithRev := func(res any, rev uint64, err error) (any, int, uint64, *rpcError) {
		r, c, re := wrapRes(deps, res, err)
		return r, c, rev, re
	}

	switch name {
	// ShellService
	case "ShellService.GetBootstrapState":
		var in struct {
			IncludeCatalog bool `json:"includeCatalog"`
		}
		_ = json.Unmarshal([]byte(trimmed), &in)
		return deps.Shell.getBootstrapState(in.IncludeCatalog), http.StatusOK, 0, nil
	case "ShellService.SetRailExpanded":
		var in struct {
			Expanded bool `json:"expanded"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.Shell.setRailExpandedWithRev(in.Expanded)
		return wrapWithRev(res, rev, err)
	case "ShellService.ToggleThemeMode":
		res, rev, err := deps.Shell.toggleThemeModeWithRev()
		return wrapWithRev(res, rev, err)
	case "ShellService.SearchCommandPalette":
		var in struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		return deps.Shell.SearchCommandPalette(in.Query), http.StatusOK, 0, nil
	case "ShellService.CanQuit":
		return deps.Shell.CanQuit(), http.StatusOK, 0, nil
	case "ShellService.MinimizeToTray":
		err := deps.Shell.MinimizeToTray()
		return wrap(map[string]bool{"ok": err == nil}, err)
	case "ShellService.OpenMainWindow":
		var in struct {
			Route string `json:"route"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		err := deps.Shell.OpenMainWindow(in.Route)
		return wrap(map[string]bool{"ok": err == nil}, err)
	case "ShellService.HideTrayPopover":
		err := deps.Shell.HideTrayPopover()
		return wrap(map[string]bool{"ok": err == nil}, err)
	case "ShellService.QuitApp":
		err := deps.Shell.QuitApp()
		return wrap(map[string]bool{"ok": err == nil}, err)
	case "ShellService.PromptTunPrivilege":
		var in struct {
			ErrMsg     string `json:"errMsg"`
			StartProxy bool   `json:"startProxy"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		err := deps.Shell.PromptTunPrivilege(in.ErrMsg, in.StartProxy)
		return wrap(map[string]bool{"ok": err == nil}, err)

	// SettingsService
	case "SettingsService.GetSettings":
		res, rev := deps.Settings.getSettingsWithRev()
		return res, http.StatusOK, rev, nil
	case "SettingsService.GetRawJSON":
		res, err := deps.Settings.GetRawJSON()
		return wrap(res, err)
	case "SettingsService.SaveRawJSON":
		var in struct {
			Raw           string `json:"raw"`
			Caller        string `json:"caller"`
			ApprovalToken string `json:"approvalToken"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.Settings.saveRawJSONWithRev(in.Raw, in.Caller, in.ApprovalToken)
		if errors.Is(err, config.ErrHITLRequired) || (err == nil && res.HITLCard != nil) {
			return res, http.StatusOK, rev, nil
		}
		return wrapWithRev(res, rev, err)
	case "SettingsService.Patch":
		var in config.PatchRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.Settings.patchWithRev(in)
		if errors.Is(err, config.ErrHITLRequired) || (err == nil && res.HITLCard != nil) {
			return res, http.StatusOK, rev, nil
		}
		return wrapWithRev(res, rev, err)
	case "SettingsService.ApprovePatch":
		var in struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.Settings.approvePatchWithRev(in.Token)
		return wrapWithRev(res, rev, err)
	case "SettingsService.RejectPatch":
		var in struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.Settings.RejectPatch(in.Token)
		return wrap(map[string]bool{"ok": err == nil}, err)
	case "SettingsService.UndoLast":
		res, rev, err := deps.Settings.undoLastWithRev()
		return wrapWithRev(res, rev, err)
	case "SettingsService.GetThemePresets":
		return deps.Settings.GetThemePresets(), http.StatusOK, 0, nil
	case "SettingsService.ExportThemeSlice":
		res, err := deps.Settings.ExportThemeSlice()
		return wrap(res, err)
	case "SettingsService.ImportThemeSlice":
		var in struct {
			RawJSON string `json:"rawJson"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.Settings.importThemeSliceWithRev(in.RawJSON)
		return wrapWithRev(res, rev, err)
	case "SettingsService.AuditThemeWCAG":
		var in struct {
			Tokens map[string]string `json:"tokens"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		return deps.Settings.AuditThemeWCAG(in.Tokens), http.StatusOK, 0, nil
	case "SettingsService.ListConnectors":
		return deps.Settings.ListConnectors(), http.StatusOK, 0, nil
	case "SettingsService.UpsertConnector":
		var in UpsertConnectorInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.Settings.upsertConnectorWithRev(in)
		in.Secret = ""
		return wrapWithRev(res, rev, err)
	case "SettingsService.SetConnectorEnabled":
		var in struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.Settings.setConnectorEnabledWithRev(in.ID, in.Enabled)
		return wrapWithRev(res, rev, err)
	case "SettingsService.DeleteConnector":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		rev, err := deps.Settings.deleteConnectorWithRev(in.ID)
		return wrapWithRev(map[string]bool{"ok": err == nil}, rev, err)
	case "SettingsService.GetSetupInboxStatus":
		return deps.Settings.GetSetupInboxStatus(), http.StatusOK, 0, nil
	case "SettingsService.RefreshConnectorHealth":
		var in struct {
			Force bool `json:"force"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.RefreshConnectorHealth(in.Force)
		return wrap(res, err)
	case "SettingsService.VerifyAndSaveConnectorKey":
		var in VerifyConnectorKeyInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.VerifyAndSaveConnectorKey(in)
		in.Secret = ""
		return wrap(res, err)
	case "SettingsService.ClearConnectorKey":
		var in struct {
			ID        string `json:"id"`
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.ClearConnectorKey(in.ID, in.SessionID)
		return wrap(res, err)
	case "SettingsService.GetDataDirInfo":
		return deps.Settings.GetDataDirInfo(), http.StatusOK, 0, nil
	case "SettingsService.ConfirmDataDir":
		var in struct {
			TargetDir string `json:"targetDir"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.ConfirmDataDir(in.TargetDir)
		return wrap(res, err)
	case "SettingsService.MigrateDataDir":
		var in struct {
			TargetDir string `json:"targetDir"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.MigrateDataDir(in.TargetDir)
		return wrap(res, err)
	case "SettingsService.ImportLegacyDataDir":
		var in struct {
			LegacyDir string `json:"legacyDir"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.Settings.ImportLegacyDataDir(in.LegacyDir)
		return wrap(res, err)
	case "SettingsService.OpenDataDir":
		res, err := deps.Settings.OpenDataDir()
		return wrap(res, err)
	case "SettingsService.GetManagedSingBoxStatus":
		return deps.Settings.GetManagedSingBoxStatus(), http.StatusOK, 0, nil

	// I18nService
	case "I18nService.ListLocales":
		return deps.I18nSvc.ListLocales(), http.StatusOK, 0, nil
	case "I18nService.GetCatalog":
		var in struct {
			Locale string `json:"locale"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		return deps.I18nSvc.GetCatalog(in.Locale), http.StatusOK, 0, nil
	case "I18nService.ReloadExternalLocales":
		res, err := deps.I18nSvc.ReloadExternalLocales()
		return wrap(res, err)
	case "I18nService.SetUILocale":
		var in struct {
			Locale string `json:"locale"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.I18nSvc.setUILocaleWithRev(in.Locale)
		return wrapWithRev(res, rev, err)
	case "I18nService.SetAgentReplyLanguage":
		var in struct {
			Policy string `json:"policy"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.I18nSvc.setAgentReplyLanguageWithRev(in.Policy)
		return wrapWithRev(res, rev, err)

	// Settings-mutating ProxyService & ProbeService RPCs (return X-RouteHelm-Settings-Rev)
	case "ProbeService.SaveHubConfig":
		var in config.ProbeHubSettings
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.ProbeSvc.saveHubConfigWithRev(in)
		return wrapWithRev(res, rev, err)
	case "ProbeService.SetLocalCFSMTheme":
		var in probe.SetLocalCFSMThemeRequest
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, rev, err := deps.ProbeSvc.setLocalCFSMThemeWithRev(in)
		return wrapWithRev(res, rev, err)
	case "ProxyService.Start":
		var in ProxyStartRequest
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, rev, err := deps.ProxySvc.startWithRev(in)
		return wrapWithRev(res, rev, err)
	case "ProxyService.Stop":
		res, rev, err := deps.ProxySvc.stopWithRev()
		return wrapWithRev(res, rev, err)
	case "ProxyService.Reload":
		res, rev, err := deps.ProxySvc.reloadWithRev()
		return wrapWithRev(res, rev, err)
	case "ProxyService.SetMode":
		var in struct {
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.ProxySvc.setModeWithRev(in.Mode)
		return wrapWithRev(res, rev, err)
	case "ProxyService.SetSystemProxy":
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.ProxySvc.setSystemProxyWithRev(in.Enabled)
		return wrapWithRev(res, rev, err)
	case "ProxyService.SetTunMode":
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.ProxySvc.setTunModeWithRev(in.Enabled)
		return wrapWithRev(res, rev, err)
	case "ProxyService.SelectProfile":
		var in struct {
			SourceKind string `json:"sourceKind"`
			ProfileID  string `json:"profileId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.ProxySvc.selectProfileWithRev(in.SourceKind, in.ProfileID)
		return wrapWithRev(res, rev, err)
	case "ProxyService.DeleteExternalProfile":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		rev, err := deps.ProxySvc.deleteExternalProfileWithRev(in.ID)
		return wrapWithRev(map[string]bool{"ok": err == nil}, rev, err)
	case "ProxyService.SaveSettings":
		var in config.LocalProxySettings
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, 0, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, rev, err := deps.ProxySvc.saveSettingsWithRev(in)
		return wrapWithRev(res, rev, err)

	default:
		res, code, rErr := dispatchRPCOther(deps, name, trimmed)
		return res, code, 0, rErr
	}
}

func dispatchRPCOther(deps *Deps, name, trimmed string) (any, int, *rpcError) {
	wrapRes := func(res any, err error) (any, int, *rpcError) {
		return wrapRes(deps, res, err)
	}
	switch name {
	// VaultService
	case "VaultService.ListCredentials":
		var in struct {
			KindFilter string `json:"kindFilter"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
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

	// LogService
	case "LogService.ListLogs":
		var in struct {
			Category string `json:"category"`
			Query    string `json:"query"`
			Limit    int    `json:"limit"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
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

	// HostService
	case "HostService.ListHosts":
		res, err := deps.HostSvc.ListHosts()
		return wrapRes(res, err)
	case "HostService.GetHost":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.HostSvc.GetHost(in.ID)
		return wrapRes(res, err)
	case "HostService.ParseMerchantEmail":
		var in struct {
			Raw string `json:"raw"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		return deps.HostSvc.ParseMerchantEmail(in.Raw), http.StatusOK, nil
	case "HostService.AddHost":
		var in AddHostInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.HostSvc.AddHost(in)
		return wrapRes(res, err)
	case "HostService.UpdateHost":
		var in UpdateHostInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.HostSvc.UpdateHost(in)
		return wrapRes(res, err)
	case "HostService.ResetHostKey":
		var in struct {
			ID     string `json:"id"`
			HostID string `json:"hostId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		targetID := strings.TrimSpace(in.ID)
		if targetID == "" {
			targetID = strings.TrimSpace(in.HostID)
		}
		res, err := deps.HostSvc.ResetHostKey(targetID)
		return wrapRes(res, err)
	case "HostService.DeleteHost":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.HostSvc.DeleteHost(in.ID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "HostService.ProbeHost":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.HostSvc.ProbeHost(in.ID)
		return wrapRes(res, err)
	case "HostService.SetHostMutedAutoTags":
		var in struct {
			HostID    string   `json:"hostId"`
			ID        string   `json:"id"`
			MutedDims []string `json:"mutedDims"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		targetID := strings.TrimSpace(in.HostID)
		if targetID == "" {
			targetID = strings.TrimSpace(in.ID)
		}
		res, err := deps.HostSvc.SetHostMutedAutoTags(targetID, in.MutedDims)
		return wrapRes(res, err)
	case "HostService.ListHostLogs":
		var in struct {
			HostID string `json:"hostId"`
			Limit  int    `json:"limit"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.HostSvc.ListHostLogs(in.HostID, in.Limit)
		return wrapRes(res, err)
	case "HostService.ListPhysicalNICs":
		res, err := deps.HostSvc.ListPhysicalNICs()
		return wrapRes(res, err)
	case "HostService.ProbePhysicalDirect":
		var in struct {
			HostID       string `json:"hostId"`
			PreferredNIC string `json:"preferredNic"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.HostSvc.ProbePhysicalDirect(in.HostID, in.PreferredNIC)
		return wrapRes(res, err)
	case "HostService.RunReadOnlyAudit":
		var in struct {
			HostID       string `json:"hostId"`
			PreferredNIC string `json:"preferredNic"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.HostSvc.RunReadOnlyAudit(in.HostID, in.PreferredNIC)
		return wrapRes(res, err)

	// SSHService
	case "SSHService.OpenOrAttachPTY":
		var in struct {
			HostID string `json:"hostId"`
			Cols   int    `json:"cols"`
			Rows   int    `json:"rows"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SSHSvc.OpenOrAttachPTY(in.HostID, in.Cols, in.Rows)
		return wrapRes(res, err)
	case "SSHService.SendInput":
		var in struct {
			SessionID string `json:"sessionId"`
			Data      string `json:"data"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SSHSvc.SendInput(in.SessionID, in.Data)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SSHService.ResizePTY":
		var in struct {
			SessionID string `json:"sessionId"`
			Cols      int    `json:"cols"`
			Rows      int    `json:"rows"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SSHSvc.ResizePTY(in.SessionID, in.Cols, in.Rows)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SSHService.CloseSession":
		var in struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SSHSvc.CloseSession(in.SessionID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SSHService.ListActiveSessions":
		return deps.SSHSvc.ListActiveSessions(), http.StatusOK, nil
	case "SSHService.PrepareAgentDiagnostic":
		var in struct {
			HostID  string `json:"hostId"`
			Excerpt string `json:"excerpt"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		return deps.SSHSvc.PrepareAgentDiagnostic(in.HostID, in.Excerpt), http.StatusOK, nil

	// SFTPService
	case "SFTPService.ListDir":
		var in struct {
			HostID    string `json:"hostId"`
			RemoteDir string `json:"remoteDir"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SFTPSvc.ListDir(in.HostID, in.RemoteDir)
		return wrapRes(res, err)
	case "SFTPService.Stat":
		var in struct {
			HostID     string `json:"hostId"`
			RemotePath string `json:"remotePath"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SFTPSvc.Stat(in.HostID, in.RemotePath)
		return wrapRes(res, err)
	case "SFTPService.ReadTextPreview":
		var in struct {
			HostID     string `json:"hostId"`
			RemotePath string `json:"remotePath"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SFTPSvc.ReadTextPreview(in.HostID, in.RemotePath)
		return wrapRes(res, err)
	case "SFTPService.SaveTextFile":
		var in struct {
			HostID       string `json:"hostId"`
			RemotePath   string `json:"remotePath"`
			Content      string `json:"content"`
			CreateBackup bool   `json:"createBackup"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SFTPSvc.SaveTextFile(in.HostID, in.RemotePath, in.Content, in.CreateBackup)
		return wrapRes(res, err)
	case "SFTPService.UploadBase64":
		var in struct {
			HostID     string `json:"hostId"`
			RemotePath string `json:"remotePath"`
			Base64Data string `json:"base64Data"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SFTPSvc.UploadBase64(in.HostID, in.RemotePath, in.Base64Data)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SFTPService.DownloadBase64":
		var in struct {
			HostID     string `json:"hostId"`
			RemotePath string `json:"remotePath"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SFTPSvc.DownloadBase64(in.HostID, in.RemotePath)
		return wrapRes(res, err)
	case "SFTPService.Mkdir":
		var in struct {
			HostID    string `json:"hostId"`
			RemoteDir string `json:"remoteDir"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SFTPSvc.Mkdir(in.HostID, in.RemoteDir)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SFTPService.Remove":
		var in struct {
			HostID     string `json:"hostId"`
			RemotePath string `json:"remotePath"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SFTPSvc.Remove(in.HostID, in.RemotePath)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SFTPService.Rename":
		var in struct {
			HostID  string `json:"hostId"`
			OldPath string `json:"oldPath"`
			NewPath string `json:"newPath"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SFTPSvc.Rename(in.HostID, in.OldPath, in.NewPath)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SFTPService.Chmod":
		var in struct {
			HostID     string `json:"hostId"`
			RemotePath string `json:"remotePath"`
			ModeOctal  string `json:"modeOctal"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SFTPSvc.Chmod(in.HostID, in.RemotePath, in.ModeOctal)
		return wrapRes(res, err)

	// AgentService
	case "AgentService.ProbeMagpie":
		return deps.AgentSvc.ProbeMagpie(), http.StatusOK, nil
	case "AgentService.PreviewPromptSecrets":
		var in struct {
			Raw string `json:"raw"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		return deps.AgentSvc.PreviewPromptSecrets(in.Raw), http.StatusOK, nil
	case "AgentService.SyncModelsDev":
		return deps.AgentSvc.SyncModelsDev(), http.StatusOK, nil
	case "AgentService.ProbeProviderModels":
		var in agent.ProviderModelProbeInput
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		return deps.AgentSvc.ProbeProviderModels(in), http.StatusOK, nil
	case "AgentService.ListCatalogProviders":
		return deps.AgentSvc.ListCatalogProviders(), http.StatusOK, nil
	case "AgentService.ListCapabilities":
		return deps.AgentSvc.ListCapabilities(), http.StatusOK, nil
	case "AgentService.ListSessions":
		var in agent.SessionFilter
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.ListSessions(in)
		return wrapRes(res, err)
	case "AgentService.CreateSession":
		var in agent.CreateSessionInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.CreateSession(in)
		return wrapRes(res, err)
	case "AgentService.OpenOrResumeSetupSession":
		var in OpenSetupSessionInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.OpenOrResumeSetupSession(in)
		return wrapRes(res, err)
	case "AgentService.GetSession":
		var in struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.GetSession(in.SessionID)
		return wrapRes(res, err)
	case "AgentService.UpdateSession":
		var in agent.UpdateSessionInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.UpdateSession(in)
		return wrapRes(res, err)
	case "AgentService.RenameSession":
		var in struct {
			SessionID string `json:"sessionId"`
			Title     string `json:"title"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.RenameSession(in.SessionID, in.Title)
		return wrapRes(res, err)
	case "AgentService.DeleteSession":
		var in struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.AgentSvc.DeleteSession(in.SessionID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "AgentService.ForkSession":
		var in struct {
			SessionID string `json:"sessionId"`
			MessageID string `json:"messageId"`
			NewTitle  string `json:"newTitle"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.ForkSession(in.SessionID, in.MessageID, in.NewTitle)
		return wrapRes(res, err)
	case "AgentService.RewindSession":
		var in struct {
			SessionID     string `json:"sessionId"`
			FromMessageID string `json:"fromMessageId"`
			MessageID     string `json:"messageId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		fromMsgID := strings.TrimSpace(in.FromMessageID)
		if fromMsgID == "" {
			fromMsgID = strings.TrimSpace(in.MessageID)
		}
		res, err := deps.AgentSvc.RewindSession(in.SessionID, fromMsgID)
		return wrapRes(res, err)
	case "AgentService.CompactSession":
		var in struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.CompactSession(in.SessionID)
		return wrapRes(res, err)
	case "AgentService.ExportSession":
		var in struct {
			SessionID string `json:"sessionId"`
			Format    string `json:"format"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.ExportSession(in.SessionID, in.Format)
		return wrapRes(res, err)
	case "AgentService.MarkSessionRead":
		var in struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.AgentSvc.MarkSessionRead(in.SessionID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "AgentService.UnreadCronCount":
		return deps.AgentSvc.UnreadCronCount(), http.StatusOK, nil
	case "AgentService.ListPendingHITL":
		res, err := deps.AgentSvc.ListPendingHITL()
		return wrapRes(res, err)
	case "AgentService.ListPendingSecretPrompts":
		res, err := deps.AgentSvc.ListPendingSecretPrompts()
		return wrapRes(res, err)
	case "AgentService.ResolveSecretInput":
		var in struct {
			SessionID   string                           `json:"sessionId"`
			RequestID   string                           `json:"requestId"`
			Payload     *agent.ResolveSecretInputPayload `json:"payload"`
			Action      string                           `json:"action"`
			CredMode    string                           `json:"credMode"`
			Secret      string                           `json:"secret"`
			Passphrase  string                           `json:"passphrase"`
			ExistingRef string                           `json:"existingRef"`
			Label       string                           `json:"label"`
			HostDraft   *agent.SecretPromptHostDraft     `json:"hostDraft"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		var payload agent.ResolveSecretInputPayload
		if in.Payload != nil {
			payload = *in.Payload
		} else {
			payload = agent.ResolveSecretInputPayload{
				Action:      in.Action,
				CredMode:    in.CredMode,
				Secret:      in.Secret,
				Passphrase:  in.Passphrase,
				ExistingRef: in.ExistingRef,
				Label:       in.Label,
				HostDraft:   in.HostDraft,
			}
		}
		res, err := deps.AgentSvc.ResolveSecretInput(in.SessionID, in.RequestID, payload)
		in.Secret = ""
		in.Passphrase = ""
		if in.Payload != nil {
			in.Payload.Secret = ""
			in.Payload.Passphrase = ""
		}
		return wrapRes(res, err)
	case "AgentService.SendMessage":
		var in agent.SendMessageInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.SendMessage(in)
		return wrapRes(res, err)
	case "AgentService.StopRun":
		var in struct {
			RunID string `json:"runId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.AgentSvc.StopRun(in.RunID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "AgentService.ApproveHITL":
		var in struct {
			ApprovalID    string `json:"approvalId"`
			EditedCommand string `json:"editedCommand"`
			Mode          string `json:"mode"`
			FailPolicy    string `json:"failPolicy"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.ApproveHITL(in.ApprovalID, in.EditedCommand, in.Mode, in.FailPolicy)
		return wrapRes(res, err)
	case "AgentService.RejectHITL":
		var in struct {
			ApprovalID string `json:"approvalId"`
			Reason     string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.RejectHITL(in.ApprovalID, in.Reason)
		return wrapRes(res, err)
	case "AgentService.RetryMultiHost":
		var in struct {
			ApprovalID string `json:"approvalId"`
			HostID     string `json:"hostId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.RetryMultiHost(in.ApprovalID, in.HostID)
		return wrapRes(res, err)
	case "AgentService.ApproveHITLWithScope":
		var in struct {
			ApprovalID       string `json:"approvalId"`
			EditedCommand    string `json:"editedCommand"`
			GrantSessionHost bool   `json:"grantSessionHost"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.ApproveHITLWithScope(in.ApprovalID, in.EditedCommand, in.GrantSessionHost)
		return wrapRes(res, err)
	case "AgentService.ApproveHITLBatch":
		var in struct {
			ApprovalIDs      []string `json:"approvalIds"`
			GrantSessionHost bool     `json:"grantSessionHost"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.ApproveHITLBatch(in.ApprovalIDs, in.GrantSessionHost)
		return wrapRes(res, err)
	case "AgentService.RejectHITLBatch":
		var in struct {
			ApprovalIDs []string `json:"approvalIds"`
			Reason      string   `json:"reason"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.AgentSvc.RejectHITLBatch(in.ApprovalIDs, in.Reason)
		return wrapRes(res, err)

	// FlowService (Wave 29: Folder-as-Flow v2)
	case "FlowService.ListTemplates":
		return deps.FlowSvc.ListTemplates(), http.StatusOK, nil
	case "FlowService.CheckLocalPreflight":
		return deps.FlowSvc.CheckLocalPreflight(), http.StatusOK, nil
	case "FlowService.ListFlows":
		res, err := deps.FlowSvc.ListFlows()
		return wrapRes(res, err)
	case "FlowService.GetFlow":
		var in struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.GetFlow(in.Slug)
		return wrapRes(res, err)
	case "FlowService.CreateFlow":
		var in CreateFlowRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.CreateFlow(in)
		return wrapRes(res, err)
	case "FlowService.DeleteFlow":
		var in struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.FlowSvc.DeleteFlow(in.Slug)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "FlowService.ReadFlowFile":
		var in struct {
			Slug    string `json:"slug"`
			RelPath string `json:"relPath"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.ReadFlowFile(in.Slug, in.RelPath)
		return wrapRes(res, err)
	case "FlowService.WriteFlowFile":
		var in WriteFlowFileRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.WriteFlowFile(in)
		return wrapRes(res, err)
	case "FlowService.UndoLastAIChange":
		var in struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.UndoLastAIChange(in.Slug)
		return wrapRes(res, err)
	case "FlowService.OpenFlowDir":
		var in struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.OpenFlowDir(in.Slug)
		return wrapRes(res, err)
	case "FlowService.ImportFlowZip":
		var in ImportFlowZipRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.ImportFlowZip(in)
		return wrapRes(res, err)
	case "FlowService.ExportFlowZip":
		var in struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.ExportFlowZip(in.Slug)
		return wrapRes(res, err)
	case "FlowService.UpdateBinding":
		var in flow.FlowBinding
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.UpdateBinding(in)
		return wrapRes(res, err)
	case "FlowService.UpdateSchedule":
		var in flow.FlowSchedule
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.UpdateSchedule(in)
		return wrapRes(res, err)
	case "FlowService.DeleteSchedule":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.FlowSvc.DeleteSchedule(in.ID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "FlowService.GetTrustDiff":
		var in struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.GetTrustDiff(in.Slug)
		return wrapRes(res, err)
	case "FlowService.TrustFlow":
		var in struct {
			Slug           string `json:"slug"`
			ExpectedDigest string `json:"expectedDigest"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.TrustFlow(in.Slug, in.ExpectedDigest)
		return wrapRes(res, err)
	case "FlowService.SetFlowTrustMode":
		var in struct {
			Slug string `json:"slug"`
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.SetFlowTrustMode(in.Slug, in.Mode)
		return wrapRes(res, err)
	case "FlowService.RunFlow":
		var in RunFlowRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.RunFlow(in)
		return wrapRes(res, err)
	case "FlowService.ResolveFlowChoice":
		var in ResolveFlowChoiceRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.ResolveFlowChoice(in)
		return wrapRes(res, err)
	case "FlowService.ResumeCanary":
		var in struct {
			RunID   string `json:"runId"`
			Approve bool   `json:"approve"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.FlowSvc.ResumeCanary(in.RunID, in.Approve)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "FlowService.CancelRun":
		var in struct {
			RunID string `json:"runId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.FlowSvc.CancelRun(in.RunID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "FlowService.GetRunDetail":
		var in struct {
			RunID string `json:"runId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.GetRunDetail(in.RunID)
		return wrapRes(res, err)
	case "FlowService.ListHostRuns":
		var in struct {
			HostID string `json:"hostId"`
			Limit  int    `json:"limit"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.FlowSvc.ListHostRuns(in.HostID, in.Limit)
		return wrapRes(res, err)

	// SubscriptionService (Wave 20: Nodes & Subscriptions)
	case "SubscriptionService.ListSources":
		res, err := deps.SubscriptionSvc.ListSources()
		return wrapRes(res, err)
	case "SubscriptionService.SaveSource":
		var in subscription.SaveSourceInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.SaveSource(in)
		return wrapRes(res, err)
	case "SubscriptionService.DeleteSource":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SubscriptionSvc.DeleteSource(in.ID)
		return wrapRes(map[string]any{"deleted": true}, err)
	case "SubscriptionService.SyncSource":
		var in struct {
			SourceID string `json:"sourceId"`
			ID       string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		sid := strings.TrimSpace(in.SourceID)
		if sid == "" {
			sid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.SyncSource(sid)
		return wrapRes(res, err)
	case "SubscriptionService.ListNodes":
		var filter subscription.SubscriptionNodeFilter
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &filter); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.SubscriptionSvc.ListNodes(filter)
		return wrapRes(res, err)
	case "SubscriptionService.SaveNode":
		var in subscription.ProxyNode
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.SaveNode(in)
		return wrapRes(res, err)
	case "SubscriptionService.UpdateNodeTier":
		var in struct {
			NodeID        string `json:"nodeId"`
			ID            string `json:"id"`
			Tier          string `json:"tier"`
			ConfirmStrict bool   `json:"confirmStrict"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		nid := strings.TrimSpace(in.NodeID)
		if nid == "" {
			nid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.UpdateNodeTier(nid, in.Tier, in.ConfirmStrict)
		return wrapRes(res, err)
	case "SubscriptionService.SetHostPrimaryNode":
		var in struct {
			HostID string `json:"hostId"`
			NodeID string `json:"nodeId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.SetHostPrimaryNode(in.HostID, in.NodeID)
		return wrapRes(res, err)
	case "SubscriptionService.DeleteNode":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SubscriptionSvc.DeleteNode(in.ID)
		return wrapRes(map[string]any{"deleted": true}, err)
	case "SubscriptionService.ImportNodesFromText":
		var in subscription.ImportNodesInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.ImportNodesFromText(in)
		return wrapRes(res, err)
	case "SubscriptionService.ListRoutingProfiles":
		res, err := deps.SubscriptionSvc.ListRoutingProfiles()
		return wrapRes(res, err)
	case "SubscriptionService.SaveRoutingProfile":
		var in subscription.RoutingProfile
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.SaveRoutingProfile(in)
		return wrapRes(res, err)
	case "SubscriptionService.DeleteRoutingProfile":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SubscriptionSvc.DeleteRoutingProfile(in.ID)
		return wrapRes(map[string]any{"deleted": true}, err)
	case "SubscriptionService.ListSubscriptionProfiles":
		res, err := deps.SubscriptionSvc.ListSubscriptionProfiles()
		return wrapRes(res, err)
	case "SubscriptionService.SaveSubscriptionProfile":
		var in subscription.SubscriptionProfile
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.SaveSubscriptionProfile(in)
		return wrapRes(res, err)
	case "SubscriptionService.DeleteSubscriptionProfile":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SubscriptionSvc.DeleteSubscriptionProfile(in.ID)
		return wrapRes(map[string]any{"deleted": true}, err)
	case "SubscriptionService.PreviewCompile":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.PreviewCompile(pid)
		return wrapRes(res, err)
	case "SubscriptionService.PublishSubscription":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.PublishSubscription(pid)
		return wrapRes(res, err)
	case "SubscriptionService.InitPublishHost":
		var in struct {
			HostID        string `json:"hostId"`
			RemoteDir     string `json:"remoteDir"`
			PublicBaseURL string `json:"publicBaseUrl"`
			Confirmed     bool   `json:"confirmed"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		if strings.TrimSpace(in.RemoteDir) != "" || strings.TrimSpace(in.PublicBaseURL) != "" {
			res, err := deps.Subscription.InitPublishHost(context.Background(), strings.TrimSpace(in.HostID), in.RemoteDir, in.PublicBaseURL, in.Confirmed)
			return wrapRes(res, deps.scrubErr(err))
		}
		res, err := deps.SubscriptionSvc.InitPublishHost(in.HostID, in.Confirmed)
		return wrapRes(res, err)
	case "SubscriptionService.RotatePublishToken":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.RotatePublishToken(pid)
		return wrapRes(res, err)
	case "SubscriptionService.RevokeSubscription":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.RevokeSubscription(pid)
		return wrapRes(res, err)
	case "SubscriptionService.ExportLocalSubscription":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.ExportLocalSubscription(pid)
		return wrapRes(res, err)
	case "SubscriptionService.RevealPublishURL":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.RevealPublishURL(pid)
		return wrapRes(res, err)
	case "SubscriptionService.ListPublishLogs":
		var in struct {
			ProfileID string `json:"profileId"`
			Limit     int    `json:"limit"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.ListPublishLogs(in.ProfileID, in.Limit)
		return wrapRes(res, err)
	case "SubscriptionService.SimulateRoute":
		var in subscription.SimulateRouteInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SubscriptionSvc.SimulateRoute(in)
		return wrapRes(res, err)
	case "SubscriptionService.TestProfileConnectivity":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.SubscriptionSvc.TestProfileConnectivity(pid)
		return wrapRes(res, err)

	// ProbeService (Wave 21: Dual-Mode Probe Hub & Real-Time Telemetry)
	case "ProbeService.GetHubStatus":
		return deps.ProbeSvc.GetHubStatus(), http.StatusOK, nil
	case "ProbeService.GetAllTelemetry":
		return deps.ProbeSvc.GetAllTelemetry(), http.StatusOK, nil
	case "ProbeService.GetHostTelemetry":
		var in struct {
			HostID string `json:"hostId"`
			ID     string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		hid := strings.TrimSpace(in.HostID)
		if hid == "" {
			hid = strings.TrimSpace(in.ID)
		}
		return deps.ProbeSvc.GetHostTelemetry(hid), http.StatusOK, nil
	case "ProbeService.GetMonitorSnapshot":
		return deps.ProbeSvc.GetMonitorSnapshot(), http.StatusOK, nil
	case "ProbeService.RefreshMonitor":
		return deps.ProbeSvc.RefreshMonitor(), http.StatusOK, nil
	case "ProbeService.DeployHostHub":
		var in probe.DeployHostHubRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.DeployHostHub(in)
		return wrapRes(res, err)
	case "ProbeService.TestHubConnection":
		res, err := deps.ProbeSvc.TestHubConnection()
		return wrapRes(res, err)
	case "ProbeService.ReconnectHub":
		return deps.ProbeSvc.ReconnectHub(), http.StatusOK, nil
	case "ProbeService.RotateHubTokens":
		var in struct {
			Confirm bool `json:"confirm"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.RotateHubTokens(in.Confirm)
		return wrapRes(res, err)
	case "ProbeService.DeployProbeToHosts":
		var in probe.DeployProbeToHostsRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.DeployProbeToHosts(in)
		return wrapRes(res, err)
	case "ProbeService.GetCloudflareTokenTemplate":
		var in struct {
			IncludeCustomDomain bool `json:"includeCustomDomain"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		return deps.ProbeSvc.GetCloudflareTokenTemplate(in.IncludeCustomDomain), http.StatusOK, nil
	case "ProbeService.VerifyCloudflareToken":
		var in struct {
			APIToken string `json:"apiToken"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.VerifyCloudflareToken(in.APIToken)
		return wrapRes(res, err)
	case "ProbeService.DeployCFServerMonitor":
		var in probe.DeployCFServerMonitorRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.DeployCFServerMonitor(in)
		return wrapRes(res, err)
	case "ProbeService.ConnectCFServerMonitor":
		var in probe.ConnectCFServerMonitorRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.ConnectCFServerMonitor(in)
		return wrapRes(res, err)
	case "ProbeService.ClearDeployCFToken":
		res, err := deps.ProbeSvc.ClearDeployCFToken()
		return wrapRes(res, err)
	case "ProbeService.ListPanelServers":
		res, err := deps.ProbeSvc.ListPanelServers()
		return wrapRes(res, err)
	case "ProbeService.ListCFSMThemes":
		res, err := deps.ProbeSvc.ListCFSMThemes()
		return wrapRes(res, err)
	case "ProbeService.ApplyCFSMTheme":
		var in probe.ApplyCFSMThemeRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.ApplyCFSMTheme(in)
		return wrapRes(res, err)
	case "ProbeService.PreviewCFSMTheme":
		var in struct {
			ThemeURL string `json:"themeUrl"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.ProbeSvc.PreviewCFSMTheme(in.ThemeURL)
		return wrapRes(res, err)
	case "ProbeService.AdoptPanelServer":
		var in probe.AdoptPanelServerRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProbeSvc.AdoptPanelServer(in)
		return wrapRes(res, err)
	case "ProbeService.GetLocalPanelInfo":
		res, err := deps.ProbeSvc.GetLocalPanelInfo()
		return wrapRes(res, err)

	// UpdaterService
	case "UpdaterService.GetStatus":
		return deps.UpdaterSvc.GetStatus(), http.StatusOK, nil
	case "UpdaterService.CheckNow":
		res, err := deps.UpdaterSvc.CheckNow()
		if err != nil {
			if _, code, rpcErr := wrapRes(res, err); code < http.StatusInternalServerError {
				return nil, code, rpcErr
			}
			return nil, http.StatusUnprocessableEntity, &rpcError{Code: "updater_check_failed", Message: err.Error(), Details: res}
		}
		return res, http.StatusOK, nil
	case "UpdaterService.StartDownload":
		res, err := deps.UpdaterSvc.StartDownload()
		if err != nil {
			if _, code, rpcErr := wrapRes(res, err); code < http.StatusInternalServerError {
				return nil, code, rpcErr
			}
			return nil, http.StatusUnprocessableEntity, &rpcError{Code: "updater_download_failed", Message: err.Error(), Details: res}
		}
		return res, http.StatusOK, nil
	case "UpdaterService.CancelDownload":
		return deps.UpdaterSvc.CancelDownload(), http.StatusOK, nil
	case "UpdaterService.SkipVersion":
		var in struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.UpdaterSvc.SkipVersion(in.Version)
		return wrapRes(res, err)
	case "UpdaterService.SetInstallOnQuit":
		var in struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.UpdaterSvc.SetInstallOnQuit(in.Enabled)
		return wrapRes(res, err)
	case "UpdaterService.CheckRestartGuard":
		return deps.UpdaterSvc.CheckRestartGuard(), http.StatusOK, nil
	case "UpdaterService.PrepareInstall":
		var in struct {
			Choice string `json:"choice"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.UpdaterSvc.PrepareInstall(in.Choice)
		var gbe *GuardBlockedError
		if errors.As(err, &gbe) {
			return res, http.StatusConflict, &rpcError{Code: "guard_blocked", Message: gbe.Message, Details: gbe.Details}
		}
		if errors.Is(err, updater.ErrGuardBlocked) {
			return res, http.StatusConflict, &rpcError{Code: "guard_blocked", Message: err.Error(), Details: res}
		}
		if err != nil {
			if _, code, rpcErr := wrapRes(res, err); code < http.StatusInternalServerError {
				return nil, code, rpcErr
			}
			return nil, http.StatusUnprocessableEntity, &rpcError{Code: "updater_prepare_failed", Message: err.Error(), Details: res}
		}
		return res, http.StatusOK, nil
	case "UpdaterService.CancelWait":
		return deps.UpdaterSvc.CancelWait(), http.StatusOK, nil
	case "UpdaterService.CreateSnapshot":
		var in struct {
			Reason string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.UpdaterSvc.CreateSnapshot(in.Reason)
		if err != nil {
			if _, code, rpcErr := wrapRes(res, err); code < http.StatusInternalServerError {
				return nil, code, rpcErr
			}
			return nil, http.StatusUnprocessableEntity, &rpcError{Code: "updater_snapshot_failed", Message: err.Error(), Details: res}
		}
		return res, http.StatusOK, nil
	case "UpdaterService.ListSnapshots":
		res, err := deps.UpdaterSvc.ListSnapshots()
		return wrapRes(res, err)
	case "UpdaterService.RollbackSnapshot":
		var in struct {
			SnapshotID string `json:"snapshotId"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.UpdaterSvc.RollbackSnapshot(in.SnapshotID)
		if err != nil {
			if _, code, rpcErr := wrapRes(res, err); code < http.StatusInternalServerError {
				return nil, code, rpcErr
			}
			return nil, http.StatusUnprocessableEntity, &rpcError{Code: "updater_rollback_failed", Message: err.Error(), Details: res}
		}
		return res, http.StatusOK, nil

	// ProxyService (Local Proxy Client & Managed sing-box Kernel; settings-mutating RPCs handled in dispatchRPCWithRev)
	case "ProxyService.GetStatus":
		res, err := deps.ProxySvc.GetStatus()
		return wrapRes(res, err)
	case "ProxyService.GetGroups":
		res, err := deps.ProxySvc.GetGroups()
		return wrapRes(res, err)
	case "ProxyService.SelectGroupNode":
		var in struct {
			Group string `json:"group"`
			Node  string `json:"node"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.SelectGroupNode(in.Group, in.Node)
		return wrapRes(res, err)
	case "ProxyService.TestNodeDelay":
		var in struct {
			Node      string `json:"node"`
			TestURL   string `json:"testUrl"`
			TimeoutMs int    `json:"timeoutMs"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.TestNodeDelay(in.Node, in.TestURL, in.TimeoutMs)
		return wrapRes(res, err)
	case "ProxyService.TestGroupDelay":
		var in struct {
			Group     string `json:"group"`
			TestURL   string `json:"testUrl"`
			TimeoutMs int    `json:"timeoutMs"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.TestGroupDelay(in.Group, in.TestURL, in.TimeoutMs)
		return wrapRes(res, err)
	case "ProxyService.GetConnections":
		res, err := deps.ProxySvc.GetConnections()
		return wrapRes(res, err)
	case "ProxyService.CloseConnection":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.ProxySvc.CloseConnection(in.ID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "ProxyService.CloseAllConnections":
		err := deps.ProxySvc.CloseAllConnections()
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "ProxyService.GetRules":
		res, err := deps.ProxySvc.GetRules()
		return wrapRes(res, err)
	case "ProxyService.GetLogs":
		var in struct {
			Level string `json:"level"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.ProxySvc.GetLogs(in.Level)
		return wrapRes(res, err)
	case "ProxyService.ClearLogs":
		err := deps.ProxySvc.ClearLogs()
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "ProxyService.RunConnectivityChecks":
		var in struct {
			Targets []proxy.ConnectivityTarget `json:"targets"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.ProxySvc.RunConnectivityChecks(in.Targets)
		return wrapRes(res, err)
	case "ProxyService.RunSTUNTest":
		var in struct {
			Server string `json:"server"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.ProxySvc.RunSTUNTest(in.Server)
		return wrapRes(res, err)
	case "ProxyService.ListExternalProfiles":
		res, err := deps.ProxySvc.ListExternalProfiles()
		return wrapRes(res, err)
	case "ProxyService.ImportExternalProfile":
		var in ProxyImportExternalRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.ImportExternalProfile(in)
		return wrapRes(res, err)
	case "ProxyService.CreateManagedProfile":
		var in CreateManagedProfileRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.CreateManagedProfile(in)
		return wrapRes(res, err)
	case "ProxyService.UpdateManagedProfile":
		var in UpdateManagedProfileRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.UpdateManagedProfile(in)
		return wrapRes(res, err)
	case "ProxyService.RefreshRemoteProfile":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.RefreshRemoteProfile(in.ID)
		return wrapRes(res, err)
	case "ProxyService.RefreshBuiltinProfile":
		var in struct {
			ProfileID string `json:"profileId"`
			ID        string `json:"id"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		res, err := deps.ProxySvc.RefreshBuiltinProfile(pid)
		return wrapRes(res, err)
	case "ProxyService.UpdateBuiltinProfileSettings":
		var in struct {
			ProfileID                 string `json:"profileId"`
			ID                        string `json:"id"`
			AutoUpdate                bool   `json:"autoUpdate"`
			IntervalMinutes           int    `json:"intervalMinutes"`
			AutoUpdateIntervalMinutes int    `json:"autoUpdateIntervalMinutes"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		pid := strings.TrimSpace(in.ProfileID)
		if pid == "" {
			pid = strings.TrimSpace(in.ID)
		}
		interval := in.IntervalMinutes
		if interval == 0 {
			interval = in.AutoUpdateIntervalMinutes
		}
		res, err := deps.ProxySvc.UpdateBuiltinProfileSettings(pid, in.AutoUpdate, interval)
		return wrapRes(res, err)
	case "ProxyService.GetProfileContent":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.GetProfileContent(in.ID)
		return wrapRes(res, err)
	case "ProxyService.GetSettings":
		res, err := deps.ProxySvc.GetSettings()
		return wrapRes(res, err)
	case "ProxyService.DownloadKernel":
		var in struct {
			Version   string `json:"version"`
			MirrorURL string `json:"mirrorUrl"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.ProxySvc.DownloadKernel(in.Version, in.MirrorURL)
		return wrapRes(res, err)
	case "ProxyService.CancelKernelDownload":
		err := deps.ProxySvc.CancelKernelDownload()
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "ProxyService.ImportLocalKernel":
		var in struct {
			SrcPath string `json:"srcPath"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.ProxySvc.ImportLocalKernel(in.SrcPath)
		return wrapRes(res, err)
	case "ProxyService.ClearKernelCache":
		err := deps.ProxySvc.ClearKernelCache()
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "ProxyService.GetCoreServiceStatus":
		res, err := deps.ProxySvc.GetCoreServiceStatus()
		return wrapRes(res, err)
	case "ProxyService.InstallCoreService":
		res, err := deps.ProxySvc.InstallCoreService()
		return wrapRes(res, err)
	case "ProxyService.UninstallCoreService":
		res, err := deps.ProxySvc.UninstallCoreService()
		return wrapRes(res, err)
	case "ProxyService.RestartCoreService":
		res, err := deps.ProxySvc.RestartCoreService()
		return wrapRes(res, err)
	case "ProxyService.WarmupRuleSetCache":
		res, err := deps.ProxySvc.WarmupRuleSetCache()
		return wrapRes(res, err)
	case "ProxyService.PickLocalFile":
		var in struct {
			Title string `json:"title"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.ProxySvc.PickLocalFile(in.Title)
		return wrapRes(res, err)

	// --- SpeedtestService (Speedtest v2 & Real Route Trajectory) ---
	case "SpeedtestService.GetQueueState":
		return wrapRes(deps.SpeedtestSvc.GetQueueState(), nil)
	case "SpeedtestService.EnqueueSpeedtests":
		var in EnqueueSpeedtestsRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SpeedtestSvc.EnqueueSpeedtests(in)
		return wrapRes(res, err)
	case "SpeedtestService.RunSpeedtest":
		var in RunSpeedtestRequest
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SpeedtestSvc.RunSpeedtest(in)
		return wrapRes(res, err)
	case "SpeedtestService.CancelSpeedtest":
		var in struct {
			JobOrNodeID string `json:"jobOrNodeId"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.SpeedtestSvc.CancelSpeedtest(in.JobOrNodeID)
		return wrapRes(res, err)
	case "SpeedtestService.ListSpeedtestRuns":
		var in store.SpeedtestRunFilter
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.SpeedtestSvc.ListSpeedtestRuns(in)
		return wrapRes(res, err)
	case "SpeedtestService.GetSpeedtestAnalytics":
		var in struct {
			NodeID string `json:"nodeId"`
			HostID string `json:"hostId"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.SpeedtestSvc.GetSpeedtestAnalytics(in.NodeID, in.HostID)
		return wrapRes(res, err)
	case "SpeedtestService.ListSpeedtestSchedules":
		res, err := deps.SpeedtestSvc.ListSpeedtestSchedules()
		return wrapRes(res, err)
	case "SpeedtestService.SaveSpeedtestSchedule":
		var in SaveSpeedtestScheduleInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SpeedtestSvc.SaveSpeedtestSchedule(in)
		return wrapRes(res, err)
	case "SpeedtestService.ToggleSpeedtestSchedule":
		var in struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SpeedtestSvc.ToggleSpeedtestSchedule(in.ID, in.Enabled)
		return wrapRes(res, err)
	case "SpeedtestService.DeleteSpeedtestSchedule":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		err := deps.SpeedtestSvc.DeleteSpeedtestSchedule(in.ID)
		return wrapRes(map[string]bool{"ok": err == nil}, err)
	case "SpeedtestService.TriggerSpeedtestScheduleNow":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SpeedtestSvc.TriggerSpeedtestScheduleNow(in.ID)
		return wrapRes(res, err)
	case "SpeedtestService.ListRouteTargets":
		res, err := deps.SpeedtestSvc.ListRouteTargets()
		return wrapRes(res, err)
	case "SpeedtestService.RunRouteTrace":
		var in RunRouteTraceInput
		if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
			return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
		}
		res, err := deps.SpeedtestSvc.RunRouteTrace(in)
		return wrapRes(res, err)
	case "SpeedtestService.ListRouteTraceRuns":
		var in struct {
			TargetID string `json:"targetId"`
			HostID   string `json:"hostId"`
			Limit    int    `json:"limit"`
		}
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
				return nil, http.StatusBadRequest, &rpcError{Code: "bad_json", Message: err.Error()}
			}
		}
		res, err := deps.SpeedtestSvc.ListRouteTraceRuns(in.TargetID, in.HostID, in.Limit)
		return wrapRes(res, err)

	default:
		return nil, http.StatusNotFound, &rpcError{Code: "unknown_method", Message: "unknown rpc method: " + name}
	}
}

func wrapRes(deps *Deps, res any, err error) (any, int, *rpcError) {
	if err == nil {
		return res, http.StatusOK, nil
	}
	scrub := func(s string) string {
		if deps != nil && deps.Vault != nil {
			return deps.Vault.ScrubText(s)
		}
		return s
	}
	var ve *config.ValidationError
	if errors.As(err, &ve) {
		status := http.StatusBadRequest
		if ve.Code == "ssrf_blocked" {
			status = http.StatusForbidden
		}
		return nil, status, &rpcError{Code: ve.Code, Message: scrub(ve.Error()), Details: ve}
	}
	if errors.Is(err, proxy.ErrPortInUse) {
		return nil, http.StatusConflict, &rpcError{Code: "port_in_use", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxy.ErrAlreadyRunning) {
		return nil, http.StatusConflict, &rpcError{Code: "already_running", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxy.ErrKernelMissing) {
		return nil, http.StatusBadRequest, &rpcError{Code: "kernel_missing", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxy.ErrInvalidMode) {
		return nil, http.StatusBadRequest, &rpcError{Code: "invalid_mode", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxy.ErrInvalidProfilePath) {
		return nil, http.StatusBadRequest, &rpcError{Code: "invalid_profile_path", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxy.ErrTunPrivilegeRequired) {
		return nil, http.StatusForbidden, &rpcError{Code: "tun_privilege_required", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxyservice.ErrElevationCanceled) {
		return nil, http.StatusBadRequest, &rpcError{Code: "elevation_canceled", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxyservice.ErrServiceBinaryNotFound) {
		return nil, http.StatusNotFound, &rpcError{Code: "service_binary_not_found", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxyservice.ErrUnsupportedPlatform) {
		return nil, http.StatusBadRequest, &rpcError{Code: "unsupported_platform", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxy.ErrInvalidSTUNServer) {
		return nil, http.StatusBadRequest, &rpcError{Code: "invalid_request", Message: scrub(err.Error())}
	}
	if errors.Is(err, netsec.ErrSSRFBlocked) {
		return nil, http.StatusForbidden, &rpcError{Code: "ssrf_blocked", Message: scrub(err.Error())}
	}
	if errors.Is(err, proxy.ErrNotRunning) {
		return nil, http.StatusBadRequest, &rpcError{Code: "proxy_not_running", Message: scrub(err.Error())}
	}
	if errors.Is(err, store.ErrHITLAlreadyClaimed) || errors.Is(err, store.ErrSecretPromptAlreadyClaimed) {
		return nil, http.StatusConflict, &rpcError{Code: "already_claimed", Message: scrub(err.Error())}
	}
	if errors.Is(err, agent.ErrSessionBusy) {
		return nil, http.StatusConflict, &rpcError{Code: "session_busy", Message: scrub(err.Error())}
	}
	if errors.Is(err, ErrInvalidHost) || errors.Is(err, ErrInvalidInput) || errors.Is(err, ssh.ErrInvalidPath) || errors.Is(err, ssh.ErrInvalidInput) || errors.Is(err, agent.ErrInvalidInput) || errors.Is(err, agent.ErrInvalidProvider) ||
		errors.Is(err, vault.ErrInvalidRef) || errors.Is(err, vault.ErrInvalidSecret) || errors.Is(err, vault.ErrInvalidBackup) ||
		errors.Is(err, flow.ErrInvalidSlug) || errors.Is(err, flow.ErrPathEscape) || errors.Is(err, flow.ErrFlowInvalid) ||
		errors.Is(err, flow.ErrInvalidCron) || errors.Is(err, flow.ErrInvalidWhen) || errors.Is(err, flow.ErrBundleTooLarge) ||
		errors.Is(err, flow.ErrUndoEmpty) || errors.Is(err, flow.ErrBashNotFound) ||
		errors.Is(err, subscription.ErrInvalidInput) || errors.Is(err, subscription.ErrStrictTierForbidden) ||
		errors.Is(err, subscription.ErrStrictGuardBlocked) || errors.Is(err, subscription.ErrExitRelayGuard) ||
		errors.Is(err, subscription.ErrDetourCycle) ||
		errors.Is(err, subscription.ErrConfirmRequired) || errors.Is(err, subscription.ErrHostNotBound) ||
		errors.Is(err, subscription.ErrPublishVerifyFailed) ||
		errors.Is(err, probe.ErrInvalidProbeInput) || errors.Is(err, probe.ErrProbeHubDisabled) || errors.Is(err, probe.ErrManagedSingBoxMissing) ||
		errors.Is(err, updater.ErrInvalidManifest) || errors.Is(err, updater.ErrMissingSignature) ||
		errors.Is(err, updater.ErrDigestMismatch) || errors.Is(err, updater.ErrSignatureInvalid) ||
		errors.Is(err, updater.ErrInvalidProxyConfig) || errors.Is(err, updater.ErrNoStagedUpdate) {
		return nil, http.StatusBadRequest, &rpcError{Code: "invalid_request", Message: scrub(err.Error())}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, http.StatusRequestTimeout, &rpcError{Code: "request_timeout", Message: scrub(err.Error())}
	}
	if errors.Is(err, flow.ErrFlowExists) {
		return nil, http.StatusConflict, &rpcError{Code: "flow_exists", Message: scrub(err.Error())}
	}
	if errors.Is(err, updater.ErrGuardBlocked) || errors.Is(err, updater.ErrDownloadCanceled) {
		return nil, http.StatusConflict, &rpcError{Code: "updater_conflict", Message: scrub(err.Error())}
	}
	if errors.Is(err, ErrDuplicateHost) {
		return nil, http.StatusConflict, &rpcError{Code: "duplicate_host", Message: scrub(err.Error())}
	}
	if errors.Is(err, ssh.ErrConnectionLost) {
		return nil, http.StatusConflict, &rpcError{Code: "ssh_connection_lost", Message: scrub(err.Error())}
	}
	if errors.Is(err, ssh.ErrAuthFailed) || errors.Is(err, probe.ErrProbeHubAuth) {
		return nil, http.StatusUnauthorized, &rpcError{Code: "ssh_auth_failed", Message: scrub(err.Error())}
	}
	if errors.Is(err, ssh.ErrHostKeyMismatch) {
		return nil, http.StatusForbidden, &rpcError{Code: "host_key_mismatch", Message: scrub(err.Error())}
	}
	if errors.Is(err, os.ErrPermission) || errors.Is(err, agent.ErrCapabilityDisabled) || errors.Is(err, agent.ErrManualOnlySetting) ||
		errors.Is(err, agent.ErrSSRFBlocked) || errors.Is(err, netsec.ErrSSRFBlocked) ||
		errors.Is(err, agent.ErrCrossScopeVaultForbidden) || errors.Is(err, vault.ErrEphemeralScopeForbidden) ||
		errors.Is(err, agent.ErrHostNotAllowed) || errors.Is(err, agent.ErrConnectorDisabled) ||
		errors.Is(err, flow.ErrUntrustedFlow) || errors.Is(err, store.ErrBuiltinRoutingImmutable) {
		return nil, http.StatusForbidden, &rpcError{Code: "permission_denied", Message: scrub(err.Error())}
	}
	if errors.Is(err, config.ErrInvalidToken) {
		return nil, http.StatusBadRequest, &rpcError{Code: "invalid_token", Message: scrub(err.Error())}
	}
	if errors.Is(err, config.ErrNothingUndo) {
		return nil, http.StatusBadRequest, &rpcError{Code: "nothing_to_undo", Message: scrub(err.Error())}
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, vault.ErrCredentialNotFound) || errors.Is(err, config.ErrConnectorNotFound) || errors.Is(err, config.ErrSnippetNotFound) || errors.Is(err, store.ErrHostNotFound) || errors.Is(err, store.ErrSessionNotFound) || errors.Is(err, store.ErrMessageNotFound) || errors.Is(err, store.ErrSecretPromptNotFound) || errors.Is(err, ssh.ErrSessionNotFound) ||
		errors.Is(err, agent.ErrSessionNotFound) || errors.Is(err, agent.ErrMessageNotFound) || errors.Is(err, agent.ErrApprovalNotFound) || errors.Is(err, agent.ErrSecretPromptNotFound) || errors.Is(err, agent.ErrRunNotFound) ||
		errors.Is(err, flow.ErrFlowNotFound) || errors.Is(err, flow.ErrRunNotFound) || errors.Is(err, store.ErrFlowBindingNotFound) || errors.Is(err, store.ErrFlowScheduleNotFound) || errors.Is(err, store.ErrFlowTrustNotFound) || errors.Is(err, store.ErrFlowRunNotFound) || errors.Is(err, store.ErrFlowRunStepNotFound) ||
		errors.Is(err, store.ErrWorkflowNotFound) || errors.Is(err, store.ErrWorkflowRunNotFound) || errors.Is(err, store.ErrWorkflowCheckpointNotFound) ||
		errors.Is(err, store.ErrSubscriptionSourceNotFound) || errors.Is(err, store.ErrProxyNodeNotFound) || errors.Is(err, store.ErrRoutingProfileNotFound) || errors.Is(err, store.ErrSubscriptionProfileNotFound) ||
		errors.Is(err, store.ErrSpeedtestRunNotFound) || errors.Is(err, store.ErrRouteTraceRunNotFound) ||
		errors.Is(err, updater.ErrSnapshotNotFound) {
		return nil, http.StatusNotFound, &rpcError{Code: "not_found", Message: scrub(err.Error())}
	}
	return nil, http.StatusInternalServerError, &rpcError{Code: "internal_error", Message: scrub(err.Error())}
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

func withStrictCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			if !isAllowedBridgeOrigin(origin, r.Host) {
				writeRPCError(w, http.StatusForbidden, "forbidden_origin", "origin not allowed", nil)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Access-Control-Expose-Headers", "X-RouteHelm-Settings-Rev")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
