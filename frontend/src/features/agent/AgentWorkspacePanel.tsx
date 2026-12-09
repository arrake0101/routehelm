import { PanelLeftOpenIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button } from '@/components/ui';
import type {
  AgentContextRef,
  AgentContextSeed,
  AgentSession,
  AgentSessionCategory,
} from '@/lib/agent-types';
import type { CredentialMeta, HostRecord } from '@/lib/bridge';
import { translate, translateWithFallback } from '@/lib/i18n';
import type { HITLApprovalCard, Settings } from '@/lib/settings-schema';
import {
  AgentDrawer,
  type AgentDrawerHandle,
  type AgentUiNavDirective,
} from './AgentDrawer';
import { AgentSessionSidebar } from './AgentSessionSidebar';
import {
  AgentSessionStoreProvider,
  useAgentSessionStore,
  useAgentStoreSelector,
  type SessionDateGroup,
} from './agentSessionStore';

export interface AgentWorkspacePanelProps {
  settings: Settings;
  locale: string;
  credentials?: CredentialMeta[];
  hostsRefreshTick?: number;
  contextSeed?: AgentContextSeed | null;
  sharedSessionId?: string;
  sharedSessionSyncNonce?: number;
  initialDraft?: string;
  sharedContextRefs?: AgentContextRef[];
  composerFocusTick?: number;
  onOpenAgentSettings: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onOpenProxy?: () => void;
  onJumpToFlow?: (slug: string, stepId?: string) => boolean | void | Promise<boolean | void>;
  onOpenFlowRun?: (slug: string, runId: string) => void;
  onUiNav?: (directive: AgentUiNavDirective) => void;
  onUnreadCronChange?: (count: number) => void;
  onSettingsHitlRequired?: (card: HITLApprovalCard) => void;
  onActiveSessionChange?: (sessionId: string) => void;
  onDraftChange?: (draft: string) => void;
  onContextRefsChange?: (refs: AgentContextRef[]) => void;
  onConsumeSeed?: (nonce: number) => void;
  onHostsLoaded?: (hosts: HostRecord[]) => void;
}

const NOOP_CLOSE = () => {};

