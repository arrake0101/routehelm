import { SearchIcon } from 'lucide-react';
import type * as React from 'react';
import { useEffect, useRef, useState } from 'react';
import {
  Badge,
  Dialog,
  DialogDescription,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
} from '@/components/ui';
import { ShellApi, type PaletteItem } from '@/lib/bridge';
import { stripCjkInMono, translate } from '@/lib/i18n';

export interface CommandPaletteProps {
  open: boolean;
  locale: string;
  onOpenChange: (open: boolean) => void;
  onExecuteAction: (action: string) => void;
}

const PALETTE_GROUP_KEYS: Record<string, string> = {
  navigation: 'core.shell.palette.group.navigation',
  action: 'core.shell.palette.group.action',
  workflow: 'core.shell.palette.group.workflow',
  settings: 'core.shell.palette.group.settings',
  host: 'core.shell.palette.group.host',
};

export function CommandPalette({
  open,
  locale,
  onOpenChange,
  onExecuteAction,
}: CommandPaletteProps): React.ReactElement {
  const [query, setQuery] = useState('');
  const [items, setItems] = useState<PaletteItem[]>([]);
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const itemRefs = useRef<Array<HTMLDivElement | null>>([]);
  const t = (k: string) => translate(locale, k);

  const groupLabel = (group: string) => {
    const key = PALETTE_GROUP_KEYS[group.toLowerCase()];
    return key ? t(key) : group;
  };

  useEffect(() => {
    if (!open) {
      setQuery('');
      setActiveIndex(0);
      return;
    }
    setActiveIndex(0);
    inputRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    void ShellApi.searchCommandPalette(query)
      .then((res) => {
        if (!cancelled) {
          setItems(res);
          setActiveIndex(0);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setItems([]);
          setActiveIndex(0);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [open, query]);

  useEffect(() => {
    const el = itemRefs.current[activeIndex];
    if (el && typeof el.scrollIntoView === 'function') {
      el.scrollIntoView({ block: 'nearest' });
    }
  }, [activeIndex, items]);

  const executeItem = (item: PaletteItem | undefined) => {
    if (!item) return;
    onExecuteAction(item.action);
    onOpenChange(false);
  };

  const activeItem = items[activeIndex];

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogPopup closeLabel={t('core.shell.palette.close')} className="max-w-[540px]">
        <DialogHeader>
          <DialogTitle>{t('core.shell.nav.palette')}</DialogTitle>
          <DialogDescription>{t('core.shell.palette.placeholder')}</DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-2.5 p-3">
          <div className="relative flex items-center">
            <SearchIcon className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-[var(--rh-text-muted)]" />
            <Input
              ref={inputRef}
              autoFocus
              role="combobox"
              aria-expanded={open}
              aria-controls="command-palette-listbox"
              aria-activedescendant={activeItem ? `palette-option-${activeIndex}` : undefined}
              aria-label={t('core.shell.palette.placeholder')}
              placeholder={t('core.shell.palette.placeholder')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'ArrowDown') {
                  e.preventDefault();
                  e.stopPropagation();
                  if (items.length > 0) {
                    setActiveIndex((prev) => (prev + 1) % items.length);
                  }
                  return;
                }
                if (e.key === 'ArrowUp') {
                  e.preventDefault();
                  e.stopPropagation();
                  if (items.length > 0) {
                    setActiveIndex((prev) => (prev - 1 + items.length) % items.length);
                  }
                  return;
                }
                if (e.key === 'Enter') {
                  e.preventDefault();
                  e.stopPropagation();
                  if (!e.nativeEvent.isComposing && items.length > 0) {
                    executeItem(items[activeIndex] ?? items[0]);
                  }
                }
              }}
              className="pl-8"
              data-testid="palette-input"
            />
          </div>

          <div
            id="command-palette-listbox"
            role="listbox"
            aria-label={t('core.shell.nav.palette')}
            className="flex max-h-[300px] flex-col gap-1 overflow-y-auto"
          >
            {items.length === 0 ? (
              <div className="py-6 text-center text-[12px] text-[var(--rh-text-muted)]">
                {t('core.shell.palette.empty')}
              </div>
            ) : (
              items.map((item, idx) => {
                const isActive = idx === activeIndex;
                return (
                  <div
                    key={item.id}
                    id={`palette-option-${idx}`}
                    ref={(el) => {
                      itemRefs.current[idx] = el;
                    }}
                    role="option"
                    aria-selected={isActive}
                  >
                    <button
                      type="button"
                      aria-label={item.title}
                      data-active={isActive ? 'true' : undefined}
                      onMouseEnter={() => setActiveIndex(idx)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          e.stopPropagation();
                          if (!e.nativeEvent.isComposing) {
                            executeItem(item);
                          }
                        }
                      }}
                      onClick={(e) => {
                        e.stopPropagation();
                        executeItem(item);
                      }}
                      className={
                        isActive
                          ? 'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-primary-border)] bg-[var(--rh-primary-soft)] px-2.5 py-2 text-left'
                          : 'flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-2 text-left hover:border-[var(--rh-border-subtle)] hover:bg-[var(--rh-bg-subtle)]'
                      }
                    >
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-[12.5px] font-medium text-[var(--rh-text-primary)]">
                          {item.title}
                        </div>
                        <div className="truncate text-[11.5px] text-[var(--rh-text-muted)]">
                          {item.subtitle}
                        </div>
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5">
                        <Badge variant="neutral">{groupLabel(item.group)}</Badge>
                        {item.shortcut && (
                          <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                            {stripCjkInMono(item.shortcut)}
                          </span>
                        )}
                      </div>
                    </button>
                  </div>
                );
              })
            )}
          </div>
        </div>
      </DialogPopup>
    </Dialog>
  );
}
