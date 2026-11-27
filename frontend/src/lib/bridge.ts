import { registerExternalLocale, type LocaleInfo } from './i18n';
import {
  applyOpsToSettings,
  classifyPath,
  defaultSettings,
  diffSettings,
  validateSettingsClient,
  type HITLApprovalCard,
  type PatchOutcome,
  type PatchRequest,
  type Settings,
  type ThemeImportResult,
  type ThemePreset,
  type ThemeSlice,
  type WCAGReport,
} from './settings-schema';
import { adaptLegacyTheme, auditThemeWcag, BUILTIN_PRESETS, sanitizeThemeSlice } from './theme';

export type RuntimeMode = 'wails' | 'http' | 'standalone';

export interface CredentialMeta {
  ref: string;
  label: string;
  kind: string;
  hint: string;
  keyVersion: number;
  legacyRef?: string;
  refCount: number;
  createdAt: string;
  updatedAt: string;
}

export interface CredentialRefUsage {
  credRef: string;
  ownerType: string;
  ownerId: string;
  field: string;
  createdAt: string;
}

export interface StoreCredentialInput {
  scope: string;
  label: string;
  kind: string;
  secret: string;
  passphrase?: string;
  username?: string;
}

export interface LegacyImportReport {
  hostsImported: number;
  credentialsImported: number;
  credentialsLocked: number;
  sanitizedHints: number;
  warnings?: string[];
}

export interface LogEntry {
  id: string;
  timestamp: string;
  category: 'workflow' | 'cron' | 'agent_audit' | 'alert' | 'config' | 'vault' | 'system';
  level: 'info' | 'warn' | 'error';
  source: string;
  message: string;
  meta?: Record<string, unknown>;
}

export interface PaletteItem {
  id: string;
  group: string;
  title: string;
  subtitle: string;
  action: string;
  shortcut?: string;
}

export type AgentStreamPart =
  | { type: 'text'; text: string }
  | { type: 'reasoning'; text: string }
  | { type: 'tool-call'; toolCallId: string; toolName: string; args: Record<string, unknown> }
  | { type: 'tool-result'; toolCallId: string; result: unknown }
  | { type: 'approval-request'; approvalId: string; summary: string; risk: 'high' }
  | { type: 'data-progress'; label: string; completed: number; total: number };

export interface AgentTransport {
  send(prompt: string, contextRefs?: string[]): AsyncIterable<AgentStreamPart>;
}

export function detectRuntimeMode(): RuntimeMode {
  if (typeof window === 'undefined') return 'standalone';
  const w = window as unknown as {
    _wails?: unknown;
    wails?: unknown;
    chrome?: { webview?: { postMessage?: unknown } };
    webkit?: { messageHandlers?: { external?: { postMessage?: unknown } } };
    __ROUTEHELM_HTTP_API__?: string;
  };
  if (
    w._wails ||
    w.wails ||
    Boolean(w.chrome?.webview?.postMessage || w.webkit?.messageHandlers?.external?.postMessage)
  ) {
    return 'wails';
  }
  if (
    w.__ROUTEHELM_HTTP_API__ ||
    new URLSearchParams(window.location.search).get('api') ||
    document.querySelector('meta[name="routehelm-api"]')
  ) {
    return 'http';
  }
  return 'standalone';
}

function getHttpApiBase(): string {
  if (typeof window === 'undefined') return '';
  const w = window as unknown as { __ROUTEHELM_HTTP_API__?: string };
  if (w.__ROUTEHELM_HTTP_API__) return w.__ROUTEHELM_HTTP_API__.replace(/\/$/, '');
  const q = new URLSearchParams(window.location.search).get('api');
  if (q) return q.replace(/\/$/, '');
  const meta = document.querySelector('meta[name="routehelm-api"]')?.getAttribute('content');
  return meta ? meta.replace(/\/$/, '') : '';
}

