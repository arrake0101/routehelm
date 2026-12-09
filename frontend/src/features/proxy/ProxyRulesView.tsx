import { RefreshCwIcon, SearchIcon, ShieldCheckIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useMemo, useState } from 'react';
import { Badge, Button, Input } from '@/components/ui';
import { isPureAscii, safeMonoAscii, tFallback, type ProxyRuleDTO } from '@/lib/proxy-types';

export interface ProxyRulesViewProps {
  locale: string;
  rules: ProxyRuleDTO[];
  loading?: boolean;
  onRefresh: () => void | Promise<void>;
}

function ProxyRulesViewImpl({
  locale,
  rules,
  loading,
  onRefresh,
}: ProxyRulesViewProps): React.ReactElement {
  const t = (key: string, zh: string, en: string, vars?: Record<string, string | number>) =>
    tFallback(locale, key, zh, en, vars);

  const [keyword, setKeyword] = useState('');
  const [onlyAntiLoop, setOnlyAntiLoop] = useState(false);

  const antiLoopCount = useMemo(() => rules.filter((r) => r.antiLoop).length, [rules]);

  const filtered = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    return rules.filter((r) => {
      if (onlyAntiLoop && !r.antiLoop) return false;
      if (!q) return true;
      return `${r.type} ${r.payload} ${r.proxy}`.toLowerCase().includes(q);
    });
  }, [rules, keyword, onlyAntiLoop]);

  return (
    <section
      className="flex min-w-0 flex-col gap-3.5"
      aria-label={t('proxy.rules.aria', '分流规则列表', 'Routing Rules')}
      data-testid="proxy-view-rules"
    >
      <div className="flex min-w-0 flex-col gap-3 rounded-[var(--rh-radius-lg)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-5 py-4 shadow-[var(--rh-shadow-card)]">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="relative min-w-[200px] flex-1 @[540px]:max-w-[320px]">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-[var(--rh-text-muted)]" />
            <Input
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              placeholder={t('proxy.rules.searchPlaceholder', '搜索规则类型 / 域名 / 出站...', 'Search rule type / payload / proxy...')}
              aria-label={t('proxy.rules.searchAria', '搜索规则', 'Search rules')}
              data-testid="proxy-rules-search"
              className="pl-8"
            />
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant={onlyAntiLoop ? 'primary' : 'default'}
              data-testid="proxy-rules-antiloop-filter"
              onClick={() => setOnlyAntiLoop((v) => !v)}
            >
              <ShieldCheckIcon className="h-3 w-3" />
              <span>
                {t('proxy.rules.antiLoopOnly', '防自环直连', 'Anti-Loop Direct')}
              </span>
              <span className="mono">{antiLoopCount}</span>
            </Button>
            <Button
              size="xs"
              variant="ghost"
              disabled={loading}
              data-testid="proxy-rules-refresh"
              onClick={() => void onRefresh()}
            >
              <RefreshCwIcon className={loading ? 'h-3 w-3 animate-spin' : 'h-3 w-3'} />
              <span>{t('proxy.common.refresh', '刷新', 'Refresh')}</span>
            </Button>
          </div>
        </div>

        <div className="flex flex-col gap-2" data-testid="proxy-rules-list">
          {filtered.length === 0 ? (
            <div className="py-8 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('proxy.rules.empty', '没有匹配的规则条目。', 'No matching routing rules.')}
            </div>
          ) : (
            filtered.map((rule) => (
              <div
                key={`${rule.index}-${rule.type}-${rule.payload}`}
                data-testid={rule.antiLoop ? `proxy-rule-antiloop-${rule.index}` : `proxy-rule-${rule.index}`}
                className={
                  rule.antiLoop
                    ? 'flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-success-border)] bg-[var(--rh-success-soft)]/50 px-3.5 py-2.5'
                    : 'flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-3.5 py-2.5'
                }
              >
                <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                  <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                    #{rule.index + 1}
                  </span>
                  <Badge variant={rule.antiLoop ? 'success' : 'neutral'}>
                    <span className={isPureAscii(rule.type) ? 'mono' : ''}>
                      {isPureAscii(rule.type) ? safeMonoAscii(rule.type) : rule.type}
                    </span>
                  </Badge>
                  {rule.antiLoop && (
                    <Badge variant="success">
                      <ShieldCheckIcon className="h-3 w-3" />
                      <span>{t('proxy.rules.antiLoopBadge', '防自环置顶直连', 'Anti-Loop Guard')}</span>
                    </Badge>
                  )}
                  <span
                    className={
                      isPureAscii(rule.payload)
                        ? 'mono min-w-0 break-all text-[12.5px] text-[var(--rh-text-primary)]'
                        : 'min-w-0 break-all text-[12.5px] text-[var(--rh-text-primary)]'
                    }
                  >
                    {isPureAscii(rule.payload) ? safeMonoAscii(rule.payload) : rule.payload}
                  </span>
                </div>
                <Badge
                  variant={
                    rule.proxy.toLowerCase() === 'direct'
                      ? 'success'
                      : rule.proxy.toLowerCase() === 'strict'
                        ? 'primary'
                        : 'neutral'
                  }
                >
                  <span className={isPureAscii(rule.proxy) ? 'mono' : ''}>
                    {isPureAscii(rule.proxy) ? safeMonoAscii(rule.proxy) : rule.proxy}
                  </span>
                </Badge>
              </div>
            ))
          )}
        </div>
      </div>
    </section>
  );
}

export const ProxyRulesView = memo(ProxyRulesViewImpl);
ProxyRulesView.displayName = 'ProxyRulesView';
