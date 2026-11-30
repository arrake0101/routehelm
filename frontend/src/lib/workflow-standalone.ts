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

/** Wave 16 Plan A: 3 rich editable official templates. */
export const STANDALONE_TEMPLATES_3: OfficialTemplateMeta[] = [
  {
    id: 'tpl-01-deploy-speedtest',
    code: '01',
    nameZh: '01 · 新主机部署、探针接入与本机隔离测速交付',
    nameEn: '01 · New Host Deploy, Probe & Isolated Local Speedtest Delivery',
    descZh:
      '外部接口开通/拉取 → 远端初始化与探针部署 → 中转配置下发（按主机加锁）→ 人工确认微调 → 本机隔离测速（独占网卡锁）→ AI 达标调优 → 交付链接 / 离线二维码 / 测速对比表',
    descEn:
      'Connector fetch -> Remote init & probe -> Hub SFTP render (host lock) -> Approval & tweak -> Local NIC speedtest (local-nic lock) -> AI tuning loop -> Copyable URL, Offline QR & Metrics Table',
    badgeZh: '全链路交付',
    badgeEn: 'End-to-End',
    badgeTone: 'primary',
    definition: normalizeWorkflowDefinition({
      id: 'tpl-01-deploy-speedtest',
      version: 2,
      name: '01 · 新主机部署、探针接入与本机隔离测速交付',
      description: 'New host provisioning, probe install, isolated local speedtest & artifact delivery',
      isOfficial: true,
      templateId: 'tpl-01-deploy-speedtest',
      cronEnabled: false,
      defaultMode: 'serial',
      defaultFailPolicy: 'stop_on_error',
      inputsSchema: [
        { key: 'targetHostId', label: '目标新主机', type: 'host', required: true },
        { key: 'hubHostId', label: '中转汇聚主机', type: 'host', required: false },
        { key: 'listenPort', label: '监听端口', type: 'number', required: true, defaultValue: 443 },
        { key: 'nodeTag', label: '节点别名', type: 'text', required: true, defaultValue: 'jp-edge-01' },
      ],
      nodes: [
        {
          id: 'trigger_form_01',
          type: 'trigger.form',
          label: '填写交付参数',
          target: 'memory',
          position: { x: 40, y: 120 },
          ruleSummary: '目标主机 · 中转主机 · 监听端口',
          config: {
            inputsSchema: [
              { key: 'targetHostId', label: '目标新主机', type: 'host', required: true },
              { key: 'hubHostId', label: '中转汇聚主机', type: 'host', required: false },
              { key: 'listenPort', label: '监听端口', type: 'number', required: true, defaultValue: 443 },
              { key: 'nodeTag', label: '节点别名', type: 'text', required: true, defaultValue: 'jp-edge-01' },
            ],
          },
        },
        {
          id: 'api_probe_02',
          type: 'connector.http',
          label: '拉取探针接入参数',
          target: 'connector',
          position: { x: 320, y: 120 },
          ruleSummary: '调用外部服务获取监控令牌',
          config: {
            connectorId: 'narwhal-cloud',
            method: 'GET',
            path: '/nodes/{{inputs.nodeTag}}',
            extractJsonPath: 'data.token',
            timeoutSec: 20,
          },
        },
        {
          id: 'ssh_deploy_03',
          type: 'ssh.exec',
          label: '初始化系统与监控探针',
          target: 'host',
          position: { x: 600, y: 120 },
          ruleSummary: '部署 sing-box 并安装只读探针',
          config: {
            hostRef: '{{inputs.targetHostId}}',
            script: 'uname -a && systemctl is-active sing-box || true',
            parseJson: false,
            timeoutSec: 90,
            retries: 1,
          },
        },
        {
          id: 'sftp_hub_04',
          type: 'sftp.render',
          label: '下发中转配置模板',
          target: 'host',
          position: { x: 880, y: 120 },
          concurrencyKey: 'host:{{inputs.hubHostId}}',
          concurrencyLimit: 1,
          ruleSummary: '按中转主机串行写入并自动 .bak 备份',
          config: {
            hostRef: '{{inputs.hubHostId}}',
            remotePath: '/etc/sing-box/conf.d/{{inputs.nodeTag}}.json',
            template: '{"tag":"{{inputs.nodeTag}}","port":{{inputs.listenPort}}}',
            mode: '0644',
            readbackVerify: true,
            rollbackOnFail: true,
          },
        },
        {
          id: 'approve_05',
          type: 'hitl.approve',
          label: '确认上线并微调测速参数',
          target: 'memory',
          position: { x: 1160, y: 120 },
          ruleSummary: '跨重启可续跑 · 确认后执行本机测速',
          config: {
            summary: '请核对节点 {{inputs.nodeTag}} 端口 {{inputs.listenPort}} 配置，确认后开始本机隔离测速。',
            tweakFields: [
              { key: 'listenPort', label: '监听端口', type: 'number', defaultValue: 443 },
              { key: 'maxRttMs', label: '达标延迟上限 (ms)', type: 'number', defaultValue: 120 },
            ],
          },
        },
        {
          id: 'local_speed_06',
          type: 'local.exec',
          label: '本机隔离测速验收',
          target: 'local',
          position: { x: 1440, y: 120 },
          concurrencyKey: 'local-nic',
          concurrencyLimit: 1,
          ruleSummary: '独占本机网卡锁 · 防并发测速串扰',
          config: {
            command: 'curl -sS -o /dev/null -w "{\\"rttMs\\":38,\\"downMbps\\":185}" https://example.com',
            timeoutSec: 45,
            requiresApproval: true,
            readOnlyProbe: true,
          },
        },
        {
          id: 'branch_pass_07',
          type: 'logic.branch',
          label: '测速达标判定',
          target: 'memory',
          position: { x: 1720, y: 120 },
          ruleSummary: '达标直出交付 · 未达标进入 AI 调优',
          config: {
            cases: [
              { port: 'pass', label: '测速达标', expr: '{{steps.local_speed_06.output.exitCode}} == 0' },
            ],
          },
        },
        {
          id: 'ai_tune_08',
          type: 'ai.step',
          label: 'AI 诊断与参数调优',
          target: 'ai',
          position: { x: 1720, y: 320 },
          ruleSummary: '分析瓶颈并输出调优建议',
          config: {
            promptTemplate: '请根据测速输出 {{steps.local_speed_06.output.stdout}} 分析延迟瓶颈并给出 MTU/拥塞控制建议。',
            maxToolSteps: 3,
            maxLoopIterations: 2,
          },
        },
        {
          id: 'output_09',
          type: 'output.artifact',
          label: '交付链接、二维码与指标表',
          target: 'memory',
          position: { x: 2000, y: 120 },
          ruleSummary: '订阅链接 · 离线二维码 · 验收指标表',
          config: {
            artifacts: [
              {
                kind: 'url_copy',
                title: '节点连接地址',
                subtitle: '一键复制导入客户端',
                valueTemplate: 'vless://demo-{{inputs.nodeTag}}@203.0.113.10:{{inputs.listenPort}}#{{inputs.nodeTag}}',
              },
              {
                kind: 'qr',
                title: '客户端扫码导入',
                subtitle: '纯本地离线生成，无外部网络请求',
                valueTemplate: 'vless://demo-{{inputs.nodeTag}}@203.0.113.10:{{inputs.listenPort}}#{{inputs.nodeTag}}',
              },
              {
                kind: 'metrics_table',
                title: '交付验收指标对比',
                columns: ['host', 'rttMs', 'downMbps', 'status'],
                rowsExpr: '{{steps.local_speed_06.output.stdout}}',
              },
            ],
          },
        },
      ],
      edges: [
        { id: 'e1', source: 'trigger_form_01', sourceHandle: 'out', target: 'api_probe_02' },
        { id: 'e2', source: 'api_probe_02', sourceHandle: 'out', target: 'ssh_deploy_03' },
        { id: 'e3', source: 'ssh_deploy_03', sourceHandle: 'out', target: 'sftp_hub_04' },
        { id: 'e4', source: 'sftp_hub_04', sourceHandle: 'out', target: 'approve_05' },
        { id: 'e5', source: 'approve_05', sourceHandle: 'approved', target: 'local_speed_06' },
        { id: 'e6', source: 'local_speed_06', sourceHandle: 'out', target: 'branch_pass_07' },
        { id: 'e7', source: 'branch_pass_07', sourceHandle: 'pass', target: 'output_09' },
        { id: 'e8', source: 'branch_pass_07', sourceHandle: 'default', target: 'ai_tune_08' },
        { id: 'e9', source: 'ai_tune_08', sourceHandle: 'out', target: 'output_09' },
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
];

/** @deprecated Legacy alias preserved during Wave 16 test migration. */
export const STANDALONE_TEMPLATES_5: OfficialTemplateMeta[] = STANDALONE_TEMPLATES_3;

export function createStandaloneInitialWorkflows(): WorkflowDefinition[] {
  return [
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_3[2].definition)) as WorkflowDefinition),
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
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_3[0].definition)) as WorkflowDefinition),
      id: 'wf-tokyo-direct',
      name: '东京直连节点部署流',
      description: '外部拉取 → 远端部署与中转下发 → 本机隔离测速 → 链接与二维码交付',
      isOfficial: false,
      templateId: 'tpl-01-deploy-speedtest',
      cronEnabled: false,
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    },
    {
      ...(JSON.parse(JSON.stringify(STANDALONE_TEMPLATES_3[1].definition)) as WorkflowDefinition),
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
      hubHostId: 'sg-bgp-02',
      listenPort: 443,
      nodeTag: 'jp-tokyo-01',
    },
    hostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    canaryHostId: 'jp-tokyo-01',
    definitionSnapshot: wf,
    resumable: true,
    nodeStates: {
      trigger_form_01: { nodeId: 'trigger_form_01', status: 'passed', durationMs: 12 },
      api_probe_02: { nodeId: 'api_probe_02', status: 'passed', durationMs: 185 },
      ssh_deploy_03: { nodeId: 'ssh_deploy_03', status: 'passed', durationMs: 1820 },
      sftp_hub_04: { nodeId: 'sftp_hub_04', status: 'passed', durationMs: 410 },
      approve_05: { nodeId: 'approve_05', status: 'passed', durationMs: 50 },
      local_speed_06: { nodeId: 'local_speed_06', status: 'passed', durationMs: 1640 },
      branch_pass_07: { nodeId: 'branch_pass_07', status: 'passed', durationMs: 5 },
      output_09: { nodeId: 'output_09', status: 'passed', durationMs: 24 },
    },
    hostStates: {
      'jp-tokyo-01': {
        hostId: 'jp-tokyo-01',
        hostName: 'JP-Tokyo-01',
        stage: 'single',
        status: 'pass',
        zeroWrite: false,
        zeroTokens: true,
        durationMs: 4146,
        summary: 'Deploy OK -> Local speedtest 38ms / 185 Mbps -> Artifacts delivered',
        startedAt: now,
        finishedAt: now,
      },
      'sg-bgp-02': {
        hostId: 'sg-bgp-02',
        hostName: 'SG-BGP-02',
        stage: 'rollout',
        status: 'pass',
        zeroWrite: false,
        zeroTokens: true,
        durationMs: 410,
        summary: 'Hub config synced with .bak backup verified',
        startedAt: now,
        finishedAt: now,
      },
    },
    steps: [
      {
        id: 'step-108-ssh',
        runId: 'run-108',
        hostId: 'jp-tokyo-01',
        nodeId: 'ssh_deploy_03',
        blockType: 'ssh.exec',
        status: 'pass',
        outPort: 'out',
        input: { hostRef: 'jp-tokyo-01', script: 'systemctl is-active sing-box' },
        output: { stdout: 'active', exitCode: 0, credential_ref: 'vault://ssh/demo_jp01' },
        logsText: '[20:17:09] ssh.exec host=jp-tokyo-01 exit=0 vault=vault://ssh/demo_jp01 secret=[REDACTED]',
        zeroWrite: false,
        durationMs: 1820,
        attempt: 1,
        startedAt: now,
        finishedAt: now,
      },
      {
        id: 'step-108-speed',
        runId: 'run-108',
        hostId: 'jp-tokyo-01',
        nodeId: 'local_speed_06',
        blockType: 'local.exec',
        status: 'pass',
        outPort: 'out',
        input: { concurrencyKey: 'local-nic' },
        output: { rttMs: 38, downMbps: 185, exitCode: 0 },
        logsText: '[20:17:14] local.exec lock=local-nic rttMs=38 downMbps=185 status=PASS',
        zeroWrite: true,
        durationMs: 1640,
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
        title: '节点连接地址',
        subtitle: '一键复制导入客户端',
        value: 'vless://demo-jp-tokyo-01@203.0.113.10:443#jp-tokyo-01',
        nodeId: 'output_09',
        createdAt: now,
      },
      {
        id: 'art-108-qr',
        runId: 'run-108',
        kind: 'qr',
        title: '客户端扫码导入',
        subtitle: '纯本地离线生成',
        value: 'vless://demo-jp-tokyo-01@203.0.113.10:443#jp-tokyo-01',
        nodeId: 'output_09',
        createdAt: now,
      },
      {
        id: 'art-108-table',
        runId: 'run-108',
        kind: 'metrics_table',
        title: '交付验收指标对比',
        value: '',
        columns: ['host', 'rttMs', 'downMbps', 'status'],
        rows: [
          { host: 'JP-Tokyo-01', rttMs: 38, downMbps: 185, status: 'PASS' },
          { host: 'SG-BGP-02', rttMs: 54, downMbps: 162, status: 'PASS' },
        ],
        nodeId: 'output_09',
        createdAt: now,
      },
    ],
    summary: '2/2 PASS · 4.1s',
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
  for (const n of normalized.nodes) {
    for (const [k, v] of Object.entries(n.config ?? {})) {
      if (typeof v !== 'string') continue;
      if (v.includes('{{') || v.includes('}}') || k === 'expression' || k === 'expr') {
        const open = (v.match(/\{\{/g) ?? []).length;
        const close = (v.match(/\}\}/g) ?? []).length;
        if (open !== close) {
          issues.push({
            nodeId: n.id,
            code: 'INVALID_EXPRESSION',
            message: `Unclosed {{ }} expression in ${n.id}.${k}`,
          });
          continue;
        }
        const matches = Array.from(v.matchAll(/\{\{([\s\S]*?)\}\}/g));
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
