import type { Lang } from '../i18n/strings';
import {
  normalizeBackdropIntensity,
  type BackdropIntensity,
  type ChatWidthChoice,
  type DensityChoice,
  type MonoFontChoice,
  type SidebarPositionChoice,
  type UIFontChoice,
} from '../theme/applyTheme';
import { DEFAULT_DESKTOP_KEYBINDINGS, normalizeDesktopKeybindings, normalizeKeySpec } from '../lib/keybindings';
import { ACCENT_PRESETS, normalizeCustomAccentHex, type ThemeMode } from '../theme/catalog';
import { DEFAULT_NOTIFICATION_PREFS, normalizeNotificationPrefs } from '../lib/notifications';
import type {
  ClientConfigBundle,
  ClientConfigPatch,
  DefaultModelChoice,
  DesktopKeybindings,
  DetailLevel,
  EditorChoice,
  InspectorTab,
  ModelInfo,
  NotificationClientConfig,
  UIStyle,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export const DEFAULT_SPLIT_PANE_KEYBINDING = 'ctrl+\\';

export type PrefsKeybindings = DesktopKeybindings & {
  toggle_split_pane: string;
};

export function normalizeAccentId(val: unknown): string {
  if (typeof val !== 'string') return 'theme';
  const lowered = val.trim().toLowerCase();
  const preset = ACCENT_PRESETS.find((a) => a.id === lowered);
  if (preset) return preset.id;
  return normalizeCustomAccentHex(val) ?? 'theme';
}

export function normalizePrefsKeybindings(
  raw?: Partial<PrefsKeybindings> | null,
): PrefsKeybindings {
  const base = normalizeDesktopKeybindings(raw);
  const rawSplit = typeof raw?.toggle_split_pane === 'string' ? normalizeKeySpec(raw.toggle_split_pane) : null;
  return {
    ...base,
    toggle_split_pane: rawSplit ?? DEFAULT_SPLIT_PANE_KEYBINDING,
  };
}

export interface PersistedPrefs {
  themeMode: ThemeMode;
  darkThemeId: string;
  lightThemeId: string;
  accentId: string;
  lang: Lang;
  detail: DetailLevel;
  defaultAgent: string;
  defaultModels: Record<string, DefaultModelChoice>;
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
  closeToTray: boolean;
  uiStyle: UIStyle;
  backdropIntensity: BackdropIntensity;
  enhancedEffects: boolean;
  onboardingCompleted: boolean;
  userGoals: string[];
  expandedProjects: string[];
  projectsCollapsed: boolean;
  pinnedThreads: string[];
  notifications: NotificationClientConfig;
  keybindings: PrefsKeybindings;
}

export function normalizeUIStyle(val: unknown): UIStyle {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return s === 'basic' ? 'basic' : 'glassy';
}

export function normalizeUserGoals(val: unknown): string[] {
  if (!Array.isArray(val)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const raw of val) {
    if (typeof raw !== 'string') continue;
    const trimmed = raw.trim();
    if (!trimmed) continue;
    const clamped = Array.from(trimmed).slice(0, 64).join('').trim();
    if (!clamped || seen.has(clamped)) continue;
    seen.add(clamped);
    out.push(clamped);
    if (out.length >= 12) break;
  }
  return out;
}

export function normalizePinnedThreads(val: unknown): string[] {
  if (!Array.isArray(val)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const raw of val) {
    if (typeof raw !== 'string') continue;
    const trimmed = raw.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
    if (out.length >= 50) break;
  }
  return out;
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

const RUNTIME_KEY_RE = /^[a-z0-9._-]{1,32}$/;

export function normalizeDefaultAgent(val: unknown): string {
  const s = typeof val === 'string' ? val.trim().toLowerCase() : '';
  return RUNTIME_KEY_RE.test(s) ? s : '';
}

function cleanConfigToken(val: unknown, maxLen: number): string {
  if (typeof val !== 'string') return '';
  const s = val.trim();
  if (!s || s.length > maxLen || /[\r\n\0]/.test(s)) return '';
  return s;
}

export function normalizeDefaultModels(val: unknown): Record<string, DefaultModelChoice> {
  if (!val || typeof val !== 'object' || Array.isArray(val)) return {};
  const out: Record<string, DefaultModelChoice> = {};
  const keys = Object.keys(val as Record<string, unknown>).sort();
  for (const rawKey of keys) {
    const key = normalizeDefaultAgent(rawKey);
    if (!key || key in out) continue;
    const entry = (val as Record<string, unknown>)[rawKey];
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
    const rawEntry = entry as Partial<DefaultModelChoice>;
    const model = cleanConfigToken(rawEntry.model, 256);
    if (!model) continue;
    const effort = cleanConfigToken(rawEntry.effort, 64);
    out[key] = effort ? { model, effort } : { model };
    if (Object.keys(out).length >= 16) break;
  }
  return out;
}

export function resolvePreferredHomeModel(
  models: ModelInfo[],
  userDefault: DefaultModelChoice | undefined,
  currentModel: string,
  currentEffort: string,
  userPickedModel: boolean,
): { model: string; effort: string } {
  if (models.length === 0) {
    return { model: '', effort: '' };
  }
  let pickedId = '';
  if (userPickedModel && currentModel && models.some((m) => m.id === currentModel)) {
    pickedId = currentModel;
  } else if (userDefault?.model && models.some((m) => m.id === userDefault.model)) {
    pickedId = userDefault.model;
  } else {
    pickedId = models.find((m) => m.isDefault)?.id ?? models[0]?.id ?? '';
  }
  const pickedModel = models.find((m) => m.id === pickedId);
  const effList = pickedModel?.supportedEfforts ?? [];
  if (effList.length === 0) {
    return { model: pickedId, effort: '' };
  }
  if (userPickedModel && currentEffort && effList.some((e) => e.value === currentEffort)) {
    return { model: pickedId, effort: currentEffort };
  }
  if (
    pickedId === userDefault?.model &&
    userDefault?.effort &&
    effList.some((e) => e.value === userDefault.effort)
  ) {
    return { model: pickedId, effort: userDefault.effort };
  }
  return { model: pickedId, effort: pickedModel?.defaultEffort || effList[0]?.value || '' };
}

export function bundleToPrefs(
  bundle: ClientConfigBundle,
  opts?: { hasLegacyLocalPrefs?: boolean },
): PersistedPrefs {
  const s = bundle.shared;
  const d = bundle.desktop;
  const themeMode: ThemeMode = s.theme_mode === 'light' || s.theme_mode === 'system' ? s.theme_mode : 'dark';
  const inspectorTab: InspectorTab =
    d.inspector_tab === 'files' || d.inspector_tab === 'git' || d.inspector_tab === 'checkpoints' || d.inspector_tab === 'orch'
      ? d.inspector_tab
      : 'session';
  const hasPriorSavedState = Boolean(bundle.desktop_exists || bundle.shared_exists || opts?.hasLegacyLocalPrefs);
  return {
    themeMode,
    darkThemeId: s.dark_theme || 'catppuccin-mocha',
    lightThemeId: s.light_theme || 'catppuccin-latte',
    accentId: normalizeAccentId(s.accent),
    lang: s.lang === 'vi' ? 'vi' : 'en',
    detail: s.detail_mode === 'tech' ? 'tech' : 'vibe',
    defaultAgent: normalizeDefaultAgent(s.default_agent),
    defaultModels: normalizeDefaultModels(s.default_models),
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
    showTopbarUsage: typeof d.show_topbar_usage === 'boolean' ? d.show_topbar_usage : false,
    showTopbarPath: typeof d.show_topbar_path === 'boolean' ? d.show_topbar_path : true,
    showComposerHints: typeof d.show_composer_hints === 'boolean' ? d.show_composer_hints : true,
    closeToTray: typeof d.close_to_tray === 'boolean' ? d.close_to_tray : true,
    uiStyle: normalizeUIStyle(d.ui_style),
    backdropIntensity: normalizeBackdropIntensity((d as { backdrop_intensity?: unknown }).backdrop_intensity),
    enhancedEffects: typeof d.enhanced_effects === 'boolean' ? d.enhanced_effects : true,
    onboardingCompleted: typeof d.onboarding_completed === 'boolean' ? d.onboarding_completed : hasPriorSavedState,
    userGoals: normalizeUserGoals(d.user_goals),
    expandedProjects: Array.isArray(d.expanded_projects) ? d.expanded_projects : [],
    projectsCollapsed: Boolean(d.projects_collapsed),
    pinnedThreads: normalizePinnedThreads(d.pinned_threads),
    notifications: normalizeNotificationPrefs(s.notifications),
    keybindings: normalizePrefsKeybindings(d.keybindings as Partial<PrefsKeybindings> | undefined),
  };
}

export function prefsToConfigPatch(prefs: PersistedPrefs): ClientConfigPatch {
  return {
    shared: {
      theme_mode: prefs.themeMode,
      dark_theme: prefs.darkThemeId,
      light_theme: prefs.lightThemeId,
      accent: normalizeAccentId(prefs.accentId),
      lang: prefs.lang,
      detail_mode: prefs.detail,
      default_agent: normalizeDefaultAgent(prefs.defaultAgent),
      default_models: normalizeDefaultModels(prefs.defaultModels),
      notifications: {
        ...normalizeNotificationPrefs(prefs.notifications),
        custom_sound_path: prefs.notifications.custom_sound_path?.trim() ?? '',
      },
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
      close_to_tray: Boolean(prefs.closeToTray),
      ui_style: normalizeUIStyle(prefs.uiStyle),
      backdrop_intensity: normalizeBackdropIntensity(prefs.backdropIntensity),
      enhanced_effects: Boolean(prefs.enhancedEffects),
      onboarding_completed: Boolean(prefs.onboardingCompleted),
      user_goals: normalizeUserGoals(prefs.userGoals),
      expanded_projects: prefs.expandedProjects,
      projects_collapsed: Boolean(prefs.projectsCollapsed),
      pinned_threads: normalizePinnedThreads(prefs.pinnedThreads),
      keybindings: normalizePrefsKeybindings(prefs.keybindings),
    } as ClientConfigPatch['desktop'],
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
  | 'themeMode'
  | 'darkThemeId'
  | 'lightThemeId'
  | 'accentId'
  | 'lang'
  | 'detail'
  | 'defaultAgent'
  | 'defaultModels'
  | 'notifications'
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
    showTopbarUsage: false,
    showTopbarPath: true,
    showComposerHints: true,
    closeToTray: true,
    uiStyle: 'glassy',
    backdropIntensity: 'vivid',
    enhancedEffects: true,
    onboardingCompleted: false,
    userGoals: [],
    expandedProjects: [],
    projectsCollapsed: false,
    pinnedThreads: [],
    keybindings: {
      ...DEFAULT_DESKTOP_KEYBINDINGS,
      toggle_split_pane: DEFAULT_SPLIT_PANE_KEYBINDING,
    },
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
        accentId: normalizeAccentId(p.accentId),
        lang: p.lang === 'vi' ? 'vi' : 'en',
        detail: p.detail === 'tech' ? 'tech' : 'vibe',
        defaultAgent: normalizeDefaultAgent(p.defaultAgent),
        defaultModels: normalizeDefaultModels(p.defaultModels),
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
        closeToTray: typeof p.closeToTray === 'boolean' ? p.closeToTray : defDesktop.closeToTray,
        uiStyle: normalizeUIStyle(p.uiStyle),
        backdropIntensity: normalizeBackdropIntensity(p.backdropIntensity),
        enhancedEffects: typeof p.enhancedEffects === 'boolean' ? p.enhancedEffects : defDesktop.enhancedEffects,
        onboardingCompleted: typeof p.onboardingCompleted === 'boolean' ? p.onboardingCompleted : true,
        userGoals: normalizeUserGoals(p.userGoals),
        expandedProjects: Array.isArray(p.expandedProjects) ? p.expandedProjects : [],
        projectsCollapsed: Boolean(p.projectsCollapsed),
        pinnedThreads: normalizePinnedThreads(p.pinnedThreads),
        notifications: normalizeNotificationPrefs(p.notifications),
        keybindings: normalizePrefsKeybindings(p.keybindings),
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
    defaultAgent: '',
    defaultModels: {},
    notifications: { ...DEFAULT_NOTIFICATION_PREFS },
    ...defDesktop,
  };
}
