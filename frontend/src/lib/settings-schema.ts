export const SETTINGS_SCHEMA_ID = 'routehelm://schemas/settings.v1.json';

export type ThemeMode = 'light' | 'dark' | 'auto';
export type DensityMode = 'compact' | 'balanced' | 'comfortable';
export type RiskTier = 'low' | 'high';

export interface AppearanceSettings {
  mode: ThemeMode;
  theme: string;
  density: DensityMode;
  radius: 6 | 8 | 12;
  overrides?: Record<string, string>;
}

export interface TerminalPalette {
  background: string;
  foreground: string;
  cursor: string;
  selectionBackground: string;
}

export interface TerminalSettings {
  fontSize: number;
  heartbeatSec: number;
  scrollback: number;
  palette: TerminalPalette;
}

export interface UISettings {
  locale: string;
  railExpanded: boolean;
  logBarExpanded: boolean;
}

export interface ExportSettings {
  refundTicketLocale?: string;
}

export interface AgentCapabilities {
  uiNav: boolean;
  settingsPatch: boolean;
  vpsRead: boolean;
  vpsManage: boolean;
  vaultInput: boolean;
  logSearch: boolean;
  workflowEdit: boolean;
  workflowDispatch: boolean;
  sshExec: boolean;
  sftpTransfer: boolean;
  apiConnectors: boolean;
}

