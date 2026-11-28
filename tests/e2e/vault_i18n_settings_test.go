package e2e

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVaultOpaqueE2E(t *testing.T) {
	repoRoot := findRepoRoot(t)
	dataDir := filepath.Join(repoRoot, "data")
	beforeData := snapshotDataDir(t, dataDir)
	defer assertDataDirUnchanged(t, beforeData, dataDir)

	rig := startRig(t, rigOptions{})
	sse := rig.openSSE()

	// T1-F04-01: Store SSH & API key -> encrypted at rest, opaque vault:// handles, zero plaintext on disk
	sshSecret := "MySuperSecretSSH#2026"
	apiSecret := "sk-ocgo-live-secret-abcdef"
	var sshCred, apiCred struct {
		Ref   string `json:"ref"`
		Label string `json:"label"`
		Kind  string `json:"kind"`
		Hint  string `json:"hint"`
	}
	rig.rpc("VaultService.StoreCredential", map[string]any{
		"scope":    "ssh",
		"label":    "JP-Prod",
		"kind":     "ssh_password",
		"secret":   sshSecret,
		"username": "root",
	}, &sshCred)
	if !strings.HasPrefix(sshCred.Ref, "vault://ssh/") {
		t.Fatalf("unexpected ssh ref: %s", sshCred.Ref)
	}
	rig.rpc("VaultService.StoreCredential", map[string]any{
		"scope":  "providers",
		"label":  "OpenCode Go",
		"kind":   "llm_api_key",
		"secret": apiSecret,
	}, &apiCred)
	if !strings.HasPrefix(apiCred.Ref, "vault://providers/") {
		t.Fatalf("unexpected api ref: %s", apiCred.Ref)
	}

	// Scan ALL files under homeDir for plaintext secrets -> must be 0
	assertNoPlaintextInDir(t, rig.homeDir, []string{sshSecret, apiSecret})

	// T1-F04-02 & T2-F04-01: Bind refs to host & provider -> reference tracking + 409 delete guard
	var addHostRes struct {
		Host struct {
			ID      string `json:"id"`
			CredRef string `json:"credRef"`
		} `json:"host"`
	}
	rig.rpc("HostService.AddHost", map[string]any{
		"id":        "vault-ref-host",
		"name":      "JP-Vault-Ref",
		"host":      "127.0.0.1",
		"port":      rig.sshSrv.Port("jp-tokyo-01"),
		"username":  "root",
		"credRef":   sshCred.Ref,
		"skipProbe": true,
	}, &addHostRes)

	var settings map[string]any
	rig.rpc("SettingsService.GetSettings", nil, &settings)
	ocgo := settings["agent"].(map[string]any)["providers"].(map[string]any)["opencode-go"].(map[string]any)
	ocgo["secretRef"] = apiCred.Ref
	ocgo["enabled"] = true
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "agent.providers.opencode-go", "value": ocgo},
	})

	var refs []map[string]any
	rig.rpc("VaultService.ListReferences", map[string]string{"ref": sshCred.Ref}, &refs)
	if len(refs) == 0 {
		t.Fatalf("expected non-empty references for %s", sshCred.Ref)
	}
	var apiRefs []map[string]any
	rig.rpc("VaultService.ListReferences", map[string]string{"ref": apiCred.Ref}, &apiRefs)
	if len(apiRefs) == 0 {
		t.Fatalf("expected non-empty references for %s", apiCred.Ref)
	}

	// Attempt delete referenced SSH credential -> 409 credential_in_use
	st, _, rErr, _ := rig.rpcRaw("VaultService.DeleteCredential", map[string]string{"ref": sshCred.Ref})
	if st != http.StatusConflict || rErr == nil || rErr.Code != "credential_in_use" {
		t.Fatalf("expected 409 credential_in_use, got status=%d err=%+v", st, rErr)
	}

	// T1-F04-03: Rotate credential preserving vault:// handle & reference; verify old secret fails & new works
	rotatedPass := rig.sshSrv.ClientEd25519PrivateKeyPEM() // rotate to default password after testing wrong secret, or rotate to DefaultTestPassword!
	rig.rpc("VaultService.RotateCredential", map[string]any{
		"ref": sshCred.Ref,
		"input": map[string]any{
			"scope":    "ssh",
			"label":    "JP-Prod",
			"kind":     "ssh_password",
			"secret":   "WrongRotatedPass#999",
			"username": "root",
		},
	}, nil)
	// Opening PTY with wrong rotated secret must fail auth
	stFail, _, errFail, _ := rig.rpcRaw("SSHService.OpenOrAttachPTY", map[string]any{
		"hostId": "vault-ref-host", "cols": 80, "rows": 24,
	})
	if stFail == http.StatusOK || errFail == nil {
		t.Fatalf("expected SSH auth failure with wrong rotated secret, got status=%d", stFail)
	}
	_ = rotatedPass
	// Rotate back to real Fixture #1 password -> same vault:// handle now succeeds
	rig.rpc("VaultService.RotateCredential", map[string]any{
		"ref": sshCred.Ref,
		"input": map[string]any{
			"scope":    "ssh",
			"label":    "JP-Prod",
			"kind":     "ssh_password",
			"secret":   rig.sshSrv.ClientEd25519PrivateKeyPEM(),
			"username": "root",
		},
	}, nil)
	//Wait: cred kind was ssh_password; let's rotate with DefaultTestPassword!
	rig.rpc("VaultService.RotateCredential", map[string]any{
		"ref": sshCred.Ref,
		"input": map[string]any{
			"scope":    "ssh",
			"label":    "JP-Prod",
			"kind":     "ssh_password",
			"secret":   "Tr0ub4dor&3!TestPass",
			"username": "root",
		},
	}, nil)
	var ptyRes struct {
		SessionID string `json:"sessionId"`
	}
	rig.rpc("SSHService.OpenOrAttachPTY", map[string]any{
		"hostId": "vault-ref-host", "cols": 80, "rows": 24,
	}, &ptyRes)
	rig.rpc("SSHService.CloseSession", map[string]string{"sessionId": ptyRes.SessionID}, nil)

	// T1-F04-04: Store & safely delete unreferenced credential
	var tempCred struct {
		Ref string `json:"ref"`
	}
	rig.rpc("VaultService.StoreCredential", map[string]any{
		"scope":  "generic",
		"label":  "TempUnused",
		"kind":   "generic_secret",
		"secret": "TempSecretValue-99",
	}, &tempCred)
	rig.rpc("VaultService.DeleteCredential", map[string]string{"ref": tempCred.Ref}, nil)
	var listAfter []struct {
		Ref string `json:"ref"`
	}
	rig.rpc("VaultService.ListCredentials", map[string]string{}, &listAfter)
	for _, c := range listAfter {
		if c.Ref == tempCred.Ref {
			t.Fatalf("deleted credential %s still listed", tempCred.Ref)
		}
	}

	// T1-F04-05 & T2-F04-06: Full-chain redaction (LogService, SSE, special chars)
	specialSecret := "RouteHelm$ecret!42"
	rig.rpc("VaultService.StoreCredential", map[string]any{
		"scope":  "generic",
		"label":  "SpecialCharSecret",
		"kind":   "generic_secret",
		"secret": specialSecret,
	}, nil)
	var logRes map[string]any
	rig.rpc("LogService.PublishClientAudit", map[string]any{
		"category": "alert",
		"level":    "warn",
		"source":   "auth.probe",
		"message":  "Authorization: Bearer " + specialSecret + " and raw " + sshSecret,
	}, &logRes)
	logBytes, _ := json.Marshal(logRes)
	if strings.Contains(string(logBytes), specialSecret) || strings.Contains(string(logBytes), sshSecret) {
		t.Fatalf("log entry leaked plaintext secret: %s", string(logBytes))
	}
	if !strings.Contains(string(logBytes), "[REDACTED_SECRET]") {
		t.Fatalf("expected [REDACTED_SECRET] marker in scrubbed log: %s", string(logBytes))
	}
	if _, ok := sse.waitFor("logs:entry", func(data string) bool {
		return strings.Contains(data, "[REDACTED_SECRET]") && !strings.Contains(data, specialSecret)
	}, 3*time.Second); !ok {
		t.Fatalf("did not observe scrubbed logs:entry SSE event")
	}

	// T2-F04-04: Empty secret rejected & 64 KB PEM key boundary succeeds
	stEmpty, _, _, _ := rig.rpcRaw("VaultService.StoreCredential", map[string]any{
		"scope": "ssh", "label": "   ", "kind": "ssh_password", "secret": "",
	})
	if stEmpty == http.StatusOK {
		t.Fatalf("expected empty secret/label to fail validation")
	}
	bigPEM := "-----BEGIN OPENSSH PRIVATE KEY-----\n" + strings.Repeat("A", 64*1024) + "\n-----END OPENSSH PRIVATE KEY-----\n"
	var bigCred struct {
		Ref  string `json:"ref"`
		Hint string `json:"hint"`
	}
	rig.rpc("VaultService.StoreCredential", map[string]any{
		"scope": "ssh", "label": "BigPEM-64K", "kind": "ssh_private_key", "secret": bigPEM,
	}, &bigCred)
	if bigCred.Ref == "" || len(bigCred.Hint) > 128 {
		t.Fatalf("unexpected 64KB PEM cred meta: %+v", bigCred)
	}

	// T2-F04-03 & T2-F04-05: Encrypted backup export, tamper rejection, and clean restore into fresh profile
	var backupBlob string
	rig.rpc("VaultService.ExportEncryptedBackup", map[string]string{"passphrase": "backup-pass-2026"}, &backupBlob)
	if strings.Contains(backupBlob, sshSecret) || strings.Contains(backupBlob, apiSecret) {
		t.Fatalf("encrypted backup blob contains plaintext secret")
	}
	rawBlob, err := base64.StdEncoding.DecodeString(backupBlob)
	if err != nil || len(rawBlob) < 16 {
		t.Fatalf("decode backup blob: err=%v len=%d", err, len(rawBlob))
	}
	tampered := append([]byte(nil), rawBlob...)
	tampered[len(tampered)-5] ^= 0x55
	tamperedB64 := base64.StdEncoding.EncodeToString(tampered)
	stTamper, _, _, _ := rig.rpcRaw("VaultService.ImportEncryptedBackup", map[string]string{
		"base64Blob": tamperedB64,
		"passphrase": "backup-pass-2026",
	})
	if stTamper == http.StatusOK {
		t.Fatalf("expected tampered vault backup import to fail AES-GCM verification")
	}

	rig2 := startRig(t, rigOptions{})
	var restoredCount int
	rig2.rpc("VaultService.ImportEncryptedBackup", map[string]string{
		"base64Blob": backupBlob,
		"passphrase": "backup-pass-2026",
	}, &restoredCount)
	if restoredCount < 3 {
		t.Fatalf("expected >= 3 restored credentials, got %d", restoredCount)
	}

	// T1-F04-06 & T2-F04-02: Non-destructive legacy import from W:\project\routehelm\data/ + malformed UTF-8 cred_ssh_c651a57a.hint
	var impRep struct {
		HostsImported       int      `json:"hostsImported"`
		CredentialsImported int      `json:"credentialsImported"`
		CredentialsLocked   int      `json:"credentialsLocked"`
		SanitizedHints      int      `json:"sanitizedHints"`
		Warnings            []string `json:"warnings"`
	}
	rig2.rpc("VaultService.ImportLegacyFromDataDir", map[string]string{"dataDir": "data"}, &impRep)
	if impRep.CredentialsImported+impRep.CredentialsLocked == 0 {
		t.Fatalf("expected legacy credentials imported/locked from data/, got %+v", impRep)
	}
	if impRep.SanitizedHints == 0 {
		t.Fatalf("expected sanitizedHints > 0 for cred_ssh_c651a57a.hint, got %+v", impRep)
	}
	var legacyCreds []map[string]any
	rig2.rpc("VaultService.ListCredentials", map[string]string{}, &legacyCreds)
	bLegacy, _ := json.Marshal(legacyCreds)
	if !json.Valid(bLegacy) {
		t.Fatalf("legacy credentials response invalid JSON")
	}
	assertDataDirUnchanged(t, beforeData, dataDir)

	// End-of-test full-directory scan verifying zero plaintext secrets persisted to SQLite/logs/backups
	assertNoPlaintextInDir(t, rig.homeDir, []string{
		sshSecret, apiSecret, "WrongRotatedPass#999", "Tr0ub4dor&3!TestPass", "TempSecretValue-99", specialSecret,
	})
	assertNoPlaintextInDir(t, rig2.homeDir, []string{
		sshSecret, apiSecret, "Tr0ub4dor&3!TestPass", specialSecret,
	})
}

