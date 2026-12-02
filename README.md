# RouteHelm

跨平台桌面主机运维工作台、可视化流程编排器、内置节点与订阅中台，以及零信任 AI 运维助手。

基于 **Go 1.27.4 + Wails v3.1.0（纯 Go `CGO_ENABLED=0`）** 与 **React 19 + TypeScript 5.8 + Tailwind CSS v4.3** 构建，所有核心协议（SSH2、SFTP、HTTP/SSE、WebSocket、SQLite WAL/FTS5、双格式代理编译、Ed25519/SHA-256 更新验签）均为原生真实客户端实现，零外部中台依赖、零运行时外链 CDN。

---

## 核心指标概览

| 维度 | 当前基线 |
| --- | --- |
| 产品图谱 | `9` 大业务模块 · `11` 个桌面界面 · `29` 项激活特性（`100%` 自动化验证通过） |
| 桌面与无头契约 | `13` 个类型化后端服务 · `188` 个方法 · `36` 项实时事件（Wails v3 + 无头 Bearer/WS/512 槽位终态保护 SSE 1:1 对齐；裁剪桌面二进制 `33.49 MB`） |
| 数据底座 | `modernc.org/sqlite v1.62.0`（纯 Go 零 CGO、WAL v14、6 组复合索引、FTS5 全文索引、启动与 24h 有界留存清理且保护活跃/待确认运行） |
| AI 运维助手 | `13` 项显式能力开关（默认 `11/13`）、LLM 前缀缓存（`-52.2%` 样板令牌）、20 轮防断流与截断一键继续生成、分叉二次确认、运行中 FIFO 排队与原子立即转向发送、`/flow` 双向闭环与 D8 三级审批 |
| 前端组件与首屏性能 | `34` 项 Route A 统一封装原语（`@base-ui/react 1.9`，零 `@radix-ui/*`）、压缩 `dist` `3.59 MB`、冷启动仅加载 `3` 项核心静态资源（零 `xyflow`/`elk`/`parse5`/`rehype-raw`）、外部状态库与托盘隐藏休眠 |
| 国际化与质量门禁 | `zh-CN` / `en-US` 四文件严格对齐 **`1,508`** 词条（`en-US` 懒加载 + `rh-locale` 零中文闪烁）、`.mono` 纯 ASCII 零中文、`17` 个 Go 核心包 + `tests/e2e` `-race`、`108` 份受限文件门禁、`34` 套件 `228` 条前端单测、`12` 屏双主题视觉回归 |

---

## 九大核心模块

