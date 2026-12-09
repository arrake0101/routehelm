package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"

	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"routehelm/internal/lazyre"
	"routehelm/internal/ssh"
)

// Structured error codes for PhysicalDirectProbeResult.ErrorCode so the UI can present
// localized, actionable diagnostics instead of raw Go dial error dumps.
const (
	DirectProbeErrEmptyHost       = "empty_host"
	DirectProbeErrNoPhysicalNIC   = "no_physical_nic"
	DirectProbeErrFakeIPBlocked   = "fakeip_blocked"
	DirectProbeErrDNSFailed       = "dns_failed"
	DirectProbeErrIPv6Unavailable = "ipv6_unavailable"
	DirectProbeErrIPv4Unavailable = "ipv4_unavailable"
	DirectProbeErrTimeout         = "timeout"
	DirectProbeErrConnRefused     = "connection_refused"
	DirectProbeErrConnReset       = "connection_reset"
	DirectProbeErrNetUnreachable  = "network_unreachable"
	DirectProbeErrHostUnreachable = "host_unreachable"
	DirectProbeErrSSHBanner       = "ssh_banner_failed"
	DirectProbeErrDialFailed      = "dial_failed"
)

// Windows Winsock error numbers (kept as numeric constants so classification works identically
// across Windows, Linux, and macOS builds without OS-specific build tags, including on localized
// Chinese Windows where FormatMessage returns Chinese text).
const (
	wsaeAddrNotAvail = 10049
	wsaeNetUnreach   = 10051
	wsaeConnReset    = 10054
	wsaeTimedOut     = 10060
	wsaeConnRefused  = 10061
	wsaeHostUnreach  = 10065
)

var reFakeIPv4InText = lazyre.Regexp{Pattern: `\b198\.(?:18|19)\.\d{1,3}\.\d{1,3}\b`}

// IsFakeIP reports whether ip falls inside RFC 2544 benchmark range 198.18.0.0/15,
// commonly allocated as TUN FakeIP by Clash, mihomo, and sing-box.
func IsFakeIP(ip net.IP) bool {
	return isFakeIP(ip)
}

type directDNSQueryResult struct {
	ips       []net.IP
	otherIPs  []net.IP
	sawFakeIP string
	lastErr   error
}

type directTargetResolution struct {
	ips        []net.IP
	nicName    string
	localIP    net.IP
	bindLocal  bool
	sawFakeIP  string
	errorCode  string
	errorText  string
	resolvedBy string
}

type directProbeHooks struct {
	resolveNIC     func(preferredNIC, targetHost string) (string, net.IP, error)
	udpDNSServers4 []string
	udpDNSServers6 []string
	dohEndpoints4  []directDoHEndpoint
	dohEndpoints6  []directDoHEndpoint
	systemLookup   func(ctx context.Context, host string) ([]net.IPAddr, error)
	dialTCP        func(ctx context.Context, network, addr string, localIP net.IP, timeout time.Duration) (net.Conn, error)
}

type directDoHEndpoint struct {
	baseURL string
}

var (
	directProbeHooksMu sync.RWMutex
	directProbeTestCfg *directProbeHooks
)

func activeDirectProbeHooks() directProbeHooks {
	directProbeHooksMu.RLock()
	custom := directProbeTestCfg
	directProbeHooksMu.RUnlock()

	h := directProbeHooks{
		resolveNIC: ssh.ResolvePhysicalNICIP,
		udpDNSServers4: []string{
			"223.5.5.5:53",
			"119.29.29.29:53",
			"1.1.1.1:53",
		},
		udpDNSServers6: []string{
			"[2400:3200::1]:53",
			"[2606:4700:4700::1111]:53",
		},
		dohEndpoints4: []directDoHEndpoint{
			{baseURL: "https://223.5.5.5/resolve"},
			{baseURL: "https://1.1.1.1/dns-query"},
		},
		dohEndpoints6: []directDoHEndpoint{
			{baseURL: "https://[2400:3200::1]/resolve"},
			{baseURL: "https://[2606:4700:4700::1111]/dns-query"},
		},
		systemLookup: func(ctx context.Context, host string) ([]net.IPAddr, error) {
			return net.DefaultResolver.LookupIPAddr(ctx, host)
		},
		dialTCP: defaultDirectTCPDial,
	}
	if custom != nil {
		if custom.resolveNIC != nil {
			h.resolveNIC = custom.resolveNIC
		}
		if custom.udpDNSServers4 != nil {
			h.udpDNSServers4 = custom.udpDNSServers4
		}
		if custom.udpDNSServers6 != nil {
			h.udpDNSServers6 = custom.udpDNSServers6
		}
		if custom.dohEndpoints4 != nil {
			h.dohEndpoints4 = custom.dohEndpoints4
		}
		if custom.dohEndpoints6 != nil {
			h.dohEndpoints6 = custom.dohEndpoints6
		}
		if custom.systemLookup != nil {
			h.systemLookup = custom.systemLookup
		}
		if custom.dialTCP != nil {
			h.dialTCP = custom.dialTCP
		}
	}
	return h
}

