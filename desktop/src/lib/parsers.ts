import type {
  AccountLoginSession,
  AccountLoginUpdateEvent,
  AccountOption,
  AgentAccountSummary,
  AgentInfo,
  AttachmentItem,
  ChatMessage,
  CheckpointItem,
  CheckpointPreview,
  DecisionItem,
  EffortOption,
  GitBranch,
  GitFileEntry,
  GitStashEntry,
  GitStatus,
  HostUpdateApplyResult,
  HostUpdateCheck,
  ModeOption,
  ModelInfo,
  OrchestratorConfig,
  OrchestratorHandoffBrief,
  OrchestratorResolvedRole,
  OrchestratorRoleChoice,
  OrchestratorRoleGroup,
  OrchestratorRoleKey,
  OrchestratorRun,
  OrchestratorStep,
  OrchestratorTokenUsage,
  PendingPlanItem,
  PermissionProfile,
  ProjectItem,
  PromptIndexEntry,
  QuotaGroup,
  RateLimitWindow,
  SessionGoal,
  SessionItem,
  SessionOption,
  SessionOptionChoice,
  SessionPermissionState,
  SessionUsage,
  SlashCommand,
  ThreadsUpdatedEvent,
  ToolEvent,
  TurnSummaryMeta,
  WorkspaceFile,
} from './types';

function asObj(v: unknown): Record<string, unknown> {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
}

function asStr(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function asNum(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

export function sanitizeUiText(raw: string): string {
  // Strip C0/C1 control chars (except \t/\n) and Unicode Cf BiDi overrides
  return raw.replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F-\u009F\u200B-\u200F\u202A-\u202E\u2066-\u2069]/g, '');
}

export function sanitizeSingleLine(raw: string): string {
  return sanitizeUiText(raw).replace(/\s+/g, ' ').trim();
}

export function sanitizeHttpUrl(raw: string): string {
  const clean = sanitizeSingleLine(raw);
  return /^https?:\/\/[^\s]+$/i.test(clean) ? clean : '';
}

export function normalizeTimestampMs(...vals: unknown[]): number {
  for (const v of vals) {
    const n = asNum(v);
    if (!n || n <= 0) continue;
    return n < 1_000_000_000_000 ? Math.round(n * 1000) : Math.round(n);
  }
  return 0;
}

export function isSubagentThreadId(tid: string): boolean {
  return tid.startsWith('cc-sub:') || tid.startsWith('oc-sub:') || tid.startsWith('agy-sub:');
}

export function isSubagentEvent(tid: string, params: Record<string, unknown>): boolean {
  if (isSubagentThreadId(tid)) return true;
  if (params.is_subagent === true || params.subagent === true) return true;
  const src = asStr(params.thread_source).trim().toLowerCase();
  if (src === 'subagent') return true;
  if (asStr(params.parent_thread_id).trim() || asStr(params.parentThreadId).trim()) return true;
  const thread = asObj(params.thread);
  if (asStr(thread.thread_source).trim().toLowerCase() === 'subagent') return true;
  if (asStr(thread.parent_thread_id).trim() || asStr(thread.parentThreadId).trim()) return true;
  return false;
}

export function isSubagentOrInternalEvent(tid: string, params: Record<string, unknown>): boolean {
  if (params.is_orch_step === true) return true;
  return isSubagentEvent(tid, params);
}

export function parseAgentsList(raw: unknown): AgentInfo[] {
  const data = asObj(raw).data;
  if (!Array.isArray(data)) return [];
  return data.map((item) => {
    const o = asObj(item);
    return {
      id: asStr(o.id),
      label: sanitizeSingleLine(asStr(o.label) || asStr(o.id)),
      ready: Boolean(o.ready),
      reason: sanitizeSingleLine(asStr(o.reason)),
      authSummary: sanitizeSingleLine(asStr(o.auth_summary)),
      capabilities: Array.isArray(o.capabilities) ? o.capabilities.map(String) : [],
    };
  });
}

export function parseProjectsList(raw: unknown): ProjectItem[] {
  const data = asObj(raw).data;
  if (!Array.isArray(data)) return [];
  return data.map((item) => {
    const o = asObj(item);
    const roots = Array.isArray(o.roots)
      ? o.roots.map((r) => asStr(asObj(r).path).trim()).filter(Boolean)
      : [];
    return {
      id: asStr(o.id),
      name: sanitizeSingleLine(asStr(o.name) || 'Project'),
      root: asStr(o.root) || roots[0] || '',
      roots,
      source: asStr(o.source),
    };
  });
}

export function parseThreadActiveStatus(raw: Record<string, unknown>): boolean | undefined {
  const statusObj = asObj(raw.status);
  const rawType = (asStr(statusObj.type) || asStr(raw.status)).trim().toLowerCase();
  if (rawType === 'active' || rawType === 'running' || rawType === 'inprogress' || rawType === 'in_progress') {
    return true;
  }
  if (
    rawType === 'idle' ||
    rawType === 'completed' ||
    rawType === 'failed' ||
    rawType === 'interrupted' ||
    rawType === 'notloaded' ||
    rawType === 'not_loaded' ||
    rawType === 'systemerror' ||
    rawType === 'system_error'
  ) {
    return false;
  }
  if (typeof raw.active === 'boolean') return raw.active;
  if (typeof raw.running === 'boolean') return raw.running;
  const activeTurn = raw.active_turn;
  if (activeTurn && typeof activeTurn === 'object') return true;
  if (typeof activeTurn === 'string' && activeTurn.trim().length > 0) return true;
  return undefined;
}

export function parseThreadsList(raw: unknown, fallbackAgent: string, archived = false): SessionItem[] {
  const data = asObj(raw).data;
  if (!Array.isArray(data)) return [];
  const out: SessionItem[] = [];
  for (const item of data) {
    const o = asObj(item);
    const id = asStr(o.id).trim();
    if (!id || isSubagentThreadId(id)) continue;
    const rawTitle = asStr(o.name).trim() || asStr(o.preview).trim() || 'Untitled conversation';
    const ws = asStr(o.workspace).trim() || asStr(o.cwd).trim();
    const pid = asStr(o.projectId).trim() || asStr(o.project_id).trim();
    const active = parseThreadActiveStatus(o);
    out.push({
      id,
      agent: asStr(o.agent).trim() || fallbackAgent,
      title: sanitizeSingleLine(rawTitle),
      workspace: ws,
      projectId: pid,
      updatedAt: normalizeTimestampMs(o.updated_at_ms, o.updated_at, o.updatedAt),
      archived,
      ...(active !== undefined ? { active } : {}),
    });
  }
  out.sort((a, b) => {
    if (b.updatedAt !== a.updatedAt) return b.updatedAt - a.updatedAt;
    return a.id.localeCompare(b.id);
  });
  return out;
}

export const PERMISSION_MODE_CHOICES: Array<{ id: string; label: string; description: string }> = [
  { id: 'host-default', label: 'Host default', description: 'Use host configured sandbox and approvals.' },
  { id: 'read-only', label: 'Read-only', description: 'Inspect files and answer without edits or commands.' },
  { id: 'workspace-write', label: 'Workspace write', description: 'Edit files in workspace; ask on sensitive actions.' },
  { id: 'full-access', label: 'Full access', description: 'Unrestricted commands and workspace writes.' },
];

export const ANTIGRAVITY_START_MODES: ModeOption[] = [
  { id: 'default', label: 'Default', description: 'Ask before edits and commands, per your permission settings.' },
  { id: 'accept-edits', label: 'Accept edits', description: 'Approve file edits in the workspace without asking.' },
  { id: 'auto', label: 'Auto', description: 'Approve edits and safe commands; ask before irreversible actions.' },
  { id: 'plan', label: 'Plan', description: 'Plan carefully before executing a task.' },
];

export function formatEffortLabel(raw: string): string {
  const s = sanitizeSingleLine(raw).trim();
  if (!s) return '';
  switch (s.toLowerCase()) {
    case 'none':
      return 'None';
    case 'minimal':
      return 'Minimal';
    case 'low':
      return 'Low';
    case 'medium':
      return 'Medium';
    case 'high':
      return 'High';
    case 'xhigh':
      return 'Extra High';
    case 'max':
      return 'Max';
    case 'ultra':
      return 'Ultra';
    default:
      return s.charAt(0).toUpperCase() + s.slice(1);
  }
}

export function permissionProfileLabel(id: string): string {
  switch (id.trim()) {
    case ':default':
      return 'Default (ask)';
    case ':read-only':
      return 'Read-only';
    case ':workspace':
      return 'Workspace write';
    case ':danger-full-access':
      return 'Full access';
    default:
      return sanitizeSingleLine(id) || 'Unknown profile';
  }
}

export function parseModelsList(raw: unknown): ModelInfo[] {
  const data = asObj(raw).data;
  if (!Array.isArray(data)) return [];
  const out: ModelInfo[] = [];
  for (const item of data) {
    const o = asObj(item);
    const id = (asStr(o.model) || asStr(o.id)).trim();
    if (!id) continue;
    const defaultEffort = asStr(o.defaultReasoningEffort).trim() || undefined;
    const rawEfforts = Array.isArray(o.supportedReasoningEfforts) ? o.supportedReasoningEfforts : [];
    const seenEff = new Set<string>();
    const supportedEfforts: EffortOption[] = [];
    for (const e of rawEfforts) {
      const eo = asObj(e);
      const val = (asStr(eo.reasoningEffort) || asStr(eo.effort) || asStr(eo.value) || (typeof e === 'string' ? e : '')).trim();
      if (!val || seenEff.has(val)) continue;
      seenEff.add(val);
      supportedEfforts.push({
        value: val,
        label: formatEffortLabel(val),
        description: sanitizeSingleLine(asStr(eo.description)) || undefined,
      });
    }
    out.push({
      id,
      displayName: sanitizeSingleLine(asStr(o.displayName) || asStr(o.name) || id),
      isDefault: Boolean(o.isDefault),
      defaultEffort,
      supportedEfforts: supportedEfforts.length > 0 ? supportedEfforts : undefined,
    });
  }
  return out;
}

