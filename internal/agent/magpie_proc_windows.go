//go:build windows

package agent

import (
	"encoding/binary"
	"net"
	"os/exec"
	"sort"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	tcpTableOwnerPIDListener = 3 // TCP_TABLE_OWNER_PID_LISTENER
	winAFInet                = 2
	winAFInet6               = 23
	winErrInsufficientBuffer = 122
	winCreateNoWindow        = 0x08000000
)

var (
	modIPHlpAPI             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIPHlpAPI.NewProc("GetExtendedTcpTable")
)

func hideConsoleWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow,
	}
}

// discoverMagpieProcessListenersOS inspects live local TCP listening sockets owned by
// magpie* processes using pure-Go Win32 syscalls (CreateToolhelp32Snapshot +
// GetExtendedTcpTable for IPv4 & IPv6). Zero child processes, zero console flashes, <5ms.
func discoverMagpieProcessListenersOS() []magpieProcessListener {
	magpiePIDs := findMagpiePIDsWindows()
	if len(magpiePIDs) == 0 {
		return nil
	}

	seen := make(map[string]bool)
	var out []magpieProcessListener
	add := func(ip net.IP, port int, pid uint32) {
		ep := normalizeProcessListenerEndpoint(ip, port)
		if ep == "" || seen[ep] {
			return
		}
		seen[ep] = true
		out = append(out, magpieProcessListener{
			Endpoint: ep,
			PID:      int(pid),
			ExePath:  magpiePIDs[pid],
		})
	}

	// Query IPv4 LISTEN sockets (MIB_TCPTABLE_OWNER_PID: 4-byte count + N * 24-byte rows).
	if buf := queryExtendedTCPTable(winAFInet); len(buf) >= 4 {
		count := int(binary.LittleEndian.Uint32(buf[:4]))
		const rowSize = 24
		for i := 0; i < count; i++ {
			off := 4 + i*rowSize
			if off+rowSize > len(buf) {
				break
			}
			pid := binary.LittleEndian.Uint32(buf[off+20 : off+24])
			if _, ok := magpiePIDs[pid]; !ok {
				continue
			}
			localIP := net.IPv4(buf[off+4], buf[off+5], buf[off+6], buf[off+7])
			port := int(binary.BigEndian.Uint16(buf[off+8 : off+10]))
			add(localIP, port, pid)
		}
	}

	// Query IPv6 LISTEN sockets (MIB_TCP6TABLE_OWNER_PID: 4-byte count + N * 56-byte rows).
	if buf := queryExtendedTCPTable(winAFInet6); len(buf) >= 4 {
		count := int(binary.LittleEndian.Uint32(buf[:4]))
		const rowSize = 56
		for i := 0; i < count; i++ {
			off := 4 + i*rowSize
			if off+rowSize > len(buf) {
				break
			}
			pid := binary.LittleEndian.Uint32(buf[off+52 : off+56])
			if _, ok := magpiePIDs[pid]; !ok {
				continue
			}
			localIP := make(net.IP, net.IPv6len)
			copy(localIP, buf[off:off+16])
			port := int(binary.BigEndian.Uint16(buf[off+20 : off+22]))
			add(localIP, port, pid)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Endpoint != out[j].Endpoint {
			return out[i].Endpoint < out[j].Endpoint
		}
		return out[i].PID < out[j].PID
	})
	return out
}

func findMagpiePIDsWindows() map[uint32]string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil || snap == windows.InvalidHandle {
		return nil
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}

	out := make(map[uint32]string)
	for {
		exeName := windows.UTF16ToString(entry.ExeFile[:])
		if isMagpieProcessName(exeName) {
			out[entry.ProcessID] = queryProcessExePathWindows(entry.ProcessID)
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return out
}

func queryProcessExePathWindows(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil || h == 0 {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func queryExtendedTCPTable(af uint32) []byte {
	var size uint32
	r1, _, _ := procGetExtendedTcpTable.Call(
		0,
		uintptr(unsafe.Pointer(&size)),
		0,
		uintptr(af),
		uintptr(tcpTableOwnerPIDListener),
		0,
	)
	if r1 != winErrInsufficientBuffer || size == 0 {
		return nil
	}
	for attempt := 0; attempt < 3; attempt++ {
		allocSize := size + 1024
		buf := make([]byte, allocSize)
		curSize := allocSize
		r1, _, _ = procGetExtendedTcpTable.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&curSize)),
			0,
			uintptr(af),
			uintptr(tcpTableOwnerPIDListener),
			0,
		)
		if r1 == 0 {
			if curSize > uint32(len(buf)) {
				curSize = uint32(len(buf))
			}
			return buf[:curSize]
		}
		if r1 != winErrInsufficientBuffer || curSize == 0 {
			return nil
		}
		size = curSize
	}
	return nil
}
