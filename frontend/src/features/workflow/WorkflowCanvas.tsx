import { ArrowRightIcon, BotIcon, CopyIcon, RotateCcwIcon } from 'lucide-react';
import type * as React from 'react';
import {
  Alert,
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type {
  BlockMeta,
  RunDetail,
  ValidationIssue,
  WorkflowDefinition,
  WorkflowNode,
} from '@/lib/workflow-types';

export interface WorkflowCanvasProps {
  locale: string;
  subView: 'canvas' | 'replay';
  workflow: WorkflowDefinition;
  blocks: BlockMeta[];
  hosts: HostRecord[];
  selectedHostIds: string[];
  selectedNodeId: string;
  selectedRun: RunDetail | null;
  zoomPct: number;
  validationIssues: ValidationIssue[];
  onSelectNode: (nodeId: string) => void;
  onToggleTargetHost: (hostId: string) => void;
  onDropBlock: (blockType: string) => void;
  onRetryRunHost: (runId: string, hostId: string) => void;
  onOpenAgentRescue: (run: RunDetail, nodeId: string) => void;
  onCopyRefund: (text: string) => void;
}

export function WorkflowCanvas({
  locale,
  subView,
  workflow,
  blocks,
  hosts,
  selectedHostIds,
  selectedNodeId,
  selectedRun,
  zoomPct,
  validationIssues,
  onSelectNode,
  onToggleTargetHost,
  onDropBlock,
  onRetryRunHost,
  onOpenAgentRescue,
  onCopyRefund,
}: WorkflowCanvasProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = locale.toLowerCase().startsWith('zh');
  const blockByType = new Map(blocks.map((b) => [b.type, b]));

  const headClass = (cat?: BlockMeta['category']): string => {
    switch (cat) {
      case 'scope':
        return 'wf-node-head is-scope';
      case 'inspect':
        return 'wf-node-head is-inspect';
      case 'gate':
        return 'wf-node-head is-gate';
      case 'action':
        return 'wf-node-head is-action';
      case 'agent':
        return 'wf-node-head is-agent';
      default:
        return 'wf-node-head';
    }
  };

  const riskBadgeVariant = (risk?: BlockMeta['riskBadge']) => {
    switch (risk) {
      case 'read-only':
        return 'primary';
      case 'gate':
        return 'warning';
      case 'remote-write':
        return 'danger';
      case 'ai':
        return 'agent';
      default:
        return 'neutral';
    }
  };

  const riskLabel = (risk?: BlockMeta['riskBadge']) => {
    switch (risk) {
      case 'trigger':
        return t('workflow.risk.trigger');
      case 'scope':
        return t('workflow.risk.scope');
      case 'read-only':
        return t('workflow.risk.readonly');
      case 'gate':
        return t('workflow.risk.gate');
      case 'remote-write':
        return t('workflow.risk.write');
      case 'ai':
        return t('workflow.risk.ai');
      default:
        return t('workflow.risk.trigger');
    }
  };

  const renderNodeCard = (node: WorkflowNode) => {
    const meta = blockByType.get(node.blockType);
    const isSelected = selectedNodeId === node.id;
    const stepLog =
      subView === 'replay' && selectedRun?.workflowId === workflow.id
        ? (selectedRun.steps ?? []).find((s) => s.nodeId === node.id)
        : undefined;
    const hasErrorPort = Boolean(meta?.ports.includes('error'));
    const isDualGate = Boolean(meta?.ports.includes('fail') && meta?.ports.includes('pass'));

    let footStatus = 'READY';
    let footTone: 'neutral' | 'success' | 'warning' | 'danger' | 'agent' = 'neutral';
    if (node.policy?.disabled) {
      footStatus = 'SKIPPED';
      footTone = 'warning';
    } else if (stepLog) {
      footStatus = stepLog.status.toUpperCase();
      footTone =
        stepLog.status === 'pass'
          ? 'success'
          : stepLog.status === 'waiting_hitl' || stepLog.status === 'waiting_gate'
            ? 'agent'
            : 'danger';
    } else if (isDualGate) {
      footStatus = 'PASS/FAIL';
      footTone = 'warning';
    } else if (hasErrorPort) {
      footStatus = 'ERR_PORT';
      footTone = 'agent';
    }

    return (
      <article
        key={node.id}
        className={isSelected ? 'wf-node is-selected' : 'wf-node'}
        data-testid={`wf-node-${node.id}`}
      >
        <button
          type="button"
          className="w-full cursor-pointer text-left"
          aria-label={`Select node ${node.title} (${node.id})`}
          onClick={() => onSelectNode(node.id)}
        >
          <div className={headClass(meta?.category)}>
            <strong className="min-w-0 truncate text-[12px] text-[var(--rh-text-primary)]">
              {node.title}
            </strong>
            <Badge variant={riskBadgeVariant(meta?.riskBadge)} className="shrink-0 text-[10px]">
              {riskLabel(meta?.riskBadge)}
            </Badge>
          </div>
          <div className="wf-node-mid truncate">
            {node.ruleSummary || ((isZh ? meta?.summaryZh : meta?.summaryEn) ?? meta?.summaryEn ?? node.blockType)}
          </div>
          <div className="wf-node-foot">
            <span className="mono truncate text-[var(--rh-text-muted)]">
              {stripCjkInMono(node.id) || node.id}
            </span>
            <Badge variant={footTone} className="mono text-[10px]">
              {footStatus}
            </Badge>
          </div>
        </button>
      </article>
    );
  };

  return (
    <section
      className="wf-canvas"
      aria-label={t('workflow.tab.canvas')}
      data-testid="workflow-canvas"
      onDragOver={(e) => e.preventDefault()}
      onDrop={(e) => {
        const blockType = e.dataTransfer?.getData('application/x-routehelm-block');
        if (blockType) {
          e.preventDefault();
          onDropBlock(blockType);
        }
      }}
    >
      {/* Validation Banner */}
      {validationIssues.length > 0 && (
        <Alert variant="danger" data-testid="workflow-validation-alert">
          <div className="flex flex-col gap-0.5 text-[12px]">
            {validationIssues.map((iss, idx) => (
              <div key={idx}>{iss.message}</div>
            ))}
          </div>
        </Alert>
      )}

      {/* Target Hosts Pill Selector */}
      <div className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5">
        <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
          {t('workflow.multihost.targets')}:
        </span>
        {hosts.map((h) => {
          const active = selectedHostIds.includes(h.id);
          return (
            <Button
              key={h.id}
              size="xs"
              variant={active ? 'primary' : 'outline'}
              aria-label={`Toggle target host ${h.name || h.id}`}
              data-testid={`wf-target-host-${h.id}`}
              onClick={() => onToggleTargetHost(h.id)}
            >
              {h.name || h.id}
            </Button>
          );
        })}
      </div>

      {/* Authoring DAG Node Chain */}
      {subView === 'canvas' && (
        <div
          className="wf-chain"
          style={{
            transform: zoomPct === 100 ? undefined : `scale(${zoomPct / 100})`,
            transformOrigin: 'top left',
          }}
          data-testid="workflow-dag-chain"
        >
          {workflow.nodes.map((node, idx) => (
            <div key={node.id} className="flex items-center gap-2">
              {renderNodeCard(node)}
              {idx < workflow.nodes.length - 1 && (
                <div className="wf-conn" aria-hidden="true">
                  <ArrowRightIcon className="h-3.5 w-3.5" />
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {/* Multi-Host Replay Matrix */}
      {subView === 'replay' && (
        <div className="flex flex-col gap-3" data-testid="workflow-replay-matrix">
          {(() => {
            const replayNodes =
              selectedRun?.definitionSnapshot?.nodes?.length
                ? selectedRun.definitionSnapshot.nodes
                : workflow.nodes;
            const steps = selectedRun?.steps ?? [];
            if (replayNodes.length === 0) return null;
            return (
              <div
                className="flex flex-wrap items-center gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5"
                data-testid="replay-node-selector"
              >
                <span className="text-[11.5px] font-medium text-[var(--rh-text-secondary)]">
                  {t('workflow.replay.selectNode')}:
                </span>
                {replayNodes.map((n) => {
                  const nodeSteps = steps.filter((s) => s.nodeId === n.id);
                  const active = (selectedNodeId || replayNodes[0]?.id) === n.id;
                  const statusTone = nodeSteps.some(
                    (s) => s.status === 'fail' || s.status === 'error' || s.status === 'circuit_broken',
                  )
                    ? 'danger'
                    : nodeSteps.some((s) => s.status === 'waiting_hitl' || s.status === 'waiting_gate')
                      ? 'agent'
                      : nodeSteps.some((s) => s.status === 'pass')
                        ? 'success'
                        : 'neutral';
                  return (
                    <Button
                      key={n.id}
                      size="xs"
                      variant={active ? 'primary' : 'outline'}
                      aria-label={`${t('workflow.replay.selectNode')} ${n.title} (${n.id})`}
                      data-testid={`replay-node-btn-${n.id}`}
                      onClick={() => onSelectNode(n.id)}
                    >
                      <span>{n.title}</span>
                      {nodeSteps.length > 0 && (
                        <Badge variant={statusTone} className="mono text-[9.5px]">
                          {nodeSteps[0].status.toUpperCase()}
                        </Badge>
                      )}
                    </Button>
                  );
                })}
              </div>
            );
          })()}

          {!selectedRun ? (
            <Card className="p-5 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('workflow.replay.emptyRuns')}
            </Card>
          ) : (
            <Card>
              <CardHeader>
                <CardTitle>
                  {t('workflow.replay.matrixTitle')} ·{' '}
                  <span className="mono">{stripCjkInMono(selectedRun.id)}</span>
                </CardTitle>
                <Badge
                  variant={
                    selectedRun.status === 'passed'
                      ? 'success'
                      : selectedRun.status === 'waiting_hitl'
                        ? 'agent'
                        : 'warning'
                  }
                  className="mono"
                >
                  {selectedRun.mode.toUpperCase()} · {selectedRun.status.toUpperCase()}
                </Badge>
              </CardHeader>
              <CardContent className="flex flex-col gap-2">
                {(selectedRun.hostIds ?? []).map((hid, idx) => {
                  const hs = selectedRun.hostStates?.[hid];
                  if (!hs) return null;
                  const stageLabel =
                    hs.stage === 'canary'
                      ? t('workflow.replay.stageCanary')
                      : hs.stage === 'rollout'
                        ? t('workflow.replay.stageRollout')
                        : `#${idx + 1}`;
                  const borderColor =
                    hs.status === 'pass'
                      ? 'var(--rh-success)'
                      : hs.status === 'waiting_hitl'
                        ? 'var(--rh-agent)'
                        : hs.status === 'skipped'
                          ? 'var(--rh-border-default)'
                          : 'var(--rh-danger)';
                  const refund = hs.refundEvidence ?? selectedRun.refundEvidence?.[hid];
                  return (
                    <div
                      key={hid}
                      className="rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2.5"
                      style={{ borderLeft: `3px solid ${borderColor}` }}
                      data-testid={`replay-host-row-${hid}`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <strong className="text-[12.5px] text-[var(--rh-text-primary)]">
                          {stageLabel}: {hs.hostName || hid}
                        </strong>
                        <div className="flex items-center gap-1.5">
                          <Badge
                            variant={
                              hs.status === 'pass'
                                ? 'success'
                                : hs.status === 'waiting_hitl'
                                  ? 'agent'
                                  : hs.status === 'skipped'
                                    ? 'neutral'
                                    : 'danger'
                            }
                            className="mono"
                          >
                            {hs.status.toUpperCase()}
                            {hs.durationMs > 0 ? ` ${(hs.durationMs / 1000).toFixed(1)}s` : ''}
                          </Badge>
                          {(hs.status === 'fail' || hs.status === 'rolled_back' || hs.status === 'aborted') && (
                            <Button
                              size="xs"
                              variant="outline"
                              aria-label={`${t('workflow.replay.retryHost')} ${hs.hostName}`}
                              data-testid={`replay-retry-host-${hid}`}
                              onClick={() => onRetryRunHost(selectedRun.id, hid)}
                            >
                              <RotateCcwIcon className="h-3 w-3" />
                              {t('workflow.replay.retryHost')}
                            </Button>
                          )}
                          {hs.status === 'waiting_hitl' && (
                            <Button
                              size="xs"
                              variant="agent"
                              aria-label={`${t('workflow.inspector.openAgentRescue')} ${hs.hostName}`}
                              onClick={() => onOpenAgentRescue(selectedRun, hs.pendingNodeId || '')}
                            >
                              <BotIcon className="h-3 w-3" />
                              {t('workflow.inspector.openAgentRescue')}
                            </Button>
                          )}
                          {refund?.plainText && (
                            <Button
                              size="xs"
                              variant="outline"
                              aria-label={`${t('workflow.replay.copyRefund')} ${hs.hostName}`}
                              data-testid={`replay-copy-refund-${hid}`}
                              onClick={() => onCopyRefund(refund.plainText)}
                            >
                              <CopyIcon className="h-3 w-3" />
                              {t('workflow.replay.copyRefund')}
                            </Button>
                          )}
                        </div>
                      </div>
                      <div className="mt-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                        {hs.summary || hs.error}
                      </div>
                    </div>
                  );
                })}
              </CardContent>
            </Card>
          )}
        </div>
      )}
    </section>
  );
}
