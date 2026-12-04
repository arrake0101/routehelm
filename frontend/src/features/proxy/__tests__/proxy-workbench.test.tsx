import fs from 'node:fs';
import path from 'node:path';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { hasCjk } from '@/lib/i18n';
import { createStandaloneProxyApi } from '@/lib/proxy-standalone';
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
  it('renders exactly 6 runtime sub-views (no Settings tab) and navigates cleanly', async () => {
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
    });

    const subnav = screen.getByTestId('proxy-subnav');
    const tabs = within(subnav).getAllByRole('tab');
    expect(tabs).toHaveLength(6);
    expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('仪表');
    // Outer container owns container-type; inner layout owns @[640px]:flex-row (no self-query!)
    expect(screen.getByTestId('proxy-workbench').className).toContain('[container-type:inline-size]');
    expect(screen.getByTestId('proxy-workbench').className).not.toContain('@[640px]:flex-row');
    expect(screen.getByTestId('proxy-workbench-layout').className).toContain('@[640px]:flex-row');
    assertZeroCjkInMono(container);

    // Navigate through all 6 sub-views
    fireEvent.click(screen.getByTestId('proxy-nav-groups'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-view-groups')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-header-title')).toHaveTextContent('组');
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

  it('supports start/stop toggle, mode hot-switch, and system proxy toggle', async () => {
    const api = createStandaloneProxyApi();
    const stopSpy = vi.spyOn(api, 'stop');
    const startSpy = vi.spyOn(api, 'start');
    const modeSpy = vi.spyOn(api, 'setMode');
    const sysSpy = vi.spyOn(api, 'setSystemProxy');

    render(<ProxyWorkbench locale="zh-CN" api={api} />);

    await waitFor(() => {
      expect(screen.getByTestId('proxy-sidebar-state-badge')).toHaveTextContent('运行中');
    });

    // Hot-switch mode: Rule -> Global -> Direct
    fireEvent.click(screen.getByTestId('proxy-mode-global'));
    await waitFor(() => {
      expect(modeSpy).toHaveBeenCalledWith('global');
      expect(screen.getByTestId('proxy-mode-global')).toHaveAttribute('aria-checked', 'true');
    });

    fireEvent.click(screen.getByTestId('proxy-mode-direct'));
    await waitFor(() => {
      expect(modeSpy).toHaveBeenCalledWith('direct');
      expect(screen.getByTestId('proxy-mode-direct')).toHaveAttribute('aria-checked', 'true');
    });

    // Toggle system proxy
    fireEvent.click(screen.getByTestId('proxy-header-sysproxy-switch'));
    await waitFor(() => {
      expect(sysSpy).toHaveBeenCalledWith(false);
    });

    // Stop then Start
    fireEvent.click(screen.getByTestId('proxy-core-toggle'));
    await waitFor(() => {
      expect(stopSpy).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('proxy-sidebar-state-badge')).toHaveTextContent('已停止');
      expect(screen.getByTestId('proxy-uptime-text')).toHaveTextContent('Start');
    });

    fireEvent.click(screen.getByTestId('proxy-core-toggle'));
    await waitFor(() => {
      expect(startSpy).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('proxy-sidebar-state-badge')).toHaveTextContent('运行中');
    });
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
    const onOpenSettings = vi.fn();

    render(
      <ProxyWorkbench
        locale="zh-CN"
        api={api}
        onOpenGlobalProxySettings={onOpenSettings}
      />,
    );

    await waitFor(() => {
      const banner = screen.getByTestId('proxy-error-banner');
      expect(banner).toBeInTheDocument();
      expect(banner).toHaveTextContent('本地 Mixed 监听端口已被占用');
    });
  });

  it('supports dual-source external profile import and edit routing callback', async () => {
    const api = createStandaloneProxyApi();
    const importSpy = vi.spyOn(api, 'importExternalProfile');
    const selectSpy = vi.spyOn(api, 'selectProfile');
    const onEditRouting = vi.fn();

    render(
      <ProxyWorkbench
        locale="zh-CN"
        api={api}
        onEditRoutingPolicy={onEditRouting}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-card-profile')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('proxy-edit-routing-btn'));
    expect(onEditRouting).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByTestId('proxy-import-external-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-import-external-dialog')).toBeInTheDocument();
    });

    fireEvent.change(screen.getByTestId('proxy-import-ext-name'), {
      target: { value: 'lab-config.jsonc' },
    });
    fireEvent.change(screen.getByTestId('proxy-import-ext-path'), {
      target: { value: 'C:/configs/lab-config.jsonc' },
    });
    fireEvent.click(screen.getByTestId('proxy-import-ext-submit'));

    await waitFor(() => {
      expect(importSpy).toHaveBeenCalledWith({
        name: 'lab-config.jsonc',
        path: 'C:/configs/lab-config.jsonc',
      });
      expect(selectSpy).toHaveBeenCalledWith('external_file', expect.any(String));
    });
  });

  it('switches group outbounds, runs node & group URLTest, and jumps to self-hosted host', async () => {
    const api = createStandaloneProxyApi();
    const selectNodeSpy = vi.spyOn(api, 'selectGroupNode');
    const testNodeSpy = vi.spyOn(api, 'testNodeDelay');
    const testGroupSpy = vi.spyOn(api, 'testGroupDelay');
    const onJumpToHost = vi.fn();

    render(
      <ProxyWorkbench
        locale="zh-CN"
        api={api}
        initialView="groups"
        onJumpToHost={onJumpToHost}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('proxy-group-Strict')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-strict-badge')).toBeInTheDocument();
    });

    // Switch node inside Strict group
    fireEvent.click(screen.getByTestId('proxy-node-Strict-US-West-Chain'));
    await waitFor(() => {
      expect(selectNodeSpy).toHaveBeenCalledWith('Strict', 'US-West-Chain');
      expect(screen.getByTestId('proxy-node-Strict-US-West-Chain')).toHaveAttribute(
        'data-selected',
        'true',
      );
    });

    // Click single-node RTT button
    fireEvent.click(screen.getByTestId('proxy-node-rtt-JP-Tokyo-01'));
    await waitFor(() => {
      expect(testNodeSpy).toHaveBeenCalledWith('JP-Tokyo-01');
    });

    // Click group ping button
    fireEvent.click(screen.getByTestId('proxy-group-ping-Strict'));
    await waitFor(() => {
      expect(testGroupSpy).toHaveBeenCalledWith('Strict');
    });

    // Click jump to host on self-hosted node
    fireEvent.click(screen.getByTestId('proxy-node-host-JP-Tokyo-01'));
    expect(onJumpToHost).toHaveBeenCalledWith('host-jp-tokyo-01');
  });

  it('filters connections, opens detail dialog, and closes single & all connections', async () => {
    const api = createStandaloneProxyApi();
    const closeSpy = vi.spyOn(api, 'closeConnection');
    const closeAllSpy = vi.spyOn(api, 'closeAllConnections');

    render(<ProxyWorkbench locale="zh-CN" api={api} initialView="connections" />);

    await waitFor(() => {
      expect(screen.getByTestId('proxy-conn-row-conn-1')).toBeInTheDocument();
      expect(screen.getByTestId('proxy-conn-row-conn-2')).toBeInTheDocument();
    });

    // Keyword filter
    fireEvent.change(screen.getByTestId('proxy-conn-search'), {
      target: { value: 'anthropic' },
    });
    expect(screen.getByTestId('proxy-conn-row-conn-1')).toBeInTheDocument();
    expect(screen.queryByTestId('proxy-conn-row-conn-2')).not.toBeInTheDocument();

    // Open metadata dialog
    fireEvent.click(screen.getByTestId('proxy-conn-row-conn-1'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-conn-detail-dialog')).toBeInTheDocument();
    });
    // Close dialog via Done button
    fireEvent.click(within(screen.getByTestId('proxy-conn-detail-dialog')).getByText('完成'));

    // Clear search and close single connection
    fireEvent.change(screen.getByTestId('proxy-conn-search'), { target: { value: '' } });
    fireEvent.click(screen.getByTestId('proxy-conn-close-conn-1'));
    await waitFor(() => {
      expect(closeSpy).toHaveBeenCalledWith('conn-1');
    });

    // Close all remaining active connections
    fireEvent.click(screen.getByTestId('proxy-conn-close-all'));
    await waitFor(() => {
      expect(closeAllSpy).toHaveBeenCalledTimes(1);
    });

    // Switch to closed tab and see moved connections
    fireEvent.click(screen.getByTestId('proxy-conn-tab-closed'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-conn-row-conn-1')).toBeInTheDocument();
    });
  });

  it('strips CJK characters inside logs <pre class="mono"> and supports Tools connectivity + SimulateRoute', async () => {
    const api = createStandaloneProxyApi({
      logs: [
        {
          timestamp: '+0800 2026-12-04 06:12:00',
          level: 'info',
          payload: 'outbound[日本节点]: connected to api.anthropic.com:443',
        },
      ],
    });

    const { container } = render(<ProxyWorkbench locale="zh-CN" api={api} initialView="logs" />);

    await waitFor(() => {
      const pre = screen.getByTestId('proxy-logs-pre');
      expect(pre.textContent).toContain('api.anthropic.com:443');
      expect(hasCjk(pre.textContent ?? '')).toBe(false);
      expect(/[^\x00-\x7f]/.test(pre.textContent ?? '')).toBe(false);
    });

    // Switch to Tools and run connectivity check + SimulateRoute
    fireEvent.click(screen.getByTestId('proxy-nav-tools'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-tools-connectivity')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('proxy-tools-check-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proxy-check-anthropic')).toHaveTextContent('ms');
    });

    fireEvent.change(screen.getByTestId('proxy-sim-input'), {
      target: { value: 'api.anthropic.com' },
    });
    fireEvent.click(screen.getByTestId('proxy-sim-run-btn'));
    await waitFor(() => {
      const res = screen.getByTestId('proxy-sim-result');
      expect(res).toHaveTextContent('STRICT');
    });
    assertZeroCjkInMono(container);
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
    expect(metrics.className).toContain('rh-btn-text-hide');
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
  });

  it('renders LocalProxySettingsTab with CJK-safe kernel path, disabled TUN switch, and saves settings', async () => {
    const api = createStandaloneProxyApi({
      status: {
        kernelPath: 'C:/用户/桌面/sing-box.exe',
      },
    });
    const saveSpy = vi.spyOn(api, 'saveSettings');
    const clearSpy = vi.spyOn(api, 'clearKernelCache');

    const { container } = render(<LocalProxySettingsTab locale="zh-CN" api={api} />);

    await waitFor(() => {
      expect(screen.getByTestId('local-proxy-kernel-card')).toBeInTheDocument();
      expect(screen.getByTestId('settings-kernel-path-display')).toHaveTextContent(
        'C:/用户/桌面/sing-box.exe',
      );
    });

    // Path containing CJK must NOT have .mono class
    expect(screen.getByTestId('settings-kernel-path-display').className).not.toContain('mono');
    assertZeroCjkInMono(container);

    // TUN switch is disabled (Phase 2 reserved)
    expect(screen.getByTestId('settings-tun-reserved-switch')).toHaveAttribute(
      'aria-disabled',
      'true',
    );

    // Clear rule-set cache
    fireEvent.click(screen.getByTestId('settings-clear-cache-btn'));
    await waitFor(() => {
      expect(clearSpy).toHaveBeenCalledTimes(1);
    });

    // Edit port & save
    fireEvent.change(screen.getByTestId('settings-mixed-port-input'), {
      target: { value: '7898' },
    });
    fireEvent.click(screen.getByTestId('settings-proxy-save-btn'));
    await waitFor(() => {
      expect(saveSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          mixedPort: 7898,
        }),
      );
    });
  });

  it('enforces zero @base-ui, @radix-ui, and dangerouslySetInnerHTML across all new proxy files', () => {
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
});