1. **桌面外壳、全局导航与极限冷启瘦身**：`30px` 无框标题栏、`52px ↔ 172px` 可收缩导轨（主机管理 / 流程编排 / 节点与订阅 / 设置）、`100vh` 桌面锁栏、`Ctrl/Cmd+K` 全局命令面板、底部脱敏实时日志条、无头随机 Bearer 与 512 槽位终态保护 SSE 鉴权桥接，以及基于 Wails 原生同步关闭钩子的系统托盘常驻与动态双语托盘菜单；生产构建压缩 `dist` 仅 `3.59 MB`、冷启动首屏仅加载 `3` 项核心静态资源、剥离调试符号后的桌面二进制仅 `33.49 MB`（较 `45.13 MB` 基线缩减 `25.8%`），运行时采用基于 `useSyncExternalStore` 的外部状态库、单例 `WailsEventHub` 主题过滤及 `document.hidden` 托盘隐藏态休眠机制。
2. **主机资产、双模探针中枢与全能工作台**：
   - `232px` 资产树（IPv6 规范化、4 模式 SSH 管理通道策略：系统路由 / SOCKS5·HTTPS 代理 / 防环 3 跳跳板机 / 绑定本机网卡直连、实时在线呼吸态与微负载），并内置 **SQLite v14 双层 6 维主机自动标签体系**（手动标签 100% 不自动覆写，独立自动标签覆盖网络环境 / IP 类型 / 风控等级 / 解锁能力 / 测速档位 / 探针状态，幂等同维覆盖、失效自动摘除、支持概览与编辑浮层一键静音永不复活；侧栏限 `3 + +N` 合并展示并提供按频次动态排序的角色/生效标签筛选条）。
   - 主机概览：统一标签卡（自动标签来源提示、一键静音/恢复与独立手动标签）、并发多路复用与 SSH 连接池复用的快速 POSIX 系统与容器画像（Podman / `systemd`·`OpenRC` / NAT 出口 / `fd91::` DNS 健检）、独立本机网卡直连探活自证、隐私模式 `xykt/IPQuality` 多源风控降级容错与解锁矩阵、按维度原子增量合并、一键「只读验机 (①②)」与「5 步上线 (①→⑤)」移交。
   - **双模探针中枢与 1 点增量低耗遥测**：Cloudflare Worker + Durable Object（WebSocket 休眠与内置 SQLite 分钟级聚合）优先，未配置时自动回退至指定已纳管公网主机运行纯 Go `--probe-hub`（仅监听 `127.0.0.1` 回环并经安全确认挂载受管 Caddy `/probe/*` 区块与 `/s/*` 零冲突共存）；采用约 `580` 倍精简的 1 点增量帧与稳态 `0` 库写 + `30s` 单事务批量缓存、域分离 HMAC-SHA256 严格读写分权、桌面端单条加密 WebSocket 纯被动实时推送与乱序安全写时复制折线环，驱动主机树微负载、自动标签状态（`探针在线` / `探针待上报` / `探针离线` / `待装探针`）、主机概览三网纯 SVG 延迟折线、安装后真实新心跳验收及离线/超月流量自动联动自建节点降级。
   - **SSH PTY 终端与连接池复用**：按 `(hostID, vaultRef)` 单飞拨号与 5 分钟空闲连接池（含原子引用计数防并发误关与 SFTP 客户端复用）；按需点击连接 `@xterm/xterm 6.0`（切机后台保活、断连自动回收内存仅保留 `4 KB` 尾日志）、持久化快捷指令库、双机分屏对比、默认关闭且断开/关分屏自动复位的安全同步广播输入及划选报错送诊。
   - **SFTP 文件管理**：拖拽上传与分块实时进度条、受限八进制 + 9 位 `chmod` 权限弹窗（拦截 SUID/SGID 与根目录）、带行号与纯 JS 离线 Shiki 语法高亮预览的 `.bak` 自动备份编辑器及保存前 JSON/YAML 语法阻断。
