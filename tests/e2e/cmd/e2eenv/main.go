package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/testfixtures/agenthttp"
	"routehelm/internal/testfixtures/releaseserver"
	"routehelm/internal/testfixtures/sshserver"
)

type readyPayload struct {
	CtrlURL   string           `json:"ctrlUrl"`
	SSH       sshReadyInfo     `json:"ssh"`
	AgentHTTP agentReadyInfo   `json:"agentHttp"`
	Release   releaseReadyInfo `json:"release"`
}

type sshReadyInfo struct {
	Ports              map[string]int `json:"ports"`
	ProbeURL           string         `json:"probeUrl"`
	Ed25519KeyPEM      string         `json:"ed25519KeyPem"`
	RSAKeyPEM          string         `json:"rsaKeyPem"`
	DefaultPassword    string         `json:"defaultPassword"`
	HostKeyFingerprint string         `json:"hostKeyFingerprint"`
}

type agentReadyInfo struct {
	MagpieURL    string `json:"magpieUrl"`
	ModelsDevURL string `json:"modelsdevUrl"`
	OAIURL       string `json:"oaiUrl"`
	AnthURL      string `json:"anthUrl"`
	ControlURL   string `json:"controlUrl"`
}

type releaseReadyInfo struct {
	BaseURL      string `json:"baseUrl"`
	ReleasesURL  string `json:"releasesUrl"`
	MirrorURL    string `json:"mirrorUrl"`
	ProxyURL     string `json:"proxyUrl"`
	PubKeyHex    string `json:"pubKeyHex"`
	PubKeyBase64 string `json:"pubKeyBase64"`
	ControlURL   string `json:"controlUrl"`
}

type appInstance struct {
	id         string
	tmpProfile string
	homeDir    string
	appURL     string
	envMap     map[string]string
	cmd        *exec.Cmd
	cancel     context.CancelFunc
	done       chan struct{}
}

type daemon struct {
	repoRoot string
	binPath  string

	sshRoot    string
	sshSrv     *sshserver.Server
	probeTS    *httptest.Server
	agentSrv   *agenthttp.Server
	releaseSrv *releaseserver.Server

	mu           sync.Mutex
	instances    map[string]*appInstance
	knownHostIDs map[string]struct{}
	builtBinDir  string
}

