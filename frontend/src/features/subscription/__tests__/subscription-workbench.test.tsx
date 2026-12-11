import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { qrSvg } from '@/lib/qr-svg';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { HostsApi, SubscriptionsApi, type HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { enUS } from '@/lib/locales/en-US';
import { zhCN } from '@/lib/locales/zh-CN';
import {
  resetStandaloneSubscriptionState,
  standaloneSaveNode,
} from '@/lib/subscription-standalone';
import { DETOUR_RELAY_GROUP_SENTINEL } from '@/lib/subscription-types';
import { SubscriptionWorkbench } from '../SubscriptionWorkbench';
import { SUBSCRIPTION_QR_PREF_KEY, encodeBase64Utf8 } from '../subscriptionQrHelper';

const MOCK_HOSTS: HostRecord[] = [
  {
    id: 'jp-tokyo-01',
    name: 'Tokyo Edge 01',
    host: '203.0.113.42',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp-tokyo-01',
    hostKeyFp: '',
    tagsJson: '[]',
    role: 'direct',
    provider: 'mock',
    region: 'JP',
    expireDate: '2027-06-30',
    monthlyBwGb: 1000,
    usedBwGb: 180,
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
    id: 'us-lax-03',
    name: 'LA Landing 03',
    host: '192.0.2.88',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/us-lax-03',
    hostKeyFp: '',
    tagsJson: '[]',
    role: 'landing',
    provider: 'mock',
    region: 'US',
    expireDate: '2027-06-30',
    monthlyBwGb: 2000,
    usedBwGb: 240,
    status: 'online',
    lastRttMs: 142,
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

function selectBaseUiOption(trigger: HTMLElement, labelMatcher: RegExp | string): Promise<void> {
  fireEvent.pointerDown(trigger);
  fireEvent.mouseDown(trigger);
  fireEvent.pointerUp(trigger);
  fireEvent.mouseUp(trigger);
  fireEvent.click(trigger);
  return waitFor(() => {
    const options = screen.getAllByRole('option');
    const target = options.find((el) => {
      const text = el.textContent ?? '';
      return typeof labelMatcher === 'string' ? text.includes(labelMatcher) : labelMatcher.test(text);
    });
    expect(target, `Option matching ${String(labelMatcher)} not found`).toBeDefined();
    fireEvent.pointerDown(target!);
    fireEvent.mouseDown(target!);
    fireEvent.pointerUp(target!);
    fireEvent.mouseUp(target!);
    fireEvent.click(target!);
  });
}

function assertNoCjkInMono(root: ParentNode): void {
  for (const el of Array.from(root.querySelectorAll('.mono, code, pre, kbd'))) {
    expect(hasCjk(el.textContent ?? ''), `CJK leaked into mono element: ${el.textContent}`).toBe(
      false,
    );
  }
}

describe('Nodes & Subscriptions Workbench (4 Tabs, Shared Relay Hub, V4 DNS/Scenario Routing, Offline QR & i18n)', () => {
  const prevGetAnimations = Element.prototype.getAnimations;

  beforeEach(() => {
    if (typeof Element.prototype.getAnimations !== 'function') {
      Element.prototype.getAnimations = () => [];
    }
    window.localStorage.clear();
    resetStandaloneSubscriptionState();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    Element.prototype.getAnimations = prevGetAnimations;
  });

  it('NodesPoolTab: enforces Strict promotion ConfirmDialog guard, imports HTTP residential node defaulting to __relay_group__, and blocks plaintext direct dial', async () => {
    const onJumpToHost = vi.fn();
    const { container, baseElement } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench
          locale="zh-CN"
          hosts={MOCK_HOSTS}
          onJumpToHost={onJumpToHost}
          initialTab="nodes"
        />
      </div>,
    );

    expect(await screen.findByTestId('sub-nodes-tab')).toBeInTheDocument();
    expect(await screen.findByTestId('sub-node-row-node-jp-vless')).toBeInTheDocument();
    expect(screen.getByTestId('sub-node-row-node-us-vless')).toBeInTheDocument();
    expect(screen.getByTestId('sub-node-row-node-sub-sg')).toBeInTheDocument();

    // Pure node pool: zero connector sync buttons in NodesPoolTab or floating relay bar
    expect(container.textContent).not.toContain('Webshare');

    // Redundant line-2 host jump chip removed; ★ primary protocol star preserved
    expect(screen.queryByTestId('sub-node-host-jump-node-jp-vless')).toBeNull();
    expect(screen.getByTestId('sub-node-primary-node-jp-vless')).toBeInTheDocument();

    // External subscription node shows multiplier badge + clickable "机场 · <source>" badge on line 1
    expect(screen.getByTestId('sub-node-multiplier-node-sub-sg').textContent).toBe('1.5x');
    const sourceJump = screen.getByTestId('sub-node-source-jump-node-sub-sg');
    expect(sourceJump.textContent).toContain('机场 · 亚太高速多线订阅');

    // Toggle primary protocol star on jp-tokyo-01 from VLESS to AnyTLS
    const anytlsStar = screen.getByTestId('sub-node-primary-node-jp-anytls');
    expect(anytlsStar).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(anytlsStar);
    await waitFor(() => {
      expect(screen.getByTestId('sub-node-primary-node-jp-anytls')).toHaveAttribute(
        'aria-pressed',
        'true',
      );
      expect(screen.getByTestId('sub-node-primary-node-jp-vless')).toHaveAttribute(
        'aria-pressed',
        'false',
      );
    });

    // HARD SECURITY GUARD: promoting a non-strict node to Strict MUST open ConfirmDialog first
    const usTierTrigger = screen.getByTestId('sub-node-tier-node-us-vless');
    await selectBaseUiOption(usTierTrigger, /严选/);
    expect(await screen.findByTestId('sub-strict-confirm-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sub-strict-confirm-dialog-confirm'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-strict-confirm-dialog')).toBeNull();
      expect(screen.getByTestId('sub-node-tier-node-us-vless').textContent).toContain('严选');
    });

    // Manual URI paste import supports both VLESS and HTTP/SOCKS5 static residential URIs
    fireEvent.click(screen.getByTestId('sub-open-import-uri-btn'));
    expect(await screen.findByTestId('sub-import-uri-dialog')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('sub-import-uri-textarea'), {
      target: {
        value: [
          'vless://11111111-2222-3333-4444-555555555555@198.51.100.77:443?security=reality#Manual-SG-Node',
          'http://resuser:supersecretpass@154.12.88.9:8080#US-Static-Home',
        ].join('\n'),
      },
    });
    fireEvent.click(screen.getByTestId('sub-import-uri-submit'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-import-uri-dialog')).toBeNull();
      expect(screen.getByTestId('sub-nodes-success')).toBeInTheDocument();
    });
    expect(container.textContent).toContain('Manual-SG-Node');
    expect(container.textContent).toContain('US-Static-Home');
    // Plaintext residential password must NEVER appear in DOM
    expect(baseElement.textContent).not.toContain('supersecretpass');

    // Imported HTTP node automatically defaults its detour to Follow "Relay" Group (__relay_group__)
    const resRow = Array.from(
      container.querySelectorAll('[data-testid^="sub-node-row-node-man-"]'),
    ).find((el) => (el.textContent ?? '').includes('US-Static-Home')) as HTMLElement;
    expect(resRow).toBeTruthy();
    expect(resRow.textContent).toContain('HTTP');
    expect(resRow.textContent).toContain('跟随「中转」策略组');

    // Selecting __relay_group__ on a regular encrypted node works cleanly
    const sgDetourTrigger = screen.getByTestId('sub-node-detour-node-sub-sg');
    await selectBaseUiOption(sgDetourTrigger, /跟随「中转」策略组/);
    await waitFor(() => {
      expect(screen.getByTestId('sub-node-detour-node-sub-sg').textContent).toContain(
        '跟随「中转」策略组',
      );
    });
    expect(DETOUR_RELAY_GROUP_SENTINEL).toBe('__relay_group__');

    // Open Detour select on the HTTP residential node: Direct option is disabled (plaintext leak guard)
    const resDetourTrigger = within(resRow).getByLabelText('前置拨号');
    fireEvent.pointerDown(resDetourTrigger);
    fireEvent.mouseDown(resDetourTrigger);
    fireEvent.pointerUp(resDetourTrigger);
    fireEvent.mouseUp(resDetourTrigger);
    fireEvent.click(resDetourTrigger);
    const detourOptions = await screen.findAllByRole('option');
    const directOpt = detourOptions.find((el) => (el.textContent ?? '').includes('禁直连'));
    expect(directOpt).toBeTruthy();
    expect(directOpt).toHaveAttribute('aria-disabled', 'true');
    const relayOpt = detourOptions.find((el) =>
      (el.textContent ?? '').includes('跟随「中转」策略组'),
    );
    expect(relayOpt).toBeTruthy();
    fireEvent.pointerDown(relayOpt!);
    fireEvent.mouseDown(relayOpt!);
    fireEvent.pointerUp(relayOpt!);
    fireEvent.mouseUp(relayOpt!);
    fireEvent.click(relayOpt!);

    // Plaintext residential direct-dial guard also blocks saving active HTTP node with empty detourNodeId
    expect(() =>
      standaloneSaveNode({
        id: 'node-bad-plain',
        name: 'Bad-Plain-HTTP',
        sourceType: 'manual',
        stableFingerprint: 'fp-bad-plain',
        protocol: 'http',
        server: '154.12.0.1',
        port: 8080,
        configJson: '{}',
        secretRef: 'vault://node/bad_plain',
        detourNodeId: '',
        tier: 'proxy',
        tierLocked: false,
        isPrimary: false,
        tags: [],
        rttMs: 0,
        throughputMbps: 0,
        status: 'active',
      }),
    ).toThrow(/detour relay/i);

    assertNoCjkInMono(baseElement);

    // Clicking external node's airport source badge switches cleanly to the Sources tab
    fireEvent.click(screen.getByTestId('sub-node-source-jump-node-sub-sg'));
    expect(await screen.findByTestId('sub-sources-tab')).toBeInTheDocument();
  });

  it('SourcesTab: masks URL via SecretInput, defaults UA to auto, shows nodeCount/totalNodeCount, enforces safe default tier lock omitting Strict, saves new source, and renders Sync diff summary', async () => {
    const { baseElement } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="sources" />
      </div>,
    );

    expect(await screen.findByTestId('sub-sources-tab')).toBeInTheDocument();
    const demoCard = await screen.findByTestId('sub-source-card-sub-src-demo-01');
    expect(demoCard).toBeInTheDocument();
    expect(screen.getByTestId('sub-source-count-sub-src-demo-01').textContent).toBe('2 / 16');

    // 1-click Sync surfaces diff summary cleanly
    fireEvent.click(screen.getByTestId('sub-source-sync-sub-src-demo-01'));
    expect(await screen.findByTestId('sub-source-sync-diff-sub-src-demo-01')).toBeInTheDocument();

    // Add Source modal uses SecretInput (password-masked), defaults UA to 'auto', AND omits Strict from defaultTier choices
    fireEvent.click(screen.getByTestId('sub-add-source-btn'));
    expect(await screen.findByTestId('sub-source-modal')).toBeInTheDocument();

    expect((screen.getByTestId('sub-source-ua-input') as HTMLInputElement).value).toBe('auto');

    const urlInput = screen.getByTestId('sub-source-url-input') as HTMLInputElement;
    expect(urlInput.type).toBe('password');

    const tierSelect = screen.getByTestId('sub-source-tier-select');
    fireEvent.pointerDown(tierSelect);
    fireEvent.mouseDown(tierSelect);
    fireEvent.pointerUp(tierSelect);
    fireEvent.mouseUp(tierSelect);
    fireEvent.click(tierSelect);
    const tierOptions = await screen.findAllByRole('option');
    const optionTexts = tierOptions.map((o) => o.textContent ?? '');
    expect(optionTexts.some((t) => t.includes('普通'))).toBe(true);
    expect(optionTexts.some((t) => t.includes('下载'))).toBe(true);
    expect(optionTexts.some((t) => t.includes('严选'))).toBe(false);
    // Pick Download tier
    const dlOpt = tierOptions.find((o) => (o.textContent ?? '').includes('下载'))!;
    fireEvent.pointerDown(dlOpt);
    fireEvent.mouseDown(dlOpt);
    fireEvent.pointerUp(dlOpt);
    fireEvent.mouseUp(dlOpt);
    fireEvent.click(dlOpt);

    fireEvent.change(screen.getByTestId('sub-source-name-input'), {
      target: { value: '欧洲备用大带宽源' },
    });
    fireEvent.change(urlInput, {
      target: { value: 'https://provider.example.net/sub?token=masked-secret-value' },
    });
    fireEvent.click(screen.getByTestId('sub-source-save-btn'));

    await waitFor(() => {
      expect(screen.queryByTestId('sub-source-modal')).toBeNull();
    });
    expect(screen.getByTestId('sub-sources-tab').textContent).toContain('欧洲备用大带宽源');
    // Plaintext secret URL must NEVER be rendered in DOM
    expect(baseElement.textContent).not.toContain('masked-secret-value');
    assertNoCjkInMono(baseElement);
  });

  it('RoutingTab: manages custom Policy Groups, toggles DNS/IP strategy & ToDesk scenario with Dual DNS+Route Simulator, and renders L1 process badge + .jsonc escape hatch', async () => {
    const { container } = render(
      <div style={{ width: 1200, height: 820, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="routing" />
      </div>,
    );

    expect(await screen.findByTestId('sub-routing-l1')).toBeInTheDocument();
    // DNS & IP Resolution switches
    expect(screen.getByTestId('sub-routing-fakeip')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-dns-split')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-ecs-evaluate')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-reject-quic')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-block-aaaa')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-block-svcb')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-mtu-input')).toBeInTheDocument();

    // Policy Groups Card: shows Daily, Claude, AI, Download, and Relay Hub + supports custom group add/delete
    expect(screen.getByTestId('sub-routing-group-proxy')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-group-strict')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-group-quality')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-group-download')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-group-relay')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-group-relay').textContent).toContain('共用前置跳板组');

    fireEvent.click(screen.getByTestId('sub-routing-add-group-btn'));
    expect(await screen.findByTestId('sub-routing-new-group-form')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('sub-routing-new-group-name'), {
      target: { value: 'Streaming' },
    });
    fireEvent.change(screen.getByTestId('sub-routing-new-group-desc'), {
      target: { value: 'Netflix / Disney+' },
    });
    fireEvent.click(screen.getByTestId('sub-routing-new-group-confirm'));
    expect(await screen.findByTestId('sub-routing-group-grp_streaming')).toBeInTheDocument();

    // Delete custom group cleanly
    fireEvent.click(screen.getByTestId('sub-routing-group-delete-grp_streaming'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-routing-group-grp_streaming')).toBeNull();
    });

    // Scenario Optimizations: expand ToDesk scenario & verify simulator
    expect(screen.getByTestId('sub-routing-scenario-sc_remote_desktop')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-scenario-sc_wechat_meeting')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-scenario-sc_cn_mirrors')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-scenario-sc_ai_split')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('sub-routing-scenario-toggle-sc_remote_desktop'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-routing-scenario-sc_remote_desktop').textContent).toContain(
        'todesk.com',
      );
      expect(screen.getByTestId('sub-routing-scenario-sc_remote_desktop').textContent).toContain(
        'ToDesk.exe',
      );
    });

    // Quick test pill ToDesk.exe -> Direct + desktop-only process strip note
    fireEvent.click(screen.getByTestId('sub-routing-quick-todesk'));
    expect(await screen.findByTestId('sub-routing-tester-result')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-tester-dns-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-tester-route-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-tester-slot').textContent).toContain('直连');
    expect(screen.getByTestId('sub-routing-tester-mobile-note')).toBeInTheDocument();

    // Toggling ToDesk scenario OFF updates simulator to fallback slot immediately
    fireEvent.click(screen.getByTestId('sub-routing-scenario-switch-sc_remote_desktop'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-routing-tester-layer').textContent).toBe('FINAL');
    });
    // Re-enable ToDesk scenario
    fireEvent.click(screen.getByTestId('sub-routing-scenario-switch-sc_remote_desktop'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-routing-tester-slot').textContent).toContain('直连');
    });

    // Quick test HF model weights -> offloaded to Download group instead of AI
    fireEvent.click(screen.getByTestId('sub-routing-quick-hf'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-routing-tester-slot').textContent).toContain('下载');
    });

    // Quick test unknown domestic .cn domain -> ECS + geoip-cn Direct when ON, fallback when OFF
    fireEvent.click(screen.getByTestId('sub-routing-quick-cn'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-routing-tester-slot').textContent).toContain('直连');
      expect(screen.getByTestId('sub-routing-tester-dns').textContent).toContain('ECS');
    });
    fireEvent.click(screen.getByTestId('sub-routing-ecs-evaluate'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-routing-tester-layer').textContent).toBe('FINAL');
    });

    // L1 custom rules: add new rule row, preserve trailing comma, and show desktop-only badge on process_name
    const beforeRules = container.querySelectorAll('[data-testid^="sub-routing-rule-values-"]').length;
    fireEvent.click(screen.getByTestId('sub-routing-add-rule-btn'));
    await waitFor(() => {
      expect(container.querySelectorAll('[data-testid^="sub-routing-rule-values-"]').length).toBe(
        beforeRules + 1,
      );
    });
    const addedRuleInput = screen.getByTestId(
      `sub-routing-rule-values-${beforeRules}`,
    ) as HTMLInputElement;
    fireEvent.change(addedRuleInput, { target: { value: 'claude.ai, ' } });
    expect(addedRuleInput.value).toBe('claude.ai, ');
    fireEvent.change(addedRuleInput, { target: { value: 'AnyDesk.exe' } });

    await selectBaseUiOption(screen.getByTestId(`sub-routing-rule-match-${beforeRules}`), /进程名/);
    expect(
      await screen.findByTestId(`sub-routing-rule-process-badge-${beforeRules}`),
    ).toBeInTheDocument();

    // L2 business rule-set cards remain intact
    expect(screen.getByTestId('sub-routing-l2-l2-claude-strict')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-l2-l2-ai-social-quality')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-l2-l2-dev-download')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-l2-l2-cn-direct')).toBeInTheDocument();

    // .jsonc local template escape hatch starts collapsed by default
    const jsoncToggle = screen.getByTestId('sub-routing-jsonc-toggle');
    expect(jsoncToggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('sub-routing-jsonc-path')).toBeNull();
    fireEvent.click(jsoncToggle);
    expect(jsoncToggle).toHaveAttribute('aria-expanded', 'true');
    expect(await screen.findByTestId('sub-routing-jsonc-path')).toBeInTheDocument();

    assertNoCjkInMono(container);
  });

  it('PublishTab: runs Node Assembly (opt-in external airport + conditional quota), Cloudflare Workers mode, Pre-Flight Compile, Connectivity Test, direct SVG QR (zero "离线二维码" button), and ConfirmDialogs', async () => {
    const { container, baseElement } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="publish" />
      </div>,
    );

    expect(await screen.findByTestId('sub-publish-tab')).toBeInTheDocument();
    expect(await screen.findByTestId('sub-profile-item-sp-mobile-main')).toBeInTheDocument();
    expect(screen.getByTestId('sub-assembly-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-profile-primary-only')).toBeInTheDocument();
    expect(screen.getByTestId('sub-strict-policy-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-profile-region-auto')).toBeInTheDocument();

    // External airport source is opt-in (unchecked) by default -> remote quota settings hidden!
    const extChip = screen.getByTestId('sub-assembly-ext-sub-src-demo-01');
    expect(extChip).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByTestId('sub-remote-quota-settings')).toBeNull();
    expect(screen.getByTestId('sub-assembly-count-badge').textContent).toContain('2 / 5');

    // Opting in the external airport source reveals Remote Quota settings & updates live assembled count
    fireEvent.click(extChip);
    expect(extChip).toHaveAttribute('aria-pressed', 'true');
    expect(await screen.findByTestId('sub-remote-quota-settings')).toBeInTheDocument();
    expect(screen.getByTestId('sub-profile-quota-header-mode')).toBeInTheDocument();
    expect(screen.getByTestId('sub-profile-inject-quota-nodes')).toBeInTheDocument();
    expect(screen.getByTestId('sub-assembly-count-badge').textContent).toContain('4 / 5');

    // Click a matched node chip to exclude it, then click again to restore it
    const subSgChip = screen.getByTestId('sub-assembly-node-chip-node-sub-sg');
    fireEvent.click(subSgChip);
    expect(screen.getByTestId('sub-assembly-count-badge').textContent).toContain('3 / 5');
    fireEvent.click(subSgChip);
    expect(screen.getByTestId('sub-assembly-count-badge').textContent).toContain('4 / 5');

    // Switch between rule and manual mode cleanly (keep external source opted-in so Download/Proxy groups are populated)
    fireEvent.click(screen.getByTestId('sub-assembly-mode-manual'));
    expect(await screen.findByTestId('sub-assembly-manual-chips')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sub-assembly-mode-rule'));
    expect(await screen.findByTestId('sub-assembly-preview-chips')).toBeInTheDocument();

    // On-Demand Connectivity Test surfaces structured per-group result without blocking publish
    fireEvent.click(screen.getByTestId('sub-test-connectivity-btn'));
    expect(await screen.findByTestId('sub-connectivity-result-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-connectivity-status-badge').textContent).toContain('连通正常');
    expect(screen.getByTestId('sub-connectivity-group-strict')).toBeInTheDocument();

    // Unchecking external source hides remote quota settings again
    fireEvent.click(screen.getByTestId('sub-assembly-ext-sub-src-demo-01'));
    expect(screen.queryByTestId('sub-remote-quota-settings')).toBeNull();

    // Pre-Flight Compile & Preview renders status + Strict Guard badge + redacted preview
    fireEvent.click(screen.getByTestId('sub-preview-compile-btn'));
    expect(await screen.findByTestId('sub-compile-preview-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-compile-status-badge')).toBeInTheDocument();
    expect(screen.getByTestId('sub-strict-guard-badge')).toBeInTheDocument();
    const previewText = screen.getByTestId('sub-compile-redacted-preview').textContent ?? '';
    expect(previewText).toContain('[REDACTED_SECRET]');
    expect(previewText).toContain('"mtu": 1400');
    expect(previewText).not.toContain('[non-ascii-redacted]');
    expect(baseElement.textContent).not.toContain('[non-ascii-redacted]');

    // Init Publish Host opens confirmation dialog (SFTP mode)
    fireEvent.click(screen.getByTestId('sub-init-host-btn'));
    expect(await screen.findByTestId('sub-init-host-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sub-init-host-dialog-cancel'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-init-host-dialog')).toBeNull();
    });

    // Delivery card: masked URL + DIRECT scannable SVG QR (NO "离线二维码" button!) + "复制链接"
    expect(screen.getByTestId('sub-delivery-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-masked-url').textContent).toContain('***');
    expect(screen.queryByTestId('sub-show-qr-btn')).toBeNull();
    expect(container.textContent).not.toContain('离线二维码');
    const qrImg = (await screen.findByTestId('sub-offline-qr-img')) as HTMLImageElement;
    expect(qrImg.src).toMatch(/^data:image\/svg\+xml;charset=utf-8,/);
    expect(qrImg.src).not.toMatch(/^https?:\/\//);
    expect(screen.getByTestId('sub-copy-url-btn').textContent).toContain('复制链接');

    // Switch to Cloudflare Workers publish mode -> shows Worker name, custom domain, readiness row
    await selectBaseUiOption(screen.getByTestId('sub-profile-mode-select'), /Cloudflare/);
    expect(await screen.findByTestId('sub-profile-cf-worker-name')).toBeInTheDocument();
    expect(screen.getByTestId('sub-profile-cf-custom-domain')).toBeInTheDocument();
    expect(screen.getByTestId('sub-cf-readiness')).toBeInTheDocument();

    // Rotate Token requires ConfirmDialog and appends publish history log
    const historyCard = screen.getByTestId('sub-publish-history');
    const beforeLogs = within(historyCard).queryAllByTestId(/^sub-publish-log-/).length;
    fireEvent.click(screen.getByTestId('sub-rotate-token-btn'));
    expect(await screen.findByTestId('sub-rotate-token-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sub-rotate-token-dialog-confirm'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-rotate-token-dialog')).toBeNull();
      expect(within(historyCard).queryAllByTestId(/^sub-publish-log-/).length).toBeGreaterThan(
        beforeLogs,
      );
    });

    // Revoke requires ConfirmDialog and completes cleanly
    fireEvent.click(screen.getByTestId('sub-revoke-btn'));
    expect(await screen.findByTestId('sub-revoke-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sub-revoke-dialog-confirm'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-revoke-dialog')).toBeNull();
      expect(screen.getByTestId('sub-publish-status')).toBeInTheDocument();
    });

    assertNoCjkInMono(baseElement);
    assertNoCjkInMono(container);
  });

  it('PublishTab: 4-pill QR switcher toggles format-pinned deep links, persists localStorage preference, filters sftp_static pills, and keeps Copy Link bare', async () => {
    const qrSpy = vi.spyOn(qrSvg, 'toSvg');
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const cfBase = 'https://sub.example.com/s/cf_tok_1234567890abcdef';
    const revealSpy = vi.spyOn(SubscriptionsApi, 'revealPublishURL');
    revealSpy.mockResolvedValue({
      subscribeUrl: 'https://static.example.com/s/st_tok_1234567890/mobile-main.json',
      singboxImportUrl:
        'sing-box://import-remote-profile?url=https%3A%2F%2Fstatic.example.com%2Fs%2Fst_tok_1234567890%2Fmobile-main.json#My%20Mobile%20Sub',
      deployMode: 'sftp_static',
      targetFormat: 'singbox_mobile',
      profileName: 'My Mobile Sub',
      fileName: 'mobile-main.json',
    });

    const view = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="publish" />
      </div>,
    );

    const qrImg = (await screen.findByTestId('sub-offline-qr-img')) as HTMLImageElement;
    expect(qrImg).toHaveAttribute('data-qr-mode', 'singbox');
    expect(screen.getByTestId('sub-qr-mode-switcher')).toBeInTheDocument();
    expect(screen.getByTestId('sub-qr-mode-singbox')).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('sub-qr-mode-url')).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByTestId('sub-qr-mode-clash')).toBeNull();
    expect(screen.queryByTestId('sub-qr-mode-shadowrocket')).toBeNull();

    revealSpy.mockResolvedValue({
      subscribeUrl: cfBase,
      singboxImportUrl: `sing-box://import-remote-profile?url=${encodeURIComponent(`${cfBase}?format=singbox`)}#My%20Mobile%20Sub`,
      clashImportUrl: `clash://install-config?url=${encodeURIComponent(`${cfBase}?format=clash`)}&name=My+Mobile+Sub`,
      shadowrocketImportUrl: `shadowrocket://add/sub://${encodeBase64Utf8(`${cfBase}?format=uri`)}?remark=My+Mobile+Sub`,
      deployMode: 'cloudflare_worker',
      targetFormat: 'singbox_mobile',
      profileName: 'My Mobile Sub',
      fileName: 'mobile-main',
    });

    await selectBaseUiOption(screen.getByTestId('sub-profile-mode-select'), /Cloudflare/);

    await waitFor(() => {
      expect(screen.getByTestId('sub-qr-mode-singbox')).toBeInTheDocument();
      expect(screen.getByTestId('sub-qr-mode-clash')).toBeInTheDocument();
      expect(screen.getByTestId('sub-qr-mode-shadowrocket')).toBeInTheDocument();
      expect(screen.getByTestId('sub-qr-mode-url')).toBeInTheDocument();
    });

    await waitFor(() => {
      expect(qrSpy).toHaveBeenCalledWith(
        expect.stringContaining(`${encodeURIComponent(`${cfBase}?format=singbox`)}#My%20Mobile%20Sub`),
        expect.any(Object),
      );
    });

    fireEvent.click(screen.getByTestId('sub-qr-mode-clash'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-qr-mode-clash')).toHaveAttribute('aria-pressed', 'true');
      expect(qrSpy).toHaveBeenCalledWith(
        expect.stringContaining(encodeURIComponent(`${cfBase}?format=clash`)),
        expect.any(Object),
      );
    });
    expect(window.localStorage.getItem(SUBSCRIPTION_QR_PREF_KEY)).toBe('clash');

    fireEvent.click(screen.getByTestId('sub-qr-mode-shadowrocket'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-qr-mode-shadowrocket')).toHaveAttribute('aria-pressed', 'true');
      expect(qrSpy).toHaveBeenCalledWith(
        expect.stringContaining(`shadowrocket://add/sub://${encodeBase64Utf8(`${cfBase}?format=uri`)}`),
        expect.any(Object),
      );
    });
    expect(window.localStorage.getItem(SUBSCRIPTION_QR_PREF_KEY)).toBe('shadowrocket');

    fireEvent.click(screen.getByTestId('sub-qr-mode-url'));
    await waitFor(() => {
      expect(screen.getByTestId('sub-qr-mode-url')).toHaveAttribute('aria-pressed', 'true');
      expect(qrSpy).toHaveBeenCalledWith(cfBase, expect.any(Object));
    });
    expect(window.localStorage.getItem(SUBSCRIPTION_QR_PREF_KEY)).toBe('url');

    fireEvent.click(screen.getByTestId('sub-copy-url-btn'));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(cfBase);
    });

    assertNoCjkInMono(view.container);
    view.unmount();

    const remounted = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="en-US" hosts={MOCK_HOSTS} initialTab="publish" />
      </div>,
    );
    await waitFor(() => {
      expect(screen.getByTestId('sub-qr-mode-url')).toHaveAttribute('aria-pressed', 'true');
      expect(screen.getByTestId('sub-qr-mode-url').textContent).toBe('Raw URL');
    });
    assertNoCjkInMono(remounted.container);
    expect(hasCjk(screen.getByTestId('sub-qr-mode-switcher').textContent ?? '')).toBe(false);
    remounted.unmount();
  });

  it('PublishTab: profile card ContextMenu supports Copy Link, Rename focus, Duplicate draft, Republish, Revoke confirm, and Delete with ConfirmDialog down to empty state', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    const deleteSpy = vi.spyOn(SubscriptionsApi, 'deleteSubscriptionProfile');
    const publishSpy = vi.spyOn(SubscriptionsApi, 'publishSubscription');
    const revealSpy = vi.spyOn(SubscriptionsApi, 'revealPublishURL');
    revealSpy.mockResolvedValue({
      subscribeUrl: 'https://sub.example.com/s/bare_tok_ctx_01/mobile-main.json',
      singboxImportUrl: 'sing-box://import-remote-profile?url=https%3A%2F%2Fsub.example.com%2Fs%2Fbare_tok_ctx_01%2Fmobile-main.json',
      deployMode: 'sftp_static',
      targetFormat: 'singbox_mobile',
      profileName: '手机主力',
      fileName: 'mobile-main.json',
    });

    const view = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="publish" />
      </div>,
    );

    const mobileCard = await screen.findByTestId('sub-profile-item-sp-mobile-main');
    const desktopCard = await screen.findByTestId('sub-profile-item-sp-desktop-win');

    fireEvent.contextMenu(mobileCard);
    const mobileMenu = await screen.findByTestId('publish-profile-ctx-menu-sp-mobile-main');
    expect(mobileMenu).toBeInTheDocument();
    const copyItem = screen.getByTestId('publish-profile-ctx-copy-sp-mobile-main');
    const renameItem = screen.getByTestId('publish-profile-ctx-rename-sp-mobile-main');
    const duplicateItem = screen.getByTestId('publish-profile-ctx-duplicate-sp-mobile-main');
    const publishItem = screen.getByTestId('publish-profile-ctx-publish-sp-mobile-main');
    const revokeItem = screen.getByTestId('publish-profile-ctx-revoke-sp-mobile-main');
    const deleteItem = screen.getByTestId('publish-profile-ctx-delete-sp-mobile-main');

    expect(copyItem).not.toHaveAttribute('aria-disabled', 'true');
    expect(renameItem).toBeInTheDocument();
    expect(duplicateItem).toBeInTheDocument();
    expect(publishItem.textContent).toContain('重新发布');
    expect(revokeItem).not.toHaveAttribute('aria-disabled', 'true');
    expect(deleteItem.className).toContain('text-[var(--rh-danger)]');

    fireEvent.click(copyItem);
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(
        'https://sub.example.com/s/bare_tok_ctx_01/mobile-main.json',
      );
      expect(screen.getByTestId('sub-publish-status').textContent).toContain('手机主力');
    });

    fireEvent.contextMenu(desktopCard);
    await screen.findByTestId('publish-profile-ctx-menu-sp-desktop-win');
    expect(screen.getByTestId('publish-profile-ctx-copy-sp-desktop-win')).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(screen.getByTestId('publish-profile-ctx-revoke-sp-desktop-win')).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    fireEvent.click(screen.getByTestId('publish-profile-ctx-rename-sp-desktop-win'));
    await waitFor(() => {
      const nameInput = screen.getByTestId('sub-profile-name-input') as HTMLInputElement;
      expect(nameInput.value).toBe('Windows 桌面');
      expect(document.activeElement).toBe(nameInput);
    });

    fireEvent.contextMenu(screen.getByTestId('sub-profile-item-sp-mobile-main'));
    fireEvent.click(await screen.findByTestId('publish-profile-ctx-duplicate-sp-mobile-main'));
    await waitFor(() => {
      const nameInput = screen.getByTestId('sub-profile-name-input') as HTMLInputElement;
      expect(nameInput.value).toBe('手机主力 副本');
      expect(screen.getByTestId('sub-profile-unsaved-badge')).toBeInTheDocument();
      expect(screen.getByTestId('sub-delivery-unpublished')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByTestId('sub-profile-save-btn'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-profile-unsaved-badge')).toBeNull();
      expect(view.container.querySelectorAll('[data-testid^="sub-profile-item-"]').length).toBe(3);
    });

    fireEvent.contextMenu(screen.getByTestId('sub-profile-item-sp-desktop-win'));
    fireEvent.click(await screen.findByTestId('publish-profile-ctx-publish-sp-desktop-win'));
    await waitFor(() => {
      expect(publishSpy).toHaveBeenCalledWith('sp-desktop-win');
    });

    fireEvent.contextMenu(screen.getByTestId('sub-profile-item-sp-mobile-main'));
    fireEvent.click(await screen.findByTestId('publish-profile-ctx-revoke-sp-mobile-main'));
    const revokeDialog = await screen.findByTestId('sub-revoke-dialog');
    expect(revokeDialog.textContent).toContain('手机主力');
    fireEvent.click(screen.getByTestId('sub-revoke-dialog-cancel'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-revoke-dialog')).toBeNull();
    });

    fireEvent.contextMenu(screen.getByTestId('sub-profile-item-sp-mobile-main'));
    fireEvent.click(await screen.findByTestId('publish-profile-ctx-delete-sp-mobile-main'));
    const deleteDialog = await screen.findByTestId('sub-delete-profile-dialog');
    expect(deleteDialog.textContent).toContain('手机主力');
    expect(screen.getByTestId('sub-delete-profile-live-warning')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sub-delete-profile-dialog-confirm'));
    await waitFor(() => {
      expect(deleteSpy).toHaveBeenCalledWith('sp-mobile-main');
      expect(screen.queryByTestId('sub-profile-item-sp-mobile-main')).toBeNull();
    });

    while (view.container.querySelectorAll('[data-testid^="sub-profile-item-"]').length > 0) {
      const remainingCard = view.container.querySelector(
        '[data-testid^="sub-profile-item-"]',
      ) as HTMLElement;
      const pid = remainingCard.getAttribute('data-testid')!.replace('sub-profile-item-', '');
      fireEvent.contextMenu(remainingCard);
      fireEvent.click(await screen.findByTestId(`publish-profile-ctx-delete-${pid}`));
      await screen.findByTestId('sub-delete-profile-dialog');
      fireEvent.click(screen.getByTestId('sub-delete-profile-dialog-confirm'));
      await waitFor(() => {
        expect(screen.queryByTestId(`sub-profile-item-${pid}`)).toBeNull();
      });
    }

    expect(await screen.findByTestId('sub-profiles-empty')).toBeInTheDocument();
    expect(screen.getByTestId('sub-publish-empty-state')).toBeInTheDocument();
    expect(screen.getByTestId('sub-publish-empty-new-btn')).toBeInTheDocument();
    assertNoCjkInMono(view.baseElement);
    view.unmount();

    resetStandaloneSubscriptionState();
    const enView = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="en-US" hosts={MOCK_HOSTS} initialTab="publish" />
      </div>,
    );
    fireEvent.contextMenu(await screen.findByTestId('sub-profile-item-sp-mobile-main'));
    const enMenu = await screen.findByTestId('publish-profile-ctx-menu-sp-mobile-main');
    expect(hasCjk(enMenu.textContent ?? '')).toBe(false);
    expect(enMenu.textContent).toContain('Copy Subscription Link');
    expect(enMenu.textContent).toContain('Duplicate Profile');
    expect(enMenu.textContent).toContain('Delete Profile');
    assertNoCjkInMono(enView.baseElement);
    enView.unmount();
  });

  it('App Integration, Quiet Sidebar AI Entry, en-US Zero-CJK & Copy Hygiene: opens real AgentDrawer with @发布方案 context and keeps all 4 tabs & locale keys clean', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);

    const appView = render(<App initialRoute="hosts" />);
    expect(await screen.findByTestId('nav-subscriptions')).toBeInTheDocument();

    // NavRail click opens Subscriptions workbench + updates topbar breadcrumb
    fireEvent.click(screen.getByTestId('nav-subscriptions'));
    expect(await screen.findByTestId('subscription-workbench')).toBeInTheDocument();
    expect(appView.container.querySelector('.rh-titlebar-crumb')?.textContent).toContain(
      '节点与订阅',
    );

    // Switch to Publish tab -> quiet AI button in left sidebar (NOT top header) opens REAL AgentDrawer with @发布方案 context
    fireEvent.click(screen.getByTestId('sub-tab-publish'));
    const aiAssistBtn = await screen.findByTestId('sub-publish-ai-assist-btn');
    fireEvent.click(aiAssistBtn);
    const drawer = await screen.findByTestId('agent-drawer', undefined, { timeout: 5000 });
    expect(drawer).toBeInTheDocument();
    const ctxCapsule = await within(drawer).findByTestId('agent-context-capsule-sp-mobile-main');
    expect(ctxCapsule.textContent).toContain('@发布方案: 手机主力');

    // CommandPalette (Ctrl+K) jump stays clean
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    const paletteSubItem = await screen.findByTestId('palette-item-nav-subscriptions');
    fireEvent.click(paletteSubItem);
    expect(await screen.findByTestId('subscription-workbench')).toBeInTheDocument();
    appView.unmount();

    // Verify all 4 tabs in en-US have ZERO CJK characters in UI chrome and ZERO CJK in .mono
    for (const tab of ['nodes', 'sources', 'routing', 'publish'] as const) {
      resetStandaloneSubscriptionState();
      const view = render(
        <div style={{ width: 1200, height: 760, display: 'flex' }}>
          <SubscriptionWorkbench locale="en-US" hosts={MOCK_HOSTS} initialTab={tab} />
        </div>,
      );
      await screen.findByTestId('subscription-workbench');
      await waitFor(() => {
        expect(screen.getByTestId(`sub-tab-${tab}`)).toHaveAttribute('aria-selected', 'true');
      });
      if (tab === 'nodes') {
        await screen.findByTestId('sub-node-row-node-jp-vless');
      } else if (tab === 'sources') {
        await screen.findByTestId('sub-source-card-sub-src-demo-01');
      } else if (tab === 'routing') {
        await screen.findByTestId('sub-routing-l2-l2-claude-strict');
      } else {
        await screen.findByTestId('sub-profile-item-sp-mobile-main');
      }
      assertNoCjkInMono(view.container);
      const tabBarText = screen.getByTestId('sub-workbench-tabs').textContent ?? '';
      expect(hasCjk(tabBarText)).toBe(false);
      if (tab === 'routing') {
        expect(hasCjk(screen.getByTestId('sub-routing-tester-card').textContent ?? '')).toBe(
          false,
        );
        expect(hasCjk(screen.getByTestId('sub-routing-groups-card').textContent ?? '')).toBe(
          false,
        );
        expect(hasCjk(screen.getByTestId('sub-routing-l0').textContent ?? '')).toBe(false);
        expect(hasCjk(screen.getByTestId('sub-routing-scenarios-card').textContent ?? '')).toBe(
          false,
        );
        expect(hasCjk(screen.getByTestId('sub-routing-l2').textContent ?? '')).toBe(false);
      }
      view.unmount();
    }

    // Verify Wave 9 banned jargon does NOT appear in any subscription locale value (zh-CN / en-US)
    const bannedPatterns = [
      /\bVPS\b/i,
      /\bHostFacts\b/i,
      /\bHITL\b/i,
      /物理网卡/,
      /积木/,
      /金丝雀/,
      /硬熔断/,
    ];
    const subKeys = Object.keys(zhCN).filter(
      (k) =>
        k.startsWith('sub.') ||
        k === 'core.shell.nav.subscriptions' ||
        k.startsWith('core.shell.palette.subscriptions') ||
        k === 'core.shell.palette.group.subscription',
    );
    expect(subKeys.length).toBeGreaterThanOrEqual(235);
    for (const k of subKeys) {
      expect(enUS[k], `Missing en-US key ${k}`).toBeTruthy();
      expect(hasCjk(enUS[k]), `CJK leaked in en-US key ${k}: ${enUS[k]}`).toBe(false);
      for (const pat of bannedPatterns) {
        expect(zhCN[k], `Banned jargon ${pat} in zhCN[${k}]`).not.toMatch(pat);
        expect(enUS[k], `Banned jargon ${pat} in enUS[${k}]`).not.toMatch(pat);
      }
    }
  });
});
