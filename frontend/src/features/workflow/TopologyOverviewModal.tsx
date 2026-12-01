import { ArrowUpRightIcon, Loader2, NetworkIcon } from 'lucide-react';
import * as React from 'react';
import { lazy, Suspense, useEffect, useState } from 'react';
import {
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
} from '@/components/ui';
import type { HostRecord } from '@/lib/bridge';
import { hasCjk, translate } from '@/lib/i18n';
import type {
  BlockMeta,
  CustomNodeDef,
  RunDetail,
  ValidationIssue,
  WorkflowAgentHandoffPayload,
  WorkflowDefinition,
} from '@/lib/workflow-types';
import { isZhLocale, localizeWorkflowName, localizeWorkflowText } from './workflowLocalization';

// On-demand lazy escape hatch: keeps vendor-xyflow & vendor-elk 100% detached from
// cold start and from the default Live Runbook view until the user opens Topology Overview.
const LazyWorkflowCanvas = lazy(() =>
  import('./WorkflowCanvas').then((m) => ({ default: m.WorkflowCanvas })),
);

export interface TopologyOverviewModalProps {
  open: boolean;
  locale: string;
  workflow: WorkflowDefinition | null;
  blocks: BlockMeta[];
  customNodes?: CustomNodeDef[];
  hosts?: HostRecord[];
  selectedNodeId: string;
  selectedRun: RunDetail | null;
  validationIssues: ValidationIssue[];
  onOpenChange: (open: boolean) => void;
  onJumpToNode: (nodeId: string) => void;
  onRerunFromNode?: (run: RunDetail, nodeId: string) => void;
  onOpenAgentRescue: (payload: WorkflowAgentHandoffPayload) => void;
}

function tSafe(locale: string, key: string, zhFallback: string, enFallback: string): string {
  const translated = translate(locale, key);
  if (translated && translated !== key) return translated;
  return isZhLocale(locale) ? zhFallback : enFallback;
}

