export interface ComposerSnapshot {
  text: string;
  selectionStart: number;
  selectionEnd: number;
  ts: number;
}

const DEFAULT_MAX_UNDO = 100;
const COALESCE_WINDOW_MS = 800;

function isWordBoundaryChar(ch: string): boolean {
  return /\s/.test(ch);
}

/**
 * Reliable client-side Undo/Redo history for the controlled Composer textarea,
 * immune to programmatic value replacements (voice dictation, /snip expansion,
 * @file autocomplete, thread draft sync) that clear the browser's native stack.
 */
export class ComposerHistory {
  private undoStack: ComposerSnapshot[] = [];
  private redoStack: ComposerSnapshot[] = [];
  private current: ComposerSnapshot;
  private lastBurstDir: 'insert' | 'delete' | null = null;
  private lastBurstCrossedWhitespace = false;
  private readonly maxUndo: number;

  constructor(initialText = '', maxUndo = DEFAULT_MAX_UNDO) {
    this.maxUndo = Math.max(1, maxUndo);
    this.current = {
      text: initialText,
      selectionStart: initialText.length,
      selectionEnd: initialText.length,
      ts: 0,
    };
  }

  reset(text: string, selectionStart = text.length, selectionEnd = text.length): void {
    this.undoStack = [];
    this.redoStack = [];
    this.lastBurstDir = null;
    this.lastBurstCrossedWhitespace = false;
    this.current = {
      text,
      selectionStart,
      selectionEnd,
      ts: 0,
    };
  }

  record(
    nextText: string,
    selectionStart: number,
    selectionEnd: number,
    opts?: { forceBoundary?: boolean; now?: number },
  ): void {
    if (nextText === this.current.text) {
      this.current = { ...this.current, selectionStart, selectionEnd };
      return;
    }
    const now = opts?.now ?? Date.now();
    const forceBoundary = Boolean(opts?.forceBoundary);
    const delta = nextText.length - this.current.text.length;
    const isSingleCharEdit = Math.abs(delta) === 1;
    const dir: 'insert' | 'delete' | null = delta > 0 ? 'insert' : delta < 0 ? 'delete' : null;
    const changedChar = (() => {
      if (!isSingleCharEdit) return '';
      if (delta === 1) {
        const idx = Math.max(0, Math.min(selectionStart - 1, nextText.length - 1));
        return nextText[idx] ?? '';
      }
      const idx = Math.max(0, Math.min(selectionStart, this.current.text.length - 1));
      return this.current.text[idx] ?? '';
    })();
    const isBoundaryChar = changedChar.length === 1 && isWordBoundaryChar(changedChar);

    this.redoStack = [];

    const canCoalesce =
      !forceBoundary &&
      isSingleCharEdit &&
      dir !== null &&
      this.undoStack.length > 0 &&
      this.lastBurstDir === dir &&
      now - this.current.ts <= COALESCE_WINDOW_MS &&
      !this.lastBurstCrossedWhitespace &&
      !isBoundaryChar;

    if (!canCoalesce) {
      this.undoStack.push(this.current);
      if (this.undoStack.length > this.maxUndo) {
        this.undoStack.splice(0, this.undoStack.length - this.maxUndo);
      }
    }

    this.current = { text: nextText, selectionStart, selectionEnd, ts: now };
    this.lastBurstDir = isSingleCharEdit && !forceBoundary ? dir : null;
    this.lastBurstCrossedWhitespace = isBoundaryChar;
  }

  undo(): ComposerSnapshot | null {
    const prev = this.undoStack.pop();
    if (!prev) return null;
    this.redoStack.push(this.current);
    this.current = prev;
    this.lastBurstDir = null;
    this.lastBurstCrossedWhitespace = false;
    return prev;
  }

  redo(): ComposerSnapshot | null {
    const next = this.redoStack.pop();
    if (!next) return null;
    this.undoStack.push(this.current);
    this.current = next;
    this.lastBurstDir = null;
    this.lastBurstCrossedWhitespace = false;
    return next;
  }

  canUndo(): boolean {
    return this.undoStack.length > 0;
  }

  canRedo(): boolean {
    return this.redoStack.length > 0;
  }

  currentSnapshot(): ComposerSnapshot {
    return this.current;
  }
}