func defaultDirectTCPDial(ctx context.Context, network, addr string, localIP net.IP, timeout time.Duration) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: timeout}
	if localIP != nil {
		dialer.LocalAddr = &net.TCPAddr{IP: localIP}
	}
	return dialer.DialContext(ctx, network, addr)
}

// ClassifyDirectProbeError maps a Go error and/or raw error text to a stable DirectProbeErr* code.
func ClassifyDirectProbeError(err error, rawText string) string {
	text := strings.TrimSpace(rawText)
	if text == "" && err != nil {
		text = err.Error()
	}
	low := strings.ToLower(text)

	if reFakeIPv4InText.MatchString(text) || strings.Contains(low, "fakeip") {
		return DirectProbeErrFakeIPBlocked
	}
	if err != nil {
		if errors.Is(err, ssh.ErrInvalidRoute) {
			return DirectProbeErrNoPhysicalNIC
		}
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return DirectProbeErrDNSFailed
		}
		var se syscall.Errno
		if errors.As(err, &se) {
			code := uint32(se)
			switch {
			case errors.Is(se, syscall.ECONNREFUSED) || code == wsaeConnRefused:
				return DirectProbeErrConnRefused
			case errors.Is(se, syscall.ETIMEDOUT) || code == wsaeTimedOut:
				return DirectProbeErrTimeout
			case errors.Is(se, syscall.ENETUNREACH) || code == wsaeNetUnreach:
				return DirectProbeErrNetUnreachable
			case errors.Is(se, syscall.EHOSTUNREACH) || code == wsaeHostUnreach:
				return DirectProbeErrHostUnreachable
			case errors.Is(se, syscall.ECONNRESET) || code == wsaeConnReset:
				return DirectProbeErrConnReset
			case errors.Is(se, syscall.EADDRNOTAVAIL) || code == wsaeAddrNotAvail:
				return DirectProbeErrNoPhysicalNIC
			}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return DirectProbeErrTimeout
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return DirectProbeErrTimeout
		}
	}

	switch {
	case strings.Contains(low, "ssh banner") || strings.Contains(low, "banner timeout"):
		return DirectProbeErrSSHBanner
	case strings.Contains(low, "no active physical") ||
		strings.Contains(low, "virtual/tun") ||
		strings.Contains(low, "physical interface") ||
		strings.Contains(low, "cannot assign requested address"):
		return DirectProbeErrNoPhysicalNIC
	case strings.Contains(low, "ipv6") && (strings.Contains(low, "no usable") || strings.Contains(low, "unavailable")):
		return DirectProbeErrIPv6Unavailable
	case strings.Contains(low, "connection refused") ||
		strings.Contains(low, "actively refused") ||
		strings.Contains(text, "积极拒绝"):
		return DirectProbeErrConnRefused
	case strings.Contains(low, "connection reset") ||
		strings.Contains(low, "forcibly closed") ||
		strings.Contains(text, "强迫关闭"):
		return DirectProbeErrConnReset
	case strings.Contains(low, "network is unreachable") ||
		strings.Contains(low, "unreachable network") ||
		strings.Contains(text, "无法连接的网络"):
		return DirectProbeErrNetUnreachable
	case strings.Contains(low, "no route to host") ||
		strings.Contains(low, "host is unreachable") ||
		strings.Contains(low, "host is down") ||
		strings.Contains(text, "无法连接的主机"):
		return DirectProbeErrHostUnreachable
	case strings.Contains(low, "no such host") ||
		strings.Contains(low, "server misbehaving") ||
		strings.Contains(low, "dns") ||
		strings.Contains(text, "不知道这样的主机"):
		return DirectProbeErrDNSFailed
	case strings.Contains(low, "i/o timeout") ||
		strings.Contains(low, "timed out") ||
		strings.Contains(low, "deadline exceeded") ||
		strings.Contains(text, "没有正确答复") ||
		strings.Contains(text, "超时"):
		return DirectProbeErrTimeout
	default:
		return DirectProbeErrDialFailed
	}
}

