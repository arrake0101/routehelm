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
  HitlCard,
  Input,
  Progress,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import {
  I18nApi,
  type BackupSnapshotInfo,
  type UpdaterStatus,
} from '@/lib/bridge';
import { renderRefundTicketHeader, translate, type LocaleInfo } from '@/lib/i18n';
import type { Settings } from '@/lib/settings-schema';

export interface GeneralI18nTabProps {
  settings: Settings;
  locales: LocaleInfo[];
  effectiveLocale: string;
  updaterStatus?: UpdaterStatus;
  snapshots?: BackupSnapshotInfo[];
  updaterBusy?: boolean;
  onLowRiskPatch: (ops: Array<{ path: string; value: unknown }>) => void;
  onHighRiskPatch: (ops: Array<{ path: string; value: unknown }>) => void;
  onLocalesReloaded: (locales: LocaleInfo[]) => void;
  onCheckUpdates?: () => void;
  onDownloadUpdate?: () => void;
  onCancelDownload?: () => void;
  onSkipVersion?: (version?: string) => void;
  onToggleInstallOnQuit?: (enabled: boolean) => void;
  onRestartAndUpdate?: () => void;
  onCancelWait?: () => void;
  onCreateSnapshot?: () => void;
  onRollbackSnapshot?: (snapshotId: string) => void;
}

