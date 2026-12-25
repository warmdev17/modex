import { Component, type ErrorInfo, type ReactNode } from 'react';

interface ErrorBoundaryProps {
  children: ReactNode;
}

interface ErrorBoundaryState {
  error: Error | null;
}

export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('Modex Desktop render error:', error, info.componentStack);
  }

  render() {
    if (!this.state.error) return this.props.children;
    const message = this.state.error.message || 'An unexpected rendering error occurred.';
    return (
      <div
        role="alert"
        style={{
          minHeight: '100vh',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          padding: 24,
          background: 'var(--mx-base, #1E1E2E)',
          color: 'var(--mx-text, #CDD6F4)',
          fontFamily: 'system-ui, -apple-system, sans-serif',
        }}
      >
        <div
          style={{
            width: '100%',
            maxWidth: 460,
            background: 'var(--mx-mantle, #181825)',
            border: '0.5px solid var(--mx-hairline, #45475A)',
            borderRadius: 'var(--mx-r-card, 16px)',
            padding: 20,
            display: 'flex',
            flexDirection: 'column',
            gap: 12,
          }}
        >
          <div style={{ fontSize: 16, fontWeight: 600 }}>Something went wrong</div>
          <div
            style={{
              fontSize: 13,
              lineHeight: 1.45,
              color: 'var(--mx-subtext, #BAC2DE)',
              wordBreak: 'break-word',
            }}
          >
            {message}
          </div>
          <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
            <button
              type="button"
              className="mx-btn mx-btn-primary"
              style={{
                height: 34,
                padding: '0 14px',
                borderRadius: 'var(--mx-r-pill, 999px)',
                border: 'none',
                background: 'var(--mx-accent, #89B4FA)',
                color: '#11111B',
                fontWeight: 600,
                fontSize: 13,
                cursor: 'pointer',
              }}
              onClick={() => window.location.reload()}
            >
              Reload
            </button>
          </div>
        </div>
      </div>
    );
  }
}