export function parseModeOptions(rawModes: unknown): ModeOption[] {
  if (!Array.isArray(rawModes)) return [];
  const out: ModeOption[] = [];
  const seen = new Set<string>();
  for (const m of rawModes) {
    if (typeof m === 'string') {
      const id = m.trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      out.push({ id, label: formatEffortLabel(id) || id });
      continue;
    }
    const mo = asObj(m);
    const id = (asStr(mo.id) || asStr(mo.value)).trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const label = sanitizeSingleLine(asStr(mo.label) || asStr(mo.name) || formatEffortLabel(id) || id);
    const description = sanitizeSingleLine(asStr(mo.description)) || undefined;
    out.push({ id, label, description });
  }
  return out;
}

function flattenOptionChoices(rawChoices: unknown, inheritedGroup = ''): SessionOptionChoice[] {
  if (!Array.isArray(rawChoices)) return [];
  const out: SessionOptionChoice[] = [];
  for (const c of rawChoices) {
    const co = asObj(c);
    if (Array.isArray(co.options)) {
      const grp = sanitizeSingleLine(asStr(co.name) || asStr(co.group) || inheritedGroup);
      out.push(...flattenOptionChoices(co.options, grp));
      continue;
    }
    const val = asStr(co.value).trim();
    if (!val) continue;
    const label = sanitizeSingleLine(asStr(co.name) || asStr(co.label) || val);
    const description = sanitizeSingleLine(asStr(co.description)) || undefined;
    const group = sanitizeSingleLine(asStr(co.group) || inheritedGroup) || undefined;
    out.push({ value: val, label, description, group });
  }
  return out;
}

export function parseSessionOptions(raw: unknown): {
  model: string;
  mode: string;
  models: ModelInfo[];
  modes: string[];
  modeOptions: ModeOption[];
  thoughtLevel: string;
  thoughtOptions: EffortOption[];
  plannerOption: SessionOption | null;
  executorOption: SessionOption | null;
  sessionOptions: SessionOption[];
} {
  const rawObj = asObj(raw);
  const opts = Array.isArray(rawObj.options) ? rawObj.options : rawObj.configOptions;
  if (!Array.isArray(opts)) {
    return {
      model: '',
      mode: '',
      models: [],
      modes: [],
      modeOptions: [],
      thoughtLevel: '',
      thoughtOptions: [],
      plannerOption: null,
      executorOption: null,
      sessionOptions: [],
    };
  }
  let model = '';
  let mode = '';
  let thoughtLevel = '';
  const models: ModelInfo[] = [];
  const modes: string[] = [];
  const modeOptions: ModeOption[] = [];
  const thoughtOptions: EffortOption[] = [];
  const sessionOptions: SessionOption[] = [];
  let plannerOption: SessionOption | null = null;
  let executorOption: SessionOption | null = null;

  for (const item of opts) {
    const o = asObj(item);
    const id = asStr(o.id).trim();
    if (!id) continue;
    const name = sanitizeSingleLine(asStr(o.name) || id);
    const category = asStr(o.category).trim() || undefined;
    const currentValue = asStr(o.currentValue).trim();
    const choices = flattenOptionChoices(o.options);
    const parsedOpt: SessionOption = { id, name, category, currentValue, options: choices };
    sessionOptions.push(parsedOpt);

    if (id === 'model' || category === 'model') {
      model = currentValue;
      for (const ch of choices) {
        models.push({
          id: ch.value,
          displayName: ch.label || ch.value,
          isDefault: ch.value === model,
        });
      }
    } else if (id === 'mode') {
      mode = currentValue;
      for (const ch of choices) {
        modes.push(ch.value);
        modeOptions.push({ id: ch.value, label: ch.label || ch.value, description: ch.description });
      }
    } else if (id === 'thought_level' || category === 'thought_level') {
      thoughtLevel = currentValue;
      for (const ch of choices) {
        thoughtOptions.push({
          value: ch.value,
          label: ch.label || formatEffortLabel(ch.value) || ch.value,
          description: ch.description,
        });
      }
    } else if (id === 'orchestrator_planner') {
      plannerOption = parsedOpt;
    } else if (id === 'orchestrator_executor') {
      executorOption = parsedOpt;
    }
  }
  return {
    model,
    mode,
    models,
    modes,
    modeOptions,
    thoughtLevel,
    thoughtOptions,
    plannerOption,
    executorOption,
    sessionOptions,
  };
}

export function groupOrchestratorRoleChoices(option: SessionOption | null | undefined): OrchestratorRoleGroup[] {
  if (!option || option.options.length === 0) return [];
  const groups = new Map<string, OrchestratorRoleChoice[]>();
  const order: string[] = [];
  for (const ch of option.options) {
    const val = ch.value.trim();
    if (!val) continue;
    const m = val.match(/^(.+?)\s*\(([^)]+)\)\s*$/);
    const family = sanitizeSingleLine(ch.group || (m ? m[1] : val) || val);
    const rawEffort = sanitizeSingleLine(ch.description || (m ? m[2] : '') || '');
    const effortLabel = rawEffort ? formatEffortLabel(rawEffort) : undefined;
    if (!groups.has(family)) {
      groups.set(family, []);
      order.push(family);
    }
    const list = groups.get(family)!;
    if (!list.some((x) => x.value === val)) {
      list.push({
        value: val,
        label: ch.label || val,
        effort: rawEffort || undefined,
        effortLabel,
      });
    }
  }
  return order.map((family) => ({ family, choices: groups.get(family)! }));
}

export function normalizeToolStatus(raw: unknown, exitCode?: number | null): 'running' | 'completed' | 'failed' {
  if (typeof exitCode === 'number' && exitCode !== 0) return 'failed';
  const s = asStr(raw).trim().toLowerCase();
  if (s === 'failed' || s === 'error' || s === 'errored') return 'failed';
  if (s === 'running' || s === 'inprogress' || s === 'in_progress' || s === 'pending' || s === 'started') {
    return 'running';
  }
  return 'completed';
}

export const DEFAULT_VISIBLE_FINISHED_SUBAGENTS = 5;
export const MAX_SUBAGENT_TARGETS_PER_EVENT = 64;
export const MAX_SUBAGENT_ID_LEN = 128;
export const MAX_SUBAGENT_LABEL_LEN = 96;
export const MAX_SUBAGENTS_TRACKED = 256;

function clampChars(s: string, maxLen: number): string {
  const trimmed = s.trim();
  if (maxLen <= 0 || trimmed.length <= maxLen) return trimmed;
  return Array.from(trimmed).slice(0, maxLen).join('');
}

export function capSubagentsList(
  items: import('./types').SubagentItem[],
  maxTotal = MAX_SUBAGENTS_TRACKED,
): import('./types').SubagentItem[] {
  if (maxTotal <= 0 || items.length <= maxTotal) return items;
  let activeCount = 0;
  for (const it of items) {
    if (isActiveSubagentStatus(it.status)) activeCount++;
  }
  const keepDone = Math.max(0, maxTotal - activeCount);
  let dropDone = items.length - activeCount - keepDone;
  const out: import('./types').SubagentItem[] = [];
  for (const it of items) {
    if (!isActiveSubagentStatus(it.status) && dropDone > 0) {
      dropDone--;
      continue;
    }
    out.push(it);
  }
  return out.length > maxTotal ? out.slice(out.length - maxTotal) : out;
}

export function applySubagentConnectionState(
  items: import('./types').SubagentItem[],
  connected: boolean,
): import('./types').SubagentItem[] {
  if (connected || items.length === 0) return items;
  return items.map((it) =>
    isActiveSubagentStatus(it.status) ? { ...it, status: 'unknown', live: false } : it,
  );
}

export function isSummaryAgentActivityId(rawId: string): boolean {
  const s = rawId.trim();
  return s.includes(':summary:') || s.endsWith(':summary');
}

export function isActiveSubagentStatus(status: string): boolean {
  const s = status.trim().toLowerCase();
  return s === 'running' || s === 'pendinginit' || s === 'inprogress' || s === 'in_progress' || s === 'started';
}

export function resolveAgentActivityStatus(
  itemStatus: unknown,
  action: unknown,
  targets: Array<{ status?: unknown }>,
): string {
  for (const tg of targets) {
    const st = asStr(tg.status).trim().toLowerCase();
    if (st === 'failed' || st === 'error' || st === 'errored') return 'failed';
  }
  const rawItem = asStr(itemStatus).trim();
  if (rawItem) return normalizeToolStatus(rawItem, null);
  const act = asStr(action).trim().toLowerCase();
  if (act === 'failed' || act === 'errored') return 'failed';
  let hasRunning = false;
  let hasTerminal = false;
  for (const tg of targets) {
    const st = asStr(tg.status).trim().toLowerCase();
    if (st === 'running' || st === 'pendinginit' || st === 'inprogress' || st === 'in_progress' || st === 'started') {
      hasRunning = true;
    } else if (st === 'completed' || st === 'invocationcompleted' || st === 'interrupted' || st === 'cancelled') {
      hasTerminal = true;
    }
  }
  if (hasTerminal && !hasRunning) return 'completed';
  if (act === 'started' || hasRunning) return 'running';
  return 'completed';
}

export function normalizeAgentActivityId(rawId: string, targets?: Array<{ id?: string }>): string {
  let id = rawId.trim();
  const sumIdx = id.indexOf(':summary:');
  if (sumIdx >= 0) {
    id = id.slice(0, sumIdx);
  } else if (id.endsWith(':summary')) {
    id = id.slice(0, -':summary'.length);
  }
  for (const suf of [
    ':activity',
    ':running',
    ':pendingInit',
    ':completed',
    ':invocationCompleted',
    ':errored',
    ':interrupted',
    ':failed',
    ':cancelled',
  ]) {
    if (id.endsWith(suf)) {
      id = id.slice(0, -suf.length);
      break;
    }
  }
  if (!id && targets && targets.length === 1 && targets[0].id) {
    id = targets[0].id.trim();
  }
  return id;
}

