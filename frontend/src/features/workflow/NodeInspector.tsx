import { BotIcon, Link2Icon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  CodeBlock,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Tabs,
  TabsList,
  TabsTab,
  Textarea,
} from '@/components/ui';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type {
  BlockMeta,
  ExecPolicy,
  RunDetail,
  ValidationIssue,
  WorkflowDefinition,
  WorkflowNode,
} from '@/lib/workflow-types';

export interface NodeInspectorProps {
  locale: string;
  mode: 'authoring' | 'replay';
  workflow: WorkflowDefinition;
  selectedNode: WorkflowNode | null;
  blockMeta: BlockMeta | null;
  selectedRun: RunDetail | null;
  validationIssues: ValidationIssue[];
  onSelectNode?: (nodeId: string) => void;
  onUpdateNode: (next: WorkflowNode) => void;
  onAddEdge: (fromNodeId: string, fromPort: string, toNodeId: string) => void;
  onRemoveEdge: (edgeId: string) => void;
  onDeleteNode: (nodeId: string) => void;
  onOpenAgentRescue: (run: RunDetail, nodeId: string) => void;
}

export function NodeInspector({
  locale,
  mode,
  workflow,
  selectedNode,
  blockMeta,
  selectedRun,
  validationIssues,
  onSelectNode,
  onUpdateNode,
  onAddEdge,
  onRemoveEdge,
  onDeleteNode,
  onOpenAgentRescue,
}: NodeInspectorProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = locale.toLowerCase().startsWith('zh');

  const [authTab, setAuthTab] = useState<'params' | 'policy' | 'output'>('params');
  const [replayTab, setReplayTab] = useState<'input' | 'output' | 'logs'>('output');
  const [selectedHostId, setSelectedHostId] = useState('');
  const [edgePort, setEdgePort] = useState('pass');
  const [edgeTarget, setEdgeTarget] = useState('');
  const workflowNodesRef = useRef(workflow.nodes);
  workflowNodesRef.current = workflow.nodes;

  useEffect(() => {
    const runHostIds = selectedRun?.hostIds ?? [];
    if (runHostIds.length > 0 && !runHostIds.includes(selectedHostId)) {
      setSelectedHostId(runHostIds[0]);
    }
  }, [selectedRun, selectedHostId]);

  useEffect(() => {
    const firstPort = blockMeta?.ports?.[0] ?? 'pass';
    setEdgePort(firstPort);
    const other = workflowNodesRef.current.find((n) => n.id !== selectedNode?.id)?.id ?? '';
    setEdgeTarget(other);
  }, [selectedNode?.id, blockMeta]);

  const nodeIssues = validationIssues.filter((iss) => iss.nodeId === selectedNode?.id);

  // Compute selected host step log in Replay mode (preserve sampleRun fallback when node has 0 steps in run)
  const steps = selectedRun?.steps ?? [];
  const nodeHasAnyStep = Boolean(selectedNode && steps.some((s) => s.nodeId === selectedNode.id));
  const exactStep = selectedNode
    ? steps.find((s) => s.hostId === selectedHostId && s.nodeId === selectedNode.id)
    : undefined;
  const activeStep =
    exactStep ?? (!nodeHasAnyStep ? steps.find((s) => s.hostId === selectedHostId) : undefined);

  if (mode === 'replay') {
    const displayNodeId =
      exactStep?.nodeId ??
      (nodeHasAnyStep ? selectedNode?.id : (activeStep?.nodeId ?? selectedNode?.id)) ??
      'workflow';
    const hostIds = selectedRun?.hostIds ?? [];
    const replayNodes = (() => {
      const base =
        selectedRun?.definitionSnapshot?.nodes?.length
          ? selectedRun.definitionSnapshot.nodes
          : workflow.nodes;
      const seen = new Set(base.map((n) => n.id));
      const extras = steps
        .filter((s) => !seen.has(s.nodeId) && (seen.add(s.nodeId), true))
        .map((s) => ({ id: s.nodeId, title: s.blockType || s.nodeId }));
      return [...base.map((n) => ({ id: n.id, title: n.title })), ...extras];
    })();
    const selectedReplayNodeValue = selectedNode?.id ?? replayNodes[0]?.id ?? '';
    const jsonPayload =
      replayTab === 'input'
        ? JSON.stringify(activeStep?.input ?? {}, null, 2)
        : JSON.stringify(activeStep?.output ?? {}, null, 2);
    const cleanLogs = stripCjkInMono(
      activeStep?.logsText || activeStep?.errorText || `[no logs for ${displayNodeId} on ${selectedHostId || 'host'}]`,
    );

    return (
      <aside
        className="rh-inspector is-replay"
        aria-label={t('workflow.inspector.replayTitle')}
        data-testid="workflow-replay-inspector"
      >
        <div className="rh-pane-header">
          <strong className="truncate text-[12.5px]">
            {t('workflow.inspector.replayTitle')} ·{' '}
            <span className="mono">{stripCjkInMono(displayNodeId) || displayNodeId}</span>
          </strong>
          <Badge variant="success">{t('workflow.inspector.vaultRedacted')}</Badge>
        </div>

        {hostIds.length > 0 && (
          <div className="flex flex-wrap gap-1.5 border-b border-[var(--rh-border-subtle)] px-3 py-2">
            {hostIds.map((hid) => {
              const hs = selectedRun?.hostStates?.[hid];
              const label = hs?.hostName || hid;
              return (
                <Button
                  key={hid}
                  size="xs"
                  variant={selectedHostId === hid ? 'primary' : 'outline'}
                  aria-label={`Replay host ${label}`}
                  data-testid={`replay-host-pill-${hid}`}
                  onClick={() => setSelectedHostId(hid)}
                >
                  {label}
                </Button>
              );
            })}
          </div>
        )}

        {replayNodes.length > 0 && onSelectNode && (
          <div className="border-b border-[var(--rh-border-subtle)] px-3 py-2">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.replay.selectNode')}</span>
              <Select
                value={selectedReplayNodeValue}
                onValueChange={(v) => {
                  if (v) onSelectNode(v);
                }}
              >
                <SelectTrigger
                  aria-label={t('workflow.replay.selectNode')}
                  data-testid="replay-node-select"
                  className="h-7 text-[11.5px]"
                >
                  <SelectValue>
                    {replayNodes.find((n) => n.id === selectedReplayNodeValue)?.title ??
                      selectedReplayNodeValue}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {replayNodes.map((n) => (
                    <SelectItem key={n.id} value={n.id}>
                      {n.title} ({n.id})
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </label>
          </div>
        )}

        <Tabs value={replayTab} onValueChange={(v) => setReplayTab(v as 'input' | 'output' | 'logs')}>
          <TabsList>
            <TabsTab value="input">{t('workflow.inspector.tabInput')}</TabsTab>
            <TabsTab value="output">{t('workflow.inspector.tabOutput')}</TabsTab>
            <TabsTab value="logs">{t('workflow.inspector.tabLogs')}</TabsTab>
          </TabsList>
        </Tabs>

        <ScrollArea className="flex-1 p-3">
          <div className="flex flex-col gap-2.5">
            {replayTab === 'logs' ? (
              <CodeBlock
                code={cleanLogs}
                data-testid="replay-inspector-logs"
              />
            ) : (
              <CodeBlock
                code={stripCjkInMono(jsonPayload)}
                data-testid="replay-inspector-json"
              />
            )}

            {selectedRun?.status === 'waiting_hitl' && (
              <Button
                size="sm"
                variant="agent"
                aria-label={t('workflow.inspector.openAgentRescue')}
                data-testid="replay-open-agent-rescue"
                onClick={() => onOpenAgentRescue(selectedRun, displayNodeId)}
              >
                <BotIcon className="h-3.5 w-3.5" />
                {t('workflow.inspector.openAgentRescue')}
              </Button>
            )}
          </div>
        </ScrollArea>
      </aside>
    );
  }

  return (
    <aside
      className="rh-inspector"
      aria-label={t('workflow.inspector.authoringBadge')}
      data-testid="workflow-authoring-inspector"
    >
      <div className="rh-pane-header">
        <div className="min-w-0">
          <strong className="block truncate text-[12.5px] text-[var(--rh-text-primary)]">
            {selectedNode ? selectedNode.title : workflow.name}
          </strong>
          <div className="mono truncate text-[11px] text-[var(--rh-text-muted)]">
            {selectedNode
              ? stripCjkInMono(`node_id: ${selectedNode.id}`)
              : stripCjkInMono(`workflow_id: ${workflow.id}`)}
          </div>
        </div>
        <Badge variant="warning">{t('workflow.inspector.authoringBadge')}</Badge>
      </div>

      {!selectedNode ? (
        <div className="p-4 text-[12px] text-[var(--rh-text-muted)]">
          {t('workflow.inspector.selectHost')}
        </div>
      ) : (
        <>
          <Tabs value={authTab} onValueChange={(v) => setAuthTab(v as 'params' | 'policy' | 'output')}>
            <TabsList>
              <TabsTab value="params">{t('workflow.inspector.tabParams')}</TabsTab>
              <TabsTab value="policy">{t('workflow.inspector.tabPolicy')}</TabsTab>
              <TabsTab value="output">{t('workflow.inspector.tabOutput')}</TabsTab>
            </TabsList>
          </Tabs>

          <ScrollArea className="flex-1 p-3">
            {nodeIssues.length > 0 && (
              <Alert variant="danger" className="mb-2.5 text-[11.5px]" data-testid="inspector-node-error">
                {nodeIssues.map((iss, idx) => (
                  <div key={idx}>{iss.message}</div>
                ))}
              </Alert>
            )}

            {authTab === 'params' && (
              <div className="flex flex-col gap-2.5">
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.nodeTitle')}</span>
                  <Input
                    aria-label={t('workflow.inspector.nodeTitle')}
                    value={selectedNode.title}
                    onChange={(e) =>
                      onUpdateNode({ ...selectedNode, title: e.target.value })
                    }
                  />
                </label>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.ruleSummary')}</span>
                  <Input
                    aria-label={t('workflow.inspector.ruleSummary')}
                    value={selectedNode.ruleSummary ?? ''}
                    onChange={(e) =>
                      onUpdateNode({ ...selectedNode, ruleSummary: e.target.value })
                    }
                  />
                </label>

                {/* Block-specific schema fields */}
                {(blockMeta?.fields ?? []).map((f) => {
                  const val = selectedNode.params?.[f.key] ?? '';
                  const label = isZh ? f.labelZh : f.labelEn;
                  const setParam = (nextVal: unknown) =>
                    onUpdateNode({
                      ...selectedNode,
                      params: { ...(selectedNode.params ?? {}), [f.key]: nextVal },
                    });

                  if (f.kind === 'boolean') {
                    return (
                      <div key={f.key} className="flex items-center justify-between gap-2 py-1">
                        <span className="text-[11.5px] text-[var(--rh-text-secondary)]">{label}</span>
                        <Switch
                          checked={Boolean(val)}
                          aria-label={label}
                          onCheckedChange={(checked) => setParam(checked)}
                        />
                      </div>
                    );
                  }
                  if (f.kind === 'select' && f.options) {
                    return (
                      <label key={f.key} className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <span>{label}</span>
                        <Select value={String(val)} onValueChange={(v) => v !== null && setParam(v)}>
                          <SelectTrigger aria-label={label}>
                            <SelectValue>{String(val || f.options[0] || '')}</SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            {f.options.map((opt) => (
                              <SelectItem key={opt} value={opt}>
                                {opt || '(any)'}
                              </SelectItem>
                            ))}
                          </SelectPopup>
                        </Select>
                      </label>
                    );
                  }
                  if (f.kind === 'textarea') {
                    return (
                      <label key={f.key} className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <span>{label}</span>
                        <Textarea
                          aria-label={label}
                          className="min-h-[64px] text-[11.5px]"
                          value={String(val)}
                          onChange={(e) => setParam(e.target.value)}
                        />
                      </label>
                    );
                  }
                  return (
                    <label key={f.key} className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{label}</span>
                      <Input
                        aria-label={label}
                        data-testid={`inspector-param-${f.key}`}
                        className={f.kind === 'number' ? 'mono' : ''}
                        type={f.kind === 'number' ? 'number' : 'text'}
                        placeholder={f.placeholder}
                        value={Array.isArray(val) ? val.join(',') : String(val)}
                        onChange={(e) =>
                          setParam(f.kind === 'number' ? Number(e.target.value) : e.target.value)
                        }
                      />
                    </label>
                  );
                })}

                {/* Fallback generic expression field when block has no explicit fields or is gate */}
                {(blockMeta?.fields?.length ?? 0) === 0 && (
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('workflow.inspector.tabParams')} (JSON)</span>
                    <Textarea
                      aria-label={`${selectedNode.id} params json`}
                      className="min-h-[70px] text-[11px]"
                      value={JSON.stringify(selectedNode.params ?? {}, null, 2)}
                      onChange={(e) => {
                        try {
                          const parsed = JSON.parse(e.target.value) as Record<string, unknown>;
                          onUpdateNode({ ...selectedNode, params: parsed });
                        } catch {
                          // ignore mid-typing invalid JSON
                        }
                      }}
                    />
                  </label>
                )}

                {/* Outgoing Edges Editor */}
                <div className="mt-1 border-t border-[var(--rh-border-subtle)] pt-2.5">
                  <div className="mb-1.5 text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                    {t('workflow.inspector.edgesTitle')}
                  </div>
                  <div className="flex flex-col gap-1">
                    {workflow.edges
                      .filter((e) => e.fromNodeId === selectedNode.id)
                      .map((e) => (
                        <div
                          key={e.id}
                          className="flex items-center justify-between gap-1 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11px]"
                        >
                          <span className="mono truncate">
                            {stripCjkInMono(`${e.fromPort} -> ${e.toNodeId}`)}
                          </span>
                          <Button
                            size="xs"
                            variant="ghost"
                            aria-label={`${t('workflow.inspector.removeEdge')} ${e.id}`}
                            onClick={() => onRemoveEdge(e.id)}
                          >
                            <Trash2Icon className="h-3 w-3" />
                          </Button>
                        </div>
                      ))}
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-1.5">
                    <Select value={edgePort} onValueChange={(v) => v && setEdgePort(v)}>
                      <SelectTrigger aria-label={t('workflow.inspector.portLabel')} className="h-7 w-[92px] text-[11px]">
                        <SelectValue>{edgePort}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {(blockMeta?.ports ?? ['pass', 'fail', 'error']).map((p) => (
                          <SelectItem key={p} value={p}>
                            {p}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                    <Select value={edgeTarget} onValueChange={(v) => v && setEdgeTarget(v)}>
                      <SelectTrigger aria-label={t('workflow.inspector.targetNodeLabel')} className="h-7 flex-1 text-[11px]">
                        <SelectValue>{edgeTarget || '-'}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {workflow.nodes.map((n) => (
                          <SelectItem key={n.id} value={n.id}>
                            {n.id}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                    <Button
                      size="xs"
                      variant="outline"
                      aria-label={t('workflow.inspector.addEdge')}
                      data-testid="inspector-add-edge-btn"
                      onClick={() => {
                        if (edgeTarget) onAddEdge(selectedNode.id, edgePort, edgeTarget);
                      }}
                    >
                      <Link2Icon className="h-3 w-3" />
                      {t('workflow.inspector.addEdge')}
                    </Button>
                  </div>
                </div>

                <Button
                  size="xs"
                  variant="danger"
                  aria-label={`${t('workflow.action.deleteNode')} ${selectedNode.id}`}
                  data-testid="inspector-delete-node-btn"
                  onClick={() => onDeleteNode(selectedNode.id)}
                >
                  <Trash2Icon className="h-3 w-3" />
                  {t('workflow.action.deleteNode')}
                </Button>
              </div>
            )}

            {authTab === 'policy' && (
              <div className="flex flex-col gap-2.5">
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.policy.timeout')}</span>
                  <Input
                    type="number"
                    aria-label={t('workflow.policy.timeout')}
                    data-testid="policy-timeout-input"
                    className="mono"
                    value={String(selectedNode.policy?.timeoutSec ?? 30)}
                    onChange={(e) => {
                      const policy: ExecPolicy = {
                        ...(selectedNode.policy ?? {}),
                        timeoutSec: Number(e.target.value) || 0,
                      };
                      onUpdateNode({ ...selectedNode, policy });
                    }}
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.policy.retries')}</span>
                  <Input
                    type="number"
                    aria-label={t('workflow.policy.retries')}
                    data-testid="policy-retries-input"
                    className="mono"
                    value={String(selectedNode.policy?.retries ?? 0)}
                    onChange={(e) => {
                      const policy: ExecPolicy = {
                        ...(selectedNode.policy ?? {}),
                        retries: Math.max(0, Number(e.target.value) || 0),
                      };
                      onUpdateNode({ ...selectedNode, policy });
                    }}
                  />
                </label>
                <div className="flex items-center justify-between py-1">
                  <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                    {t('workflow.policy.disabled')}
                  </span>
                  <Switch
                    checked={Boolean(selectedNode.policy?.disabled)}
                    aria-label={t('workflow.policy.disabled')}
                    data-testid="policy-disabled-switch"
                    onCheckedChange={(checked) => {
                      const policy: ExecPolicy = {
                        ...(selectedNode.policy ?? {}),
                        disabled: checked,
                      };
                      onUpdateNode({ ...selectedNode, policy });
                    }}
                  />
                </div>
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.policy.failAction')}</span>
                  <Select
                    value={selectedNode.policy?.onFail ?? 'stop'}
                    onValueChange={(v) => {
                      if (!v) return;
                      const policy: ExecPolicy = {
                        ...(selectedNode.policy ?? {}),
                        onFail: v,
                      };
                      onUpdateNode({ ...selectedNode, policy });
                    }}
                  >
                    <SelectTrigger aria-label={t('workflow.policy.failAction')} data-testid="policy-onfail-select">
                      <SelectValue>
                        {selectedNode.policy?.onFail === 'continue'
                          ? t('workflow.policy.continue')
                          : selectedNode.policy?.onFail === 'error_port'
                            ? t('workflow.policy.errorPort')
                            : t('workflow.policy.stop')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      <SelectItem value="stop">{t('workflow.policy.stop')}</SelectItem>
                      <SelectItem value="continue">{t('workflow.policy.continue')}</SelectItem>
                      <SelectItem value="error_port">{t('workflow.policy.errorPort')}</SelectItem>
                    </SelectPopup>
                  </Select>
                </label>
              </div>
            )}

            {authTab === 'output' && (
              <div className="flex flex-col gap-2">
                <CodeBlock
                  code={stripCjkInMono(
                    JSON.stringify(
                      activeStep?.output ?? {
                        nodeId: selectedNode.id,
                        status: 'ready',
                      },
                      null,
                      2,
                    ),
                  )}
                />
              </div>
            )}
          </ScrollArea>
        </>
      )}
    </aside>
  );
}
