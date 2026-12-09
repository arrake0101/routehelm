package probe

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
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routehelm/internal/vault"
)

func generateTestSelfSignedPEM(t *testing.T, sni string) (certPEM, derSHA256 string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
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

func TestBuildSingBoxOutboundAndShareURIForSelfSignedHysteria2(t *testing.T) {
	ctx := context.Background()
	v := openProbeTestVault(t)
	certPEM, certSHA := generateTestSelfSignedPEM(t, "www.bing.com")

	const hy2Secret = "hy2-super-secret-password-987654321"
	meta, err := v.Store(ctx, vault.ScopeNode, "hy2-test", vault.KindNodeSecret, vault.SecretPayload{
		Secret: hy2Secret,
	})
	if err != nil {
		t.Fatalf("vault.Store: %v", err)
	}

	rawTgt := SpeedtestProtocolTarget{
		Protocol:          "hy2",
		Host:              "198.51.100.88",
		Port:              12443,
		ServerName:        "www.bing.com",
		CertPEM:           certPEM,
		CertSHA256:        certSHA,
		PasswordSecretRef: meta.Ref,
		NodeName:          "US-LAX-01",
	}
	resolved, gotRef, err := resolveProtocolTargetSecrets(ctx, v, rawTgt)
	if err != nil {
		t.Fatalf("resolveProtocolTargetSecrets: %v", err)
	}
	if resolved.Protocol != "hysteria2" || resolved.Password != hy2Secret || gotRef != meta.Ref {
		t.Fatalf("unexpected resolved Hysteria2 target: proto=%q ref=%q", resolved.Protocol, gotRef)
	}
	if !canBuildSingBoxOutbound(resolved) {
		t.Fatalf("expected canBuildSingBoxOutbound(hysteria2)=true")
	}

	outbound := buildSingBoxOutbound(resolved, "", net.ParseIP("192.168.1.20"))
	if outbound["type"] != "hysteria2" || outbound["password"] != hy2Secret {
		t.Fatalf("unexpected hysteria2 outbound: %+v", outbound)
	}
	tlsMap, ok := outbound["tls"].(map[string]any)
	if !ok {
		t.Fatalf("expected tls map on hysteria2 outbound: %+v", outbound)
	}
	if _, hasUTLS := tlsMap["utls"]; hasUTLS {
		t.Fatalf("QUIC hysteria2 outbound MUST NOT include uTLS block: %+v", tlsMap)
	}
	certLines, ok := tlsMap["certificate"].([]string)
	if !ok || len(certLines) < 3 || certLines[0] != "-----BEGIN CERTIFICATE-----" {
		t.Fatalf("expected inline PEM certificate lines on hysteria2 outbound tls, got %+v", tlsMap["certificate"])
	}

	fullURI, redactedURI := buildProtocolShareURIs(resolved, "US-LAX-01")
	if !strings.HasPrefix(fullURI, "hysteria2://"+hy2Secret+"@198.51.100.88:12443?") ||
		!strings.Contains(fullURI, "pinSHA256="+certSHA) ||
		!strings.HasSuffix(fullURI, "#US-LAX-01-Hysteria2") {
		t.Fatalf("unexpected hysteria2 share URI: %q", fullURI)
	}
	if strings.Contains(redactedURI, hy2Secret) || !strings.Contains(redactedURI, "[REDACTED]") {
		t.Fatalf("redacted hysteria2 URI leaked secret: %q", redactedURI)
	}

	// Validate the generated isolated sing-box client config with the real sing-box binary if present!
	if sbBin, lerr := exec.LookPath("sing-box"); lerr == nil && sbBin != "" {
		// Strip bind_interface/inet4_bind_address for host-agnostic `sing-box check`
		sbCfg := buildIsolatedSingBoxConfig(resolved, 29080, "", nil, "198.51.100.88")
		cfgBytes, merr := json.MarshalIndent(sbCfg, "", "  ")
		if merr != nil {
			t.Fatalf("json.MarshalIndent: %v", merr)
		}
		cfgPath := filepath.Join(t.TempDir(), "hy2-client.json")
		if werr := os.WriteFile(cfgPath, cfgBytes, 0o600); werr != nil {
			t.Fatalf("WriteFile: %v", werr)
		}
		if out, cerr := exec.Command(sbBin, "check", "-c", cfgPath).CombinedOutput(); cerr != nil {
			t.Fatalf("real `sing-box check` rejected Hysteria2 self-signed TLS client config: %v\n%s", cerr, string(out))
		}
	}
}
