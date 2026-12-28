import { useEffect, useMemo, useState } from 'react';
import { Clock, FolderGit2, Globe, MessageSquare, Workflow } from 'lucide-react';
import { AgentIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { ConfirmDialog } from './ConfirmDialog';
import { DecisionPanel } from './DecisionPanel';
import { MarkdownText } from './MarkdownView';
import type { ParsedFileLink } from '../lib/fileLinks';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import {
  computePipelineStageStates,
  formatCompactTokens,
  formatOrchStatusLabel,
  formatWorkDuration,
  isOrchestratorRunActive,
  isOrchestratorRunTerminal,
  orchStatusTone,
  orchestratorStepFileWorkspace,
} from '../lib/parsers';
import type {
  DecisionItem,
  OrchestratorRoleKey,
  OrchestratorRun,
  OrchestratorStep,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface OrchestratorViewProps {
  t: Dict;
  client: ModexWSClient | null;
  run: OrchestratorRun | null;
  loading: boolean;
  actionBusy: boolean;
  connected: boolean;
  decisions: DecisionItem[];
  previewSupported?: boolean;
  transparentComposer?: boolean;
  sendOnEnter?: boolean;
  onRefresh: () => void;
  onOpenRoles: () => void;
  onOpenPreview?: () => void;
  onOpenReference?: () => void;
  onOpenGit?: () => void;
  onOpenCheckpoints?: () => void;
  onBackToSourceChat?: (threadId: string) => void;
  onOpenStepThread: (threadId: string, agent: string, workspace: string) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  onApproveGate: (action: 'approve' | 'revise' | 'reject', feedback?: string) => Promise<void> | void;
  onCancelRun: () => Promise<void> | void;
  onRetryRun: () => Promise<void> | void;
  onSendFollowUp: (message: string, replan: boolean) => Promise<boolean>;
  onCleanupWorktree: () => Promise<void> | void;
  onDeleteRun?: () => Promise<boolean | void> | void;
  onDecisionResolved: (decisionId: string) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

const STAGE_LABEL: Record<OrchestratorRoleKey, string> = {
  planner: 'Plan',
  implementer: 'Implement',
  reviewer: 'Review',
  deployer: 'Deploy',
};

function toneColorVar(tone: ReturnType<typeof orchStatusTone>): string {
  switch (tone) {
    case 'danger':
      return 'var(--mx-danger)';
    case 'plan':
      return 'var(--mx-plan)';
    case 'warning':
      return 'var(--mx-warning)';
    case 'success':
      return 'var(--mx-success)';
    default:
      return 'var(--mx-accent)';
  }
}

function stepStatusDotColor(step: OrchestratorStep): string {
  if (step.status === 'failed') return 'var(--mx-danger)';
  if (step.status === 'waiting_decision') return 'var(--mx-warning)';
  if (step.status === 'running') return 'var(--mx-accent)';
  if (step.status === 'completed' && step.verdict === 'changes_requested') return 'var(--mx-caution)';
  if (step.status === 'completed' || step.status === 'skipped') return 'var(--mx-success)';
  return 'var(--mx-overlay)';
}

function roleDisplayTitle(role: string): string {
  if (!role) return 'Step';
  return role.charAt(0).toUpperCase() + role.slice(1);
}

export function OrchestratorView({
  t,
  client,
  run,
  loading,
  actionBusy,
  connected,
  decisions,
  previewSupported = false,
  transparentComposer = false,
  sendOnEnter = true,
  onRefresh,
  onOpenRoles,
  onOpenPreview,
  onOpenReference,
  onOpenGit,
  onOpenCheckpoints,
  onBackToSourceChat,
  onOpenStepThread,
  onOpenPreviewLink,
  onOpenFileLink,
  onApproveGate,
  onCancelRun,
  onRetryRun,
  onSendFollowUp,
  onCleanupWorktree,
  onDeleteRun,
  onDecisionResolved,
  onToast,
}: OrchestratorViewProps) {
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({});
  const [goalExpanded, setGoalExpanded] = useState(false);
  const [summaryCollapsed, setSummaryCollapsed] = useState(false);
  const [gateFeedback, setGateFeedback] = useState('');
  const [followUpText, setFollowUpText] = useState('');
  const [followUpReplan, setFollowUpReplan] = useState(false);
  const [confirmMode, setConfirmMode] = useState<'stop' | 'reject_gate' | 'cleanup' | 'delete' | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());

  const runId = run?.id ?? '';
  const gateKey = run?.pendingGate ? `${run.pendingGate.gate}:${run.pendingGate.promptedAt ?? 0}` : '';

  useEffect(() => {
    setExpandedSteps({});
    setGoalExpanded(false);
    setSummaryCollapsed(false);
    setFollowUpText('');
    setFollowUpReplan(false);
    setConfirmMode(null);
  }, [runId]);

  useEffect(() => {
    setGateFeedback('');
  }, [runId, gateKey]);

  const hasRunningWork = Boolean(
    run &&
      (isOrchestratorRunActive(run.status) ||
        run.steps.some((s) => s.status === 'running' || s.status === 'waiting_decision')),
  );

  useEffect(() => {
    if (!hasRunningWork) return;
    const tick = () => setNowMs(Date.now());
    tick();
    const id = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      tick();
    }, 1000);
    const onVisibilityChange = () => {
      if (!document.hidden) tick();
    };
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }
    return () => {
      window.clearInterval(id);
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
    };
  }, [hasRunningWork, runId]);

  const stepDecisions = useMemo(() => {
    if (!run) return [];
    const threadIds = new Set<string>();
    for (const s of run.steps) {
      if (s.threadId) threadIds.add(s.threadId);
    }
    if (run.roleThreads) {
      for (const rt of Object.values(run.roleThreads)) {
        if (rt.threadId) threadIds.add(rt.threadId);
      }
    }
    if (threadIds.size === 0) return [];
    return decisions.filter((d) => d.threadId && threadIds.has(d.threadId));
  }, [decisions, run]);

  if (!run) {
    return (
      <div className="mx-orch-stage">
        <div className="mx-orch-inner">
          {loading ? (
            <div aria-busy="true" aria-label="Loading orchestrator run" className="mx-card" style={{ gap: 12 }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 10 }}>
                <Skeleton width="46%" height={16} />
                <Skeleton width={80} height={22} radius={999} />
              </div>
              <SkeletonLines widths={['92%', '74%', '56%']} height={12} gap={8} />
            </div>
          ) : (
            <div className="mx-card" style={{ color: 'var(--mx-subtext)', fontSize: 13 }}>
              {t.orchSelectRunHint}
            </div>
          )}
        </div>
      </div>
    );
  }

  const isTerminal = isOrchestratorRunTerminal(run.status);
  const isActive = isOrchestratorRunActive(run.status);
  const isAwaitingGate = run.status.startsWith('awaiting_') && Boolean(run.pendingGate);
  const stages = computePipelineStageStates(run);
  const statusColor = toneColorVar(orchStatusTone(run.status));
  const statusLabel = formatOrchStatusLabel(run.status);

  const runElapsed = (() => {
    const start = run.createdAt ?? 0;
    if (start <= 0) return '';
    if (isTerminal) {
      const end = (run.finishedAt && run.finishedAt > start ? run.finishedAt : run.updatedAt) ?? 0;
      return end > start ? formatWorkDuration(end - start) : '';
    }
    return nowMs >= start ? formatWorkDuration(nowMs - start) : '';
  })();

  const activeStep = run.steps.find(
    (s) => s.role !== 'user' && (s.id === run.currentStepId || s.status === 'running' || s.status === 'waiting_decision'),
  );

  const handleFollowUpSubmit = async () => {
    const msg = followUpText.trim();
    if (!msg || actionBusy || !connected) return;
    const sent = await onSendFollowUp(msg, followUpReplan);
    if (sent) {
      setFollowUpText('');
    }
  };

  const wsShort = run.workspace.split(/[\\/]/).filter(Boolean).pop() || run.workspace;
  const totalTok = run.tokenUsage?.totalTokens ?? 0;
  const agentStepCount = run.steps.filter((s) => s.role !== 'user').length;
  const longGoal = run.goal.length > 220 || run.goal.split('\n').length > 3;

  return (
    <div className="mx-orch-stage" aria-label={run.title || run.goal || 'Orchestrator run'}>
      <div className="mx-orch-scroll">
        <div className="mx-orch-inner">
          {/* Meta & Pipeline Progress Card */}
          <section className="mx-card" style={{ gap: 12 }}>
            <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: 10 }}>
              <div style={{ minWidth: 0, flex: 1 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 4 }}>
                  <Workflow size={15} style={{ color: statusColor, flexShrink: 0 }} />
                  <span style={{ fontWeight: 600, fontSize: 15, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {run.title || 'Pipeline Run'}
                  </span>
                  <span className="mx-pill" style={{ height: 22, fontSize: 11, color: statusColor, borderColor: statusColor }}>
                    {statusLabel}
                  </span>
                </div>
                <div
                  style={{
                    fontSize: 13.5,
                    color: 'var(--mx-text)',
                    whiteSpace: 'pre-wrap',
                    display: longGoal && !goalExpanded ? '-webkit-box' : 'block',
                    WebkitLineClamp: longGoal && !goalExpanded ? 3 : undefined,
                    WebkitBoxOrient: longGoal && !goalExpanded ? 'vertical' : undefined,
                    overflow: longGoal && !goalExpanded ? 'hidden' : undefined,
                  }}
                >
                  {run.goal}
                </div>
                {longGoal && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm"
                    style={{ padding: '0 4px', height: 22, marginTop: 4, color: 'var(--mx-accent)' }}
                    onClick={() => setGoalExpanded((v) => !v)}
                  >
                    {goalExpanded ? 'Show less' : 'Show full goal'}
                  </button>
                )}
              </div>

              <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  onClick={onRefresh}
                  disabled={!connected || loading}
                  aria-label={t.refresh}
                  title={t.refresh}
                >
                  <ChatGlyph name="refresh" size={12} className={loading ? 'mx-spin' : ''} />
                </button>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-outlined"
                  onClick={onOpenRoles}
                  disabled={!connected}
                >
                  <ChatGlyph name="settings" size={12} />
                  <span>{t.orchRolesConfig}</span>
                </button>
              </div>
            </div>

            {/* 4-Stage Pipeline Progress Rail */}
            <div className="mx-orch-rail" aria-label="Pipeline stages">
              {stages.map((st) => (
                <div key={st.role} className="mx-orch-rail-seg">
                  <div
                    className="mx-orch-rail-bar"
                    style={{
                      background:
                        st.state === 'done'
                          ? 'var(--mx-success)'
                          : st.state === 'active'
                            ? 'var(--mx-accent)'
                            : st.state === 'gate'
                              ? st.role === 'planner'
                                ? 'var(--mx-plan)'
                                : 'var(--mx-accent)'
                              : st.state === 'failed'
                                ? 'var(--mx-danger)'
                                : 'color-mix(in srgb, var(--mx-overlay) 38%, transparent)',
                    }}
                  />
                  <span
                    className="mx-orch-rail-label"
                    style={{
                      color:
                        st.state === 'pending'
                          ? 'var(--mx-subtext)'
                          : st.state === 'done'
                            ? 'var(--mx-success)'
                            : st.state === 'failed'
                              ? 'var(--mx-danger)'
                              : st.state === 'gate' && st.role === 'planner'
                                ? 'var(--mx-plan)'
                                : 'var(--mx-accent)',
                    }}
                  >
                    {STAGE_LABEL[st.role]}
                  </span>
                </div>
              ))}
            </div>

            {/* Metadata Chips + Quick Workspace Tools */}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, fontSize: 11.5 }}>
                {wsShort && (
                  <span className="mx-pill mono" style={{ height: 22 }} title={run.workspace}>
                    {wsShort}
                  </span>
                )}
                {run.worktreeBranch && (
                  <span className="mx-pill mono" style={{ height: 22, color: 'var(--mx-accent)' }} title={run.worktreePath}>
                    <FolderGit2 size={11} />
                    <span>{run.worktreeBranch}</span>
                  </span>
                )}
                {Boolean(run.reviewRound && run.reviewRound > 0) && (
                  <span className="mx-pill mono tabular" style={{ height: 22 }}>
                    Round {run.reviewRound}/{run.maxReviewRounds || 3}
                  </span>
                )}
                {run.entryMode === 'handoff' && run.sourceAgent && (
                  <span className="mx-pill" style={{ height: 22 }}>
                    From {run.sourceAgent}
                  </span>
                )}
                {runElapsed && (
                  <span className="mx-pill mono tabular" style={{ height: 22 }}>
                    <Clock size={11} />
                    <span>{runElapsed}</span>
                  </span>
                )}
                {totalTok > 0 && (
                  <span className="mx-pill mono tabular" style={{ height: 22 }}>
                    {formatCompactTokens(totalTok, run.tokenUsage?.estimated)} tok
                    {run.softTokenBudget ? ` / ${formatCompactTokens(run.softTokenBudget)}` : ''}
                  </span>
                )}
              </div>

              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                {run.sourceThreadId && onBackToSourceChat && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-outlined"
                    onClick={() => onBackToSourceChat(run.sourceThreadId!)}
                  >
                    <ChatGlyph name="back" size={12} />
                    <span>{t.orchSourceChat}</span>
                  </button>
                )}
                {previewSupported && onOpenPreview && (
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onOpenPreview} disabled={!connected}>
                    <ChatGlyph name="preview" size={12} />
                    <span>{t.preview}</span>
                  </button>
                )}
                {previewSupported && onOpenReference && (
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onOpenReference} disabled={!connected}>
                    <Globe size={12} />
                    <span>{t.previewModeReference}</span>
                  </button>
                )}
                {onOpenGit && (
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onOpenGit} disabled={!connected}>
                    <ChatGlyph name="fork" size={12} />
                    <span>{t.tabGit}</span>
                  </button>
                )}
                {onOpenCheckpoints && (
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onOpenCheckpoints} disabled={!connected}>
                    <ChatGlyph name="refresh" size={12} />
                    <span>{t.tabCheckpoints}</span>
                  </button>
                )}
              </div>
            </div>

            {run.worktreeFallbackNote && (
              <div style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>{run.worktreeFallbackNote}</div>
            )}
          </section>

          {/* Error Banner */}
          {run.error && (
            <div
              className="mx-card mx-callout-danger"
              style={{
                flexDirection: 'row',
                alignItems: 'flex-start',
                gap: 8,
                fontSize: 12.5,
              }}
            >
              <ChatGlyph name="error" size={15} style={{ marginTop: 1 }} />
              <span style={{ wordBreak: 'break-word' }}>{run.error}</span>
            </div>
          )}

          {/* Completed Delivery Summary */}
          {run.status === 'completed' && run.finalSummary && (
            <section className="mx-card" style={{ borderColor: 'var(--mx-success)', gap: 10 }}>
              <button
                type="button"
                className="mx-orch-card-toggle"
                onClick={() => setSummaryCollapsed((v) => !v)}
              >
                <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, color: 'var(--mx-success)', fontWeight: 600 }}>
                  <ChatGlyph name="check" size={16} />
                  <span>{t.orchDeliverySummary}</span>
                </span>
                {summaryCollapsed ? <ChatGlyph name="chevronRight" size={15} /> : <ChatGlyph name="chevronDown" size={15} />}
              </button>
              {!summaryCollapsed && (
                <MarkdownText text={run.finalSummary} t={t} onOpenPreviewLink={onOpenPreviewLink} onOpenFileLink={onOpenFileLink} />
              )}
            </section>
          )}

          {/* Explicit Approval Gate Card */}
          {isAwaitingGate && run.pendingGate && (
            <section
              className="mx-card"
              style={{
                borderColor:
                  run.pendingGate.gate === 'plan_approval'
                    ? 'var(--mx-plan)'
                    : run.pendingGate.gate === 'budget_approval'
                      ? 'var(--mx-warning)'
                      : 'var(--mx-accent)',
                gap: 10,
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <ChatGlyph
                  name="file"
                  size={16}
                  style={{
                    color:
                      run.pendingGate.gate === 'plan_approval'
                        ? 'var(--mx-plan)'
                        : run.pendingGate.gate === 'budget_approval'
                          ? 'var(--mx-warning)'
                          : 'var(--mx-accent)',
                  }}
                />
                <strong style={{ fontSize: 13.5 }}>{run.pendingGate.title}</strong>
              </div>

              {(run.pendingGate.gate === 'plan_approval' ? (run.planText || run.pendingGate.summary) : (run.pendingGate.summary || run.planText)) && (
                <MarkdownText
                  text={(run.pendingGate.gate === 'plan_approval' ? (run.planText || run.pendingGate.summary) : (run.pendingGate.summary || run.planText)) || ''}
                  t={t}
                  onOpenPreviewLink={onOpenPreviewLink}
                  onOpenFileLink={onOpenFileLink}
                  style={{ maxHeight: 320, overflowY: 'auto' }}
                />
              )}

              {run.pendingGate.gate !== 'budget_approval' && (
                <textarea
                  rows={2}
                  className="mx-input"
                  style={{ height: 'auto', padding: '7px 10px', resize: 'vertical' }}
                  placeholder={t.orchRevisionPlaceholder}
                  value={gateFeedback}
                  disabled={actionBusy || !connected}
                  onChange={(e) => setGateFeedback(e.target.value)}
                />
              )}

              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, justifyContent: 'flex-end' }}>
                <button
                  type="button"
                  className="mx-btn mx-btn-sm mx-btn-danger"
                  disabled={actionBusy || !connected}
                  onClick={() => setConfirmMode('reject_gate')}
                >
                  <ChatGlyph name="close" size={13} />
                  <span>{t.orchStopRun}</span>
                </button>
                {run.pendingGate.gate !== 'budget_approval' && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-outlined"
                    disabled={actionBusy || !connected}
                    onClick={() => void onApproveGate('revise', gateFeedback)}
                  >
                    <ChatGlyph name="undo" size={12} />
                    <span>{t.orchRequestRevision}</span>
                  </button>
                )}
                <button
                  type="button"
                  className={`mx-btn mx-btn-sm ${run.pendingGate.gate === 'plan_approval' ? 'mx-btn-plan' : 'mx-btn-primary'}`}
                  disabled={actionBusy || !connected}
                  onClick={() => void onApproveGate('approve', gateFeedback)}
                >
                  <ChatGlyph name="check" size={13} />
                  <span>{t.orchApproveContinue}</span>
                </button>
              </div>
            </section>
          )}

          {/* Pending Interactive Decisions from Step Threads */}
          {stepDecisions.length > 0 && (
            <DecisionPanel
              t={t}
              client={client}
              activeThreadId={stepDecisions[0].threadId}
              activeWorkspace={orchestratorStepFileWorkspace(run)}
              decisions={stepDecisions}
              pendingPlan={null}
              onDecisionResolved={onDecisionResolved}
              onPlanResolved={() => undefined}
              onToast={onToast}
            />
          )}

          {/* Execution Timeline */}
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '2px 2px 0' }}>
            <span className="mx-section-label" style={{ padding: 0 }}>
              {t.orchExecutionTimeline}
            </span>
            {agentStepCount > 0 && (
              <span className="mono tabular" style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                {agentStepCount} {agentStepCount === 1 ? 'step' : 'steps'}
              </span>
            )}
          </div>

          {run.steps.length === 0 ? (
            <div className="mx-card" style={{ flexDirection: 'row', alignItems: 'center', gap: 10, fontSize: 13, color: 'var(--mx-subtext)' }}>
              <ChatGlyph name="refresh" size={14} className={isActive ? 'mx-spin' : ''} style={{ color: 'var(--mx-accent)' }} />
              <span>{t.orchStartingHint}</span>
            </div>
          ) : (
            <div className="mx-orch-timeline">
              {run.steps.map((step, idx) => {
                if (step.role === 'user') {
                  return (
                    <div key={step.id || `u-${idx}`} className="mx-orch-user-row">
                      <div className="mx-orch-user-bubble">
                        <MarkdownText text={step.output || step.summary || ''} t={t} onOpenPreviewLink={onOpenPreviewLink} onOpenFileLink={onOpenFileLink} />
                      </div>
                    </div>
                  );
                }

                const isCurrent = step.id === run.currentStepId || step.status === 'running' || step.status === 'waiting_decision';
                const expanded = expandedSteps[step.id] ?? (isCurrent || step.status === 'failed');
                const stepDur =
                  step.startedAt && step.startedAt > 0
                    ? step.status === 'running' || step.status === 'waiting_decision'
                      ? formatWorkDuration(Math.max(0, nowMs - step.startedAt))
                      : step.finishedAt && step.finishedAt > step.startedAt
                        ? formatWorkDuration(step.finishedAt - step.startedAt)
                        : ''
                    : '';

                return (
                  <div key={step.id} className="mx-orch-step-row">
                    <div className="mx-orch-rail-col" aria-hidden="true">
                      <span
                        className="mx-orch-step-dot"
                        style={{ background: stepStatusDotColor(step) }}
                      />
                    </div>
                    <div className={`mx-orch-step-card ${step.status === 'running' ? 'running' : ''}`}>
                      <button
                        type="button"
                        className="mx-orch-step-head"
                        aria-expanded={expanded}
                        onClick={() =>
                          setExpandedSteps((prev) => ({
                            ...prev,
                            [step.id]: !expanded,
                          }))
                        }
                      >
                        <AgentIcon agent={step.agent} size={16} />
                        <div style={{ flex: 1, minWidth: 0, textAlign: 'left' }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                            <strong style={{ fontSize: 13 }}>
                              {roleDisplayTitle(step.role)}
                              {step.round && (step.round > 1 || step.role === 'implementer' || step.role === 'reviewer')
                                ? ` R${step.round}`
                                : ''}
                            </strong>
                            <span style={{ fontSize: 12, color: 'var(--mx-subtext)' }}>
                              {step.agentLabel || step.agent}
                              {step.model ? ` · ${step.model}` : ''}
                              {step.effort ? ` (${step.effort})` : ''}
                            </span>
                            {step.verdict && (
                              <span
                                className="mx-pill mono"
                                style={{
                                  height: 19,
                                  fontSize: 10.5,
                                  color: step.verdict === 'approved' ? 'var(--mx-success)' : 'var(--mx-warning)',
                                }}
                              >
                                {step.verdict}
                              </span>
                            )}
                          </div>
                        </div>
                        <span className="mono tabular" style={{ fontSize: 11.5, color: 'var(--mx-subtext)', flexShrink: 0 }}>
                          {stepDur || step.status}
                          {step.usage?.totalTokens ? ` · ${formatCompactTokens(step.usage.totalTokens, step.usage.estimated)} tok` : ''}
                        </span>
                        {expanded ? <ChatGlyph name="chevronDown" size={14} /> : <ChatGlyph name="chevronRight" size={14} />}
                      </button>

                      {expanded && (
                        <div className="mx-orch-step-body">
                          {step.error && (
                            <div
                              className="mx-callout-danger"
                              style={{
                                padding: '6px 9px',
                                fontSize: 12,
                              }}
                            >
                              {step.error}
                            </div>
                          )}
                          {(step.output || step.summary) && (
                            <MarkdownText
                              text={step.output || step.summary || ''}
                              t={t}
                              onOpenPreviewLink={onOpenPreviewLink}
                              onOpenFileLink={onOpenFileLink}
                            />
                          )}
                          {step.threadId && (
                            <div style={{ display: 'flex', justifyContent: 'flex-end', paddingTop: 4 }}>
                              <button
                                type="button"
                                className="mx-btn mx-btn-sm mx-btn-outlined"
                                onClick={() =>
                                  onOpenStepThread(
                                    step.threadId!,
                                    step.agent,
                                    orchestratorStepFileWorkspace(run, step),
                                  )
                                }
                              >
                                <MessageSquare size={12} />
                                <span>{t.orchInspectStep}</span>
                              </button>
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>

      {/* Operational Footer */}
      {isActive && !isAwaitingGate && (
        <footer className="mx-orch-footer">
          <div className="mx-orch-footer-inner" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
            <div style={{ minWidth: 0 }}>
              <div style={{ fontSize: 13, fontWeight: 500, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {activeStep
                  ? `${roleDisplayTitle(activeStep.role)}${activeStep.round && activeStep.round > 1 ? ` R${activeStep.round}` : ''} · ${activeStep.agentLabel || activeStep.agent}`
                  : statusLabel}
              </div>
              {runElapsed && (
                <div className="mono tabular" style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>
                  {runElapsed}
                </div>
              )}
            </div>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-danger"
              disabled={!connected || actionBusy}
              onClick={() => setConfirmMode('stop')}
            >
              <ChatGlyph name="stop" size={12} />
              <span>{t.stop}</span>
            </button>
          </div>
        </footer>
      )}

      {isTerminal && (
        <footer className="mx-orch-footer">
          <div className="mx-orch-footer-inner" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
              <div className="mx-seg" role="group" aria-label="Follow-up mode">
                <button
                  type="button"
                  className={`mx-seg-item ${!followUpReplan ? 'active' : ''}`}
                  disabled={!connected || actionBusy}
                  onClick={() => setFollowUpReplan(false)}
                >
                  {t.orchDirectMode}
                </button>
                <button
                  type="button"
                  className={`mx-seg-item ${followUpReplan ? 'active-plan' : ''}`}
                  disabled={!connected || actionBusy}
                  onClick={() => setFollowUpReplan(true)}
                >
                  {t.orchReplanMode}
                </button>
              </div>

              <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                {(run.status === 'failed' || run.status === 'cancelled') && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-outlined"
                    disabled={!connected || actionBusy}
                    onClick={() => void onRetryRun()}
                  >
                    <ChatGlyph name="undo" size={12} />
                    <span>{t.orchRetryRun}</span>
                  </button>
                )}
                {run.worktreePath && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-danger"
                    disabled={!connected || actionBusy}
                    onClick={() => setConfirmMode('cleanup')}
                  >
                    <ChatGlyph name="delete" size={12} />
                    <span>{t.orchCleanupWorktree}</span>
                  </button>
                )}
                {onDeleteRun && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-sm mx-btn-danger"
                    disabled={!connected || actionBusy}
                    onClick={() => setConfirmMode('delete')}
                  >
                    <ChatGlyph name="delete" size={12} />
                    <span>{t.orchDeleteRun}</span>
                  </button>
                )}
              </div>
            </div>

            <div className={`mx-composer-card ${followUpReplan ? 'plan-mode' : ''} ${transparentComposer ? 'transparent' : ''}`} style={{ padding: '7px 10px' }}>
              <div style={{ display: 'flex', alignItems: 'flex-end', gap: 8 }}>
                <textarea
                  rows={1}
                  className="mx-composer-textarea"
                  style={{ minHeight: 28, padding: '2px 0' }}
                  placeholder={t.orchFollowUpPlaceholder}
                  disabled={!connected || actionBusy}
                  value={followUpText}
                  onChange={(e) => setFollowUpText(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                      if (sendOnEnter) {
                        if (!e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
                          e.preventDefault();
                          void handleFollowUpSubmit();
                        }
                      } else if ((e.ctrlKey || e.metaKey) && !e.altKey) {
                        e.preventDefault();
                        void handleFollowUpSubmit();
                      }
                    }
                  }}
                />
                <button
                  type="button"
                  className={`mx-send-icon-btn ${followUpReplan ? 'send-plan' : 'send-default'}`}
                  aria-label={t.orchSendFollowUp}
                  disabled={!connected || actionBusy || !followUpText.trim()}
                  onClick={() => void handleFollowUpSubmit()}
                >
                  <ChatGlyph name="send" size={18} />
                </button>
              </div>
            </div>
          </div>
        </footer>
      )}

      <ConfirmDialog
        open={confirmMode === 'stop' || confirmMode === 'reject_gate'}
        title={t.orchStopConfirmTitle}
        message={t.orchStopConfirmMsg}
        confirmLabel={t.orchStopRun}
        cancelLabel={t.cancel}
        danger
        busy={actionBusy}
        onConfirm={() => {
          const mode = confirmMode;
          setConfirmMode(null);
          if (mode === 'reject_gate') {
            void onApproveGate('reject', gateFeedback);
          } else {
            void onCancelRun();
          }
        }}
        onCancel={() => !actionBusy && setConfirmMode(null)}
      />

      <ConfirmDialog
        open={confirmMode === 'cleanup'}
        title={t.orchCleanupWorktree}
        message={`Remove isolated orchestrator worktree "${run.worktreeBranch || run.worktreePath || ''}"?`}
        confirmLabel={t.orchCleanupWorktree}
        cancelLabel={t.cancel}
        danger
        busy={actionBusy}
        onConfirm={() => {
          setConfirmMode(null);
          void onCleanupWorktree();
        }}
        onCancel={() => !actionBusy && setConfirmMode(null)}
      />

      <ConfirmDialog
        open={confirmMode === 'delete'}
        title={t.orchDeleteConfirmTitle}
        message={t.orchDeleteConfirmMsg}
        confirmLabel={t.orchDeleteRun}
        cancelLabel={t.cancel}
        danger
        busy={actionBusy}
        onConfirm={() => {
          setConfirmMode(null);
          void onDeleteRun?.();
        }}
        onCancel={() => !actionBusy && setConfirmMode(null)}
      />
    </div>
  );
}