3. **v6.1 极简活剧本、版本内容指纹信任制与原生引擎编排**：
   - **大道至简主视图与五大专注独立弹窗（彻底无前端拓扑画布）**：`208px` 可折叠极简左栏（仅含「我的流程」与 `+ 新建` 起点弹窗）+ `44px` 单行顶栏（信任状态徽章 / 定时 / 执行记录 / 保存 / 运行 / AI 助手，零拓扑画布入口）+ 居中极简主区（顶部恒定 1 行静态多机/动态融合匹配「手动∪生效自动标签∪角色」双模接入主机条与多机写入第 1 台护栏、`6` 类执行环境分区白话步骤行，主列表零默认代码墙、零大纲、零重复加步按钮）；选机（`HostSelectorModal`）、查看/编辑步骤与步骤 ⑤ 前置亮灯及按需展开脱敏命令（`StepDetailModal`）、一次性核对信任（`TrustOverviewModal`）、独立运行监控/真实心跳反馈/历史回放/离线纯 JS `qrcode` SVG 产物与失败续跑（`ExecutionModal`）以及一句话 AI 生成步骤（添加弹窗）彻底分离。
   - **版本内容指纹信任制（`TrustDigest`）、线性 5 步上线与步骤 ⑤ 前置三选一闭环**：基于 **CloudWeGo Eino v0.9.23** 与 SQLite WAL v14 持久化（有界检查点标准输出、`planPreviewCache` 与快速指纹去重、修改名称/描述 `0` 冗余 RPC、5 大弹窗按需懒加载），对步骤实质参数、目标主机选择器与绑定本地脚本实时磁盘 SHA-256 计算规范化指纹（零明文密钥），签发信任后手动运行、Agent 调用与纯 Go 本地时区 Cron 均 **0 弹窗全自动一跑到底**；新机标准流程重构为极简线性 5 步（①验机 → ②隐私验 IP → ③纯 `sing-box` 双协议部署 → ④本机网卡隔离快测 → ⑤合并服务检查装探针与真实新心跳验收 → 交付，步骤 ②/④ 可选一键挂载止损门控），步骤 ⑤ 实施分组式服务端+目标机前置亮灯并彻底废除静默假通过（未配置中枢时提供显式三选一降级：前往配置 / 经确认初始化合格公网主机兜底并排除 NAT 与离线 / 显式跳过并打标 `待装探针`），装完后在超时窗口内验证真实新心跳（收到打标 `探针在线`，超时显式报 `探针待上报` 与全双语排障）；多机执行按单机隔离展开，支持 `RetryFailedHosts`、`RerunFromNode`、`ai.step` 提前结束（`stop_early`）及失败回流 AI 现场诊断。
   - **去假求真直连 6 大原生引擎与所见即所跑预览**：全部 `6` 套官方能力（主机画像、`IPQuality`、`cfsm-agent` 探针安装、纯 `sing-box 1.12+/1.14+` 双协议部署、本机网卡隔离快测、订阅同步发布）与 `4` 套实战模板彻底清除假占位脚本，直连原生探针与订阅生产引擎；`PreviewStepPlan` / `PreviewWorkflowPlan` 与运行共享同一套主机解析和脱敏渲染引擎（本机文件读取严格 `16KiB` 上限与敏感路径拦截）；同时保留 `12` 项底层原语、Copy-on-Insert 自包含步骤与 `4` 类脚本来源（用户手改透明退让并保留 TOCTOU SHA-256、`0600` `.env` 注入与 PEM 安全实时流式日志 `workflow:step_log`）。
4. **节点与订阅中台**：
   - 零外部 Sub-Store 依赖的纯 Go（`gopkg.in/yaml.v3`）三格式订阅解析（Base64/明文 URI 7 协议、Clash/Mihomo YAML、`sing-box` JSON）与指纹差分同步；外部订阅源硬锁「普通 / 下载」档位，手动晋升「严选」强制弹出二次安全确认。
   - **`sing-box 1.12+/1.14+` 与 `Clash/Mihomo (.yaml)` 双格式分级编译器**共享同一套节点池与 L0/L1（含 `process_name`）/L2 分级分流策略，提供确定性四层分流命中测试器（`SimulateRoute`）与发布前三重门禁（严选隔离、本机 `sing-box check -c` / Mihomo 环路与 CSV 防注入校验、100% 脱敏预览）。
   - 复用已纳管公网主机实现 SFTP 原子写入（`.tmp -> 0644 -> .bak -> mv`）、经安全确认的只读托管目录初始化、源站 HTTP `200 OK` + SHA-256 验活、令牌轮换与立即撤销（旧链返回 `404`）、受控本地 `0600` 导出、`sing-box://` 与 `clash://` 客户端直导及本地离线纯 JS SVG 二维码交付。
