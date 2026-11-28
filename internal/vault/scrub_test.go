package vault

import (
	"context"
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
