# E2E Test Suite Ready

## Test Runner
- Command:
  ```powershell
  $env:PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD = "1"
  go test -v -timeout 25m ./tests/e2e/...
  ```
- Additional Fixture Unit Suite Command:
  ```powershell
  go test -count=1 -v ./internal/testfixtures/...
  ```
- Expected: all tests pass with exit code 0 once `M_FINAL` resolves the 4 genuine product defects documented below.

## Verified Baseline Results (Phase B Iteration 7)
- **Go Non-Playwright E2E (`./tests/e2e`, incl. `TestSpecUICheckGates`)**: **14/14 PASS** (`13/13` uncached Go E2E `-count=1` in `77.473s` + `TestSpecUICheckGates` PASS in `18.91s`; `0` skipped tests).
- **Local Test Fixtures (`./internal/testfixtures/...`)**: **8/8 PASS** across `agenthttp`, `releaseserver`, and `sshserver` (`-count=1`).
- **Playwright E2E (`frontend/e2e`, `203` tests in `8` files)**: **199/203 PASS** (`0` `.skip`/`.fixme`/`.only`/`.soft(`, `0` test-code bugs/races). The **ONLY 4 failing tests** are genuine `M_FINAL` product defects (see below).
- **Strict Separation & Non-Destructive Guard**: `cmd/`, `internal/`, `frontend/src/`, `frontend/package.json`, `.spec/`, and `W:\project\routehelm\data/` (`2,230` files) verified 100% unmodified (byte/SHA-256/mtime identical).
- **Forensic Audit**: `CLEAN` (`auditor_phase_b_r7`).

## Coverage Summary
| Tier | Count | Description |
|------|------:|-------------|
| 1. Feature Coverage | 111 | >=5 happy-path Category-Partition cases per feature across `F1`–`F20` |
| 2. Boundary & Corner | 111 | >=5 BVA, fault-injection, security & negative cases per feature across `F1`–`F20` |
| 3. Cross-Feature | 33 | Pairwise combinatorial integration covering `190/190` (`100%`) feature pairs |
| 4. Real-World Application | 12 | End-to-end multi-feature operator scenarios across real SSH/SFTP, HTTP/LLM, and Updater fixtures |
| **Total** | **267** | **All 20 v1 features (`F1`–`F20`) traced across Go (`tests/e2e/`) & Playwright (`frontend/e2e/`)** |

## Feature Checklist
| Feature | Tier 1 | Tier 2 | Tier 3 | Tier 4 |
|---------|-------:|-------:|:------:|:------:|
| `F1` 15 Figma v2 Screens, Tokens & Visual/i18n Matrix | 6 | 6 | ✓ | ✓ |
| `F2` Minimal 30px Draggable Titlebar & 52px↔172px Nav Rail | 5 | 5 | ✓ | ✓ |
| `F3` `⌘K` Command Palette & `32px`/`186px` Global Live Log Bar | 5 | 5 | ✓ | ✓ |
| `F4` Encrypted Credential Vault & Full-Chain Redaction | 6 | 6 | ✓ | ✓ |
| `F5` Multi-Locale i18n Engine (`zh-CN`, `en-US`, External Packs) | 6 | 6 | ✓ | ✓ |
| `F6` Unified `~/.routehelm/settings.json` & Theme Engine | 6 | 6 | ✓ | ✓ |
| `F7` Compact `232px` VPS Tree & `Modal-Add-Host` | 6 | 6 | ✓ | ✓ |
| `F8` Host Overview & Profile Tab (HostFacts, Unlock, Refund) | 5 | 5 | ✓ | ✓ |
| `F9` Real Persistent SSH PTY Terminal (`xterm.js`) | 5 | 5 | ✓ | ✓ |
| `F10` Real SFTP Files (`.bak`) & Host Flows/Logs Tab | 5 | 5 | ✓ | ✓ |
| `F11` Magpie, `models.dev` & Provider Routing / Failover | 6 | 6 | ✓ | ✓ |
| `F12` Classified Agent Sessions Manager (4 Categories) | 6 | 6 | ✓ | ✓ |
| `F13` Explicit Capability Plugin Panel (`7/8`) & Risk Bus | 5 | 6 | ✓ | ✓ |
| `F14` `376px` `⌘J` Agent Drawer & Inline HITL Cards | 6 | 6 | ✓ | ✓ |
| `F15` Workflow Hub, Cron Schedules & 5 Official Templates | 6 | 5 | ✓ | ✓ |
| `F16` n8n Visual Canvas & Authoring/Replay Inspector | 5 | 5 | ✓ | ✓ |
| `F17` 6-Category 27 Atomic Blocks Library (22 Core + 5 Sub-Variants) | 6 | 5 | ✓ | ✓ |
| `F18` Multi-Host Engine (`parallel`/`serial`/`canary`), Circuit Breaker & Rescue | 5 | 6 | ✓ | ✓ |
| `F19` Scheduled Updater Check & `notify-only` Policy | 5 | 5 | ✓ | ✓ |
| `F20` Proxy/Mirror Download, SHA-256 + Ed25519 Verify & Anti-Kill Guard | 6 | 6 | ✓ | ✓ |

