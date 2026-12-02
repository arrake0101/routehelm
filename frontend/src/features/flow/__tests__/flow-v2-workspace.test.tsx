import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import {
  FlowApi,
  HostsApi,
  SettingsApi,
  ShellApi,
  type DataDirInfoDTO,
  type FlowFullDTO,
  type ManagedSingBoxInfo,
  type RunFlowResponse,
  type TrustDiffReport,
} from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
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
  }
}

describe('Wave 29 Flow v2 Minimalist Workspace & DataDir Lifecycle', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('renders minimalist 3-region Flow v2 layout with 0 Save/Dirty/Eject ceremony, 0 banned zh-CN words, and 0 CJK in en-US/mono', async () => {
    const zhView = render(
      <FlowWorkspace locale="zh-CN" onAskAgent={() => {}} />,
    );

    await screen.findByTestId('flow-workspace');
    await screen.findByTestId('flow-step-row-01-inspect');
    await screen.findByTestId('flow-step-row-05-install-probe');

    expect(screen.getByTestId('flow-topbar')).toBeInTheDocument();
    expect(screen.getByTestId('flow-sidebar')).toBeInTheDocument();
    expect(screen.getByTestId('flow-hosts-bar')).toBeInTheDocument();
    expect(screen.getByTestId('flow-trust-pill')).toBeInTheDocument();
    expect(screen.getByTestId('flow-steps-list')).toBeInTheDocument();

    // Right inspector MUST be collapsed by default (on-demand only)
    expect(screen.queryByTestId('flow-step-inspector')).not.toBeInTheDocument();
    // Legacy canvas/outline/launch/save/eject artifacts MUST NOT exist
    expect(screen.queryByTestId('runbook-outline')).not.toBeInTheDocument();
    expect(screen.queryByTestId('wf-topology-btn')).not.toBeInTheDocument();
    expect(screen.queryByTestId('workflow-launch-modal')).not.toBeInTheDocument();
    expect(zhView.container.textContent ?? '').not.toMatch(/Eject|转自定义脚本|未保存/);

    // Wave 9 commercial zh-CN copy hygiene + ASCII-only mono guard
    const zhText = zhView.container.textContent ?? '';
    for (const pat of BANNED_ZH_COPY_PATTERNS) {
      expect(zhText, `Banned Wave 9 term ${pat} leaked into zh-CN FlowWorkspace`).not.toMatch(pat);
    }
    assertNoCjkInMonoElements(zhView.container);
    zhView.unmount();

    // en-US view MUST NOT leak CJK in built-in labels/chrome
    const enView = render(
      <FlowWorkspace locale="en-US" onAskAgent={() => {}} />,
    );
    await screen.findByTestId('flow-step-row-01-inspect');
    expect(hasCjk(screen.getByTestId('flow-topbar').textContent ?? '')).toBe(false);
    expect(hasCjk(screen.getByTestId('flow-steps-list').textContent ?? '')).toBe(false);
    assertNoCjkInMonoElements(enView.container);
  });

  it('supports inline Static & Dynamic Host Picker Popover, shows First-Host Acceptance on >=2 hosts, and never invalidates trust', async () => {
    const updateBindingSpy = vi.spyOn(FlowApi, 'updateBinding');
    const trustDiffSpy = vi.spyOn(FlowApi, 'getTrustDiff');

    render(<FlowWorkspace locale="zh-CN" onAskAgent={() => {}} />);
    await screen.findByTestId('flow-step-row-01-inspect');
    const trustCallsBefore = trustDiffSpy.mock.calls.length;

    // Open inline Host Picker Popover -> select 2 hosts (static mode)
    fireEvent.click(screen.getByTestId('flow-hosts-picker-btn'));
    await screen.findByTestId('flow-host-popover');

    fireEvent.click(screen.getByTestId('flow-hp-host-jp-tokyo-01'));
    fireEvent.click(screen.getByTestId('flow-hp-host-sg-bgp-02'));

    await waitFor(() => {
      expect(updateBindingSpy).toHaveBeenCalled();
    });
    const firstAcceptBar = await screen.findByTestId('flow-first-host-accept-bar');
    expect(firstAcceptBar.textContent).toContain('首发单机验收');
    expect(firstAcceptBar.textContent).not.toContain('金丝雀');

    // Switch to Dynamic tag match tab -> bind all hosts dynamically
    fireEvent.click(screen.getByTestId('flow-hp-tab-dynamic'));
    fireEvent.click(await screen.findByTestId('flow-hp-dyn-all'));
    await waitFor(() => {
      const lastCall = updateBindingSpy.mock.calls[updateBindingSpy.mock.calls.length - 1]?.[0];
      expect(lastCall?.mode).toBe('dynamic');
    });

    // Trust diff MUST NOT have been re-triggered by host binding changes
    expect(trustDiffSpy.mock.calls.length).toBe(trustCallsBefore);
  });

  it('opens centered Step Inspector Dialog coexisting with AgentDrawer, saves edited script file to disk, and surfaces Managed sing-box download', async () => {
    const onCloseAgentDrawer = vi.fn();
    const writeFileSpy = vi.spyOn(FlowApi, 'writeFlowFile');
    const openDirSpy = vi.spyOn(FlowApi, 'openFlowDir');
    const singBoxStatus: ManagedSingBoxInfo = {
      installed: false,
      expectedPath: '/mock/data/workspace/bin/sing-box',
      source: 'missing',
    };
    vi.spyOn(SettingsApi, 'getManagedSingBoxStatus').mockResolvedValue(singBoxStatus);
    const downloadSingBoxSpy = vi
      .spyOn(SettingsApi, 'downloadManagedSingBox')
      .mockResolvedValue({
        installed: true,
        path: '/mock/data/workspace/bin/sing-box',
        expectedPath: '/mock/data/workspace/bin/sing-box',
        source: 'managed',
        version: '1.11.4',
      });

    function StatefulHostWrapper() {
      const [drawerOpen, setDrawerOpen] = useState(true);
      return (
        <FlowWorkspace
          locale="zh-CN"
          agentDrawerOpen={drawerOpen}
          onCloseAgentDrawer={() => {
            onCloseAgentDrawer();
            setDrawerOpen(false);
          }}
          onAskAgent={() => {}}
        />
      );
    }

    render(<StatefulHostWrapper />);

    // Click step 3 (script step) -> opens centered 740px Dialog without closing AgentDrawer
    const step3 = await screen.findByTestId('flow-step-row-03-deploy-singbox');
    fireEvent.click(step3);
    const inspector3 = await screen.findByTestId('flow-step-inspector');
    expect(inspector3).toHaveAttribute('aria-modal', 'true');
    expect(onCloseAgentDrawer).not.toHaveBeenCalled();

    // Switch to Script Files tab -> edit & save directly to disk, open external editor
    fireEvent.click(screen.getByTestId('flow-inspector-tab-files'));
    const editor = (await screen.findByTestId('flow-inspector-file-textarea')) as HTMLTextAreaElement;
    fireEvent.change(editor, { target: { value: '#!/usr/bin/env sh\necho updated-singbox\n' } });
    fireEvent.click(screen.getByTestId('flow-inspector-save-file-btn'));
    await waitFor(() => {
      expect(writeFileSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          content: '#!/usr/bin/env sh\necho updated-singbox\n',
        }),
      );
    });

    fireEvent.click(screen.getByTestId('flow-inspector-open-external-btn'));
    await waitFor(() => {
      expect(openDirSpy).toHaveBeenCalled();
    });

    // Close Step 3 Dialog cleanly before opening Step 4
    fireEvent.click(screen.getByTestId('flow-inspector-close-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('flow-step-inspector')).not.toBeInTheDocument();
    });

    // Click step 4 (local app step: speedtest) -> shows Managed sing-box card + 1-click download
    fireEvent.click(screen.getByTestId('flow-step-row-04-speedtest'));
    await screen.findByTestId('flow-step-inspector');
    fireEvent.click(screen.getByTestId('flow-inspector-tab-params'));
    await screen.findByTestId('flow-inspector-singbox-card');
    fireEvent.click(await screen.findByTestId('flow-inspector-singbox-download-btn'));
    await waitFor(() => {
      expect(downloadSingBoxSpy).toHaveBeenCalled();
      expect(screen.getByTestId('flow-inspector-singbox-ready')).toBeInTheDocument();
    });

    // Local app step has no editable script file (and zero Eject button!)
    fireEvent.click(screen.getByTestId('flow-inspector-tab-files'));
    await screen.findByTestId('flow-inspector-no-script-files');

    // Escape closes the centered Step Inspector Dialog cleanly
    fireEvent.keyDown(screen.getByTestId('flow-step-inspector'), {
      key: 'Escape',
      code: 'Escape',
    });
    await waitFor(() => {
      expect(screen.queryByTestId('flow-step-inspector')).not.toBeInTheDocument();
    });
  });

  it('handles One-Time Trust Diff Modal, in-place pass URI/QR, in-place failure recovery (4 actions + AI rescue), and Undo AI Change', async () => {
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
      trust: null,
      trustDiff: {
        slug: 'vps-5step-onboarding',
        newDigest: 'sha256:newdigest123',
        firstTrust: true,
        trusted: false,
        readOnly: false,
        declaredEffects: ['node.upsert', 'host.set_tags'],
        changedFiles: [
          {
            path: 'scripts/03-deploy-singbox/run.sh',
            status: 'added',
            lines: [
              { kind: 'add', newLine: 1, text: '#!/usr/bin/env sh' },
              { kind: 'add', newLine: 2, text: 'echo deploy sing-box' },
            ],
          },
        ],
        summary: 'First trust review',
      },
    };
    vi.spyOn(FlowApi, 'getFlow').mockResolvedValue(dtoWithUndo);

    const trustDiffReport: TrustDiffReport = dtoWithUndo.trustDiff;
    vi.spyOn(FlowApi, 'getTrustDiff').mockResolvedValue(trustDiffReport);
    const undoSpy = vi.spyOn(FlowApi, 'undoLastAIChange').mockResolvedValue({
      ...baseDto,
      detail: {
        ...baseDto.detail,
        summary: { ...baseDto.detail.summary, hasUndo: false },
      },
    });

    const runSpy = vi.spyOn(FlowApi, 'runFlow').mockResolvedValue({
      needsTrust: false,
      result: {
        run: {
          id: 'run-flow-v2-001',
          slug: 'vps-5step-onboarding',
          flowName: '新主机五步上线',
          triggerSource: 'manual',
          status: 'failed',
          codeDigest: 'sha256:newdigest123',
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
                runId: 'run-flow-v2-001',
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
                runId: 'run-flow-v2-001',
                slug: 'vps-5step-onboarding',
                hostId: 'jp-tokyo-01',
                stepId: '03-deploy-singbox',
                stepIndex: 2,
                kind: 'script',
                status: 'failed',
                summary: 'systemd unit reload failed: port 443 busy',
                logText: 'stderr: bind 0.0.0.0:443 address already in use',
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

    // Undo AI Change bar appears when hasUndo=true
    await screen.findByTestId('flow-undo-ai-bar');

    // Click Review & Run -> opens TrustDiffModal with declared effects + unified diff
    fireEvent.click(screen.getByTestId('flow-run-btn'));
    const trustModal = await screen.findByTestId('flow-trust-modal');
    expect(within(trustModal).getByTestId('flow-trust-effects-list').textContent).toBeTruthy();
    expect(within(trustModal).getByTestId('flow-trust-diff-files').textContent).toContain(
      'scripts/03-deploy-singbox/run.sh',
    );

    // Approve & Run -> atomically passes trustCodeDigest to runFlow -> renders in-place pass + failure recovery
    fireEvent.click(within(trustModal).getByTestId('flow-trust-approve-run-btn'));
    await waitFor(() => {
      expect(runSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          slug: 'vps-5step-onboarding',
          trustCodeDigest: 'sha256:newdigest123',
        }),
      );
    });

    // In-place step 1 result + offline QR data URI (0 dangerouslySetInnerHTML)
    await screen.findByTestId('flow-step-result-01-inspect');
    fireEvent.click(screen.getByTestId('flow-step-qr-01-inspect'));
    const qrImg = (await screen.findByTestId('flow-step-qr-img-01-inspect')) as HTMLImageElement;
    expect(qrImg.src.startsWith('data:image/svg+xml')).toBe(true);

    // In-place step 3 failure recovery bar with 4 buttons -> AI rescue passes full flowSlug/flowRunId/flowStepId
    await screen.findByTestId('flow-step-failure-bar-03-deploy-singbox');
    expect(screen.getByTestId('flow-fail-retry-03-deploy-singbox')).toBeInTheDocument();
    expect(screen.getByTestId('flow-fail-skip-03-deploy-singbox')).toBeInTheDocument();
    expect(screen.getByTestId('flow-fail-script-03-deploy-singbox')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('flow-fail-rescue-03-deploy-singbox'));
    expect(onAskAgent).toHaveBeenCalledWith(
      expect.objectContaining({
        flowSlug: 'vps-5step-onboarding',
        flowRunId: 'run-flow-v2-001',
        flowStepId: '03-deploy-singbox',
        errorExcerpt: expect.stringContaining('443'),
      }),
    );

    // Click Undo AI Change
    fireEvent.click(screen.getByTestId('flow-undo-ai-btn'));
    await waitFor(() => {
      expect(undoSpy).toHaveBeenCalledWith('vps-5step-onboarding');
    });
  });

  it('wires First-Launch DataDir Dialog, Titlebar clickable Flow Dir badge, and Settings General DataDir & Managed sing-box Card in App', { timeout: 15000 }, async () => {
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

    // 2. Titlebar displays clickable Flow Dir pill on Flows route -> opens DiskDirInspectorModal
    const dirPill = await screen.findByTestId('titlebar-flow-dir-pill');
    fireEvent.click(dirPill);
    await screen.findByTestId('flow-dir-modal');
    fireEvent.keyDown(screen.getByTestId('flow-dir-modal'), { key: 'Escape', code: 'Escape' });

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
});
