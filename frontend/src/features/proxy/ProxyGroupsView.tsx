import {
  ArrowUpDownIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  Loader2,
  RefreshCwIcon,
  ShieldCheckIcon,
  ZapIcon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useState } from 'react';
import {
  Badge,
  Button,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
} from '@/components/ui';
import {
  isPureAscii,
  safeMonoAscii,
  tFallback,
  type ProxyGroupDTO,
  type ProxyGroupNodeDTO,
} from '@/lib/proxy-types';

export interface ProxyGroupsViewProps {
  locale: string;
  groups: ProxyGroupDTO[];
  loading?: boolean;
  onRefresh: () => void | Promise<void>;
  onSelectNode: (groupName: string, nodeName: string) => void | Promise<void>;
  onTestNode: (nodeName: string) => void | Promise<void>;
  onTestGroup: (groupName: string) => void | Promise<void>;
  onJumpToHost?: (hostId: string) => void;
}

const DISPLAY_TYPE_MAP: Record<string, string> = {
  vless: 'VLESS',
  vmess: 'VMess',
  shadowsocks: 'Shadowsocks',
  ss: 'Shadowsocks',
  shadowsocksr: 'ShadowsocksR',
  ssr: 'ShadowsocksR',
  anytls: 'AnyTLS',
  hysteria: 'Hysteria',
  hysteria2: 'Hysteria2',
  hy2: 'Hysteria2',
  trojan: 'Trojan',
  tuic: 'TUIC',
  wireguard: 'WireGuard',
  wg: 'WireGuard',
  socks: 'SOCKS',
  socks5: 'SOCKS5',
  http: 'HTTP',
  https: 'HTTPS',
  direct: 'Direct',
  block: 'Block',
  dns: 'DNS',
  selector: 'Selector',
  urltest: 'URLTest',
  'url-test': 'URLTest',
  fallback: 'Fallback',
  loadbalance: 'LoadBalance',
  'load-balance': 'LoadBalance',
  ssh: 'SSH',
  tor: 'Tor',
  shadowtls: 'ShadowTLS',
  tailscale: 'Tailscale',
};

export function proxyDisplayType(raw?: string | null): string {
  const clean = (raw ?? '').trim();
  if (!clean) return 'Outbound';
  const slashIdx = clean.indexOf('/');
  if (slashIdx > 0) {
    const head = clean.slice(0, slashIdx).trim();
    const rest = clean.slice(slashIdx + 1).trim();
    const mappedHead = DISPLAY_TYPE_MAP[head.toLowerCase()] ?? head;
    return rest ? `${mappedHead} / ${rest}` : mappedHead;
  }
  return DISPLAY_TYPE_MAP[clean.toLowerCase()] ?? clean;
}

function rttToneClass(delayMs: number): string {
  if (!delayMs || delayMs <= 0) return 'text-[var(--rh-text-muted)]';
  if (delayMs < 800) return 'text-[var(--rh-success)]';
  if (delayMs < 1500) return 'text-[var(--rh-warning)]';
  return 'text-[var(--rh-danger)]';
}

function rttDotClass(delayMs: number): string {
  if (!delayMs || delayMs <= 0) {
    return 'border border-[var(--rh-border-default)] bg-[var(--rh-bg-muted)]';
  }
  if (delayMs < 800) return 'bg-[var(--rh-success)]';
  if (delayMs < 1500) return 'bg-[var(--rh-warning)]';
  return 'bg-[var(--rh-danger)]';
}

function sortNodesByRtt(nodes: ProxyGroupNodeDTO[], enabled: boolean): ProxyGroupNodeDTO[] {
  if (!enabled) return nodes;
  return [...nodes].sort((a, b) => {
    const da = a.delayMs > 0 ? a.delayMs : Number.MAX_SAFE_INTEGER;
    const db = b.delayMs > 0 ? b.delayMs : Number.MAX_SAFE_INTEGER;
    if (da !== db) return da - db;
    return a.name.localeCompare(b.name);
  });
}

