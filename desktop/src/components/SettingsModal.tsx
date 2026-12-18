import { useCallback, useEffect, useMemo, useState } from 'react';
import { Bell, Download, HardDrive, ShieldCheck } from 'lucide-react';
import { AccountsSection } from './AccountsSection';
import { ConfirmDialog } from './ConfirmDialog';
import { HostsSection } from './HostsSection';
import { ModexSelect } from './ModexSelect';
import { Skeleton, SkeletonLines } from './Skeleton';
import { ChatGlyph } from './icons/ChatGlyph';
import { isTauriRuntime } from '../lib/bridgeConfig';
import {
  DEFAULT_DESKTOP_KEYBINDINGS,
  DESKTOP_KEYBINDING_KEYS,
  type DesktopKeybindingAction,
  eventToKeySpec,
  findKeybindingConflict,
  formatKeySpecLabel,
} from '../lib/keybindings';
import { DEFAULT_NOTIFICATION_PREFS, normalizeNotificationPrefs } from '../lib/notifications';
import { parseHostUpdateApplyResult, parseHostUpdateCheck } from '../lib/parsers';
import type { ChatWidthChoice, DensityChoice, MonoFontChoice, SidebarPositionChoice, UIFontChoice } from '../theme/applyTheme';
import { ACCENT_PRESETS, MODEX_THEMES, type ThemeMode } from '../theme/catalog';
import { defaultDesktopPrefsSlice, type PersistedPrefs } from '../state/useModexStore';
import type { Dict, Lang } from '../i18n/strings';
import type {
  HostProfile,
  HostSaveInput,
  HostTestResult,
  HostUpdateApplyResult,
  HostUpdateCheck,
  NotificationClientConfig,
  ParsedPairURI,
  RelayDiscoveredHost,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export type SettingsTab = 'appearance' | 'layout' | 'shortcuts' | 'notifications' | 'accounts' | 'hosts' | 'host';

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
  onAccountsChanged?: () => void;
  onClose: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

interface DoctorReport {
  modex_version: string;
  host_version?: string;
  os: string;
  arch: string;
  summary: {
    passed: number;
    warnings: number;
    failed: number;
    ready_agents: number;
    total_agents: number;
  };
  agents: Array<{
    id: string;
    label: string;
    installed: boolean;
    ready: boolean;
    auth_status: string;
    auth_summary?: string;
    version?: string;
    reason?: string;
    fix?: string;
  }>;
  checks: Array<{
    id: string;
    name: string;
    status: string;
    summary: string;
    fix?: string;
  }>;
}

interface StorageStatusReport {
  state_dir: string;
  total_bytes: number;
  opencode_bytes: number;
  attachments: { bytes: number; count: number };
  checkpoints: { available: boolean; bytes: number; checkpoint_count: number; workspace_count: number; orphan_repo_count: number };
}

interface CleanupReport {
  dry_run: boolean;
  attachments_removed: number;
  checkpoints_removed: number;
  orphan_repos_removed: number;
  total_bytes_freed: number;
}

function fmtBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val < 10 && idx > 0 ? val.toFixed(1) : Math.round(val)} ${units[idx]}`;
}

function SheetSwitchControl({
  label,
  checked,
  onToggle,
}: {
  label: string;
  checked: boolean;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      className={`mx-switch ${checked ? 'on' : ''}`}
      onClick={onToggle}
    >
      <span className="mx-switch-thumb" />
    </button>
  );
}

function StepperControl({
  label,
  value,
  min,
  max,
  step,
  suffix = '',
  defaultValue,
  onChange,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  step: number;
  suffix?: string;
  defaultValue?: number;
  onChange: (next: number) => void;
}) {
  return (
    <div className="mx-stepper" role="group" aria-label={label}>
      <button
        type="button"
        className="mx-stepper-btn"
        aria-label={`Decrease ${label}`}
        disabled={value <= min}
        onClick={() => onChange(Math.max(min, value - step))}
      >
        -
      </button>
      <button
        type="button"
        className="mx-stepper-val"
        disabled={defaultValue === undefined || value === defaultValue}
        title={defaultValue !== undefined ? `Reset ${label} (${defaultValue}${suffix})` : undefined}
        onClick={() => {
          if (defaultValue !== undefined) onChange(defaultValue);
        }}
      >
        {value}
        {suffix}
      </button>
      <button
        type="button"
        className="mx-stepper-btn"
        aria-label={`Increase ${label}`}
        disabled={value >= max}
        onClick={() => onChange(Math.min(max, value + step))}
      >
        +
      </button>
    </div>
  );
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
  onSaveHost,
  onDeleteHost,
  onTestHost,
  onParsePairUri,
  onDiscoverRelayHosts,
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
  onAccountsChanged,
  onClose,
  onToast,
}: SettingsModalProps) {
  const notifPrefs = normalizeNotificationPrefs(notifications ?? DEFAULT_NOTIFICATION_PREFS);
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
        notifications: notifPrefs,
      },
    [accentId, darkThemeId, lang, lightThemeId, notifPrefs, prefs, themeMode],
  );
  const [browserPerm, setBrowserPerm] = useState<string>(() =>
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );
  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [capturingAction, setCapturingAction] = useState<DesktopKeybindingAction | null>(null);
  const [confirmResetDesktop, setConfirmResetDesktop] = useState(false);
  const [doctor, setDoctor] = useState<DoctorReport | null>(null);
  const [loadingDoctor, setLoadingDoctor] = useState(false);
  const [storage, setStorage] = useState<StorageStatusReport | null>(null);
  const [loadingStorage, setLoadingStorage] = useState(false);
  const [cleanupPreview, setCleanupPreview] = useState<CleanupReport | null>(null);
  const [confirmCleanup, setConfirmCleanup] = useState(false);
  const [cleaning, setCleaning] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<HostUpdateCheck | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [confirmUpdateApply, setConfirmUpdateApply] = useState(false);
  const [applyingUpdate, setApplyingUpdate] = useState(false);
  const [applyResult, setApplyResult] = useState<HostUpdateApplyResult | null>(null);
  const [accountsSubDialogOpen, setAccountsSubDialogOpen] = useState(false);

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
    [t],
  );

  useEffect(() => {
    if (open) {
      setTab(initialTab);
    } else {
      setCapturingAction(null);
      setConfirmResetDesktop(false);
      setAccountsSubDialogOpen(false);
      setConfirmCleanup(false);
      setConfirmUpdateApply(false);
    }
  }, [initialTab, open]);

  useEffect(() => {
    if (tab !== 'shortcuts') {
      setCapturingAction(null);
    }
  }, [tab]);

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

  const loadStorage = useCallback(async () => {
    if (!client) return;
    setLoadingStorage(true);
    try {
      const res = await client.call<StorageStatusReport>('storage/status', {});
      setStorage(res);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed loading host storage status', true);
    } finally {
      setLoadingStorage(false);
    }
  }, [client, onToast]);

  useEffect(() => {
    setDoctor(null);
    setLoadingDoctor(false);
    setStorage(null);
    setLoadingStorage(false);
    setCleanupPreview(null);
    setConfirmCleanup(false);
    setCleaning(false);
    setUpdateInfo(null);
    setCheckingUpdate(false);
    setConfirmUpdateApply(false);
    setApplyingUpdate(false);
    setApplyResult(null);
  }, [activeHostId]);

  useEffect(() => {
    if (open && tab === 'host' && !storage) {
      void loadStorage();
    }
  }, [loadStorage, open, storage, tab]);

  useEffect(() => {
    if (!open || confirmCleanup || confirmUpdateApply || confirmResetDesktop || accountsSubDialogOpen || capturingAction) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [accountsSubDialogOpen, capturingAction, confirmCleanup, confirmResetDesktop, confirmUpdateApply, onClose, open]);

  if (!open) return null;

  const darkThemes = MODEX_THEMES.filter((x) => x.palette.isDark);
  const lightThemes = MODEX_THEMES.filter((x) => !x.palette.isDark);

  const runDoctor = async () => {
    if (!client) return;
    setLoadingDoctor(true);
    try {
      const rep = await client.call<DoctorReport>('host/doctor', {});
      setDoctor(rep);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host doctor failed', true);
    } finally {
      setLoadingDoctor(false);
    }
  };

  const runCleanup = async (dryRun: boolean) => {
    if (!client) return;
    setCleaning(true);
    try {
      const params = dryRun
        ? { dry_run: true, prune_orphan_checkpoints: true }
        : { dry_run: false, prune_orphan_checkpoints: true, run_checkpoint_gc: true };
      const res = await client.call<CleanupReport>('storage/cleanup', params);
      setCleanupPreview(res);
      if (!dryRun) {
        setConfirmCleanup(false);
        await loadStorage();
        onToast(`Freed ${fmtBytes(res.total_bytes_freed)}`);
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Storage cleanup failed', true);
    } finally {
      setCleaning(false);
    }
  };

  const checkUpdates = async () => {
    if (!client) return;
    setCheckingUpdate(true);
    setApplyResult(null);
    try {
      const res = await client.call('host/update/check', {});
      setUpdateInfo(parseHostUpdateCheck(res));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Update check failed', true);
    } finally {
      setCheckingUpdate(false);
    }
  };

  const applyHostUpdate = async () => {
    if (!client || !updateInfo || applyingUpdate) return;
    setApplyingUpdate(true);
    try {
      const params: Record<string, unknown> = { reload: true };
      if (updateInfo.latestVersion) params.version = updateInfo.latestVersion;
      const raw = await client.call('host/update/apply', params, 130_000);
      const res = parseHostUpdateApplyResult(raw);
      setApplyResult(res);
      setConfirmUpdateApply(false);
      onToast(res.reloadNote || (res.updated ? `Updated host to ${res.targetVersion}` : 'Host is already up to date'));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Host update apply failed', true);
    } finally {
      setApplyingUpdate(false);
    }
  };

  const renderThemeGrid = (list: typeof MODEX_THEMES, activeId: string, isDark: boolean) => (
    <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(195px, 1fr))', gap: 8 }}>
      {list.map((spec) => {
        const selected = spec.id === activeId;
        return (
          <button
            key={spec.id}
            type="button"
            className={`mx-agent-card ${selected ? 'selected' : ''}`}
            style={{ padding: '9px 10px', flexDirection: 'column', alignItems: 'stretch', gap: 6 }}
            onClick={() => onSelectTheme(spec.id, isDark)}
          >
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
              <span style={{ fontSize: 13, fontWeight: 600, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {lang === 'vi' ? spec.nameVi : spec.nameEn}
              </span>
              {selected && <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-accent)' }} />}
            </div>
            <div style={{ fontSize: 11.5, color: 'var(--mx-subtext)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
              {lang === 'vi' ? spec.subtitleVi : spec.subtitleEn}
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 5, marginTop: 2 }}>
              {[spec.palette.base, spec.palette.mantle, spec.palette.accent, spec.palette.planAccent].map((hex, i) => (
                <span
                  key={i}
                  style={{
                    width: 14,
                    height: 14,
                    borderRadius: 4,
                    background: hex,
                    border: '1px solid var(--mx-hairline)',
                  }}
                />
              ))}
            </div>
          </button>
        );
      })}
    </div>
  );

  return (
    <div className="mx-modal-backdrop" onMouseDown={onClose} role="dialog" aria-modal="true" aria-label={t.settings}>
      <div className="mx-modal-card" style={{ maxWidth: 760, height: 'min(680px, 84vh)' }} onMouseDown={(e) => e.stopPropagation()}>
        <div className="mx-modal-head" style={{ gap: 10 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap', minWidth: 0 }}>
            <h3 className="mx-modal-title">{t.settings}</h3>
            <div className="mx-seg" style={{ flexWrap: 'wrap' }}>
              <button
                type="button"
                className={`mx-seg-item ${tab === 'appearance' ? 'active' : ''}`}
                onClick={() => setTab('appearance')}
              >
                {t.themeMode}
              </button>
              <button
                type="button"
                className={`mx-seg-item ${tab === 'layout' ? 'active' : ''}`}
                onClick={() => setTab('layout')}
              >
                {t.layoutTab}
              </button>
              <button
                type="button"
                className={`mx-seg-item ${tab === 'shortcuts' ? 'active' : ''}`}
                onClick={() => setTab('shortcuts')}
              >
                {t.shortcutsTab}
              </button>
              <button
                type="button"
                className={`mx-seg-item ${tab === 'notifications' ? 'active' : ''}`}
                onClick={() => setTab('notifications')}
              >
                {t.notificationsTab}
              </button>
              <button
                type="button"
                className={`mx-seg-item ${tab === 'accounts' ? 'active' : ''}`}
                onClick={() => setTab('accounts')}
              >
                {t.accountsTab}
              </button>
              <button
                type="button"
                className={`mx-seg-item ${tab === 'hosts' ? 'active' : ''}`}
                onClick={() => setTab('hosts')}
              >
                {t.hostsTab}
              </button>
              <button
                type="button"
                className={`mx-seg-item ${tab === 'host' ? 'active' : ''}`}
                onClick={() => setTab('host')}
              >
                Host
              </button>
            </div>
          </div>
          <button type="button" className="mx-btn mx-btn-icon" onClick={onClose} aria-label={t.close}>
            <ChatGlyph name="close" size={16} />
          </button>
        </div>

        <div className="mx-modal-body">
          {tab === 'appearance' ? (
            <>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 14, justifyContent: 'space-between', alignItems: 'center' }}>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.themeMode}</span>
                  <div className="mx-seg">
                    {(
                      [
                        ['system', t.modeSystem],
                        ['dark', t.modeDark],
                        ['light', t.modeLight],
                      ] as Array<[ThemeMode, string]>
                    ).map(([m, label]) => (
                      <button
                        key={m}
                        type="button"
                        className={`mx-seg-item ${themeMode === m ? 'active' : ''}`}
                        onClick={() => onChangeThemeMode(m)}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.language}</span>
                  <div className="mx-seg">
                    <button
                      type="button"
                      className={`mx-seg-item ${lang === 'en' ? 'active' : ''}`}
                      onClick={() => onChangeLang('en')}
                    >
                      English
                    </button>
                    <button
                      type="button"
                      className={`mx-seg-item ${lang === 'vi' ? 'active' : ''}`}
                      onClick={() => onChangeLang('vi')}
                    >
                      Tiếng Việt
                    </button>
                  </div>
                </div>
              </div>

              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.accentColor}</span>
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                  {ACCENT_PRESETS.map((preset) => {
                    const active = preset.id === accentId;
                    const swatch =
                      preset.id === 'theme'
                        ? active
                          ? 'var(--mx-on-accent)'
                          : 'var(--mx-accent)'
                        : themeMode === 'light'
                          ? preset.lightColor
                          : preset.darkColor;
                    return (
                      <button
                        key={preset.id}
                        type="button"
                        className={`mx-btn mx-btn-sm ${active ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                        onClick={() => onSelectAccent(preset.id)}
                      >
                        <span
                          style={{
                            width: 10,
                            height: 10,
                            borderRadius: '50%',
                            background: swatch,
                            border: active ? '1.5px solid var(--mx-on-accent)' : '1px solid var(--mx-hairline)',
                          }}
                        />
                        <span>{lang === 'vi' ? preset.nameVi : preset.nameEn}</span>
                      </button>
                    );
                  })}
                </div>
              </div>

              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
                  {t.modeDark} ({darkThemes.length})
                </span>
                {renderThemeGrid(darkThemes, darkThemeId, true)}
              </div>

              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
                  {t.modeLight} ({lightThemes.length})
                </span>
                {renderThemeGrid(lightThemes, lightThemeId, false)}
              </div>

              {(configDir || onResetDesktopConfig) ? (
                <div className="mx-sheet-section" style={{ marginTop: 4 }}>
                  <div className="mx-sheet-group-header">{t.configFolderLabel}</div>
                  <div className="mx-sheet-group">
                    {configDir && (
                      <div className="mx-sheet-row">
                        <div className="mx-sheet-row-text">
                          <span className="mono" style={{ fontSize: 12, color: 'var(--mx-text)', wordBreak: 'break-all' }}>
                            {configDir}
                          </span>
                          <span className="mx-sheet-row-desc">{t.configFolderHint}</span>
                        </div>
                        <button
                          type="button"
                          className="mx-btn mx-btn-sm mx-btn-outlined"
                          onClick={() => {
                            if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
                              void navigator.clipboard.writeText(configDir).then(
                                () => onToast(t.copied),
                                () => onToast(configDir),
                              );
                            } else {
                              onToast(configDir);
                            }
                          }}
                        >
                          <ChatGlyph name="copy" size={12} />
                          <span>{t.copyPath}</span>
                        </button>
                      </div>
                    )}
                    {onResetDesktopConfig && (
                      <div className="mx-sheet-row">
                        <div className="mx-sheet-row-text">
                          <span className="mx-sheet-row-title">{t.resetDesktopDefaults}</span>
                          <span className="mx-sheet-row-desc">{t.resetDesktopConfirmMsg}</span>
                        </div>
                        <button
                          type="button"
                          className="mx-btn mx-btn-sm mx-btn-danger"
                          onClick={() => setConfirmResetDesktop(true)}
                        >
                          <ChatGlyph name="undo" size={12} />
                          <span>{t.resetShortcut}</span>
                        </button>
                      </div>
                    )}
                  </div>
                </div>
              ) : null}
            </>
          ) : tab === 'layout' ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
              <div className="mx-sheet-section">
                <div className="mx-sheet-group-header">{t.typographySection}</div>
                <div className="mx-sheet-group">
                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.uiZoom}</span>
                      <span className="mx-sheet-row-desc">{t.uiZoomDesc}</span>
                    </div>
                    <StepperControl
                      label={t.uiZoom}
                      value={effectivePrefs.zoom}
                      min={80}
                      max={150}
                      step={10}
                      suffix="%"
                      defaultValue={100}
                      onChange={(zoom) => onUpdatePrefs?.((prev) => ({ ...prev, zoom }))}
                    />
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.uiFont}</span>
                    </div>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <div style={{ width: 150 }}>
                        <ModexSelect
                          compact
                          value={effectivePrefs.uiFont}
                          options={[
                            { value: 'roboto', label: 'Roboto' },
                            { value: 'inter', label: 'Inter' },
                            { value: 'system', label: 'System UI' },
                          ]}
                          ariaLabel={t.uiFont}
                          onChange={(val) =>
                            onUpdatePrefs?.((prev) => ({ ...prev, uiFont: val as UIFontChoice }))
                          }
                        />
                      </div>
                      <StepperControl
                        label={t.uiFontSize}
                        value={effectivePrefs.uiFontSize}
                        min={12}
                        max={18}
                        step={1}
                        suffix="px"
                        defaultValue={14}
                        onChange={(uiFontSize) => onUpdatePrefs?.((prev) => ({ ...prev, uiFontSize }))}
                      />
                    </div>
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.monoFont}</span>
                    </div>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <div style={{ width: 150 }}>
                        <ModexSelect
                          compact
                          value={effectivePrefs.monoFont}
                          options={[
                            { value: 'jetbrains-mono', label: 'JetBrains Mono' },
                            { value: 'fira-code', label: 'Fira Code' },
                            { value: 'system-mono', label: 'System Mono' },
                          ]}
                          ariaLabel={t.monoFont}
                          onChange={(val) =>
                            onUpdatePrefs?.((prev) => ({ ...prev, monoFont: val as MonoFontChoice }))
                          }
                        />
                      </div>
                      <StepperControl
                        label={t.monoFontSize}
                        value={effectivePrefs.monoFontSize}
                        min={11}
                        max={17}
                        step={1}
                        suffix="px"
                        defaultValue={13}
                        onChange={(monoFontSize) => onUpdatePrefs?.((prev) => ({ ...prev, monoFontSize }))}
                      />
                    </div>
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.termFontSize}</span>
                    </div>
                    <StepperControl
                      label={t.termFontSize}
                      value={effectivePrefs.terminalFontSize}
                      min={10}
                      max={20}
                      step={1}
                      suffix="px"
                      defaultValue={13}
                      onChange={(terminalFontSize) =>
                        onUpdatePrefs?.((prev) => ({ ...prev, terminalFontSize }))
                      }
                    />
                  </div>
                </div>
              </div>

              <div className="mx-sheet-section">
                <div className="mx-sheet-group-header">{t.workspaceSection}</div>
                <div className="mx-sheet-group">
                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.chatWidth}</span>
                    </div>
                    <div className="mx-seg" role="group" aria-label={t.chatWidth}>
                      {(
                        [
                          ['standard', `${t.chatWidthStandard} (840px)`],
                          ['wide', `${t.chatWidthWide} (1120px)`],
                          ['full', t.chatWidthFull],
                        ] as Array<[ChatWidthChoice, string]>
                      ).map(([val, lbl]) => (
                        <button
                          key={val}
                          type="button"
                          className={`mx-seg-item ${effectivePrefs.chatWidth === val ? 'active' : ''}`}
                          onClick={() => onUpdatePrefs?.((prev) => ({ ...prev, chatWidth: val }))}
                        >
                          {lbl}
                        </button>
                      ))}
                    </div>
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.density}</span>
                    </div>
                    <div className="mx-seg" role="group" aria-label={t.density}>
                      {(
                        [
                          ['comfortable', t.densityComfortable],
                          ['compact', t.densityCompact],
                        ] as Array<[DensityChoice, string]>
                      ).map(([val, lbl]) => (
                        <button
                          key={val}
                          type="button"
                          className={`mx-seg-item ${effectivePrefs.density === val ? 'active' : ''}`}
                          onClick={() => onUpdatePrefs?.((prev) => ({ ...prev, density: val }))}
                        >
                          {lbl}
                        </button>
                      ))}
                    </div>
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.sidebarSide}</span>
                    </div>
                    <div className="mx-seg" role="group" aria-label={t.sidebarSide}>
                      {(
                        [
                          ['left', t.sidebarLeft],
                          ['right', t.sidebarRight],
                        ] as Array<[SidebarPositionChoice, string]>
                      ).map(([val, lbl]) => (
                        <button
                          key={val}
                          type="button"
                          className={`mx-seg-item ${effectivePrefs.sidebarPosition === val ? 'active' : ''}`}
                          onClick={() => onUpdatePrefs?.((prev) => ({ ...prev, sidebarPosition: val }))}
                        >
                          {lbl}
                        </button>
                      ))}
                    </div>
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.transparentComposer}</span>
                      <span className="mx-sheet-row-desc">{t.transparentComposerDesc}</span>
                    </div>
                    <SheetSwitchControl
                      label={t.transparentComposer}
                      checked={effectivePrefs.transparentComposer}
                      onToggle={() =>
                        onUpdatePrefs?.((prev) => ({
                          ...prev,
                          transparentComposer: !prev.transparentComposer,
                        }))
                      }
                    />
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.sendOnEnter}</span>
                      <span className="mx-sheet-row-desc">{t.sendOnEnterDesc}</span>
                    </div>
                    <SheetSwitchControl
                      label={t.sendOnEnter}
                      checked={effectivePrefs.sendOnEnter}
                      onToggle={() =>
                        onUpdatePrefs?.((prev) => ({
                          ...prev,
                          sendOnEnter: !prev.sendOnEnter,
                        }))
                      }
                    />
                  </div>
                </div>
              </div>

              <div className="mx-sheet-section">
                <div className="mx-sheet-group-header">{t.chromeSection}</div>
                <div className="mx-sheet-group">
                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.showTopbarUsage}</span>
                    </div>
                    <SheetSwitchControl
                      label={t.showTopbarUsage}
                      checked={effectivePrefs.showTopbarUsage}
                      onToggle={() =>
                        onUpdatePrefs?.((prev) => ({
                          ...prev,
                          showTopbarUsage: !prev.showTopbarUsage,
                        }))
                      }
                    />
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.showTopbarPath}</span>
                    </div>
                    <SheetSwitchControl
                      label={t.showTopbarPath}
                      checked={effectivePrefs.showTopbarPath}
                      onToggle={() =>
                        onUpdatePrefs?.((prev) => ({
                          ...prev,
                          showTopbarPath: !prev.showTopbarPath,
                        }))
                      }
                    />
                  </div>

                  <div className="mx-sheet-row">
                    <div className="mx-sheet-row-text">
                      <span className="mx-sheet-row-title">{t.showComposerHints}</span>
                    </div>
                    <SheetSwitchControl
                      label={t.showComposerHints}
                      checked={effectivePrefs.showComposerHints}
                      onToggle={() =>
                        onUpdatePrefs?.((prev) => ({
                          ...prev,
                          showComposerHints: !prev.showComposerHints,
                        }))
                      }
                    />
                  </div>
                </div>
              </div>
            </div>
          ) : tab === 'shortcuts' ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10, flexWrap: 'wrap' }}>
                <span style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.shortcutsSubtitle}</span>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  onClick={() => {
                    setCapturingAction(null);
                    onUpdatePrefs?.((prev) => ({
                      ...prev,
                      keybindings: { ...DEFAULT_DESKTOP_KEYBINDINGS },
                    }));
                  }}
                >
                  <ChatGlyph name="undo" size={12} />
                  <span>{t.resetAllShortcuts}</span>
                </button>
              </div>

              <div className="mx-sheet-group">
                {DESKTOP_KEYBINDING_KEYS.map((action) => {
                  const curSpec = effectivePrefs.keybindings[action] || DEFAULT_DESKTOP_KEYBINDINGS[action];
                  const defSpec = DEFAULT_DESKTOP_KEYBINDINGS[action];
                  const isCapturing = capturingAction === action;
                  const modified = curSpec !== defSpec;
                  const label = shortcutLabel(action);
                  return (
                    <div key={action} className="mx-sheet-row">
                      <div className="mx-sheet-row-text">
                        <span className="mx-sheet-row-title">{label}</span>
                        <span className="mx-sheet-row-desc mono">{curSpec}</span>
                      </div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                        {modified && (
                          <button
                            type="button"
                            className="mx-btn mx-btn-sm"
                            aria-label={`${t.resetShortcut} ${label}`}
                            onClick={() => {
                              setCapturingAction(null);
                              onUpdatePrefs?.((prev) => ({
                                ...prev,
                                keybindings: {
                                  ...prev.keybindings,
                                  [action]: defSpec,
                                },
                              }));
                            }}
                          >
                            {t.resetShortcut}
                          </button>
                        )}
                        <button
                          type="button"
                          className={`mx-kbd-btn ${isCapturing ? 'capturing' : ''}`}
                          aria-label={`${label}: ${isCapturing ? t.pressShortcutPrompt : formatKeySpecLabel(curSpec)}`}
                          onClick={() => setCapturingAction((cur) => (cur === action ? null : action))}
                        >
                          {isCapturing ? t.pressShortcutPrompt : formatKeySpecLabel(curSpec)}
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          ) : tab === 'notifications' ? (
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
          ) : tab === 'accounts' ? (
            <AccountsSection
              key={activeHostId}
              t={t}
              client={client}
              workspace={workspace}
              onAccountsChanged={onAccountsChanged}
              onSubDialogOpenChange={setAccountsSubDialogOpen}
              onToast={onToast}
            />
          ) : tab === 'hosts' ? (
            <HostsSection
              t={t}
              hosts={hosts}
              activeHostId={activeHostId}
              loading={loadingHosts}
              switchingHost={switchingHost}
              onConnectHost={onConnectHost ?? (async () => undefined)}
              onSaveHost={onSaveHost ?? (async () => { throw new Error('Bridge unavailable'); })}
              onDeleteHost={onDeleteHost ?? (async () => ({ ok: false, active_host_id: activeHostId }))}
              onTestHost={onTestHost ?? (async () => ({ ok: false, latency_ms: 0, error: 'Bridge unavailable' }))}
              onParsePairUri={onParsePairUri ?? (async () => { throw new Error('Bridge unavailable'); })}
              onDiscoverRelayHosts={onDiscoverRelayHosts ?? (async () => [])}
              onSubDialogChange={setAccountsSubDialogOpen}
              onToast={onToast}
            />
          ) : (
            <>
              <div className="mx-card">
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
                    <ShieldCheck size={15} style={{ color: 'var(--mx-accent)' }} />
                    <span>{t.hostDiagnostics}</span>
                  </span>
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" disabled={loadingDoctor || !client} onClick={runDoctor}>
                    <ChatGlyph name="activity" size={13} className={loadingDoctor ? 'mx-spin' : ''} />
                    <span>{t.runDoctor}</span>
                  </button>
                </div>

                {doctor ? (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                    <div className="mono tabular" style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
                      {doctor.os}/{doctor.arch} · CLI {doctor.modex_version}
                      {doctor.host_version ? ` · Host ${doctor.host_version}` : ''} · {doctor.summary.passed} pass /{' '}
                      {doctor.summary.warnings} warn / {doctor.summary.failed} fail · {doctor.summary.ready_agents}/
                      {doctor.summary.total_agents} agents ready
                    </div>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 4, maxHeight: 170, overflowY: 'auto' }}>
                      {doctor.agents.map((ag) => (
                        <div key={ag.id} style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, padding: '3px 0' }}>
                          <span>
                            <span className={`mx-dot ${ag.ready ? 'ok' : 'err'}`} style={{ display: 'inline-block', marginRight: 6 }} />
                            <strong>{ag.label}</strong> {ag.version ? <span className="mono" style={{ color: 'var(--mx-subtext)' }}>({ag.version})</span> : null}
                          </span>
                          <span style={{ color: 'var(--mx-subtext)' }}>{ag.ready ? ag.auth_summary || t.ready : ag.reason || t.unavailable}</span>
                        </div>
                      ))}
                      {doctor.checks.map((ck) => (
                        <div key={ck.id} style={{ fontSize: 12, color: ck.status === 'fail' ? 'var(--mx-danger)' : ck.status === 'warn' ? 'var(--mx-warning)' : 'var(--mx-subtext)' }}>
                          <strong>[{ck.status}]</strong> {ck.name}: {ck.summary}
                        </div>
                      ))}
                    </div>
                  </div>
                ) : loadingDoctor ? (
                  <div className="mx-skeleton-card" aria-busy="true" aria-label="Loading host diagnostics" style={{ display: 'flex', flexDirection: 'column', gap: 9, paddingTop: 2 }}>
                    <Skeleton width="72%" height={12} />
                    {[88, 76, 82, 68].map((w, idx) => (
                      <div key={idx} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
                        <Skeleton width={`${w * 0.45}%`} height={11} />
                        <Skeleton width={92} height={11} />
                      </div>
                    ))}
                  </div>
                ) : (
                  <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
                    Run diagnostics to inspect CLI, host, and agent readiness.
                  </div>
                )}
              </div>

              <div className="mx-card">
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
                    <HardDrive size={15} style={{ color: 'var(--mx-accent)' }} />
                    <span>{t.hostStorage}</span>
                  </span>
                  <div style={{ display: 'flex', gap: 6 }}>
                    <button type="button" className="mx-btn mx-btn-icon" style={{ width: 28, height: 28 }} onClick={loadStorage} disabled={loadingStorage}>
                      <ChatGlyph name="refresh" size={12} className={loadingStorage ? 'mx-spin' : ''} />
                    </button>
                    <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={cleaning || !client} onClick={() => runCleanup(true)}>
                      {t.pruneStorage}
                    </button>
                    <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" disabled={cleaning || !client} onClick={() => setConfirmCleanup(true)}>
                      <ChatGlyph name="delete" size={12} />
                      <span>{t.applyCleanup}</span>
                    </button>
                  </div>
                </div>

                {storage ? (
                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))', gap: 8, fontSize: 12, minHeight: 40 }}>
                    <div>
                      <div style={{ color: 'var(--mx-subtext)' }}>Total State</div>
                      <strong className="mono tabular">{fmtBytes(storage.total_bytes)}</strong>
                    </div>
                    <div>
                      <div style={{ color: 'var(--mx-subtext)' }}>Attachments ({storage.attachments.count})</div>
                      <strong className="mono tabular">{fmtBytes(storage.attachments.bytes)}</strong>
                    </div>
                    <div>
                      <div style={{ color: 'var(--mx-subtext)' }}>Checkpoints ({storage.checkpoints.checkpoint_count})</div>
                      <strong className="mono tabular">{fmtBytes(storage.checkpoints.bytes)}</strong>
                    </div>
                    <div>
                      <div style={{ color: 'var(--mx-subtext)' }}>OpenCode</div>
                      <strong className="mono tabular">{fmtBytes(storage.opencode_bytes)}</strong>
                    </div>
                  </div>
                ) : loadingStorage ? (
                  <div
                    className="mx-skeleton-card"
                    aria-busy="true"
                    aria-label="Loading host storage status"
                    style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(140px, 1fr))', gap: 8, minHeight: 40, alignItems: 'center' }}
                  >
                    {[0, 1, 2, 3].map((i) => (
                      <div key={i} style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                        <Skeleton width={82} height={10} />
                        <Skeleton width={56} height={14} />
                      </div>
                    ))}
                  </div>
                ) : (
                  <div style={{ fontSize: 12, color: 'var(--mx-subtext)', minHeight: 40, display: 'flex', alignItems: 'center' }}>
                    Connect to host to inspect storage usage.
                  </div>
                )}

                {cleanupPreview && (
                  <div className="mono tabular" style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
                    {cleanupPreview.dry_run ? 'Dry-run:' : 'Cleaned:'} {cleanupPreview.attachments_removed} attachments ·{' '}
                    {cleanupPreview.checkpoints_removed} checkpoints · {cleanupPreview.orphan_repos_removed} orphan repos ·{' '}
                    {fmtBytes(cleanupPreview.total_bytes_freed)}
                  </div>
                )}
              </div>

              <div className="mx-card">
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7, fontSize: 13, fontWeight: 600 }}>
                    <Download size={15} style={{ color: 'var(--mx-accent)' }} />
                    <span>Modex Release Check</span>
                  </span>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <button
                      type="button"
                      className="mx-btn mx-btn-sm mx-btn-outlined"
                      disabled={checkingUpdate || applyingUpdate || !client}
                      onClick={checkUpdates}
                    >
                      {checkingUpdate ? <ChatGlyph name="refresh" size={12} className="mx-spin" /> : 'Check updates'}
                    </button>
                    {updateInfo?.updateAvailable && (
                      <button
                        type="button"
                        className="mx-btn mx-btn-sm mx-btn-primary"
                        disabled={applyingUpdate || !client}
                        onClick={() => setConfirmUpdateApply(true)}
                      >
                        <Download size={12} />
                        <span>{applyingUpdate ? t.hostUpdateApplying : t.hostUpdateApply}</span>
                      </button>
                    )}
                  </div>
                </div>

                {updateInfo ? (
                  <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)', display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <div className="mono" style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
                      <span>
                        Current: {updateInfo.currentVersion} · Latest: {updateInfo.latestVersion} ·{' '}
                        {updateInfo.updateAvailable ? 'Update available' : 'Up to date'}
                      </span>
                      {updateInfo.prerelease && (
                        <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>prerelease</span>
                      )}
                      {updateInfo.reloadSupported && (
                        <span className="mx-pill" style={{ height: 20, fontSize: 10.5 }}>live-reload</span>
                      )}
                    </div>
                    {(updateInfo.assetName || updateInfo.publishedAt) && (
                      <div className="mono tabular" style={{ fontSize: 11.5 }}>
                        {[
                          updateInfo.assetName,
                          updateInfo.assetSize ? fmtBytes(updateInfo.assetSize) : '',
                          updateInfo.publishedAt,
                        ]
                          .filter(Boolean)
                          .join(' · ')}
                      </div>
                    )}
                    {updateInfo.releaseNotes && (
                      <pre
                        style={{
                          margin: 0,
                          padding: '7px 9px',
                          borderRadius: 8,
                          background: 'var(--mx-mantle)',
                          border: '1px solid var(--mx-hairline)',
                          fontSize: 11.5,
                          whiteSpace: 'pre-wrap',
                          maxHeight: 130,
                          overflowY: 'auto',
                        }}
                      >
                        {updateInfo.releaseNotes}
                      </pre>
                    )}
                    {updateInfo.releaseUrl && (
                      <a href={updateInfo.releaseUrl} target="_blank" rel="noreferrer" style={{ color: 'var(--mx-accent)' }}>
                        {updateInfo.releaseUrl}
                      </a>
                    )}
                  </div>
                ) : checkingUpdate ? (
                  <div className="mx-skeleton-card" aria-busy="true" aria-label="Checking host updates">
                    <SkeletonLines widths={['78%', '52%']} height={11} gap={7} />
                  </div>
                ) : (
                  <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
                    Check GitHub releases for host updates.
                  </div>
                )}

                {applyResult && (
                  <div
                    className="mono"
                    style={{
                      fontSize: 12,
                      padding: '7px 9px',
                      borderRadius: 8,
                      background: 'var(--mx-mantle)',
                      border: `1px solid ${applyResult.reloadArmed ? 'var(--mx-accent)' : 'var(--mx-hairline)'}`,
                      color: 'var(--mx-text)',
                    }}
                  >
                    <div>
                      Target: {applyResult.targetVersion || updateInfo?.latestVersion} ·{' '}
                      {applyResult.updated ? 'Binaries updated' : 'Unchanged'}
                      {applyResult.reloadArmed ? ' · Supervisor reload armed' : ''}
                    </div>
                    {applyResult.reloadNote && (
                      <div style={{ color: 'var(--mx-subtext)', marginTop: 2 }}>{applyResult.reloadNote}</div>
                    )}
                  </div>
                )}
              </div>
            </>
          )}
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

      <ConfirmDialog
        open={confirmCleanup}
        title={t.applyCleanup}
        message="Remove expired attachments, stale checkpoints, and orphan checkpoint repos? In-flight turns and active attachments are preserved."
        confirmLabel={t.applyCleanup}
        cancelLabel={t.cancel}
        danger
        busy={cleaning}
        onConfirm={() => void runCleanup(false)}
        onCancel={() => setConfirmCleanup(false)}
      />

      <ConfirmDialog
        open={confirmUpdateApply}
        title={t.hostUpdateConfirmTitle}
        message={`${t.hostUpdateConfirmMsg}${updateInfo?.latestVersion ? ` (${updateInfo.latestVersion})` : ''}`}
        confirmLabel={applyingUpdate ? t.hostUpdateApplying : t.hostUpdateApply}
        cancelLabel={t.cancel}
        busy={applyingUpdate}
        onConfirm={() => void applyHostUpdate()}
        onCancel={() => !applyingUpdate && setConfirmUpdateApply(false)}
      />
    </div>
  );
}
