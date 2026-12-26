import { useState } from 'react';
import { AlertTriangle, Check, ListChecks, ShieldAlert, Workflow, X } from 'lucide-react';
import { MarkdownText } from './MarkdownView';
import type { Dict } from '../i18n/strings';
import type { ParsedFileLink } from '../lib/fileLinks';
import type { DecisionItem, PendingPlanItem, QuestionItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface DecisionPanelProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  activeWorkspace: string;
  decisions: DecisionItem[];
  pendingPlan: PendingPlanItem | null;
  orchestratorSupported?: boolean;
  onRunPlanWithOrchestrator?: (planText: string) => void;
  onDecisionResolved: (decisionId: string) => void;
  onPlanResolved: (openedThreadId?: string) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

export function DecisionPanel({
  t,
  client,
  activeThreadId,
  activeWorkspace,
  decisions,
  pendingPlan,
  orchestratorSupported = false,
  onRunPlanWithOrchestrator,
  onDecisionResolved,
  onPlanResolved,
  onOpenPreviewLink,
  onOpenFileLink,
  onToast,
}: DecisionPanelProps) {
  const [busyId, setBusyId] = useState('');
  const [selectedMap, setSelectedMap] = useState<Record<string, string[]>>({});
  const [customMap, setCustomMap] = useState<Record<string, string>>({});

  const visibleDecision = decisions.find((d) => !activeThreadId || !d.threadId || d.threadId === activeThreadId) ?? decisions[0];

  const respondDecision = async (d: DecisionItem, result: Record<string, unknown>) => {
    if (!client) return;
    setBusyId(d.id);
    try {
      await client.call('decision/respond', { decision_id: d.id, result });
      onDecisionResolved(d.id);
      setSelectedMap({});
      setCustomMap({});
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Decision response failed', true);
    } finally {
      setBusyId('');
    }
  };

  const toggleChoice = (q: QuestionItem, submitVal: string) => {
    setSelectedMap((prev) => {
      const cur = prev[q.id] ?? [];
      if (q.multiSelect && !q.otherId) {
        const next = cur.includes(submitVal) ? cur.filter((x) => x !== submitVal) : [...cur, submitVal];
        return { ...prev, [q.id]: next };
      }
      return { ...prev, [q.id]: [submitVal] };
    });
    if (q.otherId) {
      setCustomMap((prev) => ({ ...prev, [q.id]: '' }));
    }
  };

  const submitQuestions = async (d: DecisionItem) => {
    const answers: Record<string, { answers: string[] }> = {};
    for (const q of d.questions) {
      const picked = selectedMap[q.id] ?? [];
      const custom = (customMap[q.id] ?? '').trim();
      if (picked.length === 0 && !custom) {
        onToast(`Answer required: ${q.header || q.question}`, true);
        return;
      }
      if (q.otherId) {
        if (custom) {
          answers[q.otherId] = { answers: [custom] };
        } else {
          answers[q.id] = { answers: [picked[0]] };
        }
      } else {
        const combined = custom ? [...picked, custom] : [...picked];
        answers[q.id] = { answers: combined };
      }
    }
    await respondDecision(d, { answers });
  };

  const respondPlan = async (action: 'implement' | 'fresh' | 'stay') => {
    if (!client || !pendingPlan) return;
    setBusyId('plan');
    try {
      const params: Record<string, unknown> = {
        thread_id: pendingPlan.threadId || activeThreadId,
        workspace: activeWorkspace,
        action,
      };
      if (pendingPlan.turnId) params.turn_id = pendingPlan.turnId;
      if (pendingPlan.itemId) params.item_id = pendingPlan.itemId;
      const res = await client.call<Record<string, unknown>>('plans/respond', params);
      const nextThread = typeof res.thread_id === 'string' && res.thread_id ? res.thread_id : undefined;
      onPlanResolved(nextThread && nextThread !== activeThreadId ? nextThread : undefined);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Plan action failed', true);
    } finally {
      setBusyId('');
    }
  };

  if (!visibleDecision && !pendingPlan) return null;

  return (
    <div className="mx-decision-wrap">
      {visibleDecision && (
        <div className="mx-decision-card">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <ShieldAlert size={16} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
            <strong style={{ fontSize: 13.5, flex: 1 }}>
              {visibleDecision.questions.length > 0 ? t.decisionQuestionTitle : t.decisionPermissionTitle}
            </strong>
            {decisions.length > 1 && (
              <span className="mx-pill tabular" style={{ height: 22, fontSize: 11 }}>
                {t.decisionQueuedCount.replace('{count}', String(decisions.length - 1))}
              </span>
            )}
          </div>

          {visibleDecision.reason && (
            <div style={{ fontSize: 13, color: 'var(--mx-subtext)' }}>{visibleDecision.reason}</div>
          )}

          {visibleDecision.command && (
            <div className="mx-codeblock" style={{ margin: 0 }}>
              <pre style={{ padding: '7px 10px' }}>
                <code>{visibleDecision.command}</code>
              </pre>
            </div>
          )}

          {visibleDecision.path && (
            <div className="mono" style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
              {visibleDecision.path}
            </div>
          )}

          {visibleDecision.questions.length > 0 ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              {visibleDecision.questions.map((q) => {
                const picked = selectedMap[q.id] ?? [];
                return (
                  <div key={q.id} style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    {q.header && (
                      <span style={{ fontSize: 11, fontWeight: 600, color: 'var(--mx-accent)', textTransform: 'uppercase' }}>
                        {q.header}
                      </span>
                    )}
                    <div style={{ fontSize: 13, fontWeight: 500 }}>{q.question}</div>
                    {q.options.length > 0 && (
                      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                        {q.options.map((opt) => {
                          const submitVal = opt.value || opt.label;
                          const isSelected = picked.includes(submitVal);
                          return (
                            <button
                              key={`${opt.label}-${submitVal}`}
                              type="button"
                              className={`mx-btn mx-btn-sm ${isSelected ? 'mx-btn-primary' : 'mx-btn-outlined'}`}
                              title={opt.description}
                              onClick={() => toggleChoice(q, submitVal)}
                            >
                              {isSelected && <Check size={12} />}
                              <span>{opt.label}</span>
                            </button>
                          );
                        })}
                      </div>
                    )}
                    {(q.options.length === 0 || q.allowOther !== false) && (
                      <input
                        type="text"
                        className="mx-input"
                        style={{ height: 32, fontSize: 12.5 }}
                        placeholder={q.options.length > 0 ? t.decisionOtherPlaceholder : t.decisionAnswerPlaceholder}
                        value={customMap[q.id] ?? ''}
                        onChange={(e) => {
                          const nextVal = e.target.value;
                          setCustomMap((prev) => ({ ...prev, [q.id]: nextVal }));
                          if (q.otherId && nextVal.trim()) {
                            setSelectedMap((prev) => ({ ...prev, [q.id]: [] }));
                          }
                        }}
                      />
                    )}
                  </div>
                );
              })}
              <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                {(visibleDecision.choices.includes('cancel') ||
                  visibleDecision.questions.some((q) => Boolean(q.otherId)) ||
                  visibleDecision.threadId.startsWith('agy:')) && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-outlined"
                    disabled={busyId === visibleDecision.id}
                    onClick={() => respondDecision(visibleDecision, { decision: 'cancel' })}
                  >
                    {t.cancel}
                  </button>
                )}
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-primary"
                  disabled={busyId === visibleDecision.id}
                  onClick={() => submitQuestions(visibleDecision)}
                >
                  {t.submitAnswer}
                </button>
              </div>
            </div>
          ) : (
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, flexWrap: 'wrap' }}>
              {visibleDecision.choices.includes('decline') && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-danger"
                  disabled={busyId === visibleDecision.id}
                  onClick={() => respondDecision(visibleDecision, { decision: 'decline' })}
                >
                  <X size={13} />
                  <span>{t.deny}</span>
                </button>
              )}
              {visibleDecision.choices.includes('cancel') && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  disabled={busyId === visibleDecision.id}
                  onClick={() => respondDecision(visibleDecision, { decision: 'cancel' })}
                >
                  {t.cancel}
                </button>
              )}
              {visibleDecision.choices.includes('accept') && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-primary"
                  disabled={busyId === visibleDecision.id}
                  onClick={() => respondDecision(visibleDecision, { decision: 'accept' })}
                >
                  <Check size={13} />
                  <span>{t.approveOnce}</span>
                </button>
              )}
              {visibleDecision.choices.includes('acceptForSession') && (
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  disabled={busyId === visibleDecision.id}
                  onClick={() => respondDecision(visibleDecision, { decision: 'acceptForSession' })}
                >
                  {t.approveSession}
                </button>
              )}
              {visibleDecision.choices.length === 0 && (
                <>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-danger"
                    disabled={busyId === visibleDecision.id}
                    onClick={() => respondDecision(visibleDecision, { decision: 'decline' })}
                  >
                    {t.deny}
                  </button>
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-primary"
                    disabled={busyId === visibleDecision.id}
                    onClick={() => respondDecision(visibleDecision, { decision: 'accept' })}
                  >
                    {t.approveOnce}
                  </button>
                </>
              )}
            </div>
          )}
        </div>
      )}

      {!visibleDecision && pendingPlan && (
        <div className="mx-decision-card plan">
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <ListChecks size={16} style={{ color: 'var(--mx-plan)' }} />
            <strong style={{ fontSize: 13.5, flex: 1 }}>{t.decisionPlanReadyTitle}</strong>
          </div>
          <div style={{ maxHeight: 220, overflowY: 'auto', fontSize: 13 }}>
            <MarkdownText
              text={pendingPlan.text}
              t={t}
              onOpenPreviewLink={onOpenPreviewLink}
              onOpenFileLink={onOpenFileLink}
            />
          </div>
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, flexWrap: 'wrap' }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={busyId === 'plan'}
              onClick={() => respondPlan('stay')}
            >
              {t.stayInPlan}
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-outlined"
              disabled={busyId === 'plan'}
              onClick={() => respondPlan('fresh')}
            >
              {t.freshChat}
            </button>
            {orchestratorSupported && onRunPlanWithOrchestrator && (
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={busyId === 'plan'}
                onClick={() => onRunPlanWithOrchestrator(pendingPlan.text)}
              >
                <Workflow size={13} style={{ color: 'var(--mx-accent)' }} />
                <span>{t.orchRunWithOrchestrator}</span>
              </button>
            )}
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-plan"
              disabled={busyId === 'plan'}
              onClick={() => respondPlan('implement')}
            >
              <AlertTriangle size={13} />
              <span>{t.implementPlan}</span>
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
