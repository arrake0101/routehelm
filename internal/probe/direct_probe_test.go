package probe

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"routehelm/internal/ssh"
)

func setDirectProbeHooksForTest(t *testing.T, hooks *directProbeHooks) {
	t.Helper()
	directProbeHooksMu.Lock()
	directProbeTestCfg = hooks
	directProbeHooksMu.Unlock()
	t.Cleanup(func() {
		directProbeHooksMu.Lock()
		directProbeTestCfg = nil
		directProbeHooksMu.Unlock()
	})
}

// startMockUDPDNSServer boots a minimal RFC 1035 UDP DNS server on 127.0.0.1:0
// returning the configured A (type 1) and/or AAAA (type 28) records for any query.
func startMockUDPDNSServer(t *testing.T, aRecords []string, aaaaRecords []string) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock UDP DNS: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })

	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, rerr := pc.ReadFrom(buf)
			if rerr != nil {
				return
			}
			if n < 12 {
				continue
			}
			// Find end of QNAME (starts at byte 12)
			idx := 12
			for idx < n && buf[idx] != 0 {
				l := int(buf[idx])
				idx += l + 1
			}
			if idx+5 > n {
				continue
			}
			qEnd := idx + 5 // null byte + QTYPE(2) + QCLASS(2)
			qType := binary.BigEndian.Uint16(buf[idx+1 : idx+3])

			var records [][]byte
			switch qType {
			case 1: // A
				for _, ipStr := range aRecords {
					if ip := net.ParseIP(ipStr).To4(); ip != nil {
						rr := []byte{
							0xc0, 0x0c, // pointer to QNAME at offset 12
							0x00, 0x01, // TYPE A
							0x00, 0x01, // CLASS IN
							0x00, 0x00, 0x00, 0x3c, // TTL 60
							0x00, 0x04, // RDLENGTH 4
							ip[0], ip[1], ip[2], ip[3],
						}
						records = append(records, rr)
					}
				}
			case 28: // AAAA
				for _, ipStr := range aaaaRecords {
					ip := net.ParseIP(ipStr)
					if ip != nil && ip.To4() == nil {
						ip16 := ip.To16()
						rr := append([]byte{
							0xc0, 0x0c,
							0x00, 0x1c, // TYPE AAAA
							0x00, 0x01, // CLASS IN
							0x00, 0x00, 0x00, 0x3c,
							0x00, 0x10, // RDLENGTH 16
						}, ip16...)
						records = append(records, rr)
					}
				}
			}

			resp := make([]byte, 0, qEnd+len(records)*32)
			hdr := make([]byte, 12)
			copy(hdr[0:2], buf[0:2])                            // TXID
			binary.BigEndian.PutUint16(hdr[2:4], 0x8180)        // Standard response, recursion available, NOERROR
			binary.BigEndian.PutUint16(hdr[4:6], 1)             // QDCOUNT
			binary.BigEndian.PutUint16(hdr[6:8], uint16(len(records))) // ANCOUNT
			resp = append(resp, hdr...)
			resp = append(resp, buf[12:qEnd]...)
			for _, rr := range records {
				resp = append(resp, rr...)
			}
			_, _ = pc.WriteTo(resp, addr)
		}
	}()

	return pc.LocalAddr().String()
}

func TestProbePhysicalDirectTCP_BypassesFakeIPViaPhysicalUDPDNS(t *testing.T) {
	// Start a mock physical-NIC UDP DNS returning real IP 203.0.113.44,
	// while system DNS is poisoned with Clash/mihomo TUN FakeIP 198.19.4.231.
	dnsAddr := startMockUDPDNSServer(t, []string{"203.0.113.44"}, nil)

	var dialedNetwork, dialedAddr string
	var dialedLocalIP net.IP
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("127.0.0.1"), nil
		},
		udpDNSServers4: []string{dnsAddr},
		dohEndpoints4:  []directDoHEndpoint{},
		systemLookup: func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("198.19.4.231")}}, nil
		},
		dialTCP: func(_ context.Context, network, addr string, localIP net.IP, _ time.Duration) (net.Conn, error) {
			dialedNetwork = network
			dialedAddr = addr
			dialedLocalIP = localIP
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		},
	})

	res := ProbePhysicalDirectTCP(context.Background(), "hk-nat.example.com", 44939, "WLAN")
	if !res.PhysicalDirectReachable {
		t.Fatalf("expected reachable via clean physical UDP DNS, got %+v", res)
	}
	if res.ResolvedIP != "203.0.113.44" {
		t.Fatalf("expected ResolvedIP=203.0.113.44, got %+v", res)
	}
	if !res.TunBypassVerified || res.PhysicalNicName != "WLAN" || res.ErrorCode != "" {
		t.Fatalf("unexpected direct probe metadata: %+v", res)
	}
	if dialedNetwork != "tcp4" || dialedAddr != "203.0.113.44:44939" || dialedLocalIP == nil {
		t.Fatalf("expected tcp4 dial to 203.0.113.44:44939 bound to physical localIP, got net=%q addr=%q local=%v", dialedNetwork, dialedAddr, dialedLocalIP)
	}
}

