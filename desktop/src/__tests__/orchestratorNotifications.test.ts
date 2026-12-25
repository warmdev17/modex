import { describe, expect, it } from 'vitest';
import {
  DEFAULT_NOTIFICATION_PREFS,
  NotificationDeduplicator,
  evaluateHubNotificationEvent,
  type NotificationLookupContext,
} from '../lib/notifications';

function makeLookup(
  statuses: Map<string, string>,
  overrides: Partial<NotificationLookupContext> = {},
): NotificationLookupContext {
  return {
    hostId: 'local',
    hostName: 'DevBox',
    activeThreadId: '',
    activeOrchRunId: '',
    focused: true,
    lang: 'en',
    threadTitle: () => '',
    threadAgent: () => 'codex',
    orchRunForStep: () => null,
    isOrchStep: () => false,
    previousOrchRunStatus: (runId) => statuses.get(runId),
    ...overrides,
  };
}

describe('Orchestrator run transition notifications', () => {
  it('alerts on gate approval, completion, and failure transitions while suppressing duplicates and terminal snapshots', () => {
    const dedup = new NotificationDeduplicator(64);
    const statuses = new Map<string, string>([['run-1', 'running']]);

    // 1. Transition running -> awaiting_plan_approval triggers critical decision_required alert.
    const gate = evaluateHubNotificationEvent(
      'orchestrator/run/updated',
      { id: 'run-1', status: 'awaiting_plan_approval', title: 'Ship Batch 2', pendingGate: { id: 'g1' } },
      makeLookup(statuses),
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(gate).not.toBeNull();
    expect(gate?.kind).toBe('decision_required');
    expect(gate?.urgency).toBe('critical');
    expect(gate?.navOrchRunId).toBe('run-1');
    expect(gate?.navThreadId).toBe('');
    expect(gate?.heading).toBe('Orchestrator needs approval');

    // Duplicate event for same gate suppressed by dedup.
    expect(
      evaluateHubNotificationEvent(
        'orchestrator/run/updated',
        { id: 'run-1', status: 'awaiting_plan_approval', title: 'Ship Batch 2', pendingGate: { id: 'g1' } },
        makeLookup(statuses),
        DEFAULT_NOTIFICATION_PREFS,
        dedup,
      ),
    ).toBeNull();

    // 2. Unseen run arriving already completed is suppressed.
    expect(
      evaluateHubNotificationEvent(
        'orchestrator/run/updated',
        { id: 'run-old', status: 'completed', title: 'Old Run' },
        makeLookup(statuses),
        DEFAULT_NOTIFICATION_PREFS,
        dedup,
      ),
    ).toBeNull();

    // 3. Running -> completed alerts normally.
    statuses.set('run-1', 'running');
    const done = evaluateHubNotificationEvent(
      'orchestrator/run/updated',
      { id: 'run-1', status: 'completed', title: 'Ship Batch 2' },
      makeLookup(statuses, { lang: 'vi' }),
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(done?.kind).toBe('turn_completed');
    expect(done?.heading).toBe('Orchestrator đã chạy xong');

    // 4. Running -> failed alerts critically with error detail.
    statuses.set('run-2', 'running');
    const failed = evaluateHubNotificationEvent(
      'orchestrator/run/updated',
      { id: 'run-2', status: 'failed', title: 'Deploy', error: 'ssh timeout' },
      makeLookup(statuses),
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(failed?.kind).toBe('turn_failed');
    expect(failed?.urgency).toBe('critical');
    expect(failed?.body).toContain('ssh timeout');

    // 5. Focused active orchestrator run suppresses visual banners; returns null when sound=false, chime-only when sound=true.
    statuses.set('run-3', 'running');
    expect(
      evaluateHubNotificationEvent(
        'orchestrator/run/updated',
        { id: 'run-3', status: 'awaiting_deploy_approval', title: 'Prod Deploy' },
        makeLookup(statuses, { activeOrchRunId: 'run-3', focused: true }),
        { ...DEFAULT_NOTIFICATION_PREFS, sound: false },
        dedup,
      ),
    ).toBeNull();
    const activeRunChime = evaluateHubNotificationEvent(
      'orchestrator/run/updated',
      { id: 'run-3', status: 'awaiting_deploy_approval', title: 'Prod Deploy' },
      makeLookup(statuses, { activeOrchRunId: 'run-3', focused: true }),
      DEFAULT_NOTIFICATION_PREFS,
      dedup,
    );
    expect(activeRunChime).not.toBeNull();
    expect(activeRunChime?.showInApp).toBe(false);
    expect(activeRunChime?.sendOS).toBe(false);
    expect(activeRunChime?.playInChatSound).toBe(true);
  });
});
