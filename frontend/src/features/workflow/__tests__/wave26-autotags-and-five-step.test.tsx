import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { HostWorkbench } from '@/features/host/HostWorkbench';
import {
  HostsApi,
  ProbeApi,
  SshApi,
  WorkflowApi,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_CUSTOM_NODES_5,
  STANDALONE_TEMPLATES_4,
} from '@/lib/workflow-standalone';
import type {
  PreFlightCheckItem,
  RunDetail,
  StepExecutionPlan,
  TrustOverview,
  WorkflowDefinition,
} from '@/lib/workflow-types';

function makeHost(overrides: Partial<HostRecord> & { id: string; name: string }): HostRecord {
  return {
    id: overrides.id,
    name: overrides.name,
    host: overrides.host ?? '203.0.113.10',
    port: overrides.port ?? 22,
    username: overrides.username ?? 'root',
    credRef: overrides.credRef ?? `vault://ssh/${overrides.id}`,
    hostKeyFp: 'SHA256:TestFp26',
    tagsJson: overrides.tagsJson ?? '[]',
    autoTagsJson: overrides.autoTagsJson ?? '{}',
    role: overrides.role ?? 'direct',
    provider: overrides.provider ?? 'Vultr',
    region: overrides.region ?? 'Tokyo',
    expireDate: '2027-06-01',
    monthlyBwGb: 1000,
    usedBwGb: 100,
    status: overrides.status ?? 'online',
    lastRttMs: 24,
    factsJson: overrides.factsJson ?? '{"os":"Debian 12","arch":"amd64","serviceManager":"systemd"}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: overrides.networkMode ?? 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-02T03:00:00Z',
  };
}

function assertStrictMono(root: ParentNode): void {
  expect(root.textContent ?? '').not.toContain('[non-ascii-redacted]');
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    expect(hasCjk(el.textContent ?? ''), `CJK leaked into mono: ${el.textContent}`).toBe(false);
  }
}

const HOST_JP = makeHost({
  id: 'w26-jp-01',
  name: 'JP-Tokyo-W26',
  host: '198.51.100.11',
  role: 'direct',
  region: 'Tokyo',
  tagsJson: JSON.stringify(['生产核心']),
  autoTagsJson: JSON.stringify({
    dims: {
      probe: {
        value: 'online',
        labelZh: '探针在线',
        labelEn: 'Probe Online',
        tone: 'success',
        source: 'probe.hub',
        updatedAt: '2026-12-02T03:10:00Z',
      },
      ip_type: {
        value: 'native',
        labelZh: '原生IP',
        labelEn: 'Native IP',
        tone: 'success',
        source: 'official.ip.quality',
        updatedAt: '2026-12-02T03:05:00Z',
      },
      ip_risk: {
        value: 'low',
        labelZh: '低风控',
        labelEn: 'Low Risk',
        tone: 'success',
        source: 'official.ip.quality',
        updatedAt: '2026-12-02T03:05:00Z',
      },
      speed: {
        value: 'fast',
        labelZh: '高速',
        labelEn: 'Fast',
        tone: 'success',
        source: 'official.speedtest.nic',
        updatedAt: '2026-12-02T03:08:00Z',
      },
      net_env: {
        value: 'dual_stack',
        labelZh: '公网双栈',
        labelEn: 'Dual Stack',
        tone: 'primary',
        source: 'official.host.facts',
        updatedAt: '2026-12-02T03:01:00Z',
      },
    },
    muted: [],
  }),
});

const HOST_SG = makeHost({
  id: 'w26-sg-02',
  name: 'SG-NAT-W26',
  host: '198.51.100.22',
  role: 'landing',
  region: 'Singapore',
  networkMode: 'nat',
  tagsJson: JSON.stringify(['备机']),
  autoTagsJson: JSON.stringify({
    dims: {
      probe: {
        value: 'needs_probe',
        labelZh: '待装探针',
        labelEn: 'Needs Probe',
        tone: 'warn',
        source: 'official.probe.cfsm',
        updatedAt: '2026-12-02T03:12:00Z',
      },
      net_env: {
        value: 'nat',
        labelZh: 'NAT',
        labelEn: 'NAT',
        tone: 'warn',
        source: 'official.host.facts',
        updatedAt: '2026-12-02T03:02:00Z',
      },
    },
    muted: [],
  }),
});

