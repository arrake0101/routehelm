<p align="center">
  <img src="./build/appicon.png" width="96" height="96" alt="RouteHelm Logo" />
</p>

<h1 align="center">RouteHelm</h1>

<p align="center">
  <strong>跨平台桌面主机运维工作台 · 目录即流程编排器 · 零信任 AI 运维助手</strong>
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
  本地优先的跨平台桌面运维客户端——零外部中台依赖、零运行时外链 CDN、零明文凭据落盘。
</p>

---

## 安装与使用

### 声明式安装（推荐）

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

前往 [Releases](https://github.com/arrake0101/routehelm/releases/latest) 下载对应平台产物：

| 平台 | 产物文件 | 说明 |
| --- | --- | --- |
| **Windows (x64)** | `RouteHelm_<ver>_x64-setup.exe` | NSIS 标准安装向导（卸载默认保留用户 `data/` 目录） |
| **Windows (x64)** | `RouteHelm_<ver>_x64-portable.zip` | 免安装绿色便携包（内置 `portable.flag`，亦供 Scoop 使用） |
| **macOS (Apple Silicon)** | `RouteHelm_<ver>_aarch64.dmg` | M1–M4 原生构建，已完成深度 Ad-hoc 签名密封 |
| **macOS (Intel)** | `RouteHelm_<ver>_x64.dmg` | Intel Mac 构建，已完成深度 Ad-hoc 签名密封 |
| **Linux (x64)** | `RouteHelm_<ver>_amd64.deb` | Debian 13+ / Ubuntu 24.04+ 安装包 |
| **Linux (x64)** | `RouteHelm_<ver>_amd64.AppImage` | 通用免安装包 |
| **校验与更新清单** | `SHA256SUMS.txt` · `latest.json` | 全量 SHA-256 校验与签名更新清单 |

> **macOS 手动下载 DMG 提示**：若通过浏览器直接下载 `.dmg`（而非 Homebrew Tap），首次拖入 `/Applications` 后如遇系统拦截，在终端执行一次：
> ```bash
> xattr -cr /Applications/RouteHelm.app
> ```

### 快速上手

1. **启动与数据目录**：首次启动可选择默认数据目录或便携模式（同目录存在 `portable.flag` 时自动将数据保存在 `data/` 目录），应用数据与临时缓存严格隔离。
2. **接入主机**：在左侧资产树添加主机，支持一键环境体检、自动标签归类、交互式终端、多机分屏与文件管理。
3. **运行流程**：打开 Flow 工作台，每条流程即 `<DataDir>/flows/<slug>/` 下的真实脚本目录，支持多文件编辑、行级 Diff 审阅签发与 `.rhflow.zip` 脱敏导入导出。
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
| **主机资产与监控探针** | 规范化资产树、多模式连接路由策略、双层 6 维主机自动标签（手动标签永不覆写）、快速系统与容器画像、网络质量体检，以及云端 + 自托管兜底双模探针中枢。 |
| **终端与文件管理** | 连接池复用、多机分屏终端与安全同步广播、持久化快捷指令、划选报错一键送诊；拖拽分块上传、受限权限修改弹窗、`.bak` 自动备份编辑器与离线语法高亮预览。 |
| **Flow v2「目录即流程」** | 每条流程对应 `<DataDir>/flows/<slug>/` 下的真实可编辑目录（`flow.yaml` + `scripts/**` + `files/**`），支持全目录代码指纹校验、行级 Diff 审阅签发、安全凭据注入与 `.rhflow.zip` 脱敏便携包。 |
| **配置编译与分发中台** | 统一多格式配置解析与差分同步、分级策略编译与命中模拟、原子远端发布、源站验活、令牌轮换/撤销与离线二维码交付。 |
| **零信任 AI 运维助手** | `Ctrl/Cmd + J` 抽屉、全工具统一策略分级门控（`smart` / `auto_ops` / `strict`，高危红线永不降级）、上下文前缀缓存、运行中排队与 `Ctrl/Cmd + Enter` 原子立即转向，支持本地模型自动发现与按需外部连接器。 |
| **凭据保险箱与安全底座** | 系统原生加密存储，全链路仅流转 `vault://` 句柄与全链路自动脱敏；支持双语界面 (`zh-CN` / `en-US`)、双主题切换、运行中任务防误关保护与签名更新回滚。 |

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
- **[`.github/workflows/release.yml`](./.github/workflows/release.yml)**：推送 `v*` tag 或手动触发 `workflow_dispatch`，自动完成 Draft Release 创建、四平台并行打包（含 macOS 深度 Ad-hoc 签名与 UDZO DMG）、`SHA256SUMS.txt` 与签名 `latest.json` 生成、转正发布，以及正式版自动同步至 Scoop Bucket 与 Homebrew Tap。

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