export function TopologyOverviewModal({
  open,
  locale,
  workflow,
  blocks,
  customNodes,
  hosts,
  selectedNodeId,
  selectedRun,
  validationIssues,
  onOpenChange,
  onJumpToNode,
  onRerunFromNode,
  onOpenAgentRescue,
}: TopologyOverviewModalProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const [focusedNodeId, setFocusedNodeId] = useState(selectedNodeId);

  useEffect(() => {
    if (open) {
      setFocusedNodeId(selectedNodeId || workflow?.nodes[0]?.id || '');
    }
  }, [open, selectedNodeId, workflow]);

  // WorkflowWorkspace passes displayedWorkflow (which switches to selectedRun.definitionSnapshot
  // only when viewing a historical snapshot). Keep the modal scoped strictly to the passed workflow
  // so a prior cross-workflow run never overwrites the active workflow topology.
  const activeWorkflow = workflow;
  const matchingRun =
    selectedRun && activeWorkflow && selectedRun.workflowId === activeWorkflow.id
      ? selectedRun
      : null;

  const focusedNode = activeWorkflow?.nodes.find((n) => n.id === focusedNodeId) ?? null;

  const closeLabelText = tSafe(locale, 'core.agent.capsModal.close', '关闭', 'Close');
  const titleText = tSafe(
    locale,
    'workflow.runbook.topologyTitle',
    '只读拓扑总览',
    'Read-Only Topology Overview',
  );
  const subtitleText = tSafe(
    locale,
    'workflow.runbook.topologyDesc',
    '按需加载完整有向拓扑视图用于宏观核查分支与并行结构；点击任意节点后可一键定位回活剧本编辑。',
    'On-demand read-only graph view to inspect branches, batches, and retry loops; select any step to jump back to the Live Runbook.',
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup
        className="h-[min(78vh,680px)] w-[min(94vw,1120px)] max-w-[1120px]"
        closeLabel={closeLabelText}
        data-testid="workflow-topology-modal"
      >
        <DialogHeader>
          <div className="flex flex-wrap items-center gap-2">
            <NetworkIcon className="h-4 w-4 text-[var(--rh-primary)]" />
            <DialogTitle>{titleText}</DialogTitle>
            {activeWorkflow && (
              <Badge variant="neutral">
                {localizeWorkflowName(activeWorkflow, locale)}
              </Badge>
            )}
            {activeWorkflow && (
              <Badge variant="primary" className="gap-1">
                <span className="mono">{activeWorkflow.nodes.length}</span>
                <span>{isZh ? '步' : 'steps'}</span>
                <span aria-hidden="true">·</span>
                <span className="mono">{activeWorkflow.edges.length}</span>
                <span>{isZh ? '边' : 'edges'}</span>
              </Badge>
            )}
            <Badge variant="warning">
              {tSafe(locale, 'workflow.runbook.topologyReadOnlyBadge', '只读视图', 'Read-only')}
            </Badge>
          </div>
          <DialogDescription>{subtitleText}</DialogDescription>
        </DialogHeader>

        <div className="relative flex min-h-0 flex-1 overflow-hidden bg-[var(--rh-bg-canvas)]">
          {open && activeWorkflow ? (
            <Suspense
              fallback={
                <div
                  className="flex flex-1 flex-col items-center justify-center gap-2 text-[12px] text-[var(--rh-text-muted)]"
                  data-testid="workflow-topology-loading"
                >
                  <Loader2 className="h-4 w-4 animate-spin text-[var(--rh-primary)]" />
                  <span>
                    {tSafe(
                      locale,
                      'workflow.runbook.topologyLoading',
                      '正在按需加载拓扑画布引擎…',
                      'Loading topology canvas on demand...',
                    )}
                  </span>
                </div>
              }
            >
              <LazyWorkflowCanvas
                locale={locale}
                subView="replay"
                workflow={activeWorkflow}
                blocks={blocks}
                customNodes={customNodes}
                hosts={hosts}
                selectedNodeId={focusedNodeId}
                selectedRun={matchingRun}
                validationIssues={validationIssues}
                onSelectNode={(nid) => setFocusedNodeId(nid)}
                onRerunFromNode={onRerunFromNode}
                onOpenAgentRescue={onOpenAgentRescue}
              />
            </Suspense>
          ) : null}
        </div>

        <DialogFooter className="justify-between">
          <div className="flex min-w-0 items-center gap-2 text-[12px] text-[var(--rh-text-secondary)]">
            {focusedNode ? (
              <>
                <span className="truncate font-medium text-[var(--rh-text-primary)]">
                  {localizeWorkflowText(focusedNode.label || focusedNode.id, locale)}
                </span>
                {hasCjk(focusedNode.id) ? (
                  <span className="rounded bg-[var(--rh-bg-muted)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-muted)]">
                    {focusedNode.id}
                  </span>
                ) : (
                  <code className="mono rounded bg-[var(--rh-bg-muted)] px-1.5 py-0.5 text-[11px] text-[var(--rh-text-muted)]">
                    {focusedNode.id}
                  </code>
                )}
              </>
            ) : (
              <span>
                {isZh ? '点击画布中任意步骤以选中并定位' : 'Click any step in the topology to locate it'}
              </span>
            )}
          </div>
          <div className="flex items-center gap-2">
            {focusedNode && (
              <Button
                size="xs"
                variant="primary"
                data-testid="topology-jump-to-step-btn"
                onClick={() => {
                  onJumpToNode(focusedNode.id);
                  onOpenChange(false);
                }}
              >
                <ArrowUpRightIcon className="h-3.5 w-3.5" />
                {tSafe(
                  locale,
                  'workflow.runbook.topologyJumpToStep',
                  '定位到活剧本步骤',
                  'Jump to Step',
                )}
              </Button>
            )}
            <Button
              size="xs"
              variant="outline"
              data-testid="topology-close-btn"
              onClick={() => onOpenChange(false)}
            >
              {closeLabelText}
            </Button>
          </div>
        </DialogFooter>
      </DialogPopup>
    </Dialog>
  );
}
