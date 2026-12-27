// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { HomeLaunchView } from '../components/HomeLaunchView';
import { ModelEffortPopover } from '../components/ModelEffortPopover';
import { stringsFor } from '../i18n/strings';
import type { AgentInfo, ClientConfigBundle, ModelInfo } from '../lib/types';
import {
  bundleToPrefs,
  defaultDesktopPrefsSlice,
  prefsToConfigPatch,
  resolvePreferredHomeModel,
} from '../state/prefs';

afterEach(() => {
  cleanup();
});

const t = stringsFor('en');

const sampleModels: ModelInfo[] = [
  {
    id: 'gpt-5.3',
    displayName: 'GPT 5.3',
    isDefault: true,
    defaultEffort: 'low',
    supportedEfforts: [
      { value: 'low', label: 'Low' },
      { value: 'high', label: 'High' },
    ],
  },
  {
    id: 'gpt-5.4',
    displayName: 'GPT 5.4',
    defaultEffort: 'medium',
    supportedEfforts: [
      { value: 'medium', label: 'Medium' },
      { value: 'high', label: 'High' },
    ],
  },
];

describe('default model and agent prefs', () => {
  it('round-trips default_agent and default_models through bundleToPrefs and prefsToConfigPatch', () => {
    const bundle: ClientConfigBundle = {
      config_dir: '/tmp/modex',
      shared_exists: true,
      desktop_exists: true,
      tui_exists: false,
      shared: {
        version: 1,
        theme_mode: 'dark',
        dark_theme: 'catppuccin-mocha',
        light_theme: 'catppuccin-latte',
        accent: 'theme',
        lang: 'en',
        detail_mode: 'vibe',
        default_agent: ' Codex ',
        default_models: {
          CODEX: { model: 'gpt-5.4', effort: 'high' },
          'bad!': { model: 'nope' },
        },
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
        ...defaultDesktopPrefsSlice(),
        ui_font: 'roboto',
        ui_font_size: 14,
        mono_font: 'jetbrains-mono',
        mono_font_size: 13,
        terminal_font_size: 13,
        chat_width: 'wide',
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
        expanded_projects: [],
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
    };

    const prefs = bundleToPrefs(bundle);
    expect(prefs.defaultAgent).toBe('codex');
    expect(prefs.defaultModels).toEqual({ codex: { model: 'gpt-5.4', effort: 'high' } });

    const patch = prefsToConfigPatch({ ...prefs, defaultAgent: '', defaultModels: {} });
    expect(patch.shared?.default_agent).toBe('');
    expect(patch.shared?.default_models).toEqual({});
  });

  it('resolves preferred home model with priority userPicked > savedDefault > isDefault > first', () => {
    // Saved default beats backend isDefault.
    expect(
      resolvePreferredHomeModel(sampleModels, { model: 'gpt-5.4', effort: 'high' }, '', '', false),
    ).toEqual({ model: 'gpt-5.4', effort: 'high' });

    // Manual pick beats saved default.
    expect(
      resolvePreferredHomeModel(sampleModels, { model: 'gpt-5.4', effort: 'high' }, 'gpt-5.3', 'low', true),
    ).toEqual({ model: 'gpt-5.3', effort: 'low' });

    // Stale saved default falls back cleanly to backend isDefault.
    expect(
      resolvePreferredHomeModel(sampleModels, { model: 'removed-model', effort: 'high' }, '', '', false),
    ).toEqual({ model: 'gpt-5.3', effort: 'low' });
  });
});

describe('ModelEffortPopover default controls', () => {
  it('invokes onSetAsDefault with current model and effort', () => {
    const onSetAsDefault = vi.fn();
    render(
      <ModelEffortPopover
        t={t}
        agentLabel="Codex"
        models={sampleModels}
        selectedModel="gpt-5.4"
        selectedEffort="high"
        thoughtOptions={[]}
        onSelectModel={vi.fn()}
        onSelectEffort={vi.fn()}
        onSetAsDefault={onSetAsDefault}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: /model & effort/i }));
    const setBtn = screen.getByRole('button', { name: /set as default/i });
    expect(setBtn).toBeTruthy();
    fireEvent.click(setBtn);
    expect(onSetAsDefault).toHaveBeenCalledWith('gpt-5.4', 'high');
  });

  it('shows default indicator and clear button when current selection matches saved default', () => {
    const onClearDefault = vi.fn();
    render(
      <ModelEffortPopover
        t={t}
        agentLabel="Codex"
        models={sampleModels}
        selectedModel="gpt-5.4"
        selectedEffort="high"
        userDefaultModel="gpt-5.4"
        userDefaultEffort="high"
        thoughtOptions={[]}
        onSelectModel={vi.fn()}
        onSelectEffort={vi.fn()}
        onSetAsDefault={vi.fn()}
        onClearDefault={onClearDefault}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: /model & effort/i }));
    expect(screen.getByText(/default for codex/i)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /clear default/i }));
    expect(onClearDefault).toHaveBeenCalledTimes(1);
  });

  it('hides Set as default button when onSetAsDefault is omitted (App.tsx default)', () => {
    render(
      <ModelEffortPopover
        t={t}
        agentLabel="Codex"
        models={sampleModels}
        selectedModel="gpt-5.4"
        selectedEffort="high"
        thoughtOptions={[]}
        onSelectModel={vi.fn()}
        onSelectEffort={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: /model & effort/i }));
    expect(screen.queryByRole('button', { name: /set as default/i })).toBeNull();
  });
});

describe('HomeLaunchView default agent button', () => {
  it('toggles saved default agent cleanly', () => {
    const agents: AgentInfo[] = [
      { id: 'codex', label: 'Codex', ready: true, capabilities: [] },
      { id: 'claude', label: 'Claude', ready: true, capabilities: [] },
    ];
    const onSetDefaultAgent = vi.fn();
    const { rerender } = render(
      <HomeLaunchView
        t={t}
        agents={agents}
        projects={[]}
        connected
        homeAgent="codex"
        homeWorkspace="/repo"
        homeProjectId=""
        homePermissionMode="host-default"
        defaultWorkspace="/repo"
        defaultAgent=""
        onSelectAgent={vi.fn()}
        onSelectProject={vi.fn()}
        onChangeWorkspace={vi.fn()}
        onSelectPermissionMode={vi.fn()}
        onNewProject={vi.fn()}
        onSetDefaultAgent={onSetDefaultAgent}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: /set as default/i }));
    expect(onSetDefaultAgent).toHaveBeenCalledWith('codex');

    rerender(
      <HomeLaunchView
        t={t}
        agents={agents}
        projects={[]}
        connected
        homeAgent="codex"
        homeWorkspace="/repo"
        homeProjectId=""
        homePermissionMode="host-default"
        defaultWorkspace="/repo"
        defaultAgent="codex"
        onSelectAgent={vi.fn()}
        onSelectProject={vi.fn()}
        onChangeWorkspace={vi.fn()}
        onSelectPermissionMode={vi.fn()}
        onNewProject={vi.fn()}
        onSetDefaultAgent={onSetDefaultAgent}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: /^default$/i }));
    expect(onSetDefaultAgent).toHaveBeenCalledWith('');
  });
});
