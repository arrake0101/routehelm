import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { installReactFlowJsdomMocks } from '@/features/workflow/__tests__/reactflow-test-utils';
import { HostsApi, type HostRecord, type PhysicalNICInfo, type ProbeSnapshot } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { AddHostModal } from '../AddHostModal';
import { EditHostModal } from '../EditHostModal';
import { HostOverviewTab } from '../HostOverviewTab';

function assertNoCjkInMonoElements(container: HTMLElement): void {
  const monoNodes = container.querySelectorAll('.mono, .rh-term, code, pre, kbd');
  for (const el of Array.from(monoNodes)) {
    const txt = el.textContent ?? '';
    if (hasCjk(txt)) {
      throw new Error(
        `Found CJK characters inside monospace element (${el.className || el.tagName}): ${txt}`,
      );
    }
  }
}

function selectBaseUiOption(opt: HTMLElement): void {
  fireEvent.pointerDown(opt);
  fireEvent.mouseDown(opt);
  fireEvent.pointerUp(opt);
  fireEvent.mouseUp(opt);
  fireEvent.click(opt);
}

const SAMPLE_NICS: PhysicalNICInfo[] = [
  { name: 'WLAN', ipv4: ['192.168.31.88'], ipv6: [], isUp: true, isDefault: true },
  { name: 'Ethernet', ipv4: ['10.0.0.15'], ipv6: [], isUp: true, isDefault: false },
];

function makeProbeSnapshot(overrides: Partial<ProbeSnapshot> = {}): ProbeSnapshot {
  const baseFacts = {
    os: 'Alpine Linux 3.21',
    kernel: '6.8.12',
    arch: 'x86_64',
    virt: 'podman',
    serviceManager: 'openrc',
    cpuModel: 'AMD EPYC 7763',
    cpuCores: 2,
    cpuUsagePct: 14,
    ramTotalMb: 256,
    ramUsedMb: 96,
    swapTotalMB: 512,
    swapUsedMB: 32,
    diskUsedGb: 4,
    diskTotalGb: 20,
    publicIp: '203.0.113.88',
    publicIPv4: '203.0.113.88',
    publicIPv6: '2001:db8::88',
    isNatEgress: true,
    dnsServers: ['fd91::1', '1.1.1.1'],
    dnsWarning: 'Detected container ULA IPv6 DNS (fd91::1) which may break IPv4-only egress.',
    bbrStatus: 'bbr',
    privilegeCmd: 'root',
    usedBwGb: 120,
    monthlyBwGb: 1000,
    uptimeSec: 86400,
    hostname: 'jp-nat-podman',
    networkMode: 'nat',
    collectedAt: '2026-11-30T16:00:00Z',
  };
  return {
    hostId: 'host-nat-podman',
    facts: baseFacts,
    hostfacts: baseFacts,
    network: { avgRttMs: 42, minRttMs: 40, maxRttMs: 45, lossPct: 0, samples: 3, reachable: true },
    unlock: [],
    fraud: { score: 0, riskLevel: 'low', provider: 'IPPure' },
    probedAt: '2026-11-30T16:00:00Z',
    stale: false,
    ...overrides,
  };
}

function makeHost(overrides: Partial<HostRecord> = {}): HostRecord {
  return {
    id: 'host-nat-podman',
    name: 'JP-NAT-Podman',
    host: '203.0.113.88',
    port: 22022,
    username: 'root',
    credRef: 'vault://ssh/jp_nat',
    hostKeyFp: '',
    tagsJson: '["direct","nat"]',
    role: 'direct',
    provider: 'NarwhalCloud',
    region: 'Tokyo',
    networkMode: 'nat',
    portRange: '20000-20020',
    internalIp: '10.88.0.2',
    expireDate: '2027-03-01',
    monthlyBwGb: 1000,
    usedBwGb: 120,
    notes: '',
    sshRouteMode: 'proxy',
    sshProxyUrl: 'socks5://127.0.0.1:7897',
    sshJumpHostId: '',
    sshBindNic: '',
    consoleUrl: 'https://panel.example.com/vm/88',
    consoleNote: 'VNC rescue available',
    status: 'online',
    lastRttMs: 42,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    createdAt: '2026-11-30T00:00:00Z',
    updatedAt: '2026-11-30T00:00:00Z',
    ...overrides,
  };
}

