import { ensureLocaleLoaded, persistLocaleHint, registerExternalLocale, type LocaleInfo } from '../i18n';
import type {
  PatchOutcome,
  PatchRequest,
  Settings,
  SetupInboxStatus,
  ThemeImportResult,
  ThemePreset,
  ThemeSlice,
  VerifyConnectorKeyInput,
  VerifyConnectorKeyResult,
  WCAGReport,
} from '../settings-schema';
import type { DataDirInfoDTO, LegacyImportReport, ManagedSingBoxInfo, MigrateDataDirResult } from '../flow-types';
import type { CredentialMeta, CredentialRefUsage, StoreCredentialInput } from './types';
import { detectRuntimeMode, callBackend } from './shared';
import { ProxyApi } from './proxy';

const loadStandalone = () => import('../standalone/settings-standalone');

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
        : await (await loadStandalone()).standaloneSettingsApi.get();
    persistLocaleHint(out?.ui?.locale);
    await ensureLocaleLoaded(out?.ui?.locale);
    return out;
  },

  async patch(req: PatchRequest): Promise<PatchOutcome> {
    const out =
      detectRuntimeMode() !== 'standalone'
        ? await callBackend<PatchOutcome>('SettingsService.Patch', req, [req])
        : await (await loadStandalone()).standaloneSettingsApi.patch(req);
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
    return (await loadStandalone()).standaloneSettingsApi.saveRawJson(raw, caller, approvalToken);
  },

  async approvePatch(token: string): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      const next = await callBackend<Settings>('SettingsService.ApprovePatch', { token }, [token]);
      persistLocaleHint(next?.ui?.locale);
      await ensureLocaleLoaded(next?.ui?.locale);
      return next;
    }
    return (await loadStandalone()).standaloneSettingsApi.approvePatch(token);
  },

  async rejectPatch(token: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('SettingsService.RejectPatch', { token }, [token]);
      return;
    }
    return (await loadStandalone()).standaloneSettingsApi.rejectPatch(token);
  },

  async undoLast(): Promise<Settings> {
    if (detectRuntimeMode() !== 'standalone') {
      const prev = await callBackend<Settings>('SettingsService.UndoLast', {}, []);
      persistLocaleHint(prev?.ui?.locale);
      await ensureLocaleLoaded(prev?.ui?.locale);
      return prev;
    }
    return (await loadStandalone()).standaloneSettingsApi.undoLast();
  },

  async getThemePresets(): Promise<ThemePreset[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<ThemePreset[] | null>('SettingsService.GetThemePresets', {}, [])) ?? [];
    }
    return (await loadStandalone()).standaloneSettingsApi.getThemePresets();
  },

  async exportThemeSlice(): Promise<ThemeSlice> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ThemeSlice>('SettingsService.ExportThemeSlice', {}, []);
    }
    return (await loadStandalone()).standaloneSettingsApi.exportThemeSlice();
  },

  async importThemeSlice(rawJson: string): Promise<ThemeImportResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ThemeImportResult>(
        'SettingsService.ImportThemeSlice',
        { rawJson },
        [rawJson],
      );
    }
    return (await loadStandalone()).standaloneSettingsApi.importThemeSlice(rawJson);
  },

  async auditThemeWcag(tokens?: Record<string, string>): Promise<WCAGReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<WCAGReport>(
        'SettingsService.AuditThemeWCAG',
        { tokens: tokens ?? {} },
        [tokens ?? {}],
      );
    }
    return (await loadStandalone()).standaloneSettingsApi.auditThemeWcag();
  },

  async getDataDirInfo(): Promise<DataDirInfoDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<DataDirInfoDTO>('SettingsService.GetDataDirInfo', {}, []);
    }
    return (await loadStandalone()).standaloneSettingsApi.getDataDirInfo();
  },

  async confirmDataDir(targetDir: string): Promise<DataDirInfoDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<DataDirInfoDTO>(
        'SettingsService.ConfirmDataDir',
        { targetDir },
        [targetDir],
      );
    }
    return (await loadStandalone()).standaloneSettingsApi.confirmDataDir(targetDir);
  },

  async migrateDataDir(targetDir: string): Promise<MigrateDataDirResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<MigrateDataDirResult>(
        'SettingsService.MigrateDataDir',
        { targetDir },
        [targetDir],
      );
    }
    return (await loadStandalone()).standaloneSettingsApi.migrateDataDir(targetDir);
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
    return (await loadStandalone()).standaloneSettingsApi.importLegacyDataDir();
  },

  async openDataDir(): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('SettingsService.OpenDataDir', {}, []);
    }
    return (await loadStandalone()).standaloneSettingsApi.openDataDir();
  },

  async getManagedSingBoxStatus(): Promise<ManagedSingBoxInfo> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ManagedSingBoxInfo>('SettingsService.GetManagedSingBoxStatus', {}, []);
    }
    return (await loadStandalone()).standaloneSettingsApi.getManagedSingBoxStatus();
  },

  async downloadManagedSingBox(version = ''): Promise<ManagedSingBoxInfo> {
    const st = await ProxyApi.downloadKernel({ version });
    const info: ManagedSingBoxInfo = {
      installed: st.kernelInstalled,
      path: st.kernelPath,
      expectedPath: st.kernelPath || '~/RouteHelm/workspace/bin/sing-box',
      source: st.kernelSource || 'managed',
      version: st.kernelVersion || version.trim(),
    };
    if (detectRuntimeMode() === 'standalone') {
      (await loadStandalone()).standaloneSettingsApi.setManagedSingBoxInfo(info);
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
    return (await loadStandalone()).standaloneVaultApi.list(kindFilter);
  },

  async create(input: StoreCredentialInput): Promise<CredentialMeta> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<CredentialMeta>('VaultService.StoreCredential', input, [input]);
    }
    return (await loadStandalone()).standaloneVaultApi.create(input);
  },

  async rotate(ref: string, input: StoreCredentialInput): Promise<CredentialMeta> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<CredentialMeta>(
        'VaultService.RotateCredential',
        { ref, input },
        [ref, input],
      );
    }
    return (await loadStandalone()).standaloneVaultApi.rotate(ref, input);
  },

  async delete(ref: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('VaultService.DeleteCredential', { ref }, [ref]);
      return;
    }
    return (await loadStandalone()).standaloneVaultApi.delete(ref);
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
    return (await loadStandalone()).standaloneVaultApi.refs(ref);
  },

  async cleanupOrphans(): Promise<string[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<string[] | null>('VaultService.CleanupOrphans', {}, [])) ?? [];
    }
    return (await loadStandalone()).standaloneVaultApi.cleanupOrphans();
  },

  async importLegacy(dataDir = 'data'): Promise<LegacyImportReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<LegacyImportReport>(
        'VaultService.ImportLegacyFromDataDir',
        { dataDir },
        [dataDir],
      );
    }
    return (await loadStandalone()).standaloneVaultApi.importLegacy();
  },

  async exportBackup(passphrase: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('VaultService.ExportEncryptedBackup', { passphrase }, [passphrase]);
    }
    return (await loadStandalone()).standaloneVaultApi.exportBackup();
  },
};

export const I18nApi = {
  async listLocales(): Promise<LocaleInfo[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<LocaleInfo[] | null>('I18nService.ListLocales', {}, [])) ?? [];
    }
    return (await loadStandalone()).standaloneI18nApi.listLocales();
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
    return (await loadStandalone()).standaloneI18nApi.setLocale(locale);
  },
};
