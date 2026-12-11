#!/usr/bin/env node
import { execFileSync, spawnSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');
const outDir = path.join(repoRoot, 'internal', 'probe', 'cfsmassets');

const THEME_STORE_RAW_URL =
  'https://raw.githubusercontent.com/huilang-me/CFSM-Theme-Store/refs/heads/main/themes.json';

const UPSTREAM_PANEL = {
  id: 'official-default',
  name: 'Official Default',
  author: 'huilang-me',
  repo: 'huilang-me/CF-Server-Monitor',
  branch: 'main',
  commit: '9e21fa8c9a804bb2332dcc8ef833cab4f23a2c6c',
  license: 'MIT',
  licenseUrl:
    'https://raw.githubusercontent.com/huilang-me/CF-Server-Monitor/9e21fa8c9a804bb2332dcc8ef833cab4f23a2c6c/LICENSE',
  bundled: false,
  description: {
    'zh-CN': '官方内置 CF-Server-Monitor Web 面板（Vue 3 + Chart.js，含完整内置配色与图标资源）。',
    en: 'Official built-in CF-Server-Monitor Web UI (Vue 3 + Chart.js with full bundled flags and OS icons).',
  },
  tags: ['Official', 'Builtin', 'Realtime'],
  themeUrl: '',
  previewUrl: '',
};

const PINNED_THEMES = [
  {
    id: 'emerald',
    name: 'Emerald',
    author: 'Tokinx',
    repo: 'Tokinx/cf-server-monitor-theme-emerald',
    branch: 'build',
    commit: '0939eb9d6e7638ea301f9dd18a218eedba2420c2',
    license: 'MIT',
    licenseUrl:
      'https://raw.githubusercontent.com/Tokinx/cf-server-monitor-theme-emerald/main/LICENSE',
    bundled: false,
    tags: ['Emerald', 'Earth'],
    description: {
      'zh-CN': '翡翠配色的 CF Server Monitor 主题。',
      en: 'An emerald theme for CF Server Monitor.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/Tokinx/cf-server-monitor-theme-emerald/main/docs/preview.png',
  },
  {
    id: 'pulse',
    name: 'Pulse',
    author: 'loongkong',
    repo: 'loongkong/cf-server-monitor-theme-pulse',
    branch: 'main',
    commit: '5823c0030ceaaf8ea5740f2b13dcfadd2a9b19ce',
    license: '',
    licenseUrl: '',
    bundled: false,
    tags: ['Pulse', 'Minimal', 'Mono'],
    description: {
      'zh-CN':
        '极简风格的 CF Server Monitor 主题。秒级全局节拍驱动实时数据，卡片/圆环/表格三种模式，支持价格、到期、流量包与剩余价值展示。',
      en: 'A minimal CF Server Monitor theme. Realtime data on a unified 1s tick, bar/ring/table card modes, with price, expiry, traffic quota and remaining-value display.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/loongkong/cf-server-monitor-theme-pulse/main/docs/preview.svg',
  },
  {
    id: 'luminaplus',
    name: 'LuminaPlus',
    author: 'volcano-1025',
    repo: 'volcano-1025/CFSM-Theme-LuminaPlus',
    branch: 'dist',
    commit: '55083aac558ab7eae4c757b4941fef7db4ac0cba',
    license: 'MIT',
    licenseUrl:
      'https://raw.githubusercontent.com/volcano-1025/CFSM-Theme-LuminaPlus/main/LICENSE',
    bundled: false,
    tags: ['LuminaPlus', 'Cards', 'Realtime'],
    description: {
      'zh-CN':
        '清爽的卡片式主题。大 / 小 / 迷你 / 列表四种视图，实时更新，含三网延迟丢包、价格到期与流量统计。',
      en: 'A clean card-based theme. Four layouts (large / compact / mini / list), realtime updates, per-carrier latency and loss bars, plus price, expiry and traffic stats.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/volcano-1025/CFSM-Theme-LuminaPlus/main/docs/preview.png',
  },
  {
    id: 'horizon',
    name: 'Horizon',
    author: 'akasls',
    repo: 'akasls/Horizon-CF-Server-Monitor',
    branch: 'build',
    commit: '6cd052bc441a3c6fc5c91e48278ad813645dac9c',
    license: 'MIT',
    licenseUrl:
      'https://raw.githubusercontent.com/akasls/Horizon-CF-Server-Monitor/main/LICENSE',
    bundled: false,
    tags: ['Horizon', 'Flat', 'Clean'],
    description: {
      'zh-CN': '为 CF-Server-Monitor 设计的扁平、简洁、现代且精确的仪表盘主题。',
      en: 'A flat, clean, modern, and precision dashboard theme for CF-Server-Monitor',
    },
    previewUrl:
      'https://raw.githubusercontent.com/akasls/Horizon-CF-Server-Monitor/main/docs/preview.png',
  },
  {
    id: 'junimo',
    name: 'Junimo',
    author: 'huilang-me',
    repo: 'huilang-me/cfsm-junimo',
    branch: 'build',
    commit: 'eccf70118eb3fa339e342a5624d582e5fedf6c84',
    license: 'Apache-2.0',
    licenseUrl: 'https://raw.githubusercontent.com/huilang-me/cfsm-junimo/main/LICENSE',
    bundled: false,
    tags: ['Junimo', 'Game', 'Stardew Valley'],
    description: {
      'zh-CN': '一款灵感来源于游戏《星露谷物语》的主题。',
      en: 'A theme inspired by the game Stardew Valley.',
    },
    previewUrl: 'https://raw.githubusercontent.com/huilang-me/cfsm-junimo/main/preview.png',
  },
  {
    id: 'shadcn',
    name: 'Shadcn',
    author: 'LanHuangJG',
    repo: 'LanHuangJG/cf-server-monitor-theme-shadcn',
    branch: 'build',
    commit: '28c6440d471e2e9dba9fe401ec8f86e303bcab5d',
    license: 'MIT',
    licenseUrl:
      'https://raw.githubusercontent.com/LanHuangJG/cf-server-monitor-theme-shadcn/master/LICENSE',
    bundled: false,
    tags: ['shadcn', 'React', 'Cards', 'Realtime'],
    description: {
      'zh-CN':
        'React 19 + shadcn/ui 主题。卡片/表格/环形三视图，实时 WebSocket，三网延迟与丢包、历史曲线、计费与剩余价值（人民币折算），响应式骨架屏与明暗切换。',
      en: 'A React 19 + shadcn/ui theme with card/table/ring views, realtime WebSocket, per-carrier latency & loss, history charts, billing and remaining value (CNY), responsive skeletons and dark mode.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/LanHuangJG/cf-server-monitor-theme-shadcn/master/docs/preview.png',
  },
  {
    id: 'glassmorphism',
    name: 'Glassmorphism',
    author: 'allury',
    repo: 'allury/CFSM-Glassmorphism',
    branch: 'theme-dist',
    commit: 'c377ebdd2bcd7db18f0ffe83c6fe6221cd5b451e',
    license: 'MIT',
    licenseUrl: 'https://raw.githubusercontent.com/allury/CFSM-Glassmorphism/main/LICENSE',
    bundled: false,
    tags: ['Glassmorphism', 'Earth', 'Charts', 'Realtime'],
    description: {
      'zh-CN':
        '毛玻璃风格主题。三种地球 / 地图渲染可选可关，卡片与列表两种视图、四档卡片密度，节点详情含信息卡与历史图表，并内置 48 项主题设置页。',
      en: 'A glassmorphism theme with three optional globe/map renderers, card and list views in four densities, per-node detail with info cards and history charts, and a built-in settings page of 48 options.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/allury/CFSM-Glassmorphism/main/docs/preview.webp',
  },
  {
    id: 'win2000',
    name: 'Win2000',
    author: 'finch-xu',
    repo: 'finch-xu/CF-Server-Monitor-theme-win2000',
    branch: 'build',
    commit: '9c3f11bbec8426d94b7e28a4f1f5419599eeb255',
    license: 'MIT',
    licenseUrl:
      'https://raw.githubusercontent.com/finch-xu/CF-Server-Monitor-theme-win2000/main/LICENSE',
    bundled: false,
    tags: ['Win2000', 'Retro', 'Classic'],
    description: {
      'zh-CN':
        'Windows 2000 经典风格主题。整个页面是一个灰色立体窗口，卡片 / 圆环 / 表格 / 地图四种视图，任务管理器风格图表，支持深浅配色、三网延迟、价格与剩余价值。',
      en: 'A Windows 2000 classic style theme. The whole page is one beveled gray window with card, ring, table and map views, Task Manager style charts, light and dark palettes, per-carrier latency, price and remaining value.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/finch-xu/CF-Server-Monitor-theme-win2000/main/docs/preview.png',
  },
  {
    id: 'sao',
    name: 'SAO',
    author: 'WAOR',
    repo: 'WAOR/CFSM-SAO',
    branch: 'dist',
    commit: 'da070420b2beb165f6459bcaecd47eca2f4cc5ae',
    license: 'MIT',
    licenseUrl: 'https://raw.githubusercontent.com/WAOR/CFSM-SAO/main/LICENSE',
    bundled: true,
    tags: ['SAO', 'Minimal', 'Modern', 'Realtime'],
    description: {
      'zh-CN':
        'SAO 系列探针主题的 CFSM 版本。提供丰富指标信息卡片、支持吞吐波形图、节点标签自定义着色、带宽实时评级徽章、优化加载速度和移动端界面。',
      en: 'CFSM version of the SAO series probe theme. It provides rich metric information cards, supports throughput waveform charts, custom coloring for node labels, real-time bandwidth rating badges, optimized loading speed, and a mobile interface.',
    },
    previewUrl: 'https://raw.githubusercontent.com/WAOR/CFSM-SAO/main/preview.png',
  },
  {
    id: 'anotherluminaplus',
    name: 'AnotherLuminaPlus',
    author: 'Vegas7',
    repo: 'Vegas7/CFSM-Theme-AnotherLuminaPlus',
    branch: 'dist',
    commit: 'a30b96f2579c871aceb44af660cf43e80ffad5b5',
    license: 'MIT',
    licenseUrl:
      'https://raw.githubusercontent.com/Vegas7/CFSM-Theme-AnotherLuminaPlus/main/LICENSE',
    bundled: false,
    tags: ['AnotherLuminaPlus', 'Cards', 'Realtime', 'Charts'],
    description: {
      'zh-CN':
        '基于 LuminaPlus 二次修改的卡片式主题。四种卡片视图，流量按当前计费周期显示；详情页负载与 Ping 同页展示，仿哪吒监控样式丢包图：延迟与丢包合并在一张图里，可点选线路单独查看。',
      en: 'A card-based theme forked from LuminaPlus. Four card layouts with per-billing-cycle traffic; the detail page shows load and ping together, with a Nezha-style loss chart that combines latency and packet loss in one view and lets you focus on individual lines.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/Vegas7/CFSM-Theme-AnotherLuminaPlus/main/docs/preview.png',
  },
  {
    id: 'hahaha',
    name: 'hahaha',
    author: 'ayingQAQ',
    repo: 'ayingQAQ/cf-monitor-theme-hahaha',
    branch: 'dist',
    commit: '1c90a37edc3dde909a8d5054f5c94f47455e1b8e',
    license: 'MIT',
    licenseUrl: 'https://raw.githubusercontent.com/ayingQAQ/cf-monitor-theme-hahaha/main/LICENSE',
    bundled: false,
    tags: ['Handwritten', 'Paper', 'Earth', 'Realtime'],
    description: {
      'zh-CN':
        '纸张手账风格主题，搭配手写字体、手绘图表和旋转地球。支持国家与分组筛选、多数据源、资源与延迟历史、GPU、磁盘 IO 及明暗外观。',
      en: 'A paper scrapbook theme with handwritten typography, hand-drawn charts and a rotating globe. Supports country and group filters, multiple backends, resource and latency history, GPU, disk IO, and light/dark appearance.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/ayingQAQ/cf-monitor-theme-hahaha/main/preview.png',
  },
  {
    id: 'crt',
    name: 'CRT',
    author: 'huilang-me',
    repo: 'huilang-me/CFSM-CRT',
    branch: 'dist',
    commit: 'cab34ee94adbae5b4c6901890895f2c3c2ef992c',
    license: 'MIT',
    licenseUrl: 'https://raw.githubusercontent.com/huilang-me/CFSM-CRT/main/LICENSE',
    bundled: false,
    tags: ['Terminal', 'Monospace', 'Retro', 'Realtime'],
    description: {
      'zh-CN':
        '终端风格主题，把服务器列表做成 tmux 状态栏、htop 面板、top 表格和 CLI提示符。支持分组与名称筛选、多数据源、CPU/内存/网速/磁盘/Ping/丢包历史曲线（10 分钟 ~ 7 天）、GPU、磁盘IO、连接数与负载，并提供 6 套配色与明暗外观。',
      en: 'A terminal theme that turns your fleet into a tmux status bar, htop panes, a top table and CLI prompts.Supports group and name filters, multiple backends, CPU/memory/network/disk/ping/loss history from 10 minutes to 7 days, GPU, disk IO, connections and load average, with six colour schemes and light/dark appearance.',
    },
    previewUrl: 'https://raw.githubusercontent.com/huilang-me/CFSM-CRT/main/preview.png',
  },
  {
    id: 'ascii-pond',
    name: '锦鲤池塘 · Pond',
    author: 'ayingQAQ',
    repo: 'ayingQAQ/cf-monitor-ascii-pond',
    branch: 'dist',
    commit: '8504b066f18d9a61bdbef3966d3d1dfab7121fd6',
    license: 'MIT',
    licenseUrl: 'https://raw.githubusercontent.com/ayingQAQ/cf-monitor-ascii-pond/main/LICENSE',
    bundled: false,
    tags: ['ASCII', 'Koi', 'Paper', 'Realtime'],
    description: {
      'zh-CN': '字符锦鲤与纸面监控主题，支持游鱼背景、水庭布局、深浅配色、实时数据和合并线路延迟。',
      en: 'An ASCII koi monitoring theme with ambient and garden layouts, light and dark appearance, realtime metrics and combined latency charts.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/ayingQAQ/cf-monitor-ascii-pond/main/previews/overview-light.png',
  },
  {
    id: 'luminalite',
    name: 'LuminaLite',
    author: 'G1oow',
    repo: 'G1oow/CFSM-Theme-LuminaLite',
    branch: 'dist',
    commit: '3595a050aa32b50f0c99894dc65078bcc7ac658f',
    license: 'MIT',
    licenseUrl: 'https://raw.githubusercontent.com/G1oow/CFSM-Theme-LuminaLite/main/LICENSE',
    bundled: false,
    tags: ['LuminaLite', 'Cards', 'Charts', 'Realtime'],
    description: {
      'zh-CN':
        '基于 LuminaPlus 数据层、SAO 外观的卡片式主题。大 / 小 / 迷你 / 列表四种视图，六项指标卡与可拖拽分栏的集群状态、实时上下行吞吐曲线，20 × 5 机架热力矩阵，最多 8 条探测线路的延迟与丢包，含价格到期、流量统计与明暗外观。',
      en: 'A card-based theme that keeps the LuminaPlus data layer with the SAO look. Four layouts (large / compact / mini / list), six metric cards plus a drag-resizable cluster panel with realtime throughput curves, a 20 × 5 rack heatmap, up to 8 latency and loss probes, price, expiry and traffic stats, with light and dark appearance.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/G1oow/CFSM-Theme-LuminaLite/main/docs/preview.png',
  },
  {
    id: 'stardew-monitor',
    name: '星谷哨站',
    author: 'howbit',
    repo: 'howbit/stardew-monitor',
    branch: 'dist',
    commit: '5a3207b4d1063ce414cc06bc19d3ec6d62e8d015',
    license: '',
    licenseUrl: '',
    bundled: false,
    tags: ['Stardew Valley', 'Pixel Art', 'Farm', 'Monitoring', 'Realtime', 'Dark Mode'],
    description: {
      'zh-CN':
        '一款以《星露谷物语》为灵感的像素农场风格服务器监控主题。每台服务器对应一间像素小屋，农场场景随四季、昼夜和当地天气动态变化，夜晚在线节点还会点亮窗灯。支持服务器卡片与列表两种展示方式，可查看 CPU、内存、实时网络流量、流量配额、线路延迟及丢包率，点击节点可查看历史监控曲线。支持多服务器农场传送、季节切换、昼夜切换、动态天气及场景音乐，兼容电脑和手机。',
      en: 'A pixel-art farm monitoring theme inspired by Stardew Valley. Each server is represented by a cozy pixel cabin, while the farm dynamically changes with the seasons, day and night cycles, and local weather. Online servers light up at night. Features card and list layouts, CPU and memory usage, realtime network traffic, traffic quotas, latency and packet loss monitoring, and historical charts. Also includes multi-server farm teleportation, seasonal and day/night switching, dynamic weather, and immersive background music. Supports both desktop and mobile devices.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/howbit/stardew-monitor/main/docs/screenshots/autumn-day.png',
  },
  {
    id: 'emerald-light',
    name: 'Emerald Light',
    author: 'tanpengsccd',
    repo: 'tanpengsccd/cf-server-monitor-theme-emerald-light',
    branch: 'dist',
    commit: 'a01319fb23ebcfc9f88c46e981cf0213c22db25b',
    license: '',
    licenseUrl: '',
    bundled: false,
    tags: ['Emerald', 'Light', 'Table', 'Realtime'],
    description: {
      'zh-CN':
        '参考 Emerald 视觉风格重构的轻量化高密度主题。移除重型 3D WebGL 地球并内置本地性能开关；行视图支持简洁/详情分段切换、单多行密度、左侧冻结列与右侧固定操作列、列宽拖拽调宽、缺项纯留白占位与在线浅绿/离线浅红行底色；提供 5 槽对齐流量周期预估、9 维排序、三网多阶过渡色（仅超时标红）与详情弹窗。',
      en: 'A lightweight, high-density theme styled after Emerald without heavy WebGL globe overhead. Includes local browser performance toggles, a freeze-pane Compact/Detail table with 1/2-line density, resizable columns, right-pinned actions, pure-blank missing slots, green/red online/offline row tints, 5-slot aligned traffic reset-day forecasting, 9-way sorting, multi-step latency colors (red for timeout only), and detail modals.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/tanpengsccd/cf-server-monitor-theme-emerald-light/main/docs/screenshots/preview-light-showcase.png',
  },
  {
    id: 'cfsmonond',
    name: 'CFSMonond',
    author: 'sbich665',
    repo: 'sbich665/CFSMonond',
    branch: 'dist',
    commit: '6f6aa8bc46068eec37e9d3d47ef1595a46c84440',
    license: '',
    licenseUrl: '',
    bundled: false,
    tags: ['Aqua', 'macOS', 'Skeuomorphic', 'Realtime'],
    description: {
      'zh-CN':
        'OS X Mountain Lion / iOS 6 银蓝 Aqua 拟物风格主题。配备立体窗口边框、高光控件与内凹分组数据框，支持 7 种语言、分组与区域筛选、6 维排序、0–8 条探测线路延时与丢包小图、弹窗详情与 10 分钟~7 天历史曲线、GPU 与磁盘 I/O 展示，以及登录后的可视化与 JSON 主题设置。',
      en: 'An OS X Mountain Lion / iOS 6 silver-blue Aqua skeuomorphic theme featuring beveled window borders, glossy controls, and recessed metric panels. Supports 7 languages, group and region filters, 6-way sorting, 0–8 probe latency and loss sparklines, modal details with 10m–7d history charts, GPU and disk I/O views, plus visual and JSON theme settings.',
    },
    previewUrl: 'https://raw.githubusercontent.com/sbich665/CFSMonond/main/docs/preview.png',
  },
  {
    id: 'glyphscape',
    name: '字景 · Glyphscape',
    author: 'Sa3ura',
    repo: 'Sa3ura/cfsm-theme-glyphscape',
    branch: 'dist',
    commit: '49fd47e1cf0438eaf3937171fafd604bc4ee0045',
    license: 'MIT',
    licenseUrl: 'https://raw.githubusercontent.com/Sa3ura/cfsm-theme-glyphscape/main/LICENSE',
    bundled: false,
    tags: ['ASCII', 'Koi', 'Globe', 'Realtime'],
    description: {
      'zh-CN':
        '字符场景状态页主题，页首可切换锦鲤池塘 / 幽灵鬼域，搭配点阵地球仪。首页延迟支持色块、曲线、数值三种样式，卡片与表格两种视图，CNY / USD 双币种成本折算，简繁英三语界面与深浅配色。',
      en: 'An ASCII-scene status theme with a switchable koi pond or ghost realm header and a dot-matrix globe. Homepage latency as blocks, charts or values, card and table views, cost in CNY and USD, Simplified Chinese, Traditional Chinese and English, light and dark appearance.',
    },
    previewUrl:
      'https://raw.githubusercontent.com/Sa3ura/cfsm-theme-glyphscape/main/docs/screenshots/home-pond-light.png',
  },
];

const IGNORED_DIRS = new Set(['.git', '.github', 'node_modules', '.vscode', '.idea']);
const IGNORED_ROOT_FILES = new Set([
  '.gitignore',
  '.nojekyll',
  '.ds_store',
  'thumbs.db',
  'readme.md',
  'readme.txt',
  'license',
  'license.md',
  'license.txt',
  'copying',
  'changelog.md',
  'theme.json',
  'preview.png',
  'preview.jpg',
  'preview.webp',
  'preview.svg',
]);

// Shared static assets kept offline for bundled `sao` and dynamically downloaded themes.
// Large optional official-panel assets (`static/`, `files/`, `mikus/`) are downloaded on demand.
const SHARED_DIRS = ['flags', 'os-icons'];
const SHARED_ROOT_FILES = ['favicon.ico', 'favicon.png', 'manifest.json'];
const BUNDLED_THEME_ID_SET = new Set([
  ...(UPSTREAM_PANEL.bundled ? [UPSTREAM_PANEL.id] : []),
  ...PINNED_THEMES.filter((t) => t.bundled).map((t) => t.id),
]);
const BUNDLED_SHARED_DIR_SET = new Set(SHARED_DIRS);
const BUNDLED_SHARED_ROOT_SET = new Set(SHARED_ROOT_FILES);

function parseArgs(argv) {
  let workDir = path.join(os.tmpdir(), 'routehelm-cfsm-sync');
  let forceRebuild = false;
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--work-dir' && argv[i + 1]) {
      workDir = path.resolve(argv[i + 1]);
      i += 1;
    } else if (argv[i] === '--force-rebuild') {
      forceRebuild = true;
    }
  }
  return { workDir, forceRebuild };
}

async function fetchBuffer(url, maxAttempts = 4) {
  let lastErr;
  for (let attempt = 1; attempt <= maxAttempts; attempt += 1) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 45_000);
    try {
      const res = await fetch(url, {
        headers: { 'User-Agent': 'RouteHelm-CFSM-Asset-Packer' },
        redirect: 'follow',
        signal: controller.signal,
      });
      if (!res.ok) {
        throw new Error(`HTTP ${res.status} fetching ${url}`);
      }
      return Buffer.from(await res.arrayBuffer());
    } catch (err) {
      lastErr = err;
      if (attempt < maxAttempts) {
        await new Promise((resolve) => setTimeout(resolve, attempt * 1500));
      }
    } finally {
      clearTimeout(timer);
    }
  }
  throw lastErr;
}

async function fetchTextOptional(url) {
  if (!url) return '';
  try {
    const buf = await fetchBuffer(url);
    return buf.toString('utf8').replace(/\r\n/g, '\n').trim();
  } catch {
    return '';
  }
}

async function downloadAndExtractCommit(repo, commit, destDir, tarFile) {
  const tarUrl = `https://github.com/${repo}/archive/${commit}.tar.gz`;
  fs.mkdirSync(path.dirname(tarFile), { recursive: true });
  if (!fs.existsSync(tarFile)) {
    const buf = await fetchBuffer(tarUrl);
    const tmp = `${tarFile}.tmp`;
    fs.writeFileSync(tmp, buf);
    fs.renameSync(tmp, tarFile);
  }
  fs.rmSync(destDir, { recursive: true, force: true });
  fs.mkdirSync(destDir, { recursive: true });
  execFileSync('tar', ['-xzf', tarFile, '-C', destDir], { stdio: 'inherit' });
  const topEntries = fs
    .readdirSync(destDir, { withFileTypes: true })
    .filter((ent) => ent.isDirectory());
  if (topEntries.length === 0) {
    throw new Error(`No root directory extracted for ${repo}@${commit}`);
  }
  return path.join(destDir, topEntries[0].name);
}

function collectFiles(rootDir, predicate = () => true) {
  const out = [];
  const walk = (curDir) => {
    const ents = fs.readdirSync(curDir, { withFileTypes: true });
    for (const ent of ents) {
      if (ent.isDirectory()) {
        if (IGNORED_DIRS.has(ent.name)) continue;
        walk(path.join(curDir, ent.name));
      } else if (ent.isFile()) {
        const full = path.join(curDir, ent.name);
        const rel = path.relative(rootDir, full).replace(/\\/g, '/');
        if (!predicate(rel, ent.name)) continue;
        out.push({ rel, data: fs.readFileSync(full) });
      }
    }
  };
  walk(rootDir);
  return out;
}

const UNREFERENCED_BUNDLE_PATHS = new Set([
  'themes/luminalite/assets/index-BoRBfEax.js',
  'themes/horizon/docs/preview.png',
  'themes/horizon/docs/preview.svg',
]);

const RHP2_MAGIC = 'RHP2';
const RHP2_CODEC_RAW = 0;
const RHP2_CODEC_LZMA1 = 1;
const RHP2_CODEC_GZIP = 2;
const RHP2_LZMA1_DICT_MAX = 3 * 1024 * 1024;
const RHP2_BINARY_EXTS = new Set([
  '.woff2',
  '.woff',
  '.jpg',
  '.jpeg',
  '.png',
  '.webp',
  '.avif',
  '.gif',
  '.mp3',
  '.ogg',
  '.wav',
  '.wasm',
]);

function isRuntimeThemeFile(rel, baseName) {
  const lowerRel = rel.toLowerCase();
  const lowerBase = baseName.toLowerCase();
  if (lowerBase === '.ds_store' || lowerBase === 'thumbs.db') return false;
  if (!lowerRel.includes('/') && IGNORED_ROOT_FILES.has(lowerBase)) return false;
  if (lowerRel.startsWith('docs/preview.')) return false;
  if (lowerRel.endsWith('.py') || lowerRel.endsWith('.sh') || lowerRel.endsWith('.ps1')) {
    return false;
  }
  return true;
}

function fileExtLower(rel) {
  const idx = rel.lastIndexOf('.');
  return idx >= 0 ? rel.slice(idx).toLowerCase() : '';
}

function groupForEntryPath(rel) {
  const parts = rel.split('/');
  if (parts[0] === 'themes' && parts.length >= 2) {
    return `themes/${parts[1]}`;
  }
  if (parts[0] === 'shared') {
    return parts.length > 2 ? `shared/${parts[1]}` : 'shared/_root';
  }
  return parts[0] || '_root';
}

function compressBatchLZMA1(buffers) {
  if (buffers.length === 0) return [];
  const maxBuffer = 128 * 1024 * 1024;

  // Prefer batched Python stdlib lzma with ThreadPoolExecutor for fast parallel compression.
  const pyCode = [
    'import concurrent.futures, lzma, struct, sys',
    `DICT_MAX = ${RHP2_LZMA1_DICT_MAX}`,
    'data = sys.stdin.buffer.read()',
    'pos = 0',
    'count = struct.unpack_from(">I", data, pos)[0]; pos += 4',
    'items = []',
    'for _ in range(count):',
    '    n = struct.unpack_from(">I", data, pos)[0]; pos += 4',
    '    items.append(data[pos:pos+n]); pos += n',
    'def comp(b):',
    '    if not b: return b""',
    '    d = max(4096, min(DICT_MAX, len(b)))',
    '    return lzma.compress(b, format=lzma.FORMAT_ALONE, filters=[{"id": lzma.FILTER_LZMA1, "preset": 9 | lzma.PRESET_EXTREME, "dict_size": d}])',
    'with concurrent.futures.ThreadPoolExecutor(max_workers=8) as ex:',
    '    out = list(ex.map(comp, items))',
    'res = [struct.pack(">I", len(out))]',
    'for b in out:',
    '    res.append(struct.pack(">I", len(b)))',
    '    res.append(b)',
    'sys.stdout.buffer.write(b"".join(res))',
  ].join('\n');

  const reqParts = [Buffer.allocUnsafe(4)];
  reqParts[0].writeUInt32BE(buffers.length, 0);
  for (const buf of buffers) {
    const lenBuf = Buffer.allocUnsafe(4);
    lenBuf.writeUInt32BE(buf.length, 0);
    reqParts.push(lenBuf, buf);
  }
  const reqPayload = Buffer.concat(reqParts);

  for (const py of ['python3', 'python']) {
    const res = spawnSync(py, ['-c', pyCode], { input: reqPayload, maxBuffer });
    if (res.status === 0 && Buffer.isBuffer(res.stdout) && res.stdout.length >= 4) {
      const outBuf = res.stdout;
      let pos = 0;
      const count = outBuf.readUInt32BE(pos);
      pos += 4;
      if (count === buffers.length) {
        const results = [];
        let ok = true;
        for (let i = 0; i < count; i++) {
          if (pos + 4 > outBuf.length) {
            ok = false;
            break;
          }
          const n = outBuf.readUInt32BE(pos);
          pos += 4;
          if (pos + n > outBuf.length) {
            ok = false;
            break;
          }
          results.push(outBuf.subarray(pos, pos + n));
          pos += n;
        }
        if (ok && pos === outBuf.length) {
          return results;
        }
      }
    }
  }

  // Fallback: xz CLI per chunk.
  const xzBins =
    process.platform === 'win32'
      ? ['xz', 'C:\\Program Files\\Git\\usr\\bin\\xz.exe']
      : ['xz'];
  for (const bin of xzBins) {
    const probe = spawnSync(bin, ['--version'], { stdio: 'ignore' });
    if (probe.status !== 0) continue;
    const results = [];
    let ok = true;
    for (const buf of buffers) {
      if (buf.length === 0) {
        results.push(Buffer.alloc(0));
        continue;
      }
      const d = Math.max(4096, Math.min(RHP2_LZMA1_DICT_MAX, buf.length));
      const res = spawnSync(
        bin,
        ['--format=lzma', `--lzma1=preset=9e,dict=${d}`, '-c'],
        { input: buf, maxBuffer },
      );
      if (res.status !== 0 || !Buffer.isBuffer(res.stdout) || res.stdout.length < 13) {
        ok = false;
        break;
      }
      results.push(res.stdout);
    }
    if (ok) return results;
  }

  return null;
}

function encodeRHP2(entries) {
  const filtered = entries.filter((e) => !UNREFERENCED_BUNDLE_PATHS.has(e.rel));
  const sorted = [...filtered].sort((a, b) => (a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0));
  const seenPaths = new Set();
  const blobsByHash = new Map();

  let totalRawBytes = 0;
  for (const e of sorted) {
    if (seenPaths.has(e.rel)) {
      throw new Error(`Duplicate archive entry: ${e.rel}`);
    }
    seenPaths.add(e.rel);
    totalRawBytes += e.data.length;
    const hash = crypto.createHash('sha256').update(e.data).digest('hex');
    let rec = blobsByHash.get(hash);
    if (!rec) {
      rec = { hash, data: e.data, paths: [] };
      blobsByHash.set(hash, rec);
    }
    rec.paths.push(e.rel);
  }

  // Build logical chunks: independent binary assets get own chunks; compressible blobs
  // are grouped by theme/shared-subdir (or "common" when referenced across >1 group).
  const chunkPlans = []; // { key, isBinary, blobs: [{ hash, data, paths }] }
  const groupMap = new Map();

  for (const rec of blobsByHash.values()) {
    const canonical = rec.paths[0];
    if (RHP2_BINARY_EXTS.has(fileExtLower(canonical))) {
      chunkPlans.push({ key: `bin:${canonical}`, isBinary: true, blobs: [rec] });
      continue;
    }
    const groups = new Set(rec.paths.map(groupForEntryPath));
    const groupKey = groups.size > 1 ? 'common' : [...groups][0];
    let list = groupMap.get(groupKey);
    if (!list) {
      list = [];
      groupMap.set(groupKey, list);
    }
    list.push(rec);
  }

  for (const groupKey of [...groupMap.keys()].sort()) {
    const list = groupMap.get(groupKey);
    list.sort((a, b) => {
      const ea = fileExtLower(a.paths[0]);
      const eb = fileExtLower(b.paths[0]);
      if (ea !== eb) return ea < eb ? -1 : 1;
      return a.paths[0] < b.paths[0] ? -1 : a.paths[0] > b.paths[0] ? 1 : 0;
    });
    chunkPlans.push({ key: `grp:${groupKey}`, isBinary: false, blobs: list });
  }

  chunkPlans.sort((a, b) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));

  const rawChunks = [];
  const blobLocation = new Map(); // hash -> { chunkIdx, blobOffset, blobLen }
  for (let chunkIdx = 0; chunkIdx < chunkPlans.length; chunkIdx++) {
    const plan = chunkPlans[chunkIdx];
    const parts = [];
    let off = 0;
    for (const rec of plan.blobs) {
      blobLocation.set(rec.hash, {
        chunkIdx,
        blobOffset: off,
        blobLen: rec.data.length,
      });
      parts.push(rec.data);
      off += rec.data.length;
    }
    rawChunks.push(Buffer.concat(parts));
  }

  const lzmaResults = compressBatchLZMA1(rawChunks);
  const encodedChunks = rawChunks.map((raw, idx) => {
    const plan = chunkPlans[idx];
    const minSavings = plan.isBinary ? 1024 : 1;
    if (lzmaResults && lzmaResults[idx].length > 0 && lzmaResults[idx].length + minSavings < raw.length) {
      return { codec: RHP2_CODEC_LZMA1, rawLen: raw.length, payload: lzmaResults[idx] };
    }
    if (!lzmaResults) {
      const gz = zlib.gzipSync(raw, { level: 9 });
      if (gz.length + minSavings < raw.length) {
        return { codec: RHP2_CODEC_GZIP, rawLen: raw.length, payload: gz };
      }
    }
    return { codec: RHP2_CODEC_RAW, rawLen: raw.length, payload: raw };
  });

  // Assemble entry table records (sorted by path).
  const entryRecords = sorted.map((e) => {
    const hash = crypto.createHash('sha256').update(e.data).digest('hex');
    const loc = blobLocation.get(hash);
    return {
      pathBuf: Buffer.from(e.rel, 'utf8'),
      chunkIdx: loc.chunkIdx,
      blobOffset: loc.blobOffset,
      blobLen: loc.blobLen,
    };
  });

  const headerSize = 12;
  const chunkTableSize = encodedChunks.length * 13;
  let entryTableSize = 0;
  for (const rec of entryRecords) {
    entryTableSize += 2 + rec.pathBuf.length + 12;
  }

  let dataOffset = headerSize + chunkTableSize + entryTableSize;
  const outParts = [];

  const hdr = Buffer.allocUnsafe(headerSize);
  hdr.write(RHP2_MAGIC, 0, 'ascii');
  hdr.writeUInt32BE(encodedChunks.length, 4);
  hdr.writeUInt32BE(entryRecords.length, 8);
  outParts.push(hdr);

  const chunkTable = Buffer.allocUnsafe(chunkTableSize);
  let ctPos = 0;
  for (const ch of encodedChunks) {
    chunkTable.writeUInt8(ch.codec, ctPos);
    chunkTable.writeUInt32BE(dataOffset, ctPos + 1);
    chunkTable.writeUInt32BE(ch.payload.length, ctPos + 5);
    chunkTable.writeUInt32BE(ch.rawLen, ctPos + 9);
    ctPos += 13;
    dataOffset += ch.payload.length;
  }
  outParts.push(chunkTable);

  const entryTable = Buffer.allocUnsafe(entryTableSize);
  let etPos = 0;
  for (const rec of entryRecords) {
    entryTable.writeUInt16BE(rec.pathBuf.length, etPos);
    etPos += 2;
    rec.pathBuf.copy(entryTable, etPos);
    etPos += rec.pathBuf.length;
    entryTable.writeUInt32BE(rec.chunkIdx, etPos);
    entryTable.writeUInt32BE(rec.blobOffset, etPos + 4);
    entryTable.writeUInt32BE(rec.blobLen, etPos + 8);
    etPos += 12;
  }
  outParts.push(entryTable);

  for (const ch of encodedChunks) {
    outParts.push(ch.payload);
  }

  const packed = Buffer.concat(outParts);
  return {
    rawBytes: totalRawBytes,
    uniqueBlobs: blobsByHash.size,
    chunkCount: encodedChunks.length,
    entryCount: entryRecords.length,
    packed,
  };
}

function decodeRHPArchive(buf) {
  const entries = [];
  if (buf.length >= 2 && buf[0] === 0x1f && buf[1] === 0x8b) {
    const data = zlib.gunzipSync(buf);
    if (data.length < 4 || data.subarray(0, 4).toString('ascii') !== 'RHPK') {
      throw new Error('Invalid legacy RHPK header');
    }
    let pos = 4;
    while (pos < data.length) {
      const nameLen = data.readUInt32BE(pos);
      pos += 4;
      const rel = data.subarray(pos, pos + nameLen).toString('utf8');
      pos += nameLen;
      const bodyLen = data.readUInt32BE(pos);
      pos += 4;
      const body = Buffer.from(data.subarray(pos, pos + bodyLen));
      pos += bodyLen;
      entries.push({ rel, data: body });
    }
    return entries;
  }
  if (buf.length >= 12 && buf.subarray(0, 4).toString('ascii') === RHP2_MAGIC) {
    const chunkCount = buf.readUInt32BE(4);
    const entryCount = buf.readUInt32BE(8);
    let pos = 12;
    const chunks = [];
    for (let i = 0; i < chunkCount; i++) {
      chunks.push({
        codec: buf.readUInt8(pos),
        dataOffset: buf.readUInt32BE(pos + 1),
        compLen: buf.readUInt32BE(pos + 5),
        rawLen: buf.readUInt32BE(pos + 9),
      });
      pos += 13;
    }
    const rawEntries = [];
    for (let i = 0; i < entryCount; i++) {
      const pathLen = buf.readUInt16BE(pos);
      pos += 2;
      const rel = buf.subarray(pos, pos + pathLen).toString('utf8');
      pos += pathLen;
      const chunkIdx = buf.readUInt32BE(pos);
      const blobOffset = buf.readUInt32BE(pos + 4);
      const blobLen = buf.readUInt32BE(pos + 8);
      pos += 12;
      rawEntries.push({ rel, chunkIdx, blobOffset, blobLen });
    }
    const decodedChunks = chunks.map((ch) => {
      const slice = buf.subarray(ch.dataOffset, ch.dataOffset + ch.compLen);
      if (ch.codec === RHP2_CODEC_RAW) return slice;
      if (ch.codec === RHP2_CODEC_GZIP) return zlib.gunzipSync(slice);
      if (ch.codec === RHP2_CODEC_LZMA1) {
        for (const py of ['python3', 'python']) {
          const res = spawnSync(
            py,
            ['-c', 'import lzma,sys;sys.stdout.buffer.write(lzma.decompress(sys.stdin.buffer.read(),format=lzma.FORMAT_ALONE))'],
            { input: slice, maxBuffer: 64 * 1024 * 1024 },
          );
          if (res.status === 0 && Buffer.isBuffer(res.stdout)) return res.stdout;
        }
        const xzRes = spawnSync('xz', ['--format=lzma', '-dc'], {
          input: slice,
          maxBuffer: 64 * 1024 * 1024,
        });
        if (xzRes.status === 0 && Buffer.isBuffer(xzRes.stdout)) return xzRes.stdout;
        throw new Error('Failed to decompress LZMA1 chunk');
      }
      throw new Error(`Unsupported RHP2 codec: ${ch.codec}`);
    });
    for (const e of rawEntries) {
      const chBuf = decodedChunks[e.chunkIdx];
      entries.push({
        rel: e.rel,
        data: Buffer.from(chBuf.subarray(e.blobOffset, e.blobOffset + e.blobLen)),
      });
    }
    return entries;
  }
  throw new Error('Unrecognized CFSM archive format');
}

function runNpm(args, cwd, env) {
  if (process.platform === 'win32') {
    execFileSync('cmd.exe', ['/c', 'npm', ...args], { cwd, env, stdio: 'inherit' });
    return;
  }
  execFileSync('npm', args, { cwd, env, stdio: 'inherit' });
}

async function fetchStoreOverlay() {
  try {
    const raw = await fetchBuffer(THEME_STORE_RAW_URL);
    const parsed = JSON.parse(raw.toString('utf8'));
    const byId = new Map();
    if (Array.isArray(parsed?.themes)) {
      for (const item of parsed.themes) {
        if (item?.id) byId.set(String(item.id), item);
      }
    }
    return byId;
  } catch {
    return new Map();
  }
}

async function main() {
  const { workDir, forceRebuild } = parseArgs(process.argv.slice(2));
  const tarCacheDir = path.join(workDir, 'tarballs');
  const npmCacheDir = path.join(workDir, 'npm-cache');
  fs.mkdirSync(tarCacheDir, { recursive: true });
  fs.mkdirSync(npmCacheDir, { recursive: true });

  const storeById = await fetchStoreOverlay();

  console.log(`[1/4] Fetching shared assets from ${UPSTREAM_PANEL.repo}@${UPSTREAM_PANEL.commit.slice(0, 12)}...`);
  const panelStageDir = path.join(workDir, 'panel-src');
  let panelRoot = '';
  if (!forceRebuild && fs.existsSync(panelStageDir)) {
    const existing = fs
      .readdirSync(panelStageDir, { withFileTypes: true })
      .filter((ent) => ent.isDirectory());
    if (existing.length > 0) {
      const cand = path.join(panelStageDir, existing[0].name);
      if (fs.existsSync(path.join(cand, 'public', 'flags'))) {
        panelRoot = cand;
      }
    }
  }
  if (!panelRoot) {
    panelRoot = await downloadAndExtractCommit(
      UPSTREAM_PANEL.repo,
      UPSTREAM_PANEL.commit,
      panelStageDir,
      path.join(tarCacheDir, `panel-${UPSTREAM_PANEL.commit}.tar.gz`),
    );
  }

  const versionJson = JSON.parse(fs.readFileSync(path.join(panelRoot, 'version.json'), 'utf8'));
  const panelVersion = String(versionJson.workers || '').trim() || 'unknown';
  const panelLicenseText = fs
    .readFileSync(path.join(panelRoot, 'LICENSE'), 'utf8')
    .replace(/\r\n/g, '\n')
    .trim();

  const panelPublicDir = path.join(panelRoot, 'public');
  const archiveEntries = [];

  for (const dirName of SHARED_DIRS) {
    const dirPath = path.join(panelPublicDir, dirName);
    if (!fs.existsSync(dirPath)) continue;
    const files = collectFiles(dirPath);
    for (const f of files) {
      archiveEntries.push({
        rel: `shared/${dirName}/${f.rel}`,
        data: f.data,
      });
    }
  }

  for (const rootFile of SHARED_ROOT_FILES) {
    const full = path.join(panelPublicDir, rootFile);
    if (!fs.existsSync(full)) continue;
    archiveEntries.push({
      rel: `shared/${rootFile}`,
      data: fs.readFileSync(full),
    });
  }

  const manifestThemes = [
    {
      id: UPSTREAM_PANEL.id,
      name: UPSTREAM_PANEL.name,
      author: UPSTREAM_PANEL.author,
      description: UPSTREAM_PANEL.description,
      tags: UPSTREAM_PANEL.tags,
      repo: UPSTREAM_PANEL.repo,
      branch: UPSTREAM_PANEL.branch,
      commit: UPSTREAM_PANEL.commit,
      license: UPSTREAM_PANEL.license,
      bundled: false,
      official: true,
      themeUrl: '',
      previewUrl: '',
      fileCount: 0,
      rawBytes: 0,
    },
  ];

  const notices = [
    {
      name: 'CF-Server-Monitor (Shared Flags & OS Icons)',
      repo: `https://github.com/${UPSTREAM_PANEL.repo}`,
      commit: UPSTREAM_PANEL.commit,
      license: UPSTREAM_PANEL.license,
      text: panelLicenseText,
    },
  ];

  console.log(`[2/4] Fetching ${PINNED_THEMES.filter((t) => t.bundled).length} bundled MIT/Apache-2.0 themes...`);
  for (const theme of PINNED_THEMES) {
    const live = storeById.get(theme.id);
    const mergedName = live?.title ? String(live.title) : theme.name;
    const mergedAuthor = live?.author ? String(live.author) : theme.author;
    const mergedTags = Array.isArray(live?.tags) && live.tags.length > 0 ? live.tags.map(String) : theme.tags;
    const mergedDesc =
      live?.description && typeof live.description === 'object' ? live.description : theme.description;
    const mergedPreview = live?.cover ? String(live.cover) : theme.previewUrl;
    const themeUrl = `https://github.com/${theme.repo}/tree/${theme.branch}`;

    if (!theme.bundled) {
      manifestThemes.push({
        id: theme.id,
        name: mergedName,
        author: mergedAuthor,
        description: mergedDesc,
        tags: mergedTags,
        repo: theme.repo,
        branch: theme.branch,
        commit: theme.commit,
        license: theme.license || '',
        bundled: false,
        official: false,
        themeUrl,
        previewUrl: mergedPreview,
        fileCount: 0,
        rawBytes: 0,
      });
      continue;
    }

    const themeRoot = await downloadAndExtractCommit(
      theme.repo,
      theme.commit,
      path.join(workDir, 'themes', theme.id),
      path.join(tarCacheDir, `theme-${theme.id}-${theme.commit}.tar.gz`),
    );

    const files = collectFiles(themeRoot, isRuntimeThemeFile).filter(
      (f) => !UNREFERENCED_BUNDLE_PATHS.has(`themes/${theme.id}/${f.rel}`),
    );
    if (!files.some((f) => f.rel === 'index.html')) {
      throw new Error(`Theme ${theme.id} (${theme.repo}@${theme.commit}) is missing index.html`);
    }

    let rawBytes = 0;
    for (const f of files) {
      archiveEntries.push({
        rel: `themes/${theme.id}/${f.rel}`,
        data: f.data,
      });
      rawBytes += f.data.length;
    }

    let licText = '';
    for (const cand of ['LICENSE', 'LICENSE.txt', 'LICENSE.md']) {
      const localLic = path.join(themeRoot, cand);
      if (fs.existsSync(localLic)) {
        licText = fs.readFileSync(localLic, 'utf8').replace(/\r\n/g, '\n').trim();
        break;
      }
    }
    if (!licText) {
      licText = await fetchTextOptional(theme.licenseUrl);
    }
    if (!licText) {
      throw new Error(`Could not obtain license text for bundled theme ${theme.id}`);
    }

    notices.push({
      name: `${mergedName} (${theme.id})`,
      repo: `https://github.com/${theme.repo}`,
      commit: theme.commit,
      license: theme.license,
      text: licText,
    });

    manifestThemes.push({
      id: theme.id,
      name: mergedName,
      author: mergedAuthor,
      description: mergedDesc,
      tags: mergedTags,
      repo: theme.repo,
      branch: theme.branch,
      commit: theme.commit,
      license: theme.license,
      bundled: true,
      official: false,
      themeUrl,
      previewUrl: mergedPreview,
      fileCount: files.length,
      rawBytes,
    });

    console.log(
      `  + ${theme.id.padEnd(18)} ${String(files.length).padStart(4)} files  ${(rawBytes / 1024).toFixed(1).padStart(8)} KB raw  [${theme.license}]`,
    );
  }

  console.log(`[3/4] Encoding RHP2 content-addressed LZMA1 archive (${archiveEntries.length} total entries)...`);
  const { rawBytes: totalPackRaw, uniqueBlobs, chunkCount, entryCount, packed } = encodeRHP2(archiveEntries);

  fs.mkdirSync(outDir, { recursive: true });
  fs.writeFileSync(path.join(outDir, 'cfsm_bundle.rhpack.gz'), packed);

  const manifest = {
    schema: 1,
    generatedAt: new Date().toISOString(),
    upstreamPanel: {
      repo: UPSTREAM_PANEL.repo,
      commit: UPSTREAM_PANEL.commit,
      version: panelVersion,
      license: UPSTREAM_PANEL.license,
    },
    themes: manifestThemes,
  };
  fs.writeFileSync(path.join(outDir, 'manifest.json'), `${JSON.stringify(manifest, null, 2)}\n`, 'utf8');

  const noticeBlocks = [
    'THIRD-PARTY SOFTWARE NOTICES AND INFORMATION',
    'RouteHelm Embedded CF-Server-Monitor Panel & Open-Source Themes',
    '================================================================================',
    '',
    'The embedded CF-Server-Monitor panel and open-source community themes packed in',
    'cfsm_bundle.rhpack.gz are distributed under their respective open-source licenses:',
    '',
  ];
  for (const n of notices) {
    noticeBlocks.push('--------------------------------------------------------------------------------');
    noticeBlocks.push(`Component: ${n.name}`);
    noticeBlocks.push(`Source:    ${n.repo}`);
    noticeBlocks.push(`Commit:    ${n.commit}`);
    noticeBlocks.push(`License:   ${n.license}`);
    noticeBlocks.push('--------------------------------------------------------------------------------');
    noticeBlocks.push(n.text);
    noticeBlocks.push('');
  }
  fs.writeFileSync(
    path.join(outDir, 'THIRD_PARTY_NOTICES.txt'),
    `${noticeBlocks.join('\n')}\n`,
    'utf8',
  );

  const bundledCount = manifestThemes.filter((t) => t.bundled).length;
  const onDemandCount = manifestThemes.filter((t) => !t.bundled).length;
  console.log(
    `[4/4] Done! ${manifestThemes.length} themes (${bundledCount} bundled, ${onDemandCount} on-demand), ` +
      `${entryCount} files (${uniqueBlobs} unique blobs, ${chunkCount} chunks), ${(totalPackRaw / (1024 * 1024)).toFixed(2)} MB raw -> ` +
      `${(packed.length / (1024 * 1024)).toFixed(2)} MB RHP2`,
  );
}

function isIncludedInSlimBundle(rel) {
  if (UNREFERENCED_BUNDLE_PATHS.has(rel)) return false;
  if (rel.startsWith('themes/')) {
    const themeId = rel.split('/')[1];
    return BUNDLED_THEME_ID_SET.has(themeId);
  }
  if (rel.startsWith('shared/')) {
    const parts = rel.split('/');
    if (parts.length === 2) {
      return BUNDLED_SHARED_ROOT_SET.has(parts[1]);
    }
    return BUNDLED_SHARED_DIR_SET.has(parts[1]);
  }
  return false;
}

function repackExistingBundle() {
  const bundlePath = path.join(outDir, 'cfsm_bundle.rhpack.gz');
  const manifestPath = path.join(outDir, 'manifest.json');
  const noticesPath = path.join(outDir, 'THIRD_PARTY_NOTICES.txt');
  const prevBuf = fs.readFileSync(bundlePath);
  const entries = decodeRHPArchive(prevBuf);
  const filtered = entries.filter((e) => isIncludedInSlimBundle(e.rel));
  const dropped = entries.length - filtered.length;
  const { rawBytes, uniqueBlobs, chunkCount, entryCount, packed } = encodeRHP2(filtered);

  fs.writeFileSync(bundlePath, packed);

  if (fs.existsSync(manifestPath)) {
    const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
    const statsByTheme = new Map();
    for (const e of filtered) {
      if (e.rel.startsWith('themes/')) {
        const themeId = e.rel.split('/')[1];
        const cur = statsByTheme.get(themeId) || { fileCount: 0, rawBytes: 0 };
        cur.fileCount += 1;
        cur.rawBytes += e.data.length;
        statsByTheme.set(themeId, cur);
      }
    }

    for (const t of manifest.themes || []) {
      const keepBundled = BUNDLED_THEME_ID_SET.has(t.id);
      t.bundled = keepBundled;
      if (!keepBundled) {
        t.fileCount = 0;
        t.rawBytes = 0;
        continue;
      }
      const st = statsByTheme.get(t.id);
      if (st) {
        t.fileCount = st.fileCount;
        t.rawBytes = st.rawBytes;
      }
    }
    fs.writeFileSync(manifestPath, `${JSON.stringify(manifest, null, 2)}\n`, 'utf8');
  }

  if (fs.existsSync(noticesPath)) {
    const keepRepos = new Set([
      `https://github.com/${UPSTREAM_PANEL.repo}`,
      ...PINNED_THEMES.filter((t) => t.bundled).map((t) => `https://github.com/${t.repo}`),
    ]);
    const rawNotices = fs.readFileSync(noticesPath, 'utf8').replace(/\r\n/g, '\n');
    const sep = '--------------------------------------------------------------------------------\n';
    const firstSep = rawNotices.indexOf(sep);
    if (firstSep > 0) {
      const header = rawNotices.slice(0, firstSep);
      const rest = rawNotices.slice(firstSep);
      const sectionRe =
        /--------------------------------------------------------------------------------\nComponent:[^\n]+\nSource:\s+([^\n]+)\nCommit:[^\n]+\nLicense:[^\n]+\n--------------------------------------------------------------------------------\n[\s\S]*?(?=\n--------------------------------------------------------------------------------\nComponent:|\s*$)/g;
      const keptSections = [];
      for (const m of rest.matchAll(sectionRe)) {
        const src = String(m[1] || '').trim();
        if (keepRepos.has(src)) {
          keptSections.push(m[0].trimEnd());
        }
      }
      if (keptSections.length > 0) {
        fs.writeFileSync(noticesPath, `${header}${keptSections.join('\n\n')}\n`, 'utf8');
      }
    }
  }

  console.log(
    `[repack] ${prevBuf.length} B -> ${packed.length} B (${entryCount} files, ${dropped} dropped, ` +
      `${uniqueBlobs} unique blobs, ${chunkCount} chunks, ${rawBytes} B raw)`,
  );
}

const entryFn = process.argv.includes('--repack') ? () => Promise.resolve(repackExistingBundle()) : main;
entryFn().catch((err) => {
  console.error(err);
  process.exit(1);
});
