import type { Lang } from '../i18n/strings';
import type {
  ChatWidthChoice,
  DensityChoice,
  MonoFontChoice,
  SidebarPositionChoice,
  UIFontChoice,
} from '../theme/applyTheme';
import { DEFAULT_DESKTOP_KEYBINDINGS, normalizeDesktopKeybindings } from '../lib/keybindings';
import type { ThemeMode } from '../theme/catalog';
import { DEFAULT_NOTIFICATION_PREFS, normalizeNotificationPrefs } from '../lib/notifications';
import type {
  ClientConfigBundle,
  ClientConfigPatch,
  DesktopKeybindings,
  DetailLevel,
  EditorChoice,
  InspectorTab,
  NotificationClientConfig,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface PersistedPrefs {
  themeMode: ThemeMode;
  darkThemeId: string;
  lightThemeId: string;
  accentId: string;
  lang: Lang;
  detail: DetailLevel;
  zoom: number;
  uiFont: UIFontChoice;
  uiFontSize: number;
  monoFont: MonoFontChoice;
  monoFontSize: number;
  terminalFontSize: number;
  chatWidth: ChatWidthChoice;
  density: DensityChoice;
  editor: EditorChoice;
  sidebarPosition: SidebarPositionChoice;
  sidebarOpen: boolean;
  inspectorOpen: boolean;
  inspectorTab: InspectorTab;
  terminalOpen: boolean;
  transparentComposer: boolean;
  sendOnEnter: boolean;
  showTopbarUsage: boolean;
  showTopbarPath: boolean;
  showComposerHints: boolean;
  expandedProjects: string[];
  notifications: NotificationClientConfig;
  keybindings: DesktopKeybindings;
}

export function normalizePositiveClamp(val: unknown, min: number, max: number, fallback: number): number {
  if (typeof val !== 'number' || !Number.isFinite(val) || val === 0) return fallback;
  return Math.max(min, Math.min(max, Math.round(val)));
}

export function normalizeUIFont(val: unknown): UIFontChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'inter' || s === 'system' ? s : 'roboto';
}

export function normalizeMonoFont(val: unknown): MonoFontChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'fira-code' || s === 'system-mono' ? s : 'jetbrains-mono';
}

export function normalizeChatWidth(val: unknown): ChatWidthChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'standard' || s === 'full' ? s : 'wide';
}

export function normalizeDensity(val: unknown): DensityChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'compact' ? 'compact' : 'comfortable';
}

export function normalizeEditor(val: unknown): EditorChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  if (
    s === 'code' ||
    s === 'cursor' ||
    s === 'zed' ||
    s === 'windsurf' ||
    s === 'antigravity' ||
    s === 'subl' ||
    s === 'terminal' ||
    s === 'system'
  ) {
    return s;
  }
  return 'auto';
}

export function normalizeSidebarPosition(val: unknown): SidebarPositionChoice {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'right' ? 'right' : 'left';
}

export function bundleToPrefs(bundle: ClientConfigBundle): PersistedPrefs {
  const s = bundle.shared;
  const d = bundle.desktop;
  const themeMode: ThemeMode = s.theme_mode === 'light' || s.theme_mode === 'system' ? s.theme_mode : 'dark';
  const inspectorTab: InspectorTab =
    d.inspector_tab === 'files' || d.inspector_tab === 'git' || d.inspector_tab === 'checkpoints' || d.inspector_tab === 'orch'
      ? d.inspector_tab
      : 'session';
  return {
    themeMode,
    darkThemeId: s.dark_theme || 'catppuccin-mocha',
    lightThemeId: s.light_theme || 'catppuccin-latte',
    accentId: s.accent || 'theme',
    lang: s.lang === 'vi' ? 'vi' : 'en',
    detail: s.detail_mode === 'tech' ? 'tech' : 'vibe',
    zoom: normalizePositiveClamp(d.zoom, 80, 150, 100),
    uiFont: normalizeUIFont(d.ui_font),
    uiFontSize: normalizePositiveClamp(d.ui_font_size, 12, 18, 14),
    monoFont: normalizeMonoFont(d.mono_font),
    monoFontSize: normalizePositiveClamp(d.mono_font_size, 11, 17, 13),
    terminalFontSize: normalizePositiveClamp(d.terminal_font_size, 10, 20, 13),
    chatWidth: normalizeChatWidth(d.chat_width),
    density: normalizeDensity(d.density),
    editor: normalizeEditor(d.editor),
    sidebarPosition: normalizeSidebarPosition(d.sidebar_position),
    sidebarOpen: typeof d.sidebar_open === 'boolean' ? d.sidebar_open : true,
    inspectorOpen: typeof d.inspector_open === 'boolean' ? d.inspector_open : false,
    inspectorTab,
    terminalOpen: typeof d.terminal_open === 'boolean' ? d.terminal_open : false,
    transparentComposer: typeof d.transparent_composer === 'boolean' ? d.transparent_composer : false,
    sendOnEnter: typeof d.send_on_enter === 'boolean' ? d.send_on_enter : true,
    showTopbarUsage: typeof d.show_topbar_usage === 'boolean' ? d.show_topbar_usage : true,
    showTopbarPath: typeof d.show_topbar_path === 'boolean' ? d.show_topbar_path : true,
    showComposerHints: typeof d.show_composer_hints === 'boolean' ? d.show_composer_hints : true,
    expandedProjects: Array.isArray(d.expanded_projects) ? d.expanded_projects : [],
    notifications: normalizeNotificationPrefs(s.notifications),
    keybindings: normalizeDesktopKeybindings(d.keybindings),
  };
}

