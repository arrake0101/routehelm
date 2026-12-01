import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as bridge from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_CUSTOM_NODES_5,
  STANDALONE_TEMPLATES_4,
  createStandaloneSampleRun,
  standaloneDeleteCustomNode,
  standaloneDuplicateCustomNode,
  standaloneExportCustomNodeJSON,
  standaloneImportCustomNodeJSON,
  standaloneListCustomNodes,
  standaloneResetOfficialCustomNode,
  standaloneSaveCustomNode,
  validateWorkflowClient,
} from '@/lib/workflow-standalone';
import {
  CUSTOM_NODE_TYPE,
  type CustomNodeDef,
  type LocalScriptMeta,
  type RunDetail,
  type StepLogStreamChunk,
} from '@/lib/workflow-types';
import { InlineStepPicker } from '../InlineStepPicker';
import { RunbookFlowView } from '../RunbookFlowView';
import { StepDetailModal } from '../StepDetailModal';
import { VariablePicker } from '../VariablePicker';
import { WorkflowArtifactsPanel } from '../WorkflowArtifactsPanel';
import { WorkflowWorkspace } from '../WorkflowWorkspace';

const MOCK_HOST: bridge.HostRecord = {
  id: 'jp-01',
  name: 'Tokyo Edge 01',
  host: '203.0.113.10',
  port: 22,
  username: 'root',
  credRef: 'vault://ssh/jp-01',
  hostKeyFp: '',
  tagsJson: '[]',
  role: 'direct',
  provider: 'mock',
  region: 'JP',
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
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-01T00:00:00Z',
};

function assertNoCjkInMono(root: ParentNode): void {
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    expect(hasCjk(el.textContent ?? ''), `CJK leaked into mono element: ${el.textContent}`).toBe(
      false,
    );
  }
}