func resolvePhysicalDirectTarget(
	ctx context.Context,
	canonical string,
	preferredNIC string,
	hooks directProbeHooks,
) directTargetResolution {
	clean := strings.Trim(strings.TrimSpace(canonical), "[]")
	if clean == "" {
		return directTargetResolution{
			errorCode: DirectProbeErrEmptyHost,
			errorText: "target host is empty",
		}
	}

	// 1. Literal IP target (no DNS required)
	if literalIP := net.ParseIP(clean); literalIP != nil {
		if IsFakeIP(literalIP) {
			nicName, localIP, _ := hooks.resolveNIC(preferredNIC, clean)
			return directTargetResolution{
				nicName:   nicName,
				localIP:   localIP,
				sawFakeIP: literalIP.String(),
				errorCode: DirectProbeErrFakeIPBlocked,
				errorText: fmt.Sprintf("target IP %s is in TUN FakeIP range (198.18.0.0/15) and cannot be routed via physical NIC", literalIP.String()),
			}
		}
		targetIsV6 := literalIP.To4() == nil
		nicName, localIP, err := hooks.resolveNIC(preferredNIC, clean)
		if err != nil {
			if !literalIP.IsLoopback() {
				if targetIsV6 {
					if nic4, ip4, err4 := hooks.resolveNIC(preferredNIC, "1.1.1.1"); err4 == nil && ip4 != nil {
						return directTargetResolution{
							ips:       []net.IP{literalIP},
							nicName:   nic4,
							localIP:   ip4,
							errorCode: DirectProbeErrIPv6Unavailable,
							errorText: fmt.Sprintf("target IPv6 %s requires IPv6, but physical NIC %s (%s) has no usable IPv6 address", literalIP.String(), nic4, ip4.String()),
						}
					}
					if strings.Contains(strings.ToLower(err.Error()), "no usable ip") {
						return directTargetResolution{
							ips:       []net.IP{literalIP},
							errorCode: DirectProbeErrIPv6Unavailable,
							errorText: err.Error(),
						}
					}
				} else {
					if nic6, ip6, err6 := hooks.resolveNIC(preferredNIC, "2606:4700:4700::1111"); err6 == nil && ip6 != nil {
						return directTargetResolution{
							ips:       []net.IP{literalIP},
							nicName:   nic6,
							localIP:   ip6,
							errorCode: DirectProbeErrIPv4Unavailable,
							errorText: fmt.Sprintf("target IPv4 %s requires IPv4, but physical NIC %s (%s) has no usable IPv4 address", literalIP.String(), nic6, ip6.String()),
						}
					}
				}
			}
			return directTargetResolution{
				errorCode: ClassifyDirectProbeError(err, err.Error()),
				errorText: err.Error(),
			}
		}
		if !literalIP.IsLoopback() && localIP != nil {
			localIsV6 := localIP.To4() == nil
			if targetIsV6 != localIsV6 {
				if targetIsV6 {
					return directTargetResolution{
						ips:       []net.IP{literalIP},
						nicName:   nicName,
						localIP:   localIP,
						errorCode: DirectProbeErrIPv6Unavailable,
						errorText: fmt.Sprintf("target IPv6 %s cannot be dialed from IPv4 physical NIC %s (%s)", literalIP.String(), nicName, localIP.String()),
					}
				}
				return directTargetResolution{
					ips:       []net.IP{literalIP},
					nicName:   nicName,
					localIP:   localIP,
					errorCode: DirectProbeErrIPv4Unavailable,
					errorText: fmt.Sprintf("target IPv4 %s cannot be dialed from IPv6-only physical NIC %s (%s)", literalIP.String(), nicName, localIP.String()),
				}
			}
		}
		return directTargetResolution{
			ips:        []net.IP{literalIP},
			nicName:    nicName,
			localIP:    localIP,
			bindLocal:  !literalIP.IsLoopback(),
			resolvedBy: "literal",
		}
	}

	// 2. Localhost target (preserve local dev / unit test behavior without binding LAN NIC)
	if strings.EqualFold(clean, "localhost") {
		nicName, localIP, err := hooks.resolveNIC(preferredNIC, "127.0.0.1")
		if err != nil {
			return directTargetResolution{
				errorCode: ClassifyDirectProbeError(err, err.Error()),
				errorText: err.Error(),
			}
		}
		return directTargetResolution{
			ips:        []net.IP{net.ParseIP("127.0.0.1")},
			nicName:    nicName,
			localIP:    localIP,
			bindLocal:  false,
			resolvedBy: "loopback",
		}
	}

	// 3. Domain / DDNS hostname: select physical NIC first, then resolve cleanly bypassing TUN FakeIP.
	nicName, localIP, err := hooks.resolveNIC(preferredNIC, clean)
	if err != nil {
		return directTargetResolution{
			errorCode: ClassifyDirectProbeError(err, err.Error()),
			errorText: err.Error(),
		}
	}

	wantV6 := localIP.To4() == nil
	sawFakeIP := ""
	var altFamilyIPs []net.IP
	var lastErr error

	recordMeta := func(r directDNSQueryResult) {
		if sawFakeIP == "" && r.sawFakeIP != "" {
			sawFakeIP = r.sawFakeIP
		}
		if len(altFamilyIPs) == 0 && len(r.otherIPs) > 0 {
			altFamilyIPs = r.otherIPs
		}
		if r.lastErr != nil {
			lastErr = r.lastErr
		}
	}

	// Bound total DNS resolution phase so TCP dial always retains budget under caller deadlines.
	dnsCtx, dnsCancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer dnsCancel()

	// Step A: Race clean UDP/TCP DNS servers bound strictly to the physical NIC IP (single dual-stack A+AAAA lookup).
	dnsServers := hooks.udpDNSServers4
	if wantV6 {
		dnsServers = hooks.udpDNSServers6
	}
	if len(dnsServers) > 0 {
		qRes := racePhysicalDNSServers(dnsCtx, clean, localIP, wantV6, dnsServers)
		recordMeta(qRes)
		if len(qRes.ips) > 0 {
			return directTargetResolution{
				ips:        qRes.ips,
				nicName:    nicName,
				localIP:    localIP,
				bindLocal:  true,
				resolvedBy: "physical_dns",
			}
		}
	}

	// Step B: Fallback to physical-NIC-bound DoH directly to literal IP endpoints (bypasses UDP/53 hijacking).
	// Skip DoH if Step A already cleanly returned opposite-family-only records with no FakeIP interference.
	dohEndpoints := hooks.dohEndpoints4
	if wantV6 {
		dohEndpoints = hooks.dohEndpoints6
	}
	if len(dohEndpoints) > 0 && dnsCtx.Err() == nil && (len(altFamilyIPs) == 0 || sawFakeIP != "") {
		qRes := racePhysicalDoHEndpoints(dnsCtx, clean, localIP, wantV6, dohEndpoints)
		recordMeta(qRes)
		if len(qRes.ips) > 0 {
			return directTargetResolution{
				ips:        qRes.ips,
				nicName:    nicName,
				localIP:    localIP,
				bindLocal:  true,
				resolvedBy: "physical_doh",
			}
		}
		// If still empty and no opposite-family IPs found yet, check opposite RR type over DoH only when UDP DNS wasn't configured or saw FakeIP.
		if len(altFamilyIPs) == 0 && dnsCtx.Err() == nil && (len(dnsServers) == 0 || sawFakeIP != "") {
			altDoHRes := racePhysicalDoHEndpoints(dnsCtx, clean, localIP, !wantV6, dohEndpoints)
			if len(altDoHRes.ips) > 0 {
				altFamilyIPs = altDoHRes.ips
			}
			recordMeta(altDoHRes)
		}
	}

	// Step C: Opposite address family resolved (e.g., IPv6-only domain on IPv4-first NIC).
	if len(altFamilyIPs) > 0 {
		altTarget := altFamilyIPs[0].String()
		altWantV6 := altFamilyIPs[0].To4() == nil
		altNic, altLocalIP, aerr := hooks.resolveNIC(preferredNIC, altTarget)
		if aerr == nil && altLocalIP != nil && ((altWantV6 && altLocalIP.To4() == nil) || (!altWantV6 && altLocalIP.To4() != nil)) {
			return directTargetResolution{
				ips:        altFamilyIPs,
				nicName:    altNic,
				localIP:    altLocalIP,
				bindLocal:  true,
				resolvedBy: "physical_dns_alt_family",
			}
		}
		if altWantV6 {
			return directTargetResolution{
				ips:       altFamilyIPs,
				nicName:   nicName,
				localIP:   localIP,
				errorCode: DirectProbeErrIPv6Unavailable,
				errorText: fmt.Sprintf("host %s resolved only to IPv6 (%s), but physical NIC %s has no usable IPv6 address", clean, altTarget, nicName),
			}
		}
		return directTargetResolution{
			ips:       altFamilyIPs,
			nicName:   nicName,
			localIP:   localIP,
			errorCode: DirectProbeErrIPv4Unavailable,
			errorText: fmt.Sprintf("host %s resolved only to IPv4 (%s), but physical NIC %s has no usable IPv4 address", clean, altTarget, nicName),
		}
	}

	// Step D: System resolver fallback for /etc/hosts or internal LAN domains — strictly rejecting FakeIP!
	if hooks.systemLookup != nil && dnsCtx.Err() == nil {
		qctx, cancel := context.WithTimeout(dnsCtx, 1200*time.Millisecond)
		addrs, serr := hooks.systemLookup(qctx, clean)
		cancel()
		if serr == nil {
			var matchIPs, otherIPs []net.IP
			for _, a := range addrs {
				if a.IP == nil {
					continue
				}
				if IsFakeIP(a.IP) {
					if sawFakeIP == "" {
						sawFakeIP = a.IP.String()
					}
					continue
				}
				isV4 := a.IP.To4() != nil
				if (!wantV6 && isV4) || (wantV6 && !isV4) {
					matchIPs = appendUniqueIP(matchIPs, a.IP)
				} else {
					otherIPs = appendUniqueIP(otherIPs, a.IP)
				}
			}
			if len(matchIPs) > 0 {
				return directTargetResolution{
					ips:        matchIPs,
					nicName:    nicName,
					localIP:    localIP,
					bindLocal:  !matchIPs[0].IsLoopback(),
					resolvedBy: "system_dns",
				}
			}
			if len(otherIPs) > 0 {
				altTarget := otherIPs[0].String()
				altWantV6 := otherIPs[0].To4() == nil
				if altNic, altLocalIP, aerr := hooks.resolveNIC(preferredNIC, altTarget); aerr == nil && altLocalIP != nil {
					if (altWantV6 && altLocalIP.To4() == nil) || (!altWantV6 && altLocalIP.To4() != nil) {
						return directTargetResolution{
							ips:        otherIPs,
							nicName:    altNic,
							localIP:    altLocalIP,
							bindLocal:  !otherIPs[0].IsLoopback(),
							resolvedBy: "system_dns_alt_family",
						}
					}
				}
				if altWantV6 {
					return directTargetResolution{
						ips:       otherIPs,
						nicName:   nicName,
						localIP:   localIP,
						errorCode: DirectProbeErrIPv6Unavailable,
						errorText: fmt.Sprintf("host %s resolved only to IPv6 (%s), but physical NIC %s has no usable IPv6 address", clean, altTarget, nicName),
					}
				}
				return directTargetResolution{
					ips:       otherIPs,
					nicName:   nicName,
					localIP:   localIP,
					errorCode: DirectProbeErrIPv4Unavailable,
					errorText: fmt.Sprintf("host %s resolved only to IPv4 (%s), but physical NIC %s has no usable IPv4 address", clean, altTarget, nicName),
				}
			}
		} else if lastErr == nil {
			lastErr = serr
		}
	}

	if sawFakeIP != "" {
		return directTargetResolution{
			nicName:   nicName,
			localIP:   localIP,
			sawFakeIP: sawFakeIP,
			errorCode: DirectProbeErrFakeIPBlocked,
			errorText: fmt.Sprintf("DNS for %s returned TUN FakeIP (%s) and clean DNS over physical NIC %s failed", clean, sawFakeIP, nicName),
		}
	}
	errMsg := fmt.Sprintf("failed to resolve %s via physical NIC %s", clean, nicName)
	if lastErr != nil {
		errMsg = fmt.Sprintf("%s: %v", errMsg, lastErr)
	}
	return directTargetResolution{
		nicName:   nicName,
		localIP:   localIP,
		errorCode: DirectProbeErrDNSFailed,
		errorText: errMsg,
	}
}

