package sshserver

import "time"

const DefaultTestPassword = "Tr0ub4dor&3!TestPass"

type Profile struct {
	HostID           string            `json:"hostId"`
	Name             string            `json:"name"`
	Role             string            `json:"role"`
	Tags             []string          `json:"tags"`
	Username         string            `json:"username"`
	Password         string            `json:"password"`
	AllowPassword    bool              `json:"allowPassword"`
	AllowPubKey      bool              `json:"allowPubKey"`
	Virt             string            `json:"virt"`
	OS               string            `json:"os"`
	Kernel           string            `json:"kernel"`
	Arch             string            `json:"arch"`
	PrivilegeCmd     string            `json:"privilegeCmd"`
	CPUCores         int               `json:"cpuCores"`
	CPUUsagePct      float64           `json:"cpuUsagePct"`
	RAMUsedMB        int               `json:"ramUsedMb"`
	RAMTotalMB       int               `json:"ramTotalMb"`
	DiskUsedGB       float64           `json:"diskUsedGb"`
	DiskTotalGB      float64           `json:"diskTotalGb"`
	MonthlyBwGB      float64           `json:"monthlyBwGb"`
	UsedBwGB         float64           `json:"usedBwGb"`
	BBRCongestion    string            `json:"bbrCongestion"`
	BBRQdisc         string            `json:"bbrQdisc"`
	BBRWritable      bool              `json:"bbrWritable"`
	NATPortRange     string            `json:"natPortRange"`
	PublicIP         string            `json:"publicIp"`
	BannerDelay      time.Duration     `json:"bannerDelay"`
	BannerDropEveryN int               `json:"bannerDropEveryN"`
	FraudScore       int               `json:"fraudScore"`
	Unlock           map[string]string `json:"unlock"`
}

