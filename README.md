<p align="center">
  <img src="./build/appicon.png" width="96" height="96" alt="RouteHelm Logo" />
</p>

<h1 align="center">RouteHelm</h1>

<p align="center">
  English · <a href="./README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <strong>An AI-native, local-first desktop app for the entire VPS-to-proxy lifecycle — from server onboarding, protocol deployment, speedtesting, and subscription publishing to running your local proxy right inside the app.</strong>
</p>

<p align="center">
  <a href="https://github.com/arrake0101/routehelm/releases/latest">
    <img src="https://img.shields.io/github/v/release/arrake0101/routehelm?display_name=tag&style=flat-square" alt="Latest Release" />
  </a>
  <a href="https://github.com/arrake0101/routehelm/actions/workflows/ci.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/arrake0101/routehelm/ci.yml?label=CI&style=flat-square" alt="CI Status" />
  </a>
  <a href="https://github.com/arrake0101/routehelm/actions/workflows/release.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/arrake0101/routehelm/release.yml?event=push&label=Release&style=flat-square" alt="Release Status" />
  </a>
  <a href="./LICENSE">
    <img src="https://img.shields.io/github/license/arrake0101/routehelm?style=flat-square" alt="License: MIT" />
  </a>
</p>

<p align="center">
  Stop juggling SSH clients, one-liner deploy scripts, speedtest/traceroute tools, subscription converters, and separate proxy apps every time you spin up a VPS.<br />
  Built with Go + Wails v3 and running strictly on your machine, RouteHelm unifies <strong>Onboard &amp; Inspect → Deploy Protocols → Benchmark &amp; Trace → Publish Subscriptions → Run Local Proxy</strong> into one desktop workbench — with <strong>AI deeply wired into every step</strong>, protected by a local encrypted Vault and mandatory approval guardrails.
</p>

<p align="center">
  <img src="./docs/images/en/hero-hosts-agent.png" width="100%" alt="RouteHelm Host Workbench paired with the AI Copilot Drawer: live telemetry, read-only tool traces, high-risk approval card, and @ context menu" />
</p>

---

## Signature Highlight: Deep AI Integration

> All screenshots below are captured with built-in demo data (RFC 5737 documentation IPs). RouteHelm supports both Light & Dark themes and instant `en-US` / `zh-CN` switching.

AI in RouteHelm is not a bolt-on sidebar chatbox. It is a deeply integrated operational copilot connected directly to your host inventory, local script workflows, speedtest & route diagnostics, subscription profiles, and external API connectors. Press `Ctrl/Cmd + J` from any screen for the slide-over drawer, or switch to the full-screen Chat workspace.

### 1. Read-Only Deep Diagnostics & Structured Reporting

Type `@` to attach hosts, workflows, or config context. The agent runs read-only checks automatically, displaying its reasoning steps, live tool traces, structured Markdown summary tables, and copy-ready commands — with zero unintended disk writes.

<p align="center">
  <img src="./docs/images/en/ai-deep-diagnosis.png" width="100%" alt="RouteHelm full-screen AI Read-Only Diagnostics: expanded reasoning, tool call trace, Markdown table, and shell recommendation" />
</p>

### 2. Multi-Host Canary Rollouts & L2 High-Risk Approval Guardrails

Any destructive change, sensitive write, or multi-host batch command hits a hard **L2 High-Risk approval card** with **Canary (1st host first)**, **Stop on Error**, and inline command editing before you click Approve. Once a troubleshooting session works well, click **`/flow Save chat as workflow`** to distill it into a reusable runbook.

<p align="center">
  <img src="./docs/images/en/agent-multihost.png" width="100%" alt="RouteHelm Multi-Host SSH L2 High-Risk Approval Card with Canary rollout, Stop on Error, and /flow Save chat as workflow" />
</p>

### 3. 13 Granular AI Capability Switches & Vault Isolation

Every AI capability is split into explicit read-only vs. protected-change switches — covering host inventory, redacted log search, workflow draft previews, local encrypted credential capture, SSH commands, SFTP writes (with automatic `.bak` backups), subscription publishing, and manual opt-in external API connectors (Cloudflare, Webshare, etc.). Secrets stay encrypted locally; the model only ever sees `vault://` handles.

<p align="center">
  <img src="./docs/images/en/ai-capabilities.png" width="100%" alt="RouteHelm AI Assistant 13-capability granular permissions matrix" />
</p>

### 4. Multi-Provider Model Routing & Unlimited Tool Loops

