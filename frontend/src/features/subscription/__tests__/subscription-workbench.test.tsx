import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { HostsApi, type HostRecord } from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { enUS } from '@/lib/locales/en-US';
import { zhCN } from '@/lib/locales/zh-CN';
import { resetStandaloneSubscriptionState } from '@/lib/subscription-standalone';
import { STANDALONE_CUSTOM_NODES_6 } from '@/lib/workflow-standalone';
import { SubscriptionWorkbench } from '../SubscriptionWorkbench';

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

describe('Wave 20 Nodes & Subscriptions Workbench (4 Tabs, Hard Security Guards, Offline SVG QR, Nav & i18n)', () => {
  const prevGetAnimations = Element.prototype.getAnimations;

  beforeEach(() => {
    if (typeof Element.prototype.getAnimations !== 'function') {
      Element.prototype.getAnimations = () => [];
    }
    resetStandaloneSubscriptionState();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    Element.prototype.getAnimations = prevGetAnimations;
  });

  it('NodesPoolTab: enforces Strict promotion ConfirmDialog guard, toggles primary protocol star, jumps to self-hosted host, and imports manual URI nodes', async () => {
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

    // Clickable self-hosted host jump badge navigates to the owning host
    fireEvent.click(screen.getByTestId('sub-node-host-jump-node-jp-vless'));
    expect(onJumpToHost).toHaveBeenCalledWith('jp-tokyo-01');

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

    // Manual URI paste import adds node cleanly
    fireEvent.click(screen.getByTestId('sub-open-import-uri-btn'));
    expect(await screen.findByTestId('sub-import-uri-dialog')).toBeInTheDocument();
    fireEvent.change(screen.getByTestId('sub-import-uri-textarea'), {
      target: {
        value:
          'vless://11111111-2222-3333-4444-555555555555@198.51.100.77:443?security=reality#Manual-SG-Node',
      },
    });
    fireEvent.click(screen.getByTestId('sub-import-uri-submit'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-import-uri-dialog')).toBeNull();
      expect(screen.getByTestId('sub-nodes-success')).toBeInTheDocument();
    });
    expect(container.textContent).toContain('Manual-SG-Node');
    assertNoCjkInMono(baseElement);
  });

  it('SourcesTab: masks URL via SecretInput, enforces safe default tier lock omitting Strict, saves new source, and renders Sync diff summary', async () => {
    const { baseElement } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="sources" />
      </div>,
    );

    expect(await screen.findByTestId('sub-sources-tab')).toBeInTheDocument();
    const demoCard = await screen.findByTestId('sub-source-card-sub-src-demo-01');
    expect(demoCard).toBeInTheDocument();

    // 1-click Sync surfaces diff summary cleanly
    fireEvent.click(screen.getByTestId('sub-source-sync-sub-src-demo-01'));
    expect(await screen.findByTestId('sub-source-sync-diff-sub-src-demo-01')).toBeInTheDocument();

    // Add Source modal uses SecretInput (password-masked) AND omits Strict from defaultTier choices
    fireEvent.click(screen.getByTestId('sub-add-source-btn'));
    expect(await screen.findByTestId('sub-source-modal')).toBeInTheDocument();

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

  it('RoutingTab: renders L0 baseline (MTU 1400), L1 custom rules builder, L2 business rule cards, and default-collapsed .jsonc escape hatch', async () => {
    const { container } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="routing" />
      </div>,
    );

    expect(await screen.findByTestId('sub-routing-l1')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-block-aaaa')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-block-svcb')).toBeInTheDocument();
    expect(screen.getByTestId('sub-routing-dns-split')).toBeInTheDocument();

    // L1 custom rules: add new rule row cleanly and preserve trailing comma while typing multiple domains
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
    fireEvent.change(addedRuleInput, { target: { value: 'claude.ai, anthropic.com' } });
    expect(addedRuleInput.value).toBe('claude.ai, anthropic.com');

    // L2 business rule-set cards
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

  it('PublishTab: runs Pre-Flight Compile preview (redacted), renders pure-JS offline SVG QR (0 CDN), and enforces ConfirmDialogs on Init Host, Rotate Token, and Revoke', async () => {
    const { container, baseElement } = render(
      <div style={{ width: 1200, height: 760, display: 'flex' }}>
        <SubscriptionWorkbench locale="zh-CN" hosts={MOCK_HOSTS} initialTab="publish" />
      </div>,
    );

    expect(await screen.findByTestId('sub-publish-tab')).toBeInTheDocument();
    expect(await screen.findByTestId('sub-profile-item-sp-mobile-main')).toBeInTheDocument();
    expect(screen.getByTestId('sub-profile-primary-only')).toBeInTheDocument();
    expect(screen.getByTestId('sub-profile-strict-guard')).toBeInTheDocument();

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

    // Init Publish Host opens confirmation dialog
    fireEvent.click(screen.getByTestId('sub-init-host-btn'));
    expect(await screen.findByTestId('sub-init-host-dialog')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('sub-init-host-dialog-cancel'));
    await waitFor(() => {
      expect(screen.queryByTestId('sub-init-host-dialog')).toBeNull();
    });

    // Delivery card: masked URL + pure-JS offline SVG QR (data:image/svg+xml, zero external CDN)
    expect(screen.getByTestId('sub-delivery-card')).toBeInTheDocument();
    expect(screen.getByTestId('sub-masked-url').textContent).toContain('***');
    fireEvent.click(screen.getByTestId('sub-show-qr-btn'));
    const qrImg = (await screen.findByTestId('sub-offline-qr-img')) as HTMLImageElement;
    expect(qrImg.src).toMatch(/^data:image\/svg\+xml;charset=utf-8,/);
    expect(qrImg.src).not.toMatch(/^https?:\/\//);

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

  it('App Integration, en-US Zero-CJK & Wave 9 Copy Hygiene: navigates via NavRail & CommandPalette, jumps back to Host, and keeps all 4 tabs & 198 locale keys clean', async () => {
    vi.spyOn(HostsApi, 'list').mockResolvedValue(MOCK_HOSTS);

    const appView = render(<App initialRoute="hosts" />);
    expect(await screen.findByTestId('nav-subscriptions')).toBeInTheDocument();

    // NavRail click opens Subscriptions workbench + updates topbar breadcrumb
    fireEvent.click(screen.getByTestId('nav-subscriptions'));
    expect(await screen.findByTestId('subscription-workbench')).toBeInTheDocument();
    expect(appView.container.querySelector('.rh-titlebar-crumb')?.textContent).toContain('节点与订阅');

    // Clicking a self-hosted node's host badge jumps cleanly back to Hosts workbench
    fireEvent.click(await screen.findByTestId('sub-node-host-jump-node-jp-vless'));
    expect(await screen.findByTestId('host-workbench')).toBeInTheDocument();

    // CommandPalette (Ctrl+K) jump returns cleanly to Subscriptions workbench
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
      // Allow async initial load to settle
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
      // Built-in labels/headers/tabs/routing cards in en-US must not leak CJK (excluding user-named demo fixture names like '亚太高速多线订阅' / '手机主力')
      const tabBarText = screen.getByTestId('sub-workbench-tabs').textContent ?? '';
      expect(hasCjk(tabBarText)).toBe(false);
      if (tab === 'routing') {
        expect(hasCjk(screen.getByTestId('sub-routing-l2').textContent ?? '')).toBe(false);
      }
      view.unmount();
    }

    // Verify 6th official transparent preset node exists in STANDALONE_CUSTOM_NODES_6
    expect(STANDALONE_CUSTOM_NODES_6).toHaveLength(6);
    expect(STANDALONE_CUSTOM_NODES_6.some((n) => n.id === 'official.sub.sync_and_publish')).toBe(
      true,
    );

    // Verify Wave 9 banned jargon does NOT appear in any Wave 20 locale value (zh-CN / en-US)
    const bannedPatterns = [/\bVPS\b/i, /\bHostFacts\b/i, /\bHITL\b/i, /物理网卡/, /积木/, /金丝雀/, /硬熔断/];
    const wave20Keys = Object.keys(zhCN).filter(
      (k) =>
        k.startsWith('sub.') ||
        k === 'core.shell.nav.subscriptions' ||
        k.startsWith('core.shell.palette.subscriptions') ||
        k === 'core.shell.palette.group.subscription',
    );
    expect(wave20Keys.length).toBeGreaterThanOrEqual(190);
    for (const k of wave20Keys) {
      expect(enUS[k], `Missing en-US key ${k}`).toBeTruthy();
      expect(hasCjk(enUS[k]), `CJK leaked in en-US key ${k}: ${enUS[k]}`).toBe(false);
      for (const pat of bannedPatterns) {
        expect(zhCN[k], `Banned jargon ${pat} in zhCN[${k}]`).not.toMatch(pat);
        expect(enUS[k], `Banned jargon ${pat} in enUS[${k}]`).not.toMatch(pat);
      }
    }
  });
});
