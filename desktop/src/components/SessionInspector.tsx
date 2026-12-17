import { useEffect, useState } from 'react';
import { Target, Trash2 } from 'lucide-react';
import { QuotaWindowBar, fmtCompactTokens } from './UsagePopover';
import { Skeleton } from './Skeleton';
import type { Dict } from '../i18n/strings';
import { formatEffortLabel, permissionProfileLabel } from '../lib/parsers';
import type { AgentInfo, SessionGoal, SessionPermissionState, SessionUsage } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface SessionInspectorProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  activeAgent: string;
  activeWorkspace: string;
  activeModel: string;
  activeEffort: string;
  activeMode: string;
  permissionState: SessionPermissionState | null;
  agents: AgentInfo[];
  usage: SessionUsage | null;
  loadingUsage?: boolean;
  goal: SessionGoal | null;
  onGoalChanged: (next: SessionGoal | null) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function SessionInspector({
  t,
  client,
  activeThreadId,
  activeAgent,
  activeWorkspace,
  activeModel,
  activeEffort,
  activeMode,
  permissionState,
  agents,
  usage,
  loadingUsage = false,
  goal,
  onGoalChanged,
  onToast,
}: SessionInspectorProps) {
  const [goalDraft, setGoalDraft] = useState(goal?.objective ?? '');
  const [savingGoal, setSavingGoal] = useState(false);

  useEffect(() => {
    setGoalDraft(goal?.objective ?? '');
  }, [goal?.objective, activeThreadId]);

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
        <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>Session Info</div>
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
            Select or start a session to inspect context, quotas, and goals.
          </div>
        )}
      </div>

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
                  {grp.primary && <QuotaWindowBar label="5h window" window={grp.primary} />}
                  {grp.secondary && <QuotaWindowBar label="Weekly" window={grp.secondary} />}
                </div>
              ))
            : (usage.primary || usage.secondary) && (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                  {usage.primary && <QuotaWindowBar label="Primary quota" window={usage.primary} />}
                  {usage.secondary && <QuotaWindowBar label="Secondary quota" window={usage.secondary} />}
                </div>
              )}
        </div>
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
            <div style={{ fontSize: 12.5, padding: '6px 8px', background: 'var(--mx-mantle)', borderRadius: 8, border: '1px solid var(--mx-hairline)' }}>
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
              placeholder="Define measurable objective…"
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
