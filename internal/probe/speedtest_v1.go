package probe

import (
	"bytes"
	"context"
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
	"strings"
	"sync"
	"time"

	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/vault"
)

const (
	defaultSpeedtestV1URL        = "https://speed.cloudflare.com/__down?bytes=4194304"
	defaultSpeedtestV1MaxSingle  = 4 // MB (lightweight bounded pass)
	defaultSpeedtestV1Streams    = 3
	defaultSpeedtestV1TimeoutSec = 20
)

// SpeedtestProtocolTarget specifies one deployed protocol endpoint for local physical-NIC isolated quick test.
type SpeedtestProtocolTarget struct {
	Protocol          string `json:"protocol"` // vless | anytls | hysteria2
	Host              string `json:"host"`
	Port              int    `json:"port"`
	Flow              string `json:"flow,omitempty"`
	FlowExplicit      bool   `json:"flowExplicit,omitempty"`
	ServerName        string `json:"serverName,omitempty"`
	RealityPublicKey  string `json:"realityPublicKey,omitempty"`
	RealityShortID    string `json:"realityShortId,omitempty"`
	CertPEM           string `json:"certPem,omitempty"`
	CertSHA256        string `json:"certSha256,omitempty"`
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
	CustomSingBoxPath string                    `json:"customSingBoxPath,omitempty"`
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
	CustomSingBoxPath string                    `json:"customSingBoxPath,omitempty"`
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

// HasSpeedtestRunnerForTest reports whether a legacy v1 mock speedtest runner is installed.
func HasSpeedtestRunnerForTest() bool {
	speedtestRunnerMu.RLock()
	defer speedtestRunnerMu.RUnlock()
	return speedtestRunnerFn != nil
}

// ResolveProtocolTargetSecrets resolves Vault secret references on a protocol target into in-memory fields.
// Callers MUST clear tgt.UUID and tgt.Password once finished.
func ResolveProtocolTargetSecrets(ctx context.Context, v *vault.Vault, in SpeedtestProtocolTarget) (SpeedtestProtocolTarget, string, error) {
	return resolveProtocolTargetSecrets(ctx, v, in)
}

// CanBuildSingBoxOutbound validates whether a resolved protocol target has the required endpoint and credential fields.
func CanBuildSingBoxOutbound(t SpeedtestProtocolTarget) bool {
	return canBuildSingBoxOutbound(t)
}

// BuildIsolatedSingBoxConfigJSON builds an isolated sing-box config JSON bound to the physical NIC (bypassing OS TUN)
// and returns the config bytes plus any plaintext secrets to scrub from error/log messages.
func BuildIsolatedSingBoxConfigJSON(ctx context.Context, tgt SpeedtestProtocolTarget, socksPort int, nicName string, localIP net.IP) ([]byte, []string, error) {
	if !canBuildSingBoxOutbound(tgt) {
		return nil, nil, fmt.Errorf("incomplete %s credentials or endpoint parameters for sing-box outbound", tgt.Protocol)
	}
	resolvedIP := resolveDirectTargetHostIP(ctx, tgt.Host, localIP)
	sbCfg := buildIsolatedSingBoxConfig(tgt, socksPort, nicName, localIP, resolvedIP)
	cfgBytes, err := json.Marshal(sbCfg)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal isolated sing-box config: %w", err)
	}
	var secrets []string
	if u := strings.TrimSpace(tgt.UUID); u != "" {
		secrets = append(secrets, u)
	}
	if p := strings.TrimSpace(tgt.Password); p != "" {
		secrets = append(secrets, p)
	}
	return cfgBytes, secrets, nil
}

// BuildProtocolShareURIs renders offline share URI and redacted URI for a resolved protocol target.
func BuildProtocolShareURIs(tgt SpeedtestProtocolTarget, nodeName string) (fullURI, redactedURI string) {
	return buildProtocolShareURIs(tgt, nodeName)
}

// FormatProtocolNodeLabel returns the canonical display label ("<HostName>-<Protocol>") for a protocol node.
func FormatProtocolNodeLabel(nodeName, protocol string) string {
	return formatProtocolNodeLabel(nodeName, protocol)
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
		singBoxBin, singBoxSrc = ResolveSingBoxBinary(req.DataDir, req.CustomSingBoxPath)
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
	} else if bin, _ := ResolveSingBoxBinary(req.DataDir, req.CustomSingBoxPath); bin != "" {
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
	const vlessTieBreakerBonus = 0.5
	score := res.ConcurrentMbps + res.SingleStreamMbps*0.5
	if score == 0 && res.TTFBMs > 0 {
		score = 1000.0 / float64(res.TTFBMs)
	}
	if res.Protocol == "vless" {
		score += vlessTieBreakerBonus
	}
	return score
}

