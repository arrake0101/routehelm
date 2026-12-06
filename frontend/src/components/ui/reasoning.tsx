import { ChevronDownIcon, ChevronRightIcon } from 'lucide-react';
import * as React from 'react';
import { createContext, useCallback, useContext, useMemo, useState } from 'react';
import { cn } from './cn';
import { Collapsible, CollapsiblePanel, CollapsibleTrigger } from './collapsible';

interface ReasoningContextValue {
  open: boolean;
  setOpen: (next: boolean) => void;
  isStreaming: boolean;
}

const ReasoningContext = /*#__PURE__*/ createContext<ReasoningContextValue>({
  open: false,
  setOpen: () => {},
  isStreaming: false,
});

export function useReasoningContext(): ReasoningContextValue {
  return useContext(ReasoningContext);
}

export interface ReasoningProps extends React.HTMLAttributes<HTMLDivElement> {
  /** Controlled open state; defaults to false (collapsed) when uncontrolled */
  open?: boolean;
  /** Initial open state when uncontrolled (default false per #166) */
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Indicates whether reasoning text is actively streaming */
  isStreaming?: boolean;
  children: React.ReactNode;
}

/**
 * Reasoning — authentic prompt-kit compound primitive built on Route A Base UI
 * Collapsible + `--rh-*` tokens. Always defaults collapsed (`open = false`).
 */
export function Reasoning({
  open: controlledOpen,
  defaultOpen = false,
  onOpenChange,
  isStreaming = false,
  className,
  children,
  ...props
}: ReasoningProps): React.ReactElement {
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

  const ctx = useMemo<ReasoningContextValue>(
    () => ({ open, setOpen: handleOpenChange, isStreaming }),
    [open, handleOpenChange, isStreaming],
  );

  return (
    <ReasoningContext.Provider value={ctx}>
      <Collapsible open={open} onOpenChange={handleOpenChange}>
        <div
          data-slot="reasoning"
          data-rh-control="reasoning"
          data-reasoning-state={isStreaming ? 'streaming' : 'settled'}
          className={cn(
            'min-w-0 max-w-full overflow-hidden rounded-[var(--rh-radius-md)] border transition-colors duration-150 motion-reduce:transition-none',
            isStreaming
              ? 'border-[var(--rh-agent-border)]/75 bg-[var(--rh-agent-soft)]/35'
              : 'border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/65',
            className,
          )}
          {...props}
        >
          {children}
        </div>
      </Collapsible>
    </ReasoningContext.Provider>
  );
}

export interface ReasoningTriggerProps
  extends React.ComponentPropsWithoutRef<typeof CollapsibleTrigger> {
  /** Render the leading expand/collapse chevron automatically (default true) */
  showChevron?: boolean;
}

export function ReasoningTrigger({
  showChevron = true,
  className,
  children,
  ...props
}: ReasoningTriggerProps): React.ReactElement {
  const { open, isStreaming } = useReasoningContext();
  return (
    <CollapsibleTrigger
      data-slot="reasoning-trigger"
      className={cn(
        'flex w-full min-w-0 items-center justify-between gap-2 px-2.5 py-1.5 text-left text-[11px] font-medium transition-colors motion-reduce:transition-none',
        isStreaming
          ? 'text-[var(--rh-text-secondary)] hover:text-[var(--rh-text-primary)]'
          : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-secondary)]',
        className,
      )}
      {...props}
    >
      <span className="flex min-w-0 flex-1 items-center gap-1.5">
        {showChevron &&
          (open ? (
            <ChevronDownIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
          ) : (
            <ChevronRightIcon className="h-3 w-3 shrink-0" aria-hidden="true" />
          ))}
        {children}
      </span>
    </CollapsibleTrigger>
  );
}

export interface ReasoningContentProps
  extends React.ComponentPropsWithoutRef<typeof CollapsiblePanel> {
  /** Lazy-mount content only while expanded (default true) */
  lazy?: boolean;
}

export function ReasoningContent({
  lazy = true,
  className,
  children,
  ...props
}: ReasoningContentProps): React.ReactElement {
  const { open } = useReasoningContext();
  return (
    <CollapsiblePanel
      data-slot="reasoning-content"
      className={cn(
        'border-t border-[var(--rh-border-subtle)]/70',
        className,
      )}
      {...props}
    >
      {(!lazy || open) && children}
    </CollapsiblePanel>
  );
}
