package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/releaseserver"
	"routehelm/internal/testfixtures/sshserver"
)

func findRepoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	cur := wd
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			if _, err2 := os.Stat(filepath.Join(cur, "cmd", "routehelm")); err2 == nil {
				return cur
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	t.Fatalf("could not find routehelm repo root from %s", wd)
	return ""
}

var (
	e2eBuiltBinOnce sync.Once
	e2eBuiltBinPath string
	e2eBuiltBinDir  string
	e2eBuiltBinErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if e2eBuiltBinDir != "" {
		_ = os.RemoveAll(e2eBuiltBinDir)
	}
	os.Exit(code)
}

func resolveRouteHelmBinary(t *testing.T, repoRoot string) string {
	t.Helper()
	if envBin := strings.TrimSpace(os.Getenv("ROUTEHELM_E2E_BIN")); envBin != "" {
		if _, err := os.Stat(envBin); err == nil {
			return envBin
		}
	}
	e2eBuiltBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "routehelm-e2e-bin-*")
		if err != nil {
			e2eBuiltBinErr = err
			return
		}
		e2eBuiltBinDir = dir
		tmpBin := filepath.Join(dir, "routehelm-e2e.exe")
		cmd := exec.Command("go", "build", "-o", tmpBin, "./cmd/routehelm")
		cmd.Dir = repoRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			e2eBuiltBinErr = &binBuildErr{err: err, out: string(out)}
			return
		}
		e2eBuiltBinPath = tmpBin
	})
	if e2eBuiltBinErr != nil {
		t.Fatalf("go build ./cmd/routehelm: %v", e2eBuiltBinErr)
	}
	return e2eBuiltBinPath
}

type binBuildErr struct {
	err error
	out string
}

func (e *binBuildErr) Error() string {
	return e.err.Error() + "\n" + e.out
}

type rigOptions struct {
	PreSeedLocales      map[string]string
	PreSeedSettingsJSON string
	EnvOverrides        map[string]string
	WithoutProbeHTTP    bool
	MagpieStopped       bool
}

type e2eRig struct {
	t           *testing.T
	repoRoot    string
	binPath     string
	tmpProfile  string
	homeDir     string
	appURL      string
	bridgeToken string

	sshSrv     *sshserver.Server
	probeTS    *httptest.Server
	agentSrv   *agenthttp.Server
	releaseSrv *releaseserver.Server

	envMap map[string]string
	cmd    *exec.Cmd
	cancel context.CancelFunc
	done   chan struct{}
}

