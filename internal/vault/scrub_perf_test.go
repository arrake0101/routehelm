package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScrubPerf_SinglePassTriggerSoundness(t *testing.T) {
	v := makeBenchVault(t)

	if _, err := v.Store(context.Background(), ScopeSecret, "pin", KindGenericSecret, SecretPayload{
		Secret: "9988776655443322",
	}); err != nil {
		t.Fatalf("Store digit secret: %v", err)
	}

	mustRedact := []struct {
		name  string
		input string
		leak  string
	}{
		{"digit_only_vault_secret", "2026-12-01 9988776655443322 00", "9988776655443322"},
		{"active_secret_exact", "super-secret-prod-pass-987654", "super-secret-prod-pass-987654"},
		{"pem_mixed_case", "-----BeGiN Ec PrIvAtE KeY-----\nMIIE_BODY_SECRET\n-----EnD Ec PrIvAtE KeY-----", "MIIE_BODY_SECRET"},
		{"pem_truncated_lower", "-----begin rsa private key-----\nTRUNCATED_KEY_MATERIAL_999", "TRUNCATED_KEY_MATERIAL_999"},
		{"url_upper_postgres", "POSTGRESQL://dbuser:PgUpperPass88@10.0.0.5:5432/prod", "PgUpperPass88"},
		{"url_socks5h", "socks5h://u:SocksPass77@127.0.0.1:1080", "SocksPass77"},
		{"auth_proxy_digest", "Proxy-Authorization: Digest RawDigestVal9988", "RawDigestVal9988"},
		{"auth_no_space_after_colon", "Authorization:Basic dXNlcjpwYXNzMTIz", "dXNlcjpwYXNzMTIz"},
		{"auth_bearer_tab", "BEARER\tTabBearerSecret9988", "TabBearerSecret9988"},
		{"cookie_mixed_case", "cOoKiE: sid=MixedCookieVal88; path=/", "MixedCookieVal88"},
		{"cookie_kv_equals", "cookie=EqCookieVal77", "EqCookieVal77"},
		{"auth_kv_equals", "AUTHORIZATION=EqAuthVal66", "EqAuthVal66"},
		{"tok_sk", "key sk-1234567890abcdef", "sk-1234567890abcdef"},
		{"tok_sk_ant", "x sk-ant-abcdef123456", "sk-ant-abcdef123456"},
		{"tok_ghp", "x ghp_1234567890abcdef", "ghp_1234567890abcdef"},
		{"tok_github_pat", "x github_pat_1234567890abcdef12", "github_pat_1234567890abcdef12"},
		{"tok_aiza", "x AIzaSyA1234567890abcdef", "AIzaSyA1234567890abcdef"},
		{"tok_cfat", "x cfat_1234567890abcdef", "cfat_1234567890abcdef"},
		{"tok_xoxb", "x xoxb-1234567890abcdef", "xoxb-1234567890abcdef"},
		{"tok_km_live", "x km_live_123456", "km_live_123456"},
		{"tok_km_test", "x km_test_abcdef", "km_test_abcdef"},
		{"kv_key_only_no_other_triggers", "api_key=12345678", "12345678"},
		{"kv_upper_key_only", "API_KEY=98765432", "98765432"},
		{"kv_mixed_key_only", "api_KeY=55667788", "55667788"},
		{"kv_escaped_key_digits", `\"api_key\":\"77665544\"`, "77665544"},
		{"kv_escaped_mixed_key_digits", `\"api_kEy\":\"44332211\"`, "44332211"},
		{"kv_sk_and_key_together", "sk-1234567890abcdef api_key=99001122", "99001122"},
		{"kv_pwd_is_tabs", "pwd\tIS\tTabPwd99", "TabPwd99"},
		{"kv_pass_colon", "pass: ShortPass42", "ShortPass42"},
		{"kv_token_eq", "TOKEN=MyTokVal99", "MyTokVal99"},
		{"kv_secret_is", "client_secret is ClientSec77", "ClientSec77"},
		{"cjk_colon_fullwidth", "口令：CjkPassVal99", "CjkPassVal99"},
		{"cjk_shi", "令牌是CjkTokenVal88", "CjkTokenVal88"},
		{"cjk_key", "密钥=CjkKeyVal77", "CjkKeyVal77"},
	}
	for _, tc := range mustRedact {
		t.Run(tc.name, func(t *testing.T) {
			got := v.ScrubText(tc.input)
			if strings.Contains(got, tc.leak) {
				t.Fatalf("ScrubText leaked %q in %q", tc.leak, got)
			}
			if !strings.Contains(got, RedactedPlaceholder) {
				t.Fatalf("expected placeholder in %q", got)
			}
		})
	}

	cleanInputs := []string{
		"",
		"2026-12-01T12:00:00Z",
		"jp-tokyo-01",
		"v1.1.2",
		"2026-12-01T12:00:05Z host=jp-tokyo-01 cpu=12.4% mem=420/2048MB ct=34ms cu=41ms cm=58ms",
		"vault://ssh/host_01",
		"cred_ssh_50e98e80",
		"{{SSH_PASSWORD_1}}",
		"host=tokyo status=ok metric:42",
	}
	for _, s := range cleanInputs {
		if got := v.ScrubText(s); got != s {
			t.Fatalf("clean input altered: want %q got %q", s, got)
		}
		allocs := testing.AllocsPerRun(50, func() {
			_ = v.ScrubText(s)
		})
		if allocs != 0 {
			t.Fatalf("clean input %q allocated %.1f times, want 0", s, allocs)
		}
	}

	if _, err := v.Store(context.Background(), ScopeSecret, "overlap", KindGenericSecret, SecretPayload{
		Secret: "host_01_overlap",
	}); err != nil {
		t.Fatalf("Store overlap secret: %v", err)
	}
	gotOverlap := v.ScrubText("ref=vault://ssh/host_01_overlap raw=host_01_overlap")
	if !strings.Contains(gotOverlap, "vault://ssh/host_01_overlap") {
		t.Fatalf("expected vault ref preserved, got %q", gotOverlap)
	}
	if strings.Contains(strings.ReplaceAll(gotOverlap, "vault://ssh/host_01_overlap", ""), "host_01_overlap") {
		t.Fatalf("expected raw secret redacted, got %q", gotOverlap)
	}

	var nilVault *Vault
	if got := nilVault.ScrubText("api_key=NilVaultSecret99"); strings.Contains(got, "NilVaultSecret99") {
		t.Fatalf("nil Vault ScrubText leaked secret: %q", got)
	}
	if got := nilVault.ScrubText("2026-12-01T12:00:00Z"); got != "2026-12-01T12:00:00Z" {
		t.Fatalf("nil Vault altered clean text: %q", got)
	}
}

