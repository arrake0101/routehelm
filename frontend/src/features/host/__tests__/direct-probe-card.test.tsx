import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { HostRecord, PhysicalDirectResult, ProbeSnapshot } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import {
  buildDirectProbeDiagnosis,
  classifyDirectProbeFailureCode,
} from '../directProbeDiagnosis';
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

function makeHost(overrides: Partial<HostRecord> = {}): HostRecord {
  return {
    id: 'host-nat-hk',
    name: 'HK-NAT-01',
    host: 'hk-nat.example.com',
    port: 44939,
    username: 'root',
    credRef: 'vault://ssh/42c39106',
    hostKeyFp: '',
    tagsJson: '["HKT商宽, 国际线路"]',
    role: 'direct',
    provider: 'NarwhalCloud',
    region: 'HK',
    networkMode: 'nat',
    portRange: '22083-22099',
    internalIp: '10.88.0.2',
    expireDate: '2027-01-09',
    monthlyBwGb: 500,
    usedBwGb: 238,
    notes: '',
    sshRouteMode: 'system',
    sshProxyUrl: '',
    sshJumpHostId: '',
    sshBindNic: '',
    consoleUrl: '',
    consoleNote: '',
    status: 'online',
    lastRttMs: 946,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    createdAt: '2026-12-05T06:00:00Z',
    updatedAt: '2026-12-05T06:11:00Z',
    ...overrides,
  };
}

function makeSnapWithDirect(directProbe?: PhysicalDirectResult): string {
  const snap: Partial<ProbeSnapshot> = {
    hostId: 'host-nat-hk',
    network: { avgRttMs: 946, minRttMs: 920, maxRttMs: 980, lossPct: 0, samples: 2, reachable: true },
    directProbe,
    probedAt: '2026-12-05T06:11:00Z',
    stale: false,
  };
  return JSON.stringify(snap);
}

