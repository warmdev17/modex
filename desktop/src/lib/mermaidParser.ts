export type MermaidDiagramType = 'flowchart' | 'sequence' | 'state' | 'class' | 'er';

export type MermaidDirection = 'TD' | 'TB' | 'BT' | 'LR' | 'RL';

export interface MermaidPoint {
  x: number;
  y: number;
}

export type MermaidNodeShape =
  | 'rect'
  | 'round'
  | 'stadium'
  | 'subroutine'
  | 'cylinder'
  | 'circle'
  | 'diamond'
  | 'hexagon'
  | 'parallelogram'
  | 'asymmetric'
  | 'start'
  | 'end'
  | 'state'
  | 'class'
  | 'entity';

export type MermaidArrowStyle = 'solid' | 'dashed' | 'thick' | 'none';

export type MermaidMarkerKind =
  | 'none'
  | 'arrow'
  | 'openArrow'
  | 'cross'
  | 'circle'
  | 'inherit'
  | 'composition'
  | 'aggregation'
  | 'erOne'
  | 'erZeroOne'
  | 'erMany'
  | 'erOneMany'
  | 'erZeroMany';

export interface MermaidSceneRect {
  id: string;
  kind: 'subgraph' | 'fragment' | 'activation' | 'note' | 'composite';
  x: number;
  y: number;
  width: number;
  height: number;
  label?: string;
  headerLabel?: string;
  lines?: string[];
  dividers?: Array<{ y: number; label?: string }>;
  depth?: number;
}

export interface MermaidSceneLine {
  id: string;
  kind: 'lifeline';
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  dashed?: boolean;
}

export interface MermaidErAttribute {
  type: string;
  name: string;
  key?: string;
  comment?: string;
}

export interface MermaidSceneNode {
  id: string;
  label: string;
  lines: string[];
  shape: MermaidNodeShape;
  x: number;
  y: number;
  width: number;
  height: number;
  accent?: 'default' | 'plan' | 'start' | 'end' | 'actor';
  classStereotype?: string;
  fields?: string[];
  methods?: string[];
  erAttributes?: MermaidErAttribute[];
  isActor?: boolean;
  /** Optional bottom mirror box for sequence participants */
  mirrorY?: number;
}

export interface MermaidSceneEdge {
  id: string;
  from: string;
  to: string;
  points: MermaidPoint[];
  style: MermaidArrowStyle;
  markerStart: MermaidMarkerKind;
  markerEnd: MermaidMarkerKind;
  label?: string;
  labelLines?: string[];
  labelX?: number;
  labelY?: number;
  selfLoop?: boolean;
  isBackEdge?: boolean;
  startLabel?: string;
  endLabel?: string;
}

export interface MermaidScene {
  type: MermaidDiagramType;
  title?: string;
  direction?: MermaidDirection;
  width: number;
  height: number;
  groups: MermaidSceneRect[];
  lifelines: MermaidSceneLine[];
  nodes: MermaidSceneNode[];
  edges: MermaidSceneEdge[];
  notes: MermaidSceneRect[];
  activations: MermaidSceneRect[];
  stats: {
    nodeCount: number;
    edgeCount: number;
    groupCount: number;
  };
}

export type MermaidParseResult =
  | { ok: true; scene: MermaidScene }
  | { ok: false; reason: string; type?: MermaidDiagramType };

export const MERMAID_LIMITS = {
  maxSourceLength: 32_768,
  maxLines: 600,
  maxNodes: 160,
  maxEdges: 320,
  maxGroups: 48,
  maxDepth: 12,
  maxMembersPerBox: 40,
  maxIterations: 600,
  maxLabelLength: 240,
} as const;

function uniqueGroupId(rawId: string, usedIds: Set<string>): string {
  let candidate = rawId;
  let suffix = 2;
  while (usedIds.has(candidate)) {
    candidate = `${rawId}_${suffix++}`;
  }
  usedIds.add(candidate);
  return candidate;
}

const DIAGRAM_BADGE_LABELS: Record<MermaidDiagramType, string> = {
  flowchart: 'Flowchart',
  sequence: 'Sequence',
  state: 'State',
  class: 'Class',
  er: 'ER',
};

export function mermaidTypeBadge(type: MermaidDiagramType): string {
  return DIAGRAM_BADGE_LABELS[type];
}

const BR_RE = /<br\s*\/?>/gi;
const INIT_DIRECTIVE_RE = /^%%\{[\s\S]*?\}%%\s*$/;
const FLOWCHART_HEADER_RE = /^(?:flowchart|graph)(?:\s+(TD|TB|BT|LR|RL))?\s*;?\s*$/i;
const SEQUENCE_HEADER_RE = /^sequenceDiagram\s*;?\s*$/i;
const STATE_HEADER_RE = /^stateDiagram(?:-v2)?\s*;?\s*$/i;
const CLASS_HEADER_RE = /^classDiagram\s*;?\s*$/i;
const ER_HEADER_RE = /^erDiagram\s*;?\s*$/i;

function clampLabel(raw: string): string {
  const normalized = raw.replace(BR_RE, '\n').trim();
  if (normalized.length <= MERMAID_LIMITS.maxLabelLength) return normalized;
  return `${normalized.slice(0, MERMAID_LIMITS.maxLabelLength - 1)}…`;
}

function unquote(raw: string): string {
  const s = raw.trim();
  if (s.length >= 2 && ((s[0] === '"' && s[s.length - 1] === '"') || (s[0] === "'" && s[s.length - 1] === "'"))) {
    return s.slice(1, -1).replace(/\\"/g, '"').replace(/\\'/g, "'");
  }
  return s;
}

function estimateCharWidth(ch: string, fontSize: number): number {
  const code = ch.charCodeAt(0);
  if (code >= 0x2e80) return fontSize * 1.05;
  if ('iIl1|!.,:;\'`'.includes(ch)) return fontSize * 0.34;
  if ('mwMW@%'.includes(ch)) return fontSize * 0.82;
  if (code >= 65 && code <= 90) return fontSize * 0.65;
  if (code >= 48 && code <= 57) return fontSize * 0.56;
  if (ch === ' ') return fontSize * 0.32;
  return fontSize * 0.56;
}

function estimateTextWidth(text: string, fontSize = 13): number {
  let w = 0;
  for (let i = 0; i < text.length; i++) {
    w += estimateCharWidth(text[i], fontSize);
  }
  return w;
}

function wrapText(text: string, maxChars = 26, maxLines = 6): string[] {
  const clean = clampLabel(text);
  if (!clean) return [''];
  const paragraphs = clean.split('\n');
  const out: string[] = [];

  for (const para of paragraphs) {
    const trimmed = para.trim();
    if (!trimmed) {
      out.push('');
      continue;
    }
    if (trimmed.length <= maxChars) {
      out.push(trimmed);
      continue;
    }
    const words = trimmed.split(/\s+/);
    let current = '';
    for (const word of words) {
      if (out.length >= maxLines) break;
      if (!current) {
        if (word.length <= maxChars) {
          current = word;
        } else {
          let offset = 0;
          while (offset < word.length && out.length < maxLines) {
            out.push(word.slice(offset, offset + maxChars));
            offset += maxChars;
          }
          current = '';
        }
      } else if (current.length + 1 + word.length <= maxChars) {
        current = `${current} ${word}`;
      } else {
        out.push(current);
        if (word.length <= maxChars) {
          current = word;
        } else {
          let offset = 0;
          while (offset < word.length && out.length < maxLines) {
            out.push(word.slice(offset, offset + maxChars));
            offset += maxChars;
          }
          current = '';
        }
      }
    }
    if (current && out.length < maxLines) out.push(current);
    if (out.length >= maxLines) break;
  }

  return out.length > 0 ? out.slice(0, maxLines) : [''];
}

function maxLineWidth(lines: string[], fontSize = 13): number {
  let max = 0;
  for (const line of lines) {
    const w = estimateTextWidth(line, fontSize);
    if (w > max) max = w;
  }
  return max;
}

function preprocessLines(source: string): { ok: true; lines: string[]; title?: string } | { ok: false; reason: string } {
  if (source.length > MERMAID_LIMITS.maxSourceLength) {
    return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxSourceLength} characters` };
  }
  const normalized = source.replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n');
  let rawLines = normalized.split('\n');
  let title: string | undefined;

  // Optional YAML frontmatter block: ---\ntitle: ...\n---
  let startIdx = 0;
  while (startIdx < rawLines.length && !rawLines[startIdx].trim()) startIdx++;
  if (startIdx < rawLines.length && rawLines[startIdx].trim() === '---') {
    let closeIdx = -1;
    for (let i = startIdx + 1; i < Math.min(rawLines.length, startIdx + 20); i++) {
      if (rawLines[i].trim() === '---') {
        closeIdx = i;
        break;
      }
      const m = /^title\s*:\s*(.+)$/i.exec(rawLines[i].trim());
      if (m) title = clampLabel(unquote(m[1]));
    }
    if (closeIdx >= 0) {
      rawLines = rawLines.slice(closeIdx + 1);
    }
  }

  if (rawLines.length > MERMAID_LIMITS.maxLines) {
    return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxLines} lines` };
  }

  const lines: string[] = [];
  let inInitDirective = false;
  for (const raw of rawLines) {
    const t = raw.trim();
    if (!t) continue;
    if (inInitDirective) {
      if (t.includes('}%%')) inInitDirective = false;
      continue;
    }
    if (INIT_DIRECTIVE_RE.test(t)) continue;
    if (t.startsWith('%%{')) {
      inInitDirective = !t.includes('}%%');
      continue;
    }
    if (t.startsWith('%%')) continue;
    lines.push(t);
  }

  if (lines.length === 0) {
    return { ok: false, reason: 'Empty diagram' };
  }
  return { ok: true, lines, title };
}

