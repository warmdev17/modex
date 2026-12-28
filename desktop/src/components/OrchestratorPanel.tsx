import { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  Check,
  FolderGit2,
  Play,
  RefreshCw,
  RotateCcw,
  Save,
  Send,
  Settings2,
  Square,
  Trash2,
  Workflow,
  X,
} from 'lucide-react';
import { ConfirmDialog } from './ConfirmDialog';
import { ModexSelect, type ModexSelectOption } from './ModexSelect';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import {
  parseAccountSummaries,
  parseModelsList,
  parseOrchestratorConfig,
  parseOrchestratorRun,
  parseOrchestratorRuns,
} from '../lib/parsers';
import type {
  AgentAccountSummary,
  AgentInfo,
  ModelInfo,
  OrchestratorConfig,
  OrchestratorRoleKey,
  OrchestratorRun,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

const CANONICAL_ROLES: OrchestratorRoleKey[] = ['planner', 'implementer', 'reviewer', 'deployer'];
const STANDARD_EFFORTS = ['low', 'medium', 'high', 'xhigh'];

interface RoleDraftEntry {
  agent: string;
  accountId: string;
  model: string;
  effort: string;
}

interface PolicyDraft {
  worktreeIsolation: boolean;
  requirePlanApproval: boolean;
  requireDeployApproval: boolean;
  reuseRoleThreads: boolean;
  softTokenBudget: string;
}

interface OrchestratorPanelProps {
  t: Dict;
  client: ModexWSClient | null;
  activeThreadId: string;
  workspace: string;
  agents?: AgentInfo[];
  activeOrchRunId?: string;
  initialSubTab?: 'runs' | 'roles';
  subTabNonce?: number;
  onOpenRun?: (runId: string) => void;
  onToast: (msg: string, isError?: boolean) => void;
}

function draftFromConfig(cfg: OrchestratorConfig): {
  roles: Record<string, RoleDraftEntry>;
  policy: PolicyDraft;
} {
  const roles: Record<string, RoleDraftEntry> = {};
  for (const r of CANONICAL_ROLES) {
    const resolved = cfg.roles.find((x) => x.role === r);
    roles[r] = resolved && !resolved.isDefault
      ? {
          agent: resolved.agent || '',
          accountId: resolved.accountId || 'default',
          model: resolved.model || '',
          effort: resolved.effort || '',
        }
      : { agent: '', accountId: '', model: '', effort: '' };
  }
  return {
    roles,
    policy: {
      worktreeIsolation: cfg.worktreeIsolation,
      requirePlanApproval: cfg.requirePlanApproval,
      requireDeployApproval: cfg.requireDeployApproval,
      reuseRoleThreads: cfg.reuseRoleThreads,
      softTokenBudget: String(cfg.softTokenBudget || 0),
    },
  };
}

export function OrchestratorPanel({
  t,
  client,
  activeThreadId,
  workspace,
  agents = [],
  activeOrchRunId = '',
  initialSubTab = 'runs',
  subTabNonce = 0,
  onOpenRun,
  onToast,
}: OrchestratorPanelProps) {
  const [subTab, setSubTab] = useState<'runs' | 'roles'>(initialSubTab);

  useEffect(() => {
    if (subTabNonce > 0) setSubTab(initialSubTab);
  }, [initialSubTab, subTabNonce]);
  const [runs, setRuns] = useState<OrchestratorRun[]>([]);
  const [goalText, setGoalText] = useState('');
  const [loading, setLoading] = useState(Boolean(client));
  const [busy, setBusy] = useState(false);

  const [config, setConfig] = useState<OrchestratorConfig | null>(null);
  const [accounts, setAccounts] = useState<AgentAccountSummary[]>([]);
  const [modelsByAgent, setModelsByAgent] = useState<Record<string, ModelInfo[]>>({});
  const [roleDraft, setRoleDraft] = useState<Record<string, RoleDraftEntry>>({});
  const [policyDraft, setPolicyDraft] = useState<PolicyDraft>({
    worktreeIsolation: true,
    requirePlanApproval: true,
    requireDeployApproval: true,
    reuseRoleThreads: true,
    softTokenBudget: '0',
  });
  const [loadingConfig, setLoadingConfig] = useState(Boolean(client));
  const [savingConfig, setSavingConfig] = useState(false);

  const [followUpDrafts, setFollowUpDrafts] = useState<Record<string, { text: string; replan: boolean }>>({});
  const [cleanupTarget, setCleanupTarget] = useState<OrchestratorRun | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<OrchestratorRun | null>(null);

  const fetchedModelAgentsRef = useRef<Set<string>>(new Set());
  const mountedRef = useRef(true);
  const runsGenRef = useRef(0);
  const configGenRef = useRef(0);
  const opGenRef = useRef(0);
  const saveGenRef = useRef(0);
  const workspaceRef = useRef(workspace);
  workspaceRef.current = workspace;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      runsGenRef.current++;
      configGenRef.current++;
      opGenRef.current++;
      saveGenRef.current++;
    };
  }, []);

  const sameWorkspace = (ws: string) => mountedRef.current && workspaceRef.current === ws;

  const ensureModelsForAgent = useCallback(
    async (agentId: string) => {
      if (!client || !agentId || fetchedModelAgentsRef.current.has(agentId)) return;
      fetchedModelAgentsRef.current.add(agentId);
      const reqWs = workspace;
      try {
        const params: Record<string, unknown> = { agent: agentId };
        if (reqWs) params.workspace = reqWs;
        const res = await client.call('models/list', params);
        if (!sameWorkspace(reqWs)) return;
        const list = parseModelsList(res);
        setModelsByAgent((prev) => ({ ...prev, [agentId]: list }));
      } catch {
        // Optional metadata; allow manual fallback
      }
    },
    [client, workspace],
  );

  const loadRuns = useCallback(async () => {
    if (!client) {
      setLoading(false);
      return;
    }
    const gen = ++runsGenRef.current;
    const reqWs = workspace;
    setLoading(true);
    try {
      const params: Record<string, unknown> = {};
      if (reqWs) params.workspace = reqWs;
      const res = await client.call('orchestrator/run/list', params);
      if (gen !== runsGenRef.current || !sameWorkspace(reqWs)) return;
      setRuns(parseOrchestratorRuns(res));
    } catch (err) {
      if (gen !== runsGenRef.current || !sameWorkspace(reqWs)) return;
      onToast(err instanceof Error ? err.message : 'Failed loading orchestrator runs', true);
    } finally {
      if (gen === runsGenRef.current && sameWorkspace(reqWs)) setLoading(false);
    }
  }, [client, onToast, workspace]);

  const loadConfigAndAccounts = useCallback(async () => {
    if (!client) {
      setLoadingConfig(false);
      return;
    }
    const gen = ++configGenRef.current;
    const reqWs = workspace;
    setLoadingConfig(true);
    try {
      const params: Record<string, unknown> = {};
      if (reqWs) params.workspace = reqWs;
      const [cfgRes, accRes] = await Promise.all([
        client.call('orchestrator/config/get', params),
        client.call('accounts/list', params).catch(() => null),
      ]);
      if (gen !== configGenRef.current || !sameWorkspace(reqWs)) return;
      const parsedCfg = parseOrchestratorConfig(cfgRes);
      setConfig(parsedCfg);
      const { roles, policy } = draftFromConfig(parsedCfg);
      setRoleDraft(roles);
      setPolicyDraft(policy);
      if (accRes) setAccounts(parseAccountSummaries(accRes));
      for (const r of parsedCfg.roles) {
        if (!r.isDefault && r.agent) void ensureModelsForAgent(r.agent);
      }
    } catch (err) {
      if (gen !== configGenRef.current || !sameWorkspace(reqWs)) return;
      onToast(err instanceof Error ? err.message : 'Failed loading orchestrator config', true);
    } finally {
      if (gen === configGenRef.current && sameWorkspace(reqWs)) setLoadingConfig(false);
    }
  }, [client, ensureModelsForAgent, onToast, workspace]);

  useEffect(() => {
    fetchedModelAgentsRef.current.clear();
    opGenRef.current++;
    saveGenRef.current++;
    setBusy(false);
    setSavingConfig(false);
    setRuns([]);
    setLoading(Boolean(client));
    setLoadingConfig(Boolean(client));
    setConfig(null);
    setCleanupTarget(null);
    return () => {
      opGenRef.current++;
      saveGenRef.current++;
    };
  }, [workspace]);

  useEffect(() => {
    void loadRuns();
    return () => {
      runsGenRef.current++;
    };
  }, [loadRuns]);

  useEffect(() => {
    void loadConfigAndAccounts();
    return () => {
      configGenRef.current++;
    };
  }, [loadConfigAndAccounts]);

  useEffect(() => {
    if (!client) return;
    return client.onEvent((ev) => {
      if (ev.event === 'orchestrator/run/updated') {
        const upd = parseOrchestratorRun(ev.params);
        if (!upd) return;
        if (workspace && upd.workspace && upd.workspace !== workspace) return;
        setRuns((prev) => {
          const idx = prev.findIndex((r) => r.id === upd.id);
          if (idx < 0) return [upd, ...prev];
          const next = [...prev];
          next[idx] = upd;
          return next;
        });
        return;
      }
      if (ev.event === 'orchestrator/run/deleted') {
        const p = (ev.params ?? {}) as Record<string, unknown>;
        const deletedId = String(p.run_id ?? p.runId ?? '').trim();
        if (!deletedId) return;
        setRuns((prev) => prev.filter((r) => r.id !== deletedId));
        setDeleteTarget((cur) => (cur?.id === deletedId ? null : cur));
        return;
      }
      if (ev.event === 'orchestrator/config/updated') {
        const parsedCfg = parseOrchestratorConfig(ev.params);
        setConfig(parsedCfg);
        const { roles, policy } = draftFromConfig(parsedCfg);
        setRoleDraft(roles);
        setPolicyDraft(policy);
        return;
      }
      if (ev.event === 'accounts/updated') {
        const nextAccs = parseAccountSummaries(ev.params);
        if (nextAccs.length > 0) setAccounts(nextAccs);
      }
    });
  }, [client, workspace]);

  const startRun = async () => {
    if (!client || !goalText.trim() || !workspace) return;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      const params: Record<string, unknown> = {
        goal: goalText.trim(),
        workspace: reqWs,
      };
      if (activeThreadId) params.source_thread_id = activeThreadId;
      await client.call('orchestrator/run/start', params);
      if (opGen !== opGenRef.current || !sameWorkspace(reqWs)) return;
      setGoalText('');
      await loadRuns();
    } catch (err) {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Failed starting orchestrator run', true);
    } finally {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) setBusy(false);
    }
  };

  const approveRun = async (runId: string, action: 'approve' | 'reject') => {
    if (!client) return;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('orchestrator/run/approve', { run_id: runId, action });
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) await loadRuns();
    } catch (err) {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Approval action failed', true);
    } finally {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) setBusy(false);
    }
  };

  const cancelRun = async (runId: string) => {
    if (!client) return;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('orchestrator/run/cancel', { run_id: runId });
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) await loadRuns();
    } catch (err) {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Cancel run failed', true);
    } finally {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) setBusy(false);
    }
  };

  const retryRun = async (runId: string) => {
    if (!client) return;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('orchestrator/run/retry', { run_id: runId });
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) await loadRuns();
    } catch (err) {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Retry run failed', true);
    } finally {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) setBusy(false);
    }
  };

  const sendFollowUp = async (runId: string) => {
    if (!client) return;
    const reqWs = workspace;
    const draft = followUpDrafts[runId];
    const msg = draft?.text.trim() ?? '';
    if (!msg) return;
    const opGen = ++opGenRef.current;
    setBusy(true);
    try {
      await client.call('orchestrator/run/followup', {
        run_id: runId,
        message: msg,
        replan: Boolean(draft?.replan),
      });
      if (opGen !== opGenRef.current || !sameWorkspace(reqWs)) return;
      setFollowUpDrafts((prev) => ({ ...prev, [runId]: { text: '', replan: Boolean(draft?.replan) } }));
      await loadRuns();
    } catch (err) {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Follow-up failed', true);
    } finally {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) setBusy(false);
    }
  };

  const confirmCleanupWorktree = async () => {
    if (!client || !cleanupTarget) return;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    const runId = cleanupTarget.id;
    setBusy(true);
    try {
      await client.call('orchestrator/run/cleanup', { run_id: runId });
      if (opGen !== opGenRef.current || !sameWorkspace(reqWs)) return;
      setCleanupTarget(null);
      await loadRuns();
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast('Cleaned orchestrator worktree');
    } catch (err) {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Worktree cleanup failed', true);
    } finally {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) setBusy(false);
    }
  };

  const confirmDeleteRun = async () => {
    if (!client || !deleteTarget) return;
    const reqWs = workspace;
    const opGen = ++opGenRef.current;
    const runId = deleteTarget.id;
    setBusy(true);
    try {
      await client.call('orchestrator/run/delete', { run_id: runId });
      if (opGen !== opGenRef.current || !sameWorkspace(reqWs)) return;
      setDeleteTarget(null);
      setRuns((prev) => prev.filter((r) => r.id !== runId));
      onToast(t.orchDeletedToast);
    } catch (err) {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Delete orchestrator run failed', true);
    } finally {
      if (opGen === opGenRef.current && sameWorkspace(reqWs)) setBusy(false);
    }
  };

  const saveConfig = async (resetToAuto = false) => {
    if (!client || savingConfig || loadingConfig || !config) return;
    const reqWs = workspace;
    const sGen = ++saveGenRef.current;
    setSavingConfig(true);
    try {
      const rolesPayload: Record<string, Record<string, string>> = {};
      if (!resetToAuto) {
        for (const r of CANONICAL_ROLES) {
          const entry = roleDraft[r];
          if (entry && entry.agent) {
            const out: Record<string, string> = { agent: entry.agent };
            if (entry.accountId) out.account_id = entry.accountId;
            if (entry.model) out.model = entry.model;
            if (entry.effort) out.effort = entry.effort;
            rolesPayload[r] = out;
          }
        }
      }
      const rawBudget = Number.parseInt(policyDraft.softTokenBudget || '0', 10);
      const budget = Number.isFinite(rawBudget) && rawBudget > 0 ? Math.min(100_000_000, rawBudget) : 0;
      const params: Record<string, unknown> = {
        roles: rolesPayload,
        worktree_isolation: policyDraft.worktreeIsolation,
        require_plan_approval: policyDraft.requirePlanApproval,
        require_deploy_approval: policyDraft.requireDeployApproval,
        reuse_role_threads: policyDraft.reuseRoleThreads,
        soft_token_budget: budget,
      };
      if (reqWs) params.workspace = reqWs;
      const res = await client.call('orchestrator/config/set', params);
      if (sGen !== saveGenRef.current || !sameWorkspace(reqWs)) return;
      const parsedCfg = parseOrchestratorConfig(res);
      setConfig(parsedCfg);
      const { roles, policy } = draftFromConfig(parsedCfg);
      setRoleDraft(roles);
      setPolicyDraft(policy);
      onToast(resetToAuto ? 'Reset orchestrator roles to Auto' : 'Saved orchestrator configuration');
    } catch (err) {
      if (sGen === saveGenRef.current && sameWorkspace(reqWs)) onToast(err instanceof Error ? err.message : 'Failed saving orchestrator config', true);
    } finally {
      if (sGen === saveGenRef.current && sameWorkspace(reqWs)) setSavingConfig(false);
    }
  };

  const agentIds = (() => {
    const ids = new Set<string>(['codex', 'claude', 'opencode', 'antigravity']);
    for (const a of agents) ids.add(a.id);
    for (const s of accounts) ids.add(s.agent);
    return Array.from(ids);
  })();

  const updateRoleField = (role: string, patch: Partial<RoleDraftEntry>) => {
    setRoleDraft((prev) => {
      const cur = prev[role] ?? { agent: '', accountId: '', model: '', effort: '' };
      return { ...prev, [role]: { ...cur, ...patch } };
    });
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
        <div className="mx-seg" style={{ flex: 1 }}>
          <button
            type="button"
            className={`mx-seg-item ${subTab === 'runs' ? 'active' : ''}`}
            style={{ flex: 1, justifyContent: 'center' }}
            onClick={() => setSubTab('runs')}
          >
            <Workflow size={12} />
            <span>{t.orchRunsTab}</span>
          </button>
          <button
            type="button"
            className={`mx-seg-item ${subTab === 'roles' ? 'active' : ''}`}
            style={{ flex: 1, justifyContent: 'center' }}
            onClick={() => setSubTab('roles')}
          >
            <Settings2 size={12} />
            <span>{t.orchRolesTab}</span>
          </button>
        </div>
        <button
          type="button"
          className="mx-btn mx-btn-icon"
          style={{ width: 26, height: 26 }}
          onClick={() => void (subTab === 'runs' ? loadRuns() : loadConfigAndAccounts())}
          disabled={subTab === 'runs' ? loading : loadingConfig}
          title={t.refresh}
          aria-label={t.refresh}
        >
          <RefreshCw size={12} className={(subTab === 'runs' ? loading : loadingConfig) ? 'mx-spin' : ''} />
        </button>
      </div>

      {subTab === 'roles' ? (
        loadingConfig && !config ? (
          <div aria-busy="true" aria-label="Loading orchestrator roles" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            {CANONICAL_ROLES.map((rk) => (
              <div key={rk} className="mx-card mx-skeleton-card" style={{ gap: 8 }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                  <Skeleton width={76} height={13} />
                  <Skeleton width={44} height={11} />
                </div>
                <Skeleton width="100%" height={28} radius={999} />
              </div>
            ))}
          </div>
        ) : (
        <>
          {CANONICAL_ROLES.map((roleKey) => {
            const resolved = config?.roles.find((r) => r.role === roleKey);
            const draft = roleDraft[roleKey] ?? { agent: '', accountId: '', model: '', effort: '' };
            const autoLabel = resolved?.agentLabel || resolved?.agent
              ? `${t.orchAutoAgent} -> ${resolved.agentLabel || resolved.agent}`
              : t.orchAutoAgent;
            const agentOpts: ModexSelectOption[] = [
              { value: '', label: autoLabel, description: resolved?.ready ? 'Auto cross-provider routing' : resolved?.reason },
              ...agentIds.map((id) => {
                const sum = accounts.find((s) => s.agent === id);
                const agInfo = agents.find((a) => a.id === id);
                const ready = sum ? sum.ready : (agInfo?.ready ?? true);
                const lbl = sum?.label || agInfo?.label || id;
                const desc = ready ? (sum?.authSummary || agInfo?.authSummary || t.ready) : (sum?.reason || agInfo?.reason || t.unavailable);
                return { value: id, label: lbl, description: desc };
              }),
            ];

            const accSummary = accounts.find((s) => s.agent === draft.agent);
            const accountOpts: ModexSelectOption[] = accSummary && accSummary.accounts.length > 0
              ? accSummary.accounts.map((a) => ({
                  value: a.id,
                  label: a.label,
                  description: a.ready ? (a.authSummary || t.ready) : 'Needs sign-in',
                }))
              : [{ value: 'default', label: 'Host default' }];

            const models = modelsByAgent[draft.agent] ?? [];
            const modelOpts: ModexSelectOption[] = [
              { value: '', label: t.defaultMode },
              ...models.map((m) => ({
                value: m.id,
                label: m.displayName || m.id,
                badge: m.isDefault ? 'default' : undefined,
              })),
            ];
            if (draft.model && !modelOpts.some((m) => m.value === draft.model)) {
              modelOpts.push({ value: draft.model, label: draft.model });
            }

            const selectedModel = models.find((m) => m.id === draft.model);
            const effortChoices = selectedModel?.supportedEfforts?.length
              ? selectedModel.supportedEfforts
              : draft.agent
                ? STANDARD_EFFORTS.map((v) => ({ value: v, label: v }))
                : [];
            const effortOpts: ModexSelectOption[] = [
              { value: '', label: t.defaultMode },
              ...effortChoices.map((e) => ({ value: e.value, label: e.label || e.value })),
            ];
            if (draft.effort && !effortOpts.some((e) => e.value === draft.effort)) {
              effortOpts.push({ value: draft.effort, label: draft.effort });
            }

            return (
              <div key={roleKey} className="mx-card" style={{ gap: 7 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
                  <strong style={{ fontSize: 12.5, textTransform: 'capitalize' }}>{roleKey}</strong>
                  {resolved && (
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11, color: 'var(--mx-subtext)' }}>
                      <span className={`mx-dot ${resolved.ready ? 'ok' : 'err'}`} />
                      <span>{resolved.ready ? t.ready : t.unavailable}</span>
                    </span>
                  )}
                </div>

                <ModexSelect
                  compact
                  className="mx-select-full"
                  placement="down"
                  disabled={savingConfig}
                  value={draft.agent}
                  options={agentOpts}
                  ariaLabel={`${roleKey} agent`}
                  onChange={(nextAgent) => {
                    if (nextAgent) void ensureModelsForAgent(nextAgent);
                    const nextAccSum = accounts.find((s) => s.agent === nextAgent);
                    const nextAccountId = nextAgent ? (nextAccSum?.activeAccountId || 'default') : '';
                    updateRoleField(roleKey, {
                      agent: nextAgent,
                      accountId: nextAccountId,
                      model: '',
                      effort: '',
                    });
                  }}
                />

                {draft.agent && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <ModexSelect
                      compact
                      className="mx-select-full"
                      placement="down"
                      disabled={savingConfig}
                      value={draft.accountId || 'default'}
                      options={accountOpts}
                      ariaLabel={`${roleKey} account`}
                      onChange={(accountId) => updateRoleField(roleKey, { accountId })}
                    />
                    <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
                      <ModexSelect
                        compact
                        className="mx-select-full"
                        placement="down"
                        disabled={savingConfig}
                        value={draft.model}
                        options={modelOpts}
                        ariaLabel={`${roleKey} model`}
                        onChange={(model) => updateRoleField(roleKey, { model, effort: '' })}
                      />
                      <ModexSelect
                        compact
                        className="mx-select-full"
                        placement="down"
                        disabled={savingConfig}
                        value={draft.effort}
                        options={effortOpts}
                        ariaLabel={`${roleKey} effort`}
                        onChange={(effort) => updateRoleField(roleKey, { effort })}
                      />
                    </div>
                  </div>
                )}

                {resolved && !resolved.ready && resolved.reason && (
                  <div style={{ fontSize: 11.5, color: 'var(--mx-warning)' }}>{resolved.reason}</div>
                )}
              </div>
            );
          })}

          <div className="mx-card" style={{ gap: 7 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12, cursor: 'pointer' }}>
              <input
                type="checkbox"
                className="mx-checkbox"
                checked={policyDraft.worktreeIsolation}
                onChange={(e) => setPolicyDraft((p) => ({ ...p, worktreeIsolation: e.target.checked }))}
              />
              <span>{t.orchWorktreeIsolation}</span>
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12, cursor: 'pointer' }}>
              <input
                type="checkbox"
                className="mx-checkbox"
                checked={policyDraft.requirePlanApproval}
                onChange={(e) => setPolicyDraft((p) => ({ ...p, requirePlanApproval: e.target.checked }))}
              />
              <span>{t.orchPlanApproval}</span>
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12, cursor: 'pointer' }}>
              <input
                type="checkbox"
                className="mx-checkbox"
                checked={policyDraft.requireDeployApproval}
                onChange={(e) => setPolicyDraft((p) => ({ ...p, requireDeployApproval: e.target.checked }))}
              />
              <span>{t.orchDeployApproval}</span>
            </label>
            <label style={{ display: 'flex', alignItems: 'center', gap: 7, fontSize: 12, cursor: 'pointer' }}>
              <input
                type="checkbox"
                className="mx-checkbox"
                checked={policyDraft.reuseRoleThreads}
                onChange={(e) => setPolicyDraft((p) => ({ ...p, reuseRoleThreads: e.target.checked }))}
              />
              <span>{t.orchReuseThreads}</span>
            </label>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={{ fontSize: 11.5, color: 'var(--mx-subtext)' }}>{t.orchTokenBudget}</span>
              <input
                type="number"
                min={0}
                max={100000000}
                className="mx-input mono tabular"
                style={{ height: 30, fontSize: 12 }}
                value={policyDraft.softTokenBudget}
                onChange={(e) => setPolicyDraft((p) => ({ ...p, softTokenBudget: e.target.value }))}
              />
            </div>

            <div style={{ display: 'flex', gap: 6 }}>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-primary"
                style={{ flex: 1 }}
                disabled={!client || savingConfig || loadingConfig || !config}
                onClick={() => void saveConfig(false)}
              >
                <Save size={12} />
                <span>{t.orchSaveRoles}</span>
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-sm mx-btn-outlined"
                disabled={!client || savingConfig || loadingConfig || !config}
                onClick={() => void saveConfig(true)}
              >
                <span>{t.orchResetRoles}</span>
              </button>
            </div>
          </div>
        </>
        )
      ) : (
        <>
          <div className="mx-card">
            <textarea
              rows={2}
              className="mx-input"
              style={{ height: 'auto', padding: '7px 10px', resize: 'vertical' }}
              placeholder={t.orchGoalPlaceholder}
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

          {loading && runs.length === 0 ? (
            <div aria-busy="true" aria-label="Loading orchestrator runs" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              {[0, 1].map((i) => (
                <div key={i} className="mx-card mx-skeleton-card">
                  <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                    <Skeleton width="52%" height={13} />
                    <Skeleton width={56} height={18} radius={999} />
                  </div>
                  <SkeletonLines widths={['88%', '64%']} height={11} gap={7} />
                </div>
              ))}
            </div>
          ) : runs.length === 0 ? (
            <div className="mx-card" style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.orchestratorEmpty}</div>
          ) : (
            runs.map((r) => {
              const isTerminal = r.status === 'completed' || r.status === 'failed' || r.status === 'cancelled';
              const canRetry = r.status === 'failed' || r.status === 'cancelled';
              const fu = followUpDrafts[r.id] ?? { text: '', replan: false };
              return (
                <div
                  key={r.id}
                  className="mx-card"
                  style={activeOrchRunId && r.id === activeOrchRunId ? { borderColor: 'var(--mx-accent)' } : undefined}
                >
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
                    <strong style={{ fontSize: 13 }}>{r.title || 'Pipeline Run'}</strong>
                    <div style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                      <span className="mx-pill" style={{ height: 22, fontSize: 11 }}>{r.status}</span>
                      {onOpenRun && (
                        <button
                          type="button"
                          className="mx-btn mx-btn-sm mx-btn-outlined"
                          style={{ height: 22, fontSize: 11, padding: '0 7px' }}
                          onClick={() => onOpenRun(r.id)}
                        >
                          {t.orchOpenView}
                        </button>
                      )}
                    </div>
                  </div>
                  <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{r.goal}</div>

                  {(r.worktreeBranch || r.tokenUsage?.totalTokens) && (
                    <div className="mono tabular" style={{ display: 'flex', gap: 8, flexWrap: 'wrap', fontSize: 11, color: 'var(--mx-subtext)' }}>
                      {r.worktreeBranch && (
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                          <FolderGit2 size={11} />
                          <span>{r.worktreeBranch}</span>
                        </span>
                      )}
                      {r.tokenUsage?.totalTokens ? <span>{r.tokenUsage.totalTokens.toLocaleString()} tok</span> : null}
                    </div>
                  )}

                  {r.pendingGate && (
                    <div
                      className="mx-subcard"
                      style={{
                        padding: '6px 8px',
                        borderColor: 'var(--mx-warning)',
                        fontSize: 12,
                      }}
                    >
                      <div style={{ fontWeight: 600, color: 'var(--mx-warning)' }}>{r.pendingGate.title}</div>
                      {r.pendingGate.summary && (
                        <div style={{ color: 'var(--mx-subtext)', marginTop: 2 }}>{r.pendingGate.summary}</div>
                      )}
                    </div>
                  )}

                  {r.error && (
                    <div
                      className="mx-callout-danger"
                      style={{
                        display: 'flex',
                        alignItems: 'flex-start',
                        gap: 6,
                        padding: '6px 8px',
                        fontSize: 11.5,
                      }}
                    >
                      <AlertTriangle size={13} style={{ flexShrink: 0, marginTop: 1 }} />
                      <span>{r.error}</span>
                    </div>
                  )}

                  {r.steps.length > 0 && (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 4, borderTop: '1px solid var(--mx-hairline)', paddingTop: 6 }}>
                      {r.steps.map((s) => (
                        <div key={s.id} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 12 }}>
                          <span>
                            <strong>{s.role}</strong> · {s.agentLabel || s.agent}
                          </span>
                          <span className="mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>{s.status}</span>
                        </div>
                      ))}
                    </div>
                  )}

                  <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                    {r.status.startsWith('awaiting_') && (
                      <>
                        <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" disabled={busy} onClick={() => void approveRun(r.id, 'approve')}>
                          <Check size={12} />
                          <span>{t.orchApprove}</span>
                        </button>
                        <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" disabled={busy} onClick={() => void approveRun(r.id, 'reject')}>
                          <X size={12} />
                          <span>{t.orchReject}</span>
                        </button>
                      </>
                    )}
                    {(r.status === 'pending' || r.status === 'running' || r.status === 'waiting_decision' || r.status.startsWith('awaiting_')) && (
                      <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={busy} onClick={() => void cancelRun(r.id)}>
                        <Square size={11} />
                        <span>{t.stop}</span>
                      </button>
                    )}
                    {canRetry && (
                      <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" disabled={busy} onClick={() => void retryRun(r.id)}>
                        <RotateCcw size={12} />
                        <span>{t.orchRetryRun}</span>
                      </button>
                    )}
                    {isTerminal && r.worktreePath && (
                      <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" disabled={busy} onClick={() => setCleanupTarget(r)}>
                        <Trash2 size={12} />
                        <span>{t.orchCleanupWorktree}</span>
                      </button>
                    )}
                    {isTerminal && (
                      <button type="button" className="mx-btn mx-btn-sm mx-btn-danger" disabled={busy} onClick={() => setDeleteTarget(r)}>
                        <Trash2 size={12} />
                        <span>{t.orchDeleteRun}</span>
                      </button>
                    )}
                  </div>

                  {isTerminal && (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 6, borderTop: '1px solid var(--mx-hairline)', paddingTop: 6 }}>
                      <input
                        type="text"
                        className="mx-input"
                        style={{ height: 30, fontSize: 12 }}
                        placeholder={t.orchFollowUpPlaceholder}
                        value={fu.text}
                        onChange={(e) =>
                          setFollowUpDrafts((prev) => ({
                            ...prev,
                            [r.id]: { text: e.target.value, replan: Boolean(prev[r.id]?.replan) },
                          }))
                        }
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' && fu.text.trim() && !busy) {
                            e.preventDefault();
                            void sendFollowUp(r.id);
                          }
                        }}
                      />
                      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
                        <label style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11.5, color: 'var(--mx-subtext)', cursor: 'pointer' }}>
                          <input
                            type="checkbox"
                            className="mx-checkbox"
                            checked={fu.replan}
                            onChange={(e) =>
                              setFollowUpDrafts((prev) => ({
                                ...prev,
                                [r.id]: { text: prev[r.id]?.text ?? '', replan: e.target.checked },
                              }))
                            }
                          />
                          <span>{t.orchReplan}</span>
                        </label>
                        <button
                          type="button"
                          className="mx-btn mx-btn-sm mx-btn-outlined"
                          disabled={busy || !fu.text.trim()}
                          onClick={() => void sendFollowUp(r.id)}
                        >
                          <Send size={11} />
                          <span>{t.orchSendFollowUp}</span>
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </>
      )}

      <ConfirmDialog
        open={Boolean(cleanupTarget)}
        title={t.orchCleanupWorktree}
        message={`Remove isolated orchestrator worktree "${cleanupTarget?.worktreeBranch || cleanupTarget?.worktreePath || ''}"?`}
        confirmLabel={t.orchCleanupWorktree}
        cancelLabel={t.cancel}
        danger
        busy={busy}
        onConfirm={() => void confirmCleanupWorktree()}
        onCancel={() => setCleanupTarget(null)}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={t.orchDeleteConfirmTitle}
        message={`${t.orchDeleteConfirmMsg} ("${deleteTarget?.title || deleteTarget?.goal || deleteTarget?.id || ''}")`}
        confirmLabel={t.orchDeleteRun}
        cancelLabel={t.cancel}
        danger
        busy={busy}
        onConfirm={() => void confirmDeleteRun()}
        onCancel={() => setDeleteTarget(null)}
      />
    </div>
  );
}