function fallbackSubagentLabel(id: string): string {
  const trimmed = id.trim();
  return trimmed.length > 8 ? `Agent ${trimmed.slice(-8)}` : `Agent ${trimmed || 'unknown'}`;
}

export function extractSubagentsFromHistory(
  items: unknown,
  activeTurnId: string,
  connected = true,
): import('./types').SubagentItem[] {
  if (!Array.isArray(items)) return [];
  type Progress = {
    id: string;
    label: string;
    hasLabel: boolean;
    status: string;
    action: string;
    openable?: boolean;
    observedTurn: string;
    observedLive: boolean;
  };
  const order: string[] = [];
  const byId = new Map<string, Progress>();
  for (const raw of items) {
    const m = asObj(raw);
    if (asStr(m.role).trim() !== 'agent_activity') continue;
    const act = asObj(m.activity_item);
    const actionName = typeof act.action === 'string' ? act.action.trim() : '';
    const live = act.live === true;
    const turnId = asStr(m.turn_id).trim();
    const rawTargets = Array.isArray(act.targets)
      ? act.targets.map((t) => asObj(t))
      : [];
    const targets = (
      rawTargets.length > 0
        ? rawTargets
        : [{ id: normalizeAgentActivityId(asStr(m.id)), status: m.status }]
    ).slice(0, MAX_SUBAGENT_TARGETS_PER_EVENT);
    for (const tg of targets) {
      let id = clampChars(asStr(tg.id), MAX_SUBAGENT_ID_LEN);
      if (!id) id = clampChars(normalizeAgentActivityId(asStr(m.id), rawTargets as Array<{ id?: string }>), MAX_SUBAGENT_ID_LEN);
      if (!id) continue;
      let p = byId.get(id);
      if (!p) {
        p = { id, label: '', hasLabel: false, status: 'unknown', action: '', observedTurn: '', observedLive: false };
        byId.set(id, p);
        order.push(id);
      }
      const lbl = clampChars(sanitizeSingleLine(asStr(tg.label)), MAX_SUBAGENT_LABEL_LEN);
      if (lbl) {
        p.label = lbl;
        p.hasLabel = true;
      }
      if (typeof tg.openable === 'boolean') p.openable = tg.openable;
      if (actionName) p.action = actionName;
      const st = asStr(tg.status).trim() || asStr(m.status).trim();
      if (st) {
        p.status = st;
        p.observedTurn = turnId;
        p.observedLive = live;
      }
    }
  }
  const result = order.map((id) => {
    const p = byId.get(id)!;
    const fresh = connected && (p.observedLive || (activeTurnId.trim() !== '' && p.observedTurn === activeTurnId.trim()));
    const status = !fresh && isActiveSubagentStatus(p.status) ? 'unknown' : p.status;
    return {
      id: p.id,
      label: p.hasLabel ? p.label : fallbackSubagentLabel(p.id),
      hasLabel: p.hasLabel,
      status,
      action: p.action || undefined,
      openable: p.openable,
      live: p.observedLive && fresh,
    };
  });
  return capSubagentsList(result, MAX_SUBAGENTS_TRACKED);
}

export function mergeOlderSubagents(
  older: import('./types').SubagentItem[],
  current: import('./types').SubagentItem[],
): import('./types').SubagentItem[] {
  if (older.length === 0) return current;
  const curIdx = new Map<string, number>();
  current.forEach((it, idx) => curIdx.set(it.id, idx));
  const mergedCur = current.slice();
  const prepend: import('./types').SubagentItem[] = [];
  for (const it of older) {
    const idx = curIdx.get(it.id);
    if (idx !== undefined) {
      const cur = mergedCur[idx];
      const nextLabel = !cur.hasLabel && it.hasLabel ? it.label : cur.label;
      const nextHasLabel = Boolean(cur.hasLabel || it.hasLabel);
      const nextStatus =
        (!cur.status || cur.status === 'unknown') && it.status && it.status !== 'unknown'
          ? it.status
          : cur.status;
      mergedCur[idx] = {
        ...cur,
        label: nextLabel,
        hasLabel: nextHasLabel,
        action: cur.action || it.action,
        openable: cur.openable ?? it.openable,
        status: nextStatus,
        live: nextStatus === cur.status ? cur.live : isActiveSubagentStatus(nextStatus) && Boolean(it.live),
      };
      continue;
    }
    prepend.push(it);
  }
  return capSubagentsList(prepend.length > 0 ? [...prepend, ...mergedCur] : mergedCur, MAX_SUBAGENTS_TRACKED);
}

export function upsertSubagentActivity(
  prev: import('./types').SubagentItem[],
  item: Record<string, unknown>,
  liveEvent: boolean,
): import('./types').SubagentItem[] {
  const actionName = typeof item.action === 'string' ? item.action.trim() : '';
  const itemStatusClean = asStr(item.status).trim();
  const rawTargets = Array.isArray(item.targets) ? item.targets.map((t) => asObj(t)) : [];
  const targets = (
    rawTargets.length > 0
      ? rawTargets
      : [{ id: normalizeAgentActivityId(asStr(item.id)), status: itemStatusClean }]
  ).slice(0, MAX_SUBAGENT_TARGETS_PER_EVENT);
  const next = prev.slice();
  const idxById = new Map<string, number>();
  next.forEach((it, idx) => idxById.set(it.id, idx));
  let mutated = false;
  for (const tg of targets) {
    const id = clampChars(asStr(tg.id), MAX_SUBAGENT_ID_LEN);
    if (!id) continue;
    const label = clampChars(sanitizeSingleLine(asStr(tg.label)), MAX_SUBAGENT_LABEL_LEN);
    const tgStatus = asStr(tg.status).trim();
    let resolvedStatus = tgStatus;
    if (!resolvedStatus && itemStatusClean) {
      resolvedStatus = !liveEvent && isActiveSubagentStatus(itemStatusClean) ? 'completed' : itemStatusClean;
    }
    const openable = typeof tg.openable === 'boolean' ? tg.openable : undefined;
    const idx = idxById.get(id);
    if (idx !== undefined) {
      const cur = next[idx];
      let nextStatus = cur.status;
      if (resolvedStatus) {
        nextStatus = resolvedStatus;
      } else if (!liveEvent && (actionName === 'completed' || actionName === 'failed' || actionName === 'errored') && isActiveSubagentStatus(cur.status)) {
        nextStatus = actionName === 'completed' ? 'completed' : 'errored';
      }
      next[idx] = {
        ...cur,
        label: label || cur.label,
        hasLabel: Boolean(label || cur.hasLabel),
        action: actionName || cur.action,
        status: nextStatus,
        openable: openable ?? cur.openable,
        live: isActiveSubagentStatus(nextStatus),
      };
      mutated = true;
    } else {
      if (!resolvedStatus) {
        if (actionName === 'failed' || actionName === 'errored') resolvedStatus = 'errored';
        else if (actionName === 'started' || (liveEvent && actionName !== 'completed')) resolvedStatus = 'running';
        else if (actionName === 'completed') resolvedStatus = 'completed';
        else resolvedStatus = 'unknown';
      }
      idxById.set(id, next.length);
      next.push({
        id,
        label: label || fallbackSubagentLabel(id),
        hasLabel: Boolean(label),
        status: resolvedStatus,
        action: actionName || undefined,
        openable,
        live: isActiveSubagentStatus(resolvedStatus),
      });
      mutated = true;
    }
  }
  return mutated ? capSubagentsList(next, MAX_SUBAGENTS_TRACKED) : prev;
}

export interface SubagentPartition {
  totalCount: number;
  runningCount: number;
  doneCount: number;
  visible: import('./types').SubagentItem[];
  hiddenCount: number;
  canCollapse: boolean;
}

export function partitionSubagents(
  items: import('./types').SubagentItem[],
  filter: import('./types').SubagentFilter,
  showAllFinished: boolean,
  collapsedLimit = DEFAULT_VISIBLE_FINISHED_SUBAGENTS,
): SubagentPartition {
  const limit = Math.max(1, collapsedLimit);
  const running: import('./types').SubagentItem[] = [];
  const done: import('./types').SubagentItem[] = [];
  for (let i = items.length - 1; i >= 0; i--) {
    if (isActiveSubagentStatus(items[i].status)) running.push(items[i]);
    else done.push(items[i]);
  }
  if (filter === 'running') {
    return {
      totalCount: items.length,
      runningCount: running.length,
      doneCount: done.length,
      visible: running,
      hiddenCount: 0,
      canCollapse: false,
    };
  }
  const visibleDone = showAllFinished || done.length <= limit ? done : done.slice(0, limit);
  const hiddenCount = done.length - visibleDone.length;
  const canCollapse = showAllFinished && done.length > limit;
  if (filter === 'done') {
    return {
      totalCount: items.length,
      runningCount: running.length,
      doneCount: done.length,
      visible: visibleDone,
      hiddenCount,
      canCollapse,
    };
  }
  return {
    totalCount: items.length,
    runningCount: running.length,
    doneCount: done.length,
    visible: [...running, ...visibleDone],
    hiddenCount,
    canCollapse,
  };
}

export function classifyCommandTool(command: string, commandActions: unknown[]): { kind: ToolEvent['kind']; title: string } {
  const cleanCmd = sanitizeSingleLine(command);
  if (Array.isArray(commandActions)) {
    for (const actRaw of commandActions) {
      const a = asObj(actRaw);
      const t = asStr(a.type).trim().toLowerCase();
      if (t === 'read' && asStr(a.path)) {
        return { kind: 'read', title: sanitizeSingleLine(asStr(a.path)) };
      }
      if ((t === 'search' || t === 'grep') && (asStr(a.query) || asStr(a.path))) {
        return { kind: 'search', title: sanitizeSingleLine(asStr(a.query) || asStr(a.path)) };
      }
      if (t === 'listfiles' && asStr(a.path)) {
        return { kind: 'read', title: sanitizeSingleLine(asStr(a.path)) };
      }
    }
  }
  return { kind: 'command', title: cleanCmd || 'shell command' };
}

