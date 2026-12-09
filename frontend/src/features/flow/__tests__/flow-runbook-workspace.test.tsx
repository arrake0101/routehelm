import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  FlowApi,
  HostsApi,
  LogsApi,
  type FlowFullDTO,
  type FlowListItemDTO,
  type FlowSummary,
  type FlowTemplateMeta,
  type HostRecord,
  type RunFlowResponse,
} from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { FlowWorkspace } from '../FlowWorkspace';

const BANNED_ZH_PATTERNS = [
  /\bVPS\b/i,
  /\bHostFacts\b/i,
  /\bHITL\b/i,
  /\bVault\b/,
  /物理网卡/,
  /落盘/,
  /验货/,
  /金丝雀/,
  /积木/,
  /\bSchema\b/i,
  /\bPRD\b/,
  /\bn8n\b/i,
];

const BANNED_EN_PATTERNS = [
  /\bVPS\b/i,
  /\bHostFacts\b/i,
  /\bHITL\b/i,
  /\bSchema\b/i,
  /\bPRD\b/,
  /Anti-Kill/i,
];

function assertStrictAsciiMono(container: HTMLElement): void {
  for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
    const text = el.textContent ?? '';
    expect(hasCjk(text), `Unexpected CJK inside monospace element: "${text}"`).toBe(false);
    expect(/[^\x00-\x7f]/.test(text), `Non-ASCII character inside monospace element: "${text}"`).toBe(
      false,
    );
  }
}

function assertZeroBannedCopy(container: HTMLElement, locale: 'zh-CN' | 'en-US'): void {
  const text = container.textContent ?? '';
  const patterns = locale === 'zh-CN' ? BANNED_ZH_PATTERNS : BANNED_EN_PATTERNS;
  for (const re of patterns) {
    expect(text, `Banned term ${re} leaked in ${locale}`).not.toMatch(re);
  }
}

function makeCleanHosts(): HostRecord[] {
  return [
    {
      id: 'hk-prod-01',
      name: 'hk-prod-01',
      host: '103.214.16.9',
      port: 22,
      username: 'root',
      authType: 'password',
      credRef: 'vault://ssh/hk-prod-01',
      status: 'online',
      region: 'HK',
      tags: ['prod'],
    } as unknown as HostRecord,
    {
      id: 'us-alpine-nat',
      name: 'us-alpine-nat',
      host: '172.93.101.44',
      port: 30100,
      username: 'root',
      authType: 'password',
      credRef: 'vault://ssh/us-alpine-nat',
      status: 'online',
      region: 'US',
      tags: ['nat'],
    } as unknown as HostRecord,
  ];
}

function makeFourStepOnboardingFlow(): {
  dto: FlowFullDTO;
  listItem: FlowListItemDTO;
} {
  const now = '2026-12-05T00:30:00Z';
  const digest = 'sha256:onboarding4stepv4';
  const effects = ['host.auto_tags', 'proxy_node.register'];
  const summary: FlowSummary = {
    slug: 'vps-onboarding',
    name: '节点上线与测速',
    description: '采集主机环境 · 评估 IP 与解锁 · 检查与部署 sing-box · 本机直连测速',
    origin: 'template',
    readOnly: false,
    stepCount: 4,
    fileCount: 3,
    codeDigest: digest,
    declaredEffects: effects,
    hasUndo: false,
    modTime: now,
    dirPath: '/mock/flows/vps-onboarding',
  };
  const binding = {
    slug: 'vps-onboarding',
    mode: 'static',
    hostIds: ['hk-prod-01'],
    params: { reconcile_action: 'auto' },
    canaryFirst: false,
    updatedAt: now,
  };
  const listItem: FlowListItemDTO = {
    ...summary,
    trusted: true,
    binding,
    schedules: [],
  };
  const dto: FlowFullDTO = {
    detail: {
      summary,
      spec: {
        version: 2,
        name: summary.name,
        description: summary.description,
        origin: 'template',
        steps: [
          {
            id: '01-inspect',
            title: '采集主机环境',
            kind: 'script',
            entry: 'scripts/01-inspect/run.sh',
            timeoutSec: 30,
          },
          {
            id: '02-ip-quality',
            title: '评估 IP 与解锁',
            kind: 'script',
            entry: 'scripts/02-ip-quality/run.sh',
            timeoutSec: 45,
          },
          {
            id: '03-reconcile-singbox',
            title: '检查与部署 sing-box',
            kind: 'app',
            uses: 'app.singbox_reconcile',
            params: { reconcile_action: 'auto' },
            effects: ['proxy_node.register'],
          },
          {
            id: '04-speedtest',
            title: '本机直连测速',
            kind: 'app',
            uses: 'app.speedtest',
            params: { duration_sec: '5' },
          },
        ],
      },
      files: [
        { path: 'flow.yaml', size: 512, sha256: 'abc1', modTime: now },
        { path: 'scripts/01-inspect/run.sh', size: 128, sha256: 'abc2', modTime: now },
        { path: 'scripts/02-ip-quality/run.sh', size: 164, sha256: 'abc3', modTime: now },
      ],
      rawYaml: 'version: 2\nname: vps-onboarding\n',
    },
    binding,
    trust: {
      slug: 'vps-onboarding',
      codeDigest: digest,
      trustedAt: now,
      trustedSnapshotJson: '{}',
    },
    trustDiff: {
      slug: 'vps-onboarding',
      newDigest: digest,
      firstTrust: false,
      trusted: true,
      readOnly: false,
      declaredEffects: effects,
      changedFiles: [],
      summary: 'Ready',
    },
    schedules: [],
    runs: [],
  };
  return { dto, listItem };
}

function makeReadOnlyInspectFlow(): {
  dto: FlowFullDTO;
  listItem: FlowListItemDTO;
} {
  const now = '2026-12-05T00:32:00Z';
  const digest = 'sha256:readonlyinspectv4';
  const summary: FlowSummary = {
    slug: 'read-only-inspect',
    name: '只读环境巡检',
    description: '只读巡检系统与网络状态',
    origin: 'template',
    readOnly: true,
    stepCount: 2,
    fileCount: 2,
    codeDigest: digest,
    declaredEffects: [],
    hasUndo: false,
    modTime: now,
    dirPath: '/mock/flows/read-only-inspect',
  };
  const binding = {
    slug: 'read-only-inspect',
    mode: 'static',
    hostIds: ['hk-prod-01'],
    canaryFirst: false,
    updatedAt: now,
  };
  const listItem: FlowListItemDTO = {
    ...summary,
    trusted: true,
    binding,
    schedules: [],
  };
  const dto: FlowFullDTO = {
    detail: {
      summary,
      spec: {
        version: 2,
        name: summary.name,
        description: summary.description,
        origin: 'template',
        readOnly: true,
        steps: [
          { id: '01-sysinfo', title: '采集系统信息', kind: 'script', entry: 'scripts/01-sysinfo/run.sh' },
          { id: '02-netcheck', title: '检测网络延迟', kind: 'script', entry: 'scripts/02-netcheck/run.sh' },
        ],
      },
      files: [{ path: 'flow.yaml', size: 256, sha256: 'ro1', modTime: now }],
      rawYaml: 'version: 2\nname: read-only-inspect\n',
    },
    binding,
    trust: null,
    trustDiff: {
      slug: 'read-only-inspect',
      newDigest: digest,
      firstTrust: false,
      trusted: true,
      readOnly: true,
      declaredEffects: [],
      changedFiles: [],
      summary: 'Read-only',
    },
    schedules: [],
    runs: [],
  };
  return { dto, listItem };
}

