import {
  CalendarIcon,
  Edit3Icon,
  Link2Icon,
  Loader2,
  PlusIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Card,
  CardContent,
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Progress,
  ScrollArea,
  SecretInput,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
} from '@/components/ui';
import { stripCjkInMono, translate } from '@/lib/i18n';
import {
  DEFAULT_SOURCE_EXCLUDE_REGEX,
  SAFE_SOURCE_DEFAULT_TIERS,
  formatTrafficBytes,
  type SaveSourceInput,
  type SourceDefaultTier,
  type SubscriptionSource,
  type SyncSourceResult,
} from '@/lib/subscription-types';
import { localizeTierLabel, tierBadgeVariant } from './NodesPoolTab';

export interface SourcesTabProps {
  locale: string;
  sources: SubscriptionSource[];
  loading?: boolean;
  onSaveSource: (input: SaveSourceInput) => Promise<SubscriptionSource>;
  onDeleteSource: (id: string) => Promise<void>;
  onSyncSource: (id: string) => Promise<SyncSourceResult>;
}

interface SourceDraft {
  id?: string;
  name: string;
  url: string;
  urlSecretRef?: string;
  userAgent: string;
  syncCron: string;
  filterIncludeRegex: string;
  filterExcludeRegex: string;
  namePrefix: string;
  defaultTier: SourceDefaultTier;
}

function emptySourceDraft(): SourceDraft {
  return {
    name: '',
    url: '',
    userAgent: 'auto',
    syncCron: '',
    filterIncludeRegex: '',
    filterExcludeRegex: DEFAULT_SOURCE_EXCLUDE_REGEX,
    namePrefix: '',
    defaultTier: 'proxy',
  };
}

function formatDateShort(iso?: string): string {
  if (!iso) return '--';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  return d.toISOString().slice(0, 10);
}

