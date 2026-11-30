import {
  BotIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  Code2Icon,
  FileCode2Icon,
  FolderOpenIcon,
  GlobeIcon,
  Link2Icon,
  LockIcon,
  PencilIcon,
  PlusIcon,
  RotateCcwIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  WorkflowIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  CodeBlock,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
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
import type { HostRecord } from '@/lib/bridge';
import type { ConnectorConfig } from '@/lib/settings-schema';
import { stripCjkInMono, translate } from '@/lib/i18n';
import {
  CONCURRENCY_KEY_PRESETS,
  defaultPortsForNodeType,
  isCustomNode,
  type ArtifactKind,
  type ArtifactSpec,
  type BatchStrategy,
  type BlockMeta,
  type BranchCase,
  type CustomNodeDef,
  type CustomNodeInputField,
  type ExecPolicy,
  type RunDetail,
  type ValidationIssue,
  type WorkflowAgentHandoffPayload,
  type WorkflowDefinition,
  type WorkflowInputField,
  type WorkflowInputFieldType,
  type WorkflowNode,
  type WorkflowTarget,
} from '@/lib/workflow-types';
import { VariablePicker, insertVariableAtCursor } from './VariablePicker';
import {
  isZhLocale,
  localizeBlockOption,
  localizeNodeSummary,
  localizeNodeTitle,
  localizePortLabel,
  localizeTargetLabel,
  localizeWorkflowName,
  localizeWorkflowText,
  sanitizeInternalIdentifiers,
} from './workflowLocalization';

const ANY_OPTION_SENTINEL = '__routehelm_any__';
const NONE_SENTINEL = '__routehelm_none__';

const INPUT_FIELD_TYPES: WorkflowInputFieldType[] = [
  'text',
  'textarea',
  'secret',
  'host',
  'hosts',
  'select',
  'number',
  'boolean',
];

const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'] as const;
const ARTIFACT_KINDS: ArtifactKind[] = ['url_copy', 'qr', 'metrics_table', 'text_file'];
const TARGET_OPTIONS: WorkflowTarget[] = ['host', 'connector', 'local', 'ai', 'memory'];
const READONLY_AI_TOOLS = [
  'vps_facts_read',
  'logs_search',
  'read_skill',
  'workflow_list',
  'updater_check',
] as const;

interface NumericDraftInputProps {
  nodeId: string;
  value: number | undefined;
  fallback: number;
  min?: number;
  max?: number;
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
  max,
  ariaLabel,
  placeholder,
  testId,
  onCommit,
}: NumericDraftInputProps): React.ReactElement {
  const initialStr =
    value === undefined || value === null || Number.isNaN(value) ? '' : String(value);
  const [draft, setDraft] = useState(initialStr);
  const focusedRef = useRef(false);
  const prevNodeIdRef = useRef(nodeId);

  const clamp = (n: number): number => {
    let out = n;
    if (min !== undefined) out = Math.max(min, out);
    if (max !== undefined) out = Math.min(max, out);
    return out;
  };

  useEffect(() => {
    const nextStr =
      value === undefined || value === null || Number.isNaN(value) ? '' : String(value);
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
          onCommit(clamp(parsed));
        }
      }}
      onBlur={() => {
        focusedRef.current = false;
        const trimmed = draft.trim();
        if (trimmed === '') {
          const safe = clamp(fallback);
          setDraft(String(safe));
          onCommit(safe);
          return;
        }
        const parsed = Number(trimmed);
        const safe = Number.isFinite(parsed) ? clamp(parsed) : clamp(fallback);
        setDraft(String(safe));
        onCommit(safe);
      }}
    />
  );
}

interface VarFieldProps {
  locale: string;
  workflow: WorkflowDefinition;
  nodeId: string;
  customNodes?: CustomNodeDef[];
  label: string;
  value: string;
  onChange: (next: string) => void;
  multiline?: boolean;
  mono?: boolean;
  placeholder?: string;
  rows?: number;
  testId?: string;
  pickerTestId?: string;
}