async function callBackend<T>(
  serviceMethod: string,
  httpPayload?: unknown,
  wailsArgs: unknown[] = [],
): Promise<T> {
  const mode = detectRuntimeMode();
  if (mode === 'wails') {
    const [svcName, methodName] = serviceMethod.split('.');
    const bindings = (await import('@bindings/routehelm/internal/app/index.js')) as unknown as Record<
      string,
      Record<string, (...args: unknown[]) => Promise<T>>
    >;
    const svc = bindings[svcName];
    if (!svc || typeof svc[methodName] !== 'function') {
      throw new Error(`Wails binding not found: ${serviceMethod}`);
    }
    return svc[methodName](...wailsArgs);
  }
  if (mode === 'http') {
    const base = getHttpApiBase();
    const res = await fetch(`${base}/api/rpc/${serviceMethod}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(httpPayload ?? {}),
    });
    const data = (await res.json()) as {
      result?: T;
      error?: { code: string; message: string; details?: unknown };
    };
    if (!res.ok || data.error) {
      const err = new Error(data.error?.message || `HTTP ${res.status}`) as Error & {
        code?: string;
        details?: unknown;
      };
      err.code = data.error?.code;
      err.details = data.error?.details;
      throw err;
    }
    return data.result as T;
  }
  throw new Error('Standalone mode should not invoke network callBackend');
}

// --- Standalone stateful simulation (0 network requests for spec ui-check / vite preview) ---

interface StandaloneState {
  settings: Settings;
  undoStack: Settings[];
  pendingHITL: Map<string, { ops: PatchRequest['ops']; next: Settings }>;
  credentials: Array<CredentialMeta & { _secret: string }>;
  logs: LogEntry[];
  listeners: Set<(ev: string, data: unknown) => void>;
}

const standalone: StandaloneState = {
  settings: defaultSettings(),
  undoStack: [],
  pendingHITL: new Map(),
  credentials: [
    {
      ref: 'vault://ssh/demo_jp01',
      label: 'JP-Tokyo-01 SSH Key',
      kind: 'ssh_private_key',
      hint: 'PEM:OPENSSH PRIVATE KEY',
      keyVersion: 1,
      refCount: 1,
      createdAt: '2026-11-27T12:00:00Z',
      updatedAt: '2026-11-27T12:00:00Z',
      _secret: '-----BEGIN OPENSSH PRIVATE KEY-----\nDEMO_STANDALONE\n-----END OPENSSH PRIVATE KEY-----',
    },
    {
      ref: 'vault://providers/opencode_01',
      label: 'OpenCode Go Token',
      kind: 'llm_api_key',
      hint: '****9f2a',
      keyVersion: 1,
      refCount: 0,
      createdAt: '2026-11-27T12:05:00Z',
      updatedAt: '2026-11-27T12:05:00Z',
      _secret: 'sk-demo-standalone-9f2a',
    },
  ],
  logs: [
    {
      id: 'log-1',
      timestamp: '2026-11-27T21:00:00.000Z',
      category: 'system',
      level: 'info',
      source: 'app.bootstrap',
      message: 'RouteHelm v1 initialized using vault://ssh/demo_jp01 [REDACTED_SECRET]',
    },
    {
      id: 'log-2',
      timestamp: '2026-11-27T21:02:11.000Z',
      category: 'config',
      level: 'info',
      source: 'settings.schema',
      message: 'Loaded settings.json schema v1 (downloadPolicy=notify-only)',
    },
    {
      id: 'log-3',
      timestamp: '2026-11-27T21:05:44.000Z',
      category: 'alert',
      level: 'warn',
      source: 'vault.guard',
      message: 'Blocked plaintext secret pattern; use vault:// handle instead',
    },
  ],
  listeners: new Set(),
};

function emitStandalone(ev: string, data: unknown) {
  for (const fn of standalone.listeners) {
    fn(ev, data);
  }
}

function scrubStandalone(msg: string): string {
  let out = msg;
  for (const c of standalone.credentials) {
    if (c._secret.length >= 4) {
      out = out.replaceAll(c._secret, '[REDACTED_SECRET]');
    }
  }
  out = out.replace(/sk-[A-Za-z0-9_-]{8,}/g, '[REDACTED_SECRET]');
  return out;
}

function setByPath(target: Record<string, unknown>, path: string, value: unknown): void {
  const parts = path.split('.');
  let cur = target;
  for (let i = 0; i < parts.length - 1; i++) {
    const p = parts[i];
    if (!cur[p] || typeof cur[p] !== 'object') {
      cur[p] = {};
    }
    cur = cur[p] as Record<string, unknown>;
  }
  cur[parts[parts.length - 1]] = value;
}

function applyStandalonePatch(req: PatchRequest): PatchOutcome {
  const next = JSON.parse(JSON.stringify(standalone.settings)) as Settings;
  const diffs = req.ops.map((op) => {
    const risk = classifyPath(op.path);
    setByPath(next as unknown as Record<string, unknown>, op.path, op.value);
    return { path: op.path, oldValue: undefined, newValue: op.value, risk };
  });
  const check = validateSettingsClient(next);
  if (!check.valid) {
    throw new Error(check.errors.join('; '));
  }
  const hasHighRisk = diffs.some((d) => d.risk === 'high');
  if (hasHighRisk) {
    if (req.approvalToken && standalone.pendingHITL.has(req.approvalToken)) {
      standalone.pendingHITL.delete(req.approvalToken);
    } else {
      const token = `hitl_${Math.random().toString(16).slice(2, 14)}`;
      const unifiedDiff = [
        '--- settings.json (current)',
        '+++ settings.json (proposed)',
        ...diffs.map(
          (d) => `@@ ${d.path} (${d.risk}) @@\n+ ${d.path}: ${JSON.stringify(d.newValue)}`,
        ),
      ].join('\n');
      const card: HITLApprovalCard = {
        token,
        expiresAt: new Date(Date.now() + 600_000).toISOString(),
        summary: `HITL approval required for ${diffs.filter((d) => d.risk === 'high').map((d) => d.path).join(', ')}`,
        diffs,
        unifiedDiff,
      };
      standalone.pendingHITL.set(token, { ops: req.ops, next });
      emitStandalone('settings:hitl_required', card);
      return { applied: false, settings: standalone.settings, diffs, hitlCard: card };
    }
  }
  if (req.previewOnly) {
    return { applied: false, settings: next, diffs };
  }
  standalone.undoStack.push(JSON.parse(JSON.stringify(standalone.settings)) as Settings);
  standalone.settings = next;
  emitStandalone('settings:updated', next);
  return { applied: true, settings: next, diffs };
}

export const ShellApi = {
  async toggleThemeMode(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.ToggleThemeMode', {}, []);
    }
    const nextMode = standalone.settings.appearance.mode === 'dark' ? 'light' : 'dark';
    const nextTheme = nextMode === 'dark' ? 'obsidian-charcoal-v2' : 'routehelm-daylight';
    return applyStandalonePatch({
      caller: 'user',
      ops: [
        { path: 'appearance.mode', value: nextMode },
        { path: 'appearance.theme', value: nextTheme },
      ],
    }).settings;
  },

  async setRailExpanded(expanded: boolean): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('ShellService.SetRailExpanded', { expanded }, [expanded]);
    }
    return applyStandalonePatch({
      caller: 'user',
      ops: [{ path: 'ui.railExpanded', value: expanded }],
    }).settings;
  },

  async searchCommandPalette(query: string): Promise<PaletteItem[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<PaletteItem[] | null>('ShellService.SearchCommandPalette', { query }, [
          query,
        ])) ?? []
      );
    }
    const items: PaletteItem[] = [
      { id: 'nav-hosts', group: 'navigation', title: 'VPS Hosts Workbench', subtitle: 'Switch to VPS workspace', action: 'route:hosts' },
      { id: 'nav-workflows', group: 'navigation', title: 'Visual Workflow Hub', subtitle: 'Open workflow templates & canvas', action: 'route:workflows' },
      { id: 'nav-settings-appearance', group: 'settings', title: 'Settings: Appearance & Theme', subtitle: 'Presets, density, radius, WCAG audit', action: 'settings:appearance' },
      { id: 'nav-settings-agent', group: 'settings', title: 'Settings: Models & Agent', subtitle: 'Providers, capabilities & routing', action: 'settings:agent' },
      { id: 'nav-settings-vault', group: 'settings', title: 'Settings: Credential Vault', subtitle: 'Manage vault:// encrypted credentials', action: 'settings:vault' },
      { id: 'nav-settings-general', group: 'settings', title: 'Settings: General & Language', subtitle: 'ui.locale, refundTicketLocale & updater', action: 'settings:general' },
      { id: 'act-theme-toggle', group: 'action', title: 'Toggle Light / Dark Theme', subtitle: 'Switch between 航舵晨光 and obsidian-charcoal-v2', action: 'action:toggle-theme' },
      { id: 'act-agent-drawer', group: 'action', title: 'Toggle Agent Drawer', subtitle: 'Open/close 376px right Agent drawer', action: 'action:toggle-agent', shortcut: 'Ctrl+J' },
      { id: 'act-log-toggle', group: 'action', title: 'Toggle Global Live Log Bar', subtitle: 'Expand or collapse bottom log stream', action: 'action:toggle-logs' },
    ];
    const q = query.trim().toLowerCase();
    return q
      ? items.filter((i) => `${i.title} ${i.subtitle} ${i.action}`.toLowerCase().includes(q))
      : items;
  },
};

export const SettingsApi = {
  async get(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('SettingsService.GetSettings', {}, []);
    }
    return JSON.parse(JSON.stringify(standalone.settings)) as Settings;
  },

  async patch(req: PatchRequest): Promise<PatchOutcome> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<PatchOutcome>('SettingsService.Patch', req, [req]);
    }
    return applyStandalonePatch(req);
  },

  async saveRawJson(raw: string, caller: 'user' | 'agent' = 'user', approvalToken = ''): Promise<PatchOutcome> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<PatchOutcome>(
        'SettingsService.SaveRawJSON',
        { raw, caller, approvalToken },
        [raw, caller, approvalToken],
      );
    }
    const parsed = JSON.parse(raw) as unknown;
    const check = validateSettingsClient(parsed);
    if (!check.valid || !check.settings) {
      throw new Error(check.errors.join('; '));
    }
    const { ops } = diffSettings(standalone.settings, check.settings);
    if (ops.length === 0) {
      return { applied: false, settings: standalone.settings, diffs: [] };
    }
    return applyStandalonePatch({ caller, ops, approvalToken });
  },

  async approvePatch(token: string): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('SettingsService.ApprovePatch', { token }, [token]);
    }
    const pend = standalone.pendingHITL.get(token);
    if (!pend) throw new Error('Invalid or expired HITL approval token');
    standalone.pendingHITL.delete(token);
    const next = applyOpsToSettings(standalone.settings, pend.ops);
    const check = validateSettingsClient(next);
    if (!check.valid || !check.settings) {
      throw new Error(check.errors.join('; '));
    }
    standalone.undoStack.push(JSON.parse(JSON.stringify(standalone.settings)) as Settings);
    standalone.settings = check.settings;
    emitStandalone('settings:updated', check.settings);
    return check.settings;
  },

  async rejectPatch(token: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SettingsService.RejectPatch', { token }, [token]);
      return;
    }
    standalone.pendingHITL.delete(token);
  },

  async undoLast(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('SettingsService.UndoLast', {}, []);
    }
    const prev = standalone.undoStack.pop();
    if (!prev) throw new Error('Nothing to undo');
    standalone.settings = prev;
    emitStandalone('settings:updated', prev);
    return prev;
  },

  async getThemePresets(): Promise<ThemePreset[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<ThemePreset[] | null>('SettingsService.GetThemePresets', {}, [])) ?? [];
    }
    return BUILTIN_PRESETS;
  },

  async exportThemeSlice(): Promise<ThemeSlice> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ThemeSlice>('SettingsService.ExportThemeSlice', {}, []);
    }
    return sanitizeThemeSlice(standalone.settings);
  },

  async importThemeSlice(rawJson: string): Promise<ThemeImportResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ThemeImportResult>(
        'SettingsService.ImportThemeSlice',
        { rawJson },
        [rawJson],
      );
    }
    const res = adaptLegacyTheme(rawJson);
    applyStandalonePatch({
      caller: 'user',
      ops: [
        { path: 'appearance', value: res.slice.appearance },
        { path: 'terminal.palette', value: res.slice.terminalPalette },
      ],
    });
    return res;
  },

  async auditThemeWcag(tokens?: Record<string, string>): Promise<WCAGReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<WCAGReport>(
        'SettingsService.AuditThemeWCAG',
        { tokens: tokens ?? {} },
        [tokens ?? {}],
      );
    }
    return auditThemeWcag(standalone.settings.appearance);
  },
};

export const VaultApi = {
  async list(kindFilter = ''): Promise<CredentialMeta[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<CredentialMeta[] | null>(
          'VaultService.ListCredentials',
          { kindFilter },
          [kindFilter],
        )) ?? []
      );
    }
    return standalone.credentials
      .filter((c) => !kindFilter || c.kind === kindFilter)
      .map((c) => ({
        ref: c.ref,
        label: c.label,
        kind: c.kind,
        hint: c.hint,
        keyVersion: c.keyVersion,
        legacyRef: c.legacyRef,
        refCount: c.refCount,
        createdAt: c.createdAt,
        updatedAt: c.updatedAt,
      }));
  },

  async create(input: StoreCredentialInput): Promise<CredentialMeta> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<CredentialMeta>('VaultService.StoreCredential', input, [input]);
    }
    if (!input.secret.trim()) throw new Error('secret cannot be empty');
    const id = Math.random().toString(16).slice(2, 10);
    const scope = input.scope || 'generic';
    const ref = `vault://${scope}/${id}`;
    const runes = Array.from(input.secret.trim());
    const hint = runes.length <= 4 ? '****' : `****${runes.slice(-2).join('')}`;
    const now = new Date().toISOString();
    const item = {
      ref,
      label: input.label || input.kind,
      kind: input.kind || 'generic_secret',
      hint,
      keyVersion: 1,
      refCount: 0,
      createdAt: now,
      updatedAt: now,
      _secret: input.secret,
    };
    standalone.credentials.unshift(item);
    LogsApi.publishLocal('vault', 'info', 'vault.store', `Stored encrypted credential ${ref}`);
    return {
      ref: item.ref,
      label: item.label,
      kind: item.kind,
      hint: item.hint,
      keyVersion: item.keyVersion,
      refCount: item.refCount,
      createdAt: item.createdAt,
      updatedAt: item.updatedAt,
    };
  },

  async rotate(ref: string, input: StoreCredentialInput): Promise<CredentialMeta> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<CredentialMeta>(
        'VaultService.RotateCredential',
        { ref, input },
        [ref, input],
      );
    }
    const found = standalone.credentials.find((c) => c.ref === ref);
    if (!found) throw new Error('Credential not found');
    const runes = Array.from(input.secret.trim());
    found.hint = runes.length <= 4 ? '****' : `****${runes.slice(-2).join('')}`;
    found.updatedAt = new Date().toISOString();
    found._secret = input.secret;
    LogsApi.publishLocal('vault', 'info', 'vault.rotate', `Rotated credential ${ref}`);
    return { ...found };
  },

  async delete(ref: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('VaultService.DeleteCredential', { ref }, [ref]);
      return;
    }
    const idx = standalone.credentials.findIndex((c) => c.ref === ref);
    if (idx < 0) throw new Error('Credential not found');
    const usedInSettings = Object.values(standalone.settings.agent.providers).some(
      (p) => p.secretRef === ref,
    );
    if (standalone.credentials[idx].refCount > 0 || usedInSettings) {
      throw new Error('Cannot delete credential while active references exist');
    }
    standalone.credentials.splice(idx, 1);
    LogsApi.publishLocal('vault', 'info', 'vault.delete', `Deleted credential ${ref}`);
  },

  async refs(ref: string): Promise<CredentialRefUsage[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<CredentialRefUsage[] | null>(
          'VaultService.ListReferences',
          { ref },
          [ref],
        )) ?? []
      );
    }
    const out: CredentialRefUsage[] = [];
    const found = standalone.credentials.find((c) => c.ref === ref);
    if (found && found.refCount > 0) {
      out.push({
        credRef: ref,
        ownerType: 'host',
        ownerId: 'jp-tokyo-01',
        field: 'credRef',
        createdAt: found.createdAt,
      });
    }
    for (const [id, p] of Object.entries(standalone.settings.agent.providers)) {
      if (p.secretRef === ref) {
        out.push({
          credRef: ref,
          ownerType: 'settings.provider',
          ownerId: id,
          field: `agent.providers.${id}.secretRef`,
          createdAt: new Date().toISOString(),
        });
      }
    }
    return out;
  },

  async cleanupOrphans(): Promise<string[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<string[] | null>('VaultService.CleanupOrphans', {}, [])) ?? [];
    }
    const removed: string[] = [];
    standalone.credentials = standalone.credentials.filter((c) => {
      const used =
        c.refCount > 0 ||
        Object.values(standalone.settings.agent.providers).some((p) => p.secretRef === c.ref);
      if (!used) {
        removed.push(c.ref);
        return false;
      }
      return true;
    });
    return removed;
  },

  async importLegacy(dataDir = 'data'): Promise<LegacyImportReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<LegacyImportReport>(
        'VaultService.ImportLegacyFromDataDir',
        { dataDir },
        [dataDir],
      );
    }
    return { hostsImported: 2, credentialsImported: 0, credentialsLocked: 9, sanitizedHints: 1 };
  },

  async exportBackup(passphrase: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('VaultService.ExportEncryptedBackup', { passphrase }, [passphrase]);
    }
    return btoa(`RHK1-STANDALONE-BACKUP:${standalone.credentials.length}`);
  },
};

