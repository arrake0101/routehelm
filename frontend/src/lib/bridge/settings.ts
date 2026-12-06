import { ensureLocaleLoaded, persistLocaleHint, registerExternalLocale, type LocaleInfo } from '../i18n';
import { applyOpsToSettings, diffSettings, validateSettingsClient, type PatchOutcome, type PatchRequest, type Settings, type SetupInboxStatus, type ThemeImportResult, type ThemePreset, type ThemeSlice, type VerifyConnectorKeyInput, type VerifyConnectorKeyResult, type WCAGReport } from '../settings-schema';
import { adaptLegacyTheme, auditThemeWcag, BUILTIN_PRESETS, sanitizeThemeSlice } from '../theme';
import type { DataDirInfoDTO, LegacyImportReport, ManagedSingBoxInfo, MigrateDataDirResult } from '../flow-types';
import type { CredentialMeta, CredentialRefUsage, StoreCredentialInput } from './types';
import { detectRuntimeMode, callBackend, standalone, emitStandalone, applyStandalonePatch, LogsApi } from './shared';
import { ProxyApi, loadProxyStandalone } from './proxy';

function normalizeSetupInboxStatus(raw: SetupInboxStatus | null | undefined): SetupInboxStatus {
  const safeItems = Array.isArray(raw?.items)
    ? raw.items.map((it) => ({
        ...it,
        scopes: Array.isArray(it.scopes) ? it.scopes : [],
        missingScopes: Array.isArray(it.missingScopes) ? it.missingScopes : [],
        guideSteps: Array.isArray(it.guideSteps) ? it.guideSteps : [],
        guideStepsEn: Array.isArray(it.guideStepsEn) ? it.guideStepsEn : [],
        quickActions: Array.isArray(it.quickActions) ? it.quickActions : [],
      }))
    : [];
  const rawPanel = raw?.probePanel;
  return {
    llmReady: Boolean(raw?.llmReady),
    llmProvider: raw?.llmProvider ?? '',
    pendingCount: typeof raw?.pendingCount === 'number' ? raw.pendingCount : 0,
    expiredCount: typeof raw?.expiredCount === 'number' ? raw.expiredCount : 0,
    items: safeItems,
    probePanel: {
      configured: Boolean(rawPanel?.configured),
      activeBackend: rawPanel?.activeBackend ?? '',
      targetLabel: rawPanel?.targetLabel ?? '',
      endpoint: rawPanel?.endpoint ?? '',
      eligibleHosts: Array.isArray(rawPanel?.eligibleHosts) ? rawPanel.eligibleHosts : [],
      excludedHosts: Array.isArray(rawPanel?.excludedHosts) ? rawPanel.excludedHosts : [],
    },
  };
}

function normalizeVerifyConnectorKeyResult(
  raw: VerifyConnectorKeyResult | null | undefined,
): VerifyConnectorKeyResult {
  return {
    ok: Boolean(raw?.ok),
    outcome: raw?.outcome ?? 'error',
    message: raw?.message ?? '',
    messageEn: raw?.messageEn,
    strippedPrefix: Boolean(raw?.strippedPrefix),
    connectorId: raw?.connectorId,
    accountLabel: raw?.accountLabel,
    prevAccountLabel: raw?.prevAccountLabel,
    keyVersion: raw?.keyVersion,
    expiresOn: raw?.expiresOn,
    scopeChecks: Array.isArray(raw?.scopeChecks) ? raw.scopeChecks : [],
    canRetryViaLocalProxy: Boolean(raw?.canRetryViaLocalProxy),
    localProxyListen: raw?.localProxyListen,
    inbox: raw?.inbox ? normalizeSetupInboxStatus(raw.inbox) : undefined,
  };
}