function splitTopLevelSemicolons(line: string): string[] {
  const parts: string[] = [];
  let cur = '';
  let quote: string | null = null;
  let round = 0;
  let square = 0;
  let curly = 0;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (quote) {
      cur += ch;
      if (ch === '\\' && i + 1 < line.length) {
        cur += line[++i];
      } else if (ch === quote) {
        quote = null;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      cur += ch;
      continue;
    }
    if (ch === '(') round++;
    else if (ch === ')' && round > 0) round--;
    else if (ch === '[') square++;
    else if (ch === ']' && square > 0) square--;
    else if (ch === '{') curly++;
    else if (ch === '}' && curly > 0) curly--;
    if (ch === ';' && round === 0 && square === 0 && curly === 0) {
      if (cur.trim()) parts.push(cur.trim());
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (cur.trim()) parts.push(cur.trim());
  return parts;
}

/* -------------------------------------------------------------------------- */
/* Shared Cycle-Safe Layered Graph Layout                                     */
/* -------------------------------------------------------------------------- */

interface GraphNodeInput {
  id: string;
  label: string;
  lines: string[];
  shape: MermaidNodeShape;
  width: number;
  height: number;
  accent?: 'default' | 'plan' | 'start' | 'end' | 'actor';
  groupId?: string;
  classStereotype?: string;
  fields?: string[];
  methods?: string[];
  erAttributes?: MermaidErAttribute[];
  order: number;
}

interface GraphEdgeInput {
  id: string;
  from: string;
  to: string;
  style: MermaidArrowStyle;
  markerStart: MermaidMarkerKind;
  markerEnd: MermaidMarkerKind;
  label?: string;
  startLabel?: string;
  endLabel?: string;
}

interface GraphGroupInput {
  id: string;
  label: string;
  parentId?: string;
  kind: 'subgraph' | 'composite';
  depth: number;
}

interface NodeRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

function boundaryPoint(rect: NodeRect, shape: MermaidNodeShape, targetX: number, targetY: number): MermaidPoint {
  const cx = rect.x + rect.w / 2;
  const cy = rect.y + rect.h / 2;
  const dx = targetX - cx;
  const dy = targetY - cy;
  if (dx === 0 && dy === 0) return { x: cx, y: cy };

  if (shape === 'circle' || shape === 'start' || shape === 'end') {
    const r = Math.min(rect.w, rect.h) / 2;
    const len = Math.hypot(dx, dy);
    return { x: cx + (dx / len) * r, y: cy + (dy / len) * r };
  }

  if (shape === 'diamond') {
    const hw = rect.w / 2;
    const hh = rect.h / 2;
    const denom = Math.abs(dx) / hw + Math.abs(dy) / hh;
    const t = denom > 0 ? 1 / denom : 1;
    return { x: cx + dx * t, y: cy + dy * t };
  }

  const hw = rect.w / 2;
  const hh = rect.h / 2;
  const tx = dx !== 0 ? hw / Math.abs(dx) : Number.POSITIVE_INFINITY;
  const ty = dy !== 0 ? hh / Math.abs(dy) : Number.POSITIVE_INFINITY;
  const t = Math.min(tx, ty);
  return { x: cx + dx * t, y: cy + dy * t };
}

function findOutermostGroup(groupId: string | undefined, groupMap: Map<string, GraphGroupInput>): string {
  if (!groupId) return '';
  let cur = groupId;
  let guard = 0;
  while (guard++ < 32) {
    const g = groupMap.get(cur);
    if (!g?.parentId) return cur;
    cur = g.parentId;
  }
  return cur;
}

function layoutLayeredGraph(
  type: MermaidDiagramType,
  direction: MermaidDirection,
  nodeInputs: GraphNodeInput[],
  edgeInputs: GraphEdgeInput[],
  groupInputs: GraphGroupInput[],
  title?: string,
): MermaidScene {
  const isHorizontal = direction === 'LR' || direction === 'RL';
  const isReversed = direction === 'BT' || direction === 'RL';
  const nodeMap = new Map<string, GraphNodeInput>();
  for (const n of nodeInputs) nodeMap.set(n.id, n);

  const groupMap = new Map<string, GraphGroupInput>();
  for (const g of groupInputs) groupMap.set(g.id, g);

  const adj = new Map<string, string[]>();
  const indeg = new Map<string, number>();
  for (const n of nodeInputs) {
    adj.set(n.id, []);
    indeg.set(n.id, 0);
  }
  for (const e of edgeInputs) {
    if (e.from === e.to) continue;
    adj.get(e.from)?.push(e.to);
    indeg.set(e.to, (indeg.get(e.to) ?? 0) + 1);
  }

  // Iterative DFS back-edge detection (cycle-safe, bounded iterations).
  const color = new Map<string, 0 | 1 | 2>(); // 0=unvisited, 1=visiting, 2=done
  const backEdgeIds = new Set<string>();

  const roots = nodeInputs
    .filter((n) => (indeg.get(n.id) ?? 0) === 0)
    .sort((a, b) => a.order - b.order)
    .map((n) => n.id);
  const visitOrder = [...roots, ...nodeInputs.map((n) => n.id)];

  const edgeLookup = new Map<string, GraphEdgeInput[]>();
  for (const e of edgeInputs) {
    if (e.from === e.to) continue;
    const key = `${e.from}\0${e.to}`;
    const list = edgeLookup.get(key) ?? [];
    list.push(e);
    edgeLookup.set(key, list);
  }

  let dfsGuard = 0;
  const maxDfsSteps = MERMAID_LIMITS.maxNodes * 16 + MERMAID_LIMITS.maxEdges * 4 + 100;
  for (const startId of visitOrder) {
    if ((color.get(startId) ?? 0) !== 0) continue;
    const stack: Array<{ id: string; nextIdx: number }> = [{ id: startId, nextIdx: 0 }];
    color.set(startId, 1);

    while (stack.length > 0 && dfsGuard++ < maxDfsSteps) {
      const top = stack[stack.length - 1];
      const neighbors = adj.get(top.id) ?? [];
      if (top.nextIdx >= neighbors.length) {
        color.set(top.id, 2);
        stack.pop();
        continue;
      }
      const next = neighbors[top.nextIdx++];
      const nextColor = color.get(next) ?? 0;
      if (nextColor === 1) {
        const pairKey = `${top.id}\0${next}`;
        const matches = edgeLookup.get(pairKey);
        if (matches) {
          for (const em of matches) backEdgeIds.add(em.id);
        }
      } else if (nextColor === 0) {
        color.set(next, 1);
        stack.push({ id: next, nextIdx: 0 });
      }
    }
  }

  // Build DAG adjacency without self-loops or back-edges.
  const dagAdj = new Map<string, string[]>();
  const dagParents = new Map<string, string[]>();
  const dagIndeg = new Map<string, number>();
  for (const n of nodeInputs) {
    dagAdj.set(n.id, []);
    dagParents.set(n.id, []);
    dagIndeg.set(n.id, 0);
  }
  for (const e of edgeInputs) {
    if (e.from === e.to || backEdgeIds.has(e.id)) continue;
    dagAdj.get(e.from)?.push(e.to);
    dagParents.get(e.to)?.push(e.from);
    dagIndeg.set(e.to, (dagIndeg.get(e.to) ?? 0) + 1);
  }

  // Longest-path rank assignment via Kahn's topological sort.
  const rank = new Map<string, number>();
  const queue: string[] = [];
  for (const n of nodeInputs) {
    rank.set(n.id, 0);
    if ((dagIndeg.get(n.id) ?? 0) === 0) queue.push(n.id);
  }

  let qIdx = 0;
  let maxRank = 0;
  while (qIdx < queue.length && qIdx < MERMAID_LIMITS.maxIterations) {
    const u = queue[qIdx++];
    const uRank = rank.get(u) ?? 0;
    const outs = dagAdj.get(u) ?? [];
    for (const v of outs) {
      const cand = uRank + 1;
      if (cand > (rank.get(v) ?? 0)) {
        rank.set(v, cand);
        if (cand > maxRank) maxRank = cand;
      }
      const rem = (dagIndeg.get(v) ?? 0) - 1;
      dagIndeg.set(v, rem);
      if (rem === 0) queue.push(v);
    }
  }

  // Safety relaxation for any unvisited nodes (bounded).
  if (qIdx < nodeInputs.length) {
    for (let iter = 0; iter < Math.min(nodeInputs.length, 32); iter++) {
      let changed = false;
      for (const e of edgeInputs) {
        if (e.from === e.to || backEdgeIds.has(e.id)) continue;
        const nextR = (rank.get(e.from) ?? 0) + 1;
        if (nextR > (rank.get(e.to) ?? 0) && nextR < nodeInputs.length) {
          rank.set(e.to, nextR);
          if (nextR > maxRank) maxRank = nextR;
          changed = true;
        }
      }
      if (!changed) break;
    }
  }

  // Group nodes into layers.
  const layerBuckets = new Map<number, GraphNodeInput[]>();
  for (const n of nodeInputs) {
    const r = rank.get(n.id) ?? 0;
    const finalRank = isReversed ? maxRank - r : r;
    const bucket = layerBuckets.get(finalRank) ?? [];
    bucket.push(n);
    layerBuckets.set(finalRank, bucket);
  }
  const layerKeys = [...layerBuckets.keys()].sort((a, b) => a - b);

  // Initial sort by outermost group then parse order.
  for (const lk of layerKeys) {
    const bucket = layerBuckets.get(lk)!;
    bucket.sort((a, b) => {
      const ga = findOutermostGroup(a.groupId, groupMap);
      const gb = findOutermostGroup(b.groupId, groupMap);
      if (ga !== gb) return ga.localeCompare(gb);
      return a.order - b.order;
    });
  }

  // 2-pass barycenter crossing reduction (preserving outermost group cohesion).
  const posInLayer = new Map<string, number>();
  const rebuildPositions = () => {
    for (const lk of layerKeys) {
      layerBuckets.get(lk)!.forEach((n, idx) => posInLayer.set(n.id, idx));
    }
  };
  rebuildPositions();

  for (let pass = 0; pass < 2; pass++) {
    for (const lk of layerKeys) {
      const bucket = layerBuckets.get(lk)!;
      if (bucket.length <= 1) continue;
      bucket.sort((a, b) => {
        const ga = findOutermostGroup(a.groupId, groupMap);
        const gb = findOutermostGroup(b.groupId, groupMap);
        if (ga !== gb) return ga.localeCompare(gb);
        const pa = isReversed ? dagAdj.get(a.id) ?? [] : dagParents.get(a.id) ?? [];
        const pb = isReversed ? dagAdj.get(b.id) ?? [] : dagParents.get(b.id) ?? [];
        const avgA = pa.length > 0 ? pa.reduce((s, id) => s + (posInLayer.get(id) ?? 0), 0) / pa.length : posInLayer.get(a.id) ?? 0;
        const avgB = pb.length > 0 ? pb.reduce((s, id) => s + (posInLayer.get(id) ?? 0), 0) / pb.length : posInLayer.get(b.id) ?? 0;
        if (avgA !== avgB) return avgA - avgB;
        return a.order - b.order;
      });
    }
    rebuildPositions();
  }

  // Compute primary-axis thickness per layer and total cross-axis span.
  const layerGap = isHorizontal ? 86 : 68;
  const nodeGap = isHorizontal ? 38 : 44;
  const layerSpan = new Map<number, number>();
  let maxCrossSpan = 0;

  for (const lk of layerKeys) {
    const bucket = layerBuckets.get(lk)!;
    let primarySize = 0;
    let crossTotal = 0;
    bucket.forEach((n, i) => {
      primarySize = Math.max(primarySize, isHorizontal ? n.width : n.height);
      crossTotal += (isHorizontal ? n.height : n.width) + (i > 0 ? nodeGap : 0);
    });
    layerSpan.set(lk, primarySize);
    if (crossTotal > maxCrossSpan) maxCrossSpan = crossTotal;
  }

  // Assign coordinates centered around cross axis.
  const padX = 48;
  const padY = title ? 68 : 44;
  const rects = new Map<string, NodeRect>();
  let primaryCursor = isHorizontal ? padX : padY;

  for (const lk of layerKeys) {
    const bucket = layerBuckets.get(lk)!;
    const pSize = layerSpan.get(lk) ?? 40;
    const crossTotal = bucket.reduce(
      (sum, n, i) => sum + (isHorizontal ? n.height : n.width) + (i > 0 ? nodeGap : 0),
      0,
    );
    let crossCursor = (isHorizontal ? padY : padX) + Math.max(0, (maxCrossSpan - crossTotal) / 2);

    for (const n of bucket) {
      if (isHorizontal) {
        rects.set(n.id, {
          x: primaryCursor + (pSize - n.width) / 2,
          y: crossCursor,
          w: n.width,
          h: n.height,
        });
        crossCursor += n.height + nodeGap;
      } else {
        rects.set(n.id, {
          x: crossCursor,
          y: primaryCursor + (pSize - n.height) / 2,
          w: n.width,
          h: n.height,
        });
        crossCursor += n.width + nodeGap;
      }
    }
    primaryCursor += pSize + layerGap;
  }

  // Compute nested group bounding boxes bottom-up (deepest first).
  const groupRects = new Map<string, MermaidSceneRect>();
  const groupsByDepthDesc = [...groupInputs].sort((a, b) => b.depth - a.depth);
  const memberMap = new Map<string, string[]>();
  for (const n of nodeInputs) {
    let cur = n.groupId;
    let guard = 0;
    while (cur && guard++ < 32) {
      const list = memberMap.get(cur) ?? [];
      list.push(n.id);
      memberMap.set(cur, list);
      cur = groupMap.get(cur)?.parentId;
    }
  }

  for (const g of groupsByDepthDesc) {
    const ids = memberMap.get(g.id) ?? [];
    let minX = Number.POSITIVE_INFINITY;
    let minY = Number.POSITIVE_INFINITY;
    let maxX = Number.NEGATIVE_INFINITY;
    let maxY = Number.NEGATIVE_INFINITY;

    for (const id of ids) {
      const r = rects.get(id);
      if (!r) continue;
      if (r.x < minX) minX = r.x;
      if (r.y < minY) minY = r.y;
      if (r.x + r.w > maxX) maxX = r.x + r.w;
      if (r.y + r.h > maxY) maxY = r.y + r.h;
    }

    for (const child of groupInputs) {
      if (child.parentId !== g.id) continue;
      const cr = groupRects.get(child.id);
      if (!cr) continue;
      if (cr.x < minX) minX = cr.x;
      if (cr.y < minY) minY = cr.y;
      if (cr.x + cr.width > maxX) maxX = cr.x + cr.width;
      if (cr.y + cr.height > maxY) maxY = cr.y + cr.height;
    }

    if (!Number.isFinite(minX)) continue;
    const gPad = 18;
    const headerH = 26;
    const minLabelW = estimateTextWidth(g.label, 12) + 32;
    const rawW = maxX - minX + gPad * 2;
    const width = Math.max(rawW, minLabelW);
    groupRects.set(g.id, {
      id: g.id,
      kind: g.kind,
      x: minX - gPad - (width - rawW) / 2,
      y: minY - gPad - headerH,
      width,
      height: maxY - minY + gPad * 2 + headerH,
      label: g.label,
      depth: g.depth,
    });
  }

  // Track overall bounds before routing back-edges.
  let sceneMinX = padX;
  let sceneMinY = title ? 32 : 24;
  let sceneMaxX = 0;
  let sceneMaxY = 0;

  for (const r of rects.values()) {
    sceneMinX = Math.min(sceneMinX, r.x);
    sceneMinY = Math.min(sceneMinY, r.y);
    sceneMaxX = Math.max(sceneMaxX, r.x + r.w);
    sceneMaxY = Math.max(sceneMaxY, r.y + r.h);
  }
  for (const gr of groupRects.values()) {
    sceneMinX = Math.min(sceneMinX, gr.x);
    sceneMinY = Math.min(sceneMinY, gr.y);
    sceneMaxX = Math.max(sceneMaxX, gr.x + gr.width);
    sceneMaxY = Math.max(sceneMaxY, gr.y + gr.height);
  }

  // Build scene edges with clean routing.
  const sceneEdges: MermaidSceneEdge[] = [];
  let backLane = 0;
  let selfCount = 0;

  for (const e of edgeInputs) {
    const srcNode = nodeMap.get(e.from);
    const dstNode = nodeMap.get(e.to);
    const sr = rects.get(e.from);
    const dr = rects.get(e.to);
    if (!srcNode || !dstNode || !sr || !dr) continue;

    const labelLines = e.label ? wrapText(e.label, 22, 3) : undefined;
    const isSelf = e.from === e.to;
    const isBack = backEdgeIds.has(e.id);

    if (isSelf) {
      const loopW = 38 + (selfCount++ % 3) * 14;
      const sx = sr.x + sr.w;
      const syTop = sr.y + sr.h * 0.3;
      const syBot = sr.y + sr.h * 0.7;
      const pts: MermaidPoint[] = [
        { x: sx, y: syTop },
        { x: sx + loopW, y: syTop },
        { x: sx + loopW, y: syBot },
        { x: sx, y: syBot },
      ];
      sceneMaxX = Math.max(sceneMaxX, sx + loopW + 18);
      sceneEdges.push({
        id: e.id,
        from: e.from,
        to: e.to,
        points: pts,
        style: e.style,
        markerStart: e.markerStart,
        markerEnd: e.markerEnd,
        label: e.label,
        labelLines,
        labelX: sx + loopW + 8,
        labelY: (syTop + syBot) / 2,
        selfLoop: true,
        startLabel: e.startLabel,
        endLabel: e.endLabel,
      });
      continue;
    }

    if (isBack) {
      const laneOffset = 34 + backLane++ * 24;
      const sCx = sr.x + sr.w / 2;
      const sCy = sr.y + sr.h / 2;
      const dCx = dr.x + dr.w / 2;
      const dCy = dr.y + dr.h / 2;
      let pts: MermaidPoint[];
      let labelX: number;
      let labelY: number;
      if (isHorizontal) {
        const yRail = sceneMaxY + laneOffset;
        pts = [
          { x: sCx, y: sr.y + sr.h },
          { x: sCx, y: yRail },
          { x: dCx, y: yRail },
          { x: dCx, y: dr.y + dr.h },
        ];
        labelX = (sCx + dCx) / 2;
        labelY = yRail - 8;
        sceneMaxY = Math.max(sceneMaxY, yRail + 20);
      } else {
        const xRail = sceneMaxX + laneOffset;
        pts = [
          { x: sr.x + sr.w, y: sCy },
          { x: xRail, y: sCy },
          { x: xRail, y: dCy },
          { x: dr.x + dr.w, y: dCy },
        ];
        labelX = xRail + 8;
        labelY = (sCy + dCy) / 2;
        sceneMaxX = Math.max(sceneMaxX, xRail + (labelLines ? maxLineWidth(labelLines, 11) + 20 : 20));
      }
      sceneEdges.push({
        id: e.id,
        from: e.from,
        to: e.to,
        points: pts,
        style: e.style,
        markerStart: e.markerStart,
        markerEnd: e.markerEnd,
        label: e.label,
        labelLines,
        labelX,
        labelY,
        isBackEdge: true,
        startLabel: e.startLabel,
        endLabel: e.endLabel,
      });
      continue;
    }

    const sCx = sr.x + sr.w / 2;
    const sCy = sr.y + sr.h / 2;
    const dCx = dr.x + dr.w / 2;
    const dCy = dr.y + dr.h / 2;
    const startPt = boundaryPoint(sr, srcNode.shape, dCx, dCy);
    const endPt = boundaryPoint(dr, dstNode.shape, sCx, sCy);
    const rankDiff = Math.abs((rank.get(e.to) ?? 0) - (rank.get(e.from) ?? 0));

    let pts: MermaidPoint[];
    if (rankDiff <= 1) {
      if (isHorizontal) {
        const midX = (startPt.x + endPt.x) / 2;
        pts = Math.abs(startPt.y - endPt.y) < 4
          ? [startPt, endPt]
          : [startPt, { x: midX, y: startPt.y }, { x: midX, y: endPt.y }, endPt];
      } else {
        const midY = (startPt.y + endPt.y) / 2;
        pts = Math.abs(startPt.x - endPt.x) < 4
          ? [startPt, endPt]
          : [startPt, { x: startPt.x, y: midY }, { x: endPt.x, y: midY }, endPt];
      }
    } else if (isHorizontal) {
      const midX = (startPt.x + endPt.x) / 2;
      const offsetY = Math.abs(startPt.y - endPt.y) < 12 ? 26 : 0;
      pts = [startPt, { x: midX, y: startPt.y + offsetY }, { x: midX, y: endPt.y + offsetY }, endPt];
    } else {
      const midY = (startPt.y + endPt.y) / 2;
      const offsetX = Math.abs(startPt.x - endPt.x) < 12 ? 26 : 0;
      pts = [startPt, { x: startPt.x + offsetX, y: midY }, { x: endPt.x + offsetX, y: midY }, endPt];
    }

    const midIdx = Math.floor(pts.length / 2);
    const a = pts[Math.max(0, midIdx - 1)];
    const b = pts[midIdx];
    const labelX = (a.x + b.x) / 2;
    const labelY = (a.y + b.y) / 2;

    sceneEdges.push({
      id: e.id,
      from: e.from,
      to: e.to,
      points: pts,
      style: e.style,
      markerStart: e.markerStart,
      markerEnd: e.markerEnd,
      label: e.label,
      labelLines,
      labelX,
      labelY,
      startLabel: e.startLabel,
      endLabel: e.endLabel,
    });
  }

  // Normalize shift so everything sits neatly with clean outer padding.
  const marginX = 36;
  const marginTop = title ? 58 : 32;
  const marginBottom = 36;
  const shiftX = marginX - sceneMinX;
  const shiftY = marginTop - sceneMinY;

  const nodes: MermaidSceneNode[] = nodeInputs.map((n) => {
    const r = rects.get(n.id)!;
    return {
      id: n.id,
      label: n.label,
      lines: n.lines,
      shape: n.shape,
      x: round1(r.x + shiftX),
      y: round1(r.y + shiftY),
      width: round1(r.w),
      height: round1(r.h),
      accent: n.accent,
      classStereotype: n.classStereotype,
      fields: n.fields,
      methods: n.methods,
      erAttributes: n.erAttributes,
    };
  });

  const groups: MermaidSceneRect[] = [...groupRects.values()]
    .sort((a, b) => (a.depth ?? 0) - (b.depth ?? 0))
    .map((g) => ({
      ...g,
      x: round1(g.x + shiftX),
      y: round1(g.y + shiftY),
      width: round1(g.width),
      height: round1(g.height),
    }));

  const edges: MermaidSceneEdge[] = sceneEdges.map((e) => ({
    ...e,
    points: e.points.map((p) => ({ x: round1(p.x + shiftX), y: round1(p.y + shiftY) })),
    labelX: e.labelX !== undefined ? round1(e.labelX + shiftX) : undefined,
    labelY: e.labelY !== undefined ? round1(e.labelY + shiftY) : undefined,
  }));

  const width = Math.max(240, round1(sceneMaxX + shiftX + marginX));
  const height = Math.max(140, round1(sceneMaxY + shiftY + marginBottom));

  return {
    type,
    title,
    direction,
    width,
    height,
    groups,
    lifelines: [],
    nodes,
    edges,
    notes: [],
    activations: [],
    stats: {
      nodeCount: nodes.length,
      edgeCount: edges.length,
      groupCount: groups.length,
    },
  };
}

function round1(n: number): number {
  return Math.round(n * 10) / 10;
}

function measureFlowNode(shape: MermaidNodeShape, lines: string[]): { width: number; height: number } {
  const fontSize = 13;
  const lineH = 18;
  const textW = Math.max(28, maxLineWidth(lines, fontSize));
  const textH = Math.max(1, lines.length) * lineH;

  switch (shape) {
    case 'circle': {
      const d = Math.max(54, Math.ceil(Math.hypot(textW + 18, textH + 14)));
      return { width: d, height: d };
    }
    case 'diamond': {
      const w = Math.max(92, Math.ceil(textW * 1.55 + 42));
      const h = Math.max(64, Math.ceil(textH * 1.75 + 28));
      return { width: w, height: h };
    }
    case 'hexagon':
      return { width: Math.max(96, Math.ceil(textW + 52)), height: Math.max(46, Math.ceil(textH + 22)) };
    case 'parallelogram':
    case 'asymmetric':
      return { width: Math.max(96, Math.ceil(textW + 46)), height: Math.max(44, Math.ceil(textH + 22)) };
    case 'cylinder':
      return { width: Math.max(88, Math.ceil(textW + 34)), height: Math.max(54, Math.ceil(textH + 30)) };
    case 'subroutine':
      return { width: Math.max(92, Math.ceil(textW + 44)), height: Math.max(44, Math.ceil(textH + 22)) };
    case 'stadium':
      return { width: Math.max(88, Math.ceil(textW + 38)), height: Math.max(42, Math.ceil(textH + 20)) };
    case 'start':
    case 'end':
      return { width: 26, height: 26 };
    default:
      return { width: Math.max(84, Math.ceil(textW + 30)), height: Math.max(42, Math.ceil(textH + 20)) };
  }
}

/* -------------------------------------------------------------------------- */
/* Flowchart / Graph Parser                                                   */
/* -------------------------------------------------------------------------- */

interface ParsedFlowNodeToken {
  id: string;
  label?: string;
  shape?: MermaidNodeShape;
  nextIdx: number;
}

function isFlowIdChar(ch: string): boolean {
  const c = ch.charCodeAt(0);
  return (
    (c >= 65 && c <= 90) ||
    (c >= 97 && c <= 122) ||
    (c >= 48 && c <= 57) ||
    ch === '_' ||
    ch === '-' ||
    ch === '.'
  );
}

function skipWs(s: string, i: number): number {
  while (i < s.length && (s[i] === ' ' || s[i] === '\t')) i++;
  return i;
}

function readDelimited(s: string, start: number, open: string, close: string): { text: string; end: number } | null {
  if (!s.startsWith(open, start)) return null;
  let i = start + open.length;
  let quote: string | null = null;
  let depth = 0;

  while (i < s.length) {
    const ch = s[i];
    if (quote) {
      if (ch === '\\' && i + 1 < s.length) {
        i += 2;
        continue;
      }
      if (ch === quote) quote = null;
      i++;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      i++;
      continue;
    }
    if (close.length === 1 && ch === open) {
      depth++;
      i++;
      continue;
    }
    if (s.startsWith(close, i)) {
      if (depth > 0) {
        depth--;
        i++;
        continue;
      }
      return { text: s.slice(start + open.length, i), end: i + close.length };
    }
    i++;
  }
  return null;
}

const FLOW_SHAPES: Array<{ open: string; close: string; shape: MermaidNodeShape }> = [
  { open: '([', close: '])', shape: 'stadium' },
  { open: '[[', close: ']]', shape: 'subroutine' },
  { open: '[(', close: ')]', shape: 'cylinder' },
  { open: '((', close: '))', shape: 'circle' },
  { open: '{{', close: '}}', shape: 'hexagon' },
  { open: '[/', close: '/]', shape: 'parallelogram' },
  { open: '[\\', close: '\\]', shape: 'parallelogram' },
  { open: '[/', close: '\\]', shape: 'parallelogram' },
  { open: '[\\', close: '/]', shape: 'parallelogram' },
  { open: '>', close: ']', shape: 'asymmetric' },
  { open: '{', close: '}', shape: 'diamond' },
  { open: '(', close: ')', shape: 'round' },
  { open: '[', close: ']', shape: 'rect' },
];

function parseFlowNode(s: string, start: number): ParsedFlowNodeToken | { error: string } | null {
  let i = skipWs(s, start);
  if (i >= s.length) return null;

  const idStart = i;
  while (i < s.length) {
    const ch = s[i];
    // Stop before arrow prefixes like '-', '=', '<' when '-' is followed by '-', '>', or '.'
    if (ch === '-' && (s[i + 1] === '-' || s[i + 1] === '>' || s[i + 1] === '.')) break;
    if (!isFlowIdChar(ch)) break;
    i++;
  }
  const id = s.slice(idStart, i);
  if (!id) return null;

  let label: string | undefined;
  let shape: MermaidNodeShape | undefined;

  if (i < s.length) {
    for (const def of FLOW_SHAPES) {
      if (s.startsWith(def.open, i)) {
        const res = readDelimited(s, i, def.open, def.close);
        if (!res) return { error: `Unclosed node shape delimiter "${def.open}"` };
        label = unquote(res.text);
        shape = def.shape;
        i = res.end;
        break;
      }
    }
  }

  // Optional :::className shorthand
  if (s.startsWith(':::', i)) {
    i += 3;
    while (i < s.length && isFlowIdChar(s[i])) i++;
  }

  return { id, label, shape, nextIdx: i };
}

interface ParsedFlowArrow {
  style: MermaidArrowStyle;
  markerStart: MermaidMarkerKind;
  markerEnd: MermaidMarkerKind;
  label?: string;
  nextIdx: number;
}

const FLOW_ARROW_OPS: Array<{
  op: string;
  style: MermaidArrowStyle;
  markerStart: MermaidMarkerKind;
  markerEnd: MermaidMarkerKind;
}> = [
  { op: '<-->', style: 'solid', markerStart: 'arrow', markerEnd: 'arrow' },
  { op: 'o--o', style: 'solid', markerStart: 'circle', markerEnd: 'circle' },
  { op: 'x--x', style: 'solid', markerStart: 'cross', markerEnd: 'cross' },
  { op: '-.->', style: 'dashed', markerStart: 'none', markerEnd: 'arrow' },
  { op: '-..->', style: 'dashed', markerStart: 'none', markerEnd: 'arrow' },
  { op: '==>', style: 'thick', markerStart: 'none', markerEnd: 'arrow' },
  { op: '===', style: 'thick', markerStart: 'none', markerEnd: 'none' },
  { op: '-->', style: 'solid', markerStart: 'none', markerEnd: 'arrow' },
  { op: '--o', style: 'solid', markerStart: 'none', markerEnd: 'circle' },
  { op: '--x', style: 'solid', markerStart: 'none', markerEnd: 'cross' },
  { op: '---', style: 'solid', markerStart: 'none', markerEnd: 'none' },
  { op: '-.-', style: 'dashed', markerStart: 'none', markerEnd: 'none' },
  { op: '->', style: 'solid', markerStart: 'none', markerEnd: 'arrow' },
];

function parseFlowArrow(s: string, start: number): ParsedFlowArrow | null {
  const i = skipWs(s, start);
  if (i >= s.length) return null;

  // Inline labeled arrows: -- text -->, -. text .->, == text ==>, -- text ---
  const labeledPatterns: Array<{
    open: string;
    close: string;
    style: MermaidArrowStyle;
    markerEnd: MermaidMarkerKind;
  }> = [
    { open: '-.', close: '.->', style: 'dashed', markerEnd: 'arrow' },
    { open: '-.', close: '.-', style: 'dashed', markerEnd: 'none' },
    { open: '==', close: '==>', style: 'thick', markerEnd: 'arrow' },
    { open: '==', close: '===', style: 'thick', markerEnd: 'none' },
    { open: '--', close: '-->', style: 'solid', markerEnd: 'arrow' },
    { open: '--', close: '---', style: 'solid', markerEnd: 'none' },
    { open: '--', close: '--o', style: 'solid', markerEnd: 'circle' },
    { open: '--', close: '--x', style: 'solid', markerEnd: 'cross' },
  ];

  for (const pat of labeledPatterns) {
    if (s.startsWith(pat.open, i)) {
      const afterOpen = s[i + pat.open.length];
      if (afterOpen === ' ' || afterOpen === '\t' || afterOpen === '"') {
        const closeIdx = s.indexOf(pat.close, i + pat.open.length);
        if (closeIdx > i + pat.open.length) {
          const rawLabel = s.slice(i + pat.open.length, closeIdx).trim();
          return {
            style: pat.style,
            markerStart: 'none',
            markerEnd: pat.markerEnd,
            label: rawLabel ? unquote(rawLabel) : undefined,
            nextIdx: closeIdx + pat.close.length,
          };
        }
      }
    }
  }

  for (const def of FLOW_ARROW_OPS) {
    if (s.startsWith(def.op, i)) {
      let nextIdx = i + def.op.length;
      let label: string | undefined;
      const ws = skipWs(s, nextIdx);
      if (s[ws] === '|') {
        const pipeEnd = s.indexOf('|', ws + 1);
        if (pipeEnd < 0) return null;
        label = unquote(s.slice(ws + 1, pipeEnd).trim());
        nextIdx = pipeEnd + 1;
      }
      return {
        style: def.style,
        markerStart: def.markerStart,
        markerEnd: def.markerEnd,
        label,
        nextIdx,
      };
    }
  }

  return null;
}

function parseFlowchart(lines: string[], title?: string): MermaidParseResult {
  const headerMatch = FLOWCHART_HEADER_RE.exec(lines[0]);
  if (!headerMatch) {
    return { ok: false, reason: 'Invalid flowchart header', type: 'flowchart' };
  }
  const direction = ((headerMatch[1] ?? 'TD').toUpperCase() as MermaidDirection);

  const nodesMap = new Map<string, GraphNodeInput>();
  const edges: GraphEdgeInput[] = [];
  const groups: GraphGroupInput[] = [];
  const usedGroupIds = new Set<string>();
  const groupStack: string[] = [];
  let nodeOrder = 0;
  let edgeSeq = 0;
  let groupSeq = 0;

  const ensureNode = (id: string, label?: string, shape?: MermaidNodeShape): GraphNodeInput | string => {
    const existing = nodesMap.get(id);
    if (existing) {
      if (label !== undefined) {
        existing.label = clampLabel(label);
        existing.lines = wrapText(label, 24, 5);
      }
      if (shape !== undefined) {
        existing.shape = shape;
        if (shape === 'diamond') existing.accent = 'plan';
      }
      if (label !== undefined || shape !== undefined) {
        const sz = measureFlowNode(existing.shape, existing.lines);
        existing.width = sz.width;
        existing.height = sz.height;
      }
      if (!existing.groupId && groupStack.length > 0) {
        existing.groupId = groupStack[groupStack.length - 1];
      }
      return existing;
    }
    if (nodesMap.size >= MERMAID_LIMITS.maxNodes) {
      return `Diagram exceeds ${MERMAID_LIMITS.maxNodes} nodes`;
    }
    const finalLabel = clampLabel(label ?? id);
    const finalShape: MermaidNodeShape = shape ?? 'rect';
    const wrapped = wrapText(finalLabel, 24, 5);
    const sz = measureFlowNode(finalShape, wrapped);
    const node: GraphNodeInput = {
      id,
      label: finalLabel,
      lines: wrapped,
      shape: finalShape,
      width: sz.width,
      height: sz.height,
      accent: finalShape === 'diamond' ? 'plan' : 'default',
      groupId: groupStack.length > 0 ? groupStack[groupStack.length - 1] : undefined,
      order: nodeOrder++,
    };
    nodesMap.set(id, node);
    return node;
  };

  for (let li = 1; li < lines.length; li++) {
    const stmts = splitTopLevelSemicolons(lines[li]);
    for (const stmt of stmts) {
      if (!stmt) continue;
      if (/^(?:style|classDef|class|linkStyle|click|accTitle|accDescr)\b/i.test(stmt)) continue;
      if (/^direction\s+(TD|TB|BT|LR|RL)$/i.test(stmt)) continue;

      if (/^subgraph\b/i.test(stmt)) {
        if (groups.length >= MERMAID_LIMITS.maxGroups) {
          return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxGroups} subgraphs`, type: 'flowchart' };
        }
        const rest = stmt.slice('subgraph'.length).trim();
        let rawGId = `sg_${++groupSeq}`;
        let gLabel = rest || rawGId;
        const bracketMatch = /^([A-Za-z0-9_.-]+)\s*\[(.+)\]$/.exec(rest);
        if (bracketMatch) {
          rawGId = bracketMatch[1];
          gLabel = unquote(bracketMatch[2]);
        } else {
          gLabel = unquote(rest);
        }
        const gId = uniqueGroupId(rawGId, usedGroupIds);
        groups.push({
          id: gId,
          label: clampLabel(gLabel),
          parentId: groupStack.length > 0 ? groupStack[groupStack.length - 1] : undefined,
          kind: 'subgraph',
          depth: groupStack.length,
        });
        groupStack.push(gId);
        continue;
      }

      if (/^end$/i.test(stmt)) {
        if (groupStack.length === 0) {
          return { ok: false, reason: 'Unexpected "end" without matching subgraph', type: 'flowchart' };
        }
        groupStack.pop();
        continue;
      }

      // Parse chained edge/fan-out statement: A & B --> C & D --> E
      let idx = 0;
      const parseGroup = (): string[] | { error: string } => {
        const ids: string[] = [];
        while (idx < stmt.length) {
          const parsed = parseFlowNode(stmt, idx);
          if (!parsed) break;
          if ('error' in parsed) return parsed;
          const ensured = ensureNode(parsed.id, parsed.label, parsed.shape);
          if (typeof ensured === 'string') return { error: ensured };
          ids.push(ensured.id);
          idx = skipWs(stmt, parsed.nextIdx);
          if (stmt[idx] === '&') {
            idx = skipWs(stmt, idx + 1);
            continue;
          }
          break;
        }
        return ids;
      };

      const firstGroup = parseGroup();
      if (!Array.isArray(firstGroup)) {
        return { ok: false, reason: firstGroup.error, type: 'flowchart' };
      }
      if (firstGroup.length === 0) {
        return { ok: false, reason: `Unrecognized flowchart statement: ${stmt.slice(0, 48)}`, type: 'flowchart' };
      }

      let prevIds = firstGroup;
      while (idx < stmt.length) {
        const arrow = parseFlowArrow(stmt, idx);
        if (!arrow) {
          const trailing = stmt.slice(idx).trim();
          if (trailing) {
            return { ok: false, reason: `Unexpected flowchart token: ${trailing.slice(0, 32)}`, type: 'flowchart' };
          }
          break;
        }
        idx = skipWs(stmt, arrow.nextIdx);
        const nextGroup = parseGroup();
        if (!Array.isArray(nextGroup)) {
          return { ok: false, reason: nextGroup.error, type: 'flowchart' };
        }
        if (nextGroup.length === 0) {
          return { ok: false, reason: 'Incomplete edge statement', type: 'flowchart' };
        }
        for (const from of prevIds) {
          for (const to of nextGroup) {
            if (edges.length >= MERMAID_LIMITS.maxEdges) {
              return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxEdges} edges`, type: 'flowchart' };
            }
            edges.push({
              id: `e_${++edgeSeq}`,
              from,
              to,
              style: arrow.style,
              markerStart: arrow.markerStart,
              markerEnd: arrow.markerEnd,
              label: arrow.label,
            });
          }
        }
        prevIds = nextGroup;
      }
    }
  }

  if (groupStack.length > 0) {
    return { ok: false, reason: 'Unclosed subgraph block', type: 'flowchart' };
  }
  if (nodesMap.size === 0) {
    return { ok: false, reason: 'No flowchart nodes found', type: 'flowchart' };
  }

  return {
    ok: true,
    scene: layoutLayeredGraph('flowchart', direction, [...nodesMap.values()], edges, groups, title),
  };
}