func TestProbePhysicalDirectTCP_FallsBackToDoHWhenUDP53ReturnsFakeIP(t *testing.T) {
	// UDP/53 is hijacked and returns FakeIP 198.19.4.231; DoH returns real IP 198.51.100.88.
	hijackedDNS := startMockUDPDNSServer(t, []string{"198.19.4.231"}, nil)
	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("type") != "A" {
			_ = json.NewEncoder(w).Encode(map[string]any{"Status": 0, "Answer": []any{}})
			return
		}
		w.Header().Set("Content-Type", "application/dns-json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Status": 0,
			"Answer": []map[string]any{
				{"type": 5, "data": "alias.example.net."},
				{"type": 1, "data": "198.19.4.231"},  // FakeIP must be filtered!
				{"type": 1, "data": "198.51.100.88"}, // Real IP selected!
			},
		})
	}))
	defer dohSrv.Close()

	var dialedAddr string
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("127.0.0.1"), nil
		},
		udpDNSServers4: []string{hijackedDNS},
		dohEndpoints4:  []directDoHEndpoint{{baseURL: dohSrv.URL + "/dns-query"}},
		systemLookup: func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("198.19.4.231")}}, nil
		},
		dialTCP: func(_ context.Context, _, addr string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialedAddr = addr
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		},
	})

	res := ProbePhysicalDirectTCP(context.Background(), "hijacked.example.com", 44939, "")
	if !res.PhysicalDirectReachable || res.ResolvedIP != "198.51.100.88" || dialedAddr != "198.51.100.88:44939" {
		t.Fatalf("expected DoH fallback to bypass hijacked UDP/53 FakeIP, got res=%+v dialed=%q", res, dialedAddr)
	}
}

func TestProbePhysicalDirectTCP_DetectsFakeIPWithoutDialTimeout(t *testing.T) {
	// 1. Literal FakeIP target -> fast-fail with fakeip_blocked and zero TCP dials.
	dialCount := 0
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialCount++
			return nil, errors.New("must not dial FakeIP")
		},
	})
	resLiteral := ProbePhysicalDirectTCP(context.Background(), "198.19.4.231", 44939, "WLAN")
	if resLiteral.PhysicalDirectReachable || resLiteral.ErrorCode != DirectProbeErrFakeIPBlocked || resLiteral.ResolvedIP != "198.19.4.231" || dialCount != 0 {
		t.Fatalf("expected fast fakeip_blocked on literal FakeIP, got res=%+v dials=%d", resLiteral, dialCount)
	}

	// 2. Domain where physical DNS/DoH fail and system DNS returns ONLY FakeIP -> fast-fail with fakeip_blocked.
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		udpDNSServers4: []string{},
		dohEndpoints4:  []directDoHEndpoint{},
		systemLookup: func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("198.18.0.55")}}, nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialCount++
			return nil, errors.New("must not dial FakeIP")
		},
	})
	resDomain := ProbePhysicalDirectTCP(context.Background(), "tun-only.example.com", 44939, "WLAN")
	if resDomain.PhysicalDirectReachable || resDomain.ErrorCode != DirectProbeErrFakeIPBlocked || resDomain.ResolvedIP != "198.18.0.55" || dialCount != 0 {
		t.Fatalf("expected fakeip_blocked when only FakeIP resolved, got res=%+v dials=%d", resDomain, dialCount)
	}
}