export function prefsToConfigPatch(prefs: PersistedPrefs): ClientConfigPatch {
  return {
    shared: {
      theme_mode: prefs.themeMode,
      dark_theme: prefs.darkThemeId,
      light_theme: prefs.lightThemeId,
      accent: prefs.accentId,
      lang: prefs.lang,
      detail_mode: prefs.detail,
      notifications: normalizeNotificationPrefs(prefs.notifications),
    },
    desktop: {
      zoom: normalizePositiveClamp(prefs.zoom, 80, 150, 100),
      ui_font: normalizeUIFont(prefs.uiFont),
      ui_font_size: normalizePositiveClamp(prefs.uiFontSize, 12, 18, 14),
      mono_font: normalizeMonoFont(prefs.monoFont),
      mono_font_size: normalizePositiveClamp(prefs.monoFontSize, 11, 17, 13),
      terminal_font_size: normalizePositiveClamp(prefs.terminalFontSize, 10, 20, 13),
      chat_width: normalizeChatWidth(prefs.chatWidth),
      density: normalizeDensity(prefs.density),
      editor: normalizeEditor(prefs.editor),
      sidebar_position: normalizeSidebarPosition(prefs.sidebarPosition),
      sidebar_open: prefs.sidebarOpen,
      inspector_open: prefs.inspectorOpen,
      inspector_tab: prefs.inspectorTab,
      terminal_open: prefs.terminalOpen,
      transparent_composer: prefs.transparentComposer,
      send_on_enter: prefs.sendOnEnter,
      show_topbar_usage: prefs.showTopbarUsage,
      show_topbar_path: prefs.showTopbarPath,
      show_composer_hints: prefs.showComposerHints,
      expanded_projects: prefs.expandedProjects,
      keybindings: normalizeDesktopKeybindings(prefs.keybindings),
    },
  };
}

export function shouldMigrateLegacyPrefs(bundle: ClientConfigBundle, hasLocalPrefs: boolean): boolean {
  return !bundle.shared_exists && !bundle.desktop_exists && hasLocalPrefs;
}

export async function syncInitialConfig(
  cfgClient: Pick<ModexWSClient, 'getConfig' | 'saveConfig'>,
  localPrefs: PersistedPrefs,
  hasLocalPrefs: boolean,
): Promise<{ bundle: ClientConfigBundle; migrated: boolean }> {
  const bundle = await cfgClient.getConfig();
  if (shouldMigrateLegacyPrefs(bundle, hasLocalPrefs)) {
    const saved = await cfgClient.saveConfig(prefsToConfigPatch(localPrefs));
    return { bundle: saved, migrated: true };
  }
  return { bundle, migrated: false };
}

export const PREFS_KEY = 'modex_desktop_prefs_v1';

export function hasLegacyLocalStoragePrefs(): boolean {
  try {
    return typeof localStorage !== 'undefined' && Boolean(localStorage.getItem(PREFS_KEY));
  } catch {
    return false;
  }
}

export function defaultDesktopPrefsSlice(): Omit<
  PersistedPrefs,
  'themeMode' | 'darkThemeId' | 'lightThemeId' | 'accentId' | 'lang' | 'detail' | 'notifications'
