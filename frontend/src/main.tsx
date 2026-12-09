import { Component, StrictMode, type ErrorInfo, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import './styles/app.css';
import './styles/shell.css';
import {
  ensureLocaleLoaded,
  readCachedLocaleHint,
  resolveEffectiveLocale,
  stripCjkInMono,
} from './lib/i18n';

interface ErrorBoundaryState {
  error: Error | null;
}

class RootErrorBoundary extends Component<{ children: ReactNode }, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error('[RouteHelm] Uncaught render error:', error, info.componentStack);
  }

  render(): ReactNode {
    if (!this.state.error) return this.props.children;
    const rawLang =
      (typeof document !== 'undefined' ? document.documentElement.lang : '') ||
      (typeof navigator !== 'undefined' ? navigator.language : '') ||
      'en-US';
    const isZh = rawLang.toLowerCase().startsWith('zh');
    const title = isZh ? 'RouteHelm 渲染异常' : 'RouteHelm Render Error';
    const reloadLabel = isZh ? '重新加载界面' : 'Reload Interface';
    const message = stripCjkInMono(
      this.state.error.stack || this.state.error.message || 'Unknown render error',
    );
    return (
      <div
        role="alert"
        style={{
          display: 'flex',
          flexDirection: 'column',
          gap: '12px',
          padding: '24px',
          height: '100vh',
          background: 'var(--rh-bg-canvas, #f7f8fa)',
          color: 'var(--rh-text-primary, #0f172a)',
          fontFamily: 'var(--rh-font-sans, sans-serif)',
        }}
      >
        <div style={{ fontSize: '15px', fontWeight: 600 }}>{title}</div>
        <pre
          style={{
            margin: 0,
            padding: '12px',
            borderRadius: '8px',
            background: 'var(--rh-bg-surface, #ffffff)',
            border: '1px solid var(--rh-border-default, #e2e8f0)',
            overflow: 'auto',
            maxHeight: '60vh',
            fontSize: '12px',
            whiteSpace: 'pre-wrap',
            wordBreak: 'break-word',
          }}
        >
          {message}
        </pre>
        <div>
          <button
            type="button"
            onClick={() => window.location.reload()}
            style={{
              padding: '6px 14px',
              borderRadius: '6px',
              border: '1px solid var(--rh-border-default, #cbd5e1)',
              background: 'var(--rh-primary, #0284c7)',
              color: '#ffffff',
              fontSize: '12px',
              cursor: 'pointer',
            }}
          >
            {reloadLabel}
          </button>
        </div>
      </div>
    );
  }
}

async function mountApp(): Promise<void> {
  const isTrayView =
    typeof window !== 'undefined' &&
    new URLSearchParams(window.location.search).get('view') === 'tray';
  const RootView = isTrayView
    ? (await import('./features/tray/TrayPopoverApp')).TrayPopoverApp
    : (await import('./App')).App;
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <RootErrorBoundary>
        <RootView />
      </RootErrorBoundary>
    </StrictMode>,
  );
}

const cachedLocaleHint = readCachedLocaleHint();
if (cachedLocaleHint && resolveEffectiveLocale(cachedLocaleHint) !== 'zh-CN') {
  void ensureLocaleLoaded(cachedLocaleHint)
    .catch(() => undefined)
    .finally(() => {
      void mountApp();
    });
} else {
  void mountApp();
}
