package probe

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

type HostFacts struct {
	OS           string  `json:"os"`
	Kernel       string  `json:"kernel"`
	Arch         string  `json:"arch"`
	Virt         string  `json:"virt"`
	PrivilegeCmd string  `json:"privilegeCmd"`
	CPUCores     int     `json:"cpuCores"`
	CPUUsagePct  float64 `json:"cpuUsagePct"`
	RAMUsedMB    int     `json:"ramUsedMb"`
	RAMTotalMB   int     `json:"ramTotalMb"`
	DiskUsedGB   float64 `json:"diskUsedGb"`
	DiskTotalGB  float64 `json:"diskTotalGb"`
	BBRStatus    string  `json:"bbrStatus"`
	PublicIP     string  `json:"publicIp"`
	UsedBwGB     float64 `json:"usedBwGb"`
	MonthlyBwGB  float64 `json:"monthlyBwGb"`
	NetworkMode  string  `json:"networkMode"`
	PortRange    string  `json:"portRange,omitempty"`
	CollectedAt  string  `json:"collectedAt"`
}

const hostFactsProbeScript = `sh -c '
echo "UNAME=$(uname -srm)"
if [ -f /etc/os-release ]; then . /etc/os-release 2>/dev/null; echo "OS=${PRETTY_NAME:-$NAME $VERSION_ID}"; fi
VIRT=$(systemd-detect-virt 2>/dev/null || true)
if [ -z "$VIRT" ] || [ "$VIRT" = "none" ]; then
  if grep -qaE "lxc|lxd" /proc/1/cgroup 2>/dev/null || grep -qa lxc /proc/1/environ 2>/dev/null; then VIRT=lxc;
  elif [ -f /.dockerenv ] || grep -qaE "docker|containerd|kubepods" /proc/1/cgroup 2>/dev/null; then VIRT=docker;
  elif [ -f /proc/user_beancounters ]; then VIRT=openvz;
  elif [ -r /sys/class/dmi/id/product_name ]; then
    PROD=$(tr "[:upper:]" "[:lower:]" < /sys/class/dmi/id/product_name 2>/dev/null || true)
    case "$PROD" in *kvm*|*qemu*) VIRT=kvm ;; *vmware*) VIRT=vmware ;; *virtualbox*) VIRT=oracle ;; *hyper-v*|*microsoft*) VIRT=microsoft ;; *xen*) VIRT=xen ;; esac
  fi
fi
echo "VIRT=${VIRT:-kvm}"
if [ "$(id -u)" = "0" ]; then PRIV=root; elif command -v doas >/dev/null 2>&1; then PRIV=doas; elif command -v sudo >/dev/null 2>&1; then PRIV=sudo; else PRIV=user; fi
echo "PRIV=$PRIV"
echo "CPU=$(nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo 2>/dev/null || echo 1)"
if [ -r /proc/stat ]; then
  CPU1=$(awk "/^cpu /{print \$2+\$3+\$4+\$5+\$6+\$7+\$8, \$5+\$6}" /proc/stat 2>/dev/null)
  sleep 0.2 2>/dev/null || sleep 1
  CPU2=$(awk "/^cpu /{print \$2+\$3+\$4+\$5+\$6+\$7+\$8, \$5+\$6}" /proc/stat 2>/dev/null)
  echo "CPU_PCT=$(printf "%s %s\n" "$CPU1" "$CPU2" | awk "{dt=\$3-\$1; di=\$4-\$2; if(dt>0) printf \"%.1f\", (dt-di)*100/dt; else print \"0.0\"}")"
fi
if [ -r /proc/meminfo ]; then
  echo "MEM=$(awk "/^MemTotal:/{t=\$2} /^MemAvailable:/{a=\$2; ha=1} /^MemFree:/{f=\$2} /^Buffers:/{b=\$2} /^Cached:/{c=\$2} END{if(t>0){avail=(ha?a:(f+b+c)); used=t-avail; if(used<0)used=0; printf \"%d/%d\", int(used/1024), int(t/1024)}}" /proc/meminfo 2>/dev/null)"
else
  echo "MEM=$(free -m 2>/dev/null | awk "/^Mem:/{print \$3\"/\"\$2}" || true)"
fi
echo "DISK=$(df -kP / 2>/dev/null | awk "NR==2{print \$3\"/\"\$2}" || true)"
echo "CC=$(cat /proc/sys/net/ipv4/tcp_congestion_control 2>/dev/null || echo unavailable)"
echo "QDISC=$(cat /proc/sys/net/core/default_qdisc 2>/dev/null || echo unavailable)"
PUBIP=$(ip -o -4 addr show scope global 2>/dev/null | awk "{split(\$4,a,\"/\"); ip=a[1]; if(ip !~ /^(10\.|127\.|169\.254\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[0-1])\.|100\.(6[4-9]|[7-9][0-9]|1[0-1][0-9]|12[0-7])\.)/){print ip; exit}}" || true)
if [ -z "$PUBIP" ]; then
  PUBIP=$(ip -o -6 addr show scope global 2>/dev/null | awk "{split(\$4,a,\"/\"); ip=a[1]; if(tolower(ip) !~ /^(fe80:|fc|fd|::1$)/){print ip; exit}}" || true)
fi
echo "IP=$PUBIP"
echo "NETDEV=$(awk -F "[: ]+" "NR>2{iface=\$1; if(iface==\"\") iface=\$2; if(iface !~ /^(lo|docker.*|veth.*|br-.*|virbr.*|cni.*|flannel.*|cali.*|podman.*|tun.*|wg.*)$/){if(\$1==\"\"){rx+=\$3;tx+=\$11}else{rx+=\$2;tx+=\$10}}}END{printf \"%.2f\", (rx+tx)/1073741824}" /proc/net/dev 2>/dev/null || echo 0)"
echo "NAT=$(cat /etc/routehelm-nat-range 2>/dev/null || true)"
'`

