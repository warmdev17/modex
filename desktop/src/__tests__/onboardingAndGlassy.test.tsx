import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AppOverlays } from '../components/AppOverlays';
import {
  MAX_USER_GOALS,
  OnboardingModal,
  USER_GOAL_MAX_CHARS,
  normalizeUserGoals,
} from '../components/OnboardingModal';
import onboardingModalSource from '../components/OnboardingModal.tsx?raw';
import { SettingsModal } from '../components/SettingsModal';
import { AppearanceTab } from '../components/settings/AppearanceTab';
import { onboardingStringsFor } from '../i18n/onboardingStrings';
import { settingsStringsFor } from '../i18n/settingsStrings';
import { stringsFor } from '../i18n/strings';
import { DEFAULT_NOTIFICATION_PREFS } from '../lib/notifications';
import { defaultDesktopPrefsSlice, type PersistedPrefs } from '../state/prefs';
import type { useModexStore } from '../state/useModexStore';

function makePrefs(overrides: Record<string, unknown> = {}): PersistedPrefs {
  return {
    ...defaultDesktopPrefsSlice(),
    themeMode: 'dark',
    darkThemeId: 'catppuccin-mocha',
    lightThemeId: 'catppuccin-latte',
    accentId: 'theme',
    lang: 'en',
    detail: 'vibe',
    defaultAgent: '',
    defaultModels: {},
    notifications: { ...DEFAULT_NOTIFICATION_PREFS },
    uiStyle: 'glassy',
    enhancedEffects: true,
    onboardingCompleted: false,
    userGoals: [],
    ...overrides,
  } as PersistedPrefs;
}

