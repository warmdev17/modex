import { useState } from 'react';
import { Bell } from 'lucide-react';
import type { Dict } from '../../i18n/strings';
import { isTauriRuntime } from '../../lib/bridgeConfig';
import type { NotificationClientConfig } from '../../lib/types';
import { SheetSwitchControl } from './SettingsControls';

interface NotificationsTabProps {
  t: Dict;
  notifPrefs: NotificationClientConfig;
  onChangeNotifications?: (next: NotificationClientConfig) => void;
  onSendTestNotification?: () => void;
}

export function NotificationsTab({
  t,
  notifPrefs,
  onChangeNotifications,
  onSendTestNotification,
}: NotificationsTabProps) {
  const [browserPerm, setBrowserPerm] = useState<string>(() =>
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
        <span style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.notificationsSubtitle}</span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          {!isTauriRuntime() && browserPerm !== 'unsupported' && (
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={browserPerm === 'granted'}
              onClick={() => {
                if (typeof Notification === 'undefined' || !Notification.requestPermission) return;
                void Notification.requestPermission().then((res) => setBrowserPerm(res));
              }}
            >
              <Bell size={13} />
              <span>{browserPerm === 'granted' ? t.notifBrowserGranted : t.notifBrowserPermission}</span>
            </button>
          )}
          <button
            type="button"
            className="mx-btn mx-btn-sm mx-btn-primary"
            onClick={() => onSendTestNotification?.()}
          >
            <Bell size={13} />
            <span>{t.notifSendTest}</span>
          </button>
        </div>
      </div>

      <div className="mx-sheet-group">
        {(
          [
            ['in_app', t.notifInApp, t.notifInAppDesc],
            ['os', t.notifOS, t.notifOSDesc],
            ['on_turn_completed', t.notifTurnCompleted, t.notifTurnCompletedDesc],
            ['on_turn_failed', t.notifTurnFailed, t.notifTurnFailedDesc],
            ['on_decision_required', t.notifDecisionRequired, t.notifDecisionRequiredDesc],
            ['sound', t.notifSound, t.notifSoundDesc],
            ['when_unfocused_only', t.notifWhenUnfocused, t.notifWhenUnfocusedDesc],
          ] as Array<[keyof NotificationClientConfig, string, string]>
        ).map(([key, label, desc]) => {
          const enabled = Boolean(notifPrefs[key]);
          return (
            <div key={key} className="mx-sheet-row">
              <div className="mx-sheet-row-text">
                <span className="mx-sheet-row-title">{label}</span>
                <span className="mx-sheet-row-desc">{desc}</span>
              </div>
              <SheetSwitchControl
                label={label}
                checked={enabled}
                onToggle={() => onChangeNotifications?.({ ...notifPrefs, [key]: !enabled })}
              />
            </div>
          );
        })}
      </div>
    </div>
  );
}
