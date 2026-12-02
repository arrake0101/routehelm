# RouteHelm

跨平台桌面主机运维工作台、可视化流程编排器、内置节点与订阅中台，以及零信任 AI 运维助手。

基于 **Go 1.27.4 + Wails v3.1.0（纯 Go `CGO_ENABLED=0`）** 与 **React 19 + TypeScript 5.8 + Tailwind CSS v4.3** 构建，所有核心协议（SSH2、SFTP、HTTP/SSE、WebSocket、SQLite WAL/FTS5、双格式代理编译、Ed25519/SHA-256 更新验签）均为原生真实客户端实现，零外部中台依赖、零运行时外链 CDN。

---

## 核心指标概览

| 维度 | 当前基线 |
| --- | --- |
| 产品图谱 | `9` 大业务模块 · `11` 个桌面界面 · `29` 项激活特性（`100%` 自动化验证通过） |
| 桌面与无头契约 | `13` 个类型化后端服务 · `179` 个方法 · `30` 项实时事件（Wails v3 + 无头 Bearer/WS/512 槽位终态保护 SSE 1:1 对齐；剥离符号发布二进制 `26.79 MiB`，较基线缩减 `40.6%`） |
| 数据与目录底座 | `modernc.org/sqlite v1.62.0`（纯 Go 零 CGO、WAL v15、Flow v2 5 张本地状态表、6 组复合索引、FTS5 与有界留存清理），可见 `<DataDir>` 与可清理 `<CacheDir>` 严格分离（CLI/Env 引导文件隔离、首次只读 WAL 迁移） |
| 流程引擎（Flow v2） | **目录即流程（Folder-as-Flow）**纯 Go 线性执行器（零第三方图编排框架），`<DataDir>/flows/<slug>/` 真实多文件脚本目录、纯代码指纹 `codeDigest`、`.rhflow.zip` 便携包、`$RH_SECRETS_FILE` 凭据桥、`sing-box 1.14.3` `AnyTLS + REALITY` 与真实上游 `cf-probe`/`CF-Server-Monitor` 闭环 |
| AI 运维助手 | `13` 项显式能力开关（默认 `11/13`）、`5` 项正交 Flow v2 工具 + 确定性 `/flow` 提纯、全工具统一 `PolicyEngine`、LLM 前缀缓存（`-52.2%` 样板令牌）、20 轮防断流、分叉二次确认、运行中 FIFO 排队与原子立即转向 |
| 前端组件与首屏性能 | `34` 项 Route A 统一封装原语（`@base-ui/react 1.9`，零 `@radix-ui/*`）、压缩 `dist` `3.26 MiB`（`FlowWorkspace` `89.33 KiB`，740px 居中步骤详情与多文件编辑弹窗，零 `xyflow`/`elk`/`parse5`/`rehype-raw`）、冷启动仅加载 `3` 项核心静态资源、外部状态库与托盘隐藏休眠 |
| 国际化与质量门禁 | `zh-CN` / `en-US` 四文件严格对齐 **`1,342`** 词条（`<DataDir>/locales/*.json` + `en-US` 懒加载 + `rh-locale` 零闪烁）、`.mono` 纯 ASCII、`16` 个 Go 核心包 + `tests/e2e` `-race`、`90` 份受限文件门禁、`26` 套件 `177` 条前端单测、`12` 屏双主题视觉回归 |

---

## 九大核心模块

