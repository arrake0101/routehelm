import { describe, expect, it } from 'vitest';
import {
  STANDALONE_BLOCKS_12,
  STANDALONE_TEMPLATES_4,
  validateWorkflowClient,
} from '@/lib/workflow-standalone';
import {
  ATOMIC_NODE_TYPES,
  normalizeWorkflowDefinition,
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

    // Verify Wave 17 5-step tpl-01 nodes & concurrency locks
    const tpl01 = STANDALONE_TEMPLATES_4[0].definition;
    const tpl01NodeIds = new Set(tpl01.nodes.map((n) => n.id));
    for (const id of ['trg_form', 'step1_facts', 'step2_ipq', 'app_deploy', 'step3_cfsm', 'step4_singbox', 'step5_speed', 'br_quality', 'ai_tune', 'art_deliver']) {
      expect(tpl01NodeIds.has(id), `tpl-01 missing node ${id}`).toBe(true);
    }
    expect(tpl01.nodes.find((n) => n.id === 'step4_singbox')?.concurrencyKey).toBe('host:{{inputs.targetHostId}}');
    expect(tpl01.nodes.find((n) => n.id === 'step5_speed')?.concurrencyKey).toBe('local-nic');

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
});
