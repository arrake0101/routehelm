import { SearchIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import {
  Badge,
  Dialog,
  DialogDescription,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
} from '@/components/ui';
import { ShellApi, type PaletteItem } from '@/lib/bridge';
import { resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';

export interface CommandPaletteProps {
  open: boolean;
  locale: string;
  onOpenChange: (open: boolean) => void;
  onExecuteAction: (action: string) => void;
}

const PALETTE_GROUP_KEYS: Record<string, string> = {
  navigation: 'core.shell.palette.group.navigation',
  action: 'core.shell.palette.group.action',
  workflow: 'core.shell.palette.group.workflow',
  subscription: 'core.shell.palette.group.subscription',
  settings: 'core.shell.palette.group.settings',
  host: 'core.shell.palette.group.host',
};

function tPalette(locale: string, key: string, fallbackZh: string, fallbackEn: string): string {
  const out = translate(locale, key);
  if (out !== key) return out;
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? fallbackZh : fallbackEn;
}

function mergeMonitorNavItem(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  if (items.some((item) => item.action === 'route:monitor')) {
    return items;
  }
  const title = tPalette(
    locale,
    'core.shell.nav.monitor',
    '监控大盘',
    'Monitor',
  );
  const subtitle = tPalette(
    locale,
    'core.monitor.subtitle',
    '全舰队实时硬件负载、三网延迟与云端面板主题总览',
    'Real-time fleet load, multi-carrier latency & cloud panel theme overview',
  );
  const trimmed = query.trim().toLowerCase();
  if (trimmed) {
    const keywords = [
      title,
      subtitle,
      'monitor',
      'dashboard',
      'probe',
      'telemetry',
      'cfsm',
      'theme',
      'route:monitor',
      '监控',
      '监控大盘',
      '大盘',
      '探针',
      '主题',
      '三网延迟',
    ]
      .join(' ')
      .toLowerCase();
    if (!keywords.includes(trimmed)) {
      return items;
    }
  }
  const monitorItem: PaletteItem = {
    id: 'nav-monitor',
    group: 'navigation',
    title,
    subtitle,
    action: 'route:monitor',
  };
  const hostIdx = items.findIndex((item) => item.action === 'route:hosts');
  const wfIdx = items.findIndex((item) => item.action === 'route:workflows');
  if (hostIdx >= 0 && wfIdx >= 0) {
    const next = [...items];
    next.splice(hostIdx + 1, 0, monitorItem);
    return next;
  }
  return [...items, monitorItem];
}

function mergeSubscriptionsNavItem(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  if (items.some((item) => item.action === 'route:subscriptions')) {
    return items;
  }
  const title = tPalette(
    locale,
    'core.shell.palette.subscriptionsTitle',
    '节点与订阅工作台',
    'Nodes & Subscriptions',
  );
  const subtitle = tPalette(
    locale,
    'core.shell.palette.subscriptionsSubtitle',
    '多源节点池、分级分流规则与 sing-box 订阅发布',
    'Manage proxy node pool, tiered routing & sing-box subscription publishing',
  );
  const trimmed = query.trim().toLowerCase();
  if (trimmed) {
    const keywords = [
      title,
      subtitle,
      'subscriptions',
      'subscription',
      'nodes',
      'proxy',
      'routing',
      'publish',
      'sing-box',
      'route:subscriptions',
      '节点与订阅',
      '节点池',
      '订阅',
      '分流',
      '发布',
    ]
      .join(' ')
      .toLowerCase();
    if (!keywords.includes(trimmed)) {
      return items;
    }
  }
  const subItem: PaletteItem = {
    id: 'nav-subscriptions',
    group: 'navigation',
    title,
    subtitle,
    action: 'route:subscriptions',
  };
  const wfIdx = items.findIndex((item) => item.action === 'route:workflows');
  if (wfIdx >= 0) {
    const next = [...items];
    next.splice(wfIdx + 1, 0, subItem);
    return next;
  }
  const hostIdx = items.findIndex((item) => item.action === 'route:hosts');
  if (hostIdx >= 0) {
    const next = [...items];
    next.splice(hostIdx + 1, 0, subItem);
    return next;
  }
  return [subItem, ...items];
}

function mergeProbeHubSettingsItem(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  if (items.some((item) => item.action === 'settings:probeHub')) {
    return items;
  }
  const title = tPalette(
    locale,
    'core.shell.palette.probeHubTitle',
    '探针中枢设置',
    'Probe Hub Settings',
  );
  const subtitle = tPalette(
    locale,
    'core.shell.palette.probeHubSubtitle',
    '配置 Cloudflare Workers 与指定主机兜底探针、实时推送状态与密钥轮换',
    'Configure Cloudflare Workers & host fallback probe hub, live push status & token rotation',
  );
  const trimmed = query.trim().toLowerCase();
  if (trimmed) {
    const keywords = [
      title,
      subtitle,
      'probe',
      'probehub',
      'probe hub',
      'telemetry',
      'cloudflare',
      'worker',
      'settings:probeHub',
      '探针',
      '探针中枢',
      '遥测',
      '三网延迟',
    ]
      .join(' ')
      .toLowerCase();
    if (!keywords.includes(trimmed)) {
      return items;
    }
  }
  const probeItem: PaletteItem = {
    id: 'nav-settings-probe-hub',
    group: 'settings',
    title,
    subtitle,
    action: 'settings:probeHub',
  };
  return [...items, probeItem];
}

function mergeProxyNavItem(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  if (items.some((item) => item.action === 'route:proxy')) {
    return items;
  }
  const title = tPalette(
    locale,
    'core.shell.palette.proxyTitle',
    '本机代理',
    'Local Proxy',
  );
  const subtitle = tPalette(
    locale,
    'core.shell.palette.proxySubtitle',
    '托管 sing-box 内核、策略组切换、实时连接与防自环守护',
    'Managed sing-box core, group switching, live connections & anti-loop guard',
  );
  const trimmed = query.trim().toLowerCase();
  if (trimmed) {
    const keywords = [
      title,
      subtitle,
      'proxy',
      'local proxy',
      'sing-box',
      'singbox',
      'clash',
      'sysproxy',
      'route:proxy',
      '本机代理',
      '代理',
      '系统代理',
      '内核',
      '分流',
      '连接',
      '规则',
    ]
      .join(' ')
      .toLowerCase();
    if (!keywords.includes(trimmed)) {
      return items;
    }
  }
  const proxyItem: PaletteItem = {
    id: 'nav-proxy',
    group: 'navigation',
    title,
    subtitle,
    action: 'route:proxy',
  };
  const wfIdx = items.findIndex((item) => item.action === 'route:workflows');
  const subIdx = items.findIndex((item) => item.action === 'route:subscriptions');
  if (wfIdx >= 0 && subIdx >= 0) {
    const next = [...items];
    next.splice(subIdx + 1, 0, proxyItem);
    return next;
  }
  if (wfIdx >= 0) {
    const next = [...items];
    next.splice(wfIdx + 1, 0, proxyItem);
    return next;
  }
  return [...items, proxyItem];
}

function mergeLocalProxySettingsItem(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  if (items.some((item) => item.action === 'settings:localProxy')) {
    return items;
  }
  const title = tPalette(
    locale,
    'core.shell.palette.localProxySettingsTitle',
    '本机代理与内核设置',
    'Local Proxy & Kernel Settings',
  );
  const subtitle = tPalette(
    locale,
    'core.shell.palette.localProxySettingsSubtitle',
    '管理托管 sing-box 内核下载、Mixed 监听端口与系统代理绕过列表',
    'Manage sing-box kernel downloads, Mixed listener port & system proxy bypass list',
  );
  const trimmed = query.trim().toLowerCase();
  if (trimmed) {
    const keywords = [
      title,
      subtitle,
      'proxy',
      'localproxy',
      'local proxy',
      'kernel',
      'sing-box',
      'mixed',
      '7897',
      'bypass',
      'settings:localProxy',
      '本机代理与内核',
      '代理设置',
      '内核设置',
      '端口',
      '绕过',
    ]
      .join(' ')
      .toLowerCase();
    if (!keywords.includes(trimmed)) {
      return items;
    }
  }
  const localProxyItem: PaletteItem = {
    id: 'nav-settings-local-proxy',
    group: 'settings',
    title,
    subtitle,
    action: 'settings:localProxy',
  };
  return [...items, localProxyItem];
}

function mergeAgentWorkspaceNavItem(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  if (items.some((item) => item.action === 'route:agent')) {
    return items;
  }
  const title = tPalette(
    locale,
    'core.shell.nav.agentWorkspace',
    'AI 运维台',
    'AI Ops',
  );
  const subtitle = tPalette(
    locale,
    'core.shell.palette.agentWorkspaceSubtitle',
    '全屏对话运维、凭据自动加密封存与标准化上线执行',
    'Full-stage conversational ops, sealed credentials & runbook execution',
  );
  const trimmed = query.trim().toLowerCase();
  if (trimmed) {
    const keywords = [
      title,
      subtitle,
      'agent',
      'ai',
      'ai ops',
      'ops',
      'chat',
      'runbook',
      'route:agent',
      '运维',
      'ai 运维台',
      '运维台',
      '对话',
      '助手',
    ]
      .join(' ')
      .toLowerCase();
    if (!keywords.includes(trimmed)) {
      return items;
    }
  }
  const agentItem: PaletteItem = {
    id: 'nav-agent',
    group: 'navigation',
    title,
    subtitle,
    action: 'route:agent',
  };
  const hostIdx = items.findIndex((item) => item.action === 'route:hosts');
  const wfIdx = items.findIndex((item) => item.action === 'route:workflows');
  if (hostIdx >= 0 && wfIdx >= 0) {
    const next = [...items];
    next.splice(hostIdx + 1, 0, agentItem);
    return next;
  }
  return [...items, agentItem];
}

function mergeSpeedtestAndRouteNavItems(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  const out = [...items];
  const trimmed = query.trim().toLowerCase();

  if (!out.some((item) => item.action === 'route:speedtest')) {
    const title = tPalette(locale, 'core.shell.nav.speedtest', '节点测速', 'Node Speedtest');
    const subtitle = tPalette(
      locale,
      'core.speedtest.subtitle',
      '默认单线程 Single · speed.skk.moe 1:1 持续吞吐、定时测速与日志分析',
      'Default Single-stream · speed.skk.moe 1:1 benchmark, schedules & logs',
    );
    const kw = `${title} ${subtitle} speedtest bench single multi 节点测速 测速 单线程 晚高峰 route:speedtest`.toLowerCase();
    if (!trimmed || kw.includes(trimmed)) {
      out.push({
        id: 'nav-speedtest',
        group: 'navigation',
        title,
        subtitle,
        action: 'route:speedtest',
      });
    }
  }

  if (!out.some((item) => item.action === 'route:routetrace')) {
    const title = tPalette(locale, 'core.shell.nav.routetrace', '线路轨迹', 'Route Trace');
    const subtitle = tPalette(
      locale,
      'core.routetrace.subtitle',
      '裸机与节点真实去回程逐跳路由追踪、CN2 GIA/9929/CMIN2 识别与 AI 诊断',
      'Outbound & SSH return hop trajectory, carrier ASN classification & AI verdict',
    );
    const kw = `${title} ${subtitle} routetrace traceroute mtr cn2 gia 9929 cmin2 163 线路轨迹 路由 去程 回程 裸机 route:routetrace`.toLowerCase();
    if (!trimmed || kw.includes(trimmed)) {
      out.push({
        id: 'nav-routetrace',
        group: 'navigation',
        title,
        subtitle,
        action: 'route:routetrace',
      });
    }
  }
  return out;
}

function mergeBuiltinPaletteItems(
  items: PaletteItem[],
  query: string,
  locale: string,
): PaletteItem[] {
  return mergeLocalProxySettingsItem(
    mergeProbeHubSettingsItem(
      mergeSpeedtestAndRouteNavItems(
        mergeProxyNavItem(
          mergeSubscriptionsNavItem(
            mergeMonitorNavItem(mergeAgentWorkspaceNavItem(items, query, locale), query, locale),
            query,
            locale,
          ),
          query,
          locale,
        ),
        query,
        locale,
      ),
      query,
      locale,
    ),
    query,
    locale,
  );
}

export function CommandPalette({
  open,
  locale,
  onOpenChange,
  onExecuteAction,
}: CommandPaletteProps): React.ReactElement {
  const [query, setQuery] = useState('');
  const [items, setItems] = useState<PaletteItem[]>([]);
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const itemRefs = useRef<Array<HTMLDivElement | null>>([]);
  const t = (k: string) => translate(locale, k);

  const groupLabel = (group: string) => {
    const lowered = group.toLowerCase();
    if (lowered === 'subscription') {
      return tPalette(locale, 'core.shell.palette.group.subscription', '订阅', 'Subscription');
    }
    const key = PALETTE_GROUP_KEYS[lowered];
    return key ? t(key) : group;
  };

  useEffect(() => {
    if (!open) {
      setQuery('');
      setActiveIndex(0);
      return;
    }
    setActiveIndex(0);
    inputRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    void ShellApi.searchCommandPalette(query)
      .then((res) => {
        if (!cancelled) {
          setItems(mergeBuiltinPaletteItems(res, query, locale));
          setActiveIndex(0);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setItems(mergeBuiltinPaletteItems([], query, locale));
          setActiveIndex(0);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [open, query, locale]);

  useEffect(() => {
    const el = itemRefs.current[activeIndex];
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [activeIndex, items]);

  const executeItem = (item: PaletteItem | undefined) => {
    if (!item) return;
    onExecuteAction(item.action);
    onOpenChange(false);
  };

  const activeItem = items[activeIndex];

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup closeLabel={t('core.shell.palette.close')} className="max-w-[540px]">
        <DialogHeader>
          <DialogTitle>{t('core.shell.nav.palette')}</DialogTitle>
          <DialogDescription>{t('core.shell.palette.placeholder')}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-2.5 p-3">
          <div className="relative flex items-center">
            <SearchIcon className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
            <Input
              ref={inputRef}
              autoFocus
              role="combobox"
              aria-expanded={open}
              aria-controls="command-palette-listbox"
              aria-activedescendant={activeItem ? `palette-option-${activeIndex}` : undefined}
              aria-label={t('core.shell.palette.placeholder')}
              placeholder={t('core.shell.palette.placeholder')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  e.stopPropagation();
                  if (items.length > 0) {
                    setActiveIndex((prev) => (prev + 1) % items.length);
                  }
                  return;
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  e.stopPropagation();
                  if (items.length > 0) {
                    setActiveIndex((prev) => (prev - 1 + items.length) % items.length);
                  }
                  return;
                }
                if (e.key === 'Enter') {
                  e.preventDefault();
                  e.stopPropagation();
                  if (!e.nativeEvent.isComposing && items.length > 0) {
                    executeItem(items[activeIndex] ?? items[0]);
                  }
                }
              }}
              className="pl-8"
              data-testid="palette-input"
            />
          </div>

          <div
            id="command-palette-listbox"
            role="listbox"
            aria-label={t('core.shell.nav.palette')}
            className="flex max-h-[300px] flex-col gap-1 overflow-y-auto"
          >
            {items.length === 0 ? (
              <div className="py-6 text-center text-[12px] text-[var(--rh-text-muted)]">
                {t('core.shell.palette.empty')}
              </div>
            ) : (
              items.map((item, idx) => {
                const isActive = idx === activeIndex;
                return (
                  <div
                    key={item.id}
                    id={`palette-option-${idx}`}
                    ref={(el) => {
                      itemRefs.current[idx] = el;
                    }}
                    role="option"
                    aria-selected={isActive}
                  >
                    <button
                      type="button"
                      aria-label={item.title}
                      data-testid={`palette-item-${item.id}`}
                      data-active={isActive ? 'true' : undefined}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          e.stopPropagation();
                          if (!e.nativeEvent.isComposing) {
                            executeItem(item);
                          }
                        }
                      }}
                      onClick={(e) => {
                        e.stopPropagation();
                        executeItem(item);
                      }}
                      className={
                        isActive
                          ? 'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] px-2.5 py-2 text-left'
                          : 'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-2 text-left hover:border-[var(--rh-border-subtle)] hover:bg-[var(--rh-bg-subtle)]'
                      }
                    >
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                          {item.title}
                        </div>
                        <div className="truncate text-[11.5px] text-[var(--rh-text-muted)]">
                          {item.subtitle}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        <Badge variant="neutral">{groupLabel(item.group)}</Badge>
                        {item.shortcut && (
                          <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(item.shortcut)}
                          </span>
                        )}
                      </div>
                    </button>
                  </div>
                );
              })
            )}
          </div>
        </div>
      </DialogPopup>
    </Dialog>
  );
}
