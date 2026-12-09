import { KeyRoundIcon, Loader2, RotateCcwIcon, ShieldCheckIcon, SparklesIcon, XIcon } from 'lucide-react';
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
  getAllAutoTags,
  parseHostAutoTags,
  type AutoTagTone,
  type CredentialMeta,
  type HostRecord,
  type PhysicalNICInfo,
  type SshRouteMode,
} from '@/lib/bridge';
import { formatHostAddress } from '@/lib/host-format';
import { stripCjkInMono, translate } from '@/lib/i18n';
import {
  SshRoutePolicySection,
  normalizeSshRouteMode,
  validateSshRouteFields,
} from './SshRoutePolicySection';

export interface EditHostModalProps {
  host: HostRecord | null;
  locale: string;
  credentials: CredentialMeta[];
  hosts?: HostRecord[];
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

function editAutoTagClasses(tone: AutoTagTone): string {
  switch (tone) {
    case 'success':
      return 'border-[var(--rh-success)]/35 bg-[var(--rh-success-soft)]/75 text-[var(--rh-success)]';
    case 'primary':
      return 'border-[var(--rh-primary)]/35 bg-[var(--rh-primary-soft)]/75 text-[var(--rh-brand-text)]';
    case 'warn':
      return 'border-[var(--rh-warning)]/40 bg-[var(--rh-warning-soft)]/75 text-[var(--rh-warning)]';
    case 'danger':
      return 'border-[var(--rh-danger)]/40 bg-[var(--rh-danger-soft)]/75 text-[var(--rh-danger)]';
    case 'neutral':
    default:
      return 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)]';
  }
}

function formatEditTagTs(raw?: string): string {
  if (!raw) return '';
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return raw;
  return dt.toISOString().replace('T', ' ').slice(0, 16);
}

