import { describe, expect, it } from 'vitest';
import {
  decodeHistoryMessages,
  extractPendingPlanFromHistory,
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
  parseThreadStatus,
  parseThreadsList,
  parseThreadsUpdated,
  sanitizeUiText,
  settleHistoricalRunningTools,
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
});
