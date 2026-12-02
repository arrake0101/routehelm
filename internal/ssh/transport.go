package ssh

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"routehelm/internal/store"
)

var (
	ErrJumpCycle    = errors.New("ssh jump host cycle or max depth exceeded")
	ErrInvalidRoute = errors.New("invalid ssh route configuration")
)

const maxSSHJumpDepth = 3

// PhysicalNICInfo describes a non-TUN, non-loopback local physical network interface.
type PhysicalNICInfo struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName,omitempty"`
	IPv4        []string `json:"ipv4"`
	IPv6        []string `json:"ipv6"`
	IsUp        bool     `json:"isUp"`
	IsDefault   bool     `json:"isDefault"`
	IsWireless  bool     `json:"isWireless"`
	MAC         string   `json:"mac,omitempty"`
}

// ValidateSSHRoute validates the 4-mode SSH management route configuration and optional console URL.
func ValidateSSHRoute(hostID, mode, proxyURL, jumpHostID, bindNIC, consoleURL string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		m = "system"
	}
	switch m {
	case "system", "proxy", "jump", "direct_nic":
	default:
		return "", fmt.Errorf("%w: unsupported sshRouteMode %q (must be system|proxy|jump|direct_nic)", ErrInvalidRoute, mode)
	}

	if m == "proxy" {
		if _, err := ValidateSSHProxyURL(proxyURL); err != nil {
			return "", err
		}
	} else if strings.TrimSpace(proxyURL) != "" {
		if _, err := ValidateSSHProxyURL(proxyURL); err != nil {
			return "", err
		}
	}

	cleanJump := strings.TrimSpace(jumpHostID)
	if m == "jump" {
		if cleanJump == "" {
			return "", fmt.Errorf("%w: sshJumpHostId is required when sshRouteMode is jump", ErrInvalidRoute)
		}
		if hostID != "" && cleanJump == strings.TrimSpace(hostID) {
			return "", fmt.Errorf("%w: host cannot use itself as jump host", ErrJumpCycle)
		}
	}

	if strings.TrimSpace(bindNIC) != "" && len(bindNIC) > 128 {
		return "", fmt.Errorf("%w: sshBindNic too long", ErrInvalidRoute)
	}

	if cURL := strings.TrimSpace(consoleURL); cURL != "" {
		if err := ValidateConsoleURL(cURL); err != nil {
			return "", err
		}
	}

	return m, nil
}

// ValidateSSHProxyURL enforces socks5://, socks5h://, http://, or https:// with no embedded credentials.
func ValidateSSHProxyURL(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("%w: sshProxyUrl is required when sshRouteMode is proxy", ErrInvalidRoute)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return nil, fmt.Errorf("%w: sshProxyUrl contains whitespace or control characters", ErrInvalidRoute)
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid sshProxyUrl: %v", ErrInvalidRoute, err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: embedded credentials in sshProxyUrl are forbidden", ErrInvalidRoute)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "socks5", "socks5h", "http", "https":
	default:
		return nil, fmt.Errorf("%w: sshProxyUrl scheme %q unsupported (use socks5:// or http://)", ErrInvalidRoute, u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, fmt.Errorf("%w: sshProxyUrl missing host", ErrInvalidRoute)
	}
	if u.Port() != "" {
		if p, perr := strconv.Atoi(u.Port()); perr != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("%w: sshProxyUrl invalid port %q", ErrInvalidRoute, u.Port())
		}
	}
	return u, nil
}

// ValidateConsoleURL validates an optional out-of-band cloud console URL (http/https only, no embedded creds).
func ValidateConsoleURL(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return fmt.Errorf("%w: consoleUrl contains whitespace or control characters", ErrInvalidRoute)
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return fmt.Errorf("%w: invalid consoleUrl: %v", ErrInvalidRoute, err)
	}
	if u.User != nil {
		return fmt.Errorf("%w: embedded credentials in consoleUrl are forbidden", ErrInvalidRoute)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Hostname()) == "" {
		return fmt.Errorf("%w: consoleUrl must be http:// or https://", ErrInvalidRoute)
	}
	return nil
}

func hasTokenWithNumericOrSepSuffix(low, tok string) bool {
	if low == tok {
		return true
	}
	if !strings.HasPrefix(low, tok) {
		return false
	}
	next := low[len(tok)]
	return (next >= '0' && next <= '9') || next == '-' || next == '_' || next == '.'
}

