import type { UIMessage } from '../agent-types';
import type { ConnectorConfig, ConnectorHealthStatus, PanelHostEligibility, SetupInboxItem, SetupInboxStatus, SetupProbePanelStatus, SetupQuickAction, VerifyConnectorKeyInput, VerifyConnectorKeyResult } from '../settings-schema';
import type { HostRecord, AgentSessionUpdatedPayload } from './types';
import { emitStandalone, registerStandaloneSetupReset } from './shared';
import { standalone } from '../standalone-bridge-state';
import { loadProxyStandalone } from './proxy';

interface BuiltinConnectorBlueprint {
  id: string;
  name: string;
  nameEn: string;
  category: string;
  baseUrl: string;
  desc: string;
  descEn: string;
  consoleUrl: string;
  consoleLabel: string;
  consoleLabelEn: string;
  formatHint: string;
  formatHintEn: string;
  guideSteps: string[];
  guideStepsEn: string[];
  quickActions: SetupQuickAction[];
}

export const STANDALONE_BUILTIN_CONNECTORS: BuiltinConnectorBlueprint[] = [
  {
    id: 'narwhal-cloud',
    name: '独角鲸云',
    nameEn: 'Narwhal Cloud',
    category: 'vps',
    baseUrl: 'https://api.fuckip.me/api/v1',
    desc: '同步 VPS 主机与 NAT 映射端口、查看余额与实例状态',
    descEn: 'Sync VPS hosts, NAT port mappings, balance, and instance status',
    consoleUrl: 'https://fuckip.me',
    consoleLabel: '打开独角鲸云控制台',
    consoleLabelEn: 'Open Narwhal Cloud Console',
    formatHint: '以 rnm_ 开头的 API Key（不要复制浏览器 Cookie 或登录 JWT）',
    formatHintEn: 'API Key starting with rnm_ (do not paste browser cookies or login JWT)',
    guideSteps: [
      '登录独角鲸云控制台 -> 点击右上角「个人资料 -> API Key」。',
      '复制以 rnm_ 开头的长期密钥（若尚未生成，点击「生成 API Key」）。',
      '将密钥粘贴到下方，系统会先调 GET /user/me 验通；后续同步主机返回的 SSH 密码将自动拦截封存进 Vault。',
    ],
    guideStepsEn: [
      'Sign in to Narwhal Cloud console -> click Profile -> API Key.',
      'Copy the long-lived key starting with rnm_ (generate one if none exists).',
      'Paste it below. RouteHelm verifies via GET /user/me first; SSH passwords in sync responses are sealed into Vault automatically.',
    ],
    quickActions: [
      {
        id: 'narwhal-sync-vps',
        label: '同步 VPS 与 NAT 端口',
        labelEn: 'Sync VPS & NAT Ports',
        prompt: '使用独角鲸云连接器同步最新 VPS 实例和 NAT 端口映射列表（只读检查并展示差异）。',
      },
      {
        id: 'narwhal-balance',
        label: '查看余额与实例',
        labelEn: 'Check Balance & Instances',
        prompt: '调用独角鲸云连接器查询当前账号余额与实例到期情况。',
      },
    ],
  },
  {
    id: 'cloudflare',
    name: 'Cloudflare',
    nameEn: 'Cloudflare',
    category: 'dns_edge',
    baseUrl: 'https://api.cloudflare.com/client/v4',
    desc: '管理名下域名 DNS 解析、部署探针面板、绑定订阅域名',
    descEn: 'Manage DNS records, deploy Probe Panel to Workers, and bind subscription domains',
    consoleUrl:
      'https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_routes%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22d1%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=RouteHelm',
    consoleLabel: '一键打开 Cloudflare 预填授权页',
    consoleLabelEn: 'Open Pre-filled Cloudflare Token Setup',
    formatHint: '约 40 位字母数字/下划线自定义 API Token（不要填 Global API Key 或账号密码）',
    formatHintEn: 'Custom API Token (~40 chars; never use Global API Key or account password)',
    guideSteps: [
      '点击右上角「一键打开 Cloudflare 预填授权页」，在系统浏览器中自动预填 RouteHelm 名称与 Zone/DNS/Workers/D1 最小权限。',
      '确认权限无误后点击页面底部 Continue to summary -> Create Token。',
      '立刻复制仅显示一次的 API Token 并粘贴到下方输入框验通封存。',
    ],
    guideStepsEn: [
      'Click "Open Pre-filled Cloudflare Token Setup" above to open your browser with the RouteHelm name and least-privilege Zone/DNS/Workers/D1 scopes pre-checked.',
      'Review the permissions, then click Continue to summary -> Create Token.',
      'Copy the one-time API Token and paste it below to verify and seal it locally.',
    ],
    quickActions: [
      {
        id: 'cf-list-zones',
        label: '查看名下域名',
        labelEn: 'List Domains',
        prompt: '通过 Cloudflare 连接器列出当前账号下的所有域名 Zone 及状态。',
      },
      {
        id: 'cf-dns-manage',
        label: '新增/更新 DNS',
        labelEn: 'Manage DNS Records',
        prompt: '帮我查看并管理 Cloudflare 域名 DNS 解析记录。',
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
    name: 'Webshare',
    nameEn: 'Webshare',
    category: 'proxy',
    baseUrl: 'https://proxy.webshare.io/api/v2',
    desc: '拉取静态住宅代理（自动挂中转），解锁 AI 严选落地槽位',
    descEn: 'Fetch static residential proxies (auto-chained via relay) for clean AI landing slots',
    consoleUrl: 'https://dashboard.webshare.io/userapi/keys',
    consoleLabel: '打开 Webshare API Keys 页面',
    consoleLabelEn: 'Open Webshare API Keys',
    formatHint: '纯字母数字 API Token（不要粘贴 http://user:pass@ip:port 单条代理链接）',
    formatHintEn: 'Alphanumeric API Token (do not paste an http://user:pass@ip:port proxy URI)',
    guideSteps: [
      '登录 Webshare 后台 -> 左侧菜单点击 API -> Keys。',
      '复制页面上方的 API Token（如尚未创建，点 Create New Key 生成）。',
      '粘贴到下方验通；后续同步代理列表时，代理密码自动拦截封存进 Vault 并自动绑定中转组。',
    ],
    guideStepsEn: [
      'Sign in to Webshare dashboard -> open API -> Keys in the left menu.',
      'Copy the API Token at the top (or click Create New Key).',
      'Paste below to verify. Synced proxy credentials are sealed into Vault and chained safely.',
    ],
    quickActions: [
      {
        id: 'webshare-sync',
        label: '同步住宅代理到节点池',
        labelEn: 'Sync Residential Proxies',
        prompt: '调用 Webshare 连接器同步最新静态住宅代理列表到节点池（密码自动进 Vault）。',
      },
      {
        id: 'webshare-quota',
        label: '查看配额',
        labelEn: 'Check Quota',
        prompt: '调用 Webshare 连接器查看当前住宅代理配额与套餐状态。',
      },
    ],
  },
];

function isStandaloneLlmReady(): { ready: boolean; provider: string } {
  const agent = standalone.settings.agent;
  if (!agent?.providers) return { ready: false, provider: '' };
  const primaryId = agent.routing?.primary || '';
  const ordered = Object.entries(agent.providers).sort((a, b) => {
    if (a[0] === primaryId) return -1;
    if (b[0] === primaryId) return 1;
    return (a[1].priority ?? 99) - (b[1].priority ?? 99);
  });
  for (const [id, prov] of ordered) {
    if (!prov || !prov.enabled) continue;
    const isLocal = prov.kind === 'magpie' || (prov.endpoint || '').includes('127.0.0.1');
    if (isLocal || Boolean(prov.secretRef && prov.secretRef.trim())) {
      return { ready: true, provider: id };
    }
  }
  return { ready: false, provider: '' };
}

function evaluateStandaloneHostEligibility(h: HostRecord): PanelHostEligibility {
  let ramTotalMb = 0;
  let diskAvailGb = 0;
  let netMode = (h.networkMode || '').trim().toLowerCase();
  if (h.probeJson) {
    try {
      const parsed = JSON.parse(h.probeJson) as {
        facts?: { ramTotalMb?: number; diskTotalGb?: number; diskUsedGb?: number; networkMode?: string };
      };
      if (parsed?.facts) {
        ramTotalMb = parsed.facts.ramTotalMb ?? 0;
        if ((parsed.facts.diskTotalGb ?? 0) > 0) {
          diskAvailGb = Math.max(0, (parsed.facts.diskTotalGb ?? 0) - (parsed.facts.diskUsedGb ?? 0));
        }
        if (!netMode && parsed.facts.networkMode) {
          netMode = parsed.facts.networkMode.trim().toLowerCase();
        }
      }
    } catch {
      // ignore malformed probeJson
    }
  }
  const reasonsZh: string[] = [];
  const reasonsEn: string[] = [];
  if (netMode === 'nat') {
    reasonsZh.push('NAT 主机（无独立公网 80/443）');
    reasonsEn.push('NAT host (no dedicated public IP)');
  }
  if (ramTotalMb > 0 && ramTotalMb < 512) {
    reasonsZh.push(`内存 ${ramTotalMb}MB (<512MB)`);
    reasonsEn.push(`RAM ${ramTotalMb}MB (<512MB)`);
  }
  if (diskAvailGb > 0 && diskAvailGb < 1.5) {
    reasonsZh.push(`可用盘 ${diskAvailGb.toFixed(1)}GB (<1.5GB)`);
    reasonsEn.push(`Free disk ${diskAvailGb.toFixed(1)}GB (<1.5GB)`);
  }
  const eligible = reasonsZh.length === 0;
  return {
    hostId: h.id,
    hostName: h.name,
    name: h.name,
    address: `${h.host}:${h.port || 22}`,
    host: h.host,
    region: h.region,
    networkMode: netMode || 'public_ip',
    memTotalMb: ramTotalMb,
    diskAvailGb: Number(diskAvailGb.toFixed(1)),
    eligible,
    reason: eligible
      ? `独立公网 IP · ${ramTotalMb || 1024}MB 内存 · ${(diskAvailGb || 10).toFixed(1)}GB 可用盘`
      : reasonsZh.join(' + '),
    reasonEn: eligible
      ? `Public IP · ${ramTotalMb || 1024}MB RAM · ${(diskAvailGb || 10).toFixed(1)}GB free disk`
      : reasonsEn.join(' + '),
    reasons: reasonsZh,
    reasonsEn,
  };
}

export function buildStandaloneSetupInbox(): SetupInboxStatus {
  const llm = isStandaloneLlmReady();
  const hostResults = standalone.hosts.map(evaluateStandaloneHostEligibility);
  const eligibleHosts = hostResults.filter((h) => h.eligible);
  const excludedHosts = hostResults.filter((h) => !h.eligible);
  const probeHub = standalone.settings.probeHub;
  const panelConfigured = Boolean(
    probeHub &&
      probeHub.mode &&
      probeHub.mode !== 'disabled' &&
      (probeHub.endpoint || probeHub.cfWorkerUrl || probeHub.fallbackHostId),
  );
  const targetLabel = panelConfigured
    ? probeHub?.cfCustomDomain || probeHub?.cfWorkerUrl || probeHub?.endpoint || probeHub?.fallbackHostId || 'Hub'
    : '';

  const probePanel: SetupProbePanelStatus = {
    configured: panelConfigured,
    activeBackend: panelConfigured ? probeHub?.mode || 'host' : '',
    targetLabel,
    endpoint: probeHub?.endpoint || probeHub?.cfWorkerUrl || '',
    eligibleHosts,
    excludedHosts,
  };

  if (!llm.ready) {
    return {
      llmReady: false,
      llmProvider: '',
      pendingCount: 0,
      expiredCount: 0,
      items: [],
      probePanel,
    };
  }

  const userConnectors = new Map<string, ConnectorConfig>();
  for (const c of standalone.settings.connectors ?? []) {
    userConnectors.set(c.id, c);
  }

  const items: SetupInboxItem[] = STANDALONE_BUILTIN_CONNECTORS.map((bp) => {
    const ov = standalone.setupConnectorOverrides.get(bp.id);
    const userCfg = userConnectors.get(bp.id);
    const status: ConnectorHealthStatus =
      ov?.status ??
      (userCfg?.healthStatus as ConnectorHealthStatus | undefined) ??
      (userCfg?.secretRef ? 'ready' : 'unconfigured');
    return {
      id: bp.id,
      kind: 'connector',
      builtin: true,
      name: bp.name,
      nameEn: bp.nameEn,
      category: bp.category,
      baseUrl: userCfg?.baseUrl || bp.baseUrl,
      status,
      accountLabel: ov?.accountLabel ?? userCfg?.accountLabel ?? '',
      scopes: ov?.scopes ?? userCfg?.scopes ?? [],
      missingScopes: ov?.missingScopes ?? userCfg?.missingScopes ?? [],
      expiresOn: ov?.expiresOn ?? userCfg?.expiresOn ?? '',
      expiringSoon: ov?.expiringSoon ?? false,
      lastVerifiedAt: ov?.lastVerifiedAt ?? userCfg?.lastVerifiedAt ?? '',
      lastError: ov?.lastError ?? '',
      keyVersion: ov?.keyVersion ?? (status === 'ready' || status === 'partial' ? 1 : 0),
      desc: bp.desc,
      descEn: bp.descEn,
      consoleUrl: bp.consoleUrl,
      consoleLabel: bp.consoleLabel,
      consoleLabelEn: bp.consoleLabelEn,
      formatHint: bp.formatHint,
      formatHintEn: bp.formatHintEn,
      guideSteps: bp.guideSteps,
      guideStepsEn: bp.guideStepsEn,
      quickActions: bp.quickActions,
    };
  });

  const builtinIds = new Set(STANDALONE_BUILTIN_CONNECTORS.map((b) => b.id));
  for (const extra of standalone.setupExtraConnectors) {
    items.push({ ...extra });
  }
  for (const uc of standalone.settings.connectors ?? []) {
    if (builtinIds.has(uc.id) || standalone.setupExtraConnectors.some((e) => e.id === uc.id)) {
      continue;
    }
    items.push({
      id: uc.id,
      kind: 'connector',
      builtin: false,
      name: uc.name,
      baseUrl: uc.baseUrl,
      status: (uc.healthStatus as ConnectorHealthStatus | undefined) ?? (uc.secretRef ? 'ready' : 'unconfigured'),
      accountLabel: uc.accountLabel ?? '',
      scopes: uc.scopes ?? [],
      missingScopes: uc.missingScopes ?? [],
      expiresOn: uc.expiresOn ?? '',
      lastVerifiedAt: uc.lastVerifiedAt ?? '',
      keyVersion: uc.secretRef ? 1 : 0,
      desc: uc.notes || uc.baseUrl,
      descEn: uc.notes || uc.baseUrl,
      quickActions: [],
    });
  }

  let pendingCount = 0;
  let expiredCount = 0;
  for (const it of items) {
    if (it.status === 'expired') {
      pendingCount += 1;
      expiredCount += 1;
    } else if (it.builtin && it.status === 'unconfigured') {
      pendingCount += 1;
    }
  }
  if (!probePanel.configured) {
    pendingCount += 1;
  }

  return {
    llmReady: true,
    llmProvider: llm.provider,
    pendingCount,
    expiredCount,
    items,
    probePanel,
  };
}

export function normalizeSetupInboxStatus(raw: SetupInboxStatus | null | undefined): SetupInboxStatus {
  const safeItems = Array.isArray(raw?.items)
    ? raw.items.map((it) => ({
        ...it,
        scopes: Array.isArray(it.scopes) ? it.scopes : [],
        missingScopes: Array.isArray(it.missingScopes) ? it.missingScopes : [],
        guideSteps: Array.isArray(it.guideSteps) ? it.guideSteps : [],
        guideStepsEn: Array.isArray(it.guideStepsEn) ? it.guideStepsEn : [],
        quickActions: Array.isArray(it.quickActions) ? it.quickActions : [],
      }))
    : [];
  const rawPanel = raw?.probePanel;
  return {
    llmReady: Boolean(raw?.llmReady),
    llmProvider: raw?.llmProvider ?? '',
    pendingCount: typeof raw?.pendingCount === 'number' ? raw.pendingCount : 0,
    expiredCount: typeof raw?.expiredCount === 'number' ? raw.expiredCount : 0,
    items: safeItems,
    probePanel: {
      configured: Boolean(rawPanel?.configured),
      activeBackend: rawPanel?.activeBackend ?? '',
      targetLabel: rawPanel?.targetLabel ?? '',
      endpoint: rawPanel?.endpoint ?? '',
      eligibleHosts: Array.isArray(rawPanel?.eligibleHosts) ? rawPanel.eligibleHosts : [],
      excludedHosts: Array.isArray(rawPanel?.excludedHosts) ? rawPanel.excludedHosts : [],
    },
  };
}

export function normalizeVerifyConnectorKeyResult(
  raw: VerifyConnectorKeyResult | null | undefined,
): VerifyConnectorKeyResult {
  return {
    ok: Boolean(raw?.ok),
    outcome: raw?.outcome ?? 'error',
    message: raw?.message ?? '',
    messageEn: raw?.messageEn,
    strippedPrefix: Boolean(raw?.strippedPrefix),
    connectorId: raw?.connectorId,
    accountLabel: raw?.accountLabel,
    prevAccountLabel: raw?.prevAccountLabel,
    keyVersion: raw?.keyVersion,
    expiresOn: raw?.expiresOn,
    scopeChecks: Array.isArray(raw?.scopeChecks) ? raw.scopeChecks : [],
    canRetryViaLocalProxy: Boolean(raw?.canRetryViaLocalProxy),
    localProxyListen: raw?.localProxyListen,
    inbox: raw?.inbox ? normalizeSetupInboxStatus(raw.inbox) : undefined,
  };
}

export function validateStandaloneConnectorSecretFormat(
  id: string,
  cleaned: string,
): { zh: string; en: string } | null {
  if (id === 'cloudflare') {
    if (cleaned.includes('://') || cleaned.includes('@')) {
      return {
        zh: '这看起来像网址或邮箱，不是 Cloudflare API Token。请回到 API Tokens 页面复制刚创建的自定义 Token。',
        en: 'This looks like a URL or email, not a Cloudflare API Token. Copy the custom token from API Tokens.',
      };
    }
    if (/^[a-f0-9]{37}$/i.test(cleaned)) {
      return {
        zh: '检测到这是 Cloudflare Global API Key（37 位十六进制）。为保障安全，请改用最小权限的自定义 API Token。',
        en: 'Detected a 37-char Cloudflare Global API Key. Use a least-privilege custom API Token instead.',
      };
    }
    if (cleaned.length < 16) {
      return {
        zh: '长度过短，请确认复制了完整的 Cloudflare API Token（通常约 40 位）。',
        en: 'Token is too short. Please copy the complete Cloudflare API Token (~40 characters).',
      };
    }
    return null;
  }
  if (id === 'webshare') {
    if (/^(https?|socks5?):\/\//i.test(cleaned) || (cleaned.includes('@') && cleaned.includes(':'))) {
      return {
        zh: '检测到粘贴的是单条代理链接而非 Webshare API Token。请在 Webshare 左侧 API -> Keys 复制 Token。',
        en: 'Detected a proxy URI instead of a Webshare API Token. Copy the API Token from Webshare API -> Keys.',
      };
    }
    if (cleaned.length < 12) {
      return {
        zh: '长度过短，请确认复制了完整的 Webshare API Token。',
        en: 'Token is too short. Please copy the complete Webshare API Token.',
      };
    }
    return null;
  }
  if (id === 'narwhal-cloud') {
    if (cleaned.startsWith('eyJ') && cleaned.split('.').length === 3) {
      return {
        zh: '检测到这是短期登录 JWT 令牌，很快会过期。请到「个人资料 -> API Key」复制以 rnm_ 开头的长期密钥。',
        en: 'Detected a short-lived login JWT. Copy the long-lived rnm_ API Key from Profile -> API Key.',
      };
    }
    if (!cleaned.startsWith('rnm_')) {
      return {
        zh: '独角鲸云 API Key 应以 rnm_ 开头，请检查是否复制错了字段。',
        en: 'Narwhal Cloud API Key must start with rnm_. Please verify the copied value.',
      };
    }
    return null;
  }
  if (cleaned.length < 6) {
    return {
      zh: '密钥长度过短，请检查输入。',
      en: 'Secret is too short. Please check your input.',
    };
  }
  return null;
}

export function resetStandaloneSetupInbox(): void {
  standalone.setupConnectorOverrides = new Map([
    [
      'narwhal-cloud',
      {
        status: 'ready',
        accountLabel: 'user_demo@narwhal',
        keyFingerprint: 'rnm_standalone_demo_8821',
        keyVersion: 1,
        scopes: ['vps:list', 'nat:ports', 'billing:read'],
        missingScopes: [],
        lastVerifiedAt: '2026-12-05T08:00:00Z',
      },
    ],
  ]);
  standalone.setupExtraConnectors = [];
  const removedSetupIds = new Set(
    standalone.agentSessions.filter((s) => s.category === 'setup').map((s) => s.id),
  );
  if (removedSetupIds.size > 0) {
    standalone.agentSessions = standalone.agentSessions.filter((s) => !removedSetupIds.has(s.id));
    for (const sid of removedSetupIds) {
      standalone.agentMessages.delete(sid);
    }
  }
}

registerStandaloneSetupReset(resetStandaloneSetupInbox);

export function recordStandaloneSetupAudit(
  sessionId: string | undefined,
  connectorId: string,
  cardStatus: 'completed' | 'cleared',
  outcome: string,
  summary: string,
  summaryEn: string,
  inbox: SetupInboxStatus,
): void {
  const sid = (sessionId || '').trim();
  if (!sid) return;
  const sess = standalone.agentSessions.find((s) => s.id === sid);
  if (!sess) return;
  const msgs = standalone.agentMessages.get(sid) ?? [];
  const updatedItem = inbox.items.find((it) => it.id === connectorId);
  const now = new Date().toISOString();
  const nextMsgs = msgs.map((m) => {
    if (m.role !== 'assistant') return m;
    let changed = false;
    const nextParts = m.parts.map((p) => {
      if (
        p.type === 'tool-result' &&
        p.toolName === 'setup_wizard_card' &&
        p.result &&
        typeof p.result === 'object'
      ) {
        const resObj = p.result as Record<string, unknown>;
        if (resObj.targetId === connectorId && resObj.status === 'active') {
          changed = true;
          return {
            ...p,
            result: {
              ...resObj,
              status: cardStatus,
              outcome,
              summary,
              summaryEn,
              completedAt: now,
              ...(updatedItem ? { item: updatedItem } : {}),
            },
          };
        }
      }
      return p;
    });
    return changed ? { ...m, parts: nextParts } : m;
  });
  const auditMsg: UIMessage = {
    id: `msg-setup-audit-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
    sessionId: sid,
    seq: nextMsgs.length + 1,
    role: 'assistant',
    parts: [{ type: 'text', text: summary }],
    plainText: summary,
    createdAt: now,
  };
  const allMsgs = [...nextMsgs, auditMsg];
  standalone.agentMessages.set(sid, allMsgs);
  sess.messageCount = allMsgs.length;
  sess.updatedAt = now;
  emitStandalone('agent:session_updated', {
    sessionId: sess.id,
    title: sess.title,
    updatedAt: now,
    source: 'agent',
  } satisfies AgentSessionUpdatedPayload);
}

export function standaloneRefreshConnectorHealth(): SetupInboxStatus {
  const now = new Date().toISOString();
  for (const [id, ov] of standalone.setupConnectorOverrides.entries()) {
    if (ov.status === 'ready' || ov.status === 'partial') {
      standalone.setupConnectorOverrides.set(id, { ...ov, lastVerifiedAt: now });
    }
  }
  const inbox = buildStandaloneSetupInbox();
  emitStandalone('setup:updated', inbox);
  return inbox;
}

export async function standaloneVerifyAndSaveConnectorKey(
  input: VerifyConnectorKeyInput,
): Promise<VerifyConnectorKeyResult> {
  const id = (input.id || '').trim().toLowerCase();
  let cleaned = (input.secret || '').replace(/[\r\n]+/g, '').trim();
  let strippedPrefix = false;
  if (/^(bearer|token)\s+/i.test(cleaned)) {
    cleaned = cleaned.replace(/^(bearer|token)\s+/i, '').trim();
    strippedPrefix = true;
  }

  const fmtErr = validateStandaloneConnectorSecretFormat(id, cleaned);
  if (fmtErr) {
    return {
      ok: false,
      outcome: 'format_error',
      message: fmtErr.zh,
      messageEn: fmtErr.en,
      strippedPrefix,
      connectorId: id,
    };
  }

  const existing = standalone.setupConnectorOverrides.get(id);
  if (existing && existing.status === 'ready' && existing.keyFingerprint === cleaned) {
    const now = new Date().toISOString();
    standalone.setupConnectorOverrides.set(id, { ...existing, lastVerifiedAt: now });
    const inbox = buildStandaloneSetupInbox();
    return {
      ok: true,
      outcome: 'unchanged',
      message: '与当前正在使用的密钥一致，已跳过重复写盘并完成只读健康复检。',
      messageEn: 'Matches current active key. Skipped duplicate write and passed read-only health recheck.',
      strippedPrefix,
      connectorId: id,
      accountLabel: existing.accountLabel,
      keyVersion: existing.keyVersion,
      inbox,
    };
  }

  if (cleaned.includes('timeout') && !input.useLocalProxy) {
    const { standaloneProxyApi } = await loadProxyStandalone();
    const proxySt = await standaloneProxyApi.getStatus();
    const listen = proxySt.mixedListen || `127.0.0.1:${proxySt.mixedPort || 7897}`;
    return {
      ok: false,
      outcome: 'network_timeout',
      message: '直连目标 API 超时（并非密钥错误），原配置保持不变。',
      messageEn: 'Direct connection timed out (not a bad key). Existing configuration preserved.',
      strippedPrefix,
      connectorId: id,
      canRetryViaLocalProxy: Boolean(proxySt.running),
      localProxyListen: listen,
    };
  }

  if (cleaned.includes('invalid') || cleaned.includes('401')) {
    return {
      ok: false,
      outcome: 'auth_failed',
      message: '服务端返回 HTTP 401 鉴权失败，原有有效密钥已完好保留。',
      messageEn: 'Server rejected the key (HTTP 401). Previous valid key was preserved untouched.',
      strippedPrefix,
      connectorId: id,
      keyVersion: existing?.keyVersion ?? 0,
    };
  }

  if (id === 'cloudflare' && cleaned.includes('partial') && !input.acceptPartialScopes) {
    return {
      ok: false,
      outcome: 'partial_scopes',
      message: 'Cloudflare Token 有效，但缺少 Workers/D1 权限。可先按域名权限保存或补全后重试。',
      messageEn: 'Cloudflare Token is valid, but missing Workers/D1 scopes. Save partial scopes or add permissions.',
      strippedPrefix,
      connectorId: id,
      accountLabel: 'ops@example-ops.com',
      scopeChecks: [
        {
          scope: 'tokens:verify',
          label: '/user/tokens/verify',
          ok: true,
          required: true,
          detail: '令牌有效未过期',
          detailEn: 'Token active and valid',
        },
        {
          scope: 'zone:dns',
          label: 'Zone / DNS',
          ok: true,
          required: false,
          detail: '已授权域名解析管理',
          detailEn: 'Authorized for DNS zone management',
        },
        {
          scope: 'account:workers',
          label: 'Account / Workers & D1',
          ok: false,
          required: false,
          detail: '未授权（暂无法一键部署 Workers 探针面板）',
          detailEn: 'Missing (cannot deploy Workers Probe Panel yet)',
        },
      ],
    };
  }

  const newAcct = cleaned.includes('other_acct')
    ? id === 'cloudflare'
      ? 'work@other-domain.net'
      : id === 'webshare'
        ? 'team_b@webshare'
        : 'alt_account@narwhal'
    : existing?.accountLabel ||
      (id === 'cloudflare'
        ? 'ops@example-ops.com'
        : id === 'webshare'
          ? 'demo@webshare'
          : 'user_demo@narwhal');

  if (
    existing &&
    existing.accountLabel &&
    existing.accountLabel !== newAcct &&
    !input.confirmAccountSwitch &&
    !input.saveAsNew
  ) {
    return {
      ok: false,
      outcome: 'account_conflict',
      message: `检测到跨账号变更（${existing.accountLabel} -> ${newAcct}），请确认覆盖或另存为独立连接器。`,
      messageEn: `Account mismatch detected (${existing.accountLabel} -> ${newAcct}). Confirm overwrite or save as independent connector.`,
      strippedPrefix,
      connectorId: id,
      prevAccountLabel: existing.accountLabel,
      accountLabel: newAcct,
    };
  }

  const now = new Date().toISOString();
  if (input.saveAsNew) {
    const bp = STANDALONE_BUILTIN_CONNECTORS.find((b) => b.id === id);
    let suffix = 2;
    while (standalone.setupExtraConnectors.some((e) => e.id === `${id}-${suffix}`)) {
      suffix += 1;
    }
    const newId = `${id}-${suffix}`;
    standalone.setupExtraConnectors.push({
      id: newId,
      kind: 'connector',
      builtin: false,
      name: `${bp?.name || id} #${suffix}`,
      category: bp?.category,
      baseUrl: bp?.baseUrl || '',
      status: 'ready',
      accountLabel: newAcct,
      scopes: bp?.id === 'cloudflare' ? ['zone:dns', 'account:workers'] : ['api:read'],
      missingScopes: [],
      lastVerifiedAt: now,
      keyVersion: 1,
      desc: bp?.desc || '',
      descEn: bp?.descEn || '',
      quickActions: bp?.quickActions || [],
    });
    const inbox = buildStandaloneSetupInbox();
    emitStandalone('setup:updated', inbox);
    const summary = `已保留原账号，并将新账号独立封存为 ${newId}。`;
    const summaryEn = `Original account preserved. Saved new account as independent connector ${newId}.`;
    recordStandaloneSetupAudit(
      input.sessionId,
      id,
      'completed',
      'saved_as_new',
      summary,
      summaryEn,
      inbox,
    );
    return {
      ok: true,
      outcome: 'saved_as_new',
      message: summary,
      messageEn: summaryEn,
      strippedPrefix,
      connectorId: newId,
      accountLabel: newAcct,
      keyVersion: 1,
      inbox,
    };
  }

  const isPartial = id === 'cloudflare' && cleaned.includes('partial');
  const nextVersion = (existing?.keyVersion ?? 0) + 1;
  standalone.setupConnectorOverrides.set(id, {
    status: isPartial ? 'partial' : 'ready',
    accountLabel: newAcct,
    keyFingerprint: cleaned,
    keyVersion: nextVersion,
    scopes: isPartial
      ? ['tokens:verify', 'zone:dns']
      : id === 'cloudflare'
        ? ['tokens:verify', 'zone:dns', 'account:workers']
        : id === 'webshare'
          ? ['proxy:list', 'proxy:config']
          : ['vps:list', 'nat:ports', 'billing:read'],
    missingScopes: isPartial ? ['account:workers'] : [],
    lastVerifiedAt: now,
  });
  const inbox = buildStandaloneSetupInbox();
  emitStandalone('setup:updated', inbox);
  const savedMsg = isPartial
    ? '已按现有域名权限原子保存至凭据保险箱，稍后可随时补全 Workers 权限。'
    : '只读验通成功，密钥已原子写入凭据保险箱。';
  const savedMsgEn = isPartial
    ? 'Saved with current DNS scopes to Vault. You can add Workers scopes anytime.'
    : 'Verified via read-only check and saved atomically to Vault.';
  recordStandaloneSetupAudit(
    input.sessionId,
    id,
    'completed',
    isPartial ? 'saved_partial' : 'saved',
    savedMsg,
    savedMsgEn,
    inbox,
  );
  return {
    ok: true,
    outcome: isPartial ? 'saved_partial' : 'saved',
    message: savedMsg,
    messageEn: savedMsgEn,
    strippedPrefix,
    connectorId: id,
    accountLabel: newAcct,
    keyVersion: nextVersion,
    inbox,
  };
}

export function standaloneClearConnectorKey(id: string, sessionId = ''): SetupInboxStatus {
  const cleanId = (id || '').trim().toLowerCase();
  if (STANDALONE_BUILTIN_CONNECTORS.some((b) => b.id === cleanId)) {
    standalone.setupConnectorOverrides.set(cleanId, {
      status: 'unconfigured',
      accountLabel: '',
      keyFingerprint: '',
      keyVersion: 0,
      scopes: [],
      missingScopes: [],
    });
  } else {
    standalone.setupExtraConnectors = standalone.setupExtraConnectors.filter((e) => e.id !== cleanId);
  }
  const inbox = buildStandaloneSetupInbox();
  emitStandalone('setup:updated', inbox);
  if (sessionId && sessionId.trim()) {
    recordStandaloneSetupAudit(
      sessionId,
      cleanId,
      'cleared',
      'cleared',
      `已清除 ${cleanId} 的本地密钥，原有主机与生效代理不受影响。`,
      `Cleared local key for ${cleanId}. Existing hosts and active proxy are unaffected.`,
      inbox,
    );
  }
  return inbox;
}
