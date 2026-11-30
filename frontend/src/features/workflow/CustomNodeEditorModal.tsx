import {
  CheckCircle2Icon,
  Code2Icon,
  FileCode2Icon,
  FolderOpenIcon,
  GlobeIcon,
  Loader2,
  PlusIcon,
  RefreshCwIcon,
  ShieldCheckIcon,
  Trash2Icon,
  WorkflowIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  CodeBlock,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  ScrollArea,
  Select,
  SelectItem,
  SelectPopup,
  SelectTrigger,
  SelectValue,
  Switch,
  Textarea,
} from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  createDefaultCustomNodeDef,
  type CustomNodeCategory,
  type CustomNodeDef,
  type CustomNodeInputField,
  type CustomNodeOutputExtractor,
  type CustomNodeOutputSpec,
  type CustomNodeOutputType,
  type CustomNodeRiskLevel,
  type LocalScriptMeta,
  type RemoteScriptKind,
  type ScriptInterpreter,
  type ScriptSourceKind,
  type WorkflowDefinition,
  type WorkflowInputFieldType,
} from '@/lib/workflow-types';
import { isZhLocale, localizeWorkflowName } from './workflowLocalization';

export interface CustomNodeEditorModalProps {
  open: boolean;
  locale: string;
  initialNode: CustomNodeDef | null;
  workflows?: WorkflowDefinition[];
  saving?: boolean;
  onOpenChange: (open: boolean) => void;
  onSave: (def: CustomNodeDef) => Promise<void> | void;
  onInspectLocalPath?: (path: string, isDir: boolean) => Promise<LocalScriptMeta>;
  onPickLocalPath?: (mode: 'file' | 'dir') => Promise<string>;
}

type EditorSourceMode = ScriptSourceKind | 'subflow';

const CATEGORIES: readonly CustomNodeCategory[] = [
  'custom',
  'remote',
  'local',
  'logic',
  'ai',
  'output',
  'trigger',
];

const RISK_LEVELS: readonly CustomNodeRiskLevel[] = [
  'read_only',
  'write_confirm',
  'local_confirm',
];

const INTERPRETERS: readonly ScriptInterpreter[] = [
  'auto',
  'sh',
  'bash',
  'python3',
  'pwsh',
  'node',
];

const INPUT_TYPES: readonly WorkflowInputFieldType[] = [
  'text',
  'textarea',
  'secret',
  'host',
  'hosts',
  'select',
  'number',
  'boolean',
];

const OUTPUT_TYPES: readonly CustomNodeOutputType[] = [
  'string',
  'number',
  'boolean',
  'json',
  'metrics_table',
];

const EXTRACTORS: readonly CustomNodeOutputExtractor[] = [
  'stdout_json',
  'stdout_regex',
  'file_read',
  'stdout',
  'exit_code',
];

const DEFAULT_IGNORE_PATTERNS = ['.git', 'node_modules', 'generated', '.DS_Store', '*.tmp'];
const NONE_WORKFLOW = '__routehelm_no_subflow__';

function slugifyId(name: string): string {
  const ascii = name
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40);
  if (ascii && /^[a-z0-9]/.test(ascii)) {
    return `user.${ascii}`;
  }
  return `user.node-${Date.now().toString(36)}`;
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

function resolveEditorMode(def: CustomNodeDef): EditorSourceMode {
  if (def.runner.kind === 'subflow') return 'subflow';
  return def.runner.source?.kind ?? 'local_file';
}