func main() {
	repoFlag := flag.String("repo-root", "", "RouteHelm repository root path")
	binFlag := flag.String("bin", "", "Path to routehelm executable")
	flag.Parse()

	repoRoot, err := resolveRepoRoot(*repoFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve repo root: %v\n", err)
		os.Exit(1)
	}

	d := &daemon{
		repoRoot:     repoRoot,
		instances:    make(map[string]*appInstance),
		knownHostIDs: make(map[string]struct{}),
	}
	if err := d.init(*binFlag); err != nil {
		fmt.Fprintf(os.Stderr, "init e2eenv: %v\n", err)
		d.closeAll()
		os.Exit(1)
	}
	defer d.closeAll()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen ctrl: %v\n", err)
		os.Exit(1)
	}
	ctrlURL := fmt.Sprintf("http://%s", ln.Addr().String())
	srv := &http.Server{
		Handler:           d.handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()

	ports := make(map[string]int)
	for _, p := range sshserver.DefaultProfiles() {
		d.knownHostIDs[p.HostID] = struct{}{}
		ports[p.HostID] = d.sshSrv.Port(p.HostID)
	}

	ready := readyPayload{
		CtrlURL: ctrlURL,
		SSH: sshReadyInfo{
			Ports:              ports,
			ProbeURL:           d.probeTS.URL,
			Ed25519KeyPEM:      d.sshSrv.ClientEd25519PrivateKeyPEM(),
			RSAKeyPEM:          d.sshSrv.ClientRSAPrivateKeyPEM(),
			DefaultPassword:    sshserver.DefaultTestPassword,
			HostKeyFingerprint: d.sshSrv.HostKeyFingerprint(),
		},
		AgentHTTP: agentReadyInfo{
			MagpieURL:    d.agentSrv.MagpieURL(),
			ModelsDevURL: d.agentSrv.ModelsDevURL(),
			OAIURL:       d.agentSrv.OpenAIURL(),
			AnthURL:      d.agentSrv.AnthropicURL(),
			ControlURL:   d.agentSrv.ControlURL(),
		},
		Release: releaseReadyInfo{
			BaseURL:      d.releaseSrv.BaseURL(),
			ReleasesURL:  d.releaseSrv.ReleasesURL(),
			MirrorURL:    d.releaseSrv.MirrorURL(),
			ProxyURL:     d.releaseSrv.ProxyURL(),
			PubKeyHex:    d.releaseSrv.PubKeyHex(),
			PubKeyBase64: d.releaseSrv.PubKeyBase64(),
			ControlURL:   d.releaseSrv.BaseURL(),
		},
	}
	raw, _ := json.Marshal(ready)
	fmt.Printf("E2E_ENV_READY:%s\n", string(raw))
	_ = os.Stdout.Sync()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	stdinClosed := make(chan struct{})
	go func() {
		start := time.Now()
		fi, statErr := os.Stdin.Stat()
		isPipe := statErr == nil && (fi.Mode()&os.ModeNamedPipe) != 0
		_, _ = io.Copy(io.Discard, os.Stdin)
		// If stdin was NUL/devnull (not a pipe, e.g. Node stdio: ['ignore', ...]), EOF arrives immediately (<100ms).
		// When stdin is a pipe (or stayed open >=100ms), EOF always triggers clean shutdown even <100ms after startup.
		if isPipe || time.Since(start) >= 100*time.Millisecond {
			close(stdinClosed)
		}
	}()

	select {
	case <-sigCh:
	case <-stdinClosed:
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func (d *daemon) init(explicitBin string) error {
	binPath, err := d.resolveBinary(explicitBin)
	if err != nil {
		return err
	}
	d.binPath = binPath

	sshRoot, err := os.MkdirTemp("", "rh-e2eenv-ssh-*")
	if err != nil {
		return err
	}
	d.sshRoot = sshRoot
	d.sshSrv, err = sshserver.NewServer(sshRoot)
	if err != nil {
		_ = os.RemoveAll(sshRoot)
		d.sshRoot = ""
		return err
	}
	d.probeTS = httptest.NewServer(d.sshSrv.ProbeHTTPHandler())

	d.agentSrv, err = agenthttp.NewServer()
	if err != nil {
		return err
	}
	d.releaseSrv, err = releaseserver.NewServer()
	if err != nil {
		return err
	}
	return nil
}

func (d *daemon) resolveBinary(explicitBin string) (string, error) {
	if strings.TrimSpace(explicitBin) != "" {
		if _, err := os.Stat(explicitBin); err != nil {
			return "", fmt.Errorf("explicit bin %s: %w", explicitBin, err)
		}
		return explicitBin, nil
	}
	candidate := filepath.Join(d.repoRoot, "bin", "routehelm.exe")
	if _, err := os.Stat(candidate); err == nil {
		return candidate, nil
	}
	tmpDir, err := os.MkdirTemp("", "rh-e2eenv-bin-*")
	if err != nil {
		return "", err
	}
	d.builtBinDir = tmpDir
	outBin := filepath.Join(tmpDir, "routehelm-e2e.exe")
	cmd := exec.Command("go", "build", "-o", outBin, "./cmd/routehelm")
	cmd.Dir = d.repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build ./cmd/routehelm: %w: %s", err, string(out))
	}
	return outBin, nil
}

func (d *daemon) closeAll() {
	d.mu.Lock()
	insts := make([]*appInstance, 0, len(d.instances))
	for _, inst := range d.instances {
		insts = append(insts, inst)
	}
	d.instances = make(map[string]*appInstance)
	d.mu.Unlock()

	for _, inst := range insts {
		stopProcess(inst)
		if inst.tmpProfile != "" {
			_ = os.RemoveAll(inst.tmpProfile)
		}
	}
	if d.probeTS != nil {
		d.probeTS.Close()
	}
	if d.sshSrv != nil {
		_ = d.sshSrv.Close()
	}
	if d.sshRoot != "" {
		_ = os.RemoveAll(d.sshRoot)
		d.sshRoot = ""
	}
	if d.agentSrv != nil {
		_ = d.agentSrv.Close()
	}
	if d.releaseSrv != nil {
		_ = d.releaseSrv.Close()
	}
	if d.builtBinDir != "" {
		_ = os.RemoveAll(d.builtBinDir)
	}
}

func (d *daemon) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	mux.HandleFunc("/app/start", d.handleAppStart)
	mux.HandleFunc("/app/stop", d.handleAppStop)
	mux.HandleFunc("/app/restart", d.handleAppRestart)

	mux.HandleFunc("/ssh/force-auth-fail", d.handleSSHForceAuthFail)
	mux.HandleFunc("/ssh/journal-errors", d.handleSSHJournalErrors)
	mux.HandleFunc("/ssh/banner-drop", d.handleSSHBannerDrop)
	mux.HandleFunc("/ssh/service-fault", d.handleSSHServiceFault)
	mux.HandleFunc("/ssh/speedtest-fault", d.handleSSHSpeedtestFault)
	mux.HandleFunc("/ssh/return-route-fault", d.handleSSHReturnRouteFault)
	mux.HandleFunc("/ssh/drop", d.handleSSHDrop)
	mux.HandleFunc("/ssh/register-profile", d.handleSSHRegisterProfile)
	mux.HandleFunc("/ssh/audit", d.handleSSHAudit)
	mux.HandleFunc("/ssh/reset", d.handleSSHReset)

	mux.HandleFunc("/data/snapshot-hashes", d.handleDataSnapshotHashes)
	return mux
}

