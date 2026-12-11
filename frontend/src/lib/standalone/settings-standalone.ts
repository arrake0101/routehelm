import { ensureLocaleLoaded, persistLocaleHint, type LocaleInfo } from '../i18n';
import {
  applyOpsToSettings,
  diffSettings,
  validateSettingsClient,
  type PatchOutcome,
  type PatchRequest,
  type Settings,
  type ThemeImportResult,
  type ThemePreset,
  type ThemeSlice,
  type WCAGReport,
} from '../settings-schema';
import { adaptLegacyTheme, auditThemeWcag, BUILTIN_PRESETS, sanitizeThemeSlice } from '../theme';
import type { DataDirInfoDTO, LegacyImportReport, ManagedSingBoxInfo, MigrateDataDirResult } from '../flow-types';
import type { CredentialMeta, CredentialRefUsage, StoreCredentialInput } from '../bridge/types';
import { emitStandalone, LogsApi } from '../bridge/shared';
import { applyStandalonePatch, standalone } from '../standalone-bridge-state';
import { loadProxyStandalone } from '../bridge/proxy';

export const standaloneSettingsApi = {
  async get(): Promise<Settings> {
    return JSON.parse(JSON.stringify(standalone.settings)) as Settings;
  },

  async patch(req: PatchRequest): Promise<PatchOutcome> {
    return applyStandalonePatch(req);
  },

  async saveRawJson(raw: string, caller: 'user' | 'agent' = 'user', approvalToken = ''): Promise<PatchOutcome> {
    const parsed = JSON.parse(raw) as unknown;
    const check = validateSettingsClient(parsed);
    if (!check.valid || !check.settings) {
      throw new Error(check.errors.join('; '));
    }
    const { ops } = diffSettings(standalone.settings, check.settings);
    if (ops.length === 0) {
      await ensureLocaleLoaded(standalone.settings.ui.locale);
      return { applied: false, settings: standalone.settings, diffs: [] };
    }
    const out = applyStandalonePatch({ caller, ops, approvalToken });
    if (out?.applied) persistLocaleHint(out?.settings?.ui?.locale);
    await ensureLocaleLoaded(out?.settings?.ui?.locale);
    return out;
  },

  async approvePatch(token: string): Promise<Settings> {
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
    persistLocaleHint(check.settings.ui.locale);
    await ensureLocaleLoaded(check.settings.ui.locale);
    emitStandalone('settings:updated', check.settings);
    return check.settings;
  },

  async rejectPatch(token: string): Promise<void> {
    standalone.pendingHITL.delete(token);
  },

  async undoLast(): Promise<Settings> {
    const prev = standalone.undoStack.pop();
    if (!prev) throw new Error('Nothing to undo');
    standalone.settings = prev;
    persistLocaleHint(prev.ui.locale);
    await ensureLocaleLoaded(prev.ui.locale);
    emitStandalone('settings:updated', prev);
    return prev;
  },

  async getThemePresets(): Promise<ThemePreset[]> {
    return BUILTIN_PRESETS;
  },

  async exportThemeSlice(): Promise<ThemeSlice> {
    return sanitizeThemeSlice(standalone.settings);
  },

  async importThemeSlice(rawJson: string): Promise<ThemeImportResult> {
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

  async auditThemeWcag(): Promise<WCAGReport> {
    return auditThemeWcag(standalone.settings.appearance);
  },

  async getDataDirInfo(): Promise<DataDirInfoDTO> {
    return { ...standalone.dataDirInfo };
  },

  async confirmDataDir(targetDir: string): Promise<DataDirInfoDTO> {
    const clean = targetDir.trim() || standalone.dataDirInfo.dataDir;
    standalone.dataDirInfo = {
      ...standalone.dataDirInfo,
      dataDir: clean,
      flowsDir: `${clean}/flows`,
      skillsDir: `${clean}/skills`,
      workspaceBinDir: `${clean}/workspace/bin`,
      workspaceRunsDir: `${clean}/workspace/runs`,
      needsConfirm: false,
    };
    return { ...standalone.dataDirInfo };
  },

  async migrateDataDir(targetDir: string): Promise<MigrateDataDirResult> {
    const sourceDir = standalone.dataDirInfo.dataDir;
    const clean = targetDir.trim() || sourceDir;
    standalone.dataDirInfo = {
      ...standalone.dataDirInfo,
      dataDir: clean,
      flowsDir: `${clean}/flows`,
      skillsDir: `${clean}/skills`,
      workspaceBinDir: `${clean}/workspace/bin`,
      workspaceRunsDir: `${clean}/workspace/runs`,
      needsConfirm: false,
    };
    return {
      sourceDir,
      targetDir: clean,
      bootstrapPath: standalone.dataDirInfo.bootstrapPath || '~/AppData/Roaming/RouteHelm/bootstrap.json',
      filesCopied: 8,
      bytesCopied: 65536,
      restartNeeded: true,
    };
  },

  async importLegacyDataDir(): Promise<LegacyImportReport> {
    standalone.dataDirInfo = { ...standalone.dataDirInfo, legacyDetected: false };
    return {
      hostsImported: 0,
      credentialsImported: 0,
      credentialsLocked: 0,
      sanitizedHints: 0,
      warnings: [],
    };
  },

  async openDataDir(): Promise<string> {
    return standalone.dataDirInfo.dataDir;
  },

  async getManagedSingBoxStatus(): Promise<ManagedSingBoxInfo> {
    const { standaloneProxyApi } = await loadProxyStandalone();
    const st = await standaloneProxyApi.getStatus();
    standalone.singBoxInfo = {
      ...standalone.singBoxInfo,
      installed: st.kernelInstalled,
      source: st.kernelSource || 'missing',
      version: st.kernelVersion || '',
      path: st.kernelPath || '',
      expectedPath: st.kernelPath || standalone.singBoxInfo.expectedPath,
    };
    return { ...standalone.singBoxInfo };
  },

  setManagedSingBoxInfo(info: ManagedSingBoxInfo): void {
    standalone.singBoxInfo = { ...info };
  },
};

export const standaloneVaultApi = {
  async list(kindFilter = ''): Promise<CredentialMeta[]> {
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

  async importLegacy(): Promise<LegacyImportReport> {
    return {
      hostsImported: 2,
      credentialsImported: 0,
      credentialsLocked: 9,
      sanitizedHints: 1,
      warnings: [],
    };
  },

  async exportBackup(): Promise<string> {
    return btoa(`RHK1-STANDALONE-BACKUP:${standalone.credentials.length}`);
  },
};

export const standaloneI18nApi = {
  async listLocales(): Promise<LocaleInfo[]> {
    return [
      { code: 'zh-CN', name: '简体中文', builtIn: true, coverage: 100, valid: true },
      { code: 'en-US', name: 'English', builtIn: true, coverage: 100, valid: true },
    ];
  },

  async setLocale(locale: string): Promise<Settings> {
    const next = applyStandalonePatch({
      caller: 'user',
      ops: [{ path: 'ui.locale', value: locale }],
    }).settings;
    persistLocaleHint(next?.ui?.locale || locale);
    return next;
  },
};
