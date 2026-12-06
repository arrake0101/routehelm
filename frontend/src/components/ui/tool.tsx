import { ChevronDownIcon, ChevronRightIcon } from 'lucide-react';
import * as React from 'react';
import { createContext, useCallback, useContext, useMemo, useState } from 'react';
import { cn } from './cn';
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from './collapsible';

export type ToolContainerStatus = 'idle' | 'running' | 'completed' | 'error';

interface ToolContextValue {
  open: boolean;
  setOpen: (next: boolean) => void;
  status: ToolContainerStatus;
}

const ToolContext = /*#__PURE__*/ createContext<ToolContextValue>({
  open: false,
  setOpen: () => {},
  status: 'idle',
});

export function useToolContext(): ToolContextValue {
  return useContext(ToolContext);
}

export interface ToolProps extends React.HTMLAttributes<HTMLDivElement> {
  /** Controlled open state; always defaults collapsed (`false`) when uncontrolled */
  open?: boolean;
  /** Initial open state when uncontrolled (default false per #227) */
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  status?: ToolContainerStatus;
  children: React.ReactNode;
}

/**
 * Tool — authentic prompt-kit compound primitive built on Route A Base UI
 * Collapsible + `--rh-*` tokens. Always defaults collapsed (`open = false`)
 * with lazy content mounting for zero-lag streaming inside 376px drawers.
 */
export function Tool({
  open: controlledOpen,
  defaultOpen = false,
  onOpenChange,
  status = 'idle',
  className,
  children,
  ...props
}: ToolProps): React.ReactElement {
  const [uncontrolledOpen, setUncontrolledOpen] = useState<boolean>(defaultOpen);
  const isControlled = controlledOpen !== undefined;
  const open = isControlled ? controlledOpen : uncontrolledOpen;

  const handleOpenChange = useCallback(
    (next: boolean) => {
      if (!isControlled) {
        setUncontrolledOpen(next);
      }
      onOpenChange?.(next);
    },
    [isControlled, onOpenChange],
  );

  const ctx = useMemo<ToolContextValue>(
    () => ({ open, setOpen: handleOpenChange, status }),
    [open, handleOpenChange, status],
  );

  return (
    <ToolContext.Provider value={ctx}>
      <Collapsible open={open} onOpenChange={handleOpenChange}>
        <div
          data-slot="tool"
          data-rh-control="tool"
          data-tool-status={status}
          className={cn(
            'min-w-0 w-full max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border transition-colors duration-150 motion-reduce:transition-none',
            status === 'running'
              ? 'border-[var(--rh-primary-border)]/75 bg-[var(--rh-primary-soft)]/30'
              : status === 'error'
                ? 'border-[var(--rh-danger-border)]/75 bg-[var(--rh-bg-subtle)]/75'
                : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/75',
            className,
          )}
          {...props}
        >
          {children}
        </div>
      </Collapsible>
    </ToolContext.Provider>
  );
}

export interface ToolHeaderProps
  extends React.ComponentPropsWithoutRef<typeof CollapsibleTrigger> {
  /** Show trailing chevron indicator automatically (default true) */
  showChevron?: boolean;
}

export function ToolHeader({
  showChevron = true,
  className,
  children,
  ...props
}: ToolHeaderProps): React.ReactElement {
  const { open } = useToolContext();
  return (
    <CollapsibleTrigger
      data-slot="tool-header"
      className={cn(
        'flex w-full min-w-0 items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11.5px] text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]',
        className,
      )}
      {...props}
    >
      <span className="flex min-w-0 flex-1 items-center gap-1.5">{children}</span>
      {showChevron &&
        (open ? (
          <ChevronDownIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
        ) : (
          <ChevronRightIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" aria-hidden="true" />
        ))}
    </CollapsibleTrigger>
  );
}

export interface ToolContentProps
  extends React.ComponentPropsWithoutRef<typeof CollapsiblePanel> {
  /** Lazy-mount content only while expanded (default true) */
  lazy?: boolean;
}

export function ToolContent({
  lazy = true,
  className,
  children,
  ...props
}: ToolContentProps): React.ReactElement {
  const { open } = useToolContext();
  return (
    <CollapsiblePanel
      data-slot="tool-content"
      className={cn(
        'border-t border-[var(--rh-border-subtle)]/80',
        className,
      )}
      {...props}
    >
      {(!lazy || open) && children}
    </CollapsiblePanel>
  );
}