func TestScrubPerf_BloomExhaustiveOffsetsAndLengths(t *testing.T) {
	lengths := []int{4, 5, 6, 7, 8, 15, 29, 64}
	for _, n := range lengths {
		sec := strings.Repeat("Q", n-3) + "7X9"
		snap := buildScrubSnapshot([]string{sec, sec + "_longer_secret_value"})
		if snap == nil || snap.minLen != n {
			t.Fatalf("len=%d: unexpected snapshot minLen=%v", n, snap)
		}
		if snap.mayContain(sec[:n-1]) {
			t.Fatalf("len=%d: shorter string should not match bloom", n)
		}
		padLen := n + 20
		for pos := 0; pos <= padLen-n; pos++ {
			hay := strings.Repeat("a", pos) + sec + strings.Repeat("b", padLen-n-pos)
			if !snap.mayContain(hay) {
				t.Fatalf("len=%d pos=%d: bloom false negative for %q", n, pos, hay)
			}
			if !snap.mayContainBytes([]byte(hay)) {
				t.Fatalf("len=%d pos=%d: bytes bloom false negative", n, pos)
			}
			red := snap.replaceString(hay)
			if strings.Contains(red, sec) || !strings.Contains(red, RedactedPlaceholder) {
				t.Fatalf("len=%d pos=%d: replaceString failed: %q", n, pos, red)
			}
		}
	}
}

