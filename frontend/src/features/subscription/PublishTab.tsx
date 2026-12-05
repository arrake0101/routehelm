import {
  ActivityIcon,
  CheckCircle2Icon,
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  EyeIcon,
  Loader2,
  PlayIcon,
  PlusIcon,
  QrCodeIcon,
  RefreshCwIcon,
  SaveIcon,
  ServerIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  Trash2Icon,
  UploadCloudIcon,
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
  CardHeader,
  CardTitle,
  CodeBlock,
  ConfirmDialog,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { SubscriptionsApi, type HostRecord } from '@/lib/bridge';
import { resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import {
  OFFICIAL_ROUTING_PROFILE_ID,
  TARGET_FORMATS,
  type CompilePreviewResult,
  type ProfileConnectivityResult,
  type PublishAction,
  type PublishHostProbeResult,
  type PublishLog,
  type PublishMode,
  type PublishResult,
  type RevealedPublishURL,
  type RoutingProfile,
  type SubscriptionProfile,
  type TargetFormat,
} from '@/lib/subscription-types';
import { localizeTierLabel, protocolDisplay } from './NodesPoolTab';

const HOST_NONE = '__none__';

export interface PublishTabProps {
  locale: string;
  profiles: SubscriptionProfile[];
  routingProfiles: RoutingProfile[];
  hosts: HostRecord[];
  strictNodeCount?: number;
  publishLogs: PublishLog[];
  loading?: boolean;
  onSaveProfile: (profile: SubscriptionProfile) => Promise<SubscriptionProfile>;
  onDeleteProfile: (id: string) => Promise<void>;
  onPreviewCompile: (profileId: string) => Promise<CompilePreviewResult>;
  onTestConnectivity?: (profileId: string) => Promise<ProfileConnectivityResult>;
  onPublishSubscription: (profileId: string) => Promise<PublishResult>;
  onInitPublishHost: (hostId: string, confirmed: boolean) => Promise<PublishHostProbeResult>;
  onRotatePublishToken: (profileId: string) => Promise<PublishResult>;
  onRevokeSubscription: (profileId: string) => Promise<PublishResult>;
  onExportLocal: (profileId: string) => Promise<PublishResult>;
  onRevealPublishURL: (profileId: string) => Promise<RevealedPublishURL>;
}

async function copyTextSafe(text: string): Promise<void> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // ignore clipboard errors in restricted contexts
    }
  }
}

function localizeFormat(locale: string, fmt: TargetFormat): string {
  switch (fmt) {
    case 'singbox_mobile':
      return translate(locale, 'sub.format.singboxMobile');
    case 'singbox_desktop':
      return translate(locale, 'sub.format.singboxDesktop');
    case 'clash_mihomo':
      return translate(locale, 'sub.format.clashMihomo');
    case 'uri_list':
      return translate(locale, 'sub.format.uriList');
  }
}

function fileExtensionForFormat(fmt: TargetFormat): string {
  if (fmt === 'uri_list') return 'txt';
  if (fmt === 'clash_mihomo') return 'yaml';
  return 'json';
}

function localizePublishMode(locale: string, mode: PublishMode): string {
  return mode === 'local_export'
    ? translate(locale, 'sub.publish.modeLocalExport')
    : translate(locale, 'sub.publish.modeSftpStatic');
}

function localizePublishAction(locale: string, action: PublishAction): string {
  switch (action) {
    case 'publish':
      return translate(locale, 'sub.publish.actionPublish');
    case 'rotate':
      return translate(locale, 'sub.publish.actionRotate');
    case 'revoke':
      return translate(locale, 'sub.publish.actionRevoke');
    case 'local_export':
      return translate(locale, 'sub.publish.actionLocalExport');
  }
}

function cloneSubProfile(p: SubscriptionProfile): SubscriptionProfile {
  return JSON.parse(JSON.stringify(p)) as SubscriptionProfile;
}

function formatShortTime(iso?: string): string {
  if (!iso) return '--';
  return iso.replace('T', ' ').slice(0, 16);
}

