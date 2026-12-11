import fs from 'node:fs';
import path from 'node:path';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { hasCjk } from '@/lib/i18n';
import { createStandaloneProxyApi } from '@/lib/proxy-standalone';
import type { ConnectionsSnapshotDTO, ProxyLogEntry, ProxyMemorySample } from '@/lib/proxy-types';
import { resetRuntimeStores } from '@/lib/runtime-stores';
import { LocalProxySettingsTab } from '@/features/settings/LocalProxySettingsTab';
import { ProxyWorkbench } from '../ProxyWorkbench';
import { TitlebarProxyChip } from '../TitlebarProxyChip';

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

describe('ProxyWorkbench & Local Proxy UI', () => {
  afterEach(() => {
    cleanup();
    resetRuntimeStores();
    window.localStorage?.clear();
    vi.useRealTimers();
    vi.restoreAllMocks();
    Object.defineProperty(document, 'hidden', { configurable: true, value: false });
  });

  it('renders 6 runtime sub-views when running with groups and navigates cleanly', async () => {
    const api = createStandaloneProxyApi();
    const onOpenSettings = vi.fn();

    const { container } = render(
      <ProxyWorkbench
        locale="zh-CN"
        api={api}
        onOpenGlobalProxySettings={onOpenSettings}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-overview')).toBeInTheDocument();
      expect(within(screen.getByTestId('proxy-subnav')).getAllByRole('tab')).toHaveLength(6);
    });

    expect(screen.getByTestId('proxy-nav-overview')).toHaveTextContent('概述');
    expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('仪表');
    expect(screen.getByTestId('proxy-dashboard-items-btn')).toBeInTheDocument();
    expect(screen.getByTestId('proxy-sysproxy-card')).toBeInTheDocument();
    expect(screen.queryByTestId('proxy-antiloop-chip')).not.toBeInTheDocument();
    expect(screen.getByTestId('proxy-workbench').className).toContain('[container-type:inline-size]');
    expect(screen.getByTestId('proxy-workbench').className).not.toContain('@[640px]:flex-row');
    expect(screen.getByTestId('proxy-workbench-layout').className).toContain('@[640px]:flex-row');
    assertZeroCjkInMono(container);

    // Navigate through all 6 sub-views
    fireEvent.click(screen.getByTestId('proxy-nav-groups'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-groups')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('组');
      // Dashboard Items icon only visible on overview
      expect(screen.queryByTestId('proxy-dashboard-items-btn')).not.toBeInTheDocument();
    });
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('proxy-nav-connections'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-connections')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('连接');
    });
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('proxy-nav-rules'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-rules')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('规则');
    });
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('proxy-nav-logs'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-logs')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('日志');
    });
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('proxy-nav-tools'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-tools')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('工具');
    });
    assertZeroCjkInMono(container);

    // Settings button routes out to Global Settings
    fireEvent.click(screen.getByTestId('proxy-open-settings-btn'));
    expect(onOpenSettings).toHaveBeenCalledTimes(1);
  });

  it('hides Groups/Connections/Rules & runtime cards when stopped, uses icon-only Start button, and auto-redirects on stop', async () => {
    const api = createStandaloneProxyApi();
    const { container } = render(
      <ProxyWorkbench locale="zh-CN" api={api} initialView="connections" />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-connections')).toBeInTheDocument();
    });

    // Stop core -> auto-redirects to overview, hides runtime tabs & cards
    fireEvent.click(screen.getByTestId('proxy-toggle-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-sidebar-state-badge')).toHaveTextContent('已停止');
      expect(screen.getByTestId('proxy-view-overview')).toBeInTheDocument();
    });

    // Sidebar only renders Dashboard, Logs, Tools (3 tabs)
    const subnav = screen.getByTestId('proxy-subnav');
    expect(within(subnav).getAllByRole('tab')).toHaveLength(3);
    expect(screen.getByTestId('proxy-nav-overview')).toHaveTextContent('仪表');
    expect(screen.queryByTestId('proxy-nav-groups')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-nav-connections')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-nav-rules')).not.toBeInTheDocument();
    expect(screen.getByTestId('proxy-nav-logs')).toBeInTheDocument();
    expect(screen.getByTestId('proxy-nav-tools')).toBeInTheDocument();

    // Stopped Overview renders ONLY the Profile card
    expect(screen.getByTestId('proxy-card-profile')).toBeInTheDocument();
    expect(screen.queryByTestId('proxy-card-upload')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-card-download')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-card-status')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-card-connections')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-sysproxy-card')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-card-mode')).not.toBeInTheDocument();

    // Header right hides Reload, SysProxy switch, and Dashboard Items when stopped
    expect(screen.queryByTestId('proxy-reload-btn')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-header-sysproxy-switch')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-dashboard-items-btn')).not.toBeInTheDocument();

    // Stopped toggle button is icon-only (NO "Start"/"启动" text inside)
    const toggleBtn = screen.getByTestId('proxy-toggle-btn');
    expect(toggleBtn.textContent?.trim()).toBe('');
    expect(toggleBtn).not.toBeDisabled();
    assertZeroCjkInMono(container);

    // Start again -> restores running tabs and cards
    fireEvent.click(toggleBtn);
    await waitFor(() => {
      expect(screen.getByTestId('proxy-sidebar-state-badge')).toHaveTextContent('运行中');
      expect(screen.getByTestId('proxy-card-upload')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-sysproxy-card')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-nav-overview')).toHaveTextContent('概述');
    });
  });

  it('hides Groups tab when running with hasGroups=false and auto-redirects if initialView is groups', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
        hasGroups: false,
        groupCount: 0,
      },
      groups: [],
    });

    render(<ProxyWorkbench locale="zh-CN" api={api} initialView="groups" />);

    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-overview')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('proxy-nav-groups')).not.toBeInTheDocument();
    expect(screen.getByTestId('proxy-nav-connections')).toBeInTheDocument();
    expect(screen.getByTestId('proxy-nav-rules')).toBeInTheDocument();
  });

  it('supports config-driven modeList: hides when len<=1, renders custom modes <=4, and Select when >4', async () => {
    // 1. len <= 1 -> Mode card completely hidden
    const apiSingle = createStandaloneProxyApi({
      status: { running: true, state: 'running', mode: 'Rule', modeList: ['Rule'] },
    });
    render(<ProxyWorkbench locale="zh-CN" api={apiSingle} />);
    await waitFor(() => {
      expect(screen.getByTestId('proxy-card-upload')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('proxy-card-mode')).not.toBeInTheDocument();
    cleanup();

    // 2. Custom modes (len 3) -> segmented buttons with case-insensitive matching
    const apiCustom = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
        mode: 'gaming',
        modeList: ['Gaming', 'CN', 'Rule'],
      },
    });
    const modeSpy = vi.spyOn(apiCustom, 'setMode');
    const { container } = render(<ProxyWorkbench locale="zh-CN" api={apiCustom} />);
    await waitFor(() => {
      expect(screen.getByTestId('proxy-card-mode')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-mode-gaming')).toHaveAttribute('aria-checked', 'true');
    });
    fireEvent.click(screen.getByTestId('proxy-mode-cn'));
    await waitFor(() => {
      expect(modeSpy).toHaveBeenCalledWith('CN');
      expect(screen.getByTestId('proxy-mode-cn')).toHaveAttribute('aria-checked', 'true');
    });
    assertZeroCjkInMono(container);
    cleanup();

    // 3. > 4 modes -> Select dropdown fallback
    const apiMany = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
        mode: 'Rule',
        modeList: ['Rule', 'Global', 'Direct', 'Gaming', 'CN'],
      },
    });
    render(<ProxyWorkbench locale="zh-CN" api={apiMany} />);
    await waitFor(() => {
      expect(screen.getByTestId('proxy-mode-select')).toBeInTheDocument();
      expect(screen.queryByTestId('proxy-mode-track')).not.toBeInTheDocument();
    });
  });

  it('customizes Dashboard Items visibility, order, and reset persisted to localStorage', async () => {
    const api = createStandaloneProxyApi();
    render(<ProxyWorkbench locale="zh-CN" api={api} />);

    await waitFor(() => {
      expect(screen.getByTestId('proxy-dashboard-items-btn')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('proxy-dashboard-items-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-dashboard-items-dialog')).toBeInTheDocument();
    });

    // Profile card toggle is pinned/disabled
    expect(screen.getByTestId('proxy-dash-toggle-profile')).toHaveAttribute('aria-disabled', 'true');

    // Disable upload card -> disappears from overview
    fireEvent.click(screen.getByTestId('proxy-dash-toggle-uploadTraffic'));
    await waitFor(() => {
      expect(screen.queryByTestId('proxy-card-upload')).not.toBeInTheDocument();
      expect(screen.getByTestId('proxy-card-download')).toBeInTheDocument();
    });
    expect(window.localStorage.getItem('rh-proxy-dashboard-cards')).toContain('"enabled":false');

    // Reset default -> upload card returns
    fireEvent.click(screen.getByTestId('proxy-dash-reset-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-card-upload')).toBeInTheDocument();
    });
  });

  it('supports Remote URL profile creation, manual refresh, and Edit/View JSON dialog', async () => {
    const api = createStandaloneProxyApi();
    const createSpy = vi.spyOn(api, 'createManagedProfile');
    const refreshSpy = vi.spyOn(api, 'refreshRemoteProfile');
    const getContentSpy = vi.spyOn(api, 'getProfileContent');
    const updateSpy = vi.spyOn(api, 'updateManagedProfile');
    const onEditRouting = vi.fn();

    const { container } = render(
      <ProxyWorkbench locale="zh-CN" api={api} onEditRoutingPolicy={onEditRouting} />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-card-profile')).toBeInTheDocument();
    });

    // Built-in subscription profile shows Edit Routing button
    fireEvent.click(screen.getByTestId('proxy-edit-routing-btn'));
    expect(onEditRouting).toHaveBeenCalledTimes(1);

    // Open New Profile dialog -> create Remote URL profile
    fireEvent.click(screen.getByTestId('proxy-add-profile-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-add-profile-dialog')).toBeInTheDocument();
    });

    fireEvent.change(screen.getByTestId('proxy-add-name'), {
      target: { value: 'my-remote-sub' },
    });
    fireEvent.change(screen.getByTestId('proxy-add-remote-url'), {
      target: { value: 'https://sub.example.com/sing-box.json' },
    });
    fireEvent.change(screen.getByTestId('proxy-add-interval'), {
      target: { value: '30' },
    });
    fireEvent.click(screen.getByTestId('proxy-add-profile-submit'));

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith({
        type: 'remote',
        name: 'my-remote-sub',
        remoteUrl: 'https://sub.example.com/sing-box.json',
        autoUpdate: true,
        autoUpdateIntervalMinutes: 30,
      });
      expect(screen.getByTestId('proxy-profile-type-badge')).toHaveTextContent('远程 URL');
      expect(screen.getByTestId('proxy-refresh-remote-btn')).toBeInTheDocument();
    });

    // Click Update remote profile
    fireEvent.click(screen.getByTestId('proxy-refresh-remote-btn'));
    await waitFor(() => {
      expect(refreshSpy).toHaveBeenCalledTimes(1);
    });

    // Open Edit / View JSON modal
    fireEvent.click(screen.getByTestId('proxy-edit-profile-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-edit-profile-dialog')).toBeInTheDocument();
      expect(getContentSpy).toHaveBeenCalledTimes(1);
    });
    const contentArea = screen.getByTestId('proxy-edit-content') as HTMLTextAreaElement;
    expect(contentArea.readOnly).toBe(true);

    fireEvent.change(screen.getByTestId('proxy-edit-name'), {
      target: { value: 'my-remote-renamed' },
    });
    fireEvent.click(screen.getByTestId('proxy-edit-profile-submit'));
    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'my-remote-renamed',
        }),
      );
    });
    assertZeroCjkInMono(container);
  });

  it('shows actionable missing-kernel banner and triggers 1-click download', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: false,
        state: 'stopped',
        kernelInstalled: false,
        kernelSource: 'missing',
        kernelVersion: '',
        kernelPath: '',
      },
    });
    const downloadSpy = vi.spyOn(api, 'downloadKernel');

    render(<ProxyWorkbench locale="zh-CN" api={api} />);

    await waitFor(() => {
      expect(screen.getByTestId('proxy-missing-kernel-banner')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-toggle-btn')).toBeDisabled();
    });

    fireEvent.click(screen.getByTestId('proxy-banner-download-kernel'));

    await waitFor(() => {
      expect(downloadSpy).toHaveBeenCalledTimes(1);
      expect(screen.queryByTestId('proxy-missing-kernel-banner')).not.toBeInTheDocument();
    });
  });

  it('shows port conflict alert banner when lastError reports occupied port', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: false,
        state: 'error',
        lastError: 'mixed port 7897 is already in use',
      },
    });

    render(
      <ProxyWorkbench
        locale="zh-CN"
        api={api}
        onOpenGlobalProxySettings={vi.fn()}
      />,
    );

    await waitFor(() => {
      const banner = screen.getByTestId('proxy-error-banner');
      expect(banner).toBeInTheDocument();
      expect(banner).toHaveTextContent('本地 Mixed 监听端口已被占用');
    });
  });

  it('renders Groups count badge, collapsed colored latency dot-grid, full-contrast URLTest, and node switch/URLTest', async () => {
    const api = createStandaloneProxyApi({
      groups: [
        {
          name: 'Strict',
          type: 'selector',
          now: 'JP-Tokyo-01',
          all: ['JP-Tokyo-01', 'US-West-Chain'],
          nodes: [
            {
              name: 'JP-Tokyo-01',
              type: 'vless / Reality',
              delayMs: 36,
              selfHosted: true,
              hostId: 'host-jp-tokyo-01',
              probeOnline: true,
              quotaPct: 24.5,
            },
            {
              name: 'US-West-Chain',
              type: 'shadowsocks',
              delayMs: 1100,
              selfHosted: true,
              hostId: 'host-us-west-02',
              probeOnline: true,
              quotaPct: 41.2,
            },
          ],
        },
        {
          name: '🇯🇵 Auto-Best',
          type: 'urltest',
          now: '🇯🇵 JP-01',
          all: ['🇯🇵 JP-01', '🇭🇰 HK-02'],
          nodes: [
            {
              name: '🇯🇵 JP-01',
              type: 'vless',
              delayMs: 32,
              selfHosted: true,
              hostId: 'host-jp',
              probeOnline: true,
            },
            {
              name: '🇭🇰 HK-02',
              type: 'hysteria2',
              delayMs: 1620,
              selfHosted: false,
            },
          ],
        },
      ],
    });
    const selectNodeSpy = vi.spyOn(api, 'selectGroupNode');
    const testNodeSpy = vi.spyOn(api, 'testNodeDelay');
    const testGroupSpy = vi.spyOn(api, 'testGroupDelay');
    const onJumpToHost = vi.fn();

    const { container } = render(
      <ProxyWorkbench
        locale="zh-CN"
        api={api}
        initialView="groups"
        onJumpToHost={onJumpToHost}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-group-Strict')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-group-count-Strict')).toHaveTextContent('2');
      expect(screen.getByTestId('proxy-strict-badge')).toBeInTheDocument();
    });

    // Normalized proxyDisplayType strings rendered
    expect(screen.getByTestId('proxy-group-Strict')).toHaveTextContent('Shadowsocks');
    expect(screen.getByTestId('proxy-group-🇯🇵 Auto-Best')).toHaveTextContent('URLTest');
    expect(screen.getByTestId('proxy-group-🇯🇵 Auto-Best')).toHaveTextContent('Hysteria2');

    // URLTest node is NOT dimmed with opacity-85 and remains disabled on click
    const urltestNode = screen.getByTestId('proxy-node-🇯🇵 Auto-Best-🇭🇰 HK-02');
    expect(urltestNode).toBeDisabled();
    expect(urltestNode.parentElement?.className ?? '').not.toContain('opacity-85');
    fireEvent.click(urltestNode);
    expect(selectNodeSpy).not.toHaveBeenCalled();

    // Collapse Strict group -> renders colored latency dot-grid with tooltip & white center dot on selected
    fireEvent.click(screen.getByTestId('proxy-group-toggle-Strict'));
    const dotGrid = await screen.findByTestId('proxy-group-dotgrid-Strict');
    expect(dotGrid).toBeInTheDocument();
    const selectedDot = screen.getByTestId('proxy-group-dot-Strict-JP-Tokyo-01');
    expect(selectedDot).toHaveAttribute('data-selected', 'true');
    expect(selectedDot).toHaveAttribute('title', 'JP-Tokyo-01 (36ms)');
    expect(screen.getByTestId('proxy-group-dot-Strict-US-West-Chain').className).toContain(
      'bg-[var(--rh-warning)]',
    );

    // Re-expand and test node switch / ping / host jump
    fireEvent.click(screen.getByTestId('proxy-group-toggle-Strict'));
    fireEvent.click(screen.getByTestId('proxy-node-Strict-US-West-Chain'));
    await waitFor(() => {
      expect(selectNodeSpy).toHaveBeenCalledWith('Strict', 'US-West-Chain');
    });

    fireEvent.click(screen.getByTestId('proxy-node-rtt-JP-Tokyo-01'));
    await waitFor(() => {
      expect(testNodeSpy).toHaveBeenCalledWith('JP-Tokyo-01');
    });

    fireEvent.click(screen.getByTestId('proxy-group-ping-Strict'));
    await waitFor(() => {
      expect(testGroupSpy).toHaveBeenCalledWith('Strict');
    });

    fireEvent.click(screen.getByTestId('proxy-node-host-JP-Tokyo-01'));
    expect(onJumpToHost).toHaveBeenCalledWith('host-jp-tokyo-01');
    assertZeroCjkInMono(container);
  });

  it('supports Connection All filter, sort selector, structured search, live rates, and enriched detail dialog', async () => {
    const api = createStandaloneProxyApi();
    const closeSpy = vi.spyOn(api, 'closeConnection');
    const closeAllSpy = vi.spyOn(api, 'closeAllConnections');

    const { container } = render(
      <ProxyWorkbench locale="zh-CN" api={api} initialView="connections" />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-conn-row-conn-1')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-conn-rate-conn-1')).toBeInTheDocument();
    });

    // Switch to All tab -> sees both active and closed connections
    fireEvent.click(screen.getByTestId('proxy-conn-tab-all'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-conn-row-conn-1')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-conn-row-conn-closed-1')).toBeInTheDocument();
    });

    // Multi-token structured search (network: + outbound: + process:)
    fireEvent.change(screen.getByTestId('proxy-conn-search'), {
      target: { value: 'network:tcp outbound:JP-Tokyo process:Code.exe' },
    });
    expect(screen.getByTestId('proxy-conn-row-conn-1')).toBeInTheDocument();
    expect(screen.queryByTestId('proxy-conn-row-conn-2')).not.toBeInTheDocument();
    expect(screen.queryByTestId('proxy-conn-row-conn-closed-1')).not.toBeInTheDocument();

    // Open metadata dialog -> shows Inbound & Outbound
    fireEvent.click(screen.getByTestId('proxy-conn-row-conn-1'));
    await waitFor(() => {
      const dlg = screen.getByTestId('proxy-conn-detail-dialog');
      expect(dlg).toHaveTextContent('mixed/mixed-in');
      expect(dlg).toHaveTextContent('JP-Tokyo-01');
    });
    fireEvent.click(within(screen.getByTestId('proxy-conn-detail-dialog')).getByText('完成'));

    // Clear search and test sort by total traffic -> conn-3 (49.3MB) ranks first
    fireEvent.change(screen.getByTestId('proxy-conn-search'), { target: { value: '' } });
    fireEvent.click(screen.getByTestId('proxy-conn-sort'));
    fireEvent.click(await screen.findByTestId('proxy-conn-sort-total'));
    await waitFor(() => {
      const rows = within(screen.getByTestId('proxy-conn-table')).getAllByRole('row');
      expect(rows[1]).toHaveAttribute('data-testid', 'proxy-conn-row-conn-3');
    });

    // Close single and close all
    fireEvent.click(screen.getByTestId('proxy-conn-close-conn-1'));
    await waitFor(() => {
      expect(closeSpy).toHaveBeenCalledWith('conn-1');
    });
    fireEvent.click(screen.getByTestId('proxy-conn-close-all'));
    await waitFor(() => {
      expect(closeAllSpy).toHaveBeenCalledTimes(1);
    });
    assertZeroCjkInMono(container);
  });

  it('freezes logs snapshot while paused, highlights search matches, supports TRACE/Copy/Export, and runs STUN + SimulateRoute in Tools', async () => {
    let logCb: ((entry: ProxyLogEntry) => void) | null = null;
    const baseApi = createStandaloneProxyApi({
      logs: [
        {
          timestamp: '+0800 2026-12-04 06:11:50',
          level: 'trace',
          payload: 'trace-packet-seq-1',
        },
        {
          timestamp: '+0800 2026-12-04 06:12:00',
          level: 'info',
          payload: 'outbound[🇯🇵 日本节点]: connected to api.anthropic.com:443',
        },
      ],
    });
    const api = {
      ...baseApi,
      subscribeLogs: (cb: (entry: ProxyLogEntry) => void) => {
        logCb = cb;
        return () => {
          logCb = null;
        };
      },
    };
    const simSpy = vi.spyOn(api, 'simulateRoute');
    const stunSpy = vi.spyOn(api, 'runStunTest');

    const { container } = render(<ProxyWorkbench locale="zh-CN" api={api} initialView="logs" />);

    await waitFor(() => {
      const pre = screen.getByTestId('proxy-logs-pre');
      expect(pre.textContent).toContain('api.anthropic.com:443');
      expect(pre.textContent).toContain('🇯🇵 日本节点');
    });

    // Switch to TRACE level to reveal trace log
    fireEvent.click(screen.getByTestId('proxy-log-level-trace'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-logs-pre')).toHaveTextContent('trace-packet-seq-1');
    });

    // Search highlights matches via <mark>
    fireEvent.change(screen.getByTestId('proxy-logs-search'), {
      target: { value: 'anthropic' },
    });
    const marks = screen.getByTestId('proxy-logs-pre').querySelectorAll('mark');
    expect(marks.length).toBeGreaterThan(0);
    expect(marks[0].textContent).toBe('anthropic');
    fireEvent.change(screen.getByTestId('proxy-logs-search'), { target: { value: '' } });

    // Pause freezes visible snapshot even when new logs arrive
    fireEvent.click(screen.getByTestId('proxy-logs-pause'));
    act(() => {
      logCb?.({
        timestamp: '+0800 2026-12-04 06:12:30',
        level: 'info',
        payload: 'arrived-while-paused',
      });
    });
    expect(screen.getByTestId('proxy-logs-pre')).not.toHaveTextContent('arrived-while-paused');

    // Resume reveals buffered log
    fireEvent.click(screen.getByTestId('proxy-logs-pause'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-logs-pre')).toHaveTextContent('arrived-while-paused');
    });

    // Copy & Export buttons exist
    expect(screen.getByTestId('proxy-logs-copy')).toBeInTheDocument();
    expect(screen.getByTestId('proxy-logs-export')).toBeInTheDocument();
    assertZeroCjkInMono(container);

    // Switch to Tools -> 2-section layout with Connectivity, STUN NAT, SimulateRoute, Anti-Loop
    fireEvent.click(screen.getByTestId('proxy-nav-tools'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-tools-section-network')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-tools-section-routehelm')).toBeInTheDocument();
    });
    const toolsView = screen.getByTestId('proxy-view-tools');
    expect(toolsView.textContent).not.toContain('RFC 5780');
    expect(toolsView.textContent).not.toContain('SimulateRoute');
    expect(toolsView.textContent).not.toContain('自动同步');

    fireEvent.click(screen.getByTestId('proxy-tools-check-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-check-anthropic')).toHaveTextContent('ms');
    });

    // Run STUN NAT test
    fireEvent.click(screen.getByTestId('proxy-stun-run-btn'));
    await waitFor(() => {
      expect(stunSpy).toHaveBeenCalledWith('stun.l.google.com:19302');
      const stunRes = screen.getByTestId('proxy-stun-result');
      expect(stunRes).toHaveTextContent('203.0.113.42:54321');
      expect(stunRes).toHaveTextContent('Full Cone');
    });

    // Run SimulateRoute
    fireEvent.change(screen.getByTestId('proxy-sim-input'), {
      target: { value: 'api.anthropic.com' },
    });
    fireEvent.click(screen.getByTestId('proxy-sim-run-btn'));
    await waitFor(() => {
      expect(simSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          routingProfileId: 'rp_official_tiered',
          target: 'api.anthropic.com',
        }),
      );
      expect(screen.getByTestId('proxy-sim-result')).toHaveTextContent('STRICT');
    });
    assertZeroCjkInMono(container);
  });

  it('handles 0-profile empty state, disables Start button, and dismisses backend lastError', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: false,
        state: 'error',
        lastError: 'dial tcp 127.0.0.1:7897: bind failed',
        activeSourceKind: 'subscription_profile',
        activeProfileId: '',
        activeProfileName: '',
      },
      subscriptionProfiles: [],
      externalProfiles: [],
    });

    render(<ProxyWorkbench locale="zh-CN" api={api} />);
    await waitFor(() => {
      expect(screen.getByTestId('proxy-error-banner')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-profile-empty-state')).toBeInTheDocument();
    });

    // Start button disabled when 0 profiles exist
    expect(screen.getByTestId('proxy-toggle-btn')).toBeDisabled();
    expect(screen.getByTestId('proxy-sidebar-state-badge')).toHaveTextContent('异常');

    // Dismiss button cleanly hides backend status.lastError banner
    fireEvent.click(screen.getByTestId('proxy-error-dismiss'));
    expect(screen.queryByTestId('proxy-error-banner')).not.toBeInTheDocument();
  });

  it('renders transitioning spinner pill during starting/stopping state', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: false,
        state: 'starting',
      },
    });
    render(<ProxyWorkbench locale="zh-CN" api={api} />);
    await waitFor(() => {
      expect(screen.getByTestId('proxy-toggle-spinner')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-toggle-btn')).toBeDisabled();
    });
  });

  it('live-updates memory and connections via subscribeMemory/subscribeConnections', async () => {
    let memoryCb: ((sample: ProxyMemorySample) => void) | null = null;
    let connCb: ((snap: ConnectionsSnapshotDTO) => void) | null = null;
    const baseApi = createStandaloneProxyApi();
    const api = {
      ...baseApi,
      subscribeMemory: (cb: (sample: ProxyMemorySample) => void) => {
        memoryCb = cb;
        return () => {
          memoryCb = null;
        };
      },
      subscribeConnections: (cb: (snap: ConnectionsSnapshotDTO) => void) => {
        connCb = cb;
        return () => {
          connCb = null;
        };
      },
    };

    render(<ProxyWorkbench locale="zh-CN" api={api} />);
    await waitFor(() => {
      expect(screen.getByTestId('proxy-overview-memory')).toBeInTheDocument();
    });

    act(() => {
      memoryCb?.({ memoryBytes: 128 * 1024 * 1024 });
    });
    expect(screen.getByTestId('proxy-overview-memory')).toHaveTextContent('128 MB');

    const pushedSnap: ConnectionsSnapshotDTO = {
      uploadTotal: 1024,
      downloadTotal: 2048,
      active: [
        {
          id: 'conn-live-1',
          host: 'live.example.com',
          destinationIp: '1.1.1.1',
          destinationPort: '443',
          network: 'tcp',
          type: 'HTTPS',
          process: 'curl.exe',
          processPath: 'C:/Windows/System32/curl.exe',
          rule: 'Final',
          rulePayload: '',
          chains: ['🇯🇵 JP-01'],
          uploadBytes: 512,
          downloadBytes: 1024,
          start: '2026-12-04T08:00:00Z',
          closed: false,
        },
      ],
      closed: [],
    };
    act(() => {
      connCb?.(pushedSnap);
    });
    expect(screen.getByTestId('proxy-overview-active-connections')).toHaveTextContent('1');
  });

  it('ticks uptimeSec live every second while running', async () => {
    vi.useFakeTimers();
    const now = new Date('2026-12-04T09:00:10Z').getTime();
    vi.setSystemTime(now);
    const api = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
        startedAt: '2026-12-04T09:00:00Z',
        uptimeSec: 10,
      },
    });

    render(<ProxyWorkbench locale="zh-CN" api={api} />);
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(screen.getByTestId('proxy-uptime-text')).toHaveTextContent('00:00:10');

    act(() => {
      vi.advanceTimersByTime(3000);
    });
    expect(screen.getByTestId('proxy-uptime-text')).toHaveTextContent('00:00:13');
  });

  it('renders TitlebarProxyChip cleanly in running and stopped states with zero CJK in .mono', async () => {
    const api = createStandaloneProxyApi();
    const runningStatus = await api.getStatus();
    const onClick = vi.fn();

    const { container, rerender } = render(
      <TitlebarProxyChip status={runningStatus} locale="zh-CN" onClick={onClick} />,
    );

    const chip = screen.getByTestId('titlebar-proxy-chip');
    expect(chip).toHaveAttribute('data-proxy-state', 'sysproxy');
    expect(chip).toHaveTextContent('系统代理');
    const metrics = screen.getByTestId('titlebar-proxy-chip-metrics');
    expect(metrics).toHaveTextContent(':7897 |');
    assertZeroCjkInMono(container);

    fireEvent.click(chip);
    expect(onClick).toHaveBeenCalledTimes(1);

    rerender(
      <TitlebarProxyChip
        status={{ ...runningStatus, running: false, state: 'stopped', systemProxyEnabled: false }}
        locale="zh-CN"
      />,
    );
    expect(screen.getByTestId('titlebar-proxy-chip')).toHaveTextContent('代理已停止');
    assertZeroCjkInMono(container);

    rerender(
      <TitlebarProxyChip
        status={{
          ...runningStatus,
          running: true,
          systemProxyEnabled: false,
          tunEnabled: true,
          tunMode: 'enabled',
          tunStack: 'mixed',
          tunInterface: 'RouteHelmTun',
        }}
        locale="zh-CN"
      />,
    );
    const tunChip = screen.getByTestId('titlebar-proxy-chip');
    expect(tunChip).toHaveAttribute('data-proxy-state', 'tun');
    expect(tunChip).toHaveTextContent('TUN 代理');
    expect(tunChip.getAttribute('title')).toContain('mixed/RouteHelmTun');
    assertZeroCjkInMono(container);

    rerender(
      <TitlebarProxyChip
        status={{
          ...runningStatus,
          running: true,
          systemProxyEnabled: true,
          tunEnabled: true,
          tunMode: 'enabled',
          tunStack: 'mixed',
          tunInterface: 'RouteHelmTun',
        }}
        locale="zh-CN"
      />,
    );
    expect(screen.getByTestId('titlebar-proxy-chip')).toHaveAttribute('data-proxy-state', 'tun');
    expect(screen.getByTestId('titlebar-proxy-chip')).toHaveTextContent('TUN + 代理');
    assertZeroCjkInMono(container);
  });

  it('handles TUN toggle privilege prompt -> 1-click Core Service install -> automatic TUN retry', async () => {
    const api = createStandaloneProxyApi({
      coreService: {
        supported: true,
        installed: false,
        running: false,
        healthy: false,
        platform: 'windows',
        elevationMethod: 'uac',
        needsUpgrade: false,
      },
    });
    const setTunSpy = vi.spyOn(api, 'setTunMode');
    const installSvcSpy = vi.spyOn(api, 'installCoreService');

    const { container } = render(<ProxyWorkbench locale="zh-CN" api={api} />);

    await waitFor(() => {
      expect(screen.getByTestId('proxy-tun-card')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-overview-install-service-btn')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('proxy-overview-tun-switch'));
    await waitFor(() => {
      expect(setTunSpy).toHaveBeenCalledWith(true);
      expect(screen.getByTestId('proxy-tun-elevation-dialog')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('proxy-tun-install-and-enable-btn'));
    await waitFor(() => {
      expect(installSvcSpy).toHaveBeenCalledTimes(1);
      expect(setTunSpy).toHaveBeenCalledTimes(2);
      expect(screen.queryByTestId('proxy-tun-elevation-dialog')).not.toBeInTheDocument();
      expect(screen.getByTestId('proxy-tun-priv-badge')).toHaveTextContent('Service');
      expect(screen.getByTestId('proxy-tun-stack-iface')).toHaveTextContent('mixed | RouteHelmTun');
      expect(screen.getByTestId('proxy-tun-startup-badge')).toHaveTextContent('ms');
    });
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('proxy-dashboard-items-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-dash-toggle-tunMode')).toBeInTheDocument();
    });
  });

  it('renders LocalProxySettingsTab with CJK-safe kernel path, Core Service lifecycle, TUN settings save, and rule-set cache warmup', async () => {
    const api = createStandaloneProxyApi({
      status: {
        kernelPath: 'C:/用户/桌面/sing-box.exe',
      },
      coreService: {
        supported: true,
        installed: false,
        running: false,
        healthy: false,
        platform: 'windows',
        elevationMethod: 'uac',
        needsUpgrade: false,
      },
    });
    const saveSpy = vi.spyOn(api, 'saveSettings');
    const clearSpy = vi.spyOn(api, 'clearKernelCache');
    const installSvcSpy = vi.spyOn(api, 'installCoreService');
    const warmupSpy = vi.spyOn(api, 'warmupRuleSetCache');

    const { container } = render(<LocalProxySettingsTab locale="zh-CN" api={api} />);

    await waitFor(() => {
      expect(screen.getByTestId('local-proxy-kernel-card')).toBeInTheDocument();
      expect(screen.getByTestId('local-proxy-tun-card')).toBeInTheDocument();
      expect(screen.getByTestId('settings-kernel-path-display')).toHaveTextContent(
        'C:/用户/桌面/sing-box.exe',
      );
    });

    expect(screen.getByTestId('settings-kernel-path-display').className).not.toContain('mono');
    assertZeroCjkInMono(container);

    fireEvent.click(screen.getByTestId('settings-service-install-btn'));
    await waitFor(() => {
      expect(installSvcSpy).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('settings-service-status-badge')).toHaveTextContent('已运行');
      expect(screen.getByTestId('settings-service-restart-btn')).toBeInTheDocument();
      expect(screen.getByTestId('settings-service-uninstall-btn')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('settings-warmup-cache-btn'));
    await waitFor(() => {
      expect(warmupSpy).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByTestId('settings-clear-cache-btn'));
    await waitFor(() => {
      expect(clearSpy).toHaveBeenCalledTimes(1);
    });

    fireEvent.change(screen.getByTestId('settings-mixed-port-input'), {
      target: { value: '7898' },
    });
    fireEvent.click(screen.getByTestId('settings-tun-mode-switch'));
    fireEvent.change(screen.getByTestId('settings-tun-mtu-input'), {
      target: { value: '1500' },
    });
    fireEvent.change(screen.getByTestId('settings-tun-interface-input'), {
      target: { value: 'RouteHelmTun' },
    });
    fireEvent.change(screen.getByTestId('settings-tun-exclude-processes-input'), {
      target: { value: 'steam.exe, discord.exe' },
    });
    fireEvent.click(screen.getByTestId('settings-proxy-save-btn'));
    await waitFor(() => {
      expect(saveSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          mixedPort: 7898,
          tunMode: 'enabled',
          tunMtu: 1500,
          tunInterfaceName: 'RouteHelmTun',
          tunExcludeProcesses: ['steam.exe', 'discord.exe'],
        }),
      );
    });
    assertZeroCjkInMono(container);
  });

  it('supports SFW-style built-in subscription profile manual refresh, auto-update settings modal, and quiet new-version hint without disturbing running proxy', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: true,
        state: 'running',
        activeSourceKind: 'subscription_profile',
        activeProfileId: 'sp_desktop_claude',
        activeProfileName: 'claude (Desktop Primary · 14 Nodes)',
        activeProfileVersion: 1,
        latestPublishedVersion: 3,
        activeProfileLastUpdated: '2026-12-03T18:00:00Z',
        activeProfileAutoUpdate: false,
        activeProfileAutoUpdateInterval: 60,
      },
    });
    const refreshBuiltinSpy = vi.spyOn(api, 'refreshBuiltinProfile');
    const updateSettingsSpy = vi.spyOn(api, 'updateBuiltinProfileSettings');

    const { container } = render(<ProxyWorkbench locale="zh-CN" api={api} />);

    await waitFor(() => {
      expect(screen.getByTestId('proxy-card-profile')).toBeInTheDocument();
    });

    // Shows version, last updated, auto-update status, and quiet inline hint when latest > active
    expect(screen.getByTestId('proxy-builtin-version').textContent).toContain('v1');
    expect(screen.getByTestId('proxy-builtin-auto-status').textContent).toContain('自动更新：关');
    expect(screen.getByTestId('proxy-profile-update-hint').textContent).toContain('发布中心有新版 v3');

    // Open SFW-style Edit Built-in Profile modal & save auto-update settings
    fireEvent.click(screen.getByTestId('proxy-edit-builtin-btn'));
    expect(await screen.findByTestId('proxy-edit-builtin-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('proxy-builtin-auto-update'));
    fireEvent.change(screen.getByTestId('proxy-builtin-interval'), { target: { value: '30' } });
    fireEvent.click(screen.getByTestId('proxy-builtin-edit-submit'));
    await waitFor(() => {
      expect(updateSettingsSpy).toHaveBeenCalledWith('sp_desktop_claude', true, 30);
      expect(screen.getByTestId('proxy-builtin-auto-status').textContent).toContain('自动更新：开');
    });

    // Click manual "更新订阅" button -> refreshes snapshot to v3 & clears quiet hint
    fireEvent.click(screen.getByTestId('proxy-refresh-builtin-btn'));
    await waitFor(() => {
      expect(refreshBuiltinSpy).toHaveBeenCalledWith('sp_desktop_claude');
      expect(screen.getByTestId('proxy-builtin-version').textContent).toContain('v3');
      expect(screen.queryByTestId('proxy-profile-update-hint')).toBeNull();
    });
    assertZeroCjkInMono(container);
  });

  it('enforces 4-file 1:1 i18n key parity and zero forbidden Route A imports across all proxy files', () => {
    const repoRoot = path.resolve(__dirname, '../../../../..');
    const zhJsonKeys = Object.keys(
      JSON.parse(fs.readFileSync(path.join(repoRoot, 'internal/i18n/locales/zh-CN.json'), 'utf8')),
    ).sort();
    const enJsonKeys = Object.keys(
      JSON.parse(fs.readFileSync(path.join(repoRoot, 'internal/i18n/locales/en-US.json'), 'utf8')),
    ).sort();
    const extractTsKeys = (rel: string) => {
      const src = fs.readFileSync(path.join(repoRoot, rel), 'utf8');
      const keys: string[] = [];
      const re = /^\s*'([^']+)'\s*:/gm;
      let m: RegExpExecArray | null;
      while ((m = re.exec(src)) !== null) keys.push(m[1]);
      return keys.sort();
    };
    const zhTsKeys = extractTsKeys('frontend/src/lib/locales/zh-CN.ts');
    const enTsKeys = extractTsKeys('frontend/src/lib/locales/en-US.ts');

    expect(zhJsonKeys).toEqual(enJsonKeys);
    expect(zhJsonKeys).toEqual(zhTsKeys);
    expect(zhJsonKeys).toEqual(enTsKeys);

    const srcRoot = path.resolve(__dirname, '../../..');
    const files = [
      path.join(srcRoot, 'lib/proxy-types.ts'),
      path.join(srcRoot, 'lib/proxy-standalone.ts'),
      path.join(srcRoot, 'features/settings/LocalProxySettingsTab.tsx'),
      ...fs
        .readdirSync(path.join(srcRoot, 'features/proxy'))
        .filter((f) => /\.(ts|tsx)$/.test(f))
        .map((f) => path.join(srcRoot, 'features/proxy', f)),
    ];

    expect(files.length).toBeGreaterThanOrEqual(10);
    for (const file of files) {
      const src = fs.readFileSync(file, 'utf8');
      expect(src, `Forbidden @base-ui import in ${file}`).not.toMatch(/@base-ui\//);
      expect(src, `Forbidden @radix-ui import in ${file}`).not.toMatch(/@radix-ui\//);
      expect(src, `Forbidden dangerouslySetInnerHTML in ${file}`).not.toContain(
        'dangerouslySetInnerHTML',
      );
    }
  });

  it('opens Core Service elevation dialog from tray TUN prompt and starts proxy with TUN on install', async () => {
    const api = createStandaloneProxyApi({
      status: {
        running: false,
        state: 'stopped',
        tunMode: 'disabled',
        tunEnabled: false,
      },
      coreService: {
        supported: true,
        installed: false,
        running: false,
        healthy: false,
        platform: 'windows',
        elevationMethod: 'uac',
        needsUpgrade: false,
      },
    });
    const installSvcSpy = vi.spyOn(api, 'installCoreService');
    const startSpy = vi.spyOn(api, 'start');

    render(
      <ProxyWorkbench
        locale="zh-CN"
        api={api}
        tunPromptNonce={1}
        tunPromptStartProxy={true}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-tun-elevation-dialog')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('proxy-tun-install-and-enable-btn'));
    await waitFor(() => {
      expect(installSvcSpy).toHaveBeenCalledTimes(1);
      expect(startSpy).toHaveBeenCalledWith({ tunEnabled: true });
      expect(screen.queryByTestId('proxy-tun-elevation-dialog')).not.toBeInTheDocument();
    });
  });
});
