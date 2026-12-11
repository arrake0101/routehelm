import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { AgentDrawer } from '@/features/agent/AgentDrawer';
import {
  COLLAPSED_DATE_GROUPS_STORAGE_KEY,
  MODEL_SELECTION_STORAGE_KEY,
  formatLocalDateKey,
} from '@/features/agent/agentSessionStore';
import { HitlApprovalCard } from '@/features/agent/HitlApprovalCard';
import { InlineVaultInputCard } from '@/features/agent/InlineVaultInputCard';
import { ToolTraceCollapsible } from '@/features/agent/ToolTraceCollapsible';
import { AgentApi, HostsApi, LogsApi, SettingsApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';

describe('Wave 3 Agent Drawer, HITL Matrix, Model Picker & History', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    window.localStorage.removeItem(COLLAPSED_DATE_GROUPS_STORAGE_KEY);
    // The persisted model choice is global state: leaking it between cases makes
    // later tests start on a previously selected model instead of the default.
    window.localStorage.removeItem(MODEL_SELECTION_STORAGE_KEY);
  });

  it('toggles via Ctrl+J, attaches context, runs HITL editable command & multi-host canary matrix, and checks mono ASCII invariant', { timeout: 15000 }, async () => {
    render(<App />);

    // Open drawer with Ctrl+J
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    const drawer = await screen.findByTestId('agent-drawer');
    expect(drawer).toBeInTheDocument();

    // Unread cron dot visible initially
    await screen.findByTestId('agent-cron-unread-dot');

    // Open Model Picker popover and filter configured local Magpie models
    fireEvent.click(screen.getByTestId('agent-model-picker-trigger'));
    const modelSearch = await screen.findByTestId('agent-model-search-input');
    fireEvent.change(modelSearch, { target: { value: 'qwen' } });
    const qwenOpt = await screen.findByTestId('agent-model-option-magpie-local-magpie/qwen3-32b');
    fireEvent.click(qwenOpt);

    // Attach 2 hosts via + Context popover
    fireEvent.click(screen.getByTestId('agent-add-context-btn'));
    fireEvent.click(await screen.findByRole('button', { name: /(?:Attach host|挂载主机) JP-Tokyo-01/i }));
    fireEvent.click(screen.getByTestId('agent-add-context-btn'));
    fireEvent.click(await screen.findByRole('button', { name: /(?:Attach host|挂载主机) SG-BGP-02/i }));

    // Send prompt triggering multi-host canary HITL
    const textarea = screen.getByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: 'Validate and restart sing-box canary' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));

    // Wait for tool trace & HITL card
    await screen.findByTestId('agent-tool-trace');
    const approveBtns = await screen.findAllByRole('button', { name: /Approve|批准执行/i });
    const approveBtn = approveBtns[0];

    // Edit command before approving
    const editBtn = await screen.findByRole('button', { name: /Edit Command|编辑命令/i });
    fireEvent.click(editBtn);
    const editInputs = await screen.findAllByRole('textbox', { name: /Edit Command|编辑命令/i });
    fireEvent.change(editInputs[0], { target: { value: 'sing-box check -c /etc/sing-box/config.json' } });

    // Stage 1 canary approve -> host 1 PASS, host 2 waiting_confirm
    fireEvent.click(approveBtn);
    await screen.findByText(/WAITING_CONFIRM/i);

    // Stage 2 approve remaining hosts
    const nextBtn = await screen.findByRole('button', { name: /Approve Remaining Hosts|批准继续其余主机/i });
    fireEvent.click(nextBtn);
    await waitFor(() => {
      expect(screen.queryByText(/WAITING_CONFIRM/i)).not.toBeInTheDocument();
    });

    // Every visible button in drawer must have non-empty accessible name & zero CJK in .mono/.rh-term
    const buttons = drawer.querySelectorAll('button');
    for (const btn of buttons) {
      const label = btn.getAttribute('aria-label') || btn.textContent?.trim() || '';
      expect(label.length).toBeGreaterThan(0);
    }
    const monoNodes = drawer.querySelectorAll('.mono, .rh-term, code, pre');
    for (const el of monoNodes) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });

  it('filters 4-category session history, supports pin/rename/export/delete, and preserves accessible controls', async () => {
    const onOpenSettings = vi.fn();
    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={onOpenSettings}
      />,
    );

    // Click capabilities badge -> opens in-place AgentCapabilitiesModal WITHOUT navigating away
    fireEvent.click(screen.getByTestId('agent-composer-caps-btn'));
    const capsModal = await screen.findByTestId('agent-capabilities-modal');
    expect(capsModal).toBeInTheDocument();
    expect(onOpenSettings).not.toHaveBeenCalled();

    // Clicking secondary settings link navigates to Agent Settings & closes modal
    fireEvent.click(screen.getByTestId('agent-caps-open-settings-link'));
    expect(onOpenSettings).toHaveBeenCalledTimes(1);

    // Switch to History view
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    await screen.findByTestId('agent-history-view');

    // Filter by cron_report -> shows seeded cron session
    fireEvent.click(screen.getByTestId('agent-history-cat-cron_report'));
    await screen.findByTestId('agent-history-card-sess-demo-cron');
    expect(screen.queryByTestId('agent-history-card-sess-demo-manual')).not.toBeInTheDocument();

    // Filter all & search "sing-box"
    fireEvent.click(screen.getByTestId('agent-history-cat-all'));
    fireEvent.change(screen.getByTestId('agent-history-search-input'), { target: { value: 'sing-box' } });
    await screen.findByTestId('agent-history-card-sess-demo-manual');

    // Export Markdown
    fireEvent.click(screen.getByTestId('agent-history-export-md'));
    await screen.findByTestId('agent-export-alert');

    // Return to chat
    fireEvent.click(screen.getByTestId('agent-history-back-btn'));
    await screen.findByTestId('agent-composer');
  });

  it('keeps SSE subscription stable across empty->sessionId transition, avoids fast-finish Stop lock & 404, and omits [non-ascii-redacted] in footer', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    const unsubMock = vi.fn();
    const subscribeSpy = vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return unsubMock;
    });

    let resolveSend!: (ack: { sessionId: string; runId: string; messageId: string }) => void;
    vi.spyOn(AgentApi, 'sendMessage').mockImplementation(
      () =>
        new Promise((res) => {
          resolveSend = res;
        }),
    );
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue({
      session: {
        id: 'sess-fast-1',
        title: 'Fast finish check',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        messageCount: 2,
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
      },
      messages: [
        {
          id: 'msg-u-1',
          sessionId: 'sess-fast-1',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: 'Run fast check' }],
          plainText: 'Run fast check',
          createdAt: new Date().toISOString(),
        },
        {
          id: 'msg-a-1',
          sessionId: 'sess-fast-1',
          seq: 2,
          role: 'assistant',
          parts: [{ type: 'text', text: 'Fast reply delivered cleanly.' }],
          plainText: 'Fast reply delivered cleanly.',
          providerId: 'magpie-local',
          modelId: 'magpie/qwen3-32b',
          latencyMs: 250,
          createdAt: new Date().toISOString(),
        },
      ],
    });

    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    expect(subscribeSpy).toHaveBeenCalledTimes(1);

    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: 'Run fast check' },
    });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));

    // Simulate backend fast-finish SSE events BEFORE sendMessage promise resolves!
    await act(async () => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-fast-1',
        runId: 'run-fast-1',
        messageId: 'msg-a-1',
        eventType: 'start',
      });
      streamHandler?.('agent:stream', {
        sessionId: 'sess-fast-1',
        runId: 'run-fast-1',
        messageId: 'msg-a-1',
        eventType: 'part',
        part: { type: 'text', text: 'Fast reply delivered cleanly.' },
      });
      // Empty messageId data-progress must NOT create phantom id="" assistant message
      streamHandler?.('agent:stream', {
        sessionId: 'sess-fast-1',
        runId: 'run-fast-1',
        messageId: '',
        eventType: 'part',
        part: { type: 'data-progress', label: 'parallel (1/2)', completed: 1, total: 2 },
      });
      streamHandler?.('agent:stream', {
        sessionId: 'sess-fast-1',
        runId: 'run-fast-1',
        messageId: 'msg-a-1',
        eventType: 'finish',
      });
    });

    // Now resolve transport.send() AFTER finish already arrived
    await act(async () => {
      resolveSend({ sessionId: 'sess-fast-1', runId: 'run-fast-1', messageId: 'msg-u-1' });
    });

    // Subscribe MUST NOT tear down / reconnect on '' -> sessionId transition
    expect(subscribeSpy).toHaveBeenCalledTimes(1);
    expect(unsubMock).not.toHaveBeenCalled();

    // Send button MUST NOT be stuck on Stop button
    await screen.findByTestId('agent-composer-send-btn');
    expect(screen.queryByTestId('agent-composer-stop-btn')).not.toBeInTheDocument();

    // No phantom empty-ID assistant bubble & no [non-ascii-redacted] in footer
    expect(screen.queryByTestId('agent-msg-assistant-')).not.toBeInTheDocument();
    const assistantBubble = await screen.findByTestId('agent-msg-assistant-msg-a-1');
    expect(assistantBubble.textContent).toContain('Fast reply delivered cleanly.');
    expect(assistantBubble.textContent).not.toContain('[non-ascii-redacted]');

    // Also verify handleStop handles 404 rejection cleanly without throwing
    let rejectAbort!: (e: Error) => void;
    vi.spyOn(AgentApi, 'stopRun').mockImplementation(
      () =>
        new Promise((_, rej) => {
          rejectAbort = rej;
        }),
    );
    vi.spyOn(AgentApi, 'sendMessage').mockResolvedValueOnce({
      sessionId: 'sess-fast-1',
      runId: 'run-slow-2',
      messageId: 'msg-u-2',
    });
    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: 'Slow turn' },
    });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    const stopBtn = await screen.findByTestId('agent-composer-stop-btn');
    fireEvent.click(stopBtn);
    await act(async () => {
      rejectAbort(new Error('404 agent run not found'));
    });
    await screen.findByTestId('agent-composer-send-btn');
  });

  it('stays in History view across category/search filters after contextSeed, supports Archived view + unarchive, and localizes zh-CN labels', async () => {
    const seed = {
      nonce: 101,
      hostIds: ['jp-tokyo-01'],
      contextRefs: [],
      prompt: 'Check Tokyo host',
    };
    const listHostsSpy = vi.spyOn(HostsApi, 'list');

    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        contextSeed={seed}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    await screen.findByTestId('agent-context-capsule-host:jp-tokyo-01');
    const hostCallsAfterOpen = listHostsSpy.mock.calls.length;

    // Switch to History view
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const histView = await screen.findByTestId('agent-history-view');
    expect(histView.textContent).not.toContain('Today');
    expect(histView.textContent).not.toContain('Earlier');
    expect(histView.textContent).not.toContain('msgs');
    expect(histView.textContent).not.toContain('NEW');

    // Click category filter & type search -> MUST stay in History view & NOT re-call HostsApi.list
    fireEvent.click(screen.getByTestId('agent-history-cat-cron_report'));
    await screen.findByTestId('agent-history-card-sess-demo-cron');
    expect(screen.getByTestId('agent-history-view')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('agent-history-cat-all'));
    fireEvent.change(screen.getByTestId('agent-history-search-input'), {
      target: { value: 'sing-box' },
    });
    await screen.findByTestId('agent-history-card-sess-demo-manual');
    expect(screen.getByTestId('agent-history-view')).toBeInTheDocument();
    expect(listHostsSpy.mock.calls.length).toBe(hostCallsAfterOpen);

    // Clear search, archive sess-demo-manual, view in Archived filter, then unarchive
    fireEvent.change(screen.getByTestId('agent-history-search-input'), { target: { value: '' } });
    fireEvent.click(await screen.findByTestId('agent-history-archive-sess-demo-manual'));
    await waitFor(() => {
      expect(screen.queryByTestId('agent-history-card-sess-demo-manual')).not.toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('agent-history-cat-archived'));
    await screen.findByTestId('agent-history-card-sess-demo-manual');
    fireEvent.click(screen.getByTestId('agent-history-archive-sess-demo-manual'));
    await waitFor(() => {
      expect(screen.queryByTestId('agent-history-card-sess-demo-manual')).not.toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('agent-history-cat-all'));
    await screen.findByTestId('agent-history-card-sess-demo-manual');
  });

  it('resets History view back to Chat view when drawer closes and reopens', async () => {
    const props = {
      settings: defaultSettings(),
      locale: 'en-US',
      onClose: vi.fn(),
      onOpenAgentSettings: vi.fn(),
    };
    const { rerender } = render(<AgentDrawer open={true} {...props} />);
    fireEvent.click(await screen.findByTestId('agent-history-toggle-btn'));
    await screen.findByTestId('agent-history-view');

    rerender(<AgentDrawer open={false} {...props} />);
    rerender(<AgentDrawer open={true} {...props} />);
    await screen.findByTestId('agent-model-picker-trigger');
    expect(screen.queryByTestId('agent-history-view')).not.toBeInTheDocument();
  });

  it('syncs selected model with routing.primary on settings load, flags unconfigured catalog models, and retries without duplicating user bubble', async () => {
    const baseSettings = defaultSettings();
    const updatedSettings = defaultSettings();
    updatedSettings.agent.providers['opencode-go'] = {
      kind: 'opencode-go',
      endpoint: 'https://opencode.ai/zen/v1',
      secretRef: 'vault://providers/ocgo',
      enabled: true,
      priority: 1,
      models: ['glm-5'],
    };
    updatedSettings.agent.routing.primary = 'opencode-go';

    const sendSpy = vi.spyOn(AgentApi, 'sendMessage');
    const rewindSpy = vi.spyOn(AgentApi, 'rewindSession');
    const onOpenSettings = vi.fn();

    const { rerender } = render(
      <AgentDrawer
        open={true}
        settings={baseSettings}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={onOpenSettings}
      />,
    );

    expect(screen.getByTestId('agent-model-picker-trigger').textContent).toContain('magpie-default');

    // Hydrate persisted settings with opencode-go primary
    rerender(
      <AgentDrawer
        open={true}
        settings={updatedSettings}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={onOpenSettings}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('agent-model-picker-trigger').textContent).toContain('glm-5');
    });

    // Send prompt without manual model override -> omits providerId so backend fallbackRoute & failover remain active
    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: 'Check route' },
    });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(1);
    });
    expect(sendSpy.mock.calls[0][0].providerId).toBeUndefined();
    expect(sendSpy.mock.calls[0][0].modelId).toBeUndefined();

    // Wait for assistant bubble then click Rewind & Edit -> truncates turn & moves prompt back into composer (and Fork remains available)
    const rewindBtns = await screen.findAllByTestId(/^agent-msg-rewind-/);
    const forkBtns = screen.getAllByTestId(/^agent-msg-fork-/);
    expect(forkBtns.length).toBeGreaterThan(0);
    const userCountBefore = screen.getAllByTestId(/^agent-msg-user-/).length;
    fireEvent.click(rewindBtns[rewindBtns.length - 1]);
    await waitFor(() => {
      expect(rewindSpy).toHaveBeenCalledTimes(1);
    });
    const composerTa = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    await waitFor(() => {
      expect(composerTa.value).toBe('Check route');
    });
    expect(screen.queryAllByTestId(/^agent-msg-user-/).length).toBe(userCountBefore - 1);

    // Resend edited prompt cleanly without duplicating the rewound user turn
    fireEvent.change(composerTa, { target: { value: 'Check route v2' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(2);
    });
    expect(sendSpy.mock.calls[1][0].prompt).toBe('Check route v2');
    await waitFor(() => {
      expect(screen.getAllByTestId(/^agent-msg-user-/).length).toBe(userCountBefore);
    });

    // ModelPickerPopover shows ONLY configured/enabled providers (zero unconfigured models.dev dump) and footer links to Settings
    fireEvent.click(screen.getByTestId('agent-model-picker-trigger'));
    expect(await screen.findByTestId('agent-model-option-opencode-go-glm-5')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-model-option-deepseek-deepseek-chat')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-model-picker-trigger').textContent).toContain('glm-5');
    const cfgBtn = await screen.findByTestId('agent-model-configure-settings-btn');
    fireEvent.click(cfgBtn);
    expect(onOpenSettings).toHaveBeenCalled();
  });

  it('opens HitlDiffModal from Composer Autonomy change on Hosts route and renders row.error when logExcerpt is whitespace', async () => {
    render(<App initialRoute="hosts" />);

    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    await screen.findByTestId('agent-drawer');

    // Switch Composer Autonomy from default smart -> auto_ops while still on Hosts route
    const autonomyTrigger = screen.getByTestId('agent-composer-autonomy-select');
    fireEvent.click(autonomyTrigger);
    const autoOpsOpt = await screen.findByRole('option', { name: /自动运维|Auto Ops/i });
    fireEvent.pointerDown(autoOpsOpt);
    fireEvent.mouseDown(autoOpsOpt);
    fireEvent.pointerUp(autoOpsOpt);
    fireEvent.mouseUp(autoOpsOpt);
    fireEvent.click(autoOpsOpt);

    const modal = await screen.findByTestId('hitl-diff-modal');
    expect(modal).toBeInTheDocument();
    expect(modal.textContent).toContain('agent.autonomy');
    fireEvent.click(screen.getByTestId('hitl-reject-btn'));

    // HitlApprovalCard renders localized strategy/failPolicy in zh-CN and displays row.error when logExcerpt is "\n"
    render(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-err-1',
          approvalKind: 'workflow_multihost',
          approvalStatus: 'completed',
          summary: 'Multi-host check',
          command: 'systemctl status sing-box',
          mode: 'canary',
          failPolicy: 'stop_on_error',
          matrix: [
            {
              hostId: 'jp-tokyo-01',
              hostName: '东京节点',
              status: 'fail',
              exitCode: -1,
              durationMs: 120,
              logExcerpt: '\n',
              error: 'start ssh command: EOF',
            },
          ],
        }}
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const card = screen.getByTestId('agent-hitl-card-hitl-err-1');
    expect(card.textContent).toContain('先单机试跑');
    expect(card.textContent).toContain('单台报错即停');
    expect(card.textContent).not.toContain('stop_on_error');

    fireEvent.click(screen.getByRole('button', { name: /展开\/收起节点日志 东京节点/i }));
    await screen.findByText(/start ssh command: EOF/);
  });

  it('does not latch an idle new-chat drawer onto background cron_report SSE streams', async () => {
    let streamHandler: ((ev: string, data: unknown) => void) | null = null;
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      streamHandler = cb;
      return () => {};
    });
    const getSessionSpy = vi.spyOn(AgentApi, 'getSession');

    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    await screen.findByTestId('agent-composer');

    // Background cron_report fires while drawer is idle in new-chat state (curSid === '')
    await act(async () => {
      streamHandler?.('agent:stream', {
        sessionId: 'sess-cron-bg-99',
        runId: 'run-cron-bg-99',
        messageId: 'msg-cron-bg-99',
        eventType: 'start',
      });
      streamHandler?.('agent:stream', {
        sessionId: 'sess-cron-bg-99',
        runId: 'run-cron-bg-99',
        messageId: 'msg-cron-bg-99',
        eventType: 'part',
        part: { type: 'text', text: 'Background cron patrol output' },
      });
      streamHandler?.('agent:stream', {
        sessionId: 'sess-cron-bg-99',
        runId: 'run-cron-bg-99',
        messageId: 'msg-cron-bg-99',
        eventType: 'finish',
      });
    });

    expect(screen.queryByTestId('agent-msg-assistant-msg-cron-bg-99')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-composer-stop-btn')).not.toBeInTheDocument();
    expect(getSessionSpy).not.toHaveBeenCalledWith('sess-cron-bg-99');
  });

  it('surfaces expired HITL token errors visibly in hoisted HitlDiffModal and App banner instead of silent catch', async () => {
    vi.spyOn(SettingsApi, 'approvePatch').mockRejectedValueOnce(new Error('HITL token expired'));
    vi.spyOn(SettingsApi, 'rejectPatch').mockRejectedValueOnce(new Error('HITL token already expired'));

    render(<App initialRoute="hosts" />);

    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    await screen.findByTestId('agent-drawer');

    const autonomyTrigger = screen.getByTestId('agent-composer-autonomy-select');
    fireEvent.click(autonomyTrigger);
    const autoOpsOpt = await screen.findByRole('option', { name: /自动运维|Auto Ops/i });
    fireEvent.pointerDown(autoOpsOpt);
    fireEvent.mouseDown(autoOpsOpt);
    fireEvent.pointerUp(autoOpsOpt);
    fireEvent.mouseUp(autoOpsOpt);
    fireEvent.click(autoOpsOpt);

    await screen.findByTestId('hitl-diff-modal');

    // Approve fails -> error surfaced inside modal
    fireEvent.click(screen.getByTestId('hitl-approve-btn'));
    const modalErr = await screen.findByTestId('hitl-diff-error');
    expect(modalErr.textContent).toContain('HITL token expired');

    // Reject fails -> stale modal closes and error banner appears in App
    fireEvent.click(screen.getByTestId('hitl-reject-btn'));
    const appErr = await screen.findByTestId('app-hitl-error');
    expect(appErr.textContent).toContain('HITL token already expired');
    expect(screen.queryByTestId('hitl-diff-modal')).not.toBeInTheDocument();
  });

  it('renders visible validationErr on HitlApprovalCard when onApprove, onReject, or onRetryHost rejects for settings_patch, sftp_transfer, and workflow_multihost', async () => {
    const cases = [
      {
        label: 'settings_patch',
        part: {
          type: 'approval-request' as const,
          approvalId: 'hitl-settings-err-1',
          approvalKind: 'settings_patch' as const,
          approvalStatus: 'pending' as const,
          summary: 'HITL approval required for: updater.channel',
          risk: 'high' as const,
          diffCard: {
            token: 'hitl_test_token',
            expiresAt: '2026-11-28T12:00:00Z',
            summary: 'HITL approval required for: updater.channel',
            diffs: [{ path: 'updater.channel', oldValue: 'stable', newValue: 'beta', risk: 'high' as const }],
            unifiedDiff:
              '--- settings.json (current)\n+++ settings.json (proposed)\n@@ updater.channel (high) @@\n- updater.channel: "stable"\n+ updater.channel: "beta"\n',
          },
        },
        approveErr: 'invalid or expired HITL approval token',
        rejectErr: 'reject settings_patch failed: db locked',
      },
      {
        label: 'sftp_transfer',
        part: {
          type: 'approval-request' as const,
          approvalId: 'hitl-sftp-err-1',
          approvalKind: 'sftp_transfer' as const,
          approvalStatus: 'pending' as const,
          summary: 'SFTP write /etc/readonly/config.json on jp-tokyo-01',
          risk: 'high' as const,
          remotePath: '/etc/readonly/config.json',
          hostIds: ['jp-tokyo-01'],
        },
        approveErr: 'sftp write /etc/readonly/config.json: permission denied',
        rejectErr: 'reject sftp_transfer failed: session missing',
      },
    ];

    for (const tc of cases) {
      const onApprove = vi
        .fn()
        .mockRejectedValueOnce(new Error(tc.approveErr))
        .mockResolvedValueOnce(undefined);
      const onReject = vi.fn().mockRejectedValueOnce(new Error(tc.rejectErr));

      const { unmount } = render(
        <HitlApprovalCard
          locale="zh-CN"
          part={tc.part}
          onApprove={onApprove}
          onReject={onReject}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />,
      );

      const card = screen.getByTestId(`agent-hitl-card-${tc.part.approvalId}`);

      // 1. onApprove rejection renders visible alert inside the non-SSH HITL card
      fireEvent.click(screen.getByTestId(`agent-hitl-approve-btn-${tc.part.approvalId}`));
      const approveAlert = await within(card).findByRole('alert');
      expect(approveAlert.textContent).toContain(tc.approveErr);
      expect(onApprove).toHaveBeenCalledWith(tc.part.approvalId, undefined, undefined, undefined);

      // 2. onReject rejection renders visible alert inside the non-SSH HITL card
      fireEvent.click(screen.getByTestId(`agent-hitl-reject-btn-${tc.part.approvalId}`));
      const rejectAlert = await within(card).findByRole('alert');
      expect(rejectAlert.textContent).toContain(tc.rejectErr);
      expect(onReject).toHaveBeenCalledWith(tc.part.approvalId);

      // 3. Subsequent successful approve clears stale validationErr
      fireEvent.click(screen.getByTestId(`agent-hitl-approve-btn-${tc.part.approvalId}`));
      await waitFor(() => {
        expect(within(card).queryByRole('alert')).not.toBeInTheDocument();
      });

      unmount();
    }

    // Also verify onRetryHost failure renders visible alert on workflow_multihost
    const onRetryHost = vi.fn().mockRejectedValueOnce(new Error('retry host failed: timeout'));
    render(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-mh-retry-err',
          approvalKind: 'workflow_multihost',
          approvalStatus: 'completed',
          summary: 'Multi-host restart',
          command: 'systemctl restart sing-box',
          matrix: [
            {
              hostId: 'sg-bgp-02',
              hostName: 'SG-BGP-02',
              status: 'fail',
              exitCode: 1,
              durationMs: 250,
            },
          ],
        }}
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={onRetryHost}
      />,
    );

    const mhCard = screen.getByTestId('agent-hitl-card-hitl-mh-retry-err');
    fireEvent.click(screen.getByTestId('agent-hitl-retry-host-sg-bgp-02'));
    const retryAlert = await within(mhCard).findByRole('alert');
    expect(retryAlert.textContent).toContain('retry host failed: timeout');
    expect(onRetryHost).toHaveBeenCalledWith('hitl-mh-retry-err', 'sg-bgp-02');
  });

  it('disables editCommand, Textarea, and Select triggers while HITL approve/reject is in flight (M3 Advisory 2)', async () => {
    let resolveApprove!: () => void;
    const onApprove = vi.fn().mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          resolveApprove = resolve;
        }),
    );

    render(
      <HitlApprovalCard
        locale="zh-CN"
        part={{
          type: 'approval-request',
          approvalId: 'hitl-busy-1',
          approvalKind: 'workflow_multihost',
          approvalStatus: 'pending',
          summary: 'Multi-host restart',
          command: 'systemctl restart sing-box',
          mode: 'canary',
          failPolicy: 'stop_on_error',
          hostIds: ['jp-tokyo-01', 'sg-bgp-02'],
        }}
        onApprove={onApprove}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );

    const card = screen.getByTestId('agent-hitl-card-hitl-busy-1');
    const editBtn = within(card).getByRole('button', { name: /Edit Command|编辑命令/i });
    fireEvent.click(editBtn);

    const textarea = within(card).getByRole('textbox', { name: /Edit Command|编辑命令/i });
    const modeSelectTrigger = within(card).getByRole('combobox', {
      name: /^(Execution Mode|执行模式|策略)$/i,
    });
    const failSelectTrigger = within(card).getByRole('combobox', { name: /Failure Policy|失败策略/i });

    expect(textarea).not.toBeDisabled();
    expect(modeSelectTrigger).not.toBeDisabled();
    expect(failSelectTrigger).not.toBeDisabled();

    fireEvent.click(screen.getByTestId('agent-hitl-approve-btn-hitl-busy-1'));

    await waitFor(() => {
      expect(textarea).toBeDisabled();
      expect(modeSelectTrigger).toBeDisabled();
      expect(failSelectTrigger).toBeDisabled();
      expect(within(card).getByTestId('agent-hitl-edit-btn-hitl-busy-1')).toBeDisabled();
    });

    await act(async () => {
      resolveApprove();
    });

    await waitFor(() => {
      expect(within(card).queryByTestId('agent-hitl-edit-input-hitl-busy-1')).not.toBeInTheDocument();
      expect(modeSelectTrigger).not.toBeDisabled();
      expect(failSelectTrigger).not.toBeDisabled();
      expect(within(card).getByTestId('agent-hitl-edit-btn-hitl-busy-1')).not.toBeDisabled();
    });
  });

  it('ignores stale transport.send ack after switching session or clicking New Chat and catches fork/export errors', async () => {
    let resolveFirstSend!: (ack: { sessionId: string; runId: string; messageId: string }) => void;
    const sendMock = vi
      .fn()
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveFirstSend = resolve;
        }),
      );
    vi.spyOn(AgentApi, 'sendMessage').mockImplementation(sendMock);
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([
      {
        id: 'sess-existing',
        title: 'Existing Session',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-11-28T00:00:00Z',
        updatedAt: '2026-11-28T00:00:00Z',
        messageCount: 1,
      },
    ]);
    vi.spyOn(AgentApi, 'getSession').mockResolvedValue({
      session: {
        id: 'sess-existing',
        title: 'Existing Session',
        category: 'manual',
        pinned: false,
        archived: false,
        unread: false,
        hostIds: [],
        createdAt: '2026-11-28T00:00:00Z',
        updatedAt: '2026-11-28T00:00:00Z',
        messageCount: 1,
      },
      messages: [
        {
          id: 'm-existing',
          sessionId: 'sess-existing',
          seq: 1,
          role: 'user',
          parts: [{ type: 'text', text: 'Existing prompt' }],
          plainText: 'Existing prompt',
          createdAt: '2026-11-28T00:00:00Z',
        },
      ],
    });
    vi.spyOn(AgentApi, 'exportSession').mockRejectedValue(new Error('export failed safely'));

    render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="en-US"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const textarea = await screen.findByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: 'Stale outbound message' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));

    // Immediately click New Chat while send #1 is still pending
    fireEvent.click(screen.getByTestId('agent-new-chat-btn'));

    // Now resolve stale send #1 targeting old session
    await act(async () => {
      resolveFirstSend({ sessionId: 'sess-zombie', runId: 'run-zombie', messageId: 'msg-zombie' });
    });

    // Must NOT hijack active new chat or enter streaming Stop lock
    expect(screen.queryByTestId('agent-composer-stop-btn')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-composer-send-btn')).toBeInTheDocument();

    // Switch to history, trigger failing export -> return to chat -> streamError alert rendered cleanly
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const exportBtn = await screen.findByTestId('agent-history-export-md');
    fireEvent.click(exportBtn);
    await waitFor(() => expect(AgentApi.exportSession).toHaveBeenCalled());
    fireEvent.click(screen.getByTestId('agent-history-back-btn'));
    await waitFor(() => {
      expect(screen.queryByText(/export failed safely/)).toBeInTheDocument();
    });
  });

  it('supports Wave 6 UX: in-place Capabilities modal on Hosts route, live @ mention autocomplete, IME composing Enter guard, quick prompts, and safe Markdown', async () => {
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage');
    const { container } = render(<App initialRoute="hosts" />);
    await screen.findByTestId('host-workbench');

    // Open Agent drawer via Ctrl+J -> quick prompts & focused host capsule visible
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    await screen.findByTestId('agent-drawer');
    await screen.findByTestId('agent-quick-prompts');

    // Capabilities button shows dynamic 11/13 and opens in-place modal WITHOUT navigating away from host-workbench
    expect(screen.getByTestId('agent-composer-caps-btn').textContent).toContain('11/13');
    fireEvent.click(screen.getByTestId('agent-composer-caps-btn'));
    const capsModal = await screen.findByTestId('agent-capabilities-modal');
    expect(capsModal).toBeInTheDocument();
    expect(screen.getByTestId('agent-caps-modal-count').textContent).toBe('11/13');
    expect(screen.getByTestId('agent-caps-modal-switch-vpsManage')).toBeInTheDocument();
    expect(screen.getByTestId('agent-caps-modal-switch-vaultInput')).toBeInTheDocument();
    expect(screen.getByTestId('agent-caps-modal-switch-apiConnectors')).toBeInTheDocument();
    expect(screen.getByTestId('agent-caps-modal-switch-subscriptionRead')).toBeInTheDocument();
    expect(screen.getByTestId('agent-caps-modal-switch-subscriptionManage')).toBeInTheDocument();
    expect(screen.getByTestId('agent-caps-manual-optin-apiConnectors')).toBeInTheDocument();
    expect(screen.getByTestId('host-workbench')).toBeInTheDocument();

    // Toggling sftpTransfer inside modal closes caps modal cleanly (single backdrop) & triggers HITL Diff modal
    fireEvent.click(screen.getByTestId('agent-caps-modal-switch-sftpTransfer'));
    await screen.findByTestId('hitl-diff-modal');
    expect(screen.queryByTestId('agent-capabilities-modal')).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId('hitl-reject-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('hitl-diff-modal')).not.toBeInTheDocument();
    });

    // Live @ mention autocomplete opens directly after CJK characters (e.g. "检查@settings") and attaches capsule cleanly
    const textarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    textarea.focus();
    fireEvent.change(textarea, { target: { value: '检查@settings', selectionStart: 11 } });
    const mentionPop = await screen.findByTestId('agent-mention-popover');
    expect(mentionPop).toBeInTheDocument();
    fireEvent.keyDown(textarea, { key: 'Enter' });
    await screen.findByTestId('agent-context-capsule-settings.json');
    expect(textarea.value.trim()).toBe('检查');

    // IME composing Enter MUST NOT trigger send
    const imeEv = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true });
    Object.defineProperty(imeEv, 'isComposing', { value: true });
    textarea.dispatchEvent(imeEv);
    expect(sendSpy).not.toHaveBeenCalled();

    // Quick prompt fills composer draft
    fireEvent.click(screen.getByTestId('agent-quick-prompt-0'));
    expect(textarea.value.length).toBeGreaterThan(4);

    // Zero CJK in monospace elements across drawer
    const monoNodes = container.querySelectorAll('.mono, .rh-term, code, pre');
    for (const el of monoNodes) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });

  it('renders InlineVaultInputCard inside blocked Agent turn, submits/wipes secret, handles cancel, and resumes streamed reply', async () => {
    const subscribers: Array<(ev: string, data: unknown) => void> = [];
    const realSubscribe = LogsApi.subscribe.bind(LogsApi);
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((handler) => {
      subscribers.push(handler);
      return realSubscribe(handler);
    });
    vi.spyOn(AgentApi, 'sendMessage').mockResolvedValue({
      sessionId: 'sess-vault-1',
      runId: 'run-vault-1',
      messageId: 'msg-u-vault-1',
    });
    const resolveSpy = vi.spyOn(AgentApi, 'resolveSecretInput').mockImplementation(async (sid, reqId, payload) => {
      if (payload.action === 'cancel') {
        return {
          requestId: reqId,
          runId: 'run-vault-1',
          sessionId: sid,
          kind: 'host_credential_update',
          status: 'cancelled',
          label: 'Rotate SSH Password',
          vaultPrefix: 'vault://ssh/',
          allowExisting: true,
        };
      }
      return {
        requestId: reqId,
        runId: 'run-vault-1',
        sessionId: sid,
        kind: 'host_create',
        status: 'completed',
        label: 'HK-New-01',
        vaultPrefix: 'vault://ssh/',
        allowExisting: true,
        vaultRef: 'vault://ssh/hk-new-01',
        hostId: 'hk-new-01',
      };
    });

    const { container } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        credentials={[
          {
            ref: 'vault://ssh/demo_jp01',
            label: 'JP-Tokyo-01 SSH Key',
            kind: 'ssh_private_key',
            hint: 'PEM:OPENSSH',
            keyVersion: 1,
            refCount: 1,
            createdAt: '2026-11-27T12:00:00Z',
            updatedAt: '2026-11-27T12:00:00Z',
          },
        ]}
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    const textarea = await screen.findByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: '帮我添加主机 45.207.153.189:51350' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => expect(AgentApi.sendMessage).toHaveBeenCalledTimes(1));

    // Agent blocks and streams an inline secret-input-request part
    await act(async () => {
      for (const h of subscribers) {
        h('agent:stream', {
          sessionId: 'sess-vault-1',
          runId: 'run-vault-1',
          messageId: 'msg-a-vault-1',
          eventType: 'start',
        });
        h('agent:stream', {
          sessionId: 'sess-vault-1',
          runId: 'run-vault-1',
          messageId: 'msg-a-vault-1',
          eventType: 'part',
          part: {
            type: 'secret-input-request',
            secretPrompt: {
              requestId: 'sec-req-1',
              runId: 'run-vault-1',
              sessionId: 'sess-vault-1',
              kind: 'host_create',
              status: 'awaiting_secret_input',
              label: 'HK-New-01',
              vaultPrefix: 'vault://ssh/',
              allowExisting: true,
              hostDraft: {
                name: 'HK-New-01',
                host: '45.207.153.189',
                port: 51350,
                username: 'root',
                expireDate: '2026-12-10',
                monthlyBwGb: 9999,
              },
            },
          },
        });
      }
    });

    const card = await screen.findByTestId('inline-vault-card-sec-req-1');
    expect(screen.getByTestId('inline-vault-shield-sec-req-1').textContent).toContain('AI 永远不可见明文');
    expect(screen.getByTestId('inline-vault-mode-sec-req-1').textContent).toContain('SSH 密码');
    expect(screen.getByTestId('inline-vault-mode-sec-req-1').textContent).not.toContain('ssh_password');
    expect(screen.getByTestId('agent-awaiting-secret-banner')).toBeInTheDocument();

    // Strict ASCII in .mono elements inside inline card
    for (const el of card.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    const secretPw = 'InlineVault#Pass!2026';
    fireEvent.change(screen.getByTestId('inline-vault-secret-sec-req-1'), {
      target: { value: secretPw },
    });
    fireEvent.click(screen.getByTestId('inline-vault-submit-sec-req-1'));

    await waitFor(() => {
      expect(resolveSpy).toHaveBeenCalledWith(
        'sess-vault-1',
        'sec-req-1',
        expect.objectContaining({
          action: 'submit',
          credMode: 'ssh_password',
          secret: secretPw,
          hostDraft: expect.objectContaining({
            name: 'HK-New-01',
            host: '45.207.153.189',
            port: 51350,
          }),
        }),
      );
    });

    // Card collapses to compact locked strip & plaintext secret is wiped from DOM
    const doneStrip = await screen.findByTestId('inline-vault-completed-sec-req-1');
    expect(doneStrip.textContent).toContain('vault://ssh/hk-new-01');
    expect(container.textContent).not.toContain(secretPw);

    // Resumed streamed reply renders smoothly right after the card
    await act(async () => {
      for (const h of subscribers) {
        h('agent:stream', {
          sessionId: 'sess-vault-1',
          runId: 'run-vault-1',
          messageId: 'msg-a-vault-1',
          eventType: 'part',
          part: { type: 'text', text: '已安全创建主机 HK-New-01 并触发后台探测。' },
        });
      }
    });
    expect(await screen.findByText(/已安全创建主机 HK-New-01/)).toBeInTheDocument();

    // Also test a generic/rotate card cancel path via agent:secret_prompt event
    await act(async () => {
      for (const h of subscribers) {
        h('agent:secret_prompt', {
          requestId: 'sec-req-cancel',
          runId: 'run-vault-1',
          sessionId: 'sess-vault-1',
          kind: 'host_credential_update',
          status: 'awaiting_secret_input',
          label: 'Rotate SSH Password',
          vaultPrefix: 'vault://ssh/',
          allowExisting: true,
          hostDraft: { hostId: 'jp-tokyo-01', hostName: 'JP-Tokyo-01', host: '203.0.113.42', port: 22, username: 'root' },
        });
      }
    });
    await screen.findByTestId('inline-vault-card-sec-req-cancel');
    fireEvent.click(screen.getByTestId('inline-vault-cancel-sec-req-cancel'));
    await screen.findByTestId('inline-vault-cancelled-sec-req-cancel');
    expect(resolveSpy).toHaveBeenCalledWith('sess-vault-1', 'sec-req-cancel', { action: 'cancel' });

    // ToolTraceCollapsible renders Vault stored badge cleanly for created/stored tool results
    const trace = render(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        toolCalls={[
          { type: 'tool-call', toolCallId: 'tc-cred-2', toolName: 'vps_create_host', status: 'ok', durationMs: 240 },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'tc-cred-2',
            toolName: 'vps_create_host',
            result: {
              status: 'created',
              hostId: 'hk-new-02',
              name: 'HK-New-02',
              credRef: 'vault://ssh/hk-new-02',
              vaultStored: true,
            },
          },
        ]}
      />,
    );
    // Completed trace defaults collapsed; clicking trigger reveals Vault stored badge row
    const vaultTraceTrigger = within(trace.container).getByTestId('agent-tool-trace-trigger');
    expect(vaultTraceTrigger).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(vaultTraceTrigger);
    expect(within(trace.container).getByTestId('agent-trace-vault-created-row').textContent).toContain('vault://ssh/hk-new-02');
    for (const el of trace.container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });

  it('replaces header compact button with inline Edit Conversation Title, handles Enter/Escape/Save, and live-syncs agent:session_updated', async () => {
    const subscribers: Array<(ev: string, data: unknown) => void> = [];
    const realSubscribe = LogsApi.subscribe.bind(LogsApi);
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((handler) => {
      subscribers.push(handler);
      return realSubscribe(handler);
    });
    const renameSpy = vi.spyOn(AgentApi, 'renameSession');

    const { container } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    // 1. Old compact header button is removed; rename button is disabled before a session is active
    expect(screen.queryByTestId('agent-chat-compact-btn')).not.toBeInTheDocument();
    const renameBtn = await screen.findByTestId('agent-rename-session-btn');
    expect(renameBtn).toBeDisabled();

    // Open History and select an existing seeded session
    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const openBtns = await screen.findAllByRole('button', { name: /打开会话|Open session/i });
    fireEvent.click(openBtns[0]);
    await waitFor(() => {
      expect(screen.getByTestId('agent-rename-session-btn')).not.toBeDisabled();
    });

    // 2. Click Edit Title -> Escape cancels cleanly without RPC
    fireEvent.click(screen.getByTestId('agent-rename-session-btn'));
    const inputEsc = (await screen.findByTestId('agent-session-title-input')) as HTMLInputElement;
    fireEvent.change(inputEsc, { target: { value: 'Unsaved Draft Title' } });
    fireEvent.keyDown(inputEsc, { key: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('agent-session-title-input')).not.toBeInTheDocument();
    });
    expect(renameSpy).not.toHaveBeenCalled();

    // 3. Click Edit Title -> Enter saves via AgentApi.renameSession and updates header + History
    fireEvent.click(screen.getByTestId('agent-rename-session-btn'));
    const inputEnter = (await screen.findByTestId('agent-session-title-input')) as HTMLInputElement;
    fireEvent.change(inputEnter, { target: { value: '  东京节点延迟排查  ' } });
    fireEvent.keyDown(inputEnter, { key: 'Enter' });

    await waitFor(() => {
      expect(renameSpy).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('agent-drawer-title').textContent).toBe('东京节点延迟排查');
    });
    const activeSid = renameSpy.mock.calls[0][0];

    // 4. Double-click title + click Save button (zero blur-vs-click race)
    fireEvent.doubleClick(screen.getByTestId('agent-drawer-title'));
    const inputDbl = (await screen.findByTestId('agent-session-title-input')) as HTMLInputElement;
    fireEvent.change(inputDbl, { target: { value: 'Tokyo Latency Audit' } });
    const saveBtn = screen.getByTestId('agent-rename-save-btn');
    fireEvent.mouseDown(saveBtn);
    fireEvent.click(saveBtn);

    await waitFor(() => {
      expect(renameSpy).toHaveBeenCalledTimes(2);
      expect(screen.getByTestId('agent-drawer-title').textContent).toBe('Tokyo Latency Audit');
    });

    // 5. Live agent:session_updated from model session_rename updates header immediately
    await act(async () => {
      for (const h of subscribers) {
        h('agent:session_updated', {
          sessionId: activeSid,
          title: '新加坡 sing-box 巡检',
          updatedAt: new Date().toISOString(),
          source: 'agent',
        });
      }
    });
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer-title').textContent).toBe('新加坡 sing-box 巡检');
    });

    // Zero CJK in .mono elements across drawer
    for (const el of container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    // 6. ToolTraceCollapsible renders session_rename cleanly without putting CJK in .mono
    const trace = render(
      <ToolTraceCollapsible
        locale="zh-CN"
        isOlderTurn={false}
        toolCalls={[
          { type: 'tool-call', toolCallId: 'tc-ren-1', toolName: 'session_rename', status: 'ok', durationMs: 40 },
        ]}
        toolResults={[
          {
            type: 'tool-result',
            toolCallId: 'tc-ren-1',
            toolName: 'session_rename',
            result: { status: 'renamed', sessionId: activeSid, title: '新加坡 sing-box 巡检' },
          },
        ]}
      />,
    );
    const renameTraceTrigger = within(trace.container).getByTestId('agent-tool-trace-trigger');
    expect(renameTraceTrigger).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(renameTraceTrigger);
    expect(within(trace.container).getByTestId('agent-trace-session-renamed-row').textContent).toContain('新加坡 sing-box 巡检');
    for (const el of trace.container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });

  it('renders Batch 8 connector_secret InlineVaultInputCard, structured connector HITL cards, and connector/ephemeral ToolTrace rows with zero CJK in .mono', async () => {
    const onResolve = vi.fn().mockResolvedValue(undefined);
    const { container: cardContainer } = render(
      <>
        <InlineVaultInputCard
          locale="zh-CN"
          credentials={[]}
          prompt={{
            requestId: 'conn-sec-1',
            runId: 'run-conn-1',
            sessionId: 'sess-conn-1',
            kind: 'connector_secret',
            status: 'awaiting_secret_input',
            label: '独角鲸云 Narwhal',
            vaultPrefix: 'vault://connector/',
            allowExisting: true,
            connectorDraft: {
              connectorId: 'narwhal',
              name: '独角鲸云 Narwhal',
              baseUrl: 'https://api.narwhal.test/v2',
              allowedHosts: ['api.narwhal.test'],
              authType: 'bearer',
              authDescription: '使用 X-API-Key Header 传入密钥',
            },
          }}
          onResolve={onResolve}
        />

        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-conn-reg',
            approvalKind: 'connector_register',
            approvalStatus: 'pending',
            summary: '注册外部 API 连接器：独角鲸云',
            connectorPreview: {
              connectorId: 'narwhal',
              name: '独角鲸云',
              baseUrl: 'https://api.narwhal.test/v2',
              allowedHosts: ['api.narwhal.test'],
              authType: 'bearer',
              authDescription: 'Authorization: Bearer {{vault://connector/narwhal}}',
              secretPaths: ['credentials.password'],
              requiresSecret: true,
            },
          }}
          onApprove={vi.fn().mockResolvedValue(undefined)}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />

        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-conn-http',
            approvalKind: 'connector_http_call',
            approvalStatus: 'pending',
            summary: '创建虚拟机实例',
            connectorPreview: {
              connectorId: 'narwhal',
              name: '独角鲸云',
              method: 'POST',
              url: 'https://api.narwhal.test/v2/vms',
              headers: { Authorization: 'Bearer {{vault://connector/narwhal}}' },
              bodyPreview: '{"name":"日本测试节点","plan":"kvm-2c2g"}',
            },
          }}
          onApprove={vi.fn().mockResolvedValue(undefined)}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />

        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-conn-skill',
            approvalKind: 'connector_save_skill',
            approvalStatus: 'pending',
            summary: '保存独角鲸云操作指南',
            connectorPreview: {
              slug: 'narwhal-cloud',
              targetPath: '~/.routehelm/skills/narwhal-cloud/SKILL.md',
              title: '独角鲸云 API 运维手册',
              description: '查询机器、获取端口映射并安全纳管到主机列表',
              contentPreview: '# 独角鲸云技能\n1. 先调用 GET /vms 获取实例列表\n2. 密码自动拦截为 vault://ephemeral/...',
            },
          }}
          onApprove={vi.fn().mockResolvedValue(undefined)}
          onReject={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
        />

        <ToolTraceCollapsible
          locale="zh-CN"
          isOlderTurn={false}
          toolCalls={[
            { type: 'tool-call', toolCallId: 'tc-doc', toolName: 'doc_fetch', status: 'ok', durationMs: 110 },
            { type: 'tool-call', toolCallId: 'tc-reg', toolName: 'connector_register', status: 'ok', durationMs: 90 },
            { type: 'tool-call', toolCallId: 'tc-http', toolName: 'connector_http_call', status: 'ok', durationMs: 140 },
            { type: 'tool-call', toolCallId: 'tc-promo', toolName: 'vps_create_host', status: 'ok', durationMs: 65 },
            { type: 'tool-call', toolCallId: 'tc-skill', toolName: 'connector_save_skill', status: 'ok', durationMs: 40 },
          ]}
          toolResults={[
            {
              type: 'tool-result',
              toolCallId: 'tc-doc',
              toolName: 'doc_fetch',
              result: {
                url: 'https://petstore.swagger.io/?url=https://api.narwhal.test/openapi.yaml',
                resolvedUrl: 'https://api.narwhal.test/openapi.yaml',
                totalChars: 24000,
                matchCount: 4,
              },
            },
            {
              type: 'tool-result',
              toolCallId: 'tc-reg',
              toolName: 'connector_register',
              result: {
                status: 'registered',
                connectorId: 'narwhal',
                name: '独角鲸云',
                secretRef: 'vault://connector/narwhal',
                vaultStored: true,
              },
            },
            {
              type: 'tool-result',
              toolCallId: 'tc-http',
              toolName: 'connector_http_call',
              result: {
                statusCode: 200,
                ok: true,
                connectorId: 'narwhal',
                method: 'GET',
                url: 'https://api.narwhal.test/v2/vms/42',
                interceptedCount: 2,
                interceptedSecrets: {
                  'credentials.password': 'vault://ephemeral/ep-1',
                  'credentials.token': 'vault://ephemeral/ep-2',
                },
              },
            },
            {
              type: 'tool-result',
              toolCallId: 'tc-promo',
              toolName: 'vps_create_host',
              result: {
                status: 'created',
                hostId: 'narwhal-jp-1',
                credRef: 'vault://ssh/narwhal-jp-1',
                vaultStored: true,
                promotedFromEphemeral: true,
                sourceRef: 'vault://ephemeral/ep-1',
              },
            },
            {
              type: 'tool-result',
              toolCallId: 'tc-skill',
              toolName: 'connector_save_skill',
              result: {
                status: 'saved',
                slug: 'narwhal-cloud',
                title: '独角鲸云 API 运维手册',
                path: '~/.routehelm/skills/narwhal-cloud/SKILL.md',
              },
            },
          ]}
        />
      </>,
    );

    // 1. InlineVaultInputCard connector_secret summary + submit wipes input
    expect(screen.getByTestId('inline-vault-connector-summary-conn-sec-1').textContent).toContain('api.narwhal.test');
    const apiKeySecret = 'narwhal-inline-key-7788';
    const keyInput = screen.getByTestId('inline-vault-secret-conn-sec-1') as HTMLInputElement;
    fireEvent.change(keyInput, { target: { value: apiKeySecret } });
    fireEvent.click(screen.getByTestId('inline-vault-submit-conn-sec-1'));
    await waitFor(() => {
      expect(onResolve).toHaveBeenCalledWith('sess-conn-1', 'conn-sec-1', {
        action: 'submit',
        credMode: 'secret',
        secret: apiKeySecret,
        passphrase: undefined,
        existingRef: undefined,
        hostDraft: undefined,
      });
    });
    expect(keyInput.value).toBe('');

    // 2. Structured HITL cards render cleanly & constrain width for 376px drawer
    expect(screen.getByTestId('agent-hitl-card-hitl-conn-reg').className).toContain('max-w-full');
    expect(screen.getByTestId('agent-hitl-card-hitl-conn-reg').className).toContain('overflow-hidden');
    expect(screen.getByTestId('inline-vault-card-conn-sec-1').className).toContain('max-w-full');
    expect(screen.getByTestId('inline-vault-card-conn-sec-1').className).toContain('overflow-hidden');
    expect(screen.getByTestId('agent-hitl-allowed-hosts-hitl-conn-reg').textContent).toContain('api.narwhal.test');
    expect(screen.getByTestId('agent-hitl-http-method-hitl-conn-http').textContent).toBe('POST');
    expect(screen.getByTestId('agent-hitl-http-body-hitl-conn-http').textContent).toContain('日本测试节点');
    expect(screen.getByTestId('agent-hitl-skill-path-hitl-conn-skill').textContent).toContain('narwhal-cloud/SKILL.md');
    expect(screen.getByTestId('agent-hitl-skill-preview-hitl-conn-skill').textContent).toContain('独角鲸云技能');

    // 3. ToolTraceCollapsible starts collapsed when all tools completed; expanding renders rows cleanly
    const batchTraceTrigger = screen.getByTestId('agent-tool-trace-trigger');
    expect(batchTraceTrigger).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(batchTraceTrigger);
    expect(screen.getByTestId('agent-trace-doc-fetch-row').textContent).toContain('openapi.yaml');
    expect(screen.getByTestId('agent-trace-connector-reg-row').textContent).toContain('vault://connector/narwhal');
    expect(screen.getByTestId('agent-trace-http-call-row').textContent).toContain('GET 200');
    expect(screen.getByTestId('agent-trace-ephemeral-badge').textContent).toContain('2');
    expect(screen.getByTestId('agent-trace-ephemeral-promoted-row').textContent).toContain('vault://ssh/narwhal-jp-1');
    expect(screen.getByTestId('agent-trace-skill-saved-row').textContent).toContain('skills/narwhal-cloud/SKILL.md');

    // 4. Zero CJK in any .mono, code, pre, or kbd element
    for (const el of cardContainer.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });

  it('groups AgentHistoryView by exact local dates, toggles collapse with unread indicator, and auto-expands during search', async () => {
    const todayKey = formatLocalDateKey(new Date());
    const { container } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="zh-CN"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const histView = await screen.findByTestId('agent-history-view');

    await within(histView).findByTestId('agent-history-group-pinned');
    await within(histView).findByTestId(`agent-history-group-${todayKey}`);
    await within(histView).findByTestId('agent-history-group-2026-11-28');

    const todayToggle = within(histView).getByTestId(`agent-date-group-toggle-${todayKey}`);
    const nov28Toggle = within(histView).getByTestId('agent-date-group-toggle-2026-11-28');

    fireEvent.click(todayToggle);
    expect(todayToggle).toHaveAttribute('aria-expanded', 'false');
    expect(within(histView).queryByTestId('agent-history-card-sess-demo-cron')).not.toBeInTheDocument();
    expect(
      within(histView).getByTestId(`agent-date-group-activity-${todayKey}`),
    ).toHaveAttribute('data-activity-kind', 'unread');

    fireEvent.click(nov28Toggle);
    expect(nov28Toggle).toHaveAttribute('aria-expanded', 'false');
    expect(
      within(histView).queryByTestId('agent-history-card-sess-demo-multihost'),
    ).not.toBeInTheDocument();

    const searchInput = within(histView).getByTestId('agent-history-search-input');
    fireEvent.change(searchInput, { target: { value: 'Canary' } });
    expect(
      await within(histView).findByTestId('agent-history-card-sess-demo-multihost'),
    ).toBeInTheDocument();
    expect(within(histView).getByTestId('agent-date-group-toggle-2026-11-28')).toHaveAttribute(
      'aria-expanded',
      'true',
    );

    fireEvent.click(within(histView).getByTestId('agent-history-search-clear-btn'));
    await waitFor(() => {
      expect(within(histView).getByTestId('agent-date-group-toggle-2026-11-28')).toHaveAttribute(
        'aria-expanded',
        'false',
      );
      expect(
        within(histView).queryByTestId('agent-history-card-sess-demo-multihost'),
      ).not.toBeInTheDocument();
    });

    for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
  });

  it('supports Pinned + Recent quick-access, 1-click hover Pin/Unpin without opening session, single-row rename dedup, and en-US zero-CJK in AgentHistoryView', async () => {
    const todayKey = formatLocalDateKey(new Date());
    const { container } = render(
      <AgentDrawer
        open={true}
        settings={defaultSettings()}
        locale="en-US"
        onClose={vi.fn()}
        onOpenAgentSettings={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const histView = await screen.findByTestId('agent-history-view');

    await within(histView).findByTestId('agent-history-group-pinned');
    const recentGroup = await within(histView).findByTestId('agent-history-group-recent');
    expect(within(histView).getByTestId('agent-date-group-toggle-recent').textContent).toContain(
      'Recent',
    );
    expect(Number(within(histView).getByTestId('agent-date-group-count-recent').textContent)).toBeLessThanOrEqual(
      3,
    );
    expect(within(histView).getByTestId(`agent-date-group-divider-${todayKey}`)).toBeInTheDocument();

    const pinnedBtn = within(histView).getByTestId('agent-session-pin-btn-sess-demo-manual');
    expect(pinnedBtn.classList.contains('text-[var(--rh-brand-text)]')).toBe(true);
    expect(pinnedBtn.classList.contains('opacity-85')).toBe(true);
    expect(pinnedBtn.classList.contains('pointer-events-none')).toBe(false);

    const unpinnedRecentPinBtn = within(recentGroup).getByTestId('agent-recent-pin-btn-sess-demo-cron');
    expect(unpinnedRecentPinBtn.classList.contains('pointer-events-none')).toBe(true);
    expect(unpinnedRecentPinBtn.classList.contains('opacity-0')).toBe(true);

    fireEvent.click(unpinnedRecentPinBtn);
    await waitFor(() => {
      const pinnedGrp = within(histView).getByTestId('agent-history-group-pinned');
      expect(within(pinnedGrp).getByTestId('agent-history-card-sess-demo-cron')).toBeInTheDocument();
    });
    expect(screen.getByTestId('agent-history-view')).toBeInTheDocument();

    fireEvent.click(within(histView).getByTestId('agent-session-pin-btn-sess-demo-cron'));
    await waitFor(() => {
      expect(
        within(within(histView).getByTestId('agent-history-group-pinned')).queryByTestId(
          'agent-history-card-sess-demo-cron',
        ),
      ).not.toBeInTheDocument();
    });
    fireEvent.click(within(histView).getByTestId('agent-session-pin-btn-sess-demo-manual'));
    await waitFor(() => {
      expect(within(histView).getByTestId('agent-history-pinned-empty').textContent).toContain(
        'Hover a chat and click the pin to keep it here',
      );
    });
    expect(screen.getByTestId('agent-history-view')).toBeInTheDocument();

    fireEvent.click(within(histView).getByTestId('agent-history-recent-rename-btn-sess-demo-cron'));
    const renameInputs = within(histView).getAllByLabelText('Rename session title');
    expect(renameInputs).toHaveLength(1);
    expect(
      within(histView).getByTestId('agent-history-recent-rename-input-sess-demo-cron'),
    ).toBeInTheDocument();
    expect(
      within(histView).queryByTestId('agent-history-rename-input-sess-demo-cron'),
    ).not.toBeInTheDocument();
    fireEvent.keyDown(renameInputs[0], { key: 'Escape' });

    fireEvent.change(within(histView).getByTestId('agent-history-search-input'), {
      target: { value: 'Canary' },
    });
    await waitFor(() => {
      expect(within(histView).queryByTestId('agent-history-group-recent')).not.toBeInTheDocument();
      expect(within(histView).queryByTestId('agent-history-group-pinned')).not.toBeInTheDocument();
    });
    fireEvent.click(within(histView).getByTestId('agent-history-search-clear-btn'));
    await within(histView).findByTestId('agent-history-group-recent');

    fireEvent.click(within(histView).getByTestId('agent-session-pin-btn-sess-demo-manual'));
    await waitFor(() => {
      expect(
        within(within(histView).getByTestId('agent-history-group-pinned')).getByTestId(
          'agent-history-card-sess-demo-manual',
        ),
      ).toBeInTheDocument();
    });

    expect(hasCjk(histView.textContent || '')).toBe(false);
    for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
  });

  it('positions Edit Command on left of HITL footer, omits dead chevrons on pending multi-host rows without logs, and drops duplicate second risk badges on non-SSH cards', () => {
    const noop = vi.fn().mockResolvedValue(undefined);
    const { container } = render(
      <>
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-mh-flat',
            approvalKind: 'workflow_multihost',
            approvalStatus: 'pending',
            summary: 'Multi-host command (canary / stop_on_error) on 2 host(s): systemctl restart sing-box',
            command: 'systemctl restart sing-box',
            riskTier: 'L1',
            canGrantSessionHost: true,
            matrix: [
              { hostId: 'jp-01', hostName: '东京节点', status: 'pending', exitCode: 0, durationMs: 0 },
              { hostId: 'sg-02', hostName: '新加坡节点', status: 'pending', exitCode: 0, durationMs: 0 },
            ],
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
        <HitlApprovalCard
          locale="zh-CN"
          part={{
            type: 'approval-request',
            approvalId: 'hitl-conn-single-badge',
            approvalKind: 'connector_register',
            approvalStatus: 'pending',
            summary: '注册连接器：独角鲸云',
            riskTier: 'L2',
            connectorPreview: {
              connectorId: 'narwhal',
              name: '独角鲸云',
              baseUrl: 'https://api.narwhal.test/v2',
              allowedHosts: ['api.narwhal.test'],
              authType: 'bearer',
            },
          }}
          onApprove={noop}
          onReject={noop}
          onRetryHost={noop}
        />
      </>,
    );

    const mhCard = screen.getByTestId('agent-hitl-card-hitl-mh-flat');
    expect(screen.getByTestId('agent-hitl-edit-btn-hitl-mh-flat').className).toContain('mr-auto');
    expect(within(mhCard).queryByRole('button', { name: /展开\/收起节点日志/i })).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-hitl-matrix-status-hitl-mh-flat-jp-01').textContent).toBe('PENDING');
    expect(screen.getByTestId('agent-hitl-matrix-status-hitl-mh-flat-sg-02').textContent).toBe('PENDING');

    const connCard = screen.getByTestId('agent-hitl-card-hitl-conn-single-badge');
    expect(screen.getByTestId('agent-hitl-risk-tier-hitl-conn-single-badge').textContent).toContain('L2');
    expect(connCard.textContent).not.toContain('外部 API');
    expect(connCard.textContent).not.toContain('高风险写入');
    expect(connCard.textContent?.match(/独角鲸云/g)?.length).toBe(1);

    for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
  });
});
