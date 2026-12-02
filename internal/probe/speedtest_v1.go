package probe

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/vault"
)

const (
	defaultSpeedtestV1URL           = "https://speed.cloudflare.com/__down?bytes=4194304"
	defaultSpeedtestV1MaxSingle     = 4 // MB (lightweight bounded pass)
	defaultSpeedtestV1Streams       = 3
	defaultSpeedtestV1TimeoutSec    = 20
	defaultManagedSingBoxReleaseURL = "https://github.com/SagerNet/sing-box/releases/download"
	maxManagedSingBoxArchiveBytes   = 80 << 20 // 80 MiB safety cap
	maxManagedSingBoxBinaryBytes    = 128 << 20
)

var (
	// ErrManagedSingBoxMissing is returned by RunManagedSingBoxSpeedtest when neither
	// <DataDir>/workspace/bin/sing-box(.exe) nor PATH has an executable sing-box binary.
	// Callers MUST surface an explicit actionable prompt (install or specify path) instead of faking 0 Mbps!
	ErrManagedSingBoxMissing = errors.New("managed sing-box binary not installed")
)

var (
	managedSingBoxReleaseMu   sync.RWMutex
	managedSingBoxReleaseBase string
	managedSingBoxHTTPClient  *http.Client
)

// SetManagedSingBoxDownloadOverrideForTest configures a test release base URL and optional HTTP client.
func SetManagedSingBoxDownloadOverrideForTest(baseURL string, hc *http.Client) {
	managedSingBoxReleaseMu.Lock()
	managedSingBoxReleaseBase = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	managedSingBoxHTTPClient = hc
	managedSingBoxReleaseMu.Unlock()
}

// ManagedSingBoxInfo describes the managed local sing-box binary state inside <DataDir>/workspace/bin.
type ManagedSingBoxInfo struct {
	Installed    bool   `json:"installed"`
	Path         string `json:"path,omitempty"`
	ExpectedPath string `json:"expectedPath"`
	Source       string `json:"source,omitempty"` // "env" | "managed" | "path" | "missing"
	Version      string `json:"version,omitempty"`
}

// ManagedSingBoxPath returns the canonical managed sing-box path under <DataDir>/workspace/bin.
func ManagedSingBoxPath(dataDir string) string {
	binName := "sing-box"
	if runtime.GOOS == "windows" {
		binName = "sing-box.exe"
	}
	clean := strings.TrimSpace(dataDir)
	if clean == "" {
		return binName
	}
	return filepath.Join(clean, "workspace", "bin", binName)
}

// ManagedSingBoxStatus checks <DataDir>/workspace/bin/sing-box(.exe), ROUTEHELM_SINGBOX_BIN, and PATH.
func ManagedSingBoxStatus(dataDir string) ManagedSingBoxInfo {
	expected := ManagedSingBoxPath(dataDir)
	binPath, src := findLocalSingBoxBinaryWithSource(dataDir)
	if binPath == "" {
		return ManagedSingBoxInfo{
			Installed:    false,
			ExpectedPath: expected,
			Source:       "missing",
		}
	}
	return ManagedSingBoxInfo{
		Installed:    true,
		Path:         binPath,
		ExpectedPath: expected,
		Source:       src,
		Version:      detectSingBoxBinaryVersion(binPath),
	}
}

func detectSingBoxBinaryVersion(binPath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binPath, "version").CombinedOutput()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), "sing-box version ") {
			return strings.TrimSpace(line[len("sing-box version "):])
		}
	}
	return ""
}

