package ssh_test

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"routehelm/internal/config"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/testfixtures/sshserver"
	"routehelm/internal/vault"
)

func newTransportHarness(t *testing.T) (*store.Store, *vault.Vault, *ssh.Manager, *sshserver.Server, string) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "routehelm.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 31)
	}
	v, err := vault.OpenWithKey(st.DB(), key)
	if err != nil {
		t.Fatalf("vault.OpenWithKey: %v", err)
	}
	cfg, err := config.NewManager(filepath.Join(home, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	srv, err := sshserver.NewServer(t.TempDir())
	if err != nil {
		t.Fatalf("sshserver.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	pwMeta, err := v.Store(context.Background(), vault.ScopeSSH, "Test SSH PW", vault.KindSSHPassword, vault.SecretPayload{
		Secret:   sshserver.DefaultTestPassword,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("v.Store: %v", err)
	}

	mgr := ssh.NewManager(st, v, cfg, nil, nil)
	t.Cleanup(func() { _ = mgr.CloseAll() })
	return st, v, mgr, srv, pwMeta.Ref
}

// startTestSOCKS5Proxy spins up a real RFC 1928 no-auth SOCKS5 TCP relay for testing sshRouteMode="proxy".
func startTestSOCKS5Proxy(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	hits := &atomic.Int64{}

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(conn, hdr); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, hdr[1])
				if _, err := io.ReadFull(conn, methods); err != nil {
					return
				}
				_, _ = conn.Write([]byte{0x05, 0x00})

				req := make([]byte, 4)
				if _, err := io.ReadFull(conn, req); err != nil || req[0] != 0x05 || req[1] != 0x01 {
					return
				}
				var host string
				switch req[3] {
				case 0x01:
					ip := make([]byte, 4)
					if _, err := io.ReadFull(conn, ip); err != nil {
						return
					}
					host = net.IP(ip).String()
				case 0x04:
					ip := make([]byte, 16)
					if _, err := io.ReadFull(conn, ip); err != nil {
						return
					}
					host = net.IP(ip).String()
				case 0x03:
					lb := make([]byte, 1)
					if _, err := io.ReadFull(conn, lb); err != nil {
						return
					}
					dom := make([]byte, lb[0])
					if _, err := io.ReadFull(conn, dom); err != nil {
						return
					}
					host = string(dom)
				default:
					return
				}
				var portBuf [2]byte
				if _, err := io.ReadFull(conn, portBuf[:]); err != nil {
					return
				}
				port := binary.BigEndian.Uint16(portBuf[:])
				target, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)), 3*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer target.Close()
				hits.Add(1)
				_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				go func() {
					_, _ = io.Copy(target, conn)
					_ = target.Close()
				}()
				_, _ = io.Copy(conn, target)
			}(c)
		}
	}()
	return "socks5://" + ln.Addr().String(), hits
}

// startTestHTTPConnectProxy spins up a real HTTP CONNECT relay for testing sshRouteMode="proxy".
func startTestHTTPConnectProxy(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen http connect: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	hits := &atomic.Int64{}

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect {
					_, _ = io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
					return
				}
				target, err := net.DialTimeout("tcp", req.Host, 3*time.Second)
				if err != nil {
					_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer target.Close()
				hits.Add(1)
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				go func() {
					_, _ = io.Copy(target, br)
					_ = target.Close()
				}()
				_, _ = io.Copy(conn, target)
			}(c)
		}
	}()
	return "http://" + ln.Addr().String(), hits
}

