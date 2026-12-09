package flow

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"sync"
	"testing"
)

func TestParseExistingSingBoxConfigPerProtocolIsolationAndHasReusableEndpoint(t *testing.T) {
	var priv [32]byte
	if _, err := rand.Read(priv[:]); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	privB64 := base64.RawURLEncoding.EncodeToString(priv[:])

	mixedCfg := []byte(`{
	  "inbounds": [
	    {
	      "type": "vless",
	      "tag": "vless-non-vision",
	      "listen_port": 11443,
	      "users": [{ "uuid": "aaaa1111-bbbb-4ccc-8ddd-eeeeeeeeeeee" }],
	      "tls": {
	        "enabled": true,
	        "server_name": "www.apple.com",
	        "reality": {
	          "enabled": true,
	          "private_key": "` + privB64 + `",
	          "short_id": ["ab12cd34"]
	        }
	      }
	    },
	    {
	      "type": "anytls",
	      "tag": "anytls-plain-tls",
	      "listen_port": 10443,
	      "users": [{ "password": "plain-tls-password-1" }],
	      "tls": {
	        "enabled": true,
	        "server_name": "plain.example.com"
	      }
	    }
	  ]
	}`)

	parsed, err := ParseExistingSingBoxConfig(mixedCfg)
	if err != nil {
		t.Fatalf("ParseExistingSingBoxConfig(mixed): %v", err)
	}
	if !parsed.HasReusableEndpoint() {
		t.Fatalf("expected mixed config to be reusable")
	}
	if parsed.VLESSFlow != "" {
		t.Fatalf("expected empty VLESSFlow for non-vision inbound, got %q", parsed.VLESSFlow)
	}
	if !parsed.VLESSReality || parsed.VLESSPublicKey == "" || parsed.VLESSShortID != "ab12cd34" || parsed.VLESSSNI != "www.apple.com" {
		t.Fatalf("unexpected VLESS Reality fields: %+v", parsed)
	}
	if parsed.AnyTLSReality || parsed.AnyTLSPublicKey != "" || parsed.AnyTLSShortID != "" || parsed.AnyTLSSNI != "plain.example.com" {
		t.Fatalf("plain-TLS AnyTLS must not inherit VLESS Reality keys: %+v", parsed)
	}

	vlessNoReality := []byte(`{
	  "inbounds": [{
	    "type": "vless",
	    "listen_port": 443,
	    "users": [{ "uuid": "bbbb1111-cccc-4ddd-8eee-ffffffffffff" }],
	    "tls": { "enabled": true, "server_name": "example.com" }
	  }]
	}`)
	parsedNoReality, err := ParseExistingSingBoxConfig(vlessNoReality)
	if err != nil {
		t.Fatalf("ParseExistingSingBoxConfig(no-reality): %v", err)
	}
	if parsedNoReality.HasReusableEndpoint() {
		t.Fatalf("VLESS without Reality keys cannot be dialed by Step 4 and must report HasReusableEndpoint()=false")
	}

	anytlsOnly := []byte(`{
	  "inbounds": [{
	    "type": "anytls",
	    "listen_port": 8443,
	    "users": [{ "password": "only-anytls-pass" }],
	    "tls": { "enabled": true, "server_name": "anytls.example.com" }
	  }]
	}`)
	parsedAnyTLS, err := ParseExistingSingBoxConfig(anytlsOnly)
	if err != nil {
		t.Fatalf("ParseExistingSingBoxConfig(anytls-only): %v", err)
	}
	if !parsedAnyTLS.HasReusableEndpoint() {
		t.Fatalf("plain-TLS AnyTLS inbound must report HasReusableEndpoint()=true")
	}
}

func TestCancelRunsForOnlyHostCancelsSingleHostRunOnly(t *testing.T) {
	r := NewRunner(RunnerDeps{})

	ctxSingle, cancelSingle := context.WithCancel(context.Background())
	ctxMulti, cancelMulti := context.WithCancel(context.Background())
	defer cancelSingle()
	defer cancelMulti()

	r.mu.Lock()
	r.activeRuns["run-single"] = &activeFlowRun{id: "run-single", hostIDs: []string{"h-del"}, cancel: cancelSingle}
	r.activeRuns["run-multi"] = &activeFlowRun{id: "run-multi", hostIDs: []string{"h-del", "h-keep"}, cancel: cancelMulti}
	r.mu.Unlock()

	if n := r.CancelRunsForOnlyHost("h-del"); n != 1 {
		t.Fatalf("expected 1 single-host run cancelled, got %d", n)
	}
	if ctxSingle.Err() == nil {
		t.Fatalf("expected single-host run context cancelled")
	}
	if ctxMulti.Err() != nil {
		t.Fatalf("expected multi-host run context untouched, got %v", ctxMulti.Err())
	}
}