export const SettingsApi = {
  async get(): Promise<Settings> {
    const out =
      detectRuntimeMode() !== 'standalone'
        ? await callBackend<Settings>('SettingsService.GetSettings', {}, [])
        : (JSON.parse(JSON.stringify(standalone.settings)) as Settings);
    persistLocaleHint(out?.ui?.locale);
    await ensureLocaleLoaded(out?.ui?.locale);
    return out;
  },

  async patch(req: PatchRequest): Promise<PatchOutcome> {
    const out =
      detectRuntimeMode() !== 'standalone'
        ? await callBackend<PatchOutcome>('SettingsService.Patch', req, [req])
        : applyStandalonePatch(req);
    if (!req.previewOnly && out?.applied !== false) {
      persistLocaleHint(out?.settings?.ui?.locale);
    }
    await ensureLocaleLoaded(out?.settings?.ui?.locale);
    return out;
  },

  async saveRawJson(raw: string, caller: 'user' | 'agent' = 'user', approvalToken = ''): Promise<PatchOutcome> {
    if (detectRuntimeMode() !== 'standalone') {
      const out = await callBackend<PatchOutcome>(
        'SettingsService.SaveRawJSON',
        { raw, caller, approvalToken },
        [raw, caller, approvalToken],
      );
      if (out?.applied) persistLocaleHint(out?.settings?.ui?.locale);
      await ensureLocaleLoaded(out?.settings?.ui?.locale);
      return out;
    }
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
    if (detectRuntimeMode() !== 'standalone') {
      const next = await callBackend<Settings>('SettingsService.ApprovePatch', { token }, [token]);
      persistLocaleHint(next?.ui?.locale);
      await ensureLocaleLoaded(next?.ui?.locale);
      return next;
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
    persistLocaleHint(check.settings.ui.locale);
    await ensureLocaleLoaded(check.settings.ui.locale);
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
      const prev = await callBackend<Settings>('SettingsService.UndoLast', {}, []);
      persistLocaleHint(prev?.ui?.locale);
      await ensureLocaleLoaded(prev?.ui?.locale);
      return prev;
    }
    const prev = standalone.undoStack.pop();
    if (!prev) throw new Error('Nothing to undo');
    standalone.settings = prev;
    persistLocaleHint(prev.ui.locale);
    await ensureLocaleLoaded(prev.ui.locale);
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

  async getDataDirInfo(): Promise<DataDirInfoDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<DataDirInfoDTO>('SettingsService.GetDataDirInfo', {}, []);
    }
    return { ...standalone.dataDirInfo };
  },

  async confirmDataDir(targetDir: string): Promise<DataDirInfoDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<DataDirInfoDTO>(
        'SettingsService.ConfirmDataDir',
        { targetDir },
        [targetDir],
      );
    }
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
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<MigrateDataDirResult>(
        'SettingsService.MigrateDataDir',
        { targetDir },
        [targetDir],
      );
    }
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

  async importLegacyDataDir(legacyDir = ''): Promise<LegacyImportReport> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<LegacyImportReport>(
        'SettingsService.ImportLegacyDataDir',
        { legacyDir },
        [legacyDir],
      );
      return {
        ...raw,
        warnings: Array.isArray(raw.warnings) ? raw.warnings : [],
      };
    }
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
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('SettingsService.OpenDataDir', {}, []);
    }
    return standalone.dataDirInfo.dataDir;
  },

  async getManagedSingBoxStatus(): Promise<ManagedSingBoxInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ManagedSingBoxInfo>('SettingsService.GetManagedSingBoxStatus', {}, []);
    }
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

  async downloadManagedSingBox(version = ''): Promise<ManagedSingBoxInfo> {
    const st = await ProxyApi.downloadKernel({ version });
    const info: ManagedSingBoxInfo = {
      installed: st.kernelInstalled,
      path: st.kernelPath,
      expectedPath: st.kernelPath || standalone.singBoxInfo.expectedPath,
      source: st.kernelSource || 'managed',
      version: st.kernelVersion || version.trim(),
    };
    if (detectRuntimeMode() === 'standalone') {
      standalone.singBoxInfo = { ...info };
    }
    return info;
  },

  async getSetupInboxStatus(): Promise<SetupInboxStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<SetupInboxStatus>(
        'SettingsService.GetSetupInboxStatus',
        {},
        [],
      );
      return normalizeSetupInboxStatus(raw);
    }
    const { buildStandaloneSetupInbox } = await import('./setup-helpers');
    return buildStandaloneSetupInbox();
  },

  async refreshConnectorHealth(force = true): Promise<SetupInboxStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<SetupInboxStatus>(
        'SettingsService.RefreshConnectorHealth',
        { force },
        [force],
      );
      return normalizeSetupInboxStatus(raw);
    }
    const { standaloneRefreshConnectorHealth } = await import('./setup-helpers');
    return standaloneRefreshConnectorHealth();
  },

  async verifyAndSaveConnectorKey(
    input: VerifyConnectorKeyInput,
  ): Promise<VerifyConnectorKeyResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<VerifyConnectorKeyResult>(
        'SettingsService.VerifyAndSaveConnectorKey',
        input,
        [input],
      );
      return normalizeVerifyConnectorKeyResult(raw);
    }
    const { standaloneVerifyAndSaveConnectorKey } = await import('./setup-helpers');
    return standaloneVerifyAndSaveConnectorKey(input);
  },

  async clearConnectorKey(id: string, sessionId = ''): Promise<SetupInboxStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      const cleanSid = (sessionId || '').trim();
      const raw = await callBackend<SetupInboxStatus>(
        'SettingsService.ClearConnectorKey',
        cleanSid ? { id, sessionId: cleanSid } : { id },
        [id, cleanSid],
      );
      return normalizeSetupInboxStatus(raw);
    }
    const { standaloneClearConnectorKey } = await import('./setup-helpers');
    return standaloneClearConnectorKey(id, sessionId);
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
    return {
      hostsImported: 2,
      credentialsImported: 0,
      credentialsLocked: 9,
      sanitizedHints: 1,
      warnings: [],
    };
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
    return ensureLocaleLoaded(locale);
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
    await ensureLocaleLoaded(locale);
    if (detectRuntimeMode() !== 'standalone') {
      const next = await callBackend<Settings>('I18nService.SetUILocale', { locale }, [locale]);
      persistLocaleHint(next?.ui?.locale || locale);
      await ensureLocaleLoaded(next?.ui?.locale);
      return next;
    }
    const next = applyStandalonePatch({
      caller: 'user',
      ops: [{ path: 'ui.locale', value: locale }],
    }).settings;
    persistLocaleHint(next?.ui?.locale || locale);
    return next;
  },
};
