import type * as React from 'react';
import type {
  AgentContextRef,
  AgentContextSeed,
  AgentHITLState,
  AgentStreamEvent,
  AirlockHit,
  UIMessage,
  UIMessagePart,
} from '@/lib/agent-types';
import { previewPromptAirlockStandalone } from '@/lib/airlock-preview';
import type { AgentApi } from '@/lib/bridge/agent';
import type { CredentialMeta, HostRecord } from '@/lib/bridge/types';
import { NEW_CHAT_QUEUE_KEY } from './agentSessionStore';
import type { HITLApprovalCard, Settings } from '@/lib/settings-schema';
import type { HitlRiskTier } from './HitlApprovalCard';

export interface AgentUiNavDirective {
  route?: 'hosts' | 'workflows' | 'subscriptions' | 'settings' | string;
  tab?: string;
  hostId?: string;
  workflowId?: string;
  nodeId?: string;
}

export interface AgentDrawerProps {
  open: boolean;
  mode?: 'drawer' | 'workspace';
  settings: Settings;
  locale: string;
  credentials?: CredentialMeta[];
  focusedHostId?: string;
  sidebarHost?: HostRecord | null;
  hideDesktopNewChat?: boolean;
  hideDesktopHistoryToggle?: boolean;
  mobileHeaderLeft?: React.ReactNode;
  desktopHeaderLeft?: React.ReactNode;
  activeWorkflow?: { id: string; name: string } | null;
  activeFlow?: { slug: string; name: string } | null;
  contextSeed?: AgentContextSeed | null;
  legacyPromptSeed?: string;
  sharedSessionId?: string;
  sharedSessionSyncNonce?: number;
  initialDraft?: string;
  sharedContextRefs?: AgentContextRef[];
  externalFocusTick?: number;
  hostsRefreshTick?: number;
  drawerWidthPx?: number;
  onResizeDrawerWidth?: (widthPx: number) => void;
  onResetDrawerWidth?: () => void;
  onClose: () => void;
  onNewChat?: () => void;
  onClearSidebarHost?: () => void;
  onExpandToWorkspace?: () => void;
  onOpenAgentSettings: () => void;
  onJumpToHost?: (hostId: string) => boolean | void;
  onOpenSubscriptions?: () => void;
  onOpenProxy?: () => void;
  onJumpToWorkflow?: (workflowId: string, nodeId?: string) => boolean | void | Promise<boolean | void>;
  onJumpToFlow?: (slug: string, stepId?: string) => boolean | void | Promise<boolean | void>;
  onOpenWorkflowRun?: (workflowId: string, runId: string) => void;
  onOpenFlowRun?: (slug: string, runId: string) => void;
  onUiNav?: (directive: AgentUiNavDirective) => void;
  onUnreadCronChange?: (count: number) => void;
  onSettingsHitlRequired?: (card: HITLApprovalCard) => void;
  onActiveSessionChange?: (sessionId: string) => void;
  onDraftChange?: (draft: string) => void;
  onContextRefsChange?: (refs: AgentContextRef[]) => void;
  onConsumeSeed?: (nonce: number) => void;
  onHostsLoaded?: (hosts: HostRecord[]) => void;
}

export const MAGPIE_PROBE_TTL_MS = 15_000;
export { NEW_CHAT_QUEUE_KEY };

export const AGENT_DRAWER_SUBSCRIBE_EVENTS = [
  'agent:stream',
  'agent:hitl',
  'agent:secret_prompt',
  'vault:updated',
  'vps:updated',
  'flow:updated',
  'agent:session',
  'agent:session_updated',
  'agent:providers',
  'sse:reconnected',
] as const;

export interface ForkConfirmTarget {
  sessionId: string;
  messageId: string;
  preview: string;
}

export type ExtendedHitlPart = UIMessagePart & {
  riskTier?: HitlRiskTier;
  riskReason?: string;
  canGrantSessionHost?: boolean;
};

