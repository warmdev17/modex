import { describe, expect, it } from 'vitest';
import {
  computePipelineStageStates,
  decodeHistoryMessages,
  extractPendingPlanFromHistory,
  filterSidebarSessions,
  formatCompactTokens,
  mergeOlderHistoryMessages,
  parseAccountLoginUpdate,
  parseAccountSummaries,
  parseAgentsList,
  parseCheckpointsList,
  parseDecisionEvent,
  parseGitStashes,
  parseGitStatus,
  parseHostUpdateApplyResult,
  parseHostUpdateCheck,
  parseLoginStartResult,
  parseOrchestratorConfig,
  parseOrchestratorRun,
  parseOrchestratorRuns,
  parseThreadStatus,
  parseThreadsList,
  parseThreadsUpdated,
  sanitizeUiText,
  settleHistoricalRunningTools,
  upsertOrchestratorRun,
} from '../lib/parsers';
import { applyThreadsUpdatedToSessionList } from '../state/useModexStore';
import { tokenizeCodeLine } from '../lib/syntax';

describe('Modex Protocol Parsers & State Synchronisation', () => {
  it('strips control bytes and BiDi overrides cleanly', () => {
    expect(sanitizeUiText('hello\u0007\u202Eworld\nok')).toBe('helloworld\nok');
  });

  it('parses agents list and capabilities', () => {
    const out = parseAgentsList({
      data: [
        { id: 'codex', label: 'Codex', ready: true, auth_summary: 'ChatGPT Plus', capabilities: ['steer', 'plan_mode'] },
        { id: 'opencode', label: 'OpenCode', ready: false, reason: 'No provider key' },
      ],
    });
    expect(out).toHaveLength(2);
    expect(out[0].ready).toBe(true);
    expect(out[0].capabilities).toContain('steer');
    expect(out[1].reason).toBe('No provider key');
  });

  it('parses threads list sorted descending by updatedAt recency', () => {
    const list = parseThreadsList(
      {
        data: [
          { id: 't-old', title: 'Older', cwd: '/repo/a', updated_at: 1000 },
          { id: 't-new', title: 'Newer', cwd: '/repo/b', updated_at: 2000 },
        ],
      },
      'codex',
    );
    expect(list.map((s) => s.id)).toEqual(['t-new', 't-old']);
    expect(list[0].updatedAt).toBe(2000 * 1000);
  });

  it('applies threads/updated notifications across rename, archive, delete, and project_deleted', () => {
    const seed = [
      { id: 't1', agent: 'codex', title: 'One', workspace: '/a', projectId: 'p1', updatedAt: 100 },
      { id: 't2', agent: 'codex', title: 'Two', workspace: '/a', projectId: 'p1', updatedAt: 90 },
    ];
    const evRename = parseThreadsUpdated({ action: 'renamed', thread_id: 't1', title: 'Renamed One' })!;
    expect(applyThreadsUpdatedToSessionList(seed, evRename, false)[0].title).toBe('Renamed One');

    const evArch = parseThreadsUpdated({ action: 'archived', thread_id: 't1' })!;
    expect(applyThreadsUpdatedToSessionList(seed, evArch, false).map((s) => s.id)).toEqual(['t2']);

    const evProjDel = parseThreadsUpdated({ action: 'project_deleted', deleted_threads: ['t1', 't2'] })!;
    expect(applyThreadsUpdatedToSessionList(seed, evProjDel, false)).toEqual([]);
  });

  it('decodes history messages with user attachments, assistant tools, and command classification', () => {
    const msgs = decodeHistoryMessages([
      {
        id: 'u1',
        role: 'user',
        text: 'Inspect repo',
        attachments: [{ path: '/tmp/shot.png', name: 'shot.png', kind: 'image' }],
      },
      {
        id: 's1',
        role: 'command',
        command: 'go test ./...',
        status: 'completed',
        exit_code: 0,
      },
      {
        id: 'a1',
        role: 'assistant',
        text: 'Done!',
      },
    ]);
    expect(msgs).toHaveLength(2);
    expect(msgs[0].attachments[0].kind).toBe('image');
    expect(msgs[1].tools[0].status).toBe('completed');
  });

  it('parses decision/required approval and multi-question payloads', () => {
    const dec = parseDecisionEvent({
      decision_id: 'dec-1',
      method: 'item/commandExecution/requestApproval',
      thread_id: 't1',
      context: {
        command: 'rm -rf dist',
        availableDecisions: ['accept', 'decline'],
        questions: [
          {
            id: 'q1',
            otherId: 'q1_other',
            allowOther: true,
            question: 'Target?',
            options: [{ label: 'Linux', value: 'linux-x64' }],
          },
        ],
      },
    });
    expect(dec).not.toBeNull();
    expect(dec!.choices).toEqual(['accept', 'decline']);
    expect(dec!.questions[0].otherId).toBe('q1_other');
    expect(dec!.questions[0].options[0].value).toBe('linux-x64');

    const ocFileDec = parseDecisionEvent({
      decision_id: 'dec-oc',
      method: 'item/fileChange/requestApproval',
      thread_id: 'oc:ses_1',
      context: { reason: 'Write file' },
    });
    expect(ocFileDec!.choices).toEqual(['decline', 'cancel']);

    const unhandledPlan = extractPendingPlanFromHistory(
      [{ id: 'm1', role: 'assistant', text: '# Plan\n1. Do work', plan_proposal: true, plan_handled: false, turn_id: 't9' }],
      'agy:1',
    );
    expect(unhandledPlan?.itemId).toBe('m1');
    expect(unhandledPlan?.turnId).toBe('t9');

    const handledPlan = extractPendingPlanFromHistory(
      [{ id: 'm1', role: 'plan', text: '# Plan', plan_handled: true, turn_id: 't9' }],
      'cx:1',
    );
    expect(handledPlan).toBeNull();
  });

  it('parses git status, checkpoints, thread status quotas, and syntax tokens', () => {
    const git = parseGitStatus({
      is_repo: true,
      branch: 'feat/test',
      ahead: 2,
      behind: 0,
      staged_files: [{ path: 'a.ts', status: 'M', staged: true, added: 5, removed: 1 }],
      unstaged_files: [],
      total_files: 1,
      stash_count: 0,
    });
    expect(git.branch).toBe('feat/test');
    expect(git.stagedFiles[0].path).toBe('a.ts');

    const cps = parseCheckpointsList({
      data: [{ id: 'cp-1', summary: 'Before refactor', created_at: '2026-12-16T00:00:00Z' }],
    });
    expect(cps[0].id).toBe('cp-1');

    const st = parseThreadStatus({
      session: { model: 'gpt-5-codex', collaboration_mode: 'plan', available_modes: ['default', 'plan'] },
      token_usage: { last: { totalTokens: 1200 }, modelContextWindow: 200000 },
    });
    expect(st.mode).toBe('plan');
    expect(st.usage?.contextTokens).toBe(1200);

    const toks = tokenizeCodeLine('const x = "hi"; // note', 'ts');
    expect(toks.some((t) => t.role === 'keyword' && t.text === 'const')).toBe(true);
    expect(toks.some((t) => t.role === 'string')).toBe(true);
    expect(toks.some((t) => t.role === 'comment')).toBe(true);
  });

  it('parses accounts, orchestrator config/runs, git stashes, and host update reports', () => {
    const sums = parseAccountSummaries({
      data: [
        {
          agent: 'codex',
          label: 'Codex',
          multi_account: true,
          installed: true,
          ready: true,
          auth_status: 'signed_in',
          accounts: [
            { id: 'default', label: 'Personal', active: true, ready: true, removable: false },
            { id: 'work', label: 'Work', active: false, ready: true, removable: true },
          ],
        },
      ],
    });
    expect(sums).toHaveLength(1);
    expect(sums[0].accounts).toHaveLength(2);
    expect(sums[0].accounts[1].removable).toBe(true);

    const login = parseLoginStartResult({
      login_id: 'lg-1',
      mode: 'device_code',
      agent: 'codex',
      account_id: 'work',
      verification_url: 'https://auth.openai.com/device',
      user_code: 'ABCD-1234',
    });
    expect(login.mode).toBe('device_code');
    expect(login.userCode).toBe('ABCD-1234');

    const upd = parseAccountLoginUpdate({ login_id: 'lg-1', agent: 'codex', account_id: 'work', status: 'completed' });
    expect(upd?.status).toBe('completed');

    const cfg = parseOrchestratorConfig({
      version: 1,
      roles: [
        { role: 'planner', agent: 'antigravity', account_id: 'default', ready: true, is_default: true },
        { role: 'implementer', agent: 'codex', account_id: 'work', model: 'gpt-5-codex', ready: true, is_default: false },
        { role: 'reviewer', agent: 'claude', account_id: 'default', ready: true, is_default: true },
        { role: 'deployer', agent: 'codex', account_id: 'default', ready: true, is_default: true },
      ],
      worktree_isolation: true,
      require_plan_approval: true,
      require_deploy_approval: false,
      reuse_role_threads: true,
      soft_token_budget: 250000,
    });
    expect(cfg.roles.map((r) => r.role)).toEqual(['planner', 'implementer', 'reviewer', 'deployer']);
    expect(cfg.softTokenBudget).toBe(250000);

    const run = parseOrchestratorRun({
      run: {
        id: 'orch_0123456789abcdef',
        goal: 'Ship parity',
        status: 'failed',
        workspace: '/repo',
        worktree_path: '/repo/.worktrees/orch',
        worktree_branch: 'orch/ship',
        error: 'review failed',
        token_usage: { total_tokens: 4200 },
        steps: [],
      },
    });
    expect(run?.worktreeBranch).toBe('orch/ship');
    expect(run?.tokenUsage?.totalTokens).toBe(4200);

    const stashes = parseGitStashes({
      stashes: [{ ref: 'stash@{0}', message: 'WIP test', created_at: '2026-12-17T00:00:00Z' }],
    });
    expect(stashes).toHaveLength(1);
    expect(stashes[0].ref).toBe('stash@{0}');

    const check = parseHostUpdateCheck({
      current_version: '0.1.0-dev.98',
      latest_version: 'v0.1.0-dev.99',
      update_available: true,
      prerelease: true,
      release_url: 'https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.99',
      asset_size: 15_000_000,
      reload_supported: true,
    });
    expect(check.updateAvailable).toBe(true);
    expect(check.reloadSupported).toBe(true);

    const applied = parseHostUpdateApplyResult({
      updated: true,
      current_version: '0.1.0-dev.98',
      target_version: 'v0.1.0-dev.99',
      install_dir: '/home/user/.local/bin',
      asset_name: 'modex-linux-amd64.tar.gz',
      sha256: 'abc',
      reload_supported: true,
      reload_armed: true,
      reload_note: 'Host reload armed.',
    });
    expect(applied.reloadArmed).toBe(true);

    const unsafeLogin = parseLoginStartResult({
      mode: 'device_code',
      agent: 'codex',
      account_id: 'default',
      verification_url: 'javascript:alert(1)',
    });
    expect(unsafeLogin.verificationUrl).toBeUndefined();

    const unsafeUpdate = parseHostUpdateCheck({
      current_version: '0.1.0',
      latest_version: 'v0.2.0',
      update_available: true,
      release_url: 'data:text/html,<script>',
    });
    expect(unsafeUpdate.releaseUrl).toBe('');
  });

  it('settles stale historical running tools while keeping live trailing assistant tools when turn is active', () => {
    const msgs = [
      {
        id: 'm1',
        role: 'assistant' as const,
        text: 'First reply',
        attachments: [],
        tools: [{ id: 't1', kind: 'command' as const, title: 'go test', status: 'running' as const }],
        createdAt: 1,
      },
      {
        id: 'm2',
        role: 'user' as const,
        text: 'Next',
        attachments: [],
        tools: [],
        createdAt: 2,
      },
      {
        id: 'm3',
        role: 'assistant' as const,
        text: '',
        attachments: [],
        tools: [{ id: 't2', kind: 'command' as const, title: 'cargo check', status: 'running' as const }],
        createdAt: 3,
      },
    ];

    const idleSettled = settleHistoricalRunningTools(msgs, false);
    expect(idleSettled[0].tools[0].status).toBe('completed');
    expect(idleSettled[2].tools[0].status).toBe('completed');

    const activeSettled = settleHistoricalRunningTools(msgs, true);
    expect(activeSettled[0].tools[0].status).toBe('completed');
    expect(activeSettled[2].tools[0].status).toBe('running');
  });

  it('parses extended orchestrator runs, filters child threads, computes stages, and sorts active runs first', () => {
    const rawRuns = parseOrchestratorRuns({
      data: [
        {
          id: 'run-done',
          title: 'Older completed run',
          goal: 'Ship UI',
          status: 'completed',
          workspace: '/repo/modex',
          source_thread_id: 'cx:source',
          final_summary: 'Delivered all checks.',
          updated_at: 1_700_000_002_000,
          created_at: 1_700_000_001_000,
          finished_at: 1_700_000_001_900,
          skip_deployer: true,
          token_usage: { input_tokens: 900, output_tokens: 600, total_tokens: 1500, estimated: true },
          role_threads: {
            implementer: { thread_id: 'oc:impl-step', agent: 'opencode' },
          },
          brief: {
            source_thread_id: 'cx:brief-source',
            goal: 'Ship UI',
            skip_planner: true,
          },
          steps: [
            { id: 's1', role: 'planner', status: 'skipped', agent: 'claude' },
            {
              id: 's2',
              role: 'implementer',
              round: 1,
              status: 'completed',
              agent: 'opencode',
              thread_id: 'oc:impl-step',
              output: 'Implemented UI',
              usage: { total_tokens: 1200 },
            },
            { id: 's3', role: 'reviewer', round: 1, status: 'completed', verdict: 'approved', agent: 'codex', thread_id: 'cx:rev-step' },
            { id: 's4', role: 'deployer', status: 'skipped', agent: 'codex' },
          ],
        },
        {
          id: 'run-gate',
          title: 'Active plan gate',
          goal: 'Refactor engine',
          status: 'awaiting_plan_approval',
          workspace: '/repo/modex',
          plan_text: '1. Split router\n2. Add tests',
          updated_at: 1_700_000_001_500,
          created_at: 1_700_000_001_200,
          pending_gate: {
            gate: 'plan_approval',
            step_id: 'p1',
            title: 'Review architecture plan',
            summary: 'Ready for review',
            prompted_at: 1450,
          },
          steps: [{ id: 'p1', role: 'planner', status: 'completed', agent: 'claude', thread_id: 'cl:plan-1' }],
        },
      ],
    });

    expect(rawRuns).toHaveLength(2);
    // Sorted descending by updatedAt recency (2000 > 1500).
    expect(rawRuns[0].id).toBe('run-done');
    expect(rawRuns[1].id).toBe('run-gate');
    expect(rawRuns[1].pendingGate?.gate).toBe('plan_approval');
    expect(rawRuns[1].planText).toContain('Split router');
    expect(rawRuns[0].finalSummary).toBe('Delivered all checks.');
    expect(rawRuns[0].brief?.skipPlanner).toBe(true);
    expect(rawRuns[0].roleThreads?.implementer?.threadId).toBe('oc:impl-step');
    expect(rawRuns[0].tokenUsage?.totalTokens).toBe(1500);
    expect(rawRuns[0].tokenUsage?.estimated).toBe(true);

    const parsedNull = parseOrchestratorRun({});
    expect(parsedNull).toBeNull();

    // Child step & role threads hidden, source threads preserved.
    const sessions = [
      { id: 'cx:source', agent: 'codex', title: 'Source Chat', workspace: '/repo/modex', projectId: 'p1', updatedAt: 100, archived: false },
      { id: 'cx:brief-source', agent: 'codex', title: 'Brief Source', workspace: '/repo/modex', projectId: 'p1', updatedAt: 90, archived: false },
      { id: 'oc:impl-step', agent: 'opencode', title: 'Impl child', workspace: '/repo/modex', projectId: 'p1', updatedAt: 80, archived: false },
      { id: 'cx:rev-step', agent: 'codex', title: 'Rev child', workspace: '/repo/modex', projectId: 'p1', updatedAt: 70, archived: false },
      { id: 'cl:plan-1', agent: 'claude', title: 'Plan child', workspace: '/repo/modex', projectId: 'p1', updatedAt: 60, archived: false },
      { id: 'cx:unrelated', agent: 'codex', title: 'Normal Chat', workspace: '/repo/modex', projectId: 'p1', updatedAt: 50, archived: false },
    ];
    const filtered = filterSidebarSessions(sessions, rawRuns);
    expect(filtered.map((s) => s.id)).toEqual(['cx:source', 'cx:brief-source', 'cx:unrelated']);

    // Stage states for plan gate, completed w/ skips, failed, and deploy gate.
    expect(computePipelineStageStates(rawRuns[1])).toEqual([
      { role: 'planner', state: 'gate' },
      { role: 'implementer', state: 'pending' },
      { role: 'reviewer', state: 'pending' },
      { role: 'deployer', state: 'pending' },
    ]);
    expect(computePipelineStageStates(rawRuns[0])).toEqual([
      { role: 'planner', state: 'done' },
      { role: 'implementer', state: 'done' },
      { role: 'reviewer', state: 'done' },
      { role: 'deployer', state: 'done' },
    ]);

    const failedRun = {
      ...rawRuns[0],
      status: 'failed',
      currentStepId: 's2',
      steps: [{ id: 's2', role: 'implementer', round: 1, agent: 'opencode', status: 'failed' }],
    };
    expect(computePipelineStageStates(failedRun).find((s) => s.role === 'implementer')?.state).toBe('failed');

    const deployGateRun = {
      ...rawRuns[0],
      skipDeployer: false,
      status: 'awaiting_deploy_approval',
      pendingGate: { gate: 'deploy_approval', title: 'Approve deploy' },
      steps: [
        { id: 's1', role: 'planner', round: 1, agent: 'claude', status: 'completed' },
        { id: 's2', role: 'implementer', round: 1, agent: 'opencode', status: 'completed' },
        { id: 's3', role: 'reviewer', round: 1, agent: 'codex', status: 'completed' },
      ],
    };
    expect(computePipelineStageStates(deployGateRun)).toEqual([
      { role: 'planner', state: 'done' },
      { role: 'implementer', state: 'done' },
      { role: 'reviewer', state: 'done' },
      { role: 'deployer', state: 'gate' },
    ]);

    expect(formatCompactTokens(420)).toBe('420');
    expect(formatCompactTokens(1500, true)).toBe('~1.5k');
    expect(formatCompactTokens(2_400_000)).toBe('2.4M');

    const upserted = upsertOrchestratorRun(rawRuns, { ...rawRuns[1], updatedAt: 1_700_000_002_500 });
    expect(upserted.map((r) => r.id)).toEqual(['run-gate', 'run-done']);
  });

  it('assigns unique hist-tools IDs per page and merges boundary tool-only pages on prepend', () => {
    const page1 = decodeHistoryMessages([
      { id: 'cmd-1', role: 'command', command: 'echo 1', status: 'completed' },
      { id: 'a-1', role: 'assistant', text: 'Done 1' },
    ]);
    const olderToolOnlyA = decodeHistoryMessages([
      { id: 'cmd-10', role: 'command', command: 'ls -la', status: 'completed' },
    ]);
    const olderToolOnlyB = decodeHistoryMessages([
      { id: 'cmd-20', role: 'command', command: 'pwd', status: 'completed' },
    ]);
    expect(olderToolOnlyA[0].id).toBe('hist-tools:cmd-10');
    expect(olderToolOnlyB[0].id).toBe('hist-tools:cmd-20');
    expect(olderToolOnlyA[0].id).not.toBe(olderToolOnlyB[0].id);

    const cur = decodeHistoryMessages([
      { id: 'cmd-10', role: 'command', command: 'ls -la', status: 'failed', exit_code: 1 },
      { id: 'a-mid', role: 'assistant', text: 'Finished check' },
    ]);
    const olderWithOverlap = decodeHistoryMessages([
      { id: 'u-0', role: 'user', text: 'Start check', duration_ms: 9000 },
      { id: 'cmd-09', role: 'command', command: 'whoami', status: 'completed' },
      { id: 'cmd-10', role: 'command', command: 'ls -la', status: 'running' },
    ]);

    const merged = mergeOlderHistoryMessages(olderWithOverlap, cur);
    expect(merged.map((m) => m.id)).toEqual(['u-0', 'a-mid']);
    expect(merged[1].tools.map((tool) => tool.id)).toEqual(['cmd-09', 'cmd-10']);
    // Newer copy in `current` wins on overlapping tool IDs
    expect(merged[1].tools[1].status).toBe('failed');
    expect(merged[1].tools[1].exitCode).toBe(1);
    expect(merged[1].durationMs).toBe(9000);

    // Repeating an identical older page does not duplicate messages
    expect(mergeOlderHistoryMessages(page1, page1)).toBe(page1);
  });

  it('populates active status in parseThreadsList across running, in_progress, active_turn, idle, and completed', () => {
    const list = parseThreadsList(
      {
        data: [
          { id: 't-run', title: 'Running', updated_at: 6, status: { type: 'running' } },
          { id: 't-inp', title: 'InProgress', updated_at: 5, status: 'in_progress' },
          { id: 't-turn', title: 'ActiveTurn', updated_at: 4, active_turn: 'turn-7' },
          { id: 't-idle', title: 'Idle', updated_at: 3, status: 'idle' },
          { id: 't-done', title: 'Done', updated_at: 2, status: { type: 'completed' } },
          { id: 't-unk', title: 'Unknown', updated_at: 1 },
        ],
      },
      'codex',
    );
    const byId = new Map(list.map((s) => [s.id, s.active]));
    expect(byId.get('t-run')).toBe(true);
    expect(byId.get('t-inp')).toBe(true);
    expect(byId.get('t-turn')).toBe(true);
    expect(byId.get('t-idle')).toBe(false);
    expect(byId.get('t-done')).toBe(false);
    expect(byId.get('t-unk')).toBeUndefined();
  });
});
