<p align="center">
  <img src="./build/appicon.png" width="96" height="96" alt="RouteHelm Logo" />
</p>

<h1 align="center">RouteHelm</h1>

<p align="center">
  <a href="./README.md">English</a> · 简体中文
</p>

<p align="center">
  <strong>高度集成 AI 的「VPS 一条龙」本地桌面端：从主机接入、代理部署、测速验线、订阅发布到本机开代理，一站闭环。</strong>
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
  买完一台 VPS 到真正用上，不用在 SSH 客户端、一键脚本、测速工具、订阅转换和代理软件之间来回切。<br />
  RouteHelm 基于 Go + Wails v3 纯本地运行，把「接入验机 → 部署协议 → 测速验线 → 发布订阅 → 本机启动代理」串成一条龙，并将 <strong>AI 深度集成进每一个环节</strong>——不是外挂一个聊天框，而是让 AI 能直接读主机、改流程、析线路、配订阅、做多机灰度，同时用本地加密保险箱与分级审批守住安全底线。
</p>

<p align="center">
  <img src="./docs/images/hero-hosts-agent.png" width="100%" alt="RouteHelm 主机工作台与右侧 AI 运维副驾驶抽屉联动：实时遥测、只读工具轨迹、高风险审批卡与 @ 上下文挂载" />
</p>

---

## 核心特色：全链路高度集成 AI

> 以下截图均来自应用内置演示数据（RFC 5737 示例地址），支持浅色 / 暗色双主题与中英双语切换。

在 RouteHelm 里，AI 不是孤立的问答窗口，而是和主机资产、流程脚本、测速线路、订阅发布与外部 API 深度打通的执行副驾驶：任意页面按 `Ctrl/Cmd + J` 唤起侧边抽屉，或切到全屏对话台专注协作。

### 1. 全维度只读体检与结构化排障

输入 `@` 直接挂载主机、流程与配置上下文；AI 自动调用只读工具获取系统内核、延迟、解锁与日志信息，完整展示推理思考过程、工具调用轨迹与结构化 Markdown 诊断结论表，全程零写入、零中断。

<p align="center">
  <img src="./docs/images/ai-deep-diagnosis.png" width="100%" alt="RouteHelm 全屏 AI 深度体检报告：展开思考过程、只读工具调用轨迹与结构化 Markdown 诊断表" />
</p>

### 2. 多机金丝雀灰度与 L2 高危红线审批

涉及重启服务、修改敏感配置或跨多台主机批量操作时，强制触发 **L2 高危红线审批卡**——支持「先单机试跑（Canary）」「单台报错即停」与行内编辑命令后再放行；排查顺手后，点击底部 **`/flow 固化本次对话为流程`** 即可把整套操作沉淀成可复用运行手册。

<p align="center">
  <img src="./docs/images/agent-multihost.png" width="100%" alt="RouteHelm 全屏 AI 运维工作台：多机金丝雀灰度 L2 高危红线审批卡与 /flow 固化流程" />
</p>

### 3. 13 项细粒度 AI 能力权限与凭据隔离

所有 AI 能力按「只读查询与导航」和「变更操作与安全权限」拆分为 13 个独立开关：主机读取、脱敏日志检索、流程草稿编辑、本地安全凭据录入、SSH 命令、SFTP 传输（自动 `.bak` 备份）、订阅发布与外部服务连接器（Cloudflare / Webshare 等）逐项可控；密钥仅存于本机加密保险箱，全程只向模型传递 `vault://` 句柄。

<p align="center">
  <img src="./docs/images/ai-capabilities.png" width="100%" alt="RouteHelm AI 助手 13 项能力权限矩阵：只读查询、凭据隔离录入、SSH/SFTP 与外部连接器逐项管控" />
</p>

### 4. 多模型路由、本地自动发现与无限轮工具循环

内置 `models.dev` 模型目录，支持本地模型自动发现以及 OpenAI / Anthropic / DeepSeek / Google / OpenRouter 等多服务商接入；可分别指定**主对话模型、备用降级模型与定时巡检模型**，配合「智能免打扰」策略与带死循环熔断的不限轮数工具调用（DSH 模式），胜任长链路复杂排障。

<p align="center">
  <img src="./docs/images/ai-models-policy.png" width="100%" alt="RouteHelm 模型与 AI 助手设置中心：多服务商、三路模型路由、智能免打扰与不限轮数工具调用策略" />
</p>

---

## 一条龙服务

### ① 接入与验机：主机画像、三网遥测与 IP 解锁