export function EditHostModal({
  host,
  locale,
  credentials,
  hosts = [],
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
  const [networkMode, setNetworkMode] = useState('public_ip');
  const [networkModeTouched, setNetworkModeTouched] = useState(false);
  const [portRange, setPortRange] = useState('');
  const [tagsInput, setTagsInput] = useState('');
  const [mutedDimsDraft, setMutedDimsDraft] = useState<string[]>([]);
  const [notes, setNotes] = useState('');
  const [resetHostKey, setResetHostKey] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const wipeTransientSecrets = () => {
    setSecret('');
    setPassphrase('');
    setErrorMsg('');
  };

  useEffect(() => {
    if (!host) {
      wipeTransientSecrets();
      setResetHostKey(false);
      return;
    }
    setName(host.name || '');
    setRole(host.role || 'direct');
    setHostAddr(formatHostAddress(host.host || ''));
    setPort(String(host.port || 22));
    setUsername(host.username || 'root');
    setCredMode('keep');
    setSecret('');
    setPassphrase('');
    setExistingRef(host.credRef || '');
    setSshRouteMode(normalizeSshRouteMode(host.sshRouteMode));
    setSshProxyUrl(host.sshProxyUrl || '');
    setSshJumpHostId(host.sshJumpHostId || '');
    setSshBindNic(host.sshBindNic || '');
    setConsoleUrl(host.consoleUrl || '');
    setConsoleNote(host.consoleNote || '');
    setMonthlyBwGb(String(host.monthlyBwGb ?? 0));
    setExpireDate(host.expireDate || '');
    setProvider(host.provider || '');
    setRegion(host.region || '');
    setNetworkMode(host.networkMode || 'public_ip');
    setNetworkModeTouched(false);
    setPortRange(host.portRange || '');
    setTagsInput(parseTagsJson(host.tagsJson));
    setMutedDimsDraft(parseHostAutoTags(host.autoTagsJson).muted);
    setNotes(host.notes || '');
    setResetHostKey(false);
    setErrorMsg('');
    let cancelled = false;
    void HostsApi.listPhysicalNICs()
      .then((list) => {
        if (!cancelled) setPhysicalNics(list);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [host]);

  useEffect(() => {
    return () => {
      setSecret('');
      setPassphrase('');
    };
  }, []);

  const handleClose = () => {
    if (submitting) return;
    wipeTransientSecrets();
    onClose();
  };

  const handleSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!host || submitting) return;
    setErrorMsg('');

    const targetHost = formatHostAddress(hostAddr);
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
    if ((effectiveCredMode === 'ssh_password' || effectiveCredMode === 'ssh_private_key') && !secret.trim()) {
      setErrorMsg(t('host.add.errMissingFields'));
      return;
    }
    if (effectiveCredMode === 'existing' && !existingRef.trim()) {
      setErrorMsg(t('host.add.errMissingFields'));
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
      const cleanPortRange = portRange.trim();
      const effectiveNetworkMode =
        networkModeTouched
          ? networkMode
          : cleanPortRange && networkMode === 'public_ip'
            ? 'nat'
            : !cleanPortRange && networkMode === 'nat'
              ? 'public_ip'
              : networkMode || 'public_ip';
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
        expireDate: cleanExpire,
        monthlyBwGb: parsedBw,
        networkMode: effectiveNetworkMode,
        portRange: cleanPortRange,
        internalIp: host.internalIp,
        notes: notes.trim(),
        sshRouteMode,
        sshProxyUrl: sshRouteMode === 'proxy' ? sshProxyUrl.trim() : '',
        sshJumpHostId: sshRouteMode === 'jump' ? sshJumpHostId.trim() : '',
        sshBindNic: sshRouteMode === 'direct_nic' ? sshBindNic.trim() : '',
        consoleUrl: consoleUrl.trim(),
        consoleNote: consoleNote.trim(),
        replaceOptional: true,
        ...(resetHostKey ? { resetHostKey: true } : {}),
        credMode: effectiveCredMode,
        secret:
          effectiveCredMode === 'ssh_password' || effectiveCredMode === 'ssh_private_key'
            ? secret
            : undefined,
        passphrase: effectiveCredMode === 'ssh_private_key' && passphrase ? passphrase : undefined,
        credRef: effectiveCredMode === 'existing' ? existingRef.trim() : undefined,
      });
      const prevMutedSorted = [...parseHostAutoTags(host.autoTagsJson).muted].sort().join(',');
      const nextMutedSorted = [...mutedDimsDraft].sort().join(',');
      const finalHost =
        prevMutedSorted !== nextMutedSorted
          ? await HostsApi.setHostMutedAutoTags(host.id, mutedDimsDraft)
          : updated;
      wipeTransientSecrets();
      onHostUpdated(finalHost);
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
      <DialogPopup
        showCloseButton={!submitting}
        closeLabel={t('host.add.cancel')}
        className="max-w-[664px]"
        data-testid="edit-host-modal"
      >
        <DialogHeader>
          <DialogTitle>{t('host.edit.title')}</DialogTitle>
          <DialogDescription>{t('host.edit.subtitle')}</DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex min-h-0 flex-1 flex-col">
          <div className="flex max-h-[64vh] min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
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
                <Select value={role} onValueChange={(v) => v && setRole(v)}>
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
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.address')} *</span>
                <Input
                  aria-label={t('host.add.address')}
                  value={hostAddr}
                  onChange={(e) => setHostAddr(e.target.value)}
                  className="mono"
                  data-testid="edit-host-ip-input"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.port')} *</span>
                <Input
                  aria-label={t('host.add.port')}
                  value={port}
                  onChange={(e) => setPort(e.target.value)}
                  className="mono"
                  data-testid="edit-host-port-input"
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.username')} *</span>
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

              {host?.hostKeyFp?.trim() && (
                <div
                  className="flex flex-col gap-1 border-t border-[var(--rh-border-subtle)] pt-2 text-[11.5px]"
                  data-testid="edit-host-hostkey-row"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-1 items-center gap-1.5">
                      <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                      <span className="shrink-0 text-[var(--rh-text-secondary)]">
                        {t('host.edit.hostKeyLabel')}
                      </span>
                      <code
                        className={`mono truncate rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-1.5 py-0.5 text-[10.5px] ${
                          resetHostKey
                            ? 'text-[var(--rh-warning)] line-through opacity-75'
                            : 'text-[var(--rh-text-primary)]'
                        }`}
                        title={stripCjkInMono(host.hostKeyFp.trim())}
                        data-testid="edit-host-hostkey-fp"
                      >
                        {stripCjkInMono(host.hostKeyFp.trim())}
                      </code>
                    </div>
                    <Button
                      type="button"
                      size="xs"
                      variant={resetHostKey ? 'danger' : 'outline'}
                      disabled={submitting}
                      aria-pressed={resetHostKey}
                      aria-label={
                        resetHostKey
                          ? t('host.edit.resetHostKeyPending')
                          : t('host.edit.resetHostKey')
                      }
                      data-testid="edit-host-reset-key-btn"
                      onClick={() => setResetHostKey((prev) => !prev)}
                    >
                      <RotateCcwIcon className="h-3 w-3" />
                      <span>
                        {resetHostKey
                          ? t('host.edit.resetHostKeyPending')
                          : t('host.edit.resetHostKey')}
                      </span>
                    </Button>
                  </div>
                  {resetHostKey && (
                    <span
                      className="text-[10.5px] text-[var(--rh-warning)]"
                      data-testid="edit-host-reset-key-hint"
                    >
                      {t('host.edit.resetHostKeyHint')}
                    </span>
                  )}
                </div>
              )}

              <div className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.credBind')}</span>
                <Select
                  value={credMode}
                  onValueChange={(v) => {
                    if (!v) return;
                    wipeTransientSecrets();
                    setCredMode(v as 'keep' | 'ssh_password' | 'ssh_private_key' | 'existing');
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
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.credSecret')} *</span>
                  <SecretInput
                    aria-label={t('host.add.credSecret')}
                    showLabel={t('core.agent.secret.showSecret')}
                    hideLabel={t('core.agent.secret.hideSecret')}
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    data-testid="edit-host-secret-input"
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
                      data-testid="edit-host-secret-input"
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
                      data-testid="edit-host-passphrase-input"
                    />
                  </label>
                </div>
              )}

              {credMode === 'existing' && (
                <div className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.edit.credSwitchExisting')} *</span>
                  {sshCreds.length === 0 ? (
                    <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[11.5px] text-[var(--rh-text-muted)]">
                      {t('host.add.noExistingCreds')}
                    </div>
                  ) : (
                    <Select value={existingRef} onValueChange={(v) => v && setExistingRef(v)}>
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
                  )}
                </div>
              )}
            </div>

            <SshRoutePolicySection
              prefix="edit-host"
              locale={locale}
              sshRouteMode={sshRouteMode}
              sshProxyUrl={sshProxyUrl}
              sshJumpHostId={sshJumpHostId}
              sshBindNic={sshBindNic}
              consoleUrl={consoleUrl}
              consoleNote={consoleNote}
              hosts={hosts}
              currentHostId={host?.id}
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

            <div className="rh-grid-2">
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
            </div>

            <div className="rh-grid-2">
              <div className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.networkMode')}</span>
                <Select
                  value={networkMode}
                  onValueChange={(v) => {
                    if (!v) return;
                    setNetworkMode(v);
                    setNetworkModeTouched(true);
                  }}
                >
                  <SelectTrigger
                    aria-label={t('host.add.networkMode')}
                    data-testid="edit-host-network-mode-select"
                  >
                    <SelectValue>{t(`host.overview.netMode.${networkMode || 'public_ip'}`)}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value="public_ip">{t('host.overview.netMode.public_ip')}</SelectItem>
                    <SelectItem value="nat">{t('host.overview.netMode.nat')}</SelectItem>
                    <SelectItem value="dual_stack">{t('host.overview.netMode.dual_stack')}</SelectItem>
                    <SelectItem value="ipv6_only">{t('host.overview.netMode.ipv6_only')}</SelectItem>
                  </SelectPopup>
                </Select>
              </div>
              <label className="flex flex-col gap-1 text-[11.5px]">
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.portRange')}</span>
                <Input
                  aria-label={t('host.add.portRange')}
                  value={portRange}
                  onChange={(e) => {
                    const next = e.target.value;
                    setPortRange(next);
                    if (!networkModeTouched) {
                      const trimmed = next.trim();
                      if (trimmed && networkMode === 'public_ip') {
                        setNetworkMode('nat');
                      } else if (!trimmed && networkMode === 'nat') {
                        setNetworkMode('public_ip');
                      }
                    }
                  }}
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
                <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                  {t('host.tags.manualOnlyHint')}
                </span>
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

            {/* Wave 26 Auto-Detected Tags Visibility & Mute/Restore Panel */}
            {(() => {
              const allAuto = getAllAutoTags(host?.autoTagsJson, locale);
              const mutedSet = new Set(mutedDimsDraft);
              const activeItems = allAuto.filter((item) => !mutedSet.has(item.dim));
              const mutedItems = allAuto.filter((item) => mutedSet.has(item.dim));
              const orphanMuted = mutedDimsDraft.filter(
                (dim) => !allAuto.some((item) => item.dim === dim),
              );
              return (
                <div
                  className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-3 text-[11.5px]"
                  data-testid="edit-host-autotags-section"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="inline-flex items-center gap-1.5 font-medium text-[var(--rh-text-primary)]">
                      <SparklesIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('host.tags.autoGroup')}</span>
                    </span>
                    {mutedDimsDraft.length > 0 && (
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        disabled={submitting}
                        aria-label={t('host.tags.restoreAllBtn')}
                        data-testid="edit-host-autotags-restore-all-btn"
                        onClick={() => setMutedDimsDraft([])}
                        className="h-6 gap-1 px-2 text-[11px]"
                      >
                        <RotateCcwIcon className="h-3 w-3" />
                        <span>{t('host.tags.restoreAllBtn')}</span>
                      </Button>
                    )}
                  </div>

                  {activeItems.length === 0 && mutedItems.length === 0 && orphanMuted.length === 0 ? (
                    <span className="text-[11px] text-[var(--rh-text-muted)]">
                      {t('host.tags.emptyAuto')}
                    </span>
                  ) : (
                    <>
                      {activeItems.length > 0 && (
                        <div className="flex flex-wrap items-center gap-1.5">
                          {activeItems.map((item) => {
                            const ts = formatEditTagTs(item.entry.updatedAt);
                            const tip = [
                              item.label,
                              item.entry.source ? `${t('host.tags.sourceLabel')}: ${item.entry.source}` : '',
                              ts ? `${t('host.tags.updatedLabel')}: ${ts}` : '',
                            ]
                              .filter(Boolean)
                              .join(' · ');
                            return (
                              <span
                                key={item.dim}
                                title={tip}
                                data-testid={`edit-host-autotag-${item.dim}`}
                                className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium ${editAutoTagClasses(item.entry.tone)}`}
                              >
                                <SparklesIcon className="h-2.5 w-2.5 shrink-0 opacity-80" aria-hidden="true" />
                                <span>{item.label}</span>
                                <button
                                  type="button"
                                  disabled={submitting}
                                  title={t('host.tags.muteBtn')}
                                  aria-label={`${t('host.tags.muteBtn')} ${item.label}`}
                                  data-testid={`edit-host-autotag-mute-${item.dim}`}
                                  onClick={() =>
                                    setMutedDimsDraft((prev) =>
                                      prev.includes(item.dim) ? prev : [...prev, item.dim],
                                    )
                                  }
                                  className="ml-0.5 inline-flex h-3.5 w-3.5 cursor-pointer items-center justify-center rounded-full opacity-70 hover:bg-black/10 hover:opacity-100"
                                >
                                  <XIcon className="h-2.5 w-2.5" />
                                </button>
                              </span>
                            );
                          })}
                        </div>
                      )}

                      {(mutedItems.length > 0 || orphanMuted.length > 0) && (
                        <div className="flex flex-wrap items-center gap-1.5 border-t border-dashed border-[var(--rh-border-subtle)] pt-1.5">
                          <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                            {t('host.tags.mutedGroup')}:
                          </span>
                          {mutedItems.map((item) => (
                            <span
                              key={item.dim}
                              data-testid={`edit-host-muted-tag-${item.dim}`}
                              className="inline-flex items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-0.5 text-[10.5px] text-[var(--rh-text-muted)]"
                            >
                              <span className="line-through">{item.label}</span>
                              <button
                                type="button"
                                disabled={submitting}
                                aria-label={`${t('host.tags.restoreBtn')} ${item.label}`}
                                data-testid={`edit-host-autotag-restore-${item.dim}`}
                                onClick={() =>
                                  setMutedDimsDraft((prev) => prev.filter((d) => d !== item.dim))
                                }
                                className="cursor-pointer font-medium text-[var(--rh-primary)] hover:underline"
                              >
                                {t('host.tags.restoreBtn')}
                              </button>
                            </span>
                          ))}
                          {orphanMuted.map((dim) => (
                            <span
                              key={dim}
                              data-testid={`edit-host-muted-tag-${dim}`}
                              className="inline-flex items-center gap-1 rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-0.5 text-[10.5px] text-[var(--rh-text-muted)]"
                            >
                              <span className="mono line-through">{stripCjkInMono(dim)}</span>
                              <button
                                type="button"
                                disabled={submitting}
                                aria-label={`${t('host.tags.restoreBtn')} ${dim}`}
                                data-testid={`edit-host-autotag-restore-${dim}`}
                                onClick={() =>
                                  setMutedDimsDraft((prev) => prev.filter((d) => d !== dim))
                                }
                                className="cursor-pointer font-medium text-[var(--rh-primary)] hover:underline"
                              >
                                {t('host.tags.restoreBtn')}
                              </button>
                            </span>
                          ))}
                        </div>
                      )}
                    </>
                  )}
                </div>
              );
            })()}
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
                disabled={submitting}
                aria-label={t('host.add.cancel')}
                data-testid="edit-host-cancel-btn"
                onClick={handleClose}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                size="sm"
                type="submit"
                variant="primary"
                disabled={submitting}
                aria-label={t('host.edit.save')}
                data-testid="edit-host-save-btn"
              >
                {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('host.edit.save')}
              </Button>
            </div>
          </DialogFooter>
        </form>
      </DialogPopup>
    </Dialog>
  );
}
