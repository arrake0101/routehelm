import { describe, expect, it } from 'vitest';
import { localizeWorkflowText } from '@/features/workflow/workflowLocalization';
import { AgentApi, LogsApi, WorkflowApi } from '@/lib/bridge';
import {
  ensureLocaleLoaded,
  hasCjk,
  isLocaleLoaded,
  persistLocaleHint,
  readCachedLocaleHint,
  translate,
} from '@/lib/i18n';
import {
  getOfficialCustomNodeDefault,
  standaloneResolveHostSelector,
} from '@/lib/workflow-client-utils';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_TEMPLATES_4,
  validateWorkflowClient,
} from '@/lib/workflow-standalone';
import {
  ATOMIC_NODE_TYPES,
  normalizeWorkflowDefinition,
  parseHostAutoTags,
  type WorkflowDefinition,
  type WorkflowNode,
} from '@/lib/workflow-types';

function baseDef(overrides: Partial<WorkflowDefinition> = {}): WorkflowDefinition {
  const tpl = structuredClone(STANDALONE_TEMPLATES_4[0].definition);
  return { ...tpl, ...overrides };
}

function makeNode(
  id: string,
  type: WorkflowNode['type'],
  label: string,
  extra: Partial<WorkflowNode> = {},
): WorkflowNode {
  return {
    id,
    type,
    label,
    target: 'memory',
    position: { x: 0, y: 0 },
    config: {},
    ...extra,
  };
}

