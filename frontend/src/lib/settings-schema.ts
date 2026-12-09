import {
  MONITOR_DASHBOARD_LAYOUTS,
  PROBE_DASHBOARD_THEME_ID_RE,
  PROBE_HUB_MODES,
  defaultProbeHubSettings,
  type ProbeHubSettings,
} from './probe-types';
import {
  DEFAULT_LOCAL_PROXY_SETTINGS,
  type LocalProxySettings,
  type ProxyMode,
  type ProxySourceKind,
  type ProxyTunMode,
  type ProxyTunStack,
} from './proxy-types';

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

export interface TerminalSnippet {
  id: string;
  label: string;
  command: string;
  category?: string;
  autoRun: boolean;
}

export const DEFAULT_TERMINAL_SNIPPETS: TerminalSnippet[] = [
  { id: 'snip-ports', label: 'Listening Ports', command: 'ss -tulnp', category: 'network', autoRun: false },
  {
    id: 'snip-singbox-logs',
    label: 'sing-box Recent Logs',
    command: 'journalctl -u sing-box -n 30',
    category: 'proxy',
    autoRun: false,
  },
  { id: 'snip-disk', label: 'Disk Usage', command: 'df -h', category: 'system', autoRun: false },
  {
    id: 'snip-sysinfo',
    label: 'Kernel & User',
    command: 'uname -r && echo $USER',
    category: 'system',
    autoRun: false,
  },
];

export interface TerminalSettings {
  fontSize: number;
  heartbeatSec: number;
  scrollback: number;
  palette: TerminalPalette;
  snippets?: TerminalSnippet[];
}

export interface UISettings {
  locale: string;
  railExpanded: boolean;
  logBarExpanded: boolean;
  closeToTray?: boolean;
}

// Preserved as an optional legacy compatibility interface matching Go config.ExportSettings
// so existing ~/.routehelm/settings.json files containing export.refundTicketLocale stay valid.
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
  subscriptionRead: boolean;
  subscriptionManage: boolean;
}

export interface ConnectorEndpoint {
  method: string;
  path: string;
  summary?: string;
  paramsHint?: string;
  responseHint?: string;
}

export type ConnectorHealthStatus =
  | 'ready'
  | 'partial'
  | 'expired'
  | 'unreachable'
  | 'unconfigured';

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
  docUrl?: string;
  playbookSkill?: string;
  endpoints?: ConnectorEndpoint[];
  enabled: boolean;
  builtin?: boolean;
  notes?: string;
  healthStatus?: ConnectorHealthStatus | string;
  accountLabel?: string;
  scopes?: string[];
  missingScopes?: string[];
  expiresOn?: string;
  lastVerifiedAt?: string;
  keyFingerprint?: string;
  createdAt?: string;
  updatedAt?: string;
}

export interface SetupQuickAction {
  id: string;
  label: string;
  labelEn?: string;
  prompt: string;
}

export interface SetupInboxItem {
  id: string;
  kind: 'connector' | string;
  builtin: boolean;
  name: string;
  nameEn?: string;
  category?: string;
  baseUrl: string;
  status: ConnectorHealthStatus;
  accountLabel?: string;
  scopes?: string[];
  missingScopes?: string[];
  expiresOn?: string;
  expiringSoon?: boolean;
  lastVerifiedAt?: string;
  lastError?: string;
  keyVersion?: number;
  desc: string;
  descEn?: string;
  consoleUrl?: string;
  consoleLabel?: string;
  consoleLabelEn?: string;
  formatHint?: string;
  formatHintEn?: string;
  guideSteps?: string[];
  guideStepsEn?: string[];
  quickActions?: SetupQuickAction[];
}

export interface PanelHostEligibility {
  hostId: string;
  hostName?: string;
  name?: string;
  address?: string;
  host?: string;
  region?: string;
  networkMode?: string;
  memTotalMb?: number;
  diskAvailGb?: number;
  eligible: boolean;
  reason?: string;
  reasonEn?: string;
  reasons?: string[];
  reasonsEn?: string[];
}

export interface SetupProbePanelStatus {
  configured: boolean;
  activeBackend?: string;
  targetLabel?: string;
  endpoint?: string;
  eligibleHosts: PanelHostEligibility[];
  excludedHosts: PanelHostEligibility[];
}

export interface SetupInboxStatus {
  llmReady: boolean;
  llmProvider?: string;
  pendingCount: number;
  expiredCount: number;
  items: SetupInboxItem[];
  probePanel: SetupProbePanelStatus;
}

export interface VerifyConnectorKeyInput {
  id: string;
  secret: string;
  sessionId?: string;
  useLocalProxy?: boolean;
  acceptPartialScopes?: boolean;
  confirmAccountSwitch?: boolean;
  saveAsNew?: boolean;
}

export interface ConnectorScopeCheck {
  scope?: string;
  name?: string;
  label?: string;
  labelEn?: string;
  endpoint?: string;
  ok: boolean;
  required?: boolean;
  detail?: string;
  detailEn?: string;
}

