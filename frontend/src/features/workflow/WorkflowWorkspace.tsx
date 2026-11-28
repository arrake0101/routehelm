import {
  BotIcon,
  LayersIcon,
  Maximize2Icon,
  MinusIcon,
  PlayIcon,
  PlusIcon,
  SaveIcon,
  Undo2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Alert, Badge, Button } from '@/components/ui';
import { HostsApi, LogsApi, WorkflowApi, type HostRecord } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';
import { validateWorkflowClient } from '@/lib/workflow-standalone';
import type {
  BlockMeta,
  OfficialTemplateMeta,
  RunDetail,
  ValidationIssue,
  WorkflowDefinition,
  WorkflowNode,
  WorkflowSeed,
} from '@/lib/workflow-types';
import { BlockPaletteDrawer } from './BlockPaletteDrawer';
import { NodeInspector } from './NodeInspector';
import { WorkflowCanvas } from './WorkflowCanvas';
import { WorkflowHub } from './WorkflowHub';

export interface WorkflowWorkspaceProps {
  locale: string;
  seed: WorkflowSeed | null;
  draftPreviewEvent?: { nonce: number; payload: Record<string, unknown> } | null;
  onClearSeed: () => void;
  onClearDraftPreview?: () => void;
  onAskAgent: (payload: { hostIds: string[]; prompt: string; workflowId?: string; nodeId?: string }) => void;
  onCronSessionsChanged?: () => void;
}

function normalizeRun(run: RunDetail): RunDetail {
  return {
    ...run,
    steps: Array.isArray(run.steps) ? run.steps : [],
    hostIds: Array.isArray(run.hostIds) ? run.hostIds : [],
    hostStates: run.hostStates ?? {},
  };
}