function formatBytesMB(bytes: number): string {
  if (!bytes || bytes <= 0) return '0.0 MB';
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function GeneralI18nTab({
  settings,
  locales,
  effectiveLocale,
  updaterStatus,
  snapshots = [],
  updaterBusy = false,
  onLowRiskPatch,
  onHighRiskPatch,
  onLocalesReloaded,
  onCheckUpdates,
  onDownloadUpdate,
  onCancelDownload,
  onSkipVersion,
  onToggleInstallOnQuit,
  onRestartAndUpdate,
  onCancelWait,
  onCreateSnapshot,
  onRollbackSnapshot,
}: GeneralI18nTabProps): React.ReactElement {
  const t = (k: string) => translate(effectiveLocale, k);
  const [mirrorDraft, setMirrorDraft] = useState(settings.updater.mirrorUrl ?? '');
  const [customProxyDraft, setCustomProxyDraft] = useState(settings.updater.customProxyUrl ?? '');

  useEffect(() => {
    setMirrorDraft(settings.updater.mirrorUrl ?? '');
  }, [settings.updater.mirrorUrl]);

  useEffect(() => {
    setCustomProxyDraft(settings.updater.customProxyUrl ?? '');
  }, [settings.updater.customProxyUrl]);

  const refundPreview = renderRefundTicketHeader(
    settings.export.refundTicketLocale,
    'jp-tokyo-01',
    'packet loss > 35%',
  );

  const curVer = updaterStatus?.currentVersion || '1.0.0';
  const latestVer = updaterStatus?.latestVersion || '';
  const st = updaterStatus?.state || 'idle';
  const isChecking = st === 'checking';
  const isDownloading = st === 'downloading' || st === 'verifying';
  const isStaged = Boolean(updaterStatus?.verified && updaterStatus?.stagedPath);
  const hasNewVersion = Boolean(updaterStatus?.updateAvailable && !updaterStatus?.skipped && latestVer);
  const isVerifyFail = updaterStatus?.verifyStatus === 'fail';

  const statusText = (() => {
    if (st === 'checking') return t('core.updater.checking');
    if (st === 'downloading') return t('core.updater.statusDownloading');
    if (st === 'verifying') return t('core.updater.statusVerifying');
    if (st === 'waiting_guard') return t('core.updater.statusWaitingGuard');
    if (isStaged) return t('core.updater.statusStaged');
    if (updaterStatus?.skipped) return t('core.updater.statusSkipped');
    if (st === 'error' || isVerifyFail) return t('core.updater.statusError');
    if (hasNewVersion) return t('core.updater.statusAvailable');
    return t('core.updater.statusUpToDate');
  })();

  const statusBadgeVariant: 'neutral' | 'primary' | 'success' | 'warning' | 'danger' =
    isVerifyFail || st === 'error'
      ? 'danger'
      : isStaged
        ? 'success'
        : hasNewVersion || st === 'waiting_guard'
          ? 'warning'
          : 'neutral';

  const verifyBadgeVariant: 'neutral' | 'success' | 'danger' =
    updaterStatus?.verifyStatus === 'pass'
      ? 'success'
      : updaterStatus?.verifyStatus === 'fail'
        ? 'danger'
        : 'neutral';

  const verifyBadgeText =
    updaterStatus?.verifyStatus === 'pass'
      ? t('core.updater.verifyBadgePass')
      : updaterStatus?.verifyStatus === 'fail'
        ? t('core.updater.verifyBadgeFail')
        : t('core.updater.verifyBadgeIdle');

  return (
    <div className="flex flex-col gap-3 p-4" data-testid="general-i18n-tab">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-col gap-0.5">
          <h2 className="m-0 text-[13.5px] font-semibold text-[var(--rh-text-primary)]">
            {t('core.updater.sectionTitle')}
          </h2>
          <div className="flex flex-wrap items-center gap-1.5 text-[11.5px] text-[var(--rh-text-muted)]">
            <span>{t('core.updater.lastChecked')}:</span>
            <span className="mono" data-testid="updater-last-checked">
              {updaterStatus?.lastCheckedAt ? updaterStatus.lastCheckedAt : 'never'}
            </span>
          </div>
        </div>

        <Button
          size="sm"
          variant="default"
          disabled={updaterBusy || isChecking}
          aria-label={t('core.updater.checkNow')}
          data-testid="updater-check-now-btn"
          onClick={() => onCheckUpdates?.()}
        >
          {isChecking ? t('core.updater.checking') : t('core.updater.checkNow')}
        </Button>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.i18n.uiLocale')}</CardTitle>
          <Button
            size="xs"
            variant="outline"
            aria-label={t('core.i18n.reloadExternal')}
            onClick={async () => {
              const next = await I18nApi.reloadExternal();
              onLocalesReloaded(next);
            }}
          >
            {t('core.i18n.reloadExternal')}
          </Button>
        </CardHeader>
        <CardContent className="rh-grid-3">
          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.i18n.uiLocale')}</span>
            <Select
              value={settings.ui.locale}
              onValueChange={(val) => val && onLowRiskPatch([{ path: 'ui.locale', value: val }])}
            >
              <SelectTrigger aria-label={t('core.i18n.uiLocale')} data-testid="ui-locale-select">
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="zh-CN">zh-CN (简体中文)</SelectItem>
                <SelectItem value="en-US">en-US (English)</SelectItem>
                <SelectItem value="auto">auto</SelectItem>
                {locales
                  .filter((l) => !l.builtIn && l.valid)
                  .map((l) => (
                    <SelectItem key={l.code} value={l.code}>
                      {l.code} ({l.coverage.toFixed(0)}%)
                    </SelectItem>
                  ))}
              </SelectPopup>
            </Select>
          </label>

          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.agent.replyLanguage')}</span>
            <Select
              value={settings.agent.replyLanguage}
              onValueChange={(val) =>
                val && onLowRiskPatch([{ path: 'agent.replyLanguage', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.agent.replyLanguage')}>
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="follow-prompt">follow-prompt</SelectItem>
                <SelectItem value="follow-ui">follow-ui</SelectItem>
                <SelectItem value="zh-CN">zh-CN</SelectItem>
                <SelectItem value="en-US">en-US</SelectItem>
              </SelectPopup>
            </Select>
          </label>

          <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
            <span>{t('core.i18n.refundLocale')}</span>
            <Select
              value={settings.export.refundTicketLocale}
              onValueChange={(val) =>
                val && onLowRiskPatch([{ path: 'export.refundTicketLocale', value: val }])
              }
            >
              <SelectTrigger aria-label={t('core.i18n.refundLocale')} data-testid="refund-locale-select">
                <SelectValue />
              </SelectTrigger>
              <SelectPopup>
                <SelectItem value="en-US">en-US</SelectItem>
                <SelectItem value="zh-CN">zh-CN</SelectItem>
              </SelectPopup>
            </Select>
          </label>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('core.i18n.refundPreviewTitle')}</CardTitle>
          <Badge variant="primary" className="mono">
            export.refundTicketLocale={settings.export.refundTicketLocale}
          </Badge>
        </CardHeader>
        <CardContent>
          <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2 text-[12px] text-[var(--rh-text-primary)]">
            {refundPreview}
          </div>
        </CardContent>
      </Card>

      <Card data-testid="updater-policy-card">
        <CardHeader>
          <div className="flex flex-wrap items-center gap-2">
            <CardTitle>{t('core.updater.policyTitle')}</CardTitle>
            <Badge variant="warning">{t('core.updater.hitlBadge')}</Badge>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {latestVer && (
              <Badge variant="neutral" className="mono" data-testid="updater-version-badge">
                v{curVer.replace(/^v/i, '')} -&gt; {latestVer}
                {updaterStatus?.assetSize ? ` (${formatBytesMB(updaterStatus.assetSize)})` : ''}
              </Badge>
            )}
            <Badge variant={statusBadgeVariant} data-testid="updater-status-badge">
              {statusText}
            </Badge>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="rh-grid-3">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('core.updater.checkInterval')}</span>
              <Select
                value={settings.updater.checkInterval}
                onValueChange={(val) =>
                  val && onHighRiskPatch([{ path: 'updater.checkInterval', value: val }])
                }
              >
                <SelectTrigger aria-label={t('core.updater.checkInterval')} data-testid="updater-interval-select">
                  <SelectValue />
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="daily">daily</SelectItem>
                  <SelectItem value="weekly">weekly</SelectItem>
                  <SelectItem value="startup">startup</SelectItem>
                  <SelectItem value="manual">manual</SelectItem>
                </SelectPopup>
              </Select>
            </label>

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('core.updater.downloadPolicy')}</span>
              <Select
                value={settings.updater.downloadPolicy}
                onValueChange={(val) =>
                  val && onHighRiskPatch([{ path: 'updater.downloadPolicy', value: val }])
                }
              >
                <SelectTrigger aria-label={t('core.updater.downloadPolicy')} data-testid="updater-policy-select">
                  <SelectValue />
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="notify-only">notify-only</SelectItem>
                  <SelectItem value="auto-download">auto-download</SelectItem>
                </SelectPopup>
              </Select>
            </label>

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('core.updater.channel')}</span>
              <Select
                value={settings.updater.channel}
                onValueChange={(val) => val && onHighRiskPatch([{ path: 'updater.channel', value: val }])}
              >
                <SelectTrigger aria-label={t('core.updater.channel')} data-testid="updater-channel-select">
                  <SelectValue />
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="stable">stable</SelectItem>
                  <SelectItem value="beta">beta</SelectItem>
                </SelectPopup>
              </Select>
            </label>
          </div>

          <div className="rh-grid-3 items-end">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('core.updater.proxyMode')}</span>
              <Select
                value={settings.updater.proxyMode}
                onValueChange={(val) =>
                  val && onHighRiskPatch([{ path: 'updater.proxyMode', value: val }])
                }
              >
                <SelectTrigger aria-label={t('core.updater.proxyMode')} data-testid="updater-proxy-mode-select">
                  <SelectValue />
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="system">system</SelectItem>
                  <SelectItem value="direct">direct</SelectItem>
                  <SelectItem value="custom">custom</SelectItem>
                </SelectPopup>
              </Select>
            </label>

            <div className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('core.updater.mirrorUrl')}</span>
              <div className="flex items-center gap-1.5">
                <Input
                  value={mirrorDraft}
                  onChange={(e) => setMirrorDraft(e.target.value)}
                  placeholder="https://mirror.example.com/releases"
                  aria-label={t('core.updater.mirrorUrl')}
                  data-testid="updater-mirror-input"
                  className="mono text-[11.5px]"
                />
                <Button
                  size="xs"
                  variant="outline"
                  aria-label={t('core.updater.applyMirror')}
                  data-testid="updater-apply-mirror-btn"
                  onClick={() =>
                    onHighRiskPatch([{ path: 'updater.mirrorUrl', value: mirrorDraft.trim() }])
                  }
                >
                  {t('core.updater.applyMirror')}
                </Button>
              </div>
            </div>

            <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('core.updater.autoBackupConfig')}
              </span>
              <Switch
                checked={settings.updater.autoBackupConfig}
                aria-label={t('core.updater.autoBackupConfig')}
                data-risk-tier="high"
                data-testid="updater-autobackup-switch"
                onCheckedChange={(checked) =>
                  onHighRiskPatch([{ path: 'updater.autoBackupConfig', value: checked }])
                }
              />
            </div>
          </div>

          {settings.updater.proxyMode === 'custom' && (
            <div className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('core.updater.customProxyUrl')}</span>
              <div className="flex items-center gap-1.5">
                <Input
                  value={customProxyDraft}
                  onChange={(e) => setCustomProxyDraft(e.target.value)}
                  placeholder="socks5://127.0.0.1:1080"
                  aria-label={t('core.updater.customProxyUrl')}
                  data-testid="updater-custom-proxy-input"
                  className="mono text-[11.5px]"
                />
                <Button
                  size="xs"
                  variant="outline"
                  aria-label={t('core.updater.applyCustomProxy')}
                  data-testid="updater-apply-custom-proxy-btn"
                  onClick={() =>
                    onHighRiskPatch([{ path: 'updater.customProxyUrl', value: customProxyDraft.trim() }])
                  }
                >
                  {t('core.updater.applyCustomProxy')}
                </Button>
              </div>
            </div>
          )}

          {updaterStatus?.changelog && (
            <div
              className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5"
              data-testid="updater-changelog"
            >
              <div className="mb-1 text-[11.5px] font-semibold text-[var(--rh-text-secondary)]">
                {t('core.updater.changelogTitle')}
              </div>
              <div className="whitespace-pre-wrap text-[12px] text-[var(--rh-text-primary)]">
                {updaterStatus.changelog}
              </div>
            </div>
          )}

          {isDownloading && (
            <div className="flex flex-col gap-1.5" data-testid="updater-progress-box">
              <div className="flex items-center justify-between text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{statusText}</span>
                <span className="mono">
                  {Math.round(updaterStatus?.progressPercent ?? 0)}% ({formatBytesMB(updaterStatus?.downloadedBytes ?? 0)} / {formatBytesMB(updaterStatus?.totalBytes ?? 0)})
                </span>
              </div>
              <Progress
                value={updaterStatus?.progressPercent ?? 0}
                max={100}
                aria-label={t('core.updater.statusDownloading')}
              />
            </div>
          )}

          {(updaterStatus?.lastError || isVerifyFail) && (
            <Alert variant="danger" data-testid="updater-error-alert">
              <div>
                <AlertTitle>{t('core.updater.statusError')}</AlertTitle>
                <AlertDescription>{updaterStatus?.lastError || t('core.updater.verifyBadgeFail')}</AlertDescription>
              </div>
            </Alert>
          )}

          <HitlCard tone="warning" className="flex flex-col gap-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong className="text-[12.5px] text-[var(--rh-text-primary)]">
                {t('core.updater.guardTitle')}
              </strong>
              <Badge variant={verifyBadgeVariant} data-testid="updater-verify-badge">
                {verifyBadgeText}
              </Badge>
            </div>

            <div className="flex flex-wrap items-center justify-end gap-2">
              {hasNewVersion && !isStaged && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={updaterBusy || isDownloading}
                  aria-label={t('core.updater.skipVersionBtn')}
                  data-testid="updater-skip-btn"
                  onClick={() => onSkipVersion?.(latestVer)}
                >
                  {t('core.updater.skipVersionBtn')}
                </Button>
              )}

              {hasNewVersion && !isStaged && !isDownloading && (
                <Button
                  size="sm"
                  variant="default"
                  disabled={updaterBusy}
                  aria-label={t('core.updater.downloadBtn')}
                  data-testid="updater-download-btn"
                  onClick={() => onDownloadUpdate?.()}
                >
                  {t('core.updater.downloadBtn')}
                </Button>
              )}

              {isDownloading && (
                <Button
                  size="sm"
                  variant="danger"
                  aria-label={t('core.updater.cancelBtn')}
                  data-testid="updater-cancel-download-btn"
                  onClick={() => onCancelDownload?.()}
                >
                  {t('core.updater.cancelBtn')}
                </Button>
              )}

              {(hasNewVersion || isStaged) && (
                <Button
                  size="sm"
                  variant={settings.updater.installOnQuit ? 'primary' : 'outline'}
                  disabled={updaterBusy}
                  aria-label={t('core.updater.installOnQuitBtn')}
                  data-testid="updater-install-on-quit-btn"
                  onClick={() => onToggleInstallOnQuit?.(!settings.updater.installOnQuit)}
                >
                  {settings.updater.installOnQuit
                    ? t('core.updater.installOnQuitActive')
                    : t('core.updater.installOnQuitBtn')}
                </Button>
              )}

              {st === 'waiting_guard' && (
                <Button
                  size="sm"
                  variant="outline"
                  aria-label={t('core.updater.guardCancelWaitBtn')}
                  data-testid="updater-cancel-wait-btn"
                  onClick={() => onCancelWait?.()}
                >
                  {t('core.updater.guardCancelWaitBtn')}
                </Button>
              )}

              <Button
                size="sm"
                variant="default"
                disabled={!isStaged || updaterBusy}
                aria-label={t('core.updater.restartUpdateBtn')}
                data-testid="updater-restart-btn"
                onClick={() => onRestartAndUpdate?.()}
              >
                {t('core.updater.restartUpdateBtn')}
              </Button>
            </div>
          </HitlCard>
        </CardContent>
      </Card>

      <Card data-testid="updater-snapshots-card">
        <CardHeader>
          <CardTitle>{t('core.updater.snapshotsTitle')}</CardTitle>
          <Button
            size="xs"
            variant="outline"
            disabled={updaterBusy}
            aria-label={t('core.updater.createSnapshotBtn')}
            data-testid="updater-create-snapshot-btn"
            onClick={() => onCreateSnapshot?.()}
          >
            {t('core.updater.createSnapshotBtn')}
          </Button>
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          {snapshots.length === 0 ? (
            <div className="text-[12px] text-[var(--rh-text-muted)]" data-testid="updater-no-snapshots">
              {t('core.updater.noSnapshots')}
            </div>
          ) : (
            snapshots.map((snap) => (
              <div
                key={snap.id}
                data-testid={`snapshot-row-${snap.id}`}
                className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2"
              >
                <div className="flex flex-col gap-0.5">
                  <span className="mono text-[12px] font-medium text-[var(--rh-text-primary)]">
                    {snap.id}
                  </span>
                  <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                    {snap.version} · {snap.createdAt}
                  </span>
                </div>
                <Button
                  size="xs"
                  variant="outline"
                  disabled={updaterBusy}
                  aria-label={`${t('core.updater.rollbackBtn')} ${snap.id}`}
                  data-testid={`snapshot-rollback-${snap.id}`}
                  onClick={() => onRollbackSnapshot?.(snap.id)}
                >
                  {t('core.updater.rollbackBtn')}
                </Button>
              </div>
            ))
          )}
        </CardContent>
      </Card>
    </div>
  );
}
