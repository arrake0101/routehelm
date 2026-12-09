import type { ConnectorConfig } from '../settings-schema';
import type { UpsertConnectorInput } from './types';
import { callBackend, detectRuntimeMode } from './shared';

const loadStandalone = () =>
  import('../standalone/connectors-standalone').then((m) => m.standaloneConnectorsApi);

export const ConnectorsApi = {
  async list(): Promise<ConnectorConfig[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<ConnectorConfig[] | null>('SettingsService.ListConnectors', {}, [])) ?? []
      );
    }
    return (await loadStandalone()).list();
  },

  async upsert(input: UpsertConnectorInput): Promise<ConnectorConfig> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ConnectorConfig>('SettingsService.UpsertConnector', input, [input]);
    }
    return (await loadStandalone()).upsert(input);
  },

  async setEnabled(id: string, enabled: boolean): Promise<ConnectorConfig> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ConnectorConfig>(
        'SettingsService.SetConnectorEnabled',
        { id, enabled },
        [id, enabled],
      );
    }
    return (await loadStandalone()).setEnabled(id, enabled);
  },

  async delete(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend<void>('SettingsService.DeleteConnector', { id }, [id]);
      return;
    }
    return (await loadStandalone()).delete(id);
  },
};