export function parseAttachments(raw: unknown): AttachmentItem[] {
  if (!Array.isArray(raw)) return [];
  const out: AttachmentItem[] = [];
  for (const item of raw) {
    const o = asObj(item);
    const p = asStr(o.path).trim();
    if (!p) continue;
    const base = p.split(/[\\/]/).pop() ?? p;
    out.push({
      path: p,
      name: sanitizeSingleLine(asStr(o.name) || base),
      kind: asStr(o.kind) === 'image' ? 'image' : 'file',
    });
  }
  return out;
}

function mapSummaryLeadKind(raw: string): ToolEvent['kind'] {
  switch (raw.trim()) {
    case 'thought':
      return 'thought';
    case 'read':
      return 'read';
    case 'search':
    case 'web':
      return 'search';
    case 'file_change':
    case 'file':
      return 'file';
    case 'agent':
      return 'agent';
    case 'tool':
      return 'tool';
    default:
      return 'command';
  }
}

export function decodeTurnSummaryMeta(raw: unknown, turnId: string): TurnSummaryMeta | undefined {
  const o = asObj(raw);
  const totalSteps = asNum(o.total_steps) ?? 0;
  if (totalSteps <= 0) return undefined;
  const dur = asNum(o.duration_ms);
  return {
    turnId: turnId || asStr(o.turn_id).trim(),
    headline: sanitizeSingleLine(asStr(o.headline)),
    leadKind: mapSummaryLeadKind(asStr(o.lead_kind)),
    totalSteps,
    thoughtCount: asNum(o.thought_count) ?? 0,
    commandCount: asNum(o.command_count) ?? 0,
    webCount: asNum(o.web_count) ?? 0,
    fileCount: asNum(o.file_count) ?? 0,
    failedCount: asNum(o.failed_count) ?? 0,
    diffAdded: asNum(o.diff_added) ?? 0,
    diffRemoved: asNum(o.diff_removed) ?? 0,
    ...(dur !== undefined && dur > 0 ? { durationMs: dur } : {}),
    ...(o.has_computer_use === true ? { hasComputerUse: true } : {}),
    loaded: false,
  };
}

export function decodePromptIndex(raw: unknown): PromptIndexEntry[] {
  if (!Array.isArray(raw)) return [];
  const out: PromptIndexEntry[] = [];
  const cap = Math.min(raw.length, 500);
  for (let i = 0; i < cap; i++) {
    const o = asObj(raw[i]);
    const id = asStr(o.id).trim();
    const turnId = asStr(o.turn_id).trim();
    const preview = sanitizeSingleLine(asStr(o.preview));
    const cursor = asStr(o.cursor).trim();
    if (!id && !turnId && !preview) continue;
    out.push({ id, turnId, preview, cursor });
  }
  return out;
}

export function mergeNewerHistoryMessages(current: ChatMessage[], newer: ChatMessage[]): ChatMessage[] {
  if (newer.length === 0) return current;
  if (current.length === 0) return newer;
  const existingIds = new Set(current.map((m) => m.id));
  const fresh = newer.filter((m) => !existingIds.has(m.id));
  if (fresh.length === 0) return current;
  return [...current, ...fresh];
}

export function mergeOlderHistoryMessages(older: ChatMessage[], current: ChatMessage[]): ChatMessage[] {
  if (older.length === 0) return current;
  if (current.length === 0) return older;
  const currentIds = new Set(current.map((m) => m.id));
  const fresh = older.filter((m) => !currentIds.has(m.id));
  if (fresh.length === 0) return current;
  const lastOlder = fresh[fresh.length - 1];
  const firstCur = current[0];
  if (
    lastOlder.role === 'assistant' &&
    !lastOlder.text.trim() &&
    lastOlder.attachments.length === 0 &&
    firstCur.role === 'assistant'
  ) {
    const curToolIds = new Set(firstCur.tools.map((tool) => tool.id).filter(Boolean));
    const olderTools = lastOlder.tools.filter((tool) => !tool.id || !curToolIds.has(tool.id));
    const mergedFirst: ChatMessage = {
      ...firstCur,
      tools: [...olderTools, ...firstCur.tools],
      turnSummary: firstCur.turnSummary ?? lastOlder.turnSummary,
      turnId: firstCur.turnId || lastOlder.turnId,
      durationMs: firstCur.durationMs ?? lastOlder.durationMs,
    };
    return [...fresh.slice(0, -1), mergedFirst, ...current.slice(1)];
  }
  return [...fresh, ...current];
}

export function decodeHistoryMessages(items: unknown): ChatMessage[] {
  if (!Array.isArray(items)) return [];
  const out: ChatMessage[] = [];
  const now = Date.now();
  let lastUserDurationMs: number | undefined;

  const appendTool = (te: ToolEvent) => {
    const last = out[out.length - 1];
    if (last && last.role === 'assistant' && !last.text.trim() && last.attachments.length === 0) {
      if (te.id) {
        const idx = last.tools.findIndex((t) => t.id === te.id);
        if (idx >= 0) {
          last.tools[idx] = {
            ...last.tools[idx],
            title: te.title || last.tools[idx].title,
            detail: te.detail || last.tools[idx].detail,
            status: te.status || last.tools[idx].status,
            exitCode: te.exitCode ?? last.tools[idx].exitCode,
            durationMs: te.durationMs ?? last.tools[idx].durationMs,
          };
          return;
        }
      }
      last.tools.push(te);
      return;
    }
    out.push({
      id: te.id ? `hist-tools:${te.id}` : `hist-tools:${out.length}:${te.kind}:${te.title.slice(0, 32)}`,
      role: 'assistant',
      text: '',
      attachments: [],
      tools: [te],
      durationMs: lastUserDurationMs,
      createdAt: now,
    });
    lastUserDurationMs = undefined;
  };

  for (let i = 0; i < items.length; i++) {
    const m = asObj(items[i]);
    const role = asStr(m.role).trim();
    const id = asStr(m.id) || `msg-${i}`;
    const turnId = asStr(m.turn_id).trim() || undefined;
    const bodyText = typeof m.display_text === 'string' ? m.display_text : asStr(m.text);
    const act = asObj(m.activity_item);

    if (role === 'turn_summary') {
      const summary = decodeTurnSummaryMeta(m.turn_summary, turnId ?? '');
      if (!summary) continue;
      out.push({
        id,
        role: 'assistant',
        text: '',
        attachments: [],
        tools: [],
        turnId: summary.turnId || turnId,
        turnSummary: summary,
        durationMs: summary.durationMs ?? lastUserDurationMs,
        createdAt: now,
      });
      lastUserDurationMs = undefined;
    } else if (role === 'command') {
      const cmdActions = Array.isArray(act.commandActions) ? act.commandActions : [];
      const { kind, title } = classifyCommandTool(asStr(m.command), cmdActions);
      const ec = asNum(m.exit_code) ?? null;
      const dur = asNum(m.duration_ms);
      appendTool({
        id,
        kind,
        title,
        status: normalizeToolStatus(m.status, ec),
        exitCode: ec,
        durationMs: dur !== undefined && dur >= 0 ? dur : undefined,
      });
    } else if (role === 'file_change' || role === 'fileChange') {
      const ch = Array.isArray(m.changes) ? m.changes : Array.isArray(act.changes) ? act.changes : [];
      const paths = ch.map((c) => asStr(asObj(c).path)).filter(Boolean);
      const ec = asNum(m.exit_code) ?? null;
      const dur = asNum(m.duration_ms);
      appendTool({
        id,
        kind: 'file',
        title: sanitizeSingleLine(paths.join(', ')) || 'file change',
        status: normalizeToolStatus(m.status, ec),
        exitCode: ec,
        durationMs: dur !== undefined && dur >= 0 ? dur : undefined,
      });
    } else if (role === 'web' || role === 'web_search') {
      const q = asStr(act.query) || asStr(m.query) || asStr(m.command) || 'web search';
      const dur = asNum(m.duration_ms);
      appendTool({
        id,
        kind: 'search',
        title: sanitizeSingleLine(q),
        status: normalizeToolStatus(m.status, asNum(m.exit_code) ?? null),
        durationMs: dur !== undefined && dur >= 0 ? dur : undefined,
      });
    } else if (role === 'agent_activity') {
      if (isSummaryAgentActivityId(id)) continue;
      const targets = Array.isArray(act.targets) ? act.targets.map((t) => asObj(t) as { id?: string; label?: string; status?: unknown }) : [];
      const labels = targets.map((t) => sanitizeSingleLine(t.label || t.id || '')).filter(Boolean);
      const actionTitle = typeof act.action === 'string' ? act.action : 'subagent';
      appendTool({
        id: normalizeAgentActivityId(id, targets),
        kind: 'agent',
        title: labels.length > 0 ? `${actionTitle}: ${labels.join(', ')}` : actionTitle,
        status: resolveAgentActivityStatus(m.status, act.action, targets) as ToolEvent['status'],
      });
    } else if (role === 'reasoning') {
      const clean = sanitizeUiText(bodyText).trim();
      if (!clean) continue;
      const dur = asNum(m.duration_ms);
      appendTool({
        id,
        kind: 'thought',
        title: sanitizeSingleLine(clean).slice(0, 240),
        detail: clean.slice(0, 4000),
        status: asStr(m.status) ? normalizeToolStatus(m.status, null) : 'completed',
        durationMs: dur !== undefined && dur >= 0 ? dur : undefined,
      });
    } else if (role === 'assistant' || role === 'plan') {
      const cleanBody = sanitizeUiText(bodyText);
      const atts = parseAttachments(m.attachments);
      const nativeMessageId = (asStr(m.native_message_id) || asStr(m.nativeMessageId)).trim() || undefined;
      if (!cleanBody.trim() && atts.length === 0) continue;
      const last = out[out.length - 1];
      if (last && last.role === 'assistant' && !last.text.trim() && last.attachments.length === 0) {
        last.id = id;
        last.text = cleanBody;
        last.attachments = atts;
        if (turnId && !last.turnId) last.turnId = turnId;
        if (nativeMessageId) {
          last.nativeMessageId = nativeMessageId;
        }
        if (last.durationMs === undefined && lastUserDurationMs !== undefined) {
          last.durationMs = lastUserDurationMs;
        }
        lastUserDurationMs = undefined;
        continue;
      }
      out.push({
        id,
        role: 'assistant',
        text: cleanBody,
        attachments: atts,
        tools: [],
        ...(turnId ? { turnId } : {}),
        durationMs: lastUserDurationMs,
        ...(nativeMessageId ? { nativeMessageId } : {}),
        createdAt: now,
      });
      lastUserDurationMs = undefined;
    } else if (role === 'error' || role === 'system') {
      const cleanBody = sanitizeUiText(bodyText);
      const atts = parseAttachments(m.attachments);
      if (!cleanBody.trim() && atts.length === 0) continue;
      out.push({
        id,
        role: role as ChatMessage['role'],
        text: cleanBody,
        attachments: atts,
        tools: [],
        createdAt: now,
      });
    } else if (role === 'user') {
      const cleanBody = sanitizeUiText(bodyText);
      const atts = parseAttachments(m.attachments);
      if (!cleanBody.trim() && atts.length === 0) continue;
      const dur = asNum(m.duration_ms);
      lastUserDurationMs = dur !== undefined && dur >= 0 ? dur : undefined;
      out.push({
        id,
        role: 'user',
        text: cleanBody,
        attachments: atts,
        tools: [],
        ...(turnId ? { turnId } : {}),
        createdAt: now,
      });
    }
  }
  return out;
}