func DefaultProfiles() []Profile {
	return []Profile{
		{
			HostID:        "jp-tokyo-01",
			Name:          "JP-Tokyo-01",
			Role:          "direct",
			Tags:          []string{"直连", "日本"},
			Username:      "root",
			Password:      DefaultTestPassword,
			AllowPassword: true,
			AllowPubKey:   true,
			Virt:          "kvm",
			OS:            "Debian GNU/Linux 12 (bookworm)",
			Kernel:        "6.1.0-26-amd64",
			Arch:          "x86_64",
			PrivilegeCmd:  "root",
			CPUCores:      2,
			CPUUsagePct:   14.0,
			RAMUsedMB:     420,
			RAMTotalMB:    2048,
			DiskUsedGB:    6.4,
			DiskTotalGB:   40.0,
			MonthlyBwGB:   1000,
			UsedBwGB:      312,
			BBRCongestion: "bbr",
			BBRQdisc:      "fq",
			BBRWritable:   true,
			PublicIP:      "203.0.113.42",
			BannerDelay:   10 * time.Millisecond,
			FraudScore:    18,
			Unlock: map[string]string{
				"ChatGPT": "Unlocked:JP",
				"Claude":  "Unlocked:JP",
				"Gemini":  "Unlocked:JP",
				"Netflix": "Unlocked:Full",
				"YouTube": "Unlocked:JP",
				"Disney+": "Unlocked:CDN",
			},
		},
		{
			HostID:        "sg-bgp-02",
			Name:          "SG-BGP-02",
			Role:          "relay",
			Tags:          []string{"中转", "新加坡"},
			Username:      "ubuntu",
			Password:      DefaultTestPassword,
			AllowPassword: true,
			AllowPubKey:   true,
			Virt:          "kvm",
			OS:            "Ubuntu 24.04 LTS",
			Kernel:        "6.8.0-45-generic",
			Arch:          "x86_64",
			PrivilegeCmd:  "sudo",
			CPUCores:      4,
			CPUUsagePct:   22.0,
			RAMUsedMB:     960,
			RAMTotalMB:    4096,
			DiskUsedGB:    11.2,
			DiskTotalGB:   60.0,
			MonthlyBwGB:   2000,
			UsedBwGB:      480,
			BBRCongestion: "bbr",
			BBRQdisc:      "fq",
			BBRWritable:   true,
			PublicIP:      "198.51.100.22",
			BannerDelay:   12 * time.Millisecond,
			FraudScore:    24,
			Unlock: map[string]string{
				"ChatGPT": "Unlocked:SG",
				"Claude":  "Unlocked:SG",
				"Gemini":  "Unlocked:SG",
				"Netflix": "Unlocked:Full",
				"YouTube": "Unlocked:SG",
				"Disney+": "Unlocked:SG",
			},
		},
		{
			HostID:        "us-lax-03",
			Name:          "US-LAX-03",
			Role:          "landing",
			Tags:          []string{"落地", "美国"},
			Username:      "root",
			Password:      DefaultTestPassword,
			AllowPassword: true,
			AllowPubKey:   true,
			Virt:          "kvm",
			OS:            "Debian GNU/Linux 12 (bookworm)",
			Kernel:        "6.1.0-26-amd64",
			Arch:          "x86_64",
			PrivilegeCmd:  "root",
			CPUCores:      2,
			CPUUsagePct:   9.0,
			RAMUsedMB:     310,
			RAMTotalMB:    2048,
			DiskUsedGB:    5.1,
			DiskTotalGB:   40.0,
			MonthlyBwGB:   1000,
			UsedBwGB:      190,
			BBRCongestion: "bbr",
			BBRQdisc:      "fq",
			BBRWritable:   true,
			PublicIP:      "192.0.2.88",
			BannerDelay:   142 * time.Millisecond,
			FraudScore:    12,
			Unlock: map[string]string{
				"ChatGPT": "Unlocked:US",
				"Claude":  "Unlocked:US",
				"Gemini":  "Unlocked:US",
				"Netflix": "Unlocked:Full",
				"YouTube": "Unlocked:US",
				"Disney+": "Unlocked:Full",
			},
		},
		{
			HostID:           "bad-vps-04",
			Name:             "Bad-VPS-04",
			Role:             "direct",
			Tags:             []string{"直连", "试用"},
			Username:         "root",
			Password:         DefaultTestPassword,
			AllowPassword:    true,
			AllowPubKey:      false,
			Virt:             "kvm",
			OS:               "Debian GNU/Linux 12 (bookworm)",
			Kernel:           "6.1.0-26-amd64",
			Arch:             "x86_64",
			PrivilegeCmd:     "root",
			CPUCores:         1,
			CPUUsagePct:      78.0,
			RAMUsedMB:        890,
			RAMTotalMB:       1024,
			DiskUsedGB:       15.0,
			DiskTotalGB:      20.0,
			MonthlyBwGB:      1000,
			UsedBwGB:         820,
			BBRCongestion:    "cubic",
			BBRQdisc:         "pfifo_fast",
			BBRWritable:      true,
			PublicIP:         "203.0.113.99",
			BannerDelay:      310 * time.Millisecond,
			BannerDropEveryN: 8,
			FraudScore:       88,
			Unlock: map[string]string{
				"ChatGPT": "Blocked",
				"Claude":  "Blocked",
				"Gemini":  "Blocked",
				"Netflix": "Blocked",
				"YouTube": "Unlocked:US",
				"Disney+": "Blocked",
			},
		},
		{
			HostID:        "lxc-nat-05",
			Name:          "LXC-NAT-05",
			Role:          "general",
			Tags:          []string{"通用运维", "NAT"},
			Username:      "root",
			Password:      DefaultTestPassword,
			AllowPassword: true,
			AllowPubKey:   false,
			Virt:          "lxc",
			OS:            "Alpine Linux v3.20",
			Kernel:        "6.1.0-lxc-host",
			Arch:          "x86_64",
			PrivilegeCmd:  "doas",
			CPUCores:      1,
			CPUUsagePct:   6.0,
			RAMUsedMB:     96,
			RAMTotalMB:    512,
			DiskUsedGB:    1.2,
			DiskTotalGB:   10.0,
			MonthlyBwGB:   500,
			UsedBwGB:      45,
			BBRCongestion: "unavailable",
			BBRQdisc:      "unavailable",
			BBRWritable:   false,
			NATPortRange:  "10000-10050",
			PublicIP:      "198.51.100.105",
			BannerDelay:   10 * time.Millisecond,
			FraudScore:    15,
			Unlock: map[string]string{
				"ChatGPT": "Unlocked:SG",
				"Claude":  "Unlocked:SG",
				"Gemini":  "Unlocked:SG",
				"Netflix": "Unlocked:Full",
				"YouTube": "Unlocked:SG",
				"Disney+": "Unlocked:CDN",
			},
		},
	}
}