export type AgentApiWithScope = typeof AgentApi & {
  approveHitlWithScope?: (
    approvalId: string,
    editedCommand?: string,
    grantSessionHost?: boolean,
  ) => Promise<AgentHITLState>;
  approveHitlBatch?: (
    approvalIds: string[],
    grantSessionHost?: boolean,
  ) => Promise<AgentHITLState[]>;
  rejectHitlBatch?: (
    approvalIds: string[],
    reason?: string,
  ) => Promise<AgentHITLState[]>;
};

export const DISTILLABLE_OPS_TOOLS = new Set([
  'ssh_exec',
  'sftp_write',
  'sftp_chmod',
  'vps_direct_nic_probe',
  'probe_hub_manage',
  'sub_profile_publish',
  'sub_source_manage',
  'sub_node_manage',
  'sub_routing_save',
  'flow_run',
  'connector_http_call',
  'vps_create_host',
  'vps_update_host_credentials',
]);

export function queueKeyForSession(sid: string): string {
  return sid || NEW_CHAT_QUEUE_KEY;
}

export function hasPendingApprovalOrSecret(msgs: UIMessage[]): boolean {
  for (let i = msgs.length - 1; i >= 0; i -= 1) {
    const m = msgs[i];
    if (m.role !== 'assistant') continue;
    for (const p of m.parts) {
      if (p.type === 'approval-request' && (p.approvalStatus === 'pending' || !p.approvalStatus)) {
        return true;
      }
      if (
        p.type === 'secret-input-request' &&
        p.secretPrompt?.status === 'awaiting_secret_input'
      ) {
        return true;
      }
    }
  }
  return false;
}

export function buildMessageSnippet(msgs: UIMessage[], idx: number): string {
  const extract = (m?: UIMessage): string => {
    if (!m) return '';
    const raw = (
      m.plainText ||
      m.parts
        .filter((p) => p.type === 'text' && p.text)
        .map((p) => p.text)
        .join(' ')
    )
      .replace(/\s+/g, ' ')
      .trim();
    return raw.length > 96 ? `${raw.slice(0, 93)}...` : raw;
  };
  const primary = extract(msgs[idx]);
  if (primary) return primary;
  for (let i = idx - 1; i >= 0; i -= 1) {
    const fallback = extract(msgs[i]);
    if (fallback) return fallback;
  }
  return '';
}

export function mergeStreamPart(existing: UIMessagePart[], incoming: UIMessagePart): UIMessagePart[] {
  if ((incoming.type === 'text' || incoming.type === 'reasoning') && existing.length > 0) {
    const last = existing[existing.length - 1];
    if (last.type === incoming.type) {
      const next = [...existing];
      next[next.length - 1] = {
        ...last,
        text: (last.text ?? '') + (incoming.text ?? ''),
      };
      return next;
    }
  }
  if (incoming.type === 'tool-result' && incoming.toolCallId) {
    const resolvedStatus: 'ok' | 'error' = incoming.status === 'error' ? 'error' : 'ok';
    let replacedResult = false;
    const next = existing.map((p) => {
      if (p.type === 'tool-call' && p.toolCallId === incoming.toolCallId) {
        return { ...p, status: resolvedStatus, durationMs: incoming.durationMs ?? p.durationMs };
      }
      if (p.type === 'tool-result' && p.toolCallId === incoming.toolCallId) {
        replacedResult = true;
        return incoming;
      }
      return p;
    });
    return replacedResult ? next : [...next, incoming];
  }
  if (incoming.type === 'secret-input-request' && incoming.secretPrompt?.requestId) {
    const reqId = incoming.secretPrompt.requestId;
    const idx = existing.findIndex(
      (p) => p.type === 'secret-input-request' && p.secretPrompt?.requestId === reqId,
    );
    if (idx >= 0) {
      const next = [...existing];
      next[idx] = {
        ...next[idx],
        secretPrompt: { ...next[idx].secretPrompt, ...incoming.secretPrompt },
      };
      return next;
    }
    return [...existing, incoming];
  }
  if (incoming.type === 'data-progress') {
    const progIdx = existing.findIndex((p) => p.type === 'data-progress');
    if (progIdx >= 0) {
      const next = [...existing];
      next[progIdx] = incoming;
      return next;
    }
    return [...existing, incoming];
  }
  return [...existing, incoming];
}