export function WorkflowWorkspace({
  locale,
  seed,
  draftPreviewEvent,
  onClearSeed,
  onClearDraftPreview,
  onAskAgent,
  onCronSessionsChanged,
}: WorkflowWorkspaceProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = locale.toLowerCase().startsWith('zh');

  const [subView, setSubView] = useState<'hub' | 'canvas' | 'replay'>('hub');
  const [blocks, setBlocks] = useState<BlockMeta[]>([]);
  const [templates, setTemplates] = useState<OfficialTemplateMeta[]>([]);
  const [workflows, setWorkflows] = useState<WorkflowDefinition[]>([]);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [runs, setRuns] = useState<RunDetail[]>([]);

  const [activeWorkflow, setActiveWorkflow] = useState<WorkflowDefinition | null>(null);
  const [draftBackup, setDraftBackup] = useState<WorkflowDefinition | null>(null);
  const [draftBannerText, setDraftBannerText] = useState('');
  const [selectedNodeId, setSelectedNodeId] = useState('');
  const [selectedHostIds, setSelectedHostIds] = useState<string[]>([]);
  const [selectedRun, setSelectedRun] = useState<RunDetail | null>(null);
  const [paletteOpen, setPaletteOpen] = useState(true);
  const [zoomPct, setZoomPct] = useState(100);
  const [validationIssues, setValidationIssues] = useState<ValidationIssue[]>([]);
  const [errorMsg, setErrorMsg] = useState('');

  const selectedHostIdsRef = useRef(selectedHostIds);
  selectedHostIdsRef.current = selectedHostIds;
  const onClearSeedRef = useRef(onClearSeed);
  onClearSeedRef.current = onClearSeed;
  const onClearDraftPreviewRef = useRef(onClearDraftPreview);
  onClearDraftPreviewRef.current = onClearDraftPreview;
  const onCronSessionsChangedRef = useRef(onCronSessionsChanged);
  onCronSessionsChangedRef.current = onCronSessionsChanged;
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const lastAppliedSeedNonceRef = useRef<number | null>(null);
  const lastAppliedDraftNonceRef = useRef<number | null>(null);

  const reloadAll = useCallback(async () => {
    try {
      const [blks, tpls, wfs, hList, rList] = await Promise.all([
        WorkflowApi.listBlocks(),
        WorkflowApi.listTemplates(),
        WorkflowApi.listWorkflows(),
        HostsApi.list(),
        WorkflowApi.listRuns('', 30),
      ]);
      const normalizedRuns = rList.map(normalizeRun);
      setBlocks(blks);
      setTemplates(tpls);
      setWorkflows(wfs);
      setHosts(hList);
      setRuns(normalizedRuns);
      setSelectedHostIds((prev) =>
        prev.length > 0 ? prev : hList.slice(0, 1).map((h) => h.id),
      );
      if (normalizedRuns.length > 0) {
        const detail = await WorkflowApi.getRunDetail(normalizedRuns[0].id)
          .then(normalizeRun)
          .catch(() => normalizedRuns[0]);
        setSelectedRun((prev) => prev ?? detail);
      }
      setActiveWorkflow((prev) => prev ?? wfs[0] ?? tpls[0]?.definition ?? null);
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    void reloadAll();
    const unsub = LogsApi.subscribe((ev, data) => {
      if (ev === 'workflow:run_updated' && data) {
        const run = normalizeRun(data as RunDetail);
        setSelectedRun(run);
        setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
      } else if (ev === 'workflow:event') {
        void WorkflowApi.listWorkflows().then(setWorkflows).catch(() => {});
        onCronSessionsChangedRef.current?.();
      }
    });
    return () => unsub();
  }, [reloadAll]);

  // Apply external navigation / batch host / template / run seeds
  useEffect(() => {
    if (!seed) return;
    if (lastAppliedSeedNonceRef.current === seed.nonce) return;
    lastAppliedSeedNonceRef.current = seed.nonce;
    void (async () => {
      if (seed.hostIds && seed.hostIds.length > 0) {
        setSelectedHostIds(seed.hostIds);
      }
      if (seed.templateId) {
        try {
          const cloned = await WorkflowApi.cloneTemplate(
            seed.templateId,
            '',
            seed.hostIds ?? selectedHostIdsRef.current,
          );
          setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
          setActiveWorkflow(cloned);
          setSelectedNodeId(cloned.nodes[0]?.id ?? '');
          setSubView('canvas');
        } catch {
          // ignore invalid template
        }
      } else if (seed.runId) {
        let loaded = false;
        try {
          const run = normalizeRun(await WorkflowApi.getRunDetail(seed.runId));
          setSelectedRun(run);
          if (run.definitionSnapshot && run.definitionSnapshot.nodes?.length > 0) {
            setActiveWorkflow(run.definitionSnapshot);
            setSelectedNodeId(seed.nodeId || run.definitionSnapshot.nodes[0]?.id || '');
          }
          setSubView(seed.subView ?? 'replay');
          loaded = true;
        } catch {
          // fall back to workflowId below
        }
        if (!loaded && seed.workflowId) {
          try {
            const wf = await WorkflowApi.getWorkflow(seed.workflowId);
            setActiveWorkflow(wf);
            setSelectedNodeId(seed.nodeId || wf.nodes[0]?.id || '');
            const wfRuns = await WorkflowApi.listRuns(wf.id, 1).catch(() => []);
            setSelectedRun(wfRuns[0] ? normalizeRun(wfRuns[0]) : null);
            setSubView(seed.subView ?? 'replay');
          } catch {
            // ignore missing
          }
        }
      } else if (seed.workflowId) {
        try {
          const wf = await WorkflowApi.getWorkflow(seed.workflowId);
          setActiveWorkflow(wf);
          setSelectedNodeId(seed.nodeId || wf.nodes[0]?.id || '');
          if (seed.subView === 'replay') {
            const wfRuns = await WorkflowApi.listRuns(wf.id, 1).catch(() => []);
            setSelectedRun(wfRuns[0] ? normalizeRun(wfRuns[0]) : null);
          }
          setSubView(seed.subView ?? 'canvas');
        } catch {
          // ignore missing
        }
      } else if (seed.subView) {
        setSubView(seed.subView);
      }
      onClearSeedRef.current();
    })();
  }, [seed]);

  // Apply Agent hot-preview draft event (T1-F16-04)
  useEffect(() => {
    if (!draftPreviewEvent || !activeWorkflow) return;
    if (lastAppliedDraftNonceRef.current === draftPreviewEvent.nonce) return;
    lastAppliedDraftNonceRef.current = draftPreviewEvent.nonce;
    const cur = activeWorkflow;
    const payload = draftPreviewEvent.payload;
    setDraftBackup((prev) => prev ?? (JSON.parse(JSON.stringify(cur)) as WorkflowDefinition));
    const summaryText =
      typeof payload.summary === 'string' && payload.summary
        ? payload.summary
        : translate(localeRef.current, 'workflow.preview.desc');
    setDraftBannerText(summaryText);

    if (Array.isArray(payload.nodes) && payload.nodes.length > 0) {
      const nextNodes = payload.nodes as WorkflowNode[];
      const nextEdges = Array.isArray(payload.edges)
        ? (payload.edges as WorkflowDefinition['edges'])
        : cur.edges;
      setActiveWorkflow({
        ...cur,
        nodes: nextNodes,
        edges: nextEdges,
      });
    } else {
      // Annotate selected or gate node with draft preview change
      const updated = cur.nodes.map((n) =>
        n.blockType.startsWith('gate.')
          ? { ...n, ruleSummary: `${summaryText.slice(0, 42)}` }
          : n,
      );
      setActiveWorkflow({ ...cur, nodes: updated });
    }
    setSubView('canvas');
    onClearDraftPreviewRef.current?.();
  }, [draftPreviewEvent, activeWorkflow]);

  const currentWorkflow = activeWorkflow ?? templates[0]?.definition ?? null;

  const handleCloneTemplate = async (tpl: OfficialTemplateMeta) => {
    setErrorMsg('');
    try {
      const cloned = await WorkflowApi.cloneTemplate(tpl.id, '', selectedHostIds);
      setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
      setActiveWorkflow(cloned);
      setSelectedNodeId(cloned.nodes[0]?.id ?? '');
      setValidationIssues([]);
      setSubView('canvas');
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleSaveWorkflow = async (wfToSave?: WorkflowDefinition) => {
    const target = wfToSave ?? currentWorkflow;
    if (!target) return;
    setErrorMsg('');
    const rep = validateWorkflowClient(target);
    setValidationIssues(rep.issues ?? []);
    if (!rep.valid) {
      setErrorMsg(rep.issues?.[0]?.message || t('workflow.err.cycleDetected'));
      return;
    }
    try {
      let saved: WorkflowDefinition;
      if (target.isOfficial) {
        saved = await WorkflowApi.cloneTemplate(target.id, `${target.name} (Custom)`, selectedHostIds);
        saved = await WorkflowApi.saveWorkflow({ ...target, id: saved.id, isOfficial: false, name: saved.name });
      } else {
        saved = await WorkflowApi.saveWorkflow(target);
      }
      setWorkflows((prev) => [saved, ...prev.filter((w) => w.id !== saved.id)]);
      setActiveWorkflow(saved);
      setDraftBackup(null);
      setDraftBannerText('');
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleUndoDraft = () => {
    if (draftBackup) {
      setActiveWorkflow(draftBackup);
      setDraftBackup(null);
      setDraftBannerText('');
      setValidationIssues([]);
    }
  };

  const handleRunCanary = async () => {
    if (!currentWorkflow) return;
    setErrorMsg('');
    if (selectedHostIds.length === 0) {
      setErrorMsg(t('workflow.err.noHostsSelected'));
      return;
    }
    const rep = validateWorkflowClient(currentWorkflow);
    setValidationIssues(rep.issues ?? []);
    if (!rep.valid) {
      setErrorMsg(rep.issues?.[0]?.message || t('workflow.err.cycleDetected'));
      return;
    }
    try {
      const run = normalizeRun(
        await WorkflowApi.runWorkflow({
          workflowId: currentWorkflow.id,
          hostIds: selectedHostIds,
          mode: currentWorkflow.defaultMode || 'canary',
          failPolicy: currentWorkflow.defaultFailPolicy || 'stop_on_error',
          definition: currentWorkflow.isOfficial ? undefined : currentWorkflow,
        }),
      );
      setSelectedRun(run);
      setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
      setSubView('replay');
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const handleAddBlockToCanvas = (block: BlockMeta) => {
    if (!currentWorkflow) return;
    const baseId = block.type.replace('.', '_');
    let idx = currentWorkflow.nodes.length + 1;
    let nodeId = `${baseId}_${idx}`;
    const existingIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    while (existingIds.has(nodeId)) {
      idx++;
      nodeId = `${baseId}_${idx}`;
    }
    const newNode: WorkflowNode = {
      id: nodeId,
      blockType: block.type,
      title: isZh ? block.titleZh : block.titleEn,
      posX: 80 + currentWorkflow.nodes.length * 220,
      posY: 140,
      ruleSummary: isZh ? block.summaryZh : block.summaryEn,
      params: { ...(block.defaultParams ?? {}) },
    };
    const prevNode = currentWorkflow.nodes[currentWorkflow.nodes.length - 1];
    const nextEdges = [...currentWorkflow.edges];
    if (prevNode) {
      nextEdges.push({
        id: `e_${Date.now().toString(36)}`,
        fromNodeId: prevNode.id,
        fromPort: 'pass',
        toNodeId: nodeId,
      });
    }
    const nextWf = {
      ...currentWorkflow,
      nodes: [...currentWorkflow.nodes, newNode],
      edges: nextEdges,
    };
    setActiveWorkflow(nextWf);
    setSelectedNodeId(nodeId);
    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
    if (subView === 'hub') setSubView('canvas');
  };

  const handleAddEdge = (fromNodeId: string, fromPort: string, toNodeId: string) => {
    if (!currentWorkflow) return;
    const candidate: WorkflowDefinition = {
      ...currentWorkflow,
      edges: [
        ...currentWorkflow.edges,
        { id: `e_${Date.now().toString(36)}`, fromNodeId, fromPort, toNodeId },
      ],
    };
    const rep = validateWorkflowClient(candidate);
    setValidationIssues(rep.issues ?? []);
    if (rep.issues?.some((iss) => iss.code === 'DAG_CYCLE' || iss.code === 'SELF_LOOP')) {
      setErrorMsg(t('workflow.err.cycleDetected'));
      return;
    }
    setErrorMsg('');
    setActiveWorkflow(candidate);
  };

  const replayOrActiveNodes =
    subView === 'replay' && selectedRun?.definitionSnapshot?.nodes?.length
      ? selectedRun.definitionSnapshot.nodes
      : (currentWorkflow?.nodes ?? []);
  const selectedNode =
    replayOrActiveNodes.find((n) => n.id === selectedNodeId) ??
    replayOrActiveNodes[0] ??
    null;
  const selectedBlockMeta =
    blocks.find((b) => b.type === selectedNode?.blockType) ?? null;

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col" data-testid="workflow-workspace">
      {/* Top 44px Pane Header */}
      <div className="rh-pane-header">
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="xs"
            variant={subView === 'canvas' ? 'primary' : 'outline'}
            aria-label={t('workflow.tab.canvas')}
            data-testid="wf-tab-canvas"
            onClick={() => setSubView('canvas')}
          >
            {t('workflow.tab.canvas')}
          </Button>
          <Button
            size="xs"
            variant={subView === 'hub' ? 'primary' : 'outline'}
            aria-label={t('workflow.tab.hub')}
            data-testid="wf-tab-hub"
            onClick={() => setSubView('hub')}
          >
            {t('workflow.tab.hub')}
          </Button>
          <Button
            size="xs"
            variant={subView === 'replay' ? 'primary' : 'outline'}
            aria-label={t('workflow.tab.replay')}
            data-testid="wf-tab-replay"
            onClick={() => setSubView('replay')}
          >
            {t('workflow.tab.replay')}
            {selectedRun ? ` (#${stripCjkInMono(selectedRun.id.slice(-4))})` : ''}
          </Button>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {subView !== 'hub' && (
            <>
              <Button
                size="xs"
                variant="outline"
                aria-label={t('workflow.action.addBlock')}
                data-testid="wf-toggle-palette-btn"
                onClick={() => setPaletteOpen((v) => !v)}
              >
                <LayersIcon className="h-3 w-3" />
                {t('workflow.action.addBlock')}
              </Button>
              <div className="flex items-center gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] px-1.5 py-0.5">
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={t('workflow.action.zoomOut')}
                  data-testid="wf-zoom-out-btn"
                  onClick={() => setZoomPct((z) => Math.max(75, z - 25))}
                >
                  <MinusIcon className="h-3 w-3" />
                </Button>
                <span className="mono text-[11px]" data-testid="wf-zoom-label">
                  {zoomPct}%
                </span>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={t('workflow.action.zoomIn')}
                  data-testid="wf-zoom-in-btn"
                  onClick={() => setZoomPct((z) => Math.min(125, z + 25))}
                >
                  <PlusIcon className="h-3 w-3" />
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  aria-label={t('workflow.action.fitCanvas')}
                  data-testid="wf-fit-canvas-btn"
                  onClick={() => setZoomPct(100)}
                >
                  <Maximize2Icon className="h-3 w-3" />
                </Button>
              </div>
              <Button
                size="xs"
                variant="outline"
                aria-label={t('workflow.action.saveWorkflow')}
                data-testid="wf-save-btn"
                onClick={() => void handleSaveWorkflow()}
              >
                <SaveIcon className="h-3 w-3" />
                {t('workflow.action.saveWorkflow')}
              </Button>
              <Button
                size="xs"
                variant="primary"
                aria-label={t('workflow.action.runCanary')}
                data-testid="wf-run-canary-btn"
                onClick={() => void handleRunCanary()}
              >
                <PlayIcon className="h-3 w-3" />
                {t('workflow.action.runCanary')}
              </Button>
            </>
          )}
          <Button
            size="xs"
            variant="agent"
            aria-label={t('workflow.action.askAgentGenerate')}
            data-testid="wf-ask-agent-btn"
            onClick={() =>
              onAskAgent({
                hostIds: selectedHostIds,
                prompt: isZh
                  ? '为日本直连节点创建体检与 BBR 加固流程'
                  : 'Create a zero-write health audit and BBR hardening workflow for the JP direct host',
                workflowId: currentWorkflow?.id,
              })
            }
          >
            <BotIcon className="h-3 w-3" />
            {t('workflow.action.askAgentGenerate')}
          </Button>
        </div>
      </div>

      {/* Hot-Preview Draft Banner */}
      {draftBackup && (
        <div className="rh-banner" data-testid="workflow-draft-preview-banner">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="agent">{t('workflow.preview.badge')}</Badge>
            <span className="text-[12px] text-[var(--rh-text-primary)]">
              {draftBannerText || t('workflow.preview.desc')}
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            <Button
              size="xs"
              variant="outline"
              aria-label={t('workflow.preview.undo')}
              data-testid="wf-draft-undo-btn"
              onClick={handleUndoDraft}
            >
              <Undo2Icon className="h-3 w-3" />
              {t('workflow.preview.undo')}
            </Button>
            <Button
              size="xs"
              variant="primary"
              aria-label={t('workflow.preview.saveDraft')}
              data-testid="wf-draft-save-btn"
              onClick={() => void handleSaveWorkflow()}
            >
              <SaveIcon className="h-3 w-3" />
              {t('workflow.preview.saveDraft')}
            </Button>
          </div>
        </div>
      )}

      {errorMsg && (
        <div className="px-3 pt-2">
          <Alert variant="danger" data-testid="workflow-error-alert">
            <span>{errorMsg}</span>
            <Button
              size="xs"
              variant="ghost"
              aria-label={t('core.agent.drawer.close')}
              onClick={() => setErrorMsg('')}
            >
              ×
            </Button>
          </Alert>
        </div>
      )}

      {/* Body */}
      <div className="flex min-h-0 min-w-0 flex-1">
        {subView === 'hub' ? (
          <div className="rh-center">
            <WorkflowHub
              locale={locale}
              workflows={workflows}
              templates={templates}
              runs={runs}
              onCloneTemplate={(tpl) => void handleCloneTemplate(tpl)}
              onEditWorkflow={(wf) => {
                setActiveWorkflow(wf);
                setSelectedNodeId(wf.nodes[0]?.id ?? '');
                setValidationIssues([]);
                setSubView('canvas');
              }}
              onViewReplay={(wf, run) => {
                setActiveWorkflow(wf);
                setSelectedNodeId(wf.nodes[0]?.id ?? '');
                if (run) {
                  void WorkflowApi.getRunDetail(run.id)
                    .then((d) => setSelectedRun(normalizeRun(d)))
                    .catch(() => setSelectedRun(normalizeRun(run)));
                } else {
                  setSelectedRun(null);
                }
                setSubView('replay');
              }}
              onToggleCron={(wf, enabled, expr) => {
                setErrorMsg('');
                void WorkflowApi.setCronEnabled(wf.id, expr ?? wf.cronExpr ?? '0 * * * *', enabled)
                  .then((updated) => {
                    setWorkflows((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
                    onCronSessionsChanged?.();
                  })
                  .catch((e: unknown) => setErrorMsg(e instanceof Error ? e.message : String(e)));
              }}
              onTriggerCronNow={(wf) => {
                void WorkflowApi.triggerCronNow(wf.id)
                  .then((rawRun) => {
                    const run = normalizeRun(rawRun);
                    setSelectedRun(run);
                    setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
                    setSubView('replay');
                  })
                  .catch((e: unknown) => setErrorMsg(e instanceof Error ? e.message : String(e)));
              }}
              onDeleteWorkflow={(wf) => {
                void WorkflowApi.deleteWorkflow(wf.id)
                  .then(() => {
                    setWorkflows((prev) => {
                      const remaining = prev.filter((w) => w.id !== wf.id);
                      setActiveWorkflow((cur) => (cur?.id === wf.id ? (remaining[0] ?? null) : cur));
                      return remaining;
                    });
                    onCronSessionsChanged?.();
                  })
                  .catch((e: unknown) => setErrorMsg(e instanceof Error ? e.message : String(e)));
              }}
            />
          </div>
        ) : (
          <div className="rh-workspace">
            {paletteOpen && (
              <BlockPaletteDrawer
                locale={locale}
                blocks={blocks}
                onAddBlock={handleAddBlockToCanvas}
              />
            )}

            {currentWorkflow && (
              <WorkflowCanvas
                locale={locale}
                subView={subView}
                workflow={currentWorkflow}
                blocks={blocks}
                hosts={hosts}
                selectedHostIds={selectedHostIds}
                selectedNodeId={selectedNode?.id ?? ''}
                selectedRun={selectedRun}
                zoomPct={zoomPct}
                validationIssues={validationIssues}
                onSelectNode={(nid) => setSelectedNodeId(nid)}
                onToggleTargetHost={(hid) =>
                  setSelectedHostIds((prev) =>
                    prev.includes(hid) ? prev.filter((x) => x !== hid) : [...prev, hid],
                  )
                }
                onDropBlock={(blockType) => {
                  const blk = blocks.find((b) => b.type === blockType);
                  if (blk) handleAddBlockToCanvas(blk);
                }}
                onRetryRunHost={(runId, hostId) => {
                  void WorkflowApi.retryRunHost(runId, hostId)
                    .then((r) => setSelectedRun(normalizeRun(r)))
                    .catch((e: unknown) => setErrorMsg(e instanceof Error ? e.message : String(e)));
                }}
                onOpenAgentRescue={(run, nodeId) => {
                  onAskAgent({
                    hostIds: run.hostIds,
                    prompt: `Inspect HITL rescue breakpoint for workflow ${run.workflowName} node ${nodeId}`,
                    workflowId: run.workflowId,
                    nodeId,
                  });
                }}
                onCopyRefund={(text) => {
                  try {
                    void navigator.clipboard?.writeText(text);
                  } catch {
                    // ignore headless clipboard errors
                  }
                }}
              />
            )}

            {currentWorkflow && (
              <NodeInspector
                locale={locale}
                mode={subView === 'replay' ? 'replay' : 'authoring'}
                workflow={currentWorkflow}
                selectedNode={selectedNode}
                blockMeta={selectedBlockMeta}
                selectedRun={selectedRun}
                validationIssues={validationIssues}
                onSelectNode={(nid) => setSelectedNodeId(nid)}
                onUpdateNode={(nextNode) => {
                  const nextWf: WorkflowDefinition = {
                    ...currentWorkflow,
                    nodes: currentWorkflow.nodes.map((n) =>
                      n.id === nextNode.id ? nextNode : n,
                    ),
                  };
                  setActiveWorkflow(nextWf);
                  setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
                }}
                onAddEdge={handleAddEdge}
                onRemoveEdge={(edgeId) => {
                  const nextWf = {
                    ...currentWorkflow,
                    edges: currentWorkflow.edges.filter((e) => e.id !== edgeId),
                  };
                  setActiveWorkflow(nextWf);
                  setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
                }}
                onDeleteNode={(nodeId) => {
                  const nextWf = {
                    ...currentWorkflow,
                    nodes: currentWorkflow.nodes.filter((n) => n.id !== nodeId),
                    edges: currentWorkflow.edges.filter(
                      (e) => e.fromNodeId !== nodeId && e.toNodeId !== nodeId,
                    ),
                  };
                  setActiveWorkflow(nextWf);
                  setSelectedNodeId(nextWf.nodes[0]?.id ?? '');
                  setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
                }}
                onOpenAgentRescue={(run, nodeId) => {
                  onAskAgent({
                    hostIds: run.hostIds,
                    prompt: `Open HITL rescue for workflow ${run.workflowName} node ${nodeId}`,
                    workflowId: run.workflowId,
                    nodeId,
                  });
                }}
              />
            )}
          </div>
        )}
      </div>
    </div>
  );
}
