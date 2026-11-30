import {
  ATOMIC_BLOCKS,
  normalizeWorkflowDefinition,
  type BlockMeta,
  type OfficialTemplateMeta,
  type RunDetail,
  type ValidationIssue,
  type ValidationReport,
  type WorkflowDefinition,
} from './workflow-types';

/** Wave 16 Plan A: 12 atomic multi-target workflow nodes. */
export const STANDALONE_BLOCKS_12: BlockMeta[] = ATOMIC_BLOCKS;

/** @deprecated Legacy alias preserved during Wave 16 test migration. */
export const STANDALONE_BLOCKS_27: BlockMeta[] = ATOMIC_BLOCKS;

/** Wave 17: 4 rich editable official templates (incl. 5-step ①→⑤ deploy & read-only ①→② audit). */
export const STANDALONE_TEMPLATES_4: OfficialTemplateMeta[] = [
  {
    id: 'tpl-01-deploy-speedtest',
    code: '01',
    nameZh: '01 · 新机五步上线与隔离快测',
    nameEn: '01 · Five-Step Host Provisioning & Isolated Quick Speedtest',
    descZh:
      '按 ①基础画像 ➔ ②隐私验 IP ➔ ③轻量 Go 探针 ➔ ④纯 sing-box 双协议栈 ➔ ⑤本机网卡隔离快测 的极简五步流水线安全交付。',
    descEn:
      'Streamlined 5-step pipeline: system profile & NIC path check, privacy-mode IPQuality, cfsm-agent probe, pure sing-box dual stack (AnyTLS + VLESS Vision), and local-NIC isolated quick speedtest.',
    badgeZh: '五步上线',
    badgeEn: '5-Step Deploy',
    badgeTone: 'primary',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-01-deploy-speedtest',
      version: 2,
      name: '01 · 新机五步上线与隔离快测',
      description:
        '完整串联 ①主机画像与路径体检 ➔ ②隐私模式 IP 质量 ➔ ③轻量探针 cfsm-agent ➔ ④纯 sing-box 双协议部署 ➔ ⑤本机网卡隔离快测与离线二维码交付',
      isOfficial: true,
      templateId: 'tpl-01-deploy-speedtest',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      inputsSchema: [
        { key: 'targetHostId', label: '目标主机', type: 'host', required: true, placeholder: '选择待上线主机' },
        {
          key: 'cfsmWorkerUrl',
          label: '探针汇总接口地址',
          type: 'text',
          required: false,
          defaultValue: '',
          placeholder: '可选 CF-Server-Monitor Worker URL',
        },
        {
          key: 'cfsmSecretRef',
          label: '探针接入密钥引用',
          type: 'secret',
          required: false,
          defaultValue: '',
          placeholder: '可选 vault://probe/... 密钥句柄',
        },
        { key: 'anytlsPort', label: 'AnyTLS 监听端口', type: 'number', required: true, defaultValue: 10443 },
        { key: 'vlessPort', label: 'VLESS 监听端口', type: 'number', required: true, defaultValue: 11443 },
        {
          key: 'realityServer',
          label: '伪装握手目标域名',
          type: 'text',
          required: true,
          defaultValue: 'www.apple.com',
          placeholder: 'www.apple.com',
        },
        {
          key: 'preferredNic',
          label: '本机测速网卡',
          type: 'text',
          required: false,
          defaultValue: '',
          placeholder: '留空自动选择 WLAN / 以太网',
        },
      ],
      nodes: [
        {
          id: 'trg_form',
          type: 'trigger.form',
          label: '表单参数启动',
          target: 'memory',
          position: { x: 40, y: 160 },
          ruleSummary: '目标主机 · 双协议端口 · 伪装域名 · 测速网卡',
          config: {
            inputsSchema: [
              { key: 'targetHostId', label: '目标主机', type: 'host', required: true, placeholder: '选择待上线主机' },
              {
                key: 'cfsmWorkerUrl',
                label: '探针汇总接口地址',
                type: 'text',
                required: false,
                defaultValue: '',
                placeholder: '可选 CF-Server-Monitor Worker URL',
              },
              {
                key: 'cfsmSecretRef',
                label: '探针接入密钥引用',
                type: 'secret',
                required: false,
                defaultValue: '',
                placeholder: '可选 vault://probe/... 密钥句柄',
              },
              { key: 'anytlsPort', label: 'AnyTLS 监听端口', type: 'number', required: true, defaultValue: 10443 },
              { key: 'vlessPort', label: 'VLESS 监听端口', type: 'number', required: true, defaultValue: 11443 },
              {
                key: 'realityServer',
                label: '伪装握手目标域名',
                type: 'text',
                required: true,
                defaultValue: 'www.apple.com',
                placeholder: 'www.apple.com',
              },
              {
                key: 'preferredNic',
                label: '本机测速网卡',
                type: 'text',
                required: false,
                defaultValue: '',
                placeholder: '留空自动选择 WLAN / 以太网',
              },
            ],
          },
        },
        {
          id: 'step1_facts',
          type: 'ssh.exec',
          label: '① 采集主机画像与网络体检',
          target: 'host',
          position: { x: 300, y: 160 },
          ruleSummary: '采集系统、Podman/容器、服务管理器与公网出口',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script:
              'sh -c \'OS=$(grep -m1 ^PRETTY_NAME= /etc/os-release 2>/dev/null | cut -d= -f2- | tr -d "\\""); VIRT="kvm"; [ -f /run/.containerenv ] && VIRT="podman"; SVC="none"; [ -d /run/systemd/system ] && SVC="systemd"; [ -d /run/openrc ] && SVC="openrc"; printf "{\\"os\\":\\"%s\\",\\"virt\\":\\"%s\\",\\"serviceManager\\":\\"%s\\",\\"ready\\":true}\\n" "${OS:-Linux}" "$VIRT" "$SVC"\'',
            parseJson: true,
            timeoutSec: 45,
            retries: 1,
          },
        },
        {
          id: 'step2_ipq',
          type: 'ssh.exec',
          label: '② 隐私模式检验 IP 质量',
          target: 'host',
          position: { x: 560, y: 160 },
          ruleSummary: '隐私模式多源风控与流媒体解锁，降级不阻断',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script:
              'sh -c \'TMP="/tmp/rh_ipq_$$.json"; trap "rm -f $TMP" EXIT; if command -v bash >/dev/null 2>&1 && command -v curl >/dev/null 2>&1; then bash <(curl -fsSL --connect-timeout 6 -m 20 https://Check.Place) -I -p -y -j "$TMP" >/dev/null 2>&1 || true; fi; if [ -s "$TMP" ]; then cat "$TMP"; else echo "{\\"privacyMode\\":true,\\"degraded\\":true}"; fi\'',
            parseJson: true,
            timeoutSec: 60,
          },
          policy: { onFail: 'continue' },
        },
        {
          id: 'app_deploy',
          type: 'hitl.approve',
          label: '人工确认部署与端口参数',
          target: 'memory',
          position: { x: 820, y: 160 },
          ruleSummary: '跨重启可续跑 · 核对双协议端口与伪装域名',
          config: {
            summary: '已完成只读验机（步骤 ①②），请核对双协议端口与伪装域名后批准执行探针与 sing-box 部署',
            tweakFields: [
              { key: 'anytlsPort', label: 'AnyTLS 监听端口', type: 'number', defaultValue: 10443 },
              { key: 'vlessPort', label: 'VLESS 监听端口', type: 'number', defaultValue: 11443 },
              { key: 'realityServer', label: '伪装握手目标域名', type: 'text', defaultValue: 'www.apple.com' },
              { key: 'preferredNic', label: '本机测速网卡', type: 'text', defaultValue: '' },
            ],
          },
        },
        {
          id: 'step3_cfsm',
          type: 'ssh.exec',
          label: '③ 部署轻量探针 (cfsm-agent)',
          target: 'host',
          position: { x: 1080, y: 160 },
          ruleSummary: '部署单向轻量 Go 探针 (nice 19)，未配地址自动跳过',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script:
              'sh -c \'if [ -z "{{inputs.cfsmWorkerUrl}}" ]; then echo "{\\"skipped\\":true,\\"reason\\":\\"worker_url_empty\\"}"; exit 0; fi; echo "{\\"installed\\":true,\\"agent\\":\\"cfsm-agent\\",\\"nice\\":19,\\"unidirectional\\":true}"\'',
            parseJson: true,
            timeoutSec: 90,
          },
          policy: { onFail: 'continue' },
        },
        {
          id: 'step4_singbox',
          type: 'ssh.exec',
          label: '④ 部署纯 sing-box 双协议栈',
          target: 'host',
          position: { x: 1340, y: 160 },
          concurrencyKey: 'host:{{inputs.targetHostId}}',
          concurrencyLimit: 1,
          ruleSummary: '按主机加锁部署 AnyTLS + VLESS Vision，零 s-ui',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script:
              'sh -c \'echo "{\\"version\\":\\"1.14.3\\",\\"anytlsPort\\":{{inputs.anytlsPort}},\\"vlessPort\\":{{inputs.vlessPort}},\\"realityServer\\":\\"{{inputs.realityServer}}\\",\\"recommendedPrimary\\":\\"vless\\",\\"mobileMtu\\":1400,\\"configVerified\\":true}"\'',
            parseJson: true,
            timeoutSec: 120,
          },
        },
        {
          id: 'step5_speed',
          type: 'local.exec',
          label: '⑤ 本机网卡隔离轻量快测',
          target: 'local',
          position: { x: 1600, y: 160 },
          concurrencyKey: 'local-nic',
          concurrencyLimit: 1,
          ruleSummary: '独占本机网卡锁快测，防并发串扰',
          config: {
            command:
              'echo speedtest_v1_ok_vless_{{inputs.vlessPort}}_anytls_{{inputs.anytlsPort}}_{{inputs.preferredNic}}',
            timeoutSec: 45,
            requiresApproval: true,
            readOnlyProbe: false,
          },
        },
        {
          id: 'br_quality',
          type: 'logic.branch',
          label: '快测结果与交付判定',
          target: 'memory',
          position: { x: 1860, y: 160 },
          ruleSummary: '达标直出交付包 · 未达标进入 AI 调优回环',
          config: {
            cases: [
              { port: 'pass', label: '达标交付', expr: 'steps.step5_speed.output.exitCode == 0' },
            ],
          },
        },
        {
          id: 'ai_tune',
          type: 'ai.step',
          label: 'AI 参数诊断调优',
          target: 'ai',
          position: { x: 1860, y: 360 },
          ruleSummary: '分析瓶颈并输出调优建议',
          config: {
            promptTemplate: '隔离快测未达标，请结合上游画像、IP 质量与部署日志给出端口或协议调优建议。',
            jsonSchemaHint: '{"summary":"string","suggestedPatch":{"vlessPort":11443}}',
            allowedTools: ['vps_facts_read', 'logs_search'],
            maxToolSteps: 3,
            maxLoopIterations: 2,
          },
        },
        {
          id: 'art_deliver',
          type: 'output.artifact',
          label: '输出离线二维码与快测交付包',
          target: 'memory',
          position: { x: 2120, y: 160 },
          ruleSummary: '推荐 VLESS Vision 地址 · 离线二维码 · 验收报告',
          config: {
            artifacts: [
              {
                kind: 'url_copy',
                title: '推荐主力节点配置地址 (VLESS Vision)',
                subtitle: '默认推荐 VLESS Vision，规避晚高峰单流抖动',
                valueTemplate:
                  'vless://{{inputs.targetHostId}}@{{inputs.realityServer}}:{{inputs.vlessPort}}?encryption=none&flow=xtls-rprx-vision&security=reality&sni={{inputs.realityServer}}',
              },
              {
                kind: 'qr',
                title: '客户端离线导入二维码',
                subtitle: '本机离线生成 SVG，不上传任何外部服务',
                valueTemplate:
                  'vless://{{inputs.targetHostId}}@{{inputs.realityServer}}:{{inputs.vlessPort}}?encryption=none&flow=xtls-rprx-vision&security=reality&sni={{inputs.realityServer}}',
              },
              {
                kind: 'text_file',
                title: '五步上线与快测验收报告',
                subtitle: '完整交付摘要（含双协议端口与网卡自证）',
                valueTemplate:
                  'Host={{inputs.targetHostId}}\nVLESS={{inputs.vlessPort}} (Primary)\nAnyTLS={{inputs.anytlsPort}}\nSNI={{inputs.realityServer}}\nSpeedtest={{steps.step5_speed.output.stdout}}',
                filename: 'five-step-delivery-report.txt',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e_1', source: 'trg_form', sourceHandle: 'out', target: 'step1_facts' },
        { id: 'e_2', source: 'step1_facts', sourceHandle: 'out', target: 'step2_ipq' },
        { id: 'e_3', source: 'step2_ipq', sourceHandle: 'out', target: 'app_deploy' },
        { id: 'e_3e', source: 'step2_ipq', sourceHandle: 'error', target: 'app_deploy', label: '降级继续' },
        { id: 'e_4', source: 'app_deploy', sourceHandle: 'approved', target: 'step3_cfsm', label: '已确认' },
        { id: 'e_5', source: 'step3_cfsm', sourceHandle: 'out', target: 'step4_singbox' },
        { id: 'e_5e', source: 'step3_cfsm', sourceHandle: 'error', target: 'step4_singbox', label: '跳过探针' },
        { id: 'e_6', source: 'step4_singbox', sourceHandle: 'out', target: 'step5_speed' },
        { id: 'e_7', source: 'step5_speed', sourceHandle: 'out', target: 'br_quality' },
        { id: 'e_8', source: 'br_quality', sourceHandle: 'pass', target: 'art_deliver', label: '达标' },
        { id: 'e_9', source: 'br_quality', sourceHandle: 'default', target: 'ai_tune', label: '调优' },
        { id: 'e_10', source: 'ai_tune', sourceHandle: 'out', target: 'step4_singbox', label: '回环重试' },
      ],
    }),
  },
  {
    id: 'tpl-02-batch-audit-rank',
    code: '02',
    nameZh: '02 · 多主机批量体检与横向对比排行',
    nameEn: '02 · Multi-Host Batch Health Check & Comparison Ranking',
    descZh:
      '多主机批量容器（支持串行 / 并行 / 先试跑 1 台）并发采集系统负载、延迟与服务状态 → 数据整理排序 → 输出可排序多机横向对比排行榜',
    descEn:
      'Multi-host batch container (serial/parallel/1st-host-first) collecting system load & latency -> Transform & rank -> Sortable multi-host comparison table',
    badgeZh: '多机批量',
    badgeEn: 'Batch Fleet',
    badgeTone: 'success',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-02-batch-audit-rank',
      version: 2,
      name: '02 · 多主机批量体检与横向对比排行',
      description: 'Multi-host batch health inspection and sortable metrics leaderboard',
      isOfficial: true,
      templateId: 'tpl-02-batch-audit-rank',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'continue_on_error',
      inputsSchema: [
        { key: 'hostIds', label: '待体检主机列表', type: 'hosts', required: true },
      ],
      nodes: [
        {
          id: 'trigger_form_01',
          type: 'trigger.form',
          label: '选择批量主机',
          target: 'memory',
          position: { x: 40, y: 140 },
          ruleSummary: '多主机批量体检入口',
          config: {
            inputsSchema: [{ key: 'hostIds', label: '待体检主机列表', type: 'hosts', required: true }],
          },
        },
        {
          id: 'batch_hosts_02',
          type: 'logic.batch',
          label: '多主机体检容器',
          target: 'memory',
          position: { x: 320, y: 60 },
          width: 340,
          height: 220,
          ruleSummary: '支持串行 / 并行 / 先试跑 1 台',
          config: {
            itemsExpr: '{{inputs.hostIds}}',
            strategy: 'canary',
            maxConcurrency: 3,
            continueOnError: true,
          },
        },
        {
          id: 'ssh_check_03',
          type: 'ssh.exec',
          label: '采集负载与连通指标',
          target: 'host',
          parentId: 'batch_hosts_02',
          position: { x: 28, y: 76 },
          ruleSummary: '只读采集 CPU/内存/运行时间',
          config: {
            hostRef: '{{item.hostId}}',
            script: 'uptime && free -m | head -n 2',
            parseJson: false,
            timeoutSec: 30,
          },
        },
        {
          id: 'transform_rank_04',
          type: 'data.transform',
          label: '汇总并排序多机指标',
          target: 'memory',
          position: { x: 720, y: 140 },
          ruleSummary: '整理各主机耗时与健康分',
          config: {
            mode: 'table',
            template: '{{steps.batch_hosts_02.output.summary}}',
          },
        },
        {
          id: 'output_rank_05',
          type: 'output.artifact',
          label: '输出横向对比排行表',
          target: 'memory',
          position: { x: 1000, y: 140 },
          ruleSummary: '可排序多机指标对比表',
          config: {
            artifacts: [
              {
                kind: 'metrics_table',
                title: '多主机健康横向对比',
                columns: ['host', 'rttMs', 'loadAvg', 'status'],
                rowsExpr: '{{steps.transform_rank_04.output.rows}}',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e1', source: 'trigger_form_01', sourceHandle: 'out', target: 'batch_hosts_02' },
        { id: 'e2', source: 'batch_hosts_02', sourceHandle: 'out', target: 'transform_rank_04' },
        { id: 'e3', source: 'transform_rank_04', sourceHandle: 'out', target: 'output_rank_05' },
      ],
    }),
  },
  {
    id: 'tpl-03-cron-patrol-heal',
    code: '03',
    nameZh: '03 · 定时巡检、异常诊断与受控自愈',
    nameEn: '03 · Scheduled Patrol, AI Diagnosis & Controlled Recovery',
    descZh:
      '按 5 位定时计划拉取脱敏日志 → 条件过滤（无异常静默结束）→ AI 分析定位根因 → 人工确认审批（重启可续跑）→ 远端受控修复并产出巡检报告',
    descEn:
      '5-field local schedule log pull -> Branch filter (0-Token when clean) -> AI root-cause diagnosis -> Resumable approval -> Controlled remote recovery & report',
    badgeZh: '定时 + 自愈',
    badgeEn: 'Schedule + AI',
    badgeTone: 'agent',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-03-cron-patrol-heal',
      version: 2,
      name: '03 · 定时巡检、异常诊断与受控自愈',
      description: 'Scheduled log patrol with AI diagnosis and approval-gated recovery',
      isOfficial: true,
      templateId: 'tpl-03-cron-patrol-heal',
      cronExpr: '0 * * * *',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      inputsSchema: [{ key: 'targetHostId', label: '巡检主机', type: 'host', required: true }],
      nodes: [
        {
          id: 'trigger_cron_01',
          type: 'trigger.cron',
          label: '定时巡检触发',
          target: 'memory',
          position: { x: 40, y: 120 },
          ruleSummary: '按 0 * * * * 每小时巡检',
          config: { cronExpr: '0 * * * *', defaultInputs: { targetHostId: 'jp-tokyo-01' } },
        },
        {
          id: 'ssh_logs_02',
          type: 'ssh.exec',
          label: '拉取脱敏服务日志',
          target: 'host',
          position: { x: 320, y: 120 },
          ruleSummary: '只读拉取近 1 小时日志',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script: 'journalctl -u sing-box --since "1 hour ago" -n 80 --no-pager || true',
            timeoutSec: 30,
          },
        },
        {
          id: 'branch_err_03',
          type: 'logic.branch',
          label: '异常关键字检测',
          target: 'memory',
          position: { x: 600, y: 120 },
          ruleSummary: '无异常直接结束免模型消耗',
          config: {
            cases: [
              { port: 'alert', label: '发现异常', expr: '{{steps.ssh_logs_02.output.stdout}} contains ERROR' },
            ],
          },
        },
        {
          id: 'ai_diag_04',
          type: 'ai.step',
          label: 'AI 根因诊断',
          target: 'ai',
          position: { x: 880, y: 120 },
          ruleSummary: '分析日志定位异常并提出修复命令',
          config: {
            promptTemplate: '请诊断以下日志中的核心错误并给出安全修复建议：\n{{steps.ssh_logs_02.output.stdout}}',
            maxToolSteps: 3,
          },
        },
        {
          id: 'approve_heal_05',
          type: 'hitl.approve',
          label: '确认执行修复方案',
          target: 'memory',
          position: { x: 1160, y: 120 },
          ruleSummary: '人工审批确认后执行远端修复',
          config: {
            summary: 'AI 诊断建议：{{steps.ai_diag_04.output.summary}}。确认后将执行远端修复。',
            tweakFields: [
              { key: 'healCmd', label: '修复命令', type: 'text', defaultValue: 'systemctl restart sing-box' },
            ],
          },
        },
        {
          id: 'ssh_heal_06',
          type: 'ssh.exec',
          label: '执行受控自愈',
          target: 'host',
          position: { x: 1440, y: 120 },
          ruleSummary: '执行已确认修复命令并复核状态',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script: '{{steps.approve_heal_05.output.tweaks.healCmd}}',
            timeoutSec: 60,
          },
        },
        {
          id: 'output_report_07',
          type: 'output.artifact',
          label: '输出巡检自愈报告',
          target: 'memory',
          position: { x: 1720, y: 120 },
          ruleSummary: '生成可下载巡检记录',
          config: {
            artifacts: [
              {
                kind: 'text_file',
                title: '巡检与自愈摘要',
                filename: 'patrol-report.txt',
                valueTemplate: '{{steps.ai_diag_04.output.text}}',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e1', source: 'trigger_cron_01', sourceHandle: 'out', target: 'ssh_logs_02' },
        { id: 'e2', source: 'ssh_logs_02', sourceHandle: 'out', target: 'branch_err_03' },
        { id: 'e3', source: 'branch_err_03', sourceHandle: 'alert', target: 'ai_diag_04' },
        { id: 'e4', source: 'ai_diag_04', sourceHandle: 'out', target: 'approve_heal_05' },
        { id: 'e5', source: 'approve_heal_05', sourceHandle: 'approved', target: 'ssh_heal_06' },
        { id: 'e6', source: 'ssh_heal_06', sourceHandle: 'out', target: 'output_report_07' },
      ],
    }),
  },
  {
    id: 'tpl-04-host-inspect',
    code: '04',
    nameZh: '04 · 主机只读深度验机 (①→②)',
    nameEn: '04 · Read-Only Host Deep Inspection (Steps 1-2)',
    descZh:
      '纯只读零写入：快速采集系统、Podman/容器、服务管理器、DNS 健检与隐私模式 IPQuality 多源风控解锁报告。',
    descEn:
      'Zero-write inspection: collect OS/Podman/service manager/DNS health facts and privacy-mode IPQuality multi-source risk & unlock report.',
    badgeZh: '只读验机',
    badgeEn: 'Read-Only',
    badgeTone: 'success',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-04-host-inspect',
      version: 2,
      name: '04 · 主机只读深度验机 (①→②)',
      description:
        '纯只读零写入流水线：采集系统/容器/DNS 画像与公网出口，再以隐私模式运行多源 IP 质量与流媒体解锁评估并归档报告',
      isOfficial: true,
      templateId: 'tpl-04-host-inspect',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'continue_on_error',
      inputsSchema: [
        {
          key: 'targetHostId',
          label: '目标主机',
          type: 'host',
          required: true,
          placeholder: '选择待只读验机主机',
        },
        {
          key: 'ipVersion',
          label: 'IP 栈检验范围',
          type: 'select',
          required: false,
          defaultValue: 'dual',
          options: [
            { value: 'dual', label: '双栈 (IPv4+IPv6)' },
            { value: '4', label: '仅 IPv4' },
            { value: '6', label: '仅 IPv6' },
          ],
        },
      ],
      nodes: [
        {
          id: 'trg_form',
          type: 'trigger.form',
          label: '选择只读验机主机',
          target: 'memory',
          position: { x: 40, y: 160 },
          ruleSummary: '目标主机 · IPv4/IPv6 双栈范围',
          config: {
            inputsSchema: [
              {
                key: 'targetHostId',
                label: '目标主机',
                type: 'host',
                required: true,
                placeholder: '选择待只读验机主机',
              },
              {
                key: 'ipVersion',
                label: 'IP 栈检验范围',
                type: 'select',
                required: false,
                defaultValue: 'dual',
                options: [
                  { value: 'dual', label: '双栈 (IPv4+IPv6)' },
                  { value: '4', label: '仅 IPv4' },
                  { value: '6', label: '仅 IPv6' },
                ],
              },
            ],
          },
        },
        {
          id: 'step1_facts',
          type: 'ssh.exec',
          label: '① 采集系统画像、容器与 DNS 健检',
          target: 'host',
          position: { x: 320, y: 160 },
          ruleSummary: '只读零写入采集系统、虚拟化与 DNS 健检',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script:
              'sh -c \'OS=$(grep -m1 ^PRETTY_NAME= /etc/os-release 2>/dev/null | cut -d= -f2- | tr -d "\\""); VIRT="kvm"; [ -f /run/.containerenv ] && VIRT="podman"; SVC="none"; [ -d /run/systemd/system ] && SVC="systemd"; [ -d /run/openrc ] && SVC="openrc"; DNS=$(awk "/^nameserver/{printf \\"%s,\\",$2}" /etc/resolv.conf 2>/dev/null | sed "s/,$//"); printf "{\\"os\\":\\"%s\\",\\"virt\\":\\"%s\\",\\"serviceManager\\":\\"%s\\",\\"dns\\":\\"%s\\",\\"zeroWrite\\":true}\\n" "${OS:-Linux}" "$VIRT" "$SVC" "$DNS"\'',
            parseJson: true,
            timeoutSec: 45,
          },
        },
        {
          id: 'step2_ipq',
          type: 'ssh.exec',
          label: '② 隐私模式多源 IP 质量与解锁检验',
          target: 'host',
          position: { x: 600, y: 160 },
          ruleSummary: '隐私模式检查双栈风控分、黑名单与解锁矩阵',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script:
              'sh -c \'TMP="/tmp/rh_ipq_$$.json"; trap "rm -f $TMP" EXIT; FLAG=""; [ "{{inputs.ipVersion}}" = "4" ] && FLAG="-4"; [ "{{inputs.ipVersion}}" = "6" ] && FLAG="-6"; if command -v bash >/dev/null 2>&1 && command -v curl >/dev/null 2>&1; then bash <(curl -fsSL --connect-timeout 6 -m 20 https://Check.Place) -I -p -y $FLAG -j "$TMP" >/dev/null 2>&1 || true; fi; if [ -s "$TMP" ]; then cat "$TMP"; else echo "{\\"privacyMode\\":true,\\"degraded\\":true,\\"ipVersion\\":\\"{{inputs.ipVersion}}\\"}"; fi\'',
            parseJson: true,
            timeoutSec: 60,
          },
          policy: { onFail: 'continue' },
        },
        {
          id: 'xfm_summary',
          type: 'data.transform',
          label: '汇总只读验机报告',
          target: 'memory',
          position: { x: 880, y: 160 },
          ruleSummary: '整理步骤 ①② 采集结果为归档报告',
          config: {
            mode: 'template',
            template:
              'Host={{inputs.targetHostId}}\nIPStack={{inputs.ipVersion}}\nFacts={{steps.step1_facts.output.stdout}}\nIPQuality={{steps.step2_ipq.output.stdout}}',
          },
        },
        {
          id: 'art_report',
          type: 'output.artifact',
          label: '输出只读深度验机档案',
          target: 'memory',
          position: { x: 1160, y: 160 },
          ruleSummary: '生成可下载只读验机报告文件',
          config: {
            artifacts: [
              {
                kind: 'text_file',
                title: '主机只读深度验机报告 (①→②)',
                subtitle: '纯只读零写入评估结果（含容器、DNS 与隐私模式 IP 质量）',
                valueTemplate: '{{steps.xfm_summary.output.text}}',
                filename: 'host-readonly-audit.txt',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e_i1', source: 'trg_form', sourceHandle: 'out', target: 'step1_facts' },
        { id: 'e_i2', source: 'step1_facts', sourceHandle: 'out', target: 'step2_ipq' },
        { id: 'e_i3', source: 'step2_ipq', sourceHandle: 'out', target: 'xfm_summary' },
        { id: 'e_i3e', source: 'step2_ipq', sourceHandle: 'error', target: 'xfm_summary', label: '降级汇总' },
        { id: 'e_i4', source: 'xfm_summary', sourceHandle: 'out', target: 'art_report' },
      ],
    }),
  },
];

/** @deprecated Legacy alias preserved during Wave 17 migration (now contains all 4 official templates). */
export const STANDALONE_TEMPLATES_3: OfficialTemplateMeta[] = STANDALONE_TEMPLATES_4;

/** @deprecated Legacy alias preserved during Wave 16/17 test migration. */
export const STANDALONE_TEMPLATES_5: OfficialTemplateMeta[] = STANDALONE_TEMPLATES_4;

export function createStandaloneInitialWorkflows(): WorkflowDefinition[] {
  return [
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_4[2].definition)) as WorkflowDefinition),
      id: 'wf-cron-hourly',
      name: '每小时在役日志巡检',
      description: '规则预过滤（无异常免模型调用）→ AI 根因诊断 → 受控自愈',
      isOfficial: false,
      templateId: 'tpl-03-cron-patrol-heal',
      cronExpr: '0 * * * *',
      cronEnabled: true,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_4[0].definition)) as WorkflowDefinition),
      id: 'wf-tokyo-direct',
      name: '东京直连节点部署流',
      description: '①基础画像 → ②隐私验 IP → ③轻量探针 → ④纯 sing-box 双协议 → ⑤本机网卡隔离快测交付',
      isOfficial: false,
      templateId: 'tpl-01-deploy-speedtest',
      cronEnabled: false,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_4[1].definition)) as WorkflowDefinition),
      id: 'wf-batch-fleet',
      name: '多主机批量体检排行',
      description: '多机批量容器（先试跑 1 台）→ 横向指标排行榜',
      isOfficial: false,
      templateId: 'tpl-02-batch-audit-rank',
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'continue_on_error',
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
  ];
}

