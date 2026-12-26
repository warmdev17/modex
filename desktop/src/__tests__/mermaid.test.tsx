import { fireEvent, render, renderHook, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import MermaidDiagramDefault, { MermaidDiagram } from '../components/MermaidDiagram';
import { useDesktopShortcuts } from '../hooks/useDesktopShortcuts';
import { stringsFor } from '../i18n/strings';
import { MERMAID_LIMITS, parseMermaid } from '../lib/mermaidParser';

const en = stringsFor('en');
const viDict = stringsFor('vi');

function allCoordsFinite(result: ReturnType<typeof parseMermaid>): boolean {
  if (!result.ok) return false;
  const { scene } = result;
  if (!Number.isFinite(scene.width) || !Number.isFinite(scene.height)) return false;
  for (const n of scene.nodes) {
    if (!Number.isFinite(n.x) || !Number.isFinite(n.y) || !Number.isFinite(n.width) || !Number.isFinite(n.height)) {
      return false;
    }
  }
  for (const e of scene.edges) {
    for (const p of e.points) {
      if (!Number.isFinite(p.x) || !Number.isFinite(p.y)) return false;
    }
  }
  for (const g of scene.groups) {
    if (!Number.isFinite(g.x) || !Number.isFinite(g.y) || !Number.isFinite(g.width) || !Number.isFinite(g.height)) {
      return false;
    }
  }
  return true;
}

describe('mermaidParser', () => {
  it('parses flowchart with all 10 node shapes, arrow types, chained edges, fan-out, and subgraphs', () => {
    const src = `
flowchart LR
  subgraph core [Core Pipeline]
    A[Rect] --> B(Round)
    B --> C([Stadium])
    C --> D[[Subroutine]]
    D --> E[(Database)]
    E --> F((Circle))
    F --> G{Decision}
    G -->|yes| H{{Hexagon}}
    G -- no --> I[/Parallelogram/]
    I -.-> J>Asymmetric]
  end
  A ==> B === C --- D
  A & B --> C & D
`;
    const res = parseMermaid(src);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.scene.type).toBe('flowchart');
    expect(res.scene.direction).toBe('LR');
    expect(res.scene.groups.length).toBe(1);
    expect(res.scene.groups[0].label).toBe('Core Pipeline');

    const shapes = new Map(res.scene.nodes.map((n) => [n.id, n.shape]));
    expect(shapes.get('A')).toBe('rect');
    expect(shapes.get('B')).toBe('round');
    expect(shapes.get('C')).toBe('stadium');
    expect(shapes.get('D')).toBe('subroutine');
    expect(shapes.get('E')).toBe('cylinder');
    expect(shapes.get('F')).toBe('circle');
    expect(shapes.get('G')).toBe('diamond');
    expect(shapes.get('H')).toBe('hexagon');
    expect(shapes.get('I')).toBe('parallelogram');
    expect(shapes.get('J')).toBe('asymmetric');

    const edgeLabels = res.scene.edges.map((e) => e.label).filter(Boolean);
    expect(edgeLabels).toContain('yes');
    expect(edgeLabels).toContain('no');
    expect(res.scene.edges.some((e) => e.style === 'thick')).toBe(true);
    expect(res.scene.edges.some((e) => e.style === 'dashed')).toBe(true);
    expect(res.scene.edges.some((e) => e.markerEnd === 'none')).toBe(true);
    // Fan-out A & B --> C & D adds 4 edges
    expect(res.scene.edges.length).toBeGreaterThanOrEqual(16);
    expect(allCoordsFinite(res)).toBe(true);
  });

  it('handles cyclic graphs and self-loops without hanging', () => {
    const src = `
graph TD
  A[Start] --> B[Step 1]
  B --> C[Step 2]
  C --> A
  C --> B
  B --> B
`;
    const res = parseMermaid(src);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.scene.edges.some((e) => e.isBackEdge)).toBe(true);
    expect(res.scene.edges.some((e) => e.selfLoop)).toBe(true);
    expect(allCoordsFinite(res)).toBe(true);
  });

  it('supports BT and RL directions', () => {
    const bt = parseMermaid('flowchart BT\n  A --> B');
    const rl = parseMermaid('flowchart RL\n  A --> B');
    expect(bt.ok).toBe(true);
    expect(rl.ok).toBe(true);
    if (bt.ok) {
      const a = bt.scene.nodes.find((n) => n.id === 'A')!;
      const b = bt.scene.nodes.find((n) => n.id === 'B')!;
      expect(a.y).toBeGreaterThan(b.y);
    }
    if (rl.ok) {
      const a = rl.scene.nodes.find((n) => n.id === 'A')!;
      const b = rl.scene.nodes.find((n) => n.id === 'B')!;
      expect(a.x).toBeGreaterThan(b.x);
    }
  });

  it('parses sequenceDiagram with actors, aliases, arrows, self-call, notes, fragments, and activations', () => {
    const src = `
sequenceDiagram
  autonumber
  actor U as User
  participant API as API Server
  participant DB as Database
  U->>+API: POST /login
  Note right of API: Validate JWT
  API->>API: Check rate limit
  alt Valid credentials
    API-->>DB: SELECT user
    DB-->>API: Row
  else Invalid
    API-xU: 401 Unauthorized
  end
  loop Retry
    API->DB: ping
  end
  opt Audit
    API-->DB: write log
  end
  par Async fan-out
    API->>DB: metric
  and
    API-->>U: 200 OK
  end
  deactivate API
  critical Lock
    API->>DB: commit
  end
  break Aborted
    API--xU: 500
  end
`;
    const res = parseMermaid(src);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.scene.type).toBe('sequence');
    expect(res.scene.nodes.map((n) => n.label)).toEqual(['User', 'API Server', 'Database']);
    expect(res.scene.nodes[0].isActor).toBe(true);
    expect(res.scene.lifelines.length).toBe(3);
    expect(res.scene.notes.length).toBe(1);
    expect(res.scene.activations.length).toBeGreaterThanOrEqual(1);
    expect(res.scene.edges.some((e) => e.selfLoop)).toBe(true);
    expect(res.scene.edges.some((e) => e.markerEnd === 'cross')).toBe(true);
    expect(res.scene.edges.some((e) => e.label?.startsWith('1. '))).toBe(true);
    expect(res.scene.groups.map((g) => g.headerLabel)).toEqual(
      expect.arrayContaining([
        'alt [Valid credentials]',
        'loop [Retry]',
        'opt [Audit]',
        'par [Async fan-out]',
        'critical [Lock]',
        'break [Aborted]',
      ]),
    );
    expect(allCoordsFinite(res)).toBe(true);
  });

  it('parses stateDiagram-v2 with [*] start/end, aliases, descriptions, and composite states', () => {
    const src = `
stateDiagram-v2
  [*] --> Idle
  state "Running Task" as Running
  Running : Executing turn
  state Active {
    [*] --> Init
    Init --> Running : start
  }
  Active --> Done : finish
  Done --> [*]
`;
    const res = parseMermaid(src);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.scene.type).toBe('state');
    expect(res.scene.nodes.some((n) => n.shape === 'start')).toBe(true);
    expect(res.scene.nodes.some((n) => n.shape === 'end')).toBe(true);
    expect(res.scene.groups.some((g) => g.id === 'Active' && g.kind === 'composite')).toBe(true);
    const running = res.scene.nodes.find((n) => n.id === 'Running');
    expect(running?.lines.join(' ')).toContain('Executing turn');
    expect(allCoordsFinite(res)).toBe(true);
  });

  it('parses classDiagram with members, stereotypes, and relations', () => {
    const src = `
classDiagram
  class Animal {
    <<abstract>>
    +string name
    +speak() void
  }
  class Dog {
    +string breed
    +bark() void
  }
  Animal <|-- Dog : extends
  Owner "1" o-- "*" Dog : walks
  House *-- Room : contains
  Dog --> Bowl : uses
  Dog ..> Treat : wants
`;
    const res = parseMermaid(src);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.scene.type).toBe('class');
    const animal = res.scene.nodes.find((n) => n.id === 'Animal')!;
    expect(animal.classStereotype).toBe('abstract');
    expect(animal.fields).toContain('+string name');
    expect(animal.methods).toContain('+speak() void');
    expect(res.scene.edges.some((e) => e.markerStart === 'inherit')).toBe(true);
    expect(res.scene.edges.some((e) => e.markerStart === 'aggregation')).toBe(true);
    expect(res.scene.edges.some((e) => e.markerStart === 'composition')).toBe(true);
    expect(res.scene.edges.some((e) => e.markerEnd === 'arrow')).toBe(true);
    expect(res.scene.edges.some((e) => e.markerEnd === 'openArrow')).toBe(true);
    expect(allCoordsFinite(res)).toBe(true);
  });

  it('parses erDiagram with entities, attributes, keys, and cardinalities', () => {
    const src = `
erDiagram
  CUSTOMER {
    uuid id PK
    string email UK
  }
  ORDER {
    uuid id PK
    uuid customer_id FK
  }
  CUSTOMER ||--o{ ORDER : "places"
  ORDER }o..|| COUPON : "applies"
`;
    const res = parseMermaid(src);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.scene.type).toBe('er');
    const customer = res.scene.nodes.find((n) => n.id === 'CUSTOMER')!;
    expect(customer.erAttributes?.length).toBe(2);
    expect(customer.erAttributes?.[0].key).toBe('PK');
    expect(res.scene.edges[0].markerStart).toBe('erOne');
    expect(res.scene.edges[0].markerEnd).toBe('erZeroMany');
    expect(res.scene.edges[0].label).toBe('places');
    expect(res.scene.edges[1].style).toBe('dashed');
    expect(res.scene.edges[1].markerStart).toBe('erZeroMany');
    expect(res.scene.edges[1].markerEnd).toBe('erOne');
    expect(allCoordsFinite(res)).toBe(true);
  });

  it('enforces safety caps and fails cleanly on malformed or partial streaming input', () => {
    expect(parseMermaid('').ok).toBe(false);
    expect(parseMermaid('unknownDiagram\n  A --> B').ok).toBe(false);
    expect(parseMermaid('flowchart TD\n  A -->').ok).toBe(false);
    expect(parseMermaid('flowchart TD\n  subgraph Unclosed\n    A --> B').ok).toBe(false);
    expect(parseMermaid('flowchart TD\n  A[Unclosed').ok).toBe(false);
    expect(parseMermaid('sequenceDiagram\n  alt Open\n    A->>B: hi').ok).toBe(false);
    expect(parseMermaid('stateDiagram-v2\n  state S {\n    [*] --> A').ok).toBe(false);
    expect(parseMermaid('classDiagram\n  class Foo {\n    +int x').ok).toBe(false);
    expect(parseMermaid('erDiagram\n  USER {\n    int id PK').ok).toBe(false);

    // Oversized source cap
    expect(parseMermaid(`flowchart TD\n${'A'.repeat(MERMAID_LIMITS.maxSourceLength + 10)}`).ok).toBe(false);

    // Line cap
    const tooManyLines = ['flowchart TD', ...Array.from({ length: MERMAID_LIMITS.maxLines + 2 }, (_, i) => `N${i}`)].join('\n');
    expect(parseMermaid(tooManyLines).ok).toBe(false);

    // Node cap
    const tooManyNodes = ['flowchart TD', ...Array.from({ length: MERMAID_LIMITS.maxNodes + 5 }, (_, i) => `N${i}[Node]`)].join('\n');
    expect(parseMermaid(tooManyNodes).ok).toBe(false);

    // Edge cap
    const edgeLines = Array.from({ length: MERMAID_LIMITS.maxEdges + 5 }, (_, i) => `A${i % 20} --> B${i % 20}`);
    const tooManyEdges = ['flowchart TD', ...edgeLines].join('\n');
    expect(parseMermaid(tooManyEdges).ok).toBe(false);

    // Sequence fragment nesting depth cap
    const makeNestedSeq = (depth: number) =>
      [
        'sequenceDiagram',
        ...Array.from({ length: depth }, (_, i) => `opt L${i}`),
        '  A->>B: ping',
        ...Array.from({ length: depth }, () => 'end'),
      ].join('\n');
    expect(parseMermaid(makeNestedSeq(MERMAID_LIMITS.maxDepth)).ok).toBe(true);
    expect(parseMermaid(makeNestedSeq(MERMAID_LIMITS.maxDepth + 1)).ok).toBe(false);

    // Class member cap per box
    const makeClass = (count: number) =>
      ['classDiagram', '  class Big {', ...Array.from({ length: count }, (_, i) => `    +int f${i}`), '  }'].join('\n');
    expect(parseMermaid(makeClass(MERMAID_LIMITS.maxMembersPerBox)).ok).toBe(true);
    expect(parseMermaid(makeClass(MERMAID_LIMITS.maxMembersPerBox + 1)).ok).toBe(false);

    // ER attribute cap per entity
    const makeEr = (count: number) =>
      ['erDiagram', '  BIG_TBL {', ...Array.from({ length: count }, (_, i) => `    int c${i}`), '  }'].join('\n');
    expect(parseMermaid(makeEr(MERMAID_LIMITS.maxMembersPerBox)).ok).toBe(true);
    expect(parseMermaid(makeEr(MERMAID_LIMITS.maxMembersPerBox + 1)).ok).toBe(false);

    // Duplicate group ID guards on flowchart & state diagrams
    const dupFlow = parseMermaid(`
flowchart TD
  subgraph dup [First]
    A --> B
  end
  subgraph dup [Second]
    C --> D
  end
`);
    expect(dupFlow.ok).toBe(true);
    if (dupFlow.ok) {
      const ids = dupFlow.scene.groups.map((g) => g.id);
      expect(ids.length).toBe(2);
      expect(new Set(ids).size).toBe(2);
    }

    const dupState = parseMermaid(`
stateDiagram-v2
  state Group {
    [*] --> A
  }
  state Group {
    [*] --> B
  }
`);
    expect(dupState.ok).toBe(true);
    if (dupState.ok) {
      const ids = dupState.scene.groups.map((g) => g.id);
      expect(ids.length).toBe(2);
      expect(new Set(ids).size).toBe(2);
    }
  });
});

