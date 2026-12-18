import { useEffect, useState } from 'react';
import { ChatGlyph } from './icons/ChatGlyph';

interface ConfirmDialogProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel: string;
  cancelLabel: string;
  danger?: boolean;
  inputValue?: string;
  inputPlaceholder?: string;
  busy?: boolean;
  onConfirm: (value?: string) => void;
  onCancel: () => void;
}

export function ConfirmDialog({
  open,
  title,
  message,
  confirmLabel,
  cancelLabel,
  danger = false,
  inputValue,
  inputPlaceholder,
  busy = false,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const [val, setVal] = useState(inputValue ?? '');

  useEffect(() => {
    if (open) setVal(inputValue ?? '');
  }, [open, inputValue]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) {
        e.preventDefault();
        e.stopPropagation();
        onCancel();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [open, busy, onCancel]);

  if (!open) return null;

  const isPrompt = inputValue !== undefined;

  return (
    <div className="mx-modal-backdrop" onMouseDown={() => !busy && onCancel()} role="dialog" aria-modal="true" aria-label={title}>
      <div className="mx-modal-card compact" onMouseDown={(e) => e.stopPropagation()}>
        <div className="mx-modal-head">
          <h3 className="mx-modal-title">{title}</h3>
          <button type="button" className="mx-btn mx-btn-icon" onClick={onCancel} disabled={busy} aria-label={cancelLabel}>
            <ChatGlyph name="close" size={16} />
          </button>
        </div>
        <div className="mx-modal-body">
          {message && <p style={{ margin: 0, color: 'var(--mx-subtext)', fontSize: 13 }}>{message}</p>}
          {isPrompt && (
            <input
              type="text"
              className="mx-input"
              value={val}
              placeholder={inputPlaceholder}
              autoFocus
              onChange={(e) => setVal(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && val.trim() && !busy) {
                  e.preventDefault();
                  onConfirm(val.trim());
                }
              }}
            />
          )}
        </div>
        <div className="mx-modal-foot">
          <button type="button" className="mx-btn mx-btn-outlined" onClick={onCancel} disabled={busy}>
            {cancelLabel}
          </button>
          <button
            type="button"
            className={`mx-btn ${danger ? 'mx-btn-danger' : 'mx-btn-primary'}`}
            disabled={busy || (isPrompt && !val.trim())}
            onClick={() => onConfirm(isPrompt ? val.trim() : undefined)}
          >
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
