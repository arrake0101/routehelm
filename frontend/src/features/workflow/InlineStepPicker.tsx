import {
  BotIcon,
  Code2Icon,
  CopyIcon,
  FileCode2Icon,
  FolderOpenIcon,
  GitBranchIcon,
  GlobeIcon,
  LayersIcon,
  PackageCheckIcon,
  PlusIcon,
  Repeat2Icon,
  SearchIcon,
  SendIcon,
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
  Badge,
  Button,
  Input,
  Popover,
  PopoverPopup,
  PopoverTrigger,
  ScrollArea,
  cn,
} from '@/components/ui';
import { stripCjkInMono, translate } from '@/lib/i18n';
import {
  ATOMIC_BLOCKS,
  type BlockMeta,
  type CustomNodeDef,
  type WorkflowDefinition,
  type WorkflowNode,
} from '@/lib/workflow-types';
import {
  MAX_RUNBOOK_NESTING_DEPTH,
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
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  triggerLabel?: string;
  triggerTestId?: string;
  variant?: 'button' | 'line';
  compact?: boolean;
  insertContext?: 'root' | 'branch' | 'batch' | 'loop';
  nestingDepth?: number;
  disabled?: boolean;
  onInsertNode: (node: WorkflowNode) => void;
  onInsertRetryLoop?: () => void;
  onDeleteFavorite?: (customNodeId: string) => Promise<void> | void;
  onDropLocalPath?: (localPath: string) => Promise<void> | void;
  onPickLocalPath?: (mode: 'file' | 'dir') => Promise<string>;
  onAskAgentGenerate?: (prompt: string) => void;
  onAskAiGenerate?: (prompt: string) => void;
}

type ReuseDrawerMode = null | 'favorites' | 'copy' | 'subflow';

const HOST_OFFICIAL_IDS = new Set([
  'official.host.facts',
  'official.ip.quality',
  'official.probe.cfsm',
  'official.protocol.singbox',
]);

const LOCAL_SUB_OFFICIAL_IDS = new Set([
  'official.speedtest.nic',
  'official.sub.sync_and_publish',
]);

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

