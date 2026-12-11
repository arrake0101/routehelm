import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { AgentDrawer } from '@/features/agent/AgentDrawer';
import { AgentMessageList } from '@/features/agent/AgentMessageList';
import {
  COLLAPSED_DATE_GROUPS_STORAGE_KEY,
  formatLocalDateKey,
} from '@/features/agent/agentSessionStore';
import { AgentWorkspacePanel } from '@/features/agent/AgentWorkspacePanel';
import {
  isRepairDiffCardPart,
  parseRunbookChoiceReply,
  RunbookSheetCard,
} from '@/features/agent/RunbookSheetCard';
import { HostFlowsLogsTab } from '@/features/host/HostFlowsLogsTab';
import { ProxyWorkbench } from '@/features/proxy/ProxyWorkbench';
import { SettingsWorkspace } from '@/features/settings/SettingsWorkspace';
import type { UIMessage, UIMessagePart } from '@/lib/agent-types';
import {
  AgentApi,
  FlowApi,
  HostsApi,
  LogsApi,
  SettingsApi,
  ShellApi,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { standaloneProxyApi } from '@/lib/proxy-standalone';
import { defaultSettings } from '@/lib/settings-schema';

function assertStrictAsciiMono(container: HTMLElement): void {
  const nodes = container.querySelectorAll('.mono, code, pre, kbd');
  for (const el of nodes) {
    const text = el.textContent ?? '';
    expect(hasCjk(text)).toBe(false);
    expect(/[^\x00-\x7f]/.test(text)).toBe(false);
  }
}

function expectBeforeInDom(first: Element, second: Element): void {
  const rel = first.compareDocumentPosition(second);
  expect((rel & Node.DOCUMENT_POSITION_FOLLOWING) !== 0).toBe(true);
}

describe('Conversational Ops Panel, Pre-send Airlock & Inline Runbook Sheet', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    window.localStorage.removeItem(COLLAPSED_DATE_GROUPS_STORAGE_KEY);
  });

  it('preserves host-workbench default and FlowWorkspace while adding standalone AgentWorkspacePanel with sidebar', { timeout: 20000 }, async () => {
    const { container } = render(<App />);

    // 1. Default route still mounts HostWorkbench untouched
    const hostWorkbench = await screen.findByTestId('host-workbench');
    expect(hostWorkbench).toBeInTheDocument();
    expect(screen.getByTestId('rail-hosts')).toHaveAttribute('aria-current', 'page');

    // 2. Clicking rail-workflows still opens full FlowWorkspace untouched
    fireEvent.click(screen.getByTestId('rail-workflows'));
    const flowWorkspace = await screen.findByTestId('flow-workspace');
    expect(flowWorkspace).toBeInTheDocument();
    expect(screen.getByTestId('rail-workflows')).toHaveAttribute('aria-current', 'page');

    // 3. Clicking rail-agent-workspace opens standalone AgentWorkspacePanel
    fireEvent.click(screen.getByTestId('rail-agent-workspace'));
    const workspacePanel = await screen.findByTestId('agent-workspace-panel');
    expect(workspacePanel).toBeInTheDocument();
    expect(screen.getByTestId('rail-agent-workspace')).toHaveAttribute('aria-current', 'page');

    // Left Asset Inventory Sidebar shows managed hosts + count footer
    const sidebar = within(workspacePanel).getByTestId('agent-workspace-sidebar');
    expect(sidebar).toBeInTheDocument();
    const hostList = within(sidebar).getByTestId('agent-workspace-host-list');
    await waitFor(() => {
      expect(hostList.querySelectorAll('button').length).toBeGreaterThan(0);
    });
    expect(within(sidebar).getByTestId('agent-workspace-host-count').textContent?.trim()).toMatch(/^\d+$/);

    // Full-stage conversational canvas mounted in workspace mode without drawer close X
    const stageDrawer = within(workspacePanel).getByTestId('agent-drawer');
    expect(stageDrawer.className).toContain('is-primary-stage');
    expect(within(workspacePanel).queryByTestId('agent-close-btn')).not.toBeInTheDocument();
    expect(within(workspacePanel).getByTestId('agent-composer')).toBeInTheDocument();

    // Clicking a sidebar host attaches @host context pill cleanly
    const firstSidebarHostBtn = hostList.querySelector('button') as HTMLButtonElement;
    const hostTestId = firstSidebarHostBtn.getAttribute('data-testid') || '';
    const hostId = hostTestId.replace(/^agent-workspace-host-/, '');
    fireEvent.click(firstSidebarHostBtn);
    await screen.findByTestId(`agent-context-capsule-host:${hostId}`);

    // Strict 7-bit ASCII check across all .mono, code, pre, kbd elements in AgentWorkspacePanel
    assertStrictAsciiMono(workspacePanel);

    // 4. Returning to Hosts & opening Ctrl+J drawer + expanding to workspace still works cleanly
    fireEvent.click(screen.getByTestId('rail-hosts'));
    await screen.findByTestId('host-workbench');
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    const sideDrawer = await screen.findByTestId('agent-drawer');
    expect(sideDrawer.className).not.toContain('is-primary-stage');
    const expandBtn = await screen.findByTestId('agent-expand-workspace-btn');
    fireEvent.click(expandBtn);
    await screen.findByTestId('agent-workspace-panel');

    assertStrictAsciiMono(container);
  });

  it('previews named credentials without blocking and intercepts unlabeled high-entropy token near public IPv4 for seal vs plain send', { timeout: 15000 }, async () => {
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage');

    const { container } = render(
      <AgentDrawer
        open={true}
        mode="workspace"
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const textarea = await screen.findByTestId('agent-composer-textarea');
    const namedSecret = 'Hk9#mP2$vL8q';

    // 1. Named credential shows non-blocking Airlock lock bar with pure ASCII hint and masks on send
    fireEvent.change(textarea, {
      target: {
        value: `请帮我录入这台香港主机：IP: 103.214.16.9 端口: 22 root 密码: ${namedSecret}`,
      },
    });

    const lockBar = await screen.findByTestId('agent-composer-airlock-bar');
    expect(lockBar).toBeInTheDocument();
    expect(lockBar.textContent).toContain('Hk****8q');
    expect(lockBar.textContent).not.toContain(namedSecret);
    expect(screen.queryByTestId('agent-composer-airlock-suspicious')).not.toBeInTheDocument();
    assertStrictAsciiMono(container);

    // Enter / Send is non-blocking for named credentials
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(1);
    });

    // Wait for run to settle and verify user message masked as •••••••• with ZERO plaintext leak
    await waitFor(() => {
      expect(screen.getAllByTestId('agent-user-masked-secret').length).toBeGreaterThan(0);
    });
    const allUserBubblesAfterNamed = container.querySelectorAll('[data-testid^="agent-msg-user-"]');
    expect(allUserBubblesAfterNamed.length).toBeGreaterThan(0);
    for (const node of allUserBubblesAfterNamed) {
      expect(node.textContent).not.toContain(namedSecret);
    }
    // Wait until standalone mock stream finishes so composer returns to idle
    await screen.findByTestId('agent-composer-send-btn');
    assertStrictAsciiMono(container);

    // 2. Unlabeled high-entropy token adjacent to public IPv4 -> intercepts on Send
    const suspiciousToken = 'Tw9$kL4#mN7p';
    const suspiciousPrompt = `45.207.153.189 ${suspiciousToken}`;

    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: suspiciousPrompt },
    });
    expect(screen.queryByTestId('agent-composer-airlock-bar')).not.toBeInTheDocument();

    const callsBeforeIntercept = sendSpy.mock.calls.length;
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));

    const interceptBar = await screen.findByTestId('agent-composer-airlock-suspicious');
    expect(interceptBar).toBeInTheDocument();
    expect(sendSpy).toHaveBeenCalledTimes(callsBeforeIntercept);
    assertStrictAsciiMono(container);

    // 2a. Seal as Password & Send -> passes sealSuspicious: true and masks as •••••••• (zero plaintext)
    fireEvent.click(screen.getByTestId('agent-airlock-seal-send-btn'));
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(callsBeforeIntercept + 1);
    });
    const sealCallInput = sendSpy.mock.calls[callsBeforeIntercept][0];
    expect(sealCallInput.sealSuspicious).toBe(true);

    await screen.findByTestId('agent-composer-send-btn');
    await waitFor(() => {
      const sealedBubbles = Array.from(
        container.querySelectorAll('[data-testid^="agent-msg-user-"]'),
      ).filter((el) => el.textContent?.includes('45.207.153.189'));
      expect(sealedBubbles.length).toBeGreaterThan(0);
      for (const b of sealedBubbles) {
        expect(b.textContent).toContain('••••••••');
        expect(b.textContent).not.toContain(suspiciousToken);
      }
    });
    assertStrictAsciiMono(container);

    // 2b. Send as Plain Text -> passes sealSuspicious: false and preserves original text
    const plainToken = 'Px8!qR5@wZ3m';
    const plainPrompt = `45.207.153.189 ${plainToken}`;
    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: plainPrompt },
    });
    const callsBeforePlain = sendSpy.mock.calls.length;
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await screen.findByTestId('agent-composer-airlock-suspicious');
    fireEvent.click(screen.getByTestId('agent-airlock-plain-send-btn'));

    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(callsBeforePlain + 1);
    });
    const plainCallInput = sendSpy.mock.calls[callsBeforePlain][0];
    expect(plainCallInput.sealSuspicious).toBe(false);

    await screen.findByTestId('agent-composer-send-btn');
    await waitFor(() => {
      const plainBubble = Array.from(
        container.querySelectorAll('[data-testid^="agent-msg-user-"]'),
      ).find((el) => el.textContent?.includes(plainToken));
      expect(plainBubble).toBeDefined();
    });
    assertStrictAsciiMono(container);
  });

  it('renders chronological interleaved assistant segments (prose 1 -> HostCreatedInlinePill -> RunbookSheetCard -> prose 2) in exact DOM order', async () => {
    const onJumpToHost = vi.fn();
    const now = new Date().toISOString();

    const interleavedMessages: UIMessage[] = [
      {
        id: 'msg-u-interleaved',
        sessionId: 'sess-ops-order',
        seq: 1,
        role: 'user',
        plainText: '请录入香港主机 103.214.16.9 root 密码: •••••••• 并跑标准化上线流程',
        parts: [
          {
            type: 'text',
            text: '请录入香港主机 103.214.16.9 root 密码: •••••••• 并跑标准化上线流程',
            airlockHits: [
              {
                kind: 'ssh_password',
                confidence: 'high',
                hint: 'Hk****8q',
                length: 12,
                placeholder: '{{SSH_PASSWORD_1}}',
              },
            ],
          },
        ],
        createdAt: now,
      },
      {
        id: 'msg-a-interleaved',
        sessionId: 'sess-ops-order',
        seq: 2,
        role: 'assistant',
        plainText: '已提取机器信息并完成录入，密码已本地封存。已完成复核，建议作为主力节点使用。',
        parts: [
          {
            type: 'text',
            text: '已提取机器信息并完成录入，密码已本地封存。现在开始跑标准化上线与测速流程：',
          },
          {
            type: 'tool-call',
            toolCallId: 'tc-create-hk',
            toolName: 'vps_create_host',
            status: 'ok',
            args: { name: 'hk-prod-01', host: '103.214.16.9', port: 22 },
          },
          {
            type: 'tool-result',
            toolCallId: 'tc-create-hk',
            toolName: 'vps_create_host',
            status: 'ok',
            result: {
              status: 'created',
              hostId: 'hk-prod-01',
              name: 'hk-prod-01',
              host: '103.214.16.9',
              port: 22,
              credRef: 'vault://ssh/hk-prod-01',
            },
          },
          {
            type: 'tool-call',
            toolCallId: 'tc-runbook-hk',
            toolName: 'flow_run',
            status: 'ok',
            args: { slug: 'vps-onboarding', hostIdsOverride: ['hk-prod-01'] },
          },
          {
            type: 'tool-result',
            toolCallId: 'tc-runbook-hk',
            toolName: 'flow_run',
            status: 'ok',
            result: {
              run: {
                id: 'flr-hk-order-1',
                slug: 'vps-onboarding',
                flowName: '新机标准化上线',
                triggerSource: 'manual',
                status: 'passed',
                codeDigest: 'sha256-order',
                hostIds: ['hk-prod-01'],
                summary: '4 steps passed',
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
                      runId: 'flr-hk-order-1',
                      slug: 'vps-onboarding',
                      hostId: 'hk-prod-01',
                      stepId: '01-inspect',
                      stepIndex: 0,
                      kind: 'ssh',
                      status: 'passed',
                      summary: 'Debian 12 · x86_64 · BBR',
                      durationMs: 210,
                      startedAt: now,
                      finishedAt: now,
                    },
                    {
                      runId: 'flr-hk-order-1',
                      slug: 'vps-onboarding',
                      hostId: 'hk-prod-01',
                      stepId: '02-ip-quality',
                      stepIndex: 1,
                      kind: 'ssh',
                      status: 'passed',
                      summary: '原生 ISP · 风险 8/100',
                      durationMs: 760,
                      startedAt: now,
                      finishedAt: now,
                    },
                    {
                      runId: 'flr-hk-order-1',
                      slug: 'vps-onboarding',
                      hostId: 'hk-prod-01',
                      stepId: '03-reconcile-singbox',
                      stepIndex: 2,
                      kind: 'app',
                      status: 'passed',
                      summary: '已复用现有 sing-box 1.14.2',
                      durationMs: 320,
                      startedAt: now,
                      finishedAt: now,
                    },
                    {
                      runId: 'flr-hk-order-1',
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
                            ttfbMs: 19,
                            singleMbps: 320,
                            multiMbps: 486,
                            recommended: true,
                          },
                        ],
                      },
                      durationMs: 1800,
                      startedAt: now,
                      finishedAt: now,
                    },
                  ],
                },
              },
            },
          },
          {
            type: 'text',
            text: '已完成复核：原生低风险 IP 配合 486 Mbps 吞吐，建议作为主力节点使用。',
          },
        ],
        createdAt: now,
      },
    ];

    const { container } = render(
      <AgentMessageList
        sessionId="sess-ops-order"
        mode="workspace"
        messages={interleavedMessages}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onFork={vi.fn()}
        onJumpToHost={onJumpToHost}
        onApproveHitl={vi.fn(async () => {})}
        onRejectHitl={vi.fn(async () => {})}
        onRetryHost={vi.fn(async () => {})}
      />,
    );

    const prose1 = screen.getByText(/已提取机器信息并完成录入，密码已本地封存。现在开始跑标准化上线与测速流程/);
    const hostPill = await screen.findByTestId('agent-host-created-pill-hk-prod-01');
    const runbookSheet = await screen.findByTestId('agent-runbook-sheet-tc-runbook-hk');
    const prose2 = screen.getByText(/已完成复核：原生低风险 IP 配合 486 Mbps 吞吐/);

    // Verify exact chronological DOM order
    expectBeforeInDom(prose1, hostPill);
    expectBeforeInDom(hostPill, runbookSheet);
    expectBeforeInDom(runbookSheet, prose2);

    // Host pill jump button works and user Airlock badge renders cleanly
    fireEvent.click(screen.getByTestId('agent-host-created-jump-hk-prod-01'));
    expect(onJumpToHost).toHaveBeenCalledWith('hk-prod-01');
    expect(screen.getByTestId('agent-msg-user-airlock-msg-u-interleaved')).toBeInTheDocument();
    expect(screen.getByTestId('agent-user-masked-secret').className).not.toContain('mono');

    assertStrictAsciiMono(container);
  });

  it('resolves RunbookSheetCard waiting_choice via FlowApi.resolveFlowChoice(reuse) and updates to completed Step 4 speedtest bars', async () => {
    const now = new Date().toISOString();
    const resolveSpy = vi.spyOn(FlowApi, 'resolveFlowChoice');

    const callPart: UIMessagePart = {
      type: 'tool-call',
      toolCallId: 'tc-flow-wait-1',
      toolName: 'flow_run',
      status: 'ok',
      args: { slug: 'vps-onboarding', hostIdsOverride: ['hk-prod-01'] },
    };

    const resultPart: UIMessagePart = {
      type: 'tool-result',
      toolCallId: 'tc-flow-wait-1',
      toolName: 'flow_run',
      status: 'ok',
      result: {
        run: {
          id: 'flr-hk-wait-1',
          slug: 'vps-onboarding',
          flowName: 'VPS Onboarding',
          triggerSource: 'manual',
          status: 'waiting_choice',
          codeDigest: 'sha256-wait',
          hostIds: ['hk-prod-01'],
          summary: 'Waiting for sing-box choice',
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
                runId: 'flr-hk-wait-1',
                slug: 'vps-onboarding',
                hostId: 'hk-prod-01',
                stepId: '01-inspect',
                stepIndex: 0,
                kind: 'ssh',
                status: 'passed',
                summary: 'Debian 12 · x86_64 · BBR',
                output: {
                  os: 'Debian GNU/Linux 12',
                  arch: 'x86_64',
                  serviceManager: 'systemd',
                  script: 'uname -m && cat /etc/os-release',
                  log: 'x86_64 | Debian 12 | bbr',
                },
                durationMs: 220,
                startedAt: now,
                finishedAt: now,
              },
              {
                runId: 'flr-hk-wait-1',
                slug: 'vps-onboarding',
                hostId: 'hk-prod-01',
                stepId: '02-ip-quality',
                stepIndex: 1,
                kind: 'ssh',
                status: 'passed',
                summary: '原生 ISP · 风险 8/100',
                durationMs: 740,
                startedAt: now,
                finishedAt: now,
              },
              {
                runId: 'flr-hk-wait-1',
                slug: 'vps-onboarding',
                hostId: 'hk-prod-01',
                stepId: '03-reconcile-singbox',
                stepIndex: 2,
                kind: 'app',
                status: 'waiting_choice',
                summary: '检测到运行中的 sing-box 1.14.2，请选择处理方式',
                output: {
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
                  script: 'sing-box version && jq -c ".inbounds[]" /etc/sing-box/config.json',
                  log: 'sing-box 1.14.2 active -> vless :20443, hysteria2 :28443',
                },
                durationMs: 310,
                startedAt: now,
              },
            ],
          },
        },
      },
    };

    const { container } = render(
      <RunbookSheetCard
        callPart={callPart}
        resultPart={resultPart}
        sessionId="sess-runbook-1"
        messageId="msg-runbook-1"
        locale="zh-CN"
      />,
    );

    const sheet = screen.getByTestId('agent-runbook-sheet-tc-flow-wait-1');
    expect(sheet).toHaveAttribute('data-runbook-status', 'waiting_choice');
    expect(screen.getByTestId('agent-runbook-step-03-reconcile-singbox')).toHaveAttribute(
      'data-step-status',
      'waiting_choice',
    );
    expect(screen.getByTestId('agent-runbook-choice-box')).toBeInTheDocument();
    expect(screen.getByText('VLESS + Reality (:20443)')).toBeInTheDocument();
    expect(screen.getByText('Hysteria2 (:28443)')).toBeInTheDocument();

    // Check script & terminal tabs maintain strict ASCII .mono
    fireEvent.click(screen.getByTestId('agent-runbook-tab-script-03-reconcile-singbox'));
    expect(screen.getByTestId('agent-runbook-script-03-reconcile-singbox').textContent).toContain(
      'sing-box version',
    );
    assertStrictAsciiMono(container);

    fireEvent.click(screen.getByTestId('agent-runbook-tab-terminal-03-reconcile-singbox'));
    expect(screen.getByTestId('agent-runbook-terminal-03-reconcile-singbox').textContent).toContain(
      'sing-box 1.14.2',
    );
    assertStrictAsciiMono(container);

    // Switch back to Result tab and click "直接测速现有协议" (reuse)
    fireEvent.click(screen.getByTestId('agent-runbook-tab-result-03-reconcile-singbox'));
    const reuseBtn = await screen.findByTestId('runbook-choice-reuse-btn');
    await act(async () => {
      fireEvent.click(reuseBtn);
    });

    await waitFor(() => {
      expect(resolveSpy).toHaveBeenCalledTimes(1);
    });
    expect(resolveSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        slug: 'vps-onboarding',
        runId: 'flr-hk-wait-1',
        hostId: 'hk-prod-01',
        choice: 'reuse',
        sessionId: 'sess-runbook-1',
        messageId: 'msg-runbook-1',
        toolCallId: 'tc-flow-wait-1',
      }),
    );

    // Sheet transitions to passed and Step 4 auto-expands with speedtest bars
    const speedBars = await screen.findByTestId('agent-runbook-speedtest-bars');
    expect(speedBars).toBeInTheDocument();
    expect(speedBars.textContent).toContain('VLESS + Reality');
    expect(speedBars.textContent).toContain('612 Mbps');
    expect(speedBars.textContent).toContain('39 ms');
    expect(screen.getByTestId('agent-runbook-sheet-tc-flow-wait-1')).toHaveAttribute(
      'data-runbook-status',
      'passed',
    );
    expect(screen.getByTestId('agent-runbook-step-04-speedtest')).toHaveAttribute(
      'data-step-status',
      'passed',
    );

    assertStrictAsciiMono(container);
  });

  it('Phase 3 Agent parity: clean workspace header, collapsible RepairDiffCard, post-speedtest CTA, and natural-language waiting_choice resolution', async () => {
    const now = new Date().toISOString();
    const onJumpToHost = vi.fn();

    // 1. Clean workspace mode header hides agent-active-workflow-pill while drawer mode preserves it
    const activeFlow = { slug: 'vps-onboarding', name: '新主机四步上线' };
    const wsView = render(
      <AgentDrawer
        open={true}
        mode="workspace"
        activeFlow={activeFlow}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    expect(screen.queryByTestId('agent-active-workflow-pill')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-new-chat-btn')).toBeInTheDocument();
    expect(screen.getByTestId('agent-history-toggle-btn')).toBeInTheDocument();
    assertStrictAsciiMono(wsView.container);
    wsView.unmount();

    const drawerView = render(
      <AgentDrawer
        open={true}
        mode="drawer"
        activeFlow={activeFlow}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    expect(screen.getByTestId('agent-active-workflow-pill')).toBeInTheDocument();
    assertStrictAsciiMono(drawerView.container);
    drawerView.unmount();

    // 2. Inline collapsible RepairDiffCard + Post-Speedtest 1-Click CTA + progressive auto-collapse
    const repairAndCtaMessages: UIMessage[] = [
      {
        id: 'msg-a-p3-repair',
        sessionId: 'sess-p3-repair',
        seq: 1,
        role: 'assistant',
        plainText: '已适配 Alpine OpenRC 与 NAT 端口并完成测速。',
        parts: [
          {
            type: 'tool-call',
            toolCallId: 'tc-repair-openrc',
            toolName: 'flow_upsert',
            status: 'ok',
            args: {
              slug: 'vps-onboarding',
              repairTitle: '改写 OpenRC 守护脚本并重绑端口 :30101 / :30102',
              diff: '- systemctl enable --now sing-box # :24443\n+ rc-service sing-box restart # :30101',
            },
          },
          {
            type: 'tool-result',
            toolCallId: 'tc-repair-openrc',
            toolName: 'flow_upsert',
            status: 'ok',
            result: {
              repairTitle: '改写 OpenRC 守护脚本并重绑端口 :30101 / :30102',
              diff: '- systemctl enable --now sing-box # :24443\n+ rc-service sing-box restart # :30101',
            },
          },
          {
            type: 'tool-call',
            toolCallId: 'tc-runbook-p3',
            toolName: 'flow_run',
            status: 'ok',
            args: { slug: 'vps-onboarding', hostIdsOverride: ['us-alpine-nat'] },
          },
          {
            type: 'tool-result',
            toolCallId: 'tc-runbook-p3',
            toolName: 'flow_run',
            status: 'ok',
            result: {
              run: {
                id: 'flr-p3-1',
                slug: 'vps-onboarding',
                flowName: '新主机四步上线',
                triggerSource: 'manual',
                status: 'passed',
                codeDigest: 'sha256-p3',
                hostIds: ['us-alpine-nat'],
                summary: '4 steps passed',
                startedAt: now,
                finishedAt: now,
                createdAt: now,
              },
              hosts: {
                'us-alpine-nat': {
                  hostId: 'us-alpine-nat',
                  hostName: 'us-alpine-nat',
                  status: 'passed',
                  steps: [
                    {
                      runId: 'flr-p3-1',
                      slug: 'vps-onboarding',
                      hostId: 'us-alpine-nat',
                      stepId: '01-inspect',
                      stepIndex: 0,
                      kind: 'script',
                      status: 'passed',
                      summary: 'Alpine 3.20 · OpenRC',
                      durationMs: 250,
                      startedAt: now,
                      finishedAt: now,
                    },
                    {
                      runId: 'flr-p3-1',
                      slug: 'vps-onboarding',
                      hostId: 'us-alpine-nat',
                      stepId: '02-ip-quality',
                      stepIndex: 1,
                      kind: 'script',
                      status: 'passed',
                      summary: 'NAT 共享 IP · 风险 64/100',
                      durationMs: 650,
                      startedAt: now,
                      finishedAt: now,
                    },
                    {
                      runId: 'flr-p3-1',
                      slug: 'vps-onboarding',
                      hostId: 'us-alpine-nat',
                      stepId: '03-reconcile-singbox',
                      stepIndex: 2,
                      kind: 'app',
                      status: 'passed',
                      summary: '已适配 OpenRC (:30101 / :30102)',
                      durationMs: 900,
                      startedAt: now,
                      finishedAt: now,
                    },
                    {
                      runId: 'flr-p3-1',
                      slug: 'vps-onboarding',
                      hostId: 'us-alpine-nat',
                      stepId: '04-speedtest',
                      stepIndex: 3,
                      kind: 'app',
                      status: 'passed',
                      summary: 'VLESS :30101 可用 · 146 Mbps / 148 ms',
                      output: {
                        recommendedProto: 'vless-reality',
                        protocols: [
                          {
                            protocol: 'vless-reality',
                            port: 30101,
                            reachable: true,
                            ttfbMs: 148,
                            singleMbps: 110,
                            multiMbps: 146,
                            recommended: true,
                          },
                        ],
                      },
                      durationMs: 1900,
                      startedAt: now,
                      finishedAt: now,
                    },
                  ],
                },
              },
            },
          },
        ],
        createdAt: now,
      },
    ];

    const listView = render(
      <AgentMessageList
        sessionId="sess-p3-repair"
        mode="workspace"
        messages={repairAndCtaMessages}
        streaming={false}
        locale="zh-CN"
        onCopy={vi.fn()}
        onFork={vi.fn()}
        onJumpToHost={onJumpToHost}
        onApproveHitl={vi.fn(async () => {})}
        onRejectHitl={vi.fn(async () => {})}
        onRetryHost={vi.fn(async () => {})}
      />,
    );

    // RepairDiffCard starts collapsed -> clicking toggle expands strict ASCII diff
    expect(await screen.findByTestId('agent-repair-card-tc-repair-openrc')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-repair-diff-tc-repair-openrc')).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId('agent-repair-toggle-tc-repair-openrc'));
    const repairDiff = await screen.findByTestId('agent-repair-diff-tc-repair-openrc');
    expect(repairDiff.textContent).toContain('rc-service sing-box restart');

    // Progressive disclosure: prep Steps 1-2 collapsed, Step 4 speedtest bars auto-expanded
    expect(await screen.findByTestId('agent-runbook-step-toggle-01-inspect')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.getByTestId('agent-runbook-step-toggle-02-ip-quality')).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(screen.getByTestId('agent-runbook-speedtest-bars')).toBeInTheDocument();

    // Post-speedtest CTA calls onJumpToHost and toggles completed feedback
    fireEvent.click(screen.getByTestId('runbook-post-cta-btn'));
    expect(onJumpToHost).toHaveBeenCalledWith('us-alpine-nat');
    expect(await screen.findByTestId('runbook-post-cta-done')).toBeInTheDocument();
    assertStrictAsciiMono(listView.container);
    listView.unmount();

    // 3. Natural-language reply resolution for waiting_choice in AgentDrawer
    const waitingSessionDetail = {
      session: {
        id: 'sess-nl-choice',
        title: '香港主机上线',
        category: 'manual' as const,
        pinned: false,
        archived: false,
        unread: false,
        hostIds: ['hk-prod-01'],
        messageCount: 1,
        createdAt: now,
        updatedAt: now,
      },
      messages: [
        {
          id: 'msg-a-wait-nl',
          sessionId: 'sess-nl-choice',
          seq: 1,
          role: 'assistant' as const,
          plainText: '检测到运行中的 sing-box，请选择直接测速或重装。',
          parts: [
            {
              type: 'tool-call' as const,
              toolCallId: 'tc-nl-wait',
              toolName: 'flow_run',
              status: 'ok' as const,
              args: { slug: 'vps-onboarding', hostIdsOverride: ['hk-prod-01'] },
            },
            {
              type: 'tool-result' as const,
              toolCallId: 'tc-nl-wait',
              toolName: 'flow_run',
              status: 'ok' as const,
              result: {
                run: {
                  id: 'flr-nl-wait-1',
                  slug: 'vps-onboarding',
                  flowName: '新主机四步上线',
                  triggerSource: 'manual',
                  status: 'waiting_choice',
                  codeDigest: 'sha256-nl',
                  hostIds: ['hk-prod-01'],
                  summary: 'Waiting choice',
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
                        runId: 'flr-nl-wait-1',
                        slug: 'vps-onboarding',
                        hostId: 'hk-prod-01',
                        stepId: '03-reconcile-singbox',
                        stepIndex: 2,
                        kind: 'app',
                        status: 'waiting_choice',
                        summary: '检测到存量 sing-box 1.14.2',
                        output: {
                          probe: { inbounds: [{ type: 'vless-reality', listen_port: 20443 }] },
                        },
                        durationMs: 250,
                        startedAt: now,
                      },
                    ],
                  },
                },
              },
            },
          ],
          createdAt: now,
        },
      ],
    };

    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([waitingSessionDetail.session]);
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue(waitingSessionDetail);
    const sendMsgSpy = vi.spyOn(AgentApi, 'sendMessage');
    const resolveFlowSpy = vi.spyOn(FlowApi, 'resolveFlowChoice');

    const nlView = render(
      <AgentDrawer
        open={true}
        mode="workspace"
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    // Open session from history to load the waiting_choice turn
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const historyCard = await screen.findByTestId('agent-history-card-sess-nl-choice');
    fireEvent.click(within(historyCard).getByText('香港主机上线'));
    await screen.findByTestId('agent-runbook-choice-box');

    // User types natural-language reply "直接测速现有协议" -> resolves via FlowApi.resolveFlowChoice (not AgentApi.sendMessage!)
    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: '直接测速现有协议' },
    });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));

    await waitFor(() => {
      expect(resolveFlowSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          slug: 'vps-onboarding',
          runId: 'flr-nl-wait-1',
          hostId: 'hk-prod-01',
          choice: 'reuse',
          messageId: 'msg-a-wait-nl',
          toolCallId: 'tc-nl-wait',
        }),
      );
    });
    expect(sendMsgSpy).not.toHaveBeenCalled();

    // RunbookSheetCard updates in-place to Step 4 speedtest bars
    await screen.findByTestId('agent-runbook-speedtest-bars');
    assertStrictAsciiMono(nlView.container);
  });

  it('Wave B K-01/K-02/P0-1/P0-2 regressions: RunbookSheetCard handles Go canonical succeeded, FlowRunStepRecord[] priorSteps, canReuseDirectly=false, realityEnabled, reconcileState=reused, and needs_rescue diagnostics', async () => {
    const now = '2026-12-05T03:05:00Z';
    const onJumpToHost = vi.fn();
    const resolveSpy = vi.spyOn(FlowApi, 'resolveFlowChoice').mockResolvedValue({
      result: {
        run: {
          id: 'flr-go-canon-2',
          slug: 'vps-onboarding',
          flowName: '节点上线与测速',
          triggerSource: 'manual',
          status: 'succeeded',
          codeDigest: 'sha256-go',
          hostIds: ['hk-go-01'],
          summary: '4 steps succeeded',
          startedAt: now,
          finishedAt: now,
          createdAt: now,
        },
        hosts: {
          'hk-go-01': {
            hostId: 'hk-go-01',
            hostName: 'hk-go-01',
            status: 'succeeded',
            priorSteps: [
              {
                runId: 'flr-go-canon-1',
                slug: 'vps-onboarding',
                hostId: 'hk-go-01',
                stepId: '01-inspect',
                stepIndex: 0,
                kind: 'script',
                status: 'succeeded',
                summary: 'Debian 12 · x86_64 · BBR',
                durationMs: 180,
                startedAt: now,
                finishedAt: now,
              },
              {
                runId: 'flr-go-canon-1',
                slug: 'vps-onboarding',
                hostId: 'hk-go-01',
                stepId: '02-ip-quality',
                stepIndex: 1,
                kind: 'script',
                status: 'succeeded',
                summary: 'AS20473 · 风险 6/100',
                durationMs: 620,
                startedAt: now,
                finishedAt: now,
              },
            ],
            steps: [
              {
                runId: 'flr-go-canon-2',
                slug: 'vps-onboarding',
                hostId: 'hk-go-01',
                stepId: '03-reconcile-singbox',
                stepIndex: 2,
                kind: 'app',
                status: 'succeeded',
                summary: '已备份原配置并完成部署',
                output: { reconcileState: 'reused', version: '1.14.3' },
                durationMs: 410,
                startedAt: now,
                finishedAt: now,
              },
              {
                runId: 'flr-go-canon-2',
                slug: 'vps-onboarding',
                hostId: 'hk-go-01',
                stepId: '04-speedtest',
                stepIndex: 3,
                kind: 'app',
                status: 'succeeded',
                summary: 'VLESS :24443 · 532 Mbps / 21 ms',
                output: {
                  recommendedProto: 'vless-reality',
                  protocols: [
                    {
                      protocol: 'vless-reality',
                      port: 24443,
                      reachable: true,
                      ttfbMs: 21,
                      singleMbps: 340,
                      multiMbps: 532,
                      recommended: true,
                    },
                  ],
                },
                durationMs: 1650,
                startedAt: now,
                finishedAt: now,
              },
            ],
          },
        },
      },
    });

    const waitCall: UIMessagePart = {
      type: 'tool-call',
      toolCallId: 'tc-go-canon',
      toolName: 'flow_run',
      status: 'ok',
      args: { slug: 'vps-onboarding', hostIdsOverride: ['hk-go-01'] },
    };
    const waitResult: UIMessagePart = {
      type: 'tool-result',
      toolCallId: 'tc-go-canon',
      toolName: 'flow_run',
      status: 'ok',
      result: {
        run: {
          id: 'flr-go-canon-1',
          slug: 'vps-onboarding',
          flowName: '节点上线与测速',
          triggerSource: 'manual',
          status: 'waiting_choice',
          codeDigest: 'sha256-go',
          hostIds: ['hk-go-01'],
          summary: 'Awaiting choice',
          startedAt: now,
          createdAt: now,
        },
        hosts: {
          'hk-go-01': {
            hostId: 'hk-go-01',
            hostName: 'hk-go-01',
            status: 'waiting_choice',
            steps: [
              {
                runId: 'flr-go-canon-1',
                slug: 'vps-onboarding',
                hostId: 'hk-go-01',
                stepId: '01-inspect',
                stepIndex: 0,
                kind: 'script',
                status: 'succeeded',
                summary: 'Debian 12 · x86_64 · BBR',
                durationMs: 180,
                startedAt: now,
                finishedAt: now,
              },
              {
                runId: 'flr-go-canon-1',
                slug: 'vps-onboarding',
                hostId: 'hk-go-01',
                stepId: '03-reconcile-singbox',
                stepIndex: 2,
                kind: 'app',
                status: 'waiting_choice',
                summary: '检测到无法直接复用的入站配置',
                output: {
                  canReuseDirectly: false,
                  probe: {
                    inbounds: [
                      {
                        type: 'vless',
                        listenPort: 24443,
                        realityEnabled: true,
                        sni: 'www.microsoft.com',
                      },
                    ],
                  },
                },
                durationMs: 260,
                startedAt: now,
              },
            ],
          },
        },
      },
    };

    const view = render(
      <RunbookSheetCard
        callPart={waitCall}
        resultPart={waitResult}
        sessionId="sess-go-canon"
        messageId="msg-go-canon"
        locale="zh-CN"
        onJumpToHost={onJumpToHost}
      />,
    );

    // Go canonical 'succeeded' maps cleanly to 'passed'; realityEnabled formats VLESS + Reality; canReuseDirectly=false hides reuse button
    expect(screen.getByTestId('agent-runbook-step-01-inspect')).toHaveAttribute(
      'data-step-status',
      'passed',
    );
    expect(screen.getByText('VLESS + Reality (:24443)')).toBeInTheDocument();
    expect(screen.queryByTestId('runbook-choice-reuse-btn')).not.toBeInTheDocument();
    const reinstallBtn = screen.getByTestId('runbook-choice-reinstall-btn');
    fireEvent.click(reinstallBtn);

    await waitFor(() => {
      expect(resolveSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          slug: 'vps-onboarding',
          runId: 'flr-go-canon-1',
          hostId: 'hk-go-01',
          stepId: '03-reconcile-singbox',
          choice: 'reinstall',
        }),
      );
    });

    // After resolve: priorSteps FlowRunStepRecord[] checkpoints preserved, Step 4 bars & CTA shown
    await screen.findByTestId('agent-runbook-speedtest-bars');
    expect(screen.getByTestId('agent-runbook-step-01-inspect')).toHaveAttribute(
      'data-step-status',
      'checkpoint',
    );
    expect(screen.getByTestId('agent-runbook-step-02-ip-quality')).toHaveAttribute(
      'data-step-status',
      'checkpoint',
    );
    expect(screen.getByTestId('agent-runbook-step-01-inspect').textContent).toContain('Debian 12');
    expect(screen.getByTestId('agent-runbook-step-02-ip-quality').textContent).toContain('AS20473');
    expect(screen.getByTestId('agent-runbook-step-03-reconcile-singbox')).toHaveAttribute(
      'data-step-status',
      'passed',
    );
    expect(screen.getByTestId('runbook-post-cta-btn')).toBeInTheDocument();
    assertStrictAsciiMono(view.container);
    view.unmount();

    // Go canonical 'needs_rescue' renders failure diagnosis + collapsible strict-ASCII diff
    const rescueView = render(
      <RunbookSheetCard
        callPart={{
          type: 'tool-call',
          toolCallId: 'tc-go-rescue',
          toolName: 'flow_run',
          status: 'ok',
          args: { slug: 'vps-onboarding', hostIdsOverride: ['hk-go-01'] },
        }}
        resultPart={{
          type: 'tool-result',
          toolCallId: 'tc-go-rescue',
          toolName: 'flow_run',
          status: 'ok',
          result: {
            run: {
              id: 'flr-go-rescue',
              slug: 'vps-onboarding',
              flowName: '节点上线与测速',
              triggerSource: 'manual',
              status: 'needs_rescue',
              codeDigest: 'sha256-go',
              hostIds: ['hk-go-01'],
              summary: 'Step 3 needs rescue',
              startedAt: now,
              finishedAt: now,
              createdAt: now,
            },
            hosts: {
              'hk-go-01': {
                hostId: 'hk-go-01',
                hostName: 'hk-go-01',
                status: 'needs_rescue',
                steps: [
                  {
                    runId: 'flr-go-rescue',
                    slug: 'vps-onboarding',
                    hostId: 'hk-go-01',
                    stepId: '03-reconcile-singbox',
                    stepIndex: 2,
                    kind: 'app',
                    status: 'needs_rescue',
                    summary: 'systemctl: not found',
                    output: {
                      diagnostics: {
                        fixNote: '检测到 Alpine OpenRC 环境，建议改用 rc-service 重启 sing-box。',
                        suggestedDiff: '- systemctl restart sing-box\n+ rc-service sing-box restart',
                      },
                    },
                    durationMs: 280,
                    startedAt: now,
                    finishedAt: now,
                  },
                ],
              },
            },
          },
        }}
        locale="zh-CN"
      />,
    );
    const diagBox = screen.getByTestId('agent-runbook-diagnosis-03-reconcile-singbox');
    expect(diagBox.textContent).toContain('Alpine OpenRC');
    fireEvent.click(screen.getByTestId('agent-runbook-diag-toggle-03-reconcile-singbox'));
    expect(diagBox.textContent).toContain('rc-service sing-box restart');
    assertStrictAsciiMono(rescueView.container);
  });

  it('Wave B P0-3/P1-3/P1-4/P1-5 regressions: parseRunbookChoiceReply & rollback, sidebar host replace, isRepairDiffCardPart gating, and mixed Airlock suspicious intercept', async () => {
    // 1. P0-3: parseRunbookChoiceReply guards questions, hedges, and negated reinstall
    expect(parseRunbookChoiceReply('不要重装，直接测速吧')).toBe('reuse');
    expect(parseRunbookChoiceReply('不要重装')).toBeNull();
    expect(parseRunbookChoiceReply('如果重装会覆盖吗？')).toBeNull();
    expect(parseRunbookChoiceReply('直接测速')).toBe('reuse');
    expect(parseRunbookChoiceReply('备份重装')).toBe('reinstall');
    expect(parseRunbookChoiceReply("don't reinstall, benchmark existing")).toBe('reuse');

    // 2. P1-4: isRepairDiffCardPart ignores normal flow_upsert, undo, and flow_distill_*
    expect(
      isRepairDiffCardPart(
        { type: 'tool-call', toolCallId: 'tc-normal', toolName: 'flow_upsert', args: { slug: 'a' } },
        { type: 'tool-result', toolCallId: 'tc-normal', toolName: 'flow_upsert', result: { ok: true } },
        false,
      ),
    ).toBe(false);
    expect(
      isRepairDiffCardPart(
        {
          type: 'tool-call',
          toolCallId: 'tc-undo',
          toolName: 'flow_upsert',
          args: { slug: 'a', undo: true },
        },
        { type: 'tool-result', toolCallId: 'tc-undo', toolName: 'flow_upsert', result: { ok: true } },
        true,
      ),
    ).toBe(false);
    expect(
      isRepairDiffCardPart(
        {
          type: 'tool-call',
          toolCallId: 'flow_distill_01',
          toolName: 'flow_upsert',
          args: { slug: 'a', repair: true },
        },
        undefined,
        true,
      ),
    ).toBe(false);
    expect(
      isRepairDiffCardPart(
        {
          type: 'tool-call',
          toolCallId: 'tc-repair',
          toolName: 'flow_upsert',
          args: { slug: 'a', repair: true },
        },
        undefined,
        false,
      ),
    ).toBe(true);

    // 3. P0-3: AgentDrawer rolls back optimistic user bubble and restores draft when resolveFlowChoice rejects
    const now = '2026-12-05T03:10:00Z';
    const waitingDetail = {
      session: {
        id: 'sess-p03-rollback',
        title: 'Rollback Check',
        category: 'manual' as const,
        pinned: false,
        archived: false,
        unread: false,
        hostIds: ['hk-prod-01'],
        messageCount: 1,
        createdAt: now,
        updatedAt: now,
      },
      messages: [
        {
          id: 'msg-a-p03',
          sessionId: 'sess-p03-rollback',
          seq: 1,
          role: 'assistant' as const,
          plainText: '请选择直接测速或重新部署',
          parts: [
            {
              type: 'tool-call' as const,
              toolCallId: 'tc-p03-wait',
              toolName: 'flow_run',
              status: 'ok' as const,
              args: { slug: 'vps-onboarding', hostIdsOverride: ['hk-prod-01'] },
            },
            {
              type: 'tool-result' as const,
              toolCallId: 'tc-p03-wait',
              toolName: 'flow_run',
              status: 'ok' as const,
              result: {
                run: {
                  id: 'flr-p03-1',
                  slug: 'vps-onboarding',
                  flowName: '节点上线与测速',
                  triggerSource: 'manual',
                  status: 'waiting_choice',
                  codeDigest: 'sha256-p03',
                  hostIds: ['hk-prod-01'],
                  summary: 'Waiting choice',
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
                        runId: 'flr-p03-1',
                        slug: 'vps-onboarding',
                        hostId: 'hk-prod-01',
                        stepId: '03-reconcile-singbox',
                        stepIndex: 2,
                        kind: 'app',
                        status: 'waiting_choice',
                        summary: '检测到运行中 sing-box',
                        output: { probe: { inbounds: [{ type: 'vless-reality', listen_port: 20443 }] } },
                        durationMs: 210,
                        startedAt: now,
                      },
                    ],
                  },
                },
              },
            },
          ],
          createdAt: now,
        },
      ],
    };
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([waitingDetail.session]);
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue(waitingDetail);
    vi.spyOn(FlowApi, 'resolveFlowChoice').mockRejectedValueOnce(
      new Error('backend choice conflict'),
    );

    const rbView = render(
      <AgentDrawer
        open={true}
        mode="workspace"
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const card = await screen.findByTestId('agent-history-card-sess-p03-rollback');
    fireEvent.click(within(card).getByText('Rollback Check'));
    await screen.findByTestId('agent-runbook-choice-box');

    const ta = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(ta, { target: { value: '不要重装，直接测速吧' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));

    await waitFor(() => {
      expect(ta.value).toBe('不要重装，直接测速吧');
      expect(rbView.container.querySelectorAll('[data-testid^="agent-msg-user-"]').length).toBe(0);
    });
    rbView.unmount();

    // 4. P1-3: AgentWorkspacePanel sidebar host clicks replace (do not accumulate) host ref
    const mockHosts: HostRecord[] = [
      {
        id: 'hk-alpha',
        name: 'HK-Alpha',
        host: '103.214.16.9',
        port: 22,
        username: 'root',
        authType: 'password',
        credRef: 'vault://ssh/hk-alpha',
        status: 'online',
        region: 'HK',
        tags: [],
      } as unknown as HostRecord,
      {
        id: 'jp-beta',
        name: 'JP-Beta',
        host: '203.0.113.42',
        port: 22,
        username: 'root',
        authType: 'password',
        credRef: 'vault://ssh/jp-beta',
        status: 'online',
        region: 'JP',
        tags: [],
      } as unknown as HostRecord,
    ];
    vi.spyOn(HostsApi, 'list').mockResolvedValue(mockHosts);
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([]);

    const wsPanelView = render(
      <AgentWorkspacePanel
        settings={defaultSettings()}
        locale="zh-CN"
        onOpenAgentSettings={vi.fn()}
      />,
    );
    const btnAlpha = await screen.findByTestId('agent-workspace-host-hk-alpha');
    const btnBeta = await screen.findByTestId('agent-workspace-host-jp-beta');

    fireEvent.click(btnAlpha);
    await screen.findByTestId('agent-context-capsule-host:hk-alpha');
    expect(btnAlpha).toHaveAttribute('aria-pressed', 'true');

    fireEvent.click(btnBeta);
    await screen.findByTestId('agent-context-capsule-host:jp-beta');
    expect(screen.queryByTestId('agent-context-capsule-host:hk-alpha')).not.toBeInTheDocument();
    expect(btnBeta).toHaveAttribute('aria-pressed', 'true');
    expect(btnAlpha).toHaveAttribute('aria-pressed', 'false');

    // Toggle off on second click
    fireEvent.click(btnBeta);
    await waitFor(() => {
      expect(screen.queryByTestId('agent-context-capsule-host:jp-beta')).not.toBeInTheDocument();
      expect(btnBeta).toHaveAttribute('aria-pressed', 'false');
    });
    assertStrictAsciiMono(wsPanelView.container);
    wsPanelView.unmount();

    // 5. P1-5: Mixed labeled secret + unlabeled high-entropy token near public IPv4 STILL triggers suspicious intercept and masks BOTH
    vi.restoreAllMocks();
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage');
    const mixedView = render(
      <AgentDrawer
        open={true}
        mode="workspace"
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    const mixedNamed = 'Hk9#mP2$vL8q';
    const mixedSuspicious = 'Tw9$kL4#mN7p';
    const mixedTa = await screen.findByTestId('agent-composer-textarea');
    fireEvent.change(mixedTa, {
      target: {
        value: `第一台 103.214.16.9 密码: ${mixedNamed} ；第二台 45.207.153.189 ${mixedSuspicious}`,
      },
    });
    expect(await screen.findByTestId('agent-composer-airlock-bar')).toBeInTheDocument();

    const callsBeforeMixed = sendSpy.mock.calls.length;
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    expect(await screen.findByTestId('agent-composer-airlock-suspicious')).toBeInTheDocument();
    expect(sendSpy).toHaveBeenCalledTimes(callsBeforeMixed);

    fireEvent.click(screen.getByTestId('agent-airlock-seal-send-btn'));
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(callsBeforeMixed + 1);
    });
    expect(sendSpy.mock.calls[callsBeforeMixed][0].sealSuspicious).toBe(true);
    await screen.findByTestId('agent-composer-send-btn');

    const maskedSecrets = await screen.findAllByTestId('agent-user-masked-secret');
    expect(maskedSecrets.length).toBeGreaterThanOrEqual(2);
    const mixedBubbles = Array.from(
      mixedView.container.querySelectorAll('[data-testid^="agent-msg-user-"]'),
    ).filter((el) => !el.getAttribute('data-testid')?.startsWith('agent-msg-user-airlock-'));
    expect(mixedBubbles.length).toBeGreaterThan(0);
    for (const b of mixedBubbles) {
      expect(b.textContent).toContain('••••••••');
      expect(b.textContent).not.toContain(mixedNamed);
      expect(b.textContent).not.toContain(mixedSuspicious);
    }
    expect(mixedView.container.textContent).not.toContain(mixedNamed);
    expect(mixedView.container.textContent).not.toContain(mixedSuspicious);
    assertStrictAsciiMono(mixedView.container);
  });

  it('F-P0-1 & F-P0-2: preserves active session, waiting_choice, draft, and contextRefs across Drawer <-> Workspace, consumes agentSeed once, and stops agentOpen leaking out of AI Ops', { timeout: 20000 }, async () => {
    const now = '2026-12-05T04:00:00Z';
    const waitingSession = {
      session: {
        id: 'sess-shared-cont-1',
        title: '共享会话接力',
        category: 'manual' as const,
        pinned: false,
        archived: false,
        unread: false,
        hostIds: ['jp-tokyo-01'],
        messageCount: 1,
        createdAt: now,
        updatedAt: now,
      },
      messages: [
        {
          id: 'msg-cont-a1',
          sessionId: 'sess-shared-cont-1',
          seq: 1,
          role: 'assistant' as const,
          plainText: '请确认 sing-box 策略',
          parts: [
            {
              type: 'tool-call' as const,
              toolCallId: 'tc-cont-wait',
              toolName: 'flow_run',
              status: 'ok' as const,
              args: { slug: 'vps-onboarding', hostIdsOverride: ['jp-tokyo-01'] },
            },
            {
              type: 'tool-result' as const,
              toolCallId: 'tc-cont-wait',
              toolName: 'flow_run',
              status: 'ok' as const,
              result: {
                run: {
                  id: 'flr-cont-wait-1',
                  slug: 'vps-onboarding',
                  flowName: '新主机四步上线',
                  triggerSource: 'manual',
                  status: 'waiting_choice',
                  codeDigest: 'sha256-cont',
                  hostIds: ['jp-tokyo-01'],
                  summary: 'Waiting choice',
                  startedAt: now,
                  createdAt: now,
                },
                hosts: {
                  'jp-tokyo-01': {
                    hostId: 'jp-tokyo-01',
                    hostName: 'JP-Tokyo-01',
                    status: 'waiting_choice',
                    steps: [
                      {
                        runId: 'flr-cont-wait-1',
                        slug: 'vps-onboarding',
                        hostId: 'jp-tokyo-01',
                        stepId: '03-reconcile-singbox',
                        stepIndex: 2,
                        kind: 'app',
                        status: 'waiting_choice',
                        summary: '检测到运行中 sing-box',
                        output: { probe: { inbounds: [{ type: 'vless-reality', listen_port: 20443 }] } },
                        durationMs: 180,
                        startedAt: now,
                      },
                    ],
                  },
                },
              },
            },
          ],
          createdAt: now,
        },
      ],
    };

    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([waitingSession.session]);
    vi.spyOn(AgentApi, 'getSession').mockImplementation(async (sid) => {
      if (sid === waitingSession.session.id) return waitingSession;
      throw new Error(`unexpected session ${sid}`);
    });

    const { unmount } = render(<App initialRoute="hosts" />);
    await screen.findByTestId('host-workbench');

    // Open side Drawer via Ctrl+J, load waiting_choice session, attach host ref, and type unsent draft
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    await screen.findByTestId('agent-drawer');
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    fireEvent.click(within(await screen.findByTestId('agent-history-card-sess-shared-cont-1')).getByText('共享会话接力'));
    await screen.findByTestId('agent-runbook-choice-box');

    fireEvent.click(screen.getByTestId('agent-add-context-btn'));
    fireEvent.click(await screen.findByRole('button', { name: /(?:Attach host|挂载主机) JP-Tokyo-01/i }));
    await screen.findByTestId('agent-context-capsule-host:jp-tokyo-01');

    const drawerTextarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(drawerTextarea, { target: { value: 'Unsent draft from drawer' } });

    // Expand to Workspace -> hydrates same waiting_choice session, draft, and context ref
    fireEvent.click(screen.getByTestId('agent-expand-workspace-btn'));
    const wsPanel = await screen.findByTestId('agent-workspace-panel');
    await within(wsPanel).findByTestId('agent-runbook-choice-box');
    await within(wsPanel).findByTestId('agent-context-capsule-host:jp-tokyo-01');
    const wsTextarea = within(wsPanel).getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    expect(wsTextarea.value).toBe('Unsent draft from drawer');

    // Update draft in Workspace, switch to Hosts, reopen Drawer via Ctrl+J -> stays in sync
    fireEvent.change(wsTextarea, { target: { value: 'Updated draft from workspace' } });
    fireEvent.click(screen.getByTestId('rail-hosts'));
    await screen.findByTestId('host-workbench');
    expect(screen.queryByTestId('agent-drawer')).not.toBeInTheDocument();

    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    const reopenedDrawer = await screen.findByTestId('agent-drawer');
    await within(reopenedDrawer).findByTestId('agent-runbook-choice-box');
    expect((within(reopenedDrawer).getByTestId('agent-composer-textarea') as HTMLTextAreaElement).value).toBe(
      'Updated draft from workspace',
    );

    // Click New Chat -> resets shared session, draft, and contextRefs across both surfaces
    fireEvent.click(within(reopenedDrawer).getByTestId('agent-new-chat-btn'));
    expect((within(reopenedDrawer).getByTestId('agent-composer-textarea') as HTMLTextAreaElement).value).toBe('');
    expect(within(reopenedDrawer).queryByTestId('agent-runbook-choice-box')).not.toBeInTheDocument();
    expect(within(reopenedDrawer).queryByTestId('agent-context-capsule-host:jp-tokyo-01')).not.toBeInTheDocument();

    fireEvent.click(within(reopenedDrawer).getByTestId('agent-expand-workspace-btn'));
    const wsAfterReset = await screen.findByTestId('agent-workspace-panel');
    expect((within(wsAfterReset).getByTestId('agent-composer-textarea') as HTMLTextAreaElement).value).toBe('');
    expect(within(wsAfterReset).queryByTestId('agent-runbook-choice-box')).not.toBeInTheDocument();

    // F-P0-2: LiveLogBar Ask Agent while on AI Ops consumes seed once without setting agentOpen=true
    fireEvent.click(screen.getByTestId('logbar-toggle'));
    fireEvent.click(await screen.findByTestId('logbar-ask-agent'));
    await waitFor(() => {
      expect((within(wsAfterReset).getByTestId('agent-composer-textarea') as HTMLTextAreaElement).value).toContain(
        'Diagnose log entry:',
      );
    });
    // Edit composer draft -> dismisses seed card; navigating to Hosts keeps side drawer closed (no agentOpen leak)
    fireEvent.change(within(wsAfterReset).getByTestId('agent-composer-textarea'), {
      target: { value: 'Edited after seed' },
    });
    expect(within(wsAfterReset).queryByTestId('agent-prompt-seed-card')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('rail-hosts'));
    await screen.findByTestId('host-workbench');
    expect(screen.queryByTestId('agent-drawer')).not.toBeInTheDocument();

    // Opening drawer afterwards must NOT replay the already-consumed LiveLogBar seed
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    const drawerAfterSeed = await screen.findByTestId('agent-drawer');
    expect((within(drawerAfterSeed).getByTestId('agent-composer-textarea') as HTMLTextAreaElement).value).toBe(
      'Edited after seed',
    );
    expect(within(drawerAfterSeed).queryByTestId('agent-prompt-seed-card')).not.toBeInTheDocument();
    unmount();
  });

  it('F-P1-1 & F-P1-3: registers single global agent:ui_nav listener in App and masks secrets inside agent-prompt-seed-card', async () => {
    const subscribers: Array<{ cb: (ev: string, data: unknown) => void; events?: readonly string[] }> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb, opts) => {
      const entry = { cb, events: opts?.events };
      subscribers.push(entry);
      return () => {
        const idx = subscribers.indexOf(entry);
        if (idx >= 0) subscribers.splice(idx, 1);
      };
    });

    const appView = render(<App initialRoute="hosts" />);
    await screen.findByTestId('host-workbench');

    // Open AgentDrawer so both App and AgentDrawer are mounted simultaneously
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    await screen.findByTestId('agent-drawer');

    const uiNavListeners = subscribers.filter((s) => s.events?.includes('agent:ui_nav'));
    expect(uiNavListeners).toHaveLength(1);

    // Emit agent:ui_nav to route:agent -> switches to AI Ops and closes side drawer
    act(() => {
      uiNavListeners[0].cb('agent:ui_nav', { route: 'agent' });
    });
    await screen.findByTestId('agent-workspace-panel');

    // Emit agent:ui_nav to route:flows with flowSlug -> opens FlowWorkspace
    act(() => {
      uiNavListeners[0].cb('agent:ui_nav', {
        route: 'flows',
        flowSlug: 'vps-onboarding',
        stepId: '03-reconcile-singbox',
      });
    });
    await screen.findByTestId('flow-workspace', undefined, { timeout: 5000 });
    expect(screen.queryByTestId('agent-drawer')).not.toBeInTheDocument();
    appView.unmount();

    // F-P1-3: Raw secrets in promptSeed are masked via Airlock preview and cleared on edit
    const rawSecret = 'Hk9#mP2$vL8q';
    const seedView = render(
      <AgentDrawer
        open={true}
        mode="drawer"
        settings={defaultSettings()}
        locale="zh-CN"
        contextSeed={{
          nonce: 777,
          hostIds: [],
          contextRefs: [],
          prompt: `请诊断 103.214.16.9 root 密码: ${rawSecret}`,
        }}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );
    const seedCard = await screen.findByTestId('agent-prompt-seed-card');
    expect(seedCard.textContent).toContain('••••••••');
    expect(seedCard.textContent).not.toContain(rawSecret);

    // Editing composer clears pendingSeedCard cleanly
    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: 'cleared draft' },
    });
    expect(screen.queryByTestId('agent-prompt-seed-card')).not.toBeInTheDocument();
    assertStrictAsciiMono(seedView.container);
    seedView.unmount();
  });

  it('F-P1-4 & F-P2-3: prunes deleted hosts from AgentWorkspacePanel/AgentDrawer, resets Host Detail tab to overview on jump, guards postCtaDone, and exposes View Node Pool CTA', async () => {
    const now = '2026-12-05T04:10:00Z';
    const hostAlpha = {
      id: 'hk-alpha',
      name: 'HK-Alpha',
      host: '103.214.16.9',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/hk-alpha',
      hostKeyFp: '',
      tagsJson: '[]',
      role: 'direct',
      provider: '',
      region: 'HK',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      expireDate: '',
      monthlyBwGb: 0,
      usedBwGb: 0,
      notes: '',
      status: 'online',
      lastRttMs: 25,
      factsJson: '{}',
      probeJson: '{}',
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      createdAt: now,
      updatedAt: now,
    } as HostRecord;
    const hostBeta = { ...hostAlpha, id: 'jp-beta', name: 'JP-Beta', host: '203.0.113.42' };

    let currentHosts = [hostAlpha, hostBeta];
    vi.spyOn(HostsApi, 'list').mockImplementation(async () => [...currentHosts]);
    const subs: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subs.push(cb);
      return () => {
        const i = subs.indexOf(cb);
        if (i >= 0) subs.splice(i, 1);
      };
    });

    const wsView = render(
      <AgentWorkspacePanel
        settings={defaultSettings()}
        locale="zh-CN"
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const btnAlpha = await screen.findByTestId('agent-workspace-host-hk-alpha');
    fireEvent.click(btnAlpha);
    await screen.findByTestId('agent-context-capsule-host:hk-alpha');
    expect(btnAlpha).toHaveAttribute('aria-pressed', 'true');

    // Delete hk-alpha and fire vps:updated -> pruned from both sidebar selection and AgentDrawer contextRefs
    currentHosts = [hostBeta];
    act(() => {
      for (const cb of [...subs]) cb('vps:updated', { hostId: 'hk-alpha', deleted: true });
    });
    await waitFor(() => {
      expect(screen.queryByTestId('agent-workspace-host-hk-alpha')).not.toBeInTheDocument();
      expect(screen.queryByTestId('agent-context-capsule-host:hk-alpha')).not.toBeInTheDocument();
    });
    wsView.unmount();

    // RunbookSheetCard: postCtaDone stays false when onJumpToHost returns false; secondary View Node Pool CTA fires onOpenSubscriptions
    const onJumpFail = vi.fn(() => false);
    const onOpenSubs = vi.fn();
    const sheetView = render(
      <RunbookSheetCard
        callPart={{
          type: 'tool-call',
          toolCallId: 'tc-cta-guard',
          toolName: 'flow_run',
          status: 'ok',
          args: { slug: 'vps-onboarding', hostIdsOverride: ['deleted-host'] },
        }}
        resultPart={{
          type: 'tool-result',
          toolCallId: 'tc-cta-guard',
          toolName: 'flow_run',
          status: 'ok',
          result: {
            run: {
              id: 'flr-cta-1',
              slug: 'vps-onboarding',
              flowName: '新主机四步上线',
              triggerSource: 'manual',
              status: 'passed',
              codeDigest: 'sha256-cta',
              hostIds: ['deleted-host'],
              summary: '4 steps passed',
              startedAt: now,
              finishedAt: now,
              createdAt: now,
            },
            hosts: {
              'deleted-host': {
                hostId: 'deleted-host',
                hostName: 'Deleted-Host',
                status: 'passed',
                steps: [
                  {
                    runId: 'flr-cta-1',
                    slug: 'vps-onboarding',
                    hostId: 'deleted-host',
                    stepId: '04-speedtest',
                    stepIndex: 3,
                    kind: 'app',
                    status: 'passed',
                    summary: 'VLESS 420 Mbps',
                    output: {
                      protocols: [
                        {
                          protocol: 'vless-reality',
                          port: 20443,
                          reachable: true,
                          ttfbMs: 28,
                          singleMbps: 260,
                          multiMbps: 420,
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
        }}
        locale="zh-CN"
        onJumpToHost={onJumpFail}
        onOpenSubscriptions={onOpenSubs}
      />,
    );

    fireEvent.click(screen.getByTestId('runbook-post-cta-btn'));
    expect(onJumpFail).toHaveBeenCalledWith('deleted-host');
    expect(screen.queryByTestId('runbook-post-cta-done')).not.toBeInTheDocument();

    const subsBtn = screen.getByTestId('runbook-post-cta-subs-btn');
    expect(subsBtn.textContent).toContain('查看节点池');
    fireEvent.click(subsBtn);
    expect(onOpenSubs).toHaveBeenCalledTimes(1);
    assertStrictAsciiMono(sheetView.container);
    sheetView.unmount();

    // End-to-end App handleJumpToHost: resets Host Detail tab from logs -> overview and rejects deleted host
    vi.restoreAllMocks();
    const jumpSession = {
      session: {
        id: 'sess-jump-overview',
        title: 'Host Jump Reset',
        category: 'manual' as const,
        pinned: false,
        archived: false,
        unread: false,
        hostIds: ['sg-bgp-02'],
        messageCount: 1,
        createdAt: now,
        updatedAt: now,
      },
      messages: [
        {
          id: 'msg-jump-a1',
          sessionId: 'sess-jump-overview',
          seq: 1,
          role: 'assistant' as const,
          plainText: '主机已录入',
          parts: [
            {
              type: 'tool-call' as const,
              toolCallId: 'tc-jump-host',
              toolName: 'vps_create_host',
              status: 'ok' as const,
              args: { name: 'SG-BGP-02', host: '198.51.100.22', port: 22 },
            },
            {
              type: 'tool-result' as const,
              toolCallId: 'tc-jump-host',
              toolName: 'vps_create_host',
              status: 'ok' as const,
              result: {
                status: 'created',
                hostId: 'sg-bgp-02',
                name: 'SG-BGP-02',
                host: '198.51.100.22',
                port: 22,
                credRef: 'vault://ssh/sg-bgp-02',
              },
            },
          ],
          createdAt: now,
        },
      ],
    };
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([jumpSession.session]);
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue(jumpSession);

    const appJumpView = render(<App initialRoute="hosts" />);
    await screen.findByTestId('host-workbench');
    fireEvent.click(await screen.findByTestId('host-tab-logs'));
    await screen.findByTestId('host-logs-tab');

    fireEvent.click(screen.getByTestId('rail-agent-workspace'));
    const jumpWs = await screen.findByTestId('agent-workspace-panel');
    fireEvent.click(within(jumpWs).getByTestId('agent-history-toggle-btn'));
    fireEvent.click(
      within(await screen.findByTestId('agent-history-card-sess-jump-overview')).getByText(
        'Host Jump Reset',
      ),
    );
    fireEvent.click(await screen.findByTestId('agent-host-created-jump-sg-bgp-02'));
    await screen.findByTestId('host-overview-tab');
    expect(screen.queryByTestId('host-logs-tab')).not.toBeInTheDocument();
    appJumpView.unmount();
  });

  it('F-P1-5 & F-P1-6: HostFlowsLogsTab refreshes on failed flow:run for its host and ProxyWorkbench refreshes on subscription:updated', async () => {
    const now = '2026-12-05T04:20:00Z';
    const hostA = {
      id: 'host-live-a',
      name: 'Live-A',
      host: '203.0.113.10',
      port: 22,
      username: 'root',
      credRef: 'vault://ssh/live-a',
      hostKeyFp: '',
      tagsJson: '[]',
      role: 'direct',
      provider: '',
      region: 'JP',
      networkMode: 'public_ip',
      portRange: '',
      internalIp: '',
      expireDate: '',
      monthlyBwGb: 0,
      usedBwGb: 0,
      notes: '',
      status: 'online',
      lastRttMs: 30,
      factsJson: '{}',
      probeJson: '{}',
      zeroWrite: true,
      mutatingOps: 0,
      lastMutatedAt: '',
      createdAt: now,
      updatedAt: now,
    } as HostRecord;

    const subs: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subs.push(cb);
      return () => {
        const i = subs.indexOf(cb);
        if (i >= 0) subs.splice(i, 1);
      };
    });

    const failedRun = {
      id: 'flr-failed-live-1',
      slug: 'read-only-inspect',
      flowName: '主机只读体检',
      triggerSource: 'manual',
      status: 'failed',
      codeDigest: 'sha256-fail',
      hostIds: ['host-live-a'],
      summary: 'SSH connection timed out',
      startedAt: now,
      finishedAt: now,
      createdAt: now,
    };
    const listRunsSpy = vi
      .spyOn(FlowApi, 'listHostRuns')
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([failedRun]);
    vi.spyOn(HostsApi, 'listLogs').mockResolvedValue([]);

    const tabView = render(
      <HostFlowsLogsTab host={hostA} locale="zh-CN" onAskAgent={vi.fn()} onOpenWorkflowRun={vi.fn()} />,
    );
    await waitFor(() => {
      expect(listRunsSpy).toHaveBeenCalledTimes(1);
    });

    // Event for another host must be ignored
    act(() => {
      for (const cb of [...subs]) {
        cb('flow:run', {
          event: 'flow:run_finished',
          runId: 'flr-other',
          hostIds: ['other-host'],
          status: 'failed',
        });
      }
    });
    await new Promise((r) => setTimeout(r, 220));
    expect(listRunsSpy).toHaveBeenCalledTimes(1);

    // Failed run for host-live-a triggers live refresh and renders the failed row
    act(() => {
      for (const cb of [...subs]) {
        cb('flow:run', {
          event: 'flow:run_finished',
          runId: 'flr-failed-live-1',
          hostIds: ['host-live-a'],
          status: 'failed',
        });
      }
    });
    await waitFor(() => {
      expect(listRunsSpy).toHaveBeenCalledTimes(2);
    });
    expect(await screen.findByTestId('host-run-open-flr-failed-live-1')).toBeInTheDocument();
    tabView.unmount();

    // Block 4 decoupled behavior: draft subscription:updated edits do NOT disturb running Local Proxy;
    // only subscription:published quietly refreshes profile metadata & status (without reloading groups).
    const listSubProfilesSpy = vi.fn().mockResolvedValue([
      { id: 'sp-auto', name: 'Auto Updated Profile', routingProfileId: 'rp_official_tiered' },
    ]);
    const getGroupsSpy = vi.fn().mockResolvedValue([
      {
        name: 'Proxy',
        type: 'Selector',
        now: 'HK-Node',
        all: ['HK-Node'],
        nodes: [{ name: 'HK-Node', type: 'VLESS', delayMs: 42 }],
      },
    ]);
    const getStatusSpy = vi.fn().mockResolvedValue({
      ...(await standaloneProxyApi.getStatus()),
      running: true,
      state: 'running',
      hasGroups: true,
      groupCount: 1,
    });
    const mockProxyApi = {
      ...standaloneProxyApi,
      getStatus: getStatusSpy,
      listExternalProfiles: vi.fn().mockResolvedValue([]),
      listSubscriptionProfiles: listSubProfilesSpy,
      getGroups: getGroupsSpy,
    };

    const proxyView = render(<ProxyWorkbench locale="zh-CN" api={mockProxyApi} />);
    await waitFor(() => {
      expect(listSubProfilesSpy).toHaveBeenCalledTimes(1);
      expect(getGroupsSpy).toHaveBeenCalled();
    });
    const subCallsBefore = listSubProfilesSpy.mock.calls.length;
    const groupCallsBefore = getGroupsSpy.mock.calls.length;

    // Draft node/source edits must NOT trigger Local Proxy refresh or reload
    act(() => {
      for (const cb of [...subs]) {
        cb('subscription:updated', { kind: 'node', action: 'self_hosted_synced' });
        cb('subscription:updated', { kind: 'node', action: 'saved' });
      }
    });
    await new Promise((r) => setTimeout(r, 320));
    expect(listSubProfilesSpy.mock.calls.length).toBe(subCallsBefore);
    expect(getGroupsSpy.mock.calls.length).toBe(groupCallsBefore);

    // Publish event quietly refreshes subscription profile list & status (for inline version hint) without disturbing groups
    act(() => {
      for (const cb of [...subs]) {
        cb('subscription:published', { profileId: 'sp-auto' });
      }
    });

    await waitFor(() => {
      expect(listSubProfilesSpy.mock.calls.length).toBe(subCallsBefore + 1);
    });
    expect(getGroupsSpy.mock.calls.length).toBe(groupCallsBefore);
    proxyView.unmount();
  });

  it('F-P1-8, F-P1-9, F-P2-1, F-P2-2 & F-P2-4: Ctrl+J focuses workspace composer on AI Ops, unique Cron keys, Palette nav-agent, Settings legacy import refreshes hosts, hides flow dir pill in titlebar, and surfaces shell errors', { timeout: 20000 }, async () => {
    vi.spyOn(AgentApi, 'unreadCronCount').mockResolvedValue(2);
    vi.spyOn(FlowApi, 'listFlows').mockResolvedValue([
      {
        slug: 'vps-onboarding',
        name: '新主机四步上线',
        description: '',
        origin: 'template',
        readOnly: false,
        stepCount: 4,
        fileCount: 3,
        codeDigest: 'sha256-cron',
        declaredEffects: [],
        hasUndo: false,
        modTime: '2026-12-05T00:00:00Z',
        dirPath: 'flows/vps-onboarding',
        trusted: true,
        schedules: [
          {
            id: 'sch-morning',
            slug: 'vps-onboarding',
            name: 'Morning Run',
            cronExpr: '0 8 * * *',
            enabled: true,
          },
          {
            id: 'sch-evening',
            slug: 'vps-onboarding',
            name: 'Evening Run',
            cronExpr: '0 20 * * *',
            enabled: true,
          },
        ],
      },
    ]);
    vi.spyOn(AgentApi, 'openOrResumeSetupSession').mockRejectedValue(
      new Error('Setup session unavailable'),
    );

    // F-P1-8: Standalone SearchCommandPalette includes nav-agent and Runbook nav-workflows copy
    const zhPalette = await ShellApi.searchCommandPalette('');
    expect(zhPalette.some((i) => i.id === 'nav-agent' && i.action === 'route:agent')).toBe(true);
    const zhWf = zhPalette.find((i) => i.id === 'nav-workflows');
    expect(zhWf?.title).not.toContain('可视化流程中心');
    expect(zhWf?.subtitle).not.toContain('可视化编排画布');

    const { unmount } = render(<App initialRoute="agent" />);
    const wsPanel = await screen.findByTestId('agent-workspace-panel');

    // F-P2-1: rail-agent suppresses unread badgeDot on AI Ops & Ctrl+J focuses workspace composer without opening side drawer
    const railAgent = screen.getByTestId('rail-agent');
    expect(railAgent.querySelector('.rh-rail-badge-dot')).toBeNull();
    expect(railAgent).not.toHaveAttribute('aria-expanded');

    const wsTextarea = within(wsPanel).getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    wsTextarea.blur();
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    expect(document.activeElement).toBe(wsTextarea);
    expect(screen.queryByTestId('agent-close-btn')).not.toBeInTheDocument();

    // F-P2-2: Expand rail -> both schedules on same flow render with unique scheduleId-scoped testids
    fireEvent.click(screen.getByTestId('titlebar-rail-toggle'));
    expect(await screen.findByTestId('rail-session-cron-vps-onboarding-sch-morning')).toBeInTheDocument();
    expect(await screen.findByTestId('rail-session-cron-vps-onboarding-sch-evening')).toBeInTheDocument();

    // F-P2-4: Flows route hides titlebar flow dir pill, and shell errors still surface in dismissible alert
    fireEvent.click(screen.getByTestId('rail-workflows'));
    await screen.findByTestId('flow-workspace', undefined, { timeout: 5000 });
    await screen.findByTestId('flow-title');
    expect(screen.queryByTestId('titlebar-flow-dir-pill')).not.toBeInTheDocument();

    fireEvent.click(await screen.findByTestId('setup-inbox-trigger'));
    const setupPopover = await screen.findByTestId('setup-inbox-popover');
    fireEvent.click(within(setupPopover).getByTestId('setup-inbox-cta-cloudflare'));
    const shellErr = await screen.findByTestId('app-shell-error');
    expect(shellErr.textContent).toContain('Setup session unavailable');
    fireEvent.click(screen.getByTestId('app-shell-error-dismiss'));
    expect(screen.queryByTestId('app-shell-error')).not.toBeInTheDocument();
    unmount();

    // F-P1-9: SettingsWorkspace legacy import calls onRefreshHosts when hostsImported > 0
    vi.spyOn(SettingsApi, 'getDataDirInfo').mockResolvedValue({
      dataDir: '/data/routehelm',
      cacheDir: '/cache/routehelm',
      flowsDir: '/data/routehelm/flows',
      skillsDir: '/data/routehelm/skills',
      workspaceBinDir: '/data/routehelm/bin',
      workspaceRunsDir: '/data/routehelm/runs',
      webView2Dir: '/cache/routehelm/webview2',
      mode: 'standard',
      portable: false,
      needsConfirm: false,
      legacyDetected: true,
      legacyDir: '/legacy/routehelm',
    });
    vi.spyOn(SettingsApi, 'getManagedSingBoxStatus').mockResolvedValue({
      installed: true,
      path: '/bin/sing-box',
      expectedPath: '/bin/sing-box',
      source: 'managed',
      version: '1.14.2',
    });
    vi.spyOn(SettingsApi, 'importLegacyDataDir').mockResolvedValue({
      hostsImported: 2,
      credentialsImported: 1,
      credentialsLocked: 0,
      sanitizedHints: 0,
      warnings: [],
    });
    const onRefreshHosts = vi.fn();
    const settingsView = render(
      <SettingsWorkspace
        settings={defaultSettings()}
        activeTab="general"
        effectiveLocale="zh-CN"
        locales={[{ code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true }]}
        credentials={[]}
        onChangeTab={vi.fn()}
        onSettingsUpdated={vi.fn()}
        onRefreshVault={vi.fn()}
        onRefreshHosts={onRefreshHosts}
        onLocalesReloaded={vi.fn()}
      />,
    );
    fireEvent.click(await screen.findByTestId('settings-legacy-import-btn'));
    await waitFor(() => {
      expect(onRefreshHosts).toHaveBeenCalledTimes(1);
    });
    settingsView.unmount();
  });

  it('showcases multi-day collapsible exact-date groups in standalone AgentWorkspacePanel sidebar with strict ASCII mono', async () => {
    const now = new Date();
    const todayKey = formatLocalDateKey(now);
    const yesterdayKey = formatLocalDateKey(
      new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1),
    );

    const { container } = render(
      <AgentWorkspacePanel
        settings={defaultSettings()}
        locale="zh-CN"
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const sidebar = await screen.findByTestId('agent-session-sidebar');
    await within(sidebar).findByTestId('agent-sidebar-group-pinned');
    await within(sidebar).findByTestId('agent-sidebar-group-recent');
    await within(sidebar).findByTestId(`agent-sidebar-group-${todayKey}`);
    await within(sidebar).findByTestId(`agent-sidebar-group-${yesterdayKey}`);
    await within(sidebar).findByTestId('agent-sidebar-group-2026-11-28');
    expect(
      Number(within(sidebar).getByTestId('agent-date-group-count-recent').textContent),
    ).toBeLessThanOrEqual(3);
    expect(within(sidebar).getByTestId(`agent-date-group-divider-${todayKey}`)).toBeInTheDocument();

    const recentToggle = within(sidebar).getByTestId('agent-date-group-toggle-recent');
    expect(recentToggle).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(recentToggle);
    expect(recentToggle).toHaveAttribute('aria-expanded', 'false');
    expect(
      within(sidebar).queryByTestId('agent-recent-session-item-sess-demo-cron'),
    ).not.toBeInTheDocument();
    expect(
      within(sidebar).getByTestId('agent-sidebar-session-sess-demo-cron'),
    ).toBeInTheDocument();
    fireEvent.click(recentToggle);
    expect(recentToggle).toHaveAttribute('aria-expanded', 'true');

    const todayToggle = within(sidebar).getByTestId(`agent-date-group-toggle-${todayKey}`);
    expect(todayToggle).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(todayToggle);
    expect(todayToggle).toHaveAttribute('aria-expanded', 'false');
    expect(
      within(sidebar).queryByTestId('agent-sidebar-session-sess-demo-cron'),
    ).not.toBeInTheDocument();
    expect(
      within(sidebar).getByTestId(`agent-date-group-activity-${todayKey}`),
    ).toHaveAttribute('data-activity-kind', 'unread');

    fireEvent.click(todayToggle);
    expect(todayToggle).toHaveAttribute('aria-expanded', 'true');
    expect(
      within(sidebar).getByTestId('agent-sidebar-session-sess-demo-cron'),
    ).toBeInTheDocument();

    assertStrictAsciiMono(container);
  });
});
