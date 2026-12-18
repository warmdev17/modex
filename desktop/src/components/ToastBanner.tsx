import { ChatGlyph } from './icons/ChatGlyph';
import type { ToastItem } from '../lib/types';

interface ToastBannerProps {
  toasts: ToastItem[];
}

export function ToastBanner({ toasts }: ToastBannerProps) {
  if (toasts.length === 0) return null;
  return (
    <div style={{ position: 'fixed', bottom: 20, right: 20, zIndex: 100, display: 'flex', flexDirection: 'column', gap: 8 }}>
      {toasts.map((item) => (
        <div
          key={item.id}
          className={`mx-toast ${item.isError ? 'error' : ''}`}
          style={{ position: 'static' }}
          role={item.isError ? 'alert' : 'status'}
        >
          <span className={`mx-dot ${item.isError ? 'err' : 'accent'}`} />
          <span style={{ flex: 1 }}>{item.text}</span>
          <ChatGlyph name="close" size={13} style={{ opacity: 0.45 }} />
        </div>
      ))}
    </div>
  );
}
