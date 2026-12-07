import type * as React from 'react';
import { memo } from 'react';
import { cn } from '@/components/ui';
import type { MonitorDashboardLayout, MonitorDashboardTheme } from '@/lib/bridge';

export type ResolvedMonitorSkin = 'routehelm' | 'lumina' | 'horizon' | 'atlas' | 'crt';

export interface MonitorSkinDefinition {
  id: ResolvedMonitorSkin;
  nameKey: string;
  descKey: string;
  recommendedLayout: MonitorDashboardLayout;
  swatchLight: string;
  swatchDark: string;
  accentLight: string;
  accentDark: string;
}

export const MONITOR_SKIN_CATALOG: MonitorSkinDefinition[] = [
  {
    id: 'routehelm',
    nameKey: 'core.monitor.skin.routehelm',
    descKey: 'core.monitor.skin.routehelmDesc',
    recommendedLayout: 'cards',
    swatchLight: '#f8f8f6',
    swatchDark: '#1b1b19',
    accentLight: '#1f4e5f',
    accentDark: '#9ec5d6',
  },
  {
    id: 'lumina',
    nameKey: 'core.monitor.skin.lumina',
    descKey: 'core.monitor.skin.luminaDesc',
    recommendedLayout: 'cards',
    swatchLight: '#f0f9ff',
    swatchDark: '#172538',
    accentLight: '#0369a1',
    accentDark: '#38bdf8',
  },
  {
    id: 'horizon',
    nameKey: 'core.monitor.skin.horizon',
    descKey: 'core.monitor.skin.horizonDesc',
    recommendedLayout: 'cards',
    swatchLight: '#f0fdfa',
    swatchDark: '#132a28',
    accentLight: '#0f766e',
    accentDark: '#2dd4bf',
  },
  {
    id: 'atlas',
    nameKey: 'core.monitor.skin.atlas',
    descKey: 'core.monitor.skin.atlasDesc',
    recommendedLayout: 'table',
    swatchLight: '#f4f4f1',
    swatchDark: '#181816',
    accentLight: '#1f4e5f',
    accentDark: '#9ec5d6',
  },
  {
    id: 'crt',
    nameKey: 'core.monitor.skin.crt',
    descKey: 'core.monitor.skin.crtDesc',
    recommendedLayout: 'atlas',
    swatchLight: '#f2f5f0',
    swatchDark: '#101713',
    accentLight: '#14532d',
    accentDark: '#34d399',
  },
];

const VALID_THEMES = new Set<string>(['sync', 'routehelm', 'lumina', 'horizon', 'atlas', 'crt']);

export function normalizeMonitorTheme(raw?: string): MonitorDashboardTheme {
  const clean = (raw || '').trim().toLowerCase();
  if (clean && VALID_THEMES.has(clean)) {
    return clean as MonitorDashboardTheme;
  }
  return 'sync';
}

export function mapCloudThemeToSkin(
  themeUrl?: string,
  themeName?: string,
  themeId?: string,
): ResolvedMonitorSkin {
  const url = (themeUrl || '').trim().toLowerCase();
  const name = (themeName || '').trim().toLowerCase();
  const id = (themeId || '').trim().toLowerCase();
  const hay = `${id} ${name} ${url}`;

  if (!url && (!name || name.includes('official') || id === 'official-default')) {
    return 'routehelm';
  }
  if (hay.includes('crt') || hay.includes('terminal') || hay.includes('retro') || hay.includes('geek') || hay.includes('matrix')) {
    return 'crt';
  }
  if (hay.includes('horizon') || hay.includes('beszel') || hay.includes('dial') || hay.includes('ring')) {
    return 'horizon';
  }
  if (hay.includes('atlas') || hay.includes('emerald') || hay.includes('minimal') || hay.includes('ops')) {
    return 'atlas';
  }
  if (hay.includes('lumina') || hay.includes('aurora') || hay.includes('glass') || hay.includes('komari') || hay.includes('nezha')) {
    return 'lumina';
  }
  if (url) {
    return 'lumina';
  }
  return 'routehelm';
}

export function resolveMonitorSkin(
  pref: MonitorDashboardTheme,
  activeThemeUrl?: string,
  activeThemeName?: string,
): ResolvedMonitorSkin {
  if (pref !== 'sync') {
    return pref;
  }
  return mapCloudThemeToSkin(activeThemeUrl, activeThemeName);
}

export function getSkinDefinition(id: ResolvedMonitorSkin): MonitorSkinDefinition {
  return MONITOR_SKIN_CATALOG.find((s) => s.id === id) ?? MONITOR_SKIN_CATALOG[0];
}

export interface RadialMetricGaugeProps {
  value: number;
  label: string;
  sublabel?: string;
  variant?: 'default' | 'warning' | 'danger';
  size?: number;
  title?: string;
  className?: string;
  testId?: string;
}

export const RadialMetricGauge = memo(function RadialMetricGauge({
  value,
  label,
  sublabel,
  variant = 'default',
  size = 58,
  title,
  className,
  testId,
}: RadialMetricGaugeProps): React.ReactElement {
  const clamped = Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0));
  const strokeWidth = 5;
  const radius = (size - strokeWidth) / 2;
  const circumference = 2 * Math.PI * radius;
  const dashOffset = circumference * (1 - clamped / 100);
  const strokeColor =
    variant === 'danger'
      ? 'var(--rh-danger)'
      : variant === 'warning'
        ? 'var(--rh-warning)'
        : 'var(--rh-mon-accent)';

  return (
    <div
      className={cn('flex flex-col items-center gap-1 text-center', className)}
      title={title}
      data-testid={testId}
    >
      <div className="relative inline-flex items-center justify-center" style={{ width: size, height: size }}>
        <svg
          width={size}
          height={size}
          viewBox={`0 0 ${size} ${size}`}
          className="-rotate-90"
          aria-hidden="true"
        >
          <circle
            cx={size / 2}
            cy={size / 2}
            r={radius}
            fill="none"
            stroke="var(--rh-bg-muted)"
            strokeWidth={strokeWidth}
          />
          <circle
            cx={size / 2}
            cy={size / 2}
            r={radius}
            fill="none"
            stroke={strokeColor}
            strokeWidth={strokeWidth}
            strokeLinecap="round"
            strokeDasharray={circumference}
            strokeDashoffset={dashOffset}
            className="rh-mon-gauge-arc"
          />
        </svg>
        <span className="mono absolute text-[11px] font-semibold tabular-nums text-[var(--rh-text-primary)]">
          {`${Math.round(clamped)}%`}
        </span>
      </div>
      <div className="flex flex-col items-center leading-tight">
        <span className="text-[10.5px] font-medium text-[var(--rh-text-secondary)]">{label}</span>
        {sublabel && (
          <span className="mono max-w-[84px] truncate text-[9.5px] text-[var(--rh-text-muted)]">
            {sublabel}
          </span>
        )}
      </div>
    </div>
  );
});
