import {
  DownloadIcon,
  GlobeIcon,
  Loader2,
  PlusIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  StarIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useMemo, useState } from 'react';
import {
  Alert,
  AlertDescription,
  Badge,
  Button,
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Textarea,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  DETOUR_RELAY_GROUP_SENTINEL,
  NODE_SOURCE_TYPES,
  NODE_TIERS,
  PROXY_PROTOCOLS,
  SAFE_SOURCE_DEFAULT_TIERS,
  isPlaintextResidentialProtocol,
  normalizeDetourNodeId,
  type ImportNodesInput,
  type ImportNodesResult,
  type NodeSourceType,
  type NodeStatus,
  type NodeTier,
  type ProxyNode,
  type ProxyProtocol,
  type SourceDefaultTier,
  type SubscriptionSource,
} from '@/lib/subscription-types';

const FILTER_ALL = '__all__';
const DETOUR_NONE = '__none__';

export interface NodesPoolTabProps {
  locale: string;
  nodes: ProxyNode[];
  sources: SubscriptionSource[];
  hosts?: HostRecord[];
  loading?: boolean;
  onUpdateNodeTier: (id: string, tier: NodeTier, confirmStrict: boolean) => Promise<void>;
  onSetHostPrimary: (hostId: string, nodeId: string) => Promise<void>;
  onSaveNode: (node: ProxyNode) => Promise<void>;
  onDeleteNode: (id: string) => Promise<void>;
  onImportText: (input: ImportNodesInput) => Promise<ImportNodesResult>;
  onJumpToHost?: (hostId: string) => void;
  onOpenSources?: () => void;
}

export function localizeTierLabel(locale: string, tier: NodeTier): string {
  switch (tier) {
    case 'strict':
      return translate(locale, 'sub.tier.strict');
    case 'quality':
      return translate(locale, 'sub.tier.quality');
    case 'proxy':
      return translate(locale, 'sub.tier.proxy');
    case 'download':
      return translate(locale, 'sub.tier.download');
    case 'disabled':
      return translate(locale, 'sub.tier.disabled');
  }
}

export function tierBadgeVariant(
  tier: NodeTier,
): 'success' | 'primary' | 'neutral' | 'warning' | 'danger' {
  switch (tier) {
    case 'strict':
      return 'success';
    case 'quality':
      return 'primary';
    case 'download':
      return 'warning';
    case 'disabled':
      return 'danger';
    default:
      return 'neutral';
  }
}

function localizeSourceType(locale: string, st: NodeSourceType): string {
  switch (st) {
    case 'self_hosted':
      return translate(locale, 'sub.sourceType.selfHosted');
    case 'subscription':
      return translate(locale, 'sub.sourceType.subscription');
    case 'manual':
      return translate(locale, 'sub.sourceType.manual');
  }
}

function localizeNodeStatus(locale: string, status: NodeStatus): string {
  switch (status) {
    case 'active':
      return translate(locale, 'sub.status.active');
    case 'degraded':
      return translate(locale, 'sub.status.degraded');
    case 'dead':
      return translate(locale, 'sub.status.dead');
    case 'disabled':
      return translate(locale, 'sub.status.disabled');
  }
}

function statusBadgeVariant(status: NodeStatus): 'success' | 'warning' | 'danger' | 'neutral' {
  switch (status) {
    case 'active':
      return 'success';
    case 'degraded':
      return 'warning';
    case 'dead':
      return 'danger';
    default:
      return 'neutral';
  }
}

export function protocolDisplay(proto: ProxyProtocol | string): string {
  switch (proto.toLowerCase()) {
    case 'vless':
      return 'VLESS';
    case 'anytls':
      return 'AnyTLS';
    case 'hysteria2':
      return 'Hysteria2';
    case 'trojan':
      return 'Trojan';
    case 'shadowsocks':
      return 'SS';
    case 'vmess':
      return 'VMess';
    case 'tuic':
      return 'TUIC';
    case 'http':
      return 'HTTP';
    case 'socks':
    case 'socks5':
      return 'SOCKS5';
    default:
      return proto.toUpperCase();
  }
}

