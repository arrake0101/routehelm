import { ensureLocaleLoaded, persistLocaleHint, registerExternalLocale, type LocaleInfo } from '../i18n';
import { applyOpsToSettings, diffSettings, validateSettingsClient, type ConnectorConfig, type PatchOutcome, type PatchRequest, type Settings, type SetupInboxStatus, type ThemeImportResult, type ThemePreset, type ThemeSlice, type VerifyConnectorKeyInput, type VerifyConnectorKeyResult, type WCAGReport } from '../settings-schema';
import { adaptLegacyTheme, auditThemeWcag, BUILTIN_PRESETS, sanitizeThemeSlice } from '../theme';
import type { DataDirInfoDTO, LegacyImportReport, ManagedSingBoxInfo, MigrateDataDirResult } from '../flow-types';
import type { CredentialMeta, CredentialRefUsage, StoreCredentialInput, UpsertConnectorInput } from './types';
import { detectRuntimeMode, callBackend, standalone, emitStandalone, applyStandalonePatch, LogsApi } from './shared';
import { STANDALONE_BUILTIN_CONNECTORS, buildStandaloneSetupInbox, normalizeSetupInboxStatus, normalizeVerifyConnectorKeyResult, validateStandaloneConnectorSecretFormat, recordStandaloneSetupAudit } from './setup-helpers';
import { ProxyApi, loadProxyStandalone } from './proxy';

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
    const now = new Date().toISOString();
    for (const [id, ov] of standalone.setupConnectorOverrides.entries()) {
      if (ov.status === 'ready' || ov.status === 'partial') {
        standalone.setupConnectorOverrides.set(id, { ...ov, lastVerifiedAt: now });
      }
    }
    const inbox = buildStandaloneSetupInbox();
    emitStandalone('setup:updated', inbox);
    return inbox;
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

    const id = (input.id || '').trim().toLowerCase();
    let cleaned = (input.secret || '').replace(/[\r\n]+/g, '').trim();
    let strippedPrefix = false;
    if (/^(bearer|token)\s+/i.test(cleaned)) {
      cleaned = cleaned.replace(/^(bearer|token)\s+/i, '').trim();
      strippedPrefix = true;
    }

    // E1: Local format check (zero network calls)
    const fmtErr = validateStandaloneConnectorSecretFormat(id, cleaned);
    if (fmtErr) {
      return {
        ok: false,
        outcome: 'format_error',
        message: fmtErr.zh,
        messageEn: fmtErr.en,
        strippedPrefix,
        connectorId: id,
      };
    }

    const existing = standalone.setupConnectorOverrides.get(id);
    // E6: Unchanged dedup + read-only health recheck
    if (existing && existing.status === 'ready' && existing.keyFingerprint === cleaned) {
      const now = new Date().toISOString();
      standalone.setupConnectorOverrides.set(id, { ...existing, lastVerifiedAt: now });
      const inbox = buildStandaloneSetupInbox();
      return {
        ok: true,
        outcome: 'unchanged',
        message: '与当前正在使用的密钥一致，已跳过重复写盘并完成只读健康复检。',
        messageEn: 'Matches current active key. Skipped duplicate write and passed read-only health recheck.',
        strippedPrefix,
        connectorId: id,
        accountLabel: existing.accountLabel,
        keyVersion: existing.keyVersion,
        inbox,
      };
    }

    // E4: Direct network timeout -> offer retry via local proxy
    if (cleaned.includes('timeout') && !input.useLocalProxy) {
      const { standaloneProxyApi } = await loadProxyStandalone();
      const proxySt = await standaloneProxyApi.getStatus();
      const listen = proxySt.mixedListen || `127.0.0.1:${proxySt.mixedPort || 7897}`;
      return {
        ok: false,
        outcome: 'network_timeout',
        message: '直连目标 API 超时（并非密钥错误），原配置保持不变。',
        messageEn: 'Direct connection timed out (not a bad key). Existing configuration preserved.',
        strippedPrefix,
        connectorId: id,
        canRetryViaLocalProxy: Boolean(proxySt.running),
        localProxyListen: listen,
      };
    }

    // E2: Auth failure (HTTP 401/403) -> preserve old Vault key untouched
    if (cleaned.includes('invalid') || cleaned.includes('401')) {
      return {
        ok: false,
        outcome: 'auth_failed',
        message: '服务端返回 HTTP 401 鉴权失败，原有有效密钥已完好保留。',
        messageEn: 'Server rejected the key (HTTP 401). Previous valid key was preserved untouched.',
        strippedPrefix,
        connectorId: id,
        keyVersion: existing?.keyVersion ?? 0,
      };
    }

    // E3: Cloudflare partial scopes check
    if (id === 'cloudflare' && cleaned.includes('partial') && !input.acceptPartialScopes) {
      return {
        ok: false,
        outcome: 'partial_scopes',
        message: 'Cloudflare Token 有效，但缺少 Workers/D1 权限。可先按域名权限保存或补全后重试。',
        messageEn: 'Cloudflare Token is valid, but missing Workers/D1 scopes. Save partial scopes or add permissions.',
        strippedPrefix,
        connectorId: id,
        accountLabel: 'ops@example-ops.com',
        scopeChecks: [
          {
            scope: 'tokens:verify',
            label: '/user/tokens/verify',
            ok: true,
            required: true,
            detail: '令牌有效未过期',
            detailEn: 'Token active and valid',
          },
          {
            scope: 'zone:dns',
            label: 'Zone / DNS',
            ok: true,
            required: false,
            detail: '已授权域名解析管理',
            detailEn: 'Authorized for DNS zone management',
          },
          {
            scope: 'account:workers',
            label: 'Account / Workers & D1',
            ok: false,
            required: false,
            detail: '未授权（暂无法一键部署 Workers 探针面板）',
            detailEn: 'Missing (cannot deploy Workers Probe Panel yet)',
          },
        ],
      };
    }

    // E5: Cross-account conflict detection during rotation
    const newAcct = cleaned.includes('other_acct')
      ? id === 'cloudflare'
        ? 'work@other-domain.net'
        : id === 'webshare'
          ? 'team_b@webshare'
          : 'alt_account@narwhal'
      : existing?.accountLabel ||
        (id === 'cloudflare'
          ? 'ops@example-ops.com'
          : id === 'webshare'
            ? 'demo@webshare'
            : 'user_demo@narwhal');

    if (
      existing &&
      existing.accountLabel &&
      existing.accountLabel !== newAcct &&
      !input.confirmAccountSwitch &&
      !input.saveAsNew
    ) {
      return {
        ok: false,
        outcome: 'account_conflict',
        message: `检测到跨账号变更（${existing.accountLabel} -> ${newAcct}），请确认覆盖或另存为独立连接器。`,
        messageEn: `Account mismatch detected (${existing.accountLabel} -> ${newAcct}). Confirm overwrite or save as independent connector.`,
        strippedPrefix,
        connectorId: id,
        prevAccountLabel: existing.accountLabel,
        accountLabel: newAcct,
      };
    }

    const now = new Date().toISOString();
    if (input.saveAsNew) {
      const bp = STANDALONE_BUILTIN_CONNECTORS.find((b) => b.id === id);
      let suffix = 2;
      while (standalone.setupExtraConnectors.some((e) => e.id === `${id}-${suffix}`)) {
        suffix += 1;
      }
      const newId = `${id}-${suffix}`;
      standalone.setupExtraConnectors.push({
        id: newId,
        kind: 'connector',
        builtin: false,
        name: `${bp?.name || id} #${suffix}`,
        category: bp?.category,
        baseUrl: bp?.baseUrl || '',
        status: 'ready',
        accountLabel: newAcct,
        scopes: bp?.id === 'cloudflare' ? ['zone:dns', 'account:workers'] : ['api:read'],
        missingScopes: [],
        lastVerifiedAt: now,
        keyVersion: 1,
        desc: bp?.desc || '',
        descEn: bp?.descEn || '',
        quickActions: bp?.quickActions || [],
      });
      const inbox = buildStandaloneSetupInbox();
      emitStandalone('setup:updated', inbox);
      const summary = `已保留原账号，并将新账号独立封存为 ${newId}。`;
      const summaryEn = `Original account preserved. Saved new account as independent connector ${newId}.`;
      recordStandaloneSetupAudit(
        input.sessionId,
        id,
        'completed',
        'saved_as_new',
        summary,
        summaryEn,
        inbox,
      );
      return {
        ok: true,
        outcome: 'saved_as_new',
        message: summary,
        messageEn: summaryEn,
        strippedPrefix,
        connectorId: newId,
        accountLabel: newAcct,
        keyVersion: 1,
        inbox,
      };
    }

    const isPartial = id === 'cloudflare' && cleaned.includes('partial');
    const nextVersion = (existing?.keyVersion ?? 0) + 1;
    standalone.setupConnectorOverrides.set(id, {
      status: isPartial ? 'partial' : 'ready',
      accountLabel: newAcct,
      keyFingerprint: cleaned,
      keyVersion: nextVersion,
      scopes: isPartial
        ? ['tokens:verify', 'zone:dns']
        : id === 'cloudflare'
          ? ['tokens:verify', 'zone:dns', 'account:workers']
          : id === 'webshare'
            ? ['proxy:list', 'proxy:config']
            : ['vps:list', 'nat:ports', 'billing:read'],
      missingScopes: isPartial ? ['account:workers'] : [],
      lastVerifiedAt: now,
    });
    const inbox = buildStandaloneSetupInbox();
    emitStandalone('setup:updated', inbox);
    const savedMsg = isPartial
      ? '已按现有域名权限原子保存至凭据保险箱，稍后可随时补全 Workers 权限。'
      : '只读验通成功，密钥已原子写入凭据保险箱。';
    const savedMsgEn = isPartial
      ? 'Saved with current DNS scopes to Vault. You can add Workers scopes anytime.'
      : 'Verified via read-only check and saved atomically to Vault.';
    recordStandaloneSetupAudit(
      input.sessionId,
      id,
      'completed',
      isPartial ? 'saved_partial' : 'saved',
      savedMsg,
      savedMsgEn,
      inbox,
    );
    return {
      ok: true,
      outcome: isPartial ? 'saved_partial' : 'saved',
      message: savedMsg,
      messageEn: savedMsgEn,
      strippedPrefix,
      connectorId: id,
      accountLabel: newAcct,
      keyVersion: nextVersion,
      inbox,
    };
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
    const cleanId = (id || '').trim().toLowerCase();
    if (STANDALONE_BUILTIN_CONNECTORS.some((b) => b.id === cleanId)) {
      standalone.setupConnectorOverrides.set(cleanId, {
        status: 'unconfigured',
        accountLabel: '',
        keyFingerprint: '',
        keyVersion: 0,
        scopes: [],
        missingScopes: [],
      });
    } else {
      standalone.setupExtraConnectors = standalone.setupExtraConnectors.filter((e) => e.id !== cleanId);
    }
    const inbox = buildStandaloneSetupInbox();
    emitStandalone('setup:updated', inbox);
    if (sessionId && sessionId.trim()) {
      recordStandaloneSetupAudit(
        sessionId,
        cleanId,
        'cleared',
        'cleared',
        `已清除 ${cleanId} 的本地密钥，原有主机与生效代理不受影响。`,
        `Cleared local key for ${cleanId}. Existing hosts and active proxy are unaffected.`,
        inbox,
      );
    }
    return inbox;
  },
};

