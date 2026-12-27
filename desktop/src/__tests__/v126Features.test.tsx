import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import {
  GitDiffBody,
  buildDiffLineCommentQuote,
  buildUnifiedDiffRows,
} from '../components/GitDiffBody';
import { GitPanel } from '../components/GitPanel';
import { NewOrchestratorModal } from '../components/NewOrchestratorModal';
import { stringsFor } from '../i18n/strings';
import { ORCHESTRATOR_PRESETS } from '../lib/orchestratorPresets';
import { parseSideBySideDiff } from '../lib/sideBySideDiff';
import type { ModexWSClient } from '../lib/wsClient';

const EN = stringsFor('en');
const VI = stringsFor('vi');

describe('Feature 2B — Inline Diff Line Comment', () => {
  it('computes oldLine and newLine accurately in Unified and Split modes across ctx, del, add, new-file, and omitted-count hunks', () => {
    const diff = [
      'diff --git a/src/sample.ts b/src/sample.ts',
      'index 1111111..2222222 100644',
      '--- a/src/sample.ts',
      '+++ b/src/sample.ts',
      '@@ -10,4 +20,4 @@',
      ' const keep = 1;',
      '-const oldVal = 2;',
      '+const newVal = 2;',
      ' export default keep;',
      '\\ No newline at end of file',
      '@@ -30 +42 @@',
      '-oldOnly();',
      '+newOnly();',
      '@@ -0,0 +1,2 @@',
      '+lineOne();',
      '+lineTwo();',
      '@@ bad header @@',
      '+unknownLine();',
    ].join('\n');

    const unified = buildUnifiedDiffRows(diff, 'src/sample.ts');
    // File headers remain null
    expect(unified[0].oldLine).toBeNull();
    expect(unified[0].newLine).toBeNull();
    expect(unified[3].oldLine).toBeNull();
    expect(unified[3].newLine).toBeNull();
    // Hunk 1 header
    expect(unified[4].cls).toBe('hunk');
    expect(unified[4].oldLine).toBeNull();
    expect(unified[4].newLine).toBeNull();
    // ctx, del, add, ctx
    expect([unified[5].oldLine, unified[5].newLine]).toEqual([10, 20]);
    expect([unified[6].oldLine, unified[6].newLine]).toEqual([11, null]);
    expect([unified[7].oldLine, unified[7].newLine]).toEqual([null, 21]);
    expect([unified[8].oldLine, unified[8].newLine]).toEqual([12, 22]);
    // No newline marker stays null
    expect([unified[9].oldLine, unified[9].newLine]).toEqual([null, null]);
    // Hunk 2 with omitted counts (defaults to 1)
    expect([unified[11].oldLine, unified[11].newLine]).toEqual([30, null]);
    expect([unified[12].oldLine, unified[12].newLine]).toEqual([null, 42]);
    // Hunk 3 new file starting at 0,0 -> +1,2
    expect([unified[14].oldLine, unified[14].newLine]).toEqual([null, 1]);
    expect([unified[15].oldLine, unified[15].newLine]).toEqual([null, 2]);
    // Malformed hunk header produces null line numbers
    expect([unified[17].oldLine, unified[17].newLine]).toEqual([null, null]);

    const split = parseSideBySideDiff(diff, 'src/sample.ts');
    const hunk1Rows = split.filter((r) => r.type === 'context' || r.type === 'change');
    expect(hunk1Rows[0].left?.lineNo).toBe(10);
    expect(hunk1Rows[0].right?.lineNo).toBe(20);
    expect(hunk1Rows[1].left?.lineNo).toBe(11);
    expect(hunk1Rows[1].right?.lineNo).toBe(21);
    expect(hunk1Rows[2].left?.lineNo).toBe(12);
    expect(hunk1Rows[2].right?.lineNo).toBe(22);
    // Hunk 2 omitted count
    expect(hunk1Rows[3].left?.lineNo).toBe(30);
    expect(hunk1Rows[3].right?.lineNo).toBe(42);
    // Hunk 3 new file adds
    expect(hunk1Rows[4].left).toBeUndefined();
    expect(hunk1Rows[4].right?.lineNo).toBe(1);
    expect(hunk1Rows[5].right?.lineNo).toBe(2);
  });

  it('formats buildDiffLineCommentQuote with dynamic backtick fences and concise markers', () => {
    expect(buildDiffLineCommentQuote('src\\app.ts', 42, 'add', 'const x = 1;')).toBe(
      'Review `src/app.ts:42` (`+`):\n```diff\n+const x = 1;\n```',
    );
    expect(buildDiffLineCommentQuote('src/app.ts', null, 'del', 'const old = ``tpl``;')).toBe(
      'Review `src/app.ts` (`-`):\n```diff\n-const old = ``tpl``;\n```',
    );
    expect(buildDiffLineCommentQuote('docs/note.md', 7, 'ctx', 'const fence = "```ts";')).toBe(
      'Review `docs/note.md:7` (`context`):\n````diff\n const fence = "```ts";\n````',
    );
    expect(buildDiffLineCommentQuote('docs/deep.md', 9, 'add', '`````nested`````')).toBe(
      'Review `docs/deep.md:9` (`+`):\n``````diff\n+`````nested`````\n``````',
    );
  });

  it('sends draft-only line comment quotes from Unified and Split gutter buttons without nesting interactive controls or triggering selection', () => {
    const diff = [
      '@@ -10,3 +20,3 @@',
      ' const keep = true;',
      '-const oldName = "```";',
      '+const newName = "ok";',
      ' return keep;',
    ].join('\n');
    const onQuote = vi.fn();
    const onLineClick = vi.fn();
    const onChangeMode = vi.fn();

    const { rerender } = render(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/demo.ts', staged: false, text: diff }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={onChangeMode}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
        onQuoteToComposer={onQuote}
      />,
    );

    const unifiedButtons = Array.from(document.querySelectorAll<HTMLButtonElement>('.mx-diff-gutter-btn'));
    expect(unifiedButtons.length).toBe(4);
    for (const btn of unifiedButtons) {
      expect(btn.getAttribute('aria-label')).toBeTruthy();
      expect(btn.getAttribute('title')).toBeTruthy();
      expect(btn.closest('[role="button"]')).toBeNull();
    }

    fireEvent.click(screen.getByRole('button', { name: EN.gitCommentLine(20) }));
    fireEvent.click(screen.getByRole('button', { name: EN.gitCommentLine(11) }));
    fireEvent.click(screen.getByRole('button', { name: EN.gitCommentLine(21) }));

    expect(onLineClick).not.toHaveBeenCalled();
    expect(onQuote).toHaveBeenNthCalledWith(
      1,
      'Review `src/demo.ts:20` (`context`):\n```diff\n const keep = true;\n```',
    );
    expect(onQuote).toHaveBeenNthCalledWith(
      2,
      'Review `src/demo.ts:11` (`-`):\n````diff\n-const oldName = "```";\n````',
    );
    expect(onQuote).toHaveBeenNthCalledWith(
      3,
      'Review `src/demo.ts:21` (`+`):\n```diff\n+const newName = "ok";\n```',
    );

    // Switch to Split mode and verify left/right gutter triggers.
    onQuote.mockClear();
    rerender(
      <GitDiffBody
        t={VI}
        selectedDiff={{ path: 'src/demo.ts', staged: false, text: diff }}
        loadingDiff={false}
        diffViewMode="split"
        onChangeDiffViewMode={onChangeMode}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
        onQuoteToComposer={onQuote}
      />,
    );

    const splitGrid = screen.getByTestId('mx-diff-split-grid');
    const splitButtons = Array.from(splitGrid.querySelectorAll<HTMLButtonElement>('.mx-diff-gutter-btn'));
    expect(splitButtons.length).toBe(6);
    for (const btn of splitButtons) {
      expect(btn.getAttribute('aria-label')).toBeTruthy();
      expect(btn.getAttribute('title')).toBeTruthy();
      expect(btn.closest('[role="button"]')).toBeNull();
    }

    fireEvent.click(screen.getByRole('button', { name: VI.gitCommentLine(11) }));
    fireEvent.click(screen.getByRole('button', { name: VI.gitCommentLine(21) }));
    fireEvent.click(screen.getByRole('button', { name: VI.gitCommentLine(22) }));

    expect(onLineClick).not.toHaveBeenCalled();
    expect(onQuote).toHaveBeenNthCalledWith(
      1,
      'Review `src/demo.ts:11` (`-`):\n````diff\n-const oldName = "```";\n````',
    );
    expect(onQuote).toHaveBeenNthCalledWith(
      2,
      'Review `src/demo.ts:21` (`+`):\n```diff\n+const newName = "ok";\n```',
    );
    expect(onQuote).toHaveBeenNthCalledWith(
      3,
      'Review `src/demo.ts:22` (`context`):\n```diff\n return keep;\n```',
    );

    // Loading state disables gutter buttons.
    rerender(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/demo.ts', staged: false, text: diff }}
        loadingDiff
        diffViewMode="unified"
        onChangeDiffViewMode={onChangeMode}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
        onQuoteToComposer={onQuote}
      />,
    );
    for (const btn of Array.from(document.querySelectorAll<HTMLButtonElement>('.mx-diff-gutter-btn'))) {
      expect(btn.disabled).toBe(true);
    }

    // Without onQuoteToComposer, static line numbers are rendered with no comment buttons.
    rerender(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/demo.ts', staged: false, text: diff }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={onChangeMode}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
      />,
    );
    expect(document.querySelectorAll('.mx-diff-gutter-btn').length).toBe(0);
    expect(document.querySelectorAll('.mx-diff-gutter-num-static').length).toBe(4);
  });
});

