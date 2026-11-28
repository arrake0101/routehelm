package releaseserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReleaseServerHappyPathAndSigning(t *testing.T) {
	srv, err := NewServer()
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	// 1. /_test/pubkey
	resp, err := http.Get(srv.BaseURL() + "/_test/pubkey")
	if err != nil {
		t.Fatalf("GET /_test/pubkey: %v", err)
	}
	var pk struct {
		Hex    string `json:"hex"`
		Base64 string `json:"base64"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&pk); err != nil {
		t.Fatalf("decode pubkey: %v", err)
	}
	resp.Body.Close()
	if pk.Hex != srv.PubKeyHex() || pk.Base64 != srv.PubKeyBase64() {
		t.Fatalf("pubkey mismatch: %+v", pk)
	}

	// 2. Stable and Beta manifests
	plat := runtime.GOOS + "/" + runtime.GOARCH
	for _, tc := range []struct {
		channel string
		wantVer string
	}{
		{"stable", "v2.1.0"},
		{"beta", "v2.2.0-beta.1"},
	} {
		r, err := http.Get(srv.ReleasesURL() + "/" + tc.channel + "/manifest.json")
		if err != nil {
			t.Fatalf("GET manifest %s: %v", tc.channel, err)
		}
		var m Manifest
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Fatalf("decode manifest: %v", err)
		}
		r.Body.Close()
		if m.Version != tc.wantVer || m.Channel != tc.channel {
			t.Fatalf("unexpected manifest %+v", m)
		}
		asset, ok := m.Assets[plat]
		if !ok {
			t.Fatalf("missing asset for %s", plat)
		}

		// Download full asset & verify SHA-256 + Ed25519
		ar, err := http.Get(asset.URL)
		if err != nil {
			t.Fatalf("GET asset: %v", err)
		}
		data, _ := io.ReadAll(ar.Body)
		ar.Body.Close()
		if int64(len(data)) != asset.Size {
			t.Fatalf("asset size mismatch: got %d want %d", len(data), asset.Size)
		}
		sum := sha256.Sum256(data)
		sumHex := hex.EncodeToString(sum[:])
		if sumHex != asset.SHA256 {
			t.Fatalf("sha256 mismatch: got %s want %s", sumHex, asset.SHA256)
		}
		pubBytes, _ := hex.DecodeString(pk.Hex)
		sigBytes, _ := hex.DecodeString(asset.Ed25519Sig)
		msg := CanonicalAssetMessage(tc.channel, m.Version, plat, asset.Size, asset.SHA256)
		if !ed25519.Verify(pubBytes, msg, sigBytes) {
			t.Fatalf("ed25519 signature verification failed")
		}
	}

	// 3. Mirror prefix & Range 206 partial content
	r, err := http.Get(srv.MirrorURL() + "/releases/stable/manifest.json")
	if err != nil {
		t.Fatalf("GET mirror manifest: %v", err)
	}
	var mm Manifest
	_ = json.NewDecoder(r.Body).Decode(&mm)
	r.Body.Close()
	mAsset := mm.Assets[plat]
	if !strings.Contains(mAsset.URL, "/mirror/releases/") {
		t.Fatalf("expected mirror asset URL, got %s", mAsset.URL)
	}

	req, _ := http.NewRequest(http.MethodGet, mAsset.URL, nil)
	req.Header.Set("Range", "bytes=1024-")
	pr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET Range: %v", err)
	}
	part, _ := io.ReadAll(pr.Body)
	pr.Body.Close()
	if pr.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", pr.StatusCode)
	}
	if int64(len(part)) != mAsset.Size-1024 {
		t.Fatalf("expected %d partial bytes, got %d", mAsset.Size-1024, len(part))
	}
}

func TestReleaseServerProxyAndFaultModes(t *testing.T) {
	srv, err := NewServer()
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	// 1. Proxy forwarding tags viaProxy: true
	proxyParsed, _ := url.Parse(srv.ProxyURL())
	proxiedClient := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyParsed)},
	}
	resp, err := proxiedClient.Get(srv.ReleasesURL() + "/stable/manifest.json")
	if err != nil {
		t.Fatalf("proxied GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 via proxy, got %d", resp.StatusCode)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 || !reqs[0].ViaProxy {
		t.Fatalf("expected 1 proxied request with ViaProxy=true, got %+v", reqs)
	}

	// Clear ledger via HTTP DELETE /_test/requests
	delReq, _ := http.NewRequest(http.MethodDelete, srv.BaseURL()+"/_test/requests", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /_test/requests: %v", err)
	}
	delResp.Body.Close()
	if len(srv.Requests()) != 0 {
		t.Fatalf("expected empty request log after DELETE")
	}

	// 2. Test /_test/version override
	vBody, _ := json.Marshal(map[string]string{"channel": "stable", "version": "v2.1.1"})
	vResp, err := http.Post(srv.BaseURL()+"/_test/version", "application/json", bytes.NewReader(vBody))
	if err != nil {
		t.Fatalf("POST /_test/version: %v", err)
	}
	vResp.Body.Close()
	mr, _ := http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	var m Manifest
	_ = json.NewDecoder(mr.Body).Decode(&m)
	mr.Body.Close()
	if m.Version != "v2.1.1" {
		t.Fatalf("expected v2.1.1, got %s", m.Version)
	}

	// 3. Fault modes via POST /_test/mode
	setModeHTTP := func(mode string) {
		b, _ := json.Marshal(map[string]string{"mode": mode})
		res, err := http.Post(srv.BaseURL()+"/_test/mode", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatalf("POST /_test/mode %s: %v", mode, err)
		}
		res.Body.Close()
	}

	plat := runtime.GOOS + "/" + runtime.GOARCH

	// tampered_sha256
	setModeHTTP(ModeTamperedSHA256)
	mr, _ = http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	_ = json.NewDecoder(mr.Body).Decode(&m)
	mr.Body.Close()
	ar, _ := http.Get(m.Assets[plat].URL)
	tamperedBytes, _ := io.ReadAll(ar.Body)
	ar.Body.Close()
	sum := sha256.Sum256(tamperedBytes)
	if hex.EncodeToString(sum[:]) == m.Assets[plat].SHA256 {
		t.Fatalf("expected tampered_sha256 asset bytes to differ from manifest sha256")
	}

	// tampered_ed25519_sig
	setModeHTTP(ModeTamperedEd25519Sig)
	mr, _ = http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	_ = json.NewDecoder(mr.Body).Decode(&m)
	mr.Body.Close()
	pubBytes, _ := hex.DecodeString(srv.PubKeyHex())
	sigBytes, _ := hex.DecodeString(m.Assets[plat].Ed25519Sig)
	msg := CanonicalAssetMessage("stable", m.Version, plat, m.Assets[plat].Size, m.Assets[plat].SHA256)
	if ed25519.Verify(pubBytes, msg, sigBytes) {
		t.Fatalf("expected tampered_ed25519_sig to fail verification")
	}

	// malformed_manifest
	setModeHTTP(ModeMalformedManifest)
	mr, _ = http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	var bad Manifest
	err = json.NewDecoder(mr.Body).Decode(&bad)
	mr.Body.Close()
	if err == nil {
		t.Fatalf("expected malformed_manifest JSON decode error")
	}

	// missing_sig
	setModeHTTP(ModeMissingSig)
	mr, _ = http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	_ = json.NewDecoder(mr.Body).Decode(&m)
	mr.Body.Close()
	if m.Assets[plat].Ed25519Sig != "" {
		t.Fatalf("expected empty sig in missing_sig mode")
	}

	// http_503
	setModeHTTP(ModeHTTP503)
	mr, _ = http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	mr.Body.Close()
	if mr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", mr.StatusCode)
	}

	// downgrade_version
	setModeHTTP(ModeDowngradeVersion)
	mr, _ = http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	_ = json.NewDecoder(mr.Body).Decode(&m)
	mr.Body.Close()
	if m.Version != "v0.9.0" {
		t.Fatalf("expected v0.9.0 in downgrade_version mode, got %s", m.Version)
	}

	// network_timeout
	setModeHTTP(ModeNetworkTimeout)
	tCtx, tCancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer tCancel()
	tReq, _ := http.NewRequestWithContext(tCtx, http.MethodGet, srv.ReleasesURL()+"/stable/manifest.json", nil)
	if _, err := http.DefaultClient.Do(tReq); err == nil {
		t.Fatalf("expected timeout error in network_timeout mode")
	}

	// mid_stream_abort
	setModeHTTP(ModeMidStreamAbort)
	mr, _ = http.Get(srv.ReleasesURL() + "/stable/manifest.json")
	_ = json.NewDecoder(mr.Body).Decode(&m)
	mr.Body.Close()
	firstResp, firstErr := http.Get(m.Assets[plat].URL)
	var firstBuf []byte
	if firstErr == nil {
		firstBuf, firstErr = io.ReadAll(firstResp.Body)
		firstResp.Body.Close()
	}
	if firstErr == nil && int64(len(firstBuf)) == m.Assets[plat].Size {
		t.Fatalf("expected mid_stream_abort on first asset fetch")
	}
	// Resume via Range
	rReq, _ := http.NewRequest(http.MethodGet, m.Assets[plat].URL, nil)
	rReq.Header.Set("Range", "bytes=131072-")
	rResp, err := http.DefaultClient.Do(rReq)
	if err != nil {
		t.Fatalf("resumed Range GET failed: %v", err)
	}
	rest, _ := io.ReadAll(rResp.Body)
	rResp.Body.Close()
	if rResp.StatusCode != http.StatusPartialContent || int64(len(firstBuf)+len(rest)) != m.Assets[plat].Size {
		t.Fatalf("Range resume mismatch: status=%d got=%d want=%d", rResp.StatusCode, len(firstBuf)+len(rest), m.Assets[plat].Size)
	}
}
