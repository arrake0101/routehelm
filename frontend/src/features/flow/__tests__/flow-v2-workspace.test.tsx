import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import {
  FlowApi,
  HostsApi,
  SettingsApi,
  ShellApi,
  type DataDirInfoDTO,
  type FlowFullDTO,
  type HostRecord,
  type RunFlowResponse,
} from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { HitlApprovalCard } from '@/features/agent/HitlApprovalCard';
import { FlowWorkspace } from '../FlowWorkspace';
import { extractStepUri, isStepMutating, normalizeFlowStatus } from '../flowUtils';

const BANNED_ZH_COPY_PATTERNS = [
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

function assertNoCjkInMonoElements(container: HTMLElement): void {
  const monoEls = container.querySelectorAll('code, pre, kbd, .mono');
  for (const el of Array.from(monoEls)) {
    const text = el.textContent ?? '';
    expect(hasCjk(text), `Unexpected CJK inside monospace element: "${text}"`).toBe(false);
    expect(/[^\x00-\x7f]/.test(text), `Non-ASCII inside monospace element: "${text}"`).toBe(false);
  }
}

function makeCleanMockHosts(): HostRecord[] {
  return [
    {
      id: 'jp-tokyo-01',
      name: 'JP-Tokyo-01',
      host: '203.0.113.42',
      port: 22,
      username: 'root',
      authType: 'password',
      credRef: 'vault://ssh/jp-tokyo-01',
      status: 'online',
      region: 'JP',
      tags: ['prod'],
    } as unknown as HostRecord,
    {
      id: 'sg-bgp-02',
      name: 'SG-BGP-02',
      host: '198.51.100.22',
      port: 22,
      username: 'root',
      authType: 'password',
      credRef: 'vault://ssh/sg-bgp-02',
      status: 'online',
      region: 'SG',
      tags: ['edge'],
    } as unknown as HostRecord,
  ];
}

describe('Phase 4 Clean-Slate Runbook FlowWorkspace, Sidebar & DataDir Lifecycle', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('renders 232px warm-stone left flow sidebar + centered Runbook canvas with zero code-review/export/inspector chrome, zero banned words, and strict ASCII mono', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanMockHosts());

    const zhView = render(<FlowWorkspace locale="zh-CN" onAskAgent={() => {}} />);

    await screen.findByTestId('flow-workspace');
    await screen.findByTestId('flow-step-row-01-inspect');
    await screen.findByTestId('flow-step-row-03-reconcile-singbox');
    await screen.findByTestId('flow-step-row-04-speedtest');

    // Left 232px multi-flow sidebar + right centered Runbook stage
    expect(screen.getByTestId('flow-sidebar')).toBeInTheDocument();
    expect(screen.getByTestId('flow-new-btn')).toBeInTheDocument();
    expect(screen.getByTestId('flow-sidebar-list')).toBeInTheDocument();
    expect(screen.getByTestId('flow-sidebar-footer')).toBeInTheDocument();
    expect(screen.getByTestId('flow-sidebar-count')).toBeInTheDocument();
    expect(screen.getByTestId('flow-topbar')).toBeInTheDocument();
    expect(screen.getByTestId('flow-step-btn')).toBeInTheDocument();
    expect(screen.getByTestId('flow-run-btn')).toBeInTheDocument();
    expect(screen.getByTestId('flow-overflow-menu-btn')).toBeInTheDocument();
    expect(screen.getByTestId('flow-hosts-bar')).toBeInTheDocument();
    expect(screen.getByTestId('flow-host-select')).toBeInTheDocument();
    expect(screen.getByTestId('flow-policy-select')).toBeInTheDocument();
    expect(screen.getByTestId('flow-toggle-ai-prompt-btn')).toBeInTheDocument();
    expect(screen.getByTestId('flow-steps-list')).toBeInTheDocument();
    expect(screen.getByTestId('flow-footnote')).toBeInTheDocument();

    // Legacy Flow v2 CI-pipeline / trust-blocking / export UI MUST NOT exist
    expect(screen.queryByTestId('flow-step-inspector')).not.toBeInTheDocument();
    expect(screen.queryByTestId('flow-add-step-btn')).not.toBeInTheDocument();
    expect(screen.queryByTestId('flow-trust-pill')).not.toBeInTheDocument();
    expect(screen.queryByTestId('flow-run-status-panel')).not.toBeInTheDocument();
    expect(screen.queryByTestId('flow-trust-modal')).not.toBeInTheDocument();
    expect(screen.queryByTestId('flow-dir-modal')).not.toBeInTheDocument();
    expect(zhView.container.querySelectorAll('input[type="checkbox"]').length).toBe(0);
    expect(zhView.container.textContent ?? '').not.toMatch(/Eject|转自定义脚本|未保存/);

    // Overflow menu MUST NOT expose Trust Review, Export, or Disk Dir
    fireEvent.click(screen.getByTestId('flow-overflow-menu-btn'));
    const overflow = await screen.findByTestId('flow-overflow-menu');
    expect(within(overflow).getByTestId('flow-menu-schedule')).toBeInTheDocument();
    expect(within(overflow).getByTestId('flow-menu-delete')).toBeInTheDocument();
    expect(within(overflow).queryByTestId('flow-menu-trust')).not.toBeInTheDocument();
    expect(within(overflow).queryByTestId('flow-menu-export')).not.toBeInTheDocument();
    expect(within(overflow).queryByTestId('flow-menu-dir')).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId('flow-overflow-menu-btn'));

    // Wave 9 commercial zh-CN copy hygiene + strict ASCII mono guard
    const zhText = zhView.container.textContent ?? '';
    for (const pat of BANNED_ZH_COPY_PATTERNS) {
      expect(zhText, `Banned Wave 9 term ${pat} leaked into zh-CN FlowWorkspace`).not.toMatch(pat);
    }
    assertNoCjkInMonoElements(zhView.container);
    zhView.unmount();

    // en-US view MUST NOT leak CJK in built-in labels/chrome
    const enView = render(<FlowWorkspace locale="en-US" onAskAgent={() => {}} />);
    await screen.findByTestId('flow-step-row-01-inspect');
    expect(hasCjk(screen.getByTestId('flow-sidebar').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-topbar').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-hosts-bar').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-steps-list').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-footnote').textContent ?? '')).toBe(false);
    assertNoCjkInMonoElements(enView.container);
  });

  it('persists inline host and reconcile policy switches via updateBinding without triggering trust checks', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanMockHosts());
    const updateBindingSpy = vi.spyOn(FlowApi, 'updateBinding');
    const trustDiffSpy = vi.spyOn(FlowApi, 'getTrustDiff');

    render(<FlowWorkspace locale="zh-CN" onAskAgent={() => {}} />);
    await screen.findByTestId('flow-step-row-01-inspect');
    const trustCallsBefore = trustDiffSpy.mock.calls.length;

    fireEvent.change(screen.getByTestId('flow-host-select'), { target: { value: 'sg-bgp-02' } });
    await waitFor(() => {
      expect(updateBindingSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          mode: 'static',
          hostIds: ['sg-bgp-02'],
        }),
      );
    });

    fireEvent.change(screen.getByTestId('flow-policy-select'), { target: { value: 'unattended' } });
    await waitFor(() => {
      expect(updateBindingSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          params: expect.objectContaining({ reconcile_action: 'unattended' }),
        }),
      );
    });

    expect(trustDiffSpy.mock.calls.length).toBe(trustCallsBefore);
  });

  it('toggles inline script preview on row click (zero popup inspector) and surfaces Managed sing-box banner when missing', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanMockHosts());
    const readFileSpy = vi
      .spyOn(FlowApi, 'readFlowFile')
      .mockResolvedValue('#!/usr/bin/env sh\necho inspect-host\n');
    const runSpy = vi.spyOn(FlowApi, 'runFlow').mockResolvedValue({
      needsTrust: false,
      singBoxMissing: true,
    } as RunFlowResponse);
    const downloadSingBoxSpy = vi
      .spyOn(SettingsApi, 'downloadManagedSingBox')
      .mockResolvedValue({
        installed: true,
        path: '/mock/data/workspace/bin/sing-box',
        expectedPath: '/mock/data/workspace/bin/sing-box',
        source: 'managed',
        version: '1.11.4',
      });

    render(<FlowWorkspace locale="zh-CN" onAskAgent={() => {}} />);

    const step1 = await screen.findByTestId('flow-step-row-01-inspect');
    fireEvent.click(step1);
    expect(await screen.findByTestId('flow-step-sheet-01-inspect')).toBeInTheDocument();
    expect(screen.queryByTestId('flow-step-inspector')).not.toBeInTheDocument();
    expect((await screen.findByTestId('flow-step-sheet-script-01-inspect')).textContent).toContain(
      'sh ',
    );
    expect(readFileSpy).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('flow-step-sheet-script-toggle-01-inspect'));
    await waitFor(() => {
      expect(readFileSpy).toHaveBeenCalled();
    });
    await waitFor(() => {
      expect(
        screen.getByTestId('flow-step-sheet-script-source-01-inspect').textContent,
      ).toContain('echo inspect-host');
    });

    fireEvent.click(screen.getByTestId('flow-run-btn'));
    await waitFor(() => {
      expect(runSpy).toHaveBeenCalled();
    });
    const missingBanner = await screen.findByTestId('flow-singbox-missing-banner');
    expect(missingBanner).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('flow-inline-download-singbox-btn'));
    await waitFor(() => {
      expect(downloadSingBoxSpy).toHaveBeenCalled();
      expect(screen.queryByTestId('flow-singbox-missing-banner')).not.toBeInTheDocument();
    });
  });

  it('executes directly with zero code-review modal, renders inline URI/QR, kernel failure diagnostics, and Undo AI via overflow menu', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue(makeCleanMockHosts());
    const onAskAgent = vi.fn();
    const baseDto = await FlowApi.getFlow('vps-5step-onboarding');
    const dtoWithUndo: FlowFullDTO = {
      ...baseDto,
      detail: {
        ...baseDto.detail,
        summary: {
          ...baseDto.detail.summary,
          hasUndo: true,
        },
      },
      binding: {
        slug: 'vps-5step-onboarding',
        mode: 'static',
        hostIds: ['jp-tokyo-01'],
        canaryFirst: false,
      },
    };
    vi.spyOn(FlowApi, 'getFlow').mockResolvedValue(dtoWithUndo);
    const undoSpy = vi.spyOn(FlowApi, 'undoLastAIChange').mockResolvedValue({
      ...dtoWithUndo,
      detail: {
        ...dtoWithUndo.detail,
        summary: { ...dtoWithUndo.detail.summary, hasUndo: false },
      },
    });

    const runSpy = vi.spyOn(FlowApi, 'runFlow').mockResolvedValue({
      needsTrust: false,
      result: {
        run: {
          id: 'run-flow-v4-001',
          slug: 'vps-5step-onboarding',
          flowName: '新主机五步上线',
          triggerSource: 'manual',
          status: 'failed',
          codeDigest: dtoWithUndo.detail.summary.codeDigest,
          hostIds: ['jp-tokyo-01'],
          summary: 'Step 03 failed on jp-tokyo-01',
          startedAt: '2026-12-02T10:00:01Z',
          finishedAt: '2026-12-02T10:00:05Z',
          createdAt: '2026-12-02T10:00:01Z',
        },
        hosts: {
          'jp-tokyo-01': {
            hostId: 'jp-tokyo-01',
            hostName: 'JP-Tokyo-01',
            status: 'failed',
            failedStep: '03-deploy-singbox',
            error: 'systemd unit reload failed',
            steps: [
              {
                id: 1,
                runId: 'run-flow-v4-001',
                slug: 'vps-5step-onboarding',
                hostId: 'jp-tokyo-01',
                stepId: '01-inspect',
                stepIndex: 0,
                kind: 'script',
                status: 'passed',
                summary: 'Ubuntu 24.04 · 4 vCPU · BBR',
                output: {
                  data: {
                    vlessUri: 'vless://demo-uuid@203.0.113.10:443?security=reality#JP-Tokyo-01',
                  },
                },
                durationMs: 420,
                startedAt: '2026-12-02T10:00:01Z',
                finishedAt: '2026-12-02T10:00:02Z',
              },
              {
                id: 3,
                runId: 'run-flow-v4-001',
                slug: 'vps-5step-onboarding',
                hostId: 'jp-tokyo-01',
                stepId: '03-deploy-singbox',
                stepIndex: 2,
                kind: 'script',
                status: 'failed',
                summary: 'systemd unit reload failed: port 443 busy',
                logText: 'stderr: bind 0.0.0.0:443 address already in use',
                output: {
                  diagnostics: {
                    fixNote: '检测到端口 443 被占用，建议改用未占用的高位端口并重启服务。',
                    suggestedDiff: '- listen_port: 443\n+ listen_port: 24443',
                    stderrTail: 'stderr: bind 0.0.0.0:443 address already in use',
                  },
                },
                durationMs: 850,
                startedAt: '2026-12-02T10:00:03Z',
                finishedAt: '2026-12-02T10:00:04Z',
              },
            ],
          },
        },
      },
    } as RunFlowResponse);

    render(<FlowWorkspace locale="zh-CN" onAskAgent={onAskAgent} />);
    await screen.findByTestId('flow-step-row-01-inspect');

    // Direct execution with zero TrustDiffModal gate
    fireEvent.click(screen.getByTestId('flow-run-btn'));
    await waitFor(() => {
      expect(runSpy).toHaveBeenCalledTimes(1);
    });
    expect(screen.queryByTestId('flow-trust-modal')).not.toBeInTheDocument();

    // Wait for Step 1 passed + Step 3 failed to settle
    await waitFor(() => {
      expect(screen.getByTestId('flow-step-row-01-inspect')).toHaveAttribute(
        'data-step-status',
        'passed',
      );
      expect(screen.getByTestId('flow-step-row-03-deploy-singbox')).toHaveAttribute(
        'data-step-status',
        'failed',
      );
    });

    // Step 1 prep step auto-collapses; clicking row expands inline result with URI + offline QR data URI
    const step1Row = screen.getByTestId('flow-step-row-01-inspect');
    expect(step1Row).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(step1Row);
    await screen.findByTestId('flow-step-result-01-inspect');
    fireEvent.click(screen.getByTestId('flow-step-qr-01-inspect'));
    const qrImg = (await screen.findByTestId('flow-step-qr-img-01-inspect')) as HTMLImageElement;
    expect(qrImg.src.startsWith('data:image/svg+xml')).toBe(true);

    // Failed Step 3 auto-expands kernel fixNote + collapsible suggestedDiff + Apply Fix & Continue -> onAskAgent
    await screen.findByTestId('flow-step-failure-bar-03-deploy-singbox');
    expect(screen.getByTestId('flow-rescue-note').textContent).toContain('端口 443 被占用');
    fireEvent.click(screen.getByTestId('flow-rescue-diff-toggle'));
    expect((await screen.findByTestId('flow-rescue-diff')).textContent).toContain('24443');

    fireEvent.click(screen.getByTestId('flow-rescue-apply-btn'));
    expect(onAskAgent).toHaveBeenCalledWith(
      expect.objectContaining({
        flowSlug: 'vps-5step-onboarding',
        flowRunId: 'run-flow-v4-001',
        flowStepId: '03-deploy-singbox',
        errorExcerpt: expect.stringContaining('443'),
      }),
    );

    // Undo AI Change via ⋯ overflow menu
    fireEvent.click(screen.getByTestId('flow-overflow-menu-btn'));
    fireEvent.click(await screen.findByTestId('flow-menu-undo'));
    await waitFor(() => {
      expect(undoSpy).toHaveBeenCalledWith('vps-5step-onboarding');
    });
  });

  it('wires First-Launch DataDir Dialog and Settings General DataDir & Managed sing-box Card in App', { timeout: 15000 }, async () => {
    const mockDataDirInfo: DataDirInfoDTO = {
      dataDir: 'D:/RouteHelmData',
      cacheDir: 'C:/Users/demo/AppData/Local/RouteHelm/cache',
      flowsDir: 'D:/RouteHelmData/flows',
      skillsDir: 'D:/RouteHelmData/skills',
      workspaceBinDir: 'D:/RouteHelmData/workspace/bin',
      workspaceRunsDir: 'D:/RouteHelmData/workspace/runs',
      webView2Dir: 'C:/Users/demo/AppData/Local/RouteHelm/webview2',
      bootstrapPath: 'C:/Users/demo/AppData/Roaming/RouteHelm/bootstrap.json',
      mode: 'custom',
      portable: false,
      needsConfirm: true,
      legacyDir: 'C:/Users/demo/.routehelm',
      legacyDetected: true,
    };

    const origBootstrap = ShellApi.getBootstrapState.bind(ShellApi);
    vi.spyOn(ShellApi, 'getBootstrapState').mockImplementation(async () => {
      const base = await origBootstrap();
      return {
        ...base,
        dataDir: mockDataDirInfo.dataDir,
        cacheDir: mockDataDirInfo.cacheDir,
        needsDataDirConfirm: true,
        needsConfirm: true,
        recommendedDataDir: mockDataDirInfo.dataDir,
        legacyDir: mockDataDirInfo.legacyDir,
        legacyDetected: true,
      };
    });

    const confirmSpy = vi
      .spyOn(SettingsApi, 'confirmDataDir')
      .mockResolvedValue({ ...mockDataDirInfo, needsConfirm: false });
    vi.spyOn(SettingsApi, 'getDataDirInfo').mockResolvedValue({
      ...mockDataDirInfo,
      needsConfirm: false,
    });
    const openDataDirSpy = vi.spyOn(SettingsApi, 'openDataDir').mockResolvedValue(mockDataDirInfo.dataDir);
    const migrateSpy = vi.spyOn(SettingsApi, 'migrateDataDir').mockResolvedValue({
      sourceDir: mockDataDirInfo.dataDir,
      targetDir: 'E:/NewRouteHelmData',
      bootstrapPath: mockDataDirInfo.bootstrapPath || '',
      filesCopied: 12,
      bytesCopied: 81920,
      restartNeeded: true,
    });
    const legacySpy = vi.spyOn(SettingsApi, 'importLegacyDataDir').mockResolvedValue({
      hostsImported: 3,
      credentialsImported: 4,
      credentialsLocked: 0,
      sanitizedHints: 0,
      warnings: [],
    });
    vi.spyOn(SettingsApi, 'getManagedSingBoxStatus').mockResolvedValue({
      installed: false,
      expectedPath: 'D:/RouteHelmData/workspace/bin/sing-box.exe',
      source: 'missing',
    });
    const downloadSbSpy = vi.spyOn(SettingsApi, 'downloadManagedSingBox').mockResolvedValue({
      installed: true,
      path: 'D:/RouteHelmData/workspace/bin/sing-box.exe',
      expectedPath: 'D:/RouteHelmData/workspace/bin/sing-box.exe',
      source: 'managed',
      version: '1.11.4',
    });

    vi.spyOn(HostsApi, 'list').mockResolvedValue([]);

    render(<App initialRoute="workflows" />);

    // 1. First-Launch DataDir Confirmation Dialog appears & confirms
    const firstLaunchDialog = await screen.findByTestId('first-launch-datadir-dialog');
    expect(firstLaunchDialog).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('first-launch-datadir-confirm-btn'));
    await waitFor(() => {
      expect(confirmSpy).toHaveBeenCalledWith('D:/RouteHelmData');
      expect(screen.queryByTestId('first-launch-datadir-dialog')).not.toBeInTheDocument();
    });

    // 2. Workflows route mounts clean 2-pane sidebar + Runbook workspace (zero disk-dir modal)
    await screen.findByTestId('flow-workspace');
    await screen.findByTestId('flow-sidebar');

    // 3. Settings -> General renders Storage & Managed sing-box Card with all actions
    fireEvent.click(screen.getByTestId('rail-settings'));
    fireEvent.click(await screen.findByTestId('settings-nav-general'));
    const storageCard = await screen.findByTestId('settings-storage-card');
    expect(within(storageCard).getByTestId('settings-datadir-path').textContent).toContain('D:/RouteHelmData');

    fireEvent.click(screen.getByTestId('settings-open-datadir-btn'));
    await waitFor(() => {
      expect(openDataDirSpy).toHaveBeenCalled();
    });

    fireEvent.click(screen.getByTestId('settings-migrate-toggle-btn'));
    const migrateInput = await screen.findByTestId('settings-migrate-target-input');
    fireEvent.change(migrateInput, { target: { value: 'E:/NewRouteHelmData' } });
    fireEvent.click(screen.getByTestId('settings-migrate-confirm-btn'));
    await screen.findByTestId('settings-migrate-success');
    expect(migrateSpy).toHaveBeenCalledWith('E:/NewRouteHelmData');

    fireEvent.click(await screen.findByTestId('settings-legacy-import-btn'));
    await screen.findByTestId('settings-legacy-import-success');
    expect(legacySpy).toHaveBeenCalledWith('C:/Users/demo/.routehelm');

    fireEvent.click(await screen.findByTestId('settings-singbox-download-btn'));
    await waitFor(() => {
      expect(downloadSbSpy).toHaveBeenCalled();
      expect(screen.getByTestId('settings-singbox-status-badge').textContent).toContain('1.11.4');
    });
  });

  it('normalizes canonical Go Flow statuses, extracts nested art.payload URIs per host, and keeps local_script mutating', () => {
    expect(normalizeFlowStatus('succeeded')).toBe('passed');
    expect(normalizeFlowStatus('waiting_canary')).toBe('paused');
    expect(normalizeFlowStatus('waiting_choice')).toBe('waiting_choice');
    expect(normalizeFlowStatus('degraded')).toBe('partial');
    expect(normalizeFlowStatus('needs_rescue')).toBe('failed');
    expect(normalizeFlowStatus('canceled')).toBe('canceled');

    const artifacts = [
      {
        stepId: '04-speedtest',
        hostId: 'h-other',
        kind: 'singbox_share_bundle',
        payload: { vlessUri: 'vless://other@198.51.100.2:11443#other' },
      },
      {
        stepId: '04-speedtest',
        hostId: 'h-tokyo',
        kind: 'singbox_share_bundle',
        payload: {
          qrPayload: 'vless://tokyo-uuid@198.51.100.1:11443#tokyo',
          vlessUri: 'vless://tokyo-uuid@198.51.100.1:11443#tokyo',
        },
      },
    ];
    expect(
      extractStepUri(
        {
          runId: 'r1',
          slug: 'vps-5step-onboarding',
          hostId: 'h-tokyo',
          stepId: '04-speedtest',
          stepIndex: 3,
          kind: 'app',
          status: 'succeeded',
          summary: 'ok',
          durationMs: 120,
          startedAt: '',
        },
        artifacts,
      ),
    ).toBe('vless://tokyo-uuid@198.51.100.1:11443#tokyo');

    expect(
      isStepMutating({
        id: '01-local',
        title: 'Local',
        kind: 'local_script',
        readOnly: true,
        entry: 'scripts/01-local/run.sh',
      }),
    ).toBe(true);
  });

  it('preserves HITL L1/L2 approval cards with zero banned jargon and strict ASCII mono', async () => {
    const onApprove = vi.fn().mockResolvedValue(undefined);
    const onApproveWithScope = vi.fn().mockResolvedValue(undefined);
    const onReject = vi.fn().mockResolvedValue(undefined);
    const onRetryHost = vi.fn().mockResolvedValue(undefined);

    const hitlView = render(
      <div>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-flow-l1',
            approvalKind: 'flow_run',
            approvalStatus: 'pending',
            riskTier: 'L1',
            canGrantSessionHost: true,
            flowSlug: 'agent-deploy',
            summary: '运行流程 agent-deploy',
            flowTrustDiff: {
              slug: 'agent-deploy',
              newDigest: 'sha256:abc123456789',
              declaredEffects: [],
              escalationReasons: [],
              changedFiles: [],
            },
          }}
          onApprove={onApprove}
          onApproveWithScope={onApproveWithScope}
          onReject={onReject}
          onRetryHost={onRetryHost}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-flow-l2',
            approvalKind: 'flow_run',
            approvalStatus: 'pending',
            riskTier: 'L2',
            canGrantSessionHost: false,
            flowSlug: 'imp-flow',
            summary: '运行流程 imp-flow',
            flowTrustDiff: {
              slug: 'imp-flow',
              newDigest: 'sha256:def987654321',
              declaredEffects: ['node.upsert'],
              escalationReasons: ['import_unreviewed', 'rm_var_poisoning'],
              changedFiles: [],
            },
          }}
          onApprove={onApprove}
          onApproveWithScope={onApproveWithScope}
          onReject={onReject}
          onRetryHost={onRetryHost}
        />
      </div>,
    );

    const grantBtn = screen.getByTestId('agent-hitl-grant-session-btn-hitl-flow-l1');
    expect(grantBtn.textContent).toContain('批准并本会话自动执行此流程');
    fireEvent.click(grantBtn);
    await waitFor(() => {
      expect(onApproveWithScope).toHaveBeenCalledWith('hitl-flow-l1', undefined, true);
    });

    const escBadges = screen.getByTestId('agent-hitl-flow-escalation-hitl-flow-l2');
    expect(escBadges.textContent).toContain('外部导入包待首次人工审阅');
    expect(escBadges.textContent).toContain('清理目录变量赋值存在风险');
    expect(screen.queryByTestId('agent-hitl-grant-session-btn-hitl-flow-l2')).not.toBeInTheDocument();

    for (const pat of BANNED_ZH_COPY_PATTERNS) {
      expect(hitlView.container.textContent ?? '').not.toMatch(pat);
    }
    assertNoCjkInMonoElements(hitlView.container);
  });
});
