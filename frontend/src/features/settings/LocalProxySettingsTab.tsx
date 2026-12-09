import {
  CheckCircle2Icon,
  CpuIcon,
  DownloadIcon,
  FolderOpenIcon,
  Loader2,
  NetworkIcon,
  RefreshCwIcon,
  SaveIcon,
  ServerIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  UploadIcon,
  WrenchIcon,
  XIcon,
  ZapIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Progress,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { ProxyApi } from '@/lib/bridge';
import {
  DEFAULT_LOCAL_PROXY_SETTINGS,
  formatBytesAscii,
  getProxyErrorCode,
  isPureAscii,
  normalizeKernelVersion,
  safeMonoAscii,
  tFallback,
  type CoreServiceStatus,
  type KernelDownloadProgress,
  type LocalProxySettings,
  type ProxyApiBridge,
  type ProxyRuntimeStatus,
  type ProxyTunStack,
} from '@/lib/proxy-types';

export interface LocalProxySettingsTabProps {
  locale: string;
  api?: ProxyApiBridge;
  syncedSettings?: LocalProxySettings | null;
  onStatusMutated?: (status: ProxyRuntimeStatus) => void;
  onSettingsSaved?: (settings: LocalProxySettings) => void | Promise<void>;
}

function sourceBadgeLabel(source: string, locale: string): string {
  const t = (key: string, zh: string, en: string) => tFallback(locale, key, zh, en);
  switch (source) {
    case 'env':
      return t('proxy.kernel.sourceEnv', '环境变量', 'ENV');
    case 'custom':
      return t('proxy.kernel.sourceCustom', '自定义路径', 'Custom Path');
    case 'managed':
      return t('proxy.kernel.sourceManaged', '托管目录', 'Managed');
    case 'bundled':
      return t('proxy.kernel.sourceBundled', '随包内置', 'Bundled');
    case 'path':
      return t('proxy.kernel.sourcePath', '系统 PATH', 'System PATH');
    default:
      return t('proxy.kernel.sourceMissing', '未安装', 'Missing');
  }
}

function platformServiceLabel(platform: string | undefined, locale: string): string {
  const t = (key: string, zh: string, en: string) => tFallback(locale, key, zh, en);
  switch ((platform || '').toLowerCase()) {
    case 'windows':
      return 'Windows Service (SCM)';
    case 'darwin':
      return 'macOS LaunchDaemon';
    case 'linux':
      return 'Linux systemd';
    default:
      return t('proxy.service.platformUnknown', '当前平台', 'Current Platform');
  }
}

function parseExcludeProcesses(raw: string): string[] {
  return Array.from(
    new Set(
      raw
        .split(/[,;\n]/)
        .map((item) => item.trim())
        .filter(Boolean),
    ),
  );
}

export function LocalProxySettingsTab({
  locale,
  api = ProxyApi,
  syncedSettings,
  onStatusMutated,
  onSettingsSaved,
}: LocalProxySettingsTabProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [status, setStatus] = useState<ProxyRuntimeStatus | null>(null);
  const [serviceStatus, setServiceStatus] = useState<CoreServiceStatus | null>(null);
  const [form, setForm] = useState<LocalProxySettings>(() =>
    syncedSettings ? { ...DEFAULT_LOCAL_PROXY_SETTINGS, ...syncedSettings } : DEFAULT_LOCAL_PROXY_SETTINGS,
  );
  const [portInput, setPortInput] = useState<string>(() =>
    String(syncedSettings?.mixedPort ?? DEFAULT_LOCAL_PROXY_SETTINGS.mixedPort),
  );
  const [mtuInput, setMtuInput] = useState<string>(() =>
    String(syncedSettings?.tunMtu ?? DEFAULT_LOCAL_PROXY_SETTINGS.tunMtu),
  );
  const [excludeProcessesInput, setExcludeProcessesInput] = useState<string>(() =>
    (syncedSettings?.tunExcludeProcesses ?? []).join(', '),
  );
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [clearingCache, setClearingCache] = useState(false);
  const [warmingCache, setWarmingCache] = useState(false);
  const [serviceBusy, setServiceBusy] = useState<'install' | 'restart' | 'uninstall' | null>(null);
  const [downloadProgress, setDownloadProgress] = useState<KernelDownloadProgress | null>(null);
  const [feedback, setFeedback] = useState<{ tone: 'success' | 'danger' | 'info'; message: string } | null>(
    null,
  );

  const [importOpen, setImportOpen] = useState(false);
  const [importPath, setImportPath] = useState('');
  const [importing, setImporting] = useState(false);
  const [importError, setImportError] = useState('');

  const loadAll = useCallback(async () => {
    try {
      const [st, cfg, svc] = await Promise.all([
        api.getStatus(),
        api.getSettings(),
        api.getCoreServiceStatus
          ? api.getCoreServiceStatus().catch(() => null as CoreServiceStatus | null)
          : Promise.resolve(null as CoreServiceStatus | null),
      ]);
      const merged = { ...DEFAULT_LOCAL_PROXY_SETTINGS, ...cfg };
      setStatus(st);
      if (svc) setServiceStatus(svc);
      setForm(merged);
      setPortInput(String(merged.mixedPort));
      setMtuInput(String(merged.tunMtu || DEFAULT_LOCAL_PROXY_SETTINGS.tunMtu));
      setExcludeProcessesInput((merged.tunExcludeProcesses ?? []).join(', '));
      setDirty(false);
    } catch (err) {
      setFeedback({
        tone: 'danger',
        message: err instanceof Error ? err.message : String(err),
      });
    }
  }, [api]);

  useEffect(() => {
    let active = true;
    void loadAll();
    const unsubs: (() => void)[] = [];
    if (api.subscribeStatus) {
      unsubs.push(
        api.subscribeStatus((next) => {
          if (active) setStatus(next);
        }),
      );
    }
    if (api.subscribeKernelProgress) {
      unsubs.push(
        api.subscribeKernelProgress((p) => {
          if (active) setDownloadProgress(p.active ? p : null);
        }),
      );
    }
    return () => {
      active = false;
      for (const u of unsubs) u();
    };
  }, [api, loadAll]);

  useEffect(() => {
    if (!syncedSettings || dirty) return;
    setForm((prev) => {
      const next: LocalProxySettings = { ...DEFAULT_LOCAL_PROXY_SETTINGS, ...syncedSettings };
      if (JSON.stringify(prev) === JSON.stringify(next)) {
        return prev;
      }
      setPortInput(String(next.mixedPort));
      setMtuInput(String(next.tunMtu || DEFAULT_LOCAL_PROXY_SETTINGS.tunMtu));
      setExcludeProcessesInput((next.tunExcludeProcesses ?? []).join(', '));
      return next;
    });
  }, [syncedSettings, dirty]);

  const updateField = <K extends keyof LocalProxySettings>(
    key: K,
    value: LocalProxySettings[K],
  ) => {
    setForm((prev) => ({ ...prev, [key]: value }));
    setDirty(true);
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    const rawPort = portInput.trim();
    const port = rawPort === '' ? Number.NaN : Number(rawPort);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      setFeedback({
        tone: 'danger',
        message: t('proxy.settings.invalidPort', 'Mixed 端口必须是 1 - 65535 之间的整数', 'Mixed port must be an integer between 1 and 65535'),
      });
      return;
    }
    const rawMtu = mtuInput.trim();
    const mtu = rawMtu === '' ? DEFAULT_LOCAL_PROXY_SETTINGS.tunMtu : Number(rawMtu);
    if (!Number.isInteger(mtu) || (mtu !== 0 && (mtu < 1280 || mtu > 65535))) {
      setFeedback({
        tone: 'danger',
        message: t('proxy.settings.invalidTunMtu', 'TUN MTU 必须是 1280 - 65535 之间的整数', 'TUN MTU must be an integer between 1280 and 65535'),
      });
      return;
    }
    const cleanIface = form.tunInterfaceName.trim();
    if (cleanIface && (/\s/.test(cleanIface) || cleanIface.length > 32)) {
      setFeedback({
        tone: 'danger',
        message: t('proxy.settings.invalidTunInterface', 'TUN 网卡名称不能包含空格且不超过 32 个字符', 'TUN interface name cannot contain spaces and must be <= 32 characters'),
      });
      return;
    }
    const cleanAddr = form.tunAddress.trim() || DEFAULT_LOCAL_PROXY_SETTINGS.tunAddress;
    if (!cleanAddr.includes('/')) {
      setFeedback({
        tone: 'danger',
        message: t('proxy.settings.invalidTunAddress', 'TUN 地址必须是合法的 CIDR 网段（例如 172.19.0.1/30）', 'TUN address must be a valid CIDR prefix (e.g. 172.19.0.1/30)'),
      });
      return;
    }
    setSaving(true);
    setFeedback(null);
    try {
      const liveSettings = await api.getSettings().catch(() => null);
      const latestActiveSourceKind =
        liveSettings?.activeSourceKind ??
        syncedSettings?.activeSourceKind ??
        status?.activeSourceKind ??
        form.activeSourceKind;
      const latestActiveProfileId =
        liveSettings?.activeProfileId ??
        syncedSettings?.activeProfileId ??
        status?.activeProfileId ??
        form.activeProfileId;

      const saved = await api.saveSettings({
        ...form,
        mixedHost: form.mixedHost.trim() || '127.0.0.1',
        mixedPort: port,
        mirrorUrl: form.mirrorUrl.trim(),
        customBinPath: form.customBinPath.trim(),
        bypassList: form.bypassList.trim(),
        tunMtu: mtu,
        tunInterfaceName: cleanIface,
        tunAddress: cleanAddr,
        tunExcludeProcesses: parseExcludeProcesses(excludeProcessesInput),
        activeSourceKind: latestActiveSourceKind,
        activeProfileId: latestActiveProfileId,
      });
      const mergedSaved = { ...DEFAULT_LOCAL_PROXY_SETTINGS, ...saved };
      setForm(mergedSaved);
      setPortInput(String(mergedSaved.mixedPort));
      setMtuInput(String(mergedSaved.tunMtu || DEFAULT_LOCAL_PROXY_SETTINGS.tunMtu));
      setExcludeProcessesInput((mergedSaved.tunExcludeProcesses ?? []).join(', '));
      setDirty(false);
      await onSettingsSaved?.(mergedSaved);
      const nextStatus = await api.getStatus();
      setStatus(nextStatus);
      onStatusMutated?.(nextStatus);
      setFeedback({
        tone: 'success',
        message: t('proxy.settings.savedOk', '本机代理与内核配置已保存。', 'Local proxy and kernel settings saved.'),
      });
    } catch (err) {
      setFeedback({
        tone: 'danger',
        message: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSaving(false);
    }
  };

  const handleDownloadKernel = async () => {
    setFeedback(null);
    setDownloadProgress({
      active: true,
      downloadedBytes: 0,
      totalBytes: 0,
      percent: 5,
      stage: 'downloading',
    });
    try {
      const nextStatus = await api.downloadKernel({
        mirrorUrl: form.mirrorUrl.trim() || undefined,
        onProgress: (p) => setDownloadProgress(p.active ? p : null),
      });
      setStatus(nextStatus);
      setDownloadProgress(null);
      onStatusMutated?.(nextStatus);
      setFeedback({
        tone: 'success',
        message: t(
          'proxy.settings.downloadOk',
          '托管 sing-box 内核已安装并通过 SHA-256 校验。',
          'Managed sing-box kernel installed and SHA-256 verified.',
        ),
      });
    } catch (err) {
      setDownloadProgress(null);
      setFeedback({
        tone: 'danger',
        message: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleCancelDownload = async () => {
    try {
      await api.cancelKernelDownload();
    } finally {
      setDownloadProgress(null);
    }
  };

  const handleImportBinarySubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const clean = importPath.trim();
    if (!clean) {
      setImportError(t('proxy.kernel.pathRequired', '请输入本地 sing-box 可执行文件路径', 'Enter local sing-box binary path'));
      return;
    }
    setImporting(true);
    setImportError('');
    try {
      const nextStatus = await api.importLocalKernel(clean);
      setStatus(nextStatus);
      onStatusMutated?.(nextStatus);
      setImportOpen(false);
      setImportPath('');
      setFeedback({
        tone: 'success',
        message: t('proxy.settings.importOk', '本地 sing-box 内核已验证并导入。', 'Local sing-box binary verified and imported.'),
      });
    } catch (err) {
      setImportError(err instanceof Error ? err.message : String(err));
    } finally {
      setImporting(false);
    }
  };

  const handleClearCache = async () => {
    setClearingCache(true);
    setFeedback(null);
    try {
      await api.clearKernelCache();
      const nextStatus = await api.getStatus().catch(() => null);
      if (nextStatus) {
        setStatus(nextStatus);
        onStatusMutated?.(nextStatus);
      }
      setFeedback({
        tone: 'info',
        message: t('proxy.settings.cacheCleared', '已清理 sing-box 规则集与 cache.db 缓存。', 'Cleared sing-box rule-set and cache.db cache.'),
      });
    } catch (err) {
      setFeedback({
        tone: 'danger',
        message: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setClearingCache(false);
    }
  };

  const formatServiceError = (err: unknown): string => {
    const code = getProxyErrorCode(err);
    if (code === 'elevation_canceled') {
      return t(
        'proxy.service.errElevationCanceled',
        '已取消系统权限授权，核心服务未安装。',
        'System privilege elevation was canceled; Core Service was not installed.',
      );
    }
    if (code === 'service_binary_not_found') {
      return t(
        'proxy.service.errBinaryNotFound',
        '未找到 routehelm-service 可执行文件，请检查安装目录下的 bin 子目录。',
        'routehelm-service binary was not found. Check the bundled bin directory.',
      );
    }
    if (code === 'unsupported_platform') {
      return t(
        'proxy.service.errUnsupported',
        '当前平台暂不支持核心服务安装。',
        'Core Service installation is not supported on this platform.',
      );
    }
    return err instanceof Error ? err.message : String(err);
  };

  const handleCoreServiceAction = async (action: 'install' | 'restart' | 'uninstall') => {
    setServiceBusy(action);
    setFeedback(null);
    try {
      const nextSvc =
        action === 'install'
          ? await api.installCoreService()
          : action === 'restart'
            ? await api.restartCoreService()
            : await api.uninstallCoreService();
      setServiceStatus(nextSvc);
      const nextStatus = await api.getStatus().catch(() => null);
      if (nextStatus) {
        setStatus(nextStatus);
        onStatusMutated?.(nextStatus);
      }
      setFeedback({
        tone: 'success',
        message:
          action === 'install'
            ? t('proxy.service.installOk', 'RouteHelm 核心服务已安装并启动。', 'RouteHelm Core Service installed and started.')
            : action === 'restart'
              ? t('proxy.service.restartOk', 'RouteHelm 核心服务已重启。', 'RouteHelm Core Service restarted.')
              : t('proxy.service.uninstallOk', 'RouteHelm 核心服务已卸载。', 'RouteHelm Core Service uninstalled.'),
      });
    } catch (err) {
      setFeedback({
        tone: 'danger',
        message: formatServiceError(err),
      });
    } finally {
      setServiceBusy(null);
    }
  };

  const handleWarmupRuleSetCache = async () => {
    setWarmingCache(true);
    setFeedback(null);
    try {
      const updated = await api.warmupRuleSetCache();
      const nextStatus = await api.getStatus().catch(() => null);
      if (nextStatus) {
        setStatus(nextStatus);
        onStatusMutated?.(nextStatus);
      }
      setFeedback({
        tone: 'success',
        message: t(
          'proxy.settings.warmupCacheOk',
          '规则集本地缓存预热完成（新增/刷新 {{count}} 项）。',
          'Rule-set local cache warmup completed ({{count}} updated).',
          { count: updated },
        ),
      });
    } catch (err) {
      setFeedback({
        tone: 'danger',
        message: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setWarmingCache(false);
    }
  };

  const kernelPath = status?.kernelPath || '';
  const kernelPathAscii = isPureAscii(kernelPath);
  const kernelInstalled = Boolean(status?.kernelInstalled);
  const normalizedVer = normalizeKernelVersion(status?.kernelVersion);
  const shaShort = (status?.kernelSha256 ?? '').trim().slice(0, 12);
  const kernelBadgeLabel = [normalizedVer, shaShort ? `SHA-256 ${shaShort}` : '']
    .filter(Boolean)
    .join(' | ');
  const svcSupported = serviceStatus ? serviceStatus.supported : true;
  const svcInstalled = Boolean(serviceStatus?.installed ?? status?.serviceInstalled);
  const svcRunning = Boolean(serviceStatus?.running ?? status?.serviceRunning);
  const svcNeedsUpgrade = Boolean(serviceStatus?.needsUpgrade);
  const svcVersion = normalizeKernelVersion(serviceStatus?.version || status?.serviceVersion);
  const svcPath = serviceStatus?.serviceBinary || serviceStatus?.binaryPath || '';
  const svcPathAscii = isPureAscii(svcPath);
  const cachedRuleSets = status?.cachedRuleSets ?? 0;

  return (
    <div
      className="flex min-w-0 flex-col gap-4"
      data-testid="local-proxy-settings-tab"
    >
      <form
        onSubmit={(e) => void handleSave(e)}
        className="flex min-w-0 flex-col gap-4"
      >
      {feedback && (
        <Alert
          variant={feedback.tone === 'danger' ? 'danger' : feedback.tone === 'success' ? 'success' : 'info'}
          data-testid="local-proxy-settings-feedback"
        >
          <AlertDescription>{feedback.message}</AlertDescription>
        </Alert>
      )}

      {/* Card 1: Managed sing-box Kernel Manager */}
      <Card data-testid="local-proxy-kernel-card">
        <CardHeader>
          <div className="flex min-w-0 flex-col gap-0.5">
            <CardTitle className="flex flex-wrap items-center gap-2">
              <CpuIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
              <span>{t('proxy.settings.kernelCardTitle', '托管 sing-box 内核管理', 'Managed sing-box Kernel Manager')}</span>
              <Badge variant={kernelInstalled ? 'success' : 'warning'} data-testid="kernel-source-badge">
                {sourceBadgeLabel(status?.kernelSource ?? 'missing', locale)}
              </Badge>
              {kernelInstalled && kernelBadgeLabel && (
                <Badge variant="success" data-testid="kernel-sha256-badge">
                  <CheckCircle2Icon className="h-3 w-3" />
                  <span className="mono">{safeMonoAscii(kernelBadgeLabel)}</span>
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              {t(
                'proxy.settings.kernelCardDesc',
                '同一托管内核同时服务于本机代理 Sidecar、订阅配置预检（sing-box check）及实盘吞吐测速。',
                'Unified managed binary powering the Local Proxy Sidecar, subscription check gate, and protocol throughput speedtests.',
              )}
            </CardDescription>
          </div>
          <CardAction>
            {downloadProgress && downloadProgress.active ? (
              <Button
                size="sm"
                variant="danger"
                data-testid="settings-kernel-cancel-btn"
                onClick={() => void handleCancelDownload()}
              >
                <XIcon className="h-3.5 w-3.5" />
                <span>{t('proxy.common.cancel', '取消下载', 'Cancel')}</span>
              </Button>
            ) : (
              <Button
                size="sm"
                variant="primary"
                data-testid="settings-kernel-download-btn"
                onClick={() => void handleDownloadKernel()}
              >
                <DownloadIcon className="h-3.5 w-3.5" />
                <span>
                  {kernelInstalled
                    ? t('proxy.settings.updateKernel', '下载 / 更新内核', 'Download / Update')
                    : t('proxy.settings.installKernel', '一键下载内核', 'Download Kernel')}
                </span>
              </Button>
            )}
          </CardAction>
        </CardHeader>

        <CardContent className="flex flex-col gap-3">
          {/* Resolved Path (CJK-safe rendering) */}
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12px]">
            <span className="text-[var(--rh-text-muted)]">
              {t('proxy.settings.kernelPathLabel', '当前解析路径', 'Resolved Binary Path')}
            </span>
            <span
              data-testid="settings-kernel-path-display"
              className={
                kernelPath && kernelPathAscii
                  ? 'mono break-all text-[var(--rh-text-primary)]'
                  : 'break-all text-[var(--rh-text-primary)]'
              }
            >
              {kernelPath
                ? kernelPathAscii
                  ? safeMonoAscii(kernelPath)
                  : kernelPath
                : t('proxy.settings.kernelNotFound', '未检测到可用二进制', 'No binary detected')}
            </span>
          </div>

          {/* Download Progress Bar */}
          {downloadProgress && downloadProgress.active && (
            <div className="flex flex-col gap-1.5" data-testid="settings-kernel-progress">
              <div className="flex items-center justify-between text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>
                  {t('proxy.kernel.downloading', '正在下载并验证 SHA-256 校验和...', 'Downloading and verifying SHA-256...')}
                </span>
                <span className="mono">
                  {downloadProgress.percent}%
                  {downloadProgress.totalBytes > 0
                    ? ` (${formatBytesAscii(downloadProgress.downloadedBytes)} / ${formatBytesAscii(downloadProgress.totalBytes)})`
                    : ''}
                </span>
              </div>
              <Progress value={downloadProgress.percent} aria-label="Managed kernel download progress" />
            </div>
          )}

          {/* Mirror Prefix & Custom Binary Path */}
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-mirror-url"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.mirrorUrl', 'GitHub 下载镜像前缀（可选）', 'GitHub Download Mirror Prefix (optional)')}
              </label>
              <Input
                id="local-proxy-mirror-url"
                value={form.mirrorUrl}
                onChange={(e) => updateField('mirrorUrl', e.target.value)}
                placeholder="https://ghproxy.example.com/"
                aria-label={t('proxy.settings.mirrorUrl', 'GitHub 下载镜像前缀', 'GitHub Download Mirror Prefix')}
                data-testid="settings-mirror-url-input"
              />
            </div>

            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-custom-bin"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.customBinPath', '自定义 sing-box 路径（可选）', 'Custom sing-box Binary Path (optional)')}
              </label>
              <div className="flex items-center gap-1.5">
                <Input
                  id="local-proxy-custom-bin"
                  value={form.customBinPath}
                  onChange={(e) => updateField('customBinPath', e.target.value)}
                  placeholder="C:/tools/sing-box.exe"
                  aria-label={t('proxy.settings.customBinPath', '自定义 sing-box 路径', 'Custom sing-box Binary Path')}
                  data-testid="settings-custom-bin-input"
                  className="flex-1"
                />
                {api.pickLocalFile && (
                  <Button
                    size="default"
                    variant="default"
                    onClick={async () => {
                      try {
                        const picked = await api.pickLocalFile?.({
                          title: t('proxy.kernel.pickBinary', '选择 sing-box 二进制', 'Select sing-box binary'),
                        });
                        if (picked) updateField('customBinPath', picked);
                      } catch (err) {
                        setFeedback({
                          tone: 'danger',
                          message: err instanceof Error ? err.message : String(err),
                        });
                      }
                    }}
                  >
                    <FolderOpenIcon className="h-3.5 w-3.5" />
                  </Button>
                )}
              </div>
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
            <Button
              size="sm"
              variant="default"
              data-testid="settings-import-local-kernel-btn"
              onClick={() => setImportOpen(true)}
            >
              <UploadIcon className="h-3.5 w-3.5" />
              <span>{t('proxy.settings.importLocalBinary', '导入本地二进制', 'Import Local Binary')}</span>
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={clearingCache}
              data-testid="settings-clear-cache-btn"
              onClick={() => void handleClearCache()}
            >
              {clearingCache ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Trash2Icon className="h-3.5 w-3.5" />
              )}
              <span>{t('proxy.settings.clearCache', '清理规则集缓存', 'Clear Rule-Set Cache')}</span>
            </Button>
          </div>
        </CardContent>
      </Card>

      {/* Card 2: Local Proxy Inbound, Bypass & Lifecycle Guard */}
      <Card data-testid="local-proxy-inbound-card">
        <CardHeader>
          <div className="flex min-w-0 flex-col gap-0.5">
            <CardTitle className="flex items-center gap-2">
              <SlidersHorizontalIcon className="h-4 w-4 shrink-0 text-[var(--rh-primary)]" />
              <span>{t('proxy.settings.inboundCardTitle', '本地代理入站、绕过与生命周期守护', 'Local Proxy Inbound, Bypass & Lifecycle Guard')}</span>
            </CardTitle>
            <CardDescription>
              {t(
                'proxy.settings.inboundCardDesc',
                '配置 Mixed (HTTP/SOCKS5) 监听地址、系统代理绕过列表与防断网守护行为。',
                'Configure Mixed (HTTP/SOCKS5) listener, system proxy bypass list, and crash-safe restoration guard.',
              )}
            </CardDescription>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-3.5">
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-mixed-host"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.mixedHost', 'Mixed 监听主机', 'Mixed Listen Host')}
              </label>
              <Input
                id="local-proxy-mixed-host"
                value={form.mixedHost}
                onChange={(e) => updateField('mixedHost', e.target.value)}
                placeholder="127.0.0.1"
                aria-label={t('proxy.settings.mixedHost', 'Mixed 监听主机', 'Mixed Listen Host')}
                data-testid="settings-mixed-host-input"
              />
            </div>

            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-mixed-port"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.mixedPort', 'Mixed 监听端口 (HTTP / SOCKS5)', 'Mixed Listen Port (HTTP / SOCKS5)')}
              </label>
              <Input
                id="local-proxy-mixed-port"
                type="number"
                min={1}
                max={65535}
                value={portInput}
                onChange={(e) => {
                  const raw = e.target.value;
                  setPortInput(raw);
                  setDirty(true);
                  const parsed = raw.trim() === '' ? Number.NaN : Number(raw);
                  if (Number.isInteger(parsed)) {
                    setForm((prev) => ({ ...prev, mixedPort: parsed }));
                  }
                }}
                aria-label={t('proxy.settings.mixedPort', 'Mixed 监听端口', 'Mixed Listen Port')}
                data-testid="settings-mixed-port-input"
              />
            </div>
          </div>

          <div className="flex flex-col gap-1">
            <label
              htmlFor="local-proxy-bypass-list"
              className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
            >
              {t('proxy.settings.bypassList', '系统代理绕过列表', 'System Proxy Bypass List')}
            </label>
            <Input
              id="local-proxy-bypass-list"
              value={form.bypassList}
              onChange={(e) => updateField('bypassList', e.target.value)}
              placeholder="localhost;127.*;10.*;172.16.*;192.168.*;[::1];<local>"
              aria-label={t('proxy.settings.bypassList', '系统代理绕过列表', 'System Proxy Bypass List')}
              data-testid="settings-bypass-list-input"
            />
            <span className="text-[11px] text-[var(--rh-text-muted)]">
              {t(
                'proxy.settings.bypassHint',
                '回环地址与局域网网段将始终强制合并保留，防止 WebView2 与本地服务自环。',
                'Loopback and private RFC1918 ranges are always preserved to prevent WebView2 and local service loops.',
              )}
            </span>
          </div>

          <div className="flex flex-col divide-y divide-[var(--rh-border-subtle)] rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3">
            <div className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <div className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('proxy.settings.allowLan', '允许局域网设备连接 (Allow LAN)', 'Allow LAN Connections')}
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t('proxy.settings.allowLanDesc', '开启后 Mixed 入站将监听 0.0.0.0 供同网段手机/主机接入。', 'Binds Mixed inbound to 0.0.0.0 for LAN devices.')}
                </div>
              </div>
              <Switch
                checked={form.allowLan}
                aria-label={t('proxy.settings.allowLan', '允许局域网设备连接', 'Allow LAN Connections')}
                data-testid="settings-allow-lan-switch"
                onCheckedChange={(checked) => updateField('allowLan', checked)}
              />
            </div>

            <div className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <div className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t(
                    'proxy.settings.autoRestore',
                    '启动软件时自动恢复上次代理状态',
                    'Auto-restore previous proxy state on startup',
                  )}
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t(
                    'proxy.settings.autoRestoreDesc',
                    '退出软件时始终先恢复系统代理再终止 Sidecar，强杀场景由独立守护进程兜底恢复。',
                    'System proxy is cleanly restored on exit, with an out-of-process guard recovering from abrupt termination.',
                  )}
                </div>
              </div>
              <Switch
                checked={form.autoRestore}
                aria-label={t('proxy.settings.autoRestore', '启动软件时自动恢复上次代理状态', 'Auto-restore proxy state')}
                data-testid="settings-auto-restore-switch"
                onCheckedChange={(checked) => updateField('autoRestore', checked)}
              />
            </div>
          </div>
        </CardContent>
      </Card>

      <Card data-testid="local-proxy-tun-card">
        <CardHeader>
          <div className="flex min-w-0 flex-col gap-0.5">
            <CardTitle className="flex flex-wrap items-center gap-2">
              <NetworkIcon className="h-4 w-4 shrink-0 text-[var(--rh-brand-text)]" />
              <span>
                {t(
                  'proxy.settings.tunCardTitle',
                  'TUN 模式与跨平台核心服务',
                  'TUN Mode & Cross-Platform Core Service',
                )}
              </span>
              <Badge
                variant={
                  !svcSupported
                    ? 'neutral'
                    : svcNeedsUpgrade
                      ? 'warning'
                      : svcRunning
                        ? 'success'
                        : svcInstalled
                          ? 'warning'
                          : 'neutral'
                }
                data-testid="settings-service-status-badge"
              >
                {!svcSupported
                  ? t('proxy.service.statusUnsupported', '不支持', 'Unsupported')
                  : svcNeedsUpgrade
                    ? t('proxy.service.statusNeedsUpgrade', '需升级', 'Upgrade Available')
                    : svcRunning
                      ? t('proxy.service.statusRunning', '已运行', 'Running')
                      : svcInstalled
                        ? t('proxy.service.statusStopped', '已安装未运行', 'Installed (Stopped)')
                        : t('proxy.service.statusNotInstalled', '未安装', 'Not Installed')}
              </Badge>
              {svcVersion && (
                <Badge variant="neutral" data-testid="settings-service-version-badge">
                  <span className="mono">{safeMonoAscii(svcVersion)}</span>
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              {t(
                'proxy.settings.tunCardDesc',
                '通过轻量核心服务免密接管全局与终端流量，并支持本地规则集预热实现亚秒级启动。',
                'Manage the lightweight privileged Core Service for transparent system tunneling and local rule-set cache warmup.',
              )}
            </CardDescription>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-3.5">
          <div
            className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-3"
            data-testid="settings-core-service-section"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 items-center gap-2 text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                <ServerIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-brand-text)]" />
                <span>{t('proxy.service.sectionTitle', '轻量核心服务', 'Core Service')}</span>
                <span className="mono text-[11.5px] font-normal text-[var(--rh-text-muted)]">
                  {safeMonoAscii(platformServiceLabel(serviceStatus?.platform, locale))}
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {!svcInstalled ? (
                  <Button
                    size="xs"
                    variant="primary"
                    disabled={!svcSupported || serviceBusy !== null}
                    data-testid="settings-service-install-btn"
                    onClick={() => void handleCoreServiceAction('install')}
                  >
                    {serviceBusy === 'install' ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <WrenchIcon className="h-3 w-3" />
                    )}
                    <span>{t('proxy.service.installBtn', '安装服务', 'Install Service')}</span>
                  </Button>
                ) : (
                  <>
                    {svcNeedsUpgrade && (
                      <Button
                        size="xs"
                        variant="primary"
                        disabled={serviceBusy !== null}
                        data-testid="settings-service-upgrade-btn"
                        onClick={() => void handleCoreServiceAction('install')}
                      >
                        {serviceBusy === 'install' ? (
                          <Loader2 className="h-3 w-3 animate-spin" />
                        ) : (
                          <DownloadIcon className="h-3 w-3" />
                        )}
                        <span>{t('proxy.service.upgradeBtn', '升级服务', 'Upgrade Service')}</span>
                      </Button>
                    )}
                    <Button
                      size="xs"
                      variant="default"
                      disabled={serviceBusy !== null}
                      data-testid="settings-service-restart-btn"
                      onClick={() => void handleCoreServiceAction('restart')}
                    >
                      <RefreshCwIcon
                        className={serviceBusy === 'restart' ? 'h-3 w-3 animate-spin' : 'h-3 w-3'}
                      />
                      <span>{t('proxy.service.restartBtn', '重启服务', 'Restart')}</span>
                    </Button>
                    <Button
                      size="xs"
                      variant="outline"
                      disabled={serviceBusy !== null}
                      data-testid="settings-service-uninstall-btn"
                      onClick={() => void handleCoreServiceAction('uninstall')}
                    >
                      {serviceBusy === 'uninstall' ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <Trash2Icon className="h-3 w-3" />
                      )}
                      <span>{t('proxy.service.uninstallBtn', '卸载服务', 'Uninstall')}</span>
                    </Button>
                  </>
                )}
              </div>
            </div>
            {svcPath && (
              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] pt-2 text-[11.5px]">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.service.binaryPathLabel', '服务二进制路径', 'Service Binary Path')}
                </span>
                <span
                  data-testid="settings-service-path-display"
                  className={
                    svcPathAscii
                      ? 'mono break-all text-[var(--rh-text-secondary)]'
                      : 'break-all text-[var(--rh-text-secondary)]'
                  }
                >
                  {svcPathAscii ? safeMonoAscii(svcPath) : svcPath}
                </span>
              </div>
            )}
          </div>

          <div className="flex flex-col divide-y divide-[var(--rh-border-subtle)] rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3">
            <div className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <div className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('proxy.settings.tunMode', '启用 TUN 虚拟网卡模式', 'Enable TUN Virtual Interface Mode')}
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t(
                    'proxy.settings.tunModeDesc',
                    '通过系统虚拟网卡透明代理全局应用与终端 CLI 流量，自动保留防自环直连。',
                    'Transparently routes all desktop and CLI traffic through a virtual TUN interface while keeping Anti-Loop Direct bypasses.',
                  )}
                </div>
              </div>
              <Switch
                checked={form.tunMode === 'enabled'}
                aria-label={t('proxy.settings.tunMode', '启用 TUN 虚拟网卡模式', 'Enable TUN Virtual Interface Mode')}
                data-testid="settings-tun-mode-switch"
                onCheckedChange={(checked) => updateField('tunMode', checked ? 'enabled' : 'disabled')}
              />
            </div>

            <div className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <div className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('proxy.settings.tunServiceMode', '优先使用轻量核心服务运行 TUN', 'Prefer Core Service for TUN Mode')}
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t(
                    'proxy.settings.tunServiceModeDesc',
                    '主界面保持普通用户权限运行，仅由 routehelm-service 提权守护 sing-box 进程。',
                    'Keeps the desktop UI unprivileged while delegating sing-box TUN lifecycle to routehelm-service.',
                  )}
                </div>
              </div>
              <Switch
                checked={form.tunServiceMode}
                aria-label={t('proxy.settings.tunServiceMode', '优先使用轻量核心服务运行 TUN', 'Prefer Core Service for TUN Mode')}
                data-testid="settings-tun-service-mode-switch"
                onCheckedChange={(checked) => updateField('tunServiceMode', checked)}
              />
            </div>

            <div className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <div className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('proxy.settings.tunAutoRoute', '自动配置系统路由 (Auto Route)', 'Auto Route')}
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t(
                    'proxy.settings.tunAutoRouteDesc',
                    '启动 TUN 时自动接管默认路由表，停止时自动清理恢复。',
                    'Automatically manages system default routes when TUN starts and restores them on stop.',
                  )}
                </div>
              </div>
              <Switch
                checked={form.tunAutoRoute}
                aria-label={t('proxy.settings.tunAutoRoute', '自动配置系统路由', 'Auto Route')}
                data-testid="settings-tun-autoroute-switch"
                onCheckedChange={(checked) => updateField('tunAutoRoute', checked)}
              />
            </div>

            <div className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <div className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('proxy.settings.tunStrictRoute', '严格路由 (Strict Route)', 'Strict Route')}
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t(
                    'proxy.settings.tunStrictRouteDesc',
                    '默认关闭；开启可加强防 DNS/路由泄露，但可能增加 Windows 切网卡耗时。',
                    'Off by default; enforces stricter route isolation but may increase Windows adapter switch latency.',
                  )}
                </div>
              </div>
              <Switch
                checked={form.tunStrictRoute}
                aria-label={t('proxy.settings.tunStrictRoute', '严格路由', 'Strict Route')}
                data-testid="settings-tun-strict-route-switch"
                onCheckedChange={(checked) => updateField('tunStrictRoute', checked)}
              />
            </div>

            <div className="flex items-center justify-between gap-3 py-2.5">
              <div className="min-w-0">
                <div className="text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  {t('proxy.settings.tunEnableIpv6', '启用 TUN IPv6 地址栈', 'Enable IPv6 on TUN Interface')}
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t(
                    'proxy.settings.tunEnableIpv6Desc',
                    '默认关闭；仅在本地网络与节点均完整支持 IPv6 时建议开启。',
                    'Off by default; enable only if both your local ISP and proxy nodes support IPv6.',
                  )}
                </div>
              </div>
              <Switch
                checked={form.tunEnableIpv6}
                aria-label={t('proxy.settings.tunEnableIpv6', '启用 TUN IPv6 地址栈', 'Enable IPv6 on TUN Interface')}
                data-testid="settings-tun-ipv6-switch"
                onCheckedChange={(checked) => updateField('tunEnableIpv6', checked)}
              />
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-tun-stack"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.tunStack', 'TUN 协议栈', 'TUN Stack')}
              </label>
              <Select
                value={form.tunStack}
                onValueChange={(val) => {
                  if (val === 'mixed' || val === 'system' || val === 'gvisor') {
                    updateField('tunStack', val as ProxyTunStack);
                  }
                }}
              >
                <SelectTrigger
                  id="local-proxy-tun-stack"
                  aria-label={t('proxy.settings.tunStack', 'TUN 协议栈', 'TUN Stack')}
                  data-testid="settings-tun-stack-select"
                >
                  <SelectValue>
                    {form.tunStack === 'mixed'
                      ? t('proxy.settings.tunStackMixed', 'Mixed（推荐）', 'Mixed (Recommended)')
                      : form.tunStack === 'system'
                        ? 'System'
                        : 'gVisor'}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="mixed" data-testid="settings-tun-stack-opt-mixed">
                    {t('proxy.settings.tunStackMixed', 'Mixed（推荐）', 'Mixed (Recommended)')}
                  </SelectItem>
                  <SelectItem value="system" data-testid="settings-tun-stack-opt-system">
                    System
                  </SelectItem>
                  <SelectItem value="gvisor" data-testid="settings-tun-stack-opt-gvisor">
                    gVisor
                  </SelectItem>
                </SelectPopup>
              </Select>
            </div>

            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-tun-mtu"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.tunMtu', 'TUN MTU（默认 9000）', 'TUN MTU (default 9000)')}
              </label>
              <Input
                id="local-proxy-tun-mtu"
                type="number"
                min={1280}
                max={65535}
                value={mtuInput}
                onChange={(e) => {
                  const raw = e.target.value;
                  setMtuInput(raw);
                  setDirty(true);
                  const parsed = raw.trim() === '' ? Number.NaN : Number(raw);
                  if (Number.isInteger(parsed)) {
                    setForm((prev) => ({ ...prev, tunMtu: parsed }));
                  }
                }}
                aria-label={t('proxy.settings.tunMtu', 'TUN MTU', 'TUN MTU')}
                data-testid="settings-tun-mtu-input"
              />
            </div>

            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-tun-interface"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.tunInterfaceName', '虚拟网卡名称（留空自动）', 'TUN Interface Name (blank for auto)')}
              </label>
              <Input
                id="local-proxy-tun-interface"
                value={form.tunInterfaceName}
                onChange={(e) => updateField('tunInterfaceName', e.target.value)}
                placeholder="RouteHelmTun / utun / rhtun0"
                aria-label={t('proxy.settings.tunInterfaceName', '虚拟网卡名称', 'TUN Interface Name')}
                data-testid="settings-tun-interface-input"
              />
            </div>

            <div className="flex flex-col gap-1">
              <label
                htmlFor="local-proxy-tun-address"
                className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
              >
                {t('proxy.settings.tunAddress', 'TUN 地址段 (CIDR)', 'TUN Address (CIDR)')}
              </label>
              <Input
                id="local-proxy-tun-address"
                value={form.tunAddress}
                onChange={(e) => updateField('tunAddress', e.target.value)}
                placeholder="172.19.0.1/30"
                aria-label={t('proxy.settings.tunAddress', 'TUN 地址段', 'TUN Address')}
                data-testid="settings-tun-address-input"
              />
            </div>
          </div>

          <div className="flex flex-col gap-1">
            <label
              htmlFor="local-proxy-tun-exclude-processes"
              className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
            >
              {t('proxy.settings.tunExcludeProcesses', '排除进程列表（逗号分隔）', 'Excluded Processes (comma-separated)')}
            </label>
            <Input
              id="local-proxy-tun-exclude-processes"
              value={excludeProcessesInput}
              onChange={(e) => {
                setExcludeProcessesInput(e.target.value);
                updateField('tunExcludeProcesses', parseExcludeProcesses(e.target.value));
              }}
              placeholder="steam.exe, discord.exe"
              aria-label={t('proxy.settings.tunExcludeProcesses', '排除进程列表', 'Excluded Processes')}
              data-testid="settings-tun-exclude-processes-input"
            />
            <span className="text-[11px] text-[var(--rh-text-muted)]">
              {t(
                'proxy.settings.tunExcludeProcessesHint',
                'routehelm 与 routehelm-service 将始终自动排除直连，防止代理回环。',
                'routehelm and routehelm-service are always auto-excluded to prevent routing loops.',
              )}
            </span>
          </div>

          <div
            className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2.5"
            data-testid="settings-ruleset-cache-section"
          >
            <div className="flex min-w-0 flex-col gap-0.5">
              <div className="flex items-center gap-2 text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                <ZapIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-brand-text)]" />
                <span>{t('proxy.settings.ruleSetCacheTitle', '规则集本地缓存加速', 'Local Rule-Set Cache Acceleration')}</span>
                <Badge variant="neutral" data-testid="settings-cached-rulesets-badge">
                  <span className="mono">{safeMonoAscii(`${cachedRuleSets} .srs`)}</span>
                </Badge>
              </div>
              <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                {t(
                  'proxy.settings.ruleSetCacheDesc',
                  '预拉取远程 .srs 规则集至本地缓存，减少 TUN 与代理启动等待时间。',
                  'Pre-fetch remote .srs rule-sets locally for faster TUN and proxy startups.',
                )}
              </div>
            </div>
            <Button
              size="xs"
              variant="default"
              disabled={warmingCache}
              data-testid="settings-warmup-cache-btn"
              onClick={() => void handleWarmupRuleSetCache()}
            >
              {warmingCache ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <ZapIcon className="h-3 w-3" />
              )}
              <span>{t('proxy.settings.warmupCacheBtn', '立即预热缓存', 'Warmup Cache Now')}</span>
            </Button>
          </div>
        </CardContent>
      </Card>

      <div className="flex items-center justify-end gap-2 pt-1">
        {dirty && (
          <Badge variant="warning" data-testid="local-proxy-dirty-badge">
            {t('proxy.settings.unsavedChanges', '有未保存的更改', 'Unsaved changes')}
          </Badge>
        )}
        <Button
          type="submit"
          size="default"
          variant="primary"
          disabled={saving || !dirty}
          data-testid="settings-proxy-save-btn"
        >
          {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <SaveIcon className="h-3.5 w-3.5" />}
          <span>{t('proxy.settings.saveBtn', '保存代理与内核设置', 'Save Proxy Settings')}</span>
        </Button>
      </div>
      </form>

      {/* Dialog: Import Local sing-box Binary */}
      <Dialog open={importOpen} onOpenChange={setImportOpen}>
        <DialogPopup
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="settings-import-kernel-dialog"
        >
          <DialogHeader>
            <DialogTitle>
              {t('proxy.kernel.importDialogTitle', '导入本地 sing-box 内核二进制', 'Import Local sing-box Binary')}
            </DialogTitle>
            <DialogDescription>
              {t(
                'proxy.kernel.importDialogDesc',
                '选择已下载的 sing-box 可执行文件，导入前将校验版本并计算 SHA-256。',
                'Select a downloaded sing-box executable. Version and SHA-256 are verified before import.',
              )}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleImportBinarySubmit(e)}>
            <div className="flex flex-col gap-3 px-4 py-3">
              <div className="flex flex-col gap-1">
                <label
                  htmlFor="local-proxy-import-kernel-path"
                  className="text-[12px] font-medium text-[var(--rh-text-secondary)]"
                >
                  {t('proxy.kernel.pathLabel', '本地 sing-box 二进制路径', 'Local sing-box Binary Path')}
                </label>
                <div className="flex items-center gap-2">
                  <Input
                    id="local-proxy-import-kernel-path"
                    value={importPath}
                    onChange={(e) => setImportPath(e.target.value)}
                    placeholder="C:/Downloads/sing-box.exe"
                    data-testid="settings-import-kernel-path-input"
                    className="flex-1"
                  />
                  {api.pickLocalFile && (
                    <Button
                      size="default"
                      variant="default"
                      onClick={async () => {
                        setImportError('');
                        try {
                          const picked = await api.pickLocalFile?.({
                            title: t('proxy.kernel.pickBinary', '选择 sing-box 二进制', 'Select sing-box binary'),
                          });
                          if (picked) setImportPath(picked);
                        } catch (err) {
                          setImportError(err instanceof Error ? err.message : String(err));
                        }
                      }}
                    >
                      <FolderOpenIcon className="h-3.5 w-3.5" />
                    </Button>
                  )}
                </div>
              </div>
              {importError && <div className="text-[12px] text-[var(--rh-danger)]">{importError}</div>}
            </div>
            <DialogFooter>
              <Button size="sm" variant="outline" onClick={() => setImportOpen(false)}>
                {t('proxy.common.cancel', '取消', 'Cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={importing}
                data-testid="settings-import-kernel-confirm-btn"
              >
                {importing && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                <span>{t('proxy.kernel.confirmImport', '校验并导入', 'Verify & Import')}</span>
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>
    </div>
  );
}
