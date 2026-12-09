import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '@/App';
import { TooltipProvider } from '@/components/ui';
import { AgentHistoryView } from '@/features/agent/AgentHistoryView';
import { AgentMessageList } from '@/features/agent/AgentMessageList';
import {
  InlineSetupWizardCard,
  SetupConfigActionsContext,
} from '@/features/agent/InlineSetupWizardCard';
import { SetupInboxBar } from '@/features/agent/SetupInboxBar';
import { ConnectorsTab } from '@/features/settings/ConnectorsTab';
import type { AgentSession, UIMessage, UIMessagePart } from '@/lib/agent-types';
import {
  AgentApi,
  CLOUDFLARE_PREFILLED_TOKEN_URL,
  ConnectorsApi,
  openExternalURL,
  ProbeApi,
  resetStandaloneSetupInbox,
  SettingsApi,
  type SetupInboxStatus,
} from '@/lib/bridge';
import { defaultSettings, type ConnectorConfig } from '@/lib/settings-schema';

function assertStrictAsciiMono(container: HTMLElement): void {
  const monoNodes = container.querySelectorAll('.mono');
  for (const el of monoNodes) {
    const txt = el.textContent ?? '';
    expect(
      /[\u4e00-\u9fff\u3000-\u303f\uff00-\uffef]/.test(txt),
      `CJK leaked into .mono element: ${JSON.stringify(txt)}`,
    ).toBe(false);
  }
}

function makeReadyInbox(overrides: Partial<SetupInboxStatus> = {}): SetupInboxStatus {
  return {
    llmReady: true,
    llmProvider: 'deepseek',
    pendingCount: 3,
    expiredCount: 0,
    items: [
      {
        id: 'narwhal-cloud',
        kind: 'connector',
        builtin: true,
        name: '独角鲸云',
        nameEn: 'Narwhal Cloud',
        category: 'vps',
        baseUrl: 'https://api.fuckip.me/api/v1',
        status: 'ready',
        accountLabel: 'user_arrake@narwhal',
        scopes: ['vps:list', 'nat:ports'],
        missingScopes: [],
        keyVersion: 1,
        desc: '同步主机与 NAT 映射端口',
        descEn: 'Sync hosts and NAT port mappings',
        consoleUrl: 'https://fuckip.me',
        consoleLabel: '打开独角鲸云控制台',
        consoleLabelEn: 'Open Narwhal Cloud Console',
        formatHint: '以 rnm_ 开头的 API Key',
        formatHintEn: 'API Key starting with rnm_',
        guideSteps: ['步骤 A：打开控制台', '步骤 B：复制 rnm_ 密钥'],
        guideStepsEn: ['Step A: Open console', 'Step B: Copy rnm_ key'],
        quickActions: [
          {
            id: 'narwhal-sync',
            label: '同步主机与 NAT 端口',
            labelEn: 'Sync Hosts & NAT Ports',
            prompt: 'sync narwhal vms',
          },
        ],
      },
      {
        id: 'cloudflare',
        kind: 'connector',
        builtin: true,
        name: 'Cloudflare',
        nameEn: 'Cloudflare',
        category: 'dns_edge',
        baseUrl: 'https://api.cloudflare.com/client/v4',
        status: 'unconfigured',
        accountLabel: '',
        scopes: [],
        missingScopes: [],
        keyVersion: 0,
        desc: '管理域名 DNS 解析与部署探针面板',
        descEn: 'Manage DNS records and deploy Probe Panel',
        consoleUrl: 'https://dash.cloudflare.com/profile/api-tokens',
        consoleLabel: '打开 Cloudflare API Tokens 页面',
        consoleLabelEn: 'Open Cloudflare API Tokens',
        formatHint: '约 40 位自定义 API Token',
        formatHintEn: 'Custom API Token (~40 chars)',
        guideSteps: ['登录 Cloudflare -> API Tokens', '勾选 Zone/DNS 与 Workers 权限'],
        guideStepsEn: ['Sign in to Cloudflare -> API Tokens', 'Grant Zone/DNS & Workers scopes'],
        quickActions: [
          {
            id: 'cf-zones',
            label: '查看名下域名',
            labelEn: 'List Domains',
            prompt: 'list cf zones',
          },
          {
            id: 'cf-deploy-panel',
            label: '部署探针面板到 CF',
            labelEn: 'Deploy Probe Panel to CF',
            prompt: 'open:probe_panel',
          },
        ],
      },
      {
        id: 'webshare',
        kind: 'connector',
        builtin: true,
        name: 'Webshare',
        nameEn: 'Webshare',
        category: 'proxy',
        baseUrl: 'https://proxy.webshare.io/api/v2',
        status: 'unconfigured',
        accountLabel: '',
        scopes: [],
        missingScopes: [],
        keyVersion: 0,
        desc: '拉取静态住宅代理',
        descEn: 'Fetch static residential proxies',
        consoleUrl: 'https://proxy.webshare.io/userapi/keys',
        consoleLabel: '打开 Webshare API Keys 页面',
        consoleLabelEn: 'Open Webshare API Keys',
        formatHint: '纯字母数字 API Token',
        formatHintEn: 'Alphanumeric API Token',
        guideSteps: ['打开 Webshare -> API -> Keys'],
        guideStepsEn: ['Open Webshare -> API -> Keys'],
        quickActions: [],
      },
    ],
    probePanel: {
      configured: false,
      activeBackend: '',
      targetLabel: '',
      eligibleHosts: [
        {
          hostId: 'vps_pub_01',
          hostName: '154.49.152.2',
          networkMode: 'public_ip',
          memTotalMb: 2048,
          diskAvailGb: 28,
          eligible: true,
          reason: '独立公网 IP · 2048MB 内存 · 28GB 可用盘',
          reasonEn: 'Public IP · 2048MB RAM · 28GB free disk',
        },
      ],
      excludedHosts: [
        {
          hostId: 'nat_low_01',
          hostName: '绿云软银',
          networkMode: 'nat',
          memTotalMb: 256,
          diskAvailGb: 1.0,
          eligible: false,
          reason: 'NAT 主机 + 内存 256MB (<512MB) + 可用盘 1.0GB (<1.5GB)',
          reasonEn: 'NAT host + RAM 256MB (<512MB) + Disk 1.0GB (<1.5GB)',
        },
      ],
    },
    ...overrides,
  };
}