func resolveProtocolTargetSecrets(ctx context.Context, v *vault.Vault, in SpeedtestProtocolTarget) (SpeedtestProtocolTarget, string, error) {
	tgt := in
	tgt.Protocol = strings.ToLower(strings.TrimSpace(tgt.Protocol))
	if tgt.Protocol == "" {
		tgt.Protocol = "vless"
	} else if tgt.Protocol == "hy2" {
		tgt.Protocol = "hysteria2"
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
	case "anytls", "hysteria2":
		if ref := strings.TrimSpace(tgt.PasswordSecretRef); ref != "" {
			if v == nil {
				return tgt, ref, fmt.Errorf("vault unavailable to resolve %s passwordSecretRef", tgt.Protocol)
			}
			p, _, err := v.Resolve(ctx, ref)
			if err != nil {
				return tgt, ref, fmt.Errorf("resolve %s passwordSecretRef: %w", tgt.Protocol, err)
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
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "anytls":
		return nodeName + "-AnyTLS"
	case "hysteria2", "hy2":
		return nodeName + "-Hysteria2"
	default:
		return nodeName + "-VLESS"
	}
}

func splitNonEmptyPEMLines(pem string) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(pem), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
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
		flowVal := strings.TrimSpace(tgt.Flow)
		if flowVal == "" && !tgt.FlowExplicit {
			flowVal = "xtls-rprx-vision"
		}
		if flowVal != "" {
			q.Set("flow", flowVal)
		}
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
	case "hysteria2", "hy2":
		hy2SNI := strings.TrimSpace(tgt.ServerName)
		if hy2SNI == "" {
			hy2SNI = "www.bing.com"
		}
		q := url.Values{}
		q.Set("sni", hy2SNI)
		if pin := strings.TrimSpace(tgt.CertSHA256); pin != "" {
			q.Set("pinSHA256", pin)
			q.Set("insecure", "1")
		} else if tgt.Insecure || strings.TrimSpace(tgt.CertPEM) != "" {
			q.Set("insecure", "1")
		}
		frag := url.PathEscape(formatProtocolNodeLabel(nodeName, "hysteria2"))
		fullURI = fmt.Sprintf("hysteria2://%s@%s:%d?%s#%s", url.PathEscape(strings.TrimSpace(tgt.Password)), hostForURI, tgt.Port, q.Encode(), frag)
		redactedURI = fmt.Sprintf("hysteria2://%s@%s:%d?%s#%s", "[REDACTED]", hostForURI, tgt.Port, q.Encode(), frag)
	}
	return fullURI, redactedURI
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
	case "anytls", "hysteria2", "hy2":
		return strings.TrimSpace(t.Password) != ""
	default:
		return false
	}
}

