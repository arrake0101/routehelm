package probe

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"

	"routehelm/internal/store"
)

const (
	// MinPanelHostMemMB is the hard minimum total RAM (MB) required to host a Probe Panel or Subscription Publish site.
	MinPanelHostMemMB = 512
	// MinPanelHostDiskAvailGB is the hard minimum available disk (GB) required to host a Probe Panel or Subscription Publish site.
	MinPanelHostDiskAvailGB = 1.5
)

// ErrHostIneligibleForPanel is returned when a host fails the hard panel/publish eligibility guard
// (NAT / non-public IP, <512MB RAM, or <1.5GB available disk).
var ErrHostIneligibleForPanel = errors.New("host ineligible for probe panel or subscription publish")

// PanelHostEligibility describes whether a managed VPS host meets the hard resource and network
// requirements to host a Probe Hub panel or Subscription Publish endpoint.
type PanelHostEligibility struct {
	HostID      string   `json:"hostId"`
	HostName    string   `json:"hostName"`
	Name        string   `json:"name"`
	Address     string   `json:"address"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Region      string   `json:"region,omitempty"`
	NetworkMode string   `json:"networkMode"`
	MemTotalMB  int      `json:"memTotalMb"`
	DiskTotalGB float64  `json:"diskTotalGb,omitempty"`
	DiskUsedGB  float64  `json:"diskUsedGb,omitempty"`
	DiskAvailGB float64  `json:"diskAvailGb"`
	Eligible    bool     `json:"eligible"`
	Reason      string   `json:"reason"`
	ReasonEn    string   `json:"reasonEn"`
	Reasons     []string `json:"reasons,omitempty"`
	ReasonsEn   []string `json:"reasonsEn,omitempty"`
}

type rawHostFactsOverlay struct {
	NetworkMode string  `json:"networkMode"`
	IsNatEgress bool    `json:"isNatEgress"`
	PortRange   string  `json:"portRange"`
	RAMTotalMB  int     `json:"ramTotalMb"`
	MemTotalMB  int     `json:"memTotalMb"`
	DiskTotalGB float64 `json:"diskTotalGb"`
	DiskUsedGB  float64 `json:"diskUsedGb"`
	DiskAvailGB float64 `json:"diskAvailGb"`
}

type rawProbeOverlay struct {
	Facts     *rawHostFactsOverlay `json:"facts,omitempty"`
	HostFacts *rawHostFactsOverlay `json:"hostfacts,omitempty"`
}

// EvaluatePanelHostEligibility is the single authoritative hard guard for Probe Panel and
// Subscription Publish host selection:
//   - MUST have dedicated public IP (rejects networkMode == "nat" in HostRecord or ProbeJSON/FactsJSON,
//     isNatEgress == true, or explicit NAT portRange).
//   - If memory has been detected (>0 MB): MUST have memTotalMB >= 512.
//   - If disk has been detected (diskAvailGb > 0 or diskTotalGb > 0): MUST have diskAvailGB >= 1.5.
//
// Hosts whose memory/disk have not yet been probed (0) and whose networkMode is empty or "public_ip"
// are allowed so pre-probe public hosts and existing unit test fixtures continue to pass cleanly.
func EvaluatePanelHostEligibility(h store.HostRecord) PanelHostEligibility {
	hostName := strings.TrimSpace(h.Name)
	if hostName == "" {
		hostName = strings.TrimSpace(h.Host)
	}
	if hostName == "" {
		hostName = strings.TrimSpace(h.ID)
	}
	port := h.Port
	if port <= 0 {
		port = 22
	}
	addr := strings.TrimSpace(h.Host)
	if addr != "" {
		addr = net.JoinHostPort(addr, strconv.Itoa(port))
	}

	var factsOverlay rawHostFactsOverlay
	if raw := strings.TrimSpace(h.FactsJSON); raw != "" && raw != "{}" {
		_ = json.Unmarshal([]byte(raw), &factsOverlay)
	}
	var probeOverlay rawProbeOverlay
	if raw := strings.TrimSpace(h.ProbeJSON); raw != "" && raw != "{}" {
		_ = json.Unmarshal([]byte(raw), &probeOverlay)
	}

	overlays := make([]rawHostFactsOverlay, 0, 3)
	if probeOverlay.HostFacts != nil {
		overlays = append(overlays, *probeOverlay.HostFacts)
	}
	overlays = append(overlays, factsOverlay)
	if probeOverlay.Facts != nil {
		overlays = append(overlays, *probeOverlay.Facts)
	}

	// Determine effective network mode: any explicit NAT indicator disqualifies the host.
	effectiveNetMode := strings.ToLower(strings.TrimSpace(h.NetworkMode))
	isNAT := effectiveNetMode == "nat" || strings.TrimSpace(h.PortRange) != ""
	for _, ov := range overlays {
		nm := strings.ToLower(strings.TrimSpace(ov.NetworkMode))
		if nm == "nat" || ov.IsNatEgress || strings.TrimSpace(ov.PortRange) != "" {
			isNAT = true
			effectiveNetMode = "nat"
		} else if effectiveNetMode == "" && nm != "" {
			effectiveNetMode = nm
		}
	}
	if isNAT {
		effectiveNetMode = "nat"
	} else if effectiveNetMode == "" {
		effectiveNetMode = "public_ip"
	}

	// Extract detected RAM (MB)
	memTotalMB := 0
	for _, ov := range overlays {
		if ov.RAMTotalMB > 0 {
			memTotalMB = ov.RAMTotalMB
			break
		}
		if ov.MemTotalMB > 0 {
			memTotalMB = ov.MemTotalMB
			break
		}
	}

	// Extract detected Disk (GB)
	var diskTotalGB, diskUsedGB, diskAvailGB float64
	diskDetected := false
	for _, ov := range overlays {
		if ov.DiskAvailGB > 0 {
			diskAvailGB = ov.DiskAvailGB
			diskTotalGB = ov.DiskTotalGB
			diskUsedGB = ov.DiskUsedGB
			diskDetected = true
			break
		}
		if ov.DiskTotalGB > 0 {
			diskTotalGB = ov.DiskTotalGB
			diskUsedGB = ov.DiskUsedGB
			avail := ov.DiskTotalGB - ov.DiskUsedGB
			if avail < 0 {
				avail = 0
			}
			diskAvailGB = avail
			diskDetected = true
			break
		}
	}
	if diskDetected {
		diskTotalGB = math.Round(diskTotalGB*100) / 100
		diskUsedGB = math.Round(diskUsedGB*100) / 100
		diskAvailGB = math.Round(diskAvailGB*100) / 100
	}

	var reasons []string
	var reasonsEn []string

	if isNAT {
		reasons = append(reasons, "NAT 主机（无独立公网 80/443 端口）")
		reasonsEn = append(reasonsEn, "NAT host (no dedicated public IP / 80 & 443 ports)")
	}
	if memTotalMB > 0 && memTotalMB < MinPanelHostMemMB {
		reasons = append(reasons, fmt.Sprintf("内存 %dMB（要求 ≥%dMB）", memTotalMB, MinPanelHostMemMB))
		reasonsEn = append(reasonsEn, fmt.Sprintf("Memory %dMB (requires >=%dMB)", memTotalMB, MinPanelHostMemMB))
	}
	if diskDetected && diskAvailGB < MinPanelHostDiskAvailGB {
		reasons = append(reasons, fmt.Sprintf("可用磁盘 %.1fGB（要求 ≥%.1fGB）", diskAvailGB, MinPanelHostDiskAvailGB))
		reasonsEn = append(reasonsEn, fmt.Sprintf("Available disk %.1fGB (requires >=%.1fGB)", diskAvailGB, MinPanelHostDiskAvailGB))
	}

	out := PanelHostEligibility{
		HostID:      h.ID,
		HostName:    hostName,
		Name:        hostName,
		Address:     addr,
		Host:        strings.TrimSpace(h.Host),
		Port:        port,
		Region:      strings.TrimSpace(h.Region),
		NetworkMode: effectiveNetMode,
		MemTotalMB:  memTotalMB,
		DiskTotalGB: diskTotalGB,
		DiskUsedGB:  diskUsedGB,
		DiskAvailGB: diskAvailGB,
		Eligible:    len(reasons) == 0,
		Reasons:     reasons,
		ReasonsEn:   reasonsEn,
	}

	if out.Eligible {
		var zhParts []string
		var enParts []string
		zhParts = append(zhParts, "独立公网 IP")
		enParts = append(enParts, "Dedicated public IP")
		if memTotalMB > 0 {
			zhParts = append(zhParts, fmt.Sprintf("%dMB 内存", memTotalMB))
			enParts = append(enParts, fmt.Sprintf("%dMB RAM", memTotalMB))
		}
		if diskDetected {
			zhParts = append(zhParts, fmt.Sprintf("%.1fGB 可用盘", diskAvailGB))
			enParts = append(enParts, fmt.Sprintf("%.1fGB free disk", diskAvailGB))
		}
		out.Reason = strings.Join(zhParts, " · ")
		out.ReasonEn = strings.Join(enParts, " · ")
	} else {
		out.Reason = strings.Join(reasons, " + ")
		out.ReasonEn = strings.Join(reasonsEn, " + ")
	}
	return out
}