function VarField({
  locale,
  workflow,
  nodeId,
  customNodes,
  label,
  value,
  onChange,
  multiline,
  mono,
  placeholder,
  rows,
  testId,
  pickerTestId,
}: VarFieldProps): React.ReactElement {
  const inputRef = useRef<HTMLInputElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  const handleInsert = (token: string) => {
    const el = multiline ? textareaRef.current : inputRef.current;
    insertVariableAtCursor(el, value, token, onChange);
  };

  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between gap-1.5">
        <span className="text-[11.5px] text-[var(--rh-text-secondary)]">{label}</span>
        <VariablePicker
          locale={locale}
          workflow={workflow}
          currentNodeId={nodeId}
          customNodes={customNodes}
          onInsert={handleInsert}
          testId={pickerTestId}
        />
      </div>
      {multiline ? (
        <Textarea
          ref={textareaRef}
          aria-label={label}
          data-testid={testId}
          placeholder={placeholder}
          rows={rows ?? 4}
          className={`min-h-[76px] text-[11.5px] ${mono ? 'font-mono' : ''}`}
          style={mono ? { fontFamily: 'var(--rh-font-sans)' } : undefined}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : (
        <Input
          ref={inputRef}
          aria-label={label}
          data-testid={testId}
          placeholder={placeholder}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </div>
  );
}

interface InputFieldsEditorProps {
  locale: string;
  title: string;
  fields: WorkflowInputField[];
  isTemplateDerived?: boolean;
  onChange: (next: WorkflowInputField[]) => void;
  testIdPrefix: string;
}

function InputFieldsEditor({
  locale,
  title,
  fields,
  isTemplateDerived = false,
  onChange,
  testIdPrefix,
}: InputFieldsEditorProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);

  const typeLabel = (ft: WorkflowInputFieldType): string => {
    const map: Record<WorkflowInputFieldType, [string, string]> = {
      text: ['单行文本', 'Text'],
      textarea: ['多行文本', 'Textarea'],
      secret: ['密钥句柄', 'Secret Ref'],
      host: ['单台主机', 'Single Host'],
      hosts: ['多台主机', 'Multiple Hosts'],
      select: ['下拉选项', 'Select'],
      number: ['数值', 'Number'],
      boolean: ['开关', 'Boolean'],
    };
    const pair = map[ft] ?? map.text;
    return isZh ? pair[0] : pair[1];
  };

  const addField = () => {
    const idx = fields.length + 1;
    onChange([
      ...fields,
      {
        key: `param_${idx}`,
        label: isZh ? `参数 ${idx}` : `Param ${idx}`,
        type: 'text',
        required: false,
        defaultValue: '',
        placeholder: '',
      },
    ]);
  };

  const updateAt = (idx: number, patch: Partial<WorkflowInputField>) => {
    onChange(fields.map((f, i) => (i === idx ? { ...f, ...patch } : f)));
  };

  const removeAt = (idx: number) => {
    onChange(fields.filter((_, i) => i !== idx));
  };

  return (
    <div className="flex flex-col gap-2" data-testid={`${testIdPrefix}-editor`}>
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">{title}</span>
        <Button
          type="button"
          size="xs"
          variant="outline"
          data-testid={`${testIdPrefix}-add-btn`}
          onClick={addField}
        >
          <PlusIcon className="h-3 w-3" />
          {t('workflow.inspector.addField')}
        </Button>
      </div>

      {fields.length === 0 ? (
        <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)]">
          {t('workflow.inspector.emptyFields')}
        </div>
      ) : (
        <div className="flex flex-col gap-2">
          {fields.map((f, idx) => (
            <div
              key={idx}
              data-testid={`${testIdPrefix}-row-${idx}`}
              className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-2"
            >
              <div className="flex items-center gap-1.5">
                <Input
                  aria-label={t('workflow.inspector.fieldKey')}
                  data-testid={`${testIdPrefix}-key-${idx}`}
                  placeholder="targetHostId"
                  className="mono h-7 flex-1 text-[11px]"
                  value={f.key}
                  onChange={(e) => updateAt(idx, { key: e.target.value.replace(/\s+/g, '') })}
                />
                <Input
                  aria-label={t('workflow.inspector.fieldLabel')}
                  data-testid={`${testIdPrefix}-label-${idx}`}
                  placeholder={t('workflow.inspector.fieldLabel')}
                  className="h-7 flex-1 text-[11px]"
                  value={isTemplateDerived ? localizeWorkflowText(f.label, locale) : f.label}
                  onChange={(e) => updateAt(idx, { label: e.target.value })}
                />
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  aria-label={`${t('workflow.inspector.removeField')} ${f.key || idx}`}
                  data-testid={`${testIdPrefix}-remove-${idx}`}
                  onClick={() => removeAt(idx)}
                >
                  <Trash2Icon className="h-3 w-3" />
                </Button>
              </div>
              <div className="flex items-center gap-1.5">
                <Select
                  value={f.type}
                  onValueChange={(v) => {
                    if (v) updateAt(idx, { type: v as WorkflowInputFieldType });
                  }}
                >
                  <SelectTrigger
                    aria-label={t('workflow.inspector.fieldType')}
                    data-testid={`${testIdPrefix}-type-${idx}`}
                    className="h-7 w-[112px] text-[11px]"
                  >
                    <SelectValue>{typeLabel(f.type)}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {INPUT_FIELD_TYPES.map((ft) => (
                      <SelectItem key={ft} value={ft}>
                        {typeLabel(ft)}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
                <Input
                  aria-label={t('workflow.inspector.fieldDefault')}
                  placeholder={t('workflow.inspector.fieldDefault')}
                  className="h-7 flex-1 text-[11px]"
                  value={
                    f.defaultValue === undefined || f.defaultValue === null
                      ? ''
                      : String(f.defaultValue)
                  }
                  onChange={(e) => updateAt(idx, { defaultValue: e.target.value })}
                />
                <label className="flex shrink-0 items-center gap-1 text-[10.5px] text-[var(--rh-text-secondary)]">
                  <Switch
                    checked={Boolean(f.required)}
                    aria-label={t('workflow.inspector.fieldRequired')}
                    onCheckedChange={(checked) => updateAt(idx, { required: checked })}
                  />
                  <span>{t('workflow.inspector.fieldRequired')}</span>
                </label>
              </div>
              {f.type === 'select' && (
                <Input
                  aria-label={t('workflow.inspector.fieldOptions')}
                  placeholder={isZh ? '选项，逗号分隔，如 fast,balanced,safe' : 'Options comma-separated, e.g. fast,balanced'}
                  className="h-7 text-[11px]"
                  value={(f.options ?? []).map((o) => o.value).join(', ')}
                  onChange={(e) => {
                    const opts = e.target.value
                      .split(',')
                      .map((s) => s.trim())
                      .filter(Boolean)
                      .map((v) => ({ label: v, value: v }));
                    updateAt(idx, { options: opts });
                  }}
                />
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export interface NodeInspectorProps {
  locale: string;
  mode: 'authoring' | 'replay';
  workflow: WorkflowDefinition;
  blocks?: BlockMeta[];
  customNodes?: CustomNodeDef[];
  hosts?: HostRecord[];
  connectors?: ConnectorConfig[];
  providers?: { id: string; models: string[] }[];
  selectedNode: WorkflowNode | null;
  blockMeta: BlockMeta | null;
  selectedRun: RunDetail | null;
  validationIssues: ValidationIssue[];
  onSelectNode?: (nodeId: string) => void;
  onUpdateNode: (next: WorkflowNode) => void;
  onEditCustomNode?: (def: CustomNodeDef) => void;
  onAddEdge: (fromNodeId: string, fromPort: string, toNodeId: string) => void;
  onRemoveEdge: (edgeId: string) => void;
  onDeleteNode: (nodeId: string) => void;
  onRerunFromNode?: (
    run: RunDetail,
    nodeId: string,
    patchedConfig?: Record<string, unknown>,
  ) => void;
  onOpenAgentRescue: (payload: WorkflowAgentHandoffPayload) => void;
}

export function NodeInspector({
  locale,
  mode,
  workflow,
  blocks,
  customNodes = [],
  hosts = [],
  connectors = [],
  providers = [],
  selectedNode,
  blockMeta,
  selectedRun,
  validationIssues,
  onSelectNode,
  onUpdateNode,
  onEditCustomNode,
  onAddEdge,
  onRemoveEdge,
  onDeleteNode,
  onRerunFromNode,
  onOpenAgentRescue,
}: NodeInspectorProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const tr = (key: string, zh: string, en: string): string => {
    const val = translate(locale, key);
    return val !== key ? val : isZh ? zh : en;
  };
  const isZh = isZhLocale(locale);
  const isTemplateDerived = Boolean(
    workflow.templateId || workflow.isOfficial || selectedRun?.definitionSnapshot?.templateId,
  );

  const blockByType = useMemo(
    () => new Map((blocks ?? []).map((b) => [b.type, b])),
    [blocks],
  );
  const customById = useMemo(
    () => new Map(customNodes.map((c) => [c.id, c])),
    [customNodes],
  );

  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [replayTab, setReplayTab] = useState<'input' | 'output' | 'logs'>('output');
  const [selectedHostId, setSelectedHostId] = useState('');
  const [edgePort, setEdgePort] = useState('out');
  const [edgeTarget, setEdgeTarget] = useState('');

  useEffect(() => {
    setAdvancedOpen(false);
  }, [selectedNode?.id]);

  // Local JSON draft + inline validation for raw/fallback JSON editors
  const [jsonDraft, setJsonDraft] = useState('{}');
  const [jsonError, setJsonError] = useState('');
  const lastJsonNodeIdRef = useRef<string | null>(null);
  const lastCommittedJsonRef = useRef<string>('{}');

  const workflowNodesRef = useRef(workflow.nodes);
  workflowNodesRef.current = workflow.nodes;

  const nodeType = selectedNode ? selectedNode.type || selectedNode.blockType || '' : '';
  const nodeConfig = useMemo<Record<string, unknown>>(
    () => (selectedNode ? selectedNode.config ?? selectedNode.params ?? {} : {}),
    [selectedNode],
  );

  useEffect(() => {
    const runHostIds = selectedRun?.hostIds ?? [];
    if (runHostIds.length > 0 && !runHostIds.includes(selectedHostId)) {
      setSelectedHostId(runHostIds[0]);
    }
  }, [selectedRun, selectedHostId]);

  const availablePorts = useMemo(() => {
    if (!selectedNode) return ['out'];
    if (nodeType === 'logic.branch') {
      return defaultPortsForNodeType('logic.branch', nodeConfig);
    }
    if (blockMeta?.ports?.length) return blockMeta.ports;
    return defaultPortsForNodeType(nodeType, nodeConfig);
  }, [selectedNode, nodeType, nodeConfig, blockMeta]);

  const prevEdgeNodeIdRef = useRef<string | undefined>(undefined);
  useEffect(() => {
    const curId = selectedNode?.id;
    const curParentId = selectedNode?.parentId ?? '';
    const candidates = workflowNodesRef.current.filter((n) => {
      const nType = n.type || n.blockType || '';
      return (
        n.id !== curId &&
        (n.parentId ?? '') === curParentId &&
        nType !== 'trigger.form' &&
        nType !== 'trigger.cron'
      );
    });
    if (prevEdgeNodeIdRef.current !== curId) {
      prevEdgeNodeIdRef.current = curId;
      setEdgePort(availablePorts[0] ?? 'out');
      setEdgeTarget(candidates[0]?.id ?? '');
      return;
    }
    setEdgePort((prev) => (availablePorts.includes(prev) ? prev : (availablePorts[0] ?? 'out')));
    setEdgeTarget((prev) =>
      prev && prev !== curId && candidates.some((n) => n.id === prev)
        ? prev
        : (candidates[0]?.id ?? ''),
    );
  }, [selectedNode?.id, selectedNode?.parentId, availablePorts, workflow.nodes]);

  const serializedConfig = useMemo(() => JSON.stringify(nodeConfig, null, 2), [nodeConfig]);
  useEffect(() => {
    const curId = selectedNode?.id ?? null;
    if (lastJsonNodeIdRef.current !== curId) {
      lastJsonNodeIdRef.current = curId;
      lastCommittedJsonRef.current = serializedConfig;
      setJsonDraft(serializedConfig);
      setJsonError('');
      return;
    }
    if (serializedConfig !== lastCommittedJsonRef.current) {
      lastCommittedJsonRef.current = serializedConfig;
      setJsonDraft(serializedConfig);
      setJsonError('');
    }
  }, [selectedNode?.id, serializedConfig]);

  const nodeIssues = validationIssues.filter((iss) => iss.nodeId === selectedNode?.id);

  const getNodeDisplayTitle = (node: WorkflowNode): string =>
    localizeNodeTitle(node, locale, blockByType.get(node.type || node.blockType || '') ?? null, isTemplateDerived);

  const updateConfig = (patch: Record<string, unknown>) => {
    if (!selectedNode) return;
    const nextConfig = { ...nodeConfig, ...patch };
    onUpdateNode({
      ...selectedNode,
      config: nextConfig,
      params: nextConfig,
    });
  };

  // --- REPLAY INSPECTOR MODE ---
  const steps = selectedRun?.steps ?? [];
  const nodeHasAnyStep = Boolean(selectedNode && steps.some((s) => s.nodeId === selectedNode.id));
  const exactStep = selectedNode
    ? steps.find(
        (s) =>
          s.nodeId === selectedNode.id &&
          (!selectedHostId || !s.hostId || s.hostId === selectedHostId),
      ) ?? steps.find((s) => s.nodeId === selectedNode.id)
    : undefined;
  const activeStep =
    exactStep ??
    (!nodeHasAnyStep
      ? steps.find((s) => !selectedHostId || s.hostId === selectedHostId) ?? steps[0]
      : undefined);

  if (mode === 'replay') {
    const displayNodeId =
      exactStep?.nodeId ??
      (nodeHasAnyStep ? selectedNode?.id : (activeStep?.nodeId ?? selectedNode?.id)) ??
      'workflow';
    const hostIds = selectedRun?.hostIds ?? [];
    const replayNodes = (() => {
      const base = selectedRun?.definitionSnapshot?.nodes?.length
        ? selectedRun.definitionSnapshot.nodes
        : workflow.nodes;
      const seen = new Set(base.map((n) => n.id));
      const extras = steps
        .filter((s) => !seen.has(s.nodeId) && (seen.add(s.nodeId), true))
        .map((s) => ({
          id: s.nodeId,
          title: localizeNodeTitle(
            { label: s.blockType || s.nodeId, type: s.blockType },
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
      activeStep?.logsText ||
        activeStep?.errorText ||
        `[no logs for ${displayNodeId} on ${selectedHostId || 'local'}]`,
    );

    const buildHandoff = (): WorkflowAgentHandoffPayload => {
      const targetNode =
        selectedRun?.definitionSnapshot?.nodes?.find((n) => n.id === displayNodeId) ??
        selectedNode;
      const hs = selectedHostId ? selectedRun?.hostStates?.[selectedHostId] : undefined;
      return {
        workflowId: selectedRun?.workflowId || workflow.id,
        workflowName: selectedRun?.workflowName || localizeWorkflowName(workflow, locale),
        runId: selectedRun?.id,
        nodeId: displayNodeId,
        nodeLabel: targetNode ? getNodeDisplayTitle(targetNode) : displayNodeId,
        nodeType: targetNode?.type || activeStep?.blockType || '',
        hostId: selectedHostId || selectedRun?.hostIds?.[0],
        hostName: hs?.hostName,
        error: activeStep?.errorText || hs?.error || selectedRun?.summary,
        logsExcerpt: activeStep?.logsText?.slice(-1200) || activeStep?.errorText,
      };
    };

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

        <Tabs
          value={replayTab}
          onValueChange={(v) => setReplayTab(v as 'input' | 'output' | 'logs')}
        >
          <TabsList>
            <TabsTab value="input">{t('workflow.inspector.tabInput')}</TabsTab>
            <TabsTab value="output">{t('workflow.inspector.tabOutput')}</TabsTab>
            <TabsTab value="logs">{t('workflow.inspector.tabLogs')}</TabsTab>
          </TabsList>
        </Tabs>

        <ScrollArea className="flex-1 p-3">
          <div className="flex flex-col gap-2.5">
            {replayTab === 'logs' ? (
              <CodeBlock code={cleanLogs} data-testid="replay-inspector-logs" />
            ) : (
              <CodeBlock code={stripCjkInMono(jsonPayload)} data-testid="replay-inspector-json" />
            )}

            {selectedRun && (
              <div className="flex flex-wrap items-center gap-1.5 pt-1">
                {onRerunFromNode && (
                  <Button
                    size="sm"
                    variant="outline"
                    aria-label={t('workflow.canvas.rerunFromNode')}
                    data-testid="replay-rerun-from-node-btn"
                    onClick={() => onRerunFromNode(selectedRun, displayNodeId)}
                  >
                    <RotateCcwIcon className="h-3.5 w-3.5" />
                    {t('workflow.canvas.rerunFromNode')}
                  </Button>
                )}
                <Button
                  size="sm"
                  variant="agent"
                  aria-label={t('workflow.inspector.openAgentRescue')}
                  data-testid="replay-open-agent-rescue"
                  onClick={() => onOpenAgentRescue(buildHandoff())}
                >
                  <BotIcon className="h-3.5 w-3.5" />
                  {t('workflow.inspector.openAgentRescue')}
                </Button>
              </div>
            )}
          </div>
        </ScrollArea>
      </aside>
    );
  }

  // --- AUTHORING INSPECTOR MODE ---
  const displaySelectedTitle = selectedNode
    ? localizeNodeTitle(selectedNode, locale, blockMeta, isTemplateDerived)
    : localizeWorkflowName(workflow, locale);
  const displaySelectedSummary = selectedNode?.ruleSummary
    ? localizeNodeSummary(selectedNode, locale, blockMeta, isTemplateDerived)
    : '';
  const summaryPlaceholder = selectedNode
    ? localizeNodeSummary({ ruleSummary: '', type: nodeType }, locale, blockMeta, isTemplateDerived)
    : '';

  const edgeTargetCandidates = selectedNode
    ? workflow.nodes.filter(
        (n) =>
          n.id !== selectedNode.id &&
          (n.parentId ?? '') === (selectedNode.parentId ?? '') &&
          n.type !== 'trigger.form' &&
          n.type !== 'trigger.cron',
      )
    : [];
  const selectedTargetNode = edgeTargetCandidates.find((n) => n.id === edgeTarget) ?? null;
  const isDuplicateOutgoingEdge = Boolean(
    selectedNode &&
      edgeTarget &&
      workflow.edges.some((e) => {
        const src = e.source || e.fromNodeId;
        const dst = e.target || e.toNodeId;
        const port = e.sourceHandle ?? e.fromPort ?? 'out';
        return src === selectedNode.id && port === edgePort && dst === edgeTarget;
      }),
  );

  const batchContainers = workflow.nodes.filter(
    (n) => n.type === 'logic.batch' && n.id !== selectedNode?.id,
  );
  const childCountForBatch =
    selectedNode && nodeType === 'logic.batch'
      ? workflow.nodes.filter((n) => n.parentId === selectedNode.id).length
      : 0;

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
      const nextCfg = parsed as Record<string, unknown>;
      lastCommittedJsonRef.current = JSON.stringify(nextCfg, null, 2);
      setJsonError('');
      onUpdateNode({ ...selectedNode, config: nextCfg, params: nextCfg });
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
      onUpdateNode({ ...selectedNode, config: emptyObj, params: emptyObj });
      return;
    }
    try {
      const parsed: unknown = JSON.parse(jsonDraft);
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        setJsonError(t('workflow.inspector.invalidJson'));
        return;
      }
      const nextCfg = parsed as Record<string, unknown>;
      const formatted = JSON.stringify(nextCfg, null, 2);
      lastCommittedJsonRef.current = formatted;
      setJsonDraft(formatted);
      setJsonError('');
      onUpdateNode({ ...selectedNode, config: nextCfg, params: nextCfg });
    } catch {
      setJsonError(t('workflow.inspector.invalidJson'));
    }
  };

  // Render dedicated 12-atomic-node configuration controls
  const renderAtomicNodeConfig = (): React.ReactNode => {
    if (!selectedNode) return null;

    switch (nodeType) {
      case 'trigger.form': {
        const schema = Array.isArray(nodeConfig.inputsSchema)
          ? (nodeConfig.inputsSchema as WorkflowInputField[])
          : Array.isArray(workflow.inputsSchema)
            ? workflow.inputsSchema
            : [];
        return (
          <InputFieldsEditor
            locale={locale}
            title={t('workflow.inspector.formInputsTitle')}
            fields={schema}
            isTemplateDerived={isTemplateDerived}
            testIdPrefix="inspector-form-inputs"
            onChange={(next) => updateConfig({ inputsSchema: next })}
          />
        );
      }

      case 'trigger.cron': {
        const cronExpr = String(nodeConfig.cronExpr ?? workflow.cronExpr ?? '0 * * * *');
        const presets = [
          { expr: '0 * * * *', label: isZh ? '每小时' : 'Hourly' },
          { expr: '*/15 * * * *', label: isZh ? '每 15 分钟' : 'Every 15m' },
          { expr: '0 3 * * *', label: isZh ? '每日 03:00' : 'Daily 03:00' },
        ];
        return (
          <div className="flex flex-col gap-2.5">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.cronExpr')}</span>
              <Input
                aria-label={t('workflow.inspector.cronExpr')}
                data-testid="inspector-cron-expr"
                className="mono"
                placeholder="0 * * * *"
                value={cronExpr}
                onChange={(e) => updateConfig({ cronExpr: e.target.value })}
              />
            </label>
            <div className="flex flex-wrap gap-1">
              {presets.map((p) => (
                <Button
                  key={p.expr}
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() => updateConfig({ cronExpr: p.expr })}
                >
                  {p.label}
                </Button>
              ))}
            </div>
          </div>
        );
      }

      case 'connector.http': {
        const connectorId = String(nodeConfig.connectorId ?? '');
        const method = String(nodeConfig.method ?? 'GET').toUpperCase();
        const path = String(nodeConfig.path ?? '/');
        const body = typeof nodeConfig.body === 'string' ? nodeConfig.body : JSON.stringify(nodeConfig.body ?? '', null, 2);
        const extractJsonPath = String(nodeConfig.extractJsonPath ?? '');
        const activeConnector = connectors.find((c) => c.id === connectorId) ?? null;
        const learnedEndpoints = activeConnector?.endpoints ?? [];

        return (
          <div className="flex flex-col gap-2.5">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.connectorSelect')}</span>
              <Select
                value={connectorId || NONE_SENTINEL}
                onValueChange={(v) => {
                  if (v !== null) updateConfig({ connectorId: v === NONE_SENTINEL ? '' : v });
                }}
              >
                <SelectTrigger
                  aria-label={t('workflow.inspector.connectorSelect')}
                  data-testid="inspector-connector-select"
                >
                  <SelectValue>
                    {activeConnector
                      ? activeConnector.name
                      : connectorId || t('workflow.inspector.connectorNone')}
                  </SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  <SelectItem value={NONE_SENTINEL}>{t('workflow.inspector.connectorNone')}</SelectItem>
                  {connectors.map((c) => (
                    <SelectItem key={c.id} value={c.id}>
                      {c.name} ({c.id})
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </label>

            {learnedEndpoints.length > 0 && (
              <div className="flex flex-col gap-1">
                <span className="text-[11px] font-medium text-[var(--rh-text-muted)]">
                  {t('workflow.inspector.learnedEndpoints')}
                </span>
                <div className="flex flex-wrap gap-1">
                  {learnedEndpoints.map((ep, idx) => (
                    <Button
                      key={`${ep.method}-${ep.path}-${idx}`}
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid={`inspector-learned-ep-${idx}`}
                      onClick={() =>
                        updateConfig({
                          method: ep.method.toUpperCase(),
                          path: ep.path,
                        })
                      }
                      className="h-6 max-w-full px-1.5 text-[10.5px]"
                    >
                      <span className="mono font-semibold text-[var(--rh-primary)]">
                        {stripCjkInMono(ep.method.toUpperCase())}
                      </span>
                      <span className="mono truncate">{stripCjkInMono(ep.path)}</span>
                    </Button>
                  ))}
                </div>
              </div>
            )}

            <div className="flex items-end gap-1.5">
              <label className="flex w-[92px] shrink-0 flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.httpMethod')}</span>
                <Select
                  value={HTTP_METHODS.includes(method as (typeof HTTP_METHODS)[number]) ? method : 'GET'}
                  onValueChange={(v) => v && updateConfig({ method: v })}
                >
                  <SelectTrigger
                    aria-label={t('workflow.inspector.httpMethod')}
                    data-testid="inspector-http-method"
                  >
                    <SelectValue>{method}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    {HTTP_METHODS.map((m) => (
                      <SelectItem key={m} value={m}>
                        {m}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </label>
              <div className="min-w-0 flex-1">
                <VarField
                  locale={locale}
                  workflow={workflow}
                  nodeId={selectedNode.id}
                  customNodes={customNodes}
                  label={t('workflow.inspector.httpPath')}
                  value={path}
                  placeholder="/v1/instances/{{inputs.vmId}}"
                  testId="inspector-http-path"
                  onChange={(next) => updateConfig({ path: next })}
                />
              </div>
            </div>

            {method !== 'GET' && (
              <VarField
                locale={locale}
                workflow={workflow}
                nodeId={selectedNode.id}
                customNodes={customNodes}
                label={t('workflow.inspector.httpBody')}
                value={body === '""' ? '' : body}
                multiline
                rows={3}
                placeholder='{"region":"ap-northeast-1"}'
                testId="inspector-http-body"
                onChange={(next) => updateConfig({ body: next })}
              />
            )}

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.extractJsonPath')}</span>
              <Input
                aria-label={t('workflow.inspector.extractJsonPath')}
                data-testid="inspector-extract-jsonpath"
                className="mono"
                placeholder="data.ip"
                value={extractJsonPath}
                onChange={(e) => updateConfig({ extractJsonPath: e.target.value })}
              />
            </label>
          </div>
        );
      }

      case 'ssh.exec': {
        const hostRef = String(nodeConfig.hostRef ?? '{{inputs.targetHostId}}');
        const script = String(nodeConfig.script ?? nodeConfig.command ?? '');
        const captureRegex = String(nodeConfig.captureRegex ?? '');

        return (
          <div className="flex flex-col gap-2.5">
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.hostRef')}
              value={hostRef}
              placeholder="{{inputs.targetHostId}}"
              testId="inspector-ssh-hostref"
              pickerTestId="inspector-ssh-hostref-var-btn"
              onChange={(next) => updateConfig({ hostRef: next })}
            />
            {hosts.length > 0 && (
              <div className="flex flex-wrap gap-1">
                {hosts.slice(0, 6).map((h) => (
                  <Button
                    key={h.id}
                    type="button"
                    size="xs"
                    variant={hostRef === h.id ? 'primary' : 'outline'}
                    onClick={() => updateConfig({ hostRef: h.id })}
                    className="h-6 text-[10.5px]"
                  >
                    {h.name}
                  </Button>
                ))}
              </div>
            )}

            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.sshScript')}
              value={script}
              multiline
              rows={5}
              placeholder="uname -a && ss -tulnp"
              testId="inspector-ssh-script"
              pickerTestId="inspector-ssh-script-var-btn"
              onChange={(next) => updateConfig({ script: next })}
            />

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.captureRegex')}</span>
              <Input
                aria-label={t('workflow.inspector.captureRegex')}
                data-testid="inspector-ssh-regex"
                className="mono"
                placeholder="latency=([0-9.]+)ms"
                value={captureRegex}
                onChange={(e) => updateConfig({ captureRegex: e.target.value })}
              />
            </label>

            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.parseJson')}
              </span>
              <Switch
                checked={Boolean(nodeConfig.parseJson)}
                aria-label={t('workflow.inspector.parseJson')}
                onCheckedChange={(checked) => updateConfig({ parseJson: checked })}
              />
            </div>

            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.requiresApproval')}
              </span>
              <Switch
                checked={Boolean(nodeConfig.requiresApproval)}
                aria-label={t('workflow.inspector.requiresApproval')}
                onCheckedChange={(checked) => updateConfig({ requiresApproval: checked })}
              />
            </div>
          </div>
        );
      }

      case 'sftp.render': {
        const hostRef = String(nodeConfig.hostRef ?? '{{inputs.targetHostId}}');
        const remotePath = String(nodeConfig.remotePath ?? '/etc/sing-box/config.json');
        const template = String(nodeConfig.template ?? nodeConfig.content ?? '');
        const fileMode = String(nodeConfig.mode ?? '0644');

        return (
          <div className="flex flex-col gap-2.5">
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.hostRef')}
              value={hostRef}
              placeholder="{{inputs.hubHostId}}"
              testId="inspector-sftp-hostref"
              onChange={(next) => updateConfig({ hostRef: next })}
            />
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.remotePath')}
              value={remotePath}
              placeholder="/etc/sing-box/config.json"
              testId="inspector-sftp-path"
              onChange={(next) => updateConfig({ remotePath: next })}
            />
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.renderTemplate')}
              value={template}
              multiline
              rows={5}
              placeholder='{"tag":"{{inputs.nodeName}}"}'
              testId="inspector-sftp-template"
              onChange={(next) => updateConfig({ template: next })}
            />
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.fileMode')}</span>
              <Input
                aria-label={t('workflow.inspector.fileMode')}
                className="mono"
                value={fileMode}
                onChange={(e) => updateConfig({ mode: e.target.value })}
              />
            </label>
            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.readbackVerify')}
              </span>
              <Switch
                checked={nodeConfig.readbackVerify !== false}
                aria-label={t('workflow.inspector.readbackVerify')}
                onCheckedChange={(checked) => updateConfig({ readbackVerify: checked })}
              />
            </div>
            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.rollbackOnFail')}
              </span>
              <Switch
                checked={nodeConfig.rollbackOnFail !== false}
                aria-label={t('workflow.inspector.rollbackOnFail')}
                onCheckedChange={(checked) => updateConfig({ rollbackOnFail: checked })}
              />
            </div>
            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.requiresApproval')}
              </span>
              <Switch
                checked={Boolean(nodeConfig.requiresApproval)}
                aria-label={t('workflow.inspector.requiresApproval')}
                onCheckedChange={(checked) => updateConfig({ requiresApproval: checked })}
              />
            </div>
          </div>
        );
      }

      case 'local.exec': {
        const command = String(nodeConfig.command ?? '');
        const workingDir = String(nodeConfig.workingDir ?? '');
        return (
          <div className="flex flex-col gap-2.5">
            <Alert variant="warning" className="text-[11px]">
              <ShieldAlertIcon className="h-3.5 w-3.5 shrink-0" />
              <span>{t('workflow.inspector.localExecGuard')}</span>
            </Alert>
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.localCommand')}
              value={command}
              multiline
              rows={3}
              placeholder='curl -sS -o /dev/null -w "%{time_total}" https://example.com'
              testId="inspector-local-command"
              onChange={(next) => updateConfig({ command: next })}
            />
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.workingDir')}</span>
              <Input
                aria-label={t('workflow.inspector.workingDir')}
                value={workingDir}
                placeholder={isZh ? '留空使用默认工作目录' : 'Leave empty for default working directory'}
                onChange={(e) => updateConfig({ workingDir: e.target.value })}
              />
            </label>
            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.requiresApproval')}
              </span>
              <Switch
                checked={nodeConfig.requiresApproval !== false}
                aria-label={t('workflow.inspector.requiresApproval')}
                onCheckedChange={(checked) => updateConfig({ requiresApproval: checked })}
              />
            </div>
            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.readOnlyProbe')}
              </span>
              <Switch
                checked={Boolean(nodeConfig.readOnlyProbe)}
                aria-label={t('workflow.inspector.readOnlyProbe')}
                onCheckedChange={(checked) => updateConfig({ readOnlyProbe: checked })}
              />
            </div>
          </div>
        );
      }

      case 'data.transform': {
        const modeVal = String(nodeConfig.mode ?? 'template');
        const template = String(nodeConfig.template ?? '');
        const jsonPath = String(nodeConfig.jsonPath ?? '');
        const rowsExpr = String(nodeConfig.rowsExpr ?? '');
        const captureRegex = String(nodeConfig.captureRegex ?? '');
        const modeLabels: Record<string, string> = {
          template: isZh ? '模板拼接 / 订阅配置' : 'Template / Profile Render',
          jsonpath: isZh ? 'JSON 字段提取' : 'JSONPath Extract',
          regex: isZh ? '正则文本提取' : 'Regex Capture',
          metrics_rows: isZh ? '多机表格汇总' : 'Metrics Table Aggregate',
        };
        const normalizedMode = modeVal === 'table' ? 'metrics_rows' : modeVal;

        return (
          <div className="flex flex-col gap-2.5">
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.transformMode')}</span>
              <Select
                value={normalizedMode in modeLabels ? normalizedMode : 'template'}
                onValueChange={(v) => v && updateConfig({ mode: v })}
              >
                <SelectTrigger aria-label={t('workflow.inspector.transformMode')}>
                  <SelectValue>{modeLabels[normalizedMode] ?? modeVal}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {Object.entries(modeLabels).map(([k, lbl]) => (
                    <SelectItem key={k} value={k}>
                      {lbl}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </label>
            {normalizedMode === 'metrics_rows' && (
              <VarField
                locale={locale}
                workflow={workflow}
                nodeId={selectedNode.id}
                customNodes={customNodes}
                label={t('workflow.inspector.artifactRowsExpr')}
                value={rowsExpr}
                placeholder="{{steps.batch_hosts.output.results}}"
                testId="inspector-transform-rows-expr"
                onChange={(next) => updateConfig({ rowsExpr: next })}
              />
            )}
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.renderTemplate')}
              value={template}
              multiline
              rows={5}
              placeholder="vless://{{steps.deploy.output.uuid}}@{{inputs.hostIp}}:443"
              testId="inspector-transform-template"
              onChange={(next) => updateConfig({ template: next })}
            />
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.extractJsonPath')}</span>
              <Input
                aria-label={t('workflow.inspector.extractJsonPath')}
                className="mono"
                placeholder="results[*].latencyMs"
                value={jsonPath}
                onChange={(e) => updateConfig({ jsonPath: e.target.value })}
              />
            </label>
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.captureRegex')}</span>
              <Input
                aria-label={t('workflow.inspector.captureRegex')}
                className="mono"
                value={captureRegex}
                onChange={(e) => updateConfig({ captureRegex: e.target.value })}
              />
            </label>
            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.encodeBase64')}
              </span>
              <Switch
                checked={Boolean(nodeConfig.encodeBase64)}
                aria-label={t('workflow.inspector.encodeBase64')}
                onCheckedChange={(checked) => updateConfig({ encodeBase64: checked })}
              />
            </div>
          </div>
        );
      }

      case 'logic.branch': {
        const cases: BranchCase[] = Array.isArray(nodeConfig.cases)
          ? (nodeConfig.cases as BranchCase[])
          : [{ port: 'pass', label: isZh ? '达标' : 'Pass', expr: 'true' }];

        const updateCase = (idx: number, patch: Partial<BranchCase>) => {
          updateConfig({
            cases: cases.map((c, i) => (i === idx ? { ...c, ...patch } : c)),
          });
        };

        return (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                {t('workflow.inspector.branchCases')}
              </span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="inspector-branch-add-case"
                onClick={() =>
                  updateConfig({
                    cases: [
                      ...cases,
                      {
                        port: `case_${cases.length + 1}`,
                        label: isZh ? `分支 ${cases.length + 1}` : `Branch ${cases.length + 1}`,
                        expr: '',
                      },
                    ],
                  })
                }
              >
                <PlusIcon className="h-3 w-3" />
                {t('workflow.inspector.addBranchCase')}
              </Button>
            </div>
            {cases.map((c, idx) => (
              <div
                key={idx}
                data-testid={`inspector-branch-case-${idx}`}
                className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-2"
              >
                <div className="flex items-center gap-1.5">
                  <Input
                    aria-label={t('workflow.inspector.portLabel')}
                    data-testid={`inspector-branch-case-port-${idx}`}
                    className="mono h-7 w-[92px] text-[11px]"
                    placeholder="pass"
                    value={c.port}
                    onChange={(e) => updateCase(idx, { port: e.target.value.replace(/\s+/g, '') })}
                  />
                  <Input
                    aria-label={t('workflow.inspector.fieldLabel')}
                    className="h-7 flex-1 text-[11px]"
                    placeholder={isZh ? '分支名称' : 'Branch label'}
                    value={isTemplateDerived ? localizeWorkflowText(c.label, locale) : c.label}
                    onChange={(e) => updateCase(idx, { label: e.target.value })}
                  />
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    disabled={cases.length <= 1}
                    aria-label={t('workflow.inspector.removeField')}
                    onClick={() => updateConfig({ cases: cases.filter((_, i) => i !== idx) })}
                  >
                    <Trash2Icon className="h-3 w-3" />
                  </Button>
                </div>
                <VarField
                  locale={locale}
                  workflow={workflow}
                  nodeId={selectedNode.id}
                  customNodes={customNodes}
                  label={t('workflow.inspector.branchExpr')}
                  value={c.expr}
                  placeholder="{{steps.speed.output.mbps}} >= 50"
                  testId={`inspector-branch-expr-${idx}`}
                  onChange={(next) => updateCase(idx, { expr: next })}
                />
              </div>
            ))}
            <div className="text-[11px] text-[var(--rh-text-muted)]">
              {t('workflow.inspector.branchDefaultNote')}
            </div>
          </div>
        );
      }

      case 'logic.batch': {
        const itemsExpr = String(nodeConfig.itemsExpr ?? '{{inputs.hostIds}}');
        const strategy = (String(nodeConfig.strategy ?? 'canary') as BatchStrategy) || 'canary';
        const maxConcurrency =
          typeof nodeConfig.maxConcurrency === 'number' ? nodeConfig.maxConcurrency : 3;

        const strategyLabels: Record<BatchStrategy, string> = {
          serial: t('workflow.option.mode.serial'),
          parallel: t('workflow.option.mode.parallel'),
          canary: t('workflow.option.mode.canary'),
        };

        return (
          <div className="flex flex-col gap-2.5">
            <div className="flex items-center justify-between rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px]">
              <span className="text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.batchChildCount')}
              </span>
              <Badge variant="primary" className="mono">
                {childCountForBatch}
              </Badge>
            </div>
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.batchItemsExpr')}
              value={itemsExpr}
              placeholder="{{inputs.hostIds}}"
              testId="inspector-batch-items-expr"
              onChange={(next) => updateConfig({ itemsExpr: next })}
            />
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.batchStrategy')}</span>
              <Select
                value={strategy in strategyLabels ? strategy : 'canary'}
                onValueChange={(v) => v && updateConfig({ strategy: v })}
              >
                <SelectTrigger
                  aria-label={t('workflow.inspector.batchStrategy')}
                  data-testid="inspector-batch-strategy"
                >
                  <SelectValue>{strategyLabels[strategy] ?? strategy}</SelectValue>
                </SelectTrigger>
                <SelectPopup>
                  {(['serial', 'parallel', 'canary'] as BatchStrategy[]).map((st) => (
                    <SelectItem key={st} value={st}>
                      {strategyLabels[st]}
                    </SelectItem>
                  ))}
                </SelectPopup>
              </Select>
            </label>
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.batchMaxConcurrency')}</span>
              <NumericDraftInput
                nodeId={selectedNode.id}
                value={maxConcurrency}
                fallback={3}
                min={1}
                max={32}
                ariaLabel={t('workflow.inspector.batchMaxConcurrency')}
                testId="inspector-batch-concurrency"
                onCommit={(next) => updateConfig({ maxConcurrency: next })}
              />
            </label>
            <div className="flex items-center justify-between gap-2 py-0.5">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.continueOnError')}
              </span>
              <Switch
                checked={nodeConfig.continueOnError !== false}
                aria-label={t('workflow.inspector.continueOnError')}
                onCheckedChange={(checked) => updateConfig({ continueOnError: checked })}
              />
            </div>
          </div>
        );
      }

      case 'hitl.approve': {
        const summary = String(nodeConfig.summary ?? '');
        const tweakFields = Array.isArray(nodeConfig.tweakFields)
          ? (nodeConfig.tweakFields as WorkflowInputField[])
          : [];
        return (
          <div className="flex flex-col gap-2.5">
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.approvalSummary')}
              value={isTemplateDerived ? localizeWorkflowText(summary, locale) : summary}
              multiline
              rows={3}
              placeholder={isZh ? '请确认变更内容与参数后再继续执行' : 'Confirm changes and parameters before resuming'}
              testId="inspector-hitl-summary"
              onChange={(next) => updateConfig({ summary: next })}
            />
            <InputFieldsEditor
              locale={locale}
              title={t('workflow.inspector.tweakFieldsTitle')}
              fields={tweakFields}
              isTemplateDerived={isTemplateDerived}
              testIdPrefix="inspector-hitl-tweaks"
              onChange={(next) => updateConfig({ tweakFields: next })}
            />
          </div>
        );
      }

      case 'ai.step': {
        const providerId = String(nodeConfig.providerId ?? selectedNode.policy?.providerId ?? '');
        const modelId = String(nodeConfig.modelId ?? selectedNode.policy?.modelId ?? '');
        const promptTemplate = String(nodeConfig.promptTemplate ?? '');
        const jsonSchemaHint = String(nodeConfig.jsonSchemaHint ?? '');
        const allowedTools = Array.isArray(nodeConfig.allowedTools)
          ? (nodeConfig.allowedTools as string[])
          : [];
        const maxToolSteps =
          typeof nodeConfig.maxToolSteps === 'number' ? nodeConfig.maxToolSteps : 3;
        const maxLoopIterations =
          typeof nodeConfig.maxLoopIterations === 'number' ? nodeConfig.maxLoopIterations : 2;
        const activeProvider = providers.find((p) => p.id === providerId);
        const providerModels = activeProvider?.models ?? [];

        const toggleTool = (tool: string) => {
          const next = allowedTools.includes(tool)
            ? allowedTools.filter((x) => x !== tool)
            : [...allowedTools, tool];
          updateConfig({ allowedTools: next });
        };

        return (
          <div className="flex flex-col gap-2.5">
            <div className="grid grid-cols-2 gap-2">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.aiProvider')}</span>
                <Select
                  value={providerId || NONE_SENTINEL}
                  onValueChange={(v) => {
                    if (v !== null) {
                      const nextProv = v === NONE_SENTINEL ? '' : v;
                      updateConfig({ providerId: nextProv, modelId: '' });
                    }
                  }}
                >
                  <SelectTrigger aria-label={t('workflow.inspector.aiProvider')}>
                    <SelectValue>{providerId || t('workflow.inspector.aiDefaultRoute')}</SelectValue>
                  </SelectTrigger>
                  <SelectPopup>
                    <SelectItem value={NONE_SENTINEL}>
                      {t('workflow.inspector.aiDefaultRoute')}
                    </SelectItem>
                    {providers.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.id}
                      </SelectItem>
                    ))}
                  </SelectPopup>
                </Select>
              </label>

              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.aiModel')}</span>
                {providerModels.length > 0 ? (
                  <Select
                    value={modelId || NONE_SENTINEL}
                    onValueChange={(v) => {
                      if (v !== null) updateConfig({ modelId: v === NONE_SENTINEL ? '' : v });
                    }}
                  >
                    <SelectTrigger aria-label={t('workflow.inspector.aiModel')}>
                      <SelectValue>{modelId || t('workflow.inspector.aiDefaultRoute')}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      <SelectItem value={NONE_SENTINEL}>
                        {t('workflow.inspector.aiDefaultRoute')}
                      </SelectItem>
                      {providerModels.map((m) => (
                        <SelectItem key={m} value={m}>
                          {m}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                ) : (
                  <Input
                    aria-label={t('workflow.inspector.aiModel')}
                    className="mono"
                    placeholder="auto"
                    value={modelId}
                    onChange={(e) => updateConfig({ modelId: e.target.value })}
                  />
                )}
              </label>
            </div>

            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.aiPrompt')}
              value={promptTemplate}
              multiline
              rows={4}
              placeholder={isZh ? '结合上游测速结果给出调优建议...' : 'Analyze upstream metrics and propose tuning patch...'}
              testId="inspector-ai-prompt"
              onChange={(next) => updateConfig({ promptTemplate: next })}
            />

            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.aiJsonHint')}</span>
              <Input
                aria-label={t('workflow.inspector.aiJsonHint')}
                className="mono"
                placeholder='{"action":"retry","mtu":1380}'
                value={jsonSchemaHint}
                onChange={(e) => updateConfig({ jsonSchemaHint: e.target.value })}
              />
            </label>

            <div className="flex flex-col gap-1">
              <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.inspector.aiAllowedTools')}
              </span>
              <div className="flex flex-wrap gap-1">
                {READONLY_AI_TOOLS.map((tool) => {
                  const active = allowedTools.includes(tool);
                  return (
                    <Button
                      key={tool}
                      type="button"
                      size="xs"
                      variant={active ? 'primary' : 'outline'}
                      onClick={() => toggleTool(tool)}
                      className="mono h-6 text-[10.5px]"
                    >
                      {tool}
                    </Button>
                  );
                })}
              </div>
            </div>

            <div className="grid grid-cols-2 gap-2">
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.aiMaxSteps')}</span>
                <NumericDraftInput
                  nodeId={selectedNode.id}
                  value={maxToolSteps}
                  fallback={3}
                  min={1}
                  max={10}
                  ariaLabel={t('workflow.inspector.aiMaxSteps')}
                  testId="inspector-ai-max-steps"
                  onCommit={(next) => updateConfig({ maxToolSteps: next })}
                />
              </label>
              <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                <span>{t('workflow.inspector.aiMaxLoops')}</span>
                <NumericDraftInput
                  nodeId={selectedNode.id}
                  value={maxLoopIterations}
                  fallback={2}
                  min={1}
                  max={5}
                  ariaLabel={t('workflow.inspector.aiMaxLoops')}
                  testId="inspector-ai-max-loops"
                  onCommit={(next) => updateConfig({ maxLoopIterations: next })}
                />
              </label>
            </div>
          </div>
        );
      }

      case 'output.artifact': {
        const specs: ArtifactSpec[] = Array.isArray(nodeConfig.artifacts)
          ? (nodeConfig.artifacts as ArtifactSpec[])
          : [];
        const kindLabel = (k: ArtifactKind): string => {
          const map: Record<ArtifactKind, string> = {
            url_copy: t('workflow.artifact.kindUrl'),
            qr: t('workflow.artifact.kindQr'),
            metrics_table: t('workflow.artifact.kindTable'),
            text_file: t('workflow.artifact.kindFile'),
          };
          return map[k] ?? k;
        };
        const updateSpec = (idx: number, patch: Partial<ArtifactSpec>) => {
          updateConfig({
            artifacts: specs.map((s, i) => (i === idx ? { ...s, ...patch } : s)),
          });
        };

        return (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                {t('workflow.inspector.artifactList')}
              </span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="inspector-artifact-add"
                onClick={() =>
                  updateConfig({
                    artifacts: [
                      ...specs,
                      {
                        kind: 'url_copy',
                        title: isZh ? `产物 ${specs.length + 1}` : `Artifact ${specs.length + 1}`,
                        subtitle: '',
                        valueTemplate: '',
                      },
                    ],
                  })
                }
              >
                <PlusIcon className="h-3 w-3" />
                {t('workflow.inspector.addArtifact')}
              </Button>
            </div>
            {specs.map((spec, idx) => (
              <div
                key={idx}
                data-testid={`inspector-artifact-row-${idx}`}
                className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-2"
              >
                <div className="flex items-center gap-1.5">
                  <Select
                    value={spec.kind}
                    onValueChange={(v) => v && updateSpec(idx, { kind: v as ArtifactKind })}
                  >
                    <SelectTrigger className="h-7 w-[112px] text-[11px]">
                      <SelectValue>{kindLabel(spec.kind)}</SelectValue>
                    </SelectTrigger>
                    <SelectPopup>
                      {ARTIFACT_KINDS.map((k) => (
                        <SelectItem key={k} value={k}>
                          {kindLabel(k)}
                        </SelectItem>
                      ))}
                    </SelectPopup>
                  </Select>
                  <Input
                    className="h-7 flex-1 text-[11px]"
                    placeholder={t('workflow.inspector.artifactTitle')}
                    value={isTemplateDerived ? localizeWorkflowText(spec.title, locale) : spec.title}
                    onChange={(e) => updateSpec(idx, { title: e.target.value })}
                  />
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    aria-label={t('workflow.inspector.removeField')}
                    onClick={() =>
                      updateConfig({ artifacts: specs.filter((_, i) => i !== idx) })
                    }
                  >
                    <Trash2Icon className="h-3 w-3" />
                  </Button>
                </div>

                {spec.kind === 'metrics_table' ? (
                  <>
                    <Input
                      className="h-7 text-[11px]"
                      placeholder={isZh ? '列名，逗号分隔，如 host,rttMs,downMbps,score' : 'Columns comma-separated, e.g. host,rttMs,downMbps'}
                      value={(spec.columns ?? []).join(', ')}
                      onChange={(e) =>
                        updateSpec(idx, {
                          columns: e.target.value
                            .split(',')
                            .map((s) => s.trim())
                            .filter(Boolean),
                        })
                      }
                    />
                    <VarField
                      locale={locale}
                      workflow={workflow}
                      nodeId={selectedNode.id}
                      customNodes={customNodes}
                      label={t('workflow.inspector.artifactRowsExpr')}
                      value={spec.rowsExpr ?? ''}
                      placeholder="{{steps.batch_audit.output.results}}"
                      onChange={(next) => updateSpec(idx, { rowsExpr: next })}
                    />
                  </>
                ) : (
                  <>
                    {spec.kind === 'text_file' && (
                      <Input
                        className="mono h-7 text-[11px]"
                        placeholder="sing-box-profile.json"
                        value={spec.filename ?? ''}
                        onChange={(e) => updateSpec(idx, { filename: e.target.value })}
                      />
                    )}
                    <VarField
                      locale={locale}
                      workflow={workflow}
                      nodeId={selectedNode.id}
                      customNodes={customNodes}
                      label={t('workflow.inspector.artifactValueTemplate')}
                      value={spec.valueTemplate ?? ''}
                      multiline={spec.kind === 'text_file'}
                      rows={3}
                      placeholder="{{steps.build_sub.output.text}}"
                      onChange={(next) => updateSpec(idx, { valueTemplate: next })}
                    />
                  </>
                )}
              </div>
            ))}
          </div>
        );
      }

      default: {
        // Graceful fallback for any legacy v1 or custom schema blocks
        if (blockMeta?.fields && blockMeta.fields.length > 0) {
          return blockMeta.fields.map((f) => {
            const val = nodeConfig[f.key];
            const label = sanitizeInternalIdentifiers(isZh ? f.labelZh : f.labelEn, locale);
            if (f.kind === 'boolean') {
              return (
                <div key={f.key} className="flex items-center justify-between gap-2 py-1">
                  <span className="text-[11.5px] text-[var(--rh-text-secondary)]">{label}</span>
                  <Switch
                    checked={Boolean(val)}
                    aria-label={label}
                    onCheckedChange={(checked) => updateConfig({ [f.key]: checked })}
                  />
                </div>
              );
            }
            if (f.kind === 'select' && f.options) {
              const rawStr = val === undefined || val === null ? '' : String(val);
              const effectiveOpt = f.options.includes(rawStr) ? rawStr : (f.options[0] ?? '');
              const selectVal = effectiveOpt === '' ? ANY_OPTION_SENTINEL : effectiveOpt;
              return (
                <label
                  key={f.key}
                  className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]"
                >
                  <span>{label}</span>
                  <Select
                    value={selectVal}
                    onValueChange={(v) => {
                      if (v !== null) {
                        updateConfig({ [f.key]: v === ANY_OPTION_SENTINEL ? '' : v });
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
            if (f.kind === 'number') {
              const numVal =
                typeof val === 'number'
                  ? val
                  : val !== undefined && val !== null && String(val).trim() !== '' && Number.isFinite(Number(val))
                    ? Number(val)
                    : undefined;
              return (
                <label
                  key={f.key}
                  className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]"
                >
                  <span>{label}</span>
                  <NumericDraftInput
                    nodeId={selectedNode.id}
                    value={numVal}
                    fallback={0}
                    ariaLabel={label}
                    placeholder={f.placeholder}
                    testId={`inspector-param-${f.key}`}
                    onCommit={(next) => updateConfig({ [f.key]: next })}
                  />
                </label>
              );
            }
            return (
              <VarField
                key={f.key}
                locale={locale}
                workflow={workflow}
                nodeId={selectedNode.id}
                customNodes={customNodes}
                label={label}
                value={val === undefined || val === null ? '' : String(val)}
                multiline={f.kind === 'textarea'}
                placeholder={f.placeholder}
                testId={`inspector-param-${f.key}`}
                onChange={(next) => updateConfig({ [f.key]: next })}
              />
            );
          });
        }

        return (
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
        );
      }
    }
  };

  const selectedCustomNodeId =
    selectedNode?.customNodeId ||
    (typeof nodeConfig.customNodeId === 'string' ? nodeConfig.customNodeId : '');
  const selectedCustomDef = selectedCustomNodeId
    ? (customById.get(selectedCustomNodeId) ?? null)
    : null;
  const isCustomSelected = Boolean(selectedNode && isCustomNode(selectedNode));

  const renderCustomNodePrimary = (): React.ReactNode => {
    if (!selectedNode) return null;
    const def = selectedCustomDef;
    const src = def?.runner.source;
    const isSubflow = def?.runner.kind === 'subflow';
    const isRemote =
      def?.runner.kind === 'script_remote' || (!def && selectedNode.target === 'host');
    const hostRef = String(nodeConfig.hostRef ?? '{{inputs.targetHostId}}');
    const inputValues =
      nodeConfig.inputValues &&
      typeof nodeConfig.inputValues === 'object' &&
      !Array.isArray(nodeConfig.inputValues)
        ? (nodeConfig.inputValues as Record<string, unknown>)
        : {};

    const setCustomInputValue = (key: string, val: unknown) => {
      updateConfig({
        inputValues: {
          ...inputValues,
          [key]: val,
        },
      });
    };

    const sourceBadgeLabel = (): string => {
      if (isSubflow) return tr('workflow.custom.source.subflow', '子流程', 'Subflow');
      switch (src?.kind) {
        case 'local_bundle':
          return tr('workflow.custom.source.localBundle', '目录包', 'Bundle');
        case 'local_file':
          return tr('workflow.custom.source.localFile', '本地脚本', 'Local File');
        case 'remote_url':
          return src.remoteKind === 'git_repo'
            ? tr('workflow.custom.source.gitRepo', 'Git 仓库', 'Git Repo')
            : tr('workflow.custom.source.remoteUrl', '远程脚本', 'Remote URL');
        case 'inline':
          return tr('workflow.custom.source.inline', '内联短脚本', 'Inline');
        default:
          return tr('workflow.custom.sourceUnknown', '自定义脚本', 'Custom Script');
      }
    };

    const sourceIcon = () => {
      if (isSubflow) return <WorkflowIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
      switch (src?.kind) {
        case 'local_bundle':
          return <FolderOpenIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
        case 'local_file':
          return <FileCode2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
        case 'remote_url':
          return <GlobeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
        default:
          return <Code2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
      }
    };

    const sourceTargetSummary = (): string => {
      if (isSubflow) {
        return def?.runner.subflowWorkflowId || '-';
      }
      if (src?.kind === 'local_bundle') {
        const dir = src.localDir || '-';
        return src.entryCommand ? `${dir} | ${src.entryCommand}` : dir;
      }
      if (src?.kind === 'local_file') return src.localPath || '-';
      if (src?.kind === 'remote_url') return src.url || '-';
      if (src?.kind === 'inline') {
        const firstLine = (src.inlineScript || '').trim().split(/\r?\n/)[0] || '';
        return firstLine || '-';
      }
      return selectedCustomNodeId || '-';
    };

    const targetText = sourceTargetSummary();
    const useMonoTarget = Array.from(targetText).every((ch) => ch.charCodeAt(0) <= 0x7f);
    const originLabel =
      def?.origin === 'official'
        ? tr('workflow.custom.origin.official', '官方预设', 'Official')
        : def?.origin === 'agent'
          ? tr('workflow.custom.origin.agent', 'AI 生成', 'AI')
          : tr('workflow.custom.origin.user', '自定义', 'Custom');

    const declaredInputs: CustomNodeInputField[] = def?.inputs ?? [];
    const declaredOutputs = def?.outputs ?? [];

    return (
      <div className="flex flex-col gap-3" data-testid="inspector-custom-primary">
        {/* Script Source Summary Card + 1-click Switch/View Source */}
        <div
          className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-2.5"
          data-testid="inspector-custom-source-card"
        >
          <div className="flex flex-wrap items-center justify-between gap-1.5">
            <div className="flex min-w-0 items-center gap-1.5">
              {sourceIcon()}
              <Badge variant="primary" className="px-1.5 py-0 text-[10px]">
                {sourceBadgeLabel()}
              </Badge>
              <Badge variant="neutral" className="px-1.5 py-0 text-[10px]">
                {originLabel}
              </Badge>
            </div>
            {def && onEditCustomNode && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="inspector-edit-custom-source-btn"
                onClick={() => onEditCustomNode(def)}
              >
                <PencilIcon className="h-3 w-3" />
                {tr('workflow.custom.viewOrSwitchSource', '查看 / 切换脚本来源', 'View / Switch Source')}
              </Button>
            )}
          </div>

          <div
            className={`${useMonoTarget ? 'mono ' : ''}truncate rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2 py-1 text-[11px] text-[var(--rh-text-secondary)]`}
            title={targetText}
          >
            {useMonoTarget ? stripCjkInMono(targetText) : targetText}
          </div>

          {src?.trustedSha256 && (
            <div className="flex items-center gap-1 text-[10.5px] text-[var(--rh-success)]">
              <ShieldCheckIcon className="h-3 w-3 shrink-0" />
              <span>{tr('workflow.custom.shaTrusted', '已固定信任', 'Trust Pinned')}:</span>
              <span className="mono truncate">{stripCjkInMono(src.trustedSha256.slice(0, 16))}...</span>
            </div>
          )}
        </div>

        {/* Target Host Selector for Remote Script Custom Nodes */}
        {isRemote && (
          <div className="flex flex-col gap-1.5">
            <VarField
              locale={locale}
              workflow={workflow}
              nodeId={selectedNode.id}
              customNodes={customNodes}
              label={t('workflow.inspector.hostRef')}
              value={hostRef}
              placeholder="{{inputs.targetHostId}}"
              testId="inspector-custom-hostref"
              onChange={(next) => updateConfig({ hostRef: next })}
            />
            {hosts.length > 0 && (
              <div className="flex flex-wrap gap-1">
                {hosts.slice(0, 6).map((h) => (
                  <Button
                    key={h.id}
                    type="button"
                    size="xs"
                    variant={hostRef === h.id ? 'primary' : 'outline'}
                    onClick={() => updateConfig({ hostRef: h.id })}
                    className="h-6 text-[10.5px]"
                  >
                    {h.name}
                  </Button>
                ))}
              </div>
            )}
          </div>
        )}

        {/* Declared Input Parameters */}
        <div className="flex flex-col gap-2" data-testid="inspector-custom-inputs">
          <div className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
            {tr('workflow.custom.declaredInputsTitle', '节点输入参数', 'Node Inputs')}
          </div>
          {declaredInputs.length === 0 ? (
            <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)]">
              {tr('workflow.custom.noDeclaredInputs', '此节点无需额外输入参数', 'No additional inputs required')}
            </div>
          ) : (
            declaredInputs.map((field) => {
              const rawVal =
                inputValues[field.key] !== undefined
                  ? inputValues[field.key]
                  : nodeConfig[field.key] !== undefined
                    ? nodeConfig[field.key]
                    : (field.defaultValue ?? '');
              const fieldLabel = isZh
                ? field.label || field.key
                : field.labelEn || localizeWorkflowText(field.label || field.key, locale);
              const tid = `inspector-custom-input-${field.key}`;

              if (field.type === 'boolean') {
                return (
                  <div
                    key={field.key}
                    className="flex items-center justify-between gap-2 py-0.5"
                  >
                    <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                      {fieldLabel}
                    </span>
                    <Switch
                      checked={Boolean(rawVal)}
                      aria-label={fieldLabel}
                      data-testid={tid}
                      onCheckedChange={(checked) => setCustomInputValue(field.key, checked)}
                    />
                  </div>
                );
              }

              if (field.type === 'select' && Array.isArray(field.options) && field.options.length > 0) {
                const strVal = rawVal === undefined || rawVal === null ? '' : String(rawVal);
                const selectedOpt = field.options.find((o) => o.value === strVal);
                return (
                  <label
                    key={field.key}
                    className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]"
                  >
                    <span>{fieldLabel}</span>
                    <Select
                      value={strVal || field.options[0].value}
                      onValueChange={(v) => v && setCustomInputValue(field.key, v)}
                    >
                      <SelectTrigger aria-label={fieldLabel} data-testid={tid}>
                        <SelectValue>
                          {selectedOpt
                            ? localizeWorkflowText(selectedOpt.label, locale)
                            : strVal || '-'}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {field.options.map((opt) => (
                          <SelectItem key={opt.value} value={opt.value}>
                            {localizeWorkflowText(opt.label, locale)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </label>
                );
              }

              return (
                <div key={field.key} className="flex flex-col gap-0.5">
                  <VarField
                    locale={locale}
                    workflow={workflow}
                    nodeId={selectedNode.id}
                    customNodes={customNodes}
                    label={fieldLabel}
                    value={rawVal === undefined || rawVal === null ? '' : String(rawVal)}
                    multiline={field.type === 'textarea'}
                    placeholder={
                      field.placeholder
                        ? localizeWorkflowText(field.placeholder, locale)
                        : undefined
                    }
                    testId={tid}
                    pickerTestId={`inspector-custom-var-btn-${field.key}`}
                    onChange={(next) => setCustomInputValue(field.key, next)}
                  />
                  {field.envName && (
                    <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                      ENV: {stripCjkInMono(field.envName)}
                      {field.cliFlag ? ` | ${stripCjkInMono(field.cliFlag)}` : ''}
                    </span>
                  )}
                </div>
              );
            })
          )}
        </div>

        {/* Declared Outputs Preview */}
        {declaredOutputs.length > 0 && (
          <div
            className="flex flex-col gap-1.5 border-t border-[var(--rh-border-subtle)] pt-2.5"
            data-testid="inspector-custom-outputs-preview"
          >
            <div className="text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
              {tr('workflow.custom.declaredOutputsTitle', '声明输出变量', 'Declared Outputs')}
            </div>
            <div className="flex flex-col gap-1">
              {declaredOutputs.map((outSpec) => {
                const outLabel = isZh
                  ? outSpec.label || outSpec.key
                  : outSpec.labelEn || localizeWorkflowText(outSpec.label || outSpec.key, locale);
                return (
                  <div
                    key={outSpec.key}
                    className="flex items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-subtle)]/70 px-2 py-1 text-[11px]"
                  >
                    <span className="min-w-0 truncate text-[var(--rh-text-primary)]">
                      {outLabel}
                    </span>
                    <span className="mono shrink-0 text-[10px] text-[var(--rh-primary)]">
                      {stripCjkInMono(`steps.${selectedNode.id}.output.${outSpec.key}`)}
                    </span>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>
    );
  };

  const onFailVal = selectedNode?.policy?.onFail || 'stop';
  const onFailLabels: Record<string, string> = {
    stop: tr('workflow.inspector.onFailStop', '遇错停止', 'Stop on Error'),
    continue: tr('workflow.inspector.onFailContinue', '降级继续', 'Continue on Error'),
    error_port: tr('workflow.inspector.onFailErrorPort', '走异常出口', 'Route to Error Port'),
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
              ? `${stripCjkInMono(selectedCustomNodeId || nodeType)} | ${stripCjkInMono(selectedNode.id)}`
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
        <ScrollArea className="flex-1 p-3">
          {nodeIssues.length > 0 && (
            <Alert
              variant="danger"
              className="mb-2.5 text-[11.5px]"
              data-testid="inspector-node-error"
            >
              {nodeIssues.map((iss, idx) => (
                <div key={idx}>{iss.message}</div>
              ))}
            </Alert>
          )}

          <div className="flex flex-col gap-3">
            {/* Primary Surface: Node Title */}
            <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
              <span>{t('workflow.inspector.nodeTitle')}</span>
              <Input
                aria-label={t('workflow.inspector.nodeTitle')}
                data-testid="inspector-node-title-input"
                value={displaySelectedTitle}
                onChange={(e) =>
                  onUpdateNode({ ...selectedNode, label: e.target.value, title: e.target.value })
                }
              />
            </label>

            {/* Primary Surface: Custom Node (decluttered) vs Core Atomic Node */}
            {isCustomSelected ? (
              renderCustomNodePrimary()
            ) : (
              <>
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

                {renderAtomicNodeConfig()}
              </>
            )}

            {/* Default-Collapsed Advanced Settings (Base UI Collapsible) across ALL nodes */}
            <Collapsible
              open={advancedOpen}
              onOpenChange={setAdvancedOpen}
              className="mt-1 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/35"
            >
              <CollapsibleTrigger
                data-testid="inspector-advanced-toggle"
                className="flex w-full items-center justify-between gap-2 rounded-[var(--rh-radius-md)] px-2.5 py-2 text-left text-[11.5px] font-semibold text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-subtle)] hover:text-[var(--rh-text-primary)]"
              >
                <span className="flex items-center gap-1.5">
                  <SlidersHorizontalIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                  <span>{tr('workflow.inspector.advancedSettings', '高级设置', 'Advanced Settings')}</span>
                </span>
                <span className="flex items-center gap-1.5">
                  {selectedNode.concurrencyKey && (
                    <Badge variant="warning" className="mono px-1.5 py-0 text-[9.5px]">
                      {stripCjkInMono(selectedNode.concurrencyKey)}
                    </Badge>
                  )}
                  {selectedNode.policy?.disabled && (
                    <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                      {tr('workflow.inspector.disabledShort', '已停用', 'Off')}
                    </Badge>
                  )}
                  {advancedOpen ? (
                    <ChevronDownIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                  ) : (
                    <ChevronRightIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
                  )}
                </span>
              </CollapsibleTrigger>

              <CollapsiblePanel
                data-testid="inspector-advanced-panel"
                className="border-t border-[var(--rh-border-subtle)] px-2.5 py-2.5"
              >
                <div className="flex flex-col gap-3">
                  {isCustomSelected && (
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
                  )}

                  {/* Execution Target */}
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{t('workflow.inspector.targetLabel')}</span>
                    <Select
                      value={selectedNode.target || 'memory'}
                      onValueChange={(v) => {
                        if (v) onUpdateNode({ ...selectedNode, target: v as WorkflowTarget });
                      }}
                    >
                      <SelectTrigger
                        aria-label={t('workflow.inspector.targetLabel')}
                        data-testid="inspector-target-select"
                      >
                        <SelectValue>
                          {localizeTargetLabel(locale, selectedNode.target || 'memory')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {TARGET_OPTIONS.map((tg) => (
                          <SelectItem key={tg} value={tg}>
                            {localizeTargetLabel(locale, tg)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </label>

                  {/* Concurrency Key Lock + Presets */}
                  <div className="flex flex-col gap-1.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2">
                    <VarField
                      locale={locale}
                      workflow={workflow}
                      nodeId={selectedNode.id}
                      customNodes={customNodes}
                      label={t('workflow.inspector.concurrencyKey')}
                      value={selectedNode.concurrencyKey ?? ''}
                      placeholder="local-nic"
                      testId="inspector-concurrency-key-input"
                      onChange={(next) =>
                        onUpdateNode({
                          ...selectedNode,
                          concurrencyKey: next.trim() || undefined,
                        })
                      }
                    />
                    <div className="flex flex-wrap gap-1">
                      {CONCURRENCY_KEY_PRESETS.map((preset) => (
                        <Button
                          key={preset.key}
                          type="button"
                          size="xs"
                          variant={selectedNode.concurrencyKey === preset.key ? 'primary' : 'outline'}
                          data-testid={`inspector-lock-preset-${preset.key}`}
                          onClick={() =>
                            onUpdateNode({
                              ...selectedNode,
                              concurrencyKey: preset.key,
                              concurrencyLimit: selectedNode.concurrencyLimit ?? 1,
                            })
                          }
                          className="h-6 text-[10.5px]"
                        >
                          <LockIcon className="h-2.5 w-2.5" />
                          {isZh ? preset.labelZh : preset.labelEn}
                        </Button>
                      ))}
                    </div>
                    <label className="mt-1 flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{t('workflow.inspector.concurrencyLimit')}</span>
                      <NumericDraftInput
                        nodeId={selectedNode.id}
                        value={selectedNode.concurrencyLimit ?? 1}
                        fallback={1}
                        min={1}
                        max={32}
                        ariaLabel={t('workflow.inspector.concurrencyLimit')}
                        testId="inspector-concurrency-limit"
                        onCommit={(next) =>
                          onUpdateNode({ ...selectedNode, concurrencyLimit: next })
                        }
                      />
                    </label>
                  </div>

                  {/* Failure Policy + Timeout + Retries */}
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{tr('workflow.inspector.onFailLabel', '失败处理策略', 'Failure Policy')}</span>
                    <Select
                      value={onFailVal in onFailLabels ? onFailVal : 'stop'}
                      onValueChange={(v) => {
                        if (!v) return;
                        const policy: ExecPolicy = { ...(selectedNode.policy ?? {}), onFail: v };
                        onUpdateNode({ ...selectedNode, policy });
                      }}
                    >
                      <SelectTrigger
                        aria-label={tr('workflow.inspector.onFailLabel', '失败处理策略', 'Failure Policy')}
                        data-testid="inspector-policy-onfail"
                      >
                        <SelectValue>{onFailLabels[onFailVal] ?? onFailVal}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {Object.entries(onFailLabels).map(([k, lbl]) => (
                          <SelectItem key={k} value={k}>
                            {lbl}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </label>

                  <div className="grid grid-cols-2 gap-2">
                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{t('workflow.inspector.timeout')}</span>
                      <NumericDraftInput
                        nodeId={selectedNode.id}
                        value={selectedNode.policy?.timeoutSec ?? 60}
                        fallback={60}
                        min={5}
                        ariaLabel={t('workflow.inspector.timeout')}
                        testId="inspector-policy-timeout"
                        onCommit={(next) => {
                          const policy: ExecPolicy = {
                            ...(selectedNode.policy ?? {}),
                            timeoutSec: next,
                          };
                          onUpdateNode({ ...selectedNode, policy });
                        }}
                      />
                    </label>

                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{t('workflow.inspector.retries')}</span>
                      <NumericDraftInput
                        nodeId={selectedNode.id}
                        value={selectedNode.policy?.retries ?? 0}
                        fallback={0}
                        min={0}
                        max={5}
                        ariaLabel={t('workflow.inspector.retries')}
                        testId="inspector-policy-retries"
                        onCommit={(next) => {
                          const policy: ExecPolicy = {
                            ...(selectedNode.policy ?? {}),
                            retries: next,
                          };
                          onUpdateNode({ ...selectedNode, policy });
                        }}
                      />
                    </label>
                  </div>

                  {/* Parent Batch Container Assignment */}
                  {nodeType !== 'logic.batch' && batchContainers.length > 0 && (
                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{t('workflow.inspector.parentBatch')}</span>
                      <Select
                        value={selectedNode.parentId || NONE_SENTINEL}
                        onValueChange={(v) => {
                          if (v !== null) {
                            onUpdateNode({
                              ...selectedNode,
                              parentId: v === NONE_SENTINEL ? undefined : v,
                            });
                          }
                        }}
                      >
                        <SelectTrigger aria-label={t('workflow.inspector.parentBatch')}>
                          <SelectValue>
                            {selectedNode.parentId
                              ? getNodeDisplayTitle(
                                  batchContainers.find((b) => b.id === selectedNode.parentId) ??
                                    batchContainers[0],
                                )
                              : t('workflow.inspector.parentBatchNone')}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectPopup>
                          <SelectItem value={NONE_SENTINEL}>
                            {t('workflow.inspector.parentBatchNone')}
                          </SelectItem>
                          {batchContainers.map((b) => (
                            <SelectItem key={b.id} value={b.id}>
                              {getNodeDisplayTitle(b)}
                            </SelectItem>
                          ))}
                        </SelectPopup>
                      </Select>
                    </label>
                  )}

                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                      {t('workflow.inspector.disabled')}
                    </span>
                    <Switch
                      checked={Boolean(selectedNode.policy?.disabled)}
                      aria-label={t('workflow.inspector.disabled')}
                      data-testid="inspector-policy-disabled"
                      onCheckedChange={(checked) => {
                        const policy: ExecPolicy = {
                          ...(selectedNode.policy ?? {}),
                          disabled: checked,
                        };
                        onUpdateNode({ ...selectedNode, policy });
                      }}
                    />
                  </div>

                  {/* Outgoing Edges Editor */}
                  {availablePorts.length > 0 && (
                    <div className="border-t border-[var(--rh-border-subtle)] pt-2.5">
                      <div className="mb-1.5 text-[11.5px] font-semibold text-[var(--rh-text-primary)]">
                        {t('workflow.inspector.edgesTitle')}
                      </div>
                      <div className="flex flex-col gap-1">
                        {workflow.edges
                          .filter((e) => (e.source || e.fromNodeId) === selectedNode.id)
                          .map((e) => {
                            const dstId = e.target || e.toNodeId || '';
                            const port = e.sourceHandle ?? e.fromPort ?? 'out';
                            const targetNode = workflow.nodes.find((n) => n.id === dstId);
                            const targetLabel = targetNode
                              ? getNodeDisplayTitle(targetNode)
                              : dstId;
                            return (
                              <div
                                key={e.id}
                                data-testid={`inspector-edge-row-${e.id}`}
                                className="flex items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] bg-[var(--rh-bg-surface)] px-2 py-1 text-[11px]"
                              >
                                <span className="min-w-0 truncate text-[var(--rh-text-primary)]">
                                  <span className="font-medium text-[var(--rh-text-secondary)]">
                                    {localizePortLabel(locale, port)}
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
                            className="h-7 w-[100px] text-[11px]"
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
                  )}

                  {/* Raw Node Config Snapshot Preview */}
                  <div className="flex flex-col gap-1.5 border-t border-[var(--rh-border-subtle)] pt-2.5">
                    <div className="text-[11px] font-medium text-[var(--rh-text-secondary)]">
                      {t('workflow.inspector.outputPreviewHint')}
                    </div>
                    <CodeBlock
                      code={stripCjkInMono(
                        JSON.stringify(
                          {
                            nodeId: selectedNode.id,
                            type: nodeType,
                            ...(selectedCustomNodeId ? { customNodeId: selectedCustomNodeId } : {}),
                            target: selectedNode.target,
                            concurrencyKey: selectedNode.concurrencyKey || null,
                            ports: availablePorts,
                            config: nodeConfig,
                          },
                          null,
                          2,
                        ),
                      )}
                      className="max-h-[160px]"
                      data-testid="inspector-output-preview"
                    />
                  </div>
                </div>
              </CollapsiblePanel>
            </Collapsible>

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
        </ScrollArea>
      )}
    </aside>
  );
}
