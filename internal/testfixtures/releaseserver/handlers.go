package releaseserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const proxyHeader = "X-RouteHelm-Proxy"

var supportedPlatforms = []string{
	"windows/amd64",
	"windows/arm64",
	"linux/amd64",
	"linux/arm64",
	"darwin/amd64",
	"darwin/arm64",
}

func (s *Server) releaseHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path

		// Test control endpoints
		if strings.HasPrefix(path, "/_test/") || strings.HasPrefix(path, "/__test__/") {
			s.handleControl(w, r)
			return
		}

		viaProxy := r.Header.Get(proxyHeader) == "1"
		mode := s.Mode()

		if mode == ModeNetworkTimeout {
			<-r.Context().Done()
			s.recordRequest(r, path, viaProxy, http.StatusRequestTimeout)
			return
		}
		if mode == ModeHTTP503 {
			s.recordRequest(r, path, viaProxy, http.StatusServiceUnavailable)
			http.Error(w, "service unavailable (simulated 503)", http.StatusServiceUnavailable)
			return
		}

		isMirror := false
		relPath := path
		if strings.HasPrefix(path, "/mirror/releases/") {
			isMirror = true
			relPath = strings.TrimPrefix(path, "/mirror")
		} else if strings.HasPrefix(path, "/mirror/") {
			isMirror = true
			relPath = "/releases/" + strings.TrimPrefix(path, "/mirror/")
		}

		switch {
		case strings.HasPrefix(relPath, "/releases/") && strings.HasSuffix(relPath, "/manifest.json"):
			channel := strings.TrimSuffix(strings.TrimPrefix(relPath, "/releases/"), "/manifest.json")
			s.handleManifest(w, r, path, channel, isMirror, viaProxy, mode)
		case strings.HasPrefix(relPath, "/releases/changelog/"):
			version := strings.TrimSuffix(strings.TrimPrefix(relPath, "/releases/changelog/"), ".txt")
			s.handleChangelog(w, r, path, version, viaProxy)
		case strings.HasPrefix(relPath, "/releases/assets/"):
			s.handleAsset(w, r, path, strings.TrimPrefix(relPath, "/releases/assets/"), viaProxy, mode)
		default:
			s.recordRequest(r, path, viaProxy, http.StatusNotFound)
			http.NotFound(w, r)
		}
	})
}

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	norm := strings.Replace(r.URL.Path, "/__test__/", "/_test/", 1)
	switch {
	case norm == "/_test/pubkey" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]string{
			"hex":    s.PubKeyHex(),
			"base64": s.PubKeyBase64(),
		})
	case norm == "/_test/mode" && r.Method == http.MethodPost:
		var in struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.SetMode(in.Mode)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": s.Mode()})
	case norm == "/_test/version" && r.Method == http.MethodPost:
		var in struct {
			Channel string `json:"channel"`
			Version string `json:"version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if in.Channel == "" {
			in.Channel = "stable"
		}
		s.SetChannelVersion(in.Channel, in.Version)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": in.Channel, "version": in.Version})
	case norm == "/_test/requests" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.Requests())
	case norm == "/_test/requests" && r.Method == http.MethodDelete:
		s.ClearRequests()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request, origPath, channel string, isMirror, viaProxy bool, mode string) {
	if channel != "stable" && channel != "beta" {
		s.recordRequest(r, origPath, viaProxy, http.StatusNotFound)
		http.NotFound(w, r)
		return
	}
	if mode == ModeMalformedManifest {
		s.recordRequest(r, origPath, viaProxy, http.StatusOK)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"version": "v2.1.0", "broken": `))
		return
	}

	version := s.ChannelVersion(channel)
	if mode == ModeDowngradeVersion {
		version = "v0.9.0"
	}

	base := s.ReleasesURL()
	if isMirror {
		base = s.MirrorURL() + "/releases"
	}

	assets := make(map[string]ManifestAsset, len(supportedPlatforms))
	for _, plat := range supportedPlatforms {
		parts := strings.SplitN(plat, "/", 2)
		osName, arch := parts[0], parts[1]
		ext := ""
		if osName == "windows" {
			ext = ".exe"
		}
		cached := s.getOrBuildAsset(channel, version, plat)
		sigHex := cached.sig
		if mode == ModeMissingSig {
			sigHex = ""
		} else if mode == ModeTamperedEd25519Sig && len(sigHex) >= 4 {
			if sigHex[0] == '0' {
				sigHex = "f" + sigHex[1:]
			} else {
				sigHex = "0" + sigHex[1:]
			}
		}
		fileName := fmt.Sprintf("routehelm-%s-%s%s", osName, arch, ext)
		assets[plat] = ManifestAsset{
			URL:        fmt.Sprintf("%s/assets/%s/%s/%s", base, channel, version, fileName),
			Size:       int64(len(cached.data)),
			SHA256:     cached.sha256,
			Ed25519Sig: sigHex,
		}
	}

	m := Manifest{
		Version:     version,
		Channel:     channel,
		PublishedAt: "2026-11-28T00:00:00Z",
		Changelog: fmt.Sprintf(
			"RouteHelm %s (%s)\n- Resumable updater with Ed25519 + SHA-256 verification\n- Anti-kill guard for SSH, SFTP, Workflow & pending HITL",
			version, channel,
		),
		Assets: assets,
	}
	s.recordRequest(r, origPath, viaProxy, http.StatusOK)
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleChangelog(w http.ResponseWriter, r *http.Request, origPath, version string, viaProxy bool) {
	s.recordRequest(r, origPath, viaProxy, http.StatusOK)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, "Release %s\n- Signed Ed25519 + SHA-256 package\n- Pre-upgrade backup snapshot support\n", version)
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request, origPath, rest string, viaProxy bool, mode string) {
	// rest is <channel>/<version>/<file> or <channel>/<file>
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		s.recordRequest(r, origPath, viaProxy, http.StatusNotFound)
		http.NotFound(w, r)
		return
	}
	channel := parts[0]
	var version, fileName string
	if len(parts) >= 3 {
		version = parts[1]
		fileName = parts[2]
	} else {
		version = s.ChannelVersion(channel)
		fileName = parts[1]
	}
	plat := platformFromFilename(fileName)
	if plat == "" {
		s.recordRequest(r, origPath, viaProxy, http.StatusNotFound)
		http.NotFound(w, r)
		return
	}

	cached := s.getOrBuildAsset(channel, version, plat)
	data := cached.data
	sumHex := cached.sha256
	if mode == ModeTamperedSHA256 && len(data) > 16 {
		tampered := make([]byte, len(data))
		copy(tampered, data)
		tampered[len(tampered)-1] ^= 0xFF
		data = tampered
	}

	total := int64(len(data))
	rangeHdr := strings.TrimSpace(r.Header.Get("Range"))

	if mode == ModeMidStreamAbort && rangeHdr == "" && s.midStreamCount.Add(1) == 1 {
		s.recordRequest(r, origPath, viaProxy, http.StatusOK)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("ETag", `"`+sumHex+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
		w.WriteHeader(http.StatusOK)
		half := total / 2
		_, _ = w.Write(data[:half])
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil && conn != nil {
				_ = conn.Close()
			}
		}
		return
	}

	start := int64(0)
	end := total - 1
	status := http.StatusOK
	if rangeHdr != "" {
		parsedStart, parsedEnd, ok := parseByteRange(rangeHdr, total)
		if !ok {
			s.recordRequest(r, origPath, viaProxy, http.StatusRequestedRangeNotSatisfiable)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		start = parsedStart
		end = parsedEnd
		status = http.StatusPartialContent
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	}

	slice := data[start : end+1]
	s.recordRequest(r, origPath, viaProxy, status)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", `"`+sumHex+`"`)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(int64(len(slice)), 10))
	w.WriteHeader(status)

	throttle := s.Throttle()
	if throttle <= 0 {
		_, _ = w.Write(slice)
		return
	}
	const chunkSize = 16 * 1024
	for offset := 0; offset < len(slice); offset += chunkSize {
		select {
		case <-r.Context().Done():
			return
		default:
		}
		hi := offset + chunkSize
		if hi > len(slice) {
			hi = len(slice)
		}
		if _, err := w.Write(slice[offset:hi]); err != nil {
			return
		}
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		timer := time.NewTimer(throttle)
		select {
		case <-r.Context().Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func platformFromFilename(name string) string {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(name, "routehelm-"), ".exe")
	parts := strings.SplitN(trimmed, "-", 2)
	if len(parts) != 2 {
		return ""
	}
	plat := parts[0] + "/" + parts[1]
	for _, p := range supportedPlatforms {
		if p == plat {
			return plat
		}
	}
	return ""
}

func parseByteRange(hdr string, total int64) (int64, int64, bool) {
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if idx := strings.Index(spec, ","); idx >= 0 {
		spec = spec[:idx]
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= total {
		return 0, 0, false
	}
	end := total - 1
	if parts[1] != "" {
		parsedEnd, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || parsedEnd < start {
			return 0, 0, false
		}
		if parsedEnd < end {
			end = parsedEnd
		}
	}
	return start, end, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
