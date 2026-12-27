import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MarkdownChunk, MarkdownText, useModexMarkdownComponents } from '../components/MarkdownView';
import { stringsFor } from '../i18n/strings';
import {
  escapeCsvCell,
  parseCalloutBlockquote,
  parseCalloutHeader,
  splitDetailsSegments,
  tableToCsv,
  tableToMarkdown,
} from '../lib/markdownExtensions';
import { applyThemeVariables } from '../theme/applyTheme';
import { resolveThemeAndSyntax } from '../theme/catalog';

function SearchableMarkdown({
  text,
  searchQuery = '',
  searchActive = false,
  onOpenFileLink,
}: {
  text: string;
  searchQuery?: string;
  searchActive?: boolean;
  onOpenFileLink?: (link: { path: string; lineStart?: number; lineEnd?: number }) => void;
}) {
  const t = stringsFor('en');
  const components = useModexMarkdownComponents(t, undefined, onOpenFileLink, searchQuery, searchActive);
  return (
    <div className="mx-markdown">
      <MarkdownChunk content={text} components={components} />
    </div>
  );
}

function parseRgbaAlpha(value: string): number {
  const m = value.match(/rgba\(\s*\d+\s*,\s*\d+\s*,\s*\d+\s*,\s*([0-9.]+)\s*\)/i);
  if (!m) throw new Error(`Expected rgba() color, got: ${value}`);
  return Number(m[1]);
}

