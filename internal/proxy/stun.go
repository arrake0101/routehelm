package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultSTUNServer = "stun.cloudflare.com:3478"
	defaultSTUNPort   = "3478"
	defaultSTUNTimeout = 4 * time.Second

	stunHeaderSize            = 20
	stunMagicCookie    uint32 = 0x2112A442
	stunBindingRequest uint16 = 0x0001
	stunBindingSuccess uint16 = 0x0101
	stunAttrMapped     uint16 = 0x0001
	stunAttrXORMapped  uint16 = 0x0020
	stunFamilyIPv4     byte   = 0x01
	stunFamilyIPv6     byte   = 0x02
)

// ErrInvalidSTUNServer indicates a syntactically invalid STUN server address.
var ErrInvalidSTUNServer = errors.New("invalid STUN server address")

// NormalizeSTUNServer validates and normalizes a STUN host[:port] string,
// defaulting to DefaultSTUNServer when empty and port 3478 when omitted.
func NormalizeSTUNServer(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DefaultSTUNServer, nil
	}
	if strings.ContainsAny(s, " \t\r\n\x00/?#@") {
		return "", fmt.Errorf("%w: contains invalid characters", ErrInvalidSTUNServer)
	}
	// Strip optional "stun:" scheme prefix.
	if strings.HasPrefix(strings.ToLower(s), "stun:") {
		s = strings.TrimSpace(s[len("stun:"):])
	}
	if s == "" {
		return DefaultSTUNServer, nil
	}

	if host, port, err := net.SplitHostPort(s); err == nil {
		host = strings.TrimSpace(host)
		port = strings.TrimSpace(port)
		if host == "" {
			return "", fmt.Errorf("%w: host is empty", ErrInvalidSTUNServer)
		}
		p, perr := strconv.Atoi(port)
		if perr != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("%w: invalid port %q", ErrInvalidSTUNServer, port)
		}
		return net.JoinHostPort(host, strconv.Itoa(p)), nil
	}

	host := strings.Trim(s, "[]")
	if host == "" {
		return "", fmt.Errorf("%w: host is empty", ErrInvalidSTUNServer)
	}
	return net.JoinHostPort(host, defaultSTUNPort), nil
}

// RunSTUNTest performs an RFC 5389 UDP STUN Binding Request against server (defaulting to
// stun.cloudflare.com:3478 with a 4s timeout) and parses XOR-MAPPED-ADDRESS (0x0020) or
// MAPPED-ADDRESS (0x0001) for IPv4/IPv6.
func RunSTUNTest(ctx context.Context, server string) (STUNCheckResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target, err := NormalizeSTUNServer(server)
	if err != nil {
		return STUNCheckResult{
			Server:    strings.TrimSpace(server),
			Reachable: false,
			Error:     err.Error(),
		}, err
	}

	res := STUNCheckResult{
		Server: target,
	}

	runCtx, cancel := context.WithTimeout(ctx, defaultSTUNTimeout)
	defer cancel()

	var dialer net.Dialer
	conn, err := dialer.DialContext(runCtx, "udp", target)
	if err != nil {
		res.Error = err.Error()
		return res, err
	}
	defer func() { _ = conn.Close() }()

	if deadline, ok := runCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(defaultSTUNTimeout))
	}

	reqPacket, txID, err := buildSTUNBindingRequest()
	if err != nil {
		res.Error = err.Error()
		return res, err
	}

	start := time.Now()
	if _, err := conn.Write(reqPacket); err != nil {
		res.Error = err.Error()
		return res, err
	}

	buf := make([]byte, 1500)
	for {
		n, rerr := conn.Read(buf)
		if rerr != nil {
			res.Error = rerr.Error()
			return res, rerr
		}
		ip, port, perr := parseSTUNBindingResponse(buf[:n], txID)
		if perr != nil {
			// Ignore mismatched transaction IDs or stray packets until deadline expires.
			if errors.Is(perr, errSTUNTxIDMismatch) {
				continue
			}
			res.Error = perr.Error()
			return res, perr
		}
		latency := int(time.Since(start).Milliseconds())
		if latency < 1 {
			latency = 1
		}
		res.Reachable = true
		res.MappedAddress = net.JoinHostPort(ip.String(), strconv.Itoa(port))
		res.NATBehavior = classifySTUNNATBehavior(conn.LocalAddr(), ip, port)
		res.LatencyMs = latency
		return res, nil
	}
}

var errSTUNTxIDMismatch = errors.New("stun transaction id mismatch")

