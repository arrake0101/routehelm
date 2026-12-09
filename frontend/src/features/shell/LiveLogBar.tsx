import { BotIcon, ChevronDownIcon, ChevronUpIcon, TerminalIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useMemo, useState } from 'react';
import { Badge, Button, Input } from '@/components/ui';
import type { LogEntry } from '@/lib/bridge/types';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { useLiveLogs } from '@/lib/runtime-stores';

export interface LiveLogBarProps {
  expanded: boolean;
  logs?: LogEntry[];
  locale: string;
  onToggleExpanded: () => void;
  onAskAgent: (summary: string) => void;
}

const CATEGORIES: Array<{ id: string; labelKey: string }> = [
  { id: 'all', labelKey: 'core.shell.logbar.all' },
  { id: 'workflow', labelKey: 'core.shell.logbar.workflow' },
  { id: 'cron', labelKey: 'core.shell.logbar.cron' },
  { id: 'agent_audit', labelKey: 'core.shell.logbar.agentAudit' },
  { id: 'alert', labelKey: 'core.shell.logbar.alert' },
];

const EMPTY_LOGS: LogEntry[] = [];

function LiveLogBarImpl({
  expanded,
  logs: logsProp,
  locale,
  onToggleExpanded,
  onAskAgent,
}: LiveLogBarProps): React.ReactElement {
  const logs = useLiveLogs(logsProp);
  const [category, setCategory] = useState('all');
  const [query, setQuery] = useState('');
  const t = (k: string) => translate(locale, k);

  const alertCount = useMemo(() => {
    let count = 0;
    for (let i = 0; i < logs.length; i++) {
      const l = logs[i];
      if (l.level === 'warn' || l.level === 'error' || l.category === 'alert') {
        count += 1;
      }
    }
    return count;
  }, [logs]);

  const filtered = useMemo(() => {
    if (!expanded) return EMPTY_LOGS;
    const q = query.trim().toLowerCase();
    return logs.filter((entry) => {
      if (category !== 'all' && entry.category !== category) return false;
      if (q && !`${entry.source} ${entry.message} ${entry.category}`.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [expanded, logs, category, query]);

  const latest = logs[logs.length - 1];
  const latestLine = useMemo(
    () =>
      latest
        ? stripCjkInMono(`[${latest.timestamp.slice(11, 19)}] ${latest.source}: ${latest.message}`)
        : '[00:00:00] system: RouteHelm ready',
    [latest],
  );

  const filteredSummary = useMemo(() => {
    if (!expanded) return '';
    if (filtered.length === 0) return latestLine;
    return filtered
      .slice(-10)
      .map((entry) =>
        stripCjkInMono(
          `[${entry.timestamp.slice(11, 19)}] [${entry.category}/${entry.level}] ${entry.source}: ${entry.message}`,
        ),
      )
      .join('\n');
  }, [expanded, filtered, latestLine]);

  if (!expanded) {
    return (
      <footer className="rh-logbar" data-testid="live-log-bar">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <TerminalIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
          <span className="mono truncate text-[11.5px] text-[var(--rh-text-secondary)]">
            {latestLine}
          </span>
          {alertCount > 0 && (
            <Badge variant="warning" className="shrink-0">
              {alertCount}
            </Badge>
          )}
        </div>
        <Button
          size="xs"
          variant="ghost"
          aria-label={t('core.shell.logbar.expand')}
          onClick={onToggleExpanded}
          data-testid="logbar-toggle"
        >
          <ChevronUpIcon className="h-3.5 w-3.5" />
          <span>{t('core.shell.logbar.expand')}</span>
        </Button>
      </footer>
    );
  }

  return (
    <footer className="rh-logbar is-expanded" data-testid="live-log-bar">
      <div className="rh-logbar-header">
        <div className="flex flex-wrap items-center gap-1">
          {CATEGORIES.map((cat) => (
            <Button
              key={cat.id}
              size="xs"
              variant={category === cat.id ? 'primary' : 'ghost'}
              aria-label={t(cat.labelKey)}
              onClick={() => setCategory(cat.id)}
            >
              {t(cat.labelKey)}
            </Button>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <Input
            aria-label={t('core.shell.logbar.searchAria')}
            placeholder={t('core.shell.logbar.searchPlaceholder')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="h-6 w-[160px] text-[11.5px]"
            data-testid="logbar-search"
          />
          <Button
            size="xs"
            variant="agent"
            aria-label={t('core.shell.logbar.askAgent')}
            onClick={() => onAskAgent(filteredSummary)}
            data-testid="logbar-ask-agent"
          >
            <BotIcon className="h-3 w-3" />
            <span>{t('core.shell.logbar.askAgent')}</span>
          </Button>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.shell.logbar.collapse')}
            onClick={onToggleExpanded}
            data-testid="logbar-toggle"
          >
            <ChevronDownIcon className="h-3.5 w-3.5" />
            <span>{t('core.shell.logbar.collapse')}</span>
          </Button>
        </div>
      </div>

      {filtered.length === 0 ? (
        <div
          role="log"
          aria-label={t('core.shell.logbar.streamAria')}
          data-testid="logbar-empty"
          className="flex min-h-0 flex-1 items-center justify-center bg-[var(--rh-bg-terminal)] px-3 py-4 text-[12px] text-[var(--rh-term-fg)]/70"
        >
          {t('core.shell.logbar.empty')}
        </div>
      ) : (
        <div
          className="rh-logbar-stream"
          role="log"
          aria-label={t('core.shell.logbar.streamAria')}
        >
          {filtered.map((entry) => (
            <div key={entry.id} className="whitespace-pre-wrap">
              {stripCjkInMono(
                `[${entry.timestamp.slice(11, 19)}] [${entry.category}/${entry.level}] ${entry.source}: ${entry.message}`,
              )}
            </div>
          ))}
        </div>
      )}
    </footer>
  );
}

export const LiveLogBar = memo(LiveLogBarImpl);
LiveLogBar.displayName = 'LiveLogBar';
