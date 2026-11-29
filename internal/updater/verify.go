package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

// Default embedded release public key (overridable via -ldflags in release builds;
// env override ROUTEHELM_UPDATER_PUBKEY is compiled out when building with -tags release).
const defaultPubKeyHex = "6f6d4d2c9c53b5a7d2c1b0e4f8a9c6d3e1b2a4c5d6e7f8091a2b3c4d5e6f7081"

var ReleasePubKeyHex = defaultPubKeyHex

// ResolvePublicKey returns the Ed25519 release verification key.
// In non-release/test builds, ROUTEHELM_UPDATER_PUBKEY may override the embedded key.
func ResolvePublicKey() (ed25519.PublicKey, error) {
	raw := overridePubKeyEnv()
	if raw == "" {
		raw = strings.TrimSpace(ReleasePubKeyHex)
	}
	if key, err := decodeKeyOrSig(raw, ed25519.PublicKeySize); err == nil {
		return ed25519.PublicKey(key), nil
	}
	return nil, fmt.Errorf("%w: invalid ed25519 public key", ErrSignatureInvalid)
}

func CanonicalAssetMessage(channel, version, platform string, size int64, sha256Hex string) []byte {
	return []byte(fmt.Sprintf("routehelm-release-v1\n%s\n%s\n%s\n%d\n%s", channel, version, platform, size, strings.ToLower(strings.TrimSpace(sha256Hex))))
}

// VerifyFile enforces both SHA-256 digest and Ed25519 signature verification.
func VerifyFile(filePath string, asset ManifestAsset, channel, version, platform string, pub ed25519.PublicKey) error {
	expectedSHA := strings.ToLower(strings.TrimSpace(asset.SHA256))
	sigRaw := strings.TrimSpace(asset.Ed25519Sig)
	if expectedSHA == "" || sigRaw == "" {
		return ErrMissingSignature
	}
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid public key length", ErrSignatureInvalid)
	}

	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open downloaded asset: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	if asset.Size > 0 && info.Size() != asset.Size {
		return fmt.Errorf("%w: file size %d != manifest size %d", ErrDigestMismatch, info.Size(), asset.Size)
	}

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("hash downloaded asset: %w", err)
	}
	actualSHA := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(expectedSHA)) != 1 {
		return fmt.Errorf("%w: got %s want %s", ErrDigestMismatch, actualSHA, expectedSHA)
	}

	sigBytes, err := decodeKeyOrSig(sigRaw, ed25519.SignatureSize)
	if err != nil {
		return fmt.Errorf("%w: malformed ed25519 signature: %v", ErrSignatureInvalid, err)
	}
	msg := CanonicalAssetMessage(channel, version, platform, info.Size(), actualSHA)
	if !ed25519.Verify(pub, msg, sigBytes) {
		return ErrSignatureInvalid
	}
	return nil
}

func decodeKeyOrSig(raw string, wantLen int) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if len(s) == wantLen*2 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == wantLen {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == wantLen {
			return b, nil
		}
	}
	return nil, fmt.Errorf("expected %d bytes in hex or base64", wantLen)
}