export function CustomNodeEditorModal({
  open,
  locale,
  initialNode,
  workflows = [],
  saving = false,
  onOpenChange,
  onSave,
  onInspectLocalPath,
  onPickLocalPath,
}: CustomNodeEditorModalProps): React.ReactElement {
  const isZh = isZhLocale(locale);
  const tr = useCallback(
    (key: string, zh: string, en: string): string => {
      const val = translate(locale, key);
      if (val !== key) return val;
      return isZh ? zh : en;
    },
    [locale, isZh],
  );

  const isEditingExisting = Boolean(initialNode?.id);

  const [draft, setDraft] = useState<CustomNodeDef>(() =>
    initialNode ? structuredClone(initialNode) : createDefaultCustomNodeDef(),
  );
  const [sourceMode, setSourceMode] = useState<EditorSourceMode>(() =>
    resolveEditorMode(initialNode ?? createDefaultCustomNodeDef()),
  );
  const [argsDraft, setArgsDraft] = useState('');
  const [ignoreDraft, setIgnoreDraft] = useState(DEFAULT_IGNORE_PATTERNS.join(', '));
  const [localMeta, setLocalMeta] = useState<LocalScriptMeta | null>(null);
  const [inspecting, setInspecting] = useState(false);
  const [inspectError, setInspectError] = useState('');
  const [validationError, setValidationError] = useState('');
  const [interpreterManuallySet, setInterpreterManuallySet] = useState(false);

  useEffect(() => {
    if (!open) return;
    const base = initialNode ? structuredClone(initialNode) : createDefaultCustomNodeDef();
    if (!base.runner) {
      base.runner = createDefaultCustomNodeDef().runner;
    }
    if (!base.runner.source && base.runner.kind !== 'subflow') {
      base.runner.source = {
        kind: 'local_file',
        localPath: '',
        interpreter: 'auto',
        convertCrlfToLf: true,
      };
    }
    setDraft(base);
    setSourceMode(resolveEditorMode(base));
    setArgsDraft((base.runner.args ?? []).join('\n'));
    const ignores = base.runner.source?.ignorePatterns;
    setIgnoreDraft(
      Array.isArray(ignores) && ignores.length > 0
        ? ignores.join(', ')
        : DEFAULT_IGNORE_PATTERNS.join(', '),
    );
    setLocalMeta(null);
    setInspectError('');
    setValidationError('');
    setInterpreterManuallySet(false);
  }, [open, initialNode]);

  const updateSource = (patch: Partial<NonNullable<CustomNodeDef['runner']['source']>>) => {
    setDraft((prev) => ({
      ...prev,
      runner: {
        ...prev.runner,
        source: {
          kind: prev.runner.source?.kind ?? 'local_file',
          ...(prev.runner.source ?? {}),
          ...patch,
        },
      },
    }));
  };

  const handleSelectSourceMode = (mode: EditorSourceMode) => {
    const modeChanged = mode !== sourceMode;
    setSourceMode(mode);
    setLocalMeta(null);
    setInspectError('');
    setValidationError('');
    if (modeChanged) {
      setInterpreterManuallySet(false);
    }
    if (mode === 'subflow') {
      setDraft((prev) => ({
        ...prev,
        defaultTarget: 'memory',
        runner: {
          ...prev.runner,
          kind: 'subflow',
          subflowWorkflowId: prev.runner.subflowWorkflowId || workflows[0]?.id || '',
        },
      }));
      return;
    }
    setDraft((prev) => {
      const nextKind =
        prev.runner.kind === 'script_local' ? 'script_local' : 'script_remote';
      const nextInterpreter: ScriptInterpreter =
        modeChanged && mode !== 'inline'
          ? 'auto'
          : (prev.runner.source?.interpreter ?? 'auto');
      return {
        ...prev,
        defaultTarget: nextKind === 'script_local' ? 'local' : 'host',
        runner: {
          ...prev.runner,
          kind: nextKind,
          source: {
            ...(prev.runner.source ?? {}),
            kind: mode,
            interpreter: nextInterpreter,
            convertCrlfToLf: prev.runner.source?.convertCrlfToLf !== false,
            ...(mode === 'remote_url'
              ? { remoteKind: prev.runner.source?.remoteKind ?? 'script' }
              : {}),
          },
        },
      };
    });
  };

  const handleToggleExecEnv = (kind: 'script_remote' | 'script_local') => {
    setDraft((prev) => ({
      ...prev,
      defaultTarget: kind === 'script_local' ? 'local' : 'host',
      riskLevel:
        kind === 'script_local' && prev.riskLevel === 'write_confirm'
          ? 'local_confirm'
          : kind === 'script_remote' && prev.riskLevel === 'local_confirm'
            ? 'write_confirm'
            : prev.riskLevel,
      runner: {
        ...prev.runner,
        kind,
      },
    }));
  };

  const runInspect = async (targetPath: string, isDir: boolean) => {
    const trimmed = targetPath.trim();
    if (!trimmed || !onInspectLocalPath) return;
    setInspecting(true);
    setInspectError('');
    try {
      const meta = await onInspectLocalPath(trimmed, isDir);
      setLocalMeta(meta);
      if (meta.error) {
        setInspectError(meta.error);
      } else if (
        meta.detectedInterpreter &&
        (!interpreterManuallySet ||
          !draft.runner.source?.interpreter ||
          draft.runner.source.interpreter === 'auto')
      ) {
        const interp = meta.detectedInterpreter as ScriptInterpreter;
        if (INTERPRETERS.includes(interp)) {
          updateSource({ interpreter: interp });
        }
      }
    } catch (e) {
      setInspectError(e instanceof Error ? e.message : String(e));
    } finally {
      setInspecting(false);
    }
  };

  const handleBrowse = async (mode: 'file' | 'dir') => {
    if (!onPickLocalPath) return;
    try {
      const picked = (await onPickLocalPath(mode)).trim();
      if (!picked) return;
      if (mode === 'dir') {
        updateSource({ localDir: picked });
        void runInspect(picked, true);
      } else {
        updateSource({ localPath: picked });
        void runInspect(picked, false);
      }
    } catch (e) {
      setInspectError(e instanceof Error ? e.message : String(e));
    }
  };

  const categoryLabel = (c: CustomNodeCategory): string => {
    const map: Record<CustomNodeCategory, [string, string]> = {
      custom: ['自定义能力', 'Custom Capability'],
      remote: ['远端主机', 'Remote Host'],
      local: ['本机执行', 'Local Exec'],
      logic: ['逻辑处理', 'Logic'],
      ai: ['AI 辅助', 'AI Assisted'],
      output: ['交付输出', 'Output'],
      trigger: ['触发器', 'Trigger'],
    };
    return isZh ? map[c][0] : map[c][1];
  };

  const riskLabel = (r: CustomNodeRiskLevel): string => {
    const map: Record<CustomNodeRiskLevel, [string, string]> = {
      read_only: ['只读零写入', 'Read-Only'],
      write_confirm: ['远端写入 · 需确认', 'Remote Write · Confirm'],
      local_confirm: ['本机执行 · 强制确认', 'Local Exec · Confirm'],
    };
    return isZh ? map[r][0] : map[r][1];
  };

  const inputTypeLabel = (ft: WorkflowInputFieldType): string => {
    const map: Record<WorkflowInputFieldType, [string, string]> = {
      text: ['文本', 'Text'],
      textarea: ['多行文本', 'Textarea'],
      secret: ['凭据句柄', 'Secret Ref'],
      host: ['单台主机', 'Single Host'],
      hosts: ['多台主机', 'Multi Hosts'],
      select: ['下拉选项', 'Select'],
      number: ['数值', 'Number'],
      boolean: ['开关', 'Boolean'],
    };
    return isZh ? map[ft][0] : map[ft][1];
  };

  const outputTypeLabel = (ot: CustomNodeOutputType): string => {
    const map: Record<CustomNodeOutputType, [string, string]> = {
      string: ['文本', 'String'],
      number: ['数值', 'Number'],
      boolean: ['布尔', 'Boolean'],
      json: ['结构化对象', 'JSON'],
      metrics_table: ['多机指标表', 'Metrics Table'],
    };
    return isZh ? map[ot][0] : map[ot][1];
  };

  const extractorLabel = (ex: CustomNodeOutputExtractor): string => {
    const map: Record<CustomNodeOutputExtractor, [string, string]> = {
      stdout_json: ['输出 JSON 路径', 'Stdout JSONPath'],
      stdout_regex: ['输出正则提取', 'Stdout Regex'],
      file_read: ['读取产物文件', 'Read Output File'],
      stdout: ['完整标准输出', 'Raw Stdout'],
      exit_code: ['退出状态码', 'Exit Code'],
    };
    return isZh ? map[ex][0] : map[ex][1];
  };

  const handleAddInput = () => {
    const idx = draft.inputs.length + 1;
    setDraft((prev) => ({
      ...prev,
      inputs: [
        ...prev.inputs,
        {
          key: `param_${idx}`,
          label: isZh ? `参数 ${idx}` : `Param ${idx}`,
          type: 'text',
          required: false,
          defaultValue: '',
          envName: `PARAM_${idx}`,
          cliFlag: '',
        },
      ],
    }));
  };

  const updateInputAt = (idx: number, patch: Partial<CustomNodeInputField>) => {
    setDraft((prev) => ({
      ...prev,
      inputs: prev.inputs.map((item, i) => (i === idx ? { ...item, ...patch } : item)),
    }));
  };

  const removeInputAt = (idx: number) => {
    setDraft((prev) => ({
      ...prev,
      inputs: prev.inputs.filter((_, i) => i !== idx),
    }));
  };

  const handleAddOutput = () => {
    const idx = draft.outputs.length + 1;
    setDraft((prev) => ({
      ...prev,
      outputs: [
        ...prev.outputs,
        {
          key: `result_${idx}`,
          label: isZh ? `输出 ${idx}` : `Output ${idx}`,
          type: 'string',
          extractor: 'stdout_json',
          path: '',
        },
      ],
    }));
  };

  const updateOutputAt = (idx: number, patch: Partial<CustomNodeOutputSpec>) => {
    setDraft((prev) => ({
      ...prev,
      outputs: prev.outputs.map((item, i) => (i === idx ? { ...item, ...patch } : item)),
    }));
  };

  const removeOutputAt = (idx: number) => {
    setDraft((prev) => ({
      ...prev,
      outputs: prev.outputs.filter((_, i) => i !== idx),
    }));
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setValidationError('');

    const trimmedName = draft.name.trim();
    if (!trimmedName) {
      setValidationError(
        tr('workflow.custom.errNameRequired', '请填写节点名称', 'Node name is required'),
      );
      return;
    }

    const src = draft.runner.source;
    if (sourceMode === 'local_bundle') {
      if (!src?.localDir?.trim() || !src?.entryCommand?.trim()) {
        setValidationError(
          tr(
            'workflow.custom.errBundleRequired',
            '请填写本地目录路径和入口启动命令',
            'Local directory path and entry command are required',
          ),
        );
        return;
      }
    } else if (sourceMode === 'local_file') {
      if (!src?.localPath?.trim()) {
        setValidationError(
          tr('workflow.custom.errFileRequired', '请填写本地脚本文件路径', 'Local script file path is required'),
        );
        return;
      }
    } else if (sourceMode === 'remote_url') {
      if (!src?.url?.trim()) {
        setValidationError(
          tr('workflow.custom.errUrlRequired', '请填写远程脚本或 Git 仓库地址', 'Remote script or Git URL is required'),
        );
        return;
      }
    } else if (sourceMode === 'inline') {
      if (!src?.inlineScript?.trim()) {
        setValidationError(
          tr('workflow.custom.errInlineRequired', '请填写内联脚本内容', 'Inline script content is required'),
        );
        return;
      }
    } else if (sourceMode === 'subflow') {
      if (!draft.runner.subflowWorkflowId?.trim()) {
        setValidationError(
          tr('workflow.custom.errSubflowRequired', '请选择要引用的子工作流', 'Please select a target subflow'),
        );
        return;
      }
    }

    const parsedArgs = argsDraft
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);
    const parsedIgnores = ignoreDraft
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);

    const nextId = draft.id.trim() || slugifyId(trimmedName);
    const payload: CustomNodeDef = {
      ...draft,
      id: nextId,
      version: Math.max(1, draft.version || 1),
      name: trimmedName,
      description: draft.description.trim(),
      inputs: draft.inputs.filter((f) => f.key.trim()),
      outputs: draft.outputs.filter((o) => o.key.trim()),
      runner:
        sourceMode === 'subflow'
          ? {
              kind: 'subflow',
              subflowWorkflowId: draft.runner.subflowWorkflowId?.trim() || '',
              subflowInputMap: draft.runner.subflowInputMap ?? {},
              timeoutSec: draft.runner.timeoutSec ?? 120,
            }
          : {
              ...draft.runner,
              kind: draft.runner.kind === 'script_local' ? 'script_local' : 'script_remote',
              args: parsedArgs,
              source: {
                ...(draft.runner.source ?? { kind: sourceMode }),
                kind: sourceMode,
                ...(sourceMode === 'local_bundle' ? { ignorePatterns: parsedIgnores } : {}),
              },
            },
    };

    try {
      await onSave(payload);
      onOpenChange(false);
    } catch (err) {
      setValidationError(err instanceof Error ? err.message : String(err));
    }
  };

  const sourceCards: Array<{
    mode: EditorSourceMode;
    icon: React.ReactNode;
    title: string;
    subtitle: string;
  }> = [
    {
      mode: 'local_bundle',
      icon: <FolderOpenIcon className="h-4 w-4" />,
      title: tr('workflow.custom.source.localBundle', '本地目录包', 'Local Bundle'),
      subtitle: tr('workflow.custom.sourceBundleDesc', '多文件打包上传执行', 'Multi-file pack & run'),
    },
    {
      mode: 'local_file',
      icon: <FileCode2Icon className="h-4 w-4" />,
      title: tr('workflow.custom.source.localFile', '本地单文件', 'Local Script'),
      subtitle: tr('workflow.custom.sourceFileDesc', 'SHA-256 指纹校验', 'SHA-256 trust pin'),
    },
    {
      mode: 'remote_url',
      icon: <GlobeIcon className="h-4 w-4" />,
      title: tr('workflow.custom.source.remoteUrl', '远程脚本 / Git', 'Remote / Git'),
      subtitle: tr('workflow.custom.sourceRemoteDesc', '拉取脚本或仓库', 'Fetch URL or repo'),
    },
    {
      mode: 'inline',
      icon: <Code2Icon className="h-4 w-4" />,
      title: tr('workflow.custom.source.inline', '内联短脚本', 'Inline Snippet'),
      subtitle: tr('workflow.custom.sourceInlineDesc', '短小胶水命令', 'Short glue snippet'),
    },
    {
      mode: 'subflow',
      icon: <WorkflowIcon className="h-4 w-4" />,
      title: tr('workflow.custom.source.subflow', '子工作流', 'Subflow'),
      subtitle: tr('workflow.custom.sourceSubflowDesc', '复用已保存流程', 'Nest saved flow'),
    },
  ];

  const src = draft.runner.source;
  const liveSha = localMeta?.sha256 || '';
  const trustedSha = src?.trustedSha256 || '';
  const isShaPinnedAndMatched = Boolean(liveSha && trustedSha && liveSha === trustedSha);
  const isShaMismatch = Boolean(liveSha && trustedSha && liveSha !== trustedSha);
  const previewText = (localMeta?.previewLines ?? []).join('\n');

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogPopup
        className="max-w-[780px]"
        showCloseButton={!saving}
        closeLabel={translate(locale, 'core.agent.drawer.close')}
        data-testid="custom-node-editor-modal"
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 pr-7">
            <span>
              {isEditingExisting
                ? tr('workflow.custom.editorTitleEdit', '编辑自定义能力节点', 'Edit Custom Capability Node')
                : tr('workflow.custom.editorTitleNew', '新建自定义能力节点', 'New Custom Capability Node')}
            </span>
            {draft.origin === 'official' && (
              <Badge variant="primary">
                {tr('workflow.custom.origin.official', '官方预设', 'Official Preset')}
              </Badge>
            )}
          </DialogTitle>
          <DialogDescription>
            {tr(
              'workflow.custom.editorSubtitle',
              '直接加载现成本地目录包、单文件脚本、远程仓库或子流程，按环境变量与参数传入，不改写原始脚本正文。',
              'Load an existing local folder bundle, local script file, remote URL/Git repo, or subflow — passing inputs via env vars and CLI args without mutating external script files.',
            )}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex min-h-0 flex-1 flex-col">
          <ScrollArea className="min-h-0 flex-1 px-4 py-3">
            <div className="flex flex-col gap-4">
              {validationError && (
                <Alert variant="danger" data-testid="custom-node-validation-error">
                  {validationError}
                </Alert>
              )}

              {/* Section 1: Basic Info */}
              <section
                data-testid="custom-node-section-basic"
                className="flex flex-col gap-2.5 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/45 p-3"
              >
                <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                  {tr('workflow.custom.sectionBasic', '1. 基础信息与运行策略', '1. Basic Info & Safety Policy')}
                </div>

                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{tr('workflow.custom.fieldName', '节点名称', 'Node Name')}</span>
                    <Input
                      aria-label={tr('workflow.custom.fieldName', '节点名称', 'Node Name')}
                      data-testid="custom-node-name-input"
                      placeholder={isZh ? '如：部署自定义探针' : 'e.g. Deploy Custom Probe'}
                      value={draft.name}
                      onChange={(e) => setDraft((p) => ({ ...p, name: e.target.value }))}
                    />
                  </label>

                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{tr('workflow.custom.fieldId', '节点标识 (留空自动生成)', 'Node ID (auto if blank)')}</span>
                    <Input
                      aria-label={tr('workflow.custom.fieldId', '节点标识', 'Node ID')}
                      data-testid="custom-node-id-input"
                      className="mono"
                      disabled={isEditingExisting}
                      placeholder="user.my-script"
                      value={draft.id}
                      onChange={(e) =>
                        setDraft((p) => ({
                          ...p,
                          id: e.target.value.replace(/[^a-zA-Z0-9._-]/g, ''),
                        }))
                      }
                    />
                  </label>
                </div>

                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{tr('workflow.custom.fieldDesc', '功能简介', 'Description')}</span>
                  <Input
                    aria-label={tr('workflow.custom.fieldDesc', '功能简介', 'Description')}
                    data-testid="custom-node-desc-input"
                    placeholder={
                      isZh
                        ? '简述此节点完成的任务，便于编排与 AI 识别'
                        : 'Concise summary of what this capability node performs'
                    }
                    value={draft.description}
                    onChange={(e) => setDraft((p) => ({ ...p, description: e.target.value }))}
                  />
                </label>

                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{tr('workflow.custom.fieldCategory', '分类', 'Category')}</span>
                    <Select
                      value={draft.category}
                      onValueChange={(v) =>
                        v && setDraft((p) => ({ ...p, category: v as CustomNodeCategory }))
                      }
                    >
                      <SelectTrigger
                        aria-label={tr('workflow.custom.fieldCategory', '分类', 'Category')}
                        data-testid="custom-node-category-select"
                      >
                        <SelectValue>{categoryLabel(draft.category)}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {CATEGORIES.map((c) => (
                          <SelectItem key={c} value={c}>
                            {categoryLabel(c)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </label>

                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{tr('workflow.custom.fieldRisk', '安全级别', 'Risk Level')}</span>
                    <Select
                      value={draft.riskLevel}
                      onValueChange={(v) =>
                        v && setDraft((p) => ({ ...p, riskLevel: v as CustomNodeRiskLevel }))
                      }
                    >
                      <SelectTrigger
                        aria-label={tr('workflow.custom.fieldRisk', '安全级别', 'Risk Level')}
                        data-testid="custom-node-risk-select"
                      >
                        <SelectValue>{riskLabel(draft.riskLevel)}</SelectValue>
                      </SelectTrigger>
                      <SelectPopup>
                        {RISK_LEVELS.map((r) => (
                          <SelectItem key={r} value={r}>
                            {riskLabel(r)}
                          </SelectItem>
                        ))}
                      </SelectPopup>
                    </Select>
                  </label>

                  <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                    <span>{tr('workflow.custom.fieldConcurrency', '默认互斥锁 (可选)', 'Default Lock (optional)')}</span>
                    <Input
                      aria-label={tr('workflow.custom.fieldConcurrency', '默认互斥锁', 'Default Lock')}
                      data-testid="custom-node-concurrency-input"
                      className="mono"
                      placeholder="local-nic"
                      value={draft.defaultConcurrencyKey ?? ''}
                      onChange={(e) =>
                        setDraft((p) => ({
                          ...p,
                          defaultConcurrencyKey: e.target.value.trim() || undefined,
                          defaultConcurrencyLimit: e.target.value.trim()
                            ? (p.defaultConcurrencyLimit ?? 1)
                            : undefined,
                        }))
                      }
                    />
                  </label>
                </div>
              </section>

              {/* Section 2: Script Source / Runner */}
              <section
                data-testid="custom-node-section-runner"
                className="flex flex-col gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                    {tr('workflow.custom.sectionRunner', '2. 脚本来源与执行方式', '2. Script Source & Execution Runner')}
                  </div>

                  {sourceMode !== 'subflow' && (
                    <div
                      className="inline-flex items-center rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5"
                      role="group"
                      aria-label={tr('workflow.custom.execEnv', '执行环境', 'Execution Target')}
                    >
                      <button
                        type="button"
                        data-testid="custom-node-env-remote"
                        onClick={() => handleToggleExecEnv('script_remote')}
                        className={`cursor-pointer rounded-[4px] px-2 py-0.5 text-[11px] font-medium transition-colors ${
                          draft.runner.kind !== 'script_local'
                            ? 'bg-[var(--rh-primary)] text-[var(--rh-text-on-primary)]'
                            : 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        {tr('workflow.custom.envRemote', '远端主机 SSH', 'Remote Host SSH')}
                      </button>
                      <button
                        type="button"
                        data-testid="custom-node-env-local"
                        onClick={() => handleToggleExecEnv('script_local')}
                        className={`cursor-pointer rounded-[4px] px-2 py-0.5 text-[11px] font-medium transition-colors ${
                          draft.runner.kind === 'script_local'
                            ? 'bg-[var(--rh-primary)] text-[var(--rh-text-on-primary)]'
                            : 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        {tr('workflow.custom.envLocal', '本机受控执行', 'Local Machine')}
                      </button>
                    </div>
                  )}
                </div>

                {/* 5-card segmented selector */}
                <div className="grid grid-cols-2 gap-1.5 sm:grid-cols-5">
                  {sourceCards.map((card) => {
                    const active = sourceMode === card.mode;
                    return (
                      <button
                        key={card.mode}
                        type="button"
                        aria-pressed={active}
                        data-testid={`custom-node-source-${card.mode}`}
                        onClick={() => handleSelectSourceMode(card.mode)}
                        className={`flex cursor-pointer flex-col items-start gap-1 rounded-[var(--rh-radius-md)] border p-2 text-left transition-colors ${
                          active
                            ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-brand-text)]'
                            : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 text-[var(--rh-text-secondary)] hover:border-[var(--rh-border-default)] hover:text-[var(--rh-text-primary)]'
                        }`}
                      >
                        <span>{card.icon}</span>
                        <span className="text-[11.5px] font-semibold leading-tight">{card.title}</span>
                        <span className="text-[10px] leading-tight opacity-80">{card.subtitle}</span>
                      </button>
                    );
                  })}
                </div>

                {/* Source-specific panels */}
                {sourceMode === 'local_bundle' && (
                  <div className="flex flex-col gap-2.5" data-testid="custom-node-panel-local_bundle">
                    <div className="flex flex-col gap-1">
                      <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                        {tr('workflow.custom.bundleDirLabel', '本地脚本目录路径', 'Local Bundle Directory')}
                      </span>
                      <div className="flex items-center gap-1.5">
                        <Input
                          aria-label={tr('workflow.custom.bundleDirLabel', '本地脚本目录路径', 'Local Bundle Directory')}
                          data-testid="custom-node-bundle-dir"
                          placeholder={isZh ? '如 W:\\scripts\\singbox-manual' : 'e.g. W:\\scripts\\singbox-manual'}
                          value={src?.localDir ?? ''}
                          onChange={(e) => updateSource({ localDir: e.target.value })}
                        />
                        {onPickLocalPath && (
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            data-testid="custom-node-browse-dir-btn"
                            onClick={() => void handleBrowse('dir')}
                          >
                            <FolderOpenIcon className="h-3.5 w-3.5" />
                            {tr('workflow.custom.browseBtn', '选择', 'Browse')}
                          </Button>
                        )}
                        {onInspectLocalPath && (
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={inspecting || !src?.localDir?.trim()}
                            data-testid="custom-node-inspect-btn"
                            onClick={() => void runInspect(src?.localDir ?? '', true)}
                          >
                            {inspecting ? (
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                            ) : (
                              <RefreshCwIcon className="h-3.5 w-3.5" />
                            )}
                            {tr('workflow.custom.inspectBtn', '扫描检查', 'Inspect')}
                          </Button>
                        )}
                      </div>
                    </div>

                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <span>{tr('workflow.custom.entryCommand', '入口启动命令', 'Entry Command')}</span>
                        <Input
                          aria-label={tr('workflow.custom.entryCommand', '入口启动命令', 'Entry Command')}
                          data-testid="custom-node-bundle-entry"
                          className="mono"
                          placeholder="bash ./install.sh"
                          value={src?.entryCommand ?? ''}
                          onChange={(e) => updateSource({ entryCommand: e.target.value })}
                        />
                      </label>

                      <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <span>{tr('workflow.custom.ignorePatterns', '忽略目录/文件 (逗号分隔)', 'Ignore Patterns (comma-separated)')}</span>
                        <Input
                          aria-label={tr('workflow.custom.ignorePatterns', '忽略目录/文件', 'Ignore Patterns')}
                          className="mono"
                          value={ignoreDraft}
                          onChange={(e) => setIgnoreDraft(e.target.value)}
                        />
                      </label>
                    </div>

                    <div className="flex flex-wrap items-center gap-4 pt-0.5">
                      <label className="flex items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <Switch
                          checked={src?.convertCrlfToLf !== false}
                          aria-label={tr('workflow.custom.convertCrlf', '自动转换 Windows CRLF 为 LF', 'Convert CRLF to LF')}
                          onCheckedChange={(checked) => updateSource({ convertCrlfToLf: checked })}
                        />
                        <span>{tr('workflow.custom.convertCrlf', '自动转换 Windows 换行符 (CRLF → LF)', 'Auto-convert Windows CRLF to LF')}</span>
                      </label>

                      <label className="flex items-center gap-2 text-[11.5px] text-[var(--rh-text-secondary)]">
                        <Switch
                          checked={Boolean(src?.keepRemoteTempDir)}
                          aria-label={tr('workflow.custom.keepTempDir', '保留远端临时目录用于排障', 'Keep remote temp dir')}
                          onCheckedChange={(checked) => updateSource({ keepRemoteTempDir: checked })}
                        />
                        <span>{tr('workflow.custom.keepTempDir', '保留远端临时目录用于排障', 'Keep remote temp dir for debugging')}</span>
                      </label>
                    </div>
                  </div>
                )}

                {sourceMode === 'local_file' && (
                  <div className="flex flex-col gap-2.5" data-testid="custom-node-panel-local_file">
                    <div className="flex flex-col gap-1">
                      <span className="text-[11.5px] text-[var(--rh-text-secondary)]">
                        {tr('workflow.custom.filePathLabel', '本地脚本文件路径', 'Local Script File Path')}
                      </span>
                      <div className="flex items-center gap-1.5">
                        <Input
                          aria-label={tr('workflow.custom.filePathLabel', '本地脚本文件路径', 'Local Script File Path')}
                          data-testid="custom-node-file-path"
                          placeholder={isZh ? '如 W:\\scripts\\go-install.sh' : 'e.g. W:\\scripts\\go-install.sh'}
                          value={src?.localPath ?? ''}
                          onChange={(e) => updateSource({ localPath: e.target.value })}
                        />
                        {onPickLocalPath && (
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            data-testid="custom-node-browse-file-btn"
                            onClick={() => void handleBrowse('file')}
                          >
                            <FolderOpenIcon className="h-3.5 w-3.5" />
                            {tr('workflow.custom.browseBtn', '选择', 'Browse')}
                          </Button>
                        )}
                        {onInspectLocalPath && (
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={inspecting || !src?.localPath?.trim()}
                            data-testid="custom-node-inspect-btn"
                            onClick={() => void runInspect(src?.localPath ?? '', false)}
                          >
                            {inspecting ? (
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                            ) : (
                              <RefreshCwIcon className="h-3.5 w-3.5" />
                            )}
                            {tr('workflow.custom.inspectBtn', '读取校验', 'Inspect')}
                          </Button>
                        )}
                      </div>
                    </div>

                    {/* Live SHA-256 fingerprint & 1-click Trust Pin */}
                    {(liveSha || trustedSha) && (
                      <div
                        className="flex flex-wrap items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-2"
                        data-testid="custom-node-sha256-panel"
                      >
                        <div className="flex min-w-0 flex-col gap-0.5">
                          <div className="flex items-center gap-1.5">
                            <ShieldCheckIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                            <span className="text-[11px] font-medium text-[var(--rh-text-primary)]">
                              {tr('workflow.custom.sha256Label', 'SHA-256 指纹', 'SHA-256 Fingerprint')}
                            </span>
                            {isShaPinnedAndMatched && (
                              <Badge variant="success" data-testid="custom-node-sha-trusted">
                                <CheckCircle2Icon className="h-3 w-3" />
                                {tr('workflow.custom.shaTrusted', '已固定信任', 'Trust Pinned')}
                              </Badge>
                            )}
                            {isShaMismatch && (
                              <Badge variant="warning" data-testid="custom-node-sha-mismatch">
                                {tr('workflow.custom.shaMismatch', '文件已变更 · 将重新人工确认', 'File changed · Approval required')}
                              </Badge>
                            )}
                          </div>
                          <span
                            className="mono break-all text-[10.5px] text-[var(--rh-text-secondary)]"
                            data-testid="custom-node-sha256-badge"
                          >
                            {stripCjkInMono(liveSha || trustedSha)}
                          </span>
                        </div>

                        {liveSha && (
                          <Button
                            type="button"
                            size="xs"
                            variant={isShaPinnedAndMatched ? 'outline' : 'primary'}
                            data-testid="custom-node-pin-trust-btn"
                            onClick={() => updateSource({ trustedSha256: liveSha })}
                          >
                            <ShieldCheckIcon className="h-3 w-3" />
                            {isShaPinnedAndMatched
                              ? tr('workflow.custom.shaPinnedBtn', '已固定信任', 'Pinned')
                              : tr('workflow.custom.pinTrustBtn', '一键固定信任', 'Pin Trust')}
                          </Button>
                        )}
                      </div>
                    )}
                  </div>
                )}

                {sourceMode === 'remote_url' && (
                  <div className="flex flex-col gap-2.5" data-testid="custom-node-panel-remote_url">
                    <div className="flex items-center gap-1.5">
                      {(['script', 'git_repo'] as RemoteScriptKind[]).map((rk) => {
                        const active = (src?.remoteKind ?? 'script') === rk;
                        return (
                          <Button
                            key={rk}
                            type="button"
                            size="xs"
                            variant={active ? 'primary' : 'outline'}
                            data-testid={`custom-node-remote-kind-${rk}`}
                            onClick={() => updateSource({ remoteKind: rk })}
                          >
                            {rk === 'script'
                              ? tr('workflow.custom.remoteKindScript', '单脚本 URL', 'Script URL')
                              : tr('workflow.custom.source.gitRepo', 'Git 仓库', 'Git Repository')}
                          </Button>
                        );
                      })}
                    </div>

                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{tr('workflow.custom.remoteUrlLabel', '远程脚本或仓库地址', 'Remote Script / Git URL')}</span>
                      <Input
                        aria-label={tr('workflow.custom.remoteUrlLabel', '远程地址', 'Remote URL')}
                        data-testid="custom-node-remote-url"
                        className="mono"
                        placeholder="https://raw.githubusercontent.com/.../install.sh"
                        value={src?.url ?? ''}
                        onChange={(e) => updateSource({ url: e.target.value })}
                      />
                    </label>

                    {(src?.remoteKind ?? 'script') === 'git_repo' && (
                      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                        <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                          <span>{tr('workflow.custom.gitRefLabel', '分支 / 标签 / Commit', 'Git Ref (branch / tag / commit)')}</span>
                          <Input
                            aria-label={tr('workflow.custom.gitRefLabel', 'Git 引用', 'Git Ref')}
                            data-testid="custom-node-git-ref"
                            className="mono"
                            placeholder="main"
                            value={src?.gitRef ?? ''}
                            onChange={(e) => updateSource({ gitRef: e.target.value })}
                          />
                        </label>
                        <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                          <span>{tr('workflow.custom.entryCommand', '入口启动命令', 'Entry Command')}</span>
                          <Input
                            aria-label={tr('workflow.custom.entryCommand', '入口启动命令', 'Entry Command')}
                            data-testid="custom-node-remote-entry"
                            className="mono"
                            placeholder="bash ./deploy.sh"
                            value={src?.entryCommand ?? ''}
                            onChange={(e) => updateSource({ entryCommand: e.target.value })}
                          />
                        </label>
                      </div>
                    )}

                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{tr('workflow.custom.expectedShaLabel', '期望 SHA-256 校验值 (可选，留空执行前需人工确认)', 'Expected SHA-256 (optional; unpinned triggers approval)')}</span>
                      <Input
                        aria-label={tr('workflow.custom.expectedShaLabel', '期望 SHA-256', 'Expected SHA-256')}
                        data-testid="custom-node-expected-sha256"
                        className="mono"
                        placeholder="64-hex SHA-256"
                        value={src?.expectedSha256 ?? ''}
                        onChange={(e) => updateSource({ expectedSha256: e.target.value.trim() })}
                      />
                    </label>
                  </div>
                )}

                {sourceMode === 'inline' && (
                  <div className="flex flex-col gap-2" data-testid="custom-node-panel-inline">
                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{tr('workflow.custom.inlineScriptLabel', '内联短脚本 (适合 1–20 行轻量胶水逻辑)', 'Inline Snippet (best for 1-20 line glue commands)')}</span>
                      <Textarea
                        aria-label={tr('workflow.custom.inlineScriptLabel', '内联短脚本', 'Inline Snippet')}
                        data-testid="custom-node-inline-script"
                        rows={5}
                        placeholder="uname -a && uptime"
                        value={src?.inlineScript ?? ''}
                        onChange={(e) => updateSource({ inlineScript: e.target.value })}
                      />
                    </label>
                  </div>
                )}

                {sourceMode === 'subflow' && (
                  <div className="flex flex-col gap-2" data-testid="custom-node-panel-subflow">
                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{tr('workflow.custom.subflowTargetLabel', '引用已保存工作流', 'Target Saved Workflow')}</span>
                      <Select
                        value={draft.runner.subflowWorkflowId || NONE_WORKFLOW}
                        onValueChange={(v) => {
                          if (v !== null) {
                            setDraft((p) => ({
                              ...p,
                              runner: {
                                ...p.runner,
                                kind: 'subflow',
                                subflowWorkflowId: v === NONE_WORKFLOW ? '' : v,
                              },
                            }));
                          }
                        }}
                      >
                        <SelectTrigger
                          aria-label={tr('workflow.custom.subflowTargetLabel', '引用已保存工作流', 'Target Saved Workflow')}
                          data-testid="custom-node-subflow-select"
                        >
                          <SelectValue>
                            {(() => {
                              const found = workflows.find(
                                (w) => w.id === draft.runner.subflowWorkflowId,
                              );
                              if (found) return localizeWorkflowName(found, locale);
                              return draft.runner.subflowWorkflowId || tr('workflow.custom.subflowNone', '请选择工作流', 'Select a workflow');
                            })()}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectPopup>
                          <SelectItem value={NONE_WORKFLOW}>
                            {tr('workflow.custom.subflowNone', '请选择工作流', 'Select a workflow')}
                          </SelectItem>
                          {workflows.map((w) => (
                            <SelectItem key={w.id} value={w.id}>
                              {localizeWorkflowName(w, locale)} ({w.id})
                            </SelectItem>
                          ))}
                        </SelectPopup>
                      </Select>
                    </label>
                  </div>
                )}

                {/* LocalScriptMeta preview card (shared for local_bundle & local_file) */}
                {inspectError && (
                  <Alert variant="warning" className="text-[11px]">
                    {inspectError}
                  </Alert>
                )}
                {localMeta && (sourceMode === 'local_bundle' || sourceMode === 'local_file') && (
                  <div
                    className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65 p-2.5"
                    data-testid="custom-node-local-meta"
                  >
                    <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                      <Badge variant={localMeta.exists ? 'success' : 'danger'}>
                        {localMeta.exists
                          ? tr('workflow.custom.metaExists', '路径有效', 'Found')
                          : tr('workflow.custom.metaMissing', '路径不存在', 'Not Found')}
                      </Badge>
                      {localMeta.isDir && (
                        <Badge variant="neutral" className="mono">
                          {localMeta.fileCount} files
                        </Badge>
                      )}
                      <Badge variant="neutral" className="mono">
                        {formatBytes(localMeta.sizeBytes)}
                      </Badge>
                      {localMeta.detectedInterpreter && (
                        <Badge variant="primary" className="mono">
                          {stripCjkInMono(localMeta.detectedInterpreter)}
                        </Badge>
                      )}
                    </div>
                    {previewText && (
                      <div data-testid="custom-node-script-preview">
                        {hasCjk(previewText) ? (
                          <div
                            className="max-h-[120px] overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-2 text-[11px] whitespace-pre-wrap text-[var(--rh-text-secondary)]"
                            style={{ fontFamily: 'var(--rh-font-sans)' }}
                          >
                            {previewText}
                          </div>
                        ) : (
                          <CodeBlock code={stripCjkInMono(previewText)} className="max-h-[120px]" />
                        )}
                      </div>
                    )}
                  </div>
                )}

                {/* Shared interpreter + CLI args + timeout for script sources */}
                {sourceMode !== 'subflow' && (
                  <div className="grid grid-cols-1 gap-2.5 border-t border-[var(--rh-border-subtle)] pt-2.5 sm:grid-cols-3">
                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{tr('workflow.custom.interpreterLabel', '解释器', 'Interpreter')}</span>
                      <Select
                        value={src?.interpreter ?? 'auto'}
                        onValueChange={(v) => {
                          if (v) {
                            setInterpreterManuallySet(true);
                            updateSource({ interpreter: v as ScriptInterpreter });
                          }
                        }}
                      >
                        <SelectTrigger
                          aria-label={tr('workflow.custom.interpreterLabel', '解释器', 'Interpreter')}
                          data-testid="custom-node-interpreter-select"
                        >
                          <SelectValue>{src?.interpreter ?? 'auto'}</SelectValue>
                        </SelectTrigger>
                        <SelectPopup>
                          {INTERPRETERS.map((interp) => (
                            <SelectItem key={interp} value={interp}>
                              {interp}
                            </SelectItem>
                          ))}
                        </SelectPopup>
                      </Select>
                    </label>

                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{tr('workflow.custom.timeoutLabel', '超时时间 (秒)', 'Timeout (sec)')}</span>
                      <Input
                        type="number"
                        min={5}
                        max={3600}
                        aria-label={tr('workflow.custom.timeoutLabel', '超时时间 (秒)', 'Timeout (sec)')}
                        data-testid="custom-node-timeout-input"
                        className="mono"
                        value={String(draft.runner.timeoutSec ?? 90)}
                        onChange={(e) => {
                          const parsed = Number(e.target.value);
                          setDraft((p) => ({
                            ...p,
                            runner: {
                              ...p.runner,
                              timeoutSec: Number.isFinite(parsed) && parsed > 0 ? parsed : 90,
                            },
                          }));
                        }}
                      />
                    </label>

                    <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                      <span>{tr('workflow.custom.cliArgsLabel', '附加命令行参数 (每行一项)', 'CLI Args (1 per line)')}</span>
                      <Textarea
                        aria-label={tr('workflow.custom.cliArgsLabel', '附加命令行参数', 'CLI Args')}
                        data-testid="custom-node-args-input"
                        rows={2}
                        className="min-h-[38px] text-[11px]"
                        placeholder="--port={{inputs.vlessPort}}"
                        value={argsDraft}
                        onChange={(e) => setArgsDraft(e.target.value)}
                      />
                    </label>
                  </div>
                )}
              </section>

              {/* Section 3: Inputs Builder */}
              <section
                data-testid="custom-node-section-inputs"
                className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3"
              >
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                      {tr('workflow.custom.sectionInputs', '3. 声明输入参数与环境变量映射', '3. Declared Inputs & Env Mapping')}
                    </div>
                    <div className="text-[11px] text-[var(--rh-text-muted)]">
                      {tr(
                        'workflow.custom.inputsHint',
                        '凭据类参数仅在执行瞬间注入环境变量并在日志中自动脱敏。',
                        'Secret inputs resolve strictly at execution time and are automatically scrubbed from logs.',
                      )}
                    </div>
                  </div>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="custom-node-add-input-btn"
                    onClick={handleAddInput}
                  >
                    <PlusIcon className="h-3 w-3" />
                    {tr('workflow.custom.addInputBtn', '添加输入', 'Add Input')}
                  </Button>
                </div>

                {draft.inputs.length === 0 ? (
                  <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-3 py-2 text-[11px] text-[var(--rh-text-muted)]">
                    {tr('workflow.custom.emptyInputs', '尚未声明输入参数（可留空直接运行）', 'No inputs declared yet (optional)')}
                  </div>
                ) : (
                  <div className="flex flex-col gap-2">
                    {draft.inputs.map((inp, idx) => (
                      <div
                        key={idx}
                        data-testid={`custom-node-input-row-${idx}`}
                        className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2"
                      >
                        <div className="grid grid-cols-12 items-center gap-1.5">
                          <Input
                            aria-label="key"
                            data-testid={`custom-node-input-key-${idx}`}
                            className="mono col-span-3 h-7 text-[11px]"
                            placeholder="anytlsPort"
                            value={inp.key}
                            onChange={(e) =>
                              updateInputAt(idx, { key: e.target.value.replace(/\s+/g, '') })
                            }
                          />
                          <Input
                            aria-label="label"
                            data-testid={`custom-node-input-label-${idx}`}
                            className="col-span-4 h-7 text-[11px]"
                            placeholder={isZh ? '展示名称' : 'Display label'}
                            value={inp.label}
                            onChange={(e) => updateInputAt(idx, { label: e.target.value })}
                          />
                          <div className="col-span-3">
                            <Select
                              value={inp.type}
                              onValueChange={(v) =>
                                v && updateInputAt(idx, { type: v as WorkflowInputFieldType })
                              }
                            >
                              <SelectTrigger className="h-7 text-[11px]">
                                <SelectValue>{inputTypeLabel(inp.type)}</SelectValue>
                              </SelectTrigger>
                              <SelectPopup>
                                {INPUT_TYPES.map((ft) => (
                                  <SelectItem key={ft} value={ft}>
                                    {inputTypeLabel(ft)}
                                  </SelectItem>
                                ))}
                              </SelectPopup>
                            </Select>
                          </div>
                          <div className="col-span-2 flex items-center justify-end gap-1">
                            <Switch
                              checked={Boolean(inp.required)}
                              aria-label={tr('workflow.inspector.fieldRequired', '必填', 'Required')}
                              onCheckedChange={(checked) => updateInputAt(idx, { required: checked })}
                            />
                            <Button
                              type="button"
                              size="xs"
                              variant="ghost"
                              aria-label="remove-input"
                              onClick={() => removeInputAt(idx)}
                            >
                              <Trash2Icon className="h-3 w-3" />
                            </Button>
                          </div>
                        </div>

                        <div className="grid grid-cols-3 gap-1.5">
                          <Input
                            aria-label="envName"
                            data-testid={`custom-node-input-env-${idx}`}
                            className="mono h-7 text-[11px]"
                            placeholder="ENV: ANYTLS_PORT"
                            value={inp.envName ?? ''}
                            onChange={(e) =>
                              updateInputAt(idx, {
                                envName: e.target.value.replace(/[^a-zA-Z0-9_]/g, ''),
                              })
                            }
                          />
                          <Input
                            aria-label="cliFlag"
                            data-testid={`custom-node-input-flag-${idx}`}
                            className="mono h-7 text-[11px]"
                            placeholder="CLI: --port"
                            value={inp.cliFlag ?? ''}
                            onChange={(e) => updateInputAt(idx, { cliFlag: e.target.value.trim() })}
                          />
                          <Input
                            aria-label="defaultValue"
                            className="h-7 text-[11px]"
                            placeholder={isZh ? '默认值' : 'Default value'}
                            value={
                              inp.defaultValue === undefined || inp.defaultValue === null
                                ? ''
                                : String(inp.defaultValue)
                            }
                            onChange={(e) => updateInputAt(idx, { defaultValue: e.target.value })}
                          />
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </section>

              {/* Section 4: Outputs Builder */}
              <section
                data-testid="custom-node-section-outputs"
                className="flex flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] p-3"
              >
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <div className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                      {tr('workflow.custom.sectionOutputs', '4. 声明输出变量提取规则', '4. Declared Outputs & Extractors')}
                    </div>
                    <div className="text-[11px] text-[var(--rh-text-muted)]">
                      {tr(
                        'workflow.custom.outputsHint',
                        '声明后，下游节点的变量选择器将自动列出 steps.<节点>.output.<键名>。',
                        'Declared outputs automatically appear in downstream Variable Pickers as steps.<node>.output.<key>.',
                      )}
                    </div>
                  </div>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="custom-node-add-output-btn"
                    onClick={handleAddOutput}
                  >
                    <PlusIcon className="h-3 w-3" />
                    {tr('workflow.custom.addOutputBtn', '添加输出', 'Add Output')}
                  </Button>
                </div>

                {draft.outputs.length === 0 ? (
                  <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-3 py-2 text-[11px] text-[var(--rh-text-muted)]">
                    {tr('workflow.custom.emptyOutputs', '未声明自定义输出（默认导出 stdout 与 exitCode）', 'No outputs declared (defaults to stdout & exitCode)')}
                  </div>
                ) : (
                  <div className="flex flex-col gap-2">
                    {draft.outputs.map((outSpec, idx) => (
                      <div
                        key={idx}
                        data-testid={`custom-node-output-row-${idx}`}
                        className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 p-2"
                      >
                        <div className="grid grid-cols-12 items-center gap-1.5">
                          <Input
                            aria-label="outputKey"
                            data-testid={`custom-node-output-key-${idx}`}
                            className="mono col-span-3 h-7 text-[11px]"
                            placeholder="publicIPv4"
                            value={outSpec.key}
                            onChange={(e) =>
                              updateOutputAt(idx, { key: e.target.value.replace(/\s+/g, '') })
                            }
                          />
                          <Input
                            aria-label="outputLabel"
                            data-testid={`custom-node-output-label-${idx}`}
                            className="col-span-3 h-7 text-[11px]"
                            placeholder={isZh ? '输出名称' : 'Output label'}
                            value={outSpec.label}
                            onChange={(e) => updateOutputAt(idx, { label: e.target.value })}
                          />
                          <div className="col-span-2">
                            <Select
                              value={outSpec.type}
                              onValueChange={(v) =>
                                v && updateOutputAt(idx, { type: v as CustomNodeOutputType })
                              }
                            >
                              <SelectTrigger className="h-7 text-[11px]">
                                <SelectValue>{outputTypeLabel(outSpec.type)}</SelectValue>
                              </SelectTrigger>
                              <SelectPopup>
                                {OUTPUT_TYPES.map((ot) => (
                                  <SelectItem key={ot} value={ot}>
                                    {outputTypeLabel(ot)}
                                  </SelectItem>
                                ))}
                              </SelectPopup>
                            </Select>
                          </div>
                          <div className="col-span-3">
                            <Select
                              value={outSpec.extractor}
                              onValueChange={(v) =>
                                v &&
                                updateOutputAt(idx, {
                                  extractor: v as CustomNodeOutputExtractor,
                                })
                              }
                            >
                              <SelectTrigger
                                data-testid={`custom-node-output-extractor-${idx}`}
                                className="h-7 text-[11px]"
                              >
                                <SelectValue>{extractorLabel(outSpec.extractor)}</SelectValue>
                              </SelectTrigger>
                              <SelectPopup>
                                {EXTRACTORS.map((ex) => (
                                  <SelectItem key={ex} value={ex}>
                                    {extractorLabel(ex)}
                                  </SelectItem>
                                ))}
                              </SelectPopup>
                            </Select>
                          </div>
                          <div className="col-span-1 flex justify-end">
                            <Button
                              type="button"
                              size="xs"
                              variant="ghost"
                              aria-label="remove-output"
                              onClick={() => removeOutputAt(idx)}
                            >
                              <Trash2Icon className="h-3 w-3" />
                            </Button>
                          </div>
                        </div>

                        {outSpec.extractor === 'stdout_json' && (
                          <Input
                            aria-label="jsonPath"
                            data-testid={`custom-node-output-path-${idx}`}
                            className="mono h-7 text-[11px]"
                            placeholder="JSONPath: data.ipv4"
                            value={outSpec.path ?? ''}
                            onChange={(e) => updateOutputAt(idx, { path: e.target.value })}
                          />
                        )}
                        {outSpec.extractor === 'stdout_regex' && (
                          <Input
                            aria-label="regexPattern"
                            data-testid={`custom-node-output-pattern-${idx}`}
                            className="mono h-7 text-[11px]"
                            placeholder="Regex: IP=([0-9.]+)"
                            value={outSpec.pattern ?? ''}
                            onChange={(e) => updateOutputAt(idx, { pattern: e.target.value })}
                          />
                        )}
                        {outSpec.extractor === 'file_read' && (
                          <div className="grid grid-cols-2 gap-1.5">
                            <Input
                              aria-label="filePath"
                              data-testid={`custom-node-output-filepath-${idx}`}
                              className="mono h-7 text-[11px]"
                              placeholder="/tmp/ipq.json"
                              value={outSpec.filePath ?? ''}
                              onChange={(e) => updateOutputAt(idx, { filePath: e.target.value })}
                            />
                            <Input
                              aria-label="sensitiveKeys"
                              className="mono h-7 text-[11px]"
                              placeholder="sensitive keys: private_key,password"
                              value={(outSpec.sensitiveKeys ?? []).join(', ')}
                              onChange={(e) =>
                                updateOutputAt(idx, {
                                  sensitiveKeys: e.target.value
                                    .split(',')
                                    .map((s) => s.trim())
                                    .filter(Boolean),
                                })
                              }
                            />
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </section>
            </div>
          </ScrollArea>

          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={saving}
              data-testid="custom-node-cancel-btn"
              onClick={() => onOpenChange(false)}
            >
              {tr('host.add.cancel', '取消', 'Cancel')}
            </Button>
            <Button
              type="submit"
              size="sm"
              variant="primary"
              disabled={saving}
              data-testid="custom-node-save-btn"
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {tr('workflow.custom.saveBtn', '保存到节点库', 'Save to Node Library')}
            </Button>
          </DialogFooter>
        </form>
      </DialogPopup>
    </Dialog>
  );
}