export function settleHistoricalRunningTools(msgs: ChatMessage[], hasActiveTurn: boolean): ChatMessage[] {
  let changed = false;
  const lastIdx = msgs.length - 1;
  const next = msgs.map((m, idx) => {
    if (hasActiveTurn && idx === lastIdx && m.role === 'assistant') {
      if (!m.streaming) {
        changed = true;
        return { ...m, streaming: true };
      }
      return m;
    }
    if (!m.tools.some((tl) => tl.status === 'running')) {
      return m;
    }
    changed = true;
    return {
      ...m,
      tools: m.tools.map((tl) => (tl.status === 'running' ? { ...tl, status: 'completed' as const } : tl)),
    };
  });
  return changed ? next : msgs;
}

export function extractPendingPlanFromHistory(items: unknown, threadId: string): PendingPlanItem | null {
  if (!Array.isArray(items) || !threadId) return null;
  for (let i = items.length - 1; i >= 0; i--) {
    const m = asObj(items[i]);
    const role = asStr(m.role).trim();
    const isPlanProposal = m.plan_proposal === true || role === 'plan';
    if (!isPlanProposal) continue;
    if (m.plan_handled === true) return null;
    const rawText = typeof m.display_text === 'string' ? m.display_text : asStr(m.text);
    const text = sanitizeUiText(rawText).trim();
    if (!text) continue;
    const turnId = asStr(m.turn_id || m.turnId).trim();
    const itemId = asStr(m.id).trim();
    return {
      threadId,
      turnId: turnId || undefined,
      itemId: itemId || undefined,
      planKey: `${turnId}:${itemId}`,
      text,
    };
  }
  return null;
}

export function parseDecisionEvent(params: Record<string, unknown>): DecisionItem | null {
  const id = asStr(params.decision_id).trim();
  if (!id) return null;
  const ctx = asObj(params.context);
  const method = asStr(params.method);
  const threadId = asStr(params.thread_id).trim();
  const agent = asStr(params.agent).trim().toLowerCase();
  let choices = Array.isArray(ctx.availableDecisions) ? ctx.availableDecisions.map(String) : [];
  if (method === 'item/fileChange/requestApproval' && choices.length === 0) {
    if (agent === 'opencode' || threadId.startsWith('oc:') || threadId.startsWith('ses_')) {
      choices = ['decline', 'cancel'];
    } else {
      choices = ['accept', 'decline', 'cancel'];
    }
  }
  const questions = Array.isArray(ctx.questions)
    ? ctx.questions.map((q) => {
        const qo = asObj(q);
        return {
          id: asStr(qo.id),
          header: sanitizeSingleLine(asStr(qo.header)),
          question: sanitizeUiText(asStr(qo.question)),
          multiSelect: Boolean(qo.multiSelect),
          isOther: Boolean(qo.isOther),
          otherId: asStr(qo.otherId || qo.other_id) || undefined,
          allowOther:
            typeof qo.allowOther === 'boolean'
              ? qo.allowOther
              : typeof qo.allow_other === 'boolean'
                ? qo.allow_other
                : qo.isOther === true
                  ? true
                  : undefined,
          options: Array.isArray(qo.options)
            ? qo.options.map((opt) => {
                const oo = asObj(opt);
                return {
                  label: sanitizeSingleLine(asStr(oo.label)),
                  value: asStr(oo.value) || undefined,
                  description: sanitizeSingleLine(asStr(oo.description)),
                };
              })
            : [],
        };
      })
    : [];
  return {
    id,
    method,
    threadId: asStr(params.thread_id).trim(),
    reason: sanitizeUiText(asStr(ctx.reason)),
    command: sanitizeUiText(asStr(ctx.command)),
    path: sanitizeSingleLine(asStr(ctx.path)),
    choices,
    questions,
  };
}

function parseWindow(raw: unknown): RateLimitWindow | undefined {
  const o = asObj(raw);
  const used = asNum(o.usedPercent);
  if (used === undefined) return undefined;
  return {
    usedPercent: used,
    windowDurationMins: asNum(o.windowDurationMins),
    resetsAt: asNum(o.resetsAt),
  };
}

export function parseRateLimits(raw: unknown): SessionUsage | null {
  const o = asObj(raw);
  const primary = parseWindow(o.primary);
  const secondary = parseWindow(o.secondary);
  const groups: QuotaGroup[] = Array.isArray(o.groups)
    ? o.groups.map((g) => {
        const go = asObj(g);
        return {
          name: sanitizeSingleLine(asStr(go.name)),
          primary: parseWindow(go.primary),
          secondary: parseWindow(go.secondary),
        };
      })
    : [];
  const creditsRemaining = asNum(asObj(o.credits).remaining);
  if (!o.limitId && !o.limitName && !o.planType && !primary && !secondary && groups.length === 0 && creditsRemaining === undefined) {
    return null;
  }
  return {
    limitId: asStr(o.limitId),
    limitName: sanitizeSingleLine(asStr(o.limitName)),
    planType: sanitizeSingleLine(asStr(o.planType)),
    primary,
    secondary,
    groups,
    creditsRemaining,
  };
}

export function parseThreadStatus(raw: unknown): {
  model: string;
  mode: string;
  effort: string;
  permissionProfile: string;
  sandbox: string;
  approvalPolicy: string;
  approvalsReviewer: string;
  availableModes: string[];
  modeOptions: ModeOption[];
  usage: SessionUsage | null;
} {
  const o = asObj(raw);
  const sess = asObj(o.session);
  const model = asStr(sess.model).trim() || asStr(asObj(sess.thread).model).trim();
  const mode = asStr(sess.collaboration_mode).trim();
  const effort = asStr(sess.effort).trim();
  const permissionProfile = asStr(sess.permission_profile).trim();
  const sandbox = asStr(sess.sandbox).trim();
  const approvalPolicy = asStr(sess.approval_policy).trim();
  const approvalsReviewer = asStr(sess.approvals_reviewer).trim();
  const rawModes = Array.isArray(sess.available_modes)
    ? sess.available_modes
    : Array.isArray(sess.availableModes)
      ? sess.availableModes
      : [];
  const modeOptions = parseModeOptions(rawModes);
  const availableModes = modeOptions.map((m) => m.id);

  let usage = parseRateLimits(o.rate_limits);
  const tu = asObj(o.token_usage);
  const ctxTokens = asNum(asObj(tu.last).totalTokens);
  const ctxWin = asNum(tu.modelContextWindow);
  const total = asNum(asObj(tu.total).totalTokens);
  if (ctxTokens !== undefined || ctxWin !== undefined || total !== undefined) {
    usage = {
      ...(usage ?? { groups: [] }),
      contextTokens: ctxTokens,
      contextWindow: ctxWin,
      totalTokens: total,
    };
  }
  return {
    model,
    mode,
    effort,
    permissionProfile,
    sandbox,
    approvalPolicy,
    approvalsReviewer,
    availableModes,
    modeOptions,
    usage,
  };
}

export function parseSessionPermissions(raw: unknown): SessionPermissionState {
  const o = asObj(raw);
  const rawProfiles = Array.isArray(o.profiles) ? o.profiles : [];
  const profiles: PermissionProfile[] = [];
  for (const item of rawProfiles) {
    const po = asObj(item);
    const id = asStr(po.id).trim();
    if (!id) continue;
    profiles.push({
      id,
      label: sanitizeSingleLine(asStr(po.label) || permissionProfileLabel(id)),
      description: sanitizeSingleLine(asStr(po.description)) || undefined,
      allowed: Boolean(po.allowed),
    });
  }
  return {
    profile: (asStr(o.permission_profile) || asStr(o.profile)).trim() || undefined,
    sandbox: asStr(o.sandbox).trim() || undefined,
    approvalPolicy: asStr(o.approval_policy).trim() || undefined,
    approvalsReviewer: asStr(o.approvals_reviewer).trim() || undefined,
    profiles,
  };
}

