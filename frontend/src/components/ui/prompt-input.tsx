import * as React from 'react';
import { createContext, useCallback, useContext, useEffect, useMemo, useRef } from 'react';
import { cn } from './cn';
import { Tooltip, TooltipPopup, TooltipTrigger } from './tooltip';

interface PromptInputContextValue {
  isLoading: boolean;
  disabled: boolean;
  allowSubmitWhileLoading: boolean;
  maxHeight: number;
  minHeight: number;
  onSubmit?: () => void;
  onCtrlEnter?: () => void;
}

const PromptInputContext = /*#__PURE__*/ createContext<PromptInputContextValue>({
  isLoading: false,
  disabled: false,
  allowSubmitWhileLoading: false,
  maxHeight: 156,
  minHeight: 40,
});

export interface PromptInputProps extends React.HTMLAttributes<HTMLDivElement> {
  isLoading?: boolean;
  disabled?: boolean;
  /** Wave 28: Allow Enter submission while isLoading (e.g. AGY-style mid-run queueing) */
  allowSubmitWhileLoading?: boolean;
  minHeight?: number;
  maxHeight?: number;
  onSubmit?: () => void;
  /** Wave 28: Ctrl/Cmd+Enter handler (e.g. AGY-style immediate steer/send-now while running) */
  onCtrlEnter?: () => void;
  children: React.ReactNode;
}

/**
 * PromptInput — authentic prompt-kit floating pill-card composer container on RouteHelm
 * `--rh-*` tokens. Subtle focus elevation (zero harsh double blue ring), zero `@radix-ui/*`.
 */
export function PromptInput({
  isLoading = false,
  disabled = false,
  allowSubmitWhileLoading = false,
  minHeight = 40,
  maxHeight = 156,
  onSubmit,
  onCtrlEnter,
  className,
  children,
  ...props
}: PromptInputProps): React.ReactElement {
  const ctxValue = useMemo<PromptInputContextValue>(
    () => ({
      isLoading,
      disabled,
      allowSubmitWhileLoading,
      minHeight,
      maxHeight,
      onSubmit,
      onCtrlEnter,
    }),
    [isLoading, disabled, allowSubmitWhileLoading, minHeight, maxHeight, onSubmit, onCtrlEnter],
  );

  return (
    <PromptInputContext.Provider value={ctxValue}>
      <div
        data-slot="prompt-input"
        data-rh-control="prompt-input"
        className={cn(
          'flex flex-col rounded-[22px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-input)] p-2 shadow-[var(--rh-shadow-card)]',
          'transition-[border-color,box-shadow] duration-150 focus-within:border-[var(--rh-text-muted)]/60 focus-within:shadow-[0_4px_14px_rgba(15,23,42,0.08)] dark:focus-within:shadow-[0_4px_16px_rgba(0,0,0,0.45)] motion-reduce:transition-none',
          className,
        )}
        {...props}
      >
        {children}
      </div>
    </PromptInputContext.Provider>
  );
}

export interface PromptInputTextareaProps
  extends React.TextareaHTMLAttributes<HTMLTextAreaElement> {
  disableAutosize?: boolean;
  /** Optional external ref to share composing state with parent mention logic */
  composingRef?: React.MutableRefObject<boolean>;
}

/**
 * PromptInputTextarea — borderless auto-growing textarea with rAF-batched height
 * adjustment and IME composition guard so typing & CJK IME never cause forced
 * synchronous layout thrashing.
 */