describe('Direct NIC Probe Diagnosis & HostOverviewTab Card UX', () => {
  it('classifies legacy FakeIP dial timeout and Chinese Windows Winsock errors cleanly', () => {
    expect(
      classifyDirectProbeFailureCode({
        physicalDirectReachable: false,
        physicalDirectError: 'dial tcp4 192.168.31.18:0->198.19.4.231:44939: i/o timeout',
      }),
    ).toBe('fakeip_blocked');

    expect(
      classifyDirectProbeFailureCode({
        physicalDirectReachable: false,
        physicalDirectError:
          'dial tcp4 192.168.31.18:0->203.0.113.1:44939: connectex: 由于目标计算机积极拒绝，无法连接。',
      }),
    ).toBe('connection_refused');

    expect(
      classifyDirectProbeFailureCode({
        physicalDirectReachable: false,
        physicalDirectError:
          'read tcp4 192.168.31.18:54321->203.0.113.1:22: wsarecv: 远程主机强迫关闭了一个现有的连接。',
      }),
    ).toBe('connection_reset');

    expect(
      classifyDirectProbeFailureCode({
        physicalDirectReachable: false,
        errorCode: 'ipv6_unavailable',
        physicalDirectError: 'host resolved only to IPv6',
      }),
    ).toBe('ipv6_unavailable');

    const zhFakeIp = buildDirectProbeDiagnosis(
      {
        physicalDirectReachable: false,
        physicalDirectRttMs: -1,
        physicalNicName: 'WLAN',
        physicalLocalIp: '192.168.31.18',
        physicalDirectError: 'dial tcp4 192.168.31.18:0->198.19.4.231:44939: i/o timeout',
      },
      {
        locale: 'zh-CN',
        hostTarget: 'hk-nat.example.com',
        hostPort: 44939,
        sshOnline: true,
      },
    );
    expect(zhFakeIp).not.toBeNull();
    expect(zhFakeIp?.code).toBe('fakeip_blocked');
    expect(zhFakeIp?.severity).toBe('warning');
    expect(zhFakeIp?.resolvedIp).toBe('198.19.4.231');
    expect(zhFakeIp?.targetSummary).toBe('hk-nat.example.com:44939 -> 198.19.4.231:44939');
    expect(zhFakeIp?.title).toBe('TUN FakeIP 拦截');
    expect(zhFakeIp?.detailHint).not.toContain('物理网卡');

    const enTimeoutOnline = buildDirectProbeDiagnosis(
      {
        physicalDirectReachable: false,
        physicalDirectRttMs: -1,
        errorCode: 'timeout',
        resolvedIp: '203.0.113.44',
        physicalDirectError: 'dial tcp4 192.168.31.18:0->203.0.113.44:44939: i/o timeout',
      },
      {
        locale: 'en-US',
        hostTarget: 'hk-nat.example.com',
        hostPort: 44939,
        sshOnline: true,
      },
    );
    expect(enTimeoutOnline?.code).toBe('timeout');
    expect(enTimeoutOnline?.severity).toBe('danger');
    expect(enTimeoutOnline?.title).toBe('Direct Timeout');
    expect(enTimeoutOnline?.shortHint).toContain('SSH is online');

    // IPv6 literals must be bracketed when formatting host:port and deduplicated when matching targetHost
    const ipv6FromDomain = buildDirectProbeDiagnosis(
      {
        physicalDirectReachable: false,
        physicalDirectRttMs: -1,
        errorCode: 'ipv6_unavailable',
        resolvedIp: '2001:db8::99',
        targetHost: 'v6only.example.com',
        targetPort: 44939,
      },
      { locale: 'en-US' },
    );
    expect(ipv6FromDomain?.targetSummary).toBe('v6only.example.com:44939 -> [2001:db8::99]:44939');

    const ipv6LiteralBracketed = buildDirectProbeDiagnosis(
      {
        physicalDirectReachable: false,
        physicalDirectRttMs: -1,
        errorCode: 'ipv6_unavailable',
        resolvedIp: '2001:db8::99',
        targetHost: '[2001:db8::99]',
        targetPort: 44939,
      },
      { locale: 'en-US' },
    );
    expect(ipv6LiteralBracketed?.targetSummary).toBe('[2001:db8::99]:44939');
  });

  it('replaces ugly raw Go FakeIP error on card face with clean structured diagnosis while preserving raw detail in Base UI tooltip without overlapping native title', async () => {
    const rawGoErr = 'dial tcp4 192.168.31.18:0->198.19.4.231:44939: i/o timeout';
    const host = makeHost({
      probeJson: makeSnapWithDirect({
        physicalDirectReachable: false,
        physicalDirectRttMs: -1,
        physicalNicName: 'WLAN',
        physicalLocalIp: '192.168.31.18',
        targetHost: 'hk-nat.example.com',
        targetPort: 44939,
        tunBypassVerified: true,
        physicalDirectError: rawGoErr,
        probedAt: '2026-12-05T06:11:00Z',
      }),
    });

    const onProbeDirect = vi.fn();
    const { container } = render(
      <HostOverviewTab
        host={host}
        locale="zh-CN"
        probing={false}
        onProbe={vi.fn()}
        onProbeDirect={onProbeDirect}
        onManageVault={vi.fn()}
      />,
    );

    const card = screen.getByTestId('host-physical-direct-card');
    expect(screen.getByTestId('host-direct-rtt').textContent).toBe('--');
    expect(screen.getByTestId('host-direct-nic-proof').textContent).toContain('WLAN');
    expect(screen.getByTestId('host-direct-nic-proof').textContent).toContain('192.168.31.18');

    // Card face displays clean localized badge + hint, NOT raw Go dial error text!
    const errRow = screen.getByTestId('host-direct-error');
    expect(errRow).toHaveAttribute('data-error-code', 'fakeip_blocked');
    expect(screen.getByTestId('host-direct-error-badge').textContent).toBe('TUN FakeIP 拦截');
    expect(screen.getByTestId('host-direct-error-hint').textContent).toContain('FakeIP');
    expect(card.textContent ?? '').not.toContain('dial tcp4');

    // No native title attribute on Base UI TooltipTrigger (prevents overlapping OS tooltip)
    expect(errRow).not.toHaveAttribute('title');
    expect(errRow.getAttribute('aria-label')).toContain(rawGoErr);

    // Opening Base UI tooltip via focus reveals full localized detail, target summary, and raw Go error
    fireEvent.focus(errRow);
    const tooltip = await screen.findByTestId('host-direct-error-tooltip');
    expect(tooltip.textContent ?? '').toContain('TUN FakeIP 拦截');
    expect(tooltip.textContent ?? '').toContain('hk-nat.example.com:44939 -> 198.19.4.231:44939');
    expect(tooltip.textContent ?? '').toContain(rawGoErr);

    // Zero CJK in .mono and zero banned terminology
    assertNoCjkInMonoElements(container);
    expect(card.textContent ?? '').not.toContain('[non-ascii-redacted]');
    expect(card.textContent ?? '').not.toMatch(/\bVPS\b|物理网卡|\bHITL\b/);

    fireEvent.click(screen.getByTestId('host-probe-direct-btn'));
    expect(onProbeDirect).toHaveBeenCalledTimes(1);
  });

  it('brackets IPv6 resolved targets cleanly in reachable tooltip and avoids redundant chip for literal IPv6 host', async () => {
    const domainToV6Host = makeHost({
      host: 'v6.example.com',
      port: 44939,
      probeJson: makeSnapWithDirect({
        physicalDirectReachable: true,
        physicalDirectRttMs: 88,
        physicalNicName: 'WLAN',
        physicalLocalIp: '2001:db8::1',
        targetHost: 'v6.example.com',
        targetPort: 44939,
        resolvedIp: '2001:db8::99',
        tunBypassVerified: true,
        probedAt: '2026-12-08T11:00:00Z',
      }),
    });

    const { rerender } = render(
      <HostOverviewTab
        host={domainToV6Host}
        locale="en-US"
        probing={false}
        onProbe={vi.fn()}
        onProbeDirect={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );

    const resolvedChip = screen.getByTestId('host-direct-resolved-ip');
    expect(resolvedChip.textContent).toContain('2001:db8::99');
    fireEvent.mouseEnter(resolvedChip);
    fireEvent.pointerMove(resolvedChip);
    fireEvent.focus(resolvedChip);
    const resolvedTooltip = await screen.findByTestId('host-direct-resolved-tooltip');
    expect(resolvedTooltip.textContent ?? '').toContain('v6.example.com:44939 -> [2001:db8::99]:44939');

    // Literal bracketed IPv6 host matching resolvedIp must NOT show a redundant resolved-ip chip
    const literalV6Host = makeHost({
      host: '[2001:db8::99]',
      port: 44939,
      probeJson: makeSnapWithDirect({
        physicalDirectReachable: true,
        physicalDirectRttMs: 88,
        physicalNicName: 'WLAN',
        physicalLocalIp: '2001:db8::1',
        targetHost: '2001:db8::99',
        targetPort: 44939,
        resolvedIp: '2001:db8::99',
        tunBypassVerified: true,
        probedAt: '2026-12-08T11:00:00Z',
      }),
    });
    rerender(
      <HostOverviewTab
        host={literalV6Host}
        locale="en-US"
        probing={false}
        onProbe={vi.fn()}
        onProbeDirect={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.queryByTestId('host-direct-resolved-ip')).not.toBeInTheDocument();
  });

  it('renders reachable domain direct probe with TUN-bypass badge, resolved IP proof, probing state, and CJK Windows NIC safety', () => {
    const reachableHost = makeHost({
      probeJson: makeSnapWithDirect({
        physicalDirectReachable: true,
        physicalDirectRttMs: 162,
        physicalNicName: 'WLAN',
        physicalLocalIp: '192.168.31.18',
        targetHost: 'hk-nat.example.com',
        targetPort: 44939,
        resolvedIp: '203.0.113.44',
        tunBypassVerified: true,
        probedAt: '2026-12-08T10:50:00Z',
      }),
    });

    const { container, rerender } = render(
      <HostOverviewTab
        host={reachableHost}
        locale="zh-CN"
        probing={false}
        probingDirect={false}
        onProbe={vi.fn()}
        onProbeDirect={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );

    expect(screen.getByTestId('host-direct-rtt').textContent).toBe('162ms');
    expect(screen.getByTestId('host-direct-status-badge').textContent).toBe('本机直连可达');
    expect(screen.getByTestId('host-direct-tun-badge').textContent).toBe('已绕过 TUN');
    expect(screen.getByTestId('host-direct-resolved-ip').textContent).toContain('203.0.113.44');
    expect(screen.queryByTestId('host-direct-error')).not.toBeInTheDocument();
    assertNoCjkInMonoElements(container);
    expect(container.textContent ?? '').not.toContain('[non-ascii-redacted]');

    // Probing state shows calm Probing badge and disables refresh button
    rerender(
      <HostOverviewTab
        host={reachableHost}
        locale="en-US"
        probing={false}
        probingDirect={true}
        onProbe={vi.fn()}
        onProbeDirect={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-direct-status-badge').textContent).toBe('Probing…');
    expect(screen.getByTestId('host-probe-direct-btn')).toBeDisabled();

    // Chinese Windows NIC + Chinese Winsock error stays clean & ASCII-safe in .mono
    const zhWinErrHost = makeHost({
      probeJson: makeSnapWithDirect({
        physicalDirectReachable: false,
        physicalDirectRttMs: -1,
        physicalNicName: '以太网',
        physicalLocalIp: '192.168.1.25',
        errorCode: 'connection_refused',
        physicalDirectError:
          'dial tcp4 192.168.1.25:0->203.0.113.44:44939: connectex: 由于目标计算机积极拒绝，无法连接。',
        probedAt: '2026-12-08T10:51:00Z',
      }),
    });
    rerender(
      <HostOverviewTab
        host={zhWinErrHost}
        locale="zh-CN"
        probing={false}
        probingDirect={false}
        onProbe={vi.fn()}
        onProbeDirect={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-direct-error')).toHaveAttribute(
      'data-error-code',
      'connection_refused',
    );
    expect(screen.getByTestId('host-direct-error-badge').textContent).toBe('目标端口拒连');
    expect(screen.getByTestId('host-physical-direct-card').textContent ?? '').not.toContain(
      'connectex',
    );
    assertNoCjkInMonoElements(container);
    expect(container.textContent ?? '').not.toContain('[non-ascii-redacted]');

    // Unprobed host shows calm pending hint instead of blank footer
    const unprobedHost = makeHost({ probeJson: '{}' });
    rerender(
      <HostOverviewTab
        host={unprobedHost}
        locale="zh-CN"
        probing={false}
        onProbe={vi.fn()}
        onProbeDirect={vi.fn()}
        onManageVault={vi.fn()}
      />,
    );
    expect(screen.getByTestId('host-direct-pending-hint')).toBeInTheDocument();
  });
});
