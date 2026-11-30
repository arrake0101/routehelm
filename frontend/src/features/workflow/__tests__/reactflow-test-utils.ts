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

  class MockResizeObserver implements ResizeObserver {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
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

  const measureElement = (el: HTMLElement): { w: number; h: number } | null => {
    if (
      el.classList?.contains('react-flow') ||
      el.classList?.contains('react-flow__renderer') ||
      el.classList?.contains('react-flow__pane') ||
      el.getAttribute?.('data-testid') === 'workflow-canvas-root'
    ) {
      return { w: 1000, h: 700 };
    }
    if (el.classList?.contains('react-flow__node')) {
      return { w: 248, h: 112 };
    }
    return null;
  };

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
