import React, { StrictMode } from 'react';
import { act, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SettingsModal } from '../components/SettingsModal';
import { stringsFor } from '../i18n/strings';
import type { ClientConfigBundle, ClientConfigPatch } from '../lib/types';
import {
  bundleToPrefs,
  prefsToConfigPatch,
  shouldMigrateLegacyPrefs,
  syncInitialConfig,
  useModexStore,
} from '../state/useModexStore';

function makeBundle(overrides: Partial<ClientConfigBundle> = {}): ClientConfigBundle {
  return {
    config_dir: '/home/tester/.config/modex',
    shared_exists: false,
    desktop_exists: false,
    tui_exists: false,
    shared: {
      version: 1,
      theme_mode: 'dark',
      dark_theme: 'catppuccin-mocha',
      light_theme: 'catppuccin-latte',
      accent: 'theme',
      lang: 'en',
      detail_mode: 'vibe',
      notifications: {
        in_app: true,
        os: true,
        on_turn_completed: true,
        on_turn_failed: true,
        on_decision_required: true,
        sound: false,
        when_unfocused_only: true,
      },
    },
    desktop: {
      zoom: 120,
      ui_font: 'roboto',
      ui_font_size: 14,
      mono_font: 'jetbrains-mono',
      mono_font_size: 13,
      terminal_font_size: 13,
      chat_width: 'wide',
      density: 'comfortable',
      sidebar_position: 'left',
      sidebar_open: true,
      inspector_open: false,
      inspector_tab: 'session',
      terminal_open: false,
      transparent_composer: false,
      send_on_enter: true,
      show_topbar_usage: true,
      show_topbar_path: true,
      show_composer_hints: true,
      expanded_projects: ['/repo/modex'],
      keybindings: {
        palette: 'ctrl+k',
        toggle_sidebar: 'ctrl+b',
        toggle_inspector: 'ctrl+i',
        toggle_terminal: 'ctrl+`',
        toggle_preview: 'ctrl+shift+l',
        toggle_split_pane: 'ctrl+\\',
        toggle_mode: 'ctrl+m',
        toggle_detail: 'ctrl+d',
        zoom_in: 'ctrl+=',
        zoom_out: 'ctrl+-',
        zoom_reset: 'ctrl+0',
      },
    },
    ...overrides,
  };
}

