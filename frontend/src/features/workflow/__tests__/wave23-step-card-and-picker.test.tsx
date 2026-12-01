import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ExecutionModal } from '@/features/workflow/ExecutionModal';
import { InlineStepPicker } from '@/features/workflow/InlineStepPicker';
import { StepDetailModal } from '@/features/workflow/StepDetailModal';
import { createStepFromOfficialOrCustom } from '@/features/workflow/runbookAdapter';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import type { TerminalSnippet } from '@/lib/settings-schema';
import {
  ATOMIC_BLOCKS,
  type CustomNodeDef,
  type GenerateStepDraft,
  type ResolvedHostTarget,
  type RunDetail,
  type StepExecutionPlan,
  type TestStepResult,
  type WorkflowDefinition,
  type WorkflowNode,
} from '@/lib/workflow-types';
import {
  STANDALONE_TEMPLATES_3,
  standaloneListCustomNodes,
} from '@/lib/workflow-standalone';

function assertStrictAsciiMono(container: HTMLElement): void {
  for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
    const text = el.textContent || '';
    expect(hasCjk(text)).toBe(false);
    expect(/[^\x00-\x7f]/.test(text)).toBe(false);
  }
}

const MOCK_HOSTS: HostRecord[] = [
  {
    id: 'jp-tokyo-01',
    name: 'JP-Tokyo-01',
    host: '203.0.113.42',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/demo_jp',
    hostKeyFp: '',
    tagsJson: '["jp","edge"]',
    role: 'direct',
    provider: 'DemoCloud',
    region: 'JP-NRT',
    expireDate: '',
    monthlyBwGb: 1000,
    usedBwGb: 100,
    status: 'online',
    lastRttMs: 38,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '',
    updatedAt: '',
  },
  {
    id: 'sg-edge-02',
    name: 'SG-Edge-02',
    host: '198.51.100.22',
    port: 2222,
    username: 'ubuntu',
    credRef: 'vault://ssh/demo_sg',
    hostKeyFp: '',
    tagsJson: '["sg","relay"]',
    role: 'relay',
    provider: 'DemoCloud',
    region: 'SG-SIN',
    expireDate: '',
    monthlyBwGb: 2000,
    usedBwGb: 200,
    status: 'online',
    lastRttMs: 54,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '',
    updatedAt: '',
  },
];

const RESOLVED_HOSTS: ResolvedHostTarget[] = [
  {
    id: 'jp-tokyo-01',
    name: 'JP-Tokyo-01',
    address: '203.0.113.42:22',
    sshRouteMode: 'system',
    region: 'JP-NRT',
    status: 'online',
    inherited: true,
  },
  {
    id: 'sg-edge-02',
    name: 'SG-Edge-02',
    address: '198.51.100.22:2222',
    sshRouteMode: 'system',
    region: 'SG-SIN',
    status: 'online',
    inherited: true,
  },
];

const MOCK_SNIPPETS: TerminalSnippet[] = [
  {
    id: 'snip-ports-check',
    label: '检查端口监听',
    command: 'ss -tulnp | grep -E "443|11443"',
    category: 'network',
    autoRun: false,
  },
];