/* -------------------------------------------------------------------------- */
/* Sequence Diagram Parser & Layout                                           */
/* -------------------------------------------------------------------------- */

interface SeqParticipant {
  id: string;
  label: string;
  lines: string[];
  isActor: boolean;
  width: number;
  height: number;
  cx: number;
}

type SeqEvent =
  | {
      kind: 'message';
      from: string;
      to: string;
      label: string;
      style: MermaidArrowStyle;
      markerStart: MermaidMarkerKind;
      markerEnd: MermaidMarkerKind;
      activateTarget?: boolean;
      deactivateSource?: boolean;
    }
  | {
      kind: 'note';
      position: 'left' | 'right' | 'over';
      targets: string[];
      text: string;
    }
  | { kind: 'fragmentStart'; keyword: string; label: string }
  | { kind: 'fragmentDivider'; keyword: string; label: string }
  | { kind: 'fragmentEnd' }
  | { kind: 'activate'; target: string }
  | { kind: 'deactivate'; target: string };

const SEQ_ARROW_DEFS: Array<{
  op: string;
  style: MermaidArrowStyle;
  markerStart: MermaidMarkerKind;
  markerEnd: MermaidMarkerKind;
}> = [
  { op: '<<-->>', style: 'dashed', markerStart: 'arrow', markerEnd: 'arrow' },
  { op: '<<->>', style: 'solid', markerStart: 'arrow', markerEnd: 'arrow' },
  { op: '-->>', style: 'dashed', markerStart: 'none', markerEnd: 'arrow' },
  { op: '->>', style: 'solid', markerStart: 'none', markerEnd: 'arrow' },
  { op: '--))', style: 'dashed', markerStart: 'none', markerEnd: 'openArrow' },
  { op: '-))', style: 'solid', markerStart: 'none', markerEnd: 'openArrow' },
  { op: '--x', style: 'dashed', markerStart: 'none', markerEnd: 'cross' },
  { op: '-x', style: 'solid', markerStart: 'none', markerEnd: 'cross' },
  { op: '-->', style: 'dashed', markerStart: 'none', markerEnd: 'openArrow' },
  { op: '->', style: 'solid', markerStart: 'none', markerEnd: 'openArrow' },
];

