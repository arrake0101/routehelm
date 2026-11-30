import {
  ChevronRightIcon,
  CopyIcon,
  DownloadIcon,
  LayersIcon,
  PencilIcon,
  PlusIcon,
  RotateCcwIcon,
  SearchIcon,
  Trash2Icon,
  UploadIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Badge,
  Button,
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
  cn,
  Input,
  ScrollArea,
  Textarea,
} from '@/components/ui';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';
import {
  CUSTOM_NODE_TYPE,
  type BlockMeta,
  type CustomNodeDef,
  type WorkflowCategory,
} from '@/lib/workflow-types';
import {
  BLOCK_DRAG_MIME,
  BLOCK_DRAG_MIME_LEGACY,
  CUSTOM_NODE_DRAG_MIME,
} from './flowAdapter';
import {
  CustomSourceKindIcon,
  describeCustomNodeSource,
  targetAccentColor,
  targetDisplayLabel,
  tCanvas,
} from './WorkflowBlockNode';
import {
  formatWorkflowText,
  isZhLocale,
  sanitizeInternalIdentifiers,
} from './workflowLocalization';

export interface BlockPaletteDrawerProps {
  locale: string;
  blocks: BlockMeta[];
  onAddBlock: (block: BlockMeta) => void;
  customNodes?: CustomNodeDef[];
  onAddCustomNode?: (def: CustomNodeDef) => void;
  onCreateCustomNode?: () => void;
  onEditCustomNode?: (def: CustomNodeDef) => void;
  onDuplicateCustomNode?: (def: CustomNodeDef) => void;
  onExportCustomNode?: (def: CustomNodeDef) => void;
  onDeleteCustomNode?: (def: CustomNodeDef) => void;
  onResetOfficialCustomNode?: (def: CustomNodeDef) => void;
  onImportCustomNodeJson?: (rawJson: string) => Promise<void> | void;
}

const CATEGORY_ORDER: readonly WorkflowCategory[] = [
  'trigger',
  'remote',
  'local',
  'logic',
  'ai',
  'output',
  // Legacy v1 categories preserved gracefully if older fixtures are passed
  'scope',
  'inspect',
  'gate',
  'action',
  'agent',
];

