import { BotIcon, Link2Icon, Trash2Icon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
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
import {
  isZhLocale,
  localizeBlockOption,
  localizeNodeSummary,
  localizeNodeTitle,
  localizePortLabel,
  localizeWorkflowName,
  sanitizeInternalIdentifiers,
} from './workflowLocalization';

const ANY_OPTION_SENTINEL = '__routehelm_any__';

interface NumericDraftInputProps {
  nodeId: string;
  value: number | undefined;
  fallback: number;
  min?: number;
  ariaLabel: string;
  placeholder?: string;
  testId?: string;
  onCommit: (next: number) => void;
}

function NumericDraftInput({
  nodeId,
  value,
  fallback,
  min,
  ariaLabel,
  placeholder,
  testId,
  onCommit,
}: NumericDraftInputProps): React.ReactElement {
  const initialStr = value === undefined || value === null || Number.isNaN(value) ? '' : String(value);
  const [draft, setDraft] = useState(initialStr);
  const focusedRef = useRef(false);
  const prevNodeIdRef = useRef(nodeId);

  useEffect(() => {
    const nextStr = value === undefined || value === null || Number.isNaN(value) ? '' : String(value);
    if (prevNodeIdRef.current !== nodeId) {
      prevNodeIdRef.current = nodeId;
      focusedRef.current = false;
      setDraft(nextStr);
      return;
    }
    if (!focusedRef.current) {
      setDraft(nextStr);
    }
  }, [nodeId, value]);

  return (
    <Input
      type="number"
      aria-label={ariaLabel}
      data-testid={testId}
      className="mono"
      placeholder={placeholder}
      value={draft}
      onFocus={() => {
        focusedRef.current = true;
      }}
      onChange={(e) => {
        const raw = e.target.value;
        setDraft(raw);
        if (raw.trim() === '' || raw === '-' || raw === '.' || raw === '-.') {
          return;
        }
        const parsed = Number(raw);
        if (Number.isFinite(parsed)) {
          onCommit(min !== undefined ? Math.max(min, parsed) : parsed);
        }
      }}
      onBlur={() => {
        focusedRef.current = false;
        const trimmed = draft.trim();
        if (trimmed === '') {
          const safe = min !== undefined ? Math.max(min, fallback) : fallback;
          setDraft(String(safe));
          onCommit(safe);
          return;
        }
        const parsed = Number(trimmed);
        if (!Number.isFinite(parsed)) {
          const safe = min !== undefined ? Math.max(min, fallback) : fallback;
          setDraft(String(safe));
          onCommit(safe);
          return;
        }
        const clamped = min !== undefined ? Math.max(min, parsed) : parsed;
        setDraft(String(clamped));
        onCommit(clamped);
      }}
    />
  );
}

export interface NodeInspectorProps {
  locale: string;
  mode: 'authoring' | 'replay';
  workflow: WorkflowDefinition;
  blocks?: BlockMeta[];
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
  blocks,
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
  const isZh = isZhLocale(locale);
  const isTemplateDerived = Boolean(
    workflow.templateId || workflow.isOfficial || selectedRun?.definitionSnapshot?.templateId,
  );

  const blockByType = useMemo(
    () => new Map((blocks ?? []).map((b) => [b.type, b])),
    [blocks],
  );

  const [authTab, setAuthTab] = useState<'params' | 'policy' | 'output'>('params');
  const [replayTab, setReplayTab] = useState<'input' | 'output' | 'logs'>('output');
  const [selectedHostId, setSelectedHostId] = useState('');
  const [edgePort, setEdgePort] = useState('pass');
  const [edgeTarget, setEdgeTarget] = useState('');

  // Local JSON draft + inline validation state for blocks without explicit schema fields
  const [jsonDraft, setJsonDraft] = useState('{}');
  const [jsonError, setJsonError] = useState('');
  const lastJsonNodeIdRef = useRef<string | null>(null);
  const lastCommittedJsonRef = useRef<string>('{}');

  const workflowNodesRef = useRef(workflow.nodes);
  workflowNodesRef.current = workflow.nodes;

  useEffect(() => {
    const runHostIds = selectedRun?.hostIds ?? [];
    if (runHostIds.length > 0 && !runHostIds.includes(selectedHostId)) {
      setSelectedHostId(runHostIds[0]);
    }
  }, [selectedRun, selectedHostId]);

  // Reset edge port & target when selected node changes; keep valid target across param edits
  const prevEdgeNodeIdRef = useRef<string | undefined>(undefined);
  useEffect(() => {
    const curId = selectedNode?.id;
    const ports = blockMeta?.ports?.length ? blockMeta.ports : ['pass', 'fail', 'error'];
    const candidates = workflowNodesRef.current.filter((n) => n.id !== curId);

    if (prevEdgeNodeIdRef.current !== curId) {
      prevEdgeNodeIdRef.current = curId;
      setEdgePort(ports[0] ?? 'pass');
      setEdgeTarget(candidates[0]?.id ?? '');
      return;
    }

    setEdgePort((prev) => (ports.includes(prev) ? prev : (ports[0] ?? 'pass')));
    setEdgeTarget((prev) =>
      prev && prev !== curId && candidates.some((n) => n.id === prev)
        ? prev
        : (candidates[0]?.id ?? ''),
    );
  }, [selectedNode?.id, blockMeta, workflow.nodes]);

  // Sync JSON textarea draft on node change or external params mutation (never snap back invalid edits)
  const serializedNodeParams = useMemo(
    () => JSON.stringify(selectedNode?.params ?? {}, null, 2),
    [selectedNode?.params],
  );
  useEffect(() => {
    const curId = selectedNode?.id ?? null;
    if (lastJsonNodeIdRef.current !== curId) {
      lastJsonNodeIdRef.current = curId;
      lastCommittedJsonRef.current = serializedNodeParams;
      setJsonDraft(serializedNodeParams);
      setJsonError('');
      return;
    }
    if (serializedNodeParams !== lastCommittedJsonRef.current) {
      lastCommittedJsonRef.current = serializedNodeParams;
      setJsonDraft(serializedNodeParams);
      setJsonError('');
    }
  }, [selectedNode?.id, serializedNodeParams]);

  const nodeIssues = validationIssues.filter((iss) => iss.nodeId === selectedNode?.id);

  // Compute selected host step log in Replay mode (preserve sampleRun fallback when node has 0 steps in run)
  const steps = selectedRun?.steps ?? [];
  const nodeHasAnyStep = Boolean(selectedNode && steps.some((s) => s.nodeId === selectedNode.id));
  const exactStep = selectedNode
    ? steps.find((s) => s.hostId === selectedHostId && s.nodeId === selectedNode.id)
    : undefined;
  const activeStep =
    exactStep ?? (!nodeHasAnyStep ? steps.find((s) => s.hostId === selectedHostId) : undefined);

  const getNodeDisplayTitle = (node: WorkflowNode): string =>
    localizeNodeTitle(node, locale, blockByType.get(node.blockType) ?? null, isTemplateDerived);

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
        .map((s) => ({
          id: s.nodeId,
          title: localizeNodeTitle(
            { title: s.blockType || s.nodeId, blockType: s.blockType },
            locale,
            blockByType.get(s.blockType) ?? null,
            isTemplateDerived,
          ),
        }));
      return [
        ...base.map((n) => ({
          id: n.id,
          title: getNodeDisplayTitle(n),
        })),
        ...extras,
      ];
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
                  aria-label={`${t('workflow.replay.hostLabel')} ${label}`}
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

  const displaySelectedTitle = selectedNode
    ? localizeNodeTitle(selectedNode, locale, blockMeta, isTemplateDerived)
    : localizeWorkflowName(workflow, locale);
  const displaySelectedSummary = selectedNode?.ruleSummary
    ? localizeNodeSummary(selectedNode, locale, blockMeta, isTemplateDerived)
    : '';
  const summaryPlaceholder = selectedNode
    ? localizeNodeSummary({ ruleSummary: '', blockType: selectedNode.blockType }, locale, blockMeta, isTemplateDerived)
    : '';

  const edgeTargetCandidates = selectedNode
    ? workflow.nodes.filter((n) => n.id !== selectedNode.id)
    : [];
  const selectedTargetNode = edgeTargetCandidates.find((n) => n.id === edgeTarget) ?? null;
  const availablePorts = blockMeta?.ports?.length ? blockMeta.ports : ['pass', 'fail', 'error'];
  const isDuplicateOutgoingEdge = Boolean(
    selectedNode &&
      edgeTarget &&
      workflow.edges.some(
        (e) =>
          e.fromNodeId === selectedNode.id &&
          e.fromPort === edgePort &&
          e.toNodeId === edgeTarget,
      ),
  );

  const handleJsonChange = (raw: string) => {
    setJsonDraft(raw);
    if (!selectedNode) return;
    const trimmed = raw.trim();
    if (!trimmed) {
      setJsonError(t('workflow.inspector.invalidJson'));
      return;
    }
    try {
      const parsed: unknown = JSON.parse(raw);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        setJsonError(t('workflow.inspector.invalidJson'));
        return;
      }
      const nextParams = parsed as Record<string, unknown>;
      lastCommittedJsonRef.current = JSON.stringify(nextParams, null, 2);
      setJsonError('');
      onUpdateNode({ ...selectedNode, params: nextParams });
    } catch {
      setJsonError(t('workflow.inspector.invalidJson'));
    }
  };

  const handleJsonBlur = () => {
    if (!selectedNode) return;
    const trimmed = jsonDraft.trim();
    if (!trimmed) {
      const emptyObj: Record<string, unknown> = {};
      const formatted = JSON.stringify(emptyObj, null, 2);
      lastCommittedJsonRef.current = formatted;
      setJsonDraft(formatted);
      setJsonError('');
      onUpdateNode({ ...selectedNode, params: emptyObj });
      return;
    }
    try {
      const parsed: unknown = JSON.parse(jsonDraft);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        setJsonError(t('workflow.inspector.invalidJson'));
        return;
      }
      const nextParams = parsed as Record<string, unknown>;
      const formatted = JSON.stringify(nextParams, null, 2);
      lastCommittedJsonRef.current = formatted;
      setJsonDraft(formatted);
      setJsonError('');
      onUpdateNode({ ...selectedNode, params: nextParams });
    } catch {
      setJsonError(t('workflow.inspector.invalidJson'));
    }
  };

  return (
    <aside
      className="rh-inspector"
      aria-label={t('workflow.inspector.authoringBadge')}
      data-testid="workflow-authoring-inspector"
    >
      <div className="rh-pane-header">
        <div className="min-w-0">
          <strong className="block truncate text-[12.5px] text-[var(--rh-text-primary)]">
            {displaySelectedTitle}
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
                    data-testid="inspector-node-title-input"
                    value={displaySelectedTitle}
                    onChange={(e) =>
                      onUpdateNode({ ...selectedNode, title: e.target.value })
                    }
                  />
                </label>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.inspector.ruleSummary')}</span>
                  <Input
                    aria-label={t('workflow.inspector.ruleSummary')}
                    data-testid="inspector-rule-summary-input"
                    placeholder={summaryPlaceholder}
                    value={displaySelectedSummary}
                    onChange={(e) =>
                      onUpdateNode({ ...selectedNode, ruleSummary: e.target.value })
                    }
                  />
                </label>

                {/* Block-specific schema fields */}
                {(blockMeta?.fields ?? []).map((f) => {
                  const val = selectedNode.params?.[f.key];
                  const label = sanitizeInternalIdentifiers(isZh ? f.labelZh : f.labelEn, locale);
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
                    const rawStr = val === undefined || val === null ? '' : String(val);
                    const effectiveOpt = f.options.includes(rawStr) ? rawStr : (f.options[0] ?? '');
                    const selectVal = effectiveOpt === '' ? ANY_OPTION_SENTINEL : effectiveOpt;
                    return (
                      <label key={f.key} className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <span>{label}</span>
                        <Select
                          value={selectVal}
                          onValueChange={(v) => {
                            if (v !== null) {
                              setParam(v === ANY_OPTION_SENTINEL ? '' : v);
                            }
                          }}
                        >
                          <SelectTrigger aria-label={label} data-testid={`inspector-param-${f.key}`}>
                            <SelectValue>{localizeBlockOption(locale, f.key, effectiveOpt)}</SelectValue>
                          </SelectTrigger>
                          <SelectPopup>
                            {f.options.map((opt) => (
                              <SelectItem
                                key={opt || ANY_OPTION_SENTINEL}
                                value={opt || ANY_OPTION_SENTINEL}
                              >
                                {localizeBlockOption(locale, f.key, opt)}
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
                          data-testid={`inspector-param-${f.key}`}
                          className="min-h-[64px] text-[11.5px]"
                          value={val === undefined || val === null ? '' : String(val)}
                          onChange={(e) => setParam(e.target.value)}
                        />
                      </label>
                    );
                  }
                  if (f.kind === 'number') {
                    const numVal =
                      typeof val === 'number'
                        ? val
                        : val !== undefined && val !== null && String(val).trim() !== '' && Number.isFinite(Number(val))
                          ? Number(val)
                          : undefined;
                    const defaultNum =
                      typeof blockMeta?.defaultParams?.[f.key] === 'number'
                        ? (blockMeta.defaultParams[f.key] as number)
                        : 0;
                    return (
                      <label key={f.key} className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <span>{label}</span>
                        <NumericDraftInput
                          nodeId={selectedNode.id}
                          value={numVal}
                          fallback={defaultNum}
                          ariaLabel={label}
                          placeholder={f.placeholder}
                          testId={`inspector-param-${f.key}`}
                          onCommit={(next) => setParam(next)}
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
                        placeholder={f.placeholder}
                        value={
                          Array.isArray(val)
                            ? val.join(',')
                            : val === undefined || val === null
                              ? ''
                              : String(val)
                        }
                        onChange={(e) => setParam(e.target.value)}
                      />
                    </label>
                  );
                })}

                {/* Fallback generic JSON editor when block has no explicit schema fields */}
                {(blockMeta?.fields?.length ?? 0) === 0 && (
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('workflow.inspector.paramsJson')}</span>
                    <Textarea
                      aria-label={t('workflow.inspector.paramsJson')}
                      aria-invalid={Boolean(jsonError)}
                      data-testid="inspector-params-json"
                      className={`min-h-[84px] text-[11.5px] ${
                        jsonError ? 'border-[var(--rh-danger)] focus-visible:border-[var(--rh-danger)]' : ''
                      }`}
                      value={jsonDraft}
                      onChange={(e) => handleJsonChange(e.target.value)}
                      onBlur={handleJsonBlur}
                    />
                    {jsonError && (
                      <span
                        role="alert"
                        data-testid="inspector-params-json-error"
                        className="text-[11px] text-[var(--rh-danger)]"
                      >
                        {jsonError}
                      </span>
                    )}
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
                      .map((e) => {
                        const targetNode = workflow.nodes.find((n) => n.id === e.toNodeId);
                        const targetLabel = targetNode ? getNodeDisplayTitle(targetNode) : e.toNodeId;
                        return (
                          <div
                            key={e.id}
                            data-testid={`inspector-edge-row-${e.id}`}
                            className="flex items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2 py-1 text-[11px]"
                          >
                            <span className="min-w-0 truncate text-[var(--rh-text-primary)]">
                              <span className="font-medium text-[var(--rh-text-secondary)]">
                                {localizePortLabel(locale, e.fromPort)}
                              </span>
                              <span className="mx-1 text-[var(--rh-text-muted)]">-&gt;</span>
                              <span>{targetLabel}</span>
                            </span>
                            <Button
                              size="xs"
                              variant="ghost"
                              aria-label={`${t('workflow.inspector.removeEdge')} ${e.id}`}
                              data-testid={`inspector-remove-edge-${e.id}`}
                              onClick={() => onRemoveEdge(e.id)}
                            >
                              <Trash2Icon className="h-3 w-3" />
                            </Button>
                          </div>
                        );
                      })}
                  </div>
                  <div className="mt-2 flex flex-wrap items-center gap-1.5">
                    <Select value={edgePort} onValueChange={(v) => v && setEdgePort(v)}>
                      <SelectTrigger
                        aria-label={t('workflow.inspector.portLabel')}
                        data-testid="inspector-edge-port-select"
                        className="h-7 w-[104px] text-[11px]"
                      >
                        <SelectValue>{localizePortLabel(locale, edgePort)}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {availablePorts.map((p) => (
                          <SelectItem key={p} value={p}>
                            {localizePortLabel(locale, p)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                    <Select
                      value={edgeTarget}
                      disabled={edgeTargetCandidates.length === 0}
                      onValueChange={(v) => v && setEdgeTarget(v)}
                    >
                      <SelectTrigger
                        aria-label={t('workflow.inspector.targetNodeLabel')}
                        data-testid="inspector-edge-target-select"
                        className="h-7 flex-1 text-[11px]"
                      >
                        <SelectValue>
                          {selectedTargetNode
                            ? getNodeDisplayTitle(selectedTargetNode)
                            : t('workflow.inspector.noTargetNodes')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {edgeTargetCandidates.map((n) => (
                          <SelectItem key={n.id} value={n.id}>
                            {getNodeDisplayTitle(n)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                    <Button
                      size="xs"
                      variant="outline"
                      aria-label={t('workflow.inspector.addEdge')}
                      data-testid="inspector-add-edge-btn"
                      disabled={
                        !edgeTarget ||
                        edgeTarget === selectedNode.id ||
                        isDuplicateOutgoingEdge
                      }
                      onClick={() => {
                        if (edgeTarget && edgeTarget !== selectedNode.id) {
                          onAddEdge(selectedNode.id, edgePort, edgeTarget);
                        }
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
                  <NumericDraftInput
                    nodeId={selectedNode.id}
                    value={selectedNode.policy?.timeoutSec ?? 30}
                    fallback={30}
                    min={0}
                    ariaLabel={t('workflow.policy.timeout')}
                    testId="policy-timeout-input"
                    onCommit={(timeoutSec) => {
                      const policy: ExecPolicy = {
                        ...(selectedNode.policy ?? {}),
                        timeoutSec,
                      };
                      onUpdateNode({ ...selectedNode, policy });
                    }}
                  />
                </label>
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('workflow.policy.retries')}</span>
                  <NumericDraftInput
                    nodeId={selectedNode.id}
                    value={selectedNode.policy?.retries ?? 0}
                    fallback={0}
                    min={0}
                    ariaLabel={t('workflow.policy.retries')}
                    testId="policy-retries-input"
                    onCommit={(retries) => {
                      const policy: ExecPolicy = {
                        ...(selectedNode.policy ?? {}),
                        retries,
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
