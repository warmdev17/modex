import { Fragment, useRef, useState } from 'react';
import { Bell, FolderOpen, RotateCcw, Volume2 } from 'lucide-react';
import type { Dict } from '../../i18n/strings';
import { isTauriRuntime } from '../../lib/bridgeConfig';
import { pickNativeFile } from '../../lib/tauriNative';
import type { NotificationClientConfig } from '../../lib/types';
import { SheetSwitchControl } from './SettingsControls';

const SOUND_EXTENSIONS = ['wav', 'mp3', 'ogg', 'oga', 'm4a', 'flac', 'opus', 'aac', 'webm'];

function soundBasename(rawPath: string): string {
  const parts = rawPath.split(/[/\\]+/).filter(Boolean);
  return parts[parts.length - 1] ?? rawPath;
}

interface NotificationsTabProps {
  t: Dict;
  notifPrefs: NotificationClientConfig;
  onChangeNotifications?: (next: NotificationClientConfig) => void;
  onSendTestNotification?: () => void;
  onPreviewNotificationSound?: () => void;
  onSelectCustomSoundPath?: (path: string) => Promise<void> | void;
  onUploadNotificationSound?: (file: File) => Promise<void> | void;
}

export function NotificationsTab({
  t,
  notifPrefs,
  onChangeNotifications,
  onSendTestNotification,
  onPreviewNotificationSound,
  onSelectCustomSoundPath,
  onUploadNotificationSound,
}: NotificationsTabProps) {
  const [browserPerm, setBrowserPerm] = useState<string>(() =>
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const customSoundPath = notifPrefs.custom_sound_path?.trim() ?? '';

  const handleChooseSound = async () => {
    if (isTauriRuntime()) {
      const picked = await pickNativeFile({
        title: t.notifSoundDialogTitle,
        filters: [{ name: 'Audio', extensions: SOUND_EXTENSIONS }],
      });
      if (!picked) return;
      if (onSelectCustomSoundPath) {
        await onSelectCustomSoundPath(picked);
      } else {
        onChangeNotifications?.({ ...notifPrefs, custom_sound_path: picked });
      }
      return;
    }
    fileInputRef.current?.click();
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <input
        ref={fileInputRef}
        type="file"
        accept="audio/*,.wav,.mp3,.ogg,.oga,.m4a,.flac,.opus,.aac,.webm"
        style={{ display: 'none' }}
        onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = '';
          if (file) {
            void onUploadNotificationSound?.(file);
          }
        }}
      />

      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
        <span style={{ fontSize: 12.5, color: 'var(--mx-subtext)', flex: '1 1 260px', minWidth: 0 }}>{t.notificationsSubtitle}</span>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0 }}>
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
            <Fragment key={key}>
              <div className="mx-sheet-row">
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
              {key === 'sound' && (
                <div className="mx-sheet-row" style={{ flexWrap: 'wrap', gap: 10 }}>
                  <div className="mx-sheet-row-text">
                    <span className="mx-sheet-row-title">{t.notifCustomSound}</span>
                    <span
                      className="mx-sheet-row-desc"
                      title={customSoundPath || undefined}
                      style={{ wordBreak: 'break-all' }}
                    >
                      {customSoundPath ? soundBasename(customSoundPath) : t.notifCustomSoundDefault}
                    </span>
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                    <button
                      type="button"
                      className="mx-btn mx-btn-sm mx-btn-outlined"
                      onClick={() => onPreviewNotificationSound?.()}
                    >
                      <Volume2 size={13} />
                      <span>{t.notifPreviewSound}</span>
                    </button>
                    <button
                      type="button"
                      className="mx-btn mx-btn-sm mx-btn-outlined"
                      onClick={() => void handleChooseSound()}
                    >
                      <FolderOpen size={13} />
                      <span>{t.notifChooseSound}</span>
                    </button>
                    {customSoundPath && (
                      <button
                        type="button"
                        className="mx-btn mx-btn-sm mx-btn-outlined"
                        onClick={() => onChangeNotifications?.({ ...notifPrefs, custom_sound_path: '' })}
                      >
                        <RotateCcw size={13} />
                        <span>{t.notifResetSound}</span>
                      </button>
                    )}
                  </div>
                </div>
              )}
            </Fragment>
          );
        })}
      </div>
    </div>
  );
}