func TestScrubPerf_ShorterEphemeralSecretOverridesMinLen(t *testing.T) {
	v := makeBenchVault(t)
	shortEph := "eph9988"
	if _, err := v.StoreEphemeral(shortEph, 5*time.Minute, EphemeralMeta{SessionID: "s-short"}); err != nil {
		t.Fatalf("StoreEphemeral: %v", err)
	}
	got := v.ScrubText("id=" + shortEph + "!")
	if strings.Contains(got, shortEph) {
		t.Fatalf("ScrubText missed short ephemeral secret: %q", got)
	}

	type point struct {
		TS string
	}
	pts := []point{{TS: "2026-12-01"}, {TS: "ok " + shortEph}}
	out := v.ScrubAny(pts).([]point)
	if strings.Contains(out[1].TS, shortEph) {
		t.Fatalf("ScrubAny missed short ephemeral secret in struct slice: %+v", out)
	}
	if pts[1].TS != "ok "+shortEph {
		t.Fatalf("ScrubAny mutated caller slice in place!")
	}
}

func TestScrubPerf_CyclicTypesAndSliceFastPaths(t *testing.T) {
	v := makeBenchVault(t)

	type listNode struct {
		Next  *listNode
		Label string
	}
	n3 := &listNode{Label: "leaked super-secret-prod-pass-987654"}
	n2 := &listNode{Next: n3, Label: "clean-2"}
	n1 := &listNode{Next: n2, Label: "clean-1"}

	scrubbedList := v.ScrubAny(n1).(*listNode)
	if strings.Contains(scrubbedList.Next.Next.Label, "super-secret-prod-pass-987654") {
		t.Fatalf("self-referential list leaked secret: %+v", scrubbedList.Next.Next)
	}
	if !strings.Contains(n3.Label, "super-secret-prod-pass-987654") {
		t.Fatalf("caller linked list node was mutated in place!")
	}

	type numCycle struct {
		Next *numCycle
		Val  int
	}
	nc := &numCycle{Next: &numCycle{Val: 42}, Val: 7}
	if got := v.ScrubAny(nc).(*numCycle); got != nc {
		t.Fatalf("clean numeric cycle should return original pointer unchanged")
	}

	type treeNode struct {
		Name     string
		Children []treeNode
	}
	tree := treeNode{
		Name: "root",
		Children: []treeNode{
			{Name: "child-ok"},
			{Name: "child-leak", Children: []treeNode{{Name: "api_key=TreeSecret99"}}},
		},
	}
	scrubbedTree := v.ScrubAny(tree).(treeNode)
	if strings.Contains(scrubbedTree.Children[1].Children[0].Name, "TreeSecret99") {
		t.Fatalf("recursive tree leaked secret: %+v", scrubbedTree)
	}
	if !strings.Contains(tree.Children[1].Children[0].Name, "TreeSecret99") {
		t.Fatalf("caller tree slice mutated in place!")
	}

	type customStr string
	cSlice := []customStr{"clean", "sk-ant-1234567890ab"}
	cOut := v.ScrubAny(cSlice).([]customStr)
	if strings.Contains(string(cOut[1]), "sk-ant-1234567890ab") || cOut[0] != "clean" {
		t.Fatalf("custom string slice scrub failed: %+v", cOut)
	}
	if cSlice[1] != "sk-ant-1234567890ab" {
		t.Fatalf("caller custom string slice mutated in place!")
	}

	type singleStrRow struct {
		ID  int
		Msg customStr
	}
	sRows := []singleStrRow{{ID: 1, Msg: "2026-12-01T12:00:00Z"}, {ID: 2, Msg: "password=RowSecret42"}}
	sOut := v.ScrubAny(sRows).([]singleStrRow)
	if strings.Contains(string(sOut[1].Msg), "RowSecret42") || sOut[0].Msg != "2026-12-01T12:00:00Z" {
		t.Fatalf("single-string struct slice scrub failed: %+v", sOut)
	}
	if sRows[1].Msg != "password=RowSecret42" {
		t.Fatalf("caller single-string struct slice mutated in place!")
	}

	extraRows := []singleStrRow{{ID: 1, Msg: "plain ExtraSecretToken88"}}
	extraOut := v.ScrubAny(extraRows, "ExtraSecretToken88").([]singleStrRow)
	if strings.Contains(string(extraOut[0].Msg), "ExtraSecretToken88") {
		t.Fatalf("extra secret missed in single-string struct slice: %+v", extraOut)
	}
	strSlice := []string{"ok", "contains ExtraSecretToken88"}
	strSliceOut := v.ScrubAny(strSlice, "ExtraSecretToken88").([]string)
	if strings.Contains(strSliceOut[1], "ExtraSecretToken88") || strSlice[1] != "contains ExtraSecretToken88" {
		t.Fatalf("extra secret missed or mutated in []string: %+v", strSliceOut)
	}

	type multiStrRow struct {
		Host   string
		Detail string
		Code   int
	}
	mRows := []multiStrRow{
		{Host: "jp-01", Detail: "ok", Code: 200},
		{Host: "jp-02", Detail: "Authorization: Bearer MultiRowTok9988", Code: 401},
	}
	mOut := v.ScrubAny(mRows).([]multiStrRow)
	if strings.Contains(mOut[1].Detail, "MultiRowTok9988") || mOut[0].Detail != "ok" {
		t.Fatalf("multi-string struct slice scrub failed: %+v", mOut)
	}
	if !strings.Contains(mRows[1].Detail, "MultiRowTok9988") {
		t.Fatalf("caller multi-string struct slice mutated in place!")
	}

	type scriptRow struct {
		Body string
	}
	srcRows := []scriptRow{
		{Body: `REALITY_PRIVATE_KEY="${REALITY_PRIVATE_KEY:-}"`},
		{Body: `echo "super-secret-prod-pass-987654"`},
	}
	srcOut := v.ScrubSourceAny(srcRows).([]scriptRow)
	if srcOut[0].Body != srcRows[0].Body {
		t.Fatalf("ScrubSourceAny mangled clean shell row: %q", srcOut[0].Body)
	}
	if strings.Contains(srcOut[1].Body, "super-secret-prod-pass-987654") {
		t.Fatalf("ScrubSourceAny leaked active secret in struct slice: %q", srcOut[1].Body)
	}

	type jsonNumRow struct {
		TokenCount json.Number `json:"token_count"`
		Password   json.Number `json:"password"`
		Note       string      `json:"note"`
	}
	jRow := jsonNumRow{
		TokenCount: json.Number("9007199254740993"),
		Password:   json.Number("123456"),
		Note:       "password=RealNotePass99",
	}
	jOut := v.ScrubAny(jRow).(jsonNumRow)
	if jOut.TokenCount != "9007199254740993" || jOut.Password != "123456" {
		t.Fatalf("json.Number altered: %+v", jOut)
	}
	if strings.Contains(jOut.Note, "RealNotePass99") {
		t.Fatalf("Note leaked secret: %+v", jOut)
	}

	maAcyclic := &mutNodeA{
		Tag: "outer",
		B: &mutNodeB{
			Secret: "MutSecret99",
			A:      &mutNodeA{Tag: "inner super-secret-prod-pass-987654"},
		},
	}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := v.ScrubAny(maAcyclic).(*mutNodeA)
			if res.B.Secret != RedactedPlaceholder {
				t.Errorf("mutually recursive Secret not redacted: %+v", res.B)
			}
			if strings.Contains(res.B.A.Tag, "super-secret-prod-pass-987654") {
				t.Errorf("mutually recursive nested Tag leaked: %+v", res.B.A)
			}
		}()
	}
	wg.Wait()

	cleanBuf := []byte("2026-12-01T12:00:00Z status=ok")
	outBuf, changed := v.ScrubBytesInPlace(cleanBuf)
	if changed || !bytes.Equal(outBuf, cleanBuf) {
		t.Fatalf("ScrubBytesInPlace altered clean buffer: changed=%v out=%q", changed, string(outBuf))
	}
	dirtyBuf := []byte("prefix super-secret-prod-pass-987654 suffix")
	outDirty, changed := v.ScrubBytesInPlace(dirtyBuf)
	if !changed || bytes.Contains(outDirty, []byte("super-secret-prod-pass-987654")) || len(outDirty) != len(dirtyBuf) {
		t.Fatalf("ScrubBytesInPlace failed: changed=%v out=%q", changed, string(outDirty))
	}
}