// DownloadManagedSingBox downloads the official SagerNet/sing-box release archive for the current OS/arch,
// verifies its SHA-256 digest against the release checksums asset, and atomically installs it into
// <dataDir>/workspace/bin/sing-box(.exe).
func DownloadManagedSingBox(ctx context.Context, dataDir, version string) (ManagedSingBoxInfo, error) {
	cleanDir := strings.TrimSpace(dataDir)
	if cleanDir == "" {
		return ManagedSingBoxInfo{}, errors.New("dataDir is required to install managed sing-box")
	}
	ver := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if ver == "" {
		ver = DefaultSingBoxVersion
	}
	for _, r := range ver {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_') {
			return ManagedSingBoxInfo{}, fmt.Errorf("invalid sing-box version %q", ver)
		}
	}

	osName, archName, archiveExt, err := singBoxPlatformAssetSpec(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return ManagedSingBoxInfo{}, err
	}
	assetName := fmt.Sprintf("sing-box-%s-%s-%s.%s", ver, osName, archName, archiveExt)

	managedSingBoxReleaseMu.RLock()
	baseURL := managedSingBoxReleaseBase
	hc := managedSingBoxHTTPClient
	managedSingBoxReleaseMu.RUnlock()

	if baseURL == "" {
		baseURL = defaultManagedSingBoxReleaseURL
	}
	allowLoop := allowLoopbackCFSMForTest.Load()
	archiveURL := fmt.Sprintf("%s/v%s/%s", baseURL, ver, assetName)
	checksumURL := fmt.Sprintf("%s/v%s/sing-box-%s-sha256sums.txt", baseURL, ver, ver)

	if _, err := netsec.ValidatePublicURL(archiveURL, allowLoop); err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("validate sing-box release URL: %w", err)
	}
	if _, err := netsec.ValidatePublicURL(checksumURL, allowLoop); err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("validate sing-box checksum URL: %w", err)
	}

	if hc == nil {
		hc = netsec.NewSafeHTTPClient(90*time.Second, allowLoop, nil, nil)
		defer hc.CloseIdleConnections()
	}

	// 1. Fetch official SHA-256 checksum manifest
	expectedSHA, err := fetchSingBoxExpectedSHA256(ctx, hc, checksumURL, assetName)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("fetch sing-box checksums: %w", err)
	}

	// 2. Download release archive into bounded memory/temp file and verify SHA-256
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archiveURL, nil)
	if err != nil {
		return ManagedSingBoxInfo{}, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("download sing-box archive: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ManagedSingBoxInfo{}, fmt.Errorf("download sing-box archive returned HTTP %d", resp.StatusCode)
	}

	rawArchive, err := io.ReadAll(io.LimitReader(resp.Body, maxManagedSingBoxArchiveBytes+1))
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("read sing-box archive: %w", err)
	}
	if int64(len(rawArchive)) > maxManagedSingBoxArchiveBytes {
		return ManagedSingBoxInfo{}, fmt.Errorf("sing-box archive exceeds %d MiB safety limit", maxManagedSingBoxArchiveBytes>>20)
	}

	sum := sha256.Sum256(rawArchive)
	gotSHA := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotSHA, expectedSHA) {
		return ManagedSingBoxInfo{}, fmt.Errorf("sing-box SHA-256 mismatch: got %s, expected %s", gotSHA, expectedSHA)
	}

	// 3. Extract sing-box binary safely and atomically place into <dataDir>/workspace/bin/
	binBytes, err := extractSingBoxFromArchive(rawArchive, archiveExt)
	if err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("extract sing-box binary: %w", err)
	}

	dstPath := ManagedSingBoxPath(cleanDir)
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return ManagedSingBoxInfo{}, fmt.Errorf("create managed bin dir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), "sing-box-*.tmp")
	if err != nil {
		return ManagedSingBoxInfo{}, err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(binBytes); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return ManagedSingBoxInfo{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return ManagedSingBoxInfo{}, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return ManagedSingBoxInfo{}, err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		_ = os.Remove(tmpPath)
		return ManagedSingBoxInfo{}, err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return ManagedSingBoxInfo{}, fmt.Errorf("install managed sing-box: %w", err)
	}

	return ManagedSingBoxInfo{
		Installed:    true,
		Path:         dstPath,
		ExpectedPath: dstPath,
		Source:       "managed",
		Version:      ver,
	}, nil
}

func singBoxPlatformAssetSpec(goos, goarch string) (osName, archName, ext string, err error) {
	switch goos {
	case "windows":
		osName = "windows"
		ext = "zip"
	case "linux":
		osName = "linux"
		ext = "tar.gz"
	case "darwin":
		osName = "darwin"
		ext = "tar.gz"
	default:
		return "", "", "", fmt.Errorf("unsupported OS %q for managed sing-box", goos)
	}
	switch goarch {
	case "amd64", "arm64":
		archName = goarch
	default:
		return "", "", "", fmt.Errorf("unsupported architecture %q for managed sing-box", goarch)
	}
	return osName, archName, ext, nil
}

func fetchSingBoxExpectedSHA256(ctx context.Context, hc *http.Client, checksumURL, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksum manifest returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		file := strings.TrimPrefix(fields[1], "*")
		if file == assetName || path.Base(file) == assetName {
			hash := strings.TrimSpace(fields[0])
			if len(hash) == 64 {
				return hash, nil
			}
		}
	}
	return "", fmt.Errorf("checksum entry for %s not found", assetName)
}

func extractSingBoxFromArchive(raw []byte, ext string) ([]byte, error) {
	wantName := "sing-box"
	if runtime.GOOS == "windows" {
		wantName = "sing-box.exe"
	}
	if ext == "zip" {
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			if strings.EqualFold(path.Base(strings.ReplaceAll(f.Name, "\\", "/")), wantName) {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				data, err := io.ReadAll(io.LimitReader(rc, maxManagedSingBoxBinaryBytes+1))
				if err != nil {
					return nil, err
				}
				if int64(len(data)) > maxManagedSingBoxBinaryBytes {
					return nil, errors.New("extracted sing-box binary exceeds safety limit")
				}
				return data, nil
			}
		}
		return nil, fmt.Errorf("%s not found in zip archive", wantName)
	}

	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if strings.EqualFold(path.Base(strings.ReplaceAll(hdr.Name, "\\", "/")), wantName) {
			data, err := io.ReadAll(io.LimitReader(tr, maxManagedSingBoxBinaryBytes+1))
			if err != nil {
				return nil, err
			}
			if int64(len(data)) > maxManagedSingBoxBinaryBytes {
				return nil, errors.New("extracted sing-box binary exceeds safety limit")
			}
			return data, nil
		}
	}
	return nil, fmt.Errorf("%s not found in tar.gz archive", wantName)
}

// SpeedtestProtocolTarget specifies one deployed protocol endpoint for local physical-NIC isolated quick test.
type SpeedtestProtocolTarget struct {
	Protocol          string `json:"protocol"` // vless | anytls
	Host              string `json:"host"`
	Port              int    `json:"port"`
	ServerName        string `json:"serverName,omitempty"`
	RealityPublicKey  string `json:"realityPublicKey,omitempty"`
	RealityShortID    string `json:"realityShortId,omitempty"`
	UUID              string `json:"uuid,omitempty"`
	UUIDSecretRef     string `json:"uuidSecretRef,omitempty"`
	Password          string `json:"password,omitempty"`
	PasswordSecretRef string `json:"passwordSecretRef,omitempty"`
	Insecure          bool   `json:"insecure,omitempty"`
	NodeName          string `json:"nodeName,omitempty"`
}

// SpeedtestV1Request configures the local physical-NIC isolated lightweight speedtest.
type SpeedtestV1Request struct {
	HostID            string                    `json:"hostId"`
	DataDir           string                    `json:"dataDir,omitempty"`
	PreferredNIC      string                    `json:"preferredNic,omitempty"`
	Protocols         []SpeedtestProtocolTarget `json:"protocols"`
	ProbeURL          string                    `json:"probeUrl,omitempty"`
	MaxSingleMB       int                       `json:"maxSingleMb,omitempty"`
	ConcurrentStreams int                       `json:"concurrentStreams,omitempty"`
	TimeoutSec        int                       `json:"timeoutSec,omitempty"`
}