// startTestJumpSSHServer spins up a minimal SSH server that handles `direct-tcpip` jump channels.
func startTestJumpSSHServer(t *testing.T) (int, *atomic.Int64) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("NewSignerFromKey: %v", err)
	}
	srvCfg := &gossh.ServerConfig{
		PasswordCallback: func(_ gossh.ConnMetadata, pass []byte) (*gossh.Permissions, error) {
			if string(pass) == sshserver.DefaultTestPassword {
				return &gossh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		},
	}
	srvCfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen jump ssh: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	hits := &atomic.Int64{}

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(raw net.Conn) {
				defer raw.Close()
				sconn, chans, reqs, err := gossh.NewServerConn(raw, srvCfg)
				if err != nil {
					return
				}
				defer sconn.Close()
				go gossh.DiscardRequests(reqs)
				for nc := range chans {
					if nc.ChannelType() != "direct-tcpip" {
						_ = nc.Reject(gossh.UnknownChannelType, "unsupported")
						continue
					}
					var payload struct {
						DestAddr string
						DestPort uint32
						OrigAddr string
						OrigPort uint32
					}
					if err := gossh.Unmarshal(nc.ExtraData(), &payload); err != nil {
						_ = nc.Reject(gossh.ConnectionFailed, "bad payload")
						continue
					}
					dst, err := net.DialTimeout("tcp", net.JoinHostPort(payload.DestAddr, fmt.Sprintf("%d", payload.DestPort)), 3*time.Second)
					if err != nil {
						_ = nc.Reject(gossh.ConnectionFailed, err.Error())
						continue
					}
					ch, chReqs, err := nc.Accept()
					if err != nil {
						_ = dst.Close()
						continue
					}
					hits.Add(1)
					go gossh.DiscardRequests(chReqs)
					go func() {
						defer ch.Close()
						defer dst.Close()
						go func() {
							_, _ = io.Copy(dst, ch)
							_ = dst.Close()
						}()
						_, _ = io.Copy(ch, dst)
					}()
				}
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, hits
}

func TestSSH4ModeTransportProxyJumpDirectAndValidation(t *testing.T) {
	st, _, mgr, srv, credRef := newTransportHarness(t)
	ctx := context.Background()

	// 1. ValidateSSHRoute & embedded credential rejection
	if _, err := ssh.ValidateSSHRoute("h1", "proxy", "socks5://user:secret@127.0.0.1:7890", "", "", ""); err == nil {
		t.Fatalf("expected embedded credentials in sshProxyUrl to be rejected")
	}
	if _, err := ssh.ValidateSSHRoute("h1", "proxy", "ftp://127.0.0.1:21", "", "", ""); err == nil {
		t.Fatalf("expected unsupported proxy scheme rejected")
	}
	if _, err := ssh.ValidateSSHRoute("h1", "jump", "", "h1", "", ""); !errors.Is(err, ssh.ErrJumpCycle) {
		t.Fatalf("expected self-jump rejected with ErrJumpCycle, got %v", err)
	}
	if _, err := ssh.ValidateSSHRoute("h1", "system", "", "", "", "javascript:alert(1)"); err == nil {
		t.Fatalf("expected javascript: consoleUrl rejected")
	}
	if mode, err := ssh.ValidateSSHRoute("h1", "proxy", "socks5://127.0.0.1:7890", "", "", "https://panel.example.com/vm/1"); err != nil || mode != "proxy" {
		t.Fatalf("expected valid proxy route & consoleUrl, got mode=%q err=%v", mode, err)
	}

	// 2. Real SSH over SOCKS5 proxy
	socksURL, socksHits := startTestSOCKS5Proxy(t)
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:           "host-via-socks",
		Name:         "Via SOCKS5",
		Host:         "127.0.0.1",
		Port:         srv.Port("jp-tokyo-01"),
		Username:     "root",
		CredRef:      credRef,
		SSHRouteMode: "proxy",
		SSHProxyURL:  socksURL,
	}); err != nil {
		t.Fatalf("UpsertHost socks: %v", err)
	}
	resSocks, err := mgr.ExecCommand(ctx, "host-via-socks", "echo socks_ok", ssh.ExecOptions{Timeout: 5 * time.Second})
	if err != nil || !strings.Contains(resSocks.Stdout, "socks_ok") || socksHits.Load() < 1 {
		t.Fatalf("SSH via SOCKS5 failed: res=%+v hits=%d err=%v", resSocks, socksHits.Load(), err)
	}

	// 3. Real SSH over HTTP CONNECT proxy
	httpProxyURL, httpHits := startTestHTTPConnectProxy(t)
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:           "host-via-http",
		Name:         "Via HTTP Connect",
		Host:         "127.0.0.1",
		Port:         srv.Port("jp-tokyo-01"),
		Username:     "root",
		CredRef:      credRef,
		SSHRouteMode: "proxy",
		SSHProxyURL:  httpProxyURL,
	}); err != nil {
		t.Fatalf("UpsertHost http proxy: %v", err)
	}
	resHTTP, err := mgr.ExecCommand(ctx, "host-via-http", "echo http_connect_ok", ssh.ExecOptions{Timeout: 5 * time.Second})
	if err != nil || !strings.Contains(resHTTP.Stdout, "http_connect_ok") || httpHits.Load() < 1 {
		t.Fatalf("SSH via HTTP CONNECT failed: res=%+v hits=%d err=%v", resHTTP, httpHits.Load(), err)
	}

	// 4. Real SSH over Jump Host (direct-tcpip) + cycle detection!
	jumpPort, jumpHits := startTestJumpSSHServer(t)
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:           "bastion-jump",
		Name:         "Bastion Jump",
		Host:         "127.0.0.1",
		Port:         jumpPort,
		Username:     "root",
		CredRef:      credRef,
		SSHRouteMode: "system",
	}); err != nil {
		t.Fatalf("UpsertHost bastion: %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:            "host-via-jump",
		Name:          "Target Behind Jump",
		Host:          "127.0.0.1",
		Port:          srv.Port("jp-tokyo-01"),
		Username:      "root",
		CredRef:       credRef,
		SSHRouteMode:  "jump",
		SSHJumpHostID: "bastion-jump",
	}); err != nil {
		t.Fatalf("UpsertHost jump target: %v", err)
	}
	resJump, err := mgr.ExecCommand(ctx, "host-via-jump", "echo jump_ok", ssh.ExecOptions{Timeout: 5 * time.Second})
	if err != nil || !strings.Contains(resJump.Stdout, "jump_ok") || jumpHits.Load() < 1 {
		t.Fatalf("SSH via Jump failed: res=%+v hits=%d err=%v", resJump, jumpHits.Load(), err)
	}

	// Mutual jump cycle A -> B -> A MUST fail fast with ErrJumpCycle!
	_ = st.UpsertHost(ctx, store.HostRecord{ID: "cyc-a", Name: "CycA", Host: "127.0.0.1", Port: jumpPort, Username: "root", CredRef: credRef, SSHRouteMode: "jump", SSHJumpHostID: "cyc-b"})
	_ = st.UpsertHost(ctx, store.HostRecord{ID: "cyc-b", Name: "CycB", Host: "127.0.0.1", Port: jumpPort, Username: "root", CredRef: credRef, SSHRouteMode: "jump", SSHJumpHostID: "cyc-a"})
	if _, _, err := mgr.GetOrDialClient(ctx, "cyc-a"); !errors.Is(err, ssh.ErrJumpCycle) {
		t.Fatalf("expected ErrJumpCycle on A->B->A jump loop, got %v", err)
	}

	// 5. Physical NIC filter & direct_nic loopback bind check
	for _, virt := range []string{"lo", "lo0", "wintun", "utun0", "sing-tun", "mihomo", "Clash", "wg0", "ts0", "tailscale0", "docker0", "podman0", "vEthernet (WSL)"} {
		if !ssh.IsVirtualOrTunnelInterface(virt) {
			t.Fatalf("expected %q classified as virtual/TUN interface", virt)
		}
	}
	for _, phys := range []string{"WLAN", "Ethernet", "Local Area Connection", "Local Area Connection 2", "Wi-Fi", "eth0", "enp3s0", "en0"} {
		if ssh.IsVirtualOrTunnelInterface(phys) {
			t.Fatalf("expected %q classified as physical interface", phys)
		}
	}
	// https:// proxy MUST attempt TLS handshake (failing cleanly against plain HTTP CONNECT listener instead of plaintext downgrade)
	httpsURL := strings.Replace(httpProxyURL, "http://", "https://", 1)
	_ = st.UpsertHost(ctx, store.HostRecord{
		ID:           "host-https-proxy-plain",
		Name:         "HTTPS Proxy Plain",
		Host:         "127.0.0.1",
		Port:         srv.Port("jp-tokyo-01"),
		Username:     "root",
		CredRef:      credRef,
		SSHRouteMode: "proxy",
		SSHProxyURL:  httpsURL,
	})
	if _, _, err := mgr.GetOrDialClient(ctx, "host-https-proxy-plain"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "tls") {
		t.Fatalf("expected https:// proxy against plain TCP listener to fail TLS handshake, got err=%v", err)
	}
	if _, _, err := ssh.ResolvePhysicalNICIP("wintun-fake-tun0", "1.1.1.1"); !errors.Is(err, ssh.ErrInvalidRoute) {
		t.Fatalf("expected TUN/missing NIC rejected with ErrInvalidRoute, got %v", err)
	}
	if err := st.UpsertHost(ctx, store.HostRecord{
		ID:           "host-direct-nic",
		Name:         "Direct NIC",
		Host:         "127.0.0.1",
		Port:         srv.Port("jp-tokyo-01"),
		Username:     "root",
		CredRef:      credRef,
		SSHRouteMode: "direct_nic",
		SSHBindNIC:   "127.0.0.1",
	}); err != nil {
		t.Fatalf("UpsertHost direct_nic: %v", err)
	}
	resDirect, err := mgr.ExecCommand(ctx, "host-direct-nic", "echo direct_nic_ok", ssh.ExecOptions{Timeout: 5 * time.Second})
	if err != nil || !strings.Contains(resDirect.Stdout, "direct_nic_ok") {
		t.Fatalf("SSH via direct_nic failed: res=%+v err=%v", resDirect, err)
	}
}