填入 VPS 即完成纳管，一屏查看本机直连探活、SSH 延迟、CPU / 内存 / 磁盘与月流量配额、电信 / 联通 / 移动三网延迟曲线、BBR 状态，以及 IP 纯净度与主流 AI / 流媒体解锁检测；内置分屏 SSH 终端与 SFTP 文件管理（终端报错可划选一键送 AI 诊断）。

<p align="center">
  <img src="./docs/images/hosts-workbench.png" width="100%" alt="RouteHelm 主机全景画像：三网延迟曲线、系统硬件与 IP 风控解锁" />
</p>

### ② 一键部署协议：本地脚本目录与 AI 协同改流程

每条流程对应本机可自由审阅修改的脚本目录。内置四步 / 五步主机上线手册：自动体检、IP 评估、状态调谐部署 `singbox-deploy`（AnyTLS + REALITY / VLESS / Hysteria2）与绕过系统代理的双协议直连测速对比；点击右上角 **「让 AI 修改流程」**，直接用自然语言调整步骤脚本。

<p align="center">
  <img src="./docs/images/flow-runbook.png" width="100%" alt="RouteHelm 自动化运行手册与双协议直连测速对比" />
</p>

### ③ 测速与验线：稳态吞吐、延迟稳定性与真实去回程

单飞队列稳态下载测速、满载延迟膨胀（Bufferbloat）评估与连续 40 次延迟稳定性探针；右侧同步输出公网去程与远端 SSH 回程跳点轨迹（自动识别 CN2 GIA / 9929 / CMIN2、剥离 CoPP 假丢包、默认宽带 IP 脱敏），并支持一键 **「AI 分析」** 与 **「交给 AI 诊断线路」**。

<p align="center">
  <img src="./docs/images/speedtest-routetrace.png" width="100%" alt="RouteHelm 测速与线路工作台：稳态吞吐曲线、40 次延迟稳定性条与 CN2 GIA 去回程轨迹" />
</p>

### ④ 生成与发布订阅：节点池、分级分流与离线二维码

自建节点自动入池，也能统一纳管外部订阅源；内置官方分级分流与严选隔离通道，支持静态推送发布、源站 SHA-256 验活、令牌轮换撤销、多客户端离线二维码交付，左下角可随时唤起 **「AI 协助配置方案」**。

<p align="center">
  <img src="./docs/images/subscriptions-publish.png" width="100%" alt="RouteHelm 节点与订阅发布：分级装配、脱敏订阅地址、离线二维码与 SHA-256 验活日志" />
</p>

### ⑤ 本机直接启动代理

不需要再额外装代理客户端——内置 `sing-box` 进程守护（Windows JobObject 防孤儿进程）、实时上下行速率曲线与 Rule / Global / Direct 路由切换，并自动豁免全部纳管主机 IP，开代理也不会把 SSH 断成自环。

<p align="center">
  <img src="./docs/images/local-proxy.png" width="100%" alt="RouteHelm 本机代理工作台：sing-box 进程守护、实时速率与防自环 SSH 豁免" />
</p>

---

## 安装与使用

### 声明式安装（推荐，默认安装 Slim 轻装版）

**Windows (Scoop)**

```powershell
scoop bucket add arrake https://github.com/arrake0101/scoop-bucket
scoop install arrake/routehelm
```

**macOS (Homebrew Tap — 自动处理隔离属性，免弹“已损坏”)**

```bash
brew tap arrake0101/tap
brew install --cask routehelm
```

### 预编译安装包（GitHub Releases）