Includes a built-in `models.dev` catalog, automatic local model discovery, and multi-provider support (OpenAI, Anthropic, DeepSeek, Google, OpenRouter, Ollama Cloud, etc.). Route **Primary Chat**, **Fallback**, and **Scheduled Patrol** models independently, paired with **Smart (Recommended)** autonomy and unlimited tool-loop rounds guarded by smart loop detection (DSH mode).

<p align="center">
  <img src="./docs/images/en/ai-models-policy.png" width="100%" alt="RouteHelm Models & AI settings hub: multi-provider routing, Smart autonomy, and unlimited DSH tool rounds" />
</p>

---

## All-in-One Service

### 1. Onboard & Inspect: Live Telemetry, Specs & IP Unlock Matrix

Add a VPS once to get direct physical-NIC reachability probes, SSH channel latency, CPU / RAM / Disk & monthly transfer quotas, live carrier latency sparklines, BBR kernel status, and a 6-service AI & streaming unlock matrix — alongside split SSH terminals and SFTP file management (select any terminal error to send straight to AI).

<p align="center">
  <img src="./docs/images/en/hosts-workbench.png" width="100%" alt="RouteHelm Host Overview: live throughput and latency sparklines, hardware specs, and IP Quality & Unlock Matrix" />
</p>

### 2. Provision Protocols: Editable Local Runbooks & AI Co-Authoring

Every workflow maps directly to a real, editable script folder under `<DataDir>/flows/<slug>/`. Built-in 4-step and 5-step onboarding runbooks inspect the server, assess IP quality, state-reconcile `singbox-deploy` (AnyTLS + REALITY / VLESS / Hysteria2), and benchmark protocols directly by bypassing the system proxy. Click **Edit with AI** anytime to update scripts in plain English.

<p align="center">
  <img src="./docs/images/en/flow-runbook.png" width="100%" alt="RouteHelm Host Onboarding & Speedtest runbook with side-by-side protocol throughput bars" />
</p>

### 3. Benchmark & Trace: Sustained Speed, Stability & Bidirectional Routes

Single-flight sustained throughput benchmarking, loaded latency (bufferbloat) measurement, and a 40-probe consecutive latency stability strip — paired with real outbound & return hop tracing (carrier detection such as CN2 GIA / 9929 / CMIN2, CoPP false-loss stripping, and home IP masking), plus one-click **Ask AI** and **AI Verdict**.

<p align="center">
  <img src="./docs/images/en/speedtest-routetrace.png" width="100%" alt="RouteHelm Speedtest & Route Workbench: 40-probe stability strip, throughput curve, and bidirectional CN2 GIA route trace" />
</p>

### 4. Publish Subscriptions: Tiered Routing & Offline QR Delivery

Self-hosted nodes enter your pool automatically alongside external subscription sources. Compile official tiered routing profiles with strict isolation slots, push static outputs over SFTP / Cloudflare Workers with SHA-256 verification and token rotation, and deliver offline QR codes for sing-box, Clash, Shadowrocket, or raw URLs — with **AI Assist Profile** built right in.

<p align="center">
  <img src="./docs/images/en/subscriptions-publish.png" width="100%" alt="RouteHelm Nodes & Subscriptions Publish & QR tab with masked URL, offline QR code, and SHA-256 verification log" />
</p>

### 5. Connect Locally: Built-in Local Proxy Runtime

No extra proxy client required. Launch and manage the embedded `sing-box` kernel right inside RouteHelm (guarded via Windows JobObject to prevent orphan processes), monitor live upload/download curves, switch between Rule / Global / Direct modes, and rely on **Anti-Loop SSH Guard** to automatically exempt all managed host IPs from routing loops.

<p align="center">
  <img src="./docs/images/en/local-proxy.png" width="100%" alt="RouteHelm Local Proxy Workbench with embedded sing-box kernel, live rates, and Anti-Loop SSH Guard" />
</p>

---

## Installation & Quick Start

### Package Managers (Recommended — installs Slim edition)

**Windows (Scoop)**

```powershell
scoop bucket add arrake https://github.com/arrake0101/scoop-bucket
scoop install arrake/routehelm
```

**macOS (Homebrew Tap — handles quarantine automatically)**

```bash
brew tap arrake0101/tap
brew install --cask routehelm
```

### Prebuilt Binaries (GitHub Releases)