export function applyStreamEventsToMessages(
  prev: UIMessage[],
  batch: AgentStreamEvent[],
): UIMessage[] {
  let next = prev;
  let copied = false;
  const ensureCopy = () => {
    if (!copied) {
      next = [...prev];
      copied = true;
    }
  };

  for (const se of batch) {
    const part = se.part;
    if (!part) continue;
    if (!se.messageId) {
      if (part.type === 'data-progress') {
        for (let i = next.length - 1; i >= 0; i--) {
          if (next[i].role === 'assistant') {
            ensureCopy();
            next[i] = { ...next[i], parts: mergeStreamPart(next[i].parts, part) };
            break;
          }
        }
      }
      continue;
    }

    const idx = next.findIndex((m) => m.id === se.messageId);
    if (idx < 0) {
      ensureCopy();
      const nextMsg: UIMessage = {
        id: se.messageId,
        sessionId: se.sessionId,
        seq: next.length + 1,
        role: 'assistant',
        parts: [part],
        plainText: part.type === 'text' ? part.text ?? '' : '',
        providerId: se.providerId,
        modelId: se.modelId,
        createdAt: new Date().toISOString(),
      };
      next.push(nextMsg);
    } else {
      ensureCopy();
      const cur = next[idx];
      const nextParts = mergeStreamPart(cur.parts, part);
      const nextText =
        part.type === 'text' && part.text ? cur.plainText + part.text : cur.plainText;
      next[idx] = { ...cur, parts: nextParts, plainText: nextText };
    }
  }

  return next;
}

export function applyHitlStatesToMessageList(
  prev: UIMessage[],
  states: AgentHITLState[],
): UIMessage[] {
  if (states.length === 0) return prev;
  const byId = new Map(states.map((st) => [st.approvalId, st]));
  return prev.map((m) =>
    m.parts.some((p) => p.type === 'approval-request' && p.approvalId && byId.has(p.approvalId))
      ? {
          ...m,
          parts: m.parts.map((p) => {
            if (p.type !== 'approval-request' || !p.approvalId) return p;
            const next = byId.get(p.approvalId);
            if (!next) return p;
            return {
              ...p,
              approvalStatus: next.status,
              editedCommand: next.editedCommand ?? p.editedCommand,
              mode: next.mode ?? p.mode,
              failPolicy: next.failPolicy ?? p.failPolicy,
              matrix: next.matrix ?? p.matrix,
            };
          }),
        }
      : m,
  );
}

export function computeCanDistillSession(messages: UIMessage[]): boolean {
  let hasOpsOk = false;
  let lastAssistantDistilled = false;
  for (let i = 0; i < messages.length; i += 1) {
    const msg = messages[i];
    if (msg.role !== 'assistant') continue;
    let msgDistilled = false;
    for (const p of msg.parts) {
      if (
        p.type === 'tool-result' &&
        p.status !== 'error' &&
        p.toolName &&
        DISTILLABLE_OPS_TOOLS.has(p.toolName)
      ) {
        hasOpsOk = true;
      }
      if (
        p.type === 'tool-result' &&
        p.status !== 'error' &&
        (p.toolName === 'workflow_distill_from_chat' ||
          (p.toolName === 'flow_upsert' && Boolean(p.toolCallId?.startsWith('flow_distill_'))))
      ) {
        msgDistilled = true;
      }
    }
    lastAssistantDistilled = msgDistilled;
  }
  return hasOpsOk && !lastAssistantDistilled;
}