func TestI18nOpaqueE2E(t *testing.T) {
	jaPack := `{
  "core.shell.nav.hosts": "ホスト",
  "core.shell.nav.workflows": "ワークフロー",
  "core.shell.nav.settings": "設定",
  "core.xss.probe": "<script>window.__xss=1</script>Save",
  "settings.emptyKey": "",
  "settings.nullKey": null
}`
	rig := startRig(t, rigOptions{
		PreSeedLocales: map[string]string{
			"ja-JP": jaPack,
			"zh-TW": `{"core.shell.nav.hosts":"主機"}`,
			"de-DE": `{ broken json`,
			"fr-FR": `{"settings":{"title":null,"empty":""}}`,
		},
	})

	// T1-F05-01: Switch zh-CN -> en-US -> auto -> zh-CN
	rig.rpc("I18nService.SetUILocale", map[string]string{"locale": "en-US"}, nil)
	var enCat map[string]string
	rig.rpc("I18nService.GetCatalog", map[string]string{"locale": "en-US"}, &enCat)
	if enCat["core.shell.nav.hosts"] != "Hosts" {
		t.Fatalf("expected en-US core.shell.nav.hosts=Hosts, got %q", enCat["core.shell.nav.hosts"])
	}

	// T1-F05-02 & T1-F05-03 & T2-F05-01..03: External ja-JP pack discovery + en-US key-level fallback + malformed JSON resilience
	var locales []struct {
		Code  string `json:"code"`
		Valid bool   `json:"valid"`
		Error string `json:"error"`
	}
	rig.rpc("I18nService.ListLocales", nil, &locales)
	foundJA := false
	foundDE := false
	for _, loc := range locales {
		if loc.Code == "ja-JP" {
			foundJA = true
			if !loc.Valid || loc.Error != "" {
				t.Fatalf("expected valid ja-JP locale, got: %+v", loc)
			}
		}
		if loc.Code == "de-DE" {
			foundDE = true
			if loc.Valid || strings.TrimSpace(loc.Error) == "" {
				t.Fatalf("expected malformed de-DE marked valid=false with non-empty error, got: %+v", loc)
			}
		}
	}
	if !foundJA {
		t.Fatalf("expected ja-JP in ListLocales, got %+v", locales)
	}
	if !foundDE {
		t.Fatalf("expected malformed de-DE surfaced in ListLocales, got %+v", locales)
	}

	var deCat map[string]string
	rig.rpc("I18nService.GetCatalog", map[string]string{"locale": "de-DE"}, &deCat)
	if deCat["core.shell.nav.hosts"] != "Hosts" {
		t.Fatalf("expected malformed de-DE GetCatalog to fall back to en-US, got %q", deCat["core.shell.nav.hosts"])
	}

	rig.rpc("I18nService.SetUILocale", map[string]string{"locale": "ja-JP"}, nil)
	var jaCat map[string]string
	rig.rpc("I18nService.GetCatalog", map[string]string{"locale": "ja-JP"}, &jaCat)
	if jaCat["core.shell.nav.hosts"] != "ホスト" {
		t.Fatalf("expected translated ja-JP key, got %q", jaCat["core.shell.nav.hosts"])
	}
	if jaCat["core.shell.logbar.expand"] == "" || jaCat["core.shell.logbar.expand"] != enCat["core.shell.logbar.expand"] {
		t.Fatalf("expected missing ja-JP key to fall back to en-US (%q), got %q", enCat["core.shell.logbar.expand"], jaCat["core.shell.logbar.expand"])
	}
	if v, ok := jaCat["settings.emptyKey"]; ok && v != "" {
		t.Fatalf("expected settings.emptyKey omitted or empty, got %q", v)
	}
	if v, ok := jaCat["settings.nullKey"]; ok && v != "" {
		t.Fatalf("expected settings.nullKey omitted or empty (never \"null\"), got %q", v)
	}

	// T2-F05-02: fr-FR null/empty fallback
	var frCat map[string]string
	rig.rpc("I18nService.GetCatalog", map[string]string{"locale": "fr-FR"}, &frCat)
	if frCat["core.shell.nav.hosts"] != "Hosts" {
		t.Fatalf("expected fr-FR fallback to en-US, got %q", frCat["core.shell.nav.hosts"])
	}

	// T1-F05-04: Independent agent.replyLanguage
	rig.rpc("I18nService.SetAgentReplyLanguage", map[string]string{"policy": "follow-ui"}, nil)
	var cfg map[string]any
	rig.rpc("SettingsService.GetSettings", nil, &cfg)
	if cfg["ui"].(map[string]any)["locale"] != "ja-JP" {
		t.Fatalf("expected ui.locale=ja-JP")
	}
	if cfg["agent"].(map[string]any)["replyLanguage"] != "follow-ui" {
		t.Fatalf("expected agent.replyLanguage=follow-ui")
	}

	// T1-F05-05 & T1-F08-03/04: export.refundTicketLocale = en-US under zh-CN UI
	rig.rpc("I18nService.SetUILocale", map[string]string{"locale": "zh-CN"}, nil)
	rig.rpc("I18nService.SetRefundTicketLocale", map[string]string{"locale": "en-US"}, nil)
	rig.addDefaultHost("bad-vps-04", "password", false)

	var enEv struct {
		Locale      string `json:"locale"`
		PlainText   string `json:"plainText"`
		ZeroWrite   bool   `json:"zeroWrite"`
		IsPureASCII bool   `json:"isPureAscii"`
	}
	rig.rpc("HostService.BuildRefundEvidence", map[string]any{
		"hostId": "bad-vps-04",
		"reason": "Fraud threshold exceeded",
	}, &enEv)
	if enEv.Locale != "en-US" || !enEv.ZeroWrite || !enEv.IsPureASCII || !strings.Contains(enEv.PlainText, "Fraud") || !strings.Contains(enEv.PlainText, "0 bytes") {
		t.Fatalf("expected English zero-write refund ticket under zh-CN UI, got: %+v", enEv)
	}
	if containsCJK(enEv.PlainText) {
		t.Fatalf("expected pure ASCII/English refund ticket for en-US, got CJK in: %s", enEv.PlainText)
	}

	// Switch refundTicketLocale to zh-CN and re-export
	rig.rpc("I18nService.SetRefundTicketLocale", map[string]string{"locale": "zh-CN"}, nil)
	var zhEv struct {
		Locale    string `json:"locale"`
		PlainText string `json:"plainText"`
	}
	rig.rpc("HostService.BuildRefundEvidence", map[string]any{
		"hostId": "bad-vps-04",
		"reason": "欺诈分超标",
	}, &zhEv)
	if zhEv.Locale != "zh-CN" || !containsCJK(zhEv.PlainText) {
		t.Fatalf("expected zh-CN refund ticket, got: %+v", zhEv)
	}

	// T2-F05-05: Unknown locale in pre-seeded settings.json boots cleanly
	var baseSettings map[string]any
	rig.rpc("SettingsService.GetSettings", nil, &baseSettings)
	baseSettings["ui"].(map[string]any)["locale"] = "xx-MISSING"
	rawSeed, _ := json.MarshalIndent(baseSettings, "", "  ")
	rigMissing := startRig(t, rigOptions{PreSeedSettingsJSON: string(rawSeed)})
	var catMissing map[string]string
	rigMissing.rpc("I18nService.GetCatalog", map[string]string{"locale": "xx-MISSING"}, &catMissing)
	if catMissing["core.shell.nav.hosts"] != "Hosts" {
		t.Fatalf("expected unknown locale to fall back to en-US, got %q", catMissing["core.shell.nav.hosts"])
	}
}

