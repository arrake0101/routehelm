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

	// 5. Chinese Windows `毫秒` tracert locale parsing + Mainland China public IP extraction
	zhWinRaw := `
通过最多 22 个跃点跟踪到 167.253.156.4 的路由:

  1    <1 毫秒   <1 毫秒   <1 毫秒  192.168.1.1
  2     4 毫秒    4 毫秒    5 毫秒  116.228.10.1
  3    68 毫秒   67 毫秒   69 毫秒  167.253.156.4
`
	zhHops := ParseWindowsTracertOutput(zhWinRaw)
	if len(zhHops) != 3 || zhHops[2].RTTMs != 68.0 {
		t.Fatalf("expected 3 hops with 68.0ms on Chinese Windows tracert output, got %+v", zhHops)
	}
	if got := extractPublicIPFromText("当前 IP：116.228.88.45  来自于：中国 上海 电信"); got != "116.228.88.45" {
		t.Fatalf("extractPublicIPFromText(ipip) = %q, want 116.228.88.45", got)
	}
	if got := extractPublicIPFromText("Current IP Address: 223.104.68.19"); got != "223.104.68.19" {
		t.Fatalf("extractPublicIPFromText(oray) = %q, want 223.104.68.19", got)
	}

	// 6. Campus / Multi-layer LAN blocks outbound ICMP (`192.168.31.1 -> 10.60.0.1 -> 192.168.41.1 -> *`) while Direct TCP is healthy:
	// MUST NOT misclassify Hop 3 `192.168.41.1` as BGP_IEPL (`IEPL/IPLC Tunnel`) or false-alarm `RealBottleneck=true`!
	campusBlockedHops := []RouteHop{
		{Hop: 1, IP: "192.168.31.1", RTTMs: 3.3, LossPct: 0},
		{Hop: 2, IP: "10.60.0.1", RTTMs: 11.0, LossPct: 66.7},
		{Hop: 3, IP: "192.168.41.1", RTTMs: 5.0, LossPct: 66.7},
		{Hop: 4, IP: "*", RTTMs: -1, LossPct: 100},
	}
	enCampus, campusGrade, campusNote := EnrichRouteHopsWithTarget(nil, campusBlockedHops, false, "JP", "167.253.156.4", true)
	if campusGrade == "IEPL/IPLC Tunnel" || campusGrade != "内网屏蔽 ICMP (请看回程)" {
		t.Fatalf("expected honest campus ICMP-blocked grade, got %q", campusGrade)
	}
	if enCampus[2].Backbone == "BGP_IEPL" || enCampus[2].Backbone != "LAN_GW" {
		t.Fatalf("expected Hop 3 192.168.41.1 classified as LAN_GW, got %+v", enCampus[2])
	}
	if enCampus[1].RealBottleneck || enCampus[2].RealBottleneck {
		t.Fatalf("expected switch rate-limit NOT marked RealBottleneck when DirectTCP is healthy, got hop2=%+v hop3=%+v", enCampus[1], enCampus[2])
	}
	if campusNote == "" {
		t.Fatalf("expected explanatory note when local LAN firewall blocks outbound ICMP")
	}

	// 7. Parallel `/proc/uptime`-timed `ping-ttl` return sweep truncates at first destination reach & recognizes SoftBank
	parallelPingRaw := `__TOOL__=ping-ttl
TTL=1|T0=1000.00|T1=1000.00|PING 116.228.88.45: From 10.91.0.1 icmp_seq=1 Time to live exceeded
TTL=2|T0=1000.00|T1=1000.01|PING 116.228.88.45: From 61.208.15.1 icmp_seq=1 Time to live exceeded
TTL=3|T0=1000.00|T1=1000.06|PING 116.228.88.45: From 202.97.90.1 icmp_seq=1 Time to live exceeded
TTL=4|T0=1000.00|T1=1000.07|64 bytes from 116.228.88.45: icmp_seq=1 ttl=53 time=68.4 ms
TTL=5|T0=1000.00|T1=1000.07|64 bytes from 116.228.88.45: icmp_seq=1 ttl=53 time=68.6 ms
`
	parHops, parTool, err := ParseRemoteReturnOutput(parallelPingRaw)
	if err != nil || parTool != "ping-ttl" {
		t.Fatalf("parallel ping-ttl parse failed: err=%v tool=%q", err, parTool)
	}
	if len(parHops) != 4 {
		t.Fatalf("expected parallel ping-ttl to truncate at TTL=4 destination reach, got len=%d (%+v)", len(parHops), parHops)
	}
	enPar, parGrade, _ := EnrichRouteHopsWithTarget(nil, parHops, true, "JP", "116.228.88.45", true)
	if parGrade != "163 + SoftBank" {
		t.Fatalf("expected return grade '163 + SoftBank', got %q", parGrade)
	}
	if enPar[0].BackboneLabel != "机房内网网关" {
		t.Fatalf("expected return Hop 1 10.91.0.1 labeled '机房内网网关', got %q", enPar[0].BackboneLabel)
	}

	// 8. RPING direct kernel RTT avoids 60ms subshell fork delay, and BGP batch metadata synthesizes ActualLine verdict
	rpingRaw := `__TOOL__=ping-ttl
TTL=1|T0=1000.00|T1=1000.06|From 10.91.0.1 icmp_seq=1 Time to live exceeded|RPING=64 bytes from 10.91.0.1: icmp_seq=1 ttl=64 time=0.45 ms
TTL=2|T0=1000.00|T1=1000.06|From 203.198.84.254 icmp_seq=1 Time to live exceeded|RPING=64 bytes from 203.198.84.254: icmp_seq=1 ttl=63 time=1.8 ms
TTL=3|T0=1000.00|T1=1000.07|From 223.120.2.6 icmp_seq=1 Time to live exceeded|RPING=64 bytes from 223.120.2.6: icmp_seq=1 ttl=60 time=6.2 ms
TTL=4|T0=1000.00|T1=1000.09|64 bytes from 120.235.59.18: icmp_seq=1 ttl=51 time=24.6 ms|RPING=
`
	rpHops, _, err := ParseRemoteReturnOutput(rpingRaw)
	if err != nil || len(rpHops) != 4 {
		t.Fatalf("expected 4 RPING hops, got err=%v len=%d", err, len(rpHops))
	}
	if rpHops[0].RTTMs > 2.0 || rpHops[1].RTTMs != 1.8 || rpHops[2].RTTMs != 6.2 {
		t.Fatalf("expected true kernel RPING RTTs (0.5 / 1.8 / 6.2ms), got %+v", rpHops)
	}

	metaMap := map[string]ipMetaInfo{
		"120.235.59.18": {Status: "success", Query: "120.235.59.18", CountryCode: "CN", ISP: "China Mobile", AS: "AS9808 China Mobile"},
		"58.152.53.27":  {Status: "success", Query: "58.152.53.27", CountryCode: "HK", ISP: "HKT", Org: "Hong Kong Telecommunications (HKT) Limited", AS: "AS4760 HKT Limited"},
	}
	verdict := synthesizeActualLineVerdict(
		RouteTraceResult{
			OutboundGrade: "直连可达 (内网拦截中间跳)",
			ReturnGrade:   "CMI + HKT",
			DirectRTTMs:   25,
		},
		"120.235.59.18",
		"58.152.53.27",
		metaMap,
	)
	if !strings.Contains(verdict, "中国移动 (AS9808)") || !strings.Contains(verdict, "CMI + HKT") || !strings.Contains(verdict, "25ms") {
		t.Fatalf("unexpected synthesized actual line verdict: %q", verdict)
	}
}
