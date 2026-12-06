import type { ConnectorConfig } from '../settings-schema';
import type { UpsertConnectorInput } from './types';
import { callBackend, detectRuntimeMode, emitStandalone, standalone } from './shared';
import { VaultApi } from './settings';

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
