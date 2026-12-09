import {
  ActivityIcon,
  BotIcon,
  DownloadIcon,
  FolderOpenIcon,
  GlobeIcon,
  HardDriveIcon,
  KeyRoundIcon,
  Loader2,
  PaletteIcon,
  PlugIcon,
  ShieldCheckIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { lazy, startTransition, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Input,
  Tabs,
  TabsList,
  TabsTab,
} from '@/components/ui';
import {
  ProxyApi,
  SettingsApi,
  VaultApi,
  type BackupSnapshotInfo,
  type CredentialMeta,
  type DataDirInfoDTO,
  type HostRecord,
  type LegacyImportReport,
  type ManagedSingBoxInfo,
  type MigrateDataDirResult,
  type ProxyRuntimeStatus,
  type UpdaterStatus,
} from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate, type LocaleInfo } from '@/lib/i18n';
import type { ProbeHubStatus } from '@/lib/probe-types';
import {
  applyOpsToSettings,
  diffSettings,
  validateSettingsClient,
  type HITLApprovalCard,
  type Settings,
} from '@/lib/settings-schema';
import type { HighRiskPatchOptions } from './AgentSettingsTab';
import { AppearanceTab } from './AppearanceTab';
import { HitlDiffModal } from './HitlDiffModal';
import { SettingsJsonEditor } from './SettingsJsonEditor';

const LazyAgentSettingsTab = lazy(() =>
  import('./AgentSettingsTab').then((m) => ({ default: m.AgentSettingsTab })),
);
const LazyConnectorsTab = lazy(() =>
  import('./ConnectorsTab').then((m) => ({ default: m.ConnectorsTab })),
);
const LazyGeneralI18nTab = lazy(() =>
  import('./GeneralI18nTab').then((m) => ({ default: m.GeneralI18nTab })),
);
const LazyLocalProxySettingsTab = lazy(() =>
  import('./LocalProxySettingsTab').then((m) => ({ default: m.LocalProxySettingsTab })),
);
const LazyProbeHubTab = lazy(() =>
  import('./ProbeHubTab').then((m) => ({ default: m.ProbeHubTab })),
);
const LazyVaultTab = lazy(() =>
  import('./VaultTab').then((m) => ({ default: m.VaultTab })),
);

export type SettingsTabId =
  | 'appearance'
  | 'agent'
  | 'connectors'
  | 'probeHub'
  | 'localProxy'
  | 'vault'
  | 'general';

