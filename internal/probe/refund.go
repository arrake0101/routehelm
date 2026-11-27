package probe

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"routehelm/internal/i18n"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type RefundEvidence struct {
	HostID      string `json:"hostId"`
	HostName    string `json:"hostName"`
	Locale      string `json:"locale"`
	ZeroWrite   bool   `json:"zeroWrite"`
	MutatingOps int    `json:"mutatingOps"`
	Header      string `json:"header"`
	Summary     string `json:"summary"`
	PlainText   string `json:"plainText"`
	IsPureASCII bool   `json:"isPureAscii"`
}

// BuildRefundEvidence generates a scrubbed bilingual refund evidence ticket honoring
// exportLocale independently of ui.locale and strictly verifying ZeroWrite vs MutatingOps.
func BuildRefundEvidence(
	host store.HostRecord,
	mutated bool,
	exportLocale string,
	reason string,
	eng *i18n.Engine,
	v *vault.Vault,
) RefundEvidence {
	loc := strings.TrimSpace(exportLocale)
	if loc == "" {
		loc = "en-US"
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Network / IP Quality Inspection"
	}

	var snap ProbeSnapshot
	_ = json.Unmarshal([]byte(host.ProbeJSON), &snap)
	var facts HostFacts
	_ = json.Unmarshal([]byte(host.FactsJSON), &facts)
	if snap.Facts.OS != "" {
		facts = snap.Facts
	}

	zeroWrite := !mutated && host.ZeroWrite && host.MutatingOps == 0
	mutOps := host.MutatingOps
	if mutated && mutOps == 0 {
		mutOps = 1
	}

	header := fmt.Sprintf("REFUND EVIDENCE TICKET - Host: %s | Reason: %s", host.Name, reason)
	summary := "Zero-write circuit breaker verified prior to any configuration mutation."
	if !zeroWrite {
		summary = fmt.Sprintf("Host has recorded %d mutating disk write(s); zero-write status is NOT active.", mutOps)
	}
	if eng != nil {
		header = eng.RenderRefundTicketHeader(loc, host.Name, reason)
		if zeroWrite {
			summary = eng.T(loc, "export.refund.summary")
		} else {
			summary = eng.T(loc, "export.refund.mutatedSummary")
		}
	}

	virt := strings.ToUpper(facts.Virt)
	if virt == "" {
		virt = "UNKNOWN"
	}
	osName := facts.OS
	if osName == "" {
		osName = "Unknown Linux"
	}
	rtt := host.LastRTTMs
	if snap.Network.AvgRTTMs >= 0 && snap.Network.Samples > 0 {
		rtt = snap.Network.AvgRTTMs
	}
	lossStr := fmt.Sprintf("%.1f%%", snap.Network.LossPct)
	fraudStr := "N/A"
	if snap.Fraud.Score >= 0 {
		fraudStr = fmt.Sprintf("%d/100 (%s)", snap.Fraud.Score, snap.Fraud.RiskLevel)
	}

	var unlockParts []string
	for _, u := range snap.Unlock {
		label := u.Status
		if u.Region != "" {
			label += ":" + u.Region
		}
		unlockParts = append(unlockParts, fmt.Sprintf("%s=%s", u.Service, label))
	}
	unlockLine := "N/A"
	if len(unlockParts) > 0 {
		unlockLine = strings.Join(unlockParts, ", ")
	}

	var lines []string
	if strings.HasPrefix(strings.ToLower(loc), "zh") {
		diskLine := "磁盘写入: 0 bytes (零写入无痕验收)"
		if !zeroWrite {
			diskLine = fmt.Sprintf("磁盘写入: 已写入 (%d 次远端变更操作)", mutOps)
		}
		lines = []string{
			header,
			fmt.Sprintf("主机: %s (%s:%d) | 虚拟化: %s | 系统: %s", host.Name, host.Host, host.Port, virt, osName),
			fmt.Sprintf("网络直连 RTT/丢包: %dms / %s | IP 欺诈分 (Scamalytics): %s", rtt, lossStr, fraudStr),
			fmt.Sprintf("流媒体与 AI 解锁: %s", unlockLine),
			diskLine,
			fmt.Sprintf("结论: %s", summary),
			fmt.Sprintf("生成时间 (UTC): %s", time.Now().UTC().Format(time.RFC3339)),
		}
	} else {
		diskLine := "Disk Writes: 0 bytes (Zero-Write Verified)"
		if !zeroWrite {
			diskLine = fmt.Sprintf("Disk Writes: MUTATED (%d mutating operations recorded)", mutOps)
		}
		lines = []string{
			header,
			fmt.Sprintf("Host: %s (%s:%d) | Virt: %s | OS: %s", host.Name, host.Host, host.Port, virt, osName),
			fmt.Sprintf("RTT/Loss: %dms / %s | Scamalytics: %s", rtt, lossStr, fraudStr),
			fmt.Sprintf("Unlock Matrix: %s", unlockLine),
			diskLine,
			fmt.Sprintf("Summary: %s", summary),
			fmt.Sprintf("GeneratedAt: %s", time.Now().UTC().Format(time.RFC3339)),
		}
	}

	plain := strings.Join(lines, "\n")
	if !strings.HasPrefix(strings.ToLower(loc), "zh") {
		plain = strings.ReplaceAll(plain, "\u2014", "-")
	}
	if v != nil {
		plain = v.ScrubText(plain)
		header = v.ScrubText(header)
		summary = v.ScrubText(summary)
	}

	return RefundEvidence{
		HostID:      host.ID,
		HostName:    host.Name,
		Locale:      loc,
		ZeroWrite:   zeroWrite,
		MutatingOps: mutOps,
		Header:      header,
		Summary:     summary,
		PlainText:   plain,
		IsPureASCII: i18n.IsPureASCII(plain),
	}
}