> {
  return {
    zoom: 100,
    uiFont: 'roboto',
    uiFontSize: 14,
    monoFont: 'jetbrains-mono',
    monoFontSize: 13,
    terminalFontSize: 13,
    chatWidth: 'wide',
    density: 'comfortable',
    editor: 'auto',
    sidebarPosition: 'left',
    sidebarOpen: true,
    inspectorOpen: false,
    inspectorTab: 'session',
    terminalOpen: false,
    transparentComposer: false,
    sendOnEnter: true,
    showTopbarUsage: true,
    showTopbarPath: true,
    showComposerHints: true,
    expandedProjects: [],
    keybindings: { ...DEFAULT_DESKTOP_KEYBINDINGS },
  };
}

export function loadPrefs(): PersistedPrefs {
  const defDesktop = defaultDesktopPrefsSlice();
  try {
    const raw = localStorage.getItem(PREFS_KEY);
    if (raw) {
      const p = JSON.parse(raw) as Partial<PersistedPrefs>;
      return {
        themeMode: p.themeMode === 'light' || p.themeMode === 'dark' || p.themeMode === 'system' ? p.themeMode : 'dark',
        darkThemeId: typeof p.darkThemeId === 'string' ? p.darkThemeId : 'catppuccin-mocha',
        lightThemeId: typeof p.lightThemeId === 'string' ? p.lightThemeId : 'catppuccin-latte',
        accentId: typeof p.accentId === 'string' ? p.accentId : 'theme',
        lang: p.lang === 'vi' ? 'vi' : 'en',
        detail: p.detail === 'tech' ? 'tech' : 'vibe',
        zoom: normalizePositiveClamp(p.zoom, 80, 150, defDesktop.zoom),
        uiFont: normalizeUIFont(p.uiFont),
        uiFontSize: normalizePositiveClamp(p.uiFontSize, 12, 18, defDesktop.uiFontSize),
        monoFont: normalizeMonoFont(p.monoFont),
        monoFontSize: normalizePositiveClamp(p.monoFontSize, 11, 17, defDesktop.monoFontSize),
        terminalFontSize: normalizePositiveClamp(p.terminalFontSize, 10, 20, defDesktop.terminalFontSize),
        chatWidth: normalizeChatWidth(p.chatWidth),
        density: normalizeDensity(p.density),
        editor: normalizeEditor(p.editor),
        sidebarPosition: normalizeSidebarPosition(p.sidebarPosition),
        sidebarOpen: typeof p.sidebarOpen === 'boolean' ? p.sidebarOpen : defDesktop.sidebarOpen,
        inspectorOpen: typeof p.inspectorOpen === 'boolean' ? p.inspectorOpen : defDesktop.inspectorOpen,
        inspectorTab:
          p.inspectorTab === 'files' || p.inspectorTab === 'git' || p.inspectorTab === 'checkpoints' || p.inspectorTab === 'orch'
            ? p.inspectorTab
            : 'session',
        terminalOpen: typeof p.terminalOpen === 'boolean' ? p.terminalOpen : defDesktop.terminalOpen,
        transparentComposer: typeof p.transparentComposer === 'boolean' ? p.transparentComposer : defDesktop.transparentComposer,
        sendOnEnter: typeof p.sendOnEnter === 'boolean' ? p.sendOnEnter : defDesktop.sendOnEnter,
        showTopbarUsage: typeof p.showTopbarUsage === 'boolean' ? p.showTopbarUsage : defDesktop.showTopbarUsage,
        showTopbarPath: typeof p.showTopbarPath === 'boolean' ? p.showTopbarPath : defDesktop.showTopbarPath,
        showComposerHints: typeof p.showComposerHints === 'boolean' ? p.showComposerHints : defDesktop.showComposerHints,
        expandedProjects: Array.isArray(p.expandedProjects) ? p.expandedProjects : [],
        notifications: normalizeNotificationPrefs(p.notifications),
        keybindings: normalizeDesktopKeybindings(p.keybindings),
      };
    }
  } catch {
    // Ignore storage read failure
  }
  return {
    themeMode: 'dark',
    darkThemeId: 'catppuccin-mocha',
    lightThemeId: 'catppuccin-latte',
    accentId: 'theme',
    lang: 'en',
    detail: 'vibe',
    notifications: { ...DEFAULT_NOTIFICATION_PREFS },
    ...defDesktop,
  };
}
