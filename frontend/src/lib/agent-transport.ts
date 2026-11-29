import type {
  AgentHITLState,
  ChatTransport,
  MultiHostExecMode,
  MultiHostFailPolicy,
  ResolveSecretInputPayload,
  SecretPromptState,
  SendMessageAck,
  SendMessageInput,
} from './agent-types';
import { AgentApi } from './bridge';

/**
 * Dual-mode ChatTransport backed by Wails v3 / HTTP RPC + SSE (`agent:stream`, `agent:hitl`, `agent:secret_prompt`),
 * structured for future progressive adoption of Vercel `@ui-sdk/react` without rewriting UI pages.
 */
export function createRouteHelmChatTransport(): ChatTransport {
  return {
    send(input: SendMessageInput): Promise<SendMessageAck> {
      return AgentApi.sendMessage(input);
    },
    abort(runId: string): Promise<void> {
      return AgentApi.stopRun(runId);
    },
    approveHitl(
      approvalId: string,
      editedCommand = '',
      mode: MultiHostExecMode | '' = '',
      failPolicy: MultiHostFailPolicy | '' = '',
    ): Promise<AgentHITLState> {
      return AgentApi.approveHitl(approvalId, editedCommand, mode, failPolicy);
    },
    rejectHitl(approvalId: string, reason = 'rejected by operator'): Promise<AgentHITLState> {
      return AgentApi.rejectHitl(approvalId, reason);
    },
    retryHost(approvalId: string, hostId: string): Promise<AgentHITLState> {
      return AgentApi.retryMultiHost(approvalId, hostId);
    },
    resolveSecretInput(
      sessionId: string,
      requestId: string,
      payload: ResolveSecretInputPayload,
    ): Promise<SecretPromptState> {
      return AgentApi.resolveSecretInput(sessionId, requestId, payload);
    },
  };
}