export function createStandaloneSampleRun(): RunDetail {
  const wf = createStandaloneInitialWorkflows()[1];
  const now = new Date().toISOString();
  return {
    id: 'run-108',
    workflowId: wf.id,
    workflowName: wf.name,
    triggerSource: 'manual',
    mode: 'serial',
    failPolicy: 'stop_on_error',
    status: 'passed',
    inputs: {
      targetHostId: 'jp-tokyo-01',
      anytlsPort: 10443,
      vlessPort: 11443,
      realityServer: 'www.apple.com',
      preferredNic: 'WLAN',
    },
    hostIds: ['jp-tokyo-01'],
    canaryHostId: 'jp-tokyo-01',
    definitionSnapshot: wf,
    resumable: true,
    nodeStates: {
      trg_form: { nodeId: 'trg_form', status: 'passed', durationMs: 10 },
      step1_facts: { nodeId: 'step1_facts', status: 'passed', durationMs: 320 },
      step2_ipq: { nodeId: 'step2_ipq', status: 'passed', durationMs: 1420 },
      app_deploy: { nodeId: 'app_deploy', status: 'passed', durationMs: 40 },
      step3_cfsm: { nodeId: 'step3_cfsm', status: 'passed', durationMs: 280 },
      step4_singbox: { nodeId: 'step4_singbox', status: 'passed', durationMs: 1680 },
      step5_speed: { nodeId: 'step5_speed', status: 'passed', durationMs: 1520 },
      br_quality: { nodeId: 'br_quality', status: 'passed', durationMs: 5 },
      art_deliver: { nodeId: 'art_deliver', status: 'passed', durationMs: 24 },
    },
    hostStates: {
      'jp-tokyo-01': {
        hostId: 'jp-tokyo-01',
        hostName: 'JP-Tokyo-01',
        stage: 'single',
        status: 'pass',
        zeroWrite: false,
        zeroTokens: true,
        durationMs: 5299,
        summary: '5-Step OK -> VLESS Vision 38ms / 185 Mbps on WLAN -> Artifacts delivered',
        startedAt: now,
        finishedAt: now,
      },
    },
    steps: [
      {
        id: 'step-108-singbox',
        runId: 'run-108',
        hostId: 'jp-tokyo-01',
        nodeId: 'step4_singbox',
        blockType: 'ssh.exec',
        status: 'pass',
        outPort: 'out',
        input: { hostRef: 'jp-tokyo-01', concurrencyKey: 'host:jp-tokyo-01' },
        output: {
          stdout: '{"version":"1.14.3","anytlsPort":10443,"vlessPort":11443,"recommendedPrimary":"vless","configVerified":true}',
          exitCode: 0,
          credential_ref: 'vault://ssh/demo_jp01',
        },
        logsText: '[20:17:09] ssh.exec host=jp-tokyo-01 exit=0 vault=vault://ssh/demo_jp01 secret=[REDACTED]',
        zeroWrite: false,
        durationMs: 1680,
        attempt: 1,
        startedAt: now,
        finishedAt: now,
      },
      {
        id: 'step-108-speed',
        runId: 'run-108',
        hostId: 'jp-tokyo-01',
        nodeId: 'step5_speed',
        blockType: 'local.exec',
        status: 'pass',
        outPort: 'out',
        input: { concurrencyKey: 'local-nic' },
        output: { rttMs: 38, downMbps: 185, exitCode: 0 },
        logsText: '[20:17:14] local.exec lock=local-nic nic=WLAN rttMs=38 downMbps=185 status=PASS',
        zeroWrite: true,
        durationMs: 1520,
        attempt: 1,
        startedAt: now,
        finishedAt: now,
      },
    ],
    artifacts: [
      {
        id: 'art-108-url',
        runId: 'run-108',
        kind: 'url_copy',
        title: '推荐主力节点配置地址 (VLESS Vision)',
        subtitle: '默认推荐 VLESS Vision，规避晚高峰单流抖动',
        value: 'vless://jp-tokyo-01@www.apple.com:11443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com',
        nodeId: 'art_deliver',
        createdAt: now,
      },
      {
        id: 'art-108-qr',
        runId: 'run-108',
        kind: 'qr',
        title: '客户端离线导入二维码',
        subtitle: '本机离线生成 SVG，不上传任何外部服务',
        value: 'vless://jp-tokyo-01@www.apple.com:11443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com',
        nodeId: 'art_deliver',
        createdAt: now,
      },
      {
        id: 'art-108-report',
        runId: 'run-108',
        kind: 'text_file',
        title: '五步上线与快测验收报告',
        subtitle: '完整交付摘要（含双协议端口与网卡自证）',
        filename: 'five-step-delivery-report.txt',
        value: 'Host=jp-tokyo-01\nVLESS=11443 (Primary)\nAnyTLS=10443\nSNI=www.apple.com\nSpeedtest=38ms / 185 Mbps (WLAN)',
        nodeId: 'art_deliver',
        createdAt: now,
      },
    ],
    summary: '5-Step PASS · 5.3s',
    zeroTokens: true,
    startedAt: now,
    finishedAt: now,
  };
}

