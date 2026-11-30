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
import { BlockPaletteDrawer } from '../BlockPaletteDrawer';
import { CustomNodeEditorModal } from '../CustomNodeEditorModal';
import { NodeInspector } from '../NodeInspector';
import { useWorkflowStore } from '../useWorkflowStore';
import { VariablePicker } from '../VariablePicker';
import { WorkflowArtifactsPanel } from '../WorkflowArtifactsPanel';
import { WorkflowCanvas } from '../WorkflowCanvas';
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

describe('Wave 19 Custom Node Library, 4-Source Script Engine, Decluttered Inspector & Live Step Log Streaming', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
  });

  it('BlockPaletteDrawer (2-Tier Library): renders 5 official custom nodes + new/import actions, keeps Core Primitives collapsed by default, and wires per-item actions', async () => {
    const userNode: CustomNodeDef = {
      ...structuredClone(STANDALONE_CUSTOM_NODES_5[0]),
      id: 'user.my-script',
      name: '自建探活脚本',
      nameEn: 'Custom Probe Script',
      origin: 'user',
    };
    const customNodes = [...STANDALONE_CUSTOM_NODES_5, userNode];

    const onAddCustomNode = vi.fn();
    const onCreateCustomNode = vi.fn();
    const onEditCustomNode = vi.fn();
    const onDuplicateCustomNode = vi.fn();
    const onExportCustomNode = vi.fn();
    const onDeleteCustomNode = vi.fn();
    const onResetOfficialCustomNode = vi.fn();
    const onImportCustomNodeJson = vi.fn();

    const { container } = render(
      <div style={{ width: 320, height: 720, display: 'flex' }}>
        <BlockPaletteDrawer
          locale="zh-CN"
          blocks={STANDALONE_BLOCKS_12}
          customNodes={customNodes}
          onAddBlock={vi.fn()}
          onAddCustomNode={onAddCustomNode}
          onCreateCustomNode={onCreateCustomNode}
          onEditCustomNode={onEditCustomNode}
          onDuplicateCustomNode={onDuplicateCustomNode}
          onExportCustomNode={onExportCustomNode}
          onDeleteCustomNode={onDeleteCustomNode}
          onResetOfficialCustomNode={onResetOfficialCustomNode}
          onImportCustomNodeJson={onImportCustomNodeJson}
        />
      </div>,
    );

    // Tier 1 shows all 5 official preset custom nodes + user node + create/import buttons
    expect(screen.getByTestId('palette-custom-tier')).toBeInTheDocument();
    for (const def of STANDALONE_CUSTOM_NODES_5) {
      expect(screen.getByTestId(`palette-custom-${def.id}`)).toBeInTheDocument();
    }
    expect(screen.getByTestId('palette-custom-user.my-script')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('palette-new-custom-node-btn'));
    expect(onCreateCustomNode).toHaveBeenCalledTimes(1);

    // Per-item quick actions: Add, Edit, Duplicate, Export, Official Reset, User Delete
    fireEvent.click(screen.getByTestId('palette-add-custom-official.protocol.singbox'));
    expect(onAddCustomNode).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'official.protocol.singbox' }),
    );
    fireEvent.click(screen.getByTestId('palette-edit-custom-official.host.facts'));
    expect(onEditCustomNode).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'official.host.facts' }),
    );
    fireEvent.click(screen.getByTestId('palette-duplicate-custom-official.ip.quality'));
    expect(onDuplicateCustomNode).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'official.ip.quality' }),
    );
    fireEvent.click(screen.getByTestId('palette-export-custom-official.probe.cfsm'));
    expect(onExportCustomNode).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'official.probe.cfsm' }),
    );
    fireEvent.click(screen.getByTestId('palette-reset-custom-official.speedtest.nic'));
    expect(onResetOfficialCustomNode).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'official.speedtest.nic' }),
    );
    fireEvent.click(screen.getByTestId('palette-delete-custom-user.my-script'));
    expect(onDeleteCustomNode).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'user.my-script' }),
    );

    // Inline JSON import popover submits cleanly
    fireEvent.click(screen.getByTestId('palette-import-custom-node-btn'));
    const jsonArea = await screen.findByTestId('palette-import-json-textarea');
    const sampleJson = JSON.stringify({ id: 'user.imported', name: 'Imported Node' });
    fireEvent.change(jsonArea, { target: { value: sampleJson } });
    fireEvent.click(screen.getByTestId('palette-import-json-confirm-btn'));
    await waitFor(() => {
      expect(onImportCustomNodeJson).toHaveBeenCalledWith(sampleJson);
    });

    // Tier 2 Core Primitives starts collapsed by default when custom nodes exist
    const coreToggle = screen.getByTestId('palette-core-primitives-toggle');
    expect(coreToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('palette-cat-trigger')).toBeNull();

    // Expanding Core Primitives exposes all 12 core atomic blocks
    fireEvent.click(coreToggle);
    expect(coreToggle).toHaveAttribute('aria-expanded', 'true');
    for (const blk of STANDALONE_BLOCKS_12) {
      expect(screen.getByTestId(`palette-block-${blk.type}`)).toBeInTheDocument();
    }

    assertNoCjkInMono(container);
  });

  it('CustomNodeEditorModal: supports all 4 script sources (local_bundle, local_file w/ SHA-256 Pin Trust, remote_url, inline), subflow, and Inputs/Outputs builders', async () => {
    const savedDefs: CustomNodeDef[] = [];
    const onSave = vi.fn((def: CustomNodeDef) => {
      savedDefs.push(def);
    });
    const fakeBundleMeta: LocalScriptMeta = {
      path: 'W:\\scripts\\singbox-manual',
      exists: true,
      isDir: true,
      sizeBytes: 24576,
      sha256: 'a'.repeat(64),
      fileCount: 7,
      previewLines: ['#!/usr/bin/env bash', '# 目录包说明：部署纯 sing-box'],
      detectedInterpreter: 'bash',
    };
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
    const onInspectLocalPath = vi.fn(async (_path: string, isDir: boolean) =>
      isDir ? fakeBundleMeta : fakeFileMeta,
    );
    const onPickLocalPath = vi.fn(async (mode: 'file' | 'dir') =>
      mode === 'dir' ? fakeBundleMeta.path : fakeFileMeta.path,
    );

    const { baseElement } = render(
      <CustomNodeEditorModal
        open={true}
        locale="zh-CN"
        initialNode={null}
        workflows={STANDALONE_TEMPLATES_4.map((t) => t.definition)}
        onOpenChange={vi.fn()}
        onSave={onSave}
        onInspectLocalPath={onInspectLocalPath}
        onPickLocalPath={onPickLocalPath}
      />,
    );

    expect(await screen.findByTestId('custom-node-editor-modal')).toBeInTheDocument();

    // 1. local_bundle mode + Browse + Inspect metadata preview (CJK-safe!)
    fireEvent.click(screen.getByTestId('custom-node-source-local_bundle'));
    expect(screen.getByTestId('custom-node-panel-local_bundle')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('custom-node-browse-dir-btn'));
    await waitFor(() => {
      expect(onPickLocalPath).toHaveBeenCalledWith('dir');
      expect(onInspectLocalPath).toHaveBeenCalledWith(fakeBundleMeta.path, true);
      expect(screen.getByTestId('custom-node-local-meta')).toHaveTextContent('7 files');
    });
    assertNoCjkInMono(baseElement);

    // 2. remote_url mode (script & git_repo)
    fireEvent.click(screen.getByTestId('custom-node-source-remote_url'));
    expect(screen.getByTestId('custom-node-panel-remote_url')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('custom-node-remote-kind-git_repo'));
    expect(screen.getByTestId('custom-node-git-ref')).toBeInTheDocument();
    expect(screen.getByTestId('custom-node-remote-entry')).toBeInTheDocument();

    // 3. inline mode
    fireEvent.click(screen.getByTestId('custom-node-source-inline'));
    expect(screen.getByTestId('custom-node-panel-inline')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('custom-node-inline-script'), {
      target: { value: 'echo ok' },
    });

    // 4. subflow mode
    fireEvent.click(screen.getByTestId('custom-node-source-subflow'));
    expect(screen.getByTestId('custom-node-panel-subflow')).toBeInTheDocument();
    expect(screen.getByTestId('custom-node-subflow-select')).toBeInTheDocument();

    // 5. local_file mode + Inspect live SHA-256 + 1-click Pin Trust + Inputs/Outputs builders -> Save
    fireEvent.click(screen.getByTestId('custom-node-source-local_file'));
    expect(screen.getByTestId('custom-node-panel-local_file')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('custom-node-name-input'), {
      target: { value: '自定义探针安装器' },
    });
    fireEvent.change(screen.getByTestId('custom-node-id-input'), {
      target: { value: 'user.cfsm-local' },
    });
    fireEvent.change(screen.getByTestId('custom-node-file-path'), {
      target: { value: fakeFileMeta.path },
    });
    fireEvent.click(screen.getByTestId('custom-node-inspect-btn'));
    const shaBadge = await screen.findByTestId('custom-node-sha256-badge');
    expect(shaBadge.textContent).toContain('deadbeef0123');

    fireEvent.click(screen.getByTestId('custom-node-pin-trust-btn'));
    expect(await screen.findByTestId('custom-node-sha-trusted')).toBeInTheDocument();

    // Declare Input (with ENV & CLI flag) and Output (stdout_json w/ JSONPath)
    fireEvent.click(screen.getByTestId('custom-node-add-input-btn'));
    fireEvent.change(screen.getByTestId('custom-node-input-key-0'), {
      target: { value: 'agentPort' },
    });
    fireEvent.change(screen.getByTestId('custom-node-input-label-0'), {
      target: { value: '探针端口' },
    });
    fireEvent.change(screen.getByTestId('custom-node-input-env-0'), {
      target: { value: 'AGENT_PORT' },
    });
    fireEvent.change(screen.getByTestId('custom-node-input-flag-0'), {
      target: { value: '--port' },
    });

    fireEvent.click(screen.getByTestId('custom-node-add-output-btn'));
    fireEvent.change(screen.getByTestId('custom-node-output-key-1'), {
      target: { value: 'agentVersion' },
    });
    fireEvent.change(screen.getByTestId('custom-node-output-label-1'), {
      target: { value: '探针版本' },
    });
    fireEvent.change(screen.getByTestId('custom-node-output-path-1'), {
      target: { value: 'version' },
    });

    fireEvent.click(screen.getByTestId('custom-node-save-btn'));
    await waitFor(() => {
      expect(onSave).toHaveBeenCalledTimes(1);
    });

    const saved = savedDefs[0];
    expect(saved.id).toBe('user.cfsm-local');
    expect(saved.runner.kind).toBe('script_remote');
    expect(saved.runner.source?.kind).toBe('local_file');
    expect(saved.runner.source?.localPath).toBe(fakeFileMeta.path);
    expect(saved.runner.source?.trustedSha256).toBe(fakeFileMeta.sha256);
    expect(saved.inputs[0]).toMatchObject({
      key: 'agentPort',
      envName: 'AGENT_PORT',
      cliFlag: '--port',
    });
    expect(saved.outputs[1]).toMatchObject({
      key: 'agentVersion',
      extractor: 'stdout_json',
      path: 'version',
    });

    assertNoCjkInMono(baseElement);
  });

  it('Decluttered NodeInspector: shows clean primary view for custom.node and hides low-level engineering fields behind default-collapsed inspector-advanced-toggle', () => {
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const singboxNode = tpl1.nodes.find((n) => n.id === 'step4_singbox')!;
    expect(singboxNode.type).toBe(CUSTOM_NODE_TYPE);
    expect(singboxNode.customNodeId).toBe('official.protocol.singbox');

    const onEditCustomNode = vi.fn();
    const { container } = render(
      <div style={{ width: 340, height: 760, display: 'flex' }}>
        <NodeInspector
          locale="zh-CN"
          mode="authoring"
          workflow={tpl1}
          blocks={STANDALONE_BLOCKS_12}
          customNodes={STANDALONE_CUSTOM_NODES_5}
          hosts={[MOCK_HOST]}
          selectedNode={singboxNode}
          blockMeta={null}
          selectedRun={null}
          validationIssues={[]}
          onUpdateNode={vi.fn()}
          onAddEdge={vi.fn()}
          onRemoveEdge={vi.fn()}
          onDeleteNode={vi.fn()}
          onOpenAgentRescue={vi.fn()}
          onEditCustomNode={onEditCustomNode}
        />
      </div>,
    );

    // Primary view shows Title, Script Source summary card + 1-click switch button, Declared Inputs, and Outputs preview
    expect(screen.getByTestId('inspector-custom-primary')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-custom-source-card')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-custom-inputs')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-custom-outputs-preview')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-custom-outputs-preview').textContent).toContain(
      'recommendedPrimary',
    );
    expect(screen.getByTestId('inspector-custom-outputs-preview').textContent).toContain(
      'vlessPort',
    );

    // Clicking "查看 / 切换脚本来源" opens CustomNodeEditorModal for this custom node
    fireEvent.click(screen.getByTestId('inspector-edit-custom-source-btn'));
    expect(onEditCustomNode).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'official.protocol.singbox' }),
    );

    // Low-level engineering fields MUST be hidden behind default-collapsed Advanced Settings
    const advToggle = screen.getByTestId('inspector-advanced-toggle');
    expect(advToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('inspector-target-select')).toBeNull();
    expect(screen.queryByTestId('inspector-policy-onfail')).toBeNull();
    expect(screen.queryByTestId('inspector-policy-timeout')).toBeNull();
    expect(screen.queryByTestId('inspector-add-edge-btn')).toBeNull();

    // Expanding Advanced Settings reveals target, concurrency presets, fail policy, timeout, and outgoing edges
    fireEvent.click(advToggle);
    expect(advToggle).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('inspector-target-select')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-policy-onfail')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-policy-timeout')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-add-edge-btn')).toBeInTheDocument();

    assertNoCjkInMono(container);
  });

  it('VariablePicker: surfaces upstream custom.node declared outputs in both zh-CN and en-US (zero CJK in en-US)', async () => {
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const onInsert = vi.fn();

    // Step 5 sits downstream of step1_facts (official.host.facts) and step4_singbox (official.protocol.singbox)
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

    // Verify en-US rendering has zero CJK leakage inside VariablePicker popover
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
    vi.spyOn(bridge.WorkflowApi, 'getRunDetail').mockResolvedValue(runningRun);
    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([
      structuredClone(STANDALONE_TEMPLATES_4[0].definition),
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

    // Switch to Replay tab once the running run is hydrated, then verify LiveStepLogCard
    const replayTab = await screen.findByTestId('wf-tab-replay');
    await waitFor(() => {
      expect(replayTab.textContent).toContain('#am-1');
    });
    fireEvent.click(replayTab);
    const liveCard = await screen.findByTestId('workflow-live-step-log');
    expect(liveCard).toBeInTheDocument();

    // Emit live ASCII + CJK chunks over workflow:step_log subscription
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

    // CJK log lines MUST render in sans-serif, never inside .mono
    assertNoCjkInMono(container);
    unmount();

    // Also verify ResumableApprovalCard displays local/remote script path + SHA-256 fingerprint cleanly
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

  it('Standalone 5 Official Custom Nodes & WorkflowBlockNode: validates tpl-01/tpl-04 custom.node composition, CRUD/Reset/Import/Export, and renders source pills cleanly', async () => {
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

    // CRUD + Duplicate + Export + Import + Official Reset round-trip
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

    // tpl-01 & tpl-04 compose official custom.node definitions and pass client validation with 0 errors
    const tpl1 = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
    const tpl4 = structuredClone(STANDALONE_TEMPLATES_4[3].definition);
    expect(validateWorkflowClient(tpl1).valid).toBe(true);
    expect(validateWorkflowClient(tpl4).valid).toBe(true);

    // Render tpl-01 custom.node cards on WorkflowCanvas and verify Script Source pill + I/O chips + 0 CJK in .mono
    useWorkflowStore.getState().loadDefinition(tpl1);
    const { container } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <WorkflowCanvas
          locale="en-US"
          subView="canvas"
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

  it('NodeInspector hardening: local_bundle source summary renders zero [non-ascii-redacted] and en-US localizes custom.node select options cleanly', () => {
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
      config: { customNodeId: bundleDef.id, targetHostId: '{{inputs.targetHostId}}' },
    };
    const ipqNode = tpl1.nodes.find((n) => n.id === 'step2_ipq')!;

    const { rerender, container } = render(
      <div style={{ width: 340, height: 760, display: 'flex' }}>
        <NodeInspector
          locale="en-US"
          mode="authoring"
          workflow={tpl1}
          blocks={STANDALONE_BLOCKS_12}
          customNodes={[...STANDALONE_CUSTOM_NODES_5, bundleDef]}
          hosts={[MOCK_HOST]}
          selectedNode={bundleNode}
          blockMeta={null}
          selectedRun={null}
          validationIssues={[]}
          onUpdateNode={vi.fn()}
          onAddEdge={vi.fn()}
          onRemoveEdge={vi.fn()}
          onDeleteNode={vi.fn()}
          onOpenAgentRescue={vi.fn()}
        />
      </div>,
    );

    const sourceCard = screen.getByTestId('inspector-custom-source-card');
    expect(sourceCard.textContent).toContain('W:\\scripts\\singbox-manual | bash ./install.sh');
    expect(sourceCard.textContent).not.toContain('[non-ascii-redacted]');
    assertNoCjkInMono(container);

    // Switch to official.ip.quality in en-US and verify select option label has zero CJK leakage
    rerender(
      <div style={{ width: 340, height: 760, display: 'flex' }}>
        <NodeInspector
          locale="en-US"
          mode="authoring"
          workflow={tpl1}
          blocks={STANDALONE_BLOCKS_12}
          customNodes={[...STANDALONE_CUSTOM_NODES_5, bundleDef]}
          hosts={[MOCK_HOST]}
          selectedNode={ipqNode}
          blockMeta={null}
          selectedRun={null}
          validationIssues={[]}
          onUpdateNode={vi.fn()}
          onAddEdge={vi.fn()}
          onRemoveEdge={vi.fn()}
          onDeleteNode={vi.fn()}
          onOpenAgentRescue={vi.fn()}
        />
      </div>,
    );
    const ipVersionSelect = screen.getByTestId('inspector-custom-input-ipVersion');
    expect(hasCjk(ipVersionSelect.textContent ?? '')).toBe(false);
    assertNoCjkInMono(container);
  });
});
