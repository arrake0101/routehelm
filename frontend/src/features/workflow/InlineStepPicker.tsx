import {
  BotIcon,
  Code2Icon,
  CopyIcon,
  FileCode2Icon,
  FolderOpenIcon,
  GitBranchIcon,
  GlobeIcon,
  Loader2Icon,
  PackageCheckIcon,
  PlusIcon,
  SearchIcon,
  ServerIcon,
  ShieldCheckIcon,
  SparklesIcon,
  StarIcon,
  TerminalIcon,
  Trash2Icon,
  UploadIcon,
  WorkflowIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Dialog,
  DialogDescription,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  ScrollArea,
  cn,
} from '@/components/ui';
import { WorkflowApi } from '@/lib/bridge';
import { resolveEffectiveLocale, stripCjkInMono, translate } from '@/lib/i18n';
import {
  ATOMIC_BLOCKS,
  type BlockMeta,
  type CustomNodeDef,
  type GenerateStepDraft,
  type GenerateStepRequest,
  type WorkflowDefinition,
  type WorkflowNode,
} from '@/lib/workflow-types';
import {
  createStepCopiedFromNode,
  createStepFromAtomicBlock,
  createStepFromLocalPath,
  createStepFromOfficialOrCustom,
  createSubflowCallStep,
} from './runbookAdapter';
import { isZhLocale, localizeNodeTitle, localizeWorkflowName } from './workflowLocalization';

export interface InlineStepPickerProps {
  locale: string;
  blocks?: BlockMeta[];
  customNodes?: CustomNodeDef[];
  allWorkflows?: WorkflowDefinition[];
  currentWorkflowId?: string;
  existingNodeIds?: Iterable<string>;
  section?: string;
  parentId?: string;
  /** Target host hints passed to WorkflowApi.generateStepFromPrompt */
  targetHostId?: string;
  hostIds?: string[];
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** When true (or when `open` is controlled and `showTrigger` is false), suppresses inline trigger button */
  hideTrigger?: boolean;
  showTrigger?: boolean;
  triggerLabel?: string;
  triggerTestId?: string;
  compact?: boolean;
  disabled?: boolean;
  onInsertNode: (node: WorkflowNode) => void;
  onDeleteFavorite?: (customNodeId: string) => Promise<void> | void;
  onDropLocalPath?: (localPath: string) => Promise<void> | void;
  onPickLocalPath?: (mode: 'file' | 'dir') => Promise<string>;
  /** Optional custom AI step generator (defaults to WorkflowApi.generateStepFromPrompt) */
  onGenerateStepFromPrompt?: (req: GenerateStepRequest) => Promise<GenerateStepDraft>;
  /** Optional fallback callback if caller wants to forward prompt to Agent Drawer */
  onAskAgentGenerate?: (prompt: string) => void;
  /** @deprecated Legacy transition props kept optional until RunbookFlowView Wave 25 lands */
  variant?: 'button' | 'line';
  /** @deprecated */
  insertContext?: 'root' | 'branch' | 'batch' | 'loop';
  /** @deprecated */
  nestingDepth?: number;
  /** @deprecated */
  onInsertRetryLoop?: () => void;
  /** @deprecated */
  onAskAiGenerate?: (prompt: string) => void;
}

type ReuseDrawerMode = null | 'favorites' | 'copy' | 'subflow';

type WorkflowApiWave25 = typeof WorkflowApi & {
  generateStepFromPrompt?: (req: GenerateStepRequest) => Promise<GenerateStepDraft>;
};

const MODAL_E_AI_PRESETS = [
  {
    id: 'clean-logs',
    labelZh: '清理日志看磁盘',
    labelEn: 'Clean logs & disk',
    promptZh: '清理 7 天前系统日志并查看磁盘剩余',
    promptEn: 'Clean systemd journal logs older than 7 days and check root disk space',
  },
  {
    id: 'check-ports',
    labelZh: '检查端口与服务',
    labelEn: 'Check ports & service',
    promptZh: '检查 443 和 11443 端口监听与 sing-box 状态',
    promptEn: 'Check ports 443 and 11443 listeners and sing-box service status',
  },
  {
    id: 'enable-bbr',
    labelZh: '开启 BBR 调优',
    labelEn: 'Enable BBR tuning',
    promptZh: '开启 BBR 拥塞控制调优并重载网络参数',
    promptEn: 'Enable fq + bbr TCP congestion control and reload sysctl',
  },
] as const;

const OFFICIAL_SORT_ORDER: Record<string, number> = {
  'official.host.facts': 1,
  'official.ip.quality': 2,
  'official.probe.cfsm': 3,
  'official.protocol.singbox': 4,
  'official.speedtest.nic': 5,
  'official.sub.sync_and_publish': 6,
};

function tFallback(locale: string, key: string, zhFallback: string, enFallback: string): string {
  const resolved = translate(locale, key);
  if (resolved !== key) return resolved;
  return resolveEffectiveLocale(locale).toLowerCase().startsWith('zh') ? zhFallback : enFallback;
}

