import { EyeIcon, EyeOffIcon, KeyRoundIcon, ShieldCheckIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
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
  Textarea,
} from '@/components/ui';
import { HostsApi, type CredentialMeta, type HostRecord } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface EditHostModalProps {
  host: HostRecord | null;
  locale: string;
  credentials: CredentialMeta[];
  onClose: () => void;
  onHostUpdated: (updated: HostRecord) => void;
}

function parseTagsJson(tagsJson: string | undefined): string {
  if (!tagsJson) return '';
  try {
    const arr = JSON.parse(tagsJson) as unknown;
    if (Array.isArray(arr)) {
      return arr.filter((item): item is string => typeof item === 'string' && item.trim() !== '').join(', ');
    }
  } catch {
    // ignore malformed json
  }
  return '';
}

export function EditHostModal({
  host,
  locale,
  credentials,
  onClose,
  onHostUpdated,
}: EditHostModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const open = host !== null;

  const [name, setName] = useState('');
  const [role, setRole] = useState('direct');
  const [hostAddr, setHostAddr] = useState('');
  const [port, setPort] = useState('22');
  const [username, setUsername] = useState('root');
  const [credMode, setCredMode] = useState<'keep' | 'ssh_password' | 'ssh_private_key' | 'existing'>('keep');
  const [secret, setSecret] = useState('');
  const [showSecret, setShowSecret] = useState(false);
  const [passphrase, setPassphrase] = useState('');
  const [existingRef, setExistingRef] = useState('');
  const [monthlyBwGb, setMonthlyBwGb] = useState('1000');
  const [expireDate, setExpireDate] = useState('');
  const [provider, setProvider] = useState('');
  const [region, setRegion] = useState('');
  const [portRange, setPortRange] = useState('');
  const [tagsInput, setTagsInput] = useState('');
  const [notes, setNotes] = useState('');
  const [errorMsg, setErrorMsg] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const wipeTransientSecrets = () => {
    setSecret('');
    setPassphrase('');
    setShowSecret(false);
    setErrorMsg('');
  };

  useEffect(() => {
    if (!host) {
      wipeTransientSecrets();
      return;
    }
    setName(host.name || '');
    setRole(host.role || 'direct');
    setHostAddr(host.host || '');
    setPort(String(host.port || 22));
    setUsername(host.username || 'root');
    setCredMode('keep');
    setSecret('');
    setShowSecret(false);
    setPassphrase('');
    setExistingRef(host.credRef || '');
    setMonthlyBwGb(String(host.monthlyBwGb ?? 0));
    setExpireDate(host.expireDate || '');
    setProvider(host.provider || '');
    setRegion(host.region || '');
    setPortRange(host.portRange || '');
    setTagsInput(parseTagsJson(host.tagsJson));
    setNotes(host.notes || '');
    setErrorMsg('');
  }, [host]);

  const handleClose = () => {
    wipeTransientSecrets();
    onClose();
  };

  const handleSubmit = async () => {
    if (!host) return;
    setErrorMsg('');

    const targetHost = hostAddr.trim();
    const targetPort = Number(port);
    const targetUser = username.trim();
    const targetName = name.trim() || targetHost;
    let effectiveCredMode = credMode;
    if (effectiveCredMode === 'ssh_password' && secret.includes('-----BEGIN ')) {
      effectiveCredMode = 'ssh_private_key';
    }

    if (!targetHost || /[\s/\\@]/.test(targetHost)) {
      setErrorMsg(t('host.add.errInvalidHost'));
      return;
    }
    if (!Number.isInteger(targetPort) || targetPort < 1 || targetPort > 65535) {
      setErrorMsg(t('host.add.errInvalidPort'));
      return;
    }
    if (!targetUser) {
      setErrorMsg(t('host.add.errMissingFields'));
      return;
    }
    if ((effectiveCredMode === 'ssh_password' || effectiveCredMode === 'ssh_private_key') && !secret.trim()) {
      setErrorMsg(t('host.add.errMissingFields'));
      return;
    }
    if (effectiveCredMode === 'existing' && !existingRef.trim()) {
      setErrorMsg(t('host.add.errMissingFields'));
      return;
    }

    const parsedTags = tagsInput
      .split(/[,，]/)
      .map((s) => s.trim())
      .filter(Boolean);

    setSubmitting(true);
    try {
      const updated = await HostsApi.update({
        id: host.id,
        name: targetName,
        host: targetHost,
        port: targetPort,
        username: targetUser,
        role,
        tags: parsedTags,
        provider: provider.trim(),
        region: region.trim(),
        expireDate: expireDate.trim(),
        monthlyBwGb: Number(monthlyBwGb) || 0,
        networkMode: host.networkMode,
        portRange: portRange.trim(),
        internalIp: host.internalIp,
        notes: notes.trim(),
        credMode: effectiveCredMode,
        secret:
          effectiveCredMode === 'ssh_password' || effectiveCredMode === 'ssh_private_key'
            ? secret
            : undefined,
        passphrase: effectiveCredMode === 'ssh_private_key' && passphrase ? passphrase : undefined,
        credRef: effectiveCredMode === 'existing' ? existingRef.trim() : undefined,
      });
      wipeTransientSecrets();
      onHostUpdated(updated);
      onClose();
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (/duplicate/i.test(msg)) setErrorMsg(t('host.add.errDuplicate'));
      else if (/port/i.test(msg)) setErrorMsg(t('host.add.errInvalidPort'));
      else if (/invalid host/i.test(msg)) setErrorMsg(t('host.add.errInvalidHost'));
      else setErrorMsg(msg);
    } finally {
      setSubmitting(false);
    }
  };

  const sshCreds = credentials.filter(
    (c) => c.kind === 'ssh_password' || c.kind === 'ssh_private_key' || c.ref.startsWith('vault://ssh/'),
  );
  const roleLabel =
    role === 'relay'
      ? t('host.tree.tag.relay')
      : role === 'landing'
        ? t('host.tree.tag.landing')
        : role === 'general'
          ? t('host.tree.tag.general')
          : t('host.tree.tag.direct');
  const credModeLabel =
    credMode === 'ssh_password'
      ? t('host.edit.credRotatePassword')
      : credMode === 'ssh_private_key'
        ? t('host.edit.credRotateKey')
        : credMode === 'existing'
          ? t('host.edit.credSwitchExisting')
          : t('host.edit.credKeep');
  const selectedExistingCred = sshCreds.find((c) => c.ref === existingRef);
  const existingCredLabel = selectedExistingCred
    ? `${selectedExistingCred.label} (${selectedExistingCred.ref})`
    : existingRef || t('host.edit.credSwitchExisting');

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) handleClose();
      }}
    >
      <DialogPopup closeLabel={t('host.add.cancel')} className="max-w-[664px]" data-testid="edit-host-modal">
        <DialogHeader>
          <DialogTitle>{t('host.edit.title')}</DialogTitle>
          <DialogDescription>{t('host.edit.subtitle')}</DialogDescription>
        </DialogHeader>

        <div className="flex max-h-[64vh] flex-col gap-3 overflow-y-auto p-4">
          {errorMsg && (
            <Alert variant="danger" data-testid="edit-host-error">
              {errorMsg}
            </Alert>
          )}

          <div className="rh-grid-2">
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.alias')}</span>
              <Input
                aria-label={t('host.add.alias')}
                value={name}
                onChange={(e) => setName(e.target.value)}
                data-testid="edit-host-name-input"
              />
            </label>
            <div className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.tagGroup')}</span>
              <Select value={role} onValueChange={(v) => setRole(String(v))}>
                <SelectTrigger aria-label={t('host.add.tagGroup')} data-testid="edit-host-role-select">
                  <SelectValue>{roleLabel}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="direct">{t('host.tree.tag.direct')}</SelectItem>
                  <SelectItem value="relay">{t('host.tree.tag.relay')}</SelectItem>
                  <SelectItem value="landing">{t('host.tree.tag.landing')}</SelectItem>
                  <SelectItem value="general">{t('host.tree.tag.general')}</SelectItem>
                </SelectPopup>
              </Select>
            </div>
          </div>

          <div className="rh-grid-3">
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.address')}</span>
              <Input
                aria-label={t('host.add.address')}
                value={hostAddr}
                onChange={(e) => setHostAddr(e.target.value)}
                className="mono"
                data-testid="edit-host-ip-input"
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.port')}</span>
              <Input
                aria-label={t('host.add.port')}
                value={port}
                onChange={(e) => setPort(e.target.value)}
                className="mono"
                data-testid="edit-host-port-input"
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.username')}</span>
              <Input
                aria-label={t('host.add.username')}
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                className="mono"
                data-testid="edit-host-user-input"
              />
            </label>
          </div>

          {/* SSH Credential Rotation Card */}
          <div
            className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-3"
            data-testid="edit-host-cred-section"
          >
            <div className="flex flex-wrap items-center justify-between gap-2 text-[11.5px]">
              <span className="font-medium text-[var(--rh-text-primary)]">{t('host.edit.currentCred')}</span>
              <Badge variant="neutral" className="mono gap-1" data-testid="edit-host-current-cred-badge">
                <KeyRoundIcon className="h-3 w-3" />
                <span>{stripCjkInMono(host?.credRef || 'unbound')}</span>
              </Badge>
            </div>

            <div className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.credBind')}</span>
              <Select
                value={credMode}
                onValueChange={(v) => {
                  setCredMode(v as 'keep' | 'ssh_password' | 'ssh_private_key' | 'existing');
                  setErrorMsg('');
                }}
              >
                <SelectTrigger aria-label={t('host.add.credBind')} data-testid="edit-host-cred-mode">
                  <SelectValue>{credModeLabel}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="keep">{t('host.edit.credKeep')}</SelectItem>
                  <SelectItem value="ssh_password">{t('host.edit.credRotatePassword')}</SelectItem>
                  <SelectItem value="ssh_private_key">{t('host.edit.credRotateKey')}</SelectItem>
                  <SelectItem value="existing">{t('host.edit.credSwitchExisting')}</SelectItem>
                </SelectPopup>
              </Select>
            </div>

            {credMode === 'ssh_password' && (
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.credSecret')}</span>
                <div className="relative flex items-center">
                  <Input
                    type={showSecret ? 'text' : 'password'}
                    autoComplete="new-password"
                    aria-label={t('host.add.credSecret')}
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    className="pr-8"
                    data-testid="edit-host-secret-input"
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
            )}

            {credMode === 'ssh_private_key' && (
              <div className="flex flex-col gap-2">
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.credSecret')}</span>
                  <Textarea
                    rows={4}
                    aria-label={t('host.add.credSecret')}
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                    className="mono text-[11.5px]"
                    data-testid="edit-host-secret-input"
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.credPassphrase')}</span>
                  <Input
                    type="password"
                    aria-label={t('host.add.credPassphrase')}
                    value={passphrase}
                    onChange={(e) => setPassphrase(e.target.value)}
                    data-testid="edit-host-passphrase-input"
                  />
                </label>
              </div>
            )}

            {credMode === 'existing' && (
              <div className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.edit.credSwitchExisting')}</span>
                <Select value={existingRef} onValueChange={(v) => setExistingRef(String(v))}>
                  <SelectTrigger aria-label={t('host.edit.credSwitchExisting')} data-testid="edit-host-existing-select">
                    <SelectValue>{existingCredLabel}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {sshCreds.map((c) => (
                      <SelectItem key={c.ref} value={c.ref}>
                        {c.label} ({c.ref})
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </div>
            )}
          </div>

          <div className="rh-grid-2">
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.quotaGb')}</span>
              <Input
                aria-label={t('host.add.quotaGb')}
                value={monthlyBwGb}
                onChange={(e) => setMonthlyBwGb(e.target.value)}
                className="mono"
                data-testid="edit-host-bw-input"
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.expireDate')}</span>
              <Input
                aria-label={t('host.add.expireDate')}
                value={expireDate}
                onChange={(e) => setExpireDate(e.target.value)}
                placeholder="YYYY-MM-DD"
                className="mono"
                data-testid="edit-host-expire-input"
              />
            </label>
          </div>

          <div className="rh-grid-3">
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.provider')}</span>
              <Input
                aria-label={t('host.add.provider')}
                value={provider}
                onChange={(e) => setProvider(e.target.value)}
                data-testid="edit-host-provider-input"
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.region')}</span>
              <Input
                aria-label={t('host.add.region')}
                value={region}
                onChange={(e) => setRegion(e.target.value)}
                data-testid="edit-host-region-input"
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.portRange')}</span>
              <Input
                aria-label={t('host.add.portRange')}
                value={portRange}
                onChange={(e) => setPortRange(e.target.value)}
                placeholder="10000-10050"
                className="mono"
                data-testid="edit-host-port-range-input"
              />
            </label>
          </div>

          <div className="rh-grid-2">
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.edit.tags')}</span>
              <Input
                aria-label={t('host.edit.tags')}
                value={tagsInput}
                onChange={(e) => setTagsInput(e.target.value)}
                data-testid="edit-host-tags-input"
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.notes')}</span>
              <Input
                aria-label={t('host.add.notes')}
                value={notes}
                onChange={(e) => setNotes(e.target.value)}
                data-testid="edit-host-notes-input"
              />
            </label>
          </div>
        </div>

        <DialogFooter className="flex-wrap justify-between gap-2">
          <span className="flex min-w-0 items-center gap-1.5 text-[11px] text-[var(--rh-text-muted)]">
            <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
            <span className="truncate">{t('host.edit.vaultHint')}</span>
          </span>
          <div className="flex shrink-0 items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              aria-label={t('host.add.cancel')}
              data-testid="edit-host-cancel-btn"
              onClick={handleClose}
            >
              {t('host.add.cancel')}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={submitting}
              aria-label={t('host.edit.save')}
              data-testid="edit-host-save-btn"
              onClick={() => void handleSubmit()}
            >
              {t('host.edit.save')}
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