type appStartReq struct {
	EnvOverrides        map[string]string `json:"envOverrides"`
	PreSeedLocales      map[string]string `json:"preSeedLocales"`
	PreSeedSettingsJSON string            `json:"preSeedSettingsJson"`
}

func (d *daemon) handleAppStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req appStartReq
	if err := decodeJSONBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tmpProfile, err := os.MkdirTemp("", "rh-e2e-profile-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	homeDir := filepath.Join(tmpProfile, ".routehelm")
	localesDir := filepath.Join(homeDir, "locales")
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		_ = os.RemoveAll(tmpProfile)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, sub := range []string{
		filepath.Join(tmpProfile, "AppData", "Roaming"),
		filepath.Join(tmpProfile, "AppData", "Local"),
	} {
		_ = os.MkdirAll(sub, 0o755)
	}

	for name, content := range req.PreSeedLocales {
		clean := filepath.Base(strings.TrimSpace(name))
		if clean == "" || clean == "." {
			continue
		}
		if !strings.HasSuffix(clean, ".json") {
			clean += ".json"
		}
		if err := os.WriteFile(filepath.Join(localesDir, clean), []byte(content), 0o644); err != nil {
			_ = os.RemoveAll(tmpProfile)
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if strings.TrimSpace(req.PreSeedSettingsJSON) != "" {
		if err := os.WriteFile(filepath.Join(homeDir, "settings.json"), []byte(req.PreSeedSettingsJSON), 0o644); err != nil {
			_ = os.RemoveAll(tmpProfile)
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	envMap := d.baseEnv(tmpProfile, homeDir)
	for k, v := range req.EnvOverrides {
		if v == "__UNSET__" {
			delete(envMap, k)
		} else {
			envMap[k] = v
		}
	}

	inst := &appInstance{
		id:         "inst-" + uuid.NewString()[:8],
		tmpProfile: tmpProfile,
		homeDir:    homeDir,
		envMap:     envMap,
	}
	if err := d.launchProcess(inst); err != nil {
		_ = os.RemoveAll(tmpProfile)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	d.mu.Lock()
	d.instances[inst.id] = inst
	d.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"instanceId": inst.id,
		"appUrl":     inst.appURL,
		"tmpProfile": inst.tmpProfile,
		"homeDir":    inst.homeDir,
	})
}

func (d *daemon) handleAppStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		InstanceID string `json:"instanceId"`
		KeepTemp   bool   `json:"keepTemp"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.mu.Lock()
	inst, ok := d.instances[req.InstanceID]
	if ok {
		delete(d.instances, req.InstanceID)
	}
	d.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "unknown instanceId")
		return
	}
	stopProcess(inst)
	if !req.KeepTemp && inst.tmpProfile != "" {
		_ = os.RemoveAll(inst.tmpProfile)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleAppRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var req struct {
		InstanceID   string            `json:"instanceId"`
		EnvOverrides map[string]string `json:"envOverrides"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.mu.Lock()
	inst, ok := d.instances[req.InstanceID]
	d.mu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "unknown instanceId")
		return
	}
	stopProcess(inst)
	for k, v := range req.EnvOverrides {
		if v == "__UNSET__" {
			delete(inst.envMap, k)
		} else {
			inst.envMap[k] = v
		}
	}
	if err := d.launchProcess(inst); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instanceId": inst.id,
		"appUrl":     inst.appURL,
		"tmpProfile": inst.tmpProfile,
		"homeDir":    inst.homeDir,
	})
}