function StorageAndRuntimeCard({
  effectiveLocale,
  onRefreshVault,
  onRefreshHosts,
  onProxyStatusMutated,
}: {
  effectiveLocale: string;
  onRefreshVault: () => void;
  onRefreshHosts?: () => void;
  onProxyStatusMutated?: (status: ProxyRuntimeStatus) => void;
}): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(effectiveLocale, k, vars);
  const [dataDirInfo, setDataDirInfo] = useState<DataDirInfoDTO | null>(null);
  const [singBoxInfo, setSingBoxInfo] = useState<ManagedSingBoxInfo | null>(null);
  const [migrateOpen, setMigrateOpen] = useState(false);
  const [migrateTarget, setMigrateTarget] = useState('');
  const [migrating, setMigrating] = useState(false);
  const [migrateResult, setMigrateResult] = useState<MigrateDataDirResult | null>(null);
  const [importingLegacy, setImportingLegacy] = useState(false);
  const [legacyReport, setLegacyReport] = useState<LegacyImportReport | null>(null);
  const [downloadingSingBox, setDownloadingSingBox] = useState(false);
  const [storageError, setStorageError] = useState('');

  useEffect(() => {
    let cancelled = false;
    void Promise.all([
      SettingsApi.getDataDirInfo().catch(() => null),
      SettingsApi.getManagedSingBoxStatus().catch(() => null),
    ]).then(([info, sb]) => {
      if (cancelled) return;
      if (info) {
        setDataDirInfo(info);
        setMigrateTarget(info.dataDir);
      }
      if (sb) {
        setSingBoxInfo(sb);
      }
    });
    const unsubProxy = ProxyApi.subscribeStatus
      ? ProxyApi.subscribeStatus((st) => {
          if (cancelled) return;
          setSingBoxInfo((prev) => ({
            installed: st.kernelInstalled,
            path: st.kernelPath || prev?.path || '',
            expectedPath: prev?.expectedPath || st.kernelPath || '',
            source: st.kernelSource || prev?.source || 'missing',
            version: st.kernelVersion || prev?.version || '',
          }));
        })
      : undefined;
    return () => {
      cancelled = true;
      unsubProxy?.();
    };
  }, []);

  const handleOpenDataDir = async () => {
    setStorageError('');
    try {
      await SettingsApi.openDataDir();
    } catch (e) {
      setStorageError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleMigrate = async (e: React.FormEvent) => {
    e.preventDefault();
    const clean = migrateTarget.trim();
    if (!clean || migrating) return;
    setStorageError('');
    setMigrating(true);
    try {
      const res = await SettingsApi.migrateDataDir(clean);
      setMigrateResult(res);
      setMigrateOpen(false);
      const refreshed = await SettingsApi.getDataDirInfo().catch(() => null);
      if (refreshed) setDataDirInfo(refreshed);
    } catch (err) {
      setStorageError(err instanceof Error ? err.message : String(err));
    } finally {
      setMigrating(false);
    }
  };

  const handleImportLegacy = async () => {
    if (importingLegacy) return;
    setStorageError('');
    setImportingLegacy(true);
    try {
      const report = await SettingsApi.importLegacyDataDir(dataDirInfo?.legacyDir || '');
      setLegacyReport(report);
      onRefreshVault();
      const importedHosts =
        report.hostsImported ??
        (report as unknown as { HostsImported?: number }).HostsImported ??
        0;
      if (importedHosts > 0) {
        onRefreshHosts?.();
      }
      const refreshed = await SettingsApi.getDataDirInfo().catch(() => null);
      if (refreshed) setDataDirInfo(refreshed);
    } catch (err) {
      setStorageError(err instanceof Error ? err.message : String(err));
    } finally {
      setImportingLegacy(false);
    }
  };

  const handleDownloadSingBox = async () => {
    if (downloadingSingBox) return;
    setStorageError('');
    setDownloadingSingBox(true);
    try {
      // Delegates through SettingsApi.downloadManagedSingBox -> ProxyApi.downloadKernel
      // so standalone and desktop remain 100% unified and ProxyWorkbench status refreshes.
      const next = await SettingsApi.downloadManagedSingBox('');
      setSingBoxInfo(next);
      const freshProxyStatus = await ProxyApi.getStatus().catch(() => null);
      if (freshProxyStatus) {
        onProxyStatusMutated?.(freshProxyStatus);
      }
    } catch (err) {
      setStorageError(err instanceof Error ? err.message : String(err));
    } finally {
      setDownloadingSingBox(false);
    }
  };

  const renderSafePath = (val: string, testId: string) => (
    <span
      data-testid={testId}
      className={`${hasCjk(val) ? '' : 'mono '}min-w-0 flex-1 break-all text-[11.5px] text-[var(--rh-text-primary)]`}
    >
      {hasCjk(val) ? val : stripCjkInMono(val)}
    </span>
  );

  return (
    <div className="px-4 pt-4 pb-0">
      <Card data-testid="settings-storage-card">
        <CardHeader className="flex-nowrap items-center justify-between gap-2">
          <CardTitle className="flex min-w-0 items-center gap-1.5 text-[13px]">
            <HardDriveIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
            <span className="truncate">{t('storage.sectionTitle')}</span>
          </CardTitle>
          {dataDirInfo?.mode && (
            <Badge variant="neutral" className="mono shrink-0">
              {stripCjkInMono(dataDirInfo.mode)}
            </Badge>
          )}
        </CardHeader>
        <CardContent className="flex flex-col gap-3 text-[12px]">
          {storageError && (
            <Alert variant="danger" data-testid="settings-storage-error">
              <span className="min-w-0 flex-1">{storageError}</span>
              <Button
                size="xs"
                variant="ghost"
                aria-label={t('core.agent.drawer.close')}
                onClick={() => setStorageError('')}
              >
                <XIcon className="h-3.5 w-3.5" />
              </Button>
            </Alert>
          )}

          {migrateResult && (
            <Alert variant="success" data-testid="settings-migrate-success">
              <span>{t('storage.migrateRestartHint', { files: migrateResult.filesCopied })}</span>
            </Alert>
          )}

          {legacyReport && (
            <Alert variant="success" data-testid="settings-legacy-import-success">
              <span>
                {t('storage.legacyImportedSummary', {
                  hosts: legacyReport.hostsImported,
                  creds: legacyReport.credentialsImported,
                })}
              </span>
            </Alert>
          )}

          <div className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[11px] font-medium text-[var(--rh-text-secondary)]">
                {t('storage.dataDirLabel')}
              </span>
              <div className="flex shrink-0 items-center gap-1.5">
                <Button
                  size="xs"
                  variant="outline"
                  data-testid="settings-open-datadir-btn"
                  onClick={() => void handleOpenDataDir()}
                >
                  <FolderOpenIcon className="h-3 w-3" />
                  <span>{t('storage.openDirBtn')}</span>
                </Button>
                <Button
                  size="xs"
                  variant="outline"
                  data-testid="settings-migrate-toggle-btn"
                  onClick={() => setMigrateOpen((v) => !v)}
                >
                  <span>{t('storage.migrateBtn')}</span>
                </Button>
              </div>
            </div>
            {renderSafePath(dataDirInfo?.dataDir || '--', 'settings-datadir-path')}

            <div className="mt-1 border-t border-[var(--rh-border-subtle)] pt-1.5">
              <div className="text-[11px] font-medium text-[var(--rh-text-secondary)]">
                {t('storage.cacheDirLabel')}
              </div>
              {renderSafePath(dataDirInfo?.cacheDir || '--', 'settings-cachedir-path')}
            </div>

            {migrateOpen && (
              <form
                onSubmit={(e) => void handleMigrate(e)}
                data-testid="settings-migrate-form"
                className="mt-2 flex flex-col gap-2 border-t border-[var(--rh-border-subtle)] pt-2"
              >
                <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                  <span>{t('storage.migrateTargetLabel')}</span>
                  <Input
                    value={migrateTarget}
                    onChange={(e) => setMigrateTarget(e.target.value)}
                    placeholder={t('storage.migrateTargetPlaceholder')}
                    aria-label={t('storage.migrateTargetLabel')}
                    data-testid="settings-migrate-target-input"
                  />
                </label>
                <div className="flex justify-end gap-1.5">
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    onClick={() => setMigrateOpen(false)}
                  >
                    {t('core.confirm.cancel')}
                  </Button>
                  <Button
                    type="submit"
                    size="xs"
                    variant="primary"
                    disabled={migrating || !migrateTarget.trim()}
                    data-testid="settings-migrate-confirm-btn"
                  >
                    {migrating && <Loader2 className="h-3 w-3 animate-spin" />}
                    <span>{t('storage.migrateConfirmBtn')}</span>
                  </Button>
                </div>
              </form>
            )}
          </div>

          {dataDirInfo?.legacyDetected && (
            <Alert variant="warning" data-testid="settings-legacy-import-banner">
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                <AlertTitle>{t('storage.legacyBannerTitle')}</AlertTitle>
                <AlertDescription>{t('storage.legacyBannerDesc')}</AlertDescription>
                {dataDirInfo.legacyDir && (
                  <span
                    className={`${hasCjk(dataDirInfo.legacyDir) ? '' : 'mono '}truncate text-[11px] text-[var(--rh-text-muted)]`}
                  >
                    {hasCjk(dataDirInfo.legacyDir)
                      ? dataDirInfo.legacyDir
                      : stripCjkInMono(dataDirInfo.legacyDir)}
                  </span>
                )}
              </div>
              <Button
                size="xs"
                variant="primary"
                disabled={importingLegacy}
                data-testid="settings-legacy-import-btn"
                onClick={() => void handleImportLegacy()}
                className="shrink-0"
              >
                {importingLegacy && <Loader2 className="h-3 w-3 animate-spin" />}
                <span>{t('storage.legacyImportBtn')}</span>
              </Button>
            </Alert>
          )}

          <div
            data-testid="settings-singbox-row"
            className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2.5"
          >
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium text-[var(--rh-text-primary)]">
                  {t('storage.singBoxTitle')}
                </span>
                {singBoxInfo?.installed ? (
                  <Badge variant="success" data-testid="settings-singbox-status-badge">
                    {t('storage.singBoxInstalled', {
                      version: singBoxInfo.version || singBoxInfo.source || 'ready',
                    })}
                  </Badge>
                ) : (
                  <Badge variant="warning" data-testid="settings-singbox-status-badge">
                    {t('storage.singBoxMissing')}
                  </Badge>
                )}
              </div>
              {(singBoxInfo?.path || singBoxInfo?.expectedPath) &&
                renderSafePath(
                  singBoxInfo.path || singBoxInfo.expectedPath,
                  'settings-singbox-path',
                )}
            </div>
            {!singBoxInfo?.installed && (
              <Button
                size="xs"
                variant="primary"
                disabled={downloadingSingBox}
                data-testid="settings-singbox-download-btn"
                onClick={() => void handleDownloadSingBox()}
                className="shrink-0"
              >
                {downloadingSingBox ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <DownloadIcon className="h-3 w-3" />
                )}
                <span>
                  {downloadingSingBox
                    ? t('storage.singBoxDownloading')
                    : t('storage.singBoxDownloadBtn')}
                </span>
              </Button>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

export interface SettingsWorkspaceProps {
  settings: Settings;
  savedSettings?: Settings;
  dirtyPreview?: boolean;
  externalHitlCard?: HITLApprovalCard | null;
  hitlManagedByParent?: boolean;
  activeTab: SettingsTabId;
  initialTab?: SettingsTabId;
  effectiveLocale: string;
  locales: LocaleInfo[];
  credentials: CredentialMeta[];
  hosts?: HostRecord[];
  probeHubStatus?: ProbeHubStatus | null;
  updaterStatus?: UpdaterStatus;
  snapshots?: BackupSnapshotInfo[];
  updaterBusy?: boolean;
  updaterError?: string;
  onClearUpdaterError?: () => void;
  onChangeTab: (tab: SettingsTabId) => void;
  onSettingsUpdated: (next: Settings, previewOnly?: boolean) => void;
  runCommittedSettingsMutation?: (task: () => Promise<void>) => Promise<void>;
  onRequestHitlCard?: (card: HITLApprovalCard, onRejectCleanup?: () => Promise<void>) => void;
  onClearExternalHitlCard?: () => void;
  onRefreshVault: () => void;
  onRefreshHosts?: () => void;
  onLocalesReloaded: (locales: LocaleInfo[]) => void;
  onCheckUpdates?: () => void;
  onDownloadUpdate?: () => void;
  onCancelDownload?: () => void;
  onSkipVersion?: (version?: string) => void;
  onToggleInstallOnQuit?: (enabled: boolean) => void;
  onRestartAndUpdate?: () => void;
  onCancelWait?: () => void;
  onCreateSnapshot?: () => void;
  onRollbackSnapshot?: (snapshotId: string) => void | Promise<void>;
  onOpenMonitorDashboard?: () => void;
  onOpenThemeStore?: () => void;
  onProxyStatusMutated?: (status: ProxyRuntimeStatus) => void;
}

export function SettingsWorkspace({
  settings,
  savedSettings,
  dirtyPreview: dirtyPreviewProp,
  externalHitlCard,
  hitlManagedByParent = false,
  activeTab,
  initialTab,
  effectiveLocale,
  locales,
  credentials,
  hosts,
  probeHubStatus,
  updaterStatus,
  snapshots,
  updaterBusy,
  updaterError,
  onClearUpdaterError,
  onChangeTab,
  onSettingsUpdated,
  runCommittedSettingsMutation,
  onRequestHitlCard,
  onClearExternalHitlCard,
  onRefreshVault,
  onRefreshHosts,
  onLocalesReloaded,
  onCheckUpdates,
  onDownloadUpdate,
  onCancelDownload,
  onSkipVersion,
  onToggleInstallOnQuit,
  onRestartAndUpdate,
  onCancelWait,
  onCreateSnapshot,
  onRollbackSnapshot,
  onOpenMonitorDashboard,
  onOpenThemeStore,
  onProxyStatusMutated,
}: SettingsWorkspaceProps): React.ReactElement {
  const [viewMode, setViewMode] = useState<'form' | 'json'>('form');
  const [rawJson, setRawJson] = useState('');
  const [localSaved, setLocalSaved] = useState<Settings>(settings);
  const [localDirty, setLocalDirty] = useState(false);
  const [hitlCard, setHitlCard] = useState<HITLApprovalCard | null>(null);
  const [hitlModalError, setHitlModalError] = useState('');
  const [exportedSliceJson, setExportedSliceJson] = useState('');
  const [importWarning, setImportWarning] = useState('');
  const [importError, setImportError] = useState('');
  const [workspaceError, setWorkspaceError] = useState('');
  const [savingRaw, setSavingRaw] = useState(false);
  const t = (k: string, vars?: Record<string, string | number>) => translate(effectiveLocale, k, vars);

  const previewSeqRef = useRef(0);
  const latestPreviewSettingsRef = useRef(settings);
  latestPreviewSettingsRef.current = settings;
  const hitlRejectCleanupRef = useRef<Map<string, () => Promise<void>>>(new Map());

  const runSerializedCommitted = (task: () => Promise<void>): Promise<void> =>
    runCommittedSettingsMutation ? runCommittedSettingsMutation(task) : task();

  const committedSettings = savedSettings ?? localSaved;
  const dirtyPreview = dirtyPreviewProp ?? localDirty;
  const activeHitlCard = hitlCard ?? externalHitlCard ?? null;

  const presentHitlCard = (card: HITLApprovalCard, onRejectCleanup?: () => Promise<void>) => {
    setHitlModalError('');
    if (hitlManagedByParent && onRequestHitlCard) {
      onRequestHitlCard(card, onRejectCleanup);
    } else {
      if (onRejectCleanup) {
        hitlRejectCleanupRef.current.set(card.token, onRejectCleanup);
      }
      setHitlCard(card);
    }
  };

  const emitSettingsUpdate = (next: Settings, previewOnly = false) => {
    latestPreviewSettingsRef.current = next;
    if (!previewOnly) {
      setLocalSaved(next);
    }
    setLocalDirty(previewOnly);
    onSettingsUpdated(next, previewOnly);
  };

  const committedJson = useMemo(
    () => (viewMode === 'json' ? JSON.stringify(committedSettings, null, 2) : ''),
    [committedSettings, viewMode],
  );
  const lastCommittedJsonRef = useRef(committedJson);
  const jsonDirtyRef = useRef(false);
  const prevExternalHitlRef = useRef(externalHitlCard);
  const lastAppliedInitialTabRef = useRef<SettingsTabId | undefined>(undefined);

  const switchViewMode = (nextMode: 'form' | 'json') => {
    if (nextMode === 'json' && viewMode !== 'json') {
      const nextSerialized = JSON.stringify(settings, null, 2);
      jsonDirtyRef.current = false;
      setRawJson(nextSerialized);
      lastCommittedJsonRef.current = JSON.stringify(committedSettings, null, 2);
    } else if (nextMode !== 'json') {
      jsonDirtyRef.current = false;
    }
    setViewMode(nextMode);
  };

  useEffect(() => {
    if (initialTab && initialTab !== lastAppliedInitialTabRef.current) {
      lastAppliedInitialTabRef.current = initialTab;
      if (initialTab !== activeTab) {
        startTransition(() => onChangeTab(initialTab));
      }
    }
  }, [initialTab, activeTab, onChangeTab]);

  useEffect(() => {
    if (viewMode !== 'json') {
      jsonDirtyRef.current = false;
      return;
    }
    if (committedJson !== lastCommittedJsonRef.current) {
      lastCommittedJsonRef.current = committedJson;
      if (!jsonDirtyRef.current) {
        setRawJson(committedJson);
      }
    }
  }, [committedJson, viewMode]);

  // Also re-sync rawJson when parent-managed HITL card closes (e.g. user rejected high-risk JSON edit)
  useEffect(() => {
    const hadExternal = Boolean(prevExternalHitlRef.current);
    prevExternalHitlRef.current = externalHitlCard;
    if (hadExternal && !externalHitlCard && viewMode === 'json') {
      jsonDirtyRef.current = false;
      setRawJson(committedJson);
      lastCommittedJsonRef.current = committedJson;
    }
  }, [externalHitlCard, committedJson, viewMode]);

  const jsonCheck = useMemo(() => {
    if (viewMode !== 'json') {
      return validateSettingsClient(settings);
    }
    try {
      const parsed = rawJson ? JSON.parse(rawJson) : settings;
      return validateSettingsClient(parsed);
    } catch (e) {
      return {
        valid: false,
        errors: [e instanceof Error ? e.message : 'Invalid JSON syntax'],
      };
    }
  }, [viewMode, rawJson, settings]);

  const handleLowRiskPreview = async (ops: Array<{ path: string; value: unknown }>) => {
    setWorkspaceError('');
    const seq = ++previewSeqRef.current;
    try {
      const baseCandidate = latestPreviewSettingsRef.current;
      const candidate = applyOpsToSettings(baseCandidate, ops);
      latestPreviewSettingsRef.current = candidate;
      const { ops: composedOps } = diffSettings(committedSettings, candidate);
      if (composedOps.length === 0) {
        emitSettingsUpdate(committedSettings, false);
        return;
      }
      const out = await SettingsApi.patch({ caller: 'user', ops: composedOps, previewOnly: true });
      if (seq !== previewSeqRef.current) return;
      emitSettingsUpdate(out.settings, true);
    } catch (e) {
      if (seq === previewSeqRef.current) {
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    }
  };

  const handleLowRiskImmediate = async (ops: Array<{ path: string; value: unknown }>) => {
    setWorkspaceError('');
    previewSeqRef.current += 1;
    await runSerializedCommitted(async () => {
      try {
        const out = await SettingsApi.patch({ caller: 'user', ops });
        if (out.hitlCard) {
          presentHitlCard(out.hitlCard);
          return;
        }
        emitSettingsUpdate(out.settings, false);
      } catch (e) {
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const handleSavePreview = async () => {
    setWorkspaceError('');
    previewSeqRef.current += 1;
    await runSerializedCommitted(async () => {
      try {
        const { ops } = diffSettings(committedSettings, latestPreviewSettingsRef.current);
        if (ops.length === 0) {
          emitSettingsUpdate(committedSettings, false);
          return;
        }
        const out = await SettingsApi.patch({ caller: 'user', ops });
        if (out?.hitlCard) {
          presentHitlCard(out.hitlCard);
          return;
        }
        emitSettingsUpdate(out.settings, false);
      } catch (e) {
        const err = e as Error & { details?: { hitlCard?: HITLApprovalCard } };
        if (err.details?.hitlCard) {
          presentHitlCard(err.details.hitlCard);
          return;
        }
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const handleDiscardPreview = async () => {
    setWorkspaceError('');
    previewSeqRef.current += 1;
    await runSerializedCommitted(async () => {
      try {
        const saved = await SettingsApi.get();
        emitSettingsUpdate(saved, false);
        if (viewMode === 'json') {
          setRawJson(JSON.stringify(saved, null, 2));
        }
      } catch (e) {
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const handleUndoSaved = async () => {
    setWorkspaceError('');
    previewSeqRef.current += 1;
    await runSerializedCommitted(async () => {
      try {
        const prev = await SettingsApi.undoLast();
        emitSettingsUpdate(prev, false);
        if (viewMode === 'json') {
          setRawJson(JSON.stringify(prev, null, 2));
        }
      } catch (e) {
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const handleProposeHighRisk = async (
    ops: Array<{ path: string; value: unknown }>,
    options?: HighRiskPatchOptions,
  ) => {
    setWorkspaceError('');
    const orphanRef = options?.orphanSecretRefOnReject;
    const makeCleanup = orphanRef
      ? async () => {
          await VaultApi.delete(orphanRef).catch(() => {});
          onRefreshVault();
        }
      : undefined;

    await runSerializedCommitted(async () => {
      try {
        const out = await SettingsApi.patch({ caller: 'user', ops });
        if (out?.hitlCard) {
          presentHitlCard(out.hitlCard, makeCleanup);
          return;
        }
        emitSettingsUpdate(out.settings, false);
        if (orphanRef) onRefreshVault();
      } catch (e) {
        const err = e as Error & { details?: { hitlCard?: HITLApprovalCard } };
        if (err.details?.hitlCard) {
          presentHitlCard(err.details.hitlCard, makeCleanup);
          return;
        }
        if (makeCleanup) {
          await makeCleanup();
        }
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const handleSaveRawJson = async () => {
    if (savingRaw) return;
    setWorkspaceError('');
    previewSeqRef.current += 1;
    setSavingRaw(true);
    try {
      await runSerializedCommitted(async () => {
        try {
          const res = await SettingsApi.saveRawJson(rawJson, 'user');
          if (res?.hitlCard) {
            presentHitlCard(res.hitlCard);
            return;
          }
          jsonDirtyRef.current = false;
          setRawJson(JSON.stringify(res.settings, null, 2));
          emitSettingsUpdate(res.settings, false);
        } catch (e) {
          const err = e as Error & { details?: { hitlCard?: HITLApprovalCard } };
          if (err.details?.hitlCard) {
            presentHitlCard(err.details.hitlCard);
            return;
          }
          setWorkspaceError(e instanceof Error ? e.message : String(e));
        }
      });
    } finally {
      setSavingRaw(false);
    }
  };

  const handleApproveHitl = async (token: string) => {
    setWorkspaceError('');
    setHitlModalError('');
    previewSeqRef.current += 1;
    await runSerializedCommitted(async () => {
      try {
        const next = await SettingsApi.approvePatch(token);
        hitlRejectCleanupRef.current.delete(token);
        setHitlCard(null);
        onClearExternalHitlCard?.();
        jsonDirtyRef.current = false;
        if (viewMode === 'json') {
          setRawJson(JSON.stringify(next, null, 2));
        }
        emitSettingsUpdate(next, false);
        onRefreshVault();
      } catch (e) {
        setHitlModalError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const handleRejectHitl = async (token: string) => {
    setWorkspaceError('');
    setHitlModalError('');
    previewSeqRef.current += 1;
    await runSerializedCommitted(async () => {
      const cleanup = hitlRejectCleanupRef.current.get(token);
      hitlRejectCleanupRef.current.delete(token);
      try {
        await SettingsApi.rejectPatch(token);
        if (cleanup) await cleanup();
        setHitlCard(null);
        onClearExternalHitlCard?.();
        const saved = await SettingsApi.get();
        jsonDirtyRef.current = false;
        if (viewMode === 'json') {
          setRawJson(JSON.stringify(saved, null, 2));
        }
        emitSettingsUpdate(saved, false);
      } catch (e) {
        if (cleanup) await cleanup();
        setHitlCard(null);
        onClearExternalHitlCard?.();
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const navItems: Array<{
    id: SettingsTabId;
    labelKey: string;
    icon: React.ReactNode;
    testId?: string;
  }> = [
    { id: 'appearance', labelKey: 'core.settings.tab.appearance', icon: <PaletteIcon className="h-3.5 w-3.5" /> },
    { id: 'agent', labelKey: 'core.settings.tab.agent', icon: <BotIcon className="h-3.5 w-3.5" /> },
    { id: 'connectors', labelKey: 'core.settings.tab.connectors', icon: <PlugIcon className="h-3.5 w-3.5" /> },
    { id: 'probeHub', labelKey: 'core.settings.tab.probeHub', icon: <ActivityIcon className="h-3.5 w-3.5" /> },
    {
      id: 'localProxy',
      labelKey: 'settings.tabs.localProxy',
      icon: <ShieldCheckIcon className="h-3.5 w-3.5" />,
      testId: 'settings-tab-local-proxy',
    },
    { id: 'vault', labelKey: 'core.settings.tab.vault', icon: <KeyRoundIcon className="h-3.5 w-3.5" /> },
    { id: 'general', labelKey: 'core.settings.tab.general', icon: <GlobeIcon className="h-3.5 w-3.5" /> },
  ];

  return (
    <div className="rh-workspace" data-testid="settings-workspace">
      <nav className="rh-settings-nav" aria-label={t('core.settings.navAria')}>
        <div className="flex flex-col gap-1">
          <div className="px-2 pb-2 text-[11px] font-semibold uppercase tracking-wide text-[var(--rh-text-muted)]">
            {t('core.settings.title')}
          </div>
          {navItems.map((item) => {
            const active = activeTab === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-label={t(item.labelKey)}
                aria-current={active ? 'page' : undefined}
                onClick={() => startTransition(() => onChangeTab(item.id))}
                data-testid={item.testId ?? `settings-nav-${item.id}`}
                className={[
                  'flex w-full cursor-pointer items-center gap-2 rounded-[var(--rh-radius-md)] border px-2.5 py-2 text-left text-[12.5px] font-medium transition-colors',
                  active
                    ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                    : 'border-transparent bg-transparent text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]',
                ].join(' ')}
              >
                {item.icon}
                <span className="truncate">{t(item.labelKey)}</span>
              </button>
            );
          })}
        </div>

        <div className="flex flex-col gap-1.5 border-t border-[var(--rh-border-subtle)] pt-3">
          {updaterStatus?.verified && updaterStatus?.latestVersion ? (
            <Badge variant="success" data-testid="settings-footer-update-badge">
              {t('core.updater.footerReady', {
                version: updaterStatus.latestVersion,
              })}
            </Badge>
          ) : updaterStatus?.updateAvailable && !updaterStatus?.skipped && updaterStatus?.latestVersion ? (
            <Badge variant="warning" data-testid="settings-footer-update-badge">
              {t('core.updater.footerNewVersion', {
                version: updaterStatus.latestVersion,
              })}
            </Badge>
          ) : null}
          {jsonCheck.valid ? (
            <Badge variant="success" data-testid="settings-schema-badge">
              {t('core.settings.schema.valid')}
            </Badge>
          ) : (
            <button
              type="button"
              onClick={() => switchViewMode('json')}
              title={jsonCheck.errors.join(' | ')}
              aria-label={`${t('core.settings.schema.invalid')}: ${jsonCheck.errors.join('; ')}`}
              data-testid="settings-schema-badge"
              className="flex cursor-pointer flex-col items-start gap-1 rounded-[var(--rh-radius-md)] border-0 bg-transparent p-0 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]"
            >
              <Badge variant="danger">{t('core.settings.schema.invalid')}</Badge>
              {jsonCheck.errors[0] && (
                <span
                  className="line-clamp-2 w-full break-words text-[11px] leading-[1.35] text-[var(--rh-danger)]"
                  data-testid="settings-schema-error-hint"
                >
                  {jsonCheck.errors[0]}
                </span>
              )}
            </button>
          )}
          <span className="mono text-[11px] text-[var(--rh-text-muted)]">
            RouteHelm v{(updaterStatus?.currentVersion || '1.0.0').replace(/^v/i, '')}
          </span>
        </div>
      </nav>

      <div className="rh-center">
        <div className="rh-pane-header">
          <h1 className="m-0 text-[14px] font-semibold text-[var(--rh-text-primary)]">
            {t(`core.settings.tab.${activeTab}`)}
          </h1>

          <Tabs
            value={viewMode}
            onValueChange={(val) => switchViewMode(val as 'form' | 'json')}
          >
            <TabsList variant="segmented" aria-label={t('core.settings.viewModeAria')}>
              <TabsTab value="form" variant="segmented" data-testid="view-mode-form">
                {t('core.settings.view.form')}
              </TabsTab>
              <TabsTab value="json" variant="segmented" data-testid="view-mode-json">
                {t('core.settings.view.json')}
              </TabsTab>
            </TabsList>
          </Tabs>
        </div>

        <div className="rh-scroll-pane">
          {workspaceError && (
            <div className="px-4 pt-3">
              <Alert variant="danger" data-testid="settings-error-alert">
                <div className="min-w-0 flex-1">
                  <AlertTitle>{t('core.settings.errorTitle')}</AlertTitle>
                  <AlertDescription>{workspaceError}</AlertDescription>
                </div>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={t('core.agent.drawer.close')}
                  data-testid="settings-error-dismiss"
                  onClick={() => setWorkspaceError('')}
                >
                  <XIcon className="h-3.5 w-3.5" />
                </Button>
              </Alert>
            </div>
          )}

          {viewMode === 'form' && !jsonCheck.valid && jsonCheck.errors.length > 0 && (
            <div className="px-4 pt-3">
              <Alert variant="danger" data-testid="settings-schema-alert">
                <div className="min-w-0 flex-1">
                  <AlertTitle>{t('core.settings.schema.invalid')}</AlertTitle>
                  <AlertDescription>{jsonCheck.errors.join(' | ')}</AlertDescription>
                </div>
                <Button
                  size="xs"
                  variant="outline"
                  data-testid="settings-schema-jump-json"
                  onClick={() => switchViewMode('json')}
                >
                  {t('core.settings.view.json')}
                </Button>
              </Alert>
            </div>
          )}

          {viewMode === 'json' ? (
            <SettingsJsonEditor
              rawJson={rawJson}
              schemaValid={jsonCheck.valid}
              schemaErrors={jsonCheck.errors}
              locale={effectiveLocale}
              saving={savingRaw}
              onChangeRaw={(nextRaw) => {
                jsonDirtyRef.current = true;
                setRawJson(nextRaw);
                setWorkspaceError('');
                try {
                  const parsed = JSON.parse(nextRaw);
                  const res = validateSettingsClient(parsed);
                  if (res.valid && res.settings) {
                    const lowRiskPreview: Settings = {
                      ...committedSettings,
                      appearance: res.settings.appearance,
                      terminal: res.settings.terminal,
                      ui: res.settings.ui,
                      agent: {
                        ...committedSettings.agent,
                        replyLanguage: res.settings.agent.replyLanguage,
                        ...(res.settings.agent.maxToolRounds !== undefined
                          ? { maxToolRounds: res.settings.agent.maxToolRounds }
                          : {}),
                      },
                    };
                    const { ops: lowRiskDiffs } = diffSettings(committedSettings, lowRiskPreview);
                    emitSettingsUpdate(lowRiskPreview, lowRiskDiffs.length > 0);
                  }
                } catch {
                  // ignore invalid intermediate typing
                }
              }}
              onSaveRaw={() => void handleSaveRawJson()}
              onFormat={() => {
                try {
                  setRawJson(JSON.stringify(JSON.parse(rawJson), null, 2));
                } catch {
                  // ignore syntax error
                }
              }}
            />
          ) : (
            <>
              {activeTab === 'appearance' && (
                <AppearanceTab
                  settings={settings}
                  dirtyPreview={dirtyPreview}
                  locale={effectiveLocale}
                  exportedSliceJson={exportedSliceJson}
                  importWarning={importWarning}
                  importError={importError}
                  onPreviewPatch={(ops) => void handleLowRiskPreview(ops)}
                  onSavePreview={() => handleSavePreview()}
                  onUndo={() => handleDiscardPreview()}
                  onUndoSaved={() => handleUndoSaved()}
                  onExportSlice={async () => {
                    setWorkspaceError('');
                    try {
                      const slice = await SettingsApi.exportThemeSlice();
                      setExportedSliceJson(JSON.stringify(slice, null, 2));
                    } catch (e) {
                      setWorkspaceError(e instanceof Error ? e.message : String(e));
                    }
                  }}
                  onImportSlice={async (raw) => {
                    setImportError('');
                    setImportWarning('');
                    previewSeqRef.current += 1;
                    await runSerializedCommitted(async () => {
                      try {
                        const res = await SettingsApi.importThemeSlice(raw);
                        setImportWarning(
                          res.strippedKeys && res.strippedKeys.length > 0
                            ? t('core.settings.appearance.strippedKeys', {
                                keys: res.strippedKeys.join(', '),
                              })
                            : '',
                        );
                        const fresh = await SettingsApi.get();
                        emitSettingsUpdate(fresh, false);
                      } catch (e) {
                        setImportError(e instanceof Error ? e.message : String(e));
                      }
                    });
                  }}
                />
              )}
              {activeTab === 'agent' && (
                <Suspense fallback={null}>
                  <LazyAgentSettingsTab
                    settings={settings}
                    locale={effectiveLocale}
                    onProposeHighRiskPatch={(ops, options) => handleProposeHighRisk(ops, options)}
                    onLowRiskPatch={(ops) => handleLowRiskImmediate(ops)}
                  />
                </Suspense>
              )}
              {activeTab === 'connectors' && (
                <Suspense fallback={null}>
                  <LazyConnectorsTab
                    settings={settings}
                    locale={effectiveLocale}
                    onConnectorsMutated={async () => {
                      const fresh = await SettingsApi.get();
                      emitSettingsUpdate(fresh, false);
                      onRefreshVault();
                    }}
                  />
                </Suspense>
              )}
              {activeTab === 'probeHub' && (
                <Suspense fallback={null}>
                  <LazyProbeHubTab
                    settings={settings}
                    locale={effectiveLocale}
                    hosts={hosts}
                    hubStatus={probeHubStatus}
                    onHubMutated={async () => {
                      const fresh = await SettingsApi.get();
                      emitSettingsUpdate(fresh, false);
                      onRefreshVault();
                    }}
                    onOpenMonitorDashboard={onOpenMonitorDashboard}
                    onOpenThemeStore={onOpenThemeStore}
                  />
                </Suspense>
              )}
              {activeTab === 'localProxy' && (
                <div className="p-4">
                  <Suspense fallback={null}>
                    <LazyLocalProxySettingsTab
                      locale={effectiveLocale}
                      api={ProxyApi}
                      syncedSettings={committedSettings.localProxy ?? settings.localProxy}
                      onStatusMutated={onProxyStatusMutated}
                      onSettingsSaved={async () => {
                        await runSerializedCommitted(async () => {
                          const fresh = await SettingsApi.get().catch(() => null);
                          if (!fresh) return;
                          if (dirtyPreview) {
                            setLocalSaved(fresh);
                            emitSettingsUpdate(
                              {
                                ...fresh,
                                appearance: latestPreviewSettingsRef.current.appearance,
                              },
                              true,
                            );
                          } else {
                            emitSettingsUpdate(fresh, false);
                          }
                        });
                      }}
                    />
                  </Suspense>
                </div>
              )}
              {activeTab === 'vault' && (
                <Suspense fallback={null}>
                  <LazyVaultTab
                    credentials={credentials}
                    locale={effectiveLocale}
                    onRefresh={onRefreshVault}
                  />
                </Suspense>
              )}
              {activeTab === 'general' && (
                <div className="flex flex-col">
                  <StorageAndRuntimeCard
                    effectiveLocale={effectiveLocale}
                    onRefreshVault={onRefreshVault}
                    onRefreshHosts={onRefreshHosts}
                    onProxyStatusMutated={onProxyStatusMutated}
                  />
                  <Suspense fallback={null}>
                    <LazyGeneralI18nTab
                      settings={settings}
                      locales={locales}
                      effectiveLocale={effectiveLocale}
                      updaterStatus={updaterStatus}
                      snapshots={snapshots}
                      updaterBusy={updaterBusy}
                      updaterError={updaterError}
                      onClearUpdaterError={onClearUpdaterError}
                      onLowRiskPatch={(ops) => void handleLowRiskImmediate(ops)}
                      onHighRiskPatch={(ops) => void handleProposeHighRisk(ops)}
                      onLocalesReloaded={onLocalesReloaded}
                      onCheckUpdates={onCheckUpdates}
                      onDownloadUpdate={onDownloadUpdate}
                      onCancelDownload={onCancelDownload}
                      onSkipVersion={onSkipVersion}
                      onToggleInstallOnQuit={onToggleInstallOnQuit}
                      onRestartAndUpdate={onRestartAndUpdate}
                      onCancelWait={onCancelWait}
                      onCreateSnapshot={onCreateSnapshot}
                      onRollbackSnapshot={onRollbackSnapshot}
                    />
                  </Suspense>
                </div>
              )}
            </>
          )}
        </div>
      </div>

      {!hitlManagedByParent && (
        <HitlDiffModal
          card={activeHitlCard}
          locale={effectiveLocale}
          error={hitlModalError}
          onForceClose={() => {
            if (activeHitlCard) {
              const cleanup = hitlRejectCleanupRef.current.get(activeHitlCard.token);
              hitlRejectCleanupRef.current.delete(activeHitlCard.token);
              if (cleanup) void cleanup();
            }
            setHitlCard(null);
            onClearExternalHitlCard?.();
            setHitlModalError('');
          }}
          onApprove={(token) => handleApproveHitl(token)}
          onReject={(token) => handleRejectHitl(token)}
        />
      )}
    </div>
  );
}
