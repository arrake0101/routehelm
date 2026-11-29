import { Menu as MenuPrimitive } from '@base-ui/react/menu';
import type * as React from 'react';
import { cn } from './cn';

export const Menu = MenuPrimitive.Root;
export const MenuTrigger = MenuPrimitive.Trigger;

export function MenuPopup({
  className,
  children,
  side = 'bottom',
  align = 'end',
  sideOffset = 4,
  ...props
}: MenuPrimitive.Popup.Props & {
  side?: MenuPrimitive.Positioner.Props['side'];
  align?: MenuPrimitive.Positioner.Props['align'];
  sideOffset?: number;
}): React.ReactElement {
  return (
    <MenuPrimitive.Portal>
      <MenuPrimitive.Positioner side={side} align={align} sideOffset={sideOffset} className="z-50">
        <MenuPrimitive.Popup
          data-slot="menu-popup"
          data-rh-control="menu"
          className={cn(
            'min-w-[160px] rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-1 text-[12px] text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-modal)] outline-none',
            className,
          )}
          {...props}
        >
          {children}
        </MenuPrimitive.Popup>
      </MenuPrimitive.Positioner>
    </MenuPrimitive.Portal>
  );
}

export function MenuItem({
  className,
  variant = 'default',
  ...props
}: MenuPrimitive.Item.Props & { variant?: 'default' | 'danger' }): React.ReactElement {
  return (
    <MenuPrimitive.Item
      data-slot="menu-item"
      className={cn(
        'flex cursor-pointer items-center gap-2 rounded-[var(--rh-radius-sm)] px-2.5 py-1.5 text-[12px] outline-none select-none data-[highlighted]:bg-[var(--rh-bg-muted)] data-[disabled]:cursor-not-allowed data-[disabled]:text-[var(--rh-text-muted)] data-[disabled]:data-[highlighted]:bg-transparent',
        variant === 'danger' && 'text-[var(--rh-danger)]',
        className,
      )}
      {...props}
    />
  );
}

export function MenuSeparator({
  className,
  ...props
}: MenuPrimitive.Separator.Props): React.ReactElement {
  return (
    <MenuPrimitive.Separator
      data-slot="menu-separator"
      className={cn('my-1 h-px bg-[var(--rh-border-subtle)]', className)}
      {...props}
    />
  );
}
