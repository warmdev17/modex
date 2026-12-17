import { useCallback, useEffect, useState } from 'react';
import { Check, Play, RefreshCw, Square, Workflow, X } from 'lucide-react';
import type { Dict } from '../i18n/strings';
import { parseOrchestratorRuns } from '../lib/parsers';
import type { OrchestratorRun } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface OrchestratorPanelProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  workspace: string;
  onToast: (msg: string, isError?: boolean) => void;
}

export function OrchestratorPanel({ t, client, activeThreadId, workspace, onToast }: OrchestratorPanelProps) {
  const [runs, setRuns] = useState<OrchestratorRun[]>([]);
  const [goalText, setGoalText] = useState('');
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);

  const loadRuns = useCallback(async () => {
    if (!client) return;
    setLoading(true);
    try {
      const params: Record<string, unknown> = {};
      if (workspace) params.workspace = workspace;
      const res = await client.call('orchestrator/run/list', params);
      setRuns(parseOrchestratorRuns(res));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed loading orchestrator runs', true);
    } finally {
      setLoading(false);
    }
  }, [client, onToast, workspace]);

  useEffect(() => {
    void loadRuns();
  }, [loadRuns]);

  const startRun = async () => {
    if (!client || !goalText.trim() || !workspace) return;
    setBusy(true);
    try {
      const params: Record<string, unknown> = {
        goal: goalText.trim(),
        workspace,
      };
      if (activeThreadId) params.source_thread_id = activeThreadId;
      await client.call('orchestrator/run/start', params);
      setGoalText('');
      await loadRuns();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed starting orchestrator run', true);
    } finally {
      setBusy(false);
    }
  };

  const approveRun = async (runId: string, action: 'approve' | 'reject') => {
    if (!client) return;
    setBusy(true);
    try {
      await client.call('orchestrator/run/approve', { run_id: runId, action });
      await loadRuns();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Approval action failed', true);
    } finally {
      setBusy(false);
    }
  };

  const cancelRun = async (runId: string) => {
    if (!client) return;
    setBusy(true);
    try {
      await client.call('orchestrator/run/cancel', { run_id: runId });
      await loadRuns();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Cancel run failed', true);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, fontWeight: 600, color: 'var(--mx-subtext)' }}>
          <Workflow size={13} />
          <span>{t.orchestratorRuns}</span>
        </span>
        <button type="button" className="mx-btn mx-btn-icon" style={{ width: 26, height: 26 }} onClick={loadRuns} disabled={loading}>
          <RefreshCw size={12} className={loading ? 'mx-spin' : ''} />
        </button>
      </div>

      <div className="mx-card">
        <textarea
          rows={2}
          className="mx-input"
          style={{ height: 'auto', padding: '7px 10px', resize: 'vertical' }}
          placeholder="Multi-agent pipeline goal…"
          value={goalText}
          onChange={(e) => setGoalText(e.target.value)}
        />
        <button
          type="button"
          className="mx-btn mx-btn-sm mx-btn-primary"
          disabled={busy || !goalText.trim() || !workspace}
          onClick={startRun}
        >
          <Play size={12} />
          <span>{t.startOrchRun}</span>
        </button>
      </div>

      {runs.length === 0 ? (
        <div className="mx-card" style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.orchestratorEmpty}</div>
      ) : (
        runs.map((r) => (
          <div key={r.id} className="mx-card">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
              <strong style={{ fontSize: 13 }}>{r.title || 'Pipeline Run'}</strong>
              <span className="mx-pill" style={{ height: 22, fontSize: 11 }}>{r.status}</span>
            </div>
            <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{r.goal}</div>
            {r.steps.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 4, borderTop: '1px solid var(--mx-hairline)', paddingTop: 6 }}>
                {r.steps.map((s) => (
                  <div key={s.id} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 12 }}>
                    <span>
                      <strong>{s.role}</strong> · {s.agent}
                    </span>
                    <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>{s.status}</span>
                  </div>
                ))}
              </div>
            )}
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
              {r.status.startsWith('awaiting_') && (
                <>
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" disabled={busy} onClick={() => approveRun(r.id, 'approve')}>
                    <Check size={12} />
                    <span>Approve</span>
                  </button>
                  <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" disabled={busy} onClick={() => approveRun(r.id, 'reject')}>
                    <X size={12} />
                    <span>Reject</span>
                  </button>
                </>
              )}
              {(r.status === 'pending' || r.status === 'running' || r.status === 'waiting_decision' || r.status.startsWith('awaiting_')) && (
                <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={busy} onClick={() => cancelRun(r.id)}>
                  <Square size={11} />
                  <span>{t.stop}</span>
                </button>
              )}
            </div>
          </div>
        ))
      )}
    </div>
  );
}
