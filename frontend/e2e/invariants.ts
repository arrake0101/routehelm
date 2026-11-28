import { expect, type Page, type Response } from '@playwright/test';

export const LIGHT_TOKENS: Record<string, string> = {
  '--rh-bg-canvas': '#f7f8fa',
  '--rh-bg-surface': '#ffffff',
  '--rh-bg-subtle': '#f2f4f8',
  '--rh-bg-muted': '#e9eef4',
  '--rh-bg-input': '#ffffff',
  '--rh-bg-terminal': '#0b1220',
  '--rh-text-primary': '#0f172a',
  '--rh-text-secondary': '#334155',
  '--rh-text-muted': '#57657a',
  '--rh-text-on-primary': '#ffffff',
  '--rh-primary': '#0369a1',
  '--rh-brand-text': '#075985',
  '--rh-success': '#065f46',
  '--rh-warning': '#92400e',
  '--rh-danger': '#9f1239',
  '--rh-agent': '#7c3aed',
  '--rh-agent-text': '#6d28d9',
  '--rh-node-trigger': '#4f46e5',
  '--rh-node-scope': '#0d9488',
  '--rh-node-inspect': '#0369a1',
  '--rh-node-gate': '#b45309',
  '--rh-node-action': '#047857',
  '--rh-node-agent': '#7c3aed',
};

export const DARK_TOKENS: Record<string, string> = {
  '--rh-bg-canvas': '#0a0b0e',
  '--rh-bg-surface': '#111317',
  '--rh-bg-subtle': '#181b21',
  '--rh-bg-muted': '#22262f',
  '--rh-bg-input': '#0d0f13',
  '--rh-bg-terminal': '#080a0d',
  '--rh-text-primary': '#f1f3f5',
  '--rh-text-secondary': '#b4bcc8',
  '--rh-text-muted': '#8891a0',
  '--rh-text-on-primary': '#ffffff',
  '--rh-primary': '#0277b5',
  '--rh-brand-text': '#38bdf8',
  '--rh-success': '#34d399',
  '--rh-warning': '#f59e0b',
  '--rh-danger': '#f87171',
  '--rh-agent': '#7c3aed',
  '--rh-agent-text': '#a78bfa',
  '--rh-node-trigger': '#6366f1',
  '--rh-node-scope': '#14b8a6',
  '--rh-node-inspect': '#38bdf8',
  '--rh-node-gate': '#f59e0b',
  '--rh-node-action': '#34d399',
  '--rh-node-agent': '#a78bfa',
};

export interface ErrorTracker {
  consoleErrors: string[];
  pageErrors: string[];
  server5xx: Array<{ url: string; status: number }>;
  reset(): void;
  dispose(): void;
}

export function attachErrorTracker(page: Page, appUrlPrefix?: string): ErrorTracker {
  const consoleErrors: string[] = [];
  const pageErrors: string[] = [];
  const server5xx: Array<{ url: string; status: number }> = [];

  const onConsole = (msg: { type(): string; text(): string }) => {
    if (msg.type() === 'error') {
      consoleErrors.push(msg.text());
    }
  };
  const onPageError = (err: Error) => {
    pageErrors.push(err.stack || err.message || String(err));
  };
  const onResponse = (res: Response) => {
    if (res.status() >= 500) {
      const url = res.url();
      if (!appUrlPrefix || url.startsWith(appUrlPrefix)) {
        server5xx.push({ url, status: res.status() });
      }
    }
  };

  page.on('console', onConsole);
  page.on('pageerror', onPageError);
  page.on('response', onResponse);

  return {
    consoleErrors,
    pageErrors,
    server5xx,
    reset() {
      consoleErrors.length = 0;
      pageErrors.length = 0;
      server5xx.length = 0;
    },
    dispose() {
      page.off('console', onConsole);
      page.off('pageerror', onPageError);
      page.off('response', onResponse);
    },
  };
}

export interface InvariantOptions {
  label?: string;
  tracker?: ErrorTracker;
  allowConsoleErrors?: boolean;
  allowServer5xx?: boolean;
  skipTokenExactMatch?: boolean;
  skipContrastCheck?: boolean;
  allowUserPtyCjk?: boolean;
}