前往 [Releases](https://github.com/arrake0101/routehelm/releases/latest) 下载对应平台产物。

#### 如何选择版本（Slim 轻装版 vs Full 离线全量版）

| 版本 | 约体积（Win x64） | 包含组件 | 适用场景 |
| --- | --- | --- | --- |
| **Slim 轻装版（推荐，默认）** | ~9.2–9.8 MiB（`.7z` / `setup.exe`） | `routehelm` + `routehelm-service`（不内置 `sing-box`） | 日常首选；SSH / SFTP / 监控 / 流程（Flow）/ AI 助手全部离线即用。首次使用本机代理或本机测速时自动按需下载上游官方 `sing-box`（支持镜像/代理加速并校验官方 SHA-256）。 |
| **Full 离线全量版（`-full`）** | ~26.4–27.4 MiB（`.7z` / `setup.exe`） | 轻装版全部 + 上游官方完整版 `sing-box`（GPL-3.0）+ Windows `wintun.dll` | 纯内网、无前置网络，或希望双击即开本机代理 / TUN 模式的用户。 |

- **安装版 vs 便携版**：
  - **安装版**（`setup.exe` / `.dmg` / `.deb`）：标准系统安装集成；Windows NSIS 覆盖升级与卸载均保留用户 `data/` 及缓存目录。
  - **便携版**（`.7z` / `.zip` / `.AppImage`）：Windows 便携包内置 `portable.flag`。**`.7z`**（BCJ2+LZMA）体积最小且为 **Scoop 默认**；**`.zip`**（Slim 约 12.1 MiB）支持 Windows 资源管理器原生直接解压，免装解压软件。

| 平台 | Slim 轻装版（默认） | Full 离线全量版（`-full`） | 说明 |
| --- | --- | --- | --- |
| **Windows (x64) 安装版** | `RouteHelm_<ver>_x64-setup.exe` | `RouteHelm_<ver>_x64-full-setup.exe` | NSIS 标准安装向导（卸载保留用户 `data/`） |
| **Windows (x64) 便携 `.7z`** | `RouteHelm_<ver>_x64-portable.7z` | `RouteHelm_<ver>_x64-full-portable.7z` | BCJ2+LZMA 最小体积，内置 `portable.flag`（Scoop 默认） |
| **Windows (x64) 便携 `.zip`** | `RouteHelm_<ver>_x64-portable.zip` | — | Windows 原生免装解压软件，内置 `portable.flag` |
| **macOS (Apple Silicon)** | `RouteHelm_<ver>_aarch64.dmg` | `RouteHelm_<ver>_aarch64-full.dmg` | M1–M4 原生构建，已完成深度 Ad-hoc 签名密封 |
| **macOS (Intel)** | `RouteHelm_<ver>_x64.dmg` | `RouteHelm_<ver>_x64-full.dmg` | Intel Mac 构建，已完成深度 Ad-hoc 签名密封 |
| **Linux (x64) DEB** | `RouteHelm_<ver>_amd64.deb` | `RouteHelm_<ver>_amd64-full.deb` | Debian 13+ / Ubuntu 24.04+ 安装包（GTK4 + WebKitGTK 6.0） |
| **Linux (x64) AppImage** | `RouteHelm_<ver>_amd64.AppImage` | `RouteHelm_<ver>_amd64-full.AppImage` | 通用免安装包 |
| **校验与更新清单** | `SHA256SUMS.txt` · `latest.json` | *（已全部纳入 `SHA256SUMS.txt`）* | 全量 SHA-256 校验与 Ed25519 签名轻装版更新清单 |

- **应用内更新说明（`latest.json`）**：应用内自动更新默认推送 **Slim 轻装版**，因此纯内网 **Full 离线全量版（`-full`）** 的 macOS / Linux 用户（以及 `.deb` 安装包用户）请手动下载新版本 `-full` 安装包完成升级。

> **macOS 手动下载 DMG 提示**：若通过浏览器直接下载 `.dmg`（而非 Homebrew Tap），首次拖入 `/Applications` 后如遇系统拦截，在终端执行一次：
> ```bash
> xattr -cr /Applications/RouteHelm.app
> ```

### 快速上手

1. **启动与数据目录**：首次启动可选择默认数据目录或便携模式（同目录存在 `portable.flag` 时自动将数据保存在 `data/` 目录），应用数据与临时缓存严格隔离。
2. **接入主机**：在左侧资产树添加主机，支持一键环境体检、自动标签归类、交互式终端、多机分屏与文件管理。
3. **运行流程**：打开「流程」工作台，每条流程即 `<DataDir>/flows/<slug>/` 下的真实脚本目录，支持多文件编辑、行级 Diff 审阅签发与 `.rhflow.zip` 脱敏导入导出。
4. **唤起 AI 运维助手**：按 `Ctrl/Cmd + J` 打开助手抽屉，结合主机上下文与流程目录进行只读排查或分级审批执行。

### 命令行扩展模式

同一份二进制同时支持无头服务与独立探针接收模式：

```bash
# 无头模式（自动生成随机访问令牌）
./bin/routehelm --headless --listen 127.0.0.1:18490 --data-dir /path/to/profile

# 独立探针接收模式（仅监听本地回环，密钥通过环境变量传入）
PROBE_WRITE_MASTER_SECRET="<hex>" PROBE_READ_TOKEN="<token>" \
  ./bin/routehelm --probe-hub --probe-hub-listen 127.0.0.1:19080
```

---

## 核心能力

| 模块 | 能力概览 |
| --- | --- |
| **主机资产与监控探针** | 规范化资产树、多模式连接路由策略、双层 6 维主机自动标签（手动标签永不覆写）、快速系统与容器画像、网络质量与 IP 解锁体检，以及云端 + 自托管兜底双模探针中枢。 |
| **终端与文件管理** | 连接池复用、多机分屏终端与安全同步广播、持久化快捷指令、划选报错一键送诊；拖拽分块上传、受限权限修改弹窗、`.bak` 自动备份编辑器与离线语法高亮预览。 |
| **自动化流程（目录即流程）** | 每条流程对应 `<DataDir>/flows/<slug>/` 下的真实可编辑目录（`flow.yaml` + `scripts/**` + `files/**`），内置模块化 `singbox-deploy`（AnyTLS + REALITY / VLESS / Hysteria2）、行级 Diff 审阅签发与 `.rhflow.zip` 脱敏便携包。 |
| **测速、线路与本机代理** | 绕过系统代理的单飞稳态测速、40 次延迟稳定性探针与满载膨胀评估、真实去回程跳点轨迹识别（宽带 IP 脱敏）；内置 `sing-box` 本机代理与防自环 SSH 直连豁免守护。 |
| **配置编译与分发中台** | 统一多格式配置解析与差分同步、分级策略编译与命中模拟、原子远端发布、源站 SHA-256 验活、令牌轮换/撤销与多客户端离线二维码交付。 |
| **零信任 AI 运维助手** | 全屏「对话」工作台与 `Ctrl/Cmd + J` 抽屉、分组会话批量管理、全工具统一策略分级门控（`smart` / `auto_ops` / `strict`，高危红线永不降级）、上下文前缀缓存与运行中原子转向，支持本地模型自动发现与按需外部连接器。 |
| **凭据保险箱与安全底座** | 系统原生加密存储，全链路仅流转 `vault://` 句柄与 `vault.guard` 自动脱敏；支持双语界面 (`zh-CN` / `en-US`)、浅/暗双主题切换、运行中任务防误关保护与签名更新回滚。 |

---

## 从源码构建与开发

### 环境要求

- **Go** `1.27+`
- **Node.js** `22+` 与 `npm`
- **可选**：[Wails v3 CLI](https://v3.wails.io/)（`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`）与 [Task](https://taskfile.dev/)

### 常用命令

```bash
# 安装前端依赖
npm --prefix frontend ci

# 桌面热重载开发
task dev

# 生产构建
task build:prod

# 完整桌面构建 / 运行
task build
task run
```

### 测试与质量门禁

```bash
task test:go         # 后端单元测试（-race）
task test:fe         # 前端单元测试（Vitest）
task lint            # 静态检查（go vet + UI 边界 + TypeScript + ESLint）
task test            # 全量测试
task visual-audit    # 无头浏览器双主题视觉回归巡检
```

---

## CI/CD 与发版流程

项目内置两套 GitHub Actions 工作流：

- **[`.github/workflows/ci.yml`](./.github/workflows/ci.yml)**：`push` / `pull_request` 自动执行后端测试、前端检查与 Windows / Linux 生产构建冒烟校验（`--smoke-exit`）。
- **[`.github/workflows/release.yml`](./.github/workflows/release.yml)**：推送 `v*` tag 或手动触发 `workflow_dispatch`，自动完成 Draft Release 创建、四平台并行打包（同时产出默认 **Slim 轻装版** 与 **Full 离线全量版**，含 macOS 深度 Ad-hoc 签名与 ULMO DMG）、`SHA256SUMS.txt` 与 Ed25519 签名 `latest.json` 生成、转正发布，以及正式版自动同步至 Scoop Bucket 与 Homebrew Tap。

```bash
git tag v1.0.0
git push origin v1.0.0
```

---

## 安全与零信任设计原则

- **零明文持久化**：所有凭据、密钥与令牌均经本地保险箱加密，以 `vault://` 句柄存储；日志、实时流与导出快照全程脱敏。
- **跨作用域隔离与引用防删**：凭据按作用域与类型严格隔离校验，删除前全表扫描引用。
- **高风险写操作显式审批**：远程写入、本机脚本执行、高风险配置变更与删除/回滚均需应用内确认或策略审批；流程目录实施代码指纹与一次性行级 Diff 审阅。
- **更新完整性保障**：生产发布强制校验更新包哈希与数字签名，并在重启前复检，支持一致性快照回滚。

---

## License

本项目采用 [MIT License](./LICENSE) 开源许可。
