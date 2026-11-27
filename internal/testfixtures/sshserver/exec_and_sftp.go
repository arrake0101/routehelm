package sshserver

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

func (s *Server) handleExec(rt *profileRuntime, cmd string, ch gossh.Channel) uint32 {
	trimmed := strings.TrimSpace(cmd)

	// 1. HostFacts read-only probe script
	if strings.Contains(trimmed, "uname -srm") && strings.Contains(trimmed, "tcp_congestion_control") {
		rt.recordAudit("exec:hostfacts", "read-only hostfacts", false)
		p := rt.profile
		_, _ = fmt.Fprintf(ch, "UNAME=Linux %s %s\n", p.Kernel, p.Arch)
		_, _ = fmt.Fprintf(ch, "OS=%s\n", p.OS)
		_, _ = fmt.Fprintf(ch, "VIRT=%s\n", p.Virt)
		_, _ = fmt.Fprintf(ch, "PRIV=%s\n", p.PrivilegeCmd)
		_, _ = fmt.Fprintf(ch, "CPU=%d\n", p.CPUCores)
		_, _ = fmt.Fprintf(ch, "CPU_PCT=%.1f\n", p.CPUUsagePct)
		_, _ = fmt.Fprintf(ch, "MEM=%d/%d\n", p.RAMUsedMB, p.RAMTotalMB)
		_, _ = fmt.Fprintf(ch, "DISK=%.0f/%.0f\n", p.DiskUsedGB*1024*1024, p.DiskTotalGB*1024*1024)
		_, _ = fmt.Fprintf(ch, "CC=%s\n", p.BBRCongestion)
		_, _ = fmt.Fprintf(ch, "QDISC=%s\n", p.BBRQdisc)
		_, _ = fmt.Fprintf(ch, "IP=%s\n", p.PublicIP)
		_, _ = fmt.Fprintf(ch, "NETDEV=%.2f\n", p.UsedBwGB)
		_, _ = fmt.Fprintf(ch, "MONTHLY_BW_GB=%.2f\n", p.MonthlyBwGB)
		if p.NATPortRange != "" {
			_, _ = fmt.Fprintf(ch, "NAT=%s\n", p.NATPortRange)
		}
		return 0
	}

	// 2. Unlock matrix read-only probe script
	if strings.Contains(trimmed, "UNLOCK|") {
		rt.recordAudit("exec:unlock_probe", "read-only unlock probe", false)
		for _, svc := range []string{"ChatGPT", "Claude", "Gemini", "Netflix", "YouTube", "Disney+"} {
			val := rt.profile.Unlock[svc]
			if val == "" {
				val = "Unknown"
			}
			_, _ = fmt.Fprintf(ch, "UNLOCK|%s|%s\n", svc, val)
		}
		return 0
	}

	// 3. Scamalytics read-only fraud probe
	if strings.Contains(trimmed, "scamalytics.com") || strings.Contains(trimmed, "Fraud") {
		rt.recordAudit("exec:fraud_probe", "read-only scamalytics probe", false)
		_, _ = fmt.Fprintf(ch, `{"score":%d}`+"\n", rt.profile.FraudScore)
		return 0
	}

	// 4. sing-box check -c <path>
	if strings.Contains(trimmed, "sing-box check") {
		rt.recordAudit("exec:singbox_check", trimmed, false)
		idx := strings.Index(trimmed, "-c ")
		if idx >= 0 {
			p := strings.Fields(trimmed[idx+3:])[0]
			diskPath, _, err := resolveJailedPath(rt.fsRoot, p)
			if err != nil {
				_, _ = fmt.Fprintf(ch.Stderr(), "invalid path: %v\n", err)
				return 1
			}
			raw, rerr := os.ReadFile(diskPath)
			if rerr != nil {
				_, _ = fmt.Fprintf(ch.Stderr(), "read error: %v\n", rerr)
				return 1
			}
			var js any
			if jerr := json.Unmarshal(raw, &js); jerr != nil {
				_, _ = fmt.Fprintf(ch.Stderr(), "FATAL[0000] decode config: %v\n", jerr)
				return 1
			}
		}
		_, _ = io.WriteString(ch, "sing-box check passed\n")
		return 0
	}

	// 5. systemctl / rc-service actions
	if strings.Contains(trimmed, "systemctl") || strings.Contains(trimmed, "rc-service") {
		mut := strings.Contains(trimmed, "restart") || strings.Contains(trimmed, "start") || strings.Contains(trimmed, "stop")
		rt.recordAudit("exec:service", trimmed, mut)
		if rt.serviceFault.Load() && mut {
			_, _ = io.WriteString(ch.Stderr(), "Job for sing-box.service failed\n")
			return 1
		}
		_, _ = io.WriteString(ch, "active\n")
		return 0
	}

	// 6. BBR sysctl patch check for LXC
	if strings.Contains(trimmed, "tcp_congestion_control") && (strings.Contains(trimmed, "sysctl -w") || strings.Contains(trimmed, ">") || strings.Contains(trimmed, "tee")) {
		rt.recordAudit("exec:bbr_patch", trimmed, true)
		if !rt.profile.BBRWritable {
			_, _ = io.WriteString(ch.Stderr(), "Permission denied: /proc/sys/net/ipv4/tcp_congestion_control\n")
			return 1
		}
		_, _ = io.WriteString(ch, "net.ipv4.tcp_congestion_control = bbr\n")
		return 0
	}

	// 7. Generic read-only vs mutating classification
	mutating := isMutatingCommand(trimmed)
	rt.recordAudit("exec:cmd", trimmed, mutating)
	_, _ = fmt.Fprintf(ch, "ok: %s\n", trimmed)
	return 0
}

