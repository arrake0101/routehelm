import {
  CheckIcon,
  CopyIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  ServerIcon,
  TerminalIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  ConfirmDialog,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
} from '@/components/ui';
import { HostsApi, SshApi } from '@/lib/bridge/host';
import type {
  ActiveSessionInfo,
  CredentialMeta,
  HostRecord,
} from '@/lib/bridge/types';
import { formatHostPort, formatUserHostPort, normalizeSshRouteMode } from '@/lib/host-format';
import { resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import type { HostTelemetryFrame, ProbeHubStatus } from '@/lib/probe-types';
import {
  getHostProbeStage,
  setHostProbeStage,
  useHostProbeStage,
  useHostTelemetry,
} from '@/lib/runtime-stores';
import type { Settings, TerminalSnippet } from '@/lib/settings-schema';
import { HostOverviewTab } from './HostOverviewTab';
import { preloadTerminalEngine, resetHostTerminal } from './sshSessionPool';
import { VpsTreeSidebar, type TagFilter } from './VpsTreeSidebar';

const loadSshTerminalTab = () =>
  import('./SshTerminalTab').then((m) => ({ default: m.SshTerminalTab }));
const loadSftpFilesTab = () =>
  import('./SftpFilesTab').then((m) => ({ default: m.SftpFilesTab }));
const loadHostFlowsLogsTab = () =>
  import('./HostFlowsLogsTab').then((m) => ({ default: m.HostFlowsLogsTab }));
const loadAddHostModal = () =>
  import('./AddHostModal').then((m) => ({ default: m.AddHostModal }));
const loadEditHostModal = () =>
  import('./EditHostModal').then((m) => ({ default: m.EditHostModal }));

const LazySshTerminalTab = lazy(loadSshTerminalTab);
const LazySftpFilesTab = lazy(loadSftpFilesTab);
const LazyHostFlowsLogsTab = lazy(loadHostFlowsLogsTab);
const LazyAddHostModal = lazy(loadAddHostModal);
const LazyEditHostModal = lazy(loadEditHostModal);

export function prefetchSshTerminalTab(): void {
  void loadSshTerminalTab().catch(() => {});
}

export type HostTabId = 'overview' | 'ssh' | 'sftp' | 'logs';

export interface HostWorkbenchProps {
  locale: string;
  effectiveMode: 'light' | 'dark';
  settings: Settings;
  credentials: CredentialMeta[];
  selectedHostId: string;
  checkedHostIds?: Set<string>;
  activeTab: HostTabId;
  addModalRequestTick?: number;
  refreshTick?: number;
  telemetryByHost?: Record<string, HostTelemetryFrame>;
  probeHubStatus?: ProbeHubStatus | null;
  onSelectHost: (hostId: string) => void;
  onCheckedHostIdsChange?: (next: Set<string>) => void;
  onChangeTab: (tab: HostTabId) => void;
  onHostsLoaded?: (hosts: HostRecord[]) => void;
  onActiveSessionsChange: (sessions: ActiveSessionInfo[]) => void;
  onRefreshVault: () => void;
  onOpenVaultSettings: () => void;
  onOpenProbeHubSettings?: () => void;
  onSaveTerminalSnippets?: (snippets: TerminalSnippet[]) => Promise<void> | void;
  onRunWorkflow: (hostIds: string[]) => void;
  onLaunchFiveStepProvision?: (host: HostRecord) => void;
  onLaunchReadOnlyInspect?: (host: HostRecord) => void;
  onOpenWorkflowRun?: (slug: string, runId: string, hostId: string) => void;
  onAskAgent: (payload: {
    hostIds: string[];
    prompt: string;
    startNewChat?: boolean;
    suppressSeedCard?: boolean;
  }) => void;
}

function HostWorkbenchImpl({
  locale,
  effectiveMode,
  settings,
  credentials,
  selectedHostId,
  checkedHostIds: controlledCheckedHostIds,
  activeTab,
  addModalRequestTick = 0,
  refreshTick = 0,
  telemetryByHost,
  probeHubStatus,
  onSelectHost,
  onCheckedHostIdsChange,
  onChangeTab,
  onHostsLoaded,
  onActiveSessionsChange,
  onRefreshVault,
  onOpenVaultSettings,
  onOpenProbeHubSettings,
  onSaveTerminalSnippets,
  onRunWorkflow,
  onLaunchFiveStepProvision,
  onLaunchReadOnlyInspect,
  onOpenWorkflowRun,
  onAskAgent,
}: HostWorkbenchProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [activeSessions, setActiveSessions] = useState<ActiveSessionInfo[]>([]);
  const [uncontrolledCheckedHostIds, setUncontrolledCheckedHostIds] = useState<Set<string>>(() => new Set());
  const checkedHostIds = controlledCheckedHostIds ?? uncontrolledCheckedHostIds;
  const setCheckedHostIds = useCallback(
    (updater: Set<string> | ((prev: Set<string>) => Set<string>)) => {
      if (onCheckedHostIdsChange) {
        const next = typeof updater === 'function' ? updater(checkedHostIds) : updater;
        onCheckedHostIdsChange(next);
      } else {
        setUncontrolledCheckedHostIds(updater);
      }
    },
    [checkedHostIds, onCheckedHostIdsChange],
  );
  const [searchQuery, setSearchQuery] = useState('');
  const [tagFilter, setTagFilter] = useState<TagFilter>('all');
  const [treeCollapsed, setTreeCollapsed] = useState(false);
  const [addModalOpen, setAddModalOpen] = useState(false);
  const [addModalMounted, setAddModalMounted] = useState(false);
  const [editingHost, setEditingHost] = useState<HostRecord | null>(null);
  const [editModalMounted, setEditModalMounted] = useState(false);
  const [deleteTargetHost, setDeleteTargetHost] = useState<HostRecord | null>(null);
  const [deletingHost, setDeletingHost] = useState(false);
  const [probingHostIds, setProbingHostIds] = useState<Set<string>>(() => new Set());
  const [auditingHostIds, setAuditingHostIds] = useState<Set<string>>(() => new Set());
  const [probingDirectHostIds, setProbingDirectHostIds] = useState<Set<string>>(() => new Set());
  const [copiedTargetHostId, setCopiedTargetHostId] = useState('');
  const [workbenchError, setWorkbenchError] = useState('');

  const selectedHostIdRef = useRef(selectedHostId);
  selectedHostIdRef.current = selectedHostId;
  const onHostsLoadedRef = useRef(onHostsLoaded);
  onHostsLoadedRef.current = onHostsLoaded;
  const refreshInFlightRef = useRef(false);
  const refreshQueuedRef = useRef(false);

  const refreshHostsAndSessions = useCallback(async () => {
    if (refreshInFlightRef.current) {
      refreshQueuedRef.current = true;
      return;
    }
    refreshInFlightRef.current = true;
    try {
      do {
        refreshQueuedRef.current = false;
        const [hList, sList] = await Promise.all([HostsApi.list(), SshApi.listActiveSessions()]);
        setHosts(hList);
        onHostsLoadedRef.current?.(hList);
        setActiveSessions(sList);
        onActiveSessionsChange(sList);
        const curSelected = selectedHostIdRef.current;
        if (hList.length === 0) {
          if (curSelected) {
            onSelectHost('');
          }
        } else if (!curSelected || !hList.some((h) => h.id === curSelected)) {
          onSelectHost(hList[0].id);
        }
      } while (refreshQueuedRef.current);
    } catch {
      // ignore transient errors
    } finally {
      refreshInFlightRef.current = false;
    }
  }, [onActiveSessionsChange, onSelectHost]);

  const handleSessionStateChanged = useCallback(() => {
    void refreshHostsAndSessions();
  }, [refreshHostsAndSessions]);

  useEffect(() => {
    void refreshHostsAndSessions();
  }, [refreshHostsAndSessions, refreshTick]);

  useEffect(() => {
    if (addModalRequestTick > 0) {
      setAddModalOpen(true);
    }
  }, [addModalRequestTick]);

  useEffect(() => {
    if (addModalOpen) {
      setAddModalMounted(true);
    }
  }, [addModalOpen]);

  useEffect(() => {
    if (editingHost) {
      setEditModalMounted(true);
    }
  }, [editingHost]);

  const selectedHost = hosts.find((h) => h.id === selectedHostId) ?? hosts[0] ?? null;
  const selectedHostIdForHooks = selectedHost?.id ?? '';
  const selectedHostProbeStage = useHostProbeStage(selectedHostIdForHooks);
  const selectedHostTelemetry = useHostTelemetry(
    selectedHostIdForHooks,
    telemetryByHost !== undefined
      ? (selectedHostIdForHooks ? (telemetryByHost[selectedHostIdForHooks] ?? null) : null)
      : undefined,
  );
  const isSelectedProbing = Boolean(
    selectedHost &&
      (probingHostIds.has(selectedHost.id) || selectedHostProbeStage?.probing),
  );
  const isSelectedAuditing = Boolean(selectedHost && auditingHostIds.has(selectedHost.id));
  const isSelectedProbingDirect = Boolean(
    selectedHost && probingDirectHostIds.has(selectedHost.id),
  );
  const activeSshHostIds = useMemo(
    () => new Set(activeSessions.map((s) => s.hostId)),
    [activeSessions],
  );
  const activeSshHostIdList = useMemo(() => Array.from(activeSshHostIds), [activeSshHostIds]);

  const handlePrefetchSshTab = useCallback(() => {
    prefetchSshTerminalTab();
    void preloadTerminalEngine().catch(() => {});
  }, []);

  const handleToggleCheck = (hostId: string) => {
    setCheckedHostIds((prev) => {
      const next = new Set(prev);
      if (next.has(hostId)) next.delete(hostId);
      else next.add(hostId);
      return next;
    });
  };

  const handleToggleCheckAllVisible = (visibleIds: string[]) => {
    setCheckedHostIds((prev) => {
      const allSelected = visibleIds.length > 0 && visibleIds.every((id) => prev.has(id));
      const next = new Set(prev);
      if (allSelected) {
        for (const id of visibleIds) next.delete(id);
      } else {
        for (const id of visibleIds) next.add(id);
      }
      return next;
    });
  };

  const handleProbe = async (hostId: string) => {
    if (!hostId || probingHostIds.has(hostId)) return;
    setProbingHostIds((prev) => new Set(prev).add(hostId));
    setWorkbenchError('');
    const prevSeq = getHostProbeStage(hostId)?.probeSeq ?? 0;
    setHostProbeStage(hostId, {
      stage: 'started',
      probing: true,
      probeSeq: prevSeq,
      updatedAt: Date.now(),
    });
    try {
      const snap = await HostsApi.probe(hostId);
      if (snap?.stale && snap?.error) {
        setWorkbenchError(snap.error);
      }
      await refreshHostsAndSessions();
    } catch (e) {
      setWorkbenchError(e instanceof Error ? e.message : String(e));
    } finally {
      setProbingHostIds((prev) => {
        const next = new Set(prev);
        next.delete(hostId);
        return next;
      });
      const latestStage = getHostProbeStage(hostId);
      if (latestStage?.probing) {
        setHostProbeStage(hostId, {
          stage: 'done',
          probing: false,
          probeSeq: latestStage.probeSeq,
          updatedAt: Date.now(),
        });
      }
    }
  };

  const handleRunReadOnlyAudit = async (hostId: string) => {
    if (!hostId || auditingHostIds.has(hostId) || probingHostIds.has(hostId)) return;
    setAuditingHostIds((prev) => new Set(prev).add(hostId));
    setWorkbenchError('');
    const prevSeq = getHostProbeStage(hostId)?.probeSeq ?? 0;
    setHostProbeStage(hostId, {
      stage: 'started',
      probing: true,
      probeSeq: prevSeq,
      updatedAt: Date.now(),
    });
    try {
      const snap = await HostsApi.runReadOnlyAudit(hostId);
      if (snap?.stale && snap?.error) {
        setWorkbenchError(snap.error);
      }
      await refreshHostsAndSessions();
    } catch (e) {
      setWorkbenchError(e instanceof Error ? e.message : String(e));
    } finally {
      setAuditingHostIds((prev) => {
        const next = new Set(prev);
        next.delete(hostId);
        return next;
      });
      const latestStage = getHostProbeStage(hostId);
      if (latestStage?.probing) {
        setHostProbeStage(hostId, {
          stage: 'done',
          probing: false,
          probeSeq: latestStage.probeSeq,
          updatedAt: Date.now(),
        });
      }
    }
  };

  const handleProbeDirect = async (hostId: string) => {
    if (!hostId || probingDirectHostIds.has(hostId)) return;
    setProbingDirectHostIds((prev) => new Set(prev).add(hostId));
    setWorkbenchError('');
    try {
      await HostsApi.probePhysicalDirect(hostId);
      await refreshHostsAndSessions();
    } catch (e) {
      setWorkbenchError(e instanceof Error ? e.message : String(e));
    } finally {
      setProbingDirectHostIds((prev) => {
        const next = new Set(prev);
        next.delete(hostId);
        return next;
      });
    }
  };

  const handleCopyHeaderTarget = (host: HostRecord) => {
    const target = formatHostPort(host.host, host.port);
    if (!target || typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return;
    void navigator.clipboard
      .writeText(target)
      .then(() => {
        setCopiedTargetHostId(host.id);
        window.setTimeout(() => {
          setCopiedTargetHostId((cur) => (cur === host.id ? '' : cur));
        }, 1400);
      })
      .catch(() => {});
  };

  const requestDeleteHost = (hostId: string) => {
    const target = hosts.find((h) => h.id === hostId) ?? null;
    if (target) {
      setDeleteTargetHost(target);
    }
  };

  const handleConfirmDeleteHost = async () => {
    if (!deleteTargetHost || deletingHost) return;
    const hostId = deleteTargetHost.id;
    setWorkbenchError('');
    setDeletingHost(true);
    try {
      await HostsApi.delete(hostId);
      resetHostTerminal(hostId);
      setCheckedHostIds((prev) => {
        const next = new Set(prev);
        next.delete(hostId);
        return next;
      });
      setDeleteTargetHost(null);
      onRefreshVault();
      await refreshHostsAndSessions();
    } catch (e) {
      setWorkbenchError(e instanceof Error ? e.message : String(e));
      setDeleteTargetHost(null);
    } finally {
      setDeletingHost(false);
    }
  };

  return (
    <div className="rh-host-workbench" data-testid="host-workbench">
      <VpsTreeSidebar
        hosts={hosts}
        selectedHostId={selectedHost?.id ?? ''}
        checkedHostIds={checkedHostIds}
        activeSshHostIds={activeSshHostIds}
        telemetryByHost={telemetryByHost}
        searchQuery={searchQuery}
        tagFilter={tagFilter}
        collapsed={treeCollapsed}
        locale={locale}
        onToggleCollapse={() => setTreeCollapsed((v) => !v)}
        onSelectHost={onSelectHost}
        onToggleCheck={handleToggleCheck}
        onToggleCheckAllVisible={handleToggleCheckAllVisible}
        onSearchChange={setSearchQuery}
        onTagFilterChange={setTagFilter}
        onOpenAddModal={() => setAddModalOpen(true)}
        onEditHost={(h) => setEditingHost(h)}
        onProbeHost={(id) => void handleProbe(id)}
        onOpenSsh={(id) => {
          onSelectHost(id);
          onChangeTab('ssh');
        }}
        onDeleteHost={requestDeleteHost}
        onBatchWorkflow={(ids) => onRunWorkflow(ids)}
        onBatchAgent={(ids) => {
          const names = ids
            .map((id) => hosts.find((h) => h.id === id)?.name ?? id)
            .map((n) => `@${n}`)
            .join(' ');
          onAskAgent({ hostIds: ids, prompt: `${names} ` });
        }}
      />

      <div className="rh-center">
        {!selectedHost ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
            <ServerIcon className="h-8 w-8 text-[var(--rh-primary)]" />
            <div className="text-[14px] font-semibold text-[var(--rh-text-primary)]">
              {t('host.header.noHostTitle')}
            </div>
            <div className="max-w-[380px] text-[12px] text-[var(--rh-text-muted)]">
              {t('host.header.noHostDesc')}
            </div>
            <Button
              size="sm"
              variant="primary"
              aria-label={t('host.tree.add')}
              onClick={() => setAddModalOpen(true)}
            >
              <PlusIcon className="h-3.5 w-3.5" />
              <span>{t('host.tree.add').replace(/^\+\s*/, '')}</span>
            </Button>
          </div>
        ) : (
          <>
            {workbenchError && (
              <div className="px-3.5 pt-2.5">
                <Alert variant="danger" data-testid="host-workbench-error">
                  <span className="min-w-0 flex-1">{workbenchError}</span>
                  <Button
                    size="xs"
                    variant="ghost"
                    aria-label={t('core.agent.drawer.close')}
                    data-testid="host-workbench-error-dismiss"
                    onClick={() => setWorkbenchError('')}
                  >
                    <XIcon className="h-3.5 w-3.5" />
                  </Button>
                </Alert>
              </div>
            )}
            <div className="rh-pane-header">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                {(() => {
                  const statusDotCls = selectedHostTelemetry
                    ? selectedHostTelemetry.online
                      ? 'bg-[var(--rh-success)] ring-2 ring-[var(--rh-success-soft)]'
                      : 'bg-[var(--rh-danger)]'
                    : selectedHost.status === 'online'
                      ? 'bg-[var(--rh-success)]'
                      : selectedHost.status === 'offline' ||
                          selectedHost.status === 'auth_failed' ||
                          selectedHost.status === 'error'
                        ? 'bg-[var(--rh-danger)]'
                        : 'bg-[var(--rh-text-muted)]';
                  const headerRouteMode = normalizeSshRouteMode(selectedHost.sshRouteMode);
                  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
                  const copyLabel =
                    t('host.overview.copyTarget') !== 'host.overview.copyTarget'
                      ? t('host.overview.copyTarget')
                      : isZh
                        ? '复制连接地址'
                        : 'Copy address';
                  const copiedLabel =
                    t('host.overview.copied') !== 'host.overview.copied'
                      ? t('host.overview.copied')
                      : isZh
                        ? '已复制'
                        : 'Copied';
                  return (
                    <>
                      <span
                        className={`h-2 w-2 shrink-0 rounded-full ${statusDotCls}`}
                        data-testid="host-header-status-dot"
                        aria-hidden="true"
                      />
                      <span className="truncate text-[13.5px] font-semibold text-[var(--rh-text-primary)]">
                        {selectedHost.name}
                      </span>
                      <button
                        type="button"
                        onClick={() => handleCopyHeaderTarget(selectedHost)}
                        title={copiedTargetHostId === selectedHost.id ? copiedLabel : copyLabel}
                        aria-label={copyLabel}
                        data-testid="host-header-copy-btn"
                        className="inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] px-1.5 py-0.5 text-[11.5px] text-[var(--rh-text-muted)] transition-colors hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
                      >
                        <span className="mono" data-testid="host-header-target">
                          {stripCjkInMono(formatHostPort(selectedHost.host, selectedHost.port))}
                        </span>
                        {copiedTargetHostId === selectedHost.id ? (
                          <CheckIcon className="h-3 w-3 shrink-0 text-[var(--rh-success)]" />
                        ) : (
                          <CopyIcon className="h-2.5 w-2.5 shrink-0 opacity-70" />
                        )}
                      </button>
                      {headerRouteMode !== 'system' && (
                        <Badge variant="primary" className="px-1.5 py-0 text-[10px]">
                          {t(`host.route.badge.${headerRouteMode}`)}
                        </Badge>
                      )}
                      {activeSshHostIds.has(selectedHost.id) && (
                        <Badge variant="success" className="gap-1">
                          <TerminalIcon className="h-3 w-3" />
                          <span>{t('host.header.ptyKeepalive')}</span>
                        </Badge>
                      )}
                    </>
                  );
                })()}
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                <Button
                  size="xs"
                  variant="outline"
                  aria-label={t('host.header.editHost')}
                  data-testid="host-edit-btn"
                  onClick={() => setEditingHost(selectedHost)}
                >
                  <PencilIcon className="h-3 w-3" />
                  <span>{t('host.header.editHost')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="outline"
                  disabled={isSelectedProbing}
                  aria-label={t('host.header.refreshProbe')}
                  data-testid="host-probe-btn"
                  onClick={() => void handleProbe(selectedHost.id)}
                >
                  <RefreshCwIcon className={`h-3 w-3 ${isSelectedProbing ? 'animate-spin' : ''}`} />
                  <span>{t('host.header.refreshProbe')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="outline"
                  aria-label={t('host.header.startAudit')}
                  data-testid="host-start-audit-btn"
                  onClick={() => onRunWorkflow([selectedHost.id])}
                >
                  <PlayIcon className="h-3 w-3" />
                  <span>{t('host.header.startAudit')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={t('host.header.deleteHost')}
                  data-testid="host-delete-btn"
                  onClick={() => setDeleteTargetHost(selectedHost)}
                >
                  <Trash2Icon className="h-3.5 w-3.5 text-[var(--rh-danger)]" />
                </Button>
              </div>
            </div>

            <Tabs
              value={activeTab}
              onValueChange={(v) => onChangeTab(v as HostTabId)}
              className="flex min-h-0 flex-1 flex-col"
            >
              <TabsList variant="underline">
                <TabsTab variant="underline" value="overview" data-testid="host-tab-overview">
                  {t('host.tab.overview')}
                </TabsTab>
                <TabsTab
                  variant="underline"
                  value="ssh"
                  data-testid="host-tab-ssh"
                  onMouseEnter={handlePrefetchSshTab}
                  onFocus={handlePrefetchSshTab}
                >
                  {t('host.tab.ssh')}
                </TabsTab>
                <TabsTab variant="underline" value="sftp" data-testid="host-tab-sftp">
                  {t('host.tab.sftp')}
                </TabsTab>
                <TabsTab variant="underline" value="logs" data-testid="host-tab-logs">
                  {t('host.tab.logs')}
                </TabsTab>
              </TabsList>

              <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
                <TabsPanel value="overview" className="flex-1">
                  <HostOverviewTab
                    host={selectedHost}
                    locale={locale}
                    probing={isSelectedProbing}
                    auditing={isSelectedAuditing}
                    probingDirect={isSelectedProbingDirect}
                    telemetry={
                      telemetryByHost !== undefined
                        ? (telemetryByHost[selectedHost.id] ?? null)
                        : undefined
                    }
                    probeHubStatus={probeHubStatus}
                    monthlyQuotaWarnPct={settings.probeHub?.monthlyQuotaWarnPct}
                    onProbe={() => void handleProbe(selectedHost.id)}
                    onRunReadOnlyAudit={
                      onLaunchReadOnlyInspect
                        ? () => onLaunchReadOnlyInspect(selectedHost)
                        : () => void handleRunReadOnlyAudit(selectedHost.id)
                    }
                    onProbeDirect={() => void handleProbeDirect(selectedHost.id)}
                    onLaunchFiveStepProvision={
                      onLaunchFiveStepProvision ?? ((h) => onRunWorkflow([h.id]))
                    }
                    onManageVault={onOpenVaultSettings}
                    onOpenProbeHubSettings={onOpenProbeHubSettings}
                    onHostUpdated={(updated) => {
                      setHosts((prev) => prev.map((h) => (h.id === updated.id ? updated : h)));
                    }}
                  />
                </TabsPanel>
                <TabsPanel value="ssh" className="flex flex-1 flex-col">
                  <Suspense
                    fallback={
                      <div
                        className="flex flex-1 items-center justify-center p-6 text-[12px] text-[var(--rh-text-muted)]"
                        data-testid="ssh-lazy-fallback"
                      >
                        {t('core.shell.lazyLoading')}
                      </div>
                    }
                  >
                    <LazySshTerminalTab
                      host={selectedHost}
                      hosts={hosts}
                      snippets={settings.terminal.snippets}
                      activeSshHostIds={activeSshHostIdList}
                      locale={locale}
                      mode={effectiveMode}
                      fontSize={settings.terminal.fontSize}
                      scrollback={settings.terminal.scrollback}
                      hasBackendActiveSession={activeSshHostIds.has(selectedHost.id)}
                      onSessionStateChanged={handleSessionStateChanged}
                      onOpenVaultSettings={onOpenVaultSettings}
                      onAskAgent={onAskAgent}
                      onSaveSnippets={onSaveTerminalSnippets}
                    />
                  </Suspense>
                </TabsPanel>
                <TabsPanel value="sftp" className="flex flex-1 flex-col">
                  {activeTab === 'sftp' && (
                    <Suspense
                      fallback={
                        <div className="flex flex-1 items-center justify-center p-6 text-[12px] text-[var(--rh-text-muted)]">
                          {t('core.shell.lazyLoading')}
                        </div>
                      }
                    >
                      <LazySftpFilesTab
                        host={selectedHost}
                        locale={locale}
                        onHostMutated={() => void refreshHostsAndSessions()}
                        onAttachToAgent={onAskAgent}
                      />
                    </Suspense>
                  )}
                </TabsPanel>
                <TabsPanel value="logs" className="flex-1">
                  {activeTab === 'logs' && (
                    <Suspense
                      fallback={
                        <div className="flex flex-1 items-center justify-center p-6 text-[12px] text-[var(--rh-text-muted)]">
                          {t('core.shell.lazyLoading')}
                        </div>
                      }
                    >
                      <LazyHostFlowsLogsTab
                        host={selectedHost}
                        locale={locale}
                        onAskAgent={onAskAgent}
                        onOpenWorkflowRun={onOpenWorkflowRun}
                      />
                    </Suspense>
                  )}
                </TabsPanel>
              </div>
            </Tabs>
          </>
        )}
      </div>

      {(addModalOpen || addModalMounted) && (
        <Suspense fallback={null}>
          <LazyAddHostModal
            open={addModalOpen}
            locale={locale}
            credentials={credentials}
            hosts={hosts}
            onOpenChange={setAddModalOpen}
            onHostAdded={(res) => {
              onRefreshVault();
              onSelectHost(res.host.id);
              onChangeTab('overview');
              void refreshHostsAndSessions();
            }}
            onSmartImportWithAgent={() => {
              onAskAgent({
                hostIds: [],
                prompt: t('host.add.agentImportPrompt'),
                startNewChat: true,
                suppressSeedCard: true,
              });
            }}
          />
        </Suspense>
      )}

      {(Boolean(editingHost) || editModalMounted) && (
        <Suspense fallback={null}>
          <LazyEditHostModal
            host={editingHost}
            locale={locale}
            credentials={credentials}
            hosts={hosts}
            onClose={() => setEditingHost(null)}
            onHostUpdated={(updated) => {
              onRefreshVault();
              setHosts((prev) => prev.map((h) => (h.id === updated.id ? updated : h)));
              void refreshHostsAndSessions();
            }}
          />
        </Suspense>
      )}

      <ConfirmDialog
        open={Boolean(deleteTargetHost)}
        onOpenChange={(open) => {
          if (!open && !deletingHost) setDeleteTargetHost(null);
        }}
        title={t('host.delete.confirmTitle')}
        description={
          deleteTargetHost
            ? t('host.delete.confirmDesc', { name: deleteTargetHost.name })
            : ''
        }
        detail={
          deleteTargetHost ? (
            <div className="mono rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px]">
              {stripCjkInMono(
                formatUserHostPort(
                  deleteTargetHost.username,
                  deleteTargetHost.host,
                  deleteTargetHost.port,
                ),
              )}
            </div>
          ) : null
        }
        confirmLabel={t('host.header.deleteHost')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        busy={deletingHost}
        onConfirm={handleConfirmDeleteHost}
        testId="host-delete-confirm"
      />
    </div>
  );
}

export const HostWorkbench = memo(HostWorkbenchImpl);