describe('MermaidDiagram component', () => {
  it('exports both default and named MermaidDiagram', () => {
    expect(MermaidDiagramDefault).toBe(MermaidDiagram);
  });

  it('renders graceful source fallback on malformed/streaming input and upgrades when complete', () => {
    const partial = 'flowchart TD\n  A[Start] -->';
    const { container, rerender } = render(<MermaidDiagram code={partial} t={en} />);
    expect(container.querySelector('svg[role="img"]')).toBeNull();
    expect(container.querySelector('pre code')?.textContent).toContain('A[Start] -->');

    rerender(<MermaidDiagram code={'flowchart TD\n  A[Start] --> B[Done]'} t={en} />);
    expect(container.querySelector('svg[role="img"]')).not.toBeNull();
    expect(screen.getByText('Flowchart')).toBeTruthy();
  });

  it('escapes malicious XSS payloads as literal SVG text with zero raw HTML elements', () => {
    const xssCode = `
flowchart TD
  subgraph "onload=alert(1)"
    A["<script>alert(1)</script>"] -->|javascript:alert(1)| B["<img src=x onerror=alert(2)>"]
  end
`;
    const { container } = render(<MermaidDiagram code={xssCode} t={en} />);
    const svg = container.querySelector('svg[role="img"]');
    expect(svg).not.toBeNull();
    expect(svg!.querySelector('script')).toBeNull();
    expect(svg!.querySelector('img')).toBeNull();
    expect(svg!.querySelector('a')).toBeNull();
    expect(svg!.querySelector('foreignObject')).toBeNull();
    expect(svg!.querySelector('[onerror]')).toBeNull();
    expect(svg!.querySelector('[onload]')).toBeNull();
    const textContent = svg!.textContent ?? '';
    expect(textContent).toContain('<script>alert(1)</script>');
    expect(textContent).toContain('onerror=alert(2)');
    expect(textContent).toContain('javascript:alert(1)');
  });

  it('toggles between Diagram and Source views', () => {
    const code = 'flowchart LR\n  A[Alpha] --> B[Beta]';
    const { container } = render(<MermaidDiagram code={code} t={en} />);
    expect(container.querySelector('svg[role="img"]')).not.toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Source' }));
    expect(container.querySelector('svg[role="img"]')).toBeNull();
    expect(container.querySelector('pre code')?.textContent).toContain('A[Alpha] --> B[Beta]');

    fireEvent.click(screen.getByRole('button', { name: 'Diagram' }));
    expect(container.querySelector('svg[role="img"]')).not.toBeNull();
  });

  it('generates unique SVG marker IDs across multiple rendered diagrams', () => {
    const { container } = render(
      <div>
        <MermaidDiagram code={'flowchart TD\n  A --> B'} t={en} />
        <MermaidDiagram code={'flowchart TD\n  X --> Y'} t={en} />
      </div>,
    );
    const markers = Array.from(container.querySelectorAll('marker'));
    expect(markers.length).toBeGreaterThan(10);
    const ids = markers.map((m) => m.getAttribute('id'));
    expect(new Set(ids).size).toBe(ids.length);
  });

  it('opens fullscreen expand modal with pan/zoom controls, distinct marker IDs, and closes on Escape or backdrop', () => {
    const code = 'sequenceDiagram\n  Alice->>Bob: Ping\n  Bob-->>Alice: Pong';
    const { container } = render(<MermaidDiagram code={code} t={en} />);

    fireEvent.click(screen.getByRole('button', { name: 'Expand diagram' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toBeTruthy();

    // Ensure modal marker IDs don't collide with inline SVG marker IDs
    const inlineIds = Array.from(container.querySelectorAll('marker')).map((m) => m.getAttribute('id'));
    const modalIds = Array.from(dialog.querySelectorAll('marker')).map((m) => m.getAttribute('id'));
    expect(modalIds.length).toBeGreaterThan(0);
    for (const id of modalIds) {
      expect(inlineIds).not.toContain(id);
    }

    // Zoom controls
    const modal = within(dialog);
    const readout = () => dialog.querySelector('span.tabular')?.textContent;
    fireEvent.click(modal.getByRole('button', { name: 'Zoom in' }));
    expect(readout()).toBe('120%');
    fireEvent.click(modal.getByRole('button', { name: 'Zoom out' }));
    expect(readout()).toBe('100%');
    fireEvent.click(modal.getByRole('button', { name: 'Fit' }));
    fireEvent.click(modal.getByRole('button', { name: '100%' }));
    expect(readout()).toBe('100%');

    // Escape closes
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();

    const onToggleSidebar = vi.fn();
    const setPaletteOpen = vi.fn();
    renderHook(() =>
      useDesktopShortcuts({
        keybindings: {
          palette: 'ctrl+k',
          toggle_sidebar: 'ctrl+b',
          toggle_inspector: 'ctrl+i',
          toggle_terminal: 'ctrl+`',
          toggle_preview: 'ctrl+shift+l',
          toggle_split_pane: 'ctrl+\\',
          toggle_mode: 'ctrl+m',
          toggle_detail: 'ctrl+d',
          zoom_in: 'ctrl+=',
          zoom_out: 'ctrl+-',
          zoom_reset: 'ctrl+0',
        },
        previewSupported: false,
        paletteOpen: false,
        projectModalOpen: false,
        orchModalOpen: false,
        settingsOpen: false,
        takeoverConfirmOpen: false,
        lightboxOpen: false,
        activeOrchRunId: '',
        activeTurnId: '',
        pendingTurn: false,
        cycleModeListLength: 0,
        cycleMode: vi.fn(),
        setPaletteOpen,
        setPreviewOpen: vi.fn(),
        onToggleTerminal: vi.fn(),
        onToggleSidebar,
        onToggleInspector: vi.fn(),
        onAdjustZoom: vi.fn(),
        onResetZoom: vi.fn(),
        onResetToHome: vi.fn(),
        onInterruptTurn: vi.fn(),
      }),
    );

    // Reopen and verify global shortcuts are suppressed behind .mx-mermaid-modal-backdrop, then close via backdrop click
    fireEvent.click(screen.getByRole('button', { name: 'Expand diagram' }));
    const backdrop = document.querySelector('.mx-mermaid-modal-backdrop')!;
    fireEvent.keyDown(window, { key: 'b', ctrlKey: true });
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true });
    expect(onToggleSidebar).not.toHaveBeenCalled();
    expect(setPaletteOpen).not.toHaveBeenCalled();
    fireEvent.click(backdrop);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('copies source, triggers SVG download with xmlns, highlights search matches, and supports VI labels', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    });

    const createObjectURL = vi.fn(() => 'blob:mock-svg');
    const revokeObjectURL = vi.fn();
    let capturedBlob: Blob | null = null;
    const origCreate = URL.createObjectURL;
    const origRevoke = URL.revokeObjectURL;
    URL.createObjectURL = ((blob: Blob) => {
      capturedBlob = blob;
      return createObjectURL();
    }) as typeof URL.createObjectURL;
    URL.revokeObjectURL = revokeObjectURL;

    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
    const rootStyle = document.documentElement.style;
    rootStyle.setProperty('--mx-text', '#CDD6F4');
    rootStyle.setProperty('--mx-surface', '#313244');
    rootStyle.setProperty('--mx-subtext', '#BAC2DE');

    try {
      const code = 'flowchart TD\n  A[Gateway] --> B[Service]';
      const { container } = render(<MermaidDiagram code={code} t={viDict} searchQuery="Gateway" searchActive />);
      expect(screen.getByRole('button', { name: 'Sơ đồ' })).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Mã nguồn' })).toBeTruthy();

      const hlTspan = container.querySelector('tspan[text-decoration="underline"]');
      expect(hlTspan?.textContent).toBe('Gateway');

      fireEvent.click(screen.getByRole('button', { name: viDict.copy }));
      expect(writeText).toHaveBeenCalledWith(code);
      expect(await screen.findByRole('button', { name: viDict.copied })).toBeTruthy();

      fireEvent.click(screen.getByRole('button', { name: 'Tải SVG' }));
      expect(createObjectURL).toHaveBeenCalledTimes(1);
      expect(clickSpy).toHaveBeenCalledTimes(1);
      expect(capturedBlob).not.toBeNull();
      const xml = await new Promise<string>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(String(reader.result ?? ''));
        reader.onerror = () => reject(reader.error);
        reader.readAsText(capturedBlob!);
      });
      expect(xml).toContain('xmlns="http://www.w3.org/2000/svg"');
      expect(xml).toContain('<style>:root {');
      expect(xml).toContain('--mx-text: #CDD6F4;');
      expect(xml).toContain('--mx-surface: #313244;');
      expect(xml).toContain('--mx-subtext: #BAC2DE;');
    } finally {
      rootStyle.removeProperty('--mx-text');
      rootStyle.removeProperty('--mx-surface');
      rootStyle.removeProperty('--mx-subtext');
      clickSpy.mockRestore();
      URL.createObjectURL = origCreate;
      URL.revokeObjectURL = origRevoke;
    }
  });
});
