package sshserver

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

var (
	reTarExtract       = regexp.MustCompile(`tar -xzf '([^']+)' -C '([^']+)'`)
	reEnvSource        = regexp.MustCompile(`\. '([^']+\.env)'`)
	reSingleQuot       = regexp.MustCompile(`'([^']+)'`)
	reFlowWorkDir      = regexp.MustCompile(`cd '(/tmp/rh-run-[^']+)'`)
	reFlowOutputFile   = regexp.MustCompile(`export RH_OUTPUT_FILE='([^']+)'`)
	reFlowSecretsFile  = regexp.MustCompile(`export RH_SECRETS_FILE='([^']+)'`)
	reFlowEntryScript  = regexp.MustCompile(`sh '\./([^']+)'`)
	reFlowHostID       = regexp.MustCompile(`export RH_HOST_ID='([^']*)'`)
)

func (s *Server) handleExec(rt *profileRuntime, cmd string, ch gossh.Channel, cancelCh <-chan struct{}) uint32 {
	trimmed := strings.TrimSpace(cmd)
	low := strings.ToLower(trimmed)

	// 0a. Wave 19 multi-chunk live streaming proof command
	if strings.Contains(trimmed, "RH_STREAM_TEST") {
		rt.recordAudit("exec:stream_test", trimmed, false)
		_, _ = io.WriteString(ch, "stream-chunk-1-before-exit\n")
		select {
		case <-time.After(150 * time.Millisecond):
		case <-cancelCh:
			return 137
		}
		_, _ = io.WriteString(ch, "stream-chunk-2-secret=sk-test-secret-TOKEN12345\n")
		_, _ = io.WriteString(ch.Stderr(), "stream-stderr-line-3\n")
		return 0
	}

	// 0a-flow. Wave 29 Flow v2 remote step simulation (supports single-file + multi-file bundles, $RH_OUTPUT_FILE & $RH_SECRETS_FILE)
	if wm := reFlowWorkDir.FindStringSubmatch(trimmed); len(wm) == 2 && strings.Contains(trimmed, "RH_OUTPUT_FILE=") {
		rt.recordAudit("exec:flow_v2", trimmed, true)
		workRemote := wm[1]
		workDisk, _, errW := resolveJailedPath(rt.fsRoot, workRemote)
		if errW != nil {
			_, _ = io.WriteString(ch.Stderr(), "invalid flow workdir\n")
			return 1
		}
		_ = os.MkdirAll(workDisk, 0o700)
		if tm := reTarExtract.FindStringSubmatch(trimmed); len(tm) == 3 {
			if tarDisk, _, e1 := resolveJailedPath(rt.fsRoot, tm[1]); e1 == nil {
				_ = extractTarGzJailed(tarDisk, workDisk)
				_ = os.Remove(tarDisk)
			}
		}
		hostID := rt.profile.HostID
		if hm := reFlowHostID.FindStringSubmatch(trimmed); len(hm) == 2 && hm[1] != "" {
			hostID = hm[1]
		}
		var scriptBody string
		if em := reFlowEntryScript.FindStringSubmatch(trimmed); len(em) == 2 {
			if raw, rerr := os.ReadFile(filepath.Join(workDisk, filepath.FromSlash(em[1]))); rerr == nil {
				scriptBody = string(raw)
			}
		}
		// If the test script declares `# RH_MOCK_SECRET_PARTS <key> <partA> <partB>`, assemble & write to jailed $RH_SECRETS_FILE!
		secretLines := []string{}
		emittedSecrets := []string{}
		for _, line := range strings.Split(strings.ReplaceAll(scriptBody, "\r\n", "\n"), "\n") {
			l := strings.TrimSpace(line)
			if strings.HasPrefix(l, "# RH_MOCK_SECRET_PARTS ") {
				fields := strings.Fields(strings.TrimPrefix(l, "# RH_MOCK_SECRET_PARTS "))
				if len(fields) >= 3 {
					val := strings.Join(fields[1:], "")
					secretLines = append(secretLines, fields[0]+"="+val)
					emittedSecrets = append(emittedSecrets, val)
				}
			}
		}
		if len(secretLines) > 0 {
			if sm := reFlowSecretsFile.FindStringSubmatch(trimmed); len(sm) == 2 {
				if secDisk, _, es := resolveJailedPath(rt.fsRoot, sm[1]); es == nil {
					_ = os.WriteFile(secDisk, []byte(strings.Join(secretLines, "\n")+"\n"), 0o600)
				}
			}
		}
		summary := "flow step ok on " + hostID
		if len(emittedSecrets) > 0 {
			// Intentionally echo secret in stdout & summary so Flow v2 ScrubPlainValues is strictly proven!
			_, _ = fmt.Fprintf(ch, "flow-stdout secret=%s host=%s\n", emittedSecrets[0], hostID)
			summary = "sealed " + emittedSecrets[0] + " on " + hostID
		} else {
			_, _ = fmt.Fprintf(ch, "flow-ok host=%s\n", hostID)
		}
		if om := reFlowOutputFile.FindStringSubmatch(trimmed); len(om) == 2 {
			if outDisk, _, eo := resolveJailedPath(rt.fsRoot, om[1]); eo == nil {
				outBytes, _ := json.Marshal(map[string]any{
					"summary": summary,
					"data":    map[string]any{"host": hostID, "ok": true},
				})
				_ = os.WriteFile(outDisk, outBytes, 0o600)
			}
		}
		return 0
	}

	// 0b. Wave 19 real SFTP bundle extraction + remote execution simulation
	if m := reTarExtract.FindStringSubmatch(trimmed); len(m) == 3 {
		rt.recordAudit("exec:bundle", trimmed, true)
		tarRemote := m[1]
		dirRemote := m[2]
		tarDisk, _, err1 := resolveJailedPath(rt.fsRoot, tarRemote)
		dirDisk, _, err2 := resolveJailedPath(rt.fsRoot, dirRemote)
		if err1 != nil || err2 != nil {
			_, _ = io.WriteString(ch.Stderr(), "invalid bundle path\n")
			return 1
		}
		if err := extractTarGzJailed(tarDisk, dirDisk); err != nil {
			_, _ = fmt.Fprintf(ch.Stderr(), "tar extract failed: %v\n", err)
			return 1
		}
		_ = os.Remove(tarDisk)

		envMap := map[string]string{}
		if em := reEnvSource.FindStringSubmatch(trimmed); len(em) == 2 {
			if envDisk, _, eerr := resolveJailedPath(rt.fsRoot, em[1]); eerr == nil {
				if rawEnv, rerr := os.ReadFile(envDisk); rerr == nil {
					for _, line := range strings.Split(string(rawEnv), "\n") {
						line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
						if eq := strings.IndexByte(line, '='); eq > 0 {
							k := line[:eq]
							v := strings.Trim(line[eq+1:], "'")
							envMap[k] = v
						}
					}
				}
				_ = os.Remove(envDisk)
			}
		}

		// Verify extracted files exist and emit live streaming progress + write generated/client.json for file_read proof
		var extractedFiles []string
		var sawLF bool
		_ = filepath.WalkDir(dirDisk, func(p string, d os.DirEntry, werr error) error {
			if werr != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(dirDisk, p)
			extractedFiles = append(extractedFiles, filepath.ToSlash(rel))
			if strings.HasSuffix(rel, ".sh") {
				if b, rerr := os.ReadFile(p); rerr == nil && !strings.Contains(string(b), "\r\n") {
					sawLF = true
				}
			}
			return nil
		})
		_, _ = fmt.Fprintf(ch, "bundle-step-1 extracted=%d lf=%v\n", len(extractedFiles), sawLF)

		genDir := filepath.Join(dirDisk, "generated")
		_ = os.MkdirAll(genDir, 0o755)
		clientObj := map[string]any{
			"version":            "1.14.3",
			"recommendedPrimary": "vless",
			"vlessPort":          envMap["VLESS_PORT"],
			"anytlsPort":         envMap["ANYTLS_PORT"],
			"realityServer":      envMap["REALITY_SERVER"],
			"private_key":        "SUPER_SECRET_REALITY_PRIVKEY_999",
			"pem":                "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQ==\n-----END PRIVATE KEY-----",
			"secretEcho":         envMap["API_SECRET"],
			"files":              extractedFiles,
		}
		clientBytes, _ := json.MarshalIndent(clientObj, "", "  ")
		_ = os.WriteFile(filepath.Join(genDir, "client.json"), clientBytes, 0o600)

		outJSON, _ := json.Marshal(map[string]any{
			"ok":         true,
			"files":      extractedFiles,
			"lfVerified": sawLF,
			"vlessPort":  envMap["VLESS_PORT"],
		})
		_, _ = fmt.Fprintf(ch, "%s\n", string(outJSON))
		return 0
	}

	// 0c. Wave 19 remote cleanup `rm -rf '/tmp/rh-...'` & Wave 20 remote subscription revoke/rotate `rm -rf '/srv/...'`
	if strings.HasPrefix(trimmed, "rm -rf ") && (strings.Contains(trimmed, "/tmp/rh-") || strings.Contains(trimmed, "/srv/") || strings.Contains(trimmed, "/var/www/") || strings.Contains(trimmed, "/opt/")) {
		rt.recordAudit("exec:cleanup", trimmed, true)
		for _, sub := range reSingleQuot.FindAllStringSubmatch(trimmed, -1) {
			if len(sub) == 2 && (strings.HasPrefix(sub[1], "/tmp/rh-") || strings.HasPrefix(sub[1], "/srv/") || strings.HasPrefix(sub[1], "/var/www/") || strings.HasPrefix(sub[1], "/opt/")) {
				if disk, _, err := resolveJailedPath(rt.fsRoot, sub[1]); err == nil {
					_ = os.RemoveAll(disk)
				}
			}
		}
		return 0
	}

	// 0d. Wave 20 remote publish directory preparation (`mkdir -p '<dir>' && chmod 755 ...`)
	if strings.HasPrefix(trimmed, "mkdir -p ") && strings.Contains(trimmed, "chmod 755") {
		rt.recordAudit("exec:publish_mkdir", trimmed, true)
		quoted := reSingleQuot.FindAllStringSubmatch(trimmed, -1)
		if len(quoted) > 0 {
			if disk, _, err := resolveJailedPath(rt.fsRoot, quoted[0][1]); err == nil {
				if merr := os.MkdirAll(disk, 0o755); merr != nil {
					_, _ = fmt.Fprintf(ch.Stderr(), "mkdir failed: %v\n", merr)
					return 1
				}
			}
		}
		return 0
	}

	// 0e. Wave 20 atomic subscription swap (`chmod 0644 '<tmp>' && ([ -f '<final>' ] && cp -f '<final>' '<bak>' || true) && mv -f '<tmp>' '<final>'`)
	if strings.HasPrefix(trimmed, "chmod 0644 ") && strings.Contains(trimmed, "mv -f ") {
		rt.recordAudit("exec:publish_swap", trimmed, true)
		quoted := reSingleQuot.FindAllStringSubmatch(trimmed, -1)
		if len(quoted) >= 6 {
			tmpRemote := quoted[0][1]
			finalRemote := quoted[1][1]
			bakRemote := quoted[3][1]
			tmpDisk, _, err1 := resolveJailedPath(rt.fsRoot, tmpRemote)
			finalDisk, _, err2 := resolveJailedPath(rt.fsRoot, finalRemote)
			bakDisk, _, err3 := resolveJailedPath(rt.fsRoot, bakRemote)
			if err1 != nil || err2 != nil || err3 != nil {
				_, _ = io.WriteString(ch.Stderr(), "invalid publish swap path\n")
				return 1
			}
			if prevBytes, rerr := os.ReadFile(finalDisk); rerr == nil {
				_ = os.WriteFile(bakDisk, prevBytes, 0o644)
			}
			if rerr := os.Rename(tmpDisk, finalDisk); rerr != nil {
				_ = os.Remove(finalDisk)
				if rerr2 := os.Rename(tmpDisk, finalDisk); rerr2 != nil {
					_, _ = fmt.Fprintf(ch.Stderr(), "mv failed: %v\n", rerr2)
					return 1
				}
			}
			return 0
		}
		_, _ = io.WriteString(ch.Stderr(), "malformed publish swap command\n")
		return 1
	}

	// 0f. Wave 20 Caddy/Nginx publish host probe & reload
	if strings.Contains(trimmed, "CADDY=$C NGINX=$N") {
		rt.recordAudit("exec:publish_probe", trimmed, false)
		if strings.Contains(strings.ToLower(rt.profile.HostID), "bare") {
			_, _ = io.WriteString(ch, "CADDY=0 NGINX=0\n")
		} else {
			_, _ = io.WriteString(ch, "CADDY=1 NGINX=0\n")
		}
		return 0
	}
	if strings.Contains(trimmed, "systemctl reload caddy") || strings.Contains(trimmed, "rc-service caddy") {
		rt.recordAudit("exec:caddy_reload", trimmed, true)
		return 0
	}

	// 0g. Wave 21 Fallback Probe Hub setup & CFSM probe installer
	if strings.Contains(trimmed, "/etc/routehelm-probe-hub") || strings.Contains(trimmed, "routehelm-probe-hub.service") {
		rt.recordAudit("exec:probe_hub_setup", trimmed, true)
		for _, rel := range []string{"/etc/routehelm-probe-hub", "/var/lib/routehelm-probe-hub"} {
			if disk, _, err := resolveJailedPath(rt.fsRoot, rel); err == nil {
				_ = os.MkdirAll(disk, 0o755)
			}
		}
		return 0
	}
	if strings.Contains(trimmed, "CFSM_INSTALLED=ok") {
		rt.recordAudit("exec:cfsm_install", "cfsm-agent install", true)
		_, _ = io.WriteString(ch, "active\nCFSM_INSTALLED=ok\n")
		return 0
	}

	// 0h. Wave 24 real sing-box dual-stack install script & service health check probe
	if strings.Contains(trimmed, "SB_VERSION=") && strings.Contains(trimmed, "/etc/sing-box/config.json") {
		rt.recordAudit("exec:singbox_deploy", "sing-box dual-stack deploy", true)
		anyPort := 10443
		vlessPort := 11443
		sni := "www.apple.com"
		ver := "1.14.3"
		for _, line := range strings.Split(trimmed, "\n") {
			lt := strings.TrimSpace(line)
			if strings.HasPrefix(lt, "ANYTLS_PORT=") {
				if v, err := strconv.Atoi(strings.Trim(strings.TrimPrefix(lt, "ANYTLS_PORT="), "'\"")); err == nil && v > 0 {
					anyPort = v
				}
			} else if strings.HasPrefix(lt, "VLESS_PORT=") {
				if v, err := strconv.Atoi(strings.Trim(strings.TrimPrefix(lt, "VLESS_PORT="), "'\"")); err == nil && v > 0 {
					vlessPort = v
				}
			} else if strings.HasPrefix(lt, "REALITY_SERVER=") {
				if v := strings.Trim(strings.TrimPrefix(lt, "REALITY_SERVER="), "'\""); v != "" && !strings.Contains(v, "$") {
					sni = v
				}
			} else if strings.HasPrefix(lt, "SB_VERSION=") {
				if v := strings.Trim(strings.TrimPrefix(lt, "SB_VERSION="), "'\""); v != "" && !strings.Contains(v, "$") {
					ver = v
				}
			}
		}
		if cfgDisk, _, err := resolveJailedPath(rt.fsRoot, "/etc/sing-box/config.json"); err == nil {
			_ = os.MkdirAll(filepath.Dir(cfgDisk), 0o755)
			_ = os.WriteFile(cfgDisk, []byte(`{"inbounds":[{"type":"anytls"},{"type":"vless"}]}`), 0o600)
		}
		_, _ = fmt.Fprintf(ch, `{"version":%q,"serviceManager":"systemd","realityServer":%q,"realityPublicKey":"mockPubKey1234567890","shortId":"a1b2c3d4","anytlsPort":%d,"vlessPort":%d,"configVerified":true,"serviceActive":true,"portsListening":true}`+"\n", ver, sni, anyPort, vlessPort)
		return 0
	}
	if strings.Contains(trimmed, `"healthy":true`) && strings.Contains(trimmed, "systemctl is-active") {
		rt.recordAudit("exec:service_health", trimmed, false)
		if rt.serviceFault.Load() {
			_, _ = io.WriteString(ch, `{"healthy":false,"service":"sing-box"}`+"\n")
		} else {
			_, _ = io.WriteString(ch, `{"healthy":true,"service":"sing-box"}`+"\n")
		}
		return 0
	}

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

	// 4. journalctl / syslog tail read-only probe
	if strings.Contains(low, "journalctl") || strings.Contains(low, "/var/log/syslog") || strings.Contains(low, "/var/log/messages") {
		rt.recordAudit("exec:journalctl", trimmed, false)
		if rt.journalErrors.Load() {
			_, _ = io.WriteString(ch, "ERROR[0194] inbound/vless: TLS handshake timeout from 198.51.100.7\n")
			_, _ = io.WriteString(ch, "ERROR[0195] outbound/direct: TLS handshake timeout token=sk-test-secret-TOKEN12345\n")
			_, _ = io.WriteString(ch, "ERROR[0196] probe/komari: TLS handshake timeout KomariToken=km_live_998877\n")
		} else {
			_, _ = io.WriteString(ch, "INFO[0001] sing-box started cleanly\n")
		}
		return 0
	}

	// 5. 3-net return route probe
	if strings.Contains(trimmed, "ROUTE|") || strings.Contains(low, "traceroute") || strings.Contains(low, "nexttrace") || strings.Contains(low, "mtr ") {
		rt.recordAudit("exec:return_route", trimmed, false)
		if rt.returnRouteFault.Load() {
			_, _ = io.WriteString(ch.Stderr(), "traceroute/mtr not found\n")
			return 127
		}
		_, _ = io.WriteString(ch, "ROUTE|CT|AS4809|CN2-GIA|38ms\n")
		_, _ = io.WriteString(ch, "ROUTE|CU|AS4837|CU169|46ms\n")
		_, _ = io.WriteString(ch, "ROUTE|CM|AS9808|CMI|52ms\n")
		return 0
	}

	// 6. Quota-capped speedtest stream probe (must precede step 7 command -v check)
	if strings.Contains(trimmed, "SPEEDTEST_BYTES=") || strings.Contains(low, "/speedtest/stream") {
		rt.recordAudit("exec:speedtest", trimmed, false)
		if code := rt.speedtestFaultExit.Load(); code != 0 {
			msg, _ := rt.speedtestFaultMsg.Load().(string)
			if strings.TrimSpace(msg) == "" {
				msg = "speedtest transfer failed"
			}
			_, _ = fmt.Fprintf(ch.Stderr(), "%s\n", msg)
			return uint32(code)
		}
		if rt.speedtestMalformed.Load() {
			_, _ = io.WriteString(ch, "unexpected garbage output\n")
			return 0
		}
		capBytes := int64(10 * 1024 * 1024)
		if idx := strings.Index(trimmed, "CAP="); idx >= 0 {
			rest := trimmed[idx+4:]
			end := 0
			for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
				end++
			}
			if end > 0 {
				if parsed, perr := strconv.ParseInt(rest[:end], 10, 64); perr == nil && parsed > 0 {
					capBytes = parsed
				}
			}
		}
		if capBytes > 100*1024*1024 {
			capBytes = 100 * 1024 * 1024
		}
		start := time.Now()
		chunk := make([]byte, 64*1024)
		var transferred int64
		for transferred < capBytes {
			select {
			case <-cancelCh:
				return 137
			default:
			}
			rem := capBytes - transferred
			n := int64(len(chunk))
			if rem < n {
				n = rem
			}
			written, _ := io.Discard.Write(chunk[:n])
			transferred += int64(written)
		}
		pace := 12*time.Millisecond + time.Duration(capBytes/(512*1024))*time.Millisecond
		if pace > 50*time.Millisecond {
			pace = 50 * time.Millisecond
		}
		timer := time.NewTimer(pace)
		select {
		case <-timer.C:
		case <-cancelCh:
			timer.Stop()
			return 137
		}
		elapsedMs := time.Since(start).Milliseconds()
		if elapsedMs < 1 {
			elapsedMs = 1
		}
		_, _ = fmt.Fprintf(ch, "SPEEDTEST_BYTES=%d\nSPEEDTEST_ELAPSED_MS=%d\n", transferred, elapsedMs)
		return 0
	}

	// 7. Alpine / LXC environment capability checks (read-only)
	if strings.Contains(low, "/etc/alpine-release") || strings.Contains(low, "command -v ") {
		rt.recordAudit("exec:command_v", trimmed, false)
		isAlpine := strings.Contains(strings.ToLower(rt.profile.OS), "alpine")
		isAlpineOrLXC := rt.profile.Virt == "lxc" || isAlpine
		if strings.Contains(low, "/etc/alpine-release") || strings.Contains(low, "command -v apk") {
			if isAlpine {
				_, _ = io.WriteString(ch, "/sbin/apk\n")
				return 0
			}
			return 1
		}
		if isAlpineOrLXC {
			if strings.Contains(low, "command -v curl") || strings.Contains(low, "command -v systemctl") || strings.Contains(low, "command -v sudo") {
				return 1
			}
			if strings.Contains(low, "command -v wget") || strings.Contains(low, "command -v rc-service") || strings.Contains(low, "command -v doas") {
				_, _ = io.WriteString(ch, "/usr/bin/ok\n")
				return 0
			}
		}
		_, _ = io.WriteString(ch, "/usr/bin/ok\n")
		return 0
	}
	if strings.Contains(low, "test -w /proc/sys/net/ipv4/tcp_congestion_control") {
		rt.recordAudit("exec:test_bbr_writable", trimmed, false)
		if !rt.profile.BBRWritable {
			return 1
		}
		return 0
	}

	// 8. sing-box check -c <path>
	if strings.Contains(trimmed, "sing-box check") {
		rt.recordAudit("exec:singbox_check", trimmed, false)
		idx := strings.Index(trimmed, "-c ")
		if idx >= 0 {
			fields := strings.Fields(trimmed[idx+3:])
			if len(fields) > 0 {
				p := strings.Trim(fields[0], `"'`)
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
		}
		_, _ = io.WriteString(ch, "sing-box check passed\n")
		return 0
	}

	// 9. E2E physical NIC port/process verification (ss / netstat / pgrep / pidof)
	if trimmed == "ss" || strings.HasPrefix(low, "ss ") || strings.Contains(low, " netstat") || strings.HasPrefix(low, "netstat") || strings.Contains(low, "pgrep") || strings.Contains(low, "pidof") {
		rt.recordAudit("exec:e2e_probe", trimmed, false)
		if rt.failE2EVerify.Load() {
			_, _ = io.WriteString(ch.Stderr(), "E2E verify failed: target process/port not listening\n")
			return 1
		}
		if strings.Contains(low, "pgrep") || strings.Contains(low, "pidof") {
			_, _ = io.WriteString(ch, "4242\n")
			return 0
		}
		listenPort := "443"
		if rt.profile.NATPortRange != "" {
			if dash := strings.IndexByte(rt.profile.NATPortRange, '-'); dash > 0 {
				if base, err := strconv.Atoi(strings.TrimSpace(rt.profile.NATPortRange[:dash])); err == nil && base > 0 {
					listenPort = strconv.Itoa(base + 10)
				}
			}
		}
		_, _ = io.WriteString(ch, "Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port\n")
		_, _ = fmt.Fprintf(ch, "tcp   LISTEN 0      128    0.0.0.0:%s       0.0.0.0:*\n", listenPort)
		_, _ = io.WriteString(ch, "tcp   LISTEN 0      128    0.0.0.0:443        0.0.0.0:*\n")
		return 0
	}

	// 10. systemctl / rc-service actions
	if strings.Contains(low, "systemctl") || strings.Contains(low, "rc-service") {
		mut := strings.Contains(low, "restart") || strings.Contains(low, "start") || strings.Contains(low, "stop") ||
			strings.Contains(low, "reload") || strings.Contains(low, "enable")
		rt.recordAudit("exec:service", trimmed, mut)
		isProbeUnit := strings.Contains(low, "komari-agent") || strings.Contains(low, "cfsm-agent")
		if rt.serviceFault.Load() && !isProbeUnit {
			if mut {
				_, _ = io.WriteString(ch.Stderr(), "Job for sing-box.service failed\n")
				return 1
			}
			if strings.Contains(low, "is-active") || strings.Contains(low, " status") {
				_, _ = io.WriteString(ch, "inactive\n")
				return 3
			}
		}
		_, _ = io.WriteString(ch, "active\n")
		return 0
	}

	// 11. BBR sysctl patch check for LXC
	if strings.Contains(trimmed, "tcp_congestion_control") && (strings.Contains(trimmed, "sysctl -w") || strings.Contains(trimmed, ">") || strings.Contains(trimmed, "tee")) {
		rt.recordAudit("exec:bbr_patch", trimmed, true)
		if !rt.profile.BBRWritable {
			_, _ = io.WriteString(ch.Stderr(), "Permission denied: /proc/sys/net/ipv4/tcp_congestion_control\n")
			return 1
		}
		_, _ = io.WriteString(ch, "net.ipv4.tcp_congestion_control = bbr\n")
		return 0
	}

	// 12. sleep <N> with SSH signal / channel-close cancellation
	if strings.HasPrefix(low, "sleep ") {
		fields := strings.Fields(low)
		sec := 1.0
		if len(fields) >= 2 {
			if v, err := strconv.ParseFloat(fields[1], 64); err == nil && v >= 0 {
				sec = v
			}
		}
		rt.recordAudit("exec:sleep", trimmed, false)
		timer := time.NewTimer(time.Duration(sec * float64(time.Second)))
		defer timer.Stop()
		select {
		case <-timer.C:
			return 0
		case <-cancelCh:
			return 137
		}
	}

	// 13. Probe deployment commands (komari-agent / cfsm-agent)
	if strings.Contains(low, "komari-agent") || strings.Contains(low, "cfsm") {
		rt.recordAudit("exec:probe_deploy", trimmed, true)
		_, _ = fmt.Fprintf(ch, "ok: probe deployed (%s)\n", trimmed)
		return 0
	}

	// 13b. Stdin echo helper for `sh -s` unit tests (reads stdin from SSH channel and writes it to stdout)
	if trimmed == "sh -s" {
		rt.recordAudit("exec:sh_stdin", trimmed, false)
		data, _ := io.ReadAll(io.LimitReader(ch, 256<<10))
		_, _ = ch.Write(data)
		return 0
	}

	// 14. Generic read-only vs mutating classification
	mutating := isMutatingCommand(trimmed)
	rt.recordAudit("exec:cmd", trimmed, mutating)
	_, _ = fmt.Fprintf(ch, "ok: %s\n", trimmed)
	return 0
}