type cancelTrackingHostPort struct {
	mu        sync.Mutex
	hosts     map[string]HostInfo
	cancelled []string
}

func (p *cancelTrackingHostPort) GetHost(_ context.Context, hostID string) (HostInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if h, ok := p.hosts[hostID]; ok {
		return h, nil
	}
	return HostInfo{}, ErrFlowInvalid
}
func (p *cancelTrackingHostPort) ListHosts(_ context.Context) ([]HostInfo, error) { return nil, nil }
func (p *cancelTrackingHostPort) UpdateHostFacts(_ context.Context, _ string, _ map[string]any) error {
	return nil
}
func (p *cancelTrackingHostPort) UpdateHostIPQuality(_ context.Context, _ string, _ map[string]any) error {
	return nil
}
func (p *cancelTrackingHostPort) UpsertHostAutoTags(_ context.Context, _ string, _ map[string]string) error {
	return nil
}
func (p *cancelTrackingHostPort) CancelHostProbe(hostID string) {
	p.mu.Lock()
	p.cancelled = append(p.cancelled, hostID)
	p.mu.Unlock()
}

func TestRunnerCancelsInFlightHostProbeBeforeExecute(t *testing.T) {
	repo, err := NewRepo(t.TempDir())
	if err != nil {
		t.Fatalf("NewRepo: %v", err)
	}
	if _, err := repo.CreateBlankFlow("probe-cancel-check", "Probe Cancel", "", true); err != nil {
		t.Fatalf("CreateBlankFlow: %v", err)
	}
	hp := &cancelTrackingHostPort{
		hosts: map[string]HostInfo{
			"h-probe-1": {ID: "h-probe-1", Name: "H1", Host: "203.0.113.11"},
		},
	}
	r := NewRunner(RunnerDeps{
		Repo:  repo,
		Hosts: hp,
		SSH: newMemSSHPort(func(_ context.Context, _ string, _ string, _ map[string][]byte, _ func(string, string)) (SSHExecResult, error) {
			return SSHExecResult{Stdout: "ok\n", ExitCode: 0}, nil
		}),
	})
	if _, err := r.Execute(context.Background(), RunOptions{
		Slug:    "probe-cancel-check",
		HostIDs: []string{"h-probe-1"},
	}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	hp.mu.Lock()
	got := append([]string(nil), hp.cancelled...)
	hp.mu.Unlock()
	if len(got) != 1 || got[0] != "h-probe-1" {
		t.Fatalf("expected CancelHostProbe called for h-probe-1, got %v", got)
	}
}

func TestResolveReusePublicPortAndProbeKeyParsing(t *testing.T) {
	var probe SingBoxRemoteProbe
	parseProbeKeyLines("INSTALLED=true\nRUNNING=true\nVERSION=1.14.3\nCFG=/etc/sing-box/config.json\nVLESS_PUBLIC_PORT=33260\nANYTLS_PUBLIC_PORT=24831\n", &probe)
	if !probe.Installed || !probe.Running || probe.Version != "1.14.3" {
		t.Fatalf("unexpected probe state: %+v", probe)
	}
	if probe.VLESSPublicPort != 33260 || probe.AnyTLSPublicPort != 24831 {
		t.Fatalf("expected public ports 33260/24831, got %d/%d", probe.VLESSPublicPort, probe.AnyTLSPublicPort)
	}

	if got := resolveReusePublicPort(0, 33260, 24831, 22083, 443); got != 0 {
		t.Fatalf("inactive protocol (listenPort=0) must resolve to 0, got %d", got)
	}
	if got := resolveReusePublicPort(11443, 40001, 33260, 28431, 33000); got != 40001 {
		t.Fatalf("explicit param public port should take priority, got %d", got)
	}
	if got := resolveReusePublicPort(11443, 0, 33260, 28431, 33000); got != 33260 {
		t.Fatalf("credentials.env public port should beat mapped/stored port, got %d", got)
	}
	if got := resolveReusePublicPort(11443, 0, 0, 28431, 33000); got != 28431 {
		t.Fatalf("explicit host port_range mapping should beat stored port, got %d", got)
	}
	if got := resolveReusePublicPort(11443, 0, 0, 0, 33260); got != 33260 {
		t.Fatalf("stored NAT public port should beat internal listen_port, got %d", got)
	}
	if got := resolveReusePublicPort(11443, 0, 0, 0, 0); got != 11443 {
		t.Fatalf("public-IP host should fall back to listen_port, got %d", got)
	}
}