function ProxyGroupsViewImpl({
  locale,
  groups,
  loading,
  onRefresh,
  onSelectNode,
  onTestNode,
  onTestGroup,
  onJumpToHost,
}: ProxyGroupsViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [sortByLatency, setSortByLatency] = useState(false);
  const [collapsedMap, setCollapsedMap] = useState<Record<string, boolean>>({});
  const [testingGroups, setTestingGroups] = useState<Record<string, boolean>>({});
  const [testingNodes, setTestingNodes] = useState<Record<string, boolean>>({});

  const handleTestGroup = async (groupName: string) => {
    setTestingGroups((prev) => ({ ...prev, [groupName]: true }));
    try {
      await onTestGroup(groupName);
    } finally {
      setTestingGroups((prev) => ({ ...prev, [groupName]: false }));
    }
  };

  const handleTestNode = async (e: React.MouseEvent, nodeName: string) => {
    e.stopPropagation();
    setTestingNodes((prev) => ({ ...prev, [nodeName]: true }));
    try {
      await onTestNode(nodeName);
    } finally {
      setTestingNodes((prev) => ({ ...prev, [nodeName]: false }));
    }
  };

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.groups.aria', '代理策略组', 'Proxy Groups')}
      data-testid="proxy-view-groups"
    >
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="text-[12px] text-[var(--rh-text-muted)]">
          {t(
            'proxy.groups.summary',
            '共 {{count}} 个策略组，点击节点切换出站或点击延迟测速',
            '{{count}} groups · click a node to switch or click RTT to ping',
            { count: groups.length },
          )}
        </div>
        <div className="flex items-center gap-1.5">
          <Button
            size="xs"
            variant={sortByLatency ? 'primary' : 'default'}
            data-testid="proxy-groups-sort-rtt"
            onClick={() => setSortByLatency((v) => !v)}
          >
            <ArrowUpDownIcon className="h-3 w-3" />
            <span>{t('proxy.groups.sortRtt', '按延迟排序', 'Sort by RTT')}</span>
          </Button>
          <Button
            size="xs"
            variant="ghost"
            disabled={loading}
            data-testid="proxy-groups-refresh"
            onClick={() => void onRefresh()}
          >
            <RefreshCwIcon className={loading ? 'h-3 w-3 animate-spin' : 'h-3 w-3'} />
            <span>{t('proxy.common.refresh', '刷新', 'Refresh')}</span>
          </Button>
        </div>
      </div>

      {groups.length === 0 ? (
        <div className="rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-8 text-center text-[12.5px] text-[var(--rh-text-muted)] shadow-[var(--rh-shadow-card)]">
          {t('proxy.groups.empty', '暂无可用策略组，请先启动本机代理内核。', 'No outbound groups available. Start the local proxy first.')}
        </div>
      ) : (
        groups.map((group) => {
          const isOpen = !collapsedMap[group.name];
          const isStrict = group.name.toLowerCase() === 'strict';
          const isSelectable = group.type.toLowerCase() === 'selector';
          const isTestingGroup = Boolean(testingGroups[group.name]);
          const renderedNodes = sortNodesByRtt(group.nodes, sortByLatency);
          const groupTypeLabel = proxyDisplayType(group.type);

          return (
            <Collapsible
              key={group.name}
              open={isOpen}
              onOpenChange={(open) =>
                setCollapsedMap((prev) => ({ ...prev, [group.name]: !open }))
              }
              className="min-w-0 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[var(--rh-shadow-card)]"
              data-testid={`proxy-group-${group.name}`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <CollapsibleTrigger
                  className="flex min-w-0 items-center gap-2 text-left"
                  data-testid={`proxy-group-toggle-${group.name}`}
                >
                  {isOpen ? (
                    <ChevronDownIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                  ) : (
                    <ChevronRightIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                  )}
                  <span
                    className={
                      isPureAscii(group.name)
                        ? 'mono text-[13.5px] font-semibold text-[var(--rh-text-primary)]'
                        : 'text-[13.5px] font-semibold text-[var(--rh-text-primary)]'
                    }
                  >
                    {isPureAscii(group.name) ? safeMonoAscii(group.name) : group.name}
                  </span>
                  <span className="mono text-[11.5px] text-[var(--rh-text-muted)]">
                    {safeMonoAscii(groupTypeLabel)}
                  </span>
                  {isStrict && (
                    <Badge variant="primary" data-testid="proxy-strict-badge">
                      <ShieldCheckIcon className="h-3 w-3" />
                      <span>{t('proxy.groups.strictIsolation', '自建纯净隔离', 'Strict Isolated')}</span>
                    </Badge>
                  )}
                  {group.now && (
                    <Badge variant="neutral">
                      <span className={isPureAscii(group.now) ? 'mono' : ''}>
                        {isPureAscii(group.now) ? safeMonoAscii(group.now) : group.now}
                      </span>
                    </Badge>
                  )}
                </CollapsibleTrigger>

                <div className="flex items-center gap-1.5">
                  <Badge variant="neutral" data-testid={`proxy-group-count-${group.name}`}>
                    <span className="mono">{group.nodes.length}</span>
                  </Badge>
                  <Button
                    size="xs"
                    variant="default"
                    disabled={isTestingGroup}
                    data-testid={`proxy-group-ping-${group.name}`}
                    onClick={() => void handleTestGroup(group.name)}
                  >
                    {isTestingGroup ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <ZapIcon className="h-3 w-3" />
                    )}
                    <span>{t('proxy.groups.testSpeed', '测速', 'URLTest')}</span>
                  </Button>
                </div>
              </div>

              {/* SFW Collapsed Latency Dot-Grid Summary */}
              {!isOpen && renderedNodes.length > 0 && (
                <div
                  className="mt-2.5 flex flex-wrap items-center gap-1.5 pl-6"
                  data-testid={`proxy-group-dotgrid-${group.name}`}
                >
                  {renderedNodes.map((node) => {
                    const selected = group.now === node.name;
                    const tooltipText =
                      node.delayMs > 0 ? `${node.name} (${node.delayMs}ms)` : `${node.name} (--)`;
                    return (
                      <span
                        key={node.name}
                        title={tooltipText}
                        data-testid={`proxy-group-dot-${group.name}-${node.name}`}
                        data-selected={selected ? 'true' : 'false'}
                        className={`relative inline-flex h-[11px] w-[11px] shrink-0 items-center justify-center rounded-[3px] ${rttDotClass(node.delayMs)}`}
                      >
                        {selected && (
                          <span
                            aria-hidden="true"
                            className="h-[5px] w-[5px] rounded-full bg-white shadow-xs"
                          />
                        )}
                      </span>
                    );
                  })}
                </div>
              )}

              <CollapsiblePanel className="mt-3">
                <div className="grid grid-cols-1 gap-2 @[520px]:grid-cols-2">
                  {renderedNodes.map((node) => {
                    const selected = group.now === node.name;
                    const nodeTesting = Boolean(testingNodes[node.name]);
                    const nodeTypeText = proxyDisplayType(node.type);
                    return (
                      <div
                        key={node.name}
                        onContextMenu={(e) => {
                          e.preventDefault();
                          void handleTestNode(e, node.name);
                        }}
                        className={
                          selected
                            ? 'flex min-w-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] px-3 py-2.5 transition-colors'
                            : isSelectable
                              ? 'flex min-w-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2.5 transition-colors hover:border-[var(--rh-border-strong)]'
                              : 'flex min-w-0 items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2.5 transition-colors'
                        }
                      >
                        <button
                          type="button"
                          disabled={!isSelectable}
                          aria-pressed={selected}
                          aria-disabled={!isSelectable}
                          title={
                            isSelectable
                              ? undefined
                              : t(
                                  'proxy.groups.autoManagedGroup',
                                  '该策略组由内核自动选择节点，不支持手动切换',
                                  'Auto-managed group; manual node selection is disabled',
                                )
                          }
                          data-testid={`proxy-node-${group.name}-${node.name}`}
                          data-selected={selected ? 'true' : 'false'}
                          onClick={() => {
                            if (isSelectable) {
                              void onSelectNode(group.name, node.name);
                            }
                          }}
                          className={
                            isSelectable
                              ? 'min-w-0 flex-1 cursor-pointer rounded-[4px] border-0 bg-transparent p-0 text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]'
                              : 'min-w-0 flex-1 cursor-default rounded-[4px] border-0 bg-transparent p-0 text-left outline-none'
                          }
                        >
                          <div className="flex items-center gap-1.5">
                            {node.selfHosted && (
                              <span
                                title={
                                  node.probeOnline
                                    ? t('proxy.groups.probeOnline', '探针在线', 'Probe online')
                                    : t('proxy.groups.probeOffline', '探针离线或未知', 'Probe offline/unknown')
                                }
                                data-testid={`proxy-node-probe-${node.name}`}
                                className={
                                  node.probeOnline
                                    ? 'inline-block h-2 w-2 shrink-0 rounded-full bg-[var(--rh-success)]'
                                    : 'inline-block h-2 w-2 shrink-0 rounded-full bg-[var(--rh-text-muted)] opacity-50'
                                }
                              />
                            )}
                            <span className="truncate text-[13px] font-medium text-[var(--rh-text-primary)]">
                              {node.name}
                            </span>
                          </div>
                          <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
                            <span
                              className={
                                isPureAscii(nodeTypeText)
                                  ? 'mono text-[11px] text-[var(--rh-text-muted)]'
                                  : 'text-[11px] text-[var(--rh-text-muted)]'
                              }
                            >
                              {isPureAscii(nodeTypeText) ? safeMonoAscii(nodeTypeText) : nodeTypeText}
                            </span>
                            {node.selfHosted && typeof node.quotaPct === 'number' && (
                              <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                                {`| ${node.quotaPct.toFixed(0)}%`}
                              </span>
                            )}
                          </div>
                        </button>

                        <div className="flex shrink-0 items-center gap-1.5">
                          {node.selfHosted && node.hostId && onJumpToHost && (
                            <Button
                              size="xs"
                              variant="ghost"
                              data-testid={`proxy-node-host-${node.name}`}
                              onClick={() => onJumpToHost(node.hostId!)}
                              className="h-6 px-1.5 text-[11px]"
                            >
                              <span>{t('proxy.groups.jumpHost', '主机', 'Host')}</span>
                              <ExternalLinkIcon className="h-2.5 w-2.5" />
                            </Button>
                          )}
                          <button
                            type="button"
                            disabled={nodeTesting}
                            data-testid={`proxy-node-rtt-${node.name}`}
                            title={t('proxy.groups.clickToPing', '点击单独测速', 'Click to test node delay')}
                            onClick={(e) => void handleTestNode(e, node.name)}
                            className={`mono inline-flex h-6 min-w-[54px] cursor-pointer items-center justify-end rounded-[6px] border border-transparent px-1.5 text-[12px] font-medium transition-colors hover:border-[var(--rh-border-default)] hover:bg-[var(--rh-bg-surface)] ${rttToneClass(node.delayMs)}`}
                          >
                            {nodeTesting ? (
                              <Loader2 className="h-3 w-3 animate-spin" />
                            ) : node.delayMs > 0 ? (
                              `${node.delayMs} ms`
                            ) : (
                              '--'
                            )}
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </CollapsiblePanel>
            </Collapsible>
          );
        })
      )}
    </section>
  );
}

export const ProxyGroupsView = memo(ProxyGroupsViewImpl);
ProxyGroupsView.displayName = 'ProxyGroupsView';
