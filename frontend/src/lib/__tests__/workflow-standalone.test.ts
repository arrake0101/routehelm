import { describe, expect, it } from 'vitest';
import {
  STANDALONE_BLOCKS_27,
  STANDALONE_TEMPLATES_5,
  validateWorkflowClient,
} from '@/lib/workflow-standalone';
import type { WorkflowDefinition } from '@/lib/workflow-types';

function baseDef(overrides: Partial<WorkflowDefinition> = {}): WorkflowDefinition {
  const tpl = structuredClone(STANDALONE_TEMPLATES_5[0].definition);
  return { ...tpl, ...overrides };
}

describe('validateWorkflowClient & Standalone Catalog', () => {
  it('exposes 27 blocks across 6 categories and 5 valid official templates', () => {
    expect(STANDALONE_BLOCKS_27).toHaveLength(27);
    expect(new Set(STANDALONE_BLOCKS_27.map((b) => b.category)).size).toBe(6);
    expect(STANDALONE_TEMPLATES_5).toHaveLength(5);
    for (const tpl of STANDALONE_TEMPLATES_5) {
      const report = validateWorkflowClient(tpl.definition);
      expect(report.valid, `template ${tpl.id} invalid: ${JSON.stringify(report.issues)}`).toBe(true);
    }
  });

  it('rejects empty workflow and missing trigger', () => {
    const empty = validateWorkflowClient(baseDef({ nodes: [], edges: [] }));
    expect(empty.valid).toBe(false);
    expect((empty.issues ?? []).map((i) => i.code)).toContain('EMPTY_WORKFLOW');

    const noTrigger = validateWorkflowClient(
      baseDef({
        nodes: [
          {
            id: 'facts_1',
            blockType: 'inspect.hostfacts',
            title: 'HostFacts',
            posX: 100,
            posY: 100,
            params: {},
          },
        ],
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
          { id: 'trig', blockType: 'trigger.manual', title: 'Manual', posX: 0, posY: 0, params: {} },
          { id: '', blockType: 'inspect.hostfacts', title: 'Blank', posX: 50, posY: 0, params: {} },
          { id: 'a', blockType: 'inspect.hostfacts', title: 'A', posX: 100, posY: 0, params: {} },
          { id: 'a', blockType: 'inspect.rtt_loss', title: 'DupA', posX: 150, posY: 0, params: {} },
          { id: 'b', blockType: 'inspect.rtt_loss', title: 'B', posX: 200, posY: 0, params: {} },
          { id: 'orphan', blockType: 'action.notify_export', title: 'Orphan', posX: 300, posY: 0, params: {} },
        ],
        edges: [
          { id: 'e1', fromNodeId: 'trig', fromPort: 'pass', toNodeId: 'a' },
          { id: 'e2', fromNodeId: 'a', fromPort: 'pass', toNodeId: 'a' },
          { id: 'e3', fromNodeId: 'a', fromPort: 'pass', toNodeId: 'missing_node' },
          { id: 'e4', fromNodeId: 'a', fromPort: 'pass', toNodeId: 'b' },
          { id: 'e5', fromNodeId: 'b', fromPort: 'pass', toNodeId: 'a' },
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

  it('flags INVALID_EXPRESSION for unclosed braces, empty braces, and unknown upstream references', () => {
    const report = validateWorkflowClient(
      baseDef({
        nodes: [
          { id: 'trig', blockType: 'trigger.manual', title: 'Manual', posX: 0, posY: 0, params: {} },
          {
            id: 'cond',
            blockType: 'gate.if_switch',
            title: 'Check',
            posX: 150,
            posY: 0,
            params: {
              expression: '{{unclosed',
              emptyExpr: '{{   }}',
              badRef: '{{ghost_node.rttMs > 100}}',
              goodRef: '{{trig.hostId}} {{host.name}}',
            },
          },
        ],
        edges: [{ id: 'e1', fromNodeId: 'trig', fromPort: 'pass', toNodeId: 'cond' }],
      }),
    );

    expect(report.valid).toBe(false);
    const exprIssues = (report.issues ?? []).filter((i) => i.code === 'INVALID_EXPRESSION');
    expect(exprIssues).toHaveLength(3);
    expect(exprIssues.map((i) => i.message).join(' | ')).toContain('ghost_node');
  });
});