function parseSequence(lines: string[], initialTitle?: string): MermaidParseResult {
  let title = initialTitle;
  let autonumber = false;
  let msgCount = 0;

  const partMap = new Map<string, SeqParticipant>();
  const partOrder: string[] = [];
  const events: SeqEvent[] = [];
  let fragmentDepth = 0;

  const ensurePart = (idRaw: string, alias?: string, isActor?: boolean): string | { error: string } => {
    const id = unquote(idRaw.trim());
    if (!id) return { error: 'Empty participant id' };
    const existing = partMap.get(id);
    if (existing) {
      if (alias !== undefined) {
        existing.label = clampLabel(unquote(alias));
        existing.lines = wrapText(existing.label, 18, 3);
        existing.width = Math.max(96, Math.ceil(maxLineWidth(existing.lines, 13) + 28));
        existing.height = existing.isActor ? 62 : Math.max(40, existing.lines.length * 17 + 18);
      }
      if (isActor !== undefined) {
        existing.isActor = isActor;
        if (isActor) existing.height = Math.max(existing.height, 62);
      }
      return id;
    }
    if (partMap.size >= MERMAID_LIMITS.maxNodes) {
      return { error: `Diagram exceeds ${MERMAID_LIMITS.maxNodes} participants` };
    }
    const label = clampLabel(alias !== undefined ? unquote(alias) : id);
    const wrapped = wrapText(label, 18, 3);
    const p: SeqParticipant = {
      id,
      label,
      lines: wrapped,
      isActor: Boolean(isActor),
      width: Math.max(96, Math.ceil(maxLineWidth(wrapped, 13) + 28)),
      height: isActor ? 62 : Math.max(40, wrapped.length * 17 + 18),
      cx: 0,
    };
    partMap.set(id, p);
    partOrder.push(id);
    return id;
  };

  for (let i = 1; i < lines.length; i++) {
    const line = lines[i].replace(/;$/, '').trim();
    if (!line) continue;

    if (/^title\b/i.test(line)) {
      title = clampLabel(line.replace(/^title\s*:?\s*/i, ''));
      continue;
    }
    if (/^autonumber$/i.test(line)) {
      autonumber = true;
      continue;
    }
    if (/^(?:create|destroy)\b/i.test(line)) continue;

    const partMatch = /^(participant|actor)\s+(.+)$/i.exec(line);
    if (partMatch) {
      const isActor = partMatch[1].toLowerCase() === 'actor';
      const body = partMatch[2].trim();
      const asMatch = /^(.+?)\s+as\s+(.+)$/i.exec(body);
      const res = asMatch ? ensurePart(asMatch[1], asMatch[2], isActor) : ensurePart(body, undefined, isActor);
      if (typeof res !== 'string') return { ok: false, reason: res.error, type: 'sequence' };
      continue;
    }

    const actMatch = /^(activate|deactivate)\s+(.+)$/i.exec(line);
    if (actMatch) {
      const res = ensurePart(actMatch[2]);
      if (typeof res !== 'string') return { ok: false, reason: res.error, type: 'sequence' };
      events.push({ kind: actMatch[1].toLowerCase() as 'activate' | 'deactivate', target: res });
      continue;
    }

    const fragStart = /^(alt|opt|loop|par|critical|break)\b\s*(.*)$/i.exec(line);
    if (fragStart) {
      fragmentDepth++;
      if (fragmentDepth > MERMAID_LIMITS.maxDepth) {
        return {
          ok: false,
          reason: `Sequence fragments exceed max nesting depth (${MERMAID_LIMITS.maxDepth})`,
          type: 'sequence',
        };
      }
      events.push({
        kind: 'fragmentStart',
        keyword: fragStart[1].toLowerCase(),
        label: clampLabel(fragStart[2] ?? ''),
      });
      continue;
    }

    const fragDiv = /^(else|and|option)\b\s*(.*)$/i.exec(line);
    if (fragDiv && fragmentDepth > 0) {
      events.push({
        kind: 'fragmentDivider',
        keyword: fragDiv[1].toLowerCase(),
        label: clampLabel(fragDiv[2] ?? ''),
      });
      continue;
    }

    if (/^end$/i.test(line)) {
      if (fragmentDepth <= 0) {
        return { ok: false, reason: 'Unexpected "end" in sequence diagram', type: 'sequence' };
      }
      fragmentDepth--;
      events.push({ kind: 'fragmentEnd' });
      continue;
    }

    const noteMatch = /^Note\s+(left of|right of|over)\s+([^:]+):\s*(.*)$/i.exec(line);
    if (noteMatch) {
      const posRaw = noteMatch[1].toLowerCase();
      const position: 'left' | 'right' | 'over' = posRaw.startsWith('left')
        ? 'left'
        : posRaw.startsWith('right')
          ? 'right'
          : 'over';
      const targetIds = noteMatch[2].split(',').map((s) => s.trim()).filter(Boolean);
      const ensured: string[] = [];
      for (const tid of targetIds) {
        const res = ensurePart(tid);
        if (typeof res !== 'string') return { ok: false, reason: res.error, type: 'sequence' };
        ensured.push(res);
      }
      events.push({
        kind: 'note',
        position,
        targets: ensured,
        text: clampLabel(noteMatch[3]),
      });
      continue;
    }

    // Message line: From <arrow>[+|-] To : Text
    let matchedMsg = false;
    for (const def of SEQ_ARROW_DEFS) {
      const idx = line.indexOf(def.op);
      if (idx <= 0) continue;
      const fromRaw = line.slice(0, idx).trim();
      let rest = line.slice(idx + def.op.length);
      let activateTarget = false;
      let deactivateSource = false;
      if (rest.startsWith('+')) {
        activateTarget = true;
        rest = rest.slice(1);
      } else if (rest.startsWith('-')) {
        deactivateSource = true;
        rest = rest.slice(1);
      }
      const colonIdx = rest.indexOf(':');
      const toRaw = (colonIdx >= 0 ? rest.slice(0, colonIdx) : rest).trim();
      if (!fromRaw || !toRaw) continue;
      const rawMsg = colonIdx >= 0 ? rest.slice(colonIdx + 1).trim() : '';
      const fRes = ensurePart(fromRaw);
      if (typeof fRes !== 'string') return { ok: false, reason: fRes.error, type: 'sequence' };
      const tRes = ensurePart(toRaw);
      if (typeof tRes !== 'string') return { ok: false, reason: tRes.error, type: 'sequence' };
      msgCount++;
      const label = autonumber && rawMsg ? `${msgCount}. ${rawMsg}` : rawMsg;
      events.push({
        kind: 'message',
        from: fRes,
        to: tRes,
        label: clampLabel(label),
        style: def.style,
        markerStart: def.markerStart,
        markerEnd: def.markerEnd,
        activateTarget,
        deactivateSource,
      });
      matchedMsg = true;
      break;
    }
    if (!matchedMsg) {
      return { ok: false, reason: `Unrecognized sequence line: ${line.slice(0, 48)}`, type: 'sequence' };
    }
  }

  if (fragmentDepth > 0) {
    return { ok: false, reason: 'Unclosed sequence fragment', type: 'sequence' };
  }
  if (partOrder.length === 0) {
    return { ok: false, reason: 'No participants found', type: 'sequence' };
  }

  // Compute participant columns with spacing accommodating widest labels.
  const padX = 56;
  const minGap = 158;
  const maxPartH = Math.max(...partOrder.map((id) => partMap.get(id)!.height));
  let curX = padX;
  for (let idx = 0; idx < partOrder.length; idx++) {
    const p = partMap.get(partOrder[idx])!;
    if (idx === 0) {
      p.cx = curX + p.width / 2;
      curX = p.cx;
    } else {
      const prev = partMap.get(partOrder[idx - 1])!;
      const step = Math.max(minGap, prev.width / 2 + p.width / 2 + 44);
      curX += step;
      p.cx = curX;
    }
  }

  const topY = title ? 56 : 28;
  const lifelineTop = topY + maxPartH;
  let cursorY = lifelineTop + 28;

  const edges: MermaidSceneEdge[] = [];
  const notes: MermaidSceneRect[] = [];
  const groups: MermaidSceneRect[] = [];
  const activations: MermaidSceneRect[] = [];

  const actStacks = new Map<string, number[]>();
  const fragStack: Array<{
    id: string;
    headerLabel: string;
    startY: number;
    dividers: Array<{ y: number; label?: string }>;
    touchedX: number[];
    depth: number;
  }> = [];

  const touchX = (x: number) => {
    for (const f of fragStack) f.touchedX.push(x);
  };

  let edgeSeq = 0;
  let noteSeq = 0;
  let groupSeq = 0;
  let actSeq = 0;
  let extraRight = 0;
  let extraLeft = 0;

  for (const ev of events) {
    if (ev.kind === 'activate') {
      const stack = actStacks.get(ev.target) ?? [];
      stack.push(cursorY);
      actStacks.set(ev.target, stack);
      continue;
    }
    if (ev.kind === 'deactivate') {
      const stack = actStacks.get(ev.target);
      if (stack && stack.length > 0) {
        const startY = stack.pop()!;
        const p = partMap.get(ev.target)!;
        const depth = stack.length;
        activations.push({
          id: `act_${++actSeq}`,
          kind: 'activation',
          x: round1(p.cx - 5 + depth * 4),
          y: round1(startY),
          width: 10,
          height: round1(Math.max(18, cursorY - startY)),
          depth,
        });
      }
      continue;
    }
    if (ev.kind === 'fragmentStart') {
      fragStack.push({
        id: `frag_${++groupSeq}`,
        headerLabel: ev.label ? `${ev.keyword} [${ev.label}]` : ev.keyword,
        startY: cursorY,
        dividers: [],
        touchedX: [],
        depth: fragStack.length,
      });
      cursorY += 32;
      continue;
    }
    if (ev.kind === 'fragmentDivider') {
      const top = fragStack[fragStack.length - 1];
      if (top) {
        top.dividers.push({ y: round1(cursorY), label: ev.label ? `[${ev.label}]` : ev.keyword });
        cursorY += 28;
      }
      continue;
    }
    if (ev.kind === 'fragmentEnd') {
      const top = fragStack.pop();
      if (top) {
        const minPartX = partMap.get(partOrder[0])!.cx - partMap.get(partOrder[0])!.width / 2;
        const lastP = partMap.get(partOrder[partOrder.length - 1])!;
        const maxPartX = lastP.cx + lastP.width / 2;
        const pad = Math.max(10, 26 - top.depth * 6);
        const fxMin = top.touchedX.length > 0 ? Math.min(...top.touchedX) - pad : minPartX - 10;
        const fxMax = top.touchedX.length > 0 ? Math.max(...top.touchedX) + pad : maxPartX + 10;
        const tabW = estimateTextWidth(top.headerLabel, 11) + 28;
        const fx = Math.max(18, fxMin);
        const fw = Math.max(tabW + 24, fxMax - fx);
        groups.push({
          id: top.id,
          kind: 'fragment',
          x: round1(fx),
          y: round1(top.startY),
          width: round1(fw),
          height: round1(cursorY - top.startY + 10),
          headerLabel: top.headerLabel,
          dividers: top.dividers,
          depth: top.depth,
        });
        cursorY += 18;
      }
      continue;
    }
    if (ev.kind === 'note') {
      const nLines = wrapText(ev.text, 24, 4);
      const nw = Math.max(92, Math.ceil(maxLineWidth(nLines, 12) + 24));
      const nh = Math.max(30, nLines.length * 16 + 14);
      let nx = 0;
      if (ev.position === 'left') {
        const p = partMap.get(ev.targets[0])!;
        nx = p.cx - nw - 18;
        if (nx < 16) extraLeft = Math.max(extraLeft, 16 - nx);
        touchX(nx);
        touchX(p.cx);
      } else if (ev.position === 'right') {
        const p = partMap.get(ev.targets[0])!;
        nx = p.cx + 18;
        extraRight = Math.max(extraRight, nx + nw + 24);
        touchX(p.cx);
        touchX(nx + nw);
      } else {
        const xs = ev.targets.map((id) => partMap.get(id)!.cx);
        const minX = Math.min(...xs);
        const maxX = Math.max(...xs);
        const spanW = Math.max(nw, maxX - minX + 44);
        nx = (minX + maxX) / 2 - spanW / 2;
        if (nx < 16) extraLeft = Math.max(extraLeft, 16 - nx);
        extraRight = Math.max(extraRight, nx + spanW + 24);
        touchX(nx);
        touchX(nx + spanW);
        notes.push({
          id: `note_${++noteSeq}`,
          kind: 'note',
          x: round1(nx),
          y: round1(cursorY),
          width: round1(spanW),
          height: round1(nh),
          lines: nLines,
        });
        cursorY += nh + 18;
        continue;
      }
      notes.push({
        id: `note_${++noteSeq}`,
        kind: 'note',
        x: round1(nx),
        y: round1(cursorY),
        width: round1(nw),
        height: round1(nh),
        lines: nLines,
      });
      cursorY += nh + 18;
      continue;
    }

    // Message
    const fromP = partMap.get(ev.from)!;
    const toP = partMap.get(ev.to)!;
    const labelLines = ev.label ? wrapText(ev.label, 34, 3) : undefined;
    const extraLabelH = labelLines && labelLines.length > 1 ? (labelLines.length - 1) * 15 : 0;

    if (ev.from === ev.to) {
      const loopW = 46;
      const y1 = cursorY + extraLabelH;
      const y2 = y1 + 30;
      edges.push({
        id: `se_${++edgeSeq}`,
        from: ev.from,
        to: ev.to,
        points: [
          { x: round1(fromP.cx), y: round1(y1) },
          { x: round1(fromP.cx + loopW), y: round1(y1) },
          { x: round1(fromP.cx + loopW), y: round1(y2) },
          { x: round1(fromP.cx), y: round1(y2) },
        ],
        style: ev.style,
        markerStart: ev.markerStart,
        markerEnd: ev.markerEnd,
        label: ev.label,
        labelLines,
        labelX: round1(fromP.cx + loopW + 8),
        labelY: round1((y1 + y2) / 2),
        selfLoop: true,
      });
      touchX(fromP.cx);
      touchX(fromP.cx + loopW + 10);
      extraRight = Math.max(extraRight, fromP.cx + loopW + (labelLines ? maxLineWidth(labelLines, 12) + 28 : 30));
      cursorY = y2 + 24;
    } else {
      const msgY = cursorY + 14 + extraLabelH;
      edges.push({
        id: `se_${++edgeSeq}`,
        from: ev.from,
        to: ev.to,
        points: [
          { x: round1(fromP.cx), y: round1(msgY) },
          { x: round1(toP.cx), y: round1(msgY) },
        ],
        style: ev.style,
        markerStart: ev.markerStart,
        markerEnd: ev.markerEnd,
        label: ev.label,
        labelLines,
        labelX: round1((fromP.cx + toP.cx) / 2),
        labelY: round1(msgY - 10),
      });
      touchX(fromP.cx);
      touchX(toP.cx);
      cursorY = msgY + 32;
    }

    if (ev.activateTarget) {
      const st = actStacks.get(ev.to) ?? [];
      st.push(cursorY - 30);
      actStacks.set(ev.to, st);
    }
    if (ev.deactivateSource) {
      const st = actStacks.get(ev.from);
      if (st && st.length > 0) {
        const startY = st.pop()!;
        const depth = st.length;
        activations.push({
          id: `act_${++actSeq}`,
          kind: 'activation',
          x: round1(fromP.cx - 5 + depth * 4),
          y: round1(startY),
          width: 10,
          height: round1(Math.max(18, cursorY - 26 - startY)),
          depth,
        });
      }
    }
  }

  // Close any un-deactivated activation bars gracefully at end of timeline.
  for (const [id, stack] of actStacks.entries()) {
    const p = partMap.get(id)!;
    while (stack.length > 0) {
      const startY = stack.pop()!;
      activations.push({
        id: `act_${++actSeq}`,
        kind: 'activation',
        x: round1(p.cx - 5 + stack.length * 4),
        y: round1(startY),
        width: 10,
        height: round1(Math.max(18, cursorY - 10 - startY)),
        depth: stack.length,
      });
    }
  }

  const lifelineBottom = cursorY + 12;
  const shiftX = extraLeft > 0 ? extraLeft : 0;

  const nodes: MermaidSceneNode[] = partOrder.map((id) => {
    const p = partMap.get(id)!;
    return {
      id: p.id,
      label: p.label,
      lines: p.lines,
      shape: 'rect',
      x: round1(p.cx - p.width / 2 + shiftX),
      y: round1(topY + (maxPartH - p.height)),
      width: round1(p.width),
      height: round1(p.height),
      accent: p.isActor ? 'actor' : 'default',
      isActor: p.isActor,
      mirrorY: round1(lifelineBottom),
    };
  });

  const lifelines: MermaidSceneLine[] = partOrder.map((id) => {
    const p = partMap.get(id)!;
    const x = round1(p.cx + shiftX);
    return {
      id: `ll_${id}`,
      kind: 'lifeline',
      x1: x,
      y1: round1(lifelineTop),
      x2: x,
      y2: round1(lifelineBottom),
      dashed: true,
    };
  });

  const lastPart = partMap.get(partOrder[partOrder.length - 1])!;
  const width = Math.max(320, round1(Math.max(lastPart.cx + lastPart.width / 2 + padX, extraRight) + shiftX));
  const height = Math.max(180, round1(lifelineBottom + maxPartH + 28));

  const shiftedEdges = shiftX
    ? edges.map((e) => ({
        ...e,
        points: e.points.map((pt) => ({ x: round1(pt.x + shiftX), y: pt.y })),
        labelX: e.labelX !== undefined ? round1(e.labelX + shiftX) : undefined,
      }))
    : edges;
  const shiftedNotes = shiftX ? notes.map((n) => ({ ...n, x: round1(n.x + shiftX) })) : notes;
  const shiftedGroups = shiftX ? groups.map((g) => ({ ...g, x: round1(g.x + shiftX) })) : groups;
  const shiftedActs = shiftX ? activations.map((a) => ({ ...a, x: round1(a.x + shiftX) })) : activations;

  return {
    ok: true,
    scene: {
      type: 'sequence',
      title,
      width,
      height,
      groups: shiftedGroups.sort((a, b) => (a.depth ?? 0) - (b.depth ?? 0)),
      lifelines,
      nodes,
      edges: shiftedEdges,
      notes: shiftedNotes,
      activations: shiftedActs,
      stats: {
        nodeCount: nodes.length,
        edgeCount: shiftedEdges.length,
        groupCount: shiftedGroups.length,
      },
    },
  };
}