function makeSetupWizardPart(
  targetKind: 'connector' | 'probe_panel',
  targetId: string,
  mode: 'setup' | 'rotate' | 'migrate',
  inbox: SetupInboxStatus,
  extra: Record<string, unknown> = {},
): UIMessagePart {
  return {
    type: 'tool-result',
    toolCallId: `tc-setup-${targetId}-${mode}`,
    toolName: 'setup_wizard_card',
    status: 'ok',
    readOnly: true,
    result: {
      targetKind,
      targetId,
      mode,
      status: 'active',
      ...(targetKind === 'connector'
        ? { item: inbox.items.find((it) => it.id === targetId) }
        : {}),
      probePanel: inbox.probePanel,
      ...extra,
    },
  };
}

describe('P2.5 SetupInboxBar, InlineSetupWizardCard, Real AgentDrawer Reuse & Built-in ConnectorsTab', () => {
  afterEach(() => {
    cleanup();
    resetStandaloneSetupInbox();
    vi.restoreAllMocks();
  });

  it('enforces STRICT prerequisite separation when !llmReady: shows ONLY gate card and jumps to Settings -> AI Assistant', async () => {
    const onOpenSettingsAi = vi.fn();
    const blockedStatus = makeReadyInbox({
      llmReady: false,
      llmProvider: '',
      pendingCount: 0,
      expiredCount: 0,
    });

    const { container } = render(
      <SetupInboxBar
        status={blockedStatus}
        locale="zh-CN"
        onRefreshHealth={vi.fn()}
        onOpenSettingsAi={onOpenSettingsAi}
        onOpenConfigDrawer={vi.fn()}
        onClearConnectorKey={vi.fn()}
      />,
    );

    const trigger = screen.getByTestId('setup-inbox-trigger');
    expect(trigger).toHaveAttribute('data-setup-state', 'llm-missing');
    fireEvent.click(trigger);

    const popover = await screen.findByTestId('setup-inbox-popover');
    expect(within(popover).getByTestId('setup-inbox-prereq-gate')).toBeInTheDocument();
    expect(within(popover).queryByTestId('setup-inbox-todo-section')).not.toBeInTheDocument();
    expect(within(popover).queryByTestId('setup-inbox-ready-section')).not.toBeInTheDocument();
    expect(within(popover).queryByTestId('setup-inbox-refresh-btn')).not.toBeInTheDocument();
    expect(popover.textContent).not.toContain('Cloudflare');

    fireEvent.click(within(popover).getByTestId('setup-inbox-open-settings-ai'));
    expect(onOpenSettingsAi).toHaveBeenCalledTimes(1);
    assertStrictAsciiMono(container);
  });

  it('renders SetupInboxBar manual refresh, quickActions, clear key confirm, Probe Panel migrate, and classifies expired non-builtin connector in Todo (#77-1)', async () => {
    const onRefreshHealth = vi.fn();
    const onOpenConfigDrawer = vi.fn();
    const onClearConnectorKey = vi.fn();

    const base = makeReadyInbox({
      pendingCount: 3,
      expiredCount: 1,
      probePanel: {
        ...makeReadyInbox().probePanel,
        configured: true,
        activeBackend: 'host',
        targetLabel: '154.49.152.2',
      },
    });
    const status: SetupInboxStatus = {
      ...base,
      items: [
        ...base.items,
        {
          id: 'cloudflare-2',
          kind: 'connector',
          builtin: false,
          name: 'Cloudflare #2',
          nameEn: 'Cloudflare #2',
          category: 'dns_edge',
          baseUrl: 'https://api.cloudflare.com/client/v4',
          status: 'expired',
          accountLabel: 'work@other-domain.net',
          scopes: [],
          missingScopes: [],
          keyVersion: 1,
          desc: '独立多账号 Cloudflare',
          descEn: 'Secondary Cloudflare account',
          lastError: 'HTTP 401 token expired',
          quickActions: [],
        },
      ],
    };

    const { container } = render(
      <SetupInboxBar
        status={status}
        locale="zh-CN"
        onRefreshHealth={onRefreshHealth}
        onOpenSettingsAi={vi.fn()}
        onOpenConfigDrawer={onOpenConfigDrawer}
        onClearConnectorKey={onClearConnectorKey}
      />,
    );

    const trigger = screen.getByTestId('setup-inbox-trigger');
    expect(trigger).toHaveAttribute('data-setup-state', 'expired');
    fireEvent.click(trigger);

    const popover = await screen.findByTestId('setup-inbox-popover');
    fireEvent.click(within(popover).getByTestId('setup-inbox-refresh-btn'));
    expect(onRefreshHealth).toHaveBeenCalledTimes(1);

    // #77-1: Expired non-builtin connector MUST be in Todo section, NEVER Ready
    const todoSec = within(popover).getByTestId('setup-inbox-todo-section');
    expect(todoSec.textContent).not.toContain('自带分步获取密钥引导');
    const readySec = within(popover).getByTestId('setup-inbox-ready-section');
    const expiredCard = within(todoSec).getByTestId('setup-inbox-todo-cloudflare-2');
    expect(expiredCard.textContent).toContain('独立多账号');
    expect(expiredCard.textContent).toContain('需更新密钥');
    expect(within(readySec).queryByTestId('setup-inbox-ready-cloudflare-2')).not.toBeInTheDocument();

    // QuickAction chip on ready connector
    fireEvent.click(within(readySec).getByTestId('setup-inbox-action-narwhal-cloud-narwhal-sync'));
    expect(onOpenConfigDrawer).toHaveBeenLastCalledWith({
      targetKind: 'connector',
      targetId: 'narwhal-cloud',
      mode: 'use',
      actionLabel: '同步主机与 NAT 端口',
      actionPrompt: 'sync narwhal vms',
    });

    // Clear key inline confirmation
    fireEvent.click(screen.getByTestId('setup-inbox-trigger'));
    const popover2 = await screen.findByTestId('setup-inbox-popover');
    fireEvent.click(within(popover2).getByTestId('setup-inbox-clear-narwhal-cloud'));
    expect(onClearConnectorKey).not.toHaveBeenCalled();
    fireEvent.click(within(popover2).getByTestId('setup-inbox-clear-confirm-narwhal-cloud'));
    await waitFor(() => {
      expect(onClearConnectorKey).toHaveBeenCalledWith('narwhal-cloud');
    });

    // Probe panel migrate CTA
    fireEvent.click(within(popover2).getByTestId('setup-inbox-migrate-panel'));
    expect(onOpenConfigDrawer).toHaveBeenLastCalledWith({
      targetKind: 'probe_panel',
      targetId: 'probe_panel',
      mode: 'migrate',
    });
    assertStrictAsciiMono(container);
  });

  it('InlineSetupWizardCard handles full E1-E8 flows, passes sessionId, and renders compact completed summary with expand/collapse', async () => {
    const inbox = makeReadyInbox();
    const onInboxUpdated = vi.fn();

    const { container, rerender } = render(
      <InlineSetupWizardCard
        resultPart={makeSetupWizardPart('connector', 'cloudflare', 'setup', inbox)}
        sessionId="sess-setup-cf"
        locale="zh-CN"
        inbox={inbox}
        onInboxUpdated={onInboxUpdated}
        onOpenSetupSession={vi.fn()}
      />,
    );

    expect(screen.getByTestId('setup-card-step1-guide')).toBeInTheDocument();
    expect(screen.getByTestId('setup-card-console-link')).toHaveAttribute(
      'href',
      'https://dash.cloudflare.com/profile/api-tokens',
    );
    const keyInput = screen.getByTestId('setup-card-key-input') as HTMLInputElement;
    expect(keyInput.type).toBe('password');

    // E1: Format error (37-char Global API Key)
    fireEvent.change(keyInput, {
      target: { value: 'a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a' },
    });
    fireEvent.click(screen.getByTestId('setup-card-verify-btn'));
    expect(await screen.findByTestId('setup-card-outcome-format_error')).toBeInTheDocument();

    // E2: Auth failed (401)
    fireEvent.change(keyInput, { target: { value: 'cloudflare_invalid_401_key_12345' } });
    fireEvent.click(screen.getByTestId('setup-card-verify-btn'));
    expect(await screen.findByTestId('setup-card-outcome-auth_failed')).toBeInTheDocument();

    // E4: Network timeout -> Retry via local proxy succeeds
    fireEvent.change(keyInput, { target: { value: 'cloudflare_timeout_net_99887766' } });
    fireEvent.click(screen.getByTestId('setup-card-verify-btn'));
    const timeoutCard = await screen.findByTestId('setup-card-outcome-network_timeout');
    fireEvent.click(within(timeoutCard).getByTestId('setup-card-retry-proxy-btn'));
    expect(await screen.findByTestId('setup-card-outcome-saved')).toBeInTheDocument();
    expect(onInboxUpdated).toHaveBeenCalled();

    // E3: Partial scopes -> Save with current scopes
    fireEvent.change(keyInput, { target: { value: 'cloudflare_partial_no_workers_7711' } });
    fireEvent.click(screen.getByTestId('setup-card-verify-btn'));
    const partialCard = await screen.findByTestId('setup-card-outcome-partial_scopes');
    fireEvent.click(within(partialCard).getByTestId('setup-card-save-partial-btn'));
    expect(await screen.findByTestId('setup-card-outcome-saved_partial')).toBeInTheDocument();

    // E5: Account conflict -> Save as new connector
    fireEvent.change(keyInput, { target: { value: 'cloudflare_other_acct_99420011' } });
    fireEvent.click(screen.getByTestId('setup-card-verify-btn'));
    const conflictCard = await screen.findByTestId('setup-card-outcome-account_conflict');
    fireEvent.click(within(conflictCard).getByTestId('setup-card-save-as-new-btn'));
    expect(await screen.findByTestId('setup-card-outcome-saved_as_new')).toBeInTheDocument();

    // Compact historical completed card + expand/collapse
    rerender(
      <InlineSetupWizardCard
        resultPart={makeSetupWizardPart('connector', 'cloudflare', 'setup', inbox, {
          status: 'completed',
          outcome: 'saved',
          summary: 'Cloudflare 密钥已验通并封存至本地凭据保险箱。',
        })}
        sessionId="sess-setup-cf"
        locale="zh-CN"
        inbox={inbox}
        onInboxUpdated={onInboxUpdated}
        onOpenSetupSession={vi.fn()}
      />,
    );
    const completedCard = screen.getByTestId('inline-setup-wizard-completed');
    expect(completedCard.textContent).toContain('已完成');
    expect(completedCard.textContent).toContain('Cloudflare');
    fireEvent.click(screen.getByTestId('inline-setup-wizard-expand-btn'));
    expect(screen.getByTestId('inline-setup-wizard-card')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('inline-setup-wizard-collapse-btn'));
    expect(screen.getByTestId('inline-setup-wizard-completed')).toBeInTheDocument();
    assertStrictAsciiMono(container);
  });

  it('regression (#77-2): InlineSetupWizardCard preserves sticky useLocalProxy & acceptPartialScopes across chained E4 -> E3 -> E5 steps and passes sessionId', async () => {
    const inbox = makeReadyInbox();
    const verifySpy = vi.spyOn(SettingsApi, 'verifyAndSaveConnectorKey');

    verifySpy
      .mockResolvedValueOnce({
        ok: false,
        outcome: 'network_timeout',
        message: '直连超时',
        canRetryViaLocalProxy: true,
        localProxyListen: '127.0.0.1:7897',
      })
      .mockResolvedValueOnce({
        ok: false,
        outcome: 'partial_scopes',
        message: '缺少 Workers 权限',
        scopeChecks: [
          { scope: 'zone:dns', label: 'Zone / DNS', ok: true, required: false },
          { scope: 'account:workers', label: 'Account / Workers', ok: false, required: false },
        ],
      })
      .mockResolvedValueOnce({
        ok: false,
        outcome: 'account_conflict',
        message: '跨账号冲突',
        prevAccountLabel: 'prod@example-ops.com',
        accountLabel: 'work@other-domain.net',
      })
      .mockResolvedValueOnce({
        ok: true,
        outcome: 'saved_partial',
        message: '已保存',
        connectorId: 'cloudflare',
        accountLabel: 'work@other-domain.net',
        keyVersion: 2,
        inbox,
      })
      .mockResolvedValueOnce({
        ok: false,
        outcome: 'network_timeout',
        message: '直连超时',
        canRetryViaLocalProxy: true,
        localProxyListen: '127.0.0.1:7897',
      })
      .mockResolvedValueOnce({
        ok: true,
        outcome: 'saved',
        message: '已保存',
        connectorId: 'cloudflare',
        accountLabel: 'prod@example-ops.com',
        keyVersion: 3,
        inbox,
      });

    render(
      <InlineSetupWizardCard
        resultPart={makeSetupWizardPart('connector', 'cloudflare', 'rotate', inbox)}
        sessionId="sess-cf-sticky"
        locale="zh-CN"
        inbox={inbox}
        onInboxUpdated={vi.fn()}
        onOpenSetupSession={vi.fn()}
      />,
    );

    const keyInput = screen.getByTestId('setup-card-key-input');
    fireEvent.change(keyInput, { target: { value: 'cf_chained_secret_token_123456' } });
    fireEvent.click(screen.getByTestId('setup-card-verify-btn'));

    const timeoutCard = await screen.findByTestId('setup-card-outcome-network_timeout');
    fireEvent.click(within(timeoutCard).getByTestId('setup-card-retry-proxy-btn'));

    const partialCard = await screen.findByTestId('setup-card-outcome-partial_scopes');
    fireEvent.click(within(partialCard).getByTestId('setup-card-save-partial-btn'));

    const conflictCard = await screen.findByTestId('setup-card-outcome-account_conflict');
    fireEvent.click(within(conflictCard).getByTestId('setup-card-confirm-overwrite-btn'));

    expect(await screen.findByTestId('setup-card-outcome-saved_partial')).toBeInTheDocument();

    expect(verifySpy).toHaveBeenNthCalledWith(1, {
      id: 'cloudflare',
      secret: 'cf_chained_secret_token_123456',
      sessionId: 'sess-cf-sticky',
    });
    expect(verifySpy).toHaveBeenNthCalledWith(2, {
      id: 'cloudflare',
      secret: 'cf_chained_secret_token_123456',
      sessionId: 'sess-cf-sticky',
      useLocalProxy: true,
    });
    expect(verifySpy).toHaveBeenNthCalledWith(3, {
      id: 'cloudflare',
      secret: 'cf_chained_secret_token_123456',
      sessionId: 'sess-cf-sticky',
      useLocalProxy: true,
      acceptPartialScopes: true,
    });
    expect(verifySpy).toHaveBeenNthCalledWith(4, {
      id: 'cloudflare',
      secret: 'cf_chained_secret_token_123456',
      sessionId: 'sess-cf-sticky',
      useLocalProxy: true,
      acceptPartialScopes: true,
      confirmAccountSwitch: true,
    });

    // Fresh attempt clears sticky flags; direct retry omits useLocalProxy
    fireEvent.change(keyInput, { target: { value: 'cf_fresh_secret_token_654321' } });
    fireEvent.click(screen.getByTestId('setup-card-verify-btn'));
    await waitFor(() => expect(verifySpy).toHaveBeenCalledTimes(5));
    expect(verifySpy).toHaveBeenNthCalledWith(5, {
      id: 'cloudflare',
      secret: 'cf_fresh_secret_token_654321',
      sessionId: 'sess-cf-sticky',
    });

    const timeouts = screen.getAllByTestId('setup-card-outcome-network_timeout');
    fireEvent.click(within(timeouts[timeouts.length - 1]).getByTestId('setup-card-retry-direct-btn'));
    expect(await screen.findByTestId('setup-card-outcome-saved')).toBeInTheDocument();
    expect(verifySpy).toHaveBeenNthCalledWith(6, {
      id: 'cloudflare',
      secret: 'cf_fresh_secret_token_654321',
      sessionId: 'sess-cf-sticky',
    });
  });

  it('InlineSetupWizardCard Probe Panel wizard displays eligible/excluded hosts, jumps to CF setup when missing, and deploys to eligible host', async () => {
    const inbox = makeReadyInbox();
    const onOpenSetupSession = vi.fn();
    const deployHostSpy = vi.spyOn(ProbeApi, 'deployHostHub').mockResolvedValue({
      ok: true,
      endpoint: 'https://154.49.152.2:18443',
      healthOk: true,
      caddyConfigured: true,
      message: 'Deployed cleanly and verified /health',
    });

    const { container } = render(
      <InlineSetupWizardCard
        resultPart={makeSetupWizardPart('probe_panel', 'probe_panel', 'setup', inbox)}
        sessionId="sess-setup-panel"
        locale="zh-CN"
        inbox={inbox}
        onInboxUpdated={vi.fn()}
        onOpenSetupSession={onOpenSetupSession}
      />,
    );

    const excludedBox = screen.getByTestId('setup-card-excluded-hosts');
    expect(excludedBox.textContent).toContain('绿云软银');
    expect(excludedBox.textContent).toContain('NAT');
    expect(excludedBox.textContent).toContain('256MB');

    fireEvent.click(screen.getByTestId('setup-card-target-cloudflare'));
    expect(onOpenSetupSession).toHaveBeenCalledWith({
      targetKind: 'connector',
      targetId: 'cloudflare',
      mode: 'setup',
    });

    fireEvent.click(screen.getByTestId('setup-card-target-host-vps_pub_01'));
    await waitFor(() => {
      expect(deployHostSpy).toHaveBeenCalledWith({
        hostId: 'vps_pub_01',
        confirmCaddyInit: true,
      });
    });
    expect(await screen.findByTestId('setup-card-panel-success')).toBeInTheDocument();
    assertStrictAsciiMono(container);
  });

  it('AgentMessageList renders system_init_check and setup_wizard_card, and AgentHistoryView exposes setup category filter', async () => {
    const onOpenConfigDrawer = vi.fn();
    const onOpenSettingsAi = vi.fn();
    const inbox = makeReadyInbox();

    const msgs: UIMessage[] = [
      {
        id: 'm-init',
        sessionId: 'sess-1',
        seq: 1,
        role: 'assistant',
        plainText: 'Init check done.',
        createdAt: '2026-12-06T00:00:00Z',
        parts: [
          {
            type: 'tool-result',
            toolCallId: 'tc-init-1',
            toolName: 'system_init_check',
            status: 'ok',
            readOnly: true,
            result: inbox,
          },
        ],
      },
      {
        id: 'm-wizard',
        sessionId: 'sess-1',
        seq: 2,
        role: 'assistant',
        plainText: 'Setup card',
        createdAt: '2026-12-06T00:01:00Z',
        parts: [makeSetupWizardPart('connector', 'cloudflare', 'setup', inbox)],
      },
    ];

    const { container: listContainer } = render(
      <TooltipProvider>
        <AgentMessageList
          sessionId="sess-1"
          messages={msgs}
          streaming={false}
          locale="zh-CN"
          onCopy={vi.fn()}
          onFork={vi.fn()}
          onApproveHitl={vi.fn().mockResolvedValue(undefined)}
          onRejectHitl={vi.fn().mockResolvedValue(undefined)}
          onRetryHost={vi.fn().mockResolvedValue(undefined)}
          onOpenConfigDrawer={onOpenConfigDrawer}
          onOpenSettingsAi={onOpenSettingsAi}
        />
      </TooltipProvider>,
    );

    const initCard = screen.getByTestId('agent-system-init-card');
    expect(initCard).toHaveAttribute('data-llm-ready', 'true');
    expect(initCard.textContent).not.toContain('只读体检 · 0 Token');
    expect(await screen.findByTestId('inline-setup-wizard-card')).toHaveAttribute(
      'data-target-id',
      'cloudflare',
    );
    fireEvent.click(screen.getByTestId('agent-init-cta-cloudflare'));
    expect(onOpenConfigDrawer).toHaveBeenCalledWith({
      targetKind: 'connector',
      targetId: 'cloudflare',
      mode: 'setup',
    });
    assertStrictAsciiMono(listContainer);

    // AgentHistoryView exposes 'setup' category tab & badge
    const onCategoryChange = vi.fn();
    const setupSession: AgentSession = {
      id: 'sess-setup-cf',
      title: '[配置] Cloudflare',
      category: 'setup',
      setupKey: 'setup:connector:cloudflare',
      pinned: false,
      archived: false,
      unread: false,
      hostIds: [],
      messageCount: 1,
      createdAt: '2026-12-06T00:00:00Z',
      updatedAt: '2026-12-06T00:00:00Z',
    };
    const { container: histContainer } = render(
      <AgentHistoryView
        sessions={[setupSession]}
        activeSessionId="sess-setup-cf"
        unreadCronCount={0}
        categoryFilter="all"
        searchQuery=""
        locale="zh-CN"
        onSelectSession={vi.fn()}
        onCategoryChange={onCategoryChange}
        onSearchChange={vi.fn()}
        onCompactActive={vi.fn()}
        onPinToggle={vi.fn()}
        onRename={vi.fn()}
        onArchiveToggle={vi.fn()}
        onDelete={vi.fn()}
        onExport={vi.fn().mockResolvedValue(undefined)}
        onJumpBack={vi.fn()}
      />,
    );

    const setupCatBtn = screen.getByTestId('agent-history-cat-setup');
    expect(setupCatBtn.textContent).toContain('配置');
    fireEvent.click(setupCatBtn);
    expect(onCategoryChange).toHaveBeenCalledWith('setup');
    expect(screen.getByTestId('agent-history-card-sess-setup-cf').textContent).toContain('配置');
    assertStrictAsciiMono(histContainer);
  });

  it('App top header SetupInboxBar opens REAL AgentDrawer via OpenOrResumeSetupSession (Option A idempotent reuse) WITHOUT leaving Hosts', async () => {
    const openSpy = vi.spyOn(AgentApi, 'openOrResumeSetupSession');

    const { container } = render(<App initialRoute="hosts" />);

    const trigger = await screen.findByTestId('setup-inbox-trigger');
    expect(screen.getByTestId('rail-hosts')).toHaveAttribute('aria-current', 'page');

    // First click -> creates [配置] Cloudflare and opens REAL AgentDrawer
    fireEvent.click(trigger);
    const popover = await screen.findByTestId('setup-inbox-popover');
    fireEvent.click(within(popover).getByTestId('setup-inbox-cta-cloudflare'));

    await waitFor(() => {
      expect(openSpy).toHaveBeenCalledWith({
        targetKind: 'connector',
        targetId: 'cloudflare',
        mode: 'setup',
        locale: 'zh-CN',
      });
    });

    const realDrawer = await screen.findByTestId('agent-drawer', undefined, { timeout: 5000 });
    expect(realDrawer).toBeInTheDocument();
    expect(await within(realDrawer).findByTestId('inline-setup-wizard-card')).toHaveAttribute(
      'data-target-id',
      'cloudflare',
    );
    expect(screen.getByTestId('rail-hosts')).toHaveAttribute('aria-current', 'page');

    const firstRes = await openSpy.mock.results[0].value;
    expect(firstRes.created).toBe(true);

    // Second click -> Option A idempotent resume of exact same session (0 duplicate sessions)
    fireEvent.click(trigger);
    const popover2 = await screen.findByTestId('setup-inbox-popover');
    fireEvent.click(within(popover2).getByTestId('setup-inbox-cta-cloudflare'));

    await waitFor(() => expect(openSpy).toHaveBeenCalledTimes(2));
    const secondRes = await openSpy.mock.results[1].value;
    expect(secondRes.resumed).toBe(true);
    expect(secondRes.sessionId).toBe(firstRes.sessionId);

    const setupSessions = await AgentApi.listSessions({ category: 'setup' });
    expect(setupSessions.filter((s) => s.setupKey === 'setup:connector:cloudflare')).toHaveLength(1);
    assertStrictAsciiMono(container);
  });

  it('ConnectorsTab displays pre-configured built-in presets (Cloudflare, Webshare, Narwhal) with status badges, playbookSkill, endpoints, safe clear-key, and setup CTA', async () => {
    const builtinList: ConnectorConfig[] = [
      {
        id: 'narwhal-cloud',
        name: '独角鲸云',
        builtin: true,
        baseUrl: 'https://api.fuckip.me/api/v1',
        allowedHosts: ['api.fuckip.me'],
        authType: 'bearer',
        secretRef: 'vault://connector/narwhal-cloud',
        healthStatus: 'ready',
        accountLabel: 'user_arrake@narwhal',
        playbookSkill: 'narwhal-cloud',
        endpoints: [{ method: 'GET', path: '/vms', summary: 'List VMs' }],
        enabled: true,
      },
      {
        id: 'cloudflare',
        name: 'Cloudflare',
        builtin: true,
        baseUrl: 'https://api.cloudflare.com/client/v4',
        allowedHosts: ['api.cloudflare.com'],
        authType: 'bearer',
        healthStatus: 'unconfigured',
        playbookSkill: 'cloudflare',
        endpoints: [
          { method: 'GET', path: '/zones', summary: 'List zones' },
          { method: 'GET', path: '/accounts', summary: 'List accounts' },
        ],
        enabled: false,
      },
      {
        id: 'webshare',
        name: 'Webshare',
        builtin: true,
        baseUrl: 'https://proxy.webshare.io/api/v2',
        allowedHosts: ['proxy.webshare.io'],
        authType: 'header',
        healthStatus: 'unconfigured',
        playbookSkill: 'webshare',
        endpoints: [{ method: 'GET', path: '/proxy/list/', summary: 'List proxies' }],
        enabled: false,
      },
    ];

    vi.spyOn(ConnectorsApi, 'list').mockResolvedValue(builtinList);
    const clearKeySpy = vi
      .spyOn(SettingsApi, 'clearConnectorKey')
      .mockResolvedValue(makeReadyInbox());
    const openSetupSpy = vi.fn();

    const { container } = render(
      <SetupConfigActionsContext.Provider
        value={{
          openConfigDrawer: openSetupSpy,
          openSettingsAi: vi.fn(),
          inbox: makeReadyInbox(),
          onInboxUpdated: vi.fn(),
        }}
      >
        <ConnectorsTab
          settings={defaultSettings()}
          locale="zh-CN"
          onConnectorsMutated={vi.fn()}
        />
      </SetupConfigActionsContext.Provider>,
    );

    const cfRow = await screen.findByTestId('connector-row-cloudflare');
    expect(within(cfRow).getByTestId('connector-builtin-badge-cloudflare').textContent).toContain(
      '内置预设',
    );
    expect(within(cfRow).getByTestId('connector-health-badge-cloudflare').textContent).toContain(
      '待绑定密钥',
    );
    expect(within(cfRow).getByTestId('connector-playbook-cloudflare').textContent).toContain(
      'cloudflare',
    );
    // Unbound built-in connector hides destructive delete
    expect(within(cfRow).queryByTestId('connector-delete-cloudflare')).not.toBeInTheDocument();
    expect(within(cfRow).queryByTestId('connector-clear-key-cloudflare')).not.toBeInTheDocument();

    // Clicking "去配置" on Cloudflare opens [配置] Cloudflare in real AgentDrawer
    const cfSetupBtn = within(cfRow).getByTestId('connector-setup-btn-cloudflare');
    expect(cfSetupBtn.textContent).toContain('去配置');
    fireEvent.click(cfSetupBtn);
    expect(openSetupSpy).toHaveBeenCalledWith({
      targetKind: 'connector',
      targetId: 'cloudflare',
      mode: 'setup',
    });

    // Bound built-in Narwhal shows ready status, "换密钥" CTA, and safe Clear Key (no Delete)
    const narwhalRow = screen.getByTestId('connector-row-narwhal-cloud');
    expect(within(narwhalRow).getByTestId('connector-health-badge-narwhal-cloud').textContent).toContain(
      '已就绪',
    );
    expect(within(narwhalRow).getByTestId('connector-setup-btn-narwhal-cloud').textContent).toContain(
      '换密钥',
    );
    expect(within(narwhalRow).queryByTestId('connector-delete-narwhal-cloud')).not.toBeInTheDocument();

    fireEvent.click(within(narwhalRow).getByTestId('connector-clear-key-narwhal-cloud'));
    await screen.findByTestId('connector-clear-key-confirm');
    fireEvent.click(screen.getByTestId('connector-clear-key-confirm-confirm'));
    await waitFor(() => {
      expect(clearKeySpy).toHaveBeenCalledWith('narwhal-cloud');
    });

    // Webshare built-in preset also visible with endpoints & playbookSkill
    expect(screen.getByTestId('connector-row-webshare')).toBeInTheDocument();
    expect(screen.getByTestId('connector-playbook-webshare').textContent).toContain('webshare');
    assertStrictAsciiMono(container);
  });

  it('SetupInboxBar all-clear state is ultra-minimal icon-only (no loud text), Cloudflare consoleUrl is pre-filled, and openExternalURL intercepts external clicks', async () => {
    const allClearStatus = makeReadyInbox({
      llmReady: true,
      pendingCount: 0,
      expiredCount: 0,
    });

    render(
      <SetupInboxBar
        status={allClearStatus}
        locale="zh-CN"
        onRefreshHealth={vi.fn()}
        onOpenSettingsAi={vi.fn()}
        onOpenConfigDrawer={vi.fn()}
        onClearConnectorKey={vi.fn()}
      />,
    );

    const trigger = screen.getByTestId('setup-inbox-trigger');
    expect(trigger).toHaveAttribute('data-setup-state', 'all-clear');
    expect(trigger.textContent?.trim()).toBe('');
    expect(trigger.getAttribute('title')).toBeTruthy();

    // Cloudflare pre-filled authorization URL includes permissionGroupKeys and name=RouteHelm
    expect(CLOUDFLARE_PREFILLED_TOKEN_URL).toContain('permissionGroupKeys=');
    expect(CLOUDFLARE_PREFILLED_TOKEN_URL).toContain('name=RouteHelm');

    // openExternalURL intercepts link click cleanly via window.open in browser/standalone mode
    const openWinSpy = vi.spyOn(window, 'open').mockImplementation(() => null);
    await openExternalURL(CLOUDFLARE_PREFILLED_TOKEN_URL);
    expect(openWinSpy).toHaveBeenCalledWith(
      CLOUDFLARE_PREFILLED_TOKEN_URL,
      '_blank',
      'noopener,noreferrer',
    );

    const inbox = makeReadyInbox({
      items: makeReadyInbox().items.map((it) =>
        it.id === 'cloudflare' ? { ...it, consoleUrl: CLOUDFLARE_PREFILLED_TOKEN_URL } : it,
      ),
    });
    render(
      <InlineSetupWizardCard
        resultPart={makeSetupWizardPart('connector', 'cloudflare', 'setup', inbox)}
        sessionId="sess-ext-url"
        locale="zh-CN"
        inbox={inbox}
        onInboxUpdated={vi.fn()}
        onOpenSetupSession={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId('setup-card-console-link'));
    await waitFor(() => {
      expect(openWinSpy).toHaveBeenCalledTimes(2);
    });
  });
});
