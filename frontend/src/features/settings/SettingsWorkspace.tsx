import { ActivityIcon, BotIcon, GlobeIcon, KeyRoundIcon, PaletteIcon, PlugIcon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  AlertDescription,
  AlertTitle,
  Badge,
  Button,
  Tabs,
  TabsList,
  TabsTab,
} from '@/components/ui';
import {
  SettingsApi,
  VaultApi,
  type BackupSnapshotInfo,
  type CredentialMeta,
  type HostRecord,
  type UpdaterStatus,
} from '@/lib/bridge';
import { translate, type LocaleInfo } from '@/lib/i18n';
import type { ProbeHubStatus } from '@/lib/probe-types';
import {
  applyOpsToSettings,
  diffSettings,
  validateSettingsClient,
  type HITLApprovalCard,
  type Settings,
} from '@/lib/settings-schema';
import { AgentSettingsTab, type HighRiskPatchOptions } from './AgentSettingsTab';
import { AppearanceTab } from './AppearanceTab';
import { ConnectorsTab } from './ConnectorsTab';
import { GeneralI18nTab } from './GeneralI18nTab';
import { HitlDiffModal } from './HitlDiffModal';
import { ProbeHubTab } from './ProbeHubTab';
import { SettingsJsonEditor } from './SettingsJsonEditor';
import { VaultTab } from './VaultTab';

export type SettingsTabId = 'appearance' | 'agent' | 'connectors' | 'probeHub' | 'vault' | 'general';

export interface SettingsWorkspaceProps {
  settings: Settings;
  savedSettings?: Settings;
  dirtyPreview?: boolean;
  externalHitlCard?: HITLApprovalCard | null;
  hitlManagedByParent?: boolean;
  activeTab: SettingsTabId;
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
}

export function SettingsWorkspace({
  settings,
  savedSettings,
  dirtyPreview: dirtyPreviewProp,
  externalHitlCard,
  hitlManagedByParent = false,
  activeTab,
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
}: SettingsWorkspaceProps): React.ReactElement {
  const [viewMode, setViewMode] = useState<'form' | 'json'>('form');
  const [rawJson, setRawJson] = useState(() => JSON.stringify(settings, null, 2));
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

  const committedJson = useMemo(() => JSON.stringify(committedSettings, null, 2), [committedSettings]);
  const lastCommittedJsonRef = useRef(committedJson);
  const prevExternalHitlRef = useRef(externalHitlCard);

  useEffect(() => {
    if (viewMode !== 'json') {
      setRawJson(JSON.stringify(settings, null, 2));
      lastCommittedJsonRef.current = committedJson;
      return;
    }
    if (committedJson !== lastCommittedJsonRef.current) {
      lastCommittedJsonRef.current = committedJson;
      setRawJson(committedJson);
    }
  }, [settings, committedJson, viewMode]);

  // Also re-sync rawJson when parent-managed HITL card closes (e.g. user rejected high-risk JSON edit)
  useEffect(() => {
    const hadExternal = Boolean(prevExternalHitlRef.current);
    prevExternalHitlRef.current = externalHitlCard;
    if (hadExternal && !externalHitlCard && viewMode === 'json') {
      setRawJson(committedJson);
      lastCommittedJsonRef.current = committedJson;
    }
  }, [externalHitlCard, committedJson, viewMode]);

  const jsonCheck = useMemo(() => {
    try {
      const parsed = JSON.parse(rawJson);
      return validateSettingsClient(parsed);
    } catch (e) {
      return {
        valid: false,
        errors: [e instanceof Error ? e.message : 'Invalid JSON syntax'],
      };
    }
  }, [rawJson]);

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
        setRawJson(JSON.stringify(saved, null, 2));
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
        setRawJson(JSON.stringify(prev, null, 2));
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
        setRawJson(JSON.stringify(next, null, 2));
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
        setRawJson(JSON.stringify(saved, null, 2));
        emitSettingsUpdate(saved, false);
      } catch (e) {
        if (cleanup) await cleanup();
        setHitlCard(null);
        onClearExternalHitlCard?.();
        setWorkspaceError(e instanceof Error ? e.message : String(e));
      }
    });
  };

  const navItems: Array<{ id: SettingsTabId; labelKey: string; icon: React.ReactNode }> = [
    { id: 'appearance', labelKey: 'core.settings.tab.appearance', icon: <PaletteIcon className="h-3.5 w-3.5" /> },
    { id: 'agent', labelKey: 'core.settings.tab.agent', icon: <BotIcon className="h-3.5 w-3.5" /> },
    { id: 'connectors', labelKey: 'core.settings.tab.connectors', icon: <PlugIcon className="h-3.5 w-3.5" /> },
    { id: 'probeHub', labelKey: 'core.settings.tab.probeHub', icon: <ActivityIcon className="h-3.5 w-3.5" /> },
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
                onClick={() => onChangeTab(item.id)}
                data-testid={`settings-nav-${item.id}`}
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
              onClick={() => setViewMode('json')}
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
          <div className="flex items-center gap-2">
            <h1 className="m-0 text-[14px] font-semibold text-[var(--rh-text-primary)]">
              {t(`core.settings.tab.${activeTab}`)}
            </h1>
            <Badge variant="neutral" className="mono">
              settings.json
            </Badge>
          </div>

          <Tabs
            value={viewMode}
            onValueChange={(val) => setViewMode(val as 'form' | 'json')}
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
                  onClick={() => setViewMode('json')}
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
                <AgentSettingsTab
                  settings={settings}
                  locale={effectiveLocale}
                  onProposeHighRiskPatch={(ops, options) => handleProposeHighRisk(ops, options)}
                />
              )}
              {activeTab === 'connectors' && (
                <ConnectorsTab
                  settings={settings}
                  locale={effectiveLocale}
                  onConnectorsMutated={async () => {
                    const fresh = await SettingsApi.get();
                    emitSettingsUpdate(fresh, false);
                    onRefreshVault();
                  }}
                />
              )}
              {activeTab === 'probeHub' && (
                <ProbeHubTab
                  settings={settings}
                  locale={effectiveLocale}
                  hosts={hosts}
                  hubStatus={probeHubStatus}
                  onHubMutated={async () => {
                    const fresh = await SettingsApi.get();
                    emitSettingsUpdate(fresh, false);
                    onRefreshVault();
                  }}
                />
              )}
              {activeTab === 'vault' && (
                <VaultTab
                  credentials={credentials}
                  locale={effectiveLocale}
                  onRefresh={onRefreshVault}
                />
              )}
              {activeTab === 'general' && (
                <GeneralI18nTab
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