1. **桌面外壳、目录分离与极限瘦身**：`30px` 无框标题栏（含可点击 `<DataDir>` 流程目录胶囊）、`52px ↔ 172px` 可收缩导轨、`100vh` 桌面锁栏、`Ctrl/Cmd+K` 全局命令面板、底部脱敏实时日志条、无头随机 Bearer 与 512 槽位终态保护 SSE 鉴权桥接，以及基于 Wails 原生同步关闭钩子的系统托盘常驻与动态双语托盘菜单；可见 `<DataDir>` 与可清理 `<CacheDir>` 严格隔离（独立 `webview2/` 与连接器缓存、CLI/Env 数据目录覆盖自动隔离 `bootstrap.json` 绝不污染系统配置、支持同目录 `portable.flag`、首次启动确认、自动只读迁移旧 `~/.routehelm` 含非空 `-wal` 与一次性默认官方模板自动实体化、NSIS 卸载默认保留 `data/`）；生产压缩 `dist` 仅 `3.26 MiB`、冷启动首屏仅加载 `3` 项核心静态资源、裁剪发布二进制降至 **`26.79 MiB`**（`-40.6%`）。
2. **主机资产、双模探针中枢与全能工作台**：
   - `232px` 资产树（IPv6 规范化、4 模式 SSH 管理通道策略：系统路由 / SOCKS5·HTTPS 代理 / 防环 3 跳跳板机 / 绑定本机网卡直连、实时在线呼吸态与微负载），并内置 **SQLite v15 双层 6 维主机自动标签体系**（手动标签 100% 不自动覆写，独立自动标签覆盖网络环境 / IP 类型 / 风控等级 / 解锁能力 / 测速档位 / 探针状态，幂等同维覆盖、失效自动摘除、支持概览与编辑浮层一键静音永不复活；侧栏限 `3 + +N` 合并展示并提供按频次动态排序的角色/生效标签筛选条）。
   - 主机概览：统一标签卡（自动标签来源提示、一键静音/恢复与独立手动标签）、并发多路复用与 SSH 连接池复用的快速 POSIX 系统与容器画像（Podman cgroup v2 精确内存 / `systemd`·`OpenRC` / NAT 出口 / `fd91::` DNS 健检）、独立本机网卡直连探活自证、隐私模式 `xykt/IPQuality` 多源风控降级容错与解锁矩阵、按维度原子增量合并、一键「只读验机 (①②)」与直跳 Flow v2 并预选该机的「5 步上线 (①→⑤)」移交。
   - **双模探针中枢与真实上游 `CF-Server-Monitor` 协议闭环**：Cloudflare Worker + Durable Object 优先，未配置时自动回退至指定已纳管公网主机运行纯 Go `--probe-hub`（仅监听 `127.0.0.1` 回环并经安全确认挂载受管 Caddy `/probe/*` 区块与 `/s/*` 零冲突共存）；支持真实上游 `huilang-me/cfsm-agent`（`cf-probe-linux-<arch>` + `checksums.txt` 验签、`cf-probe install` 自动发现与切面板 `-id=""`）及 `CF-Server-Monitor` 实时心跳验收（优先毫秒级 `last_updated` 硬拒 `0`、叠加 `latestReportUpdates`、解析 `ram_used`/`ram_total`、支持 `X-App-Password`/HS256 JWT 登录自动清零、`/api/server?id=<uuid>` 与 `/api/ws` 订阅握手），采用约 `580` 倍精简的 1 点增量帧与稳态 `0` 库写 + `30s` 单事务批量缓存、域分离 HMAC-SHA256 严格读写分权与乱序安全折线环。
   - **SSH PTY 终端与连接池复用**：按 `(hostID, vaultRef)` 单飞拨号与 5 分钟空闲连接池（含原子引用计数防并发误关与 SFTP 客户端复用）；按需点击连接 `@xterm/xterm 6.0`（切机后台保活、断连自动回收内存仅保留 `4 KB` 尾日志）、持久化快捷指令库、双机分屏对比、默认关闭且断开/关分屏自动复位的安全同步广播输入及划选报错送诊。
   - **SFTP 文件管理**：父目录自动创建（保持 `0700`/`0600` 权限）、拖拽上传与分块实时进度条、受限八进制 + 9 位 `chmod` 权限弹窗（拦截 SUID/SGID 与根目录）、带行号与纯 JS 离线 Shiki 语法高亮预览的 `.bak` 自动备份编辑器及保存前 JSON/YAML 语法阻断。
