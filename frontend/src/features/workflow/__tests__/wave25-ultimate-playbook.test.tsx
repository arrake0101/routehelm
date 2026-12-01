import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import * as bridge from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  STANDALONE_CUSTOM_NODES_5,
  STANDALONE_TEMPLATES_4,
  createStandaloneSampleRun,
  standaloneGetTrustOverview,
  standalonePreviewWorkflowPlan,
  standaloneResolveHostSelector,
} from '@/lib/workflow-standalone';
import type { RunDetail, WorkflowDefinition } from '@/lib/workflow-types';
import { WorkflowWorkspace } from '../WorkflowWorkspace';

const BANNED_JARGON_RE =
  /\bVPS\b|\bHostFacts\b|\bHITL\b|金丝雀|积木|验货|落盘|硬熔断|物理网卡真连|patch_blocked_lxc/;

const FLEET_HOSTS: bridge.HostRecord[] = [
  {
    id: 'jp-tokyo-01',
    name: 'JP-Tokyo-01',
    host: '203.0.113.11',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp-tokyo-01',
    hostKeyFp: '',
    tagsJson: '["落地","日本"]',
    role: 'direct',
    provider: 'Vultr',
    region: '日本',
    expireDate: '',
    monthlyBwGb: 2000,
    usedBwGb: 100,
    status: 'online',
    lastRttMs: 32,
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
    id: 'jp-osaka-02',
    name: 'JP-Osaka-02',
    host: '203.0.113.12',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp-osaka-02',
    hostKeyFp: '',
    tagsJson: '["落地","日本"]',
    role: 'direct',
    provider: 'Linode',
    region: '日本',
    expireDate: '',
    monthlyBwGb: 2000,
    usedBwGb: 140,
    status: 'online',
    lastRttMs: 38,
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
    region: '新加坡',
    expireDate: '',
    monthlyBwGb: 1000,
    usedBwGb: 90,
    status: 'online',
    lastRttMs: 51,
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
  const txt = root.textContent ?? '';
  expect(txt).not.toContain('[non-ascii-redacted]');
  expect(txt).not.toMatch(BANNED_JARGON_RE);
  if (locale === 'en-US') {
    expect(hasCjk(txt), `CJK leaked in en-US: ${txt.slice(0, 300)}`).toBe(false);
  }
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    expect(hasCjk(el.textContent ?? ''), `CJK in mono: ${el.textContent}`).toBe(false);
  }
}

