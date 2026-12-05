package vault_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func openTestVaultForAirlock(t *testing.T) *vault.Vault {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	v, err := vault.OpenWithKey(st.DB(), []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	return v
}

func assertPureASCII(t *testing.T, label, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7f {
			t.Fatalf("%s must be pure 7-bit ASCII, got %q (non-ASCII byte 0x%x at %d)", label, s, s[i], i)
		}
	}
}

func TestAirlockTokenizesCJKAndInlineMultiFieldPaste(t *testing.T) {
	v := openTestVaultForAirlock(t)

	raw := "这是我刚收的一台香港机器，你帮我录入然后走标准化流程：\nIP: 103.214.16.9  端口: 22  root 密码: Hk9#mP2$vL8q，卖家说之前装过协议"
	res := v.TokenizePromptAirlock("sess-001", raw)

	if !res.HasSecrets || res.HasSuspicious {
		t.Fatalf("expected high-confidence secret hit, got %+v", res)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("expected 1 hit, got %d (%+v)", len(res.Hits), res.Hits)
	}
	if strings.Contains(res.DisplayText, "Hk9#mP2$vL8q") {
		t.Fatalf("plaintext leaked in DisplayText: %q", res.DisplayText)
	}
	if strings.Contains(res.LLMText, "Hk9#mP2$vL8q") {
		t.Fatalf("plaintext leaked in LLMText: %q", res.LLMText)
	}
	if !strings.Contains(res.DisplayText, "••••••••") {
		t.Fatalf("expected •••••••• mask in DisplayText, got %q", res.DisplayText)
	}
	if !strings.Contains(res.DisplayText, "103.214.16.9") || !strings.Contains(res.DisplayText, "22") || !strings.Contains(res.DisplayText, "root") {
		t.Fatalf("IP, port, and username must NEVER be redacted: %q", res.DisplayText)
	}
	if !strings.Contains(res.DisplayText, "，卖家说之前装过协议") {
		t.Fatalf("CJK clause after password was swallowed: %q", res.DisplayText)
	}

	hit := res.Hits[0]
	if hit.Hint != "Hk****8q" {
		t.Fatalf("expected pure-ASCII Hint Hk****8q, got %q", hit.Hint)
	}
	assertPureASCII(t, "AirlockHit.Hint", hit.Hint)

	if hit.Placeholder != "{{SSH_PASSWORD_1}}" || !strings.Contains(res.LLMText, "{{SSH_PASSWORD_1}}") {
		t.Fatalf("expected Option B placeholder {{SSH_PASSWORD_1}} in LLMText, got placeholder=%q llm=%q", hit.Placeholder, res.LLMText)
	}

	// Verify session-scoped Vault decryption returns the exact trimmed password (without "，卖家说...").
	secret, kind, promotedRef, err := v.ResolveAirlockPlaceholder("sess-001", "{{SSH_PASSWORD_1}}")
	if err != nil {
		t.Fatalf("ResolveAirlockPlaceholder: %v", err)
	}
	if secret != "Hk9#mP2$vL8q" || kind != vault.KindSSHPassword || promotedRef != "" {
		t.Fatalf("unexpected resolved airlock secret: secret=%q kind=%q promoted=%q", secret, kind, promotedRef)
	}

	// Identical secret pasted again in the SAME session MUST reuse {{SSH_PASSWORD_1}}!
	resAgain := v.TokenizePromptAirlock("sess-001", "密码: Hk9#mP2$vL8q")
	if !resAgain.HasSecrets || resAgain.LLMText != "密码: {{SSH_PASSWORD_1}}" {
		t.Fatalf("expected identical secret in same session to reuse {{SSH_PASSWORD_1}}, got %+v", resAgain)
	}

	// ScrubText MUST preserve Option B placeholders & •••••••• while still scrubbing raw plaintext!
	if got := v.ScrubText(res.LLMText); got != res.LLMText {
		t.Fatalf("ScrubText corrupted Option B placeholder in CJK prompt:\nwant: %q\ngot:  %q", res.LLMText, got)
	}
	if got := v.ScrubText(res.DisplayText); got != res.DisplayText {
		t.Fatalf("ScrubText corrupted •••••••• display mask:\nwant: %q\ngot:  %q", res.DisplayText, got)
	}
	if got := v.ScrubText("leaked Hk9#mP2$vL8q in egress"); strings.Contains(got, "Hk9#mP2$vL8q") {
		t.Fatalf("ScrubText failed to scrub registered airlock plaintext: %q", got)
	}
	if got := v.ScrubText("ssh://root:{{SSH_PASSWORD_1}}@103.214.16.9:22"); got != "ssh://root:{{SSH_PASSWORD_1}}@103.214.16.9:22" {
		t.Fatalf("ScrubText corrupted URL placeholder: %q", got)
	}
}