3. **Flow v2「目录即流程（Folder-as-Flow）」与纯 Go 线性执行引擎**：
   - **废除黑盒内置与 Eject，目录即真源**：每条流程即 `<DataDir>/flows/<slug>/` 下的真实可编辑目录（`flow.yaml` + `scripts/**` + `files/**`），首次启动自动实体化默认官方模板（含 5 步上线 `vps-5step-onboarding` 多文件 `scripts/03-deploy-singbox/{run.sh,lib-os.sh,config.json.tmpl}` 部署 `sing-box 1.14.3` `AnyTLS + REALITY` 与 `VLESS + REALITY + Vision`、支持 NAT 公网端口与 `podman` 后台守护回退，以及 `scripts/05-install-probe/run.sh` 真实上游 `cf-probe` 安装），与 AI 新建流程、`.rhflow.zip` 导入流程 100% 同构；仅真实依赖本机网卡/本地库的动作归为 `kind: app`（`app.speedtest_and_register` 自动避开 TUN/虚拟网卡驱动托管 `sing-box` 实测双协议并按协议独立落库节点池、`app.sub_publish`、`app.api_call`），辅以只读 `kind: agent` 与 `kind: local_script`。
   - **纯 Go 线性执行器（零第三方图编排框架）与纯代码指纹 `codeDigest`**：彻底卸载旧图编排依赖，SQLite v15 独立存储 `flow_bindings`/`flow_schedules`/`flow_trust`/`flow_runs`/`flow_run_steps` 与可移植目录彻底解耦；`codeDigest` 覆盖目录全部非 `.rh-undo` 文件并严格排除主机绑定/名称/定时（切换主机零脏态、不失效指纹）；双向桥接支持 `$RH_OUTPUT_FILE` 产出 `6` 类声明式业务效果与 `$RH_SECRETS_FILE`（`0600` 拉取清除加密入库），配合 `yaml.Node` AST 注释无损补丁与 `.rhflow.zip` 脱敏便携导入导出。
   - **极简两栏 + 740px 居中多文件编辑弹窗与原位排障**：`FlowWorkspace` 压缩产物仅 `89.33 KiB`；`208px` 左栏 + 1 行内联静态/动态主机选择弹层 + 直序步骤行（`1 → 2 → 3 → 4 → 5`），点击步骤弹出 740px 居中 Route A `<Dialog>` 多文件编辑器（宽幅不折行代码编辑、绝不挤压步骤流、与右侧 `AI 助手` 抽屉同时打开互不冲突，经 `Vault.ScrubSourceCode` 读写零误损源码），代码改动经一次性行级 Diff 与声明式 `effects` 弹窗审阅签发，步骤行原位展示通过状态、按主机隔离的离线 SVG 二维码及失败恢复条（重试本步/跳过继续/查看脚本/一键交给 AI 助手排障）。
4. **节点与订阅中台**：
   - 零外部 Sub-Store 依赖的纯 Go（`gopkg.in/yaml.v3`）三格式订阅解析（Base64/明文 URI 7 协议、Clash/Mihomo YAML、`sing-box` JSON）与指纹差分同步；外部订阅源硬锁「普通 / 下载」档位，手动晋升「严选」强制弹出二次安全确认。
   - **`sing-box 1.12+/1.14+` 与 `Clash/Mihomo (.yaml)` 双格式分级编译器**共享同一套节点池与 L0/L1（含 `process_name`）/L2 分级分流策略，提供确定性四层分流命中测试器（`SimulateRoute`）与发布前三重门禁（严选隔离、本机 `sing-box check -c` / Mihomo 环路与 CSV 防注入校验、100% 脱敏预览）。
   - 复用已纳管公网主机实现 SFTP 原子写入（`.tmp -> 0644 -> .bak -> mv`）、经安全确认的只读托管目录初始化、源站 HTTP `200 OK` + SHA-256 验活、令牌轮换与立即撤销（旧链返回 `404`）、受控本地 `0600` 导出、`sing-box://` 与 `clash://` 客户端直导及本地离线纯 JS SVG 二维码交付。
