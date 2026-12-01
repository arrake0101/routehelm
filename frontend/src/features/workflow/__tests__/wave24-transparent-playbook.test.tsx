import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as bridge from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  STANDALONE_CUSTOM_NODES_5,
  STANDALONE_TEMPLATES_4,
  standalonePreviewWorkflowPlan,
  standaloneResolveHostSelector,
} from '@/lib/workflow-standalone';
import type { WorkflowDefinition } from '@/lib/workflow-types';
import { WorkflowWorkspace } from '../WorkflowWorkspace';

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
    tagsJson: '["落地"]',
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
    tagsJson: '["中转"]',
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

describe('Wave 24–25 Clean 2-Column Host-First Playbook & StepDetailModal Transparent Preview Regressions', () => {
  beforeEach(() => {
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);
    vi.spyOn(bridge.ConnectorsApi, 'list').mockResolvedValue([]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);
    vi.spyOn(bridge.WorkflowApi, 'resolveHostSelector').mockImplementation(async (sel) =>
      standaloneResolveHostSelector(sel, MOCK_HOSTS),
    );
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('2-Column Clean Layout + Host-First Auto-Bind Bar + HostSelectorModal Switch + StepDetailModal On-Demand Raw Command & Per-Step Override', async () => {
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

    // 1. Clean 2-column layout: 208px sidebar with ZERO permanent templates + ZERO right-side outline + ZERO code walls
    const sidebar = await screen.findByTestId('workflow-sidebar');
    expect(sidebar.className).toContain('w-[208px]');
    expect(screen.queryByTestId('wf-sidebar-template-tpl-01-deploy-speedtest')).not.toBeInTheDocument();
    expect(screen.queryByTestId('runbook-outline')).not.toBeInTheDocument();
    expect(screen.queryByTestId('workflow-canvas-root')).not.toBeInTheDocument();
    expect(container.querySelectorAll('pre').length).toBe(0);

    // 2. Host-First Bar auto-binds first real host (JP-Tokyo-01 · 203.0.113.10:22)
    const hostsBar = await screen.findByTestId('playbook-hosts-bar');
    await waitFor(() => {
      expect(hostsBar.textContent).toContain('JP-Tokyo-01');
      expect(hostsBar.textContent).toContain('203.0.113.10');
    });

    // 3. Single batched previewWorkflowPlan call (0 N+1 previewStepPlan calls!)
    await waitFor(() => {
      expect(previewBatchSpy).toHaveBeenCalled();
    });
    expect(previewSingleSpy).not.toHaveBeenCalled();

    // 4. Switch playbook host via HostSelectorModal -> updates bar & re-triggers batched previewWorkflowPlan
    const callsBeforeHostSwitch = previewBatchSpy.mock.calls.length;
    fireEvent.click(screen.getByTestId('playbook-hosts-picker-btn'));
    const hostModal = await screen.findByTestId('host-selector-modal');
    fireEvent.click(within(hostModal).getByTestId('host-selector-clear'));
    fireEvent.click(within(hostModal).getByTestId('host-selector-row-sg-bgp-02'));
    fireEvent.click(within(hostModal).getByTestId('host-selector-apply-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('playbook-hosts-bar').textContent).toContain('SG-BGP-02');
      expect(screen.getByTestId('playbook-hosts-bar').textContent).toContain('198.51.100.22:2222');
      expect(previewBatchSpy.mock.calls.length).toBeGreaterThan(callsBeforeHostSwitch);
    });
    const lastReq = previewBatchSpy.mock.calls.at(-1)?.[0];
    expect(lastReq?.workflow.targetHostIds).toEqual(['sg-bgp-02']);

    // 5. Open StepDetailModal on step1_facts -> raw command collapsed by default -> expand to inspect real command
    fireEvent.click(screen.getByTestId('runbook-step-row-step1_facts'));
    const stepModal = await screen.findByTestId('step-detail-modal');
    expect(within(stepModal).queryByTestId('step-modal-raw-cmd-panel')).not.toBeInTheDocument();
    fireEvent.click(within(stepModal).getByTestId('step-modal-toggle-raw-cmd'));
    const rawCode = await within(stepModal).findByTestId('step-modal-raw-cmd-code');
    expect(rawCode.textContent ?? '').not.toMatch(/echo\s+["']?placeholder/i);

    // 6. Per-step host override inside StepDetailModal -> opens HostSelectorModal in step-override mode
    const callsBeforeOverride = previewBatchSpy.mock.calls.length;
    fireEvent.click(within(stepModal).getByTestId('step-modal-change-host-btn'));
    const overrideModal = await screen.findByTestId('host-selector-modal');
    fireEvent.click(within(overrideModal).getByTestId('host-selector-row-jp-tokyo-01'));
    fireEvent.click(within(overrideModal).getByTestId('host-selector-apply-btn'));

    await waitFor(() => {
      expect(previewBatchSpy.mock.calls.length).toBeGreaterThan(callsBeforeOverride);
    });
    const overrideReq = previewBatchSpy.mock.calls.at(-1)?.[0];
    const overriddenNode = overrideReq?.workflow.nodes.find((n) => n.id === 'step1_facts');
    expect(overriddenNode?.hostId).toBe('jp-tokyo-01');

    assertStrictHygiene(container, 'zh-CN');
  });

  it('NewPlaybookModal (+ New -> Blank / AI 1-Liner / 4 Starters / /flow CTA) + Topbar Simple Cron Modal', async () => {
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
      .mockResolvedValue({ ...existingWf, cronEnabled: true, cronExpr: '0 3 * * *' });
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

    // 1. Open topbar Simple Cron Modal -> pick Daily 03:00 -> save
    fireEvent.click(screen.getByTestId('wf-cron-btn'));
    const cronModal = await screen.findByTestId('wf-cron-modal');
    fireEvent.click(within(cronModal).getByTestId('wf-cron-preset-0_3_*_*_*'));
    fireEvent.click(within(cronModal).getByTestId('wf-cron-save-btn'));
    await waitFor(() => {
      expect(setCronSpy).toHaveBeenCalledWith(existingWf.id, '0 3 * * *', true);
      expect(screen.queryByTestId('wf-cron-modal')).not.toBeInTheDocument();
    });

    // 2. Click "+ New" -> NewPlaybookModal offers Blank, AI 1-liner, 4 starters & /flow CTA
    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    const modal = await screen.findByTestId('new-playbook-modal');
    expect(within(modal).getByTestId('new-playbook-host-select')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-01-deploy-speedtest')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-02-batch-audit-rank')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-03-cron-patrol-heal')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-starter-tpl-04-host-inspect')).toBeInTheDocument();
    expect(within(modal).getByTestId('new-playbook-goto-agent-btn')).toBeInTheDocument();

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

    // 4. Reopen "+ New" -> create Blank Playbook -> renders clean empty state & preserves bound real host
    fireEvent.click(screen.getByTestId('wf-sidebar-new-btn'));
    const modal2 = await screen.findByTestId('new-playbook-modal');
    fireEvent.click(within(modal2).getByTestId('new-playbook-blank-btn'));
    expect(await screen.findByTestId('runbook-empty-state')).toBeInTheDocument();
    expect(screen.getByTestId('playbook-hosts-bar').textContent).toContain('JP-Tokyo-01');

    // 5. Dual-locale en-US strict hygiene: 0 CJK, 0 banned jargon, 0 CJK-in-mono
    assertStrictHygiene(container, 'en-US');
  });

  it('Keeps Chinese targetPath out of .mono without [non-ascii-redacted] inside StepDetailModal preview', async () => {
    const wf: WorkflowDefinition = {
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
          target: 'memory',
          position: { x: 40, y: 40 },
          config: {},
        },
        {
          id: 'step_cjk_path',
          type: 'sftp.render',
          label: '写入中文路径配置',
          target: 'host',
          position: { x: 40, y: 280 },
          config: { remotePath: '/opt/运维脚本/config.json', template: '{"ok":true}' },
        },
      ],
      edges: [{ id: 'e1', source: 'trig_1', sourceHandle: 'out', target: 'step_cjk_path' }],
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wf]);
    vi.spyOn(bridge.WorkflowApi, 'previewWorkflowPlan').mockResolvedValue({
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
        actionSummary: '写入 /opt/运维脚本/config.json',
        exactContentKind: 'file_write',
        exactContent: '{"ok":true}',
        contentLang: 'json',
        targetPath: '/opt/运维脚本/config.json',
        riskLevel: 'write_confirm',
        requiresApproval: true,
        engineMode: 'sftp_render',
      },
    });

    render(
      <div style={{ width: 1280, height: 800, display: 'flex' }}>
        <WorkflowWorkspace
          locale="zh-CN"
          seed={null}
          onClearSeed={vi.fn()}
          onAskAgent={vi.fn()}
        />
      </div>,
    );

    const row = await screen.findByTestId('runbook-step-row-step_cjk_path');
    fireEvent.click(row);
    const stepModal = await screen.findByTestId('step-detail-modal');
    fireEvent.click(within(stepModal).getByTestId('step-modal-toggle-raw-cmd'));
    await within(stepModal).findByTestId('step-modal-raw-cmd-panel');
    expect(stepModal.textContent).toContain('/opt/运维脚本/config.json');
    assertStrictHygiene(stepModal, 'zh-CN');
  });
});