function renderActionIcon(type: string): React.ReactNode {
  switch (type) {
    case 'ssh.exec':
      return <TerminalIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
    case 'sftp.render':
      return <FileCode2Icon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
    case 'connector.http':
      return <GlobeIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
    case 'local.exec':
      return <Code2Icon className="h-3.5 w-3.5 text-[var(--rh-warning)]" />;
    case 'ai.step':
      return <BotIcon className="h-3.5 w-3.5 text-[var(--rh-agent-text)]" />;
    case 'data.transform':
      return <SparklesIcon className="h-3.5 w-3.5 text-[var(--rh-text-secondary)]" />;
    case 'hitl.approve':
      return <ShieldCheckIcon className="h-3.5 w-3.5 text-[var(--rh-warning)]" />;
    case 'logic.branch':
      return <GitBranchIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
    case 'logic.batch':
      return <LayersIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
    case 'output.artifact':
      return <PackageCheckIcon className="h-3.5 w-3.5 text-[var(--rh-success)]" />;
    default:
      return <ServerIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />;
  }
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
  open: controlledOpen,
  onOpenChange,
  triggerLabel,
  triggerTestId,
  variant = 'button',
  compact = false,
  insertContext = 'root',
  nestingDepth = 0,
  disabled = false,
  onInsertNode,
  onInsertRetryLoop,
  onDeleteFavorite,
  onDropLocalPath,
  onPickLocalPath,
  onAskAgentGenerate,
  onAskAiGenerate,
}: InlineStepPickerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const [internalOpen, setInternalOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [aiDraft, setAiDraft] = useState('');
  const [reuseMode, setReuseMode] = useState<ReuseDrawerMode>(null);
  const [dragActive, setDragActive] = useState(false);
  const [deletingFavId, setDeletingFavId] = useState<string | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);

  const aiGenerateHandler = onAskAgentGenerate ?? onAskAiGenerate;
  const isOpen = controlledOpen !== undefined ? controlledOpen : internalOpen;
  const setOpen = (next: boolean) => {
    if (controlledOpen === undefined) {
      setInternalOpen(next);
    }
    onOpenChange?.(next);
    if (!next) {
      setQuery('');
      setReuseMode(null);
    }
  };

  useEffect(() => {
    if (!isOpen) return;
    const timer = window.setTimeout(() => {
      searchRef.current?.focus();
    }, 10);
    return () => window.clearTimeout(timer);
  }, [isOpen]);

  const makeExistingSet = () => new Set<string>(existingNodeIds ? Array.from(existingNodeIds) : []);
  const effectiveParentId = insertContext === 'batch' ? parentId : undefined;
  const atNestingLimit = nestingDepth >= MAX_RUNBOOK_NESTING_DEPTH;

  const blockByType = useMemo(() => new Map(blocks.map((b) => [b.type, b])), [blocks]);

  const officialDefs = useMemo(
    () =>
      customNodes
        .filter((c) => c.origin === 'official')
        .sort((a, b) => a.id.localeCompare(b.id)),
    [customNodes],
  );

  const hostOfficialDefs = useMemo(
    () =>
      officialDefs.filter(
        (d) => HOST_OFFICIAL_IDS.has(d.id) || (!LOCAL_SUB_OFFICIAL_IDS.has(d.id) && d.defaultTarget === 'host'),
      ),
    [officialDefs],
  );

  const localSubOfficialDefs = useMemo(
    () =>
      officialDefs.filter(
        (d) => LOCAL_SUB_OFFICIAL_IDS.has(d.id) || (!HOST_OFFICIAL_IDS.has(d.id) && d.defaultTarget !== 'host'),
      ),
    [officialDefs],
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

  // Group 1: Host commands / scripts
  const sshBlock = blockByType.get('ssh.exec');
  const showCustomShell =
    Boolean(sshBlock) &&
    matches('ssh.exec', t('workflow.picker5.customShellTitle'), t('workflow.picker5.customShellDesc'));
  const showLocalScriptItem = matches(
    'local_file local_bundle script',
    t('workflow.picker5.localScriptTitle'),
    t('workflow.picker5.localScriptDesc'),
  );
  const filteredHostOfficials = useMemo(
    () =>
      hostOfficialDefs.filter((def) =>
        matches(def.id, def.name, def.nameEn, def.description, def.descriptionEn),
      ),
    [hostOfficialDefs, q],
  );

  // Group 2: Remote file write
  const sftpBlock = blockByType.get('sftp.render');
  const showFileWrite =
    Boolean(sftpBlock) &&
    matches('sftp.render', sftpBlock?.titleZh, sftpBlock?.titleEn, sftpBlock?.summaryZh, sftpBlock?.summaryEn);

  // Group 3: External HTTP API
  const httpBlock = blockByType.get('connector.http');
  const showHttpApi =
    Boolean(httpBlock) &&
    matches('connector.http', httpBlock?.titleZh, httpBlock?.titleEn, httpBlock?.summaryZh, httpBlock?.summaryEn);

  // Group 4: Local tasks & subscription publish
  const localBlock = blockByType.get('local.exec');
  const artifactBlock = blockByType.get('output.artifact');
  const showLocalExec =
    Boolean(localBlock) &&
    matches('local.exec', localBlock?.titleZh, localBlock?.titleEn, localBlock?.summaryZh, localBlock?.summaryEn);
  const showArtifact =
    Boolean(artifactBlock) &&
    matches(
      'output.artifact',
      artifactBlock?.titleZh,
      artifactBlock?.titleEn,
      artifactBlock?.summaryZh,
      artifactBlock?.summaryEn,
    );
  const filteredLocalSubOfficials = useMemo(
    () =>
      localSubOfficialDefs.filter((def) =>
        matches(def.id, def.name, def.nameEn, def.description, def.descriptionEn),
      ),
    [localSubOfficialDefs, q],
  );

  // Group 5: Flow control
  const controlBlocks = useMemo(() => {
    const order = ['hitl.approve', 'logic.branch', 'logic.batch', 'ai.step', 'data.transform'];
    return order
      .map((type) => blockByType.get(type))
      .filter(
        (b): b is BlockMeta =>
          Boolean(b) && matches(b!.type, b!.titleZh, b!.titleEn, b!.summaryZh, b!.summaryEn),
      );
  }, [blockByType, q]);

  const showRetryLoop =
    Boolean(onInsertRetryLoop) &&
    matches('retry loop ai tune', t('workflow.picker.retryLoopTitle'), t('workflow.picker.retryLoopDesc'));

  // Reuse lists (shown when footer mode opened OR during search)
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

  const hasGroup1 = showCustomShell || showLocalScriptItem || filteredHostOfficials.length > 0;
  const hasGroup4 = showLocalExec || showArtifact || filteredLocalSubOfficials.length > 0;
  const hasGroup5 = controlBlocks.length > 0 || showRetryLoop;
  const hasAnyMainMatch = hasGroup1 || showFileWrite || showHttpApi || hasGroup4 || hasGroup5;
  const hasAnyReuseMatch =
    filteredFavorites.length > 0 || filteredCopySteps.length > 0 || filteredSubflows.length > 0;

  const insertOfficialOrFav = (def: CustomNodeDef) => {
    const node = createStepFromOfficialOrCustom(def, {
      section,
      parentId: effectiveParentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const insertAtomic = (block: BlockMeta) => {
    const node = createStepFromAtomicBlock(block, {
      section,
      parentId: effectiveParentId,
      locale,
      existingIds: makeExistingSet(),
    });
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
      parentId: effectiveParentId,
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
        return;
      }
      return;
    }
    const node = createStepFromLocalPath('deploy.sh', {
      isDir: false,
      section,
      parentId: effectiveParentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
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

  const handleTriggerKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>) => {
    if (disabled) return;
    if (e.key === '/') {
      e.preventDefault();
      setOpen(true);
    }
  };

  const handleAiSubmit = () => {
    const trimmed = aiDraft.trim();
    if (!trimmed || !aiGenerateHandler) return;
    aiGenerateHandler(trimmed);
    setAiDraft('');
    setOpen(false);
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

  const renderOfficialRow = (def: CustomNodeDef) => {
    const title = isZh ? def.name : def.nameEn || def.name;
    const desc = isZh ? def.description : def.descriptionEn || def.description;
    const isReadOnly = def.riskLevel === 'read_only';
    return (
      <button
        key={def.id}
        type="button"
        data-testid={`inline-picker-official-${def.id}`}
        onClick={() => insertOfficialOrFav(def)}
        className="flex min-w-0 cursor-pointer items-start justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-primary-soft)]/35"
      >
        <div className="min-w-0 flex-1">
          <div className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">{title}</div>
          {desc && (
            <div className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">{desc}</div>
          )}
        </div>
        <Badge
          variant={isReadOnly ? 'success' : 'warning'}
          className="mt-0.5 shrink-0 px-1.5 py-0 text-[9.5px]"
        >
          {isReadOnly ? t('workflow.step.readOnlyBadge') : t('workflow.step.requiresConfirmBadge')}
        </Badge>
      </button>
    );
  };

  return (
    <Popover open={isOpen} onOpenChange={setOpen}>
      <PopoverTrigger
        disabled={disabled}
        data-testid={triggerTestId || 'inline-step-picker-trigger'}
        onDragOver={handleDragOver}
        onDragLeave={handleDragLeave}
        onDrop={handleDrop}
        onKeyDown={handleTriggerKeyDown}
        aria-label={triggerLabel || t('workflow.picker.addStepBtn')}
        title={variant === 'line' ? t('workflow.picker5.insertHereHint') : undefined}
        className={cn(
          variant === 'line'
            ? 'group relative flex h-4 w-full cursor-pointer items-center justify-center outline-none focus-visible:ring-1 focus-visible:ring-[var(--rh-primary)] disabled:pointer-events-none disabled:opacity-40'
            : 'inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-[var(--rh-radius-md)] border transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] disabled:pointer-events-none disabled:opacity-50',
          variant === 'button' &&
            (dragActive
              ? 'border-dashed border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
              : compact
                ? 'h-7 border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2.5 text-[11.5px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:text-[var(--rh-primary)]'
                : 'h-9 w-full border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3.5 text-[12.5px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/35 hover:text-[var(--rh-primary)]'),
        )}
      >
        {variant === 'line' ? (
          <>
            <span
              className={cn(
                'h-[2px] w-full rounded-full transition-opacity',
                dragActive || isOpen
                  ? 'bg-[var(--rh-primary)] opacity-100'
                  : 'bg-[var(--rh-primary)]/45 opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100',
              )}
            />
            <span
              className={cn(
                'absolute inline-flex items-center gap-1 rounded-full border border-[var(--rh-primary)]/50 bg-[var(--rh-bg-surface)] px-2 py-0.5 text-[10px] font-medium text-[var(--rh-primary)] shadow-xs transition-opacity',
                dragActive || isOpen
                  ? 'opacity-100'
                  : 'opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100',
              )}
            >
              <PlusIcon className="h-2.5 w-2.5" />
              <span>
                {dragActive ? t('workflow.runbook.dropLocalHint') : t('workflow.picker5.insertHereHint')}
              </span>
            </span>
          </>
        ) : dragActive ? (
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
      </PopoverTrigger>

      <PopoverPopup
        side="bottom"
        align="start"
        className="w-[460px] max-w-[calc(100vw-24px)] p-0"
        data-testid="inline-step-picker-popup"
      >
        <div className="flex flex-col">
          {/* Top Search */}
          <div className="flex items-center gap-2 border-b border-[var(--rh-border-subtle)] px-3 py-2">
            <SearchIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
            <Input
              ref={searchRef}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t('workflow.picker.searchPlaceholder')}
              aria-label={t('workflow.picker.searchPlaceholder')}
              data-testid="inline-step-picker-search"
              className="h-7 border-0 bg-transparent px-0 text-[12px] shadow-none focus-visible:ring-0"
            />
          </div>

          {/* Optional AI 1-Sentence Generate Bar */}
          {aiGenerateHandler && (
            <div className="flex items-center gap-1.5 border-b border-[var(--rh-border-subtle)] bg-[var(--rh-agent-soft)]/35 px-3 py-1.5">
              <SparklesIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-agent-text)]" />
              <Input
                value={aiDraft}
                onChange={(e) => setAiDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    handleAiSubmit();
                  }
                }}
                placeholder={t('workflow.picker5.aiPromptPlaceholder')}
                aria-label={t('workflow.picker5.aiPromptPlaceholder')}
                data-testid="inline-picker-ai-input"
                className="h-7 flex-1 border-0 bg-transparent px-0 text-[11.5px] shadow-none focus-visible:ring-0"
              />
              <Button
                type="button"
                size="xs"
                variant="agent"
                disabled={!aiDraft.trim()}
                data-testid="inline-picker-ai-btn"
                onClick={handleAiSubmit}
              >
                <SendIcon className="h-3 w-3" />
              </Button>
            </div>
          )}

          {/* 5 Plain-Language Groups (Zero Tab Matrix!) */}
          <ScrollArea className="max-h-[380px] px-2.5 py-2">
            {!hasAnyMainMatch && !hasAnyReuseMatch ? (
              <div
                className="py-6 text-center text-[12px] text-[var(--rh-text-muted)]"
                data-testid="inline-picker-empty"
              >
                {t('workflow.picker.emptySearch')}
              </div>
            ) : (
              <div className="flex flex-col gap-3">
                {/* Group 1: Host Commands & Scripts */}
                {hasGroup1 && (
                  <div className="flex flex-col gap-1" data-testid="inline-picker-group-host">
                    <div className="px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      {t('workflow.picker5.groupHostExec')}
                    </div>
                    <div className="flex flex-col gap-0.5">
                      {showCustomShell && sshBlock && (
                        <button
                          type="button"
                          data-testid="inline-picker-atomic-ssh.exec"
                          onClick={() => insertAtomic(sshBlock)}
                          className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-bg-subtle)]"
                        >
                          <TerminalIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                          <span className="min-w-0 flex-1">
                            <span className="block truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                              {t('workflow.picker5.customShellTitle')}
                            </span>
                            <span className="block truncate text-[10.5px] text-[var(--rh-text-muted)]">
                              {t('workflow.picker5.customShellDesc')}
                            </span>
                          </span>
                        </button>
                      )}
                      {showLocalScriptItem && (
                        <button
                          type="button"
                          data-testid="inline-picker-local-script"
                          onClick={() => void handleInsertLocalScriptClick()}
                          className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-bg-subtle)]"
                        >
                          <FolderOpenIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                          <span className="min-w-0 flex-1">
                            <span className="block truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                              {t('workflow.picker5.localScriptTitle')}
                            </span>
                            <span className="block truncate text-[10.5px] text-[var(--rh-text-muted)]">
                              {t('workflow.picker5.localScriptDesc')}
                            </span>
                          </span>
                        </button>
                      )}
                      {filteredHostOfficials.map(renderOfficialRow)}
                    </div>
                  </div>
                )}

                {/* Group 2: Remote File Write */}
                {showFileWrite && sftpBlock && (
                  <div className="flex flex-col gap-1" data-testid="inline-picker-group-file">
                    <div className="px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      {t('workflow.picker5.groupFileWrite')}
                    </div>
                    <button
                      type="button"
                      data-testid="inline-picker-atomic-sftp.render"
                      onClick={() => insertAtomic(sftpBlock)}
                      className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-bg-subtle)]"
                    >
                      <FileCode2Icon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                          {isZh ? sftpBlock.titleZh : sftpBlock.titleEn}
                        </span>
                        <span className="block truncate text-[10.5px] text-[var(--rh-text-muted)]">
                          {isZh ? sftpBlock.summaryZh : sftpBlock.summaryEn}
                        </span>
                      </span>
                    </button>
                  </div>
                )}

                {/* Group 3: External HTTP API */}
                {showHttpApi && httpBlock && (
                  <div className="flex flex-col gap-1" data-testid="inline-picker-group-http">
                    <div className="px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      {t('workflow.picker5.groupHttpApi')}
                    </div>
                    <button
                      type="button"
                      data-testid="inline-picker-atomic-connector.http"
                      onClick={() => insertAtomic(httpBlock)}
                      className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-bg-subtle)]"
                    >
                      <GlobeIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                          {isZh ? httpBlock.titleZh : httpBlock.titleEn}
                        </span>
                        <span className="block truncate text-[10.5px] text-[var(--rh-text-muted)]">
                          {isZh ? httpBlock.summaryZh : httpBlock.summaryEn}
                        </span>
                      </span>
                    </button>
                  </div>
                )}

                {/* Group 4: Local Tasks & Subscription Publish */}
                {hasGroup4 && (
                  <div className="flex flex-col gap-1" data-testid="inline-picker-group-local">
                    <div className="px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      {t('workflow.picker5.groupLocalSub')}
                    </div>
                    <div className="flex flex-col gap-0.5">
                      {filteredLocalSubOfficials.map(renderOfficialRow)}
                      {showLocalExec && localBlock && (
                        <button
                          type="button"
                          data-testid="inline-picker-atomic-local.exec"
                          onClick={() => insertAtomic(localBlock)}
                          className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-bg-subtle)]"
                        >
                          <Code2Icon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-warning)]" />
                          <span className="min-w-0 flex-1">
                            <span className="block truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                              {isZh ? localBlock.titleZh : localBlock.titleEn}
                            </span>
                            <span className="block truncate text-[10.5px] text-[var(--rh-text-muted)]">
                              {isZh ? localBlock.summaryZh : localBlock.summaryEn}
                            </span>
                          </span>
                        </button>
                      )}
                      {showArtifact && artifactBlock && (
                        <button
                          type="button"
                          data-testid="inline-picker-atomic-output.artifact"
                          onClick={() => insertAtomic(artifactBlock)}
                          className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-bg-subtle)]"
                        >
                          <PackageCheckIcon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-success)]" />
                          <span className="min-w-0 flex-1">
                            <span className="block truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                              {isZh ? artifactBlock.titleZh : artifactBlock.titleEn}
                            </span>
                            <span className="block truncate text-[10.5px] text-[var(--rh-text-muted)]">
                              {isZh ? artifactBlock.summaryZh : artifactBlock.summaryEn}
                            </span>
                          </span>
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {/* Group 5: Flow Control */}
                {hasGroup5 && (
                  <div className="flex flex-col gap-1" data-testid="inline-picker-group-control">
                    <div className="px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      {t('workflow.picker5.groupControl')}
                    </div>
                    {atNestingLimit && (
                      <div
                        className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-warning-border)]/70 bg-[var(--rh-warning-soft)]/60 px-2.5 py-1 text-[10.5px] text-[var(--rh-warning)]"
                        data-testid="inline-picker-nesting-limit"
                      >
                        {t('workflow.runbook.nestingLimitHint')}
                      </div>
                    )}
                    <div className="grid grid-cols-1 gap-0.5 sm:grid-cols-2">
                      {controlBlocks.map((b) => {
                        const isContainerKind = b.type === 'logic.branch' || b.type === 'logic.batch';
                        const blocked = isContainerKind && atNestingLimit;
                        return (
                          <button
                            key={b.type}
                            type="button"
                            disabled={blocked}
                            data-testid={`inline-picker-atomic-${b.type}`}
                            onClick={() => insertAtomic(b)}
                            className={cn(
                              'flex min-w-0 items-start gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-1.5 text-left transition-colors',
                              blocked
                                ? 'cursor-not-allowed opacity-45'
                                : 'cursor-pointer hover:border-[var(--rh-primary)]/40 hover:bg-[var(--rh-bg-subtle)]',
                            )}
                          >
                            <span className="mt-0.5 shrink-0">{renderActionIcon(b.type)}</span>
                            <span className="min-w-0 flex-1">
                              <span className="block truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                                {isZh ? b.titleZh : b.titleEn}
                              </span>
                              <span className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                {isZh ? b.summaryZh : b.summaryEn}
                              </span>
                            </span>
                          </button>
                        );
                      })}
                      {showRetryLoop && (
                        <button
                          type="button"
                          disabled={atNestingLimit}
                          data-testid="inline-picker-retry-loop"
                          onClick={() => {
                            onInsertRetryLoop?.();
                            setOpen(false);
                          }}
                          className={cn(
                            'flex min-w-0 items-start gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-agent-border)]/60 bg-[var(--rh-agent-soft)]/30 px-2.5 py-1.5 text-left transition-colors sm:col-span-2',
                            atNestingLimit
                              ? 'cursor-not-allowed opacity-45'
                              : 'cursor-pointer hover:bg-[var(--rh-agent-soft)]/55',
                          )}
                        >
                          <Repeat2Icon className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--rh-agent-text)]" />
                          <span className="min-w-0 flex-1">
                            <span className="block text-[12px] font-medium text-[var(--rh-text-primary)]">
                              {t('workflow.picker.retryLoopTitle')}
                            </span>
                            <span className="block text-[10.5px] text-[var(--rh-text-secondary)]">
                              {t('workflow.picker.retryLoopDesc')}
                            </span>
                          </span>
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {/* Reuse Panel (visible when user clicks a footer reuse button OR while searching) */}
                {(reuseMode === 'favorites' || (q && filteredFavorites.length > 0)) && (
                  <div className="flex flex-col gap-1 border-t border-[var(--rh-border-subtle)] pt-2">
                    <div className="flex items-center gap-1.5 px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      <StarIcon className="h-3 w-3 text-[var(--rh-warning)]" />
                      <span>{t('workflow.picker.favoritesGroup')}</span>
                    </div>
                    {filteredFavorites.length === 0 ? (
                      <div className="px-2 py-1.5 text-[11px] text-[var(--rh-text-muted)]">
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
                    <div className="flex items-center gap-1.5 px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      <CopyIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                      <span>{t('workflow.picker.copyFromFlowGroup')}</span>
                    </div>
                    {filteredCopySteps.length === 0 ? (
                      <div className="px-2 py-1.5 text-[11px] text-[var(--rh-text-muted)]">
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
                              parentId: effectiveParentId,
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
                          <Badge variant="neutral" className="max-w-[130px] shrink-0 truncate text-[10px]">
                            {item.workflowTitle}
                          </Badge>
                        </button>
                      ))
                    )}
                  </div>
                )}

                {(reuseMode === 'subflow' || (q && filteredSubflows.length > 0)) && (
                  <div className="flex flex-col gap-1 border-t border-[var(--rh-border-subtle)] pt-2">
                    <div className="flex items-center gap-1.5 px-1.5 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
                      <WorkflowIcon className="h-3 w-3 text-[var(--rh-primary)]" />
                      <span>{t('workflow.picker.subflowGroup')}</span>
                    </div>
                    {filteredSubflows.length === 0 ? (
                      <div className="px-2 py-1.5 text-[11px] text-[var(--rh-text-muted)]">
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
                              parentId: effectiveParentId,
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

          {/* Lightweight Footer: Reuse shortcuts + Drag-and-Drop Zone */}
          <div
            data-testid="inline-picker-drop-zone"
            onDragOver={handleDragOver}
            onDragLeave={handleDragLeave}
            onDrop={handleDrop}
            className={cn(
              'flex flex-wrap items-center justify-between gap-1.5 border-t border-[var(--rh-border-subtle)] px-3 py-2 text-[11px] transition-colors',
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
      </PopoverPopup>
    </Popover>
  );
}
