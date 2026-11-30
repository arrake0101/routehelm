import { LayersIcon, PlusIcon, SearchIcon } from 'lucide-react';
import type * as React from 'react';
import { useMemo, useState } from 'react';
import { Badge, Button, Input, ScrollArea } from '@/components/ui';
import { stripCjkInMono, translate } from '@/lib/i18n';
import type { BlockMeta, WorkflowCategory } from '@/lib/workflow-types';
import { BLOCK_DRAG_MIME, BLOCK_DRAG_MIME_LEGACY } from './flowAdapter';
import { targetAccentColor, targetDisplayLabel, tCanvas } from './WorkflowBlockNode';
import { formatWorkflowText, isZhLocale, sanitizeInternalIdentifiers } from './workflowLocalization';

export interface BlockPaletteDrawerProps {
  locale: string;
  blocks: BlockMeta[];
  onAddBlock: (block: BlockMeta) => void;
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
}: BlockPaletteDrawerProps): React.ReactElement {
  const t = (k: string) => translate(locale, k);
  const isZh = isZhLocale(locale);
  const [query, setQuery] = useState('');

  const { filteredByCat, totalMatches } = useMemo(() => {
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
    return { filteredByCat: map, totalMatches: count };
  }, [blocks, query]);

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
              translate(locale, 'workflow.palette.stepsCount', { count: blocks.length }),
              { count: blocks.length },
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
            {CATEGORY_ORDER.map((cat) => {
              const list = filteredByCat.get(cat) ?? [];
              if (list.length === 0) return null;
              return (
                <div key={cat} className="flex flex-col gap-1.5" data-testid={`palette-cat-${cat}`}>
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
                            <Badge variant={riskBadgeVariant(block.riskBadge)} className="px-1.5 py-0 text-[9.5px]">
                              {riskLabel(block.riskBadge)}
                            </Badge>
                            <Badge variant="neutral" className="px-1.5 py-0 text-[9.5px]">
                              {targetDisplayLabel(locale, block.target)}
                            </Badge>
                            {block.isContainer && (
                              <Badge variant="primary" className="gap-0.5 px-1.5 py-0 text-[9.5px]">
                                <LayersIcon className="h-2.5 w-2.5" />
                                <span>
                                  {tCanvas(locale, 'workflow.canvas.containerBadge', '批量容器', 'Group')}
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
        )}
      </ScrollArea>
    </aside>
  );
}
