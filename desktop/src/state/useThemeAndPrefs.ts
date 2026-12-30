import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { stringsFor } from '../i18n/strings';
import type { ModexWSClient } from '../lib/wsClient';
import { applyDesktopDisplaySettings, applyThemeVariables } from '../theme/applyTheme';
import { resolveActiveThemeId, resolveThemeAndSyntax } from '../theme/catalog';
import {
  PREFS_KEY,
  bundleToPrefs,
  defaultDesktopPrefsSlice,
  hasLegacyLocalStoragePrefs,
  loadPrefs,
  normalizePositiveClamp,
  prefsToConfigPatch,
  syncInitialConfig,
  type PersistedPrefs,
} from './prefs';

export interface UseThemeAndPrefsDeps {
  client: ModexWSClient | null;
  clientRef: React.MutableRefObject<ModexWSClient | null>;
  pushToast: (text: string, isError?: boolean) => void;
}

export function useThemeAndPrefs({ client, clientRef, pushToast }: UseThemeAndPrefsDeps) {
  const hadLegacyPrefsRef = useRef<boolean | null>(null);
  if (hadLegacyPrefsRef.current === null) {
    hadLegacyPrefsRef.current = hasLegacyLocalStoragePrefs();
  }
  const [prefs, setPrefs] = useState<PersistedPrefs>(loadPrefs);
  const initialPrefsRef = useRef<PersistedPrefs>(prefs);
  const prefsDirtyBeforeHydrateRef = useRef<boolean>(false);
  const configHydratedRef = useRef<boolean>(false);
  const [configHydrated, setConfigHydrated] = useState<boolean>(false);
  const lastSyncedPatchJsonRef = useRef<string>('');
  const configSaveTimerRef = useRef<number | null>(null);
  const [configDir, setConfigDir] = useState<string>('');
  const [systemDark, setSystemDark] = useState<boolean>(() =>
    typeof window !== 'undefined' ? window.matchMedia('(prefers-color-scheme: dark)').matches : true,
  );
  const prefsRef = useRef<PersistedPrefs>(prefs);
  prefsRef.current = prefs;

  const setPrefsTracked: typeof setPrefs = useCallback((updater) => {
    if (!configHydratedRef.current) {
      prefsDirtyBeforeHydrateRef.current = true;
    }
    setPrefs(updater);
  }, []);

  useEffect(() => {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {
      // Ignore
    }
  }, [prefs]);

  useEffect(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const handler = (e: MediaQueryListEvent) => setSystemDark(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);

  const activeThemeId = useMemo(
    () => resolveActiveThemeId(prefs.themeMode, prefs.darkThemeId, prefs.lightThemeId, systemDark),
    [prefs.themeMode, prefs.darkThemeId, prefs.lightThemeId, systemDark],
  );

  const { palette, syntax } = useMemo(
    () => resolveThemeAndSyntax(activeThemeId, prefs.accentId),
    [activeThemeId, prefs.accentId],
  );

  useEffect(() => {
    applyThemeVariables(palette, syntax, prefs.backdropIntensity);
  }, [palette, syntax, prefs.backdropIntensity]);

  useEffect(() => {
    applyDesktopDisplaySettings({
      zoom: prefs.zoom,
      uiFont: prefs.uiFont,
      uiFontSize: prefs.uiFontSize,
      monoFont: prefs.monoFont,
      monoFontSize: prefs.monoFontSize,
      terminalFontSize: prefs.terminalFontSize,
      chatWidth: prefs.chatWidth,
      density: prefs.density,
      sidebarPosition: prefs.sidebarPosition,
      transparentComposer: prefs.transparentComposer,
      uiStyle: prefs.uiStyle,
      enhancedEffects: prefs.enhancedEffects,
    });
  }, [
    prefs.chatWidth,
    prefs.density,
    prefs.enhancedEffects,
    prefs.monoFont,
    prefs.monoFontSize,
    prefs.sidebarPosition,
    prefs.terminalFontSize,
    prefs.transparentComposer,
    prefs.uiFont,
    prefs.uiFontSize,
    prefs.uiStyle,
    prefs.zoom,
  ]);

  const t = useMemo(() => stringsFor(prefs.lang), [prefs.lang]);

  useEffect(() => {
    return () => {
      if (configSaveTimerRef.current !== null) {
        window.clearTimeout(configSaveTimerRef.current);
        configSaveTimerRef.current = null;
      }
    };
  }, []);

  const hydrateConfig = useCallback(
    (
      wsClient: ModexWSClient,
      isMounted: () => boolean,
      onDiskPrefsApplied: (diskPrefs: PersistedPrefs) => void,
    ) => {
      void syncInitialConfig(wsClient, initialPrefsRef.current, Boolean(hadLegacyPrefsRef.current))
        .then(({ bundle, migrated }) => {
          if (!isMounted()) return;
          setConfigDir(bundle.config_dir || '');
          const diskPrefs = bundleToPrefs(bundle, {
            hasLegacyLocalPrefs: Boolean(hadLegacyPrefsRef.current),
          });
          lastSyncedPatchJsonRef.current = JSON.stringify(prefsToConfigPatch(diskPrefs));
          configHydratedRef.current = true;
          if (!migrated && !prefsDirtyBeforeHydrateRef.current) {
            setPrefs(diskPrefs);
            onDiskPrefsApplied(diskPrefs);
          }
          setConfigHydrated(true);
        })
        .catch(() => {
          if (isMounted()) {
            configHydratedRef.current = true;
            setConfigHydrated(true);
          }
        });
    },
    [],
  );

  useEffect(() => {
    if (!client || !configHydrated) return;
    const patch = prefsToConfigPatch(prefs);
    const nextJson = JSON.stringify(patch);
    if (nextJson === lastSyncedPatchJsonRef.current) return;
    if (configSaveTimerRef.current !== null) {
      window.clearTimeout(configSaveTimerRef.current);
    }
    configSaveTimerRef.current = window.setTimeout(() => {
      configSaveTimerRef.current = null;
      void client
        .saveConfig(patch)
        .then(() => {
          lastSyncedPatchJsonRef.current = nextJson;
        })
        .catch(() => {
          // Non-fatal: keep localStorage cache until next edit or reconnect
        });
    }, 250);
    return () => {
      if (configSaveTimerRef.current !== null) {
        window.clearTimeout(configSaveTimerRef.current);
        configSaveTimerRef.current = null;
      }
    };
  }, [client, configHydrated, prefs]);

  const toggleProjectExpanded = useCallback(
    (projectId: string) => {
      setPrefsTracked((prev) => {
        const exists = prev.expandedProjects.includes(projectId);
        return {
          ...prev,
          expandedProjects: exists
            ? prev.expandedProjects.filter((id) => id !== projectId)
            : [...prev.expandedProjects, projectId],
        };
      });
    },
    [setPrefsTracked],
  );

  const toggleProjectsCollapsed = useCallback(() => {
    setPrefsTracked((prev) => ({
      ...prev,
      projectsCollapsed: !prev.projectsCollapsed,
    }));
  }, [setPrefsTracked]);

  const collapseAllProjects = useCallback(() => {
    setPrefsTracked((prev) => {
      if (prev.expandedProjects.length === 0) return prev;
      return {
        ...prev,
        expandedProjects: [],
      };
    });
  }, [setPrefsTracked]);

  const togglePinThread = useCallback(
    (threadId: string) => {
      const clean = threadId.trim();
      if (!clean) return;
      setPrefsTracked((prev) => {
        const exists = prev.pinnedThreads.includes(clean);
        return {
          ...prev,
          pinnedThreads: exists
            ? prev.pinnedThreads.filter((id) => id !== clean)
            : [clean, ...prev.pinnedThreads].slice(0, 50),
        };
      });
    },
    [setPrefsTracked],
  );

  const prunePinnedThreads = useCallback(
    (threadIds: readonly string[]) => {
      const cleaned = threadIds.map((id) => id.trim()).filter(Boolean);
      if (cleaned.length === 0) return;
      const drop = new Set(cleaned);
      setPrefsTracked((prev) => {
        if (!prev.pinnedThreads.some((id) => drop.has(id))) return prev;
        return {
          ...prev,
          pinnedThreads: prev.pinnedThreads.filter((id) => !drop.has(id)),
        };
      });
    },
    [setPrefsTracked],
  );

  const removeExpandedProject = useCallback(
    (projectId: string) => {
      const clean = projectId.trim();
      if (!clean) return;
      setPrefsTracked((prev) => {
        if (!prev.expandedProjects.includes(clean)) return prev;
        return {
          ...prev,
          expandedProjects: prev.expandedProjects.filter((id) => id !== clean),
        };
      });
    },
    [setPrefsTracked],
  );

  const adjustZoom = useCallback(
    (delta: number) => {
      setPrefsTracked((prev) => ({
        ...prev,
        zoom: normalizePositiveClamp(prev.zoom + delta, 80, 150, 100),
      }));
    },
    [setPrefsTracked],
  );

  const resetZoom = useCallback(() => {
    setPrefsTracked((prev) => ({ ...prev, zoom: 100 }));
  }, [setPrefsTracked]);

  const resetDesktopConfig = useCallback(async () => {
    const c = clientRef.current;
    if (configSaveTimerRef.current !== null) {
      window.clearTimeout(configSaveTimerRef.current);
      configSaveTimerRef.current = null;
    }
    if (c) {
      try {
        const nextBundle = await c.resetConfig('desktop');
        const nextPrefs = bundleToPrefs(nextBundle);
        lastSyncedPatchJsonRef.current = JSON.stringify(prefsToConfigPatch(nextPrefs));
        configHydratedRef.current = true;
        prefsDirtyBeforeHydrateRef.current = false;
        setPrefs(nextPrefs);
        pushToast(prefsRef.current.lang === 'vi' ? 'Đã đặt lại cài đặt Desktop mặc định' : 'Desktop settings reset to defaults');
        return;
      } catch (err) {
        pushToast(err instanceof Error ? err.message : 'Reset failed', true);
        return;
      }
    }
    setPrefsTracked((prev) => ({
      ...prev,
      ...defaultDesktopPrefsSlice(),
      onboardingCompleted: prev.onboardingCompleted,
    }));
    pushToast(prefsRef.current.lang === 'vi' ? 'Đã đặt lại cài đặt Desktop mặc định' : 'Desktop settings reset to defaults');
  }, [clientRef, pushToast, setPrefsTracked]);

  return {
    t,
    prefs,
    prefsRef,
    setPrefs: setPrefsTracked,
    configDir,
    activeThemeId,
    palette,
    syntax,
    hydrateConfig,
    toggleProjectExpanded,
    toggleProjectsCollapsed,
    collapseAllProjects,
    togglePinThread,
    prunePinnedThreads,
    removeExpandedProject,
    adjustZoom,
    resetZoom,
    resetDesktopConfig,
  };
}