export function BlockPaletteDrawer({
  locale,
  blocks,
  onAddBlock,
  customNodes = [],
  onAddCustomNode,
  onCreateCustomNode,
  onEditCustomNode,
  onDuplicateCustomNode,
  onExportCustomNode,
  onDeleteCustomNode,
  onResetOfficialCustomNode,
  onImportCustomNodeJson,
}: BlockPaletteDrawerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const [query, setQuery] = useState('');
  const [coreOpen, setCoreOpen] = useState<boolean>(() => customNodes.length === 0);
  const userToggledCoreRef = useRef(false);

  // Inline JSON import state (supports both pasting JSON and choosing a .json file)
  const [importOpen, setImportOpen] = useState(false);
  const [importDraft, setImportDraft] = useState('');
  const [importBusy, setImportBusy] = useState(false);
  const [importError, setImportError] = useState('');
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  // When custom nodes finish async loading, default Tier 2 (Core Primitives) collapsed unless user toggled it
  useEffect(() => {
    if (customNodes.length > 0 && !userToggledCoreRef.current) {
      setCoreOpen(false);
    }
  }, [customNodes.length]);

  const hasCustomTier =
    customNodes.length > 0 || Boolean(onCreateCustomNode || onImportCustomNodeJson);

  const filteredCustomNodes = useMemo(() => {
    const q = query.trim().toLowerCase();
    const sorted = [...customNodes].sort((a, b) => {
      const rank = (origin: CustomNodeDef['origin']) =>
        origin === 'official' ? 0 : origin === 'user' ? 1 : 2;
      return rank(a.origin) - rank(b.origin);
    });
    if (!q) return sorted;
    return sorted.filter((def) => {
      const src = def.runner?.source;
      const outputsText = (def.outputs ?? []).map((o) => `${o.key} ${o.label} ${o.labelEn ?? ''}`).join(' ');
      const hay = [
        def.id,
        def.name,
        def.nameEn ?? '',
        def.description,
        def.descriptionEn ?? '',
        def.category,
        def.origin,
        def.defaultTarget,
        def.runner?.kind ?? '',
        src?.kind ?? '',
        src?.localDir ?? '',
        src?.localPath ?? '',
        src?.url ?? '',
        outputsText,
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  }, [customNodes, query]);

  const { filteredByCat, totalBlockMatches } = useMemo(() => {
    const q = query.trim().toLowerCase();
    const map = new Map<WorkflowCategory, BlockMeta[]>();
    for (const c of CATEGORY_ORDER) map.set(c, []);
    let count = 0;
    for (const b of blocks) {
      if (q) {
        const hay =
          `${b.type} ${b.code} ${b.target} ${b.category} ${b.titleZh} ${b.titleEn} ${b.summaryZh} ${b.summaryEn}`.toLowerCase();
        if (!hay.includes(q)) continue;
      }
      const bucket = map.get(b.category);
      if (bucket) {
        bucket.push(b);
      } else {
        map.get('logic')?.push(b);
      }
      count++;
    }
    return { filteredByCat: map, totalBlockMatches: count };
  }, [blocks, query]);

  const totalStepCount = customNodes.length + blocks.length;
  const totalMatches = filteredCustomNodes.length + totalBlockMatches;
  const isSearching = query.trim().length > 0;
  const effectiveCoreOpen = isSearching ? totalBlockMatches > 0 : coreOpen;

  const catLabel = (c: WorkflowCategory): string => {
    switch (c) {
      case 'trigger':
        return tCanvas(locale, 'workflow.cat.trigger', '1. 触发器', '1. Triggers');
      case 'remote':
        return tCanvas(locale, 'workflow.cat.remote', '2. 远端主机与外部接口', '2. Remote & Connectors');
      case 'local':
        return tCanvas(locale, 'workflow.cat.local', '3. 本机受控执行', '3. Local Sandboxed');
      case 'logic':
        return tCanvas(locale, 'workflow.cat.logic', '4. 数据、分支、批量与审批', '4. Logic, Batch & Approval');
      case 'ai':
        return tCanvas(locale, 'workflow.cat.ai', '5. AI 智能步骤', '5. AI Step');
      case 'output':
        return tCanvas(locale, 'workflow.cat.output', '6. 交付产物输出', '6. Delivery Output');
      case 'custom':
        return tCanvas(locale, 'workflow.cat.custom', '自定义能力', 'Custom');
      case 'scope':
        return t('workflow.cat.scope');
      case 'inspect':
        return t('workflow.cat.inspect');
      case 'gate':
        return t('workflow.cat.gate');
      case 'action':
        return t('workflow.cat.action');
      case 'agent':
        return t('workflow.cat.agent');
    }
  };

  const riskBadgeVariant = (risk: BlockMeta['riskBadge']) => {
    switch (risk) {
      case 'read-only':
        return 'primary';
      case 'gate':
      case 'local-exec':
        return 'warning';
      case 'remote-write':
        return 'danger';
      case 'ai':
        return 'agent';
      case 'output':
        return 'success';
      default:
        return 'neutral';
    }
  };

  const riskLabel = (risk: BlockMeta['riskBadge']): string => {
    switch (risk) {
      case 'trigger':
        return t('workflow.risk.trigger');
      case 'scope':
        return t('workflow.risk.scope');
      case 'read-only':
        return t('workflow.risk.readonly');
      case 'gate':
        return t('workflow.risk.gate');
      case 'remote-write':
        return t('workflow.risk.write');
      case 'local-exec':
        return tCanvas(locale, 'workflow.risk.local', '本机执行', 'Local Exec');
      case 'ai':
        return t('workflow.risk.ai');
      case 'output':
        return tCanvas(locale, 'workflow.risk.output', '产物输出', 'Output');
    }
  };

  const customOriginBadge = (
    origin: CustomNodeDef['origin'],
  ): { variant: 'primary' | 'agent' | 'neutral'; label: string } => {
    if (origin === 'official') {
      return {
        variant: 'primary',
        label: tCanvas(locale, 'workflow.custom.origin.official', '官方透明', 'Official'),
      };
    }
    if (origin === 'agent') {
      return {
        variant: 'agent',
        label: tCanvas(locale, 'workflow.custom.origin.agent', 'AI 生成', 'AI'),
      };
    }
    return {
      variant: 'neutral',
      label: tCanvas(locale, 'workflow.custom.origin.user', '自定义', 'Custom'),
    };
  };

  const customRiskBadge = (
    risk: CustomNodeDef['riskLevel'],
  ): { variant: 'primary' | 'danger' | 'warning'; label: string } => {
    if (risk === 'read_only') {
      return {
        variant: 'primary',
        label: tCanvas(locale, 'workflow.risk.readonly', '只读', 'Read-Only'),
      };
    }
    if (risk === 'local_confirm') {
      return {
        variant: 'warning',
        label: tCanvas(locale, 'workflow.custom.risk.localConfirm', '本机确认', 'Local Confirm'),
      };
    }
    return {
      variant: 'danger',
      label: tCanvas(locale, 'workflow.custom.risk.writeConfirm', '写入确认', 'Write Confirm'),
    };
  };

  const handleConfirmImport = async (): Promise<void> => {
    if (!onImportCustomNodeJson) return;
    const raw = importDraft.trim();
    if (!raw) {
      setImportError(
        tCanvas(locale, 'workflow.custom.importEmpty', '请粘贴或选择 JSON 内容', 'Paste or select JSON first'),
      );
      return;
    }
    setImportBusy(true);
    setImportError('');
    try {
      await onImportCustomNodeJson(raw);
      setImportDraft('');
      setImportOpen(false);
    } catch (err) {
      setImportError(err instanceof Error ? err.message : String(err));
    } finally {
      setImportBusy(false);
    }
  };

  const handleFileImport = (e: React.ChangeEvent<HTMLInputElement>): void => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const content = typeof reader.result === 'string' ? reader.result : '';
      setImportDraft(content);
      setImportError('');
      setImportOpen(true);
    };
    reader.readAsText(file);
  };

  return (
    <aside
      className="rh-palette-drawer"
      aria-label={t('workflow.palette.title')}
      data-testid="workflow-palette-drawer"
    >
      <div className="flex flex-col gap-2 border-b border-[var(--rh-border-subtle)] p-2.5">
        <div className="flex items-center justify-between gap-1.5">
          <strong className="truncate text-[12px] text-[var(--rh-text-primary)]">
            {t('workflow.palette.title')}
          </strong>
          <Badge variant="neutral" data-testid="palette-steps-count">
            {formatWorkflowText(
              translate(locale, 'workflow.palette.stepsCount', { count: totalStepCount }),
              { count: totalStepCount },
            )}
          </Badge>
        </div>

        <div className="relative flex items-center">
          <SearchIcon className="pointer-events-none absolute left-2 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
          <Input
            aria-label={t('workflow.palette.searchPlaceholder')}
            data-testid="workflow-palette-search"
            placeholder={t('workflow.palette.searchPlaceholder')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="h-7 pl-7 text-[11.5px]"
          />
        </div>

        {(onCreateCustomNode || onImportCustomNodeJson) && (
          <div className="flex items-center gap-1.5">
            {onCreateCustomNode && (
              <Button
                size="xs"
                variant="primary"
                className="flex-1 justify-center gap-1 text-[11px]"
                data-testid="palette-new-custom-node-btn"
                onClick={onCreateCustomNode}
              >
                <PlusIcon className="h-3 w-3" />
                <span>
                  {tCanvas(locale, 'workflow.palette.newCustomNode', '新建节点', 'New Node')}
                </span>
              </Button>
            )}
            {onImportCustomNodeJson && (
              <Button
                size="xs"
                variant="outline"
                className="gap-1 text-[11px]"
                data-testid="palette-import-custom-node-btn"
                aria-expanded={importOpen}
                onClick={() => {
                  setImportOpen((v) => !v);
                  setImportError('');
                }}
              >
                <UploadIcon className="h-3 w-3" />
                <span>
                  {tCanvas(locale, 'workflow.palette.importJson', '导入 JSON', 'Import')}
                </span>
              </Button>
            )}
          </div>
        )}

        {importOpen && onImportCustomNodeJson && (
          <div
            className="flex flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-subtle)] p-2"
            data-testid="palette-import-panel"
          >
            <div className="flex items-center justify-between gap-1">
              <span className="text-[10.5px] font-medium text-[var(--rh-text-secondary)]">
                {tCanvas(
                  locale,
                  'workflow.custom.importTitle',
                  '导入自定义节点 JSON',
                  'Import Custom Node JSON',
                )}
              </span>
              <div className="flex items-center gap-1">
                <input
                  ref={fileInputRef}
                  type="file"
                  accept=".json,application/json"
                  className="hidden"
                  onChange={handleFileImport}
                />
                <Button
                  size="xs"
                  variant="ghost"
                  className="h-5 px-1.5 text-[10px]"
                  data-testid="palette-import-file-btn"
                  onClick={() => fileInputRef.current?.click()}
                >
                  {tCanvas(locale, 'workflow.custom.chooseFile', '选文件', 'File')}
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  className="h-5 w-5 p-0"
                  aria-label={t('core.agent.drawer.close')}
                  onClick={() => setImportOpen(false)}
                >
                  <XIcon className="h-3 w-3" />
                </Button>
              </div>
            </div>
            <Textarea
              rows={3}
              value={importDraft}
              onChange={(e) => setImportDraft(e.target.value)}
              placeholder='{"id":"custom.my_task","name":"My Task","runner":{"kind":"script_remote"}}'
              className="mono text-[10.5px]"
              data-testid="palette-import-json-textarea"
            />
            {importError && (
              <p
                className="m-0 text-[10.5px] text-[var(--rh-danger)]"
                data-testid="palette-import-error"
              >
                {importError}
              </p>
            )}
            <Button
              size="xs"
              variant="primary"
              disabled={importBusy}
              data-testid="palette-import-json-confirm-btn"
              onClick={() => void handleConfirmImport()}
            >
              {tCanvas(locale, 'workflow.custom.importConfirm', '确认导入', 'Import Node')}
            </Button>
          </div>
        )}
      </div>

      <ScrollArea className="flex-1 p-2">
        {totalMatches === 0 ? (
          <div
            data-testid="palette-empty-state"
            className="flex flex-col items-center justify-center gap-2 px-2 py-8 text-center text-[11.5px] text-[var(--rh-text-muted)]"
          >
            <span>{t('workflow.palette.noResults')}</span>
            {query.trim() && (
              <Button
                size="xs"
                variant="outline"
                data-testid="palette-clear-search-btn"
                aria-label={t('workflow.palette.clearSearch')}
                onClick={() => setQuery('')}
              >
                {t('workflow.palette.clearSearch')}
              </Button>
            )}
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {/* Tier 1: Official Transparent Presets & User/AI Custom Nodes */}
            {hasCustomTier && (filteredCustomNodes.length > 0 || !isSearching) && (
              <section
                className="flex flex-col gap-1.5"
                data-testid="palette-custom-tier"
                aria-label={tCanvas(
                  locale,
                  'workflow.palette.customLibraryTitle',
                  '官方与自定义节点库',
                  'Official & Custom Nodes',
                )}
              >
                <div className="flex items-center justify-between gap-1 px-1">
                  <span className="text-[10.5px] font-semibold text-[var(--rh-text-secondary)]">
                    {tCanvas(
                      locale,
                      'workflow.palette.customLibraryTitle',
                      '官方与自定义节点库',
                      'Official & Custom Nodes',
                    )}
                  </span>
                  <span className="mono text-[10px] text-[var(--rh-text-muted)]">
                    {filteredCustomNodes.length}
                  </span>
                </div>

                {filteredCustomNodes.length === 0 ? (
                  <div className="rounded-[var(--rh-radius-sm)] border border-dashed border-[var(--rh-border-subtle)] px-2.5 py-3 text-center text-[11px] text-[var(--rh-text-muted)]">
                    {tCanvas(
                      locale,
                      'workflow.palette.noCustomNodes',
                      '暂无自定义节点，点击上方「新建节点」即可封装脚本或目录包',
                      'No custom nodes yet. Click "New Node" to wrap a script or bundle.',
                    )}
                  </div>
                ) : (
                  filteredCustomNodes.map((def) => {
                    const title = sanitizeInternalIdentifiers(
                      isZh ? def.name : def.nameEn || def.name,
                      locale,
                    );
                    const desc = sanitizeInternalIdentifiers(
                      isZh ? def.description : def.descriptionEn || def.description,
                      locale,
                    );
                    const accent = targetAccentColor(def.defaultTarget, CUSTOM_NODE_TYPE);
                    const originMeta = customOriginBadge(def.origin);
                    const riskMeta = customRiskBadge(def.riskLevel);
                    const sourceInfo = describeCustomNodeSource(def, locale);
                    const hasRowActions = Boolean(
                      onEditCustomNode ||
                        onDuplicateCustomNode ||
                        onExportCustomNode ||
                        (def.origin === 'official'
                          ? onResetOfficialCustomNode
                          : onDeleteCustomNode),
                    );

                    return (
                      <div
                        key={def.id}
                        draggable
                        onDragStart={(e) => {
                          e.dataTransfer?.setData(CUSTOM_NODE_DRAG_MIME, def.id);
                          e.dataTransfer?.setData('text/plain', `custom:${def.id}`);
                          if (e.dataTransfer) {
                            e.dataTransfer.effectAllowed = 'copy';
                          }
                        }}
                        style={{ borderLeftColor: accent }}
                        className="group flex cursor-grab flex-col gap-1.5 rounded-[var(--rh-radius-sm)] border border-l-[3px] border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1.5 transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-bg-surface)] active:cursor-grabbing"
                        data-testid={`palette-custom-${def.id}`}
                        title={desc}
                      >
                        <div className="flex items-start justify-between gap-1.5">
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1">
                              <span
                                className="truncate text-[11.5px] font-medium text-[var(--rh-text-primary)]"
                                title={title}
                              >
                                {title}
                              </span>
                            </div>
                            {desc && (
                              <p className="mt-0.5 line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                {desc}
                              </p>
                            )}
                          </div>
                          {onAddCustomNode && (
                            <Button
                              size="xs"
                              variant="outline"
                              aria-label={`${t('workflow.palette.addLabel')} ${title}`}
                              data-testid={`palette-add-custom-${def.id}`}
                              className="mt-0.5 shrink-0"
                              onClick={() => onAddCustomNode(def)}
                            >
                              <PlusIcon className="h-3 w-3" />
                            </Button>
                          )}
                        </div>

                        <div className="flex flex-wrap items-center gap-1">
                          <Badge
                            variant={originMeta.variant}
                            className="px-1.5 py-0 text-[9.5px]"
                          >
                            {originMeta.label}
                          </Badge>
                          <span className="inline-flex max-w-[148px] items-center gap-1 rounded-[5px] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-surface)] px-1.5 py-0 text-[9.5px] text-[var(--rh-text-secondary)]">
                            <CustomSourceKindIcon
                              kind={sourceInfo.kind}
                              className="h-2.5 w-2.5 shrink-0"
                            />
                            <span className="shrink-0">{sourceInfo.label}</span>
                            {sourceInfo.detail && (
                              <>
                                <span aria-hidden="true">·</span>
                                <span
                                  className={cn(
                                    'truncate',
                                    !hasCjk(sourceInfo.detail) && 'mono text-[9px]',
                                  )}
                                >
                                  {!hasCjk(sourceInfo.detail)
                                    ? stripCjkInMono(sourceInfo.detail)
                                    : sourceInfo.detail}
                                </span>
                              </>
                            )}
                          </span>
                          <Badge variant={riskMeta.variant} className="px-1.5 py-0 text-[9.5px]">
                            {riskMeta.label}
                          </Badge>
                        </div>

                        {hasRowActions && (
                          <div className="flex items-center justify-end gap-0.5 border-t border-[var(--rh-border-subtle)]/70 pt-1">
                            {onEditCustomNode && (
                              <Button
                                size="xs"
                                variant="ghost"
                                className="h-5 w-5 p-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                                aria-label={`${tCanvas(locale, 'workflow.custom.action.edit', '编辑节点', 'Edit node')} ${title}`}
                                title={tCanvas(
                                  locale,
                                  'workflow.custom.action.edit',
                                  '查看 / 编辑脚本来源',
                                  'Inspect / Edit script source',
                                )}
                                data-testid={`palette-edit-custom-${def.id}`}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onEditCustomNode(def);
                                }}
                              >
                                <PencilIcon className="h-3 w-3" />
                              </Button>
                            )}
                            {onDuplicateCustomNode && (
                              <Button
                                size="xs"
                                variant="ghost"
                                className="h-5 w-5 p-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                                aria-label={`${tCanvas(locale, 'workflow.custom.action.duplicate', '复制为自定义节点', 'Duplicate node')} ${title}`}
                                title={tCanvas(
                                  locale,
                                  'workflow.custom.action.duplicate',
                                  '复制节点',
                                  'Duplicate',
                                )}
                                data-testid={`palette-duplicate-custom-${def.id}`}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onDuplicateCustomNode(def);
                                }}
                              >
                                <CopyIcon className="h-3 w-3" />
                              </Button>
                            )}
                            {onExportCustomNode && (
                              <Button
                                size="xs"
                                variant="ghost"
                                className="h-5 w-5 p-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]"
                                aria-label={`${tCanvas(locale, 'workflow.custom.action.export', '导出 JSON', 'Export JSON')} ${title}`}
                                title={tCanvas(
                                  locale,
                                  'workflow.custom.action.export',
                                  '导出 JSON',
                                  'Export JSON',
                                )}
                                data-testid={`palette-export-custom-${def.id}`}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onExportCustomNode(def);
                                }}
                              >
                                <DownloadIcon className="h-3 w-3" />
                              </Button>
                            )}
                            {def.origin === 'official'
                              ? onResetOfficialCustomNode && (
                                  <Button
                                    size="xs"
                                    variant="ghost"
                                    className="h-5 w-5 p-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-warning)]"
                                    aria-label={`${tCanvas(locale, 'workflow.custom.action.resetOfficial', '恢复官方默认', 'Reset to official default')} ${title}`}
                                    title={tCanvas(
                                      locale,
                                      'workflow.custom.action.resetOfficial',
                                      '一键恢复官方默认',
                                      'Reset to official default',
                                    )}
                                    data-testid={`palette-reset-custom-${def.id}`}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      onResetOfficialCustomNode(def);
                                    }}
                                  >
                                    <RotateCcwIcon className="h-3 w-3" />
                                  </Button>
                                )
                              : onDeleteCustomNode && (
                                  <Button
                                    size="xs"
                                    variant="ghost"
                                    className="h-5 w-5 p-0 text-[var(--rh-text-muted)] hover:text-[var(--rh-danger)]"
                                    aria-label={`${tCanvas(locale, 'workflow.custom.action.delete', '删除自定义节点', 'Delete custom node')} ${title}`}
                                    title={tCanvas(
                                      locale,
                                      'workflow.custom.action.delete',
                                      '删除',
                                      'Delete',
                                    )}
                                    data-testid={`palette-delete-custom-${def.id}`}
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      onDeleteCustomNode(def);
                                    }}
                                  >
                                    <Trash2Icon className="h-3 w-3" />
                                  </Button>
                                )}
                          </div>
                        )}
                      </div>
                    );
                  })
                )}
              </section>
            )}

            {/* Tier 2: Secondary Collapsible Core Engine Primitives */}
            {totalBlockMatches > 0 && (
              <Collapsible
                open={effectiveCoreOpen}
                onOpenChange={(nextOpen) => {
                  userToggledCoreRef.current = true;
                  setCoreOpen(nextOpen);
                }}
                data-testid="palette-core-tier"
              >
                <CollapsibleTrigger
                  data-testid="palette-core-primitives-toggle"
                  className="flex w-full items-center justify-between rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-2 py-1.5 text-left text-[11px] font-semibold text-[var(--rh-text-secondary)] transition-colors hover:border-[var(--rh-border-default)] hover:text-[var(--rh-text-primary)]"
                >
                  <span className="flex min-w-0 items-center gap-1.5">
                    <ChevronRightIcon
                      className={cn(
                        'h-3.5 w-3.5 shrink-0 transition-transform duration-150',
                        effectiveCoreOpen && 'rotate-90',
                      )}
                    />
                    <span className="truncate">
                      {tCanvas(
                        locale,
                        'workflow.palette.corePrimitivesTitle',
                        '底层通用原语',
                        'Core Engine Primitives',
                      )}
                    </span>
                  </span>
                  <span className="mono shrink-0 text-[10px] text-[var(--rh-text-muted)]">
                    {totalBlockMatches}
                  </span>
                </CollapsibleTrigger>

                <CollapsiblePanel className="pt-2">
                  <div className="flex flex-col gap-3">
                    {CATEGORY_ORDER.map((cat) => {
                      const list = filteredByCat.get(cat) ?? [];
                      if (list.length === 0) return null;
                      return (
                        <div
                          key={cat}
                          className="flex flex-col gap-1.5"
                          data-testid={`palette-cat-${cat}`}
                        >
                          <div className="px-1 text-[10.5px] font-semibold text-[var(--rh-text-muted)]">
                            {catLabel(cat)}
                          </div>
                          {list.map((block) => {
                            const title = sanitizeInternalIdentifiers(
                              isZh ? block.titleZh : block.titleEn,
                              locale,
                            );
                            const summary = sanitizeInternalIdentifiers(
                              isZh ? block.summaryZh : block.summaryEn,
                              locale,
                            );
                            const accent = targetAccentColor(block.target, block.type);

                            return (
                              <div
                                key={block.type}
                                draggable
                                onDragStart={(e) => {
                                  e.dataTransfer?.setData(BLOCK_DRAG_MIME, block.type);
                                  e.dataTransfer?.setData(BLOCK_DRAG_MIME_LEGACY, block.type);
                                  e.dataTransfer?.setData('text/plain', block.type);
                                  if (e.dataTransfer) {
                                    e.dataTransfer.effectAllowed = 'copy';
                                  }
                                }}
                                style={{ borderLeftColor: accent }}
                                className="group flex cursor-grab items-start justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-l-[3px] border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2 py-1.5 transition-colors hover:border-[var(--rh-primary)] hover:bg-[var(--rh-bg-surface)] active:cursor-grabbing"
                                data-testid={`palette-block-${block.type}`}
                                title={summary}
                              >
                                <div className="min-w-0 flex-1">
                                  <div className="flex items-center gap-1">
                                    <span className="mono shrink-0 text-[9.5px] font-semibold text-[var(--rh-text-muted)]">
                                      {stripCjkInMono(block.code)}
                                    </span>
                                    <span className="truncate text-[11.5px] font-medium text-[var(--rh-text-primary)]">
                                      {title}
                                    </span>
                                  </div>
                                  {summary && (
                                    <p className="mt-0.5 line-clamp-1 text-[10.5px] text-[var(--rh-text-muted)]">
                                      {summary}
                                    </p>
                                  )}
                                  <div className="mt-1 flex flex-wrap items-center gap-1">
                                    <Badge
                                      variant={riskBadgeVariant(block.riskBadge)}
                                      className="px-1.5 py-0 text-[9.5px]"
                                    >
                                      {riskLabel(block.riskBadge)}
                                    </Badge>
                                    <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                                      {targetDisplayLabel(locale, block.target)}
                                    </Badge>
                                    {block.isContainer && (
                                      <Badge
                                        variant="primary"
                                        className="gap-0.5 px-1.5 py-0 text-[9.5px]"
                                      >
                                        <LayersIcon className="h-2.5 w-2.5" />
                                        <span>
                                          {tCanvas(
                                            locale,
                                            'workflow.canvas.containerBadge',
                                            '批量容器',
                                            'Group',
                                          )}
                                        </span>
                                      </Badge>
                                    )}
                                    {block.isSubVariant && (
                                      <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                                        {t('workflow.palette.subVariant')}
                                      </Badge>
                                    )}
                                  </div>
                                </div>
                                <Button
                                  size="xs"
                                  variant="outline"
                                  aria-label={`${t('workflow.palette.addLabel')} ${title}`}
                                  data-testid={`palette-add-${block.type}`}
                                  className="mt-0.5 shrink-0"
                                  onClick={() => onAddBlock(block)}
                                >
                                  <PlusIcon className="h-3 w-3" />
                                </Button>
                              </div>
                            );
                          })}
                        </div>
                      );
                    })}
                  </div>
                </CollapsiblePanel>
              </Collapsible>
            )}
          </div>
        )}
      </ScrollArea>
    </aside>
  );
}
