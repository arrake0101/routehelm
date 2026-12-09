import {
  ActivityIcon,
  CheckCircle2Icon,
  CheckIcon,
  CloudIcon,
  CopyIcon,
  DownloadIcon,
  EyeIcon,
  FilesIcon,
  LayersIcon,
  Loader2,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  SaveIcon,
  ServerIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SparklesIcon,
  Trash2Icon,
  UploadCloudIcon,
  XCircleIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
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
  ContextMenu,
  ContextMenuItem,
  ContextMenuPopup,
  ContextMenuSeparator,
  ContextMenuTrigger,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@/components/ui';
import { useSetupConfigActions } from '@/features/agent/setupConfigContext';
import { SubscriptionsApi, type HostRecord } from '@/lib/bridge';
import { hasCjk, resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import {
  OFFICIAL_ROUTING_PROFILE_ID,
  TARGET_FORMATS,
  computeNodeAssembly,
  type CompilePreviewResult,
  type NodeSelectionMode,
  type NodeSourceType,
  type NodeTier,
  type ProfileConnectivityResult,
  type ProxyNode,
  type PublishAction,
  type PublishHostProbeResult,
  type PublishLog,
  type PublishMode,
  type PublishResult,
  type RemoteQuotaHeaderMode,
  type RevealedPublishURL,
  type RoutingProfile,
  type SubscriptionNodeFilter,
  type SubscriptionProfile,
  type SubscriptionSource,
  type TargetFormat,
} from '@/lib/subscription-types';
import { localizeTierLabel, protocolDisplay } from './NodesPoolTab';
import { SubscriptionQrModeSwitcher } from './SubscriptionQrModeSwitcher';
import {
  buildSubscriptionQrOptions,
  readStoredQrMode,
  resolveDefaultQrMode,
  writeStoredQrMode,
  type SubscriptionQrMode,
} from './subscriptionQrHelper';

const HOST_NONE = '__none__';
const SELECTABLE_TIERS: NodeTier[] = ['strict', 'quality', 'proxy', 'download'];

export interface PublishTabProps {
  locale: string;
  profiles: SubscriptionProfile[];
  routingProfiles: RoutingProfile[];
  nodes?: ProxyNode[];
  sources?: SubscriptionSource[];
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
  onAskAgent?: (profile: SubscriptionProfile) => void;
  onOpenCloudflareSetup?: () => void;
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
  switch (mode) {
    case 'cloudflare_worker':
      return translate(locale, 'sub.publish.modeCloudflareWorker');
    case 'local_export':
      return translate(locale, 'sub.publish.modeLocalExport');
    default:
      return translate(locale, 'sub.publish.modeSftpStatic');
  }
}

function publishModeShortLabel(locale: string, mode: PublishMode): string {
  switch (mode) {
    case 'cloudflare_worker':
      return 'CF Workers';
    case 'local_export':
      return translate(locale, 'sub.publish.modeLocalShort');
    default:
      return 'SFTP';
  }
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

function buildMaskedUrlPreview(draft: SubscriptionProfile): string {
  if (draft.publishMode === 'cloudflare_worker') {
    const custom = (draft.cloudflareCustomDomain || '')
      .trim()
      .replace(/^https?:\/\//i, '')
      .replace(/\/+$/, '');
    if (custom) {
      return `https://${custom}/s/********`;
    }
    const pub = (draft.publicBaseUrl || '').trim().replace(/\/+$/, '');
    if (pub && !/^https?:\/\/sub\.example\.com$/i.test(pub)) {
      return `${pub}/s/********`;
    }
    const host = `${(draft.cloudflareWorkerName || 'routehelm-sub').trim() || 'routehelm-sub'}.workers.dev`;
    return `https://${host}/s/********`;
  }
  return `${(draft.publicBaseUrl || 'https://sub.example.com').replace(/\/$/, '')}/s/********/${draft.fileSlug}.${fileExtensionForFormat(draft.targetFormat)}`;
}

function isProfilePublished(p: SubscriptionProfile): boolean {
  return Boolean(
    p.id &&
      p.lastPublishedAt &&
      (p.publishMode === 'cloudflare_worker' || p.publishMode === 'sftp_static'),
  );
}

function profileSyncSig(p: SubscriptionProfile): string {
  return [
    p.id,
    p.updatedAt ?? '',
    String(p.publishVersion ?? 0),
    p.lastPublishedAt ?? '',
    p.lastSha256 ?? '',
    p.cloudflareCustomDomain ?? '',
    p.publicBaseUrl ?? '',
    p.publishMode ?? '',
    p.name ?? '',
  ].join('|');
}

export function PublishTab({
  locale,
  profiles,
  routingProfiles,
  nodes = [],
  sources = [],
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
  onAskAgent,
  onOpenCloudflareSetup,
}: PublishTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const isZh = resolveEffectiveLocale(locale).toLowerCase().startsWith('zh');
  const setupActions = useSetupConfigActions();

  const [selectedId, setSelectedId] = useState<string>(() => profiles[0]?.id ?? '');
  const [draftState, setDraft] = useState<SubscriptionProfile | null>(() =>
    profiles[0] ? cloneSubProfile(profiles[0]) : null,
  );
  const activeSourceProfile = profiles.find((p) => p.id === selectedId) ?? profiles[0] ?? null;
  const draft =
    draftState && (draftState.id === '' || profiles.some((p) => p.id === draftState.id))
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
  const [revealLoading, setRevealLoading] = useState(false);
  const [qrSvgDataUri, setQrSvgDataUri] = useState('');
  const [qrLoading, setQrLoading] = useState(false);
  const [manualQrMode, setManualQrMode] = useState<SubscriptionQrMode | null>(() =>
    readStoredQrMode(),
  );
  const [copiedWhich, setCopiedWhich] = useState<
    'url' | 'singbox' | 'clash' | 'shadowrocket' | null
  >(null);

  // Confirm dialogs
  const [initHostProbe, setInitHostProbe] = useState<PublishHostProbeResult | null>(null);
  const [initHostDialogOpen, setInitHostDialogOpen] = useState(false);
  const [initHostError, setInitHostError] = useState('');

  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);
  const [rotateError, setRotateError] = useState('');

  const [pendingRevoke, setPendingRevoke] = useState<SubscriptionProfile | null>(null);
  const [revokeError, setRevokeError] = useState('');

  const [pendingDelete, setPendingDelete] = useState<SubscriptionProfile | null>(null);
  const [deleteError, setDeleteError] = useState('');

  const profileNameInputRef = useRef<HTMLInputElement | null>(null);
  const pendingRenameFocusRef = useRef(false);

  const onRevealRef = useRef(onRevealPublishURL);
  onRevealRef.current = onRevealPublishURL;
  const activeProfileIdRef = useRef(selectedId);
  activeProfileIdRef.current = selectedId;
  const actionSeqRef = useRef(0);
  const lastSyncedSigRef = useRef<string>(profiles[0] ? profileSyncSig(profiles[0]) : '');

  // Wipe revealed URL on unmount
  useEffect(() => {
    return () => {
      setRevealed(null);
      setQrSvgDataUri('');
    };
  }, []);

  useEffect(() => {
    if (draftState && draftState.id === '') {
      return;
    }
    if (profiles.length === 0) {
      lastSyncedSigRef.current = '';
      setSelectedId('');
      setDraft(null);
      return;
    }
    const found = profiles.find((p) => p.id === selectedId) ?? profiles[0];
    if (!found) return;
    const nextSig = profileSyncSig(found);
    const idChanged =
      !draftState || !profiles.some((p) => p.id === draftState.id) || found.id !== draftState.id;
    const serverUpdated = nextSig !== lastSyncedSigRef.current;
    if (idChanged) {
      lastSyncedSigRef.current = nextSig;
      actionSeqRef.current += 1;
      setSelectedId(found.id);
      setDraft(cloneSubProfile(found));
      setPreview(null);
      setConnectivity(null);
      setRevealed(null);
      setQrSvgDataUri('');
    } else if (serverUpdated) {
      lastSyncedSigRef.current = nextSig;
      const deliveryChanged =
        !draftState ||
        found.lastPublishedAt !== draftState.lastPublishedAt ||
        found.publishVersion !== draftState.publishVersion ||
        found.publicBaseUrl !== draftState.publicBaseUrl ||
        found.cloudflareCustomDomain !== draftState.cloudflareCustomDomain ||
        found.lastSha256 !== draftState.lastSha256;
      setDraft(cloneSubProfile(found));
      if (deliveryChanged) {
        setRevealed(null);
        setQrSvgDataUri('');
      }
    }
  }, [profiles, selectedId, draftState]);

  const isPublishedDeliverable = Boolean(draft && isProfilePublished(draft));

  useEffect(() => {
    if (!isPublishedDeliverable || !draft) {
      setRevealed(null);
      setRevealLoading(false);
      setQrSvgDataUri('');
      setQrLoading(false);
      return;
    }
    let cancelled = false;
    setRevealLoading(true);
    void onRevealRef
      .current(draft.id)
      .then((data) => {
        if (!cancelled) {
          setRevealed(data);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setRevealed(null);
          setQrSvgDataUri('');
        }
      })
      .finally(() => {
        if (!cancelled) {
          setRevealLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [
    isPublishedDeliverable,
    draft?.id,
    draft?.lastPublishedAt,
    draft?.lastSha256,
    draft?.publishMode,
    draft?.publishVersion,
    draft?.publicBaseUrl,
    draft?.cloudflareCustomDomain,
    draft?.targetFormat,
    draft?.name,
  ]);

  const qrOptions = useMemo(
    () =>
      revealed
        ? buildSubscriptionQrOptions({
            subscribeUrl: revealed.subscribeUrl,
            singboxImportUrl: revealed.singboxImportUrl,
            clashImportUrl: revealed.clashImportUrl,
            shadowrocketImportUrl: revealed.shadowrocketImportUrl,
            deployMode: draft?.publishMode ?? revealed.deployMode,
            targetFormat: draft?.targetFormat ?? revealed.targetFormat,
            profileName: draft?.name || revealed.profileName,
          })
        : [],
    [
      revealed,
      draft?.publishMode,
      draft?.targetFormat,
      draft?.name,
    ],
  );

  const availableQrModes = useMemo(() => qrOptions.map((o) => o.mode), [qrOptions]);
  const activeQrMode = useMemo(() => {
    if (manualQrMode && availableQrModes.includes(manualQrMode)) {
      return manualQrMode;
    }
    return resolveDefaultQrMode(draft?.targetFormat ?? revealed?.targetFormat, availableQrModes);
  }, [manualQrMode, availableQrModes, draft?.targetFormat, revealed?.targetFormat]);

  const activeQrOption = useMemo(
    () => qrOptions.find((o) => o.mode === activeQrMode) ?? qrOptions[0] ?? null,
    [qrOptions, activeQrMode],
  );

  useEffect(() => {
    const qrTarget = activeQrOption?.payload ?? '';
    if (!isPublishedDeliverable || !qrTarget) {
      setQrSvgDataUri('');
      setQrLoading(false);
      return;
    }
    let cancelled = false;
    setQrLoading(true);
    void import('qrcode')
      .then(async (mod) => {
        const qr = mod.default ?? mod;
        const svg = await qr.toString(qrTarget, {
          type: 'svg',
          margin: 2,
          width: 164,
          errorCorrectionLevel: 'M',
          color: { dark: '#111827', light: '#ffffff' },
        });
        if (!cancelled) {
          setQrSvgDataUri(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setQrSvgDataUri('');
        }
      })
      .finally(() => {
        if (!cancelled) {
          setQrLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [isPublishedDeliverable, activeQrOption?.payload]);

  const handleSelectQrMode = (mode: SubscriptionQrMode) => {
    setManualQrMode(mode);
    writeStoredQrMode(mode);
  };

  const assembly = useMemo(
    () => (draft ? computeNodeAssembly(nodes, draft.nodeFilter) : null),
    [nodes, draft],
  );

  const sourceNameById = useMemo(
    () => new Map(sources.map((s) => [s.id, s.name])),
    [sources],
  );

  const cloudflareConnectorItem = useMemo(() => {
    const cid = draft?.cloudflareConnectorId || 'cloudflare';
    return setupActions?.inbox?.items.find((it) => it.id === cid) ?? null;
  }, [setupActions?.inbox?.items, draft?.cloudflareConnectorId]);

  const updateFilter = (updater: (prev: SubscriptionNodeFilter) => SubscriptionNodeFilter) => {
    setDraft((prev) => (prev ? { ...prev, nodeFilter: updater(prev.nodeFilter) } : prev));
  };

  const selectProfile = (p: SubscriptionProfile) => {
    actionSeqRef.current += 1;
    lastSyncedSigRef.current = profileSyncSig(p);
    activeProfileIdRef.current = p.id;
    setSelectedId(p.id);
    setDraft(cloneSubProfile(p));
    setPreview(null);
    setConnectivity(null);
    setRevealed(null);
    setQrSvgDataUri('');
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
        nodeFilter: {
          selectionMode: 'rule',
          sourceTypes: ['self_hosted', 'manual'],
          sourceIds: [],
          excludeNodeIds: [],
          includeExternalSubscriptions: false,
          activeOnly: true,
          primaryPerHostOnly: true,
        },
        strictGuard: true,
        regionAutoGroups: false,
        remoteQuotaHeaderMode: 'auto',
        injectRemoteQuotaNodes: false,
        publishMode: 'cloudflare_worker',
        cloudflareConnectorId: 'cloudflare',
        cloudflareWorkerName: 'routehelm-sub',
        cloudflareCustomDomain: '',
        publishHostId: hosts[0]?.id || '',
        publicBaseUrl: '',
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
    const reqProfileId = draft.id;
    const seq = ++actionSeqRef.current;
    setBusyAction('save');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      if (actionSeqRef.current !== seq || (reqProfileId && activeProfileIdRef.current !== reqProfileId)) {
        return saved;
      }
      lastSyncedSigRef.current = profileSyncSig(saved);
      setDraft(cloneSubProfile(saved));
      setSelectedId(saved.id);
      setStatusMsg(t('sub.publish.savedNotice'));
      return saved;
    } catch (err) {
      if (actionSeqRef.current === seq) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
      return null;
    } finally {
      if (actionSeqRef.current === seq) {
        setBusyAction(null);
      }
    }
  };

  const handlePreviewCompile = async () => {
    if (!draft) return;
    const reqProfileId = draft.id;
    const seq = ++actionSeqRef.current;
    setBusyAction('preview');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      if (actionSeqRef.current !== seq || (reqProfileId && activeProfileIdRef.current !== reqProfileId)) {
        return;
      }
      if (!reqProfileId) {
        activeProfileIdRef.current = saved.id;
        setSelectedId(saved.id);
      }
      lastSyncedSigRef.current = profileSyncSig(saved);
      setDraft(cloneSubProfile(saved));
      const res = await onPreviewCompile(saved.id);
      if (actionSeqRef.current !== seq || activeProfileIdRef.current !== saved.id) {
        return;
      }
      setPreview(res);
    } catch (err) {
      if (actionSeqRef.current === seq) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (actionSeqRef.current === seq) {
        setBusyAction(null);
      }
    }
  };

  const handleTestConnectivity = async () => {
    if (!draft) return;
    const reqProfileId = draft.id;
    const seq = ++actionSeqRef.current;
    setBusyAction('connectivity');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      if (actionSeqRef.current !== seq || (reqProfileId && activeProfileIdRef.current !== reqProfileId)) {
        return;
      }
      if (!reqProfileId) {
        activeProfileIdRef.current = saved.id;
        setSelectedId(saved.id);
      }
      lastSyncedSigRef.current = profileSyncSig(saved);
      setDraft(cloneSubProfile(saved));
      const runner =
        onTestConnectivity ?? ((pid: string) => SubscriptionsApi.testProfileConnectivity(pid));
      const res = await runner(saved.id);
      if (actionSeqRef.current !== seq || activeProfileIdRef.current !== saved.id) {
        return;
      }
      setConnectivity(res);
    } catch (err) {
      if (actionSeqRef.current === seq) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (actionSeqRef.current === seq) {
        setBusyAction(null);
      }
    }
  };

  const publishTarget = async (target: SubscriptionProfile) => {
    const reqProfileId = target.id;
    const seq = ++actionSeqRef.current;
    setBusyAction('publish');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(target);
      if (actionSeqRef.current !== seq || (reqProfileId && activeProfileIdRef.current !== reqProfileId)) {
        return;
      }
      if (!reqProfileId) {
        activeProfileIdRef.current = saved.id;
        setSelectedId(saved.id);
      }
      lastSyncedSigRef.current = profileSyncSig(saved);
      const res = await onPublishSubscription(saved.id);
      if (actionSeqRef.current !== seq || activeProfileIdRef.current !== saved.id) {
        return;
      }
      lastSyncedSigRef.current = profileSyncSig(res.profile);
      setDraft(cloneSubProfile(res.profile));
      if (res.preview) setPreview(res.preview);
      setStatusMsg(res.verifyMessage || t('sub.publish.publishedNotice'));
    } catch (err) {
      if (actionSeqRef.current === seq) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (actionSeqRef.current === seq) {
        setBusyAction(null);
      }
    }
  };

  const handlePublishNow = async () => {
    if (!draft) return;
    await publishTarget(draft);
  };

  const handleExportLocal = async () => {
    if (!draft) return;
    const reqProfileId = draft.id;
    const seq = ++actionSeqRef.current;
    setBusyAction('export');
    setErrorMsg('');
    setStatusMsg('');
    try {
      const saved = await onSaveProfile(draft);
      if (actionSeqRef.current !== seq || (reqProfileId && activeProfileIdRef.current !== reqProfileId)) {
        return;
      }
      if (!reqProfileId) {
        activeProfileIdRef.current = saved.id;
        setSelectedId(saved.id);
      }
      lastSyncedSigRef.current = profileSyncSig(saved);
      const res = await onExportLocal(saved.id);
      if (actionSeqRef.current !== seq || activeProfileIdRef.current !== saved.id) {
        return;
      }
      lastSyncedSigRef.current = profileSyncSig(res.profile);
      setDraft(cloneSubProfile(res.profile));
      if (res.preview) setPreview(res.preview);
      setStatusMsg(res.verifyMessage || t('sub.publish.exportedNotice'));
    } catch (err) {
      if (actionSeqRef.current === seq) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (actionSeqRef.current === seq) {
        setBusyAction(null);
      }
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
    const reqProfileId = draft.id;
    const seq = ++actionSeqRef.current;
    setBusyAction('reveal');
    setErrorMsg('');
    try {
      const data = await onRevealPublishURL(draft.id);
      if (actionSeqRef.current !== seq || activeProfileIdRef.current !== reqProfileId) {
        return null;
      }
      setRevealed(data);
      return data;
    } catch (err) {
      if (actionSeqRef.current === seq) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
      return null;
    } finally {
      if (actionSeqRef.current === seq) {
        setBusyAction(null);
      }
    }
  };

  const handleCopyUrl = async (kind: 'url' | 'singbox' | 'clash' | 'shadowrocket') => {
    const data = await ensureRevealed();
    if (!data) return;
    const opts = buildSubscriptionQrOptions({
      subscribeUrl: data.subscribeUrl,
      singboxImportUrl: data.singboxImportUrl,
      clashImportUrl: data.clashImportUrl,
      shadowrocketImportUrl: data.shadowrocketImportUrl,
      deployMode: draft?.publishMode ?? data.deployMode,
      targetFormat: draft?.targetFormat ?? data.targetFormat,
      profileName: draft?.name || data.profileName,
    });
    const matched = opts.find((o) => o.mode === kind);
    const value =
      kind === 'url'
        ? data.subscribeUrl
        : matched?.payload ||
          (kind === 'singbox'
            ? data.singboxImportUrl
            : kind === 'clash'
              ? data.clashImportUrl || data.subscribeUrl
              : data.shadowrocketImportUrl || data.subscribeUrl);
    await copyTextSafe(value);
    setCopiedWhich(kind);
    window.setTimeout(() => setCopiedWhich(null), 1600);
  };

  const confirmRotateToken = async () => {
    if (!draft) return;
    setRotateError('');
    try {
      const res = await onRotatePublishToken(draft.id);
      lastSyncedSigRef.current = profileSyncSig(res.profile);
      setDraft(cloneSubProfile(res.profile));
      setRevealed(null);
      setQrSvgDataUri('');
      setStatusMsg(res.verifyMessage || t('sub.publish.rotatedNotice'));
      setRotateConfirmOpen(false);
    } catch (err) {
      setRotateError(err instanceof Error ? err.message : String(err));
    }
  };

  const confirmRevoke = async () => {
    const target = pendingRevoke;
    if (!target) return;
    setRevokeError('');
    try {
      const res = await onRevokeSubscription(target.id);
      if (draft?.id === target.id) {
        lastSyncedSigRef.current = profileSyncSig(res.profile);
        setDraft(cloneSubProfile(res.profile));
        setRevealed(null);
        setQrSvgDataUri('');
      }
      setStatusMsg(res.verifyMessage || t('sub.publish.revokedNotice'));
      setPendingRevoke(null);
    } catch (err) {
      setRevokeError(err instanceof Error ? err.message : String(err));
    }
  };

  const confirmDeleteProfile = async () => {
    if (!pendingDelete) return;
    const target = pendingDelete;
    const wasSelected = draft?.id === target.id || selectedId === target.id;
    const remaining = profiles.filter((item) => item.id !== target.id);
    const prevIdx = profiles.findIndex((item) => item.id === target.id);
    const nextProfile =
      remaining.length > 0
        ? (remaining[Math.min(Math.max(prevIdx, 0), remaining.length - 1)] ?? remaining[0])
        : null;
    setDeleteError('');
    try {
      await onDeleteProfile(target.id);
      setPendingDelete(null);
      if (wasSelected) {
        if (nextProfile) {
          selectProfile(nextProfile);
        } else {
          actionSeqRef.current += 1;
          lastSyncedSigRef.current = '';
          activeProfileIdRef.current = '';
          setSelectedId('');
          setDraft(null);
          setPreview(null);
          setConnectivity(null);
          setRevealed(null);
          setQrSvgDataUri('');
          setErrorMsg('');
        }
      }
      setStatusMsg(t('sub.publish.deletedNotice', { name: target.name }));
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleCtxCopyLink = async (p: SubscriptionProfile) => {
    if (!isProfilePublished(p)) return;
    setErrorMsg('');
    try {
      const data =
        draft?.id === p.id && revealed ? revealed : await onRevealPublishURL(p.id);
      if (!data?.subscribeUrl) return;
      await copyTextSafe(data.subscribeUrl);
      setStatusMsg(t('sub.publish.ctxCopiedNotice', { name: p.name }));
      if (draft?.id === p.id) {
        setCopiedWhich('url');
        window.setTimeout(() => setCopiedWhich(null), 1600);
      }
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleCtxRename = (p: SubscriptionProfile) => {
    pendingRenameFocusRef.current = true;
    if (draft?.id !== p.id) {
      selectProfile(p);
    }
    window.setTimeout(() => {
      const input = profileNameInputRef.current;
      if (input) {
        input.focus();
        input.select();
      }
      pendingRenameFocusRef.current = false;
    }, 0);
  };

  const handleCtxDuplicate = (p: SubscriptionProfile) => {
    const suffix = t('sub.publish.duplicateNameSuffix');
    const slugBase = (p.fileSlug || 'profile').replace(/-copy(?:-[a-z0-9]+)?$/, '');
    const dupSlug = `${slugBase}-copy-${Date.now().toString(36).slice(-4)}`;
    const duplicated: SubscriptionProfile = {
      ...cloneSubProfile(p),
      id: '',
      name: `${p.name} ${suffix}`.trim(),
      fileSlug: dupSlug,
      publishVersion: 0,
      tokenSecretRef: '',
      lastPublishedAt: '',
      lastSha256: '',
      lastError: '',
      createdAt: '',
      updatedAt: '',
    };
    actionSeqRef.current += 1;
    lastSyncedSigRef.current = '';
    activeProfileIdRef.current = '';
    setSelectedId('');
    setDraft(duplicated);
    setPreview(null);
    setConnectivity(null);
    setRevealed(null);
    setQrSvgDataUri('');
    setErrorMsg('');
    setStatusMsg(t('sub.publish.duplicatedDraftNotice'));
  };

  const handleCtxPublish = async (p: SubscriptionProfile) => {
    if (busyAction || p.publishMode === 'local_export') return;
    const target = draft && draft.id === p.id ? draft : cloneSubProfile(p);
    if (draft?.id !== p.id) {
      selectProfile(p);
    }
    await publishTarget(target);
  };

  const handleCtxRevoke = (p: SubscriptionProfile) => {
    if (!isProfilePublished(p) || busyAction) return;
    setRevokeError('');
    setPendingRevoke(p);
  };

  const handleOpenCloudflareConfig = () => {
    if (onOpenCloudflareSetup) {
      onOpenCloudflareSetup();
      return;
    }
    const isExpired = cloudflareConnectorItem?.status === 'expired';
    setupActions?.openConfigDrawer({
      targetKind: 'connector',
      targetId: draft?.cloudflareConnectorId || 'cloudflare',
      mode: isExpired ? 'rotate' : 'setup',
    });
  };

  // Node Assembly helpers
  const selectionMode: NodeSelectionMode =
    draft?.nodeFilter.selectionMode === 'manual' ? 'manual' : 'rule';

  const handleSwitchSelectionMode = (nextMode: NodeSelectionMode) => {
    if (!draft || nextMode === selectionMode) return;
    if (nextMode === 'manual') {
      const existingPicks = draft.nodeFilter.includeNodeIds ?? [];
      const seededPicks =
        existingPicks.length > 0
          ? existingPicks
          : (assembly?.assembled ?? []).map((n) => n.id);
      updateFilter((prev) => ({
        ...prev,
        selectionMode: 'manual',
        includeNodeIds: seededPicks,
      }));
    } else {
      updateFilter((prev) => ({
        ...prev,
        selectionMode: 'rule',
        sourceTypes: prev.sourceTypes ?? ['self_hosted', 'manual'],
        sourceIds: prev.sourceIds ?? [],
        includeNodeIds: [],
      }));
    }
  };

  const isSourceTypeSelected = (st: 'self_hosted' | 'manual'): boolean => {
    if (!draft) return true;
    const types = draft.nodeFilter.sourceTypes;
    if (types === undefined) return true;
    return types.includes(st);
  };

  const toggleBuiltInSourceType = (st: 'self_hosted' | 'manual') => {
    updateFilter((prev) => {
      const base: NodeSourceType[] =
        prev.sourceTypes !== undefined
          ? prev.sourceTypes.filter((x) => x !== 'subscription')
          : ['self_hosted', 'manual'];
      const has = base.includes(st);
      const next = has ? base.filter((x) => x !== st) : [...base, st];
      return {
        ...prev,
        selectionMode: 'rule',
        sourceTypes: next,
      };
    });
  };

  const isExternalSourceSelected = (sourceId: string): boolean => {
    if (!draft) return false;
    const ids = draft.nodeFilter.sourceIds ?? [];
    if (ids.length > 0) return ids.includes(sourceId);
    if (
      draft.nodeFilter.includeExternalSubscriptions === true ||
      draft.nodeFilter.sourceTypes?.includes('subscription')
    ) {
      return true;
    }
    return false;
  };

  const toggleExternalSource = (sourceId: string) => {
    updateFilter((prev) => {
      const prevIds = prev.sourceIds ?? [];
      let currentIds: string[];
      if (
        prevIds.length === 0 &&
        (prev.includeExternalSubscriptions === true || prev.sourceTypes?.includes('subscription'))
      ) {
        currentIds = sources.map((s) => s.id);
      } else {
        currentIds = prevIds.slice();
      }
      const nextIds = currentIds.includes(sourceId)
        ? currentIds.filter((id) => id !== sourceId)
        : [...currentIds, sourceId];
      const nextTypes =
        prev.sourceTypes !== undefined
          ? prev.sourceTypes.filter((x) => x !== 'subscription')
          : (['self_hosted', 'manual'] as NodeSourceType[]);
      return {
        ...prev,
        selectionMode: 'rule',
        sourceTypes: nextTypes,
        sourceIds: nextIds,
        includeExternalSubscriptions: nextIds.length > 0,
      };
    });
  };

  const isTierSelected = (tier: NodeTier): boolean => {
    const tiers = draft?.nodeFilter.tiers;
    if (!tiers || tiers.length === 0) return true;
    return tiers.includes(tier);
  };

  const toggleTier = (tier: NodeTier) => {
    updateFilter((prev) => {
      const cur = prev.tiers && prev.tiers.length > 0 ? prev.tiers.slice() : SELECTABLE_TIERS.slice();
      const has = cur.includes(tier);
      const next = has ? cur.filter((x) => x !== tier) : [...cur, tier];
      if (next.length === 0 || next.length === SELECTABLE_TIERS.length) {
        const rest = { ...prev };
        delete rest.tiers;
        return rest;
      }
      return { ...prev, tiers: next };
    });
  };

  const toggleExcludeNode = (nodeId: string) => {
    updateFilter((prev) => {
      const cur = prev.excludeNodeIds ?? [];
      const next = cur.includes(nodeId) ? cur.filter((id) => id !== nodeId) : [...cur, nodeId];
      return { ...prev, excludeNodeIds: next };
    });
  };

  const toggleManualNode = (nodeId: string) => {
    updateFilter((prev) => {
      const cur = prev.includeNodeIds ?? [];
      const next = cur.includes(nodeId) ? cur.filter((id) => id !== nodeId) : [...cur, nodeId];
      return { ...prev, selectionMode: 'manual', includeNodeIds: next };
    });
  };

  const profileLogs = publishLogs.filter((l) => !draft || l.profileId === draft.id);
  const maskedUrl = draft ? buildMaskedUrlPreview(draft) : '';
  const selectedRouting = routingProfiles.find((r) => r.id === draft?.routingProfileId);
  const selectedHost = hosts.find((h) => h.id === draft?.publishHostId);

  const assembledStrictCount = assembly
    ? assembly.assembled.filter((n) => n.tier === 'strict').length
    : strictNodeCount ?? 0;

  const quotaHeaderModeLabel = (mode: RemoteQuotaHeaderMode): string => {
    if (mode === 'auto' || !mode) return t('sub.publish.quotaHeaderAuto');
    if (mode === 'tightest') return t('sub.publish.quotaHeaderTightest');
    if (mode === 'off') return t('sub.publish.quotaHeaderOff');
    const srcName = sourceNameById.get(mode);
    return srcName ? `${t('sub.publish.quotaHeaderPinnedPrefix')}: ${srcName}` : mode;
  };

  return (
    <div
      className="flex min-h-0 flex-1 gap-3 overflow-hidden"
      data-testid="sub-publish-tab"
    >
      {/* Left Multi-Profile Sidebar + Quiet AI Entry at Bottom */}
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
          ) : profiles.length === 0 ? (
            <div
              className="px-2 py-6 text-center text-[11.5px] text-[var(--rh-text-muted)]"
              data-testid="sub-profiles-empty"
            >
              {t('sub.publish.profilesEmpty')}
            </div>
          ) : (
            <div className="flex flex-col gap-1">
              {profiles.map((p) => {
                const active = p.id === draft?.id;
                const published = isProfilePublished(p);
                return (
                  <ContextMenu key={p.id}>
                    <ContextMenuTrigger
                      render={
                        <div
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
                            <div className="flex flex-wrap items-center gap-1">
                              <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                                {publishModeShortLabel(locale, p.publishMode)}
                              </Badge>
                              {typeof p.publishVersion === 'number' && p.publishVersion > 0 && (
                                <span className="mono text-[9.5px] text-[var(--rh-text-muted)]">
                                  v{p.publishVersion}
                                </span>
                              )}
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
                      }
                    />
                    <ContextMenuPopup
                      data-testid={`publish-profile-ctx-menu-${p.id}`}
                      finalFocus={() => {
                        if (!pendingRenameFocusRef.current) return true;
                        pendingRenameFocusRef.current = false;
                        return profileNameInputRef.current ?? false;
                      }}
                    >
                      <ContextMenuItem
                        disabled={!published}
                        data-testid={`publish-profile-ctx-copy-${p.id}`}
                        onClick={() => void handleCtxCopyLink(p)}
                      >
                        <CopyIcon className="h-3.5 w-3.5 shrink-0 opacity-80" aria-hidden="true" />
                        <span>{t('sub.publish.ctxCopyLink')}</span>
                      </ContextMenuItem>
                      <ContextMenuItem
                        data-testid={`publish-profile-ctx-rename-${p.id}`}
                        onClick={() => handleCtxRename(p)}
                      >
                        <PencilIcon className="h-3.5 w-3.5 shrink-0 opacity-80" aria-hidden="true" />
                        <span>{t('sub.publish.ctxRename')}</span>
                      </ContextMenuItem>
                      <ContextMenuItem
                        data-testid={`publish-profile-ctx-duplicate-${p.id}`}
                        onClick={() => handleCtxDuplicate(p)}
                      >
                        <FilesIcon className="h-3.5 w-3.5 shrink-0 opacity-80" aria-hidden="true" />
                        <span>{t('sub.publish.ctxDuplicate')}</span>
                      </ContextMenuItem>
                      <ContextMenuItem
                        disabled={Boolean(busyAction) || p.publishMode === 'local_export'}
                        data-testid={`publish-profile-ctx-publish-${p.id}`}
                        onClick={() => void handleCtxPublish(p)}
                      >
                        <UploadCloudIcon
                          className="h-3.5 w-3.5 shrink-0 opacity-80"
                          aria-hidden="true"
                        />
                        <span>
                          {p.lastPublishedAt
                            ? t('sub.publish.ctxRepublish')
                            : t('sub.publish.ctxPublishNow')}
                        </span>
                      </ContextMenuItem>
                      <ContextMenuSeparator />
                      <ContextMenuItem
                        disabled={!published || Boolean(busyAction)}
                        data-testid={`publish-profile-ctx-revoke-${p.id}`}
                        onClick={() => handleCtxRevoke(p)}
                      >
                        <XCircleIcon
                          className="h-3.5 w-3.5 shrink-0 opacity-80"
                          aria-hidden="true"
                        />
                        <span>{t('sub.publish.ctxRevokeLink')}</span>
                      </ContextMenuItem>
                      <ContextMenuItem
                        variant="danger"
                        disabled={Boolean(busyAction)}
                        data-testid={`publish-profile-ctx-delete-${p.id}`}
                        onClick={() => {
                          setDeleteError('');
                          setPendingDelete(p);
                        }}
                      >
                        <Trash2Icon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                        <span>{t('sub.publish.deleteProfileBtn')}</span>
                      </ContextMenuItem>
                    </ContextMenuPopup>
                  </ContextMenu>
                );
              })}
            </div>
          )}
        </ScrollArea>

        {/* Quiet AI Entry in Left Profile Sidebar Footer */}
        {onAskAgent && (
          <div className="border-t border-[var(--rh-border-subtle)] p-2">
            <button
              type="button"
              disabled={!draft}
              data-testid="sub-publish-ai-assist-btn"
              onClick={() => draft && onAskAgent(draft)}
              className="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-2.5 py-1.5 text-[11.5px] font-medium text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-agent-border)] hover:bg-[var(--rh-agent-soft)]/60 hover:text-[var(--rh-agent-text)] disabled:cursor-not-allowed disabled:opacity-50"
            >
              <SparklesIcon className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{t('sub.publish.aiAssistBtn')}</span>
            </button>
          </div>
        )}
      </aside>

      {/* Right Workbench: Card 1 Assembly -> Card 2 Target -> Card 3 Delivery -> Connectivity/Preview/History */}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
        {!draft ? (
          <div
            className="flex flex-1 flex-col items-center justify-center gap-3 p-4 text-[12px] text-[var(--rh-text-muted)]"
            data-testid="sub-publish-empty-state"
          >
            {statusMsg && (
              <Alert variant="success" className="max-w-[380px]" data-testid="sub-publish-status">
                <AlertDescription>{statusMsg}</AlertDescription>
              </Alert>
            )}
            <span>{t('sub.publish.selectPrompt')}</span>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={Boolean(busyAction)}
              data-testid="sub-publish-empty-new-btn"
              onClick={() => void handleNewProfile()}
            >
              <PlusIcon className="h-3 w-3" />
              {t('sub.publish.newProfileBtn')}
            </Button>
          </div>
        ) : (
          <>
            {/* Top Action Bar */}
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] px-3.5 py-2.5">
              <div className="flex min-w-0 items-center gap-2">
                <span className="truncate text-[13px] font-semibold text-[var(--rh-text-primary)]">
                  {draft.name}
                </span>
                {!draft.id && (
                  <Badge variant="warning" data-testid="sub-profile-unsaved-badge">
                    {t('sub.publish.unsavedDraftBadge')}
                  </Badge>
                )}
                {typeof draft.publishVersion === 'number' && draft.publishVersion > 0 && (
                  <Badge variant="neutral" className="mono px-1.5 py-0 text-[10px]">
                    v{draft.publishVersion}
                  </Badge>
                )}
                {(() => {
                  const locked = preview
                    ? Boolean(preview.strictLocked)
                    : assembledStrictCount === 0;
                  return (
                    <Badge variant={locked ? 'warning' : 'success'}>
                      {locked ? t('sub.publish.strictLocked') : t('sub.publish.strictPass')}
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
                {draft.publishMode !== 'local_export' && (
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
                )}
                <Button
                  type="button"
                  size="xs"
                  variant={draft.publishMode === 'local_export' ? 'primary' : 'outline'}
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

                {/* Card 1: Node Assembly (Rule + Fine-tune vs Manual Pick) */}
                <Card data-testid="sub-assembly-card">
                  <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                    <CardTitle className="flex items-center gap-1.5 text-[12.5px]">
                      <LayersIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                      <span>{t('sub.publish.assemblyCardTitle')}</span>
                    </CardTitle>
                    <Badge variant="primary" data-testid="sub-assembly-count-badge">
                      {t('sub.publish.assemblyCount', {
                        selected: assembly?.assembled.length ?? 0,
                        total: assembly?.activePool.length ?? 0,
                      })}
                    </Badge>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-3 px-3.5 pb-3.5">
                    {/* Clean Mode Switch */}
                    <div
                      className="inline-flex w-fit rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
                      role="radiogroup"
                      aria-label={t('sub.publish.assemblyCardTitle')}
                    >
                      <button
                        type="button"
                        role="radio"
                        aria-checked={selectionMode === 'rule'}
                        data-testid="sub-assembly-mode-rule"
                        onClick={() => handleSwitchSelectionMode('rule')}
                        className={`cursor-pointer rounded-[var(--rh-radius-xs)] px-2.5 py-1 text-[11.5px] font-medium transition-colors ${
                          selectionMode === 'rule'
                            ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                            : 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        {t('sub.publish.assemblyModeRule')}
                      </button>
                      <button
                        type="button"
                        role="radio"
                        aria-checked={selectionMode === 'manual'}
                        data-testid="sub-assembly-mode-manual"
                        onClick={() => handleSwitchSelectionMode('manual')}
                        className={`cursor-pointer rounded-[var(--rh-radius-xs)] px-2.5 py-1 text-[11.5px] font-medium transition-colors ${
                          selectionMode === 'manual'
                            ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                            : 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        {t('sub.publish.assemblyModeManual')}
                      </button>
                    </div>

                    {selectionMode === 'rule' ? (
                      <>
                        {/* Source Filter Chips */}
                        <div className="flex flex-col gap-1.5">
                          <span className="text-[11px] font-medium text-[var(--rh-text-secondary)]">
                            {t('sub.publish.assemblySourcesLabel')}
                          </span>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <button
                              type="button"
                              aria-pressed={isSourceTypeSelected('self_hosted')}
                              data-testid="sub-assembly-src-self_hosted"
                              onClick={() => toggleBuiltInSourceType('self_hosted')}
                              className={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
                                isSourceTypeSelected('self_hosted')
                                  ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                                  : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                              }`}
                            >
                              {isSourceTypeSelected('self_hosted') && (
                                <CheckIcon className="h-3 w-3 shrink-0" />
                              )}
                              <span>{t('sub.publish.srcSelfHosted')}</span>
                            </button>

                            <button
                              type="button"
                              aria-pressed={isSourceTypeSelected('manual')}
                              data-testid="sub-assembly-src-manual"
                              onClick={() => toggleBuiltInSourceType('manual')}
                              className={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
                                isSourceTypeSelected('manual')
                                  ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                                  : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                              }`}
                            >
                              {isSourceTypeSelected('manual') && (
                                <CheckIcon className="h-3 w-3 shrink-0" />
                              )}
                              <span>{t('sub.publish.srcManualResidential')}</span>
                            </button>

                            {sources.map((src) => {
                              const checked = isExternalSourceSelected(src.id);
                              return (
                                <button
                                  key={src.id}
                                  type="button"
                                  aria-pressed={checked}
                                  data-testid={`sub-assembly-ext-${src.id}`}
                                  onClick={() => toggleExternalSource(src.id)}
                                  className={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
                                    checked
                                      ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                                      : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                                  }`}
                                >
                                  {checked && <CheckIcon className="h-3 w-3 shrink-0" />}
                                  <span>{src.name}</span>
                                </button>
                              );
                            })}
                          </div>
                        </div>

                        {/* Tier Filter Chips + Primary-per-Host Switch */}
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="mr-0.5 text-[11px] font-medium text-[var(--rh-text-secondary)]">
                              {t('sub.publish.assemblyTiersLabel')}
                            </span>
                            {SELECTABLE_TIERS.map((tier) => {
                              const active = isTierSelected(tier);
                              return (
                                <button
                                  key={tier}
                                  type="button"
                                  aria-pressed={active}
                                  data-testid={`sub-assembly-tier-${tier}`}
                                  onClick={() => toggleTier(tier)}
                                  className={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
                                    active
                                      ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                                      : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                                  }`}
                                >
                                  <span>{localizeTierLabel(locale, tier)}</span>
                                </button>
                              );
                            })}
                          </div>

                          <div className="flex items-center gap-2 text-[11.5px]">
                            <span className="text-[var(--rh-text-secondary)]">
                              {t('sub.publish.primaryPerHostLabel')}
                            </span>
                            <Switch
                              checked={Boolean(draft.nodeFilter.primaryPerHostOnly)}
                              aria-label={t('sub.publish.primaryPerHostLabel')}
                              data-testid="sub-profile-primary-only"
                              onCheckedChange={(checked) =>
                                updateFilter((prev) => ({ ...prev, primaryPerHostOnly: checked }))
                              }
                            />
                          </div>
                        </div>

                        {/* Compact Matched Node Chip Preview (click to exclude / restore) */}
                        <div
                          className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2"
                          data-testid="sub-assembly-preview-chips"
                        >
                          {assembly && assembly.ruleCandidates.length > 0 ? (
                            assembly.ruleCandidates.map((n) => {
                              const excluded = assembly.excludedIds.has(n.id);
                              return (
                                <button
                                  key={n.id}
                                  type="button"
                                  aria-pressed={!excluded}
                                  data-testid={`sub-assembly-node-chip-${n.id}`}
                                  onClick={() => toggleExcludeNode(n.id)}
                                  className={`inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] border px-2 py-0.5 text-[11px] transition-colors ${
                                    excluded
                                      ? 'border-dashed border-[var(--rh-border-subtle)] bg-transparent text-[var(--rh-text-muted)] line-through opacity-65 hover:opacity-100'
                                      : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] hover:border-[var(--rh-danger-border)]'
                                  }`}
                                >
                                  <span className="max-w-[180px] truncate">{n.name}</span>
                                </button>
                              );
                            })
                          ) : (
                            <span className="text-[11px] text-[var(--rh-text-muted)]">
                              {t('sub.publish.assemblyEmptyHint')}
                            </span>
                          )}
                        </div>
                      </>
                    ) : (
                      /* Manual Mode: Direct Clickable Node Selection Chips */
                      <div
                        className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2"
                        data-testid="sub-assembly-manual-chips"
                      >
                        {assembly && assembly.activePool.length > 0 ? (
                          assembly.activePool.map((n) => {
                            const picked = (draft.nodeFilter.includeNodeIds ?? []).includes(n.id);
                            return (
                              <button
                                key={n.id}
                                type="button"
                                aria-pressed={picked}
                                data-testid={`sub-assembly-manual-chip-${n.id}`}
                                onClick={() => toggleManualNode(n.id)}
                                className={`inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] border px-2 py-0.5 text-[11px] font-medium transition-colors ${
                                  picked
                                    ? 'border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                                    : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                                }`}
                              >
                                {picked && <CheckIcon className="h-3 w-3 shrink-0" />}
                                <span className="max-w-[180px] truncate">{n.name}</span>
                              </button>
                            );
                          })
                        ) : (
                          <span className="text-[11px] text-[var(--rh-text-muted)]">
                            {t('sub.publish.assemblyEmptyHint')}
                          </span>
                        )}
                      </div>
                    )}
                  </CardContent>
                </Card>

                {/* Card 2: Assembly & Publish Target */}
                <Card data-testid="sub-publish-target-card">
                  <CardHeader className="px-3.5 py-2.5">
                    <CardTitle className="text-[12.5px]">
                      {t('sub.publish.configCardTitle')}
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-3 px-3.5 pb-3.5">
                    <div
                      className={`grid grid-cols-1 gap-2.5 sm:grid-cols-2 ${
                        draft.publishMode === 'cloudflare_worker' ? 'lg:grid-cols-2' : 'lg:grid-cols-4'
                      }`}
                    >
                      <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                        <span>{t('sub.publish.profileNameLabel')}</span>
                        <Input
                          ref={profileNameInputRef}
                          aria-label={t('sub.publish.profileNameLabel')}
                          data-testid="sub-profile-name-input"
                          value={draft.name}
                          onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                          className="h-8 text-[12px]"
                        />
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

                      {draft.publishMode !== 'cloudflare_worker' && (
                        <>
                          <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                            <span>{t('sub.publish.formatLabel')}</span>
                            <Select
                              value={draft.targetFormat}
                              onValueChange={(v) => {
                                if (!v) return;
                                setDraft({ ...draft, targetFormat: v as TargetFormat });
                                setRevealed(null);
                                setQrSvgDataUri('');
                              }}
                            >
                              <SelectTrigger
                                aria-label={t('sub.publish.formatLabel')}
                                data-testid="sub-profile-format-select"
                                className="h-8 text-[12px]"
                              >
                                <SelectValue>
                                  {localizeFormat(locale, draft.targetFormat)}
                                </SelectValue>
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
                            <span>{t('sub.publish.fileSlugLabel')}</span>
                            <Input
                              aria-label={t('sub.publish.fileSlugLabel')}
                              data-testid="sub-profile-slug-input"
                              className="mono h-8 text-[12px]"
                              value={draft.fileSlug}
                              onChange={(e) => setDraft({ ...draft, fileSlug: e.target.value })}
                            />
                          </label>
                        </>
                      )}
                    </div>

                    {/* Region Auto-Groups Switch & Strict Policy Guard */}
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <div className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11.5px]">
                        <div className="flex flex-col">
                          <span className="font-medium text-[var(--rh-text-primary)]">
                            {t('sub.publish.regionAutoGroupsLabel')}
                          </span>
                          <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                            {t('sub.publish.regionAutoGroupsHint')}
                          </span>
                        </div>
                        <Switch
                          checked={Boolean(draft.regionAutoGroups)}
                          aria-label={t('sub.publish.regionAutoGroupsLabel')}
                          data-testid="sub-profile-region-auto"
                          onCheckedChange={(checked) =>
                            setDraft({ ...draft, regionAutoGroups: checked })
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
                            {assembledStrictCount > 0
                              ? t('sub.publish.strictReadyHint')
                              : t('sub.publish.strictGuardHint')}
                          </span>
                        </div>
                        <Badge
                          variant={assembledStrictCount === 0 ? 'warning' : 'success'}
                          className="shrink-0"
                        >
                          {assembledStrictCount === 0
                            ? t('sub.publish.strictLocked')
                            : t('sub.publish.strictPass')}
                        </Badge>
                      </div>
                    </div>

                    {/* Conditional Remote Quota Settings (ONLY visible when >= 1 external subscription node assembled) */}
                    {assembly?.hasExternalSubscription && (
                      <div
                        className="grid grid-cols-1 gap-2.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 p-2.5 sm:grid-cols-2"
                        data-testid="sub-remote-quota-settings"
                      >
                        <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                          <span>{t('sub.publish.quotaHeaderLabel')}</span>
                          <Select
                            value={draft.remoteQuotaHeaderMode || 'auto'}
                            onValueChange={(v) =>
                              v &&
                              setDraft({
                                ...draft,
                                remoteQuotaHeaderMode: v as RemoteQuotaHeaderMode,
                              })
                            }
                          >
                            <SelectTrigger
                              aria-label={t('sub.publish.quotaHeaderLabel')}
                              data-testid="sub-profile-quota-header-mode"
                              className="h-8 text-[12px]"
                            >
                              <SelectValue>
                                {quotaHeaderModeLabel(draft.remoteQuotaHeaderMode || 'auto')}
                              </SelectValue>
                            </SelectTrigger>
                            <SelectPopup>
                              <SelectItem value="auto">
                                {t('sub.publish.quotaHeaderAuto')}
                              </SelectItem>
                              <SelectItem value="tightest">
                                {t('sub.publish.quotaHeaderTightest')}
                              </SelectItem>
                              <SelectItem value="off">
                                {t('sub.publish.quotaHeaderOff')}
                              </SelectItem>
                              {assembly.includedSourceIds.length > 1 &&
                                assembly.includedSourceIds.map((sid) => (
                                  <SelectItem key={sid} value={sid}>
                                    {quotaHeaderModeLabel(sid)}
                                  </SelectItem>
                                ))}
                            </SelectPopup>
                          </Select>
                        </label>

                        <div className="flex items-center justify-between gap-2 self-end rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-[11.5px]">
                          <span className="font-medium text-[var(--rh-text-primary)]">
                            {t('sub.publish.injectRemoteQuotaNodesLabel')}
                          </span>
                          <Switch
                            checked={Boolean(draft.injectRemoteQuotaNodes)}
                            aria-label={t('sub.publish.injectRemoteQuotaNodesLabel')}
                            data-testid="sub-profile-inject-quota-nodes"
                            onCheckedChange={(checked) =>
                              setDraft({ ...draft, injectRemoteQuotaNodes: checked })
                            }
                          />
                        </div>
                      </div>
                    )}

                    {/* Publish Mode & Target Settings */}
                    <div className="flex flex-col gap-2.5 border-t border-[var(--rh-border-subtle)] pt-3">
                      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
                        <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                          <span>{t('sub.publish.modeLabel')}</span>
                          <Select
                            value={draft.publishMode}
                            onValueChange={(v) => {
                              if (!v) return;
                              setDraft({ ...draft, publishMode: v as PublishMode });
                              setRevealed(null);
                              setQrSvgDataUri('');
                            }}
                          >
                            <SelectTrigger
                              aria-label={t('sub.publish.modeLabel')}
                              data-testid="sub-profile-mode-select"
                              className="h-8 text-[12px]"
                            >
                              <SelectValue>
                                {localizePublishMode(locale, draft.publishMode)}
                              </SelectValue>
                            </SelectTrigger>
                            <SelectPopup>
                              <SelectItem value="cloudflare_worker">
                                {t('sub.publish.modeCloudflareWorker')}
                              </SelectItem>
                              <SelectItem value="sftp_static">
                                {t('sub.publish.modeSftpStatic')}
                              </SelectItem>
                              <SelectItem value="local_export">
                                {t('sub.publish.modeLocalExport')}
                              </SelectItem>
                            </SelectPopup>
                          </Select>
                        </label>

                        {draft.publishMode === 'cloudflare_worker' && (
                          <>
                            <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)]">
                              <span>{t('sub.publish.cfWorkerNameLabel')}</span>
                              <Input
                                aria-label={t('sub.publish.cfWorkerNameLabel')}
                                data-testid="sub-profile-cf-worker-name"
                                className="mono h-8 text-[11.5px]"
                                placeholder="routehelm-sub"
                                value={draft.cloudflareWorkerName ?? 'routehelm-sub'}
                                onChange={(e) =>
                                  setDraft({ ...draft, cloudflareWorkerName: e.target.value })
                                }
                              />
                            </label>

                            <label className="flex flex-col gap-1 text-[11px] text-[var(--rh-text-secondary)] sm:col-span-2">
                              <span>{t('sub.publish.cfCustomDomainLabel')}</span>
                              <Input
                                aria-label={t('sub.publish.cfCustomDomainLabel')}
                                data-testid="sub-profile-cf-custom-domain"
                                className="mono h-8 text-[11.5px]"
                                placeholder="sub.example.com"
                                value={draft.cloudflareCustomDomain ?? ''}
                                onChange={(e) =>
                                  setDraft({ ...draft, cloudflareCustomDomain: e.target.value })
                                }
                              />
                            </label>
                          </>
                        )}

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

                      {draft.publishMode === 'cloudflare_worker' && (
                        <div
                          className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/60 px-2.5 py-2 text-[11px]"
                          data-testid="sub-cf-readiness"
                        >
                          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                            <CloudIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                            {cloudflareConnectorItem?.status === 'ready' ||
                            cloudflareConnectorItem?.status === 'partial' ? (
                              <>
                                <Badge variant="success" className="px-1.5 py-0 text-[10px]">
                                  {t('sub.publish.cfReadyBadge')}
                                </Badge>
                                {cloudflareConnectorItem.accountLabel && (
                                  <span
                                    className={
                                      hasCjk(cloudflareConnectorItem.accountLabel)
                                        ? 'text-[var(--rh-text-secondary)]'
                                        : 'mono text-[var(--rh-text-secondary)]'
                                    }
                                  >
                                    {cloudflareConnectorItem.accountLabel}
                                  </span>
                                )}
                              </>
                            ) : (
                              <>
                                <Badge variant="warning" className="px-1.5 py-0 text-[10px]">
                                  {t('sub.publish.cfUnconfiguredBadge')}
                                </Badge>
                                {(onOpenCloudflareSetup || setupActions?.openConfigDrawer) && (
                                  <button
                                    type="button"
                                    data-testid="sub-cf-configure-link"
                                    onClick={handleOpenCloudflareConfig}
                                    className="cursor-pointer font-medium text-[var(--rh-brand-text)] underline-offset-2 hover:underline"
                                  >
                                    {t('sub.publish.cfConfigureLink')}
                                  </button>
                                )}
                              </>
                            )}
                          </div>
                          <span className="text-[var(--rh-text-muted)]">
                            {t('sub.publish.cfSingleLinkHint')}
                          </span>
                        </div>
                      )}
                    </div>
                  </CardContent>
                </Card>

                {/* Card 3: Client Delivery (Direct Scannable SVG QR + Copy Link + Rotate + Revoke) */}
                {(draft.publishMode === 'cloudflare_worker' ||
                  draft.publishMode === 'sftp_static') && (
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
                          disabled={Boolean(busyAction) || !draft.id}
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
                            setPendingRevoke(draft);
                          }}
                        >
                          <XCircleIcon className="h-3 w-3" />
                          {t('sub.publish.revokeBtn')}
                        </Button>
                      </div>
                    </CardHeader>
                    <CardContent className="flex flex-col gap-3 px-3.5 pb-3.5">
                      {draft.lastPublishedAt ? (
                        <div
                          className="flex flex-wrap items-start gap-4 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 p-3"
                          data-testid="sub-offline-qr-panel"
                        >
                          <div className="flex w-[176px] shrink-0 flex-col items-center gap-2">
                            <div className="flex h-[168px] w-[168px] items-center justify-center rounded-[var(--rh-radius-sm)] bg-white p-1.5 shadow-xs">
                              {qrSvgDataUri ? (
                                <img
                                  src={qrSvgDataUri}
                                  alt={t('sub.publish.qrAlt')}
                                  width={156}
                                  height={156}
                                  data-testid="sub-offline-qr-img"
                                  data-qr-mode={activeQrMode}
                                  className="block h-[156px] w-[156px]"
                                />
                              ) : qrLoading || revealLoading ? (
                                <Loader2 className="h-5 w-5 animate-spin text-[var(--rh-text-muted)]" />
                              ) : (
                                <span className="text-[11px] text-[var(--rh-text-muted)]">--</span>
                              )}
                            </div>

                            <SubscriptionQrModeSwitcher
                              locale={locale}
                              options={qrOptions}
                              activeMode={activeQrMode}
                              onSelect={handleSelectQrMode}
                              testIdPrefix="sub-qr-mode"
                              className="w-full"
                            />

                            <Button
                              type="button"
                              size="xs"
                              variant="primary"
                              disabled={Boolean(busyAction)}
                              data-testid="sub-copy-url-btn"
                              className="w-full"
                              onClick={() => void handleCopyUrl('url')}
                            >
                              {copiedWhich === 'url' ? (
                                <CheckIcon className="h-3 w-3" />
                              ) : (
                                <CopyIcon className="h-3 w-3" />
                              )}
                              {copiedWhich === 'url'
                                ? t('sub.publish.copiedBtn')
                                : t('sub.publish.copyLinkBtn')}
                            </Button>
                          </div>

                          <div className="flex min-w-[220px] flex-1 flex-col gap-2 text-[11.5px]">
                            <div className="flex flex-col gap-0.5">
                              <span className="text-[10.5px] text-[var(--rh-text-muted)]">
                                {t('sub.publish.maskedUrlLabel')}
                              </span>
                              <span
                                className="mono break-all text-[11.5px] text-[var(--rh-text-primary)]"
                                data-testid="sub-masked-url"
                              >
                                {stripCjkInMono(maskedUrl)}
                              </span>
                            </div>

                            <div className="text-[var(--rh-text-secondary)]">
                              {draft.publishMode === 'cloudflare_worker'
                                ? t('sub.publish.cfSingleLinkHint')
                                : t('sub.publish.qrScanHint')}
                            </div>

                            {draft.publishMode === 'sftp_static' && (
                              <div className="flex flex-wrap items-center gap-1.5">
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
                                ) : draft.targetFormat === 'uri_list' ? (
                                  <Button
                                    type="button"
                                    size="xs"
                                    variant="outline"
                                    disabled={Boolean(busyAction)}
                                    data-testid="sub-copy-shadowrocket-btn"
                                    onClick={() => void handleCopyUrl('shadowrocket')}
                                  >
                                    {copiedWhich === 'shadowrocket' ? (
                                      <CheckIcon className="h-3 w-3 text-[var(--rh-success)]" />
                                    ) : (
                                      <CopyIcon className="h-3 w-3" />
                                    )}
                                    {copiedWhich === 'shadowrocket'
                                      ? t('sub.publish.copiedBtn')
                                      : t('sub.publish.copyShadowrocketBtn')}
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
                              </div>
                            )}

                            {draft.lastSha256 && (
                              <div className="mono break-all text-[10.5px] text-[var(--rh-text-muted)]">
                                SHA-256: {stripCjkInMono(draft.lastSha256)}
                              </div>
                            )}
                          </div>
                        </div>
                      ) : (
                        <div
                          className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 px-3 py-3 text-[11.5px] text-[var(--rh-text-muted)]"
                          data-testid="sub-delivery-unpublished"
                        >
                          <span>{t('sub.publish.unpublishedDeliveryHint')}</span>
                          <span
                            className="mono text-[11px] text-[var(--rh-text-secondary)]"
                            data-testid="sub-masked-url"
                          >
                            {stripCjkInMono(maskedUrl)}
                          </span>
                        </div>
                      )}
                    </CardContent>
                  </Card>
                )}

                {/* On-Demand Profile Connectivity Result Card */}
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

                {/* Pre-Flight Compile & Redacted Preview Card */}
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

                      {/* Pre-Publish Gates */}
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

                      {/* 100% Redacted Preview */}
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

                {/* Publish History Table */}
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
        open={Boolean(pendingRevoke)}
        onOpenChange={(open) => {
          if (!open) {
            setPendingRevoke(null);
            setRevokeError('');
          }
        }}
        testId="sub-revoke-dialog"
        confirmVariant="danger"
        title={t('sub.publish.revokeConfirmTitle')}
        description={t('sub.publish.revokeConfirmDesc')}
        detail={
          pendingRevoke ? (
            <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[12px] font-medium text-[var(--rh-text-primary)]">
              {pendingRevoke.name}
            </div>
          ) : null
        }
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
        detail={
          pendingDelete ? (
            <div className="flex flex-col gap-2">
              <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[12px] font-medium text-[var(--rh-text-primary)]">
                {pendingDelete.name}
              </div>
              {isProfilePublished(pendingDelete) && (
                <Alert variant="warning" data-testid="sub-delete-profile-live-warning">
                  <AlertDescription>
                    {t('sub.publish.deleteConfirmLiveWarning')}
                  </AlertDescription>
                </Alert>
              )}
            </div>
          ) : null
        }
        confirmLabel={t('sub.publish.deleteProfileBtn')}
        cancelLabel={t('host.add.cancel')}
        error={deleteError || null}
        onConfirm={confirmDeleteProfile}
      />
    </div>
  );
}
