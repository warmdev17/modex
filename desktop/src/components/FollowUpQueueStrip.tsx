import { ChevronDown, ChevronUp, FileText, Image as ImageIcon, ListPlus, Pause, Pencil, Play, X } from 'lucide-react';
import type { Dict } from '../i18n/strings';
import type { QueuedFollowUp } from '../lib/followUpQueue';

interface FollowUpQueueStripProps {
  t: Dict;
  items: QueuedFollowUp[];
  paused: boolean;
  isBusy: boolean;
  onTogglePause?: () => void;
  onDispatchNext?: () => void;
  onClear?: () => void;
  onMove?: (id: string, direction: 'up' | 'down') => void;
  onEdit?: (id: string) => void;
  onRemove?: (id: string) => void;
}

export function FollowUpQueueStrip({
  t,
  items,
  paused,
  isBusy,
  onTogglePause,
  onDispatchNext,
  onClear,
  onMove,
  onEdit,
  onRemove,
}: FollowUpQueueStripProps) {
  if (items.length === 0) return null;
  const showReorder = items.length > 1 && Boolean(onMove);
  return (
    <div className="mx-followup-strip" role="region" aria-label={t.followUpQueueTitle}>
      <div className="mx-followup-head">
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontWeight: 600 }}>
          <ListPlus size={13} style={{ color: 'var(--mx-accent)' }} aria-hidden="true" />
          <span>{`${t.followUpQueueTitle} (${items.length})`}</span>
          {!onTogglePause && paused && (
            <span className="mx-pill" style={{ height: 18, fontSize: 10, color: 'var(--mx-warning)', borderColor: 'var(--mx-warning)' }}>
              {t.followUpPaused}
            </span>
          )}
        </span>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
          {onTogglePause && (
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              style={{
                height: 22,
                padding: '0 9px',
                fontSize: 11,
                gap: 4,
                ...(paused ? { color: 'var(--mx-warning)', borderColor: 'var(--mx-warning)' } : {}),
              }}
              aria-pressed={paused}
              onClick={onTogglePause}
            >
              {paused ? <Play size={10} aria-hidden="true" /> : <Pause size={10} aria-hidden="true" />}
              <span>{paused ? t.followUpResume : t.followUpPause}</span>
            </button>
          )}
          {!isBusy && onDispatchNext && (
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary"
              style={{ height: 22, padding: '0 9px', fontSize: 11 }}
              onClick={onDispatchNext}
            >
              {t.followUpSendNext}
            </button>
          )}
          {onClear && (
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              style={{ height: 22, padding: '0 9px', fontSize: 11 }}
              onClick={onClear}
            >
              {t.followUpClear}
            </button>
          )}
        </span>
      </div>
      <div className="mx-followup-list">
        {items.map((item, idx) => {
          const atts = item.attachments ?? [];
          const attCount = atts.length;
          const allImages = attCount > 0 && atts.every((a) => a.kind === 'image');
          const displayLabel = item.text
            ? item.text
            : attCount === 1
              ? atts[0].name
              : `${attCount} attachments`;
          return (
            <div key={item.id} className="mx-followup-row">
              <span className="mono tabular" style={{ fontSize: 10.5, color: 'var(--mx-subtext)', flexShrink: 0 }}>
                {idx + 1}.
              </span>
              <span className="mx-followup-text" title={displayLabel}>
                {displayLabel}
              </span>
              {attCount > 0 && (
                <span
                  className="mx-pill tabular"
                  style={{ height: 18, padding: '0 6px', fontSize: 10, gap: 3, flexShrink: 0 }}
                  title={atts.map((a) => a.name).join(', ')}
                >
                  {allImages ? <ImageIcon size={10} aria-hidden="true" /> : <FileText size={10} aria-hidden="true" />}
                  <span>{attCount}</span>
                </span>
              )}
              {showReorder && (
                <>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon"
                    style={{ width: 22, height: 22, flexShrink: 0 }}
                    disabled={idx === 0}
                    aria-label={t.followUpMoveUp}
                    title={t.followUpMoveUp}
                    onClick={() => onMove?.(item.id, 'up')}
                  >
                    <ChevronUp size={12} />
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-icon"
                    style={{ width: 22, height: 22, flexShrink: 0 }}
                    disabled={idx === items.length - 1}
                    aria-label={t.followUpMoveDown}
                    title={t.followUpMoveDown}
                    onClick={() => onMove?.(item.id, 'down')}
                  >
                    <ChevronDown size={12} />
                  </button>
                </>
              )}
              {onEdit && (
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 22, height: 22, flexShrink: 0 }}
                  aria-label={t.followUpEdit}
                  title={t.followUpEdit}
                  onClick={() => onEdit(item.id)}
                >
                  <Pencil size={11} />
                </button>
              )}
              {onRemove && (
                <button
                  type="button"
                  className="mx-btn mx-btn-icon"
                  style={{ width: 22, height: 22, flexShrink: 0 }}
                  aria-label={t.followUpRemove}
                  title={t.followUpRemove}
                  onClick={() => onRemove(item.id)}
                >
                  <X size={11} />
                </button>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}
