/**
 * jsdom polyfills required by `@xyflow/react` v13 during Vitest renders.
 * Always call the returned teardown in `afterEach` so global state stays clean.
 */
export function installReactFlowJsdomMocks(): () => void {
  const prevRO = globalThis.ResizeObserver;
  const prevDOMMatrix = globalThis.DOMMatrixReadOnly;
  const prevGetBCR = HTMLElement.prototype.getBoundingClientRect;
  const prevOffsetW = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth');
  const prevOffsetH = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight');
  const prevGetAnimations = Element.prototype.getAnimations;

  if (typeof Element.prototype.getAnimations !== 'function') {
    Element.prototype.getAnimations = () => [];
  }

  const measureElement = (el: HTMLElement): { w: number; h: number } | null => {
    if (
      el.classList?.contains('react-flow') ||
      el.classList?.contains('react-flow__renderer') ||
      el.classList?.contains('react-flow__pane') ||
      el.getAttribute?.('data-testid') === 'workflow-canvas-root'
    ) {
      return { w: 1200, h: 760 };
    }
    if (el.classList?.contains('react-flow__node')) {
      const sw = Number.parseFloat(el.style?.width || '');
      const sh = Number.parseFloat(el.style?.height || '');
      return {
        w: Number.isFinite(sw) && sw > 0 ? sw : 272,
        h: Number.isFinite(sh) && sh > 0 ? sh : 128,
      };
    }
    if (el.classList?.contains('react-flow__handle')) {
      return { w: 11, h: 11 };
    }
    return null;
  };

  class MockResizeObserver implements ResizeObserver {
    private readonly callback: ResizeObserverCallback;
    private readonly observed = new Set<Element>();
    private disconnected = false;
    constructor(callback: ResizeObserverCallback) {
      this.callback = callback;
    }
    observe(target: Element): void {
      if (this.disconnected || this.observed.has(target)) return;
      this.observed.add(target);
      const m = target instanceof HTMLElement ? measureElement(target) : null;
      if (!m) return;
      const entry = {
        target,
        contentRect: {
          x: 0,
          y: 0,
          top: 0,
          left: 0,
          bottom: m.h,
          right: m.w,
          width: m.w,
          height: m.h,
          toJSON: () => ({}),
        } as DOMRectReadOnly,
        borderBoxSize: [{ blockSize: m.h, inlineSize: m.w }],
        contentBoxSize: [{ blockSize: m.h, inlineSize: m.w }],
        devicePixelContentBoxSize: [{ blockSize: m.h, inlineSize: m.w }],
      } as unknown as ResizeObserverEntry;
      queueMicrotask(() => {
        if (!this.disconnected && this.observed.has(target)) {
          this.callback([entry], this);
        }
      });
    }
    unobserve(target: Element): void {
      this.observed.delete(target);
    }
    disconnect(): void {
      this.disconnected = true;
      this.observed.clear();
    }
  }

  class MockDOMMatrixReadOnly {
    m22 = 1;
    m41 = 0;
    m42 = 0;
    a = 1;
    b = 0;
    c = 0;
    d = 1;
    e = 0;
    f = 0;
    constructor(init?: string | number[]) {
      if (Array.isArray(init) && init.length >= 6) {
        [this.a, this.b, this.c, this.d, this.e, this.f] = init;
        this.m22 = this.d;
        this.m41 = this.e;
        this.m42 = this.f;
      }
    }
  }

  globalThis.ResizeObserver = MockResizeObserver;
  if (typeof globalThis.DOMMatrixReadOnly === 'undefined') {
    globalThis.DOMMatrixReadOnly = MockDOMMatrixReadOnly as unknown as typeof DOMMatrixReadOnly;
  }

  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', {
    configurable: true,
    get(this: HTMLElement) {
      const m = measureElement(this);
      if (m) return m.w;
      return prevOffsetW?.get ? prevOffsetW.get.call(this) : 0;
    },
  });
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    configurable: true,
    get(this: HTMLElement) {
      const m = measureElement(this);
      if (m) return m.h;
      return prevOffsetH?.get ? prevOffsetH.get.call(this) : 0;
    },
  });

  // Provide non-zero bounding rect fallback for React Flow container/node measurement in jsdom
  HTMLElement.prototype.getBoundingClientRect = function mockGetBCR(): DOMRect {
    const raw = prevGetBCR.call(this);
    if (raw.width > 0 || raw.height > 0) return raw;
    const m = measureElement(this);
    if (m) {
      return {
        x: 0,
        y: 0,
        left: 0,
        top: 0,
        right: m.w,
        bottom: m.h,
        width: m.w,
        height: m.h,
        toJSON: () => ({}),
      } as DOMRect;
    }
    return raw;
  };

  return () => {
    globalThis.ResizeObserver = prevRO;
    globalThis.DOMMatrixReadOnly = prevDOMMatrix;
    HTMLElement.prototype.getBoundingClientRect = prevGetBCR;
    if (prevOffsetW) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', prevOffsetW);
    if (prevOffsetH) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', prevOffsetH);
    Element.prototype.getAnimations = prevGetAnimations;
  };
}