func startRig(t *testing.T, opts rigOptions) *e2eRig {
	t.Helper()
	repoRoot := findRepoRoot(t)
	binPath := resolveRouteHelmBinary(t, repoRoot)

	sshSrv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = sshSrv.Close() })

	probeTS := httptest.NewServer(sshSrv.ProbeHTTPHandler())
	t.Cleanup(probeTS.Close)

	agentSrv, err := agenthttp.NewServer()
	if err != nil {
		t.Fatalf("agenthttp.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = agentSrv.Close() })
	if opts.MagpieStopped {
		_ = agentSrv.SetMagpieRunning(false)
	}

	releaseSrv, err := releaseserver.NewServer()
	if err != nil {
		t.Fatalf("releaseserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = releaseSrv.Close() })

	tmpProfile := t.TempDir()
	homeDir := filepath.Join(tmpProfile, ".routehelm")
	localesDir := filepath.Join(homeDir, "locales")
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		t.Fatalf("mkdir locales: %v", err)
	}
	for _, sub := range []string{
		filepath.Join(tmpProfile, "AppData", "Roaming"),
		filepath.Join(tmpProfile, "AppData", "Local"),
	} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatalf("mkdir appdata: %v", err)
		}
	}

	for name, content := range opts.PreSeedLocales {
		if !strings.HasSuffix(name, ".json") {
			name += ".json"
		}
		if err := os.WriteFile(filepath.Join(localesDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write preseed locale %s: %v", name, err)
		}
	}
	if strings.TrimSpace(opts.PreSeedSettingsJSON) != "" {
		if err := os.WriteFile(filepath.Join(homeDir, "settings.json"), []byte(opts.PreSeedSettingsJSON), 0o644); err != nil {
			t.Fatalf("write preseed settings: %v", err)
		}
	}

	dataDir := filepath.Join(repoRoot, "data")
	envMap := map[string]string{
		"USERPROFILE":               tmpProfile,
		"HOME":                      tmpProfile,
		"APPDATA":                   filepath.Join(tmpProfile, "AppData", "Roaming"),
		"LOCALAPPDATA":              filepath.Join(tmpProfile, "AppData", "Local"),
		"ROUTEHELM_HOME":            homeDir,
		"ROUTEHELM_HEADLESS":        "1",
		"ROUTEHELM_LISTEN":          "127.0.0.1:0",
		"ROUTEHELM_LEGACY_DATA_DIR": dataDir,
		"ROUTEHELM_SKILLS_DIR":      filepath.Join(dataDir, "skills"),
		"ROUTEHELM_MAGPIE_URL":      agentSrv.MagpieURL(),
		"ROUTEHELM_MODELSDEV_URL":   agentSrv.ModelsDevURL(),
		"ROUTEHELM_UPDATER_URL":     releaseSrv.ReleasesURL(),
		"ROUTEHELM_UPDATER_PUBKEY":  releaseSrv.PubKeyHex(),
	}
	if !opts.WithoutProbeHTTP {
		envMap["ROUTEHELM_SCAMALYTICS_URL"] = probeTS.URL + "/ip/{ip}"
		envMap["ROUTEHELM_SPEEDTEST_URL"] = probeTS.URL + "/speedtest/stream?mb=8"
	}
	for _, k := range []string{"SystemRoot", "WINDIR", "PATH", "TEMP", "TMP", "PATHEXT", "COMSPEC", "OS", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE"} {
		if v, ok := os.LookupEnv(k); ok {
			envMap[k] = v
		}
	}
	for k, v := range opts.EnvOverrides {
		if v == "__UNSET__" {
			delete(envMap, k)
		} else {
			envMap[k] = v
		}
	}

	rig := &e2eRig{
		t:          t,
		repoRoot:   repoRoot,
		binPath:    binPath,
		tmpProfile: tmpProfile,
		homeDir:    homeDir,
		sshSrv:     sshSrv,
		probeTS:    probeTS,
		agentSrv:   agentSrv,
		releaseSrv: releaseSrv,
		envMap:     envMap,
	}
	rig.launch()
	t.Cleanup(rig.stop)
	return rig
}

func (r *e2eRig) launch() {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	listen := r.envMap["ROUTEHELM_LISTEN"]
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	cmd := exec.CommandContext(ctx, r.binPath, "--headless", "--listen", listen, "--home-dir", r.homeDir)
	cmd.Dir = r.repoRoot
	envSlice := make([]string, 0, len(r.envMap))
	for k, v := range r.envMap {
		envSlice = append(envSlice, k+"="+v)
	}
	cmd.Env = envSlice

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		r.t.Fatalf("StdoutPipe: %v", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		r.t.Fatalf("StderrPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		r.t.Fatalf("start routehelm: %v", err)
	}

	done := make(chan struct{})
	urlCh := make(chan string, 1)
	var stderrBuf strings.Builder
	var stderrMu sync.Mutex

	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Text()
			const prefix = "RouteHelm headless HTTP bridge listening on "
			if idx := strings.Index(line, prefix); idx >= 0 {
				urlStr := strings.TrimSpace(line[idx+len(prefix):])
				select {
				case urlCh <- urlStr:
				default:
				}
			}
		}
	}()
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			stderrMu.Lock()
			if stderrBuf.Len() < 16384 {
				stderrBuf.WriteString(sc.Text())
				stderrBuf.WriteByte('\n')
			}
			stderrMu.Unlock()
		}
	}()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	var appURL string
	select {
	case appURL = <-urlCh:
	case <-done:
		cancel()
		stderrMu.Lock()
		se := stderrBuf.String()
		stderrMu.Unlock()
		r.t.Fatalf("routehelm exited before listening: %s", se)
	case <-time.After(15 * time.Second):
		cancel()
		<-done
		r.t.Fatalf("timed out waiting for headless listen banner")
	}

	hc := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	healthy := false
	for time.Now().Before(deadline) {
		resp, err := hc.Get(appURL + "/api/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				healthy = true
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !healthy {
		cancel()
		<-done
		r.t.Fatalf("routehelm health endpoint unreachable at %s", appURL)
	}

	var bridgeToken string
	if idxResp, err := hc.Get(appURL + "/"); err == nil {
		idxBody, _ := io.ReadAll(io.LimitReader(idxResp.Body, 512*1024))
		_ = idxResp.Body.Close()
		reTok := regexp.MustCompile(`<meta\s+name="rh-bridge-token"\s+content="([^"]+)"`)
		if m := reTok.FindSubmatch(idxBody); len(m) == 2 {
			bridgeToken = string(m[1])
		}
	}
	if bridgeToken == "" {
		cancel()
		<-done
		r.t.Fatalf("failed to extract rh-bridge-token meta tag from %s/", appURL)
	}

	r.appURL = appURL
	r.bridgeToken = bridgeToken
	r.cmd = cmd
	r.cancel = cancel
	r.done = done
}

func (r *e2eRig) stop() {
	if r.cancel != nil {
		r.cancel()
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	if r.done != nil {
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
		}
	}
	r.cancel = nil
	r.cmd = nil
	r.done = nil
}

func (r *e2eRig) restart(envOverrides map[string]string) {
	r.t.Helper()
	r.stop()
	for k, v := range envOverrides {
		if v == "__UNSET__" {
			delete(r.envMap, k)
		} else {
			r.envMap[k] = v
		}
	}
	r.launch()
}

type rpcErrorBody struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

func (r *e2eRig) rpcRaw(method string, payload any) (int, json.RawMessage, *rpcErrorBody, []byte) {
	r.t.Helper()
	if payload == nil {
		payload = map[string]any{}
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		r.t.Fatalf("marshal %s req: %v", method, err)
	}
	req, err := http.NewRequest(http.MethodPost, r.appURL+"/api/rpc/"+method, bytes.NewReader(bodyBytes))
	if err != nil {
		r.t.Fatalf("new req %s: %v", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if r.bridgeToken != "" {
		req.Header.Set("Authorization", "Bearer "+r.bridgeToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatalf("POST /api/rpc/%s: %v", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		r.t.Fatalf("read %s resp: %v", method, err)
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcErrorBody   `json:"error"`
	}
	_ = json.Unmarshal(raw, &env)
	return resp.StatusCode, env.Result, env.Error, raw
}

func (r *e2eRig) rpc(method string, payload any, out any) {
	r.t.Helper()
	status, res, rpcErr, raw := r.rpcRaw(method, payload)
	if status != http.StatusOK || rpcErr != nil {
		r.t.Fatalf("RPC %s failed: status=%d err=%+v raw=%s", method, status, rpcErr, string(raw))
	}
	if out != nil && len(res) > 0 {
		if err := json.Unmarshal(res, out); err != nil {
			r.t.Fatalf("unmarshal %s result: %v (raw=%s)", method, err, string(res))
		}
	}
}

func (r *e2eRig) patchSettingsApproved(caller string, ops []map[string]any) {
	r.t.Helper()
	var res struct {
		Applied  bool `json:"applied"`
		HITLCard *struct {
			Token string `json:"token"`
		} `json:"hitlCard"`
	}
	r.rpc("SettingsService.Patch", map[string]any{
		"caller": caller,
		"ops":    ops,
	}, &res)
	if !res.Applied {
		if res.HITLCard == nil || res.HITLCard.Token == "" {
			r.t.Fatalf("SettingsService.Patch did not apply and returned no HITL token")
		}
		r.rpc("SettingsService.ApprovePatch", map[string]string{
			"token": res.HITLCard.Token,
		}, nil)
	}
}

func (r *e2eRig) addDefaultHost(hostID string, authMode string, skipProbe bool) string {
	r.t.Helper()
	var prof sshserver.Profile
	found := false
	for _, p := range sshserver.DefaultProfiles() {
		if p.HostID == hostID {
			prof = p
			found = true
			break
		}
	}
	if !found {
		r.t.Fatalf("unknown default profile %s", hostID)
	}
	secret := sshserver.DefaultTestPassword
	authKind := "ssh_password"
	switch authMode {
	case "ed25519":
		secret = r.sshSrv.ClientEd25519PrivateKeyPEM()
		authKind = "ssh_private_key"
	case "rsa":
		secret = r.sshSrv.ClientRSAPrivateKeyPEM()
		authKind = "ssh_private_key"
	}
	netMode := "public_ip"
	if prof.NATPortRange != "" {
		netMode = "nat"
	}
	var res struct {
		Host struct {
			ID      string `json:"id"`
			CredRef string `json:"credRef"`
		} `json:"host"`
		ProbeError string `json:"probeError"`
	}
	r.rpc("HostService.AddHost", map[string]any{
		"id":          prof.HostID,
		"name":        prof.Name,
		"host":        "127.0.0.1",
		"port":        r.sshSrv.Port(prof.HostID),
		"username":    prof.Username,
		"authKind":    authKind,
		"secret":      secret,
		"role":        prof.Role,
		"tags":        prof.Tags,
		"monthlyBwGb": prof.MonthlyBwGB,
		"networkMode": netMode,
		"portRange":   prof.NATPortRange,
		"skipProbe":   skipProbe,
	}, &res)
	return res.Host.CredRef
}

type sseEvent struct {
	Name string
	Data string
}

type sseCollector struct {
	mu     sync.Mutex
	events []sseEvent
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *e2eRig) openSSE() *sseCollector {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.appURL+"/api/events", nil)
	if err != nil {
		cancel()
		r.t.Fatalf("sse request: %v", err)
	}
	if r.bridgeToken != "" {
		req.Header.Set("Authorization", "Bearer "+r.bridgeToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		r.t.Fatalf("GET /api/events: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		r.t.Fatalf("/api/events status=%d", resp.StatusCode)
	}
	c := &sseCollector{
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go func() {
		defer close(c.done)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		var curName, curData string
		for sc.Scan() {
			line := sc.Text()
			if line == "" {
				if curName != "" {
					c.mu.Lock()
					c.events = append(c.events, sseEvent{Name: curName, Data: curData})
					c.mu.Unlock()
					curName = ""
					curData = ""
				}
				continue
			}
			if strings.HasPrefix(line, "event:") {
				curName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				curData = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
	}()
	r.t.Cleanup(func() {
		cancel()
		<-c.done
	})
	c.waitFor("ready", nil, 5*time.Second)
	return c
}

func (c *sseCollector) snapshot() []sseEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]sseEvent(nil), c.events...)
}

func (c *sseCollector) waitFor(name string, pred func(data string) bool, timeout time.Duration) (sseEvent, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, ev := range c.snapshot() {
			if ev.Name == name && (pred == nil || pred(ev.Data)) {
				return ev, true
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return sseEvent{}, false
}

type sshWSClient struct {
	t      *testing.T
	conn   *websocket.Conn
	cancel context.CancelFunc
	mu     sync.Mutex
	buf    strings.Builder
	chunks []map[string]any
	done   chan struct{}
}

func (r *e2eRig) openSSHWS(sessionID string) *sshWSClient {
	r.t.Helper()
	wsURL := strings.Replace(r.appURL, "http://", "ws://", 1) + "/api/ws/ssh/" + sessionID + "?scrollback=1&token=" + r.bridgeToken
	ctx, cancel := context.WithCancel(context.Background())
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		cancel()
		r.t.Fatalf("ws dial %s: %v", wsURL, err)
	}
	wc := &sshWSClient{
		t:      r.t,
		conn:   conn,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go func() {
		defer close(wc.done)
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var chunk map[string]any
			if json.Unmarshal(raw, &chunk) == nil {
				wc.mu.Lock()
				wc.chunks = append(wc.chunks, chunk)
				if d, ok := chunk["data"].(string); ok {
					wc.buf.WriteString(d)
				}
				wc.mu.Unlock()
			}
		}
	}()
	r.t.Cleanup(wc.close)
	return wc
}

func (w *sshWSClient) close() {
	w.cancel()
	_ = w.conn.CloseNow()
	<-w.done
}

func (w *sshWSClient) sendInput(data string) {
	w.t.Helper()
	b, _ := json.Marshal(map[string]any{"type": "input", "data": data})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := w.conn.Write(ctx, websocket.MessageText, b); err != nil {
		w.t.Fatalf("ws sendInput: %v", err)
	}
}

func (w *sshWSClient) resize(cols, rows int) {
	w.t.Helper()
	b, _ := json.Marshal(map[string]any{"type": "resize", "cols": cols, "rows": rows})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := w.conn.Write(ctx, websocket.MessageText, b); err != nil {
		w.t.Fatalf("ws resize: %v", err)
	}
}

func (w *sshWSClient) output() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func (w *sshWSClient) waitOutput(substr string, timeout time.Duration) string {
	w.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out := w.output()
		if strings.Contains(out, substr) {
			return out
		}
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting for WS PTY output %q; got:\n%s", substr, w.output())
	return ""
}

func (w *sshWSClient) waitState(wantState string, timeout time.Duration) {
	w.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		for _, c := range w.chunks {
			if c["type"] == "state" && c["state"] == wantState {
				w.mu.Unlock()
				return
			}
		}
		w.mu.Unlock()
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("timed out waiting for WS PTY state=%q", wantState)
}

type fileSnap struct {
	sha256 string
	size   int64
	mtime  int64
}

func snapshotDataDir(t *testing.T, dataRoot string) map[string]fileSnap {
	t.Helper()
	snaps := make(map[string]fileSnap)
	err := filepath.WalkDir(dataRoot, func(p string, ent os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ent.IsDir() {
			return nil
		}
		info, err := ent.Info()
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		_ = f.Close()
		if copyErr != nil {
			return copyErr
		}
		rel, _ := filepath.Rel(dataRoot, p)
		snaps[filepath.ToSlash(rel)] = fileSnap{
			sha256: hex.EncodeToString(h.Sum(nil)),
			size:   info.Size(),
			mtime:  info.ModTime().UnixNano(),
		}
		return nil
	})
	if err != nil {
		t.Fatalf("snapshotDataDir %s: %v", dataRoot, err)
	}
	return snaps
}

func assertDataDirUnchanged(t *testing.T, before map[string]fileSnap, dataRoot string) {
	t.Helper()
	after := snapshotDataDir(t, dataRoot)
	if len(before) != len(after) {
		t.Fatalf("data/ file count changed: before=%d after=%d", len(before), len(after))
	}
	for k, b := range before {
		a, ok := after[k]
		if !ok {
			t.Fatalf("data/ file removed: %s", k)
		}
		if b.sha256 != a.sha256 || b.size != a.size || b.mtime != a.mtime {
			t.Fatalf("data/ file mutated: %s before=%+v after=%+v", k, b, a)
		}
	}
}

func TestSmokeExitAndDesktopBinary(t *testing.T) {
	repoRoot := findRepoRoot(t)
	binPath := resolveRouteHelmBinary(t, repoRoot)

	// 1. Verify --smoke-exit with ROUTEHELM_HOME inside isolated TMP_PROFILE
	tmp1 := t.TempDir()
	home1 := filepath.Join(tmp1, ".routehelm")
	cmd := exec.Command(binPath, "--smoke-exit")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(),
		"USERPROFILE="+tmp1,
		"HOME="+tmp1,
		"ROUTEHELM_HOME="+home1,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--smoke-exit failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "RouteHelm smoke-exit OK") {
		t.Fatalf("expected smoke-exit OK banner, got: %s", string(out))
	}
	if _, err := os.Stat(filepath.Join(home1, "settings.json")); err != nil {
		t.Fatalf("expected settings.json created in %s: %v", home1, err)
	}
	if _, err := os.Stat(filepath.Join(home1, "routehelm.db")); err != nil {
		t.Fatalf("expected routehelm.db created in %s: %v", home1, err)
	}

	// 2. Verify --data-dir works as alias for --home-dir without touching repo data/
	dataDir := filepath.Join(repoRoot, "data")
	before := snapshotDataDir(t, dataDir)
	tmp2 := filepath.Join(t.TempDir(), "custom-home")
	cmd2 := exec.Command(binPath, "--smoke-exit", "--data-dir", tmp2)
	cmd2.Dir = repoRoot
	out2, err := cmd2.CombinedOutput()
	if err != nil {
		t.Fatalf("--smoke-exit --data-dir failed: %v\n%s", err, string(out2))
	}
	if !strings.Contains(string(out2), tmp2) {
		t.Fatalf("expected --data-dir to resolve to %s, got: %s", tmp2, string(out2))
	}
	assertDataDirUnchanged(t, before, dataDir)

	// 3. Verify embedded frontend/dist exists
	if _, err := os.Stat(filepath.Join(repoRoot, "frontend", "dist", "index.html")); err != nil {
		t.Fatalf("frontend/dist/index.html missing: %v", err)
	}
}

func TestE2EEnvDaemonControlContract(t *testing.T) {
	repoRoot := findRepoRoot(t)
	daemonBin := filepath.Join(t.TempDir(), "e2eenv.exe")
	buildCmd := exec.Command("go", "build", "-o", daemonBin, "./tests/e2e/cmd/e2eenv")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build e2eenv: %v\n%s", err, string(out))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, daemonBin, "--repo-root", repoRoot)
	cmd.Dir = repoRoot
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start e2eenv: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	readyCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "E2E_ENV_READY:") {
				readyCh <- strings.TrimPrefix(line, "E2E_ENV_READY:")
				return
			}
		}
	}()

	var readyJSON string
	select {
	case readyJSON = <-readyCh:
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for E2E_ENV_READY")
	}

	var ready struct {
		CtrlURL string `json:"ctrlUrl"`
		SSH     struct {
			Ports    map[string]int `json:"ports"`
			ProbeURL string         `json:"probeUrl"`
		} `json:"ssh"`
		AgentHTTP struct {
			MagpieURL    string `json:"magpieUrl"`
			ModelsDevURL string `json:"modelsdevUrl"`
			OAIURL       string `json:"oaiUrl"`
			AnthURL      string `json:"anthUrl"`
			ControlURL   string `json:"controlUrl"`
		} `json:"agentHttp"`
		Release struct {
			ReleasesURL string `json:"releasesUrl"`
			MirrorURL   string `json:"mirrorUrl"`
			ProxyURL    string `json:"proxyUrl"`
			PubKeyHex   string `json:"pubKeyHex"`
		} `json:"release"`
	}
	if err := json.Unmarshal([]byte(readyJSON), &ready); err != nil {
		t.Fatalf("unmarshal ready: %v", err)
	}
	if ready.CtrlURL == "" || len(ready.SSH.Ports) < 5 || ready.AgentHTTP.ControlURL == "" || ready.Release.PubKeyHex == "" {
		t.Fatalf("incomplete ready payload: %s", readyJSON)
	}

	postCtrl := func(path string, body any, out any) {
		b, _ := json.Marshal(body)
		resp, err := http.Post(ready.CtrlURL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("POST %s status=%d body=%s", path, resp.StatusCode, string(raw))
		}
		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatalf("decode %s: %v", path, err)
			}
		}
	}

	// Test /data/snapshot-hashes
	var snapRes struct {
		Count int `json:"count"`
	}
	postCtrl("/data/snapshot-hashes", map[string]any{}, &snapRes)
	if snapRes.Count == 0 {
		t.Fatalf("expected non-zero data snapshot file count")
	}

	// Test /app/start, /app/restart, /app/stop
	var started struct {
		InstanceID string `json:"instanceId"`
		AppURL     string `json:"appUrl"`
		HomeDir    string `json:"homeDir"`
	}
	postCtrl("/app/start", map[string]any{
		"preSeedLocales": map[string]string{"ja-JP": `{"core.nav.hosts":"ホスト"}`},
	}, &started)
	if started.InstanceID == "" || started.AppURL == "" {
		t.Fatalf("invalid /app/start response: %+v", started)
	}
	if _, err := os.Stat(filepath.Join(started.HomeDir, "locales", "ja-JP.json")); err != nil {
		t.Fatalf("expected pre-seeded locale file: %v", err)
	}

	var restarted struct {
		InstanceID string `json:"instanceId"`
		AppURL     string `json:"appUrl"`
		HomeDir    string `json:"homeDir"`
	}
	postCtrl("/app/restart", map[string]any{
		"instanceId":   started.InstanceID,
		"envOverrides": map[string]string{"ROUTEHELM_APP_VERSION": "2.0.0"},
	}, &restarted)
	if restarted.HomeDir != started.HomeDir || restarted.AppURL == "" {
		t.Fatalf("restart mismatch: %+v vs %+v", started, restarted)
	}

	// Test /ssh/register-profile, /ssh/audit, /ssh/reset
	var assigned sshserver.AssignedProfile
	postCtrl("/ssh/register-profile", sshserver.Profile{
		HostID:   "dyn-test-01",
		Name:     "Dyn-Test-01",
		PublicIP: "203.0.113.211",
	}, &assigned)
	if assigned.Port == 0 {
		t.Fatalf("expected assigned port > 0")
	}
	auditResp, err := http.Get(ready.CtrlURL + "/ssh/audit?hostId=dyn-test-01")
	if err != nil || auditResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ssh/audit failed: %v %+v", err, auditResp)
	}
	_ = auditResp.Body.Close()
	postCtrl("/ssh/reset", map[string]any{}, nil)
	postCtrl("/app/stop", map[string]string{"instanceId": restarted.InstanceID}, nil)

	// Closing stdin should cleanly terminate e2eenv
	_ = stdin.Close()
	select {
	case waitErr := <-done:
		if waitErr != nil {
			t.Fatalf("e2eenv exited with error: %v", waitErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("e2eenv did not exit cleanly after stdin EOF")
	}
}
