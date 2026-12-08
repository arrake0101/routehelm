# 交付面向实际使用的 RouteHelm v1 跨平台桌面主机运维工作台与可视化流程编排器

> 形态：`desktop`（Go + Wails v3.1（14服务/38注册事件含setup:updated与托盘/纯Go零CGO SQLite WAL）+ 纯Go线性目录即流程引擎 + 模块化Agent能力总线/会话管理/前端领域桥接 + 内置连接器与/init配置收件箱 + 订阅节点编排与Cloudflare Workers单链UA自适应发布 + 本机代理内置快照解耦更新；React 19 + TS 5.8 + Vite 7 + @base-ui/react 1.9（34项Route A统一封装）+ 统一PolicyEngine三级风险总线 + 2,213项1:1双语键） ｜ 本波必做进度：`33/35` 已落地 ｜ 状态真源：`.spec/state.db`

## 总纲 · 技术底座与不做边界

- **核心目标**：交付面向实际使用的 RouteHelm v1 跨平台桌面主机运维工作台与可视化流程编排器
- **技术底座与约束**：Go + Wails v3.1（14服务/38注册事件含setup:updated与托盘/纯Go零CGO SQLite WAL）+ 纯Go线性目录即流程引擎 + 模块化Agent能力总线/会话管理/前端领域桥接 + 内置连接器与/init配置收件箱 + 订阅节点编排与Cloudflare Workers单链UA自适应发布 + 本机代理内置快照解耦更新；React 19 + TS 5.8 + Vite 7 + @base-ui/react 1.9（34项Route A统一封装）+ 统一PolicyEngine三级风险总线 + 2,213项1:1双语键
- **明确不做边界（Non-Goals）**：
  - 不做外部 Agent CLI 网关（Codex/AGY/Claude Code）
  - 不做第三方外部 Sub-Store 后端、多租户 SaaS 或外部云数据库
  - 不用假数据或桩实现替代真实协议客户端

## 界面 · 界面空间契约（S1–S13）

### S1 全局桌面外壳、导航导轨、代理状态胶囊与命令面板 `[S_SHELL]`
- **界面职责**：基于 Wails v3.1.0 与无头随机 Bearer/WS/512 槽位终态保护 SSE 桥接，承载 30px 标题栏（含可点击 <DataDir> 目录胶囊与 TitlebarProxyChip 本机代理状态胶囊）、52px↔172px 导轨（含独立一级「本机代理」入口）、系统托盘（含本机代理启停/系统代理开关/模式切换联动）、100vh 锁栏、⌘K 命令面板、底部日志条、Agent 只读 proxy_status_read 诊断工具接入、外部状态库+隐藏休眠及 34 项 Route A 原语
- **空间布局**：桌面 >1024px 严格锁定 100vh：30px 顶栏（含 TitlebarProxyChip 与 DataDir 胶囊）+ 52px/172px 左导轨（含独立一级本机代理入口）+ 独立滚动自适应主区 + 32px/186px 常驻底部实时日志条 + 系统托盘代理联动菜单
- **参考原型**：`.spec/prototypes/shell/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：4.1、4.2、4.3、4.4、9.5

### S2 全局可折叠 Agent 抽屉、能力就地弹窗与会话历史 `[S_AGENT_DRAWER]`
- **界面职责**：按需懒加载 376px ⌘J 抽屉（与 740px 步骤详情弹窗无冲突共存）：MIT prompt-kit 原语（34 项 Route A）、零 parse5 安全 Markdown、7 语言异步 Shiki、20 轮防断流与截断继续生成、分叉二次确认、运行中常开输入框（旋转停止环 + FIFO 队列 + 原子立即发送）、5 项 Flow v2 工具、@flow:<slug> 排障横幅、唯一 /flow、统一 PolicyEngine 与 L1 首选按钮翻转
- **空间布局**：40px 单行顶栏（含内联标题编辑）+ 隐式当前流程感知条 + 智能贴底五态防水平溢出对话/历史流（含折叠 Reasoning/Tool 行、三键操作栏配分叉确认弹窗、截断继续生成横幅、D8 单条与合并审批卡、/flow 审阅卡、内联凭据卡）+ 紧凑 FIFO 队列条 + 浮动常开 PromptInput（旋转停止环、加入队列/立即发送、仅 /flow 提示、3 档自主模式与 13 项能力弹窗）
- **参考原型**：`.spec/prototypes/agent-drawer/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：1.1、1.2、1.3、1.4、1.5、1.6、1.7、1.8

### S3 主机列表树与单机四页签运维工作台 `[S_HOST_WORKSPACE]`
- **界面职责**：承载 232px 紧凑主机树（实时 WS 微负载、手动+6 维自动标签限 3+N 与动态频次筛选条）与四页签工作区：概览含统一标签卡（一键静音/恢复）、快捷流水线栏（5 步上线直跳 Flow v2 并预选该机零弹窗）、托管 sing-box 真实快测、真实上游 CFSM 探针折线、本机网卡直连自证、增强画像与 IPQuality；按需 SSH 终端；SFTP 与单机日志
- **空间布局**：232px 独立滚动左资产树（含实时在线呼吸绿灯与微负载）+ 居中四页签单机工作区（概览含快捷流水线栏、实时速率/配额告警与三网纯 SVG 折线、直连探活与 SSH 双卡、增强画像与 IPQuality）+ 可选 376px 右侧 Agent 抽屉
- **参考原型**：`.spec/prototypes/host-workspace/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：6.1、6.2、6.3、6.4、4.4、6.5

### S4 新增与编辑主机浮层（直接加密入库 / AI 智能解析引导 / 凭据轮换） `[S_HOST_ADD_MODAL]`
- **界面职责**：新增主机直达手动表单（IPv6 规范化、共享密钥输入、4 模式 SSH 管理通道策略与控制台备注）并内置 AI 智能解析引导；编辑主机浮层支持清空可选字段、6 维自动标签一键静音/恢复（与手动标签 100% 隔离且并发保存绝不覆写自动标签）、切换或轮换凭据、保存期跳板环路校验，并在地址/凭据或通道变更时按需重置或重探
- **空间布局**：居中新增/编辑主机模态对话框（顶部 AI 智能解析引导横幅 + 元数据表单 + 4 模式 SSH 管理通道策略与控制台备注 + 保险箱凭据模式选择 + 即时入库操作栏）
- **参考原型**：`.spec/prototypes/host-add-modal/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：5.1、6.1、1.4

### S5 Flow v2 极简两栏活剧本、740px 居中多文件编辑弹窗与行级信任 Diff `[S_WORKFLOW_CANVAS]`
- **界面职责**：极简 2 栏（208px 我的流程 + 1 行内联主机条与直序步骤流 1→2→3→4→5，零 Eject 按钮、切主机即刻保存零脏态且不变 codeDigest）+ 按需 740px 居中 Route A 步骤详情与多文件编辑弹窗（宽幅不折行源码编辑、不挤压步骤流、与右侧 AI 抽屉无冲突共存、Vault.ScrubSourceCode 无损保存）+ 一次性行级 Diff 与业务效果信任弹窗及原位失败恢复条
- **空间布局**：44px 单行顶栏（折叠左栏 | 标题 | 可点击 DataDir 胶囊 | 代码信任态 | 定时 | 记录 | 运行/审阅并运行 | AI 助手）+ 208px 我的流程左栏 + 居中主区（1 行内联主机条与静态/动态弹层 + 直序步骤行含原位成功/失败恢复条）+ 按需 740px 居中步骤详情与多文件编辑弹窗 / 一次性行级 Diff 信任弹窗 / .rhflow.zip 导入导出
- **参考原型**：`.spec/prototypes/workflow-canvas/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：8.2、8.3、8.4、4.4、8.5

### S6 Flow v2 我的流程左栏、目录模板实体化与便携包导入导出 `[S_WORKFLOW_HUB]`
- **界面职责**：收敛为 208px 极简「我的流程」左栏、官方模板实体化向导与便携包入口：首次启动自动实体化默认官方模板（vps-5step-onboarding 与 read-only-inspect）至 <DataDir>/flows/<slug>/ 普通目录，与 AI 新建和 .rhflow.zip 导入流程 100% 同构；支持脱敏便携导入导出（导入默认未信任）、旧 SQLite 流程迁移及本地 SQLite v15 Cron 定时调度
- **空间布局**：208px 可折叠左栏（搜索 + + 新建/导入 .rhflow.zip + 我的流程目录列表与状态徽章）+ 顶栏磁盘目录检查器 / 本地定时调度设置弹窗
- **参考原型**：`.spec/prototypes/workflow-hub/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：8.1、8.2、8.5

### S7 设置 · 外观与主题（表单/草稿预览/对比度） `[S_SETTINGS_APPEARANCE]`
- **界面职责**：配置浅色航舵晨光与暗色 obsidian-charcoal-v2 主题预设色板、本地化密度与圆角下拉、主题切片安全导入导出及 WCAG 对比度审计
- **空间布局**：204px 设置子导航 + 草稿预览横幅 + 零重叠外观控件网格与终端实时预览
- **参考原型**：`.spec/prototypes/settings-appearance/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：3.1、3.2、4.4

### S8 设置 · 模型路由、Agent 能力开关与外部服务连接器 `[S_SETTINGS_AGENT]`
- **界面职责**：管理五层端口无关智能本地 Magpie 发现（状态、来源与纯 ASCII 版本徽章）、默认 8 项紧凑折叠与 220px 有界展开的 models.dev 目录、支持增删改启停的模型提供商与主备降级路由表、13 项显式能力开关（含订阅读取与受控管理，默认 11/13），以及含文档地址、绑定技能与已学习接口清单的「外部服务连接器」CRUD 页签
- **空间布局**：204px 设置子导航 + 不折行模型提供商路由表与可折叠有界 models.dev 目录 + 13 项显式能力开关网格 + 含已学习接口与绑定技能展示的外部服务连接器 CRUD 管理页签
- **参考原型**：`.spec/prototypes/settings-agent/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：1.1、1.2、1.6、1.7、1.8

### S9 设置 · 凭据保险箱与 settings.json 源码 `[S_SETTINGS_VAULT]`
- **界面职责**：管理凭据保险箱 AES-256 句柄台账（含主机、模型、连接器与工作流全局引用检查、真实「轮换凭据」安全弹窗、统一删除确认弹窗与全本地化类型标签），并支持实时双向编辑带防裁切人工确认 Diff 弹窗的 settings.json 源码
- **空间布局**：204px 设置子导航 + 左右双栏（凭据保险箱台账表 | settings.json 实时校验编辑器）
- **参考原型**：`.spec/prototypes/settings-vault/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：5.1、3.1、1.7

### S10 设置 · 通用、存储目录、本机代理与内核、多语言、更新与探针中枢 `[S_SETTINGS_GENERAL]`
- **界面职责**：管理全本地化界面与 Agent 双语言策略（外部语言包重载）、可见数据目录 <DataDir> / 可清理缓存目录 <CacheDir>、独立「本机代理与内核」（localProxy）子页签（整合托管 sing-box 五级查找来源与 SHA-256 校验下载/镜像/取消/本地导入/缓存清理卡、Mixed 默认 127.0.0.1:7897 端口/局域网共享/自动恢复/绕过列表及二期预留置灰 TUN 开关卡）、关闭最小化至系统托盘、默认 notify-only 软件更新器及快照回滚，并承载「探针中枢」设置页签
- **空间布局**：204px 设置子导航 + 通用与存储目录卡 + 本机代理与内核子页签（托管内核管理卡 + 代理参数与防断网守护卡）+ i18n 双语言策略卡 + 软件自动更新与快照回滚卡 + 探针中枢双模部署页签
- **参考原型**：`.spec/prototypes/settings-general/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：2.1、7.1、7.2、6.5、9.4、9.5

### S11 节点与订阅四标签工作台（节点池 / 订阅源 / 分流策略 / 发布与二维码） `[S_SUBSCRIPTION_HUB]`
- **界面职责**：一级导航「节点与订阅」100vh 纯净四标签工作台：节点池（零连接器按钮干扰，支持 HTTP/SOCKS5 静态住宅导入、共用「中转」策略组跳板、明文直连防泄漏守卫、主协议星标、自建主机跳转与严选二次确认）、外部订阅源（密钥输入框与普通/下载安全锁定、差分同步）、五卡分流策略（双轨 DNS+出口命中测试器、可配置策略组含共用「中转」组、V4 DNS/IP 解析策略、可折叠 ToDesk/会议/镜像/AI 权重剥离场景优化、L1 自定义规则与折叠 JSONC）及发布与二维码（双格式 SFTP 发布、非阻塞按需「实测连通性」、clash:// 直导与离线 SVG 二维码）
- **空间布局**：顶部纯净四标签栏（节点池 | 外部订阅源 | 分流策略 | 发布与二维码，无顶栏浮空跳板框）+ 100vh 独立滚动内容区（左右分栏五卡分流策略/发布工作区 + 右侧脱敏交付卡、按需实测连通性、离线 SVG 二维码与发布历史）
- **参考原型**：`.spec/prototypes/subscription-v2/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：4.4、9.1、9.2、9.3、9.7

### S12 本机代理独立客户端工作台（对齐官方 SFW 启停动态视图：停机 仪表/日志/工具 ↔ 运行 概述/组/连接/规则/日志/工具） `[S_PROXY_CLIENT]`
- **界面职责**：左侧主导轨独立一级模块「本机代理」：对齐官方 SFW (sing-box-dashboard) 启停动态状态机与极简双栏留白风格——停机态仅展示 仪表 / 日志 / 工具、顶部正方形纯图标 [ ▶ ] 按钮与单张「配置」卡片；运行态按真实 sing-box 内核状态动态揭示 概述 / 组（有策略组时）/ 连接 / 规则 / 日志 / 工具、顶部 [ HH:MM:SS ■ ] 启停胶囊与「仪表项目」卡片自定义入口，支持配置驱动模式热切（Rule / Global / Direct 及自定义 clash_mode）、本地与远程 URL 自动更新配置管理、策略组折叠彩色延迟点阵摘要及 RFC 5389 STUN 检测；全部内核与代理静态参数统一归口全局「设置 -> 本机代理与内核」
- **空间布局**：左 192px SFW 动态子导航栏（停机：仪表 | 日志 | 工具；运行：概述 | 组[hasGroups] | 连接 | 规则 | 日志 | 工具 + 底部防自环保护徽章）+ 右侧 44px 启停与「仪表项目」/快捷操作顶栏 + 居中宽幅呼吸感圆角卡片工作区（支持容器查询窄视口自适应）
- **参考原型**：`.spec/prototypes/proxy-client/default.html`
- **承载需求**：4.4、9.2、9.4、9.5

### S13 统一「测速与线路」左右双列工作台（左列：1:1 speed.skk.moe 节点测速 ｜ 右列：真实去回程线路检测与 AI 诊断） `[S_SPEEDTEST_BENCH]`
- **界面职责**：左侧主导轨单一一级模块「测速与线路」：顶部统一目标与三子页（实时双列工作台 / 定时测速计划 / 历史与晚高峰日志）切换，主工作区采用左右并排双列分栏——左列承载已就绪代理节点（自建协议节点、外部订阅节点、带前置跳板链的静态住宅出口）的 1:1 speed.skk.moe 单线程默认测速、全局网卡互斥单飞排队、40x 50ms 延迟序列与 100ms 稳态吞吐曲线；右列同屏并排承载零大流量（<50 KB）本机物理网卡去程与远端只读 SSH 回程逐跳探测（原生支持尚未建节点的新购裸机主机先验线路）、骨干网 ASN 定级、CoPP 假丢包剥离、家庭宽带 IP 末段脱敏与一键 AI 三段式线路诊断；并与右侧 376px Agent 抽屉实时测速及路由气泡双向联动。
- **空间布局**：顶部统一目标筛选与三子页导航条 + 主工作区左右 1:1 并排双列（左列：节点基准测速 ｜ 右列：真实去回程线路检测）
- **参考原型**：`.spec/prototypes/speedtest-v2/default.html`
- **承载需求**：6.2、4.4、9.4、9.6、6.6

## 功能模块与详细规格

### 1. 通用 Agent 底座与能力总线 `[M_AGENT]`

五层 Magpie 发现、LLM 前缀缓存（-52.2% 令牌/20 轮防断流/截断继续生成）、分叉确认与运行中 FIFO 排队/原子立即发送、5 项正交 Flow v2 工具 + 确定性 /flow 提纯 + @flow:<slug> 排障、ScrubJSON/ScrubSourceAny 防消息结构损坏与异常回退纯文本、全工具统一 PolicyEngine（L0 禁 awk/sed/curl -L/jq env 与 L1 首选按钮翻转）、懒加载抽屉与异步 Shiki

#### 1.1 13 项显式能力开关与全工具统一 PolicyEngine 三级风险总线
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_AGENT_CAPABILITIES`

提供 13 项显式能力开关（默认开启 11/13，`sftpTransfer` 与手动开启型 `apiConnectors` 默认关闭）、D8 三级风险与审批减负总线（词法/语法级 L0 只读 SSH 分类器、L0/L1/L2 三级风险分级、3 档自主模式 `smart`/`auto_ops`/`strict`、仅限 L1 单机的 RAM 会话授权、L2 红线永不降级与同轮多待批自动合并）、原子化认领守卫与常驻只读 `read_skill`。

### 业务场景与交互流程
- 用户可在 Agent 抽屉底部「权限 X/13」就地弹窗或「设置 · 模型与能力」页面逐项启停全部 13 项能力：界面导航（`uiNav`）、配置补丁（`settingsPatch`）、读取主机信息（`vpsRead`）、创建与管理主机（`vpsManage`）、安全凭据录入（`vaultInput`）、日志检索（`logSearch`）、流程草稿编排（`workflowEdit`）、流程调度执行（`workflowDispatch`）、读取节点与订阅（`subscriptionRead`）、管理与发布订阅（`subscriptionManage`）、SSH 命令执行（`sshExec`）、SFTP 文件传输（`sftpTransfer`，默认关闭）以及外部服务连接器（`apiConnectors`，手动开启且默认关闭）。
- 当存在用户已保存技能时，系统向模型提供轻量技能索引，Agent 无需额外开关即可按需调用只读 `read_skill` 工具加载完整技能指南；在开启流程能力后开放 5 项正交 Flow v2 工具：只读 `flow_list` / `flow_inspect` / `flow_runs_read`、L0 本地草稿写入 `flow_upsert`（保留 `.rh-undo/` 可回滚、强制标记 `origin: agent` 且拦截明文密钥），以及 L2 强制行级 Diff 确认的 `flow_run`；流程内嵌只读 `kind: agent` 判定严格收敛至只读工具子集。

### 核心设计机制
- **全工具统一 `PolicyEngine` 与强化 L0 词法只读分类器**：所有跨模块工具（主机/SSH/SFTP/订阅/探针/流程/连接器/配置）统一收敛至单一 `PolicyEngine` 分级门控；对抗级词法只读 SSH 分类器在放行常见只读排查的同时，严密阻断 `awk`/`sed`、带重定向的 `curl -L`/`--location`（防 302 跳转 IMDS SSRF）及 URL 花括号/方括号通配、`jq` 进程环境导出（`env`/`$ENV` 与文件读取参数，保留 `.env` 字段查询）、双引号内 `$VAR` 渗出、目录段/隐藏文件通配符、短参数与 `--`/子命令走私、超限 `ping` 以及敏感路径读取（含 `*.env` 后缀如 `/etc/cfsm-agent/agent.env`、`/etc/shadow`、`/root/.ssh/*`、`*.pem`、`vault.key` 等），且 `sftp_read` 同步强拦截敏感路径；L2 红线检测前置执行并支持多行、引号/反斜杠去混淆与包装器拆解。
- **3 档自主模式、L1 智能模式首选按钮翻转与同轮合并**：支持 `smart`（默认）、`auto_ops` 与 `strict` 三档；仅允许对 L1 单机操作授予进程内存级 `(sessionID, hostID, "l1_ops")` 会话放行（绝不写入磁盘），在 `smart` 模式下将 L1 确认卡首选主按钮翻转为「批准并本会话自动执行此主机」进一步消除重复点击疲劳；在 `strict` 模式、全部 L2 红线（含未信任 `flow_run` 行级 Diff、删机/破坏命令/安全配置修改/轮换令牌/连接器写操作等，`canGrantSessionHost == false`）及含 L2 的批量批准中严格禁止授予会话放行；同轮 `>= 2` 项待批自动合并为单一清单经 `ApproveHITLWithScope`/`ApproveHITLBatch`/`RejectHITLBatch` 原子兑现。
- 审批执行（`ApproveHITL`）、内联凭据提交（`ResolveSecretInput`）与多机单台重试（`RetryHost`）均在 SQLite 事务内执行原子认领守卫（`ClaimHITLRequest`/`ClaimSecretPrompt`）并在执行瞬间二次复核对应能力开关状态，彻底消除并发双击重复执行与关闭能力后重放旧审批卡片的越权风险。

### 确定性验收规则与异常边界
1. 默认初始化与旧版配置兼容加载后活跃能力为 `11/13`；关闭任意能力后不仅工具注册表即时剔除对应工具，连此前挂起的旧审批卡、凭据卡或单机重试请求在二次复核时亦被拒绝；并发提交同一审批或凭据请求仅允许一次原子认领成功。
2. `read_skill` 严格限制 64 KiB 与目录边界；统一 `PolicyEngine` 与词法分类器 100% 拦截 `awk`/`sed`/`curl -L`/IMDS/`jq env`/`*.env` 等全部 L0 绕过、混淆 L2 红线与 `sftp_read` 敏感路径；`strict` 模式、L2 项及批量批准含 L2 项绝不泄漏会话授权；Agent 企图自启 `apiConnectors` 或篡改自主级别被硬拦截。

### v1.1.0 与 v2 架构演进补充
- 按业务域同包拆解能力总线与工具执行器（主机、SSH/SFTP、探针、流程、本机代理、订阅/分流、连接器、系统与 HITL），消除历史阶段命名，保持全部工具名、权限门禁与三级风险语义零漂移。
- Cloudflare 探针面板部署同时接受 `vault://probe/` 与 `vault://connector/` 凭据句柄，复用内置连接器凭据无需重复录入。

#### 1.2 端口无关智能本地 Magpie 发现、models.dev 同步与主备降级路由
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1、5.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_AGENT_PROVIDERS`

启动时通过五层端口无关智能发现引擎自动定位任意端口运行的本地 Magpie 服务（零硬编码盘符、零黑框闪烁、先指纹校验后鉴权），展示透明的发现来源与版本徽章，并提供紧凑可折叠、有界滚动且支持全量即时检索的 models.dev 目录同步与主备降级路由。

### 业务场景与交互流程
- 应用启动或点击「重新探测」时，无论本地 Magpie 监听在默认端口还是任意自定义/临时端口，系统均按五层优先级自动发现并拉取模型列表；在「设置 · 模型与 AI 助手」清晰呈现连接状态徽章、本地化非等宽发现来源徽章（绝不泄漏原始枚举键）与纯 ASCII 等宽版本徽章（如 `v0.1.5106`），在窄宽及展开 376px 抽屉时优雅折行零重叠。
- models.dev 目录区域采用本地化来源说明（在线同步 / 本地缓存 / 内置目录，零原始英文 `cache`/`seed` 裸露），未搜索且未展开时默认仅紧凑展示前 8 个提供商（1–2 行，避免数百个提供商铺满页面），并提供「展开其余 N 个提供商 / 收起列表」切换按钮；点击展开后全部提供商收纳于 `220px` 高的有界内部滚动容器中不撑破 100vh 设置页，搜索框即便在折叠态也即时检索全部 300+ 提供商并在零命中时给出本地化空状态，清空搜索自动恢复 8 项紧凑预览。
- 支持对模型提供商执行新增/编辑/启停与经 `<ConfirmDialog>` 确认的删除操作，并分别配置主对话、备用降级与低成本后台巡检模型（`patrol`）；抽屉模型选择器未手动覆盖时自动保留后端 `fallbackRoute` 优先级降级，手动切换后持久化锁定至当前会话。

### 核心设计机制
- **五层端口无关发现级联**：1）显式配置/环境层（`ROUTEHELM_MAGPIE_URL` > 用户自定义端点 > `MAGPIE_URL`/`MAGPIE_ADDR`/`MAGPIE_PORT`）；2）动态元数据层（跨任意盘符自动扫描 `MAGPIE_DATA_DIR`、`MAGPIE_HOME`、运行中 `magpie*` 进程可执行目录、`SCOOP`/`SCOOP_GLOBAL`、`LookPath("magpie")` 符号链接与 Windows Scoop `.shim` 解析及 OS 标准配置目录中的 `gateway.json`/`config.json`）；3）本机活跃进程监听探测层（Windows 纯 Go 经 `golang.org/x/sys` 调用 Win32 `GetExtendedTcpTable` 与 `QueryFullProcessImageNameW` 实现无子进程、无黑框 `<20ms` 枚举，Unix 经 Linux `/proc` 与限时 macOS `lsof` 枚举，精确提取 `magpie*` 进程的回环/通配任意端口监听并排除非回环局域网绑定）；4）有界只读 CLI 兜底层（Windows 隐藏窗口限时查询）；5）最终默认 `3425` 兜底层（仅在前四层无结果时为 Docker/WSL2 端口转发兜底，废除盲目猜测历史端口）。
- **先指纹校验后鉴权与同源重定向防护**：探测客户端首先无鉴权请求 `GET /` 验证 `{"name":"magpie"}` 身份并提取 `version` 与 `pid`，仅在确认真实 Magpie 身份（或显式用户固定端点）后才附带凭据保险箱令牌；全部非固定且非活跃进程确认的候选（`metadata`/`cli`/`fallback`）均强制验证根路径身份以防陈旧配置指向已被其他服务复用的端口；探测客户端强制执行 3 跳上限、严格同源拦截（阻断跨主机重定向伪造）、重定向敏感头剥离及本地回环绕过系统代理。
- **传输超时、降级一致性与有界目录呈现**：远端提供商端点拒绝内嵌 `user:pass@` URL 凭据；双协议（`openai-compat` / `anthropic-compat`）SSE 与工具调用 LLM HTTP 客户端升级为 **120s 响应头与流式分片空闲超时**（取消固定总时长误杀长推理），Anthropic 端点默认输出上限提升至 `16384` 并支持预流 HTTP `400` 自动降级重试（`16384 → 8192 → 4096`，严格仅限首包前防重复吐字），同时在流结束时严密校验 `finish_reason`/`stop_reason` 拦截代理空流静默丢包并透传 `length` 截断标记；一旦上游吐出首个流式增量（post-delta）或用户显式锁定模型，严禁中途静默切换模型拼接答复；结构化提取统一走低成本 `patrol` 槽位；前端目录列表在展开态与宽泛搜索结果态统一限定于 `220px` 内部滚动容器并严格保持 `.mono` 纯 ASCII。

### 确定性验收规则与异常边界
1. 在本地 Magpie 运行于任意非默认临时端口、经 `MAGPIE_DATA_DIR`/`gateway.json` 或 Scoop `.shim` 部署时，不依赖默认端口号即可通过 `metadata` 或 `process` 层自动发现并展示来源与纯 ASCII 版本号；面对 300+ 提供商的 models.dev 缓存目录时默认仅展示 8 项紧凑预览、点击展开在 `220px` 有界滚动区内展示全量并可切回收起、折叠态搜索可直达第 300+ 项并在清空后恢复紧凑态，全程零 100vh 溢出与零 `.mono` 中文混排。
2. 探测遇到伪造重定向、陈旧配置文件指向的无关 OpenAI 服务或非 Magpie 端口时立即拒绝，发往非 Magpie 服务的 Bearer 凭据数与跨主机跳转请求数严格为 `0`；主端点首包前报错自动降级备用端点，首包后中断绝不跨模型拼接答复。

#### 1.3 四类自动来源会话管理、标题重命名、原子撤回重发与分叉压缩
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.2 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_AGENT_SESSIONS`

按手动对话、定时日志报告、异常自动诊断与多机批量操作自动归类持久化会话，支持双通道实时重命名、真实 `@` 上下文水合、`vault://` 句柄跨轮保留、会话模型切换持久化、原子撤回重发（同步截断后续全部历史与清理孤儿状态）及安全分叉与严格边界约束的增量折叠压缩。

### 业务场景与交互流程
- 用户可在 Agent 抽屉顶栏点击编辑图标或双击标题直接内联修改当前会话名称，模型亦可在对话中调用 `session_rename` 自动归纳重命名；在会话中途切换模型后新模型绑定同步持久化于该会话。
- 输入 `@host`、`@settings` 或 `@workflow` 挂载上下文胶囊发送后，后端实时水合对应主机画像、配置摘要或工作流结构供模型精准诊断；点击任意已完成回复或用户气泡的「撤回重发」可将当轮提问与 `@` 上下文完整放回输入框编辑重发，并彻底清除当轮及之后全部后续对话；点击「从此分叉」弹出 Route A `<ConfirmDialog>` 二次确认（展示目标消息摘要、保留与截断条数及不修改原会话的清晰说明，并强绑定当前会话防串台），确认后派生独立分支而不改动原会话；切换「会话历史」支持四类筛选、归档恢复、导出与长上下文压缩。

### 核心设计机制
- 底层基于 **SQLite WAL v14**（`modernc.org/sqlite v1.62.0`、Pure-Go 零 CGO、6 复合索引、`FTS5` 全文索引与有界留存清理且严格保护待确认/待录入凭据运行）持久化消息与分片；统一 `RenameSession` 服务对标题执行空白清理、控制字符折叠、凭据脱敏、空值拒绝与 80 字符截断并同步更新 `FTS5` 索引及 `agent:session_updated` 事件；跨轮消息组装实施 **LLM 令牌经济与前缀缓存优化**：按已启用能力动态裁剪系统提示词与精简工具描述（固定请求样板令牌降低 `52.2%`），将 100% 静态可缓存系统前缀与动态锚定 `@` 上下文分离并为 Anthropic 端点精准挂载 `cache_control: ephemeral`（自动跳过空白文本块防 HTTP 400 且省略空系统块），工具输出严格限幅 `12 KB` 有界信封（全量扫描保留全部 `vault://` 句柄并提炼顶层控制字段 `ok`/`error`/`status`/`runId`/`hostId`/`workflowId`），历史轮次旧工具结果按轮龄自动衰减压缩，并持久化记录真实 OpenAI/Anthropic 输入输出令牌与缓存命中遥测。
- `RewindSession` 与 `RetryFromMessageID` 均通过单事务 `TruncateChatMessagesFromSeq` 原子截断目标及后续消息：同步清理被删消息的全文检索记录（完整保留会话标题索引行）、取消孤立的待确认卡片/待录入凭据卡与挂起运行态、重置失效的压缩摘要并将受影响幸存消息恢复为未压缩态、精准驱逐仅属于被截断轮次的临时凭据句柄（保留幸存轮次句柄），并拒绝向正在流式运行的会话执行撤回或重试（返回 `409 session_busy`）。
- `ForkChatSession` 分叉时冻结未完结的挂起确认/凭据卡片并继承既有压缩摘要；`SessionDetail.ActiveRunID` 支持刷新或 SSE 重连后无缝重新挂载运行态；工具调用与审批后自动续跑轮次上限由 `6` 提升至 **`20`** 并在达上限时自动追加一轮无工具总结兜底（保留全部已执行工具片段与累计令牌统计，透传 `StopReason: "max_tool_rounds"` 与 `Truncated: true`）；`SendMessage(interrupt: true)` 在每会话发送锁保护下原子中止当前运行、落库保留已生成前半截并立即启动新转向运行（无锁反转零死锁）；`CompactSession` 折叠历史摘要且严格约束压缩边界；后台定时与异常诊断会话与前台手动会话彻底隔离。

