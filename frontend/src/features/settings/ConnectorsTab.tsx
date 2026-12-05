import {
  BookOpenIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  KeyRoundIcon,
  Loader2,
  PencilIcon,
  PlugIcon,
  PlusIcon,
  ShieldCheckIcon,
  SparklesIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  SecretInput,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { useSetupConfigActions } from '@/features/agent/InlineSetupWizardCard';
import { ConnectorsApi, LogsApi, openExternalURL, SettingsApi } from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import type { ConnectorConfig, ConnectorEndpoint, Settings } from '@/lib/settings-schema';

export interface ConnectorsTabProps {
  settings: Settings;
  locale: string;
  onConnectorsMutated: () => Promise<void> | void;
}

const AUTH_TYPE_VALUES = ['bearer', 'header', 'query', 'basic', 'custom', 'none'] as const;

export function ConnectorsTab({
  settings,
  locale,
  onConnectorsMutated,
}: ConnectorsTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const setupActions = useSetupConfigActions();
  const [connectors, setConnectors] = useState<ConnectorConfig[]>(() => settings.connectors ?? []);
  const [tabError, setTabError] = useState('');
  const [modalOpen, setModalOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [busyConnectorId, setBusyConnectorId] = useState('');
  const [deleteTarget, setDeleteTarget] = useState<ConnectorConfig | null>(null);
  const [clearKeyTarget, setClearKeyTarget] = useState<ConnectorConfig | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [clearingKey, setClearingKey] = useState(false);
  const [expandedEndpoints, setExpandedEndpoints] = useState<Record<string, boolean>>({});

  const [connId, setConnId] = useState('');
  const [name, setName] = useState('');
  const [baseUrl, setBaseUrl] = useState('');
  const [docUrl, setDocUrl] = useState('');
  const [editingPlaybookSkill, setEditingPlaybookSkill] = useState('');
  const [editingEndpoints, setEditingEndpoints] = useState<ConnectorEndpoint[] | null>(null);
  const [allowedHostsInput, setAllowedHostsInput] = useState('');
  const [authType, setAuthType] = useState('bearer');
  const [authDescription, setAuthDescription] = useState('');
  const [secretPathsInput, setSecretPathsInput] = useState('');
  const [secret, setSecret] = useState('');
  const [enabled, setEnabled] = useState(true);
  const [notes, setNotes] = useState('');
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);

  const refreshConnectorList = useCallback(async () => {
    try {
      const list = await ConnectorsApi.list();
      setConnectors(list);
    } catch {
      setConnectors(settings.connectors ?? []);
    }
  }, [settings.connectors]);

  useEffect(() => {
    let active = true;
    void ConnectorsApi.list()
      .then((list) => {
        if (active) setConnectors(list);
      })
      .catch(() => {
        if (active) setConnectors(settings.connectors ?? []);
      });
    return () => {
      active = false;
    };
  }, [settings.connectors]);

  useEffect(() => {
    const unsub = LogsApi.subscribe(
      (ev) => {
        if (ev === 'setup:updated' || ev === 'vault:updated' || ev === 'connector:updated') {
          void refreshConnectorList();
        }
      },
      { events: ['setup:updated', 'vault:updated', 'connector:updated'] },
    );
    return unsub;
  }, [refreshConnectorList]);

  // Wipe secret on unmount
  useEffect(() => {
    return () => {
      setSecret('');
    };
  }, []);

  const authTypeLabel = (val: string): string => {
    const key = `core.connectors.authType.${val || 'bearer'}`;
    const resolved = t(key);
    return resolved === key ? val : resolved;
  };

  const resetForm = () => {
    setEditingId(null);
    setConnId('');
    setName('');
    setBaseUrl('');
    setDocUrl('');
    setEditingPlaybookSkill('');
    setEditingEndpoints(null);
    setAllowedHostsInput('');
    setAuthType('bearer');
    setAuthDescription('');
    setSecretPathsInput('');
    setSecret('');
    setEnabled(true);
    setNotes('');
    setFormError('');
  };

  const openAddModal = () => {
    resetForm();
    setModalOpen(true);
  };

  const openEditModal = (c: ConnectorConfig) => {
    setEditingId(c.id);
    setConnId(c.id);
    setName(c.name);
    setBaseUrl(c.baseUrl);
    setDocUrl(c.docUrl || '');
    setEditingPlaybookSkill(c.playbookSkill || '');
    setEditingEndpoints(c.endpoints ? [...c.endpoints] : []);
    setAllowedHostsInput((c.allowedHosts ?? []).join(', '));
    setAuthType(c.authType || 'bearer');
    setAuthDescription(c.authDescription || '');
    setSecretPathsInput((c.secretPaths ?? []).join(', '));
    setSecret('');
    setEnabled(c.enabled);
    setNotes(c.notes || '');
    setFormError('');
    setModalOpen(true);
  };

  const handleSave = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (saving) return;
    setFormError('');
    const cleanName = name.trim();
    const cleanUrl = baseUrl.trim();
    let hosts = allowedHostsInput
      .split(/[,，\s]+/)
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean);
    if (hosts.length === 0 && /^https?:\/\/.+/.test(cleanUrl)) {
      try {
        const u = new URL(cleanUrl);
        if (u.hostname) hosts = [u.hostname.toLowerCase()];
      } catch {
        // invalid URL handled below
      }
    }
    if (!cleanName || !/^https?:\/\/.+/.test(cleanUrl) || hosts.length === 0) {
      setFormError(t('core.connectors.errInvalidForm'));
      return;
    }

    const secretPaths = secretPathsInput
      .split(/[,，\n]+/)
      .map((s) => s.trim())
      .filter(Boolean);

    const hasNewSecret = authType !== 'none' && secret.trim().length > 0;
    const secretMode: 'keep' | 'new' | 'none' =
      authType === 'none'
        ? 'none'
        : hasNewSecret
          ? 'new'
          : 'keep';

    setSaving(true);
    try {
      await ConnectorsApi.upsert({
        id: editingId || connId.trim() || undefined,
        name: cleanName,
        baseUrl: cleanUrl,
        allowedHosts: hosts,
        authType,
        authDescription: authDescription.trim() || undefined,
        secretMode,
        secret: hasNewSecret ? secret.trim() : undefined,
        secretPaths: secretPaths.length > 0 ? secretPaths : undefined,
        docUrl: editingId ? docUrl.trim() : docUrl.trim() || undefined,
        playbookSkill: editingId ? editingPlaybookSkill || undefined : undefined,
        endpoints: editingId ? (editingEndpoints ?? []) : undefined,
        enabled,
        notes: notes.trim() || undefined,
      });
      setSecret('');
      const latest = await ConnectorsApi.list();
      setConnectors(latest);
      await onConnectorsMutated();
      setModalOpen(false);
      resetForm();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (conn: ConnectorConfig, next: boolean) => {
    if (busyConnectorId) return;
    setTabError('');
    setBusyConnectorId(conn.id);
    try {
      await ConnectorsApi.setEnabled(conn.id, next);
      const latest = await ConnectorsApi.list();
      setConnectors(latest);
      await onConnectorsMutated();
    } catch (e) {
      setTabError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyConnectorId('');
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    const id = deleteTarget.id;
    setTabError('');
    setDeleting(true);
    setBusyConnectorId(id);
    try {
      await ConnectorsApi.delete(id);
      const latest = await ConnectorsApi.list();
      setConnectors(latest);
      await onConnectorsMutated();
      setDeleteTarget(null);
    } catch (e) {
      setTabError(e instanceof Error ? e.message : String(e));
      setDeleteTarget(null);
    } finally {
      setDeleting(false);
      setBusyConnectorId('');
    }
  };

  const handleConfirmClearKey = async () => {
    if (!clearKeyTarget || clearingKey) return;
    const id = clearKeyTarget.id;
    setTabError('');
    setClearingKey(true);
    setBusyConnectorId(id);
    try {
      const nextInbox = await SettingsApi.clearConnectorKey(id);
      setupActions?.onInboxUpdated?.(nextInbox);
      const latest = await ConnectorsApi.list();
      setConnectors(latest);
      await onConnectorsMutated();
      setClearKeyTarget(null);
    } catch (e) {
      setTabError(e instanceof Error ? e.message : String(e));
      setClearKeyTarget(null);
    } finally {
      setClearingKey(false);
      setBusyConnectorId('');
    }
  };

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="connectors-settings-tab">
      {tabError && (
        <Alert variant="danger" data-testid="connectors-error-alert">
          <span className="min-w-0 flex-1">{tabError}</span>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setTabError('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}

      <Card>
        <CardHeader>
          <div className="flex min-w-0 items-center gap-2">
            <PlugIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
            <CardTitle>{t('core.connectors.title')}</CardTitle>
            <Badge variant="neutral" className="mono" data-testid="connectors-count-badge">
              {connectors.length}
            </Badge>
          </div>
          <Button
            size="xs"
            variant="primary"
            aria-label={t('core.connectors.addBtn')}
            data-testid="connectors-add-btn"
            onClick={openAddModal}
          >
            <PlusIcon className="h-3.5 w-3.5" />
            <span>{t('core.connectors.addBtn')}</span>
          </Button>
        </CardHeader>

        <CardContent className="flex flex-col gap-3">
          <p className="m-0 text-[12px] leading-relaxed text-[var(--rh-text-secondary)]">
            {t('core.connectors.subtitle')}
          </p>

          {connectors.length === 0 ? (
            <div
              className="flex flex-col items-center gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)]/50 px-4 py-8 text-center"
              data-testid="connectors-empty-state"
            >
              <PlugIcon className="h-6 w-6 text-[var(--rh-text-muted)]" />
              <div className="text-[13px] font-semibold text-[var(--rh-text-primary)]">
                {t('core.connectors.emptyTitle')}
              </div>
              <div className="max-w-[440px] text-[12px] text-[var(--rh-text-muted)]">
                {t('core.connectors.emptyDesc')}
              </div>
            </div>
          ) : (
            <div className="flex flex-col gap-2.5">
              {connectors.map((conn) => {
                const isRowBusy = busyConnectorId === conn.id;
                const isBuiltin = Boolean(conn.builtin);
                const needsKey = !conn.secretRef && (conn.authType || 'bearer') !== 'none';
                const health = (conn.healthStatus || '').trim().toLowerCase();
                const healthBadge = needsKey
                  ? { variant: 'warning' as const, label: t('core.connectors.statusNeedsKey') }
                  : health === 'expired'
                    ? { variant: 'danger' as const, label: t('core.connectors.statusExpired') }
                    : health === 'partial'
                      ? { variant: 'warning' as const, label: t('core.connectors.statusPartial') }
                      : health === 'unreachable'
                        ? { variant: 'warning' as const, label: t('core.connectors.statusUnreachable') }
                        : health === 'ready' || Boolean(conn.secretRef)
                          ? { variant: 'success' as const, label: t('core.connectors.statusReady') }
                          : null;
                const setupCtaLabel = needsKey
                  ? t('core.connectors.setupBtn')
                  : health === 'expired'
                    ? t('setup.inbox.ctaRotateExpired')
                    : health === 'partial'
                      ? t('core.connectors.upgradeScopesBtn')
                      : t('core.connectors.rotateKeyBtn');
                return (
                  <div
                    key={conn.id}
                    data-testid={`connector-row-${conn.id}`}
                    data-builtin={isBuiltin ? 'true' : undefined}
                    className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <span className="truncate text-[13px] font-semibold text-[var(--rh-text-primary)]">
                          {conn.name}
                        </span>
                        {isBuiltin && (
                          <Badge
                            variant="primary"
                            className="text-[10px]"
                            data-testid={`connector-builtin-badge-${conn.id}`}
                          >
                            {t('core.connectors.builtinBadge')}
                          </Badge>
                        )}
                        <Badge variant="neutral" className="mono text-[10px]">
                          {stripCjkInMono(conn.id)}
                        </Badge>
                        <Badge variant="neutral" className="text-[10px]">
                          {authTypeLabel(conn.authType || 'bearer')}
                        </Badge>
                        {healthBadge && (isBuiltin || Boolean(conn.healthStatus)) && (
                          <Badge
                            variant={healthBadge.variant}
                            className="text-[10px]"
                            data-testid={`connector-health-badge-${conn.id}`}
                          >
                            {healthBadge.label}
                          </Badge>
                        )}
                        {conn.secretRef ? (
                          <Badge
                            variant="success"
                            className="mono gap-1 text-[10px]"
                            data-testid={`connector-secret-ref-${conn.id}`}
                          >
                            <KeyRoundIcon className="h-3 w-3" />
                            <span>{stripCjkInMono(conn.secretRef)}</span>
                          </Badge>
                        ) : !isBuiltin ? (
                          <Badge variant="neutral" className="text-[10px]">
                            {t('core.connectors.secretUnbound')}
                          </Badge>
                        ) : null}
                        {conn.accountLabel && (
                          <span
                            className={
                              hasCjk(conn.accountLabel)
                                ? 'text-[11px] text-[var(--rh-text-muted)]'
                                : 'mono text-[11px] text-[var(--rh-text-muted)]'
                            }
                          >
                            {conn.accountLabel}
                          </span>
                        )}
                      </div>

                      <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                        {isBuiltin && setupActions && (
                          <Button
                            size="xs"
                            variant={needsKey || health === 'expired' ? 'primary' : 'outline'}
                            disabled={isRowBusy}
                            aria-label={`${setupCtaLabel} ${conn.name}`}
                            data-testid={`connector-setup-btn-${conn.id}`}
                            onClick={() =>
                              setupActions.openConfigDrawer({
                                targetKind: 'connector',
                                targetId: conn.id,
                                mode: needsKey ? 'setup' : 'rotate',
                              })
                            }
                            className="gap-1"
                          >
                            <SparklesIcon className="h-3 w-3 shrink-0" />
                            <span>{setupCtaLabel}</span>
                          </Button>
                        )}
                        <Switch
                          checked={conn.enabled}
                          disabled={isRowBusy}
                          aria-label={`${t('core.connectors.enabledLabel')} ${conn.name}`}
                          data-testid={`connector-toggle-${conn.id}`}
                          onCheckedChange={(next) => void handleToggleEnabled(conn, next)}
                        />
                        <Button
                          size="xs"
                          variant="outline"
                          disabled={isRowBusy}
                          aria-label={`${t('core.connectors.editBtn')} ${conn.name}`}
                          data-testid={`connector-edit-${conn.id}`}
                          onClick={() => openEditModal(conn)}
                        >
                          <PencilIcon className="h-3 w-3" />
                          <span>{t('core.connectors.editBtn')}</span>
                        </Button>
                        {isBuiltin ? (
                          conn.secretRef ? (
                            <Button
                              size="xs"
                              variant="ghost"
                              disabled={isRowBusy}
                              aria-label={`${t('core.connectors.clearKeyBtn')} ${conn.name}`}
                              data-testid={`connector-clear-key-${conn.id}`}
                              onClick={() => setClearKeyTarget(conn)}
                              className="text-[var(--rh-danger)] hover:bg-[var(--rh-danger-soft)]"
                            >
                              <Trash2Icon className="h-3.5 w-3.5" />
                            </Button>
                          ) : null
                        ) : (
                          <Button
                            size="xs"
                            variant="ghost"
                            disabled={isRowBusy}
                            aria-label={`${t('core.connectors.deleteBtn')} ${conn.name}`}
                            data-testid={`connector-delete-${conn.id}`}
                            onClick={() => setDeleteTarget(conn)}
                          >
                            <Trash2Icon className="h-3.5 w-3.5 text-[var(--rh-danger)]" />
                          </Button>
                        )}
                      </div>
                    </div>

                    <div className="mono truncate text-[11.5px] text-[var(--rh-text-secondary)]">
                      {stripCjkInMono(conn.baseUrl)}
                    </div>

                    {conn.allowedHosts && conn.allowedHosts.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1">
                        <span className="text-[11px] text-[var(--rh-text-muted)]">
                          {t('core.agent.hitl.allowedHosts')}:
                        </span>
                        {conn.allowedHosts.map((h) => (
                          <Badge key={h} variant="primary" className="mono gap-1 text-[10px]">
                            <ShieldCheckIcon className="h-2.5 w-2.5" />
                            <span>{stripCjkInMono(h)}</span>
                          </Badge>
                        ))}
                      </div>
                    )}

                    {conn.authDescription && (
                      <div className="text-[11.5px] text-[var(--rh-text-secondary)]">
                        {conn.authDescription}
                      </div>
                    )}

                    {conn.notes && (
                      <div className="text-[11.5px] leading-snug text-[var(--rh-text-muted)]">
                        {conn.notes}
                      </div>
                    )}

                    {/* Wave 12: Learned Endpoints & Linked Playbook Skill */}
                    {(conn.playbookSkill || conn.docUrl || (conn.endpoints && conn.endpoints.length > 0)) && (() => {
                      const endpoints = conn.endpoints ?? [];
                      const isEpOpen = Boolean(expandedEndpoints[conn.id]);
                      return (
                        <div className="flex flex-col gap-1.5 border-t border-[var(--rh-border-subtle)]/75 pt-2">
                          <div className="flex flex-wrap items-center gap-1.5">
                            {conn.playbookSkill && (
                              <Badge
                                variant="agent"
                                className="gap-1 text-[10px]"
                                data-testid={`connector-playbook-${conn.id}`}
                              >
                                <BookOpenIcon className="h-3 w-3 shrink-0" />
                                <span>{t('core.connectors.linkedPlaybook')}:</span>
                                <span className="mono">{stripCjkInMono(conn.playbookSkill)}</span>
                              </Badge>
                            )}
                            {endpoints.length > 0 && (
                              <button
                                type="button"
                                aria-expanded={isEpOpen}
                                data-testid={`connector-endpoints-toggle-${conn.id}`}
                                onClick={() =>
                                  setExpandedEndpoints((prev) => ({
                                    ...prev,
                                    [conn.id]: !prev[conn.id],
                                  }))
                                }
                                className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-0.5 text-[10.5px] font-medium text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary-border)] hover:text-[var(--rh-text-primary)]"
                              >
                                {isEpOpen ? (
                                  <ChevronDownIcon className="h-3 w-3 shrink-0" />
                                ) : (
                                  <ChevronRightIcon className="h-3 w-3 shrink-0" />
                                )}
                                <span>
                                  {t('core.connectors.learnedEndpoints', { count: endpoints.length })}
                                </span>
                              </button>
                            )}
                            {conn.docUrl &&
                              (/^https?:\/\//i.test(conn.docUrl.trim()) ? (
                                <a
                                  href={conn.docUrl.trim()}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  onClick={(e) => {
                                    e.preventDefault();
                                    void openExternalURL(conn.docUrl!.trim());
                                  }}
                                  className="mono min-w-0 max-w-full truncate text-[10.5px] text-[var(--rh-brand-text)] hover:underline"
                                  title={conn.docUrl}
                                  data-testid={`connector-docurl-${conn.id}`}
                                >
                                  {stripCjkInMono(conn.docUrl)}
                                </a>
                              ) : (
                                <span
                                  className="mono min-w-0 max-w-full truncate text-[10.5px] text-[var(--rh-text-muted)]"
                                  title={conn.docUrl}
                                  data-testid={`connector-docurl-${conn.id}`}
                                >
                                  {stripCjkInMono(conn.docUrl)}
                                </span>
                              ))}
                          </div>

                          {endpoints.length === 0 && conn.docUrl && (
                            <div className="text-[11px] text-[var(--rh-text-muted)]">
                              {t('core.connectors.endpointsEmpty')}
                            </div>
                          )}

                          {isEpOpen && endpoints.length > 0 && (
                            <div
                              className="flex max-h-[180px] flex-col gap-1 overflow-y-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-1.5"
                              data-testid={`connector-endpoints-list-${conn.id}`}
                            >
                              {endpoints.map((ep, idx) => {
                                const method = (ep.method || 'GET').toUpperCase();
                                const methodTone =
                                  method === 'DELETE'
                                    ? 'danger'
                                    : method === 'GET' || method === 'HEAD' || method === 'OPTIONS'
                                      ? 'primary'
                                      : 'warning';
                                return (
                                  <div
                                    key={`${method}:${ep.path}:${idx}`}
                                    className="flex flex-wrap items-baseline gap-1.5 rounded px-1.5 py-1 text-[11px] odd:bg-[var(--rh-bg-subtle)]/45"
                                  >
                                    <Badge
                                      variant={methodTone}
                                      className="mono shrink-0 px-1.5 py-0 text-[9.5px] font-semibold"
                                    >
                                      {stripCjkInMono(method)}
                                    </Badge>
                                    <span className="mono break-all font-medium text-[var(--rh-text-primary)]">
                                      {stripCjkInMono(ep.path)}
                                    </span>
                                    {ep.summary && (
                                      <span className="min-w-0 flex-1 break-words text-[10.5px] text-[var(--rh-text-secondary)]">
                                        {ep.summary}
                                      </span>
                                    )}
                                  </div>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      );
                    })()}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      <Dialog
        open={modalOpen}
        onOpenChange={(next) => {
          if (!next && saving) return;
          if (!next) resetForm();
          setModalOpen(next);
        }}
      >
        <DialogPopup
          showCloseButton={!saving}
          closeLabel={t('host.add.cancel')}
          className="max-w-[620px]"
          data-testid="connector-editor-modal"
        >
          <DialogHeader>
            <DialogTitle>
              {editingId ? t('core.connectors.modalEditTitle') : t('core.connectors.modalAddTitle')}
            </DialogTitle>
            <DialogDescription>{t('core.connectors.subtitle')}</DialogDescription>
          </DialogHeader>

          <form onSubmit={(e) => void handleSave(e)} className="flex min-h-0 flex-1 flex-col">
            <div className="flex max-h-[64vh] min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
              {formError && (
                <Alert variant="danger" data-testid="connector-form-error">
                  {formError}
                </Alert>
              )}

              <div className="rh-grid-2">
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldName')} *</span>
                  <Input
                    aria-label={t('core.connectors.fieldName')}
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder="Narwhal Cloud"
                    data-testid="connector-name-input"
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldId')}</span>
                  <Input
                    aria-label={t('core.connectors.fieldId')}
                    value={connId}
                    disabled={Boolean(editingId)}
                    onChange={(e) => setConnId(e.target.value)}
                    placeholder="narwhal-cloud"
                    className="mono"
                    data-testid="connector-id-input"
                  />
                </label>
              </div>

              <div className="rh-grid-2">
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldBaseUrl')} *</span>
                  <Input
                    aria-label={t('core.connectors.fieldBaseUrl')}
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    placeholder="https://api.example.com/v2"
                    className="mono"
                    data-testid="connector-baseurl-input"
                  />
                </label>
                <div className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldAuthType')}</span>
                  <Select
                    value={authType}
                    onValueChange={(v) => {
                      if (!v) return;
                      setAuthType(v);
                      if (v === 'none') setSecret('');
                    }}
                  >
                    <SelectTrigger
                      aria-label={t('core.connectors.fieldAuthType')}
                      data-testid="connector-authtype-select"
                    >
                      <SelectValue>{authTypeLabel(authType)}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {AUTH_TYPE_VALUES.map((val) => (
                        <SelectItem key={val} value={val}>
                          {authTypeLabel(val)}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                </div>
              </div>

              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldAllowedHosts')} *</span>
                <Input
                  aria-label={t('core.connectors.fieldAllowedHosts')}
                  value={allowedHostsInput}
                  onChange={(e) => setAllowedHostsInput(e.target.value)}
                  placeholder="api.example.com"
                  className="mono"
                  data-testid="connector-hosts-input"
                />
              </label>

              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldDocUrl')}</span>
                <Input
                  aria-label={t('core.connectors.fieldDocUrl')}
                  value={docUrl}
                  onChange={(e) => setDocUrl(e.target.value)}
                  placeholder="https://api.example.com/openapi.yaml"
                  className="mono"
                  data-testid="connector-docurl-input"
                />
              </label>

              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldAuthDesc')}</span>
                <Input
                  aria-label={t('core.connectors.fieldAuthDesc')}
                  value={authDescription}
                  onChange={(e) => setAuthDescription(e.target.value)}
                  placeholder="Authorization: Bearer {{vault://connector/...}}"
                  data-testid="connector-authdesc-input"
                />
              </label>

              {authType !== 'none' && (
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">
                    {editingId ? t('core.connectors.fieldSecret') : t('core.connectors.fieldSecretNew')}
                  </span>
                  <SecretInput
                    aria-label={editingId ? t('core.connectors.fieldSecret') : t('core.connectors.fieldSecretNew')}
                    showLabel={t('core.agent.secret.showSecret')}
                    hideLabel={t('core.agent.secret.hideSecret')}
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    data-testid="connector-secret-input"
                  />
                </label>
              )}

              <div className="rh-grid-2">
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldSecretPaths')}</span>
                  <Input
                    aria-label={t('core.connectors.fieldSecretPaths')}
                    value={secretPathsInput}
                    onChange={(e) => setSecretPathsInput(e.target.value)}
                    placeholder="credentials.password, ssh_key"
                    className="mono"
                    data-testid="connector-secretpaths-input"
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldNotes')}</span>
                  <Input
                    aria-label={t('core.connectors.fieldNotes')}
                    value={notes}
                    onChange={(e) => setNotes(e.target.value)}
                    data-testid="connector-notes-input"
                  />
                </label>
              </div>

              <div className="flex items-center justify-between rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-3 py-2 text-[12px]">
                <span>{t('core.connectors.enabledLabel')}</span>
                <Switch
                  checked={enabled}
                  aria-label={t('core.connectors.enabledLabel')}
                  data-testid="connector-enabled-switch"
                  onCheckedChange={setEnabled}
                />
              </div>
            </div>

            <DialogFooter>
              <Button
                size="sm"
                variant="outline"
                disabled={saving}
                aria-label={t('host.add.cancel')}
                onClick={() => {
                  resetForm();
                  setModalOpen(false);
                }}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                size="sm"
                type="submit"
                variant="primary"
                disabled={saving}
                aria-label={t('core.connectors.saveBtn')}
                data-testid="connector-save-btn"
              >
                {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.connectors.saveBtn')}
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deleting) setDeleteTarget(null);
        }}
        title={t('core.connectors.deleteConfirmTitle')}
        description={
          deleteTarget
            ? t('core.connectors.deleteConfirmDesc', { name: deleteTarget.name })
            : ''
        }
        detail={
          deleteTarget ? (
            <div className="mono rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px]">
              {stripCjkInMono(`${deleteTarget.id} · ${deleteTarget.baseUrl}`)}
            </div>
          ) : null
        }
        confirmLabel={t('core.connectors.deleteBtn')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        busy={deleting}
        onConfirm={handleConfirmDelete}
        testId="connector-delete-confirm"
      />

      <ConfirmDialog
        open={Boolean(clearKeyTarget)}
        onOpenChange={(open) => {
          if (!open && !clearingKey) setClearKeyTarget(null);
        }}
        title={t('core.connectors.clearKeyConfirmTitle')}
        description={
          clearKeyTarget
            ? t('core.connectors.clearKeyConfirmDesc', { name: clearKeyTarget.name })
            : ''
        }
        detail={
          clearKeyTarget ? (
            <div className="mono rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px]">
              {stripCjkInMono(`${clearKeyTarget.id} · ${clearKeyTarget.secretRef || ''}`)}
            </div>
          ) : null
        }
        confirmLabel={t('core.connectors.clearKeyBtn')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        busy={clearingKey}
        onConfirm={handleConfirmClearKey}
        testId="connector-clear-key-confirm"
      />
    </div>
  );
}
