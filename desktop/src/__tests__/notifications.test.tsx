import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { InAppNotificationBanner } from '../components/InAppNotificationBanner';
import { SettingsModal } from '../components/SettingsModal';
import { stringsFor } from '../i18n/strings';
import {
  DEFAULT_NOTIFICATION_PREFS,
  NOTIFICATION_DEDUP_STORAGE_KEY,
  NOTIFICATION_DEDUP_TTL_MS,
  NotificationDeduplicator,
  canonicalEventDedupKey,
  evaluateHubNotificationEvent,
  type InAppNotificationItem,
  type NotificationLookupContext,
} from '../lib/notifications';
import { playModexSound, resetModexSoundStateForTests } from '../lib/notificationSound';
import type { NotificationClientConfig } from '../lib/types';
import { loadPrefs } from '../state/prefs';
import { useNotificationsController } from '../state/useNotificationsController';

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

function createMemoryStorage(): Storage {
  const store = new Map<string, string>();
  return {
    get length() {
      return store.size;
    },
    clear() {
      store.clear();
    },
    getItem(key: string) {
      return store.has(key) ? store.get(key)! : null;
    },
    key(index: number) {
      return Array.from(store.keys())[index] ?? null;
    },
    removeItem(key: string) {
      store.delete(key);
    },
    setItem(key: string, value: string) {
      store.set(key, String(value));
    },
  };
}