function extractDroppedLocalPath(dt: DataTransfer | null): string {
  if (!dt) return '';
  if (dt.files && dt.files.length > 0) {
    const file = dt.files[0] as File & { path?: string };
    const candidate = (file.path || file.name || '').trim();
    if (candidate) return candidate;
  }
  const uriList = dt.getData('text/uri-list')?.trim();
  if (uriList) {
    const first = uriList.split(/\r?\n/).find((l) => l.trim() && !l.startsWith('#'));
    if (first) {
      const cleaned = decodeURIComponent(first.replace(/^file:\/\/\/?/i, ''));
      if (cleaned) return cleaned;
    }
  }
  const plain = dt.getData('text/plain')?.trim();
  if (plain && !plain.includes('\n')) {
    return plain;
  }
  return '';
}

function makeUniqueNodeId(prefix: string, existingIds: Set<string>): string {
  const clean = prefix.replace(/[^a-zA-Z0-9_]+/g, '_').replace(/^_+|_+$/g, '') || 'step';
  let seq = 1;
  while (existingIds.has(`${clean}_${seq}`)) seq += 1;
  return `${clean}_${seq}`;
}

function synthesizeFallbackStep(
  promptText: string,
  locale: string,
  existingIds: Set<string>,
): WorkflowNode {
  const isZh = isZhLocale(locale);
  const p = promptText.trim();
  if (/日志|disk|磁盘|清理|journal/i.test(p)) {
    return {
      id: makeUniqueNodeId('ssh_clean_logs', existingIds),
      type: 'ssh.exec',
      label: isZh ? '清理 7 天前日志并检查磁盘' : 'Clean 7-day logs & check disk',
      target: 'host',
      position: { x: 0, y: 0 },
      ruleSummary: isZh
        ? '回收 7 天前的 systemd 日志并输出根目录磁盘余量'
        : 'Vacuum 7-day systemd logs and report root disk usage',
      config: {
        script: 'journalctl --vacuum-time=7d && df -h / | tail -n 1',
        requiresApproval: true,
        aiPrompt: p,
        sourceMode: 'ai',
      },
    };
  }
  if (/bbr|拥塞|调优|sysctl/i.test(p)) {
    return {
      id: makeUniqueNodeId('ssh_bbr', existingIds),
      type: 'ssh.exec',
      label: isZh ? '开启 BBR 拥塞控制调优' : 'Enable BBR congestion control',
      target: 'host',
      position: { x: 0, y: 0 },
      ruleSummary: isZh
        ? '写入 /etc/sysctl.d/99-bbr.conf 开启 fq + bbr 并重载内核参数'
        : 'Enable fq + bbr in /etc/sysctl.d/99-bbr.conf and reload sysctl',
      config: {
        script:
          'printf "net.core.default_qdisc=fq\\nnet.ipv4.tcp_congestion_control=bbr\\n" > /etc/sysctl.d/99-bbr.conf\nsysctl --system >/dev/null && sysctl net.ipv4.tcp_congestion_control',
        requiresApproval: true,
        aiPrompt: p,
        sourceMode: 'ai',
      },
    };
  }
  if (/端口|443|11443|sing-box|监听|状态|port/i.test(p)) {
    return {
      id: makeUniqueNodeId('ssh_ports', existingIds),
      type: 'ssh.exec',
      label: isZh ? '检查端口监听与 sing-box 状态' : 'Check ports & sing-box status',
      target: 'host',
      position: { x: 0, y: 0 },
      ruleSummary: isZh
        ? '只读核查 443 / 11443 / 10443 端口监听进程与 sing-box 服务状态'
        : 'Read-only check of 443/11443/10443 port listeners and sing-box status',
      config: {
        script:
          'ss -tulnp | grep -E "443|11443|10443" || true\nsystemctl is-active sing-box || echo "sing-box inactive"',
        requiresApproval: false,
        aiPrompt: p,
        sourceMode: 'ai',
      },
    };
  }
  return {
    id: makeUniqueNodeId('ssh_ai_step', existingIds),
    type: 'ssh.exec',
    label: p ? p.slice(0, 22) : isZh ? '主机健康检查' : 'Host Health Check',
    target: 'host',
    position: { x: 0, y: 0 },
    ruleSummary: isZh
      ? `根据描述生成的只读主机检查命令（${p || '系统状态'}）`
      : `Read-only host check generated for "${p || 'system status'}"`,
    config: {
      script: 'uptime && free -m && df -h / | tail -n 1',
      requiresApproval: false,
      aiPrompt: p,
      sourceMode: 'ai',
    },
  };
}

