import {
  ActivityIcon,
  CheckCircle2Icon,
  CloudIcon,
  KeyRoundIcon,
  Loader2,
  RefreshCwIcon,
  SaveIcon,
  SendIcon,
  ServerIcon,
  ShieldCheckIcon,
  WifiIcon,
  XCircleIcon,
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
  CardDescription,
  CardHeader,
  CardTitle,
  Checkbox,
  ConfirmDialog,
  Input,
  SecretInput,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { HostsApi, ProbeApi, type HostRecord } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import {
  DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  DEFAULT_PROBE_FALLBACK_PORT,
  DEFAULT_PROBE_WORKER_NAME,
  PROBE_HUB_MODES,
  defaultProbeHubSettings,
  type DeployProbeToHostsResult,
  type ProbeActiveBackend,
  type ProbeConnectionState,
  type ProbeHubMode,
  type ProbeHubSettings,
  type ProbeHubStatus,
} from '@/lib/probe-types';
import type { Settings } from '@/lib/settings-schema';

const HOST_NONE = '__none__';

export interface ProbeHubTabProps {
  settings: Settings;
  locale: string;
  hosts?: HostRecord[];
  hubStatus?: ProbeHubStatus | null;
  onHubMutated?: () => void | Promise<void>;
}

function localizeHubMode(locale: string, mode: ProbeHubMode): string {
  switch (mode) {
    case 'auto':
      return translate(locale, 'probe.hub.mode.auto');
    case 'cloudflare':
      return translate(locale, 'probe.hub.mode.cloudflare');
    case 'host':
      return translate(locale, 'probe.hub.mode.host');
    case 'disabled':
      return translate(locale, 'probe.hub.mode.disabled');
  }
}

function localizeConnectionState(locale: string, state: ProbeConnectionState): string {
  switch (state) {
    case 'connected':
      return translate(locale, 'probe.hub.conn.connected');
    case 'connecting':
      return translate(locale, 'probe.hub.conn.connecting');
    case 'fallback_http':
      return translate(locale, 'probe.hub.conn.fallbackHttp');
    case 'disabled':
      return translate(locale, 'probe.hub.conn.disabled');
    default:
      return translate(locale, 'probe.hub.conn.disconnected');
  }
}

function connectionBadgeVariant(
  state: ProbeConnectionState,
): 'success' | 'primary' | 'warning' | 'danger' | 'neutral' {
  switch (state) {
    case 'connected':
      return 'success';
    case 'connecting':
      return 'primary';
    case 'fallback_http':
      return 'warning';
    case 'disabled':
      return 'neutral';
    default:
      return 'danger';
  }
}

function localizeBackend(locale: string, backend: ProbeActiveBackend): string {
  switch (backend) {
    case 'cloudflare':
      return translate(locale, 'probe.hub.backend.cloudflare');
    case 'host':
      return translate(locale, 'probe.hub.backend.host');
    default:
      return translate(locale, 'probe.hub.backend.none');
  }
}

function formatPushTime(iso?: string): string {
  if (!iso) return '--';
  return iso.replace('T', ' ').slice(0, 19);
}

export function ProbeHubTab({
  settings,
  locale,
  hosts: hostsProp,
  hubStatus: hubStatusProp,
  onHubMutated,
}: ProbeHubTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);

  const [localHosts, setLocalHosts] = useState<HostRecord[]>(hostsProp ?? []);
  const hosts = hostsProp ?? localHosts;

  const [status, setStatus] = useState<ProbeHubStatus | null>(hubStatusProp ?? null);
  const [cfg, setCfg] = useState<ProbeHubSettings>(() => ({
    ...defaultProbeHubSettings(),
    ...(settings.probeHub ?? {}),
  }));
  const [cfApiToken, setCfApiToken] = useState('');

  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  const [selectedHostIds, setSelectedHostIds] = useState<string[]>([]);
  const [batchResult, setBatchResult] = useState<DeployProbeToHostsResult | null>(null);

  const [hostDeployConfirmOpen, setHostDeployConfirmOpen] = useState(false);
  const [hostDeployError, setHostDeployError] = useState('');

  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);
  const [rotateError, setRotateError] = useState('');

  // Wipe transient secret API token on unmount
  useEffect(() => {
    return () => {
      setCfApiToken('');
    };
  }, []);

  // Sync external settings.probeHub into draft
  useEffect(() => {
    if (settings.probeHub) {
      setCfg({
        ...defaultProbeHubSettings(),
        ...settings.probeHub,
      });
    }
  }, [settings.probeHub]);

  // Sync parent-provided hubStatus when available
  useEffect(() => {
    if (hubStatusProp) {
      setStatus(hubStatusProp);
    }
  }, [hubStatusProp]);

  // Load status and hosts if not supplied by parent
  useEffect(() => {
    let cancelled = false;
    if (!hubStatusProp) {
      void ProbeApi.getHubStatus()
        .then((st) => {
          if (!cancelled) setStatus(st);
        })
        .catch((err) => {
          if (!cancelled) setErrorMsg(err instanceof Error ? err.message : String(err));
        });
    }
    if (!hostsProp) {
      void HostsApi.list()
        .then((list) => {
          if (!cancelled) setLocalHosts(list);
        })
        .catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  }, [hubStatusProp, hostsProp]);

  const refreshStatus = async () => {
    try {
      const fresh = await ProbeApi.getHubStatus();
      setStatus(fresh);
    } catch {
      // ignore background status refresh error
    }
  };

  const handleSaveConfig = async () => {
    setBusyAction('save');
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const saved = await ProbeApi.saveHubConfig({
        ...cfg,
        cfWorkerName: (cfg.cfWorkerName || DEFAULT_PROBE_WORKER_NAME).trim(),
        fallbackPort: cfg.fallbackPort || DEFAULT_PROBE_FALLBACK_PORT,
        monthlyQuotaWarnPct: cfg.monthlyQuotaWarnPct || DEFAULT_MONTHLY_QUOTA_WARN_PCT,
      });
      setCfg({ ...defaultProbeHubSettings(), ...saved });
      await refreshStatus();
      await onHubMutated?.();
      setNoticeMsg(t('probe.hub.savedNotice'));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleDeployCloudflare = async () => {
    setErrorMsg('');
    setNoticeMsg('');
    const acct = (cfg.cfAccountId || '').trim();
    const token = cfApiToken.trim();
    if (!acct || (!token && !cfg.cfTokenSecretRef)) {
      setErrorMsg(t('probe.hub.errCfFieldsRequired'));
      return;
    }
    setBusyAction('deploy_cf');
    try {
      const res = await ProbeApi.deployCloudflareHub({
        accountId: acct,
        ...(token ? { apiToken: token } : {}),
        ...(cfg.cfTokenSecretRef ? { tokenSecretRef: cfg.cfTokenSecretRef } : {}),
        workerName: (cfg.cfWorkerName || DEFAULT_PROBE_WORKER_NAME).trim(),
        ...(cfg.cfCustomDomain?.trim() ? { customDomain: cfg.cfCustomDomain.trim() } : {}),
      });
      setCfApiToken(''); // immediately wipe transient plaintext token
      setCfg((prev) => ({
        ...prev,
        cfWorkerUrl: res.workerUrl || prev.cfWorkerUrl,
        cfTokenSecretRef: res.tokenSecretRef || prev.cfTokenSecretRef,
        writeSecretRef: res.writeSecretRef || prev.writeSecretRef,
        readSecretRef: res.readSecretRef || prev.readSecretRef,
      }));
      if (res.status) {
        setStatus(res.status);
      } else {
        await refreshStatus();
      }
      await onHubMutated?.();
      setNoticeMsg(res.message);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleOpenHostDeployConfirm = () => {
    setErrorMsg('');
    setNoticeMsg('');
    setHostDeployError('');
    if (!cfg.fallbackHostId) {
      setErrorMsg(t('probe.hub.errHostRequired'));
      return;
    }
    setHostDeployConfirmOpen(true);
  };

  const confirmDeployHostHub = async () => {
    if (!cfg.fallbackHostId) return;
    setHostDeployError('');
    setBusyAction('deploy_host');
    try {
      const res = await ProbeApi.deployHostHub({
        hostId: cfg.fallbackHostId,
        publicBaseUrl: cfg.fallbackPublicBaseUrl?.trim() || undefined,
        port: cfg.fallbackPort || DEFAULT_PROBE_FALLBACK_PORT,
        confirmCaddyInit: true,
      });
      setCfg((prev) => ({
        ...prev,
        fallbackPublicBaseUrl: res.endpoint || prev.fallbackPublicBaseUrl,
        writeSecretRef: res.writeSecretRef || prev.writeSecretRef,
        readSecretRef: res.readSecretRef || prev.readSecretRef,
      }));
      if (res.status) {
        setStatus(res.status);
      } else {
        await refreshStatus();
      }
      await onHubMutated?.();
      setNoticeMsg(res.message);
      setHostDeployConfirmOpen(false);
    } catch (err) {
      setHostDeployError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleTestConnection = async () => {
    setBusyAction('test');
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.testHubConnection();
      if (res.ok) {
        setNoticeMsg(`${res.message} (${res.latencyMs} ms)`);
      } else {
        setErrorMsg(res.error || res.message);
      }
      await refreshStatus();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleReconnect = async () => {
    setBusyAction('reconnect');
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const next = await ProbeApi.reconnectHub();
      setStatus(next);
      setNoticeMsg(localizeConnectionState(locale, next.connectionState));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const confirmRotateTokens = async () => {
    setRotateError('');
    setBusyAction('rotate');
    try {
      const res = await ProbeApi.rotateHubTokens(true);
      setCfg((prev) => ({
        ...prev,
        writeSecretRef: res.writeSecretRef || prev.writeSecretRef,
        readSecretRef: res.readSecretRef || prev.readSecretRef,
      }));
      if (res.status) {
        setStatus(res.status);
      } else {
        await refreshStatus();
      }
      await onHubMutated?.();
      setNoticeMsg(res.message);
      setRotateConfirmOpen(false);
    } catch (err) {
      setRotateError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const toggleBatchHost = (hostId: string, checked: boolean) => {
    setSelectedHostIds((prev) =>
      checked ? (prev.includes(hostId) ? prev : [...prev, hostId]) : prev.filter((id) => id !== hostId),
    );
  };

  const handleBatchDeploy = async () => {
    if (selectedHostIds.length === 0) return;
    setBusyAction('batch');
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const res = await ProbeApi.deployProbeToHosts({ hostIds: selectedHostIds });
      setBatchResult(res);
      setNoticeMsg(res.message);
      await refreshStatus();
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const selectedFallbackHost = hosts.find((h) => h.id === cfg.fallbackHostId);
  const connState: ProbeConnectionState = status?.connectionState ?? 'disconnected';
  const activeBackend: ProbeActiveBackend = status?.activeBackend ?? 'none';

  return (
    <div className="flex flex-col gap-4 p-4" data-testid="probe-hub-tab">
      {/* Header */}
      <div className="flex flex-col gap-1">
        <div className="flex items-center gap-2 text-[14px] font-semibold text-[var(--rh-text-primary)]">
          <ActivityIcon className="h-4 w-4 text-[var(--rh-primary)]" />
          <span>{t('probe.hub.title')}</span>
        </div>
        <p className="m-0 text-[12px] text-[var(--rh-text-muted)]">{t('probe.hub.subtitle')}</p>
      </div>

      {errorMsg && (
        <Alert variant="danger" data-testid="probe-hub-error">
          <AlertDescription>{errorMsg}</AlertDescription>
        </Alert>
      )}
      {noticeMsg && (
        <Alert variant="success" data-testid="probe-hub-notice">
          <AlertDescription>{noticeMsg}</AlertDescription>
        </Alert>
      )}

      {/* 1. Live Passive WebSocket Receiver Status Card */}
      <Card data-testid="probe-hub-status-card">
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-2">
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle className="flex items-center gap-1.5 text-[13px]">
              <WifiIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>{t('probe.hub.statusTitle')}</span>
            </CardTitle>
            <Badge
              variant={connectionBadgeVariant(connState)}
              data-testid="probe-hub-connection-badge"
            >
              {localizeConnectionState(locale, connState)}
            </Badge>
            <Badge variant="neutral" data-testid="probe-hub-backend-badge">
              {localizeBackend(locale, activeBackend)}
            </Badge>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={Boolean(busyAction)}
              data-testid="probe-hub-test-btn"
              onClick={() => void handleTestConnection()}
            >
              {busyAction === 'test' ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <ShieldCheckIcon className="h-3 w-3" />
              )}
              {t('probe.hub.testBtn')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={Boolean(busyAction)}
              data-testid="probe-hub-reconnect-btn"
              onClick={() => void handleReconnect()}
            >
              {busyAction === 'reconnect' ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <RefreshCwIcon className="h-3 w-3" />
              )}
              {t('probe.hub.reconnectBtn')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="danger"
              disabled={Boolean(busyAction)}
              data-testid="probe-hub-rotate-btn"
              onClick={() => {
                setRotateError('');
                setRotateConfirmOpen(true);
              }}
            >
              <KeyRoundIcon className="h-3 w-3" />
              {t('probe.hub.rotateTokensBtn')}
            </Button>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-2.5">
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-3 py-2">
              <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('probe.hub.onlineHostsLabel')}
              </div>
              <div
                className="mono mt-0.5 text-[13px] font-semibold text-[var(--rh-text-primary)]"
                data-testid="probe-hub-online-count"
              >
                {status ? `${status.onlineHosts} / ${status.totalHosts}` : '0 / 0'}
              </div>
            </div>

            <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-3 py-2">
              <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('probe.hub.lastPushLabel')}
              </div>
              <div
                className="mono mt-0.5 truncate text-[12px] font-medium text-[var(--rh-text-primary)]"
                data-testid="probe-hub-last-push"
              >
                {stripCjkInMono(formatPushTime(status?.lastPushAt))}
              </div>
            </div>

            <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-3 py-2">
              <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('probe.hub.endpointLabel')}
              </div>
              <div
                className="mono mt-0.5 truncate text-[11.5px] font-medium text-[var(--rh-text-secondary)]"
                data-testid="probe-hub-endpoint"
              >
                {stripCjkInMono(status?.activeEndpoint || '--')}
              </div>
            </div>
          </div>

          {status?.lastError && (
            <Alert variant="warning" className="py-1.5 text-[11px]">
              <AlertDescription>{status.lastError}</AlertDescription>
            </Alert>
          )}

          {(cfg.writeSecretRef || cfg.readSecretRef || cfg.cfTokenSecretRef) && (
            <div className="flex flex-wrap items-center gap-1.5 text-[10.5px] text-[var(--rh-text-muted)]">
              <span>{t('probe.hub.vaultRefsLabel')}:</span>
              {cfg.writeSecretRef && (
                <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                  {stripCjkInMono(cfg.writeSecretRef)}
                </Badge>
              )}
              {cfg.readSecretRef && (
                <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                  {stripCjkInMono(cfg.readSecretRef)}
                </Badge>
              )}
              {cfg.cfTokenSecretRef && (
                <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                  {stripCjkInMono(cfg.cfTokenSecretRef)}
                </Badge>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      {/* 2. Mode & Subscription Auto-Link Policy Card */}
      <Card data-testid="probe-hub-mode-card">
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-2">
          <CardTitle className="text-[13px]">{t('probe.hub.modeTitle')}</CardTitle>
          <Button
            type="button"
            size="xs"
            variant="primary"
            disabled={Boolean(busyAction)}
            data-testid="probe-hub-save-btn"
            onClick={() => void handleSaveConfig()}
          >
            {busyAction === 'save' ? (
              <Loader2 className="h-3 w-3 animate-spin" />
            ) : (
              <SaveIcon className="h-3 w-3" />
            )}
            {t('probe.hub.saveConfigBtn')}
          </Button>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('probe.hub.modeLabel')}</span>
              <Select
                value={cfg.mode}
                onValueChange={(v) => v && setCfg((p) => ({ ...p, mode: v as ProbeHubMode }))}
              >
                <SelectTrigger
                  aria-label={t('probe.hub.modeLabel')}
                  data-testid="probe-hub-mode-select"
                >
                  <SelectValue>{localizeHubMode(locale, cfg.mode)}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {PROBE_HUB_MODES.map((m) => (
                    <SelectItem key={m} value={m}>
                      {localizeHubMode(locale, m)}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </label>

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('probe.hub.quotaWarnLabel')}</span>
              <Input
                type="number"
                min={50}
                max={100}
                aria-label={t('probe.hub.quotaWarnLabel')}
                data-testid="probe-hub-quota-warn-input"
                className="mono"
                value={cfg.monthlyQuotaWarnPct ?? DEFAULT_MONTHLY_QUOTA_WARN_PCT}
                onChange={(e) =>
                  setCfg((p) => ({
                    ...p,
                    monthlyQuotaWarnPct: Number(e.target.value) || DEFAULT_MONTHLY_QUOTA_WARN_PCT,
                  }))
                }
              />
            </label>
          </div>

          <div className="flex items-center justify-between gap-3 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-3 py-2">
            <div className="flex flex-col">
              <span className="text-[12px] font-medium text-[var(--rh-text-primary)]">
                {t('probe.hub.autoLinkLabel')}
              </span>
              <span className="text-[11px] text-[var(--rh-text-muted)]">
                {t('probe.hub.autoLinkHint')}
              </span>
            </div>
            <Switch
              checked={cfg.autoLinkSubscriptions !== false}
              aria-label={t('probe.hub.autoLinkLabel')}
              data-testid="probe-hub-autolink-switch"
              onCheckedChange={(checked) =>
                setCfg((p) => ({ ...p, autoLinkSubscriptions: checked }))
              }
            />
          </div>
        </CardContent>
      </Card>

      {/* 3. Primary & Fallback Backend Cards */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {/* Primary: Cloudflare Worker + Durable Object */}
        <Card data-testid="probe-hub-cf-card">
          <CardHeader className="pb-2">
            <CardTitle className="flex items-center gap-1.5 text-[13px]">
              <CloudIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>{t('probe.hub.cfTitle')}</span>
            </CardTitle>
            <CardDescription className="text-[11.5px]">{t('probe.hub.cfDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-2.5">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('probe.hub.cfAccountIdLabel')}</span>
              <Input
                aria-label={t('probe.hub.cfAccountIdLabel')}
                data-testid="probe-hub-cf-account-input"
                className="mono"
                placeholder="32-hex Cloudflare Account ID"
                value={cfg.cfAccountId ?? ''}
                onChange={(e) => setCfg((p) => ({ ...p, cfAccountId: e.target.value }))}
              />
            </label>

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('probe.hub.cfTokenLabel')}</span>
              <SecretInput
                aria-label={t('probe.hub.cfTokenLabel')}
                data-testid="probe-hub-cf-token-input"
                toggleTestId="probe-hub-cf-token-toggle"
                placeholder={
                  cfg.cfTokenSecretRef
                    ? t('probe.hub.cfTokenKeepPlaceholder')
                    : 'cf-api-token-...'
                }
                value={cfApiToken}
                onChange={(e) => setCfApiToken(e.target.value)}
              />
            </label>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('probe.hub.cfWorkerNameLabel')}</span>
                <Input
                  aria-label={t('probe.hub.cfWorkerNameLabel')}
                  data-testid="probe-hub-cf-worker-input"
                  className="mono"
                  placeholder={DEFAULT_PROBE_WORKER_NAME}
                  value={cfg.cfWorkerName ?? DEFAULT_PROBE_WORKER_NAME}
                  onChange={(e) => setCfg((p) => ({ ...p, cfWorkerName: e.target.value }))}
                />
              </label>

              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('probe.hub.cfCustomDomainLabel')}</span>
                <Input
                  aria-label={t('probe.hub.cfCustomDomainLabel')}
                  data-testid="probe-hub-cf-domain-input"
                  className="mono"
                  placeholder="https://probe.example.com"
                  value={cfg.cfCustomDomain ?? ''}
                  onChange={(e) => setCfg((p) => ({ ...p, cfCustomDomain: e.target.value }))}
                />
              </label>
            </div>

            <div className="pt-1">
              <Button
                type="button"
                size="sm"
                variant="primary"
                disabled={Boolean(busyAction)}
                data-testid="probe-hub-cf-deploy-btn"
                onClick={() => void handleDeployCloudflare()}
              >
                {busyAction === 'deploy_cf' ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <CloudIcon className="h-3.5 w-3.5" />
                )}
                {t('probe.hub.cfDeployBtn')}
              </Button>
            </div>
          </CardContent>
        </Card>

        {/* Fallback: Public Host (/probe/*) */}
        <Card data-testid="probe-hub-host-card">
          <CardHeader className="pb-2">
            <CardTitle className="flex items-center gap-1.5 text-[13px]">
              <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span>{t('probe.hub.hostTitle')}</span>
            </CardTitle>
            <CardDescription className="text-[11.5px]">{t('probe.hub.hostDesc')}</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-2.5">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('probe.hub.fallbackHostLabel')}</span>
              <Select
                value={cfg.fallbackHostId || HOST_NONE}
                onValueChange={(v) =>
                  v && setCfg((p) => ({ ...p, fallbackHostId: v === HOST_NONE ? '' : v }))
                }
              >
                <SelectTrigger
                  aria-label={t('probe.hub.fallbackHostLabel')}
                  data-testid="probe-hub-fallback-host-select"
                >
                  <SelectValue>
                    {selectedFallbackHost
                      ? selectedFallbackHost.name
                      : t('probe.hub.selectHostPlaceholder')}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value={HOST_NONE}>{t('probe.hub.selectHostPlaceholder')}</SelectItem>
                  {hosts.map((h) => (
                    <SelectItem key={h.id} value={h.id}>
                      {h.name}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </label>

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('probe.hub.fallbackBaseUrlLabel')}</span>
              <Input
                aria-label={t('probe.hub.fallbackBaseUrlLabel')}
                data-testid="probe-hub-fallback-url-input"
                className="mono"
                placeholder="https://probe.example.com/probe"
                value={cfg.fallbackPublicBaseUrl ?? ''}
                onChange={(e) => setCfg((p) => ({ ...p, fallbackPublicBaseUrl: e.target.value }))}
              />
            </label>

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('probe.hub.fallbackPortLabel')}</span>
              <Input
                type="number"
                min={1024}
                max={65535}
                aria-label={t('probe.hub.fallbackPortLabel')}
                data-testid="probe-hub-fallback-port-input"
                className="mono"
                value={cfg.fallbackPort ?? DEFAULT_PROBE_FALLBACK_PORT}
                onChange={(e) =>
                  setCfg((p) => ({
                    ...p,
                    fallbackPort: Number(e.target.value) || DEFAULT_PROBE_FALLBACK_PORT,
                  }))
                }
              />
            </label>

            <div className="pt-1">
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={Boolean(busyAction) || !cfg.fallbackHostId}
                data-testid="probe-hub-host-deploy-btn"
                onClick={handleOpenHostDeployConfirm}
              >
                {busyAction === 'deploy_host' ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <ServerIcon className="h-3.5 w-3.5" />
                )}
                {t('probe.hub.hostDeployBtn')}
              </Button>
            </div>
          </CardContent>
        </Card>
      </div>

      {/* 4. Batch Deploy / Switch Probe Agent to Existing Hosts */}
      <Card data-testid="probe-hub-batch-card">
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-2">
          <div>
            <CardTitle className="text-[13px]">{t('probe.hub.batchTitle')}</CardTitle>
            <CardDescription className="text-[11.5px]">{t('probe.hub.batchDesc')}</CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              type="button"
              size="xs"
              variant="ghost"
              disabled={hosts.length === 0}
              data-testid="probe-hub-batch-select-all"
              onClick={() => setSelectedHostIds(hosts.map((h) => h.id))}
            >
              {t('probe.hub.batchSelectAll')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              disabled={selectedHostIds.length === 0}
              data-testid="probe-hub-batch-clear"
              onClick={() => setSelectedHostIds([])}
            >
              {t('probe.hub.batchClear')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="primary"
              disabled={Boolean(busyAction) || selectedHostIds.length === 0}
              data-testid="probe-hub-batch-deploy-btn"
              onClick={() => void handleBatchDeploy()}
            >
              {busyAction === 'batch' ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <SendIcon className="h-3 w-3" />
              )}
              {t('probe.hub.batchDeployBtn', { count: selectedHostIds.length })}
            </Button>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-2.5">
          {hosts.length === 0 ? (
            <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] py-5 text-center text-[11.5px] text-[var(--rh-text-muted)]">
              {t('probe.hub.batchNoHosts')}
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
              {hosts.map((h) => {
                const checked = selectedHostIds.includes(h.id);
                const itemRes = batchResult?.results.find((r) => r.hostId === h.id);
                return (
                  <label
                    key={h.id}
                    data-testid={`probe-hub-batch-host-${h.id}`}
                    className={`flex cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border px-2.5 py-2 text-[11.5px] transition-colors ${
                      checked
                        ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]'
                        : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 hover:bg-[var(--rh-bg-subtle)]'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <Checkbox
                        checked={checked}
                        aria-label={h.name}
                        onCheckedChange={(next) => toggleBatchHost(h.id, Boolean(next))}
                      />
                      <div className="min-w-0">
                        <div className="truncate font-medium text-[var(--rh-text-primary)]">
                          {h.name}
                        </div>
                        <div className="mono truncate text-[10px] text-[var(--rh-text-muted)]">
                          {stripCjkInMono(`${h.host}:${h.port}`)}
                        </div>
                      </div>
                    </div>

                    {itemRes && (
                      itemRes.ok ? (
                        <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
                      ) : (
                        <XCircleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]" />
                      )
                    )}
                  </label>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Confirm Host Caddy /probe/* Init & Deploy Dialog */}
      <ConfirmDialog
        open={hostDeployConfirmOpen}
        onOpenChange={(open) => {
          setHostDeployConfirmOpen(open);
          if (!open) setHostDeployError('');
        }}
        testId="probe-hub-host-confirm-dialog"
        confirmVariant="primary"
        title={t('probe.hub.hostConfirmTitle')}
        description={t('probe.hub.hostConfirmDesc')}
        confirmLabel={t('probe.hub.hostConfirmBtn')}
        cancelLabel={t('host.add.cancel')}
        error={hostDeployError || null}
        detail={
          selectedFallbackHost ? (
            <div className="flex flex-col gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[11.5px]">
              <div className="font-semibold text-[var(--rh-text-primary)]">
                {selectedFallbackHost.name}
              </div>
              <div className="mono text-[11px] text-[var(--rh-text-secondary)]">
                {stripCjkInMono(
                  `127.0.0.1:${cfg.fallbackPort ?? DEFAULT_PROBE_FALLBACK_PORT} -> /probe/*`,
                )}
              </div>
            </div>
          ) : null
        }
        onConfirm={confirmDeployHostHub}
      />

      {/* Confirm Rotate Probe Hub Tokens Dialog */}
      <ConfirmDialog
        open={rotateConfirmOpen}
        onOpenChange={(open) => {
          setRotateConfirmOpen(open);
          if (!open) setRotateError('');
        }}
        testId="probe-hub-rotate-dialog"
        confirmVariant="danger"
        title={t('probe.hub.rotateConfirmTitle')}
        description={t('probe.hub.rotateConfirmDesc')}
        confirmLabel={t('probe.hub.rotateTokensBtn')}
        cancelLabel={t('host.add.cancel')}
        error={rotateError || null}
        onConfirm={confirmRotateTokens}
      />
    </div>
  );
}