5. **通用 AI 运维助手与外部服务连接器**：
   - 按需懒加载 `376px` `Ctrl/Cmd+J` 抽屉集成全套 MIT `prompt-kit` 原语、**零 `parse5` 安全 Markdown 引擎（`-38.5%` 体积，完整保留 `<details>`/`<summary>` 折叠卡与零 XSS）**、**7 核心语言预置 + 其余按需异步动态加载的离线 `@shikijs/*`（`-75.1%` 体积 + `150ms` 流式节流）**、`use-stick-to-bottom` 智能贴底、O(1) 轮次记忆化、五态回复生命周期、原子 SQLite FTS5 撤回重发，以及经 Route A `<ConfirmDialog>` 二次确认防误触且原会话无损的「从此分叉」。
   - **防中途断流、运行中排队与原子立即转向发送（AGY 逻辑）**：工具与自动续跑轮次上限提升至 `20` 轮并配无工具总结兜底、Anthropic 默认 `max_tokens: 16384`（预流 400 自动降级 `8192 → 4096`）、`120s` 响应头/流空闲超时与 `5m` 续跑超时、512 槽位终态保护 SSE 与 `ActiveRunID` 重连重挂、`length`/`max_tool_rounds` 截断一键「继续生成」；运行期输入框常开可编辑，空输入呈旋转停止环，按 `Enter` 默认加入单会话 FIFO 队列条（支持编辑/删除/清空/发下一条，仅在干净 `finish` 时自动续发），按 `Ctrl/Cmd+Enter` 或「立即发送」原子触发 `interrupt: true` 保留已输出前半截并立即转向执行。
   - **LLM 令牌经济与前缀缓存**：按已启用能力裁剪系统提示词与精简工具描述（固定样板令牌降低 `52.2%`）、分离静态可缓存前缀与动态锚定 `@` 上下文、支持 Anthropic `cache_control: ephemeral`、`12 KB` 有界工具输出信封（全量保留 `vault://` 句柄与控制字段）、历史工具输出老化衰减及真实 OpenAI/Anthropic 令牌与缓存命中遥测。
   - **5 项正交 Flow v2 工具、`/flow` 确定性提纯与全工具统一 `PolicyEngine`**：提供 `flow_list`、`flow_inspect`（沙箱目录读取 + `Vault.ScrubSourceAny`）、`flow_upsert`（L0 本地草稿 + `.rh-undo/` 可回滚 + 强制 `origin: agent`）、`flow_run`（L2 行级 Diff 审阅确认）与 `flow_runs_read`，配合 `/flow` 唯一斜杠命令与 `@flow:<slug>` 失败救援接力；所有工具统一接入 `PolicyEngine` 分级门控，强化 L0 词法只读 SSH 分类器（严阻 `awk`/`sed`/`curl -L`/IMDS/`jq env`/`*.env` 与敏感路径，同步拦截 `sftp_read` 敏感路径）、`3` 档自主模式（`smart` / `auto_ops` / `strict`）、智能模式下 L1 首选主按钮翻转（「批准并本会话自动执行此主机」）、仅限 L1 单机的 RAM 会话授权（L2 红线永不降级）与同轮多待批自动合并清单。
   - `13` 项细粒度能力开关覆盖主机（含自动标签与静音隔离）、订阅、探针、Flow v2 目录编排与配置补丁；支持五层端口无关本地 Magpie 自动发现、`models.dev` 目录同步与主备降级路由，以及默认关闭、手动开启的「一次学习、永久复用」外部服务连接器（24h 磁盘文档缓存、兼容桌面 TUN Fake-IP 与系统代理的零信任 SSRF 防护、128 槽双维隔离加密内存临时句柄）。