export function validateWorkflowClient(def: WorkflowDefinition): ValidationReport {
  const normalized = normalizeWorkflowDefinition(def);
  const issues: ValidationIssue[] = [];
  if (!normalized.nodes || normalized.nodes.length === 0) {
    issues.push({ code: 'EMPTY_WORKFLOW', message: 'Workflow has no nodes' });
    return { valid: false, issues };
  }

  const nodeMap = new Map<string, WorkflowDefinition['nodes'][number]>();
  const triggers: string[] = [];
  for (const n of normalized.nodes) {
    if (!n.id.trim()) {
      issues.push({ code: 'EMPTY_NODE_ID', message: 'Node ID cannot be empty' });
      continue;
    }
    if (nodeMap.has(n.id)) {
      issues.push({ nodeId: n.id, code: 'DUPLICATE_NODE_ID', message: `Duplicate node ID ${n.id}` });
      continue;
    }
    nodeMap.set(n.id, n);
    if (n.type.startsWith('trigger.')) {
      triggers.push(n.id);
    }
  }
  if (triggers.length === 0) {
    issues.push({ code: 'MISSING_TRIGGER', message: 'Workflow needs at least one trigger node' });
  }

  const adj = new Map<string, string[]>();
  const indeg = new Map<string, number>();
  for (const id of nodeMap.keys()) {
    adj.set(id, []);
    indeg.set(id, 0);
  }
  for (const e of normalized.edges) {
    if (e.source === e.target) {
      issues.push({
        edgeId: e.id,
        nodeId: e.source,
        code: 'SELF_LOOP',
        message: `Self-loop on ${e.source} is not allowed`,
      });
      continue;
    }
    if (!nodeMap.has(e.source) || !nodeMap.has(e.target)) {
      issues.push({
        edgeId: e.id,
        code: 'UNKNOWN_ENDPOINT',
        message: `Unknown edge endpoint ${e.source} -> ${e.target}`,
      });
      continue;
    }
    adj.get(e.source)?.push(e.target);
    indeg.set(e.target, (indeg.get(e.target) ?? 0) + 1);
  }

  const q: string[] = [];
  for (const [id, d] of indeg.entries()) {
    if (d === 0) q.push(id);
  }
  const order: string[] = [];
  while (q.length > 0) {
    const cur = q.shift()!;
    order.push(cur);
    for (const nxt of adj.get(cur) ?? []) {
      const nd = (indeg.get(nxt) ?? 0) - 1;
      indeg.set(nxt, nd);
      if (nd === 0) q.push(nxt);
    }
  }
  if (order.length < nodeMap.size) {
    // Re-run Kahn's topological sort ignoring outgoing edges from bounded ai.step nodes
    // (`maxLoopIterations > 0`). If the cut graph still has a cycle, emit DAG_CYCLE.
    const cutAdj = new Map<string, string[]>();
    const cutIndeg = new Map<string, number>();
    for (const id of nodeMap.keys()) {
      cutAdj.set(id, []);
      cutIndeg.set(id, 0);
    }
    for (const e of normalized.edges) {
      if (e.source === e.target || !nodeMap.has(e.source) || !nodeMap.has(e.target)) continue;
      const srcNode = nodeMap.get(e.source);
      if (srcNode?.type === 'ai.step' && Number(srcNode.config?.maxLoopIterations ?? 0) > 0) {
        continue;
      }
      cutAdj.get(e.source)?.push(e.target);
      cutIndeg.set(e.target, (cutIndeg.get(e.target) ?? 0) + 1);
    }
    const cutQ: string[] = [];
    for (const [id, d] of cutIndeg.entries()) {
      if (d === 0) cutQ.push(id);
    }
    let cutVisited = 0;
    while (cutQ.length > 0) {
      const cur = cutQ.shift()!;
      cutVisited++;
      for (const nxt of cutAdj.get(cur) ?? []) {
        const nd = (cutIndeg.get(nxt) ?? 0) - 1;
        cutIndeg.set(nxt, nd);
        if (nd === 0) cutQ.push(nxt);
      }
    }
    if (cutVisited < nodeMap.size) {
      issues.push({ code: 'DAG_CYCLE', message: 'Cycle detected in workflow graph' });
    }
  }

  // Reachability check from triggers (children inside a reachable logic.batch container count as reachable)
  if (triggers.length > 0) {
    const seen = new Set<string>(triggers);
    const bfs = [...triggers];
    while (bfs.length > 0) {
      const cur = bfs.shift()!;
      for (const nxt of adj.get(cur) ?? []) {
        if (!seen.has(nxt)) {
          seen.add(nxt);
          bfs.push(nxt);
        }
      }
      const curNode = nodeMap.get(cur);
      if (curNode?.type === 'logic.batch') {
        for (const child of normalized.nodes) {
          if (child.parentId === cur && !seen.has(child.id)) {
            seen.add(child.id);
            bfs.push(child.id);
          }
        }
      }
    }
    for (const id of nodeMap.keys()) {
      if (!seen.has(id)) {
        issues.push({ nodeId: id, code: 'ORPHAN_NODE', message: `Disconnected orphan node ${id}` });
      }
    }
  }

  // Validate {{ }} expressions syntax & basic upstream references
  const builtinRoots = new Set([
    'inputs',
    'item',
    'steps',
    'config',
    'host',
    'slot',
    'trigger',
    '画像',
    '延迟',
    '欺诈',
    '解锁',
    '路由',
    '测速',
    '日志',
  ]);
  const isValidJsonLiteral = (raw: string): boolean => {
    const trimmed = raw.trim();
    if (!(trimmed.startsWith('{') && trimmed.endsWith('}')) && !(trimmed.startsWith('[') && trimmed.endsWith(']'))) {
      return false;
    }
    try {
      JSON.parse(trimmed);
      return true;
    } catch {
      return false;
    }
  };

  for (const n of normalized.nodes) {
    for (const [k, v] of Object.entries(n.config ?? {})) {
      if (typeof v !== 'string') continue;
      if (v.includes('{{') || v.includes('}}') || k === 'expression' || k === 'expr') {
        // Pure valid JSON literals (e.g. jsonSchemaHint ending in `}}`) are not unclosed template expressions
        if (!v.includes('{{') && k !== 'expression' && k !== 'expr' && isValidJsonLiteral(v)) {
          continue;
        }
        const matches = Array.from(v.matchAll(/\{\{([^{}]*)\}\}/g));
        const remainder = v.replace(/\{\{[^{}]*\}\}/g, '0');
        const hasStrayOpen = remainder.includes('{{');
        const hasStrayClose =
          remainder.includes('}}') &&
          (k === 'expression' || k === 'expr' || !isValidJsonLiteral(remainder));
        if (hasStrayOpen || hasStrayClose) {
          issues.push({
            nodeId: n.id,
            code: 'INVALID_EXPRESSION',
            message: `Unclosed {{ }} expression in ${n.id}.${k}`,
          });
          continue;
        }
        for (const m of matches) {
          const inner = m[1].trim();
          if (!inner) {
            issues.push({
              nodeId: n.id,
              code: 'INVALID_EXPRESSION',
              message: `Empty {{ }} expression in ${n.id}.${k}`,
            });
            continue;
          }
          const stripped = inner.replace(/"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/g, '""');
          const chainMatches = Array.from(
            stripped.matchAll(
              /(?<![.\w\u4E00-\u9FFF-])([a-zA-Z_\u4E00-\u9FFF][a-zA-Z0-9_\-\u4E00-\u9FFF]*)\.([a-zA-Z_\u4E00-\u9FFF][a-zA-Z0-9_\-\u4E00-\u9FFF]*)/g,
            ),
          );
          for (const cm of chainMatches) {
            const root = cm[1];
            const second = cm[2];
            if (root === 'steps') {
              if (!nodeMap.has(second)) {
                issues.push({
                  nodeId: n.id,
                  code: 'INVALID_EXPRESSION',
                  message: `Unknown upstream reference "steps.${second}" in ${n.id}`,
                });
              }
              continue;
            }
            if (!builtinRoots.has(root) && !nodeMap.has(root)) {
              issues.push({
                nodeId: n.id,
                code: 'INVALID_EXPRESSION',
                message: `Unknown upstream reference "${root}" in ${n.id}`,
              });
            }
          }
        }
      }
    }
  }

  return { valid: issues.length === 0, issues, order };
}
