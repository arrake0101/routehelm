import {
  CheckCircle2Icon,
  KeyRoundIcon,
  LockIcon,
  ShieldCheckIcon,
  XCircleIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  HitlCard,
  Input,
  SecretInput,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Textarea,
} from '@/components/ui';
import type { ResolveSecretInputPayload, SecretPromptState } from '@/lib/agent-types';
import type { CredentialMeta } from '@/lib/bridge';
import { formatHostAddress, formatUserHostPort } from '@/lib/host-format';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface InlineVaultInputCardProps {
  prompt: SecretPromptState;
  locale: string;
  credentials: CredentialMeta[];
  onResolve: (
    sessionId: string,
    requestId: string,
    payload: ResolveSecretInputPayload,
  ) => Promise<void>;
}

export function InlineVaultInputCard({
  prompt,
  locale,
  credentials,
  onResolve,
}: InlineVaultInputCardProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const { requestId, sessionId, kind, status, hostDraft, connectorDraft } = prompt;
  const isHostCreate = kind === 'host_create';
  const isHostRotate = kind === 'host_credential_update';
  const isConnectorSecret = kind === 'connector_secret';
  const isSshCard = isHostCreate || isHostRotate;
  const isPemDefault = kind === 'ssh_private_key';

  const [name, setName] = useState(() => hostDraft?.name || hostDraft?.hostName || hostDraft?.host || '');
  const [host, setHost] = useState(() => hostDraft?.host || '');
  const [port, setPort] = useState(() => String(hostDraft?.port && hostDraft.port > 0 ? hostDraft.port : 22));
  const [username, setUsername] = useState(() => hostDraft?.username || 'root');

  const [credMode, setCredMode] = useState<'ssh_password' | 'ssh_private_key' | 'existing' | 'secret'>(() => {
    if (isSshCard) return 'ssh_password';
    if (kind === 'ssh_private_key') return 'ssh_private_key';
    if (kind === 'ssh_password') return 'ssh_password';
    return 'secret';
  });
  const [secret, setSecret] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [existingRef, setExistingRef] = useState('');
  const [showSecret, setShowSecret] = useState(false);
  const [errorMsg, setErrorMsg] = useState(prompt.error || '');
  const [busy, setBusy] = useState(false);

  const secretInputRef = useRef<HTMLInputElement>(null);

  const wipeSecrets = () => {
    setSecret('');
    setPassphrase('');
    setShowSecret(false);
  };

  useEffect(() => {
    if (status !== 'awaiting_secret_input') {
      wipeSecrets();
      return;
    }
    const frame = window.requestAnimationFrame(() => {
      secretInputRef.current?.focus();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [status]);

  useEffect(() => {
    return () => {
      setSecret('');
      setPassphrase('');
      setShowSecret(false);
    };
  }, []);

  const filteredCreds = useMemo(() => {
    if (isSshCard || kind === 'ssh_password' || kind === 'ssh_private_key') {
      return credentials.filter(
        (c) => c.kind === 'ssh_password' || c.kind === 'ssh_private_key' || c.ref.startsWith('vault://ssh/'),
      );
    }
    if (isConnectorSecret || prompt.vaultPrefix === 'vault://connector/') {
      return credentials.filter(
        (c) => c.ref.startsWith('vault://connector/') || c.kind === 'connector_secret',
      );
    }
    if (prompt.vaultPrefix) {
      return credentials.filter((c) => c.ref.startsWith(prompt.vaultPrefix));
    }
    return credentials.filter((c) => !c.ref.startsWith('vault://ssh/'));
  }, [credentials, isSshCard, isConnectorSecret, kind, prompt.vaultPrefix]);

  if (status === 'completed') {
    const safeRef = stripCjkInMono(prompt.vaultRef || prompt.vaultPrefix || 'vault://');
    return (
      <div
        className="flex min-w-0 max-w-full flex-wrap items-center justify-between gap-1.5 overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-success-border)] bg-[var(--rh-success-soft)]/70 px-2.5 py-2 text-[11.5px]"
        data-testid={`inline-vault-completed-${requestId}`}
        data-secret-status="completed"
      >
        <div className="flex min-w-0 flex-1 items-center gap-1.5 text-[var(--rh-success)]">
          <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0" />
          <span className="min-w-0 truncate font-medium">
            {t('core.agent.secret.storedSummary')}
            {prompt.label ? ` · ${prompt.label}` : ''}
          </span>
        </div>
        <Badge
          variant="success"
          className="mono max-w-full whitespace-normal break-all text-[10px]"
          data-testid={`inline-vault-ref-${requestId}`}
        >
          {safeRef}
        </Badge>
      </div>
    );
  }

  if (status === 'cancelled' || status === 'expired') {
    return (
      <div
        className="flex min-w-0 max-w-full items-center justify-between gap-2 overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px] text-[var(--rh-text-muted)]"
        data-testid={`inline-vault-cancelled-${requestId}`}
        data-secret-status={status}
      >
        <span className="flex min-w-0 flex-1 items-center gap-1.5">
          <XCircleIcon className="h-3.5 w-3.5 shrink-0" />
          <span className="truncate">{t('core.agent.secret.cancelledSummary')}</span>
        </span>
        <Badge variant="neutral" className="shrink-0 text-[10px]">
          {t('core.agent.secret.badgeCancelled')}
        </Badge>
      </div>
    );
  }

  const cardTitle = isHostCreate
    ? t('core.agent.secret.titleHostCreate')
    : isHostRotate
      ? t('core.agent.secret.titleHostRotate')
      : isConnectorSecret
        ? t('core.agent.secret.titleConnectorSecret')
        : prompt.label || t('core.agent.secret.titleGeneric');

  const submitLabel = isHostCreate
    ? t('core.agent.secret.submitCreateHost')
    : isHostRotate
      ? t('core.agent.secret.submitRotateHost')
      : isConnectorSecret
        ? t('core.agent.secret.submitConnectorSecret')
        : t('core.agent.secret.submitGeneric');

  const credModeLabel =
    credMode === 'ssh_private_key'
      ? t('host.add.credPrivateKey')
      : credMode === 'existing'
        ? t('host.add.credExisting')
        : isSshCard
          ? t('host.add.credPassword')
          : t('core.agent.secret.enterNewSecret');

  const selectedExisting = filteredCreds.find((c) => c.ref === existingRef);
  const existingLabel = selectedExisting
    ? `${selectedExisting.label} (${selectedExisting.ref})`
    : existingRef || t('host.add.credExisting');

  const metaPills: Array<{ key: string; label: string; value: string; mono?: boolean }> = [];
  if (isHostCreate && hostDraft) {
    if (hostDraft.provider) metaPills.push({ key: 'provider', label: t('host.add.provider'), value: hostDraft.provider });
    if (hostDraft.region) metaPills.push({ key: 'region', label: t('host.add.region'), value: hostDraft.region });
    if (hostDraft.expireDate) {
      metaPills.push({
        key: 'expireDate',
        label: t('host.add.expireDate'),
        value: stripCjkInMono(hostDraft.expireDate),
        mono: true,
      });
    }
    if (hostDraft.monthlyBwGb && hostDraft.monthlyBwGb > 0) {
      metaPills.push({ key: 'bw', label: t('host.add.quotaGb'), value: `${hostDraft.monthlyBwGb} GB`, mono: true });
    }
  }

  const handleSubmit = async () => {
    setErrorMsg('');
    const cleanHost = formatHostAddress(host);
    if (isHostCreate) {
      const targetHost = cleanHost;
      const targetPort = Number(port);
      const targetUser = username.trim();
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
    }

    let effectiveMode = credMode;
    if (effectiveMode !== 'existing' && secret.includes('-----BEGIN ')) {
      effectiveMode = 'ssh_private_key';
    }

    if (effectiveMode === 'existing') {
      if (!existingRef.trim()) {
        setErrorMsg(t('core.agent.secret.errRequired'));
        return;
      }
    } else if (!secret.trim()) {
      setErrorMsg(t('core.agent.secret.errRequired'));
      return;
    }

    const payload: ResolveSecretInputPayload = {
      action: 'submit',
      credMode: effectiveMode,
      secret: effectiveMode === 'existing' ? undefined : secret,
      passphrase: effectiveMode === 'ssh_private_key' && passphrase ? passphrase : undefined,
      existingRef: effectiveMode === 'existing' ? existingRef.trim() : undefined,
      hostDraft: isHostCreate
        ? {
            ...(hostDraft ?? {}),
            name: name.trim() || cleanHost,
            host: cleanHost,
            port: Number(port) || 22,
            username: username.trim() || 'root',
          }
        : undefined,
    };

    setBusy(true);
    try {
      await onResolve(sessionId, requestId, payload);
      wipeSecrets();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleCancel = async () => {
    setErrorMsg('');
    setBusy(true);
    try {
      wipeSecrets();
      await onResolve(sessionId, requestId, { action: 'cancel' });
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const showPemBox = credMode === 'ssh_private_key' || (isPemDefault && credMode !== 'existing');
  const targetPrefix = stripCjkInMono(prompt.vaultPrefix || 'vault://secret/');

  return (
    <HitlCard
      tone="agent"
      className="min-w-0 w-full max-w-full overflow-hidden text-[12px]"
      data-testid={`inline-vault-card-${requestId}`}
      data-secret-kind={kind}
      data-secret-status={status}
    >
      {/* Zero-Trust Shield Guarantee Banner */}
      <div
        className="flex min-w-0 items-start gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-success-border)] bg-[var(--rh-success-soft)] px-2 py-1.5 text-[11px] leading-snug text-[var(--rh-success)]"
        data-testid={`inline-vault-shield-${requestId}`}
      >
        <ShieldCheckIcon className="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span className="min-w-0 flex-1 break-words font-medium [overflow-wrap:anywhere]">
          {t('core.agent.secret.shieldHeader')}
        </span>
      </div>

      {/* Card Header: full-width title above wrapping vault/status meta badges */}
      <div className="flex min-w-0 max-w-full flex-col gap-1.5">
        <div className="flex min-w-0 items-start gap-1.5">
          <KeyRoundIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
          <span className="min-w-0 flex-1 break-words font-semibold leading-snug text-[var(--rh-text-primary)] [overflow-wrap:anywhere]">
            {cardTitle}
          </span>
        </div>
        <div className="flex min-w-0 max-w-full flex-wrap items-center gap-1">
          <Badge variant="primary" className="mono max-w-full whitespace-normal break-all text-[10px]">
            {targetPrefix}
          </Badge>
          <Badge variant="warning" className="text-[10px]">
            {t('core.agent.secret.badgePending')}
          </Badge>
        </div>
      </div>

      {/* Description for generic secrets */}
      {!isSshCard && !isConnectorSecret && prompt.description && (
        <p className="m-0 break-words text-[11.5px] leading-relaxed text-[var(--rh-text-secondary)] [overflow-wrap:anywhere]">
          {prompt.description}
        </p>
      )}

      {/* Connector Secret: connector name, baseUrl, locked allowedHosts pills, authDescription */}
      {isConnectorSecret && (
        <div
          className="flex min-w-0 max-w-full flex-col gap-1.5 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-2 text-[11.5px]"
          data-testid={`inline-vault-connector-summary-${requestId}`}
        >
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-1.5">
            <span className="min-w-0 flex-1 break-words font-semibold text-[var(--rh-text-primary)] [overflow-wrap:anywhere]">
              {connectorDraft?.name || prompt.label}
            </span>
            {connectorDraft?.authType && (
              <Badge variant="neutral" className="shrink-0 text-[10px]">
                {(() => {
                  const k = `core.connectors.authType.${connectorDraft.authType}`;
                  const v = t(k);
                  return v === k ? connectorDraft.authType : v;
                })()}
              </Badge>
            )}
          </div>
          {connectorDraft?.baseUrl && (
            <div className="mono break-all rounded bg-[var(--rh-bg-surface)] px-2 py-1 text-[11px] text-[var(--rh-text-secondary)]">
              {stripCjkInMono(connectorDraft.baseUrl)}
            </div>
          )}
          {connectorDraft?.allowedHosts && connectorDraft.allowedHosts.length > 0 && (
            <div className="flex min-w-0 flex-wrap items-center gap-1 pt-0.5">
              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('core.agent.secret.allowedHostsLabel')}:
              </span>
              {connectorDraft.allowedHosts.map((h) => (
                <Badge key={h} variant="primary" className="mono max-w-full whitespace-normal break-all text-[10px]">
                  {stripCjkInMono(h)}
                </Badge>
              ))}
            </div>
          )}
          {(connectorDraft?.authDescription || prompt.description) && (
            <div className="min-w-0 break-words text-[11px] leading-snug text-[var(--rh-text-secondary)] [overflow-wrap:anywhere]">
              <span className="text-[var(--rh-text-muted)]">
                {t('core.agent.secret.authMethodLabel')}:{' '}
              </span>
              <span>{connectorDraft?.authDescription || prompt.description}</span>
            </div>
          )}
        </div>
      )}

      {/* Host Create: compact editable/confirmable host summary */}
      {isHostCreate && (
        <div className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-2">
          <div className="grid grid-cols-2 gap-1.5">
            <label className="flex min-w-0 flex-col gap-0.5 text-[10.5px]">
              <span className="text-[var(--rh-text-muted)]">{t('host.add.alias')}</span>
              <Input
                disabled={busy}
                aria-label={t('host.add.alias')}
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="h-7 text-[11.5px]"
                data-testid={`inline-vault-name-${requestId}`}
              />
            </label>
            <label className="flex min-w-0 flex-col gap-0.5 text-[10.5px]">
              <span className="text-[var(--rh-text-muted)]">{t('host.add.username')}</span>
              <Input
                disabled={busy}
                aria-label={t('host.add.username')}
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                className="mono h-7 text-[11.5px]"
                data-testid={`inline-vault-user-${requestId}`}
              />
            </label>
          </div>
          <div className="grid grid-cols-3 gap-1.5">
            <label className="col-span-2 flex min-w-0 flex-col gap-0.5 text-[10.5px]">
              <span className="text-[var(--rh-text-muted)]">{t('host.add.address')}</span>
              <Input
                disabled={busy}
                aria-label={t('host.add.address')}
                value={host}
                onChange={(e) => setHost(e.target.value)}
                className="mono h-7 text-[11.5px]"
                data-testid={`inline-vault-host-${requestId}`}
              />
            </label>
            <label className="flex min-w-0 flex-col gap-0.5 text-[10.5px]">
              <span className="text-[var(--rh-text-muted)]">{t('host.add.port')}</span>
              <Input
                disabled={busy}
                aria-label={t('host.add.port')}
                value={port}
                onChange={(e) => setPort(e.target.value)}
                className="mono h-7 text-[11.5px]"
                data-testid={`inline-vault-port-${requestId}`}
              />
            </label>
          </div>
          {metaPills.length > 0 && (
            <div className="flex flex-wrap items-center gap-1 pt-0.5">
              {metaPills.map((pill) => (
                <Badge key={pill.key} variant="neutral" className="gap-1 text-[10px]">
                  <span>{pill.label}:</span>
                  <span className={pill.mono ? 'mono' : ''}>{pill.value}</span>
                </Badge>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Host Credential Update: target host summary */}
      {isHostRotate && hostDraft && (
        <div
          className="flex flex-wrap items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75 px-2.5 py-1.5 text-[11.5px]"
          data-testid={`inline-vault-rotate-target-${requestId}`}
        >
          <span className="truncate font-medium text-[var(--rh-text-primary)]">
            {hostDraft.hostName || hostDraft.name || hostDraft.hostId}
          </span>
          {hostDraft.host && (
            <span className="mono shrink-0 text-[11px] text-[var(--rh-text-muted)]">
              {stripCjkInMono(
                formatUserHostPort(hostDraft.username || 'root', hostDraft.host, hostDraft.port || 22),
              )}
            </span>
          )}
        </div>
      )}

      {/* Credential Mode Selector */}
      {(isSshCard || (prompt.allowExisting && filteredCreds.length > 0)) && (
        <div className="flex flex-col gap-1 text-[11px]">
          <span className="text-[var(--rh-text-secondary)]">{t('host.add.credBind')}</span>
          <Select
            value={credMode}
            disabled={busy}
            onValueChange={(v) => {
              if (!v) return;
              wipeSecrets();
              setCredMode(v as 'ssh_password' | 'ssh_private_key' | 'existing' | 'secret');
              setErrorMsg('');
            }}
          >
            <SelectTrigger
              disabled={busy}
              aria-label={t('host.add.credBind')}
              data-testid={`inline-vault-mode-${requestId}`}
              className="h-7 text-[11.5px]"
            >
              <SelectValue>{credModeLabel}</SelectValue>
            </SelectTrigger>
            <SelectPopup>
              {isSshCard ? (
                <>
                  <SelectItem value="ssh_password">{t('host.add.credPassword')}</SelectItem>
                  <SelectItem value="ssh_private_key">{t('host.add.credPrivateKey')}</SelectItem>
                  {prompt.allowExisting && (
                    <SelectItem value="existing">{t('host.add.credExisting')}</SelectItem>
                  )}
                </>
              ) : (
                <>
                  <SelectItem
                    value={
                      isPemDefault
                        ? 'ssh_private_key'
                        : kind === 'ssh_password'
                          ? 'ssh_password'
                          : 'secret'
                    }
                  >
                    {t('core.agent.secret.enterNewSecret')}
                  </SelectItem>
                  <SelectItem value="existing">{t('core.agent.secret.useExistingToggle')}</SelectItem>
                </>
              )}
            </SelectPopup>
          </Select>
        </div>
      )}

      {/* Secret Input Area */}
      {credMode === 'existing' ? (
        <div className="flex flex-col gap-1 text-[11px]">
          <span className="text-[var(--rh-text-secondary)]">{t('host.add.credExisting')}</span>
          {filteredCreds.length === 0 ? (
            <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11px] text-[var(--rh-text-muted)]">
              {t('host.add.noExistingCreds')}
            </div>
          ) : (
            <Select value={existingRef} disabled={busy} onValueChange={(v) => v && setExistingRef(v)}>
              <SelectTrigger
                disabled={busy}
                aria-label={t('host.add.credExisting')}
                data-testid={`inline-vault-existing-${requestId}`}
                className="h-7 text-[11.5px]"
              >
                <SelectValue>{existingLabel}</SelectValue>
              </SelectTrigger>
              <SelectPopup>
                {filteredCreds.map((c) => (
                  <SelectItem key={c.ref} value={c.ref}>
                    {c.label} ({c.ref})
                  </SelectItem>
                ))}
              </SelectPopup>
            </Select>
          )}
        </div>
      ) : showPemBox ? (
        <div className="flex flex-col gap-1.5">
          <label className="flex flex-col gap-0.5 text-[11px]">
            <span className="text-[var(--rh-text-secondary)]">{t('host.add.credSecret')}</span>
            <Textarea
              rows={3}
              disabled={busy}
              aria-label={t('host.add.credSecret')}
              value={secret}
              onChange={(e) => setSecret(e.target.value)}
              placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
              className="mono text-[11px]"
              data-testid={`inline-vault-secret-${requestId}`}
            />
          </label>
          <label className="flex flex-col gap-0.5 text-[11px]">
            <span className="text-[var(--rh-text-secondary)]">{t('host.add.credPassphrase')}</span>
            <SecretInput
              disabled={busy}
              aria-label={t('host.add.credPassphrase')}
              showLabel={t('core.agent.secret.showSecret')}
              hideLabel={t('core.agent.secret.hideSecret')}
              value={passphrase}
              onChange={(e) => setPassphrase(e.target.value)}
              className="h-7 text-[11.5px]"
              data-testid={`inline-vault-passphrase-${requestId}`}
            />
          </label>
        </div>
      ) : (
        <label className="flex flex-col gap-0.5 text-[11px]">
          <span className="text-[var(--rh-text-secondary)]">
            {isSshCard
              ? t('host.add.credSecret')
              : isConnectorSecret
                ? t('core.agent.secret.connectorKeyLabel')
                : t('core.agent.secret.secretLabel')}
          </span>
          <SecretInput
            ref={secretInputRef}
            revealed={showSecret}
            onRevealedChange={setShowSecret}
            disabled={busy}
            showLabel={t('core.agent.secret.showSecret')}
            hideLabel={t('core.agent.secret.hideSecret')}
            toggleTestId={`inline-vault-toggle-vis-${requestId}`}
            aria-label={
              isSshCard
                ? t('host.add.credSecret')
                : isConnectorSecret
                  ? t('core.agent.secret.connectorKeyLabel')
                  : t('core.agent.secret.secretLabel')
            }
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault();
                void handleSubmit();
              }
            }}
            className="h-7 text-[11.5px]"
            data-testid={`inline-vault-secret-${requestId}`}
          />
        </label>
      )}

      {errorMsg && (
        <Alert
          variant="danger"
          className="px-2 py-1 text-[11px]"
          data-testid={`inline-vault-error-${requestId}`}
        >
          {errorMsg}
        </Alert>
      )}

      {/* Action Buttons */}
      <div className="flex flex-wrap items-center justify-end gap-1.5 pt-0.5">
        <Button
          size="xs"
          variant="outline"
          disabled={busy}
          aria-label={`${t('core.agent.secret.cancelBtn')} ${requestId}`}
          data-testid={`inline-vault-cancel-${requestId}`}
          onClick={() => void handleCancel()}
        >
          <XIcon className="h-3 w-3" />
          <span>{t('core.agent.secret.cancelBtn')}</span>
        </Button>
        <Button
          size="xs"
          variant="primary"
          disabled={busy}
          aria-label={submitLabel}
          data-testid={`inline-vault-submit-${requestId}`}
          onClick={() => void handleSubmit()}
        >
          <LockIcon className="h-3 w-3" />
          <span>{submitLabel}</span>
        </Button>
      </div>
    </HitlCard>
  );
}
