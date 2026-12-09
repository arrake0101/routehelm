import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ensureLocaleLoaded, hasCjk } from '@/lib/i18n';
import { createStandaloneProxyApi } from '@/lib/proxy-standalone';
import { defaultSettings, type Settings } from '@/lib/settings-schema';
import { TrayPopoverApp, type TrayShellBridge } from '../TrayPopoverApp';

function assertZeroCjkInMono(container: HTMLElement): void {
  expect(container.textContent ?? '', 'Unexpected [non-ascii-redacted] in DOM').not.toContain(
    '[non-ascii-redacted]',
  );
  const monoEls = container.querySelectorAll('.mono, code, pre, kbd');
  for (const el of Array.from(monoEls)) {
    const text = el.textContent ?? '';
    expect(hasCjk(text), `Found CJK in mono/code/pre/kbd: "${text}"`).toBe(false);
    expect(/[^\x00-\x7f]/.test(text), `Found non-ASCII in mono/code/pre/kbd: "${text}"`).toBe(
      false,
    );
  }
}

function createMockShellApi(): TrayShellBridge & {
  openMainWindow: ReturnType<typeof vi.fn>;
  hideTrayPopover: ReturnType<typeof vi.fn>;
  quitApp: ReturnType<typeof vi.fn>;
  promptTunPrivilege: ReturnType<typeof vi.fn>;
} {
  return {
    openMainWindow: vi.fn().mockResolvedValue(undefined),
    hideTrayPopover: vi.fn().mockResolvedValue(undefined),
    quitApp: vi.fn().mockResolvedValue(undefined),
    promptTunPrivilege: vi.fn().mockResolvedValue(undefined),
  };
}

