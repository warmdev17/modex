import { describe, expect, it } from 'vitest';
import {
  decodeHistoryMessages,
  extractPendingPlanFromHistory,
  parseAgentsList,
  parseCheckpointsList,
  parseDecisionEvent,
  parseGitStatus,
  parseThreadStatus,
  parseThreadsList,
  parseThreadsUpdated,
  sanitizeUiText,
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
});
