import {
  CheckCircle2Icon,
  CpuIcon,
  DownloadIcon,
  FolderOpenIcon,
  Loader2,
  SaveIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  UploadIcon,
  XIcon,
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
  Switch,
} from '@/components/ui';
import { standaloneProxyApi } from '@/lib/proxy-standalone';
import {
  DEFAULT_LOCAL_PROXY_SETTINGS,
  formatBytesAscii,
  isPureAscii,
  normalizeKernelVersion,
  safeMonoAscii,
  tFallback,
  type KernelDownloadProgress,
  type LocalProxySettings,
  type ProxyApiBridge,
  type ProxyRuntimeStatus,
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

export function LocalProxySettingsTab({
  locale,
  api = standaloneProxyApi,
  syncedSettings,
  onStatusMutated,
  onSettingsSaved,
}: LocalProxySettingsTabProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [status, setStatus] = useState<ProxyRuntimeStatus | null>(null);
  const [form, setForm] = useState<LocalProxySettings>(() =>
    syncedSettings ? { ...DEFAULT_LOCAL_PROXY_SETTINGS, ...syncedSettings } : DEFAULT_LOCAL_PROXY_SETTINGS,
  );
  const [portInput, setPortInput] = useState<string>(() =>
    String(syncedSettings?.mixedPort ?? DEFAULT_LOCAL_PROXY_SETTINGS.mixedPort),
  );
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [clearingCache, setClearingCache] = useState(false);
  const [downloadProgress, setDownloadProgress] = useState<KernelDownloadProgress | null>(null);
  const [feedback, setFeedback] = useState<{ tone: 'success' | 'danger' | 'info'; message: string } | null>(
    null,
  );

  // Import local binary dialog
  const [importOpen, setImportOpen] = useState(false);
  const [importPath, setImportPath] = useState('');
  const [importing, setImporting] = useState(false);
  const [importError, setImportError] = useState('');

  const loadAll = useCallback(async () => {
    try {
      const [st, cfg] = await Promise.all([api.getStatus(), api.getSettings()]);
      setStatus(st);
      setForm(cfg);
      setPortInput(String(cfg.mixedPort));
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

  // Keep form synced with live settings whenever user has no uncommitted local edits
  useEffect(() => {
    if (!syncedSettings || dirty) return;
    setForm((prev) => {
      const next: LocalProxySettings = { ...DEFAULT_LOCAL_PROXY_SETTINGS, ...syncedSettings };
      if (JSON.stringify(prev) === JSON.stringify(next)) {
        return prev;
      }
      setPortInput(String(next.mixedPort));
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
    setSaving(true);
    setFeedback(null);
    try {
      // Always merge latest activeSourceKind & activeProfileId from live settings/status so
      // saving port/bypass never overwrites a profile selected in ProxyWorkbench, tray, or Agent.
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
        activeSourceKind: latestActiveSourceKind,
        activeProfileId: latestActiveProfileId,
      });
      setForm(saved);
      setPortInput(String(saved.mixedPort));
      setDirty(false);
      await onSettingsSaved?.(saved);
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

  const kernelPath = status?.kernelPath || '';
  const kernelPathAscii = isPureAscii(kernelPath);
  const kernelInstalled = Boolean(status?.kernelInstalled);
  const normalizedVer = normalizeKernelVersion(status?.kernelVersion);
  const shaShort = (status?.kernelSha256 ?? '').trim().slice(0, 12);
  const kernelBadgeLabel = [normalizedVer, shaShort ? `SHA-256 ${shaShort}` : '']
    .filter(Boolean)
    .join(' | ');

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

            <div className="flex items-center justify-between gap-3 py-2.5 opacity-70">
              <div className="min-w-0">
                <div className="flex items-center gap-2 text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                  <span>{t('proxy.settings.tunReserved', 'TUN 虚拟网卡（二期预留）', 'TUN Virtual Interface (Phase 2 Reserved)')}</span>
                  <Badge variant="neutral">
                    <ShieldCheckIcon className="h-3 w-3" />
                    <span>{t('proxy.settings.phase2', '即将推出', 'Reserved')}</span>
                  </Badge>
                </div>
                <div className="text-[11.5px] text-[var(--rh-text-muted)]">
                  {t(
                    'proxy.settings.tunReservedDesc',
                    '当前阶段采用零管理员权限 Mixed 系统代理 + JobObject 隔离，无需提权服务。',
                    'Current phase uses zero-elevation Mixed system proxy + JobObject isolation.',
                  )}
                </div>
              </div>
              <Switch
                checked={false}
                disabled
                aria-label={t('proxy.settings.tunReserved', 'TUN 虚拟网卡（二期预留）', 'TUN Virtual Interface (Reserved)')}
                data-testid="settings-tun-reserved-switch"
              />
            </div>
          </div>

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
        </CardContent>
      </Card>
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
