import { Loader2, ShieldCheckIcon, SparklesIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useState } from 'react';
import {
  Alert,
  Button,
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
  Textarea,
} from '@/components/ui';
import {
  HostsApi,
  type AddHostResult,
  type CredentialMeta,
  type HostRecord,
  type PhysicalNICInfo,
  type SshRouteMode,
} from '@/lib/bridge';
import { formatHostAddress } from '@/lib/host-format';
import { translate } from '@/lib/i18n';
import {
  SshRoutePolicySection,
  validateSshRouteFields,
} from './SshRoutePolicySection';

export interface AddHostModalProps {
  open: boolean;
  locale: string;
  credentials: CredentialMeta[];
  hosts?: HostRecord[];
  onOpenChange: (open: boolean) => void;
  onHostAdded: (res: AddHostResult) => void;
  onSmartImportWithAgent?: () => void;
}

function isValidYmdDate(raw: string): boolean {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(raw);
  if (!m) return false;
  const year = Number(m[1]);
  const month = Number(m[2]);
  const day = Number(m[3]);
  if (month < 1 || month > 12 || day < 1 || day > 31) return false;
  const dt = new Date(Date.UTC(year, month - 1, day));
  return (
    dt.getUTCFullYear() === year &&
    dt.getUTCMonth() === month - 1 &&
    dt.getUTCDate() === day
  );
}

