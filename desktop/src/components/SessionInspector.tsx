import { useEffect, useMemo, useState } from 'react';
import { Loader2, Target, Trash2 } from 'lucide-react';
import { ChatGlyph } from './icons/ChatGlyph';
import { SessionInsightsCard } from './SessionInsightsCard';
import { QuotaWindowBar, fmtCompactTokens } from './UsagePopover';
import { Skeleton } from './Skeleton';
import type { Dict } from '../i18n/strings';
import {
  DEFAULT_VISIBLE_FINISHED_SUBAGENTS,
  applySubagentConnectionState,
  formatEffortLabel,
  isActiveSubagentStatus,
  partitionSubagents,
  permissionProfileLabel,
} from '../lib/parsers';
import type { AgentInfo, ChatMessage, SessionGoal, SessionPermissionState, SessionUsage, SubagentFilter, SubagentItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const EMPTY_MESSAGES: ChatMessage[] = [];

function subagentStatusText(status: string, t: Dict): string {
  switch (status.trim().toLowerCase()) {
    case 'pendinginit':
      return t.subagentStatusStarting;
    case 'running':
    case 'inprogress':
    case 'in_progress':
    case 'started':
      return t.subagentStatusRunning;
    case 'completed':
      return t.subagentStatusCompleted;
    case 'invocationcompleted':
      return t.subagentStatusInvocationCompleted;
    case 'errored':
    case 'failed':
    case 'error':
      return t.subagentStatusError;
    case 'interrupted':
      return t.subagentStatusInterrupted;
    case 'shutdown':
      return t.subagentStatusStopped;
    case 'notfound':
      return t.subagentStatusUnavailable;
    default:
      return t.subagentStatusUnknown;
  }
}

interface SessionInspectorProps {
  t: Dict;
  client: ModexWSClient | null;
  connected?: boolean;
  activeThreadId: string;
  activeAgent: string;
  activeWorkspace: string;
  activeModel: string;
  activeEffort: string;
  activeMode: string;
  permissionState: SessionPermissionState | null;
  agents: AgentInfo[];
  subagents?: SubagentItem[];
  messages?: ChatMessage[];
  usage: SessionUsage | null;
  loadingUsage?: boolean;
  goal: SessionGoal | null;
  onGoalChanged: (next: SessionGoal | null) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function SessionInspector({
  t,
  client,
  connected = true,
  activeThreadId,
  activeAgent,
  activeWorkspace,
  activeModel,
  activeEffort,
  activeMode,
  permissionState,
  agents,
  subagents = [],
  messages = EMPTY_MESSAGES,
  usage,
  loadingUsage = false,
  goal,
  onGoalChanged,
  onToast,
}: SessionInspectorProps) {
  const [goalDraft, setGoalDraft] = useState(goal?.objective ?? '');
  const [savingGoal, setSavingGoal] = useState(false);
  const [subagentFilter, setSubagentFilter] = useState<SubagentFilter>('all');
  const [showAllFinishedSubagents, setShowAllFinishedSubagents] = useState(false);

  useEffect(() => {
    setGoalDraft(goal?.objective ?? '');
  }, [goal?.objective, activeThreadId]);

  useEffect(() => {
    setSubagentFilter('all');
    setShowAllFinishedSubagents(false);
  }, [activeThreadId]);

  const effectiveSubagents = useMemo(
    () => applySubagentConnectionState(subagents, connected),
    [subagents, connected],
  );
  const subagentPartition = useMemo(
    () => partitionSubagents(effectiveSubagents, subagentFilter, showAllFinishedSubagents, DEFAULT_VISIBLE_FINISHED_SUBAGENTS),
    [effectiveSubagents, subagentFilter, showAllFinishedSubagents],
  );

  const agInfo = agents.find((a) => a.id === activeAgent);
  const supportsGoals = Boolean(activeThreadId) && (agInfo?.capabilities.includes('goals') ?? false);

  const ctxPct =
    usage?.contextTokens && usage?.contextWindow && usage.contextWindow > 0
      ? Math.min(100, Math.round((usage.contextTokens / usage.contextWindow) * 100))
      : null;

  const saveGoal = async () => {
    const obj = goalDraft.trim();
    if (!client || !activeThreadId || !obj) return;
    setSavingGoal(true);
    try {
      await client.call('threads/goal/set', {
        thread_id: activeThreadId,
        workspace: activeWorkspace,
        objective: obj,
        status: 'active',
      });
      onGoalChanged({ objective: obj, status: 'active', tokenBudget: goal?.tokenBudget, tokensUsed: goal?.tokensUsed });
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed setting goal', true);
    } finally {
      setSavingGoal(false);
    }
  };

  const clearGoal = async () => {
    if (!client || !activeThreadId) return;
    setSavingGoal(true);
    try {
      await client.call('threads/goal/clear', {
        thread_id: activeThreadId,
        workspace: activeWorkspace,
      });
      setGoalDraft('');
      onGoalChanged(null);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed clearing goal', true);
    } finally {
      setSavingGoal(false);
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div className="mx-card">
        <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>{t.sessionInfoTitle}</div>
        {activeThreadId ? (
          <div style={{ display: 'grid', gridTemplateColumns: '84px 1fr', gap: '5px 8px', fontSize: 12 }}>
            <span style={{ color: 'var(--mx-subtext)' }}>{t.agentLabel}</span>
            <span>{agInfo?.label || activeAgent}</span>
            <span style={{ color: 'var(--mx-subtext)' }}>{t.modelLabel}</span>
            <span className="mono" style={{ wordBreak: 'break-all' }}>{activeModel || '—'}</span>
            <span style={{ color: 'var(--mx-subtext)' }}>{t.modeLabel}</span>
            <span style={{ color: activeMode === 'plan' ? 'var(--mx-plan)' : 'var(--mx-text)', fontWeight: 500 }}>
              {activeMode || 'default'}
            </span>
            {activeEffort && (
              <>
                <span style={{ color: 'var(--mx-subtext)' }}>{t.effortLabel}</span>
                <span>{formatEffortLabel(activeEffort)}</span>
              </>
            )}
            {permissionState?.profile && (
              <>
                <span style={{ color: 'var(--mx-subtext)' }}>{t.permissionsLabel}</span>
                <span>
                  {permissionProfileLabel(permissionState.profile)}
                  {permissionState.approvalsReviewer ? ` · reviewer: ${permissionState.approvalsReviewer}` : ''}
                </span>
              </>
            )}
            <span style={{ color: 'var(--mx-subtext)' }}>ID</span>
            <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)', wordBreak: 'break-all' }}>
              {activeThreadId}
            </span>
          </div>
        ) : (
          <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>
            {t.sessionInfoEmpty}
          </div>
        )}
      </div>

      {activeThreadId && subagents.length > 0 && (
        <div className="mx-card" aria-label={t.subagentActivity}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
              {t.subagentActivity}
            </span>
            <span className="tabular" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
              {subagentPartition.totalCount}
            </span>
          </div>

          <div className="mx-seg" role="tablist" aria-label={t.subagentActivity}>
            {(
              [
                ['all', `${t.subagentsAll} (${subagentPartition.totalCount})`],
                ['running', `${t.subagentsRunning} (${subagentPartition.runningCount})`],
                ['done', `${t.subagentsDone} (${subagentPartition.doneCount})`],
              ] as Array<[SubagentFilter, string]>
            ).map(([id, label], tabIdx, arr) => (
              <button
                key={id}
                id={`mx-subagent-tab-${id}`}
                type="button"
                role="tab"
                tabIndex={subagentFilter === id ? 0 : -1}
                aria-selected={subagentFilter === id}
                aria-controls="mx-subagent-tabpanel"
                className={`mx-seg-item tabular ${subagentFilter === id ? 'active' : ''}`}
                style={{ flex: 1, minWidth: 0, justifyContent: 'center', padding: '0 4px', fontSize: 11, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}
                onClick={() => {
                  setSubagentFilter(id);
                  setShowAllFinishedSubagents(false);
                }}
                onKeyDown={(e) => {
                  let nextIdx = -1;
                  if (e.key === 'ArrowRight') nextIdx = (tabIdx + 1) % arr.length;
                  else if (e.key === 'ArrowLeft') nextIdx = (tabIdx - 1 + arr.length) % arr.length;
                  else if (e.key === 'Home') nextIdx = 0;
                  else if (e.key === 'End') nextIdx = arr.length - 1;
                  if (nextIdx >= 0) {
                    e.preventDefault();
                    setSubagentFilter(arr[nextIdx][0]);
                    setShowAllFinishedSubagents(false);
                  }
                }}
              >
                {label}
              </button>
            ))}
          </div>

          <div
            id="mx-subagent-tabpanel"
            role="tabpanel"
            aria-labelledby={`mx-subagent-tab-${subagentFilter}`}
            className="mx-subagent-tabpanel"
          >
          <div key={subagentFilter} className="mx-subagent-tabpanel-inner">
          {subagentPartition.visible.length === 0 ? (
            <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: 8, padding: '12px 6px', fontSize: 12, color: 'var(--mx-subtext)', textAlign: 'center' }}>
              <span>
                {subagentFilter === 'running' ? t.subagentsNoneRunning : t.subagentsNoneDone}
              </span>
              {subagentFilter === 'running' && subagentPartition.doneCount > 0 && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  onClick={() => {
                    setSubagentFilter('done');
                    setShowAllFinishedSubagents(false);
                  }}
                >
                  {t.subagentsShowDone.replace('{count}', String(subagentPartition.doneCount))}
                </button>
              )}
            </div>
          ) : (
            <div className="mx-subagent-list">
              {subagentPartition.visible.map((agent) => {
                const isRunning = isActiveSubagentStatus(agent.status);
                const isFailed = agent.status === 'errored' || agent.status === 'failed' || agent.status === 'error';
                const statusColor = isRunning ? 'var(--mx-accent)' : isFailed ? 'var(--mx-danger)' : 'var(--mx-subtext)';
                return (
                  <div key={agent.id} className="mx-subagent-row">
                    <span style={{ flexShrink: 0, display: 'inline-flex', alignItems: 'center' }}>
                      {isRunning ? (
                        <Loader2 size={13} className="mx-spin" style={{ color: 'var(--mx-accent)' }} />
                      ) : isFailed ? (
                        <ChatGlyph name="error" size={13} style={{ color: 'var(--mx-danger)' }} />
                      ) : (
                        <ChatGlyph name="check" size={13} style={{ color: 'var(--mx-success)' }} />
                      )}
                    </span>
                    <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={agent.label}>
                      {agent.label}
                    </span>
                    <span style={{ fontSize: 11, color: statusColor, flexShrink: 0 }}>
                      {subagentStatusText(agent.status, t)}
                    </span>
                  </div>
                );
              })}

              {(subagentPartition.hiddenCount > 0 || subagentPartition.canCollapse) && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  style={{ width: '100%', justifyContent: 'center', marginTop: 2 }}
                  onClick={() => setShowAllFinishedSubagents((v) => !v)}
                >
                  {subagentPartition.hiddenCount > 0
                    ? t.subagentsShowMore.replace('{count}', String(subagentPartition.hiddenCount))
                    : t.subagentsHideOlder}
                </button>
              )}
            </div>
          )}
          </div>
          </div>
        </div>
      )}

      {loadingUsage && !usage && activeThreadId ? (
        <div className="mx-card mx-skeleton-card" aria-busy="true" aria-label="Loading usage">
          <Skeleton width="54%" height={12} />
          {[0, 1].map((i) => (
            <div key={i} style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                <Skeleton width="44%" height={11} />
                <Skeleton width="30%" height={11} />
              </div>
              <Skeleton width="100%" height={6} radius={99} />
            </div>
          ))}
        </div>
      ) : usage && (
        <div className="mx-card">
          <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
            {t.contextWindow} & {t.quotaUsage}
          </div>

          {ctxPct !== null && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12 }}>
                <span>{t.contextWindow}</span>
                <span className="mono tabular">
                  {fmtCompactTokens(usage.contextTokens)} / {fmtCompactTokens(usage.contextWindow)} ({ctxPct}%)
                </span>
              </div>
              <div className="mx-progress-track">
                <div
                  className="mx-progress-fill"
                  style={{
                    width: `${ctxPct}%`,
                    background: ctxPct >= 85 ? 'var(--mx-danger)' : ctxPct >= 65 ? 'var(--mx-warning)' : 'var(--mx-accent)',
                  }}
                />
              </div>
            </div>
          )}

          {usage.groups.length > 0
            ? usage.groups.map((grp) => (
                <div key={grp.name} style={{ display: 'flex', flexDirection: 'column', gap: 5, paddingTop: 4 }}>
                  <div style={{ fontSize: 12, fontWeight: 600 }}>{grp.name}</div>
                  {grp.primary && <QuotaWindowBar label={t.quotaWindow5h} window={grp.primary} />}
                  {grp.secondary && <QuotaWindowBar label={t.quotaWindowWeekly} window={grp.secondary} />}
                </div>
              ))
            : (usage.primary || usage.secondary) && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  {usage.primary && <QuotaWindowBar label={t.quotaWindowPrimary} window={usage.primary} />}
                  {usage.secondary && <QuotaWindowBar label={t.quotaWindowSecondary} window={usage.secondary} />}
                </div>
              )}
        </div>
      )}

      {activeThreadId && (
        <SessionInsightsCard
          messages={messages}
          usage={usage}
          title={t.sessionInsightsTitle}
          emptyText={t.sessionInsightsEmpty}
          labels={{
            context: t.contextWindow,
            noWindowData: t.insightsNoWindowData,
            turns: t.insightsTurns,
            turnsCount: t.insightsTurnsCount,
            avg: t.insightsAvg,
            max: t.insightsMax,
            tools: t.insightsTools,
            failed: t.insightsFailed,
            active: t.insightsActive,
            diffFiles: t.insightsDiffFiles,
            fileSingular: t.insightsFileSingular,
            filePlural: t.insightsFilePlural,
            turnDurations: t.insightsTurnDurations,
            noTurnTimings: t.insightsNoTurnTimings,
            chartAria: t.insightsChartAria,
            turnBarTitle: t.insightsTurnBarTitle,
          }}
        />
      )}

      {supportsGoals && (
        <div className="mx-card">
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
              <Target size={13} style={{ color: 'var(--mx-accent)' }} />
              <span>{t.sessionGoal}</span>
            </span>
            {goal && (
              <button type="button" className="mx-btn mx-btn-sm" onClick={clearGoal} disabled={savingGoal}>
                <Trash2 size={12} />
                <span>{t.clearGoal}</span>
              </button>
            )}
          </div>

          {goal && (
            <div className="mx-subcard" style={{ fontSize: 12.5, padding: '6px 8px' }}>
              {goal.objective}
            </div>
          )}

          <div style={{ display: 'flex', gap: 6 }}>
            <input
              type="text"
              className="mx-input"
              style={{ height: 32, fontSize: 12.5 }}
              value={goalDraft}
              onChange={(e) => setGoalDraft(e.target.value)}
              placeholder={t.goalPlaceholder}
            />
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary"
              disabled={savingGoal || !goalDraft.trim()}
              onClick={saveGoal}
            >
              {t.setGoal}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