export function parseThreadsUpdated(params: Record<string, unknown>): ThreadsUpdatedEvent | null {
  const action = asStr(params.action).trim();
  if (!action) return null;
  const deletedThreads = Array.isArray(params.deleted_threads)
    ? params.deleted_threads.map((x) => asStr(x).trim()).filter(Boolean)
    : [];
  return {
    action,
    agent: asStr(params.agent).trim(),
    threadId: asStr(params.thread_id).trim(),
    title: sanitizeSingleLine(asStr(params.title)).slice(0, 512),
    workspace: asStr(params.workspace).trim(),
    projectId: asStr(params.project_id).trim(),
    deletedThreads,
  };
}

export function parseSlashCommands(raw: unknown): SlashCommand[] {
  const o = asObj(raw);
  if (!o.available || !Array.isArray(o.commands)) return [];
  const out: SlashCommand[] = [];
  for (const c of o.commands) {
    const co = asObj(c);
    const name = asStr(co.name).trim().replace(/^\/+/, '');
    if (!name) continue;
    out.push({
      name,
      description: sanitizeSingleLine(asStr(co.description)),
      kind: asStr(co.kind) || undefined,
    });
  }
  return out;
}

export function parseWorkspaceFiles(raw: unknown): WorkspaceFile[] {
  const files = asObj(raw).files;
  if (!Array.isArray(files)) return [];
  return files
    .map((f) => {
      const fo = asObj(f);
      const rel = asStr(fo.relative_path).trim();
      if (!rel) return null;
      return {
        name: sanitizeSingleLine(asStr(fo.name) || rel),
        relativePath: rel,
      };
    })
    .filter((x): x is WorkspaceFile => x !== null);
}

export function parseGitStatus(raw: unknown): GitStatus {
  const o = asObj(raw);
  const parseFiles = (arr: unknown): GitFileEntry[] =>
    Array.isArray(arr)
      ? arr.map((item) => {
          const f = asObj(item);
          return {
            path: asStr(f.path),
            oldPath: asStr(f.old_path),
            status: asStr(f.status) || 'M',
            staged: Boolean(f.staged),
            untracked: Boolean(f.untracked),
            added: asNum(f.added) ?? 0,
            removed: asNum(f.removed) ?? 0,
            binary: Boolean(f.binary),
          };
        })
      : [];
  return {
    isRepo: Boolean(o.is_repo),
    unsupportedReason: asStr(o.unsupported_reason),
    repoRoot: asStr(o.repo_root),
    branch: asStr(o.branch),
    headOid: asStr(o.head_oid),
    upstream: asStr(o.upstream),
    ahead: asNum(o.ahead) ?? 0,
    behind: asNum(o.behind) ?? 0,
    detached: Boolean(o.detached),
    unborn: Boolean(o.unborn),
    operationState: asStr(o.operation_state),
    stagedFiles: parseFiles(o.staged_files),
    unstagedFiles: parseFiles(o.unstaged_files),
    totalFiles: asNum(o.total_files) ?? 0,
    stashCount: asNum(o.stash_count) ?? 0,
    busyReason: asStr(o.busy_reason),
  };
}

export function parseGitBranches(raw: unknown): GitBranch[] {
  const branches = asObj(raw).branches;
  if (!Array.isArray(branches)) return [];
  return branches.map((b) => {
    const bo = asObj(b);
    return {
      name: asStr(bo.name),
      current: Boolean(bo.current),
      upstream: asStr(bo.upstream),
      ahead: asNum(bo.ahead) ?? 0,
      behind: asNum(bo.behind) ?? 0,
    };
  });
}

export function parseCheckpointsList(raw: unknown): CheckpointItem[] {
  const items = asObj(raw).checkpoints ?? asObj(raw).data;
  if (!Array.isArray(items)) return [];
  return items.map((c) => {
    const co = asObj(c);
    return {
      id: asStr(co.id),
      threadId: asStr(co.thread_id),
      turnId: asStr(co.turn_id),
      kind: asStr(co.kind),
      summary: sanitizeSingleLine(asStr(co.summary)),
      createdAt: asStr(co.created_at),
      skippedLargeFiles: asNum(co.skipped_large_files),
    };
  });
}

export function parseCheckpointPreview(raw: unknown): CheckpointPreview {
  const o = asObj(raw);
  const paths = Array.isArray(o.paths)
    ? o.paths.map((p) => {
        const po = asObj(p);
        return { path: asStr(po.path), status: asStr(po.status) };
      })
    : [];
  return {
    checkpointId: asStr(o.checkpoint_id),
    filesAdded: asNum(o.files_added) ?? 0,
    filesModified: asNum(o.files_modified) ?? 0,
    filesDeleted: asNum(o.files_deleted) ?? 0,
    paths,
    busy: Boolean(o.busy),
    busyReason: asStr(o.busy_reason),
    conflictPath: asStr(o.conflict_path),
  };
}

function parseEpochMs(val: unknown): number {
  if (typeof val === 'number') return normalizeTimestampMs(val);
  if (typeof val === 'string' && val.trim()) {
    const num = Number(val);
    if (Number.isFinite(num) && num > 0) return normalizeTimestampMs(num);
    const parsed = Date.parse(val);
    return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
  }
  return 0;
}

function parseOrchestratorTokenUsage(raw: unknown): OrchestratorTokenUsage | undefined {
  const tuObj = raw && typeof raw === 'object' ? asObj(raw) : null;
  if (!tuObj) return undefined;
  return {
    inputTokens: asNum(tuObj.input_tokens),
    cachedInputTokens: asNum(tuObj.cached_input_tokens),
    outputTokens: asNum(tuObj.output_tokens),
    reasoningTokens: asNum(tuObj.reasoning_tokens),
    totalTokens: asNum(tuObj.total_tokens),
    estimated: typeof tuObj.estimated === 'boolean' ? tuObj.estimated : undefined,
  };
}

export function isOrchestratorRunActive(status: string): boolean {
  return (
    status === 'pending' ||
    status === 'running' ||
    status === 'waiting_decision' ||
    status.startsWith('awaiting_')
  );
}

export function isOrchestratorRunTerminal(status: string): boolean {
  return status === 'completed' || status === 'failed' || status === 'cancelled';
}

export function parseOrchestratorRun(raw: unknown): OrchestratorRun | null {
  const unwrapped = asObj(raw);
  const ro = unwrapped.run && typeof unwrapped.run === 'object' ? asObj(unwrapped.run) : unwrapped;
  const id = asStr(ro.id).trim();
  if (!id) return null;
  const steps: OrchestratorStep[] = Array.isArray(ro.steps)
    ? ro.steps.map((s) => {
        const so = asObj(s);
        const atts = Array.isArray(so.attachments)
          ? so.attachments
              .map((a) => {
                const ao = asObj(a);
                const p = asStr(ao.path).trim();
                if (!p) return null;
                return { path: p, kind: asStr(ao.kind).toLowerCase() === 'image' ? 'image' : 'file' };
              })
              .filter((x): x is { path: string; kind: string } => x !== null)
          : undefined;
        return {
          id: asStr(so.id),
          role: asStr(so.role),
          round: asNum(so.round),
          agent: asStr(so.agent),
          agentLabel: sanitizeSingleLine(asStr(so.agent_label)),
          accountId: asStr(so.account_id) || undefined,
          accountLabel: sanitizeSingleLine(asStr(so.account_label)) || undefined,
          model: sanitizeSingleLine(asStr(so.model)) || undefined,
          effort: sanitizeSingleLine(asStr(so.effort)) || undefined,
          threadId: asStr(so.thread_id).trim() || undefined,
          turnId: asStr(so.turn_id).trim() || undefined,
          worktreePath: asStr(so.worktree_path).trim() || undefined,
          reusedThread: typeof so.reused_thread === 'boolean' ? so.reused_thread : undefined,
          status: asStr(so.status),
          verdict: sanitizeSingleLine(asStr(so.verdict)),
          summary: sanitizeUiText(asStr(so.summary)),
          output: sanitizeUiText(asStr(so.output)) || undefined,
          error: sanitizeSingleLine(asStr(so.error)),
          attachments: atts && atts.length > 0 ? atts : undefined,
          usage: parseOrchestratorTokenUsage(so.usage),
          startedAt: parseEpochMs(so.started_at) || undefined,
          finishedAt: parseEpochMs(so.finished_at) || undefined,
        };
      })
    : [];
  const briefObj = ro.brief && typeof ro.brief === 'object' ? asObj(ro.brief) : null;
  const brief: OrchestratorHandoffBrief | undefined = briefObj
    ? {
        sourceThreadId: asStr(briefObj.source_thread_id).trim() || undefined,
        sourceAgent: asStr(briefObj.source_agent).trim() || undefined,
        sourceTitle: sanitizeSingleLine(asStr(briefObj.source_title)) || undefined,
        goal: sanitizeUiText(asStr(briefObj.goal)) || undefined,
        planSummary: sanitizeUiText(asStr(briefObj.plan_summary)) || undefined,
        skipPlanner: typeof briefObj.skip_planner === 'boolean' ? briefObj.skip_planner : undefined,
      }
    : undefined;
  const rtRaw = ro.role_threads && typeof ro.role_threads === 'object' ? asObj(ro.role_threads) : null;
  let roleThreads: Record<string, { threadId: string; agent: string }> | undefined;
  if (rtRaw) {
    const outRT: Record<string, { threadId: string; agent: string }> = {};
    for (const [roleKey, rawVal] of Object.entries(rtRaw)) {
      const rto = asObj(rawVal);
      const tid = asStr(rto.thread_id).trim();
      if (tid) outRT[roleKey] = { threadId: tid, agent: asStr(rto.agent).trim() };
    }
    if (Object.keys(outRT).length > 0) roleThreads = outRT;
  }
  const pgObj = ro.pending_gate && typeof ro.pending_gate === 'object' ? asObj(ro.pending_gate) : null;
  const pendingGate = pgObj && asStr(pgObj.gate)
    ? {
        gate: asStr(pgObj.gate),
        stepId: asStr(pgObj.step_id) || undefined,
        title: sanitizeSingleLine(asStr(pgObj.title) || asStr(pgObj.gate)),
        summary: sanitizeUiText(asStr(pgObj.summary)) || undefined,
        resumeStage: asStr(pgObj.resume_stage) || undefined,
        resumeRound: asNum(pgObj.resume_round),
        resumeFeedback: sanitizeUiText(asStr(pgObj.resume_feedback)) || undefined,
        promptedAt: parseEpochMs(pgObj.prompted_at) || undefined,
      }
    : undefined;
  const createdAt = parseEpochMs(ro.created_at) || undefined;
  const updatedAt = parseEpochMs(ro.updated_at) || undefined;
  const finishedAt = parseEpochMs(ro.finished_at) || undefined;
  return {
    id,
    conversationId: asStr(ro.conversation_id) || undefined,
    sourceThreadId: asStr(ro.source_thread_id).trim() || undefined,
    sourceAgent: asStr(ro.source_agent).trim() || undefined,
    entryMode: asStr(ro.entry_mode).trim() || undefined,
    projectId: asStr(ro.project_id).trim() || undefined,
    title: sanitizeSingleLine(asStr(ro.title)),
    goal: sanitizeUiText(asStr(ro.goal)),
    status: asStr(ro.status),
    currentStepId: asStr(ro.current_step_id).trim() || undefined,
    maxReviewRounds: asNum(ro.max_review_rounds),
    reviewRound: asNum(ro.review_round),
    workspace: asStr(ro.workspace),
    worktreeIsolation: typeof ro.worktree_isolation === 'boolean' ? ro.worktree_isolation : undefined,
    worktreePath: asStr(ro.worktree_path) || undefined,
    worktreeBranch: sanitizeSingleLine(asStr(ro.worktree_branch)) || undefined,
    worktreeFallbackNote: sanitizeSingleLine(asStr(ro.worktree_fallback_note)) || undefined,
    requirePlanApproval: typeof ro.require_plan_approval === 'boolean' ? ro.require_plan_approval : undefined,
    requireDeployApproval: typeof ro.require_deploy_approval === 'boolean' ? ro.require_deploy_approval : undefined,
    skipDeployer: typeof ro.skip_deployer === 'boolean' ? ro.skip_deployer : undefined,
    reuseRoleThreads: typeof ro.reuse_role_threads === 'boolean' ? ro.reuse_role_threads : undefined,
    softTokenBudget: asNum(ro.soft_token_budget),
    budgetAlertCount: asNum(ro.budget_alert_count),
    brief,
    roleThreads,
    error: sanitizeSingleLine(asStr(ro.error)) || undefined,
    finalSummary: sanitizeUiText(asStr(ro.final_summary)) || undefined,
    planText: sanitizeUiText(asStr(ro.plan_text)) || undefined,
    pendingGate,
    tokenUsage: parseOrchestratorTokenUsage(ro.token_usage),
    createdAt,
    updatedAt,
    finishedAt,
    steps,
  };
}