/* -------------------------------------------------------------------------- */
/* State Diagram Parser                                                       */
/* -------------------------------------------------------------------------- */

function parseStateDiagram(lines: string[], title?: string): MermaidParseResult {
  let direction: MermaidDirection = 'TD';
  const nodesMap = new Map<string, GraphNodeInput>();
  const edges: GraphEdgeInput[] = [];
  const groups: GraphGroupInput[] = [];
  const usedGroupIds = new Set<string>();
  const scopeStack: string[] = [];
  const aliasLabels = new Map<string, string>();
  const descMap = new Map<string, string[]>();
  let nodeOrder = 0;
  let edgeSeq = 0;

  const scopeKey = () => scopeStack.length > 0 ? scopeStack[scopeStack.length - 1] : '';

  const ensureState = (rawId: string, role: 'start' | 'end' | 'state'): GraphNodeInput | string => {
    const scope = scopeKey();
    const id = rawId === '[*]'
      ? (role === 'start' ? `__start__${scope ? `:${scope}` : ''}` : `__end__${scope ? `:${scope}` : ''}`)
      : unquote(rawId.trim());
    const existing = nodesMap.get(id);
    if (existing) {
      if (!existing.groupId && scope) existing.groupId = scope;
      return existing;
    }
    if (nodesMap.size >= MERMAID_LIMITS.maxNodes) {
      return `Diagram exceeds ${MERMAID_LIMITS.maxNodes} states`;
    }
    if (rawId === '[*]') {
      const endKind: 'start' | 'end' = role === 'start' ? 'start' : 'end';
      const n: GraphNodeInput = {
        id,
        label: endKind === 'start' ? 'Start' : 'End',
        lines: [],
        shape: endKind,
        width: 26,
        height: 26,
        accent: endKind,
        groupId: scope || undefined,
        order: nodeOrder++,
      };
      nodesMap.set(id, n);
      return n;
    }
    const label = clampLabel(aliasLabels.get(id) ?? id);
    const wrapped = wrapText(label, 24, 4);
    const sz = measureFlowNode('state', wrapped);
    const n: GraphNodeInput = {
      id,
      label,
      lines: wrapped,
      shape: 'state',
      width: sz.width,
      height: sz.height,
      accent: 'default',
      groupId: scope || undefined,
      order: nodeOrder++,
    };
    nodesMap.set(id, n);
    return n;
  };

  for (let i = 1; i < lines.length; i++) {
    const line = lines[i].replace(/;$/, '').trim();
    if (!line) continue;
    if (/^(?:classDef|class|style)\b/i.test(line)) continue;

    const dirMatch = /^direction\s+(TD|TB|BT|LR|RL)$/i.exec(line);
    if (dirMatch) {
      direction = dirMatch[1].toUpperCase() as MermaidDirection;
      continue;
    }

    if (line === '}') {
      if (scopeStack.length === 0) {
        return { ok: false, reason: 'Unexpected "}" in state diagram', type: 'state' };
      }
      scopeStack.pop();
      continue;
    }

    // Composite state: state "Label" as id {   OR   state id {
    const compAlias = /^state\s+"([^"]+)"\s+as\s+([A-Za-z0-9_.-]+)\s*\{\s*$/i.exec(line);
    if (compAlias) {
      if (groups.length >= MERMAID_LIMITS.maxGroups) {
        return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxGroups} composite states`, type: 'state' };
      }
      const id = uniqueGroupId(compAlias[2], usedGroupIds);
      groups.push({
        id,
        label: clampLabel(compAlias[1]),
        parentId: scopeKey() || undefined,
        kind: 'composite',
        depth: scopeStack.length,
      });
      scopeStack.push(id);
      continue;
    }
    const compPlain = /^state\s+([A-Za-z0-9_.-]+)\s*\{\s*$/i.exec(line);
    if (compPlain) {
      if (groups.length >= MERMAID_LIMITS.maxGroups) {
        return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxGroups} composite states`, type: 'state' };
      }
      const rawId = compPlain[1];
      const id = uniqueGroupId(rawId, usedGroupIds);
      groups.push({
        id,
        label: clampLabel(aliasLabels.get(rawId) ?? rawId),
        parentId: scopeKey() || undefined,
        kind: 'composite',
        depth: scopeStack.length,
      });
      scopeStack.push(id);
      continue;
    }

    // Alias declaration: state "Display" as id
    const stateAlias = /^state\s+"([^"]+)"\s+as\s+([A-Za-z0-9_.-]+)\s*$/i.exec(line);
    if (stateAlias) {
      const label = clampLabel(stateAlias[1]);
      const id = stateAlias[2];
      aliasLabels.set(id, label);
      const n = ensureState(id, 'state');
      if (typeof n === 'string') return { ok: false, reason: n, type: 'state' };
      n.label = label;
      n.lines = wrapText(label, 24, 4);
      const sz = measureFlowNode('state', n.lines);
      n.width = sz.width;
      n.height = sz.height;
      continue;
    }

    if (/^note\s+(?:left|right)\s+of\b/i.test(line)) continue;

    // Transition: s1 --> s2 : label
    const transMatch = /^(\[\*\]|[A-Za-z0-9_.-]+|"[^"]+")\s*(?:-->|->)\s*(\[\*\]|[A-Za-z0-9_.-]+|"[^"]+")(?:\s*:\s*(.*))?$/.exec(line);
    if (transMatch) {
      const s = ensureState(transMatch[1], 'start');
      if (typeof s === 'string') return { ok: false, reason: s, type: 'state' };
      const t = ensureState(transMatch[2], 'end');
      if (typeof t === 'string') return { ok: false, reason: t, type: 'state' };
      if (edges.length >= MERMAID_LIMITS.maxEdges) {
        return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxEdges} transitions`, type: 'state' };
      }
      edges.push({
        id: `st_${++edgeSeq}`,
        from: s.id,
        to: t.id,
        style: 'solid',
        markerStart: 'none',
        markerEnd: 'arrow',
        label: transMatch[3] ? clampLabel(transMatch[3]) : undefined,
      });
      continue;
    }

    // Description: stateId : description
    const descMatch = /^([A-Za-z0-9_.-]+)\s*:\s*(.+)$/.exec(line);
    if (descMatch) {
      const id = descMatch[1];
      const n = ensureState(id, 'state');
      if (typeof n === 'string') return { ok: false, reason: n, type: 'state' };
      const existing = descMap.get(id) ?? [];
      existing.push(clampLabel(descMatch[2]));
      descMap.set(id, existing);
      const baseTitle = aliasLabels.get(id) ?? id;
      n.lines = wrapText([baseTitle, ...existing].join('\n'), 26, 5);
      const sz = measureFlowNode('state', n.lines);
      n.width = sz.width;
      n.height = sz.height;
      continue;
    }

    return { ok: false, reason: `Unrecognized state line: ${line.slice(0, 48)}`, type: 'state' };
  }

  if (scopeStack.length > 0) {
    return { ok: false, reason: 'Unclosed composite state', type: 'state' };
  }
  if (nodesMap.size === 0) {
    return { ok: false, reason: 'No states found', type: 'state' };
  }

  return {
    ok: true,
    scene: layoutLayeredGraph('state', direction, [...nodesMap.values()], edges, groups, title),
  };
}

/* -------------------------------------------------------------------------- */
/* Class Diagram Parser                                                       */
/* -------------------------------------------------------------------------- */

const CLASS_REL_OPS: Array<{
  op: string;
  style: MermaidArrowStyle;
  markerStart: MermaidMarkerKind;
  markerEnd: MermaidMarkerKind;
}> = [
  { op: '<|--', style: 'solid', markerStart: 'inherit', markerEnd: 'none' },
  { op: '--|>', style: 'solid', markerStart: 'none', markerEnd: 'inherit' },
  { op: '<|..', style: 'dashed', markerStart: 'inherit', markerEnd: 'none' },
  { op: '..|>', style: 'dashed', markerStart: 'none', markerEnd: 'inherit' },
  { op: '*--', style: 'solid', markerStart: 'composition', markerEnd: 'none' },
  { op: '--*', style: 'solid', markerStart: 'none', markerEnd: 'composition' },
  { op: 'o--', style: 'solid', markerStart: 'aggregation', markerEnd: 'none' },
  { op: '--o', style: 'solid', markerStart: 'none', markerEnd: 'aggregation' },
  { op: '<-->', style: 'solid', markerStart: 'arrow', markerEnd: 'arrow' },
  { op: '-->', style: 'solid', markerStart: 'none', markerEnd: 'arrow' },
  { op: '<--', style: 'solid', markerStart: 'arrow', markerEnd: 'none' },
  { op: '<..>', style: 'dashed', markerStart: 'openArrow', markerEnd: 'openArrow' },
  { op: '..>', style: 'dashed', markerStart: 'none', markerEnd: 'openArrow' },
  { op: '<..', style: 'dashed', markerStart: 'openArrow', markerEnd: 'none' },
  { op: '--', style: 'solid', markerStart: 'none', markerEnd: 'none' },
  { op: '..', style: 'dashed', markerStart: 'none', markerEnd: 'none' },
];

function measureClassNode(name: string, stereo: string | undefined, fields: string[], methods: string[]): { width: number; height: number } {
  const nameW = estimateTextWidth(name, 13) + 28;
  const stereoW = stereo ? estimateTextWidth(`«${stereo}»`, 11) + 28 : 0;
  const membersW = Math.max(
    fields.length > 0 ? maxLineWidth(fields, 12) + 26 : 0,
    methods.length > 0 ? maxLineWidth(methods, 12) + 26 : 0,
  );
  const width = Math.max(116, Math.ceil(Math.max(nameW, stereoW, membersW)));
  const headerH = stereo ? 44 : 30;
  const fieldH = fields.length > 0 ? fields.length * 17 + 12 : 12;
  const methodH = methods.length > 0 ? methods.length * 17 + 12 : 12;
  return { width, height: headerH + fieldH + methodH };
}

function parseClassDiagram(lines: string[], title?: string): MermaidParseResult {
  let direction: MermaidDirection = 'TD';
  const classes = new Map<string, GraphNodeInput>();
  const edges: GraphEdgeInput[] = [];
  let nodeOrder = 0;
  let edgeSeq = 0;
  let activeClass: GraphNodeInput | null = null;

  const ensureClass = (nameRaw: string): GraphNodeInput | string => {
    const id = unquote(nameRaw.trim());
    const existing = classes.get(id);
    if (existing) return existing;
    if (classes.size >= MERMAID_LIMITS.maxNodes) {
      return `Diagram exceeds ${MERMAID_LIMITS.maxNodes} classes`;
    }
    const sz = measureClassNode(id, undefined, [], []);
    const node: GraphNodeInput = {
      id,
      label: id,
      lines: [id],
      shape: 'class',
      width: sz.width,
      height: sz.height,
      fields: [],
      methods: [],
      order: nodeOrder++,
    };
    classes.set(id, node);
    return node;
  };

  const refreshSize = (node: GraphNodeInput) => {
    const sz = measureClassNode(node.label, node.classStereotype, node.fields ?? [], node.methods ?? []);
    node.width = sz.width;
    node.height = sz.height;
  };

  const addMember = (node: GraphNodeInput, raw: string): string | null => {
    const m = raw.trim();
    if (!m) return null;
    const stereoMatch = /^<<([^>]+)>>$/.exec(m);
    if (stereoMatch) {
      node.classStereotype = clampLabel(stereoMatch[1]);
    } else {
      const memberCount = (node.fields?.length ?? 0) + (node.methods?.length ?? 0);
      if (memberCount >= MERMAID_LIMITS.maxMembersPerBox) {
        return `Class "${node.id}" exceeds ${MERMAID_LIMITS.maxMembersPerBox} members`;
      }
      if (m.includes('(') && m.includes(')')) {
        node.methods = [...(node.methods ?? []), clampLabel(m)];
      } else {
        node.fields = [...(node.fields ?? []), clampLabel(m)];
      }
    }
    refreshSize(node);
    return null;
  };

  for (let i = 1; i < lines.length; i++) {
    const line = lines[i].replace(/;$/, '').trim();
    if (!line) continue;

    if (activeClass) {
      if (line === '}') {
        activeClass = null;
        continue;
      }
      const err = addMember(activeClass, line);
      if (err) return { ok: false, reason: err, type: 'class' };
      continue;
    }

    const dirMatch = /^direction\s+(TD|TB|BT|LR|RL)$/i.exec(line);
    if (dirMatch) {
      direction = dirMatch[1].toUpperCase() as MermaidDirection;
      continue;
    }

    const classBlockMatch = /^class\s+([A-Za-z0-9_.-]+)(?:\s*<<([^>]+)>>)?\s*(\{)?\s*(\})?$/i.exec(line);
    if (classBlockMatch) {
      const node = ensureClass(classBlockMatch[1]);
      if (typeof node === 'string') return { ok: false, reason: node, type: 'class' };
      if (classBlockMatch[2]) {
        node.classStereotype = clampLabel(classBlockMatch[2]);
        refreshSize(node);
      }
      if (classBlockMatch[3] && !classBlockMatch[4]) {
        activeClass = node;
      }
      continue;
    }

    // Inline member: ClassName : +method()
    const memberMatch = /^([A-Za-z0-9_.-]+)\s*:\s*(.+)$/.exec(line);
    if (memberMatch && !CLASS_REL_OPS.some((o) => memberMatch[1].includes(o.op) || memberMatch[0].includes(` ${o.op} `))) {
      // Ensure not a relationship line with trailing label.
      const beforeColon = line.slice(0, line.indexOf(':'));
      const isRel = CLASS_REL_OPS.some((o) => beforeColon.includes(o.op));
      if (!isRel) {
        const node = ensureClass(memberMatch[1]);
        if (typeof node === 'string') return { ok: false, reason: node, type: 'class' };
        const err = addMember(node, memberMatch[2]);
        if (err) return { ok: false, reason: err, type: 'class' };
        continue;
      }
    }

    // Relationship line: A "1" *-- "*" B : contains
    let matched = false;
    const colonIdx = line.indexOf(':');
    const relHead = (colonIdx >= 0 ? line.slice(0, colonIdx) : line).trim();
    const relLabel = colonIdx >= 0 ? clampLabel(line.slice(colonIdx + 1)) : undefined;

    for (const def of CLASS_REL_OPS) {
      const opIdx = relHead.indexOf(def.op);
      if (opIdx <= 0) continue;
      const leftPart = relHead.slice(0, opIdx).trim();
      const rightPart = relHead.slice(opIdx + def.op.length).trim();
      const leftMatch = /^([A-Za-z0-9_.-]+)(?:\s+"([^"]*)")?$/.exec(leftPart);
      const rightMatch = /^(?:"([^"]*)"\s+)?([A-Za-z0-9_.-]+)$/.exec(rightPart);
      if (!leftMatch || !rightMatch) continue;
      const a = ensureClass(leftMatch[1]);
      if (typeof a === 'string') return { ok: false, reason: a, type: 'class' };
      const b = ensureClass(rightMatch[2]);
      if (typeof b === 'string') return { ok: false, reason: b, type: 'class' };
      if (edges.length >= MERMAID_LIMITS.maxEdges) {
        return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxEdges} class relations`, type: 'class' };
      }
      edges.push({
        id: `cl_${++edgeSeq}`,
        from: a.id,
        to: b.id,
        style: def.style,
        markerStart: def.markerStart,
        markerEnd: def.markerEnd,
        label: relLabel,
        startLabel: leftMatch[2],
        endLabel: rightMatch[1],
      });
      matched = true;
      break;
    }

    if (!matched) {
      return { ok: false, reason: `Unrecognized class line: ${line.slice(0, 48)}`, type: 'class' };
    }
  }

  if (activeClass) {
    return { ok: false, reason: 'Unclosed class block', type: 'class' };
  }
  if (classes.size === 0) {
    return { ok: false, reason: 'No classes found', type: 'class' };
  }

  return {
    ok: true,
    scene: layoutLayeredGraph('class', direction, [...classes.values()], edges, [], title),
  };
}

