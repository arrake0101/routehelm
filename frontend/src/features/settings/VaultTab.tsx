import {
  KeyRoundIcon,
  Loader2,
  RefreshCwIcon,
  ShieldAlertIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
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
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  SecretInput,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Textarea,
} from '@/components/ui';
import { VaultApi, type CredentialMeta, type CredentialRefUsage } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface VaultTabProps {
  credentials: CredentialMeta[];
  locale: string;
  onRefresh: () => void;
}

const VAULT_SCOPES = ['ssh', 'providers', 'connector', 'scripts', 'generic'] as const;
const VAULT_KINDS = [
  'ssh_password',
  'ssh_private_key',
  'llm_api_key',
  'connector_secret',
  'generic_secret',
] as const;

function extractScopeFromRef(ref: string): string {
  const m = /^vault:\/\/([^/]+)\//.exec(ref);
  return m?.[1] || 'generic';
}

export function VaultTab({
  credentials,
  locale,
  onRefresh,
}: VaultTabProps): React.ReactElement {
  const [scope, setScope] = useState('ssh');
  const [kind, setKind] = useState('ssh_password');
  const [label, setLabel] = useState('');
  const [secret, setSecret] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [statusMsg, setStatusMsg] = useState('');
  const [errorMsg, setErrorMsg] = useState('');
  const [refsByHandle, setRefsByHandle] = useState<Record<string, CredentialRefUsage[]>>({});
  const [loadingRefs, setLoadingRefs] = useState<Record<string, boolean>>({});

  // Busy guards
  const [creating, setCreating] = useState(false);
  const [cleaning, setCleaning] = useState(false);
  const [importing, setImporting] = useState(false);

  // Rotate secret dialog state (never dummy overwrite!)
  const [rotateTarget, setRotateTarget] = useState<CredentialMeta | null>(null);
  const [rotateSecret, setRotateSecret] = useState('');
  const [rotatePassphrase, setRotatePassphrase] = useState('');
  const [rotateError, setRotateError] = useState('');
  const [rotating, setRotating] = useState(false);

  // Delete confirmation dialog state
  const [deleteTarget, setDeleteTarget] = useState<CredentialMeta | null>(null);
  const [deleteError, setDeleteError] = useState('');
  const [deleting, setDeleting] = useState(false);

  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  // Wipe transient secrets on unmount
  useEffect(() => {
    return () => {
      setSecret('');
      setPassphrase('');
      setRotateSecret('');
      setRotatePassphrase('');
    };
  }, []);

  const scopeLabel = (s: string): string => {
    const key = `core.vault.scope.${s}`;
    const resolved = t(key);
    return resolved === key ? s : resolved;
  };

  const kindLabel = (k: string): string => {
    const normalized = k === 'api_key' ? 'connector_secret' : k;
    const key = `core.vault.kind.${normalized}`;
    const resolved = t(key);
    return resolved === key ? k : resolved;
  };

  const closeRotateDialog = () => {
    setRotateTarget(null);
    setRotateSecret('');
    setRotatePassphrase('');
    setRotateError('');
  };

  const handleKindChange = (nextKind: string) => {
    setKind(nextKind);
    setSecret('');
    setPassphrase('');
  };

  const handleCreate = async () => {
    if (creating || !secret.trim()) return;
    setErrorMsg('');
    setStatusMsg('');
    setCreating(true);
    try {
      const created = await VaultApi.create({
        scope,
        kind,
        label: label.trim() || kindLabel(kind),
        secret,
        ...(kind === 'ssh_private_key' && passphrase ? { passphrase } : {}),
      });
      setSecret('');
      setPassphrase('');
      setLabel('');
      setStatusMsg(t('core.vault.statusStored', { ref: created.ref, hint: created.hint }));
      onRefresh();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setCreating(false);
    }
  };

  const handleRotateSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!rotateTarget || rotating) return;
    const trimmedSecret = rotateSecret.trim();
    if (!trimmedSecret) {
      setRotateError(t('core.vault.rotateSecretRequired'));
      return;
    }
    setRotateError('');
    setErrorMsg('');
    setStatusMsg('');
    setRotating(true);
    try {
      const existingScope = extractScopeFromRef(rotateTarget.ref);
      const updated = await VaultApi.rotate(rotateTarget.ref, {
        scope: existingScope,
        label: rotateTarget.label,
        kind: rotateTarget.kind,
        secret: trimmedSecret,
        ...(rotateTarget.kind === 'ssh_private_key' && rotatePassphrase
          ? { passphrase: rotatePassphrase }
          : {}),
      });
      closeRotateDialog();
      setStatusMsg(t('core.vault.statusRotated', { ref: updated.ref, hint: updated.hint }));
      onRefresh();
    } catch (err) {
      setRotateError(err instanceof Error ? err.message : String(err));
    } finally {
      setRotating(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    const ref = deleteTarget.ref;
    setDeleteError('');
    setErrorMsg('');
    setStatusMsg('');
    setDeleting(true);
    try {
      await VaultApi.delete(ref);
      setDeleteTarget(null);
      setStatusMsg(t('core.vault.statusDeleted', { ref }));
      onRefresh();
    } catch (e) {
      const msg = e instanceof Error ? e.message : t('core.vault.inUseError');
      setDeleteError(msg);
      setErrorMsg(msg);
    } finally {
      setDeleting(false);
    }
  };

  const handleCleanup = async () => {
    if (cleaning) return;
    setErrorMsg('');
    setStatusMsg('');
    setCleaning(true);
    try {
      const removed = await VaultApi.cleanupOrphans();
      setStatusMsg(t('core.vault.statusCleaned', { count: removed.length }));
      onRefresh();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setCleaning(false);
    }
  };

  const handleImportLegacy = async () => {
    if (importing) return;
    setErrorMsg('');
    setStatusMsg('');
    setImporting(true);
    try {
      const rep = await VaultApi.importLegacy('data');
      setStatusMsg(
        t('core.vault.statusImported', {
          hosts: rep.hostsImported,
          locked: rep.credentialsLocked,
          hints: rep.sanitizedHints,
        }),
      );
      onRefresh();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setImporting(false);
    }
  };

  const handleLoadRefs = async (ref: string) => {
    setErrorMsg('');
    setLoadingRefs((prev) => ({ ...prev, [ref]: true }));
    try {
      const list = await VaultApi.refs(ref);
      setRefsByHandle((prev) => ({ ...prev, [ref]: list }));
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setLoadingRefs((prev) => ({ ...prev, [ref]: false }));
    }
  };

  const isCreatePem = kind === 'ssh_private_key';
  const isRotatePem = rotateTarget?.kind === 'ssh_private_key';

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="vault-tab">
      {errorMsg && (
        <Alert variant="danger" data-testid="vault-error-alert">
          <div className="min-w-0 flex-1">
            <AlertTitle>{t('core.vault.policyGuard')}</AlertTitle>
            <AlertDescription>{errorMsg}</AlertDescription>
          </div>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setErrorMsg('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}
      {statusMsg && (
        <Alert variant="success" data-testid="vault-status-alert">
          <div className="min-w-0 flex-1">
            <AlertTitle>{t('core.vault.title')}</AlertTitle>
            <AlertDescription>{statusMsg}</AlertDescription>
          </div>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setStatusMsg('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}

      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <KeyRoundIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <CardTitle>{t('core.vault.create')}</CardTitle>
          </div>
          <div className="flex flex-wrap gap-1.5">
            <Button
              size="xs"
              variant="outline"
              disabled={cleaning}
              aria-label={t('core.vault.cleanupOrphans')}
              onClick={() => void handleCleanup()}
            >
              {cleaning && <Loader2 className="h-3 w-3 animate-spin" />}
              {t('core.vault.cleanupOrphans')}
            </Button>
            <Button
              size="xs"
              variant="outline"
              disabled={importing}
              aria-label={t('core.vault.importLegacy')}
              onClick={() => void handleImportLegacy()}
            >
              {importing && <Loader2 className="h-3 w-3 animate-spin" />}
              {t('core.vault.importLegacy')}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-2.5">
          <div className="rh-grid-3">
            <Select value={scope} onValueChange={(v) => v && setScope(v)}>
              <SelectTrigger aria-label={t('core.vault.scopeAria')} data-testid="vault-scope-select">
                <SelectValue>{scopeLabel(scope)}</SelectValue>
              </SelectTrigger>
              <SelectPopup>
                {VAULT_SCOPES.map((sc) => (
                  <SelectItem key={sc} value={sc}>
                    {scopeLabel(sc)}
                  </SelectItem>
                ))}
              </SelectPopup>
            </Select>

            <Select value={kind} onValueChange={(v) => v && handleKindChange(v)}>
              <SelectTrigger aria-label={t('core.vault.kindAria')} data-testid="vault-kind-select">
                <SelectValue>{kindLabel(kind)}</SelectValue>
              </SelectTrigger>
              <SelectPopup>
                {VAULT_KINDS.map((k) => (
                  <SelectItem key={k} value={k}>
                    {kindLabel(k)}
                  </SelectItem>
                ))}
              </SelectPopup>
            </Select>

            <Input
              aria-label={t('core.vault.labelAria')}
              placeholder={t('core.vault.labelPlaceholder')}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              data-testid="vault-label-input"
            />
          </div>

          {isCreatePem ? (
            <div className="flex flex-col gap-2">
              <Textarea
                rows={4}
                aria-label={t('core.vault.secretAria')}
                placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
                className="mono text-[11.5px]"
                data-testid="vault-secret-input"
              />
              <div className="flex flex-wrap items-center gap-2">
                <SecretInput
                  aria-label={t('host.add.credPassphrase')}
                  placeholder={t('host.add.credPassphrase')}
                  showLabel={t('core.agent.secret.showSecret')}
                  hideLabel={t('core.agent.secret.hideSecret')}
                  value={passphrase}
                  onChange={(e) => setPassphrase(e.target.value)}
                  wrapperClassName="min-w-[220px] flex-1"
                  data-testid="vault-passphrase-input"
                />
                <Button
                  size="sm"
                  variant="primary"
                  disabled={creating || !secret.trim()}
                  aria-label={t('core.vault.create')}
                  onClick={() => void handleCreate()}
                  data-testid="vault-store-btn"
                >
                  {creating && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {t('core.vault.create')}
                </Button>
              </div>
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-2">
              <SecretInput
                aria-label={t('core.vault.secretAria')}
                placeholder={t('core.vault.secretPlaceholder')}
                showLabel={t('core.agent.secret.showSecret')}
                hideLabel={t('core.agent.secret.hideSecret')}
                value={secret}
                onChange={(e) => setSecret(e.target.value)}
                wrapperClassName="min-w-[220px] flex-1"
                data-testid="vault-secret-input"
              />
              <Button
                size="sm"
                variant="primary"
                disabled={creating || !secret.trim()}
                aria-label={t('core.vault.create')}
                onClick={() => void handleCreate()}
                data-testid="vault-store-btn"
              >
                {creating && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.vault.create')}
              </Button>
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.vault.title')}</CardTitle>
          <Badge variant="primary">
            {credentials.length} {t('core.vault.handlesUnit')}
          </Badge>
        </CardHeader>
        <CardContent>
          {credentials.length === 0 ? (
            <div
              className="flex flex-col items-center gap-2 rounded-[var(--rh-radius-md)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)]/50 px-4 py-8 text-center"
              data-testid="vault-empty-state"
            >
              <KeyRoundIcon className="h-6 w-6 text-[var(--rh-text-muted)]" />
              <div className="text-[13px] font-semibold text-[var(--rh-text-primary)]">
                {t('core.vault.emptyTitle')}
              </div>
              <div className="max-w-[420px] text-[12px] text-[var(--rh-text-muted)]">
                {t('core.vault.emptyDesc')}
              </div>
            </div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('core.vault.colHandle')}</TableHead>
                  <TableHead>{t('core.vault.colLabel')}</TableHead>
                  <TableHead>{t('core.vault.colKind')}</TableHead>
                  <TableHead>{t('core.vault.colHint')}</TableHead>
                  <TableHead>{t('core.vault.colRefs')}</TableHead>
                  <TableHead>{t('core.vault.colActions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {credentials.map((c) => {
                  const isRefsLoading = Boolean(loadingRefs[c.ref]);
                  const loadedRefs = refsByHandle[c.ref];
                  return (
                    <TableRow key={c.ref}>
                      <TableCell className="mono">{stripCjkInMono(c.ref)}</TableCell>
                      <TableCell>{c.label}</TableCell>
                      <TableCell>
                        <Badge variant="neutral">{kindLabel(c.kind)}</Badge>
                      </TableCell>
                      <TableCell className="mono">{stripCjkInMono(c.hint)}</TableCell>
                      <TableCell>
                        <Popover>
                          <PopoverTrigger
                            render={
                              <Button
                                size="xs"
                                variant={c.refCount > 0 ? 'primary' : 'outline'}
                                aria-label={t('core.vault.inspectRefsAria', { ref: c.ref })}
                                onClick={() => void handleLoadRefs(c.ref)}
                              >
                                {c.refCount}{' '}
                                {c.refCount === 1
                                  ? t('core.vault.refSingle')
                                  : t('core.vault.refsCount')}
                              </Button>
                            }
                          />
                          <PopoverPopup>
                            <div className="flex flex-col gap-1.5">
                              <div className="mono font-semibold">{stripCjkInMono(c.ref)}</div>
                              {isRefsLoading ? (
                                <div className="flex items-center gap-1.5 text-[var(--rh-text-muted)]">
                                  <Loader2 className="h-3 w-3 animate-spin" />
                                  <span>{t('core.vault.loadingRefs')}</span>
                                </div>
                              ) : (loadedRefs ?? []).length === 0 ? (
                                <div className="text-[var(--rh-text-muted)]">
                                  {t('core.vault.noRefs')}
                                </div>
                              ) : (
                                (loadedRefs ?? []).map((u, idx) => (
                                  <div key={idx} className="mono text-[11px]">
                                    {stripCjkInMono(`${u.ownerType}:${u.ownerId} (${u.field})`)}
                                  </div>
                                ))
                              )}
                            </div>
                          </PopoverPopup>
                        </Popover>
                      </TableCell>
                      <TableCell>
                        <div className="flex items-center gap-1.5">
                          <Button
                            size="xs"
                            variant="outline"
                            aria-label={t('core.vault.rotateAria', { ref: c.ref })}
                            data-testid={`vault-rotate-${c.ref}`}
                            onClick={() => {
                              setRotateSecret('');
                              setRotatePassphrase('');
                              setRotateError('');
                              setRotateTarget(c);
                            }}
                          >
                            <RefreshCwIcon className="h-3 w-3" />
                            <span>{t('core.vault.rotate')}</span>
                          </Button>
                          <Button
                            size="xs"
                            variant="danger"
                            aria-label={t('core.vault.deleteAria', { ref: c.ref })}
                            onClick={() => {
                              setDeleteError('');
                              setDeleteTarget(c);
                            }}
                            data-testid={`vault-delete-${c.ref}`}
                          >
                            {c.refCount > 0 ? (
                              <ShieldAlertIcon className="h-3 w-3" />
                            ) : (
                              <Trash2Icon className="h-3 w-3" />
                            )}
                            <span>{t('core.vault.delete')}</span>
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      {/* Rotate Secret Dialog */}
      <Dialog
        open={Boolean(rotateTarget)}
        onOpenChange={(open) => {
          if (!open && !rotating) {
            closeRotateDialog();
          }
        }}
      >
        <DialogPopup
          className="max-w-[520px]"
          showCloseButton={!rotating}
          closeLabel={t('host.add.cancel')}
          data-testid="vault-rotate-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('core.vault.rotateDialogTitle')}</DialogTitle>
            <DialogDescription>
              {rotateTarget
                ? t('core.vault.rotateDialogDesc', {
                    label: rotateTarget.label || rotateTarget.ref,
                  })
                : ''}
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={(e) => void handleRotateSubmit(e)} className="flex min-h-0 flex-1 flex-col">
            <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
              {rotateError && (
                <Alert variant="danger" data-testid="vault-rotate-error">
                  <AlertDescription>{rotateError}</AlertDescription>
                </Alert>
              )}

              {rotateTarget && (
                <div className="flex flex-wrap items-center gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[11.5px]">
                  <span className="mono font-medium text-[var(--rh-text-primary)]">
                    {stripCjkInMono(rotateTarget.ref)}
                  </span>
                  <Badge variant="neutral">{kindLabel(rotateTarget.kind)}</Badge>
                </div>
              )}

              {isRotatePem ? (
                <>
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('core.vault.rotateNewSecretLabel')}</span>
                    <Textarea
                      rows={5}
                      aria-label={t('core.vault.rotateNewSecretLabel')}
                      placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                      value={rotateSecret}
                      onChange={(e) => setRotateSecret(e.target.value)}
                      className="mono text-[11.5px]"
                      data-testid="vault-rotate-secret-input"
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('host.add.credPassphrase')}</span>
                    <SecretInput
                      aria-label={t('host.add.credPassphrase')}
                      placeholder={t('host.add.credPassphrase')}
                      showLabel={t('core.agent.secret.showSecret')}
                      hideLabel={t('core.agent.secret.hideSecret')}
                      value={rotatePassphrase}
                      onChange={(e) => setRotatePassphrase(e.target.value)}
                      data-testid="vault-rotate-passphrase-input"
                    />
                  </label>
                </>
              ) : (
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('core.vault.rotateNewSecretLabel')}</span>
                  <SecretInput
                    aria-label={t('core.vault.rotateNewSecretLabel')}
                    placeholder={t('core.vault.secretPlaceholder')}
                    showLabel={t('core.agent.secret.showSecret')}
                    hideLabel={t('core.agent.secret.hideSecret')}
                    value={rotateSecret}
                    onChange={(e) => setRotateSecret(e.target.value)}
                    data-testid="vault-rotate-secret-input"
                  />
                </label>
              )}
            </div>

            <DialogFooter>
              <Button
                size="sm"
                variant="outline"
                disabled={rotating}
                onClick={closeRotateDialog}
                data-testid="vault-rotate-cancel-btn"
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                size="sm"
                type="submit"
                variant="primary"
                disabled={rotating || !rotateSecret.trim()}
                data-testid="vault-rotate-confirm-btn"
              >
                {rotating && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('core.vault.rotateConfirmBtn')}
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Delete Credential Confirmation Dialog */}
      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deleting) {
            setDeleteTarget(null);
            setDeleteError('');
          }
        }}
        title={t('core.vault.deleteConfirmTitle')}
        description={
          deleteTarget
            ? t('core.vault.deleteConfirmDesc', {
                label: deleteTarget.label || deleteTarget.ref,
              })
            : ''
        }
        detail={
          deleteTarget ? (
            <div className="flex flex-col gap-1.5">
              <div className="mono rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px]">
                {stripCjkInMono(deleteTarget.ref)}
              </div>
              {deleteTarget.refCount > 0 && (
                <div className="text-[11.5px] text-[var(--rh-warning)]">
                  {t('core.vault.deleteInUseHint', { count: deleteTarget.refCount })}
                </div>
              )}
            </div>
          ) : null
        }
        confirmLabel={t('core.vault.delete')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        busy={deleting}
        error={deleteError || null}
        onConfirm={handleConfirmDelete}
        testId="vault-delete-confirm"
      />
    </div>
  );
}
