import { ChevronDownIcon } from 'lucide-react';
import type * as React from 'react';
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  type Animation,
  type ScrollToBottomOptions,
  useStickToBottom,
} from 'use-stick-to-bottom';
import { cn } from './cn';

const AWAY_THRESHOLD_PX = 72;
const BOTTOM_REENGAGE_PX = 24;
const UPWARD_ESCAPE_DELTA_PX = 4;
const SETTLE_WINDOW_MS = 300;

function readPrefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false;
  }
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

export interface ChatContainerContextValue {
  isAtBottom: boolean;
  escapedFromLock: boolean;
  prefersReducedMotion: boolean;
  scrollToBottom: (options?: ScrollToBottomOptions) => Promise<boolean> | boolean;
  stopScroll: () => void;
  attachScrollRef: (el: HTMLDivElement | null) => void;
  attachContentRef: (el: HTMLDivElement | null) => void;
  scrollElementRef: React.RefObject<HTMLDivElement | null>;
}

const ChatContainerContext = /*#__PURE__*/ createContext<ChatContainerContextValue | null>(null);

export function useChatContainerContext(): ChatContainerContextValue {
  const ctx = useContext(ChatContainerContext);
  if (!ctx) {
    throw new Error('useChatContainerContext must be used inside <ChatContainerRoot>');
  }
  return ctx;
}

export interface ChatContainerRootProps extends React.HTMLAttributes<HTMLDivElement> {
  resize?: Animation;
  initial?: Animation | boolean;
  settleKey?: string | number;
  onScrollSnapshot?: (scrollTop: number, isAtBottom: boolean) => void;
}

