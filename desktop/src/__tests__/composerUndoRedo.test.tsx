import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { Composer } from '../components/Composer';
import { stringsFor } from '../i18n/strings';
import { ComposerHistory } from '../lib/composerHistory';

const t = stringsFor('en');

describe('ComposerHistory', () => {
  it('coalesces continuous single-char typing and splits on whitespace, newline, direction, and paste', () => {
    const h = new ComposerHistory('');
    h.record('h', 1, 1, { now: 100 });
    h.record('he', 2, 2, { now: 200 });
    h.record('hel', 3, 3, { now: 300 });
    h.record('hell', 4, 4, { now: 400 });
    h.record('hello', 5, 5, { now: 500 });
    expect(h.currentSnapshot().text).toBe('hello');
    expect(h.undo()?.text).toBe('');
    expect(h.redo()?.text).toBe('hello');

    // Whitespace starts a new undo boundary.
    h.record('hello ', 6, 6, { now: 550 });
    h.record('hello w', 7, 7, { now: 600 });
    h.record('hello wo', 8, 8, { now: 650 });
    expect(h.undo()?.text).toBe('hello ');
    expect(h.undo()?.text).toBe('hello');

    // Newline and paste/forced boundaries never coalesce.
    h.record('hello\n', 6, 6, { now: 700 });
    h.record('hello\npasted chunk', 18, 18, { forceBoundary: true, now: 720 });
    expect(h.undo()?.text).toBe('hello\n');
    expect(h.undo()?.text).toBe('hello');

    // Redo is cleared on a new edit after undo.
    expect(h.canRedo()).toBe(true);
    h.record('hello!', 6, 6, { now: 800 });
    expect(h.canRedo()).toBe(false);
  });

  it('caps undo stack length to configured maxUndo', () => {
    const h = new ComposerHistory('', 5);
    for (let i = 1; i <= 10; i += 1) {
      h.record(`step-${i}`, 6, 6, { forceBoundary: true, now: i * 1000 });
    }
    const undone: string[] = [];
    while (h.canUndo()) {
      const snap = h.undo();
      if (snap) undone.push(snap.text);
    }
    expect(undone).toEqual(['step-9', 'step-8', 'step-7', 'step-6', 'step-5']);
  });
});

function HarnessComposer({ threadId }: { threadId: string }) {
  const [drafts, setDrafts] = useState<Record<string, string>>({ t1: '', t2: 'second-draft' });
  const draft = drafts[threadId] ?? '';
  return (
    <Composer
      t={t}
      client={null}
      activeThreadId={threadId}
      activeAgent="codex"
      agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: ['plan_mode', 'steer'] }]}
      workspace="/repo"
      models={[]}
      activeModel="m"
      activeEffort=""
      activeMode="default"
      availableModes={['default', 'plan']}
      modeOptions={[]}
      thoughtOptions={[]}
      plannerOption={null}
      executorOption={null}
      permissionState={null}
      activeTurnId=""
      pendingTurn={false}
      stoppingTurn={false}
      draftText={draft}
      attachments={[]}
      slashCommands={[]}
      onChangeDraft={(next) => setDrafts((prev) => ({ ...prev, [threadId]: next }))}
      onChangeAttachments={vi.fn()}
      onSend={vi.fn()}
      onInterrupt={vi.fn()}
      onChangeModel={vi.fn()}
      onChangeEffort={vi.fn()}
      onChangeMode={vi.fn()}
      onChangeOption={vi.fn()}
      onLoadPermissions={vi.fn()}
      onChangePermissionProfile={vi.fn()}
      onToggleTerminal={vi.fn()}
      onToggleInspector={vi.fn()}
      onOpenSettings={vi.fn()}
      onPreviewImage={vi.fn()}
      onToast={vi.fn()}
    />
  );
}

