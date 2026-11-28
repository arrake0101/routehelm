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
import { translate } from '@/lib/i18n';

export interface CommandPaletteProps {
  open: boolean;
  locale: string;
  onOpenChange: (open: boolean) => void;
  onExecuteAction: (action: string) => void;
}

export function CommandPalette({
  open,
  locale,
  onOpenChange,
  onExecuteAction,
}: CommandPaletteProps): React.ReactElement {
  const [query, setQuery] = useState('');
  const [items, setItems] = useState<PaletteItem[]>([]);
  const inputRef = useRef<HTMLInputElement>(null);
  const t = (k: string) => translate(locale, k);

  useEffect(() => {
    if (!open) {
      setQuery('');
      return;
    }
    inputRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    void ShellApi.searchCommandPalette(query)
      .then((res) => {
        if (!cancelled) setItems(res);
      })
      .catch(() => {
        if (!cancelled) setItems([]);
      });
    return () => {
      cancelled = true;
    };
  }, [open, query]);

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
              aria-label={t('core.shell.palette.placeholder')}
              placeholder={t('core.shell.palette.placeholder')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  e.stopPropagation();
                  if (!e.nativeEvent.isComposing && items.length > 0) {
                    onExecuteAction(items[0].action);
                    onOpenChange(false);
                  }
                }
              }}
              className="pl-8"
              data-testid="palette-input"
            />
          </div>

          <div className="flex max-h-[300px] flex-col gap-1 overflow-y-auto">
            {items.length === 0 ? (
              <div className="py-6 text-center text-[12px] text-[var(--rh-text-muted)]">
                {t('core.shell.palette.empty')}
              </div>
            ) : (
              items.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  aria-label={item.title}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      e.stopPropagation();
                      if (!e.nativeEvent.isComposing) {
                        onExecuteAction(item.action);
                        onOpenChange(false);
                      }
                    }
                  }}
                  onClick={(e) => {
                    e.stopPropagation();
                    onExecuteAction(item.action);
                    onOpenChange(false);
                  }}
                  className="flex w-full cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] border border-transparent px-2.5 py-2 text-left hover:border-[var(--rh-border-subtle)] hover:bg-[var(--rh-bg-subtle)]"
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
                    <Badge variant="neutral">{item.group}</Badge>
                    {item.shortcut && <span className="mono text-[11px] text-[var(--rh-text-muted)]">{item.shortcut}</span>}
                  </div>
                </button>
              ))
            )}
          </div>
        </div>
      </DialogPopup>
    </Dialog>
  );
}