describe('Feature 2C — Orchestrator Workflow Presets', () => {
  it('defines bugfix, audit, refactor, and release presets with bilingual text and exact skip flags', () => {
    expect(ORCHESTRATOR_PRESETS.map((p) => p.id)).toEqual(['bugfix', 'audit', 'refactor', 'release']);
    for (const preset of ORCHESTRATOR_PRESETS) {
      expect(preset.label.en.trim().length).toBeGreaterThan(0);
      expect(preset.label.vi.trim().length).toBeGreaterThan(0);
      expect(preset.goalTemplate.en.trim().length).toBeGreaterThan(0);
      expect(preset.goalTemplate.vi.trim().length).toBeGreaterThan(0);
      expect(preset.skipPlanner).toBe(false);
      expect(preset.skipDeployer).toBe(preset.id !== 'release');
    }
  });

  it('populates goal, skipPlanner, and skipDeployer on chip click without auto-submitting, and resets cleanly', () => {
    const onStart = vi.fn().mockResolvedValue({ id: 'run-1' });
    const onClose = vi.fn();

    const { rerender } = render(
      <NewOrchestratorModal
        t={EN}
        open
        projects={[{ id: 'p1', name: 'modex', root: '/repo/modex', roots: ['/repo/modex'] }]}
        defaultWorkspace="/repo/modex"
        onClose={onClose}
        onStart={onStart}
      />,
    );

    const group = screen.getByRole('group', { name: EN.orchPresetsLabel });
    const chips = Array.from(group.querySelectorAll<HTMLButtonElement>('.mx-orch-preset-chip'));
    expect(chips.length).toBe(4);

    const goalInput = screen.getByPlaceholderText(EN.orchGoalPlaceholder) as HTMLTextAreaElement;
    const skipPlanner = screen.getByLabelText(EN.orchSkipPlanner) as HTMLInputElement;
    const skipDeployer = screen.getByLabelText(EN.orchSkipDeployer) as HTMLInputElement;

    // Click Bugfix
    fireEvent.click(screen.getByRole('button', { name: EN.orchPresetBugfix }));
    expect(goalInput.value).toBe(EN.orchPresetBugfixGoal);
    expect(skipPlanner.checked).toBe(false);
    expect(skipDeployer.checked).toBe(true);
    expect(screen.getByRole('button', { name: EN.orchPresetBugfix }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('button', { name: EN.orchPresetRelease }).getAttribute('aria-pressed')).toBe('false');
    expect(onStart).not.toHaveBeenCalled();

    // Click Release
    fireEvent.click(screen.getByRole('button', { name: EN.orchPresetRelease }));
    expect(goalInput.value).toBe(EN.orchPresetReleaseGoal);
    expect(skipPlanner.checked).toBe(false);
    expect(skipDeployer.checked).toBe(false);
    expect(screen.getByRole('button', { name: EN.orchPresetBugfix }).getAttribute('aria-pressed')).toBe('false');
    expect(screen.getByRole('button', { name: EN.orchPresetRelease }).getAttribute('aria-pressed')).toBe('true');
    expect(onStart).not.toHaveBeenCalled();

    // Manual edit clears active preset highlight
    fireEvent.change(goalInput, { target: { value: 'Custom release note' } });
    expect(screen.getByRole('button', { name: EN.orchPresetRelease }).getAttribute('aria-pressed')).toBe('false');

    // Audit preset followed by checkbox toggle clears active highlight
    fireEvent.click(screen.getByRole('button', { name: EN.orchPresetAudit }));
    expect(goalInput.value).toBe(EN.orchPresetAuditGoal);
    expect(skipDeployer.checked).toBe(true);
    fireEvent.click(skipPlanner);
    expect(skipPlanner.checked).toBe(true);
    expect(screen.getByRole('button', { name: EN.orchPresetAudit }).getAttribute('aria-pressed')).toBe('false');

    // Vietnamese locale renders localized chips and goal templates
    rerender(
      <NewOrchestratorModal
        t={VI}
        open={false}
        projects={[{ id: 'p1', name: 'modex', root: '/repo/modex', roots: ['/repo/modex'] }]}
        defaultWorkspace="/repo/modex"
        onClose={onClose}
        onStart={onStart}
      />,
    );
    rerender(
      <NewOrchestratorModal
        t={VI}
        open
        projects={[{ id: 'p1', name: 'modex', root: '/repo/modex', roots: ['/repo/modex'] }]}
        defaultWorkspace="/repo/modex"
        onClose={onClose}
        onStart={onStart}
      />,
    );

    expect(screen.getByRole('button', { name: VI.orchPresetRefactor }).getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(screen.getByRole('button', { name: VI.orchPresetRefactor }));
    const viGoal = screen.getByPlaceholderText(VI.orchGoalPlaceholder) as HTMLTextAreaElement;
    expect(viGoal.value).toBe(VI.orchPresetRefactorGoal);
    expect((screen.getByLabelText(VI.orchSkipPlanner) as HTMLInputElement).checked).toBe(false);
    expect((screen.getByLabelText(VI.orchSkipDeployer) as HTMLInputElement).checked).toBe(true);
    expect(onStart).not.toHaveBeenCalled();
  });
});

describe('Wave 3 — Hunk-Level Git Stage / Unstage / Discard', () => {
  const multiHunkDiff = [
    'diff --git a/src/hunks.ts b/src/hunks.ts',
    'index 1111111..2222222 100644',
    '--- a/src/hunks.ts',
    '+++ b/src/hunks.ts',
    '@@ -1,2 +1,2 @@',
    '-const a = 1;',
    '+const a = 2;',
    ' keepA();',
    '@@ -10,2 +10,2 @@',
    '-const b = 1;',
    '+const b = 2;',
    ' keepB();',
  ].join('\n');

  function makeMockClient(
    handler: (method: string, params: Record<string, unknown>) => Promise<unknown>,
  ): ModexWSClient {
    return { call: vi.fn(handler) } as unknown as ModexWSClient;
  }

  it('wires 0-based hunk stage/unstage callbacks in Unified & Split modes without nested interactive controls', () => {
    const onStageHunk = vi.fn();
    const onDiscardHunk = vi.fn();
    const onLineClick = vi.fn();
    const onQuote = vi.fn();

    const { rerender } = render(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/hunks.ts', staged: false, text: multiHunkDiff }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
        onQuoteToComposer={onQuote}
        onStageHunk={onStageHunk}
        onDiscardHunk={onDiscardHunk}
      />,
    );

    // Every hunk action button has explicit aria-label and is not nested inside [role="button"].
    const stageButtons = Array.from(document.querySelectorAll<HTMLButtonElement>('.mx-diff-hunk-btn'));
    expect(stageButtons.length).toBe(4);
    for (const btn of stageButtons) {
      expect(btn.getAttribute('aria-label')).toBeTruthy();
      expect(btn.closest('[role="button"]')).toBeNull();
    }

    fireEvent.click(screen.getByRole('button', { name: EN.gitStageHunkAria(1) }));
    fireEvent.click(screen.getByRole('button', { name: EN.gitStageHunkAria(2) }));
    expect(onStageHunk).toHaveBeenNthCalledWith(1, 0);
    expect(onStageHunk).toHaveBeenNthCalledWith(2, 1);
    expect(onLineClick).not.toHaveBeenCalled();

    // Switch to Split mode: 0-based hunk indices stay aligned across separator rows.
    onStageHunk.mockClear();
    rerender(
      <GitDiffBody
        t={VI}
        selectedDiff={{ path: 'src/hunks.ts', staged: false, text: multiHunkDiff }}
        loadingDiff={false}
        diffViewMode="split"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
        onQuoteToComposer={onQuote}
        onStageHunk={onStageHunk}
        onDiscardHunk={onDiscardHunk}
      />,
    );

    const splitGrid = screen.getByTestId('mx-diff-split-grid');
    expect(splitGrid.querySelectorAll('.mx-diff-hunk-row').length).toBe(2);
    for (const btn of Array.from(splitGrid.querySelectorAll<HTMLButtonElement>('.mx-diff-hunk-btn'))) {
      expect(btn.getAttribute('aria-label')).toBeTruthy();
      expect(btn.closest('[role="button"]')).toBeNull();
    }
    fireEvent.click(screen.getByRole('button', { name: VI.gitStageHunkAria(1) }));
    fireEvent.click(screen.getByRole('button', { name: VI.gitStageHunkAria(2) }));
    expect(onStageHunk).toHaveBeenNthCalledWith(1, 0);
    expect(onStageHunk).toHaveBeenNthCalledWith(2, 1);
    expect(onLineClick).not.toHaveBeenCalled();

    // Staged diff renders only Unstage hunk (no Discard button).
    onStageHunk.mockClear();
    rerender(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/hunks.ts', staged: true, text: multiHunkDiff }}
        loadingDiff={false}
        diffViewMode="split"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
        onStageHunk={onStageHunk}
        onDiscardHunk={onDiscardHunk}
      />,
    );
    expect(screen.queryByRole('button', { name: EN.gitDiscardHunkAria(1) })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: EN.gitUnstageHunkAria(2) }));
    expect(onStageHunk).toHaveBeenCalledWith(1);

    // hunkBusy disables buttons in place without unmounting them.
    rerender(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/hunks.ts', staged: true, text: multiHunkDiff }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={onLineClick}
        onClearDiffSelection={vi.fn()}
        onStageHunk={onStageHunk}
        hunkBusy
      />,
    );
    for (const btn of Array.from(document.querySelectorAll<HTMLButtonElement>('.mx-diff-hunk-btn'))) {
      expect(btn.disabled).toBe(true);
    }
  });

  it('requires two-click inline discard confirmation and resets on Escape, diff change, and mode switch', () => {
    const onDiscardHunk = vi.fn();
    const { rerender } = render(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/hunks.ts', staged: false, text: multiHunkDiff }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={vi.fn()}
        onClearDiffSelection={vi.fn()}
        onDiscardHunk={onDiscardHunk}
      />,
    );

    // First click arms confirm without discarding.
    const discard1 = screen.getByRole('button', { name: EN.gitDiscardHunkAria(1) });
    fireEvent.click(discard1);
    expect(onDiscardHunk).not.toHaveBeenCalled();
    const confirm1 = screen.getByRole('button', { name: EN.gitDiscardHunkConfirmAria(1) });
    expect(confirm1.textContent).toBe('Confirm discard?');
    expect(confirm1.getAttribute('aria-pressed')).toBe('true');

    // Escape resets confirmation.
    fireEvent.keyDown(confirm1, { key: 'Escape' });
    expect(screen.queryByRole('button', { name: EN.gitDiscardHunkConfirmAria(1) })).toBeNull();
    expect(screen.getByRole('button', { name: EN.gitDiscardHunkAria(1) }).textContent).toBe('Discard');

    // Arm hunk 1, then arm hunk 2 -> only hunk 2 stays armed.
    fireEvent.click(screen.getByRole('button', { name: EN.gitDiscardHunkAria(1) }));
    fireEvent.click(screen.getByRole('button', { name: EN.gitDiscardHunkAria(2) }));
    expect(screen.queryByRole('button', { name: EN.gitDiscardHunkConfirmAria(1) })).toBeNull();
    expect(screen.getByRole('button', { name: EN.gitDiscardHunkConfirmAria(2) })).toBeTruthy();

    // Global Escape also resets confirmation.
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('button', { name: EN.gitDiscardHunkConfirmAria(2) })).toBeNull();

    // Diff text change resets confirmation.
    fireEvent.click(screen.getByRole('button', { name: EN.gitDiscardHunkAria(1) }));
    expect(screen.getByRole('button', { name: EN.gitDiscardHunkConfirmAria(1) })).toBeTruthy();
    rerender(
      <GitDiffBody
        t={EN}
        selectedDiff={{ path: 'src/other.ts', staged: false, text: multiHunkDiff }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={vi.fn()}
        onClearDiffSelection={vi.fn()}
        onDiscardHunk={onDiscardHunk}
      />,
    );
    expect(screen.queryByRole('button', { name: EN.gitDiscardHunkConfirmAria(1) })).toBeNull();

    // Mode switch resets confirmation.
    fireEvent.click(screen.getByRole('button', { name: EN.gitDiscardHunkAria(1) }));
    expect(screen.getByRole('button', { name: EN.gitDiscardHunkConfirmAria(1) })).toBeTruthy();
    rerender(
      <GitDiffBody
        t={VI}
        selectedDiff={{ path: 'src/other.ts', staged: false, text: multiHunkDiff }}
        loadingDiff={false}
        diffViewMode="split"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={vi.fn()}
        onClearDiffSelection={vi.fn()}
        onDiscardHunk={onDiscardHunk}
      />,
    );
    expect(screen.queryByRole('button', { name: VI.gitDiscardHunkConfirmAria(1) })).toBeNull();

    // Second click in Vietnamese locale executes discard with exact 0-based index.
    fireEvent.click(screen.getByRole('button', { name: VI.gitDiscardHunkAria(2) }));
    const viConfirm = screen.getByRole('button', { name: VI.gitDiscardHunkConfirmAria(2) });
    expect(viConfirm.textContent).toBe('Xác nhận hủy?');
    fireEvent.click(viConfirm);
    expect(onDiscardHunk).toHaveBeenCalledTimes(1);
    expect(onDiscardHunk).toHaveBeenCalledWith(1);
    expect(screen.queryByRole('button', { name: VI.gitDiscardHunkConfirmAria(2) })).toBeNull();
  });

  it('hides hunk buttons on untracked, binary, and truncated diffs even when callbacks are passed', () => {
    const onStageHunk = vi.fn();
    const onDiscardHunk = vi.fn();
    const baseFlags = {
      path: 'src/hunks.ts',
      staged: false,
      text: multiHunkDiff,
    };

    const { rerender } = render(
      <GitDiffBody
        t={EN}
        selectedDiff={{ ...baseFlags, untracked: true }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={vi.fn()}
        onClearDiffSelection={vi.fn()}
        onStageHunk={onStageHunk}
        onDiscardHunk={onDiscardHunk}
      />,
    );
    expect(document.querySelectorAll('.mx-diff-hunk-btn').length).toBe(0);

    rerender(
      <GitDiffBody
        t={EN}
        selectedDiff={{ ...baseFlags, binary: true }}
        loadingDiff={false}
        diffViewMode="split"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={vi.fn()}
        onClearDiffSelection={vi.fn()}
        onStageHunk={onStageHunk}
        onDiscardHunk={onDiscardHunk}
      />,
    );
    expect(document.querySelectorAll('.mx-diff-hunk-btn').length).toBe(0);

    rerender(
      <GitDiffBody
        t={EN}
        selectedDiff={{ ...baseFlags, truncated: true }}
        loadingDiff={false}
        diffViewMode="unified"
        onChangeDiffViewMode={vi.fn()}
        selectedDiffDeleted={false}
        activeHunkIndex={null}
        diffSelRange={null}
        onDiffLineClick={vi.fn()}
        onClearDiffSelection={vi.fn()}
        onStageHunk={onStageHunk}
        onDiscardHunk={onDiscardHunk}
      />,
    );
    expect(document.querySelectorAll('.mx-diff-hunk-btn').length).toBe(0);
  });

  it('integrates GitPanel hunk RPCs, updates status, clears emptied diff, hides non-eligible diffs, and toasts legacy host errors', async () => {
    let statusCalls = 0;
    let unstagedDiff = multiHunkDiff;
    let failStage = false;
    const onToast = vi.fn();

    const client = makeMockClient(async (method, params) => {
      if (method === 'git/status') {
        statusCalls += 1;
        return {
          is_repo: true,
          branch: 'feat/v126',
          staged_files: [{ path: 'src/staged.ts', status: 'M', staged: true }],
          unstaged_files: [
            { path: 'src/hunks.ts', status: 'M', staged: false },
            { path: 'src/new.ts', status: '?', staged: false, untracked: true },
            { path: 'src/bin.dat', status: 'M', staged: false, binary: true },
            { path: 'src/huge.ts', status: 'M', staged: false },
          ],
          total_files: 5,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'feat/v126', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      if (method === 'git/diff') {
        const p = String(params.path);
        if (p === 'src/new.ts') return { diff: '@@ -0,0 +1,2 @@\n+a\n+b', untracked: true };
        if (p === 'src/bin.dat') return { diff: '', binary: true };
        if (p === 'src/huge.ts') return { diff: multiHunkDiff, truncated: true };
        if (p === 'src/staged.ts') return { diff: '@@ -1,1 +1,1 @@\n-old\n+new', staged: true };
        return { diff: unstagedDiff };
      }
      if (method === 'git/stage_hunk') {
        if (failStage) {
          throw new Error('unsupported Modex command: git/stage_hunk');
        }
        if (params.unstage) {
          return {
            is_repo: true,
            branch: 'feat/v126',
            staged_files: [],
            unstaged_files: [{ path: 'src/staged.ts', status: 'M', staged: false }],
            total_files: 1,
            stash_count: 0,
          };
        }
        unstagedDiff = '@@ -10,2 +10,2 @@\n-const b = 1;\n+const b = 2;\n keepB();';
        return {
          is_repo: true,
          branch: 'feat/v126',
          staged_files: [
            { path: 'src/staged.ts', status: 'M', staged: true },
            { path: 'src/hunks.ts', status: 'M', staged: true },
          ],
          unstaged_files: [{ path: 'src/hunks.ts', status: 'M', staged: false }],
          total_files: 3,
          stash_count: 0,
        };
      }
      if (method === 'git/discard_hunk') {
        unstagedDiff = '';
        return {
          is_repo: true,
          branch: 'feat/v126',
          staged_files: [{ path: 'src/staged.ts', status: 'M', staged: true }],
          unstaged_files: [],
          total_files: 1,
          stash_count: 0,
        };
      }
      return {};
    });

    render(
      <GitPanel
        t={EN}
        client={client}
        activeThreadId="t-hunk"
        workspace="/repo"
        onToast={onToast}
      />,
    );

    await waitFor(() => expect(screen.getByText('src/hunks.ts')).toBeTruthy());
    const initialStatusCalls = statusCalls;

    // Non-eligible files hide hunk buttons.
    fireEvent.click(screen.getByText('src/new.ts'));
    await waitFor(() => expect(screen.getByText(/@@ -0,0 \+1,2 @@/)).toBeTruthy());
    expect(document.querySelectorAll('.mx-diff-hunk-btn').length).toBe(0);

    fireEvent.click(screen.getByText('src/bin.dat'));
    await waitFor(() => expect(screen.getByText('(binary file)')).toBeTruthy());
    expect(document.querySelectorAll('.mx-diff-hunk-btn').length).toBe(0);

    fireEvent.click(screen.getByText('src/huge.ts'));
    await waitFor(() => expect(screen.getByText(/@@ -10,2 \+10,2 @@/)).toBeTruthy());
    expect(document.querySelectorAll('.mx-diff-hunk-btn').length).toBe(0);

    // Eligible unstaged file: stage hunk 0 updates status from payload (no extra git/status) and reloads diff.
    fireEvent.click(screen.getByText('src/hunks.ts'));
    await waitFor(() => expect(screen.getByRole('button', { name: EN.gitStageHunkAria(1) })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: EN.gitStageHunkAria(1) }));

    await waitFor(() =>
      expect(client.call).toHaveBeenCalledWith('git/stage_hunk', {
        thread_id: 't-hunk',
        workspace: '/repo',
        path: 'src/hunks.ts',
        hunk_index: 0,
        unstage: false,
      }),
    );
    await waitFor(() => expect(screen.queryByText(/@@ -1,2 \+1,2 @@/)).toBeNull());
    expect(screen.getByText(/@@ -10,2 \+10,2 @@/)).toBeTruthy();
    expect(statusCalls).toBe(initialStatusCalls);

    // Legacy host error displays concise toast without crashing.
    failStage = true;
    fireEvent.click(screen.getByRole('button', { name: EN.gitStageHunkAria(1) }));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(EN.gitHunkUnsupported, true));
    failStage = false;

    // Two-click discard clears emptied diff cleanly.
    fireEvent.click(screen.getByRole('button', { name: EN.gitDiscardHunkAria(1) }));
    fireEvent.click(screen.getByRole('button', { name: EN.gitDiscardHunkConfirmAria(1) }));
    await waitFor(() =>
      expect(client.call).toHaveBeenCalledWith('git/discard_hunk', {
        thread_id: 't-hunk',
        workspace: '/repo',
        path: 'src/hunks.ts',
        hunk_index: 0,
        confirm: true,
      }),
    );
    await waitFor(() => expect(screen.queryByText(/@@ -10,2 \+10,2 @@/)).toBeNull());

    // Staged file invokes git/stage_hunk with unstage: true.
    fireEvent.click(screen.getByText('src/staged.ts'));
    await waitFor(() => expect(screen.getByRole('button', { name: EN.gitUnstageHunkAria(1) })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: EN.gitUnstageHunkAria(1) }));
    await waitFor(() =>
      expect(client.call).toHaveBeenCalledWith('git/stage_hunk', {
        thread_id: 't-hunk',
        workspace: '/repo',
        path: 'src/staged.ts',
        hunk_index: 0,
        unstage: true,
      }),
    );
  });

  it('escapes backticks in diff line comment filenames and refreshes status/diff on non-legacy hunk error', async () => {
    const quoted = buildDiffLineCommentQuote('src/`weird`file.ts', 12, 'add', 'const x = 1;');
    expect(quoted).toContain('Review ``src/`weird`file.ts:12`` (`+`):');

    let statusCalls = 0;
    let diffCalls = 0;
    const onToast = vi.fn();
    let rejectHunk = true;

    const client = makeMockClient(async (method) => {
      if (method === 'git/status') {
        statusCalls += 1;
        return {
          is_repo: true,
          branch: 'feat/v126',
          staged_files: [],
          unstaged_files: [{ path: 'src/stale.ts', status: 'M', staged: false }],
          total_files: 1,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'feat/v126', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      if (method === 'git/diff') {
        diffCalls += 1;
        return { diff: '@@ -1,1 +1,1 @@\n-old\n+new' };
      }
      if (method === 'git/stage_hunk' && rejectHunk) {
        rejectHunk = false;
        throw new Error('patch does not apply');
      }
      return {};
    });

    render(
      <GitPanel
        t={EN}
        client={client}
        activeThreadId="t-stale"
        workspace="/repo"
        onToast={onToast}
      />,
    );

    await waitFor(() => expect(screen.getByText('src/stale.ts')).toBeTruthy());
    fireEvent.click(screen.getByText('src/stale.ts'));
    await waitFor(() => expect(screen.getByRole('button', { name: EN.gitStageHunkAria(1) })).toBeTruthy());
    const statusBefore = statusCalls;
    const diffBefore = diffCalls;

    fireEvent.click(screen.getByRole('button', { name: EN.gitStageHunkAria(1) }));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith('patch does not apply', true));
    await waitFor(() => expect(statusCalls).toBeGreaterThan(statusBefore));
    await waitFor(() => expect(diffCalls).toBeGreaterThan(diffBefore));
  });

  it('suppresses toast from a superseded failed openDiff request', async () => {
    const deferred: { reject?: (err: Error) => void } = {};
    const onToast = vi.fn();
    const client = makeMockClient(async (method, params) => {
      if (method === 'git/status') {
        return {
          is_repo: true,
          branch: 'feat/v126',
          staged_files: [],
          unstaged_files: [
            { path: 'src/slow.ts', status: 'M', staged: false },
            { path: 'src/fast.ts', status: 'M', staged: false },
          ],
          total_files: 2,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'feat/v126', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      if (method === 'git/diff') {
        if (params.path === 'src/slow.ts') {
          return new Promise((_, reject) => {
            deferred.reject = reject;
          });
        }
        return { diff: '@@ -1,1 +1,1 @@\n-a\n+b' };
      }
      return {};
    });

    render(
      <GitPanel
        t={EN}
        client={client}
        activeThreadId="t-race"
        workspace="/repo"
        onToast={onToast}
      />,
    );

    await waitFor(() => expect(screen.getByText('src/slow.ts')).toBeTruthy());
    fireEvent.click(screen.getByText('src/slow.ts'));
    fireEvent.click(screen.getByText('src/fast.ts'));
    await waitFor(() => expect(screen.getByText(/@@ -1,1 \+1,1 @@/)).toBeTruthy());

    deferred.reject?.(new Error('stale diff failure'));
    await Promise.resolve();
    await new Promise((r) => setTimeout(r, 20));
    expect(onToast).not.toHaveBeenCalledWith('stale diff failure', true);
  });
});
