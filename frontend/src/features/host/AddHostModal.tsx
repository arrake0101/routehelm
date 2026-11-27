import { ShieldCheckIcon, SparklesIcon } from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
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
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
  Textarea,
} from '@/components/ui';
import {
  HostsApi,
  type AddHostResult,
  type CredentialMeta,
  type ParsedHostEmail,
} from '@/lib/bridge';
import { translate } from '@/lib/i18n';

export interface AddHostModalProps {
  open: boolean;
  locale: string;
  credentials: CredentialMeta[];
  onOpenChange: (open: boolean) => void;
  onHostAdded: (res: AddHostResult) => void;
}

export function AddHostModal({
  open,
  locale,
  credentials,
  onOpenChange,
  onHostAdded,
}: AddHostModalProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const [tab, setTab] = useState<'parse' | 'manual'>('parse');
  const [rawEmail, setRawEmail] = useState('');
  const [parsedPreview, setParsedPreview] = useState<ParsedHostEmail | null>(null);

  const [name, setName] = useState('');
  const [role, setRole] = useState('direct');
  const [host, setHost] = useState('');
  const [port, setPort] = useState('22');
  const [username, setUsername] = useState('root');
  const [credMode, setCredMode] = useState<'ssh_password' | 'ssh_private_key' | 'existing'>('ssh_password');
  const [secret, setSecret] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [existingRef, setExistingRef] = useState('');
  const [monthlyBwGb, setMonthlyBwGb] = useState('1000');
  const [provider, setProvider] = useState('');
  const [region, setRegion] = useState('');
  const [portRange, setPortRange] = useState('');
  const [notes, setNotes] = useState('');
  const [errorMsg, setErrorMsg] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const resetForm = () => {
    setRawEmail('');
    setParsedPreview(null);
    setName('');
    setRole('direct');
    setHost('');
    setPort('22');
    setUsername('root');
    setCredMode('ssh_password');
    setSecret('');
    setPassphrase('');
    setExistingRef('');
    setMonthlyBwGb('1000');
    setProvider('');
    setRegion('');
    setPortRange('');
    setNotes('');
    setErrorMsg('');
  };

  const handleExtractEmail = async () => {
    setErrorMsg('');
    const parsed = await HostsApi.parseMerchantEmail(rawEmail);
    setParsedPreview(parsed);
    if (!parsed.valid) {
      setErrorMsg(t('host.add.errMissingFields'));
      return;
    }
    setName(parsed.name || parsed.host);
    setHost(parsed.host);
    setPort(String(parsed.port || 22));
    setUsername(parsed.username || 'root');
    setRole(parsed.role || 'direct');
    if (parsed.privateKey) {
      setCredMode('ssh_private_key');
      setSecret(parsed.privateKey);
    } else {
      setCredMode('ssh_password');
      setSecret(parsed.password || '');
    }
    if (parsed.monthlyBwGb > 0) setMonthlyBwGb(String(parsed.monthlyBwGb));
    if (parsed.provider) setProvider(parsed.provider);
    if (parsed.region) setRegion(parsed.region);
    if (parsed.portRange) setPortRange(parsed.portRange);
    // Immediately scrub plaintext password & private key from email textarea in UI state
    setRawEmail((prev) => {
      let next = prev.replaceAll('\r\n', '\n');
      if (parsed.password) next = next.replaceAll(parsed.password, '[REDACTED-VAULT-STAGED]');
      if (parsed.privateKey) next = next.replaceAll(parsed.privateKey, '[REDACTED-VAULT-STAGED]');
      if (parsed.passphrase) next = next.replaceAll(parsed.passphrase, '[REDACTED-VAULT-STAGED]');
      return next;
    });
  };

  const handleSubmit = async () => {
    setErrorMsg('');
    let targetHost = host.trim();
    let targetPort = Number(port);
    let targetUser = username.trim();
    let targetName = name.trim();
    let targetSecret = secret;
    let targetAuthKind = credMode;
    let targetPassphrase = passphrase;
    let targetRole = role;
    let targetBw = Number(monthlyBwGb) || 0;
    let targetProvider = provider.trim();
    let targetRegion = region.trim();
    let targetPortRange = portRange.trim();
    let targetTags = parsedPreview?.tags;

    if (tab === 'parse' && !targetHost && rawEmail.trim()) {
      const parsed = await HostsApi.parseMerchantEmail(rawEmail);
      setParsedPreview(parsed);
      if (!parsed.valid) {
        setErrorMsg(t('host.add.errMissingFields'));
        return;
      }
      targetHost = parsed.host;
      targetPort = parsed.port || 22;
      targetUser = parsed.username;
      targetName = parsed.name || parsed.host;
      targetSecret = parsed.privateKey || parsed.password || '';
      targetAuthKind = parsed.privateKey
        ? 'ssh_private_key'
        : parsed.password
          ? 'ssh_password'
          : credMode;
      targetPassphrase = parsed.passphrase || passphrase;
      targetRole = parsed.role || 'direct';
      targetBw = parsed.monthlyBwGb || 1000;
      if (!targetProvider && parsed.provider) targetProvider = parsed.provider;
      if (!targetRegion && parsed.region) targetRegion = parsed.region;
      if (!targetPortRange && parsed.portRange) targetPortRange = parsed.portRange;
      if (parsed.tags?.length) targetTags = parsed.tags;
      setRawEmail('');
    } else if (targetAuthKind !== 'existing' && targetSecret.includes('-----BEGIN ')) {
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
    if (
      !targetUser ||
      (targetAuthKind !== 'existing' && !targetSecret.trim()) ||
      (targetAuthKind === 'existing' && !existingRef)
    ) {
      setErrorMsg(t('host.add.errMissingFields'));
      return;
    }

    setSubmitting(true);
    try {
      const res = await HostsApi.create({
        name: targetName || targetHost,
        host: targetHost,
        port: targetPort,
        username: targetUser,
        authKind: targetAuthKind === 'existing' ? undefined : targetAuthKind,
        secret: targetAuthKind === 'existing' ? undefined : targetSecret,
        passphrase: targetAuthKind === 'ssh_private_key' ? targetPassphrase : undefined,
        credRef: targetAuthKind === 'existing' ? existingRef : undefined,
        role: targetRole,
        tags: targetTags?.length ? targetTags : undefined,
        provider: targetProvider,
        region: targetRegion,
        monthlyBwGb: targetBw,
        portRange: targetPortRange,
        notes: notes.trim(),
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

  if (!open) return <></>;

  const sshCreds = credentials.filter(
    (c) => c.kind === 'ssh_password' || c.kind === 'ssh_private_key' || c.ref.startsWith('vault://ssh/'),
  );

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) resetForm();
        onOpenChange(next);
      }}
    >
      <DialogPopup closeLabel={t('host.add.cancel')} className="max-w-[664px]" data-testid="add-host-modal">
        <DialogHeader>
          <DialogTitle>{t('host.add.title')}</DialogTitle>
          <DialogDescription>{t('host.add.subtitle')}</DialogDescription>
        </DialogHeader>

        <Tabs value={tab} onValueChange={(v) => setTab(v as 'parse' | 'manual')}>
          <TabsList variant="underline">
            <TabsTab variant="underline" value="parse" data-testid="add-host-tab-parse">
              {t('host.add.tabParse')}
            </TabsTab>
            <TabsTab variant="underline" value="manual" data-testid="add-host-tab-manual">
              {t('host.add.tabManual')}
            </TabsTab>
          </TabsList>

          <div className="flex max-h-[60vh] flex-col gap-3 overflow-y-auto p-4">
            {errorMsg && (
              <Alert variant="danger" data-testid="add-host-error">
                {errorMsg}
              </Alert>
            )}

            <TabsPanel value="parse" className="flex flex-col gap-3">
              <Textarea
                rows={5}
                aria-label={t('host.add.mailHint')}
                placeholder={t('host.add.mailHint')}
                value={rawEmail}
                onChange={(e) => setRawEmail(e.target.value)}
                data-testid="add-host-email-textarea"
              />
              <div className="flex items-center justify-end">
                <Button
                  size="sm"
                  variant="default"
                  aria-label={t('host.add.parseBtn')}
                  data-testid="add-host-parse-btn"
                  onClick={() => void handleExtractEmail()}
                >
                  <SparklesIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                  <span>{t('host.add.parseBtn')}</span>
                </Button>
              </div>

              {parsedPreview && parsedPreview.valid && (
                <div
                  className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-3"
                  data-testid="add-host-preview-card"
                >
                  <div className="mb-2 flex items-center justify-between">
                    <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                      {t('host.add.previewTitle')}
                    </span>
                    <Badge variant="primary" className="mono">
                      vault://ssh/pending
                    </Badge>
                  </div>
                  <div className="rh-grid-2 text-[12px]">
                    <div>
                      <span className="text-[var(--rh-text-muted)]">{t('host.add.alias')}: </span>
                      <span className="font-medium">{name || parsedPreview.name}</span>
                    </div>
                    <div>
                      <span className="text-[var(--rh-text-muted)]">{t('host.add.address')}: </span>
                      <span className="mono font-medium">
                        {host || parsedPreview.host}:{port || parsedPreview.port}
                      </span>
                    </div>
                    <div>
                      <span className="text-[var(--rh-text-muted)]">{t('host.add.username')}: </span>
                      <span className="mono font-medium">{username || parsedPreview.username}</span>
                    </div>
                    <div>
                      <span className="text-[var(--rh-text-muted)]">{t('host.add.quotaGb')}: </span>
                      <span className="mono font-medium">{monthlyBwGb || parsedPreview.monthlyBwGb} GB</span>
                    </div>
                  </div>
                </div>
              )}
            </TabsPanel>

            <TabsPanel value="manual" className="flex flex-col gap-3">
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
                  <Select value={role} onValueChange={(v) => setRole(String(v))}>
                    <SelectTrigger aria-label={t('host.add.tagGroup')} data-testid="add-host-role-select">
                      <SelectValue />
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
                    value={host}
                    onChange={(e) => setHost(e.target.value)}
                    placeholder="203.0.113.42"
                    className="mono"
                    data-testid="add-host-ip-input"
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.port')}</span>
                  <Input
                    aria-label={t('host.add.port')}
                    value={port}
                    onChange={(e) => setPort(e.target.value)}
                    className="mono"
                    data-testid="add-host-port-input"
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.username')}</span>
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
                <span className="text-[var(--rh-text-secondary)]">{t('host.add.credBind')}</span>
                <Select
                  value={credMode}
                  onValueChange={(v) => setCredMode(v as 'ssh_password' | 'ssh_private_key' | 'existing')}
                >
                  <SelectTrigger aria-label={t('host.add.credBind')} data-testid="add-host-cred-mode">
                    <SelectValue />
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
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.credSecret')}</span>
                  <Input
                    type="password"
                    aria-label={t('host.add.credSecret')}
                    value={secret}
                    onChange={(e) => setSecret(e.target.value)}
                    data-testid="add-host-secret-input"
                  />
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
                      data-testid="add-host-secret-input"
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-[11.5px]">
                    <span className="text-[var(--rh-text-secondary)]">{t('host.add.credPassphrase')}</span>
                    <Input
                      type="password"
                      aria-label={t('host.add.credPassphrase')}
                      value={passphrase}
                      onChange={(e) => setPassphrase(e.target.value)}
                    />
                  </label>
                </div>
              )}

              {credMode === 'existing' && (
                <div className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.credExisting')}</span>
                  <Select value={existingRef} onValueChange={(v) => setExistingRef(String(v))}>
                    <SelectTrigger aria-label={t('host.add.credExisting')}>
                      <SelectValue />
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

              <div className="rh-grid-3">
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.quotaGb')}</span>
                  <Input
                    aria-label={t('host.add.quotaGb')}
                    value={monthlyBwGb}
                    onChange={(e) => setMonthlyBwGb(e.target.value)}
                    className="mono"
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px]">
                  <span className="text-[var(--rh-text-secondary)]">{t('host.add.provider')}</span>
                  <Input
                    aria-label={t('host.add.provider')}
                    value={provider}
                    onChange={(e) => setProvider(e.target.value)}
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
                  />
                </label>
              </div>
            </TabsPanel>
          </div>
        </Tabs>

        <DialogFooter className="justify-between">
          <Badge variant="success" className="gap-1">
            <ShieldCheckIcon className="h-3 w-3" />
            <span>{t('host.add.zeroWriteHint')}</span>
          </Badge>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              variant="outline"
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
              variant="primary"
              disabled={submitting}
              aria-label={t('host.add.submit')}
              data-testid="add-host-submit-btn"
              onClick={() => void handleSubmit()}
            >
              {t('host.add.submit')}
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
