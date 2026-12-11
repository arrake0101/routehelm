// Wave 21 Canonical Contract Lock: Dual-Mode Probe Hub & Real-Time Telemetry
// Aligned 1:1 with Go internal/probe/*, internal/config/settings.go, and ProbeService RPCs.

export type ProbeHubMode = 'auto' | 'cloudflare' | 'cfsm' | 'host' | 'disabled';

export type ProbeActiveBackend = 'cloudflare' | 'cfsm' | 'host' | 'none';

export type ProbeHubProtocol = 'cfsm' | 'legacy';

export type MonitorDashboardLayout = 'cards' | 'compact' | 'table' | 'atlas';

export const MONITOR_DASHBOARD_LAYOUTS: MonitorDashboardLayout[] = [
  'cards',
  'compact',
  'table',
  'atlas',
];

export type MonitorDashboardTheme = 'sync' | 'routehelm' | 'lumina' | 'horizon' | 'atlas' | 'crt';

export type MonitorCFSMThemeId = MonitorDashboardTheme | (string & {});

export const PROBE_DASHBOARD_THEME_ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;

export const DEFAULT_LOCAL_CFSM_THEME_ID = 'sao';

export const CFSM_THEME_ID_ALIASES: Record<string, string> = {
  default: 'sao',
  routehelm: 'sao',
  official: 'official-default',
  lumina: 'luminaplus',
  atlas: 'emerald',
};

export function resolveCanonicalCFSMThemeId(raw?: string): string {
  const clean = (raw || '').trim().toLowerCase();
  if (!clean) return DEFAULT_LOCAL_CFSM_THEME_ID;
  return CFSM_THEME_ID_ALIASES[clean] ?? clean;
}

export type LocalCFSMThemeSource = 'bundled' | 'cached' | 'remote' | 'official';