// SpeedtestProtocolResult captures 1 lightweight pass result for a single deployed protocol.
type SpeedtestProtocolResult struct {
	Protocol         string  `json:"protocol"`
	Host             string  `json:"host"`
	Port             int     `json:"port"`
	Reachable        bool    `json:"reachable"`
	TTFBMs           int     `json:"ttfbMs"`
	SingleStreamMbps float64 `json:"singleStreamMbps"`
	SingleMbps       float64 `json:"singleMbps"`
	ConcurrentMbps   float64 `json:"concurrentMbps"`
	MultiMbps        float64 `json:"multiMbps"`
	Recommended      bool    `json:"recommended"`
	Error            string  `json:"error,omitempty"`
}

// SpeedtestV1Report is returned by RunProtocolQuickSpeedtest and merged incrementally into hosts.probe_json.speedtest.
type SpeedtestV1Report struct {
	HostID            string                    `json:"hostId"`
	PhysicalNicName   string                    `json:"physicalNicName,omitempty"`
	PhysicalLocalIP   string                    `json:"physicalLocalIp,omitempty"`
	TunBypassVerified bool                      `json:"tunBypassVerified"`
	RunnerMode        string                    `json:"runnerMode"` // sing-box-isolated | tcp-direct-fallback | mock
	Results           []SpeedtestProtocolResult `json:"results"`
	Protocols         []SpeedtestProtocolResult `json:"protocols"`
	RecommendedProto  string                    `json:"recommendedProto,omitempty"`
	Degraded          bool                      `json:"degraded"`
	Note              string                    `json:"note,omitempty"`
	Summary           string                    `json:"summary"`
	TestedAt          string                    `json:"testedAt"`
	ProbedAt          string                    `json:"probedAt"`
	Error             string                    `json:"error,omitempty"`
}

// ManagedSpeedtestRequest drives Flow v2 `app.speedtest_and_register`: consumes opaque Vault secret handles,
// requires a real local sing-box binary (never silently faking 0 Mbps!), binds selected physical NIC bypassing TUN,
// measures real throughput Mbps & TTFB, and outputs real offline VLESS/AnyTLS share URIs & QR payloads.
type ManagedSpeedtestRequest struct {
	HostID            string                    `json:"hostId"`
	HostName          string                    `json:"hostName,omitempty"`
	DataDir           string                    `json:"dataDir"`
	PreferredNIC      string                    `json:"preferredNic,omitempty"`
	Protocols         []SpeedtestProtocolTarget `json:"protocols"`
	ProbeURL          string                    `json:"probeUrl,omitempty"`
	MaxSingleMB       int                       `json:"maxSingleMb,omitempty"`
	ConcurrentStreams int                       `json:"concurrentStreams,omitempty"`
	TimeoutSec        int                       `json:"timeoutSec,omitempty"`
}

// ManagedSpeedtestShareNode carries one tested protocol's metrics plus real offline share URI & QR payload.
type ManagedSpeedtestShareNode struct {
	Protocol         string  `json:"protocol"`
	Name             string  `json:"name"`
	Host             string  `json:"host"`
	Port             int     `json:"port"`
	SecretRef        string  `json:"secretRef,omitempty"`
	ShareURI         string  `json:"shareUri,omitempty"`
	RedactedURI      string  `json:"redactedUri,omitempty"`
	QRPayload        string  `json:"qrPayload,omitempty"`
	Reachable        bool    `json:"reachable"`
	TTFBMs           int     `json:"ttfbMs"`
	SingleStreamMbps float64 `json:"singleStreamMbps"`
	ConcurrentMbps   float64 `json:"concurrentMbps"`
	Recommended      bool    `json:"recommended"`
	Error            string  `json:"error,omitempty"`
}

// ManagedSpeedtestReport is returned by RunManagedSingBoxSpeedtest.
type ManagedSpeedtestReport struct {
	SpeedtestV1Report
	SingBoxPath    string                      `json:"singBoxPath,omitempty"`
	SingBoxSource  string                      `json:"singBoxSource,omitempty"`
	ShareNodes     []ManagedSpeedtestShareNode `json:"shareNodes"`
	RecommendedURI string                      `json:"recommendedUri,omitempty"`
}

// SpeedtestRunnerFunc allows deterministic unit tests without requiring a local sing-box binary or public internet.
type SpeedtestRunnerFunc func(ctx context.Context, nicName string, localIP net.IP, target SpeedtestProtocolTarget, probeURL string, maxBytes int64, streams int) SpeedtestProtocolResult

var (
	speedtestRunnerMu sync.RWMutex
	speedtestRunnerFn SpeedtestRunnerFunc
)

// SetSpeedtestRunnerForTest injects a deterministic mock runner for unit tests. Pass nil to restore production behavior.
func SetSpeedtestRunnerForTest(fn SpeedtestRunnerFunc) {
	speedtestRunnerMu.Lock()
	speedtestRunnerFn = fn
	speedtestRunnerMu.Unlock()
}

