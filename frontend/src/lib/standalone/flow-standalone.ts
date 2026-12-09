import {
  normalizeRunFlowResponse,
  type FlowRunStepRecord,
  type ResolveFlowChoiceRequest,
  type RunFlowResponse,
} from '../flow-types';
import { emitStandalone } from '../bridge/shared';
import { standalone } from '../standalone-bridge-state';

export function standaloneResolveFlowChoice(req: ResolveFlowChoiceRequest): RunFlowResponse {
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
}