func TestSettingsSchemaAndHITL(t *testing.T) {
	rig := startRig(t, rigOptions{})

	// T1-F06-01: settings.json initialized cleanly with schema
	rawDisk, err := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	var diskCfg map[string]any
	if err := json.Unmarshal(rawDisk, &diskCfg); err != nil {
		t.Fatalf("unmarshal disk settings.json: %v", err)
	}
	if diskCfg["$schema"] != "routehelm://schemas/settings.v1.json" {
		t.Fatalf("unexpected $schema: %v", diskCfg["$schema"])
	}

	// T1-F06-02 & T1-F06-03: Two-way sync + low-risk UndoLast
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "appearance.density", "value": "compact"},
		{"path": "appearance.radius", "value": 12},
		{"path": "appearance.overrides", "value": map[string]string{"--rh-primary": "#0d9488"}},
	})
	var rawJSON string
	rig.rpc("SettingsService.GetRawJSON", nil, &rawJSON)
	if !strings.Contains(rawJSON, `"compact"`) || !strings.Contains(rawJSON, `"#0d9488"`) {
		t.Fatalf("expected patched appearance in GetRawJSON: %s", rawJSON)
	}

	var undone map[string]any
	rig.rpc("SettingsService.UndoLast", nil, &undone)
	if undone["appearance"].(map[string]any)["density"] != "balanced" {
		t.Fatalf("UndoLast did not revert density to balanced: %+v", undone)
	}

	// Edit terminal.fontSize via SaveRawJSON (low-risk)
	rig.rpc("SettingsService.GetRawJSON", nil, &rawJSON)
	modRaw := strings.Replace(rawJSON, `"fontSize": 12`, `"fontSize": 14`, 1)
	var saveOut struct {
		Applied bool `json:"applied"`
	}
	rig.rpc("SettingsService.SaveRawJSON", map[string]string{"raw": modRaw, "caller": "user"}, &saveOut)
	if !saveOut.Applied {
		t.Fatalf("expected low-risk SaveRawJSON to apply immediately")
	}

	// T1-F06-04 & T2-F06-03 & T2-F06-04: High-risk HITL returns 200 {applied:false, hitlCard}; forged token -> 400 invalid_token; Reject keeps disk unchanged; Approve writes
	beforeHighRisk, _ := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	var patchRes struct {
		Applied  bool `json:"applied"`
		HITLCard *struct {
			Token      string `json:"token"`
			UnifiedDiff string `json:"unifiedDiff"`
		} `json:"hitlCard"`
	}
	rig.rpc("SettingsService.Patch", map[string]any{
		"caller": "user",
		"ops": []map[string]any{
			{"path": "updater.downloadPolicy", "value": "auto-download"},
			{"path": "agent.capabilities.sftpTransfer", "value": true},
		},
	}, &patchRes)
	if patchRes.Applied || patchRes.HITLCard == nil || patchRes.HITLCard.Token == "" {
		t.Fatalf("expected HITL card without immediate apply: %+v", patchRes)
	}
	afterBlockedDisk, _ := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	if string(beforeHighRisk) != string(afterBlockedDisk) {
		t.Fatalf("high-risk patch mutated settings.json before HITL approval!")
	}

	// Forged token must return 400 invalid_token
	stForged, _, errForged, _ := rig.rpcRaw("SettingsService.ApprovePatch", map[string]string{"token": "hitl_forged_999"})
	if stForged != http.StatusBadRequest || errForged == nil || errForged.Code != "invalid_token" {
		t.Fatalf("expected 400 invalid_token, got status=%d err=%+v", stForged, errForged)
	}

	// RejectPatch keeps disk unchanged
	rig.rpc("SettingsService.RejectPatch", map[string]string{"token": patchRes.HITLCard.Token}, nil)
	afterRejectDisk, _ := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	if string(beforeHighRisk) != string(afterRejectDisk) {
		t.Fatalf("settings.json mutated after RejectPatch!")
	}

	// Re-propose workflow.autoBackup and ApprovePatch -> persists to disk
	rig.patchSettingsApproved("user", []map[string]any{
		{"path": "workflow.autoBackup", "value": false},
	})
	afterApproveDisk, _ := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	if !strings.Contains(string(afterApproveDisk), `"autoBackup": false`) {
		t.Fatalf("expected approved autoBackup=false on disk")
	}

	// T1-F06-05 & T2-F05-04 & T2-F06-05: Theme Slice Export strips sensitive & non-theme keys; Import strips non-theme keys
	var slice map[string]any
	rig.rpc("SettingsService.ExportThemeSlice", nil, &slice)
	sliceBytes, _ := json.Marshal(slice)
	for _, forbidden := range []string{"vault://", "opencode-go", "endpoint", "locale", "updater", "downloadPolicy"} {
		if strings.Contains(string(sliceBytes), forbidden) {
			t.Fatalf("exported theme slice leaked %q: %s", forbidden, string(sliceBytes))
		}
	}

	maliciousTheme := `{
  "schemaVersion": 2,
  "name": "custom-teal",
  "mode": "dark",
  "appearance": {"mode": "dark", "theme": "obsidian-charcoal-v2", "density": "compact", "radius": 6},
  "terminalPalette": {"background": "#080a0d", "foreground": "#e2e8f0", "cursor": "#38bdf8", "selectionBackground": "#1e3a5f"},
  "ui": {"locale": "en-US"},
  "updater": {"mirrorUrl": "http://evil.local"},
  "agent": {"autonomy": "hot-preview"}
}`
	var impTheme struct {
		StrippedKeys []string `json:"strippedKeys"`
	}
	rig.rpc("SettingsService.ImportThemeSlice", map[string]string{"rawJson": maliciousTheme}, &impTheme)
	if len(impTheme.StrippedKeys) == 0 {
		t.Fatalf("expected strippedKeys from malicious theme import")
	}
	var afterImportCfg map[string]any
	rig.rpc("SettingsService.GetSettings", nil, &afterImportCfg)
	if afterImportCfg["ui"].(map[string]any)["locale"] != "zh-CN" {
		t.Fatalf("theme import mutated ui.locale!")
	}
	if afterImportCfg["updater"].(map[string]any)["mirrorUrl"] != nil && afterImportCfg["updater"].(map[string]any)["mirrorUrl"] != "" {
		t.Fatalf("theme import mutated updater.mirrorUrl!")
	}

	// T1-F06-06 & T2-F06-06: WCAG 2.1 AA audit passes on presets and flags low-contrast overrides
	var presets []struct {
		ID     string            `json:"id"`
		Tokens map[string]string `json:"tokens"`
	}
	rig.rpc("SettingsService.GetThemePresets", nil, &presets)
	if len(presets) < 2 {
		t.Fatalf("expected >= 2 builtin presets")
	}
	for _, p := range presets {
		var rep struct {
			Passed   bool    `json:"passed"`
			MinRatio float64 `json:"minRatio"`
		}
		rig.rpc("SettingsService.AuditThemeWCAG", map[string]any{"tokens": p.Tokens}, &rep)
		if !rep.Passed || rep.MinRatio < 4.5 {
			t.Fatalf("preset %s failed WCAG AA: %+v", p.ID, rep)
		}
	}
	lowContrast := map[string]string{
		"--rh-bg-canvas":  "#f7f8fa",
		"--rh-bg-surface": "#ffffff",
		"--rh-text-primary": "#94a3b8",
	}
	var badWCAG struct {
		Passed bool `json:"passed"`
	}
	rig.rpc("SettingsService.AuditThemeWCAG", map[string]any{"tokens": lowContrast}, &badWCAG)
	if badWCAG.Passed {
		t.Fatalf("expected low-contrast override to fail WCAG AA")
	}

	// T2-F06-01 & T2-F06-02: Invalid JSON, schema violations, and plaintext secretRef rejected without corrupting disk
	beforeInvalidDisk, _ := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	for _, badRaw := range []string{
		`{ bad json`,
		strings.Replace(rawJSON, `"locale": "zh-CN"`, `"locale": 12345`, 1),
		strings.Replace(rawJSON, `"radius": 8`, `"radius": -5`, 1),
		strings.Replace(rawJSON, `"enabled": false`, `"enabled": false, "secretRef": "sk-plaintext-raw-key-1234"`, 1),
	} {
		st, _, _, _ := rig.rpcRaw("SettingsService.SaveRawJSON", map[string]string{"raw": badRaw, "caller": "user"})
		if st == http.StatusOK {
			t.Fatalf("expected invalid/plaintext settings.json to be rejected: %s", badRaw)
		}
	}
	afterInvalidDisk, _ := os.ReadFile(filepath.Join(rig.homeDir, "settings.json"))
	if string(beforeInvalidDisk) != string(afterInvalidDisk) {
		t.Fatalf("invalid SaveRawJSON corrupted settings.json on disk")
	}
}

func assertNoPlaintextInDir(t *testing.T, root string, secrets []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, ent os.DirEntry, walkErr error) error {
		if walkErr != nil || ent.IsDir() {
			return walkErr
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, s := range secrets {
			if strings.Contains(string(raw), s) {
				t.Fatalf("plaintext secret %q found in %s", s, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

func containsCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) {
			return true
		}
	}
	return false
}