export const CFSM_BUILTIN_THEME_CATALOG: CFSMThemeEntry[] = [
  {
    id: 'official-default',
    name: 'Official Default',
    author: 'huilang-me',
    repo: 'huilang-me/CF-Server-Monitor',
    repoUrl: 'https://github.com/huilang-me/CF-Server-Monitor',
    branch: 'main',
    commit: '9e21fa8c9a804bb2332dcc8ef833cab4f23a2c6c',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: '',
    previewUrl: '',
    description:
      'Official built-in CF-Server-Monitor Web UI (Vue 3 + Chart.js with full bundled flags and OS icons).',
    tags: ['Official', 'Builtin', 'Realtime'],
    official: true,
    source: 'builtin',
  },
  {
    id: 'emerald',
    name: 'Emerald',
    author: 'Tokinx',
    repo: 'Tokinx/cf-server-monitor-theme-emerald',
    repoUrl: 'https://github.com/Tokinx/cf-server-monitor-theme-emerald',
    branch: 'build',
    commit: '0939eb9d6e7638ea301f9dd18a218eedba2420c2',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/Tokinx/cf-server-monitor-theme-emerald/tree/build',
    previewUrl:
      'https://raw.githubusercontent.com/Tokinx/cf-server-monitor-theme-emerald/main/docs/preview.png',
    description: 'An emerald theme for CF Server Monitor.',
    tags: ['Emerald', 'Earth'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'pulse',
    name: 'Pulse',
    author: 'loongkong',
    repo: 'loongkong/cf-server-monitor-theme-pulse',
    repoUrl: 'https://github.com/loongkong/cf-server-monitor-theme-pulse',
    branch: 'main',
    commit: '5823c0030ceaaf8ea5740f2b13dcfadd2a9b19ce',
    license: '',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/loongkong/cf-server-monitor-theme-pulse/tree/main',
    previewUrl:
      'https://raw.githubusercontent.com/loongkong/cf-server-monitor-theme-pulse/main/docs/preview.svg',
    description:
      'A minimal CF Server Monitor theme. Realtime data on a unified 1s tick, bar/ring/table card modes, with price, expiry, traffic quota and remaining-value display.',
    tags: ['Pulse', 'Minimal', 'Mono'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'luminaplus',
    name: 'LuminaPlus',
    author: 'volcano-1025',
    repo: 'volcano-1025/CFSM-Theme-LuminaPlus',
    repoUrl: 'https://github.com/volcano-1025/CFSM-Theme-LuminaPlus',
    branch: 'dist',
    commit: '55083aac558ab7eae4c757b4941fef7db4ac0cba',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/volcano-1025/CFSM-Theme-LuminaPlus/tree/dist',
    previewUrl:
      'https://raw.githubusercontent.com/volcano-1025/CFSM-Theme-LuminaPlus/main/docs/preview.png',
    description:
      'A clean card-based theme. Four layouts (large / compact / mini / list), realtime updates, per-carrier latency and loss bars, plus price, expiry and traffic stats.',
    tags: ['LuminaPlus', 'Cards', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'horizon',
    name: 'Horizon',
    author: 'akasls',
    repo: 'akasls/Horizon-CF-Server-Monitor',
    repoUrl: 'https://github.com/akasls/Horizon-CF-Server-Monitor',
    branch: 'build',
    commit: '6cd052bc441a3c6fc5c91e48278ad813645dac9c',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/akasls/Horizon-CF-Server-Monitor/tree/build',
    previewUrl:
      'https://raw.githubusercontent.com/akasls/Horizon-CF-Server-Monitor/main/docs/preview.png',
    description: 'A flat, clean, modern, and precision dashboard theme for CF-Server-Monitor.',
    tags: ['Horizon', 'Flat', 'Clean'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'junimo',
    name: 'Junimo',
    author: 'huilang-me',
    repo: 'huilang-me/cfsm-junimo',
    repoUrl: 'https://github.com/huilang-me/cfsm-junimo',
    branch: 'build',
    commit: 'eccf70118eb3fa339e342a5624d582e5fedf6c84',
    license: 'Apache-2.0',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/huilang-me/cfsm-junimo/tree/build',
    previewUrl: 'https://raw.githubusercontent.com/huilang-me/cfsm-junimo/main/preview.png',
    description: 'A theme inspired by the game Stardew Valley.',
    tags: ['Junimo', 'Game', 'Stardew Valley'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'shadcn',
    name: 'Shadcn',
    author: 'LanHuangJG',
    repo: 'LanHuangJG/cf-server-monitor-theme-shadcn',
    repoUrl: 'https://github.com/LanHuangJG/cf-server-monitor-theme-shadcn',
    branch: 'build',
    commit: '28c6440d471e2e9dba9fe401ec8f86e303bcab5d',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/LanHuangJG/cf-server-monitor-theme-shadcn/tree/build',
    previewUrl:
      'https://raw.githubusercontent.com/LanHuangJG/cf-server-monitor-theme-shadcn/master/docs/preview.png',
    description:
      'A React 19 + shadcn/ui theme with card/table/ring views, realtime WebSocket, per-carrier latency & loss, history charts, billing and remaining value, responsive skeletons and dark mode.',
    tags: ['shadcn', 'React', 'Cards', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'glassmorphism',
    name: 'Glassmorphism',
    author: 'allury',
    repo: 'allury/CFSM-Glassmorphism',
    repoUrl: 'https://github.com/allury/CFSM-Glassmorphism',
    branch: 'theme-dist',
    commit: 'c377ebdd2bcd7db18f0ffe83c6fe6221cd5b451e',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/allury/CFSM-Glassmorphism/tree/theme-dist',
    previewUrl:
      'https://raw.githubusercontent.com/allury/CFSM-Glassmorphism/main/docs/preview.webp',
    description:
      'A glassmorphism theme with three optional globe/map renderers, card and list views in four densities, per-node detail with info cards and history charts, and 48 built-in theme options.',
    tags: ['Glassmorphism', 'Earth', 'Charts', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'win2000',
    name: 'Win2000',
    author: 'finch-xu',
    repo: 'finch-xu/CF-Server-Monitor-theme-win2000',
    repoUrl: 'https://github.com/finch-xu/CF-Server-Monitor-theme-win2000',
    branch: 'build',
    commit: '9c3f11bbec8426d94b7e28a4f1f5419599eeb255',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/finch-xu/CF-Server-Monitor-theme-win2000/tree/build',
    previewUrl:
      'https://raw.githubusercontent.com/finch-xu/CF-Server-Monitor-theme-win2000/main/docs/preview.png',
    description:
      'A Windows 2000 classic style theme with beveled gray windows, card/ring/table/map views, Task Manager style charts, light and dark palettes, per-carrier latency and pricing.',
    tags: ['Win2000', 'Retro', 'Classic'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'sao',
    name: 'SAO',
    author: 'WAOR',
    repo: 'WAOR/CFSM-SAO',
    repoUrl: 'https://github.com/WAOR/CFSM-SAO',
    branch: 'dist',
    commit: 'da070420b2beb165f6459bcaecd47eca2f4cc5ae',
    license: 'MIT',
    bundled: true,
    cached: false,
    themeUrl: 'https://github.com/WAOR/CFSM-SAO/tree/dist',
    previewUrl: 'https://raw.githubusercontent.com/WAOR/CFSM-SAO/main/preview.png',
    description:
      'CFSM version of the SAO series probe theme with rich metric cards, throughput waveform charts, custom tag colors and real-time bandwidth rating badges.',
    tags: ['SAO', 'Minimal', 'Modern', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'anotherluminaplus',
    name: 'AnotherLuminaPlus',
    author: 'Vegas7',
    repo: 'Vegas7/CFSM-Theme-AnotherLuminaPlus',
    repoUrl: 'https://github.com/Vegas7/CFSM-Theme-AnotherLuminaPlus',
    branch: 'dist',
    commit: 'a30b96f2579c871aceb44af660cf43e80ffad5b5',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/Vegas7/CFSM-Theme-AnotherLuminaPlus/tree/dist',
    previewUrl:
      'https://raw.githubusercontent.com/Vegas7/CFSM-Theme-AnotherLuminaPlus/main/docs/preview.png',
    description:
      'A card-based theme forked from LuminaPlus with billing-cycle traffic and a combined latency/packet-loss chart on the detail page.',
    tags: ['AnotherLuminaPlus', 'Cards', 'Realtime', 'Charts'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'hahaha',
    name: 'hahaha',
    author: 'ayingQAQ',
    repo: 'ayingQAQ/cf-monitor-theme-hahaha',
    repoUrl: 'https://github.com/ayingQAQ/cf-monitor-theme-hahaha',
    branch: 'dist',
    commit: '1c90a37edc3dde909a8d5054f5c94f47455e1b8e',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/ayingQAQ/cf-monitor-theme-hahaha/tree/dist',
    previewUrl: 'https://raw.githubusercontent.com/ayingQAQ/cf-monitor-theme-hahaha/main/preview.png',
    description:
      'A paper scrapbook theme with handwritten typography, hand-drawn charts and a rotating globe.',
    tags: ['Handwritten', 'Paper', 'Earth', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'crt',
    name: 'CRT',
    author: 'huilang-me',
    repo: 'huilang-me/CFSM-CRT',
    repoUrl: 'https://github.com/huilang-me/CFSM-CRT',
    branch: 'dist',
    commit: 'cab34ee94adbae5b4c6901890895f2c3c2ef992c',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/huilang-me/CFSM-CRT/tree/dist',
    previewUrl: 'https://raw.githubusercontent.com/huilang-me/CFSM-CRT/main/preview.png',
    description:
      'A terminal theme that turns your fleet into a tmux status bar, htop panes, a top table and CLI prompts with six colour schemes.',
    tags: ['Terminal', 'Monospace', 'Retro', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'ascii-pond',
    name: '锦鲤池塘 · Pond',
    author: 'ayingQAQ',
    repo: 'ayingQAQ/cf-monitor-ascii-pond',
    repoUrl: 'https://github.com/ayingQAQ/cf-monitor-ascii-pond',
    branch: 'dist',
    commit: '8504b066f18d9a61bdbef3966d3d1dfab7121fd6',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/ayingQAQ/cf-monitor-ascii-pond/tree/dist',
    previewUrl:
      'https://raw.githubusercontent.com/ayingQAQ/cf-monitor-ascii-pond/main/previews/overview-light.png',
    description:
      'An ASCII koi monitoring theme with ambient and garden layouts, light and dark appearance, realtime metrics and combined latency charts.',
    tags: ['ASCII', 'Koi', 'Paper', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'luminalite',
    name: 'LuminaLite',
    author: 'G1oow',
    repo: 'G1oow/CFSM-Theme-LuminaLite',
    repoUrl: 'https://github.com/G1oow/CFSM-Theme-LuminaLite',
    branch: 'dist',
    commit: '3595a050aa32b50f0c99894dc65078bcc7ac658f',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/G1oow/CFSM-Theme-LuminaLite/tree/dist',
    previewUrl:
      'https://raw.githubusercontent.com/G1oow/CFSM-Theme-LuminaLite/main/docs/preview.png',
    description:
      'A card-based theme combining the LuminaPlus data layer with the SAO look, rack heatmap and up to 8 latency/loss probes.',
    tags: ['LuminaLite', 'Cards', 'Charts', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'stardew-monitor',
    name: '星谷哨站',
    author: 'howbit',
    repo: 'howbit/stardew-monitor',
    repoUrl: 'https://github.com/howbit/stardew-monitor',
    branch: 'dist',
    commit: '5a3207b4d1063ce414cc06bc19d3ec6d62e8d015',
    license: '',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/howbit/stardew-monitor/tree/dist',
    previewUrl:
      'https://raw.githubusercontent.com/howbit/stardew-monitor/main/docs/screenshots/autumn-day.png',
    description:
      'A pixel-art farm monitoring theme inspired by Stardew Valley with dynamic seasons, day/night cycles, weather and ambient music.',
    tags: ['Stardew Valley', 'Pixel Art', 'Farm', 'Monitoring', 'Realtime', 'Dark Mode'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'emerald-light',
    name: 'Emerald Light',
    author: 'tanpengsccd',
    repo: 'tanpengsccd/cf-server-monitor-theme-emerald-light',
    repoUrl: 'https://github.com/tanpengsccd/cf-server-monitor-theme-emerald-light',
    branch: 'dist',
    commit: 'a01319fb23ebcfc9f88c46e981cf0213c22db25b',
    license: '',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/tanpengsccd/cf-server-monitor-theme-emerald-light/tree/dist',
    previewUrl:
      'https://raw.githubusercontent.com/tanpengsccd/cf-server-monitor-theme-emerald-light/main/docs/screenshots/preview-light-showcase.png',
    description:
      'A lightweight, high-density theme styled after Emerald without heavy WebGL overhead, featuring freeze-pane compact/detail tables.',
    tags: ['Emerald', 'Light', 'Table', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'cfsmonond',
    name: 'CFSMonond',
    author: 'sbich665',
    repo: 'sbich665/CFSMonond',
    repoUrl: 'https://github.com/sbich665/CFSMonond',
    branch: 'dist',
    commit: '6f6aa8bc46068eec37e9d3d47ef1595a46c84440',
    license: '',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/sbich665/CFSMonond/tree/dist',
    previewUrl: 'https://raw.githubusercontent.com/sbich665/CFSMonond/main/docs/preview.png',
    description:
      'An OS X Mountain Lion / iOS 6 silver-blue Aqua skeuomorphic theme with beveled windows, glossy controls and recessed metric panels.',
    tags: ['Aqua', 'macOS', 'Skeuomorphic', 'Realtime'],
    official: false,
    source: 'builtin',
  },
  {
    id: 'glyphscape',
    name: '字景 · Glyphscape',
    author: 'Sa3ura',
    repo: 'Sa3ura/cfsm-theme-glyphscape',
    repoUrl: 'https://github.com/Sa3ura/cfsm-theme-glyphscape',
    branch: 'dist',
    commit: '49fd47e1cf0438eaf3937171fafd604bc4ee0045',
    license: 'MIT',
    bundled: false,
    cached: false,
    themeUrl: 'https://github.com/Sa3ura/cfsm-theme-glyphscape/tree/dist',
    previewUrl:
      'https://raw.githubusercontent.com/Sa3ura/cfsm-theme-glyphscape/main/docs/screenshots/home-pond-light.png',
    description:
      'An ASCII-scene status theme with a switchable koi pond or ghost realm header and a dot-matrix globe.',
    tags: ['ASCII', 'Koi', 'Globe', 'Realtime'],
    official: false,
    source: 'builtin',
  },
];

export const MONITOR_DASHBOARD_THEMES: MonitorDashboardTheme[] = [
  'sync',
  'routehelm',
  'lumina',
  'horizon',
  'atlas',
  'crt',
];

export type ProbeConnectionState =
  | 'connected'
  | 'connecting'
  | 'fallback_http'
  | 'disconnected'
  | 'disabled';

export const PROBE_HUB_MODES: ProbeHubMode[] = ['auto', 'cloudflare', 'cfsm', 'host', 'disabled'];

export const DEFAULT_PROBE_WORKER_NAME = 'routehelm-probe-hub';
export const DEFAULT_CFSM_WORKER_NAME = 'cf-server-monitor';
export const DEFAULT_PROBE_FALLBACK_PORT = 19080;
export const DEFAULT_MONTHLY_QUOTA_WARN_PCT = 95;

export interface ProbeHubSettings {
  mode: ProbeHubMode;
  endpoint?: string;
  apiSecretRef?: string;
  appPasswordRef?: string;
  d1DatabaseId?: string;
  defaultThemeUrl?: string;
  localThemeUrl?: string;
  dashboardLayout?: MonitorDashboardLayout;
  dashboardTheme?: MonitorCFSMThemeId;
  cfAccountId?: string;
  cfTokenSecretRef?: string;
  cfWorkerName?: string;
  cfWorkerUrl?: string;
  cfCustomDomain?: string;
  fallbackHostId?: string;
  fallbackPublicBaseUrl?: string;
  fallbackPort?: number;
  writeSecretRef?: string;
  readSecretRef?: string;
  autoLinkSubscriptions?: boolean;
  monthlyQuotaWarnPct?: number;
}

export function defaultProbeHubSettings(): ProbeHubSettings {
  return {
    mode: 'auto',
    endpoint: '',
    apiSecretRef: '',
    appPasswordRef: '',
    d1DatabaseId: '',
    defaultThemeUrl: '',
    localThemeUrl: '',
    dashboardLayout: 'cards',
    dashboardTheme: DEFAULT_LOCAL_CFSM_THEME_ID,
    cfAccountId: '',
    cfTokenSecretRef: '',
    cfWorkerName: DEFAULT_PROBE_WORKER_NAME,
    cfWorkerUrl: '',
    cfCustomDomain: '',
    fallbackHostId: '',
    fallbackPublicBaseUrl: '',
    fallbackPort: DEFAULT_PROBE_FALLBACK_PORT,
    writeSecretRef: '',
    readSecretRef: '',
    autoLinkSubscriptions: true,
    monthlyQuotaWarnPct: DEFAULT_MONTHLY_QUOTA_WARN_PCT,
  };
}

export interface CarrierRttMs {
  CT: number;
  CU: number;
  CM: number;
}

export interface TelemetrySparklinePoint {
  ts: string;
  CT: number;
  CU: number;
  CM: number;
  cpuPct?: number;
  rxBps?: number;
  txBps?: number;
}

export interface HostTelemetryFrame {
  hostId: string;
  reportedAt: string;
  online: boolean;
  uptimeSec: number;
  cpuPct: number;
  memUsedMb: number;
  memTotalMb: number;
  swapUsedMb: number;
  diskUsedPct: number;
  netRxBps: number;
  netTxBps: number;
  monthRxBytes: number;
  monthTxBytes: number;
  carrierRttMs: CarrierRttMs;
  lossPct: number;
  agentVersion: string;
  sparkline: TelemetrySparklinePoint[];
}

export interface ProbeHubStatus {
  configuredMode: ProbeHubMode;
  activeBackend: ProbeActiveBackend;
  activeEndpoint: string;
  connectionState: ProbeConnectionState;
  lastPushAt: string;
  onlineHosts: number;
  totalHosts: number;
  lastError: string;
  wsReconnectCount: number;
  panelUrl?: string;
  hasApiSecret?: boolean;
  hasDeployToken?: boolean;
  protocol?: ProbeHubProtocol;
}

export interface CloudflareTokenPermission {
  key: string;
  type: string;
  labelZh: string;
  labelEn: string;
  reasonZh: string;
  reasonEn: string;
}

export interface CloudflareTokenTemplate {
  url: string;
  name: string;
  includeCustomDomain: boolean;
  permissions: CloudflareTokenPermission[];
}

export interface CloudflareAccountInfo {
  id: string;
  name: string;
  workersSubdomain?: string;
}

export interface CloudflareZoneInfo {
  id: string;
  name: string;
  status: string;
}

export interface VerifyCloudflareTokenResult {
  valid: boolean;
  status: string;
  accounts: CloudflareAccountInfo[];
  zones: CloudflareZoneInfo[];
  hasCustomDomainPerm: boolean;
  error?: string;
}

export interface DeployCFServerMonitorRequest {
  apiToken?: string;
  tokenSecretRef?: string;
  accountId?: string;
  workerName?: string;
  customDomain?: string;
  apiSecret?: string;
  keepDeployToken?: boolean;
  themeUrl?: string;
}

export interface DeployCFServerMonitorResult {
  ok: boolean;
  panelUrl: string;
  workersDevUrl?: string;
  workerName: string;
  accountId: string;
  d1DatabaseId: string;
  apiSecretRef: string;
  deployTokenRef?: string;
  customDomainBound: boolean;
  customDomainWarning?: string;
  autoDiscoveryEnabled: boolean;
  healthOk: boolean;
  appliedThemeUrl?: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface ConnectCFServerMonitorRequest {
  panelUrl: string;
  apiSecret?: string;
  appPassword?: string;
}

export interface ConnectCFServerMonitorResult {
  ok: boolean;
  panelUrl: string;
  apiSecretRef?: string;
  latencyMs: number;
  serverCount: number;
  onlineCount: number;
  authMode: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface ClearDeployCFTokenResult {
  ok: boolean;
  clearedCount: number;
  message: string;
}

export interface CFPanelServerDTO {
  serverId: string;
  name: string;
  ip?: string;
  os?: string;
  arch?: string;
  agentVersion?: string;
  online: boolean;
  cpuPct: number;
  memPct: number;
  memUsedMb: number;
  memTotalMb: number;
  diskUsedPct: number;
  netInSpeed: number;
  netOutSpeed: number;
  lastUpdated: string;
  boundHostId?: string;
  boundHostName?: string;
  uptimeSec?: number;
  monthRxBytes?: number;
  monthTxBytes?: number;
  lossPct?: number;
  carrierRttMs?: CarrierRttMs;
  region?: string;
  provider?: string;
  tags?: string[];
  nodeCount?: number;
  cpuCores?: number;
  diskTotalGb?: number;
  diskUsedGb?: number;
}

export type CFSMThemeSource = 'panel' | 'github' | 'builtin';

export interface CFSMThemeEntry {
  id: string;
  name: string;
  author?: string;
  repo?: string;
  repoUrl?: string;
  branch?: string;
  commit?: string;
  license?: string;
  bundled?: boolean;
  cached?: boolean;
  previewUrl?: string;
  themeUrl: string;
  description?: string;
  tags?: string[];
  official?: boolean;
  source: CFSMThemeSource | string;
}

export interface LocalPanelInfoDTO {
  baseUrl: string;
  token: string;
  iframeUrl: string;
  activeThemeId: string;
  activeThemeUrl: string;
  configuredTheme: string;
  siteTitle: string;
  themeSource: LocalCFSMThemeSource | string;
  bundledThemes: string[];
  cachedThemes: string[];
  revision: number;
}

export interface SetLocalCFSMThemeRequest {
  themeId?: string;
  themeUrl?: string;
  siteTitle?: string;
  themeOptions?: Record<string, unknown>;
  persist?: boolean;
}

export interface SetLocalCFSMThemeResult {
  applied: boolean;
  info: LocalPanelInfoDTO;
  downloadedFiles?: number;
  message?: string;
}

export interface CFSMThemeState {
  panelUrl: string;
  activeThemeUrl: string;
  activeThemeName: string;
  siteTitle?: string;
  themeOptions?: Record<string, unknown>;
  themes: CFSMThemeEntry[];
  catalogSource: string;
  defaultThemeUrl?: string;
  canManage: boolean;
  warning?: string;
}

export interface ApplyCFSMThemeRequest {
  themeUrl: string;
  siteTitle?: string;
  themeOptions?: Record<string, unknown>;
  saveAsDefault?: boolean;
}

export interface ApplyCFSMThemeResult {
  ok: boolean;
  activeThemeUrl: string;
  activeThemeName: string;
  defaultSaved: boolean;
  message: string;
}

export interface PreviewCFSMThemeResult {
  ok: boolean;
  previewUrl: string;
  themeUrl: string;
  message: string;
}

export interface AdoptPanelServerRequest {
  serverId: string;
  hostId?: string;
  name?: string;
  ip?: string;
  os?: string;
}

export interface AdoptPanelServerResult {
  ok: boolean;
  action: 'adopted' | 'linked';
  hostId: string;
  hostName: string;
  serverId: string;
  message: string;
}

export interface ProbeTelemetryEvent {
  status: ProbeHubStatus;
  frames: HostTelemetryFrame[];
  deltaHostId?: string;
  eventType:
    | 'snapshot_init'
    | 'telemetry_delta'
    | 'history_backfill'
    | 'host_offline'
    | 'status_change'
    | string;
  seq?: number;
  panelServers?: CFPanelServerDTO[];
  panelServersUpdatedAt?: string;
  prunedHostIds?: string[];
}

export interface MonitorSnapshotDTO {
  status: ProbeHubStatus;
  frames: HostTelemetryFrame[];
  panelServers: CFPanelServerDTO[];
  panelServersUpdatedAt?: string;
  panelServersStale: boolean;
  syncing: boolean;
  activeThemeName?: string;
  activeThemeUrl?: string;
  siteTitle?: string;
  seq: number;
}

export interface DeployCloudflareHubRequest {
  accountId: string;
  /** Transient plaintext API token; encrypted into Vault as vault://probe/... and never logged or stored in SQLite/settings. */
  apiToken?: string;
  tokenSecretRef?: string;
  workerName?: string;
  customDomain?: string;
}

export interface DeployCloudflareHubResult {
  ok: boolean;
  workerUrl: string;
  healthOk: boolean;
  writeSecretRef?: string;
  readSecretRef?: string;
  tokenSecretRef?: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface DeployHostHubRequest {
  hostId: string;
  publicBaseUrl?: string;
  port?: number;
  confirmCaddyInit: boolean;
}

export interface DeployHostHubResult {
  ok: boolean;
  endpoint: string;
  healthOk: boolean;
  caddyConfigured: boolean;
  writeSecretRef?: string;
  readSecretRef?: string;
  message: string;
  status?: ProbeHubStatus;
}

export interface TestHubConnectionResult {
  ok: boolean;
  activeBackend: ProbeActiveBackend;
  endpoint: string;
  latencyMs: number;
  onlineHosts: number;
  message: string;
  error?: string;
}

export interface RotateHubTokensResult {
  ok: boolean;
  writeSecretRef: string;
  readSecretRef: string;
  redeployedHosts?: number;
  warnings?: string[];
  message: string;
  status?: ProbeHubStatus;
}

export interface DeployProbeToHostsRequest {
  hostIds: string[];
}

export interface HostProbeDeployItem {
  hostId: string;
  hostName?: string;
  ok: boolean;
  message?: string;
  error?: string;
}

export interface DeployProbeToHostsResult {
  total: number;
  succeeded: number;
  failed: number;
  results: HostProbeDeployItem[];
  message: string;
}

/** Normalize Go-serialized HostTelemetryFrame so nil slices/structs never throw in UI code. */
export function normalizeHostTelemetryFrame(raw: HostTelemetryFrame): HostTelemetryFrame {
  return {
    ...raw,
    online: Boolean(raw.online),
    uptimeSec: typeof raw.uptimeSec === 'number' ? raw.uptimeSec : 0,
    cpuPct: typeof raw.cpuPct === 'number' ? raw.cpuPct : 0,
    memUsedMb: typeof raw.memUsedMb === 'number' ? raw.memUsedMb : 0,
    memTotalMb: typeof raw.memTotalMb === 'number' ? raw.memTotalMb : 0,
    swapUsedMb: typeof raw.swapUsedMb === 'number' ? raw.swapUsedMb : 0,
    diskUsedPct: typeof raw.diskUsedPct === 'number' ? raw.diskUsedPct : 0,
    netRxBps: typeof raw.netRxBps === 'number' ? raw.netRxBps : 0,
    netTxBps: typeof raw.netTxBps === 'number' ? raw.netTxBps : 0,
    monthRxBytes: typeof raw.monthRxBytes === 'number' ? raw.monthRxBytes : 0,
    monthTxBytes: typeof raw.monthTxBytes === 'number' ? raw.monthTxBytes : 0,
    lossPct: typeof raw.lossPct === 'number' ? raw.lossPct : 0,
    agentVersion: raw.agentVersion || '',
    carrierRttMs: {
      CT: typeof raw.carrierRttMs?.CT === 'number' ? raw.carrierRttMs.CT : 0,
      CU: typeof raw.carrierRttMs?.CU === 'number' ? raw.carrierRttMs.CU : 0,
      CM: typeof raw.carrierRttMs?.CM === 'number' ? raw.carrierRttMs.CM : 0,
    },
    sparkline: Array.isArray(raw.sparkline) ? raw.sparkline : [],
  };
}

export function normalizeProbeHubStatus(raw: ProbeHubStatus): ProbeHubStatus {
  const panelUrl = typeof raw.panelUrl === 'string' ? raw.panelUrl.trim() : '';
  return {
    configuredMode: raw.configuredMode || 'auto',
    activeBackend: raw.activeBackend || 'none',
    activeEndpoint: raw.activeEndpoint || '',
    connectionState: raw.connectionState || 'disconnected',
    lastPushAt: raw.lastPushAt || '',
    onlineHosts: typeof raw.onlineHosts === 'number' ? raw.onlineHosts : 0,
    totalHosts: typeof raw.totalHosts === 'number' ? raw.totalHosts : 0,
    lastError: raw.lastError || '',
    wsReconnectCount: typeof raw.wsReconnectCount === 'number' ? raw.wsReconnectCount : 0,
    ...(panelUrl ? { panelUrl } : {}),
    hasApiSecret: Boolean(raw.hasApiSecret),
    hasDeployToken: Boolean(raw.hasDeployToken),
    ...(raw.protocol === 'cfsm' || raw.protocol === 'legacy' ? { protocol: raw.protocol } : {}),
  };
}

export function normalizeCloudflareTokenTemplate(
  raw: CloudflareTokenTemplate,
): CloudflareTokenTemplate {
  return {
    url: raw.url || '',
    name: raw.name || '',
    includeCustomDomain: Boolean(raw.includeCustomDomain),
    permissions: Array.isArray(raw.permissions) ? raw.permissions : [],
  };
}

export function normalizeVerifyCloudflareTokenResult(
  raw: VerifyCloudflareTokenResult,
): VerifyCloudflareTokenResult {
  return {
    valid: Boolean(raw.valid),
    status: raw.status || '',
    accounts: Array.isArray(raw.accounts) ? raw.accounts : [],
    zones: Array.isArray(raw.zones) ? raw.zones : [],
    hasCustomDomainPerm: Boolean(raw.hasCustomDomainPerm),
    ...(raw.error ? { error: raw.error } : {}),
  };
}

export function normalizeCFPanelServerDTO(raw: CFPanelServerDTO): CFPanelServerDTO {
  return {
    serverId: raw.serverId || '',
    name: raw.name || '',
    ...(raw.ip ? { ip: raw.ip } : {}),
    ...(raw.os ? { os: raw.os } : {}),
    ...(raw.arch ? { arch: raw.arch } : {}),
    ...(raw.agentVersion ? { agentVersion: raw.agentVersion } : {}),
    online: Boolean(raw.online),
    cpuPct: typeof raw.cpuPct === 'number' ? raw.cpuPct : 0,
    memPct: typeof raw.memPct === 'number' ? raw.memPct : 0,
    memUsedMb: typeof raw.memUsedMb === 'number' ? raw.memUsedMb : 0,
    memTotalMb: typeof raw.memTotalMb === 'number' ? raw.memTotalMb : 0,
    diskUsedPct: typeof raw.diskUsedPct === 'number' ? raw.diskUsedPct : 0,
    netInSpeed: typeof raw.netInSpeed === 'number' ? raw.netInSpeed : 0,
    netOutSpeed: typeof raw.netOutSpeed === 'number' ? raw.netOutSpeed : 0,
    lastUpdated: raw.lastUpdated || '',
    ...(raw.boundHostId ? { boundHostId: raw.boundHostId } : {}),
    ...(raw.boundHostName ? { boundHostName: raw.boundHostName } : {}),
    ...(typeof raw.uptimeSec === 'number' ? { uptimeSec: raw.uptimeSec } : {}),
    ...(typeof raw.monthRxBytes === 'number' ? { monthRxBytes: raw.monthRxBytes } : {}),
    ...(typeof raw.monthTxBytes === 'number' ? { monthTxBytes: raw.monthTxBytes } : {}),
    ...(typeof raw.lossPct === 'number' ? { lossPct: raw.lossPct } : {}),
    ...(raw.carrierRttMs
      ? {
          carrierRttMs: {
            CT: typeof raw.carrierRttMs.CT === 'number' ? raw.carrierRttMs.CT : 0,
            CU: typeof raw.carrierRttMs.CU === 'number' ? raw.carrierRttMs.CU : 0,
            CM: typeof raw.carrierRttMs.CM === 'number' ? raw.carrierRttMs.CM : 0,
          },
        }
      : {}),
    ...(raw.region ? { region: raw.region } : {}),
    ...(raw.provider ? { provider: raw.provider } : {}),
    ...(Array.isArray(raw.tags) ? { tags: raw.tags.filter((t): t is string => typeof t === 'string') } : {}),
    ...(typeof raw.nodeCount === 'number' ? { nodeCount: raw.nodeCount } : {}),
    ...(typeof raw.cpuCores === 'number' ? { cpuCores: raw.cpuCores } : {}),
    ...(typeof raw.diskTotalGb === 'number' ? { diskTotalGb: raw.diskTotalGb } : {}),
    ...(typeof raw.diskUsedGb === 'number' ? { diskUsedGb: raw.diskUsedGb } : {}),
  };
}

export function normalizeCFSMThemeEntry(raw: CFSMThemeEntry): CFSMThemeEntry {
  return {
    id: raw.id || '',
    name: raw.name || raw.id || '',
    ...(raw.author ? { author: raw.author } : {}),
    ...(raw.repo ? { repo: raw.repo } : {}),
    ...(raw.repoUrl ? { repoUrl: raw.repoUrl } : {}),
    ...(raw.branch ? { branch: raw.branch } : {}),
    ...(raw.commit ? { commit: raw.commit } : {}),
    ...(typeof raw.license === 'string' ? { license: raw.license } : {}),
    ...(typeof raw.bundled === 'boolean' ? { bundled: raw.bundled } : {}),
    ...(typeof raw.cached === 'boolean' ? { cached: raw.cached } : {}),
    ...(raw.previewUrl ? { previewUrl: raw.previewUrl } : {}),
    themeUrl: raw.themeUrl || '',
    ...(raw.description ? { description: raw.description } : {}),
    ...(Array.isArray(raw.tags) ? { tags: raw.tags.filter((t): t is string => typeof t === 'string') } : {}),
    ...(typeof raw.official === 'boolean' ? { official: raw.official } : {}),
    source: raw.source || 'builtin',
  };
}

export function normalizeLocalPanelInfo(raw: LocalPanelInfoDTO): LocalPanelInfoDTO {
  const themeSourceRaw = typeof raw?.themeSource === 'string' ? raw.themeSource.trim() : '';
  return {
    baseUrl: typeof raw?.baseUrl === 'string' ? raw.baseUrl : '',
    token: typeof raw?.token === 'string' ? raw.token : '',
    iframeUrl: typeof raw?.iframeUrl === 'string' ? raw.iframeUrl : '',
    activeThemeId: typeof raw?.activeThemeId === 'string' && raw.activeThemeId.trim()
      ? raw.activeThemeId.trim()
      : DEFAULT_LOCAL_CFSM_THEME_ID,
    activeThemeUrl: typeof raw?.activeThemeUrl === 'string' ? raw.activeThemeUrl : '',
    configuredTheme: typeof raw?.configuredTheme === 'string' ? raw.configuredTheme : DEFAULT_LOCAL_CFSM_THEME_ID,
    siteTitle: typeof raw?.siteTitle === 'string' ? raw.siteTitle : '',
    themeSource: themeSourceRaw || 'bundled',
    bundledThemes: Array.isArray(raw?.bundledThemes)
      ? raw.bundledThemes.filter((id): id is string => typeof id === 'string' && id.trim().length > 0)
      : [],
    cachedThemes: Array.isArray(raw?.cachedThemes)
      ? raw.cachedThemes.filter((id): id is string => typeof id === 'string' && id.trim().length > 0)
      : [],
    revision: typeof raw?.revision === 'number' && Number.isFinite(raw.revision) ? raw.revision : 1,
  };
}

export function normalizeSetLocalCFSMThemeResult(
  raw: SetLocalCFSMThemeResult,
): SetLocalCFSMThemeResult {
  return {
    applied: Boolean(raw?.applied),
    info: normalizeLocalPanelInfo(raw?.info ?? ({} as LocalPanelInfoDTO)),
    ...(typeof raw?.downloadedFiles === 'number' && Number.isFinite(raw.downloadedFiles)
      ? { downloadedFiles: raw.downloadedFiles }
      : {}),
    ...(typeof raw?.message === 'string' && raw.message ? { message: raw.message } : {}),
  };
}

export function normalizeCFSMThemeState(raw: CFSMThemeState): CFSMThemeState {
  return {
    panelUrl: raw.panelUrl || '',
    activeThemeUrl: raw.activeThemeUrl || '',
    activeThemeName: raw.activeThemeName || '',
    ...(raw.siteTitle ? { siteTitle: raw.siteTitle } : {}),
    ...(raw.themeOptions && typeof raw.themeOptions === 'object' && !Array.isArray(raw.themeOptions)
      ? { themeOptions: raw.themeOptions }
      : {}),
    themes: Array.isArray(raw.themes) ? raw.themes.map(normalizeCFSMThemeEntry) : [],
    catalogSource: raw.catalogSource || 'builtin',
    ...(raw.defaultThemeUrl ? { defaultThemeUrl: raw.defaultThemeUrl } : {}),
    canManage: Boolean(raw.canManage),
    ...(raw.warning ? { warning: raw.warning } : {}),
  };
}

export function normalizeProbeTelemetryEvent(raw: ProbeTelemetryEvent): ProbeTelemetryEvent {
  const seq = typeof raw.seq === 'number' && Number.isFinite(raw.seq) ? raw.seq : undefined;
  const panelServers = Array.isArray(raw.panelServers)
    ? raw.panelServers.map(normalizeCFPanelServerDTO)
    : undefined;
  const prunedHostIds = Array.isArray(raw.prunedHostIds)
    ? raw.prunedHostIds.filter((id): id is string => typeof id === 'string' && id.trim().length > 0)
    : undefined;
  return {
    status: normalizeProbeHubStatus(raw.status),
    frames: Array.isArray(raw.frames) ? raw.frames.map(normalizeHostTelemetryFrame) : [],
    ...(raw.deltaHostId ? { deltaHostId: raw.deltaHostId } : {}),
    eventType: raw.eventType || 'telemetry_delta',
    ...(seq !== undefined ? { seq } : {}),
    ...(panelServers !== undefined ? { panelServers } : {}),
    ...(typeof raw.panelServersUpdatedAt === 'string' && raw.panelServersUpdatedAt
      ? { panelServersUpdatedAt: raw.panelServersUpdatedAt }
      : {}),
    ...(prunedHostIds && prunedHostIds.length > 0 ? { prunedHostIds } : {}),
  };
}

export function normalizeMonitorSnapshot(raw: MonitorSnapshotDTO): MonitorSnapshotDTO {
  return {
    status: normalizeProbeHubStatus(raw.status),
    frames: Array.isArray(raw.frames) ? raw.frames.map(normalizeHostTelemetryFrame) : [],
    panelServers: Array.isArray(raw.panelServers)
      ? raw.panelServers.map(normalizeCFPanelServerDTO)
      : [],
    ...(typeof raw.panelServersUpdatedAt === 'string' && raw.panelServersUpdatedAt
      ? { panelServersUpdatedAt: raw.panelServersUpdatedAt }
      : {}),
    panelServersStale: Boolean(raw.panelServersStale),
    syncing: Boolean(raw.syncing),
    ...(typeof raw.activeThemeName === 'string'
      ? { activeThemeName: raw.activeThemeName }
      : {}),
    ...(typeof raw.activeThemeUrl === 'string'
      ? { activeThemeUrl: raw.activeThemeUrl }
      : {}),
    ...(typeof raw.siteTitle === 'string'
      ? { siteTitle: raw.siteTitle }
      : {}),
    seq: typeof raw.seq === 'number' && Number.isFinite(raw.seq) ? raw.seq : 0,
  };
}

/** Format bytes-per-second into strict ASCII units (B/s, KB/s, MB/s, GB/s). */
export function formatBps(bps: number): string {
  if (!Number.isFinite(bps) || bps <= 0) return '0 B/s';
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
  let val = bps;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

/** Format uptime seconds into strict ASCII compact string (e.g. 14d 6h, 42m). */
export function formatUptimeShort(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return '0m';
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const mins = Math.floor((sec % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${Math.max(1, mins)}m`;
}