func isMutatingCommand(cmd string) bool {
	low := strings.ToLower(cmd)
	for _, harmless := range []string{"2>/dev/null", "&>/dev/null", "1>/dev/null", ">/dev/null", "2>&1"} {
		low = strings.ReplaceAll(low, harmless, "")
	}
	for _, kw := range []string{
		"tee ", "rm ", "mv ", "cp ", "mkdir ", "chmod ", "chown ",
		"apt ", "apt-get ", "apk ", "yum ", "install", ">", "sysctl -w",
		"ufw ", "iptables ", "komari-agent", "cfsm-agent",
	} {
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
		if isReadOnlyPath(clean) {
			return sftp.ErrSSHFxPermissionDenied
		}
		if _, serr := os.Stat(disk); serr != nil {
			return mapOSErr(serr)
		}
		if r.AttrFlags().Permissions {
			perm := r.Attributes().FileMode().Perm()
			h.rt.setFileMode(clean, perm)
			h.rt.recordAudit("sftp:chmod", fmt.Sprintf("%s %04o", clean, perm), true)
		}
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
				entryClean := path.Join(clean, info.Name())
				if m, ok := h.rt.getFileMode(entryClean); ok {
					info = modeOverrideFileInfo{FileInfo: info, mode: (info.Mode() &^ os.ModePerm) | m}
				}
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
		if m, ok := h.rt.getFileMode(clean); ok {
			info = modeOverrideFileInfo{FileInfo: info, mode: (info.Mode() &^ os.ModePerm) | m}
		}
		return listerAt([]os.FileInfo{info}), nil
	default:
		return nil, sftp.ErrSSHFxOpUnsupported
	}
}

type modeOverrideFileInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (m modeOverrideFileInfo) Mode() os.FileMode {
	return m.mode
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

func extractTarGzJailed(tarPath, destDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gzr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	absDest, _ := filepath.Abs(destDir)
	for {
		hdr, herr := tr.Next()
		if herr == io.EOF {
			break
		}
		if herr != nil {
			return herr
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		cleanRel := filepath.FromSlash(path.Clean("/" + hdr.Name))
		outPath := filepath.Join(absDest, strings.TrimPrefix(cleanRel, string(filepath.Separator)))
		absOut, _ := filepath.Abs(outPath)
		if !strings.HasPrefix(absOut, absDest+string(filepath.Separator)) {
			return fmt.Errorf("tar entry escapes dest: %s", hdr.Name)
		}
		if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
			return err
		}
		data, rerr := io.ReadAll(io.LimitReader(tr, 8<<20))
		if rerr != nil {
			return rerr
		}
		if err := os.WriteFile(absOut, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