describe('Wave 26: Host Auto-Tags (Sidebar/Overview/Edit) & 5-Step Onboarding Pre-Flight 3-Way Fallback', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('VpsTreeSidebar: merges active auto+manual tags (max 3 + expand), aggregates dynamic frequency-sorted filters with zero empty-role noise', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue([HOST_JP, HOST_SG]);
    vi.spyOn(SshApi, 'listActiveSessions').mockResolvedValue([]);

    const { container } = render(
      <HostWorkbench
        locale="zh-CN"
        effectiveMode="light"
        settings={defaultSettings()}
        credentials={[]}
        selectedHostId={HOST_JP.id}
        activeTab="overview"
        onSelectHost={vi.fn()}
        onChangeTab={vi.fn()}
        onActiveSessionsChange={vi.fn()}
        onRefreshVault={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onRunWorkflow={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );

    await screen.findByTestId(`vps-item-${HOST_JP.id}`);
    expect(screen.getByTestId(`vps-item-${HOST_SG.id}`)).toBeInTheDocument();

    // Dynamic filter bar shows ONLY active roles (direct, landing) — ZERO empty relay/general noise!
    const filterBar = screen.getByTestId('vps-dynamic-filter-bar');
    expect(within(filterBar).getByTestId('vps-tag-all')).toBeInTheDocument();
    expect(within(filterBar).getByTestId('vps-tag-direct')).toBeInTheDocument();
    expect(within(filterBar).getByTestId('vps-tag-landing')).toBeInTheDocument();
    expect(within(filterBar).queryByTestId('vps-tag-relay')).not.toBeInTheDocument();
    expect(within(filterBar).queryByTestId('vps-tag-general')).not.toBeInTheDocument();

    // Host JP has 6 display tags (5 auto + 1 manual) -> collapsed to 3 + "+3" button
    const jpTags = screen.getByTestId(`vps-host-tags-${HOST_JP.id}`);
    expect(jpTags.querySelectorAll('[data-testid^="vps-host-tag-w26-jp-01-"]')).toHaveLength(3);
    const moreBtn = screen.getByTestId(`vps-host-tags-more-${HOST_JP.id}`);
    expect(moreBtn.textContent).toContain('+3');

    // Clicking +3 expands all 6 tags inline without leaving sidebar
    fireEvent.click(moreBtn);
    expect(jpTags.querySelectorAll('[data-testid^="vps-host-tag-w26-jp-01-"]')).toHaveLength(6);
    expect(jpTags.textContent).toContain('生产核心');

    // Click dynamic auto-tag filter pill "待装探针" -> narrows tree strictly to HOST_SG
    const needsProbePill = screen.getByTestId('vps-tag-dyn-待装探针');
    expect(needsProbePill.getAttribute('data-tag-auto')).toBe('true');
    fireEvent.click(needsProbePill);
    expect(screen.getByTestId(`vps-item-${HOST_SG.id}`)).toBeInTheDocument();
    expect(screen.queryByTestId(`vps-item-${HOST_JP.id}`)).not.toBeInTheDocument();

    // Clicking active pill again resets to all
    fireEvent.click(needsProbePill);
    expect(screen.getByTestId(`vps-item-${HOST_JP.id}`)).toBeInTheDocument();

    assertStrictMono(container);
  });

  it('HostOverviewTab & EditHostModal: supports 1-click auto-tag mute/restore, source tooltip, and 100% isolated manual tags', async () => {
    let currentHost: HostRecord = structuredClone(HOST_JP);
    vi.spyOn(HostsApi, 'list').mockImplementation(async () => [structuredClone(currentHost)]);
    vi.spyOn(SshApi, 'listActiveSessions').mockResolvedValue([]);
    vi.spyOn(HostsApi, 'listPhysicalNICs').mockResolvedValue([]);

    const muteSpy = vi
      .spyOn(HostsApi, 'setHostMutedAutoTags')
      .mockImplementation(async (_hostId, mutedDims) => {
        const parsed = JSON.parse(currentHost.autoTagsJson || '{}') as {
          dims: Record<string, unknown>;
          muted?: string[];
        };
        parsed.muted = [...mutedDims];
        currentHost = { ...currentHost, autoTagsJson: JSON.stringify(parsed) };
        return structuredClone(currentHost);
      });

    const updateSpy = vi.spyOn(HostsApi, 'update').mockImplementation(async (req) => {
      currentHost = {
        ...currentHost,
        name: req.name,
        tagsJson: JSON.stringify(req.tags ?? []),
      };
      return structuredClone(currentHost);
    });

    const { container } = render(
      <HostWorkbench
        locale="zh-CN"
        effectiveMode="light"
        settings={defaultSettings()}
        credentials={[]}
        selectedHostId={HOST_JP.id}
        activeTab="overview"
        onSelectHost={vi.fn()}
        onChangeTab={vi.fn()}
        onActiveSessionsChange={vi.fn()}
        onRefreshVault={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onRunWorkflow={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );

    const tagsCard = await screen.findByTestId('host-tags-card');
    const netEnvTag = within(tagsCard).getByTestId('host-overview-autotag-net_env');
    expect(netEnvTag.getAttribute('title')).toContain('official.host.facts');
    expect(netEnvTag.getAttribute('title')).toContain('2026-12-02');

    // 1. Mute net_env auto-tag -> calls setHostMutedAutoTags(['net_env']); manual tag stays untouched
    fireEvent.click(screen.getByTestId('host-overview-autotag-mute-net_env'));
    await waitFor(() => {
      expect(muteSpy).toHaveBeenCalledWith(HOST_JP.id, ['net_env']);
    });
    expect(await screen.findByTestId('host-overview-muted-tag-net_env')).toBeInTheDocument();
    expect(screen.getByTestId('host-overview-manual-tag-0').textContent).toContain('生产核心');

    // 2. Restore default auto-tags via Restore All button -> calls setHostMutedAutoTags([])
    fireEvent.click(screen.getByTestId('host-autotags-restore-all-btn'));
    await waitFor(() => {
      expect(muteSpy).toHaveBeenCalledWith(HOST_JP.id, []);
    });
    await waitFor(() => {
      expect(screen.queryByTestId('host-overview-muted-tags')).not.toBeInTheDocument();
    });

    // 3. Add a manual tag inline -> calls HostsApi.update without altering autoTagsJson
    const manualInput = screen.getByTestId('host-overview-manual-tag-input');
    fireEvent.change(manualInput, { target: { value: '东京主力' } });
    fireEvent.click(screen.getByTestId('host-overview-manual-tag-add-btn'));
    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          id: HOST_JP.id,
          tags: ['生产核心', '东京主力'],
        }),
      );
    });

    // 4. Open EditHostModal -> mute speed dim in modal -> Save persists via setHostMutedAutoTags
    fireEvent.click(screen.getByTestId('host-edit-btn'));
    const editModal = await screen.findByTestId('edit-host-modal');
    expect(within(editModal).getByTestId('edit-host-autotags-section')).toBeInTheDocument();
    fireEvent.click(within(editModal).getByTestId('edit-host-autotag-mute-speed'));
    expect(within(editModal).getByTestId('edit-host-muted-tag-speed')).toBeInTheDocument();
    fireEvent.click(within(editModal).getByTestId('edit-host-save-btn'));

    await waitFor(() => {
      expect(muteSpy).toHaveBeenCalledWith(HOST_JP.id, ['speed']);
    });

    assertStrictMono(container);
  });

  it('5-Step tpl-01 Playbook + Step 5 Pre-Flight Lights, Optional Stop-Loss Gate & Explicit 3-Way Fallback (Fallback Hub / Skip & Tag / Goto Settings)', { timeout: 15000 }, async () => {
    const wf5: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-w26-onboard',
      isOfficial: false,
      name: '新机五步上线流程',
      targetHostIds: [HOST_JP.id],
      hostSelector: { mode: 'static', hostIds: [HOST_JP.id], onlineOnly: false },
    };

    let hubReady = false;
    const buildPreFlight = (): PreFlightCheckItem[] => [
      {
        key: 'hub_config',
        scope: 'server',
        status: hubReady ? 'ready' : 'blocked',
        title: '探针中枢状态',
        detail: hubReady ? '兜底中枢已就绪 (https://198.51.100.11:19080)' : '尚未配置探针中枢',
        remediation: hubReady ? undefined : '请选择前往配置中枢、以当前公网主机初始化兜底中枢，或跳过装探针并标记待装探针。',
      },
      {
        key: 'target_arch',
        scope: 'target',
        status: 'ready',
        title: '目标机架构与下载工具',
        detail: 'amd64 · systemd · curl 可用',
      },
    ];

    vi.spyOn(HostsApi, 'list').mockResolvedValue([HOST_JP]);
    vi.spyOn(WorkflowApi, 'listWorkflows').mockResolvedValue([wf5]);
    vi.spyOn(WorkflowApi, 'listTemplates').mockResolvedValue(structuredClone(STANDALONE_TEMPLATES_4));
    vi.spyOn(WorkflowApi, 'listBlocks').mockResolvedValue(structuredClone(STANDALONE_BLOCKS_12));
    vi.spyOn(WorkflowApi, 'listCustomNodes').mockResolvedValue(structuredClone(STANDALONE_CUSTOM_NODES_5));
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([]);
    vi.spyOn(WorkflowApi, 'saveWorkflow').mockImplementation(async (w) => w);
    vi.spyOn(WorkflowApi, 'resolveHostSelector').mockResolvedValue([
      {
        id: HOST_JP.id,
        name: HOST_JP.name,
        address: '198.51.100.11:22',
        status: 'online',
        sshRouteMode: 'system',
      },
    ]);

    vi.spyOn(WorkflowApi, 'previewWorkflowPlan').mockImplementation(async () => {
      const checks = buildPreFlight();
      const map: Record<string, StepExecutionPlan> = {
        step5_cfsm: {
          nodeId: 'step5_cfsm',
          targetKind: 'host',
          resolvedHosts: [
            {
              id: HOST_JP.id,
              name: HOST_JP.name,
              address: '198.51.100.11:22',
              status: 'online',
              sshRouteMode: 'system',
            },
          ],
          actionSummary: '安装 cfsm-agent 并验证真实心跳',
          exactContentKind: 'shell_script',
          exactContent: 'curl -fsSL https://hub/install.sh | sh',
          contentLang: 'bash',
          riskLevel: 'write_confirm',
          requiresApproval: true,
          engineMode: 'official_engine',
          preFlightChecks: checks,
          probeHubUnready: !hubReady,
          probeFallbackEligible: !hubReady,
          probeFallbackHostId: HOST_JP.id,
        },
      };
      return map;
    });

    vi.spyOn(WorkflowApi, 'getTrustOverview').mockImplementation(
      async (): Promise<TrustOverview> => ({
        workflowId: wf5.id,
        workflowName: wf5.name,
        currentDigest: 'w26digest123456',
        isTrusted: false,
        requiresTrust: true,
        reason: 'never_trusted',
        mutatingStepCount: 2,
        hasMutatingSteps: true,
        hasLocalSteps: true,
        scriptDrifted: false,
        resolvedHosts: [
          {
            id: HOST_JP.id,
            name: HOST_JP.name,
            address: '198.51.100.11:22',
            status: 'online',
            sshRouteMode: 'system',
          },
        ],
        steps: [
          {
            nodeId: 'step3_singbox',
            type: 'custom.node',
            label: '部署纯 sing-box 双协议栈',
            targetKind: 'host',
            riskLevel: 'write_confirm',
            summary: '部署 AnyTLS + VLESS Vision',
          },
          {
            nodeId: 'step5_cfsm',
            type: 'custom.node',
            label: '安装轻量探针',
            targetKind: 'host',
            riskLevel: 'write_confirm',
            summary: '安装探针并验证心跳闭环',
          },
        ],
        preFlightChecks: buildPreFlight(),
        probeHubUnready: !hubReady,
        probeFallbackEligible: !hubReady,
        probeFallbackHostId: HOST_JP.id,
      }),
    );

    const deployHubSpy = vi.spyOn(ProbeApi, 'deployHostHub').mockImplementation(async (req) => {
      hubReady = true;
      return {
        ok: true,
        endpoint: `https://${HOST_JP.host}:19080`,
        healthOk: true,
        caddyConfigured: true,
        message: `Fallback hub initialized on ${req.hostId}`,
      };
    });

    const runSpy = vi.spyOn(WorkflowApi, 'runWorkflow').mockImplementation(async (req) => {
      const skipped = Boolean(req.skipProbeIfUnready || req.inputs?.skipProbeIfUnready);
      const run: RunDetail = {
        id: 'run-w26-skip',
        workflowId: wf5.id,
        workflowName: wf5.name,
        triggerSource: 'manual',
        mode: 'serial',
        failPolicy: 'stop_on_error',
        status: 'passed',
        summary: skipped ? '步骤 ⑤ 已跳过并打标待装探针' : '运行完成',
        hostIds: [HOST_JP.id],
        definitionSnapshot: wf5,
        hostStates: {},
        zeroTokens: true,
        startedAt: '2026-12-02T03:20:00Z',
        finishedAt: '2026-12-02T03:20:05Z',
        steps: [
          {
            id: 'st-5',
            runId: 'run-w26-skip',
            hostId: HOST_JP.id,
            nodeId: 'step5_cfsm',
            blockType: 'custom.node',
            status: 'passed',
            outPort: 'out',
            input: { skipProbeIfUnready: true },
            output: {
              probeStatus: 'skipped_pending_probe',
              skipped: true,
              skipProbeIfUnready: true,
              autoTag: '待装探针',
            },
            logsText: 'Skipped probe install per explicit operator choice; tagged 待装探针.',
            errorText: '',
            zeroWrite: true,
            durationMs: 20,
            attempt: 1,
            startedAt: '2026-12-02T03:20:04Z',
            finishedAt: '2026-12-02T03:20:05Z',
          },
        ],
        artifacts: [],
      };
      return run;
    });

    const { container } = render(<App initialRoute="workflows" />);
    await screen.findByTestId('runbook-flow-view', undefined, { timeout: 5000 });

    // 1. Verify exact Wave 26 5-step linear rows + pre-flight blocked indicator on Step 5
    for (const id of ['step1_facts', 'step2_ipq', 'step3_singbox', 'step4_speed', 'step5_cfsm']) {
      expect(await screen.findByTestId(`runbook-step-row-${id}`)).toBeInTheDocument();
    }
    expect(await screen.findByTestId('runbook-step-preflight-step5_cfsm')).toHaveAttribute(
      'data-preflight-status',
      'blocked',
    );

    // 2. Click Step 2 -> attach optional AI stop-loss gate -> inserts ai.step right after step2_ipq
    fireEvent.click(screen.getByTestId('runbook-step-row-step2_ipq'));
    const step2Modal = await screen.findByTestId('step-detail-modal');
    fireEvent.click(within(step2Modal).getByTestId('step-modal-attach-ai-stoploss-btn'));
    fireEvent.click(within(step2Modal).getByTestId('step-modal-done-btn'));
    expect(await screen.findByTestId('runbook-step-row-ai_stoploss_step2_ipq')).toBeInTheDocument();

    // 3. Click Run -> TrustOverviewModal opens with Server+Target pre-flight card & 3-way fallback panel
    fireEvent.click(screen.getByTestId('wf-run-all-btn'));
    const trustModal = await screen.findByTestId('trust-overview-modal');
    expect(within(trustModal).getByTestId('trust-overview-preflight-card')).toBeInTheDocument();
    expect(within(trustModal).getByTestId('trust-overview-probe-unready-panel')).toBeInTheDocument();

    // Choice 3: Skip probe & tag 待装探针 -> calls runWorkflow with skipProbeIfUnready: true
    fireEvent.click(within(trustModal).getByTestId('trust-overview-skip-probe-run-btn'));
    await waitFor(() => {
      expect(runSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          skipProbeIfUnready: true,
          inputs: expect.objectContaining({ skipProbeIfUnready: true }),
        }),
      );
    });
    expect(await screen.findByTestId('execution-modal')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('exec-modal-close-btn'));

    // Choice 2: Open TrustOverviewModal -> Init Fallback Hub on public host -> ConfirmDialog -> deploys hub & flips ready!
    fireEvent.click(screen.getByTestId('wf-run-all-btn'));
    const trustModal2 = await screen.findByTestId('trust-overview-modal');
    fireEvent.click(within(trustModal2).getByTestId('trust-overview-init-fallback-hub-btn'));
    const confirmDialog = await screen.findByTestId('trust-overview-fallback-confirm-dialog');
    fireEvent.click(within(confirmDialog).getByTestId('trust-overview-fallback-confirm-dialog-confirm'));
    await waitFor(() => {
      expect(deployHubSpy).toHaveBeenCalledWith({
        hostId: HOST_JP.id,
        confirmCaddyInit: true,
      });
    });
    await waitFor(() => {
      expect(screen.queryByTestId('trust-overview-probe-unready-panel')).not.toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('trust-overview-cancel-btn'));

    // Choice 1: When unready again, clicking Go to Probe Hub Settings navigates directly to settings:probeHub
    hubReady = false;
    fireEvent.click(screen.getByTestId('wf-run-all-btn'));
    const trustModal3 = await screen.findByTestId('trust-overview-modal');
    fireEvent.click(within(trustModal3).getByTestId('trust-overview-goto-probe-hub-btn'));
    expect(await screen.findByTestId('probe-hub-tab', undefined, { timeout: 5000 })).toBeInTheDocument();

    assertStrictMono(container);
  });

  it('Dual-locale en-US: HostWorkbench auto-tags render pure English with zero CJK leaks in text or .mono', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue([HOST_JP, HOST_SG]);
    vi.spyOn(SshApi, 'listActiveSessions').mockResolvedValue([]);

    const { container } = render(
      <HostWorkbench
        locale="en-US"
        effectiveMode="dark"
        settings={defaultSettings()}
        credentials={[]}
        selectedHostId={HOST_JP.id}
        activeTab="overview"
        onSelectHost={vi.fn()}
        onChangeTab={vi.fn()}
        onActiveSessionsChange={vi.fn()}
        onRefreshVault={vi.fn()}
        onOpenVaultSettings={vi.fn()}
        onRunWorkflow={vi.fn()}
        onAskAgent={vi.fn()}
      />,
    );

    const tagsCard = await screen.findByTestId('host-tags-card');
    expect(tagsCard.textContent).toContain('Probe Online');
    expect(tagsCard.textContent).toContain('Native IP');
    expect(tagsCard.textContent).toContain('Fast');
    const filterBar = screen.getByTestId('vps-dynamic-filter-bar');
    expect(filterBar.textContent).toContain('Needs Probe');
    assertStrictMono(container);
  });

  it('Wave 26 regression: failed DeployHostHub propagates error into ConfirmDialog and never shows false-green ready notice', async () => {
    const wf5: WorkflowDefinition = {
      ...structuredClone(STANDALONE_TEMPLATES_4[0].definition),
      id: 'wf-w26-fallback-err',
      isOfficial: false,
      name: 'Fallback Hub Failure Test',
      targetHostIds: [HOST_JP.id],
      hostSelector: { mode: 'static', hostIds: [HOST_JP.id], onlineOnly: false },
    };
    const blockedChecks: PreFlightCheckItem[] = [
      {
        key: 'hub_endpoint',
        scope: 'server',
        status: 'blocked',
        title: '探针中枢未配置',
        detail: '尚未配置探针中枢',
      },
    ];

    vi.spyOn(HostsApi, 'list').mockResolvedValue([HOST_JP]);
    vi.spyOn(WorkflowApi, 'listWorkflows').mockResolvedValue([wf5]);
    vi.spyOn(WorkflowApi, 'listTemplates').mockResolvedValue(structuredClone(STANDALONE_TEMPLATES_4));
    vi.spyOn(WorkflowApi, 'listBlocks').mockResolvedValue(structuredClone(STANDALONE_BLOCKS_12));
    vi.spyOn(WorkflowApi, 'listCustomNodes').mockResolvedValue(structuredClone(STANDALONE_CUSTOM_NODES_5));
    vi.spyOn(WorkflowApi, 'listRuns').mockResolvedValue([]);
    vi.spyOn(WorkflowApi, 'saveWorkflow').mockImplementation(async (w) => w);
    vi.spyOn(WorkflowApi, 'resolveHostSelector').mockResolvedValue([
      {
        id: HOST_JP.id,
        name: HOST_JP.name,
        address: '198.51.100.11:22',
        status: 'online',
        sshRouteMode: 'system',
      },
    ]);
    vi.spyOn(WorkflowApi, 'previewWorkflowPlan').mockResolvedValue({
      step5_cfsm: {
        nodeId: 'step5_cfsm',
        targetKind: 'host',
        resolvedHosts: [
          {
            id: HOST_JP.id,
            name: HOST_JP.name,
            address: '198.51.100.11:22',
            status: 'online',
            sshRouteMode: 'system',
          },
        ],
        actionSummary: '部署轻量探针',
        exactContentKind: 'shell_script',
        exactContent: '# probe',
        contentLang: 'bash',
        riskLevel: 'write_confirm',
        requiresApproval: true,
        engineMode: 'official_engine',
        preFlightChecks: blockedChecks,
        probeHubUnready: true,
        probeFallbackEligible: true,
        probeFallbackHostId: HOST_JP.id,
      },
    });
    vi.spyOn(WorkflowApi, 'getTrustOverview').mockResolvedValue({
      workflowId: wf5.id,
      workflowName: wf5.name,
      currentDigest: 'sha256:w26fail',
      isTrusted: false,
      requiresTrust: true,
      reason: 'never_trusted',
      mutatingStepCount: 2,
      hasMutatingSteps: true,
      hasLocalSteps: true,
      scriptDrifted: false,
      resolvedHosts: [
        {
          id: HOST_JP.id,
          name: HOST_JP.name,
          address: '198.51.100.11:22',
          status: 'online',
          sshRouteMode: 'system',
        },
      ],
      steps: [],
      preFlightChecks: blockedChecks,
      probeHubUnready: true,
      probeFallbackEligible: true,
      probeFallbackHostId: HOST_JP.id,
    });
    vi.spyOn(ProbeApi, 'deployHostHub').mockResolvedValue({
      ok: false,
      endpoint: '',
      healthOk: false,
      caddyConfigured: false,
      message: 'Caddy port 443 already in use',
    });

    render(<App initialRoute="workflows" />);
    await screen.findByTestId('runbook-flow-view', undefined, { timeout: 5000 });
    fireEvent.click(await screen.findByTestId('runbook-step-row-step5_cfsm'));
    const stepModal = await screen.findByTestId('step-detail-modal');
    fireEvent.click(within(stepModal).getByTestId('step-modal-probe-init-fallback-btn'));
    const confirmDialog = await screen.findByTestId('step-modal-fallback-hub-confirm');
    fireEvent.click(within(confirmDialog).getByTestId('step-modal-fallback-hub-confirm-confirm'));

    await waitFor(() => {
      expect(confirmDialog.textContent).toContain('Caddy port 443 already in use');
    });
    expect(screen.queryByTestId('step-modal-fallback-ready-notice')).not.toBeInTheDocument();
  });
});
