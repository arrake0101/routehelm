package probe_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/i18n"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func TestEmailParserValidationAndExtraction(t *testing.T) {
	raw := `
	Welcome!
	IP: 198.51.100.77
	SSH Port: 22022
	Username: root
	Password: P@ss!Secret#2026_RAW
	Plan: Tokyo KVM 2C2G | Bandwidth: 1000GB/mo
	Tag: 直连
	`
	parsed := probe.ParseMerchantEmail(raw)
	if !parsed.Valid || parsed.Host != "198.51.100.77" || parsed.Port != 22022 || parsed.Username != "root" || parsed.Password != "P@ss!Secret#2026_RAW" || parsed.MonthlyBwGB != 1000 || parsed.Role != "direct" {
		t.Fatalf("unexpected ParseMerchantEmail result: %+v", parsed)
	}

	bad := probe.ParseMerchantEmail("Thank you for your order #9912")
	if bad.Valid || len(bad.Missing) == 0 {
		t.Fatalf("expected invalid extraction on gibberish email, got %+v", bad)
	}

	if err := probe.ValidateHostTarget("not a valid host!!", 22); err == nil {
		t.Fatalf("expected invalid hostname error")
	}
	if err := probe.ValidateHostTarget("127.0.0.1", 65536); err == nil {
		t.Fatalf("expected out-of-range port error")
	}

	// Regression: From:/Support: email headers must not hijack Host/Username before IP:
	withHeaders := strings.Join([]string{
		"From: support@provider.com",
		"Support: billing@provider.com",
		"Reply-To: noreply@provider.com",
		"IP: 198.51.100.77",
		"Port: 2222",
		"Username: root",
		"Password: HeaderSafePassword!99",
	}, "\n")
	hp := probe.ParseMerchantEmail(withHeaders)
	if !hp.Valid || hp.Host != "198.51.100.77" || hp.Port != 2222 || hp.Username != "root" {
		t.Fatalf("From:/Support: header hijacked ParseMerchantEmail: %+v", hp)
	}
}

func TestZeroWriteProbeCachedStaleAndBilingualRefundEvidence(t *testing.T) {
	ctx := context.Background()
	srv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	httpProbeSrv := httptest.NewServer(srv.ProbeHTTPHandler())
	defer httpProbeSrv.Close()
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", httpProbeSrv.URL+"/ip/{ip}")

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	cfgMgr, _ := config.NewManager(filepath.Join(dir, "settings.json"))
	eng, err := i18n.NewEngine(filepath.Join(dir, "locales"), nil)
	if err != nil {
		t.Fatalf("i18n.NewEngine: %v", err)
	}

	pwMeta, _ := v.Store(ctx, vault.ScopeSSH, "Shared Test Pass", vault.KindSSHPassword, vault.SecretPayload{
		Secret: sshserver.DefaultTestPassword,
	})
	for _, id := range []string{"jp-tokyo-01", "lxc-nat-05", "bad-vps-04"} {
		_ = st.UpsertHost(ctx, store.HostRecord{
			ID:       id,
			Name:     id,
			Host:     "127.0.0.1",
			Port:     srv.Port(id),
			Username: "root",
			CredRef:  pwMeta.Ref,
		})
	}

	mgr := ssh.NewManager(st, v, cfgMgr, nil, nil)
	defer mgr.CloseAll()

	// 1. Zero-write probe on jp-tokyo-01
	snapJP, err := probe.RunHostProbe(ctx, mgr, st, "jp-tokyo-01")
	if err != nil {
		t.Fatalf("RunHostProbe jp-tokyo-01: %v", err)
	}
	if snapJP.Facts.Virt != "kvm" || !strings.Contains(snapJP.Facts.OS, "Debian") || snapJP.Facts.BBRStatus != "bbr + fq" {
		t.Fatalf("unexpected jp facts: %+v", snapJP.Facts)
	}
	if snapJP.Fraud.Score != 18 || len(snapJP.Unlock) != 6 {
		t.Fatalf("unexpected jp fraud/unlock: fraud=%+v unlock=%+v", snapJP.Fraud, snapJP.Unlock)
	}
	if srv.MutatingCount("jp-tokyo-01") != 0 {
		t.Fatalf("probe performed mutating op on jp-tokyo-01!")
	}

	// 2. Alpine LXC probe on lxc-nat-05
	snapLXC, err := probe.RunHostProbe(ctx, mgr, st, "lxc-nat-05")
	if err != nil {
		t.Fatalf("RunHostProbe lxc-nat-05: %v", err)
	}
	if snapLXC.Facts.Virt != "lxc" || snapLXC.Facts.PrivilegeCmd != "doas" || snapLXC.Facts.BBRStatus != "N/A (LXC)" {
		t.Fatalf("unexpected lxc facts: %+v", snapLXC.Facts)
	}

	// 3. Stale preservation when jp-tokyo-01 drops banners (100% unreachable)
	srv.SetBannerDropAll("jp-tokyo-01", true)
	staleSnap, err := probe.RunHostProbe(ctx, mgr, st, "jp-tokyo-01")
	if err == nil || !staleSnap.Stale || staleSnap.Facts.Virt != "kvm" {
		t.Fatalf("expected stale snapshot preserving kvm facts, got snap=%+v err=%v", staleSnap, err)
	}

	// 4. Refund evidence: zero-write vs mutated + en-US pure ASCII
	badHost, _ := st.GetHost(ctx, "bad-vps-04")
	evClean := probe.BuildRefundEvidence(badHost, false, "en-US", "High fraud score", eng, v)
	if !evClean.ZeroWrite || !evClean.IsPureASCII || !strings.Contains(evClean.PlainText, "Disk Writes: 0 bytes") {
		t.Fatalf("unexpected clean en-US refund evidence: %+v", evClean)
	}

	_ = st.MarkHostMutated(ctx, "bad-vps-04")
	badHostMut, _ := st.GetHost(ctx, "bad-vps-04")
	evMut := probe.BuildRefundEvidence(badHostMut, true, "en-US", "High fraud score", eng, v)
	if evMut.ZeroWrite || strings.Contains(evMut.PlainText, "0 bytes") || !evMut.IsPureASCII {
		t.Fatalf("mutated host MUST NOT emit '0 bytes': %+v", evMut)
	}

	// zh-CN refund evidence
	evZh := probe.BuildRefundEvidence(badHost, false, "zh-CN", "IP质量不达标", eng, v)
	if !strings.Contains(evZh.PlainText, "磁盘写入: 0 bytes") {
		t.Fatalf("expected zh-CN refund text, got: %s", evZh.PlainText)
	}
}

func TestScamalyticsCleanIPScoreZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ip":"1.2.3.4","score":0}`))
	}))
	defer srv.Close()
	t.Setenv("ROUTEHELM_SCAMALYTICS_URL", srv.URL+"/ip/{ip}")

	rep := probe.ProbeFraudScore(context.Background(), nil, "1.2.3.4")
	if rep.Score != 0 || rep.RiskLevel != "low" {
		t.Fatalf("expected Score=0 and RiskLevel=low for clean IP, got %+v", rep)
	}
}
