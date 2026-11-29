import { Component, StrictMode, type ErrorInfo, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import '@xterm/xterm/css/xterm.css';
import './styles/app.css';
import './styles/shell.css';
import { App } from './App';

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
    const message = this.state.error.stack || this.state.error.message || 'Unknown render error';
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
        <div style={{ fontSize: '15px', fontWeight: 600 }}>RouteHelm 渲染异常</div>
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
            重新加载界面
          </button>
        </div>
      </div>
    );
  }
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <RootErrorBoundary>
      <App />
    </RootErrorBoundary>
  </StrictMode>,
);