export type VerifyConnectorKeyOutcome =
  | 'saved'
  | 'saved_partial'
  | 'saved_as_new'
  | 'unchanged'
  | 'format_error'
  | 'auth_failed'
  | 'partial_scopes'
  | 'network_timeout'
  | 'account_conflict'
  | 'error';

export interface VerifyConnectorKeyResult {
  ok: boolean;
  outcome: VerifyConnectorKeyOutcome | string;
  message: string;
  messageEn?: string;
  strippedPrefix?: boolean;
  connectorId?: string;
  accountLabel?: string;
  prevAccountLabel?: string;
  keyVersion?: number;
  expiresOn?: string;
  scopeChecks?: ConnectorScopeCheck[];
  canRetryViaLocalProxy?: boolean;
  localProxyListen?: string;
  inbox?: SetupInboxStatus;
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

export type AgentAutonomyMode = 'smart' | 'auto_ops' | 'strict';
export type AgentAutonomyValue = AgentAutonomyMode | 'controlled' | 'hot-preview';

/** Normalize legacy or canonical autonomy values to the 3-tier D8 autonomy model. */
export function normalizeAgentAutonomy(raw?: string | null): AgentAutonomyMode {
  switch ((raw || '').trim()) {
    case 'auto_ops':
      return 'auto_ops';
    case 'strict':
    case 'controlled':
      return 'strict';
    case 'smart':
    case 'hot-preview':
    default:
      return 'smart';
  }
}

export interface AgentSettings {
  autonomy: AgentAutonomyValue;
  replyLanguage: string;
  maxToolRounds?: number;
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

export interface LocalProxySettingsSchema extends LocalProxySettings {
  lastRunning?: boolean;
  lastSystemProxy?: boolean;
  lastMode?: ProxyMode;
}

export function defaultLocalProxySettings(): LocalProxySettingsSchema {
  return {
    ...DEFAULT_LOCAL_PROXY_SETTINGS,
    lastRunning: false,
    lastSystemProxy: false,
    lastMode: 'rule',
  };
}

export function normalizeLocalProxySettings(
  raw?: Partial<LocalProxySettingsSchema> | null,
): LocalProxySettingsSchema {
  const base = defaultLocalProxySettings();
  if (!raw || typeof raw !== 'object') {
    return base;
  }
  const mixedPort =
    typeof raw.mixedPort === 'number' &&
    Number.isInteger(raw.mixedPort) &&
    raw.mixedPort >= 1 &&
    raw.mixedPort <= 65535
      ? raw.mixedPort
      : base.mixedPort;
  const tunMode: ProxyTunMode =
    raw.tunMode === 'enabled' ? 'enabled' : 'disabled';
  const tunStack: ProxyTunStack =
    raw.tunStack === 'mixed' || raw.tunStack === 'system' || raw.tunStack === 'gvisor'
      ? raw.tunStack
      : base.tunStack;
  const tunMtu =
    typeof raw.tunMtu === 'number' &&
    Number.isInteger(raw.tunMtu) &&
    raw.tunMtu >= 1280 &&
    raw.tunMtu <= 65535
      ? raw.tunMtu
      : base.tunMtu;
  const tunExcludeProcesses = Array.isArray(raw.tunExcludeProcesses)
    ? Array.from(
        new Set(
          raw.tunExcludeProcesses
            .filter((item): item is string => typeof item === 'string')
            .map((item) => item.trim())
            .filter(Boolean),
        ),
      )
    : [];
  const activeSourceKind: ProxySourceKind =
    raw.activeSourceKind === 'subscription_profile' || raw.activeSourceKind === 'external_file'
      ? raw.activeSourceKind
      : base.activeSourceKind;
  const lastMode: ProxyMode =
    raw.lastMode === 'rule' || raw.lastMode === 'global' || raw.lastMode === 'direct'
      ? raw.lastMode
      : (base.lastMode ?? 'rule');

  return {
    mixedHost:
      typeof raw.mixedHost === 'string' && raw.mixedHost.trim()
        ? raw.mixedHost.trim()
        : base.mixedHost,
    mixedPort,
    allowLan: typeof raw.allowLan === 'boolean' ? raw.allowLan : base.allowLan,
    autoRestore: typeof raw.autoRestore === 'boolean' ? raw.autoRestore : base.autoRestore,
    bypassList: typeof raw.bypassList === 'string' ? raw.bypassList : base.bypassList,
    customBinPath: typeof raw.customBinPath === 'string' ? raw.customBinPath : base.customBinPath,
    mirrorUrl: typeof raw.mirrorUrl === 'string' ? raw.mirrorUrl : base.mirrorUrl,
    tunMode,
    tunStack,
    tunMtu,
    tunStrictRoute:
      typeof raw.tunStrictRoute === 'boolean' ? raw.tunStrictRoute : base.tunStrictRoute,
    tunAutoRoute:
      typeof raw.tunAutoRoute === 'boolean' ? raw.tunAutoRoute : base.tunAutoRoute,
    tunInterfaceName:
      typeof raw.tunInterfaceName === 'string' ? raw.tunInterfaceName.trim() : base.tunInterfaceName,
    tunAddress:
      typeof raw.tunAddress === 'string' && raw.tunAddress.trim()
        ? raw.tunAddress.trim()
        : base.tunAddress,
    tunEnableIpv6:
      typeof raw.tunEnableIpv6 === 'boolean' ? raw.tunEnableIpv6 : base.tunEnableIpv6,
    tunServiceMode:
      typeof raw.tunServiceMode === 'boolean' ? raw.tunServiceMode : base.tunServiceMode,
    tunExcludeProcesses,
    activeSourceKind,
    activeProfileId:
      typeof raw.activeProfileId === 'string' ? raw.activeProfileId : base.activeProfileId,
    lastRunning: typeof raw.lastRunning === 'boolean' ? raw.lastRunning : base.lastRunning,
    lastSystemProxy:
      typeof raw.lastSystemProxy === 'boolean' ? raw.lastSystemProxy : base.lastSystemProxy,
    lastMode,
  };
}

export interface Settings {
  $schema: string;
  appearance: AppearanceSettings;
  terminal: TerminalSettings;
  ui: UISettings;
  export?: ExportSettings | null;
  agent: AgentSettings;
  workflow: WorkflowSettings;
  updater: UpdaterSettings;
  connectors?: ConnectorConfig[];
  probeHub?: ProbeHubSettings;
  localProxy?: LocalProxySettingsSchema;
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
      snippets: DEFAULT_TERMINAL_SNIPPETS.map((s) => ({ ...s })),
    },
    ui: {
      locale: 'zh-CN',
      railExpanded: false,
      logBarExpanded: false,
      closeToTray: false,
    },
    agent: {
      autonomy: 'smart',
      replyLanguage: 'follow-prompt',
      maxToolRounds: 0,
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
        subscriptionRead: true,
        subscriptionManage: true,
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
    probeHub: defaultProbeHubSettings(),
    localProxy: defaultLocalProxySettings(),
  };
}

export function classifyPath(path: string): RiskTier {
  const p = path.trim();
  if (p === 'terminal.snippets' || p.startsWith('terminal.snippets.')) {
    return 'high';
  }
  if (
    p === 'appearance' ||
    p.startsWith('appearance.') ||
    p === 'terminal' ||
    p.startsWith('terminal.') ||
    p === 'ui' ||
    p.startsWith('ui.') ||
    p === 'export' ||
    p.startsWith('export.') ||
    p === 'agent.replyLanguage' ||
    p === 'agent.maxToolRounds' ||
    p === 'probeHub.dashboardLayout' ||
    p === 'probeHub.dashboardTheme' ||
    p === 'probeHub.localThemeUrl'
  ) {
    return 'low';
  }
  return 'high';
}

const PROVIDER_VAULT_REF_RE =
  /^vault:\/\/(providers|api|secret|generic)\/[a-zA-Z0-9_-][a-zA-Z0-9._-]*$/;
const CONNECTOR_VAULT_REF_RE = /^vault:\/\/connector\/[a-zA-Z0-9_-][a-zA-Z0-9._-]*$/;
const PROBE_VAULT_REF_RE = /^vault:\/\/(probe|api|secret|generic)\/[a-zA-Z0-9_-][a-zA-Z0-9._-]*$/;
const CONNECTOR_PLAYBOOK_SLUG_RE = /^[a-z0-9][a-z0-9_-]{1,48}$/;
const CONNECTOR_HTTP_METHODS = new Set(['GET', 'HEAD', 'OPTIONS', 'POST', 'PUT', 'PATCH', 'DELETE']);
const MAX_CONNECTOR_ENDPOINTS = 64;
const CONNECTOR_ID_RE = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const PROVIDER_KINDS = new Set([
  'magpie',
  'opencode-go',
  'ollama-cloud',
  'openai-compat',
  'anthropic-compat',
]);
const CONNECTOR_AUTH_TYPES = new Set(['', 'bearer', 'header', 'query', 'basic', 'custom', 'none']);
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
  'probeHub',
  'localProxy',
]);