// RunManagedSingBoxSpeedtest executes Flow v2 real proxy speedtest through an isolated local sing-box binary
// bound to the selected physical NIC (bypassing system TUN). Unlike legacy RunProtocolQuickSpeedtest, it NEVER
// silently degrades to a 0 Mbps TCP ping when sing-box is missing — it returns ErrManagedSingBoxMissing explicitly!
func RunManagedSingBoxSpeedtest(ctx context.Context, v *vault.Vault, req ManagedSpeedtestRequest) (ManagedSpeedtestReport, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	out := ManagedSpeedtestReport{
		SpeedtestV1Report: SpeedtestV1Report{
			HostID:   strings.TrimSpace(req.HostID),
			Results:  make([]SpeedtestProtocolResult, 0, len(req.Protocols)),
			ProbedAt: now,
			TestedAt: now,
		},
		ShareNodes: make([]ManagedSpeedtestShareNode, 0, len(req.Protocols)),
	}
	if len(req.Protocols) == 0 {
		out.Error = "no protocol targets supplied for managed speedtest"
		return out, errors.New(out.Error)
	}

	probeURL, maxBytes, streams, timeoutSec, err := normalizeSpeedtestParams(req.ProbeURL, req.MaxSingleMB, req.ConcurrentStreams, req.TimeoutSec)
	if err != nil {
		out.Error = err.Error()
		return out, err
	}

	speedtestRunnerMu.RLock()
	customRunner := speedtestRunnerFn
	speedtestRunnerMu.RUnlock()

	singBoxBin := ""
	singBoxSrc := ""
	if customRunner != nil {
		out.RunnerMode = "mock"
		singBoxSrc = "mock"
	} else {
		singBoxBin, singBoxSrc = findLocalSingBoxBinaryWithSource(req.DataDir)
		if singBoxBin == "" {
			expected := ManagedSingBoxPath(req.DataDir)
			out.RunnerMode = "missing"
			out.Error = fmt.Sprintf("%s: expected at %s (or install via managed download / PATH)", ErrManagedSingBoxMissing.Error(), expected)
			return out, fmt.Errorf("%w: expected at %s", ErrManagedSingBoxMissing, expected)
		}
		out.RunnerMode = "sing-box-isolated"
		out.SingBoxPath = singBoxBin
		out.SingBoxSource = singBoxSrc
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	firstTargetHost := CanonicalizeHost(req.Protocols[0].Host)
	nicName, localIP, nicErr := ssh.ResolvePhysicalNICIP(req.PreferredNIC, firstTargetHost)
	if nicErr == nil && localIP != nil {
		out.PhysicalNicName = nicName
		out.PhysicalLocalIP = localIP.String()
		out.TunBypassVerified = true
	} else {
		out.Error = fmt.Sprintf("physical NIC bind unavailable: %v", nicErr)
	}

	bestProto := ""
	bestScore := -1.0
	for _, rawTgt := range req.Protocols {
		tgt, secretRef, rerr := resolveProtocolTargetSecrets(runCtx, v, rawTgt)
		if rerr != nil {
			res := SpeedtestProtocolResult{
				Protocol: strings.ToLower(strings.TrimSpace(rawTgt.Protocol)),
				Host:     CanonicalizeHost(rawTgt.Host),
				Port:     rawTgt.Port,
				TTFBMs:   -1,
				Error:    scrubSpeedtestError(v, rerr.Error()),
			}
			out.Results = append(out.Results, res)
			continue
		}

		// Zero in-memory credentials once this protocol pass & URI build complete.
		func() {
			defer func() {
				tgt.UUID = ""
				tgt.Password = ""
			}()

			if !canBuildSingBoxOutbound(tgt) {
				res := SpeedtestProtocolResult{
					Protocol: tgt.Protocol,
					Host:     tgt.Host,
					Port:     tgt.Port,
					TTFBMs:   -1,
					Error:    fmt.Sprintf("incomplete %s credentials or endpoint parameters for sing-box outbound", tgt.Protocol),
				}
				out.Results = append(out.Results, res)
				return
			}

			var res SpeedtestProtocolResult
			if customRunner != nil {
				res = customRunner(runCtx, nicName, localIP, tgt, probeURL, maxBytes, streams)
			} else {
				res = runIsolatedSingBoxPass(runCtx, singBoxBin, nicName, localIP, tgt, probeURL, maxBytes, streams)
			}
			normalizeProtocolResultFields(&res, tgt)
			res.Error = scrubSpeedtestError(v, res.Error)

			if res.Reachable {
				score := scoreProtocolResult(res)
				if score > bestScore {
					bestScore = score
					bestProto = res.Protocol
				}
			}

			nodeName := strings.TrimSpace(tgt.NodeName)
			if nodeName == "" {
				nodeName = strings.TrimSpace(req.HostName)
			}
			if nodeName == "" {
				nodeName = tgt.Host
			}
			shareURI, redactedURI := buildProtocolShareURIs(tgt, nodeName)

			out.Results = append(out.Results, res)
			out.ShareNodes = append(out.ShareNodes, ManagedSpeedtestShareNode{
				Protocol:         res.Protocol,
				Name:             formatProtocolNodeLabel(nodeName, res.Protocol),
				Host:             res.Host,
				Port:             res.Port,
				SecretRef:        secretRef,
				ShareURI:         shareURI,
				RedactedURI:      redactedURI,
				QRPayload:        shareURI,
				Reachable:        res.Reachable,
				TTFBMs:           res.TTFBMs,
				SingleStreamMbps: res.SingleStreamMbps,
				ConcurrentMbps:   res.ConcurrentMbps,
				Error:            res.Error,
			})
		}()
	}

	if bestProto != "" {
		out.RecommendedProto = bestProto
		for i := range out.Results {
			if out.Results[i].Protocol == bestProto && out.Results[i].Reachable {
				out.Results[i].Recommended = true
				break
			}
		}
		for i := range out.ShareNodes {
			if out.ShareNodes[i].Protocol == bestProto && out.ShareNodes[i].Reachable {
				out.ShareNodes[i].Recommended = true
				out.RecommendedURI = out.ShareNodes[i].ShareURI
				break
			}
		}
	}

	out.Protocols = append([]SpeedtestProtocolResult(nil), out.Results...)
	out.Degraded = !out.TunBypassVerified
	out.Summary = buildSpeedtestV1Summary(out.SpeedtestV1Report)
	return out, nil
}

// RunProtocolQuickSpeedtest runs legacy Step ⑤ physical-NIC isolated quick test (preserving backward
// compatibility while checking <DataDir>/workspace/bin/sing-box first and fixing AnyTLS outbound config).
func RunProtocolQuickSpeedtest(ctx context.Context, req SpeedtestV1Request) (SpeedtestV1Report, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	report := SpeedtestV1Report{
		HostID:   strings.TrimSpace(req.HostID),
		Results:  make([]SpeedtestProtocolResult, 0, len(req.Protocols)),
		ProbedAt: now,
	}
	if len(req.Protocols) == 0 {
		report.Error = "no protocol targets supplied for speedtest"
		return report, fmt.Errorf("%s", report.Error)
	}

	probeURL, maxBytes, streams, timeoutSec, err := normalizeSpeedtestParams(req.ProbeURL, req.MaxSingleMB, req.ConcurrentStreams, req.TimeoutSec)
	if err != nil {
		report.Error = err.Error()
		return report, err
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	// Resolve local physical NIC (non-TUN) for explicit OS TUN bypass & self-proof
	firstTargetHost := CanonicalizeHost(req.Protocols[0].Host)
	nicName, localIP, nicErr := ssh.ResolvePhysicalNICIP(req.PreferredNIC, firstTargetHost)
	if nicErr == nil && localIP != nil {
		report.PhysicalNicName = nicName
		report.PhysicalLocalIP = localIP.String()
		report.TunBypassVerified = true
	} else {
		report.Error = fmt.Sprintf("physical NIC bind unavailable: %v", nicErr)
	}

	speedtestRunnerMu.RLock()
	customRunner := speedtestRunnerFn
	speedtestRunnerMu.RUnlock()

	singBoxBin := ""
	if customRunner != nil {
		report.RunnerMode = "mock"
	} else if bin := findLocalSingBoxBinary(req.DataDir); bin != "" {
		singBoxBin = bin
		report.RunnerMode = "sing-box-isolated"
	} else {
		report.RunnerMode = "tcp-direct-fallback"
	}

	bestProto := ""
	bestScore := -1.0
	for _, tgt := range req.Protocols {
		tgt.Protocol = strings.ToLower(strings.TrimSpace(tgt.Protocol))
		if tgt.Protocol == "" {
			tgt.Protocol = "vless"
		}
		tgt.Host = CanonicalizeHost(tgt.Host)

		var res SpeedtestProtocolResult
		switch {
		case customRunner != nil:
			res = customRunner(runCtx, nicName, localIP, tgt, probeURL, maxBytes, streams)
		case singBoxBin != "" && canBuildSingBoxOutbound(tgt):
			res = runIsolatedSingBoxPass(runCtx, singBoxBin, nicName, localIP, tgt, probeURL, maxBytes, streams)
		default:
			res = runDirectTCPFallbackPass(runCtx, localIP, tgt)
		}

		normalizeProtocolResultFields(&res, tgt)
		if res.Reachable {
			score := scoreProtocolResult(res)
			if score > bestScore {
				bestScore = score
				bestProto = res.Protocol
			}
		}
		report.Results = append(report.Results, res)
	}

	if bestProto != "" {
		report.RecommendedProto = bestProto
		for i := range report.Results {
			if report.Results[i].Protocol == bestProto && report.Results[i].Reachable {
				report.Results[i].Recommended = true
				break
			}
		}
	}

	report.Protocols = append([]SpeedtestProtocolResult(nil), report.Results...)
	report.TestedAt = now
	report.Degraded = report.RunnerMode == "tcp-direct-fallback" || !report.TunBypassVerified
	if report.RunnerMode == "tcp-direct-fallback" {
		report.Note = "local sing-box binary not found; fell back to physical-NIC direct TCP timing"
	}
	report.Summary = buildSpeedtestV1Summary(report)
	return report, nil
}

func normalizeSpeedtestParams(rawURL string, maxMB, streams, timeoutSec int) (string, int64, int, int, error) {
	probeURL := strings.TrimSpace(rawURL)
	if probeURL == "" {
		probeURL = defaultSpeedtestV1URL
	}
	if _, verr := validateProbeURL(probeURL); verr != nil {
		return "", 0, 0, 0, verr
	}
	if u, perr := url.Parse(probeURL); perr == nil {
		if ip := net.ParseIP(strings.Trim(u.Hostname(), "[]")); ip != nil {
			if !(allowLoopbackCFSMForTest.Load() && ip.IsLoopback()) && netsec.IsDisallowedIP(ip) {
				return "", 0, 0, 0, fmt.Errorf("SSRF guard blocked speedtest probeUrl IP %s", ip.String())
			}
		}
	}
	if maxMB <= 0 || maxMB > 32 {
		maxMB = defaultSpeedtestV1MaxSingle
	}
	if streams <= 0 || streams > 6 {
		streams = defaultSpeedtestV1Streams
	}
	if timeoutSec <= 0 || timeoutSec > 90 {
		timeoutSec = defaultSpeedtestV1TimeoutSec
	}
	return probeURL, int64(maxMB) * 1024 * 1024, streams, timeoutSec, nil
}

func normalizeProtocolResultFields(res *SpeedtestProtocolResult, tgt SpeedtestProtocolTarget) {
	if res.Protocol == "" {
		res.Protocol = tgt.Protocol
	}
	if res.Host == "" {
		res.Host = tgt.Host
	}
	if res.Port == 0 {
		res.Port = tgt.Port
	}
	if res.SingleMbps == 0 && res.SingleStreamMbps > 0 {
		res.SingleMbps = res.SingleStreamMbps
	} else if res.SingleStreamMbps == 0 && res.SingleMbps > 0 {
		res.SingleStreamMbps = res.SingleMbps
	}
	if res.MultiMbps == 0 && res.ConcurrentMbps > 0 {
		res.MultiMbps = res.ConcurrentMbps
	} else if res.ConcurrentMbps == 0 && res.MultiMbps > 0 {
		res.ConcurrentMbps = res.MultiMbps
	}
}

func scoreProtocolResult(res SpeedtestProtocolResult) float64 {
	// Favor VLESS Vision slightly on tie to prevent evening single-stream jitter
	score := res.ConcurrentMbps + res.SingleStreamMbps*0.5
	if score == 0 && res.TTFBMs > 0 {
		score = 1000.0 / float64(res.TTFBMs)
	}
	if res.Protocol == "vless" {
		score += 0.5
	}
	return score
}

func resolveProtocolTargetSecrets(ctx context.Context, v *vault.Vault, in SpeedtestProtocolTarget) (SpeedtestProtocolTarget, string, error) {
	tgt := in
	tgt.Protocol = strings.ToLower(strings.TrimSpace(tgt.Protocol))
	if tgt.Protocol == "" {
		tgt.Protocol = "vless"
	}
	tgt.Host = CanonicalizeHost(tgt.Host)
	secretRef := ""

	switch tgt.Protocol {
	case "vless":
		if ref := strings.TrimSpace(tgt.UUIDSecretRef); ref != "" {
			if v == nil {
				return tgt, ref, errors.New("vault unavailable to resolve vless uuidSecretRef")
			}
			p, _, err := v.Resolve(ctx, ref)
			if err != nil {
				return tgt, ref, fmt.Errorf("resolve vless uuidSecretRef: %w", err)
			}
			tgt.UUID = strings.TrimSpace(p.Secret)
			secretRef = ref
		}
	case "anytls":
		if ref := strings.TrimSpace(tgt.PasswordSecretRef); ref != "" {
			if v == nil {
				return tgt, ref, errors.New("vault unavailable to resolve anytls passwordSecretRef")
			}
			p, _, err := v.Resolve(ctx, ref)
			if err != nil {
				return tgt, ref, fmt.Errorf("resolve anytls passwordSecretRef: %w", err)
			}
			tgt.Password = strings.TrimSpace(p.Secret)
			secretRef = ref
		}
	}
	return tgt, secretRef, nil
}

func scrubSpeedtestError(v *vault.Vault, msg string) string {
	if msg == "" {
		return ""
	}
	if v != nil {
		return v.ScrubText(msg)
	}
	var nilV *vault.Vault
	return nilV.ScrubText(msg)
}

func formatProtocolNodeLabel(nodeName, protocol string) string {
	if strings.EqualFold(protocol, "anytls") {
		return nodeName + "-AnyTLS"
	}
	return nodeName + "-VLESS"
}

func buildProtocolShareURIs(tgt SpeedtestProtocolTarget, nodeName string) (fullURI, redactedURI string) {
	hostForURI := tgt.Host
	if strings.Contains(hostForURI, ":") && !strings.HasPrefix(hostForURI, "[") {
		hostForURI = "[" + hostForURI + "]"
	}
	sni := strings.TrimSpace(tgt.ServerName)
	if sni == "" {
		sni = DefaultRealityServer
	}

	switch tgt.Protocol {
	case "vless":
		q := url.Values{}
		q.Set("encryption", "none")
		q.Set("flow", "xtls-rprx-vision")
		q.Set("security", "reality")
		q.Set("sni", sni)
		q.Set("fp", "chrome")
		if pbk := strings.TrimSpace(tgt.RealityPublicKey); pbk != "" {
			q.Set("pbk", pbk)
		}
		if sid := strings.TrimSpace(tgt.RealityShortID); sid != "" {
			q.Set("sid", sid)
		}
		q.Set("type", "tcp")
		frag := url.PathEscape(formatProtocolNodeLabel(nodeName, "vless"))
		fullURI = fmt.Sprintf("vless://%s@%s:%d?%s#%s", url.PathEscape(strings.TrimSpace(tgt.UUID)), hostForURI, tgt.Port, q.Encode(), frag)
		redactedURI = fmt.Sprintf("vless://%s@%s:%d?%s#%s", "[REDACTED]", hostForURI, tgt.Port, q.Encode(), frag)
	case "anytls":
		q := url.Values{}
		q.Set("sni", sni)
		q.Set("fp", "chrome")
		pbk := strings.TrimSpace(tgt.RealityPublicKey)
		sid := strings.TrimSpace(tgt.RealityShortID)
		if pbk != "" && sid != "" {
			q.Set("pbk", pbk)
			q.Set("sid", sid)
			q.Set("insecure", "0")
		} else if tgt.Insecure {
			q.Set("insecure", "1")
		} else {
			q.Set("insecure", "0")
		}
		frag := url.PathEscape(formatProtocolNodeLabel(nodeName, "anytls"))
		fullURI = fmt.Sprintf("anytls://%s@%s:%d?%s#%s", url.PathEscape(strings.TrimSpace(tgt.Password)), hostForURI, tgt.Port, q.Encode(), frag)
		redactedURI = fmt.Sprintf("anytls://%s@%s:%d?%s#%s", "[REDACTED]", hostForURI, tgt.Port, q.Encode(), frag)
	}
	return fullURI, redactedURI
}

func findLocalSingBoxBinary(dataDir string) string {
	p, _ := findLocalSingBoxBinaryWithSource(dataDir)
	return p
}

func findLocalSingBoxBinaryWithSource(dataDir string) (string, string) {
	if custom := strings.TrimSpace(os.Getenv("ROUTEHELM_SINGBOX_BIN")); custom != "" {
		if st, err := os.Stat(custom); err == nil && !st.IsDir() {
			return custom, "env"
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		managed := ManagedSingBoxPath(dataDir)
		if st, err := os.Stat(managed); err == nil && !st.IsDir() {
			return managed, "managed"
		}
	}
	if p, err := exec.LookPath("sing-box"); err == nil && p != "" {
		return p, "path"
	}
	return "", "missing"
}

func canBuildSingBoxOutbound(t SpeedtestProtocolTarget) bool {
	if t.Host == "" || t.Port <= 0 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(t.Protocol)) {
	case "vless":
		return strings.TrimSpace(t.UUID) != "" &&
			strings.TrimSpace(t.RealityPublicKey) != "" &&
			strings.TrimSpace(t.RealityShortID) != ""
	case "anytls":
		return strings.TrimSpace(t.Password) != ""
	default:
		return false
	}
}

// buildSingBoxOutbound constructs the sing-box 1.12+ / 1.14.3 outbound config for VLESS-Reality or AnyTLS.
// AnyTLS supports both AnyTLS+REALITY (when RealityPublicKey & RealityShortID are provided) and standard TLS.
func buildSingBoxOutbound(tgt SpeedtestProtocolTarget, nicName string, localIP net.IP) map[string]any {
	proto := strings.ToLower(strings.TrimSpace(tgt.Protocol))
	sni := strings.TrimSpace(tgt.ServerName)
	if sni == "" {
		sni = DefaultRealityServer
	}

	tlsCfg := map[string]any{
		"enabled":     true,
		"server_name": sni,
		"utls":        map[string]any{"enabled": true, "fingerprint": "chrome"},
	}
	outbound := map[string]any{
		"type":        proto,
		"tag":         "probe-out",
		"server":      tgt.Host,
		"server_port": tgt.Port,
		"tls":         tlsCfg,
	}
	if proto == "vless" {
		tlsCfg["reality"] = map[string]any{
			"enabled":    true,
			"public_key": strings.TrimSpace(tgt.RealityPublicKey),
			"short_id":   strings.TrimSpace(tgt.RealityShortID),
		}
		outbound["uuid"] = strings.TrimSpace(tgt.UUID)
		outbound["flow"] = "xtls-rprx-vision"
	} else if proto == "anytls" {
		pbk := strings.TrimSpace(tgt.RealityPublicKey)
		sid := strings.TrimSpace(tgt.RealityShortID)
		if pbk != "" && sid != "" {
			tlsCfg["reality"] = map[string]any{
				"enabled":    true,
				"public_key": pbk,
				"short_id":   sid,
			}
		} else if tgt.Insecure {
			tlsCfg["insecure"] = true
		}
		outbound["password"] = strings.TrimSpace(tgt.Password)
	}

	// Explicitly bind outbound to physical NIC / local physical IP to bypass OS TUN!
	if localIP != nil {
		if localIP.To4() != nil {
			outbound["inet4_bind_address"] = localIP.To4().String()
		} else {
			outbound["inet6_bind_address"] = localIP.String()
		}
	}
	if nicName != "" {
		outbound["bind_interface"] = nicName
	}
	return outbound
}

func runIsolatedSingBoxPass(
	ctx context.Context,
	binPath string,
	nicName string,
	localIP net.IP,
	tgt SpeedtestProtocolTarget,
	probeURL string,
	maxBytes int64,
	streams int,
) SpeedtestProtocolResult {
	res := SpeedtestProtocolResult{
		Protocol: tgt.Protocol,
		Host:     tgt.Host,
		Port:     tgt.Port,
		TTFBMs:   -1,
	}

	// Reserve an ephemeral localhost port for isolated SOCKS5 inbound
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		res.Error = fmt.Sprintf("allocate ephemeral socks port: %v", err)
		return res
	}
	socksPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	outbound := buildSingBoxOutbound(tgt, nicName, localIP)
	sbCfg := map[string]any{
		"log": map[string]any{"level": "error"},
		"inbounds": []map[string]any{
			{
				"type":        "socks",
				"tag":         "socks-in",
				"listen":      "127.0.0.1",
				"listen_port": socksPort,
			},
		},
		"outbounds": []map[string]any{outbound},
	}

	tmpFile, err := os.CreateTemp("", "rh-speedtest-sb-*.json")
	if err != nil {
		res.Error = fmt.Sprintf("create temp sing-box config: %v", err)
		return res
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	_ = os.Chmod(tmpPath, 0o600)
	cfgBytes, _ := json.Marshal(sbCfg)
	if _, err := tmpFile.Write(cfgBytes); err != nil {
		_ = tmpFile.Close()
		res.Error = fmt.Sprintf("write temp sing-box config: %v", err)
		return res
	}
	_ = tmpFile.Close()

	procCtx, procCancel := context.WithCancel(ctx)
	defer procCancel()
	cmd := exec.CommandContext(procCtx, binPath, "run", "-c", tmpPath)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		res.Error = fmt.Sprintf("start isolated sing-box: %v", err)
		return res
	}
	defer func() {
		procCancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	// Wait up to 2.5s for ephemeral SOCKS5 listener
	socksAddr := fmt.Sprintf("127.0.0.1:%d", socksPort)
	ready := false
	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if c, derr := net.DialTimeout("tcp", socksAddr, 120*time.Millisecond); derr == nil {
			_ = c.Close()
			ready = true
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !ready {
		detail := strings.TrimSpace(stderrBuf.String())
		if len(detail) > 240 {
			detail = detail[:240]
		}
		if detail != "" {
			res.Error = fmt.Sprintf("isolated sing-box socks inbound failed to start: %s", detail)
		} else {
			res.Error = "isolated sing-box socks inbound failed to start"
		}
		return res
	}

	proxyURL, _ := url.Parse("socks5://" + socksAddr)
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 8 * time.Second,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 14 * time.Second}

	probeCandidates := []string{probeURL}
	if probeURL == defaultSpeedtestV1URL {
		probeCandidates = append(probeCandidates, "https://cachefly.cachefly.net/10mb.test")
	}

	// Single-stream bounded pass (TTFB + throughput) with fallback mirror when using default URL
	activeProbeURL := probeURL
	var (
		t0      time.Time
		ttfb    int
		nBytes  int64
		elapsed float64
		lastErr error
	)
	for _, candURL := range probeCandidates {
		t0 = time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, candURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		ttfb = int(time.Since(t0).Milliseconds())
		if ttfb < 1 {
			ttfb = 1
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("speedtest endpoint %s returned HTTP %d", candURL, resp.StatusCode)
			continue
		}
		var readErr error
		nBytes, readErr = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBytes))
		_ = resp.Body.Close()
		elapsed = time.Since(t0).Seconds()
		if readErr != nil && nBytes == 0 {
			lastErr = readErr
			continue
		}
		if nBytes > 0 {
			activeProbeURL = candURL
			lastErr = nil
			break
		}
		lastErr = fmt.Errorf("speedtest endpoint %s returned 0 bytes", candURL)
	}
	if lastErr != nil {
		res.Error = lastErr.Error()
		return res
	}
	res.Reachable = true
	res.TTFBMs = ttfb
	if elapsed > 0 && nBytes > 0 {
		res.SingleStreamMbps = round1(float64(nBytes*8) / elapsed / 1_000_000.0)
	}

	// Lightweight concurrent pass (bounded per-stream slice)
	perStreamCap := maxBytes / int64(streams)
	if perStreamCap < 256*1024 {
		perStreamCap = 256 * 1024
	}
	cStart := time.Now()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var totalBytes int64
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			creq, cerr := http.NewRequestWithContext(ctx, http.MethodGet, activeProbeURL, nil)
			if cerr != nil {
				return
			}
			cresp, cerr := client.Do(creq)
			if cerr != nil {
				return
			}
			if cresp.StatusCode < 200 || cresp.StatusCode >= 300 {
				_ = cresp.Body.Close()
				return
			}
			bn, _ := io.Copy(io.Discard, io.LimitReader(cresp.Body, perStreamCap))
			_ = cresp.Body.Close()
			mu.Lock()
			totalBytes += bn
			mu.Unlock()
		}()
	}
	wg.Wait()
	cElapsed := time.Since(cStart).Seconds()
	if cElapsed > 0 && totalBytes > 0 {
		res.ConcurrentMbps = round1(float64(totalBytes*8) / cElapsed / 1_000_000.0)
	}
	return res
}

