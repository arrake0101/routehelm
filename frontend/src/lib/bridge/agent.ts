import type { AgentExportResult, AgentHITLState, AgentSession, AgentSessionCategory, AgentSessionDetail, AirlockHit, AirlockPreviewResult, CapabilityMeta, MagpieStatus, ModelsDevCatalog, MultiHostExecMode, MultiHostFailPolicy, MultiHostHostStatus, OpenSetupSessionInput, OpenSetupSessionResult, ProviderModelProbeInput, ProviderModelProbeResult, ResolveSecretInputPayload, SecretPromptState, SendMessageAck, SendMessageInput, UIMessage, UIMessagePart } from '../agent-types';
import type { AgentSessionUpdatedPayload, PreviewPromptAirlockOptions } from './types';
import { detectRuntimeMode, callBackend, standalone, emitStandalone, scrubStandalone, LogsApi } from './shared';
import { buildStandaloneSetupInbox } from './setup-helpers';
import { ConnectorsApi } from './connectors';
import { VaultApi } from './settings';
import { HostsApi } from './host';

function syncStandaloneApprovalPart(sessionId: string, state: AgentHITLState) {
  const msgs = standalone.agentMessages.get(sessionId);
  if (!msgs) return;
  for (let i = msgs.length - 1; i >= 0; i--) {
    const parts = msgs[i].parts;
    let changed = false;
    for (const p of parts) {
      if (p.type === 'approval-request' && p.approvalId === state.approvalId) {
        p.approvalStatus = state.status;
        if (state.riskTier) p.riskTier = state.riskTier;
        if (state.riskReason) p.riskReason = state.riskReason;
        if (typeof state.canGrantSessionHost === 'boolean') {
          p.canGrantSessionHost = state.canGrantSessionHost;
        }
        if (state.editedCommand) p.editedCommand = state.editedCommand;
        if (state.mode) p.mode = state.mode;
        if (state.failPolicy) p.failPolicy = state.failPolicy;
        if (state.matrix) p.matrix = state.matrix;
        changed = true;
      }
    }
    if (changed) break;
  }
}

function syncStandaloneSecretPromptPart(sessionId: string, state: SecretPromptState) {
  const msgs = standalone.agentMessages.get(sessionId);
  if (!msgs) return;
  for (let i = msgs.length - 1; i >= 0; i--) {
    const parts = msgs[i].parts;
    let changed = false;
    for (const p of parts) {
      if (p.type === 'secret-input-request' && p.secretPrompt?.requestId === state.requestId) {
        p.secretPrompt = { ...state };
        changed = true;
      }
    }
    if (changed) break;
  }
}

function maskHintAscii(secret: string): string {
  const s = secret.trim();
  if (s.length <= 4) return '****';
  const head = s.slice(0, 2).replace(/[^\x20-\x7e]/g, '*');
  const tail = s.slice(-2).replace(/[^\x20-\x7e]/g, '*');
  return `${head}****${tail}`;
}

function normalizeAirlockPreview(raw: AirlockPreviewResult): AirlockPreviewResult {
  const hits = Array.isArray(raw.hits)
    ? raw.hits.map((h) => ({
        ...h,
        hint: (h.hint || '****').replace(/[^\x20-\x7e]/g, '*'),
      }))
    : [];
  return {
    ...raw,
    hits,
    hasSecrets: Boolean(raw.hasSecrets),
    hasSuspicious: Boolean(raw.hasSuspicious),
  };
}

function hasPublicIPv4Standalone(text: string): string {
  const m = text.match(/\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})\b/g);
  if (!m) return '';
  for (const ip of m) {
    const octets = ip.split('.').map(Number);
    if (octets.length !== 4) continue;
    const [a, b] = octets;
    if (a === 10 || a === 127 || a === 0) continue;
    if (a === 192 && b === 168) continue;
    if (a === 172 && b >= 16 && b <= 31) continue;
    return ip;
  }
  return '';
}