function makeTemplatesUnordered(): FlowTemplateMeta[] {
  return [
    {
      id: 'read-only-inspect',
      defaultSlug: 'read-only-inspect',
      name: '只读环境巡检',
      description: '仅采集主机基础信息与网络状态',
      stepCount: 2,
      readOnly: true,
      effects: [],
    },
    {
      id: 'vps-5step-onboarding',
      defaultSlug: 'vps-5step-onboarding',
      name: '新主机五步上线',
      description: '五步标准流程模板',
      stepCount: 5,
      readOnly: false,
      effects: ['proxy_node.register'],
    },
    {
      id: 'vps-onboarding',
      defaultSlug: 'vps-onboarding',
      name: '节点上线与测速',
      description: '采集环境、评估 IP、检查与部署 sing-box、本机直连测速',
      stepCount: 4,
      readOnly: false,
      effects: ['host.auto_tags', 'proxy_node.register'],
    },
  ];
}

describe('Phase 4 Multi-Flow Sidebar & State-Reconciling Runbook Panel', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('switches between multiple flows in the 232px left sidebar, promotes vps-onboarding in simplified NewFlowModal (0 import tab), and supports empty quick-start', async () => {
    const onboarding = makeFourStepOnboardingFlow();
    const readonly = makeReadOnlyInspectFlow();

    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([onboarding.listItem, readonly.listItem]);
    vi.spyOn(FlowApi, 'getFlow').mockImplementation(async (slug) =>
      slug === 'read-only-inspect' ? readonly.dto : onboarding.dto,
    );
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());

    const multiView = render(<FlowWorkspace locale="zh-CN" onAskAgent={vi.fn()} />);

    // Left 232px sidebar displays both flows + pure ASCII count
    const sidebar = await screen.findByTestId('flow-sidebar');
    expect(within(sidebar).getByTestId('flow-sidebar-count').textContent).toBe('2');
    const onboardItem = within(sidebar).getByTestId('flow-sidebar-item-vps-onboarding');
    const readonlyItem = within(sidebar).getByTestId('flow-sidebar-item-read-only-inspect');
    expect(onboardItem).toHaveAttribute('aria-current', 'page');

    // Click second flow in sidebar -> immediately switches right Runbook stage
    fireEvent.click(readonlyItem);
    await screen.findByTestId('flow-step-row-01-sysinfo');
    expect(readonlyItem).toHaveAttribute('aria-current', 'page');
    expect(screen.getByTestId('flow-step-row-02-netcheck')).toBeInTheDocument();

    // Open NewFlowModal via sidebar 新建 button -> 3 tabs ONLY (templates / ai / blank; NO import tab!)
    fireEvent.click(within(sidebar).getByTestId('flow-new-btn'));
    const modal = await screen.findByTestId('flow-new-modal');
    expect(within(modal).getByTestId('flow-new-tab-templates')).toBeInTheDocument();
    expect(within(modal).getByTestId('flow-new-tab-ai')).toBeInTheDocument();
    expect(within(modal).getByTestId('flow-new-tab-blank')).toBeInTheDocument();
    expect(within(modal).queryByTestId('flow-new-tab-import')).not.toBeInTheDocument();

    const cards = Array.from(modal.querySelectorAll('[data-testid^="flow-template-card-"]'));
    expect(cards.length).toBe(3);
    expect(cards[0]).toHaveAttribute('data-testid', 'flow-template-card-vps-onboarding');
    expect(within(modal).getByTestId('flow-template-recommended-vps-onboarding')).toBeInTheDocument();
    assertZeroBannedCopy(multiView.container, 'zh-CN');
    assertStrictAsciiMono(multiView.container);
    multiView.unmount();

    // Empty-state 1-click quick-start creates and loads the 4-step Runbook
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([]);
    const createSpy = vi.spyOn(FlowApi, 'createFlow').mockResolvedValue(onboarding.dto);
    const emptyView = render(<FlowWorkspace locale="zh-CN" onAskAgent={vi.fn()} />);

    await screen.findByTestId('flow-empty-workspace');
    fireEvent.click(screen.getByTestId('flow-empty-create-onboarding-btn'));
    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          templateId: 'vps-onboarding',
        }),
      );
    });
    await screen.findByTestId('flow-step-row-01-inspect');
    assertZeroBannedCopy(emptyView.container, 'zh-CN');
    assertStrictAsciiMono(emptyView.container);
  });

  it('supports single-step cursor execution (单步), live elapsed timer, inline flush AI prompt drawer, idle row script accordion, and reset', async () => {
    const { dto: onboardingFlow, listItem } = makeFourStepOnboardingFlow();
    const now = '2026-12-05T01:30:00Z';
    const onAskAgent = vi.fn();

    let sseHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      sseHandler = cb;
      return vi.fn();
    });

    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([listItem]);
    vi.spyOn(FlowApi, 'getFlow').mockResolvedValue(onboardingFlow);
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());
    const readFileSpy = vi
      .spyOn(FlowApi, 'readFlowFile')
      .mockResolvedValue('#!/usr/bin/env sh\nuname -m && sysctl -n net.ipv4.tcp_congestion_control\n');

    const runSpy = vi
      .spyOn(FlowApi, 'runFlow')
      .mockResolvedValueOnce({
        needsTrust: false,
        result: {
          run: {
            id: 'flr-step-1',
            slug: 'vps-onboarding',
            flowName: '节点上线与测速',
            triggerSource: 'step_test',
            status: 'passed',
            codeDigest: onboardingFlow.detail.summary.codeDigest,
            hostIds: ['hk-prod-01'],
            summary: 'Step 1 passed',
            startedAt: now,
            finishedAt: now,
            createdAt: now,
          },
          hosts: {
            'hk-prod-01': {
              hostId: 'hk-prod-01',
              hostName: 'hk-prod-01',
              status: 'passed',
              steps: [
                {
                  runId: 'flr-step-1',
                  slug: 'vps-onboarding',
                  hostId: 'hk-prod-01',
                  stepId: '01-inspect',
                  stepIndex: 0,
                  kind: 'script',
                  status: 'passed',
                  summary: 'Debian 12 · x86_64 · BBR',
                  output: { os: 'Debian 12', arch: 'x86_64', bbrStatus: 'bbr' },
                  logText: '$ uname -m\nx86_64\nbbr',
                  durationMs: 200,
                  startedAt: now,
                  finishedAt: now,
                },
              ],
            },
          },
        },
      } as RunFlowResponse)
      .mockResolvedValueOnce({
        needsTrust: false,
        result: {
          run: {
            id: 'flr-step-2',
            slug: 'vps-onboarding',
            flowName: '节点上线与测速',
            triggerSource: 'step_test',
            status: 'passed',
            codeDigest: onboardingFlow.detail.summary.codeDigest,
            hostIds: ['hk-prod-01'],
            summary: 'Step 2 passed',
            startedAt: now,
            finishedAt: now,
            createdAt: now,
          },
          hosts: {
            'hk-prod-01': {
              hostId: 'hk-prod-01',
              hostName: 'hk-prod-01',
              status: 'passed',
              priorSteps: ['01-inspect'],
              steps: [
                {
                  runId: 'flr-step-2',
                  slug: 'vps-onboarding',
                  hostId: 'hk-prod-01',
                  stepId: '02-ip-quality',
                  stepIndex: 1,
                  kind: 'script',
                  status: 'passed',
                  summary: '原生 ISP · 风险 8/100',
                  durationMs: 800,
                  startedAt: now,
                  finishedAt: now,
                },
              ],
            },
          },
        },
      } as RunFlowResponse);

    const { container } = render(<FlowWorkspace locale="zh-CN" onAskAgent={onAskAgent} />);
    const step1Row = await screen.findByTestId('flow-step-row-01-inspect');

    expect(screen.getByTestId('flow-step-scope-01-inspect').textContent).toBe('SSH');
    expect(screen.queryByTestId('flow-total-elapsed')).not.toBeInTheDocument();
    expect(screen.queryByTestId('flow-reset-btn')).not.toBeInTheDocument();

    // Idle step click -> inline Script tab shows entry command, expands source on demand (zero modal)
    fireEvent.click(step1Row);
    expect((await screen.findByTestId('flow-step-sheet-script-01-inspect')).textContent).toContain(
      'sh scripts/01-inspect/run.sh',
    );
    expect(readFileSpy).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('flow-step-sheet-script-toggle-01-inspect'));
    await waitFor(() => {
      expect(readFileSpy).toHaveBeenCalledWith('vps-onboarding', 'scripts/01-inspect/run.sh');
    });
    expect(
      (await screen.findByTestId('flow-step-sheet-script-source-01-inspect')).textContent,
    ).toContain('net.ipv4.tcp_congestion_control');
    fireEvent.click(step1Row);

    fireEvent.click(screen.getByTestId('flow-toggle-ai-prompt-btn'));
    const aiDrawer = await screen.findByTestId('flow-ai-prompt-drawer');
    fireEvent.change(within(aiDrawer).getByTestId('flow-ai-prompt-input'), {
      target: { value: '加上流媒体解锁检测，并且已有协议直接测速不询问' },
    });
    fireEvent.click(within(aiDrawer).getByTestId('flow-apply-ai-prompt-btn'));
    expect(onAskAgent).toHaveBeenCalledWith(
      expect.objectContaining({
        flowSlug: 'vps-onboarding',
        prompt: '加上流媒体解锁检测，并且已有协议直接测速不询问',
      }),
    );
    expect((screen.getByTestId('flow-policy-select') as HTMLSelectElement).value).toBe('unattended');
    expect(screen.queryByTestId('flow-ai-updated-hint')).not.toBeInTheDocument();
    onboardingFlow.binding = {
      ...onboardingFlow.binding!,
      params: { ...(onboardingFlow.binding?.params ?? {}), reconcile_action: 'unattended' },
    };
    await act(async () => {
      sseHandler?.('flow:updated', { slug: 'vps-onboarding', action: 'upsert' });
    });
    expect(await screen.findByTestId('flow-ai-updated-hint')).toBeInTheDocument();

    // Single-step 1 -> 2
    fireEvent.click(screen.getByTestId('flow-step-btn'));
    await waitFor(() => {
      expect(runSpy).toHaveBeenNthCalledWith(
        1,
        expect.objectContaining({
          slug: 'vps-onboarding',
          onlyStepId: '01-inspect',
          params: expect.objectContaining({ reconcile_action: 'unattended' }),
        }),
      );
    });
    await waitFor(() => {
      expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute(
        'data-step-status',
        'passed',
      );
    });
    expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByTestId('flow-step-time-01-inspect').textContent).toBe('0.2s');
    expect(screen.getByTestId('flow-total-elapsed').textContent).toBe('0.2s');

    fireEvent.click(screen.getByTestId('flow-step-btn'));
    await waitFor(() => {
      expect(runSpy).toHaveBeenNthCalledWith(
        2,
        expect.objectContaining({
          slug: 'vps-onboarding',
          onlyStepId: '02-ip-quality',
        }),
      );
    });
    await waitFor(() => {
      expect(screen.getByTestId('flow-step-row-02-ip-quality')).toHaveAttribute(
        'data-step-status',
        'passed',
      );
    });
    expect(screen.getByTestId('flow-step-checkpoint-badge-01-inspect')).toBeInTheDocument();
    expect(screen.getByTestId('flow-total-elapsed').textContent).toBe('1.0s');

    // Reset clears all step states & timer
    fireEvent.click(screen.getByTestId('flow-reset-btn'));
    expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute('data-step-status', 'idle');
    expect(screen.queryByTestId('flow-total-elapsed')).not.toBeInTheDocument();
    expect(screen.queryByTestId('flow-reset-btn')).not.toBeInTheDocument();

    assertZeroBannedCopy(container, 'zh-CN');
    assertStrictAsciiMono(container);
  });

  it('auto-expands waiting_choice, resolves via FlowApi.resolveFlowChoice(reuse), renders priorSteps checkpoints and Step 4 throughput bars', async () => {
    const { dto: onboardingFlow, listItem } = makeFourStepOnboardingFlow();
    const now = '2026-12-05T01:35:00Z';

    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([listItem]);
    vi.spyOn(FlowApi, 'getFlow').mockResolvedValue(onboardingFlow);
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());

    vi.spyOn(FlowApi, 'runFlow').mockResolvedValue({
      needsTrust: false,
      result: {
        run: {
          id: 'flr-wait-hk',
          slug: 'vps-onboarding',
          flowName: '节点上线与测速',
          triggerSource: 'manual',
          status: 'waiting_choice',
          codeDigest: onboardingFlow.detail.summary.codeDigest,
          hostIds: ['hk-prod-01'],
          summary: '检测到运行中的 sing-box 1.14.2，请选择处理方式',
          startedAt: now,
          createdAt: now,
        },
        hosts: {
          'hk-prod-01': {
            hostId: 'hk-prod-01',
            hostName: 'hk-prod-01',
            status: 'waiting_choice',
            steps: [
              {
                runId: 'flr-wait-hk',
                slug: 'vps-onboarding',
                hostId: 'hk-prod-01',
                stepId: '01-inspect',
                stepIndex: 0,
                kind: 'script',
                status: 'passed',
                summary: 'Debian 12 · x86_64 · BBR',
                durationMs: 220,
                startedAt: now,
                finishedAt: now,
              },
              {
                runId: 'flr-wait-hk',
                slug: 'vps-onboarding',
                hostId: 'hk-prod-01',
                stepId: '02-ip-quality',
                stepIndex: 1,
                kind: 'script',
                status: 'passed',
                summary: '原生 ISP · 风险 8/100',
                durationMs: 740,
                startedAt: now,
                finishedAt: now,
              },
              {
                runId: 'flr-wait-hk',
                slug: 'vps-onboarding',
                hostId: 'hk-prod-01',
                stepId: '03-reconcile-singbox',
                stepIndex: 2,
                kind: 'app',
                status: 'waiting_choice',
                summary: '检测到运行中的 sing-box 1.14.2，请选择处理方式',
                output: {
                  existingVersion: '1.14.2',
                  probe: {
                    inbounds: [
                      {
                        type: 'vless-reality',
                        listen_port: 20443,
                        sni: 'www.apple.com',
                        derivedPublicKey: true,
                      },
                      {
                        type: 'hysteria2',
                        listen_port: 28443,
                        reusable: true,
                      },
                    ],
                  },
                },
                durationMs: 310,
                startedAt: now,
              },
            ],
          },
        },
      },
    } as RunFlowResponse);

    let resolveChoiceDeferred!: (resp: RunFlowResponse) => void;
    const resolveChoiceSpy = vi.spyOn(FlowApi, 'resolveFlowChoice').mockImplementation(
      () =>
        new Promise<RunFlowResponse>((res) => {
          resolveChoiceDeferred = res;
        }),
    );

    const { container } = render(<FlowWorkspace locale="zh-CN" onAskAgent={vi.fn()} />);
    await screen.findByTestId('flow-step-row-03-reconcile-singbox');

    fireEvent.click(screen.getByTestId('flow-run-btn'));

    const choicePanel = await screen.findByTestId('flow-choice-panel-03-reconcile-singbox');
    expect(screen.getByTestId('flow-run-btn-label').textContent).toBe('等待选择');
    expect(screen.getByTestId('flow-run-btn')).toBeDisabled();
    expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByTestId('flow-step-row-03-reconcile-singbox')).toHaveAttribute('aria-expanded', 'true');

    const inboundsBox = within(choicePanel).getByTestId('flow-choice-inbounds-03-reconcile-singbox');
    expect(inboundsBox.textContent).toContain('VLESS + Reality');
    expect(inboundsBox.textContent).toContain(':20443');
    expect(inboundsBox.textContent).toContain('Hysteria2');
    expect(inboundsBox.textContent).toContain(':28443');

    fireEvent.click(within(choicePanel).getByTestId('flow-choice-reuse-btn'));

    await waitFor(() => {
      expect(resolveChoiceSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          slug: 'vps-onboarding',
          runId: 'flr-wait-hk',
          hostId: 'hk-prod-01',
          choice: 'reuse',
        }),
      );
    });
    expect(await screen.findByTestId('flow-choice-resolving')).toBeInTheDocument();
    expect(screen.getByTestId('flow-choice-reuse-btn')).toBeDisabled();
    expect(screen.getByTestId('flow-choice-reinstall-btn')).toBeDisabled();

    await act(async () => {
      resolveChoiceDeferred({
        needsTrust: false,
        result: {
          run: {
            id: 'flr-wait-hk-resumed',
            slug: 'vps-onboarding',
            flowName: '节点上线与测速',
            triggerSource: 'manual',
            status: 'passed',
            codeDigest: onboardingFlow.detail.summary.codeDigest,
            hostIds: ['hk-prod-01'],
            summary: '4 steps completed',
            startedAt: now,
            finishedAt: now,
            createdAt: now,
          },
          reusedPrior: true,
          hosts: {
            'hk-prod-01': {
              hostId: 'hk-prod-01',
              hostName: 'hk-prod-01',
              status: 'passed',
              priorSteps: ['01-inspect', '02-ip-quality'],
              steps: [
                {
                  runId: 'flr-wait-hk-resumed',
                  slug: 'vps-onboarding',
                  hostId: 'hk-prod-01',
                  stepId: '03-reconcile-singbox',
                  stepIndex: 2,
                  kind: 'app',
                  status: 'passed',
                  summary: '已复用现有 sing-box 1.14.2 (:20443 / :28443)',
                  output: { mode: 'reused_existing' },
                  durationMs: 280,
                  startedAt: now,
                  finishedAt: now,
                },
                {
                  runId: 'flr-wait-hk-resumed',
                  slug: 'vps-onboarding',
                  hostId: 'hk-prod-01',
                  stepId: '04-speedtest',
                  stepIndex: 3,
                  kind: 'app',
                  status: 'passed',
                  summary: 'VLESS :20443 最快 · 486 Mbps / 19 ms',
                  output: {
                    recommendedProto: 'vless-reality',
                    protocols: [
                      {
                        protocol: 'vless-reality',
                        port: 20443,
                        reachable: true,
                        ttfbMs: 19,
                        singleMbps: 320,
                        multiMbps: 486,
                        recommended: true,
                      },
                      {
                        protocol: 'hysteria2',
                        port: 28443,
                        reachable: true,
                        ttfbMs: 22,
                        singleMbps: 290,
                        multiMbps: 441,
                        recommended: false,
                      },
                    ],
                  },
                  durationMs: 1820,
                  startedAt: now,
                  finishedAt: now,
                },
              ],
            },
          },
        },
      } as RunFlowResponse);
    });

    await waitFor(() => {
      expect(screen.getByTestId('flow-run-btn-label').textContent).toBe('重新运行');
    });

    expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute(
      'data-checkpoint-reused',
      'true',
    );
    expect(screen.getByTestId('flow-step-checkpoint-badge-01-inspect')).toBeInTheDocument();
    expect(screen.getByTestId('flow-step-checkpoint-badge-02-ip-quality')).toBeInTheDocument();
    expect(screen.getByTestId('flow-step-row-03-reconcile-singbox')).toHaveAttribute(
      'aria-expanded',
      'false',
    );

    const inlineBars = await screen.findByTestId('flow-speedtest-bars-04-speedtest');
    expect(inlineBars.textContent).toContain('VLESS + Reality');
    expect(inlineBars.textContent).toContain(':20443');
    expect(inlineBars.textContent).toContain('486 Mbps');
    expect(inlineBars.textContent).toContain('19 ms');
    expect(inlineBars.textContent).toContain('Hysteria2');
    expect(inlineBars.textContent).toContain('441 Mbps');

    assertZeroBannedCopy(container, 'zh-CN');
    assertStrictAsciiMono(container);
  });

  it('handles live flow:choice_required SSE, kernel diagnostics fixNote/suggestedDiff, and minimal overflow menu in en-US', async () => {
    const { dto: onboardingFlow, listItem } = makeFourStepOnboardingFlow();
    const now = '2026-12-05T01:40:00Z';
    const onAskAgent = vi.fn();

    let sseHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      sseHandler = cb;
      return vi.fn();
    });

    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([listItem]);
    vi.spyOn(FlowApi, 'getFlow').mockResolvedValue(onboardingFlow);
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());

    const { container } = render(<FlowWorkspace locale="en-US" onAskAgent={onAskAgent} />);
    await screen.findByTestId('flow-step-row-03-reconcile-singbox');

    expect(hasCjk(screen.getByTestId('flow-sidebar').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-topbar').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-hosts-bar').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-footnote').textContent ?? '')).toBe(false);
    assertZeroBannedCopy(container, 'en-US');
    assertStrictAsciiMono(container);

    // Emit live flow:choice_required on canonical flow:run channel
    await act(async () => {
      sseHandler?.('flow:run', {
        event: 'flow:choice_required',
        slug: 'vps-onboarding',
        runId: 'flr-sse-choice-1',
        hostId: 'hk-prod-01',
        stepId: '03-reconcile-singbox',
        summary: 'Active sing-box detected',
        output: {
          existingVersion: '1.14.2',
          probe: { inbounds: [{ type: 'vless-reality', listen_port: 20443, sni: 'www.apple.com' }] },
        },
      });
    });
    expect(await screen.findByTestId('flow-choice-panel-03-reconcile-singbox')).toBeInTheDocument();

    // Emit failed step with Phase 4 kernel diagnostics (fixNote + suggestedDiff)
    await act(async () => {
      sseHandler?.('flow:step', {
        runId: 'flr-sse-fail-1',
        slug: 'vps-onboarding',
        hostId: 'hk-prod-01',
        stepId: '03-reconcile-singbox',
        stepIndex: 2,
        kind: 'app',
        status: 'failed',
        summary: 'systemctl: not found (exit 127)',
        logText: 'sh: line 7: systemctl: not found (exit 127)',
        output: {
          diagnostics: {
            failedStepId: '03-reconcile-singbox',
            exitCode: 127,
            stderrTail: 'sh: line 7: systemctl: not found (exit 127)',
            fixNote: 'Detected Alpine OpenRC environment without systemd; switch service manager to rc-service and bind NAT range 30100-30120.',
            suggestedDiff: '- systemctl enable --now sing-box\n+ rc-update add sing-box && rc-service sing-box restart',
          },
        },
        durationMs: 420,
        startedAt: now,
        finishedAt: now,
      });
    });

    await screen.findByTestId('flow-step-failure-bar-03-reconcile-singbox');
    expect(screen.getByTestId('flow-rescue-note').textContent).toContain('Alpine OpenRC');
    expect(screen.queryByTestId('flow-rescue-diff')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('flow-rescue-diff-toggle'));
    const diffPre = await screen.findByTestId('flow-rescue-diff');
    expect(diffPre.textContent).toContain('rc-service sing-box restart');
    assertStrictAsciiMono(container);

    fireEvent.click(screen.getByTestId('flow-rescue-apply-btn'));
    expect(onAskAgent).toHaveBeenCalledWith(
      expect.objectContaining({
        flowSlug: 'vps-onboarding',
        flowStepId: '03-reconcile-singbox',
      }),
    );

    const runSpy = vi.spyOn(FlowApi, 'runFlow').mockResolvedValueOnce({ needsTrust: false } as RunFlowResponse);
    fireEvent.click(screen.getByTestId('flow-retry-step-btn'));
    await waitFor(() => {
      expect(runSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          slug: 'vps-onboarding',
          startFromStepId: '03-reconcile-singbox',
        }),
      );
    });

    // Overflow ⋯ menu ONLY exposes Schedule & Delete (ZERO trust/export/dir)
    fireEvent.click(screen.getByTestId('flow-overflow-menu-btn'));
    const overflow = await screen.findByTestId('flow-overflow-menu');
    expect(within(overflow).queryByTestId('flow-menu-trust')).not.toBeInTheDocument();
    expect(within(overflow).queryByTestId('flow-menu-export')).not.toBeInTheDocument();
    expect(within(overflow).queryByTestId('flow-menu-dir')).not.toBeInTheDocument();

    fireEvent.click(within(overflow).getByTestId('flow-menu-schedule'));
    const schedModal = await screen.findByTestId('flow-schedule-modal');
    assertStrictAsciiMono(schedModal);
    fireEvent.keyDown(schedModal, { key: 'Escape', code: 'Escape' });

    assertZeroBannedCopy(container, 'en-US');
    assertStrictAsciiMono(container);
  });

  it('Wave B P0-4/P0-5/P0-6/P1-1/P1-2 regressions: cross-flow SSE isolation, double-click & stop/error finalization, IME & Escape focus, chunk log join, and en-US failure diagnosis', async () => {
    const onboarding = makeFourStepOnboardingFlow();
    const readonly = makeReadOnlyInspectFlow();
    const now = '2026-12-05T03:00:00Z';
    const onAskAgent = vi.fn();

    let sseHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      sseHandler = cb;
      return vi.fn();
    });
    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([onboarding.listItem, readonly.listItem]);
    vi.spyOn(FlowApi, 'getFlow').mockImplementation(async (slug) =>
      slug === 'read-only-inspect' ? readonly.dto : onboarding.dto,
    );
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());
    vi.spyOn(FlowApi, 'cancelRun').mockResolvedValue(undefined as never);

    let resolveFirstRun!: (resp: RunFlowResponse) => void;
    const runSpy = vi
      .spyOn(FlowApi, 'runFlow')
      .mockImplementationOnce(
        () =>
          new Promise<RunFlowResponse>((res) => {
            resolveFirstRun = res;
          }),
      )
      .mockResolvedValueOnce({ error: 'SSH handshake refused' } as RunFlowResponse)
      .mockRejectedValueOnce(new Error('network reset during step'));

    const { container } = render(<FlowWorkspace locale="en-US" onAskAgent={onAskAgent} />);
    await screen.findByTestId('flow-step-row-01-inspect');

    // P0-6: IME composition Enter MUST NOT submit; Escape closes drawer and returns focus to toggle button
    const toggleAiBtn = screen.getByTestId('flow-toggle-ai-prompt-btn');
    fireEvent.click(toggleAiBtn);
    const aiInput = await screen.findByTestId('flow-ai-prompt-input');
    fireEvent.change(aiInput, { target: { value: 'Add latency check' } });
    fireEvent.keyDown(aiInput, { key: 'Enter', keyCode: 229, isComposing: true });
    expect(onAskAgent).not.toHaveBeenCalled();
    expect(screen.getByTestId('flow-ai-prompt-drawer')).toBeInTheDocument();

    fireEvent.keyDown(aiInput, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('flow-ai-prompt-drawer')).not.toBeInTheDocument();
      expect(document.activeElement).toBe(toggleAiBtn);
    });

    // P0-5a: Rapid double-click on Run issues ONLY 1 FlowApi.runFlow RPC
    const runBtn = screen.getByTestId('flow-run-btn');
    fireEvent.click(runBtn);
    fireEvent.click(screen.getByTestId('flow-step-btn'));
    expect(runSpy).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute(
      'data-step-status',
      'running',
    );

    // P1-1: flow:step_log chunk concatenation preserves lines without injecting spurious newlines
    await act(async () => {
      sseHandler?.('flow:step_log', {
        runId: 'flr-live-chunk',
        slug: 'vps-onboarding',
        hostId: 'hk-prod-01',
        stepId: '01-inspect',
        chunk: 'kernel=6.8 ',
      });
      sseHandler?.('flow:step_log', {
        runId: 'flr-live-chunk',
        slug: 'vps-onboarding',
        hostId: 'hk-prod-01',
        stepId: '01-inspect',
        chunk: 'bbr=enabled\nline2-ok\n',
      });
    });
    fireEvent.click(screen.getByTestId('flow-step-row-01-inspect'));
    fireEvent.click(await screen.findByTestId('flow-step-sheet-tab-terminal-01-inspect'));
    expect((await screen.findByTestId('flow-step-sheet-terminal-01-inspect')).textContent).toBe(
      'kernel=6.8 bbr=enabled\nline2-ok\n',
    );

    // P0-5b: Clicking Stop while running transitions optimistic running step out of spinner -> paused
    fireEvent.click(screen.getByTestId('flow-run-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute(
        'data-step-status',
        'paused',
      );
    });
    resolveFirstRun({ needsTrust: false } as RunFlowResponse);

    // P0-5c: resp.error transitions optimistic running step -> failed (not infinite spinner)
    fireEvent.click(screen.getByTestId('flow-reset-btn'));
    fireEvent.click(screen.getByTestId('flow-step-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute(
        'data-step-status',
        'failed',
      );
    });
    expect(screen.getByTestId('flow-error-banner').textContent).toContain('SSH handshake refused');

    // P0-5d: thrown runFlow error also finalizes running step -> failed
    fireEvent.click(screen.getByTestId('flow-reset-btn'));
    fireEvent.click(screen.getByTestId('flow-step-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute(
        'data-step-status',
        'failed',
      );
    });
    expect(screen.getByTestId('flow-error-banner').textContent).toContain('network reset during step');

    // P1-2: en-US failure diagnosis does NOT leak zh-CN fixNote; synthesizes English fix from stderr/fixCode
    await act(async () => {
      sseHandler?.('flow:step', {
        runId: 'flr-en-diag',
        slug: 'vps-onboarding',
        hostId: 'hk-prod-01',
        stepId: '03-reconcile-singbox',
        stepIndex: 2,
        kind: 'app',
        status: 'needs_rescue',
        summary: 'systemctl: not found',
        logText: 'sh: systemctl: not found',
        output: {
          diagnostics: {
            fixCode: 'no_systemd',
            fixNote: '检测到目标主机无 systemd，请切换至 OpenRC 启动服务。',
            stderrTail: 'sh: systemctl: not found',
            hostFacts: { os: 'Alpine 3.20', serviceManager: 'OpenRC', portRange: '30100-30120' },
          },
        },
        durationMs: 310,
        startedAt: now,
        finishedAt: now,
      });
    });
    const step3FailBar = await screen.findByTestId('flow-step-failure-bar-03-reconcile-singbox');
    const enRescueNote = within(step3FailBar).getByTestId('flow-rescue-note').textContent ?? '';
    expect(enRescueNote).toContain('OpenRC');
    expect(hasCjk(enRescueNote)).toBe(false);

    // P0-4: Switching sidebar to read-only-inspect drops stale SSE events from vps-onboarding
    fireEvent.click(screen.getByTestId('flow-sidebar-item-read-only-inspect'));
    await screen.findByTestId('flow-step-row-01-sysinfo');
    await act(async () => {
      sseHandler?.('flow:step', {
        runId: 'flr-stale-onboard',
        slug: 'vps-onboarding',
        hostId: 'hk-prod-01',
        stepId: '01-sysinfo',
        stepIndex: 0,
        kind: 'script',
        status: 'failed',
        summary: 'stale failure from previous flow',
        durationMs: 120,
        startedAt: now,
        finishedAt: now,
      });
    });
    expect(screen.getByTestId('flow-step-row-01-sysinfo')).toHaveAttribute(
      'data-step-status',
      'idle',
    );
    expect(screen.queryByTestId('flow-step-failure-bar-01-sysinfo')).not.toBeInTheDocument();

    assertZeroBannedCopy(container, 'en-US');
    assertStrictAsciiMono(container);
  });

  it('F-P0-3: serializes initial mount seed without host clobber, hydrates artifacts & running state, resets runUi on mounted slug switch, and scrolls seeded step into view', async () => {
    const onboarding = makeFourStepOnboardingFlow();
    const readonly = makeReadOnlyInspectFlow();
    const now = '2026-12-05T04:00:00Z';
    const onClearSeed = vi.fn();

    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([onboarding.listItem, readonly.listItem]);
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());
    vi.spyOn(FlowApi, 'updateBinding').mockResolvedValue(onboarding.dto.binding!);
    vi.spyOn(FlowApi, 'getFlow').mockImplementation(async (slug) =>
      slug === 'read-only-inspect' ? readonly.dto : onboarding.dto,
    );
    vi.spyOn(FlowApi, 'getRunDetail').mockImplementation(async (runId) => {
      if (runId === 'flr-running-1') {
        return {
          run: {
            id: 'flr-running-1',
            slug: 'vps-onboarding',
            flowName: '节点上线与测速',
            triggerSource: 'manual',
            status: 'running',
            codeDigest: onboarding.dto.detail.summary.codeDigest,
            hostIds: ['us-alpine-nat'],
            summary: 'Running step 2',
            startedAt: now,
            createdAt: now,
          },
          steps: [
            {
              runId: 'flr-running-1',
              slug: 'vps-onboarding',
              hostId: 'us-alpine-nat',
              stepId: '01-inspect',
              stepIndex: 0,
              kind: 'script',
              status: 'passed',
              summary: 'Alpine 3.20 · x86_64',
              durationMs: 180,
              startedAt: now,
              finishedAt: now,
            },
            {
              runId: 'flr-running-1',
              slug: 'vps-onboarding',
              hostId: 'us-alpine-nat',
              stepId: '02-ip-quality',
              stepIndex: 1,
              kind: 'script',
              status: 'running',
              summary: 'Checking IP...',
              durationMs: 0,
              startedAt: now,
            },
          ],
        };
      }
      return {
        run: {
          id: 'flr-replay-h2',
          slug: 'vps-onboarding',
          flowName: '节点上线与测速',
          triggerSource: 'manual',
          status: 'passed',
          codeDigest: onboarding.dto.detail.summary.codeDigest,
          hostIds: ['us-alpine-nat'],
          summary: '4 steps passed',
          startedAt: now,
          finishedAt: now,
          createdAt: now,
        },
        steps: [
          {
            runId: 'flr-replay-h2',
            slug: 'vps-onboarding',
            hostId: 'us-alpine-nat',
            stepId: '04-speedtest',
            stepIndex: 3,
            kind: 'app',
            status: 'passed',
            summary: 'VLESS :30101 · 312 Mbps',
            output: {
              protocols: [
                {
                  protocol: 'vless-reality',
                  port: 30101,
                  reachable: true,
                  ttfbMs: 28,
                  singleMbps: 220,
                  multiMbps: 312,
                  recommended: true,
                },
              ],
            },
            durationMs: 1400,
            startedAt: now,
            finishedAt: now,
          },
        ],
        artifacts: [
          {
            stepId: '04-speedtest',
            hostId: 'us-alpine-nat',
            kind: 'singbox_share_bundle',
            payload: {
              vlessUri: 'vless://nat-uuid@172.93.101.44:30101?security=reality#us-alpine-nat',
            },
          },
        ],
      } as never;
    });

    const scrollSpy = vi.fn();
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollSpy;

    try {
      const view = render(
        <FlowWorkspace
          locale="zh-CN"
          seed={{
            nonce: 101,
            slug: 'vps-onboarding',
            runId: 'flr-replay-h2',
            hostIds: ['us-alpine-nat'],
          }}
          onClearSeed={onClearSeed}
          onAskAgent={vi.fn()}
        />,
      );

      await screen.findByTestId('flow-speedtest-bars-04-speedtest');
      expect((screen.getByTestId('flow-host-select') as HTMLSelectElement).value).toBe(
        'us-alpine-nat',
      );
      expect(screen.getByTestId('flow-step-copy-uri-04-speedtest')).toBeInTheDocument();
      fireEvent.click(screen.getByTestId('flow-step-qr-04-speedtest'));
      const qrImg = (await screen.findByTestId('flow-step-qr-img-04-speedtest')) as HTMLImageElement;
      expect(qrImg.src.startsWith('data:image/svg+xml')).toBe(true);
      await waitFor(() => {
        expect(onClearSeed).toHaveBeenCalledTimes(1);
      });

      view.rerender(
        <FlowWorkspace
          locale="zh-CN"
          seed={{
            nonce: 102,
            slug: 'vps-onboarding',
            runId: 'flr-running-1',
            hostIds: ['us-alpine-nat'],
          }}
          onClearSeed={onClearSeed}
          onAskAgent={vi.fn()}
        />,
      );
      await waitFor(() => {
        expect(screen.getByTestId('flow-run-btn-label').textContent).toBe('停止');
        expect(screen.getByTestId('flow-step-row-02-ip-quality')).toHaveAttribute(
          'data-step-status',
          'running',
        );
      });

      view.rerender(
        <FlowWorkspace
          locale="zh-CN"
          seed={{
            nonce: 103,
            slug: 'read-only-inspect',
            stepId: '02-netcheck',
          }}
          onClearSeed={onClearSeed}
          onAskAgent={vi.fn()}
        />,
      );

      const seededRow = await screen.findByTestId('flow-step-row-02-netcheck');
      await waitFor(() => {
        expect(seededRow).toHaveAttribute('aria-expanded', 'true');
        expect(seededRow).toHaveAttribute('data-step-status', 'idle');
        expect(screen.queryByTestId('flow-total-elapsed')).not.toBeInTheDocument();
        expect(screen.getByTestId('flow-run-btn-label').textContent).toBe('运行');
        expect(scrollSpy).toHaveBeenCalled();
      });

      assertZeroBannedCopy(view.container, 'zh-CN');
      assertStrictAsciiMono(view.container);
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('F-P1-2: invalidates open Script tab on flow:updated sha256 change without clobbering selectedHostId', async () => {
    const onboarding = makeFourStepOnboardingFlow();
    let currentDto = onboarding.dto;

    let sseHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      sseHandler = cb;
      return vi.fn();
    });
    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([onboarding.listItem]);
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());
    vi.spyOn(FlowApi, 'updateBinding').mockResolvedValue(onboarding.dto.binding!);
    vi.spyOn(FlowApi, 'getFlow').mockImplementation(async () => currentDto);
    const readFileSpy = vi
      .spyOn(FlowApi, 'readFlowFile')
      .mockResolvedValueOnce('#!/usr/bin/env sh\necho inspect-v1\n')
      .mockResolvedValueOnce('#!/usr/bin/env sh\necho inspect-v2-updated\n');

    const { container } = render(<FlowWorkspace locale="zh-CN" onAskAgent={vi.fn()} />);
    const step1Row = await screen.findByTestId('flow-step-row-01-inspect');

    fireEvent.change(screen.getByTestId('flow-host-select'), {
      target: { value: 'us-alpine-nat' },
    });
    expect((screen.getByTestId('flow-host-select') as HTMLSelectElement).value).toBe(
      'us-alpine-nat',
    );

    fireEvent.click(step1Row);
    expect((await screen.findByTestId('flow-step-sheet-script-01-inspect')).textContent).toContain(
      'sh scripts/01-inspect/run.sh',
    );
    fireEvent.click(screen.getByTestId('flow-step-sheet-script-toggle-01-inspect'));
    await waitFor(() => {
      expect(
        screen.getByTestId('flow-step-sheet-script-source-01-inspect').textContent,
      ).toContain('echo inspect-v1');
    });

    currentDto = {
      ...onboarding.dto,
      detail: {
        ...onboarding.dto.detail,
        files: onboarding.dto.detail.files.map((f) =>
          f.path === 'scripts/01-inspect/run.sh'
            ? { ...f, sha256: 'abc2-v2-updated', size: 148 }
            : f,
        ),
      },
    };
    await act(async () => {
      sseHandler?.('flow:updated', { slug: 'vps-onboarding', action: 'upsert' });
    });

    await waitFor(() => {
      expect(readFileSpy).toHaveBeenCalledTimes(2);
      expect(
        screen.getByTestId('flow-step-sheet-script-source-01-inspect').textContent,
      ).toContain('echo inspect-v2-updated');
    });
    expect((screen.getByTestId('flow-host-select') as HTMLSelectElement).value).toBe(
      'us-alpine-nat',
    );
    expect(screen.getByTestId('flow-ai-updated-hint')).toBeInTheDocument();

    assertZeroBannedCopy(container, 'zh-CN');
    assertStrictAsciiMono(container);
  });

  it('F-P1-3: handles pure-policy prompts locally without calling onAskAgent and collapses sidebar cleanly with agentDrawerOpen', async () => {
    const onboarding = makeFourStepOnboardingFlow();
    const onAskAgent = vi.fn();

    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanHosts());
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([onboarding.listItem]);
    vi.spyOn(FlowApi, 'getFlow').mockResolvedValue(onboarding.dto);
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());
    const updateBindingSpy = vi
      .spyOn(FlowApi, 'updateBinding')
      .mockImplementation(async (b) => b);

    const origWidth = window.innerWidth;
    Object.defineProperty(window, 'innerWidth', { value: 1280, configurable: true });

    try {
      const view = render(
        <FlowWorkspace locale="zh-CN" agentDrawerOpen={false} onAskAgent={onAskAgent} />,
      );
      await screen.findByTestId('flow-step-row-01-inspect');

      fireEvent.click(screen.getByTestId('flow-toggle-ai-prompt-btn'));
      fireEvent.change(await screen.findByTestId('flow-ai-prompt-input'), {
        target: { value: '遇已有服务直接测速' },
      });
      fireEvent.click(screen.getByTestId('flow-apply-ai-prompt-btn'));

      expect((screen.getByTestId('flow-policy-select') as HTMLSelectElement).value).toBe(
        'unattended',
      );
      expect(onAskAgent).not.toHaveBeenCalled();
      expect(screen.getByTestId('flow-ai-updated-hint')).toBeInTheDocument();
      await waitFor(() => {
        expect(updateBindingSpy).toHaveBeenCalledWith(
          expect.objectContaining({
            params: expect.objectContaining({ reconcile_action: 'unattended' }),
          }),
        );
      });

      fireEvent.click(screen.getByTestId('flow-toggle-ai-prompt-btn'));
      fireEvent.change(await screen.findByTestId('flow-ai-prompt-input'), {
        target: { value: '询问我' },
      });
      fireEvent.click(screen.getByTestId('flow-apply-ai-prompt-btn'));
      expect((screen.getByTestId('flow-policy-select') as HTMLSelectElement).value).toBe('auto');
      expect(onAskAgent).not.toHaveBeenCalled();

      expect(screen.getByTestId('flow-sidebar')).toHaveAttribute('data-collapsed', 'false');
      expect(screen.getByTestId('flow-sidebar-toggle-btn')).toHaveAttribute(
        'aria-expanded',
        'true',
      );

      view.rerender(
        <FlowWorkspace locale="zh-CN" agentDrawerOpen={true} onAskAgent={onAskAgent} />,
      );
      await waitFor(() => {
        expect(screen.getByTestId('flow-sidebar')).toHaveAttribute('data-collapsed', 'true');
        expect(screen.getByTestId('flow-sidebar-toggle-btn')).toHaveAttribute(
          'aria-expanded',
          'false',
        );
      });

      view.rerender(
        <FlowWorkspace locale="zh-CN" agentDrawerOpen={false} onAskAgent={onAskAgent} />,
      );
      await waitFor(() => {
        expect(screen.getByTestId('flow-sidebar')).toHaveAttribute('data-collapsed', 'false');
      });

      fireEvent.click(screen.getByTestId('flow-sidebar-toggle-btn'));
      expect(screen.getByTestId('flow-sidebar')).toHaveAttribute('data-collapsed', 'true');
      fireEvent.click(screen.getByTestId('flow-sidebar-toggle-btn'));
      expect(screen.getByTestId('flow-sidebar')).toHaveAttribute('data-collapsed', 'false');

      Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true });
      view.rerender(
        <FlowWorkspace locale="zh-CN" agentDrawerOpen={true} onAskAgent={onAskAgent} />,
      );
      expect(screen.getByTestId('flow-sidebar')).toHaveAttribute('data-collapsed', 'false');

      assertZeroBannedCopy(view.container, 'zh-CN');
      assertStrictAsciiMono(view.container);
    } finally {
      Object.defineProperty(window, 'innerWidth', { value: origWidth, configurable: true });
    }
  });

  it('F-P1-4 & F-P2-3: resets runUi when active host is deleted via vps:updated and wires Step 4 quick links to host & node pool', async () => {
    const onboarding = makeFourStepOnboardingFlow();
    const now = '2026-12-05T04:15:00Z';
    const onJumpToHost = vi.fn();
    const onOpenSubscriptions = vi.fn();
    const allHosts = makeCleanHosts();
    let currentHosts = allHosts;

    let sseHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      sseHandler = cb;
      return vi.fn();
    });
    vi.spyOn(HostsApi, 'list').mockImplementation(async () => currentHosts);
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([onboarding.listItem]);
    vi.spyOn(FlowApi, 'getFlow').mockResolvedValue(onboarding.dto);
    vi.spyOn(FlowApi, 'listTemplates').mockResolvedValue(makeTemplatesUnordered());
    vi.spyOn(FlowApi, 'runFlow').mockResolvedValue({
      needsTrust: false,
      result: {
        run: {
          id: 'flr-done-hk',
          slug: 'vps-onboarding',
          flowName: '节点上线与测速',
          triggerSource: 'manual',
          status: 'passed',
          codeDigest: onboarding.dto.detail.summary.codeDigest,
          hostIds: ['hk-prod-01'],
          summary: 'All passed',
          startedAt: now,
          finishedAt: now,
          createdAt: now,
        },
        hosts: {
          'hk-prod-01': {
            hostId: 'hk-prod-01',
            hostName: 'hk-prod-01',
            status: 'passed',
            steps: [
              {
                runId: 'flr-done-hk',
                slug: 'vps-onboarding',
                hostId: 'hk-prod-01',
                stepId: '04-speedtest',
                stepIndex: 3,
                kind: 'app',
                status: 'passed',
                summary: 'VLESS :20443 · 486 Mbps',
                output: {
                  protocols: [
                    {
                      protocol: 'vless-reality',
                      port: 20443,
                      reachable: true,
                      ttfbMs: 19,
                      singleMbps: 320,
                      multiMbps: 486,
                      recommended: true,
                    },
                  ],
                },
                durationMs: 1200,
                startedAt: now,
                finishedAt: now,
              },
            ],
          },
        },
      },
    } as RunFlowResponse);

    const { container } = render(
      <FlowWorkspace
        locale="zh-CN"
        onAskAgent={vi.fn()}
        onJumpToHost={onJumpToHost}
        onOpenSubscriptions={onOpenSubscriptions}
      />,
    );
    await screen.findByTestId('flow-step-row-04-speedtest');

    fireEvent.click(screen.getByTestId('flow-run-btn'));
    await screen.findByTestId('flow-speedtest-bars-04-speedtest');

    const jumpHostLink = screen.getByTestId('flow-step-jump-host-04-speedtest');
    const openSubsLink = screen.getByTestId('flow-step-open-subscriptions-04-speedtest');
    expect(jumpHostLink.textContent).toContain('查看主机');
    expect(openSubsLink.textContent).toContain('查看节点池');
    fireEvent.click(jumpHostLink);
    fireEvent.click(openSubsLink);
    expect(onJumpToHost).toHaveBeenCalledWith('hk-prod-01');
    expect(onOpenSubscriptions).toHaveBeenCalledTimes(1);

    assertZeroBannedCopy(container, 'zh-CN');
    assertStrictAsciiMono(container);

    currentHosts = [allHosts[1]];
    await act(async () => {
      sseHandler?.('vps:updated', { action: 'deleted', hostId: 'hk-prod-01' });
      await new Promise((res) => window.setTimeout(res, 220));
    });

    await waitFor(() => {
      expect((screen.getByTestId('flow-host-select') as HTMLSelectElement).value).toBe(
        'us-alpine-nat',
      );
      expect(screen.getByTestId('flow-step-row-04-speedtest')).toHaveAttribute(
        'data-step-status',
        'idle',
      );
      expect(screen.queryByTestId('flow-speedtest-bars-04-speedtest')).not.toBeInTheDocument();
      expect(screen.queryByTestId('flow-total-elapsed')).not.toBeInTheDocument();
      expect(screen.queryByTestId('flow-reset-btn')).not.toBeInTheDocument();
    });

    assertZeroBannedCopy(container, 'zh-CN');
    assertStrictAsciiMono(container);
  });
});
