import { PauseIcon, PlayIcon, SearchIcon, Trash2Icon, XIcon } from 'lucide-react';
import type * as React from 'react';
import { useMemo, useState } from 'react';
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui';
import { hasCjk } from '@/lib/i18n';
import {
  formatBytesAscii,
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

export function ProxyConnectionsView({
  locale,
  snapshot,
  paused,
  onTogglePause,
  onCloseConnection,
  onCloseAllConnections,
}: ProxyConnectionsViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [tab, setTab] = useState<'active' | 'closed'>('active');
  const [keyword, setKeyword] = useState('');
  const [selectedConn, setSelectedConn] = useState<ProxyConnectionDTO | null>(null);

  const sourceList = tab === 'active' ? snapshot.active : snapshot.closed;

  const filtered = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    if (!q) return sourceList;
    return sourceList.filter((item) => {
      const hay = [
        item.host,
        item.destinationIp,
        item.destinationPort,
        item.process,
        item.rule,
        item.rulePayload,
        item.chains.join(' '),
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  }, [sourceList, keyword]);

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.connections.aria', '连接列表', 'Connections')}
      data-testid="proxy-view-connections"
    >
      <div className="flex min-w-0 flex-col gap-3 rounded-[14px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[0_1px_2px_rgba(15,23,42,0.03)]">
        {/* Controls */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <div
              className="inline-flex rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
              role="tablist"
              aria-label={t('proxy.connections.tabAria', '连接状态筛选', 'Connection state filter')}
            >
              <button
                type="button"
                role="tab"
                aria-selected={tab === 'active'}
                data-testid="proxy-conn-tab-active"
                onClick={() => setTab('active')}
                className={
                  tab === 'active'
                    ? 'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[6px] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] font-medium text-[var(--rh-text-primary)] shadow-xs'
                    : 'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[6px] px-2.5 text-[12px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                }
              >
                <span>{t('proxy.connections.active', '活动', 'Active')}</span>
                <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                  {snapshot.active.length}
                </span>
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={tab === 'closed'}
                data-testid="proxy-conn-tab-closed"
                onClick={() => setTab('closed')}
                className={
                  tab === 'closed'
                    ? 'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[6px] bg-[var(--rh-bg-surface)] px-2.5 text-[12px] font-medium text-[var(--rh-text-primary)] shadow-xs'
                    : 'inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[6px] px-2.5 text-[12px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                }
              >
                <span>{t('proxy.connections.closed', '已关闭', 'Closed')}</span>
                <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                  {snapshot.closed.length}
                </span>
              </button>
            </div>

            <div className="relative min-w-[180px] flex-1 @[540px]:w-[250px] @[540px]:flex-none">
              <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-[var(--rh-text-muted)]" />
              <Input
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                placeholder={t(
                  'proxy.connections.searchPlaceholder',
                  '筛选域名 / 进程 / 规则 / 链路...',
                  'Filter host / process / rule / chain...',
                )}
                aria-label={t('proxy.connections.searchAria', '筛选连接', 'Filter connections')}
                data-testid="proxy-conn-search"
                className="pl-8"
              />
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
            {tab === 'active' && (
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
                {tab === 'active' && <TableHead className="w-[72px] text-right" />}
              </TableRow>
            </TableHeader>
            <TableBody>
              {filtered.length === 0 ? (
                <TableRow>
                  <TableCell
                    colSpan={tab === 'active' ? 5 : 4}
                    className="py-8 text-center text-[12px] text-[var(--rh-text-muted)]"
                  >
                    {t('proxy.connections.empty', '当前没有匹配的连接记录。', 'No matching connections.')}
                  </TableCell>
                </TableRow>
              ) : (
                filtered.map((conn) => {
                  const targetStr = `${conn.host || conn.destinationIp}:${conn.destinationPort}`;
                  const chainStr = conn.chains.join(' -> ');
                  const totalBytes = conn.uploadBytes + conn.downloadBytes;
                  return (
                    <TableRow
                      key={conn.id}
                      data-testid={`proxy-conn-row-${conn.id}`}
                      onClick={() => setSelectedConn(conn)}
                      className="cursor-pointer"
                    >
                      <TableCell>
                        <div className={hasCjk(targetStr) ? 'font-medium' : 'mono font-medium'}>
                          {hasCjk(targetStr) ? targetStr : safeMonoAscii(targetStr)}
                        </div>
                        <div className="mono text-[10.5px] text-[var(--rh-text-muted)]">
                          {safeMonoAscii(`${conn.network.toUpperCase()} | ${conn.rule}`)}
                        </div>
                      </TableCell>
                      <TableCell>
                        <span className={hasCjk(conn.process) ? '' : 'mono'}>
                          {hasCjk(conn.process) ? conn.process : safeMonoAscii(conn.process || '-')}
                        </span>
                      </TableCell>
                      <TableCell>
                        <span className={hasCjk(chainStr) ? '' : 'mono'}>
                          {hasCjk(chainStr) ? chainStr : safeMonoAscii(chainStr || 'Direct')}
                        </span>
                      </TableCell>
                      <TableCell>
                        <span className="mono">{formatBytesAscii(totalBytes)}</span>
                      </TableCell>
                      {tab === 'active' && (
                        <TableCell className="text-right">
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
                <span className="mono">
                  {safeMonoAscii(`${selectedConn.host || selectedConn.destinationIp}:${selectedConn.destinationPort}`)}
                </span>
              </DialogDescription>
            )}
          </DialogHeader>
          {selectedConn && (
            <div className="flex flex-col gap-2 px-4 py-3 text-[12px]">
              <DetailRow
                label="ID"
                value={selectedConn.id}
                mono
              />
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
                mono={!hasCjk(selectedConn.processPath || selectedConn.process || '')}
              />
              <DetailRow
                label={t('proxy.connections.rule', '命中规则', 'Matched Rule')}
                value={`${selectedConn.rule}${selectedConn.rulePayload ? ` (${selectedConn.rulePayload})` : ''}`}
                mono={!hasCjk(selectedConn.rulePayload)}
              />
              <DetailRow
                label={t('proxy.connections.colChain', '出站链路', 'Outbound Chain')}
                value={selectedConn.chains.join(' -> ')}
                mono={!hasCjk(selectedConn.chains.join(' '))}
              />
              <DetailRow
                label={t('proxy.connections.trafficSplit', '上传 / 下载', 'Up / Down')}
                value={`${formatBytesAscii(selectedConn.uploadBytes)} / ${formatBytesAscii(selectedConn.downloadBytes)}`}
                mono
              />
              <DetailRow
                label={t('proxy.connections.startTime', '建立时间', 'Started At')}
                value={selectedConn.start}
                mono
              />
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
      <span className={mono ? 'mono text-right break-all text-[var(--rh-text-primary)]' : 'text-right break-all text-[var(--rh-text-primary)]'}>
        {mono ? safeMonoAscii(value) : value}
      </span>
    </div>
  );
}
