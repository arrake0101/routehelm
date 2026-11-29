import { Select as SelectPrimitive } from '@base-ui/react/select';
import { CheckIcon, ChevronsUpDownIcon } from 'lucide-react';
import type * as React from 'react';
import { cn } from './cn';

export const Select = SelectPrimitive.Root;
export const SelectValue = SelectPrimitive.Value;

export function SelectTrigger({
  className,
  children,
  'aria-label': ariaLabel,
  ...props
}: SelectPrimitive.Trigger.Props & { 'aria-label'?: string }): React.ReactElement {
  return (
    <SelectPrimitive.Trigger
      aria-label={ariaLabel}
      data-slot="select-trigger"
      data-rh-control="select"
      className={cn(
        'inline-flex h-8 w-full min-w-0 cursor-pointer items-center justify-between gap-1.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-input)] px-2.5 text-[12.5px] font-normal text-[var(--rh-text-primary)] transition-colors outline-none hover:border-[var(--rh-border-strong)] focus-visible:border-[var(--rh-primary)] focus-visible:ring-2 focus-visible:ring-[var(--rh-primary-border)] disabled:pointer-events-none disabled:opacity-55',
        className,
      )}
      {...props}
    >
      <span className="min-w-0 flex-1 truncate text-left">{children}</span>
      <SelectPrimitive.Icon className="shrink-0 text-[var(--rh-text-muted)]">
        <ChevronsUpDownIcon className="h-3.5 w-3.5" />
      </SelectPrimitive.Icon>
    </SelectPrimitive.Trigger>
  );
}

export function SelectPopup({
  className,
  children,
  ...props
}: SelectPrimitive.Popup.Props): React.ReactElement {
  return (
    <SelectPrimitive.Portal>
      <SelectPrimitive.Positioner sideOffset={4} className="z-50">
        <SelectPrimitive.Popup
          data-slot="select-popup"
          className={cn(
            'max-h-[260px] min-w-[var(--anchor-width)] overflow-y-auto rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1 text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-modal)] outline-none',
            className,
          )}
          {...props}
        >
          {children}
        </SelectPrimitive.Popup>
      </SelectPrimitive.Positioner>
    </SelectPrimitive.Portal>
  );
}

export function SelectItem({
  className,
  children,
  ...props
}: SelectPrimitive.Item.Props): React.ReactElement {
  return (
    <SelectPrimitive.Item
      data-slot="select-item"
      className={cn(
        'flex cursor-pointer items-center justify-between gap-2 rounded-[var(--rh-radius-sm)] px-2 py-1.5 text-[12.5px] outline-none select-none data-[highlighted]:bg-[var(--rh-bg-muted)] data-[selected]:font-medium data-[selected]:text-[var(--rh-brand-text)]',
        className,
      )}
      {...props}
    >
      <SelectPrimitive.ItemText className="min-w-0 truncate">{children}</SelectPrimitive.ItemText>
      <SelectPrimitive.ItemIndicator className="shrink-0 text-[var(--rh-primary)]">
        <CheckIcon className="h-3.5 w-3.5" />
      </SelectPrimitive.ItemIndicator>
    </SelectPrimitive.Item>
  );
}