func TestAirlockSemanticKindsSessionIsolationPromotionAndCleanup(t *testing.T) {
	ctx := context.Background()
	v := openTestVaultForAirlock(t)

	pemKey := "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAAB3NzaC1yc2EAAAADAQABAAABAQTestKeyBodyLine1234567890\n-----END OPENSSH PRIVATE KEY-----"
	raw := strings.Join([]string{
		"Host 1: 103.214.16.9 22 root PassOne#2026",
		"Host 2: sshpass -p 'PassTwo!9988' ssh root@45.76.210.88",
		"Private Key:",
		pemKey,
		"API Token: sk-proj-abcdefghijklmnop1234567890",
	}, "\n")

	res := v.TokenizePromptAirlock("sess-A", raw)
	if !res.HasSecrets || len(res.Hits) != 4 {
		t.Fatalf("expected 4 distinct semantic placeholders, got %d: %+v", len(res.Hits), res.Hits)
	}
	for _, want := range []string{"{{SSH_PASSWORD_1}}", "{{SSH_PASSWORD_2}}", "{{SSH_PRIVATE_KEY_1}}", "{{SECRET_TOKEN_1}}"} {
		if !strings.Contains(res.LLMText, want) {
			t.Fatalf("expected %s in LLMText, got %q", want, res.LLMText)
		}
	}
	for _, h := range res.Hits {
		assertPureASCII(t, "hit.Hint", h.Hint)
	}

	// Session B isolation: Session B cannot access Session A's placeholders and gets its own {{SSH_PASSWORD_1}}.
	if _, _, _, err := v.ResolveAirlockPlaceholder("sess-B", "{{SSH_PASSWORD_1}}"); !errors.Is(err, vault.ErrEphemeralScopeForbidden) {
		t.Fatalf("expected ErrEphemeralScopeForbidden for cross-session lookup, got %v", err)
	}
	resB := v.TokenizePromptAirlock("sess-B", "root 密码: SessionBPass#77")
	if resB.LLMText != "root 密码: {{SSH_PASSWORD_1}}" {
		t.Fatalf("expected isolated {{SSH_PASSWORD_1}} for sess-B, got %q", resB.LLMText)
	}
	secA, _, _, err := v.ResolveAirlockPlaceholder("sess-A", "{{SSH_PASSWORD_1}}")
	if err != nil || secA != "PassOne#2026" {
		t.Fatalf("sess-A secret mismatch: %q (%v)", secA, err)
	}
	secB, _, _, err := v.ResolveAirlockPlaceholder("sess-B", "{{SSH_PASSWORD_1}}")
	if err != nil || secB != "SessionBPass#77" {
		t.Fatalf("sess-B secret mismatch: %q (%v)", secB, err)
	}

	// Permanent promotion remembers promotedVaultRef and reuses it within the session.
	meta1, err := v.PromoteAirlockPlaceholderToSSH(ctx, "sess-A", "{{SSH_PASSWORD_1}}", "HK Host SSH", "root")
	if err != nil {
		t.Fatalf("PromoteAirlockPlaceholderToSSH: %v", err)
	}
	if !strings.HasPrefix(meta1.Ref, "vault://ssh/") {
		t.Fatalf("expected permanent vault://ssh/ ref, got %q", meta1.Ref)
	}
	if gotPromoted := v.GetAirlockPromotedRef("sess-A", "{{SSH_PASSWORD_1}}"); gotPromoted != meta1.Ref {
		t.Fatalf("expected remembered promotedVaultRef %q, got %q", meta1.Ref, gotPromoted)
	}
	meta2, newlyCreated, err := v.PromoteAirlockPlaceholderToSSHWithPassphrase(ctx, "sess-A", "{{SSH_PASSWORD_1}}", "", "HK Host SSH", "root")
	if err != nil || newlyCreated || meta2.Ref != meta1.Ref {
		t.Fatalf("expected idempotent reuse of promoted ref %q, got meta=%+v newlyCreated=%v err=%v", meta1.Ref, meta2, newlyCreated, err)
	}

	// ClearAirlockSession cleans up sess-A without affecting sess-B or permanent vault://ssh/<id>.
	v.ClearAirlockSession("sess-A")
	if v.HasAirlockSession("sess-A") {
		t.Fatalf("expected sess-A cleared")
	}
	if !v.HasAirlockSession("sess-B") {
		t.Fatalf("expected sess-B to remain intact")
	}
	if _, _, _, err := v.ResolveAirlockPlaceholder("sess-A", "{{SSH_PASSWORD_1}}"); err == nil {
		t.Fatalf("expected sess-A placeholder gone after ClearAirlockSession")
	}
	permPayload, _, err := v.Resolve(ctx, meta1.Ref)
	if err != nil || permPayload.Secret != "PassOne#2026" {
		t.Fatalf("expected permanent vault://ssh/ ref to survive session cleanup, got %q (%v)", permPayload.Secret, err)
	}

	// Vault.Close() wipes all remaining airlock session tables.
	if err := v.Close(); err != nil {
		t.Fatalf("Vault.Close: %v", err)
	}
	if v.HasAirlockSession("sess-B") {
		t.Fatalf("expected Vault.Close to wipe all airlock sessions")
	}
}

