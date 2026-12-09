import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { ProxyApi, type ProxyRuntimeStatus, type ProxyTrafficSample } from '@/lib/bridge';
import { resetStandaloneProxyApi } from '@/lib/proxy-standalone';
import {
  getProxyTrafficHistorySnapshot,
  resetRuntimeStores,
} from '@/lib/runtime-stores';
import {
  classifyPath,
  defaultSettings,
  normalizeLocalProxySettings,
  validateSettingsClient,
} from '@/lib/settings-schema';

describe('Local Proxy Shell, Settings & Schema Integration', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    vi.restoreAllMocks();
    resetStandaloneProxyApi();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
  });

  it('validates and classifies localProxy settings and normalizes partial objects safely', () => {
    const clean = defaultSettings();
    expect(clean.localProxy?.mixedPort).toBe(7897);
    expect(clean.localProxy?.activeProfileId).toBe('');
    expect(validateSettingsClient(clean).valid).toBe(true);

    // Partial legacy settings without localProxy remain valid
    const withoutProxy = { ...clean };
    delete withoutProxy.localProxy;
    expect(validateSettingsClient(withoutProxy).valid).toBe(true);

    // localProxy.* paths are high-risk (matching backend RiskHigh for HITL safety)
    expect(classifyPath('localProxy')).toBe('high');
    expect(classifyPath('localProxy.mixedPort')).toBe('high');
    expect(classifyPath('localProxy.allowLan')).toBe('high');

    // Invalid mixedPort rejected
    const badPortLow = { ...clean, localProxy: { ...clean.localProxy!, mixedPort: 0 } };
    expect(validateSettingsClient(badPortLow).valid).toBe(false);
    const badPortHigh = { ...clean, localProxy: { ...clean.localProxy!, mixedPort: 70000 } };
    expect(validateSettingsClient(badPortHigh).valid).toBe(false);

    // Partial normalization restores defaults cleanly
    const normalized = normalizeLocalProxySettings({ mixedPort: 8899 });
    expect(normalized.mixedPort).toBe(8899);
    expect(normalized.mixedHost).toBe('127.0.0.1');
    expect(normalized.tunMode).toBe('disabled');
    expect(normalized.tunStack).toBe('mixed');
    expect(normalized.tunMtu).toBe(9000);
    expect(normalized.tunAutoRoute).toBe(true);
    expect(normalized.tunServiceMode).toBe(true);
    expect(normalized.tunAddress).toBe('172.19.0.1/30');
    expect(normalized.lastMode).toBe('rule');

    const badTunMtu = { ...clean, localProxy: { ...clean.localProxy!, tunMtu: 500 } };
    expect(validateSettingsClient(badTunMtu).valid).toBe(false);
    const validTun = {
      ...clean,
      localProxy: {
        ...clean.localProxy!,
        tunMode: 'enabled' as const,
        tunStack: 'gvisor' as const,
        tunMtu: 1500,
        tunExcludeProcesses: ['steam.exe'],
      },
    };
    expect(validateSettingsClient(validTun).valid).toBe(true);
  });

  it('wires NavRail proxy route, TitlebarProxyChip, ProxyWorkbench -> Settings localProxy & Routing links', async () => {
    render(<App />);

    // TitlebarProxyChip appears once ProxyApi.getStatus resolves
    const chip = await screen.findByTestId('titlebar-proxy-chip');
    expect(chip).toHaveAttribute('data-proxy-state', 'sysproxy');

    // NavRail proxy item exists right after subscriptions
    const navProxy = screen.getByTestId('nav-proxy');
    expect(navProxy).toBeInTheDocument();

    // Clicking TitlebarProxyChip opens ProxyWorkbench lazily
    fireEvent.click(chip);
    await screen.findByTestId('proxy-workbench', undefined, { timeout: 5000 });
    expect(navProxy).toHaveAttribute('aria-current', 'page');

    // Clicking "Proxy Settings" inside ProxyWorkbench opens Settings -> localProxy tab
    fireEvent.click(screen.getByTestId('proxy-open-settings-btn'));
    const localProxyNav = await screen.findByTestId('settings-tab-local-proxy', undefined, {
      timeout: 5000,
    });
    expect(localProxyNav).toHaveAttribute('aria-current', 'page');
    await screen.findByTestId('local-proxy-settings-tab');

    // Navigate back to Proxy via NavRail and jump to Routing Policy (subscriptions)
    fireEvent.click(screen.getByTestId('nav-proxy'));
    await screen.findByTestId('proxy-workbench');
    fireEvent.click(screen.getByTestId('proxy-edit-routing-btn'));
    await waitFor(
      () => {
        expect(screen.getByTestId('nav-subscriptions')).toHaveAttribute('aria-current', 'page');
      },
      { timeout: 5000 },
    );
  });

  it('navigates to Local Proxy and Local Proxy & Kernel Settings via Command Palette', async () => {
    render(<App />);

    // Open Command Palette -> search 本机代理与内核设置
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const input = await screen.findByTestId('palette-input');
    fireEvent.change(input, { target: { value: 'localProxy' } });
    const settingsCmd = await within(screen.getByRole('dialog')).findByTestId(
      'palette-item-nav-settings-local-proxy',
    );
    fireEvent.click(settingsCmd);

    await screen.findByTestId('local-proxy-settings-tab', undefined, { timeout: 5000 });

    // Open Command Palette -> search route:proxy
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const input2 = await screen.findByTestId('palette-input');
    fireEvent.change(input2, { target: { value: 'route:proxy' } });
    const proxyCmd = await within(screen.getByRole('dialog')).findByTestId(
      'palette-item-nav-proxy',
    );
    fireEvent.click(proxyCmd);

    await screen.findByTestId('proxy-workbench', undefined, { timeout: 5000 });
  });

  it('pauses TitlebarProxyChip status updates while hidden and re-syncs on visibility wake', async () => {
    let statusCb: ((s: ProxyRuntimeStatus) => void) | null = null;
    const baseStatus = await ProxyApi.getStatus();
    const getStatusSpy = vi.spyOn(ProxyApi, 'getStatus').mockResolvedValue(baseStatus);
    vi.spyOn(ProxyApi, 'subscribeStatus').mockImplementation((cb) => {
      statusCb = cb;
      return () => {
        statusCb = null;
      };
    });

    render(<App />);
    const chip = await screen.findByTestId('titlebar-proxy-chip');
    expect(chip).toHaveAttribute('data-proxy-state', 'sysproxy');
    const callsBeforeHide = getStatusSpy.mock.calls.length;

    // Minimize / hide window
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    const stoppedStatus: ProxyRuntimeStatus = {
      ...baseStatus,
      running: false,
      state: 'stopped',
      systemProxyEnabled: false,
    };
    getStatusSpy.mockResolvedValue(stoppedStatus);

    act(() => {
      statusCb?.(stoppedStatus);
    });
    // Still shows pre-hidden state while hidden
    expect(screen.getByTestId('titlebar-proxy-chip')).toHaveAttribute('data-proxy-state', 'sysproxy');

    // Wake window -> flushes buffered status & re-syncs
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });

    await waitFor(() => {
      expect(screen.getByTestId('titlebar-proxy-chip')).toHaveAttribute('data-proxy-state', 'stopped');
      expect(getStatusSpy.mock.calls.length).toBeGreaterThan(callsBeforeHide);
    });
  });

  it('updates TitlebarProxyChip live via subscribeTraffic and preserves sparkline history across route changes', async () => {
    let trafficCb: ((s: ProxyTrafficSample) => void) | null = null;
    vi.spyOn(ProxyApi, 'subscribeTraffic').mockImplementation((cb) => {
      trafficCb = cb;
      return () => {
        trafficCb = null;
      };
    });

    render(<App />);
    const metrics = await screen.findByTestId('titlebar-proxy-chip-metrics');
    expect(metrics).toBeInTheDocument();

    act(() => {
      trafficCb?.({
        upRateBps: 512 * 1024,
        downRateBps: 2.5 * 1024 * 1024,
        timestampMs: 1001,
      });
    });

    await waitFor(() => {
      expect(screen.getByTestId('titlebar-proxy-chip-metrics')).toHaveTextContent(':7897 | 3.0M');
    });

    const histBeforeNav = getProxyTrafficHistorySnapshot();
    expect(histBeforeNav.downHistory[histBeforeNav.downHistory.length - 1]).toBe(2.5 * 1024 * 1024);

    // Navigate to Proxy -> away to Settings -> back to Proxy: sparkline store stays intact
    fireEvent.click(screen.getByTestId('nav-proxy'));
    await screen.findByTestId('proxy-workbench', undefined, { timeout: 5000 });
    fireEvent.click(screen.getByTestId('rail-settings'));
    await screen.findByTestId('settings-workspace', undefined, { timeout: 5000 });
    fireEvent.click(screen.getByTestId('nav-proxy'));
    await screen.findByTestId('proxy-workbench', undefined, { timeout: 5000 });

    const histAfterNav = getProxyTrafficHistorySnapshot();
    expect(histAfterNav.downHistory).toContain(2.5 * 1024 * 1024);
  });

  it('saves LocalProxySettingsTab without wiping uncommitted Appearance preview and unifies StorageAndRuntimeCard kernel download', async () => {
    resetStandaloneProxyApi({
      status: {
        running: false,
        state: 'stopped',
        kernelInstalled: false,
        kernelSource: 'missing',
        kernelVersion: '',
        kernelPath: '',
      },
    });
    const downloadKernelSpy = vi.spyOn(ProxyApi, 'downloadKernel');

    render(<App initialRoute="settings" />);

    // 1. Trigger uncommitted Appearance dark preview
    const darkPreset = await screen.findByTestId('preset-obsidian-charcoal-v2', undefined, {
      timeout: 5000,
    });
    fireEvent.click(darkPreset);
    await screen.findByTestId('hot-preview-banner');
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');

    // 2. Switch to Local Proxy settings tab, edit port & save -> Appearance dark preview MUST NOT be wiped
    fireEvent.click(screen.getByTestId('settings-tab-local-proxy'));
    const portInput = await screen.findByTestId('settings-mixed-port-input');
    fireEvent.change(portInput, { target: { value: '7899' } });
    fireEvent.click(screen.getByTestId('settings-proxy-save-btn'));
    await screen.findByTestId('local-proxy-settings-feedback');

    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
    fireEvent.click(screen.getByTestId('settings-nav-appearance'));
    await screen.findByTestId('hot-preview-banner');

    // 3. Switch to General -> StorageAndRuntimeCard sing-box download delegates to ProxyApi.downloadKernel
    fireEvent.click(screen.getByTestId('settings-nav-general'));
    const downloadBtn = await screen.findByTestId('settings-singbox-download-btn');
    fireEvent.click(downloadBtn);
    await waitFor(() => {
      expect(downloadKernelSpy).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('settings-singbox-status-badge').textContent).toContain('1.14.3');
    });
  });

  it('syncs TitlebarProxyChip and SFW stopped-state sidebar/cards when toggling core from ProxyWorkbench', async () => {
    render(<App />);
    const chip = await screen.findByTestId('titlebar-proxy-chip');
    expect(chip).toHaveAttribute('data-proxy-state', 'sysproxy');

    fireEvent.click(chip);
    await screen.findByTestId('proxy-workbench', undefined, { timeout: 5000 });
    await screen.findByTestId('proxy-card-upload');
    expect(screen.getByTestId('proxy-sysproxy-card')).toBeInTheDocument();

    // Stop core via authentic SFW toggle button
    fireEvent.click(screen.getByTestId('proxy-toggle-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('titlebar-proxy-chip')).toHaveAttribute('data-proxy-state', 'stopped');
      expect(screen.queryByTestId('proxy-card-upload')).not.toBeInTheDocument();
      expect(screen.queryByTestId('proxy-nav-groups')).not.toBeInTheDocument();
      expect(screen.getByTestId('proxy-card-profile')).toBeInTheDocument();
    });
  });
});