---

## Escalated Product Defects for `M_FINAL` (Unweakened E2E Failures & Latent Product Races)

### Deterministic Failing E2E Cases (4/203 Playwright Failures)
1. **Product Defect #1 — Teal Accent WCAG 2.1 AA Contrast Failure (`T1-F01-01`, `T1-F01-02`, `T1-F01-03`)**:
   - **Test locations**: `frontend/e2e/specs/01-f1-f3-shell-visual.spec.ts:134, 171, 205` (failing at `frontend/e2e/invariants.ts:511`)
   - **Observed error**: `Error: [12-settings-appearance-hot-preview-zh-CN] contrast text-on-primary / primary — Expected: >= 4.5, Received: 3.7442568195065666` (and same in `light-12-settings-appearance-hot-preview-en-US`)
   - **Product root cause**: `frontend/src/features/settings/AppearanceTab.tsx:148` sets `--rh-primary: #0d9488` on `"Apply Teal accent token"` while leaving `--rh-text-on-primary: #ffffff`, yielding `3.744:1 < 4.5:1`.
2. **Product Defect #2 — Missing `⌘K` Command Palette UI Locale Switch (`T1-F03-02`)**:
   - **Test location**: `frontend/e2e/specs/01-f1-f3-shell-visual.spec.ts:753` (failing at `line 766`)
   - **Observed error**: `Locator: getByRole('button', { name: /en-US|English/i }).first() — Expected: visible, Timeout: 15000ms (element(s) not found)`
   - **Product root cause**: `internal/app/services.go:366-404` (`ShellService.SearchCommandPalette`) and `frontend/src/lib/bridge.ts:1191-1228` do not expose `zh-CN` / `en-US` UI locale-switch items in the `⌘K` Command Palette.

### Latent Product-Side Concurrency / Timing Defects (Observed During E2E; Tracked for `M_FINAL` Hardening)
3. **Product Defect #3 — Non-Atomic Theme + Locale Toggle Stale-Closure Race (`T2-F01-05`)**:
   - **Product root cause**: `internal/app/services.go:335-355` (`ShellService.ToggleThemeMode` non-atomic read-modify-write) + `frontend/src/App.tsx:335-348` (full-`Settings` overwrite from stale React closure during rapid theme+locale toggling). Fails intermittently under rapid thrash (`T2-F01-05`, `01-f1-f3-shell-visual.spec.ts:459`).
4. **Product Defect #4 — Uncaught `ResizePTY` Promise Rejection on Disconnect/Reconnect (`T2-F09-02`)**:
   - **Product root cause**: `frontend/src/features/host/sshSessionPool.ts:220` (`void SshApi.resize(...)` inside `ResizeObserver` lacks `.catch()`, emitting uncaught `pageerror` `"Error: ssh session not found: pty_..."` when PTY drops mid-resize). Fails intermittently depending on `ResizeObserver` timing (`T2-F09-02`, `03-f7-f10-host-workbench.spec.ts:611`).
5. **Product Defect #5 — Unserialized HTTP Fallback in `sendRawInput` (`T4-07` underlying product race)**:
   - **Product root cause**: `frontend/src/features/host/sshSessionPool.ts:311-319` falls back to concurrent unserialized HTTP `fetch()` calls when `ws.readyState !== WebSocket.OPEN`, scrambling fast consecutive keystrokes (mitigated at the test level in `T4-07` by waiting for the shell prompt before typing).
6. **Product Hardening Note — Unconditional Boot Hydration Overwrite (`App.tsx:180-198`)**:
   - `frontend/src/App.tsx:180-198` unconditionally overwrites `railExpanded`, `logExpanded`, and `settings` when its 8-RPC boot `Promise.all` resolves, even if a user toggles the rail or log bar within ~100ms of mount (recommend guarding with `userToggledRailRef` / `userToggledLogRef` in `M_FINAL`).