export function ChatContainerRoot({
  children,
  className,
  resize = 'smooth',
  initial = 'instant',
  settleKey,
  onScrollSnapshot,
  ...props
}: ChatContainerRootProps): React.ReactElement {
  const [prefersReducedMotion, setPrefersReducedMotion] = useState<boolean>(
    readPrefersReducedMotion,
  );
  const [userScrolledAway, setUserScrolledAway] = useState<boolean>(false);
  const userScrolledAwayRef = useRef<boolean>(false);
  userScrolledAwayRef.current = userScrolledAway;
  const scrollElementRef = useRef<HTMLDivElement | null>(null);
  const contentElementRef = useRef<HTMLDivElement | null>(null);
  const lastObservedScrollTopRef = useRef<number | null>(null);
  const onScrollSnapshotRef = useRef(onScrollSnapshot);
  onScrollSnapshotRef.current = onScrollSnapshot;

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)');
    const onChange = () => setPrefersReducedMotion(mq.matches);
    onChange();
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', onChange);
      return () => mq.removeEventListener('change', onChange);
    }
    return undefined;
  }, []);

  const effectiveResize: Animation = prefersReducedMotion ? 'instant' : resize;
  const effectiveInitial: Animation | boolean =
    prefersReducedMotion && initial !== false ? 'instant' : initial;

  const instance = useStickToBottom({
    resize: effectiveResize,
    initial: effectiveInitial,
  });

  const handleViewportWheel = useCallback(
    (ev: WheelEvent) => {
      const el = scrollElementRef.current;
      if (!el) return;
      if (ev.deltaY < 0 && el.scrollHeight > el.clientHeight + 2) {
        instance.stopScroll();
        setUserScrolledAway(true);
      }
    },
    [instance],
  );

  const handleViewportScroll = useCallback(() => {
    const el = scrollElementRef.current;
    if (!el) return;
    const overflow = el.scrollHeight - el.clientHeight;
    const currentTop = el.scrollTop;
    const prevTop = lastObservedScrollTopRef.current;
    lastObservedScrollTopRef.current = currentTop;

    if (overflow <= 2) {
      setUserScrolledAway(false);
      onScrollSnapshotRef.current?.(currentTop, true);
      return;
    }

    const distFromBottom = overflow - currentTop;
    if (distFromBottom <= BOTTOM_REENGAGE_PX) {
      setUserScrolledAway(false);
      onScrollSnapshotRef.current?.(currentTop, true);
      return;
    }

    const isIgnoredProgrammatic =
      currentTop === instance.state.ignoreScrollToTop ||
      instance.state.resizeDifference !== 0;
    const isAnimatingDown =
      Boolean(instance.state.animation) && (prevTop === null || currentTop >= prevTop - 1);
    const scrolledUp = prevTop !== null && currentTop < prevTop - UPWARD_ESCAPE_DELTA_PX;

    if (
      !isIgnoredProgrammatic &&
      !isAnimatingDown &&
      (distFromBottom > AWAY_THRESHOLD_PX || scrolledUp)
    ) {
      if (!instance.state.animation?.ignoreEscapes) {
        instance.stopScroll();
        setUserScrolledAway(true);
      }
    }
    onScrollSnapshotRef.current?.(currentTop, false);
  }, [instance]);

  const listenerElRef = useRef<HTMLDivElement | null>(null);

  const attachScrollRef = useCallback(
    (el: HTMLDivElement | null) => {
      if (listenerElRef.current && listenerElRef.current !== el) {
        listenerElRef.current.removeEventListener('wheel', handleViewportWheel);
        listenerElRef.current.removeEventListener('scroll', handleViewportScroll);
      }
      scrollElementRef.current = el;
      listenerElRef.current = el;
      lastObservedScrollTopRef.current = el ? el.scrollTop : null;
      if (el) {
        el.addEventListener('wheel', handleViewportWheel, { passive: true });
        el.addEventListener('scroll', handleViewportScroll, { passive: true });
      }
      instance.scrollRef(el);
    },
    [instance, handleViewportWheel, handleViewportScroll],
  );

  useEffect(() => {
    return () => {
      if (listenerElRef.current) {
        listenerElRef.current.removeEventListener('wheel', handleViewportWheel);
        listenerElRef.current.removeEventListener('scroll', handleViewportScroll);
        listenerElRef.current = null;
      }
    };
  }, [handleViewportWheel, handleViewportScroll]);

  const attachContentRef = useCallback(
    (el: HTMLDivElement | null) => {
      contentElementRef.current = el;
      if (typeof globalThis.ResizeObserver === 'function') {
        instance.contentRef(el);
      } else {
        instance.contentRef.current = el;
      }
    },
    [instance],
  );

  useEffect(() => {
    if (settleKey === undefined || typeof globalThis.ResizeObserver !== 'function') return;
    const contentEl = contentElementRef.current;
    if (!contentEl) return;
    let active = true;
    const ro = new globalThis.ResizeObserver(() => {
      if (!active || userScrolledAwayRef.current) return;
      const el = scrollElementRef.current;
      if (!el) return;
      const maxTop = Math.max(0, el.scrollHeight - el.clientHeight);
      instance.state.ignoreScrollToTop = maxTop;
      el.scrollTop = maxTop;
      lastObservedScrollTopRef.current = maxTop;
    });
    ro.observe(contentEl);
    const timer = setTimeout(() => {
      active = false;
      ro.disconnect();
    }, SETTLE_WINDOW_MS);
    return () => {
      active = false;
      clearTimeout(timer);
      ro.disconnect();
    };
  }, [instance, settleKey]);

  const scrollToBottom = useCallback(
    (options?: ScrollToBottomOptions) => {
      setUserScrolledAway(false);
      const resolvedOptions: ScrollToBottomOptions =
        options !== undefined ? options : prefersReducedMotion ? 'instant' : 'smooth';
      const isInstant =
        resolvedOptions === 'instant' ||
        (typeof resolvedOptions === 'object' && resolvedOptions.animation === 'instant');

      if (isInstant && scrollElementRef.current) {
        const el = scrollElementRef.current;
        const maxTop = Math.max(0, el.scrollHeight - el.clientHeight);
        instance.state.ignoreScrollToTop = maxTop;
        el.scrollTop = maxTop;
        lastObservedScrollTopRef.current = maxTop;
      }
      return instance.scrollToBottom(resolvedOptions);
    },
    [instance, prefersReducedMotion],
  );

  const stopScroll = useCallback(() => {
    instance.stopScroll();
    setUserScrolledAway(true);
  }, [instance]);

  const isAtBottom = instance.isAtBottom && !userScrolledAway;

  const ctxValue = useMemo<ChatContainerContextValue>(
    () => ({
      isAtBottom,
      escapedFromLock: instance.escapedFromLock || userScrolledAway,
      prefersReducedMotion,
      scrollToBottom,
      stopScroll,
      attachScrollRef,
      attachContentRef,
      scrollElementRef,
    }),
    [
      isAtBottom,
      instance.escapedFromLock,
      userScrolledAway,
      prefersReducedMotion,
      scrollToBottom,
      stopScroll,
      attachScrollRef,
      attachContentRef,
    ],
  );

  return (
    <ChatContainerContext.Provider value={ctxValue}>
      <div
        role="log"
        aria-live="polite"
        aria-relevant="additions text"
        data-slot="chat-container-root"
        className={cn('relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden', className)}
        {...props}
      >
        {children}
      </div>
    </ChatContainerContext.Provider>
  );
}