6. **凭据保险箱与全链路脱敏**：Windows DPAPI / 跨平台 Argon2id（`RHK1`）+ AES-256-GCM 加密存储，全链路仅以 `vault://<scope>/<id>` 句柄流转；针对主机、订阅链接、节点凭据、发布令牌、探针写入主密钥与桌面端只读令牌实施严格跨作用域/跨类型隔离与全表引用防删扫描；内置 **Zero-Alloc 零分配脱敏快路径（`0 B/op`）**、源码安全脱敏 `Vault.ScrubSourceCode`（无损保留 Shell/YAML 模板语法）、JSON 结构感知脱敏 `Vault.ScrubJSON`（保护 `json.Number` 与全库 JSON 列零转义破坏）、`$RH_SECRETS_FILE` `0600` 远端凭据拉取清除入库桥接、日志总线内部预脱敏防绕过标记与流式滚动脱敏。
7. **声明式配置、存储管理与语义主题引擎**：`<DataDir>/settings.json` 单一真源，零外部校验库（零 `zod`）的前后端 100% 对齐校验器，集成 `<DataDir>`/`<CacheDir>`/托管 `sing-box` 状态管理卡与旧 `~/.routehelm` 一键安全导入、表单与 JSON 源码双向同步、分级变更 Diff 安全确认、`.spec/tokens.css` 60 项语义令牌「航舵晨光 / Obsidian Charcoal v2」双主题预设、WCAG 对比度审计与脱敏主题切片导入导出。
8. **国际化与多语言引擎**：内置 `zh-CN` / `en-US` 四文件 `1,342/1,342` 严格一致词条（Go 紧凑 JSON 瘦身，`en-US` 独立按需懒加载并经 `rh-locale` 挂载前零中文闪烁预水合）与 `<DataDir>/locales/*.json` 外部语言包安全回退，支持界面与 AI 回复语言策略分离及全应用 `.mono` 纯 ASCII 约束。
9. **软件自动更新与运行中任务退出保护**：静默定时检查（默认 `notify-only`）、代理/镜像断点续传、生产构建公钥强约束下的 SHA-256 + Ed25519 双重验签与重启前复检、含主密钥可解密预检与 `flows.tar.gz` 原子打包校验的一致性快照回滚，以及检测活跃 SSH/SFTP/流程/待确认会话的三选一防误关保护（含「收起至托盘」）。

---

## 技术栈

- **后端（Pure-Go `CGO_ENABLED=0`）**：Go `1.27.4` · Wails `v3.1.0` · `modernc.org/sqlite v1.62.0` · `gopkg.in/yaml.v3` · `golang.org/x/crypto` · `golang.org/x/sys` · `github.com/pkg/sftp` · `github.com/coder/websocket`（彻底移除外部图编排依赖）
- **前端**：React `19` · TypeScript `5.8` · Vite `7`（esbuild 生产压缩 `dist` `3.26 MiB`） · Tailwind CSS `v4.3` · `@base-ui/react ^1.9.0`（`34` 项 Route A 原语） · MIT `prompt-kit` · 零 `parse5` 安全 `streamdown` · `@shikijs/*`（7 核心语言 + 异步按需加载） · `qrcode`（纯 JS SVG） · `@xterm/xterm ^6.0.0`（按需懒加载，零前端拓扑画布与 `parse5` 产物）
- **质量与自动化工具链**：`go test -race` · Vitest `5.1` + Testing Library · ESLint `9`（Route A 封装边界静态门禁） · Playwright 无头 Chromium 12 屏双主题巡检 · Spec 1.2 图谱验证

---

## 仓库目录结构