export function PublishTab({
  locale,
  profiles,
  routingProfiles,
  hosts,
  strictNodeCount,
  publishLogs,
  loading = false,
  onSaveProfile,
  onDeleteProfile,
  onPreviewCompile,
  onTestConnectivity,
  onPublishSubscription,
  onInitPublishHost,
  onRotatePublishToken,
  onRevokeSubscription,
  onExportLocal,
  onRevealPublishURL,
}: PublishTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');

  const [selectedId, setSelectedId] = useState<string>(() => profiles[0]?.id ?? '');
  const [draftState, setDraft] = useState<SubscriptionProfile | null>(() =>
    profiles[0] ? cloneSubProfile(profiles[0]) : null,
  );
  const activeSourceProfile = profiles.find((p) => p.id === selectedId) ?? profiles[0] ?? null;
  const draft =
    draftState && profiles.some((p) => p.id === draftState.id)
      ? draftState
      : activeSourceProfile
        ? cloneSubProfile(activeSourceProfile)
        : null;
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  const [statusMsg, setStatusMsg] = useState('');

  const [preview, setPreview] = useState<CompilePreviewResult | null>(null);
  const [connectivity, setConnectivity] = useState<ProfileConnectivityResult | null>(null);
  const [revealed, setRevealed] = useState<RevealedPublishURL | null>(null);
  const [qrSvgDataUri, setQrSvgDataUri] = useState('');
  const [qrOpen, setQrOpen] = useState(false);
  const [copiedWhich, setCopiedWhich] = useState<'url' | 'singbox' | 'clash' | null>(null);

  // Confirm dialogs
  const [initHostProbe, setInitHostProbe] = useState<PublishHostProbeResult | null>(null);
  const [initHostDialogOpen, setInitHostDialogOpen] = useState(false);
  const [initHostError, setInitHostError] = useState('');

  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);
  const [rotateError, setRotateError] = useState('');

  const [revokeConfirmOpen, setRevokeConfirmOpen] = useState(false);
  const [revokeError, setRevokeError] = useState('');

  const [pendingDelete, setPendingDelete] = useState<SubscriptionProfile | null>(null);
  const [deleteError, setDeleteError] = useState('');

  // Wipe revealed URL on unmount
  useEffect(() => {
    return () => {
      setRevealed(null);
      setQrSvgDataUri('');
    };
  }, []);

  useEffect(() => {
    if (profiles.length === 0) {
      setSelectedId('');
      setDraft(null);
      return;
    }
    const found = profiles.find((p) => p.id === selectedId) ?? profiles[0];
    if (found && (!draftState || !profiles.some((p) => p.id === draftState.id) || found.id !== draftState.id)) {
      setSelectedId(found.id);
      setDraft(cloneSubProfile(found));
      setPreview(null);
      setRevealed(null);
      setQrSvgDataUri('');
      setQrOpen(false);
    }
  }, [profiles, selectedId, draftState]);

  // Offline SVG QR generation when QR panel is open and revealed URL is present
  useEffect(() => {
    let cancelled = false;
    const isClash = draft?.targetFormat === 'clash_mihomo';
    const clashFallback = revealed?.subscribeUrl
      ? `clash://install-config?url=${encodeURIComponent(revealed.subscribeUrl)}&name=${encodeURIComponent(draft?.name || 'RouteHelm')}`
      : '';
    const qrTarget = isClash
      ? revealed?.clashImportUrl || clashFallback || revealed?.subscribeUrl || ''
      : revealed?.singboxImportUrl || revealed?.subscribeUrl || '';
    if (!qrOpen || !qrTarget) {
      setQrSvgDataUri('');
      return;
    }
    void import('qrcode')
      .then((mod) => {
        const qr = mod.default ?? mod;
        return qr.toString(qrTarget, {
          type: 'svg',
          margin: 2,
          width: 176,
          errorCorrectionLevel: 'M',
          color: { dark: '#111827', light: '#ffffff' },
        });
      })
      .then((svg) => {
        if (!cancelled) {
          setQrSvgDataUri(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`);
        }
      })
      .catch(() => {
        if (!cancelled) setQrSvgDataUri('');
      });
    return () => {
      cancelled = true;
    };
  }, [qrOpen, revealed, draft?.targetFormat, draft?.name]);

  const selectProfile = (p: SubscriptionProfile) => {
    setSelectedId(p.id);
    setDraft(cloneSubProfile(p));
    setPreview(null);
    setConnectivity(null);
    setRevealed(null);
    setQrSvgDataUri('');
    setQrOpen(false);
    setErrorMsg('');
    setStatusMsg('');
  };

  const handleNewProfile = async () => {
    setBusyAction('new');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const slug = `profile-${Date.now().toString(36).slice(-4)}`;
      const created = await onSaveProfile({
        id: '',
        name: t('sub.publish.newProfileDefaultName'),
        targetFormat: 'singbox_mobile',
        routingProfileId: routingProfiles[0]?.id || OFFICIAL_ROUTING_PROFILE_ID,
        nodeFilter: { activeOnly: true, primaryPerHostOnly: true },
        strictGuard: true,
        publishMode: 'sftp_static',
        publishHostId: hosts[0]?.id || '',
        publicBaseUrl: 'https://sub.example.com',
        remoteDir: '/var/www/routehelm-sub',
        fileSlug: slug,
      });
      selectProfile(created);
      setStatusMsg(t('sub.publish.savedNotice'));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleSave = async (): Promise<SubscriptionProfile | null> => {
    if (!draft) return null;
    setBusyAction('save');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      setDraft(cloneSubProfile(saved));
      setSelectedId(saved.id);
      setRevealed(null);
      setStatusMsg(t('sub.publish.savedNotice'));
      return saved;
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
      return null;
    } finally {
      setBusyAction(null);
    }
  };

  const handlePreviewCompile = async () => {
    if (!draft) return;
    setBusyAction('preview');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      setDraft(cloneSubProfile(saved));
      const res = await onPreviewCompile(saved.id);
      setPreview(res);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleTestConnectivity = async () => {
    if (!draft) return;
    setBusyAction('connectivity');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      setDraft(cloneSubProfile(saved));
      const runner =
        onTestConnectivity ?? ((pid: string) => SubscriptionsApi.testProfileConnectivity(pid));
      const res = await runner(saved.id);
      setConnectivity(res);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handlePublishNow = async () => {
    if (!draft) return;
    setBusyAction('publish');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      const res = await onPublishSubscription(saved.id);
      setDraft(cloneSubProfile(res.profile));
      if (res.preview) setPreview(res.preview);
      setStatusMsg(res.verifyMessage || t('sub.publish.publishedNotice'));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleExportLocal = async () => {
    if (!draft) return;
    setBusyAction('export');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      const res = await onExportLocal(saved.id);
      setDraft(cloneSubProfile(res.profile));
      if (res.preview) setPreview(res.preview);
      setStatusMsg(res.verifyMessage || t('sub.publish.exportedNotice'));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const handleProbePublishHost = async () => {
    if (!draft?.publishHostId) return;
    setBusyAction('probe_host');
    setInitHostError('');
    setErrorMsg('');
    try {
      const probe = await onInitPublishHost(draft.publishHostId, false);
      setInitHostProbe(probe);
      setInitHostDialogOpen(true);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyAction(null);
    }
  };

  const confirmInitPublishHost = async () => {
    if (!draft?.publishHostId) return;
    setInitHostError('');
    try {
      const res = await onInitPublishHost(draft.publishHostId, true);
      setInitHostProbe(res);
      if (res.recommendedRemoteDir && !draft.remoteDir) {
        setDraft({ ...draft, remoteDir: res.recommendedRemoteDir });
      }
      setStatusMsg(res.summary);
      setInitHostDialogOpen(false);
    } catch (err) {
      setInitHostError(err instanceof Error ? err.message : String(err));
    }
  };

  const ensureRevealed = async (): Promise<RevealedPublishURL | null> => {
    if (!draft) return null;
    if (revealed) return revealed;
    setBusyAction('reveal');
    setErrorMsg('');
    try {
      const data = await onRevealPublishURL(draft.id);
      setRevealed(data);
      return data;
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
      return null;
    } finally {
      setBusyAction(null);
    }
  };

  const handleCopyUrl = async (kind: 'url' | 'singbox' | 'clash') => {
    const data = await ensureRevealed();
    if (!data) return;
    const clashUrl =
      data.clashImportUrl ||
      `clash://install-config?url=${encodeURIComponent(data.subscribeUrl)}&name=${encodeURIComponent(draft?.name || 'RouteHelm')}`;
    const value =
      kind === 'singbox'
        ? data.singboxImportUrl
        : kind === 'clash'
          ? clashUrl
          : data.subscribeUrl;
    await copyTextSafe(value);
    setCopiedWhich(kind);
    window.setTimeout(() => setCopiedWhich(null), 1600);
  };

  const handleToggleQr = async () => {
    if (qrOpen) {
      setQrOpen(false);
      return;
    }
    const data = await ensureRevealed();
    if (data) {
      setQrOpen(true);
    }
  };

  const confirmRotateToken = async () => {
    if (!draft) return;
    setRotateError('');
    try {
      const res = await onRotatePublishToken(draft.id);
      setDraft(cloneSubProfile(res.profile));
      setRevealed(null);
      setQrSvgDataUri('');
      setQrOpen(false);
      setStatusMsg(res.verifyMessage || t('sub.publish.rotatedNotice'));
      setRotateConfirmOpen(false);
    } catch (err) {
      setRotateError(err instanceof Error ? err.message : String(err));
    }
  };

  const confirmRevoke = async () => {
    if (!draft) return;
    setRevokeError('');
    try {
      const res = await onRevokeSubscription(draft.id);
      setDraft(cloneSubProfile(res.profile));
      setRevealed(null);
      setQrSvgDataUri('');
      setQrOpen(false);
      setStatusMsg(res.verifyMessage || t('sub.publish.revokedNotice'));
      setRevokeConfirmOpen(false);
    } catch (err) {
      setRevokeError(err instanceof Error ? err.message : String(err));
    }
  };

  const confirmDeleteProfile = async () => {
    if (!pendingDelete) return;
    setDeleteError('');
    try {
      await onDeleteProfile(pendingDelete.id);
      setPendingDelete(null);
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    }
  };

  const profileLogs = publishLogs.filter((l) => !draft || l.profileId === draft.id);
  const maskedUrl = draft
    ? `${(draft.publicBaseUrl || 'https://sub.example.com').replace(/\/$/, '')}/s/********/${draft.fileSlug}.${fileExtensionForFormat(draft.targetFormat)}`
    : '';
  const selectedRouting = routingProfiles.find((r) => r.id === draft?.routingProfileId);
  const selectedHost = hosts.find((h) => h.id === draft?.publishHostId);

  return (
    <div
      className="flex min-h-0 flex-1 gap-3 overflow-hidden"
      data-testid="sub-publish-tab"
    >
      {/* Left Multi-Profile Sidebar */}
      <aside className="flex w-[228px] shrink-0 flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
        <div className="flex items-center justify-between gap-1.5 border-b border-[var(--rh-border-subtle)] px-3 py-2.5">
          <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
            {t('sub.publish.profilesTitle')}
          </span>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            disabled={Boolean(busyAction)}
            aria-label={t('sub.publish.newProfileBtn')}
            title={t('sub.publish.newProfileBtn')}
            data-testid="sub-profile-new-btn"
            className="h-6 w-6"
            onClick={() => void handleNewProfile()}
          >
            <PlusIcon className="h-3.5 w-3.5" />
          </Button>
        </div>

        <ScrollArea className="min-h-0 flex-1 p-2">
          {loading ? (
            <div className="flex items-center justify-center py-8 text-[11.5px] text-[var(--rh-text-muted)]">
              <Loader2 className="h-4 w-4 animate-spin" />
            </div>
          ) : (
            <div className="flex flex-col gap-1">
              {profiles.map((p) => {
                const active = p.id === draft?.id;
                return (
                  <div
                    key={p.id}
                    data-testid={`sub-profile-item-${p.id}`}
                    className={`flex items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border px-2.5 py-2 transition-colors ${
                      active
                        ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)]'
                        : 'border-transparent hover:bg-[var(--rh-bg-subtle)]'
                    }`}
                  >
                    <button
                      type="button"
                      onClick={() => selectProfile(p)}
                      className="flex min-w-0 flex-1 cursor-pointer flex-col items-start gap-0.5 text-left"
                    >
                      <span className="w-full truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                        {p.name}
                      </span>
                      <div className="flex items-center gap-1">
                        <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                          {localizeFormat(locale, p.targetFormat)}
                        </Badge>
                        {p.lastPublishedAt && (
                          <span
                            className="h-1.5 w-1.5 rounded-full bg-[var(--rh-success)]"
                            title={t('sub.publish.liveBadge')}
                          />
                        )}
                      </div>
                    </button>

                    {profiles.length > 1 && (
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        aria-label={t('sub.publish.deleteProfileBtn')}
                        data-testid={`sub-profile-delete-${p.id}`}
                        className="h-6 w-6 shrink-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                        onClick={() => {
                          setDeleteError('');
                          setPendingDelete(p);
                        }}
                      >
                        <Trash2Icon className="h-3 w-3" />
                      </Button>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </ScrollArea>
      </aside>

      {/* Right Workbench: Config + Pre-Flight Compile + Delivery Card + History */}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
        {!draft ? (
          <div className="flex flex-1 items-center justify-center text-[12px] text-[var(--rh-text-muted)]">
            {t('sub.publish.selectPrompt')}
          </div>
        ) : (
          <>
            {/* Top Action Bar */}
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3.5 py-2.5">
              <div className="flex min-w-0 items-center gap-2">
                <span className="truncate text-[13px] font-semibold text-[var(--rh-text-primary)]">
                  {draft.name}
                </span>
                {(() => {
                  const locked = preview
                    ? Boolean(preview.strictLocked)
                    : typeof strictNodeCount === 'number'
                      ? strictNodeCount === 0
                      : false;
                  return (
                    <Badge variant={locked ? 'warning' : 'success'}>
                      {locked
                        ? t('sub.publish.strictLocked')
                        : t('sub.publish.strictPass')}
                    </Badge>
                  );
                })()}
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={Boolean(busyAction)}
                  data-testid="sub-profile-save-btn"
                  onClick={() => void handleSave()}
                >
                  {busyAction === 'save' ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <SaveIcon className="h-3 w-3" />
                  )}
                  {t('sub.common.save')}
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={Boolean(busyAction)}
                  data-testid="sub-preview-compile-btn"
                  onClick={() => void handlePreviewCompile()}
                >
                  {busyAction === 'preview' ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <PlayIcon className="h-3 w-3" />
                  )}
                  {t('sub.publish.previewBtn')}
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={Boolean(busyAction)}
                  data-testid="sub-test-connectivity-btn"
                  onClick={() => void handleTestConnectivity()}
                >
                  {busyAction === 'connectivity' ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <ActivityIcon className="h-3 w-3" />
                  )}
                  {t('sub.publish.testConnectivityBtn')}
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="primary"
                  disabled={Boolean(busyAction)}
                  data-testid="sub-publish-now-btn"
                  onClick={() => void handlePublishNow()}
                >
                  {busyAction === 'publish' ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <UploadCloudIcon className="h-3 w-3" />
                  )}
                  {t('sub.publish.publishBtn')}
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={Boolean(busyAction)}
                  data-testid="sub-export-local-btn"
                  onClick={() => void handleExportLocal()}
                >
                  {busyAction === 'export' ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <DownloadIcon className="h-3 w-3" />
                  )}
                  {t('sub.publish.exportLocalBtn')}
                </Button>
              </div>
            </div>

            <ScrollArea className="min-h-0 flex-1 p-3.5">
              <div className="flex flex-col gap-3.5">
                {errorMsg && (
                  <Alert variant="danger" data-testid="sub-publish-error">
                    <AlertDescription>{errorMsg}</AlertDescription>
                  </Alert>
                )}
                {statusMsg && (
                  <Alert variant="success" data-testid="sub-publish-status">
                    <AlertDescription>{statusMsg}</AlertDescription>
                  </Alert>
                )}

                {/* 1. Profile Configuration Card */}
                <Card>
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="text-[12.5px]">
                      {t('sub.publish.configCardTitle')}
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-3 px-3.5 pb-3.5">
                    <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
                      <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                        <span>{t('sub.publish.profileNameLabel')}</span>
                        <Input
                          aria-label={t('sub.publish.profileNameLabel')}
                          data-testid="sub-profile-name-input"
                          value={draft.name}
                          onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                          className="h-8 text-[12px]"
                        />
                      </label>

                      <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                        <span>{t('sub.publish.formatLabel')}</span>
                        <Select
                          value={draft.targetFormat}
                          onValueChange={(v) => {
                            if (!v) return;
                            setDraft({ ...draft, targetFormat: v as TargetFormat });
                            setRevealed(null);
                            setQrOpen(false);
                            setQrSvgDataUri('');
                          }}
                        >
                          <SelectTrigger
                            aria-label={t('sub.publish.formatLabel')}
                            data-testid="sub-profile-format-select"
                            className="h-8 text-[12px]"
                          >
                            <SelectValue>{localizeFormat(locale, draft.targetFormat)}</SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            {TARGET_FORMATS.map((fmt) => (
                              <SelectItem key={fmt} value={fmt}>
                                {localizeFormat(locale, fmt)}
                              </SelectItem>
                            ))}
                          </SelectPopup>
                        </Select>
                      </label>

                      <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                        <span>{t('sub.publish.routingLabel')}</span>
                        <Select
                          value={draft.routingProfileId}
                          onValueChange={(v) =>
                            v && setDraft({ ...draft, routingProfileId: v })
                          }
                        >
                          <SelectTrigger
                            aria-label={t('sub.publish.routingLabel')}
                            data-testid="sub-profile-routing-select"
                            className="h-8 text-[12px]"
                          >
                            <SelectValue>
                              {selectedRouting
                                ? isZh
                                  ? selectedRouting.name
                                  : selectedRouting.nameEn || selectedRouting.name
                                : draft.routingProfileId}
                            </SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            {routingProfiles.map((rp) => (
                              <SelectItem key={rp.id} value={rp.id}>
                                {isZh ? rp.name : rp.nameEn || rp.name}
                              </SelectItem>
                            ))}
                          </SelectPopup>
                        </Select>
                      </label>

                      <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                        <span>{t('sub.publish.fileSlugLabel')}</span>
                        <Input
                          aria-label={t('sub.publish.fileSlugLabel')}
                          data-testid="sub-profile-slug-input"
                          className="mono h-8 text-[12px]"
                          value={draft.fileSlug}
                          onChange={(e) => setDraft({ ...draft, fileSlug: e.target.value })}
                        />
                      </label>
                    </div>

                    {/* Filter & Safety Switches */}
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                        <div className="flex flex-col">
                          <span className="font-medium text-[var(--rh-text-primary)]">
                            {t('sub.publish.primaryPerHostLabel')}
                          </span>
                          <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                            {t('sub.publish.primaryPerHostHint')}
                          </span>
                        </div>
                        <Switch
                          checked={Boolean(draft.nodeFilter.primaryPerHostOnly)}
                          aria-label={t('sub.publish.primaryPerHostLabel')}
                          data-testid="sub-profile-primary-only"
                          onCheckedChange={(checked) =>
                            setDraft({
                              ...draft,
                              nodeFilter: { ...draft.nodeFilter, primaryPerHostOnly: checked },
                            })
                          }
                        />
                      </div>

                      <div
                        data-testid="sub-strict-policy-card"
                        className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]"
                      >
                        <div className="flex flex-col">
                          <span className="font-medium text-[var(--rh-text-primary)]">
                            {t('sub.publish.strictGuardLabel')}
                          </span>
                          <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                            {typeof strictNodeCount === 'number' && strictNodeCount > 0
                              ? t('sub.publish.strictReadyHint')
                              : t('sub.publish.strictGuardHint')}
                          </span>
                        </div>
                        <Badge
                          variant={
                            typeof strictNodeCount === 'number' && strictNodeCount === 0
                              ? 'warning'
                              : 'success'
                          }
                          className="shrink-0"
                        >
                          {typeof strictNodeCount === 'number' && strictNodeCount === 0
                            ? t('sub.publish.strictLocked')
                            : t('sub.publish.strictPass')}
                        </Badge>
                      </div>
                    </div>

                    {/* Publish Target Host & SFTP Settings */}
                    <div className="grid grid-cols-1 gap-2.5 border-t border-[var(--rh-border-subtle)] pt-3 sm:grid-cols-2 lg:grid-cols-4">
                      <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                        <span>{t('sub.publish.modeLabel')}</span>
                        <Select
                          value={draft.publishMode}
                          onValueChange={(v) =>
                            v && setDraft({ ...draft, publishMode: v as PublishMode })
                          }
                        >
                          <SelectTrigger
                            aria-label={t('sub.publish.modeLabel')}
                            data-testid="sub-profile-mode-select"
                            className="h-8 text-[12px]"
                          >
                            <SelectValue>{localizePublishMode(locale, draft.publishMode)}</SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            <SelectItem value="sftp_static">
                              {t('sub.publish.modeSftpStatic')}
                            </SelectItem>
                            <SelectItem value="local_export">
                              {t('sub.publish.modeLocalExport')}
                            </SelectItem>
                          </SelectPopup>
                        </Select>
                      </label>

                      {draft.publishMode === 'sftp_static' && (
                        <>
                          <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                            <span>{t('sub.publish.hostLabel')}</span>
                            <div className="flex items-center gap-1">
                              <div className="min-w-0 flex-1">
                                <Select
                                  value={draft.publishHostId || HOST_NONE}
                                  onValueChange={(v) =>
                                    v &&
                                    setDraft({
                                      ...draft,
                                      publishHostId: v === HOST_NONE ? '' : v,
                                    })
                                  }
                                >
                                  <SelectTrigger
                                    aria-label={t('sub.publish.hostLabel')}
                                    data-testid="sub-profile-host-select"
                                    className="h-8 text-[12px]"
                                  >
                                    <SelectValue>
                                      {selectedHost
                                        ? selectedHost.name
                                        : t('sub.publish.selectHostPlaceholder')}
                                    </SelectValue>
                                  </SelectTrigger>
                                  <SelectPopup>
                                    <SelectItem value={HOST_NONE}>
                                      {t('sub.publish.selectHostPlaceholder')}
                                    </SelectItem>
                                    {hosts.map((h) => (
                                      <SelectItem key={h.id} value={h.id}>
                                        {h.name}
                                      </SelectItem>
                                    ))}
                                  </SelectPopup>
                                </Select>
                              </div>
                              <Button
                                type="button"
                                size="xs"
                                variant="outline"
                                disabled={!draft.publishHostId || Boolean(busyAction)}
                                data-testid="sub-init-host-btn"
                                title={t('sub.publish.initHostBtn')}
                                className="h-8 shrink-0 px-2"
                                onClick={() => void handleProbePublishHost()}
                              >
                                {busyAction === 'probe_host' ? (
                                  <Loader2 className="h-3 w-3 animate-spin" />
                                ) : (
                                  <ServerIcon className="h-3 w-3" />
                                )}
                                <span>{t('sub.publish.initHostShort')}</span>
                              </Button>
                            </div>
                          </label>

                          <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                            <span>{t('sub.publish.publicBaseUrlLabel')}</span>
                            <Input
                              aria-label={t('sub.publish.publicBaseUrlLabel')}
                              data-testid="sub-profile-base-url"
                              className="mono h-8 text-[11.5px]"
                              placeholder="https://sub.example.com"
                              value={draft.publicBaseUrl ?? ''}
                              onChange={(e) =>
                                setDraft({ ...draft, publicBaseUrl: e.target.value })
                              }
                            />
                          </label>

                          <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                            <span>{t('sub.publish.remoteDirLabel')}</span>
                            <Input
                              aria-label={t('sub.publish.remoteDirLabel')}
                              data-testid="sub-profile-remote-dir"
                              className="mono h-8 text-[11.5px]"
                              placeholder="/var/www/routehelm-sub"
                              value={draft.remoteDir ?? ''}
                              onChange={(e) =>
                                setDraft({ ...draft, remoteDir: e.target.value })
                              }
                            />
                          </label>
                        </>
                      )}
                    </div>
                  </CardContent>
                </Card>

                {/* 2. Delivery Card (Masked URL + Copy + Offline SVG QR + Rotate + Revoke) */}
                {draft.publishMode === 'sftp_static' && (
                  <Card data-testid="sub-delivery-card">
                    <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                      <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                        <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                        <span>{t('sub.publish.deliveryCardTitle')}</span>
                        {draft.lastPublishedAt ? (
                          <Badge variant="success">{t('sub.publish.liveBadge')}</Badge>
                        ) : (
                          <Badge variant="neutral">{t('sub.publish.unpublishedBadge')}</Badge>
                        )}
                      </CardTitle>

                      <div className="flex flex-wrap items-center gap-1.5">
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          disabled={Boolean(busyAction)}
                          data-testid="sub-rotate-token-btn"
                          onClick={() => {
                            setRotateError('');
                            setRotateConfirmOpen(true);
                          }}
                        >
                          <RefreshCwIcon className="h-3 w-3" />
                          {t('sub.publish.rotateBtn')}
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="danger"
                          disabled={Boolean(busyAction) || !draft.lastPublishedAt}
                          data-testid="sub-revoke-btn"
                          onClick={() => {
                            setRevokeError('');
                            setRevokeConfirmOpen(true);
                          }}
                        >
                          <XCircleIcon className="h-3 w-3" />
                          {t('sub.publish.revokeBtn')}
                        </Button>
                      </div>
                    </CardHeader>
                    <CardContent className="flex flex-col gap-3 px-3.5 pb-3.5">
                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2">
                        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                            {t('sub.publish.maskedUrlLabel')}
                          </span>
                          <span
                            className="mono truncate text-[11.5px] text-[var(--rh-text-primary)]"
                            data-testid="sub-masked-url"
                          >
                            {stripCjkInMono(maskedUrl)}
                          </span>
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5">
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            disabled={Boolean(busyAction)}
                            data-testid="sub-copy-url-btn"
                            onClick={() => void handleCopyUrl('url')}
                          >
                            {copiedWhich === 'url' ? (
                              <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                            ) : (
                              <CopyIcon className="h-3 w-3" />
                            )}
                            {copiedWhich === 'url'
                              ? t('sub.publish.copiedBtn')
                              : t('sub.publish.copyHttpsBtn')}
                          </Button>
                          {draft.targetFormat === 'clash_mihomo' ? (
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              disabled={Boolean(busyAction)}
                              data-testid="sub-copy-clash-btn"
                              onClick={() => void handleCopyUrl('clash')}
                            >
                              {copiedWhich === 'clash' ? (
                                <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                              ) : (
                                <CopyIcon className="h-3 w-3" />
                              )}
                              {copiedWhich === 'clash'
                                ? t('sub.publish.copiedBtn')
                                : t('sub.publish.copyClashBtn')}
                            </Button>
                          ) : (
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              disabled={Boolean(busyAction)}
                              data-testid="sub-copy-singbox-btn"
                              onClick={() => void handleCopyUrl('singbox')}
                            >
                              {copiedWhich === 'singbox' ? (
                                <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                              ) : (
                                <CopyIcon className="h-3 w-3" />
                              )}
                              {copiedWhich === 'singbox'
                                ? t('sub.publish.copiedBtn')
                                : t('sub.publish.copySingboxBtn')}
                            </Button>
                          )}
                          <Button
                            type="button"
                            size="xs"
                            variant={qrOpen ? 'primary' : 'outline'}
                            disabled={Boolean(busyAction)}
                            data-testid="sub-show-qr-btn"
                            onClick={() => void handleToggleQr()}
                          >
                            <QrCodeIcon className="h-3 w-3" />
                            {qrOpen ? t('sub.publish.hideQrBtn') : t('sub.publish.showQrBtn')}
                          </Button>
                        </div>
                      </div>

                      {/* Pure-JS Offline SVG QR Panel (Zero External CDN, White Quiet Zone) */}
                      {qrOpen && qrSvgDataUri && (
                        <div
                          className="flex flex-wrap items-center gap-4 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-3"
                          data-testid="sub-offline-qr-panel"
                        >
                          <div className="shrink-0 rounded-[var(--rh-radius-sm)] bg-white p-2 shadow-xs">
                            <img
                              src={qrSvgDataUri}
                              alt={t('sub.publish.qrAlt')}
                              width={156}
                              height={156}
                              data-testid="sub-offline-qr-img"
                              className="block h-[156px] w-[156px]"
                            />
                          </div>
                          <div className="flex min-w-[200px] flex-1 flex-col gap-1.5 text-[11.5px]">
                            <div className="font-semibold text-[var(--rh-text-primary)]">
                              {t('sub.publish.qrTitle')}
                            </div>
                            <div className="text-[var(--rh-text-secondary)]">
                              {t('sub.publish.qrOfflineHint')}
                            </div>
                            {draft.lastSha256 && (
                              <div className="mono break-all text-[10.5px] text-[var(--rh-text-muted)]">
                                SHA-256: {stripCjkInMono(draft.lastSha256)}
                              </div>
                            )}
                          </div>
                        </div>
                      )}
                    </CardContent>
                  </Card>
                )}

                {/* 2.5 On-Demand Profile Connectivity Result Card */}
                {connectivity && (
                  <Card data-testid="sub-connectivity-result-card">
                    <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                      <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                        <ActivityIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                        <span>{t('sub.publish.connectivityCardTitle')}</span>
                        <Badge
                          variant={connectivity.ok ? 'success' : 'warning'}
                          data-testid="sub-connectivity-status-badge"
                        >
                          {connectivity.ok
                            ? t('sub.publish.connectivityPass')
                            : t('sub.publish.connectivityFail')}
                        </Badge>
                        <Badge variant="neutral" className="mono">
                          {connectivity.reachableGroups}/{connectivity.totalGroups} groups
                        </Badge>
                      </CardTitle>
                      <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                        {connectivity.durationMs} ms
                      </span>
                    </CardHeader>
                    <CardContent className="flex flex-col gap-2 px-3.5 pb-3.5">
                      {connectivity.summary && (
                        <div className="text-[11.5px] text-[var(--rh-text-secondary)]">
                          {connectivity.summary}
                        </div>
                      )}
                      {connectivity.groups.length > 0 && (
                        <div className="divide-y divide-[var(--rh-border-subtle)] rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]">
                          {connectivity.groups.map((g) => {
                            const gLabel = isZh ? g.groupName : g.groupNameEn || g.groupName;
                            return (
                              <div
                                key={g.groupId}
                                data-testid={`sub-connectivity-group-${g.groupId}`}
                                className="flex flex-wrap items-center justify-between gap-2 px-2.5 py-2 text-[11px]"
                              >
                                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                                  {g.reachable ? (
                                    <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
                                  ) : (
                                    <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]" />
                                  )}
                                  <span className="font-semibold text-[var(--rh-text-primary)]">
                                    {gLabel}
                                  </span>
                                  {g.selectedNode && (
                                    <span className="text-[var(--rh-text-secondary)]">
                                      {g.selectedNode}
                                    </span>
                                  )}
                                  {g.protocol && (
                                    <Badge
                                      variant="neutral"
                                      className="mono px-1.5 py-0 text-[9.5px]"
                                    >
                                      {stripCjkInMono(protocolDisplay(g.protocol))}
                                    </Badge>
                                  )}
                                  {g.viaRelayGroup && (
                                    <Badge variant="primary" className="px-1.5 py-0 text-[9.5px]">
                                      {g.relayNode
                                        ? `${t('sub.publish.viaRelayBadge')}: ${g.relayNode}`
                                        : t('sub.publish.viaRelayBadge')}
                                    </Badge>
                                  )}
                                </div>
                                <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
                                  {g.reachable ? `${g.latencyMs} ms` : '-- ms'}
                                </span>
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </CardContent>
                  </Card>
                )}

                {/* 3. Pre-Flight Compile & Redacted Preview Card */}
                {preview && (
                  <Card data-testid="sub-compile-preview-card">
                    <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                      <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                        <EyeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                        <span>{t('sub.publish.previewCardTitle')}</span>
                        <Badge
                          variant={preview.ok ? 'success' : 'danger'}
                          data-testid="sub-compile-status-badge"
                        >
                          {preview.ok
                            ? t('sub.publish.compilePass')
                            : t('sub.publish.compileFail')}
                        </Badge>
                        <Badge
                          variant={
                            !preview.strictGuardPassed
                              ? 'danger'
                              : preview.strictLocked
                                ? 'warning'
                                : 'success'
                          }
                          data-testid="sub-strict-guard-badge"
                        >
                          {!preview.strictGuardPassed
                            ? t('sub.publish.strictFail')
                            : preview.strictLocked
                              ? t('sub.publish.strictLocked')
                              : t('sub.publish.strictPass')}
                        </Badge>
                        <Badge variant="neutral" className="mono">
                          {stripCjkInMono(preview.validatorMode)}
                        </Badge>
                      </CardTitle>

                      <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                        SHA-256 {stripCjkInMono(preview.sha256.slice(0, 16))}
                      </span>
                    </CardHeader>
                    <CardContent className="flex flex-col gap-2.5 px-3.5 pb-3.5">
                      {/* Slot Distribution */}
                      <div className="flex flex-wrap items-center gap-1.5">
                        {(['strict', 'quality', 'proxy', 'download'] as const).map((slot) => (
                          <Badge key={slot} variant="neutral" className="gap-1">
                            <span>{localizeTierLabel(locale, slot)}</span>
                            <span className="mono font-semibold">
                              {preview.slotCounts[slot] ?? 0}
                            </span>
                          </Badge>
                        ))}
                      </div>

                      {/* 3 Pre-Publish Gates */}
                      <div className="flex flex-col gap-1">
                        {preview.gates.map((g, i) => (
                          <div
                            key={`${g.name}-${i}`}
                            className="flex items-center gap-1.5 text-[11px]"
                          >
                            {g.passed && g.severity === 'warn' ? (
                              <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
                            ) : g.passed ? (
                              <CheckCircle2Icon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
                            ) : (
                              <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-danger)]" />
                            )}
                            <span className="text-[var(--rh-text-secondary)]">{g.message}</span>
                          </div>
                        ))}
                      </div>

                      {/* 100% Redacted Preview (strict ASCII-only .mono discipline; non-ASCII renders in sans) */}
                      {preview.redactedPreview && (
                        <div data-testid="sub-compile-redacted-preview">
                          {Array.from(preview.redactedPreview).every(
                            (ch) => ch.charCodeAt(0) <= 0x7f,
                          ) ? (
                            <CodeBlock
                              code={stripCjkInMono(preview.redactedPreview)}
                              className="max-h-[220px]"
                            />
                          ) : (
                            <div
                              className="max-h-[220px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[11px] whitespace-pre-wrap text-[var(--rh-text-secondary)]"
                              style={{ fontFamily: 'var(--rh-font-sans)' }}
                            >
                              {preview.redactedPreview}
                            </div>
                          )}
                        </div>
                      )}
                    </CardContent>
                  </Card>
                )}

                {/* 4. Publish History Table */}
                <Card data-testid="sub-publish-history">
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                      <span>{t('sub.publish.historyTitle')}</span>
                      <Badge variant="neutral" className="mono">
                        {profileLogs.length}
                      </Badge>
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="px-3.5 pb-3.5">
                    {profileLogs.length === 0 ? (
                      <div className="py-4 text-center text-[11.5px] text-[var(--rh-text-muted)]">
                        {t('sub.publish.historyEmpty')}
                      </div>
                    ) : (
                      <div className="divide-y divide-[var(--rh-border-subtle)] rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)]">
                        {profileLogs.map((log) => (
                          <div
                            key={log.id}
                            data-testid={`sub-publish-log-${log.id}`}
                            className="flex flex-wrap items-center justify-between gap-2 px-2.5 py-2 text-[11px]"
                          >
                            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                              <Badge
                                variant={log.status === 'succeeded' ? 'success' : 'danger'}
                                className="px-1.5 py-0 text-[10px]"
                              >
                                {localizePublishAction(locale, log.action)}
                              </Badge>
                              <span className="mono text-[10.5px] text-[var(--rh-text-secondary)]">
                                {log.nodeCount} nodes
                              </span>
                              {log.sha256 && (
                                <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                                  {stripCjkInMono(log.sha256.slice(0, 12))}
                                </span>
                              )}
                              {(log.verifyMessage || log.errorText) && (
                                <span className="truncate text-[var(--rh-text-secondary)]">
                                  · {log.verifyMessage || log.errorText}
                                </span>
                              )}
                            </div>
                            <span className="mono shrink-0 text-[10.5px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(formatShortTime(log.createdAt))}
                            </span>
                          </div>
                        ))}
                      </div>
                    )}
                  </CardContent>
                </Card>
              </div>
            </ScrollArea>
          </>
        )}
      </div>

      {/* Confirm Init Publish Host Modal */}
      <ConfirmDialog
        open={initHostDialogOpen}
        onOpenChange={(open) => {
          setInitHostDialogOpen(open);
          if (!open) setInitHostError('');
        }}
        testId="sub-init-host-dialog"
        confirmVariant="primary"
        title={t('sub.publish.initHostConfirmTitle')}
        description={t('sub.publish.initHostConfirmDesc')}
        confirmLabel={t('sub.publish.initHostConfirmBtn')}
        cancelLabel={t('host.add.cancel')}
        error={initHostError || null}
        detail={
          initHostProbe ? (
            <div className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-2.5 text-[11.5px]">
              <div className="flex items-center gap-1.5">
                <Badge variant={initHostProbe.ready ? 'success' : 'warning'} className="mono">
                  {stripCjkInMono(initHostProbe.detectedServer || 'none')}
                </Badge>
                <span className="mono text-[11px] text-[var(--rh-text-secondary)]">
                  {stripCjkInMono(initHostProbe.recommendedRemoteDir)}
                </span>
              </div>
              <div className="text-[var(--rh-text-primary)]">{initHostProbe.summary}</div>
            </div>
          ) : null
        }
        onConfirm={confirmInitPublishHost}
      />

      {/* Confirm Rotate Publish Token Dialog */}
      <ConfirmDialog
        open={rotateConfirmOpen}
        onOpenChange={(open) => {
          setRotateConfirmOpen(open);
          if (!open) setRotateError('');
        }}
        testId="sub-rotate-token-dialog"
        confirmVariant="danger"
        title={t('sub.publish.rotateConfirmTitle')}
        description={t('sub.publish.rotateConfirmDesc')}
        confirmLabel={t('sub.publish.rotateBtn')}
        cancelLabel={t('host.add.cancel')}
        error={rotateError || null}
        onConfirm={confirmRotateToken}
      />

      {/* Confirm Revoke Subscription Dialog */}
      <ConfirmDialog
        open={revokeConfirmOpen}
        onOpenChange={(open) => {
          setRevokeConfirmOpen(open);
          if (!open) setRevokeError('');
        }}
        testId="sub-revoke-dialog"
        confirmVariant="danger"
        title={t('sub.publish.revokeConfirmTitle')}
        description={t('sub.publish.revokeConfirmDesc')}
        confirmLabel={t('sub.publish.revokeBtn')}
        cancelLabel={t('host.add.cancel')}
        error={revokeError || null}
        onConfirm={confirmRevoke}
      />

      {/* Confirm Delete Profile Dialog */}
      <ConfirmDialog
        open={Boolean(pendingDelete)}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDelete(null);
            setDeleteError('');
          }
        }}
        testId="sub-delete-profile-dialog"
        confirmVariant="danger"
        title={t('sub.publish.deleteConfirmTitle')}
        description={t('sub.publish.deleteConfirmDesc')}
        confirmLabel={t('sub.publish.deleteProfileBtn')}
        cancelLabel={t('host.add.cancel')}
        error={deleteError || null}
        onConfirm={confirmDeleteProfile}
      />
    </div>
  );
}
