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
  Tabs,
  TabsList,
  TabsTab,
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
  compact?: boolean;
  insertContext?: 'root' | 'branch' | 'batch' | 'loop';
  nestingDepth?: number;
  disabled?: boolean;
  onInsertNode: (node: WorkflowNode) => void;
  onInsertRetryLoop?: () => void;
  onDeleteFavorite?: (customNodeId: string) => Promise<void> | void;
  onDropLocalPath?: (localPath: string) => Promise<void> | void;
  onPickLocalPath?: (mode: 'file' | 'dir') => Promise<string>;
}

type PickerTab = 'actions' | 'structure' | 'reuse';

const ACTION_ATOMIC_ORDER: readonly string[] = [
  'ssh.exec',
  'sftp.render',
  'connector.http',
  'local.exec',
  'ai.step',
  'data.transform',
];

const STRUCTURE_ATOMIC_ORDER: readonly string[] = [
  'hitl.approve',
  'logic.branch',
  'logic.batch',
  'output.artifact',
];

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

function renderBlockIcon(type: string): React.ReactNode {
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
      return <WorkflowIcon className="h-3.5 w-3.5 text-[var(--rh-text-muted)]" />;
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
  compact = false,
  insertContext = 'root',
  nestingDepth = 0,
  disabled = false,
  onInsertNode,
  onInsertRetryLoop,
  onDeleteFavorite,
  onDropLocalPath,
  onPickLocalPath,
}: InlineStepPickerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const [internalOpen, setInternalOpen] = useState(false);
  const [activeTab, setActiveTab] = useState<PickerTab>('actions');
  const [query, setQuery] = useState('');
  const [dragActive, setDragActive] = useState(false);
  const [deletingFavId, setDeletingFavId] = useState<string | null>(null);
  const searchRef = useRef<HTMLInputElement | null>(null);

  const isOpen = controlledOpen !== undefined ? controlledOpen : internalOpen;
  const setOpen = (next: boolean) => {
    if (controlledOpen === undefined) {
      setInternalOpen(next);
    }
    onOpenChange?.(next);
    if (!next) {
      setQuery('');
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

  const officialDefs = useMemo(
    () =>
      customNodes
        .filter((c) => c.origin === 'official')
        .sort((a, b) => a.id.localeCompare(b.id)),
    [customNodes],
  );

  const favoriteDefs = useMemo(
    () =>
      customNodes
        .filter((c) => c.origin !== 'official')
        .sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || '')),
    [customNodes],
  );

  const actionBlocks = useMemo(() => {
    const byType = new Map(blocks.map((b) => [b.type, b]));
    return ACTION_ATOMIC_ORDER.map((type) => byType.get(type)).filter(
      (b): b is BlockMeta => Boolean(b),
    );
  }, [blocks]);

  const structureBlocks = useMemo(() => {
    const byType = new Map(blocks.map((b) => [b.type, b]));
    return STRUCTURE_ATOMIC_ORDER.map((type) => byType.get(type)).filter(
      (b): b is BlockMeta => Boolean(b),
    );
  }, [blocks]);

  const otherWorkflows = useMemo(
    () => allWorkflows.filter((w) => w.id !== currentWorkflowId),
    [allWorkflows, currentWorkflowId],
  );

  const copyableSteps = useMemo(() => {
    const items: Array<{ workflow: WorkflowDefinition; workflowTitle: string; node: WorkflowNode; nodeTitle: string }> = [];
    for (const wf of otherWorkflows) {
      const wfTitle = localizeWorkflowName(wf, locale);
      for (const n of wf.nodes ?? []) {
        if (n.type === 'trigger.form' || n.type === 'trigger.cron') continue;
        const blockMeta = blocks.find((b) => b.type === n.type) ?? null;
        const nodeTitle = localizeNodeTitle(n, locale, blockMeta, Boolean(wf.templateId || wf.isOfficial));
        items.push({ workflow: wf, workflowTitle: wfTitle, node: n, nodeTitle });
      }
    }
    return items;
  }, [otherWorkflows, blocks, locale]);

  const q = query.trim().toLowerCase();
  const isSearching = q.length > 0;

  const matchesQuery = (...parts: Array<string | undefined>): boolean => {
    if (!q) return true;
    return parts.filter(Boolean).join(' ').toLowerCase().includes(q);
  };

  const filteredOfficial = useMemo(
    () =>
      officialDefs.filter((def) =>
        matchesQuery(def.id, def.name, def.nameEn, def.description, def.descriptionEn, def.category),
      ),
    [officialDefs, q],
  );

  const filteredActionBlocks = useMemo(
    () =>
      actionBlocks.filter((b) =>
        matchesQuery(b.type, b.code, b.titleZh, b.titleEn, b.summaryZh, b.summaryEn),
      ),
    [actionBlocks, q],
  );

  const filteredStructureBlocks = useMemo(
    () =>
      structureBlocks.filter((b) =>
        matchesQuery(b.type, b.code, b.titleZh, b.titleEn, b.summaryZh, b.summaryEn),
      ),
    [structureBlocks, q],
  );

  const showRetryLoop =
    Boolean(onInsertRetryLoop) &&
    matchesQuery(
      'retry loop ai tune',
      t('workflow.picker.retryLoopTitle'),
      t('workflow.picker.retryLoopDesc'),
    );

  const filteredFavorites = useMemo(
    () =>
      favoriteDefs.filter((def) =>
        matchesQuery(def.id, def.name, def.nameEn, def.description, def.descriptionEn),
      ),
    [favoriteDefs, q],
  );

  const filteredCopySteps = useMemo(
    () =>
      copyableSteps.filter((item) =>
        matchesQuery(item.workflowTitle, item.nodeTitle, item.node.type, item.node.id),
      ),
    [copyableSteps, q],
  );

  const filteredSubflows = useMemo(
    () =>
      otherWorkflows.filter((wf) =>
        matchesQuery(wf.id, wf.name, localizeWorkflowName(wf, locale), wf.description),
      ),
    [otherWorkflows, locale, q],
  );

  const handleInsertOfficialOrFav = (def: CustomNodeDef) => {
    const node = createStepFromOfficialOrCustom(def, {
      section,
      parentId: effectiveParentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const handleInsertAtomic = (block: BlockMeta) => {
    const node = createStepFromAtomicBlock(block, {
      section,
      parentId: effectiveParentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const handleInsertCopy = (sourceNode: WorkflowNode) => {
    const node = createStepCopiedFromNode(sourceNode, {
      customNodes,
      section,
      parentId: effectiveParentId,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const handleInsertSubflow = (wf: WorkflowDefinition) => {
    const node = createSubflowCallStep(wf, {
      section,
      parentId: effectiveParentId,
      locale,
      existingIds: makeExistingSet(),
    });
    onInsertNode(node);
    setOpen(false);
  };

  const handleLocalPathDropped = async (localPath: string, isDir = false) => {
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
      void handleLocalPathDropped(localPath, looksLikeDir);
    }
  };

  const handleTriggerKeyDown = (e: React.KeyboardEvent<HTMLButtonElement>) => {
    if (disabled) return;
    if (e.key === '/') {
      e.preventDefault();
      setOpen(true);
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

  const totalMatches =
    filteredOfficial.length +
    filteredActionBlocks.length +
    filteredStructureBlocks.length +
    (showRetryLoop ? 1 : 0) +
    filteredFavorites.length +
    filteredCopySteps.length +
    filteredSubflows.length;

  const renderActionsContent = () => (
    <div className="flex flex-col gap-3">
      {filteredOfficial.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between px-1">
            <span className="text-[11px] font-semibold text-[var(--rh-text-secondary)]">
              {t('workflow.picker.officialGroup')}
            </span>
            <Badge variant="primary" className="px-1.5 py-0 text-[9.5px]">
              {t('workflow.step.officialBadge')}
            </Badge>
          </div>
          <div className="grid grid-cols-1 gap-1 sm:grid-cols-2">
            {filteredOfficial.map((def) => {
              const title = isZh ? def.name : def.nameEn || def.name;
              const desc = isZh ? def.description : def.descriptionEn || def.description;
              const isReadOnly = def.riskLevel === 'read_only';
              return (
                <button
                  key={def.id}
                  type="button"
                  data-testid={`inline-picker-official-${def.id}`}
                  onClick={() => handleInsertOfficialOrFav(def)}
                  className="group flex min-w-0 cursor-pointer flex-col gap-0.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-2.5 py-2 text-left transition-colors hover:border-[var(--rh-primary)]/60 hover:bg-[var(--rh-primary-soft)]/45"
                >
                  <div className="flex min-w-0 items-center justify-between gap-1.5">
                    <span className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                      {title}
                    </span>
                    <Badge
                      variant={isReadOnly ? 'success' : 'warning'}
                      className="shrink-0 px-1 py-0 text-[9.5px]"
                    >
                      {isReadOnly
                        ? t('workflow.step.readOnlyBadge')
                        : t('workflow.step.requiresConfirmBadge')}
                    </Badge>
                  </div>
                  {desc && (
                    <span className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                      {desc}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </div>
      )}

      {filteredActionBlocks.length > 0 && (
        <div className="flex flex-col gap-1.5">
          <div className="px-1 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
            {t('workflow.picker.atomicGroup')}
          </div>
          <div className="grid grid-cols-1 gap-1 sm:grid-cols-2">
            {filteredActionBlocks.map((b) => {
              const title = isZh ? b.titleZh : b.titleEn;
              const summary = isZh ? b.summaryZh : b.summaryEn;
              return (
                <button
                  key={b.type}
                  type="button"
                  data-testid={`inline-picker-atomic-${b.type}`}
                  onClick={() => handleInsertAtomic(b)}
                  className="flex min-w-0 cursor-pointer items-start gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-left transition-colors hover:border-[var(--rh-primary)]/60 hover:bg-[var(--rh-bg-subtle)]"
                >
                  <span className="mt-0.5 shrink-0">{renderBlockIcon(b.type)}</span>
                  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                      {title}
                    </span>
                    <span className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                      {summary}
                    </span>
                  </span>
                </button>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );

  const renderStructureContent = () => (
    <div className="flex flex-col gap-2">
      {atNestingLimit && (
        <div
          className="rounded-[var(--rh-radius-sm)] border border-[var(--rh-warning-border)]/70 bg-[var(--rh-warning-soft)]/60 px-2.5 py-1.5 text-[11px] text-[var(--rh-warning)]"
          data-testid="inline-picker-nesting-limit"
        >
          {t('workflow.runbook.nestingLimitHint')}
        </div>
      )}
      <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
        {filteredStructureBlocks.map((b) => {
          const isContainerKind = b.type === 'logic.branch' || b.type === 'logic.batch';
          const blockedByDepth = isContainerKind && atNestingLimit;
          const title = isZh ? b.titleZh : b.titleEn;
          const summary = isZh ? b.summaryZh : b.summaryEn;
          return (
            <button
              key={b.type}
              type="button"
              disabled={blockedByDepth}
              data-testid={`inline-picker-atomic-${b.type}`}
              onClick={() => handleInsertAtomic(b)}
              className={cn(
                'flex min-w-0 items-start gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-2 text-left transition-colors',
                blockedByDepth
                  ? 'cursor-not-allowed opacity-50'
                  : 'cursor-pointer hover:border-[var(--rh-primary)]/60 hover:bg-[var(--rh-bg-subtle)]',
              )}
            >
              <span className="mt-0.5 shrink-0">{renderBlockIcon(b.type)}</span>
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                  {title}
                </span>
                <span className="line-clamp-2 text-[10.5px] text-[var(--rh-text-muted)]">
                  {summary}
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
              'flex min-w-0 items-start gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-agent-border)]/70 bg-[var(--rh-agent-soft)]/35 px-2.5 py-2 text-left transition-colors sm:col-span-2',
              atNestingLimit
                ? 'cursor-not-allowed opacity-50'
                : 'cursor-pointer hover:border-[var(--rh-agent-text)]/60 hover:bg-[var(--rh-agent-soft)]/60',
            )}
          >
            <Repeat2Icon className="mt-0.5 h-4 w-4 shrink-0 text-[var(--rh-agent-text)]" />
            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                {t('workflow.picker.retryLoopTitle')}
              </span>
              <span className="text-[10.5px] text-[var(--rh-text-secondary)]">
                {t('workflow.picker.retryLoopDesc')}
              </span>
            </span>
          </button>
        )}
      </div>
    </div>
  );

  const renderReuseContent = () => (
    <div className="flex flex-col gap-3">
      {/* Favorites */}
      <div className="flex flex-col gap-1.5">
        <div className="flex items-center gap-1.5 px-1 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
          <StarIcon className="h-3 w-3 text-[var(--rh-warning)]" />
          <span>{t('workflow.picker.favoritesGroup')}</span>
        </div>
        {filteredFavorites.length === 0 ? (
          <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)]">
            {t('workflow.picker.noFavorites')}
          </div>
        ) : (
          <div className="flex flex-col gap-1">
            {filteredFavorites.map((def) => {
              const title = isZh ? def.name : def.nameEn || def.name;
              const desc = isZh ? def.description : def.descriptionEn || def.description;
              return (
                <div
                  key={def.id}
                  className="flex items-center gap-1 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] pr-1 transition-colors hover:border-[var(--rh-primary)]/60"
                >
                  <button
                    type="button"
                    data-testid={`inline-picker-fav-${def.id}`}
                    onClick={() => handleInsertOfficialOrFav(def)}
                    className="flex min-w-0 flex-1 cursor-pointer flex-col gap-0.5 px-2.5 py-1.5 text-left"
                  >
                    <span className="truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                      {title}
                    </span>
                    {desc && (
                      <span className="line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                        {desc}
                      </span>
                    )}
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
            })}
          </div>
        )}
      </div>

      {/* Copy step from another workflow */}
      <div className="flex flex-col gap-1.5">
        <div className="flex items-center gap-1.5 px-1 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
          <CopyIcon className="h-3 w-3 text-[var(--rh-primary)]" />
          <span>{t('workflow.picker.copyFromFlowGroup')}</span>
        </div>
        {filteredCopySteps.length === 0 ? (
          <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)]">
            {t('workflow.picker.noOtherSteps')}
          </div>
        ) : (
          <div className="flex flex-col gap-1">
            {filteredCopySteps.slice(0, 12).map((item) => (
              <button
                key={`${item.workflow.id}-${item.node.id}`}
                type="button"
                data-testid={`inline-picker-copy-${item.workflow.id}-${item.node.id}`}
                onClick={() => handleInsertCopy(item.node)}
                className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/60 hover:bg-[var(--rh-bg-subtle)]"
              >
                <span className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                  {item.nodeTitle}
                </span>
                <Badge variant="neutral" className="max-w-[140px] shrink-0 truncate text-[10px]">
                  {item.workflowTitle}
                </Badge>
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Call Subflow */}
      <div className="flex flex-col gap-1.5">
        <div className="flex items-center gap-1.5 px-1 text-[11px] font-semibold text-[var(--rh-text-secondary)]">
          <WorkflowIcon className="h-3 w-3 text-[var(--rh-primary)]" />
          <span>{t('workflow.picker.subflowGroup')}</span>
        </div>
        {filteredSubflows.length === 0 ? (
          <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-2 text-[11px] text-[var(--rh-text-muted)]">
            {t('workflow.picker.noSubflows')}
          </div>
        ) : (
          <div className="flex flex-col gap-1">
            {filteredSubflows.map((wf) => (
              <button
                key={wf.id}
                type="button"
                data-testid={`inline-picker-subflow-${wf.id}`}
                onClick={() => handleInsertSubflow(wf)}
                className="flex min-w-0 cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-2.5 py-1.5 text-left transition-colors hover:border-[var(--rh-primary)]/60 hover:bg-[var(--rh-bg-subtle)]"
              >
                <span className="min-w-0 truncate text-[12px] font-medium text-[var(--rh-text-primary)]">
                  {localizeWorkflowName(wf, locale)}
                </span>
                <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                  {stripCjkInMono(wf.id)}
                </span>
              </button>
            ))}
          </div>
        )}
      </div>
    </div>
  );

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
        className={cn(
          'inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-[var(--rh-radius-md)] border transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] disabled:pointer-events-none disabled:opacity-50',
          dragActive
            ? 'border-dashed border-[var(--rh-primary)] bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
            : compact
              ? 'h-6 border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2 text-[11px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:text-[var(--rh-primary)]'
              : 'h-8 border-dashed border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3 text-[12px] font-medium text-[var(--rh-text-secondary)] hover:border-[var(--rh-primary)] hover:bg-[var(--rh-primary-soft)]/35 hover:text-[var(--rh-primary)]',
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
      </PopoverTrigger>

      <PopoverPopup
        side="bottom"
        align="start"
        className="w-[460px] max-w-[calc(100vw-24px)] p-0"
        data-testid="inline-step-picker-popup"
      >
        <div className="flex flex-col">
          {/* Search bar */}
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

          {/* 3 Intent Tabs (hidden while searching so results span all groups in one flat view) */}
          {!isSearching && (
            <div className="border-b border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/55 px-2.5 py-1.5">
              <Tabs
                value={activeTab}
                onValueChange={(v) => setActiveTab((v as PickerTab) || 'actions')}
              >
                <TabsList className="w-full">
                  <TabsTab value="actions" data-testid="inline-picker-tab-actions" className="flex-1 text-[11.5px]">
                    {t('workflow.picker.tabActions')}
                  </TabsTab>
                  <TabsTab value="structure" data-testid="inline-picker-tab-structure" className="flex-1 text-[11.5px]">
                    {t('workflow.picker.tabStructure')}
                  </TabsTab>
                  <TabsTab value="reuse" data-testid="inline-picker-tab-reuse" className="flex-1 text-[11.5px]">
                    {t('workflow.picker.tabReuse')}
                  </TabsTab>
                </TabsList>
              </Tabs>
            </div>
          )}

          {/* Scrollable Body */}
          <ScrollArea className="max-h-[340px] px-3 py-2.5">
            {isSearching ? (
              totalMatches === 0 ? (
                <div
                  className="py-6 text-center text-[12px] text-[var(--rh-text-muted)]"
                  data-testid="inline-picker-empty"
                >
                  {t('workflow.picker.emptySearch')}
                </div>
              ) : (
                <div className="flex flex-col gap-3">
                  {renderActionsContent()}
                  {(filteredStructureBlocks.length > 0 || showRetryLoop) && renderStructureContent()}
                  {(filteredFavorites.length > 0 ||
                    filteredCopySteps.length > 0 ||
                    filteredSubflows.length > 0) &&
                    renderReuseContent()}
                </div>
              )
            ) : activeTab === 'actions' ? (
              renderActionsContent()
            ) : activeTab === 'structure' ? (
              renderStructureContent()
            ) : (
              renderReuseContent()
            )}
          </ScrollArea>

          {/* Local Script Drag-and-Drop / Quick Pick Footer */}
          <div
            data-testid="inline-picker-drop-zone"
            onDragOver={handleDragOver}
            onDragLeave={handleDragLeave}
            onDrop={handleDrop}
            className={cn(
              'flex flex-wrap items-center justify-between gap-2 border-t border-[var(--rh-border-subtle)] px-3 py-2 text-[11px] transition-colors',
              dragActive
                ? 'bg-[var(--rh-primary-soft)] text-[var(--rh-primary)]'
                : 'bg-[var(--rh-bg-subtle)]/50 text-[var(--rh-text-muted)]',
            )}
          >
            <span className="flex items-center gap-1.5">
              <UploadIcon className="h-3.5 w-3.5 shrink-0" />
              <span>
                {dragActive
                  ? t('workflow.runbook.dropLocalHint')
                  : t('workflow.picker.dropScriptHint')}
              </span>
            </span>
            {onPickLocalPath && (
              <div className="flex items-center gap-1">
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="inline-picker-browse-file"
                  onClick={async () => {
                    const p = await onPickLocalPath('file');
                    if (p?.trim()) await handleLocalPathDropped(p.trim(), false);
                  }}
                >
                  <FileCode2Icon className="h-3 w-3" />
                  <span>{t('workflow.custom.source.localFile')}</span>
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="inline-picker-browse-dir"
                  onClick={async () => {
                    const p = await onPickLocalPath('dir');
                    if (p?.trim()) await handleLocalPathDropped(p.trim(), true);
                  }}
                >
                  <FolderOpenIcon className="h-3 w-3" />
                  <span>{t('workflow.custom.source.localBundle')}</span>
                </Button>
              </div>
            )}
          </div>
        </div>
      </PopoverPopup>
    </Popover>
  );
}