func isMutatingCommand(cmd string) bool {
	low := strings.ToLower(cmd)
	for _, kw := range []string{"tee ", "rm ", "mv ", "cp ", "mkdir ", "chmod ", "chown ", "apt ", "apk ", "yum ", "install", ">", "sysctl -w"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func serveJailedSFTP(rt *profileRuntime, ch gossh.Channel) {
	h := &jailedHandler{rt: rt}
	srv := sftp.NewRequestServer(ch, sftp.Handlers{
		FileGet:  h,
		FilePut:  h,
		FileCmd:  h,
		FileList: h,
	})
	_ = srv.Serve()
	_ = srv.Close()
}

type jailedHandler struct {
	rt *profileRuntime
}

func resolveJailedPath(fsRoot, posixPath string) (string, string, error) {
	if strings.Contains(posixPath, "\\") || strings.ContainsRune(posixPath, 0) {
		return "", "", sftp.ErrSSHFxPermissionDenied
	}
	clean := path.Clean("/" + strings.TrimPrefix(posixPath, "/"))
	for _, seg := range strings.Split(posixPath, "/") {
		if seg == ".." {
			return "", "", sftp.ErrSSHFxPermissionDenied
		}
	}
	rel := strings.TrimPrefix(clean, "/")
	disk := filepath.Join(fsRoot, filepath.FromSlash(rel))
	absRoot, _ := filepath.Abs(fsRoot)
	absDisk, _ := filepath.Abs(disk)
	if absDisk != absRoot && !strings.HasPrefix(absDisk, absRoot+string(filepath.Separator)) {
		return "", "", sftp.ErrSSHFxPermissionDenied
	}
	return disk, clean, nil
}

func isReadOnlyPath(clean string) bool {
	return clean == "/readonly" || strings.HasPrefix(clean, "/readonly/")
}

func (h *jailedHandler) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	disk, clean, err := resolveJailedPath(h.rt.fsRoot, r.Filepath)
	if err != nil {
		return nil, err
	}
	h.rt.recordAudit("sftp:read", clean, false)
	f, err := os.Open(disk)
	if err != nil {
		return nil, mapOSErr(err)
	}
	return f, nil
}

func (h *jailedHandler) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	disk, clean, err := resolveJailedPath(h.rt.fsRoot, r.Filepath)
	if err != nil {
		return nil, err
	}
	if isReadOnlyPath(clean) {
		h.rt.recordAudit("sftp:write_denied", clean, false)
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	h.rt.recordAudit("sftp:write", clean, true)
	if err := os.MkdirAll(filepath.Dir(disk), 0o755); err != nil {
		return nil, mapOSErr(err)
	}
	f, err := os.OpenFile(disk, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, mapOSErr(err)
	}
	return f, nil
}

func (h *jailedHandler) Filecmd(r *sftp.Request) error {
	disk, clean, err := resolveJailedPath(h.rt.fsRoot, r.Filepath)
	if err != nil {
		return err
	}
	switch r.Method {
	case "Setstat":
		return nil
	case "Rename":
		targetDisk, targetClean, err := resolveJailedPath(h.rt.fsRoot, r.Target)
		if err != nil {
			return err
		}
		if isReadOnlyPath(clean) || isReadOnlyPath(targetClean) {
			return sftp.ErrSSHFxPermissionDenied
		}
		h.rt.recordAudit("sftp:rename", clean+" -> "+targetClean, true)
		return mapOSErr(os.Rename(disk, targetDisk))
	case "Remove", "Rmdir":
		if isReadOnlyPath(clean) {
			return sftp.ErrSSHFxPermissionDenied
		}
		h.rt.recordAudit("sftp:remove", clean, true)
		return mapOSErr(os.Remove(disk))
	case "Mkdir":
		if isReadOnlyPath(clean) {
			return sftp.ErrSSHFxPermissionDenied
		}
		h.rt.recordAudit("sftp:mkdir", clean, true)
		return mapOSErr(os.MkdirAll(disk, 0o755))
	default:
		return sftp.ErrSSHFxOpUnsupported
	}
}

func (h *jailedHandler) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	disk, clean, err := resolveJailedPath(h.rt.fsRoot, r.Filepath)
	if err != nil {
		return nil, err
	}
	switch r.Method {
	case "List":
		h.rt.recordAudit("sftp:list", clean, false)
		entries, err := os.ReadDir(disk)
		if err != nil {
			return nil, mapOSErr(err)
		}
		infos := make([]os.FileInfo, 0, len(entries))
		for _, e := range entries {
			if info, ierr := e.Info(); ierr == nil {
				infos = append(infos, info)
			}
		}
		return listerAt(infos), nil
	case "Stat":
		h.rt.recordAudit("sftp:stat", clean, false)
		info, err := os.Stat(disk)
		if err != nil {
			return nil, mapOSErr(err)
		}
		return listerAt([]os.FileInfo{info}), nil
	default:
		return nil, sftp.ErrSSHFxOpUnsupported
	}
}

type listerAt []os.FileInfo

func (l listerAt) ListAt(ls []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(ls, l[offset:])
	if offset+int64(n) >= int64(len(l)) {
		return n, io.EOF
	}
	return n, nil
}

func mapOSErr(err error) error {
	if err == nil {
		return nil
	}
	if os.IsPermission(err) {
		return sftp.ErrSSHFxPermissionDenied
	}
	if os.IsNotExist(err) {
		return sftp.ErrSSHFxNoSuchFile
	}
	return sftp.ErrSSHFxFailure
}
