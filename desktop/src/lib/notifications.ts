import { isSubagentEvent, sanitizeSingleLine } from './parsers';
import type { Lang } from '../i18n/strings';
import type { NotificationClientConfig } from './types';

export type NotificationKind = 'turn_completed' | 'turn_failed' | 'decision_required';

export interface NotificationClickPayload {
  thread_id?: string;
  orch_run_id?: string;
  host_id?: string;
  decision_id?: string;
}

export interface InAppNotificationItem {
  id: number;
  hostId: string;
  hostName: string;
  threadId: string;
  navThreadId: string;
  navOrchRunId: string;
  decisionId: string;
  decisionKind: 'approval' | 'question' | '';
  turnId: string;
  agent: string;
  kind: NotificationKind;
  heading: string;
  body: string;
  isTest?: boolean;
  createdAtMs: number;
}

export interface NotificationContextMeta {
  workspace: string;
  replySupported: boolean;
  preview: string;
  pendingPlan?: { turnId: string; itemId: string };
  queuedItemId: string;
  queuedQuestionsCount: number;
}

export interface NotificationLookupContext {
  hostId: string;
  hostName: string;
  activeThreadId: string;
  activeOrchRunId: string;
  focused: boolean;
  lang: Lang;
  threadTitle: (tid: string) => string;
  threadAgent: (tid: string) => string;
  orchRunForStep: (tid: string) => { runId: string; title: string; agent?: string } | null;
  isOrchStep: (tid: string) => boolean;
  previousOrchRunStatus?: (runId: string) => string | undefined;
}

export interface NotificationEvaluation {
  kind: NotificationKind;
  bannerKind: NotificationKind;
  actionRequired: boolean;
  decisionKind: 'approval' | 'question' | '';
  decisionId: string;
  threadId: string;
  turnId: string;
  navThreadId: string;
  navOrchRunId: string;
  agent: string;
  heading: string;
  body: string;
  tag: string;
  urgency: 'normal' | 'critical';
  dedupKey: string;
  showInApp: boolean;
  sendOS: boolean;
  playInChatSound: boolean;
}

export const DEFAULT_NOTIFICATION_PREFS: NotificationClientConfig = {
  in_app: true,
  os: true,
  on_turn_completed: true,
  on_turn_failed: true,
  on_decision_required: true,
  sound: true,
  when_unfocused_only: true,
};

export function normalizeNotificationPrefs(raw?: Partial<NotificationClientConfig> | null): NotificationClientConfig {
  const n = raw && typeof raw === 'object' ? raw : {};
  const customSoundPath = typeof n.custom_sound_path === 'string' ? n.custom_sound_path.trim() : '';
  const out: NotificationClientConfig = {
    in_app: typeof n.in_app === 'boolean' ? n.in_app : DEFAULT_NOTIFICATION_PREFS.in_app,
    os: typeof n.os === 'boolean' ? n.os : DEFAULT_NOTIFICATION_PREFS.os,
    on_turn_completed:
      typeof n.on_turn_completed === 'boolean' ? n.on_turn_completed : DEFAULT_NOTIFICATION_PREFS.on_turn_completed,
    on_turn_failed:
      typeof n.on_turn_failed === 'boolean' ? n.on_turn_failed : DEFAULT_NOTIFICATION_PREFS.on_turn_failed,
    on_decision_required:
      typeof n.on_decision_required === 'boolean' ? n.on_decision_required : DEFAULT_NOTIFICATION_PREFS.on_decision_required,
    sound: typeof n.sound === 'boolean' ? n.sound : DEFAULT_NOTIFICATION_PREFS.sound,
    when_unfocused_only:
      typeof n.when_unfocused_only === 'boolean' ? n.when_unfocused_only : DEFAULT_NOTIFICATION_PREFS.when_unfocused_only,
  };
  if (customSoundPath) {
    out.custom_sound_path = customSoundPath;
  }
  return out;
}

