package probe

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"

	"routehelm/internal/store"
)

func TestProbeURLAndIPInjectionGuards(t *testing.T) {
	badURLs := []string{
		"",
		"file:///etc/passwd",
		"http://example.com/a b",
		"https://example.com/$(whoami)",
		"https://example.com/ok\nrm -rf /",
		"javascript:alert(1)",
	}
	for _, u := range badURLs {
		if _, err := validateProbeURL(u); err == nil {
			t.Errorf("expected validateProbeURL(%q) to fail", u)
		}
	}
	goodURLs := []string{
		"https://scamalytics.com/ip/1.2.3.4",
		"http://127.0.0.1:8080/ip/1.2.3.4",
	}
	for _, u := range goodURLs {
		if _, err := validateProbeURL(u); err != nil {
			t.Errorf("expected validateProbeURL(%q) to succeed, got %v", u, err)
		}
	}

	// ProbeFraudScore must reject non-IP payloads BEFORE touching SSH!
	for _, badIP := range []string{"1.2.3.4'; id; '", "$(whoami)", "1.2.3.4`id`", "not-an-ip"} {
		res := ProbeFraudScore(context.Background(), nil, badIP)
		if res.Error == "" || res.RiskLevel != "unknown" {
			t.Errorf("expected ProbeFraudScore(%q) to return error without dialing SSH, got %+v", badIP, res)
		}
	}
}

func TestIPv6CanonicalizationOptionalValidationAndUnlockHeuristics(t *testing.T) {
	// 1. IPv6 canonicalization
	if got := CanonicalizeHost("[2001:0db8::0001]"); got != "2001:db8::1" {
		t.Fatalf("expected canonical IPv6 2001:db8::1, got %q", got)
	}
	if err := ValidateHostTarget("[2001:db8::1]", 22); err != nil {
		t.Fatalf("expected bracketed IPv6 accepted at ingress, got %v", err)
	}
	if err := ValidateHostTarget("[2001:db8::1", 22); err == nil {
		t.Fatalf("expected unbalanced bracket IPv6 rejected")
	}

	// 2. Optional field validation
	if err := ValidateHostOptionalFields("2026-02-31", 100); err == nil {
		t.Fatalf("expected impossible calendar date 2026-02-31 rejected")
	}
	if err := ValidateHostOptionalFields("2026-12-31", -5); err == nil {
		t.Fatalf("expected negative monthlyBwGb rejected")
	}
	if err := ValidateHostOptionalFields("2026-12-31", 0); err != nil {
		t.Fatalf("expected valid date + 0 bw accepted, got %v", err)
	}

	// 3. Unlock heuristics: no false-positive on HTML "fullscreen" or ChatGPT loc=CN, Netflix 404 Blocked
	raw := "" +
		"UNLOCK|ChatGPT|HTTP_CODE=200 fl=123 loc=CN warp=off\n" +
		"UNLOCK|Netflix|HTTP_CODE=404 <html>fullscreen full-width</html>\n" +
		"UNLOCK|Claude|HTTP_CODE=403 <html>fullscreen access denied</html>\n" +
		"UNLOCK|Gemini|HTTP_CODE=200 <html><div class=\"fullscreen full-width\">ok</div></html>\n" +
		"UNLOCK|YouTube|HTTP_CODE=000 \n"
	parsed := parseUnlockLines(raw, defaultUnlockTargets)
	bySvc := map[string]UnlockStatus{}
	for _, st := range parsed {
		bySvc[st.Service] = st
	}
	if bySvc["ChatGPT"].Status != "Blocked" || bySvc["ChatGPT"].Region != "CN" {
		t.Fatalf("expected ChatGPT loc=CN -> Blocked:CN, got %+v", bySvc["ChatGPT"])
	}
	if bySvc["Netflix"].Status != "Blocked" {
		t.Fatalf("expected Netflix 404 -> Blocked, got %+v", bySvc["Netflix"])
	}
	if bySvc["Claude"].Status != "Blocked" {
		t.Fatalf("expected Claude 403 -> Blocked, got %+v", bySvc["Claude"])
	}
	if bySvc["Gemini"].Status != "Unlocked" || bySvc["Gemini"].Region == "Full" {
		t.Fatalf("expected Gemini 200 HTML 'fullscreen' NOT falsely tagged Region=Full, got %+v", bySvc["Gemini"])
	}
	if bySvc["YouTube"].Status != "Unknown" {
		t.Fatalf("expected YouTube HTTP_CODE=000 -> Unknown, got %+v", bySvc["YouTube"])
	}

	// 4. RFC1918 NAT IP must NOT populate PublicIP in HostFacts
	f := ParseHostFactsOutput("IP=10.0.0.42\nCPU_PCT=37.5\nMEM=256/1024\n")
	if f.PublicIP != "" {
		t.Fatalf("expected RFC1918 IP filtered from PublicIP, got %q", f.PublicIP)
	}
	if f.CPUUsagePct != 37.5 || f.RAMUsedMB != 256 || f.RAMTotalMB != 1024 {
		t.Fatalf("unexpected parsed facts: %+v", f)
	}
}

func TestRunHostProbeUnreachableLeavesFraudScoreUnknown(t *testing.T) {
	// Grab an ephemeral closed port on localhost so TCP dial fails immediately (no network hang).
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:        "offline-ipv6-test",
		Name:      "Offline-IPv6",
		Host:      "127.0.0.1",
		Port:      closedPort,
		Username:  "root",
		CredRef:   "vault://ssh/offline1",
		ProbeJSON: "{}",
		FactsJSON: "{}",
	}); err != nil {
		t.Fatalf("UpsertHost: %v", err)
	}

	snap, probeErr := RunHostProbe(ctx, nil, st, "offline-ipv6-test")
	if probeErr == nil {
		t.Fatalf("expected unreachable error on closed port")
	}
	if snap.Fraud.Score != -1 || snap.Fraud.RiskLevel != "unknown" {
		t.Fatalf("expected Fraud.Score=-1 & RiskLevel=unknown on failed first probe, got %+v", snap.Fraud)
	}
	rec, err := st.GetHost(ctx, "offline-ipv6-test")
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	var persisted ProbeSnapshot
	if err := json.Unmarshal([]byte(rec.ProbeJSON), &persisted); err != nil {
		t.Fatalf("unmarshal persisted ProbeJSON: %v", err)
	}
	if persisted.Fraud.Score != -1 || persisted.Fraud.RiskLevel != "unknown" {
		t.Fatalf("persisted ProbeJSON falsely stored score=%d risk=%q on unreachable host: %s", persisted.Fraud.Score, persisted.Fraud.RiskLevel, rec.ProbeJSON)
	}
}
