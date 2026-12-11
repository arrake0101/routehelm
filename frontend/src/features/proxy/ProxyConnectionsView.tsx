import { PauseIcon, PlayIcon, SearchIcon, Trash2Icon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useMemo, useState } from 'react';
import {
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui';
import {
  formatBytesAscii,
  formatSpeedAscii,
  isPureAscii,
  safeMonoAscii,
  tFallback,
  type ConnectionsSnapshotDTO,
  type ProxyConnectionDTO,
} from '@/lib/proxy-types';

export interface ProxyConnectionsViewProps {
  locale: string;
  snapshot: ConnectionsSnapshotDTO;
  paused: boolean;
  onTogglePause: () => void;
  onCloseConnection: (id: string) => void | Promise<void>;
  onCloseAllConnections: () => void | Promise<void>;
}

type ConnectionStateFilter = 'active' | 'closed' | 'all';
type ConnectionSortBy = 'date' | 'rate' | 'total';

const CONN_TAB_STORAGE_KEY = 'rh-proxy-conn-tab';
const CONN_SORT_STORAGE_KEY = 'rh-proxy-conn-sort';

function loadConnTab(): ConnectionStateFilter {
  try {
    const raw = window.localStorage?.getItem(CONN_TAB_STORAGE_KEY);
    if (raw === 'active' || raw === 'closed' || raw === 'all') return raw;
  } catch {
    // ignore storage errors
  }
  return 'active';
}

function loadConnSort(): ConnectionSortBy {
  try {
    const raw = window.localStorage?.getItem(CONN_SORT_STORAGE_KEY);
    if (raw === 'date' || raw === 'rate' || raw === 'total') return raw;
  } catch {
    // ignore storage errors
  }
  return 'date';
}

function matchesStructuredToken(conn: ProxyConnectionDTO, rawToken: string): boolean {
  const token = rawToken.trim().toLowerCase();
  if (!token) return true;

  const colonIdx = token.indexOf(':');
  if (colonIdx > 0) {
    const prefix = token.slice(0, colonIdx);
    const val = token.slice(colonIdx + 1).trim();
    if (!val) return true;

    if (prefix === 'network') {
      return (conn.network || '').toLowerCase().includes(val);
    }
    if (prefix === 'inbound') {
      return `${conn.inbound || ''} ${conn.inboundType || ''}`.toLowerCase().includes(val);
    }
    if (prefix === 'inbound.type') {
      return (conn.inboundType || '').toLowerCase().includes(val);
    }
    if (prefix === 'outbound') {
      return `${conn.outbound || ''} ${conn.chains.join(' ')}`.toLowerCase().includes(val);
    }
    if (prefix === 'destination') {
      return `${conn.host || ''}:${conn.destinationPort} ${conn.destinationIp || ''}:${conn.destinationPort}`
        .toLowerCase()
        .includes(val);
    }
    if (prefix === 'source') {
      return (conn.source || '').toLowerCase().includes(val);
    }
    if (prefix === 'process') {
      return `${conn.process || ''} ${conn.processPath || ''}`.toLowerCase().includes(val);
    }
  }

  const hay = [
    conn.host,
    conn.destinationIp,
    conn.destinationPort,
    conn.network,
    conn.type,
    conn.inbound || '',
    conn.inboundType || '',
    conn.outbound || '',
    conn.source || '',
    conn.process,
    conn.processPath,
    conn.rule,
    conn.rulePayload,
    conn.chains.join(' '),
  ]
    .join(' ')
    .toLowerCase();
  return hay.includes(token);
}

function ProxyConnectionsViewImpl({
  locale,
  snapshot,
  paused,
  onTogglePause,
  onCloseConnection,
  onCloseAllConnections,
}: ProxyConnectionsViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [tab, setTab] = useState<ConnectionStateFilter>(() => loadConnTab());
  const [sortBy, setSortBy] = useState<ConnectionSortBy>(() => loadConnSort());
  const [keyword, setKeyword] = useState('');
  const [selectedConn, setSelectedConn] = useState<ProxyConnectionDTO | null>(null);

  const handleTabChange = (next: ConnectionStateFilter) => {
    setTab(next);
    try {
      window.localStorage?.setItem(CONN_TAB_STORAGE_KEY, next);
    } catch {
      // ignore
    }
  };

  const handleSortChange = (next: ConnectionSortBy) => {
    setSortBy(next);
    try {
      window.localStorage?.setItem(CONN_SORT_STORAGE_KEY, next);
    } catch {
      // ignore
    }
  };

  const sourceList = useMemo(() => {
    if (tab === 'active') return snapshot.active;
    if (tab === 'closed') return snapshot.closed;
    return [...snapshot.active, ...snapshot.closed];
  }, [tab, snapshot.active, snapshot.closed]);

  const filtered = useMemo(() => {
    const tokens = keyword
      .trim()
      .split(/\s+/)
      .filter(Boolean);
    const matched =
      tokens.length === 0
        ? sourceList
        : sourceList.filter((item) => tokens.every((tok) => matchesStructuredToken(item, tok)));

    return [...matched].sort((a, b) => {
      if (sortBy === 'rate') {
        const ra = (a.upRateBps ?? 0) + (a.downRateBps ?? 0);
        const rb = (b.upRateBps ?? 0) + (b.downRateBps ?? 0);
        if (rb !== ra) return rb - ra;
      }
      if (sortBy === 'total') {
        const ta = a.uploadBytes + a.downloadBytes;
        const tb = b.uploadBytes + b.downloadBytes;
        if (tb !== ta) return tb - ta;
      }
      const da = Date.parse(a.start) || 0;
      const db = Date.parse(b.start) || 0;
      return db - da;
    });
  }, [sourceList, keyword, sortBy]);

  const totalAllCount = snapshot.active.length + snapshot.closed.length;
  const showActionsColumn = tab === 'active' || tab === 'all';

  const sortLabel =
    sortBy === 'rate'
      ? t('proxy.connections.sortRate', '按实时速率', 'By Rate')
      : sortBy === 'total'
        ? t('proxy.connections.sortTotal', '按总流量', 'By Total')
        : t('proxy.connections.sortDate', '按时间', 'By Date');

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.connections.aria', '连接列表', 'Connections')}
      data-testid="proxy-view-connections"
    >
      <div className="flex min-w-0 flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[var(--rh-shadow-card)]">
        {/* Controls */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <div
              className="inline-flex rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
              role="tablist"
              aria-label={t('proxy.connections.tabAria', '连接状态筛选', 'Connection state filter')}
            >
              {(
                [
                  { id: 'active', label: t('proxy.connections.active', '活动', 'Active'), count: snapshot.active.length },
                  { id: 'closed', label: t('proxy.connections.closed', '已关闭', 'Closed'), count: snapshot.closed.length },
                  { id: 'all', label: t('proxy.connections.all', '全部', 'All'), count: totalAllCount },
                ] as const
              ).map((item) => (
                <button
                  key={item.id}
                  type="button"
                  role="tab"
                  aria-selected={tab === item.id}
                  data-testid={`proxy-conn-tab-${item.id}`}
                  onClick={() => handleTabChange(item.id)}
                  className={
                    tab === item.id
                      ? 'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[6px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] font-medium text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)] [[data-theme=dark]_&]:border-[var(--rh-border-default)] [[data-theme=dark]_&]:bg-[var(--rh-bg-muted)]'
                      : 'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[6px] border border-transparent px-2.5 text-[12px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                  }
                >
                  <span>{item.label}</span>
                  <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                    {item.count}
                  </span>
                </button>
              ))}
            </div>

            <div className="relative min-w-[180px] flex-1 @[540px]:w-[240px] @[540px]:flex-none">
              <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-[var(--rh-text-muted)]" />
              <Input
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                placeholder={t(
                  'proxy.connections.searchPlaceholder',
                  '搜索或 network: / inbound: / outbound: / process:...',
                  'Filter or network: / inbound: / outbound: / process:...',
                )}
                aria-label={t('proxy.connections.searchAria', '筛选连接', 'Filter connections')}
                data-testid="proxy-conn-search"
                className="pl-8"
              />
            </div>

            <div className="w-[132px] shrink-0">
              <Select
                value={sortBy}
                onValueChange={(val) => {
                  if (val === 'date' || val === 'rate' || val === 'total') {
                    handleSortChange(val);
                  }
                }}
              >
                <SelectTrigger
                  aria-label={t('proxy.connections.sortAria', '连接排序方式', 'Sort connections by')}
                  data-testid="proxy-conn-sort"
                  className="h-8 text-[12px]"
                >
                  <SelectValue>{sortLabel}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value="date" data-testid="proxy-conn-sort-date">
                    {t('proxy.connections.sortDate', '按时间', 'By Date')}
                  </SelectItem>
                  <SelectItem value="rate" data-testid="proxy-conn-sort-rate">
                    {t('proxy.connections.sortRate', '按实时速率', 'By Rate')}
                  </SelectItem>
                  <SelectItem value="total" data-testid="proxy-conn-sort-total">
                    {t('proxy.connections.sortTotal', '按总流量', 'By Total')}
                  </SelectItem>
                </SelectPopup>
              </Select>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="sm"
              variant={paused ? 'primary' : 'default'}
              data-testid="proxy-conn-pause"
              onClick={onTogglePause}
            >
              {paused ? <PlayIcon className="h-3.5 w-3.5" /> : <PauseIcon className="h-3.5 w-3.5" />}
              <span>
                {paused
                  ? t('proxy.connections.resume', '恢复刷新', 'Resume')
                  : t('proxy.connections.pause', '暂停刷新', 'Pause')}
              </span>
            </Button>
            {showActionsColumn && (
              <Button
                size="sm"
                variant="danger"
                disabled={snapshot.active.length === 0}
                data-testid="proxy-conn-close-all"
                onClick={() => void onCloseAllConnections()}
              >
                <Trash2Icon className="h-3.5 w-3.5" />
                <span>{t('proxy.connections.closeAll', '关闭全部连接', 'Close All')}</span>
              </Button>
            )}
          </div>
        </div>

        {/* Table */}
        <div className="min-w-0 overflow-x-auto">
          <Table data-testid="proxy-conn-table">
            <TableHeader>
              <TableRow>
                <TableHead>{t('proxy.connections.colHost', '目标', 'Target')}</TableHead>
                <TableHead>{t('proxy.connections.colProcess', '进程', 'Process')}</TableHead>
                <TableHead>{t('proxy.connections.colChain', '链路', 'Chain')}</TableHead>
                <TableHead>{t('proxy.connections.colTraffic', '流量', 'Traffic')}</TableHead>
                {showActionsColumn && <TableHead className="w-[72px] text-right" />}
              </TableRow>
            </TableHeader>
            <TableBody>
              {filtered.length === 0 ? (
                <TableRow>
                  <TableCell
                    colSpan={showActionsColumn ? 5 : 4}
                    className="py-8 text-center text-[12px] text-[var(--rh-text-muted)]"
                  >
                    {t('proxy.connections.empty', '当前没有匹配的连接记录。', 'No matching connections.')}
                  </TableCell>
                </TableRow>
              ) : (
                filtered.map((conn) => {
                  const targetStr = `${conn.host || conn.destinationIp}:${conn.destinationPort}`;
                  const chainStr = conn.chains.join(' -> ') || conn.outbound || 'Direct';
                  const processStr = conn.process || '-';
                  const inboundSuffix = conn.inbound ? ` | ${conn.inbound}` : '';
                  const metaLine = `${conn.network.toUpperCase()} | ${conn.rule}${inboundSuffix}`;
                  const totalBytes = conn.uploadBytes + conn.downloadBytes;
                  const hasLiveRate =
                    !conn.closed && ((conn.upRateBps ?? 0) > 0 || (conn.downRateBps ?? 0) > 0);
                  return (
                    <TableRow
                      key={conn.id}
                      tabIndex={0}
                      data-testid={`proxy-conn-row-${conn.id}`}
                      onClick={() => setSelectedConn(conn)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          const targetEl = e.target as HTMLElement | null;
                          if (targetEl && targetEl !== e.currentTarget && targetEl.closest('button')) {
                            return;
                          }
                          e.preventDefault();
                          setSelectedConn(conn);
                        }
                      }}
                      className="cursor-pointer outline-none focus-visible:bg-[var(--rh-bg-muted)]"
                    >
                      <TableCell>
                        <div className="flex items-center gap-1.5">
                          <span className={isPureAscii(targetStr) ? 'mono font-medium' : 'font-medium'}>
                            {isPureAscii(targetStr) ? safeMonoAscii(targetStr) : targetStr}
                          </span>
                          {tab === 'all' && (
                            <Badge variant={conn.closed ? 'neutral' : 'success'}>
                              {conn.closed
                                ? t('proxy.connections.closed', '已关闭', 'Closed')
                                : t('proxy.connections.active', '活动', 'Active')}
                            </Badge>
                          )}
                        </div>
                        <div
                          className={
                            isPureAscii(metaLine)
                              ? 'mono text-[10.5px] text-[var(--rh-text-muted)]'
                              : 'text-[10.5px] text-[var(--rh-text-muted)]'
                          }
                        >
                          {isPureAscii(metaLine) ? safeMonoAscii(metaLine) : metaLine}
                        </div>
                      </TableCell>
                      <TableCell>
                        <span className={isPureAscii(processStr) ? 'mono' : ''}>
                          {isPureAscii(processStr) ? safeMonoAscii(processStr) : processStr}
                        </span>
                      </TableCell>
                      <TableCell>
                        <span className={isPureAscii(chainStr) ? 'mono' : ''}>
                          {isPureAscii(chainStr) ? safeMonoAscii(chainStr) : chainStr}
                        </span>
                      </TableCell>
                      <TableCell>
                        <div className="mono">{formatBytesAscii(totalBytes)}</div>
                        {hasLiveRate && (
                          <div
                            className="flex items-center gap-1.5 text-[10.5px] text-[var(--rh-text-muted)]"
                            data-testid={`proxy-conn-rate-${conn.id}`}
                          >
                            <span>
                              <span>↑</span>
                              <span className="mono">{formatSpeedAscii(conn.upRateBps ?? 0)}</span>
                            </span>
                            <span>
                              <span>↓</span>
                              <span className="mono">{formatSpeedAscii(conn.downRateBps ?? 0)}</span>
                            </span>
                          </div>
                        )}
                      </TableCell>
                      {showActionsColumn && (
                        <TableCell className="text-right">
                          {!conn.closed && (
                            <Button
                              size="xs"
                              variant="default"
                              data-testid={`proxy-conn-close-${conn.id}`}
                              onClick={(e) => {
                                e.stopPropagation();
                                void onCloseConnection(conn.id);
                              }}
                            >
                              <XIcon className="h-3 w-3" />
                              <span>{t('proxy.connections.close', '关闭', 'Close')}</span>
                            </Button>
                          )}
                        </TableCell>
                      )}
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </div>
      </div>

      {/* Connection Details Dialog */}
      <Dialog
        open={Boolean(selectedConn)}
        onOpenChange={(open) => {
          if (!open) setSelectedConn(null);
        }}
      >
        <DialogPopup
          closeLabel={t('proxy.common.close', '关闭', 'Close')}
          data-testid="proxy-conn-detail-dialog"
        >
          <DialogHeader>
            <DialogTitle>
              {t('proxy.connections.detailTitle', '连接详情', 'Connection Metadata')}
            </DialogTitle>
            {selectedConn && (
              <DialogDescription>
                {(() => {
                  const targetLabel = `${selectedConn.host || selectedConn.destinationIp}:${selectedConn.destinationPort}`;
                  return (
                    <span className={isPureAscii(targetLabel) ? 'mono' : ''}>
                      {isPureAscii(targetLabel) ? safeMonoAscii(targetLabel) : targetLabel}
                    </span>
                  );
                })()}
              </DialogDescription>
            )}
          </DialogHeader>
          {selectedConn && (
            <div className="flex flex-col gap-2 px-4 py-3 text-[12px]">
              <DetailRow
                label="ID"
                value={selectedConn.id}
                mono={isPureAscii(selectedConn.id)}
              />
              {(selectedConn.inbound || selectedConn.inboundType) && (
                <DetailRow
                  label={t('proxy.connections.inbound', '入站', 'Inbound')}
                  value={
                    selectedConn.inboundType && selectedConn.inbound
                      ? `${selectedConn.inboundType}/${selectedConn.inbound}`
                      : selectedConn.inbound || selectedConn.inboundType || '-'
                  }
                  mono={isPureAscii(`${selectedConn.inboundType || ''}${selectedConn.inbound || ''}`)}
                />
              )}
              {selectedConn.source && (
                <DetailRow
                  label={t('proxy.connections.source', '源地址', 'Source')}
                  value={selectedConn.source}
                  mono={isPureAscii(selectedConn.source)}
                />
              )}
              <DetailRow
                label={t('proxy.connections.destIp', '目标 IP', 'Destination IP')}
                value={`${selectedConn.destinationIp}:${selectedConn.destinationPort}`}
                mono
              />
              <DetailRow
                label={t('proxy.connections.network', '协议类型', 'Network / Type')}
                value={`${selectedConn.network.toUpperCase()} / ${selectedConn.type}`}
                mono
              />
              <DetailRow
                label={t('proxy.connections.colProcess', '进程', 'Process')}
                value={selectedConn.processPath || selectedConn.process || '-'}
                mono={isPureAscii(selectedConn.processPath || selectedConn.process || '-')}
              />
              <DetailRow
                label={t('proxy.connections.rule', '命中规则', 'Matched Rule')}
                value={`${selectedConn.rule}${selectedConn.rulePayload ? ` (${selectedConn.rulePayload})` : ''}`}
                mono={isPureAscii(`${selectedConn.rule}${selectedConn.rulePayload || ''}`)}
              />
              <DetailRow
                label={t('proxy.connections.outbound', '出站', 'Outbound')}
                value={selectedConn.outbound || selectedConn.chains[selectedConn.chains.length - 1] || 'Direct'}
                mono={isPureAscii(
                  selectedConn.outbound || selectedConn.chains[selectedConn.chains.length - 1] || 'Direct',
                )}
              />
              <DetailRow
                label={t('proxy.connections.colChain', '出站链路', 'Outbound Chain')}
                value={selectedConn.chains.join(' -> ') || 'Direct'}
                mono={isPureAscii(selectedConn.chains.join(' '))}
              />
              <DetailRow
                label={t('proxy.connections.trafficSplit', '上传 / 下载', 'Up / Down')}
                value={`${formatBytesAscii(selectedConn.uploadBytes)} / ${formatBytesAscii(selectedConn.downloadBytes)}`}
                mono
              />
              {!selectedConn.closed &&
                ((selectedConn.upRateBps ?? 0) > 0 || (selectedConn.downRateBps ?? 0) > 0) && (
                  <DetailRow
                    label={t('proxy.connections.liveRate', '实时速率', 'Live Rate')}
                    value={`${formatSpeedAscii(selectedConn.upRateBps ?? 0)} / ${formatSpeedAscii(selectedConn.downRateBps ?? 0)}`}
                    mono
                  />
                )}
              <DetailRow
                label={t('proxy.connections.startTime', '建立时间', 'Created At')}
                value={selectedConn.start}
                mono
              />
              {selectedConn.closedAt && (
                <DetailRow
                  label={t('proxy.connections.closedAt', '关闭时间', 'Closed At')}
                  value={selectedConn.closedAt}
                  mono
                />
              )}
              <div className="flex items-center justify-between pt-1">
                <span className="text-[var(--rh-text-muted)]">
                  {t('proxy.connections.state', '状态', 'State')}
                </span>
                <Badge variant={selectedConn.closed ? 'neutral' : 'success'}>
                  {selectedConn.closed
                    ? t('proxy.connections.closed', '已关闭', 'Closed')
                    : t('proxy.connections.active', '活动', 'Active')}
                </Badge>
              </div>
            </div>
          )}
          <DialogFooter>
            {selectedConn && !selectedConn.closed && (
              <Button
                size="sm"
                variant="danger"
                onClick={() => {
                  const id = selectedConn.id;
                  setSelectedConn(null);
                  void onCloseConnection(id);
                }}
              >
                {t('proxy.connections.close', '关闭', 'Close Connection')}
              </Button>
            )}
            <Button size="sm" variant="default" onClick={() => setSelectedConn(null)}>
              {t('proxy.common.done', '完成', 'Done')}
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>
    </section>
  );
}

export const ProxyConnectionsView = memo(ProxyConnectionsViewImpl);
ProxyConnectionsView.displayName = 'ProxyConnectionsView';

function DetailRow({
  label,
  value,
  mono,
}: {
  label: string;
  value: string;
  mono?: boolean;
}): React.ReactElement {
  return (
    <div className="flex items-start justify-between gap-4 border-b border-[var(--rh-border-subtle)]/60 pb-1.5">
      <span className="shrink-0 text-[var(--rh-text-muted)]">{label}</span>
      <span
        className={
          mono
            ? 'mono text-right break-all text-[var(--rh-text-primary)]'
            : 'text-right break-all text-[var(--rh-text-primary)]'
        }
      >
        {mono ? safeMonoAscii(value) : value}
      </span>
    </div>
  );
}