// CollectHostFacts executes a strictly read-only POSIX shell inspection over an active SSH connection.
func CollectHostFacts(ctx context.Context, client *gossh.Client) (HostFacts, error) {
	if client == nil {
		return HostFacts{}, fmt.Errorf("ssh client is nil")
	}
	sess, err := client.NewSession()
	if err != nil {
		return HostFacts{}, fmt.Errorf("open probe session: %w", err)
	}
	defer sess.Close()

	type res struct {
		out []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		out, err := sess.CombinedOutput(hostFactsProbeScript)
		ch <- res{out: out, err: err}
	}()

	var raw string
	select {
	case <-ctx.Done():
		_ = sess.Close()
		return HostFacts{}, ctx.Err()
	case r := <-ch:
		if r.err != nil && len(r.out) == 0 {
			return HostFacts{}, fmt.Errorf("run hostfacts probe: %w", r.err)
		}
		raw = string(r.out)
	}

	facts := ParseHostFactsOutput(raw)
	facts.CollectedAt = time.Now().UTC().Format(time.RFC3339)
	return facts, nil
}

func ParseHostFactsOutput(raw string) HostFacts {
	facts := HostFacts{
		NetworkMode: "public_ip",
		BBRStatus:   "unknown",
	}
	var cc, qdisc string

	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		switch k {
		case "UNAME":
			fields := strings.Fields(v)
			if len(fields) >= 2 {
				facts.Kernel = fields[1]
			}
			if len(fields) >= 3 {
				facts.Arch = fields[2]
			}
		case "OS":
			facts.OS = strings.Trim(v, `"'`)
		case "VIRT":
			facts.Virt = strings.ToLower(strings.TrimSpace(v))
		case "PRIV":
			facts.PrivilegeCmd = strings.ToLower(strings.TrimSpace(v))
		case "CPU":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				facts.CPUCores = n
			}
		case "CPU_PCT":
			if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64); err == nil {
				facts.CPUUsagePct = f
			}
		case "MEM":
			parts := strings.Split(v, "/")
			if len(parts) == 2 {
				facts.RAMUsedMB, _ = strconv.Atoi(strings.TrimSpace(parts[0]))
				facts.RAMTotalMB, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
			}
		case "DISK":
			parts := strings.Split(v, "/")
			if len(parts) == 2 {
				usedK, _ := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
				totK, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
				facts.DiskUsedGB = usedK / (1024 * 1024)
				facts.DiskTotalGB = totK / (1024 * 1024)
			}
		case "CC":
			cc = strings.TrimSpace(v)
		case "QDISC":
			qdisc = strings.TrimSpace(v)
		case "IP":
			cand := CanonicalizeHost(v)
			if ip := net.ParseIP(cand); ip != nil && !IsNonPublicIP(ip) {
				facts.PublicIP = ip.String()
			}
		case "NETDEV":
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				facts.UsedBwGB = f
			}
		case "MONTHLY_BW_GB":
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				facts.MonthlyBwGB = f
			}
		case "NAT":
			if v != "" {
				facts.NetworkMode = "nat"
				facts.PortRange = v
			}
		}
	}

	if facts.Virt == "lxc" || facts.Virt == "openvz" {
		if cc == "" || cc == "unavailable" || cc == "permission_denied" {
			facts.BBRStatus = "N/A (" + strings.ToUpper(facts.Virt) + ")"
		} else if qdisc != "" && qdisc != "unavailable" {
			facts.BBRStatus = cc + " + " + qdisc
		} else {
			facts.BBRStatus = cc
		}
	} else if cc != "" && cc != "unavailable" {
		if qdisc != "" && qdisc != "unavailable" {
			facts.BBRStatus = cc + " + " + qdisc
		} else {
			facts.BBRStatus = cc
		}
	}

	return facts
}
