# 交付面向实际使用的 RouteHelm v1 跨平台桌面 VPS 运维工作台与 n8n 风格可视化流程编排器

> 形态：`desktop`（Go 1.27.4 + Wails v3.1.0 + SQLite；React 19 + TS + Vite + Tailwind v4 + Coss UI + xterm.js + .spec/tokens.css（Light 航舵晨光 + Dark obsidian-charcoal-v2，zh-CN/en-US，1280x800 零溢出）） ｜ 本波必做进度：`23/23` 已落地 ｜ 状态真源：`.spec/state.db`

## 总纲 · 技术底座与不做边界

- **核心目标**：交付面向实际使用的 RouteHelm v1 跨平台桌面 VPS 运维工作台与 n8n 风格可视化流程编排器
- **技术底座与约束**：Go 1.27.4 + Wails v3.1.0 + SQLite；React 19 + TS + Vite + Tailwind v4 + Coss UI + xterm.js + .spec/tokens.css（Light 航舵晨光 + Dark obsidian-charcoal-v2，zh-CN/en-US，1280x800 零溢出）
- **明确不做边界（Non-Goals）**：
  - 不做外部 Agent CLI 网关（Codex/AGY/Claude Code）
  - 不做独立代理链路拓扑与多端订阅分发
  - 不用假数据或桩实现替代真实协议客户端

## 界面 · 界面空间契约（S1–S10）

### S1 全局桌面外壳、导航导轨与命令面板 `[S_SHELL]`
- **界面职责**：承载 30px 可拖拽标题栏、52px↔172px 收缩导轨、⌘K 命令面板与底部可折叠全局实时日志条
- **空间布局**：30px 顶栏 + 52px/172px 左导轨 + 自适应主区 + 32px/186px 底部实时日志条
- **参考原型**：`.spec/prototypes/shell/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：4.1、4.2

### S2 全局可折叠 Agent 抽屉与会话历史 `[S_AGENT_DRAWER]`
- **界面职责**：承载 376px ⌘J 全局 Agent 对话流、只读工具轨迹、内联 HITL 审批卡、选模浮层与 4 类会话历史
- **空间布局**：40px 单行顶栏 + 自适应对话/历史流 + 三层复合输入区
- **参考原型**：`.spec/prototypes/agent-drawer/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：1.2、1.3、1.4

### S3 VPS 资产树与单机四页签运维工作台 `[S_HOST_WORKSPACE]`
- **界面职责**：承载 232px VPS 树与概览画像、保活 SSH 终端、SFTP 文件管理、单机流程日志四页签
- **空间布局**：232px 左资产树 + 居中四页签单机工作区 + 可选 376px 右侧 Agent 抽屉
- **参考原型**：`.spec/prototypes/host-workspace/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：6.1、6.2、6.3、6.4

### S4 新增 VPS 浮层（邮件智能提取/手动录入） `[S_HOST_ADD_MODAL]`
- **界面职责**：支持商家开通邮件智能解析或手动表单录入，凭据明文即刻脱敏写入 Vault
- **空间布局**：664x461 居中模态对话框 + 智能提取/手动录入双页签
- **参考原型**：`.spec/prototypes/host-add-modal/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：5.1、6.1

### S5 n8n 可视化编排画布、积木抽屉与检查器 `[S_WORKFLOW_CANVAS]`
- **界面职责**：支持三段式节点画布编排、Agent 热预览草稿、+ 添加积木抽屉与多机运行回放检查
- **空间布局**：44px 顶栏 + 可选 236px 积木抽屉 + n8n 节点画布 + 334px/356px 右侧检查器
- **参考原型**：`.spec/prototypes/workflow-canvas/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：8.2、8.3、8.4

### S6 我的流程、Cron 调度与 5 套官方模板中心 `[S_WORKFLOW_HUB]`
- **界面职责**：集中展示用户本地流程、Cron 定时任务、5 套官方流程模板及 6 大类积木总览
- **空间布局**：44px 顶栏 + 我的流程卡片网格 + 5 套官方模板卡片 + 积木能力总览条
- **参考原型**：`.spec/prototypes/workflow-hub/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：8.1、8.2

### S7 设置 · 外观与主题（表单/热预览/对比度） `[S_SETTINGS_APPEARANCE]`
- **界面职责**：配置浅色航舵晨光与暗色 obsidian-charcoal-v2 主题、密度圆角、切片导入导出与对比度审计
- **空间布局**：204px 设置子导航 + 热预览横幅 + 外观控件与终端实时预览
- **参考原型**：`.spec/prototypes/settings-appearance/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：3.1、3.2

### S8 设置 · 模型路由与 Agent 能力开关 `[S_SETTINGS_AGENT]`
- **界面职责**：管理本地 Magpie 探测、models.dev 同步与故障降级路由，及 8 项手动能力开关
- **空间布局**：204px 设置子导航 + 模型提供商路由表 + 8 项显式能力开关网格
- **参考原型**：`.spec/prototypes/settings-agent/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：1.1、1.2