```text
routehelm/
├── cmd/routehelm/           # 桌面应用、无头 HTTP 桥接与 --probe-hub 统一入口
├── internal/
│   ├── agent/               # AI 助手引擎、LLM 前缀缓存、全工具统一 PolicyEngine、5 项 Flow v2 工具与 /flow 提纯
│   ├── app/                 # 13 个 Wails 服务（179 方法/30 事件）、无头 HTTP/SSE/WS 桥接与系统托盘
│   ├── config/              # <DataDir>/<CacheDir> 路径分离、settings.json 声明式校验与分级风险补丁
│   ├── flow/                # Flow v2 目录即流程纯 Go 线性执行器、yaml.Node AST、codeDigest、.rhflow.zip 与 6 类效果
│   ├── i18n/                # 后端紧凑 JSON 词条（1,342 键）与外部语言包安全回退
│   ├── netsec/              # 兼容桌面 TUN Fake-IP 与系统代理的零信任 SSRF 防护与长连接池
│   ├── probe/               # 并发画像、6 维自动标签、托管 sing-box 真实快测、IPQuality、真实上游 CFSM 与 1 点增量中枢
│   ├── ssh/                 # 4 模式 SSH 传输、单飞连接池与 SFTP 复用、PTY 会话池与限流权限客户端
│   ├── store/               # 纯 Go SQLite WAL/FTS5 持久化、Migration v1–v15（Flow v2 状态表 + 6 复合索引）与留存清理
│   ├── subscription/        # 三格式解析器、sing-box & Clash/Mihomo 编译器、分流模拟与发布器
│   ├── testfixtures/        # 进程内纯 Go SSH/SFTP、Agent/LLM 与签名更新测试夹具
│   ├── updater/             # 更新清单检查、断点下载、Ed25519+SHA-256 验签与含 flows.tar.gz 快照回滚
│   └── vault/               # DPAPI/Argon2id + AES-256-GCM 凭据保险箱、Zero-Alloc、ScrubSourceCode 与 ScrubJSON 脱敏
├── frontend/
│   ├── bindings/            # Wails v3 自动生成的 TypeScript 服务与事件绑定
│   ├── e2e/                 # 独立 Playwright 端到端测试工程
│   ├── scripts/             # Route A UI 边界静态检查脚本
│   └── src/
│       ├── components/      # 34 项 Route A UI 原语（彻底移除废弃前端画布封装）
│       ├── features/        # shell / host / flow（Flow v2 极简 2 栏+740px 居中编辑弹窗）/ subscription / agent / settings
│       ├── lib/             # 外部运行时状态库、单例事件总线、懒加载独立预览与 1,342 键词条（en-US 懒加载）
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
task test:fe      # npm --prefix frontend run test（Vitest 26 套件 / 177 单测）
task lint         # go vet + 前端 UI 边界 + TypeScript 类型检查 + ESLint

# 自动化 12 屏双主题视觉巡检（隔离临时目录，不触碰真实配置）
task visual-audit

# Spec 1.2 全量图谱验收与 UI 多视口静态检查
task spec:verify  # spec verify --all --json && spec ui-check --entry frontend/dist
```

---

## 安全与零信任设计原则

- **零明文持久化与全链路脱敏**：所有 SSH 密码/私钥、模型密钥、外部连接器密钥、订阅源链接、节点凭据、发布令牌与探针密钥均经本地凭据保险箱加密，以 `vault://` 句柄存储；日志、SSE 流、审批载荷、检查点快照与脱敏预览均强制清洗，写入后主动截断 SQLite 预写日志。
- **跨作用域隔离与引用防删**：订阅链接、节点凭据、发布令牌、探针写入主密钥与桌面端只读令牌严格按作用域和凭据类型校验，阻断越域绑定；删除任何凭据前自动扫描主机、配置、流程与订阅全表引用。
- **高风险写操作强制安全确认**：所有远程写入、本机脚本执行、节点晋升严选、发布主机初始化、订阅轮换/撤销、高风险配置修改与删除/回滚均通过应用内 `<ConfirmDialog>` 或统一 `PolicyEngine` 结构化审批确认；流程目录实施全目录纯代码指纹 `codeDigest`、一次性行级 Diff 审阅与 TOCTOU 防篡改复检。
- **本地边界与更新完整性**：无头桥接强制逐次随机 Bearer 令牌与本地 Origin 白名单；网络探测与外部连接器统一经零信任 SSRF 校验；正式版本更新强制生产公钥下的 SHA-256 + Ed25519 双重验签与重启前完整性复检。