// IsVirtualOrTunnelInterface returns true for TUN/TAP, WireGuard, Sing-Box, Clash, Tailscale,
// Docker/Podman bridges, WSL/Hyper-V vEthernet, VMware/VirtualBox, and loopback adapters.
func IsVirtualOrTunnelInterface(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return true
	}
	// Short interface names like lo/ts/wg/zt MUST only match exact or numeric/dash suffix
	// so Windows physical Ethernet names like "Local Area Connection" are NEVER hidden!
	for _, shortTok := range []string{"lo", "ts", "wg", "zt"} {
		if hasTokenWithNumericOrSepSuffix(low, shortTok) {
			return true
		}
	}
	exactOrPrefixes := []string{
		"loopback",
		"tun", "tap", "utun", "wintun", "sing-tun", "singbox", "sing-box",
		"mihomo", "clash", "meta", "flclash", "nekobox", "v2ray", "xray",
		"wireguard", "tailscale", "zerotier", "warp", "cfwarp",
		"docker", "podman", "veth", "br-", "virbr", "cni", "flannel", "cali", "kube",
		"vethernet", "wsl", "hyper-v", "vmware", "vmnet", "vbox", "virtualbox",
		"bluetooth", "npcap", "isatap", "teredo", "6to4", "nordlynx", "mullvad", "proton",
	}
	for _, tok := range exactOrPrefixes {
		if low == tok || strings.HasPrefix(low, tok) {
			return true
		}
	}
	containsTokens := []string{
		"tunnel", "wintun", "wireguard", "tailscale", "sing-box", "singbox",
		"clash", "mihomo", "vethernet", "virtual", "loopback", "vmware", "vbox",
		"hyper-v", "wsl", "docker", "podman", "bluetooth", "zerotier", "tap-windows",
		"vpn", "proxy", "meta", "nekoray",
	}
	for _, tok := range containsTokens {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// ListPhysicalNICs enumerates active local non-TUN, non-virtual, non-loopback network adapters
// with their non-link-local unicast IPv4/IPv6 addresses.
func ListPhysicalNICs() ([]PhysicalNICInfo, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]PhysicalNICInfo, 0, len(ifaces))
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		if IsVirtualOrTunnelInterface(ifc.Name) {
			continue
		}
		addrs, aerr := ifc.Addrs()
		if aerr != nil {
			continue
		}
		var v4s, v6s []string
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				// Skip APIPA 169.254.x.x and TUN benchmark range 198.18.0.0/15
				if ip4[0] == 169 && ip4[1] == 254 {
					continue
				}
				if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
					continue
				}
				v4s = append(v4s, ip4.String())
			} else {
				// Skip ULA fc00::/7 often used by synthetic TUN adapters
				if len(ip) == net.IPv6len && (ip[0]&0xfe) == 0xfc {
					continue
				}
				v6s = append(v6s, ip.String())
			}
		}
		if len(v4s) == 0 && len(v6s) == 0 {
			continue
		}
		low := strings.ToLower(ifc.Name)
		isWifi := strings.Contains(low, "wlan") || strings.Contains(low, "wi-fi") || strings.Contains(low, "wifi") || strings.HasPrefix(low, "wl")
		primaryIP := ""
		if len(v4s) > 0 {
			primaryIP = v4s[0]
		} else if len(v6s) > 0 {
			primaryIP = v6s[0]
		}
		display := ifc.Name
		if primaryIP != "" {
			display = fmt.Sprintf("%s (%s)", ifc.Name, primaryIP)
		}
		out = append(out, PhysicalNICInfo{
			Name:        ifc.Name,
			DisplayName: display,
			IPv4:        v4s,
			IPv6:        v6s,
			IsUp:        true,
			IsWireless:  isWifi,
			MAC:         ifc.HardwareAddr.String(),
		})
	}
	// Deterministic priority: IPv4-capable primary physical adapters (Ethernet / WLAN / Wi-Fi) first, then alphabetically
	nicScore := func(nic PhysicalNICInfo) int {
		low := strings.ToLower(strings.TrimSpace(nic.Name))
		switch {
		case strings.HasPrefix(low, "ethernet") || strings.HasPrefix(low, "eth") || strings.HasPrefix(low, "en") || strings.Contains(low, "以太网"):
			return 0
		case nic.IsWireless || strings.Contains(low, "wlan") || strings.Contains(low, "wi-fi") || strings.Contains(low, "wifi"):
			return 1
		default:
			return 2
		}
	}
	sort.Slice(out, func(i, j int) bool {
		iHasV4 := len(out[i].IPv4) > 0
		jHasV4 := len(out[j].IPv4) > 0
		if iHasV4 != jHasV4 {
			return iHasV4
		}
		si, sj := nicScore(out[i]), nicScore(out[j])
		if si != sj {
			return si < sj
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 0 {
		out[0].IsDefault = true
	}
	return out, nil
}

// ResolvePhysicalNICIP selects a concrete local IP address from a physical (non-TUN) adapter
// matching the target's address family. If preferredNIC is provided, matches by exact or
// case-insensitive adapter name or IP address.
func ResolvePhysicalNICIP(preferredNIC, targetHost string) (string, net.IP, error) {
	nics, err := ListPhysicalNICs()
	if err != nil {
		return "", nil, fmt.Errorf("enumerate physical interfaces: %w", err)
	}
	wantV6 := false
	cleanTarget := strings.Trim(strings.TrimSpace(targetHost), "[]")
	if tip := net.ParseIP(cleanTarget); tip != nil && tip.To4() == nil {
		wantV6 = true
	}

	pickIP := func(nic PhysicalNICInfo) net.IP {
		if wantV6 {
			if len(nic.IPv6) > 0 {
				return net.ParseIP(nic.IPv6[0])
			}
			return nil
		}
		if len(nic.IPv4) > 0 {
			return net.ParseIP(nic.IPv4[0])
		}
		if len(nic.IPv6) > 0 {
			return net.ParseIP(nic.IPv6[0])
		}
		return nil
	}

	pref := strings.TrimSpace(preferredNIC)
	if pref != "" {
		// Allow direct IP binding if it belongs to a known physical NIC
		for _, nic := range nics {
			if strings.EqualFold(nic.Name, pref) || strings.EqualFold(nic.DisplayName, pref) {
				if ip := pickIP(nic); ip != nil {
					return nic.Name, ip, nil
				}
				return "", nil, fmt.Errorf("%w: physical interface %q has no usable IP for target %s", ErrInvalidRoute, nic.Name, targetHost)
			}
			for _, a := range append(append([]string(nil), nic.IPv4...), nic.IPv6...) {
				if a == pref {
					return nic.Name, net.ParseIP(a), nil
				}
			}
		}
		return "", nil, fmt.Errorf("%w: physical interface %q not found or is a virtual/TUN adapter", ErrInvalidRoute, pref)
	}

	for _, nic := range nics {
		if ip := pickIP(nic); ip != nil {
			return nic.Name, ip, nil
		}
	}
	return "", nil, fmt.Errorf("%w: no active physical network interface found", ErrInvalidRoute)
}

func (m *Manager) dialRawTransport(ctx context.Context, host store.HostRecord, targetAddr string, timeout time.Duration, visited map[string]bool) (net.Conn, error) {
	mode := strings.ToLower(strings.TrimSpace(host.SSHRouteMode))
	if mode == "" {
		mode = "system"
	}
	switch mode {
	case "system":
		dialer := &net.Dialer{Timeout: timeout}
		return dialer.DialContext(ctx, "tcp", targetAddr)
	case "proxy":
		return dialViaProxy(ctx, host.SSHProxyURL, targetAddr, timeout)
	case "jump":
		jumpID := strings.TrimSpace(host.SSHJumpHostID)
		if jumpID == "" {
			return nil, fmt.Errorf("%w: sshJumpHostId is empty for host %s", ErrInvalidRoute, host.ID)
		}
		if visited[jumpID] {
			return nil, fmt.Errorf("%w: jump cycle detected involving host %q", ErrJumpCycle, jumpID)
		}
		if len(visited) >= maxSSHJumpDepth {
			return nil, fmt.Errorf("%w: jump host chain exceeded max depth %d", ErrJumpCycle, maxSSHJumpDepth)
		}
		jumpClient, _, err := m.getOrDialClientVisited(ctx, jumpID, visited)
		if err != nil {
			return nil, fmt.Errorf("dial jump host %s: %w", jumpID, err)
		}
		dialCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return jumpClient.DialContext(dialCtx, "tcp", targetAddr)
	case "direct_nic":
		targetHost, _, _ := net.SplitHostPort(targetAddr)
		// If target is loopback (e.g. unit tests) and bind NIC is explicitly loopback IP, allow direct loopback dial
		if tip := net.ParseIP(strings.Trim(targetHost, "[]")); tip != nil && tip.IsLoopback() {
			if prefIP := net.ParseIP(strings.TrimSpace(host.SSHBindNIC)); prefIP != nil && prefIP.IsLoopback() {
				dialer := &net.Dialer{Timeout: timeout, LocalAddr: &net.TCPAddr{IP: prefIP}}
				return dialer.DialContext(ctx, "tcp", targetAddr)
			}
		}
		_, localIP, err := ResolvePhysicalNICIP(host.SSHBindNIC, targetHost)
		if err != nil {
			return nil, err
		}
		network := "tcp4"
		if localIP.To4() == nil {
			network = "tcp6"
		}
		dialer := &net.Dialer{
			Timeout:   timeout,
			LocalAddr: &net.TCPAddr{IP: localIP},
		}
		return dialer.DialContext(ctx, network, targetAddr)
	default:
		return nil, fmt.Errorf("%w: unsupported sshRouteMode %q", ErrInvalidRoute, host.SSHRouteMode)
	}
}

// dialViaProxy establishes a TCP tunnel to targetAddr through a SOCKS5 (RFC 1928) or HTTP CONNECT proxy.
func dialViaProxy(ctx context.Context, rawProxyURL, targetAddr string, timeout time.Duration) (net.Conn, error) {
	u, err := ValidateSSHProxyURL(rawProxyURL)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(u.Scheme)
	proxyPort := u.Port()
	if proxyPort == "" {
		switch scheme {
		case "socks5", "socks5h":
			proxyPort = "1080"
		case "https":
			proxyPort = "443"
		default:
			proxyPort = "8080"
		}
	}
	proxyAddr := net.JoinHostPort(u.Hostname(), proxyPort)
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("connect proxy %s: %w", proxyAddr, err)
	}

	dl := time.Now().Add(timeout)
	if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(dl) {
		dl = ctxDL
	}
	_ = conn.SetDeadline(dl)

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	switch scheme {
	case "socks5", "socks5h":
		if err := handshakeSOCKS5(conn, targetAddr); err != nil {
			_ = conn.Close()
			return nil, err
		}
	case "http", "https":
		if scheme == "https" {
			tlsConn := tls.Client(conn, &tls.Config{
				ServerName: u.Hostname(),
				MinVersion: tls.VersionTLS12,
			})
			if terr := tlsConn.HandshakeContext(ctx); terr != nil {
				_ = conn.Close()
				return nil, fmt.Errorf("https proxy tls handshake: %w", terr)
			}
			conn = tlsConn
		}
		wrapped, herr := handshakeHTTPConnect(conn, targetAddr)
		if herr != nil {
			_ = conn.Close()
			return nil, herr
		}
		conn = wrapped
	default:
		_ = conn.Close()
		return nil, fmt.Errorf("%w: unsupported proxy scheme %q", ErrInvalidRoute, scheme)
	}

	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func handshakeSOCKS5(conn net.Conn, targetAddr string) error {
	// Greeting: VER=5, NMETHODS=1, METHOD=0x00 (No Auth)
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return fmt.Errorf("socks5 greeting write: %w", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return fmt.Errorf("socks5 greeting read: %w", err)
	}
	if resp[0] != 0x05 {
		return fmt.Errorf("socks5 invalid version 0x%02x", resp[0])
	}
	if resp[1] != 0x00 {
		return fmt.Errorf("socks5 proxy rejected no-auth method (selected 0x%02x)", resp[1])
	}

	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return fmt.Errorf("socks5 invalid target %q: %w", targetAddr, err)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return fmt.Errorf("socks5 invalid target port %q", portStr)
	}

	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return fmt.Errorf("socks5 target hostname too long")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, []byte(host)...)
	}
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(portNum))
	req = append(req, portBuf[:]...)

	if _, err := conn.Write(req); err != nil {
		return fmt.Errorf("socks5 connect write: %w", err)
	}

	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return fmt.Errorf("socks5 connect reply read: %w", err)
	}
	if hdr[0] != 0x05 {
		return fmt.Errorf("socks5 invalid reply version 0x%02x", hdr[0])
	}
	if hdr[1] != 0x00 {
		return fmt.Errorf("socks5 connect failed (reply code 0x%02x)", hdr[1])
	}
	// Drain BND.ADDR + BND.PORT
	var skipLen int
	switch hdr[3] {
	case 0x01:
		skipLen = 4 + 2
	case 0x04:
		skipLen = 16 + 2
	case 0x03:
		lb := make([]byte, 1)
		if _, err := io.ReadFull(conn, lb); err != nil {
			return fmt.Errorf("socks5 reply domain len: %w", err)
		}
		skipLen = int(lb[0]) + 2
	default:
		return fmt.Errorf("socks5 invalid reply atyp 0x%02x", hdr[3])
	}
	if _, err := io.ReadFull(conn, make([]byte, skipLen)); err != nil {
		return fmt.Errorf("socks5 reply addr drain: %w", err)
	}
	return nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

func handshakeHTTPConnect(conn net.Conn, targetAddr string) (net.Conn, error) {
	reqStr := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\n\r\n", targetAddr, targetAddr)
	if _, err := io.WriteString(conn, reqStr); err != nil {
		return nil, fmt.Errorf("http connect write: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, fmt.Errorf("http connect response: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http connect rejected: %s", resp.Status)
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}