func buildSTUNBindingRequest() ([]byte, [12]byte, error) {
	var txID [12]byte
	if _, err := rand.Read(txID[:]); err != nil {
		return nil, txID, fmt.Errorf("generate stun transaction id: %w", err)
	}
	pkt := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(pkt[0:2], stunBindingRequest)
	binary.BigEndian.PutUint16(pkt[2:4], 0)
	binary.BigEndian.PutUint32(pkt[4:8], stunMagicCookie)
	copy(pkt[8:20], txID[:])
	return pkt, txID, nil
}

func parseSTUNBindingResponse(pkt []byte, expectedTxID [12]byte) (net.IP, int, error) {
	if len(pkt) < stunHeaderSize {
		return nil, 0, fmt.Errorf("stun response too short (%d bytes)", len(pkt))
	}
	msgType := binary.BigEndian.Uint16(pkt[0:2])
	msgLen := int(binary.BigEndian.Uint16(pkt[2:4]))
	cookie := binary.BigEndian.Uint32(pkt[4:8])
	if cookie != stunMagicCookie {
		return nil, 0, fmt.Errorf("invalid stun magic cookie: 0x%08x", cookie)
	}
	if !bytes.Equal(pkt[8:20], expectedTxID[:]) {
		return nil, 0, errSTUNTxIDMismatch
	}
	if msgType != stunBindingSuccess {
		return nil, 0, fmt.Errorf("unexpected stun response message type: 0x%04x", msgType)
	}
	if stunHeaderSize+msgLen > len(pkt) {
		return nil, 0, fmt.Errorf("truncated stun response body (declared %d, have %d)", msgLen, len(pkt)-stunHeaderSize)
	}

	attrs := pkt[stunHeaderSize : stunHeaderSize+msgLen]
	var (
		fallbackIP   net.IP
		fallbackPort int
	)

	offset := 0
	for offset+4 <= len(attrs) {
		attrType := binary.BigEndian.Uint16(attrs[offset : offset+2])
		attrLen := int(binary.BigEndian.Uint16(attrs[offset+2 : offset+4]))
		offset += 4
		if offset+attrLen > len(attrs) {
			break
		}
		val := attrs[offset : offset+attrLen]
		// RFC 5389 Section 15: attributes are padded to a 4-byte boundary.
		paddedLen := (attrLen + 3) &^ 3
		offset += paddedLen

		switch attrType {
		case stunAttrXORMapped:
			if ip, port, ok := parseSTUNAddressAttr(val, true, expectedTxID); ok {
				return ip, port, nil
			}
		case stunAttrMapped:
			if ip, port, ok := parseSTUNAddressAttr(val, false, expectedTxID); ok {
				fallbackIP = ip
				fallbackPort = port
			}
		}
	}

	if fallbackIP != nil {
		return fallbackIP, fallbackPort, nil
	}
	return nil, 0, errors.New("stun response did not contain XOR-MAPPED-ADDRESS or MAPPED-ADDRESS")
}

func parseSTUNAddressAttr(val []byte, xored bool, txID [12]byte) (net.IP, int, bool) {
	if len(val) < 8 {
		return nil, 0, false
	}
	family := val[1]
	port := binary.BigEndian.Uint16(val[2:4])
	if xored {
		port ^= uint16(stunMagicCookie >> 16)
	}

	switch family {
	case stunFamilyIPv4:
		if len(val) < 8 {
			return nil, 0, false
		}
		ipBytes := make([]byte, 4)
		copy(ipBytes, val[4:8])
		if xored {
			var cookieBytes [4]byte
			binary.BigEndian.PutUint32(cookieBytes[:], stunMagicCookie)
			for i := 0; i < 4; i++ {
				ipBytes[i] ^= cookieBytes[i]
			}
		}
		return net.IP(ipBytes), int(port), true

	case stunFamilyIPv6:
		if len(val) < 20 {
			return nil, 0, false
		}
		ipBytes := make([]byte, 16)
		copy(ipBytes, val[4:20])
		if xored {
			var mask [16]byte
			binary.BigEndian.PutUint32(mask[0:4], stunMagicCookie)
			copy(mask[4:16], txID[:])
			for i := 0; i < 16; i++ {
				ipBytes[i] ^= mask[i]
			}
		}
		return net.IP(ipBytes), int(port), true

	default:
		return nil, 0, false
	}
}

func classifySTUNNATBehavior(localAddr net.Addr, mappedIP net.IP, mappedPort int) string {
	udpLocal, ok := localAddr.(*net.UDPAddr)
	if !ok || udpLocal == nil || udpLocal.IP == nil {
		return "NAT Mapped"
	}
	if udpLocal.IP.Equal(mappedIP) && udpLocal.Port == mappedPort {
		return "Open Internet (No NAT)"
	}
	if udpLocal.Port == mappedPort {
		return "Port-Preserving NAT (Cone)"
	}
	return "Address & Port Mapped NAT"
}