export function inAppBannerAutoDismissMs(kind: NotificationKind): number {
  return kind === 'decision_required' ? 8_000 : 5_000;
}

const ANSI_CSI_RE = /\x1b\[[0-9;?]*[ -/]*[@-~]/g;
const ANSI_OSC_RE = /\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g;
const ANSI_DCS_RE = /\x1b[PX^_][^\x07\x1b]*(?:\x07|\x1b\\)/g;

export function sanitizeNotificationText(raw: unknown, maxLen = 140): string {
  const stripped = String(raw ?? '')
    .replace(ANSI_OSC_RE, ' ')
    .replace(ANSI_DCS_RE, ' ')
    .replace(ANSI_CSI_RE, ' ');
  const clean = sanitizeSingleLine(stripped)
    .replace(/[\u202A-\u202E\u2066-\u2069\u200E\u200F]/g, '')
    .replace(/\s+/g, ' ')
    .trim();
  if (!maxLen || clean.length <= maxLen) return clean;
  return Array.from(clean).slice(0, maxLen).join('').trimEnd();
}

export function inferAgentFromThreadId(tid: string, fallback = 'codex'): string {
  if (tid.startsWith('cc:') || tid.startsWith('cc-sub:')) return 'claude';
  if (tid.startsWith('oc:') || tid.startsWith('oc-sub:')) return 'opencode';
  if (tid.startsWith('agy:') || tid.startsWith('agy-sub:')) return 'antigravity';
  const clean = String(fallback || '').trim().toLowerCase();
  return clean || 'codex';
}

export function formatAgentLabel(agentId: string): string {
  switch (String(agentId || '').trim().toLowerCase()) {
    case 'codex':
      return 'Codex';
    case 'claude':
    case 'claude-code':
    case 'claude_code':
      return 'Claude Code';
    case 'opencode':
      return 'OpenCode';
    case 'antigravity':
      return 'Antigravity';
    case '':
      return 'Modex';
    default: {
      const clean = sanitizeNotificationText(agentId, 24);
      return clean ? clean.charAt(0).toUpperCase() + clean.slice(1) : 'Modex';
    }
  }
}

export const NOTIFICATION_DEDUP_STORAGE_KEY = 'modex_notif_dedup_v1';
export const NOTIFICATION_DEDUP_TTL_MS = 24 * 60 * 60 * 1000;

export interface NotificationDedupPersistenceOptions {
  storageKey?: string;
  ttlMs?: number;
  now?: () => number;
}

export function canonicalDedupKey(
  hostId: string,
  kind: NotificationKind,
  threadId: string,
  decisionId = '',
  turnId = '',
  nowMs = Date.now(),
): string {
  const hk = String(hostId || '').trim() || 'local';
  if (kind === 'decision_required') {
    return `dec:${hk}:${threadId}:${decisionId}`;
  }
  const suffix = String(turnId || '').trim() || String(Math.floor(nowMs / 5000));
  return `turn:${hk}:${threadId}:${suffix}`;
}

/**
 * Computes a deterministic dedup key for replayable hub events when an explicit
 * identifier is available (never minting time-bucketed keys during snapshot suppression).
 */
export function canonicalEventDedupKey(
  hostId: string,
  eventName: string,
  params: Record<string, unknown>,
): string {
  const hk = String(hostId || '').trim() || 'local';
  if (eventName === 'orchestrator/run/updated') {
    const runObj = params.run && typeof params.run === 'object' ? (params.run as Record<string, unknown>) : params;
    const runId = String(runObj.id ?? params.run_id ?? '').trim();
    const nextStatus = String(runObj.status ?? '').trim().toLowerCase();
    if (!runId || !nextStatus) return '';
    if (!nextStatus.startsWith('awaiting_') && nextStatus !== 'completed' && nextStatus !== 'failed') return '';
    const gateObj =
      runObj.pending_gate && typeof runObj.pending_gate === 'object'
        ? (runObj.pending_gate as Record<string, unknown>)
        : runObj.pendingGate && typeof runObj.pendingGate === 'object'
          ? (runObj.pendingGate as Record<string, unknown>)
          : null;
    const gateSuffix = String(
      gateObj?.id ?? gateObj?.kind ?? runObj.review_round ?? runObj.reviewRound ?? '',
    ).trim();
    return `orch:${hk}:${runId}:${nextStatus}:${gateSuffix}`;
  }

  const tid = String(params.thread_id ?? params.threadId ?? '').trim();
  if (!tid || isSubagentEvent(tid, params)) return '';

  if (eventName === 'decision/required') {
    const decId = String(params.decision_id ?? '').trim();
    return decId ? `dec:${hk}:${tid}:${decId}` : '';
  }
  if (eventName === 'turn/completed') {
    const turnObj = params.turn && typeof params.turn === 'object' ? (params.turn as Record<string, unknown>) : {};
    const status = String(turnObj.status ?? '').trim().toLowerCase();
    if (status === 'interrupted') return '';
    const turnId = String(turnObj.id ?? params.turn_id ?? params.turnId ?? '').trim();
    return turnId ? `turn:${hk}:${tid}:${turnId}` : '';
  }
  if (eventName === 'error') {
    if (params.willRetry === true) return '';
    const turnId = String(params.turnId ?? params.turn_id ?? '').trim();
    return turnId ? `turn:${hk}:${tid}:${turnId}` : '';
  }
  return '';
}

interface PersistedDedupPayload {
  v: 1;
  seen: Array<[string, number]>;
  resolved: Array<[string, number]>;
}

export class NotificationDeduplicator {
  private readonly maxEntries: number;
  private readonly storageKey: string;
  private readonly ttlMs: number;
  private readonly now: () => number;
  private readonly seenMap = new Map<string, number>();
  private readonly resolvedMap = new Map<string, number>();

  constructor(maxEntries = 256, opts?: NotificationDedupPersistenceOptions) {
    this.maxEntries = maxEntries > 0 ? maxEntries : 256;
    this.storageKey = opts?.storageKey?.trim() ?? '';
    this.ttlMs = typeof opts?.ttlMs === 'number' && opts.ttlMs > 0 ? opts.ttlMs : NOTIFICATION_DEDUP_TTL_MS;
    this.now = opts?.now ?? Date.now;
    if (this.storageKey) {
      this.load();
    }
  }

  shouldAlert(key: string): boolean {
    const clean = key.trim();
    if (!clean) return false;
    const nowMs = this.now();
    this.pruneExpired(nowMs);
    if (this.resolvedMap.has(clean) || this.seenMap.has(clean)) {
      return false;
    }
    this.addBounded(this.seenMap, clean, nowMs);
    this.persist();
    return true;
  }

  recordSeen(key: string): void {
    const clean = key.trim();
    if (!clean) return;
    const nowMs = this.now();
    const pruned = this.pruneExpired(nowMs);
    const had = this.seenMap.has(clean);
    if (!had) {
      this.addBounded(this.seenMap, clean, nowMs);
    }
    if (!had || pruned) {
      this.persist();
    }
  }

  markResolved(key: string): void {
    const clean = key.trim();
    if (!clean) return;
    const nowMs = this.now();
    const pruned = this.pruneExpired(nowMs);
    const hadSeen = this.seenMap.has(clean);
    const hadResolved = this.resolvedMap.has(clean);
    if (!hadSeen) {
      this.addBounded(this.seenMap, clean, nowMs);
    }
    if (!hadResolved) {
      this.addBounded(this.resolvedMap, clean, nowMs);
    }
    if (!hadSeen || !hadResolved || pruned) {
      this.persist();
    }
  }

  hasSeen(key: string): boolean {
    const clean = key.trim();
    if (!clean) return false;
    this.pruneExpired(this.now());
    return this.seenMap.has(clean) || this.resolvedMap.has(clean);
  }

  private addBounded(map: Map<string, number>, key: string, ts: number): void {
    if (!map.has(key)) {
      map.set(key, ts);
    }
    while (map.size > this.maxEntries) {
      const oldest = map.keys().next().value;
      if (oldest === undefined) break;
      map.delete(oldest);
    }
  }

  private pruneExpired(nowMs: number): boolean {
    if (this.ttlMs <= 0) return false;
    let changed = false;
    for (const [k, ts] of this.seenMap) {
      if (nowMs - ts > this.ttlMs) {
        this.seenMap.delete(k);
        changed = true;
      }
    }
    for (const [k, ts] of this.resolvedMap) {
      if (nowMs - ts > this.ttlMs) {
        this.resolvedMap.delete(k);
        changed = true;
      }
    }
    return changed;
  }

  private load(): void {
    if (!this.storageKey || typeof localStorage === 'undefined') return;
    try {
      const raw = localStorage.getItem(this.storageKey);
      if (!raw) return;
      const parsed = JSON.parse(raw) as Partial<PersistedDedupPayload>;
      if (!parsed || typeof parsed !== 'object') return;
      const nowMs = this.now();
      const ingest = (entries: unknown, target: Map<string, number>) => {
        if (!Array.isArray(entries)) return;
        for (const item of entries) {
          if (!Array.isArray(item) || item.length !== 2) continue;
          const [k, ts] = item;
          if (typeof k !== 'string' || typeof ts !== 'number' || !Number.isFinite(ts)) continue;
          const clean = k.trim();
          if (!clean || nowMs - ts > this.ttlMs || ts > nowMs + 60_000) continue;
          this.addBounded(target, clean, ts);
        }
      };
      ingest(parsed.seen, this.seenMap);
      ingest(parsed.resolved, this.resolvedMap);
    } catch {
      // Ignore corrupt or inaccessible storage
    }
  }

  private persist(): void {
    if (!this.storageKey || typeof localStorage === 'undefined') return;
    try {
      const payload: PersistedDedupPayload = {
        v: 1,
        seen: Array.from(this.seenMap.entries()),
        resolved: Array.from(this.resolvedMap.entries()),
      };
      localStorage.setItem(this.storageKey, JSON.stringify(payload));
    } catch {
      // Ignore quota or storage restrictions
    }
  }
}

export function parseNotificationContext(params: Record<string, unknown>): NotificationContextMeta {
  const raw = params.notification_context;
  if (!raw || typeof raw !== 'object') {
    return { workspace: '', replySupported: false, preview: '', queuedItemId: '', queuedQuestionsCount: 0 };
  }
  const nc = raw as Record<string, unknown>;
  const pp = nc.pending_plan && typeof nc.pending_plan === 'object' ? (nc.pending_plan as Record<string, unknown>) : null;
  const planItemId = pp ? String(pp.item_id ?? '').trim() : '';
  const pendingPlan = planItemId ? { turnId: String(pp?.turn_id ?? '').trim(), itemId: planItemId } : undefined;
  const qq = nc.queued_questions && typeof nc.queued_questions === 'object' ? (nc.queued_questions as Record<string, unknown>) : null;
  const queuedItemId = qq ? String(qq.item_id ?? '').trim() : '';
  const qList = qq && Array.isArray(qq.questions) ? qq.questions : [];
  return {
    workspace: sanitizeNotificationText(nc.workspace ?? '', 260),
    replySupported: Boolean(nc.reply_supported),
    preview: sanitizeNotificationText(nc.preview ?? '', 140),
    pendingPlan,
    queuedItemId: qList.length > 0 ? queuedItemId : '',
    queuedQuestionsCount: qList.length,
  };
}

function formatDecisionDetail(
  method: string,
  decKind: 'approval' | 'question' | '',
  ctxRaw: unknown,
  vi: boolean,
): string {
  const fileMode = method === 'item/fileChange/requestApproval';
  if (!ctxRaw || typeof ctxRaw !== 'object') {
    return fileMode ? (vi ? 'Yêu cầu xem xét thay đổi tệp' : 'File change review requested') : '';
  }
  const ctx = ctxRaw as Record<string, unknown>;
  if (decKind === 'question') {
    const qs = Array.isArray(ctx.questions) ? (ctx.questions as Array<Record<string, unknown>>) : [];
    if (qs.length === 0) return '';
    const first = sanitizeNotificationText(qs[0]?.question ?? qs[0]?.prompt ?? '', 140);
    if (qs.length > 1 && first) {
      return sanitizeNotificationText(`${qs.length} ${vi ? 'câu hỏi' : 'questions'} · ${first}`, 140);
    }
    return first;
  }
  const preferred = sanitizeNotificationText(ctx.command ?? ctx.grantRoot ?? ctx.reason ?? ctx.path ?? '', 140);
  if (fileMode) {
    if (preferred) {
      return sanitizeNotificationText(`${vi ? 'Sửa tệp' : 'File change'}: ${preferred}`, 140);
    }
    return vi ? 'Yêu cầu xem xét thay đổi tệp' : 'File change review requested';
  }
  return preferred;
}

export function evaluateHubNotificationEvent(
  eventName: string,
  params: Record<string, unknown>,
  lookup: NotificationLookupContext,
  prefs: NotificationClientConfig,
  dedup: NotificationDeduplicator,
  nowMs = Date.now(),
): NotificationEvaluation | null {
  if (eventName === 'orchestrator/run/updated') {
    const runObj = params.run && typeof params.run === 'object' ? (params.run as Record<string, unknown>) : params;
    const runId = String(runObj.id ?? params.run_id ?? '').trim();
    const nextStatus = String(runObj.status ?? '').trim().toLowerCase();
    if (!runId || !nextStatus) return null;

    const prevStatus = (lookup.previousOrchRunStatus?.(runId) ?? '').trim().toLowerCase();
    if (prevStatus === nextStatus) return null;

    const isTerminal = (s: string) => s === 'completed' || s === 'failed' || s === 'cancelled';
    const isGate = nextStatus.startsWith('awaiting_');
    let kind: NotificationKind;
    if (isGate) {
      if (!prefs.on_decision_required) return null;
      kind = 'decision_required';
    } else if (nextStatus === 'completed') {
      if (!prevStatus || isTerminal(prevStatus) || !prefs.on_turn_completed) return null;
      kind = 'turn_completed';
    } else if (nextStatus === 'failed') {
      if (!prevStatus || isTerminal(prevStatus) || !prefs.on_turn_failed) return null;
      kind = 'turn_failed';
    } else {
      return null;
    }

    const viewingTarget = Boolean(lookup.activeOrchRunId && lookup.activeOrchRunId === runId);
    const showInApp = prefs.in_app && !viewingTarget;
    const sendOS = prefs.os && !(viewingTarget && lookup.focused) && (!prefs.when_unfocused_only || !lookup.focused);
    const playInChatSound = prefs.sound && viewingTarget && lookup.focused;
    if (!showInApp && !sendOS && !playInChatSound) return null;

    const gateObj =
      runObj.pending_gate && typeof runObj.pending_gate === 'object'
        ? (runObj.pending_gate as Record<string, unknown>)
        : runObj.pendingGate && typeof runObj.pendingGate === 'object'
          ? (runObj.pendingGate as Record<string, unknown>)
          : null;
    const gateSuffix = String(
      gateObj?.id ?? gateObj?.kind ?? runObj.review_round ?? runObj.reviewRound ?? '',
    ).trim();
    const hostId = lookup.hostId.trim() || 'local';
    const dedupKey = `orch:${hostId}:${runId}:${nextStatus}:${gateSuffix}`;
    if (!dedup.shouldAlert(dedupKey)) return null;

    const vi = lookup.lang === 'vi';
    const heading = isGate
      ? vi ? 'Orchestrator cần duyệt' : 'Orchestrator needs approval'
      : kind === 'turn_failed'
        ? vi ? 'Orchestrator gặp lỗi' : 'Orchestrator failed'
        : vi ? 'Orchestrator đã chạy xong' : 'Orchestrator finished';

    const cleanHost = sanitizeNotificationText(lookup.hostName, 40);
    const cleanTitle = sanitizeNotificationText(runObj.title ?? runObj.goal ?? runId, 80);
    const metaLine = [cleanHost, cleanTitle].filter(Boolean).join(' · ');
    const detail = kind === 'turn_failed'
      ? sanitizeNotificationText(runObj.error ?? runObj.last_error ?? runObj.lastError ?? '', 140)
      : '';
    const body = detail && metaLine && detail !== cleanTitle
      ? `${metaLine}\n${detail}`
      : detail || metaLine || (vi ? 'Nhấn để mở trong Modex' : 'Click to open in Modex');
    const urgency: 'normal' | 'critical' = isGate || kind === 'turn_failed' ? 'critical' : 'normal';
    const tagTarget = runId.replace(/[^a-zA-Z0-9_.:-]/g, '_');

    return {
      kind,
      bannerKind: kind,
      actionRequired: isGate,
      decisionKind: isGate ? 'approval' : '',
      decisionId: '',
      threadId: '',
      turnId: '',
      navThreadId: '',
      navOrchRunId: runId,
      agent: 'orchestrator',
      heading,
      body,
      tag: `modex:orch:${tagTarget}`.slice(0, 64),
      urgency,
      dedupKey,
      showInApp,
      sendOS,
      playInChatSound,
    };
  }

  if (eventName !== 'decision/required' && eventName !== 'turn/completed' && eventName !== 'error') {
    return null;
  }
  const tid = String(params.thread_id ?? params.threadId ?? '').trim();
  if (!tid || isSubagentEvent(tid, params)) {
    return null;
  }

  const explicitStep = params.is_orch_step === true || lookup.isOrchStep(tid);
  const stepRun = lookup.orchRunForStep(tid);
  if ((eventName === 'turn/completed' || eventName === 'error') && (explicitStep || stepRun !== null)) {
    return null;
  }

  const notifCtx = parseNotificationContext(params);
  let kind: NotificationKind;
  let decKind: 'approval' | 'question' | '' = '';
  let decId = '';
  let turnId = '';
  let navThreadId = tid;
  let navOrchRunId = '';
  let overrideTitle = '';
  let stepAgent = '';
  let viewingTarget = false;
  let isActionTurn = false;

  if (eventName === 'decision/required') {
    decId = String(params.decision_id ?? '').trim();
    if (!decId || !prefs.on_decision_required) return null;
    kind = 'decision_required';
    turnId = String(params.turn_id ?? params.turnId ?? '').trim();
    const method = String(params.method ?? '').trim();
    decKind = method === 'item/tool/requestUserInput' || method === 'elicitation/create' ? 'question' : 'approval';
    if (stepRun) {
      navOrchRunId = stepRun.runId;
      navThreadId = '';
      overrideTitle = stepRun.title;
      stepAgent = stepRun.agent ?? '';
      viewingTarget = Boolean(lookup.activeOrchRunId && lookup.activeOrchRunId === stepRun.runId);
    } else if (explicitStep) {
      return null;
    } else {
      viewingTarget = Boolean(lookup.activeThreadId && lookup.activeThreadId === tid && !lookup.activeOrchRunId);
    }
  } else if (eventName === 'turn/completed') {
    const turnObj = params.turn && typeof params.turn === 'object' ? (params.turn as Record<string, unknown>) : {};
    const status = String(turnObj.status ?? '').trim().toLowerCase();
    if (status === 'interrupted') return null;
    turnId = String(turnObj.id ?? params.turn_id ?? params.turnId ?? '').trim();
    if (status === 'failed') {
      if (!prefs.on_turn_failed) return null;
      kind = 'turn_failed';
    } else {
      isActionTurn = Boolean(notifCtx.pendingPlan) || notifCtx.queuedQuestionsCount > 0;
      if (!prefs.on_turn_completed && !(isActionTurn && prefs.on_decision_required)) return null;
      kind = 'turn_completed';
    }
    viewingTarget = Boolean(lookup.activeThreadId && lookup.activeThreadId === tid && !lookup.activeOrchRunId);
  } else {
    if (params.willRetry === true || !prefs.on_turn_failed) return null;
    kind = 'turn_failed';
    turnId = String(params.turnId ?? params.turn_id ?? '').trim();
    viewingTarget = Boolean(lookup.activeThreadId && lookup.activeThreadId === tid && !lookup.activeOrchRunId);
  }

  const showInApp = prefs.in_app && !viewingTarget;
  const sendOS = prefs.os && !(viewingTarget && lookup.focused) && (!prefs.when_unfocused_only || !lookup.focused);
  const playInChatSound = prefs.sound && viewingTarget && lookup.focused;
  if (!showInApp && !sendOS && !playInChatSound) return null;

  const hostId = lookup.hostId.trim() || 'local';
  const dedupKey = canonicalDedupKey(hostId, kind, tid, decId, turnId, nowMs);
  if (!dedup.shouldAlert(dedupKey)) return null;

  const rawAgent = String(params.agent ?? '').trim().toLowerCase() || stepAgent || lookup.threadAgent(tid);
  const agent = inferAgentFromThreadId(tid, rawAgent);
  const title = overrideTitle.trim() || lookup.threadTitle(tid);
  const vi = lookup.lang === 'vi';
  const agentLabel = formatAgentLabel(agent);

  let heading: string;
  if (kind === 'decision_required') {
    heading = decKind === 'question'
      ? vi ? `${agentLabel} cần câu trả lời` : `${agentLabel} needs an answer`
      : vi ? `${agentLabel} cần duyệt` : `${agentLabel} needs approval`;
  } else if (kind === 'turn_failed') {
    heading = vi ? `${agentLabel} gặp lỗi` : `${agentLabel} turn failed`;
  } else if (notifCtx.pendingPlan) {
    heading = vi ? `${agentLabel} đề xuất kế hoạch` : `${agentLabel} proposed a plan`;
  } else if (notifCtx.queuedQuestionsCount > 0) {
    heading = vi ? `${agentLabel} có câu hỏi` : `${agentLabel} has a question`;
  } else {
    heading = vi ? `${agentLabel} đã chạy xong` : `${agentLabel} finished`;
  }

  const cleanHost = sanitizeNotificationText(lookup.hostName, 40);
  const cleanTitle = sanitizeNotificationText(title, 80);
  const metaLine = [cleanHost, cleanTitle].filter(Boolean).join(' · ');

  let detail = '';
  if (kind === 'decision_required') {
    detail = formatDecisionDetail(String(params.method ?? '').trim(), decKind, params.context, vi);
  } else {
    detail = notifCtx.preview || (kind === 'turn_failed' ? sanitizeNotificationText(params.message ?? '', 140) : '');
  }

  let body = metaLine;
  if (detail && metaLine && detail !== cleanTitle) {
    body = `${metaLine}\n${detail}`;
  } else if (detail) {
    body = detail;
  } else if (!metaLine) {
    body = vi ? 'Nhấn để mở trong Modex' : 'Click to open in Modex';
  }

  const actionRequired = kind === 'decision_required' || isActionTurn;
  const bannerKind: NotificationKind = isActionTurn ? 'decision_required' : kind;
  const urgency: 'normal' | 'critical' = actionRequired || kind === 'turn_failed' ? 'critical' : 'normal';
  const tagTarget = (navOrchRunId || tid).replace(/[^a-zA-Z0-9_.:-]/g, '_');

  return {
    kind,
    bannerKind,
    actionRequired,
    decisionKind: decKind,
    decisionId: decId,
    threadId: tid,
    turnId,
    navThreadId,
    navOrchRunId,
    agent,
    heading,
    body,
    tag: `modex:${kind}:${tagTarget}`.slice(0, 64),
    urgency,
    dedupKey,
    showInApp,
    sendOS,
    playInChatSound,
  };
}