### 确定性验收规则与异常边界
1. 对 3–4 轮对话的第 2 轮触发 `RewindSession` 后，SQLite 与界面同步仅保留第 1 轮（第 2–4 轮、对应全文索引、孤儿挂起确认/凭据卡与失效压缩摘要全部原子清理），编辑重发后跨整页刷新零陈旧后续轮次残留；通过 `RetryFromMessageID` 重试中间轮次同样截断其后全部历史；对运行中会话调用撤回返回 `409 session_busy`，不存在的消息返回 `404 not_found`。
2. 携带 `@host`/`@settings`/`@workflow` 引用发送消息后模型可读取水合后的结构化只读上下文且 `vault://` 句柄跨轮保留；从含挂起卡片或既有摘要的会话分叉时冻结挂起卡片并保留原会话完整不受影响。

#### 1.4 376px 现代 Agent 抽屉、运行中排队/立即发送、分叉确认与防断流闭环
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.1、1.3、4.1 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_AGENT_DRAWER_HITL`

实现快捷键 `Ctrl/Cmd+J` 唤起的 376px 全局 Agent 抽屉，整合原味 `prompt-kit` 五态回复流、运行期常开输入框与旋转停止环、AGY 风格单会话 FIFO 队列与原子 `interrupt: true` 立即转向发送、Route A 分叉二次确认、20 轮防断流与截断一键「继续生成」、原子撤回重发、单/多机人工确认卡、内联凭据卡及 5 分钟并发受控自动续跑闭环。

### 业务场景与交互流程
- 在任意视图按 `Ctrl/Cmd+J` 展开 376px 抽屉：流式推理期间按五态生命周期推进，`Reasoning` 思考条与 `Tool` 单行工具轨迹行始终默认折叠（执行工具时单行展示当前调用的工具名与微光提示，用户按需点击展开垂直 `StepsTimeline`）；已完成消息下方提供「复制」「撤回重发」「从此分叉」三项操作，用户气泡悬停亦可直接触发「撤回重发」，回填当轮提问与 `@` 上下文至聚焦输入框并立即清空当轮及之后全部消息；点击「从此分叉」先经 Route A `<ConfirmDialog>` 展示消息预览与保留/截断条数确认，防止单次误触切走当前对话。
- **运行期排队与原子立即转向（AGY 逻辑）及截断恢复**：模型运行或流式输出期间，输入框始终保持可编辑；输入框为空时发送位呈现旋转停止按钮（`data-spinning="true"`）；输入新指令按 `Enter` 默认「加入队列」至输入框上方的紧凑单会话 FIFO 队列条（支持查看条数、立即发送、回填编辑、单条删除、清空与暂停态「发送下一条」），仅在当前运行干净 `finish` 时自动顺序续发队首，遇到待审批、待录凭据、手动停止、报错或截断时严格保留队列绝不误发；按 `Ctrl/Cmd+Enter` 或点击「立即发送」则原子发送 `interrupt: true` 中止当前运行、保留前半截已输出内容并即刻转向新指令；当回复因 `length` 或 `max_tool_rounds` 截断时呈现醒目提示条与一键「继续生成」按钮。
- 当 Agent 调用 `vps_create_host`、`vps_rotate_credential`、`connector_register` 或 `vault_request_secret` 需要凭据时，对话流内联呈现标题堆叠防挤压的 `InlineVaultInputCard`，提交或取消后立即擦除前端内存明文并继续多步续跑；已过期凭据卡可直接取消并渲染只读 `expired` 终态。
- 工作流失败节点快捷入口与交付产物面板支持一键「交给 AI 助手排障」，自动唤起抽屉并以新诊断会话注入结构化 `workflow`、`logs` 与 `hostIds` 上下文胶囊；触发高风险写操作时内联呈现层级清晰的确认卡：审批过期或执行失败时卡片即时持久化并转为只读 `expired` / `failed` 终态徽章并展示脱敏错误；工作流调度卡片隐藏单机 SSH 重试入口，审批拒绝自动清理孤立新建凭据；配置 Diff 确认弹窗底部按钮在 800px 视口内始终可见。

### 核心设计机制
- 后端提供受鉴权保护的 `RewindSession`（RPC 与 `POST /api/agent/sessions/{id}/rewind`）并在 `RewindSession` 与 `RetryFromMessageID` 路径统一调用单事务 `TruncateChatMessagesFromSeq`：原子删除目标及后续消息、清理全文检索消息行、取消所有指向被删轮次的待确认/待录入凭据卡与暂停运行态、重置失效摘要并驱逐仅属于被截断轮次的临时凭据句柄；流式运行期间调用撤回返回 `409 session_busy`。
- 主推理与续跑循环发射 `tool-result` SSE 分片时同步透传真实执行状态（`ok`/`error`）；批准/拒绝/取消路径执行原子 SQLite 认领守卫与 **`5 分钟` 单会话 20 轮并发受控续跑循环**（完整累计令牌统计并在取消时发射一致 `aborted` 事件）；前端严格按 `runId` 过滤流事件、在 `sse:reconnected` 时按 `ActiveRunID` 恢复挂载、以 `interruptingSendRef` 吸收 `interrupt: true` 过渡期陈旧终态事件防误清运行态，并以同步 `queuesBySessionRef` 杜绝连点重复出队；前端集成全套 MIT `prompt-kit` 原语、`streamdown` 流式 Markdown、纯 JS 离线 `@shikijs/*` 与 `use-stick-to-bottom` 贴底滚动容器，撤回操作递增 `sendEpoch` 阻断异步会话重载竞态，通过 `React.memo` 隔离已完成轮次与输入草稿并严格维持 376px `scrollWidth <= clientWidth`。

### 确定性验收规则与异常边界
1. 对接本地模拟 LLM 完整验证五态流转、默认折叠 `Reasoning`/`Tool` 原语、流式 `tool-result` 失败态即时显示、3 轮对话撤回至第 2 轮后 SQLite 与 UI 同步清除第 2–3 轮及孤立挂起确认/凭据卡并回填第 2 轮提问与 `@` 上下文，以及 `RetryFromMessageID` 截断后续全部轮次。
2. `InlineVaultInputCard` 零信任提交→明文擦除→5 分钟 20 轮并发受控多步续跑、已过期卡片转只读 `expired`、失败 `connector_http_call` 转只读 `failed`、`RetryHost` 拒绝工作流卡片、376px 抽屉与 `HitlDiffModal` 零溢出零裁切均 100% 通过。

### v1.1.0 与 v2 架构演进补充
- 新增独立 AI 运维工作台主视图，与右侧 376px 抽屉共享会话状态、流式增量与任务队列，并在发送前执行语义凭据气闸预检。
- 在真实 Agent 抽屉内支持按项复用的初始化向导会话（`category: setup`）与内联向导卡片，并注册同步 `setup:updated` 事件至桌面端与无头 SSE 通道。
- 将抽屉状态订阅、上下文同步、排队控制、HITL 审批与前端桥接层按业务域高内聚拆解，保持既有视觉布局、交互入口与外部接口零变化。

#### 1.5 Vercel ui-sdk 权限受控前端 UI 操控桥接（后续规划）
> 状态：后续波次 ｜ 波次计划：`later` ｜ 前置依赖：1.4 ｜ 验收命令：`npm --prefix frontend run typecheck && npm --prefix frontend test` ｜ ID：`F_AGENT_VERCEL_SDK`

在 v1 结构化分片与 Route A UI 薄封装层之上，后续阶段局部渐进引入 Vercel ui-sdk（`@ui-sdk/react` + `createAgent/allow` + WebMCP）实现权限受控的界面感知与代填协同。

### 业务场景与交互流程
- 聚焦五类高价值局部场景：填表不代提的人工确认协同（主机表单与节点检查器参数代填）、只读实时界面上下文感知、低风险外观/终端预览调参、复杂桌面键盘/拖拽原语增强以及基于 WebMCP 的语义化 UI 回归测试。
- 所有代填操作仅填充草稿字段并交由用户人工复核提交，严禁自动触发高风险提交按钮。

### 核心设计机制
- v1 严格遵循路线 A 底座边界（保持 `@base-ui/react ^1.9.0` 与 34 项 Route A 薄封装层（含全套 MIT `prompt-kit` 原语）、零 `@radix-ui/*` 并完善 `aria-label`），零信任凭据保险箱解密与远端 SSH/SFTP 执行控制权永久留在 Go 后端。
- 后续接入 `createAgent({ allow })` 与只读 `snapshot()` 时，白名单层硬性放行低风险外观/表单值设置，硬性排除密码输入、保险箱凭据区与高风险安全开关。

### 确定性验收规则与异常边界
1. `createAgent`、`allow` 与 `snapshot()` 严格服从 13 项能力开关与零信任边界，越权操控高风险开关或读取敏感输入区在白名单层硬拒绝。
2. 局部混用新原语时完全复用 `.spec/tokens.css` 语义变量并通过 `1280x800 / 720x800 / 390x844` 多视口无溢出校验。

#### 1.6 Agent 原味 prompt-kit 全套原语、五态零卡顿交互、高鲁棒 Markdown 与撤回重发
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.1、1.4、1.2、1.3 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_AGENT_UX_REFINEMENT`

基于全套原味自由开源 `prompt-kit` Route A 原语（纳入 34 项统一 UI 封装体系）交付现代商业级桌面 AI 对话体验，并原生融入 Wave 25 `/flow` 双向流程闭环、隐式当前流程感知与 D8 三级审批减负交互：清晰五态生命周期、始终默认折叠实时单行工具行、三键操作栏（复制/撤回重发/从此分叉）、零卡顿 IME/rAF 隔离、已配置点击分页选模浮层，以及支持嵌套围栏自动修复、安全折叠卡、GFM 任务清单与纯 JS 离线多语言高亮的高鲁棒 Markdown 渲染。

### 业务场景与交互流程
- 输入区采用克制高级的 `rounded-[22px]` 浮动胶囊式 `PromptInput`（柔和双主题聚焦阴影，无刺眼双蓝描边、无内部硬水平分割线、无空白占位顶栏）：仅在存在聚焦主机胶囊或已挂载 `@` 上下文时才渲染紧凑顶栏芯片；将 `+` 上下文入口收进底栏左侧圆形图标按钮并配 Base UI `Tooltip`（展开上下文浮层时自动抑制悬浮提示避免遮挡），右侧配圆形发送/中止按钮，全底栏在 376px 英文抽屉下保持单行齐平（`Perms 11/13`）。在流程页打开抽屉时顶栏下方自动展示「已自动感知当前流程」提示条（隐式注入流程上下文供自然语言直改直跑）；输入框键入 `/` **严格仅提供唯一斜杠命令 `/flow`**（严禁扩展 `/edit`/`/run`），触发后渲染「流程草稿已生成 · 待审阅」跳转卡直达活剧本草稿审阅态；底栏支持切换 3 档自主模式（智能免打扰/自动运维/严格确认），当同轮产生多项待批时自动合并为「本轮待执行清单」批量确认卡（L2 红线项绝不渲染会话放行按钮，拒绝后矩阵行准确转为 `REJECTED` 零残留 `PENDING`）。中英文高速连打与中文 IME 组合零父级重绘且不误弹 `@` 补全，发送失败自动恢复草稿。
- 选模浮层（`ModelPickerPopover`）仅在打开时按需挂载，**仅展示已配置且已启用的模型渠道**（本地 Magpie 与已启用提供商，绝不倾倒未配置 models.dev 目录）；每组首屏仅渲染前 10 个模型（置顶当前选中模型），点击底部「加载更多（剩余 N 个）」每次显式追加 15 项（绝不随滚动自动加载）。
- 助手回复完整呈现五态反馈（`waiting`→`thinking`→`tool-calling`→`streaming`→`completed`）：`ThinkingBar` 基于 `prompt-kit` `Reasoning` 原语、`ToolTraceCollapsible` 基于 `prompt-kit` `Tool`+`StepsTimeline` 原语，两者均始终默认折叠且惰性挂载内容区（执行期单行展示实时工具名，点击展开垂直时间线）。已完成回复下方 `MessageActionBar` 基于 `MessageActions`/`MessageAction` 精简呈现 **3 项高频动作**：**复制**（带勾选反馈）、**撤回重发**（用户消息气泡悬停亦支持，回填提示词与 `@` 上下文并原子清空当轮及后续历史）、**从此分叉**（经 Route A `<ConfirmDialog>` 展示目标消息预览与无损说明二次确认）；运行期输入框常开可编排，旋转停止环、单会话紧凑 FIFO 队列条、运行中「加入队列 / 立即发送」双动作及截断「继续生成」横幅在 376px 中英文抽屉内严丝合缝零横向溢出。
- Markdown 消息体高保真渲染丰富内容：支持主题化 `<details>`/`<summary>` 可折叠手风琴卡片（内部 Markdown 与纯文本均正常排版）、无冗余圆点的 GFM 任务清单（`[x]`/`[ ]` 配主题复选框）、三级嵌套列表（圆点→空心圆→方块）、删除线（`<del>`）、带横向滚动提示的 376px 宽表格，以及通过 `CodeBlock`/`CodeBlockGroup`/`CodeBlockCode` 渲染的纯 JS 离线 Shiki 代码高亮（覆盖运维脚本、配置、`markdown`/`md`、`js`/`ts` 等）；即便模型误用三反引号包裹含内层代码块的 `markdown` 示例，前端亦在流式与静默态自动修复为完整单块不撕裂。

### 核心设计机制
- **高鲁棒安全 Markdown 与系统提示词协同**：前端内置 O(N) 单遍零回溯嵌套 Markdown 围栏规范化器（`normalizeNestedMarkdownFences`），追踪外层 `markdown`/`md` 与内层带语言围栏深度（区分非 Markdown 内层 heredoc，不破坏合法四反引号块），仅对存在嵌套的 `markdown`/`md` 外层自动提升反引号数量；同时后端 Agent 系统提示词内置 Markdown 排版规范，引导模型直接输出渲染态 Markdown 并在展示嵌套源码时优先使用四反引号外围栏。
- **零 XSS 净化与等宽安全护栏**：采用 **零 `parse5` / 零 `rehype-raw` 安全 Markdown 解析管线**（彻底移除重型 HTML DOM 依赖，Markdown 分包缩减 `38.5%`），通过轻量确定性解析器原生支持 `<details>`/`<summary>` 折叠卡（兼容闭合标签空白并追踪折叠内围栏代码块）、`<kbd>`、`<del>` 与只读任务复选框，100% 剥离 `<script>`/`<iframe>`/`<svg>`/`<form>`/`on*` 与危险协议链接且零 `dangerouslySetInnerHTML`，并对含中文的代码块、`<kbd>` 与 `<pre>` 强制无衬线回退维持零 `.mono` CJK；抽屉本体与 `streamdown`、`@shikijs/*` 均按需懒加载（冷启零加载），Shiki 精简为 **7 门核心运维语言预置 + 其余语言按需异步动态加载**（高亮分包缩减 `75.1%`，零 WASM/零 CDN），并施加 `150ms` 流式高亮节流。
- **全套原味 `prompt-kit` 封装与零卡顿架构**：全部 34 项 Route A UI 原语基于 `@base-ui/react ^1.9.0` 与 10 项完整 MIT `prompt-kit` AI 原语（彻底清理已废弃的前端画布原语，零 `@radix-ui/*`、0 缺失 `--rh-*` CSS 变量、遵守 `prefers-reduced-motion`）；`AgentComposer` 内部隔离 `localDraft`、rAF 合批、O(1) `React.memo` 冻结已完成轮次（配合 150ms 流式 Shiki 节流）并配 `sendEpoch` 撤回竞态守卫，滚轮上滑立即让出贴底控制权并显示回底按钮。

### 确定性验收规则与异常边界
1. 冷启动首屏零加载 Agent 抽屉与 Markdown/Shiki 分包；在按需打开的 376px 浅/暗双主题抽屉下，零 `parse5` 完整 GFM 展示与核心/异步语言高亮（H1–H3、删除线、无多余圆点任务清单、三级嵌套列表、横滑表格、`bash`/`json`/`markdown`/`js`/`ts` 无双层 `<pre>` 离线高亮代码块、可点击展开的 `<details>`/`<summary>` 折叠卡）与模型误发嵌套三反引号 `markdown` 示例均渲染完好零撕裂；注入 `<script>`/`<img onerror>`/`<iframe>`/`<svg onload>`/`<form>`/`<details ontoggle>`/`javascript:` 与中文 `<kbd>`/`<pre>` 时触发 XSS 为 `0`、危险标签/属性残留为 `0` 且 `.mono`/`code`/`pre`/`kbd` 中文计数严格为 `0`。
2. `PromptInput` 无内部分割线且空上下文无冗余顶栏；选模浮层 `<50ms` 响应、仅展示已配置渠道且首屏 10 项/+15 点击加载；多轮对话「撤回重发」原子清除当轮及后续历史并回填聚焦提问与 `@` 上下文，「从此分叉」经 `<ConfirmDialog>` 二次确认且无损保留原会话；运行中旋转停止、FIFO 排队编辑/删除/自动续发、原子 `interrupt: true` 立即转向及截断一键继续生成在 376px 中英文抽屉零溢出全部通过。

#### 1.7 Agent 原生通用外部服务连接器（一次学习永久复用）、临时凭据中转与技能固化
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.1、1.4、3.1、5.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_AGENT_API_CONNECTORS`

提供默认关闭且仅限手动开启的「一次学习、永久复用」Agent 外部服务连接器能力，整合持久化接口清单与绑定技能、24 小时磁盘文档缓存与防重复拉取门控、兼容桌面 TUN Fake-IP 与系统代理的零信任 IPv4/IPv6 SSRF 防护、会话/连接器双维隔离加密内存临时句柄，以及设置页已学习接口清单与技能透明管理。

### 业务场景与交互流程
- 用户手动开启 `apiConnectors` 后，首次对接新云商或第三方开放 API 时，Agent 经 `doc_fetch` 读取文档（支持 Swagger UI `?url=` 自动解析及 24 小时持久化磁盘缓存，跨重启零重复外网请求），经 `connector_register` 一次性持久化 `allowedHosts`、`docUrl`、最多 64 条已学习 `endpoints` 与自动关联的用户技能 `playbookSkill`（并弹出内联安全卡采集密钥写入 `vault://connector/<id>`）。
- 后续在任意新会话操作该连接器时，系统提示词自动注入已注册连接器的接口目录与关联技能指针，Agent 无需重复 `doc_fetch` 即可直接调用 `connector_http_call`（只读 GET 自动放行，变更写请求强制人工确认预览，失败即时转为只读 `failed` 终态）；若发现新接口可由无确认开销的 `connector_update_endpoints` 增量补充元数据，或经 `connector_save_skill` 自动绑定 `playbookSkill`；若重复请求已注册文档，`doc_fetch` 返回磁盘缓存与 `alreadyRegistered` 引导提示（支持 `forceRefresh` 显式刷新）。
- 外部接口响应体与认证响应头（如 `Set-Cookie`/`X-Auth-Token`）中的敏感凭据自动拦截为 10 分钟加密内存句柄 `vault://ephemeral/<uuid>`，支持 URL 路径/请求头/载荷占位引用或由 `vps_create_host` 转正为永久主机凭据；在「设置 · 外部服务连接器」可编辑可选 `docUrl`、查看已绑定技能徽章与可折叠有界滚动的已学习接口清单（编辑基础字段完整保留已绑定技能与已学习接口），并经 `<ConfirmDialog>` 安全删除。

### 核心设计机制
- **一次学习永久复用与防提示词注入**：持久化磁盘文档缓存位于用户数据目录 `connectors/_doc_cache/`（24h TTL、5MB 单文档上限、32 文件 LRU 命中刷新 mtime、互斥锁保护原子写入+重命名防 Windows 并发冲突、持久化元数据对 URL 脱敏）；`connector_update_endpoints` 仅允许修改 `docUrl`/`playbookSkill`/`endpoints` 元数据，严禁改动安全边界字段（`baseUrl`/`allowedHosts`/`secretRef`/`authType`/`defaultHeaders`/`secretPaths`/`enabled`）。注入系统提示词时对全部连接器元数据与接口提示剥离换行/控制字符、套用非受信任架构元数据安全框防提示词注入，并强制单连接器最多 32 条、全局累计 64 条内联接口预算与严格禁止重复 `doc_fetch` 指令。
- **兼容桌面 TUN Fake-IP 与系统代理的零信任 SSRF 边界**：仅对严格校验通过的多标签公网域名放行系统 DNS 返回的桌面 TUN Fake-IP v4（`198.18.0.0/15`）并跳过配对双栈 `fc00::/18`，混杂任何硬拦截私网/回环/元数据/独立 `fc00::/7` 立即整组拒绝；安全兼容 `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`/`NO_PROXY`（含 `*.domain`）与经 `golang.org/x/sys` 读取的 Windows 注册表系统代理（`socks://` 规范为 `socks5://`），对本机回环（Magpie/Ollama）始终强制直连；重定向逐跳校验并跨主机/降级剥离敏感头；临时内存凭据按 `{SessionID, ConnectorID}` 隔离（128 槽 LRU 与字节清零），严禁跨连接器或注入 `vault://ssh/...`，`read_skill` 限 64 KiB，人机验证原样透传。

### 确定性验收规则与异常边界
1. 首次对接模拟云商 API 完成 `doc_fetch`→`connector_register`（持久化 `docUrl`+`endpoints`+自动绑定 `SKILL.md`）后，开启全新会话系统提示词自动注入接口列表与防重复抓取约束（`doc_fetch` 调用数为 `0`），跨重启重复抓取命中 24h 磁盘缓存并返回 `alreadyRegistered` 提示；`connector_update_endpoints` 仅改元数据绝不越权修改域名/密钥，设置页编辑连接器完整保留 `playbookSkill` 与已学习接口，明文泄露数为 `0`。
2. 在桌面 TUN Fake-IP 或系统代理环境下公网调用正常且本地 Magpie/Ollama 绕过代理；任何字面 Fake-IP、混合 DNS、独立 `fc00::/7`、含 `%` IPv6 区域标识、变形 IP、本地后缀/单标签主机、伪造数字顶级域、含明文密钥的 `docUrl`、多行提示词注入载荷、跨主机/降级跳转透传认证头或跨会话/跨连接器复用临时句柄均在 Go 侧硬拒绝。

### v1.1.0 与 v2 架构演进补充
- 内置预配置连接器（Cloudflare、Webshare、Narwhal Cloud）及内嵌运维 Playbook 技能，提供 Cloudflare 预填权限授权外链并通过系统默认浏览器打开外部链接。
- 提供顶栏配置收件箱状态条、`/init` 斜杠指令与公网面板主机准入守卫；未配置内置连接器支持直接启用持久化，健康检查在并发轮换/清空时按凭据版本防陈旧回写。
- 被动凭据过期检测限定仅对 Cloudflare 令牌校验端点或 HTTP 401 生效，避免普通只读接口误报过期；启用局域网监听时自动规范化本机代理回环拨号地址。

#### 1.8 13 项细粒度 Agent 能力与全模块跨领域零信任工具闭环
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.1、6.5、9.3、8.2 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_AGENT_FULL_MODULE_COVERAGE`

全面补齐 Wave 16–29 新增模块的 Agent 可操作与可配置能力，保持 13 项细粒度能力开关（默认开启 `11/13`），以 **5 项正交 Flow v2 工具** 取代旧版碎片化流程工具、通过 `Vault.ScrubJSON` / `ScrubSourceAny` 守护持久化消息结构完整（配异常回退 `plainText` 永不空白气泡）并纳入全工具统一 `PolicyEngine` 闭环，确保 Agent 在主机、节点与订阅、探针中枢、工作流编排与系统配置全域零盲区、零明文回流且所有写操作均受安全确认门控。

### 业务场景与交互流程
- 用户在 Agent 抽屉底部「权限 11/13」就地弹窗与「设置 · 模型与 AI 助手」页签均可统一管理全部 13 项能力开关，新增 `读取节点与订阅 (subscriptionRead)`（默认开启，放行只读查询与脱敏预检编译）与 `管理与发布订阅 (subscriptionManage)`（默认开启，全部写/发布/轮换/撤销操作强制人工安全确认）；`sftpTransfer` 与 `apiConnectors` 保持默认关闭。
- Agent 可在单一对话中跨模块协同闭环：通过 7 个订阅工具（只读 `sub_overview_read` / `sub_preview_compile` / `sub_route_test`；受控写 `sub_source_manage` / `sub_node_manage` / `sub_routing_save` / `sub_profile_publish` 全面支持 `sing-box` 与 `clash_mihomo` 及顶层 `targetFormat` 透传）、2 个探针中枢工具（只读 `probe_telemetry_read`；受控写 `probe_hub_manage`）、主机与终端/SFTP 工具（只读 `vps_facts_read` 与 `@host` 上下文水合回传脱敏 `autoTags`/`mutedAutoTags` 且实测探活后刷新最新状态、只读 `vps_direct_nic_probe`、支持 4 模式 SSH 通道与独立 `mutedAutoTags` 校验且绝不触碰手动标签或并发覆写自动标签的 `vps_create_host`/`vps_update_host`、`terminal_snippet_manage` [`list` 只读、`save`/`delete` 强制安全确认] 与默认关闭的高危 `sftp_chmod`）及 **5 项正交 Flow v2 工具**（只读 `flow_list` 列举目录流程、只读 `flow_inspect` 经沙箱路径校验与 `Vault.ScrubSourceAny` 读取完整流程目录并无损保留 YAML/Shell 模板且脱敏产物 URI/二维码、L0 本地草稿写入 `flow_upsert` 自动保留 `.rh-undo/` 可撤销快照且强制打标 `origin: agent` 与拦截明文密钥/NTFS ADS、L2 强制行级 Diff 审阅确认的 `flow_run`、以及只读 `flow_runs_read` 检索运行明细与日志），所有持久化消息 `parts_json` 经 `Vault.ScrubJSON` 写入确保零转义破坏（且前后端均具备畸形结构回退 `plainText` 防空白气泡兜底），配合确定性 `/flow` 轨迹提纯与 `@flow:<slug>` 失败救援接力完成端到端排查与编排，并经 `ui_nav` 直达订阅四标签或探针中枢设置页、经 `settings_patch` 放行 `ui.closeToTray` 并对 `probeHub.*`/`terminal.snippets` 执行安全确认门控。

### 核心设计机制
- **三层全链路权限与零信任防线**：全部 18 个跨模块工具及升级入口在工具暴露（`ToolDefinitions`）、执行分发与 `ApproveHITL` 审批兑现三层均严格复核对应能力开关；所有只读工具严格剥离明文订阅链接、节点 UUID、密码、私钥与探针令牌绝不回流模型上下文；所有写工具强制生成结构化安全确认卡，禁止将 `import_uri` 等敏感明文留在审批载荷或 SQLite，`sub_source_manage` 硬禁止外部源入 `strict` 档位，`sub_node_manage` 拒绝明文密钥键并强校验 `vault://node/` 归属。
- **元数据保护、协议键对齐与纵深校验**：`vps_update_host` 仅更新 SSH 通道字段时通过独立 `replaceSSHRoute` 通道避免清空既有厂商/地区/标签/流量/备注等可选元数据，并统一执行 `<= 3` 跳跳板链环路与深度校验；`probe_hub_manage` 与后端部署请求 JSON 键名 1:1 严格对齐；`settings_patch` 放行 `probeHub.*` 走人工安全确认的同时继续硬锁 `agent.capabilities.*` 阻断模型自我提权；旧版 `settings.json` 缺省新能力字段时前后端自动兼容预置 `true`。

### 确定性验收规则与异常边界
1. 抽屉能力弹窗与设置页一致渲染 13 项能力开关（默认 `11/13` 启用）；关闭 `subscriptionRead`、`subscriptionManage`、`workflowEdit` 或 `vpsManage` 后对应工具即刻从注册表移除，且旧挂起确认卡二次复核被拒绝；全量跨模块工具（含 Wave 29 5 项正交 Flow v2 工具 `flow_list`/`flow_inspect`/`flow_upsert`/`flow_run`/`flow_runs_read`、`Vault.ScrubSourceCode`/`ScrubJSON` 防破坏脱敏、统一 `PolicyEngine`、Wave 26 自动标签静音隔离与 Wave 22 订阅/终端/SFTP 工具）与端口桥接均通过三层权限复核、Go `-race` 与前端回归验证。
2. `vps_update_host` 切换 `sshRouteMode` 完整保留全部既有可选元数据且拒收超过 3 跳或成环跳板链；`settings_patch` 企图修改 `agent.capabilities.*` 被硬拒绝，而修改 `probeHub.*` 正常进入人工安全确认；审批载荷与只读返回中明文密钥数为 `0`。

### 2. 国际化与多语言引擎 `[M_I18N]`

内置 zh-CN/en-US（1,342 键四文件严格一致、Go 紧凑 JSON 瘦身）与 <DataDir>/locales/*.json 外部语言包安全回退（彻底清理旧路径运行期文案）、en-US 按需懒加载与 rh-locale 零闪烁预水合、全界面含 Flow v2 极简 2 栏/740px 居中多文件编辑弹窗/行级 Diff/6 类效果/存储设置卡/分叉确认与运行中排队双语化、双语言策略分离及等宽纯 ASCII 隔离

#### 2.1 多语言引擎、外部语言包回退与等宽纯 ASCII 约束
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：无 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_I18N_ENGINE`

内置简体中文（`zh-CN`）与英文（`en-US`）伴随 Wave 29 移除旧流程体系后精简对齐的完整 1,342 键双语词条（后端紧凑 JSON 极致瘦身，`en-US` 按需懒加载配 `rh-locale` 零中文闪烁预水合），支持顶栏多选项语言下拉与 `<DataDir>/locales/*.json` 外部语言包安全回退（彻底移除运行期旧 `~/.routehelm/locales` 按钮标签），提供界面与 Agent 双语言策略并全链路保障全视图双语本地化与等宽区纯 ASCII。

### 业务场景与交互流程
- 用户可在顶栏多选项语言下拉中切换内置 `zh-CN`/`en-US` 或外部语言包（未安装日语包时展示禁用态 `日本語` / `ja-JP` 预览项），亦可在「设置 · 通用与多语言」通过全本地化下拉选择界面显示语言、Agent 默认回复语言策略、更新检查周期、更新策略、通道与代理模式，无任何原始英文枚举键裸露。
- 切换至 `en-US` 后，外观预设名称、凭据类型与作用域、外部服务连接器鉴权方式与已学习接口/绑定技能标签、本地 Magpie 发现来源徽章与 models.dev 目录来源/折叠空态提示、主机网络模式与 SSH 按需连接面板、命令面板分组标签、Agent 五态回复提示/撤回重发与分叉二次确认弹窗/运行中 FIFO 排队与立即发送/截断一键继续生成/输入区工具提示/实时单行工具调用/选模分页加载更多/代码复制/回底按钮提示、工作流 12 项原子节点、分类标签、目标徽章、分支端口、批处理容器策略、动态双语系统托盘菜单与关闭至托盘设置、Clash/Mihomo 编译与四层分流命中测试器、SSH 快捷指令与双机安全广播、SFTP 权限弹窗与离线高亮语法报错、探针中枢设置页与三网折线/配额告警、13 项 Agent 能力开关与新工具轨迹、节点与订阅四标签工作台（节点池/外部订阅源/分流策略/发布与二维码及全部安全确认弹窗）、Flow v2 极简两栏活剧本、740px 居中多文件编辑弹窗、行级代码 Diff 与 6 类声明式业务效果、原位失败恢复与 AI 救援横幅、`<DataDir>`/`<CacheDir>`/托管 `sing-box` 存储管理卡、6 维主机自动标签与动态筛选条、`/flow` 确定性提纯与统一 `PolicyEngine` 3 档自主模式/L1 首选按钮翻转、VariablePicker 上游自定义节点输出与实时流式日志、4 模式 SSH 管理通道、本机网卡直连自证、IPQuality 降级风控与多机运行状态均 100% 切换为自然英文，零残留硬编码中文、原始英文风险标签或内部工程术语；全应用 13 项能力风险徽章均采用非等宽本地化标签渲染。

### 核心设计机制
- 前后端四份中英文词条表由自动化一致性测试强制校验 1,342/1,342 键全集零差异、零缺失、零悬空引用与零重复前缀（后端嵌入紧凑 JSON 净省 `75.1 KB`）；前端仅将默认 `zh-CN` 随首屏就绪，`en-US`（`86.49 kB`）按需懒加载并经 `localStorage` `rh-locale` 在挂载前异步预水合（加载失败自动重置承诺支持重试），实现直接以英文刷新第 0 帧零中文闪烁；外部语言包遇到缺失键时安全回退至内置 `en-US`。
- 严格隔离自然语言文案与技术等宽区域（SSH 终端、Diff 视图、JSON 编辑器、协议标识、版本号徽章、连接器 HTTP 方法/路径、代码块、IPv6 地址与语言代码标签），移除本地化状态徽章上的等宽类并对含中文代码块自动切换安全无衬线容器，并将中文 Windows 本机网卡名称（如 `以太网`/`本地连接`）拆分至无衬线标签并列于 `.mono` 纯 ASCII IP 地址及 ASCII `|` 分隔符，双层保障 `.mono` 容器零 CJK 字符错位且零可见 `[non-ascii-redacted]` 占位符。

### 确定性验收规则与异常边界
1. 前后端四份语言文件保持 `1,342/1,342` 键 100% 严格一致；加载部分覆盖的外部语言包时，已覆盖词条即时生效且缺失词条无报错回退 `en-US`。
2. 在 `zh-CN` 与 `en-US` 双语全屏巡检下，所有下拉选项、Agent 五态与撤回重发/分叉/Tooltip 文案、选模加载更多、连接器已学习接口与绑定技能徽章、本地 Magpie 发现来源与 models.dev 目录来源、SSH 就绪连接面板、内置工作流模板、6 维自动标签、线性 5 步上线与步骤 ⑤ 前置检查/超时排障/真实心跳状态、Flow v2 极简活剧本、740px 居中多文件编辑弹窗、行级信任 Diff 与存储设置卡、`/flow` 审阅卡、D8 批量审批清单、步骤详情输入框占位符及运行状态均无原始枚举键与 `en-US` 中文泄漏，且默认中文冷启动零拉取 `en-US` 分包、英文直接重载零中文闪烁，全应用 `.mono` 等宽区 CJK 字符计数严格为 `0`。

### 3. 统一声明式配置与主题引擎 `[M_SETTINGS]`

<DataDir>/settings.json 零 zod 前后端 100% 对齐校验（含数据目录 <DataDir>/缓存目录 <CacheDir> 与托管 sing-box 状态管理卡、CLI/Env 引导文件隔离、首次确认与旧目录只读 WAL 导入、agent.autonomy 3 档自主模式、probeHub.*、13 项能力、ui.closeToTray 与 terminal.snippets）、表单与 JSON 源码双向同步、60 项语义令牌与分级确认拦截

#### 3.1 统一声明式 settings.json 配置校验与分级变更拦截
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：2.1、5.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_SETTINGS_SCHEMA`

以可见应用数据目录 `<DataDir>/settings.json` 为全局配置单一真源（兼容首次启动确认、自定义目录迁移、CLI/Env 隔离引导文件与旧目录只读 WAL 一键导入），提供表单与 JSON 源码双向同步、前后端完全对齐的配置格式与安全校验（含外部连接器已学习接口与绑定技能元数据）、历史旧版配置向后兼容、可定位跳转的异常提示，以及高风险撤回门控与低/高风险配置项分级确认。

### 业务场景与交互流程
- 用户既可在各设置页（外观、模型与能力、外部服务连接器、凭据、探针中枢、通用含 `<DataDir>`/`<CacheDir>`/托管 `sing-box` 存储管理卡与更新）通过表单控件修改配置，也可在「设置 · 凭据与源码」直接编辑 `settings.json` 原文并即时查看结构化校验结果与受保护字段标注；加载包含历史旧版 `export` 字段（如 `export.refundTicketLocale`）或缺失新增字段的既有用户配置时直接显示绿色「配置校验正常」，在 JSON 编辑器中清理移除旧 `export` 字段按低风险平滑保存，不触发多余确认弹窗。
- 当配置存在语法错误或非法字段时，左侧状态徽章切换为「配置格式有误」并在悬浮提示与下方明细行直接显示首个出错字段路径与原因，表单视图同步展示醒目异常横幅与「前往 JSON 源码」按钮；点击侧栏错误徽章或横幅按钮均可一键跳转至 JSON 源码编辑器定位修复；修改高风险安全键仍弹出带可滚动 Diff 正文与固定底部按钮的变更确认弹窗。

### 核心设计机制
- 后端维护配置版本号与原子写入锁，采用零外部校验库（零 `zod`）的手写 Go 与 TypeScript 100% 对齐双向配置校验器，全字段规则严格一致：兼容历史可选 `export` 顶层键（同时严格拦截其内部未知子键）、兼容 `connectors: null` 空切片与空 `terminal.palette.*` 配色项、防御 `agent.providers` 项为 `null` 的空指针风险，并对齐校验 `$schema`、`agent.replyLanguage`、`agent.autonomy`（D8 三档自主模式 `smart` / `auto_ops` / `strict` 并向后兼容旧版取值）、`workflow.{defaultMode,defaultFailPolicy}`、`terminal.*` 整数边界、禁止明文凭据与嵌入式 `user:pass@` URL 凭据、连接器唯一 ID/请求头/SSRF 安全地址/`allowedHosts` 匹配、`probeHub.*` 双模探针配置（`mode`、`cfCustomDomain` 同步支持裸主机名与 `https://` URL、SSRF 拦截回环/私网地址、`fallbackPort` `[1024..65535]`、`monthlyQuotaWarnPct` `[50..100]`、`vault://probe/*` 凭据作用域与引用扫描）、旧版配置缺省 `subscriptionRead`/`subscriptionManage` 自动预置 `true`、`terminal.snippets` 快捷指令库（缺省预置 4 条只读排查指令、最多 64 条、单条命令 `<= 1024` 字符、无 NUL、禁止硬编码明文密钥、显式清空 `[]` 不复活默认项）、`ui.closeToTray`（默认 `false`）、`settings_patch` 对 `ui.closeToTray` 合法放行、对 `probeHub.*` 与 `terminal.snippets` 按高风险走安全确认且继续严锁 `agent.capabilities.*`，以及全部 `vault://` 作用域格式。
- 针对一次学习连接器元数据前后端同步校验：`docUrl` 必须为合法 HTTP/HTTPS SSRF 安全地址且禁止嵌入式凭据、明文密钥或脱敏占位符；`playbookSkill` 遵循大小写无关规范化后的严格 slug 规则（`^[a-z0-9][a-z0-9_-]{1,48}$`，允许为空）；`endpoints` 上限 64 条、校验 HTTP 方法白名单、相对路径长度 `<= 256`、多字节 Unicode 安全的 300 字符（rune 计数）摘要/参数/响应提示上限与无破坏截断；路径风险分级器在前后端均将 `export` 及 `export.*` 归类为低风险，配置撤回（`UndoLast`）强制高风险审批与悬空 `secretRef` 防护，备份恢复前执行数据库完整性校验。

### 确定性验收规则与异常边界
1. 加载含历史 `export.refundTicketLocale`、缺失新增字段或含 `connectors: null` 与空终端调色板项的旧版 `settings.json` 时前后端均校验通过，移除 `export` 保存不触发多余高风险弹窗；提交语法错误、未知嵌套键、含明文密钥/非法地址的 `docUrl`、越界 `endpoints`（>64 条或超 300 字符）或非法 `playbookSkill` 时立即拒绝，含多字节中文的接口说明在前后端字符长度校验与截断下零 UTF-8 损坏，侧栏与表单视图明确给出错误路径及一键跳转入口。
2. 未获人工批准或令牌失效时高风险配置严禁保存；试图通过一键撤回绕过高风险门控或留下悬空 `vault://` 引用时必须被后端拒绝。

#### 3.2 语义主题预设、主题切片导入导出与 WCAG 对比度审计
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_SETTINGS_THEME_SLICE`

基于 `Tailwind CSS v4.3` 与本地 `.spec/tokens.css` 60 项 `--rh-*` 语义令牌驱动「航舵晨光（Light）」与「Obsidian Charcoal v2（Dark）」双主题预设，支持脱敏主题切片导入导出与实时 WCAG 对比度审计。

### 业务场景与交互流程
- 用户在「设置 · 外观与主题」可选择带色板预览的主题预设、调整紧凑/均衡/舒展密度与圆角，并在同页实时预览终端配色效果，支持草稿预览试看后一键写入或撤销。
- 支持将当前外观与终端配色导出为可分享的主题切片 JSON，或导入他人主题切片并即时查看前景色/背景色对比度体检结果。

### 核心设计机制
- 主题切片导出器采用白名单字段裁剪策略，仅保留外观与终端视觉字段，彻底剥离凭据句柄、模型端点、本机路径、`ui.locale` 与 `updater.*` 等个人及安全配置。
- 内置 WCAG 2.1 AA 亮度对比度算法，对浅色与暗色正文、按钮及语义状态徽章实时计算比值并预警低对比配色。

### 确定性验收规则与异常边界
1. 导出的主题切片 JSON 绝对不包含任何 `vault://` 句柄、模型端点、`ui.locale` 或 `updater.*` 键，导入含越界字段的旧版/外部切片时自动安全清洗。
2. 浅色航舵晨光与暗色 obsidian-charcoal-v2 预设在正文与核心交互控件上均满足 `>= 4.5:1` 对比度且多视口渲染无溢出。

### 4. 桌面导航骨架与全局外壳 `[M_SHELL]`

Wails v3.1.0（13 服务/179 方法/30 项事件，裁剪发布二进制 26.79 MiB，较基线 -40.6%）30px 标题栏（含可点击 <DataDir> 胶囊）与 52px↔172px 导轨、可见 <DataDir> 与可清理 <CacheDir> 分离（CLI/Env 隔离 bootstrap.json、首次只读 WAL 迁移、默认模板自动实体化、NSIS 保留 data/）、压缩 dist 3.26 MiB 冷启仅 3 资源、512 槽 SSE 与 34 项 Route A 原语

#### 4.1 30px 无框可拖拽标题栏、52px↔172px 收缩导轨与无头本地桥接鉴权
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：无 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_SHELL_FRAME`

构建跨平台桌面应用核心外壳与安全本地通信底座，包含 30px 无框可拖拽标题栏、52px↔172px 无障碍收缩导轨、顶层渲染错误边界、含统一确认/密钥输入原语的 Route A 封装层，以及无头模式逐次随机 Bearer 令牌鉴权与严格本地 Origin 防护。

### 业务场景与交互流程
- 启动后直接呈现 30px 极简标题栏，集成面包屑、居中拖拽区、唯一主题切换按钮（支持浅色/暗色及 `auto` 实时跟随系统配色变化）、多选项语言下拉选择器与窗口控制按钮；左侧导轨在 52px 纯图标态与 172px 展开态间平滑切换，补齐 `aria-current` 与 `aria-expanded` 语义且快捷键提示不被裁切。
- 所有破坏性删除、回滚与高风险动作（删除主机、删除/放弃 SFTP 修改、删除保险箱凭据、删除连接器、删除模型提供商、删除工作流、回滚快照，节点晋升严选、初始化发布主机、轮换或撤销订阅链接、删除订阅源/分流方案，以及探针中枢兜底主机 `/probe/*` 初始化与探针密钥轮换）统一弹出应用内 `<ConfirmDialog>` 确认；左侧导轨与 `⌘K` 全局命令面板完整集成「主机管理 / 工作流 / 节点与订阅 / 设置」四大一级入口及「探针中枢设置」一键直达，所有密钥字段统一使用带显隐切换与关闭擦除能力的 `<SecretInput>`，彻底消除浏览器原生阻塞弹窗。

### 核心设计机制
- 无头 HTTP 桥接（含 `coder/websocket` 终端升级）在每次进程启动时生成 32 字节密码学随机十六进制会话令牌，经首屏 HTML `<meta name="rh-bridge-token">` 注入前端；全部 RPC、Agent、SFTP 与实时事件/WebSocket 端点强制校验 `Authorization: Bearer`（流式与下载端点兼容 `?token=`），仅健康检查保持免鉴权，CORS 响应头严格限制于本地回环与桌面协议白名单来源，并显式通过 `Access-Control-Expose-Headers` 暴露 `X-RouteHelm-Settings-Rev` 供前端读取配置版本，阻断恶意网页跨站劫持本地控制面。
- 桌面端基于 `Wails v3.1.0`（`@wailsio/runtime 3.1.0`，暴露 13 个类型化后端服务、179 个方法与 30 项事件（全面切换至 `FlowService` 与 `flow:*` 实时事件并彻底移除旧工作流契约与过时垫片，同时保留全模块主机/订阅/探针/终端/Agent/设置/更新服务及 `ApproveHITLWithScope`/`ApproveHITLBatch`/`RejectHITLBatch`））运行，无头端通过 JSON-RPC + 512 槽位终态事件保护 SSE（快照派发免持全局锁、`evictMu`/`sendMu` 原子防并发槽位窃取与 `sse:reconnected` 重连同步）+ `github.com/coder/websocket v1.8.14` 保持 100% 契约一致（注册 `agent:ui_nav` 与 `settings:preview`，无头模式终端字节流专走鉴权 WebSocket，后端命令面板按 `[ipv6]:port` 规范拼接 IPv6 目标）。前端采用 `React 19`、`TypeScript 5.8`、`Vite 7` 显式生产 esbuild 压缩（`dist` 总量进一步瘦身至 **`3.26 MiB`**，`FlowWorkspace` 仅 `89.33 KiB`，清理 22 份旧流程前端文件与 2,902 行旧独立预览桩）+ 路由与组件级 `React.lazy`（Route A 统一封装 `34` 项），冷启动首屏仅加载 3 项核心静态资源且 `dist/` 彻底零 `xyflow`/`elk`/`parse5`/`rehype-raw`/画布文件；彻底卸载第三方图编排框架后剥离调试符号的纯 Go 生产二进制降至 **`26.79 MiB`**（`28,094,976` 字节，较 `45.13 MB` 基线缩减 **`40.6%`**）；建立可见 `<DataDir>` 与可清理 `<CacheDir>` 路径隔离体系（`webview2/` 缓存与连接器缓存归入 `<CacheDir>`，CLI/Env 指定临时数据目录时自动将 `BootstrapPath` 隔离在目标目录内部、绝不污染系统级 `bootstrap.json`，缺失目标目录自动回退标准解析；支持同目录 `portable.flag`、首次启动目录确认、打开数据库前自动只读复制旧 `~/.routehelm` 含主库与非空 `-wal` 及凭据/配置/技能/连接器、受 `.defaults_seeded` 保护的一次性默认官方流程实体化，Windows NSIS 卸载精确移除程序文件并默认保留用户 `data/`，顶栏提供可点击 `<DataDir>` 流程目录胶囊）；运行时采用基于 `useSyncExternalStore` 的外部状态库、单例 `WailsEventHub` 主题过滤及 `document.hidden` 托盘隐藏态暂停高频刷新与有界待刷队列（`<= 256` 帧并在恢复可见时单次刷新）；桌面端通过 Wails 原生同步前置钩子 `RegisterHook(WindowClosing)` 与 `quitting` 原子标记实现 `ui.closeToTray` 窗口隐藏至系统托盘（不中断后台探针 WS 与定时工作流）、防误关弹窗「后台继续运行（收起至托盘）」及随语言实时刷新的动态双语托盘菜单、`Tailwind CSS v4.3`、`lucide-react` 与 `ESLint 9` 扁平规则（`no-restricted-imports` 严格守卫 Route A 封装边界）。

### 确定性验收规则与异常边界
1. 无头模式下未携带有效随机令牌访问任意 RPC/Agent/SFTP 接口必须返回 `401`，携带非本地第三方 `Origin` 的跨站请求不得获得通配符放行头；合法本地 Origin 预检正确暴露 `X-RouteHelm-Settings-Rev` 且页面加载控制台零异常。
2. 仅顶栏存在全局主题入口且 `auto` 主题随系统配色即时联动；UI 边界静态扫描（`90` 受控文件 / `34` UI 封装）100% 通过，冷启动首屏仅加载 3 项核心静态资源，压缩 `dist` 稳定在 `3.26 MiB` 且禁包数为 `0`，裁剪发布二进制稳定在 `26.79 MiB` 级，隔离测试与视觉巡检 100% 不污染全局 `bootstrap.json`，运行期零硬编码旧路径残留且卸载完整保留用户数据目录，托盘最小化与双语菜单切换无竞态，在 `1280x800`、`720x800` 与 `390x844` 视口下零横向溢出、零控件重叠。

#### 4.2 ⌘K 命令面板与底部可折叠全局实时日志条
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_SHELL_PALETTE_LOG`

提供支持键盘上下导航与本地化分组的 `Ctrl/Cmd+K` 全局命令面板，以及跨页面常驻、支持筛选送诊与展开状态记忆的底部实时日志抽屉（32px↔186px）。

### 业务场景与交互流程
- 在任意界面按下 `Ctrl/Cmd+K` 即可按主机名、规范化 IPv6/IPv4 地址、官方流程模板或设置分组模糊检索，支持 `ArrowDown`/`ArrowUp` 高亮切换条目并回车直达，分组标签与「添加主机」引导副标题均完整双语本地化。
- 窗口底部常驻 32px 实时日志条展示最新脱敏事件与告警计数，点击展开至 186px 后支持分类与关键词筛选、清晰空状态提示，以及将当前已筛选的异常日志集合附带上下文一键发给 Agent 诊断。

### 核心设计机制
- 后端维护线程安全的环形日志总线并通过桌面事件 / 带令牌鉴权的 SSE 实时推送；`LogBus.Publish` 强制经扩展零信任脱敏器清洗后设置内部非导出预脱敏标记（`preScrubbed`），阻断任何绕过总线的直接日志发射跳过脱敏；前端经外部运行时状态库与单例事件总线按主题订阅，并在 `document.hidden` 隐藏态直接写入有界队列避免暂停动画帧积压。
- 底部日志条展开/折叠偏好持久化记忆，在 100vh 锁栏结构下始终锚定窗口底缘，不随主工作区滚动消失。

### 确定性验收规则与异常边界
1. 按 `Ctrl/Cmd+K` 后支持 `ArrowDown`/`ArrowUp` 键盘导航、模糊检索命中跳转与 `Esc` 立即关闭，分组徽章与副标题在双语下无硬编码残留。
2. 展开底部日志条后高度稳定为 186px 且跨刷新记忆状态，按筛选条件点击送诊仅携带过滤后日志且全程不含明文凭据或等宽区非 ASCII 错位。

#### 4.3 自动化多屏视觉巡检脚本与回归流水线
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1 ｜ 验收命令：`go build -tags production -o bin/routehelm-audit.tmp ./cmd/routehelm && node -e "const {execFileSync}=require('child_process'),fs=require('fs');try{execFileSync(process.execPath,['scripts/visual-audit.mjs','--verify','--bin','bin/routehelm-audit.tmp'],{stdio:'inherit'})}finally{fs.rmSync('bin/routehelm-audit.tmp',{force:true})}"` ｜ ID：`F_VISUAL_AUDIT_PIPELINE`

提供仓库内可复用的自动化多屏视觉与几何巡检流水线，自动拉起隔离态桌面后端并抓取浅/暗双主题全部核心界面截图与结构化健康报告。

### 业务场景与交互流程
- 研发或视觉评审代理在任意 UI/交互改动后运行单条巡检命令，无需手工点击或准备测试数据，即可在本地一次性产出 12 张 1280×800 浅/暗色核心页面截图（覆盖主机工作台、Agent 能力就地弹窗、模型选择器、`@` 提及补全、会话历史、Flow v2 极简两栏活剧本、740px 居中多文件编辑弹窗与外观/通用存储/Agent 设置页）。
- 巡检结果同时输出结构化 JSON 几何体检报告，供后续独立视觉评审代理与 Figma v2 基准逐屏比对迭代。

### 核心设计机制
- 基于 `Playwright`（`@playwright/test ^1.58.0` / `1.65.1`）驱动无头 Chromium，自动编译并拉起隔离 `-tags production` 临时二进制与临时运行主目录（绝不触碰用户工作区 `data/`、真实 `<DataDir>`、全局 `bootstrap.json`、历史旧目录或运行中正式可执行文件），内置本地 Mock Magpie SSE 服务并灌入多主机、多分支工作流与富 Markdown/工具轨迹会话夹具，执行完毕在 `finally` 中彻底清理子进程、临时二进制与临时目录。
- 内置 6 类硬性 DOM 几何与语义断言：桌面 `100vh` 视口锁栏、底部日志条与 Agent 输入卡视口内完整可见、零横向溢出、零下拉控件碰撞、零 `.mono` 等宽区 CJK 混排以及点击能力按钮原地保留主工作台。

### 确定性验收规则与异常边界
1. 执行巡检命令全自动完成启动、灌数、12 屏抓图、断言与优雅退出，退出码为 `0` 且不污染工作区或用户真实配置目录。
2. 任一界面出现横向溢出、控件碰撞、底部栏出视口或等宽区中文混排时，报告明确记录违规界面与坐标明细并以非零退出码阻断验收。

#### 4.4 高保真桌面 UI 精修、全套原味 prompt-kit 与 Flow v2 极简桌面体验
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、8.3 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_UI_POLISH_V2`

全面对齐 Figma v2 与 Linear 级桌面工艺质感：精简收敛至 34 项 Route A UI 封装原语（涵盖基础组件与全套 10 项 MIT `prompt-kit` AI 对话原语，彻底移除已废弃的 6 项前端画布原语）、全视图双语本地化零枚举裸露、376px 抽屉五态零卡顿对话与 D8 三级审批减负/`/flow` 闭环，以及 Flow v2 极简两栏活剧本（208px 左栏、44px 单行顶栏配可点击 `<DataDir>` 胶囊、1 行内联主机选择弹层零脏态切换、按需 740px 居中多文件编辑弹窗不挤压主区且与 AI 抽屉无冲突共存、一次性行级 Diff 信任弹窗、原位运行与失败恢复条及高对比度按主机隔离离线二维码交付）的旗舰桌面体验。

### 业务场景与交互流程
- 桌面端任意视图在 `zh-CN`/`en-US` 与浅/暗双主题下保持 100vh 严丝合缝锁栏：外观预设、通用设置 6 组下拉、凭据类型与作用域、连接器鉴权与已学习接口徽章、主机网络模式、命令面板分组及Flow v2 左栏/内联主机弹层/740px 居中多文件编辑弹窗/行级信任 Diff/存储设置卡与统一审批卡全部展示精准自然语言标签，零原始枚举键与重复词前缀。
- 376px Agent 抽屉采用圆润浮动胶囊 `PromptInput` 与 Base UI 工具提示，在较长英文文案下底栏控件仍稳居单行，五态回复生命周期、默认折叠 `Reasoning`/`Tool` 原语、离线高亮 `CodeBlock` 复制反馈、已配置分页选模浮层、三键操作栏（复制/撤回重发/从此分叉）与回底悬浮按钮协调克制，`InlineVaultInputCard` 标题独占首行零挤压，宽 7 列 Markdown 表格具备容器内横向滚动与清晰提示，`HitlDiffModal` 底部批准栏始终留在视口内；全应用所有危险删除与回滚统一收口为精致应用内 `<ConfirmDialog>`。

### 核心设计机制
- 收敛 Route A 薄封装层至 34 项统一 UI 原语（`@base-ui/react ^1.9.0` + 10 项 MIT `prompt-kit` + `Tailwind CSS v4.3` + `lucide-react` + `class-variance-authority`，零 `@radix-ui/*`、零 WASM、零运行时 CDN、60 项 `--rh-*` 语义令牌零缺失、完整遵守 `prefers-reduced-motion`），90 份受限业务视图 100% 通过 `ESLint 9` 零警告、UI 边界静态门禁与 `Vitest 5.1`（26 套件 / 177 单测），彻底清理 22 份旧流程文件后生产压缩 `dist` 降至 **`3.26 MiB`**（`FlowWorkspace` 仅 `89.33 KiB`）、冷启动首屏仅加载 3 项核心静态资源、彻底零 `xyflow`/`elk`/`parse5`/`rehype-raw`/画布产物、裁剪发布二进制降至 **`26.79 MiB`**（`-40.6%`），376px 抽屉内分叉确认弹窗、紧凑 FIFO 队列条、运行中排队/立即发送、截断继续生成横幅与 L1 首选按钮翻转零横向溢出，支持 `rh-locale` 零闪烁预水合、外部状态库与隐藏托盘休眠，涵盖 Flow v2 极简 2 栏与 740px 居中多文件编辑弹窗（与 AI 抽屉共存）、行级 Diff 信任弹窗、存储与托管 `sing-box` 设置卡、6 维自动标签动态筛选条与 `/flow` 救援闭环、Clash/Mihomo 与分流模拟器、SSH 分屏广播与 SFTP 权限/Shiki 预览、系统托盘设置、探针中枢与 13 项 Agent 能力、节点与订阅四标签工作台（含亮暗双语与纯 ASCII 掩码 `********`）、单行失败策略与历史选择器、激活批次标签、单关闭按钮弹窗、中文网卡名/地区与本地路径无损分离（零 `[non-ascii-redacted]`）及离线二维码静区严格满足浅/暗双主题高对比度规范。
- 优化桌面字体栈、滚动容器 `minWidth: 0` 约束与等宽纯 ASCII 隔离，确保所有局部组件遵循 `.spec/tokens.css` 60 项语义变量且通过 Playwright 12 屏双主题自动化视觉审计。

### 确定性验收规则与异常边界
1. 在 1280×800 浅/暗双主题与 `zh-CN`/`en-US` 双语下，全部 12 屏自动化视觉巡检与全流程交互验证保持 `0` 违规、`0` 横向溢出、`0` 控件重叠、`0` 缺失 CSS 变量与 `0` 控制台报错。
2. 376px 英文 Agent 抽屉底栏控件顶边距完全齐平（单行不折行），宽表格与确认卡不撑宽抽屉，全应用确认交互 100% 经 `<ConfirmDialog>` 完成，UI 边界静态检查覆盖全部 34 项原语与 90 份业务文件 100% 通过。

### 5. 凭据保险箱与全链路脱敏 `[M_VAULT]`

SQLite WAL v15（零 CGO、5 张 Flow v2 本地状态表、6 复合索引与启动+24h 留存清理且保护活跃/待确认运行）、DPAPI 与 Argon2id AES-256-GCM 隔离凭据、两阶段主密钥轮换、128 槽临时句柄、全表引用防删、Zero-Alloc 脱敏快路径、Vault.ScrubSourceCode 源码脱敏、Vault.ScrubJSON 全库 JSON 列结构化防损坏脱敏与 $RH_SECRETS_FILE 0600 凭据桥

#### 5.1 DPAPI/Argon2id + AES-256-GCM 凭据保险箱与全链路脱敏
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：无 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_VAULT_STORE`

集中加密隔离各类敏感凭据并统一以 `vault://` 句柄流转，提供会话/连接器双维隔离的加密内存临时句柄、两阶段容错主密钥轮换、真实凭据轮换弹窗、含探针与工作流在内的全作用域引用保护及流式滚动脱敏与预写日志截断清洗。

### 业务场景与交互流程
- 用户在新增/编辑主机浮层、对话内阻塞式零信任凭据卡（`InlineVaultInputCard`）、外部服务连接器设置、模型提供商配置或「设置 · 凭据保险箱」录入敏感凭据后，系统即刻加密转换为 `vault://ssh/...`、`vault://sub/...`（订阅源链接与发布令牌）、`vault://node/...`（节点凭据）、`vault://connector/...`、`vault://providers/...`、`vault://probe/...`、`vault://api/...`、`vault://proxy/...` 或 `vault://secret/...` 句柄并仅展示脱敏末位摘要。
- 在凭据保险箱台账可查看每条凭据被主机、模型提供商、外部服务连接器或工作流节点引用的准确计数（全本地化作用域与类型列、单复数准确），点击「轮换」打开真实的「轮换保险箱凭据」模态弹窗（支持密码或私钥+口令输入并在关闭/卸载时立即清空内存）原地更新密文，点击「删除」需先经统一 `<ConfirmDialog>` 确认且仅在零引用时放行。

### 核心设计机制
- 存储底座升级至 **SQLite WAL v15**（`modernc.org/sqlite v1.62.0`，Pure-Go 零 CGO、新增 `flow_bindings`/`flow_schedules`/`flow_trust`/`flow_runs`/`flow_run_steps` 5 张本地流程状态表与目录解耦、常规同步、内存临时存储、16 MiB 页缓存、64 MiB 预写日志上限、关闭前统计优化、6 组复合索引、目录只读迁移安全复制主库与非空 `-wal` 并跳过易失 `-shm`、在线一致性快照导出与预写日志截断检查点，以及启动时与 24 小时周期有界留存清理——严格保留待审批/待信任/待录凭据的活跃运行记录）；主密钥在 Windows 下经 `golang.org/x/sys` 调用系统 DPAPI 保护、跨平台经 `golang.org/x/crypto` Argon2id（`RHK1` 格式）派生，主密钥轮换采用两阶段容错提交并纳入备份快照，回滚前执行只读可解密性预检（`VerifySnapshotDecryptable`）；凭据载荷采用 AES-256-GCM 认证加密落库。`probe` 作用域在存储规范化与脱敏句柄正则中显式保留，确保 `vault://probe/` 句柄既不被错误改写也不被脱敏器误抹。
- 全局脱敏器具备 **Zero-Alloc 零分配快路径**（无敏感命中的高频遥测结构体与常规字符串实现 `0 B/op`，28.8k 遥测帧零 GC 抖动，并同步清洗 SSH 流式块状态字段与 `LogBus` 内部 `preScrubbed` 防绕过校验），并新增双专用脱敏通道：① 源码安全脱敏 `Vault.ScrubSourceCode` / `ScrubSourceAny`（精准清洗已注册活跃/临时保险箱密钥、真实多行 PEM 私钥、URL 凭据、认证头与已知提供商 API 令牌，同时保护 Shell `${VAR:-}`、YAML `{{...}}` 占位符与 `awk` 脚本语法不被误损）；② JSON 结构感知脱敏 `Vault.ScrubJSON`（使用 `UseNumber()` 保护 64 位数值精度、只递归清洗字符串值并禁止正则吞食 JSON 转义反斜杠 `\`，全 6 份存储层 JSON 列均切换为 `ScrubJSON` 彻底杜绝二次脱敏破坏合法 JSON），配合 Flow v2 `$RH_SECRETS_FILE` `0600` 远端拉取清除入库桥接，完整覆盖 Bearer/Basic 认证头、Cookie/Set-Cookie、常见密码/秘钥键值对、数据库连接串、双重转义 JSON 及词边界敏感字段，并配备跨分片 SSE 流式滚动脱敏器与 Gob 编码安全等长脱敏器（`ScrubBytesInPlace`，在保留 `vault://` 句柄前提下以等长星号替换二进制检查点载荷中的明文而不破坏跨重启反序列化），脱敏写库后主动截断数据库预写日志防止历史页残留明文。外部 API 响应敏感字段与响应鉴权头加密暂存于 10 分钟 TTL、上限 128 槽的 LRU 内存区并按 `{SessionID, ConnectorID}` 双维作用域隔离，淘汰、消费或过期时原地清零敏感字节；对订阅链接（`vault://sub/*` + `KindSubscriptionURL`）、发布令牌（`vault://sub/*` + `KindPublishToken`）、节点凭据（`vault://node/*` + `KindNodeSecret`）以及探针写入主密钥（`vault://probe/*` + `KindProbeWriteSecret`）与桌面端只读令牌（`vault://probe/*` + `KindProbeReadToken`）实施严格跨作用域与跨类型隔离校验（阻断越域绑定 `vault://ssh/*` 或将探针读写令牌误绑为 CF API 令牌）；删除凭据前通过可扩展引用扫描器联检主机、配置（含 `probeHub.*`）、工作流步骤及其 Copy-on-Insert 自包含 `InlineDef`（含 `Runner.HTTPPath`、`Runner.SubflowInputMap`、`Runner.Template` 与 `args`/`envMap`/`inputValues`）、自定义节点库及三张订阅表（`SubscriptionVaultRefScanner`），阻断误删仍在使用的凭据。

### 确定性验收规则与异常边界
1. 经新增/编辑主机、真实轮换弹窗、内联凭据卡、连接器注册、探针凭据写入或临时句柄转正全链路写入/轮换凭据后，配置文件、会话库、预写日志、SSE 流与日志总线中明文字节泄露数严格为 `0`，`vault://probe/` 句柄完整保留且跨会话/跨连接器读取 `vault://ephemeral/` 硬拒绝。
2. 试图删除仍被主机、模型提供商、外部服务连接器、探针中枢、工作流/自定义节点或订阅源/节点池/发布配置引用的凭据时返回明确引用冲突错误，跨作用域/跨类型绑定凭据被硬拒绝；两阶段主密钥轮换中断可安全恢复且不损毁既有密文。

### 6. 主机资产与全能运维工作台 `[M_WORKBENCH]`

232px 资产树（SQLite v15 双层 6 维自动标签与动态频次筛选）、主机概览一键直跳 Flow v2 并预选该机（零多余启动弹窗）、托管 sing-box 1.14.3 AnyTLS+REALITY 与 VLESS 真实本机网卡快测（自动避开 TUN/虚拟网卡并分协议写入节点池）、真实上游 cf-probe v1.1.4 与 CF-Server-Monitor 心跳核验、SSH 单飞连接池与 SFTP 父目录自动创建、@xterm/xterm 6.0 与离线高亮 SFTP

#### 6.1 232px 资产树、SQLite v15 双层 6 维自动标签、4 模式 SSH 通道与动态筛选条
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、5.1 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_HOST_TREE_IMPORT`

提供 232px 紧凑主机列表树、SQLite v15 双层标签强隔离体系（配 6 组复合索引与有界留存保护）（手动标签 100% 不自动覆写，独立 6 维自动标签幂等沉淀与静音防复活）、动态频次角色/标签筛选条、IPv6 规范化存储与展示、4 模式 SSH 管理通道策略与控制台备注、支持清空可选字段与自动标签静音/恢复的主机编辑浮层及多选批量操作栏。

### 业务场景与交互流程
- 左侧资产树以清爽条目展示主机名、地区/用途、规范化地址（IPv6 统一渲染为 `[ipv6]:port`）、实时微负载、活跃 SSH 终端标识，以及**合并展示的手动标签与生效自动标签（每台主机上限 3 枚 + `+N` 展开）**；搜索框下方提供**动态频次排序的角色 + 生效标签筛选条**（零空标签占位，自动排除已静音维度），支持侧栏折叠、每条主机悬停编辑图标、右键菜单及勾选多机后的批量操作条。
- 在「新增主机」与「编辑主机」浮层除常规元数据与凭据保险箱模式外，提供 **SSH 管理通道策略** 4 选 1 控件：`跟随系统路由 (system)`、`SOCKS5·HTTP 代理 (proxy)`（校验 `socks5://`/`http://`/`https://` 且拒收嵌入式明文凭据）、`SSH 跳板机 (jump)`（下拉自动排除当前主机本身并在保存期拦截多跳环路）、`绑定本机网卡直连 (direct_nic)`（实时调用 `ListPhysicalNICs` 枚举非 TUN 本机网卡及本机 IP），同时支持记录可选云商控制台链接（`consoleUrl`）与备注（`consoleNote`）。
- 编辑主机浮层支持显式清空任意可选元数据、联动调整网络模式、保留/轮换或切换已有保险箱凭据，并独立呈现 6 维自动标签（`net_env` 网络环境、`ip_type` IP 类型、`ip_risk` 风控等级、`unlock` 解锁能力、`speed` 测速档位、`probe` 探针状态）一键静音与恢复操作，与手动标签 100% 隔离互不覆写；Agent 亦可经 `vps_create_host`、`vps_update_host`（含 `mutedAutoTags` 隔离设置）与 `vps_rotate_credential` 协同管理。

### 核心设计机制
- **SQLite Migration v9 与 4 模式纯标准库 SSH 传输层**：向后兼容扩展主机表记录 `sshRouteMode`、`sshProxyUrl`、`sshJumpHostId`、`sshBindNic`、`consoleUrl` 与 `consoleNote`；传输拨号层实现零外部依赖 4 模式路由：`system` 走标准系统路由；`proxy` 支持 RFC 1928 SOCKS5 与带缓冲 HTTP CONNECT（对 `https://` 代理执行真实 `TLS 1.2+` 握手防明文降级、拒收 URL 内嵌 `user:pass@` 且报错全量脱敏）；`jump` 经连接池拨号并通过跳板连接转发，实施保存期与运行期双重环路检测（`ErrJumpCycle`）及最大 3 跳深度上限；`direct_nic` 经精确虚拟/TUN 适配器过滤（避免误伤 Windows `Local Area Connection` 等真实网卡）绑定指定本机网卡本地地址直连。
- **SQLite v15 双层标签隔离、并发防覆写与外部状态切片**：主机表独立存储手动标签字段与 6 维自动标签结构（含每个维度的双语标签、语义色调、数据来源、更新时间与 `muted` 静音集合），由统一提取器从单机检测、单步试跑、工作流步骤与探针心跳同源产出；`UpsertHostAutoTags` 保证同维度复检幂等覆写、条件消失自动摘除且绝不复活已静音维度；`HostService.SetHostMutedAutoTags` 在接口边界严格校验 6 个规范维度（非法维度返回 HTTP `400`）并广播 `vps:updated`；常规编辑 `UpdateHost` 写入前显式剥离陈旧自动标签缓存，杜绝并发探针/工作流写入被旧表单覆写；前端主机树经 `useSyncExternalStore` 细粒度订阅实时遥测切片，增量心跳绝不触发全应用顶层重绘。
- **规范化、清空语义与变更联动**：统一去除 IPv6 外层方括号存储并按规范去重，前端统一展示为 `[2001:db8::1]:22`；`replaceOptional` 支持持久化清空可选字段；修改地址、端口或鉴权凭据时重置陈旧 TOFU 指纹与探针快照并重探，而仅调整 SSH 管理通道路由时保留既有 TOFU 指纹并触发异步重探验证新链路。

### 确定性验收规则与异常边界
1. 录入 `[2001:db8::1]` 端口 `2222` 规范存储并统一展示；在新增/编辑主机浮层切换 4 种 SSH 管理通道策略（含读取真实非 TUN 本机网卡列表、排除自身的跳板机选择及控制台链接/备注）可完整持久化至 SQLite；配置多跳跳板环路（如 `A -> B -> A`）或超过 3 层深度在保存期与拨号期均被硬拒绝。
2. 删除主机强制经 `<ConfirmDialog>` 二次确认；`proxy` 模式拒收内嵌明文凭据 URL 并对 `https://` 代理强制 TLS 1.2+ 握手；仅变更管理通道路由时不破坏既有 TOFU 主机指纹。

#### 6.2 主机统一标签与增强画像、本机网卡直连探活、隐私 IPQuality 与增量只读验机
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_HOST_OVERVIEW`

集中呈现单台主机的统一标签卡（6 维生效自动标签带来源提示与一键静音/恢复 + 已静音恢复条 + 独立手动标签）、双通道分离诊断、零 YABS 快速 POSIX 系统与容器画像、隐私模式 `xykt/IPQuality` 多源风控与解锁矩阵、协议快测摘要、原子分维度增量合并，以及顶栏一键「只读验机 (①②)」与「5 步上线 (①→⑤)」工作流移交入口。

### 业务场景与交互流程
- 选中主机进入「主机概览」页签，顶部提供快捷流水线操作条：点击 **「只读验机 (①②)」** 仅增量刷新系统画像、本机网卡直连与 IPQuality 维度，绝不覆盖或清零已有的协议部署、快测或探针维度并实时刷新对应自动标签；点击 **「5 步上线 (①→⑤)」** 一键直跳 Flow v2 工作台并自动打开 `vps-5step-onboarding` 预选当前真实主机（零多余启动表单弹窗）。
- 界面将 **「本机网卡直连探活」** 卡（直连可达状态、直连 RTT、本机网卡路径自证如 `以太网 | 192.168.x.x` 及单独直连复测按钮）与 **「SSH 管理通道」** 卡（当前路由模式徽章与管理通道延迟）清晰分离，彻底杜绝将代理或 TUN 路由延迟误判为本机直连可达性。
- **「系统与容器画像」** 卡在 1–2 秒内展示 OS/内核/架构、`Podman`/`Docker`/虚拟化环境、`systemd`/`OpenRC`/`none` 服务管理器、CPU 型号与核心/负载、内存与 Swap、磁盘、BBR/队列调度、真实双栈公网出口 IPv4/IPv6 与 `NAT` 徽章、`/etc/resolv.conf` DNS 健检（命中容器 ULA IPv6 DNS 如 `fd91::` 即显式发出琥珀告警）及控制台快捷链接/备注；**「IP 质量与风控解锁」** 卡展示双栈出口、ASN/归属地、原生/广播与住宅/机房画像、多源风控评分（IPPure、Scamalytics、ipapi.is 等，单源限流或缺失 IPv6 时仅显示温和降级标识而不中断报告）、黑名单状态（降级/未检出零误报红色危险）及 6 项 AI/流媒体解锁矩阵；存在协议快测记录时并列呈现快测摘要与 TUN 绕过自证徽章；「标签与分类」卡片清晰区隔生效自动标签（悬浮展示提取来源与更新时间、点击即可一键静音并即时从侧栏/筛选/选择器隐藏）、已静音维度恢复芯片与手动标签（100% 不受自动复检影响）。

### 核心设计机制
- **Step ① 零 YABS 快速只读画像与本机网卡直连探测**：远端采集脚本坚持纯 POSIX `sh` 零依赖（适配 Debian/Ubuntu/Alpine/Podman、全量安全引号转义消除命令注入），检测 `/run/.containerenv`、`systemd`/`OpenRC`、3 秒超时公网出口 IPv4/IPv6（对比本机网卡地址自动识别 `isNatEgress`）、DNS 异常告警与基础工具集；单机探测通过并发多路复用与 SSH 连接池复用单一加密通道并行采集，大幅压缩重复握手耗时，并复用 SSRF 安全长连接 HTTP 池；本机端提供 `ListPhysicalNICs` 与 `ProbePhysicalDirectTCP`，绑定非 TUN 本机网卡发起 TCP 探活并输出 `tunBypassVerified` 路径自证。
- **Step ② 隐私模式 `xykt/IPQuality` 与原子分维度增量合并**：远端以 `-p` 隐私模式运行（严禁上传公开网页报告，配置 `trap` 确保退出清理临时 JSON 文件），单源限流（如 Scamalytics `-1`）或单栈环境仅标记局部 `degradedSources` 绝不触发整机中止；`Store.MergeHostProbeDimensions` 在持有真实保险箱脱敏器下按 `hostfacts`/`directProbe`/`ipQuality`/`protocolDeploy`/`speedtest` 维度原子合并写回 `probe_json`，新机未探测仍维持中性 `未探测` 占位与超额流量警示。

### 确定性验收规则与异常边界
1. 对已含快测与手动标签的主机点击「只读验机 (①②)」后，SQLite 与界面同步更新系统画像、直连、IP 质量与对应自动标签（已静音维度永不复活），同时 100% 完整保留既有快测结果与手动标签零覆盖；点击「5 步上线 (①→⑤)」直达 Flow v2 `vps-5step-onboarding` 并自动预选当前真实主机（无多余启动弹窗，切换后清除移交态不重复重放）。
2. 中文 Windows 本机网卡名（如 `以太网`）与等宽纯 ASCII IP 拆分展示，全页 `.mono`/`code`/`pre`/`kbd` 中文数为 `0` 且无 `[non-ascii-redacted]` 泄漏；单源风控限流或降级黑名单仅呈温和降级徽章而不阻断整份只读体检报告。

#### 6.3 按需点击连接 SSH PTY 终端、快捷指令库、双机分屏安全广播与划选送诊
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_HOST_SSH_PTY`

基于 `golang.org/x/crypto/ssh v0.59.0` 真实 SSH 客户端、前端 `@xterm/xterm ^6.0.0` + `@xterm/addon-fit ^0.11.0` 与无头 `github.com/coder/websocket v1.8.14` 提供按需点击连接的加固型交互式 PTY 终端，默认打开页签不自动拨号，支持显式连接、切机后台不断连保活、持久化快捷指令库、双机分屏对比与断开即复位的安全广播输入、剪贴板快捷键、字号热更新缩放及划选报错一键送诊 Agent。

### 业务场景与交互流程
- 首次打开单机「SSH 终端」页签或切换至尚未建立连接的主机时，系统绝不自动发起 SSH 拨号，而是呈现居中的「SSH 终端未连接 / Ready」就绪面板，清晰展示主机名称、纯 ASCII 等宽 `user@host:port`（IPv6 规范为 `[ipv6]:port`）、绑定 `vault://ssh/...` 句柄徽章与主按钮「连接 SSH 终端 / Connect SSH」。
- 用户主动点击「连接 SSH 终端」后按需懒加载 `@xterm/xterm` 建立真实 PTY 会话并呈现交互终端、持久化快捷指令栏（缺省预置 4 条只读指令，点击「管理快捷指令」增删改并经高风险确认保存至 `settings.json`，清空为空数组 `[]` 不复活默认项）与工具条（重连、断开、双机分屏挂载第二台主机、默认关闭的同步广播输入开关及醒目安全警示条、发送给 Agent、字号缩放与 `Ctrl+Shift+C`/`Ctrl+Shift+V` 复制粘贴）；切换至其他主机（已连接主机→未连接主机→回到已连接主机）或切换至概览/SFTP 页签后返回时，已建立的活跃 PTY 会话立即无缝恢复挂载且绝不触发未连接主机的自动拨号；点击「断开」干净关闭连接并回到就绪连接面板。

### 核心设计机制
- 前端按主机跟踪活跃会话池与已挂载状态，仅在显式点击连接或主机已存在后端活跃 PTY 会话时才挂载终端并恢复回滚缓冲，并在断开连接后自动回收终端大块内存缓冲（仅保留 `4 KB` 尾日志，重连时防重复拼接）；从其他主机切回已活跃主机时同步恢复活跃主机标识，确保即便远端意外断开或鉴权报错也能完整保留终端回滚内容与报错横幅而不被冲刷回空面板。
- Go SSH 拨号器完整支持 4 模式管理通道传输（`system`、`proxy` [SOCKS5 与 TLS 1.2+ HTTP CONNECT]、`jump` [防环与 3 层深度上限]、`direct_nic` [非 TUN 本机网卡直连]），内置按 `(hostID, vaultRef)` 索引的 **SSH 单飞拨号与 5 分钟空闲连接池及复用 SFTP 客户端**（以原子引用计数 `inUse` 与加锁获取守卫确保空闲驱逐绝不中途关闭在用命令或 SFTP 传输，且复检关闭态杜绝并发竞态），强制设置握手截止时间、绑定 `ctx.Done()` 及时关闭挂起套接字并执行有界心跳保活；桌面端经 Wails 事件推送字节流，无头端专走 `coder/websocket` 鉴权通道（避免 SSE 重复广播）；鉴权凭据仅在 Go 侧按 `vault://` 句柄临时解密配合 TOFU 指纹校验。

### 确定性验收规则与异常边界
1. 打开未连接主机的「SSH 终端」页签或连续切换多台未连接主机时，后端 `OpenOrAttachPTY` 调用次数严格为 `0`；点击「连接 SSH 终端」后成功建连交互，支持字号同步 PTY 尺寸与剪贴板快捷键。
2. 已连接主机 A 切至未连接主机 B 再切回主机 A 时，主机 B 零自动拨号且主机 A 保持活跃不断连（远端断开时完整保留终态报错与回滚缓冲）；主动点击「断开」、关闭分屏、切换主机或卸载终端时同步广播输入强制自动复位关闭并移出广播组（杜绝误广播串台），回到就绪连接面板且切回页签不再自动重连。

#### 6.4 真实 SFTP 文件管理、拖拽进度、受限权限、离线高亮语法预检与单机日志
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_HOST_SFTP_LOGS`

提供受速率与体量保护的真实 SFTP 远端文件管理（含新建目录、拖拽上传与分块实时进度条、受限八进制权限修改、带行号与纯 JS 离线语法高亮预览的 `.bak` 自动备份编辑器及保存前 JSON/YAML 语法阻断），并配套全运行状态本地化的单机流程与风险阈值拦截日志视图。

### 业务场景与交互流程
- 在单机「SFTP 文件」页签默认从安全 `/` 根目录起步，支持浏览目录、弹窗新建远端文件夹、点击或拖拽本地文件上传（呈现拖放遮罩与实时分块 `sftp:progress` 进度条，取消时准确上报已传字节）、下载远端文件、打开「修改权限」弹窗（八进制与 9 位 `r/w/x` 双向联动并调用 `SFTPService.Chmod`）、带行号槽与纯 JS 离线 Shiki 语法高亮预览的在线文本编辑（保存 JSON/JSONC/YAML 前自动执行语法校验，存在语法错误直接展示行号错误条并阻断保存）及 `.bak` 自动备份；删除远端文件或放弃未保存编辑均经共享 `<ConfirmDialog>` 二次确认。
- 在单机「流程与日志」页签集中查看该主机的历史工作流执行记录（含 `passed`/`succeeded`/`partial`/`aborted`/`failed`/`circuit_broken`/`rolled_back`/`interrupted` 全量本地化状态徽章）与脱敏操作日志，并在接口异常时清晰展示行内错误提示。

### 核心设计机制
- 基于 `github.com/pkg/sftp v1.13.1` 的 Go SFTP 客户端对文件读写强制施加 `io.LimitReader` 体积上限保护与 100ms 分块 `sftp:progress` 节流；`SFTPService.Chmod` 严格校验 `^0?[0-7]{3}提供受速率与体量保护的真实 SFTP 远端文件管理（含新建目录、拖拽上传与分块实时进度条、受限八进制权限修改、带行号与纯 JS 离线语法高亮预览的 `.bak` 自动备份编辑器及保存前 JSON/YAML 语法阻断），并配套全运行状态本地化的单机流程与风险阈值拦截日志视图。

### 业务场景与交互流程
- 在单机「SFTP 文件」页签默认从安全 `/` 根目录起步，支持浏览目录、弹窗新建远端文件夹、点击或拖拽本地文件上传（呈现拖放遮罩与实时分块 `sftp:progress` 进度条，取消时准确上报已传字节）、下载远端文件、打开「修改权限」弹窗（八进制与 9 位 `r/w/x` 双向联动并调用 `SFTPService.Chmod`）、带行号槽与纯 JS 离线 Shiki 语法高亮预览的在线文本编辑（保存 JSON/JSONC/YAML 前自动执行语法校验，存在语法错误直接展示行号错误条并阻断保存）及 `.bak` 自动备份；删除远端文件或放弃未保存编辑均经共享 `<ConfirmDialog>` 二次确认。
- 在单机「流程与日志」页签集中查看该主机的历史工作流执行记录（含 `passed`/`succeeded`/`partial`/`aborted`/`failed`/`circuit_broken`/`rolled_back`/`interrupted` 全量本地化状态徽章）与脱敏操作日志，并在接口异常时清晰展示行内错误提示。

### 核心设计机制
- （拒止 `4755`/`2755`/`1777` 等 SUID/SGID/Sticky 特殊位、`/` 根目录、`..` 路径穿越与控制字符）并写入脱敏操作日志；前端离线高亮零 `dangerouslySetInnerHTML`/零 WASM/零 CDN，YAML 保存前校验采用跨行花括号/方括号深度跟踪与引号外注释剥离以完整兼容合法多行流式结构（如 Clash/Mihomo 节点）；前端目录切换与文件预览内置陈旧响应防竞态守卫，避免快速切换目录时旧请求覆盖新目录内容。
- 单机流程记录与操作日志按 `hostId` 索引隔离查询，无头下载接口强制校验会话令牌，全部日志片段经全局脱敏器清洗。

### 确定性验收规则与异常边界
1. 对接本地测试 SFTP 服务端完整验证根目录浏览、新建文件夹、限额上传下载、在线编辑生成 `.bak` 备份及删除/放弃修改 `<ConfirmDialog>` 守卫，快速连续切换目录无陈旧响应串台。
2. 单机「流程与日志」准确渲染 `partial`/`aborted`/`rolled_back`/`interrupted`/`succeeded` 等全部运行状态并显式暴露请求错误，点击记录精准回跳工作流回放视图。

#### 6.5 双模探针中枢、纯被动加密 WS 推送、真实新心跳验收与三网折线
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.2、9.1、5.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_PROBE_HUB_TELEMETRY`

构建零轮询、零暴露入站端口的双模探针中枢与被动实时遥测体系：优先采用 Cloudflare Worker + Durable Object（WebSocket 休眠与内置 SQLite 分钟级聚合），未配置 Cloudflare 时自动回退至指定已纳管公网主机运行的纯 Go `--probe-hub` 服务（仅监听回环端口并经安全确认挂载受管 Caddy `/probe/*` 区块，与订阅托管 `/s/*` 零冲突共存），通过单条加密 WebSocket 长连接纯被动实时推送至桌面端。

### 业务场景与交互流程
- 用户可在「设置 · 探针中枢」（亦支持 `⌘K` 命令面板一键直达）选择 `auto`（Cloudflare 优先 → 指定主机兜底）、`cloudflare`、`host` 或 `disabled` 模式，配置 Cloudflare Account ID 与受 `<SecretInput>` 保护的 API 令牌并一键部署 Worker+DO，或选择已纳管公网主机经 `<ConfirmDialog>` 确认挂载只读受管 Caddy `/probe/*` 区块并部署纯 Go 兜底中枢；页面实时展示激活后端、脱敏端点、WebSocket 连接态（`已连接`/`重连中`/`HTTP 兜底`）、在线主机计数，并支持一键批量下发探针与经 `<ConfirmDialog>` 确认的密钥轮换。
- 桌面端启动即从 SQLite 遥测缓存秒级渲染既有帧避免白屏，同时建立单条加密 WebSocket 长连接纯被动接收 `snapshot_init`、精简约 `580` 倍的 1 点增量帧 `telemetry_delta` 与 `host_offline` 帧，经外部状态库与写时复制乱序安全折线环（兼容乱序与非尾部重复时间戳）毫秒级更新界面，并实时同步主机 `probe` 维度自动标签（`探针在线` / `探针待上报` / `探针离线` / `待装探针`）；左侧 `VpsTreeSidebar` 即时跳动在线呼吸绿灯与微 CPU/网速指标，单机「主机概览」毫秒级刷新上下行速率、月流量进度与超阈值（默认 `>= 95%`）告警徽章及 **电信/联通/移动（CT/CU/CM）三网延迟纯 SVG 折线图**；当主机离线或月流量达到告警阈值且开启 `autoLinkSubscriptions` 时，自动将对应自建代理节点健康状态联动降级为 `degraded`。

### 核心设计机制
- **域分离 HMAC-SHA256 严格读写分权与并发安全**：Go 兜底中枢与 Cloudflare Worker+DO ESM 端采用一致的域分离 HMAC-SHA256 派生算法为每台主机签发独立 `WriteToken`，全路径使用恒定时间比对：单机 `WriteToken` 尝试访问桌面只读接口（`/v1/ws/client`、`/v1/snapshot`、`/v1/history`）或伪造上报其他 `hostId` 均强制 `401/403` 拒止，桌面 `ReadToken` 尝试写入 `/v1/report` 或 `/v1/ws/agent` 同样拒止；`--probe-hub-listen` 强锁 `127.0.0.1:<port>` 且密钥仅经 `0600` 环境文件加载绝不经 CLI 参数传递；Worker 端避免 32 位位运算溢出并在连接断开时持久化离线状态，Go 端并发锁护航关闭与写库零数据竞争。
- **双模无冲突部署、被动 WS 接收与官方探针自动注入**：兜底主机部署使用行首锚定 `MergeCaddyProbeBlock` 挂载 `# BEGIN ROUTEHELM PROBE HUB` 区块（`no-store`、`noindex`、`-Server`）与 Wave 20 `/s/*` 零冲突共存，同时兼容 `systemd` 与 Alpine `OpenRC` 服务管理并在密钥轮换后显式重启服务防旧密钥锁死；`HubManager` 维护单条加密 WS 连接（复用 SSRF 安全长连接 HTTP 池、指数退避重连，稳态上报由每帧 `4` 次数据库往返降至 `0` 次并改为 `30` 秒单事务批量刷新遥测缓存，同时为在线自动标签同步设置 `30s` TTL + 新心跳即刻失效、为订阅健康联动设置 `60s` TTL 兼顾零冗余写与外部状态对账），前端通过外部运行时状态库、`requestAnimationFrame` 合帧及 `document.hidden` 隐藏态有界直刷（`<= 256` 帧）消除托盘常驻 CPU 消耗；提供前置健康探测（`CheckHubHealthForPreFlight` 强绑定 `connectedEndpoint == endpoint` 防跨地址误判）与有界真实新心跳验收（`WaitForFreshHostTelemetry` 严格要求目标机上报时间晚于安装起点且过滤过期缓存帧防短暂误闪 `探针在线`）；自动标签提取器同源覆盖 IPv6-only、DNS 异常与 NAT 端口区间快照；批量下发与 Flow v2 真实脚本步骤 `05-install-probe`（下载并经 `checksums.txt` SHA-256 验签真实上游 `huilang-me/cfsm-agent` 发布包 `cf-probe-linux-<arch>`，通过原生 `cf-probe install -url=<panel>/update -secret=<API_SECRET> -name=$RH_HOST_NAME` 自动适配 root `systemd` / 非 root `systemd --user` / `OpenRC` / `procd` 与容器后台守护，未指定 UUID 时省略 `-id` 触发自动发现，切换面板地址时自动传入 `-id=""` 清除旧面板残留 ID，密钥经 `0600` 临时文件传参零日志泄露）均校验主机标识阻断注入；声明式效果 `probe.verify_heartbeat` 严格按真实上游 `huilang-me/CF-Server-Monitor` 协议校验心跳：优先检查毫秒级 `last_updated`（显式为 `0` 时即便存在旧 `is_online: true` 仍硬拒绝）、叠加实时 Durable Object `latestReportUpdates[].reportTs` 帧、解析 `ram_used`/`ram_total` 计算内存占比、支持公开 `/api/servers` 及私有面板 `X-App-Password` / `POST /admin/api` HS256 JWT 自动登录（使用后 `defer` 内存清零并在错误中脱敏 `adminJWT`）、按 `/api/server?id=<uuid>` 查询及 `/api/ws` 发送 `subscribe` 握手，收到即打标 `探针在线`，超时或未配置显式报 `探针待上报`/`待装探针`。

### 确定性验收规则与异常边界
1. 隔离主目录实机验证通过：单机 `WriteToken` 越权访问 `/v1/snapshot`、`/v1/ws/client` 或跨主机伪造 `hostId` 上报均返回 `403`；生产二进制拒绝保存回环地址（`http://127.0.0.1:...`）的 SSRF 中枢配置；SQLite 遥测缓存、凭据表与 `settings.json` 中探针主密钥、只读令牌与 CF 令牌明文数为 `0`。
2. 实时推送 `telemetry_delta` 无需刷新页面即更新主机树微负载、自动标签与概览三网纯 SVG 折线，`WaitForFreshHostTelemetry` 仅在收到真实新心跳时闭环为 `探针在线`（超时显式报 `探针待上报` 与双语排障，绝不伪装在线），月流量达 `97% >= 95%` 同步点亮配额告警并自动将关联自建代理节点标记为 `degraded`；`zh-CN` Light 与 `en-US` Dark 下零 CJK 泄漏、零 `.mono` 中文与零外部 CDN 请求。

#### 6.6 独立「线路轨迹」工作台、物理网卡去程与只读 SSH 回程双向逐跳探测、ASN/假丢包富化脱敏与 Agent 线路诊断
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.8、6.2 ｜ 验收命令：`npm --prefix frontend run test -- --run src/features/speedtest/__tests__/speedtest-and-route.test.tsx` ｜ ID：`F_ROUTE_TRACE_VERDICT`

交付与带宽测速正交拆分的独立「线路轨迹」工作台及只读 Agent 工具 `route_trace_run`，零流量负担抓取 VPS 主机（含未建节点新购裸机）与外部节点入口的真实去回程逐跳路由，经本地骨干网定级、假丢包剥离与家庭 IP 末段脱敏后交由 AI 给出真实线路成色与组网建议。

### 业务场景与交互流程
- 用户进入独立「线路轨迹」面板，首屏即可按「全部 / 自建 VPS 主机（含尚未部署代理节点的新购裸机先验货）/ 外部订阅与跳板入口」选择目标；对具备 SSH 的自建 VPS 默认提供「去回程并排对比」双栏视图（亦可切单看回程或去程），对无 SSH 的外部节点自动展示物理网卡去程轨迹。
- 点击「交 AI 诊断」或在对话中让 Agent 检查某台机器实际跑什么线路时，Agent 调用 `route_trace_run`，对话框气泡内实时逐跳渲染路由节点与骨干网徽章，完成后输出三段式人话诊断（1. 实际跑的骨干网真相与有无虚标；2. 跨洋绕路定位与真假丢包判别；3. 适合主力直连还是挂前置中转当落地机）。

### 核心设计机制
- **防假直连去程与防白名单回程双轨采集**：去程强制绑定本机非 TUN 物理网卡发起跨平台原生 TTL 逐跳探测（避免被本机运行中系统代理劫持为虚拟网卡 1 跳假直连）；回程复用自建主机只读 SSH（按 `nexttrace -> mtr -> traceroute -> tracepath -> POSIX TTL ping` 免安装零写入降级链）反向探测本机当前真实宽带网段（破除商家对公共测速 IP 的白名单路由优化）；若全局单飞测速器正满载压测网卡，轨迹探测自动等待空闲以防本地缓冲膨胀污染跳点 RTT。
- **确定性骨干网指纹富化、CoPP 假丢包剥离与家庭隐私脱敏**：Go 本地内置骨干网前缀与 ASN 指纹规则（识别 `59.43/AS4809` 电信 CN2 GIA、`202.97/AS4134` 电信 163、`218.105/AS9929` 联通精品、`AS4837`、`AS58807` 移动 CMIN2、`AS58453` CMI、`IIJ/SoftBank/NTT/PCCW/Cogent/HE` 及国内 BGP 专线内网隧道特征），自动识别中间跳高丢包而后续及终点 0% 丢包的路由器控制面 `ICMP` 限速（标记 `icmpRateLimited: true` 防误判），计算跨海缆/绕美西 RTT 阶跃，并在送往云端 LLM 前默认掩码本机内网与家庭宽带公网 IP 末两段（保留全部运营商骨干网跳点与毫秒阶跃）。

### 确定性验收规则与异常边界
1. 独立「节点测速」与「线路轨迹」两个一级面板在导轨、命令面板与跨面板一键跳转间切换流畅，窄视口（`1280x800 / 720x800 / 390x844`）零横向溢出、零元素重叠且 `.mono` 严格纯 ASCII 零中文。
2. 轨迹富化器准确识别 `59.43` CN2 GIA、`218.105` AS9929、`202.97` 163、跨太平洋绕美西异常及中间跳 CoPP 假丢包 vs 延续至终点的真丢包；送审 AI 载荷默认脱敏家庭宽带末两段且完整保留骨干网证据跳。

### 7. 软件自动更新与运行中任务退出保护 `[M_UPDATER]`

静默启动与定时清单巡检（默认 notify-only）、代理/镜像断点续传、发布公钥强约束下的 SHA-256 + Ed25519 双重验签与重启前复检、含主密钥文件的完整性快照回滚及跨桌面/无头一致的活跃会话运行中任务退出保护

#### 7.1 定时更新清单检查、notify-only 策略与双通道管理
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：2.1、3.1 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_UPDATER_POLICY`

按配置的检查周期静默拉取发布清单，默认严格执行 `notify-only` 策略绝不偷跑下载，支持 `stable/beta` 双通道切换、跳过指定版本、退出时安装及 404 未发布清单静默降级。

### 业务场景与交互流程
- 应用启动与按设定周期（每日/每周/手动）后台检查新版本清单，发现更高版本且未被跳过时仅点亮左导轨设置微点提醒；当发布源尚未托管版本清单返回 `404` 时启动静默无告警，不向用户弹出刺眼错误横幅或刷屏告警日志。
- 用户在「设置 · 通用与自动更新」通过全本地化下拉管理检查频率、下载策略、通道与代理模式，清晰展示「尚未检查 / Never」状态、更新日志与错误信息反馈，支持跳过当前版本或触发手动下载验签。

### 核心设计机制
- 更新策略集中存储于 `settings.json`，`downloadPolicy` 默认锁定 `notify-only`，切换自动预下载或 `beta` 通道受高风险人工确认门控。
- 清单检查完全后台非阻塞运行，对 `404` 未发布状态做静默正常态收敛，对真实网络或签名异常则在用户主动操作时清晰透传反馈。

### 确定性验收规则与异常边界
1. 默认 `notify-only` 下检测到新版本时安装包下载请求数为 `0`；启动遇到清单 `404` 时界面无红色错误横幅且控制台零报错。
2. 通用设置页所有更新下拉与检查时间状态在 `zh-CN`/`en-US` 下均完整本地化，跳过版本与退出安装策略准确持久化。

#### 7.2 代理镜像下载、SHA-256 + Ed25519 验签与运行中任务退出保护
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、7.1 ｜ 验收命令：`go test ./internal/updater/... ./internal/testfixtures/releaseserver/... ./internal/app/... ./cmd/... && go build -tags production -o bin/routehelm-verify.tmp ./cmd/routehelm && node -e "require('fs').rmSync('bin/routehelm-verify.tmp',{force:true})"` ｜ ID：`F_UPDATER_VERIFY_GUARD`

支持代理/镜像断点续传下载、发布构建公钥强约束下的 SHA-256 + Ed25519 双重验签与重启前复检、带主密钥可解密预检与句柄安全回退的完整性快照回滚，以及桌面/无头全一致的活跃任务退出与重启守卫。

### 业务场景与交互流程
- 用户手动触发下载并验签通过进入暂存就绪态后，点击「重启并更新」或触发窗口/托盘退出时，系统自动统计全部活跃任务（去重计数 SSH 终端、SFTP 传输、运行中工作流、Agent 续跑与挂起的人工确认与凭据录入卡），存在任意活跃任务时弹出退出保护方案（「等待完成」「退出时安装」「强制快照并重启」）。
- 在设置页执行历史备份快照回滚前须经共享 `<ConfirmDialog>` 确认；若当前存在活跃运维任务，后端运行中任务退出保护守卫同步拒绝立即回滚，回滚成功后自动清理失效待审批项并重新加载定时任务。

### 核心设计机制
- 正式发布构建通过构建标签严格锁定生产 `crypto/ed25519` 公钥（开发测试公钥仅限非发布构建），不仅在下载保存时校验 `crypto/sha256` 摘要与 Ed25519 签名，在重启交接安装前还对暂存安装包再次执行 `VerifyFile` 完整性复检防本地篡改。
- 一致性快照通过 SQLite 在线一致性快照导出机制完整打包 `settings.json`、SQLite 状态库、`vault.key` 主密钥文件及 Flow v2 目录归档 `flows.tar.gz`（打包与回滚前经 `verifyFlowsTarGzSafe` 强检 NUL 字节、路径穿越与仅允许普通文件/目录条目，杜绝归档符号链接逃逸）；回滚前先执行只读 `VerifySnapshotDecryptable` 预检验证快照内 `vault.key` 与数据库密文严格匹配，再执行数据库完整性校验与切换，若中途任一步骤失败则保持线上文件零损坏并将凭据保险箱安全重新绑定至当前活跃数据库连接句柄（杜绝传入空句柄导致崩溃）；`PrepareInstall` 在桌面 Wails 与无头 HTTP 模式下统一返回结构化 `guard_blocked` 错误详情与 `StatusDTO`。

### 确定性验收规则与异常边界
1. 被篡改哈希、伪造签名或暂存后被本地替换的安装包在下载校验与重启前复检阶段均强制拒载并删除暂存文件；正式发布构建标签下测试密钥不可通过验签。
2. 使用损坏或密钥不匹配的快照尝试回滚时，前置 `VerifySnapshotDecryptable` 校验立即拒绝且绝不覆盖线上数据库或破坏凭据保险箱活跃句柄；存在活跃任务时立即更新与快照回滚在桌面与无头双端均被一致拦截并返回结构化阻断明细。

### 8. Flow v2 目录即流程工作台与纯 Go 线性执行引擎 `[M_WORKFLOW]`

纯 Go 线性执行器（彻底卸载旧图框架）与目录即流程（<DataDir>/flows/<slug>/：flow.yaml + scripts/** + files/**）、SQLite v15 本地状态解耦、纯代码指纹 codeDigest（切主机零脏态不变指纹）与一次性行级 Diff 信任、.rhflow.zip 便携包、$RH_SECRETS_FILE 凭据桥与 6 类效果、sing-box 1.14.3 AnyTLS+REALITY/NAT/Podman 与真实上游 cf-probe/CFSM、极简 2 栏+740px 居中编辑弹窗

#### 8.1 Flow v2 极简左栏、目录模板自动实体化、.rhflow.zip 便携包与本地 Cron 调度
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_WF_HUB_CRON`

将流程管理收敛为 208px 极简「我的流程」左栏、首次启动默认官方模板自动实体化、`.rhflow.zip` 脱敏便携包导入导出及与代码解耦的 SQLite v15 本地时区 Cron 调度器，所有流程均为 `<DataDir>/flows/<slug>/` 下的真实普通目录。

### 业务场景与交互流程
- 进入「流程」工作台后，左侧 208px 可折叠栏展示 `<DataDir>/flows/` 下的全部本地流程目录（含搜索框、`+ 新建` 官方模板实体化与空白目录创建、`.rhflow.zip` 导入按钮、状态与待审阅徽章及经 `<ConfirmDialog>` 保护的目录删除）；首次真实桌面启动自动实体化默认官方模板（`vps-5step-onboarding` 与 `read-only-inspect`，经 `.defaults_seeded` 守卫仅执行一次不覆盖用户删除选择），开箱即用零空白页。
- 官方实战模板实体化为磁盘普通文件夹后即与 AI 生成或外部导入流程 100% 同构；一键导出 `.rhflow.zip` 自动剥离本地主机绑定、定时配置与密钥库句柄便于跨机分享；顶栏简洁「定时设置」弹窗将 5 字段 Cron 持久化至本地 SQLite v15 `flow_schedules` 表，调整定时或主机绑定绝不弄脏磁盘 `flow.yaml` 也不破坏已签发的 `codeDigest`。

### 核心设计机制
- 纯 Go 零外部依赖 5 字段本地时区（`time.Local`）Cron 调度器直接读取 SQLite v15 `flow_schedules` 与 `flow_trust`：仅当目标流程 `codeDigest` 有效且磁盘无漂移时 0 弹窗全自动触发执行，检测到未信任或脚本篡改则安全跳过并写入结构化告警日志；应用启动自动收敛陈旧异常运行态，更新快照回滚（含 `flows.tar.gz`）后自动重载全部定时任务；首次升级平滑迁移旧版 SQLite 流程为标准目录结构。

### 确定性验收规则与异常边界
1. 首次启动自动实体化默认官方模板、手动新建、AI 创建与导入 `.rhflow.zip` 均落地为 `<DataDir>/flows/<slug>/` 标准目录，切换绑定主机或定时开关后 `codeDigest` 零变化且无虚假脏标；删除流程经 `<ConfirmDialog>` 确认并清理关联定时任务。
2. 启用 Cron 后按本地时区仅对已信任且无篡改的流程自动执行，未信任或磁盘篡改的定时任务安全跳过并记录告警；导入超限或畸形 `.rhflow.zip` 被后端硬拒绝且导入流程默认处于未信任状态。

#### 8.2 Flow v2 目录即流程（Folder-as-Flow）、双向脚本应用桥与便携包体系
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.4、6.3、8.3 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_WF_BLOCKS_27`

彻底废除远程黑盒内置步骤与「展开/脱离（Eject）」概念，建立 **目录即流程（Folder-as-Flow）** 第一性原理架构：每条流程即磁盘上可读可编辑的普通目录（`<DataDir>/flows/<slug>/`），官方实战模板、AI 新建流程与 `.rhflow.zip` 导入流程 100% 同构，配合双向「脚本 ↔ 应用」声明式桥接与凭据安全通道实现极致简洁与完全透明。

### 业务场景与交互流程
- **远端步骤 100% 为真实可读脚本目录**：官方主模板 `vps-5step-onboarding` 实体化后直接在 `<DataDir>/flows/<slug>/` 生成 `flow.yaml` 及完整脚本子目录——`scripts/01-inspect/run.sh`（兼容 Debian/Alpine/KVM/Podman、支持 cgroup v2 精确内存与 POSIX `df -kP` 的主机画像）、`scripts/02-ip-quality/run.sh`（多源隐私 IP 质量检测与 AI/流媒体解锁矩阵）、多文件 `scripts/03-deploy-singbox/{run.sh,lib-os.sh,config.json.tmpl}`（精确 `sing-box 1.14.3` 双协议栈 `AnyTLS + REALITY` 与 `VLESS + REALITY + Vision`，内置官方 SHA-256 校验、支持显式 NAT 公网端口 `vless_public_port`/`anytls_public_port`、动态双栈监听、尽力 BBR 调优、`0600` 临时 `sed -f` 渲染以及 `systemd`/`OpenRC`/容器 `nohup` 后台守护回退）、`scripts/05-install-probe/run.sh`（真实上游 `huilang-me/cfsm-agent` `cf-probe-linux-<arch>` + `checksums.txt` 验签 + `cf-probe install` 自动发现与切换面板自动传 `-id=""`，密钥经 `0600` 临时文件传参零日志泄露）；用户可随时在 740px 居中编辑弹窗或外部编辑器修改任意文件，无需任何「Eject」操作。
- **极简 4 类步骤类型与双向声明式桥接**：除远端 `kind: script` 外，仅将真实依赖本机网卡或本地数据库的动作归为 `kind: app`（`app.speedtest_and_register` 真实托管 `sing-box` 本机网卡快测、单协议独立 RTT/Mbps 节点池幂等入库及离线二维码、`app.sub_publish` 订阅同步发布、`app.api_call` 外部连接器调用），辅以可选只读 `kind: agent`（AI 判定汇总）与 `kind: local_script`（本机脚本）。远端脚本通过 `$RH_OUTPUT_FILE` 产出 `summary`、`data` 与 **6 类声明式业务效果（`effects`）**：`host.update_facts`、`host.update_ip_quality`、`host.set_tags`、`node.upsert`、`probe.verify_heartbeat` 与 `artifact.emit`；通过 `$RH_SECRETS_FILE`（`0600`）产出高敏凭据，由 Go 侧经 SFTP 拉取后立即远端彻底擦除并加密封入本地凭据保险箱，下游仅可见不透明句柄 `{{steps.<id>.secrets.<key>}}`。
- **可移植 `.rhflow.zip` 分享与旧流程平滑迁移**：一键导出脱敏便携包 `.rhflow.zip`（严格剥离本地主机列表、定时任务与密钥库句柄），导入时限幅校验并强制以「未信任」导入态落地；首次升级自动将历史旧版 SQLite 流程无损迁移为标准目录结构。

### 核心设计机制
- **注释无损 YAML 补丁与严密路径边界**：使用 `yaml.Node` AST 注释保留补丁器增量更新 `flow.yaml` 绝不破坏用户手工注释与排版；所有相对路径操作统一经安全校验拒绝 `..` 穿越、绝对路径、符号链接逃逸与 Windows NTFS ADS 冒号 `:` 注入；SFTP 上传自动创建远端父目录（`ensureRemoteParentDir`）并严格保持 `0700` 可执行脚本与 `0600` 凭据权限；凭据引用扫描与 `Vault.ScrubSourceCode` 联动确保 Shell `${VAR:-}` / YAML `{{...}}` 模板与 `awk` 规则读写零误损，同时 100% 阻断明文密钥、PEM 私钥与 API 令牌写入流程文件。
- **受控托管 `sing-box` 与真实上游探针协议**：`app.speedtest_and_register` 自动优先选取非 TUN、非虚拟网卡的本机有线/无线网卡（跳过 `tun*`/Tailscale/ZeroTier/VMware/VirtualBox/vEthernet/WSL/Docker），驱动受控托管 `sing-box 1.14.3` 分别实测 `VLESS + REALITY` 与 `AnyTLS + REALITY`（含 NAT 公网端口回落），并按协议独立落库节点池与生成离线分享 URI；缺失二进制时通过结构化缺失信号引导安装。

### 确定性验收规则与异常边界
1. 实体化 `vps-5step-onboarding` 在磁盘生成全部真实多文件脚本目录，全部脚本通过 `bash -n`、渲染配置通过真实 `sing-box check`，经编辑器往返读写与 Agent `flow_inspect` 检查保持字节级源码完整（`[REDACTED_SECRET]` 误损数为 `0`），同时提交真实保险箱密钥、PEM 私钥或 `sk-` 令牌仍被 100% 拒绝。
2. `.rhflow.zip` 往返导出导入严格保持零本地主机、零明文密钥且导入态必为未信任（`OriginImported`）；远端 `$RH_SECRETS_FILE` 仅以 `0600` 权限写入远端临时文件并在拉取后即刻擦除，日志与输出中明文密钥数为 `0`；`ValidateSafeRelPath` 拦截路径穿越与 NTFS ADS 注入。

#### 8.3 Flow v2 极简两栏活剧本、740px 居中多文件编辑弹窗与原位运行恢复
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、8.1 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_WF_CANVAS_INSPECTOR`

以第一性原理重构流程前端为 **极简两栏 + 按需 740px 居中 Route A 步骤详情与多文件编辑弹窗**（`FlowWorkspace` 压缩产物仅 `89.33 KiB`，彻底清理 22 份旧流程文件与 2,902 行旧独立预览桩）：主视图聚焦直序步骤清单与零仪式内联主机切换，点击任意步骤弹出宽幅居中弹窗编辑参数与多文件脚本（绝不挤压居中步骤流、与右侧 `AI 助手` 抽屉无冲突共存），首次或代码变更经一次性行级 Diff 弹窗审阅信任，执行状态、失败恢复与 AI 现场排障全在步骤行原位闭环。

### 业务场景与交互流程
- **极简两栏、可点击数据目录胶囊与零仪式主机切换**：左侧 208px 折叠栏仅展示「我的流程」目录列表（配搜索、`+ 新建`/导入 `.rhflow.zip`）；顶栏 44px 单行集成流程名、可点击的 `<DataDir>` 目录胶囊（点开磁盘目录检查器直览真实目录文件）、代码信任徽章、定时按钮、执行记录、主运行按钮（自动运行/审阅并运行）与 AI 助手开关。主区顶部为恒定 1 行内联主机条，点击弹出轻量主机选择弹层（支持静态多选与融合自动标签的动态标签匹配），选定后通过 `FlowService.UpdateBinding` **即时保存至 SQLite v15，零未保存脏态、零保存按钮仪式且绝不改变 `codeDigest` 信任态**；下方直接呈现清爽直序步骤列表（`1 → 2 → 3 → 4 → 5`，零 Eject 按钮、零默认代码墙）。
- **按需 740px 居中多文件编辑弹窗与一次性行级 Diff 信任弹窗**：点击任意步骤行、「查看脚本」或「日志」即弹出 **740px 居中 Route A `<Dialog>`**（`max-w-[740px] w-[92vw] max-h-[85vh]`，支持 `Esc` 与点击遮罩关闭，不挤压主区步骤流且与右侧 376px `AI 助手` 抽屉同时开启互不干扰），内置「参数与策略」「脚本文件」「运行输出」三页签，支持内联改名、上下排序、单步试跑（`▷ 仅跑此步`）与宽幅不折行多文件源码编辑（如 `03-deploy-singbox` 的 `run.sh` / `lib-os.sh` / `config.json.tmpl`，经 `Vault.ScrubSourceCode` 无损写回磁盘）；任何代码修改立即令顶部信任徽章翻转为「脚本有变动 / 待审阅代码」，点击「审阅并运行」弹出**一次性行级代码 Diff 信任弹窗**，逐行展示精确 `+`/`-` 变更与声明式 `effects` 权限，核对签发后即可自动运行。
- **原位执行状态、失败恢复条与一键 AI 现场排障**：运行期间每行步骤原位呈现绿色成功勾选、耗时、白话结果摘要与日志入口，Step 4 产物按主机隔离支持一键复制 URI 与离线纯 JS SVG 二维码；遇到失败步骤直接在步骤行下方展开原位恢复条（`[重试本步]` `[跳过继续]` `[查看脚本]` `[交给 AI 助手诊断修复]`），点击「交给 AI 助手诊断修复」即刻展开右侧 Agent 抽屉并自动注入 `@flow:<slug>` 上下文与救援横幅。

### 核心设计机制
- **极轻前端与前后端状态 1:1 归一化**：彻底清除旧版 22 份流程组件、重型图画布与 2,902 行独立静态模拟文件，`FlowWorkspace` 压缩体积仅 `89.33 KiB`（gzip `24.15 KiB`），所有弹窗与交互经由 34 项 Route A 原语（零 `@radix-ui/*`、零 `dangerouslySetInnerHTML`、零外部 CDN）；统一规范化后端运行状态（`succeeded`→通过、`waiting_canary`→首台暂停、`degraded`→部分完成、`needs_rescue`→失败待排障），并与后端保持一致的只读/可写判定（`local_script` 与外部导入/AI 流程绝不误判免审）。
- **等宽纯 ASCII 隔离与双语纯净度**：完整覆盖全部 6 类声明式业务效果与 4 种步骤类型的双语标签及占位符，路径/URL/命令严格经 `isPureAscii` 守卫，保障 `.mono`/`code`/`pre`/`kbd` 中文数为 `0`、`[non-ascii-redacted]` 为 `0`。

### 确定性验收规则与异常边界
1. `1280×800` 浅/暗双主题与 `zh-CN`/`en-US` 下：Flow v2 极简 2 栏、内联主机弹层、740px 居中步骤详情与多文件编辑弹窗（含 `AI 助手` 抽屉同时打开与 `Esc` 关闭不关闭抽屉）、行级信任 Diff 弹窗、原位失败恢复条与 AI 救援横幅均零横向溢出、零 Eject 按钮、零脏态切主机仪式、零原始 i18n 键与零 `en-US` 中文泄漏。
2. 实机双语 E2E 与单元测试验证：修改 `03-deploy-singbox/run.sh` 一行注释后仅展示该行精确 `+` Diff（零 `[REDACTED_SECRET]` 误损）、切换绑定主机 `codeDigest` 保持不变、主机概览点击「5 步上线」直达 Flow v2 并预选该机（零启动弹窗）、Step 4 离线二维码按 `hostId` 隔离渲染正确且 `frontend/dist` 体积稳定在 `3.26 MiB`。

#### 8.4 纯 Go 线性流程执行引擎（零图编排框架）、纯代码指纹 codeDigest 与真实协议闭环
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.4、8.2 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_WF_MULTIHOST_RESCUE`

彻底卸载第三方图编排依赖 `cloudwego/eino`，以单一、透明、零反射的 **纯 Go 线性执行引擎** 驱动目录即流程（Folder-as-Flow），将本地运行态解耦至 SQLite v15 五张专属状态表，结合全目录纯代码指纹 `codeDigest` 与防绕过信任门禁实现高效安全的多机运维编排。

### 业务场景与交互流程
- **纯代码指纹信任制（与主机绑定彻底解耦）**：`ComputeCodeDigest` 扫描流程目录内除 `.rh-undo/` 外的全部文件（含 `flow.yaml`、`scripts/**`、`files/**` 与根目录脚本）计算规范化 SHA-256 指纹，**严格排除主机绑定、流程展示名与定时表达式**——日常更换目标主机或调整定时无需重新审阅代码，而只要磁盘上任意脚本改动 1 字节即刻失效并触发一次性行级 Diff 审阅。
- **线性顺序执行、多机隔离与原位恢复**：纯 Go 执行器按声明顺序在已解析目标主机（融合静态多选、6 维自动标签与角色动态匹配）上复用 SSH 连接池与 SFTP 父目录自动创建（`ensureRemoteParentDir`，保持 `0700` 脚本与 `0600` 凭据权限）执行每个步骤，支持受控 `when` 条件表达式（强制最大 64 层嵌套深度上限防止栈溢出）、多机首台停顿护栏（`waiting_canary`）、单步重试、跳过继续、单机失败隔离与一键移交 Agent 诊断修复（`needs_rescue`）。
- **真实生产协议端到端闭环**：步骤 ③ 部署 `sing-box 1.14.3` 双协议栈（`AnyTLS + REALITY` 与 `VLESS + REALITY + Vision`，支持 NAT 公网端口映射与 `podman` 后台守护回退）；步骤 ④ `app.speedtest_and_register` 自动选取非 TUN 本机有线/无线网卡，调用受控托管 `sing-box` 真实双协议测速并按协议独立 RTT/Mbps 幂等入库节点池生成按主机隔离的离线二维码（缺失 `sing-box` 时在响应 `SingBoxMissing` 中结构化透出）；步骤 ⑤ 下载并验签真实上游 `huilang-me/cfsm-agent`（`cf-probe` v1.1.4）执行原生 `cf-probe install`（自动发现与切面板 `-id=""`），并由 `probe.verify_heartbeat` 对接真实上游 `CF-Server-Monitor`（`last_updated`/`latestReportUpdates`/`ram_used`/JWT/WS）校验实时心跳，收到即打标 `探针在线`，超时明确报 `探针待上报`；每步产出的 `effects` 实时写回主机档案/自动标签/节点池并广播事件。

### 核心设计机制
- **失效关闭信任门禁与防伪造护栏**：`computeEffectiveReadOnly` 强制对 `local_script`、`.rhflow.zip` 导入流程（`OriginImported`）及 AI 创建流程（`OriginAgent`）禁用自声明 `read_only: true` 免审绕过；`InspectFlowZip` 强制预览导入来源、`ImportFlowZip` 补丁失败即关闭拒载；`TrustAndRunFlow` 对空摘要强制失败关闭拒绝执行；审批执行前始终复检全目录 `codeDigest` 防 TOCTOU 磁盘篡改。
- **SQLite v15 本地解耦与零明文桥接**：本地绑定（`flow_bindings`）、定时（`flow_schedules`）、信任基线（`flow_trust`）与运行明细（`flow_runs`/`flow_run_steps`）全部持久化于 SQLite v15 并通过 `Vault.ScrubJSON` 防 JSON 结构破坏，纳入启动/24h 有界留存清理（保护挂起运行）与更新器 `flows.tar.gz` 原子快照；远端 `$RH_SECRETS_FILE` 以 `0600` 权限写入、拉取加密入库后立即远端擦除，全链路日志经 Zero-Alloc 脱敏器清洗。

### 确定性验收规则与异常边界
1. 仓库与 `go.mod` 中 `cloudwego/eino` 引用数为 `0`；纯 Go 线性执行器完整通过多机执行、`when` 嵌套深度上限（64 层）、`waiting_canary`、单步失败恢复、NAT 公网端口与分协议节点指标透传、`SingBoxMissing` 透出、真实上游 `CF-Server-Monitor` 心跳验收（含硬拒 `last_updated: 0` 与 `adminJWT` 脱敏清零）及 `$RH_SECRETS_FILE` 拉取擦除的 Go `-race` 与实机 E2E 验证。
2. 未信任的自包含/导入/AI 流程即便声明 `read_only: true` 亦 100% 强制进入行级 Diff 审阅；修改流程根目录或子目录任意文件 1 字节均令 `codeDigest` 变更并阻断静默运行；切换绑定主机保持 `codeDigest` 不变且零脏态。

#### 8.5 可插拔三协议 sing-box 分步部署器、全系 Linux 自适应与存量归属保护
> 状态：就绪 ｜ 波次计划：`active` ｜ 前置依赖：9.4、8.4 ｜ 验收命令：`go test -race -count=1 ./internal/flow/... ./internal/probe/... ./internal/app/...` ｜ ID：`F_WF_PLUGGABLE_SINGBOX_DEPLOY`

基于 arrake0101/singbox-deploy 分步架构统一上线流程，支持默认单勾 AnyTLS-Reality 及按需选装 VLESS-Reality、自签证书版 Hysteria2，并自适应全系 Linux 主机与存量归属保护。

### 业务场景与交互流程
- 合并原有重复的四步与五步上线模板为唯一全透明可编辑分步脚本上线流程；用户在流程内联参数栏按需勾选部署协议（默认仅勾选 `AnyTLS-Reality`，可自由加勾 `VLESS-Reality` 与免域名自签证书版 `Hysteria2`），切换勾选仅更新主机绑定参数而不污染流程 `codeDigest`。
- 点开部署步骤可在 740px 多文件弹窗内直接审阅或编辑清晰拆分的脚本与协议入站模板；遇到非本项目安装的存量 `/etc/sing-box/config.json` 或外部服务文件时立即挂起保护现场，由用户选择「只读解析并导入存量节点」或「完整备份至 `/var/backups/` 后按当前勾选重装」。

### 核心设计机制
- **全系 Linux 三层自适应与零越界准则**：不绑死发行版名称，核心二进制按 `glibc -> musl -> 官方纯静态通用包`（全部强校验固定 SHA-256 并实测 `version` 可执行）自动回退；服务按实际运行中的 `systemd / OpenRC / 受控 PID 守护` 注册（严禁 `pkill` 盲杀、严禁篡改系统防火墙与 `sysctl`，检测到 `ufw/firewalld` 未放行端口时输出只读告警提示）；第 2 步统一执行真实隐私模式 `IPQuality`（修复 HTTP 403 误判解锁缺陷）。
- **分协议按需拼装、核心原生自签证书与套接字真归属核验**：兼容 `singbox-manual-v1/v2` 凭据格式，老机器重跑或增减协议原样复用既有密钥；勾选 `Hysteria2` 时直接通过核心原生 `sing-box generate tls-keypair -m 120` 生成 10 年期 `0600` 自签证书（零 `openssl` 外部依赖）；启动前检查端口冲突、启动后通过 `/proc/<pid>/fd` Socket Inode 精确核验 TCP（`/proc/net/tcp`）与 UDP（`/proc/net/udp`）监听归属并在 1 秒后二次复查防秒退；最后经 `$RH_SECRETS_FILE` 与通用 `endpoints` 数组驱动本机受管 `sing-box` 真测速验通。

### 确定性验收规则与异常边界
1. 仅勾选 `AnyTLS-Reality` 时服务端仅生成单个入站并监听单端口；加勾 `Hysteria2` 时零 `openssl` 生成自签证书且通过 `/proc/net/udp` 进程级归属核验与本机受管 `sing-box` 公钥证书钉扎真测速；纯 TCP NAT 端口环境下勾选 `Hysteria2` 在前置检查阶段显式拦截提示。
2. 在已有 `singbox-manual-v1` 老凭据主机上重跑或增配协议时原有密码、UUID 与 Reality 密钥 100% 保持不变；遇到无匹配凭据的外部 `sing-box` 配置或外部占用端口时原进程与原配置文件零篡改。

### 9. 节点与订阅中台 `[M_SUBSCRIPTION]`

一级导航「节点与订阅」纯净四标签工作台：纯 Go 三格式解析（含 HTTP/SOCKS5 住宅代理）与差分同步、共用「中转」跳板组（__relay_group__）与明文住宅防泄漏门禁、可配置策略组与 V4 DNS/场景专项分流编译（sing-box 1.12+/1.14+ 与 Clash/Mihomo 双格式、ToDesk 远控直连、增量 Agent 补丁与同源双轨命中测试器）、公网主机 SFTP 原子发布、按需实测连通性与离线 SVG 二维码

#### 9.1 纯 Go 三格式订阅解析（含 HTTP/SOCKS 住宅代理）、共用「中转」跳板组与严选安全守卫
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.2、5.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_SUB_STORE_PARSER`

内置零外部 Sub-Store 依赖的纯 Go（`gopkg.in/yaml.v3`）三格式订阅解析引擎与加密节点池，完整纳管自建主机协议节点、外部订阅源以及手动或经 AI 连接器导入的 `HTTP`/`SOCKS5` 静态住宅节点，实施共用「中转」跳板间接寻址（`__relay_group__`）、明文住宅防直连泄漏守卫、指纹差分同步与「严选」安全准入防线。

### 业务场景与交互流程
- 用户在「节点与订阅 · 外部订阅源」通过共享密钥输入框录入加密订阅链接（存入 `vault://sub/*`），配置正则过滤、名称前缀与默认安全档位（硬锁仅允许「普通」或「下载」，绝不提供「严选」），并查看流量配额进度、到期时间与一键差分同步摘要。
- 「节点与订阅 · 节点池」保持纯净单表（不设连接器同步按钮）：支持按来源/档位/协议（含 `HTTP`/`SOCKS5`）/关键词筛选、切换同主机主协议星标（`aria-pressed`）、点击自建主机标签跳转单机工作台，并在行内「前置拨号」下拉中提供 `直连（无跳板）`、**`跟随「中转」策略组`（`__relay_group__`）** 及具体中转节点三档选择；对 `http`/`socks` 明文住宅节点自动禁用直连选项防止凭据裸奔。
- 用户可通过「+ 手动导入」粘贴加密协议或 `http://`/`socks5://` 住宅 URI（自动默认绑定 `__relay_group__`），或由 AI 运维助手调用外部连接器后经人工确认（`sub_node_manage` 支持 `import_uri`、`upsert_nodes` 批量导入、`set_detour` 与 `set_enabled`）零明文导入住宅节点并标记 `ipQualitySummary`；手动晋升「严选」强制弹出 `<ConfirmDialog>` 二次确认。

### 核心设计机制
- **全协议三格式解析与零信任凭据隔离**：自动识别 Base64/明文 URI（完整覆盖 `vless`/`anytls`/`hysteria2`/`hy2`/`trojan`/`ss`/`vmess`/`tuic` 及 `http`/`https`/`socks5`/`socks`，其中 `socks5` 统一规范化为 `socks`）、Clash/Mihomo YAML 与 `sing-box` JSON，将公开连接参数与敏感凭据（UUID/密码/`username`/`password`）彻底分离并加密存入 `vault://node/*`（黏性会话用户名参与哈希盐值防指纹碰撞，预览与历史及拒绝审批时零明文残留且自动回收暂存句柄）。
- **共用「中转」跳板组（`M+N` 间接寻址）与明文住宅防泄漏守卫（`exit_relay_guard`）**：定义哨兵值 `DetourRelayGroupSentinel = "__relay_group__"`（兼容规范化 `relay_group`/`中转`），并在保存、文本/源导入、AI 工具与编译全入口强制拦截活跃 `http`/`socks` 节点使用空前置跳板（`ErrExitRelayGuard`），杜绝明文代理账号密码直接暴露于本地宽带 ISP。
- **指纹差分同步与跨作用域密钥防删**：基于稳定指纹差分同步保留用户手工调整的档位、标签与启停状态并清理孤儿密钥；硬锁外部源默认档位与 `confirmStrict` 双入口校验，并通过引用扫描器阻断误删在用订阅或节点凭据。

### 确定性验收规则与异常边界
1. 三格式解析完整覆盖加密代理与 `http`/`socks` 住宅协议，导入住宅节点自动默认 `detourNodeId: "__relay_group__"`，AI 批量导入拒绝审批后暂存 `vault://node/*` 句柄 100% 清理，全链路日志、配置预览与对话历史中明文账号密码泄露数为 `0`。
2. 企图将活跃 `http`/`socks` 节点设为直连无跳板、将外部源设为默认严选、绕过 `confirmStrict` 晋升严选、跨作用域混用凭据句柄或同步私网 SSRF 地址时，后端全部硬拒绝并返回结构化错误。

### v1.1.0 与 v2 架构演进补充
- 远程订阅同步自动采用 Clash UA 获取 `Subscription-Userinfo` 流量配额头，支持公告伪节点配额兜底解析与倍率解析。
- 紧凑化外部订阅源与节点池列表密度，支持外链订阅按需勾选纳入发布编排。

#### 9.2 sing-box 与 Clash/Mihomo 双格式编译器、可配置策略组、V4 DNS/场景优化与增量 Agent 补丁
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：9.1 ｜ 验收命令：`go test -race -count=1 ./cmd/... ./internal/...` ｜ ID：`F_SUB_ROUTING_COMPILER`

提供支持 `singbox_mobile`、`singbox_desktop`、`clash_mihomo` YAML 与 `uri_list` 的双引擎 V4 分流编译器、同源双轨 DNS+路由命中测试器（`SimulateRoute`）、五卡可视化分流工作台及抗幻觉增量 Agent 路由补丁能力，在保持旧版配置 100% 向后兼容的同时交付可配置策略组、共用「中转」组、深度 DNS/IP 优化与 ToDesk 等场景专项规则。

### 业务场景与交互流程
- 用户在「节点与订阅 · 分流策略」管理内置「官方分级推荐方案」（`rp_official_tiered`）与自定义方案，右侧按五张高信噪比卡片精细掌控：
  1. **分流与 IP 解析命中测试器**：支持输入域名、IP 或进程名，选择 `A`/`AAAA`/`HTTPS`/`QUIC` 查询类型或点击快捷胶囊（`ToDesk.exe`、`claude.ai`、`cdn-lfs-us-1.hf.co`、`oa.newcorp.cn`），并排展示 **① DNS / IP 解析路径**（`dnsRouteNote` 与仅桌面端生效提示）与 **② 流量转发出口与跳板链**（目标组/档位徽章、`hopChain` 含「跟随中转组」跳板及命中规则）；
  2. **策略组配置**：默认提供 `日常`、`Claude`（禁外部订阅混入）、`AI`、`下载` 与 **`中转`（共用前置跳板组）**，支持每个策略组指定默认节点，并可自由 `+ 新增策略组` 或删除自定义业务组；编译产物自动生成顶层 `全局`（`Global`）总控选择器；
  3. **DNS 与 IP 解析策略**：提供 `FakeIP 极速响应 (198.19.0.0/16)`、`按策略组隔离远端 DoH`、`未知国内域名智能识别 (ECS + geoip-cn)`、`海外 QUIC/STUN 主动拒绝回退 TCP`、`屏蔽 AAAA / HTTPS 空记录防卡死` 与移动端 `TUN MTU (1280..1500)` 独立开关；
  4. **场景专项优化（内置规则包）**：支持独立启停与展开查看域名/进程明细的 7 项内置场景（`远程桌面强制直连 ToDesk / 向日葵 / RustDesk`、`国内即时通讯与会议直连 微信 / 腾讯会议 / 飞书`、`国内开发镜像源直连`、`Claude 独立防风控通道`、`主流 AI 自动剥离模型权重 *.hf.co 转交下载组`、`代码仓库与大体积下载`、`中国大陆域名与 IP 兜底直连`）；
  5. **自定义优先规则与逃生舱**：可视化编排 L1 规则（选中 `process_name` 时自动提示「仅桌面端生效 · 手机端订阅自动剥离」）及底部折叠 `.jsonc` 模板路径。
- AI 运维助手支持通过 `sub_routing_save` 的增量 `patch` 模式（人工确认门控）无损增删 L1 规则、新增/切换策略组默认节点、启停场景规则包与修改 DNS 基线开关，绝不因全量覆写误丢既有规则；在「发布与二维码」与 `sub_overview_read` 提供非阻塞按需「实测连通性」（`TestProfileConnectivity`），不影响常规秒级发布。

### 核心设计机制
- **共用「中转」选择器与防环编译**：当节点 `detourNodeId == "__relay_group__"` 时，编译器在 `sing-box` 输出 `detour: "中转"`、在 `Clash/Mihomo` 输出 `dialer-proxy: "中转"`，并自动从活跃直连加密节点构建 `中转` 选择器（严格排除 `http`/`socks` 明文节点与已挂跳板的链式节点，彻底杜绝多跳环路）；`PolicyGroups` 为空时无损回退传统四槽位以保证历史方案与单测 100% 兼容。
- **V4 DNS/IP 深度优化与移动端进程剥离**：开启对应基线开关后生成 `FakeIP`（`198.19.0.0/16` + `fc00::/18`、`store_fakeip: true` 及 STUN/NTP/局域网/远控/国内域名豁免）、`sing-box 1.14` `ECS evaluate`（`223.5.5.0/24` 试探命中 `geoip-cn` 自动切 `dns_direct`；Mihomo 对应 `respect-rules` + `nameserver-policy`）、`NOERROR` 空记录响应、海外 `QUIC`/STUN/853 及住宅 HTTP 组非 TCP 流量 `no_drop` 快速拒绝回退 TCP，以及内置场景零网络 `inline` 规则集与 CDN `.srs` 免 `download_detour` 死锁引导；编译 `singbox_mobile` 时自动剥离全部自定义与场景中的 `process_name`/`process_path` 规则，确保手机端 `sing-box` 100% 启动通过。
- **三重预检门禁与 Sidecar 兼容**：完整保持 `strict_guard` 严选隔离、真实本机 `sing-box check -c`（与 `ValidateMihomoConfig` 环路/重名/CSV 注入校验）及 100% 脱敏预览三重门禁，且本机代理 `CompileForSidecar` 与防自环直连规则在 `__relay_group__` 及 `inline` 规则集下严密合规。

### 确定性验收规则与异常边界
1. 编译含 `http`/`socks` + `__relay_group__`、自定义策略组、V4 DNS 开关与 7 项场景预设的 `singbox_mobile`、`singbox_desktop` 及 `clash_mihomo` 配置均一次通过真实 `sing-box check -c` 与 `ValidateMihomoConfig`；`singbox_mobile` 产物中 `process_name`/`process_path` 残留数为 `0`；`*.hf.co` 稳定优先命中下载组，`ToDesk.exe`/`todesk.com` 稳定命中本机直连。
2. `SimulateRoute` 在 `A`/`AAAA`/`HTTPS`/`QUIC` 下与真实编译规则同源一致并返回准确 `hopChain`；Agent `sub_routing_save(action: "patch")` 增量修改后原自定义规则与策略组零丢失；按需 `TestProfileConnectivity` 不阻塞快速发布且预检预览零明文泄露。

### v1.1.0 与 v2 架构演进补充
- 支持规则模式与手工勾选模式节点编排：外链机场默认显式勾选才纳入、手工勾选节点自动补齐固定跳板依赖、按区域自动生成测速策略组并支持条件化远端配额注入。
- Clash/Mihomo 编译时将远端配额提示伪节点追加在真实可用节点之后，确保默认代理组首位与自定义默认节点不被不可路由伪节点抢占，同时按角色严格隔离严选组。

#### 9.3 纳管公网主机 SFTP 原子发布、源站验活、令牌轮换撤销与离线二维码交付
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、9.2、8.2 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_SUB_PUBLISH_DELIVERY`

复用用户已纳管公网主机实现零额外中台依赖的订阅托管发布，支持原子 SFTP 推送、经安全确认的只读托管目录初始化、发布后源站 HTTP `200 OK` + SHA-256 验活、令牌轮换与即时撤销（旧链返回 `404`）、受限本地 `0600` 导出、纯 JS 离线 SVG 二维码交付及工作流一键定时同步发布。

### 业务场景与交互流程
- 用户在「节点与订阅 · 订阅发布与二维码」管理多份发布配置（如「手机主力」「Windows 桌面」），勾选「同主机仅取主协议」与「严选隔离门控」，绑定目标公网发布主机并可先「探测主机」再经 `<ConfirmDialog>` 确认执行「初始化发布主机」配置只读静态目录；点击「推送发布」执行编译、门禁校验、SFTP 原子写入与源站验活。
- 发布成功后交付卡以纯 ASCII 掩码（`********`）展示安全托管链接，支持针对 `sing-box`（`.json`）与 `Clash/Mihomo`（`.yaml`）格式一键复制 HTTPS 链接、`sing-box://` 或 `clash://install-config?url=...` 直连导入链接（含真实令牌的直导链接绝不写入日志/SQLite/Agent 输出）、展开**纯本地离线 SVG 二维码**（白底静区、零外部网络请求）、经 `<ConfirmDialog>` 执行「轮换链接」（新链接即时 `200 OK`、旧链接立即 `404`）或「撤销下线」（远端文件立即删除返回 `404`）、点击「导出本地文件」保存至受控目录，并可在底部审计表中追溯每次发布/轮换/撤销/导出的节点数、摘要与验活状态；同时可在 Flow v2 中通过本机应用动作 `app.sub_publish` 自动串联同步与发布，并由 `app.speedtest_and_register` 自动幂等入库 `AnyTLS + REALITY` 与 `VLESS + REALITY + Vision` 双协议实测节点（按协议独立持久化 RTT 与 Mbps、携带 NAT 公网端口及完整离线分享 URI），亦支持由 Agent 通过受安全确认保护的 `sub_profile_publish` 等订阅工具协同操作。

### 核心设计机制
- **安全 SFTP 原子发布与强化只读托管**：严格校验 `remoteDir`、`fileSlug` 与随机 32 字节令牌格式（拦截路径穿越与 Shell 元字符），`ValidatePublicBaseURL` 实施 RFC 1123 主机名/IP 与端口校验并阻断查询串/片段/大括号以彻底消除 Caddyfile 指令注入；SFTP 推送按 `.tmp -> chmod 0644 -> .bak -> mv -f` 原子替换并在失败时清理 `.tmp`；`InitPublishHost` 强制 `confirmed: true` 且不吞掉写文件或 SSH 错误，生成仅允许只读 `/s/*`、关闭目录浏览、显式 `file_server { hide *.tmp *.bak }`、`Cache-Control: no-store`、`X-Robots-Tag: noindex` 与隐藏 `Server` 头的托管配置。
- **源站闭环验活、受限导出与 100% 离线二维码**：发布后真实发起公网 HTTPS 请求校验状态码 `200 OK` 与完整响应体 SHA-256 一致性；`RotatePublishToken` 在新路径验活通过后立即删除远端旧文件并回收旧密钥（失败则回滚清理远端新文件）；`ExportLocalSubscription` 强制限定输出在用户目录 `exports/`（权限 `0600`，HTTP RPC 移除任意外部路径覆盖参数）；`RevealPublishURL` 按需解密生成 HTTPS / `sing-box://` / `clash://` 链接且严禁写入任何日志、SQLite 或 Agent 上下文；前端基于纯 JS `qrcode` 渲染 `data:image/svg+xml` 离线二维码（零外部 CDN、零 `dangerouslySetInnerHTML`）。

### 确定性验收规则与异常边界
1. 对接进程内 SFTP/SSH 与 HTTP 源站夹具完整验证：原子推送 + 源站 `200 OK` SHA-256 验活 -> 轮换令牌后新链接 `200 OK` 且旧链接立即 `404` 且旧密钥回收 -> 撤销下线后立即 `404` -> 本地导出写入受控 `exports/` 目录（`0600`）。
2. 全四标签工作台在 `1280×800` 浅/暗双主题与 `zh-CN`/`en-US` 下零横向溢出、零 `en-US` 中文泄漏、零 `.mono` 中文与 `[non-ascii-redacted]`、离线二维码外部网络请求数为 `0`；未经确认的 `InitPublishHost` 与非法主机名/路径穿越参数全部被后端拒绝。

### v1.1.0 与 v2 架构演进补充
- 新增 Cloudflare Workers 单链 UA 自适应发布模式：同一加密路径根据客户端 User-Agent 自动分发 sing-box、Clash/Mihomo 或 URI 订阅内容，并直接呈现离线 SVG 二维码交付卡片。
- 发布页签增加切换配置防串态序列守卫，并在切换配置时清空上一配置的连通性结果。

#### 9.4 托管 sing-box CLI 内核全生命周期、五级查找、测速校验复用与 Sidecar 防自环编译
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1、9.2 ｜ 验收命令：`go test ./internal/probe/... ./internal/subscription/... ./internal/proxy/...` ｜ ID：`F_SINGBOX_MANAGED_KERNEL`

保持纯 Go（`CGO_ENABLED=0`）无 GPLv3 链接污染与约 33.5 MB 精简发布体量，以受控子进程方式统一管理 `sing-box` 内核的五级发现、SHA-256 校验下载/镜像/取消/本地导入、缓存清理、隔离网卡测速与 `sing-box check -c` 门禁复用，以及本机 Sidecar 双源防自环编译。

### 业务场景与交互流程
- 用户在全局「设置 -> 本机代理与内核」（`localProxy`）或「本机代理」缺失内核引导横幅中查看当前生效二进制的来源徽章、版本与 SHA-256 摘要，并一键触发在线下载（支持镜像代理前缀重写、实时进度条与随时取消）、导入本机已有的 `sing-box` 可执行文件或清理 `cache.db` 与 `.srs` 规则集缓存（清理过程严格保留系统代理恢复备份与 PID 守护文件）。
- 在单机隔离网卡测速与订阅编译 `sing-box check -c` 预检门禁场景下，自动复用同一五级二进制解析结果，无需手工修改系统环境变量。
- 本机代理启动支持双源配置输入：直接选取节点与订阅中台内的 `SubscriptionProfile`（仅在内存中解析 `vault://node/*` 凭据并执行严选隔离守卫），或注册本机外部 `.json`/`.jsonc` 配置文件。

### 核心设计机制
- **零 GPLv3 链接污染与五级确定性二进制查找**：严格保持 `CGO_ENABLED=0`，按 `ROUTEHELM_SINGBOX_BIN` 环境变量 -> 全局设置 `customBinPath` -> `<DataDir>/workspace/bin/` 托管目录 -> `<exeDir>/bin/` 内置目录 -> 系统 `PATH` 顺序解析二进制，并硬拦截 UNC 网络路径与 NUL 字符；Windows 下全部版本检查、测速与校验子进程隐藏控制台窗口。
- **供应链完整性与本地导入校验**：在线下载支持镜像前缀重写与公网 URL 安全校验、流式进度与上下文取消，强制校验 `sha256sums.txt`（不匹配即中止并清理临时文件）后原子替换落盘；本地导入强制校验常规文件、大小上限（<= 128 MiB）、沙箱执行 `version` 自检及 SHA-256 计算后原子落盘。
- **双源 Sidecar 防自环编译**：外部 `.json`/`.jsonc` 读取强制剥离注释、限制体积（<= 4 MiB）并硬拦截 UNC/NUL 及 RouteHelm 内部敏感文件（配置文件、密钥、数据库、备份目录）；编译阶段强制剥离 `tun`/`redirect`/`tproxy`/旧 `mixed` 入站，注入唯一 `mixed-in`（默认 `127.0.0.1:7897`，开启局域网共享时绑定 `0.0.0.0`），确保并复用 `direct` 出站且零 `"detour": "direct"`，注入仅回环绑定的 `experimental.clash_api` 与可选 `experimental.cache_file`，并在 `sniff`/`hijack-dns` 之后优先前置 RouteHelm 防自环直连规则（纳管 VPS SSH IP/域名 + 探针中枢域名 + 私有/回环 CIDR），最终经 `1.12+` 合规校验放行。

### 非目标（Non-Goals）
- 不以 Go 模块静态链接或 CGO 方式内嵌 `sing-box` 源码；不内置闭源内核；本期不启用高权限 TUN 入站。

### 确定性验收规则与异常边界
1. 五级二进制查找严格按 `env -> custom -> managed -> bundled -> path -> missing` 返回生效路径与来源标签，UNC/NUL 路径被硬拒绝；隔离网卡测速与 `sing-box check -c` 均命中同一解析器，仅在全级缺失时于快速测速保留直连回退。
2. 在线下载遇到 SHA-256 不匹配或主动取消时立即终止且不残留半成品；本地导入非合法 `sing-box` 文件或超大文件被拒绝；清理缓存后系统代理恢复备份与 PID 文件保持完好。
3. 双源 Sidecar 编译产出严格零 `tun`/`redirect`/`tproxy`、零 `"detour": "direct"`，包含唯一 `mixed-in`、回环 `clash_api` 与高优先级 RouteHelm 防自环直连规则；外部路径指向 UNC 或内部敏感文件时被硬阻断。

#### 9.5 独立「本机代理」官方 SFW 动态启停工作台、远程 URL 配置管理、三层防断网守护与全局壳层联动
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1、4.1、9.4、9.2 ｜ 验收命令：`npm --prefix frontend run test -- --run src/features/proxy/__tests__/proxy-workbench.test.tsx` ｜ ID：`F_LOCAL_PROXY_CLIENT`

在左侧主导轨交付对齐官方 `sing-box-dashboard` (SFW) 启停动态状态机的一级「本机代理」客户端工作台，通过 Go 后端全代理随机回环 Clash API、配置驱动模式/策略组发现、本地与远程 URL 自动更新配置管理及三层防强杀断网系统代理守护实现安全可靠的本机代理运维，并与顶栏状态胶囊、系统托盘、全局设置页签及 AI 只读诊断工具深度联动。

### 业务场景与交互流程
- **停机态 vs 运行态动态工作台与「仪表项目」自定义**：停机时左侧 `192px` 子导航仅保留 `仪表 / 日志 / 工具`（隐藏 `组 / 连接 / 规则` 并自动回落至首屏），顶部 `44px` 操作栏左侧呈现中性正方形纯图标 `[ ▶ ]`（无内核或 0 配置时禁用），隐藏重载/系统代理/仪表项目按钮，画布仅渲染单张 `配置` 卡片（0 配置时展示 `无配置` + `+ 新建配置` 空态）；启动后自动切换为 `概述 / 组（仅在 hasGroups 时显示）/ 连接 / 规则 / 日志 / 工具`，顶部变为 `[ HH:MM:SS ■ ]` 启停胶囊并展示右侧 `仪表项目` 自定义弹窗（支持卡片显隐、顺序调整、持久化至 `localStorage['rh-proxy-dashboard-cards']` 及配对行自动展宽）。运行态 `概述` 渲染上传/下载速率曲线、状态/内存、活跃连接、独立 `系统 HTTP 代理` 卡片、配置驱动 `模式` 卡片（仅当 `modeList.length > 1` 时显示，`<=4` 项分段胶囊、`>4` 项下拉选择器）及 `配置` 卡片。
- **官方 Local + Remote URL 托管配置管理**：`配置` 卡片内置 `+` 新建/导入弹窗，支持 `远程 URL`（自定义名称、URL、自动更新开关及最小 15 分钟更新间隔）与 `本地文件`（路径导入或直接粘贴 JSON/JSONC），卡片底部展示配置类型徽章（`内置订阅方案` / `本地配置` / `远程 URL`）、上次更新时间、手动刷新、编辑元数据/查看编辑 JSON、删除及跳转分流策略。
- **六大运行子视图与网络诊断升级**：`组` 视图提供节点数量徽章、整组闪电测速、右键单节点测速、上游延迟阈值（`<800ms` / `<1500ms` / `>=1500ms`）及折叠态彩色延迟点阵摘要（当前选中节点带白色圆点与悬浮提示）；`连接` 视图支持持久化 `活动 / 已关闭 / 全部` 筛选、`按时间 / 按实时速率 / 按总流量` 排序、实时 `↑/↓ B/s` 速率与多条件结构化检索（`network:`、`inbound:`、`outbound:`、`destination:`、`source:`、`process:`）；`日志` 视图支持 `TRACE / DEBUG / INFO / WARN / ERROR` 分级、暂停冻结快照、关键词 `<mark>` 高亮及复制/导出 `.txt`；`工具` 视图分为「网络诊断」（连通性检测 + RFC 5389 UDP STUN NAT 类型检测）与「RouteHelm 路由与防自环」（分流规则命中模拟与防自环台账）。
- **全局设置归口与跨壳层联动**：全部内核与代理静态配置（Mixed 监听地址与默认 `7897` 端口、允许局域网、启动/退出自动恢复、绕过列表及二期预留置灰 `TUN` 开关）统一合并至全局「设置 -> 本机代理与内核」（`localProxy`）；顶栏常驻 `TitlebarProxyChip` 状态胶囊，系统托盘仅在运行态且 `modeList.length > 1` 时动态渲染内核真实模式列表，Agent 能力总线提供只读 `proxy_status_read` 诊断工具。

### 核心设计机制
- **配置驱动 `clash_mode` 与动态内核探测**：内置 `SubscriptionProfile` 编译产物在路由与 DNS 规则中规范输出 `Rule / Global / Direct` `clash_mode` 规则及 `default_mode: "Rule"`；外部 `.json`/`.jsonc` 配置零合成注入，按配置自身 `clash_mode` 声明保留规范大小写。运行时由 Go 后端直接读取 `sing-box` `GET /configs`（`mode-list`）与 `GET /proxies`（过滤空分组与 `sing-box` 合成 `GLOBAL` `Fallback` 项），精确回报 `modeList`、`groupCount`、`hasGroups` 并支持大小写无关的规范模式热切及切回内置方案时的安全模式回退。
- **远程 URL 安全拉取与 Vault 凭据隔离**：远程配置使用 `User-Agent: SFW (sing-box 1.14.3; RouteHelm)` 经 SSRF 防护客户端拉取（16 MiB 上限、仅放行 HTTP 200），自动剥离 URL 中的 Basic-Auth 用户信息并加密存入 `Vault`（`vault://proxy/...`，随配置删除自动清理且绝不回显明文），先经 JSONC 剥离、1.12+ 语法校验与 `sing-box check -c` 验签后再原子 `0600` 写入离线缓存目录，后台定时器按配置间隔（最小 15 分钟）轮询并在内容 SHA-256 变更且当前激活运行态时热重载。
- **后端全代理鉴权、三层防断网守护与纯 Go STUN**：启动前执行监听端口冲突预检，动态分配仅绑定 `127.0.0.1` 的随机 Clash API 端口与 32 字节随机十六进制 Bearer 密钥，运行时配置 `0600` 落盘并在停止时覆零安全删除；三层系统代理守护（Windows Job Object `KILL_ON_JOB_CLOSE` + 独立 `--sysproxy-guard` 守护进程 + 冷启动 `RecoverStaleSystemProxy` 兜底回滚）保障异常退出不断网；纯 Go RFC 5389 UDP STUN 客户端支持 `XOR-MAPPED-ADDRESS` / `MAPPED-ADDRESS`（IPv4/IPv6，默认 `stun.cloudflare.com:3478`）。
- **界面与边界约束**：严格遵守 Route A 基础组件封装层与双主题语义令牌，等宽数值与日志区严格纯 ASCII 渲染，支持窄容器零横向溢出。

### 非目标（Non-Goals）
- 不在「本机代理」面板内重复维护独立设置子页（所有静态参数统一收敛至全局「设置 -> 本机代理与内核」）；本期不启用 TUN 虚拟网卡驱动；绝不向前端或局域网暴露 Clash API 端口、Bearer 密钥或远程配置明文 Basic-Auth 凭据。

### 确定性验收规则与异常边界
1. 停机态仅展示 `仪表 / 日志 / 工具`、正方形 `[ ▶ ]` 按钮与单张 `配置` 卡片；运行态动态呈现 `概述 / 组（hasGroups 时）/ 连接 / 规则 / 日志 / 工具`、`[ HH:MM:SS ■ ]`、`仪表项目` 卡片自定义、独立 `系统 HTTP 代理` 卡片与配置驱动 `模式` 卡片。
2. 真实 `sing-box 1.14.3` 驱动下：0 分组 0 `clash_mode` 本地配置回报 `hasGroups: false`、`modeList: ["Rule"]`；自定义 `CN / Gaming` `clash_mode` + `selector` 分组配置回报 `hasGroups: true`、`modeList` 包含自定义模式并支持大小写无关热切为规范大小写；切回内置 `SubscriptionProfile` 自动回退标准模式并完成 `Global -> Direct -> Rule` 切换。
3. 远程 URL 配置支持 Basic-Auth 脱敏入 Vault、离线缓存校验、手动/定时 SHA-256 差异热重载与删除联动清理；`组` 折叠延迟点阵、`连接` 多维检索与实时速率、`日志` 暂停冻结高亮导出及 `工具` RFC 5389 STUN 检测全部通过全量测试与多视口校验。
4. 监听端口冲突与内核缺失均返回结构化引导而不崩溃；模拟主进程异常退出或残留备份快照冷启动后，系统代理完整恢复至原始状态并移除备份快照。

### v1.1.0 与 v2 架构演进补充
- 支持对齐官方 SFW 习惯的内置订阅配置解耦快照机制：支持手动刷新快照与可配置自动更新周期，使节点池草稿编辑不意外污染当前运行中的本机代理配置。
- 从固定快照编译 Sidecar 配置时同步提取出站节点敏感凭据注入日志与校验脱敏列表，避免明文密码或 UUID 在校验报错或内核日志中泄漏。

#### 9.6 独立「节点测速」工作台、1:1 speed.skk.moe 单线程默认引擎、全局网卡单飞队列、内置 app.speedtest 与 Agent 实时测速流
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.8、9.4、9.2、8.1 ｜ 验收命令：`go test -race -count=1 ./internal/probe/... ./internal/subscription/... ./internal/flow/... ./internal/agent/... ./internal/app/...` ｜ ID：`F_SPEEDTEST_V2_BENCH`

交付对标 SukkaW/speed.skk.moe 算法的独立「节点测速」工作台与全类型代理节点（自建/外部订阅/住宅跳板链）单飞测速引擎，所有入口默认锁定 Single 单线程与省流关上行，并在主面板与 Agent 对话框双端实时渲染采样全过程。

### 业务场景与交互流程
- 用户从左侧主导航或命令面板进入独立「节点测速」面板，可按「全部 / 自建主机节点（支持按归属主机筛选）/ 外部订阅 / 住宅跳板链」筛选任意已就绪 `ProxyNode`；面板与所有调用入口显式注明默认 `Single`（单线程）且默认关闭上行省流，用户可按需切 `Multi` 或开启上行及切换公共靶站组。
- 无论从面板手动点测、批量多选测速、定时巡检还是在右侧 AI 助手抽屉让 Agent 调用 `speedtest_run` 测某节点，均汇入全局唯一的物理网卡单飞队列（严禁同时测速抢占网卡带宽），运行中再次点击其他节点自动显示排队序号并顺次接力；Agent 调用 `speedtest_run` 时，对话框气泡内实时动画展示排队态、40 帧空载延迟柱、平滑吞吐曲线爬坡、满载延迟膨胀与随时可点的「停止」按钮，并可通过只读 `speedtest_logs_read` 分析午间与晚高峰掉速日志。
- 面板「定时测速计划」子页与 Flow v2 通过内置纯测速应用步 `app.speedtest` 执行定时单线程省流巡检（不覆盖用户节点池配置，切参数不改 `flow.yaml` `codeDigest`），并在关联主机月流量已用达到阈值时自动熔断跳过压测。

### 核心设计机制
- **1:1 `speed.skk.moe` 采样与稳态收敛算法**：首包 `HEAD` 仅作冷连接握手热身并丢弃（单独记录 Cold TTFB），随后在复用长连接上按 `50ms` 节拍采样 `40` 次 `HEAD` 计算中位数空载延迟与相邻绝对差均值抖动（MAD Jitter）；吞吐阶段按 `100ms` 采样并剔除前 `1.5s` 慢启动期，取最近 `5s` 窗口砍掉最慢 `20%` 与最快 `10%` 的非对称截尾均值作为稳态速率（Sustained Mbps），在 `7~15s` 区间内连续 `2s` 波动 `< ±4%` 自动早停；下载采用 `50%` 预取消除流切换凹坑，可选上行采用 `256 KiB ~ 32 MiB` 自适应 `~1s` POST 块严格计时至远端 HTTP 响应确认（杜绝本地代理内存缓冲虚高），期间每 `200ms` 并发探测满载延迟计算缓冲膨胀增量。
- **全协议隔离编译与物理网卡直连绑定**：复用订阅编译器为目标 `ProxyNode`（含 `DetourNodeID` / `__relay_group__` 住宅跳板链，严守 `ErrExitRelayGuard` 明文防泄漏）生成绑定本机非 TUN 物理网卡的临时隔离 `sing-box` 实例，`Single` 模式严格限制单连接池（`MaxConnsPerHost: 1`），`Multi` 模式放开多连接并发，结果持久化入 SQLite 测速日志表并同步回写节点池最新延迟与吞吐。

### 确定性验收规则与异常边界
1. `Single` 默认模式与 `speed.skk.moe` 数学原语（中位数、相邻差抖动、`1.5s` 慢启动剔除、`-20%/-10%` 非对称截尾均值、`2s < ±4%` 自适应早停与满载膨胀计算）单测 100% 精确对齐；带中转跳板链的 `HTTP/SOCKS5` 住宅节点严格经前置跳板出站测速，零明文凭据直连泄漏。
2. 并发提交多个测速任务（手动 + Flow `app.speedtest` + Agent `speedtest_run`）时全局活跃运行数始终 `<= 1`，后续任务进入 FIFO 排队并支持随时取消；`app.speedtest` 不篡改节点路由分组配置，主机月流量超阈值自动熔断跳过后台压测。

#### 9.7 基于 IPQuality 的可配置节点自动分级规则卡与严选候选确认入池
> 状态：等前置 ｜ 波次计划：`active` ｜ 前置依赖：9.2、9.1、8.5 ｜ 验收命令：`go test -race -count=1 ./internal/subscription/... ./internal/app/... && npm --prefix frontend run test -- --run src/features/subscription` ｜ ID：`F_SUB_IPQUALITY_GRADING`

打通全协议通用上线入池桥接，并在分流策略页提供基于 IPQuality 的可视化自动分级规则卡与严选候选人工确认保护。

### 业务场景与交互流程
- 在「节点与订阅 -> 分流策略」新增直观的「自建节点 IP 自动分级规则」卡片，支持基于 `IPQuality` 检测结果调整三档规则：严选候选线（允许的 IP 属性如家宽/原生商宽、风控分上限、0 黑名单与 Claude 解锁）、`AI` 组线（风控分上限与主流 AI 解锁）以及高风控/AI 受限自动降级目标（`日常` 或 `下载` 组）。
- 新机上线或点击「保存并重算未锁定节点」时，达到严选条件的节点默认安全归入 `AI` 组并在节点池点亮「达标可升严选」提示，用户点击确认后才晋升并锁定至 `Claude 严选`；高风控机房广播节点自动降级至 `日常/下载` 组，绝不混入 `AI` 组；所有人工手动锁过档位（`tier_locked = 1`）的节点一律跳过不覆盖。

### 核心设计机制
- **通用协议入池契约**：升级 `UpsertFlowNode` 与 `SelfHostedNodeSpec` 支持通用 `endpoints` 协议清单（覆盖 `AnyTLS-Reality`、`VLESS-Reality`、`Hysteria2` 自签证书公钥钉扎/指纹校验及任意标准分享链接扩展），并在 `sing-box` 与 `Clash/Mihomo` 双编译器中自动注入自签证书校验参数（免域名且防中间人）。
- **确定性纯函数分级器**：基于主机最新 `IPQualityReport` 执行可配置分级求值，输出目标 `tier`、命中原因摘要与 `strictCandidate` 标记，持久化于分流配置并支持无重测历史即时重算。

### 确定性验收规则与异常边界
1. `UpsertFlowNode` 准确注册单选或多选的 `AnyTLS-Reality`、`VLESS-Reality`、`Hysteria2` 节点并完成双格式订阅编译；高风控（如分数 `>= 60`）节点自动降级入 `日常/下载` 组，不再硬编码塞入 `AI` 组。
2. 满足严选规则的新节点初始 `tier` 严格为 `quality` 且 `strictCandidate = true`，未经用户二次确认前绝不自动进入 `strict`；执行一键重算时 `tier_locked = 1` 的节点档位 100% 不变。

## 业务状态流转闭环

- **[配置与主题生效]** `已保存` → `草稿预览中`（触发：修改低风险外观/终端/语言键） — 关联需求：2.1、3.1、3.2
- **[配置与主题生效]** `草稿预览中` → `已保存生效` `[终态]`（触发：用户点击写入配置并校验通过） — 关联需求：3.1
- **[配置与主题生效]** `草稿预览中` → `已保存`（触发：用户点击一键撤销） — 关联需求：3.1、3.2
- **[配置与主题生效]** `已保存` → `待人工确认`（触发：Agent 或编辑器提议修改高风险安全键） — 关联需求：3.1
- **[配置与主题生效]** `待人工确认` → `已保存生效` `[终态]`（触发：人工确认 Diff 批准保存） — 关联需求：3.1
- **[配置与主题生效]** `待人工确认` → `已拒绝回退` `[终态]`（触发：人工拒绝变更） — 关联需求：3.1
- **[凭据生命周期]** `明文录入` → `保险箱已加密`（触发：经新增/编辑主机表单、对话内阻塞式零信任凭据卡（InlineVaultInputCard）或连接器临时句柄转正生成 vault:// 句柄并落库密文） — 关联需求：1.7、6.1、5.1
- **[凭据生命周期]** `保险箱已加密` → `保险箱已轮换` `[终态]`（触发：经真实轮换密钥弹窗或两阶段主密钥轮换更新密文，擦除前端内存明文并保持引用句柄有效） — 关联需求：5.1
- **[凭据生命周期]** `保险箱已加密` → `保险箱已清理` `[终态]`（触发：联检主机、模型、连接器与工作流零引用并经 ConfirmDialog 确认后安全删除凭据） — 关联需求：5.1
- **[主机SSH与SFTP生命周期]** `未连接` → `已入库并保活PTY`（触发：经手动表单（含 4 模式 SSH 通道与备注）直写凭据保险箱并执行画像/直连探活/只读验机，幂等沉淀 6 维自动标签（与手动标签隔离、支持静音防复活及侧栏限 3+N 动态筛选），显式点击建立真实 SSH PTY 会话） — 关联需求：6.2、6.3、6.1、5.1
- **[主机SSH与SFTP生命周期]** `已入库并保活PTY` → `切机后台保活`（触发：在左侧主机列表切换选中其他主机） — 关联需求：6.3、6.1
- **[主机SSH与SFTP生命周期]** `切机后台保活` → `已入库并保活PTY`（触发：切回原主机恢复缓冲并继续交互） — 关联需求：6.4、6.3
- **[主机SSH与SFTP生命周期]** `已入库并保活PTY` → `SFTP安全写入`（触发：支持拖拽上传与分块进度条、受限八进制 chmod（拦截特殊位与根目录）、纯 JS 离线语法高亮预览与 JSON/YAML 保存前语法校验，确认 .bak 备份后通过 SFTP 安全保存或上传文件） — 关联需求：6.4
- **[主机SSH与SFTP生命周期]** `SFTP安全写入` → `已入库并保活PTY`（触发：写入完成记录脱敏日志并保持会话存活） — 关联需求：6.4
- **[主机SSH与SFTP生命周期]** `已入库并保活PTY` → `已断开清理` `[终态]`（触发：主动点击断开返回就绪连接面板（切页不再自动重连）或退出前清理活跃连接） — 关联需求：6.4、6.3
- **[AI助手会话与人工确认闭环]** `空闲会话` → `流式推理与只读排查`（触发：按需懒加载抽屉后经静态可缓存前缀（-52.2% 样板令牌）与锚定 @上下文提交自然语言（唯一 /flow、3 档自主模式、运行期输入框常开：回车加入单会话 FIFO 队列，Ctrl/Cmd+Enter 原子 interrupt 立即转向，分叉经确认弹窗），以零 parse5 Markdown 与异步 Shiki 流式呈现） — 关联需求：1.4、1.2、1.3、1.6
- **[AI助手会话与人工确认闭环]** `流式推理与只读排查` → `流式推理与只读排查`（触发：统一 PolicyEngine 与强化 L0 词法分类器（严阻 awk/sed/curl -L/jq env 与 *.env）放行只读工具（含 flow_list/flow_inspect/flow_runs_read、L0 只读 ssh_exec、vps_facts_read、订阅/探针查询）及 L0 本地草稿 flow_upsert） — 关联需求：1.7、1.1、1.4、1.8、1.3
- **[AI助手会话与人工确认闭环]** `流式推理与只读排查` → `待人工确认`（触发：统一 PolicyEngine 拦截未授权 L1（智能模式首选「批准并本会话自动执行此主机」）与全部永不降级 L2 红线（含未信任 flow_run 行级 Diff、删机/破坏命令/敏感路径/安全配置与令牌轮换），同轮多项自动合并清单） — 关联需求：1.7、1.1、1.4、1.8
- **[AI助手会话与人工确认闭环]** `待人工确认` → `执行与多机进度回流`（触发：人工确认批准后通过原子认领守卫与能力二次复核执行并实时回流单/多机进度矩阵） — 关联需求：1.1、1.4、1.6
- **[AI助手会话与人工确认闭环]** `执行与多机进度回流` → `已完成` `[终态]`（触发：执行完毕后进入有界 20 轮续跑循环（5 分钟超时、超轮次追加无工具总结兜底并完整累计令牌遥测），输出安全 Markdown 写入历史；干净 finish 自动续发 FIFO 队首，遇 length/max_tool_rounds 截断提供一键继续生成） — 关联需求：1.4、1.3、1.6
- **[AI助手会话与人工确认闭环]** `待人工确认` → `已拒绝终止` `[终态]`（触发：人工拒绝高风险操作或关闭审批） — 关联需求：1.1、1.4
- **[AI助手会话与人工确认闭环]** `流式推理与只读排查` → `已完成` `[终态]`（触发：无需高风险写操作直接输出安全Markdown最终答复或Abort安全中止清理） — 关联需求：1.4、1.2、1.3、1.6
- **[多机流程编排与安全拦截恢复闭环]** `流程中心待命` → `画布编排中`（触发：首次启动自动实体化默认模板，或在 208px 左栏新建/导入 .rhflow.zip、经 /flow 提纯或主机概览直跳进入 Flow v2；内联主机弹层即刻写入 SQLite v15 零脏态且不变 codeDigest，点步骤打开 740px 居中多文件编辑弹窗） — 关联需求：8.2、8.3、8.1
- **[多机流程编排与安全拦截恢复闭环]** `画布编排中` → `流程中心待命`（触发：在 740px 居中弹窗（与 AI 抽屉无挤压共存）无损编辑 flow.yaml 与多文件脚本（Vault.ScrubSourceCode 保护语法），或由 Agent 经 flow_upsert 写入本地草稿（保留 .rh-undo/ 回滚）并自动重算全目录 codeDigest） — 关联需求：8.3、8.1
- **[多机流程编排与安全拦截恢复闭环]** `画布编排中` → `多机执行中`（触发：点击顶栏运行：已信任 codeDigest 且磁盘无篡改 0 弹窗原位运行；未信任或改动则弹一次性行级代码 Diff 与业务效果信任窗，签发后由纯 Go 线性引擎执行（支持 AnyTLS+REALITY/托管 sing-box 快测与真实上游 CFSM 心跳核验）） — 关联需求：8.2、8.3、8.4
- **[多机流程编排与安全拦截恢复闭环]** `流程中心待命` → `多机执行中`（触发：在 208px 左栏就地运行、经 SQLite v15 flow_schedules 本地时区 Cron 触发或经 Agent flow_run 调度：已信任且无篡改 0 弹窗运行，未信任或导入/AI 流程强制走 L2 行级 Diff 确认，Cron 安全跳过并写告警） — 关联需求：8.2、8.1、8.4
- **[多机流程编排与安全拦截恢复闭环]** `多机执行中` → `风险阈值拦截终止` `[终态]`（触发：逻辑分支或安全门控命中红线阈值，立即阻断全部下游写入与产物交付步骤） — 关联需求：8.2、8.4
- **[多机流程编排与安全拦截恢复闭环]** `多机执行中` → `待人工介入修复`（触发：执行中遇多机首台停顿护栏（waiting_canary）、步骤执行报错（needs_rescue）、缺失托管 sing-box 或代码指纹漂移时原位挂起，步骤行直接展示恢复操作条与原因摘要） — 关联需求：1.4、8.2、8.4
- **[多机流程编排与安全拦截恢复闭环]** `待人工介入修复` → `多机执行中`（触发：用户点击原位「重试本步」「跳过继续」「查看脚本」（直开 740px 居中弹窗脚本页签）或「交给 AI 助手诊断修复」（直达 Agent 抽屉并挂载 @flow:<slug> 与救援横幅），经纯 Go 线性引擎无缝恢复继续执行） — 关联需求：1.4、8.4
- **[多机流程编排与安全拦截恢复闭环]** `待人工介入修复` → `异常中止已回滚` `[终态]`（触发：人工拒绝审批或 SFTP/部署校验失败自动回滚 .bak/.prev 快照并收敛终态） — 关联需求：1.4、8.4
- **[多机流程编排与安全拦截恢复闭环]** `多机执行中` → `已完成并写入回放` `[终态]`（触发：纯 Go 线性引擎流式回传步骤日志，通过 $RH_SECRETS_FILE（0600 拉取清除入保险箱）与 6 类声明式业务效果回写主机画像/自动标签/分协议节点池/真实心跳在线态，并在步骤行原位展示结果与按主机隔离的离线 SVG 二维码） — 关联需求：8.3、8.4
- **[软件更新与运行中任务退出保护]** `版本巡检待命` → `已是最新无操作` `[终态]`（触发：定时或手动检查清单后版本不高于当前版本） — 关联需求：7.1
- **[软件更新与运行中任务退出保护]** `版本巡检待命` → `发现新版本`（触发：拉取签名清单发现更高版本且未被跳过，仅点亮设置齿轮静默微点（notify-only 不下载）） — 关联需求：4.1、7.1
- **[软件更新与运行中任务退出保护]** `发现新版本` → `已跳过版本` `[终态]`（触发：用户点击跳过此版本并持久化 skippedVersion） — 关联需求：3.1、7.1
- **[软件更新与运行中任务退出保护]** `发现新版本` → `断点下载与验签中`（触发：用户手动点击下载（或已通过人工确认开启 auto-download），经代理或 mirrorUrl 执行 Range 断点下载） — 关联需求：7.1、7.2
- **[软件更新与运行中任务退出保护]** `断点下载与验签中` → `验签失败已丢弃` `[终态]`（触发：SHA-256 或 Ed25519 验签失败，立即删除暂存包并写入告警日志） — 关联需求：7.2
- **[软件更新与运行中任务退出保护]** `断点下载与验签中` → `已就绪待更新`（触发：SHA-256 与 Ed25519 双重校验通过并进入暂存就绪态） — 关联需求：7.2
- **[软件更新与运行中任务退出保护]** `已就绪待更新` → `退出保护拦截中`（触发：用户触发立即重启并更新，检测到活跃 SSH/SFTP/Workflow/人工确认会话并展示三选一安全保护） — 关联需求：4.1、7.2
- **[软件更新与运行中任务退出保护]** `已就绪待更新` → `快照备份与升级交接中`（触发：巡检无活跃任务（0 阻断）时直接生成配置与数据库快照并执行更新交接） — 关联需求：7.2
- **[软件更新与运行中任务退出保护]** `快照备份与升级交接中` → `升级完成` `[终态]`（触发：新版本交接成功） — 关联需求：7.2
- **[软件更新与运行中任务退出保护]** `快照备份与升级交接中` → `已回滚至升级前快照` `[终态]`（触发：升级失败或用户经 ConfirmDialog 且通过运行中任务退出保护守卫触发回滚，完整性校验恢复 settings.json、数据库与 vault.key，清理挂起审批并重载 Cron） — 关联需求：7.2
- **[软件更新与运行中任务退出保护]** `退出保护拦截中` → `已排队退出安装` `[终态]`（触发：用户选择改为退出软件时安装，保留活跃会话待进程退出时再交接更新） — 关联需求：7.1、7.2
- **[软件更新与运行中任务退出保护]** `退出保护拦截中` → `快照备份与升级交接中`（触发：等待活跃任务全部清零后自动触发，或用户选择强制保存快照并立即重启） — 关联需求：7.2
- **[AI助手会话与人工确认闭环]** `流式推理与只读排查` → `待内联凭据录入`（触发：调用 vps_create_host/vps_rotate_credential/connector_register/vault_request_secret 阻塞挂起，在对话流内渲染 InlineVaultInputCard） — 关联需求：1.7、1.1、1.4、5.1
- **[AI助手会话与人工确认闭环]** `待内联凭据录入` → `流式推理与只读排查`（触发：用户提交内联凭据经原子认领直写凭据保险箱（仅回传句柄与脱敏结果）或取消后，自动唤醒有界多步 Agent 循环续跑） — 关联需求：1.7、1.4、6.1、5.1
- **[外部服务连接器与临时凭据生命周期]** `文档探测与待注册` → `待连接器确认与凭据录入`（触发：手动开启 apiConnectors 后经带 24h 磁盘缓存与防重复检查的 doc_fetch 读取文档，发起 connector_register 锁定 allowedHosts、docUrl、已学习接口清单与技能草案并弹出内联凭据卡） — 关联需求：1.7、1.1、1.4
- **[外部服务连接器与临时凭据生命周期]** `待连接器确认与凭据录入` → `连接器已就绪`（触发：人工批准域名白名单并通过内联卡将密钥写入 vault://connector/<id>，同步持久化 docUrl/endpoints/playbookSkill 并向后续新会话系统提示词自动注入接口清单实现零重复抓取） — 关联需求：1.7、3.1、5.1
- **[外部服务连接器与临时凭据生命周期]** `连接器已就绪` → `调用执行与临时句柄签发`（触发：执行兼容公网域名桌面 TUN Fake-IP 与系统代理且保持字面/私网/混合 DNS 零信任拦截与跨跳脱头的 connector_http_call（含路径占位注入，响应体与认证头敏感值拦截为双维隔离 128 槽 vault://ephemeral/）） — 关联需求：1.7、5.1
- **[外部服务连接器与临时凭据生命周期]** `调用执行与临时句柄签发` → `已转正并沉淀技能` `[终态]`（触发：将临时句柄转正为永久 vault://ssh/<id> 入库主机或经人工确认保存用户技能 SKILL.md 并由 read_skill 按需加载复用） — 关联需求：1.7、6.1、5.1
- **[外部服务连接器与临时凭据生命周期]** `待连接器确认与凭据录入` → `已拒绝取消` `[终态]`（触发：人工拒绝连接器注册或取消内联凭据录入，零密钥保存） — 关联需求：1.7、1.4
- **[外部服务连接器与临时凭据生命周期]** `连接器已就绪` → `已停用或删除` `[终态]`（触发：用户在设置「外部服务连接器」页签停用或删除连接器并释放凭据保险箱引用） — 关联需求：1.7、3.1
- **[节点入池、分级编译与订阅发布闭环]** `节点池待同步` → `节点已入池分级`（触发：录入加密订阅源并执行三格式指纹差分同步（外部源硬锁普通/下载档位）、手动导入 URI 或接收五步上线自建节点；晋升严选须经安全确认弹窗） — 关联需求：9.1、5.1
- **[节点入池、分级编译与订阅发布闭环]** `节点已入池分级` → `编译预检通过`（触发：选定 L0/L1（含 process_name）/L2 分级分流方案并可先经四层分流命中测试器验证，编译 sing-box 1.12+/1.14+ 或 Clash/Mihomo (.yaml) 配置并通过三重门禁（严选隔离、本机校验或 Mihomo 结构/环路/CSV 校验、100% 脱敏预览）） — 关联需求：9.2
- **[节点入池、分级编译与订阅发布闭环]** `编译预检通过` → `公网已发布并验活`（触发：向经安全确认初始化的纳管公网主机执行 SFTP 原子写入（.json/.yaml）并完成源站 HTTP 200 OK 与 SHA-256 验活，输出掩码链接、sing-box:// 或 clash:// 客户端直导链接与本地离线纯 JS SVG 二维码） — 关联需求：9.3、8.2
- **[节点入池、分级编译与订阅发布闭环]** `公网已发布并验活` → `公网已发布并验活`（触发：经安全确认执行令牌轮换（生成新 32 字节随机令牌、推送验活、即时删除远端旧文件使旧链返回 404 并回收旧密钥）或由 Flow v2 本机应用动作 app.sub_publish 触发同步重发） — 关联需求：9.3、5.1、8.2
- **[节点入池、分级编译与订阅发布闭环]** `公网已发布并验活` → `已撤销下线` `[终态]`（触发：经安全确认触发立即撤销下线，删除远端托管文件使订阅链接即时返回 404 并写入发布审计记录） — 关联需求：9.3
- **[节点入池、分级编译与订阅发布闭环]** `编译预检通过` → `已导出本地文件` `[终态]`（触发：选择本地导出写入受控用户目录 exports/（权限 0600，拦截路径穿越与内部敏感文件覆写）并记录审计日志） — 关联需求：9.3
- **[双模探针中枢部署与被动实时推送闭环]** `探针中枢未部署` → `中枢就绪并被动推送`（触发：部署 CF Worker+DO（优先）或经确认初始化公网主机 --probe-hub，单机以派生 HMAC 写令牌上报约 580 倍精简的 1 点增量帧（稳态 0 库写+30s 单事务批量缓存），桌面端单条加密 WS 被动接收并经外部状态库与隐藏页签有界队列刷新主机树与三网折线） — 关联需求：6.5、3.1、5.1
- **[双模探针中枢部署与被动实时推送闭环]** `中枢就绪并被动推送` → `中枢就绪并被动推送`（触发：断连指数退避并临时回退低频 /v1/snapshot；批量下发或线性 5 步步骤 ⑤ 执行服务端与目标机前置亮灯、废除静默假通过（支持配置中枢/确认初始化合格公网兜底/显式跳过打标待装探针）及真实新心跳验收（探针在线或探针待上报）） — 关联需求：6.5、8.2
- **[双模探针中枢部署与被动实时推送闭环]** `中枢就绪并被动推送` → `节点健康已联动降级` `[终态]`（触发：收到 host_offline 或月流量达到 monthlyQuotaWarnPct 告警阈值，点亮概览配额告警徽章并自动将关联自建代理节点健康态联动降级为 degraded） — 关联需求：6.5、9.1
- **[双模探针中枢部署与被动实时推送闭环]** `中枢就绪并被动推送` → `密钥已安全轮换` `[终态]`（触发：经安全确认弹窗执行 RotateHubTokens（轮换写入主密钥与只读令牌、重启 systemd/OpenRC 服务并验证旧令牌即刻返回 403）） — 关联需求：6.5、5.1
- **[本机托管 sing-box 代理运行与三层防断网守护闭环]** `内核待就绪` → `内核就绪并完成防自环编译`（触发：通过五级二进制查找（环境变量/自定义路径/托管目录/内置目录/PATH）或经 SHA-256 校验下载/本地导入就绪 sing-box，选取内存 SubscriptionProfile 或外部 .json/.jsonc 执行去 TUN、零 detour:direct 与高优先级 RouteHelm 防自环直连规则编译并校验端口无冲突） — 关联需求：9.4、9.2
- **[本机托管 sing-box 代理运行与三层防断网守护闭环]** `内核就绪并完成防自环编译` → `Sidecar 运行与策略热切测速`（触发：在 OS Job Object/进程组内无黑框拉起 sing-box Sidecar（监听 Mixed 127.0.0.1:7897 与随机回环 Clash API + 随机 Bearer 密钥），按需原子备份并启用系统代理同时拉起 --sysproxy-guard 守护进程，顶栏 TitlebarProxyChip 与系统托盘同步在线态） — 关联需求：9.5、9.4
- **[本机托管 sing-box 代理运行与三层防断网守护闭环]** `Sidecar 运行与策略热切测速` → `Sidecar 运行与策略热切测速`（触发：在 SFW 六视图工作台或系统托盘经 Go 后端代理执行 Rule/Global/Direct 模式热切、策略组选节点与 URLTest 测速、连接筛选断连、防自环规则查看、配置热重载或由 Agent 只读调用 proxy_status_read 诊断状态） — 关联需求：9.5、3.1
- **[本机托管 sing-box 代理运行与三层防断网守护闭环]** `Sidecar 运行与策略热切测速` → `已停机并三层安全还原系统代理` `[终态]`（触发：用户手动停机/退出触发优雅停止与原子还原并覆零清理运行时配置，或遭遇崩溃/强杀时由 Windows Job Object 终止子进程、--sysproxy-guard 守护进程自动回滚系统代理，以及下次启动 RecoverStaleSystemProxy 兜底还原并清除残留备份） — 关联需求：9.5、9.4
- **[节点单飞测速与真实路由验真闭环]** `网卡单飞空闲` → `独占采样与实时推流`（触发：从独立「节点测速」面板、内置流程步 app.speedtest 或 Agent speedtest_run 提交节点测速请求（默认锁定 Single 单线程、关上行省流），获取全局物理网卡单飞锁并拉起物理网卡绑定的隔离 sing-box 采样流） — 关联需求：9.4、9.6
- **[真实去回程路由追踪与AI线路验真闭环]** `路由待探测` → `去回程轨迹已富化`（触发：在独立「线路轨迹」面板（含新购未建节点裸 VPS）或经 Agent route_trace_run 发起绑定物理网卡去程与只读 SSH 回程逐跳探测，本地完成 ASN 骨干网打标与 CoPP 假丢包剥离） — 关联需求：6.2、6.6
- **[真实去回程路由追踪与AI线路验真闭环]** `去回程轨迹已富化` → `已输出AI线路验真结论` `[终态]`（触发：呈现去回程并排对比逐跳表，默认掩码家庭宽带末段 IP 后将真实骨干跳点与海缆阶跃喂给 Agent，在对话气泡实时渲染逐跳轨迹并输出三段式人话线路诊断） — 关联需求：6.6
- **[节点单飞测速与真实路由验真闭环]** `独占采样与实时推流` → `稳态收敛落库并顺次出队` `[终态]`（触发：完成 40x 50ms 空载延迟采样与 1.5s 预热后连续 2s 波动 <±4% 自动稳态早停（或达 15s 上限），持久化测速日志、回写节点池指标并自动顺次消费单飞等待队列下一节点） — 关联需求：9.6
- **[节点单飞测速与真实路由验真闭环]** `独占采样与实时推流` → `已手动中止并释放单飞锁` `[终态]`（触发：用户在测速面板或 Agent 实时测速气泡点击停止按钮取消当前运行（或清空等待队列），立即终止隔离采样流并释放全局网卡单飞锁） — 关联需求：9.6

## 拍板决策记录

- **[已拍板 · Q1]** 桌面端外壳与后端运行时选型：方案 A Go 1.27.4 + Wails v3.1.0 + modernc.org/sqlite v1.62.0（Pure-Go 零 CGO，WAL/FTS5）+ 无头随机 Bearer HTTP 桥接（推荐） → **结论**：已落定采用 Go 1.27.4 + Wails v3.1.0 + modernc.org/sqlite v1.62.0（Pure-Go 零 CGO，WAL/FTS5）+ golang.org/x/{crypto,sys} + pkg/sftp + coder/websocket 及无头随机 Bearer HTTP 桥接
- **[已拍板 · Q2]** 前端 UI 底座与产品边界：方案 1 @base-ui/react 1.9 + Tailwind CSS v4.3 + Route A 34 项统一封装（含全套 MIT prompt-kit 原语，零 @radix-ui/*），目录即流程（Folder-as-Flow）纯 Go 线性执行与极简 2 栏+740px 居中多文件编辑弹窗，非破坏兼容旧数据与只读 WAL 自动迁移（推荐） → **结论**：已落定采用 @base-ui/react 1.9 + Tailwind CSS v4.3 + Route A 34 项统一封装层（含全套 MIT prompt-kit 原语，零 @radix-ui/*）+ Wave 29 目录即流程（Folder-as-Flow）纯 Go 线性执行器与极简 2 栏+740px 居中多文件编辑弹窗 + 非破坏兼容与旧目录只读 WAL 迁移
- **[已拍板 · Q3]** UI 令牌（.spec/tokens.css）与 10 个正交原型（.spec/prototypes/**，覆盖 Figma v2 全部 15 个桌面界面，含浅色航舵晨光与暗色 obsidian-charcoal-v2）是否对齐确认并解锁编码？ → **结论**：用户已拍板确认：Wave 0 的 .spec/tokens.css 与 10 个正交原型（覆盖 Figma v2 全部 15 个桌面界面及双主题）对齐完成，解锁 Wave 1-5 编码与 E2E 测试；确认采用路线 A（v1 保持 Coss UI @base-ui/react 不动，严格经由 UI 基础封装层与语义 aria-label 调用，后续在适合局部渐进混用 Vercel ui-sdk）。
- **[已拍板 · Q4]** Wave 6 精修范围与自动化视觉质检闭环：同时修复 5 项 UI 视觉短板 + 8 项 Agent 交互问题（含能力管理就地弹窗）+ 拉起专用 UI/UX 视觉巡检与打磨 Agent 自动迭代并固化视觉巡检脚本（推荐） → **结论**：用户已确认全量推进 Wave 6：修复 5 项 UI 视觉短板 + 8 项 Agent 交互问题（含能力就地弹窗）+ 单独拉起专用 UI/UX 视觉巡检与打磨 Agent 自动迭代，并将视觉巡检脚本固化到仓库复用于后续迭代
- **[已拍板 · Q5]** AI 对话渲染与交互技术栈：streamdown 2.8（[raw, sanitize] + O(N) 嵌套围栏修复）+ 纯 JS 离线 @shikijs/* 4.6（14 门语言，零 WASM/Oniguruma/CDN）+ use-stick-to-bottom 1.1 + 全套 MIT prompt-kit（零 @radix-ui/*）+ 原子 SQLite FTS5 撤回重发（推荐） → **结论**：已于 Wave 10–14 全量落地：streamdown ^2.8.1 + 纯 JS 离线 @shikijs/* ^4.6.0（14 门语言，零 WASM/CDN）+ use-stick-to-bottom ^1.1.6 + 全套 MIT prompt-kit（10 项 AI 原语）+ 原子 SQLite FTS5 RewindSession 截断撤回
- **[已拍板 · Q6]** 本地模型发现与外部服务连接器网络底座：五层端口无关 Magpie 发现（Win32 GetExtendedTcpTable / Unix /proc+lsof）+ 一次学习永久复用连接器（24h 磁盘缓存 + 兼容桌面 TUN Fake-IP 198.18.0.0/15 与系统代理的零信任 SSRF + 128 槽 LRU 加密临时凭据）（推荐） → **结论**：已于 Wave 10–12 全量落地：golang.org/x/sys 原生 Win32 套接字五层端口无关 Magpie 发现、TUN Fake-IP (198.18.0.0/15 + fc00::/18) 与 Windows 注册表代理感知 SSRF 引擎，以及一次学习永久复用连接器与 24h 磁盘文档缓存
- **[已拍板 · Q7]** 核心引擎演进与双模传输策略：Wave 16 Plan A 经用户拍板将流程引擎与画布升级为 CloudWeGo Eino v0.9.23（纯 Go 零 CGO）+ @xyflow/react v13 + 离线按需分包 elkjs + zustand/zundo + 离线纯 JS qrcode，同时保留纯 Go 5 字段本地时区 Cron、零 zod 前后端对齐配置校验器及 @xterm/xterm 6.0 按需连接 + coder/websocket 无头桥接（推荐） → **结论**：已于 Wave 16 Plan A 经用户拍板升级：工作流引擎与画布演进为 CloudWeGo Eino v0.9.23（CGO_ENABLED=0 纯 Go 图编排与 SQLite 检查点）+ @xyflow/react ^13.0.3 + 懒加载离线 elkjs ^0.12.2 + zustand ^5.1.0/zundo ^2.3.0 + 离线纯 JS qrcode ^1.5.4（零 @radix-ui/*、零 CDN）；同时保留零依赖纯 Go 5 字段本地时区 Cron、零 zod 前后端对齐配置校验器及 @xterm/xterm ^6.0.0 按需连接 + coder/websocket 无头终端通道
- **[已拍板 · Q8]** 质量保障与自动化视觉巡检工具链：Vitest 5.1 + jsdom 31 + Testing Library、ESLint 9 扁平配置 + Route A 边界静态门禁、go test -race + 进程内纯 Go 协议夹具、Playwright 无头 Chromium 12 屏隔离临时二进制巡检 + 压缩 dist 与裁剪二进制核验 + spec ui-check（推荐） → **结论**：已固化全自动验收闭环：Vitest 5.1（26 套件/177 单测，含 1,342/1,342 四文件词条对齐与 Flow v2 回归）、ESLint 9（90 份受限业务文件 / 34 项 Route A 原语门禁）、go test -race（16/16 内部包 + tests/e2e 全绿）、Playwright 12 屏巡检（零污染 bootstrap.json）、压缩 dist 3.26 MiB（FlowWorkspace 89.33 KiB，0 xyflow/elk/parse5/rehype-raw）与裁剪发布二进制 26.79 MiB 核验及 spec ui-check（0/0/0/0/0）
- **[已拍板 · Q9]** Wave 16–18 Plan A 多目标工作流与官方 React Flow UI 架构不变量：12 项原子节点 + 4 套 3 列无裁切官方模板；SQLite Gob 安全脱敏检查点保障跨重启微调审批与 RerunFromNode 复用；嵌套 logic.batch 与可重入 concurrencyKey 锁池、沙箱 local.exec 审批、离线纯 JS SVG 二维码，以及 5 项官方 React Flow UI（reactflow.dev/ui）Route A 原语（BaseNode*/NodeStatusIndicator/BaseHandle·LabeledHandle/ButtonEdge/ZoomSlider）与浮动 NodeToolbar（推荐） → **结论**：已于 Wave 16–18 完整落地并经隔离主目录真机 E2E 验证：12 项原子节点与 4 套 3 列无裁切官方模板、CloudWeGo Eino v0.9.23 + Gob 脱敏 SQLite 跨重启检查点（微调审批与 RerunFromNode 零上游重跑）、可重入 concurrencyKey 锁池、沙箱 local.exec 审批、离线纯 JS SVG 二维码，以及 5 项官方 React Flow UI 原语（BaseNode*、旋转边框 NodeStatusIndicator、LabeledHandle、跨行槽道 ButtonEdge、ZoomSlider）+ 浮动 NodeToolbar 与磨砂 BatchGroupNode
- **[已拍板 · Q10]** Wave 17 五步端到端主机巡检与上线流水线架构决策：零 YABS 快速 POSIX 系统与容器画像 + 4 模式 SSH 管理通道与本机网卡直连探活严格分离 + probe_json 按维度原子增量合并 + 隐私模式 xykt/IPQuality 单源降级容错 + CF-Server-Monitor Go 轻量探针（cfsm-agent）+ 纯单进程 sing-box 1.12+ 双协议部署（AnyTLS+REALITY 与 VLESS Vision，零 s-ui/3x-ui，移动端 mtu: 1400，零空直连 detour: direct）+ v1 本机网卡隔离轻量快测（推荐） → **结论**：已于 Wave 17 落地并经隔离主目录真机 E2E 验证：SQLite Migration v9 四模式 SSH（system/SOCKS5+TLS 1.2+ 代理/防环 3 跳跳板机/非 TUN 本机网卡直连）与独立本机网卡直连探活自证、零 YABS 增强 POSIX 画像（Podman/systemd·OpenRC/NAT/fd91:: DNS）、Store.MergeHostProbeDimensions 增量合并、隐私模式 xykt/IPQuality 单源降级容错、cfsm-agent 轻量探针（非求值 OpenRC、chmod 0600）、纯 sing-box 1.12+ 双协议栈（零 s-ui、零 detour: direct、移动 mtu: 1400、主用 vless-vision）、v1 本机网卡隔离快测与 4 套官方模板（tpl-01/tpl-04）一键移交
- **[已拍板 · Q11]** Wave 19 方向 A 透明自定义节点与四源脚本包架构决策：底层 12 项通用 Eino 原语与本地透明 ~/.routehelm/nodes/ 自定义节点注册表两层分离（6 套可编辑官方预设能力包取代黑盒业务步骤）；支持 4 类脚本来源（本地多文件目录包、本地大脚本 SHA-256 固定信任与 TOCTOU 复检、SSRF/代理安全远程脚本与 Git 仓库、内联短脚本）+ 嵌套 subflow（深度上限 4）；仅经 ENV+CLI 传参（0600 先鉴权写入，绝不篡改脚本原文）、PEM 安全有界实时流式日志（workflow:step_log）、声明式脱敏输出直连 VariablePicker、Copy-on-Insert 原位编辑与 Agent 节点沉淀（推荐） → **结论**：已于 Wave 19 落地并于 Wave 20/23 演进为 6 套官方透明预设包与 Copy-on-Insert 自包含步骤：12 项底层原语 + ~/.routehelm/nodes/*.json 注册表 + node.inlineDef 独立快照（优先于注册表回退）；PackLocalBundle（32MiB/2000文件、CRLF→LF、防符号链接越界、0600 先鉴权 .env 与 trap 清理）、local_file/remote_url/git_repo SHA-256 固定信任与 TOCTOU 闭环、subflow 4 层防环、PEM 安全 4KiB 实时日志、脱敏输出直连 VariablePicker、活剧本原位编辑（恢复官方默认/另存为常用）与 Agent 节点沉淀
- **[已拍板 · Q12]** Wave 20「节点与订阅」一级模块架构决策：零外部 Sub-Store 的纯 Go（gopkg.in/yaml.v3）三格式订阅解析与指纹差分同步、密钥分域加密存储与三表引用防删；外部源硬锁普通/下载安全档位且晋升严选须二次安全确认；可扩展 sing-box 1.12+/1.14+ 分级分流编译器与三重发布门禁（严选隔离、本机 sing-box check -c、100% 脱敏预览）；复用纳管公网主机 SFTP 原子写入与经确认只读托管目录初始化、源站 HTTP 200 OK + SHA-256 校验、令牌轮换清理旧路径与旧密钥、本地离线纯 JS SVG 二维码交付及第 6 套官方预设节点（推荐） → **结论**：已于 Wave 20 全量落地并经安全审查与双语亮暗真机 E2E 验证：SQLite v10 五表 + 纯 Go yaml.v3 三格式解析与差分同步、vault://sub/* 与 vault://node/* 跨作用域强隔离及三表防删扫描、外部源硬锁普通/下载且严选晋升须二次确认、sing-box 1.12+/1.14+ 分级编译器与三重门禁、纳管公网主机 SFTP 原子发布（hide *.tmp *.bak）+ HTTP 200 OK/SHA-256 校验 + 令牌轮换撤销（404）、离线纯 JS SVG 二维码与第 6 套预设 official.sub.sync_and_publish
- **[已拍板 · Q13]** Wave 21 双模探针中枢与全模块 Agent 操控架构决策：Cloudflare Worker+DO（WebSocket 休眠与内置 SQLite 聚合）优先，未配置 CF 时自动回退指定已纳管公网主机纯 Go --probe-hub（仅监听回环端口并经安全确认挂载受管 Caddy /probe/* 区块与 /s/* 零冲突共存）；域分离 HMAC-SHA256 单机派生上报令牌与桌面端只读令牌严格分权；桌面端单条加密 WebSocket 纯被动实时推送并 rAF 合帧驱动主机树呼吸态、三网纯 SVG 折线与自建节点健康联动；补齐订阅/探针/主机/工作流共 11 个新工具与 13 项能力开关（默认 11/13），写操作强制安全确认（推荐） → **结论**：已于 Wave 21 全量落地并经安全审查与隔离 HOME 实机 WebSocket 推送 E2E 验证：SQLite v11 遥测缓存、CF Worker+DO 与指定主机纯 Go --probe-hub（127.0.0.1 回环监听、systemd/OpenRC、锚定 Caddy /probe/* 与 /s/* 共存）双模自动切换、HMAC-SHA256 严格读写分权（越权 403）、单条加密 WS 被动推送驱动主机树微负载/三网纯 SVG 折线/超流量自动联动自建节点降级，以及 13 项能力开关（默认 11/13）与 11 个跨模块新工具全链路安全确认闭环
- **[已拍板 · Q14]** Wave 22 三大高频生产力方向与全量 Agent 操控拍板：① 纯 Go 复用现有 YAML 引擎实现 clash_mihomo（.yaml）编译器与 sing-box 共享节点池和 L0/L1/L2 分级策略（dialer-proxy 环路与跨表重名校验、CSV 注入防护、clash:// 直导与确定性四层分流命中测试器）；② SSH 持久化快捷指令库、双机分屏与默认关闭且断开即复位的安全广播输入，SFTP 拖拽上传、分块进度、受限八进制 chmod（拒止特殊位与根目录）、纯 JS 离线语法预览与保存前 JSON/YAML 拦截；③ 路由级懒加载与独立 UI 出口实现首屏 0 重型分包 + Wails 同步关闭钩子托盘常驻；④ 补齐 sub_route_test/terminal_snippet_manage/sftp_chmod 等工具与安全确认门控（推荐） → **结论**：已于 Wave 22 全量落地并经安全审查与双语亮暗实机 E2E 验证：纯 Go clash_mihomo（.yaml）编译与三重门禁/CSV 与 dialer-proxy 环路防护/clash:// 直导/四层 SimulateRoute 模拟器；SSH 快捷指令库、双机分屏与断开自动复位广播输入；SFTP 拖拽进度、受限 0?[0-7]{3} chmod、离线 Shiki 高亮与多行 JSON/YAML 保存前拦截；路由级 React.lazy + 空闲预取（首屏 0 重型分包）+ Wails RegisterHook(WindowClosing) 系统托盘常驻与动态双语菜单；以及 sub_route_test/terminal_snippet_manage/sftp_chmod 全量 Agent 工具闭环
- **[已拍板 · Q15]** Wave 23 流程工作台顶层信息架构重构（方案 A「所见即所得垂直活剧本」）拍板：① 收敛旧四件套（独立流程中心/步骤抽屉/画布/检查器与节点弹窗）为 240px 可折叠左栏 + 中央 100% 排版级垂直活剧本 + 单行历史回放 + 按需只读拓扑弹窗；② Copy-on-Insert 自包含步骤（inlineDef 快照优先 + section 分组）与统一 + 三意图插入菜单，卡内原位编辑/恢复官方默认/另存为常用；③ 原位零信任单步试跑（TestStep：只读直跑，写/本机/远端/含写子流程强制原位确认卡与规范摘要防篡改）；④ 双重懒加载隔离重型拓扑（流程主视图零加载 vendor-xyflow/vendor-elk）；⑤ Agent 新增 workflow_test_step 并升级 workflow_draft/workflow_save（推荐） → **结论**：已于 Wave 23 全量落地并经安全审查与双语亮暗实机 E2E 验收：移除旧四件套文件并交付 240px 可折叠左栏（我的流程含内联 Cron 开关/4 套官方模板/新建）、中央垂直活剧本（空白 AI 意图栏+3 张起步卡、浮动大纲导轨、统一 + 三意图菜单、条件双列与 >3 分支标签页、批处理策略与循环容器、2 层嵌套与一键提取子流程）、自包含步骤卡原位编辑与零信任 TestStep（递归只读/写子流程分类、规范摘要与 TOCTOU 校验、原位审批卡与实时日志/输出表）、双重懒加载按需只读拓扑弹窗（点击节点跳回活剧本且跨流程隔离）、GetOfficialCustomNodeDefault 与 Agent workflow_test_step 闭环
- **[已拍板 · Q16]** Wave 24 彻底推翻重构流程工作台为「透明运维剧本（Transparent Ops Playbook）」拍板：① 清除 6 大官方能力假占位脚本，全部直连原生探针与订阅生产引擎并保留用户手改或切换本地脚本的透明退让；② 主机成为流程与步骤一等公民（顶部绑定主机条、步骤显式覆盖或跟随、克隆默认绑定真实主机与具体端口域名）；③ 新增单步与批量执行计划预览 RPC，与单步试跑和全流程共享解析脱敏逻辑（所见即所跑）并严控本机文件读取；④ 极简两栏无噪音布局（220px 左栏+新建起点弹窗、零右侧大纲/常驻模板卡/重复加步按钮/重复主机框、3 区块透明卡片、5 类动作菜单、⋯ 按需拓扑）；⑤ Agent 升级真实主机校验并新增只读 workflow_preview_plan（推荐） → **结论**：已于 Wave 24 全量落地并经独立审查（修复 9 项安全与一致性问题）及双语亮暗实机 E2E 零缺陷验收：6 大官方能力与 4 套模板零假占位直连原生探针/订阅引擎，支持手改无缝退让与 TweakedInputsJSON 微调透传；落地 Node.HostID 与顶部主机条一等公民及克隆真实绑定；落地 PreviewStepPlan/PreviewWorkflowPlan 批量脱敏预览（16KiB 上限、二进制与敏感路径拦截、Agent 拒止本机文件探测）及 TestStep 真实脚本确认卡；前端重构为 220px 极简两栏、3 区块透明卡片、5 类添加菜单、44px 单行顶栏与 ⋯ 懒加载拓扑；Agent 落地真实主机校验与 workflow_preview_plan
- **[已拍板 · Q17]** Wave 25（D1–D7）流程工作台 v6.1 终极形态 + D8 Agent 审批减负体系拍板：① 彻底移除前端拓扑画布与默认展开代码墙，收敛为 208px 左栏 + 恒定 1 行静态/动态双模接入主机条 + 6 类执行环境分区白话步骤行，点开弹出专注「步骤详情弹窗」（按需展开脱敏命令），运行/试跑/记录收敛进独立「执行窗口弹窗」；② 落地版本内容指纹信任制 TrustDigest（涵盖步骤实质与绑定本地脚本实时 SHA-256，零明文密钥），未信任或篡改时一次变更总览核对，已信任版本手动/Agent/Cron 均 0 弹窗全自动运行；③ 多机单机隔离 + RetryFailedHosts + 失败回流 Agent 现场诊断 + 一等 AI 判断/汇总（stop_early）；④ Agent 唯一斜杠命令 /flow 提纯真实成功工具记录为草稿，隐式感知当前流程并自然语言联动 workflow_update/workflow_run；⑤ D8 词法只读 SSH 分类器、L0/L1/L2 三级风险、3 档自主模式、RAM 单机会话放行、L2 永不降级与同轮合并（推荐） → **结论**：已于 Wave 25 全量落地并经对抗级安全审查（修复 10 项高危绕过与一致性问题）及双语亮暗实机 E2E 验收：清理 16 份废弃前端画布文件（dist/ 0 个 xyflow/elk/画布文件，Route A 收敛为 34 项）；SQLite 升至 v12 持久化 TrustDigest/HostSelector/BatchFirstGuard；交付 v6.1 极简环境分区活剧本与 5 大独立弹窗、GenerateStepFromPrompt、DistillWorkflowFromSession、RetryFailedHosts、ai.step 提前结束与 workflow:updated 实时同步；D8 落地词法级只读 SSH 分类器（阻断 $VAR/通配符/参数走私/敏感路径）、sftp_read 敏感路径拦截、3 档自主模式（smart/auto_ops/strict）、严格 L1 单机 RAM 会话放行与同轮合并审批清单
- **[已拍板 · Q18]** Wave 26 主机自动标签体系（SQLite v13）、新机五步线性上线与步骤 ⑤ 探针就绪前置闭环拍板：① 双层标签强隔离（手动标签 100% 不自动覆写，独立自动标签沉淀 6 维 net_env/ip_type/ip_risk/unlock/speed/probe，幂等覆写、失效摘除、静音永不复活且非法维度返回 400）；② 侧栏限 3+N 合并展示与动态频次筛选条、概览/编辑静音与来源提示、HostSelector 融合手动∪生效自动∪角色匹配；③ tpl-01 重排为线性 5 步（①验机→②IP→③sing-box→④快测→⑤装探针→交付）并支持步骤 ②/④ 后一键止损；④ 步骤 ⑤ 服务端+目标机前置亮灯、废除静默假通过、显式三选一降级（配置中枢/确认初始化合格公网兜底并排除 NAT 与离线/显式跳过打标待装探针）及真实新心跳验收（探针在线 vs 探针待上报+双语排障）；⑤ Agent 同步自动标签/静音与前置检查（推荐） → **结论**：已于 Wave 26 全量落地并经独立审查（修复离线/CGNAT 兜底护栏、前置检查 DTO 对齐、HostSelector 角色一致、非法维度 400 校验、并发更新自动标签隔离与过期心跳防闪烁等 7 项问题）及双语亮暗实机 E2E（含真实 --probe-hub 新心跳闭环与 en-US 零中文修复）验收：SQLite 升至 v13、新增 HostService.SetHostMutedAutoTags（13 服务/188 方法/36 事件）、4 文件 i18n 2,028 键、Vitest 33 套件 211 单测、Go 17/17 + E2E -race、12/12 视觉审计与 dist/ 零画布产物全绿
- **[已拍板 · Q19]** Wave 27 第一性原理全栈极限优化与资源节省拍板：① SQLite WAL v14（常规同步、内存临时区、16 MiB 缓存、64 MiB 预写日志上限、关闭前统计优化、6 复合索引与启动+24h 留存清理且保护活跃/待确认记录）；② LLM 令牌经济与前缀缓存（按能力裁剪提示与工具描述降 52.2%、Anthropic 临时缓存控制与锚定上下文、12 KB 有界工具输出与历史老化衰减、真实令牌/缓存命中遥测）；③ 后端热路径零浪费（探针 1 点增量缩 580 倍/稳态 0 库写/30s 批量缓存、零分配脱敏快路径、SSH 单飞复用+SFTP 复用、SSRF 长连接池、并发探活、预览与指纹缓存）；④ 前端与二进制瘦身（压缩 dist 3.57 MB、冷启 3 资源 1,047 KiB 降 64%、抽屉/弹窗/独立预览/en-US 懒加载与零闪烁预水合、7 语言异步 Shiki 降 75.1%、零 parse5 安全 Markdown 降 38.5%、外部状态库+隐藏休眠、词条精简至 1,485 键、裁剪二进制 33.43 MB 降 25.9%）（推荐） → **结论**：已于 Wave 27 全量落地并经独立审查（修复 8 项安全与并发问题：自包含节点信任绕过封堵、日志预脱敏标记防绕过、留存清理保护待确认运行、SSH 池引用计数防并发关闭、乱序折线与同步 TTL 修复、Anthropic 空白块防护、隐藏队列封顶与零 parse5 折叠容错）及双语亮暗实机 E2E（修复压缩构建、rh-locale 零中文闪烁与英文占位符）验收：SQLite v14、裁剪二进制 33.43 MB（-25.9%）、冷启 1,047 KiB（-64.0%）、dist 3.57 MB（0 禁包）、1,485 键四文件对齐、Vitest 34 套件 223 单测、Go 17/17 + E2E -race 与 12/12 视觉审计全绿
- **[已拍板 · Q20]** Wave 28 智能助手分叉二次确认、中途断流根治与运行中排队/立即发送交互拍板：① 「从此分叉」接入 Route A 确认弹窗（展示目标消息摘要、保留/截断条数与不修改原会话说明）；② 根治中途截断与断流（工具与续跑轮次上限由 6 提至 20 并追加无工具总结兜底，Anthropic 最大输出 16384 配预流 400 自动降级 8192→4096，透传 length/max_tool_rounds 截断态并支持一键继续生成，请求头/流空闲超时升至 120s、续跑升至 5 分钟，SSE 缓冲扩至 512 槽位配终态保护与重连同步，前端严格按 runId 隔离并支持 ActiveRunID 重挂）；③ 参考 AGY 运行中交互（输入框常开可编辑、空输入旋转停止环、回车默认加入单会话 FIFO 队列并支持编辑/删除/清空/发下一条且仅在干净 finish 时自动续发、Ctrl/Cmd+Enter 或按钮原子 interrupt:true 立即中断并保留前半截转向发送）（推荐） → **结论**：已于 Wave 28 全量落地并经独立审查（修复 SSE 事件锁粒度与并发槽位窃取、续跑令牌累计与取消事件对齐、Anthropic 空流静默断包防护、前端 interrupt 竞态吸收与同步队列防双击、分叉弹窗会话绑定等 4 项问题）及双语亮暗 376px 实机 E2E 零缺陷验收：分叉二次确认防误触且原会话无损；20 轮工具循环/16384 降级/120s 与 5m 超时/512 槽位终态保护/截断一键继续生成闭环稳定；运行中旋转停止、FIFO 排队自动续发与原子中断立即发送流畅零溢出；4 文件 i18n 1,508 键、Vitest 34 套件 228 单测、Go 17/17 + E2E -race、裁剪二进制 33.49 MB 与 12/12 视觉审计全绿
- **[已拍板 · Q21]** Wave 29 Flow v2 第一性原理重构拍板：① 废除远程黑盒内置与 Eject，远端步骤均为真实目录（<DataDir>/flows/<slug>/：flow.yaml+scripts/**+files/**），仅本机动作走 kind: app；② <DataDir>/<CacheDir> 分离（CLI/Env 隔离 bootstrap.json、首次只读 WAL 迁移与官方模板自动实体化、NSIS 保留 data/、更新器含 flows.tar.gz）；③ 卸载旧图框架改为纯 Go 线性引擎（SQLite v15、codeDigest、.rhflow.zip、$RH_SECRETS_FILE、ScrubSourceCode/ScrubJSON、sing-box 1.14.3 AnyTLS+REALITY/NAT/Podman 与真实上游 cf-probe/CFSM）；④ 5 项正交流程工具 + 统一 PolicyEngine；⑤ 极简 2 栏 + 740px 居中弹窗与行级 Diff（推荐） → **结论**：已于 Wave 29 全量落地并通过对抗安全/隐私审计与真机 5 步端到端验收：卸载旧图框架并清理 22 份旧流程前端；740px 居中弹窗与 AI 抽屉无挤压共存；BootstrapPath 隔离与只读旧库 WAL 迁移；ScrubSourceCode 与 ScrubJSON 防源码误损与 JSON 破坏；SFTP 自动建父目录、sing-box 1.14.3 AnyTLS+REALITY/NAT/Podman 与真实上游 cf-probe v1.1.4/CFSM 闭环；SQLite v15、13 服务/179 方法/30 事件、1,342 键、Go 16/16+E2E -race、Vitest 26/177、dist 3.26 MiB、裁剪二进制 26.79 MiB（-40.6%）与 12/12 视觉全绿
- **[已拍板 · Q22]** 独立「本机代理」SFW 风格客户端面板原型（S_PROXY_CLIENT：概述/组/连接/日志/工具/设置）与默认参数（127.0.0.1:7897、防强杀断网守护、托盘联动）是否对齐确认并开始编码？ → **结论**：已拍板：1) CGO_ENABLED=0零GPLv3(~33.5MB)托管sing-box CLI Sidecar，五级查找(ROUTEHELM_SINGBOX_BIN/customBinPath/<DataDir>/workspace/bin/<exeDir>/bin/PATH)，SHA-256下载/镜像/取消/导入，复用至隔离测速与check -c；2) 独立一级NavRail「本机代理」(S_PROXY_CLIENT, default.html)六视图(概述/组/连接/规则/日志/工具)，设置归口「设置->本机代理与内核」(localProxy)；3) Mixed 127.0.0.1:7897、回环随机Clash API+Bearer由Go代理、双源(SubscriptionProfile+.json/.jsonc)、去tun(二期置灰)/零detour:direct/防自环(VPS SSH+探针域+私网)、三层防断网(Job Object/--sysproxy-guard/RecoverStaleSystemProxy)。