func TestAirlockMultiHostFalsePositivesSealSuspiciousAndModelHook(t *testing.T) {
	v := openTestVaultForAirlock(t)

	// 1. Multi-host paste with bare tuple + labeled password -> 2 distinct semantic placeholders!
	multi := strings.Join([]string{
		"帮我把这两台新机器都录入上线：",
		"1) 103.214.16.9 22 root PassOne#2026",
		"2) ssh root@45.76.210.88 -p 51350  口令是 PassTwo!9988。",
	}, "\n")
	res := v.TokenizePromptAirlock("sess-multi", multi)
	if len(res.Hits) != 2 {
		t.Fatalf("expected 2 distinct secret hits for 2 hosts, got %d: %+v", len(res.Hits), res.Hits)
	}
	if res.Hits[0].Placeholder != "{{SSH_PASSWORD_1}}" || res.Hits[1].Placeholder != "{{SSH_PASSWORD_2}}" {
		t.Fatalf("expected {{SSH_PASSWORD_1}} and {{SSH_PASSWORD_2}}, got %+v", res.Hits)
	}
	s1, _, _, _ := v.ResolveAirlockPlaceholder("sess-multi", res.Hits[0].Placeholder)
	s2, _, _, _ := v.ResolveAirlockPlaceholder("sess-multi", res.Hits[1].Placeholder)
	if s1 != "PassOne#2026" || s2 != "PassTwo!9988" {
		t.Fatalf("unexpected resolved secrets: s1=%q s2=%q", s1, s2)
	}

	// 2. Magpie false-positive corpus + host aliases + OS names MUST NOT trigger!
	benignCases := []string{
		"请查看 internal/auth/token.go:L643-669 的报错",
		"PRIVATE_KEY_PATH=~/.ssh/id_ed25519",
		`{"js-tokens": "^4.0.0-beta.1", "max_tokens": 128000}`,
		"access_token = get_access_token_v2",
		"UI_PASSWORD= UI_ADDR=127.0.0.1:39117",
		"RSA 密钥为 2048 位，令牌是 300000 毫秒",
		"密码：${DB_PASS} 忘记密码了怎么办",
		"帮我录入 SG-NoCred-02 在 203.0.113.55 端口 2222",
		"主机 HK-Panel-01 45.207.153.189 系统 Ubuntu24",
	}
	for _, tc := range benignCases {
		p := vault.PreviewPromptAirlock(tc, nil)
		if p.HasSecrets || p.HasSuspicious {
			t.Fatalf("false positive on benign text %q -> hits=%+v (hasSecrets=%v hasSusp=%v)", tc, p.Hits, p.HasSecrets, p.HasSuspicious)
		}
	}

	// 3. Suspicious unlabeled high-entropy token adjacent to public IPv4 ->
	//    Preview reports HasSuspicious=true & HasSecrets=false (pure ASCII Hint),
	//    Tokenize(PromoteSuspicious=false) leaves it unsealed/unscrubbed,
	//    Tokenize(PromoteSuspicious=true) seals it into {{SSH_PASSWORD_1}} + ••••••••!
	colloquial := "兄弟机器开好了 45.207.153.189 先用 Tw9$kL4#mN7p 登上去自己改"
	susp := vault.PreviewPromptAirlock(colloquial, nil)
	if susp.HasSecrets || !susp.HasSuspicious || len(susp.Hits) != 1 {
		t.Fatalf("expected suspicious-only preview hit, got %+v", susp)
	}
	if susp.Hits[0].Hint != "Tw****7p" {
		t.Fatalf("expected pure-ASCII Hint Tw****7p, got %q", susp.Hits[0].Hint)
	}
	assertPureASCII(t, "suspicious Hint", susp.Hits[0].Hint)
	if susp.DisplayText != colloquial {
		t.Fatalf("expected unpromoted suspicious preview to keep DisplayText unmasked, got %q", susp.DisplayText)
	}

	unsealed := v.TokenizePromptAirlockWithOptions("sess-susp-plain", colloquial, vault.AirlockOptions{PromoteSuspicious: false})
	if unsealed.HasSecrets || len(unsealed.Hits) != 0 || unsealed.DisplayText != colloquial || unsealed.LLMText != colloquial {
		t.Fatalf("PromoteSuspicious=false must NOT seal or mask suspicious span, got %+v", unsealed)
	}
	if v.HasAirlockSession("sess-susp-plain") {
		t.Fatalf("PromoteSuspicious=false must NOT store suspicious span in Vault")
	}
	if scrubbed := v.ScrubText("plain text Tw9$kL4#mN7p ok"); !strings.Contains(scrubbed, "Tw9$kL4#mN7p") {
		t.Fatalf("PromoteSuspicious=false must NOT register suspicious token in global scrub ring, got %q", scrubbed)
	}

	sealed := v.TokenizePromptAirlockWithOptions("sess-susp-seal", colloquial, vault.AirlockOptions{PromoteSuspicious: true})
	if !sealed.HasSecrets || sealed.HasSuspicious || len(sealed.Hits) != 1 {
		t.Fatalf("PromoteSuspicious=true must seal suspicious span, got %+v", sealed)
	}
	if strings.Contains(sealed.DisplayText, "Tw9$kL4#mN7p") || !strings.Contains(sealed.DisplayText, "••••••••") {
		t.Fatalf("expected •••••••• in DisplayText, got %q", sealed.DisplayText)
	}
	if strings.Contains(sealed.LLMText, "Tw9$kL4#mN7p") || !strings.Contains(sealed.LLMText, "{{SSH_PASSWORD_1}}") {
		t.Fatalf("expected {{SSH_PASSWORD_1}} in LLMText, got %q", sealed.LLMText)
	}
	gotSec, _, _, err := v.ResolveAirlockPlaceholder("sess-susp-seal", "{{SSH_PASSWORD_1}}")
	if err != nil || gotSec != "Tw9$kL4#mN7p" {
		t.Fatalf("expected promoted suspicious secret stored in session Vault, got %q (%v)", gotSec, err)
	}

	// 4. Two-line VPS panel copy-paste ("密码\nU465465476_UltraSecret!")
	panel := "用户名\nroot\n\n密码\nU465465476_UltraSecret!\n\nSSH\nssh root@45.207.153.189 -p 51350"
	pRes := v.TokenizePromptAirlock("sess-panel", panel)
	if !pRes.HasSecrets || strings.Contains(pRes.DisplayText, "U465465476_UltraSecret!") || strings.Contains(pRes.LLMText, "U465465476_UltraSecret!") {
		t.Fatalf("expected two-line panel password tokenized cleanly, got %+v", pRes)
	}
	if !strings.Contains(pRes.LLMText, "{{SSH_PASSWORD_1}}") {
		t.Fatalf("expected {{SSH_PASSWORD_1}} in two-line panel LLMText, got %q", pRes.LLMText)
	}

	// 5. Phase-2 AirlockModelDetector hook plugs in and respects airlockModelTakes post-filtering.
	hookPrompt := "secret token X9mK4pQ8vR2nL7wZ and uuid 550e8400-e29b-41d4-a716-446655440000"
	modelStub := func(texts []string) [][]vault.AirlockDetectedSpan {
		idx1 := strings.Index(texts[0], "X9mK4pQ8vR2nL7wZ")
		idx2 := strings.Index(texts[0], "550e8400-e29b-41d4-a716-446655440000")
		return [][]vault.AirlockDetectedSpan{{
			{Start: idx1, End: idx1 + len("X9mK4pQ8vR2nL7wZ"), Label: "SECRET", Score: 0.92},
			{Start: idx2, End: idx2 + len("550e8400-e29b-41d4-a716-446655440000"), Label: "SECRET", Score: 0.95},
		}}
	}
	mPrev := vault.PreviewPromptAirlock(hookPrompt, modelStub)
	if !mPrev.HasSuspicious || len(mPrev.Hits) != 1 || mPrev.Hits[0].Hint != "X9****wZ" {
		t.Fatalf("expected model detector to flag only non-UUID token, got %+v", mPrev)
	}
}

