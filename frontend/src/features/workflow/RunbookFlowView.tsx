import { AlertTriangleIcon, ChevronRightIcon, PlusIcon } from 'lucide-react';
import type * as React from 'react';
import { memo, useMemo } from 'react';
import { Badge, Button, cn } from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk, translate } from '@/lib/i18n';
import type {
  BlockMeta,
  CustomNodeDef,
  ResolvedHostTarget,
  StepExecutionPlan,
  ValidationIssue,
  WorkflowDefinition,
  WorkflowNode,
} from '@/lib/workflow-types';
import {
  definitionToRunbook,
  groupRunbookStepsByZone,
  summarizeRunbookStep,
  type RunbookZoneKind,
} from './runbookAdapter';
import { isZhLocale, localizeWorkflowText } from './workflowLocalization';

export interface RunbookFlowViewProps {
  locale: string;
  workflow: WorkflowDefinition;
  blocks?: BlockMeta[];
  customNodes?: CustomNodeDef[];
  hosts: HostRecord[];
  resolvedPrimaryHosts?: ResolvedHostTarget[];
  plansByNodeId?: Record<string, StepExecutionPlan>;
  selectedNodeId?: string;
  validationIssues?: ValidationIssue[];
  readOnly?: boolean;
  onOpenStepDetail: (nodeId: string) => void;
  onOpenAddStep?: () => void;
}

const EMPTY_PLANS: Record<string, StepExecutionPlan> = {};

/**
 * Returns the ordered, user-facing action steps for the v6.1 minimalist zone view.
 * Excludes invisible trigger nodes and pure container wrappers (`logic.batch`) whose children are already listed.
 */
export function getOrderedActionSteps(
  workflow: WorkflowDefinition,
  locale: string,
): WorkflowNode[] {
  const tree = definitionToRunbook(workflow, { includeTriggers: false, locale });
  const nodeById = new Map(workflow.nodes.map((n) => [n.id, n]));
  const batchIdsWithChildren = new Set<string>();
  for (const n of workflow.nodes) {
    if (n.parentId) {
      batchIdsWithChildren.add(n.parentId);
    }
  }

  const ordered: WorkflowNode[] = [];
  const seen = new Set<string>();

  for (const nid of tree.flatNodeOrder) {
    const node = nodeById.get(nid);
    if (!node || seen.has(node.id)) continue;
    if (node.type === 'trigger.form' || node.type === 'trigger.cron') continue;
    if (node.type === 'logic.batch' && batchIdsWithChildren.has(node.id)) continue;
    seen.add(node.id);
    ordered.push(node);
  }

  for (const node of workflow.nodes) {
    if (seen.has(node.id)) continue;
    if (node.type === 'trigger.form' || node.type === 'trigger.cron') continue;
    if (node.type === 'logic.batch' && batchIdsWithChildren.has(node.id)) continue;
    seen.add(node.id);
    ordered.push(node);
  }

  return ordered;
}

function zoneAccentClass(kind: RunbookZoneKind): string {
  switch (kind) {
    case 'primary':
      return 'border-l-[3px] border-l-[var(--rh-primary)]';
    case 'override':
      return 'border-l-[3px] border-l-[var(--rh-warning)]';
    case 'local':
      return 'border-l-[3px] border-l-[var(--rh-agent)]';
    case 'api':
      return 'border-l-[3px] border-l-[var(--rh-success)]';
    case 'ai':
      return 'border-l-[3px] border-l-[var(--rh-agent)]';
    case 'control':
    default:
      return 'border-l-[3px] border-l-[var(--rh-border-strong)]';
  }
}

function resolveStepBadge(
  node: WorkflowNode,
  plan: StepExecutionPlan | undefined,
  requiresConfirm: boolean,
  isZh: boolean,
): { label: string; variant: 'agent' | 'warning' | 'primary' | 'neutral' | 'success' } {
  if (node.type === 'ai.step' || plan?.targetKind === 'ai') {
    return { label: isZh ? 'AI 判断' : 'AI Judge', variant: 'agent' };
  }
  if (node.type === 'hitl.approve') {
    return { label: isZh ? '停顿' : 'Pause', variant: 'neutral' };
  }
  if (
    plan?.targetKind === 'local' ||
    node.target === 'local' ||
    node.type === 'local.exec'
  ) {
    return { label: isZh ? '本机' : 'Local', variant: 'primary' };
  }
  if (
    plan?.riskLevel === 'write_confirm' ||
    plan?.requiresApproval ||
    requiresConfirm
  ) {
    return { label: isZh ? '变更' : 'Write', variant: 'warning' };
  }
  return { label: isZh ? '只读' : 'Read-only', variant: 'success' };
}