func (d *daemon) baseEnv(tmpProfile, homeDir string) map[string]string {
	dataDir := filepath.Join(d.repoRoot, "data")
	skillsDir := filepath.Join(dataDir, "skills")
	m := map[string]string{
		"USERPROFILE":               tmpProfile,
		"HOME":                      tmpProfile,
		"APPDATA":                   filepath.Join(tmpProfile, "AppData", "Roaming"),
		"LOCALAPPDATA":              filepath.Join(tmpProfile, "AppData", "Local"),
		"ROUTEHELM_HOME":            homeDir,
		"ROUTEHELM_HEADLESS":        "1",
		"ROUTEHELM_LISTEN":          "127.0.0.1:0",
		"ROUTEHELM_LEGACY_DATA_DIR": dataDir,
		"ROUTEHELM_SKILLS_DIR":      skillsDir,
		"ROUTEHELM_MAGPIE_URL":      d.agentSrv.MagpieURL(),
		"ROUTEHELM_MODELSDEV_URL":   d.agentSrv.ModelsDevURL(),
		"ROUTEHELM_UPDATER_URL":     d.releaseSrv.ReleasesURL(),
		"ROUTEHELM_UPDATER_PUBKEY":  d.releaseSrv.PubKeyHex(),
		"ROUTEHELM_SCAMALYTICS_URL": d.probeTS.URL + "/ip/{ip}",
		"ROUTEHELM_SPEEDTEST_URL":   d.probeTS.URL + "/speedtest/stream?mb=8",
	}
	for _, passthrough := range []string{"SystemRoot", "WINDIR", "PATH", "TEMP", "TMP", "PATHEXT", "COMSPEC", "OS", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE"} {
		if val, ok := os.LookupEnv(passthrough); ok {
			m[passthrough] = val
		}
	}
	return m
}