/* -------------------------------------------------------------------------- */
/* ER Diagram Parser                                                          */
/* -------------------------------------------------------------------------- */

function parseErCardinality(token: string): MermaidMarkerKind {
  const t = token.trim();
  if (t.includes('o') && (t.includes('{') || t.includes('}'))) return 'erZeroMany';
  if (t.includes('|') && (t.includes('{') || t.includes('}'))) return 'erOneMany';
  if (t.includes('o') && t.includes('|')) return 'erZeroOne';
  if (t.includes('{') || t.includes('}')) return 'erMany';
  return 'erOne';
}

function measureErNode(name: string, attrs: MermaidErAttribute[]): { width: number; height: number } {
  let maxRowW = estimateTextWidth(name, 13) + 32;
  for (const attr of attrs) {
    const rowText = [attr.type, attr.name, attr.key ?? ''].filter(Boolean).join('  ');
    maxRowW = Math.max(maxRowW, estimateTextWidth(rowText, 11.5) + 32);
  }
  const width = Math.max(126, Math.ceil(maxRowW));
  const headerH = 30;
  const rowsH = attrs.length > 0 ? attrs.length * 19 + 10 : 12;
  return { width, height: headerH + rowsH };
}

function parseErDiagram(lines: string[], title?: string): MermaidParseResult {
  const entities = new Map<string, GraphNodeInput>();
  const edges: GraphEdgeInput[] = [];
  let nodeOrder = 0;
  let edgeSeq = 0;
  let activeEntity: GraphNodeInput | null = null;

  const ensureEntity = (raw: string): GraphNodeInput | string => {
    const id = unquote(raw.trim());
    const existing = entities.get(id);
    if (existing) return existing;
    if (entities.size >= MERMAID_LIMITS.maxNodes) {
      return `Diagram exceeds ${MERMAID_LIMITS.maxNodes} entities`;
    }
    const sz = measureErNode(id, []);
    const node: GraphNodeInput = {
      id,
      label: id,
      lines: [id],
      shape: 'entity',
      width: sz.width,
      height: sz.height,
      erAttributes: [],
      order: nodeOrder++,
    };
    entities.set(id, node);
    return node;
  };

  for (let i = 1; i < lines.length; i++) {
    const line = lines[i].replace(/;$/, '').trim();
    if (!line) continue;

    if (activeEntity) {
      if (line === '}') {
        activeEntity = null;
        continue;
      }
      const attrMatch = /^([A-Za-z0-9_[\]()-]+)\s+([A-Za-z0-9_-]+)(?:\s+(PK|FK|UK(?:,\s*(?:PK|FK|UK))*))?(?:\s+"([^"]*)")?$/i.exec(line);
      if (attrMatch) {
        if ((activeEntity.erAttributes?.length ?? 0) >= MERMAID_LIMITS.maxMembersPerBox) {
          return {
            ok: false,
            reason: `Entity "${activeEntity.id}" exceeds ${MERMAID_LIMITS.maxMembersPerBox} attributes`,
            type: 'er',
          };
        }
        const attr: MermaidErAttribute = {
          type: clampLabel(attrMatch[1]),
          name: clampLabel(attrMatch[2]),
          key: attrMatch[3]?.toUpperCase(),
          comment: attrMatch[4] ? clampLabel(attrMatch[4]) : undefined,
        };
        activeEntity.erAttributes = [...(activeEntity.erAttributes ?? []), attr];
        const sz = measureErNode(activeEntity.label, activeEntity.erAttributes);
        activeEntity.width = sz.width;
        activeEntity.height = sz.height;
      }
      continue;
    }

    const entityBlock = /^([A-Za-z0-9_-]+|"[^"]+")\s*\{\s*(\})?$/.exec(line);
    if (entityBlock) {
      const node = ensureEntity(entityBlock[1]);
      if (typeof node === 'string') return { ok: false, reason: node, type: 'er' };
      if (!entityBlock[2]) activeEntity = node;
      continue;
    }

    // Relationship: ENTITY1 ||--o{ ENTITY2 : "places"
    const relMatch = /^([A-Za-z0-9_-]+|"[^"]+")\s+([|o}{]{1,2})(--|\.\.)([|o}{]{1,2})\s+([A-Za-z0-9_-]+|"[^"]+")(?:\s*:\s*(.+))?$/.exec(line);
    if (relMatch) {
      const a = ensureEntity(relMatch[1]);
      if (typeof a === 'string') return { ok: false, reason: a, type: 'er' };
      const b = ensureEntity(relMatch[5]);
      if (typeof b === 'string') return { ok: false, reason: b, type: 'er' };
      if (edges.length >= MERMAID_LIMITS.maxEdges) {
        return { ok: false, reason: `Diagram exceeds ${MERMAID_LIMITS.maxEdges} relationships`, type: 'er' };
      }
      edges.push({
        id: `er_${++edgeSeq}`,
        from: a.id,
        to: b.id,
        style: relMatch[3] === '..' ? 'dashed' : 'solid',
        markerStart: parseErCardinality(relMatch[2]),
        markerEnd: parseErCardinality(relMatch[4]),
        label: relMatch[6] ? clampLabel(unquote(relMatch[6])) : undefined,
      });
      continue;
    }

    // Standalone entity line
    if (/^[A-Za-z0-9_-]+$/.test(line)) {
      const node = ensureEntity(line);
      if (typeof node === 'string') return { ok: false, reason: node, type: 'er' };
      continue;
    }

    return { ok: false, reason: `Unrecognized ER line: ${line.slice(0, 48)}`, type: 'er' };
  }

  if (activeEntity) {
    return { ok: false, reason: 'Unclosed entity block', type: 'er' };
  }
  if (entities.size === 0) {
    return { ok: false, reason: 'No entities found', type: 'er' };
  }

  return {
    ok: true,
    scene: layoutLayeredGraph('er', 'LR', [...entities.values()], edges, [], title),
  };
}

/* -------------------------------------------------------------------------- */
/* Public Entrypoint                                                          */
/* -------------------------------------------------------------------------- */

export function parseMermaid(source: string): MermaidParseResult {
  if (typeof source !== 'string') {
    return { ok: false, reason: 'Diagram source must be text' };
  }
  const pre = preprocessLines(source);
  if (!pre.ok) return pre;

  const first = pre.lines[0];
  if (FLOWCHART_HEADER_RE.test(first)) return parseFlowchart(pre.lines, pre.title);
  if (SEQUENCE_HEADER_RE.test(first)) return parseSequence(pre.lines, pre.title);
  if (STATE_HEADER_RE.test(first)) return parseStateDiagram(pre.lines, pre.title);
  if (CLASS_HEADER_RE.test(first)) return parseClassDiagram(pre.lines, pre.title);
  if (ER_HEADER_RE.test(first)) return parseErDiagram(pre.lines, pre.title);

  return { ok: false, reason: `Unsupported diagram header: ${first.slice(0, 48)}` };
}