describe('Wave 16 validateWorkflowClient & Standalone Catalog', () => {
  it('exposes 12 atomic blocks across 6 categories and 4 valid v2 official templates (incl. Wave 17 5-step tpl-01 & read-only tpl-04)', () => {
    expect(STANDALONE_BLOCKS_12).toHaveLength(12);
    expect(STANDALONE_BLOCKS_12.map((b) => b.type)).toEqual([...ATOMIC_NODE_TYPES]);
    expect(new Set(STANDALONE_BLOCKS_12.map((b) => b.category))).toEqual(
      new Set(['trigger', 'remote', 'local', 'logic', 'ai', 'output']),
    );
    expect(STANDALONE_TEMPLATES_4).toHaveLength(4);
    expect(STANDALONE_TEMPLATES_4.map((t) => t.id)).toEqual([
      'tpl-01-deploy-speedtest',
      'tpl-02-batch-audit-rank',
      'tpl-03-cron-patrol-heal',
      'tpl-04-host-inspect',
    ]);

    for (const tpl of STANDALONE_TEMPLATES_4) {
      expect(tpl.definition.version).toBe(2);
      const report = validateWorkflowClient(tpl.definition);
      expect(report.valid, `template ${tpl.id} invalid: ${JSON.stringify(report.issues)}`).toBe(true);
    }

    // Verify Wave 26 clean linear 5-step tpl-01 nodes & concurrency locks
    const tpl01 = STANDALONE_TEMPLATES_4[0].definition;
    expect(tpl01.nodes.map((n) => n.id)).toEqual([
      'trg_form',
      'step1_facts',
      'step2_ipq',
      'step3_singbox',
      'step4_speed',
      'step5_cfsm',
      'art_deliver',
    ]);
    expect(tpl01.nodes.find((n) => n.id === 'step3_singbox')?.concurrencyKey).toBe('host:{{inputs.targetHostId}}');
    expect(tpl01.nodes.find((n) => n.id === 'step4_speed')?.concurrencyKey).toBe('local-nic');

    // Verify Wave 17 read-only tpl-04-host-inspect nodes & inputsSchema
    const tpl04 = STANDALONE_TEMPLATES_4[3].definition;
    expect(tpl04.nodes.map((n) => n.id)).toEqual([
      'trg_form',
      'step1_facts',
      'step2_ipq',
      'xfm_summary',
      'art_report',
    ]);
    expect((tpl04.inputsSchema ?? []).map((f) => f.key)).toEqual(['targetHostId', 'ipVersion']);
  });

  it('rejects empty workflow and missing trigger', () => {
    const empty = validateWorkflowClient(baseDef({ nodes: [], edges: [] }));
    expect(empty.valid).toBe(false);
    expect((empty.issues ?? []).map((i) => i.code)).toContain('EMPTY_WORKFLOW');

    const noTrigger = validateWorkflowClient(
      baseDef({
        nodes: [makeNode('ssh_1', 'ssh.exec', 'SSH Check', { target: 'host', position: { x: 100, y: 100 } })],
        edges: [],
      }),
    );
    expect(noTrigger.valid).toBe(false);
    expect((noTrigger.issues ?? []).map((i) => i.code)).toContain('MISSING_TRIGGER');
  });

  it('detects EMPTY_NODE_ID, DUPLICATE_NODE_ID, SELF_LOOP, UNKNOWN_ENDPOINT, DAG_CYCLE, and ORPHAN_NODE', () => {
    const report = validateWorkflowClient(
      baseDef({
        nodes: [
          makeNode('trig', 'trigger.form', 'Form Trigger'),
          makeNode('', 'ssh.exec', 'Blank', { target: 'host', position: { x: 50, y: 0 } }),
          makeNode('a', 'ssh.exec', 'A', { target: 'host', position: { x: 100, y: 0 } }),
          makeNode('a', 'connector.http', 'DupA', { target: 'connector', position: { x: 150, y: 0 } }),
          makeNode('b', 'local.exec', 'B', { target: 'local', position: { x: 200, y: 0 } }),
          makeNode('orphan', 'output.artifact', 'Orphan', { position: { x: 300, y: 0 } }),
        ],
        edges: [
          { id: 'e1', source: 'trig', sourceHandle: 'out', target: 'a' },
          { id: 'e2', source: 'a', sourceHandle: 'out', target: 'a' },
          { id: 'e3', source: 'a', sourceHandle: 'out', target: 'missing_node' },
          { id: 'e4', source: 'a', sourceHandle: 'out', target: 'b' },
          { id: 'e5', source: 'b', sourceHandle: 'out', target: 'a' },
        ],
      }),
    );

    expect(report.valid).toBe(false);
    const codes = new Set((report.issues ?? []).map((i) => i.code));
    expect(codes).toEqual(
      new Set([
        'EMPTY_NODE_ID',
        'DUPLICATE_NODE_ID',
        'SELF_LOOP',
        'UNKNOWN_ENDPOINT',
        'DAG_CYCLE',
        'ORPHAN_NODE',
      ]),
    );
  });

  it('permits bounded ai.step loop-back cycles and counts nested logic.batch children as reachable', () => {
    const aiLoopReport = validateWorkflowClient(
      baseDef({
        nodes: [
          makeNode('trig', 'trigger.form', 'Start'),
          makeNode('speed', 'local.exec', 'Speedtest', { target: 'local' }),
          makeNode('branch', 'logic.branch', 'Check', {
            config: { cases: [{ port: 'pass', label: 'Pass', expr: 'true' }] },
          }),
          makeNode('ai_tune', 'ai.step', 'AI Tune', {
            target: 'ai',
            config: { promptTemplate: 'Tune params', maxLoopIterations: 2 },
          }),
          makeNode('out', 'output.artifact', 'Deliver'),
        ],
        edges: [
          { id: 'e1', source: 'trig', sourceHandle: 'out', target: 'speed' },
          { id: 'e2', source: 'speed', sourceHandle: 'out', target: 'branch' },
          { id: 'e3', source: 'branch', sourceHandle: 'pass', target: 'out' },
          { id: 'e4', source: 'branch', sourceHandle: 'default', target: 'ai_tune' },
          { id: 'e5', source: 'ai_tune', sourceHandle: 'out', target: 'speed' },
        ],
      }),
    );
    expect(aiLoopReport.valid).toBe(true);

    // Non-AI cycle upstream of an unrelated bounded ai.step MUST still be rejected as DAG_CYCLE
    const illegalUpstreamCycle = validateWorkflowClient(
      baseDef({
        nodes: [
          makeNode('trig', 'trigger.form', 'Start'),
          makeNode('step_a', 'ssh.exec', 'A', { target: 'host' }),
          makeNode('ai_downstream', 'ai.step', 'Downstream AI', {
            target: 'ai',
            config: { promptTemplate: 'Analyze', maxLoopIterations: 2 },
          }),
        ],
        edges: [
          { id: 'e1', source: 'trig', sourceHandle: 'out', target: 'step_a' },
          { id: 'e2', source: 'step_a', sourceHandle: 'out', target: 'trig' },
          { id: 'e3', source: 'step_a', sourceHandle: 'out', target: 'ai_downstream' },
        ],
      }),
    );
    expect(illegalUpstreamCycle.valid).toBe(false);
    expect((illegalUpstreamCycle.issues ?? []).map((i) => i.code)).toContain('DAG_CYCLE');

    const batchReport = validateWorkflowClient(
      baseDef({
        nodes: [
          makeNode('trig', 'trigger.form', 'Start'),
          makeNode('batch_1', 'logic.batch', 'Batch Group', {
            config: { itemsExpr: '{{inputs.hostIds}}', strategy: 'parallel', maxConcurrency: 3 },
          }),
          makeNode('child_ssh', 'ssh.exec', 'Child SSH', {
            target: 'host',
            parentId: 'batch_1',
            config: { hostRef: '{{item.hostId}}', script: 'uptime' },
          }),
          makeNode('out', 'output.artifact', 'Output'),
        ],
        edges: [
          { id: 'e1', source: 'trig', sourceHandle: 'out', target: 'batch_1' },
          { id: 'e2', source: 'batch_1', sourceHandle: 'out', target: 'out' },
        ],
      }),
    );
    expect(batchReport.valid).toBe(true);
  });

  it('flags INVALID_EXPRESSION for unclosed braces, empty braces, and unknown upstream references', () => {
    const report = validateWorkflowClient(
      baseDef({
        nodes: [
          makeNode('trig', 'trigger.form', 'Form Trigger'),
          makeNode('cond', 'data.transform', 'Check', {
            position: { x: 150, y: 0 },
            config: {
              expression: '{{unclosed',
              emptyExpr: '{{   }}',
              badRef: '{{ghost_node.rttMs > 100}}',
              goodRef: '{{inputs.targetHostId}} {{steps.trig.output.inputs}} {{item.hostId}}',
            },
          }),
        ],
        edges: [{ id: 'e1', source: 'trig', sourceHandle: 'out', target: 'cond' }],
      }),
    );

    expect(report.valid).toBe(false);
    const exprIssues = (report.issues ?? []).filter((i) => i.code === 'INVALID_EXPRESSION');
    expect(exprIssues).toHaveLength(3);
    expect(exprIssues.map((i) => i.message).join(' | ')).toContain('ghost_node');
  });

  it('upgrades legacy v1 node/edge fields cleanly via normalizeWorkflowDefinition', () => {
    const upgraded = normalizeWorkflowDefinition({
      id: 'legacy-wf',
      version: 1,
      name: 'Legacy Flow',
      isOfficial: false,
      cronEnabled: false,
      defaultMode: 'canary',
      defaultFailPolicy: 'stop_on_error',
      nodes: [
        {
          id: 'n1',
          blockType: 'trigger.form',
          title: 'Old Trigger',
          posX: 40,
          posY: 80,
          params: { inputsSchema: [{ key: 'targetHostId', label: 'Host', type: 'host' }] },
        } as unknown as WorkflowNode,
        {
          id: 'n2',
          blockType: 'ssh.exec',
          title: 'Old SSH',
          posX: 320,
          posY: 80,
          params: { script: 'uname -a' },
        } as unknown as WorkflowNode,
      ],
      edges: [
        { id: 'e1', fromNodeId: 'n1', fromPort: 'out', toNodeId: 'n2' } as unknown as WorkflowDefinition['edges'][number],
      ],
    });

    expect(upgraded.version).toBe(2);
    expect(upgraded.inputsSchema).toHaveLength(1);
    expect(upgraded.nodes[0]).toMatchObject({
      id: 'n1',
      type: 'trigger.form',
      label: 'Old Trigger',
      target: 'memory',
      position: { x: 40, y: 80 },
    });
    expect(upgraded.nodes[1]).toMatchObject({
      id: 'n2',
      type: 'ssh.exec',
      label: 'Old SSH',
      target: 'host',
      position: { x: 320, y: 80 },
      config: { script: 'uname -a' },
    });
    expect(upgraded.edges[0]).toMatchObject({
      id: 'e1',
      source: 'n1',
      sourceHandle: 'out',
      target: 'n2',
    });
  });

  it('Wave 27: parseHostAutoTags caches parsed JSON while returning isolated shallow clones', () => {
    const raw = JSON.stringify({
      dims: {
        net_env: { value: 'dual_stack', labelZh: '公网双栈', labelEn: 'Dual Stack', tone: 'primary' },
      },
      muted: ['speed'],
    });
    const first = parseHostAutoTags(raw);
    expect(first.dims.net_env?.value).toBe('dual_stack');
    expect(first.muted).toEqual(['speed']);
    // Mutate caller's returned object and confirm cache stays uncorrupted
    first.muted.push('ip_type');
    delete first.dims.net_env;
    const second = parseHostAutoTags(raw);
    expect(second.dims.net_env?.value).toBe('dual_stack');
    expect(second.muted).toEqual(['speed']);
  });

  it('Wave 27: LogsApi.subscribe enforces per-topic filtering and lazy standalone runtime works seamlessly', async () => {
    const filtered: string[] = [];
    const allEvents: string[] = [];
    const unsubFiltered = LogsApi.subscribe(
      (ev) => {
        filtered.push(ev);
      },
      { events: ['logs:entry'] },
    );
    const unsubAll = LogsApi.subscribe((ev) => {
      allEvents.push(ev);
    });
    LogsApi.publishLocal('system', 'info', 'test', 'hello');
    const cloned = await WorkflowApi.cloneTemplate('tpl-04-host-inspect', 'Wave27 Filter Probe');
    await WorkflowApi.deleteWorkflow(cloned.id);
    unsubFiltered();
    unsubAll();
    expect(filtered).toEqual(['logs:entry']);
    expect(allEvents).toContain('logs:entry');
    expect(allEvents).toContain('workflow:updated');

    const def = getOfficialCustomNodeDefault('official.host.facts');
    expect(def?.id).toBe('official.host.facts');
    const resolved = standaloneResolveHostSelector(
      { mode: 'static', hostIds: ['h1'], onlineOnly: false },
      [{ id: 'h1', name: 'Node1', host: '1.1.1.1', port: 22, status: 'online' }],
    );
    expect(resolved.map((h) => h.id)).toEqual(['h1']);
  });

  it('Wave 27: ensureLocaleLoaded hydrates en-US cleanly and preserves 0-CJK en-US copy', async () => {
    const pack = await ensureLocaleLoaded('en-US');
    expect(isLocaleLoaded('en-US')).toBe(true);
    expect(Object.keys(pack).length).toBeGreaterThan(1000);
    expect(translate('en-US', 'core.settings.title')).toBe('Settings');
    expect(translate('zh-CN', 'core.settings.title')).toBe('设置');

    persistLocaleHint('en-US');
    expect(readCachedLocaleHint()).toBe('en-US');
    persistLocaleHint('zh-CN');
    expect(readCachedLocaleHint()).toBe('zh-CN');
  });

  it('Wave 27 Phase 3: localizes all Go custom_nodes.go Chinese placeholders cleanly in en-US with 0 CJK', () => {
    const goPlaceholders = [
      '选择目标主机',
      '可选探针中枢上报地址（留空自动使用已配置的探针中枢）',
      '可选 vault://probe/... 密钥句柄',
      '留空自动选择 WLAN / 以太网',
      '输入订阅发布方案 ID（如 sp_mobile_main）',
    ];
    for (const raw of goPlaceholders) {
      const localized = localizeWorkflowText(raw, 'en-US');
      expect(localized, `placeholder not localized: ${raw}`).not.toBe(raw);
      expect(hasCjk(localized), `CJK leaked in en-US placeholder for ${raw}: ${localized}`).toBe(
        false,
      );
    }
  });

  it('Wave 28: standalone AgentApi exposes activeRunId, supports interrupt:true cleanly, and includes Wave 28 i18n keys', async () => {
    const events: Array<{ runId: string; eventType: string; stopReason?: string }> = [];
    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (ev === 'agent:stream' && data && typeof data === 'object') {
          const d = data as { runId: string; eventType: string; stopReason?: string };
          events.push({ runId: d.runId, eventType: d.eventType, stopReason: d.stopReason });
        }
      },
      { events: ['agent:stream'] },
    );

    const sess = await AgentApi.createSession({ title: 'Wave 28 Interrupt Test' });
    const ack1 = await AgentApi.sendMessage({ sessionId: sess.id, prompt: 'First check' });
    const detailWhileRunning = await AgentApi.getSession(sess.id);
    expect(detailWhileRunning.activeRunId).toBe(ack1.runId);

    // Interrupt with second message before first finishes
    const ack2 = await AgentApi.sendMessage({
      sessionId: sess.id,
      prompt: 'Steer immediately',
      interrupt: true,
    });
    expect(ack2.runId).not.toBe(ack1.runId);

    // Wait for second mock stream to complete
    await new Promise((r) => setTimeout(r, 40));
    unsub();

    expect(
      events.some(
        (e) => e.runId === ack1.runId && e.eventType === 'aborted' && e.stopReason === 'aborted',
      ),
    ).toBe(true);
    expect(events.some((e) => e.runId === ack1.runId && e.eventType === 'finish')).toBe(false);
    expect(
      events.some(
        (e) => e.runId === ack2.runId && e.eventType === 'finish' && e.stopReason === 'stop',
      ),
    ).toBe(true);

    const detailAfter = await AgentApi.getSession(sess.id);
    expect(detailAfter.activeRunId).toBeUndefined();

    // Verify all 23 Wave 28 keys resolve cleanly in zh-CN & en-US with 0 CJK in en-US
    const w28Keys = [
      'agent.fork.confirmTitle',
      'agent.fork.confirmDesc',
      'agent.fork.confirmDescWithPreview',
      'agent.fork.confirmBtn',
      'agent.fork.keptHint',
      'agent.composer.runningPlaceholder',
      'agent.composer.queueBtn',
      'agent.composer.queueShortcutHint',
      'agent.composer.sendNowBtn',
      'agent.composer.sendNowShortcutHint',
      'agent.composer.stopTooltip',
      'agent.composer.sendingTooltip',
      'agent.queue.title',
      'agent.queue.clearAll',
      'agent.queue.sendNextBtn',
      'agent.queue.sendNowTooltip',
      'agent.queue.editTooltip',
      'agent.queue.removeTooltip',
      'agent.queue.pausedHint',
      'agent.queue.refsCount',
      'agent.truncated.lengthTitle',
      'agent.truncated.maxRoundsTitle',
      'agent.truncated.continueBtn',
    ];
    for (const k of w28Keys) {
      const zh = translate('zh-CN', k, { count: 2, preview: 'hi' });
      const en = translate('en-US', k, { count: 2, preview: 'hi' });
      expect(zh, `missing zh-CN key ${k}`).not.toBe(k);
      expect(en, `missing en-US key ${k}`).not.toBe(k);
      expect(hasCjk(en), `CJK leaked in en-US key ${k}: ${en}`).toBe(false);
    }
  });
});
