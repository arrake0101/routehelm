import { ScrollArea as ScrollAreaPrimitive } from '@base-ui/react/scroll-area';
import type * as React from 'react';
import { cn } from './cn';

export function ScrollArea({
  className,
  children,
  horizontal = false,
  ...props
}: ScrollAreaPrimitive.Root.Props & { horizontal?: boolean }): React.ReactElement {
  return (
    <ScrollAreaPrimitive.Root
      data-slot="scroll-area"
      className={cn('relative min-h-0 min-w-0 overflow-hidden', className)}
      {...props}
    >
      <ScrollAreaPrimitive.Viewport
        className={cn(
          'h-full w-full rounded-[inherit] outline-none',
          horizontal ? 'overflow-auto' : 'overflow-y-auto overflow-x-hidden',
        )}
      >
        <ScrollAreaPrimitive.Content
          className={cn('min-w-0', !horizontal && 'w-full max-w-full')}
          style={horizontal ? undefined : { minWidth: 0, width: '100%', maxWidth: '100%' }}
        >
          {children}
        </ScrollAreaPrimitive.Content>
      </ScrollAreaPrimitive.Viewport>
      <ScrollBar orientation="vertical" />
      {horizontal && <ScrollBar orientation="horizontal" />}
      <ScrollAreaPrimitive.Corner />
    </ScrollAreaPrimitive.Root>
  );
}

export function ScrollBar({
  className,
  orientation = 'vertical',
  ...props
}: ScrollAreaPrimitive.Scrollbar.Props): React.ReactElement {
  return (
    <ScrollAreaPrimitive.Scrollbar
      orientation={orientation}
      className={cn(
        'flex touch-none p-0.5 select-none',
        orientation === 'vertical' ? 'w-2' : 'h-2 flex-col',
        className,
      )}
      {...props}
    >
      <ScrollAreaPrimitive.Thumb className="relative flex-1 rounded-full bg-[var(--rh-border-strong)]" />
    </ScrollAreaPrimitive.Scrollbar>
  );
}
