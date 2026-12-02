package vault

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestScrubTextAndScrubAny(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	v, err := OpenWithKey(db, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	meta, err := v.Store(ctx, ScopeSSH, "Prod SSH", KindSSHPassword, SecretPayload{
		Secret: "MySuperSecret!Pass42",
	})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	rawLog := strings.Join([]string{
		"using handle " + meta.Ref + " and legacy cred_ssh_50e98e80",
		"raw=MySuperSecret!Pass42",
		"proxy=socks5://alice:hunter2@127.0.0.1:1080",
		"proxyAt=socks5://alice:P@ssw0rd!@1.2.3.4:1080",
		"header Authorization: Bearer tok_live_abcdefghijklmnop",
		"openai=sk-proj-1234567890abcdef123456",
		"KomariToken=km_live_998877",
		"AccessToken=\"km_test_abc12345\"",
		"ClientSecret: MyCamelCaseSecret!42",
		"密码为TopSecretCJK99",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabcdef123456\n-----END OPENSSH PRIVATE KEY-----",
	}, " | ")

	scrubbed := v.ScrubText(rawLog)
	if !strings.Contains(scrubbed, meta.Ref) {
		t.Fatalf("expected vault:// handle preserved, got: %s", scrubbed)
	}
	if !strings.Contains(scrubbed, "cred_ssh_50e98e80") {
		t.Fatalf("expected legacy cred_ handle preserved, got: %s", scrubbed)
	}
	if !strings.Contains(scrubbed, "socks5://alice:[REDACTED_SECRET]@1.2.3.4:1080") {
		t.Fatalf("expected @ in URL password fully redacted without suffix leak, got: %s", scrubbed)
	}
	for _, leak := range []string{
		"MySuperSecret!Pass42",
		"hunter2",
		"P@ssw0rd!",
		"ssw0rd!",
		"tok_live_abcdefghijklmnop",
		"sk-proj-1234567890abcdef123456",
		"km_live_998877",
		"km_test_abc12345",
		"MyCamelCaseSecret!42",
		"TopSecretCJK99",
		"abcdef123456",
	} {
		if strings.Contains(scrubbed, leak) {
			t.Fatalf("found secret leak %q in scrubbed text: %s", leak, scrubbed)
		}
	}

	// ScrubAny must recursively scrub exported struct fields (e.g. CredentialMeta.Label)
	scrubbedMeta := v.ScrubAny(CredentialMeta{
		Ref:   meta.Ref,
		Label: "sk-ant-api03-secretinlabel999",
		Kind:  KindLLMAPIKey,
		Hint:  "****99",
	}).(CredentialMeta)
	if scrubbedMeta.Ref != meta.Ref {
		t.Fatalf("expected struct vault:// ref preserved, got %s", scrubbedMeta.Ref)
	}
	if strings.Contains(scrubbedMeta.Label, "secretinlabel999") {
		t.Fatalf("struct Label leaked secret: %s", scrubbedMeta.Label)
	}

	nested := v.ScrubAny(map[string]any{
		"secretRef": meta.Ref,
		"password":  "PlainPassword123",
		"nested": []any{
			map[string]any{"msg": "failed with MySuperSecret!Pass42"},
		},
	}).(map[string]any)

	if nested["secretRef"] != meta.Ref {
		t.Fatalf("expected secretRef handle preserved, got %v", nested["secretRef"])
	}
	if nested["password"] != RedactedPlaceholder {
		t.Fatalf("expected password field redacted, got %v", nested["password"])
	}
	inner := nested["nested"].([]any)[0].(map[string]any)
	if strings.Contains(inner["msg"].(string), "MySuperSecret!Pass42") {
		t.Fatalf("nested secret leaked: %v", inner["msg"])
	}

	// Generic structs/maps with Token / "token" must still be redacted to [REDACTED_SECRET]
	type genericTokenStruct struct {
		Token string `json:"token"`
		Label string `json:"label"`
	}
	scrubbedTok := v.ScrubAny(genericTokenStruct{
		Token: "tok_generic_live_123456",
		Label: "ok",
	}).(genericTokenStruct)
	if scrubbedTok.Token != RedactedPlaceholder {
		t.Fatalf("expected generic struct Token redacted to %q, got %q", RedactedPlaceholder, scrubbedTok.Token)
	}
	scrubbedMap := v.ScrubAny(map[string]any{
		"token": "tok_map_live_654321",
	}).(map[string]any)
	if scrubbedMap["token"] != RedactedPlaceholder {
		t.Fatalf("expected map token redacted to %q, got %v", RedactedPlaceholder, scrubbedMap["token"])
	}
}

func TestScrubText_JSONKeysSensitiveHeadersAndTruncatedPEM(t *testing.T) {
	db := openTestDB(t)
	v, err := OpenWithKey(db, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	raw := `{"password":"RawJsonPass999","apiKey":"RawJsonApiKey888","x-api-key":"RawXApiKey777","access_key":"AKIA123456","secret_key":"SuperSecretKey99","vaultRef":"vault://ssh/keep-me"}
Authorization: Bearer raw_bearer_token_abc123
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW`

	out := v.ScrubText(raw)
	for _, leak := range []string{
		"RawJsonPass999",
		"RawJsonApiKey888",
		"RawXApiKey777",
		"AKIA123456",
		"SuperSecretKey99",
		"raw_bearer_token_abc123",
		"b3BlbnNzaC1rZXktdjEAAAAABG5vbmU",
	} {
		if strings.Contains(out, leak) {
			t.Fatalf("ScrubText leaked %q in output:\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "vault://ssh/keep-me") {
		t.Fatalf("expected vault:// handle preserved, got:\n%s", out)
	}
	if !strings.Contains(out, RedactedPlaceholder) {
		t.Fatalf("expected %s placeholder in scrubbed text", RedactedPlaceholder)
	}

	scrubbedHeaders := v.ScrubAny(map[string]any{
		"x-api-key":     "HdrKeySecret123",
		"authorization": "Basic dXNlcjpwYXNz",
		"access_key":    "AccessKeyVal123",
		"secret_key":    "SecretKeyVal456",
		"safeRef":       "vault://providers/oai-1",
	}).(map[string]any)
	for _, k := range []string{"x-api-key", "authorization", "access_key", "secret_key"} {
		if scrubbedHeaders[k] != RedactedPlaceholder {
			t.Fatalf("expected ScrubAny[%q] redacted, got %v", k, scrubbedHeaders[k])
		}
	}
	if scrubbedHeaders["safeRef"] != "vault://providers/oai-1" {
		t.Fatalf("expected vault ref preserved, got %v", scrubbedHeaders["safeRef"])
	}
}


func TestScrubSourceCodePreservesShellSyntaxAndBlocksSecrets(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	v, err := OpenWithKey(db, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}

	const activeSecret = "RegisteredFlowSecret_2026!"
	meta, err := v.Store(ctx, ScopeFlow, "Flow Secret", KindFlowSecret, SecretPayload{
		Secret: activeSecret,
	})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	// 1. Clean shell/YAML source code MUST survive ScrubSourceCode byte-identically!
	cleanShell := strings.Join([]string{
		"#!/usr/bin/env sh",
		"set -eu",
		`REALITY_PRIVATE_KEY="${REALITY_PRIVATE_KEY:-}"`,
		`REALITY_PRIVATE_KEY="$(printf '%s\n' "$KP" | awk '/PrivateKey:/{print $2}')"`,
		`printf 'anytls_password=%s\n' "$PASS" > "$RH_SECRETS_FILE"`,
		`curl -H "Authorization: Bearer $API_SECRET" "https://user:${PASS}@example.com/api"`,
		`# vault handle: ` + meta.Ref,
	}, "\n")
	if got := v.ScrubSourceCode(cleanShell); got != cleanShell {
		t.Fatalf("ScrubSourceCode mangled clean shell script!\nwant:\n%s\ngot:\n%s", cleanShell, got)
	}

	// 2. Registered Vault secrets & structured secrets MUST STILL be scrubbed in ScrubSourceCode!
	dirtyShell := strings.Join([]string{
		`REALITY_PRIVATE_KEY="${REALITY_PRIVATE_KEY:-}"`,
		`echo "` + activeSecret + `"`,
		`TOKEN=sk-proj-1234567890abcdef123456`,
		`GH=ghp_1234567890abcdefghij1234567890`,
		`SLACK=xoxb-1234567890-abcdef123456`,
		`URL=https://admin:RealHardcodedPass99@db.example.com/app`,
		`Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9`,
		"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQ==\n-----END PRIVATE KEY-----",
	}, "\n")
	scrubbed := v.ScrubSourceCode(dirtyShell)
	for _, leaked := range []string{
		activeSecret,
		"sk-proj-1234567890abcdef123456",
		"ghp_1234567890abcdefghij1234567890",
		"xoxb-1234567890-abcdef123456",
		"RealHardcodedPass99",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		"MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQ==",
	} {
		if strings.Contains(scrubbed, leaked) {
			t.Fatalf("ScrubSourceCode leaked %q in:\n%s", leaked, scrubbed)
		}
	}
	if !strings.Contains(scrubbed, `REALITY_PRIVATE_KEY="${REALITY_PRIVATE_KEY:-}"`) {
		t.Fatalf("ScrubSourceCode mangled clean line alongside secrets:\n%s", scrubbed)
	}

	// 3. ScrubSourceAny preserves file-path keys containing "password" while scrubbing secrets inside them
	payload := map[string]any{
		"fileContents": map[string]string{
			"scripts/01-rotate-password/run.sh": cleanShell + "\n# leaked " + activeSecret,
		},
		"apiKey": "must-still-be-redacted-if-non-path",
	}
	out, ok := v.ScrubSourceAny(payload).(map[string]any)
	if !ok {
		t.Fatalf("ScrubSourceAny unexpected type: %T", out)
	}
	if out["apiKey"] != RedactedPlaceholder {
		t.Fatalf("ScrubSourceAny should still redact sensitive non-path field apiKey, got %v", out["apiKey"])
	}
	fc := out["fileContents"].(map[string]string)
	scriptOut := fc["scripts/01-rotate-password/run.sh"]
	if !strings.Contains(scriptOut, `${REALITY_PRIVATE_KEY:-}`) || strings.Contains(scriptOut, activeSecret) {
		t.Fatalf("ScrubSourceAny mishandled password-named script path:\n%s", scriptOut)
	}
}

func TestScrubJSONAndReKVSecretEscapeSafety(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	v, err := OpenWithKey(db, testKey32())
	if err != nil {
		t.Fatalf("OpenWithKey: %v", err)
	}
	const activeSecret = "VaultActiveSecret#2026Z"
	meta, err := v.Store(ctx, ScopeFlow, "CFSM Secret", KindAPIKey, SecretPayload{
		Secret: activeSecret,
	})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	// 1. Repeated ScrubText passes on JSON-escaped template / already-redacted KV pairs MUST NEVER eat \" escapes.
	samples := []string{
		`{"yaml":"cfsm_api_secret: \"{{params.cfsm_api_secret}}\"\n"}`,
		`{"yaml":"cfsm_api_secret: \"[REDACTED_SECRET]\"\n"}`,
		`{"yaml":"api_token: \"{{vault://flow/abc}}\"\n"}`,
	}
	for _, sample := range samples {
		cur := sample
		for pass := 1; pass <= 3; pass++ {
			cur = v.ScrubText(cur)
			if !json.Valid([]byte(cur)) {
				t.Fatalf("ScrubText pass %d corrupted valid JSON!\ninput:  %s\noutput: %s", pass, sample, cur)
			}
		}
		if cur != sample {
			t.Fatalf("ScrubText unexpectedly mutated safe JSON sample!\nwant: %s\ngot:  %s", sample, cur)
		}
	}

	// 2. ScrubJSON over realistic PartsJSON (flow_inspect/flow_upsert + sensitive numeric fields + real secrets).
	parts := []map[string]any{
		{
			"type":     "tool-result",
			"toolName": "flow_inspect",
			"result": map[string]any{
				"rawYaml": "params:\n  cfsm_api_secret: \"{{params.cfsm_api_secret}}\"\n  leaked: " + activeSecret + "\n",
				"fileContents": map[string]any{
					"scripts/03-deploy-singbox/run.sh": "REALITY_PRIVATE_KEY=\"${REALITY_PRIVATE_KEY:-}\"\nawk '/PrivateKey:/{print $2}'\n# leak: sk-proj-1234567890abcdef123456\n",
				},
			},
		},
		{
			"type": "data",
			"payload": map[string]any{
				"token_count":     json.Number("9007199254740993"),
				"secret_version":  json.Number("2"),
				"cfsm_api_secret": "{{params.cfsm_api_secret}}",
				"api_key":         meta.Ref,
				"password":        "RealHardcodedPass99",
			},
		},
	}
	rawBytes, err := json.Marshal(parts)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	pass1 := v.ScrubJSON(string(rawBytes))
	if !json.Valid([]byte(pass1)) {
		t.Fatalf("ScrubJSON pass 1 produced invalid JSON: %s", pass1)
	}
	pass2 := v.ScrubJSON(pass1)
	pass3 := v.ScrubJSON(pass2)
	if pass2 != pass1 || pass3 != pass1 {
		t.Fatalf("ScrubJSON is not idempotent across repeated passes!\npass1: %s\npass2: %s\npass3: %s", pass1, pass2, pass3)
	}
	// Real secrets MUST be gone.
	for _, leaked := range []string{activeSecret, "sk-proj-1234567890abcdef123456", "RealHardcodedPass99"} {
		if strings.Contains(pass1, leaked) {
			t.Fatalf("ScrubJSON leaked %q in: %s", leaked, pass1)
		}
	}
	// Template placeholders, Vault refs, shell syntax, and 64-bit json.Number precision MUST be preserved.
	for _, mustKeep := range []string{
		`{{params.cfsm_api_secret}}`,
		`${REALITY_PRIVATE_KEY:-}`,
		`awk '/PrivateKey:/{print $2}'`,
		meta.Ref,
		`9007199254740993`,
	} {
		if !strings.Contains(pass1, mustKeep) {
			t.Fatalf("ScrubJSON failed to preserve %q in: %s", mustKeep, pass1)
		}
	}

	// 3. Malformed non-JSON input falls back safely to ScrubText without panic and still redacts secrets.
	malformed := `{"broken": "cfsm_api_secret=` + activeSecret + `"`
	fb := v.ScrubJSON(malformed)
	if strings.Contains(fb, activeSecret) {
		t.Fatalf("ScrubJSON fallback leaked secret: %s", fb)
	}
}
