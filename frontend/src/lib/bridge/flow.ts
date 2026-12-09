import { normalizeFlowBinding, normalizeFlowFullDTO, normalizeFlowListItem, normalizeFlowRunDetail, normalizeFlowRunRecord, normalizeRunFlowResponse, normalizeTrustDiffReport, type CreateFlowRequest, type ExportFlowZipResult, type FlowBinding, type FlowFullDTO, type FlowListItemDTO, type FlowRunDetailDTO, type FlowRunRecord, type FlowSchedule, type FlowTemplateMeta, type FlowTrust, type ImportFlowZipRequest, type ImportFlowZipResult, type LocalPreflightResult, type ResolveFlowChoiceRequest, type RunFlowRequest, type RunFlowResponse, type TrustDiffReport, type WriteFlowFileRequest } from '../flow-types';
import { detectRuntimeMode, callBackend, loadStandaloneRuntime, emitStandalone } from './shared';

export const FlowApi = {
  async listTemplates(): Promise<FlowTemplateMeta[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowTemplateMeta[] | null>('FlowService.ListTemplates', {}, [])) ?? [];
      return list.map((tpl) => ({
        ...tpl,
        effects: Array.isArray(tpl.effects) ? tpl.effects : [],
      }));
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListTemplates();
  },

  async checkLocalPreflight(): Promise<LocalPreflightResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<LocalPreflightResult>('FlowService.CheckLocalPreflight', {}, []);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowCheckLocalPreflight();
  },

  async listFlows(): Promise<FlowListItemDTO[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowListItemDTO[] | null>('FlowService.ListFlows', {}, [])) ?? [];
      return list.map(normalizeFlowListItem);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListFlows().map(normalizeFlowListItem);
  },

  async getFlow(slug: string): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.GetFlow', { slug }, [slug]),
      );
    }
    const rt = await loadStandaloneRuntime();
    return normalizeFlowFullDTO(rt.standaloneFlowGetFlow(slug));
  },

  async createFlow(req: CreateFlowRequest): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.CreateFlow', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const created = normalizeFlowFullDTO(rt.standaloneFlowCreateFlow(req));
    emitStandalone('flow:updated', {
      slug: created.detail.summary.slug,
      action: 'created',
      codeDigest: created.detail.summary.codeDigest,
    });
    return created;
  },

  async deleteFlow(slug: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.DeleteFlow', { slug }, [slug]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneFlowDelete(slug);
    emitStandalone('flow:updated', { slug, action: 'deleted' });
  },

  async readFlowFile(slug: string, relPath: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('FlowService.ReadFlowFile', { slug, relPath }, [slug, relPath]);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowReadFile(slug, relPath);
  },

  async writeFlowFile(req: WriteFlowFileRequest): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.WriteFlowFile', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const updated = normalizeFlowFullDTO(rt.standaloneFlowWriteFile(req));
    emitStandalone('flow:updated', {
      slug: updated.detail.summary.slug,
      action: 'file_written',
      codeDigest: updated.detail.summary.codeDigest,
    });
    return updated;
  },

  async undoLastAIChange(slug: string): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.UndoLastAIChange', { slug }, [slug]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const restored = normalizeFlowFullDTO(rt.standaloneFlowUndoLastAIChange(slug));
    emitStandalone('flow:updated', {
      slug: restored.detail.summary.slug,
      action: 'undo',
      codeDigest: restored.detail.summary.codeDigest,
    });
    return restored;
  },

  async openFlowDir(slug: string): Promise<string> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<string>('FlowService.OpenFlowDir', { slug }, [slug]);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowOpenDir(slug);
  },

  async importFlowZip(req: ImportFlowZipRequest): Promise<ImportFlowZipResult> {
    if (detectRuntimeMode() !== 'standalone') {
      const raw = await callBackend<ImportFlowZipResult>('FlowService.ImportFlowZip', req, [req]);
      return {
        preview: {
          ...raw.preview,
          declaredEffects: Array.isArray(raw.preview?.declaredEffects)
            ? raw.preview.declaredEffects
            : [],
          files: Array.isArray(raw.preview?.files) ? raw.preview.files : [],
        },
        flow: raw.flow ? normalizeFlowFullDTO(raw.flow) : null,
      };
    }
    const rt = await loadStandaloneRuntime();
    const res = rt.standaloneFlowImportZip(req);
    if (res.flow) {
      emitStandalone('flow:updated', {
        slug: res.flow.detail.summary.slug,
        action: 'imported',
        codeDigest: res.flow.detail.summary.codeDigest,
      });
    }
    return res;
  },

  async exportFlowZip(slug: string): Promise<ExportFlowZipResult> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<ExportFlowZipResult>('FlowService.ExportFlowZip', { slug }, [slug]);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowExportZip(slug);
  },

  async updateBinding(binding: FlowBinding): Promise<FlowBinding> {
    if (detectRuntimeMode() !== 'standalone') {
      const res = await callBackend<FlowBinding>('FlowService.UpdateBinding', binding, [binding]);
      return normalizeFlowBinding(res) ?? binding;
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneFlowUpdateBinding(binding);
    emitStandalone('flow:updated', { slug: saved.slug, action: 'binding_updated' });
    return saved;
  },

  async updateSchedule(sched: FlowSchedule): Promise<FlowSchedule> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<FlowSchedule>('FlowService.UpdateSchedule', sched, [sched]);
    }
    const rt = await loadStandaloneRuntime();
    const saved = rt.standaloneFlowUpdateSchedule(sched);
    emitStandalone('flow:updated', {
      slug: saved.slug,
      action: 'schedule_updated',
      scheduleId: saved.id,
    });
    return saved;
  },

  async deleteSchedule(id: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.DeleteSchedule', { id }, [id]);
      return;
    }
    const rt = await loadStandaloneRuntime();
    rt.standaloneFlowDeleteSchedule(id);
    emitStandalone('flow:updated', { action: 'schedule_deleted', scheduleId: id });
  },

  async getTrustDiff(slug: string): Promise<TrustDiffReport> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeTrustDiffReport(
        await callBackend<TrustDiffReport>('FlowService.GetTrustDiff', { slug }, [slug]),
      );
    }
    const rt = await loadStandaloneRuntime();
    return normalizeTrustDiffReport(rt.standaloneFlowGetTrustDiff(slug));
  },

  async trustFlow(slug: string, expectedDigest = ''): Promise<FlowTrust> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<FlowTrust>(
        'FlowService.TrustFlow',
        { slug, expectedDigest },
        [slug, expectedDigest],
      );
    }
    const rt = await loadStandaloneRuntime();
    const tr = rt.standaloneFlowTrust(slug, expectedDigest);
    emitStandalone('flow:updated', { slug, action: 'trusted', codeDigest: tr.codeDigest });
    return tr;
  },

  async setFlowTrustMode(
    slug: string,
    mode: 'digest' | 'agent_managed',
  ): Promise<FlowTrust> {
    if (detectRuntimeMode() !== 'standalone') {
      return callBackend<FlowTrust>(
        'FlowService.SetFlowTrustMode',
        { slug, mode },
        [slug, mode],
      );
    }
    const rt = await loadStandaloneRuntime();
    const tr = rt.standaloneFlowSetTrustMode(slug, mode);
    emitStandalone('flow:updated', {
      slug,
      action: 'trust_mode_updated',
      trustMode: tr.trustMode || mode,
    });
    return tr;
  },

  async runFlow(req: RunFlowRequest): Promise<RunFlowResponse> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeRunFlowResponse(
        await callBackend<RunFlowResponse>('FlowService.RunFlow', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const res = normalizeRunFlowResponse(rt.standaloneFlowRun(req));
    if (res.result?.run) {
      emitStandalone('flow:run', {
        eventType: 'flow:run_finished',
        runId: res.result.run.id,
        slug: res.result.run.slug,
        status: res.result.run.status,
        summary: res.result.run.summary,
      });
    }
    return res;
  },

  async resolveFlowChoice(req: ResolveFlowChoiceRequest): Promise<RunFlowResponse> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeRunFlowResponse(
        await callBackend<RunFlowResponse>('FlowService.ResolveFlowChoice', req, [req]),
      );
    }
    const { standaloneResolveFlowChoice } = await import('../standalone/flow-standalone');
    return standaloneResolveFlowChoice(req);
  },

  async resumeCanary(runId: string, approve: boolean): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.ResumeCanary', { runId, approve }, [runId, approve]);
      return;
    }
    emitStandalone('flow:run', {
      eventType: 'flow:run_finished',
      runId,
      status: approve ? 'passed' : 'aborted',
    });
  },

  async cancelRun(runId: string): Promise<void> {
    if (detectRuntimeMode() !== 'standalone') {
      await callBackend('FlowService.CancelRun', { runId }, [runId]);
      return;
    }
    emitStandalone('flow:run', { eventType: 'flow:run_finished', runId, status: 'canceled' });
  },

  async getRunDetail(runId: string): Promise<FlowRunDetailDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowRunDetail(
        await callBackend<FlowRunDetailDTO>('FlowService.GetRunDetail', { runId }, [runId]),
      );
    }
    const rt = await loadStandaloneRuntime();
    return normalizeFlowRunDetail(rt.standaloneFlowGetRunDetail(runId));
  },

  async listHostRuns(hostId: string, limit = 30): Promise<FlowRunRecord[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowRunRecord[] | null>(
          'FlowService.ListHostRuns',
          { hostId, limit },
          [hostId, limit],
        )) ?? [];
      return list.map(normalizeFlowRunRecord);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListHostRuns(hostId, limit).map(normalizeFlowRunRecord);
  },
};