5. **通用 AI 运维助手与外部服务连接器**：
   - 按需懒加载 `376px` `Ctrl/Cmd+J` 抽屉集成全套 MIT `prompt-kit` 原语、**零 `parse5` 安全 Markdown 引擎（`-38.5%` 体积，完整保留 `<details>`/`<summary>` 折叠卡与零 XSS）**、**7 核心语言预置 + 其余按需异步动态加载的离线 `@shikijs/*`（`-75.1%` 体积 + `150ms` 流式节流）**、`use-stick-to-bottom` 智能贴底、O(1) 轮次记忆化、五态回复生命周期、原子 SQLite FTS5 撤回重发，以及经 Route A `<ConfirmDialog>` 二次确认防误触且原会话无损的「从此分叉」。
   - **防中途断流、运行中排队与原子立即转向发送（AGY 逻辑）**：工具与自动续跑轮次上限提升至 `20` 轮并配无工具总结兜底、Anthropic 默认 `max_tokens: 16384`（预流 400 自动降级 `8192 → 4096`）、`120s` 响应头/流空闲超时与 `5m` 续跑超时、512 槽位终态保护 SSE 与 `ActiveRunID` 重连重挂、`length`/`max_tool_rounds` 截断一键「继续生成」；运行期输入框常开可编辑，空输入呈旋转停止环，按 `Enter` 默认加入单会话 FIFO 队列条（支持编辑/删除/清空/发下一条，仅在干净 `finish` 时自动续发），按 `Ctrl/Cmd+Enter` 或「立即发送」原子触发 `interrupt: true` 保留已输出前半截并立即转向执行。
   - **LLM 令牌经济与前缀缓存**：按已启用能力裁剪系统提示词与精简工具描述（固定样板令牌降低 `52.2%`）、分离静态可缓存前缀与动态锚定 `@` 上下文、支持 Anthropic `cache_control: ephemeral`、`12 KB` 有界工具输出信封（全量保留 `vault://` 句柄与控制字段）、历史工具输出老化衰减及真实 OpenAI/Anthropic 令牌与缓存命中遥测。
   - **`/flow` 双向闭环与 D8 三级审批减负**：Agent 抽屉隐式感知当前流程，输入框严格仅提供唯一斜杠命令 `/flow`（将真实成功工具记录脱敏提纯为待审阅未信任草稿流程），纯自然语言调用 `workflow_update` / `workflow_run` 实时联动并经 `workflow:updated` 刷新界面与失效旧信任；内置对抗级词法/语法 L0 只读 SSH 分类器（严阻 `$VAR`/通配符/参数走私与敏感路径，同步拦截 `sftp_read` 敏感路径）、L0/L1/L2 三级风险分级、`3` 档自主模式（`smart` / `auto_ops` / `strict`）、仅限 L1 单机的 RAM 会话授权（L2 红线永不降级）与同轮多待批自动合并清单。
   - `13` 项细粒度能力开关与 `18` 项跨全模块受控工具覆盖主机（含自动标签只读回显与独立静音设置）、订阅、探针、活剧本编排与执行（含脱敏前置检查与显式跳过透传）、自定义节点及配置补丁；支持五层端口无关本地 Magpie 自动发现、`models.dev` 目录同步与主备降级路由，以及默认关闭、手动开启的「一次学习、永久复用」外部服务连接器（24h 磁盘文档缓存、兼容桌面 TUN Fake-IP 与系统代理的零信任 SSRF 防护、128 槽双维隔离加密内存临时句柄）。
6. **凭据保险箱与全链路脱敏**：Windows DPAPI / 跨平台 Argon2id（`RHK1`）+ AES-256-GCM 加密存储，全链路仅以 `vault://<scope>/<id>` 句柄流转；针对主机、订阅链接、节点凭据、发布令牌、探针写入主密钥与桌面端只读令牌实施严格跨作用域/跨类型隔离与覆盖自包含步骤 `InlineDef` 在内的全表引用防删扫描；内置 **Zero-Alloc 零分配脱敏快路径（`0 B/op`）**、日志总线内部预脱敏防绕过标记、流式滚动脱敏与 Gob 二进制等长安全脱敏。
7. **声明式配置与语义主题引擎**：`~/.routehelm/settings.json` 单一真源，零外部校验库（零 `zod`）的前后端 100% 对齐校验器，支持表单与 JSON 源码双向同步、分级变更 Diff 安全确认、`.spec/tokens.css` 60 项语义令牌「航舵晨光 / Obsidian Charcoal v2」双主题预设、WCAG 对比度审计与脱敏主题切片导入导出。
8. **国际化与多语言引擎**：内置 `zh-CN` / `en-US` 四文件 `1,508/1,508` 严格一致词条（Go 紧凑 JSON 瘦身，`en-US` 独立按需懒加载并经 `rh-locale` 挂载前零中文闪烁预水合）与 `~/.routehelm/locales/*.json` 外部语言包安全回退，支持界面与 AI 回复语言策略分离及全应用 `.mono` 纯 ASCII 约束。
9. **软件自动更新与运行中任务退出保护**：静默定时检查（默认 `notify-only`）、代理/镜像断点续传、生产构建公钥强约束下的 SHA-256 + Ed25519 双重验签与重启前复检、含主密钥可解密预检的一致性快照回滚，以及检测活跃 SSH/SFTP/工作流/待确认会话的三选一防误关保护（含「收起至托盘」）。

