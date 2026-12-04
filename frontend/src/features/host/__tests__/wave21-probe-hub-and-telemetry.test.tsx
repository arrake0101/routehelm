import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import * as bridge from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { resetStandaloneProbeState } from '@/lib/probe-standalone';
import {
  defaultProbeHubSettings,
  type HostTelemetryFrame,
  type ProbeHubStatus,
  type ProbeTelemetryEvent,
} from '@/lib/probe-types';
import { defaultSettings, validateSettingsClient } from '@/lib/settings-schema';
import { AgentCapabilitiesModal } from '@/features/agent/AgentCapabilitiesModal';
import { ProbeHubTab } from '@/features/settings/ProbeHubTab';
import { HostOverviewTab } from '../HostOverviewTab';
import { TelemetrySparkline } from '../TelemetrySparkline';
import { VpsTreeSidebar } from '../VpsTreeSidebar';

const GIB = 1024 * 1024 * 1024;

const MOCK_HOSTS: bridge.HostRecord[] = [
  {
    id: 'jp-tokyo-01',
    name: 'Tokyo Edge 01',
    host: '203.0.113.42',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp-tokyo-01',
    hostKeyFp: '',
    tagsJson: '["direct"]',
    role: 'direct',
    provider: 'mock',
    region: 'JP',
    expireDate: '2027-06-30',
    monthlyBwGb: 1000,
    usedBwGb: 120,
    status: 'online',
    lastRttMs: 38,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  },
  {
    id: 'bad-vps-04',
    name: 'Quota Warn 04',
    host: '198.51.100.44',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/bad-vps-04',
    hostKeyFp: '',
    tagsJson: '["relay"]',
    role: 'relay',
    provider: 'mock',
    region: 'HK',
    expireDate: '2027-06-30',
    monthlyBwGb: 1000,
    usedBwGb: 400,
    status: 'online',
    lastRttMs: 74,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  },
];

const SAMPLE_FRAME: HostTelemetryFrame = {
  hostId: 'jp-tokyo-01',
  reportedAt: '2026-12-01T07:10:00Z',
  online: true,
  uptimeSec: 12 * 86400 + 5 * 3600,
  cpuPct: 22.4,
  memUsedMb: 512,
  memTotalMb: 2048,
  swapUsedMb: 0,
  diskUsedPct: 24.0,
  netRxBps: 5.5 * 1024 * 1024,
  netTxBps: 7.2 * 1024 * 1024,
  monthRxBytes: 420 * GIB,
  monthTxBytes: 560 * GIB, // 980 GB / 1000 GB = 98% >= 95% warn threshold
  carrierRttMs: { CT: 41, CU: 36, CM: 49 },
  lossPct: 0.4,
  agentVersion: 'cfsm-1.5.0',
  sparkline: [
    { ts: '2026-12-01T07:00:00Z', CT: 39, CU: 34, CM: 46 },
    { ts: '2026-12-01T07:05:00Z', CT: 43, CU: 38, CM: 52 },
    { ts: '2026-12-01T07:10:00Z', CT: 41, CU: 36, CM: 49 },
  ],
};

const CONNECTED_STATUS: ProbeHubStatus = {
  configuredMode: 'auto',
  activeBackend: 'cloudflare',
  activeEndpoint: 'https://routehelm-probe-hub.demo.workers.dev',
  connectionState: 'connected',
  lastPushAt: '2026-12-01T07:10:00Z',
  onlineHosts: 2,
  totalHosts: 2,
  lastError: '',
  wsReconnectCount: 0,
};

function assertNoCjkInMono(root: ParentNode): void {
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    expect(hasCjk(el.textContent ?? ''), `CJK leaked into mono element: ${el.textContent}`).toBe(
      false,
    );
  }
}