func TestProbePhysicalDirectTCP_IPv6OnlyDomainHandlingAndLANFallback(t *testing.T) {
	// 1. IPv6-only domain on IPv4-only NIC -> ipv6_unavailable.
	v6DNS := startMockUDPDNSServer(t, nil, []string{"2001:db8::99"})
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, target string) (string, net.IP, error) {
			if ip := net.ParseIP(target); ip != nil && ip.To4() == nil {
				return "", nil, fmt.Errorf("%w: physical interface WLAN has no usable IP for target %s", ssh.ErrInvalidRoute, target)
			}
			return "WLAN", net.ParseIP("127.0.0.1"), nil
		},
		udpDNSServers4: []string{v6DNS},
		dohEndpoints4:  []directDoHEndpoint{},
		systemLookup: func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return nil, &net.DNSError{Err: "no such host", Name: "v6only.example.com"}
		},
	})
	resNoV6 := ProbePhysicalDirectTCP(context.Background(), "v6only.example.com", 22, "WLAN")
	if resNoV6.PhysicalDirectReachable || resNoV6.ErrorCode != DirectProbeErrIPv6Unavailable || resNoV6.ResolvedIP != "2001:db8::99" {
		t.Fatalf("expected ipv6_unavailable on IPv4-only NIC, got %+v", resNoV6)
	}

	// 2. IPv6-only domain on dual-stack NIC -> switches to NIC IPv6 and dials tcp6.
	var dialedNet, dialedAddr string
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, target string) (string, net.IP, error) {
			if ip := net.ParseIP(target); ip != nil && ip.To4() == nil {
				return "WLAN", net.ParseIP("2001:db8::1"), nil
			}
			return "WLAN", net.ParseIP("127.0.0.1"), nil
		},
		udpDNSServers4: []string{v6DNS},
		dohEndpoints4:  []directDoHEndpoint{},
		dialTCP: func(_ context.Context, network, addr string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialedNet = network
			dialedAddr = addr
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		},
	})
	resDual := ProbePhysicalDirectTCP(context.Background(), "v6only.example.com", 2222, "WLAN")
	if !resDual.PhysicalDirectReachable || resDual.ResolvedIP != "2001:db8::99" || dialedNet != "tcp6" || dialedAddr != "[2001:db8::99]:2222" {
		t.Fatalf("expected dual-stack switch to tcp6, got res=%+v net=%q addr=%q", resDual, dialedNet, dialedAddr)
	}

	// 3. Internal LAN /etc/hosts domain (public DNS empty, system DNS returns real LAN IP).
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		udpDNSServers4: []string{},
		dohEndpoints4:  []directDoHEndpoint{},
		systemLookup: func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("192.168.31.50")}}, nil
		},
		dialTCP: func(_ context.Context, _, addr string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialedAddr = addr
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		},
	})
	resLAN := ProbePhysicalDirectTCP(context.Background(), "nas.lan", 22, "WLAN")
	if !resLAN.PhysicalDirectReachable || resLAN.ResolvedIP != "192.168.31.50" || dialedAddr != "192.168.31.50:22" {
		t.Fatalf("expected LAN /etc/hosts fallback to succeed, got res=%+v addr=%q", resLAN, dialedAddr)
	}
}