describe('markdownExtensions pure helpers', () => {
  it('detects all 5 GitHub callout markers case-insensitively and preserves custom titles/body', () => {
    for (const [marker, kind, title] of [
      ['[!NOTE]', 'note', 'Note'],
      ['[!tip]', 'tip', 'Tip'],
      ['[!Important]', 'important', 'Important'],
      ['[!WARNING]', 'warning', 'Warning'],
      ['[!caution]', 'caution', 'Caution'],
    ] as const) {
      expect(parseCalloutHeader(`${marker}\nLine one\nLine two`)).toEqual({
        kind,
        title,
        body: 'Line one\nLine two',
      });
    }

    expect(parseCalloutHeader('  [!warning] Watch out\r\nBe careful.')).toEqual({
      kind: 'warning',
      title: 'Watch out',
      body: 'Be careful.',
    });
    expect(parseCalloutHeader('[!NOTE]')).toEqual({
      kind: 'note',
      title: 'Note',
      body: '',
    });
    expect(parseCalloutHeader('[!NOTE] Custom header')).toEqual({
      kind: 'note',
      title: 'Custom header',
      body: '',
    });
    expect(parseCalloutBlockquote('> [!TIP]\n>\n> Use `--wait` externally.')).toEqual({
      kind: 'tip',
      title: 'Tip',
      body: 'Use `--wait` externally.',
    });

    // Rejects unknown kinds, mid-line markers, and missing separator after `]`
    expect(parseCalloutHeader('[!INFO]\nNope')).toBeNull();
    expect(parseCalloutHeader('Hello [!NOTE]\nNope')).toBeNull();
    expect(parseCalloutHeader('[!NOTE]joined')).toBeNull();
  });

  it('serializes tables to GFM Markdown and strict RFC 4180 CSV', () => {
    expect(tableToMarkdown([], [])).toBe('');
    expect(tableToCsv([], [])).toBe('');

    expect(
      tableToMarkdown(
        ['Name', 'Expr'],
        [
          ['a', 'x | y'],
          ['b', 'line1\nline2', 'extra'],
          ['c', 'a \\| b'],
          ['d', 'dir\\file'],
        ],
      ),
    ).toBe(
      [
        '| Name | Expr |  |',
        '| --- | --- | --- |',
        '| a | x \\| y |  |',
        '| b | line1<br>line2 | extra |',
        '| c | a \\\\\\| b |  |',
        '| d | dir\\\\file |  |',
      ].join('\n'),
    );

    expect(escapeCsvCell('plain')).toBe('plain');
    expect(escapeCsvCell('a,b')).toBe('"a,b"');
    expect(escapeCsvCell('say "hi"')).toBe('"say ""hi"""');
    expect(escapeCsvCell('line1\nline2')).toBe('"line1\nline2"');
    expect(escapeCsvCell('cr\rval')).toBe('"cr\rval"');

    expect(
      tableToCsv(
        ['Col A', 'Col, B'],
        [
          ['hello', 'say "hi"'],
          ['line1\nline2', 'r\r2'],
        ],
      ),
    ).toBe('Col A,"Col, B"\r\nhello,"say ""hi"""\r\n"line1\nline2","r\r2"');
  });

  it('parses balanced, nested, open, and unclosed <details> linearly while skipping code', () => {
    const plain = 'Hello **world**';
    expect(splitDetailsSegments(plain)).toEqual([{ type: 'markdown', content: plain }]);

    const nested = [
      'Intro',
      '',
      '<details open>',
      '<summary>Outer summary</summary>',
      'Outer body',
      '<details>',
      '<summary>Inner</summary>',
      'Inner body',
      '</details>',
      '</details>',
      '',
      'Outro',
    ].join('\n');
    const segs = splitDetailsSegments(nested);
    expect(segs).toHaveLength(3);
    expect(segs[0]).toEqual({ type: 'markdown', content: 'Intro\n\n' });
    expect(segs[1]).toEqual({
      type: 'details',
      summary: 'Outer summary',
      body: 'Outer body\n<details>\n<summary>Inner</summary>\nInner body\n</details>',
      open: true,
    });
    expect(segs[2]).toEqual({ type: 'markdown', content: '\n\nOutro' });

    // Unclosed <details> falls back gracefully to raw Markdown
    const unclosed = 'Before\n<details><summary>Streaming';
    expect(splitDetailsSegments(unclosed)).toEqual([{ type: 'markdown', content: unclosed }]);

    // Attributes: only HTML5 boolean `open` triggers open=true (not data-open / title="open")
    const attrCheck = splitDetailsSegments(
      '<DETAILS data-open="true" title="open > test"><SUMMARY>Closed</SUMMARY>Body</DETAILS>',
    );
    expect(attrCheck).toEqual([{ type: 'details', summary: 'Closed', body: 'Body', open: false }]);

    // Fenced code blocks & inline backticks stay literal
    const inCode = '```html\n<details><summary>Demo</summary>x</details>\n```\n\nInline `<details><summary>S</summary>b</details>`.';
    expect(splitDetailsSegments(inCode)).toEqual([{ type: 'markdown', content: inCode }]);

    // Missing <summary> defaults cleanly
    expect(splitDetailsSegments('<details>No title body</details>')).toEqual([
      { type: 'details', summary: 'Details', body: 'No title body', open: false },
    ]);

    // Adversarial unclosed tags & backticks finish fast (linear O(n))
    const evil = '<details '.repeat(5000);
    expect(splitDetailsSegments(evil)).toEqual([{ type: 'markdown', content: evil }]);
    const evilTicks = '`'.repeat(2) + 'x <details '.repeat(1000);
    expect(splitDetailsSegments(evilTicks)).toEqual([{ type: 'markdown', content: evilTicks }]);
  });
});

