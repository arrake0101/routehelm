import { Dialog as DialogPrimitive } from '@base-ui/react/dialog';
import { XIcon } from 'lucide-react';
import type * as React from 'react';
import { cn } from './cn';

export const Sheet = DialogPrimitive.Root;
export const SheetTrigger = DialogPrimitive.Trigger;
export const SheetClose = DialogPrimitive.Close;

export function SheetPopup({
  className,
  children,
  side = 'right',
  closeLabel = 'Close panel',
  ...props
}: DialogPrimitive.Popup.Props & {
  side?: 'right' | 'left';
  closeLabel?: string;
}): React.ReactElement {
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Backdrop className="fixed inset-0 z-50 bg-black/45" />
      <DialogPrimitive.Viewport className="fixed inset-0 z-50 flex justify-end">
        <DialogPrimitive.Popup
          data-slot="sheet-popup"
          className={cn(
            'relative flex h-full w-full max-w-[400px] flex-col border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-drawer)] outline-none',
            side === 'right' ? 'ml-auto border-l' : 'mr-auto border-r',
            className,
          )}
          {...props}
        >
          {children}
          <DialogPrimitive.Close
            aria-label={closeLabel}
            className="absolute top-2.5 right-2.5 inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-[var(--rh-radius-sm)] text-[var(--rh-text-secondary)] hover:bg-[var(--rh-bg-muted)]"
          >
            <XIcon className="h-4 w-4" />
          </DialogPrimitive.Close>
        </DialogPrimitive.Popup>
      </DialogPrimitive.Viewport>
    </DialogPrimitive.Portal>
  );
}

export function SheetHeader({
  className,
  ...props
}: React.ComponentProps<'div'>): React.ReactElement {
  return (
    <div
      className={cn(
        'border-b border-[var(--rh-border-subtle)] px-4 py-3 pr-10',
        className,
      )}
      {...props}
    />
  );
}

export function SheetTitle({
  className,
  ...props
}: DialogPrimitive.Title.Props): React.ReactElement {
  return (
    <DialogPrimitive.Title
      className={cn('m-0 text-[13.5px] font-semibold text-[var(--rh-text-primary)]', className)}
      {...props}
    />
  );
}