export function computePendingBatchApprovals(messages: UIMessage[]): {
  pendingBatchApprovals: ExtendedHitlPart[];
  displayMessages: UIMessage[];
} {
  let targetMsgIdx = -1;
  let pendingParts: ExtendedHitlPart[] = [];
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const m = messages[i];
    if (m.role !== 'assistant') continue;
    const pending = m.parts.filter(
      (p): p is ExtendedHitlPart =>
        p.type === 'approval-request' &&
        Boolean(p.approvalId) &&
        (p.approvalStatus === 'pending' || !p.approvalStatus),
    );
    if (pending.length >= 2) {
      targetMsgIdx = i;
      pendingParts = pending;
      break;
    }
  }
  if (targetMsgIdx < 0) {
    return { pendingBatchApprovals: [], displayMessages: messages };
  }
  const suppressedIds = new Set(pendingParts.map((p) => p.approvalId));
  const filtered = messages.map((m, idx) =>
    idx === targetMsgIdx
      ? {
          ...m,
          parts: m.parts.filter(
            (p) => !(p.type === 'approval-request' && p.approvalId && suppressedIds.has(p.approvalId)),
          ),
        }
      : m,
  );
  return { pendingBatchApprovals: pendingParts, displayMessages: filtered };
}

export function buildEffectiveSendContextRefs(
  baseRefs: AgentContextRef[],
  hasExplicitOverride: boolean,
  resolvedActiveFlow: { id: string; name: string } | null,
  focusedHostRecord: HostRecord | null,
): AgentContextRef[] {
  const effectiveRefs = [...baseRefs];
  if (
    !hasExplicitOverride &&
    resolvedActiveFlow &&
    !effectiveRefs.some(
      (r) =>
        (r.type === 'flow' || r.type === 'workflow') &&
        (r.slug === resolvedActiveFlow.id ||
          r.id === resolvedActiveFlow.id ||
          r.id === `flow:${resolvedActiveFlow.id}` ||
          r.id === `workflow:${resolvedActiveFlow.id}` ||
          r.path === resolvedActiveFlow.id),
    )
  ) {
    effectiveRefs.unshift({
      type: 'flow',
      id: `flow:${resolvedActiveFlow.id}`,
      label: `flow:${resolvedActiveFlow.id}`,
      slug: resolvedActiveFlow.id,
      path: resolvedActiveFlow.id,
    });
  }
  if (
    !hasExplicitOverride &&
    focusedHostRecord &&
    !effectiveRefs.some(
      (r) => r.hostId === focusedHostRecord.id || r.id === `host:${focusedHostRecord.id}`,
    )
  ) {
    effectiveRefs.unshift({
      type: 'host',
      id: `host:${focusedHostRecord.id}`,
      label: focusedHostRecord.name,
      hostId: focusedHostRecord.id,
    });
  }
  return effectiveRefs;
}

export function buildOptimisticUserMessage(params: {
  id: string;
  sessionId: string;
  seq: number;
  text: string;
  effectiveRefs: AgentContextRef[];
  previewDisplayText?: string;
  previewAirlockHits?: AirlockHit[];
  sealSuspicious?: boolean;
}): UIMessage {
  const { id, sessionId, seq, text, effectiveRefs, previewDisplayText, previewAirlockHits, sealSuspicious } =
    params;
  const baseForMask = previewDisplayText && previewDisplayText !== text ? previewDisplayText : text;
  const airlock = previewPromptAirlockStandalone(baseForMask, {
    promoteSuspicious: Boolean(sealSuspicious),
  });
  const localHighHits = airlock.hits.filter((h) => h.confidence === 'high');
  const seenHitKeys = new Set<string>();
  const sealedHits: AirlockHit[] = [];
  for (const h of [...(previewAirlockHits ?? []), ...localHighHits]) {
    const key = `${h.kind}:${h.hint}`;
    if (!seenHitKeys.has(key)) {
      seenHitKeys.add(key);
      sealedHits.push(h);
    }
  }
  const optimisticText = airlock.hasSecrets || baseForMask !== text ? airlock.displayText : text;
  return {
    id,
    sessionId,
    seq,
    role: 'user',
    parts: [
      {
        type: 'text',
        text: optimisticText,
        ...(sealedHits.length > 0 ? { airlockHits: sealedHits } : {}),
      },
    ],
    plainText: optimisticText,
    contextRefs: effectiveRefs.length > 0 ? effectiveRefs : undefined,
    createdAt: new Date().toISOString(),
  };
}