export function sortOrchestratorRuns(runs: OrchestratorRun[]): OrchestratorRun[] {
  return [...runs].sort((a, b) => {
    const bt = (b.updatedAt || b.createdAt || 0);
    const at = (a.updatedAt || a.createdAt || 0);
    if (bt !== at) return bt - at;
    return a.id.localeCompare(b.id);
  });
}

export function upsertOrchestratorRun(prev: OrchestratorRun[], upd: OrchestratorRun): OrchestratorRun[] {
  const idx = prev.findIndex((r) => r.id === upd.id);
  const merged = idx < 0 ? [upd, ...prev] : prev.map((r, i) => (i === idx ? upd : r));
  return sortOrchestratorRuns(merged);
}

export function extractOrchestratorStepThreadIds(runs: OrchestratorRun[]): Set<string> {
  const hidden = new Set<string>();
  const protectedSources = new Set<string>();
  for (const r of runs) {
    const src = (r.sourceThreadId || r.brief?.sourceThreadId || '').trim();
    if (src) protectedSources.add(src);
    for (const s of r.steps) {
      const tid = (s.threadId || '').trim();
      if (tid) hidden.add(tid);
    }
    if (r.roleThreads) {
      for (const rt of Object.values(r.roleThreads)) {
        const tid = (rt.threadId || '').trim();
        if (tid) hidden.add(tid);
      }
    }
  }
  for (const src of protectedSources) {
    hidden.delete(src);
  }
  return hidden;
}

export function filterSidebarSessions(sessions: SessionItem[], runs: OrchestratorRun[]): SessionItem[] {
  if (runs.length === 0) return sessions;
  const hidden = extractOrchestratorStepThreadIds(runs);
  if (hidden.size === 0) return sessions;
  return sessions.filter((s) => !hidden.has(s.id));
}

export function parseOrchestratorRuns(raw: unknown): OrchestratorRun[] {
  const data = asObj(raw).data;
  if (!Array.isArray(data)) return [];
  const out: OrchestratorRun[] = [];
  for (const r of data) {
    const parsed = parseOrchestratorRun(r);
    if (parsed) out.push(parsed);
  }
  return sortOrchestratorRuns(out);
}

export type OrchestratorStageState = 'done' | 'active' | 'gate' | 'failed' | 'pending';

export function computePipelineStageStates(
  run: OrchestratorRun,
): Array<{ role: OrchestratorRoleKey; state: OrchestratorStageState }> {
  let lastUserIdx = -1;
  for (let i = run.steps.length - 1; i >= 0; i--) {
    if (run.steps[i].role === 'user') {
      lastUserIdx = i;
      break;
    }
  }
  const activeSteps = lastUserIdx >= 0 ? run.steps.slice(lastUserIdx + 1) : run.steps;
  const isTerminal = isOrchestratorRunTerminal(run.status);

  const stageFor = (roleKey: OrchestratorRoleKey): OrchestratorStageState => {
    const roleSteps = activeSteps.filter((s) => s.role === roleKey);
    const latest = roleSteps[roleSteps.length - 1];
    if (roleKey === 'planner' && run.brief?.skipPlanner && roleSteps.length === 0) return 'done';
    if (roleKey === 'planner' && run.status === 'awaiting_plan_approval') return 'gate';
    if (roleKey === 'deployer' && run.status === 'awaiting_deploy_approval') return 'gate';
    if (!latest) return 'pending';
    if (latest.status === 'running' || latest.status === 'waiting_decision') return 'active';
    if (latest.status === 'failed') return 'failed';
    if (latest.status === 'completed' || latest.status === 'skipped') {
      if (roleKey === 'reviewer' && latest.verdict === 'changes_requested' && !isTerminal) {
        return 'pending';
      }
      return 'done';
    }
    return 'pending';
  };

  const stages: Array<{ role: OrchestratorRoleKey; state: OrchestratorStageState }> = [];
  const plannerStepsExist = activeSteps.some((s) => s.role === 'planner');
  if (!run.brief?.skipPlanner || plannerStepsExist) {
    stages.push({ role: 'planner', state: stageFor('planner') });
  }
  stages.push({ role: 'implementer', state: stageFor('implementer') });
  stages.push({ role: 'reviewer', state: stageFor('reviewer') });
  const deployerStepsExist = activeSteps.some((s) => s.role === 'deployer');
  if (!run.skipDeployer || deployerStepsExist) {
    stages.push({ role: 'deployer', state: stageFor('deployer') });
  }
  return stages;
}

export function formatCompactTokens(tokens: number, estimated = false): string {
  const safe = Math.max(0, Math.round(tokens));
  const prefix = estimated ? '~' : '';
  if (safe >= 1_000_000) {
    const tenths = Math.floor((safe + 50_000) / 100_000);
    return `${prefix}${tenths % 10 === 0 ? `${Math.floor(tenths / 10)}M` : `${(tenths / 10).toFixed(1)}M`}`;
  }
  if (safe >= 1_000) {
    const tenths = Math.floor((safe + 50) / 100);
    if (tenths >= 10_000) {
      const mTenths = Math.floor((safe + 50_000) / 100_000);
      return `${prefix}${mTenths % 10 === 0 ? `${Math.floor(mTenths / 10)}M` : `${(mTenths / 10).toFixed(1)}M`}`;
    }
    return `${prefix}${tenths % 10 === 0 ? `${Math.floor(tenths / 10)}k` : `${(tenths / 10).toFixed(1)}k`}`;
  }
  return `${prefix}${safe}`;
}

export function orchestratorStepFileWorkspace(run: OrchestratorRun, step?: OrchestratorStep): string {
  return step?.worktreePath || run.worktreePath || run.workspace;
}

export function orchStatusTone(status: string): 'danger' | 'plan' | 'warning' | 'success' | 'accent' {
  if (status === 'failed' || status === 'cancelled') return 'danger';
  if (status === 'awaiting_plan_approval') return 'plan';
  if (status === 'awaiting_budget_approval' || status === 'waiting_decision') return 'warning';
  if (status === 'completed' || status === 'awaiting_deploy_approval') return 'success';
  return 'accent';
}

export function formatOrchStatusLabel(status: string): string {
  switch (status) {
    case 'pending':
      return 'Pending';
    case 'running':
      return 'Running';
    case 'waiting_decision':
      return 'Waiting decision';
    case 'awaiting_plan_approval':
      return 'Approve plan';
    case 'awaiting_deploy_approval':
      return 'Approve deploy';
    case 'awaiting_budget_approval':
      return 'Budget check';
    case 'completed':
      return 'Completed';
    case 'failed':
      return 'Failed';
    case 'cancelled':
      return 'Cancelled';
    default:
      return status || 'Pending';
  }
}

