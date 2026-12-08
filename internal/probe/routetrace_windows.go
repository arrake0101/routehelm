//go:build windows

package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	modIphlpapi         = syscall.NewLazyDLL("iphlpapi.dll")
	procIcmpCreateFile  = modIphlpapi.NewProc("IcmpCreateFile")
	procIcmpCloseHandle = modIphlpapi.NewProc("IcmpCloseHandle")
	procIcmpSendEcho2Ex = modIphlpapi.NewProc("IcmpSendEcho2Ex")
)

const (
	ipSuccess           = 0
	ipReqTimedOut       = 11010
	ipTTLExpiredTransit = 11013
	ipTTLExpiredReassem = 11014
)

type ipOptionInformation struct {
	Ttl         uint8
	Tos         uint8
	Flags       uint8
	OptionsSize uint8
	OptionsData uintptr
}

func ipv4ToUint32NetOrder(ip net.IP) (uint32, bool) {
	v4 := ip.To4()
	if v4 == nil {
		return 0, false
	}
	return binary.LittleEndian.Uint32(v4), true
}

func uint32NetOrderToIPv4(addr uint32) string {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], addr)
	return net.IPv4(b[0], b[1], b[2], b[3]).String()
}

// runPlatformPhysicalTraceroute probes ALL TTLs 1..maxHops using an 8-worker bounded pool
// calling Win32 IcmpSendEcho2Ex bound directly to the physical NIC IPv4 source address,
// with 130ms inter-probe spacing per TTL so campus/carrier switches do not burst-drop Probes #2/#3,
// and never quitting early when intermediate campus/ISP firewalls drop low-TTL ICMP.
func runPlatformPhysicalTraceroute(
	ctx context.Context,
	targetIP string,
	localIP net.IP,
	maxHops int,
	onPartial func([]RouteHop),
) ([]RouteHop, string, error) {
	dstParsed := net.ParseIP(targetIP)
	dstAddr, ok := ipv4ToUint32NetOrder(dstParsed)
	if !ok {
		return nil, "", errors.New("IcmpSendEcho2Ex supports IPv4 targets only")
	}
	dstStr := dstParsed.To4().String()

	var srcAddr uint32
	if localIP != nil && !localIP.IsLoopback() {
		if s, sok := ipv4ToUint32NetOrder(localIP); sok {
			srcAddr = s
		}
	}

	if err := procIcmpCreateFile.Find(); err != nil {
		return nil, "", err
	}
	if err := procIcmpSendEcho2Ex.Find(); err != nil {
		return nil, "", err
	}

	if maxHops <= 0 || maxHops > 30 {
		maxHops = 24
	}

	const probesPerHop = 3
	const probeTimeoutMs = 950
	const workerCount = 4

	results := make([]RouteHop, maxHops)
	for i := 0; i < maxHops; i++ {
		results[i] = RouteHop{
			Hop:      i + 1,
			IP:       "*",
			MaskedIP: "*",
			RTTMs:    -1,
			LossPct:  100,
		}
	}

	ttlCh := make(chan int, maxHops)
	for ttl := 1; ttl <= maxHops; ttl++ {
		ttlCh <- ttl
	}
	close(ttlCh)

	var partialMu sync.Mutex
	var wg sync.WaitGroup

	for w := 0; w < workerCount; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			handle, _, _ := procIcmpCreateFile.Call()
			if handle == 0 || handle == ^uintptr(0) {
				return
			}
			defer procIcmpCloseHandle.Call(handle)

			payload := []byte("RouteHelmTraceProbe2026!")
			replyBuf := make([]byte, 256)

			for ttl := range ttlCh {
				if ctx.Err() != nil {
					return
				}
				hopIP := "*"
				var rtts []float64
				timeouts := 0

				for p := 0; p < probesPerHop; p++ {
					if ctx.Err() != nil {
						return
					}
					if p > 0 {
						// Space probes to the same router by 130ms so LAN/carrier CoPP limiters don't drop probes #2 & #3
						select {
						case <-ctx.Done():
							return
						case <-time.After(130 * time.Millisecond):
						}
					}
					for i := range replyBuf {
						replyBuf[i] = 0
					}
					opts := ipOptionInformation{Ttl: uint8(ttl)}
					t0 := time.Now()
					ret, _, _ := procIcmpSendEcho2Ex.Call(
						handle,
						0,
						0,
						0,
						uintptr(srcAddr),
						uintptr(dstAddr),
						uintptr(unsafe.Pointer(&payload[0])),
						uintptr(len(payload)),
						uintptr(unsafe.Pointer(&opts)),
						uintptr(unsafe.Pointer(&replyBuf[0])),
						uintptr(len(replyBuf)),
						uintptr(probeTimeoutMs),
					)
					elapsedMs := float64(time.Since(t0).Microseconds()) / 1000.0
					replyAddr := binary.LittleEndian.Uint32(replyBuf[0:4])
					status := binary.LittleEndian.Uint32(replyBuf[4:8])
					kernelRTT := binary.LittleEndian.Uint32(replyBuf[8:12])

					validReply := ret > 0 || (replyAddr != 0 && (status == ipSuccess || status == ipTTLExpiredTransit || status == ipTTLExpiredReassem))
					if validReply && replyAddr != 0 && status != ipReqTimedOut {
						ipStr := uint32NetOrderToIPv4(replyAddr)
						if hopIP == "*" {
							hopIP = ipStr
						}
						rtt := elapsedMs
						if kernelRTT > 0 && math.Abs(float64(kernelRTT)-elapsedMs) > 15 {
							rtt = float64(kernelRTT)
						}
						if rtt < 0.2 {
							rtt = 0.2
						}
						rtts = append(rtts, round1(rtt))
						if ipStr == dstStr || status == ipSuccess {
							hopIP = dstStr
						}
					} else {
						timeouts++
					}
				}

				// On wireless LANs, if the destination hop itself had 1 stray timeout out of 3 probes,
				// run 1 quick verification probe so transient Wi-Fi jitter never paints a healthy target as 33% packet loss.
				if hopIP == dstStr && timeouts == 1 && len(rtts) >= 2 && ctx.Err() == nil {
					time.Sleep(120 * time.Millisecond)
					for i := range replyBuf {
						replyBuf[i] = 0
					}
					opts := ipOptionInformation{Ttl: uint8(ttl)}
					t0 := time.Now()
					ret, _, _ := procIcmpSendEcho2Ex.Call(
						handle, 0, 0, 0,
						uintptr(srcAddr), uintptr(dstAddr),
						uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)),
						uintptr(unsafe.Pointer(&opts)),
						uintptr(unsafe.Pointer(&replyBuf[0])), uintptr(len(replyBuf)),
						uintptr(probeTimeoutMs),
					)
					replyAddr := binary.LittleEndian.Uint32(replyBuf[0:4])
					status := binary.LittleEndian.Uint32(replyBuf[4:8])
					if (ret > 0 || replyAddr != 0) && status == ipSuccess {
						elapsedMs := float64(time.Since(t0).Microseconds()) / 1000.0
						if elapsedMs < 0.2 {
							elapsedMs = 0.2
						}
						rtts = append(rtts, round1(elapsedMs))
						timeouts = 0
					}
				}

				if hopIP != "*" && len(rtts) > 0 {
					med := round1(CalcMedian(rtts))
					minV, maxV := med, med
					for _, v := range rtts {
						if v < minV {
							minV = v
						}
						if v > maxV {
							maxV = v
						}
					}
					total := len(rtts) + timeouts
					partialMu.Lock()
					results[ttl-1] = RouteHop{
						Hop:      ttl,
						IP:       hopIP,
						MaskedIP: MaskEndpointIP(hopIP),
						RTTMs:    med,
						MinRTTMs: round1(minV),
						MaxRTTMs: round1(maxV),
						LossPct:  round1(float64(timeouts) * 100.0 / float64(total)),
					}
					if onPartial != nil {
						snap := truncateAtDestination(results, dstStr)
						onPartial(snap)
					}
					partialMu.Unlock()
				}
			}
		}()
	}

	wg.Wait()

	finalHops := truncateAtDestination(results, dstStr)
	finalHops = trimTrailingTimeoutHops(finalHops)
	if len(finalHops) == 0 {
		return nil, "win-icmp-nic", fmt.Errorf("no icmp replies received")
	}
	return finalHops, "win-icmp-nic", nil
}

func truncateAtDestination(hops []RouteHop, dstIP string) []RouteHop {
	out := make([]RouteHop, 0, len(hops))
	for _, h := range hops {
		out = append(out, h)
		if h.IP == dstIP {
			break
		}
	}
	return out
}