describe('Wave 25 Track 4: Modal E InlineStepPicker, Modal B StepDetailModal & Modal D ExecutionModal', () => {
  const officialNodes = standaloneListCustomNodes();
  const sampleFavorite: CustomNodeDef = {
    id: 'fav_custom_diag',
    version: 1,
    name: '自定义网卡诊断',
    nameEn: 'Custom NIC Check',
    description: '检查 BBR 与内核参数',
    category: 'remote',
    origin: 'user',
    riskLevel: 'read_only',
    defaultTarget: 'host',
    inputs: [],
    runner: {
      kind: 'script_remote',
      source: {
        kind: 'inline',
        inlineScript: 'sysctl net.ipv4.tcp_congestion_control',
        interpreter: 'sh',
      },
      timeoutSec: 30,
    },
    outputs: [{ key: 'stdout', label: '输出', type: 'string', extractor: 'stdout' }],
  };

  const otherWorkflow: WorkflowDefinition = STANDALONE_TEMPLATES_3[0].definition;
  const baseWorkflow: WorkflowDefinition = {
    id: 'wf-wave25-playbook',
    version: 2,
    name: '多机巡检与部署',
    isOfficial: false,
    cronEnabled: false,
    defaultMode: 'canary',
    defaultFailPolicy: 'stop_on_error',
    targetHostIds: ['jp-tokyo-01', 'sg-edge-02'],
    batchFirstGuard: true,
    nodes: [],
    edges: [],
  };

  it('InlineStepPicker (Modal E) renders top AI 1-sentence box + 3 presets, 2 clean groups incl. first-class AI Judge, reuse footer, and local drop', async () => {
    const inserted: WorkflowNode[] = [];
    const onDeleteFavorite = vi.fn().mockResolvedValue(undefined);
    const onGenerateStepFromPrompt = vi.fn().mockResolvedValue({
      node: {
        id: 'ssh_gen_logs',
        type: 'ssh.exec',
        label: '清理 7 天前日志并检查磁盘',
        target: 'host',
        position: { x: 0, y: 0 },
        ruleSummary: '回收 7 天前 systemd 日志并汇报磁盘余量',
        config: { script: 'journalctl --vacuum-time=7d && df -h /', requiresApproval: true },
      },
      summary: '回收 7 天前 systemd 日志并汇报磁盘余量',
      riskLevel: 'write_confirm',
      explanation: '回收 7 天前 systemd 日志并汇报磁盘余量',
      command: 'journalctl --vacuum-time=7d && df -h /',
    } satisfies GenerateStepDraft);

    const { container } = render(
      <InlineStepPicker
        locale="zh-CN"
        blocks={ATOMIC_BLOCKS}
        customNodes={[...officialNodes, sampleFavorite]}
        allWorkflows={[baseWorkflow, otherWorkflow]}
        currentWorkflowId={baseWorkflow.id}
        targetHostId="jp-tokyo-01"
        onInsertNode={(n) => inserted.push(n)}
        onDeleteFavorite={onDeleteFavorite}
        onGenerateStepFromPrompt={onGenerateStepFromPrompt}
      />,
    );

    const trigger = screen.getByTestId('inline-step-picker-trigger');
    fireEvent.click(trigger);
    await screen.findByTestId('add-step-modal');

    // Top AI 1-sentence box + 3 preset pills + 2 ultra-clean groups
    expect(screen.getByTestId('add-step-ai-box')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-ai-preset-0')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-ai-preset-1')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-ai-preset-2')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-builtin')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-ai-custom')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-atomic-ai.step')).toBeInTheDocument();

    // Generate step directly from AI 1-sentence input
    fireEvent.change(screen.getByTestId('inline-picker-ai-input'), {
      target: { value: '清理 7 天前系统日志' },
    });
    fireEvent.click(screen.getByTestId('inline-picker-ai-btn'));
    await waitFor(() => expect(onGenerateStepFromPrompt).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(inserted).toHaveLength(1));
    expect(inserted[0].type).toBe('ssh.exec');
    expect(inserted[0].label).toBe('清理 7 天前日志并检查磁盘');

    // Reopen and insert first-class AI Judge step (defaults stopOnFalse=true)
    fireEvent.click(trigger);
    await screen.findByTestId('add-step-modal');
    fireEvent.click(screen.getByTestId('inline-picker-atomic-ai.step'));
    expect(inserted).toHaveLength(2);
    expect(inserted[1].type).toBe('ai.step');
    expect(inserted[1].config.stopOnFalse).toBe(true);

    // Reopen and insert official preset + verify favorites delete & subflow reuse
    fireEvent.click(trigger);
    await screen.findByTestId('add-step-modal');
    fireEvent.click(screen.getByTestId('inline-picker-reuse-fav-btn'));
    fireEvent.click(screen.getByTestId(`inline-picker-delete-fav-${sampleFavorite.id}`));
    await waitFor(() => expect(onDeleteFavorite).toHaveBeenCalledWith(sampleFavorite.id));

    fireEvent.click(screen.getByTestId('inline-picker-reuse-subflow-btn'));
    fireEvent.click(screen.getByTestId(`inline-picker-subflow-${otherWorkflow.id}`));
    expect(inserted).toHaveLength(3);
    expect(inserted[2].inlineDef?.runner.kind).toBe('subflow');

    // Drag-and-drop local script onto trigger generates local_file step directly
    fireEvent.drop(trigger, {
      dataTransfer: {
        files: [{ name: 'deploy-singbox.sh', path: '/opt/scripts/deploy-singbox.sh' }],
        getData: () => '',
      },
    });
    expect(inserted).toHaveLength(4);
    expect(inserted[3].inlineDef?.runner.source?.kind).toBe('local_file');
    expect(inserted[3].inlineDef?.runner.source?.localPath).toBe('/opt/scripts/deploy-singbox.sh');

    assertStrictAsciiMono(container);
  });

  it('StepDetailModal (Modal B) keeps raw command collapsed by default, supports 4 custom tabs, AI stopOnFalse toggle, sample host switching, and failure policy', async () => {
    const sshNode: WorkflowNode = {
      id: 'step_ssh_1',
      type: 'ssh.exec',
      label: '清理系统日志',
      target: 'host',
      position: { x: 0, y: 0 },
      ruleSummary: '清理 7 天前日志并检查磁盘剩余',
      config: { script: 'journalctl --vacuum-time=7d && df -h /' },
      policy: { onFail: 'stop', retries: 0 },
    };
    const wfWithStep: WorkflowDefinition = { ...baseWorkflow, nodes: [sshNode] };
    const patches: Partial<WorkflowNode>[] = [];
    const onChangeSampleHostId = vi.fn();
    const onTestStep = vi.fn();
    const onOpenChange = vi.fn();
    const onGenerateStepFromPrompt = vi.fn().mockResolvedValue({
      node: {
        id: 'gen_1',
        type: 'ssh.exec',
        label: '开启 BBR 调优',
        target: 'host',
        position: { x: 0, y: 0 },
        config: { script: 'sysctl -w net.ipv4.tcp_congestion_control=bbr' },
      },
      summary: '开启 BBR 拥塞控制',
      riskLevel: 'write_confirm',
      explanation: '写入 sysctl 配置并启用 BBR',
      command: 'sysctl -w net.ipv4.tcp_congestion_control=bbr',
    } satisfies GenerateStepDraft);

    const mockPlan: StepExecutionPlan = {
      nodeId: sshNode.id,
      targetKind: 'host',
      resolvedHosts: RESOLVED_HOSTS,
      actionSummary: '在 JP-Tokyo-01 上回收 7 天前系统日志并查看根目录磁盘余量',
      exactContentKind: 'shell_script',
      exactContent: 'journalctl --vacuum-time=7d && df -h /',
      contentLang: 'sh',
      targetPath: '/opt/运维脚本/config.json',
      riskLevel: 'write_confirm',
      requiresApproval: true,
      engineMode: 'custom_script',
    };

    const { rerender } = render(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        workflow={wfWithStep}
        node={sshNode}
        stepIndex={0}
        totalCount={2}
        canMoveUp={false}
        canMoveDown={true}
        hosts={MOCK_HOSTS}
        playbookResolvedHosts={RESOLVED_HOSTS}
        terminalSnippets={MOCK_SNIPPETS}
        plan={mockPlan}
        sampleHostId="jp-tokyo-01"
        onChangeSampleHostId={onChangeSampleHostId}
        onUpdateNode={(p) => patches.push(p)}
        onDeleteNode={vi.fn()}
        onMoveUp={vi.fn()}
        onMoveDown={vi.fn()}
        onTestStep={onTestStep}
        onGenerateStepFromPrompt={onGenerateStepFromPrompt}
      />,
    );

    const modal = await screen.findByTestId('step-detail-modal');
    expect(modal).toBeInTheDocument();

    // Plain-language summary visible; raw command COLLAPSED by default!
    expect(screen.getByTestId('step-modal-plain-summary').textContent).toContain('回收 7 天前系统日志');
    expect(screen.queryByTestId('step-modal-raw-cmd-panel')).not.toBeInTheDocument();

    // Click "查看底层真实命令" -> expands raw scrubbed command (and renders CJK targetPath without [non-ascii-redacted] or .mono leakage!)
    fireEvent.click(screen.getByTestId('step-modal-toggle-raw-cmd'));
    const rawCmdPanel = screen.getByTestId('step-modal-raw-cmd-panel');
    expect(rawCmdPanel).toBeInTheDocument();
    expect(rawCmdPanel.textContent).toContain('/opt/运维脚本/config.json');
    expect(rawCmdPanel.textContent).not.toContain('[non-ascii-redacted]');
    expect(screen.getByTestId('step-modal-raw-cmd-code').textContent).toContain('journalctl --vacuum-time=7d');

    // Multi-host sample preview dropdown is rendered
    expect(screen.getByTestId('step-modal-sample-host-select')).toBeInTheDocument();

    // Custom host action 4 progressive tabs: AI [default] -> Snippet -> Local -> Manual
    expect(screen.getByTestId('step-modal-ai-prompt-input')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-ai-preset-2'));
    await waitFor(() => expect(onGenerateStepFromPrompt).toHaveBeenCalledTimes(1));

    // Terminal Snippets tab imports saved snippet
    fireEvent.click(screen.getByTestId('step-modal-tab-snippet'));
    fireEvent.click(screen.getByTestId('step-modal-snippet-snip-ports-check'));
    expect(patches.some((p) => p.label === '检查端口监听')).toBe(true);

    // Local Script tab & Manual Edit tab accessible
    fireEvent.click(screen.getByTestId('step-modal-tab-local'));
    expect(screen.getByTestId('step-modal-local-pane')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-tab-manual'));
    expect(screen.getByTestId('step-modal-manual-script')).toBeInTheDocument();

    // Test This Step button triggers onTestStep & closes modal
    fireEvent.click(screen.getByTestId('step-modal-test-btn'));
    expect(onTestStep).toHaveBeenCalledWith(sshNode, { targetHostId: 'jp-tokyo-01' });
    expect(onOpenChange).toHaveBeenCalledWith(false);
    assertStrictAsciiMono(modal);

    // AI Judge step renders plain prompt + stopOnFalse switch
    const aiNode: WorkflowNode = {
      id: 'step_ai_judge',
      type: 'ai.step',
      label: 'AI 汇总巡检并判定',
      target: 'ai',
      position: { x: 0, y: 0 },
      config: { promptTemplate: '若磁盘低于 80% 则提前结束', stopOnFalse: false },
    };
    const aiPatches: Partial<WorkflowNode>[] = [];
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={{ ...baseWorkflow, nodes: [aiNode] }}
        node={aiNode}
        stepIndex={0}
        totalCount={1}
        hosts={MOCK_HOSTS}
        onUpdateNode={(p) => aiPatches.push(p)}
        onDeleteNode={vi.fn()}
      />,
    );
    expect(screen.getByTestId('step-modal-ai-judge-prompt')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-ai-stop-toggle'));
    expect(aiPatches.some((p) => p.config?.stopOnFalse === true)).toBe(true);

    // Official preset renders clean en-US inputs without Chinese leakage
    const officialStep = createStepFromOfficialOrCustom(officialNodes[3] ?? officialNodes[0], {
      locale: 'en-US',
    });
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={vi.fn()}
        locale="en-US"
        workflow={{ ...baseWorkflow, nodes: [officialStep] }}
        node={officialStep}
        stepIndex={0}
        totalCount={1}
        hosts={MOCK_HOSTS}
        customNodes={officialNodes}
        onUpdateNode={vi.fn()}
        onDeleteNode={vi.fn()}
      />,
    );
    const enModal = screen.getByTestId('step-detail-modal');
    assertStrictAsciiMono(enModal);
  });

  it('ExecutionModal (Modal D) unifies multi-host retry-failed-hosts, BatchFirstGuard approval, AI early stop, failed-step Agent rescue, offline QR artifact, and single-step test', async () => {
    const step1: WorkflowNode = {
      id: 'st_facts',
      type: 'ssh.exec',
      label: '采集系统状态',
      target: 'host',
      position: { x: 0, y: 0 },
      config: { script: 'df -h /' },
    };
    const step2: WorkflowNode = {
      id: 'st_deploy',
      type: 'ssh.exec',
      label: '部署双协议栈',
      target: 'host',
      position: { x: 0, y: 0 },
      config: { script: 'sing-box check' },
    };
    const wf: WorkflowDefinition = { ...baseWorkflow, nodes: [step1, step2] };

    const partialFailedRun: RunDetail = {
      id: 'run_w25_01',
      workflowId: wf.id,
      workflowName: wf.name,
      triggerSource: 'manual',
      mode: 'canary',
      failPolicy: 'continue_on_error',
      status: 'partial',
      hostIds: ['jp-tokyo-01', 'sg-edge-02'],
      failedHostIds: ['sg-edge-02'],
      canaryHostId: 'jp-tokyo-01',
      pendingApproval: {
        approvalId: 'appr_batch_1',
        runId: 'run_w25_01',
        workflowId: wf.id,
        nodeId: 'st_deploy',
        nodeLabel: '部署双协议栈',
        kind: 'logic.batch',
        summary: '第 1 台（JP-Tokyo-01）已验证通过，确认放行其余 1 台',
        status: 'pending',
      },
      definitionSnapshot: wf,
      hostStates: {
        'jp-tokyo-01': {
          hostId: 'jp-tokyo-01',
          hostName: 'JP-Tokyo-01',
          stage: 'st_deploy',
          status: 'passed',
          zeroWrite: false,
          zeroTokens: true,
          durationMs: 820,
        },
        'sg-edge-02': {
          hostId: 'sg-edge-02',
          hostName: 'SG-Edge-02',
          stage: 'st_deploy',
          status: 'failed',
          zeroWrite: false,
          zeroTokens: true,
          durationMs: 1200,
          error: 'port 11443 address already in use',
        },
      },
      nodeStates: {
        st_facts: { nodeId: 'st_facts', status: 'passed', durationMs: 320, summary: '磁盘 41%' },
        st_deploy: {
          nodeId: 'st_deploy',
          status: 'failed',
          durationMs: 1200,
          error: 'port 11443 address already in use',
        },
      },
      steps: [
        {
          id: 'log_1',
          runId: 'run_w25_01',
          hostId: 'jp-tokyo-01',
          nodeId: 'st_deploy',
          blockType: 'ssh.exec',
          status: 'failed',
          outPort: 'error',
          input: {},
          output: { exitCode: 1, port: 11443 },
          logsText: '[stderr] listen tcp :11443: address already in use',
          errorText: 'port 11443 address already in use',
          zeroWrite: false,
          durationMs: 1200,
          attempt: 1,
          startedAt: '2026-12-02T01:00:00Z',
          finishedAt: '2026-12-02T01:00:01Z',
        },
      ],
      artifacts: [
        {
          id: 'art_qr_w25',
          kind: 'qr',
          title: '客户端离线导入二维码',
          value: 'vless://uuid-demo@203.0.113.42:11443#JP-Tokyo-01',
          nodeId: 'st_deploy',
          createdAt: '2026-12-02T01:00:01Z',
        },
      ],
      summary: '1 台通过，1 台失败',
      zeroTokens: true,
      startedAt: '2026-12-02T01:00:00Z',
      finishedAt: '2026-12-02T01:00:01Z',
    };

    const onRetryFailedHosts = vi.fn().mockResolvedValue(undefined);
    const onResolveApproval = vi.fn().mockResolvedValue(undefined);
    const onRerunFromNode = vi.fn().mockResolvedValue(undefined);
    const onAskAgentRescue = vi.fn();

    const { rerender } = render(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={wf}
        hosts={MOCK_HOSTS}
        runDetail={partialFailedRun}
        recentRuns={[partialFailedRun]}
        onSelectRun={vi.fn()}
        onRetryFailedHosts={onRetryFailedHosts}
        onResolveApproval={onResolveApproval}
        onRerunFromNode={onRerunFromNode}
        onAskAgentRescue={onAskAgentRescue}
      />,
    );

    const modal = await screen.findByTestId('execution-modal');
    expect(screen.getByTestId('exec-modal-history-select')).toBeInTheDocument();

    // BatchFirstGuard approval banner approves cleanly
    expect(screen.getByTestId('exec-modal-approval-banner')).toHaveAttribute(
      'data-approval-kind',
      'batch_first_guard',
    );
    fireEvent.click(screen.getByTestId('exec-modal-approval-approve-btn'));
    await waitFor(() =>
      expect(onResolveApproval).toHaveBeenCalledWith(
        expect.objectContaining({ runId: 'run_w25_01', approvalId: 'appr_batch_1', approve: true }),
      ),
    );

    // Multi-host isolated matrix + 1-click "仅重跑失败的 1 台"
    expect(screen.getByTestId('exec-modal-host-matrix')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('exec-modal-retry-failed-hosts-btn'));
    await waitFor(() => expect(onRetryFailedHosts).toHaveBeenCalledWith('run_w25_01'));

    // Offline SVG QR renders with data:image/svg+xml (zero external CDN)
    const qrImg = await screen.findByTestId('exec-artifact-qr-img-art_qr_w25');
    expect(qrImg.getAttribute('src')).toContain('data:image/svg+xml');

    // Failed-step recovery buttons
    fireEvent.click(screen.getByTestId('exec-modal-rerun-from-node-btn'));
    expect(onRerunFromNode).toHaveBeenCalledWith('run_w25_01', 'st_deploy');
    fireEvent.click(screen.getByTestId('exec-modal-rescue-agent-btn'));
    expect(onAskAgentRescue).toHaveBeenCalledWith(
      expect.objectContaining({ workflowId: wf.id, nodeId: 'st_deploy' }),
    );

    // Logs tab renders scrubbed logs cleanly
    fireEvent.click(screen.getByTestId('exec-modal-tab-logs'));
    expect(screen.getByTestId('exec-modal-logs-content').textContent).toContain('address already in use');
    assertStrictAsciiMono(modal);

    // AI early stop run state
    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={wf}
        hosts={MOCK_HOSTS}
        runDetail={{
          ...partialFailedRun,
          status: 'passed',
          stoppedEarlyByAi: true,
          pendingApproval: undefined,
          failedHostIds: [],
          nodeStates: {
            st_facts: { nodeId: 'st_facts', status: 'passed', durationMs: 200 },
            st_deploy: { nodeId: 'st_deploy', status: 'skipped' },
          },
        }}
      />,
    );
    expect(screen.getByTestId('exec-modal-ai-early-stop-banner')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-status-badge').textContent).toContain('AI 判定提前结束');

    // Single-Step Test mode works seamlessly
    const testResult: TestStepResult = {
      runId: 'test_step_1',
      nodeId: step1.id,
      status: 'completed',
      durationMs: 185,
      output: { diskUsagePct: 41 },
      outputKeys: ['diskUsagePct'],
      logsExcerpt: 'Filesystem / 41% used',
    };
    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={wf}
        hosts={MOCK_HOSTS}
        runDetail={null}
        testStepNode={step1}
        testStepResult={testResult}
      />,
    );
    expect(screen.getByTestId('exec-modal-step-st_facts')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-status-badge').textContent).toContain('试跑通过');
    assertStrictAsciiMono(screen.getByTestId('execution-modal'));
  });

  it('Wave 26: StepDetailModal renders Step 5 PreFlightChecks, ConfirmDialog-gated 3-choice remediation, and Step 2/4-only Stop-Loss Gate', async () => {
    const customNodes = standaloneListCustomNodes();
    const tpl01 = STANDALONE_TEMPLATES_3.find((t) => t.id === 'tpl-01-deploy-speedtest')!.definition;
    const step1 = tpl01.nodes.find((n) => n.id === 'step1_facts')!;
    const step2 = tpl01.nodes.find((n) => n.id === 'step2_ipq')!;
    const step4 = tpl01.nodes.find((n) => n.id === 'step4_speed')!;
    const step5 = tpl01.nodes.find((n) => n.id === 'step5_cfsm')!;

    const unreadyPlan: StepExecutionPlan = {
      nodeId: step5.id,
      targetKind: 'host',
      resolvedHosts: [RESOLVED_HOSTS[0]],
      actionSummary: '部署轻量探针到 JP-Tokyo-01',
      exactContentKind: 'shell_script',
      exactContent: 'curl -fsSL https://example.invalid/install.sh | sh',
      contentLang: 'bash',
      riskLevel: 'write_confirm',
      requiresApproval: true,
      engineMode: 'native_probe_install',
      probeHubUnready: true,
      probeFallbackEligible: true,
      probeFallbackHostId: 'jp-tokyo-01',
      preFlightChecks: [
        {
          key: 'probe_hub',
          scope: 'server',
          status: 'blocked',
          title: '探针中枢配置与连通状态',
          detail: '尚未配置可用探针中枢',
          remediation: '请配置探针中枢或初始化兜底中枢',
        },
        {
          key: 'target_arch',
          scope: 'target',
          status: 'ready',
          title: '目标主机架构与初始化系统',
          detail: 'linux/amd64 · systemd 就绪',
        },
        {
          key: 'target_dns',
          scope: 'target',
          status: 'warn',
          title: '目标主机出站与时钟检查',
          detail: '建议确认防火墙放行 HTTPS 出站',
        },
      ],
    };

    const onOpenChange = vi.fn();
    const onUpdateNode = vi.fn();
    const onOpenProbeHubSettings = vi.fn();
    const onInitFallbackProbeHub = vi.fn().mockResolvedValue(undefined);
    const onSkipProbeIfUnready = vi.fn();

    const { rerender } = render(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        workflow={tpl01}
        node={step5}
        stepIndex={4}
        totalCount={6}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        plan={unreadyPlan}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onOpenProbeHubSettings={onOpenProbeHubSettings}
        onInitFallbackProbeHub={onInitFallbackProbeHub}
        onSkipProbeIfUnready={onSkipProbeIfUnready}
      />,
    );

    const modal = screen.getByTestId('step-detail-modal');
    expect(screen.getByTestId('step-modal-preflight-card')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-preflight-server-group')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-preflight-target-group')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-preflight-item-probe_hub')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-preflight-item-target_arch')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-preflight-item-target_dns')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-probe-unready-actions')).toBeInTheDocument();
    // Stop-loss bar MUST NOT clutter Step 5
    expect(screen.queryByTestId('step-modal-stoploss-bar')).toBeNull();
    // Zero raw i18n keys
    expect(modal.textContent).not.toContain('workflow.preflight.');
    assertStrictAsciiMono(modal);

    // Choice 2: Initialize fallback hub MUST open ConfirmDialog first (not immediately invoke callback)
    fireEvent.click(screen.getByTestId('step-modal-probe-init-fallback-btn'));
    expect(onInitFallbackProbeHub).not.toHaveBeenCalled();
    expect(screen.getByTestId('step-modal-fallback-hub-confirm')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-fallback-hub-confirm').textContent).toContain('JP-Tokyo-01');
    fireEvent.click(screen.getByTestId('step-modal-fallback-hub-confirm-confirm'));
    await waitFor(() => {
      expect(onInitFallbackProbeHub).toHaveBeenCalledWith('jp-tokyo-01');
    });
    await waitFor(() => {
      expect(screen.getByTestId('step-modal-fallback-ready-notice')).toBeInTheDocument();
    });

    // Choice 3: Explicit skip sets skipProbeIfUnready on config + invokes onSkipProbeIfUnready
    fireEvent.click(screen.getByTestId('step-modal-probe-skip-btn'));
    expect(onUpdateNode).toHaveBeenCalledWith(
      expect.objectContaining({
        config: expect.objectContaining({
          skipProbeIfUnready: true,
        }),
      }),
    );
    expect(onSkipProbeIfUnready).toHaveBeenCalledWith('step5_cfsm');

    // Choice 1: Go to Probe Hub settings
    fireEvent.click(screen.getByTestId('step-modal-probe-goto-settings-btn'));
    expect(onOpenProbeHubSettings).toHaveBeenCalledTimes(1);

    // NAT host (probeFallbackEligible: false) MUST hide Choice 2 fallback button
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="en-US"
        workflow={tpl01}
        node={step5}
        stepIndex={4}
        totalCount={6}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        plan={{ ...unreadyPlan, probeFallbackEligible: false, probeFallbackHostId: undefined }}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onOpenProbeHubSettings={onOpenProbeHubSettings}
        onInitFallbackProbeHub={onInitFallbackProbeHub}
        onSkipProbeIfUnready={onSkipProbeIfUnready}
      />,
    );
    expect(screen.queryByTestId('step-modal-probe-init-fallback-btn')).toBeNull();
    expect(screen.getByTestId('step-modal-probe-goto-settings-btn')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-probe-skip-btn')).toBeInTheDocument();
    expect(screen.getByTestId('step-detail-modal').textContent).not.toContain('workflow.preflight.');

    // When skipProbeIfUnready is enabled on step config, shows skip badge + clear button
    const step5Skipped: WorkflowNode = {
      ...step5,
      config: { ...(step5.config ?? {}), skipProbeIfUnready: true },
    };
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        workflow={tpl01}
        node={step5Skipped}
        stepIndex={4}
        totalCount={6}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        plan={unreadyPlan}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
      />,
    );
    expect(screen.getByTestId('step-modal-probe-skip-badge')).toBeInTheDocument();
    expect(screen.queryByTestId('step-modal-probe-unready-actions')).toBeNull();
    fireEvent.click(screen.getByTestId('step-modal-probe-clear-skip-btn'));
    expect(onUpdateNode).toHaveBeenLastCalledWith(
      expect.objectContaining({
        config: expect.objectContaining({ skipProbeIfUnready: false }),
      }),
    );

    // Optional Stop-Loss Gate Bar: shown on Step 2 and Step 4, hidden on Step 1
    const onAttachStopLossGate = vi.fn();
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        workflow={tpl01}
        node={step2}
        stepIndex={1}
        totalCount={6}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onAttachStopLossGate={onAttachStopLossGate}
      />,
    );
    expect(screen.getByTestId('step-modal-stoploss-bar')).toBeInTheDocument();
    expect(screen.getByTestId('step-detail-modal').textContent).not.toContain('workflow.stoploss.');
    fireEvent.click(screen.getByTestId('step-modal-attach-ai-stoploss-btn'));
    expect(onAttachStopLossGate).toHaveBeenCalledWith('step2_ipq', 'ai_stop_early');
    fireEvent.click(screen.getByTestId('step-modal-attach-manual-stoploss-btn'));
    expect(onAttachStopLossGate).toHaveBeenCalledWith('step2_ipq', 'manual_pause');

    // Step 4 also shows Stop-Loss Gate Bar
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        workflow={tpl01}
        node={step4}
        stepIndex={3}
        totalCount={6}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onAttachStopLossGate={onAttachStopLossGate}
      />,
    );
    expect(screen.getByTestId('step-modal-stoploss-bar')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-attach-ai-stoploss-btn'));
    expect(onAttachStopLossGate).toHaveBeenCalledWith('step4_speed', 'ai_stop_early');

    // When a stop-loss gate already follows Step 2, shows attached badge
    const wfWithGate: WorkflowDefinition = {
      ...tpl01,
      nodes: [
        ...tpl01.nodes,
        {
          id: 'ai_stoploss_1',
          type: 'ai.step',
          label: 'AI 止损判断',
          target: 'ai',
          position: { x: 0, y: 0 },
          config: { stopOnFalse: true },
        },
      ],
      edges: [
        ...tpl01.edges.filter((e) => e.source !== 'step2_ipq'),
        { id: 'e_gate_1', source: 'step2_ipq', target: 'ai_stoploss_1' },
        { id: 'e_gate_2', source: 'ai_stoploss_1', target: 'step3_singbox' },
      ],
    };
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        workflow={wfWithGate}
        node={step2}
        stepIndex={1}
        totalCount={7}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onAttachStopLossGate={onAttachStopLossGate}
      />,
    );
    expect(screen.getByTestId('step-modal-stoploss-attached-badge')).toBeInTheDocument();
    expect(screen.queryByTestId('step-modal-attach-ai-stoploss-btn')).toBeNull();

    // Step 1 MUST NOT show Stop-Loss Gate Bar
    rerender(
      <StepDetailModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        workflow={tpl01}
        node={step1}
        stepIndex={0}
        totalCount={6}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onAttachStopLossGate={onAttachStopLossGate}
      />,
    );
    expect(screen.queryByTestId('step-modal-stoploss-bar')).toBeNull();
  });

  it('Wave 26: ExecutionModal renders Step 5 hub-unready 3-choice banner (with ConfirmDialog) and 3 explicit probe outcomes (online, pending_report, skipped_pending_probe)', async () => {
    const tpl01 = STANDALONE_TEMPLATES_3.find((t) => t.id === 'tpl-01-deploy-speedtest')!.definition;
    const onOpenProbeHubSettings = vi.fn();
    const onInitFallbackProbeHub = vi.fn().mockResolvedValue(undefined);
    const onRunSkipProbeIfUnready = vi.fn().mockResolvedValue(undefined);

    // 1. Hub unready blocked run
    const unreadyRun: RunDetail = {
      id: 'run_w26_unready',
      workflowId: tpl01.id,
      workflowName: tpl01.name,
      triggerSource: 'manual',
      status: 'failed',
      mode: 'serial',
      failPolicy: 'fail_fast',
      startedAt: '2026-12-02T04:40:00Z',
      finishedAt: '2026-12-02T04:40:05Z',
      summary: '步骤 5 因探针中枢未就绪中止',
      definitionSnapshot: tpl01,
      hostStates: {},
      hostIds: ['jp-tokyo-01'],
      zeroTokens: true,
      nodeStates: {
        step1_facts: { nodeId: 'step1_facts', status: 'passed', durationMs: 320 },
        step2_ipq: { nodeId: 'step2_ipq', status: 'passed', durationMs: 850 },
        step3_singbox: { nodeId: 'step3_singbox', status: 'passed', durationMs: 1400 },
        step4_speed: { nodeId: 'step4_speed', status: 'passed', durationMs: 2100 },
        step5_cfsm: {
          nodeId: 'step5_cfsm',
          status: 'failed',
          error: '探针中枢尚未就绪',
          durationMs: 40,
        },
      },
      steps: [
        {
          id: 'log_w26_1',
          runId: 'run_w26_unready',
          nodeId: 'step5_cfsm',
          blockType: 'custom.node',
          hostId: 'jp-tokyo-01',
          status: 'failed',
          outPort: 'error',
          input: {},
          logsText: '',
          zeroWrite: false,
          attempt: 1,
          startedAt: '2026-12-02T04:40:00Z',
          finishedAt: '2026-12-02T04:40:01Z',
          errorText: '探针中枢尚未就绪',
          output: {
            probeHubUnready: true,
            probeStatus: 'hub_unready',
            probeFallbackEligible: true,
            probeFallbackHostId: 'jp-tokyo-01',
            preFlightChecks: [
              {
                key: 'probe_hub',
                scope: 'server',
                status: 'blocked',
                title: '探针中枢配置与连通状态',
                detail: '未配置探针中枢地址',
              },
            ],
          },
          durationMs: 40,
        },
      ],
    };

    const { rerender } = render(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={unreadyRun}
        onOpenProbeHubSettings={onOpenProbeHubSettings}
        onInitFallbackProbeHub={onInitFallbackProbeHub}
        onRunSkipProbeIfUnready={onRunSkipProbeIfUnready}
      />,
    );

    expect(screen.getByTestId('exec-modal-probe-unready-banner')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-probe-goto-settings-btn')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-probe-init-fallback-btn')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-probe-skip-rerun-btn')).toBeInTheDocument();
    expect(screen.getByTestId('execution-modal').textContent).not.toContain('workflow.preflight.');
    assertStrictAsciiMono(screen.getByTestId('execution-modal'));

    // Choice 2 gated by Route A ConfirmDialog
    fireEvent.click(screen.getByTestId('exec-modal-probe-init-fallback-btn'));
    expect(onInitFallbackProbeHub).not.toHaveBeenCalled();
    expect(screen.getByTestId('exec-modal-fallback-hub-confirm')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('exec-modal-fallback-hub-confirm-confirm'));
    await waitFor(() => {
      expect(onInitFallbackProbeHub).toHaveBeenCalledWith('jp-tokyo-01');
    });
    await waitFor(() => {
      expect(screen.getByTestId('exec-modal-fallback-ready-notice')).toBeInTheDocument();
    });

    // Choice 3 invokes skip-and-rerun
    fireEvent.click(screen.getByTestId('exec-modal-probe-skip-rerun-btn'));
    await waitFor(() => {
      expect(onRunSkipProbeIfUnready).toHaveBeenCalledTimes(1);
    });

    // Choice 1 invokes settings nav
    fireEvent.click(screen.getByTestId('exec-modal-probe-goto-settings-btn'));
    expect(onOpenProbeHubSettings).toHaveBeenCalledTimes(1);

    // 2. Step 5 Probe Online (real first heartbeat verified + telemetry metrics)
    const onlineRun: RunDetail = {
      ...unreadyRun,
      id: 'run_w26_online',
      status: 'passed',
      nodeStates: {
        ...unreadyRun.nodeStates,
        step5_cfsm: { nodeId: 'step5_cfsm', status: 'passed', durationMs: 3200 },
        art_deliver: { nodeId: 'art_deliver', status: 'passed', durationMs: 10 },
      },
      steps: [
        {
          id: 'log_w26_2',
          runId: 'run_w26_online',
          nodeId: 'step5_cfsm',
          blockType: 'custom.node',
          hostId: 'jp-tokyo-01',
          status: 'passed',
          outPort: 'out',
          input: {},
          logsText: 'cfsm-agent online',
          zeroWrite: false,
          attempt: 1,
          startedAt: '2026-12-02T04:41:00Z',
          finishedAt: '2026-12-02T04:41:03Z',
          output: {
            probeStatus: 'online',
            heartbeatVerified: true,
            cpuPct: 12.4,
            memPct: 38.2,
            reportLatencyMs: 42,
            reportedAt: '2026-12-02T04:41:10Z',
          },
          durationMs: 3200,
        },
      ],
    };

    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={onlineRun}
      />,
    );
    expect(screen.queryByTestId('exec-modal-probe-unready-banner')).toBeNull();
    expect(screen.getByTestId('exec-modal-probe-status-card')).toBeInTheDocument();
    expect(screen.getByTestId('exec-modal-probe-badge-online').textContent).toContain('探针在线');
    const metricsEl = screen.getByTestId('exec-modal-probe-metrics');
    expect(metricsEl.textContent).toContain('12.4%');
    expect(metricsEl.textContent).toContain('38.2%');
    expect(metricsEl.textContent).toContain('42ms');
    expect(screen.getByTestId('execution-modal').textContent).not.toContain('workflow.probeStatus.');
    assertStrictAsciiMono(screen.getByTestId('execution-modal'));

    // 3. Step 5 Probe Pending Report (process up, heartbeat timed out -> troubleshooting checklist)
    const pendingRun: RunDetail = {
      ...onlineRun,
      id: 'run_w26_pending',
      steps: [
        {
          id: 'log_w26_3',
          runId: 'run_w26_pending',
          nodeId: 'step5_cfsm',
          blockType: 'custom.node',
          hostId: 'jp-tokyo-01',
          status: 'passed',
          outPort: 'out',
          input: {},
          logsText: 'cfsm-agent started, awaiting heartbeat',
          zeroWrite: false,
          attempt: 1,
          startedAt: '2026-12-02T04:42:00Z',
          finishedAt: '2026-12-02T04:42:15Z',
          output: {
            probeStatus: 'pending_report',
            heartbeatVerified: false,
            troubleshootHints: [
              '检查出站 443 端口防火墙放行情况',
              '核对探针密钥是否与中枢一致',
            ],
          },
          durationMs: 15000,
        },
      ],
    };
    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={pendingRun}
      />,
    );
    expect(screen.getByTestId('exec-modal-probe-badge-pending').textContent).toContain('探针待上报');
    const hintsEl = screen.getByTestId('exec-modal-probe-troubleshoot-list');
    expect(hintsEl.textContent).toContain('检查出站 443 端口防火墙放行情况');
    expect(hintsEl.textContent).toContain('核对探针密钥是否与中枢一致');
    assertStrictAsciiMono(screen.getByTestId('execution-modal'));

    // 4. Step 5 Explicit Skip -> 已跳过 · 已打标待装探针 (also verify en-US)
    const skippedRun: RunDetail = {
      ...onlineRun,
      id: 'run_w26_skipped',
      nodeStates: {
        ...onlineRun.nodeStates,
        step5_cfsm: { nodeId: 'step5_cfsm', status: 'skipped', durationMs: 5 },
      },
      steps: [
        {
          id: 'log_w26_4',
          runId: 'run_w26_skipped',
          nodeId: 'step5_cfsm',
          blockType: 'custom.node',
          hostId: 'jp-tokyo-01',
          status: 'skipped',
          outPort: 'out',
          input: {},
          logsText: 'skipped by user choice',
          zeroWrite: true,
          attempt: 1,
          startedAt: '2026-12-02T04:43:00Z',
          finishedAt: '2026-12-02T04:43:01Z',
          output: {
            probeStatus: 'skipped_pending_probe',
            skipped: true,
            skipProbeIfUnready: true,
            autoTag: '待装探针',
          },
          durationMs: 5,
        },
      ],
    };
    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={skippedRun}
      />,
    );
    expect(screen.getByTestId('exec-modal-probe-badge-skipped').textContent).toContain(
      '已跳过 · 已打标待装探针',
    );
    assertStrictAsciiMono(screen.getByTestId('execution-modal'));

    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="en-US"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={skippedRun}
      />,
    );
    expect(screen.getByTestId('exec-modal-probe-badge-skipped').textContent).toContain(
      'Skipped · Tagged Needs Probe',
    );
    expect(screen.getByTestId('execution-modal').textContent).not.toContain('workflow.probeStatus.');
    expect(hasCjk(screen.getByTestId('execution-modal').textContent || '')).toBe(false);
    assertStrictAsciiMono(screen.getByTestId('execution-modal'));
  });

  it('Wave 26 P1 regression (#565): ExecutionModal & StepDetailModal leak ZERO CJK in en-US when Go emits raw Chinese Step 5 troubleshootHints, autoTag, errorText, and preFlightChecks', () => {
    const customNodes = standaloneListCustomNodes();
    const tpl01 = STANDALONE_TEMPLATES_3.find((t) => t.id === 'tpl-01-deploy-speedtest')!.definition;
    const step5 = tpl01.nodes.find((n) => n.id === 'step5_cfsm')!;

    // 1. ExecutionModal: Go pending_report with exact 4 hardcoded Chinese troubleshootHints
    const goPendingRun: RunDetail = {
      id: 'run_w26_en_pending',
      workflowId: tpl01.id,
      workflowName: tpl01.name,
      triggerSource: 'manual',
      status: 'passed',
      mode: 'serial',
      failPolicy: 'fail_fast',
      startedAt: '2026-12-02T05:50:00Z',
      finishedAt: '2026-12-02T05:50:15Z',
      summary: 'completed',
      definitionSnapshot: tpl01,
      hostStates: {},
      hostIds: ['jp-tokyo-01'],
      zeroTokens: true,
      nodeStates: {
        step5_cfsm: {
          nodeId: 'step5_cfsm',
          status: 'passed',
          summary: '探针进程已启动，但超时未收到心跳',
          durationMs: 15000,
        },
      },
      steps: [
        {
          id: 'log_en_1',
          runId: 'run_w26_en_pending',
          nodeId: 'step5_cfsm',
          blockType: 'custom.node',
          hostId: 'jp-tokyo-01',
          status: 'passed',
          outPort: 'out',
          input: {},
          logsText: '[cfsm] waiting for heartbeat',
          zeroWrite: false,
          attempt: 1,
          startedAt: '2026-12-02T05:50:00Z',
          finishedAt: '2026-12-02T05:50:15Z',
          output: {
            probeStatus: 'pending_report',
            heartbeatVerified: false,
            troubleshootHints: [
              '确认目标主机可正常访问探针中枢上报地址（HTTPS 出站连通与 DNS 解析）',
              '确认目标主机防火墙 / 安全组未拦截 443 出站连接',
              '确认探针中枢写入密钥与当前主机令牌匹配，且中枢服务正常运行',
              '核对目标主机系统时间是否存在明显偏差（NTP 同步）',
            ],
          },
          durationMs: 15000,
        },
      ],
    };

    const { rerender } = render(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="en-US"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={goPendingRun}
      />,
    );
    const modalPending = screen.getByTestId('execution-modal');
    const hintsEl = screen.getByTestId('exec-modal-probe-troubleshoot-list');
    expect(hintsEl.textContent).toContain('Probe Hub URL');
    expect(hintsEl.textContent).toContain('443');
    expect(hintsEl.textContent).toContain('NTP');
    expect(hasCjk(modalPending.textContent || '')).toBe(false);
    assertStrictAsciiMono(modalPending);

    // 2. ExecutionModal: Go skipped_pending_probe with autoTag="待装探针" and Chinese stdout JSON
    const goSkippedRun: RunDetail = {
      ...goPendingRun,
      id: 'run_w26_en_skipped',
      nodeStates: {
        step5_cfsm: { nodeId: 'step5_cfsm', status: 'passed', durationMs: 5 },
      },
      steps: [
        {
          ...goPendingRun.steps![0],
          id: 'log_en_2',
          runId: 'run_w26_en_skipped',
          output: {
            probeStatus: 'skipped_pending_probe',
            skipped: true,
            skipProbeIfUnready: true,
            autoTag: '待装探针',
            stdout: '{"installed":false,"skipped":true,"probeStatus":"skipped_pending_probe","autoTag":"待装探针"}',
          },
        },
      ],
    };
    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="en-US"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={goSkippedRun}
      />,
    );
    const modalSkipped = screen.getByTestId('execution-modal');
    expect(modalSkipped.textContent).toContain('Needs Probe');
    expect(hasCjk(modalSkipped.textContent || '')).toBe(false);
    assertStrictAsciiMono(modalSkipped);

    // 3. ExecutionModal: Go hub_unready with hardcoded Chinese errorText & zh-CN preFlightChecks
    const goUnreadyRun: RunDetail = {
      ...goPendingRun,
      id: 'run_w26_en_unready',
      status: 'failed',
      nodeStates: {
        step5_cfsm: {
          nodeId: 'step5_cfsm',
          status: 'failed',
          error:
            '探针中枢未就绪：请先前往配置探针中枢、以当前公网主机初始化兜底中枢，或选择本次跳过装探针并标记「待装探针」',
          durationMs: 25,
        },
      },
      steps: [
        {
          ...goPendingRun.steps![0],
          id: 'log_en_3',
          runId: 'run_w26_en_unready',
          status: 'failed',
          errorText:
            '探针中枢未就绪：请先前往配置探针中枢、以当前公网主机初始化兜底中枢，或选择本次跳过装探针并标记「待装探针」',
          output: {
            probeHubUnready: true,
            probeStatus: 'hub_unready',
            probeFallbackEligible: true,
            probeFallbackHostId: 'jp-tokyo-01',
            preFlightChecks: [
              {
                key: 'hub_endpoint',
                scope: 'server',
                status: 'blocked',
                title: '探针中枢未配置',
                detail: '尚未配置可用探针中枢上报地址',
                remediation: '请前往设置配置中枢',
              },
              {
                key: 'hub_credentials',
                scope: 'server',
                status: 'blocked',
                title: '探针接入密钥缺失',
                detail: '缺少探针中枢写入密钥或自定义密钥引用',
              },
              {
                key: 'target_arch',
                scope: 'target',
                status: 'ready',
                title: '处理器架构兼容',
                detail: 'linux/amd64',
              },
            ],
          },
        },
      ],
    };
    rerender(
      <ExecutionModal
        open={true}
        onOpenChange={vi.fn()}
        locale="en-US"
        workflow={tpl01}
        hosts={MOCK_HOSTS}
        runDetail={goUnreadyRun}
        onOpenProbeHubSettings={vi.fn()}
        onInitFallbackProbeHub={vi.fn()}
        onRunSkipProbeIfUnready={vi.fn()}
      />,
    );
    const modalUnready = screen.getByTestId('execution-modal');
    expect(screen.getByTestId('exec-modal-probe-unready-banner')).toBeInTheDocument();
    expect(modalUnready.textContent).toContain('Probe Hub Not Configured');
    expect(modalUnready.textContent).toContain('Probe Credentials Missing');
    expect(modalUnready.textContent).toContain('CPU Architecture Supported');
    expect(hasCjk(modalUnready.textContent || '')).toBe(false);
    assertStrictAsciiMono(modalUnready);

    // 4. StepDetailModal: Chinese preFlightChecks rendered under locale="en-US" leaks ZERO CJK
    render(
      <StepDetailModal
        open={true}
        onOpenChange={vi.fn()}
        locale="en-US"
        workflow={tpl01}
        node={step5}
        stepIndex={4}
        totalCount={6}
        hosts={MOCK_HOSTS}
        customNodes={customNodes}
        plan={{
          nodeId: step5.id,
          targetKind: 'host',
          resolvedHosts: [RESOLVED_HOSTS[0]],
          actionSummary: 'Deploy lightweight probe to JP-Tokyo-01',
          exactContentKind: 'shell_script',
          exactContent: 'curl -fsSL https://example.invalid/install.sh | sh',
          contentLang: 'bash',
          riskLevel: 'write_confirm',
          requiresApproval: true,
          engineMode: 'native_probe_install',
          probeHubUnready: true,
          probeFallbackEligible: true,
          probeFallbackHostId: 'jp-tokyo-01',
          preFlightChecks: [
            {
              key: 'hub_endpoint',
              scope: 'server',
              status: 'blocked',
              title: '探针中枢未配置',
              detail: '尚未配置可用探针中枢上报地址',
              remediation: '请前往设置配置中枢',
            },
          ],
        }}
        onUpdateNode={vi.fn()}
        onDeleteNode={vi.fn()}
        onOpenProbeHubSettings={vi.fn()}
        onInitFallbackProbeHub={vi.fn()}
      />,
    );
    const stepModal = screen.getByTestId('step-detail-modal');
    expect(hasCjk(screen.getByTestId('step-modal-preflight-card').textContent || '')).toBe(false);
    assertStrictAsciiMono(stepModal);
  });
});