describe('Custom Node Library, StepDetailModal 4-Tab Script Engine, Live VariablePicker & Step Log Streaming', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('InlineStepPicker (Modal E): exposes all 6 official capabilities, AI Judge, custom host action, and searchable favorites with delete', async () => {
    const userNode: CustomNodeDef = {
      ...structuredClone(STANDALONE_CUSTOM_NODES_5[0]),
      id: 'user.my-script',
      name: '自建探活脚本',
      nameEn: 'Custom Probe Script',
      origin: 'user',
    };
    const customNodes = [...STANDALONE_CUSTOM_NODES_5, userNode];

    const onInsertNode = vi.fn();
    const onDeleteFavorite = vi.fn();

    render(
      <InlineStepPicker
        locale="zh-CN"
        open={true}
        onOpenChange={vi.fn()}
        hideTrigger={true}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={customNodes}
        allWorkflows={STANDALONE_TEMPLATES_4.map((t) => t.definition)}
        onInsertNode={onInsertNode}
        onDeleteFavorite={onDeleteFavorite}
      />,
    );

    const modal = await screen.findByTestId('add-step-modal');
    expect(screen.getByTestId('inline-picker-group-builtin')).toBeInTheDocument();
    expect(screen.getByTestId('inline-picker-group-ai-custom')).toBeInTheDocument();

    for (const def of STANDALONE_CUSTOM_NODES_5) {
      expect(screen.getByTestId(`inline-picker-official-${def.id}`)).toBeInTheDocument();
    }
    fireEvent.click(screen.getByTestId('inline-picker-official-official.protocol.singbox'));
    expect(onInsertNode).toHaveBeenCalledWith(
      expect.objectContaining({
        type: CUSTOM_NODE_TYPE,
        customNodeId: 'official.protocol.singbox',
        inlineDef: expect.objectContaining({ id: 'official.protocol.singbox' }),
      }),
    );

    // Lightweight Favorites reuse toggle -> shows user favorite & inline delete
    fireEvent.click(screen.getByTestId('inline-picker-reuse-fav-btn'));
    expect(await screen.findByTestId('inline-picker-fav-user.my-script')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('inline-picker-delete-fav-user.my-script'));
    expect(onDeleteFavorite).toHaveBeenCalledWith('user.my-script');

    assertNoCjkInMono(modal);
  });

  it('StepDetailModal Custom Host Action 4-Tab Progressive Editor: AI default / Snippets / Local File & Bundle / Manual Script + raw command collapsed by default', async () => {
    const customWf = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const customNode = {
      id: 'custom_ssh_1',
      type: 'ssh.exec',
      label: '自定义主机动作',
      target: 'host' as const,
      position: { x: 40, y: 120 },
      config: { script: 'df -h /' },
    };
    customWf.nodes = [...customWf.nodes, customNode];

    const fakeFileMeta: LocalScriptMeta = {
      path: 'W:\\scripts\\go-install.sh',
      exists: true,
      isDir: false,
      sizeBytes: 4096,
      sha256: 'deadbeef0123456789abcdef0123456789abcdef0123456789abcdef01234567',
      fileCount: 1,
      previewLines: ['#!/usr/bin/env sh', 'echo "ready"'],
      detectedInterpreter: 'sh',
    };
    const onInspectLocalPath = vi.fn().mockResolvedValue(fakeFileMeta);
    const onPickLocalPath = vi.fn().mockResolvedValue(fakeFileMeta.path);
    const onUpdateNode = vi.fn();

    render(
      <StepDetailModal
        open={true}
        onOpenChange={vi.fn()}
        locale="zh-CN"
        workflow={customWf}
        node={customNode}
        stepIndex={0}
        totalCount={1}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={STANDALONE_CUSTOM_NODES_5}
        allWorkflows={STANDALONE_TEMPLATES_4.map((t) => t.definition)}
        hosts={[MOCK_HOST]}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onInspectLocalPath={onInspectLocalPath}
        onPickLocalPath={onPickLocalPath}
      />,
    );

    const modal = await screen.findByTestId('step-detail-modal');
    expect(screen.getByTestId('step-modal-custom-tabs')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-tab-ai')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-tab-snippet')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-tab-local')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-tab-manual')).toBeInTheDocument();

    // Raw command is collapsed by default until operator clicks toggle
    expect(screen.queryByTestId('step-modal-raw-cmd-panel')).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId('step-modal-toggle-raw-cmd'));
    expect(await screen.findByTestId('step-modal-raw-cmd-panel')).toBeInTheDocument();

    // Switch to Local File/Bundle tab
    fireEvent.click(screen.getByTestId('step-modal-tab-local'));
    expect(await screen.findByTestId('step-modal-local-pane')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-local-mode-file')).toBeInTheDocument();
    expect(screen.getByTestId('step-modal-local-mode-dir')).toBeInTheDocument();

    // Switch to Manual Script tab
    fireEvent.click(screen.getByTestId('step-modal-tab-manual'));
    expect(await screen.findByTestId('step-modal-manual-script')).toBeInTheDocument();

    assertNoCjkInMono(modal);
  });

  it('VariablePicker: surfaces upstream custom.node declared outputs in both zh-CN and en-US (zero CJK in en-US)', async () => {
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const onInsert = vi.fn();

    const { unmount } = render(
      <VariablePicker
        locale="zh-CN"
        workflow={tpl1}
        currentNodeId="step4_speed"
        customNodes={STANDALONE_CUSTOM_NODES_5}
        onInsert={onInsert}
      />,
    );

    fireEvent.click(screen.getByTestId('variable-picker-trigger'));
    await screen.findByTestId('variable-picker-popover');

    expect(
      screen.getByTestId('var-option-{{steps.step1_facts.output.publicIPv4}}'),
    ).toBeInTheDocument();
    expect(
      screen.getByTestId('var-option-{{steps.step3_singbox.output.recommendedPrimary}}'),
    ).toBeInTheDocument();
    expect(
      screen.getByTestId('var-option-{{steps.step3_singbox.output.vlessPort}}'),
    ).toBeInTheDocument();

    fireEvent.click(
      screen.getByTestId('var-option-{{steps.step3_singbox.output.recommendedPrimary}}'),
    );
    expect(onInsert).toHaveBeenCalledWith('{{steps.step3_singbox.output.recommendedPrimary}}');
    unmount();

    render(
      <VariablePicker
        locale="en-US"
        workflow={tpl1}
        currentNodeId="step4_speed"
        customNodes={STANDALONE_CUSTOM_NODES_5}
        onInsert={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId('variable-picker-trigger'));
    const enPopover = await screen.findByTestId('variable-picker-popover');
    expect(hasCjk(enPopover.textContent ?? '')).toBe(false);
    expect(
      screen.getByTestId('var-option-{{steps.step3_singbox.output.recommendedPrimary}}'),
    ).toBeInTheDocument();
  });

  it('Real-Time workflow:step_log Streaming Viewer inside ExecutionModal & Script Approval Metadata: streams live ASCII + CJK chunks with zero CJK in .mono', async () => {
    let eventHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(bridge.LogsApi, 'subscribe').mockImplementation((cb) => {
      eventHandler = cb;
      return () => {
        eventHandler = null;
      };
    });

    const runningRun: RunDetail = {
      ...createStandaloneSampleRun(),
      id: 'run-live-stream-1',
      status: 'running',
      summary: 'Streaming sing-box bundle deployment',
      steps: [],
      artifacts: [],
    };
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([runningRun]);
    const getRunDetailSpy = vi.spyOn(bridge.WorkflowApi, 'getRunDetail').mockResolvedValue(runningRun);
    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([
      {
        ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
        id: runningRun.workflowId,
      },
    ]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );

    const { unmount } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <WorkflowWorkspace
          locale="zh-CN"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    // Open ExecutionModal once running run is hydrated
    await screen.findByTestId('runbook-flow-view');
    await waitFor(() => {
      expect(getRunDetailSpy).toHaveBeenCalledWith(runningRun.id);
    });
    fireEvent.click(screen.getByTestId('wf-exec-history-btn'));
    const execModal = await screen.findByTestId('execution-modal');
    fireEvent.click(await screen.findByTestId('exec-modal-step-step3_singbox'));
    fireEvent.click(screen.getByTestId('exec-modal-tab-logs'));

    const chunks: StepLogStreamChunk[] = [
      {
        runId: runningRun.id,
        nodeId: 'step3_singbox',
        stream: 'system',
        chunk: 'Uploading bundle tar.gz (7 files)...',
        ts: '2026-12-01T03:40:01Z',
      },
      {
        runId: runningRun.id,
        nodeId: 'step3_singbox',
        stream: 'stdout',
        chunk: '正在启动 sing-box 服务并验证 10443/11443 监听端口...',
        ts: '2026-12-01T03:40:02Z',
      },
      {
        runId: runningRun.id,
        nodeId: 'step3_singbox',
        stream: 'stderr',
        chunk: 'WARN: fallback DNS probe skipped',
        ts: '2026-12-01T03:40:03Z',
      },
    ];
    act(() => {
      for (const c of chunks) {
        eventHandler?.('workflow:step_log', c);
      }
    });

    await waitFor(() => {
      const logsBox = screen.getByTestId('exec-modal-logs-content');
      expect(logsBox.textContent).toContain('Uploading bundle tar.gz (7 files)...');
      expect(logsBox.textContent).toContain('正在启动 sing-box 服务并验证 10443/11443 监听端口...');
      expect(logsBox.textContent).toContain('WARN: fallback DNS probe skipped');
    });

    assertNoCjkInMono(execModal);
    unmount();

    const approvalRun: RunDetail = {
      ...runningRun,
      status: 'waiting_hitl',
      pendingHitlId: 'apr-script-1',
      pendingNodeId: 'step3_cfsm',
      pendingApproval: {
        approvalId: 'apr-script-1',
        runId: runningRun.id,
        workflowId: runningRun.workflowId,
        nodeId: 'step3_cfsm',
        kind: 'script_trust',
        summary: 'Confirm untrusted local script execution',
        status: 'pending',
        scriptSourceKind: 'local_file',
        scriptPath: 'W:\\scripts\\go-install.sh',
        scriptSha256: 'deadbeef0123456789abcdef0123456789abcdef0123456789abcdef01234567',
        interpreter: 'sh',
        envKeys: ['CFSM_WORKER_URL', 'CFSM_SECRET'],
      },
    };
    const aprView = render(
      <WorkflowArtifactsPanel
        locale="zh-CN"
        run={approvalRun}
        liveLogChunks={chunks}
        hosts={[MOCK_HOST]}
        onResolveApproval={vi.fn()}
      />,
    );
    const metaBox = aprView.getByTestId('workflow-approval-script-meta');
    expect(metaBox.textContent).toContain('go-install.sh');
    expect(metaBox.textContent).toContain('deadbeef0123');
    expect(metaBox.textContent).toContain('CFSM_WORKER_URL');
    assertNoCjkInMono(aprView.container);
  });

  it('Standalone Official Custom Nodes & RunbookFlowView: validates tpl-01/tpl-04 custom.node composition, CRUD/Reset/Import/Export, and renders cleanly in en-US', async () => {
    const initialList = standaloneListCustomNodes();
    const expectedIds = [
      'official.host.facts',
      'official.ip.quality',
      'official.probe.cfsm',
      'official.protocol.singbox',
      'official.speedtest.nic',
    ];
    for (const id of expectedIds) {
      expect(initialList.some((n) => n.id === id)).toBe(true);
    }

    const dup = standaloneDuplicateCustomNode('official.host.facts', 'Copy Facts');
    expect(dup.origin).toBe('user');
    const exportedJson = standaloneExportCustomNodeJSON(dup.id);
    standaloneDeleteCustomNode(dup.id);
    const reimported = standaloneImportCustomNodeJSON(exportedJson);
    expect(reimported.id).toBe(dup.id);
    standaloneDeleteCustomNode(reimported.id);

    const editedOfficial = standaloneSaveCustomNode({
      ...structuredClone(STANDALONE_CUSTOM_NODES_5[0]),
      description: 'Modified locally',
    });
    expect(editedOfficial.description).toBe('Modified locally');
    const resetOfficial = standaloneResetOfficialCustomNode('official.host.facts');
    expect(resetOfficial.description).not.toBe('Modified locally');

    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const tpl4 = structuredClone(STANDALONE_TEMPLATES_4[3].definition);
    expect(validateWorkflowClient(tpl1).valid).toBe(true);
    expect(validateWorkflowClient(tpl4).valid).toBe(true);

    const { container } = render(
      <RunbookFlowView
        locale="en-US"
        workflow={tpl1}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={STANDALONE_CUSTOM_NODES_5}
        hosts={[MOCK_HOST]}
        onOpenStepDetail={vi.fn()}
        onOpenAddStep={vi.fn()}
      />,
    );

    const singboxRow = await screen.findByTestId('runbook-step-row-step3_singbox');
    expect(singboxRow).toBeInTheDocument();
    expect(hasCjk(container.textContent ?? '')).toBe(false);
    assertNoCjkInMono(container);
  });

  it('StepDetailModal hardening: local_bundle source renders zero [non-ascii-redacted] and en-US renders zero CJK', () => {
    const bundleDef: CustomNodeDef = {
      ...structuredClone(STANDALONE_CUSTOM_NODES_5[3]),
      id: 'user.singbox-bundle',
      name: 'SingBox Bundle',
      nameEn: 'SingBox Bundle',
      origin: 'user',
      runner: {
        kind: 'script_remote',
        source: {
          kind: 'local_bundle',
          localDir: 'W:\\scripts\\singbox-manual',
          entryCommand: 'bash ./install.sh',
          interpreter: 'bash',
        },
        args: [],
        envMap: {},
        timeoutSec: 120,
      },
    };
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const bundleNode = {
      ...tpl1.nodes.find((n) => n.id === 'step3_singbox')!,
      customNodeId: bundleDef.id,
      inlineDef: bundleDef,
      config: { customNodeId: bundleDef.id, targetHostId: '{{inputs.targetHostId}}' },
    };

    render(
      <StepDetailModal
        open={true}
        onOpenChange={vi.fn()}
        locale="en-US"
        workflow={tpl1}
        node={bundleNode}
        stepIndex={3}
        totalCount={6}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={[...STANDALONE_CUSTOM_NODES_5, bundleDef]}
        hosts={[MOCK_HOST]}
        onUpdateNode={vi.fn()}
        onDeleteNode={vi.fn()}
      />,
    );

    const modal = screen.getByTestId('step-detail-modal');
    expect(modal.textContent).not.toContain('[non-ascii-redacted]');
    expect(hasCjk(modal.textContent ?? '')).toBe(false);
    assertNoCjkInMono(modal);
  });
});