func TestWaveB1AirlockHardeningK12(t *testing.T) {
	v := openTestVaultForAirlock(t)

	// 1. Passwords containing < and > must be sealed in full without leaking suffix,
	//    while XML/HTML/template tags like <placeholder> or <div> must NOT false-positive.
	for _, tc := range []struct {
		prompt string
		want   string
	}{
		{"密码: Pass<123>Abc", "Pass<123>Abc"},
		{"password: Pass<123>", "Pass<123>"},
	} {
		res := v.TokenizePromptAirlock("sess-angle", tc.prompt)
		if !res.HasSecrets || strings.Contains(res.DisplayText, tc.want) || strings.Contains(res.DisplayText, "<123>") || strings.Contains(res.LLMText, "<123>") {
			t.Fatalf("K-12: angle-bracket password %q leaked or failed to seal: %+v", tc.prompt, res)
		}
		gotSec, _, _, err := v.ResolveAirlockPlaceholder("sess-angle", res.Hits[0].Placeholder)
		if err != nil || gotSec != tc.want {
			t.Fatalf("K-12: expected resolved secret %q, got %q (err=%v)", tc.want, gotSec, err)
		}
	}
	for _, benign := range []string{
		"password: <placeholder>",
		"密码: <YOUR_PASSWORD>",
		"token: <div>",
	} {
		p := vault.PreviewPromptAirlock(benign, nil)
		if p.HasSecrets || p.HasSuspicious {
			t.Fatalf("K-12: template tag %q must not falsely trigger Airlock: %+v", benign, p)
		}
	}

	// 2. Shell-verb & flag guard in bare host tuples (must NOT redact systemctl / docker / -p).
	for _, benign := range []string{
		"103.214.16.9 root systemctl restart sing-box",
		"103.214.16.9 root docker ps",
		"103.214.16.9 root -p 2222",
	} {
		p := vault.PreviewPromptAirlock(benign, nil)
		if p.HasSecrets || p.HasSuspicious {
			t.Fatalf("K-12: shell command tuple %q must NOT falsely seal: %+v", benign, p)
		}
	}

	// 3. IPv6 bare tuple AND IPv6 unlabeled suspicious high-entropy token detection.
	ipv6Tuple := "2001:db8:85a3::8a2e:370:7334 root MySecret!99"
	resV6 := v.TokenizePromptAirlock("sess-v6", ipv6Tuple)
	if !resV6.HasSecrets || len(resV6.Hits) != 1 || resV6.Hits[0].Placeholder != "{{SSH_PASSWORD_1}}" {
		t.Fatalf("K-12: expected IPv6 bare tuple sealed, got %+v", resV6)
	}
	if !strings.Contains(resV6.DisplayText, "2001:db8:85a3::8a2e:370:7334") || strings.Contains(resV6.DisplayText, "MySecret!99") {
		t.Fatalf("K-12: IPv6 address must stay intact while password is masked: %q", resV6.DisplayText)
	}
	secV6, _, _, err := v.ResolveAirlockPlaceholder("sess-v6", "{{SSH_PASSWORD_1}}")
	if err != nil || secV6 != "MySecret!99" {
		t.Fatalf("K-12: expected IPv6 resolved secret MySecret!99, got %q (%v)", secV6, err)
	}

	ipv6Susp := "新机器 2001:db8:85a3::8a2e:370:7334 先用 Tw9$kL4#mN7p 登录"
	prevV6 := vault.PreviewPromptAirlock(ipv6Susp, nil)
	if !prevV6.HasSuspicious || len(prevV6.Hits) != 1 {
		t.Fatalf("K-12: expected IPv6 adjacent unlabeled high-entropy token flagged suspicious, got %+v", prevV6)
	}

	// 4. CRLF PEM sealed into Airlock scrubs BOTH original CRLF AND LF-normalized copies in ScrubText.
	crlfPEM := "-----BEGIN OPENSSH PRIVATE KEY-----\r\nAAAAB3NzaC1yc2EAAAADAQABAAABAQTestCRLFKeyBody998877\r\n-----END OPENSSH PRIVATE KEY-----"
	lfPEM := strings.ReplaceAll(crlfPEM, "\r\n", "\n")
	resPEM := v.TokenizePromptAirlock("sess-pem-crlf", "私钥:\n"+crlfPEM)
	if !resPEM.HasSecrets || resPEM.Hits[0].Placeholder != "{{SSH_PRIVATE_KEY_1}}" {
		t.Fatalf("K-12: expected CRLF PEM sealed to {{SSH_PRIVATE_KEY_1}}, got %+v", resPEM)
	}
	if got := v.ScrubText("log CRLF: " + crlfPEM); strings.Contains(got, "TestCRLFKeyBody998877") {
		t.Fatalf("K-12: ScrubText failed to scrub CRLF PEM: %q", got)
	}
	if got := v.ScrubText("log LF: " + lfPEM); strings.Contains(got, "TestCRLFKeyBody998877") {
		t.Fatalf("K-12: ScrubText failed to scrub LF-normalized copy of CRLF PEM: %q", got)
	}

	// 5. Truncated PEM paste without END marker triggers HasSuspicious warning in PreviewPromptAirlock.
	truncPEM := "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAAB3NzaC1yc2EAAAADAQABAAABAQTruncatedKeyPayload1234567890"
	prevTrunc := vault.PreviewPromptAirlock(truncPEM, nil)
	if !prevTrunc.HasSuspicious || len(prevTrunc.Hits) != 1 {
		t.Fatalf("K-12: expected truncated PEM without END marker to trigger HasSuspicious, got %+v", prevTrunc)
	}

	// 6. StoreAirlockSecret error fallback (e.g. empty sessionID) MUST NEVER emit unbacked {{SSH_PASSWORD_1}}!
	resErr := v.TokenizePromptAirlock("", "密码: FallbackPass#2026")
	if strings.Contains(resErr.LLMText, "FallbackPass#2026") || strings.Contains(resErr.DisplayText, "FallbackPass#2026") {
		t.Fatalf("K-12: plaintext leaked on StoreAirlockSecret failure: %+v", resErr)
	}
	if strings.Contains(resErr.LLMText, "{{SSH_PASSWORD_") || !strings.Contains(resErr.LLMText, vault.RedactedPlaceholder) {
		t.Fatalf("K-12: StoreAirlockSecret failure must emit %q (never unbacked {{SSH_PASSWORD_N}}), got %q", vault.RedactedPlaceholder, resErr.LLMText)
	}
}
