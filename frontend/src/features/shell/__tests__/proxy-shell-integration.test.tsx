import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { ProxyApi, type ProxyRuntimeStatus } from '@/lib/bridge';
import { resetStandaloneProxyApi } from '@/lib/proxy-standalone';
import {
  classifyPath,
  defaultSettings,
  normalizeLocalProxySettings,
  validateSettingsClient,
} from '@/lib/settings-schema';

describe('Local Proxy Shell, Settings & Schema Integration', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    resetStandaloneProxyApi();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
  });

  it('validates and classifies localProxy settings and normalizes partial objects safely', () => {
    const clean = defaultSettings();
    expect(clean.localProxy?.mixedPort).toBe(7897);
    expect(validateSettingsClient(clean).valid).toBe(true);

    // Partial legacy settings without localProxy remain valid
    const withoutProxy = { ...clean };
    delete withoutProxy.localProxy;
    expect(validateSettingsClient(withoutProxy).valid).toBe(true);

    // localProxy.* paths are low-risk (non-HITL)
    expect(classifyPath('localProxy')).toBe('low');
    expect(classifyPath('localProxy.mixedPort')).toBe('low');
    expect(classifyPath('localProxy.allowLan')).toBe('low');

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
    expect(normalized.lastMode).toBe('rule');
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
});
