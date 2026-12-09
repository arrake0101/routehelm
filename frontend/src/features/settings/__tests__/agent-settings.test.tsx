import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AgentSettingsTab } from '@/features/settings/AgentSettingsTab';
import { AgentApi, VaultApi } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings } from '@/lib/settings-schema';

describe('Wave 3 S_SETTINGS_AGENT (Magpie, models.dev, Providers w/ Vault & 11 Capabilities)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });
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

    // 1. Magpie detected badge + discovery source & version badges + 11/13 capabilities badge + External CLI planned card
    await screen.findByTestId('agent-magpie-status-badge');
    expect((await screen.findByTestId('agent-magpie-source-badge')).textContent).toBe('本地进程自动发现');
    expect((await screen.findByTestId('agent-magpie-version-badge')).textContent).toBe('v0.1.5106');
    expect(screen.getByTestId('agent-capabilities-count-badge').textContent).toBe('11/13');
    expect(screen.getByTestId('cap-switch-vpsManage')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-vaultInput')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-apiConnectors')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-apiConnectors')).toHaveAttribute('aria-checked', 'false');
    expect(screen.getByTestId('cap-switch-subscriptionRead')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-subscriptionRead')).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByTestId('cap-switch-subscriptionManage')).toBeInTheDocument();
    expect(screen.getByTestId('cap-switch-subscriptionManage')).toHaveAttribute('aria-checked', 'true');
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

  it('collapses large models.dev catalog to top 8 by default, expands into bounded scroll box, and searches across all 35 providers (#212)', async () => {
    const manyProviders = Array.from({ length: 35 }, (_, idx) => ({
      id: `provider-${String(idx + 1).padStart(2, '0')}`,
      name: `Provider ${idx + 1}`,
      api: `https://api.provider-${idx + 1}.example/v1`,
      models: [
        {
          id: `model-${idx + 1}-pro`,
          providerId: `provider-${String(idx + 1).padStart(2, '0')}`,
          name: `Model ${idx + 1} Pro`,
          contextLen: 128000,
          outputLen: 8192,
          toolCall: true,
          reasoning: false,
          inputCost: 1,
          outputCost: 2,
        },
      ],
    }));

    vi.spyOn(AgentApi, 'listCatalogProviders').mockResolvedValue({
      source: 'cache',
      syncedAt: '2026-11-30T10:00:00Z',
      providerCount: 35,
      modelCount: 35,
      providers: manyProviders,
    });

    const { container } = render(
      <AgentSettingsTab
        settings={defaultSettings()}
        locale="zh-CN"
        onProposeHighRiskPatch={vi.fn()}
      />,
    );

    // 1. Default collapsed view renders only top 8 providers + localized cache source + toggle button
    const summary = await screen.findByTestId('agent-modelsdev-summary');
    expect(summary.textContent).toContain('本地缓存');
    expect(summary.textContent).not.toContain('cache');

    const chipsBox = screen.getByTestId('agent-modelsdev-provider-chips');
    expect(chipsBox.querySelectorAll('button')).toHaveLength(8);
    expect(screen.getByTestId('agent-catalog-provider-provider-01')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-catalog-provider-provider-30')).not.toBeInTheDocument();

    const toggleBtn = screen.getByTestId('agent-modelsdev-toggle-btn');
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
    expect(toggleBtn.textContent).toContain('27');

    // 2. Searching while collapsed searches across ALL 35 providers immediately
    const filterInput = screen.getByTestId('agent-modelsdev-filter-input');
    fireEvent.change(filterInput, { target: { value: 'provider-30' } });
    expect(await screen.findByTestId('agent-catalog-provider-provider-30')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-modelsdev-toggle-btn')).not.toBeInTheDocument();

    // Unmatched search shows localized empty state
    fireEvent.change(filterInput, { target: { value: 'no-such-provider-xyz' } });
    expect(await screen.findByTestId('agent-modelsdev-empty')).toBeInTheDocument();

    // Clearing search restores compact collapsed 8-chip preview
    fireEvent.change(filterInput, { target: { value: '' } });
    expect(screen.getByTestId('agent-modelsdev-provider-chips').querySelectorAll('button')).toHaveLength(8);
    expect(screen.getByTestId('agent-modelsdev-toggle-btn')).toHaveAttribute('aria-expanded', 'false');

    // 3. Expanding shows all 35 chips inside bounded scrollable container + toggles to Collapse
    fireEvent.click(screen.getByTestId('agent-modelsdev-toggle-btn'));
    const expandedBox = screen.getByTestId('agent-modelsdev-provider-chips');
    expect(expandedBox.querySelectorAll('button')).toHaveLength(35);
    expect(expandedBox).toHaveAttribute('data-expanded', 'true');
    expect(expandedBox.className).toContain('max-h-[220px]');
    expect(expandedBox.className).toContain('overflow-y-auto');
    expect(screen.getByTestId('agent-catalog-provider-provider-35')).toBeInTheDocument();
    expect(screen.getByTestId('agent-modelsdev-toggle-btn')).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByTestId('agent-modelsdev-toggle-btn').textContent).toContain('收起列表');

    // Collapsing returns cleanly to 8 chips
    fireEvent.click(screen.getByTestId('agent-modelsdev-toggle-btn'));
    expect(screen.getByTestId('agent-modelsdev-provider-chips').querySelectorAll('button')).toHaveLength(8);

    // Zero CJK in .mono elements
    for (const el of container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });

  it('exposes RiskLow agent.maxToolRounds input with DSH unlimited helper text and range validation', async () => {
    const onHighRisk = vi.fn();
    const onLowRisk = vi.fn();

    const { container, rerender } = render(
      <AgentSettingsTab
        settings={defaultSettings()}
        locale="zh-CN"
        onProposeHighRiskPatch={onHighRisk}
        onLowRiskPatch={onLowRisk}
      />,
    );

    expect(container.textContent).toContain('0 = 不限轮数（DSH 模式，仅由智能死循环检测熔断）');
    expect(screen.getByTestId('agent-max-tool-rounds-badge')).toBeInTheDocument();
    const input = screen.getByTestId('agent-max-tool-rounds-input') as HTMLInputElement;
    expect(input.value).toBe('0');
    expect(input).toHaveAttribute('data-risk-tier', 'low');

    // Out-of-range value shows localized error without calling patch
    fireEvent.change(input, { target: { value: '501' } });
    fireEvent.click(screen.getByTestId('agent-max-tool-rounds-save-btn'));
    expect(screen.getByTestId('agent-max-tool-rounds-error').textContent).toContain('0 到 500');
    expect(onLowRisk).not.toHaveBeenCalled();
    expect(onHighRisk).not.toHaveBeenCalled();

    // Valid value dispatches low-risk patch directly (zero HITL)
    fireEvent.change(input, { target: { value: '40' } });
    fireEvent.click(screen.getByTestId('agent-max-tool-rounds-save-btn'));
    await waitFor(() => {
      expect(onLowRisk).toHaveBeenCalledWith([{ path: 'agent.maxToolRounds', value: 40 }]);
    });
    expect(onHighRisk).not.toHaveBeenCalled();

    for (const el of container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }

    // en-US parity check
    rerender(
      <AgentSettingsTab
        settings={defaultSettings()}
        locale="en-US"
        onProposeHighRiskPatch={onHighRisk}
        onLowRiskPatch={onLowRisk}
      />,
    );
    expect(container.textContent).toContain('0 = Unlimited (DSH mode, guarded by smart loop detection)');
    expect(hasCjk(screen.getByTestId('agent-max-tool-rounds-badge').textContent || '')).toBe(false);
    for (const el of container.querySelectorAll('.mono')) {
      expect(hasCjk(el.textContent || '')).toBe(false);
    }
  });
});