### S9 设置 · 凭据保险箱与 settings.json 源码 `[S_SETTINGS_VAULT]`
- **界面职责**：管理 Vault AES-256 句柄台账并实时双向编辑带 HITL 保护标注的 settings.json
- **空间布局**：204px 设置子导航 + 左右分栏（Vault 台账表 | settings.json 校验编辑器）
- **参考原型**：`.spec/prototypes/settings-vault/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：5.1、3.1

### S10 设置 · 通用、多语言与软件自动更新 `[S_SETTINGS_GENERAL]`
- **界面职责**：管理 ui.locale/外部语言包/退款工单语言，及 notify-only 策略与防误杀重启保护更新器
- **空间布局**：204px 设置子导航 + i18n 三语言策略卡 + 软件自动更新与重启保护卡
- **参考原型**：`.spec/prototypes/settings-general/`
- **Figma 稿件**：https://www.figma.com/design/Emiu6US9OLUr1oeDoVMa2n
- **承载需求**：2.1、7.1、7.2

## 功能模块与详细规格

### 1. 通用 Agent 底座与能力总线 `[M_AGENT]`

Magpie 自动探测、models.dev 同步与故障转移、4 类会话管理、8 项能力开关及 376px 抽屉与 HITL 审批卡

#### 1.1 8 项显式可插拔能力开关与分级风险总线
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1 ｜ 验收命令：`go test ./internal/agent/... ./internal/config/... ./internal/app/...` ｜ ID：`F_AGENT_CAPABILITIES`

提供 8 项显式能力开关面板（默认开启 7 项、SFTP 按需开启）并执行统一能力总线风险门控。

- **设计思路**：能力总线按只读、低风险、中风险热预览与高风险 HITL 分级裁决，能力开关本身仅允许人工修改。
- **验收规则**：
  1. 关闭任意能力后，Agent 工具注册表即时剔除对应工具并拒绝调用
  2. Agent 试图修改能力开关时被 HITL 拦截

#### 1.2 本地 Magpie 自动探测、models.dev 同步与主备降级路由
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1、5.1 ｜ 验收命令：`go test ./internal/agent/... ./internal/testfixtures/agenthttp/... ./internal/config/... ./internal/app/...` ｜ ID：`F_AGENT_PROVIDERS`

启动优先探测本地 Magpie，接入 models.dev 目录同步与自定义兼容端点并支持故障转移。

- **设计思路**：内置离线目录缓存并支持 1 键在线同步，API Key 严格经 Vault 句柄引用，分场景绑定主对话与低成本巡检模型。
- **验收规则**：
  1. 基于本地模拟 HTTP 端点验证 Magpie 探测、models.dev 同步与主备故障自动降级
  2. 新增或修改远程 Provider 端点触发 HITL 确认

#### 1.3 四类自动来源会话管理与上下文分叉压缩
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.2 ｜ 验收命令：`go test ./internal/agent/... ./internal/store/... ./internal/app/...` ｜ ID：`F_AGENT_SESSIONS`

按手动对话、定时日志报告、异常自动诊断、多机批量操作自动归类会话，支持检索、置顶、重命名、归档、导出与分叉。

- **设计思路**：后台 Cron 报告独立写入定时报告分类避免污染手动会话，每条会话保留关联主机与流程节点回跳锚点。
- **验收规则**：
  1. 支持全文检索、Markdown/JSON 导出、任意消息分叉与上下文压缩
  2. 四类自动来源会话隔离存储且可从历史记录回跳原上下文

#### 1.4 376px 现代 Agent 抽屉、只读轨迹与单/多机 HITL 审批卡
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.1、1.3、4.1 ｜ 验收命令：`go test ./internal/agent/... ./internal/testfixtures/agenthttp/... ./internal/app/... && npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_AGENT_DRAWER_HITL`

实现 40px 单行顶栏抽屉、@ 上下文胶囊、可折叠只读轨迹、3px 色条 HITL Diff/进度矩阵卡与三层输入区。

- **设计思路**：流式消息协议采用可扩展分片抽象（文本、推理、工具调用、工具结果、审批请求与结构化数据分片），在 Go 侧保留零信任执行与 Vault 解密边界。
- **验收规则**：
  1. 基于本地模拟 LLM 端点验证流式输出、轨迹折叠及拒绝/批准 HITL 闭环
  2. 多机审批通过后实时渲染各主机状态与单台重试操作

#### 1.5 Vercel ui-sdk 权限受控前端 UI 操控桥接（后续规划）
> 状态：后续波次 ｜ 波次计划：`later` ｜ 前置依赖：1.4 ｜ 验收命令：`npm --prefix frontend run typecheck && npm --prefix frontend test` ｜ ID：`F_AGENT_VERCEL_SDK`

在 v1 结构化分片与 UI 基础封装层之上，后续局部渐进混用 Vercel ui-sdk（@ui-sdk/react + @ui-sdk/core + createAgent/allow + WebMCP）实现权限受控的 UI 操控与测试桥接。

- **设计思路**：v1 严格采用路线 A（保持 Coss UI @base-ui/react 不动，业务页面禁止直接导入其内部细节，统一通过 UI 基础封装层并补充语义化 aria-label），零信任 Vault 解密与远端执行控制权始终留在 Go 侧。后续在高价值局部场景渐进接入：
  (a) **填表不代提的 HITL 协同**：商家邮件解析自动填写入库弹窗、流程节点检查器参数代填，通过 allow 白名单仅放行 setValue，严禁自动触发提交按钮；
  (b) **实时 UI 上下文感知**：Agent 经只读 snapshot() 读取当前筛选条件与未保存草稿，严格排除密码输入框与 vault:// 凭据区；
  (c) **低风险外观/终端热预览调参**：仅将 appearance.* 与 terminal.* 控件放行给 createAgent({ allow }) 实时预览，高风险安全开关在 allow 层硬拒绝；
  (d) **复杂桌面交互原语增强**：VPS/SFTP 树（Tree + createTypeahead + createSelection）、⌘K 命令面板（Command + createRovingFocus）、多机顺序与节点参数拖拽重排（createReorder）；
  (e) **语义化 UI 回归测试**：基于 WebMCP registerTools 替代脆弱 DOM 选择器做稳定交互断言。
- **验收规则**：
  1. createAgent / allow / snapshot() 严格遵守能力开关与零信任边界，高风险开关与凭据区在白名单层硬拒绝
  2. 局部混用 @ui-sdk/react 与原语增强时共用 .spec/tokens.css 语义变量并通过多视口检查

#### 1.6 Agent 交互体验全面打磨与能力就地弹窗
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.1、1.4、1.2、1.3 ｜ 验收命令：`go test -race -count=1 ./internal/agent/... ./internal/app/... && npm --prefix frontend test` ｜ ID：`F_AGENT_UX_REFINEMENT`

全面对齐日常现代 AI Agent 交互直觉：能力开关改为就地弹窗、支持 Markdown 渲染、IME 保护、@ 实时补全、分组模型选择与 HITL 执行后自动续跑总结。

- **设计思路**：点击底部「能力 X/8」就地打开 AgentCapabilitiesModal 弹窗（不跳转设置页、保留高风险 HITL 确认保护，附次要设置外链）；助手消息接入安全 Markdown + 可复制代码块并移除 break-all；补齐 TTFT 思考态与自动滚底；修复 IME isComposing 回车误发、双加号与多行自增高；模型选择器按「可用 / 待配置」清晰分组且离线不假选 magpie-default；支持输入 @ 弹补全菜单及自动挂载当前聚焦主机胶囊；后端 ApproveHITL 执行完毕后自动续跑一轮 LLM 总结；精简历史视图单顶栏与卡片内安全导出/删除及空态快捷指令。
- **验收规则**：
  1. 点击「能力 X/8」弹出就地能力管理窗口且主工作区路由不发生跳转，高风险开关仍走 HITL 确认
  2. Markdown/代码块正确渲染、中文 IME 回车不误发、输入 @ 弹候选、审批执行后 Agent 自动输出后续总结

### 2. 国际化与多语言引擎 `[M_I18N]`

内置 zh-CN/en-US 与 ~/.routehelm/locales/*.json 回退、三语言策略键及等宽纯 ASCII 约束

#### 2.1 多语言引擎、外部语言包回退与等宽纯 ASCII 约束
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：无 ｜ 验收命令：`go test ./internal/i18n/... && npm --prefix frontend run typecheck && npm --prefix frontend test` ｜ ID：`F_I18N_ENGINE`

内置 zh-CN 与 en-US，支持加载 ~/.routehelm/locales/*.json 外部语言包并安全回退至 en-US。

- **设计思路**：分离界面语言 ui.locale、Agent 回复策略 agent.replyLanguage 与退款取证语言 export.refundTicketLocale；所有终端、Diff、协议标识与 JSON 区保持纯 ASCII。
- **验收规则**：
  1. 外部语言包缺失字段时自动回退至 en-US 且不报错
  2. 中文界面下可一键导出英文版退款取证文本，等宽字体区域 CJK 字符数为 0

### 3. 统一声明式配置与主题引擎 `[M_SETTINGS]`

~/.routehelm/settings.json Schema 校验、表单↔JSON 同步、主题切片导出及分级 Patch 审批

#### 3.1 统一声明式 settings.json Schema 校验与分级 Patch 拦截
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：2.1、5.1 ｜ 验收命令：`go test ./internal/config/... && npm --prefix frontend run typecheck && npm --prefix frontend test` ｜ ID：`F_SETTINGS_SCHEMA`

以 ~/.routehelm/settings.json 为单一真源，实现表单与 JSON 源码双向同步及低/高风险键分级治理。

- **设计思路**：低风险外观/终端/语言键支持即时热预览与一键撤销；高风险安全键（能力开关、自主级别、端点、自动备份、更新通道/策略）强制阻断静默写入并弹出 HITL Diff 审批卡。
- **验收规则**：
  1. 非法 JSON 或 Schema 违规输入在落盘前被拒绝并给出结构化错误
  2. 未经人工批准时，高风险 Patch 严禁写入磁盘配置

#### 3.2 语义主题预设、主题切片导入导出与 WCAG 对比度审计
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：3.1 ｜ 验收命令：`go test ./internal/config/... && npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_SETTINGS_THEME_SLICE`

基于 .spec/tokens.css 管理航舵晨光与 obsidian-charcoal-v2 主题预设，支持安全的主题切片导入导出。

- **设计思路**：导出主题切片时严格剥离凭据句柄、模型端点、个人路径、ui.locale 与 updater.* 字段；内置 WCAG 2.1 AA 对比度计算器实时校验前景色与背景色。
- **验收规则**：
  1. 导出的主题 JSON 不包含任何凭据、端点、ui.locale 或 updater.* 键
  2. 浅色与暗色预设在标准正文与状态徽章上均满足 >= 4.5:1 对比度

### 4. 桌面导航骨架与全局外壳 `[M_SHELL]`

30px 极简标题栏、52px↔172px 收缩导轨、⌘K 命令面板、底部实时日志条与双主题切换

#### 4.1 30px 无框可拖拽标题栏与 52px↔172px 收缩导轨
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：无 ｜ 验收命令：`go test ./cmd/... ./internal/app/... && npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_SHELL_FRAME`

实现 30px 极简标题栏、52px 纯图标导轨与 172px 展开导轨，内置双主题切换、高密度响应式骨架与统一 UI 封装层。

- **设计思路**：52px 收起态严格使用纯图标配悬浮提示，杜绝多语言文字截断；172px 展开态显示搜索入口与活跃后台会话；低于 1024px 自动折叠/堆叠侧栏。所有 v1 业务页面必须严格通过仓库内 `src/components/ui/` 薄封装层调用 Coss UI（`@base-ui/react`）基础控件，严禁在业务页面中零散直接依赖 `@base-ui/react` 内部细节，并为交互控件提供清晰的 `aria-label` 与语义化属性，以便后续平滑接入 Vercel `ui-sdk`。
- **验收规则**：
  1. 切换 Light（航舵晨光）与 Dark（obsidian-charcoal-v2）后全部语义变量即时生效，业务页面无直接导入 `@base-ui/react` 内部细节且交互控件具备完整 `aria-label` 与语义标签
  2. 在 1280x800、720x800 与 390x844 视口下无横向溢出或控件重叠

#### 4.2 ⌘K 命令面板与底部可折叠全局实时日志条
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1 ｜ 验收命令：`go test ./cmd/... ./internal/app/... && npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_SHELL_PALETTE_LOG`

提供全局 ⌘K 命令跳转面板与跨页面持久化底部实时日志抽屉（32px↔186px）。

- **设计思路**：日志流经全局脱敏中间件过滤 vault:// 凭据后广播，支持按全部/流程/定时推送/Agent审计/告警分类筛选并一键送往 Agent 诊断。
- **验收规则**：
  1. 按 Ctrl/Cmd+K 可检索主机、模板与设置项并直达目标视图
  2. 底部日志条展开态高度 186px，脱敏占位标记不含任何明文密钥或非 ASCII 错位字符

#### 4.3 自动化多屏视觉巡检脚本与回归流水线
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1 ｜ 验收命令：`node scripts/visual-audit.mjs --verify` ｜ ID：`F_VISUAL_AUDIT_PIPELINE`

提供仓库内可复用的自动化视觉巡检脚本，启动隔离态桌面后端并抓取浅/暗双主题核心界面截图与 DOM 几何指标。

- **设计思路**：复用本地 Playwright Chromium 与隔离临时 ROUTEHELM_HOME，自动灌入真实感多主机、Agent 对话与工作流画布夹具，输出全套截图与 100vh 锁栏/溢出/重叠/截断 JSON 报告，支持 UI/UX 巡检 Agent 多轮闭环对比 Figma v2。
- **验收规则**：
  1. 运行脚本零人工干预自动启动并优雅关闭隔离服务，不触碰用户 data/ 目录
  2. 输出全套浅/暗关键屏截图及零溢出、零元素碰撞、底部日志条可见的结构化验收报告

#### 4.4 90+ 高保真桌面 UI 精修与 n8n 曲线画布升级
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、8.3 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run lint && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_UI_POLISH_V2`