export const ConnectorsApi = {
  async list(): Promise<ConnectorConfig[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<ConnectorConfig[] | null>('SettingsService.ListConnectors', {}, [])) ?? []
      );
    }
    return JSON.parse(JSON.stringify(standalone.settings.connectors ?? [])) as ConnectorConfig[];
  },

  async upsert(input: UpsertConnectorInput): Promise<ConnectorConfig> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ConnectorConfig>('SettingsService.UpsertConnector', input, [input]);
    }
    const cleanName = input.name.trim();
    const cleanBaseUrl = input.baseUrl.trim();
    if (!cleanName) throw new Error('Connector name is required');
    if (!/^https?:\/\/.+/.test(cleanBaseUrl)) throw new Error('Connector baseUrl must be http:// or https://');
    const hosts = (input.allowedHosts ?? []).map((h) => h.trim().toLowerCase()).filter(Boolean);
    if (hosts.length === 0) throw new Error('At least one allowedHost is required');

    const list = standalone.settings.connectors ?? [];
    const slug =
      (input.id || cleanName)
        .toLowerCase()
        .replace(/[^a-z0-9-]+/g, '-')
        .replace(/^-|-$/g, '') || `conn-${Date.now().toString(36)}`;
    const existingIdx = list.findIndex((c) => c.id === slug);
    const existing = existingIdx >= 0 ? list[existingIdx] : null;

    let nextSecretRef = existing?.secretRef ?? '';
    let vaultMutated = false;
    if (input.secret && input.secret.trim()) {
      const keySuffix = /\bapi$/i.test(cleanName) ? 'Key' : 'API Key';
      const meta = await VaultApi.create({
        scope: 'connector',
        label: `${cleanName} ${keySuffix}`,
        kind: 'connector_secret',
        secret: input.secret.trim(),
      });
      nextSecretRef = meta.ref;
      vaultMutated = true;
    } else if (input.secretMode === 'existing' && input.secretRef?.trim()) {
      nextSecretRef = input.secretRef.trim();
    } else if (input.secretMode === 'none') {
      nextSecretRef = '';
    }

    const now = new Date().toISOString();
    const saved: ConnectorConfig = {
      id: slug,
      name: cleanName,
      baseUrl: cleanBaseUrl,
      allowedHosts: hosts,
      authType: input.authType || 'bearer',
      authDescription: input.authDescription?.trim() || undefined,
      defaultHeaders: input.defaultHeaders,
      secretRef: nextSecretRef || undefined,
      secretPaths: input.secretPaths?.length ? input.secretPaths : undefined,
      docUrl: input.docUrl !== undefined ? input.docUrl.trim() || undefined : existing?.docUrl,
      playbookSkill:
        input.playbookSkill !== undefined
          ? input.playbookSkill.trim() || undefined
          : existing?.playbookSkill,
      endpoints:
        input.endpoints !== undefined
          ? input.endpoints && input.endpoints.length > 0
            ? input.endpoints
            : undefined
          : existing?.endpoints,
      enabled: input.enabled,
      notes: input.notes?.trim() || undefined,
      createdAt: existing?.createdAt || now,
      updatedAt: now,
    };

    const nextList = [...list];
    if (existingIdx >= 0) nextList[existingIdx] = saved;
    else nextList.push(saved);
    standalone.settings = { ...standalone.settings, connectors: nextList };
    if (vaultMutated) {
      emitStandalone('vault:updated', { connectorId: saved.id, secretRef: saved.secretRef });
    }
    emitStandalone('settings:updated', JSON.parse(JSON.stringify(standalone.settings)));
    return JSON.parse(JSON.stringify(saved)) as ConnectorConfig;
  },

  async setEnabled(id: string, enabled: boolean): Promise<ConnectorConfig> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ConnectorConfig>(
        'SettingsService.SetConnectorEnabled',
        { id, enabled },
        [id, enabled],
      );
    }
    const list = standalone.settings.connectors ?? [];
    const idx = list.findIndex((c) => c.id === id);
    if (idx < 0) throw new Error(`Connector not found: ${id}`);
    const next: ConnectorConfig = {
      ...list[idx],
      enabled,
      updatedAt: new Date().toISOString(),
    };
    const nextList = [...list];
    nextList[idx] = next;
    standalone.settings = { ...standalone.settings, connectors: nextList };
    emitStandalone('settings:updated', JSON.parse(JSON.stringify(standalone.settings)));
    return JSON.parse(JSON.stringify(next)) as ConnectorConfig;
  },

  async delete(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SettingsService.DeleteConnector', { id }, [id]);
      return;
    }
    const list = standalone.settings.connectors ?? [];
    const target = list.find((c) => c.id === id);
    standalone.settings = {
      ...standalone.settings,
      connectors: list.filter((c) => c.id !== id),
    };
    if (target?.secretRef) {
      standalone.credentials = standalone.credentials.filter((c) => c.ref !== target.secretRef);
      emitStandalone('vault:updated', { deletedConnector: id });
    }
    emitStandalone('settings:updated', JSON.parse(JSON.stringify(standalone.settings)));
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