export function SourcesTab({
  locale,
  sources,
  loading = false,
  onSaveSource,
  onDeleteSource,
  onSyncSource,
}: SourcesTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const [modalOpen, setModalOpen] = useState(false);
  const [draft, setDraft] = useState<SourceDraft>(emptySourceDraft);
  const [saving, setSaving] = useState(false);
  const [modalError, setModalError] = useState('');

  const [syncingId, setSyncingId] = useState<string | null>(null);
  const [lastSyncBySource, setLastSyncBySource] = useState<Record<string, SyncSourceResult>>({});
  const [syncError, setSyncError] = useState('');

  const [pendingDelete, setPendingDelete] = useState<SubscriptionSource | null>(null);
  const [deleteError, setDeleteError] = useState('');

  // Wipe transient secret URL on unmount
  useEffect(() => {
    return () => {
      setDraft(emptySourceDraft());
    };
  }, []);

  const openCreateModal = () => {
    setDraft(emptySourceDraft());
    setModalError('');
    setModalOpen(true);
  };

  const openEditModal = (src: SubscriptionSource) => {
    setDraft({
      id: src.id,
      name: src.name,
      url: '', // never expose Vault plaintext; optional replacement only
      urlSecretRef: src.urlSecretRef,
      userAgent: src.userAgent || 'auto',
      syncCron: src.syncCron || '',
      filterIncludeRegex: src.filterIncludeRegex || '',
      filterExcludeRegex: src.filterExcludeRegex ?? DEFAULT_SOURCE_EXCLUDE_REGEX,
      namePrefix: src.namePrefix || '',
      defaultTier: src.defaultTier === 'download' ? 'download' : 'proxy',
    });
    setModalError('');
    setModalOpen(true);
  };

  const closeModal = (nextOpen: boolean) => {
    if (!nextOpen && saving) return;
    setModalOpen(nextOpen);
    if (!nextOpen) {
      setDraft(emptySourceDraft());
      setModalError('');
    }
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!draft.name.trim()) {
      setModalError(t('sub.sources.errNameRequired'));
      return;
    }
    if (!draft.id && !draft.url.trim()) {
      setModalError(t('sub.sources.errUrlRequired'));
      return;
    }
    setSaving(true);
    setModalError('');
    try {
      await onSaveSource({
        ...(draft.id ? { id: draft.id } : {}),
        name: draft.name.trim(),
        ...(draft.url.trim() ? { url: draft.url.trim() } : {}),
        ...(draft.urlSecretRef ? { urlSecretRef: draft.urlSecretRef } : {}),
        userAgent: draft.userAgent.trim() || 'auto',
        syncCron: draft.syncCron.trim(),
        filterIncludeRegex: draft.filterIncludeRegex,
        filterExcludeRegex: draft.filterExcludeRegex,
        namePrefix: draft.namePrefix,
        defaultTier: draft.defaultTier === 'download' ? 'download' : 'proxy',
      });
      setDraft(emptySourceDraft());
      setModalOpen(false);
    } catch (err) {
      setModalError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleSync = async (id: string) => {
    setSyncingId(id);
    setSyncError('');
    try {
      const res = await onSyncSource(id);
      setLastSyncBySource((prev) => ({ ...prev, [id]: res }));
    } catch (err) {
      setSyncError(err instanceof Error ? err.message : String(err));
    } finally {
      setSyncingId(null);
    }
  };

  const confirmDelete = async () => {
    if (!pendingDelete) return;
    setDeleteError('');
    try {
      await onDeleteSource(pendingDelete.id);
      setPendingDelete(null);
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    }
  };

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="sub-sources-tab"
    >
      {/* Header Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-3 py-2.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="flex items-center gap-2 text-[13px] font-semibold text-[var(--rh-text-primary)]">
            <span>{t('sub.sources.title')}</span>
            <Badge variant="neutral" className="mono">
              {sources.length}
            </Badge>
          </div>
          <div className="text-[11.5px] text-[var(--rh-text-muted)]">
            {t('sub.sources.subtitle')}
          </div>
        </div>
        <Button
          type="button"
          size="sm"
          variant="primary"
          data-testid="sub-add-source-btn"
          onClick={openCreateModal}
        >
          <PlusIcon className="h-3.5 w-3.5" />
          {t('sub.sources.addBtn')}
        </Button>
      </div>

      {syncError && (
        <Alert variant="danger" data-testid="sub-sources-error">
          <AlertDescription>{syncError}</AlertDescription>
        </Alert>
      )}

      {/* Sources List */}
      <ScrollArea className="min-h-0 flex-1">
        {loading ? (
          <div className="flex items-center justify-center gap-2 py-12 text-[12px] text-[var(--rh-text-muted)]">
            <Loader2 className="h-4 w-4 animate-spin" />
            <span>{t('sub.common.loading')}</span>
          </div>
        ) : sources.length === 0 ? (
          <div
            className="flex flex-col items-center justify-center gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] py-14 text-center"
            data-testid="sub-sources-empty"
          >
            <Link2Icon className="h-7 w-7 text-[var(--rh-text-muted)] opacity-60" />
            <div className="text-[13px] font-medium text-[var(--rh-text-primary)]">
              {t('sub.sources.emptyTitle')}
            </div>
            <div className="max-w-[380px] text-[12px] text-[var(--rh-text-muted)]">
              {t('sub.sources.emptyDesc')}
            </div>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
            {sources.map((src) => {
              const usedBytes = Math.max(0, (src.uploadBytes || 0) + (src.downloadBytes || 0));
              const totalBytes = Math.max(0, src.totalBytes || 0);
              const usagePct =
                totalBytes > 0 ? Math.min(100, Math.round((usedBytes / totalBytes) * 100)) : 0;
              const isSyncing = syncingId === src.id;
              const syncDiff = lastSyncBySource[src.id];

              return (
                <Card key={src.id} data-testid={`sub-source-card-${src.id}`}>
                  <CardContent className="flex flex-col gap-2.5 p-3.5">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="truncate text-[13.5px] font-semibold text-[var(--rh-text-primary)]">
                            {src.name}
                          </span>
                          <Badge variant={tierBadgeVariant(src.defaultTier)}>
                            {localizeTierLabel(locale, src.defaultTier)}
                          </Badge>
                          <Badge
                            variant="neutral"
                            className="mono"
                            data-testid={`sub-source-count-${src.id}`}
                          >
                            {src.totalNodeCount && src.totalNodeCount > 0
                              ? `${src.nodeCount ?? 0} / ${src.totalNodeCount}`
                              : `${src.nodeCount ?? 0} nodes`}
                          </Badge>
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-[var(--rh-text-muted)]">
                          <span className="inline-flex items-center gap-1">
                            <ShieldCheckIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                            <span className="mono">{stripCjkInMono(src.urlSecretRef)}</span>
                          </span>
                          {src.namePrefix && (
                            <span className="rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-muted)] px-1.5 py-0 text-[10px]">
                              {src.namePrefix}
                            </span>
                          )}
                        </div>
                      </div>

                      <div className="flex shrink-0 items-center gap-1">
                        <Button
                          type="button"
                          size="xs"
                          variant="primary"
                          disabled={isSyncing}
                          data-testid={`sub-source-sync-${src.id}`}
                          onClick={() => void handleSync(src.id)}
                        >
                          {isSyncing ? (
                            <Loader2 className="h-3 w-3 animate-spin" />
                          ) : (
                            <RefreshCwIcon className="h-3 w-3" />
                          )}
                          {t('sub.sources.syncNowBtn')}
                        </Button>
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          aria-label={t('sub.sources.editBtn')}
                          data-testid={`sub-source-edit-${src.id}`}
                          className="h-7 w-7"
                          onClick={() => openEditModal(src)}
                        >
                          <Edit3Icon className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          type="button"
                          size="icon"
                          variant="ghost"
                          aria-label={t('sub.sources.deleteBtn')}
                          data-testid={`sub-source-delete-${src.id}`}
                          className="h-7 w-7 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                          onClick={() => {
                            setDeleteError('');
                            setPendingDelete(src);
                          }}
                        >
                          <Trash2Icon className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </div>

                    {/* Traffic Progress Bar & Expiry */}
                    <div className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2.5">
                      <div className="flex items-center justify-between gap-2 text-[11px]">
                        <span className="text-[var(--rh-text-secondary)]">
                          {t('sub.sources.trafficLabel')}
                        </span>
                        <span
                          className={
                            totalBytes > 0
                              ? 'mono font-medium text-[var(--rh-text-primary)]'
                              : 'font-medium text-[var(--rh-text-muted)]'
                          }
                        >
                          {totalBytes > 0
                            ? `${formatTrafficBytes(usedBytes)} / ${formatTrafficBytes(totalBytes)} (${usagePct}%)`
                            : t('sub.sources.trafficUnknown')}
                        </span>
                      </div>
                      <Progress
                        value={usagePct}
                        variant={usagePct >= 90 ? 'danger' : usagePct >= 75 ? 'warning' : 'default'}
                      />
                      <div className="flex flex-wrap items-center justify-between gap-2 text-[10.5px] text-[var(--rh-text-muted)]">
                        <span className="inline-flex items-center gap-1">
                          <CalendarIcon className="h-3 w-3" />
                          <span>{t('sub.sources.expireLabel')}:</span>
                          <span className="mono">{stripCjkInMono(formatDateShort(src.expireAt))}</span>
                        </span>
                        <span>
                          {t('sub.sources.lastSyncLabel')}:{' '}
                          <span className="mono">
                            {stripCjkInMono(formatDateShort(src.lastSyncedAt))}
                          </span>
                        </span>
                      </div>
                    </div>

                    {src.lastError && (
                      <Alert variant="warning" className="py-1.5 text-[11px]">
                        <AlertDescription>{src.lastError}</AlertDescription>
                      </Alert>
                    )}

                    {/* Sync Diff Summary */}
                    {syncDiff && (
                      <div
                        className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-success)]/35 bg-[var(--rh-success-soft)] px-2.5 py-1.5 text-[11px]"
                        data-testid={`sub-source-sync-diff-${src.id}`}
                      >
                        <Badge variant="success" className="mono px-1.5 py-0 text-[10px]">
                          {stripCjkInMono(syncDiff.formatDetected)}
                        </Badge>
                        <span className="mono text-[var(--rh-text-primary)]">
                          +{syncDiff.addedCount} / ~{syncDiff.updatedCount} / -{syncDiff.removedCount}
                        </span>
                        <span className="text-[var(--rh-text-secondary)]">
                          · {t('sub.sources.syncPreserved').replace('{{count}}', String(syncDiff.preservedTierCount))}
                        </span>
                      </div>
                    )}
                  </CardContent>
                </Card>
              );
            })}
          </div>
        )}
      </ScrollArea>

      {/* Add / Edit Source Modal (uses shared <SecretInput> & SAFE_SOURCE_DEFAULT_TIERS only) */}
      <Dialog open={modalOpen} onOpenChange={closeModal}>
        <DialogPopup
          className="max-w-[540px]"
          showCloseButton={!saving}
          closeLabel={t('host.add.cancel')}
          data-testid="sub-source-modal"
        >
          <form onSubmit={(e) => void handleSave(e)} className="flex flex-col">
            <DialogHeader>
              <DialogTitle>
                {draft.id ? t('sub.sources.modalEditTitle') : t('sub.sources.modalAddTitle')}
              </DialogTitle>
              <DialogDescription>{t('sub.sources.modalDesc')}</DialogDescription>
            </DialogHeader>

            <div className="flex flex-col gap-3 px-4 py-3">
              {modalError && (
                <Alert variant="danger" data-testid="sub-source-modal-error">
                  <AlertDescription>{modalError}</AlertDescription>
                </Alert>
              )}

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.nameLabel')}</span>
                  <Input
                    aria-label={t('sub.sources.nameLabel')}
                    data-testid="sub-source-name-input"
                    placeholder={t('sub.sources.namePlaceholder')}
                    value={draft.name}
                    onChange={(e) => setDraft((p) => ({ ...p, name: e.target.value }))}
                  />
                </label>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.defaultTierLabel')}</span>
                  <Select
                    value={draft.defaultTier}
                    onValueChange={(v) =>
                      v && setDraft((p) => ({ ...p, defaultTier: v as SourceDefaultTier }))
                    }
                  >
                    <SelectTrigger
                      aria-label={t('sub.sources.defaultTierLabel')}
                      data-testid="sub-source-tier-select"
                    >
                      <SelectValue>{localizeTierLabel(locale, draft.defaultTier)}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {SAFE_SOURCE_DEFAULT_TIERS.map((tier) => (
                        <SelectItem key={tier} value={tier}>
                          {localizeTierLabel(locale, tier)}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                </label>
              </div>

              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>
                  {draft.id ? t('sub.sources.urlRotateLabel') : t('sub.sources.urlLabel')}
                </span>
                <SecretInput
                  aria-label={t('sub.sources.urlLabel')}
                  data-testid="sub-source-url-input"
                  toggleTestId="sub-source-url-toggle"
                  placeholder={
                    draft.id
                      ? t('sub.sources.urlKeepPlaceholder')
                      : 'https://provider.example.com/sub?token=...'
                  }
                  value={draft.url}
                  onChange={(e) => setDraft((p) => ({ ...p, url: e.target.value }))}
                />
                <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                  {t('sub.sources.urlVaultHint')}
                </span>
              </label>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.includeRegexLabel')}</span>
                  <Input
                    aria-label={t('sub.sources.includeRegexLabel')}
                    data-testid="sub-source-include-input"
                    className="mono"
                    placeholder="JP|SG|HK"
                    value={draft.filterIncludeRegex}
                    onChange={(e) =>
                      setDraft((p) => ({ ...p, filterIncludeRegex: e.target.value }))
                    }
                  />
                </label>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.excludeRegexLabel')}</span>
                  <Input
                    aria-label={t('sub.sources.excludeRegexLabel')}
                    data-testid="sub-source-exclude-input"
                    value={draft.filterExcludeRegex}
                    onChange={(e) =>
                      setDraft((p) => ({ ...p, filterExcludeRegex: e.target.value }))
                    }
                  />
                </label>
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.namePrefixLabel')}</span>
                  <Input
                    aria-label={t('sub.sources.namePrefixLabel')}
                    data-testid="sub-source-prefix-input"
                    placeholder="EXT-"
                    value={draft.namePrefix}
                    onChange={(e) => setDraft((p) => ({ ...p, namePrefix: e.target.value }))}
                  />
                </label>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.userAgentLabel')}</span>
                  <Input
                    aria-label={t('sub.sources.userAgentLabel')}
                    data-testid="sub-source-ua-input"
                    className="mono"
                    placeholder="auto"
                    value={draft.userAgent}
                    onChange={(e) => setDraft((p) => ({ ...p, userAgent: e.target.value }))}
                  />
                  <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                    {t('sub.sources.userAgentAutoHint')}
                  </span>
                </label>
              </div>
            </div>

            <DialogFooter>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={saving}
                onClick={() => closeModal(false)}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={saving}
                data-testid="sub-source-save-btn"
              >
                {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('sub.common.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Delete Source Confirm Dialog */}
      <ConfirmDialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDelete(null);
            setDeleteError('');
          }
        }}
        testId="sub-delete-source-dialog"
        confirmVariant="danger"
        title={t('sub.sources.deleteConfirmTitle')}
        description={t('sub.sources.deleteConfirmDesc')}
        confirmLabel={t('sub.sources.deleteBtn')}
        cancelLabel={t('host.add.cancel')}
        error={deleteError || null}
        detail={
          pendingDelete ? (
            <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-2 text-[12px]">
              <div className="font-medium text-[var(--rh-text-primary)]">{pendingDelete.name}</div>
              <div className="mono text-[11px] text-[var(--rh-text-muted)]">
                {stripCjkInMono(pendingDelete.urlSecretRef)}
              </div>
            </div>
          ) : null
        }
        onConfirm={confirmDelete}
      />
    </div>
  );
}
