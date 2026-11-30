import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { AgentSettingsTab } from '@/features/settings/AgentSettingsTab';
import { AgentApi, VaultApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';

describe('Wave 3 S_SETTINGS_AGENT (Magpie, models.dev, Providers w/ Vault & 11 Capabilities)', () => {
  it('probes Magpie, syncs 7 models.dev providers, binds API key via Vault handle, and proposes high-risk patches', async () => {
    const onPropose = vi.fn();
    const vaultSpy = vi.spyOn(VaultApi, 'create');

    const { container } = render(
      <AgentSettingsTab
        settings={defaultSettings()}
        locale="zh-CN"
        onProposeHighRiskPatch={onPropose}
      />,
    );

    // 1. Magpie detected badge + discovery source & version badges + 9/11 capabilities badge + External CLI planned card
    await screen.findByTestId('agent-magpie-status-badge');
    expect((await screen.findByTestId('agent-magpie-source-badge')).textContent).toBe('本地进程自动发现');
    expect((await screen.findByTestId('agent-magpie-version-badge')).textContent).toBe('v0.1.5106');
    expect(screen.getByTestId('agent-capabilities-count-badge').textContent).toBe('9/11');
    expect(screen.getByTestId('cap-switch-vpsManage')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-vaultInput')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-apiConnectors')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-apiConnectors')).toHaveAttribute('aria-checked', 'false');
    expect(screen.getByTestId('agent-external-cli-card')).toBeInTheDocument();

    // Verify zh-CN localization & zero CJK in .mono cells
    expect(container.textContent).toContain('本地优先 #1');
    expect(container.textContent).toContain('（未绑定）');
    expect(container.textContent).toContain('受控');
    expect(container.textContent).not.toContain('(none)');
    expect(container.textContent).not.toContain('LOCAL #1');
    expect(container.textContent).not.toContain('Save (HITL)');
    for (const el of container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    // 2. Sync models.dev -> 7 core providers rendered with localized catalog summary
    fireEvent.click(screen.getByTestId('agent-sync-modelsdev-btn'));
    for (const id of ['opencode-go', 'ollama-cloud', 'openrouter', 'openai', 'anthropic', 'deepseek', 'google']) {
      await screen.findByTestId(`agent-catalog-provider-${id}`);
    }
    expect(container.textContent).toContain('个提供商');

    // 3. Add custom provider validation errors are localized & plaintext API key -> VaultApi.create called
    fireEvent.click(screen.getByTestId('agent-catalog-provider-anthropic'));
    await screen.findByTestId('agent-provider-form');
    fireEvent.change(screen.getByTestId('agent-provider-id-input'), { target: { value: '' } });
    fireEvent.click(screen.getByTestId('agent-provider-save-btn'));
    expect((await screen.findByTestId('agent-provider-form-error')).textContent).toBe('请填写提供商 ID');

    fireEvent.change(screen.getByTestId('agent-provider-id-input'), { target: { value: 'anthropic' } });
    fireEvent.change(screen.getByTestId('agent-provider-endpoint-input'), { target: { value: 'ftp://bad' } });
    fireEvent.click(screen.getByTestId('agent-provider-save-btn'));
    expect((await screen.findByTestId('agent-provider-form-error')).textContent).toBe(
      'Endpoint 必须以 http:// 或 https:// 开头',
    );

    fireEvent.change(screen.getByTestId('agent-provider-endpoint-input'), {
      target: { value: 'https://api.anthropic.com/v1' },
    });
    const rawSecret = 'sk-ant-test-secret-998877';
    fireEvent.change(screen.getByTestId('agent-provider-apikey-input'), {
      target: { value: rawSecret },
    });
    fireEvent.click(screen.getByTestId('agent-provider-save-btn'));

    await waitFor(() => {
      expect(vaultSpy).toHaveBeenCalledTimes(1);
      expect(onPropose).toHaveBeenCalledTimes(1);
    });
    const patchedProviders = onPropose.mock.calls[0][0][0].value as Record<string, { secretRef?: string }>;
    expect(patchedProviders.anthropic.secretRef).toMatch(/^vault:\/\/providers\//);
    expect(JSON.stringify(patchedProviders)).not.toContain(rawSecret);

    // 4. Toggle capability #8 (sftpTransfer) -> triggers high-risk patch
    fireEvent.click(screen.getByTestId('cap-switch-sftpTransfer'));
    expect(onPropose).toHaveBeenLastCalledWith([
      { path: 'agent.capabilities.sftpTransfer', value: true },
    ]);
  });

  it('displays live detected Magpie endpoint, discovery source, and ASCII version even when legacy settings still store port 4190', async () => {
    const legacy = defaultSettings();
    legacy.agent.providers['magpie-local'].endpoint = 'http://127.0.0.1:4190/v1';
    vi.spyOn(AgentApi, 'probeMagpie').mockResolvedValue({
      detected: true,
      endpoint: 'http://127.0.0.1:48912/v1',
      models: ['magpie/qwen3-32b'],
      latencyMs: 9,
      discoverySource: 'metadata',
      version: '0.1.5106',
      pid: 25232,
    });

    const { container } = render(
      <AgentSettingsTab
        settings={legacy}
        locale="en-US"
        onProposeHighRiskPatch={vi.fn()}
      />,
    );

    const row = await screen.findByTestId('agent-provider-row-magpie-local');
    await waitFor(() => {
      expect(row.textContent).toContain('http://127.0.0.1:48912/v1');
    });
    expect(screen.getByTestId('agent-magpie-source-badge').textContent).toBe('Discovered via local config');
    expect(screen.getByTestId('agent-magpie-version-badge').textContent).toBe('v0.1.5106');
    for (const el of container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });
});
