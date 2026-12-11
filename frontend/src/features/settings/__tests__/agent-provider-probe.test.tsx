import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AgentSettingsTab } from '@/features/settings/AgentSettingsTab';
import { AgentApi } from '@/lib/bridge';
import { defaultSettings } from '@/lib/settings-schema';

/**
 * Provider model detection: users should be able to paste an endpoint + API key,
 * click "Detect models", and get the real model list back instead of hand-typing
 * a comma-separated guess. These tests lock in both the happy path (chips render
 * and multi-select writes back to the models field) and the failure diagnostics.
 */
describe('Agent settings: provider model detection', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  const openProviderForm = async () => {
    fireEvent.click(screen.getByTestId('agent-add-provider-toggle-btn'));
    await screen.findByTestId('agent-provider-form');
  };

  it('detects models from an endpoint + API key and lets the user toggle them into the model list', async () => {
    const probeSpy = vi.spyOn(AgentApi, 'probeProviderModels').mockResolvedValue({
      ok: true,
      endpoint: 'https://api.example.com/v1',
      modelsUrl: 'https://api.example.com/v1/models',
      models: ['gpt-4o', 'gpt-4o-mini', 'o3'],
      latencyMs: 87,
      authUsed: 'bearer',
    });

    render(
      <AgentSettingsTab settings={defaultSettings()} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );
    await openProviderForm();

    fireEvent.change(screen.getByTestId('agent-provider-endpoint-input'), {
      target: { value: 'https://api.example.com/v1' },
    });
    fireEvent.change(screen.getByTestId('agent-provider-apikey-input'), {
      target: { value: 'sk-live-abc123' },
    });
    fireEvent.click(screen.getByTestId('agent-provider-probe-btn'));

    await screen.findByTestId('agent-probe-result');
    expect(probeSpy).toHaveBeenCalledTimes(1);
    // The transient API key is sent to the probe but never echoed into the model field.
    expect(probeSpy.mock.calls[0][0]).toMatchObject({
      endpoint: 'https://api.example.com/v1',
      apiKey: 'sk-live-abc123',
      kind: 'anthropic-compat',
    });

    // Successful probe auto-fills the models input with all detected ids.
    const modelsInput = screen.getByTestId('agent-provider-models-input') as HTMLInputElement;
    expect(modelsInput.value).toBe('gpt-4o, gpt-4o-mini, o3');
    expect(screen.getByTestId('agent-probe-summary').textContent).toContain('3');

    // Deselecting a chip removes it from the comma list.
    fireEvent.click(screen.getByTestId('agent-probe-model-gpt-4o-mini'));
    expect(modelsInput.value).toBe('gpt-4o, o3');
    expect(screen.getByTestId('agent-probe-model-gpt-4o-mini')).toHaveAttribute(
      'data-selected',
      'false',
    );

    // Re-selecting adds it back (appended at the end of the ordered list).
    fireEvent.click(screen.getByTestId('agent-probe-model-gpt-4o-mini'));
    expect(modelsInput.value).toBe('gpt-4o, o3, gpt-4o-mini');

    // Clear wipes the field, Select all restores every detected model.
    fireEvent.click(screen.getByTestId('agent-probe-clear'));
    expect(modelsInput.value).toBe('');
    fireEvent.click(screen.getByTestId('agent-probe-select-all'));
    expect(modelsInput.value).toBe('gpt-4o, gpt-4o-mini, o3');
  });

  it('surfaces a localized auth-rejected diagnostic instead of a raw error dump', async () => {
    vi.spyOn(AgentApi, 'probeProviderModels').mockResolvedValue({
      ok: false,
      endpoint: 'https://api.example.com/v1',
      modelsUrl: 'https://api.example.com/v1/models',
      models: [],
      latencyMs: 41,
      authUsed: 'bearer',
      error: 'HTTP 401: {"error":"invalid api key"}',
      hint: 'auth_rejected',
    });

    render(
      <AgentSettingsTab settings={defaultSettings()} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );
    await openProviderForm();
    fireEvent.change(screen.getByTestId('agent-provider-endpoint-input'), {
      target: { value: 'https://api.example.com/v1' },
    });
    fireEvent.click(screen.getByTestId('agent-provider-probe-btn'));

    const failure = await screen.findByTestId('agent-probe-failure');
    expect(failure.textContent).toContain('HTTP 401');
    // Localized hint, not the machine code.
    expect(failure.textContent).toContain('认证被拒绝');
    expect(failure.textContent).not.toContain('auth_rejected');
  });

  it('requires an endpoint before probing and never calls the backend without one', async () => {
    const probeSpy = vi.spyOn(AgentApi, 'probeProviderModels');

    render(
      <AgentSettingsTab settings={defaultSettings()} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );
    await openProviderForm();
    fireEvent.change(screen.getByTestId('agent-provider-endpoint-input'), {
      target: { value: '   ' },
    });
    fireEvent.click(screen.getByTestId('agent-provider-probe-btn'));

    expect((await screen.findByTestId('agent-probe-error')).textContent).toContain('端点 URL');
    expect(probeSpy).not.toHaveBeenCalled();
  });

  it('reuses the stored vault reference when re-probing a saved provider without retyping the key', async () => {
    const settings = defaultSettings();
    settings.agent.providers['saved-provider'] = {
      kind: 'openai-compat',
      endpoint: 'https://api.saved.example/v1',
      secretRef: 'vault://providers/stored123',
      enabled: true,
      priority: 9,
      models: ['m1'],
    };
    const probeSpy = vi.spyOn(AgentApi, 'probeProviderModels').mockResolvedValue({
      ok: true,
      endpoint: 'https://api.saved.example/v1',
      modelsUrl: 'https://api.saved.example/v1/models',
      models: ['m1', 'm2'],
      latencyMs: 30,
      authUsed: 'x-api-key',
    });

    render(
      <AgentSettingsTab settings={settings} locale="en-US" onProposeHighRiskPatch={vi.fn()} />,
    );
    fireEvent.click(await screen.findByTestId('agent-provider-edit-saved-provider'));
    await screen.findByTestId('agent-provider-form');
    fireEvent.click(screen.getByTestId('agent-provider-probe-btn'));

    await screen.findByTestId('agent-probe-result');
    expect(probeSpy.mock.calls[0][0]).toEqual({
      endpoint: 'https://api.saved.example/v1',
      kind: 'openai-compat',
      secretRef: 'vault://providers/stored123',
    });
  });

  it('groups the page into sub-tabs so providers, runtime, catalog and advanced stay scannable', async () => {
    render(
      <AgentSettingsTab settings={defaultSettings()} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );

    // Providers pane is visible by default, the other three are hidden.
    expect(await screen.findByTestId('agent-pane-providers')).not.toHaveAttribute('hidden');
    expect(screen.getByTestId('agent-pane-runtime')).toHaveAttribute('hidden');
    expect(screen.getByTestId('agent-pane-catalog')).toHaveAttribute('hidden');
    expect(screen.getByTestId('agent-pane-advanced')).toHaveAttribute('hidden');

    fireEvent.click(screen.getByTestId('agent-subtab-runtime'));
    await waitFor(() => {
      expect(screen.getByTestId('agent-pane-runtime')).not.toHaveAttribute('hidden');
      expect(screen.getByTestId('agent-pane-providers')).toHaveAttribute('hidden');
    });

    fireEvent.click(screen.getByTestId('agent-subtab-catalog'));
    await waitFor(() => {
      expect(screen.getByTestId('agent-pane-catalog')).not.toHaveAttribute('hidden');
    });

    fireEvent.click(screen.getByTestId('agent-subtab-advanced'));
    await waitFor(() => {
      expect(screen.getByTestId('agent-pane-advanced')).not.toHaveAttribute('hidden');
    });
  });
});