const FORBIDDEN_PATH_SEGMENTS = new Set(['__proto__', 'constructor', 'prototype']);

function isPlainObject(val: unknown): val is Record<string, unknown> {
  return Boolean(val) && typeof val === 'object' && !Array.isArray(val);
}

function validateHttpUrlField(fieldPath: string, raw: string, errors: string[]): void {
  try {
    const u = new URL(raw.trim());
    if (!['http:', 'https:'].includes(u.protocol) || !u.host) {
      errors.push(`${fieldPath} must be a valid http:// or https:// URL with host`);
      return;
    }
    if (u.username || u.password) {
      errors.push(`${fieldPath} cannot contain embedded credentials; store credentials in Vault`);
    }
  } catch {
    errors.push(`${fieldPath} must be a valid http:// or https:// URL`);
  }
}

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
  if (!isPlainObject(raw)) {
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
  if (
    s.$schema !== undefined &&
    (typeof s.$schema !== 'string' || (s.$schema !== '' && s.$schema !== SETTINGS_SCHEMA_ID))
  ) {
    errors.push(`$schema must be ${SETTINGS_SCHEMA_ID}`);
  }

  if (!isPlainObject(s.appearance)) {
    errors.push('appearance must be an object');
  } else {
    if (!['light', 'dark', 'auto'].includes(s.appearance.mode)) {
      errors.push('appearance.mode must be light, dark, or auto');
    }
    if (typeof s.appearance.theme !== 'string' || s.appearance.theme.trim() === '') {
      errors.push('appearance.theme is required');
    }
    if (!['compact', 'balanced', 'comfortable'].includes(s.appearance.density)) {
      errors.push('appearance.density must be compact, balanced, or comfortable');
    }
    if (![6, 8, 12].includes(s.appearance.radius)) {
      errors.push('appearance.radius must be 6, 8, or 12');
    }
    if (s.appearance.overrides !== undefined && s.appearance.overrides !== null) {
      if (!isPlainObject(s.appearance.overrides)) {
        errors.push('appearance.overrides must be an object');
      } else {
        for (const [k, v] of Object.entries(s.appearance.overrides)) {
          if (typeof v !== 'string' || !k.startsWith('--rh-') || !CSS_COLOR_RE.test(v.trim())) {
            errors.push(`appearance.overrides.${k} must be a --rh-* token with hex/rgba value`);
          }
        }
      }
    }
  }

  if (!isPlainObject(s.terminal)) {
    errors.push('terminal must be an object');
  } else {
    if (
      typeof s.terminal.fontSize !== 'number' ||
      !Number.isInteger(s.terminal.fontSize) ||
      s.terminal.fontSize < 10 ||
      s.terminal.fontSize > 24
    ) {
      errors.push('terminal.fontSize must be an integer between 10 and 24');
    }
    if (
      typeof s.terminal.heartbeatSec !== 'number' ||
      !Number.isInteger(s.terminal.heartbeatSec) ||
      s.terminal.heartbeatSec < 5 ||
      s.terminal.heartbeatSec > 300
    ) {
      errors.push('terminal.heartbeatSec must be an integer between 5 and 300');
    }
    if (
      typeof s.terminal.scrollback !== 'number' ||
      !Number.isInteger(s.terminal.scrollback) ||
      s.terminal.scrollback < 500 ||
      s.terminal.scrollback > 50000
    ) {
      errors.push('terminal.scrollback must be an integer between 500 and 50000');
    }
    if (s.terminal.palette !== undefined && s.terminal.palette !== null) {
      if (!isPlainObject(s.terminal.palette)) {
        errors.push('terminal.palette must be an object');
      } else {
        for (const pk of ['background', 'foreground', 'cursor', 'selectionBackground'] as const) {
          const val = s.terminal.palette[pk];
          if (val !== undefined && val !== '') {
            if (typeof val !== 'string' || !CSS_COLOR_RE.test(val.trim())) {
              errors.push(`terminal.palette.${pk} must be a valid hex or rgb/rgba color`);
            }
          }
        }
      }
    }
    if (s.terminal.snippets !== undefined && s.terminal.snippets !== null) {
      if (!Array.isArray(s.terminal.snippets)) {
        errors.push('terminal.snippets must be an array');
      } else if (s.terminal.snippets.length > 64) {
        errors.push('terminal.snippets exceeds max 64 entries');
      } else {
        const seenSnippetIds = new Set<string>();
        s.terminal.snippets.forEach((snip, idx) => {
          const sp = `terminal.snippets[${idx}]`;
          if (!isPlainObject(snip)) {
            errors.push(`${sp} must be an object`);
            return;
          }
          const sid = typeof snip.id === 'string' ? snip.id.trim() : '';
          if (!sid) {
            errors.push(`${sp}.id is required`);
          } else if (seenSnippetIds.has(sid)) {
            errors.push(`${sp}.id duplicate snippet id: ${sid}`);
          } else {
            seenSnippetIds.add(sid);
          }
          if (typeof snip.label !== 'string' || snip.label.trim() === '') {
            errors.push(`${sp}.label is required`);
          }
          if (
            typeof snip.command !== 'string' ||
            snip.command.trim() === '' ||
            snip.command.length > 1024 ||
            snip.command.includes('\0')
          ) {
            errors.push(`${sp}.command must be 1..1024 chars without NUL bytes`);
          } else if (
            /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|sk-[A-Za-z0-9_-]{20,}/.test(snip.command)
          ) {
            errors.push(`${sp}.command cannot contain hardcoded plaintext secrets`);
          }
        });
      }
    }
  }

  if (!isPlainObject(s.ui) || typeof s.ui.locale !== 'string' || s.ui.locale.trim() === '') {
    errors.push('ui.locale is required');
  } else if (s.ui.closeToTray !== undefined && typeof s.ui.closeToTray !== 'boolean') {
    errors.push('ui.closeToTray must be a boolean');
  }

  if (s.export !== undefined && s.export !== null) {
    if (!isPlainObject(s.export)) {
      errors.push('export must be an object');
    } else {
      for (const ek of Object.keys(s.export)) {
        if (ek !== 'refundTicketLocale') {
          errors.push(`Unknown field in export: ${ek}`);
        }
      }
      if (
        s.export.refundTicketLocale !== undefined &&
        typeof s.export.refundTicketLocale !== 'string'
      ) {
        errors.push('export.refundTicketLocale must be a string');
      }
    }
  }

  if (!isPlainObject(s.agent)) {
    errors.push('agent must be an object');
  } else {
    if (
      !['smart', 'auto_ops', 'strict', 'controlled', 'hot-preview'].includes(
        s.agent.autonomy,
      )
    ) {
      errors.push('agent.autonomy must be smart, auto_ops, or strict');
    }
    if (typeof s.agent.replyLanguage !== 'string' || s.agent.replyLanguage.trim() === '') {
      errors.push('agent.replyLanguage is required');
    }
    if (s.agent.maxToolRounds !== undefined) {
      if (
        typeof s.agent.maxToolRounds !== 'number' ||
        !Number.isInteger(s.agent.maxToolRounds) ||
        s.agent.maxToolRounds < 0 ||
        s.agent.maxToolRounds > 500
      ) {
        errors.push('agent.maxToolRounds must be an integer between 0 (unlimited) and 500');
      }
    }
    if (s.agent.providers !== undefined && s.agent.providers !== null) {
      if (!isPlainObject(s.agent.providers)) {
        errors.push('agent.providers must be an object');
      } else {
        for (const [id, p] of Object.entries(s.agent.providers)) {
          if (id.trim() === '') {
            errors.push('agent.providers id cannot be empty');
            continue;
          }
          if (!isPlainObject(p)) {
            errors.push(`agent.providers.${id} must be an object`);
            continue;
          }
          if (typeof p.kind !== 'string' || !PROVIDER_KINDS.has(p.kind)) {
            errors.push(`agent.providers.${id}.kind must be a supported provider kind`);
          }
          if (p.secretRef !== undefined && p.secretRef !== '') {
            if (typeof p.secretRef !== 'string') {
              errors.push(`agent.providers.${id}.secretRef must be a string`);
            } else if (
              p.secretRef.trim() !== '' &&
              (!PROVIDER_VAULT_REF_RE.test(p.secretRef) || p.secretRef.includes('..'))
            ) {
              errors.push(
                `agent.providers.${id}.secretRef must be a vault://providers/, vault://api/, vault://secret/, or vault://generic/ handle (plaintext keys forbidden)`,
              );
            }
          }
          if (p.endpoint !== undefined && p.endpoint !== '') {
            if (typeof p.endpoint !== 'string') {
              errors.push(`agent.providers.${id}.endpoint must be a string`);
            } else if (p.endpoint.trim() !== '') {
              validateHttpUrlField(`agent.providers.${id}.endpoint`, p.endpoint, errors);
            }
          }
        }
      }
    }
  }

  if (!isPlainObject(s.workflow)) {
    errors.push('workflow must be an object');
  } else {
    if (!['parallel', 'serial', 'canary'].includes(s.workflow.defaultMode)) {
      errors.push('workflow.defaultMode must be parallel, serial, or canary');
    }
    if (!['stop_on_error', 'continue_on_error'].includes(s.workflow.defaultFailPolicy)) {
      errors.push('workflow.defaultFailPolicy must be stop_on_error or continue_on_error');
    }
  }

  if (!isPlainObject(s.updater)) {
    errors.push('updater must be an object');
  } else {
    if (!['stable', 'beta'].includes(s.updater.channel)) {
      errors.push('updater.channel must be stable or beta');
    }
    if (!['daily', 'weekly', 'startup', 'manual'].includes(s.updater.checkInterval)) {
      errors.push('updater.checkInterval must be daily, weekly, startup, or manual');
    }
    if (!['notify-only', 'auto-download'].includes(s.updater.downloadPolicy)) {
      errors.push('updater.downloadPolicy must be notify-only or auto-download');
    }
    if (!['system', 'direct', 'custom'].includes(s.updater.proxyMode)) {
      errors.push('updater.proxyMode must be system, direct, or custom');
    }
    if (s.updater.customProxyUrl !== undefined && s.updater.customProxyUrl !== '') {
      if (typeof s.updater.customProxyUrl !== 'string') {
        errors.push('updater.customProxyUrl must be a string');
      } else if (s.updater.customProxyUrl.trim() !== '') {
        try {
          const u = new URL(s.updater.customProxyUrl.trim());
          if (!['http:', 'https:', 'socks5:', 'socks5h:'].includes(u.protocol) || !u.host) {
            errors.push('updater.customProxyUrl must be a valid http/https/socks5/socks5h URL with host');
          } else if (u.username || u.password) {
            errors.push('updater.customProxyUrl cannot contain embedded credentials; store credentials in Vault');
          }
        } catch {
          errors.push('updater.customProxyUrl must be a valid URL');
        }
      }
    }
    if (s.updater.mirrorUrl !== undefined && s.updater.mirrorUrl !== '') {
      if (typeof s.updater.mirrorUrl !== 'string') {
        errors.push('updater.mirrorUrl must be a string');
      } else if (s.updater.mirrorUrl.trim() !== '') {
        validateHttpUrlField('updater.mirrorUrl', s.updater.mirrorUrl, errors);
      }
    }
  }

  if (s.connectors !== undefined && s.connectors !== null) {
    if (!Array.isArray(s.connectors)) {
      errors.push('connectors must be an array');
    } else {
      const seenConnIds = new Set<string>();
      s.connectors.forEach((conn, idx) => {
        const prefix = `connectors[${idx}]`;
        if (!isPlainObject(conn)) {
          errors.push(`${prefix} must be an object`);
          return;
        }
        const id = typeof conn.id === 'string' ? conn.id.trim().toLowerCase() : '';
        if (!CONNECTOR_ID_RE.test(id)) {
          errors.push(`${prefix}.id must match ^[a-z0-9][a-z0-9_-]{0,63}$`);
        } else if (seenConnIds.has(id)) {
          errors.push(`${prefix}.id duplicate connector id: ${id}`);
        } else {
          seenConnIds.add(id);
        }
        const label = id || `index ${idx}`;
        if (typeof conn.name !== 'string' || conn.name.trim() === '') {
          errors.push(`connectors.${label}.name is required`);
        }
        if (typeof conn.baseUrl !== 'string' || conn.baseUrl.trim() === '') {
          errors.push(`connectors.${label}.baseUrl is required`);
        } else {
          validateHttpUrlField(`connectors.${label}.baseUrl`, conn.baseUrl, errors);
        }
        if (
          !Array.isArray(conn.allowedHosts) ||
          conn.allowedHosts.length === 0 ||
          conn.allowedHosts.some((h) => typeof h !== 'string' || h.trim() === '')
        ) {
          errors.push(`connectors.${label}.allowedHosts must be a non-empty list of hostnames`);
        }
        const authType = typeof conn.authType === 'string' ? conn.authType.trim().toLowerCase() : '';
        if (conn.authType !== undefined && (typeof conn.authType !== 'string' || !CONNECTOR_AUTH_TYPES.has(authType))) {
          errors.push(`connectors.${label}.authType is unsupported`);
        }
        if (conn.secretRef !== undefined && conn.secretRef !== '') {
          if (typeof conn.secretRef !== 'string') {
            errors.push(`connectors.${label}.secretRef must be a string`);
          } else if (
            conn.secretRef.trim() !== '' &&
            (!CONNECTOR_VAULT_REF_RE.test(conn.secretRef) || conn.secretRef.includes('..'))
          ) {
            errors.push(
              `connectors.${label}.secretRef must be a vault://connector/<id> handle (plaintext keys forbidden)`,
            );
          }
        }
        if (conn.docUrl !== undefined && conn.docUrl !== null && conn.docUrl !== '') {
          if (typeof conn.docUrl !== 'string') {
            errors.push(`connectors.${label}.docUrl must be a string`);
          } else if (conn.docUrl.trim() !== '') {
            validateHttpUrlField(`connectors.${label}.docUrl`, conn.docUrl, errors);
          }
        }
        if (conn.playbookSkill !== undefined && conn.playbookSkill !== null && conn.playbookSkill !== '') {
          if (
            typeof conn.playbookSkill !== 'string' ||
            !CONNECTOR_PLAYBOOK_SLUG_RE.test(conn.playbookSkill.trim().toLowerCase())
          ) {
            errors.push(`connectors.${label}.playbookSkill must match ^[a-z0-9][a-z0-9_-]{1,48}$`);
          }
        }
        if (conn.endpoints !== undefined && conn.endpoints !== null) {
          if (!Array.isArray(conn.endpoints)) {
            errors.push(`connectors.${label}.endpoints must be an array`);
          } else if (conn.endpoints.length > MAX_CONNECTOR_ENDPOINTS) {
            errors.push(
              `connectors.${label}.endpoints exceeds max ${MAX_CONNECTOR_ENDPOINTS} endpoints`,
            );
          } else {
            conn.endpoints.forEach((ep, epIdx) => {
              const epPrefix = `connectors.${label}.endpoints[${epIdx}]`;
              if (!isPlainObject(ep)) {
                errors.push(`${epPrefix} must be an object`);
                return;
              }
              const method = typeof ep.method === 'string' ? ep.method.trim().toUpperCase() : '';
              if (!CONNECTOR_HTTP_METHODS.has(method)) {
                errors.push(`${epPrefix}.method is unsupported`);
              }
              const epPath = typeof ep.path === 'string' ? ep.path.trim() : '';
              if (!epPath || epPath.length > 256 || /\s/.test(epPath) || epPath.includes('://')) {
                errors.push(`${epPrefix}.path must be a non-empty relative path (<= 256 chars)`);
              }
              for (const optKey of ['summary', 'paramsHint', 'responseHint'] as const) {
                const v = ep[optKey];
                if (v !== undefined && (typeof v !== 'string' || v.length > 300)) {
                  errors.push(`${epPrefix}.${optKey} must be a string <= 300 chars`);
                }
              }
            });
          }
        }
      });
    }
  }

  if (s.probeHub !== undefined && s.probeHub !== null) {
    if (!isPlainObject(s.probeHub)) {
      errors.push('probeHub must be an object');
    } else {
      const ph = s.probeHub;
      if (ph.mode !== undefined && !PROBE_HUB_MODES.includes(ph.mode)) {
        errors.push('probeHub.mode must be auto, cloudflare, cfsm, host, or disabled');
      }
      if (ph.d1DatabaseId !== undefined && typeof ph.d1DatabaseId !== 'string') {
        errors.push('probeHub.d1DatabaseId must be a string');
      }
      if (ph.dashboardLayout !== undefined && (ph.dashboardLayout as string) !== '') {
        if (
          typeof ph.dashboardLayout !== 'string' ||
          !MONITOR_DASHBOARD_LAYOUTS.includes(ph.dashboardLayout)
        ) {
          errors.push('probeHub.dashboardLayout must be cards, compact, table, or atlas');
        }
      }
      if (ph.dashboardTheme !== undefined && ph.dashboardTheme !== '') {
        if (
          typeof ph.dashboardTheme !== 'string' ||
          !PROBE_DASHBOARD_THEME_ID_RE.test(ph.dashboardTheme)
        ) {
          errors.push('probeHub.dashboardTheme must match ^[a-z0-9][a-z0-9_-]{0,63}$');
        }
      }
      if (ph.localThemeUrl !== undefined && ph.localThemeUrl !== '') {
        if (typeof ph.localThemeUrl !== 'string') {
          errors.push('probeHub.localThemeUrl must be a string');
        } else if (ph.localThemeUrl.trim() !== '') {
          try {
            const u = new URL(ph.localThemeUrl.trim());
            const host = u.hostname.toLowerCase();
            if (u.protocol !== 'https:' || !u.host) {
              errors.push('probeHub.localThemeUrl must be a valid https:// URL with host');
            } else if (host !== 'github.com' && host !== 'raw.githubusercontent.com') {
              errors.push(
                'probeHub.localThemeUrl host must be github.com or raw.githubusercontent.com',
              );
            } else if (u.username || u.password) {
              errors.push(
                'probeHub.localThemeUrl cannot contain embedded credentials; store credentials in Vault',
              );
            }
          } catch {
            errors.push('probeHub.localThemeUrl must be a valid https:// URL');
          }
        }
      }
      if (ph.fallbackPort !== undefined && ph.fallbackPort !== 0) {
        if (
          typeof ph.fallbackPort !== 'number' ||
          !Number.isInteger(ph.fallbackPort) ||
          ph.fallbackPort < 1024 ||
          ph.fallbackPort > 65535
        ) {
          errors.push('probeHub.fallbackPort must be an integer between 1024 and 65535');
        }
      }
      if (ph.monthlyQuotaWarnPct !== undefined && ph.monthlyQuotaWarnPct !== 0) {
        if (
          typeof ph.monthlyQuotaWarnPct !== 'number' ||
          !Number.isInteger(ph.monthlyQuotaWarnPct) ||
          ph.monthlyQuotaWarnPct < 50 ||
          ph.monthlyQuotaWarnPct > 100
        ) {
          errors.push('probeHub.monthlyQuotaWarnPct must be an integer between 50 and 100');
        }
      }
      for (const urlKey of [
        'endpoint',
        'defaultThemeUrl',
        'cfWorkerUrl',
        'fallbackPublicBaseUrl',
      ] as const) {
        const val = ph[urlKey];
        if (val !== undefined && val !== '') {
          if (typeof val !== 'string') {
            errors.push(`probeHub.${urlKey} must be a string`);
          } else if (val.trim() !== '') {
            validateHttpUrlField(`probeHub.${urlKey}`, val, errors);
          }
        }
      }
      if (ph.cfCustomDomain !== undefined && ph.cfCustomDomain !== '') {
        if (typeof ph.cfCustomDomain !== 'string') {
          errors.push('probeHub.cfCustomDomain must be a string');
        } else {
          const dom = ph.cfCustomDomain.trim();
          if (dom !== '') {
            if (dom.includes('://')) {
              validateHttpUrlField('probeHub.cfCustomDomain', dom, errors);
            } else if (
              dom.length > 253 ||
              !/^[a-zA-Z0-9][a-zA-Z0-9.-]*[a-zA-Z0-9](?::\d{1,5})?$/.test(dom) ||
              dom.includes('..')
            ) {
              errors.push('probeHub.cfCustomDomain must be a valid hostname or http(s) URL');
            }
          }
        }
      }
      for (const refKey of [
        'cfTokenSecretRef',
        'apiSecretRef',
        'appPasswordRef',
        'writeSecretRef',
        'readSecretRef',
      ] as const) {
        const val = ph[refKey];
        if (val !== undefined && val !== '') {
          if (typeof val !== 'string') {
            errors.push(`probeHub.${refKey} must be a string`);
          } else if (
            val.trim() !== '' &&
            (!PROBE_VAULT_REF_RE.test(val) || val.includes('..'))
          ) {
            errors.push(
              `probeHub.${refKey} must be a vault://probe/ handle (plaintext secrets forbidden)`,
            );
          }
        }
      }
    }
  }

  if (s.localProxy !== undefined && s.localProxy !== null) {
    if (!isPlainObject(s.localProxy)) {
      errors.push('localProxy must be an object');
    } else {
      const lp = s.localProxy;
      if (lp.mixedHost !== undefined && typeof lp.mixedHost !== 'string') {
        errors.push('localProxy.mixedHost must be a string');
      }
      if (lp.mixedPort !== undefined) {
        if (
          typeof lp.mixedPort !== 'number' ||
          !Number.isInteger(lp.mixedPort) ||
          lp.mixedPort < 1 ||
          lp.mixedPort > 65535
        ) {
          errors.push('localProxy.mixedPort must be an integer between 1 and 65535');
        }
      }
      for (const boolKey of [
        'allowLan',
        'autoRestore',
        'lastRunning',
        'lastSystemProxy',
        'tunStrictRoute',
        'tunAutoRoute',
        'tunEnableIpv6',
        'tunServiceMode',
      ] as const) {
        const val = lp[boolKey];
        if (val !== undefined && typeof val !== 'boolean') {
          errors.push(`localProxy.${boolKey} must be a boolean`);
        }
      }
      for (const strKey of [
        'bypassList',
        'customBinPath',
        'activeProfileId',
        'tunInterfaceName',
        'tunAddress',
      ] as const) {
        const val = lp[strKey];
        if (val !== undefined && typeof val !== 'string') {
          errors.push(`localProxy.${strKey} must be a string`);
        }
      }
      if (lp.mirrorUrl !== undefined && lp.mirrorUrl !== '') {
        if (typeof lp.mirrorUrl !== 'string') {
          errors.push('localProxy.mirrorUrl must be a string');
        } else if (lp.mirrorUrl.trim() !== '') {
          validateHttpUrlField('localProxy.mirrorUrl', lp.mirrorUrl, errors);
        }
      }
      if (lp.tunMode !== undefined && (lp.tunMode as string) !== '') {
        if (lp.tunMode !== 'disabled' && lp.tunMode !== 'enabled') {
          errors.push('localProxy.tunMode must be disabled or enabled');
        }
      }
      if (lp.tunStack !== undefined && (lp.tunStack as string) !== '') {
        if (lp.tunStack !== 'mixed' && lp.tunStack !== 'system' && lp.tunStack !== 'gvisor') {
          errors.push('localProxy.tunStack must be mixed, system, or gvisor');
        }
      }
      if (lp.tunMtu !== undefined && lp.tunMtu !== 0) {
        if (
          typeof lp.tunMtu !== 'number' ||
          !Number.isInteger(lp.tunMtu) ||
          lp.tunMtu < 1280 ||
          lp.tunMtu > 65535
        ) {
          errors.push('localProxy.tunMtu must be 0 or an integer between 1280 and 65535');
        }
      }
      if (typeof lp.tunInterfaceName === 'string' && lp.tunInterfaceName.trim() !== '') {
        if (/\s/.test(lp.tunInterfaceName.trim()) || lp.tunInterfaceName.trim().length > 32) {
          errors.push('localProxy.tunInterfaceName must be <= 32 chars without spaces');
        }
      }
      if (lp.tunExcludeProcesses !== undefined && lp.tunExcludeProcesses !== null) {
        if (
          !Array.isArray(lp.tunExcludeProcesses) ||
          lp.tunExcludeProcesses.some((item) => typeof item !== 'string')
        ) {
          errors.push('localProxy.tunExcludeProcesses must be an array of strings');
        }
      }
      if (lp.activeSourceKind !== undefined && (lp.activeSourceKind as string) !== '') {
        if (
          lp.activeSourceKind !== 'subscription_profile' &&
          lp.activeSourceKind !== 'external_file'
        ) {
          errors.push('localProxy.activeSourceKind must be subscription_profile or external_file');
        }
      }
      if (lp.lastMode !== undefined && (lp.lastMode as string) !== '') {
        if (lp.lastMode !== 'rule' && lp.lastMode !== 'global' && lp.lastMode !== 'direct') {
          errors.push('localProxy.lastMode must be rule, global, or direct');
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
    if (op.value === undefined) {
      delete cur[parts[parts.length - 1]];
    } else {
      cur[parts[parts.length - 1]] = op.value;
    }
  }
  return next;
}