export const PromptInputTextarea = /*#__PURE__*/ React.forwardRef<HTMLTextAreaElement, PromptInputTextareaProps>(
  function PromptInputTextarea(
    {
      disableAutosize = false,
      composingRef,
      className,
      style,
      value,
      onChange,
      onKeyDown,
      onCompositionStart,
      onCompositionEnd,
      disabled: propDisabled,
      ...props
    },
    forwardedRef,
  ) {
    const {
      isLoading,
      disabled: ctxDisabled,
      allowSubmitWhileLoading,
      minHeight,
      maxHeight,
      onSubmit,
      onCtrlEnter,
    } = useContext(PromptInputContext);
    const innerRef = useRef<HTMLTextAreaElement | null>(null);
    const localComposingRef = useRef(false);
    const resizeRafRef = useRef<number | null>(null);
    const lastMeasuredLenRef = useRef(-1);
    const lastNewlineCountRef = useRef(-1);

    const setRef = useCallback(
      (node: HTMLTextAreaElement | null) => {
        innerRef.current = node;
        if (typeof forwardedRef === 'function') {
          forwardedRef(node);
        } else if (forwardedRef) {
          forwardedRef.current = node;
        }
      },
      [forwardedRef],
    );

    const scheduleResize = useCallback(
      (force = false) => {
        if (disableAutosize) return;
        const el = innerRef.current;
        if (!el) return;
        const text = el.value;
        const len = text.length;
        const newlines = text.indexOf('\n') >= 0 ? text.split('\n').length - 1 : 0;

        // Avoid forced synchronous reflow on every single short character when line structure cannot change
        if (
          !force &&
          newlines === lastNewlineCountRef.current &&
          len > 0 &&
          len < 36 &&
          lastMeasuredLenRef.current > 0 &&
          lastMeasuredLenRef.current < 36
        ) {
          return;
        }

        const runMeasure = () => {
          resizeRafRef.current = null;
          const target = innerRef.current;
          if (!target) return;
          lastMeasuredLenRef.current = target.value.length;
          lastNewlineCountRef.current =
            target.value.indexOf('\n') >= 0 ? target.value.split('\n').length - 1 : 0;
          if (!target.value) {
            target.style.height = `${minHeight}px`;
            return;
          }
          target.style.height = 'auto';
          const nextHeight = Math.max(minHeight, Math.min(maxHeight, target.scrollHeight));
          target.style.height = `${nextHeight}px`;
        };

        if (typeof requestAnimationFrame === 'function') {
          if (resizeRafRef.current !== null) return;
          resizeRafRef.current = requestAnimationFrame(runMeasure);
        } else {
          runMeasure();
        }
      },
      [disableAutosize, maxHeight, minHeight],
    );

    useEffect(() => {
      return () => {
        if (resizeRafRef.current !== null && typeof cancelAnimationFrame === 'function') {
          cancelAnimationFrame(resizeRafRef.current);
          resizeRafRef.current = null;
        }
      };
    }, []);

    useEffect(() => {
      const activeComposing = composingRef?.current || localComposingRef.current;
      if (activeComposing) return;
      scheduleResize(value === '');
    }, [value, scheduleResize, composingRef]);

    const handleCompositionStart = (e: React.CompositionEvent<HTMLTextAreaElement>) => {
      localComposingRef.current = true;
      if (composingRef) composingRef.current = true;
      onCompositionStart?.(e);
    };

    const handleCompositionEnd = (e: React.CompositionEvent<HTMLTextAreaElement>) => {
      localComposingRef.current = false;
      if (composingRef) composingRef.current = false;
      scheduleResize(true);
      onCompositionEnd?.(e);
    };

    const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
      onKeyDown?.(e);
      if (e.defaultPrevented) return;
      if (
        e.nativeEvent.isComposing ||
        e.keyCode === 229 ||
        localComposingRef.current ||
        composingRef?.current
      ) {
        return;
      }
      if (
        e.key === 'Enter' &&
        (e.ctrlKey || e.metaKey) &&
        !e.shiftKey &&
        !e.altKey &&
        onCtrlEnter
      ) {
        e.preventDefault();
        onCtrlEnter();
        return;
      }
      if (
        e.key === 'Enter' &&
        !e.shiftKey &&
        !e.ctrlKey &&
        !e.metaKey &&
        !e.altKey &&
        onSubmit &&
        (!isLoading || allowSubmitWhileLoading)
      ) {
        e.preventDefault();
        onSubmit();
      }
    };

    return (
      <textarea
        ref={setRef}
        data-slot="prompt-input-textarea"
        disabled={propDisabled ?? ctxDisabled}
        value={value}
        onChange={onChange}
        onKeyDown={handleKeyDown}
        onCompositionStart={handleCompositionStart}
        onCompositionEnd={handleCompositionEnd}
        className={cn(
          'w-full resize-none border-0 bg-transparent px-2 py-1 text-[12.5px] leading-[1.5] text-[var(--rh-text-primary)] placeholder:text-[var(--rh-text-muted)] outline-none shadow-none',
          className,
        )}
        style={{ minHeight: `${minHeight}px`, maxHeight: `${maxHeight}px`, ...style }}
        {...props}
      />
    );
  },
);

export function PromptInputActions({
  className,
  children,
  ...props
}: React.HTMLAttributes<HTMLDivElement>): React.ReactElement {
  return (
    <div
      data-slot="prompt-input-actions"
      className={cn('flex items-center gap-1', className)}
      {...props}
    >
      {children}
    </div>
  );
}

export interface PromptInputActionProps extends React.HTMLAttributes<HTMLSpanElement> {
  tooltip?: React.ReactNode;
  side?: 'top' | 'bottom' | 'left' | 'right';
  delay?: number;
  children: React.ReactNode;
}

/**
 * PromptInputAction — wraps composer controls with authentic Route A Base UI Tooltip.
 * Renders a non-button `<span>` trigger wrapper so buttons, Popovers, and Selects never nest `<button>`.
 */
export function PromptInputAction({
  tooltip,
  side = 'top',
  delay = 250,
  className,
  children,
  ...props
}: PromptInputActionProps): React.ReactElement {
  if (!tooltip) {
    return (
      <span
        data-slot="prompt-input-action"
        className={cn('inline-flex items-center', className)}
        {...props}
      >
        {children}
      </span>
    );
  }

  return (
    <Tooltip>
      <TooltipTrigger
        delay={delay}
        render={
          <span
            data-slot="prompt-input-action"
            className={cn('inline-flex items-center', className)}
            {...props}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipPopup side={side} sideOffset={6} className="max-w-[240px] text-[11px] leading-snug">
        {tooltip}
      </TooltipPopup>
    </Tooltip>
  );
}
