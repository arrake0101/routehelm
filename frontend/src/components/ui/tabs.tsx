import { Tabs as TabsPrimitive } from '@base-ui/react/tabs';
import type * as React from 'react';
import { cn } from './cn';

export const Tabs = TabsPrimitive.Root;

export function TabsList({
  className,
  variant = 'segmented',
  ...props
}: TabsPrimitive.List.Props & { variant?: 'segmented' | 'underline' }): React.ReactElement {
  return (
    <TabsPrimitive.List
      data-slot="tabs-list"
      className={cn(
        variant === 'segmented'
          ? 'inline-flex flex-wrap items-center gap-0.5 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-muted)] p-0.5'
          : 'flex flex-wrap items-center gap-1 border-b border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3.5',
        className,
      )}
      {...props}
    />
  );
}

export function TabsTab({
  className,
  variant = 'segmented',
  ...props
}: TabsPrimitive.Tab.Props & { variant?: 'segmented' | 'underline' }): React.ReactElement {
  return (
    <TabsPrimitive.Tab
      data-slot="tabs-tab"
      className={cn(
        variant === 'segmented'
          ? 'cursor-pointer rounded-[4px] border-0 bg-transparent px-2.5 py-1 text-[11.5px] font-medium text-[var(--rh-text-secondary)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] data-[active]:bg-[var(--rh-bg-surface)] data-[active]:text-[var(--rh-text-primary)] data-[active]:shadow-[var(--rh-shadow-card)]'
          : 'cursor-pointer border-b-2 border-transparent bg-transparent px-2.5 py-2 text-[12.5px] font-medium text-[var(--rh-text-secondary)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] data-[active]:border-[var(--rh-primary)] data-[active]:text-[var(--rh-brand-text)]',
        className,
      )}
      {...props}
    />
  );
}

export function TabsPanel({
  className,
  ...props
}: TabsPrimitive.Panel.Props): React.ReactElement {
  return (
    <TabsPrimitive.Panel
      data-slot="tabs-panel"
      className={cn('min-w-0 outline-none', className)}
      {...props}
    />
  );
}