describe('MarkdownView IDE extensions & modal opacity', () => {
  const t = stringsFor('en');
  let writeTextMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    writeTextMock = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: writeTextMock },
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('raises modal background and backdrop scrim opacity for dark and light themes', () => {
    const dark = resolveThemeAndSyntax('catppuccin-mocha', 'theme');
    applyThemeVariables(dark.palette, dark.syntax, 'vivid');
    expect(parseRgbaAlpha(document.documentElement.style.getPropertyValue('--mx-glass-modal-bg'))).toBe(0.72);
    expect(parseRgbaAlpha(document.documentElement.style.getPropertyValue('--mx-glass-backdrop-scrim'))).toBe(0.42);

    const light = resolveThemeAndSyntax('catppuccin-latte', 'theme');
    applyThemeVariables(light.palette, light.syntax, 'vivid');
    expect(parseRgbaAlpha(document.documentElement.style.getPropertyValue('--mx-glass-modal-bg'))).toBe(0.78);
    expect(parseRgbaAlpha(document.documentElement.style.getPropertyValue('--mx-glass-backdrop-scrim'))).toBe(0.22);
  });

  it('renders GitHub callouts with data-callout, strips marker, and keeps plain blockquotes unchanged', () => {
    const md = [
      '> [!WARNING] Watch out',
      '> Check `src/app.ts:12` before reload.',
      '',
      '> Plain quote stays blockquote.',
    ].join('\n');
    const onOpenFileLink = vi.fn();
    const { container } = render(
      <MarkdownText text={md} t={t} onOpenFileLink={onOpenFileLink} />,
    );

    const callout = container.querySelector('.mx-md-callout[data-callout="warning"]');
    expect(callout).not.toBeNull();
    expect(callout?.textContent).toContain('Watch out');
    expect(callout?.textContent).toContain('Check src/app.ts:12 before reload.');
    expect(callout?.textContent).not.toContain('[!WARNING]');

    // Inline-code file link inside callout remains clickable
    const codeLink = callout?.querySelector('code.mx-file-link');
    expect(codeLink).not.toBeNull();
    fireEvent.click(codeLink!);
    expect(onOpenFileLink).toHaveBeenCalledWith(expect.objectContaining({ path: 'src/app.ts', lineStart: 12 }));

    const quote = container.querySelector('blockquote');
    expect(quote?.textContent).toContain('Plain quote stays blockquote.');
  });

  it('renders marker-only multi-paragraph callouts and search <mark> highlights inside callouts', () => {
    const md = ['> [!note]', '>', '> Important needle here.'].join('\n');
    const { container } = render(
      <SearchableMarkdown text={md} searchQuery="needle" searchActive />,
    );

    const callout = container.querySelector('.mx-md-callout[data-callout="note"]');
    expect(callout).not.toBeNull();
    expect(callout?.querySelector('.mx-md-callout-title')?.textContent).toBe('Note');
    expect(callout?.querySelectorAll('.mx-md-callout-body p')).toHaveLength(1);
    const mark = callout?.querySelector('mark.mx-search-hl.active');
    expect(mark?.textContent).toBe('needle');
  });

  it('preserves callouts and titles when searching callout keywords, title words, bold titles, or nested quotes', () => {
    const onOpenFileLink = vi.fn();
    for (const [marker, kind, query] of [
      ['[!NOTE]', 'note', 'note'],
      ['[!WARNING]', 'warning', 'warning'],
      ['[!TIP]', 'tip', 'tip'],
      ['[!IMPORTANT]', 'important', 'important'],
      ['[!CAUTION]', 'caution', 'caution'],
    ] as const) {
      const md = `> ${marker} **Bold** ${query} title\n> Body content here.`;
      const { container, unmount } = render(
        <SearchableMarkdown text={md} searchQuery={query} searchActive />,
      );
      const callout = container.querySelector(`.mx-md-callout[data-callout="${kind}"]`);
      expect(callout).not.toBeNull();
      expect(container.querySelector('blockquote')).toBeNull();
      const titleEl = callout?.querySelector('.mx-md-callout-title');
      const bodyEl = callout?.querySelector('.mx-md-callout-body');
      expect(titleEl?.textContent).toBe(`Bold ${query} title`);
      expect(titleEl?.querySelector('strong')?.textContent).toBe('Bold');
      expect(titleEl?.querySelector('mark.mx-search-hl.active')?.textContent?.toLowerCase()).toBe(query);
      expect(bodyEl?.textContent).toBe('Body content here.');
      unmount();
    }

    // Inline code file link + bold text inside title remain interactive when searching
    const linkedMd = '> [!WARNING] Check **src** `src/app.ts:9` now\n> Details below.';
    const { container: linkedContainer } = render(
      <SearchableMarkdown
        text={linkedMd}
        searchQuery="src"
        searchActive
        onOpenFileLink={onOpenFileLink}
      />,
    );
    const linkedCallout = linkedContainer.querySelector('.mx-md-callout[data-callout="warning"]');
    expect(linkedCallout).not.toBeNull();
    expect(linkedCallout?.querySelector('.mx-md-callout-title strong mark')?.textContent).toBe('src');
    const titleFileLink = linkedCallout?.querySelector('.mx-md-callout-title code.mx-file-link');
    expect(titleFileLink).not.toBeNull();
    fireEvent.click(titleFileLink!);
    expect(onOpenFileLink).toHaveBeenCalledWith(expect.objectContaining({ path: 'src/app.ts', lineStart: 9 }));
    expect(linkedCallout?.querySelector('.mx-md-callout-body')?.textContent).toBe('Details below.');

    // Hard break after title and nested callout inside a plain blockquote stay intact
    const nestedMd = [
      '> Outer quote',
      '>',
      '> > [!NOTE] Inner title  ',
      '> > Inner body.',
    ].join('\n');
    const { container: nestedContainer } = render(
      <SearchableMarkdown text={nestedMd} searchQuery="note" searchActive />,
    );
    const innerCallout = nestedContainer.querySelector('.mx-md-callout[data-callout="note"]');
    expect(innerCallout).not.toBeNull();
    expect(innerCallout?.querySelector('.mx-md-callout-title')?.textContent).toBe('Inner title');
    expect(innerCallout?.querySelector('.mx-md-callout-body')?.textContent).toBe('Inner body.');
  });

  it('renders nested collapsible <details> safely without raw HTML injection and auto-opens on search match', () => {
    const onOpenFileLink = vi.fn();
    const md = [
      '<details onclick="alert(1)">',
      '<summary>Outer `src/lib/syntax.ts`</summary>',
      '',
      'Outer secret token.',
      '',
      '<details>',
      '<summary>Nested</summary>',
      'Check `src/theme/applyTheme.ts:42` and <script>alert(2)</script>',
      '</details>',
      '</details>',
    ].join('\n');

    const { container, rerender } = render(
      <SearchableMarkdown text={md} onOpenFileLink={onOpenFileLink} />,
    );

    // No raw script element or onclick handler injected
    expect(container.querySelector('script')).toBeNull();
    const detailsEls = container.querySelectorAll('details.mx-md-details');
    expect(detailsEls).toHaveLength(2);
    expect(detailsEls[0].getAttribute('onclick')).toBeNull();
    expect((detailsEls[0] as HTMLDetailsElement).open).toBe(false);

    // Inline code file link inside nested <details> works
    const fileRef = container.querySelector('code.mx-file-link');
    expect(fileRef).not.toBeNull();
    fireEvent.click(fileRef!);
    expect(onOpenFileLink).toHaveBeenCalledWith(
      expect.objectContaining({ path: 'src/theme/applyTheme.ts', lineStart: 42 }),
    );

    // Search match auto-opens matching <details> and highlights term
    rerender(<SearchableMarkdown text={md} searchQuery="secret" searchActive onOpenFileLink={onOpenFileLink} />);
    expect((detailsEls[0] as HTMLDetailsElement).open).toBe(true);
    expect(detailsEls[0].querySelector('mark.mx-search-hl.active')?.textContent).toBe('secret');
  });

  it('copies Markdown and strict RFC 4180 CSV from table header strip while preserving highlights and file links', async () => {
    const md = [
      '| File | Note |',
      '| --- | --- |',
      '| `src/app.ts` | "alpha", beta |',
      '| pipe \\| cell | plain |',
    ].join('\n');
    const onOpenFileLink = vi.fn();

    render(
      <SearchableMarkdown text={md} searchQuery="alpha" searchActive onOpenFileLink={onOpenFileLink} />,
    );

    // Highlights & file links survive inside table cells
    expect(screen.getByText('alpha').tagName).toBe('MARK');
    const link = screen.getByText('src/app.ts');
    fireEvent.click(link);
    expect(onOpenFileLink).toHaveBeenCalledWith(expect.objectContaining({ path: 'src/app.ts' }));

    const copyMdBtn = screen.getByRole('button', { name: 'Copy table as Markdown' });
    const copyCsvBtn = screen.getByRole('button', { name: 'Copy table as CSV' });

    await act(async () => {
      fireEvent.click(copyMdBtn);
    });
    expect(writeTextMock).toHaveBeenLastCalledWith(
      ['| File | Note |', '| --- | --- |', '| src/app.ts | "alpha", beta |', '| pipe \\| cell | plain |'].join('\n'),
    );
    await waitFor(() => {
      expect(copyMdBtn.textContent).toBe('Copied');
    });

    await act(async () => {
      fireEvent.click(copyCsvBtn);
    });
    expect(writeTextMock).toHaveBeenLastCalledWith(
      'File,Note\r\nsrc/app.ts,"""alpha"", beta"\r\npipe | cell,plain',
    );
    await waitFor(() => {
      expect(copyCsvBtn.textContent).toBe('Copied');
    });
  });
});
