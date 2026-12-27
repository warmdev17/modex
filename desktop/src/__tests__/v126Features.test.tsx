import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import {
  GitDiffBody,
  buildDiffLineCommentQuote,
  buildUnifiedDiffRows,
} from '../components/GitDiffBody';
import { NewOrchestratorModal } from '../components/NewOrchestratorModal';
import { stringsFor } from '../i18n/strings';
import { ORCHESTRATOR_PRESETS } from '../lib/orchestratorPresets';
import { parseSideBySideDiff } from '../lib/sideBySideDiff';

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
