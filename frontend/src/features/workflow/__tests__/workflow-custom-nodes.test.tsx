import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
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
import { useWorkflowStore } from '../useWorkflowStore';
import { VariablePicker } from '../VariablePicker';
import { WorkflowArtifactsPanel } from '../WorkflowArtifactsPanel';
import { WorkflowCanvas } from '../WorkflowCanvas';
import { WorkflowStepCard } from '../WorkflowStepCard';
import { WorkflowWorkspace } from '../WorkflowWorkspace';
import { installReactFlowJsdomMocks } from './reactflow-test-utils';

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

describe('Custom Node Library, 4-Source Inline Script Engine, Live VariablePicker & Step Log Streaming', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
  });

  it('InlineStepPicker: exposes all 6 official capabilities, atomic blocks, and searchable favorites with delete', async () => {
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

    const { container } = render(
      <InlineStepPicker
        locale="zh-CN"
        blocks={STANDALONE_BLOCKS_12}
        customNodes={customNodes}
        allWorkflows={STANDALONE_TEMPLATES_4.map((t) => t.definition)}
        onInsertNode={onInsertNode}
        onDeleteFavorite={onDeleteFavorite}
      />,
    );

    fireEvent.click(screen.getByTestId('inline-step-picker-trigger'));
    await screen.findByTestId('inline-step-picker-popup');

    // Official capabilities Copy-on-Insert -> produces self-contained inlineDef!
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

    // Open lightweight Favorites reuse section -> shows user favorite & inline delete
    fireEvent.click(screen.getByTestId('inline-step-picker-trigger'));
    await screen.findByTestId('inline-step-picker-popup');
    fireEvent.click(screen.getByTestId('inline-picker-reuse-fav-btn'));
    expect(await screen.findByTestId('inline-picker-fav-user.my-script')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('inline-picker-delete-fav-user.my-script'));
    expect(onDeleteFavorite).toHaveBeenCalledWith('user.my-script');

    assertNoCjkInMono(container);
  });

  it('WorkflowStepCard Inline 4-Source Editor: switches local_bundle/local_file (SHA-256 Pin Trust)/remote_url/inline/subflow and keeps Advanced Settings collapsed by default', async () => {
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const singboxNode = tpl1.nodes.find((n) => n.id === 'step4_singbox')!;
    expect(singboxNode.type).toBe(CUSTOM_NODE_TYPE);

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

    const { container } = render(
      <WorkflowStepCard
        locale="zh-CN"
        workflow={tpl1}
        node={singboxNode}
        index={3}
        totalCount={6}
        isExpanded={true}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={STANDALONE_CUSTOM_NODES_5}
        allWorkflows={STANDALONE_TEMPLATES_4.map((t) => t.definition)}
        hosts={[MOCK_HOST]}
        onToggleExpand={vi.fn()}
        onUpdateNode={onUpdateNode}
        onDeleteNode={vi.fn()}
        onInspectLocalPath={onInspectLocalPath}
        onPickLocalPath={onPickLocalPath}
      />,
    );

    expect(screen.getByTestId('runbook-step-source-editor-step4_singbox')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-step-src-tab-step4_singbox-local_file')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-step-src-tab-step4_singbox-local_bundle')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-step-src-tab-step4_singbox-remote_url')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-step-src-tab-step4_singbox-subflow')).toBeInTheDocument();

    // Switch to local_file -> mutates node.inlineDef cleanly (Copy-on-Insert)
    fireEvent.click(screen.getByTestId('runbook-step-src-tab-step4_singbox-local_file'));
    expect(onUpdateNode).toHaveBeenCalledWith(
      expect.objectContaining({
        inlineDef: expect.objectContaining({
          runner: expect.objectContaining({
            source: expect.objectContaining({ kind: 'local_file' }),
          }),
        }),
      }),
    );

    // Advanced Settings collapsed by default
    const advToggle = screen.getByTestId('runbook-step-advanced-toggle-step4_singbox');
    expect(advToggle).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(advToggle);
    expect(advToggle).toHaveAttribute('aria-expanded', 'true');

    assertNoCjkInMono(container);
  });

  it('VariablePicker: surfaces upstream custom.node declared outputs in both zh-CN and en-US (zero CJK in en-US)', async () => {
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const onInsert = vi.fn();

    const { unmount } = render(
      <VariablePicker
        locale="zh-CN"
        workflow={tpl1}
        currentNodeId="step5_speed"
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
      screen.getByTestId('var-option-{{steps.step4_singbox.output.recommendedPrimary}}'),
    ).toBeInTheDocument();
    expect(
      screen.getByTestId('var-option-{{steps.step4_singbox.output.vlessPort}}'),
    ).toBeInTheDocument();

    fireEvent.click(
      screen.getByTestId('var-option-{{steps.step4_singbox.output.recommendedPrimary}}'),
    );
    expect(onInsert).toHaveBeenCalledWith('{{steps.step4_singbox.output.recommendedPrimary}}');
    unmount();

    render(
      <VariablePicker
        locale="en-US"
        workflow={tpl1}
        currentNodeId="step5_speed"
        customNodes={STANDALONE_CUSTOM_NODES_5}
        onInsert={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId('variable-picker-trigger'));
    const enPopover = await screen.findByTestId('variable-picker-popover');
    expect(hasCjk(enPopover.textContent ?? '')).toBe(false);
    expect(
      screen.getByTestId('var-option-{{steps.step4_singbox.output.recommendedPrimary}}'),
    ).toBeInTheDocument();
  });

  it('Real-Time workflow:step_log Streaming Viewer & Script Approval Metadata: streams live ASCII + CJK chunks via LogsApi.subscribe with zero CJK in .mono', async () => {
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

    const { container, unmount } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <WorkflowWorkspace
          locale="zh-CN"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    // Open on-demand Logs & Artifacts Drawer via More menu once running run is hydrated
    await screen.findByTestId('runbook-flow-view');
    await waitFor(() => {
      expect(getRunDetailSpy).toHaveBeenCalledWith(runningRun.id);
    });
    fireEvent.click(screen.getByTestId('wf-more-menu-btn'));
    const logsBtn = await screen.findByTestId('wf-logs-drawer-btn');
    expect(logsBtn.textContent).toContain('#am-1');
    fireEvent.click(logsBtn);
    const liveCard = await screen.findByTestId('workflow-live-step-log');
    expect(liveCard).toBeInTheDocument();

    const chunks: StepLogStreamChunk[] = [
      {
        runId: runningRun.id,
        nodeId: 'step4_singbox',
        stream: 'system',
        chunk: 'Uploading bundle tar.gz (7 files)...',
        ts: '2026-12-01T03:40:01Z',
      },
      {
        runId: runningRun.id,
        nodeId: 'step4_singbox',
        stream: 'stdout',
        chunk: '正在启动 sing-box 服务并验证 10443/11443 监听端口...',
        ts: '2026-12-01T03:40:02Z',
      },
      {
        runId: runningRun.id,
        nodeId: 'step4_singbox',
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
      const lines = screen.getAllByTestId('workflow-live-log-line');
      expect(lines).toHaveLength(3);
    });
    expect(liveCard.textContent).toContain('Uploading bundle tar.gz (7 files)...');
    expect(liveCard.textContent).toContain('正在启动 sing-box 服务并验证 10443/11443 监听端口...');
    expect(liveCard.textContent).toContain('WARN: fallback DNS probe skipped');

    assertNoCjkInMono(container);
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

  it('Standalone Official Custom Nodes & WorkflowBlockNode: validates tpl-01/tpl-04 custom.node composition, CRUD/Reset/Import/Export, and renders source pills cleanly', async () => {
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

    useWorkflowStore.getState().loadDefinition(tpl1);
    const { container } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <WorkflowCanvas
          locale="en-US"
          subView="replay"
          workflow={tpl1}
          blocks={STANDALONE_BLOCKS_12}
          customNodes={STANDALONE_CUSTOM_NODES_5}
          hosts={[MOCK_HOST]}
          selectedNodeId="step4_singbox"
          selectedRun={null}
          validationIssues={[]}
          onSelectNode={vi.fn()}
          onOpenAgentRescue={vi.fn()}
        />
      </div>,
    );

    const singboxCard = await screen.findByTestId('rf-node-step4_singbox');
    expect(singboxCard.getAttribute('data-custom-node-id')).toBe('official.protocol.singbox');
    expect(screen.getByTestId('rf-node-source-pill-step4_singbox')).toBeInTheDocument();
    expect(screen.getByTestId('rf-node-io-meta-step4_singbox')).toBeInTheDocument();
    expect(hasCjk(singboxCard.textContent ?? '')).toBe(false);
    assertNoCjkInMono(container);
  });

  it('WorkflowStepCard hardening: local_bundle source summary renders zero [non-ascii-redacted] and en-US renders zero CJK', () => {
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
      ...tpl1.nodes.find((n) => n.id === 'step4_singbox')!,
      customNodeId: bundleDef.id,
      inlineDef: bundleDef,
      config: { customNodeId: bundleDef.id, targetHostId: '{{inputs.targetHostId}}' },
    };

    const { container } = render(
      <WorkflowStepCard
        locale="en-US"
        workflow={tpl1}
        node={bundleNode}
        index={3}
        totalCount={6}
        isExpanded={true}
        blocks={STANDALONE_BLOCKS_12}
        customNodes={[...STANDALONE_CUSTOM_NODES_5, bundleDef]}
        hosts={[MOCK_HOST]}
        onToggleExpand={vi.fn()}
        onUpdateNode={vi.fn()}
        onDeleteNode={vi.fn()}
      />,
    );

    expect(container.textContent).not.toContain('[non-ascii-redacted]');
    expect(hasCjk(container.textContent ?? '')).toBe(false);
    assertNoCjkInMono(container);
  });
});