function normalizeColorHex(val: string): string {
  const clean = val.trim().toLowerCase();
  const shortHex = clean.match(/^#([0-9a-f])([0-9a-f])([0-9a-f])$/i);
  if (shortHex) {
    return `#${shortHex[1]}${shortHex[1]}${shortHex[2]}${shortHex[2]}${shortHex[3]}${shortHex[3]}`;
  }
  return clean;
}

function parseHexRgb(hex: string): [number, number, number] | null {
  const clean = normalizeColorHex(hex).replace(/^#/, '');
  if (/^[0-9a-f]{6}$/i.test(clean)) {
    return [
      parseInt(clean.slice(0, 2), 16),
      parseInt(clean.slice(2, 4), 16),
      parseInt(clean.slice(4, 6), 16),
    ];
  }
  const rgbMatch = hex.match(/^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)/i);
  if (rgbMatch) {
    return [Number(rgbMatch[1]), Number(rgbMatch[2]), Number(rgbMatch[3])];
  }
  return null;
}

function relativeLuminance([r, g, b]: [number, number, number]): number {
  const srgb = [r, g, b].map((c) => {
    const v = c / 255;
    return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * srgb[0] + 0.7152 * srgb[1] + 0.0722 * srgb[2];
}

export function contrastRatio(fgHex: string, bgHex: string): number {
  const fg = parseHexRgb(fgHex);
  const bg = parseHexRgb(bgHex);
  if (!fg || !bg) return 0;
  const l1 = relativeLuminance(fg);
  const l2 = relativeLuminance(bg);
  const lighter = Math.max(l1, l2);
  const darker = Math.min(l1, l2);
  return (lighter + 0.05) / (darker + 0.05);
}

export async function assertScreenInvariants(
  page: Page,
  opts: InvariantOptions = {},
): Promise<void> {
  const ctxLabel = opts.label ? `[${opts.label}] ` : '';

  // 1. Zero Console/Page Error & HTTP >= 500 Gate
  if (opts.tracker) {
    expect(opts.tracker.pageErrors, `${ctxLabel}uncaught pageerrors`).toEqual([]);
    if (!opts.allowConsoleErrors) {
      expect(opts.tracker.consoleErrors, `${ctxLabel}console.error entries`).toEqual([]);
    }
    if (!opts.allowServer5xx) {
      expect(opts.tracker.server5xx, `${ctxLabel}HTTP >= 500 responses`).toEqual([]);
    }
  }

  // Evaluate DOM checks inside page
  const domReport = await page.evaluate(
    ({ allowUserPtyCjk }) => {
      const CJK_RE =
        /[\u4E00-\u9FFF\u3400-\u4DBF\uF900-\uFAFF\u3040-\u309F\u30A0-\u30FF\uAC00-\uD7AF]/g;

      const isVisible = (el: Element): boolean => {
        const style = window.getComputedStyle(el);
        if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') {
          return false;
        }
        const rect = el.getBoundingClientRect();
        return rect.width > 0.5 && rect.height > 0.5;
      };

      // 2. Geometry & Overflow Gate
      const docEl = document.documentElement;
      const docOverflow = docEl.scrollWidth > docEl.clientWidth + 1;
      const bodyOverflow = document.body.scrollWidth > document.body.clientWidth + 1;

      const paneSelectors = [
        'header',
        'aside[data-testid="nav-rail"]',
        'aside[data-testid="vps-tree"]',
        'aside[data-testid="agent-drawer"]',
        'footer[data-testid="live-log-bar"]',
        '[role="dialog"]',
      ];
      const paneOverflows: string[] = [];
      for (const sel of paneSelectors) {
        for (const el of Array.from(document.querySelectorAll(sel))) {
          if (!isVisible(el)) continue;
          const r = el.getBoundingClientRect();
          if (r.right > window.innerWidth + 1 || r.left < -1) {
            paneOverflows.push(
              `${sel} rect=[${r.left.toFixed(1)}, ${r.right.toFixed(1)}] > innerWidth=${window.innerWidth}`,
            );
          }
        }
      }

      // Sibling pane overlap check inside .rh-shell-body (excluding floating overlays/dialogs)
      const shellOverlap: string[] = [];
      const shellBody = document.querySelector('.rh-shell-body');
      if (shellBody) {
        const directChildren = Array.from(shellBody.children).filter((el) => {
          if (!isVisible(el)) return false;
          const pos = window.getComputedStyle(el).position;
          return pos !== 'fixed' && pos !== 'absolute';
        });
        for (let i = 0; i < directChildren.length; i++) {
          for (let j = i + 1; j < directChildren.length; j++) {
            const a = directChildren[i].getBoundingClientRect();
            const b = directChildren[j].getBoundingClientRect();
            const xOverlap = Math.min(a.right, b.right) - Math.max(a.left, b.left);
            const yOverlap = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
            if (xOverlap > 2 && yOverlap > 2) {
              shellOverlap.push(
                `${directChildren[i].tagName} overlaps ${directChildren[j].tagName} by ${xOverlap.toFixed(1)}x${yOverlap.toFixed(1)}`,
              );
            }
          }
        }
      }

      // 3. Text Clipping & Raw i18n Key Gate
      const clippedControls: string[] = [];
      const controlCandidates = Array.from(
        document.querySelectorAll(
          'button, [role="tab"], [data-slot="badge"], .rh-rail-item',
        ),
      );
      for (const el of controlCandidates) {
        if (!isVisible(el)) continue;
        const style = window.getComputedStyle(el);
        const isClippedHidden =
          style.overflow === 'hidden' ||
          style.overflowX === 'hidden' ||
          style.textOverflow === 'ellipsis';
        // Skip intentionally truncating containers like breadcrumb/treeitem/log preview
        if (
          el.closest('header') ||
          el.closest('[role="treeitem"]') ||
          el.classList.contains('truncate') ||
          el.querySelector('.truncate')
        ) {
          continue;
        }
        if (isClippedHidden) {
          if (el.scrollWidth > el.clientWidth + 2 || el.scrollHeight > el.clientHeight + 2) {
            clippedControls.push(
              `${el.tagName}[${el.getAttribute('aria-label') || el.textContent?.trim().slice(0, 30)}] scroll=${el.scrollWidth}x${el.scrollHeight} client=${el.clientWidth}x${el.clientHeight}`,
            );
          }
        }
      }

      const rawKeyViolations: string[] = [];
      const badStrings: string[] = [];
      const RAW_KEY_RE =
        /\b(?:core|host|workflow|settings|updater|vault|export)\.[a-z0-9_]+(?:\.[a-z0-9_]+)+\b/g;
      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      let node: Node | null = walker.nextNode();
      while (node) {
        const parent = node.parentElement;
        if (parent && isVisible(parent)) {
          const tag = parent.tagName;
          const inCodeOrInput =
            tag === 'TEXTAREA' ||
            tag === 'INPUT' ||
            tag === 'PRE' ||
            tag === 'CODE' ||
            tag === 'SCRIPT' ||
            tag === 'STYLE' ||
            Boolean(parent.closest('pre, code, [data-slot="code-block"], [data-slot="diff-block"], .xterm'));
          const text = (node.textContent || '').trim();
          if (text) {
            if (text.includes('[object Object]') || (!inCodeOrInput && /\bundefined\b/.test(text))) {
              badStrings.push(text.slice(0, 80));
            }
            if (!inCodeOrInput) {
              const matches = text.match(RAW_KEY_RE) || [];
              for (const m of matches) {
                if (
                  m === 'settings.json' ||
                  m === 'export.refundTicketLocale' ||
                  m.startsWith('agent.capabilities.')
                ) {
                  continue;
                }
                rawKeyViolations.push(m);
              }
            }
          }
        }
        node = walker.nextNode();
      }

      // 4. cjkInMonoCount === 0 Gate
      const cjkMonoViolations: Array<{ selector: string; chars: string }> = [];
      let cjkInMonoCount = 0;
      const monoCandidates = Array.from(document.querySelectorAll('*'));
      for (const el of monoCandidates) {
        if (!isVisible(el)) continue;
        const tag = el.tagName;
        if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'TEXTAREA' || tag === 'INPUT') continue;
        if (allowUserPtyCjk && el.closest('.xterm, [data-testid^="ssh-xterm-"]')) continue;
        const cs = window.getComputedStyle(el);
        const ff = (cs.fontFamily || '').toLowerCase();
        const isMonoEl =
          tag === 'CODE' ||
          tag === 'PRE' ||
          tag === 'KBD' ||
          el.getAttribute('role') === 'log' ||
          el.classList.contains('mono') ||
          el.classList.contains('rh-term') ||
          ff.includes('jetbrains mono') ||
          ff.includes('monospace') ||
          ff.includes('cascadia code');
        if (!isMonoEl) continue;

        // Only inspect direct text children of this element to avoid double counting ancestors
        for (const child of Array.from(el.childNodes)) {
          if (child.nodeType !== Node.TEXT_NODE) continue;
          const txt = child.textContent || '';
          const hits = txt.match(CJK_RE);
          if (hits && hits.length > 0) {
            cjkInMonoCount += hits.length;
            cjkMonoViolations.push({
              selector:
                el.getAttribute('data-testid') ||
                el.getAttribute('aria-label') ||
                `${tag}.${Array.from(el.classList).join('.')}`,
              chars: hits.join('').slice(0, 24),
            });
          }
        }
      }

      // 5. Theme Token Snapshot
      const rootStyle = window.getComputedStyle(docEl);
      const theme = docEl.getAttribute('data-theme') || 'light';
      const tokenNames = [
        '--rh-bg-canvas',
        '--rh-bg-surface',
        '--rh-bg-subtle',
        '--rh-bg-muted',
        '--rh-bg-input',
        '--rh-bg-terminal',
        '--rh-text-primary',
        '--rh-text-secondary',
        '--rh-text-muted',
        '--rh-text-on-primary',
        '--rh-primary',
        '--rh-brand-text',
        '--rh-success',
        '--rh-warning',
        '--rh-danger',
        '--rh-agent',
        '--rh-agent-text',
        '--rh-node-trigger',
        '--rh-node-scope',
        '--rh-node-inspect',
        '--rh-node-gate',
        '--rh-node-action',
        '--rh-node-agent',
      ];
      const tokens: Record<string, string> = {};
      for (const name of tokenNames) {
        tokens[name] = rootStyle.getPropertyValue(name).trim().toLowerCase();
      }
      const termFg = rootStyle.getPropertyValue('--rh-term-fg').trim().toLowerCase();

      // 6. Accessibility Gate
      const missingA11yNames: string[] = [];
      const interactiveEls = Array.from(
        document.querySelectorAll(
          'button, input:not([type="hidden"]), select, textarea, [role="switch"], [role="tab"]',
        ),
      );
      for (const el of interactiveEls) {
        if (!isVisible(el)) continue;
        // Skip internal Base UI shadow inputs (aria-hidden="true" or tabIndex=-1) and xterm internal textarea
        if (
          el.classList.contains('xterm-helper-textarea') ||
          el.getAttribute('aria-hidden') === 'true' ||
          el.getAttribute('tabindex') === '-1'
        ) {
          continue;
        }
        const ariaLabel = (el.getAttribute('aria-label') || '').trim();
        const ariaLabelledBy = (el.getAttribute('aria-labelledby') || '').trim();
        const title = (el.getAttribute('title') || '').trim();
        const text = (el.textContent || '').trim();
        const id = el.getAttribute('id');
        const hasForLabel = id ? Boolean(document.querySelector(`label[for="${CSS.escape(id)}"]`)) : false;
        const insideLabel = Boolean(el.closest('label'));
        const placeholder = (el.getAttribute('placeholder') || '').trim();
        if (
          !ariaLabel &&
          !ariaLabelledBy &&
          !title &&
          !text &&
          !hasForLabel &&
          !insideLabel &&
          !placeholder
        ) {
          missingA11yNames.push(
            `${el.tagName}[data-testid=${el.getAttribute('data-testid') || 'none'}]`,
          );
        }
      }

      const invalidDialogs: string[] = [];
      for (const dlg of Array.from(document.querySelectorAll('[role="dialog"]'))) {
        if (!isVisible(dlg)) continue;
        // Non-modal popovers (@base-ui/react PopoverPopup) use role="dialog" without aria-modal
        if (dlg.getAttribute('data-slot') === 'popover-popup') continue;
        if (dlg.getAttribute('aria-modal') !== 'true') {
          invalidDialogs.push(
            dlg.getAttribute('data-testid') || dlg.getAttribute('aria-label') || 'dialog',
          );
        }
      }

      return {
        docOverflow,
        docScrollWidth: docEl.scrollWidth,
        docClientWidth: docEl.clientWidth,
        bodyOverflow,
        paneOverflows,
        shellOverlap,
        clippedControls,
        rawKeyViolations,
        badStrings,
        cjkInMonoCount,
        cjkMonoViolations,
        theme,
        tokens,
        termFg,
        missingA11yNames,
        invalidDialogs,
      };
    },
    { allowUserPtyCjk: Boolean(opts.allowUserPtyCjk) },
  );

  expect(
    domReport.docOverflow,
    `${ctxLabel}documentElement horizontal overflow: scrollWidth=${domReport.docScrollWidth} clientWidth=${domReport.docClientWidth}`,
  ).toBe(false);
  expect(domReport.bodyOverflow, `${ctxLabel}body horizontal overflow`).toBe(false);
  expect(domReport.paneOverflows, `${ctxLabel}pane viewport overflows`).toEqual([]);
  expect(domReport.shellOverlap, `${ctxLabel}shell sibling pane overlaps`).toEqual([]);
  expect(domReport.clippedControls, `${ctxLabel}clipped controls`).toEqual([]);
  expect(domReport.rawKeyViolations, `${ctxLabel}raw i18n keys`).toEqual([]);
  expect(domReport.badStrings, `${ctxLabel}undefined/[object Object] strings`).toEqual([]);
  expect(
    domReport.cjkInMonoCount,
    `${ctxLabel}CJK chars in monospace elements: ${JSON.stringify(domReport.cjkMonoViolations)}`,
  ).toBe(0);
  expect(domReport.missingA11yNames, `${ctxLabel}interactive elements missing accessible name`).toEqual([]);
  expect(domReport.invalidDialogs, `${ctxLabel}dialogs missing aria-modal="true"`).toEqual([]);

  if (!opts.skipTokenExactMatch) {
    const expectedMap = domReport.theme === 'dark' ? DARK_TOKENS : LIGHT_TOKENS;
    for (const [k, expectedVal] of Object.entries(expectedMap)) {
      expect(normalizeColorHex(domReport.tokens[k]), `${ctxLabel}token ${k} (${domReport.theme})`).toBe(
        normalizeColorHex(expectedVal),
      );
    }
  }

  if (!opts.skipContrastCheck) {
    const t = domReport.tokens;
    expect(
      contrastRatio(t['--rh-text-primary'], t['--rh-bg-canvas']),
      `${ctxLabel}contrast text-primary / bg-canvas`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      contrastRatio(t['--rh-text-primary'], t['--rh-bg-surface']),
      `${ctxLabel}contrast text-primary / bg-surface`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      contrastRatio(t['--rh-text-secondary'], t['--rh-bg-surface']),
      `${ctxLabel}contrast text-secondary / bg-surface`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      contrastRatio(t['--rh-text-muted'], t['--rh-bg-surface']),
      `${ctxLabel}contrast text-muted / bg-surface`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      contrastRatio(t['--rh-text-on-primary'], t['--rh-primary']),
      `${ctxLabel}contrast text-on-primary / primary`,
    ).toBeGreaterThanOrEqual(4.5);
    expect(
      contrastRatio(domReport.termFg, t['--rh-bg-terminal']),
      `${ctxLabel}contrast term-fg / bg-terminal`,
    ).toBeGreaterThanOrEqual(4.5);
  }
}
