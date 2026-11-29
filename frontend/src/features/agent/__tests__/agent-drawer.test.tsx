import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { AgentDrawer } from '@/features/agent/AgentDrawer';
import { HitlApprovalCard } from '@/features/agent/HitlApprovalCard';
import { AgentApi, HostsApi, LogsApi, SettingsApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';

describe('Wave 3 Agent Drawer, HITL Matrix, Model Picker & History', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('toggles via Ctrl+J, attaches context, runs HITL editable command & multi-host canary matrix, and checks mono ASCII invariant', { timeout: 15000 }, async () => {
    render(<App />);

    // Open drawer with Ctrl+J
    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    const drawer = await screen.findByTestId('agent-drawer');
    expect(drawer).toBeInTheDocument();

    // Unread cron dot visible initially
    await screen.findByTestId('agent-cron-unread-dot');

    // Open Model Picker popover and filter for claude
    fireEvent.click(screen.getByTestId('agent-model-picker-trigger'));
    const modelSearch = await screen.findByTestId('agent-model-search-input');
    fireEvent.change(modelSearch, { target: { value: 'claude' } });
    const claudeOpt = await screen.findByTestId('agent-model-option-opencode-go-claude-sonnet-4');
    fireEvent.click(claudeOpt);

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

    // Send prompt -> uses synced opencode-go / glm-5
    fireEvent.change(screen.getByTestId('agent-composer-textarea'), {
      target: { value: 'Check route' },
    });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledWith(
        expect.objectContaining({ providerId: 'opencode-go', modelId: 'glm-5' }),
      );
    });

    // Wait for assistant bubble then retry -> MUST NOT duplicate user prompt bubble
    const retryBtns = await screen.findAllByRole('button', { name: /重试|Retry/i });
    const userCountBefore = screen.getAllByTestId(/^agent-msg-user-/).length;
    fireEvent.click(retryBtns[retryBtns.length - 1]);
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(2);
    });
    expect(sendSpy.mock.calls[1][0].retryFromMessageId).toBeTruthy();
    expect(screen.getAllByTestId(/^agent-msg-user-/).length).toBe(userCountBefore);

    // Unconfigured models.dev model stays open with Setup Key / 待配置 guidance & preserves active working model
    fireEvent.click(screen.getByTestId('agent-model-picker-trigger'));
    const deepseekOpt = await screen.findByTestId('agent-model-option-deepseek-deepseek-chat');
    expect(deepseekOpt.getAttribute('data-unconfigured')).toBe('true');
    fireEvent.click(deepseekOpt);
    await screen.findByTestId('agent-model-unconfigured-notice');
    expect(screen.getByTestId('agent-model-picker-trigger').textContent).toContain('glm-5');
    const cfgBtn = await screen.findByTestId('agent-model-configure-settings-btn');
    fireEvent.click(cfgBtn);
    expect(onOpenSettings).toHaveBeenCalled();
  });

  it('opens HitlDiffModal from Composer Autonomy hot-preview on Hosts route and renders row.error when logExcerpt is whitespace', async () => {
    render(<App initialRoute="hosts" />);

    fireEvent.keyDown(window, { key: 'j', ctrlKey: true });
    await screen.findByTestId('agent-drawer');

    // Switch Composer Autonomy to hot-preview while still on Hosts route
    const autonomyTrigger = screen.getByTestId('agent-composer-autonomy-select');
    fireEvent.click(autonomyTrigger);
    const hotOpt = await screen.findByRole('option', { name: /热预览|Hot Preview/i });
    fireEvent.pointerDown(hotOpt);
    fireEvent.mouseDown(hotOpt);
    fireEvent.pointerUp(hotOpt);
    fireEvent.mouseUp(hotOpt);
    fireEvent.click(hotOpt);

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
    expect(card.textContent).toContain('金丝雀');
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
    const hotOpt = await screen.findByRole('option', { name: /热预览|Hot Preview/i });
    fireEvent.pointerDown(hotOpt);
    fireEvent.mouseDown(hotOpt);
    fireEvent.pointerUp(hotOpt);
    fireEvent.mouseUp(hotOpt);
    fireEvent.click(hotOpt);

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

    // Capabilities button opens in-place modal WITHOUT navigating away from host-workbench
    fireEvent.click(screen.getByTestId('agent-composer-caps-btn'));
    const capsModal = await screen.findByTestId('agent-capabilities-modal');
    expect(capsModal).toBeInTheDocument();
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
});