Download the build for your platform from [Releases](https://github.com/arrake0101/routehelm/releases/latest).

#### Choosing Slim (Default) vs. Offline Full (`-full`)

| Edition | Approx. Size (Win x64) | Bundled Components | Best For |
| --- | --- | --- | --- |
| **Slim (Recommended, Default)** | ~9.2–9.8 MiB (`.7z` / `setup.exe`) | `routehelm` + `routehelm-service` (no `sing-box`) | Most users. SSH, SFTP, Monitoring, Flows, and AI work offline out of the box. On first Local Proxy or Speedtest use, official `sing-box` is downloaded automatically (with mirror/proxy support and mandatory official SHA-256 verification). |
| **Full (Offline, `-full`)** | ~26.4–27.4 MiB (`.7z` / `setup.exe`) | Everything in Slim + official `sing-box` (GPL-3.0) + Windows `wintun.dll` | Air-gapped networks, machines without bootstrap connectivity, or users who want zero-download proxy/TUN right away. |

- **Installer vs. Portable**:
  - **Installers** (`setup.exe` / `.dmg` / `.deb`): standard system integration; Windows NSIS preserves your `data/` and cache directories on upgrade and uninstall.
  - **Portables** (`.7z` / `.zip` / `.AppImage`): self-contained with `portable.flag` on Windows. Use **`.7z`** for the smallest download (BCJ2+LZMA, Scoop default) or **`.zip`** (~12.1 MiB Slim) to extract natively in Windows Explorer without installing 7-Zip.

| Platform | Slim (Default) | Offline Full (`-full`) | Notes |
| --- | --- | --- | --- |
| **Windows (x64) Installer** | `RouteHelm_<ver>_x64-setup.exe` | `RouteHelm_<ver>_x64-full-setup.exe` | NSIS installer (preserves `data/` on uninstall) |
| **Windows (x64) Portable `.7z`** | `RouteHelm_<ver>_x64-portable.7z` | `RouteHelm_<ver>_x64-full-portable.7z` | Smallest BCJ2+LZMA archive with `portable.flag` (Scoop default) |
| **Windows (x64) Portable `.zip`** | `RouteHelm_<ver>_x64-portable.zip` | — | Native Windows Explorer extraction with `portable.flag` |
| **macOS (Apple Silicon)** | `RouteHelm_<ver>_aarch64.dmg` | `RouteHelm_<ver>_aarch64-full.dmg` | Native M1–M4 build, deep Ad-hoc signed |
| **macOS (Intel)** | `RouteHelm_<ver>_x64.dmg` | `RouteHelm_<ver>_x64-full.dmg` | Intel Mac build, deep Ad-hoc signed |
| **Linux (x64) DEB** | `RouteHelm_<ver>_amd64.deb` | `RouteHelm_<ver>_amd64-full.deb` | Debian 13+ / Ubuntu 24.04+ (GTK4 + WebKitGTK 6.0) |
| **Linux (x64) AppImage** | `RouteHelm_<ver>_amd64.AppImage` | `RouteHelm_<ver>_amd64-full.AppImage` | Portable Linux AppImage |
| **Checksums & Manifest** | `SHA256SUMS.txt` · `latest.json` | *(covered in `SHA256SUMS.txt`)* | SHA-256 for all Slim + Full assets & Ed25519-signed Slim update manifest |

- **In-app updates (`latest.json`)**: Auto-updates deliver the default **Slim** package, so air-gapped **Offline Full (`-full`)** users on macOS/Linux (and `.deb` users) should update by downloading the new `-full` package manually.

> **macOS manual DMG note**: If you download `.dmg` directly via browser (instead of Homebrew) and macOS flags the app on first launch, run once in Terminal:
> ```bash
> xattr -cr /Applications/RouteHelm.app
> ```

### Quick Start

1. **Choose Data Directory**: Pick the default data folder or enable portable mode (`portable.flag` keeps everything in a local `data/` directory).
2. **Add Hosts**: Add your VPS nodes in the Hosts sidebar to unlock live telemetry, auto-tagging, split SSH terminals, and SFTP file editing.
3. **Run Onboarding Workflows**: Open **Workflows** to run or customize the 4-step / 5-step onboarding runbooks (`<DataDir>/flows/<slug>/`) and deploy protocols + run direct benchmarks.
4. **Collaborate with AI**: Press `Ctrl/Cmd + J` anywhere or switch to **Chat** to inspect hosts, adjust flows, diagnose routes, or run guarded multi-host operations.

### Headless & Probe Hub CLI Modes

The same binary supports headless server mode and standalone probe ingestion:

```bash
# Headless web server mode (generates a random access token on startup)
./bin/routehelm --headless --listen 127.0.0.1:18490 --data-dir /path/to/profile

# Standalone Probe Hub mode (loopback only; secrets passed via env vars)
PROBE_WRITE_MASTER_SECRET="<hex>" PROBE_READ_TOKEN="<token>" \
  ./bin/routehelm --probe-hub --probe-hub-listen 127.0.0.1:19080
```

---

## Core Capabilities

| Module | Highlights |
| --- | --- |
| **Host Inventory & Probes** | Organized host tree, multi-mode SSH routing, 6-dimension automatic host tags (never overwrites manual tags), hardware & container profiling, IP unlock checks, and dual-mode cloud + self-hosted probe hub. |
| **SSH Terminal & SFTP** | Pooled SSH sessions, multi-host split terminals with safe broadcast, saved quick commands, select-error-to-AI triage; chunked drag-and-drop SFTP uploads, permission dialogs, `.bak`-guarded editor, and offline syntax highlighting. |
| **Folder-as-Workflow Runbooks** | Every workflow is a real local folder (`flow.yaml` + `scripts/**` + `files/**`) with modular `singbox-deploy` (AnyTLS + REALITY / VLESS / Hysteria2), diff review, and redacted `.rhflow.zip` import/export. |
| **Speedtest, RouteTrace & Local Proxy** | Proxy-bypassed single-flight sustained speedtest, 40-probe latency stability & bufferbloat checks, bidirectional hop tracing (with home IP masking), plus embedded `sing-box` local proxy with anti-loop SSH bypass. |
| **Subscriptions & Publishing** | Multi-format node parsing and diff sync, tiered routing compilation & route simulation, atomic remote publishing, SHA-256 origin verification, token rotation/revocation, and multi-client offline QR codes. |
| **Deeply Integrated AI Copilot** | Full-screen Chat & `Ctrl/Cmd + J` drawer, date-grouped batch session management, 3-tier unified tool policy (`smart` / `auto_ops` / `strict`, hard L2 red lines never downgraded), unlimited DSH tool loops with loop breaker, local model discovery, and opt-in external connectors. |
| **Credential Vault & Security Base** | OS-native encrypted credential storage (`vault://` handles only across logs, streams, and prompts), `vault.guard` plaintext redaction, bilingual UI (`en-US` / `zh-CN`), Light & Dark themes, active-task quit protection, and signed update rollback. |

---

## Building from Source

### Prerequisites

- **Go** `1.27+`
- **Node.js** `22+` & `npm`
- **Optional**: [Wails v3 CLI](https://v3.wails.io/) (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`) and [Task](https://taskfile.dev/)

### Common Commands

```bash
# Install frontend dependencies
npm --prefix frontend ci

# Hot-reload desktop dev mode
task dev

# Production build
task build:prod

# Full desktop build / run
task build
task run
```

### Tests & Quality Gates

```bash
task test:go         # Backend unit & integration tests (-race)
task test:fe         # Frontend unit tests (Vitest)
task lint            # Static checks (go vet + UI boundary + TypeScript + ESLint)
task test            # Full test suite
task visual-audit    # Headless browser Light & Dark visual regression check
```

---

## CI/CD & Releases

Built-in GitHub Actions pipelines:

- **[`.github/workflows/ci.yml`](./.github/workflows/ci.yml)**: Runs Go vet & race tests, frontend lint/typecheck/tests/build, and Windows + Linux `--smoke-exit` production smoke builds on every push and PR.
- **[`.github/workflows/release.yml`](./.github/workflows/release.yml)**: Push a `v*` tag (or trigger `workflow_dispatch`) to build both default **Slim** and offline **Full (`-full`)** packages across 4 targets (including deep Ad-hoc signed ULMO macOS DMGs), generate `SHA256SUMS.txt` and Ed25519-signed `latest.json`, publish the release, and auto-sync Scoop Bucket & Homebrew Tap.

```bash
git tag v1.3.0
git push origin v1.3.0
```

---

## Security & Zero-Trust Principles

- **Zero Plaintext Persistence**: Every credential, key, and token is encrypted in the local OS-backed Vault and referenced solely via `vault://` handles; logs, streams, and exports are scrubbed automatically.
- **Scoped Isolation & Reference Guard**: Credentials are strictly scoped by domain/type and reference-checked before deletion.
- **Explicit Approval for High-Risk Actions**: Destructive writes, firewall/power changes, and multi-host batch execution always require in-app approval regardless of autonomy mode.
- **Verified Updates & Rollback**: Production updates verify package hashes and signatures before restart with consistent snapshot rollback.

---

## License

Released under the [MIT License](./LICENSE).
