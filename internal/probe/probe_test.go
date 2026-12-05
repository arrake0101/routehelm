package probe_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/config"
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

func TestEmailParserTwoLinePanelTabAndPartialBackfill(t *testing.T) {
	// 1. Exact real user VPS control-panel copy-paste (two-line label/value, blank lines, timestamp expireDate, ssh command)
	userSample := strings.Join([]string{
		"带宽",
		"1000 Mbps",
		"流量",
		"9999 GB /月",
		"续费价格",
		"$ 0.35 /月",
		"到期时间",
		"2026-12-10 13:49:51",
		"用户名",
		"root",
		"",
		"密码",
		"U465465476",
		"",
		"",
		"SSH",
		"ssh root@45.207.153.189 -p 51350",
	}, "\n")

	p1 := probe.ParseMerchantEmail(userSample)
	if !p1.Valid ||
		p1.Host != "45.207.153.189" ||
		p1.Port != 51350 ||
		p1.Username != "root" ||
		p1.Password != "U465465476" ||
		p1.MonthlyBwGB != 9999 ||
		p1.ExpireDate != "2026-12-10" {
		t.Fatalf("unexpected parse of real user two-line panel sample: %+v", p1)
	}

	// 2. Tab-separated table paste & provider key aliases (including slash date and ssh -p before user@host)
	tabSample := strings.Join([]string{
		"Main IP\t203.0.113.42",
		"SSH Port\t22022",
		"登录账号\tubuntu",
		"Initial Password\tTab#Pass:2026=ok",
		"Next Due Date\t2026/08/05 00:00:00",
		"Monthly Traffic\t2 TB",
		"Region\tTokyo",
	}, "\n")
	p2 := probe.ParseMerchantEmail(tabSample)
	if !p2.Valid ||
		p2.Host != "203.0.113.42" ||
		p2.Port != 22022 ||
		p2.Username != "ubuntu" ||
		p2.Password != "Tab#Pass:2026=ok" ||
		p2.ExpireDate != "2026-08-05" ||
		p2.MonthlyBwGB != 2000 ||
		p2.Region != "Tokyo" {
		t.Fatalf("unexpected parse of tab-separated aliases sample: %+v", p2)
	}

	// 3. SSH command with -p before user@host & Chinese aliases + special pipe in password
	aliasSample := strings.Join([]string{
		"IPv4 Address: 198.51.100.88",
		"SSH 登录密码",
		"Pipe|Colon:Eq=99!",
		"到期日期: 2027/1/9",
		"SSH: ssh -p 44321 admin@198.51.100.88",
	}, "\n")
	p3 := probe.ParseMerchantEmail(aliasSample)
	if !p3.Valid ||
		p3.Host != "198.51.100.88" ||
		p3.Port != 44321 ||
		p3.Username != "admin" ||
		p3.Password != "Pipe|Colon:Eq=99!" ||
		p3.ExpireDate != "2027-01-09" {
		t.Fatalf("unexpected parse of alias/ssh -p sample: %+v", p3)
	}

	// 4. Partial input (missing password, blank label followed by another label must NOT swallow next label as password)
	partialSample := strings.Join([]string{
		"流量",
		"5000 GB /月",
		"到期时间",
		"2026-12-10 13:49:51",
		"用户名",
		"root",
		"密码",
		"",
		"SSH",
		"ssh root@45.207.153.189 -p 51350",
	}, "\n")
	p4 := probe.ParseMerchantEmail(partialSample)
	if p4.Valid {
		t.Fatalf("expected Valid=false when password missing, got %+v", p4)
	}
	if p4.Host != "45.207.153.189" ||
		p4.Port != 51350 ||
		p4.Username != "root" ||
		p4.Password != "" ||
		p4.MonthlyBwGB != 5000 ||
		p4.ExpireDate != "2026-12-10" {
		t.Fatalf("expected all extracted fields preserved on partial match without swallowing 'SSH' as password: %+v", p4)
	}
	if len(p4.Missing) != 1 || p4.Missing[0] != "credential" {
		t.Fatalf("expected Missing=[credential], got %v", p4.Missing)
	}
}

func TestZeroWriteProbeAndCachedStalePreservation(t *testing.T) {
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

func TestEmailParserInlineMultiFieldVaultHandleAndBareTuple(t *testing.T) {
	// 1. Inline multi-field chat paste after Airlock tokenization + trailing CJK prose
	hk := probe.ParseMerchantEmail("这是我刚收的一台香港机器：\nIP: 103.214.16.9  端口: 22  root 密码: vault://ephemeral/eph_hk001，卖家说之前装过协议")
	if !hk.Valid || hk.Host != "103.214.16.9" || hk.Port != 22 || hk.Username != "root" || hk.Password != "vault://ephemeral/eph_hk001" {
		t.Fatalf("unexpected inline HK parse: %+v", hk)
	}

	// 2. Inline NAT VPS paste with port range
	nat := probe.ParseMerchantEmail("IP: 45.76.210.88  SSH端口: 51350  内网端口范围: 30100-30120\n账号: root  密码: vault://ephemeral/eph_nat02")
	if !nat.Valid || nat.Host != "45.76.210.88" || nat.Port != 51350 || nat.Username != "root" ||
		nat.Password != "vault://ephemeral/eph_nat02" || nat.NetworkMode != "nat" || nat.PortRange != "30100-30120" {
		t.Fatalf("unexpected inline NAT parse: %+v", nat)
	}

	// 3. Bare tuple paste (legacy vault://ephemeral/<id>)
	tuple := probe.ParseMerchantEmail("103.214.16.9 22022 root vault://ephemeral/eph_tuple03")
	if !tuple.Valid || tuple.Host != "103.214.16.9" || tuple.Port != 22022 || tuple.Username != "root" || tuple.Password != "vault://ephemeral/eph_tuple03" {
		t.Fatalf("unexpected bare tuple parse: %+v", tuple)
	}

	// 4. Option B semantic placeholders ({{SSH_PASSWORD_N}} / {{SSH_PRIVATE_KEY_N}}) in inline, tuple, and PEM key pastes
	semPass := probe.ParseMerchantEmail("这是我刚收的一台香港机器：\nIP: 103.214.16.9  端口: 22  root 密码: {{SSH_PASSWORD_1}}，卖家说之前装过协议")
	if !semPass.Valid || semPass.Host != "103.214.16.9" || semPass.Port != 22 || semPass.Username != "root" || semPass.Password != "{{SSH_PASSWORD_1}}" {
		t.Fatalf("unexpected Option B inline password parse: %+v", semPass)
	}

	semTuple := probe.ParseMerchantEmail("45.76.210.88:51350:root:{{SSH_PASSWORD_2}}")
	if !semTuple.Valid || semTuple.Host != "45.76.210.88" || semTuple.Port != 51350 || semTuple.Username != "root" || semTuple.Password != "{{SSH_PASSWORD_2}}" {
		t.Fatalf("unexpected Option B colon tuple parse: %+v", semTuple)
	}

	semKey := probe.ParseMerchantEmail("IP: 103.214.16.9  端口: 2222  用户名: ubuntu\n私钥: {{SSH_PRIVATE_KEY_1}}")
	if !semKey.Valid || semKey.Host != "103.214.16.9" || semKey.Port != 2222 || semKey.Username != "ubuntu" || semKey.PrivateKey != "{{SSH_PRIVATE_KEY_1}}" {
		t.Fatalf("unexpected Option B private key parse: %+v", semKey)
	}
}
