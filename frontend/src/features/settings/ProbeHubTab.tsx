import {
  ActivityIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  CheckCircle2Icon,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CloudIcon,
  CopyIcon,
  ExternalLinkIcon,
  KeyRoundIcon,
  Link2Icon,
  Loader2,
  MonitorIcon,
  PaletteIcon,
  RefreshCwIcon,
  SaveIcon,
  SendIcon,
  ServerIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  WifiIcon,
  XCircleIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
} from '@/components/ui';
import {
  HostsApi,
  ProbeApi,
  detectRuntimeMode,
  type CFPanelServerDTO,
  type CFSMThemeEntry,
  type CloudflareTokenTemplate,
  type DeployProbeToHostsResult,
  type HostRecord,
  type ProbeActiveBackend,
  type ProbeConnectionState,
  type ProbeHubMode,
  type ProbeHubSettings,
  type ProbeHubStatus,
  type VerifyCloudflareTokenResult,
} from '@/lib/bridge';
import { hasCjk, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import {
  DEFAULT_CFSM_WORKER_NAME,
  DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  DEFAULT_PROBE_FALLBACK_PORT,
  PROBE_HUB_MODES,
  defaultProbeHubSettings,
  formatBps,
} from '@/lib/probe-types';
import type { Settings } from '@/lib/settings-schema';

const HOST_NONE = '__none__';
const DEPLOY_THEME_OFFICIAL = '__official__';
const DEPLOY_THEME_CUSTOM = '__custom__';

export interface ProbeHubTabProps {
  settings: Settings;
  locale: string;
  hosts?: HostRecord[];
  hubStatus?: ProbeHubStatus | null;
  onHubMutated?: () => void | Promise<void>;
  onOpenMonitorDashboard?: () => void;
  onOpenThemeStore?: () => void;
}

async function openExternalUrl(rawUrl: string): Promise<void> {
  const url = rawUrl.trim();
  if (!url || !/^https?:\/\//i.test(url)) return;
  if (detectRuntimeMode() === 'wails') {
    try {
      const rt = await import('@wailsio/runtime');
      await rt.Browser.OpenURL(url);
      return;
    } catch {
      // fall through to browser window.open
    }
  }
  if (typeof window !== 'undefined') {
    window.open(url, '_blank', 'noopener,noreferrer');
  }
}

function isHttpUrl(raw?: string): boolean {
  return Boolean(raw && /^https?:\/\//i.test(raw.trim()));
}

function localizeHubMode(locale: string, mode: ProbeHubMode): string {
  switch (mode) {
    case 'auto':
      return translate(locale, 'probe.hub.mode.auto');
    case 'cfsm':
      return translate(locale, 'probe.hub.mode.cfsm');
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
    case 'cfsm':
      return translate(locale, 'probe.hub.backend.cfsm');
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
  onOpenMonitorDashboard,
  onOpenThemeStore,
}: ProbeHubTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');

  const [localHosts, setLocalHosts] = useState<HostRecord[]>(hostsProp ?? []);
  const hosts = hostsProp ?? localHosts;

  const [status, setStatus] = useState<ProbeHubStatus | null>(hubStatusProp ?? null);
  const [cfg, setCfg] = useState<ProbeHubSettings>(() => ({
    ...defaultProbeHubSettings(),
    ...(settings.probeHub ?? {}),
  }));

  const [modeTab, setModeTab] = useState<'deploy' | 'connect' | 'advanced'>('deploy');

  // Step 1-3: Feishu-style pre-filled CF-Server-Monitor Deploy state
  const [includeCustomDomain, setIncludeCustomDomain] = useState(true);
  const [tokenTemplate, setTokenTemplate] = useState<CloudflareTokenTemplate | null>(null);
  const [loadingTemplate, setLoadingTemplate] = useState(false);
  const [copiedAuthUrl, setCopiedAuthUrl] = useState(false);

  const [cfApiToken, setCfApiToken] = useState('');
  const [verifyRes, setVerifyRes] = useState<VerifyCloudflareTokenResult | null>(null);
  const [selectedAccountId, setSelectedAccountId] = useState(cfg.cfAccountId || '');
  const [workerName, setWorkerName] = useState(cfg.cfWorkerName || DEFAULT_CFSM_WORKER_NAME);
  const [customDomain, setCustomDomain] = useState(cfg.cfCustomDomain || '');
  const [customApiSecret, setCustomApiSecret] = useState('');
  const [keepDeployToken, setKeepDeployToken] = useState(false);

  // Wave 30B: Deploy-time Cloud Panel Theme Picker state
  const [themeCatalog, setThemeCatalog] = useState<CFSMThemeEntry[]>([]);
  const [deployThemeSelection, setDeployThemeSelection] = useState<string>(() =>
    cfg.defaultThemeUrl?.trim() ? DEPLOY_THEME_CUSTOM : DEPLOY_THEME_OFFICIAL,
  );
  const [deployCustomThemeUrl, setDeployCustomThemeUrl] = useState<string>(
    cfg.defaultThemeUrl?.trim() || '',
  );

  // Connect Existing Panel state
  const [connectUrl, setConnectUrl] = useState(
    cfg.endpoint || hubStatusProp?.panelUrl || cfg.cfWorkerUrl || '',
  );
  const [connectSecret, setConnectSecret] = useState('');
  const [showAppPassword, setShowAppPassword] = useState(false);
  const [connectAppPassword, setConnectAppPassword] = useState('');

  // Panel Servers Reconciliation state
  const [panelServers, setPanelServers] = useState<CFPanelServerDTO[]>([]);
  const [loadingServers, setLoadingServers] = useState(false);
  const [serversError, setServersError] = useState('');

  // Shared action / feedback state
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const [noticeMsg, setNoticeMsg] = useState('');

  // Advanced / legacy host fallback & batch deploy state
  const [selectedHostIds, setSelectedHostIds] = useState<string[]>([]);
  const [batchResult, setBatchResult] = useState<DeployProbeToHostsResult | null>(null);
  const [clearTokenConfirmOpen, setClearTokenConfirmOpen] = useState(false);
  const [clearTokenError, setClearTokenError] = useState('');
  const [hostDeployConfirmOpen, setHostDeployConfirmOpen] = useState(false);
  const [hostDeployError, setHostDeployError] = useState('');
  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);
  const [rotateError, setRotateError] = useState('');

  // Immediately wipe all transient secrets on unmount
  useEffect(() => {
    return () => {
      setCfApiToken('');
      setCustomApiSecret('');
      setConnectSecret('');
      setConnectAppPassword('');
    };
  }, []);

  // Sync external settings.probeHub into draft
  useEffect(() => {
    if (settings.probeHub) {
      const merged = {
        ...defaultProbeHubSettings(),
        ...settings.probeHub,
      };
      setCfg(merged);
      if (merged.cfAccountId) {
        setSelectedAccountId((prev) => prev || merged.cfAccountId || '');
      }
      if (merged.cfWorkerName) {
        setWorkerName(merged.cfWorkerName);
      }
      if (merged.cfCustomDomain) {
        setCustomDomain((prev) => prev || merged.cfCustomDomain || '');
      }
      const nextUrl = merged.endpoint || merged.cfWorkerUrl || '';
      if (nextUrl) {
        setConnectUrl((prev) => prev || nextUrl);
      }
    }
  }, [settings.probeHub]);

  // Sync parent-provided hubStatus
  useEffect(() => {
    if (hubStatusProp) {
      setStatus(hubStatusProp);
      if (hubStatusProp.panelUrl) {
        const nextUrl = hubStatusProp.panelUrl;
        setConnectUrl((prev) => prev || nextUrl);
      }
    }
  }, [hubStatusProp]);

  const resolvedPanelUrl = useMemo(() => {
    const candidates = [
      status?.panelUrl,
      cfg.endpoint,
      cfg.cfCustomDomain
        ? cfg.cfCustomDomain.startsWith('http')
          ? cfg.cfCustomDomain
          : `https://${cfg.cfCustomDomain}`
        : '',
      cfg.cfWorkerUrl,
      status?.activeEndpoint,
    ];
    for (const c of candidates) {
      if (isHttpUrl(c)) return (c || '').trim();
    }
    return '';
  }, [status?.panelUrl, status?.activeEndpoint, cfg.endpoint, cfg.cfCustomDomain, cfg.cfWorkerUrl]);

  const refreshPanelServers = useCallback(async () => {
    setLoadingServers(true);
    setServersError('');
    try {
      const list = await ProbeApi.listPanelServers();
      setPanelServers(list);
    } catch (err) {
      setServersError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingServers(false);
    }
  }, []);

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

  // Load Feishu-style pre-filled Cloudflare Token Template whenever custom domain toggle changes
  useEffect(() => {
    let cancelled = false;
    setLoadingTemplate(true);
    void ProbeApi.getCloudflareTokenTemplate(includeCustomDomain)
      .then((tpl) => {
        if (!cancelled) setTokenTemplate(tpl);
      })
      .catch((err) => {
        if (!cancelled) setErrorMsg(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!cancelled) setLoadingTemplate(false);
      });
    return () => {
      cancelled = true;
    };
  }, [includeCustomDomain]);

  // Load CFSM-Theme-Store catalog for deploy-time template picker
  useEffect(() => {
    let cancelled = false;
    void ProbeApi.listCFSMThemes()
      .then((state) => {
        if (cancelled) return;
        const catalog = state.themes.filter((item) => Boolean(item.themeUrl?.trim()));
        setThemeCatalog(catalog);
        const preferred = (state.defaultThemeUrl || cfg.defaultThemeUrl || '').trim();
        if (!preferred) return;
        const matched = catalog.find((item) => item.themeUrl.trim() === preferred);
        if (matched) {
          setDeployThemeSelection(matched.themeUrl);
        } else {
          setDeployThemeSelection(DEPLOY_THEME_CUSTOM);
          setDeployCustomThemeUrl(preferred);
        }
      })
      .catch(() => {
        // Degrade gracefully to Official Default + Custom URL option
      });
    return () => {
      cancelled = true;
    };
  }, [cfg.defaultThemeUrl]);

  // Auto-fetch panel device reconciliation table when a panel URL is configured
  useEffect(() => {
    if (!resolvedPanelUrl) {
      setPanelServers([]);
      return;
    }
    void refreshPanelServers();
  }, [resolvedPanelUrl, refreshPanelServers]);

  const refreshStatus = async () => {
    try {
      const fresh = await ProbeApi.getHubStatus();
      setStatus(fresh);
    } catch {
      // ignore background status refresh error
    }
  };

  const handleCopyAuthUrl = async () => {
    if (!tokenTemplate?.url) return;
    try {
      await navigator.clipboard.writeText(tokenTemplate.url);
      setCopiedAuthUrl(true);
      setNoticeMsg(t('probeHub.cfsm.copiedCfAuthUrl'));
      window.setTimeout(() => setCopiedAuthUrl(false), 1800);
    } catch {
      // ignore clipboard restriction
    }
  };

  const handleVerifyToken = async () => {
    setErrorMsg('');
    setNoticeMsg('');
    const token = cfApiToken.trim();
    if (!token) {
      setErrorMsg(t('probeHub.cfsm.tokenRequiredErr'));
      return;
    }
    setBusyAction('verify_token');
    try {
      const res = await ProbeApi.verifyCloudflareToken(token);
      setVerifyRes(res);
      if (!res.valid) {
        setErrorMsg(res.error || t('probeHub.cfsm.tokenInvalidErr'));
        return;
      }
      if (res.accounts.length > 0) {
        setSelectedAccountId((prev) =>
          res.accounts.some((a) => a.id === prev) ? prev : res.accounts[0].id,
        );
      }
      setNoticeMsg(
        t('probeHub.cfsm.tokenValidSummary', {
          accounts: res.accounts.length,
          zones: res.zones.length,
        }),
      );
    } catch (err) {
      setVerifyRes(null);
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleDeployCFSM = async () => {
    setErrorMsg('');
    setNoticeMsg('');
    const token = cfApiToken.trim();
    if (!token && !cfg.cfTokenSecretRef) {
      setErrorMsg(t('probeHub.cfsm.tokenRequiredErr'));
      return;
    }
    setBusyAction('deploy_cfsm');
    const selectedDeployThemeUrl =
      deployThemeSelection === DEPLOY_THEME_OFFICIAL
        ? ''
        : deployThemeSelection === DEPLOY_THEME_CUSTOM
          ? deployCustomThemeUrl.trim()
          : deployThemeSelection.trim();
    try {
      const res = await ProbeApi.deployCFServerMonitor({
        ...(token ? { apiToken: token } : {}),
        ...(cfg.cfTokenSecretRef && !token ? { tokenSecretRef: cfg.cfTokenSecretRef } : {}),
        ...(selectedAccountId.trim() ? { accountId: selectedAccountId.trim() } : {}),
        workerName: (workerName || DEFAULT_CFSM_WORKER_NAME).trim(),
        ...(customDomain.trim() ? { customDomain: customDomain.trim() } : {}),
        ...(customApiSecret.trim() ? { apiSecret: customApiSecret.trim() } : {}),
        ...(selectedDeployThemeUrl ? { themeUrl: selectedDeployThemeUrl } : {}),
        keepDeployToken,
      });
      // Immediately wipe transient plaintext secrets
      setCfApiToken('');
      setCustomApiSecret('');
      setVerifyRes(null);
      setCfg((prev) => ({
        ...prev,
        mode: prev.mode === 'disabled' ? 'cfsm' : prev.mode,
        endpoint: res.panelUrl || prev.endpoint,
        cfAccountId: res.accountId || prev.cfAccountId,
        cfWorkerName: res.workerName || prev.cfWorkerName,
        cfWorkerUrl: res.workersDevUrl || res.panelUrl || prev.cfWorkerUrl,
        cfCustomDomain: res.customDomainBound ? customDomain.trim() : prev.cfCustomDomain,
        d1DatabaseId: res.d1DatabaseId || prev.d1DatabaseId,
        apiSecretRef: res.apiSecretRef || prev.apiSecretRef,
        cfTokenSecretRef: keepDeployToken ? res.deployTokenRef || prev.cfTokenSecretRef : '',
      }));
      if (res.panelUrl) {
        setConnectUrl(res.panelUrl);
      }
      if (res.status) {
        setStatus(res.status);
      } else {
        await refreshStatus();
      }
      await onHubMutated?.();
      await refreshPanelServers();
      const baseSuccess = t('probeHub.cfsm.deploySuccess', { url: res.panelUrl });
      const themeSuffix = res.appliedThemeUrl
        ? ` · ${t('core.settings.probeHub.deployThemeAppliedNote')}`
        : '';
      const warnSuffix = res.customDomainWarning ? ` (${res.customDomainWarning})` : '';
      setNoticeMsg(`${baseSuccess}${themeSuffix}${warnSuffix}`);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleConnectExisting = async () => {
    setErrorMsg('');
    setNoticeMsg('');
    const url = connectUrl.trim();
    if (!isHttpUrl(url)) {
      setErrorMsg(t('probeHub.cfsm.connectUrlRequiredErr'));
      return;
    }
    setBusyAction('connect_cfsm');
    try {
      const res = await ProbeApi.connectCFServerMonitor({
        panelUrl: url,
        ...(connectSecret.trim() ? { apiSecret: connectSecret.trim() } : {}),
        ...(showAppPassword && connectAppPassword.trim()
          ? { appPassword: connectAppPassword.trim() }
          : {}),
      });
      setConnectSecret('');
      setConnectAppPassword('');
      setCfg((prev) => ({
        ...prev,
        mode: prev.mode === 'disabled' ? 'cfsm' : prev.mode,
        endpoint: res.panelUrl || url,
        apiSecretRef: res.apiSecretRef || prev.apiSecretRef,
      }));
      if (res.status) {
        setStatus(res.status);
      } else {
        await refreshStatus();
      }
      await onHubMutated?.();
      await refreshPanelServers();
      setNoticeMsg(
        t('probeHub.cfsm.connectSuccess', {
          online: res.onlineCount,
          total: res.serverCount,
          latency: res.latencyMs,
        }),
      );
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const confirmClearDeployToken = async () => {
    setClearTokenError('');
    setBusyAction('clear_deploy_token');
    try {
      const res = await ProbeApi.clearDeployCFToken();
      setCfg((prev) => ({ ...prev, cfTokenSecretRef: '' }));
      setStatus((prev) => (prev ? { ...prev, hasDeployToken: false } : prev));
      await refreshStatus();
      await onHubMutated?.();
      setNoticeMsg(res.message || t('probeHub.cfsm.clearDeployTokenSuccess'));
      setClearTokenConfirmOpen(false);
    } catch (err) {
      setClearTokenError(err instanceof Error ? err.message : String(err));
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
      if (resolvedPanelUrl) {
        await refreshPanelServers();
      }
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
      if (next.panelUrl || resolvedPanelUrl) {
        await refreshPanelServers();
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleSaveConfig = async () => {
    setBusyAction('save');
    setErrorMsg('');
    setNoticeMsg('');
    try {
      const saved = await ProbeApi.saveHubConfig({
        ...cfg,
        cfWorkerName: (cfg.cfWorkerName || DEFAULT_CFSM_WORKER_NAME).trim(),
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
      checked
        ? prev.includes(hostId)
          ? prev
          : [...prev, hostId]
        : prev.filter((id) => id !== hostId),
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
      if (resolvedPanelUrl) {
        await refreshPanelServers();
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const selectedFallbackHost = hosts.find((h) => h.id === cfg.fallbackHostId);
  const connState: ProbeConnectionState = status?.connectionState ?? 'disconnected';
  const activeBackend: ProbeActiveBackend = status?.activeBackend ?? 'none';
  const hasDeployToken = Boolean(status?.hasDeployToken || cfg.cfTokenSecretRef);
  const hasApiSecret = Boolean(status?.hasApiSecret || cfg.apiSecretRef);
  const onlineServersCount = panelServers.filter((s) => s.online).length;
  const selectedAccount = verifyRes?.accounts.find((a) => a.id === selectedAccountId);

  return (
    <div className="flex flex-col gap-4 p-4" data-testid="probe-hub-tab">
      {/* Header */}
      <div className="flex flex-col gap-1">
        <div className="flex items-center gap-2 text-[14px] font-semibold text-[var(--rh-text-primary)]">
          <ActivityIcon className="h-4 w-4 text-[var(--rh-primary)]" />
          <span>{t('probeHub.cfsm.title')}</span>
        </div>
        <p className="m-0 text-[12px] text-[var(--rh-text-muted)]">{t('probeHub.cfsm.subtitle')}</p>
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

      {/* 1. Status Header Card */}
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
            {status?.protocol && (
              <Badge
                variant={status.protocol === 'cfsm' ? 'primary' : 'neutral'}
                data-testid="probe-hub-protocol-badge"
              >
                {status.protocol === 'cfsm'
                  ? t('probeHub.cfsm.protocolCfsm')
                  : t('probeHub.cfsm.protocolLegacy')}
              </Badge>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {onOpenMonitorDashboard && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="probe-hub-open-monitor-btn"
                onClick={onOpenMonitorDashboard}
              >
                <MonitorIcon className="h-3 w-3" />
                <span>{t('core.settings.probeHub.openMonitorBtn')}</span>
              </Button>
            )}
            {onOpenThemeStore && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="probe-hub-open-theme-store-btn"
                onClick={onOpenThemeStore}
              >
                <PaletteIcon className="h-3 w-3" />
                <span>{t('core.settings.probeHub.openThemeStoreBtn')}</span>
              </Button>
            )}
            {resolvedPanelUrl && (
              <Button
                type="button"
                size="xs"
                variant="primary"
                title={t('probeHub.cfsm.openPanelTooltip')}
                data-testid="probe-hub-open-panel-btn"
                onClick={() => void openExternalUrl(resolvedPanelUrl)}
              >
                <ExternalLinkIcon className="h-3 w-3" />
                <span>{t('probeHub.cfsm.openPanelBtn')}</span>
              </Button>
            )}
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
              <span>{t('probe.hub.testBtn')}</span>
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
              <span>{t('probe.hub.reconnectBtn')}</span>
            </Button>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-2.5">
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
            <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-3 py-2">
              <div className="text-[10.5px] text-[var(--rh-text-muted)]">
                {t('probeHub.cfsm.panelUrlLabel')}
              </div>
              {resolvedPanelUrl ? (
                <button
                  type="button"
                  title={t('probeHub.cfsm.openPanelTooltip')}
                  data-testid="probe-hub-endpoint"
                  onClick={() => void openExternalUrl(resolvedPanelUrl)}
                  className="mono mt-0.5 inline-flex max-w-full cursor-pointer items-center gap-1 truncate border-0 bg-transparent p-0 text-left text-[11.5px] font-medium text-[var(--rh-primary)] hover:underline"
                >
                  <span className="truncate">{stripCjkInMono(resolvedPanelUrl)}</span>
                  <ExternalLinkIcon className="h-3 w-3 shrink-0" />
                </button>
              ) : (
                <div
                  className="mono mt-0.5 truncate text-[11.5px] font-medium text-[var(--rh-text-muted)]"
                  data-testid="probe-hub-endpoint"
                >
                  {stripCjkInMono(status?.activeEndpoint || '--')}
                </div>
              )}
            </div>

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
          </div>

          {status?.lastError && (
            <Alert variant="warning" className="py-1.5 text-[11px]">
              <AlertDescription>{status.lastError}</AlertDescription>
            </Alert>
          )}

          {/* Encrypted API_SECRET badge strip */}
          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
            <Badge
              variant={hasApiSecret ? 'success' : 'neutral'}
              data-testid="probe-hub-api-secret-badge"
              className="gap-1"
            >
              <KeyRoundIcon className="h-3 w-3" />
              <span>
                {hasApiSecret
                  ? t('probeHub.cfsm.apiSecretBadge')
                  : t('probeHub.cfsm.apiSecretMissing')}
              </span>
            </Badge>
            {(cfg.apiSecretRef || hasApiSecret) && (
              <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                {stripCjkInMono(cfg.apiSecretRef || 'vault://probe/cfsm_api_secret')}
              </Badge>
            )}
            {cfg.appPasswordRef && (
              <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                {stripCjkInMono(cfg.appPasswordRef)}
              </Badge>
            )}
          </div>

          {/* Prominent Least-Privilege Banner: Clear Local Temporary Deploy Token */}
          {hasDeployToken && (
            <div
              data-testid="probe-hub-deploy-token-warning"
              className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-warning)]/40 bg-[var(--rh-warning-soft)]/55 px-3 py-2 text-[11.5px]"
            >
              <div className="flex min-w-0 flex-1 items-start gap-2">
                <ShieldAlertIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
                <div className="min-w-0">
                  <div className="font-medium text-[var(--rh-text-primary)]">
                    {t('probeHub.cfsm.deployTokenWarning')}
                  </div>
                  <div className="text-[11px] text-[var(--rh-text-secondary)]">
                    {t('probeHub.cfsm.clearDeployTokenHint')}
                  </div>
                </div>
              </div>
              <Button
                type="button"
                size="xs"
                variant="danger"
                disabled={Boolean(busyAction)}
                data-testid="probe-hub-clear-deploy-token-btn"
                onClick={() => {
                  setClearTokenError('');
                  setClearTokenConfirmOpen(true);
                }}
              >
                <Trash2Icon className="h-3 w-3" />
                <span>{t('probeHub.cfsm.clearDeployTokenBtn')}</span>
              </Button>
            </div>
          )}
        </CardContent>
      </Card>

      {/* 2. Mode Tabs: One-Click CF-Server-Monitor Deploy | Connect Existing Panel | Policy & Batch */}
      <Tabs
        value={modeTab}
        onValueChange={(v) => setModeTab(v as 'deploy' | 'connect' | 'advanced')}
        className="flex flex-col gap-3"
      >
        <TabsList variant="segmented" aria-label={t('probeHub.cfsm.title')}>
          <TabsTab value="deploy" variant="segmented" data-testid="probe-hub-tab-deploy">
            <CloudIcon className="mr-1.5 h-3.5 w-3.5" />
            <span>{t('probeHub.cfsm.tabDeploy')}</span>
          </TabsTab>
          <TabsTab value="connect" variant="segmented" data-testid="probe-hub-tab-connect">
            <Link2Icon className="mr-1.5 h-3.5 w-3.5" />
            <span>{t('probeHub.cfsm.tabConnect')}</span>
          </TabsTab>
          <TabsTab value="advanced" variant="segmented" data-testid="probe-hub-tab-advanced">
            <SlidersHorizontalIcon className="mr-1.5 h-3.5 w-3.5" />
            <span>{t('probeHub.cfsm.tabAdvanced')}</span>
          </TabsTab>
        </TabsList>

        {/* Tab 1: Feishu-Style Pre-Filled One-Click Deploy CF-Server-Monitor */}
        <TabsPanel value="deploy">
          <Card data-testid="probe-hub-cf-card">
            <CardHeader className="pb-2">
              <CardTitle className="flex items-center gap-1.5 text-[13px]">
                <CloudIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span>{t('probeHub.cfsm.tabDeploy')}</span>
              </CardTitle>
              <CardDescription className="text-[11.5px]">
                {t('probeHub.cfsm.deployDesc')}
              </CardDescription>
            </CardHeader>

            <CardContent className="flex flex-col gap-4">
              {/* Step 1: Transparent Least-Privilege Review + Pre-filled Cloudflare Link */}
              <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                    {t('probeHub.cfsm.step1Title')}
                  </div>
                  <div className="flex items-center gap-2">
                    <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                      {t('probeHub.cfsm.includeCustomDomainLabel')}
                    </span>
                    <Switch
                      checked={includeCustomDomain}
                      aria-label={t('probeHub.cfsm.includeCustomDomainLabel')}
                      data-testid="probe-hub-cf-custom-domain-toggle"
                      onCheckedChange={setIncludeCustomDomain}
                    />
                  </div>
                </div>
                <p className="m-0 text-[11px] text-[var(--rh-text-muted)]">
                  {t('probeHub.cfsm.includeCustomDomainHint')}
                </p>

                {loadingTemplate && !tokenTemplate ? (
                  <div className="flex items-center gap-1.5 py-3 text-[11.5px] text-[var(--rh-text-muted)]">
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    <span>{t('probeHub.cfsm.permLoading')}</span>
                  </div>
                ) : tokenTemplate && tokenTemplate.permissions.length > 0 ? (
                  <div className="overflow-x-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)]">
                    <Table data-testid="probe-hub-cf-perm-table">
                      <TableHeader>
                        <TableRow>
                          <TableHead>{t('probeHub.cfsm.permTableScope')}</TableHead>
                          <TableHead className="w-[84px]">{t('probeHub.cfsm.permTableAccess')}</TableHead>
                          <TableHead>{t('probeHub.cfsm.permTableReason')}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {tokenTemplate.permissions.map((perm) => {
                          const isEdit = perm.type.toLowerCase() === 'edit';
                          return (
                            <TableRow key={perm.key}>
                              <TableCell className="text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                                <span>{isZh ? perm.labelZh : perm.labelEn}</span>
                              </TableCell>
                              <TableCell>
                                <Badge variant={isEdit ? 'primary' : 'neutral'} className="text-[10px]">
                                  {isEdit
                                    ? t('probeHub.cfsm.permAccessEdit')
                                    : t('probeHub.cfsm.permAccessRead')}
                                </Badge>
                              </TableCell>
                              <TableCell className="text-[11px] text-[var(--rh-text-secondary)]">
                                {isZh ? perm.reasonZh : perm.reasonEn}
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  </div>
                ) : null}

                <div className="flex flex-wrap items-center gap-2 pt-0.5">
                  <Button
                    type="button"
                    size="xs"
                    variant="primary"
                    disabled={!tokenTemplate?.url}
                    data-testid="probe-hub-open-cf-auth-btn"
                    onClick={() => tokenTemplate?.url && void openExternalUrl(tokenTemplate.url)}
                  >
                    <ExternalLinkIcon className="h-3 w-3" />
                    <span>{t('probeHub.cfsm.openCfAuthBtn')}</span>
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={!tokenTemplate?.url}
                    data-testid="probe-hub-copy-cf-auth-btn"
                    onClick={() => void handleCopyAuthUrl()}
                  >
                    {copiedAuthUrl ? (
                      <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                    ) : (
                      <CopyIcon className="h-3 w-3" />
                    )}
                    <span>{t('probeHub.cfsm.copyCfAuthUrlBtn')}</span>
                  </Button>
                </div>
              </div>

              {/* Step 2: Paste L3 Masked Token & Verify Account / Zones */}
              <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
                <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  {t('probeHub.cfsm.step2Title')}
                </div>
                <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
                  <label className="flex min-w-0 flex-1 flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('probeHub.cfsm.tokenInputLabel')}</span>
                    <SecretInput
                      aria-label={t('probeHub.cfsm.tokenInputLabel')}
                      data-testid="probe-hub-cf-token-input"
                      toggleTestId="probe-hub-cf-token-toggle"
                      placeholder={t('probeHub.cfsm.tokenInputPlaceholder')}
                      value={cfApiToken}
                      onChange={(e) => {
                        setCfApiToken(e.target.value);
                        if (verifyRes) setVerifyRes(null);
                      }}
                    />
                  </label>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={Boolean(busyAction) || !cfApiToken.trim()}
                    data-testid="probe-hub-verify-token-btn"
                    onClick={() => void handleVerifyToken()}
                    className="shrink-0"
                  >
                    {busyAction === 'verify_token' ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <ShieldCheckIcon className="h-3.5 w-3.5" />
                    )}
                    <span>
                      {busyAction === 'verify_token'
                        ? t('probeHub.cfsm.verifyingBtn')
                        : t('probeHub.cfsm.verifyTokenBtn')}
                    </span>
                  </Button>
                </div>

                {verifyRes?.valid && (
                  <Alert
                    variant="success"
                    className="py-1.5 text-[11.5px]"
                    data-testid="probe-hub-token-verified-alert"
                  >
                    <AlertDescription>
                      {t('probeHub.cfsm.tokenValidSummary', {
                        accounts: verifyRes.accounts.length,
                        zones: verifyRes.zones.length,
                      })}
                    </AlertDescription>
                  </Alert>
                )}
              </div>

              {/* Step 3: Target Account, Worker Name, Custom Domain & One-Click Deploy */}
              <div className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3">
                <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  {t('probeHub.cfsm.step3Title')}
                </div>

                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('probeHub.cfsm.accountSelectLabel')}</span>
                    {verifyRes && verifyRes.accounts.length > 0 ? (
                      <Select
                        value={selectedAccountId}
                        onValueChange={(v) => v && setSelectedAccountId(v)}
                      >
                        <SelectTrigger
                          aria-label={t('probeHub.cfsm.accountSelectLabel')}
                          data-testid="probe-hub-cf-account-select"
                        >
                          <SelectValue>
                            {selectedAccount
                              ? `${selectedAccount.name}${selectedAccount.workersSubdomain ? ` (${selectedAccount.workersSubdomain}.workers.dev)` : ''}`
                              : t('probeHub.cfsm.accountSelectPlaceholder')}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectPopup>
                          {verifyRes.accounts.map((acc) => (
                            <SelectItem key={acc.id} value={acc.id}>
                              {acc.name}
                              {acc.workersSubdomain ? ` (${acc.workersSubdomain}.workers.dev)` : ''}
                            </SelectItem>
                          ))}
                        </SelectPopup>
                      </Select>
                    ) : (
                      <Input
                        aria-label={t('probeHub.cfsm.accountSelectLabel')}
                        data-testid="probe-hub-cf-account-input"
                        className="mono"
                        placeholder={t('probeHub.cfsm.accountSelectPlaceholder')}
                        value={selectedAccountId}
                        onChange={(e) => setSelectedAccountId(e.target.value)}
                      />
                    )}
                  </label>

                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('probeHub.cfsm.workerNameLabel')}</span>
                    <Input
                      aria-label={t('probeHub.cfsm.workerNameLabel')}
                      data-testid="probe-hub-cf-worker-input"
                      className="mono"
                      placeholder={DEFAULT_CFSM_WORKER_NAME}
                      value={workerName}
                      onChange={(e) => setWorkerName(e.target.value)}
                    />
                  </label>
                </div>

                <div className="flex flex-col gap-1.5">
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('probeHub.cfsm.customDomainLabel')}</span>
                    <Input
                      aria-label={t('probeHub.cfsm.customDomainLabel')}
                      data-testid="probe-hub-cf-domain-input"
                      className="mono"
                      placeholder={t('probeHub.cfsm.customDomainPlaceholder')}
                      value={customDomain}
                      onChange={(e) => setCustomDomain(e.target.value)}
                    />
                  </label>

                  {verifyRes && verifyRes.zones.length > 0 && (
                    <div
                      className="flex flex-wrap items-center gap-1.5 text-[11px]"
                      data-testid="probe-hub-detected-zones"
                    >
                      <span className="text-[var(--rh-text-muted)]">
                        {t('probeHub.cfsm.detectedZonesLabel')}:
                      </span>
                      {verifyRes.zones.map((z) => (
                        <button
                          key={z.id}
                          type="button"
                          data-testid={`probe-hub-zone-chip-${z.name}`}
                          onClick={() => setCustomDomain(`status.${z.name}`)}
                          className="mono cursor-pointer rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] px-2 py-0.5 text-[10.5px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary)] hover:text-[var(--rh-primary)]"
                        >
                          {stripCjkInMono(`status.${z.name}`)}
                        </button>
                      ))}
                    </div>
                  )}

                  {verifyRes && !verifyRes.hasCustomDomainPerm && (
                    <span className="text-[11px] text-[var(--rh-text-muted)]">
                      {t('probeHub.cfsm.noCustomDomainPermHint')}
                    </span>
                  )}
                </div>

                {/* Wave 30B: Optional Deploy-Time Cloud Panel Theme Picker */}
                <div className="flex flex-col gap-1.5">
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span className="flex items-center gap-1.5">
                      <PaletteIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                      <span>{t('core.settings.probeHub.deployThemeLabel')}</span>
                    </span>
                    <Select
                      value={deployThemeSelection}
                      onValueChange={(v) => {
                        if (!v) return;
                        setDeployThemeSelection(v);
                      }}
                    >
                      <SelectTrigger
                        aria-label={t('core.settings.probeHub.deployThemeLabel')}
                        data-testid="probe-hub-deploy-theme-select"
                      >
                        <SelectValue>
                          {deployThemeSelection === DEPLOY_THEME_OFFICIAL
                            ? t('core.settings.probeHub.deployThemeOfficial')
                            : deployThemeSelection === DEPLOY_THEME_CUSTOM
                              ? t('core.settings.probeHub.deployThemeCustomOption')
                              : themeCatalog.find((item) => item.themeUrl === deployThemeSelection)
                                  ?.name || t('core.settings.probeHub.deployThemeCustomOption')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        <SelectItem value={DEPLOY_THEME_OFFICIAL}>
                          {t('core.settings.probeHub.deployThemeOfficial')}
                        </SelectItem>
                        {themeCatalog.map((item) => (
                          <SelectItem key={item.id || item.themeUrl} value={item.themeUrl}>
                            {item.name}
                            {item.author ? ` · ${item.author}` : ''}
                          </SelectItem>
                        ))}
                        <SelectItem value={DEPLOY_THEME_CUSTOM}>
                          {t('core.settings.probeHub.deployThemeCustomOption')}
                        </SelectItem>
                      </SelectPopup>
                    </Select>
                  </label>

                  {deployThemeSelection === DEPLOY_THEME_CUSTOM && (
                    <Input
                      aria-label={t('core.settings.probeHub.deployThemeCustomOption')}
                      data-testid="probe-hub-deploy-theme-custom-input"
                      className="mono"
                      placeholder={t('core.settings.probeHub.deployThemeCustomPlaceholder')}
                      value={deployCustomThemeUrl}
                      onChange={(e) => setDeployCustomThemeUrl(e.target.value)}
                    />
                  )}

                  <span className="text-[11px] text-[var(--rh-text-muted)]">
                    {t('core.settings.probeHub.deployThemeHint')}
                  </span>
                </div>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('probeHub.cfsm.customApiSecretLabel')}</span>
                  <SecretInput
                    aria-label={t('probeHub.cfsm.customApiSecretLabel')}
                    data-testid="probe-hub-cf-api-secret-input"
                    placeholder={t('probeHub.cfsm.customApiSecretPlaceholder')}
                    value={customApiSecret}
                    onChange={(e) => setCustomApiSecret(e.target.value)}
                  />
                </label>

                <label className="flex cursor-pointer items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <Checkbox
                    checked={keepDeployToken}
                    aria-label={t('probeHub.cfsm.keepDeployTokenLabel')}
                    data-testid="probe-hub-keep-deploy-token-check"
                    onCheckedChange={(checked) => setKeepDeployToken(Boolean(checked))}
                  />
                  <span>{t('probeHub.cfsm.keepDeployTokenLabel')}</span>
                </label>

                <div className="pt-1">
                  <Button
                    type="button"
                    size="sm"
                    variant="primary"
                    disabled={Boolean(busyAction) || (!cfApiToken.trim() && !cfg.cfTokenSecretRef)}
                    data-testid="probe-hub-cf-deploy-btn"
                    onClick={() => void handleDeployCFSM()}
                  >
                    {busyAction === 'deploy_cfsm' ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <CloudIcon className="h-3.5 w-3.5" />
                    )}
                    <span>
                      {busyAction === 'deploy_cfsm'
                        ? t('probeHub.cfsm.deployingBtn')
                        : t('probeHub.cfsm.deployBtn')}
                    </span>
                  </Button>
                </div>
              </div>
            </CardContent>
          </Card>
        </TabsPanel>

        {/* Tab 2: Connect Existing CF-Server-Monitor Panel */}
        <TabsPanel value="connect">
          <Card data-testid="probe-hub-connect-card">
            <CardHeader className="pb-2">
              <CardTitle className="flex items-center gap-1.5 text-[13px]">
                <Link2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span>{t('probeHub.cfsm.tabConnect')}</span>
              </CardTitle>
              <CardDescription className="text-[11.5px]">
                {t('probeHub.cfsm.connectDesc')}
              </CardDescription>
            </CardHeader>

            <CardContent className="flex flex-col gap-3">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('probeHub.cfsm.connectUrlLabel')}</span>
                <Input
                  aria-label={t('probeHub.cfsm.connectUrlLabel')}
                  data-testid="probe-hub-connect-url-input"
                  className="mono"
                  placeholder={t('probeHub.cfsm.connectUrlPlaceholder')}
                  value={connectUrl}
                  onChange={(e) => setConnectUrl(e.target.value)}
                />
              </label>

              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('probeHub.cfsm.connectSecretLabel')}</span>
                <SecretInput
                  aria-label={t('probeHub.cfsm.connectSecretLabel')}
                  data-testid="probe-hub-connect-secret-input"
                  placeholder={t('probeHub.cfsm.connectSecretPlaceholder')}
                  value={connectSecret}
                  onChange={(e) => setConnectSecret(e.target.value)}
                />
              </label>

              <div>
                <button
                  type="button"
                  data-testid="probe-hub-connect-password-toggle"
                  onClick={() => setShowAppPassword((v) => !v)}
                  className="inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-[11.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]"
                >
                  {showAppPassword ? (
                    <ChevronDownIcon className="h-3.5 w-3.5" />
                  ) : (
                    <ChevronRightIcon className="h-3.5 w-3.5" />
                  )}
                  <span>{t('probeHub.cfsm.optionalPasswordToggle')}</span>
                </button>
                {showAppPassword && (
                  <label className="mt-2 flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('probeHub.cfsm.appPasswordLabel')}</span>
                    <SecretInput
                      aria-label={t('probeHub.cfsm.appPasswordLabel')}
                      data-testid="probe-hub-connect-password-input"
                      placeholder={t('probeHub.cfsm.appPasswordPlaceholder')}
                      value={connectAppPassword}
                      onChange={(e) => setConnectAppPassword(e.target.value)}
                    />
                  </label>
                )}
              </div>

              <div className="pt-1">
                <Button
                  type="button"
                  size="sm"
                  variant="primary"
                  disabled={Boolean(busyAction) || !connectUrl.trim()}
                  data-testid="probe-hub-connect-btn"
                  onClick={() => void handleConnectExisting()}
                >
                  {busyAction === 'connect_cfsm' ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Link2Icon className="h-3.5 w-3.5" />
                  )}
                  <span>
                    {busyAction === 'connect_cfsm'
                      ? t('probeHub.cfsm.connectingBtn')
                      : t('probeHub.cfsm.connectBtn')}
                  </span>
                </Button>
              </div>
            </CardContent>
          </Card>
        </TabsPanel>

        {/* Tab 3: Policy, Batch Probe Deploy & Host Fallback */}
        <TabsPanel value="advanced" className="flex flex-col gap-4">
          <Card data-testid="probe-hub-mode-card">
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-2">
              <CardTitle className="text-[13px]">{t('probe.hub.modeTitle')}</CardTitle>
              <div className="flex items-center gap-1.5">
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
                  <span>{t('probe.hub.rotateTokensBtn')}</span>
                </Button>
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
                  <span>{t('probe.hub.saveConfigBtn')}</span>
                </Button>
              </div>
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
                        monthlyQuotaWarnPct:
                          Number(e.target.value) || DEFAULT_MONTHLY_QUOTA_WARN_PCT,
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

          {/* Batch Deploy Probe Agent to Existing Hosts */}
          <Card data-testid="probe-hub-batch-card">
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-2">
              <div>
                <CardTitle className="text-[13px]">{t('probe.hub.batchTitle')}</CardTitle>
                <CardDescription className="text-[11.5px]">
                  {t('probe.hub.batchDesc')}
                </CardDescription>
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
                  <span>{t('probe.hub.batchDeployBtn', { count: selectedHostIds.length })}</span>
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

                        {itemRes &&
                          (itemRes.ok ? (
                            <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
                          ) : (
                            <XCircleIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]" />
                          ))}
                      </label>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>

          {/* Fallback: Self-Hosted Public Host (/probe/*) */}
          <Card data-testid="probe-hub-host-card">
            <CardHeader className="pb-2">
              <CardTitle className="flex items-center gap-1.5 text-[13px]">
                <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span>{t('probe.hub.hostTitle')}</span>
              </CardTitle>
              <CardDescription className="text-[11.5px]">{t('probe.hub.hostDesc')}</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-2.5">
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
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
                      <SelectItem value={HOST_NONE}>
                        {t('probe.hub.selectHostPlaceholder')}
                      </SelectItem>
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
                    onChange={(e) =>
                      setCfg((p) => ({ ...p, fallbackPublicBaseUrl: e.target.value }))
                    }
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
              </div>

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
                  <span>{t('probe.hub.hostDeployBtn')}</span>
                </Button>
              </div>
            </CardContent>
          </Card>
        </TabsPanel>
      </Tabs>

      {/* 3. Panel Online Device Reconciliation Card */}
      <Card data-testid="probe-hub-servers-card">
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 pb-2">
          <div className="flex flex-col gap-0.5">
            <div className="flex flex-wrap items-center gap-2">
              <CardTitle className="flex items-center gap-1.5 text-[13px]">
                <MonitorIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span>{t('probeHub.cfsm.serversTitle')}</span>
              </CardTitle>
              {resolvedPanelUrl && (
                <Badge
                  variant={onlineServersCount > 0 ? 'success' : 'neutral'}
                  data-testid="probe-hub-servers-summary"
                >
                  {t('probeHub.cfsm.serversSummary', {
                    online: onlineServersCount,
                    total: panelServers.length,
                  })}
                </Badge>
              )}
            </div>
            <CardDescription className="text-[11.5px]">
              {t('probeHub.cfsm.serversDesc')}
            </CardDescription>
          </div>

          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={loadingServers || !resolvedPanelUrl}
            data-testid="probe-hub-servers-refresh-btn"
            onClick={() => void refreshPanelServers()}
          >
            <RefreshCwIcon className={`h-3 w-3 ${loadingServers ? 'animate-spin' : ''}`} />
            <span>
              {loadingServers
                ? t('probeHub.cfsm.serversRefreshing')
                : t('probeHub.cfsm.serversRefreshBtn')}
            </span>
          </Button>
        </CardHeader>

        <CardContent className="flex flex-col gap-2">
          {serversError && (
            <Alert variant="warning" className="py-1.5 text-[11px]">
              <AlertDescription>{serversError}</AlertDescription>
            </Alert>
          )}

          {!resolvedPanelUrl ? (
            <div
              data-testid="probe-hub-servers-not-connected"
              className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] py-6 text-center text-[11.5px] text-[var(--rh-text-muted)]"
            >
              {t('probeHub.cfsm.serversNotConnected')}
            </div>
          ) : panelServers.length === 0 ? (
            <div
              data-testid="probe-hub-servers-empty"
              className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] py-6 text-center text-[11.5px] text-[var(--rh-text-muted)]"
            >
              {loadingServers
                ? t('probeHub.cfsm.serversRefreshing')
                : t('probeHub.cfsm.serversEmpty')}
            </div>
          ) : (
            <div className="overflow-x-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]">
              <Table data-testid="probe-hub-servers-table">
                <TableHeader>
                  <TableRow>
                    <TableHead>{t('probeHub.cfsm.colDevice')}</TableHead>
                    <TableHead>{t('probeHub.cfsm.colSystem')}</TableHead>
                    <TableHead>{t('probeHub.cfsm.colStatus')}</TableHead>
                    <TableHead>{t('probeHub.cfsm.colUsage')}</TableHead>
                    <TableHead>{t('probeHub.cfsm.colSpeed')}</TableHead>
                    <TableHead>{t('probeHub.cfsm.colBinding')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {panelServers.map((srv) => {
                    const sysLabel = [srv.os, srv.arch].filter(Boolean).join(' / ') || '--';
                    const sysHasCjk = hasCjk(sysLabel);
                    const boundDisplay = srv.boundHostName || srv.boundHostId || '';
                    return (
                      <TableRow key={srv.serverId} data-testid={`probe-hub-server-row-${srv.serverId}`}>
                        <TableCell>
                          <div className="flex flex-col">
                            <span className="font-medium text-[var(--rh-text-primary)]">
                              {srv.name || srv.serverId}
                            </span>
                            <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(
                                [srv.ip, srv.agentVersion].filter(Boolean).join(' · ') || srv.serverId,
                              )}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell>
                          <span
                            className={`${sysHasCjk ? '' : 'mono '}text-[11px] text-[var(--rh-text-secondary)]`}
                          >
                            {sysHasCjk ? sysLabel : stripCjkInMono(sysLabel)}
                          </span>
                        </TableCell>
                        <TableCell>
                          <Badge variant={srv.online ? 'success' : 'danger'} className="text-[10px]">
                            {srv.online
                              ? t('probeHub.cfsm.statusOnline')
                              : t('probeHub.cfsm.statusOffline')}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <span className="mono text-[11px] tabular-nums text-[var(--rh-text-secondary)]">
                            {`CPU ${Math.round(srv.cpuPct)}% | MEM ${Math.round(srv.memPct)}%`}
                          </span>
                        </TableCell>
                        <TableCell>
                          <div className="mono flex items-center gap-2 text-[11px] tabular-nums text-[var(--rh-text-secondary)]">
                            <span className="inline-flex items-center gap-0.5">
                              <ArrowDownIcon className="h-3 w-3 text-[var(--rh-success)]" />
                              <span>{formatBps(srv.netInSpeed)}</span>
                            </span>
                            <span className="inline-flex items-center gap-0.5">
                              <ArrowUpIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                              <span>{formatBps(srv.netOutSpeed)}</span>
                            </span>
                          </div>
                        </TableCell>
                        <TableCell>
                          {boundDisplay ? (
                            <Badge variant="success" className="text-[10px]">
                              {t('probeHub.cfsm.boundLabel')}: {boundDisplay}
                            </Badge>
                          ) : (
                            <Badge variant="neutral" className="text-[10px]">
                              {t('probeHub.cfsm.unboundLabel')}
                            </Badge>
                          )}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>

      {/* Confirm Clear Temporary Cloudflare Deploy Token */}
      <ConfirmDialog
        open={clearTokenConfirmOpen}
        onOpenChange={(open) => {
          setClearTokenConfirmOpen(open);
          if (!open) setClearTokenError('');
        }}
        testId="probe-hub-clear-token-dialog"
        confirmVariant="danger"
        title={t('probeHub.cfsm.clearDeployTokenConfirmTitle')}
        description={t('probeHub.cfsm.clearDeployTokenConfirmDesc')}
        confirmLabel={t('probeHub.cfsm.clearDeployTokenBtn')}
        cancelLabel={t('host.add.cancel')}
        error={clearTokenError || null}
        onConfirm={confirmClearDeployToken}
      />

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