export interface ChatContainerContentProps extends React.HTMLAttributes<HTMLDivElement> {
  scrollClassName?: string;
  viewportTestId?: string;
}

export function ChatContainerContent({
  children,
  className,
  scrollClassName,
  viewportTestId,
  ...props
}: ChatContainerContentProps): React.ReactElement {
  const { attachScrollRef, attachContentRef } = useChatContainerContext();

  return (
    <div
      ref={attachScrollRef}
      data-slot="chat-container-viewport"
      data-testid={viewportTestId}
      className={cn(
        'min-h-0 min-w-0 flex-1 w-full max-w-full overflow-auto [scrollbar-width:thin]',
        scrollClassName,
      )}
    >
      <div
        ref={attachContentRef}
        data-slot="chat-container-content"
        className={cn('flex w-full max-w-full min-w-0 flex-col overflow-x-hidden', className)}
        {...props}
      >
        {children}
      </div>
    </div>
  );
}

export type ChatContainerScrollAnchorProps = React.HTMLAttributes<HTMLDivElement>;

export function ChatContainerScrollAnchor({
  className,
  ...props
}: ChatContainerScrollAnchorProps): React.ReactElement {
  return (
    <div
      aria-hidden="true"
      data-slot="chat-container-scroll-anchor"
      className={cn('h-px w-full shrink-0 scroll-mt-4', className)}
      {...props}
    />
  );
}

export interface ScrollButtonProps
  extends Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, 'children'> {
  label?: string;
  streaming?: boolean;
  streamingLabel?: string;
}

export function ScrollButton({
  className,
  label = 'Scroll to bottom',
  streaming = false,
  streamingLabel,
  onClick,
  ...props
}: ScrollButtonProps): React.ReactElement | null {
  const { isAtBottom, scrollToBottom, prefersReducedMotion } = useChatContainerContext();

  if (isAtBottom) {
    return null;
  }

  const showStreamingPill = streaming && Boolean(streamingLabel);

  return (
    <button
      type="button"
      data-slot="chat-scroll-button"
      data-rh-control="chat-scroll-button"
      aria-label={props['aria-label'] ?? label}
      title={props.title ?? label}
      onClick={(ev) => {
        onClick?.(ev);
        if (!ev.defaultPrevented) {
          void scrollToBottom(prefersReducedMotion ? 'instant' : 'smooth');
        }
      }}
      className={cn(
        'absolute right-3 bottom-9 z-20 inline-flex cursor-pointer items-center justify-center rounded-full',
        showStreamingPill ? 'h-7 gap-1.5 px-2.5 text-[11px] font-medium' : 'h-8 w-8',
        'border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)]/95 text-[var(--rh-text-secondary)]',
        'shadow-[var(--rh-shadow-card)] backdrop-blur-sm outline-none',
        'transition-[border-color,background-color,color,transform,box-shadow] duration-150 motion-reduce:transition-none',
        'hover:border-[var(--rh-primary-border)] hover:bg-[var(--rh-bg-surface)] hover:text-[var(--rh-text-primary)]',
        'focus-visible:ring-2 focus-visible:ring-[var(--rh-primary)] focus-visible:ring-offset-1 focus-visible:ring-offset-[var(--rh-bg-surface)]',
        'active:scale-95 motion-reduce:active:scale-100',
        className,
      )}
      {...props}
    >
      {showStreamingPill && (
        <span
          data-testid="agent-scroll-new-output"
          className="inline-flex items-center gap-1.5 text-[var(--rh-agent-text)]"
        >
          <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-[var(--rh-agent)]" />
          <span>{streamingLabel}</span>
        </span>
      )}
      <ChevronDownIcon className="h-4 w-4 shrink-0" aria-hidden="true" />
    </button>
  );
}
