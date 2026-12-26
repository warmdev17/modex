import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { InAppNotificationBanner } from '../components/InAppNotificationBanner';
import { SettingsModal } from '../components/SettingsModal';
import { stringsFor } from '../i18n/strings';
import {
  DEFAULT_NOTIFICATION_PREFS,
  NotificationDeduplicator,
  evaluateHubNotificationEvent,
  type InAppNotificationItem,
  type NotificationLookupContext,
} from '../lib/notifications';
import { playModexSound, resetModexSoundStateForTests } from '../lib/notificationSound';
import type { NotificationClientConfig } from '../lib/types';

function makeLookup(overrides: Partial<NotificationLookupContext> = {}): NotificationLookupContext {
  return {
    hostId: 'local',
    hostName: 'DevBox',
    activeThreadId: 'cx:active',
    activeOrchRunId: '',
    focused: true,
    lang: 'en',
    threadTitle: (tid) => (tid === 'cx:bg' ? 'Backend API' : 'Active Thread'),
    threadAgent: () => 'codex',
    orchRunForStep: (tid) => (tid === 'cl:step-1' ? { runId: 'run-42', title: 'Release v102', agent: 'claude' } : null),
    isOrchStep: (tid) => tid === 'cl:step-1',
    ...overrides,
  };
}

