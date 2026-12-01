import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { InlineStepPicker } from '@/features/workflow/InlineStepPicker';
import { WorkflowStepCard } from '@/features/workflow/WorkflowStepCard';
import { createStepFromOfficialOrCustom } from '@/features/workflow/runbookAdapter';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  ATOMIC_BLOCKS,
  type CustomNodeDef,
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
    name: '东京主节点',
    host: '203.0.113.42',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/demo_jp',
    hostKeyFp: '',
    tagsJson: '[]',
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
    id: 'sg-bgp-02',
    name: '新加坡备节点',
    host: '198.51.100.22',
    port: 2222,
    username: 'ubuntu',
    credRef: 'vault://ssh/demo_sg',
    hostKeyFp: '',
    tagsJson: '[]',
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

describe('Wave 24 Track 4: 5-Group InlineStepPicker & 3-Block Transparent WorkflowStepCard', () => {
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
    id: 'wf-test-playbook',
    version: 2,
    name: '透明测试剧本',
    isOfficial: false,
    cronEnabled: false,
    defaultMode: 'canary',
    defaultFailPolicy: 'stop_on_error',
    targetHostIds: ['jp-tokyo-01'],
    nodes: [],
    edges: [],
  };

  it('InlineStepPicker renders 5 plain-language groups (no 3-tab matrix), AI 1-sentence bar, reuse footer, nesting guard, and local file drop', async () => {
    const inserted: WorkflowNode[] = [];
    const onInsertRetryLoop = vi.fn();
    const onDeleteFavorite = vi.fn().mockResolvedValue(undefined);
    const onAskAgentGenerate = vi.fn();

    const { container, rerender } = render(
      <InlineStepPicker
        locale="zh-CN"
        blocks={ATOMIC_BLOCKS}
        customNodes={[...officialNodes, sampleFavorite]}
        allWorkflows={[baseWorkflow, otherWorkflow]}
        currentWorkflowId={baseWorkflow.id}
        onInsertNode={(n) => inserted.push(n)}
        onInsertRetryLoop={onInsertRetryLoop}
        onDeleteFavorite={onDeleteFavorite}
        onAskAgentGenerate={onAskAgentGenerate}
      />,
    );

    const trigger = screen.getByTestId('inline-step-picker-trigger');
    fireEvent.keyDown(trigger, { key: '/' });
    await screen.findByTestId('inline-step-picker-popup');

    // Old 3-tab matrix is gone; all 5 plain-language groups are directly visible
    expect(screen.queryByTestId('inline-picker-tab-actions')).not.toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-host')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-file')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-http')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-local')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-control')).toBeInTheDocument();

    // AI 1-sentence generate submits cleanly
    fireEvent.change(screen.getByTestId('inline-picker-ai-input'), {
      target: { value: '检查主机磁盘与端口' },
    });
    fireEvent.click(screen.getByTestId('inline-picker-ai-btn'));
    expect(onAskAgentGenerate).toHaveBeenCalledWith('检查主机磁盘与端口');

    // Reopen & insert official capability -> Copy-on-Insert with inlineDef
    fireEvent.click(trigger);
    await screen.findByTestId('inline-step-picker-popup');
    fireEvent.click(screen.getByTestId(`inline-picker-official-${officialNodes[0].id}`));
    expect(inserted).toHaveLength(1);
    expect(inserted[0].inlineDef?.id).toBe(officialNodes[0].id);

    // Reopen & use lightweight footer reuse (favorites + delete + subflow)
    fireEvent.click(trigger);
    await screen.findByTestId('inline-step-picker-popup');
    fireEvent.click(screen.getByTestId('inline-picker-reuse-fav-btn'));
    fireEvent.click(screen.getByTestId(`inline-picker-delete-fav-${sampleFavorite.id}`));
    await waitFor(() => expect(onDeleteFavorite).toHaveBeenCalledWith(sampleFavorite.id));

    fireEvent.click(screen.getByTestId('inline-picker-reuse-subflow-btn'));
    fireEvent.click(screen.getByTestId(`inline-picker-subflow-${otherWorkflow.id}`));
    expect(inserted).toHaveLength(2);
    expect(inserted[1].inlineDef?.runner.kind).toBe('subflow');

    // Drag-and-drop local script onto + trigger generates local_file step directly
    fireEvent.drop(trigger, {
      dataTransfer: {
        files: [{ name: 'deploy-singbox.sh', path: '/opt/scripts/deploy-singbox.sh' }],
        getData: () => '',
      },
    });
    expect(inserted).toHaveLength(3);
    expect(inserted[2].inlineDef?.runner.source?.kind).toBe('local_file');
    expect(inserted[2].inlineDef?.runner.source?.localPath).toBe('/opt/scripts/deploy-singbox.sh');

    // Nesting depth >= 2 disables nested containers and shows limit hint
    rerender(
      <InlineStepPicker
        locale="zh-CN"
        variant="line"
        blocks={ATOMIC_BLOCKS}
        customNodes={[...officialNodes, sampleFavorite]}
        allWorkflows={[baseWorkflow, otherWorkflow]}
        currentWorkflowId={baseWorkflow.id}
        nestingDepth={2}
        open={true}
        onOpenChange={vi.fn()}
        onInsertNode={(n) => inserted.push(n)}
        onInsertRetryLoop={onInsertRetryLoop}
      />,
    );
    expect(screen.getByTestId('inline-picker-nesting-limit')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-atomic-logic.branch')).toBeDisabled();
    expect(screen.getByTestId('inline-picker-retry-loop')).toBeDisabled();

    assertStrictAsciiMono(container);
  });

  it('WorkflowStepCard renders 3 transparent blocks: clickable real host badge, always-visible 4-line execution preview + expand full script, zero duplicate host input, outputs/QR, and Zero-Trust approval gate', async () => {
    const stepNode = createStepFromOfficialOrCustom(officialNodes[3] ?? officialNodes[0], {
      locale: 'zh-CN',
    });
    const wfWithStep: WorkflowDefinition = { ...baseWorkflow, nodes: [stepNode] };
    const patches: Partial<WorkflowNode>[] = [];
    const onTestStep = vi.fn().mockResolvedValue(undefined);
    const onRejectStepApproval = vi.fn().mockResolvedValue(undefined);
    const onSaveAsFavorite = vi.fn().mockResolvedValue(undefined);
    const onResetOfficialDefault = vi.fn().mockResolvedValue(undefined);

    const mockPlan: StepExecutionPlan = {
      nodeId: stepNode.id,
      targetKind: 'host',
      resolvedHosts: [
        {
          id: 'jp-tokyo-01',
          name: '东京主节点',
          address: '203.0.113.42:22',
          sshRouteMode: 'system',
          inherited: true,
        },
      ],
      actionSummary: '在 东京主节点 上部署 AnyTLS + VLESS Reality 双协议栈',
      exactContentKind: 'shell_script',
      exactContent: [
        '#!/usr/bin/env sh',
        'set -eu',
        '# 注入密钥库凭据: [已加密注入]',
        'cat <<EOF > /etc/sing-box/config.json',
        '{"log":{"level":"info"}}',
        'EOF',
        'systemctl restart sing-box',
      ].join('\n'),
      contentLang: 'sh',
      riskLevel: 'write_confirm',
      requiresApproval: true,
      engineMode: 'native_engine',
    };

    const completedTestResult: TestStepResult = {
      runId: 'test_1',
      nodeId: stepNode.id,
      status: 'completed',
      durationMs: 320,
      output: { os: 'Debian 12', cpuCores: 4, region: '日本东京' },
      outputKeys: ['os', 'cpuCores', 'region'],
      logsExcerpt: 'Probing host...\nOK',
      artifacts: [
        {
          id: 'art-url-1',
          kind: 'url_copy',
          title: '订阅交付链接',
          value: 'https://sub.example.com/s/demo',
          nodeId: stepNode.id,
          createdAt: '2026-12-01T00:00:00Z',
        },
        {
          id: 'art-qr-1',
          kind: 'qr',
          title: '扫码导入',
          value: 'https://sub.example.com/s/demo',
          nodeId: stepNode.id,
          createdAt: '2026-12-01T00:00:00Z',
        },
      ],
    };

    const { container, rerender } = render(
      <WorkflowStepCard
        locale="zh-CN"
        workflow={wfWithStep}
        node={stepNode}
        index={0}
        totalCount={2}
        isExpanded={true}
        hosts={MOCK_HOSTS}
        workflowTargetHostIds={['jp-tokyo-01']}
        customNodes={officialNodes}
        allWorkflows={[wfWithStep, otherWorkflow]}
        plan={mockPlan}
        testResult={completedTestResult}
        onToggleExpand={vi.fn()}
        onUpdateNode={(p) => patches.push(p)}
        onDeleteNode={vi.fn()}
        onTestStep={onTestStep}
        onRejectStepApproval={onRejectStepApproval}
        onSaveAsFavorite={onSaveAsFavorite}
        onResetOfficialDefault={onResetOfficialDefault}
      />,
    );

    // Block 1: clickable real host badge displays real host name + IP, switches to host B override
    const hostBadge = screen.getByTestId(`runbook-step-target-badge-${stepNode.id}`);
    expect(hostBadge.textContent).toContain('东京主节点');
    expect(hostBadge.textContent).toContain('203.0.113.42:22');
    fireEvent.click(hostBadge);
    await screen.findByTestId(`runbook-step-host-picker-popup-${stepNode.id}`);
    fireEvent.click(screen.getByTestId(`runbook-step-host-pick-${stepNode.id}-sg-bgp-02`));
    expect(patches.some((p) => p.hostId === 'sg-bgp-02')).toBe(true);

    // Block 2: always-visible transparent preview defaults to 4 lines, expands full script on click
    const exactBox = screen.getByTestId(`runbook-step-exact-content-${stepNode.id}`);
    expect(exactBox.textContent).toContain('#!/usr/bin/env sh');
    expect(exactBox.textContent).not.toContain('systemctl restart sing-box');
    fireEvent.click(screen.getByTestId(`runbook-step-view-full-${stepNode.id}`));
    expect(screen.getByTestId(`runbook-step-exact-content-${stepNode.id}`).textContent).toContain(
      'systemctl restart sing-box',
    );

    // Zero duplicate Target Host input box inside expanded edit panel
    expect(screen.queryByTestId(`runbook-step-hostref-${stepNode.id}`)).not.toBeInTheDocument();

    // Official Restore Default + Save Favorite + Copy-on-Insert source switch
    fireEvent.click(screen.getByTestId(`runbook-step-restore-default-${stepNode.id}`));
    await waitFor(() => expect(onResetOfficialDefault).toHaveBeenCalledWith(stepNode));

    fireEvent.click(screen.getByTestId(`runbook-step-save-fav-${stepNode.id}`));
    await waitFor(() => expect(onSaveAsFavorite).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId(`runbook-step-src-tab-${stepNode.id}-local_file`));
    expect(patches.some((p) => p.inlineDef?.runner.source?.kind === 'local_file')).toBe(true);

    // Block 3: inline artifacts (incl. offline SVG QR) & structured outputs
    expect(screen.getByTestId('step-artifact-art-url-1')).toBeInTheDocument();
    await screen.findByTestId('step-artifact-qr-img-art-qr-1');
    fireEvent.click(screen.getByTestId(`runbook-step-test-tab-output-${stepNode.id}`));
    expect(screen.getByTestId(`runbook-step-test-outputs-${stepNode.id}`).textContent).toContain(
      'Debian 12',
    );

    assertStrictAsciiMono(container);

    // Waiting-approval Zero-Trust inline gate works even when edit mode is collapsed
    const waitingResult: TestStepResult = {
      runId: 'test_2',
      nodeId: stepNode.id,
      status: 'waiting_approval',
      durationMs: 12,
      approvalRequired: true,
      approval: {
        approvalId: 'wft_app_999',
        runId: 'test_2',
        workflowId: wfWithStep.id,
        nodeId: stepNode.id,
        kind: 'custom.node',
        summary: '确认执行写入脚本',
        command: 'systemctl restart sing-box',
        scriptPath: '/opt/scripts/deploy.sh',
        scriptSha256: 'deadbeef1234567890abcdef1234567890abcdef1234567890abcdef12345678',
        envKeys: ['ANYTLS_PORT', 'VLESS_PORT'],
        tweakFields: [{ key: 'ANYTLS_PORT', label: '端口', type: 'text', defaultValue: '8443' }],
        currentValues: { ANYTLS_PORT: '8443' },
        status: 'pending',
      },
    };

    rerender(
      <WorkflowStepCard
        locale="zh-CN"
        workflow={wfWithStep}
        node={stepNode}
        index={0}
        totalCount={2}
        isExpanded={false}
        hosts={MOCK_HOSTS}
        workflowTargetHostIds={['jp-tokyo-01']}
        customNodes={officialNodes}
        allWorkflows={[wfWithStep, otherWorkflow]}
        plan={mockPlan}
        testResult={waitingResult}
        onToggleExpand={vi.fn()}
        onUpdateNode={(p) => patches.push(p)}
        onDeleteNode={vi.fn()}
        onTestStep={onTestStep}
        onRejectStepApproval={onRejectStepApproval}
      />,
    );

    // Block 2 preview & Block 3 approval gate are BOTH visible when collapsed!
    expect(screen.getByTestId(`runbook-step-plan-preview-${stepNode.id}`)).toBeInTheDocument();
    expect(screen.getByTestId(`runbook-step-approval-${stepNode.id}`)).toBeInTheDocument();
    expect(screen.getByTestId(`runbook-step-approval-sha-${stepNode.id}`).textContent).toContain(
      'SHA-256: deadbeef12345678',
    );
    fireEvent.change(screen.getByTestId('runbook-step-approval-tweak-ANYTLS_PORT'), {
      target: { value: '9443' },
    });
    fireEvent.click(screen.getByTestId(`runbook-step-approve-approval-${stepNode.id}`));
    await waitFor(() =>
      expect(onTestStep).toHaveBeenCalledWith(stepNode, {
        confirmed: true,
        approvalId: 'wft_app_999',
        tweakValues: { ANYTLS_PORT: '9443' },
      }),
    );

    fireEvent.click(screen.getByTestId(`runbook-step-reject-approval-${stepNode.id}`));
    await waitFor(() => expect(onRejectStepApproval).toHaveBeenCalledWith('wft_app_999'));
    assertStrictAsciiMono(container);
  });
});
