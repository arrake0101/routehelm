//go:build !windows

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

func hideConsoleWindow(_ *exec.Cmd) {}

func discoverMagpieProcessListenersOS() []magpieProcessListener {
	if runtime.GOOS == "linux" {
		return discoverMagpieProcessListenersLinux()
	}
	return discoverMagpieProcessListenersLsof()
}

func discoverMagpieProcessListenersLinux() []magpieProcessListener {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	type procInfo struct {
		pid     int
		exePath string
	}
	inodeOwner := make(map[string]procInfo)
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid <= 0 {
			continue
		}
		commBytes, err := os.ReadFile(filepath.Join("/proc", ent.Name(), "comm"))
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(commBytes))
		exePath, _ := os.Readlink(filepath.Join("/proc", ent.Name(), "exe"))
		if !isMagpieProcessName(comm) && !isMagpieProcessName(filepath.Base(exePath)) {
			continue
		}
		fdEntries, err := os.ReadDir(filepath.Join("/proc", ent.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fdEntries {
			link, err := os.Readlink(filepath.Join("/proc", ent.Name(), "fd", fd.Name()))
			if err != nil {
				continue
			}
			if strings.HasPrefix(link, "socket:[") && strings.HasSuffix(link, "]") {
				inode := link[len("socket:[") : len(link)-1]
				inodeOwner[inode] = procInfo{pid: pid, exePath: exePath}
			}
		}
	}
	if len(inodeOwner) == 0 {
		return nil
	}

	seen := make(map[string]bool)
	var out []magpieProcessListener
	parseProcNet := func(path string, isV6 bool) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		sc := bufio.NewScanner(bytes.NewReader(raw))
		first := true
		for sc.Scan() {
			if first {
				first = false
				continue
			}
			fields := strings.Fields(sc.Text())
			if len(fields) < 10 || fields[3] != "0A" { // 0A == TCP_LISTEN
				continue
			}
			owner, ok := inodeOwner[fields[9]]
			if !ok {
				continue
			}
			ipHex, portHex, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			port64, err := strconv.ParseInt(portHex, 16, 32)
			if err != nil || port64 <= 0 || port64 > 65535 {
				continue
			}
			ip := parseLinuxProcNetIP(ipHex, isV6)
			ep := normalizeProcessListenerEndpoint(ip, int(port64))
			if ep == "" || seen[ep] {
				continue
			}
			seen[ep] = true
			out = append(out, magpieProcessListener{
				Endpoint: ep,
				PID:      owner.pid,
				ExePath:  owner.exePath,
			})
		}
	}
	parseProcNet("/proc/net/tcp", false)
	parseProcNet("/proc/net/tcp6", true)
	sort.Slice(out, func(i, j int) bool { return out[i].Endpoint < out[j].Endpoint })
	return out
}

func parseLinuxProcNetIP(hexStr string, isV6 bool) net.IP {
	raw, err := hex.DecodeString(hexStr)
	if err != nil {
		return nil
	}
	if !isV6 && len(raw) == 4 {
		// /proc/net/tcp stores IPv4 in host byte order (little-endian on x86/arm64).
		return net.IPv4(raw[3], raw[2], raw[1], raw[0])
	}
	if isV6 && len(raw) == 16 {
		// /proc/net/tcp6 stores 4 little-endian 32-bit words.
		ip := make(net.IP, 16)
		for w := 0; w < 4; w++ {
			base := w * 4
			ip[base+0] = raw[base+3]
			ip[base+1] = raw[base+2]
			ip[base+2] = raw[base+1]
			ip[base+3] = raw[base+0]
		}
		return ip
	}
	return nil
}

func discoverMagpieProcessListenersLsof() []magpieProcessListener {
	lsofPath, err := exec.LookPath("lsof")
	if err != nil || lsofPath == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1000*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, lsofPath, "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn")
	outBytes, err := cmd.Output()
	if err != nil || len(outBytes) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []magpieProcessListener
	var curPID int
	var curIsMagpie bool

	sc := bufio.NewScanner(bytes.NewReader(outBytes))
	for sc.Scan() {
		line := sc.Text()
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curPID, _ = strconv.Atoi(strings.TrimSpace(line[1:]))
			curIsMagpie = false
		case 'c':
			curIsMagpie = isMagpieProcessName(strings.TrimSpace(line[1:]))
		case 'n':
			if !curIsMagpie || curPID <= 0 {
				continue
			}
			addr := strings.TrimSpace(line[1:])
			// Format: "127.0.0.1:3425", "[::1]:3425", "*:3425"
			host, portStr, err := net.SplitHostPort(addr)
			if err != nil {
				continue
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || port <= 0 || port > 65535 {
				continue
			}
			var ip net.IP
			if host == "*" || host == "" {
				ip = net.IPv4zero
			} else {
				ip = net.ParseIP(strings.Trim(host, "[]"))
			}
			ep := normalizeProcessListenerEndpoint(ip, port)
			if ep == "" || seen[ep] {
				continue
			}
			seen[ep] = true
			out = append(out, magpieProcessListener{
				Endpoint: ep,
				PID:      curPID,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Endpoint < out[j].Endpoint })
	return out
}
