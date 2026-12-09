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

describe('TrayPopoverApp', () => {
  afterEach(() => {
    cleanup();
    window.localStorage?.clear();
    document.documentElement.removeAttribute('data-theme');
    vi.restoreAllMocks();
  });

  it('renders stopped state cleanly with zero CJK in mono and starts proxy with System Proxy switch', async () => {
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
    });
    const shellApi = createMockShellApi();
    const settings = defaultSettings();

    const { container } = render(
      <TrayPopoverApp
        api={api}
        shellApi={shellApi}
        settingsApi={{ get: vi.fn().mockResolvedValue(settings) }}
        subscribeEvents={() => () => {}}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('tray-state-text')).toHaveTextContent('代理已停止');
    });

    expect(screen.getByTestId('tray-port-pill')).toHaveTextContent(':7897');
    expect(screen.getByTestId('tray-stopped-hint')).toBeInTheDocument();
    expect(screen.getByTestId('tray-up-rate')).toHaveTextContent('0B/s');
    expect(screen.getByTestId('tray-down-rate')).toHaveTextContent('0B/s');
    expect(screen.getByTestId('tray-conn-count')).toHaveTextContent('0');
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('tray-sysproxy-switch'));

    await waitFor(() => {
      expect(screen.getByTestId('tray-state-text')).toHaveTextContent('代理运行中');
      expect(screen.getByTestId('tray-sysproxy-sublabel')).toHaveTextContent('已开启');
      expect(screen.getByTestId('tray-node-select')).toBeInTheDocument();
    });
    assertZeroCjkInMono(container);
  });

  it('renders running+TUN+Service state, switches routing mode and selector node', async () => {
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
        startupMs: 240,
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

    const { container } = render(
      <TrayPopoverApp
        api={api}
        shellApi={shellApi}
        settingsApi={{ get: vi.fn().mockResolvedValue(defaultSettings()) }}
        subscribeEvents={() => () => {}}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('tray-startup-badge')).toHaveTextContent('240ms');
      expect(screen.getByTestId('tray-tun-sublabel')).toHaveTextContent('mixed | Service');
      expect(screen.getByTestId('tray-node-select')).toHaveTextContent('JP-Tokyo-01');
    });

    expect(screen.getByTestId('tray-up-rate')).toHaveTextContent('256K/s');
    expect(screen.getByTestId('tray-down-rate')).toHaveTextContent('12.5M/s');
    expect(screen.getByTestId('tray-conn-count')).toHaveTextContent('4');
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

  it('syncs theme and locale live on settings:updated and invokes shell navigation, Escape hide, and Quit', async () => {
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
      expect(screen.getByTestId('tray-quit-btn')).toHaveTextContent('Quit');
    });
    expect(hasCjk(container.textContent ?? '')).toBe(false);
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('tray-open-main-btn'));
    expect(shellApi.openMainWindow).toHaveBeenCalledWith('');

    fireEvent.click(screen.getByTestId('tray-nav-proxy'));
    expect(shellApi.openMainWindow).toHaveBeenCalledWith('proxy');

    fireEvent.click(screen.getByTestId('tray-nav-subscriptions'));
    expect(shellApi.openMainWindow).toHaveBeenCalledWith('subscriptions');

    fireEvent.click(screen.getByTestId('tray-nav-workflows'));
    expect(shellApi.openMainWindow).toHaveBeenCalledWith('workflows');

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(shellApi.hideTrayPopover).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('tray-quit-btn'));
    expect(shellApi.quitApp).toHaveBeenCalledTimes(1);
  });
});