export function previewPromptAirlockStandalone(
  raw: string,
  options?: PreviewPromptAirlockOptions,
): AirlockPreviewResult {
  if (!raw || !raw.trim()) {
    return { displayText: raw, llmText: raw, hits: [], hasSecrets: false, hasSuspicious: false };
  }
  const promoteSuspicious = Boolean(options?.promoteSuspicious);
  const spans: Array<{ start: number; end: number; kind: string; confidence: 'high' | 'suspicious' }> = [];
  const hostHint = hasPublicIPv4Standalone(raw);
  const isAlreadyToken = (val: string): boolean =>
    !val ||
    val.startsWith('vault://') ||
    val === '[REDACTED_SECRET]' ||
    /^\{\{[A-Z0-9_]+\}\}$/.test(val);

  const addSpan = (start: number, end: number, kind: string, confidence: 'high' | 'suspicious') => {
    if (start < 0 || end <= start) return;
    for (const s of spans) {
      if (start < s.end && end > s.start) return;
    }
    spans.push({ start, end, kind, confidence });
  };

  // 1. PEM private keys
  const pemRe = /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----/g;
  for (const m of raw.matchAll(pemRe)) {
    if (m.index !== undefined) {
      addSpan(m.index, m.index + m[0].length, 'ssh_private_key', 'high');
    }
  }

  // 2. Named CJK / English passwords & keys
  const namedRe =
    /(?:(?:root\s*|ssh\s*|登录|初始|默认|服务器|主机)?(?:密码|密碼|口令|私钥密码|密钥|私钥)|(?:password|passwd|passphrase|pwd|pass|secret|api[_-]?key|token))["']?[ \t]*(?:[:：=][ \t]*|[为為是][ \t]*[:：]?[ \t]*|[ \t]+)(?:"([^"\r\n]{4,128})"|'([^'\r\n]{4,128})'|([^\s"'`，。；：、]{4,96}))/gi;
  for (const m of raw.matchAll(namedRe)) {
    const val = m[1] || m[2] || m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 2b. sshpass -p <password>
  const sshpassRe = /\bsshpass\s+-p\s*(?:"([^"\r\n]+)"|'([^'\r\n]+)'|([^\s"'`，。；：、]+))/gi;
  for (const m of raw.matchAll(sshpassRe)) {
    const val = m[1] || m[2] || m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 2c. Two-line VPS panel copy-paste labels (e.g. "密码\nHk9#mP2$vL8q")
  const twoLineRe =
    /(?:^|\r?\n)[ \t]*(?:(?:root\s*|ssh\s*|登录|初始|默认|服务器|主机|系统|面板)?(?:密码|密碼|口令)|(?:initial\s+|root\s+|ssh\s+)?(?:password|passwd|passphrase))[ \t]*[:：]?[ \t]*\r?\n[ \t]*([^\s"'`，。；：、]{4,96})/gi;
  for (const m of raw.matchAll(twoLineRe)) {
    const val = m[1] || '';
    if (isAlreadyToken(val) || val.includes(':') || val.includes('：')) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 3. Bare VPS tuple: IP [port] user pass
  const bareRe =
    /\b((?:25[0-5]|2[0-4]\d|[01]?\d\d?)(?:\.(?:25[0-5]|2[0-4]\d|[01]?\d\d?)){3})(?:(?:\s+|[:/])\d{2,5})?(?:\s+|[:/])(root|ubuntu|debian|centos|alpine|admin|ec2-user)(?:\s+|[:/])([^\s"'`，。；：、]{6,96})/gi;
  for (const m of raw.matchAll(bareRe)) {
    const val = m[3] || '';
    if (isAlreadyToken(val)) continue;
    const fullIdx = m.index ?? 0;
    const relIdx = m[0].lastIndexOf(val);
    if (relIdx >= 0) {
      addSpan(fullIdx + relIdx, fullIdx + relIdx + val.length, 'ssh_password', 'high');
    }
  }

  // 4. Suspicious unlabeled high-entropy token adjacent to a public IPv4
  if (hostHint) {
    const tokRe = /[^\s，。；：、“”‘’（）【】]+/g;
    for (const m of raw.matchAll(tokRe)) {
      const tok = m[0];
      const start = m.index ?? 0;
      const end = start + tok.length;
      if (tok.length < 8 || tok.length > 64 || !/^[\x21-\x7e]+$/.test(tok)) continue;
      if (tok.includes('=') || tok.includes('://') || tok.startsWith('/') || tok.startsWith('@')) continue;
      if (/^\d+\.\d+\.\d+\.\d+(?::\d+)?$/.test(tok)) continue;
      if (/^\d+-\d+$/.test(tok) || isAlreadyToken(tok)) continue;
      let hasUpper = false;
      let hasLower = false;
      let hasDigit = false;
      let hasSym = false;
      for (const ch of tok) {
        if (ch >= 'A' && ch <= 'Z') hasUpper = true;
        else if (ch >= 'a' && ch <= 'z') hasLower = true;
        else if (ch >= '0' && ch <= '9') hasDigit = true;
        else if (ch !== '-' && ch !== '_' && ch !== '.') hasSym = true;
      }
      if (!hasSym && /^[A-Za-z0-9]+(?:[-_.][A-Za-z0-9]+)+$/.test(tok)) continue;
      const classes = Number(hasUpper) + Number(hasLower) + Number(hasDigit) + Number(hasSym);
      if (classes >= 3 && (hasSym || tok.length >= 12)) {
        addSpan(start, end, 'secret', 'suspicious');
      }
    }
  }

  spans.sort((a, b) => a.start - b.start);
  let displayText = '';
  let llmText = '';
  let cursor = 0;
  const hits: AirlockHit[] = [];
  let hasSecrets = false;
  let hasSuspicious = false;
  let passSeq = 0;
  let keySeq = 0;
  let tokenSeq = 0;
  const placeholderBySecret = new Map<string, string>();
  const nextPlaceholder = (kind: string, val: string): string => {
    const existing = placeholderBySecret.get(val);
    if (existing) return existing;
    let ph: string;
    if (kind === 'ssh_private_key') {
      keySeq += 1;
      ph = `{{SSH_PRIVATE_KEY_${keySeq}}}`;
    } else if (kind === 'ssh_password') {
      passSeq += 1;
      ph = `{{SSH_PASSWORD_${passSeq}}}`;
    } else {
      tokenSeq += 1;
      ph = `{{SECRET_TOKEN_${tokenSeq}}}`;
    }
    placeholderBySecret.set(val, ph);
    return ph;
  };

  for (const sp of spans) {
    const val = raw.slice(sp.start, sp.end);
    const promoted = sp.confidence === 'suspicious' && promoteSuspicious;
    const effectiveConfidence: 'high' | 'suspicious' = promoted ? 'high' : sp.confidence;
    const effectiveKind = promoted ? 'ssh_password' : sp.kind;
    if (effectiveConfidence === 'high') {
      const placeholder = nextPlaceholder(effectiveKind, val);
      hits.push({
        kind: effectiveKind,
        confidence: 'high',
        hint: maskHintAscii(val),
        length: Array.from(val).length,
        ...(hostHint ? { hostHint } : {}),
        placeholder,
      });
      hasSecrets = true;
      displayText += raw.slice(cursor, sp.start) + '••••••••';
      llmText += raw.slice(cursor, sp.start) + placeholder;
      cursor = sp.end;
    } else {
      hits.push({
        kind: effectiveKind,
        confidence: 'suspicious',
        hint: maskHintAscii(val),
        length: Array.from(val).length,
        ...(hostHint ? { hostHint } : {}),
      });
      hasSuspicious = true;
    }
  }
  displayText += raw.slice(cursor);
  llmText += raw.slice(cursor);

  return {
    displayText,
    llmText,
    hits,
    hasSecrets,
    hasSuspicious,
  };
}

export const AgentApi = {
  async probeMagpie(): Promise<MagpieStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<MagpieStatus>('AgentService.ProbeMagpie', {}, []);
    }
    emitStandalone('agent:providers', { magpie: standalone.magpieStatus });
    return { ...standalone.magpieStatus };
  },

  async previewPromptSecrets(raw: string): Promise<AirlockPreviewResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<AirlockPreviewResult>(
        'AgentService.PreviewPromptSecrets',
        { raw },
        [raw],
      );
      return normalizeAirlockPreview(res);
    }
    return previewPromptAirlockStandalone(raw);
  },

  async syncModelsDev(): Promise<ModelsDevCatalog> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ModelsDevCatalog>('AgentService.SyncModelsDev', {}, []);
    }
    standalone.agentCatalog = {
      ...standalone.agentCatalog,
      source: 'online',
      syncedAt: new Date().toISOString(),
    };
    emitStandalone('agent:providers', { catalog: standalone.agentCatalog });
    return standalone.agentCatalog;
  },

  async probeProviderModels(input: ProviderModelProbeInput): Promise<ProviderModelProbeResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ProviderModelProbeResult>('AgentService.ProbeProviderModels', input, [input]);
    }
    // Standalone preview: no network access by design.
    return {
      ok: false,
      endpoint: input.endpoint,
      modelsUrl: input.endpoint.replace(/\/+$/, '') + '/models',
      models: [],
      latencyMs: 0,
      authUsed: 'none',
      error: 'standalone preview: no live probe',
      hint: 'standalone_preview',
    };
  },

  async listCatalogProviders(): Promise<ModelsDevCatalog> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ModelsDevCatalog>('AgentService.ListCatalogProviders', {}, []);
    }
    return standalone.agentCatalog;
  },

  async listCapabilities(): Promise<CapabilityMeta[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<CapabilityMeta[] | null>('AgentService.ListCapabilities', {}, [])) ?? [];
    }
    const c = standalone.settings.agent.capabilities;
    return [
      { key: 'uiNav', toolNames: ['ui_nav'], enabled: c.uiNav, riskTier: 'low', manualOnly: true },
      { key: 'settingsPatch', toolNames: ['settings_patch'], enabled: c.settingsPatch, riskTier: 'tiered', manualOnly: true },
      { key: 'vpsRead', toolNames: ['vps_facts_read', 'probe_doh', 'probe_telemetry_read', 'vps_direct_nic_probe'], enabled: c.vpsRead, riskTier: 'read-only', manualOnly: true },
      { key: 'vpsManage', toolNames: ['vps_create_host', 'vps_update_host', 'vps_rotate_credential', 'probe_hub_manage', 'terminal_snippet_manage'], enabled: c.vpsManage, riskTier: 'medium', manualOnly: true },
      { key: 'vaultInput', toolNames: ['vault_request_secret'], enabled: c.vaultInput, riskTier: 'zero-trust', manualOnly: true },
      { key: 'logSearch', toolNames: ['logs_search'], enabled: c.logSearch, riskTier: 'read-only', manualOnly: true },
      { key: 'workflowEdit', toolNames: ['workflow_draft', 'workflow_save', 'workflow_update', 'workflow_distill_from_chat', 'workflow_preview_plan', 'custom_node_list', 'custom_node_save', 'custom_node_manage'], enabled: c.workflowEdit, riskTier: 'medium', manualOnly: true },
      { key: 'workflowDispatch', toolNames: ['workflow_run', 'multihost_exec', 'workflow_test_step'], enabled: c.workflowDispatch, riskTier: 'high', manualOnly: true },
      { key: 'sshExec', toolNames: ['ssh_exec'], enabled: c.sshExec, riskTier: 'high', manualOnly: true },
      { key: 'sftpTransfer', toolNames: ['sftp_read', 'sftp_write', 'sftp_chmod'], enabled: c.sftpTransfer, riskTier: 'high', manualOnly: true },
      { key: 'apiConnectors', toolNames: ['doc_fetch', 'connector_register', 'connector_http_call', 'connector_save_skill'], enabled: c.apiConnectors, riskTier: 'manual-only', manualOnly: true },
      { key: 'subscriptionRead', toolNames: ['sub_overview_read', 'sub_preview_compile', 'sub_route_test'], enabled: c.subscriptionRead ?? true, riskTier: 'read-only', manualOnly: true },
      { key: 'subscriptionManage', toolNames: ['sub_source_manage', 'sub_node_manage', 'sub_routing_save', 'sub_profile_publish'], enabled: c.subscriptionManage ?? true, riskTier: 'high', manualOnly: true },
    ];
  },

  async listSessions(filter: {
    category?: string;
    query?: string;
    includeArchived?: boolean;
    onlyArchived?: boolean;
  } = {}): Promise<AgentSession[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<AgentSession[] | null>('AgentService.ListSessions', filter, [filter])) ?? []
      );
    }
    const cat = filter.category && filter.category !== 'all' ? filter.category : '';
    const q = (filter.query ?? '').trim().toLowerCase();
    const activeBySession = new Map<string, string>();
    for (const [rid, meta] of standalone.activeRunMeta.entries()) {
      if (standalone.activeRuns.has(rid)) {
        activeBySession.set(meta.sessionId, rid);
      }
    }
    return standalone.agentSessions
      .filter((s) => {
        if (filter.onlyArchived && !s.archived) return false;
        if (!filter.onlyArchived && !filter.includeArchived && s.archived) return false;
        if (cat && s.category !== cat) return false;
        if (q) {
          const msgs = standalone.agentMessages.get(s.id) ?? [];
          const hitTitle = s.title.toLowerCase().includes(q);
          const hitBody = msgs.some((m) => m.plainText.toLowerCase().includes(q));
          if (!hitTitle && !hitBody) return false;
        }
        return true;
      })
      .map((s) => {
        const activeRunId = activeBySession.get(s.id);
        return activeRunId ? { ...s, activeRunId } : { ...s, activeRunId: undefined };
      })
      .sort((a, b) => Number(b.pinned) - Number(a.pinned) || b.updatedAt.localeCompare(a.updatedAt));
  },

  async createSession(input: {
    title: string;
    category?: AgentSessionCategory;
    hostIds?: string[];
  }): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>('AgentService.CreateSession', input, [input]);
    }
    const now = new Date().toISOString();
    const sess: AgentSession = {
      id: `sess-${Date.now().toString(36)}`,
      title: scrubStandalone(input.title || 'New Agent Session'),
      category: input.category ?? 'manual',
      pinned: false,
      archived: false,
      unread: false,
      hostIds: input.hostIds ?? [],
      messageCount: 0,
      createdAt: now,
      updatedAt: now,
    };
    standalone.agentSessions = [sess, ...standalone.agentSessions];
    standalone.agentMessages.set(sess.id, []);
    emitStandalone('agent:session', { action: 'created', session: sess });
    return sess;
  },

  async openOrResumeSetupSession(input: OpenSetupSessionInput): Promise<OpenSetupSessionResult> {
    const normalizedMode = input.mode === 'deploy' ? 'setup' : input.mode || 'setup';
    const payload: OpenSetupSessionInput = {
      targetKind: input.targetKind,
      targetId: input.targetId,
      mode: normalizedMode,
      locale: input.locale || standalone.settings.ui.locale || 'zh-CN',
    };
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<OpenSetupSessionResult>(
        'AgentService.OpenOrResumeSetupSession',
        payload,
        [payload],
      );
    }

    const setupKey = `setup:${payload.targetKind}:${payload.targetId}`;
    const inbox = buildStandaloneSetupInbox();
    const item =
      payload.targetKind === 'connector'
        ? inbox.items.find((it) => it.id === payload.targetId)
        : undefined;
    const isZh = (payload.locale || 'zh-CN').toLowerCase().startsWith('zh');
    const displayName =
      payload.targetKind === 'probe_panel'
        ? isZh
          ? '探针监控面板'
          : 'Probe Monitor Panel'
        : item
          ? isZh
            ? item.name || item.nameEn || item.id
            : item.nameEn || item.name || item.id
          : payload.targetId;
    const title = isZh ? `[配置] ${displayName}` : `[Setup] ${displayName}`;
    const now = new Date().toISOString();

    const makeCardMsg = (sessionId: string, seq: number): UIMessage => {
      const greeting =
        payload.targetKind === 'probe_panel'
          ? isZh
            ? `已打开「${displayName}」配置会话，下方可直接选择符合选机护栏的部署位置或继续追问。`
            : `Opened "${displayName}" setup session. Pick an eligible deploy target below or ask anything in chat.`
          : isZh
            ? `已打开「${displayName}」配置会话，按下方步骤粘贴密钥即可本地加密验通，也可直接在此追问。`
            : `Opened "${displayName}" setup session. Follow the steps below to verify your key locally or ask questions here.`;
      const callId = `tc-setup-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
      const parts: UIMessagePart[] = [
        { type: 'text', text: greeting },
        {
          type: 'tool-result',
          toolCallId: callId,
          toolName: 'setup_wizard_card',
          status: 'ok',
          readOnly: true,
          result: {
            targetKind: payload.targetKind,
            targetId: payload.targetId,
            mode: normalizedMode,
            status: 'active',
            ...(item ? { item } : {}),
            probePanel: inbox.probePanel,
          },
        },
      ];
      return {
        id: `msg-setup-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
        sessionId,
        seq,
        role: 'assistant',
        parts,
        plainText: greeting,
        createdAt: now,
      };
    };

    const existing = standalone.agentSessions.find(
      (s) => !s.archived && s.category === 'setup' && s.setupKey === setupKey,
    );

    if (existing) {
      const msgs = standalone.agentMessages.get(existing.id) ?? [];
      let latestActiveMatches = false;
      for (let i = msgs.length - 1; i >= 0; i -= 1) {
        const cardPart = msgs[i].parts.find(
          (p) => p.type === 'tool-result' && p.toolName === 'setup_wizard_card',
        );
        if (cardPart && cardPart.result && typeof cardPart.result === 'object') {
          const r = cardPart.result as Record<string, unknown>;
          const isCompleted = r.status === 'completed' || Boolean(r.completed);
          if (
            !isCompleted &&
            r.targetKind === payload.targetKind &&
            r.targetId === payload.targetId &&
            (r.mode || 'setup') === normalizedMode
          ) {
            latestActiveMatches = true;
          }
          break;
        }
      }
      if (!latestActiveMatches) {
        const updatedPrevMsgs = msgs.map((m) => {
          if (m.role !== 'assistant') return m;
          let changed = false;
          const nextParts = m.parts.map((p) => {
            if (
              p.type === 'tool-result' &&
              p.toolName === 'setup_wizard_card' &&
              p.result &&
              typeof p.result === 'object'
            ) {
              const r = p.result as Record<string, unknown>;
              if (r.status === 'active') {
                changed = true;
                return { ...p, result: { ...r, status: 'superseded' } };
              }
            }
            return p;
          });
          return changed ? { ...m, parts: nextParts } : m;
        });
        const nextMsgs = [...updatedPrevMsgs, makeCardMsg(existing.id, updatedPrevMsgs.length + 1)];
        standalone.agentMessages.set(existing.id, nextMsgs);
        existing.messageCount = nextMsgs.length;
        existing.updatedAt = now;
        emitStandalone('agent:session_updated', {
          sessionId: existing.id,
          title: existing.title,
          updatedAt: now,
          source: 'agent',
        } satisfies AgentSessionUpdatedPayload);
      }
      const detail = await AgentApi.getSession(existing.id);
      return {
        sessionId: existing.id,
        created: false,
        resumed: true,
        setupKey,
        session: detail,
      };
    }

    const sess: AgentSession = {
      id: `sess-setup-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`,
      title,
      category: 'setup',
      setupKey,
      pinned: false,
      archived: false,
      unread: false,
      hostIds: [],
      messageCount: 1,
      createdAt: now,
      updatedAt: now,
    };
    const initMsg = makeCardMsg(sess.id, 1);
    standalone.agentSessions = [sess, ...standalone.agentSessions];
    standalone.agentMessages.set(sess.id, [initMsg]);
    emitStandalone('agent:session', { action: 'created', session: sess });
    const detail = await AgentApi.getSession(sess.id);
    return {
      sessionId: sess.id,
      created: true,
      resumed: false,
      setupKey,
      session: detail,
    };
  },

  async getSession(sessionId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>('AgentService.GetSession', { sessionId }, [sessionId]);
    }
    const sess = standalone.agentSessions.find((s) => s.id === sessionId);
    if (!sess) throw new Error(`Session not found: ${sessionId}`);
    const msgs = standalone.agentMessages.get(sessionId) ?? [];
    let activeRunId = '';
    for (const [rid, meta] of standalone.activeRunMeta.entries()) {
      if (meta.sessionId === sessionId && standalone.activeRuns.has(rid)) {
        activeRunId = rid;
        break;
      }
    }
    return {
      session: {
        ...sess,
        messageCount: msgs.length,
        ...(activeRunId ? { activeRunId } : {}),
      },
      messages: msgs.map((m) => ({ ...m, parts: [...m.parts] })),
      ...(activeRunId ? { activeRunId } : {}),
    };
  },

  async updateSession(input: {
    sessionId: string;
    title?: string;
    pinned?: boolean;
    archived?: boolean;
    unread?: boolean;
  }): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>('AgentService.UpdateSession', input, [input]);
    }
    const idx = standalone.agentSessions.findIndex((s) => s.id === input.sessionId);
    if (idx < 0) throw new Error(`Session not found: ${input.sessionId}`);
    const cur = standalone.agentSessions[idx];
    const next: AgentSession = {
      ...cur,
      title: input.title !== undefined ? scrubStandalone(input.title) : cur.title,
      pinned: input.pinned !== undefined ? input.pinned : cur.pinned,
      archived: input.archived !== undefined ? input.archived : cur.archived,
      unread: input.unread !== undefined ? input.unread : cur.unread,
      updatedAt: new Date().toISOString(),
    };
    standalone.agentSessions[idx] = next;
    emitStandalone('agent:session', { action: 'updated', session: next });
    return next;
  },

  async renameSession(sessionId: string, title: string): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>(
        'AgentService.RenameSession',
        { sessionId, title },
        [sessionId, title],
      );
    }
    const cleaned = title
      .replace(/[\r\n\t\x00-\x1f\x7f]+/g, ' ')
      .replace(/\s+/g, ' ')
      .trim();
    if (!cleaned) {
      throw new Error('Session title cannot be empty');
    }
    const clamped = Array.from(cleaned).slice(0, 80).join('');
    const idx = standalone.agentSessions.findIndex((s) => s.id === sessionId);
    if (idx < 0) throw new Error(`Session not found: ${sessionId}`);
    const cur = standalone.agentSessions[idx];
    const next: AgentSession = {
      ...cur,
      title: scrubStandalone(clamped),
      updatedAt: new Date().toISOString(),
    };
    standalone.agentSessions[idx] = next;
    emitStandalone('agent:session_updated', {
      sessionId: next.id,
      title: next.title,
      updatedAt: next.updatedAt,
      source: 'user',
    } satisfies AgentSessionUpdatedPayload);
    emitStandalone('agent:session', { action: 'updated', session: next });
    return next;
  },

  async deleteSession(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.DeleteSession', { sessionId }, [sessionId]);
      return;
    }
    standalone.agentSessions = standalone.agentSessions.filter((s) => s.id !== sessionId);
    standalone.agentMessages.delete(sessionId);
    emitStandalone('agent:session', { action: 'deleted', sessionId });
  },

  async forkSession(sessionId: string, messageId: string, newTitle = ''): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>(
        'AgentService.ForkSession',
        { sessionId, messageId, newTitle },
        [sessionId, messageId, newTitle],
      );
    }
    const src = await AgentApi.getSession(sessionId);
    const idx = src.messages.findIndex((m) => m.id === messageId);
    const sliced = idx >= 0 ? src.messages.slice(0, idx + 1) : src.messages;
    const now = new Date().toISOString();
    const forked: AgentSession = {
      ...src.session,
      id: `sess-fork-${Date.now().toString(36)}`,
      title: newTitle || `${src.session.title} (Fork)`,
      parentSessionId: src.session.id,
      forkMessageId: messageId,
      pinned: false,
      messageCount: sliced.length,
      createdAt: now,
      updatedAt: now,
    };
    standalone.agentSessions = [forked, ...standalone.agentSessions];
    standalone.agentMessages.set(
      forked.id,
      sliced.map((m, i) => ({ ...m, id: `msg-fork-${i}-${Date.now()}`, sessionId: forked.id })),
    );
    emitStandalone('agent:session', { action: 'forked', session: forked });
    return AgentApi.getSession(forked.id);
  },

  async rewindSession(sessionId: string, fromMessageId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>(
        'AgentService.RewindSession',
        { sessionId, fromMessageId },
        [sessionId, fromMessageId],
      );
    }
    const detail = await AgentApi.getSession(sessionId);
    const msgs = detail.messages;
    const idx = msgs.findIndex((m) => m.id === fromMessageId);
    if (idx < 0) {
      throw new Error(`message not found: ${fromMessageId}`);
    }
    const kept = msgs.slice(0, idx);
    const now = new Date().toISOString();
    standalone.agentMessages.set(sessionId, kept);
    const sIdx = standalone.agentSessions.findIndex((s) => s.id === sessionId);
    if (sIdx >= 0) {
      standalone.agentSessions[sIdx] = {
        ...standalone.agentSessions[sIdx],
        messageCount: kept.length,
        updatedAt: now,
        compactedSummary: kept.length === 0 ? '' : standalone.agentSessions[sIdx].compactedSummary,
      };
    }
    emitStandalone('agent:session', { action: 'rewound', sessionId });
    return AgentApi.getSession(sessionId);
  },

  async compactSession(sessionId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>('AgentService.CompactSession', { sessionId }, [sessionId]);
    }
    const detail = await AgentApi.getSession(sessionId);
    const msgs = detail.messages;
    const kept = msgs.slice(-4);
    const summary = `Compacted ${Math.max(0, msgs.length - kept.length)} older messages.`;
    const idx = standalone.agentSessions.findIndex((s) => s.id === sessionId);
    if (idx >= 0) {
      standalone.agentSessions[idx] = {
        ...standalone.agentSessions[idx],
        compactedSummary: summary,
        messageCount: kept.length,
      };
    }
    standalone.agentMessages.set(sessionId, kept);
    return AgentApi.getSession(sessionId);
  },

  async exportSession(sessionId: string, format: 'md' | 'json'): Promise<AgentExportResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentExportResult>('AgentService.ExportSession', { sessionId, format }, [
        sessionId,
        format,
      ]);
    }
    const detail = await AgentApi.getSession(sessionId);
    if (format === 'json') {
      return {
        sessionId,
        format: 'json',
        filename: `routehelm-session-${sessionId}.json`,
        content: scrubStandalone(JSON.stringify(detail, null, 2)),
      };
    }
    const lines = [`# ${detail.session.title}`, '', `- Category: ${detail.session.category}`, ''];
    for (const m of detail.messages) {
      lines.push(`## ${m.role.toUpperCase()}`, '', scrubStandalone(m.plainText), '');
    }
    return {
      sessionId,
      format: 'md',
      filename: `routehelm-session-${sessionId}.md`,
      content: scrubStandalone(lines.join('\n')),
    };
  },

  async markSessionRead(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.MarkSessionRead', { sessionId }, [sessionId]);
      return;
    }
    const s = standalone.agentSessions.find((item) => item.id === sessionId);
    if (s) s.unread = false;
  },

  async unreadCronCount(): Promise<number> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<number>('AgentService.UnreadCronCount', {}, []);
    }
    return standalone.agentSessions.filter((s) => s.category === 'cron_report' && s.unread && !s.archived).length;
  },

  async listPendingHitl(): Promise<AgentHITLState[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<AgentHITLState[] | null>('AgentService.ListPendingHITL', {}, [])) ?? [];
    }
    return Array.from(standalone.agentHitl.values()).filter((h) => h.status === 'pending');
  },

  async sendMessage(input: SendMessageInput): Promise<SendMessageAck> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SendMessageAck>('AgentService.SendMessage', input, [input]);
    }
    const airlock = previewPromptAirlockStandalone(input.prompt.trim(), {
      promoteSuspicious: Boolean(input.sealSuspicious),
    });
    const highHits = airlock.hits.filter((h) => h.confidence === 'high');
    const prompt = scrubStandalone(airlock.hasSecrets ? airlock.displayText : input.prompt.trim());
    const hostIds = Array.from(
      new Set([
        ...(input.hostIds ?? []),
        ...(input.contextRefs ?? []).map((r) => r.hostId).filter((v): v is string => Boolean(v)),
      ]),
    );
    let sessId = input.sessionId ?? '';
    if (!sessId) {
      const created = await AgentApi.createSession({
        title: prompt.slice(0, 42) || 'Agent Session',
        category: input.category ?? (hostIds.length > 1 ? 'multihost' : 'manual'),
        hostIds,
      });
      sessId = created.id;
    }

    if (input.interrupt) {
      for (const [prevRunId, meta] of Array.from(standalone.activeRunMeta.entries())) {
        if (meta.sessionId !== sessId) continue;
        if (meta.timer !== null) clearTimeout(meta.timer);
        standalone.activeRuns.delete(prevRunId);
        standalone.activeRunMeta.delete(prevRunId);
        emitStandalone('agent:stream', {
          sessionId: sessId,
          runId: prevRunId,
          messageId: meta.messageId,
          eventType: 'aborted',
          stopReason: 'aborted',
        });
      }
    }

    const existing = standalone.agentMessages.get(sessId) ?? [];
    const retryTargetIdx = input.retryFromMessageId
      ? existing.findIndex((m) => m.id === input.retryFromMessageId && m.role === 'assistant')
      : -1;
    const uniqueSuffix = Math.random().toString(36).slice(2, 6);
    const userMsg: UIMessage = {
      id: `msg-u-${Date.now().toString(36)}-${uniqueSuffix}`,
      sessionId: sessId,
      seq: existing.length + 1,
      role: 'user',
      parts: [
        {
          type: 'text',
          text: prompt,
          ...(highHits.length > 0 ? { airlockHits: highHits } : {}),
        },
      ],
      plainText: prompt,
      contextRefs: input.contextRefs,
      createdAt: new Date().toISOString(),
    };
    const runId = `run-${Date.now().toString(36)}-${uniqueSuffix}`;
    const assistantId =
      retryTargetIdx >= 0
        ? existing[retryTargetIdx].id
        : `msg-a-${Date.now().toString(36)}-${uniqueSuffix}`;
    const modelId = input.modelId || standalone.settings.agent.routing.primary;
    const providerId = input.providerId || standalone.settings.agent.routing.primary;

    const assistantParts: UIMessagePart[] = [
      {
        type: 'tool-call',
        toolCallId: 'tc-read-1',
        toolName: 'vps.facts.read',
        args: { hostId: hostIds[0] || 'jp-tokyo-01' },
        status: 'ok',
        durationMs: 210,
        readOnly: true,
      },
      {
        type: 'tool-result',
        toolCallId: 'tc-read-1',
        toolName: 'vps.facts.read',
        result: { hostId: hostIds[0] || 'jp-tokyo-01', rttMs: 38, zeroWrite: true },
        durationMs: 210,
        readOnly: true,
      },
    ];

    const lower = prompt.toLowerCase();
    const isSlashInit = lower === '/init' || lower.startsWith('/init ');
    const wantsMutate =
      !isSlashInit &&
      (lower.includes('restart') ||
        lower.includes('sing-box') ||
        lower.includes('canary') ||
        lower.includes('重启') ||
        hostIds.length > 1);

    if (isSlashInit) {
      const initInbox = buildStandaloneSetupInbox();
      assistantParts.length = 0;
      assistantParts.push({
        type: 'tool-result',
        toolCallId: `tc-init-${Date.now().toString(36)}`,
        toolName: 'system_init_check',
        status: 'ok',
        durationMs: 12,
        readOnly: true,
        result: initInbox,
      });
      assistantParts.push({
        type: 'text',
        text: initInbox.llmReady
          ? `已完成只读配置体检（待处理 ${initInbox.pendingCount} 项），可直接点击下方清单卡片在右侧打开专用配置向导。`
          : '尚未配置 AI 模型 API（前置条件）。请先前往「设置 -> AI 助手」配置模型 API Key。',
      });
    } else if (wantsMutate) {
      const targets = hostIds.length > 0 ? hostIds : ['jp-tokyo-01'];
      const matrix: MultiHostHostStatus[] = targets.map((hid) => ({
        hostId: hid,
        hostName: standalone.hosts.find((h) => h.id === hid)?.name ?? hid,
        status: 'pending',
        exitCode: 0,
        durationMs: 0,
      }));
      const approvalId = `hitl-${Date.now().toString(36)}`;
      const kind = targets.length > 1 ? 'workflow_multihost' : 'ssh_exec';
      const cmd = 'systemctl restart sing-box';
      const hitlState: AgentHITLState = {
        approvalId,
        runId,
        sessionId: sessId,
        kind,
        status: 'pending',
        summary: `${kind === 'workflow_multihost' ? 'Multi-host canary' : 'SSH exec'}: ${cmd}`,
        command: cmd,
        hostIds: targets,
        mode: targets.length > 1 ? 'canary' : 'serial',
        failPolicy: 'stop_on_error',
        matrix,
      };
      standalone.agentHitl.set(approvalId, hitlState);
      assistantParts.push({
        type: 'approval-request',
        approvalId,
        approvalKind: kind,
        summary: hitlState.summary,
        risk: 'high',
        approvalStatus: 'pending',
        command: cmd,
        hostIds: targets,
        mode: hitlState.mode,
        failPolicy: hitlState.failPolicy,
        matrix,
      });
    } else {
      assistantParts.push({
        type: 'text',
        text: `Analyzed ${hostIds.length || 1} host context(s) safely in read-only mode.`,
      });
    }

    const assistantMsg: UIMessage = {
      id: assistantId,
      sessionId: sessId,
      seq: retryTargetIdx >= 0 ? existing[retryTargetIdx].seq : existing.length + 2,
      role: 'assistant',
      parts: assistantParts,
      plainText: assistantParts.find((p) => p.type === 'text')?.text ?? 'Awaiting confirmation.',
      providerId,
      modelId,
      latencyMs: 320,
      createdAt: new Date().toISOString(),
    };

    if (retryTargetIdx >= 0) {
      const nextList = [...existing];
      nextList[retryTargetIdx] = assistantMsg;
      standalone.agentMessages.set(sessId, nextList);
    } else {
      standalone.agentMessages.set(sessId, [...existing, userMsg, assistantMsg]);
    }
    const sessObj = standalone.agentSessions.find((s) => s.id === sessId);
    if (sessObj) {
      sessObj.messageCount = (standalone.agentMessages.get(sessId) ?? []).length;
      sessObj.updatedAt = new Date().toISOString();
    }

    standalone.activeRuns.add(runId);
    emitStandalone('agent:stream', {
      sessionId: sessId,
      runId,
      messageId: assistantId,
      eventType: 'start',
      providerId,
      modelId,
    });
    const timer = setTimeout(() => {
      if (!standalone.activeRuns.has(runId)) return;
      standalone.activeRuns.delete(runId);
      standalone.activeRunMeta.delete(runId);
      for (const p of assistantParts) {
        emitStandalone('agent:stream', {
          sessionId: sessId,
          runId,
          messageId: assistantId,
          eventType: 'part',
          part: p,
        });
      }
      emitStandalone('agent:stream', {
        sessionId: sessId,
        runId,
        messageId: assistantId,
        eventType: 'finish',
        providerId,
        modelId,
        latencyMs: 320,
        stopReason: wantsMutate ? 'waiting_hitl' : 'stop',
        truncated: false,
      });
    }, 10);
    standalone.activeRunMeta.set(runId, { sessionId: sessId, messageId: assistantId, timer });

    return { sessionId: sessId, runId, messageId: userMsg.id };
  },

  async stopRun(runId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.StopRun', { runId }, [runId]);
      return;
    }
    const meta = standalone.activeRunMeta.get(runId);
    if (meta?.timer !== null && meta?.timer !== undefined) {
      clearTimeout(meta.timer);
    }
    standalone.activeRuns.delete(runId);
    standalone.activeRunMeta.delete(runId);
    if (meta) {
      emitStandalone('agent:stream', {
        sessionId: meta.sessionId,
        runId,
        messageId: meta.messageId,
        eventType: 'aborted',
        stopReason: 'aborted',
      });
    }
  },

  async approveHitl(
    approvalId: string,
    editedCommand = '',
    mode: MultiHostExecMode | '' = '',
    failPolicy: MultiHostFailPolicy | '' = '',
  ): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>(
        'AgentService.ApproveHITL',
        { approvalId, editedCommand, mode, failPolicy },
        [approvalId, editedCommand, mode, failPolicy],
      );
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    if (editedCommand && !editedCommand.trim()) {
      throw new Error('Command cannot be empty');
    }
    const nextMatrix = (cur.matrix ?? []).map((row, idx) => {
      if (cur.mode === 'canary' && !cur.canaryPending && (cur.matrix?.length ?? 0) > 1) {
        return idx === 0
          ? { ...row, status: 'pass' as const, exitCode: 0, durationMs: 140, logExcerpt: 'sing-box check passed' }
          : { ...row, status: 'waiting_confirm' as const };
      }
      return { ...row, status: 'pass' as const, exitCode: 0, durationMs: 140, logExcerpt: 'ok' };
    });
    const canaryPending =
      cur.mode === 'canary' && !cur.canaryPending && (cur.matrix?.length ?? 0) > 1;
    const next: AgentHITLState = {
      ...cur,
      editedCommand: editedCommand.trim() || cur.editedCommand,
      mode: mode || cur.mode,
      failPolicy: failPolicy || cur.failPolicy,
      status: canaryPending ? 'pending' : 'completed',
      canaryPending,
      matrix: nextMatrix,
    };
    standalone.agentHitl.set(approvalId, next);
    syncStandaloneApprovalPart(cur.sessionId, next);
    emitStandalone('agent:hitl', next);
    return next;
  },

  async rejectHitl(approvalId: string, reason = 'rejected'): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>('AgentService.RejectHITL', { approvalId, reason }, [
        approvalId,
        reason,
      ]);
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    const next: AgentHITLState = { ...cur, status: 'rejected' };
    standalone.agentHitl.set(approvalId, next);
    syncStandaloneApprovalPart(cur.sessionId, next);
    emitStandalone('agent:hitl', next);
    return next;
  },

  async approveHitlWithScope(
    approvalId: string,
    editedCommand = '',
    grantSessionHost = false,
  ): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>(
        'AgentService.ApproveHITLWithScope',
        { approvalId, editedCommand, grantSessionHost },
        [approvalId, editedCommand, grantSessionHost],
      );
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    if (editedCommand && !editedCommand.trim()) {
      throw new Error('Command cannot be empty');
    }
    // L2 safeguards can never grant session-scoped bypass even in standalone mode.
    const effectiveGrant = Boolean(
      grantSessionHost && cur.riskTier === 'L1' && cur.canGrantSessionHost,
    );
    const next = await AgentApi.approveHitl(approvalId, editedCommand);
    if (effectiveGrant) {
      LogsApi.publishLocal(
        'agent_audit',
        'info',
        'agent.hitl',
        `Session L1 grant enabled for host=${cur.hostIds?.[0] || 'single'}`,
      );
    }
    return next;
  },

  async approveHitlBatch(
    approvalIds: string[],
    grantSessionHost = false,
  ): Promise<AgentHITLState[]> {
    const ids = approvalIds.map((id) => id.trim()).filter(Boolean);
    if (ids.length === 0) return [];
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<AgentHITLState[] | null>(
          'AgentService.ApproveHITLBatch',
          { approvalIds: ids, grantSessionHost },
          [ids, grantSessionHost],
        )) ?? []
      );
    }
    const results: AgentHITLState[] = [];
    for (const id of ids) {
      const res = await AgentApi.approveHitlWithScope(id, '', grantSessionHost);
      results.push(res);
    }
    return results;
  },

  async rejectHitlBatch(
    approvalIds: string[],
    reason = 'rejected',
  ): Promise<AgentHITLState[]> {
    const ids = approvalIds.map((id) => id.trim()).filter(Boolean);
    if (ids.length === 0) return [];
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<AgentHITLState[] | null>(
          'AgentService.RejectHITLBatch',
          { approvalIds: ids, reason },
          [ids, reason],
        )) ?? []
      );
    }
    const results: AgentHITLState[] = [];
    for (const id of ids) {
      const res = await AgentApi.rejectHitl(id, reason);
      results.push(res);
    }
    return results;
  },

  async retryMultiHost(approvalId: string, hostId: string): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>(
        'AgentService.RetryMultiHost',
        { approvalId, hostId },
        [approvalId, hostId],
      );
    }
    const cur = standalone.agentHitl.get(approvalId);
    if (!cur) throw new Error(`HITL approval not found: ${approvalId}`);
    const nextMatrix = (cur.matrix ?? []).map((row) =>
      row.hostId === hostId ? { ...row, status: 'pass' as const, exitCode: 0, error: '' } : row,
    );
    const next: AgentHITLState = { ...cur, matrix: nextMatrix };
    standalone.agentHitl.set(approvalId, next);
    syncStandaloneApprovalPart(cur.sessionId, next);
    emitStandalone('agent:hitl', next);
    return next;
  },

  async listPendingSecretPrompts(): Promise<SecretPromptState[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<SecretPromptState[] | null>('AgentService.ListPendingSecretPrompts', {}, [])) ?? []
      );
    }
    return Array.from(standalone.agentSecretPrompts.values()).filter(
      (p) => p.status === 'awaiting_secret_input',
    );
  },

  async resolveSecretInput(
    sessionId: string,
    requestId: string,
    payload: ResolveSecretInputPayload,
  ): Promise<SecretPromptState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SecretPromptState>(
        'AgentService.ResolveSecretInput',
        { sessionId, requestId, payload },
        [sessionId, requestId, payload],
      );
    }
    const cur = standalone.agentSecretPrompts.get(requestId);
    const base: SecretPromptState = cur ?? {
      requestId,
      runId: `run-${Date.now().toString(36)}`,
      sessionId,
      kind: 'generic_secret',
      status: 'awaiting_secret_input',
      label: payload.label || 'Secret',
      vaultPrefix: 'vault://secret/',
      allowExisting: true,
    };

    if (payload.action === 'cancel') {
      const cancelled: SecretPromptState = { ...base, status: 'cancelled' };
      standalone.agentSecretPrompts.set(requestId, cancelled);
      syncStandaloneSecretPromptPart(base.sessionId, cancelled);
      emitStandalone('agent:secret_prompt', cancelled);
      return cancelled;
    }

    let vaultRef = payload.existingRef?.trim() || '';
    let hostId = base.hostId || base.hostDraft?.hostId;

    if (base.kind === 'host_create') {
      const draft = { ...(base.hostDraft ?? {}), ...(payload.hostDraft ?? {}) };
      const res = await HostsApi.create({
        name: draft.name || draft.host || 'New Host',
        host: draft.host || '',
        port: draft.port || 22,
        username: draft.username || 'root',
        authKind: payload.credMode === 'existing' ? undefined : payload.credMode || 'ssh_password',
        secret: payload.credMode === 'existing' ? undefined : payload.secret,
        passphrase: payload.credMode === 'ssh_private_key' ? payload.passphrase : undefined,
        credRef: payload.credMode === 'existing' ? vaultRef : undefined,
        role: draft.role || 'direct',
        tags: draft.tags,
        provider: draft.provider,
        region: draft.region,
        expireDate: draft.expireDate,
        monthlyBwGb: draft.monthlyBwGb,
        networkMode: draft.networkMode,
        portRange: draft.portRange,
        internalIp: draft.internalIp,
        notes: draft.notes,
      });
      vaultRef = res.host.credRef;
      hostId = res.host.id;
    } else if (base.kind === 'host_credential_update' && hostId) {
      const existing = standalone.hosts.find((h) => h.id === hostId);
      if (!existing) throw new Error(`Host not found: ${hostId}`);
      const updated = await HostsApi.update({
        id: existing.id,
        name: existing.name,
        host: existing.host,
        port: existing.port,
        username: existing.username,
        credMode:
          payload.credMode === 'existing'
            ? 'existing'
            : payload.credMode === 'ssh_private_key'
              ? 'ssh_private_key'
              : 'ssh_password',
        secret: payload.secret,
        passphrase: payload.passphrase,
        credRef: vaultRef || undefined,
      });
      vaultRef = updated.credRef;
    } else if (base.kind === 'connector_secret') {
      const cd = base.connectorDraft;
      if (!vaultRef) {
        const meta = await VaultApi.create({
          scope: 'connector',
          label: `${cd?.name || base.label || 'API Connector'} Key`,
          kind: 'api_key',
          secret: payload.secret || '',
        });
        vaultRef = meta.ref;
      }
      if (cd?.name && cd?.baseUrl && cd.allowedHosts?.length) {
        await ConnectorsApi.upsert({
          id: cd.connectorId,
          name: cd.name,
          baseUrl: cd.baseUrl,
          allowedHosts: cd.allowedHosts,
          authType: cd.authType || 'bearer',
          authDescription: cd.authDescription,
          defaultHeaders: cd.defaultHeaders,
          secretMode: 'existing',
          secretRef: vaultRef,
          secretPaths: cd.secretPaths,
          enabled: true,
          notes: cd.notes,
        });
      }
    } else if (!vaultRef) {
      const scope = base.vaultPrefix.replace(/^vault:\/\//, '').replace(/\/$/, '') || 'secret';
      const meta = await VaultApi.create({
        scope,
        label: payload.label || base.label || 'Agent Secret',
        kind: base.kind === 'api_key' ? 'llm_api_key' : base.kind,
        secret: payload.secret || '',
        passphrase: payload.passphrase,
      });
      vaultRef = meta.ref;
    }

    const completed: SecretPromptState = {
      ...base,
      status: 'completed',
      vaultRef,
      hostId,
    };
    standalone.agentSecretPrompts.set(requestId, completed);
    syncStandaloneSecretPromptPart(base.sessionId, completed);
    emitStandalone('agent:secret_prompt', completed);
    return completed;
  },
};