// buildSingBoxOutbound constructs the sing-box 1.12+ / 1.14.3 outbound config for VLESS-Reality, AnyTLS, or Hysteria2.
// AnyTLS supports both AnyTLS+REALITY (when RealityPublicKey & RealityShortID are provided) and standard TLS.
// Hysteria2 uses native QUIC TLS (no uTLS) and pins the server's self-signed PEM certificate via tls.certificate when provided.
func buildSingBoxOutbound(tgt SpeedtestProtocolTarget, nicName string, localIP net.IP) map[string]any {
	proto := strings.ToLower(strings.TrimSpace(tgt.Protocol))
	if proto == "hy2" {
		proto = "hysteria2"
	}
	sni := strings.TrimSpace(tgt.ServerName)
	if sni == "" {
		if proto == "hysteria2" {
			sni = "www.bing.com"
		} else {
			sni = DefaultRealityServer
		}
	}

	tlsCfg := map[string]any{
		"enabled":     true,
		"server_name": sni,
	}
	if proto != "hysteria2" {
		tlsCfg["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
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
		flowVal := strings.TrimSpace(tgt.Flow)
		if flowVal == "" && !tgt.FlowExplicit {
			flowVal = "xtls-rprx-vision"
		}
		if flowVal != "" {
			outbound["flow"] = flowVal
		}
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
	} else if proto == "hysteria2" {
		if certLines := splitNonEmptyPEMLines(tgt.CertPEM); len(certLines) > 0 {
			tlsCfg["certificate"] = certLines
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

func isFakeIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	return v4 != nil && v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)
}

func resolveDirectTargetHostIP(ctx context.Context, host string, localIP net.IP) string {
	clean := CanonicalizeHost(host)
	if clean == "" {
		return ""
	}
	if ip := net.ParseIP(clean); ip != nil {
		return clean
	}
	wantV6 := localIP != nil && localIP.To4() == nil
	pickMatchingIP := func(ips []net.IPAddr) string {
		var fallback string
		for _, ipa := range ips {
			if ipa.IP == nil || isFakeIP(ipa.IP) {
				continue
			}
			isV4 := ipa.IP.To4() != nil
			if (!wantV6 && isV4) || (wantV6 && !isV4) {
				return ipa.IP.String()
			}
			if fallback == "" {
				fallback = ipa.IP.String()
			}
		}
		return fallback
	}

	if localIP != nil {
		// 1. Fast UDP/TCP DNS bound to physical NIC (strictly drops Fake-IP 198.18.0.0/15)
		hooks := activeDirectProbeHooks()
		dnsServers := hooks.udpDNSServers4
		dohEndpoints := hooks.dohEndpoints4
		if wantV6 {
			dnsServers = hooks.udpDNSServers6
			dohEndpoints = hooks.dohEndpoints6
		}
		if len(dnsServers) > 0 {
			qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			qRes := racePhysicalDNSServers(qctx, clean, localIP, wantV6, dnsServers)
			cancel()
			if len(qRes.ips) > 0 {
				return qRes.ips[0].String()
			}
		}
		// 2. Physical-NIC DoH directly to literal IP (https://223.5.5.5/resolve & https://1.1.1.1/dns-query):
		// completely immune to Windows/macOS TUN `dns-hijack: any:53` returning Fake-IP 198.18.0.0/15!
		if len(dohEndpoints) > 0 {
			qctx, cancel := context.WithTimeout(ctx, 2800*time.Millisecond)
			qRes := racePhysicalDoHEndpoints(qctx, clean, localIP, wantV6, dohEndpoints)
			cancel()
			if len(qRes.ips) > 0 {
				return qRes.ips[0].String()
			}
			// Check opposite RR family if primary family had no record
			qctxAlt, cancelAlt := context.WithTimeout(ctx, 2000*time.Millisecond)
			altRes := racePhysicalDoHEndpoints(qctxAlt, clean, localIP, !wantV6, dohEndpoints)
			cancelAlt()
			if len(altRes.ips) > 0 {
				return altRes.ips[0].String()
			}
		}
	}

	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	ips, err := net.DefaultResolver.LookupIPAddr(qctx, clean)
	cancel()
	if err == nil {
		if chosen := pickMatchingIP(ips); chosen != "" {
			return chosen
		}
	}
	return ""
}

func buildIsolatedSingBoxConfig(tgt SpeedtestProtocolTarget, socksPort int, nicName string, localIP net.IP, resolvedIP string) map[string]any {
	dialTgt := tgt
	origHost := CanonicalizeHost(tgt.Host)
	if resolvedIP != "" && net.ParseIP(origHost) == nil {
		if strings.TrimSpace(dialTgt.ServerName) == "" && (strings.EqualFold(dialTgt.Protocol, "anytls") || strings.EqualFold(dialTgt.Protocol, "hysteria2") || strings.EqualFold(dialTgt.Protocol, "hy2")) {
			dialTgt.ServerName = origHost
		}
		dialTgt.Host = resolvedIP
	}

	outbound := buildSingBoxOutbound(dialTgt, nicName, localIP)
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

	// If dialTgt.Host is still a domain name (pre-resolution fell back), attach a direct
	// physical-NIC-bound DNS server so sing-box never resolves the endpoint through OS TUN.
	if net.ParseIP(CanonicalizeHost(dialTgt.Host)) == nil {
		dnsSrv := map[string]any{
			"tag":    "dns-direct",
			"type":   "udp",
			"server": "1.1.1.1",
		}
		if localIP != nil {
			if localIP.To4() != nil {
				dnsSrv["inet4_bind_address"] = localIP.To4().String()
			} else {
				dnsSrv["server"] = "2606:4700:4700::1111"
				dnsSrv["inet6_bind_address"] = localIP.String()
			}
		}
		if nicName != "" {
			dnsSrv["bind_interface"] = nicName
		}
		outbound["domain_resolver"] = "dns-direct"
		sbCfg["dns"] = map[string]any{
			"servers": []map[string]any{
				dnsSrv,
				{"tag": "dns-local", "type": "local"},
			},
			"final": "dns-direct",
		}
	}
	return sbCfg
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

	resolvedIP := resolveDirectTargetHostIP(ctx, tgt.Host, localIP)
	sbCfg := buildIsolatedSingBoxConfig(tgt, socksPort, nicName, localIP, resolvedIP)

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
	cmd.WaitDelay = 3 * time.Second
	applyHideWindow(cmd)
	var stderrBuf lockedBuffer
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

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	const maxStderrCapture = 64 * 1024
	if b.buf.Len() < maxStderrCapture {
		rem := maxStderrCapture - b.buf.Len()
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