describe('Desktop Notification Routing & UI', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    resetModexSoundStateForTests();
    vi.useRealTimers();
    window.localStorage?.clear?.();
    window.sessionStorage?.clear?.();
  });

  it('enforces bounded NotificationDeduplicator cache and tombstone suppression', () => {
    const dedup = new NotificationDeduplicator(2);
    expect(dedup.shouldAlert('k1')).toBe(true);
    expect(dedup.shouldAlert('k1')).toBe(false);
    expect(dedup.shouldAlert('k2')).toBe(true);
    expect(dedup.shouldAlert('k3')).toBe(true);
    // k1 evicted once capacity (2) is exceeded.
    expect(dedup.shouldAlert('k1')).toBe(true);

    dedup.markResolved('dec:local:t1:d1');
    expect(dedup.shouldAlert('dec:local:t1:d1')).toBe(false);
  });

  it('routes events per Android parity: subagents quiet, orch decisions remapped, focus & EN/VI localization respected', () => {
    const dedup = new NotificationDeduplicator(256);
    const lookup = makeLookup();

    // Subagent and orch-step completions stay silent.
    expect(
      evaluateHubNotificationEvent(
        'turn/completed',
        { threadId: 'cc-sub:1', turn: { id: 't1', status: 'completed' } },
        lookup,
        DEFAULT_NOTIFICATION_PREFS,
        dedup,
      ),
    ).toBeNull();
    expect(
      evaluateHubNotificationEvent(
        'turn/completed',
        { threadId: 'cl:step-1', turn: { id: 't1', status: 'completed' } },
        lookup,
        DEFAULT_NOTIFICATION_PREFS,
        dedup,
      ),
    ).toBeNull();

    // Interrupted & willRetry stay silent.
    expect(
      evaluateHubNotificationEvent(
        'turn/completed',
        { threadId: 'cx:bg', turn: { id: 't2', status: 'interrupted' } },
        lookup,
        DEFAULT_NOTIFICATION_PREFS,
        dedup,
      ),
    ).toBeNull();
    expect(
      evaluateHubNotificationEvent(
        'error',
        { threadId: 'cx:bg', willRetry: true, message: 'retrying' },
        lookup,
        DEFAULT_NOTIFICATION_PREFS,
        dedup,
      ),
    ).toBeNull();

    // Active focused thread suppresses visual banners; when sound=false it returns null without burning dedup key.
    expect(
      evaluateHubNotificationEvent(
        'turn/completed',
        { threadId: 'cx:active', turn: { id: 't-act-silent', status: 'completed' } },
        lookup,
        { ...DEFAULT_NOTIFICATION_PREFS, sound: false },
        dedup,
      ),
    ).toBeNull();

    // Active focused thread with default sound=true skips in-app/OS banners and requests the soft in-chat chime.
    const sameChatChime = evaluateHubNotificationEvent(
      'turn/completed',
      { threadId: 'cx:active', turn: { id: 't-act', status: 'completed' } },
      lookup,
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(sameChatChime).not.toBeNull();
    expect(sameChatChime?.showInApp).toBe(false);
    expect(sameChatChime?.sendOS).toBe(false);
    expect(sameChatChime?.playInChatSound).toBe(true);
    expect(() => playModexSound('chime')).not.toThrow();
    expect(() => playModexSound('notify')).not.toThrow();

    // Background focused thread fires In-App only (WhenUnfocusedOnly skips OS popup).
    const bgEval = evaluateHubNotificationEvent(
      'turn/completed',
      {
        threadId: 'cx:bg',
        turn: { id: 't-bg', status: 'completed' },
        notification_context: { preview: 'PR checks passed' },
      },
      lookup,
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(bgEval).not.toBeNull();
    expect(bgEval?.showInApp).toBe(true);
    expect(bgEval?.sendOS).toBe(false);
    expect(bgEval?.playInChatSound).toBe(false);
    expect(bgEval?.heading).toBe('Codex finished');
    expect(bgEval?.body).toContain('PR checks passed');

    // Blurred window on active thread still suppresses redundant in-app banner while sending OS alert.
    const blurViLookup = makeLookup({ focused: false, lang: 'vi' });
    const activeUnfocused = evaluateHubNotificationEvent(
      'turn/completed',
      { threadId: 'cx:active', turn: { id: 't-act-blur', status: 'completed' } },
      blurViLookup,
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(activeUnfocused?.showInApp).toBe(false);
    expect(activeUnfocused?.sendOS).toBe(true);
    expect(activeUnfocused?.playInChatSound).toBe(false);
    expect(activeUnfocused?.heading).toBe('Codex đã chạy xong');

    const orchDecision = evaluateHubNotificationEvent(
      'decision/required',
      {
        decision_id: 'dec-42',
        thread_id: 'cl:step-1',
        is_orch_step: true,
        method: 'item/commandExecution/requestApproval',
        context: { command: 'cargo test' },
      },
      blurViLookup,
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(orchDecision).not.toBeNull();
    expect(orchDecision?.navOrchRunId).toBe('run-42');
    expect(orchDecision?.navThreadId).toBe('');
    expect(orchDecision?.heading).toBe('Claude Code cần duyệt');
    expect(orchDecision?.body).toContain('Release v102');

    // Actionable turn/completed (pending_plan) follows on_decision_required even when on_turn_completed=false.
    const actionTurn = evaluateHubNotificationEvent(
      'turn/completed',
      {
        threadId: 'cx:bg',
        turn: { id: 't-plan', status: 'completed' },
        notification_context: { preview: '\x1b[32mApprove release plan\x1b[0m', pending_plan: { turn_id: 't-plan', item_id: 'p1' } },
      },
      makeLookup({ focused: false }),
      { ...DEFAULT_NOTIFICATION_PREFS, on_turn_completed: false, on_decision_required: true },
      dedup,
    );
    expect(actionTurn).not.toBeNull();
    expect(actionTurn?.actionRequired).toBe(true);
    expect(actionTurn?.bannerKind).toBe('decision_required');
    expect(actionTurn?.dedupKey).toMatch(/^turn:/);
    expect(actionTurn?.body).toContain('Approve release plan');
    expect(actionTurn?.body).not.toContain('[32m');
  });

  it('renders max 3 clickable banners, pauses auto-dismiss on hover, and stops propagation on dismiss X', () => {
    const t = stringsFor('en');
    const onOpen = vi.fn();
    const onDismiss = vi.fn();
    const items: InAppNotificationItem[] = [
      {
        id: 1,
        hostId: 'local',
        hostName: 'DevBox',
        threadId: 'cx:1',
        navThreadId: 'cx:1',
        navOrchRunId: '',
        decisionId: 'd1',
        decisionKind: 'approval',
        turnId: '',
        agent: 'codex',
        kind: 'decision_required',
        heading: 'Codex needs approval',
        body: 'DevBox · API\ngit push',
        createdAtMs: 1000,
      },
      {
        id: 2,
        hostId: 'local',
        hostName: 'DevBox',
        threadId: 'cl:2',
        navThreadId: 'cl:2',
        navOrchRunId: '',
        decisionId: '',
        decisionKind: '',
        turnId: 't2',
        agent: 'claude',
        kind: 'turn_completed',
        heading: 'Claude Code finished',
        body: 'Done',
        createdAtMs: 900,
      },
      {
        id: 3,
        hostId: 'local',
        hostName: 'DevBox',
        threadId: 'agy:3',
        navThreadId: 'agy:3',
        navOrchRunId: '',
        decisionId: '',
        decisionKind: '',
        turnId: 't3',
        agent: 'antigravity',
        kind: 'turn_failed',
        heading: 'Antigravity turn failed',
        body: 'Lint error',
        createdAtMs: 800,
      },
      {
        id: 4,
        hostId: 'local',
        hostName: 'DevBox',
        threadId: 'oc:4',
        navThreadId: 'oc:4',
        navOrchRunId: '',
        decisionId: '',
        decisionKind: '',
        turnId: 't4',
        agent: 'opencode',
        kind: 'turn_completed',
        heading: 'OpenCode finished',
        body: 'Overflow 4th item',
        createdAtMs: 700,
      },
    ];

    render(<InAppNotificationBanner t={t} items={items} onOpen={onOpen} onDismiss={onDismiss} />);

    // Max 3 rendered at once.
    expect(screen.getByText('Codex needs approval')).toBeTruthy();
    expect(screen.getByText('Claude Code finished')).toBeTruthy();
    expect(screen.getByText('Antigravity turn failed')).toBeTruthy();
    expect(screen.queryByText('OpenCode finished')).toBeNull();

    // Hovering first banner pauses its 8000ms auto-dismiss while 5000ms turn banners dismiss.
    const decCard = screen.getByRole('status', { name: 'Codex needs approval' });
    fireEvent.mouseEnter(decCard);
    act(() => {
      vi.advanceTimersByTime(5100);
    });
    expect(onDismiss).toHaveBeenCalledWith(2);
    expect(onDismiss).toHaveBeenCalledWith(3);
    expect(onDismiss).not.toHaveBeenCalledWith(1);

    // Unhover -> 8000ms auto-dismiss resumes.
    fireEvent.mouseLeave(decCard);
    act(() => {
      vi.advanceTimersByTime(8000);
    });
    expect(onDismiss).toHaveBeenCalledWith(1);

    // Click dismiss X does not fire onOpen; click banner body fires onOpen.
    onDismiss.mockClear();
    const closeBtns = screen.getAllByLabelText(t.dismissNotification);
    fireEvent.click(closeBtns[0]);
    expect(onDismiss).toHaveBeenCalledWith(1);
    expect(onOpen).not.toHaveBeenCalled();

    fireEvent.click(decCard);
    expect(onOpen).toHaveBeenCalledWith(items[0]);
  });

  it('allows toggling all 7 shared notification settings and firing test alert in SettingsModal', () => {
    const t = stringsFor('en');
    const onChangeNotifications = vi.fn();
    const onSendTestNotification = vi.fn();
    const prefs: NotificationClientConfig = { ...DEFAULT_NOTIFICATION_PREFS };

    render(
      <SettingsModal
        t={t}
        open={true}
        initialTab="notifications"
        client={null}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        notifications={prefs}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onChangeNotifications={onChangeNotifications}
        onSendTestNotification={onSendTestNotification}
        onClose={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(DEFAULT_NOTIFICATION_PREFS.sound).toBe(true);
    const soundSwitch = screen.getByRole('switch', { name: t.notifSound });
    expect(soundSwitch.getAttribute('aria-checked')).toBe('true');
    fireEvent.click(soundSwitch);
    expect(onChangeNotifications).toHaveBeenCalledWith({ ...prefs, sound: false });

    const testBtn = screen.getByRole('button', { name: t.notifSendTest });
    fireEvent.click(testBtn);
    expect(onSendTestNotification).toHaveBeenCalledTimes(1);
    expect(screen.getByText(t.notifCustomSoundDefault)).toBeTruthy();
    expect(screen.queryByRole('button', { name: t.notifResetSound })).toBeNull();
  });

  it('displays custom sound filename, previews, and clears custom_sound_path on Reset', () => {
    const t = stringsFor('en');
    const onChangeNotifications = vi.fn();
    const onPreviewNotificationSound = vi.fn();
    const prefs: NotificationClientConfig = {
      ...DEFAULT_NOTIFICATION_PREFS,
      custom_sound_path: '/home/tester/Music/notfication/noti.wav',
    };

    render(
      <SettingsModal
        t={t}
        open={true}
        initialTab="notifications"
        client={null}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        notifications={prefs}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onChangeNotifications={onChangeNotifications}
        onPreviewNotificationSound={onPreviewNotificationSound}
        onClose={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(screen.getByText('noti.wav')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.notifPreviewSound }));
    expect(onPreviewNotificationSound).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: t.notifResetSound }));
    expect(onChangeNotifications).toHaveBeenCalledWith({ ...prefs, custom_sound_path: '' });
  });
});