describe('Wave 21 Dual-Mode Probe Hub, Pure-SVG TelemetrySparkline, Host Live Views & rAF Subscription', () => {
  const prevGetAnimations = Element.prototype.getAnimations;

  beforeEach(() => {
    if (typeof Element.prototype.getAnimations !== 'function') {
      Element.prototype.getAnimations = () => [];
    }
    resetStandaloneProbeState();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    Element.prototype.getAnimations = prevGetAnimations;
  });

  it('TelemetrySparkline: renders zero-dependency pure SVG 3-carrier (CT/CU/CM) sparkline and graceful empty state in zh-CN & en-US', () => {
    const { container, rerender } = render(
      <TelemetrySparkline
        points={SAMPLE_FRAME.sparkline}
        carrierRttMs={SAMPLE_FRAME.carrierRttMs}
        locale="zh-CN"
        data-testid="test-sparkline"
      />,
    );

    const svg = screen.getByTestId('test-sparkline-svg');
    expect(svg.tagName.toLowerCase()).toBe('svg');
    expect(svg.querySelector('g[data-carrier="CT"] polyline')).not.toBeNull();
    expect(svg.querySelector('g[data-carrier="CU"] polyline')).not.toBeNull();
    expect(svg.querySelector('g[data-carrier="CM"] polyline')).not.toBeNull();
    expect(screen.getByTestId('test-sparkline-legend-CT').textContent).toContain('41ms');
    expect(screen.getByTestId('test-sparkline-legend-CU').textContent).toContain('36ms');
    expect(screen.getByTestId('test-sparkline-legend-CM').textContent).toContain('49ms');
    expect(screen.getByTestId('test-sparkline-range').textContent).toBe('34-52ms');
    assertNoCjkInMono(container);

    // Empty state in en-US has zero CJK leakage
    rerender(
      <TelemetrySparkline points={[]} locale="en-US" data-testid="test-sparkline" />,
    );
    expect(screen.getByTestId('telemetry-sparkline-empty')).toBeInTheDocument();
    expect(hasCjk(container.textContent ?? '')).toBe(false);
    assertNoCjkInMono(container);
  });

  it('VpsTreeSidebar & HostOverviewTab: shows live breathing dot, micro CPU/speed summary, live Rx/Tx, quota warning badge, and 3-carrier sparkline', () => {
    const offlineFrame: HostTelemetryFrame = {
      ...SAMPLE_FRAME,
      hostId: 'bad-vps-04',
      online: false,
      netRxBps: 0,
      netTxBps: 0,
    };
    const treeView = render(
      <VpsTreeSidebar
        hosts={MOCK_HOSTS}
        selectedHostId="jp-tokyo-01"
        checkedHostIds={new Set()}
        activeSshHostIds={new Set()}
        telemetryByHost={{ 'jp-tokyo-01': SAMPLE_FRAME, 'bad-vps-04': offlineFrame }}
        searchQuery=""
        tagFilter="all"
        collapsed={false}
        locale="zh-CN"
        onToggleCollapse={vi.fn()}
        onSelectHost={vi.fn()}
        onToggleCheck={vi.fn()}
        onToggleCheckAllVisible={vi.fn()}
        onSearchChange={vi.fn()}
        onTagFilterChange={vi.fn()}
        onOpenAddModal={vi.fn()}
        onEditHost={vi.fn()}
        onProbeHost={vi.fn()}
        onOpenSsh={vi.fn()}
        onDeleteHost={vi.fn()}
        onBatchWorkflow={vi.fn()}
        onBatchAgent={vi.fn()}
      />,
    );

    const onlineDot = screen.getByTestId('vps-live-dot-jp-tokyo-01');
    expect(onlineDot).toHaveAttribute('data-live', 'true');
    expect(onlineDot.className).toContain('animate-pulse');
    expect(screen.getByTestId('vps-telemetry-summary-jp-tokyo-01').textContent).toContain('22%');
    expect(screen.getByTestId('vps-telemetry-summary-jp-tokyo-01').textContent).toContain('MB/s');

    const offlineDot = screen.getByTestId('vps-live-dot-bad-vps-04');
    expect(offlineDot).toHaveAttribute('data-live', 'false');
    expect(screen.queryByTestId('vps-telemetry-summary-bad-vps-04')).toBeNull();
    assertNoCjkInMono(treeView.container);
    treeView.unmount();

    const onOpenProbeHub = vi.fn();
    const overviewView = render(
      <HostOverviewTab
        host={MOCK_HOSTS[0]}
        locale="zh-CN"
        probing={false}
        telemetry={SAMPLE_FRAME}
        probeHubStatus={{ ...CONNECTED_STATUS, connectionState: 'disconnected' }}
        monthlyQuotaWarnPct={95}
        onProbe={vi.fn()}
        onManageVault={vi.fn()}
        onOpenProbeHubSettings={onOpenProbeHub}
      />,
    );

    expect(screen.getByTestId('host-telemetry-card')).toBeInTheDocument();
    expect(screen.getByTestId('host-telemetry-rx').textContent).toContain('5.5 MB/s');
    expect(screen.getByTestId('host-telemetry-tx').textContent).toContain('7.2 MB/s');
    expect(screen.getByTestId('host-telemetry-uptime').textContent).toBe('12d 5h');
    expect(screen.getByTestId('host-telemetry-loss').textContent).toBe('0.4%');
    expect(screen.getByTestId('host-telemetry-sparkline-svg')).toBeInTheDocument();
    expect(screen.getByTestId('host-quota-warn-badge')).toBeInTheDocument();
    expect(screen.getByTestId('host-bw-pct').textContent).toBe('98%');
    expect(screen.getByTestId('host-telemetry-hub-hint')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('host-open-probe-hub-btn'));
    expect(onOpenProbeHub).toHaveBeenCalledTimes(1);
    assertNoCjkInMono(overviewView.container);
    overviewView.unmount();

    // No-telemetry fallback in en-US renders clean empty state with zero CJK
    const emptyOverview = render(
      <HostOverviewTab
        host={MOCK_HOSTS[0]}
        locale="en-US"
        probing={false}
        telemetry={null}
        probeHubStatus={CONNECTED_STATUS}
        onProbe={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-telemetry-empty')).toBeInTheDocument();
    expect(hasCjk(screen.getByTestId('host-telemetry-card').textContent ?? '')).toBe(false);
    assertNoCjkInMono(emptyOverview.container);
  });

  it('ProbeHubTab: renders live WS status, deploys CF Worker with SecretInput wipe, gates Host Caddy init & Token rotation via ConfirmDialogs, and batch-deploys probes', async () => {
    const seededSettings = defaultSettings();
    seededSettings.probeHub = {
      ...defaultProbeHubSettings(),
      ...seededSettings.probeHub,
      fallbackHostId: 'jp-tokyo-01',
      fallbackPublicBaseUrl: 'https://probe.example.com/probe',
    };
    const { container, baseElement } = render(
      <div style={{ width: 960, height: 760, display: 'flex' }}>
        <ProbeHubTab
          settings={seededSettings}
          locale="zh-CN"
          hosts={MOCK_HOSTS}
          hubStatus={CONNECTED_STATUS}
        />
      </div>,
    );

    expect(await screen.findByTestId('probe-hub-connection-badge')).toBeInTheDocument();
    expect(screen.getByTestId('probe-hub-backend-badge')).toBeInTheDocument();
    expect(screen.getByTestId('probe-hub-online-count')).toBeInTheDocument();
    expect(screen.getByTestId('probe-hub-endpoint').textContent).toContain('workers.dev');

    // Test connection button runs cleanly
    fireEvent.click(screen.getByTestId('probe-hub-test-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('probe-hub-notice')).toBeInTheDocument();
    });

    // Cloudflare deploy uses password-masked SecretInput and wipes plaintext secret immediately after deploy
    const cfAcctInput = screen.getByTestId('probe-hub-cf-account-input') as HTMLInputElement;
    const cfTokenInput = screen.getByTestId('probe-hub-cf-token-input') as HTMLInputElement;
    expect(cfTokenInput.type).toBe('password');
    fireEvent.change(cfAcctInput, { target: { value: 'acct-wave21-test' } });
    fireEvent.change(cfTokenInput, { target: { value: 'cf-super-secret-token-xyz' } });
    expect(screen.getByTestId('probe-hub-cf-deploy-btn')).not.toBeDisabled();
    fireEvent.click(screen.getByTestId('probe-hub-cf-deploy-btn'));
    await waitFor(() => {
      expect(cfTokenInput.value).toBe('');
    });
    expect(baseElement.textContent).not.toContain('cf-super-secret-token-xyz');

    // Switch to Advanced tab for Rotate Hub Tokens, Host Fallback & Batch Deploy
    fireEvent.click(screen.getByTestId('probe-hub-tab-advanced'));

    // Rotate Hub Tokens requires ConfirmDialog
    fireEvent.click(await screen.findByTestId('probe-hub-rotate-btn'));
    expect(await screen.findByTestId('probe-hub-rotate-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('probe-hub-rotate-dialog-confirm'));
    await waitFor(() => {
      expect(screen.queryByTestId('probe-hub-rotate-dialog')).toBeNull();
    });

    // Fallback Host Caddy Init requires ConfirmDialog
    fireEvent.click(screen.getByTestId('probe-hub-host-deploy-btn'));
    expect(await screen.findByTestId('probe-hub-host-confirm-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('probe-hub-host-confirm-dialog-cancel'));
    await waitFor(() => {
      expect(screen.queryByTestId('probe-hub-host-confirm-dialog')).toBeNull();
    });

    // Batch deploy to hosts
    fireEvent.click(screen.getByTestId('probe-hub-batch-select-all'));
    fireEvent.click(screen.getByTestId('probe-hub-batch-deploy-btn'));
    await waitFor(() => {
      expect(container.textContent).toContain('2');
    });
    assertNoCjkInMono(baseElement);
  });

  it('App.tsx Integration: loads telemetry on mount, coalesces probe:telemetry via rAF, routes ui_nav to subscriptions sub-tabs & settings.probeHub, and jumps via CommandPalette', async () => {
    const subscribers: Array<(ev: string, data: unknown) => void> = [];
    vi.spyOn(bridge.LogsApi, 'subscribe').mockImplementation((cb) => {
      subscribers.push(cb);
      return () => {
        const idx = subscribers.indexOf(cb);
        if (idx >= 0) subscribers.splice(idx, 1);
      };
    });
    vi.spyOn(bridge.HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);
    vi.spyOn(bridge.ProbeApi, 'getAllTelemetry').mockResolvedValue([SAMPLE_FRAME]);
    vi.spyOn(bridge.ProbeApi, 'getHubStatus').mockResolvedValue(CONNECTED_STATUS);

    const emit = (ev: string, data: unknown) => {
      for (const cb of [...subscribers]) {
        cb(ev, data);
      }
    };

    render(<App initialRoute="hosts" />);

    // Initial mount hydrates cached telemetry immediately into VpsTreeSidebar & HostOverviewTab
    expect(await screen.findByTestId('vps-telemetry-summary-jp-tokyo-01')).toBeInTheDocument();
    expect(await screen.findByTestId('host-telemetry-rx')).toHaveTextContent('5.5 MB/s');

    // Burst two probe:telemetry pushes in the same frame -> rAF coalesces to latest value cleanly
    const push1: ProbeTelemetryEvent = {
      status: CONNECTED_STATUS,
      eventType: 'telemetry_delta',
      deltaHostId: 'jp-tokyo-01',
      frames: [{ ...SAMPLE_FRAME, cpuPct: 33, netRxBps: 12 * 1024 * 1024 }],
    };
    const push2: ProbeTelemetryEvent = {
      status: CONNECTED_STATUS,
      eventType: 'telemetry_delta',
      deltaHostId: 'jp-tokyo-01',
      frames: [{ ...SAMPLE_FRAME, cpuPct: 47, netRxBps: 24 * 1024 * 1024 }],
    };
    act(() => {
      emit('probe:telemetry', push1);
      emit('probe:telemetry', push2);
    });
    await waitFor(() => {
      expect(screen.getByTestId('host-telemetry-rx').textContent).toContain('24.0 MB/s');
      expect(screen.getByTestId('vps-telemetry-summary-jp-tokyo-01').textContent).toContain('47%');
    });

    // agent:ui_nav -> subscriptions (publish tab) -> then switch while mounted to routing tab
    act(() => {
      emit('agent:ui_nav', { route: 'subscriptions', tab: 'publish' });
    });
    expect(await screen.findByTestId('subscription-workbench')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByTestId('sub-tab-publish')).toHaveAttribute('aria-selected', 'true');
    });

    act(() => {
      emit('agent:ui_nav', { route: 'subscriptions', tab: 'routing' });
    });
    await waitFor(() => {
      expect(screen.getByTestId('sub-tab-routing')).toHaveAttribute('aria-selected', 'true');
    });

    // agent:ui_nav -> settings (probeHub tab)
    act(() => {
      emit('agent:ui_nav', { route: 'settings', tab: 'probeHub' });
    });
    expect(await screen.findByTestId('probe-hub-connection-badge')).toBeInTheDocument();

    // Switch back to hosts, then jump via CommandPalette (Ctrl+K) to Probe Hub Settings
    fireEvent.click(screen.getByTestId('rail-hosts'));
    expect(await screen.findByTestId('host-workbench')).toBeInTheDocument();
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const probeHubPaletteItem = await screen.findByTestId('palette-item-nav-settings-probe-hub');
    fireEvent.click(probeHubPaletteItem);
    expect(await screen.findByTestId('probe-hub-connection-badge')).toBeInTheDocument();
  });

  it('AgentCapabilitiesModal: exposes all 13 capabilities including subscriptionRead & subscriptionManage with clean toggling', async () => {
    const settings = defaultSettings();
    const onToggle = vi.fn().mockResolvedValue(undefined);
    const { baseElement } = render(
      <AgentCapabilitiesModal
        open={true}
        locale="zh-CN"
        settings={settings}
        onOpenChange={vi.fn()}
        onToggleCapability={onToggle}
        onOpenFullSettings={vi.fn()}
      />,
    );

    const rows = await screen.findAllByTestId(/^agent-caps-modal-row-/);
    expect(rows).toHaveLength(13);
    expect(screen.getByTestId('agent-caps-modal-row-subscriptionRead')).toBeInTheDocument();
    expect(screen.getByTestId('agent-caps-modal-row-subscriptionManage')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('agent-caps-modal-switch-subscriptionManage'));
    await waitFor(() => {
      expect(onToggle).toHaveBeenCalledWith('subscriptionManage', false);
    });
    assertNoCjkInMono(baseElement);
  });

  it('settings-schema: probeHub.cfCustomDomain accepts both bare hostname and https URL (matches Go schema.go)', () => {
    const bare = defaultSettings();
    bare.probeHub = { ...defaultProbeHubSettings(), cfCustomDomain: 'probe.example.com' };
    expect(validateSettingsClient(bare).valid).toBe(true);

    const fullUrl = defaultSettings();
    fullUrl.probeHub = { ...defaultProbeHubSettings(), cfCustomDomain: 'https://probe.example.com' };
    expect(validateSettingsClient(fullUrl).valid).toBe(true);

    const bad = defaultSettings();
    bad.probeHub = { ...defaultProbeHubSettings(), cfCustomDomain: 'not a valid domain/path' };
    expect(validateSettingsClient(bad).valid).toBe(false);
  });
});
