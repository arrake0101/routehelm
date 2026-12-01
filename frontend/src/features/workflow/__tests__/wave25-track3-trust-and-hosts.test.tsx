import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import {
  AgentApi,
  LogsApi,
  WorkflowApi,
  normalizeAgentAutonomy,
  type HostRecord,
} from '@/lib/bridge';
import { hasCjk } from '@/lib/i18n';
import { defaultSettings, validateSettingsClient } from '@/lib/settings-schema';
import {
  normalizeWorkflowDefinition,
  type StepExecutionPlan,
  type TrustOverview,
  type WorkflowDefinition,
  type WorkflowNode,
} from '@/lib/workflow-types';
import { HostSelectorModal } from '../HostSelectorModal';
import { NewPlaybookModal } from '../NewPlaybookModal';
import { TrustOverviewModal } from '../TrustOverviewModal';
import { WorkflowSidebar } from '../WorkflowSidebar';
import { groupRunbookStepsByZone } from '../runbookAdapter';

function makeSampleHost(
  partial: Pick<HostRecord, 'id' | 'name' | 'host' | 'port' | 'username' | 'credRef' | 'tagsJson' | 'role' | 'region' | 'status' | 'sshRouteMode'>,
): HostRecord {
  return {
    ...partial,
    hostKeyFp: 'SHA256:test',
    provider: 'TestCloud',
    expireDate: '',
    monthlyBwGb: 1000,
    usedBwGb: 0,
    lastRttMs: 28,
    factsJson: '{}',
    probeJson: '{}',
    zeroWrite: true,
    mutatingOps: 0,
    lastMutatedAt: '',
    networkMode: 'public_ip',
    portRange: '',
    internalIp: '',
    notes: '',
    sshProxyUrl: '',
    sshJumpHostId: '',
    sshBindNic: '',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-01T00:00:00Z',
  };
}

const SAMPLE_HOSTS: HostRecord[] = [
  makeSampleHost({
    id: 'jp-01',
    name: 'JP-Tokyo-01',
    host: '203.0.113.11',
    port: 22,
    username: 'root',
    credRef: 'vault://ssh/jp01',
    tagsJson: '["日本","落地"]',
    role: 'exit',
    region: 'JP-TYO',
    status: 'online',
    sshRouteMode: 'system',
  }),
  makeSampleHost({
    id: 'jp-02',
    name: 'JP-Osaka-02',
    host: '203.0.113.12',
    port: 2222,
    username: 'root',
    credRef: 'vault://ssh/jp02',
    tagsJson: '["日本","中转"]',
    role: 'relay',
    region: 'JP-KIX',
    status: 'offline',
    sshRouteMode: 'proxy',
  }),
  makeSampleHost({
    id: 'sg-01',
    name: 'SG-Edge-01',
    host: '198.51.100.20',
    port: 22,
    username: 'ubuntu',
    credRef: 'vault://ssh/sg01',
    tagsJson: '["新加坡","落地"]',
    role: 'exit',
    region: 'SG-SIN',
    status: 'online',
    sshRouteMode: 'jump',
  }),
];

function assertNoCjkInMono(container: HTMLElement) {
  const monoNodes = container.querySelectorAll('.mono, code, pre, kbd');
  monoNodes.forEach((el) => {
    expect(hasCjk(el.textContent || '')).toBe(false);
  });
}

