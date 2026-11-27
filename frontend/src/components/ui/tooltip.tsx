import { Tooltip as TooltipPrimitive } from '@base-ui/react/tooltip';
import type * as React from 'react';
import { cn } from './cn';

export const TooltipProvider = TooltipPrimitive.Provider;
export const Tooltip = TooltipPrimitive.Root;
export const TooltipTrigger = TooltipPrimitive.Trigger;

export function TooltipPopup({
  className,
  children,
  side = 'right',
  sideOffset = 6,
  ...props
}: TooltipPrimitive.Popup.Props & {
  side?: TooltipPrimitive.Positioner.Props['side'];
  sideOffset?: number;
}): React.ReactElement {
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Positioner side={side} sideOffset={sideOffset} className="z-50">
        <TooltipPrimitive.Popup
          data-slot="tooltip-popup"
          className={cn(
            'rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-2 py-1 text-[11.5px] font-medium text-[var(--rh-text-primary)] shadow-[var(--rh-shadow-card)] outline-none',
            className,
          )}
          {...props}
        >
          {children}
        </TooltipPrimitive.Popup>
      </TooltipPrimitive.Positioner>
    </TooltipPrimitive.Portal>
  );
}
