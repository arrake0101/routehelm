import { BotIcon, GlobeIcon, KeyRoundIcon, PaletteIcon, PlugIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Alert, AlertDescription, AlertTitle, Badge, Tabs, TabsList, TabsTab } from '@/components/ui';
import {
  SettingsApi,
  type BackupSnapshotInfo,
  type CredentialMeta,
  type UpdaterStatus,
} from '@/lib/bridge';
import { translate, type LocaleInfo } from '@/lib/i18n';
import {
  applyOpsToSettings,
  diffSettings,
  validateSettingsClient,
  type HITLApprovalCard,
  type Settings,
} from '@/lib/settings-schema';
import { AgentSettingsTab } from './AgentSettingsTab';
import { AppearanceTab } from './AppearanceTab';
import { ConnectorsTab } from './ConnectorsTab';
import { GeneralI18nTab } from './GeneralI18nTab';
import { HitlDiffModal } from './HitlDiffModal';
import { SettingsJsonEditor } from './SettingsJsonEditor';
import { VaultTab } from './VaultTab';

export type SettingsTabId = 'appearance' | 'agent' | 'connectors' | 'vault' | 'general';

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
  updaterStatus?: UpdaterStatus;
  snapshots?: BackupSnapshotInfo[];
  updaterBusy?: boolean;
  onChangeTab: (tab: SettingsTabId) => void;
  onSettingsUpdated: (next: Settings, previewOnly?: boolean) => void;
  runCommittedSettingsMutation?: (task: () => Promise<void>) => Promise<void>;
  onRequestHitlCard?: (card: HITLApprovalCard) => void;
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
  onRollbackSnapshot?: (snapshotId: string) => void;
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
  updaterStatus,
  snapshots,
  updaterBusy,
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
  const t = (k: string) => translate(effectiveLocale, k);

  const previewSeqRef = useRef(0);
  const latestPreviewSettingsRef = useRef(settings);
  latestPreviewSettingsRef.current = settings;

  const runSerializedCommitted = (task: () => Promise<void>): Promise<void> =>
    runCommittedSettingsMutation ? runCommittedSettingsMutation(task) : task();

  const committedSettings = savedSettings ?? localSaved;
  const dirtyPreview = dirtyPreviewProp ?? localDirty;
  const activeHitlCard = hitlCard ?? externalHitlCard ?? null;
  const presentHitlCard = (card: HITLApprovalCard) => {
    setHitlModalError('');
    if (hitlManagedByParent && onRequestHitlCard) {
      onRequestHitlCard(card);
    } else {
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

  useEffect(() => {
    if (viewMode !== 'json') {
      setRawJson(JSON.stringify(settings, null, 2));
    }
  }, [settings, viewMode]);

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

  const handleProposeHighRisk = async (ops: Array<{ path: string; value: unknown }>) => {
    setWorkspaceError('');
    await runSerializedCommitted(async () => {
      try {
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

  const handleSaveRawJson = async () => {
    setWorkspaceError('');
    previewSeqRef.current += 1;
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
  };

  const handleApproveHitl = async (token: string) => {
    setWorkspaceError('');
    setHitlModalError('');
    previewSeqRef.current += 1;
    await runSerializedCommitted(async () => {
      try {
        const next = await SettingsApi.approvePatch(token);
        setHitlCard(null);
        onClearExternalHitlCard?.();
        setRawJson(JSON.stringify(next, null, 2));
        emitSettingsUpdate(next, false);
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
      try {
        await SettingsApi.rejectPatch(token);
        setHitlCard(null);
        onClearExternalHitlCard?.();
        const saved = await SettingsApi.get();
        setRawJson(JSON.stringify(saved, null, 2));
        emitSettingsUpdate(saved, false);
      } catch (e) {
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
    { id: 'vault', labelKey: 'core.settings.tab.vault', icon: <KeyRoundIcon className="h-3.5 w-3.5" /> },
    { id: 'general', labelKey: 'core.settings.tab.general', icon: <GlobeIcon className="h-3.5 w-3.5" /> },
  ];

  return (
    <div className="rh-workspace" data-testid="settings-workspace">
      <nav className="rh-settings-nav" aria-label="Settings sections">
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
              {translate(effectiveLocale, 'core.updater.footerReady', {
                version: updaterStatus.latestVersion,
              })}
            </Badge>
          ) : updaterStatus?.updateAvailable && !updaterStatus?.skipped && updaterStatus?.latestVersion ? (
            <Badge variant="warning" data-testid="settings-footer-update-badge">
              {translate(effectiveLocale, 'core.updater.footerNewVersion', {
                version: updaterStatus.latestVersion,
              })}
            </Badge>
          ) : null}
          <Badge variant={jsonCheck.valid ? 'success' : 'danger'}>
            {jsonCheck.valid ? t('core.settings.schema.valid') : t('core.settings.schema.invalid')}
          </Badge>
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
            <TabsList variant="segmented" aria-label="Settings editor view mode">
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
              <div>
                <AlertTitle>{t('core.settings.schema.invalid')}</AlertTitle>
                <AlertDescription>{workspaceError}</AlertDescription>
              </div>
            </Alert>
          </div>
        )}

        {viewMode === 'json' ? (
          <SettingsJsonEditor
            rawJson={rawJson}
            schemaValid={jsonCheck.valid}
            schemaErrors={jsonCheck.errors}
            locale={effectiveLocale}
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
                    ...(res.settings.export !== undefined ? { export: res.settings.export } : {}),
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
                onSavePreview={() => void handleSavePreview()}
                onUndo={() => void handleDiscardPreview()}
                onUndoSaved={() => void handleUndoSaved()}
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
                          ? `Stripped forbidden keys: ${res.strippedKeys.join(', ')}`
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
                onProposeHighRiskPatch={(ops) => void handleProposeHighRisk(ops)}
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
            setHitlCard(null);
            onClearExternalHitlCard?.();
            setHitlModalError('');
          }}
          onApprove={(token) => void handleApproveHitl(token)}
          onReject={(token) => void handleRejectHitl(token)}
        />
      )}
    </div>
  );
}