func (d *daemon) launchProcess(inst *appInstance) error {
	ctx, cancel := context.WithCancel(context.Background())
	listenAddr := inst.envMap["ROUTEHELM_LISTEN"]
	if listenAddr == "" {
		listenAddr = "127.0.0.1:0"
	}
	cmd := exec.CommandContext(ctx, d.binPath, "--headless", "--listen", listenAddr, "--home-dir", inst.homeDir)
	cmd.Dir = d.repoRoot
	envSlice := make([]string, 0, len(inst.envMap))
	for k, v := range inst.envMap {
		envSlice = append(envSlice, k+"="+v)
	}
	cmd.Env = envSlice

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return err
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
			if stderrBuf.Len() < 8192 {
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
		return fmt.Errorf("routehelm exited prematurely: %s", se)
	case <-time.After(15 * time.Second):
		cancel()
		<-done
		return fmt.Errorf("timed out waiting for routehelm listen banner")
	}

	// Wait for /api/health
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get(appURL + "/api/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				inst.appURL = appURL
				inst.cmd = cmd
				inst.cancel = cancel
				inst.done = done
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done
	return fmt.Errorf("routehelm health check timed out at %s", appURL)
}

func stopProcess(inst *appInstance) {
	if inst == nil || inst.cancel == nil {
		return
	}
	inst.cancel()
	if inst.cmd != nil && inst.cmd.Process != nil {
		_ = inst.cmd.Process.Kill()
	}
	if inst.done != nil {
		select {
		case <-inst.done:
		case <-time.After(5 * time.Second):
		}
	}
	inst.cancel = nil
	inst.cmd = nil
	inst.done = nil
}

func (d *daemon) handleSSHForceAuthFail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HostID string `json:"hostId"`
		Fail   bool   `json:"fail"`
	}
	if err := decodeJSONBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.sshSrv.ForceAuthFail(in.HostID, in.Fail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleSSHJournalErrors(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HostID  string `json:"hostId"`
		Enabled bool   `json:"enabled"`
	}
	if err := decodeJSONBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.sshSrv.SetJournalErrors(in.HostID, in.Enabled)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleSSHBannerDrop(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HostID string `json:"hostId"`
		Drop   bool   `json:"drop"`
	}
	if err := decodeJSONBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.sshSrv.SetBannerDropAll(in.HostID, in.Drop)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleSSHServiceFault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HostID       string `json:"hostId"`
		ServiceFault bool   `json:"serviceFault"`
		FailE2E      bool   `json:"failE2E"`
	}
	if err := decodeJSONBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.sshSrv.SetServiceActionFault(in.HostID, in.ServiceFault, in.FailE2E)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleSSHSpeedtestFault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HostID    string `json:"hostId"`
		ExitCode  int    `json:"exitCode"`
		ErrMsg    string `json:"errMsg"`
		Malformed *bool  `json:"malformed"`
	}
	if err := decodeJSONBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.sshSrv.SetSpeedtestFault(in.HostID, in.ExitCode, in.ErrMsg)
	if in.Malformed != nil {
		d.sshSrv.SetSpeedtestMalformed(in.HostID, *in.Malformed)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleSSHReturnRouteFault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HostID string `json:"hostId"`
		Fail   bool   `json:"fail"`
	}
	if err := decodeJSONBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.sshSrv.SetReturnRouteFault(in.HostID, in.Fail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleSSHDrop(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HostID string `json:"hostId"`
	}
	if err := decodeJSONBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.sshSrv.DropActiveConnections(in.HostID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *daemon) handleSSHRegisterProfile(w http.ResponseWriter, r *http.Request) {
	var p sshserver.Profile
	if err := decodeJSONBody(r, &p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	assigned, err := d.sshSrv.RegisterProfile(p)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	d.mu.Lock()
	d.knownHostIDs[p.HostID] = struct{}{}
	d.mu.Unlock()
	writeJSON(w, http.StatusOK, assigned)
}

func (d *daemon) handleSSHAudit(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.URL.Query().Get("hostId"))
	if hostID == "" {
		writeErr(w, http.StatusBadRequest, "hostId query param required")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hostId":        hostID,
		"mutatingCount": d.sshSrv.MutatingCount(hostID),
		"entries":       d.sshSrv.AuditLog(hostID),
	})
}

func (d *daemon) handleSSHReset(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	ids := make([]string, 0, len(d.knownHostIDs))
	for id := range d.knownHostIDs {
		ids = append(ids, id)
	}
	d.mu.Unlock()

	for _, id := range ids {
		d.sshSrv.ForceAuthFail(id, false)
		d.sshSrv.SetJournalErrors(id, false)
		d.sshSrv.SetBannerDropAll(id, false)
		d.sshSrv.SetServiceActionFault(id, false, false)
		d.sshSrv.SetSpeedtestFault(id, 0, "")
		d.sshSrv.SetSpeedtestMalformed(id, false)
		d.sshSrv.SetReturnRouteFault(id, false)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "resetHosts": len(ids)})
}

type fileSnapshot struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"`
}

func (d *daemon) handleDataSnapshotHashes(w http.ResponseWriter, r *http.Request) {
	dataRoot := filepath.Join(d.repoRoot, "data")
	out := make(map[string]fileSnapshot)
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
		out[filepath.ToSlash(rel)] = fileSnapshot{
			SHA256: hex.EncodeToString(h.Sum(nil)),
			Size:   info.Size(),
			MTime:  info.ModTime().UnixNano(),
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"root":  dataRoot,
		"count": len(out),
		"files": out,
	})
}

func resolveRepoRoot(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	cur := wd
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			if _, err2 := os.Stat(filepath.Join(cur, "cmd", "routehelm")); err2 == nil {
				return cur, nil
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", errors.New("could not locate routehelm repository root")
}

func decodeJSONBody(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}