对齐 Figma v2 视觉精细度，修复桌面 100vh 锁栏、Windows 中文排版、控件挤压、过度边框噪音与工作流 SVG 曲线连线画布。

- **设计思路**：桌面端（>1024px）锁定 100vh 分栏独立滚动使顶栏/底部日志条与 Agent 输入框常驻可见；优化 Windows CJK 字体回退与字重层级（正文 400、去粗重感）；收敛硬边框改用轻盈表面层次与柔和无框胶囊；修复 AppearanceTab 三下拉框碰撞与 HostOverviewTab 解锁矩阵间距，丰富 VPS 树分组与角色/延迟副标题；为 WorkflowCanvas 增加 SVG 贝塞尔连线、分支标签与底部悬浮工具条，且严格遵守路线 A UI 薄封装边界。
- **验收规则**：
  1. 1280x800 桌面视口下浅/暗双主题均锁定 100vh、底部日志条与 Agent 输入卡完整可见且零控件挤压重叠
  2. WorkflowCanvas 渲染带分支语义标签的 SVG 曲线连线与底部悬浮工具条，视觉巡检独立评分 >= 90/100

### 5. 凭据保险箱与全链路脱敏 `[M_VAULT]`

DPAPI/Argon2id + AES-256-GCM 隔离凭据、vault:// 句柄、引用追踪与全链路脱敏（兼容只读导入 data/）

