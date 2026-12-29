import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Bell,
  Cpu,
  FileText,
  Keyboard,
  Monitor,
  Palette,
  Plug,
  Server,
  SlidersHorizontal,
  Users,
  type LucideIcon,
} from 'lucide-react';
import { AccountsSection } from './AccountsSection';
import { ConfirmDialog } from './ConfirmDialog';
import { HostsSection } from './HostsSection';
import { ChatGlyph } from './icons/ChatGlyph';
import {
  DEFAULT_DESKTOP_KEYBINDINGS,
  type DesktopKeybindingAction,
  eventToKeySpec,
  findKeybindingConflict,
} from '../lib/keybindings';
import { DEFAULT_NOTIFICATION_PREFS, normalizeNotificationPrefs } from '../lib/notifications';
import type { SnippetVars } from '../lib/snippets';
import type { ThemeMode } from '../theme/catalog';
import { DEFAULT_SPLIT_PANE_KEYBINDING, defaultDesktopPrefsSlice, type PersistedPrefs } from '../state/prefs';
import type { Dict, Lang } from '../i18n/strings';
import { settingsStringsFor } from '../i18n/settingsStrings';
import type {
  DesktopUpdateCheck,
  HostProfile,
  HostSaveInput,
  HostTestResult,
  NotificationClientConfig,
  ParsedPairURI,
  PromptSnippet,
  RelayDiscoveredHost,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';
import { AppearanceTab } from './settings/AppearanceTab';
import { LayoutTab } from './settings/LayoutTab';
import { ShortcutsTab } from './settings/ShortcutsTab';
import { SnippetsTab } from './settings/SnippetsTab';
import { NotificationsTab } from './settings/NotificationsTab';
import { ExtensionsTab } from './settings/ExtensionsTab';
import { ComputerUseTab } from './settings/ComputerUseTab';
import { HostDiagnosticsTab } from './settings/HostDiagnosticsTab';
import { useHostDiagnostics } from './settings/useHostDiagnostics';

export type SettingsTab =
  | 'appearance'
  | 'layout'
  | 'shortcuts'
  | 'snippets'
  | 'notifications'
  | 'accounts'
  | 'extensions'
  | 'computer'
  | 'hosts'
  | 'host';

interface SettingsModalProps {
  t: Dict;
  open: boolean;
  initialTab?: SettingsTab;
  workspace?: string;
  client: ModexWSClient | null;
  hosts?: HostProfile[];
  activeHostId?: string;
  loadingHosts?: boolean;
  switchingHost?: boolean;
  onConnectHost?: (id: string) => Promise<void>;
  onCloudHostConnected?: (res: { host_id: string; host_name: string; host_transport: string }) => Promise<void> | void;
  onCloudStateChanged?: (activeHostId?: string) => Promise<void> | void;
  onSaveHost?: (input: HostSaveInput) => Promise<HostProfile>;
  onDeleteHost?: (id: string) => Promise<{ ok: boolean; active_host_id: string }>;
  onTestHost?: (id: string) => Promise<HostTestResult>;
  onParsePairUri?: (uri: string) => Promise<ParsedPairURI>;
  onDiscoverRelayHosts?: (req: {
    host_id?: string;
    relay_url: string;
    relay_tls_pin?: string;
    relay_token?: string;
  }) => Promise<RelayDiscoveredHost[]>;
  incomingPairUri?: string;
  onConsumeIncomingPairUri?: () => void;
  themeMode: ThemeMode;
  darkThemeId: string;
  lightThemeId: string;
  accentId: string;
  lang: Lang;
  configDir?: string;
  notifications?: NotificationClientConfig;
  prefs?: PersistedPrefs;
  onUpdatePrefs?: (updater: (prev: PersistedPrefs) => PersistedPrefs) => void;
  onResetDesktopConfig?: () => Promise<void> | void;
  onChangeThemeMode: (mode: ThemeMode) => void;
  onSelectTheme: (id: string, isDark: boolean) => void;
  onSelectAccent: (id: string) => void;
  onChangeLang: (lang: Lang) => void;
  onChangeNotifications?: (next: NotificationClientConfig) => void;
  onSendTestNotification?: () => void;
  onPreviewNotificationSound?: () => void;
  onSelectCustomSoundPath?: (path: string) => Promise<void> | void;
  onUploadNotificationSound?: (file: File) => Promise<void> | void;
  onAccountsChanged?: () => void;
  snippets?: PromptSnippet[];
  loadingSnippets?: boolean;
  pinnedSnippetNames?: ReadonlySet<string> | string[];
  snippetVars?: SnippetVars;
  onTogglePinSnippet?: (name: string) => void;
  onMoveSnippet?: (name: string, dir: -1 | 1) => void;
  onRefreshSnippets?: (opts?: { silent?: boolean }) => Promise<void> | void;
  onSaveSnippet?: (input: { name: string; title?: string; description?: string; body: string; tags?: string[] }) => Promise<PromptSnippet>;
  onDeleteSnippet?: (name: string) => Promise<boolean>;
  onInsertSnippet?: (body: string, snippetName: string) => void;
  desktopUpdate?: DesktopUpdateCheck | null;
  onDesktopUpdateChecked?: (info: DesktopUpdateCheck) => void;
  connected?: boolean;
  computerSupported?: boolean;
  onOpenComputerView?: () => void;
  onComputerConfigUpdated?: () => void;
  onReplayOnboarding?: () => void;
  onClose: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function SettingsModal({
  t,
  open,
  initialTab = 'appearance',
  workspace = '',
  client,
  hosts = [],
  activeHostId = 'local',
  loadingHosts = false,
  switchingHost = false,
  onConnectHost,
  onCloudHostConnected,
  onCloudStateChanged,
  onSaveHost,
  onDeleteHost,
  onTestHost,
  onParsePairUri,
  onDiscoverRelayHosts,
  incomingPairUri,
  onConsumeIncomingPairUri,
  themeMode,
  darkThemeId,
  lightThemeId,
  accentId,
  lang,
  configDir,
  notifications,
  prefs,
  onUpdatePrefs,
  onResetDesktopConfig,
  onChangeThemeMode,
  onSelectTheme,
  onSelectAccent,
  onChangeLang,
  onChangeNotifications,
  onSendTestNotification,
  onPreviewNotificationSound,
  onSelectCustomSoundPath,
  onUploadNotificationSound,
  onAccountsChanged,
  snippets = [],
  loadingSnippets = false,
  pinnedSnippetNames,
  snippetVars,
  onTogglePinSnippet,
  onMoveSnippet,
  onRefreshSnippets,
  onSaveSnippet,
  onDeleteSnippet,
  onInsertSnippet,
  desktopUpdate = null,
  onDesktopUpdateChecked,
  connected = false,
  computerSupported = false,
  onOpenComputerView,
  onComputerConfigUpdated,
  onReplayOnboarding,
  onClose,
  onToast,
}: SettingsModalProps) {
  const notifPrefs = normalizeNotificationPrefs(notifications ?? DEFAULT_NOTIFICATION_PREFS);
  const st = useMemo(() => settingsStringsFor(lang), [lang]);
  const effectivePrefs = useMemo<PersistedPrefs>(
    () =>
      prefs ?? {
        ...defaultDesktopPrefsSlice(),
        themeMode,
        darkThemeId,
        lightThemeId,
        accentId,
        lang,
        detail: 'vibe',
        defaultAgent: '',
        defaultModels: {},
        notifications: notifPrefs,
      },
    [accentId, darkThemeId, lang, lightThemeId, notifPrefs, prefs, themeMode],
  );
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [capturingAction, setCapturingAction] = useState<DesktopKeybindingAction | null>(null);
  const [confirmResetDesktop, setConfirmResetDesktop] = useState(false);
  const [accountsSubDialogOpen, setAccountsSubDialogOpen] = useState(false);
  const hostDiag = useHostDiagnostics({
    open,
    active: tab === 'host',
    activeHostId,
    client,
    onToast,
  });

  const shortcutLabel = useCallback(
    (action: DesktopKeybindingAction): string => {
      switch (action) {
        case 'palette':
          return t.kbPalette;
        case 'toggle_sidebar':
          return t.kbToggleSidebar;
        case 'toggle_inspector':
          return t.kbToggleInspector;
        case 'toggle_terminal':
          return t.kbToggleTerminal;
        case 'toggle_preview':
          return t.kbTogglePreview;
        case 'toggle_split_pane':
          return st.kbToggleSplitPane;
        case 'toggle_mode':
          return t.kbToggleMode;
        case 'toggle_detail':
          return t.kbToggleDetail;
        case 'zoom_in':
          return t.kbZoomIn;
        case 'zoom_out':
          return t.kbZoomOut;
        case 'zoom_reset':
          return t.kbZoomReset;
      }
    },
    [st, t],
  );

  useEffect(() => {
    if (open) {
      setTab(initialTab);
    } else {
      setCapturingAction(null);
      setConfirmResetDesktop(false);
      setAccountsSubDialogOpen(false);
    }
  }, [initialTab, open]);

  useEffect(() => {
    if (tab !== 'shortcuts') {
      setCapturingAction(null);
    }
    setAccountsSubDialogOpen(false);
  }, [tab]);

  const onRefreshSnippetsRef = useRef(onRefreshSnippets);
  onRefreshSnippetsRef.current = onRefreshSnippets;

  useEffect(() => {
    if (open && tab === 'snippets') {
      void Promise.resolve(onRefreshSnippetsRef.current?.({ silent: true })).catch(() => undefined);
    }
  }, [open, tab]);

  useEffect(() => {
    if (!open || !capturingAction) {
      delete document.body.dataset.mxCapturingShortcut;
      return;
    }
    document.body.dataset.mxCapturingShortcut = 'true';
    const onKeyDown = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (e.key === 'Escape') {
        setCapturingAction(null);
        return;
      }
      if (['Control', 'Meta', 'Shift', 'Alt', 'AltGraph', 'CapsLock', 'OS', 'Super'].includes(e.key)) {
        return;
      }
      const candidate = eventToKeySpec(e);
      if (!candidate) {
        onToast(t.shortcutInvalidError, true);
        return;
      }
      const conflict = findKeybindingConflict(effectivePrefs.keybindings, capturingAction, candidate);
      if (conflict) {
        onToast(`${t.shortcutConflictError} (${shortcutLabel(conflict)})`, true);
        return;
      }
      onUpdatePrefs?.((prev) => ({
        ...prev,
        keybindings: {
          ...prev.keybindings,
          [capturingAction]: candidate,
        },
      }));
      setCapturingAction(null);
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => {
      delete document.body.dataset.mxCapturingShortcut;
      window.removeEventListener('keydown', onKeyDown, true);
    };
  }, [
    capturingAction,
    effectivePrefs.keybindings,
    onToast,
    onUpdatePrefs,
    open,
    shortcutLabel,
    t.shortcutConflictError,
    t.shortcutInvalidError,
  ]);

  useEffect(() => {
    if (!open || confirmResetDesktop || accountsSubDialogOpen || hostDiag.confirmCleanup || hostDiag.confirmUpdateApply || hostDiag.confirmLocalHostAction !== null || capturingAction) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [accountsSubDialogOpen, capturingAction, confirmResetDesktop, hostDiag.confirmCleanup, hostDiag.confirmLocalHostAction, hostDiag.confirmUpdateApply, onClose, open]);

  if (!open) return null;

  const navGroups: Array<{
    label: string;
    items: Array<{ key: SettingsTab; label: string; icon: LucideIcon }>;
  }> = [
    {
      label: t.settingsGroupApp,
      items: [
        { key: 'appearance', label: t.themeMode, icon: Palette },
        { key: 'layout', label: t.layoutTab, icon: SlidersHorizontal },
        { key: 'shortcuts', label: t.shortcutsTab, icon: Keyboard },
        { key: 'snippets', label: t.snippetsTab, icon: FileText },
        { key: 'notifications', label: t.notificationsTab, icon: Bell },
      ],
    },
    {
      label: t.settingsGroupHost,
      items: [
        { key: 'hosts', label: t.hostsTab, icon: Server },
        { key: 'host', label: 'Host', icon: Cpu },
        { key: 'accounts', label: t.accountsTab, icon: Users },
        { key: 'extensions', label: t.extensionsTab, icon: Plug },
        { key: 'computer', label: t.computerUseTab, icon: Monitor },
      ],
    },
  ];

  return (
    <div className="mx-modal-backdrop" onMouseDown={onClose} role="dialog" aria-modal="true" aria-label={t.settings}>
      <div className="mx-modal-card" style={{ maxWidth: 860, height: 'min(680px, 84vh)' }} onMouseDown={(e) => e.stopPropagation()}>
        <div className="mx-modal-head" style={{ gap: 10 }}>
          <h3 className="mx-modal-title">{t.settings}</h3>
          <button type="button" className="mx-btn mx-btn-icon" onClick={onClose} aria-label={t.close}>
            <ChatGlyph name="close" size={16} />
          </button>
        </div>

        <div className="mx-settings-shell">
          <nav className="mx-settings-nav" aria-label={t.settings}>
            {navGroups.map((group) => (
              <div key={group.label} className="mx-settings-nav-group">
                <div className="mx-settings-nav-group-label">{group.label}</div>
                {group.items.map(({ key: tabKey, label, icon: Icon }) => {
                  const active = tab === tabKey;
                  return (
                    <button
                      key={tabKey}
                      type="button"
                      className={`mx-settings-nav-item${active ? ' active' : ''}`}
                      aria-current={active ? 'page' : undefined}
                      onClick={() => setTab(tabKey)}
                    >
                      <Icon size={15} strokeWidth={1.75} className="mx-settings-nav-icon" aria-hidden="true" />
                      <span>{label}</span>
                    </button>
                  );
                })}
              </div>
            ))}
          </nav>

          <div className="mx-settings-content">
          {tab === 'appearance' ? (
            <AppearanceTab
              t={t}
              st={st}
              themeMode={themeMode}
              darkThemeId={darkThemeId}
              lightThemeId={lightThemeId}
              accentId={accentId}
              lang={lang}
              uiStyle={effectivePrefs.uiStyle}
              backdropIntensity={effectivePrefs.backdropIntensity}
              enhancedEffects={effectivePrefs.enhancedEffects}
              configDir={configDir}
              hasResetDesktopConfig={Boolean(onResetDesktopConfig)}
              onChangeThemeMode={onChangeThemeMode}
              onSelectTheme={onSelectTheme}
              onSelectAccent={onSelectAccent}
              onChangeLang={onChangeLang}
              onChangeUiStyle={(uiStyle) => onUpdatePrefs?.((prev) => ({ ...prev, uiStyle }))}
              onChangeBackdropIntensity={(backdropIntensity) =>
                onUpdatePrefs?.((prev) => ({ ...prev, backdropIntensity }))
              }
              onChangeEnhancedEffects={(enhancedEffects) =>
                onUpdatePrefs?.((prev) => ({ ...prev, enhancedEffects }))
              }
              onReplayOnboarding={
                onReplayOnboarding
                  ? () => {
                      onClose();
                      onReplayOnboarding();
                    }
                  : undefined
              }
              onRequestResetDesktop={() => setConfirmResetDesktop(true)}
              onToast={onToast}
            />
          ) : tab === 'layout' ? (
            <LayoutTab t={t} effectivePrefs={effectivePrefs} onUpdatePrefs={onUpdatePrefs} />
          ) : tab === 'shortcuts' ? (
            <ShortcutsTab
              t={t}
              keybindings={effectivePrefs.keybindings}
              capturingAction={capturingAction}
              shortcutLabel={shortcutLabel}
              onToggleCapture={(action) => setCapturingAction((cur) => (cur === action ? null : action))}
              onResetAction={(action) => {
                setCapturingAction(null);
                onUpdatePrefs?.((prev) => ({
                  ...prev,
                  keybindings: {
                    ...prev.keybindings,
                    [action]: DEFAULT_DESKTOP_KEYBINDINGS[action],
                  },
                }));
              }}
              onResetAll={() => {
                setCapturingAction(null);
                onUpdatePrefs?.((prev) => ({
                  ...prev,
                  keybindings: {
                    ...DEFAULT_DESKTOP_KEYBINDINGS,
                    toggle_split_pane: DEFAULT_SPLIT_PANE_KEYBINDING,
                  },
                }));
              }}
            />
          ) : tab === 'snippets' ? (
            <SnippetsTab
              t={t}
              open={open}
              snippets={snippets}
              loading={loadingSnippets}
              pinnedNames={pinnedSnippetNames}
              snippetVars={snippetVars}
              onTogglePinSnippet={onTogglePinSnippet}
              onMoveSnippet={onMoveSnippet}
              onRefresh={onRefreshSnippets}
              onSaveSnippet={onSaveSnippet ?? (async () => { throw new Error('Bridge unavailable'); })}
              onDeleteSnippet={onDeleteSnippet ?? (async () => false)}
              onInsertSnippet={
                onInsertSnippet
                  ? (body, snipName) => {
                      onInsertSnippet(body, snipName);
                      onClose();
                    }
                  : undefined
              }
              onSubDialogOpenChange={setAccountsSubDialogOpen}
              onToast={onToast}
            />
          ) : tab === 'notifications' ? (
            <NotificationsTab
              t={t}
              notifPrefs={notifPrefs}
              onChangeNotifications={onChangeNotifications}
              onSendTestNotification={onSendTestNotification}
              onPreviewNotificationSound={onPreviewNotificationSound}
              onSelectCustomSoundPath={onSelectCustomSoundPath}
              onUploadNotificationSound={onUploadNotificationSound}
            />
          ) : tab === 'accounts' ? (
            <AccountsSection
              key={activeHostId}
              t={t}
              st={st}
              client={client}
              workspace={workspace}
              onAccountsChanged={onAccountsChanged}
              onSubDialogOpenChange={setAccountsSubDialogOpen}
              onToast={onToast}
            />
          ) : tab === 'extensions' ? (
            <ExtensionsTab
              key={`${activeHostId}:${workspace}`}
              t={t}
              st={st}
              client={client}
              workspace={workspace}
              active={open && tab === 'extensions'}
              onToast={onToast}
            />
          ) : tab === 'computer' ? (
            <ComputerUseTab
              key={`computer:${activeHostId}`}
              t={t}
              connected={connected}
              client={client}
              computerSupported={computerSupported}
              onOpenComputerView={onOpenComputerView}
              onConfigUpdated={onComputerConfigUpdated}
              onToast={onToast}
            />
          ) : tab === 'hosts' ? (
            <HostsSection
              t={t}
              st={st}
              client={client}
              hosts={hosts}
              activeHostId={activeHostId}
              loading={loadingHosts}
              switchingHost={switchingHost}
              onConnectHost={onConnectHost ?? (async () => undefined)}
              onCloudHostConnected={onCloudHostConnected}
              onCloudStateChanged={onCloudStateChanged}
              onSaveHost={onSaveHost ?? (async () => { throw new Error('Bridge unavailable'); })}
              onDeleteHost={onDeleteHost ?? (async () => ({ ok: false, active_host_id: activeHostId }))}
              onTestHost={onTestHost ?? (async () => ({ ok: false, latency_ms: 0, error: 'Bridge unavailable' }))}
              onParsePairUri={onParsePairUri ?? (async () => { throw new Error('Bridge unavailable'); })}
              onDiscoverRelayHosts={onDiscoverRelayHosts ?? (async () => [])}
              incomingPairUri={incomingPairUri}
              onConsumeIncomingPairUri={onConsumeIncomingPairUri}
              onSubDialogChange={setAccountsSubDialogOpen}
              onToast={onToast}
            />
          ) : (
            <HostDiagnosticsTab
              t={t}
              st={st}
              client={client}
              activeHostId={activeHostId}
              diag={hostDiag}
              desktopUpdate={desktopUpdate}
              onDesktopUpdateChecked={onDesktopUpdateChecked}
              onToast={onToast}
            />
          )}
          </div>
        </div>
      </div>

      <ConfirmDialog
        open={confirmResetDesktop}
        title={t.resetDesktopDefaults}
        message={t.resetDesktopConfirmMsg}
        confirmLabel={t.resetDesktopDefaults}
        cancelLabel={t.cancel}
        danger
        onConfirm={() => {
          setConfirmResetDesktop(false);
          void onResetDesktopConfig?.();
        }}
        onCancel={() => setConfirmResetDesktop(false)}
      />
    </div>
  );
}