describe('Desktop Disk Config Sync', () => {
  it('maps bundle <-> prefs including full desktop layout, typography, notifications, and keybindings', () => {
    const bundle = makeBundle({
      shared_exists: true,
      desktop_exists: true,
      shared: {
        ...makeBundle().shared,
        theme_mode: 'light',
        light_theme: 'github-light',
        accent: 'cyan',
        lang: 'vi',
        detail_mode: 'tech',
        notifications: {
          in_app: false,
          os: true,
          on_turn_completed: false,
          on_turn_failed: true,
          on_decision_required: true,
          sound: true,
          when_unfocused_only: false,
        },
      },
      desktop: {
        ...makeBundle().desktop,
        zoom: 135,
        ui_font: 'inter',
        ui_font_size: 16,
        mono_font: 'fira-code',
        mono_font_size: 14,
        terminal_font_size: 15,
        chat_width: 'full',
        density: 'compact',
        sidebar_position: 'right',
        sidebar_open: false,
        inspector_open: true,
        inspector_tab: 'orch',
        terminal_open: true,
        transparent_composer: true,
        send_on_enter: false,
        show_topbar_usage: false,
        show_topbar_path: false,
        show_composer_hints: false,
        close_to_tray: true,
        expanded_projects: ['p1', 'p2'],
        projects_collapsed: true,
        pinned_threads: ['th-pin-1', 'th-pin-1', '  th-pin-2  '],
        keybindings: {
          ...makeBundle().desktop.keybindings,
          palette: 'ctrl+space' as unknown as string, // invalid normalized back to default
          toggle_sidebar: 'ctrl+\\',
        },
      },
    });

    const prefs = bundleToPrefs(bundle);
    expect(prefs).toEqual({
      themeMode: 'light',
      darkThemeId: 'catppuccin-mocha',
      lightThemeId: 'github-light',
      accentId: 'cyan',
      lang: 'vi',
      detail: 'tech',
      defaultAgent: '',
      defaultModels: {},
      zoom: 135,
      uiFont: 'inter',
      uiFontSize: 16,
      monoFont: 'fira-code',
      monoFontSize: 14,
      terminalFontSize: 15,
      chatWidth: 'full',
      density: 'compact',
      editor: 'auto',
      sidebarPosition: 'right',
      sidebarOpen: false,
      inspectorOpen: true,
      inspectorTab: 'orch',
      terminalOpen: true,
      transparentComposer: true,
      sendOnEnter: false,
      showTopbarUsage: false,
      showTopbarPath: false,
      showComposerHints: false,
      closeToTray: true,
      uiStyle: 'glassy',
      backdropIntensity: 'vivid',
      enhancedEffects: true,
      onboardingCompleted: true,
      userGoals: [],
      expandedProjects: ['p1', 'p2'],
      projectsCollapsed: true,
      pinnedThreads: ['th-pin-1', 'th-pin-2'],
      notifications: {
        in_app: false,
        os: true,
        on_turn_completed: false,
        on_turn_failed: true,
        on_decision_required: true,
        sound: true,
        when_unfocused_only: false,
      },
      keybindings: {
        ...makeBundle().desktop.keybindings,
        palette: 'ctrl+k',
        toggle_sidebar: 'ctrl+\\',
        toggle_split_pane: 'ctrl+\\',
      },
    });

    const patch = prefsToConfigPatch(prefs);
    expect(patch.shared).toEqual({
      theme_mode: 'light',
      dark_theme: 'catppuccin-mocha',
      light_theme: 'github-light',
      accent: 'cyan',
      lang: 'vi',
      detail_mode: 'tech',
      default_agent: '',
      default_models: {},
      notifications: {
        in_app: false,
        os: true,
        on_turn_completed: false,
        on_turn_failed: true,
        on_decision_required: true,
        sound: true,
        custom_sound_path: '',
        when_unfocused_only: false,
      },
    });
    expect(patch.desktop).toEqual({
      zoom: 135,
      ui_font: 'inter',
      ui_font_size: 16,
      mono_font: 'fira-code',
      mono_font_size: 14,
      terminal_font_size: 15,
      chat_width: 'full',
      density: 'compact',
      editor: 'auto',
      sidebar_position: 'right',
      sidebar_open: false,
      inspector_open: true,
      inspector_tab: 'orch',
      terminal_open: true,
      transparent_composer: true,
      send_on_enter: false,
      show_topbar_usage: false,
      show_topbar_path: false,
      show_composer_hints: false,
      close_to_tray: true,
      ui_style: 'glassy',
      backdrop_intensity: 'vivid',
      enhanced_effects: true,
      onboarding_completed: true,
      user_goals: [],
      expanded_projects: ['p1', 'p2'],
      projects_collapsed: true,
      pinned_threads: ['th-pin-1', 'th-pin-2'],
      keybindings: {
        ...makeBundle().desktop.keybindings,
        palette: 'ctrl+k',
        toggle_sidebar: 'ctrl+\\',
        toggle_split_pane: 'ctrl+\\',
      },
    });
    expect(bundleToPrefs(makeBundle()).projectsCollapsed).toBe(false);
    expect(
      bundleToPrefs(makeBundle({ desktop: { ...makeBundle().desktop, projects_collapsed: true } })).projectsCollapsed,
    ).toBe(true);
    expect(bundleToPrefs(makeBundle()).closeToTray).toBe(true);
    expect(
      bundleToPrefs(makeBundle({ desktop: { ...makeBundle().desktop, close_to_tray: false } })).closeToTray,
    ).toBe(false);
    expect(bundleToPrefs(makeBundle()).backdropIntensity).toBe('vivid');
    expect(
      bundleToPrefs(makeBundle({ desktop: { ...makeBundle().desktop, backdrop_intensity: 'off' } as ClientConfigBundle['desktop'] }))
        .backdropIntensity,
    ).toBe('off');
    expect(
      bundleToPrefs(makeBundle({ desktop: { ...makeBundle().desktop, backdrop_intensity: 'subtle' } as ClientConfigBundle['desktop'] }))
        .backdropIntensity,
    ).toBe('subtle');
    expect(
      bundleToPrefs(makeBundle({ desktop: { ...makeBundle().desktop, backdrop_intensity: 'invalid' as unknown as ClientConfigBundle['desktop']['backdrop_intensity'] } }))
        .backdropIntensity,
    ).toBe('vivid');
    expect(
      bundleToPrefs(makeBundle({ shared: { ...makeBundle().shared, accent: ' #38bdf8 ' } })).accentId,
    ).toBe('#38BDF8');
    expect(
      bundleToPrefs(makeBundle({ shared: { ...makeBundle().shared, accent: '#fff' } })).accentId,
    ).toBe('theme');
    expect(
      bundleToPrefs(
        makeBundle({
          desktop: {
            ...makeBundle().desktop,
            keybindings: { ...makeBundle().desktop.keybindings, toggle_split_pane: ' CTRL+SHIFT+\\ ' },
          } as ClientConfigBundle['desktop'],
        }),
      ).keybindings.toggle_split_pane,
    ).toBe('ctrl+shift+\\');
    expect(
      bundleToPrefs(
        makeBundle({
          desktop: {
            ...makeBundle().desktop,
            keybindings: { ...makeBundle().desktop.keybindings, toggle_split_pane: 'ctrl+c' },
          } as ClientConfigBundle['desktop'],
        }),
      ).keybindings.toggle_split_pane,
    ).toBe('ctrl+\\');
  });

  it('migrates legacy localStorage once only when both shared_exists and desktop_exists are false', async () => {
    const legacyPrefs = bundleToPrefs(
      makeBundle({
        shared: {
          ...makeBundle().shared,
          dark_theme: 'tokyo-night',
          accent: 'purple',
        },
      }),
    );

    expect(shouldMigrateLegacyPrefs(makeBundle(), true)).toBe(true);
    expect(shouldMigrateLegacyPrefs(makeBundle(), false)).toBe(false);
    expect(shouldMigrateLegacyPrefs(makeBundle({ shared_exists: true }), true)).toBe(false);
    expect(shouldMigrateLegacyPrefs(makeBundle({ desktop_exists: true }), true)).toBe(false);

    const savedBundle = makeBundle({
      shared_exists: true,
      desktop_exists: true,
      shared: { ...makeBundle().shared, dark_theme: 'tokyo-night', accent: 'purple' },
    });
    const getConfig = vi.fn().mockResolvedValue(makeBundle());
    const saveConfig = vi.fn<(patch: ClientConfigPatch) => Promise<ClientConfigBundle>>().mockResolvedValue(savedBundle);

    const resMigrated = await syncInitialConfig({ getConfig, saveConfig }, legacyPrefs, true);
    expect(resMigrated.migrated).toBe(true);
    expect(saveConfig).toHaveBeenCalledTimes(1);
    expect(resMigrated.bundle.shared.dark_theme).toBe('tokyo-night');

    // Disk wins when shared_exists is already true (e.g. TUI created config.json first).
    const tuiConfiguredBundle = makeBundle({
      shared_exists: true,
      shared: { ...makeBundle().shared, dark_theme: 'nord', accent: 'green' },
    });
    const getDiskConfig = vi.fn().mockResolvedValue(tuiConfiguredBundle);
    const saveDiskConfig = vi.fn();
    const resDisk = await syncInitialConfig({ getConfig: getDiskConfig, saveConfig: saveDiskConfig }, legacyPrefs, true);
    expect(resDisk.migrated).toBe(false);
    expect(saveDiskConfig).not.toHaveBeenCalled();
    expect(resDisk.bundle.shared.dark_theme).toBe('nord');
  });

  describe('StrictMode store hydration and SettingsModal configDir display', () => {
    const origFetch = globalThis.fetch;
    const origWS = globalThis.WebSocket;
    const origMatchMedia = window.matchMedia;

    afterEach(() => {
      vi.useRealTimers();
      vi.restoreAllMocks();
      globalThis.fetch = origFetch;
      globalThis.WebSocket = origWS;
      window.matchMedia = origMatchMedia;
      window.localStorage?.clear?.();
      window.sessionStorage?.clear?.();
      window.history.replaceState(null, '', '/');
    });

    it('renders configDir in SettingsModal and flushes pre-hydration toggleProjectExpanded under StrictMode', async () => {
      vi.useFakeTimers();
      window.history.replaceState(null, '', '/#token=tok-sync');
      window.matchMedia = vi.fn().mockImplementation(() => ({
        matches: true,
        media: '(prefers-color-scheme: dark)',
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })) as unknown as typeof window.matchMedia;

      class NoopWS {
        readyState = 1;
        close = vi.fn();
        send = vi.fn();
      }
      globalThis.WebSocket = NoopWS as unknown as typeof WebSocket;

      let resolveInitialGet!: (res: Response) => void;
      const getPromise = new Promise<Response>((resolve) => {
        resolveInitialGet = resolve;
      });
      const saveCalls: ClientConfigPatch[] = [];
      const fetchMock = vi.fn().mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/api/config') && (!init?.method || init.method === 'GET')) {
          return getPromise;
        }
        if (url.endsWith('/api/config') && init?.method === 'PUT') {
          const parsed = JSON.parse(String(init.body)) as ClientConfigPatch;
          saveCalls.push(parsed);
          return Promise.resolve(new Response(JSON.stringify(makeBundle({ shared_exists: true, desktop_exists: true })), { status: 200 }));
        }
        return Promise.resolve(new Response(JSON.stringify({ hosts: [], active_host_id: 'local' }), { status: 200 }));
      });
      globalThis.fetch = fetchMock as unknown as typeof fetch;

      let storeRef: ReturnType<typeof useModexStore> | null = null;
      function Harness() {
        const store = useModexStore();
        storeRef = store;
        return React.createElement(SettingsModal, {
          t: stringsFor('en'),
          open: true,
          client: null,
          themeMode: store.prefs.themeMode,
          darkThemeId: store.prefs.darkThemeId,
          lightThemeId: store.prefs.lightThemeId,
          accentId: store.prefs.accentId,
          lang: store.prefs.lang,
          configDir: store.configDir,
          onChangeThemeMode: vi.fn(),
          onSelectTheme: vi.fn(),
          onSelectAccent: vi.fn(),
          onChangeLang: vi.fn(),
          onClose: vi.fn(),
          onToast: vi.fn(),
        });
      }

      render(React.createElement(StrictMode, null, React.createElement(Harness)));

      // Flush resolveBridgeConfig microtasks up to GET /api/config
      await act(async () => {
        await Promise.resolve();
        await Promise.resolve();
      });

      // Pre-hydration toggle must be tracked as dirty so disk hydration cannot clobber it
      // and it must flush via debounced PUT once configHydrated transitions to true.
      act(() => {
        storeRef!.toggleProjectExpanded('/repo/early');
      });

      await act(async () => {
        resolveInitialGet(
          new Response(
            JSON.stringify(
              makeBundle({
                shared_exists: true,
                desktop_exists: true,
                config_dir: '/home/tester/.config/modex',
              }),
            ),
            { status: 200 },
          ),
        );
        await Promise.resolve();
        await Promise.resolve();
      });

      expect(screen.getByText('/home/tester/.config/modex')).toBeTruthy();

      await act(async () => {
        vi.advanceTimersByTime(300);
        await Promise.resolve();
      });

      expect(saveCalls.length).toBe(1);
      expect(saveCalls[0].desktop?.expanded_projects).toEqual(['/repo/early']);
    });

    it('calls POST /api/config/reset with desktop scope and restores defaults while preserving shared config', async () => {
      window.history.replaceState(null, '', '/#token=tok-reset');
      window.matchMedia = vi.fn().mockImplementation(() => ({
        matches: true,
        media: '(prefers-color-scheme: dark)',
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })) as unknown as typeof window.matchMedia;

      class NoopWS {
        readyState = 1;
        close = vi.fn();
        send = vi.fn();
      }
      globalThis.WebSocket = NoopWS as unknown as typeof WebSocket;

      const customBundle = makeBundle({
        shared_exists: true,
        desktop_exists: true,
        shared: { ...makeBundle().shared, dark_theme: 'nord', accent: 'purple' },
        desktop: {
          ...makeBundle().desktop,
          zoom: 140,
          sidebar_position: 'right',
          transparent_composer: true,
          send_on_enter: false,
        },
      });
      const resetBundle = makeBundle({
        shared_exists: true,
        desktop_exists: true,
        shared: { ...makeBundle().shared, dark_theme: 'nord', accent: 'purple' },
        desktop: {
          ...makeBundle().desktop,
          zoom: 100,
          sidebar_position: 'left',
          transparent_composer: false,
          send_on_enter: true,
        },
      });

      const resetBodies: unknown[] = [];
      globalThis.fetch = vi.fn().mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/api/config/reset') && init?.method === 'POST') {
          resetBodies.push(JSON.parse(String(init.body)));
          return Promise.resolve(new Response(JSON.stringify(resetBundle), { status: 200 }));
        }
        if (url.endsWith('/api/config') && (!init?.method || init.method === 'GET')) {
          return Promise.resolve(new Response(JSON.stringify(customBundle), { status: 200 }));
        }
        if (url.endsWith('/api/config') && init?.method === 'PUT') {
          return Promise.resolve(new Response(JSON.stringify(customBundle), { status: 200 }));
        }
        return Promise.resolve(new Response(JSON.stringify({ hosts: [], active_host_id: 'local' }), { status: 200 }));
      }) as unknown as typeof fetch;

      let storeRef: ReturnType<typeof useModexStore> | null = null;
      function Harness() {
        storeRef = useModexStore();
        return null;
      }

      render(React.createElement(Harness));
      await vi.waitFor(() => {
        expect(storeRef?.prefs.zoom).toBe(140);
        expect(storeRef?.prefs.sidebarPosition).toBe('right');
      });

      await act(async () => {
        await storeRef!.resetDesktopConfig();
      });

      expect(resetBodies).toEqual([{ scope: 'desktop' }]);
      expect(storeRef!.prefs.zoom).toBe(100);
      expect(storeRef!.prefs.sidebarPosition).toBe('left');
      expect(storeRef!.prefs.transparentComposer).toBe(false);
      expect(storeRef!.prefs.sendOnEnter).toBe(true);
      expect(storeRef!.prefs.darkThemeId).toBe('nord');
      expect(storeRef!.prefs.accentId).toBe('purple');
    });
  });
});