export function NodesPoolTab({
  locale,
  nodes,
  sources,
  loading = false,
  onUpdateNodeTier,
  onSetHostPrimary,
  onSaveNode,
  onDeleteNode,
  onImportText,
  onOpenSources,
}: NodesPoolTabProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);

  const [sourceFilter, setSourceFilter] = useState<string>(FILTER_ALL);
  const [tierFilter, setTierFilter] = useState<string>(FILTER_ALL);
  const [protocolFilter, setProtocolFilter] = useState<string>(FILTER_ALL);
  const [search, setSearch] = useState('');
  const [busyNodeId, setBusyNodeId] = useState<string | null>(null);
  const [actionError, setActionError] = useState('');
  const [actionSuccess, setActionSuccess] = useState('');

  // Confirm strict tier promotion dialog
  const [pendingStrictNode, setPendingStrictNode] = useState<ProxyNode | null>(null);
  const [strictError, setStrictError] = useState('');

  // Confirm node delete dialog
  const [pendingDeleteNode, setPendingDeleteNode] = useState<ProxyNode | null>(null);
  const [deleteError, setDeleteError] = useState('');

  // Manual URI import modal
  const [importOpen, setImportOpen] = useState(false);
  const [importRawText, setImportRawText] = useState('');
  const [importTier, setImportTier] = useState<SourceDefaultTier>('proxy');
  const [importPrefix, setImportPrefix] = useState('');
  const [importBusy, setImportBusy] = useState(false);
  const [importError, setImportError] = useState('');

  const sourceNameById = useMemo(
    () => new Map(sources.map((s) => [s.id, s.name])),
    [sources],
  );

  const filteredNodes = useMemo(() => {
    const q = search.trim().toLowerCase();
    return nodes.filter((n) => {
      if (sourceFilter !== FILTER_ALL && n.sourceType !== sourceFilter) return false;
      if (tierFilter !== FILTER_ALL && n.tier !== tierFilter) return false;
      if (protocolFilter !== FILTER_ALL && n.protocol !== protocolFilter) return false;
      if (q) {
        const hay = `${n.name} ${n.server} ${n.protocol} ${protocolDisplay(n.protocol)} ${n.region ?? ''} ${n.tags.join(' ')} ${n.ipQualitySummary ?? ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [nodes, sourceFilter, tierFilter, protocolFilter, search]);

  const tierSummary = useMemo(() => {
    const counts: Record<NodeTier, number> = {
      strict: 0,
      quality: 0,
      proxy: 0,
      download: 0,
      disabled: 0,
    };
    for (const n of nodes) {
      counts[n.tier] = (counts[n.tier] ?? 0) + 1;
    }
    return counts;
  }, [nodes]);

  const handleTierSelect = async (node: ProxyNode, nextTier: NodeTier) => {
    if (nextTier === node.tier) return;
    setActionError('');
    setActionSuccess('');
    if (nextTier === 'strict') {
      setStrictError('');
      setPendingStrictNode(node);
      return;
    }
    setBusyNodeId(node.id);
    try {
      await onUpdateNodeTier(node.id, nextTier, false);
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyNodeId(null);
    }
  };

  const confirmStrictPromotion = async () => {
    if (!pendingStrictNode) return;
    setStrictError('');
    setBusyNodeId(pendingStrictNode.id);
    try {
      await onUpdateNodeTier(pendingStrictNode.id, 'strict', true);
      setPendingStrictNode(null);
    } catch (e) {
      setStrictError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyNodeId(null);
    }
  };

  const handleSetPrimary = async (node: ProxyNode) => {
    if (!node.hostId || node.isPrimary) return;
    setActionError('');
    setBusyNodeId(node.id);
    try {
      await onSetHostPrimary(node.hostId, node.id);
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyNodeId(null);
    }
  };

  const handleDetourChange = async (node: ProxyNode, nextDetour: string) => {
    const normalized = nextDetour === DETOUR_NONE ? '' : normalizeDetourNodeId(nextDetour);
    if (isPlaintextResidentialProtocol(node.protocol) && !normalized) {
      setActionError(t('sub.nodes.plaintextRelayGuardError'));
      return;
    }
    if (normalizeDetourNodeId(node.detourNodeId) === normalized) return;
    setActionError('');
    setBusyNodeId(node.id);
    try {
      await onSaveNode({ ...node, detourNodeId: normalized });
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyNodeId(null);
    }
  };

  const confirmDeleteNode = async () => {
    if (!pendingDeleteNode) return;
    setDeleteError('');
    setBusyNodeId(pendingDeleteNode.id);
    try {
      await onDeleteNode(pendingDeleteNode.id);
      setPendingDeleteNode(null);
    } catch (e) {
      setDeleteError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyNodeId(null);
    }
  };

  const closeImportModal = (nextOpen: boolean) => {
    if (!nextOpen && importBusy) return;
    setImportOpen(nextOpen);
    if (!nextOpen) {
      setImportRawText('');
      setImportPrefix('');
      setImportError('');
    }
  };

  const handleImportSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!importRawText.trim()) {
      setImportError(t('sub.nodes.importEmptyError'));
      return;
    }
    setImportBusy(true);
    setImportError('');
    setActionError('');
    try {
      const res = await onImportText({
        rawText: importRawText,
        defaultTier: importTier,
        namePrefix: importPrefix.trim() || undefined,
      });
      setActionSuccess(
        t('sub.nodes.importSuccess').replace('{{count}}', String(res.importedCount)),
      );
      setImportRawText('');
      setImportPrefix('');
      setImportOpen(false);
    } catch (err) {
      setImportError(err instanceof Error ? err.message : String(err));
    } finally {
      setImportBusy(false);
    }
  };

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="sub-nodes-tab"
    >
      {/* Top Tier Counters & Pure Filter Bar (no connector buttons; API connectors are driven via AI Assistant) */}
      <div className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            {NODE_TIERS.map((tier) => (
              <button
                key={tier}
                type="button"
                data-testid={`sub-tier-pill-${tier}`}
                onClick={() => setTierFilter((prev) => (prev === tier ? FILTER_ALL : tier))}
                className={`inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors ${
                  tierFilter === tier
                    ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                    : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)]'
                }`}
              >
                <span>{localizeTierLabel(locale, tier)}</span>
                <span className="mono text-[10.5px] font-semibold">{tierSummary[tier]}</span>
              </button>
            ))}
          </div>

          <Button
            type="button"
            size="sm"
            variant="primary"
            data-testid="sub-open-import-uri-btn"
            onClick={() => {
              setImportError('');
              setImportOpen(true);
            }}
          >
            <PlusIcon className="h-3.5 w-3.5" />
            {t('sub.nodes.importUriBtn')}
          </Button>
        </div>

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
          <div className="relative min-w-0">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-[var(--rh-text-muted)]" />
            <Input
              aria-label={t('sub.nodes.searchPlaceholder')}
              data-testid="sub-nodes-search"
              placeholder={t('sub.nodes.searchPlaceholder')}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              className="h-8 pl-8 text-[12px]"
            />
          </div>

          <Select value={sourceFilter} onValueChange={(v) => v && setSourceFilter(v)}>
            <SelectTrigger
              aria-label={t('sub.nodes.filterSource')}
              data-testid="sub-filter-source"
              className="h-8 text-[12px]"
            >
              <SelectValue>
                {sourceFilter === FILTER_ALL
                  ? t('sub.nodes.allSources')
                  : localizeSourceType(locale, sourceFilter as NodeSourceType)}
              </SelectValue>
            </SelectTrigger>
            <SelectPopup>
              <SelectItem value={FILTER_ALL}>{t('sub.nodes.allSources')}</SelectItem>
              {NODE_SOURCE_TYPES.map((st) => (
                <SelectItem key={st} value={st}>
                  {localizeSourceType(locale, st)}
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>

          <Select value={tierFilter} onValueChange={(v) => v && setTierFilter(v)}>
            <SelectTrigger
              aria-label={t('sub.nodes.filterTier')}
              data-testid="sub-filter-tier"
              className="h-8 text-[12px]"
            >
              <SelectValue>
                {tierFilter === FILTER_ALL
                  ? t('sub.nodes.allTiers')
                  : localizeTierLabel(locale, tierFilter as NodeTier)}
              </SelectValue>
            </SelectTrigger>
            <SelectPopup>
              <SelectItem value={FILTER_ALL}>{t('sub.nodes.allTiers')}</SelectItem>
              {NODE_TIERS.map((tier) => (
                <SelectItem key={tier} value={tier}>
                  {localizeTierLabel(locale, tier)}
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>

          <Select value={protocolFilter} onValueChange={(v) => v && setProtocolFilter(v)}>
            <SelectTrigger
              aria-label={t('sub.nodes.filterProtocol')}
              data-testid="sub-filter-protocol"
              className="h-8 text-[12px]"
            >
              <SelectValue>
                {protocolFilter === FILTER_ALL
                  ? t('sub.nodes.allProtocols')
                  : protocolDisplay(protocolFilter as ProxyProtocol)}
              </SelectValue>
            </SelectTrigger>
            <SelectPopup>
              <SelectItem value={FILTER_ALL}>{t('sub.nodes.allProtocols')}</SelectItem>
              {PROXY_PROTOCOLS.map((proto) => (
                <SelectItem key={proto} value={proto}>
                  {protocolDisplay(proto)}
                </SelectItem>
              ))}
            </SelectPopup>
          </Select>
        </div>
      </div>

      {actionError && (
        <Alert variant="danger" data-testid="sub-nodes-error">
          <AlertDescription>{actionError}</AlertDescription>
        </Alert>
      )}
      {actionSuccess && (
        <Alert variant="success" data-testid="sub-nodes-success">
          <AlertDescription>{actionSuccess}</AlertDescription>
        </Alert>
      )}

      {/* Nodes Pool List */}
      <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)]">
        <ScrollArea className="min-h-0 flex-1">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-12 text-[12px] text-[var(--rh-text-muted)]">
              <Loader2 className="h-4 w-4 animate-spin" />
              <span>{t('sub.common.loading')}</span>
            </div>
          ) : filteredNodes.length === 0 ? (
            <div
              className="flex flex-col items-center justify-center gap-2 py-14 text-center"
              data-testid="sub-nodes-empty"
            >
              <GlobeIcon className="h-7 w-7 text-[var(--rh-text-muted)] opacity-60" />
              <div className="text-[13px] font-medium text-[var(--rh-text-primary)]">
                {t('sub.nodes.emptyTitle')}
              </div>
              <div className="max-w-[380px] text-[12px] text-[var(--rh-text-muted)]">
                {t('sub.nodes.emptyDesc')}
              </div>
            </div>
          ) : (
            <div className="divide-y divide-[var(--rh-border-subtle)]">
              {filteredNodes.map((node) => {
                const isBusy = busyNodeId === node.id;
                const srcName = node.subscriptionId
                  ? sourceNameById.get(node.subscriptionId)
                  : undefined;
                const multiplierText = (node.multiplier ?? '').trim();
                const isResidential = isPlaintextResidentialProtocol(node.protocol);
                const normDetour = normalizeDetourNodeId(node.detourNodeId);
                const isRelayGroup = normDetour === DETOUR_RELAY_GROUP_SENTINEL;
                const detourCandidates = nodes.filter(
                  (c) =>
                    c.id !== node.id &&
                    c.status !== 'dead' &&
                    c.tier !== 'disabled' &&
                    (!isPlaintextResidentialProtocol(c.protocol) || c.id === normDetour) &&
                    (!normalizeDetourNodeId(c.detourNodeId) || c.id === normDetour),
                );
                const activeDetour = detourCandidates.find((c) => c.id === normDetour);
                const selectDetourVal = isRelayGroup
                  ? DETOUR_RELAY_GROUP_SENTINEL
                  : normDetour || DETOUR_NONE;

                return (
                  <div
                    key={node.id}
                    data-testid={`sub-node-row-${node.id}`}
                    className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 px-3 py-2.5 transition-colors hover:bg-[var(--rh-bg-subtle)]/70"
                  >
                    {/* Left: Primary Star + Identity + Source Badge */}
                    <div className="flex min-w-[230px] flex-1 items-start gap-2">
                      {node.sourceType === 'self_hosted' && node.hostId ? (
                        <button
                          type="button"
                          disabled={isBusy}
                          aria-label={t('sub.nodes.primaryToggleLabel')}
                          aria-pressed={node.isPrimary}
                          title={
                            node.isPrimary
                              ? t('sub.nodes.primaryActiveTitle')
                              : t('sub.nodes.primarySetTitle')
                          }
                          data-testid={`sub-node-primary-${node.id}`}
                          onClick={() => void handleSetPrimary(node)}
                          className={`mt-0.5 inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded-[var(--rh-radius-sm)] border transition-colors ${
                            node.isPrimary
                              ? 'border-[var(--rh-warning)]/50 bg-[var(--rh-warning-soft)] text-[var(--rh-warning)]'
                              : 'border-transparent text-[var(--rh-text-muted)] hover:border-[var(--rh-border-subtle)] hover:text-[var(--rh-text-primary)]'
                          }`}
                        >
                          <StarIcon
                            className="h-3.5 w-3.5"
                            fill={node.isPrimary ? 'currentColor' : 'none'}
                          />
                        </button>
                      ) : (
                        <span className="mt-0.5 inline-flex h-6 w-6 shrink-0 items-center justify-center text-[var(--rh-text-muted)]">
                          <GlobeIcon className="h-3.5 w-3.5" />
                        </span>
                      )}

                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="truncate text-[12.5px] font-semibold text-[var(--rh-text-primary)]">
                            {node.name}
                          </span>
                          {node.region && (
                            <Badge
                              variant="neutral"
                              className={
                                Array.from(node.region).every((ch) => ch.charCodeAt(0) <= 0x7f)
                                  ? 'mono px-1.5 py-0 text-[10px]'
                                  : 'px-1.5 py-0 text-[10px]'
                              }
                            >
                              {node.region}
                            </Badge>
                          )}
                          <Badge
                            variant={statusBadgeVariant(node.status)}
                            className="px-1.5 py-0 text-[10px]"
                          >
                            {localizeNodeStatus(locale, node.status)}
                          </Badge>
                          {node.sourceType === 'subscription' && (
                            <button
                              type="button"
                              data-testid={`sub-node-source-jump-${node.id}`}
                              onClick={() => onOpenSources?.()}
                              className="inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-1.5 py-0 text-[10px] font-medium text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary-border)] hover:bg-[var(--rh-primary-soft)] hover:text-[var(--rh-brand-text)]"
                            >
                              <span>
                                {srcName
                                  ? `${t('sub.nodes.airportPrefix')} · ${srcName}`
                                  : t('sub.nodes.airportPrefix')}
                              </span>
                            </button>
                          )}
                          {multiplierText && (
                            <Badge
                              variant="warning"
                              data-testid={`sub-node-multiplier-${node.id}`}
                              className={
                                hasCjk(multiplierText)
                                  ? 'px-1.5 py-0 text-[10px]'
                                  : 'mono px-1.5 py-0 text-[10px]'
                              }
                            >
                              {hasCjk(multiplierText)
                                ? multiplierText
                                : stripCjkInMono(multiplierText)}
                            </Badge>
                          )}
                          {isResidential && (
                            <Badge
                              variant="primary"
                              className="px-1.5 py-0 text-[10px]"
                              title={t('sub.nodes.plaintextRelayGuardHint')}
                            >
                              {t('sub.nodes.residentialBadge')}
                            </Badge>
                          )}
                        </div>

                        <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--rh-text-muted)]">
                          <span className="mono rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-muted)] px-1.5 py-0 text-[10.5px] font-medium text-[var(--rh-text-primary)]">
                            {stripCjkInMono(protocolDisplay(node.protocol))}
                          </span>
                          <span className="mono truncate text-[10.5px] text-[var(--rh-text-secondary)]">
                            {stripCjkInMono(`${node.server}:${node.port}`)}
                          </span>
                          {node.ipQualitySummary && (
                            <span className="truncate text-[10.5px] text-[var(--rh-text-muted)]">
                              · {node.ipQualitySummary}
                            </span>
                          )}
                        </div>
                      </div>
                    </div>

                    {/* Middle: Strict-ASCII Performance Metrics */}
                    <div className="flex shrink-0 items-center gap-2 text-[11px]">
                      <div className="flex min-w-[78px] flex-col items-end">
                        <span className="mono font-medium text-[var(--rh-text-primary)]">
                          {node.rttMs > 0 ? `${node.rttMs} ms` : '-- ms'}
                        </span>
                        <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                          {node.throughputMbps > 0 ? `${node.throughputMbps} Mbps` : '-- Mbps'}
                        </span>
                      </div>
                    </div>

                    {/* Right: Detour (Direct | Follow Relay Group | Specific Transit Node) + Tier Select + Delete */}
                    <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                      <div className="w-[152px]">
                        <Select
                          value={selectDetourVal}
                          disabled={isBusy}
                          onValueChange={(v) => v && void handleDetourChange(node, v)}
                        >
                          <SelectTrigger
                            aria-label={t('sub.nodes.detourLabel')}
                            data-testid={`sub-node-detour-${node.id}`}
                            className="h-7 text-[11px]"
                          >
                            <SelectValue>
                              {isRelayGroup
                                ? t('sub.nodes.detourRelayGroup')
                                : activeDetour
                                  ? activeDetour.name
                                  : t('sub.nodes.detourNone')}
                            </SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            <SelectItem value={DETOUR_NONE} disabled={isResidential}>
                              {isResidential
                                ? `${t('sub.nodes.detourNone')} (${t('sub.nodes.detourDirectBlockedShort')})`
                                : t('sub.nodes.detourNone')}
                            </SelectItem>
                            <SelectItem value={DETOUR_RELAY_GROUP_SENTINEL}>
                              {t('sub.nodes.detourRelayGroup')}
                            </SelectItem>
                            {detourCandidates.map((c) => (
                              <SelectItem key={c.id} value={c.id}>
                                {c.name}
                              </SelectItem>
                            ))}
                          </SelectPopup>
                        </Select>
                      </div>

                      <div className="w-[104px]">
                        <Select
                          value={node.tier}
                          disabled={isBusy}
                          onValueChange={(v) => v && void handleTierSelect(node, v as NodeTier)}
                        >
                          <SelectTrigger
                            aria-label={t('sub.nodes.tierLabel')}
                            data-testid={`sub-node-tier-${node.id}`}
                            className="h-7 text-[11px]"
                          >
                            <SelectValue>
                              <Badge
                                variant={tierBadgeVariant(node.tier)}
                                className="px-1.5 py-0 text-[10px]"
                              >
                                {localizeTierLabel(locale, node.tier)}
                              </Badge>
                            </SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            {NODE_TIERS.map((tier) => (
                              <SelectItem key={tier} value={tier}>
                                {localizeTierLabel(locale, tier)}
                              </SelectItem>
                            ))}
                          </SelectPopup>
                        </Select>
                      </div>

                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        disabled={isBusy}
                        aria-label={t('sub.nodes.deleteBtn')}
                        data-testid={`sub-node-delete-${node.id}`}
                        className="h-7 w-7 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                        onClick={() => {
                          setDeleteError('');
                          setPendingDeleteNode(node);
                        }}
                      >
                        <Trash2Icon className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </ScrollArea>
      </div>

      {/* Confirm Strict Tier Promotion Dialog (HARD SECURITY GUARD) */}
      <ConfirmDialog
        open={Boolean(pendingStrictNode)}
        onOpenChange={(open) => {
          if (!open) {
            setPendingStrictNode(null);
            setStrictError('');
          }
        }}
        testId="sub-strict-confirm-dialog"
        confirmVariant="primary"
        title={t('sub.nodes.strictConfirmTitle')}
        description={t('sub.nodes.strictConfirmDesc')}
        confirmLabel={t('sub.nodes.strictConfirmBtn')}
        cancelLabel={t('host.add.cancel')}
        error={strictError || null}
        detail={
          pendingStrictNode ? (
            <div className="flex flex-col gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-warning)]/40 bg-[var(--rh-warning-soft)] p-2.5 text-[11.5px]">
              <div className="flex items-center gap-1.5 font-semibold text-[var(--rh-text-primary)]">
                <ShieldAlertIcon className="h-4 w-4 shrink-0 text-[var(--rh-warning)]" />
                <span>{pendingStrictNode.name}</span>
              </div>
              <div className="mono text-[11px] text-[var(--rh-text-secondary)]">
                {stripCjkInMono(
                  `${protocolDisplay(pendingStrictNode.protocol)} | ${pendingStrictNode.server}:${pendingStrictNode.port}`,
                )}
              </div>
              {pendingStrictNode.sourceType !== 'self_hosted' && (
                <div className="text-[11px] font-medium text-[var(--rh-danger)]">
                  {t('sub.nodes.strictExternalWarning')}
                </div>
              )}
            </div>
          ) : null
        }
        onConfirm={confirmStrictPromotion}
      />

      {/* Confirm Delete Node Dialog */}
      <ConfirmDialog
        open={Boolean(pendingDeleteNode)}
        onOpenChange={(open) => {
          if (!open) {
            setPendingDeleteNode(null);
            setDeleteError('');
          }
        }}
        testId="sub-delete-node-dialog"
        confirmVariant="danger"
        title={t('sub.nodes.deleteConfirmTitle')}
        description={t('sub.nodes.deleteConfirmDesc')}
        confirmLabel={t('sub.nodes.deleteBtn')}
        cancelLabel={t('host.add.cancel')}
        error={deleteError || null}
        detail={
          pendingDeleteNode ? (
            <div className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-2 text-[12px]">
              <div className="font-medium text-[var(--rh-text-primary)]">
                {pendingDeleteNode.name}
              </div>
              <div className="mono text-[11px] text-[var(--rh-text-muted)]">
                {stripCjkInMono(`${pendingDeleteNode.server}:${pendingDeleteNode.port}`)}
              </div>
            </div>
          ) : null
        }
        onConfirm={confirmDeleteNode}
      />

      {/* Manual URI Paste Import Dialog (supports encrypted URIs + HTTP/SOCKS5 static residential) */}
      <Dialog open={importOpen} onOpenChange={closeImportModal}>
        <DialogPopup
          className="max-w-[560px]"
          showCloseButton={!importBusy}
          closeLabel={t('host.add.cancel')}
          data-testid="sub-import-uri-dialog"
        >
          <form onSubmit={(e) => void handleImportSubmit(e)} className="flex flex-col">
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <DownloadIcon className="h-4 w-4 text-[var(--rh-primary)]" />
                <span>{t('sub.nodes.importDialogTitle')}</span>
              </DialogTitle>
              <DialogDescription>{t('sub.nodes.importDialogDesc')}</DialogDescription>
            </DialogHeader>

            <div className="flex flex-col gap-3 px-4 py-3">
              {importError && (
                <Alert variant="danger" data-testid="sub-import-uri-error">
                  <AlertDescription>{importError}</AlertDescription>
                </Alert>
              )}

              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('sub.nodes.importRawLabel')}</span>
                <Textarea
                  rows={5}
                  aria-label={t('sub.nodes.importRawLabel')}
                  data-testid="sub-import-uri-textarea"
                  placeholder={
                    'vless://...\nanytls://...\nhttp://user:pass@154.12.x.x:8080#US-Static-Home\nsocks5://user:pass@154.12.x.x:1080#US-SOCKS5'
                  }
                  value={importRawText}
                  onChange={(e) => setImportRawText(e.target.value)}
                  className="text-[11.5px]"
                />
                <span className="inline-flex items-center gap-1 text-[10.5px] text-[var(--rh-text-muted)]">
                  <ShieldCheckIcon className="h-3 w-3 shrink-0 text-[var(--rh-primary)]" />
                  <span>{t('sub.nodes.plaintextRelayGuardHint')}</span>
                </span>
              </label>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.defaultTierLabel')}</span>
                  <Select
                    value={importTier}
                    onValueChange={(v) => v && setImportTier(v as SourceDefaultTier)}
                  >
                    <SelectTrigger
                      aria-label={t('sub.sources.defaultTierLabel')}
                      data-testid="sub-import-tier-select"
                    >
                      <SelectValue>{localizeTierLabel(locale, importTier)}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {SAFE_SOURCE_DEFAULT_TIERS.map((tier) => (
                        <SelectItem key={tier} value={tier}>
                          {localizeTierLabel(locale, tier)}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                </label>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('sub.sources.namePrefixLabel')}</span>
                  <Input
                    aria-label={t('sub.sources.namePrefixLabel')}
                    data-testid="sub-import-prefix-input"
                    placeholder="MAN-"
                    value={importPrefix}
                    onChange={(e) => setImportPrefix(e.target.value)}
                  />
                </label>
              </div>
            </div>

            <DialogFooter>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={importBusy}
                onClick={() => closeImportModal(false)}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={importBusy}
                data-testid="sub-import-uri-submit"
              >
                {importBusy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('sub.nodes.importSubmitBtn')}
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>
    </div>
  );
}
