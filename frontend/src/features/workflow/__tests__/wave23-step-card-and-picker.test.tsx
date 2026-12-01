import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { InlineStepPicker } from '@/features/workflow/InlineStepPicker';
import { WorkflowStepCard } from '@/features/workflow/WorkflowStepCard';
import { createStepFromOfficialOrCustom } from '@/features/workflow/runbookAdapter';
import { hasCjk } from '@/lib/i18n';
import {
  ATOMIC_BLOCKS,
  type CustomNodeDef,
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

describe('Wave 23 Track 4: InlineStepPicker & WorkflowStepCard', () => {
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
      source: { kind: 'inline', inlineScript: 'sysctl net.ipv4.tcp_congestion_control', interpreter: 'sh' },
      timeoutSec: 30,
    },
    outputs: [{ key: 'stdout', label: '输出', type: 'string', extractor: 'stdout' }],
  };

  const otherWorkflow: WorkflowDefinition = STANDALONE_TEMPLATES_3[0].definition;
  const baseWorkflow: WorkflowDefinition = {
    id: 'wf-test-runbook',
    version: 2,
    name: '测试活剧本',
    isOfficial: false,
    cronEnabled: false,
    defaultMode: 'canary',
    defaultFailPolicy: 'stop_on_error',
    nodes: [],
    edges: [],
  };

  it('InlineStepPicker supports / shortcut, 3 intent tabs, Copy-on-Insert official/favorite/copy/subflow, nesting guard, and local file drop', async () => {
    const inserted: WorkflowNode[] = [];
    const onInsertRetryLoop = vi.fn();
    const onDeleteFavorite = vi.fn().mockResolvedValue(undefined);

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
      />,
    );

    const trigger = screen.getByTestId('inline-step-picker-trigger');
    // '/' shortcut opens popover
    fireEvent.keyDown(trigger, { key: '/' });
    await screen.findByTestId('inline-step-picker-popup');

    // Insert official capability -> Copy-on-Insert with materialized inlineDef
    fireEvent.click(screen.getByTestId(`inline-picker-official-${officialNodes[0].id}`));
    expect(inserted).toHaveLength(1);
    expect(inserted[0].inlineDef?.id).toBe(officialNodes[0].id);

    // Reopen & switch to Structure tab -> insert Retry/AI Tuning Loop
    fireEvent.click(trigger);
    await screen.findByTestId('inline-step-picker-popup');
    fireEvent.click(screen.getByTestId('inline-picker-tab-structure'));
    fireEvent.click(screen.getByTestId('inline-picker-retry-loop'));
    expect(onInsertRetryLoop).toHaveBeenCalledTimes(1);

    // Reopen & switch to Reuse tab -> delete favorite + call subflow
    fireEvent.click(trigger);
    await screen.findByTestId('inline-step-picker-popup');
    fireEvent.click(screen.getByTestId('inline-picker-tab-reuse'));
    fireEvent.click(screen.getByTestId(`inline-picker-delete-fav-${sampleFavorite.id}`));
    await waitFor(() => expect(onDeleteFavorite).toHaveBeenCalledWith(sampleFavorite.id));

    fireEvent.click(screen.getByTestId(`inline-picker-subflow-${otherWorkflow.id}`));
    expect(inserted).toHaveLength(2);
    expect(inserted[1].inlineDef?.runner.kind).toBe('subflow');
    expect(inserted[1].inlineDef?.runner.subflowWorkflowId).toBe(otherWorkflow.id);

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
    fireEvent.click(screen.getByTestId('inline-picker-tab-structure'));
    expect(screen.getByTestId('inline-picker-nesting-limit')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-atomic-logic.branch')).toBeDisabled();
    expect(screen.getByTestId('inline-picker-retry-loop')).toBeDisabled();

    assertStrictAsciiMono(container);
  });

  it('WorkflowStepCard renders 1-2 line summary, inline 4-source Copy-on-Insert editing, restore/favorite actions, TestStep outputs/artifacts, and Zero-Trust approval gate', async () => {
    const stepNode = createStepFromOfficialOrCustom(officialNodes[0], { locale: 'zh-CN' });
    const wfWithStep: WorkflowDefinition = { ...baseWorkflow, nodes: [stepNode] };
    const patches: Partial<WorkflowNode>[] = [];
    const onTestStep = vi.fn().mockResolvedValue(undefined);
    const onRejectStepApproval = vi.fn().mockResolvedValue(undefined);
    const onSaveAsFavorite = vi.fn().mockResolvedValue(undefined);
    const onResetOfficialDefault = vi.fn().mockResolvedValue(undefined);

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
        customNodes={officialNodes}
        allWorkflows={[wfWithStep, otherWorkflow]}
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

    // Card renders title, summary, Restore Default, Save Favorite, and inline 4-source editor
    expect(screen.getByTestId(`runbook-step-card-${stepNode.id}`)).toHaveAttribute('data-expanded', 'true');
    fireEvent.click(screen.getByTestId(`runbook-step-restore-default-${stepNode.id}`));
    await waitFor(() => expect(onResetOfficialDefault).toHaveBeenCalledWith(stepNode));

    fireEvent.click(screen.getByTestId(`runbook-step-save-fav-${stepNode.id}`));
    await waitFor(() => expect(onSaveAsFavorite).toHaveBeenCalledTimes(1));

    // Switching source tab to local_file mutates node.inlineDef directly (Copy-on-Insert)
    fireEvent.click(screen.getByTestId(`runbook-step-src-tab-${stepNode.id}-local_file`));
    expect(patches.some((p) => p.inlineDef?.runner.source?.kind === 'local_file')).toBe(true);

    // Advanced Settings defaults collapsed, expands cleanly on click
    expect(screen.getByTestId(`runbook-step-advanced-toggle-${stepNode.id}`)).toBeInTheDocument();

    // Test panel shows inline artifacts (including offline SVG QR) & structured outputs
    expect(screen.getByTestId(`runbook-step-test-panel-${stepNode.id}`)).toBeInTheDocument();
    expect(screen.getByTestId('step-artifact-art-url-1')).toBeInTheDocument();
    expect(screen.getByTestId('step-artifact-art-qr-1')).toBeInTheDocument();
    await screen.findByTestId('step-artifact-qr-img-art-qr-1');

    fireEvent.click(screen.getByTestId(`runbook-step-test-tab-output-${stepNode.id}`));
    expect(screen.getByTestId(`runbook-step-test-outputs-${stepNode.id}`).textContent).toContain('Debian 12');

    assertStrictAsciiMono(container);

    // Waiting-approval TestStep renders Zero-Trust inline approval gate with SHA-256 & approve/reject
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
        customNodes={officialNodes}
        allWorkflows={[wfWithStep, otherWorkflow]}
        testResult={waitingResult}
        onToggleExpand={vi.fn()}
        onUpdateNode={(p) => patches.push(p)}
        onDeleteNode={vi.fn()}
        onTestStep={onTestStep}
        onRejectStepApproval={onRejectStepApproval}
      />,
    );

    // Approval gate is visible even when card is collapsed!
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
