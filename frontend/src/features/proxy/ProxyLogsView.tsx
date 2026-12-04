import { PauseIcon, PlayIcon, SearchIcon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Input } from '@/components/ui';
import {
  safeMonoAscii,
  tFallback,
  type ProxyLogEntry,
  type ProxyLogLevel,
} from '@/lib/proxy-types';

export interface ProxyLogsViewProps {
  locale: string;
  logs: ProxyLogEntry[];
  level: ProxyLogLevel;
  onChangeLevel: (level: ProxyLogLevel) => void;
  onClearLogs: () => void | Promise<void>;
}

const LEVELS: { id: ProxyLogLevel; label: string }[] = [
  { id: 'debug', label: 'DEBUG' },
  { id: 'info', label: 'INFO' },
  { id: 'warn', label: 'WARN' },
  { id: 'error', label: 'ERROR' },
];

const LEVEL_RANK: Record<string, number> = {
  debug: 0,
  info: 1,
  warn: 2,
  error: 3,
};

export function ProxyLogsView({
  locale,
  logs,
  level,
  onChangeLevel,
  onClearLogs,
}: ProxyLogsViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string) => tFallback(locale, key, zh, en);

  const [keyword, setKeyword] = useState('');
  const [pauseScroll, setPauseScroll] = useState(false);
  const wellRef = useRef<HTMLDivElement | null>(null);

  const filteredLogs = useMemo(() => {
    const minRank = LEVEL_RANK[level] ?? 1;
    const q = keyword.trim().toLowerCase();
    return logs.filter((entry) => {
      const rank = LEVEL_RANK[entry.level.toLowerCase()] ?? 1;
      if (rank < minRank) return false;
      if (!q) return true;
      return `${entry.timestamp} ${entry.level} ${entry.payload}`.toLowerCase().includes(q);
    });
  }, [logs, level, keyword]);

  useEffect(() => {
    if (pauseScroll || !wellRef.current) return;
    wellRef.current.scrollTop = wellRef.current.scrollHeight;
  }, [filteredLogs.length, pauseScroll]);

  const terminalText = useMemo(() => {
    if (filteredLogs.length === 0) {
      return '-- no log entries --';
    }
    return filteredLogs
      .map((entry) =>
        safeMonoAscii(
          `${entry.timestamp} ${entry.level.toUpperCase().padEnd(5, ' ')} ${entry.payload}`,
        ),
      )
      .join('\n');
  }, [filteredLogs]);

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.logs.aria', '内核实时日志', 'Kernel Logs')}
      data-testid="proxy-view-logs"
    >
      <div className="flex min-w-0 flex-col gap-3 rounded-[14px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[0_1px_2px_rgba(15,23,42,0.03)]">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[13px] font-semibold text-[var(--rh-text-primary)]">
              {t('proxy.logs.title', '实时日志流', 'Live Log Stream')}
            </span>
            <div
              className="inline-flex rounded-[8px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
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
                        ? 'mono h-6 cursor-pointer rounded-[6px] bg-[var(--rh-bg-surface)] px-2 text-[11px] font-semibold text-[var(--rh-text-primary)] shadow-xs'
                        : 'mono h-6 cursor-pointer rounded-[6px] px-2 text-[11px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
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
              onClick={() => setPauseScroll((v) => !v)}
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
              variant="ghost"
              data-testid="proxy-logs-clear"
              onClick={() => void onClearLogs()}
            >
              <Trash2Icon className="h-3 w-3" />
              <span>{t('proxy.logs.clear', '清空', 'Clear')}</span>
            </Button>
          </div>
        </div>

        <div
          ref={wellRef}
          className="max-h-[420px] min-h-[260px] overflow-auto rounded-[10px] border border-[var(--rh-border-subtle)] bg-[#0b1019] p-3.5 text-[#d7e2f2]"
        >
          <pre
            className="mono m-0 text-[11.5px] leading-[1.6] whitespace-pre-wrap break-all"
            data-testid="proxy-logs-pre"
          >
            {terminalText}
          </pre>
        </div>
      </div>
    </section>
  );
}
