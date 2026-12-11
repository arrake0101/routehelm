import type {
  AgentExportResult,
  AgentHITLState,
  AgentSession,
  AgentSessionCategory,
  AgentSessionDetail,
  AirlockPreviewResult,
  CapabilityMeta,
  MagpieStatus,
  ModelsDevCatalog,
  MultiHostExecMode,
  MultiHostFailPolicy,
  OpenSetupSessionInput,
  OpenSetupSessionResult,
  ProviderModelProbeInput,
  ProviderModelProbeResult,
  ResolveSecretInputPayload,
  SecretPromptState,
  SendMessageAck,
  SendMessageInput,
} from '../agent-types';
import { previewPromptAirlockStandalone } from '../airlock-preview';
import { detectRuntimeMode, callBackend } from './shared';

export { previewPromptAirlockStandalone };

const loadStandalone = () =>
  import('../standalone/agent-standalone').then((m) => m.standaloneAgentApi);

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

export const AgentApi = {
  async probeMagpie(): Promise<MagpieStatus> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<MagpieStatus>('AgentService.ProbeMagpie', {}, []);
    }
    return (await loadStandalone()).probeMagpie();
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
    return (await loadStandalone()).syncModelsDev();
  },

  async probeProviderModels(input: ProviderModelProbeInput): Promise<ProviderModelProbeResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ProviderModelProbeResult>('AgentService.ProbeProviderModels', input, [input]);
    }
    // Standalone preview performs no network I/O by design.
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
    return (await loadStandalone()).listCatalogProviders();
  },

  async listCapabilities(): Promise<CapabilityMeta[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<CapabilityMeta[] | null>('AgentService.ListCapabilities', {}, [])) ?? [];
    }
    return (await loadStandalone()).listCapabilities();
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
    return (await loadStandalone()).listSessions(filter);
  },

  async createSession(input: {
    title: string;
    category?: AgentSessionCategory;
    hostIds?: string[];
  }): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>('AgentService.CreateSession', input, [input]);
    }
    return (await loadStandalone()).createSession(input);
  },

  async openOrResumeSetupSession(input: OpenSetupSessionInput): Promise<OpenSetupSessionResult> {
    const normalizedMode = input.mode === 'deploy' ? 'setup' : input.mode || 'setup';
    if (detectRuntimeMode() !== 'standalone') {
      const payload: OpenSetupSessionInput = {
        targetKind: input.targetKind,
        targetId: input.targetId,
        mode: normalizedMode,
        locale: input.locale || 'zh-CN',
      };
      return callBackend<OpenSetupSessionResult>(
        'AgentService.OpenOrResumeSetupSession',
        payload,
        [payload],
      );
    }
    return (await loadStandalone()).openOrResumeSetupSession(input);
  },

  async getSession(sessionId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>('AgentService.GetSession', { sessionId }, [sessionId]);
    }
    return (await loadStandalone()).getSession(sessionId);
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
    return (await loadStandalone()).updateSession(input);
  },

  async renameSession(sessionId: string, title: string): Promise<AgentSession> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSession>(
        'AgentService.RenameSession',
        { sessionId, title },
        [sessionId, title],
      );
    }
    return (await loadStandalone()).renameSession(sessionId, title);
  },

  async deleteSession(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.DeleteSession', { sessionId }, [sessionId]);
      return;
    }
    return (await loadStandalone()).deleteSession(sessionId);
  },

  async forkSession(sessionId: string, messageId: string, newTitle = ''): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>(
        'AgentService.ForkSession',
        { sessionId, messageId, newTitle },
        [sessionId, messageId, newTitle],
      );
    }
    return (await loadStandalone()).forkSession(sessionId, messageId, newTitle);
  },

  async rewindSession(sessionId: string, fromMessageId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>(
        'AgentService.RewindSession',
        { sessionId, fromMessageId },
        [sessionId, fromMessageId],
      );
    }
    return (await loadStandalone()).rewindSession(sessionId, fromMessageId);
  },

  async compactSession(sessionId: string): Promise<AgentSessionDetail> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentSessionDetail>('AgentService.CompactSession', { sessionId }, [sessionId]);
    }
    return (await loadStandalone()).compactSession(sessionId);
  },

  async exportSession(sessionId: string, format: 'md' | 'json'): Promise<AgentExportResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentExportResult>('AgentService.ExportSession', { sessionId, format }, [
        sessionId,
        format,
      ]);
    }
    return (await loadStandalone()).exportSession(sessionId, format);
  },

  async markSessionRead(sessionId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.MarkSessionRead', { sessionId }, [sessionId]);
      return;
    }
    return (await loadStandalone()).markSessionRead(sessionId);
  },

  async unreadCronCount(): Promise<number> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<number>('AgentService.UnreadCronCount', {}, []);
    }
    return (await loadStandalone()).unreadCronCount();
  },

  async listPendingHitl(): Promise<AgentHITLState[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (await callBackend<AgentHITLState[] | null>('AgentService.ListPendingHITL', {}, [])) ?? [];
    }
    return (await loadStandalone()).listPendingHitl();
  },

  async sendMessage(input: SendMessageInput): Promise<SendMessageAck> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<SendMessageAck>('AgentService.SendMessage', input, [input]);
    }
    return (await loadStandalone()).sendMessage(input);
  },

  async stopRun(runId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('AgentService.StopRun', { runId }, [runId]);
      return;
    }
    return (await loadStandalone()).stopRun(runId);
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
    return (await loadStandalone()).approveHitl(approvalId, editedCommand, mode, failPolicy);
  },

  async rejectHitl(approvalId: string, reason = 'rejected'): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>('AgentService.RejectHITL', { approvalId, reason }, [
        approvalId,
        reason,
      ]);
    }
    return (await loadStandalone()).rejectHitl(approvalId);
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
    return (await loadStandalone()).approveHitlWithScope(approvalId, editedCommand, grantSessionHost);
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
    return (await loadStandalone()).approveHitlBatch(ids, grantSessionHost);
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
    return (await loadStandalone()).rejectHitlBatch(ids, reason);
  },

  async retryMultiHost(approvalId: string, hostId: string): Promise<AgentHITLState> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<AgentHITLState>(
        'AgentService.RetryMultiHost',
        { approvalId, hostId },
        [approvalId, hostId],
      );
    }
    return (await loadStandalone()).retryMultiHost(approvalId, hostId);
  },

  async listPendingSecretPrompts(): Promise<SecretPromptState[]> {
    if (detectRuntimeMode() !== 'standalone') {
      return (
        (await callBackend<SecretPromptState[] | null>('AgentService.ListPendingSecretPrompts', {}, [])) ?? []
      );
    }
    return (await loadStandalone()).listPendingSecretPrompts();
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
    return (await loadStandalone()).resolveSecretInput(sessionId, requestId, payload);
  },
};