describe('Wave 17 Host Pipeline UI (SSH 4-Mode Route, Physical NIC Direct, Podman/DNS, IPQuality Degraded, Incremental Audit & 5-Step Handoff)', () => {
  let restoreRfMocks: (() => void) | null = null;

  beforeEach(() => {
    restoreRfMocks = installReactFlowJsdomMocks();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    restoreRfMocks?.();
    restoreRfMocks = null;
  });

  it('AddHostModal & EditHostModal: supports SSH 4-mode route policy (system/proxy/jump/direct_nic), validates proxy/jump, excludes self in Edit, and saves consoleUrl/consoleNote', async () => {
    const existingHosts = [
      makeHost({ id: 'host-jump-1', name: 'HK-Jump-01', host: '198.51.100.10', sshRouteMode: 'system' }),
      makeHost({ id: 'host-target-2', name: 'JP-Target-02', host: '203.0.113.20', sshRouteMode: 'system' }),
    ];
    vi.spyOn(HostsApi, 'listPhysicalNICs').mockResolvedValue(SAMPLE_NICS);
    const createSpy = vi.spyOn(HostsApi, 'create').mockImplementation(async (input) => ({
      host: makeHost({
        id: 'host-created-1',
        name: input.name,
        host: input.host,
        port: input.port,
        sshRouteMode: input.sshRouteMode,
        sshProxyUrl: input.sshProxyUrl,
        sshJumpHostId: input.sshJumpHostId,
        sshBindNic: input.sshBindNic,
        consoleUrl: input.consoleUrl,
        consoleNote: input.consoleNote,
      }),
    }));

    const onHostAdded = vi.fn();
    const { unmount } = render(
      <AddHostModal
        open={true}
        locale="zh-CN"
        credentials={[]}
        hosts={existingHosts}
        onOpenChange={() => {}}
        onHostAdded={onHostAdded}
      />,
    );

    await screen.findByTestId('add-host-modal');
    fireEvent.change(screen.getByTestId('add-host-name-input'), { target: { value: 'JP-Proxy-Host' } });
    fireEvent.change(screen.getByTestId('add-host-ip-input'), { target: { value: '203.0.113.55' } });
    fireEvent.change(screen.getByTestId('add-host-secret-input'), { target: { value: 'Secret#123' } });

    // Switch SSH route mode to proxy -> invalid proxy URL is rejected cleanly
    fireEvent.click(screen.getByTestId('add-host-ssh-route-select'));
    selectBaseUiOption(await screen.findByRole('option', { name: /SOCKS5|代理/i }));
    const proxyInput = await screen.findByTestId('add-host-ssh-proxy-input');
    fireEvent.change(proxyInput, { target: { value: 'invalid-proxy' } });
    fireEvent.click(screen.getByTestId('add-host-submit-btn'));
    expect(await screen.findByTestId('add-host-error')).toBeInTheDocument();
    expect(createSpy).not.toHaveBeenCalled();

    // Switch to direct_nic -> lists physical NICs from HostsApi.listPhysicalNICs()
    fireEvent.click(screen.getByTestId('add-host-ssh-route-select'));
    selectBaseUiOption(await screen.findByRole('option', { name: /绑定本机网卡直连|Direct/i }));
    const nicTrigger = await screen.findByTestId('add-host-ssh-nic-select');
    fireEvent.click(nicTrigger);
    selectBaseUiOption(await screen.findByRole('option', { name: /WLAN \(192\.168\.31\.88\)/i }));

    // Fill optional consoleUrl & consoleNote and submit
    fireEvent.change(screen.getByTestId('add-host-console-url-input'), {
      target: { value: 'https://cloud.example.com/console' },
    });
    fireEvent.change(screen.getByTestId('add-host-console-note-input'), {
      target: { value: 'SolusVM panel' },
    });
    fireEvent.click(screen.getByTestId('add-host-submit-btn'));

    await waitFor(() => {
      expect(createSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'JP-Proxy-Host',
          sshRouteMode: 'direct_nic',
          sshBindNic: 'WLAN',
          consoleUrl: 'https://cloud.example.com/console',
          consoleNote: 'SolusVM panel',
        }),
      );
    });
    unmount();

    // EditHostModal: switching to jump excludes self (host-target-2) from jump candidates
    const updateSpy = vi.spyOn(HostsApi, 'update').mockImplementation(async (input) =>
      makeHost({ ...input }),
    );
    const onHostUpdated = vi.fn();
    render(
      <EditHostModal
        host={existingHosts[1]}
        hosts={existingHosts}
        locale="en-US"
        credentials={[]}
        onClose={() => {}}
        onHostUpdated={onHostUpdated}
      />,
    );

    await screen.findByTestId('edit-host-modal');
    fireEvent.click(screen.getByTestId('edit-host-ssh-route-select'));
    selectBaseUiOption(await screen.findByRole('option', { name: /Jump Host/i }));

    const jumpTrigger = await screen.findByTestId('edit-host-ssh-jump-select');
    fireEvent.click(jumpTrigger);
    const jumpOpts = (await screen.findAllByRole('option')).map((o) => o.textContent ?? '');
    expect(jumpOpts.some((t) => t.includes('HK-Jump-01'))).toBe(true);
    expect(jumpOpts.some((t) => t.includes('JP-Target-02'))).toBe(false);

    selectBaseUiOption(screen.getByRole('option', { name: /HK-Jump-01/i }));
    fireEvent.click(screen.getByTestId('edit-host-save-btn'));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          id: 'host-target-2',
          sshRouteMode: 'jump',
          sshJumpHostId: 'host-jump-1',
        }),
      );
      expect(onHostUpdated).toHaveBeenCalledTimes(1);
    });
  });

  it('HostOverviewTab: separates Physical NIC Direct vs SSH channel, renders Podman/OpenRC/NAT/fd91:: DNS warning, IPQuality degraded sources without abort, and Step 5 speedtest summary', () => {
    const richProbe: ProbeSnapshot = makeProbeSnapshot({
      directProbe: {
        physicalDirectReachable: true,
        physicalDirectRttMs: 68,
        physicalNicName: 'WLAN',
        physicalLocalIp: '192.168.31.88',
        probedAt: '2026-11-30T16:00:00Z',
      },
      ipQuality: {
        ipv4: '203.0.113.88',
        asn: 'AS24940',
        region: 'JP-Tokyo',
        isNative: true,
        ipType: 'isp',
        blacklistClean: true,
        blacklistCount: 0,
        riskSources: [
          { provider: 'IPPure', score: 12, riskLevel: 'low' },
          { provider: 'Scamalytics', score: -1, degraded: true, error: 'HTTP 429 rate limited' },
          { provider: 'ipapi.is', score: 18, riskLevel: 'low' },
        ],
        degradedSources: ['Scamalytics'],
        unlock: [
          { service: 'ChatGPT', status: 'unlocked', region: 'JP' },
          { service: 'Netflix', status: 'unlocked', region: 'JP' },
          { service: 'Claude', status: 'blocked' },
        ],
      },
      speedtest: {
        physicalNicName: 'WLAN',
        physicalLocalIp: '192.168.31.88',
        tunBypassVerified: true,
        protocols: [
          { protocol: 'VLESS-Vision', reachable: true, ttfbMs: 52, singleMbps: 145, multiMbps: 260 },
          { protocol: 'AnyTLS-REALITY', reachable: true, ttfbMs: 61, singleMbps: 132, multiMbps: 240 },
        ],
      },
    });

    const host = makeHost({ probeJson: JSON.stringify(richProbe) });
    const onProbeDirect = vi.fn();
    const onRunReadOnlyAudit = vi.fn();
    const onLaunchFiveStepProvision = vi.fn();

    const { container } = render(
      <HostOverviewTab
        host={host}
        locale="zh-CN"
        probing={false}
        onProbe={vi.fn()}
        onProbeDirect={onProbeDirect}
        onRunReadOnlyAudit={onRunReadOnlyAudit}
        onLaunchFiveStepProvision={onLaunchFiveStepProvision}
        onManageVault={vi.fn()}
      />,
    );

    // 1. Physical NIC Direct card clearly separated from SSH Management card (68ms WLAN vs 42ms Proxy)
    expect(screen.getByTestId('host-direct-rtt').textContent).toBe('68ms');
    expect(screen.getByTestId('host-direct-nic-proof').textContent).toContain('WLAN');
    expect(screen.getByTestId('host-direct-nic-proof').textContent).toContain('192.168.31.88');
    expect(screen.getByTestId('host-ssh-mgmt-card').textContent).toContain('42ms');
    expect(screen.getByTestId('host-ssh-route-badge')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('host-probe-direct-btn'));
    expect(onProbeDirect).toHaveBeenCalledTimes(1);

    // 2. Enhanced System & Container card: Podman, OpenRC, CPU model, Swap, Public egress + NAT badge, fd91:: DNS warning
    expect(screen.getByTestId('host-virt-os-value').textContent).toContain('PODMAN');
    expect(screen.getByTestId('host-service-manager-badge').textContent).toBe('openrc');
    expect(screen.getByTestId('host-cpu-model-value').textContent).toContain('AMD EPYC 7763');
    expect(screen.getByTestId('host-cpu-ram-value').textContent).toContain('Swap 32/512 MB');
    expect(screen.getByTestId('host-nat-badge')).toBeInTheDocument();
    expect(screen.getByTestId('host-public-egress-value').textContent).toContain('203.0.113.88');
    expect(screen.getByTestId('host-dns-servers-value').textContent).toContain('fd91::1');
    expect(screen.getByTestId('host-dns-warning').textContent).toContain('fd91::1');

    // 3. IPQuality matrix: healthy sources + calm degraded Scamalytics indicator (zero abort!)
    expect(screen.getByTestId('host-ipq-native-badge')).toBeInTheDocument();
    expect(screen.getByTestId('host-ipq-type-badge')).toBeInTheDocument();
    expect(screen.getByTestId('host-ipq-blacklist-badge')).toBeInTheDocument();
    expect(screen.getByTestId('ipq-source-IPPure').textContent).toContain('12');
    expect(screen.getByTestId('ipq-source-degraded-Scamalytics')).toBeInTheDocument();
    expect(screen.getByTestId('host-ipq-degraded-note').textContent).toContain('Scamalytics');

    // 4. Step 5 Speedtest v1 card & Quick Pipeline buttons
    expect(screen.getByTestId('host-speedtest-v1-card').textContent).toContain('VLESS-Vision');
    fireEvent.click(screen.getByTestId('host-readonly-audit-btn'));
    expect(onRunReadOnlyAudit).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId('host-launch-five-step-btn'));
    expect(onLaunchFiveStepProvision).toHaveBeenCalledWith(host);

    // Zero CJK inside .mono and zero banned Wave 9 jargon and zero [non-ascii-redacted] leaks
    assertNoCjkInMonoElements(container);
    expect(container.textContent ?? '').not.toContain('[non-ascii-redacted]');
    expect(container.textContent ?? '').not.toMatch(/\bVPS\b|\bHITL\b|积木|金丝雀|硬熔断/);

    // Verify Chinese Windows NIC name ("以太网") & degraded blacklist (checked=0, count=0, clean=false)
    // render cleanly with 0 [non-ascii-redacted], 0 CJK in .mono, and neutral degraded badge (NOT danger!)
    const degradedHost = makeHost({
      id: 'host-unprobed-zh',
      status: 'unknown',
      sshRouteMode: 'direct_nic',
      sshBindNic: '以太网',
      probeJson: JSON.stringify({
        directProbe: {
          physicalDirectReachable: true,
          physicalDirectRttMs: 28,
          physicalNicName: '以太网',
          physicalLocalIp: '192.168.1.25',
          probedAt: '2026-12-01T00:00:00Z',
        },
        ipQuality: {
          blacklist: { total: 0, clean: 0, listed: 0, degraded: true },
          blacklistClean: false,
          blacklistCount: 0,
          blacklistChecked: 0,
        },
        speedtest: {
          physicalNicName: '以太网',
          physicalLocalIp: '192.168.1.25',
          protocols: [{ protocol: 'AnyTLS-REALITY', reachable: false }],
        },
      }),
    });
    const { container: zhEdgeContainer, unmount: unmountEdge } = render(
      <HostOverviewTab
        host={degradedHost}
        locale="zh-CN"
        probing={false}
        onProbe={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(zhEdgeContainer.textContent ?? '').toContain('以太网');
    expect(zhEdgeContainer.textContent ?? '').not.toContain('[non-ascii-redacted]');
    const blBadge = zhEdgeContainer.querySelector('[data-testid="host-ipq-blacklist-badge"]');
    expect(blBadge).toBeTruthy();
    expect(blBadge?.textContent ?? '').not.toMatch(/命中|listed|hit/i);
    assertNoCjkInMonoElements(zhEdgeContainer);
    unmountEdge();
  });

  it('incremental Read-Only Audit (①②) preserves existing Step 5 speedtest dimension in HostWorkbench', async () => {
    const existingSpeedtest: ProbeSnapshot = makeProbeSnapshot({
      hostId: 'jp-inc-01',
      probedAt: '2026-11-30T15:00:00Z',
      speedtest: {
        physicalNicName: 'WLAN',
        physicalLocalIp: '192.168.31.88',
        tunBypassVerified: true,
        protocols: [
          { protocol: 'VLESS-Vision', reachable: true, ttfbMs: 49, singleMbps: 190, multiMbps: 310 },
        ],
      },
    });
    const initialHost = makeHost({
      id: 'jp-inc-01',
      name: 'JP-Incremental-01',
      probeJson: JSON.stringify(existingSpeedtest),
    });

    const mergedAfterAudit: ProbeSnapshot = {
      ...existingSpeedtest,
      probedAt: '2026-11-30T16:10:00Z',
      directProbe: {
        physicalDirectReachable: true,
        physicalDirectRttMs: 55,
        physicalNicName: 'WLAN',
        physicalLocalIp: '192.168.31.88',
        probedAt: '2026-11-30T16:10:00Z',
      },
      ipQuality: {
        ipv4: '203.0.113.88',
        asn: 'AS24940',
        isNative: true,
        ipType: 'datacenter',
        blacklistClean: true,
        riskSources: [{ provider: 'IPPure', score: 9, riskLevel: 'low' }],
        unlock: [{ service: 'ChatGPT', status: 'unlocked', region: 'JP' }],
      },
    };

    const hostRef = { current: initialHost };
    vi.spyOn(HostsApi, 'list').mockImplementation(async () => [hostRef.current]);
    const auditSpy = vi.spyOn(HostsApi, 'runReadOnlyAudit').mockImplementation(async () => {
      hostRef.current = { ...hostRef.current, probeJson: JSON.stringify(mergedAfterAudit) };
      return mergedAfterAudit;
    });

    render(<App initialRoute="hosts" />);
    await screen.findByTestId('host-speedtest-v1-card');

    // Run ①② Read-Only Audit -> merges directProbe + ipQuality while KEEPING Step 5 speedtest card intact
    fireEvent.click(screen.getByTestId('host-readonly-audit-btn'));
    await waitFor(() => {
      expect(auditSpy).toHaveBeenCalledWith('jp-inc-01');
      expect(screen.getByTestId('host-direct-rtt').textContent).toBe('55ms');
    });
    expect(screen.getByTestId('ipq-source-IPPure').textContent).toContain('9');
    expect(screen.getByTestId('host-speedtest-v1-card').textContent).toContain('VLESS-Vision');
  });

  it('end-to-end Host Overview -> 5-Step Provisioning (①->⑤) opens Workflows tpl-01-deploy-speedtest with WorkflowLaunchModal prefilled to targetHostId and clears stale handoff on remount', { timeout: 15000 }, async () => {
    render(<App initialRoute="hosts" />);

    // Select second host sg-bgp-02 (NOT the default first host!) to prove prefill targets the exact host
    fireEvent.click(await screen.findByTestId('vps-item-sg-bgp-02'));
    const fiveStepBtn = await screen.findByTestId('host-launch-five-step-btn');
    fireEvent.click(fiveStepBtn);

    // Switches to Workflows view, opens tpl-01-deploy-speedtest, and opens WorkflowLaunchModal prefilled with sg-bgp-02
    const modal = await screen.findByTestId('workflow-launch-modal', undefined, { timeout: 5000 });
    expect(modal).toBeInTheDocument();
    expect(screen.getByTestId('runbook-flow-view')).toBeInTheDocument();

    const targetHostField = within(modal).getByTestId('launch-field-0-targetHostId');
    await waitFor(() => {
      expect(targetHostField.textContent).toContain('SG-BGP-02');
    });

    // Dismiss LaunchModal -> navigate back to Hosts and back to Workflows -> stale LaunchModal MUST NOT re-open
    fireEvent.keyDown(modal, { key: 'Escape', code: 'Escape' });
    await waitFor(() => {
      expect(screen.queryByTestId('workflow-launch-modal')).not.toBeInTheDocument();
    });

    fireEvent.click(screen.getByTestId('rail-hosts'));
    await screen.findByTestId('vps-item-jp-tokyo-01');
    fireEvent.click(screen.getByTestId('rail-workflows'));
    await screen.findByTestId('workflow-workspace');
    expect(screen.queryByTestId('workflow-launch-modal')).not.toBeInTheDocument();
  });
});
