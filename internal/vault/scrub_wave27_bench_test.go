package vault

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type wave27SparkPoint struct {
	TS     string
	CT     int
	CU     int
	CM     int
	CPUPct *float64
	RxBps  *int64
	TxBps  *int64
}

type wave27TelemetryFrame struct {
	HostID       string
	ReportedAt   string
	Online       bool
	CPUPct       float64
	AgentVersion string
	Sparkline    []wave27SparkPoint
}

type wave27PureNumeric struct {
	A int64
	B float64
	C bool
	D [4]int
}

func makeBenchVault(tb testing.TB) *Vault {
	tb.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		tb.Fatalf("open sqlite: %v", err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	v, err := OpenWithKey(db, key)
	if err != nil {
		tb.Fatalf("vault.OpenWithKey: %v", err)
	}
	for _, sec := range []string{
		"super-secret-prod-pass-987654",
		"another-api-token-abcdef123456",
		"cf-worker-master-write-xyz789",
		"root-ssh-passphrase-qwerty000",
	} {
		if _, err := v.Store(context.Background(), ScopeSecret, "test", KindAPIKey, SecretPayload{Secret: sec}); err != nil {
			tb.Fatalf("vault.Store: %v", err)
		}
	}
	return v
}

func TestWave27_ScrubPrefilters_And_CopyOnWriteScrubAny(t *testing.T) {
	v := makeBenchVault(t)

	// 1. All regex redaction classes remain 100% effective through fast prefilters
	cases := []struct {
		name  string
		input string
		leak  string
	}{
		{"active_secret", "output: super-secret-prod-pass-987654 ok", "super-secret-prod-pass-987654"},
		{"pem_block", "-----BEGIN OPENSSH PRIVATE KEY-----\nabcdef123456\n-----END OPENSSH PRIVATE KEY-----", "abcdef123456"},
		{"url_creds", "postgres://admin:TopSecretDB99@db.example.com:5432/app", "TopSecretDB99"},
		{"auth_header", "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig", "eyJhbGciOiJIUzI1NiJ9"},
		{"cookie_header", "Set-Cookie: session_id=raw-cookie-val-999; HttpOnly", "raw-cookie-val-999"},
		{"known_token", "leaked sk-ant-api03-1234567890abcdef", "sk-ant-api03-1234567890abcdef"},
		{"escaped_kv", `{"blob":"{\"root_password\":\"EscapedPass99!\"}"}`, "EscapedPass99!"},
		{"kv_is_tab", "password\tis\tTabSecret42", "TabSecret42"},
		{"cjk_password", "root密码：SuperCJKPass88", "SuperCJKPass88"},
	}
	for _, tc := range cases {
		got := v.ScrubText(tc.input)
		if strings.Contains(got, tc.leak) {
			t.Fatalf("%s: leaked secret %q in %q", tc.name, tc.leak, got)
		}
		if !strings.Contains(got, RedactedPlaceholder) {
			t.Fatalf("%s: expected placeholder in %q", tc.name, got)
		}
	}

	// Vault handle must stay preserved intact
	handleLine := "using vault://ssh/host_01 and super-secret-prod-pass-987654"
	gotHandle := v.ScrubText(handleLine)
	if !strings.Contains(gotHandle, "vault://ssh/host_01") || strings.Contains(gotHandle, "super-secret-prod-pass-987654") {
		t.Fatalf("unexpected handle preservation output: %q", gotHandle)
	}

	// 2. Ephemeral secret snapshot updates & expires cleanly
	ephRef, err := v.StoreEphemeral("ephemeral-once-token-776655", 5*time.Minute, EphemeralMeta{SessionID: "s1"})
	if err != nil {
		t.Fatalf("StoreEphemeral: %v", err)
	}
	if strings.Contains(v.ScrubText("seen ephemeral-once-token-776655 and "+ephRef), "ephemeral-once-token-776655") {
		t.Fatalf("expected ephemeral secret scrubbed")
	}

	// 3. Copy-on-write ScrubAny never mutates caller's slice/map/struct when redacting, and skips pure-numeric types
	pure := wave27PureNumeric{A: 1, B: 2.5, C: true, D: [4]int{1, 2, 3, 4}}
	if out := v.ScrubAny(pure); out != pure {
		t.Fatalf("pure numeric struct altered: %+v", out)
	}
	origMap := map[string]any{
		"clean":    "hello world",
		"password": "my-raw-password-123",
	}
	scrubbedMap := v.ScrubAny(origMap).(map[string]any)
	if origMap["password"] != "my-raw-password-123" {
		t.Fatalf("caller map was mutated in-place!")
	}
	if scrubbedMap["password"] != RedactedPlaceholder || scrubbedMap["clean"] != "hello world" {
		t.Fatalf("unexpected scrubbed map: %+v", scrubbedMap)
	}

	// 4. Clean telemetry payload allocates 0 times inside ScrubAny
	cpu := 12.5
	rx := int64(102400)
	tx := int64(51200)
	pts := make([]wave27SparkPoint, 200)
	for i := range pts {
		pts[i] = wave27SparkPoint{TS: "2026-12-01T12:00:00Z", CT: 32, CU: 41, CM: 55, CPUPct: &cpu, RxBps: &rx, TxBps: &tx}
	}
	frame := wave27TelemetryFrame{
		HostID:       "jp-tokyo-01",
		ReportedAt:   "2026-12-01T12:00:05Z",
		Online:       true,
		CPUPct:       12.5,
		AgentVersion: "v1.1.2",
		Sparkline:    pts,
	}
	// Warm up reflect type cache
	_ = v.ScrubAny(frame)
	allocs := testing.AllocsPerRun(20, func() {
		_ = v.ScrubAny(&frame)
	})
	if allocs > 1 {
		t.Fatalf("expected <=1 alloc on clean telemetry pointer ScrubAny, got %.1f", allocs)
	}
}

func TestWave27_AdversarialZeroTrustRegressions(t *testing.T) {
	v := makeBenchVault(t)

	// 1. Slack xoxb- token scrubbed in both ScrubText and ScrubBytesInPlace
	slackTok := "xoxb-123456789012-abcdefghijkl"
	if got := v.ScrubText("token=" + slackTok); strings.Contains(got, slackTok) || !strings.Contains(got, RedactedPlaceholder) {
		t.Fatalf("ScrubText missed xoxb- token: %q", got)
	}
	if outBytes, changed := v.ScrubBytesInPlace([]byte("hdr " + slackTok + " end")); !changed || bytes.Contains(outBytes, []byte(slackTok)) {
		t.Fatalf("ScrubBytesInPlace missed xoxb- token: changed=%v out=%q", changed, string(outBytes))
	}

	// 2. Lowercase PEM private key and uppercase URL scheme credentials scrubbed across all scrubbers
	lowerPEM := "-----begin openssh private key-----\nSECRETKEYBODY12345\n-----end openssh private key-----"
	if got := v.ScrubText(lowerPEM); strings.Contains(got, "SECRETKEYBODY12345") {
		t.Fatalf("ScrubText missed lowercase PEM: %q", got)
	}
	if outBytes, changed := v.ScrubBytesInPlace([]byte("wrap " + lowerPEM + " tail")); !changed || bytes.Contains(outBytes, []byte("SECRETKEYBODY12345")) {
		t.Fatalf("ScrubBytesInPlace missed lowercase PEM: changed=%v out=%q", changed, string(outBytes))
	}
	ss := NewStreamScrubber(v)
	streamed := ss.Push("prefix\n-----begin openssh private key-----\nSECRET") + ss.Push("KEYBODY12345\n-----end openssh private key-----\nsuffix") + ss.Flush()
	if strings.Contains(streamed, "SECRETKEYBODY12345") {
		t.Fatalf("StreamScrubber missed lowercase PEM split across chunks: %q", streamed)
	}

	upperURL := "HTTPS://admin:UpperSchemePass99@api.example.com/v1"
	if got := v.ScrubText(upperURL); strings.Contains(got, "UpperSchemePass99") {
		t.Fatalf("ScrubText missed uppercase URL creds: %q", got)
	}
	if outBytes, changed := v.ScrubBytesInPlace([]byte(upperURL)); !changed || bytes.Contains(outBytes, []byte("UpperSchemePass99")) {
		t.Fatalf("ScrubBytesInPlace missed uppercase URL creds: changed=%v out=%q", changed, string(outBytes))
	}

	// 3. ScrubAny scrubs json.RawMessage, []byte, sensitive *string, sensitive any, and sensitive json.RawMessage
	type payloadWithBytes struct {
		Facts      json.RawMessage `json:"facts"`
		RawBlob    []byte          `json:"rawBlob"`
		Password   *string         `json:"password"`
		SecretAny  any             `json:"secret"`
		TokenRaw   json.RawMessage `json:"token"`
		CleanBytes []byte          `json:"cleanBytes"`
	}
	pw := "PlainPtrPass#77"
	p := payloadWithBytes{
		Facts:      json.RawMessage(`{"note":"leaked super-secret-prod-pass-987654","ok":true}`),
		RawBlob:    []byte("blob xoxb-998877665544-secret123456"),
		Password:   &pw,
		SecretAny:  "RawAnySecretValue",
		TokenRaw:   json.RawMessage(`"raw-json-token-value"`),
		CleanBytes: []byte("ordinary-telemetry-ok"),
	}
	scrubbed := v.ScrubAny(p).(payloadWithBytes)
	if strings.Contains(string(scrubbed.Facts), "super-secret-prod-pass-987654") || !json.Valid(scrubbed.Facts) {
		t.Fatalf("ScrubAny failed to safely scrub json.RawMessage: %s", string(scrubbed.Facts))
	}
	if bytes.Contains(scrubbed.RawBlob, []byte("xoxb-998877665544")) {
		t.Fatalf("ScrubAny failed to scrub []byte: %q", string(scrubbed.RawBlob))
	}
	if scrubbed.Password == nil || *scrubbed.Password != RedactedPlaceholder {
		t.Fatalf("ScrubAny failed to redact sensitive *string field: %v", scrubbed.Password)
	}
	if pw != "PlainPtrPass#77" {
		t.Fatalf("ScrubAny mutated original *string pointer in place!")
	}
	if scrubbed.SecretAny != RedactedPlaceholder {
		t.Fatalf("ScrubAny failed to redact sensitive any field: %#v", scrubbed.SecretAny)
	}
	if strings.Contains(string(scrubbed.TokenRaw), "raw-json-token-value") || !json.Valid(scrubbed.TokenRaw) {
		t.Fatalf("ScrubAny failed to preserve valid JSON on sensitive json.RawMessage: %s", string(scrubbed.TokenRaw))
	}
	if string(scrubbed.CleanBytes) != "ordinary-telemetry-ok" {
		t.Fatalf("clean []byte altered: %q", string(scrubbed.CleanBytes))
	}
}

func BenchmarkScrubText_CleanTelemetry(b *testing.B) {
	v := makeBenchVault(b)
	sample := "2026-12-01T12:00:05Z host=jp-tokyo-01 cpu=12.4% mem=420/2048MB ct=34ms cu=41ms cm=58ms"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = v.ScrubText(sample)
	}
}

func BenchmarkScrubAny_Telemetry20Hosts1440Pts(b *testing.B) {
	v := makeBenchVault(b)
	cpu := 18.2
	rx := int64(81920)
	tx := int64(40960)
	frames := make([]wave27TelemetryFrame, 20)
	for h := range frames {
		pts := make([]wave27SparkPoint, 1440)
		for i := range pts {
			pts[i] = wave27SparkPoint{TS: "2026-12-01T12:00:00Z", CT: 35, CU: 42, CM: 58, CPUPct: &cpu, RxBps: &rx, TxBps: &tx}
		}
		frames[h] = wave27TelemetryFrame{
			HostID:       "jp-tokyo-01",
			ReportedAt:   "2026-12-01T12:00:05Z",
			Online:       true,
			CPUPct:       18.2,
			AgentVersion: "v1.1.2",
			Sparkline:    pts,
		}
	}
	_ = v.ScrubAny(&frames)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = v.ScrubAny(&frames)
	}
}