func runDirectTCPFallbackPass(ctx context.Context, localIP net.IP, tgt SpeedtestProtocolTarget) SpeedtestProtocolResult {
	res := SpeedtestProtocolResult{
		Protocol: tgt.Protocol,
		Host:     tgt.Host,
		Port:     tgt.Port,
		TTFBMs:   -1,
	}
	if tgt.Host == "" || tgt.Port <= 0 {
		res.Error = "invalid protocol target host/port"
		return res
	}
	addr := net.JoinHostPort(tgt.Host, fmt.Sprintf("%d", tgt.Port))
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	network := "tcp"
	if localIP != nil {
		// Only bind non-loopback localIP when dialing non-loopback targets
		tip := net.ParseIP(strings.Trim(tgt.Host, "[]"))
		if tip == nil || !tip.IsLoopback() {
			dialer.LocalAddr = &net.TCPAddr{IP: localIP}
			if localIP.To4() != nil {
				network = "tcp4"
			} else {
				network = "tcp6"
			}
		}
	}
	start := time.Now()
	conn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	_ = conn.Close()
	ms := int(time.Since(start).Milliseconds())
	if ms < 1 {
		ms = 1
	}
	res.Reachable = true
	res.TTFBMs = ms
	return res
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func buildSpeedtestV1Summary(rep SpeedtestV1Report) string {
	nicTag := "direct"
	if rep.PhysicalNicName != "" {
		nicTag = fmt.Sprintf("%s/%s", rep.PhysicalNicName, rep.PhysicalLocalIP)
	}
	parts := make([]string, 0, len(rep.Results))
	for _, r := range rep.Results {
		if !r.Reachable {
			parts = append(parts, fmt.Sprintf("%s=unreachable", strings.ToUpper(r.Protocol)))
			continue
		}
		if r.ConcurrentMbps > 0 {
			parts = append(parts, fmt.Sprintf("%s=%dms/%.1fMbps", strings.ToUpper(r.Protocol), r.TTFBMs, r.ConcurrentMbps))
		} else if r.SingleStreamMbps > 0 {
			parts = append(parts, fmt.Sprintf("%s=%dms/%.1fMbps", strings.ToUpper(r.Protocol), r.TTFBMs, r.SingleStreamMbps))
		} else {
			parts = append(parts, fmt.Sprintf("%s=%dms", strings.ToUpper(r.Protocol), r.TTFBMs))
		}
	}
	return fmt.Sprintf("[%s | %s] %s", rep.RunnerMode, nicTag, strings.Join(parts, ", "))
}

// SpeedtestRowsForArtifact converts SpeedtestV1Report into flow/workflow metrics_table rows.
func SpeedtestRowsForArtifact(rep SpeedtestV1Report) []map[string]any {
	rows := make([]map[string]any, 0, len(rep.Results))
	for _, r := range rep.Results {
		rows = append(rows, map[string]any{
			"protocol":         strings.ToUpper(r.Protocol),
			"port":             r.Port,
			"reachable":        r.Reachable,
			"ttfbMs":           r.TTFBMs,
			"singleStreamMbps": r.SingleStreamMbps,
			"concurrentMbps":   r.ConcurrentMbps,
			"physicalNic":      rep.PhysicalNicName,
			"recommended":      r.Recommended,
			"error":            r.Error,
		})
	}
	return rows
}