func racePhysicalDNSServers(
	ctx context.Context,
	host string,
	localIP net.IP,
	wantV6 bool,
	servers []string,
) directDNSQueryResult {
	if len(servers) == 0 || localIP == nil {
		return directDNSQueryResult{}
	}
	localIsV6 := localIP.To4() == nil

	raceCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	ch := make(chan directDNSQueryResult, len(servers))
	for _, srv := range servers {
		serverAddr := strings.TrimSpace(srv)
		if serverAddr == "" {
			ch <- directDNSQueryResult{}
			continue
		}
		go func(addr string) {
			res := &net.Resolver{
				PreferGo: true,
				Dial: func(dctx context.Context, network, _ string) (net.Conn, error) {
					var dialNet string
					var laddr net.Addr
					if strings.HasPrefix(network, "tcp") {
						laddr = &net.TCPAddr{IP: localIP}
						if localIsV6 {
							dialNet = "tcp6"
						} else {
							dialNet = "tcp4"
						}
					} else {
						laddr = &net.UDPAddr{IP: localIP}
						if localIsV6 {
							dialNet = "udp6"
						} else {
							dialNet = "udp4"
						}
					}
					d := net.Dialer{
						Timeout:   1300 * time.Millisecond,
						LocalAddr: laddr,
					}
					return d.DialContext(dctx, dialNet, addr)
				},
			}
			// LookupIPAddr queries A + AAAA concurrently in a single round-trip.
			addrs, err := res.LookupIPAddr(raceCtx, host)
			if err != nil {
				ch <- directDNSQueryResult{lastErr: err}
				return
			}
			var matchIPs, otherIPs []net.IP
			var fakeIP string
			for _, a := range addrs {
				ip := a.IP
				if ip == nil {
					continue
				}
				if IsFakeIP(ip) {
					if fakeIP == "" {
						fakeIP = ip.String()
					}
					continue
				}
				if (wantV6 && ip.To4() == nil) || (!wantV6 && ip.To4() != nil) {
					matchIPs = appendUniqueIP(matchIPs, ip)
				} else {
					otherIPs = appendUniqueIP(otherIPs, ip)
				}
			}
			ch <- directDNSQueryResult{ips: matchIPs, otherIPs: otherIPs, sawFakeIP: fakeIP}
		}(serverAddr)
	}

	var merged directDNSQueryResult
	for i := 0; i < len(servers); i++ {
		r := <-ch
		if len(r.ips) > 0 {
			cancel()
			return r
		}
		if len(merged.otherIPs) == 0 && len(r.otherIPs) > 0 {
			merged.otherIPs = r.otherIPs
		}
		if merged.sawFakeIP == "" && r.sawFakeIP != "" {
			merged.sawFakeIP = r.sawFakeIP
		}
		if merged.lastErr == nil && r.lastErr != nil {
			merged.lastErr = r.lastErr
		}
	}
	return merged
}