---

## 技术栈

- **后端（Pure-Go `CGO_ENABLED=0`）**：Go `1.27.4` · Wails `v3.1.0` · `modernc.org/sqlite v1.62.0` · `github.com/cloudwego/eino v0.9.23` · `gopkg.in/yaml.v3` · `golang.org/x/crypto` · `golang.org/x/sys` · `github.com/pkg/sftp` · `github.com/coder/websocket`
- **前端**：React `19` · TypeScript `5.8` · Vite `7`（esbuild 生产压缩 `dist` `3.59 MB`） · Tailwind CSS `v4.3` · `@base-ui/react ^1.9.0`（`34` 项 Route A 原语） · MIT `prompt-kit` · 零 `parse5` 安全 `streamdown` · `@shikijs/*`（7 核心语言 + 异步按需加载） · `qrcode`（纯 JS SVG） · `@xterm/xterm ^6.0.0`（按需懒加载，零前端拓扑画布与 `parse5` 产物）
- **质量与自动化工具链**：`go test -race` · Vitest `5.1` + Testing Library · ESLint `9`（Route A 封装边界静态门禁） · Playwright 无头 Chromium 12 屏双主题巡检 · Spec 1.2 图谱验证

---

## 仓库目录结构

```text
routehelm/
├── cmd/routehelm/           # 桌面应用、无头 HTTP 桥接与 --probe-hub 统一入口
├── internal/
│   ├── agent/               # AI 助手引擎、LLM 令牌经济与前缀缓存、13 项能力总线、D8 词法只读分类与 /flow 闭环
│   ├── app/                 # 13 个 Wails 服务（188 方法/36 事件）、无头 HTTP/SSE/WS 桥接与系统托盘
│   ├── config/              # settings.json 声明式校验（含 3 档自主模式）、分级风险补丁与路径解析
│   ├── i18n/                # 后端紧凑 JSON 词条（1,508 键）与外部语言包安全回退
│   ├── netsec/              # 兼容桌面 TUN Fake-IP 与系统代理的零信任 SSRF 防护与长连接池
│   ├── probe/               # 并发画像、6 维自动标签、本机网卡探活、IPQuality、1 点增量探针中枢与真实心跳验收
│   ├── ssh/                 # 4 模式 SSH 传输、单飞连接池与 SFTP 复用、PTY 会话池与限流权限客户端
│   ├── store/               # 纯 Go SQLite WAL/FTS5 持久化、Migration v1–v14（6 复合索引）与有界留存清理
│   ├── subscription/        # 三格式解析器、sing-box & Clash/Mihomo 编译器、分流模拟与发布器
│   ├── testfixtures/        # 进程内纯 Go SSH/SFTP、Agent/LLM 与签名更新测试夹具
│   ├── updater/             # 更新清单检查、断点下载、Ed25519+SHA-256 验签与快照回滚
│   ├── vault/               # DPAPI/Argon2id + AES-256-GCM 凭据保险箱与 Zero-Alloc 全链路脱敏
│   └── workflow/            # CloudWeGo Eino 引擎、原生引擎直连、线性 5 步前置检查、TrustDigest 信任制与预览缓存
├── frontend/
│   ├── bindings/            # Wails v3 自动生成的 TypeScript 服务与事件绑定
│   ├── e2e/                 # 独立 Playwright 端到端测试工程
│   ├── scripts/             # Route A UI 边界静态检查脚本
│   └── src/
│       ├── components/      # 34 项 Route A UI 原语（彻底移除废弃前端画布封装）
│       ├── features/        # shell / host / workflow（v6.1 极简活剧本与 5 大懒加载弹窗）/ subscription / agent / settings
│       ├── lib/             # 外部运行时状态库、单例事件总线、懒加载独立预览夹具与 1,508 键词条（en-US 懒加载）
│       └── styles/          # 主题令牌集成与工作台样式
├── build/                   # Windows / macOS / Linux 跨平台打包配置与图标资源
├── scripts/                 # 12 屏双主题自动化视觉巡检脚本（visual-audit.mjs）
├── tests/e2e/               # Go 隔离主目录端到端集成测试套件
├── .spec/                   # Spec 1.2 产品图谱快照、设计令牌（tokens.css）与基线原型
├── Taskfile.yml             # 构建、开发、测试与验证统一任务入口
└── assets.go                # 生产构建内嵌前端静态产物
```

