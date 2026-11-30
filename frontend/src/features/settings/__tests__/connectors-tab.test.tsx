import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { ConnectorsTab } from '@/features/settings/ConnectorsTab';
import { ConnectorsApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings, validateSettingsClient } from '@/lib/settings-schema';

describe('Batch 8 Settings API Connectors Tab (CRUD & Zero-Trust Vault)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('adds, edits, toggles, and deletes an API connector while storing secret in Vault and keeping .mono ASCII-only', async () => {
    const upsertSpy = vi.spyOn(ConnectorsApi, 'upsert');
    const toggleSpy = vi.spyOn(ConnectorsApi, 'setEnabled');
    const deleteSpy = vi.spyOn(ConnectorsApi, 'delete');

    const { container } = render(<App initialRoute="settings" />);
    await screen.findByTestId('settings-workspace');

    // Navigate to Connectors tab
    fireEvent.click(screen.getByTestId('settings-nav-connectors'));
    await screen.findByTestId('connectors-settings-tab');
    expect(screen.getByTestId('connectors-empty-state')).toBeInTheDocument();

    // Open Add Connector dialog
    fireEvent.click(screen.getByTestId('connectors-add-btn'));
    const modal = await screen.findByTestId('connector-editor-modal');

    const rawApiKey = 'narwhal-live-api-key-secret-8899';
    fireEvent.change(screen.getByTestId('connector-name-input'), { target: { value: '独角鲸云 Narwhal' } });
    fireEvent.change(screen.getByTestId('connector-id-input'), { target: { value: 'narwhal' } });
    fireEvent.change(screen.getByTestId('connector-baseurl-input'), {
      target: { value: 'https://api.narwhal.test/v2' },
    });
    fireEvent.change(screen.getByTestId('connector-hosts-input'), {
      target: { value: 'api.narwhal.test' },
    });
    fireEvent.change(screen.getByTestId('connector-authdesc-input'), {
      target: { value: 'X-API-Key: {{vault://connector/narwhal}}' },
    });
    fireEvent.change(screen.getByTestId('connector-secretpaths-input'), {
      target: { value: 'credentials.password, ssh_key' },
    });
    fireEvent.change(screen.getByTestId('connector-secret-input'), {
      target: { value: rawApiKey },
    });

    for (const el of modal.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    fireEvent.click(screen.getByTestId('connector-save-btn'));

    await waitFor(() => {
      expect(upsertSpy).toHaveBeenCalledTimes(1);
      expect(screen.queryByTestId('connector-editor-modal')).not.toBeInTheDocument();
    });
    expect(upsertSpy.mock.calls[0][0]).toMatchObject({
      id: 'narwhal',
      name: '独角鲸云 Narwhal',
      baseUrl: 'https://api.narwhal.test/v2',
      allowedHosts: ['api.narwhal.test'],
      secretMode: 'new',
      secret: rawApiKey,
      secretPaths: ['credentials.password', 'ssh_key'],
      enabled: true,
    });

    // Connector row appears with vault://connector/... badge and zero plaintext in DOM
    const row = await screen.findByTestId('connector-row-narwhal');
    expect(row.textContent).toContain('独角鲸云 Narwhal');
    expect(row.textContent).toContain('api.narwhal.test');
    expect(screen.getByTestId('connector-secret-ref-narwhal').textContent).toMatch(/^vault:\/\/connector\//);
    expect(document.body.textContent).not.toContain(rawApiKey);

    for (const el of container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    // Edit connector metadata without rotating secret
    fireEvent.click(screen.getByTestId('connector-edit-narwhal'));
    await screen.findByTestId('connector-editor-modal');
    expect((screen.getByTestId('connector-secret-input') as HTMLInputElement).value).toBe('');
    fireEvent.change(screen.getByTestId('connector-name-input'), { target: { value: '独角鲸云 V2' } });
    fireEvent.click(screen.getByTestId('connector-save-btn'));
    await waitFor(() => {
      expect(upsertSpy).toHaveBeenCalledTimes(2);
      expect(screen.queryByTestId('connector-editor-modal')).not.toBeInTheDocument();
    });
    expect(screen.getByTestId('connector-row-narwhal').textContent).toContain('独角鲸云 V2');

    // Toggle disabled
    fireEvent.click(screen.getByTestId('connector-toggle-narwhal'));
    await waitFor(() => {
      expect(toggleSpy).toHaveBeenCalledWith('narwhal', false);
    });

    // Delete connector via ConfirmDialog
    fireEvent.click(screen.getByTestId('connector-delete-narwhal'));
    await screen.findByTestId('connector-delete-confirm');
    fireEvent.click(screen.getByTestId('connector-delete-confirm-confirm'));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('narwhal');
      expect(screen.getByTestId('connectors-empty-state')).toBeInTheDocument();
    });
  });

  it('preserves playbookSkill and learned endpoints when editing or clearing docUrl, and keeps Go-TS null/case schema parity', async () => {
    const seedConnector = {
      id: 'acme',
      name: 'Acme Cloud',
      baseUrl: 'https://api.acme.example/v1',
      allowedHosts: ['api.acme.example'],
      authType: 'none',
      docUrl: 'https://api.acme.example/openapi.yaml',
      playbookSkill: 'acme-ops',
      endpoints: [{ method: 'GET', path: '/v1/vms', summary: 'List VMs' }],
      enabled: true,
    };
    const base = defaultSettings();
    base.connectors = [seedConnector];
    vi.spyOn(ConnectorsApi, 'list').mockResolvedValue([seedConnector]);
    const upsertSpy = vi.spyOn(ConnectorsApi, 'upsert').mockImplementation(async (input) => ({
      ...seedConnector,
      name: input.name,
      docUrl: input.docUrl || undefined,
      playbookSkill: input.playbookSkill ?? seedConnector.playbookSkill,
      endpoints: input.endpoints ?? seedConnector.endpoints,
    }));

    render(<ConnectorsTab settings={base} locale="zh-CN" onConnectorsMutated={vi.fn()} />);

    fireEvent.click(screen.getByTestId('connector-edit-acme'));
    await screen.findByTestId('connector-editor-modal');

    // Clear docUrl in modal and save -> must send docUrl: '' while preserving playbookSkill & endpoints
    fireEvent.change(screen.getByTestId('connector-docurl-input'), { target: { value: '' } });
    fireEvent.click(screen.getByTestId('connector-save-btn'));

    await waitFor(() => {
      expect(upsertSpy).toHaveBeenCalledTimes(1);
    });
    expect(upsertSpy.mock.calls[0][0]).toMatchObject({
      id: 'acme',
      docUrl: '',
      playbookSkill: 'acme-ops',
      endpoints: [{ method: 'GET', path: '/v1/vms', summary: 'List VMs' }],
    });

    // Go-TS schema parity: null docUrl/playbookSkill & uppercase playbookSkill validate cleanly
    const parityCfg = JSON.parse(JSON.stringify(base));
    parityCfg.connectors[0].docUrl = null;
    parityCfg.connectors[0].playbookSkill = 'Acme-Ops';
    const check = validateSettingsClient(parityCfg);
    expect(check.valid).toBe(true);
  });
});