#### 5.1 DPAPI/Argon2id + AES-256-GCM 凭据保险箱与全链路脱敏
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：无 ｜ 验收命令：`go test ./internal/vault/... ./internal/store/...` ｜ ID：`F_VAULT_STORE`

加密隔离 SSH 密码、私钥与模型 API Key，向外仅暴露 vault:// 句柄并支持引用追踪、轮换与非破坏兼容导入。

- **设计思路**：Windows 使用 DPAPI 保护主密钥、跨平台回退 Argon2id，配合 AES-256-GCM 落库；所有日志与事件载荷经统一 ScrubText 脱敏器过滤；只读兼容转换工作区历史数据中的坏 UTF-8 提示。
- **验收规则**：
  1. 写入与轮换凭据后，配置与日志中仅出现 vault:// 句柄且零明文泄露
  2. 被主机或模型引用的凭据禁止直接删除，孤立清理前校验零引用

### 6. VPS 资产与全能运维工作台 `[M_WORKBENCH]`

232px VPS 树（搜索/分组/邮件导入/多选）与 4 页签单机工作区（切机不断连 PTY + SFTP）

#### 6.1 232px 可收缩 VPS 树、商家邮件提取与多选批量栏
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、5.1 ｜ 验收命令：`go test ./internal/store/... ./internal/app/... && npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_HOST_TREE_IMPORT`

