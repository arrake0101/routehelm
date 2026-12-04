package proxy

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"
)

func startMockSTUNServer(t *testing.T, handler func(txID [12]byte, clientAddr *net.UDPAddr) []byte) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp4 mock stun: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })

	go func() {
		buf := make([]byte, 1500)
		for {
			n, addr, rerr := pc.ReadFrom(buf)
			if rerr != nil {
				return
			}
			if n < stunHeaderSize {
				continue
			}
			if binary.BigEndian.Uint16(buf[0:2]) != stunBindingRequest {
				continue
			}
			if binary.BigEndian.Uint32(buf[4:8]) != stunMagicCookie {
				continue
			}
			var txID [12]byte
			copy(txID[:], buf[8:20])
			udpAddr, _ := addr.(*net.UDPAddr)
			resp := handler(txID, udpAddr)
			if len(resp) > 0 {
				_, _ = pc.WriteTo(resp, addr)
			}
		}
	}()
	return pc.LocalAddr().String()
}

func buildMockSTUNSuccessResponse(txID [12]byte, attrType uint16, ip net.IP, port int) []byte {
	var attrVal []byte
	xored := attrType == stunAttrXORMapped

	if ip4 := ip.To4(); ip4 != nil {
		attrVal = make([]byte, 8)
		attrVal[1] = stunFamilyIPv4
		p := uint16(port)
		if xored {
			p ^= uint16(stunMagicCookie >> 16)
		}
		binary.BigEndian.PutUint16(attrVal[2:4], p)
		copy(attrVal[4:8], ip4)
		if xored {
			var cookie [4]byte
			binary.BigEndian.PutUint32(cookie[:], stunMagicCookie)
			for i := 0; i < 4; i++ {
				attrVal[4+i] ^= cookie[i]
			}
		}
	} else {
		ip6 := ip.To16()
		attrVal = make([]byte, 20)
		attrVal[1] = stunFamilyIPv6
		p := uint16(port)
		if xored {
			p ^= uint16(stunMagicCookie >> 16)
		}
		binary.BigEndian.PutUint16(attrVal[2:4], p)
		copy(attrVal[4:20], ip6)
		if xored {
			var mask [16]byte
			binary.BigEndian.PutUint32(mask[0:4], stunMagicCookie)
			copy(mask[4:16], txID[:])
			for i := 0; i < 16; i++ {
				attrVal[4+i] ^= mask[i]
			}
		}
	}

	msgLen := 4 + len(attrVal)
	pkt := make([]byte, stunHeaderSize+msgLen)
	binary.BigEndian.PutUint16(pkt[0:2], stunBindingSuccess)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(msgLen))
	binary.BigEndian.PutUint32(pkt[4:8], stunMagicCookie)
	copy(pkt[8:20], txID[:])
	binary.BigEndian.PutUint16(pkt[20:22], attrType)
	binary.BigEndian.PutUint16(pkt[22:24], uint16(len(attrVal)))
	copy(pkt[24:], attrVal)
	return pkt
}

func TestRunSTUNTest_XORMappedIPv4(t *testing.T) {
	srvAddr := startMockSTUNServer(t, func(txID [12]byte, _ *net.UDPAddr) []byte {
		return buildMockSTUNSuccessResponse(txID, stunAttrXORMapped, net.ParseIP("203.0.113.42"), 54321)
	})

	res, err := RunSTUNTest(context.Background(), srvAddr)
	if err != nil {
		t.Fatalf("RunSTUNTest failed: %v (res=%+v)", err, res)
	}
	if !res.Reachable {
		t.Fatalf("expected reachable=true, got %+v", res)
	}
	if res.MappedAddress != "203.0.113.42:54321" {
		t.Fatalf("expected mappedAddress 203.0.113.42:54321, got %q", res.MappedAddress)
	}
	if res.LatencyMs < 1 {
		t.Fatalf("expected latencyMs >= 1, got %d", res.LatencyMs)
	}
	if res.NATBehavior == "" {
		t.Fatalf("expected non-empty natBehavior")
	}
}

func TestRunSTUNTest_XORMappedIPv6AndMappedAddressFallback(t *testing.T) {
	v6IP := net.ParseIP("2001:db8::cafe:1234")
	srvV6 := startMockSTUNServer(t, func(txID [12]byte, _ *net.UDPAddr) []byte {
		return buildMockSTUNSuccessResponse(txID, stunAttrXORMapped, v6IP, 41234)
	})

	resV6, err := RunSTUNTest(context.Background(), srvV6)
	if err != nil {
		t.Fatalf("RunSTUNTest IPv6 failed: %v", err)
	}
	if !resV6.Reachable || resV6.MappedAddress != "[2001:db8::cafe:1234]:41234" {
		t.Fatalf("unexpected IPv6 STUN result: %+v", resV6)
	}

	srvMapped := startMockSTUNServer(t, func(txID [12]byte, clientAddr *net.UDPAddr) []byte {
		return buildMockSTUNSuccessResponse(txID, stunAttrMapped, net.ParseIP("198.51.100.77"), clientAddr.Port)
	})

	resMapped, err := RunSTUNTest(context.Background(), srvMapped)
	if err != nil {
		t.Fatalf("RunSTUNTest MAPPED-ADDRESS failed: %v", err)
	}
	if !resMapped.Reachable || resMapped.NATBehavior != "Port-Preserving NAT (Cone)" {
		t.Fatalf("unexpected MAPPED-ADDRESS STUN result: %+v", resMapped)
	}
}

func TestRunSTUNTest_InvalidServerAndTimeout(t *testing.T) {
	if _, err := RunSTUNTest(context.Background(), "bad server\nname"); !errors.Is(err, ErrInvalidSTUNServer) {
		t.Fatalf("expected ErrInvalidSTUNServer, got %v", err)
	}
	if norm, err := NormalizeSTUNServer(""); err != nil || norm != DefaultSTUNServer {
		t.Fatalf("expected default STUN server %q, got %q err=%v", DefaultSTUNServer, norm, err)
	}
	if norm, err := NormalizeSTUNServer("stun.example.com"); err != nil || norm != "stun.example.com:3478" {
		t.Fatalf("expected default port appended, got %q err=%v", norm, err)
	}

	// Blackhole UDP listener that never responds -> should time out cleanly.
	blackhole, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen blackhole: %v", err)
	}
	defer func() { _ = blackhole.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	res, err := RunSTUNTest(ctx, blackhole.LocalAddr().String())
	if err == nil || res.Reachable || res.Error == "" {
		t.Fatalf("expected timeout failure, got res=%+v err=%v", res, err)
	}
}