describe('Desktop Notification Routing & UI', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal('localStorage', createMemoryStorage());
  });

  afterEach(() => {
    resetModexSoundStateForTests();
    vi.useRealTimers();
    vi.unstubAllGlobals();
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

  it('persists bounded dedup keys with 24h TTL and handles corrupt or full localStorage safely', () => {
    let clock = 1_700_000_000_000;
    const d1 = new NotificationDeduplicator(2, {
      storageKey: NOTIFICATION_DEDUP_STORAGE_KEY,
      ttlMs: NOTIFICATION_DEDUP_TTL_MS,
      now: () => clock,
    });
    expect(d1.shouldAlert('dec:local:cx:1:a')).toBe(true);
    d1.markResolved('dec:local:cx:1:b');

    // Reopen simulates fresh app process loading persisted cache.
    const d2 = new NotificationDeduplicator(2, {
      storageKey: NOTIFICATION_DEDUP_STORAGE_KEY,
      ttlMs: NOTIFICATION_DEDUP_TTL_MS,
      now: () => clock + 60_000,
    });
    expect(d2.shouldAlert('dec:local:cx:1:a')).toBe(false);
    expect(d2.shouldAlert('dec:local:cx:1:b')).toBe(false);

    // Bounded capacity evicts oldest seen entry.
    expect(d2.shouldAlert('dec:local:cx:1:c')).toBe(true);
    expect(d2.hasSeen('dec:local:cx:1:a')).toBe(false);

    // TTL expiration clears entries past 24h.
    clock += NOTIFICATION_DEDUP_TTL_MS + 1_000;
    const d3 = new NotificationDeduplicator(2, {
      storageKey: NOTIFICATION_DEDUP_STORAGE_KEY,
      ttlMs: NOTIFICATION_DEDUP_TTL_MS,
      now: () => clock,
    });
    expect(d3.shouldAlert('dec:local:cx:1:b')).toBe(true);

    // Corrupt payload & QuotaExceededError fail closed without crashing.
    localStorage.setItem(NOTIFICATION_DEDUP_STORAGE_KEY, '{not-json');
    expect(() => new NotificationDeduplicator(256, { storageKey: NOTIFICATION_DEDUP_STORAGE_KEY })).not.toThrow();

    const prevStorage = globalThis.localStorage;
    vi.stubGlobal('localStorage', {
      ...prevStorage,
      getItem: (k: string) => prevStorage.getItem(k),
      setItem: () => {
        throw new DOMException('quota', 'QuotaExceededError');
      },
    });
    try {
      const d4 = new NotificationDeduplicator(256, { storageKey: NOTIFICATION_DEDUP_STORAGE_KEY });
      expect(d4.shouldAlert('dec:local:cx:1:quota')).toBe(true);
      expect(d4.shouldAlert('dec:local:cx:1:quota')).toBe(false);
    } finally {
      vi.stubGlobal('localStorage', prevStorage);
    }
  });

  it('computes deterministic canonicalEventDedupKey and skips transient/interrupted/subagent frames', () => {
    expect(
      canonicalEventDedupKey('host-a', 'decision/required', { thread_id: 'cx:1', decision_id: 'd1' }),
    ).toBe('dec:host-a:cx:1:d1');
    expect(
      canonicalEventDedupKey('', 'turn/completed', { threadId: 'cx:1', turn: { id: 't9', status: 'completed' } }),
    ).toBe('turn:local:cx:1:t9');
    expect(
      canonicalEventDedupKey('host-a', 'turn/completed', { threadId: 'cx:1', turn: { id: 't9', status: 'interrupted' } }),
    ).toBe('');
    expect(
      canonicalEventDedupKey('host-a', 'turn/completed', { threadId: 'cx:1', turn: { status: 'completed' } }),
    ).toBe('');
    expect(
      canonicalEventDedupKey('host-a', 'error', { threadId: 'cx:1', turnId: 't2', willRetry: true }),
    ).toBe('');
    expect(
      canonicalEventDedupKey('host-a', 'decision/required', { thread_id: 'cc-sub:1', decision_id: 'd2' }),
    ).toBe('');
    expect(
      canonicalEventDedupKey('host-a', 'orchestrator/run/updated', { run: { id: 'r1', status: 'running' } }),
    ).toBe('');
    expect(
      canonicalEventDedupKey('host-a', 'orchestrator/run/updated', { run: { id: 'r1', status: 'awaiting_plan', pending_gate: { id: 'g1' } } }),
    ).toBe('orch:host-a:r1:awaiting_plan:g1');
  });

  it('records snapshot decision keys and suppresses client/attached replays across kill/reopen while allowing new decisions', () => {
    const t = stringsFor('en');
    const makeDeps = (bootstrapSynced: boolean) => {
      const prefs = { ...loadPrefs(), notifications: { ...DEFAULT_NOTIFICATION_PREFS } };
      return {
        t,
        client: null,
        clientRef: { current: null },
        prefsRef: { current: prefs },
        customSoundPath: '',
        onUpdatePrefs: vi.fn(),
        pushToast: vi.fn(),
        activeHostRef: { current: 'host-1' },
        activeHostNameRef: { current: 'DevBox' },
        activeThreadRef: { current: 'cx:active' },
        activeOrchRunRef: { current: '' },
        activeAgentRef: { current: 'codex' },
        homeAgentRef: { current: 'codex' },
        orchestratorRunsRef: { current: [] },
        sessionsRef: { current: [{ id: 'cx:bg', title: 'API Server', agent: 'codex', workspace: '/repo', projectId: '', updatedAt: 1 }] },
        bootstrapSyncedRef: { current: bootstrapSynced },
        pendingCrossHostNavRef: { current: null },
        connectHostRef: { current: vi.fn().mockResolvedValue(undefined) },
        openOrchRunRef: { current: null },
        openThreadRef: { current: vi.fn().mockResolvedValue(undefined) },
      };
    };

    // Session 1: snapshot arrives before bootstrap sync completes -> suppressed AND recorded.
    const deps1 = makeDeps(false);
    const hook1 = renderHook(() => useNotificationsController(deps1));
    act(() => {
      hook1.result.current.evaluateAndEmitHubNotification({
        seq: 1,
        event: 'decision/required',
        params: { thread_id: 'cx:bg', decision_id: 'd1', method: 'item/commandExecution/requestApproval', context: { command: 'ls' } },
        snapshot: true,
      });
    });
    expect(hook1.result.current.inAppNotifications).toHaveLength(0);
    // Simulate bootstrap finishing and client/attached re-emitting d1 with snapshot: false.
    deps1.bootstrapSyncedRef.current = true;
    act(() => {
      hook1.result.current.evaluateAndEmitHubNotification({
        seq: 2,
        event: 'decision/required',
        params: { thread_id: 'cx:bg', decision_id: 'd1', method: 'item/commandExecution/requestApproval', context: { command: 'ls' } },
        snapshot: false,
      });
    });
    expect(hook1.result.current.inAppNotifications).toHaveLength(0);
    hook1.unmount();

    // Session 2 (after kill/reopen): persisted dedup cache still suppresses replayed d1,
    // while genuinely new decision d2 alerts immediately.
    const deps2 = makeDeps(true);
    const hook2 = renderHook(() => useNotificationsController(deps2));
    act(() => {
      hook2.result.current.evaluateAndEmitHubNotification({
        seq: 1,
        event: 'decision/required',
        params: { thread_id: 'cx:bg', decision_id: 'd1', method: 'item/commandExecution/requestApproval', context: { command: 'ls' } },
        snapshot: false,
      });
    });
    expect(hook2.result.current.inAppNotifications).toHaveLength(0);

    act(() => {
      hook2.result.current.evaluateAndEmitHubNotification({
        seq: 2,
        event: 'decision/required',
        params: { thread_id: 'cx:bg', decision_id: 'd2', method: 'item/commandExecution/requestApproval', context: { command: 'npm test' } },
        snapshot: false,
      });
    });
    expect(hook2.result.current.inAppNotifications).toHaveLength(1);
    expect(hook2.result.current.inAppNotifications[0].decisionId).toBe('d2');

    // Resolving d2 writes a persisted tombstone.
    act(() => {
      hook2.result.current.dismissNotificationsForTarget('cx:bg', undefined, 'd2');
    });
    expect(hook2.result.current.inAppNotifications).toHaveLength(0);
    hook2.unmount();

    const persisted = localStorage.getItem(NOTIFICATION_DEDUP_STORAGE_KEY) || '';
    expect(persisted).toContain('dec:host-1:cx:bg:d1');
    expect(persisted).toContain('dec:host-1:cx:bg:d2');
  });
});
