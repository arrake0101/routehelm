import {
  EyeIcon,
  EyeOffIcon,
  KeyRoundIcon,
  PencilIcon,
  PlugIcon,
  PlusIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { ConnectorsApi } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type { ConnectorConfig, Settings } from '@/lib/settings-schema';

export interface ConnectorsTabProps {
  settings: Settings;
  locale: string;
  onConnectorsMutated: () => Promise<void> | void;
}

const AUTH_TYPES = [
  { value: 'bearer', label: 'Bearer Token' },
  { value: 'header', label: 'Custom Header' },
  { value: 'query', label: 'Query Parameter' },
  { value: 'basic', label: 'HTTP Basic' },
  { value: 'custom', label: 'Custom Auth' },
  { value: 'none', label: 'None (Public)' },
] as const;

export function ConnectorsTab({
  settings,
  locale,
  onConnectorsMutated,
}: ConnectorsTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [connectors, setConnectors] = useState<ConnectorConfig[]>(() => settings.connectors ?? []);
  const [tabError, setTabError] = useState('');
  const [modalOpen, setModalOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);

  const [connId, setConnId] = useState('');
  const [name, setName] = useState('');
  const [baseUrl, setBaseUrl] = useState('');
  const [allowedHostsInput, setAllowedHostsInput] = useState('');
  const [authType, setAuthType] = useState('bearer');
  const [authDescription, setAuthDescription] = useState('');
  const [secretPathsInput, setSecretPathsInput] = useState('');
  const [secret, setSecret] = useState('');
  const [showSecret, setShowSecret] = useState(false);
  const [enabled, setEnabled] = useState(true);
  const [notes, setNotes] = useState('');
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setConnectors(settings.connectors ?? []);
  }, [settings.connectors]);

  useEffect(() => {
    let active = true;
    void ConnectorsApi.list()
      .then((list) => {
        if (active) setConnectors(list);
      })
      .catch(() => {
        // fallback to settings.connectors
      });
    return () => {
      active = false;
    };
  }, []);

  const resetForm = () => {
    setEditingId(null);
    setConnId('');
    setName('');
    setBaseUrl('');
    setAllowedHostsInput('');
    setAuthType('bearer');
    setAuthDescription('');
    setSecretPathsInput('');
    setSecret('');
    setShowSecret(false);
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
    setAllowedHostsInput((c.allowedHosts ?? []).join(', '));
    setAuthType(c.authType || 'bearer');
    setAuthDescription(c.authDescription || '');
    setSecretPathsInput((c.secretPaths ?? []).join(', '));
    setSecret('');
    setShowSecret(false);
    setEnabled(c.enabled);
    setNotes(c.notes || '');
    setFormError('');
    setModalOpen(true);
  };

  const handleSave = async () => {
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

    const hasNewSecret = secret.trim().length > 0;
    const secretMode: 'keep' | 'new' | 'none' = hasNewSecret
      ? 'new'
      : editingId
        ? 'keep'
        : authType === 'none'
          ? 'none'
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
        enabled,
        notes: notes.trim() || undefined,
      });
      setSecret('');
      setShowSecret(false);
      const latest = await ConnectorsApi.list();
      setConnectors(latest);
      await onConnectorsMutated();
      setModalOpen(false);
      resetForm();
    } catch (e) {
      setFormError(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (conn: ConnectorConfig, next: boolean) => {
    setTabError('');
    try {
      await ConnectorsApi.setEnabled(conn.id, next);
      const latest = await ConnectorsApi.list();
      setConnectors(latest);
      await onConnectorsMutated();
    } catch (e) {
      setTabError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleDelete = async (id: string) => {
    setTabError('');
    try {
      await ConnectorsApi.delete(id);
      const latest = await ConnectorsApi.list();
      setConnectors(latest);
      await onConnectorsMutated();
    } catch (e) {
      setTabError(e instanceof Error ? e.message : String(e));
    }
  };

  const authTypeLabel = AUTH_TYPES.find((a) => a.value === authType)?.label ?? authType;

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="connectors-settings-tab">
      {tabError && (
        <Alert variant="danger" data-testid="connectors-error-alert">
          {tabError}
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
              {connectors.map((conn) => (
                <div
                  key={conn.id}
                  data-testid={`connector-row-${conn.id}`}
                  className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <span className="truncate text-[13px] font-semibold text-[var(--rh-text-primary)]">
                        {conn.name}
                      </span>
                      <Badge variant="neutral" className="mono text-[10px]">
                        {stripCjkInMono(conn.id)}
                      </Badge>
                      <Badge variant="neutral" className="mono text-[10px]">
                        {stripCjkInMono(conn.authType || 'bearer')}
                      </Badge>
                      {conn.secretRef ? (
                        <Badge
                          variant="success"
                          className="mono gap-1 text-[10px]"
                          data-testid={`connector-secret-ref-${conn.id}`}
                        >
                          <KeyRoundIcon className="h-3 w-3" />
                          <span>{stripCjkInMono(conn.secretRef)}</span>
                        </Badge>
                      ) : (
                        <Badge variant="neutral" className="text-[10px]">
                          {t('core.connectors.secretUnbound')}
                        </Badge>
                      )}
                    </div>

                    <div className="flex shrink-0 items-center gap-1.5">
                      <Switch
                        checked={conn.enabled}
                        aria-label={`${t('core.connectors.enabledLabel')} ${conn.name}`}
                        data-testid={`connector-toggle-${conn.id}`}
                        onCheckedChange={(next) => void handleToggleEnabled(conn, next)}
                      />
                      <Button
                        size="xs"
                        variant="outline"
                        aria-label={`${t('core.connectors.editBtn')} ${conn.name}`}
                        data-testid={`connector-edit-${conn.id}`}
                        onClick={() => openEditModal(conn)}
                      >
                        <PencilIcon className="h-3 w-3" />
                        <span>{t('core.connectors.editBtn')}</span>
                      </Button>
                      <Button
                        size="xs"
                        variant="ghost"
                        aria-label={`${t('core.connectors.deleteBtn')} ${conn.name}`}
                        data-testid={`connector-delete-${conn.id}`}
                        onClick={() => void handleDelete(conn.id)}
                      >
                        <Trash2Icon className="h-3.5 w-3.5 text-[var(--rh-danger)]" />
                      </Button>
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
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <Dialog
        open={modalOpen}
        onOpenChange={(next) => {
          if (!next) resetForm();
          setModalOpen(next);
        }}
      >
        <DialogPopup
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

          <div className="flex max-h-[64vh] flex-col gap-3 overflow-y-auto p-4">
            {formError && (
              <Alert variant="danger" data-testid="connector-form-error">
                {formError}
              </Alert>
            )}

            <div className="rh-grid-2">
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldName')}</span>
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
                <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldBaseUrl')}</span>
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
                <Select value={authType} onValueChange={(v) => v && setAuthType(v)}>
                  <SelectTrigger
                    aria-label={t('core.connectors.fieldAuthType')}
                    data-testid="connector-authtype-select"
                  >
                    <SelectValue>{authTypeLabel}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {AUTH_TYPES.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </div>
            </div>

            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldAllowedHosts')}</span>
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
              <span className="text-[var(--rh-text-secondary)]">{t('core.connectors.fieldAuthDesc')}</span>
              <Input
                aria-label={t('core.connectors.fieldAuthDesc')}
                value={authDescription}
                onChange={(e) => setAuthDescription(e.target.value)}
                placeholder="Authorization: Bearer {{vault://connector/...}}"
                data-testid="connector-authdesc-input"
              />
            </label>

            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">
                {editingId ? t('core.connectors.fieldSecret') : t('core.connectors.fieldSecretNew')}
              </span>
              <div className="relative flex items-center">
                <Input
                  type={showSecret ? 'text' : 'password'}
                  autoComplete="new-password"
                  aria-label={editingId ? t('core.connectors.fieldSecret') : t('core.connectors.fieldSecretNew')}
                  value={secret}
                  onChange={(e) => setSecret(e.target.value)}
                  className="pr-8"
                  data-testid="connector-secret-input"
                />
                <button
                  type="button"
                  aria-label={showSecret ? t('core.agent.secret.hideSecret') : t('core.agent.secret.showSecret')}
                  onClick={() => setShowSecret((v) => !v)}
                  className="absolute right-2 inline-flex h-5 w-5 cursor-pointer items-center justify-center rounded text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                >
                  {showSecret ? <EyeOffIcon className="h-3.5 w-3.5" /> : <EyeIcon className="h-3.5 w-3.5" />}
                </button>
              </div>
            </label>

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
              variant="primary"
              disabled={saving}
              aria-label={t('core.connectors.saveBtn')}
              data-testid="connector-save-btn"
              onClick={() => void handleSave()}
            >
              {t('core.connectors.saveBtn')}
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>
    </div>
  );
}