提供支持搜索、标签筛选、延迟与活跃终端标识的 VPS 资产树，以及粘贴商家开通邮件智能解析入库浮层。

- **设计思路**：解析邮件后即刻将密码脱敏存入 Vault 并抹除明文，保存新主机后自动触发零写入初检；勾选多台主机时展示底部批量执行与 Agent 协作栏。
- **验收规则**：
  1. 商家邮件提取后生成的资产仅绑定 vault:// 句柄
  2. 多选 >= 1 台主机时可一键发起批量流程或带上下文唤醒 Agent

#### 6.2 单机概览画像、AI/流媒体解锁矩阵与零写入退款取证
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test ./internal/probe/... ./internal/store/... ./internal/app/...` ｜ ID：`F_HOST_OVERVIEW`

展示 HostFacts 硬件内核画像、IP 欺诈分、实时探针配额、解锁矩阵与一键双语退款证据。

- **设计思路**：只读探测结果按主机持久化缓存，退款取证生成零磁盘写入证明并遵循 export.refundTicketLocale。
- **验收规则**：
  1. 在线探测与历史画像可准确区分零写入与已写入状态
  2. 中文界面下可按需复制英文退款工单证据

#### 6.3 真实 SSH PTY 交互终端、切机后台保活与划选送诊
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test ./internal/ssh/... ./internal/testfixtures/sshserver/... ./internal/app/...` ｜ ID：`F_HOST_SSH_PTY`

基于真实 SSH 客户端与 xterm.js 提供交互式 PTY 终端，切换左侧主机时后台会话不断连。

- **设计思路**：后端按主机维护独立连接池与环形缓冲，切回原主机自动恢复终端视口，支持快捷命令片段与划选报错行直接附加给 Agent。
- **验收规则**：
  1. 对接本地测试 SSH 服务端验证切换主机后后台会话保持存活
  2. 划选终端报错行可一键附带主机上下文发送至 Agent 抽屉