/**
 * Wave 25 v6.1 Minimalist Environment-Grouped Playbook Step List.
 * - Groups steps by execution environment (`primary`, `override`, `local`, `api`, `ai`, `control`).
 * - Each row shows ONLY step number, title, 1-line plain summary, and risk/AI badge.
 * - ZERO default-expanded code walls, ZERO inline forms, ZERO between-card buttons, ZERO right outline rail.
 * - Clicking any row opens `StepDetailModal`; single bottom `+ Add Step` opens Modal E (`InlineStepPicker`).
 */
function RunbookFlowViewImpl({
  locale,
  workflow,
  customNodes = [],
  hosts,
  resolvedPrimaryHosts,
  plansByNodeId = EMPTY_PLANS,
  selectedNodeId = '',
  validationIssues = [],
  readOnly = false,
  onOpenStepDetail,
  onOpenAddStep,
}: RunbookFlowViewProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const t = (k: string) => translate(locale, k);

  const actionSteps = useMemo(
    () => getOrderedActionSteps(workflow, locale),
    [workflow, locale],
  );

  const zones = useMemo(
    () =>
      groupRunbookStepsByZone(actionSteps, plansByNodeId, workflow, {
        locale,
        resolvedPrimaryHosts,
        hosts,
      }),
    [actionSteps, plansByNodeId, workflow, locale, resolvedPrimaryHosts, hosts],
  );

  const issuesByNodeId = useMemo(() => {
    const map = new Map<string, ValidationIssue[]>();
    for (const iss of validationIssues) {
      if (!iss.nodeId) continue;
      const list = map.get(iss.nodeId) ?? [];
      list.push(iss);
      map.set(iss.nodeId, list);
    }
    return map;
  }, [validationIssues]);

  return (
    <div className="flex flex-col gap-4" data-testid="runbook-flow-view">
      {actionSteps.length === 0 ? (
        <div
          className="rounded-xl border border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-elevated)] px-5 py-12 text-center text-[12.5px] leading-relaxed text-[var(--rh-text-muted)]"
          data-testid="runbook-empty-state"
        >
          {isZh ? (
            <>
              还没有步骤，点下方「添加步骤」，或在右侧 AI 助手里输入{' '}
              <code className="mono font-semibold text-[var(--rh-primary)]">/flow</code>{' '}
              从聊天固化
            </>
          ) : (
            <>
              No steps yet. Click Add Step below, or type{' '}
              <code className="mono font-semibold text-[var(--rh-primary)]">/flow</code> in the
              AI Assistant to distill a conversation.
            </>
          )}
        </div>
      ) : (
        <div className="flex flex-col gap-3.5" data-testid="runbook-zones-container">
          {zones.map((zone, zIdx) => {
            const safeMonoMeta =
              zone.monoMeta && !hasCjk(zone.monoMeta) ? zone.monoMeta : '';
            return (
              <section
                key={`${zone.key}-${zIdx}`}
                data-testid={`runbook-zone-${zone.zoneKind}-${zIdx}`}
                data-zone-kind={zone.zoneKind}
                className={cn(
                  'overflow-hidden rounded-xl border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-elevated)]',
                  zoneAccentClass(zone.zoneKind),
                )}
              >
                <div className="flex items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-panel)] px-4 py-2 text-[11.5px]">
                  <span className="min-w-0 truncate font-medium text-[var(--rh-text-primary)]">
                    {zone.title}
                  </span>
                  {safeMonoMeta ? (
                    <span className="mono shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                      {safeMonoMeta}
                    </span>
                  ) : zone.meta ? (
                    <span className="shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                      {zone.meta}
                    </span>
                  ) : null}
                </div>

                <div className="divide-y divide-[var(--rh-border-subtle)]">
                  {zone.items.map(({ node, stepNumber, plan }) => {
                    const summary = summarizeRunbookStep(node, {
                      locale,
                      customNodes,
                      hosts,
                    });
                    const rawShort =
                      plan?.actionSummary?.trim() || summary.primaryLine || '';
                    const shortSummary = rawShort
                      ? localizeWorkflowText(rawShort, locale)
                      : '';
                    const badge = resolveStepBadge(
                      node,
                      plan,
                      summary.requiresConfirm,
                      isZh,
                    );
                    const nodeIssues = issuesByNodeId.get(node.id) ?? [];
                    const continueOnFail = node.policy?.onFail === 'continue';
                    const isSelected = selectedNodeId === node.id;

                    return (
                      <button
                        key={node.id}
                        type="button"
                        data-testid={`runbook-step-row-${node.id}`}
                        data-step-node-id={node.id}
                        onClick={() => onOpenStepDetail(node.id)}
                        className={cn(
                          'group flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-[var(--rh-bg-subtle)]',
                          isSelected && 'bg-[var(--rh-primary-soft)]/30',
                        )}
                      >
                        <div className="flex min-w-0 flex-1 items-center gap-3">
                          <span className="mono inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-base)] text-[11px] font-medium text-[var(--rh-text-muted)]">
                            {stepNumber}
                          </span>
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-[13.5px] font-medium text-[var(--rh-text-primary)]">
                              {summary.title}
                            </div>
                            <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[12px] text-[var(--rh-text-muted)]">
                              <span className="min-w-0 truncate">{shortSummary}</span>
                              {continueOnFail && (
                                <span className="shrink-0 text-[11px] text-[var(--rh-text-muted)]">
                                  · {t('workflow.stepModal.onFailContinue')}
                                </span>
                              )}
                            </div>
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-2">
                          {(() => {
                            const checks = plan?.preFlightChecks ?? [];
                            if (checks.length === 0) return null;
                            const hasBlocked =
                              Boolean(plan?.probeHubUnready) ||
                              checks.some((c) => c.status === 'blocked');
                            const hasWarn = checks.some((c) => c.status === 'warn');
                            if (!hasBlocked && !hasWarn) return null;
                            return (
                              <Badge
                                variant={hasBlocked ? 'danger' : 'warning'}
                                className="gap-1 px-1.5 py-0 text-[10px]"
                                data-testid={`runbook-step-preflight-${node.id}`}
                                data-preflight-status={hasBlocked ? 'blocked' : 'warn'}
                              >
                                <AlertTriangleIcon className="h-2.5 w-2.5" />
                                <span>
                                  {hasBlocked
                                    ? t('workflow.preflight.blocked')
                                    : t('workflow.preflight.warn')}
                                </span>
                              </Badge>
                            );
                          })()}
                          {nodeIssues.length > 0 && (
                            <Badge variant="danger" className="gap-0.5 px-1.5 py-0 text-[10px]">
                              <AlertTriangleIcon className="h-2.5 w-2.5" />
                              <span className="mono">{nodeIssues.length}</span>
                            </Badge>
                          )}
                          <Badge
                            variant={badge.variant}
                            className="px-1.5 py-0.5 text-[10.5px]"
                            data-testid={`runbook-step-badge-${node.id}`}
                          >
                            {badge.label}
                          </Badge>
                          <ChevronRightIcon
                            className="h-4 w-4 shrink-0 text-[var(--rh-text-muted)] transition-transform group-hover:translate-x-0.5 group-hover:text-[var(--rh-text-primary)]"
                            aria-hidden="true"
                          />
                        </div>
                      </button>
                    );
                  })}
                </div>
              </section>
            );
          })}
        </div>
      )}

      {/* Single Clean Bottom Add Step CTA (Zero repeated between-card buttons) */}
      {!readOnly && onOpenAddStep && (
        <div className="flex justify-center pt-1 pb-8">
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="runbook-add-step-bottom-btn"
            onClick={onOpenAddStep}
            className="gap-1.5 border-dashed px-4 text-[12px] text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:text-[var(--rh-primary)]"
          >
            <PlusIcon className="h-3.5 w-3.5" />
            <span>{t('workflow.pickerV6.title')}</span>
          </Button>
        </div>
      )}
    </div>
  );
}

export const RunbookFlowView = memo(RunbookFlowViewImpl);