func TestProbePhysicalDirectTCP_FailoverSecondIPAndErrorCodes(t *testing.T) {
	// 1. Multi-A DNS record: 1st IP refused, 2nd IP succeeds!
	dnsAddr := startMockUDPDNSServer(t, []string{"203.0.113.10", "203.0.113.11"}, nil)
	attempts := 0
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("127.0.0.1"), nil
		},
		udpDNSServers4: []string{dnsAddr},
		dohEndpoints4:  []directDoHEndpoint{},
		dialTCP: func(_ context.Context, _, addr string, _ net.IP, _ time.Duration) (net.Conn, error) {
			attempts++
			if strings.HasPrefix(addr, "203.0.113.10:") {
				return nil, &net.OpError{Op: "dial", Net: "tcp4", Err: syscall.Errno(wsaeConnRefused)}
			}
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		},
	})
	resFailover := ProbePhysicalDirectTCP(context.Background(), "rr.example.com", 443, "WLAN")
	if !resFailover.PhysicalDirectReachable || resFailover.ResolvedIP != "203.0.113.11" || attempts != 2 {
		t.Fatalf("expected failover to second resolved IP, got res=%+v attempts=%d", resFailover, attempts)
	}

	// 2. Connection refused -> connection_refused
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp4", Err: syscall.Errno(wsaeConnRefused)}
		},
	})
	resRefused := ProbePhysicalDirectTCP(context.Background(), "203.0.113.99", 44939, "WLAN")
	if resRefused.PhysicalDirectReachable || resRefused.ErrorCode != DirectProbeErrConnRefused {
		t.Fatalf("expected connection_refused, got %+v", resRefused)
	}

	// 3. Timeout -> timeout
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			return nil, context.DeadlineExceeded
		},
	})
	resTimeout := ProbePhysicalDirectTCP(context.Background(), "203.0.113.99", 44939, "WLAN")
	if resTimeout.PhysicalDirectReachable || resTimeout.ErrorCode != DirectProbeErrTimeout {
		t.Fatalf("expected timeout, got %+v", resTimeout)
	}

	// 4. SSH banner failure when verifySSHBanner=true -> ssh_banner_failed
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go func() {
				_, _ = c2.Write([]byte("HTTP/1.1 400 Bad Request\r\n"))
				_ = c2.Close()
			}()
			return c1, nil
		},
	})
	resBanner := probePhysicalDirectTCP(context.Background(), "203.0.113.99", 44939, "WLAN", true)
	if resBanner.PhysicalDirectReachable || resBanner.ErrorCode != DirectProbeErrSSHBanner {
		t.Fatalf("expected ssh_banner_failed, got %+v", resBanner)
	}

	// 5. No physical NIC -> no_physical_nic
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "", nil, fmt.Errorf("%w: no active physical network interface found", ssh.ErrInvalidRoute)
		},
	})
	resNoNIC := ProbePhysicalDirectTCP(context.Background(), "203.0.113.99", 22, "")
	if resNoNIC.PhysicalDirectReachable || resNoNIC.ErrorCode != DirectProbeErrNoPhysicalNIC {
		t.Fatalf("expected no_physical_nic, got %+v", resNoNIC)
	}
}

func TestProbePhysicalDirectTCP_LiteralIPAddressFamilyMismatchAndUnpinnedIPv6(t *testing.T) {
	// 1. Literal IPv4 target when physical NIC only has IPv6 (ResolvePhysicalNICIP returns IPv6 localIP with err==nil) -> ipv4_unavailable, 0 dials
	dialCount := 0
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("2001:db8::10"), nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialCount++
			return nil, errors.New("must not dial mismatched address family")
		},
	})
	resV4OnV6 := ProbePhysicalDirectTCP(context.Background(), "203.0.113.44", 44939, "")
	if resV4OnV6.PhysicalDirectReachable || resV4OnV6.ErrorCode != DirectProbeErrIPv4Unavailable || resV4OnV6.ResolvedIP != "203.0.113.44" || dialCount != 0 {
		t.Fatalf("expected ipv4_unavailable for IPv4 target on IPv6-only NIC, got res=%+v dials=%d", resV4OnV6, dialCount)
	}

	// 2. Literal IPv6 target when pinned to an IPv4 IP string (ResolvePhysicalNICIP returns IPv4 localIP with err==nil) -> ipv6_unavailable, 0 dials
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialCount++
			return nil, errors.New("must not dial mismatched address family")
		},
	})
	resV6PinnedV4 := ProbePhysicalDirectTCP(context.Background(), "2001:db8::99", 44939, "192.168.31.18")
	if resV6PinnedV4.PhysicalDirectReachable || resV6PinnedV4.ErrorCode != DirectProbeErrIPv6Unavailable || resV6PinnedV4.ResolvedIP != "2001:db8::99" || dialCount != 0 {
		t.Fatalf("expected ipv6_unavailable for IPv6 target pinned to IPv4 localIP, got res=%+v dials=%d", resV6PinnedV4, dialCount)
	}

	// 3. Unpinned literal IPv6 target (preferredNIC=="") on IPv4-only machine where ResolvePhysicalNICIP("", v6)
	// returns "no active physical network interface found" while ResolvePhysicalNICIP("", "1.1.1.1") succeeds -> ipv6_unavailable!
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, target string) (string, net.IP, error) {
			if ip := net.ParseIP(target); ip != nil && ip.To4() == nil {
				return "", nil, fmt.Errorf("%w: no active physical network interface found", ssh.ErrInvalidRoute)
			}
			return "WLAN", net.ParseIP("192.168.31.18"), nil
		},
		dialTCP: func(_ context.Context, _, _ string, _ net.IP, _ time.Duration) (net.Conn, error) {
			dialCount++
			return nil, errors.New("must not dial without local IPv6")
		},
	})
	resUnpinnedV6 := ProbePhysicalDirectTCP(context.Background(), "[2001:db8::99]", 44939, "")
	if resUnpinnedV6.PhysicalDirectReachable ||
		resUnpinnedV6.ErrorCode != DirectProbeErrIPv6Unavailable ||
		resUnpinnedV6.PhysicalNicName != "WLAN" ||
		resUnpinnedV6.PhysicalLocalIP != "192.168.31.18" ||
		resUnpinnedV6.ResolvedIP != "2001:db8::99" ||
		dialCount != 0 {
		t.Fatalf("expected ipv6_unavailable with WLAN proof for unpinned IPv6 on IPv4-only machine, got res=%+v dials=%d", resUnpinnedV6, dialCount)
	}

	// 4. Genuine no physical NIC for literal IPv6 (both IPv6 and IPv4 resolveNIC fail) -> no_physical_nic
	setDirectProbeHooksForTest(t, &directProbeHooks{
		resolveNIC: func(_, _ string) (string, net.IP, error) {
			return "", nil, fmt.Errorf("%w: no active physical network interface found", ssh.ErrInvalidRoute)
		},
	})
	resTrulyNoNIC := ProbePhysicalDirectTCP(context.Background(), "2001:db8::99", 44939, "")
	if resTrulyNoNIC.PhysicalDirectReachable || resTrulyNoNIC.ErrorCode != DirectProbeErrNoPhysicalNIC {
		t.Fatalf("expected no_physical_nic when no NIC exists at all, got %+v", resTrulyNoNIC)
	}
}