describe('Wave 25 Ultimate Ops Playbook (v6.1 Zone Layout, Dynamic Host Selector, TrustDigest Auto-Run & D7 Agent Loop)', () => {
  beforeEach(() => {
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(FLEET_HOSTS);
    vi.spyOn(bridge.ConnectorsApi, 'list').mockResolvedValue([]);
    vi.spyOn(bridge.WorkflowApi, 'listTemplates').mockResolvedValue(
      structuredClone(STANDALONE_TEMPLATES_4),
    );
    vi.spyOn(bridge.WorkflowApi, 'listCustomNodes').mockResolvedValue(
      structuredClone(STANDALONE_CUSTOM_NODES_5),
    );
    vi.spyOn(bridge.WorkflowApi, 'resolveHostSelector').mockImplementation(async (sel) =>
      standaloneResolveHostSelector(sel, FLEET_HOSTS),
    );
    vi.spyOn(bridge.WorkflowApi, 'previewWorkflowPlan').mockImplementation(async (req) =>
      standalonePreviewWorkflowPlan(req, { hosts: FLEET_HOSTS, connectors: [] }),
    );
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('Dynamic Tag HostSelectorModal + Constant-1-Row Host Bar + Multi-Host Batch Guardrail + Contiguous Environment Zones (0 Code Walls, 0 Topology)', async () => {
    const multiZoneWf: WorkflowDefinition = {
      id: 'wf-v6-zones',
      version: 2,
      name: '多机五步上线与巡检',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      targetHostIds: ['jp-tokyo-01'],
      hostSelector: { mode: 'static', hostIds: ['jp-tokyo-01'], onlineOnly: true },
      batchFirstGuard: true,
      nodes: [
        {
          id: 'trg_1',
          type: 'trigger.form',
          label: '手动启动',
          target: 'memory',
          position: { x: 40, y: 40 },
          config: {},
        },
        {
          id: 'st_facts',
          type: 'custom.node',
          customNodeId: 'official.host.facts',
          label: '采集系统画像',
          target: 'host',
          position: { x: 40, y: 120 },
          config: {},
        },
        {
          id: 'st_caddy_sg',
          type: 'sftp.render',
          label: '下发新加坡托管配置',
          target: 'host',
          hostId: 'sg-bgp-02',
          position: { x: 40, y: 200 },
          config: { remotePath: '/etc/caddy/sub.caddy', template: 'sub.example.com {}' },
        },
        {
          id: 'st_ai',
          type: 'ai.step',
          label: 'AI 汇总与判定',
          target: 'ai',
          position: { x: 40, y: 280 },
          config: { promptTemplate: '检查结果并判定是否继续', stopOnFalse: true },
        },
        {
          id: 'st_speed',
          type: 'custom.node',
          customNodeId: 'official.speedtest.nic',
          label: '本机网卡快测',
          target: 'local',
          position: { x: 40, y: 360 },
          config: {},
        },
      ],
      edges: [
        { id: 'e1', source: 'trg_1', sourceHandle: 'out', target: 'st_facts' },
        { id: 'e2', source: 'st_facts', sourceHandle: 'out', target: 'st_caddy_sg' },
        { id: 'e3', source: 'st_caddy_sg', sourceHandle: 'out', target: 'st_ai' },
        { id: 'e4', source: 'st_ai', sourceHandle: 'out', target: 'st_speed' },
      ],
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([multiZoneWf]);
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);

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

    // 1. Minimalist zone view renders 4 contiguous zones (primary, override, ai, local) with ZERO <pre> code walls & ZERO topology UI
    expect(await screen.findByTestId('runbook-zone-primary-0')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-zone-override-1')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-zone-ai-2')).toBeInTheDocument();
    expect(screen.getByTestId('runbook-zone-local-3')).toBeInTheDocument();
    expect(container.querySelectorAll('pre').length).toBe(0);
    expect(screen.queryByTestId('wf-topology-btn')).not.toBeInTheDocument();
    expect(screen.queryByTestId('runbook-outline')).not.toBeInTheDocument();

    // 2. Switch to Dynamic Tag matching in HostSelectorModal -> matches 2 Japan online hosts -> shows dynamic pill + multi-host batch guardrail bar
    fireEvent.click(screen.getByTestId('playbook-hosts-picker-btn'));
    const hostModal = await screen.findByTestId('host-selector-modal');
    fireEvent.click(within(hostModal).getByTestId('host-selector-mode-dynamic'));
    fireEvent.click(within(hostModal).getByTestId('host-selector-tag-日本'));
    fireEvent.click(within(hostModal).getByTestId('host-selector-apply-btn'));

    expect(await screen.findByTestId('playbook-hosts-dynamic-pill')).toBeInTheDocument();
    expect(screen.getByTestId('playbook-hosts-dynamic-pill').textContent).toContain('日本');
    expect(screen.getByTestId('playbook-hosts-dynamic-pill').textContent).toContain('2');
    expect(await screen.findByTestId('playbook-batch-guardrail-bar')).toBeInTheDocument();

    // 3. Open StepDetailModal on multi-host st_facts -> shows multi-host sample preview selector & raw command hidden by default
    fireEvent.click(screen.getByTestId('runbook-step-row-st_facts'));
    const stepModal = await screen.findByTestId('step-detail-modal');
    expect(within(stepModal).getByTestId('step-modal-sample-host-select')).toBeInTheDocument();
    expect(within(stepModal).queryByTestId('step-modal-raw-cmd-panel')).not.toBeInTheDocument();

    assertStrictHygiene(container, 'zh-CN');
  });

  it('TrustDigest Security Lifecycle: Untrusted Write -> TrustOverviewModal -> Sign & Auto-Run (0-Popup Repeat) -> Edit Invalidates Trust', async () => {
    let storedWf: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-trust-lifecycle',
      isOfficial: false,
      name: '信任指纹演练流程',
      targetHostIds: ['jp-tokyo-01'],
      trustedDigest: '',
      isTrusted: false,
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockImplementation(async () => [
      structuredClone(storedWf),
    ]);
    vi.spyOn(bridge.WorkflowApi, 'getWorkflow').mockImplementation(async () =>
      structuredClone(storedWf),
    );
    vi.spyOn(bridge.WorkflowApi, 'saveWorkflow').mockImplementation(async (wf) => {
      storedWf = { ...structuredClone(wf), trustedDigest: '', isTrusted: false };
      return structuredClone(storedWf);
    });
    vi.spyOn(bridge.WorkflowApi, 'getTrustOverview').mockImplementation(async (def, loc) => ({
      ...standaloneGetTrustOverview(def, { hosts: FLEET_HOSTS, connectors: [] }, loc || 'zh-CN'),
      probeHubUnready: false,
    }));
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);

    const runWorkflowSpy = vi
      .spyOn(bridge.WorkflowApi, 'runWorkflow')
      .mockImplementation(async (req) => {
        if (req.trustAndRun && req.expectedDigest) {
          const digest = standaloneGetTrustOverview(
            storedWf,
            { hosts: FLEET_HOSTS, connectors: [] },
            'zh-CN',
          ).currentDigest;
          storedWf = {
            ...storedWf,
            trustedDigest: digest,
            isTrusted: true,
          };
        }
        return {
          ...createStandaloneSampleRun(),
          id: `run-${Date.now()}`,
          workflowId: storedWf.id,
          workflowName: storedWf.name,
          status: 'passed',
          hostIds: ['jp-tokyo-01'],
        } satisfies RunDetail;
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

    // 1. Starts untrusted -> badge shows untrusted & primary CTA is "核对并运行"
    const trustBadge = await screen.findByTestId('wf-trust-badge-btn');
    await waitFor(() => {
      expect(trustBadge).toHaveAttribute('data-trust-state', 'untrusted');
    });
    const runBtn = screen.getByTestId('wf-run-all-btn');
    expect(runBtn.textContent).toContain('核对并运行');

    // 2. Click Run -> opens TrustOverviewModal (Modal C) instead of blindly executing
    fireEvent.click(runBtn);
    const trustModal = await screen.findByTestId('trust-overview-modal');
    expect(within(trustModal).getByTestId('trust-overview-digest')).toBeInTheDocument();
    expect(runWorkflowSpy).not.toHaveBeenCalled();

    // 3. Confirm & Trust -> runs with trustAndRun: true + expectedDigest -> opens ExecutionModal -> badge flips to Trusted!
    fireEvent.click(within(trustModal).getByTestId('trust-overview-confirm-run-btn'));
    await waitFor(() => {
      expect(runWorkflowSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          workflowId: storedWf.id,
          trustAndRun: true,
          expectedDigest: expect.stringMatching(/^[a-z0-9:_-]{8,}$/i),
        }),
      );
    });
    expect(await screen.findByTestId('execution-modal')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('exec-modal-close-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('wf-trust-badge-btn')).toHaveAttribute('data-trust-state', 'trusted');
      expect(screen.getByTestId('wf-run-all-btn').textContent).toContain('自动运行');
    });

    // 4. Click Run a second time -> 0 TrustOverviewModal popup! Executes immediately into ExecutionModal!
    fireEvent.click(screen.getByTestId('wf-run-all-btn'));
    await waitFor(() => {
      expect(runWorkflowSpy).toHaveBeenCalledTimes(2);
    });
    expect(screen.queryByTestId('trust-overview-modal')).not.toBeInTheDocument();
    expect(await screen.findByTestId('execution-modal')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('exec-modal-close-btn'));

    // 5. Modify step title -> trust automatically invalidates back to untrusted!
    fireEvent.click(screen.getByTestId('runbook-step-row-step1_facts'));
    const titleInp = await screen.findByTestId('step-modal-title-input');
    fireEvent.change(titleInp, { target: { value: '改名后触发重核' } });
    fireEvent.click(screen.getByTestId('step-modal-done-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('wf-trust-badge-btn')).toHaveAttribute('data-trust-state', 'untrusted');
    });
    assertStrictHygiene(container, 'zh-CN');
  });

  it('Multi-Host Isolated ExecutionModal -> RetryFailedHosts + AI Early Stop Banner', async () => {
    const wf: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[1].definition),
      id: 'wf-partial-retry',
      isOfficial: false,
      name: '批量多机体检',
      targetHostIds: ['jp-tokyo-01', 'sg-bgp-02'],
    };
    const partialRun: RunDetail = {
      ...createStandaloneSampleRun(),
      id: 'run-partial-77',
      workflowId: wf.id,
      workflowName: wf.name,
      status: 'partial',
      hostIds: ['jp-tokyo-01', 'sg-bgp-02'],
      failedHostIds: ['sg-bgp-02'],
      stoppedEarlyByAi: true,
      hostStates: {
        'jp-tokyo-01': {
          hostId: 'jp-tokyo-01',
          hostName: 'JP-Tokyo-01',
          status: 'passed',
          stage: 'done',
          zeroWrite: true,
          zeroTokens: true,
          durationMs: 120,
        },
        'sg-bgp-02': {
          hostId: 'sg-bgp-02',
          hostName: 'SG-BGP-02',
          status: 'failed',
          stage: 'ssh',
          zeroWrite: true,
          zeroTokens: true,
          durationMs: 310,
          error: 'dial tcp timeout',
        },
      },
    };
    const retriedRun: RunDetail = {
      ...partialRun,
      status: 'passed',
      failedHostIds: [],
      hostStates: {
        'jp-tokyo-01': {
          hostId: 'jp-tokyo-01',
          hostName: 'JP-Tokyo-01',
          status: 'passed',
          stage: 'done',
          zeroWrite: true,
          zeroTokens: true,
          durationMs: 120,
        },
        'sg-bgp-02': {
          hostId: 'sg-bgp-02',
          hostName: 'SG-BGP-02',
          status: 'passed',
          stage: 'done',
          zeroWrite: true,
          zeroTokens: true,
          durationMs: 95,
        },
      },
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockResolvedValue([wf]);
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([partialRun]);
    vi.spyOn(bridge.WorkflowApi, 'getRunDetail').mockResolvedValue(partialRun);
    const retrySpy = vi.spyOn(bridge.WorkflowApi, 'retryFailedHosts').mockResolvedValue(retriedRun);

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

    await screen.findByTestId('runbook-flow-view');
    fireEvent.click(screen.getByTestId('wf-exec-history-btn'));
    const execModal = await screen.findByTestId('execution-modal');
    expect(within(execModal).getByTestId('exec-modal-host-matrix')).toBeInTheDocument();
    expect(within(execModal).getByTestId('exec-modal-ai-early-stop-banner')).toBeInTheDocument();

    fireEvent.click(within(execModal).getByTestId('exec-modal-retry-failed-hosts-btn'));
    await waitFor(() => {
      expect(retrySpy).toHaveBeenCalledWith('run-partial-77');
    });
  });

  it('D7 Bidirectional Agent <-> Playbook Loop in App: Implicit activeWorkflow Pill, Strictly-Only /flow Slash Menu, workflow:updated Live Sync & Draft Approve-and-Trust Banner', { timeout: 15000 }, async () => {
    const subscribers = new Set<(ev: string, data: unknown) => void>();
    const realSubscribe = bridge.LogsApi.subscribe.bind(bridge.LogsApi);
    vi.spyOn(bridge.LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.add(cb);
      const unsub = realSubscribe(cb);
      return () => {
        subscribers.delete(cb);
        unsub();
      };
    });

    let draftWf: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-distilled-99',
      isOfficial: false,
      isDraftFromChat: true,
      name: '对话固化部署剧本（对话固化）',
      targetHostIds: ['jp-tokyo-01'],
      trustedDigest: '',
      isTrusted: false,
    };

    vi.spyOn(bridge.WorkflowApi, 'listWorkflows').mockImplementation(async () => [
      structuredClone(draftWf),
    ]);
    vi.spyOn(bridge.WorkflowApi, 'listRuns').mockResolvedValue([]);
    vi.spyOn(bridge.WorkflowApi, 'saveWorkflow').mockImplementation(async (wf) => {
      draftWf = structuredClone(wf);
      return structuredClone(draftWf);
    });
    vi.spyOn(bridge.WorkflowApi, 'getTrustOverview').mockImplementation(async (def, loc) => ({
      ...standaloneGetTrustOverview(def, { hosts: FLEET_HOSTS, connectors: [] }, loc || 'zh-CN'),
      probeHubUnready: false,
    }));
    const trustSpy = vi.spyOn(bridge.WorkflowApi, 'trustWorkflow').mockImplementation(async (_id, digest) => {
      draftWf = { ...draftWf, isDraftFromChat: false, trustedDigest: digest, isTrusted: true };
      return structuredClone(draftWf);
    });

    const { container } = render(<App initialRoute="workflows" />);

    // 1. Draft Review Banner renders for /flow distilled draft
    expect(
      await screen.findByTestId('wf-draft-review-banner', undefined, { timeout: 5000 }),
    ).toBeInTheDocument();

    // 2. Click topbar "AI 助手" toggle -> opens right AgentDrawer showing implicit activeWorkflow pill!
    fireEvent.click(screen.getByTestId('wf-toggle-agent-btn'));
    const drawer = await screen.findByTestId('agent-drawer');
    const activePill = await within(drawer).findByTestId('agent-active-workflow-pill');
    expect(activePill.textContent).toContain('对话固化部署剧本');

    // 3. Typing '/' in AgentComposer shows ONLY /flow slash option (zero /edit, zero /run!)
    const composer = within(drawer).getByTestId('agent-composer-textarea');
    fireEvent.change(composer, { target: { value: '/' } });
    const slashPop = await screen.findByTestId('agent-slash-popover');
    expect(within(slashPop).getByTestId('agent-slash-option-flow')).toBeInTheDocument();
    expect(slashPop.textContent).not.toContain('/edit');
    expect(slashPop.textContent).not.toContain('/run');
    fireEvent.change(composer, { target: { value: '' } });

    // 4. Emit `workflow:updated` event (as when Agent runs `workflow_update`) -> Playbook title live-syncs!
    draftWf = { ...draftWf, name: 'AI 实时改好的部署剧本' };
    await act(async () => {
      for (const h of subscribers) {
        h('workflow:updated', {
          action: 'update',
          workflowId: draftWf.id,
          workflow: structuredClone(draftWf),
        });
      }
    });
    await waitFor(() => {
      expect((screen.getByTestId('wf-title-input') as HTMLInputElement).value).toBe(
        'AI 实时改好的部署剧本',
      );
    });

    // 5. Click "确认保存并信任" on Draft Review Banner -> clears draft banner & signs TrustDigest!
    fireEvent.click(screen.getByTestId('wf-draft-approve-save-btn'));
    await waitFor(() => {
      expect(trustSpy).toHaveBeenCalled();
      expect(screen.queryByTestId('wf-draft-review-banner')).not.toBeInTheDocument();
      expect(screen.getByTestId('wf-trust-badge-btn')).toHaveAttribute('data-trust-state', 'trusted');
    });

    assertStrictHygiene(container, 'zh-CN');
  });
});
