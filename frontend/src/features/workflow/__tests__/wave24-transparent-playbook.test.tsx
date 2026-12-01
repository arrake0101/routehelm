import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as bridge from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  STANDALONE_CUSTOM_NODES_5,
  STANDALONE_TEMPLATES_4,
  standalonePreviewWorkflowPlan,
} from '@/lib/workflow-standalone';
import type { WorkflowDefinition } from '@/lib/workflow-types';
import { WorkflowWorkspace } from '../WorkflowWorkspace';
import { installReactFlowJsdomMocks } from './reactflow-test-utils';

const BANNED_JARGON_RE =
  /\bVPS\b|\bHostFacts\b|\bHITL\b|金丝雀|积木|验货|落盘|硬熔断|物理网卡真连|patch_blocked_lxc/;

const MOCK_HOSTS: bridge.HostRecord[] = [
  {
    id: 'jp-tokyo-01',
    name: 'JP-Tokyo-01',
    host: '203.0.113.10',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp-tokyo-01',
    hostKeyFp: '',
    tagsJson: '[]',
    role: 'direct',
    provider: 'Vultr',
    region: 'Tokyo',
    expireDate: '',
    monthlyBwGb: 2000,
    usedBwGb: 120,
    status: 'online',
    lastRttMs: 36,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    sshRouteMode: 'system',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  },
  {
    id: 'sg-bgp-02',
    name: 'SG-BGP-02',
    host: '198.51.100.22',
    port: 2222,
    username: 'ubuntu',
    credRef: 'vault://ssh/sg-bgp-02',
    hostKeyFp: '',
    tagsJson: '[]',
    role: 'relay',
    provider: 'Bandwagon',
    region: 'Singapore',
    expireDate: '',
    monthlyBwGb: 1000,
    usedBwGb: 80,
    status: 'online',
    lastRttMs: 52,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    sshRouteMode: 'proxy',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  },
];

function assertStrictHygiene(root: ParentNode, locale: 'zh-CN' | 'en-US'): void {
  const fullText = root.textContent ?? '';
  expect(fullText).not.toContain('[non-ascii-redacted]');
  expect(fullText).not.toMatch(BANNED_JARGON_RE);
  if (locale === 'en-US') {
    expect(hasCjk(fullText), `CJK leaked in en-US: ${fullText.slice(0, 300)}`).toBe(false);
  }
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    const txt = el.textContent ?? '';
    expect(hasCjk(txt), `CJK leaked into mono element: ${txt}`).toBe(false);
  }
}