export function AddHostModal({
  open,
  locale,
  credentials,
  hosts = [],
  onOpenChange,
  onHostAdded,
  onSmartImportWithAgent,
}: AddHostModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const [name, setName] = useState('');
  const [role, setRole] = useState('direct');
  const [host, setHost] = useState('');
  const [port, setPort] = useState('22');
  const [username, setUsername] = useState('root');
  const [credMode, setCredMode] = useState<'ssh_password' | 'ssh_private_key' | 'existing'>('ssh_password');
  const [secret, setSecret] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [existingRef, setExistingRef] = useState('');
  const [sshRouteMode, setSshRouteMode] = useState<SshRouteMode>('system');
  const [sshProxyUrl, setSshProxyUrl] = useState('');
  const [sshJumpHostId, setSshJumpHostId] = useState('');
  const [sshBindNic, setSshBindNic] = useState('');
  const [consoleUrl, setConsoleUrl] = useState('');
  const [consoleNote, setConsoleNote] = useState('');
  const [physicalNics, setPhysicalNics] = useState<PhysicalNICInfo[]>([]);
  const [monthlyBwGb, setMonthlyBwGb] = useState('1000');
  const [expireDate, setExpireDate] = useState('');
  const [provider, setProvider] = useState('');
  const [region, setRegion] = useState('');
  const [portRange, setPortRange] = useState('');
  const [tagsInput, setTagsInput] = useState('');
  const [notes, setNotes] = useState('');
  const [errorMsg, setErrorMsg] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const resetForm = () => {
    setName('');
    setRole('direct');
    setHost('');
    setPort('22');
    setUsername('root');
    setCredMode('ssh_password');
    setSecret('');
    setPassphrase('');
    setExistingRef('');
    setSshRouteMode('system');
    setSshProxyUrl('');
    setSshJumpHostId('');
    setSshBindNic('');
    setConsoleUrl('');
    setConsoleNote('');
    setMonthlyBwGb('1000');
    setExpireDate('');
    setProvider('');
    setRegion('');
    setPortRange('');
    setTagsInput('');
    setNotes('');
    setErrorMsg('');
  };

  // Wipe transient secrets whenever modal closes; load physical NICs when opened
  useEffect(() => {
    if (!open) {
      resetForm();
      return;
    }
    let cancelled = false;
    void HostsApi.listPhysicalNICs()
      .then((list) => {
        if (!cancelled) setPhysicalNics(list);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [open]);

  useEffect(() => {
    return () => {
      setSecret('');
      setPassphrase('');
    };
  }, []);

  const formatMissingFields = (missing: string[]): string => {
    const labels = missing.map((code) => {
      if (code === 'host') return t('host.add.address');
      if (code === 'username') return t('host.add.username');
      if (code === 'credential') return t('host.add.missingCredential');
      return code;
    });
    return labels.join(locale.toLowerCase().startsWith('zh') ? '、' : ', ');
  };

  const handleSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (submitting) return;
    setErrorMsg('');
    const targetHost = formatHostAddress(host);
    const targetPort = Number(port);
    const targetUser = username.trim();
    const targetName = name.trim();
    const targetSecret = secret;
    let targetAuthKind = credMode;
    if (targetAuthKind !== 'existing' && targetSecret.includes('-----BEGIN ')) {
      targetAuthKind = 'ssh_private_key';
    }

    if (!targetHost || /[\s/\\@]/.test(targetHost)) {
      setErrorMsg(t('host.add.errInvalidHost'));
      return;
    }
    if (!Number.isInteger(targetPort) || targetPort < 1 || targetPort > 65535) {
      setErrorMsg(t('host.add.errInvalidPort'));
      return;
    }
    const cleanExpire = expireDate.trim();
    if (cleanExpire && !isValidYmdDate(cleanExpire)) {
      setErrorMsg(t('host.add.errInvalidExpireDate'));
      return;
    }
    const cleanBw = monthlyBwGb.trim();
    const parsedBw = cleanBw === '' ? 0 : Number(cleanBw);
    if (!Number.isFinite(parsedBw) || parsedBw < 0) {
      setErrorMsg(t('host.add.errInvalidBandwidth'));
      return;
    }

    const missingSubmit: string[] = [];
    if (!targetUser) missingSubmit.push('username');
    if (
      (targetAuthKind !== 'existing' && !targetSecret.trim()) ||
      (targetAuthKind === 'existing' && !existingRef)
    ) {
      missingSubmit.push('credential');
    }
    if (missingSubmit.length > 0) {
      setErrorMsg(`${t('host.add.errMissingFields')} (${formatMissingFields(missingSubmit)})`);
      return;
    }
    const routeErr = validateSshRouteFields(locale, sshRouteMode, sshProxyUrl, sshJumpHostId);
    if (routeErr) {
      setErrorMsg(routeErr);
      return;
    }

    const parsedTags = tagsInput
      .split(/[,，]/)
      .map((s) => s.trim())
      .filter(Boolean);

    setSubmitting(true);
    try {
      const res = await HostsApi.create({
        name: targetName || targetHost,
        host: targetHost,
        port: targetPort,
        username: targetUser,
        authKind: targetAuthKind === 'existing' ? undefined : targetAuthKind,
        secret: targetAuthKind === 'existing' ? undefined : targetSecret,
        passphrase: targetAuthKind === 'ssh_private_key' ? passphrase : undefined,
        credRef: targetAuthKind === 'existing' ? existingRef : undefined,
        role,
        tags: parsedTags.length ? parsedTags : undefined,
        provider: provider.trim(),
        region: region.trim(),
        expireDate: cleanExpire || undefined,
        monthlyBwGb: parsedBw,
        portRange: portRange.trim(),
        notes: notes.trim(),
        sshRouteMode,
        sshProxyUrl: sshRouteMode === 'proxy' ? sshProxyUrl.trim() : '',
        sshJumpHostId: sshRouteMode === 'jump' ? sshJumpHostId.trim() : '',
        sshBindNic: sshRouteMode === 'direct_nic' ? sshBindNic.trim() : '',
        consoleUrl: consoleUrl.trim(),
        consoleNote: consoleNote.trim(),
      });
      // Immediately wipe secret from React state before closing
      resetForm();
      onHostAdded(res);
      onOpenChange(false);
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
    credMode === 'ssh_private_key'
      ? t('host.add.credPrivateKey')
      : credMode === 'existing'
        ? t('host.add.credExisting')
        : t('host.add.credPassword');
  const selectedExistingCred = sshCreds.find((c) => c.ref === existingRef);
  const existingCredLabel = selectedExistingCred
    ? `${selectedExistingCred.label} (${selectedExistingCred.ref})`
    : existingRef || t('host.add.credExisting');

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && submitting) return;
        if (!next) resetForm();
        onOpenChange(next);
      }}
    >
      <DialogPopup
        showCloseButton={!submitting}
        closeLabel={t('host.add.cancel')}
        className="max-w-[664px]"
        data-testid="add-host-modal"
      >
        <DialogHeader>
          <DialogTitle>{t('host.add.title')}</DialogTitle>
          <DialogDescription>{t('host.add.subtitle')}</DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex min-h-0 flex-1 flex-col">
          <div className="flex max-h-[64vh] min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
            {/* AI Agent Smart Import Banner */}
            {onSmartImportWithAgent && (
              <div
                className="flex flex-wrap items-center justify-between gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)] bg-[var(--rh-agent-soft)]/70 px-3 py-2.5"
                data-testid="add-host-agent-import-banner"
              >
                <div className="flex min-w-0 flex-1 items-start gap-2">
                  <SparklesIcon className="mt-0.5 h-4 w-4 shrink-0 text-[var(--rh-agent-text)]" />
                  <div className="min-w-0">
                    <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                      {t('host.add.agentImportTitle')}
                    </div>
                    <div className="text-[11px] leading-snug text-[var(--rh-text-secondary)]">
                      {t('host.add.agentImportDesc')}
                    </div>
                  </div>
                </div>
                <Button
                  size="xs"
                  variant="agent"
                  disabled={submitting}
                  aria-label={t('host.add.agentImportBtn')}
                  data-testid="add-host-agent-import-btn"
                  onClick={() => {
                    resetForm();
                    onOpenChange(false);
                    onSmartImportWithAgent();
                  }}
                >
                  <SparklesIcon className="h-3.5 w-3.5" />
                  <span>{t('host.add.agentImportBtn')}</span>
                </Button>
              </div>
            )}

            {errorMsg && (
              <Alert variant="danger" data-testid="add-host-error">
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
                  placeholder="JP-Tokyo-01"
                  data-testid="add-host-name-input"
                />
              </label>
              <div className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.tagGroup')}</span>
                <Select value={role} onValueChange={(v) => v && setRole(v)}>
                  <SelectTrigger aria-label={t('host.add.tagGroup')} data-testid="add-host-role-select">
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
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.address')} *</span>
                <Input
                  aria-label={t('host.add.address')}
                  value={host}
                  onChange={(e) => setHost(e.target.value)}
                  placeholder="203.0.113.42"
                  className="mono"
                  data-testid="add-host-ip-input"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.port')} *</span>
                <Input
                  aria-label={t('host.add.port')}
                  value={port}
                  onChange={(e) => setPort(e.target.value)}
                  className="mono"
                  data-testid="add-host-port-input"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.username')} *</span>
                <Input
                  aria-label={t('host.add.username')}
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  className="mono"
                  data-testid="add-host-user-input"
                />
              </label>
            </div>

            <div className="flex flex-col gap-1 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">{t('host.add.credBind')} *</span>
              <Select
                value={credMode}
                onValueChange={(v) => {
                  if (!v) return;
                  setSecret('');
                  setPassphrase('');
                  setCredMode(v as 'ssh_password' | 'ssh_private_key' | 'existing');
                  setErrorMsg('');
                }}
              >
                <SelectTrigger aria-label={t('host.add.credBind')} data-testid="add-host-cred-mode">
                  <SelectValue>{credModeLabel}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="ssh_password">{t('host.add.credPassword')}</SelectItem>
                  <SelectItem value="ssh_private_key">{t('host.add.credPrivateKey')}</SelectItem>
                  <SelectItem value="existing">{t('host.add.credExisting')}</SelectItem>
                </SelectPopup>
              </Select>
            </div>

            {credMode === 'ssh_password' && (
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.credSecret')} *</span>
                <SecretInput
                  aria-label={t('host.add.credSecret')}
                  showLabel={t('core.agent.secret.showSecret')}
                  hideLabel={t('core.agent.secret.hideSecret')}
                  value={secret}
                  onChange={(e) => setSecret(e.target.value)}
                  data-testid="add-host-secret-input"
                />
              </label>
            )}

            {credMode === 'ssh_private_key' && (
              <div className="flex flex-col gap-2">
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.credSecret')} *</span>
                  <Textarea
                    rows={4}
                    aria-label={t('host.add.credSecret')}
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                    className="mono text-[11.5px]"
                    data-testid="add-host-secret-input"
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.credPassphrase')}</span>
                  <SecretInput
                    aria-label={t('host.add.credPassphrase')}
                    showLabel={t('core.agent.secret.showSecret')}
                    hideLabel={t('core.agent.secret.hideSecret')}
                    value={passphrase}
                    onChange={(e) => setPassphrase(e.target.value)}
                  />
                </label>
              </div>
            )}

            {credMode === 'existing' && (
              <div className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.credExisting')} *</span>
                {sshCreds.length === 0 ? (
                  <div
                    className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[11.5px] text-[var(--rh-text-muted)]"
                    data-testid="add-host-no-existing-creds"
                  >
                    {t('host.add.noExistingCreds')}
                  </div>
                ) : (
                  <Select value={existingRef} onValueChange={(v) => v && setExistingRef(v)}>
                    <SelectTrigger aria-label={t('host.add.credExisting')}>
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
                )}
              </div>
            )}

            <SshRoutePolicySection
              prefix="add-host"
              locale={locale}
              sshRouteMode={sshRouteMode}
              sshProxyUrl={sshProxyUrl}
              sshJumpHostId={sshJumpHostId}
              sshBindNic={sshBindNic}
              consoleUrl={consoleUrl}
              consoleNote={consoleNote}
              hosts={hosts}
              physicalNics={physicalNics}
              onChangeRouteMode={setSshRouteMode}
              onChangeProxyUrl={setSshProxyUrl}
              onChangeJumpHostId={setSshJumpHostId}
              onChangeBindNic={setSshBindNic}
              onChangeConsoleUrl={setConsoleUrl}
              onChangeConsoleNote={setConsoleNote}
            />

            <div className="rh-grid-2">
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.quotaGb')}</span>
                <Input
                  aria-label={t('host.add.quotaGb')}
                  value={monthlyBwGb}
                  onChange={(e) => setMonthlyBwGb(e.target.value)}
                  className="mono"
                  data-testid="add-host-bw-input"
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
                  data-testid="add-host-expire-input"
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
                  data-testid="add-host-provider-input"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.region')}</span>
                <Input
                  aria-label={t('host.add.region')}
                  value={region}
                  onChange={(e) => setRegion(e.target.value)}
                  data-testid="add-host-region-input"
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
                  data-testid="add-host-port-range-input"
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
                  data-testid="add-host-tags-input"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.notes')}</span>
                <Input
                  aria-label={t('host.add.notes')}
                  value={notes}
                  onChange={(e) => setNotes(e.target.value)}
                  data-testid="add-host-notes-input"
                />
              </label>
            </div>
          </div>

          <DialogFooter className="flex-wrap justify-between gap-2">
            <span
              className="flex min-w-0 items-center gap-1.5 text-[11px] text-[var(--rh-text-muted)]"
              data-testid="add-host-async-probe-caption"
            >
              <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
              <span className="truncate">{t('host.add.zeroWriteHint')}</span>
            </span>
            <div className="flex shrink-0 items-center gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={submitting}
                aria-label={t('host.add.cancel')}
                onClick={() => {
                  resetForm();
                  onOpenChange(false);
                }}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                size="sm"
                type="submit"
                variant="primary"
                disabled={submitting}
                aria-label={t('host.add.submit')}
                data-testid="add-host-submit-btn"
              >
                {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('host.add.submit')}
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogPopup>
    </Dialog>
  );
}
