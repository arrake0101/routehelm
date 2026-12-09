import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import {
  ChatContainerContent,
  ChatContainerRoot,
  ScrollButton,
  TooltipProvider,
} from '@/components/ui';
import type { AgentSession, UIMessage } from '@/lib/agent-types';
import { AgentApi, HostsApi, LogsApi, SettingsApi, type HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';
import { AgentBatchHitlCard } from '../AgentBatchHitlCard';
import { AgentDateGroupHeader } from '../AgentDateGroupHeader';
import { AgentDrawer } from '../AgentDrawer';
import { AgentWorkspacePanel } from '../AgentWorkspacePanel';
import {
  AgentSessionStoreProvider,
  COLLAPSED_DATE_GROUPS_STORAGE_KEY,
  createAgentSessionStore,
  DEFAULT_DRAWER_WIDTH_PX,
  DRAWER_WIDTH_STORAGE_KEY,
  formatLocalDateKey,
  formatSessionLocalTime,
  formatSessionTimeInGroup,
  groupAgentSessions,
  RECENT_SESSION_LIMIT,
  SIDEBAR_COLLAPSED_STORAGE_KEY,
} from '../agentSessionStore';
import { HitlApprovalCard } from '../HitlApprovalCard';
import { ModelPickerPopover } from '../ModelPickerPopover';

function makeHost(overrides: Partial<HostRecord> = {}): HostRecord {
  return {
    id: 'h-jp-01',
    name: 'JP-Tokyo-01',
    host: '203.0.113.10',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp01',
    hostKeyFp: 'SHA256:demo',
    tagsJson: '[]',
    autoTagsJson: '{}',
    role: 'direct',
    provider: 'TokyoCloud',
    region: 'JP-TYO',
    expireDate: '2027-01-01',
    monthlyBwGb: 1000,
    usedBwGb: 100,
    status: 'online',
    lastRttMs: 38,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
    ...overrides,
  };
}

function makeSession(overrides: Partial<AgentSession> = {}): AgentSession {
  return {
    id: 'sess-1',
    title: 'Tokyo Latency Check',
    category: 'manual',
    pinned: false,
    archived: false,
    unread: false,
    hostIds: [],
    messageCount: 2,
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
    ...overrides,
  };
}

afterEach(() => {
  vi.restoreAllMocks();
  window.localStorage.removeItem(DRAWER_WIDTH_STORAGE_KEY);
  window.localStorage.removeItem(SIDEBAR_COLLAPSED_STORAGE_KEY);
  window.localStorage.removeItem(COLLAPSED_DATE_GROUPS_STORAGE_KEY);
});

describe('AI Workspace Panel & Right-Side Agent Drawer Redesign', () => {
  it('groups sessions into Pinned -> Recent (max 3) -> Today -> Yesterday -> exact YYYY-MM-DD descending -> Unknown using local calendar dates', () => {
    expect(RECENT_SESSION_LIMIT).toBe(3);

    const now = new Date(2026, 11, 8, 14, 30, 0);
    const todayIso = new Date(2026, 11, 8, 9, 15, 0).toISOString();
    const yesterdayIso = new Date(2026, 11, 7, 18, 5, 0).toISOString();
    const dec05EarlyIso = new Date(2026, 11, 5, 10, 0, 0).toISOString();
    const dec05LateIso = new Date(2026, 11, 5, 16, 45, 0).toISOString();
    const nov28Iso = new Date(2026, 10, 28, 8, 30, 0).toISOString();
    const prevYearPinnedIso = new Date(2025, 10, 1, 7, 45, 0).toISOString();
    const sameYearPinnedIso = new Date(2026, 10, 1, 7, 45, 0).toISOString();

    const input = [
      makeSession({ id: 'nov28', updatedAt: nov28Iso }),
      makeSession({ id: 'unknown-bad', createdAt: 'not-a-date', updatedAt: 'not-a-date' }),
      makeSession({ id: 'today', updatedAt: todayIso }),
      makeSession({ id: 'pinned-prev-year', pinned: true, updatedAt: prevYearPinnedIso }),
      makeSession({ id: 'pinned-same-year', pinned: true, updatedAt: sameYearPinnedIso }),
      makeSession({ id: 'dec05-early', updatedAt: dec05EarlyIso }),
      makeSession({ id: 'dec05-late', updatedAt: dec05LateIso }),
      makeSession({ id: 'yesterday', updatedAt: yesterdayIso }),
      makeSession({ id: 'unknown-empty', createdAt: '', updatedAt: '' }),
    ];

    const groups = groupAgentSessions(input, now);

    expect(groups.map((g) => ({ id: g.id, kind: g.kind, dateKey: g.dateKey }))).toEqual([
      { id: 'pinned', kind: 'pinned', dateKey: undefined },
      { id: 'recent', kind: 'recent', dateKey: undefined },
      { id: '2026-12-08', kind: 'today', dateKey: '2026-12-08' },
      { id: '2026-12-07', kind: 'yesterday', dateKey: '2026-12-07' },
      { id: '2026-12-05', kind: 'date', dateKey: '2026-12-05' },
      { id: '2026-11-28', kind: 'date', dateKey: '2026-11-28' },
      { id: 'unknown', kind: 'unknown', dateKey: undefined },
    ]);
    expect(groups[0].items.map((s) => s.id)).toEqual(['pinned-same-year', 'pinned-prev-year']);
    expect(groups[1].items.map((s) => s.id)).toEqual(['today', 'yesterday', 'dec05-late']);
    expect(groups[2].items.map((s) => s.id)).toEqual(['today']);
    expect(groups[4].items.map((s) => s.id)).toEqual(['dec05-late', 'dec05-early']);
    expect(groups[6].items.map((s) => s.id)).toHaveLength(2);

    const noPinnedDefault = groupAgentSessions([makeSession({ id: 'only-today', updatedAt: todayIso })], now);
    expect(noPinnedDefault.map((g) => ({ id: g.id, kind: g.kind, count: g.items.length }))).toEqual([
      { id: 'pinned', kind: 'pinned', count: 0 },
      { id: 'recent', kind: 'recent', count: 1 },
      { id: '2026-12-08', kind: 'today', count: 1 },
    ]);

    const searchModeNoPinned = groupAgentSessions(
      [makeSession({ id: 'only-today', updatedAt: todayIso })],
      now,
      { includeRecent: false, includeEmptyPinned: false },
    );
    expect(searchModeNoPinned.map((g) => g.kind)).toEqual(['today']);

    const searchModeFull = groupAgentSessions(input, now, {
      includeRecent: false,
      includeEmptyPinned: false,
    });
    expect(searchModeFull.map((g) => g.kind)).toEqual([
      'pinned',
      'today',
      'yesterday',
      'date',
      'date',
      'unknown',
    ]);
    expect(groupAgentSessions([], now)).toEqual([]);

    const todayFormatted = formatSessionLocalTime(todayIso, now);
    expect(todayFormatted).toBe('09:15');
    expect(hasCjk(todayFormatted)).toBe(false);
    expect(formatSessionLocalTime(yesterdayIso, now)).toBe('12-07 18:05');
    expect(formatSessionLocalTime(prevYearPinnedIso, now)).toBe('2025-11-01 07:45');

    expect(formatSessionTimeInGroup(todayIso, 'today', now)).toBe('09:15');
    expect(formatSessionTimeInGroup(yesterdayIso, 'yesterday', now)).toBe('18:05');
    expect(formatSessionTimeInGroup(nov28Iso, 'date', now)).toBe('08:30');
    expect(formatSessionTimeInGroup(todayIso, 'pinned', now)).toBe('09:15');
    expect(formatSessionTimeInGroup(sameYearPinnedIso, 'pinned', now)).toBe('11-01 07:45');
    expect(formatSessionTimeInGroup(prevYearPinnedIso, 'pinned', now)).toBe('2025-11-01 07:45');
    expect(formatSessionTimeInGroup(todayIso, 'recent', now)).toBe('09:15');
    expect(formatSessionTimeInGroup(yesterdayIso, 'recent', now)).toBe('12-07 18:05');
    expect(formatSessionTimeInGroup(prevYearPinnedIso, 'recent', now)).toBe('2025-11-01 07:45');
    expect(formatSessionTimeInGroup('', 'unknown', now)).toBe('');
  });

  it('renders AI Workspace Chat History sidebar with collapse, search clear, fork/running/unread badges, single HostsApi fetch, header Rename/Compact, and safe sidebar New Chat', async () => {
    const now = new Date();
    const sessions: AgentSession[] = [
      makeSession({
        id: 'sess-pinned',
        title: 'Pinned Audit',
        pinned: true,
        activeRunId: 'run-bg-1',
        updatedAt: new Date(now.getTime() - 10 * 86_400_000).toISOString(),
      }),
      makeSession({
        id: 'sess-forked',
        title: 'Forked Branch',
        parentSessionId: 'sess-pinned',
        unread: true,
        updatedAt: now.toISOString(),
      }),
    ];
    const hostsListSpy = vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost()]);
    vi.spyOn(AgentApi, 'listSessions').mockImplementation(async (f = {}) => {
      const q = (f.query ?? '').trim().toLowerCase();
      return q ? sessions.filter((s) => s.title.toLowerCase().includes(q)) : sessions;
    });
    const markReadSpy = vi.spyOn(AgentApi, 'markSessionRead').mockResolvedValue(undefined);
    const compactSpy = vi.spyOn(AgentApi, 'compactSession').mockResolvedValue({
      session: sessions[1],
      messages: [],
    });
    vi.spyOn(AgentApi, 'getSession').mockImplementation(async (sid) => {
      const found = sessions.find((s) => s.id === sid) ?? sessions[0];
      return {
        session: found,
        messages: [
          {
            id: `m-${sid}`,
            sessionId: sid,
            seq: 1,
            role: 'assistant',
            plainText: `Loaded ${found.title}`,
            parts: [{ type: 'text', text: `Loaded ${found.title}` }],
            createdAt: now.toISOString(),
          },
        ],
        activeRunId: found.activeRunId,
      };
    });

    let resolvePendingSend!: (ack: { sessionId: string; runId: string; messageId: string }) => void;
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage').mockImplementation(
      () =>
        new Promise((res) => {
          resolvePendingSend = res;
        }),
    );

    const { container } = render(
      <TooltipProvider>
        <AgentWorkspacePanel
          settings={defaultSettings()}
          locale="zh-CN"
          onOpenAgentSettings={vi.fn()}
        />
      </TooltipProvider>,
    );

    await screen.findByTestId('agent-sidebar-group-pinned');
    await screen.findByTestId(`agent-sidebar-group-${formatLocalDateKey(now)}`);
    expect(screen.getByTestId('agent-sidebar-session-running-sess-pinned')).toBeInTheDocument();
    expect(screen.getByTestId('agent-sidebar-session-fork-sess-forked')).toBeInTheDocument();
    expect(screen.getByTestId('agent-sidebar-session-unread-sess-forked')).toBeInTheDocument();
    expect(screen.getByTestId('agent-workspace-host-list')).toBeInTheDocument();
    expect(hostsListSpy).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('agent-sidebar-session-sess-forked'));
    await waitFor(() => {
      expect(markReadSpy).toHaveBeenCalledWith('sess-forked');
      expect(screen.getByTestId('agent-drawer-title').textContent).toBe('Forked Branch');
    });
    expect(screen.queryByTestId('agent-sidebar-session-unread-sess-forked')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-rename-session-btn')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('agent-compact-context-btn'));
    await waitFor(() => {
      expect(compactSpy).toHaveBeenCalledWith('sess-forked');
      expect(screen.getByTestId('agent-export-alert')).toBeInTheDocument();
    });

    const searchInput = screen.getByTestId('agent-sidebar-search-input') as HTMLInputElement;
    fireEvent.change(searchInput, { target: { value: 'Pinned' } });
    fireEvent.click(await screen.findByTestId('agent-sidebar-search-clear-btn'));
    expect(searchInput.value).toBe('');

    fireEvent.click(screen.getByTestId('agent-workspace-sidebar-collapse-btn'));
    expect(screen.getByTestId('agent-workspace-sidebar')).toHaveAttribute('data-collapsed', 'true');
    expect(window.localStorage.getItem(SIDEBAR_COLLAPSED_STORAGE_KEY)).toBe('1');
    fireEvent.click(screen.getByTestId('agent-workspace-sidebar-expand-btn'));
    expect(screen.getByTestId('agent-workspace-sidebar')).toHaveAttribute('data-collapsed', 'false');

    const textarea = screen.getByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: 'Start slow send' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId('agent-workspace-new-chat-btn'));
    await act(async () => {
      resolvePendingSend({ sessionId: 'sess-forked', runId: 'run-late', messageId: 'm-late' });
    });
    expect(screen.queryByTestId('agent-composer-stop-btn')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-composer-send-btn')).toBeInTheDocument();

    for (const el of container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });

  it('aborts late ack on early Stop, preserves chat on transient getSession error, supports Regenerate & User Copy, and handles resize + hierarchical Escape', async () => {
    const sess = makeSession({ id: 'sess-recover', title: 'Recovery Chat' });
    const msgs: UIMessage[] = [
      {
        id: 'u-1',
        sessionId: 'sess-recover',
        seq: 1,
        role: 'user',
        plainText: 'Check RTT on JP',
        parts: [{ type: 'text', text: 'Check RTT on JP' }],
        createdAt: new Date().toISOString(),
      },
      {
        id: 'a-1',
        sessionId: 'sess-recover',
        seq: 2,
        role: 'assistant',
        plainText: 'Initial answer',
        parts: [{ type: 'text', text: 'Initial answer' }],
        createdAt: new Date().toISOString(),
      },
    ];
    let subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.push(cb);
      return () => {
        subscribers = subscribers.filter((x) => x !== cb);
      };
    });
    vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost()]);
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([sess]);
    let failGetSession = false;
    const getSessionSpy = vi.spyOn(AgentApi, 'getSession').mockImplementation(async () => {
      if (failGetSession) throw new Error('sqlite transient busy');
      return { session: sess, messages: msgs };
    });

    let resolveEarlyStopSend!: (ack: { sessionId: string; runId: string; messageId: string }) => void;
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage');
    const stopSpy = vi.spyOn(AgentApi, 'stopRun').mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <TooltipProvider>
        <AgentSessionStoreProvider>
          <AgentDrawer
            open={true}
            settings={defaultSettings()}
            locale="en-US"
            sharedSessionId="sess-recover"
            onClose={onClose}
            onOpenAgentSettings={vi.fn()}
          />
        </AgentSessionStoreProvider>
      </TooltipProvider>,
    );

    await screen.findByTestId('agent-msg-assistant-a-1');
    expect(screen.getByTestId('agent-user-copy-u-1')).toBeInTheDocument();
    expect(screen.getByTestId('agent-msg-regenerate-a-1')).toBeInTheDocument();

    sendSpy.mockResolvedValueOnce({
      sessionId: 'sess-recover',
      runId: 'run-regen',
      messageId: 'u-1',
    });
    fireEvent.click(screen.getByTestId('agent-msg-regenerate-a-1'));
    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          sessionId: 'sess-recover',
          prompt: 'Check RTT on JP',
          retryFromMessageId: 'a-1',
        }),
      );
    });
    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:stream', {
          sessionId: 'sess-recover',
          runId: 'run-regen',
          eventType: 'finish',
          stopReason: 'stop',
        }),
      );
    });
    await screen.findByTestId('agent-msg-assistant-a-1');

    const handle = screen.getByTestId('agent-drawer-resize-handle');
    fireEvent.pointerDown(handle, { clientX: 800 });
    fireEvent.pointerMove(window, { clientX: 700 });
    fireEvent.pointerUp(window);
    expect(Number(window.localStorage.getItem(DRAWER_WIDTH_STORAGE_KEY))).toBe(520);
    fireEvent.doubleClick(handle);
    expect(Number(window.localStorage.getItem(DRAWER_WIDTH_STORAGE_KEY))).toBe(
      DEFAULT_DRAWER_WIDTH_PX,
    );

    sendSpy.mockImplementationOnce(
      () =>
        new Promise((res) => {
          resolveEarlyStopSend = res;
        }),
    );
    const textarea = screen.getByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: 'Abort me early' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(2));
    expect(screen.getByTestId('agent-composer-stop-btn')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('agent-composer-stop-btn'));
    await act(async () => {
      resolveEarlyStopSend({
        sessionId: 'sess-recover',
        runId: 'run-zombie-abort',
        messageId: 'u-late',
      });
    });
    await waitFor(() => {
      expect(stopSpy).toHaveBeenCalledWith('run-zombie-abort');
    });

    failGetSession = true;
    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:stream', {
          sessionId: 'sess-recover',
          runId: 'run-clean-finish',
          eventType: 'finish',
          stopReason: 'stop',
        }),
      );
    });
    await screen.findByTestId('agent-stream-error');
    expect(screen.getByTestId('agent-msg-assistant-a-1')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('agent-stream-error-dismiss-btn'));
    expect(screen.queryByTestId('agent-stream-error')).not.toBeInTheDocument();

    failGetSession = false;
    const callsBeforeUserRename = getSessionSpy.mock.calls.length;
    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:session_updated', {
          sessionId: 'sess-recover',
          title: 'Fast Patched Title',
          updatedAt: new Date().toISOString(),
          source: 'user',
        }),
      );
    });
    expect(screen.getByTestId('agent-drawer-title').textContent).toBe('Fast Patched Title');
    expect(getSessionSpy.mock.calls.length).toBe(callsBeforeUserRename);

    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    await screen.findByTestId('agent-history-view');
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByTestId('agent-history-view')).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();

    const composerTextarea = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    composerTextarea.focus();
    expect(document.activeElement).toBe(composerTextarea);
    fireEvent.keyDown(composerTextarea, { key: 'Escape' });
    expect(document.activeElement).not.toBe(composerTextarea);
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('snapshots focused host in queue, swaps draft non-destructively on Edit, supports queue reorder, and keeps Capabilities modal open on low-risk toggle', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost()]);
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([]);
    let resolveSend!: (ack: { sessionId: string; runId: string; messageId: string }) => void;
    vi.spyOn(AgentApi, 'sendMessage').mockImplementation(
      () =>
        new Promise((res) => {
          resolveSend = res;
        }),
    );
    vi.spyOn(SettingsApi, 'patch').mockResolvedValue({
      applied: true,
      settings: defaultSettings(),
    });

    render(
      <TooltipProvider>
        <AgentSessionStoreProvider>
          <AgentDrawer
            open={true}
            settings={defaultSettings()}
            locale="en-US"
            focusedHostId="h-jp-01"
            onClose={vi.fn()}
            onOpenAgentSettings={vi.fn()}
          />
        </AgentSessionStoreProvider>
      </TooltipProvider>,
    );

    const textarea = (await screen.findByTestId('agent-composer-textarea')) as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'Running prompt' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await act(async () => {
      resolveSend({ sessionId: 'sess-q', runId: 'run-q1', messageId: 'm-q1' });
    });

    fireEvent.change(textarea, { target: { value: 'Queued first' } });
    fireEvent.click(screen.getByTestId('agent-composer-queue-btn'));
    fireEvent.change(textarea, { target: { value: 'Queued second' } });
    fireEvent.click(screen.getByTestId('agent-composer-queue-btn'));

    const queueBar = await screen.findByTestId('agent-queue-bar');
    const itemsBefore = within(queueBar).getAllByTestId(/^agent-queue-item-/);
    expect(itemsBefore).toHaveLength(2);
    expect(itemsBefore[0].textContent).toContain('Queued first');
    expect(itemsBefore[0].textContent).toContain('@1');

    const secondId = itemsBefore[1].getAttribute('data-testid')!.replace('agent-queue-item-', '');
    fireEvent.click(screen.getByTestId(`agent-queue-move-up-${secondId}`));
    const itemsAfterMove = within(queueBar).getAllByTestId(/^agent-queue-item-/);
    expect(itemsAfterMove[0].textContent).toContain('Queued second');

    fireEvent.change(textarea, { target: { value: 'Unsent typing draft' } });
    fireEvent.click(screen.getByTestId(`agent-queue-edit-${secondId}`));
    expect(textarea.value).toBe('Queued second');
    expect(within(queueBar).getByText('Unsent typing draft')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('agent-composer-caps-btn'));
    await screen.findByTestId('agent-capabilities-modal');
    fireEvent.click(screen.getByTestId('agent-caps-modal-switch-uiNav'));
    await waitFor(() => expect(SettingsApi.patch).toHaveBeenCalled());
    expect(screen.getByTestId('agent-capabilities-modal')).toBeInTheDocument();
  });

  it('upgrades ModelPickerPopover keyboard nav, Batch HITL subset counts/details, HitlApprovalCard draft preservation, Setup mode=use, and ChatContainer upward escape', async () => {
    const onSelectModel = vi.fn();
    const settings = defaultSettings();
    settings.agent.providers['opencode-go'] = {
      kind: 'opencode-go',
      endpoint: 'https://opencode.ai/zen/v1',
      secretRef: 'vault://providers/ocgo',
      enabled: true,
      priority: 1,
      models: ['glm-5', 'claude-sonnet-4'],
    };

    const picker = render(
      <ModelPickerPopover
        settings={settings}
        magpie={{ detected: false, endpoint: '', models: [], latencyMs: 0 }}
        catalog={null}
        selectedProviderId="opencode-go"
        selectedModelId="glm-5"
        locale="en-US"
        onSelectModel={onSelectModel}
      />,
    );
    fireEvent.click(screen.getByTestId('agent-model-picker-trigger'));
    const search = await screen.findByTestId('agent-model-search-input');
    fireEvent.keyDown(search, { key: 'ArrowDown' });
    fireEvent.keyDown(search, { key: 'Enter' });
    expect(onSelectModel).toHaveBeenCalledWith('opencode-go', 'claude-sonnet-4');
    picker.unmount();

    const batch = render(
      <AgentBatchHitlCard
        isWorkspace={true}
        locale="en-US"
        isZhLocaleFlag={false}
        pendingBatchApprovals={[
          {
            type: 'approval-request',
            approvalId: 'ap-1',
            approvalKind: 'ssh_exec',
            summary: 'Restart sing-box',
            command: 'systemctl restart sing-box',
            riskTier: 'L2',
            approvalStatus: 'pending',
          },
          {
            type: 'approval-request',
            approvalId: 'ap-2',
            approvalKind: 'ssh_exec',
            summary: 'Flush DNS',
            command: 'resolvectl flush-caches',
            riskTier: 'L2',
            approvalStatus: 'pending',
          },
        ]}
        batchExcludedIds={new Set(['ap-2'])}
        batchBusy={false}
        showTruncatedBanner={false}
        truncatedNotice={null}
        onToggleBatchItem={vi.fn()}
        onBatchReject={vi.fn()}
        onBatchApprove={vi.fn()}
        onContinueTruncated={vi.fn()}
        onDismissTruncated={vi.fn()}
      />,
    );
    expect(screen.getByTestId('agent-batch-hitl-approve-btn').textContent).toContain(
      'Approve Selected (1/2)',
    );
    expect(screen.getByTestId('agent-batch-hitl-reject-btn').textContent).toContain(
      'Reject Selected (1/2)',
    );
    fireEvent.click(screen.getByTestId('agent-batch-hitl-expand-ap-1'));
    expect(screen.getByTestId('agent-batch-hitl-detail-ap-1').textContent).toContain(
      'systemctl restart sing-box',
    );
    batch.unmount();

    const hitl = render(
      <HitlApprovalCard
        part={{
          type: 'approval-request',
          approvalId: 'ap-edit',
          approvalKind: 'ssh_exec',
          summary: 'Run command',
          command: 'ls -la',
          approvalStatus: 'pending',
        }}
        locale="en-US"
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    fireEvent.click(screen.getByTestId('agent-hitl-edit-btn-ap-edit'));
    const cmdInput = screen.getByTestId('agent-hitl-edit-input-ap-edit') as HTMLInputElement;
    fireEvent.change(cmdInput, { target: { value: 'ls -lh /etc' } });
    hitl.rerender(
      <HitlApprovalCard
        part={{
          type: 'approval-request',
          approvalId: 'ap-edit',
          approvalKind: 'ssh_exec',
          summary: 'Run command updated',
          command: 'ls -la /tmp',
          approvalStatus: 'pending',
        }}
        locale="en-US"
        onApprove={vi.fn().mockResolvedValue(undefined)}
        onReject={vi.fn().mockResolvedValue(undefined)}
        onRetryHost={vi.fn().mockResolvedValue(undefined)}
      />,
    );
    expect((screen.getByTestId('agent-hitl-edit-input-ap-edit') as HTMLInputElement).value).toBe(
      'ls -lh /etc',
    );
    hitl.unmount();

    const scrollView = render(
      <ChatContainerRoot>
        <ChatContainerContent viewportTestId="test-scroll-vp">
          <div style={{ height: 600 }}>content</div>
        </ChatContainerContent>
        <ScrollButton streaming={true} streamingLabel="New output" data-testid="test-scroll-btn" />
      </ChatContainerRoot>,
    );
    const vp = screen.getByTestId('test-scroll-vp');
    Object.defineProperty(vp, 'scrollHeight', { value: 600, configurable: true });
    Object.defineProperty(vp, 'clientHeight', { value: 200, configurable: true });
    vp.scrollTop = 400;
    fireEvent.scroll(vp);
    vp.scrollTop = 365;
    fireEvent.scroll(vp);
    expect(await screen.findByTestId('test-scroll-btn')).toBeInTheDocument();
    expect(screen.getByTestId('agent-scroll-new-output').textContent).toContain('New output');
    scrollView.unmount();

    const openSetupSpy = vi.spyOn(AgentApi, 'openOrResumeSetupSession');
    render(<App initialRoute="hosts" />);
    const trigger = await screen.findByTestId('setup-inbox-trigger');
    fireEvent.click(trigger);
    const popover = await screen.findByTestId('setup-inbox-popover');
    const quickChip = within(popover).queryAllByTestId(/^setup-inbox-action-narwhal-cloud-/)[0];
    if (quickChip) {
      fireEvent.click(quickChip);
      await screen.findByTestId('agent-drawer', undefined, { timeout: 5000 });
      expect(openSetupSpy).not.toHaveBeenCalled();
    }
  });

  it('preserves active session, draft, and hidden keep-mounted state across Workspace and Drawer transitions', async () => {
    render(<App initialRoute="agent" />);
    await screen.findByTestId('agent-workspace-panel', undefined, { timeout: 5000 });
    const diagRow = await screen.findByTestId('agent-sidebar-session-sess-demo-diag', undefined, {
      timeout: 5000,
    });
    fireEvent.click(diagRow);
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer-title').textContent).toContain('Fraud Gate Rescue');
    });

    const workspaceInput = screen.getByTestId('agent-composer-textarea') as HTMLTextAreaElement;
    fireEvent.change(workspaceInput, { target: { value: 'Persist across workspace and drawer' } });

    fireEvent.click(screen.getByTestId('rail-hosts'));
    fireEvent.click(screen.getByTestId('rail-agent'));

    const drawer = await screen.findByTestId('agent-drawer', undefined, { timeout: 5000 });
    await waitFor(() => {
      expect(within(drawer).getByTestId('agent-drawer-title').textContent).toContain(
        'Fraud Gate Rescue',
      );
    });
    expect(
      (within(drawer).getByTestId('agent-composer-textarea') as HTMLTextAreaElement).value,
    ).toBe('Persist across workspace and drawer');

    fireEvent.click(within(drawer).getByTestId('agent-close-btn'));
    expect(await screen.findByTestId('agent-drawer-hidden')).toHaveAttribute('hidden');
  });

  it('reconciles stale runningRunsBySession when backend omits activeRunId while protecting freshly started runs', () => {
    const store = createAgentSessionStore();
    store.setAllSessions([makeSession({ id: 'sess-stale', activeRunId: 'run-old' })]);
    expect(store.getSnapshot().runningRunsBySession['sess-stale']).toBe('run-old');

    const genBeforeRefresh = store.getRunningRunGeneration();
    store.setAllSessions([makeSession({ id: 'sess-stale' })], genBeforeRefresh);
    expect(store.getSnapshot().runningRunsBySession['sess-stale']).toBeUndefined();
    expect(store.getSnapshot().allSessions[0].activeRunId).toBeUndefined();

    const staleFetchGen = store.getRunningRunGeneration();
    store.setSessionRunningRun('sess-stale', 'run-fresh');
    store.setAllSessions([makeSession({ id: 'sess-stale' })], staleFetchGen);
    expect(store.getSnapshot().runningRunsBySession['sess-stale']).toBe('run-fresh');
    expect(store.getSnapshot().allSessions[0].activeRunId).toBe('run-fresh');
  });

  it('keeps Workspace sidebar Archived filter intact on SSE refresh and session mutations', async () => {
    const activeSess = makeSession({ id: 'sess-active', title: 'Active Chat', archived: false });
    const archivedSess = makeSession({
      id: 'sess-arch',
      title: 'Archived Chat',
      archived: true,
    });
    let subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.push(cb);
      return () => {
        subscribers = subscribers.filter((x) => x !== cb);
      };
    });
    vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost()]);
    const listSpy = vi.spyOn(AgentApi, 'listSessions').mockImplementation(async (f = {}) => {
      return f.onlyArchived ? [archivedSess] : [activeSess];
    });
    vi.spyOn(AgentApi, 'updateSession').mockResolvedValue({ ...archivedSess, pinned: true });

    render(
      <TooltipProvider>
        <AgentWorkspacePanel
          settings={defaultSettings()}
          locale="en-US"
          onOpenAgentSettings={vi.fn()}
        />
      </TooltipProvider>,
    );

    await screen.findByTestId('agent-sidebar-session-sess-active');
    fireEvent.click(screen.getByTestId('agent-sidebar-cat-archived'));
    await screen.findByTestId('agent-sidebar-session-sess-arch');
    expect(screen.queryByTestId('agent-sidebar-session-sess-active')).not.toBeInTheDocument();

    listSpy.mockClear();
    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:session', { action: 'updated', sessionId: 'sess-arch', session: archivedSess }),
      );
    });
    await waitFor(() => {
      expect(listSpy).toHaveBeenCalledWith(expect.objectContaining({ onlyArchived: true }));
    });
    expect(screen.getByTestId('agent-sidebar-session-sess-arch')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-sidebar-session-sess-active')).not.toBeInTheDocument();
  });

  it('dedups late finish after Stop, preserves buffered live deltas across session switches, restores Regenerate on error, and rewinds persisted user turn on Retry', async () => {
    const sessA = makeSession({ id: 'sess-a', title: 'Session A' });
    const sessB = makeSession({ id: 'sess-b', title: 'Session B' });
    const userMsgA: UIMessage = {
      id: 'u-a1',
      sessionId: 'sess-a',
      seq: 1,
      role: 'user',
      plainText: 'Inspect nginx',
      parts: [{ type: 'text', text: 'Inspect nginx' }],
      createdAt: new Date().toISOString(),
    };
    const assistantMsgA: UIMessage = {
      id: 'a-a1',
      sessionId: 'sess-a',
      seq: 2,
      role: 'assistant',
      plainText: 'Original reply',
      parts: [{ type: 'text', text: 'Original reply' }],
      createdAt: new Date().toISOString(),
    };

    let subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.push(cb);
      return () => {
        subscribers = subscribers.filter((x) => x !== cb);
      };
    });
    vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost()]);
    vi.spyOn(AgentApi, 'listSessions').mockResolvedValue([sessA, sessB]);
    vi.spyOn(AgentApi, 'stopRun').mockResolvedValue(undefined);
    const rewindSpy = vi.spyOn(AgentApi, 'rewindSession').mockResolvedValue({
      session: sessA,
      messages: [],
    });

    let sessAActiveRun = '';
    let sessAMsgs: UIMessage[] = [userMsgA, assistantMsgA];
    vi.spyOn(AgentApi, 'getSession').mockImplementation(async (sid) => {
      if (sid === 'sess-b') {
        return { session: sessB, messages: [] };
      }
      return {
        session: sessA,
        messages: sessAMsgs,
        activeRunId: sessAActiveRun || undefined,
      };
    });
    const sendSpy = vi.spyOn(AgentApi, 'sendMessage');

    render(
      <TooltipProvider>
        <AgentSessionStoreProvider>
          <AgentDrawer
            open={true}
            settings={defaultSettings()}
            locale="en-US"
            sharedSessionId="sess-a"
            onClose={vi.fn()}
            onOpenAgentSettings={vi.fn()}
          />
        </AgentSessionStoreProvider>
      </TooltipProvider>,
    );

    await screen.findByTestId('agent-msg-assistant-a-a1');

    sendSpy.mockRejectedValueOnce(new Error('provider 503'));
    fireEvent.click(screen.getByTestId('agent-msg-regenerate-a-a1'));
    await screen.findByTestId('agent-stream-error');
    expect(screen.getByTestId('agent-msg-assistant-a-a1')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('agent-stream-error-dismiss-btn'));

    sendSpy.mockResolvedValueOnce({
      sessionId: 'sess-a',
      runId: 'run-stop-1',
      messageId: 'u-stop-1',
    });
    const textarea = screen.getByTestId('agent-composer-textarea');
    fireEvent.change(textarea, { target: { value: 'Run that will be stopped' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(2));

    fireEvent.change(textarea, { target: { value: 'Queued behind stopped run' } });
    fireEvent.click(screen.getByTestId('agent-composer-queue-btn'));
    await screen.findByTestId('agent-queue-bar');

    fireEvent.click(screen.getByTestId('agent-composer-stop-btn'));
    await waitFor(() => expect(AgentApi.stopRun).toHaveBeenCalledWith('run-stop-1'));

    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:stream', {
          sessionId: 'sess-a',
          runId: 'run-stop-1',
          eventType: 'finish',
          stopReason: 'stop',
        }),
      );
    });
    expect(sendSpy).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('agent-queue-bar')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('agent-queue-clear-btn'));

    sessAActiveRun = 'run-live-1';
    sessAMsgs = [userMsgA];
    sendSpy.mockResolvedValueOnce({
      sessionId: 'sess-a',
      runId: 'run-live-1',
      messageId: 'u-live-1',
    });
    fireEvent.change(textarea, { target: { value: 'Stream live tokens' } });
    fireEvent.click(screen.getByTestId('agent-composer-send-btn'));
    await waitFor(() => expect(sendSpy).toHaveBeenCalledTimes(3));

    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:stream', {
          sessionId: 'sess-a',
          runId: 'run-live-1',
          messageId: 'a-live-1',
          eventType: 'part',
          part: { type: 'text', text: 'Live token chunk' },
        }),
      );
    });

    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const rowB = await screen.findByTestId('agent-history-card-sess-b');
    fireEvent.click(rowB);
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer-title').textContent).toBe('Session B');
    });

    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:stream', {
          sessionId: 'sess-a',
          runId: 'run-live-1',
          messageId: 'a-live-1',
          eventType: 'part',
          part: { type: 'text', text: ' + bg chunk' },
        }),
      );
    });

    fireEvent.click(screen.getByTestId('agent-history-toggle-btn'));
    const rowA = await screen.findByTestId('agent-history-card-sess-a');
    fireEvent.click(rowA);
    await waitFor(() => {
      expect(screen.getByTestId('agent-drawer-title').textContent).toBe('Session A');
      expect(screen.getByText(/Live token chunk \+ bg chunk/)).toBeInTheDocument();
    });

    sessAActiveRun = '';
    sessAMsgs = [userMsgA];
    await act(async () => {
      subscribers.forEach((cb) =>
        cb('agent:stream', {
          sessionId: 'sess-a',
          runId: 'run-live-1',
          eventType: 'error',
          error: 'upstream timeout',
        }),
      );
    });
    await screen.findByTestId('agent-stream-error-retry-btn');

    sendSpy.mockResolvedValueOnce({
      sessionId: 'sess-a',
      runId: 'run-retry-1',
      messageId: 'u-retry-1',
    });
    fireEvent.click(screen.getByTestId('agent-stream-error-retry-btn'));
    await waitFor(() => {
      expect(rewindSpy).toHaveBeenCalledWith('sess-a', 'u-a1');
      expect(sendSpy).toHaveBeenCalledTimes(4);
    });
  });

  it('collapses/expands exact-date groups with persistence, activity cues, smart search expansion, and Workspace<->Drawer sync', async () => {
    const now = new Date();
    const todayKey = formatLocalDateKey(now);
    const yesterdayDate = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1, 16, 20, 0);
    const yesterdayKey = formatLocalDateKey(yesterdayDate);
    const dec05Iso = new Date(2026, 11, 5, 11, 10, 0).toISOString();
    const nov28Iso = new Date(2026, 10, 28, 18, 45, 0).toISOString();

    const sessions: AgentSession[] = [
      makeSession({
        id: 'sess-pin-run',
        title: 'Pinned Active Audit',
        pinned: true,
        activeRunId: 'run-live-pin',
        updatedAt: nov28Iso,
      }),
      makeSession({
        id: 'sess-today-unread',
        title: 'Today Unread Patrol',
        unread: true,
        updatedAt: now.toISOString(),
      }),
      makeSession({
        id: 'sess-yday',
        title: 'Yesterday Relay Check',
        updatedAt: yesterdayDate.toISOString(),
      }),
      makeSession({
        id: 'sess-dec05',
        title: 'Dec05 Route Trace',
        updatedAt: dec05Iso,
      }),
      makeSession({
        id: 'sess-nov28',
        title: 'Nov28 Canary Rollout',
        updatedAt: nov28Iso,
      }),
    ];

    vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost()]);
    vi.spyOn(AgentApi, 'listSessions').mockImplementation(async (f = {}) => {
      const q = (f.query ?? '').trim().toLowerCase();
      return q ? sessions.filter((s) => s.title.toLowerCase().includes(q)) : sessions;
    });

    const sharedStore = createAgentSessionStore();
    const ws = render(
      <TooltipProvider>
        <AgentSessionStoreProvider store={sharedStore}>
          <AgentWorkspacePanel
            settings={defaultSettings()}
            locale="zh-CN"
            onOpenAgentSettings={vi.fn()}
          />
        </AgentSessionStoreProvider>
      </TooltipProvider>,
    );

    const pinnedToggle = await screen.findByTestId('agent-date-group-toggle-pinned');
    const todayToggle = screen.getByTestId(`agent-date-group-toggle-${todayKey}`);
    const yesterdayToggle = screen.getByTestId(`agent-date-group-toggle-${yesterdayKey}`);
    const dec05Toggle = screen.getByTestId('agent-date-group-toggle-2026-12-05');
    const nov28Toggle = screen.getByTestId('agent-date-group-toggle-2026-11-28');

    expect(pinnedToggle).toHaveAttribute('aria-expanded', 'true');
    expect(todayToggle).toHaveAttribute('aria-expanded', 'true');
    expect(yesterdayToggle).toHaveAttribute('aria-expanded', 'true');
    expect(dec05Toggle.textContent).toContain('2026-12-05');
    expect(nov28Toggle.textContent).toContain('2026-11-28');

    fireEvent.click(pinnedToggle);
    expect(pinnedToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-sidebar-session-sess-pin-run')).not.toBeInTheDocument();
    expect(screen.getByTestId('agent-date-group-activity-pinned')).toHaveAttribute(
      'data-activity-kind',
      'running',
    );

    fireEvent.click(todayToggle);
    expect(todayToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-sidebar-session-sess-today-unread')).not.toBeInTheDocument();
    expect(screen.getByTestId(`agent-date-group-activity-${todayKey}`)).toHaveAttribute(
      'data-activity-kind',
      'unread',
    );

    fireEvent.click(nov28Toggle);
    expect(nov28Toggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('agent-sidebar-session-sess-nov28')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agent-date-group-activity-2026-11-28')).not.toBeInTheDocument();

    const freshStore = createAgentSessionStore();
    expect(freshStore.getSnapshot().collapsedDateGroups).toEqual({
      pinned: true,
      [todayKey]: true,
      '2026-11-28': true,
    });

    const searchInput = screen.getByTestId('agent-sidebar-search-input');
    fireEvent.change(searchInput, { target: { value: 'Canary' } });
    expect(await screen.findByTestId('agent-sidebar-session-sess-nov28')).toBeInTheDocument();
    expect(screen.getByTestId('agent-date-group-toggle-2026-11-28')).toHaveAttribute(
      'aria-expanded',
      'true',
    );

    fireEvent.click(screen.getByTestId('agent-sidebar-search-clear-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('agent-date-group-toggle-2026-11-28')).toHaveAttribute(
        'aria-expanded',
        'false',
      );
      expect(screen.queryByTestId('agent-sidebar-session-sess-nov28')).not.toBeInTheDocument();
    });

    for (const el of ws.container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
    ws.unmount();

    const drawer = render(
      <TooltipProvider>
        <AgentSessionStoreProvider store={sharedStore}>
          <AgentDrawer
            open={true}
            settings={defaultSettings()}
            locale="zh-CN"
            onClose={vi.fn()}
            onOpenAgentSettings={vi.fn()}
          />
        </AgentSessionStoreProvider>
      </TooltipProvider>,
    );
    fireEvent.click(await screen.findByTestId('agent-history-toggle-btn'));
    const histView = await screen.findByTestId('agent-history-view');

    const histNov28Toggle = await within(histView).findByTestId(
      'agent-date-group-toggle-2026-11-28',
    );
    expect(histNov28Toggle).toHaveAttribute('aria-expanded', 'false');
    expect(within(histView).queryByTestId('agent-history-card-sess-nov28')).not.toBeInTheDocument();
    expect(
      within(histView).getByTestId(`agent-date-group-activity-${todayKey}`),
    ).toHaveAttribute('data-activity-kind', 'unread');

    fireEvent.click(histNov28Toggle);
    expect(histNov28Toggle).toHaveAttribute('aria-expanded', 'true');
    expect(within(histView).getByTestId('agent-history-card-sess-nov28')).toBeInTheDocument();
    expect(sharedStore.getSnapshot().collapsedDateGroups['2026-11-28']).toBeUndefined();

    for (const el of drawer.container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
    drawer.unmount();
  });

  it('supports empty Pinned hint, Recent cap=3, 1-click hover Pin/Unpin with stopPropagation, search/archived hiding, single-row rename dedup, and pinned/recent collapse sync', async () => {
    const now = new Date();
    const todayKey = formatLocalDateKey(now);
    const yesterdayDate = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1, 16, 20, 0);
    const dec05Iso = new Date(2026, 11, 5, 11, 10, 0).toISOString();
    const nov28Iso = new Date(2026, 10, 28, 18, 45, 0).toISOString();

    let allItems: AgentSession[] = [
      makeSession({
        id: 'sess-today',
        title: 'Today Active Audit',
        pinned: false,
        updatedAt: now.toISOString(),
      }),
      makeSession({
        id: 'sess-yday',
        title: 'Yesterday Relay Check',
        pinned: false,
        updatedAt: yesterdayDate.toISOString(),
      }),
      makeSession({
        id: 'sess-dec05',
        title: 'Dec05 Route Trace',
        pinned: false,
        updatedAt: dec05Iso,
      }),
      makeSession({
        id: 'sess-nov28',
        title: 'Nov28 Canary Rollout',
        pinned: false,
        updatedAt: nov28Iso,
      }),
      makeSession({
        id: 'sess-archived',
        title: 'Archived Backup Check',
        pinned: false,
        archived: true,
        updatedAt: nov28Iso,
      }),
    ];

    vi.spyOn(HostsApi, 'list').mockResolvedValue([makeHost()]);
    vi.spyOn(AgentApi, 'listSessions').mockImplementation(async (f = {}) => {
      const q = (f.query ?? '').trim().toLowerCase();
      return allItems.filter((s) => {
        if (Boolean(f.onlyArchived) !== Boolean(s.archived)) return false;
        if (q && !s.title.toLowerCase().includes(q)) return false;
        return true;
      });
    });
    const getSessionSpy = vi.spyOn(AgentApi, 'getSession').mockImplementation(async (sid) => {
      const found = allItems.find((s) => s.id === sid) ?? allItems[0];
      return { session: found, messages: [] };
    });
    const updateSpy = vi.spyOn(AgentApi, 'updateSession').mockImplementation(async (req) => {
      allItems = allItems.map((s) =>
        s.id === req.sessionId
          ? {
              ...s,
              pinned: req.pinned ?? s.pinned,
              archived: req.archived ?? s.archived,
            }
          : s,
      );
      return allItems.find((s) => s.id === req.sessionId)!;
    });
    const renameSpy = vi.spyOn(AgentApi, 'renameSession').mockImplementation(async (sid, title) => {
      allItems = allItems.map((s) => (s.id === sid ? { ...s, title } : s));
      return allItems.find((s) => s.id === sid)!;
    });

    const sharedStore = createAgentSessionStore();
    const ws = render(
      <TooltipProvider>
        <AgentSessionStoreProvider store={sharedStore}>
          <AgentWorkspacePanel
            settings={defaultSettings()}
            locale="zh-CN"
            onOpenAgentSettings={vi.fn()}
          />
        </AgentSessionStoreProvider>
      </TooltipProvider>,
    );

    const sidebar = await screen.findByTestId('agent-session-sidebar');
    await within(sidebar).findByTestId('agent-sidebar-group-pinned');
    expect(within(sidebar).getByTestId('agent-date-group-count-pinned').textContent).toBe('0');
    expect(within(sidebar).getByTestId('agent-sidebar-pinned-empty').textContent).toContain(
      '悬停会话点击图钉可置顶',
    );

    const recentGroup = within(sidebar).getByTestId('agent-sidebar-group-recent');
    expect(within(sidebar).getByTestId('agent-date-group-count-recent').textContent).toBe('3');
    expect(within(recentGroup).getByTestId('agent-recent-session-item-sess-today')).toBeInTheDocument();
    expect(within(recentGroup).getByTestId('agent-recent-session-item-sess-yday')).toBeInTheDocument();
    expect(within(recentGroup).getByTestId('agent-recent-session-item-sess-dec05')).toBeInTheDocument();
    expect(within(recentGroup).queryByTestId('agent-recent-session-item-sess-nov28')).not.toBeInTheDocument();

    expect(within(sidebar).getByTestId(`agent-date-group-divider-${todayKey}`)).toBeInTheDocument();
    expect(within(sidebar).getByTestId('agent-sidebar-session-sess-today')).toBeInTheDocument();
    expect(within(sidebar).getByTestId('agent-sidebar-session-sess-nov28')).toBeInTheDocument();

    const unpinnedRecentPinBtn = within(sidebar).getByTestId('agent-recent-pin-btn-sess-today');
    const unpinnedDatePinBtn = within(sidebar).getByTestId('agent-session-pin-btn-sess-today');
    expect(unpinnedRecentPinBtn.classList.contains('pointer-events-none')).toBe(true);
    expect(unpinnedRecentPinBtn.classList.contains('opacity-0')).toBe(true);
    expect(unpinnedDatePinBtn.classList.contains('pointer-events-none')).toBe(true);

    fireEvent.click(unpinnedRecentPinBtn);
    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith({ sessionId: 'sess-today', pinned: true });
      expect(within(sidebar).getByTestId('agent-date-group-count-pinned').textContent).toBe('1');
    });
    expect(getSessionSpy).not.toHaveBeenCalled();
    expect(within(sidebar).queryByTestId('agent-sidebar-pinned-empty')).not.toBeInTheDocument();

    const pinnedGroup = within(sidebar).getByTestId('agent-sidebar-group-pinned');
    expect(within(pinnedGroup).getByTestId('agent-sidebar-session-sess-today')).toBeInTheDocument();
    const pinnedBtn = within(pinnedGroup).getByTestId('agent-session-pin-btn-sess-today');
    expect(pinnedBtn.classList.contains('text-[var(--rh-brand-text)]')).toBe(true);
    expect(pinnedBtn.classList.contains('opacity-85')).toBe(true);
    expect(pinnedBtn.classList.contains('pointer-events-none')).toBe(false);
    expect(
      within(within(sidebar).getByTestId('agent-sidebar-group-recent')).getByTestId(
        'agent-recent-session-item-sess-nov28',
      ),
    ).toBeInTheDocument();

    fireEvent.click(pinnedBtn);
    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith({ sessionId: 'sess-today', pinned: false });
      expect(within(sidebar).getByTestId('agent-date-group-count-pinned').textContent).toBe('0');
    });
    expect(getSessionSpy).not.toHaveBeenCalled();
    expect(within(sidebar).getByTestId('agent-sidebar-pinned-empty')).toBeInTheDocument();

    fireEvent.click(within(sidebar).getByTestId('agent-recent-session-menu-sess-today'));
    fireEvent.click(await screen.findByTestId('agent-recent-action-rename-sess-today'));
    const renameInputs = within(sidebar).getAllByLabelText('重命名会话标题');
    expect(renameInputs).toHaveLength(1);
    expect(within(sidebar).getByTestId('agent-recent-rename-input-sess-today')).toBeInTheDocument();
    expect(
      within(sidebar).queryByTestId('agent-sidebar-rename-input-sess-today'),
    ).not.toBeInTheDocument();
    fireEvent.change(renameInputs[0], { target: { value: 'Today Renamed Once' } });
    fireEvent.keyDown(renameInputs[0], { key: 'Enter' });
    await waitFor(() => {
      expect(renameSpy).toHaveBeenCalledWith('sess-today', 'Today Renamed Once');
    });

    const searchInput = within(sidebar).getByTestId('agent-sidebar-search-input');
    fireEvent.change(searchInput, { target: { value: 'Renamed Once' } });
    await waitFor(() => {
      expect(within(sidebar).queryByTestId('agent-sidebar-group-recent')).not.toBeInTheDocument();
      expect(within(sidebar).queryByTestId('agent-sidebar-group-pinned')).not.toBeInTheDocument();
      expect(within(sidebar).getByTestId('agent-sidebar-session-sess-today')).toBeInTheDocument();
    });
    fireEvent.click(within(sidebar).getByTestId('agent-sidebar-search-clear-btn'));
    await within(sidebar).findByTestId('agent-sidebar-group-recent');

    fireEvent.click(within(sidebar).getByTestId('agent-sidebar-cat-archived'));
    await waitFor(() => {
      expect(within(sidebar).getByTestId('agent-sidebar-session-sess-archived')).toBeInTheDocument();
      expect(within(sidebar).queryByTestId('agent-sidebar-group-recent')).not.toBeInTheDocument();
      expect(within(sidebar).queryByTestId('agent-sidebar-group-pinned')).not.toBeInTheDocument();
    });
    fireEvent.click(within(sidebar).getByTestId('agent-sidebar-cat-all'));
    await within(sidebar).findByTestId('agent-sidebar-group-recent');

    const pinnedToggle = within(sidebar).getByTestId('agent-date-group-toggle-pinned');
    const recentToggle = within(sidebar).getByTestId('agent-date-group-toggle-recent');
    fireEvent.click(pinnedToggle);
    fireEvent.click(recentToggle);
    expect(pinnedToggle).toHaveAttribute('aria-expanded', 'false');
    expect(recentToggle).toHaveAttribute('aria-expanded', 'false');
    expect(within(sidebar).queryByTestId('agent-sidebar-pinned-empty')).not.toBeInTheDocument();
    expect(
      within(sidebar).queryByTestId('agent-recent-session-item-sess-today'),
    ).not.toBeInTheDocument();
    expect(createAgentSessionStore().getSnapshot().collapsedDateGroups).toEqual({
      pinned: true,
      recent: true,
    });

    for (const el of ws.container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
    ws.unmount();

    const drawer = render(
      <TooltipProvider>
        <AgentSessionStoreProvider store={sharedStore}>
          <AgentDrawer
            open={true}
            settings={defaultSettings()}
            locale="zh-CN"
            onClose={vi.fn()}
            onOpenAgentSettings={vi.fn()}
          />
        </AgentSessionStoreProvider>
      </TooltipProvider>,
    );
    fireEvent.click(await screen.findByTestId('agent-history-toggle-btn'));
    const histView = await screen.findByTestId('agent-history-view');
    const histPinnedToggle = await within(histView).findByTestId('agent-date-group-toggle-pinned');
    const histRecentToggle = await within(histView).findByTestId('agent-date-group-toggle-recent');
    expect(histPinnedToggle).toHaveAttribute('aria-expanded', 'false');
    expect(histRecentToggle).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(histPinnedToggle);
    fireEvent.click(histRecentToggle);
    expect(histPinnedToggle).toHaveAttribute('aria-expanded', 'true');
    expect(histRecentToggle).toHaveAttribute('aria-expanded', 'true');
    expect(within(histView).getByTestId('agent-history-pinned-empty')).toBeInTheDocument();
    expect(
      within(histView).getByTestId('agent-history-recent-item-sess-today'),
    ).toBeInTheDocument();
    expect(sharedStore.getSnapshot().collapsedDateGroups).toEqual({});

    for (const el of drawer.container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
    drawer.unmount();
  });

  it('deduplicates legacy SSH/SFTP summaries and displays human host names from matrix in AgentBatchHitlCard', () => {
    const rawCmd = 'echo "== check =="; systemctl restart sing-box';
    const view = render(
      <AgentBatchHitlCard
        isWorkspace={false}
        locale="zh-CN"
        isZhLocaleFlag={true}
        pendingBatchApprovals={[
          {
            type: 'approval-request',
            approvalId: 'batch-ssh-1',
            approvalKind: 'ssh_exec',
            summary: `Run SSH command on 1 host(s): ${rawCmd}`,
            command: rawCmd,
            riskTier: 'L1',
            canGrantSessionHost: true,
            approvalStatus: 'pending',
            hostIds: ['host-raw-1'],
            matrix: [
              { hostId: 'host-raw-1', hostName: 'HKT商宽', status: 'pending', exitCode: 0, durationMs: 0 },
            ],
          },
          {
            type: 'approval-request',
            approvalId: 'batch-sftp-2',
            approvalKind: 'sftp_transfer',
            summary: 'Write remote file host-raw-2:/etc/sing-box/config.json (.bak backup enabled)',
            remotePath: '/etc/sing-box/config.json',
            riskTier: 'L1',
            canGrantSessionHost: true,
            approvalStatus: 'pending',
            hostIds: ['host-raw-2'],
          },
        ]}
        batchExcludedIds={new Set()}
        batchBusy={false}
        showTruncatedBanner={false}
        truncatedNotice={null}
        onToggleBatchItem={vi.fn()}
        onBatchReject={vi.fn()}
        onBatchApprove={vi.fn()}
        onContinueTruncated={vi.fn()}
        onDismissTruncated={vi.fn()}
      />,
    );

    const row1 = screen.getByTestId('agent-batch-hitl-item-batch-ssh-1');
    expect(row1.textContent).toContain('SSH 命令执行');
    expect(row1.textContent).not.toContain('Run SSH command on 1 host(s)');
    expect(row1.textContent?.match(/systemctl restart sing-box/g)?.length).toBe(1);
    expect(screen.getByTestId('agent-batch-hitl-host-batch-ssh-1').textContent).toContain('HKT商宽');
    expect(row1.textContent).not.toContain('host-raw-1');

    const row2 = screen.getByTestId('agent-batch-hitl-item-batch-sftp-2');
    expect(row2.textContent).toContain('SFTP 文件写入');
    expect(screen.getByTestId('agent-batch-hitl-host-batch-sftp-2').textContent).toContain('host-raw-2');
    expect(row2.textContent?.match(/\/etc\/sing-box\/config\.json/g)?.length).toBe(1);

    fireEvent.click(screen.getByTestId('agent-batch-hitl-expand-batch-ssh-1'));
    const detail1 = screen.getByTestId('agent-batch-hitl-detail-batch-ssh-1');
    expect(detail1.textContent).toContain('hosts: HKT商宽');
    expect(detail1.textContent).not.toContain('host-raw-1');
    const detailPre = detail1.querySelector('pre.mono');
    expect(detailPre).toBeInTheDocument();
    expect(detailPre?.textContent).toContain('systemctl restart sing-box');
    expect(detailPre?.textContent).not.toContain('HKT商宽');
    expect(detailPre?.className).toContain('break-words');
    expect(detailPre?.className).not.toContain('break-all');

    for (const el of view.container.querySelectorAll('.mono, code, pre, kbd')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(el.textContent || '')).toBe(false);
    }
    view.unmount();
  });

  it('opens a right-click context menu on date group headers supporting archive and confirmed batch delete', async () => {
    const onToggle = vi.fn();
    const onArchiveGroup = vi.fn().mockResolvedValue(undefined);
    const onDeleteGroup = vi.fn().mockResolvedValue(undefined);
    const sess1 = makeSession({
      id: 'sess-d-1',
      title: 'Dec 6 Task A',
      pinned: true,
      updatedAt: '2026-12-06T09:00:00.000Z',
    });
    const sess2 = makeSession({
      id: 'sess-d-2',
      title: 'Dec 6 Task B',
      updatedAt: '2026-12-06T12:00:00.000Z',
    });
    const group = {
      id: 'date:2026-12-06',
      kind: 'date' as const,
      dateKey: '2026-12-06',
      items: [sess1, sess2],
    };

    render(
      <AgentDateGroupHeader
        group={group}
        isCollapsed={true}
        hasRunning={false}
        hasUnread={false}
        locale="zh-CN"
        onToggle={onToggle}
        onArchiveGroup={onArchiveGroup}
        onDeleteGroup={onDeleteGroup}
      />,
    );

    const trigger = screen.getByTestId('agent-date-group-toggle-date:2026-12-06');
    fireEvent.contextMenu(trigger);

    const archiveItem = await screen.findByTestId('agent-date-group-ctx-archive-date:2026-12-06');
    expect(archiveItem.textContent).toContain('归档全部会话 (2)');
    fireEvent.click(archiveItem);
    await waitFor(() => expect(onArchiveGroup).toHaveBeenCalledWith(group));

    fireEvent.contextMenu(trigger);
    const deleteItem = await screen.findByTestId('agent-date-group-ctx-delete-date:2026-12-06');
    expect(deleteItem.textContent).toContain('删除全部会话 (2)');
    fireEvent.click(deleteItem);

    const dialog = await screen.findByTestId('agent-date-group-delete-dialog-date:2026-12-06');
    expect(dialog.textContent).toContain('2026-12-06');
    expect(dialog.textContent).toContain('其中包含 1 条置顶会话');
    fireEvent.click(screen.getByTestId('agent-date-group-delete-dialog-date:2026-12-06-confirm'));
    await waitFor(() => expect(onDeleteGroup).toHaveBeenCalledWith(group));
  });
});