export function parseOrchestratorConfig(raw: unknown): OrchestratorConfig {
  const o = asObj(raw);
  const rawRoles = Array.isArray(o.roles) ? o.roles : [];
  const roles: OrchestratorResolvedRole[] = rawRoles.map((item) => {
    const r = asObj(item);
    return {
      role: asStr(r.role),
      agent: asStr(r.agent),
      agentLabel: sanitizeSingleLine(asStr(r.agent_label)) || undefined,
      accountId: asStr(r.account_id) || 'default',
      accountLabel: sanitizeSingleLine(asStr(r.account_label)) || undefined,
      model: sanitizeSingleLine(asStr(r.model)) || undefined,
      effort: sanitizeSingleLine(asStr(r.effort)) || undefined,
      ready: Boolean(r.ready),
      reason: sanitizeSingleLine(asStr(r.reason)) || undefined,
      isDefault: Boolean(r.is_default),
    };
  });
  return {
    version: asNum(o.version) ?? 1,
    roles,
    worktreeIsolation: Boolean(o.worktree_isolation),
    requirePlanApproval: Boolean(o.require_plan_approval),
    requireDeployApproval: Boolean(o.require_deploy_approval),
    reuseRoleThreads: o.reuse_role_threads === undefined ? true : Boolean(o.reuse_role_threads),
    softTokenBudget: asNum(o.soft_token_budget) ?? 0,
  };
}

export function parseAccountSummaries(raw: unknown): AgentAccountSummary[] {
  const data = asObj(raw).data;
  if (!Array.isArray(data)) return [];
  const out: AgentAccountSummary[] = [];
  for (const item of data) {
    const o = asObj(item);
    const agent = asStr(o.agent).trim();
    if (!agent) continue;
    const rawAccounts = Array.isArray(o.accounts) ? o.accounts : [];
    const accounts: AccountOption[] = rawAccounts
      .map((a) => {
        const ao = asObj(a);
        return {
          id: asStr(ao.id),
          label: sanitizeSingleLine(asStr(ao.label) || asStr(ao.id)),
          active: Boolean(ao.active),
          ready: Boolean(ao.ready),
          authStatus: sanitizeSingleLine(asStr(ao.auth_status)) || undefined,
          authSummary: sanitizeSingleLine(asStr(ao.auth_summary)) || undefined,
          integration: sanitizeSingleLine(asStr(ao.integration)) || undefined,
          removable: Boolean(ao.removable),
          createdAt: asNum(ao.created_at),
        };
      })
      .filter((a) => Boolean(a.id));
    out.push({
      agent,
      label: sanitizeSingleLine(asStr(o.label) || agent),
      multiAccount: Boolean(o.multi_account),
      installed: Boolean(o.installed),
      ready: Boolean(o.ready),
      authStatus: sanitizeSingleLine(asStr(o.auth_status)),
      authSummary: sanitizeSingleLine(asStr(o.auth_summary)) || undefined,
      reason: sanitizeSingleLine(asStr(o.reason)) || undefined,
      activeAccountId: asStr(o.active_account_id) || undefined,
      activeAccountLabel: sanitizeSingleLine(asStr(o.active_account_label)) || undefined,
      note: sanitizeUiText(asStr(o.note)) || undefined,
      accounts,
    });
  }
  return out;
}

export function parseLoginStartResult(raw: unknown): AccountLoginSession {
  const o = asObj(raw);
  return {
    loginId: asStr(o.login_id) || undefined,
    mode: asStr(o.mode) || 'unsupported',
    agent: asStr(o.agent),
    accountId: asStr(o.account_id) || 'default',
    verificationUrl: sanitizeHttpUrl(asStr(o.verification_url)) || undefined,
    userCode: sanitizeSingleLine(asStr(o.user_code)) || undefined,
    expiresInSec: asNum(o.expires_in_sec),
    command: sanitizeSingleLine(asStr(o.command)) || undefined,
    note: sanitizeUiText(asStr(o.note)) || undefined,
  };
}

export function parseAccountLoginUpdate(raw: unknown): AccountLoginUpdateEvent | null {
  const o = asObj(raw);
  const loginId = asStr(o.login_id).trim();
  const status = asStr(o.status).trim();
  if (!loginId && !status) return null;
  return {
    loginId,
    agent: asStr(o.agent),
    accountId: asStr(o.account_id),
    status,
    error: sanitizeSingleLine(asStr(o.error)) || undefined,
  };
}

export function parseGitStashes(raw: unknown): GitStashEntry[] {
  const stashes = asObj(raw).stashes;
  if (!Array.isArray(stashes)) return [];
  const out: GitStashEntry[] = [];
  for (const s of stashes) {
    const so = asObj(s);
    const ref = sanitizeSingleLine(asStr(so.ref));
    if (!ref) continue;
    out.push({
      ref,
      message: sanitizeSingleLine(asStr(so.message) || ref),
      createdAt: sanitizeSingleLine(asStr(so.created_at)) || undefined,
    });
  }
  return out;
}

export function parseHostUpdateCheck(raw: unknown): HostUpdateCheck {
  const o = asObj(raw);
  return {
    currentVersion: sanitizeSingleLine(asStr(o.current_version)),
    latestVersion: sanitizeSingleLine(asStr(o.latest_version)),
    updateAvailable: Boolean(o.update_available),
    isDevBuild: Boolean(o.is_dev_build),
    prerelease: Boolean(o.prerelease),
    releaseUrl: sanitizeHttpUrl(asStr(o.release_url)),
    publishedAt: sanitizeSingleLine(asStr(o.published_at)) || undefined,
    releaseNotes: sanitizeUiText(asStr(o.release_notes)) || undefined,
    assetName: sanitizeSingleLine(asStr(o.asset_name)) || undefined,
    assetSize: asNum(o.asset_size),
    reloadSupported: Boolean(o.reload_supported),
  };
}

export function parseHostUpdateApplyResult(raw: unknown): HostUpdateApplyResult {
  const o = asObj(raw);
  return {
    updated: Boolean(o.updated),
    currentVersion: sanitizeSingleLine(asStr(o.current_version)),
    targetVersion: sanitizeSingleLine(asStr(o.target_version)),
    installDir: sanitizeSingleLine(asStr(o.install_dir)),
    assetName: sanitizeSingleLine(asStr(o.asset_name)),
    sha256: sanitizeSingleLine(asStr(o.sha256)),
    prerelease: Boolean(o.prerelease),
    releaseUrl: sanitizeHttpUrl(asStr(o.release_url)) || undefined,
    reloadSupported: Boolean(o.reload_supported),
    reloadArmed: Boolean(o.reload_armed),
    reloadNote: sanitizeUiText(asStr(o.reload_note)) || undefined,
  };
}

export function parseGoal(raw: unknown): SessionGoal | null {
  const g = asObj(raw).goal;
  if (!g || typeof g !== 'object') return null;
  const go = asObj(g);
  const objective = sanitizeUiText(asStr(go.objective)).trim();
  if (!objective) return null;
  return {
    objective,
    status: asStr(go.status) || 'active',
    tokenBudget: asNum(go.tokenBudget) ?? asNum(go.token_budget) ?? null,
    tokensUsed: asNum(go.tokensUsed) ?? asNum(go.tokens_used),
  };
}

/** Formats durations < 60s as `Xs` and >= 60s as `Xm Ys` (matching Android `formatWorkDuration`). */
export function formatWorkDuration(ms: number): string {
  const totalSec = Math.max(0, Math.floor(ms / 1000));
  if (totalSec < 60) return `${totalSec}s`;
  return `${Math.floor(totalSec / 60)}m ${totalSec % 60}s`;
}

/** Resolves authoritative active turn start timestamp (ms) from a `threads/read` response. */
export function resolveActiveTurnStartedAt(readRes: Record<string, unknown>, now = Date.now()): number {
  const turnId = asStr(readRes.active_turn_id).trim();
  const isActive = Boolean(turnId) || readRes.active_turn === true;
  if (!isActive) return 0;

  const topElapsed = asNum(readRes.active_turn_elapsed_ms);
  if (topElapsed !== undefined && topElapsed > 0) {
    return Math.max(0, now - Math.round(topElapsed));
  }

  const msgs = Array.isArray(readRes.messages) ? readRes.messages : [];
  const matchesTurn = (m: Record<string, unknown>): boolean => {
    const mTurnId = asStr(m.turn_id).trim();
    const status = asStr(m.status).trim();
    const turnStatus = asStr(m.turn_status).trim();
    return Boolean((turnId && mTurnId === turnId) || status === 'inProgress' || turnStatus === 'inProgress');
  };
  const extractStart = (m: Record<string, unknown>): number => {
    const elapsed = asNum(m.elapsed_ms);
    if (elapsed !== undefined && elapsed > 0) {
      return Math.max(0, now - Math.round(elapsed));
    }
    const startedAt = normalizeTimestampMs(m.started_at_ms);
    return startedAt > 0 ? startedAt : 0;
  };

  let fallback = 0;
  for (const item of msgs) {
    const m = asObj(item);
    if (!matchesTurn(m)) continue;
    const candidate = extractStart(m);
    if (candidate <= 0) continue;
    if (asStr(m.role).trim() === 'user') return candidate;
    fallback = candidate;
  }
  return fallback > 0 ? fallback : now;
}

/** Returns true when at least one message renders visibly outside collapsed activity steps. */
export function hasVisibleConversationMessages(msgs: ChatMessage[]): boolean {
  return msgs.some(
    (m) =>
      m.role === 'user' ||
      m.role === 'system' ||
      m.role === 'error' ||
      m.text.trim().length > 0 ||
      m.attachments.length > 0,
  );
}

/** Extracts an optional turn start timestamp (ms) from a `turn/started` event payload. */
export function resolveTurnStartedAtFromEvent(params: Record<string, unknown>, now = Date.now()): number {
  const elapsed = asNum(params.elapsed_ms);
  if (elapsed !== undefined && elapsed > 0) {
    return Math.max(0, now - Math.round(elapsed));
  }
  const turnObj = asObj(params.turn);
  return normalizeTimestampMs(params.started_at_ms, params.started_at, turnObj.startedAt, turnObj.started_at_ms);
}
