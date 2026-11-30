import * as React from 'react';
import { createContext, useCallback, useContext, useEffect, useMemo, useRef } from 'react';
import { cn } from './cn';

interface PromptInputContextValue {
  isLoading: boolean;
  disabled: boolean;
  maxHeight: number;
  minHeight: number;
  onSubmit?: () => void;
}

const PromptInputContext = createContext<PromptInputContextValue>({
  isLoading: false,
  disabled: false,
  maxHeight: 156,
  minHeight: 44,
});

export interface PromptInputProps extends React.HTMLAttributes<HTMLDivElement> {
  isLoading?: boolean;
  disabled?: boolean;
  minHeight?: number;
  maxHeight?: number;
  onSubmit?: () => void;
  children: React.ReactNode;
}

/**
 * PromptInput — prompt-kit composable composer root on RouteHelm `--rh-*` tokens.
 * Zero `@radix-ui/*` dependencies; owns focus ring & layout rhythm.
 */
export function PromptInput({
  isLoading = false,
  disabled = false,
  minHeight = 44,
  maxHeight = 156,
  onSubmit,
  className,
  children,
  ...props
}: PromptInputProps): React.ReactElement {
  const ctxValue = useMemo<PromptInputContextValue>(
    () => ({ isLoading, disabled, minHeight, maxHeight, onSubmit }),
    [isLoading, disabled, minHeight, maxHeight, onSubmit],
  );

  return (
    <PromptInputContext.Provider value={ctxValue}>
      <div
        data-slot="prompt-input"
        data-rh-control="prompt-input"
        className={cn(
          'flex flex-col rounded-[14px] border border-[var(--rh-border-default)] bg-[var(--rh-bg-input)] shadow-[var(--rh-shadow-card)]',
          'transition-[border-color,box-shadow] duration-150 focus-within:border-[var(--rh-primary)] focus-within:ring-2 focus-within:ring-[var(--rh-primary-soft)] motion-reduce:transition-none',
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
export const PromptInputTextarea = React.forwardRef<HTMLTextAreaElement, PromptInputTextareaProps>(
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
    const { isLoading, disabled: ctxDisabled, minHeight, maxHeight, onSubmit } =
      useContext(PromptInputContext);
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
      if (e.key === 'Enter' && !e.shiftKey && onSubmit && !isLoading) {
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
          'w-full resize-none border-0 bg-transparent py-1 text-[12.5px] leading-[1.5] text-[var(--rh-text-primary)] placeholder:text-[var(--rh-text-muted)] outline-none',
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
  tooltip?: string;
  children: React.ReactNode;
}

export function PromptInputAction({
  tooltip,
  className,
  children,
  ...props
}: PromptInputActionProps): React.ReactElement {
  return (
    <span
      data-slot="prompt-input-action"
      title={tooltip}
      className={cn('inline-flex items-center', className)}
      {...props}
    >
      {children}
    </span>
  );
}
