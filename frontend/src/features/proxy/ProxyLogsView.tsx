import {
  CheckIcon,
  CopyIcon,
  DownloadIcon,
  PauseIcon,
  PlayIcon,
  SearchIcon,
  Trash2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import { Button, Input } from '@/components/ui';
import {
  isPureAscii,
  safeMonoAscii,
  tFallback,
  type ProxyLogEntry,
  type ProxyLogLevel,
} from '@/lib/proxy-types';

export interface ProxyLogsViewProps {
  locale: string;
  logs: ProxyLogEntry[];
  logSeq?: number;
  level: ProxyLogLevel;
  onChangeLevel: (level: ProxyLogLevel) => void;
  onClearLogs: () => void | Promise<void>;
}

const LEVELS: { id: ProxyLogLevel; label: string }[] = [
  { id: 'trace', label: 'TRACE' },
  { id: 'debug', label: 'DEBUG' },
  { id: 'info', label: 'INFO' },
  { id: 'warn', label: 'WARN' },
  { id: 'error', label: 'ERROR' },
];

const LEVEL_RANK: Record<string, number> = {
  trace: 0,
  debug: 1,
  info: 2,
  warn: 3,
  error: 4,
};

function renderHighlightedText(text: string, query: string): React.ReactNode {
  const q = query.trim();
  if (!q) return text;
  const lowerText = text.toLowerCase();
  const lowerQ = q.toLowerCase();
  const parts: React.ReactNode[] = [];
  let cursor = 0;
  let matchIdx = lowerText.indexOf(lowerQ, cursor);
  let keyIdx = 0;

  while (matchIdx !== -1) {
    if (matchIdx > cursor) {
      parts.push(text.slice(cursor, matchIdx));
    }
    const matched = text.slice(matchIdx, matchIdx + q.length);
    parts.push(
      <mark
        key={`m-${keyIdx}`}
        className="rounded-[2px] bg-[var(--rh-warning-soft)] px-0.5 text-[var(--rh-text-primary)]"
      >
        {matched}
      </mark>,
    );
    keyIdx += 1;
    cursor = matchIdx + q.length;
    matchIdx = lowerText.indexOf(lowerQ, cursor);
  }
  if (cursor < text.length) {
    parts.push(text.slice(cursor));
  }
  return parts.length > 0 ? parts : text;
}

function buildExportFilename(): string {
  const d = new Date();
  const pad = (n: number) => String(n).padStart(2, '0');
  return `logs-${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}-${pad(d.getHours())}.${pad(d.getMinutes())}.${pad(d.getSeconds())}.txt`;
}

function ProxyLogsViewImpl({
  locale,
  logs,
  logSeq = 0,
  level,
  onChangeLevel,
  onClearLogs,
}: ProxyLogsViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string) => tFallback(locale, key, zh, en);

  const [keyword, setKeyword] = useState('');
  const [pauseScroll, setPauseScroll] = useState(false);
  const [frozenLogs, setFrozenLogs] = useState<ProxyLogEntry[] | null>(null);
  const [copied, setCopied] = useState(false);
  const wellRef = useRef<HTMLDivElement | null>(null);

  const visibleSource = pauseScroll && frozenLogs !== null ? frozenLogs : logs;

  const filteredLogs = useMemo(() => {
    const minRank = LEVEL_RANK[level] ?? 2;
    const q = keyword.trim().toLowerCase();
    return visibleSource.filter((entry) => {
      const rank = LEVEL_RANK[entry.level.toLowerCase()] ?? 2;
      if (rank < minRank) return false;
      if (!q) return true;
      return `${entry.timestamp} ${entry.level} ${entry.payload}`.toLowerCase().includes(q);
    });
  }, [visibleSource, level, keyword]);

  const lastEntry = filteredLogs[filteredLogs.length - 1];
  const lastEntryKey = lastEntry
    ? `${lastEntry.timestamp}|${lastEntry.level}|${lastEntry.payload}`
    : '';

  useEffect(() => {
    if (pauseScroll || !wellRef.current) return;
    wellRef.current.scrollTop = wellRef.current.scrollHeight;
  }, [filteredLogs.length, lastEntryKey, logSeq, pauseScroll]);

  const handleTogglePause = () => {
    if (pauseScroll) {
      setPauseScroll(false);
      setFrozenLogs(null);
    } else {
      setFrozenLogs([...logs]);
      setPauseScroll(true);
    }
  };

  const formatPlainLogs = () =>
    filteredLogs
      .map((entry) => `${entry.timestamp} ${entry.level.toUpperCase().padEnd(5, ' ')} ${entry.payload}`)
      .join('\n');

  const handleCopyLogs = async () => {
    const text = formatPlainLogs();
    try {
      if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
      }
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // ignore clipboard errors in headless environments
    }
  };

  const handleExportLogs = () => {
    const text = formatPlainLogs();
    if (typeof document === 'undefined' || typeof URL === 'undefined') return;
    const blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = buildExportFilename();
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
  };

  const handleClear = async () => {
    if (pauseScroll) {
      setFrozenLogs([]);
    }
    await onClearLogs();
  };

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.logs.aria', '内核实时日志', 'Kernel Logs')}
      data-testid="proxy-view-logs"
    >
      <div className="flex min-w-0 flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[var(--rh-shadow-card)]">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[13px] font-semibold text-[var(--rh-text-primary)]">
              {t('proxy.logs.title', '实时日志流', 'Live Log Stream')}
            </span>
            <div
              className="inline-flex rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
              role="group"
              aria-label={t('proxy.logs.levelAria', '日志级别', 'Log level')}
            >
              {LEVELS.map((lv) => {
                const active = level === lv.id;
                return (
                  <button
                    key={lv.id}
                    type="button"
                    data-testid={`proxy-log-level-${lv.id}`}
                    aria-pressed={active}
                    onClick={() => onChangeLevel(lv.id)}
                    className={
                      active
                        ? 'mono h-6 cursor-pointer rounded-[6px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 text-[11px] font-semibold text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)] [[data-theme=dark]_&]:border-[var(--rh-border-default)] [[data-theme=dark]_&]:bg-[var(--rh-bg-muted)]'
                        : 'mono h-6 cursor-pointer rounded-[6px] border border-transparent px-2 text-[11px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                    }
                  >
                    {lv.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <div className="relative w-[190px]">
              <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-[var(--rh-text-muted)]" />
              <Input
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                placeholder={t('proxy.logs.searchPlaceholder', '过滤关键字...', 'Filter logs...')}
                aria-label={t('proxy.logs.searchAria', '过滤日志', 'Filter logs')}
                data-testid="proxy-logs-search"
                className="h-7 pl-8 text-[12px]"
              />
            </div>
            <Button
              size="xs"
              variant={pauseScroll ? 'primary' : 'default'}
              data-testid="proxy-logs-pause"
              onClick={handleTogglePause}
            >
              {pauseScroll ? <PlayIcon className="h-3 w-3" /> : <PauseIcon className="h-3 w-3" />}
              <span>
                {pauseScroll
                  ? t('proxy.logs.resumeScroll', '继续滚动', 'Follow')
                  : t('proxy.logs.pauseScroll', '暂停滚动', 'Pause')}
              </span>
            </Button>
            <Button
              size="xs"
              variant="default"
              disabled={filteredLogs.length === 0}
              data-testid="proxy-logs-copy"
              onClick={() => void handleCopyLogs()}
            >
              {copied ? <CheckIcon className="h-3 w-3" /> : <CopyIcon className="h-3 w-3" />}
              <span>
                {copied
                  ? t('proxy.logs.copied', '已复制', 'Copied')
                  : t('proxy.logs.copy', '复制', 'Copy')}
              </span>
            </Button>
            <Button
              size="xs"
              variant="default"
              disabled={filteredLogs.length === 0}
              data-testid="proxy-logs-export"
              onClick={handleExportLogs}
            >
              <DownloadIcon className="h-3 w-3" />
              <span>{t('proxy.logs.exportTxt', '导出 .txt', 'Export .txt')}</span>
            </Button>
            <Button
              size="xs"
              variant="ghost"
              data-testid="proxy-logs-clear"
              onClick={() => void handleClear()}
            >
              <Trash2Icon className="h-3 w-3" />
              <span>{t('proxy.logs.clear', '清空', 'Clear')}</span>
            </Button>
          </div>
        </div>

        <div
          ref={wellRef}
          data-testid="proxy-logs-well"
          className="max-h-[420px] min-h-[260px] overflow-auto rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] p-3.5 text-[var(--rh-term-fg)]"
        >
          <div
            role="log"
            aria-live="off"
            className="m-0 flex flex-col text-[11.5px] leading-[1.6] break-all"
            data-testid="proxy-logs-pre"
          >
            {filteredLogs.length === 0 ? (
              <span className="mono">-- no log entries --</span>
            ) : (
              filteredLogs.map((entry, idx) => {
                const prefix = safeMonoAscii(
                  `${entry.timestamp} ${entry.level.toUpperCase().padEnd(5, ' ')} `,
                );
                const payloadAscii = isPureAscii(entry.payload);
                const payloadDisplay = payloadAscii ? safeMonoAscii(entry.payload) : entry.payload;
                return (
                  <div key={`${idx}-${entry.timestamp}-${entry.level}`} className="whitespace-pre-wrap">
                    <span className="mono">{renderHighlightedText(prefix, keyword)}</span>
                    <span className={payloadAscii ? 'mono' : ''}>
                      {renderHighlightedText(payloadDisplay, keyword)}
                    </span>
                  </div>
                );
              })
            )}
          </div>
        </div>
      </div>
    </section>
  );
}

export const ProxyLogsView = memo(ProxyLogsViewImpl);
ProxyLogsView.displayName = 'ProxyLogsView';