func TestClassifyDirectProbeError_CrossPlatformAndLocalizedWindowsStrings(t *testing.T) {
	cases := []struct {
		name string
		err  error
		text string
		want string
	}{
		{
			name: "screenshot FakeIP timeout string",
			text: "dial tcp4 192.168.31.18:0->198.19.4.231:44939: i/o timeout",
			want: DirectProbeErrFakeIPBlocked,
		},
		{
			name: "windows WSAECONNREFUSED errno",
			err:  &net.OpError{Op: "dial", Net: "tcp4", Err: syscall.Errno(wsaeConnRefused)},
			want: DirectProbeErrConnRefused,
		},
		{
			name: "windows WSAETIMEDOUT errno",
			err:  &net.OpError{Op: "dial", Net: "tcp4", Err: syscall.Errno(wsaeTimedOut)},
			want: DirectProbeErrTimeout,
		},
		{
			name: "windows WSAENETUNREACH errno",
			err:  &net.OpError{Op: "dial", Net: "tcp4", Err: syscall.Errno(wsaeNetUnreach)},
			want: DirectProbeErrNetUnreachable,
		},
		{
			name: "windows WSAEHOSTUNREACH errno",
			err:  &net.OpError{Op: "dial", Net: "tcp4", Err: syscall.Errno(wsaeHostUnreach)},
			want: DirectProbeErrHostUnreachable,
		},
		{
			name: "windows WSAECONNRESET errno",
			err:  &net.OpError{Op: "dial", Net: "tcp4", Err: syscall.Errno(wsaeConnReset)},
			want: DirectProbeErrConnReset,
		},
		{
			name: "Chinese Windows refused message",
			text: "dial tcp4 192.168.31.18:0->203.0.113.1:22: connectex: 由于目标计算机积极拒绝，无法连接。",
			want: DirectProbeErrConnRefused,
		},
		{
			name: "Chinese Windows timeout message",
			text: "dial tcp4 192.168.31.18:0->203.0.113.1:22: connectex: 由于连接方在一段时间后没有正确答复或连接的主机没有反应，连接尝试失败。",
			want: DirectProbeErrTimeout,
		},
		{
			name: "Chinese Windows reset message",
			text: "read tcp4 192.168.31.18:54321->203.0.113.1:22: wsarecv: 远程主机强迫关闭了一个现有的连接。",
			want: DirectProbeErrConnReset,
		},
		{
			name: "DNS error struct",
			err:  &net.DNSError{Err: "no such host", Name: "missing.example.invalid"},
			want: DirectProbeErrDNSFailed,
		},
		{
			name: "plain i/o timeout",
			text: "dial tcp4 192.168.31.18:0->203.0.113.1:44939: i/o timeout",
			want: DirectProbeErrTimeout,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyDirectProbeError(tc.err, tc.text)
			if got != tc.want {
				t.Fatalf("ClassifyDirectProbeError(%v, %q) = %q, want %q", tc.err, tc.text, got, tc.want)
			}
		})
	}
}