function AgentWorkspacePanelInner({
  settings,
  locale,
  credentials,
  hostsRefreshTick = 0,
  contextSeed = null,
  sharedSessionId = '',
  sharedSessionSyncNonce = 0,
  initialDraft = '',
  sharedContextRefs,
  composerFocusTick = 0,
  onOpenAgentSettings,
  onJumpToHost,
  onOpenSubscriptions,
  onOpenProxy,
  onJumpToFlow,
  onOpenFlowRun,
  onUiNav,
  onUnreadCronChange,
  onSettingsHitlRequired,
  onActiveSessionChange,
  onDraftChange,
  onContextRefsChange,
  onConsumeSeed,
  onHostsLoaded,
}: AgentWorkspacePanelProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const store = useAgentSessionStore();
  const drawerRef = useRef<AgentDrawerHandle | null>(null);

  const hosts = useAgentStoreSelector(store, (s) => s.hosts);
  const hostsLoaded = useAgentStoreSelector(store, (s) => s.hostsLoaded);
  const allSessions = useAgentStoreSelector(store, (s) => s.allSessions);
  const historySessions = useAgentStoreSelector(store, (s) => s.historySessions);
  const activeSessionId = useAgentStoreSelector(store, (s) => s.activeSessionId);
  const loadingSessionId = useAgentStoreSelector(store, (s) => s.loadingSessionId);
  const runningRunsBySession = useAgentStoreSelector(store, (s) => s.runningRunsBySession);
  const unreadCronCount = useAgentStoreSelector(store, (s) => s.unreadCronCount);
  const sidebarCollapsed = useAgentStoreSelector(store, (s) => s.workspaceSidebarCollapsed);
  const collapsedDateGroups = useAgentStoreSelector(store, (s) => s.collapsedDateGroups);

  const [selectedHostId, setSelectedHostId] = useState<string>('');
  const [mobileSidebarOpen, setMobileSidebarOpen] = useState(false);
  const [sidebarCategory, setSidebarCategory] = useState<'all' | AgentSessionCategory>('all');
  const [sidebarQuery, setSidebarQuery] = useState('');
  const [sidebarShowArchived, setSidebarShowArchived] = useState(false);
  const [sidebarError, setSidebarError] = useState('');
  const [busySessionId, setBusySessionId] = useState('');

  const hasFilterActive =
    sidebarCategory !== 'all' || sidebarQuery.trim() !== '' || sidebarShowArchived;
  const visibleSessions = hasFilterActive ? historySessions : allSessions;

  useEffect(() => {
    if (!mobileSidebarOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        setMobileSidebarOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [mobileSidebarOpen]);

  useEffect(() => {
    if (!hostsLoaded || !selectedHostId) return;
    if (!hosts.some((h) => h.id === selectedHostId)) {
      setSelectedHostId('');
    }
  }, [hosts, hostsLoaded, selectedHostId]);

  const filterSyncInitRef = useRef(false);
  useEffect(() => {
    if (!filterSyncInitRef.current) {
      filterSyncInitRef.current = true;
      return;
    }
    const trimmed = sidebarQuery.trim();
    const run = () => {
      void drawerRef.current?.refreshHistorySessions({
        category: sidebarCategory,
        query: trimmed,
        showArchived: sidebarShowArchived,
      });
    };
    if (trimmed) {
      const timer = setTimeout(run, 180);
      return () => clearTimeout(timer);
    }
    run();
    return undefined;
  }, [sidebarCategory, sidebarQuery, sidebarShowArchived]);

  const selectedHost = useMemo(
    () => (selectedHostId ? hosts.find((h) => h.id === selectedHostId) ?? null : null),
    [hosts, selectedHostId],
  );

  const handleSidebarNewChat = useCallback(() => {
    setSelectedHostId('');
    setMobileSidebarOpen(false);
    setSidebarError('');
    drawerRef.current?.startNewChat();
  }, []);

  const handleSelectSession = useCallback((sid: string) => {
    setMobileSidebarOpen(false);
    setSidebarError('');
    drawerRef.current?.selectSession(sid);
  }, []);

  const runSessionAction = useCallback(
    async (sid: string, fn: () => Promise<void>) => {
      setBusySessionId(sid);
      setSidebarError('');
      try {
        await fn();
      } catch (e) {
        setSidebarError(e instanceof Error ? e.message : String(e));
      } finally {
        setBusySessionId('');
      }
    },
    [],
  );

  const handlePinToggle = useCallback(
    (s: AgentSession) => {
      void runSessionAction(s.id, async () => {
        await drawerRef.current?.togglePinSession(s);
      });
    },
    [runSessionAction],
  );

  const handleRename = useCallback(
    (sid: string, title: string) => {
      void runSessionAction(sid, async () => {
        await drawerRef.current?.renameSession(sid, title);
      });
    },
    [runSessionAction],
  );

  const handleArchiveToggle = useCallback(
    (s: AgentSession) => {
      void runSessionAction(s.id, async () => {
        await drawerRef.current?.toggleArchiveSession(s);
      });
    },
    [runSessionAction],
  );

  const handleDelete = useCallback(
    (sid: string) => {
      void runSessionAction(sid, async () => {
        await drawerRef.current?.deleteSession(sid);
      });
    },
    [runSessionAction],
  );

  const handleArchiveGroup = useCallback(
    async (group: SessionDateGroup) => {
      await runSessionAction(`group:${group.id}`, async () => {
        await drawerRef.current?.batchArchiveSessions(group.items, true);
      });
    },
    [runSessionAction],
  );

  const handleUnarchiveGroup = useCallback(
    async (group: SessionDateGroup) => {
      await runSessionAction(`group:${group.id}`, async () => {
        await drawerRef.current?.batchArchiveSessions(group.items, false);
      });
    },
    [runSessionAction],
  );

  const handleUnpinGroup = useCallback(
    async (group: SessionDateGroup) => {
      await runSessionAction(`group:${group.id}`, async () => {
        await drawerRef.current?.batchUnpinSessions(group.items);
      });
    },
    [runSessionAction],
  );

  const handleDeleteGroup = useCallback(async (group: SessionDateGroup) => {
    setBusySessionId(`group:${group.id}`);
    setSidebarError('');
    try {
      await drawerRef.current?.batchDeleteSessions(group.items.map((s) => s.id));
    } catch (e) {
      setSidebarError(e instanceof Error ? e.message : String(e));
      throw e;
    } finally {
      setBusySessionId('');
    }
  }, []);

  const handleExport = useCallback(
    async (sid: string, format: 'md' | 'json') => {
      await runSessionAction(sid, async () => {
        await drawerRef.current?.exportSession(sid, format);
      });
    },
    [runSessionAction],
  );

  const handleSelectSidebarHost = useCallback((host: HostRecord) => {
    setSelectedHostId((prev) => (prev === host.id ? '' : host.id));
    setMobileSidebarOpen(false);
  }, []);

  const handleClearSidebarHost = useCallback(() => {
    setSelectedHostId('');
  }, []);

  const handleToggleDateGroup = useCallback(
    (groupId: string) => {
      store.toggleDateGroupCollapsed(groupId);
    },
    [store],
  );

  const toggleHostsAria = translateWithFallback(
    locale,
    'core.agent.convSidebar.toggleHostsAria',
    '打开侧栏',
    'Toggle sidebar',
  );

  const mobileHeaderLeft = (
    <button
      type="button"
      aria-label={toggleHostsAria}
      aria-expanded={mobileSidebarOpen}
      data-testid="agent-workspace-mobile-hosts-btn"
      onClick={() => setMobileSidebarOpen((v) => !v)}
      className="inline-flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] transition-colors hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)] md:hidden"
    >
      <PanelLeftOpenIcon className="h-3.5 w-3.5" aria-hidden="true" />
    </button>
  );

  const desktopHeaderLeft = sidebarCollapsed ? (
    <Button
      type="button"
      size="icon"
      variant="ghost"
      aria-label={t('agent.sidebar.expand')}
      title={t('agent.sidebar.expand')}
      data-testid="agent-workspace-sidebar-expand-btn"
      onClick={() => store.setWorkspaceSidebarCollapsed(false)}
      className="hidden h-7 w-7 shrink-0 text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)] md:inline-flex"
    >
      <PanelLeftOpenIcon className="h-3.5 w-3.5" aria-hidden="true" />
    </Button>
  ) : null;

  return (
    <div
      className="rh-conv-workspace relative flex min-h-0 min-w-0 flex-1 overflow-hidden bg-[var(--rh-bg-canvas)]"
      data-testid="agent-workspace-panel"
    >
      <aside
        aria-label={t('agent.sidebar.sessionsTitle')}
        aria-hidden={sidebarCollapsed}
        data-testid="agent-workspace-sidebar"
        data-collapsed={sidebarCollapsed ? 'true' : 'false'}
        className={`rh-conv-sidebar hidden shrink-0 flex-col border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] transition-[width,padding] duration-150 ${
          sidebarCollapsed ? 'is-collapsed md:hidden' : 'w-[264px] p-2.5 md:flex'
        }`}
      >
        <AgentSessionSidebar
          sessions={visibleSessions}
          runningRunsBySession={runningRunsBySession}
          activeSessionId={activeSessionId}
          loadingSessionId={loadingSessionId}
          unreadCronCount={unreadCronCount}
          categoryFilter={sidebarCategory}
          searchQuery={sidebarQuery}
          showArchived={sidebarShowArchived}
          busySessionId={busySessionId}
          errorMessage={sidebarError}
          hosts={hosts}
          selectedHostId={selectedHostId}
          locale={locale}
          collapsedDateGroups={collapsedDateGroups}
          onToggleDateGroup={handleToggleDateGroup}
          onNewChat={handleSidebarNewChat}
          onCollapseDesktop={() => store.setWorkspaceSidebarCollapsed(true)}
          onSelectSession={handleSelectSession}
          onCategoryChange={setSidebarCategory}
          onSearchChange={setSidebarQuery}
          onShowArchivedChange={setSidebarShowArchived}
          onPinToggle={handlePinToggle}
          onRename={handleRename}
          onArchiveToggle={handleArchiveToggle}
          onDelete={handleDelete}
          onArchiveGroup={handleArchiveGroup}
          onUnarchiveGroup={handleUnarchiveGroup}
          onUnpinGroup={handleUnpinGroup}
          onDeleteGroup={handleDeleteGroup}
          onExport={handleExport}
          onDismissError={() => setSidebarError('')}
          onSelectHost={handleSelectSidebarHost}
        />
      </aside>

      {mobileSidebarOpen && (
        <div
          className="fixed inset-0 z-40 flex md:hidden"
          role="dialog"
          aria-modal="true"
          aria-label={t('agent.sidebar.sessionsTitle')}
          data-testid="agent-workspace-mobile-hosts-drawer"
        >
          <div className="flex h-full w-[280px] max-w-[84vw] flex-col border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 shadow-[var(--rh-shadow-modal)]">
            <AgentSessionSidebar
              sessions={visibleSessions}
              runningRunsBySession={runningRunsBySession}
              activeSessionId={activeSessionId}
              loadingSessionId={loadingSessionId}
              unreadCronCount={unreadCronCount}
              categoryFilter={sidebarCategory}
              searchQuery={sidebarQuery}
              showArchived={sidebarShowArchived}
              busySessionId={busySessionId}
              errorMessage={sidebarError}
              hosts={hosts}
              selectedHostId={selectedHostId}
              locale={locale}
              isMobileOverlay={true}
              collapsedDateGroups={collapsedDateGroups}
              onToggleDateGroup={handleToggleDateGroup}
              onNewChat={handleSidebarNewChat}
              onCloseMobile={() => setMobileSidebarOpen(false)}
              onSelectSession={handleSelectSession}
              onCategoryChange={setSidebarCategory}
              onSearchChange={setSidebarQuery}
              onShowArchivedChange={setSidebarShowArchived}
              onPinToggle={handlePinToggle}
              onRename={handleRename}
              onArchiveToggle={handleArchiveToggle}
              onDelete={handleDelete}
              onArchiveGroup={handleArchiveGroup}
              onUnarchiveGroup={handleUnarchiveGroup}
              onUnpinGroup={handleUnpinGroup}
              onDeleteGroup={handleDeleteGroup}
              onExport={handleExport}
              onDismissError={() => setSidebarError('')}
              onSelectHost={handleSelectSidebarHost}
            />
          </div>
          <button
            type="button"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setMobileSidebarOpen(false)}
            className="flex-1 cursor-default bg-black/25"
          />
        </div>
      )}

      <div className="rh-conv-stage flex min-h-0 min-w-0 flex-1 flex-col">
        <AgentDrawer
          ref={drawerRef}
          open={true}
          mode="workspace"
          settings={settings}
          locale={locale}
          credentials={credentials}
          focusedHostId={selectedHostId}
          sidebarHost={selectedHost}
          hideDesktopNewChat={!sidebarCollapsed}
          hideDesktopHistoryToggle={!sidebarCollapsed}
          mobileHeaderLeft={mobileHeaderLeft}
          desktopHeaderLeft={desktopHeaderLeft}
          contextSeed={contextSeed}
          sharedSessionId={sharedSessionId}
          sharedSessionSyncNonce={sharedSessionSyncNonce}
          initialDraft={initialDraft}
          sharedContextRefs={sharedContextRefs}
          externalFocusTick={composerFocusTick}
          hostsRefreshTick={hostsRefreshTick}
          onClose={NOOP_CLOSE}
          onNewChat={handleClearSidebarHost}
          onClearSidebarHost={handleClearSidebarHost}
          onOpenAgentSettings={onOpenAgentSettings}
          onJumpToHost={onJumpToHost}
          onOpenSubscriptions={onOpenSubscriptions}
          onOpenProxy={onOpenProxy}
          onJumpToFlow={onJumpToFlow}
          onOpenFlowRun={onOpenFlowRun}
          onUiNav={onUiNav}
          onUnreadCronChange={onUnreadCronChange}
          onSettingsHitlRequired={onSettingsHitlRequired}
          onActiveSessionChange={onActiveSessionChange}
          onDraftChange={onDraftChange}
          onContextRefsChange={onContextRefsChange}
          onConsumeSeed={onConsumeSeed}
          onHostsLoaded={onHostsLoaded}
        />
      </div>
    </div>
  );
}

function AgentWorkspacePanelImpl(props: AgentWorkspacePanelProps): React.ReactElement {
  return (
    <AgentSessionStoreProvider>
      <AgentWorkspacePanelInner {...props} />
    </AgentSessionStoreProvider>
  );
}

export const AgentWorkspacePanel = memo(AgentWorkspacePanelImpl);
AgentWorkspacePanel.displayName = 'AgentWorkspacePanel';