---

## 环境要求与快速开始

### 环境要求
- Go `1.27+`（纯 Go 构建，无需 CGO / GCC）
- Node.js `22+` 与 `npm`
- 可选：[Wails v3 CLI](https://v3.wails.io/)（桌面打包与热重载开发）与 `task`（执行 `Taskfile.yml` 快捷命令）

### 常用开发与构建命令

```bash
# 安装前端依赖
npm --prefix frontend install

# 桌面热重载开发模式
task dev

# 仅构建前端生产产物
npm --prefix frontend run build

# 纯 Go 生产构建（CGO_ENABLED=0）
task build:prod
# 或直接执行：
CGO_ENABLED=0 go build -tags production -o bin/routehelm.exe ./cmd/routehelm

# 桌面完整构建与运行（Wails）
task build
task run
```

### 无头模式与探针中枢模式

```bash
# 无头 HTTP + SSE + WebSocket 模式（自动生成随机 Bearer 令牌）
./bin/routehelm --headless --listen 127.0.0.1:18490 --home-dir /path/to/profile

# 兜底主机独立探针中枢模式（仅监听本地回环，配合受管 Caddy /probe/* 反向代理）
./bin/routehelm --probe-hub --probe-hub-listen 127.0.0.1:19080
```

### 测试、静态门禁与视觉巡检

```bash
# 全量测试（Go -race + 前端边界/Lint/类型/单测/构建）
task test

# 分别运行后端测试、前端单测与静态门禁
task test:go      # go test -race -count=1 ./cmd/... ./internal/...
task test:fe      # npm --prefix frontend run test（Vitest 34 套件 / 228 单测）
task lint         # go vet + 前端 UI 边界 + TypeScript 类型检查 + ESLint

# 自动化 12 屏双主题视觉巡检（隔离临时目录，不触碰真实配置）
task visual-audit

# Spec 1.2 全量图谱验收与 UI 多视口静态检查
task spec:verify  # spec verify --all --json && spec ui-check --entry frontend/dist
```

---

## 安全与零信任设计原则

- **零明文持久化与全链路脱敏**：所有 SSH 密码/私钥、模型密钥、外部连接器密钥、订阅源链接、节点凭据、发布令牌与探针密钥均经本地凭据保险箱加密，以 `vault://` 句柄存储；日志、SSE 流、审批载荷、检查点快照与脱敏预览均强制清洗，写入后主动截断 SQLite 预写日志。
- **跨作用域隔离与引用防删**：订阅链接、节点凭据、发布令牌、探针写入主密钥与桌面端只读令牌严格按作用域和凭据类型校验，阻断越域绑定；删除任何凭据前自动扫描主机、配置、工作流、自定义节点与订阅全表引用。
- **高风险写操作强制安全确认**：所有远程写入、本机脚本执行、节点晋升严选、发布主机初始化、订阅轮换/撤销、高风险配置修改与删除/回滚均通过应用内 `<ConfirmDialog>` 或结构化人工审批确认；脚本与目录包执行实施 SHA-256 固定信任与 TOCTOU 防篡改复检。
- **本地边界与更新完整性**：无头桥接强制逐次随机 Bearer 令牌与本地 Origin 白名单；网络探测与外部连接器统一经零信任 SSRF 校验；正式版本更新强制生产公钥下的 SHA-256 + Ed25519 双重验签与重启前完整性复检。