export interface ConnectorConfig {
  id: string;
  name: string;
  baseUrl: string;
  allowedHosts: string[];
  authType: string;
  authDescription?: string;
  defaultHeaders?: Record<string, string>;
  secretRef?: string;
  secretPaths?: string[];
  enabled: boolean;
  notes?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface ProviderConfig {
  kind: 'magpie' | 'opencode-go' | 'ollama-cloud' | 'openai-compat' | 'anthropic-compat';
  endpoint: string;
  secretRef?: string;
  enabled: boolean;
  priority: number;
  models?: string[];
}

export interface AgentRouting {
  primary: string;
  fallback?: string;
  patrolModel?: string;
}

export interface AgentSettings {
  autonomy: 'controlled' | 'hot-preview';
  replyLanguage: string;
  capabilities: AgentCapabilities;
  providers: Record<string, ProviderConfig>;
  routing: AgentRouting;
}

export interface WorkflowSettings {
  autoBackup: boolean;
  defaultMode: 'parallel' | 'serial' | 'canary';
  defaultFailPolicy: 'stop_on_error' | 'continue_on_error';
}

export interface UpdaterSettings {
  channel: 'stable' | 'beta';
  checkInterval: 'daily' | 'weekly' | 'startup' | 'manual';
  downloadPolicy: 'notify-only' | 'auto-download';
  proxyMode: 'system' | 'direct' | 'custom';
  customProxyUrl?: string;
  mirrorUrl?: string;
  autoBackupConfig: boolean;
  skippedVersion?: string;
  installOnQuit: boolean;
}

export interface Settings {
  $schema: string;
  appearance: AppearanceSettings;
  terminal: TerminalSettings;
  ui: UISettings;
  export?: ExportSettings;
  agent: AgentSettings;
  workflow: WorkflowSettings;
  updater: UpdaterSettings;
  connectors?: ConnectorConfig[];
}

export interface PatchOp {
  path: string;
  value: unknown;
}

export interface PatchRequest {
  caller: 'user' | 'agent';
  ops: PatchOp[];
  previewOnly?: boolean;
  approvalToken?: string;
}

export interface DiffEntry {
  path: string;
  oldValue: unknown;
  newValue: unknown;
  risk: RiskTier;
}

export interface HITLApprovalCard {
  token: string;
  expiresAt: string;
  summary: string;
  diffs: DiffEntry[];
  unifiedDiff: string;
}

export interface PatchOutcome {
  applied: boolean;
  settings: Settings;
  diffs?: DiffEntry[];
  hitlCard?: HITLApprovalCard;
}

export interface ThemePreset {
  id: string;
  name: string;
  mode: 'light' | 'dark';
  description: string;
  tokens: Record<string, string>;
  terminal: TerminalPalette;
}

export interface ThemeSlice {
  schemaVersion: number;
  name: string;
  author?: string;
  mode: string;
  appearance: AppearanceSettings;
  terminalPalette: TerminalPalette;
}

export interface WCAGPairResult {
  name: string;
  foreground: string;
  background: string;
  ratio: number;
  passAA: boolean;
}

export interface WCAGReport {
  passed: boolean;
  minRatio: number;
  pairs: WCAGPairResult[];
}

export interface ThemeImportResult {
  slice: ThemeSlice;
  strippedKeys?: string[];
  audit: WCAGReport;
}

export function defaultSettings(): Settings {
  return {
    $schema: SETTINGS_SCHEMA_ID,
    appearance: {
      mode: 'light',
      theme: 'routehelm-daylight',
      density: 'balanced',
      radius: 8,
    },
    terminal: {
      fontSize: 12,
      heartbeatSec: 30,
      scrollback: 5000,
      palette: {
        background: '#0b1220',
        foreground: '#e2e8f0',
        cursor: '#38bdf8',
        selectionBackground: '#1e3a5f',
      },
    },
    ui: {
      locale: 'zh-CN',
      railExpanded: false,
      logBarExpanded: false,
    },
    agent: {
      autonomy: 'controlled',
      replyLanguage: 'follow-prompt',
      capabilities: {
        uiNav: true,
        settingsPatch: true,
        vpsRead: true,
        vpsManage: true,
        vaultInput: true,
        logSearch: true,
        workflowEdit: true,
        workflowDispatch: true,
        sshExec: true,
        sftpTransfer: false,
        apiConnectors: false,
      },
      providers: {
        'magpie-local': {
          kind: 'magpie',
          endpoint: 'http://127.0.0.1:3425/v1',
          enabled: true,
          priority: 1,
          models: ['magpie-default'],
        },
        'opencode-go': {
          kind: 'opencode-go',
          endpoint: 'https://opencode.ai/zen/v1',
          enabled: false,
          priority: 2,
          models: ['glm-5', 'kimi-k2.5'],
        },
      },
      routing: {
        primary: 'magpie-local',
        fallback: 'opencode-go',
        patrolModel: 'magpie-local',
      },
    },
    workflow: {
      autoBackup: true,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
    },
    updater: {
      channel: 'stable',
      checkInterval: 'daily',
      downloadPolicy: 'notify-only',
      proxyMode: 'system',
      autoBackupConfig: true,
      installOnQuit: false,
    },
    connectors: [],
  };
}

export function classifyPath(path: string): RiskTier {
  const p = path.trim();
  if (
    p === 'appearance' ||
    p.startsWith('appearance.') ||
    p === 'terminal' ||
    p.startsWith('terminal.') ||
    p === 'ui' ||
    p.startsWith('ui.') ||
    p === 'agent.replyLanguage' ||
    p === 'export' ||
    p.startsWith('export.')
  ) {
    return 'low';
  }
  return 'high';
}

const VAULT_REF_RE = /^vault:\/\/(ssh|providers|scripts|generic|api|proxy|secret|connector|ephemeral)\/[a-zA-Z0-9._-]+$/;
const CSS_COLOR_RE =
  /^(?:#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})|rgba?\(\s*\d{1,3}\s*,\s*\d{1,3}\s*,\s*\d{1,3}(?:\s*,\s*(?:0|1|0?\.\d+))?\s*\))$/;

const TOP_LEVEL_KEYS = new Set([
  '$schema',
  'appearance',
  'terminal',
  'ui',
  'export',
  'agent',
  'workflow',
  'updater',
  'connectors',
]);

const FORBIDDEN_PATH_SEGMENTS = new Set(['__proto__', 'constructor', 'prototype']);

export function validatePatchPath(path: string): string[] {
  const parts = path.trim().split('.');
  if (parts.length === 0 || parts.some((p) => p.trim() === '' || FORBIDDEN_PATH_SEGMENTS.has(p.trim()))) {
    throw new Error(`Invalid or forbidden settings path: ${path}`);
  }
  return parts.map((p) => p.trim());
}

function hasForbiddenOwnKeys(obj: unknown): string | null {
  if (!obj || typeof obj !== 'object') return null;
  if (Array.isArray(obj)) {
    for (const item of obj) {
      const hit = hasForbiddenOwnKeys(item);
      if (hit) return hit;
    }
    return null;
  }
  for (const k of Object.getOwnPropertyNames(obj)) {
    if (FORBIDDEN_PATH_SEGMENTS.has(k)) {
      return k;
    }
    const hit = hasForbiddenOwnKeys((obj as Record<string, unknown>)[k]);
    if (hit) return hit;
  }
  return null;
}

export function validateSettingsClient(raw: unknown): {
  valid: boolean;
  errors: string[];
  settings?: Settings;
} {
  const errors: string[] = [];
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return { valid: false, errors: ['Root settings must be a JSON object'] };
  }
  const badKey = hasForbiddenOwnKeys(raw);
  if (badKey) {
    errors.push(`Forbidden key in settings: ${badKey}`);
  }
  const obj = raw as Record<string, unknown>;
  for (const key of Object.keys(obj)) {
    if (!TOP_LEVEL_KEYS.has(key)) {
      errors.push(`Unknown top-level field: ${key}`);
    }
  }

  const s = obj as unknown as Settings;
  if (!s.appearance || !['light', 'dark', 'auto'].includes(s.appearance.mode)) {
    errors.push('appearance.mode must be light, dark, or auto');
  }
  if (!s.appearance?.theme) {
    errors.push('appearance.theme is required');
  }
  if (!s.appearance || !['compact', 'balanced', 'comfortable'].includes(s.appearance.density)) {
    errors.push('appearance.density must be compact, balanced, or comfortable');
  }
  if (!s.appearance || ![6, 8, 12].includes(s.appearance.radius)) {
    errors.push('appearance.radius must be 6, 8, or 12');
  }
  if (s.appearance?.overrides) {
    for (const [k, v] of Object.entries(s.appearance.overrides)) {
      if (!k.startsWith('--rh-') || !CSS_COLOR_RE.test(String(v))) {
        errors.push(`appearance.overrides.${k} must be a --rh-* token with hex/rgba value`);
      }
    }
  }

  if (!s.terminal || s.terminal.fontSize < 10 || s.terminal.fontSize > 24) {
    errors.push('terminal.fontSize must be between 10 and 24');
  }
  if (!s.terminal || s.terminal.heartbeatSec < 5 || s.terminal.heartbeatSec > 300) {
    errors.push('terminal.heartbeatSec must be between 5 and 300');
  }
  if (!s.terminal || s.terminal.scrollback < 500 || s.terminal.scrollback > 50000) {
    errors.push('terminal.scrollback must be between 500 and 50000');
  }
  if (!s.terminal?.palette) {
    errors.push('terminal.palette is required');
  } else {
    for (const pk of ['background', 'foreground', 'cursor', 'selectionBackground'] as const) {
      const val = s.terminal.palette[pk];
      if (!val || !CSS_COLOR_RE.test(String(val).trim())) {
        errors.push(`terminal.palette.${pk} must be a valid hex or rgb/rgba color`);
      }
    }
  }

  if (!s.ui?.locale) {
    errors.push('ui.locale is required');
  }

  if (!s.agent || !['controlled', 'hot-preview'].includes(s.agent.autonomy)) {
    errors.push('agent.autonomy must be controlled or hot-preview');
  }
  if (s.agent?.providers) {
    for (const [id, p] of Object.entries(s.agent.providers)) {
      if (p.secretRef && (!VAULT_REF_RE.test(p.secretRef) || p.secretRef.includes('..'))) {
        errors.push(
          `agent.providers.${id}.secretRef must be a vault:// handle (plaintext keys forbidden)`,
        );
      }
      if (p.endpoint && !/^https?:\/\/.+/.test(p.endpoint)) {
        errors.push(`agent.providers.${id}.endpoint must be http:// or https://`);
      }
    }
  }

  if (!s.updater || !['stable', 'beta'].includes(s.updater.channel)) {
    errors.push('updater.channel must be stable or beta');
  }
  if (!s.updater || !['daily', 'weekly', 'startup', 'manual'].includes(s.updater.checkInterval)) {
    errors.push('updater.checkInterval must be daily, weekly, startup, or manual');
  }
  if (!s.updater || !['notify-only', 'auto-download'].includes(s.updater.downloadPolicy)) {
    errors.push('updater.downloadPolicy must be notify-only or auto-download');
  }
  if (!s.updater || !['system', 'direct', 'custom'].includes(s.updater.proxyMode)) {
    errors.push('updater.proxyMode must be system, direct, or custom');
  }
  if (s.updater?.customProxyUrl && s.updater.customProxyUrl.trim() !== '') {
    try {
      const u = new URL(s.updater.customProxyUrl.trim());
      if (!['http:', 'https:', 'socks5:', 'socks5h:'].includes(u.protocol) || !u.host) {
        errors.push('updater.customProxyUrl must be a valid http/https/socks5/socks5h URL with host');
      }
    } catch {
      errors.push('updater.customProxyUrl must be a valid URL');
    }
  }
  if (s.updater?.mirrorUrl && s.updater.mirrorUrl.trim() !== '') {
    try {
      const u = new URL(s.updater.mirrorUrl.trim());
      if (!['http:', 'https:'].includes(u.protocol) || !u.host) {
        errors.push('updater.mirrorUrl must be a valid http:// or https:// URL with host');
      }
    } catch {
      errors.push('updater.mirrorUrl must be a valid URL');
    }
  }

  if (s.connectors !== undefined) {
    if (!Array.isArray(s.connectors)) {
      errors.push('connectors must be an array');
    } else {
      for (const conn of s.connectors) {
        if (!conn || typeof conn !== 'object') {
          errors.push('each connector must be an object');
          continue;
        }
        if (conn.secretRef && (!VAULT_REF_RE.test(conn.secretRef) || conn.secretRef.includes('..'))) {
          errors.push(
            `connectors.${conn.id || 'unknown'}.secretRef must be a vault:// handle (plaintext keys forbidden)`,
          );
        }
        if (conn.baseUrl && !/^https?:\/\/.+/.test(conn.baseUrl)) {
          errors.push(`connectors.${conn.id || 'unknown'}.baseUrl must be http:// or https://`);
        }
      }
    }
  }

  return {
    valid: errors.length === 0,
    errors,
    settings: errors.length === 0 ? s : undefined,
  };
}

export function diffSettings(
  prev: Settings,
  next: Settings,
): { ops: PatchOp[]; diffs: DiffEntry[]; hasHighRisk: boolean } {
  const ops: PatchOp[] = [];
  const diffs: DiffEntry[] = [];

  function walk(prefix: string, a: unknown, b: unknown) {
    if (JSON.stringify(a) === JSON.stringify(b)) return;
    if (
      a &&
      b &&
      typeof a === 'object' &&
      typeof b === 'object' &&
      !Array.isArray(a) &&
      !Array.isArray(b) &&
      prefix !== 'agent.providers' &&
      prefix !== 'appearance.overrides'
    ) {
      const keys = new Set([
        ...Object.keys(a as Record<string, unknown>),
        ...Object.keys(b as Record<string, unknown>),
      ]);
      for (const k of keys) {
        const path = prefix ? `${prefix}.${k}` : k;
        walk(path, (a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]);
      }
      return;
    }
    const risk = classifyPath(prefix);
    ops.push({ path: prefix, value: b });
    diffs.push({ path: prefix, oldValue: a, newValue: b, risk });
  }

  walk('', prev, next);
  return {
    ops,
    diffs,
    hasHighRisk: diffs.some((d) => d.risk === 'high'),
  };
}

export function applyOpsToSettings(base: Settings, ops: PatchOp[]): Settings {
  const next = JSON.parse(JSON.stringify(base)) as Settings;
  for (const op of ops) {
    const parts = validatePatchPath(op.path);
    let cur = next as unknown as Record<string, unknown>;
    for (let i = 0; i < parts.length - 1; i++) {
      const p = parts[i];
      if (
        !Object.prototype.hasOwnProperty.call(cur, p) ||
        !cur[p] ||
        typeof cur[p] !== 'object'
      ) {
        cur[p] = {};
      }
      cur = cur[p] as Record<string, unknown>;
    }
    cur[parts[parts.length - 1]] = op.value;
  }
  return next;
}
