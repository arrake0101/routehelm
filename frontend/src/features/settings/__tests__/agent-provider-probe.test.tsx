import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AgentSettingsTab } from '@/features/settings/AgentSettingsTab';
import { AgentApi } from '@/lib/bridge';
import { defaultSettings } from '@/lib/settings-schema';

/**
 * Provider model configuration, modelled on DeepSeek Harness's settings UX:
 *
 * - the model list is editable ROWS (order = routing priority), not a
 *   comma-separated string;
 * - a probe returns CANDIDATES the user confirms, never configuration written
 *   behind their back — models the endpoint does not list are preserved;
 * - confirming an empty selection is refused, because an empty list silently
 *   changes runtime routing.
 */
describe('Agent settings: provider model configuration', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  const openProviderForm = async () => {
    fireEvent.click(screen.getByTestId('agent-add-provider-toggle-btn'));
    await screen.findByTestId('agent-provider-form');
  };

  const mockProbe = (models: string[]) =>
    vi.spyOn(AgentApi, 'probeProviderModels').mockResolvedValue({
      ok: true,
      endpoint: 'https://api.example.com/v1',
      modelsUrl: 'https://api.example.com/v1/models',
      models,
      latencyMs: 87,
      authUsed: 'bearer',
    });

  it('edits models as ordered rows with add / remove / move controls', async () => {
    render(
      <AgentSettingsTab settings={defaultSettings()} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );
    await openProviderForm();

    const rows = screen.getByTestId('agent-provider-models');
    expect(rows).toBeInTheDocument();

    // Seed a second row and give both ids.
    fireEvent.click(screen.getByTestId('agent-provider-models-add'));
    fireEvent.change(screen.getByTestId('agent-provider-models-input-0'), {
      target: { value: 'model-a' },
    });
    fireEvent.change(screen.getByTestId('agent-provider-models-input-1'), {
      target: { value: 'model-b' },
    });
    expect(screen.getByTestId('agent-provider-models-count').textContent).toBe('2');

    // Order is routing priority, so move controls must actually reorder.
    fireEvent.click(screen.getByTestId('agent-provider-models-down-0'));
    expect((screen.getByTestId('agent-provider-models-input-0') as HTMLInputElement).value).toBe('model-b');
    expect((screen.getByTestId('agent-provider-models-input-1') as HTMLInputElement).value).toBe('model-a');

    // Up button is disabled on the first row; down is disabled on the last.
    expect(screen.getByTestId('agent-provider-models-up-0')).toBeDisabled();
    expect(screen.getByTestId('agent-provider-models-down-1')).toBeDisabled();

    // Removing the second row leaves one.
    fireEvent.click(screen.getByTestId('agent-provider-models-remove-1'));
    expect(screen.getByTestId('agent-provider-models-count').textContent).toBe('1');
  });

  it('treats a probe as candidates: existing models survive and the user confirms the merge', async () => {
    const probeSpy = mockProbe(['gpt-4o', 'gpt-4o-mini', 'o3']);

    const settings = defaultSettings();
    settings.agent.providers['saved'] = {
      kind: 'openai-compat',
      endpoint: 'https://api.example.com/v1',
      secretRef: 'vault://providers/abc',
      enabled: true,
      priority: 3,
      // Configured but NOT returned by the endpoint — must not be dropped by a probe.
      models: ['legacy-model'],
    };

    render(
      <AgentSettingsTab settings={settings} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );
    fireEvent.click(await screen.findByTestId('agent-provider-edit-saved'));
    await screen.findByTestId('agent-provider-form');
    fireEvent.click(screen.getByTestId('agent-provider-probe-btn'));

    // Probe runs against the form's endpoint + the stored vault ref.
    await screen.findByTestId('model-candidate-picker');
    expect(probeSpy.mock.calls[0][0]).toMatchObject({
      endpoint: 'https://api.example.com/v1',
      secretRef: 'vault://providers/abc',
    });
    // Detected models are NOT auto-written: the rows still hold the configured value.
    expect((screen.getByTestId('agent-provider-models-input-0') as HTMLInputElement).value).toBe('legacy-model');

    // The picker lists detected + the unlisted-but-configured model.
    expect(screen.getByTestId('model-candidate-gpt-4o')).toBeInTheDocument();
    expect(screen.getByTestId('model-candidate-legacy-model')).toBeInTheDocument();
    expect(screen.getByTestId('model-candidate-legacy-model').textContent).toContain('未在列表中');
    // legacy-model is checked because it is already configured.
    expect(screen.getByTestId('model-candidate-legacy-model')).toHaveAttribute('data-checked', 'true');

    // Check everything, apply, and the rows now hold the merged list.
    fireEvent.click(screen.getByTestId('model-candidate-select-all'));
    fireEvent.click(screen.getByTestId('model-candidate-confirm'));
    await waitFor(() => {
      expect(screen.getByTestId('agent-provider-models-count').textContent).toBe('4');
    });
    expect((screen.getByTestId('agent-provider-models-input-0') as HTMLInputElement).value).toBe('gpt-4o');
  });

  it('refuses a confirmation that would empty the model list', async () => {
    mockProbe(['m1']);

    render(
      <AgentSettingsTab settings={defaultSettings()} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );
    await openProviderForm();
    fireEvent.change(screen.getByTestId('agent-provider-endpoint-input'), {
      target: { value: 'https://api.example.com/v1' },
    });
    fireEvent.click(screen.getByTestId('agent-provider-probe-btn'));
    await screen.findByTestId('model-candidate-picker');

    fireEvent.click(screen.getByTestId('model-candidate-clear'));
    fireEvent.click(screen.getByTestId('model-candidate-confirm'));

    expect((await screen.findByTestId('model-candidate-refusal')).textContent).toContain('至少保留一个模型');
    // Still open — nothing applied.
    expect(screen.getByTestId('model-candidate-picker')).toBeInTheDocument();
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

    const failure = await screen.findByTestId('agent-probe-failure-panel');
    expect(failure.textContent).toContain('HTTP 401');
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

  it('groups the page into sub-tabs so providers, runtime, catalog and advanced stay scannable', async () => {
    render(
      <AgentSettingsTab settings={defaultSettings()} locale="zh-CN" onProposeHighRiskPatch={vi.fn()} />,
    );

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
    await waitFor(() => expect(screen.getByTestId('agent-pane-catalog')).not.toHaveAttribute('hidden'));

    fireEvent.click(screen.getByTestId('agent-subtab-advanced'));
    await waitFor(() => expect(screen.getByTestId('agent-pane-advanced')).not.toHaveAttribute('hidden'));
  });
});