describe('Wave 24 Clean-Slate Transparent Ops Playbook Workspace', () => {
  let restoreMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreMocks = installReactFlowJsdomMocks();
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);
    vi.spyOn(bridge.ConnectorsApi, 'list').mockResolvedValue([]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreMocks?.();
    restoreMocks = null;
  });

  it('2-Column Clean Layout + Host-First Auto-Bind Bar + Live Batched previewWorkflowPlan + Per-Step Host Override (Zero Duplicate Host Input)', async () => {
    const unboundWf: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-w24-transparent',
      isOfficial: false,
      name: '透明上线剧本',
      targetHostIds: [],
    };
    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([unboundWf]);
    const previewBatchSpy = vi
      .spyOn(bridge.WorkflowApi, 'previewWorkflowPlan')
      .mockImplementation(async (req) =>
        standalonePreviewWorkflowPlan(req, {
          hosts: MOCK_HOSTS,
          connectors: [],
        }),
      );
    const previewSingleSpy = vi.spyOn(bridge.WorkflowApi, 'previewStepPlan');

    const { container } = render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="zh-CN"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    // 1. Clean 2-column layout: 220px sidebar with ZERO permanent templates + ZERO right-side outline rail
    const sidebar = await screen.findByTestId('workflow-sidebar');
    expect(sidebar.className).toContain('w-[220px]');
    expect(screen.queryByTestId('wf-sidebar-template-tpl-01-deploy-speedtest')).not.toBeInTheDocument();
    expect(screen.queryByTestId('runbook-outline')).not.toBeInTheDocument();
    expect(screen.queryByTestId('workflow-canvas-root')).not.toBeInTheDocument();

    // 2. Host-First Bar auto-binds first real host (JP-Tokyo-01 · 203.0.113.10:22)
    const hostsBar = await screen.findByTestId('playbook-hosts-bar');
    await waitFor(() => {
      expect(hostsBar.textContent).toContain('JP-Tokyo-01');
      expect(hostsBar.textContent).toContain('203.0.113.10:22');
    });

    // 3. Single batched previewWorkflowPlan call (0 N+1 previewStepPlan calls!) populates always-visible Block 2 previews
    await waitFor(() => {
      expect(previewBatchSpy).toHaveBeenCalled();
    });
    expect(previewSingleSpy).not.toHaveBeenCalled();

    const step1Preview = await screen.findByTestId('runbook-step-plan-preview-step1_facts');
    expect(step1Preview.textContent).toContain('JP-Tokyo-01');
    const step1Exact = await screen.findByTestId('runbook-step-exact-content-step1_facts');
    expect(step1Exact.textContent ?? '').not.toMatch(/echo\s+["']?placeholder/i);

    // 4. Switch playbook host via Host-First Picker -> updates bar & re-triggers batched previewWorkflowPlan
    const callsBeforeHostSwitch = previewBatchSpy.mock.calls.length;
    fireEvent.click(screen.getByTestId('playbook-hosts-picker-btn'));
    await screen.findByTestId('playbook-hosts-picker-popup');
    fireEvent.click(screen.getByTestId('playbook-host-only-sg-bgp-02'));

    await waitFor(() => {
      expect(screen.getByTestId('playbook-hosts-bar').textContent).toContain('SG-BGP-02');
      expect(screen.getByTestId('playbook-hosts-bar').textContent).toContain('198.51.100.22:2222');
      expect(previewBatchSpy.mock.calls.length).toBeGreaterThan(callsBeforeHostSwitch);
    });
    const lastReq = previewBatchSpy.mock.calls.at(-1)?.[0];
    expect(lastReq?.workflow.targetHostIds).toEqual(['sg-bgp-02']);

    // 5. Per-step clickable header target badge overrides single step back to JP-Tokyo-01 (node.hostId)
    const callsBeforeOverride = previewBatchSpy.mock.calls.length;
    fireEvent.click(screen.getByTestId('runbook-step-target-badge-step1_facts'));
    await screen.findByTestId('runbook-step-host-picker-popup-step1_facts');
    fireEvent.click(screen.getByTestId('runbook-step-host-pick-step1_facts-jp-tokyo-01'));

    await waitFor(() => {
      expect(previewBatchSpy.mock.calls.length).toBeGreaterThan(callsBeforeOverride);
    });
    const overrideReq = previewBatchSpy.mock.calls.at(-1)?.[0];
    const overriddenNode = overrideReq?.workflow.nodes.find((n) => n.id === 'step1_facts');
    expect(overriddenNode?.hostId).toBe('jp-tokyo-01');

    // 6. Expanding Edit mode renders ZERO duplicate Target Host text box
    fireEvent.click(screen.getByTestId('runbook-step-expand-step1_facts'));
    expect(await screen.findByTestId('runbook-step-editor-step1_facts')).toBeInTheDocument();
    expect(screen.queryByTestId('runbook-step-hostref-step1_facts')).not.toBeInTheDocument();

    assertStrictHygiene(container, 'zh-CN');
  });

  it('NewPlaybookModal (+ New -> Blank / AI 1-Liner / 4 Starters with Upfront Real Host Binding) + More Menu Schedule Settings Dialog', async () => {
    const existingWf: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[3].definition),
      id: 'wf-existing-audit',
      isOfficial: false,
      name: 'Existing Host Audit',
      targetHostIds: ['jp-tokyo-01'],
      cronExpr: '0 * * * *',
      cronEnabled: false,
    };
    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([existingWf]);
    const setCronSpy = vi
      .spyOn(bridge.WorkflowApi, 'setCronEnabled')
      .mockResolvedValue({ ...existingWf, cronEnabled: true });
    const onAskAgent = vi.fn();

    const { container } = render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="en-US"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={onAskAgent}
        />
      </div>,
    );

    await screen.findByTestId('runbook-flow-view');

    // 1. Open More overflow menu -> open Schedule Settings dialog -> enable Cron
    fireEvent.click(screen.getByTestId('wf-more-menu-btn'));
    fireEvent.click(await screen.findByTestId('wf-schedule-menu-item'));
    const schedDialog = await screen.findByTestId('wf-schedule-dialog');
    expect(schedDialog).toBeInTheDocument();
    fireEvent.click(within(schedDialog).getByTestId('wf-schedule-switch'));
    await waitFor(() => {
      expect(setCronSpy).toHaveBeenCalledWith(existingWf.id, '0 * * * *', true);
    });
    fireEvent.click(within(schedDialog).getByTestId('wf-schedule-save-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('wf-schedule-dialog')).not.toBeInTheDocument();
    });

    // 2. Click "+ New" -> NewPlaybookModal offers Blank, AI 1-liner, and 4 compact single-line starters
    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    const modal = await screen.findByTestId('new-playbook-modal');
    expect(within(modal).getByTestId('new-playbook-host-select')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-01-deploy-speedtest')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-02-batch-audit-rank')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-03-cron-patrol-heal')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-04-host-inspect')).toBeInTheDocument();

    // 3. Submit AI 1-liner inside NewPlaybookModal -> forwards bound real hostId & prompt to Agent
    fireEvent.change(within(modal).getByTestId('new-playbook-ai-input'), {
      target: { value: 'Check disk usage and restart nginx safely' },
    });
    fireEvent.click(within(modal).getByTestId('new-playbook-ai-btn'));
    expect(onAskAgent).toHaveBeenCalledWith(
      expect.objectContaining({
        hostIds: ['jp-tokyo-01'],
        prompt: 'Check disk usage and restart nginx safely',
      }),
    );

    // 4. Reopen "+ New" -> create Blank Playbook -> renders Empty Hero & preserves bound real host
    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    const modal2 = await screen.findByTestId('new-playbook-modal');
    fireEvent.click(within(modal2).getByTestId('new-playbook-blank-btn'));
    expect(await screen.findByTestId('runbook-empty-hero')).toBeInTheDocument();
    expect(screen.getByTestId('playbook-hosts-bar').textContent).toContain('JP-Tokyo-01');

    // 5. Dual-locale en-US strict hygiene: 0 CJK, 0 banned jargon, 0 CJK-in-mono
    assertStrictHygiene(container, 'en-US');
  });

  it('Renders Native Engine badge for Go native_probe engineMode and keeps Chinese targetPath out of .mono without [non-ascii-redacted]', async () => {
    const wf = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-w24-review-card',
      isOfficial: false,
      name: '审查回归剧本',
      targetHostIds: ['jp-tokyo-01'],
      nodes: [
        {
          id: 'trig_1',
          type: 'trigger.form',
          label: '手动启动',
          target: 'memory' as const,
          position: { x: 40, y: 40 },
          config: {},
        },
        {
          id: 'step_native',
          type: 'custom.node',
          customNodeId: 'official.host.facts',
          label: '采集主机画像',
          target: 'host' as const,
          position: { x: 40, y: 160 },
          config: {},
        },
        {
          id: 'step_cjk_path',
          type: 'sftp.render',
          label: '写入中文路径配置',
          target: 'host' as const,
          position: { x: 40, y: 280 },
          config: { remotePath: '/opt/运维脚本/config.json', template: '{"ok":true}' },
        },
      ],
      edges: [
        { id: 'e1', source: 'trig_1', sourceHandle: 'out', target: 'step_native' },
        { id: 'e2', source: 'step_native', sourceHandle: 'out', target: 'step_cjk_path' },
      ],
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wf]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(structuredClone(MOCK_HOSTS));
    vi.spyOn(bridge.WorkflowApi, 'previewWorkflowPlan').mockResolvedValue({
      step_native: {
        nodeId: 'step_native',
        targetKind: 'host',
        resolvedHosts: [
          {
            id: 'jp-tokyo-01',
            name: 'JP-Tokyo-01',
            address: '203.0.113.10',
            sshRouteMode: 'system',
            inherited: true,
          },
        ],
        actionSummary: '在主机 JP-Tokyo-01 上只读采集系统画像',
        exactContentKind: 'shell_script',
        exactContent: 'uname -a',
        contentLang: 'bash',
        riskLevel: 'read_only',
        requiresApproval: false,
        engineMode: 'native_probe',
      },
      step_cjk_path: {
        nodeId: 'step_cjk_path',
        targetKind: 'host',
        resolvedHosts: [
          {
            id: 'jp-tokyo-01',
            name: 'JP-Tokyo-01',
            address: '203.0.113.10',
            sshRouteMode: 'system',
            inherited: true,
          },
        ],
        actionSummary: '向主机写入中文路径配置',
        exactContentKind: 'file_write',
        exactContent: '{"ok":true}',
        contentLang: 'json',
        targetPath: '/opt/运维脚本/config.json',
        riskLevel: 'write_confirm',
        requiresApproval: true,
        engineMode: 'atomic_block',
      },
    });

    const { container } = render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="zh-CN"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    const nativeCard = await screen.findByTestId('runbook-step-card-step_native');
    await waitFor(() => {
      expect(nativeCard.textContent ?? '').toContain('原生引擎');
    });

    const cjkCard = screen.getByTestId('runbook-step-card-step_cjk_path');
    expect(cjkCard.textContent ?? '').toContain('/opt/运维脚本/config.json');
    expect(cjkCard.textContent ?? '').not.toContain('[non-ascii-redacted]');
    assertStrictHygiene(container, 'zh-CN');
  });
});