type mutNodeA struct {
	Tag string
	B   *mutNodeB
}

type mutNodeB struct {
	Secret string
	A      *mutNodeA
}

func TestScrubPerf_IsSensitiveFieldNameParityAndZeroAlloc(t *testing.T) {
	keys := []string{
		"", " ", "\t\n\r", "___", "---", "...", "///",
		"patchToken", "PATCH_TOKEN", "patch-token",
		"approvalToken", "approval_token", "approval-token",
		"hitlToken", "hitl_token", "hitl-token",
		"tokenUsage", "token_usage", "tokenUsageJson", "token_usage_json",
		"zeroTokens", "zero_tokens",
		"maxTokens", "max_tokens", "promptTokens", "prompt_tokens",
		"completionTokens", "completion_tokens", "totalTokens", "total_tokens",
		"secretRef", "secretRefs", "secretPath", "secretPaths", "authMode", "secretKind",
		"keyType", "tokenStatus", "tokenCount", "tokenCounts", "keyLen", "keyLength",
		"apiKeyDesc", "passwordHint", "secretPrompt", "tokenEnabled", "passwordRequired",
		"apiKeyId", "tokenIds", "secretName", "keyField", "tokenPrefix", "secretSource",
		"authPolicy", "secretVersion", "tokenAt", "authTime", "latencyMs", "hostKeyFp",
		"password", "passwords", "root_password", "dbPasswd", "userPwd", "pass", "passphrase",
		"secret", "secrets", "clientSecret", "client_secret", "ClientSecret",
		"token", "tokens", "accessToken", "refresh_token", "authToken", "apiToken",
		"bearerToken", "sessionToken", "idToken", "oauth2Token", "OAuth2AccessToken",
		"cookie", "cookies", "set-cookie", "Set-Cookie", "setCookie",
		"authorization", "Authorization", "Proxy-Authorization",
		"credential", "credentials", "dbCredential",
		"key", "keys", "primaryKey", "foreignKey", "sortKey", "hostKey",
		"apiKey", "APIKey", "x-api-key", "access_key", "secret_key", "privateKey",
		"authKey", "signingKey", "masterKey", "clientKey", "encryptionKey",
		"sshKey", "SSHKey", "sessionKey", "bearerKey", "webhookKey", "r2Key", "r2_keys",
		"myAPIKeys", "XMLHTTPPassword", "v2Password", "oauth2_secret", "a/b/password",
		"  password  ", "\tAPI_KEY\n", "  patchToken ",
		"myapikey", "userpassword", "xsetcookie", "customauthorization", "appclientsecret",
		strings.Repeat("a", 130) + "_password",
		strings.Repeat("a", 130) + "_count",
		"密码_password", "\u00a0password\u00a0", "naïve_secret", "CAFÉPassword",
	}

	for _, k := range keys {
		got := isSensitiveFieldName(k)
		want := isSensitiveFieldNameSlow(k)
		if got != want {
			t.Errorf("isSensitiveFieldName(%q) = %v, want %v (slow reference)", k, got, want)
		}
	}

	asciiSamples := []string{
		"hostId",
		"reportedAt",
		"agentVersion",
		"x-api-key",
		"root_password",
		"OAuth2AccessToken",
		"patchToken",
		"hostKeyFp",
		"myAPIKey",
		"customFieldName",
	}
	for _, k := range asciiSamples {
		allocs := testing.AllocsPerRun(50, func() {
			_ = IsSensitiveFieldName(k)
		})
		if allocs != 0 {
			t.Fatalf("IsSensitiveFieldName(%q) allocated %.1f times, want 0", k, allocs)
		}
	}
}

func TestScrubPerf_CleanSliceZeroAlloc(t *testing.T) {
	v := makeBenchVault(t)
	type row struct {
		TS string
		N  int
	}
	rows := make([]row, 100)
	for i := range rows {
		rows[i] = row{TS: fmt.Sprintf("2026-12-01T12:%02d:00Z", i%60), N: i}
	}
	_ = v.ScrubAny(&rows)
	allocs := testing.AllocsPerRun(20, func() {
		_ = v.ScrubAny(&rows)
	})
	if allocs != 0 {
		t.Fatalf("clean distinct-timestamp struct slice allocated %.1f times, want 0", allocs)
	}
}
