import { useEffect } from 'react';
import { ChatGlyph } from './icons/ChatGlyph';

interface ImageLightboxProps {
  open: boolean;
  src: string;
  alt: string;
  onClose: () => void;
}

export function ImageLightbox({ open, src, alt, onClose }: ImageLightboxProps) {
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [open, onClose]);

  if (!open || !src) return null;

  return (
    <div
      className="mx-lightbox-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={alt || 'Image preview'}
      onClick={onClose}
    >
      <img
        className="mx-lightbox-img"
        src={src}
        alt={alt || 'Attachment preview'}
        onClick={(e) => e.stopPropagation()}
      />
      <div className="mx-lightbox-bar" onClick={(e) => e.stopPropagation()}>
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', flex: 1 }}>
          {alt || 'Image preview'}
        </span>
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 26, height: 26 }}
          onClick={onClose}
          aria-label="Close preview"
        >
          <ChatGlyph name="close" size={14} />
        </button>
      </div>
    </div>
  );
}