type dohJSONResponse struct {
	Status int `json:"Status"`
	Answer []struct {
		Type int    `json:"type"`
		Data string `json:"data"`
	} `json:"Answer"`
}

func racePhysicalDoHEndpoints(
	ctx context.Context,
	host string,
	localIP net.IP,
	wantV6 bool,
	endpoints []directDoHEndpoint,
) directDNSQueryResult {
	if len(endpoints) == 0 || localIP == nil {
		return directDNSQueryResult{}
	}
	qType := "A"
	wantRRType := 1
	if wantV6 {
		qType = "AAAA"
		wantRRType = 28
	}
	localIsV6 := localIP.To4() == nil
	dialNet := "tcp4"
	if localIsV6 {
		dialNet = "tcp6"
	}

	raceCtx, cancel := context.WithTimeout(ctx, 2000*time.Millisecond)
	defer cancel()

	ch := make(chan directDNSQueryResult, len(endpoints))
	for _, ep := range endpoints {
		base := strings.TrimSpace(ep.baseURL)
		if base == "" {
			ch <- directDNSQueryResult{}
			continue
		}
		go func(rawBase string) {
			u, err := url.Parse(rawBase)
			if err != nil {
				ch <- directDNSQueryResult{lastErr: err}
				return
			}
			q := u.Query()
			q.Set("name", host)
			q.Set("type", qType)
			u.RawQuery = q.Encode()

			tr := &http.Transport{
				Proxy: nil, // Strictly bypass HTTP_PROXY / system proxy
				DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
					d := net.Dialer{
						Timeout:   1800 * time.Millisecond,
						LocalAddr: &net.TCPAddr{IP: localIP},
					}
					return d.DialContext(dctx, dialNet, addr)
				},
				TLSHandshakeTimeout: 1800 * time.Millisecond,
			}
			defer tr.CloseIdleConnections()

			req, err := http.NewRequestWithContext(raceCtx, http.MethodGet, u.String(), nil)
			if err != nil {
				ch <- directDNSQueryResult{lastErr: err}
				return
			}
			req.Header.Set("Accept", "application/dns-json")

			client := &http.Client{Transport: tr, Timeout: 2000 * time.Millisecond}
			resp, err := client.Do(req)
			if err != nil {
				ch <- directDNSQueryResult{lastErr: err}
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				ch <- directDNSQueryResult{lastErr: fmt.Errorf("doh HTTP %d", resp.StatusCode)}
				return
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
			if err != nil {
				ch <- directDNSQueryResult{lastErr: err}
				return
			}
			var parsed dohJSONResponse
			if err := json.Unmarshal(body, &parsed); err != nil {
				ch <- directDNSQueryResult{lastErr: err}
				return
			}
			var cleanIPs []net.IP
			var fakeIP string
			for _, ans := range parsed.Answer {
				if ans.Type != wantRRType {
					continue
				}
				ip := net.ParseIP(strings.TrimSpace(ans.Data))
				if ip == nil {
					continue
				}
				if IsFakeIP(ip) {
					if fakeIP == "" {
						fakeIP = ip.String()
					}
					continue
				}
				if (wantV6 && ip.To4() == nil) || (!wantV6 && ip.To4() != nil) {
					cleanIPs = appendUniqueIP(cleanIPs, ip)
				}
			}
			ch <- directDNSQueryResult{ips: cleanIPs, sawFakeIP: fakeIP}
		}(base)
	}

	var merged directDNSQueryResult
	for i := 0; i < len(endpoints); i++ {
		r := <-ch
		if len(r.ips) > 0 {
			cancel()
			return r
		}
		if merged.sawFakeIP == "" && r.sawFakeIP != "" {
			merged.sawFakeIP = r.sawFakeIP
		}
		if merged.lastErr == nil && r.lastErr != nil {
			merged.lastErr = r.lastErr
		}
	}
	return merged
}

func appendUniqueIP(list []net.IP, ip net.IP) []net.IP {
	if ip == nil {
		return list
	}
	norm := ip.String()
	for _, existing := range list {
		if existing.String() == norm {
			return list
		}
	}
	return append(list, ip)
}

func directDialAddr(ip net.IP, port int) string {
	return net.JoinHostPort(ip.String(), strconv.Itoa(port))
}