#### 6.4 真实 SFTP 文件管理、在线编辑 .bak 备份与单机流程日志
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test ./internal/ssh/... ./internal/store/... ./internal/testfixtures/sshserver/...` ｜ ID：`F_HOST_SFTP_LOGS`

提供远端目录浏览、上传下载、在线文本编辑（保存前自动 .bak 备份）及单机流程日志页签。

- **设计思路**：所有远端文件读写均使用真实 SFTP 会话，写入配置文件前提供备份确认并支持一键挂载路径给 Agent。
- **验收规则**：
  1. 对接本地测试 SFTP 服务端完成浏览、上传、下载与 .bak 备份写入验证
  2. 单机流程与日志页签按主机过滤历史运行与熔断报告

### 7. 软件自动更新与防误杀保护 `[M_UPDATER]`

定时清单检查（默认 notify-only）、代理/镜像断点续传、SHA-256 + Ed25519 验签、快照回滚与防误杀重启保护

#### 7.1 定时更新清单检查、notify-only 策略与双通道管理
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：2.1、3.1 ｜ 验收命令：`go test ./internal/updater/... ./internal/testfixtures/releaseserver/... ./internal/config/... ./internal/app/... && npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_UPDATER_POLICY`

按 updater.checkInterval 定时拉取版本清单，默认严格 notify-only 不静默下载，支持 stable/beta 与跳过版本。

- **设计思路**：发现新版本仅在设置齿轮展示静默微点提示，仅当用户显式开启 auto-download（受 HITL 保护）时才后台预下载。
- **验收规则**：
  1. 默认 notify-only 策略下检测到新版本不发起安装包下载请求
  2. 支持跳过版本与退出软件时安装策略持久化

#### 7.2 代理镜像下载、SHA-256 + Ed25519 验签与防误杀重启保护
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、7.1 ｜ 验收命令：`go test ./internal/updater/... ./internal/testfixtures/releaseserver/... ./internal/app/... ./cmd/... && wails3 task build` ｜ ID：`F_UPDATER_VERIFY_GUARD`

支持系统代理与自定义镜像源断点续传、强制 SHA-256 与 Ed25519 验签拒载、升级前快照及活跃会话防误杀重启保护。

- **设计思路**：篡改哈希或签名立即丢弃安装包并记录告警；重启前巡检活跃 SSH、SFTP、运行中流程与挂起 HITL，默认等待任务完成。
- **验收规则**：
  1. 本地模拟发布服务端篡改哈希或签名时强制拒载并保留原版本
  2. 存在活跃 SSH/SFTP/流程/挂起 HITL 时拦截立即重启并提供安全选项

### 8. n8n 可视化流程画布与模板中心 `[M_WORKFLOW]`

三段式节点画布、编排/回放检查器、6 大类 27 项积木（5 项子变体合并）、5 套官方模板、Cron 与多机调度

#### 8.1 流程中心、Cron 定时调度与 5 套官方模板
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.1 ｜ 验收命令：`go test ./internal/workflow/... ./internal/app/... ./internal/store/... ./internal/testfixtures/sshserver/... ./internal/testfixtures/agenthttp/...` ｜ ID：`F_WF_HUB_CRON`

管理本地 JSON 持久化流程、Cron 定时触发器与 5 套可克隆定制的官方运维模板，并集成内置运维技能规范。

- **设计思路**：支持模板克隆派生、禁用/启用 Cron 调度及从流程中心一键唤醒 Agent 生成流程草稿。
- **验收规则**：
  1. 5 套官方模板可完整克隆编辑且持久化至本地存储
  2. Cron 定时巡检在无异常时经规则预过滤 0 Token 静默结束

#### 8.2 6 大类 27 项原子积木库（含 5 项子变体合并展示）
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：6.4、6.3、8.3 ｜ 验收命令：`go test ./internal/workflow/... ./internal/app/... ./internal/store/... ./internal/testfixtures/sshserver/... ./internal/testfixtures/agenthttp/...` ｜ ID：`F_WF_BLOCKS_27`

在 6 大类 22 核心步骤抽屉中通过 5 项子变体合并完整实现 PRD 全部 27 项真实运维与协议原子积木。

- **设计思路**：覆盖触发器、目标调度、只读体检、逻辑熔断、SSH/SFTP/初始化/探针/协议栈写动作及 AI 节点，全部对接真实协议执行器而非桩数据。
- **验收规则**：
  1. 全部 27 项积木均可通过单测与本地测试 SSH/SFTP 服务端集成验收
  2. 只读体检类积木执行后对目标主机磁盘零写入

#### 8.3 n8n 可视化画布、Agent 热预览横幅与双态检查器
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：4.1、8.1 ｜ 验收命令：`npm --prefix frontend run lint:ui-boundary && npm --prefix frontend run typecheck && npm --prefix frontend test && npm --prefix frontend run build && spec ui-check --entry frontend/dist` ｜ ID：`F_WF_CANVAS_INSPECTOR`

提供三段式紧凑节点卡片（含 Pass/Fail/Error 端口）、Agent 草稿热预览保存/撤销横幅及编排/回放双态检查器。

- **设计思路**：编排态支持参数表单与上游表达式；回放态按主机切换查看输入数据、结构化 JSON 输出与 Vault 脱敏终端日志。
- **验收规则**：
  1. 节点连线与参数校验可阻断非法环路或缺失表达式
  2. 回放检查器日志中无明文凭据，多主机切换展示准确

#### 8.4 并行/串行/金丝雀多机调度、硬熔断与异常自愈闭环
> 状态：已落地 ｜ 波次计划：`active` ｜ 前置依赖：1.4、8.2 ｜ 验收命令：`go test ./internal/workflow/... ./internal/app/... ./internal/store/... ./internal/testfixtures/sshserver/... ./internal/testfixtures/agenthttp/...` ｜ ID：`F_WF_MULTIHOST_RESCUE`

支持并行、串行与金丝雀先试 1 台多机执行引擎，集成硬熔断零写入终止及异常出口联动 Agent HITL 断点续跑。

- **设计思路**：支持单台报错即停与继续其余策略，协议部署失败时自动回滚 .prev 快照或路由至 Agent 异常修复审批节点。
- **验收规则**：
  1. 金丝雀首台失败且策略为报错即停时，其余主机零执行并输出单机重试入口
  2. 硬熔断触发后立即终止写入动作并生成双语退款证据

## 业务状态流转闭环

- **[配置与主题生效]** `已保存` → `热预览中`（触发：修改低风险外观/终端/语言键） — 关联需求：2.1、3.1、3.2
- **[配置与主题生效]** `热预览中` → `已落盘` `[终态]`（触发：用户点击写入配置并校验通过） — 关联需求：3.1
- **[配置与主题生效]** `热预览中` → `已保存`（触发：用户点击一键撤销） — 关联需求：3.1、3.2
- **[配置与主题生效]** `已保存` → `待HITL审批`（触发：Agent 或编辑器提议修改高风险安全键） — 关联需求：3.1
- **[配置与主题生效]** `待HITL审批` → `已落盘` `[终态]`（触发：人工确认 Diff 批准落盘） — 关联需求：3.1
- **[配置与主题生效]** `待HITL审批` → `已拒绝回退` `[终态]`（触发：人工拒绝变更） — 关联需求：3.1
- **[凭据生命周期]** `明文录入` → `Vault已加密`（触发：生成 vault:// 句柄并落库密文） — 关联需求：5.1
- **[凭据生命周期]** `Vault已加密` → `Vault已轮换` `[终态]`（触发：轮换密钥并保持引用句柄有效） — 关联需求：5.1
- **[凭据生命周期]** `Vault已加密` → `Vault已清理` `[终态]`（触发：无关联引用后安全删除凭据） — 关联需求：5.1
- **[主机SSH与SFTP生命周期]** `未连接` → `已入库并保活PTY`（触发：新增主机写入 Vault 并建立真实 SSH PTY 会话） — 关联需求：6.2、6.3、6.1
- **[主机SSH与SFTP生命周期]** `已入库并保活PTY` → `切机后台保活`（触发：在左侧 VPS 树切换选中其他主机） — 关联需求：6.3、6.1
- **[主机SSH与SFTP生命周期]** `切机后台保活` → `已入库并保活PTY`（触发：切回原主机恢复缓冲并继续交互） — 关联需求：6.4、6.3
- **[主机SSH与SFTP生命周期]** `已入库并保活PTY` → `SFTP安全写入`（触发：确认 .bak 备份后通过 SFTP 保存或上传文件） — 关联需求：6.4
- **[主机SSH与SFTP生命周期]** `SFTP安全写入` → `已入库并保活PTY`（触发：写入完成记录脱敏日志并保持会话存活） — 关联需求：6.4
- **[主机SSH与SFTP生命周期]** `已入库并保活PTY` → `已断开清理` `[终态]`（触发：主动断开会话或退出前清理活跃连接） — 关联需求：6.4、6.3
- **[Agent会话与HITL审批闭环]** `空闲会话` → `流式推理与只读排查`（触发：选定主备模型并提交带@上下文的Prompt） — 关联需求：1.4、1.2、1.3
- **[Agent会话与HITL审批闭环]** `流式推理与只读排查` → `流式推理与只读排查`（触发：能力总线自动放行只读工具或低风险热预览并回传脱敏结果） — 关联需求：1.1、1.4
- **[Agent会话与HITL审批闭环]** `流式推理与只读排查` → `待HITL审批`（触发：拦截ssh_exec、sftp_transfer、多机调度或高风险配置修改） — 关联需求：1.1、1.4
- **[Agent会话与HITL审批闭环]** `待HITL审批` → `执行与多机进度回流`（触发：人工编辑或确认批准卡片） — 关联需求：1.1、1.4
- **[Agent会话与HITL审批闭环]** `执行与多机进度回流` → `已完成` `[终态]`（触发：单机或多机矩阵执行完成并写入分类会话历史） — 关联需求：1.4、1.3
- **[Agent会话与HITL审批闭环]** `待HITL审批` → `已拒绝终止` `[终态]`（触发：人工拒绝高风险操作或关闭审批） — 关联需求：1.1、1.4
- **[Agent会话与HITL审批闭环]** `流式推理与只读排查` → `已完成` `[终态]`（触发：无需高风险写操作直接输出最终答复或Abort中止） — 关联需求：1.4、1.2、1.3
- **[多机流程编排与熔断救援闭环]** `流程中心待命` → `画布编排中`（触发：克隆官方模板、新建或唤醒 Agent 热预览生成流程草稿） — 关联需求：8.2、8.3、8.1
- **[多机流程编排与熔断救援闭环]** `画布编排中` → `流程中心待命`（触发：保存校验通过的流程或撤销 Agent 热预览草稿） — 关联需求：8.3、8.1
- **[多机流程编排与熔断救援闭环]** `画布编排中` → `多机执行中`（触发：校验无环路与缺失表达式后按并行/串行/金丝雀启动引擎） — 关联需求：8.2、8.3、8.4
- **[多机流程编排与熔断救援闭环]** `流程中心待命` → `多机执行中`（触发：手动选机或 Cron 定时调度触发模板/用户流程执行） — 关联需求：8.2、8.1、8.4
- **[多机流程编排与熔断救援闭环]** `多机执行中` → `硬熔断零写入终止` `[终态]`（触发：红线门控命中高欺诈分或高丢包，零写入中止并生成双语退款证据） — 关联需求：8.2、8.4
- **[多机流程编排与熔断救援闭环]** `多机执行中` → `待异常HITL救援`（触发：远端动作失败经异常出口路由至 AI3 修复审批或人工停靠门） — 关联需求：1.4、8.2、8.4
- **[多机流程编排与熔断救援闭环]** `待异常HITL救援` → `多机执行中`（触发：人工批准修复指令或放行人工门控并从断点续跑） — 关联需求：1.4、8.4
- **[多机流程编排与熔断救援闭环]** `待异常HITL救援` → `异常中止已回滚` `[终态]`（触发：人工拒绝修复或端到端真连验收失败自动回滚 .prev 快照） — 关联需求：1.4、8.4
- **[多机流程编排与熔断救援闭环]** `多机执行中` → `已完成并写入回放` `[终态]`（触发：规则预过滤 0 Token 静默跳过或全部允许主机执行完成并写入脱敏回放） — 关联需求：8.3、8.4
- **[软件更新与防误杀保护]** `版本巡检待命` → `已是最新无操作` `[终态]`（触发：定时或手动检查清单后版本不高于当前版本） — 关联需求：7.1
- **[软件更新与防误杀保护]** `版本巡检待命` → `发现新版本`（触发：拉取签名清单发现更高版本且未被跳过，仅点亮设置齿轮静默微点（notify-only 不下载）） — 关联需求：4.1、7.1
- **[软件更新与防误杀保护]** `发现新版本` → `已跳过版本` `[终态]`（触发：用户点击跳过此版本并持久化 skippedVersion） — 关联需求：3.1、7.1
- **[软件更新与防误杀保护]** `发现新版本` → `断点下载与验签中`（触发：用户手动点击下载（或已通过 HITL 开启 auto-download），经代理或 mirrorUrl 执行 Range 断点下载） — 关联需求：7.1、7.2
- **[软件更新与防误杀保护]** `断点下载与验签中` → `验签失败已丢弃` `[终态]`（触发：SHA-256 或 Ed25519 验签失败，立即删除暂存包并写入告警日志） — 关联需求：7.2
- **[软件更新与防误杀保护]** `断点下载与验签中` → `已就绪待更新`（触发：SHA-256 与 Ed25519 双重校验通过并进入暂存就绪态） — 关联需求：7.2
- **[软件更新与防误杀保护]** `已就绪待更新` → `防误杀拦截中`（触发：用户触发立即重启并更新，检测到活跃 SSH/SFTP/Workflow/HITL 会话并展示三选一安全保护） — 关联需求：4.1、7.2
- **[软件更新与防误杀保护]** `已就绪待更新` → `快照备份与升级交接中`（触发：巡检无活跃任务（0 阻断）时直接生成配置与数据库快照并执行更新交接） — 关联需求：7.2
- **[软件更新与防误杀保护]** `快照备份与升级交接中` → `升级完成` `[终态]`（触发：新版本交接成功） — 关联需求：7.2
- **[软件更新与防误杀保护]** `快照备份与升级交接中` → `已回滚至升级前快照` `[终态]`（触发：升级交接或迁移失败，恢复 settings.json 与 routehelm.db 快照） — 关联需求：7.2
- **[软件更新与防误杀保护]** `防误杀拦截中` → `已排队退出安装` `[终态]`（触发：用户选择改为退出软件时安装，保留活跃会话待进程退出时再交接更新） — 关联需求：7.1、7.2
- **[软件更新与防误杀保护]** `防误杀拦截中` → `快照备份与升级交接中`（触发：等待活跃任务全部清零后自动触发，或用户选择强制保存快照并立即重启） — 关联需求：7.2

## 拍板决策记录

- **[已拍板 · Q1]** 桌面端外壳与后端运行时选型：方案 A Go 1.27.4 + Wails v3 (v3.1.0) + SQLite（推荐） → **结论**：用户已于 R2 拍板确认采用方案 A：Go 1.27.4 + Wails v3 (v3.1.0) + SQLite
- **[已拍板 · Q2]** 前端 UI 底座与产品边界：方案 1 Coss UI (@base-ui/react + Tailwind v4)，27 项积木（5 项子变体合并），非破坏兼容 data/（推荐） → **结论**：用户已于 R2 拍板确认采用 Coss UI + 27 项积木（5 项子变体）+ 非破坏性兼容 data/
- **[已拍板 · Q3]** UI 令牌（.spec/tokens.css）与 10 个正交原型（.spec/prototypes/**，覆盖 Figma v2 全部 15 个桌面界面，含浅色航舵晨光与暗色 obsidian-charcoal-v2）是否对齐确认并解锁编码？ → **结论**：用户已拍板确认：Wave 0 的 .spec/tokens.css 与 10 个正交原型（覆盖 Figma v2 全部 15 个桌面界面及双主题）对齐完成，解锁 Wave 1-5 编码与 E2E 测试；确认采用路线 A（v1 保持 Coss UI @base-ui/react 不动，严格经由 UI 基础封装层与语义 aria-label 调用，后续在适合局部渐进混用 Vercel ui-sdk）。
- **[已拍板 · Q4]** Wave 6 精修范围与自动化视觉质检闭环：同时修复 5 项 UI 视觉短板 + 8 项 Agent 交互问题（含能力管理就地弹窗）+ 拉起专用 UI/UX 视觉巡检与打磨 Agent 自动迭代并固化视觉巡检脚本（推荐） → **结论**：用户已确认全量推进 Wave 6：修复 5 项 UI 视觉短板 + 8 项 Agent 交互问题（含能力就地弹窗）+ 单独拉起专用 UI/UX 视觉巡检与打磨 Agent 自动迭代，并将视觉巡检脚本固化到仓库复用于后续迭代
