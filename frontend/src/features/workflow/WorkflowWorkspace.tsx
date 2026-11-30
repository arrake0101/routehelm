import {
  BotIcon,
  CheckIcon,
  Loader2,
  PlayIcon,
  SaveIcon,
  Undo2Icon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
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
import type { Point2D } from './canvasLayout';
import { NodeInspector } from './NodeInspector';
import { WorkflowCanvas, type WorkflowCanvasHandle } from './WorkflowCanvas';
import { WorkflowHub } from './WorkflowHub';
import {
  formatWorkflowText,
  isZhLocale,
  localizeClonedWorkflow,
  localizeWorkflowName,
  sanitizeInternalIdentifiers,
} from './workflowLocalization';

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

function workflowSignature(wf: WorkflowDefinition | null): string {
  if (!wf) return '';
  return JSON.stringify({
    name: wf.name,
    description: wf.description ?? '',
    defaultMode: wf.defaultMode,
    defaultFailPolicy: wf.defaultFailPolicy,
    cronExpr: wf.cronExpr ?? '',
    cronEnabled: Boolean(wf.cronEnabled),
    nodes: wf.nodes,
    edges: wf.edges,
  });
}

function makeEdgeId(): string {
  return `e_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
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
  const t = (k: string, vars?: Record<string, string | number>) =>
    vars ? formatWorkflowText(translate(locale, k, vars), vars) : translate(locale, k);
  const isZh = isZhLocale(locale);

  const [subView, setSubView] = useState<'hub' | 'canvas' | 'replay'>('hub');
  const [blocks, setBlocks] = useState<BlockMeta[]>([]);
  const [templates, setTemplates] = useState<OfficialTemplateMeta[]>([]);
  const [workflows, setWorkflows] = useState<WorkflowDefinition[]>([]);
  const [hosts, setHosts] = useState<HostRecord[]>([]);
  const [runs, setRuns] = useState<RunDetail[]>([]);

  const [activeWorkflow, setActiveWorkflow] = useState<WorkflowDefinition | null>(null);
  const [savedBaseline, setSavedBaseline] = useState<{ id: string; sig: string } | null>(null);
  const [justSaved, setJustSaved] = useState(false);
  const [draftBackup, setDraftBackup] = useState<WorkflowDefinition | null>(null);
  const [draftBannerText, setDraftBannerText] = useState('');
  const [selectedNodeId, setSelectedNodeId] = useState('');
  const [selectedHostIds, setSelectedHostIds] = useState<string[]>([]);
  const [selectedRun, setSelectedRun] = useState<RunDetail | null>(null);
  const [paletteOpen, setPaletteOpen] = useState(true);
  const [validationIssues, setValidationIssues] = useState<ValidationIssue[]>([]);
  const [errorMsg, setErrorMsg] = useState('');

  // In-flight busy guards
  const [saving, setSaving] = useState(false);
  const [runningCanary, setRunningCanary] = useState(false);
  const [cloningTemplateId, setCloningTemplateId] = useState<string | null>(null);
  const [busyCronWorkflowId, setBusyCronWorkflowId] = useState<string | null>(null);
  const [deletingWorkflowId, setDeletingWorkflowId] = useState<string | null>(null);
  const [retryingHostKey, setRetryingHostKey] = useState<string | null>(null);

  const canvasHandleRef = useRef<WorkflowCanvasHandle | null>(null);
  const savedBadgeTimerRef = useRef<number | null>(null);
  const savingLockRef = useRef(false);
  const runningLockRef = useRef(false);
  const cloningLockRef = useRef(false);
  const cronLockRef = useRef<string | null>(null);
  const deleteLockRef = useRef<string | null>(null);
  const retryLockRef = useRef<string | null>(null);

  const blocksRef = useRef(blocks);
  blocksRef.current = blocks;
  const templatesRef = useRef(templates);
  templatesRef.current = templates;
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

  const clearSavedBadgeTimer = useCallback(() => {
    if (savedBadgeTimerRef.current !== null) {
      window.clearTimeout(savedBadgeTimerRef.current);
      savedBadgeTimerRef.current = null;
    }
  }, []);

  useEffect(() => clearSavedBadgeTimer, [clearSavedBadgeTimer]);

  const markCleanWorkflow = useCallback(
    (wf: WorkflowDefinition | null, showSavedToast = false) => {
      setSavedBaseline(wf ? { id: wf.id, sig: workflowSignature(wf) } : null);
      clearSavedBadgeTimer();
      if (showSavedToast) {
        setJustSaved(true);
        savedBadgeTimerRef.current = window.setTimeout(() => {
          setJustSaved(false);
          savedBadgeTimerRef.current = null;
        }, 2500);
      } else {
        setJustSaved(false);
      }
    },
    [clearSavedBadgeTimer],
  );

  const updateActiveDraft = useCallback(
    (nextWf: WorkflowDefinition) => {
      clearSavedBadgeTimer();
      setJustSaved(false);
      setActiveWorkflow(nextWf);
    },
    [clearSavedBadgeTimer],
  );

  const localizeAndPersistClone = useCallback(
    async (cloned: WorkflowDefinition): Promise<WorkflowDefinition> => {
      const loc = localeRef.current;
      const localized = localizeClonedWorkflow(
        cloned,
        loc,
        blocksRef.current,
        templatesRef.current,
      );
      // Persist translated clone when cloning in non-zh locales (templates store zh defaults)
      if (!isZhLocale(loc) && workflowSignature(localized) !== workflowSignature(cloned)) {
        try {
          return await WorkflowApi.saveWorkflow(localized);
        } catch {
          return localized;
        }
      }
      return localized;
    },
    [],
  );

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
      setActiveWorkflow((prev) => {
        if (prev) return prev;
        const initial = wfs[0] ?? tpls[0]?.definition ?? null;
        if (initial) {
          setSavedBaseline({ id: initial.id, sig: workflowSignature(initial) });
        }
        return initial;
      });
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
          const tpl = templatesRef.current.find(
            (item) => item.id === seed.templateId || item.code === seed.templateId,
          );
          const customName = tpl
            ? isZhLocale(localeRef.current)
              ? tpl.nameZh
              : tpl.nameEn
            : '';
          const rawCloned = await WorkflowApi.cloneTemplate(
            seed.templateId,
            customName,
            seed.hostIds ?? selectedHostIdsRef.current,
          );
          const cloned = await localizeAndPersistClone(rawCloned);
          setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
          setActiveWorkflow(cloned);
          markCleanWorkflow(cloned);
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
            markCleanWorkflow(run.definitionSnapshot);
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
            markCleanWorkflow(wf);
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
          markCleanWorkflow(wf);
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
  }, [seed, localizeAndPersistClone, markCleanWorkflow]);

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
      updateActiveDraft({
        ...cur,
        nodes: nextNodes,
        edges: nextEdges,
      });
    } else {
      const updated = cur.nodes.map((n) =>
        n.blockType.startsWith('gate.')
          ? { ...n, ruleSummary: `${summaryText.slice(0, 42)}` }
          : n,
      );
      updateActiveDraft({ ...cur, nodes: updated });
    }
    setSubView('canvas');
    onClearDraftPreviewRef.current?.();
  }, [draftPreviewEvent, activeWorkflow, updateActiveDraft]);

  const currentWorkflow = activeWorkflow ?? templates[0]?.definition ?? null;

  const isDirty = useMemo(() => {
    if (!currentWorkflow || !savedBaseline) return false;
    if (savedBaseline.id !== currentWorkflow.id) return false;
    return workflowSignature(currentWorkflow) !== savedBaseline.sig;
  }, [currentWorkflow, savedBaseline]);

  const handleCloneTemplate = async (tpl: OfficialTemplateMeta) => {
    if (cloningLockRef.current) return;
    cloningLockRef.current = true;
    setCloningTemplateId(tpl.id);
    setErrorMsg('');
    try {
      const customName = isZh ? tpl.nameZh : tpl.nameEn;
      const rawCloned = await WorkflowApi.cloneTemplate(tpl.id, customName, selectedHostIds);
      const cloned = await localizeAndPersistClone(rawCloned);
      setWorkflows((prev) => [cloned, ...prev.filter((w) => w.id !== cloned.id)]);
      setActiveWorkflow(cloned);
      markCleanWorkflow(cloned);
      setSelectedNodeId(cloned.nodes[0]?.id ?? '');
      setValidationIssues([]);
      setSubView('canvas');
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      cloningLockRef.current = false;
      setCloningTemplateId(null);
    }
  };

  const handleSaveWorkflow = async (wfToSave?: WorkflowDefinition) => {
    const target = wfToSave ?? currentWorkflow;
    if (!target || savingLockRef.current) return;
    setErrorMsg('');
    const rep = validateWorkflowClient(target);
    setValidationIssues(rep.issues ?? []);
    if (!rep.valid) {
      setErrorMsg(rep.issues?.[0]?.message || t('workflow.err.cycleDetected'));
      return;
    }
    savingLockRef.current = true;
    setSaving(true);
    try {
      let saved: WorkflowDefinition;
      if (target.isOfficial) {
        const localizedTitle = localizeWorkflowName(target, locale, templates);
        saved = await WorkflowApi.cloneTemplate(
          target.id,
          `${localizedTitle} (Custom)`,
          selectedHostIds,
        );
        saved = await WorkflowApi.saveWorkflow({
          ...target,
          id: saved.id,
          isOfficial: false,
          name: saved.name,
        });
      } else {
        saved = await WorkflowApi.saveWorkflow(target);
      }
      setWorkflows((prev) => [saved, ...prev.filter((w) => w.id !== saved.id)]);
      setActiveWorkflow(saved);
      markCleanWorkflow(saved, true);
      setDraftBackup(null);
      setDraftBannerText('');
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      savingLockRef.current = false;
      setSaving(false);
    }
  };

  const handleUndoDraft = () => {
    if (draftBackup) {
      setActiveWorkflow(draftBackup);
      markCleanWorkflow(draftBackup);
      setDraftBackup(null);
      setDraftBannerText('');
      setValidationIssues([]);
    }
  };

  const handleRunCanary = async () => {
    if (!currentWorkflow || runningLockRef.current) return;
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
    runningLockRef.current = true;
    setRunningCanary(true);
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
    } finally {
      runningLockRef.current = false;
      setRunningCanary(false);
    }
  };

  const handleToggleCron = async (
    wf: WorkflowDefinition,
    enabled: boolean,
    expr?: string,
  ) => {
    if (cronLockRef.current === wf.id) return;
    cronLockRef.current = wf.id;
    setBusyCronWorkflowId(wf.id);
    setErrorMsg('');
    try {
      const updated = await WorkflowApi.setCronEnabled(
        wf.id,
        expr ?? wf.cronExpr ?? '0 * * * *',
        enabled,
      );
      setWorkflows((prev) => prev.map((w) => (w.id === updated.id ? updated : w)));
      if (activeWorkflow && activeWorkflow.id === updated.id) {
        const wasClean =
          savedBaseline !== null &&
          savedBaseline.id === activeWorkflow.id &&
          workflowSignature(activeWorkflow) === savedBaseline.sig;
        const nextActive: WorkflowDefinition = {
          ...activeWorkflow,
          cronEnabled: updated.cronEnabled,
          cronExpr: updated.cronExpr,
          nodes: activeWorkflow.nodes.map((n) =>
            n.blockType === 'trigger.cron'
              ? { ...n, params: { ...(n.params ?? {}), cronExpr: updated.cronExpr || '' } }
              : n,
          ),
        };
        setActiveWorkflow(nextActive);
        if (wasClean) {
          markCleanWorkflow(nextActive);
        }
      }
      onCronSessionsChanged?.();
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      cronLockRef.current = null;
      setBusyCronWorkflowId(null);
    }
  };

  const handleTriggerCronNow = async (wf: WorkflowDefinition) => {
    if (cronLockRef.current === wf.id) return;
    cronLockRef.current = wf.id;
    setBusyCronWorkflowId(wf.id);
    setErrorMsg('');
    try {
      const rawRun = await WorkflowApi.triggerCronNow(wf.id);
      const run = normalizeRun(rawRun);
      setSelectedRun(run);
      setRuns((prev) => [run, ...prev.filter((r) => r.id !== run.id)]);
      setSubView('replay');
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      cronLockRef.current = null;
      setBusyCronWorkflowId(null);
    }
  };

  const handleDeleteWorkflow = async (wf: WorkflowDefinition) => {
    if (deleteLockRef.current === wf.id) return;
    deleteLockRef.current = wf.id;
    setDeletingWorkflowId(wf.id);
    setErrorMsg('');
    try {
      await WorkflowApi.deleteWorkflow(wf.id);
      setWorkflows((prev) => {
        const remaining = prev.filter((w) => w.id !== wf.id);
        setActiveWorkflow((cur) => {
          if (cur?.id !== wf.id) return cur;
          const next = remaining[0] ?? null;
          markCleanWorkflow(next);
          return next;
        });
        return remaining;
      });
      onCronSessionsChanged?.();
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setErrorMsg(msg);
      throw e;
    } finally {
      deleteLockRef.current = null;
      setDeletingWorkflowId(null);
    }
  };

  const handleRetryRunHost = async (runId: string, hostId: string) => {
    const key = `${runId}:${hostId}`;
    if (retryLockRef.current === key) return;
    retryLockRef.current = key;
    setRetryingHostKey(key);
    setErrorMsg('');
    try {
      const r = await WorkflowApi.retryRunHost(runId, hostId);
      setSelectedRun(normalizeRun(r));
    } catch (e) {
      setErrorMsg(e instanceof Error ? e.message : String(e));
    } finally {
      retryLockRef.current = null;
      setRetryingHostKey(null);
    }
  };

  const handleAddBlockToCanvas = (
    block: BlockMeta,
    worldPos?: Point2D,
    materializedPositions?: Record<string, Point2D>,
  ) => {
    if (!currentWorkflow) return;
    const baseId = block.type.replace('.', '_');
    let idx = currentWorkflow.nodes.length + 1;
    let nodeId = `${baseId}_${idx}`;
    const existingIds = new Set(currentWorkflow.nodes.map((n) => n.id));
    while (existingIds.has(nodeId)) {
      idx++;
      nodeId = `${baseId}_${idx}`;
    }
    const resolvedExisting =
      materializedPositions ?? canvasHandleRef.current?.getMaterializedPositions();
    const updatedExistingNodes = resolvedExisting
      ? currentWorkflow.nodes.map((n) => {
          const p = resolvedExisting[n.id];
          return p ? { ...n, posX: p.x, posY: p.y } : n;
        })
      : currentWorkflow.nodes;

    const targetPos =
      worldPos ??
      canvasHandleRef.current?.getVisibleInsertPosition() ?? {
        x: 80 + currentWorkflow.nodes.length * 294,
        y: 120,
      };

    const newNode: WorkflowNode = {
      id: nodeId,
      blockType: block.type,
      title: sanitizeInternalIdentifiers(isZh ? block.titleZh : block.titleEn, locale),
      posX: Math.round(targetPos.x),
      posY: Math.round(targetPos.y),
      ruleSummary: sanitizeInternalIdentifiers(isZh ? block.summaryZh : block.summaryEn, locale),
      params: { ...(block.defaultParams ?? {}) },
    };

    const isTriggerBlock = block.category === 'trigger' || block.type.startsWith('trigger.');
    const prevNode = updatedExistingNodes[updatedExistingNodes.length - 1];
    const nextEdges = [...currentWorkflow.edges];
    // Never auto-wire an incoming pass edge into a trigger.* entry node
    if (prevNode && !isTriggerBlock) {
      const alreadyWired = nextEdges.some(
        (e) =>
          e.fromNodeId === prevNode.id &&
          e.fromPort === 'pass' &&
          e.toNodeId === nodeId,
      );
      if (!alreadyWired) {
        nextEdges.push({
          id: makeEdgeId(),
          fromNodeId: prevNode.id,
          fromPort: 'pass',
          toNodeId: nodeId,
        });
      }
    }
    const nextWf = {
      ...currentWorkflow,
      nodes: [...updatedExistingNodes, newNode],
      edges: nextEdges,
    };
    updateActiveDraft(nextWf);
    setSelectedNodeId(nodeId);
    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
    if (subView === 'hub') setSubView('canvas');
  };

  const handleCommitNodePositions = (positions: Record<string, Point2D>) => {
    if (!currentWorkflow) return;
    const nextWf: WorkflowDefinition = {
      ...currentWorkflow,
      nodes: currentWorkflow.nodes.map((n) => {
        const p = positions[n.id];
        return p ? { ...n, posX: p.x, posY: p.y } : n;
      }),
    };
    updateActiveDraft(nextWf);
  };

  const handleAddEdge = (fromNodeId: string, fromPort: string, toNodeId: string) => {
    if (!currentWorkflow) return;
    if (fromNodeId === toNodeId) {
      setErrorMsg(t('workflow.err.cycleDetected'));
      return;
    }
    // Deduplicate identical (fromNodeId, fromPort, toNodeId) edges
    const duplicate = currentWorkflow.edges.some(
      (e) =>
        e.fromNodeId === fromNodeId &&
        e.fromPort === fromPort &&
        e.toNodeId === toNodeId,
    );
    if (duplicate) {
      return;
    }
    const candidate: WorkflowDefinition = {
      ...currentWorkflow,
      edges: [
        ...currentWorkflow.edges,
        { id: makeEdgeId(), fromNodeId, fromPort, toNodeId },
      ],
    };
    const rep = validateWorkflowClient(candidate);
    setValidationIssues(rep.issues ?? []);
    if (rep.issues?.some((iss) => iss.code === 'DAG_CYCLE' || iss.code === 'SELF_LOOP')) {
      setErrorMsg(t('workflow.err.cycleDetected'));
      return;
    }
    setErrorMsg('');
    updateActiveDraft(candidate);
  };

  const handleRemoveEdge = (edgeId: string) => {
    if (!currentWorkflow) return;
    const nextWf: WorkflowDefinition = {
      ...currentWorkflow,
      edges: currentWorkflow.edges.filter((e) => e.id !== edgeId),
    };
    updateActiveDraft(nextWf);
    setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
  };

  const openAgentRescue = (run: RunDetail, nodeId: string) => {
    const localizedName = localizeWorkflowName(
      { name: run.workflowName, templateId: run.definitionSnapshot?.templateId },
      locale,
      templates,
    );
    onAskAgent({
      hostIds: run.hostIds,
      prompt: t('workflow.prompt.agentRescue', {
        workflow: localizedName,
        node: nodeId,
      }),
      workflowId: run.workflowId,
      nodeId,
    });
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
              {isDirty ? (
                <Badge
                  variant="warning"
                  data-testid="wf-dirty-badge"
                  className="gap-1"
                >
                  <span
                    className="h-1.5 w-1.5 rounded-full bg-current"
                    aria-hidden="true"
                  />
                  {t('workflow.status.unsaved')}
                </Badge>
              ) : justSaved ? (
                <Badge
                  variant="success"
                  data-testid="wf-saved-badge"
                  className="gap-1"
                >
                  <CheckIcon className="h-3 w-3" />
                  {t('workflow.status.saved')}
                </Badge>
              ) : null}

              <Button
                size="xs"
                variant="outline"
                disabled={saving || !currentWorkflow}
                aria-label={t('workflow.action.saveWorkflow')}
                data-testid="wf-save-btn"
                onClick={() => void handleSaveWorkflow()}
              >
                {saving ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <SaveIcon className="h-3 w-3" />
                )}
                {saving ? t('workflow.status.saving') : t('workflow.action.saveWorkflow')}
              </Button>
              <Button
                size="xs"
                variant="primary"
                disabled={runningCanary || !currentWorkflow}
                aria-label={t('workflow.action.runCanary')}
                data-testid="wf-run-canary-btn"
                onClick={() => void handleRunCanary()}
              >
                {runningCanary ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <PlayIcon className="h-3 w-3" />
                )}
                {runningCanary ? t('workflow.status.running') : t('workflow.action.runCanary')}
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
                prompt: t('workflow.prompt.askAgentGenerate'),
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
              disabled={saving}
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
              disabled={saving}
              aria-label={t('workflow.preview.saveDraft')}
              data-testid="wf-draft-save-btn"
              onClick={() => void handleSaveWorkflow()}
            >
              {saving ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <SaveIcon className="h-3 w-3" />
              )}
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
      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
        {subView === 'hub' ? (
          <div className="rh-center">
            <div className="rh-scroll-pane">
              <WorkflowHub
                locale={locale}
                workflows={workflows}
                templates={templates}
                runs={runs}
                cloningTemplateId={cloningTemplateId}
                busyCronWorkflowId={busyCronWorkflowId}
                deletingWorkflowId={deletingWorkflowId}
                onCloneTemplate={handleCloneTemplate}
                onEditWorkflow={(wf) => {
                  setActiveWorkflow(wf);
                  markCleanWorkflow(wf);
                  setSelectedNodeId(wf.nodes[0]?.id ?? '');
                  setValidationIssues([]);
                  setSubView('canvas');
                }}
                onViewReplay={(wf, run) => {
                  setActiveWorkflow(wf);
                  markCleanWorkflow(wf);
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
                onToggleCron={handleToggleCron}
                onTriggerCronNow={handleTriggerCronNow}
                onDeleteWorkflow={handleDeleteWorkflow}
              />
            </div>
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
                validationIssues={validationIssues}
                retryingHostKey={retryingHostKey}
                canvasHandleRef={canvasHandleRef}
                onSelectNode={(nid) => setSelectedNodeId(nid)}
                onToggleTargetHost={(hid) =>
                  setSelectedHostIds((prev) =>
                    prev.includes(hid) ? prev.filter((x) => x !== hid) : [...prev, hid],
                  )
                }
                onDropBlock={(blockType, worldPos, materializedPositions) => {
                  const blk = blocks.find((b) => b.type === blockType);
                  if (blk) handleAddBlockToCanvas(blk, worldPos, materializedPositions);
                }}
                onCommitNodePositions={handleCommitNodePositions}
                onAddEdge={handleAddEdge}
                onRemoveEdge={handleRemoveEdge}
                onTogglePalette={() => setPaletteOpen((v) => !v)}
                onRetryRunHost={(runId, hostId) => void handleRetryRunHost(runId, hostId)}
                onOpenAgentRescue={openAgentRescue}
              />
            )}

            {currentWorkflow && (
              <NodeInspector
                locale={locale}
                mode={subView === 'replay' ? 'replay' : 'authoring'}
                workflow={currentWorkflow}
                blocks={blocks}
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
                  updateActiveDraft(nextWf);
                  setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
                }}
                onAddEdge={handleAddEdge}
                onRemoveEdge={handleRemoveEdge}
                onDeleteNode={(nodeId) => {
                  const nextWf = {
                    ...currentWorkflow,
                    nodes: currentWorkflow.nodes.filter((n) => n.id !== nodeId),
                    edges: currentWorkflow.edges.filter(
                      (e) => e.fromNodeId !== nodeId && e.toNodeId !== nodeId,
                    ),
                  };
                  updateActiveDraft(nextWf);
                  setSelectedNodeId(nextWf.nodes[0]?.id ?? '');
                  setValidationIssues(validateWorkflowClient(nextWf).issues ?? []);
                }}
                onOpenAgentRescue={openAgentRescue}
              />
            )}
          </div>
        )}
      </div>
    </div>
  );
}