export const I18nApi = {
  async listLocales(): Promise<LocaleInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<LocaleInfo[] | null>('I18nService.ListLocales', {}, [])) ?? [];
    }
    return [
      { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
      { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
    ];
  },

  async getPack(locale: string): Promise<Record<string, string>> {
    if (detectRuntimeMode() !== 'standalone') {
      const pack =
        (await callBackend<Record<string, string> | null>('I18nService.GetCatalog', { locale }, [
          locale,
        ])) ?? {};
      registerExternalLocale(locale, pack);
      return pack;
    }
    return {};
  },

  async reloadExternal(): Promise<LocaleInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<LocaleInfo[] | null>('I18nService.ReloadExternalLocales', {}, [])) ?? []
      );
    }
    return I18nApi.listLocales();
  },

  async setLocale(locale: string): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<Settings>('I18nService.SetUILocale', { locale }, [locale]);
    }
    return applyStandalonePatch({
      caller: 'user',
      ops: [{ path: 'ui.locale', value: locale }],
    }).settings;
  },
};

export const LogsApi = {
  async list(category = 'all', query = '', limit = 100): Promise<LogEntry[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<LogEntry[] | null>(
          'LogService.ListLogs',
          { category, query, limit },
          [category, query, limit],
        )) ?? []
      );
    }
    return standalone.logs.filter((entry) => {
      if (category && category !== 'all' && entry.category !== category) return false;
      if (query && !`${entry.source} ${entry.message}`.toLowerCase().includes(query.toLowerCase())) {
        return false;
      }
      return true;
    });
  },

  publishLocal(
    category: LogEntry['category'],
    level: LogEntry['level'],
    source: string,
    message: string,
  ): void {
    const entry: LogEntry = {
      id: `log-${Date.now()}-${Math.random().toString(16).slice(2, 6)}`,
      timestamp: new Date().toISOString(),
      category,
      level,
      source,
      message: scrubStandalone(message),
    };
    standalone.logs = [...standalone.logs.slice(-199), entry];
    emitStandalone('logs:entry', entry);
  },

  subscribe(handler: (event: string, data: unknown) => void): () => void {
    const mode = detectRuntimeMode();
    if (mode === 'http') {
      const es = new EventSource(`${getHttpApiBase()}/api/events`);
      const events = ['logs:entry', 'settings:updated', 'settings:hitl_required', 'vault:updated', 'i18n:updated'];
      for (const ev of events) {
        es.addEventListener(ev, (e) => {
          try {
            handler(ev, JSON.parse((e as MessageEvent).data));
          } catch {
            handler(ev, (e as MessageEvent).data);
          }
        });
      }
      return () => es.close();
    }
    if (mode === 'wails') {
      const unsubs: Array<() => void> = [];
      void import('@wailsio/runtime').then((rt) => {
        for (const ev of ['logs:entry', 'settings:updated', 'settings:hitl_required', 'vault:updated', 'i18n:updated']) {
          const u = rt.Events.On(ev, (eventObj: { data: unknown }) => handler(ev, eventObj?.data));
          if (typeof u === 'function') unsubs.push(u);
        }
      });
      return () => {
        for (const u of unsubs) u();
      };
    }
    standalone.listeners.add(handler);
    return () => {
      standalone.listeners.delete(handler);
    };
  },
};
