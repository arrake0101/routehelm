package vault

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestProtectorAndRHK1RoundTrip(t *testing.T) {
	blob, err := SealWithPassphrase([]byte("secret-payload-xyz"), "pass-123")
	if err != nil {
		t.Fatalf("SealWithPassphrase: %v", err)
	}
	plain, err := OpenWithPassphrase(blob, "pass-123")
	if err != nil {
		t.Fatalf("OpenWithPassphrase: %v", err)
	}
	if string(plain) != "secret-payload-xyz" {
		t.Fatalf("unexpected plain: %q", string(plain))
	}

	// Tamper detection
	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := OpenWithPassphrase(tampered, "pass-123"); err == nil {
		t.Fatalf("expected tampered ciphertext to fail")
	}

	// Platform master key wrap/unwrap
	keyPath := filepath.Join(t.TempDir(), "vault.key")
	rawKey := testKey32()
	wrapped, err := protectMasterKey(rawKey, keyPath)
	if err != nil {
		t.Fatalf("protectMasterKey: %v", err)
	}
	unwrapped, err := unprotectMasterKey(wrapped, keyPath)
	if err != nil {
		t.Fatalf("unprotectMasterKey: %v", err)
	}
	if !bytes.Equal(rawKey, unwrapped) {
		t.Fatalf("unwrapped master key mismatch")
	}

	// Open via disk master key path
	db := openTestDB(t)
	v, err := Open(db, keyPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if len(v.masterKey) != 32 {
		t.Fatalf("expected 32-byte master key")
	}
}
