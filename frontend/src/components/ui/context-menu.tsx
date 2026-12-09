import { ContextMenu as ContextMenuPrimitive } from '@base-ui/react/context-menu';
import type * as React from 'react';
import { cn } from './cn';

export const ContextMenu = ContextMenuPrimitive.Root;
export const ContextMenuTrigger = ContextMenuPrimitive.Trigger;

export function ContextMenuPopup({
  className,
  children,
  ...props
}: ContextMenuPrimitive.Popup.Props): React.ReactElement {
  return (
    <ContextMenuPrimitive.Portal>
      <ContextMenuPrimitive.Positioner className="z-50">
        <ContextMenuPrimitive.Popup
          data-slot="context-menu-popup"
          data-rh-control="context-menu"
          className={cn(
            'min-w-[168px] rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1 text-[12px] text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-modal)] outline-none',
            className,
          )}
          {...props}
        >
          {children}
        </ContextMenuPrimitive.Popup>
      </ContextMenuPrimitive.Positioner>
    </ContextMenuPrimitive.Portal>
  );
}

export function ContextMenuItem({
  className,
  variant = 'default',
  ...props
}: ContextMenuPrimitive.Item.Props & { variant?: 'default' | 'danger' }): React.ReactElement {
  return (
    <ContextMenuPrimitive.Item
      data-slot="context-menu-item"
      className={cn(
        'flex cursor-pointer items-center gap-2 rounded-[var(--rh-radius-sm)] px-2.5 py-1.5 text-[12px] outline-none select-none data-[highlighted]:bg-[var(--rh-bg-muted)] data-[disabled]:cursor-not-allowed data-[disabled]:text-[var(--rh-text-muted)] data-[disabled]:opacity-55 data-[disabled]:data-[highlighted]:bg-transparent',
        variant === 'danger' && 'text-[var(--rh-danger)]',
        className,
      )}
      {...props}
    />
  );
}

export function ContextMenuSeparator({
  className,
  ...props
}: ContextMenuPrimitive.Separator.Props): React.ReactElement {
  return (
    <ContextMenuPrimitive.Separator
      data-slot="context-menu-separator"
      className={cn('my-1 h-px bg-[var(--rh-border-subtle)]', className)}
      {...props}
    />
  );
}
