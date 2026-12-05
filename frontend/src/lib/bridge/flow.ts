import { normalizeFlowBinding, normalizeFlowFullDTO, normalizeFlowListItem, normalizeFlowRunDetail, normalizeFlowRunRecord, normalizeRunFlowResponse, normalizeTrustDiffReport, type CreateFlowRequest, type ExportFlowZipResult, type FlowBinding, type FlowFullDTO, type FlowListItemDTO, type FlowRunDetailDTO, type FlowRunRecord, type FlowRunStepRecord, type FlowSchedule, type FlowTemplateMeta, type FlowTrust, type ImportFlowZipRequest, type ImportFlowZipResult, type LocalPreflightResult, type ResolveFlowChoiceRequest, type RunFlowRequest, type RunFlowResponse, type TrustDiffReport, type UpdateFlowMetaRequest, type WriteFlowFileRequest } from '../flow-types';
import { detectRuntimeMode, callBackend, standalone, loadStandaloneRuntime, emitStandalone } from './shared';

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

  async updateFlowMeta(req: UpdateFlowMetaRequest): Promise<FlowFullDTO> {
    if (detectRuntimeMode() !== 'standalone') {
      return normalizeFlowFullDTO(
        await callBackend<FlowFullDTO>('FlowService.UpdateFlowMeta', req, [req]),
      );
    }
    const rt = await loadStandaloneRuntime();
    const updated = normalizeFlowFullDTO(rt.standaloneFlowUpdateMeta(req));
    emitStandalone('flow:updated', {
      slug: updated.detail.summary.slug,
      action: 'updated',
      codeDigest: updated.detail.summary.codeDigest,
    });
    return updated;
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
    const hostId = req.hostId || standalone.hosts[0]?.id || 'jp-tokyo-01';
    const hostName = standalone.hosts.find((h) => h.id === hostId)?.name || hostId;
    const hostIp = standalone.hosts.find((h) => h.id === hostId)?.host || '203.0.113.42';
    const now = new Date().toISOString();
    const resolvedRunId = `${req.runId || 'flr-choice'}-resumed`;
    const slug = req.slug || 'vps-onboarding';
    const choiceStepId = req.stepId || '03-reconcile-singbox';
    const hostFacts = {
      os: 'Debian GNU/Linux 12',
      arch: 'x86_64',
      serviceManager: 'systemd',
      bbrStatus: 'bbr',
      publicIp: hostIp,
    };
    const priorSteps: FlowRunStepRecord[] = [
      {
        runId: req.runId || 'flr-choice',
        slug,
        hostId,
        stepId: '01-inspect',
        stepIndex: 0,
        kind: 'script',
        status: 'succeeded',
        summary: 'Debian 12 | x86_64 | systemd | BBR',
        output: hostFacts,
        durationMs: 240,
        startedAt: now,
        finishedAt: now,
      },
      {
        runId: req.runId || 'flr-choice',
        slug,
        hostId,
        stepId: '02-ip-quality',
        stepIndex: 1,
        kind: 'script',
        status: 'succeeded',
        summary: 'Native ISP | Risk 12/100',
        output: { asn: 'AS20473 Native ISP', fraudScore: 12, riskLevel: 'low' },
        durationMs: 780,
        startedAt: now,
        finishedAt: now,
      },
    ];
    const resolvedSteps: FlowRunStepRecord[] = [
      {
        runId: resolvedRunId,
        slug,
        hostId,
        stepId: choiceStepId,
        stepIndex: 2,
        kind: 'app',
        status: 'succeeded',
        summary:
          req.choice === 'reinstall'
            ? 'Backed up existing config and provisioned VLESS-Reality + AnyTLS'
            : 'Reused existing active sing-box protocol',
        output: {
          reconcileState: req.choice === 'reinstall' ? 'reinstalled_with_backup' : 'reused',
          reusedExisting: req.choice !== 'reinstall',
          version: '1.14.2',
          configPath: '/etc/sing-box/config.json',
          protocolSummary:
            req.choice === 'reinstall'
              ? 'VLESS+Reality (:24443), AnyTLS (:24444)'
              : 'VLESS+Reality (:20443)',
        },
        durationMs: 420,
        startedAt: now,
        finishedAt: now,
      },
    ];
    if (!req.onlyStepId) {
      resolvedSteps.push({
        runId: resolvedRunId,
        slug,
        hostId,
        stepId: '04-speedtest',
        stepIndex: 3,
        kind: 'app',
        status: 'succeeded',
        summary: 'VLESS-Reality 612 Mbps | TTFB 39ms',
        output: {
          recommendedProto: 'vless-reality',
          protocols: [
            {
              protocol: 'vless-reality',
              port: req.choice === 'reinstall' ? 24443 : 20443,
              reachable: true,
              ttfbMs: 39,
              singleMbps: 245,
              multiMbps: 612,
              recommended: true,
            },
          ],
        },
        durationMs: 1280,
        startedAt: now,
        finishedAt: now,
      });
    }
    const res: RunFlowResponse = normalizeRunFlowResponse({
      result: {
        run: {
          id: resolvedRunId,
          slug,
          flowName: '4-Step Host Onboarding',
          triggerSource: 'manual',
          status: 'succeeded',
          codeDigest: 'sha256-runbook',
          hostIds: [hostId],
          summary: `Completed (${req.choice})`,
          startedAt: now,
          finishedAt: now,
          createdAt: now,
        },
        reusedPrior: true,
        hosts: {
          [hostId]: {
            hostId,
            hostName,
            status: 'succeeded',
            priorSteps,
            hostFacts,
            steps: resolvedSteps,
          },
        },
      },
    });
    if (req.sessionId && req.messageId && req.toolCallId) {
      const msgs = standalone.agentMessages.get(req.sessionId);
      if (msgs) {
        const nextMsgs = msgs.map((m) => {
          if (m.id !== req.messageId) return m;
          return {
            ...m,
            parts: m.parts.map((p) =>
              p.type === 'tool-result' && p.toolCallId === req.toolCallId
                ? { ...p, result: res.result, status: 'ok' as const }
                : p,
            ),
          };
        });
        standalone.agentMessages.set(req.sessionId, nextMsgs);
      }
      emitStandalone('agent:stream', {
        sessionId: req.sessionId,
        runId: '',
        messageId: req.messageId,
        eventType: 'part',
        part: {
          type: 'tool-result',
          toolCallId: req.toolCallId,
          toolName: 'flow_run',
          result: res,
          status: 'ok',
        },
      });
    }
    return res;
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

  async listRuns(slug = '', limit = 30): Promise<FlowRunRecord[]> {
    if (detectRuntimeMode() !== 'standalone') {
      const list =
        (await callBackend<FlowRunRecord[] | null>('FlowService.ListRuns', { slug, limit }, [
          slug,
          limit,
        ])) ?? [];
      return list.map(normalizeFlowRunRecord);
    }
    const rt = await loadStandaloneRuntime();
    return rt.standaloneFlowListRuns(slug, limit).map(normalizeFlowRunRecord);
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
