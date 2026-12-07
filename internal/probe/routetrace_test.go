package probe

import (
	"strings"
	"testing"
)

func TestRouteTrace_ParsersAndBackboneEnrichment(t *testing.T) {
	// 1. Windows tracert -d output with CN2 GIA (59.43.*) + mid-hop CoPP 100% timeout
	winRaw := `
Tracing route to 45.76.100.20 over a maximum of 22 hops

  1    <1 ms    <1 ms    <1 ms  192.168.1.1
  2     3 ms     3 ms     4 ms  116.228.10.1
  3     6 ms     5 ms     6 ms  202.97.33.18
  4     *        *        *     Request timed out.
  5    34 ms    34 ms    35 ms  59.43.182.10
  6    36 ms    36 ms    36 ms  45.76.100.20
`
	winHops := ParseWindowsTracertOutput(winRaw)
	if len(winHops) != 6 {
		t.Fatalf("ParseWindowsTracertOutput len=%d, want 6", len(winHops))
	}
	enrichedOut, outGrade, outAnomaly := EnrichRouteHops(winHops, false, "HK")
	if outGrade != "CN2 GIA (AS4809)" {
		t.Fatalf("outbound grade = %q, want CN2 GIA (AS4809)", outGrade)
	}
	if outAnomaly != "" {
		t.Fatalf("unexpected detour anomaly on clean HK CN2 route: %q", outAnomaly)
	}
	// Hop 4 timed out (100% loss), while Hop 6 (final destination) has 0% loss -> MUST be marked ICMPRateLimited (CoPP fake loss), NOT RealBottleneck!
	if !enrichedOut[3].ICMPRateLimited || enrichedOut[3].RealBottleneck {
		t.Fatalf("expected hop 4 CoPP ICMPRateLimited=true & RealBottleneck=false, got %+v", enrichedOut[3])
	}
	if enrichedOut[4].Backbone != "CN2_GIA" || enrichedOut[4].Tier != "premium" {
		t.Fatalf("expected hop 5 CN2_GIA premium, got %+v", enrichedOut[4])
	}

	// 2. Remote SSH mtr -z return output showing Asymmetric Return Downgrade (163 + NTT) + CoPP mid-hop 66.7% loss
	mtrReturnRaw := `__TOOL__=mtr
Start: 2026-12-08T04:00:00+0000
HOST: hk-vps-01                  Loss%   Snt   Last   Avg  Best  Wrst StDev
  1.|-- AS20473 45.76.100.1       0.0%     3    0.5   0.5   0.4   0.6   0.1
  2.|-- AS2914  129.250.2.14     66.7%     3   12.4  12.5  12.4  12.6   0.1
  3.|-- AS4134  202.97.94.122     0.0%     3   49.2  49.8  49.0  50.9   0.8
  4.|-- AS4134  116.228.88.45     0.0%     3   52.0  52.1  51.8  52.5   0.3
`
	retHops, toolUsed, err := ParseRemoteReturnOutput(mtrReturnRaw)
	if err != nil {
		t.Fatalf("ParseRemoteReturnOutput failed: %v", err)
	}
	if toolUsed != "mtr" || len(retHops) != 4 {
		t.Fatalf("tool=%q len=%d, want mtr & 4 hops", toolUsed, len(retHops))
	}
	enrichedRet, retGrade, _ := EnrichRouteHops(retHops, true, "HK")
	if retGrade != "163 + NTT" {
		t.Fatalf("return grade = %q, want 163 + NTT", retGrade)
	}
	// Hop 2 had 66.7% loss, but Hop 4 had 0.0% loss -> CoPP rate-limited, NOT real bottleneck
	if !enrichedRet[1].ICMPRateLimited || enrichedRet[1].RealBottleneck {
		t.Fatalf("expected return hop 2 ICMPRateLimited=true & RealBottleneck=false, got %+v", enrichedRet[1])
	}

	// 3. Zero-install POSIX ping TTL sweep fallback + CUII 9929 + Persistent Real Packet Loss & Trans-Oceanic Detour
	pingSweepRaw := `__TOOL__=ping-ttl
TTL=1|PING 218.105.10.20: From 103.10.20.1 icmp_seq=1 Time to live exceeded time=0.8 ms
TTL=2|PING 218.105.10.20: From 38.104.12.1 icmp_seq=1 Time to live exceeded time=148.5 ms
TTL=3|PING 218.105.10.20: From 218.105.2.10 icmp_seq=1 Time to live exceeded time=165.2 ms
`
	fallbackHops, fbTool, err := ParseRemoteReturnOutput(pingSweepRaw)
	if err != nil || fbTool != "ping-ttl" || len(fallbackHops) != 3 {
		t.Fatalf("ping-ttl fallback failed: err=%v tool=%q len=%d", err, fbTool, len(fallbackHops))
	}
	// Simulate persistent terminal loss on hop 2 & 3
	fallbackHops[1].LossPct = 18.0
	fallbackHops[2].LossPct = 20.0
	enrichedDetour, detourGrade, detourAnomaly := EnrichRouteHops(fallbackHops, true, "JP")
	if detourGrade != "CUII 9929 (AS9929)" {
		t.Fatalf("grade = %q, want CUII 9929 (AS9929)", detourGrade)
	}
	if detourAnomaly == "" || !strings.Contains(detourAnomaly, "suspected trans-oceanic detour") {
		t.Fatalf("expected trans-oceanic detour anomaly for JP +147ms Cogent spike, got %q", detourAnomaly)
	}
	if !enrichedDetour[1].RealBottleneck {
		t.Fatalf("expected persistent loss + spike hop to be marked RealBottleneck=true")
	}

	// 4. Privacy Masking for AI Route Verdict: masks subscriber home octets while preserving backbone IPs
	masked := MaskRouteTraceForAI(RouteTraceResult{
		PhysicalIP:   "192.168.1.55",
		HomeEgressIP: "116.228.88.45",
		OutboundHops: enrichedOut,
		ReturnHops:   enrichedRet,
	})
	if masked.HomeEgressIP != "116.228.*.*" {
		t.Fatalf("HomeEgressIP not masked: %q", masked.HomeEgressIP)
	}
	if masked.OutboundHops[0].IP != "192.168.*.*" || masked.OutboundHops[1].IP != "116.228.*.*" {
		t.Fatalf("expected early subscriber outbound hops masked, got hop1=%q hop2=%q", masked.OutboundHops[0].IP, masked.OutboundHops[1].IP)
	}
	if masked.OutboundHops[4].IP != "59.43.182.10" {
		t.Fatalf("expected CN2 GIA carrier backbone IP preserved unmasked for AI diagnosis, got %q", masked.OutboundHops[4].IP)
	}
	if masked.ReturnHops[3].IP != "116.228.*.*" {
		t.Fatalf("expected final subscriber return hop masked, got %q", masked.ReturnHops[3].IP)
	}
}
