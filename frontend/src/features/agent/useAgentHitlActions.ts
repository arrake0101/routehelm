import type * as React from 'react';
import { useCallback, useEffect, useState } from 'react';
import type {
  AgentHITLState,
  ChatTransport,
  ResolveSecretInputPayload,
  UIMessage,
} from '@/lib/agent-types';
import { AgentApi } from '@/lib/bridge';
import {
  applyHitlStatesToMessageList,
  type AgentApiWithScope,
} from './agentDrawerHelpers';

export interface UseAgentHitlActionsParams {
  transport: ChatTransport;
  activeSessionId: string;
  activeSessionIdRef: React.MutableRefObject<string>;
  setMessages: (updater: UIMessage[] | ((prev: UIMessage[]) => UIMessage[])) => void;
  setStreamError: (err: string) => void;
}

export function useAgentHitlActions({
  transport,
  activeSessionId,
  activeSessionIdRef,
  setMessages,
  setStreamError,
}: UseAgentHitlActionsParams) {
  const [batchExcludedIds, setBatchExcludedIds] = useState<Set<string>>(() => new Set());
  const [batchBusy, setBatchBusy] = useState(false);

  const resetBatchExcludedIds = useCallback(() => {
    setBatchExcludedIds((prev) => (prev.size === 0 ? prev : new Set()));
  }, []);

  useEffect(() => {
    resetBatchExcludedIds();
  }, [activeSessionId, resetBatchExcludedIds]);

  const applyHitlStatesToMessages = useCallback(
    (states: AgentHITLState[]) => {
      if (states.length === 0) return;
      setMessages((prev) => applyHitlStatesToMessageList(prev, states));
    },
    [setMessages],
  );

  const handleResolveSecretInput = useCallback(
    async (sid: string, reqId: string, payload: ResolveSecretInputPayload) => {
      const targetSid = sid || activeSessionIdRef.current;
      const next = await transport.resolveSecretInput(targetSid, reqId, payload);
      setMessages((prev) =>
        prev.map((m) =>
          m.parts.some(
            (p) => p.type === 'secret-input-request' && p.secretPrompt?.requestId === reqId,
          )
            ? {
                ...m,
                parts: m.parts.map((p) =>
                  p.type === 'secret-input-request' && p.secretPrompt?.requestId === reqId
                    ? { ...p, secretPrompt: { ...p.secretPrompt, ...next } }
                    : p,
                ),
              }
            : m,
        ),
      );
    },
    [activeSessionIdRef, setMessages, transport],
  );

  const handleApproveHitl = useCallback(
    async (
      aid: string,
      cmd?: string,
      md?: 'canary' | 'serial' | 'parallel',
      fp?: 'stop_on_error' | 'continue_on_error',
    ) => {
      try {
        const next = await transport.approveHitl(aid, cmd, md, fp);
        setMessages((prev) =>
          prev.map((m) =>
            m.parts.some((p) => p.type === 'approval-request' && p.approvalId === aid)
              ? {
                  ...m,
                  parts: m.parts.map((p) =>
                    p.type === 'approval-request' && p.approvalId === aid
                      ? {
                          ...p,
                          approvalStatus: next.status,
                          editedCommand: next.editedCommand ?? p.editedCommand,
                          mode: next.mode ?? p.mode,
                          failPolicy: next.failPolicy ?? p.failPolicy,
                          matrix: next.matrix ?? p.matrix,
                        }
                      : p,
                  ),
                }
              : m,
          ),
        );
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [setMessages, setStreamError, transport],
  );

  const handleRejectHitl = useCallback(
    async (aid: string) => {
      try {
        const next = await transport.rejectHitl(aid);
        setMessages((prev) =>
          prev.map((m) =>
            m.parts.some((p) => p.type === 'approval-request' && p.approvalId === aid)
              ? {
                  ...m,
                  parts: m.parts.map((p) =>
                    p.type === 'approval-request' && p.approvalId === aid
                      ? { ...p, approvalStatus: next.status }
                      : p,
                  ),
                }
              : m,
          ),
        );
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [setMessages, setStreamError, transport],
  );

  const handleRetryHost = useCallback(
    async (aid: string, hid: string) => {
      try {
        const next = await transport.retryHost(aid, hid);
        setMessages((prev) =>
          prev.map((m) =>
            m.parts.some((p) => p.type === 'approval-request' && p.approvalId === aid)
              ? {
                  ...m,
                  parts: m.parts.map((p) =>
                    p.type === 'approval-request' && p.approvalId === aid
                      ? { ...p, matrix: next.matrix ?? p.matrix }
                      : p,
                  ),
                }
              : m,
          ),
        );
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [setMessages, setStreamError, transport],
  );

  const handleApproveHitlWithScope = useCallback(
    async (aid: string, cmd?: string, grantSessionHost = false) => {
      try {
        const api = AgentApi as AgentApiWithScope;
        const next =
          typeof api.approveHitlWithScope === 'function'
            ? await api.approveHitlWithScope(aid, cmd, grantSessionHost)
            : await transport.approveHitl(aid, cmd);
        applyHitlStatesToMessages([next]);
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
        throw e;
      }
    },
    [transport, applyHitlStatesToMessages, setStreamError],
  );

  const handleBatchApproveHitl = useCallback(
    async (approvalIds: string[], grantSessionHost = false) => {
      if (approvalIds.length === 0) return;
      setBatchBusy(true);
      setStreamError('');
      try {
        const api = AgentApi as AgentApiWithScope;
        let results: AgentHITLState[];
        if (typeof api.approveHitlBatch === 'function') {
          results = await api.approveHitlBatch(approvalIds, grantSessionHost);
        } else {
          results = await Promise.all(approvalIds.map((id) => transport.approveHitl(id)));
        }
        applyHitlStatesToMessages(results);
        setBatchExcludedIds(new Set());
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
      } finally {
        setBatchBusy(false);
      }
    },
    [transport, applyHitlStatesToMessages, setStreamError],
  );

  const handleBatchRejectHitl = useCallback(
    async (approvalIds: string[]) => {
      if (approvalIds.length === 0) return;
      setBatchBusy(true);
      setStreamError('');
      try {
        const api = AgentApi as AgentApiWithScope;
        let results: AgentHITLState[];
        if (typeof api.rejectHitlBatch === 'function') {
          results = await api.rejectHitlBatch(approvalIds, 'rejected_by_user');
        } else {
          results = await Promise.all(approvalIds.map((id) => transport.rejectHitl(id)));
        }
        applyHitlStatesToMessages(results);
        setBatchExcludedIds(new Set());
      } catch (e) {
        setStreamError(e instanceof Error ? e.message : String(e));
      } finally {
        setBatchBusy(false);
      }
    },
    [transport, applyHitlStatesToMessages, setStreamError],
  );

  const toggleBatchItem = useCallback((approvalId: string, included: boolean) => {
    setBatchExcludedIds((prev) => {
      const copy = new Set(prev);
      if (included) copy.delete(approvalId);
      else copy.add(approvalId);
      return copy;
    });
  }, []);

  return {
    batchExcludedIds,
    batchBusy,
    resetBatchExcludedIds,
    toggleBatchItem,
    handleResolveSecretInput,
    handleApproveHitl,
    handleRejectHitl,
    handleRetryHost,
    handleApproveHitlWithScope,
    handleBatchApproveHitl,
    handleBatchRejectHitl,
  };
}
