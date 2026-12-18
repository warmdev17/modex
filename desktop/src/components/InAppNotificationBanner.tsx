import { useEffect, useState } from 'react';
import { AgentIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { inAppBannerAutoDismissMs, type InAppNotificationItem } from '../lib/notifications';
import type { Dict } from '../i18n/strings';

interface InAppNotificationBannerProps {
  t: Dict;
  items: InAppNotificationItem[];
  onOpen: (item: InAppNotificationItem) => void;
  onDismiss: (id: number) => void;
}

interface BannerCardProps {
  t: Dict;
  item: InAppNotificationItem;
  onOpen: (item: InAppNotificationItem) => void;
  onDismiss: (id: number) => void;
}

function NotificationBannerCard({ t, item, onOpen, onDismiss }: BannerCardProps) {
  const [hovered, setHovered] = useState(false);

  useEffect(() => {
    if (hovered) return;
    const ms = inAppBannerAutoDismissMs(item.kind);
    const timer = window.setTimeout(() => {
      onDismiss(item.id);
    }, ms);
    return () => window.clearTimeout(timer);
  }, [hovered, item.id, item.kind, onDismiss]);

  const statusTone =
    item.kind === 'decision_required'
      ? 'warning'
      : item.kind === 'turn_failed'
        ? 'danger'
        : 'success';

  return (
    <div
      className={`mx-notif-banner ${statusTone}`}
      role="status"
      aria-label={item.heading}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      onClick={() => onOpen(item)}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onOpen(item);
        }
      }}
      tabIndex={0}
    >
      <div className="mx-notif-icon-wrap">
        <AgentIcon agent={item.agent} size={22} />
        <span className={`mx-notif-status-dot ${statusTone}`} />
      </div>
      <div className="mx-notif-body-col">
        <div className="mx-notif-heading">{item.heading}</div>
        <div className="mx-notif-body">{item.body}</div>
      </div>
      <button
        type="button"
        className="mx-btn mx-btn-icon mx-notif-close"
        aria-label={t.dismissNotification}
        onClick={(e) => {
          e.stopPropagation();
          onDismiss(item.id);
        }}
      >
        <ChatGlyph name="close" size={15} />
      </button>
    </div>
  );
}

export function InAppNotificationBanner({ t, items, onOpen, onDismiss }: InAppNotificationBannerProps) {
  if (items.length === 0) return null;
  const visible = items.slice(0, 3);
  return (
    <div className="mx-notif-stack" aria-live="polite">
      {visible.map((item) => (
        <NotificationBannerCard key={item.id} t={t} item={item} onOpen={onOpen} onDismiss={onDismiss} />
      ))}
    </div>
  );
}
