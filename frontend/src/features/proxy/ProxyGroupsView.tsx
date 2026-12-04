import {
  ArrowUpDownIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  GaugeIcon,
  Loader2,
  RefreshCwIcon,
  ShieldCheckIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useState } from 'react';
import {
  Badge,
  Button,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
} from '@/components/ui';
import { hasCjk } from '@/lib/i18n';
import {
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

function rttToneClass(delayMs: number): string {
  if (!delayMs || delayMs <= 0) return 'text-[var(--rh-text-muted)]';
  if (delayMs <= 80) return 'text-[var(--rh-success)]';
  if (delayMs <= 180) return 'text-[var(--rh-warning)]';
  return 'text-[var(--rh-danger)]';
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

export function ProxyGroupsView({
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
          {t('proxy.groups.summary', '共 {{count}} 个策略组，点击节点切换出站或点击延迟测速', '{{count}} groups · click a node to switch or click RTT to ping', {
            count: groups.length,
          })}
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
        <div className="rounded-[14px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-8 text-center text-[12.5px] text-[var(--rh-text-muted)]">
          {t('proxy.groups.empty', '暂无可用策略组，请先启动本机代理内核。', 'No outbound groups available. Start the local proxy first.')}
        </div>
      ) : (
        groups.map((group) => {
          const isOpen = !collapsedMap[group.name];
          const isStrict = group.name.toLowerCase() === 'strict';
          const isTestingGroup = Boolean(testingGroups[group.name]);
          const renderedNodes = sortNodesByRtt(group.nodes, sortByLatency);

          return (
            <Collapsible
              key={group.name}
              open={isOpen}
              onOpenChange={(open) =>
                setCollapsedMap((prev) => ({ ...prev, [group.name]: !open }))
              }
              className="min-w-0 rounded-[14px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[0_1px_2px_rgba(15,23,42,0.03)]"
              data-testid={`proxy-group-${group.name}`}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <CollapsibleTrigger className="flex min-w-0 items-center gap-2 text-left">
                  {isOpen ? (
                    <ChevronDownIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                  ) : (
                    <ChevronRightIcon className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)]" />
                  )}
                  <span
                    className={
                      hasCjk(group.name)
                        ? 'text-[13.5px] font-semibold text-[var(--rh-text-primary)]'
                        : 'mono text-[13.5px] font-semibold text-[var(--rh-text-primary)]'
                    }
                  >
                    {hasCjk(group.name) ? group.name : safeMonoAscii(group.name)}
                  </span>
                  <span className="mono text-[11.5px] text-[var(--rh-text-muted)]">
                    {safeMonoAscii(group.type)}
                  </span>
                  {isStrict && (
                    <Badge variant="primary" data-testid="proxy-strict-badge">
                      <ShieldCheckIcon className="h-3 w-3" />
                      <span>{t('proxy.groups.strictIsolation', '自建纯净隔离', 'Strict Isolated')}</span>
                    </Badge>
                  )}
                  {group.now && (
                    <Badge variant="neutral">
                      <span className={hasCjk(group.now) ? '' : 'mono'}>
                        {hasCjk(group.now) ? group.now : safeMonoAscii(group.now)}
                      </span>
                    </Badge>
                  )}
                </CollapsibleTrigger>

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
                    <GaugeIcon className="h-3 w-3" />
                  )}
                  <span>{t('proxy.groups.testSpeed', '测速', 'URLTest')}</span>
                </Button>
              </div>

              <CollapsiblePanel className="mt-3">
                <div className="grid grid-cols-1 gap-2 @[520px]:grid-cols-2">
                  {renderedNodes.map((node) => {
                    const selected = group.now === node.name;
                    const nodeTesting = Boolean(testingNodes[node.name]);
                    return (
                      <div
                        key={node.name}
                        role="button"
                        tabIndex={0}
                        aria-pressed={selected}
                        data-testid={`proxy-node-${group.name}-${node.name}`}
                        data-selected={selected ? 'true' : 'false'}
                        onClick={() => void onSelectNode(group.name, node.name)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            void onSelectNode(group.name, node.name);
                          }
                        }}
                        className={
                          selected
                            ? 'flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[10px] border border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] px-3 py-2.5 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]'
                            : 'flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[10px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3 py-2.5 text-left transition-colors outline-none hover:border-[var(--rh-border-strong)] focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)]'
                        }
                      >
                        <div className="min-w-0 flex-1">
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
                            <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                              {safeMonoAscii(node.type || 'outbound')}
                            </span>
                            {node.selfHosted && typeof node.quotaPct === 'number' && (
                              <span className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                                {`| ${node.quotaPct.toFixed(0)}%`}
                              </span>
                            )}
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-1.5">
                          {node.selfHosted && node.hostId && onJumpToHost && (
                            <Button
                              size="xs"
                              variant="ghost"
                              data-testid={`proxy-node-host-${node.name}`}
                              onClick={(e) => {
                                e.stopPropagation();
                                onJumpToHost(node.hostId!);
                              }}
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