describe('Wave 25 Track 3 + D8 Verification', () => {
  it('groups contiguous runbook steps across all 6 execution zones with ASCII-only monoMeta', () => {
    const wf: WorkflowDefinition = normalizeWorkflowDefinition({
      id: 'wf-zones',
      version: 2,
      name: 'Zone Test',
      targetHostIds: ['jp-01'],
      hostSelector: { mode: 'static', hostIds: ['jp-01'], onlineOnly: false },
      nodes: [],
      edges: [],
    });
    const steps: WorkflowNode[] = [
      { id: 'n1', type: 'ssh.exec', label: 'Primary 1', target: 'host', position: { x: 0, y: 0 }, config: { script: 'uptime' } },
      { id: 'n2', type: 'ssh.exec', label: 'Primary 2', target: 'host', position: { x: 0, y: 0 }, config: { script: 'df -h' } },
      { id: 'n3', type: 'ssh.exec', label: 'Cross Host', target: 'host', position: { x: 0, y: 0 }, config: { hostRef: 'sg-01', script: 'whoami' } },
      { id: 'n4', type: 'local.exec', label: 'Local NIC', target: 'local', position: { x: 0, y: 0 }, config: { command: 'echo ok' } },
      { id: 'n5', type: 'connector.http', label: 'Webhook', target: 'connector', position: { x: 0, y: 0 }, config: { method: 'GET', path: '/' } },
      { id: 'n6', type: 'ai.step', label: 'AI Judge', target: 'ai', position: { x: 0, y: 0 }, config: { promptTemplate: 'check' } },
      { id: 'n7', type: 'hitl.approve', label: 'Manual Gate', target: 'memory', position: { x: 0, y: 0 }, config: { summary: 'ok' } },
    ];
    const plans: Record<string, StepExecutionPlan> = {
      n1: { nodeId: 'n1', targetKind: 'host', resolvedHosts: [{ id: 'jp-01', name: 'JP-Tokyo-01', address: '203.0.113.11', sshRouteMode: 'system', inherited: true }], actionSummary: 's1', exactContentKind: 'shell_script', exactContent: 'uptime', contentLang: 'bash', riskLevel: 'read_only', requiresApproval: false, engineMode: 'ssh_exec' },
      n2: { nodeId: 'n2', targetKind: 'host', resolvedHosts: [{ id: 'jp-01', name: 'JP-Tokyo-01', address: '203.0.113.11', sshRouteMode: 'system', inherited: true }], actionSummary: 's2', exactContentKind: 'shell_script', exactContent: 'df -h', contentLang: 'bash', riskLevel: 'read_only', requiresApproval: false, engineMode: 'ssh_exec' },
      n3: { nodeId: 'n3', targetKind: 'host', resolvedHosts: [{ id: 'sg-01', name: 'SG-Edge-01', address: '198.51.100.20', sshRouteMode: 'jump', inherited: false }], actionSummary: 's3', exactContentKind: 'shell_script', exactContent: 'whoami', contentLang: 'bash', riskLevel: 'read_only', requiresApproval: false, engineMode: 'ssh_exec' },
      n4: { nodeId: 'n4', targetKind: 'local', resolvedHosts: [], actionSummary: 's4', exactContentKind: 'local_action', exactContent: 'echo ok', contentLang: 'bash', riskLevel: 'local_confirm', requiresApproval: true, engineMode: 'local_exec' },
      n5: { nodeId: 'n5', targetKind: 'connector', resolvedHosts: [], actionSummary: 's5', exactContentKind: 'http_request', exactContent: 'GET /', contentLang: 'http', riskLevel: 'read_only', requiresApproval: false, engineMode: 'connector_http' },
      n6: { nodeId: 'n6', targetKind: 'ai', resolvedHosts: [], actionSummary: 's6', exactContentKind: 'ai_prompt', exactContent: 'check', contentLang: 'markdown', riskLevel: 'read_only', requiresApproval: false, engineMode: 'ai_step' },
      n7: { nodeId: 'n7', targetKind: 'control', resolvedHosts: [], actionSummary: 's7', exactContentKind: 'approval', exactContent: 'ok', contentLang: 'text', riskLevel: 'write_confirm', requiresApproval: true, engineMode: 'hitl_approve' },
    };

    const groups = groupRunbookStepsByZone(steps, plans, wf, {
      locale: 'zh-CN',
      hosts: SAMPLE_HOSTS,
    });
    expect(groups.map((g) => g.zoneKind)).toEqual([
      'primary',
      'override',
      'local',
      'api',
      'ai',
      'control',
    ]);
    expect(groups[0].items.map((i) => i.stepNumber)).toEqual([1, 2]);
    expect(groups[1].overrideHost?.id).toBe('sg-01');
    for (const g of groups) {
      if (g.monoMeta) expect(hasCjk(g.monoMeta)).toBe(false);
    }
  });

  it('HostSelectorModal supports static search/multi-select, dynamic tag matching, and step-override reset with ASCII mono', async () => {
    const onApply = vi.fn();
    const onOpenChange = vi.fn();
    const { rerender } = render(
      <HostSelectorModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        hosts={SAMPLE_HOSTS}
        mode="playbook"
        selectedHostIds={['jp-01']}
        onApplySelector={onApply}
      />,
    );

    const modal = await screen.findByTestId('host-selector-modal');
    assertNoCjkInMono(modal);

    // Search filter narrows to SG-Edge-01
    fireEvent.change(screen.getByTestId('host-selector-search'), { target: { value: 'SG-Edge' } });
    expect(screen.getByTestId('host-selector-row-sg-01')).toBeInTheDocument();
    expect(screen.queryByTestId('host-selector-row-jp-01')).not.toBeInTheDocument();

    // Switch to dynamic mode, pick tag "日本" with onlineOnly=true -> matches jp-01 (online), skips jp-02 (offline)
    fireEvent.click(screen.getByTestId('host-selector-mode-dynamic'));
    fireEvent.click(screen.getByTestId('host-selector-tag-日本'));
    expect(screen.getByTestId('host-selector-summary').textContent).toContain('1');
    assertNoCjkInMono(modal);

    fireEvent.click(screen.getByTestId('host-selector-apply-btn'));
    await waitFor(() => expect(onApply).toHaveBeenCalledTimes(1));
    expect(onApply.mock.calls[0][0]).toEqual({
      mode: 'dynamic',
      tags: ['日本'],
      regions: [],
      onlineOnly: true,
    });
    expect(onApply.mock.calls[0][1].map((h: { id: string }) => h.id)).toEqual(['jp-01']);

    // Step-override mode: reset to inherit calls onSelectOverrideHost(null)
    const onOverride = vi.fn();
    rerender(
      <HostSelectorModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        hosts={SAMPLE_HOSTS}
        mode="step-override"
        overrideHostId="sg-01"
        onSelectOverrideHost={onOverride}
      />,
    );
    fireEvent.click(screen.getByTestId('host-selector-reset-inherit-btn'));
    await waitFor(() => expect(onOverride).toHaveBeenCalledWith(null));
  });

  it('TrustOverviewModal renders digest, drift warning, mutating steps, and confirm/revoke actions cleanly', async () => {
    const overview: TrustOverview = {
      workflowId: 'wf-1',
      workflowName: 'Deploy Stack',
      currentDigest: 'abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789',
      isTrusted: false,
      requiresTrust: true,
      hasMutatingSteps: true,
      hasLocalSteps: true,
      scriptDrifted: true,
      reason: 'script_drifted',
      resolvedHosts: [
        { id: 'jp-01', name: 'JP-Tokyo-01', address: '203.0.113.11', sshRouteMode: 'system' },
      ],
      mutatingStepCount: 1,
      warnings: ['Local script deploy.sh changed'],
      steps: [
        {
          nodeId: 's1',
          label: 'Deploy Service',
          type: 'ssh.exec',
          targetKind: 'host',
          riskLevel: 'write_confirm',
          summary: 'Restart service after updating config',
          commandHint: 'systemctl restart sing-box',
          drifted: true,
        },
      ],
    };
    const onConfirmAndRun = vi.fn();
    const onTrustOnly = vi.fn();
    render(
      <TrustOverviewModal
        open={true}
        onOpenChange={() => {}}
        locale="zh-CN"
        overview={overview}
        onConfirmAndRun={onConfirmAndRun}
        onTrustOnly={onTrustOnly}
      />,
    );

    const modal = await screen.findByTestId('trust-overview-modal');
    assertNoCjkInMono(modal);
    expect(screen.getByTestId('trust-overview-drift-alert')).toBeInTheDocument();
    expect(screen.getByTestId('trust-overview-digest').textContent).toBe('sha256:abcdef012345');

    fireEvent.click(screen.getByTestId('trust-overview-confirm-run-btn'));
    await waitFor(() => expect(onConfirmAndRun).toHaveBeenCalledWith(true));
  });

  it('WorkflowSidebar renders 208px width with host hints and Draft/Trusted badges; NewPlaybookModal renders /flow callout', async () => {
    const draftWf = normalizeWorkflowDefinition({
      id: 'wf-draft',
      version: 2,
      name: 'Chat Distilled Flow',
      isDraftFromChat: true,
      hostSelector: { mode: 'dynamic', tags: ['日本'], onlineOnly: true },
      nodes: [{ id: 's1', type: 'ssh.exec', label: 'Check', target: 'host', position: { x: 0, y: 0 }, config: { script: 'uptime' } }],
      edges: [],
    });
    const trustedWf = normalizeWorkflowDefinition({
      id: 'wf-trusted',
      version: 2,
      name: 'Trusted Flow',
      isTrusted: true,
      targetHostIds: ['jp-01', 'sg-01'],
      nodes: [{ id: 's1', type: 'ssh.exec', label: 'Check', target: 'host', position: { x: 0, y: 0 }, config: { script: 'uptime' } }],
      edges: [],
    });

    const { container } = render(
      <WorkflowSidebar
        locale="zh-CN"
        workflows={[draftWf, trustedWf]}
        hosts={SAMPLE_HOSTS}
        runs={[]}
        selectedWorkflowId="wf-draft"
        onSelectWorkflow={() => {}}
        onToggleCron={() => {}}
        onDeleteWorkflow={() => {}}
      />,
    );
    expect(screen.getByTestId('workflow-sidebar').className).toContain('w-[208px]');
    expect(screen.getByTestId('wf-sidebar-badge-draft-wf-draft')).toBeInTheDocument();
    expect(screen.getByTestId('wf-sidebar-badge-trusted-wf-trusted')).toBeInTheDocument();
    expect(screen.getByTestId('wf-sidebar-host-hint-wf-draft').textContent).toContain('日本');
    expect(screen.getByTestId('wf-sidebar-host-hint-wf-trusted').textContent).toContain('2');
    assertNoCjkInMono(container);

    const onGoToAgentFlow = vi.fn();
    const onOpenChange = vi.fn();
    render(
      <NewPlaybookModal
        open={true}
        onOpenChange={onOpenChange}
        locale="zh-CN"
        hosts={SAMPLE_HOSTS}
        templates={[]}
        onCreateBlank={() => {}}
        onCloneTemplate={() => {}}
        onGoToAgentFlow={onGoToAgentFlow}
      />,
    );
    const modal = await screen.findByTestId('new-playbook-modal');
    assertNoCjkInMono(modal);
    fireEvent.click(screen.getByTestId('new-playbook-goto-agent-btn'));
    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(onGoToAgentFlow).toHaveBeenCalledTimes(1);
  });

  it('verifies D8 autonomy normalization, Wave 25 TrustDigest lifecycle, distillWorkflowFromSession, and workflow:updated event', async () => {
    // D8 autonomy normalization & schema validation
    expect(defaultSettings().agent.autonomy).toBe('smart');
    expect(normalizeAgentAutonomy('controlled')).toBe('strict');
    expect(normalizeAgentAutonomy('hot-preview')).toBe('smart');
    expect(normalizeAgentAutonomy('auto_ops')).toBe('auto_ops');
    expect(normalizeAgentAutonomy('strict')).toBe('strict');
    const validation = validateSettingsClient(defaultSettings());
    expect(validation.valid).toBe(true);
    expect(validation.errors).toEqual([]);

    // Capability registry includes Wave 25 workflow tools
    const caps = await AgentApi.listCapabilities();
    const wfEdit = caps.find((c) => c.key === 'workflowEdit');
    expect(wfEdit?.toolNames).toContain('workflow_update');
    expect(wfEdit?.toolNames).toContain('workflow_distill_from_chat');

    // Subscribe to workflow:updated
    const events: Array<{ event: string; data: unknown }> = [];
    const unsub = LogsApi.subscribe((event, data) => {
      if (event === 'workflow:updated') events.push({ event, data });
    });

    try {
      const distilled = await WorkflowApi.distillWorkflowFromSession({
        sessionId: 'sess-demo',
        name: 'Distilled Nginx Reload',
        prompt: 'nginx reload service',
        locale: 'zh-CN',
      });
      expect(distilled.workflow.isDraftFromChat).toBe(true);
      expect(distilled.retainedStepCount).toBeGreaterThanOrEqual(1);

      const overviewBefore = await WorkflowApi.getTrustOverview(distilled.workflow, 'zh-CN');
      expect(overviewBefore.isTrusted).toBe(false);
      expect(overviewBefore.currentDigest.length).toBeGreaterThanOrEqual(16);

      const trusted = await WorkflowApi.trustWorkflow(
        distilled.workflow.id,
        overviewBefore.currentDigest,
      );
      expect(trusted.isTrusted).toBe(true);
      expect(trusted.isDraftFromChat).toBe(false);
      expect(trusted.trustedDigest).toBe(overviewBefore.currentDigest);

      // Mutating a command invalidates trust digest
      const mutated: WorkflowDefinition = {
        ...trusted,
        nodes: trusted.nodes.map((n, idx) =>
          idx === 0
            ? { ...n, config: { ...(n.config ?? {}), script: 'systemctl restart nginx' } }
            : n,
        ),
      };
      const overviewAfterEdit = await WorkflowApi.getTrustOverview(mutated, 'zh-CN');
      expect(overviewAfterEdit.isTrusted).toBe(false);
      expect(overviewAfterEdit.reason).toBe('modified');

      const revoked = await WorkflowApi.revokeWorkflowTrust(trusted.id);
      expect(revoked.trustedDigest || '').toBe('');
      expect(events.length).toBeGreaterThanOrEqual(3);

      // Clean up test workflow
      await WorkflowApi.deleteWorkflow(trusted.id);
    } finally {
      unsub();
    }
  });

  it('resolves all Wave 25 workflow modal and cancel i18n keys in both zh-CN and en-US (#533)', async () => {
    const { translate } = await import('@/lib/i18n');
    const keys = [
      'core.confirm.cancel',
      'workflow.confirm.deleteDesc',
      'workflow.custom.pinTrust',
      'workflow.preview.defaultSummary',
      'workflow.preview.save',
      'workflow.runbook.moveDown',
      'workflow.runbook.moveUp',
      'workflow.step.resetOfficialDefault',
      'workflow.step.saveAsFavorite',
    ];
    for (const key of keys) {
      const zhVal = translate('zh-CN', key, { name: 'Demo' });
      const enVal = translate('en-US', key, { name: 'Demo' });
      expect(zhVal).not.toBe(key);
      expect(enVal).not.toBe(key);
      expect(hasCjk(enVal)).toBe(false);
    }
  });
});