function makeStoreStub(prefs: PersistedPrefs, overrides: Record<string, unknown> = {}) {
  return {
    t: stringsFor(prefs.lang),
    prefs,
    setPrefs: vi.fn(),
    agents: [
      { id: 'codex', label: 'Codex', ready: true, capabilities: [] },
      { id: 'claude', label: 'Claude Code', ready: false, capabilities: [] },
    ],
    snippets: [],
    sessions: [],
    orchestratorRuns: [],
    orchestratorSupported: false,
    unreadThreadIds: new Set<string>(),
    inAppNotifications: [],
    dismissInAppNotification: vi.fn(),
    openInAppNotification: vi.fn(),
    takeoverPrompt: null,
    takeoverThread: vi.fn(),
    toasts: [],
    dismissToast: vi.fn(),
    pushToast: vi.fn(),
    setDraftText: vi.fn(),
    ...overrides,
  } as unknown as ReturnType<typeof useModexStore>;
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('OnboardingModal, AppOverlays gating, and AppearanceTab glassy controls', () => {
  it('opens onboarding in AppOverlays only when onboardingCompleted === false (never on legacy undefined)', async () => {
    const freshPrefs = makePrefs({ onboardingCompleted: false });
    const freshStore = makeStoreStub(freshPrefs);
    const { rerender } = render(
      <AppOverlays
        store={freshStore}
        paletteOpen={false}
        setPaletteOpen={vi.fn()}
        promptJumpOpen={false}
        setPromptJumpOpen={vi.fn()}
        projectModalOpen={false}
        setProjectModalOpen={vi.fn()}
        orchModalOpen={false}
        setOrchModalOpen={vi.fn()}
        settingsOpen={false}
        setSettingsOpen={vi.fn()}
        settingsTab="appearance"
        openSettingsModal={vi.fn()}
        effectiveRepoWorkspace=""
        incomingPairUri=""
        onConsumeIncomingPairUri={vi.fn()}
        onCloudHostConnected={vi.fn()}
        onCloudStateChanged={vi.fn()}
        desktopUpdate={null}
        onDesktopUpdateChecked={vi.fn()}
        previewSupported={false}
        onTogglePreview={vi.fn()}
        onToggleTerminal={vi.fn()}
        cycleModeListLength={0}
        onCycleMode={vi.fn()}
        onLoadOlder={vi.fn()}
        onSelectPromptJump={vi.fn()}
        takeoverConfirmOpen={false}
        setTakeoverConfirmOpen={vi.fn()}
        takeoverBusy={false}
        setTakeoverBusy={vi.fn()}
      />,
    );

    const dialog = await screen.findByRole('dialog', { name: stringsFor('en').onboardDialogLabel });
    expect(dialog.getAttribute('aria-modal')).toBe('true');

    // Legacy mock prefs where onboardingCompleted is omitted (undefined) MUST stay unblocked.
    const legacyPrefs = { ...freshPrefs } as Record<string, unknown>;
    delete legacyPrefs.onboardingCompleted;
    rerender(
      <AppOverlays
        store={makeStoreStub(legacyPrefs as unknown as PersistedPrefs)}
        paletteOpen={false}
        setPaletteOpen={vi.fn()}
        promptJumpOpen={false}
        setPromptJumpOpen={vi.fn()}
        projectModalOpen={false}
        setProjectModalOpen={vi.fn()}
        orchModalOpen={false}
        setOrchModalOpen={vi.fn()}
        settingsOpen={false}
        setSettingsOpen={vi.fn()}
        settingsTab="appearance"
        openSettingsModal={vi.fn()}
        effectiveRepoWorkspace=""
        incomingPairUri=""
        onConsumeIncomingPairUri={vi.fn()}
        onCloudHostConnected={vi.fn()}
        onCloudStateChanged={vi.fn()}
        desktopUpdate={null}
        onDesktopUpdateChecked={vi.fn()}
        previewSupported={false}
        onTogglePreview={vi.fn()}
        onToggleTerminal={vi.fn()}
        cycleModeListLength={0}
        onCycleMode={vi.fn()}
        onLoadOlder={vi.fn()}
        onSelectPromptJump={vi.fn()}
        takeoverConfirmOpen={false}
        setTakeoverConfirmOpen={vi.fn()}
        takeoverBusy={false}
        setTakeoverBusy={vi.fn()}
      />,
    );

    expect(screen.queryByRole('dialog', { name: stringsFor('en').onboardDialogLabel })).toBeNull();

    // Replay mode opens even when onboardingCompleted is true.
    rerender(
      <AppOverlays
        store={makeStoreStub(makePrefs({ onboardingCompleted: true }))}
        paletteOpen={false}
        setPaletteOpen={vi.fn()}
        promptJumpOpen={false}
        setPromptJumpOpen={vi.fn()}
        projectModalOpen={false}
        setProjectModalOpen={vi.fn()}
        orchModalOpen={false}
        setOrchModalOpen={vi.fn()}
        settingsOpen={false}
        setSettingsOpen={vi.fn()}
        settingsTab="appearance"
        openSettingsModal={vi.fn()}
        effectiveRepoWorkspace=""
        incomingPairUri=""
        onConsumeIncomingPairUri={vi.fn()}
        onCloudHostConnected={vi.fn()}
        onCloudStateChanged={vi.fn()}
        desktopUpdate={null}
        onDesktopUpdateChecked={vi.fn()}
        previewSupported={false}
        onTogglePreview={vi.fn()}
        onToggleTerminal={vi.fn()}
        cycleModeListLength={0}
        onCycleMode={vi.fn()}
        onLoadOlder={vi.fn()}
        onSelectPromptJump={vi.fn()}
        takeoverConfirmOpen={false}
        setTakeoverConfirmOpen={vi.fn()}
        takeoverBusy={false}
        setTakeoverBusy={vi.fn()}
        replayOnboarding
      />,
    );

    expect(await screen.findByRole('dialog', { name: stringsFor('en').onboardDialogLabel })).toBeTruthy();
  });

  it('normalizes userGoals via shared prefs rules (trim, exact dedupe, 64 code points, cap 12)', () => {
    const longGoal = `  ${'a'.repeat(80)}  `;
    const emojiGoal = '🚀'.repeat(USER_GOAL_MAX_CHARS + 6);
    const list = [
      'Ship features',
      'Ship features',
      '   ',
      longGoal,
      emojiGoal,
      ...Array.from({ length: 15 }, (_, idx) => `Goal ${idx + 1}`),
    ];
    const normalized = normalizeUserGoals(list);
    expect(normalized.length).toBe(MAX_USER_GOALS);
    expect(normalized[0]).toBe('Ship features');
    expect(normalized[1].length).toBe(USER_GOAL_MAX_CHARS);
    expect(Array.from(normalized[2]).length).toBe(USER_GOAL_MAX_CHARS);
    expect(normalized[2]).toBe('🚀'.repeat(USER_GOAL_MAX_CHARS));
    expect(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])/.test(normalized[2])).toBe(false);
    expect(normalizeUserGoals(['Ship features', 'ship features'])).toEqual([
      'Ship features',
      'ship features',
    ]);
  });

  it('supports adding, removing, and capping goals on step 1, live style preview on step 2, and completing on step 3', () => {
    const t = stringsFor('en');
    const ot = onboardingStringsFor('en');
    const onComplete = vi.fn();
    const onSkip = vi.fn();
    const onUseStarterPrompt = vi.fn();
    const onToast = vi.fn();

    function StatefulHarness() {
      const [prefs, setPrefs] = useState<PersistedPrefs>(() => makePrefs({ onboardingCompleted: false }));
      return (
        <OnboardingModal
          t={t}
          open
          prefs={prefs}
          agents={[
            { id: 'codex', label: 'Codex', ready: true, capabilities: [] },
            { id: 'claude', label: 'Claude Code', ready: false, capabilities: [] },
          ]}
          snippets={[]}
          onUpdatePrefs={setPrefs}
          onUseStarterPrompt={onUseStarterPrompt}
          onComplete={onComplete}
          onSkip={onSkip}
          onToast={onToast}
        />
      );
    }

    render(<StatefulHarness />);

    // Select a preset goal
    const prChip = screen.getByRole('button', { name: ot.onboardGoalReview });
    fireEvent.click(prChip);
    expect(prChip.getAttribute('aria-pressed')).toBe('true');

    // Add custom goal via Enter, then remove it
    const input = screen.getByPlaceholderText(ot.onboardCustomGoalPlaceholder) as HTMLInputElement;
    fireEvent.change(input, { target: { value: '  Migrate Rust crate  ' } });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(screen.getByText('Migrate Rust crate')).toBeTruthy();
    expect(input.value).toBe('');

    fireEvent.click(screen.getByRole('button', { name: ot.onboardRemoveGoal.replace('{goal}', 'Migrate Rust crate') }));
    expect(screen.queryByText('Migrate Rust crate')).toBeNull();

    // Fill up to MAX_USER_GOALS and verify Add button disables at cap
    for (let i = 0; i < MAX_USER_GOALS - 1; i++) {
      fireEvent.change(input, { target: { value: `Custom ${i + 1}` } });
      fireEvent.click(screen.getByRole('button', { name: ot.onboardAddGoal }));
    }
    expect(screen.getByText(`${MAX_USER_GOALS} / ${MAX_USER_GOALS}`)).toBeTruthy();
    fireEvent.change(input, { target: { value: 'Overflow goal' } });
    expect((screen.getByRole('button', { name: ot.onboardAddGoal }) as HTMLButtonElement).disabled).toBe(true);

    // Step 2: Look & Feel live preview switches Glassy -> Basic, Backdrop intensity, custom accent hex, and Enhanced effects ON -> OFF
    const st = settingsStringsFor('en');
    fireEvent.click(screen.getByRole('button', { name: ot.onboardNext }));
    const preview = screen.getByTestId('onboarding-live-preview');
    expect(preview.getAttribute('data-preview-style')).toBe('glassy');
    expect(preview.getAttribute('data-preview-backdrop')).toBe('vivid');
    expect(preview.getAttribute('data-preview-effects')).toBe('on');
    expect(preview.style.backgroundImage).toContain('radial-gradient');

    // Backdrop intensity segmented control visible in Glassy mode
    const backdropGroup = screen.getByRole('group', { name: st.backdropIntensityLabel });
    expect(backdropGroup).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: st.backdropIntensitySubtle }));
    expect(screen.getByRole('button', { name: st.backdropIntensitySubtle }).getAttribute('aria-pressed')).toBe('true');
    expect(preview.getAttribute('data-preview-backdrop')).toBe('subtle');
    fireEvent.click(screen.getByRole('button', { name: st.backdropIntensityOff }));
    expect(preview.getAttribute('data-preview-backdrop')).toBe('off');
    expect(preview.style.backgroundImage).not.toContain('radial-gradient');
    fireEvent.click(screen.getByRole('button', { name: st.backdropIntensityVivid }));
    expect(preview.getAttribute('data-preview-backdrop')).toBe('vivid');
    expect(preview.style.backgroundImage).toContain('radial-gradient');

    // Custom #RRGGBB accent input validates & applies
    const hexInput = screen.getByLabelText(st.customAccentLabel) as HTMLInputElement;
    fireEvent.change(hexInput, { target: { value: 'zzzzzz' } });
    expect(hexInput.getAttribute('aria-invalid')).toBe('true');
    fireEvent.change(hexInput, { target: { value: '#38BDF8' } });
    expect(hexInput.getAttribute('aria-invalid')).toBeNull();

    // Switching to Basic hides Backdrop intensity and removes aurora
    fireEvent.click(screen.getByRole('button', { name: t.uiStyleBasic }));
    expect(preview.getAttribute('data-preview-style')).toBe('basic');
    expect(preview.getAttribute('data-preview-backdrop')).toBe('off');
    expect(screen.queryByRole('group', { name: st.backdropIntensityLabel })).toBeNull();
    expect(preview.style.backgroundImage).not.toContain('radial-gradient');

    const effectsSwitch = screen.getByRole('switch', { name: t.enhancedEffectsLabel });
    fireEvent.click(effectsSwitch);
    expect(preview.getAttribute('data-preview-effects')).toBe('off');

    // Step 3: Ready to connect — Zero-Trust note, ready badge for Codex, starter prompts
    fireEvent.click(screen.getByRole('button', { name: ot.onboardNext }));
    expect(screen.getByText(ot.onboardZeroTrustTitle)).toBeTruthy();
    expect(screen.getByText(ot.onboardAgentReadyBadge)).toBeTruthy();
    expect(screen.getByText(ot.onboardStarterReviewTitle)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: ot.onboardGetStarted }));
    expect(onComplete).toHaveBeenCalledTimes(1);
    const savedGoals = onComplete.mock.calls[0][0] as string[];
    expect(savedGoals.length).toBe(MAX_USER_GOALS);
    expect(savedGoals[0]).toBe(ot.onboardGoalReview);
  }, 15_000);

  it('shows Skip on every step and closes via Skip or Escape without blocking', () => {
    const t = stringsFor('en');
    const ot = onboardingStringsFor('en');
    const onSkip = vi.fn();
    render(
      <OnboardingModal
        t={t}
        open
        prefs={makePrefs({ onboardingCompleted: false })}
        onUpdatePrefs={vi.fn()}
        onComplete={vi.fn()}
        onSkip={onSkip}
      />,
    );

    // Step 1 Skip
    fireEvent.click(screen.getByRole('button', { name: ot.onboardSkip }));
    expect(onSkip).toHaveBeenCalledTimes(1);

    // Step 2 Skip
    fireEvent.click(screen.getByRole('button', { name: ot.onboardNext }));
    fireEvent.click(screen.getByRole('button', { name: ot.onboardSkip }));
    expect(onSkip).toHaveBeenCalledTimes(2);

    // Step 3 Skip + Escape
    fireEvent.click(screen.getByRole('button', { name: ot.onboardNext }));
    fireEvent.click(screen.getByRole('button', { name: ot.onboardSkip }));
    expect(onSkip).toHaveBeenCalledTimes(3);

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onSkip).toHaveBeenCalledTimes(4);
  });

  it('renders user saved snippets on Step 3 and wires Try in composer', async () => {
    const t = stringsFor('en');
    const ot = onboardingStringsFor('en');
    const onUseStarterPrompt = vi.fn();
    const onComplete = vi.fn();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    render(
      <OnboardingModal
        t={t}
        open
        prefs={makePrefs({ onboardingCompleted: false, userGoals: [ot.onboardGoalCoding] })}
        snippets={[
          {
            name: 'triage',
            title: 'Triage CI failure',
            body: 'Inspect the failing CI job and propose a minimal patch.',
            tags: ['ci'],
            updated_at: '2026-12-26T00:00:00Z',
          },
        ]}
        onUpdatePrefs={vi.fn()}
        onUseStarterPrompt={onUseStarterPrompt}
        onComplete={onComplete}
        onSkip={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: ot.onboardNext }));
    fireEvent.click(screen.getByRole('button', { name: ot.onboardNext }));
    expect(screen.getByText('Triage CI failure')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: ot.onboardCopyPrompt }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('Inspect the failing CI job and propose a minimal patch.'));

    fireEvent.click(screen.getByRole('button', { name: ot.onboardUsePrompt }));
    expect(onUseStarterPrompt).toHaveBeenCalledWith('Inspect the failing CI job and propose a minimal patch.');
    expect(onComplete).toHaveBeenCalledWith([ot.onboardGoalCoding]);
  });

  it('renders AppearanceTab UI style, enhanced effects, and replay controls in EN and VI and triggers callbacks', () => {
    const en = stringsFor('en');
    const viDict = stringsFor('vi');
    const onChangeUiStyle = vi.fn();
    const onChangeEnhancedEffects = vi.fn();
    const onReplayOnboarding = vi.fn();

    const { rerender } = render(
      <AppearanceTab
        t={en}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        uiStyle="glassy"
        enhancedEffects
        hasResetDesktopConfig={false}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onChangeUiStyle={onChangeUiStyle}
        onChangeEnhancedEffects={onChangeEnhancedEffects}
        onReplayOnboarding={onReplayOnboarding}
        onRequestResetDesktop={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: en.uiStyleBasic }));
    expect(onChangeUiStyle).toHaveBeenCalledWith('basic');

    fireEvent.click(screen.getByRole('switch', { name: en.enhancedEffectsLabel }));
    expect(onChangeEnhancedEffects).toHaveBeenCalledWith(false);

    fireEvent.click(screen.getByRole('button', { name: en.replayOnboardingBtn }));
    expect(onReplayOnboarding).toHaveBeenCalledTimes(1);

    // Vietnamese copy check
    rerender(
      <AppearanceTab
        t={viDict}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="vi"
        uiStyle="basic"
        enhancedEffects={false}
        hasResetDesktopConfig={false}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onChangeUiStyle={onChangeUiStyle}
        onChangeEnhancedEffects={onChangeEnhancedEffects}
        onReplayOnboarding={onReplayOnboarding}
        onRequestResetDesktop={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(screen.getByRole('button', { name: viDict.uiStyleGlassy })).toBeTruthy();
    expect(screen.getByRole('button', { name: viDict.uiStyleBasic }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('switch', { name: viDict.enhancedEffectsLabel }).getAttribute('aria-checked')).toBe('false');
    expect(screen.getByRole('button', { name: viDict.replayOnboardingBtn })).toBeTruthy();
  });

  it('closes SettingsModal when triggering replay onboarding from AppearanceTab', () => {
    const t = stringsFor('en');
    const onClose = vi.fn();
    const onReplayOnboarding = vi.fn();

    render(
      <SettingsModal
        t={t}
        open
        initialTab="appearance"
        client={null}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        prefs={makePrefs({ onboardingCompleted: true })}
        onUpdatePrefs={vi.fn()}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onReplayOnboarding={onReplayOnboarding}
        onClose={onClose}
        onToast={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: t.replayOnboardingBtn }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onReplayOnboarding).toHaveBeenCalledTimes(1);
  });

  it('pairs WebkitBackdropFilter with backdropFilter on all 3 preview surfaces and keeps glassy notif hover translucent', async () => {
    const blurCount = (onboardingModalSource.match(/backdropFilter:\s*previewBlur/g) ?? []).length;
    const webkitBlurCount = (onboardingModalSource.match(/WebkitBackdropFilter:\s*previewBlur/g) ?? []).length;
    expect(blurCount).toBe(3);
    expect(webkitBlurCount).toBe(3);

    const fsSpec = 'node:fs';
    const fsMod = (await import(/* @vite-ignore */ fsSpec)) as {
      readFileSync: (path: URL, encoding: 'utf8') => string;
    };
    const relCssPath = '../styles/glassy.css';
    const glassyCss = fsMod.readFileSync(new URL(relCssPath, import.meta.url), 'utf8');
    const hoverRule = glassyCss.match(/:root\[data-ui-style='glassy'\]\s*\.mx-notif-banner:hover\s*\{[^}]*\}/)?.[0] ?? '';
    expect(hoverRule).toContain('color-mix(');
    expect(hoverRule).toContain('--mx-glass-notif-bg');
    expect(hoverRule).not.toContain('--mx-notif-hover');
  });
});