describe('TrayPopoverApp (Scheme B)', () => {
  afterEach(() => {
    cleanup();
    window.localStorage?.clear();
    document.documentElement.removeAttribute('data-theme');
    vi.restoreAllMocks();
  });

  it('renders Scheme B stopped state with zero quick-jump items, toggles power switch and clickable System Proxy row without double-firing', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: false,
        state: 'stopped',
        systemProxyEnabled: false,
        tunEnabled: false,
        tunMode: 'disabled',
        upRateBps: 0,
        downRateBps: 0,
        activeConnections: 0,
      },
      coreService: {
        installed: true,
        running: true,
        healthy: true,
      },
    });
    const shellApi = createMockShellApi();
    const startSpy = vi.spyOn(api, 'start');
    const stopSpy = vi.spyOn(api, 'stop');
    const setSysProxySpy = vi.spyOn(api, 'setSystemProxy');

    const { container } = render(
      <TrayPopoverApp
        api={api}
        shellApi={shellApi}
        settingsApi={{ get: vi.fn().mockResolvedValue(defaultSettings()) }}
        subscribeEvents={() => () => {}}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('tray-state-text')).toHaveTextContent('代理已停止');
      expect(screen.getByTestId('tray-service-subtitle')).toHaveTextContent('核心服务已就绪');
    });

    expect(screen.getByTestId('tray-port-pill')).toHaveTextContent(':7897');
    expect(screen.getByTestId('tray-profile-row')).toBeInTheDocument();
    expect(screen.getByTestId('tray-tun-sublabel')).toHaveTextContent('未开启');
    expect(screen.getByTestId('tray-open-main-btn')).toHaveTextContent('打开主窗口');
    expect(screen.getByTestId('tray-quit-btn')).toHaveTextContent('退出 RouteHelm');
    expect(screen.queryByTestId('tray-nav-proxy')).toBeNull();
    expect(screen.queryByTestId('tray-nav-subscriptions')).toBeNull();
    expect(screen.queryByTestId('tray-nav-workflows')).toBeNull();
    expect(screen.queryByTestId('tray-open-proxy-link')).toBeNull();
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('tray-sysproxy-row'));

    await waitFor(() => {
      expect(startSpy).toHaveBeenCalledTimes(1);
      expect(startSpy).toHaveBeenCalledWith({ systemProxy: true });
      expect(screen.getByTestId('tray-state-text')).toHaveTextContent('代理运行中');
      expect(screen.getByTestId('tray-node-select')).toBeInTheDocument();
    });
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('tray-sysproxy-switch'));

    await waitFor(() => {
      expect(setSysProxySpy).toHaveBeenCalledTimes(1);
      expect(setSysProxySpy).toHaveBeenCalledWith(false);
    });

    fireEvent.click(screen.getByTestId('tray-power-switch'));

    await waitFor(() => {
      expect(stopSpy).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('tray-state-text')).toHaveTextContent('代理已停止');
    });
    assertZeroCjkInMono(container);
  });

  it('renders running+TUN+Service state, inline speed line, segmented modes, single-row node selector, and clickable TUN row', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
        systemProxyEnabled: true,
        tunEnabled: true,
        tunMode: 'enabled',
        tunStack: 'mixed',
        runningViaService: true,
        serviceInstalled: true,
        serviceRunning: true,
        mode: 'Rule',
        modeList: ['Rule', 'Global', 'Direct'],
        upRateBps: 256 * 1024,
        downRateBps: 12.5 * 1024 * 1024,
        activeConnections: 4,
      },
      coreService: {
        installed: true,
        running: true,
        healthy: true,
      },
    });
    const shellApi = createMockShellApi();
    const setModeSpy = vi.spyOn(api, 'setMode');
    const selectNodeSpy = vi.spyOn(api, 'selectGroupNode');
    const setTunSpy = vi.spyOn(api, 'setTunMode');

    const { container } = render(
      <TrayPopoverApp
        api={api}
        shellApi={shellApi}
        settingsApi={{ get: vi.fn().mockResolvedValue(defaultSettings()) }}
        subscribeEvents={() => () => {}}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('tray-tun-sublabel')).toHaveTextContent('mixed | Service');
      expect(screen.getByTestId('tray-node-select')).toHaveTextContent('JP-Tokyo-01');
    });

    expect(screen.getByTestId('tray-up-rate')).toHaveTextContent('256K/s');
    expect(screen.getByTestId('tray-down-rate')).toHaveTextContent('12.5M/s');
    expect(screen.getByTestId('tray-selected-node-delay')).toHaveTextContent('36ms');
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('tray-mode-btn-global'));
    await waitFor(() => {
      expect(setModeSpy).toHaveBeenCalledWith('Global');
      expect(screen.getByTestId('tray-mode-btn-global')).toHaveAttribute('aria-checked', 'true');
    });

    fireEvent.click(screen.getByTestId('tray-node-select'));
    const nextOption = await screen.findByRole('option', { name: /US-West-Chain/i });
    fireEvent.pointerDown(nextOption);
    fireEvent.mouseDown(nextOption);
    fireEvent.pointerUp(nextOption);
    fireEvent.mouseUp(nextOption);
    fireEvent.click(nextOption);

    await waitFor(() => {
      expect(selectNodeSpy).toHaveBeenCalledWith('Strict', 'US-West-Chain');
      expect(screen.getByTestId('tray-node-select')).toHaveTextContent('US-West-Chain');
      expect(screen.getByTestId('tray-selected-node-delay')).toHaveTextContent('138ms');
    });

    fireEvent.click(screen.getByTestId('tray-tun-row'));
    await waitFor(() => {
      expect(setTunSpy).toHaveBeenCalledTimes(1);
      expect(setTunSpy).toHaveBeenCalledWith(false);
    });
    assertZeroCjkInMono(container);
  });

  it('redirects to main window Core Service prompt when toggling TUN without Core Service installed', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
        tunEnabled: false,
        tunMode: 'disabled',
        serviceInstalled: false,
        serviceRunning: false,
      },
      coreService: {
        installed: false,
        running: false,
        healthy: false,
      },
    });
    const shellApi = createMockShellApi();

    render(
      <TrayPopoverApp
        api={api}
        shellApi={shellApi}
        settingsApi={{ get: vi.fn().mockResolvedValue(defaultSettings()) }}
        subscribeEvents={() => () => {}}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('tray-tun-sublabel')).toHaveTextContent('需安装服务');
    });

    fireEvent.click(screen.getByTestId('tray-tun-switch'));

    await waitFor(() => {
      expect(shellApi.promptTunPrivilege).toHaveBeenCalledTimes(1);
      expect(shellApi.promptTunPrivilege).toHaveBeenCalledWith(
        expect.stringContaining('RouteHelm Core Service required'),
        false,
      );
    });
  });

  it('syncs theme and locale live on settings:updated, invokes Open RouteHelm / Escape / Quit, and omits all quick-jump buttons', async () => {
    await ensureLocaleLoaded('en-US');
    const api = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
      },
    });
    const shellApi = createMockShellApi();
    let emitEvent: ((ev: string, data: unknown) => void) | null = null;

    const { container } = render(
      <TrayPopoverApp
        api={api}
        shellApi={shellApi}
        settingsApi={{ get: vi.fn().mockResolvedValue(defaultSettings()) }}
        subscribeEvents={(handler) => {
          emitEvent = handler;
          return () => {
            emitEvent = null;
          };
        }}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('tray-state-text')).toHaveTextContent('代理运行中');
      expect(document.documentElement.getAttribute('data-theme')).toBe('light');
    });

    const darkEnSettings: Settings = {
      ...defaultSettings(),
      appearance: {
        ...defaultSettings().appearance,
        mode: 'dark',
        theme: 'obsidian-charcoal-v2',
      },
      ui: {
        ...defaultSettings().ui,
        locale: 'en-US',
      },
    };

    await act(async () => {
      emitEvent?.('settings:updated', darkEnSettings);
    });

    await waitFor(() => {
      expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
      expect(document.documentElement.lang).toBe('en-US');
      expect(screen.getByTestId('tray-state-text')).toHaveTextContent('Proxy Running');
      expect(screen.getByTestId('tray-open-main-btn')).toHaveTextContent('Open RouteHelm');
      expect(screen.getByTestId('tray-quit-btn')).toHaveTextContent('Quit RouteHelm');
    });
    expect(hasCjk(container.textContent ?? '')).toBe(false);
    assertZeroCjkInMono(container);

    expect(screen.queryByTestId('tray-nav-proxy')).toBeNull();
    expect(screen.queryByTestId('tray-nav-subscriptions')).toBeNull();
    expect(screen.queryByTestId('tray-nav-workflows')).toBeNull();
    expect(screen.queryByTestId('tray-open-proxy-link')).toBeNull();

    fireEvent.click(screen.getByTestId('tray-open-main-btn'));
    expect(shellApi.openMainWindow).toHaveBeenCalledWith('');

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(shellApi.hideTrayPopover).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('tray-quit-btn'));
    expect(shellApi.quitApp).toHaveBeenCalledTimes(1);
  });
});