export function InlineStepPicker({
  locale,
  blocks = ATOMIC_BLOCKS,
  customNodes = [],
  allWorkflows = [],
  currentWorkflowId,
  existingNodeIds,
  section,
  parentId,
  targetHostId,
  hostIds,
  open: controlledOpen,
  onOpenChange,
  hideTrigger,
  showTrigger,
  triggerLabel,
  triggerTestId,
  compact = false,
  disabled = false,
  onInsertNode,
  onDeleteFavorite,
  onDropLocalPath,
  onPickLocalPath,
  onGenerateStepFromPrompt,
  onAskAgentGenerate,
}: InlineStepPickerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const [internalOpen, setInternalOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [aiDraft, setAiDraft] = useState('');
  const [aiGenerating, setAiGenerating] = useState(false);
  const [aiError, setAiError] = useState('');
  const [reuseMode, setReuseMode] = useState<ReuseDrawerMode>(null);
  const [dragActive, setDragActive] = useState(false);
  const [deletingFavId, setDeletingFavId] = useState<string | null>(null);
  const aiInputRef = useRef<HTMLInputElement | null>(null);

  const isControlled = controlledOpen !== undefined;
  const isOpen = isControlled ? controlledOpen : internalOpen;
  const shouldRenderTrigger =
    showTrigger === true ? true : hideTrigger === true ? false : !isControlled;

  const setOpen = (next: boolean) => {
    if (!isControlled) {
      setInternalOpen(next);
    }
    onOpenChange?.(next);
    if (!next) {
      setQuery('');
      setAiError('');
      setReuseMode(null);
    }
  };

  useEffect(() => {
    if (!isOpen) return;
    const timer = window.setTimeout(() => {
      aiInputRef.current?.focus();
    }, 15);
    return () => window.clearTimeout(timer);
  }, [isOpen]);

  const makeExistingSet = () =>
    new Set<string>(existingNodeIds ? Array.from(existingNodeIds) : []);
  const blockByType = useMemo(() => new Map(blocks.map((b) => [b.type, b])), [blocks]);

  const officialDefs = useMemo(
    () =>
      customNodes
        .filter((c) => c.origin === 'official')
        .sort(
          (a, b) =>
            (OFFICIAL_SORT_ORDER[a.id] ?? 99) - (OFFICIAL_SORT_ORDER[b.id] ?? 99) ||
            a.id.localeCompare(b.id),
        ),
    [customNodes],
  );

  const favoriteDefs = useMemo(
    () =>
      customNodes
        .filter((c) => c.origin !== 'official')
        .sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || '')),
    [customNodes],
  );

  const otherWorkflows = useMemo(
    () => allWorkflows.filter((w) => w.id !== currentWorkflowId),
    [allWorkflows, currentWorkflowId],
  );

  const copyableSteps = useMemo(() => {
    const items: Array<{
      workflow: WorkflowDefinition;
      workflowTitle: string;
      node: WorkflowNode;
      nodeTitle: string;
    }> = [];
    for (const wf of otherWorkflows) {
      const wfTitle = localizeWorkflowName(wf, locale);
      for (const n of wf.nodes ?? []) {
        if (n.type === 'trigger.form' || n.type === 'trigger.cron') continue;
        const meta = blockByType.get(n.type) ?? null;
        const nodeTitle = localizeNodeTitle(n, locale, meta, Boolean(wf.templateId || wf.isOfficial));
        items.push({ workflow: wf, workflowTitle: wfTitle, node: n, nodeTitle });
      }
    }
    return items;
  }, [otherWorkflows, blockByType, locale]);

  const q = query.trim().toLowerCase();
  const matches = (...parts: Array<string | undefined>): boolean => {
    if (!q) return true;
    return parts.filter(Boolean).join(' ').toLowerCase().includes(q);
  };

  // Group 1: Built-in Ops Capabilities (Plain Forms · 0 AI Cost)
  const filteredOfficials = useMemo(
    () =>
      officialDefs.filter((def) =>
        matches(def.id, def.name, def.nameEn, def.description, def.descriptionEn),
      ),
    [officialDefs, q],
  );

  const builtinAtomics = useMemo(() => {
    const order = ['sftp.render', 'connector.http', 'local.exec', 'output.artifact', 'hitl.approve'];
    return order
      .map((type) => blockByType.get(type))
      .filter(
        (b): b is BlockMeta =>
          Boolean(b) && matches(b!.type, b!.titleZh, b!.titleEn, b!.summaryZh, b!.summaryEn),
      );
  }, [blockByType, q]);

  // Group 2: On-Demand AI & Custom Actions
  const aiBlock = blockByType.get('ai.step');
  const sshBlock = blockByType.get('ssh.exec');
  const branchBlock = blockByType.get('logic.branch');
  const transformBlock = blockByType.get('data.transform');

  const showAiJudge =
    Boolean(aiBlock) &&
    matches(
      'ai.step ai judge summary',
      aiBlock?.titleZh,
      aiBlock?.titleEn,
      tFallback(locale, 'workflow.pickerV6.aiJudgeTitle', 'AI 判断 / 汇总', 'AI Evaluate / Summarize'),
    );
  const showCustomHost =
    Boolean(sshBlock) &&
    matches(
      'ssh.exec custom script command snippet',
      sshBlock?.titleZh,
      sshBlock?.titleEn,
      tFallback(locale, 'workflow.pickerV6.customHostTitle', '自定义主机动作', 'Custom Host Action'),
    );
  const showLocalScript = matches(
    'local_file local_bundle script folder',
    t('workflow.picker5.localScriptTitle'),
    t('workflow.picker5.localScriptDesc'),
  );
  const showBranch =
    Boolean(branchBlock) &&
    Boolean(q) &&
    matches(branchBlock?.type, branchBlock?.titleZh, branchBlock?.titleEn);
  const showTransform =
    Boolean(transformBlock) &&
    Boolean(q) &&
    matches(transformBlock?.type, transformBlock?.titleZh, transformBlock?.titleEn);

  const filteredFavorites = useMemo(
    () =>
      favoriteDefs.filter((def) =>
        matches(def.id, def.name, def.nameEn, def.description, def.descriptionEn),
      ),
    [favoriteDefs, q],
  );
  const filteredCopySteps = useMemo(
    () =>
      copyableSteps.filter((item) =>
        matches(item.workflowTitle, item.nodeTitle, item.node.type, item.node.id),
      ),
    [copyableSteps, q],
  );
  const filteredSubflows = useMemo(
    () =>
      otherWorkflows.filter((wf) =>
        matches(wf.id, wf.name, localizeWorkflowName(wf, locale), wf.description),
      ),
    [otherWorkflows, locale, q],
  );

  const hasGroup1 = filteredOfficials.length > 0 || builtinAtomics.length > 0;
  const hasGroup2 =
    showAiJudge || showCustomHost || showLocalScript || showBranch || showTransform;
  const hasAnyReuseMatch =
    filteredFavorites.length > 0 || filteredCopySteps.length > 0 || filteredSubflows.length > 0;

  const insertOfficialOrFav = (def: CustomNodeDef) => {
    const node = createStepFromOfficialOrCustom(def, {
      section,
      parentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const insertAtomic = (block: BlockMeta, overrides?: Partial<WorkflowNode>) => {
    const base = createStepFromAtomicBlock(block, {
      section,
      parentId,
      locale,
      existingIds: makeExistingSet(),
    });
    const node: WorkflowNode = overrides
      ? {
          ...base,
          ...overrides,
          config: { ...base.config, ...(overrides.config ?? {}) },
        }
      : base;
    onInsertNode(node);
    setOpen(false);
  };

  const insertLocalPath = async (localPath: string, isDir = false) => {
    const trimmed = localPath.trim();
    if (!trimmed) return;
    if (onDropLocalPath) {
      await onDropLocalPath(trimmed);
      setOpen(false);
      return;
    }
    const node = createStepFromLocalPath(trimmed, {
      isDir,
      section,
      parentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const handleInsertLocalScriptClick = async () => {
    if (onPickLocalPath) {
      const picked = (await onPickLocalPath('file')).trim();
      if (picked) {
        await insertLocalPath(picked, false);
      }
      return;
    }
    const node = createStepFromLocalPath('deploy.sh', {
      isDir: false,
      section,
      parentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const handleAiGenerateAndInsert = async (promptOverride?: string) => {
    const trimmed = (promptOverride ?? aiDraft).trim();
    if (!trimmed || aiGenerating) return;
    setAiError('');
    setAiGenerating(true);
    try {
      const req: GenerateStepRequest = {
        prompt: trimmed,
        targetHostId,
        hostIds,
        locale,
      };
      const api = WorkflowApi as WorkflowApiWave25;
      let generatedNode: WorkflowNode | null = null;
      if (onGenerateStepFromPrompt) {
        const draft = await onGenerateStepFromPrompt(req);
        generatedNode = draft.node;
      } else if (typeof api.generateStepFromPrompt === 'function') {
        const draft = await api.generateStepFromPrompt(req);
        generatedNode = draft.node;
      } else if (onAskAgentGenerate) {
        onAskAgentGenerate(trimmed);
        setAiDraft('');
        setOpen(false);
        return;
      } else {
        generatedNode = synthesizeFallbackStep(trimmed, locale, makeExistingSet());
      }

      if (generatedNode) {
        const existing = makeExistingSet();
        const uniqueId =
          generatedNode.id && !existing.has(generatedNode.id)
            ? generatedNode.id
            : makeUniqueNodeId(generatedNode.id || 'ai_step', existing);
        onInsertNode({
          ...generatedNode,
          id: uniqueId,
          ...(section ? { section } : {}),
          ...(parentId ? { parentId } : {}),
        });
      }
      setAiDraft('');
      setOpen(false);
    } catch (e) {
      setAiError(e instanceof Error ? e.message : String(e));
    } finally {
      setAiGenerating(false);
    }
  };

  const handleDragOver = (e: React.DragEvent) => {
    if (disabled) return;
    e.preventDefault();
    e.stopPropagation();
    if (!dragActive) setDragActive(true);
  };

  const handleDragLeave = (e: React.DragEvent) => {
    e.stopPropagation();
    setDragActive(false);
  };

  const handleDrop = (e: React.DragEvent) => {
    if (disabled) return;
    e.preventDefault();
    e.stopPropagation();
    setDragActive(false);
    const localPath = extractDroppedLocalPath(e.dataTransfer);
    if (localPath) {
      const looksLikeDir = /[\\/]$/.test(localPath) || !/\.[a-z0-9]{1,8}$/i.test(localPath);
      void insertLocalPath(localPath, looksLikeDir);
    }
  };

  const handleDeleteFavClick = async (e: React.MouseEvent, defId: string) => {
    e.stopPropagation();
    if (!onDeleteFavorite) return;
    setDeletingFavId(defId);
    try {
      await onDeleteFavorite(defId);
    } finally {
      setDeletingFavId(null);
    }
  };

  const renderBuiltinIcon = (type: string): React.ReactNode => {
    switch (type) {
      case 'sftp.render':
        return <FileCode2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
      case 'connector.http':
        return <GlobeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
      case 'local.exec':
        return <Code2Icon className="h-3.5 w-3.5 text-[var(--rh-warning)]" />;
      case 'output.artifact':
        return <PackageCheckIcon className="h-3.5 w-3.5 text-[var(--rh-success)]" />;
      case 'hitl.approve':
        return <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-warning)]" />;
      case 'logic.branch':
        return <GitBranchIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
      default:
        return <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
    }
  };

  return (
    <>
      {shouldRenderTrigger && (
        <button
          type="button"
          disabled={disabled}
          data-testid={triggerTestId || 'inline-step-picker-trigger'}
          onClick={() => setOpen(true)}
          onDragOver={handleDragOver}
          onDragLeave={handleDragLeave}
          onDrop={handleDrop}
          onKeyDown={(e) => {
            if (!disabled && e.key === '/') {
              e.preventDefault();
              setOpen(true);
            }
          }}
          aria-label={triggerLabel || t('workflow.picker.addStepBtn')}
          className={cn(
            'inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-[var(--rh-radius-md)] border border-dashed transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] disabled:pointer-events-none disabled:opacity-50',
            dragActive
              ? 'border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
              : compact
                ? 'h-7 border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[11.5px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:text-[var(--rh-primary)]'
                : 'h-9 w-full border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3.5 text-[12.5px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/35 hover:text-[var(--rh-primary)]',
          )}
        >
          {dragActive ? (
            <>
              <UploadIcon className="h-3.5 w-3.5 shrink-0" />
              <span>{t('workflow.runbook.dropLocalHint')}</span>
            </>
          ) : (
            <>
              <PlusIcon className={compact ? 'h-3 w-3 shrink-0' : 'h-3.5 w-3.5 shrink-0'} />
              <span>{triggerLabel || t('workflow.picker.addStepBtn')}</span>
            </>
          )}
        </button>
      )}

      <Dialog open={isOpen} onOpenChange={setOpen}>
        <DialogPopup
          className="max-w-[540px]"
          data-testid="add-step-modal"
          closeLabel={t('core.agent.drawer.close')}
        >
          <DialogHeader>
            <DialogTitle>
              {tFallback(locale, 'workflow.pickerV6.title', '添加步骤', 'Add Step')}
            </DialogTitle>
            <DialogDescription>
              {tFallback(
                locale,
                'workflow.pickerV6.subtitle',
                '一句话让 AI 生成命令，或从内置零费用能力与按需智能步骤中选择',
                'Generate a step in plain language, or pick a built-in zero-AI-cost capability',
              )}
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-col" data-testid="inline-step-picker-popup">
            {/* 1. Prominent Top Box: One-Sentence AI Step Generator + 3 Presets */}
            <div
              className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-primary-soft)]/35 px-4 py-3"
              data-testid="add-step-ai-box"
            >
              <div className="flex items-center gap-1.5 text-[11.5px] font-semibold text-[var(--rh-brand-text)]">
                <SparklesIcon className="h-3.5 w-3.5 shrink-0" />
                <span>
                  {tFallback(
                    locale,
                    'workflow.pickerV6.aiBoxTitle',
                    '一句话描述 → AI 生成步骤',
                    'Describe in one sentence -> Generate step with AI',
                  )}
                </span>
              </div>
              <div className="flex items-center gap-2">
                <Input
                  ref={aiInputRef}
                  value={aiDraft}
                  disabled={aiGenerating}
                  onChange={(e) => setAiDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                      e.preventDefault();
                      void handleAiGenerateAndInsert();
                    }
                  }}
                  placeholder={tFallback(
                    locale,
                    'workflow.pickerV6.aiPlaceholder',
                    '例如：清理 7 天前系统日志并查看磁盘剩余...',
                    'e.g. Clean 7-day journal logs and check free disk space...',
                  )}
                  aria-label={tFallback(
                    locale,
                    'workflow.pickerV6.aiPlaceholder',
                    '用一句话描述要添加的步骤',
                    'Describe the step to generate',
                  )}
                  data-testid="inline-picker-ai-input"
                  className="h-8 flex-1 text-[12px]"
                />
                <Button
                  type="button"
                  size="sm"
                  variant="primary"
                  disabled={aiGenerating || !aiDraft.trim()}
                  data-testid="inline-picker-ai-btn"
                  onClick={() => void handleAiGenerateAndInsert()}
                  className="shrink-0"
                >
                  {aiGenerating ? (
                    <Loader2Icon className="h-3.5 w-3.5 animate-spin motion-reduce:animate-none" />
                  ) : (
                    <SparklesIcon className="h-3.5 w-3.5" />
                  )}
                  <span>
                    {tFallback(locale, 'workflow.pickerV6.aiBtn', '生成并添加', 'Generate')}
                  </span>
                </Button>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {MODAL_E_AI_PRESETS.map((preset, idx) => (
                  <button
                    key={preset.id}
                    type="button"
                    disabled={aiGenerating}
                    data-testid={`inline-picker-ai-preset-${idx}`}
                    onClick={() =>
                      void handleAiGenerateAndInsert(isZh ? preset.promptZh : preset.promptEn)
                    }
                    className="cursor-pointer rounded-full border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-0.5 text-[11px] text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-primary)] hover:text-[var(--rh-text-primary)] disabled:opacity-50"
                  >
                    {isZh ? preset.labelZh : preset.labelEn}
                  </button>
                ))}
              </div>
              {aiError && (
                <Alert variant="danger" className="py-1.5 text-[11px]">
                  {aiError}
                </Alert>
              )}
            </div>

            {/* 2. Search Bar */}
            <div className="flex items-center gap-2 border-b border-[var(--rh-border-subtle)] px-4 py-2">
              <SearchIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
              <Input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t('workflow.picker.searchPlaceholder')}
                aria-label={t('workflow.picker.searchPlaceholder')}
                data-testid="inline-step-picker-search"
                className="h-7 border-0 bg-transparent px-0 text-[12px] shadow-none focus-visible:ring-0"
              />
            </div>

            {/* 3. Two Ultra-Clean Groups */}
            <ScrollArea className="max-h-[340px] px-4 py-3">
              {!hasGroup1 && !hasGroup2 && !hasAnyReuseMatch ? (
                <div
                  className="py-6 text-center text-[12px] text-[var(--rh-text-muted)]"
                  data-testid="inline-picker-empty"
                >
                  {t('workflow.picker.emptySearch')}
                </div>
              ) : (
                <div className="flex flex-col gap-4">
                  {/* Group 1: Built-in Ops Capabilities (0 AI Cost) */}
                  {hasGroup1 && (
                    <div className="flex flex-col gap-1.5" data-testid="inline-picker-group-builtin">
                      <div className="text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                        {tFallback(
                          locale,
                          'workflow.pickerV6.groupBuiltin',
                          '内置运维能力 · 白话表单 · 0 AI 费用',
                          'Built-in Ops Capabilities · Plain Forms · 0 AI Cost',
                        )}
                      </div>
                      <div className="flex flex-col gap-1">
                        {filteredOfficials.map((def) => {
                          const title = isZh ? def.name : def.nameEn || def.name;
                          const desc = isZh ? def.description : def.descriptionEn || def.description;
                          const isReadOnly = def.riskLevel === 'read_only';
                          return (
                            <button
                              key={def.id}
                              type="button"
                              data-testid={`inline-picker-official-${def.id}`}
                              onClick={() => insertOfficialOrFav(def)}
                              className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-left transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/30"
                            >
                              <div className="min-w-0 flex-1">
                                <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                  {title}
                                </div>
                                {desc && (
                                  <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                    {desc}
                                  </div>
                                )}
                              </div>
                              <Badge
                                variant={isReadOnly ? 'success' : 'warning'}
                                className="shrink-0 px-1.5 py-0 text-[9.5px]"
                              >
                                {isReadOnly
                                  ? t('workflow.step.readOnlyBadge')
                                  : tFallback(locale, 'workflow.pickerV6.mutatingBadge', '变更', 'Write')}
                              </Badge>
                            </button>
                          );
                        })}

                        {builtinAtomics.map((b) => {
                          const isGate = b.type === 'hitl.approve';
                          const isReadOnly = b.zeroWrite && !isGate;
                          return (
                            <button
                              key={b.type}
                              type="button"
                              data-testid={`inline-picker-atomic-${b.type}`}
                              onClick={() => insertAtomic(b)}
                              className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-left transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/30"
                            >
                              <div className="flex min-w-0 flex-1 items-center gap-2">
                                <span className="shrink-0">{renderBuiltinIcon(b.type)}</span>
                                <div className="min-w-0 flex-1">
                                  <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                    {isZh ? b.titleZh : b.titleEn}
                                  </div>
                                  <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                    {isZh ? b.summaryZh : b.summaryEn}
                                  </div>
                                </div>
                              </div>
                              <Badge
                                variant={isGate ? 'neutral' : isReadOnly ? 'success' : 'warning'}
                                className="shrink-0 px-1.5 py-0 text-[9.5px]"
                              >
                                {isGate
                                  ? tFallback(locale, 'workflow.pickerV6.pauseBadge', '停顿', 'Pause')
                                  : isReadOnly
                                    ? t('workflow.step.readOnlyBadge')
                                    : tFallback(locale, 'workflow.pickerV6.mutatingBadge', '变更', 'Write')}
                              </Badge>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  )}

                  {/* Group 2: On-Demand AI & Custom Actions */}
                  {hasGroup2 && (
                    <div className="flex flex-col gap-1.5" data-testid="inline-picker-group-ai-custom">
                      <div className="text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                        {tFallback(
                          locale,
                          'workflow.pickerV6.groupAiCustom',
                          '按需智能介入与自定义',
                          'On-Demand AI & Custom Actions',
                        )}
                      </div>
                      <div className="flex flex-col gap-1">
                        {showAiJudge && aiBlock && (
                          <button
                            type="button"
                            data-testid="inline-picker-atomic-ai.step"
                            onClick={() =>
                              insertAtomic(aiBlock, {
                                label: tFallback(
                                  locale,
                                  'workflow.pickerV6.aiJudgeTitle',
                                  'AI 判断 / 汇总',
                                  'AI Evaluate / Summarize',
                                ),
                                config: {
                                  promptTemplate: isZh
                                    ? '读取上一步结果：若存在异常或超出阈值则继续下一步处理，否则提前结束并输出简要结论。'
                                    : 'Inspect previous output: continue if action is needed, otherwise stop early with a concise summary.',
                                  stopOnFalse: true,
                                },
                              })
                            }
                            className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-agent-border)]/70 bg-[var(--rh-agent-soft)]/30 px-3 py-2 text-left transition-colors hover:border-[var(--rh-agent)] hover:bg-[var(--rh-agent-soft)]/55"
                          >
                            <div className="flex min-w-0 flex-1 items-center gap-2">
                              <BotIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-agent-text)]" />
                              <div className="min-w-0 flex-1">
                                <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                  {tFallback(
                                    locale,
                                    'workflow.pickerV6.aiJudgeTitle',
                                    'AI 判断 / 汇总',
                                    'AI Evaluate / Summarize',
                                  )}
                                </div>
                                <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                  {tFallback(
                                    locale,
                                    'workflow.pickerV6.aiJudgeDesc',
                                    '按需介入 · 读取上游结果智能判定是否继续或提前结束（消耗少量 Token）',
                                    'On-demand AI evaluation to summarize or safely stop early (uses tokens)',
                                  )}
                                </div>
                              </div>
                            </div>
                            <Badge variant="agent" className="shrink-0 px-1.5 py-0 text-[9.5px]">
                              AI
                            </Badge>
                          </button>
                        )}

                        {showCustomHost && sshBlock && (
                          <button
                            type="button"
                            data-testid="inline-picker-atomic-ssh.exec"
                            onClick={() => insertAtomic(sshBlock)}
                            className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-left transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/30"
                          >
                            <div className="flex min-w-0 flex-1 items-center gap-2">
                              <TerminalIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                              <div className="min-w-0 flex-1">
                                <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                  {tFallback(
                                    locale,
                                    'workflow.pickerV6.customHostTitle',
                                    '自定义主机动作',
                                    'Custom Host Action',
                                  )}
                                </div>
                                <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                  {tFallback(
                                    locale,
                                    'workflow.pickerV6.customHostDesc',
                                    '支持一句话 AI 生成、选用终端快捷指令、导入本地脚本或手动编辑',
                                    'Supports AI generation, terminal snippets, local scripts, or manual shell edit',
                                  )}
                                </div>
                              </div>
                            </div>
                            <Badge variant="neutral" className="shrink-0 px-1.5 py-0 text-[9.5px]">
                              SSH
                            </Badge>
                          </button>
                        )}

                        {showLocalScript && (
                          <button
                            type="button"
                            data-testid="inline-picker-local-script"
                            onClick={() => void handleInsertLocalScriptClick()}
                            className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-left transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/30"
                          >
                            <div className="flex min-w-0 flex-1 items-center gap-2">
                              <FolderOpenIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                              <div className="min-w-0 flex-1">
                                <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                  {t('workflow.picker5.localScriptTitle')}
                                </div>
                                <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                  {t('workflow.picker5.localScriptDesc')}
                                </div>
                              </div>
                            </div>
                          </button>
                        )}

                        {showBranch && branchBlock && (
                          <button
                            type="button"
                            data-testid="inline-picker-atomic-logic.branch"
                            onClick={() => insertAtomic(branchBlock)}
                            className="flex min-w-0 cursor-pointer items-center gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-left transition-colors hover:border-[var(--rh-primary)]"
                          >
                            <GitBranchIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                {isZh ? branchBlock.titleZh : branchBlock.titleEn}
                              </div>
                              <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                {isZh ? branchBlock.summaryZh : branchBlock.summaryEn}
                              </div>
                            </div>
                          </button>
                        )}

                        {showTransform && transformBlock && (
                          <button
                            type="button"
                            data-testid="inline-picker-atomic-data.transform"
                            onClick={() => insertAtomic(transformBlock)}
                            className="flex min-w-0 cursor-pointer items-center gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/40 px-3 py-2 text-left transition-colors hover:border-[var(--rh-primary)]"
                          >
                            <SparklesIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-secondary)]" />
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                {isZh ? transformBlock.titleZh : transformBlock.titleEn}
                              </div>
                              <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                {isZh ? transformBlock.summaryZh : transformBlock.summaryEn}
                              </div>
                            </div>
                          </button>
                        )}
                      </div>
                    </div>
                  )}

                  {/* Reuse panels (shown when footer tab opened OR when searching) */}
                  {(reuseMode === 'favorites' || (q && filteredFavorites.length > 0)) && (
                    <div className="flex flex-col gap-1 border-t border-[var(--rh-border-subtle)] pt-2">
                      <div className="flex items-center gap-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                        <StarIcon className="h-3 w-3 text-[var(--rh-warning)]" />
                        <span>{t('workflow.picker.favoritesGroup')}</span>
                      </div>
                      {filteredFavorites.length === 0 ? (
                        <div className="py-1.5 text-[11px] text-[var(--rh-text-muted)]">
                          {t('workflow.picker.noFavorites')}
                        </div>
                      ) : (
                        filteredFavorites.map((def) => {
                          const title = isZh ? def.name : def.nameEn || def.name;
                          return (
                            <div
                              key={def.id}
                              className="flex items-center gap-1 rounded-[var(--rh-radius-sm)] pr-1 hover:bg-[var(--rh-bg-subtle)]"
                            >
                              <button
                                type="button"
                                data-testid={`inline-picker-fav-${def.id}`}
                                onClick={() => insertOfficialOrFav(def)}
                                className="min-w-0 flex-1 cursor-pointer truncate px-2 py-1.5 text-left text-[12px] font-medium text-[var(--rh-text-primary)]"
                              >
                                {title}
                              </button>
                              {onDeleteFavorite && (
                                <Button
                                  type="button"
                                  size="xs"
                                  variant="ghost"
                                  disabled={deletingFavId === def.id}
                                  aria-label={`${t('workflow.picker.deleteFavoriteConfirm')} ${title}`}
                                  data-testid={`inline-picker-delete-fav-${def.id}`}
                                  onClick={(e) => void handleDeleteFavClick(e, def.id)}
                                >
                                  <Trash2Icon className="h-3 w-3 text-[var(--rh-danger)]" />
                                </Button>
                              )}
                            </div>
                          );
                        })
                      )}
                    </div>
                  )}

                  {(reuseMode === 'copy' || (q && filteredCopySteps.length > 0)) && (
                    <div className="flex flex-col gap-1 border-t border-[var(--rh-border-subtle)] pt-2">
                      <div className="flex items-center gap-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                        <CopyIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                        <span>{t('workflow.picker.copyFromFlowGroup')}</span>
                      </div>
                      {filteredCopySteps.length === 0 ? (
                        <div className="py-1.5 text-[11px] text-[var(--rh-text-muted)]">
                          {t('workflow.picker.noOtherSteps')}
                        </div>
                      ) : (
                        filteredCopySteps.slice(0, 10).map((item) => (
                          <button
                            key={`${item.workflow.id}-${item.node.id}`}
                            type="button"
                            data-testid={`inline-picker-copy-${item.workflow.id}-${item.node.id}`}
                            onClick={() => {
                              const copied = createStepCopiedFromNode(item.node, {
                                customNodes,
                                section,
                                parentId,
                                existingIds: makeExistingSet(),
                              });
                              onInsertNode(copied);
                              setOpen(false);
                            }}
                            className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left hover:bg-[var(--rh-bg-subtle)]"
                          >
                            <span className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                              {item.nodeTitle}
                            </span>
                            <Badge variant="neutral" className="max-w-[140px] shrink-0 truncate text-[10px]">
                              {item.workflowTitle}
                            </Badge>
                          </button>
                        ))
                      )}
                    </div>
                  )}

                  {(reuseMode === 'subflow' || (q && filteredSubflows.length > 0)) && (
                    <div className="flex flex-col gap-1 border-t border-[var(--rh-border-subtle)] pt-2">
                      <div className="flex items-center gap-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                        <WorkflowIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                        <span>{t('workflow.picker.subflowGroup')}</span>
                      </div>
                      {filteredSubflows.length === 0 ? (
                        <div className="py-1.5 text-[11px] text-[var(--rh-text-muted)]">
                          {t('workflow.picker.noSubflows')}
                        </div>
                      ) : (
                        filteredSubflows.map((wf) => (
                          <button
                            key={wf.id}
                            type="button"
                            data-testid={`inline-picker-subflow-${wf.id}`}
                            onClick={() => {
                              const node = createSubflowCallStep(wf, {
                                section,
                                parentId,
                                locale,
                                existingIds: makeExistingSet(),
                              });
                              onInsertNode(node);
                              setOpen(false);
                            }}
                            className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-left hover:bg-[var(--rh-bg-subtle)]"
                          >
                            <span className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                              {localizeWorkflowName(wf, locale)}
                            </span>
                            <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                              {stripCjkInMono(wf.id)}
                            </span>
                          </button>
                        ))
                      )}
                    </div>
                  )}
                </div>
              )}
            </ScrollArea>

            {/* 4. Compact Reuse Footer & Local Drop Zone */}
            <div
              data-testid="inline-picker-drop-zone"
              onDragOver={handleDragOver}
              onDragLeave={handleDragLeave}
              onDrop={handleDrop}
              className={cn(
                'flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)] px-4 py-2.5 text-[11px] transition-colors',
                dragActive
                  ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
                  : 'bg-[var(--rh-bg-subtle)]/55 text-[var(--rh-text-muted)]',
              )}
            >
              <div className="flex flex-wrap items-center gap-1">
                <span className="text-[10.5px]">{t('workflow.picker5.reuseFooterLabel')}</span>
                <Button
                  type="button"
                  size="xs"
                  variant={reuseMode === 'favorites' ? 'primary' : 'ghost'}
                  data-testid="inline-picker-reuse-fav-btn"
                  onClick={() => setReuseMode((m) => (m === 'favorites' ? null : 'favorites'))}
                >
                  <StarIcon className="h-3 w-3" />
                  <span>{t('workflow.picker5.reuseFavoritesBtn')}</span>
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant={reuseMode === 'copy' ? 'primary' : 'ghost'}
                  data-testid="inline-picker-reuse-copy-btn"
                  onClick={() => setReuseMode((m) => (m === 'copy' ? null : 'copy'))}
                >
                  <CopyIcon className="h-3 w-3" />
                  <span>{t('workflow.picker5.reuseCopyBtn')}</span>
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant={reuseMode === 'subflow' ? 'primary' : 'ghost'}
                  data-testid="inline-picker-reuse-subflow-btn"
                  onClick={() => setReuseMode((m) => (m === 'subflow' ? null : 'subflow'))}
                >
                  <WorkflowIcon className="h-3 w-3" />
                  <span>{t('workflow.picker5.reuseSubflowBtn')}</span>
                </Button>
              </div>
              {dragActive && (
                <span className="flex items-center gap-1 font-medium text-[var(--rh-primary)]">
                  <UploadIcon className="h-3 w-3" />
                  <span>{t('workflow.runbook.dropLocalHint')}</span>
                </span>
              )}
            </div>
          </div>
        </DialogPopup>
      </Dialog>
    </>
  );
}
