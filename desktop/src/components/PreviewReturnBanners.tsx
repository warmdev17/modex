import { ChatGlyph } from './icons/ChatGlyph';
import type { Dict } from '../i18n/strings';
import { previewDisplayLabel, type PreviewSuggestion } from '../lib/previewModel';
import type { PreviewTarget, PreviewTunnelSession } from '../lib/types';

interface PreviewReturnBannersProps {
  t: Dict;
  previewOpen: boolean;
  previewSupported: boolean;
  livePreview: { target: PreviewTarget; session: PreviewTunnelSession } | null;
  autoSuggestion: PreviewSuggestion | null;
  onOpenLivePreview: () => void;
  onDismissLivePreview: () => void;
  onOpenAutoSuggestion: () => void;
  onDismissAutoSuggestion: () => void;
}

export function PreviewReturnBanners({
  t,
  previewOpen,
  previewSupported,
  livePreview,
  autoSuggestion,
  onOpenLivePreview,
  onDismissLivePreview,
  onOpenAutoSuggestion,
  onDismissAutoSuggestion,
}: PreviewReturnBannersProps) {
  if (!previewOpen && livePreview) {
    return (
      <div className="mx-preview-return-bar" role="status">
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
          <span className="mx-dot ok" />
          <span>
            {t.previewReturnBar}{' '}
            <strong className="mono">:{livePreview.target.port}</strong>
          </span>
        </span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-primary"
            onClick={onOpenLivePreview}
          >
            <ChatGlyph name="preview" size={12} />
            <span>{t.previewOpenAction}</span>
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-sm"
            onClick={onDismissLivePreview}
          >
            {t.close}
          </button>
        </div>
      </div>
    );
  }

  if (!previewOpen && !livePreview && autoSuggestion && previewSupported) {
    return (
      <div className="mx-preview-return-bar" role="status">
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
          <span className="mx-dot ok" />
          <span>
            {t.previewOpenBanner}{' '}
            <strong className="mono">:{autoSuggestion.target.port}</strong> (
            {previewDisplayLabel(autoSuggestion.target)})
          </span>
        </span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-primary"
            onClick={onOpenAutoSuggestion}
          >
            <ChatGlyph name="preview" size={12} />
            <span>{t.previewOpenAction}</span>
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-sm"
            onClick={onDismissAutoSuggestion}
          >
            {t.close}
          </button>
        </div>
      </div>
    );
  }

  return null;
}