describe('Composer Ctrl+Z / Ctrl+Y undo-redo integration', () => {
  it('supports Ctrl+Z, Ctrl+Y, and Ctrl+Shift+Z and resets history on thread switch', () => {
    const { rerender } = render(<HarnessComposer threadId="t1" />);
    const ta = screen.getByRole('textbox') as HTMLTextAreaElement;

    fireEvent.change(ta, { target: { value: 'hello world', selectionStart: 11, selectionEnd: 11 } });
    expect(ta.value).toBe('hello world');

    fireEvent.change(ta, { target: { value: 'hello world again', selectionStart: 17, selectionEnd: 17 } });
    expect(ta.value).toBe('hello world again');

    // Ctrl+Z undoes the second edit.
    fireEvent.keyDown(ta, { key: 'z', code: 'KeyZ', ctrlKey: true });
    expect(ta.value).toBe('hello world');

    // Ctrl+Y redoes it.
    fireEvent.keyDown(ta, { key: 'y', code: 'KeyY', ctrlKey: true });
    expect(ta.value).toBe('hello world again');

    // Ctrl+Z then Ctrl+Shift+Z redoes it.
    fireEvent.keyDown(ta, { key: 'z', code: 'KeyZ', ctrlKey: true });
    expect(ta.value).toBe('hello world');
    fireEvent.keyDown(ta, { key: 'Z', code: 'KeyZ', ctrlKey: true, shiftKey: true });
    expect(ta.value).toBe('hello world again');

    // Switching threads isolates/resets undo stack so t2 cannot undo into t1.
    rerender(<HarnessComposer threadId="t2" />);
    expect(ta.value).toBe('second-draft');
    fireEvent.keyDown(ta, { key: 'z', code: 'KeyZ', ctrlKey: true });
    expect(ta.value).toBe('second-draft');
  });

  it('preserves previous unsent draft on Ctrl+Z when external non-empty draft replaces it (e.g. Edit & resend)', () => {
    const commonProps = {
      t,
      client: null,
      activeThreadId: 't1',
      activeAgent: 'codex',
      agents: [{ id: 'codex', label: 'Codex', ready: true, capabilities: ['plan_mode', 'steer'] }],
      workspace: '/repo',
      models: [],
      activeModel: 'm',
      activeEffort: '',
      activeMode: 'default',
      availableModes: ['default', 'plan'],
      modeOptions: [],
      thoughtOptions: [],
      plannerOption: null,
      executorOption: null,
      permissionState: null,
      activeTurnId: '',
      pendingTurn: false,
      stoppingTurn: false,
      attachments: [],
      slashCommands: [],
      onChangeDraft: vi.fn(),
      onChangeAttachments: vi.fn(),
      onSend: vi.fn(),
      onInterrupt: vi.fn(),
      onChangeModel: vi.fn(),
      onChangeEffort: vi.fn(),
      onChangeMode: vi.fn(),
      onChangeOption: vi.fn(),
      onLoadPermissions: vi.fn(),
      onChangePermissionProfile: vi.fn(),
      onToggleTerminal: vi.fn(),
      onToggleInspector: vi.fn(),
      onOpenSettings: vi.fn(),
      onPreviewImage: vi.fn(),
      onToast: vi.fn(),
    };

    const { rerender } = render(<Composer {...commonProps} draftText="" />);
    const ta = screen.getByRole('textbox') as HTMLTextAreaElement;

    fireEvent.change(ta, { target: { value: 'my unsent draft', selectionStart: 15, selectionEnd: 15 } });
    expect(ta.value).toBe('my unsent draft');

    // Simulate Edit & resend / snippet insertion pushing a non-empty draft on the same thread.
    rerender(<Composer {...commonProps} draftText="previous sent prompt" />);
    expect(ta.value).toBe('previous sent prompt');

    fireEvent.keyDown(ta, { key: 'z', code: 'KeyZ', ctrlKey: true });
    expect(ta.value).toBe('my unsent draft');

    // Empty send clear still resets undo history on the same thread.
    rerender(<Composer {...commonProps} draftText="" />);
    expect(ta.value).toBe('');
    fireEvent.keyDown(ta, { key: 'z', code: 'KeyZ', ctrlKey: true });
    expect(ta.value).toBe('');
  });
});
