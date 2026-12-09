package subscription_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/subscription"
)

func makeTestHy2Cert(t *testing.T, sni string) (string, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7),
		Subject:      pkix.Name{CommonName: sni},
		DNSNames:     []string{sni},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(3650 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("x509.CreateCertificate: %v", err)
	}
	sum := sha256.Sum256(der)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return string(pemBytes), hex.EncodeToString(sum[:])
}

func TestUpsertSelfHostedAnyTLSAndHysteria2CompilesPinnedCertAndFingerprint(t *testing.T) {
	ctx := context.Background()
	h := newSubHarness(t)
	certPEM, certSHA := makeTestHy2Cert(t, "www.bing.com")

	nodes, err := h.mgr.UpsertSelfHostedNodes(ctx, "jp-tokyo-01", []subscription.SelfHostedNodeSpec{
		{
			Name:             "JP-Tokyo-AnyTLS",
			Protocol:         "anytls",
			Server:           "198.51.100.21",
			Port:             10443,
			Password:         "anytls-shared-pass-1111111111111111",
			RealityServer:    "www.apple.com",
			RealityPublicKey: "yV2qB9K7n3P8mL4xR1tW6zC0vF5hJ2kN8pQ3sU7wY9A",
			RealityShortID:   "0123456789abcdef",
			IsPrimary:        true,
			Region:           "JP",
			Tier:             "quality",
		},
		{
			Name:          "JP-Tokyo-Hysteria2",
			Protocol:      "hysteria2",
			Server:        "198.51.100.21",
			Port:          12443,
			Password:      "hy2-shared-pass-2222222222222222",
			RealityServer: "www.bing.com",
			CertPEM:       certPEM,
			CertSHA256:    certSHA,
			IsPrimary:     false,
			Region:        "JP",
			Tier:          "quality",
		},
	})
	if err != nil {
		t.Fatalf("UpsertSelfHostedNodes(anytls+hysteria2): %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("expected 2 self-hosted nodes, got %d", len(nodes))
	}

	sbProf, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "SB SelfHosted Hy2",
		TargetFormat:     "singbox_mobile",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "sb-hy2-test",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile(singbox_mobile): %v", err)
	}
	sbCompiled, err := h.mgr.PreviewCompile(ctx, sbProf.ID)
	if err != nil {
		t.Fatalf("PreviewCompile(singbox_mobile): %v", err)
	}
	if !sbCompiled.OK ||
		!strings.Contains(sbCompiled.RedactedPreview, `"type": "hysteria2"`) ||
		!strings.Contains(sbCompiled.RedactedPreview, `"certificate":`) ||
		!strings.Contains(sbCompiled.RedactedPreview, "-----BEGIN CERTIFICATE-----") {
		t.Fatalf("expected compiled sing-box profile to pin Hysteria2 self-signed tls.certificate:\n%s", sbCompiled.RedactedPreview)
	}

	if sbBin, lerr := exec.LookPath("sing-box"); lerr == nil && sbBin != "" {
		var parsed map[string]any
		if uerr := json.Unmarshal([]byte(sbCompiled.RedactedPreview), &parsed); uerr != nil {
			t.Fatalf("compiled sing-box JSON invalid: %v", uerr)
		}
		cfgPath := filepath.Join(t.TempDir(), "compiled-sb.json")
		if werr := os.WriteFile(cfgPath, []byte(sbCompiled.RedactedPreview), 0o600); werr != nil {
			t.Fatalf("WriteFile: %v", werr)
		}
		if out, cerr := exec.Command(sbBin, "check", "-c", cfgPath).CombinedOutput(); cerr != nil {
			t.Fatalf("real `sing-box check` rejected compiled profile with self-signed Hysteria2: %v\n%s", cerr, string(out))
		}
	}

	mhProf, err := h.mgr.SaveSubscriptionProfile(ctx, subscription.SubscriptionProfile{
		Name:             "Mihomo SelfHosted Hy2",
		TargetFormat:     "clash_mihomo",
		RoutingProfileID: subscription.OfficialRoutingProfileID,
		StrictGuard:      true,
		PublishMode:      "local_export",
		FileSlug:         "mihomo-hy2-test",
	})
	if err != nil {
		t.Fatalf("SaveSubscriptionProfile(clash_mihomo): %v", err)
	}
	mhCompiled, err := h.mgr.PreviewCompile(ctx, mhProf.ID)
	if err != nil {
		t.Fatalf("PreviewCompile(clash_mihomo): %v", err)
	}
	if !mhCompiled.OK || !strings.Contains(mhCompiled.RedactedPreview, "type: hysteria2") || !strings.Contains(mhCompiled.RedactedPreview, certSHA) {
		t.Fatalf("expected compiled mihomo profile to include hysteria2 DER SHA-256 fingerprint %s:\n%s", certSHA, mhCompiled.RedactedPreview)
	}
}
