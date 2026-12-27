import {
  memo,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
} from 'react';
import { createPortal } from 'react-dom';
import { Check, Code2, Copy, Download, Maximize2, Minus, Plus, Workflow, X } from 'lucide-react';
import type { Dict } from '../i18n/strings';
import { renderHighlightedText, splitHighlightSegments } from '../lib/highlightMatches';
import {
  mermaidTypeBadge,
  parseMermaid,
  type MermaidMarkerKind,
  type MermaidPoint,
  type MermaidScene,
  type MermaidSceneEdge,
  type MermaidSceneNode,
  type MermaidSceneRect,
} from '../lib/mermaidParser';
import { roleColorVar, tokenizeCode } from '../lib/syntax';

export interface MermaidDiagramProps {
  code: string;
  t: Dict;
  searchQuery?: string;
  searchActive?: boolean;
}

interface MermaidLabels {
  diagram: string;
  source: string;
  copy: string;
  copied: string;
  downloadSvg: string;
  expand: string;
  close: string;
  zoomIn: string;
  zoomOut: string;
  resetZoom: string;
  fit: string;
  fallbackNote: string;
}

function getMermaidLabels(t: Dict): MermaidLabels {
  const isVi = t.copied === 'Đã chép';
  if (isVi) {
    return {
      diagram: 'Sơ đồ',
      source: 'Mã nguồn',
      copy: t.copy || 'Sao chép',
      copied: t.copied || 'Đã chép',
      downloadSvg: 'Tải SVG',
      expand: 'Phóng to sơ đồ',
      close: t.close || 'Đóng',
      zoomIn: 'Phóng to',
      zoomOut: 'Thu nhỏ',
      resetZoom: '100%',
      fit: 'Vừa khung',
      fallbackNote: 'Đang hiển thị mã nguồn',
    };
  }
  return {
    diagram: 'Diagram',
    source: 'Source',
    copy: t.copy || 'Copy',
    copied: t.copied || 'Copied',
    downloadSvg: 'Download SVG',
    expand: 'Expand diagram',
    close: t.close || 'Close',
    zoomIn: 'Zoom in',
    zoomOut: 'Zoom out',
    resetZoom: '100%',
    fit: 'Fit',
    fallbackNote: 'Showing source',
  };
}

const FONT_SANS = 'var(--mx-font-sans, Roboto, system-ui, sans-serif)';
const FONT_MONO = 'var(--mx-font-mono, "JetBrains Mono", ui-monospace, monospace)';

const MIN_ZOOM = 0.25;
const MAX_ZOOM = 4;

const CARD_STYLE: CSSProperties = {
  margin: '12px 0',
  background: 'var(--mx-glass-card-bg, var(--mx-mantle))',
  border: '1px solid var(--mx-glass-border, var(--mx-hairline))',
  borderRadius: 'var(--mx-r-md, 14px)',
  overflow: 'hidden',
  boxShadow: 'var(--mx-glass-shadow-xs, none)',
};

const HEAD_STYLE: CSSProperties = {
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'space-between',
  gap: 8,
  flexWrap: 'wrap',
  padding: '6px 10px',
  background: 'var(--mx-glass-chrome-bg, var(--mx-crust))',
  borderBottom: '1px solid var(--mx-glass-border, var(--mx-hairline))',
  fontSize: 11,
  color: 'var(--mx-subtext)',
};

const HEAD_LEFT_STYLE: CSSProperties = {
  display: 'flex',
  alignItems: 'center',
  gap: 8,
  minWidth: 0,
};

const BADGE_STYLE: CSSProperties = {
  display: 'inline-flex',
  alignItems: 'center',
  gap: 5,
  padding: '2px 8px',
  borderRadius: 999,
  background: 'var(--mx-surface)',
  border: '1px solid var(--mx-hairline)',
  color: 'var(--mx-text)',
  fontSize: 11,
  fontWeight: 600,
  letterSpacing: '0.01em',
};

const HEAD_ACTIONS_STYLE: CSSProperties = {
  display: 'flex',
  alignItems: 'center',
  gap: 4,
};

const SEGMENT_WRAP_STYLE: CSSProperties = {
  display: 'inline-flex',
  alignItems: 'center',
  padding: 2,
  borderRadius: 999,
  background: 'var(--mx-control-track, var(--mx-base))',
  border: '1px solid var(--mx-hairline)',
  gap: 2,
};

const ICON_BTN_STYLE: CSSProperties = {
  width: 26,
  height: 26,
  minWidth: 26,
  minHeight: 26,
  padding: 0,
  display: 'inline-flex',
  alignItems: 'center',
  justifyContent: 'center',
  borderRadius: 999,
  border: '1px solid transparent',
  background: 'transparent',
  color: 'var(--mx-subtext)',
  cursor: 'pointer',
};

const CANVAS_STYLE: CSSProperties = {
  padding: '14px 12px',
  overflowX: 'auto',
  display: 'flex',
  justifyContent: 'center',
  alignItems: 'center',
  background: 'var(--mx-base)',
};

const PRE_STYLE: CSSProperties = {
  margin: 0,
  padding: '12px 14px',
  overflowX: 'auto',
  fontFamily: FONT_MONO,
  fontSize: 'var(--mx-mono-size, 13px)',
  lineHeight: 1.58,
  color: 'var(--mx-text)',
  background: 'var(--mx-base)',
};

const MODAL_BACKDROP_STYLE: CSSProperties = {
  position: 'fixed',
  inset: 0,
  zIndex: 1200,
  background: 'var(--mx-glass-backdrop-scrim, rgba(17, 17, 27, 0.72))',
  backdropFilter: 'var(--mx-glass-blur-scrim, blur(8px))',
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  padding: 20,
};

const MODAL_SHELL_STYLE: CSSProperties = {
  width: 'min(94vw, 1280px)',
  height: 'min(88vh, 860px)',
  background: 'var(--mx-glass-modal-bg, var(--mx-mantle))',
  border: '1px solid var(--mx-glass-border, var(--mx-hairline))',
  borderRadius: 'var(--mx-r-dialog, 20px)',
  display: 'flex',
  flexDirection: 'column',
  overflow: 'hidden',
  boxShadow: 'var(--mx-glass-shadow, 0 24px 64px rgba(0, 0, 0, 0.45))',
};

const MODAL_VIEWPORT_STYLE: CSSProperties = {
  flex: 1,
  position: 'relative',
  overflow: 'hidden',
  background: 'var(--mx-base)',
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  touchAction: 'none',
  userSelect: 'none',
};

const PILL_BTN_STYLE: CSSProperties = {
  display: 'inline-flex',
  alignItems: 'center',
  justifyContent: 'center',
  gap: 4,
  height: 26,
  padding: '0 9px',
  borderRadius: 999,
  border: '1px solid var(--mx-hairline)',
  background: 'var(--mx-surface)',
  color: 'var(--mx-text)',
  fontSize: 11,
  fontWeight: 500,
  cursor: 'pointer',
};

function sanitizeSvgId(raw: string): string {
  return `mxm-${raw.replace(/[^a-zA-Z0-9_-]/g, '')}`;
}

function markerId(prefix: string, kind: MermaidMarkerKind, pos: 'start' | 'end'): string | undefined {
  if (kind === 'none') return undefined;
  return `${prefix}-${kind}-${pos}`;
}

function markerUrl(prefix: string, kind: MermaidMarkerKind, pos: 'start' | 'end'): string | undefined {
  const id = markerId(prefix, kind, pos);
  return id ? `url(#${id})` : undefined;
}

function clampZoom(z: number): number {
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, Math.round(z * 100) / 100));
}

function buildPolylinePath(points: MermaidPoint[], rounded: boolean): string {
  if (points.length === 0) return '';
  if (points.length === 1) return `M ${points[0].x} ${points[0].y}`;
  if (!rounded || points.length === 2) {
    return points.map((p, idx) => `${idx === 0 ? 'M' : 'L'} ${p.x} ${p.y}`).join(' ');
  }
  const radius = 8;
  let d = `M ${points[0].x} ${points[0].y}`;
  for (let i = 1; i < points.length - 1; i++) {
    const prev = points[i - 1];
    const curr = points[i];
    const next = points[i + 1];
    const v1x = curr.x - prev.x;
    const v1y = curr.y - prev.y;
    const v2x = next.x - curr.x;
    const v2y = next.y - curr.y;
    const len1 = Math.hypot(v1x, v1y);
    const len2 = Math.hypot(v2x, v2y);
    const r = Math.min(radius, len1 / 2, len2 / 2);
    if (r < 1) {
      d += ` L ${curr.x} ${curr.y}`;
      continue;
    }
    const sx = curr.x - (v1x / len1) * r;
    const sy = curr.y - (v1y / len1) * r;
    const ex = curr.x + (v2x / len2) * r;
    const ey = curr.y + (v2y / len2) * r;
    d += ` L ${sx} ${sy} Q ${curr.x} ${curr.y} ${ex} ${ey}`;
  }
  const last = points[points.length - 1];
  d += ` L ${last.x} ${last.y}`;
  return d;
}

const MX_CSS_VAR_RE = /var\(\s*(--mx-[a-zA-Z0-9_-]+)/g;

function buildResolvedThemeStyle(svgMarkup: string): SVGStyleElement | null {
  if (typeof document === 'undefined' || typeof window === 'undefined' || typeof window.getComputedStyle !== 'function') {
    return null;
  }
  const referenced = new Set<string>();
  MX_CSS_VAR_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = MX_CSS_VAR_RE.exec(svgMarkup)) !== null) {
    referenced.add(match[1]);
  }
  if (referenced.size === 0) return null;

  const computed = window.getComputedStyle(document.documentElement);
  const declarations: string[] = [];
  for (const varName of [...referenced].sort()) {
    const value = computed.getPropertyValue(varName).trim();
    if (!value) continue;
    declarations.push(`${varName}: ${value};`);
  }
  if (declarations.length === 0) return null;

  const styleEl = document.createElementNS('http://www.w3.org/2000/svg', 'style');
  styleEl.textContent = `:root { ${declarations.join(' ')} }`;
  return styleEl;
}

function serializeCleanSvg(svgEl: SVGSVGElement): string {
  const clone = svgEl.cloneNode(true) as SVGSVGElement;
  if (!clone.getAttribute('xmlns')) {
    clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
  }
  if (!clone.getAttribute('xmlns:xlink')) {
    clone.setAttribute('xmlns:xlink', 'http://www.w3.org/1999/xlink');
  }
  const serializer = new XMLSerializer();
  const initial = serializer.serializeToString(clone);
  const themeStyle = buildResolvedThemeStyle(initial);
  if (themeStyle) {
    clone.insertBefore(themeStyle, clone.firstChild);
  }
  const raw = themeStyle ? serializer.serializeToString(clone) : initial;
  return raw.startsWith('<?xml') ? raw : `<?xml version="1.0" encoding="UTF-8"?>\n${raw}`;
}

function triggerSvgDownload(svgEl: SVGSVGElement | null, typeLabel: string): void {
  if (!svgEl || typeof URL === 'undefined' || typeof URL.createObjectURL !== 'function') return;
  const serialized = serializeCleanSvg(svgEl);
  const blob = new Blob([serialized], { type: 'image/svg+xml;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `modex-${typeLabel.toLowerCase()}-diagram.svg`;
  a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  window.setTimeout(() => {
    if (typeof URL.revokeObjectURL === 'function') URL.revokeObjectURL(url);
  }, 1000);
}

function HighlightedSvgText({
  text,
  query,
  active,
}: {
  text: string;
  query?: string;
  active?: boolean;
}) {
  const needle = query?.trim() ?? '';
  if (!needle) return <>{text}</>;
  const segments = splitHighlightSegments(text, needle);
  if (segments.length === 1 && !segments[0].match) return <>{text}</>;
  const hlFill = active ? 'var(--mx-warning, var(--mx-accent))' : 'var(--mx-accent)';
  return (
    <>
      {segments.map((seg, i) =>
        seg.match ? (
          <tspan key={i} fill={hlFill} fontWeight={700} textDecoration="underline">
            {seg.text}
          </tspan>
        ) : (
          <tspan key={i}>{seg.text}</tspan>
        ),
      )}
    </>
  );
}

function MarkerDefs({ prefix }: { prefix: string }) {
  const stroke = 'var(--mx-subtext)';
  const accent = 'var(--mx-accent)';
  const bg = 'var(--mx-surface)';
  return (
    <defs>
      <marker id={markerId(prefix, 'arrow', 'end')} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto">
        <path d="M 1 1.5 L 9 5 L 1 8.5 z" fill={stroke} />
      </marker>
      <marker id={markerId(prefix, 'arrow', 'start')} viewBox="0 0 10 10" refX="1" refY="5" markerWidth="7" markerHeight="7" orient="auto">
        <path d="M 9 1.5 L 1 5 L 9 8.5 z" fill={stroke} />
      </marker>
      <marker id={markerId(prefix, 'openArrow', 'end')} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" orient="auto">
        <path d="M 1.5 1.5 L 8.5 5 L 1.5 8.5" fill="none" stroke={stroke} strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
      </marker>
      <marker id={markerId(prefix, 'openArrow', 'start')} viewBox="0 0 10 10" refX="1" refY="5" markerWidth="8" markerHeight="8" orient="auto">
        <path d="M 8.5 1.5 L 1.5 5 L 8.5 8.5" fill="none" stroke={stroke} strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
      </marker>
      <marker id={markerId(prefix, 'cross', 'end')} viewBox="0 0 10 10" refX="5" refY="5" markerWidth="8" markerHeight="8" orient="auto">
        <path d="M 2 2 L 8 8 M 8 2 L 2 8" fill="none" stroke="var(--mx-danger, var(--mx-plan))" strokeWidth="1.6" strokeLinecap="round" />
      </marker>
      <marker id={markerId(prefix, 'cross', 'start')} viewBox="0 0 10 10" refX="5" refY="5" markerWidth="8" markerHeight="8" orient="auto">
        <path d="M 2 2 L 8 8 M 8 2 L 2 8" fill="none" stroke="var(--mx-danger, var(--mx-plan))" strokeWidth="1.6" strokeLinecap="round" />
      </marker>
      <marker id={markerId(prefix, 'circle', 'end')} viewBox="0 0 10 10" refX="5" refY="5" markerWidth="7" markerHeight="7" orient="auto">
        <circle cx="5" cy="5" r="3" fill={bg} stroke={stroke} strokeWidth="1.5" />
      </marker>
      <marker id={markerId(prefix, 'circle', 'start')} viewBox="0 0 10 10" refX="5" refY="5" markerWidth="7" markerHeight="7" orient="auto">
        <circle cx="5" cy="5" r="3" fill={bg} stroke={stroke} strokeWidth="1.5" />
      </marker>
      <marker id={markerId(prefix, 'inherit', 'end')} viewBox="0 0 12 12" refX="11" refY="6" markerWidth="10" markerHeight="10" orient="auto">
        <path d="M 1 1.5 L 11 6 L 1 10.5 z" fill={bg} stroke={accent} strokeWidth="1.4" strokeLinejoin="round" />
      </marker>
      <marker id={markerId(prefix, 'inherit', 'start')} viewBox="0 0 12 12" refX="1" refY="6" markerWidth="10" markerHeight="10" orient="auto">
        <path d="M 11 1.5 L 1 6 L 11 10.5 z" fill={bg} stroke={accent} strokeWidth="1.4" strokeLinejoin="round" />
      </marker>
      <marker id={markerId(prefix, 'composition', 'end')} viewBox="0 0 14 10" refX="13" refY="5" markerWidth="12" markerHeight="8" orient="auto">
        <path d="M 1 5 L 7 1 L 13 5 L 7 9 z" fill={accent} stroke={accent} strokeWidth="1" />
      </marker>
      <marker id={markerId(prefix, 'composition', 'start')} viewBox="0 0 14 10" refX="1" refY="5" markerWidth="12" markerHeight="8" orient="auto">
        <path d="M 1 5 L 7 1 L 13 5 L 7 9 z" fill={accent} stroke={accent} strokeWidth="1" />
      </marker>
      <marker id={markerId(prefix, 'aggregation', 'end')} viewBox="0 0 14 10" refX="13" refY="5" markerWidth="12" markerHeight="8" orient="auto">
        <path d="M 1 5 L 7 1 L 13 5 L 7 9 z" fill={bg} stroke={accent} strokeWidth="1.3" />
      </marker>
      <marker id={markerId(prefix, 'aggregation', 'start')} viewBox="0 0 14 10" refX="1" refY="5" markerWidth="12" markerHeight="8" orient="auto">
        <path d="M 1 5 L 7 1 L 13 5 L 7 9 z" fill={bg} stroke={accent} strokeWidth="1.3" />
      </marker>
      {/* ER cardinality markers */}
      <marker id={markerId(prefix, 'erOne', 'start')} viewBox="0 0 14 12" refX="1" refY="6" markerWidth="12" markerHeight="10" orient="auto">
        <path d="M 5 1 L 5 11 M 9 1 L 9 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
      <marker id={markerId(prefix, 'erOne', 'end')} viewBox="0 0 14 12" refX="13" refY="6" markerWidth="12" markerHeight="10" orient="auto">
        <path d="M 5 1 L 5 11 M 9 1 L 9 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
      <marker id={markerId(prefix, 'erZeroOne', 'start')} viewBox="0 0 16 12" refX="1" refY="6" markerWidth="14" markerHeight="10" orient="auto">
        <path d="M 5 1 L 5 11" fill="none" stroke={stroke} strokeWidth="1.4" />
        <circle cx="11" cy="6" r="3" fill={bg} stroke={stroke} strokeWidth="1.3" />
      </marker>
      <marker id={markerId(prefix, 'erZeroOne', 'end')} viewBox="0 0 16 12" refX="15" refY="6" markerWidth="14" markerHeight="10" orient="auto">
        <circle cx="5" cy="6" r="3" fill={bg} stroke={stroke} strokeWidth="1.3" />
        <path d="M 11 1 L 11 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
      <marker id={markerId(prefix, 'erMany', 'start')} viewBox="0 0 14 12" refX="1" refY="6" markerWidth="12" markerHeight="10" orient="auto">
        <path d="M 11 6 L 2 1 M 11 6 L 2 6 M 11 6 L 2 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
      <marker id={markerId(prefix, 'erMany', 'end')} viewBox="0 0 14 12" refX="13" refY="6" markerWidth="12" markerHeight="10" orient="auto">
        <path d="M 3 6 L 12 1 M 3 6 L 12 6 M 3 6 L 12 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
      <marker id={markerId(prefix, 'erOneMany', 'start')} viewBox="0 0 16 12" refX="1" refY="6" markerWidth="14" markerHeight="10" orient="auto">
        <path d="M 10 6 L 2 1 M 10 6 L 2 6 M 10 6 L 2 11 M 11 1 L 11 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
      <marker id={markerId(prefix, 'erOneMany', 'end')} viewBox="0 0 16 12" refX="15" refY="6" markerWidth="14" markerHeight="10" orient="auto">
        <path d="M 5 1 L 5 11 M 6 6 L 14 1 M 6 6 L 14 6 M 6 6 L 14 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
      <marker id={markerId(prefix, 'erZeroMany', 'start')} viewBox="0 0 18 12" refX="1" refY="6" markerWidth="16" markerHeight="10" orient="auto">
        <path d="M 9 6 L 1 1 M 9 6 L 1 6 M 9 6 L 1 11" fill="none" stroke={stroke} strokeWidth="1.4" />
        <circle cx="13" cy="6" r="3" fill={bg} stroke={stroke} strokeWidth="1.3" />
      </marker>
      <marker id={markerId(prefix, 'erZeroMany', 'end')} viewBox="0 0 18 12" refX="17" refY="6" markerWidth="16" markerHeight="10" orient="auto">
        <circle cx="5" cy="6" r="3" fill={bg} stroke={stroke} strokeWidth="1.3" />
        <path d="M 9 6 L 17 1 M 9 6 L 17 6 M 9 6 L 17 11" fill="none" stroke={stroke} strokeWidth="1.4" />
      </marker>
    </defs>
  );
}

function renderSequenceBox(
  node: MermaidSceneNode,
  yTop: number,
  keySuffix: string,
  searchQuery?: string,
  searchActive?: boolean,
) {
  const cx = node.x + node.width / 2;
  if (node.isActor) {
    const headY = yTop + 12;
    return (
      <g key={`${node.id}-${keySuffix}`}>
        <circle cx={cx} cy={headY} r={8} fill="var(--mx-surface)" stroke="var(--mx-accent)" strokeWidth="1.5" />
        <line x1={cx} y1={headY + 8} x2={cx} y2={headY + 24} stroke="var(--mx-accent)" strokeWidth="1.5" />
        <line x1={cx - 11} y1={headY + 15} x2={cx + 11} y2={headY + 15} stroke="var(--mx-accent)" strokeWidth="1.5" />
        <line x1={cx} y1={headY + 24} x2={cx - 9} y2={headY + 35} stroke="var(--mx-accent)" strokeWidth="1.5" />
        <line x1={cx} y1={headY + 24} x2={cx + 9} y2={headY + 35} stroke="var(--mx-accent)" strokeWidth="1.5" />
        <text
          x={cx}
          y={yTop + node.height - 6}
          textAnchor="middle"
          fill="var(--mx-text)"
          fontSize="12.5"
          fontWeight="600"
          fontFamily={FONT_SANS}
        >
          <HighlightedSvgText text={node.lines[0] ?? node.label} query={searchQuery} active={searchActive} />
        </text>
      </g>
    );
  }
  const lineH = 16;
  const textBlockH = node.lines.length * lineH;
  const startY = yTop + (node.height - textBlockH) / 2 + 12;
  return (
    <g key={`${node.id}-${keySuffix}`}>
      <rect
        x={node.x}
        y={yTop}
        width={node.width}
        height={node.height}
        rx={10}
        fill="var(--mx-surface)"
        stroke="var(--mx-hairline)"
        strokeWidth="1.2"
      />
      <text
        x={cx}
        y={startY}
        textAnchor="middle"
        fill="var(--mx-text)"
        fontSize="12.5"
        fontWeight="600"
        fontFamily={FONT_SANS}
      >
        {node.lines.map((line, i) => (
          <tspan key={i} x={cx} dy={i === 0 ? 0 : lineH}>
            <HighlightedSvgText text={line} query={searchQuery} active={searchActive} />
          </tspan>
        ))}
      </text>
    </g>
  );
}

function topRoundedRectPath(x: number, y: number, w: number, h: number, r: number): string {
  const cr = Math.min(r, w / 2, h);
  return `M ${x + cr} ${y} H ${x + w - cr} A ${cr} ${cr} 0 0 1 ${x + w} ${y + cr} V ${y + h} H ${x} V ${y + cr} A ${cr} ${cr} 0 0 1 ${x + cr} ${y} Z`;
}

function renderNode(
  node: MermaidSceneNode,
  isSequence: boolean,
  searchQuery?: string,
  searchActive?: boolean,
) {
  if (isSequence) {
    return (
      <g key={node.id}>
        {renderSequenceBox(node, node.y, 'top', searchQuery, searchActive)}
        {node.mirrorY !== undefined
          ? renderSequenceBox(node, node.mirrorY, 'bot', searchQuery, searchActive)
          : null}
      </g>
    );
  }

  const { x, y, width: w, height: h } = node;
  const cx = x + w / 2;
  const cy = y + h / 2;
  const isPlan = node.accent === 'plan';
  const stroke = isPlan ? 'var(--mx-plan)' : 'var(--mx-hairline)';
  const fill = isPlan ? 'var(--mx-plan-container, var(--mx-surface))' : 'var(--mx-surface)';

  if (node.shape === 'start') {
    return (
      <g key={node.id}>
        <circle cx={cx} cy={cy} r={10} fill="var(--mx-accent)" />
      </g>
    );
  }
  if (node.shape === 'end') {
    return (
      <g key={node.id}>
        <circle cx={cx} cy={cy} r={11} fill="none" stroke="var(--mx-accent)" strokeWidth="2" />
        <circle cx={cx} cy={cy} r={6} fill="var(--mx-accent)" />
      </g>
    );
  }

  if (node.shape === 'class') {
    const headerH = node.classStereotype ? 44 : 30;
    const fields = node.fields ?? [];
    const methods = node.methods ?? [];
    const fieldH = fields.length > 0 ? fields.length * 17 + 12 : 12;
    return (
      <g key={node.id}>
        <rect x={x} y={y} width={w} height={h} rx={10} fill="var(--mx-surface)" stroke="var(--mx-hairline)" strokeWidth="1.25" />
        <path d={topRoundedRectPath(x, y, w, headerH, 10)} fill="var(--mx-mantle)" stroke="none" />
        <line x1={x} y1={y + headerH} x2={x + w} y2={y + headerH} stroke="var(--mx-hairline)" strokeWidth="1" />
        <line x1={x} y1={y + headerH + fieldH} x2={x + w} y2={y + headerH + fieldH} stroke="var(--mx-hairline)" strokeWidth="1" />
        {node.classStereotype ? (
          <text x={cx} y={y + 15} textAnchor="middle" fill="var(--mx-accent)" fontSize="10.5" fontStyle="italic" fontFamily={FONT_SANS}>
            {`«${node.classStereotype}»`}
          </text>
        ) : null}
        <text
          x={cx}
          y={y + (node.classStereotype ? 33 : 20)}
          textAnchor="middle"
          fill="var(--mx-text)"
          fontSize="13"
          fontWeight="600"
          fontFamily={FONT_SANS}
        >
          <HighlightedSvgText text={node.label} query={searchQuery} active={searchActive} />
        </text>
        {fields.map((f, idx) => (
          <text key={`f-${idx}`} x={x + 10} y={y + headerH + 17 + idx * 17} fill="var(--mx-text)" fontSize="11.5" fontFamily={FONT_MONO}>
            <HighlightedSvgText text={f} query={searchQuery} active={searchActive} />
          </text>
        ))}
        {methods.map((m, idx) => (
          <text key={`m-${idx}`} x={x + 10} y={y + headerH + fieldH + 17 + idx * 17} fill="var(--mx-subtext)" fontSize="11.5" fontFamily={FONT_MONO}>
            <HighlightedSvgText text={m} query={searchQuery} active={searchActive} />
          </text>
        ))}
      </g>
    );
  }

  if (node.shape === 'entity') {
    const headerH = 30;
    const attrs = node.erAttributes ?? [];
    return (
      <g key={node.id}>
        <rect x={x} y={y} width={w} height={h} rx={10} fill="var(--mx-surface)" stroke="var(--mx-hairline)" strokeWidth="1.25" />
        <path d={topRoundedRectPath(x, y, w, headerH, 10)} fill="var(--mx-mantle)" stroke="none" />
        <line x1={x} y1={y + headerH} x2={x + w} y2={y + headerH} stroke="var(--mx-hairline)" strokeWidth="1" />
        <text x={cx} y={y + 20} textAnchor="middle" fill="var(--mx-accent)" fontSize="13" fontWeight="600" fontFamily={FONT_SANS}>
          <HighlightedSvgText text={node.label} query={searchQuery} active={searchActive} />
        </text>
        {attrs.map((attr, idx) => {
          const rowY = y + headerH + 17 + idx * 19;
          return (
            <g key={idx}>
              {idx > 0 ? (
                <line x1={x + 8} y1={rowY - 13} x2={x + w - 8} y2={rowY - 13} stroke="var(--mx-hairline)" strokeWidth="0.6" />
              ) : null}
              <text x={x + 10} y={rowY} fill="var(--mx-syn-type, var(--mx-subtext))" fontSize="11" fontFamily={FONT_MONO}>
                {attr.type}
              </text>
              <text x={x + w - (attr.key ? 34 : 10)} y={rowY} textAnchor="end" fill="var(--mx-text)" fontSize="11.5" fontFamily={FONT_MONO}>
                <HighlightedSvgText text={attr.name} query={searchQuery} active={searchActive} />
              </text>
              {attr.key ? (
                <text x={x + w - 10} y={rowY} textAnchor="end" fill="var(--mx-plan)" fontSize="10" fontWeight="700" fontFamily={FONT_MONO}>
                  {attr.key}
                </text>
              ) : null}
            </g>
          );
        })}
      </g>
    );
  }

  let shapeEl: React.ReactNode;
  switch (node.shape) {
    case 'round':
    case 'state':
      shapeEl = <rect x={x} y={y} width={w} height={h} rx={12} fill={fill} stroke={stroke} strokeWidth="1.25" />;
      break;
    case 'stadium':
      shapeEl = <rect x={x} y={y} width={w} height={h} rx={h / 2} fill={fill} stroke={stroke} strokeWidth="1.25" />;
      break;
    case 'subroutine':
      shapeEl = (
        <>
          <rect x={x} y={y} width={w} height={h} rx={6} fill={fill} stroke={stroke} strokeWidth="1.25" />
          <line x1={x + 8} y1={y} x2={x + 8} y2={y + h} stroke={stroke} strokeWidth="1.2" />
          <line x1={x + w - 8} y1={y} x2={x + w - 8} y2={y + h} stroke={stroke} strokeWidth="1.2" />
        </>
      );
      break;
    case 'cylinder': {
      const ry = 8;
      const bodyTop = y + ry;
      const bodyBot = y + h - ry;
      shapeEl = (
        <>
          <path
            d={`M ${x} ${bodyTop} A ${w / 2} ${ry} 0 0 1 ${x + w} ${bodyTop} L ${x + w} ${bodyBot} A ${w / 2} ${ry} 0 0 1 ${x} ${bodyBot} Z`}
            fill={fill}
            stroke={stroke}
            strokeWidth="1.25"
          />
          <ellipse cx={cx} cy={bodyTop} rx={w / 2} ry={ry} fill="var(--mx-mantle)" stroke={stroke} strokeWidth="1.25" />
        </>
      );
      break;
    }
    case 'circle':
      shapeEl = <circle cx={cx} cy={cy} r={Math.min(w, h) / 2} fill={fill} stroke={stroke} strokeWidth="1.25" />;
      break;
    case 'diamond':
      shapeEl = (
        <polygon
          points={`${cx},${y} ${x + w},${cy} ${cx},${y + h} ${x},${cy}`}
          fill={fill}
          stroke={stroke}
          strokeWidth="1.35"
        />
      );
      break;
    case 'hexagon': {
      const inset = 16;
      shapeEl = (
        <polygon
          points={`${x + inset},${y} ${x + w - inset},${y} ${x + w},${cy} ${x + w - inset},${y + h} ${x + inset},${y + h} ${x},${cy}`}
          fill={fill}
          stroke={stroke}
          strokeWidth="1.25"
        />
      );
      break;
    }
    case 'parallelogram': {
      const slant = 14;
      shapeEl = (
        <polygon
          points={`${x + slant},${y} ${x + w},${y} ${x + w - slant},${y + h} ${x},${y + h}`}
          fill={fill}
          stroke={stroke}
          strokeWidth="1.25"
        />
      );
      break;
    }
    case 'asymmetric':
      shapeEl = (
        <polygon
          points={`${x},${y} ${x + w},${y} ${x + w},${y + h} ${x},${y + h} ${x + 12},${cy}`}
          fill={fill}
          stroke={stroke}
          strokeWidth="1.25"
        />
      );
      break;
    default:
      shapeEl = <rect x={x} y={y} width={w} height={h} rx={8} fill={fill} stroke={stroke} strokeWidth="1.25" />;
      break;
  }

  const lineH = 17;
  const textYOffset = node.shape === 'cylinder' ? 4 : 0;
  const startY = cy - ((node.lines.length - 1) * lineH) / 2 + 4.5 + textYOffset;

  return (
    <g key={node.id}>
      {shapeEl}
      <text
        x={cx}
        y={startY}
        textAnchor="middle"
        fill="var(--mx-text)"
        fontSize="12.5"
        fontWeight="500"
        fontFamily={FONT_SANS}
      >
        {node.lines.map((line, i) => (
          <tspan key={i} x={cx} dy={i === 0 ? 0 : lineH}>
            <HighlightedSvgText text={line} query={searchQuery} active={searchActive} />
          </tspan>
        ))}
      </text>
    </g>
  );
}

function renderGroup(group: MermaidSceneRect, searchQuery?: string, searchActive?: boolean) {
  if (group.kind === 'fragment') {
    const headerText = group.headerLabel ?? '';
    const tabW = Math.min(group.width - 12, Math.max(58, headerText.length * 7.2 + 22));
    return (
      <g key={group.id}>
        <rect
          x={group.x}
          y={group.y}
          width={group.width}
          height={group.height}
          rx={8}
          fill="var(--mx-mantle)"
          fillOpacity="0.45"
          stroke="var(--mx-plan)"
          strokeWidth="1"
          strokeDasharray="4 3"
        />
        <path
          d={`M ${group.x} ${group.y} H ${group.x + tabW} L ${group.x + tabW - 8} ${group.y + 21} H ${group.x} Z`}
          fill="var(--mx-plan-container, var(--mx-surface))"
          stroke="var(--mx-plan)"
          strokeWidth="1"
        />
        <text
          x={group.x + 8}
          y={group.y + 14.5}
          fill="var(--mx-plan)"
          fontSize="10.5"
          fontWeight="700"
          fontFamily={FONT_MONO}
        >
          <HighlightedSvgText text={headerText} query={searchQuery} active={searchActive} />
        </text>
        {group.dividers?.map((div, idx) => (
          <g key={idx}>
            <line
              x1={group.x}
              y1={div.y}
              x2={group.x + group.width}
              y2={div.y}
              stroke="var(--mx-plan)"
              strokeWidth="1"
              strokeDasharray="4 3"
            />
            {div.label ? (
              <text
                x={group.x + 10}
                y={div.y + 14}
                fill="var(--mx-subtext)"
                fontSize="10.5"
                fontWeight="600"
                fontFamily={FONT_MONO}
              >
                <HighlightedSvgText text={div.label} query={searchQuery} active={searchActive} />
              </text>
            ) : null}
          </g>
        ))}
      </g>
    );
  }

  return (
    <g key={group.id}>
      <rect
        x={group.x}
        y={group.y}
        width={group.width}
        height={group.height}
        rx={12}
        fill="var(--mx-mantle)"
        fillOpacity="0.55"
        stroke="var(--mx-hairline)"
        strokeWidth="1.1"
        strokeDasharray={group.kind === 'composite' ? undefined : '5 3'}
      />
      {group.label ? (
        <text
          x={group.x + 12}
          y={group.y + 18}
          fill="var(--mx-subtext)"
          fontSize="11.5"
          fontWeight="600"
          fontFamily={FONT_SANS}
        >
          <HighlightedSvgText text={group.label} query={searchQuery} active={searchActive} />
        </text>
      ) : null}
    </g>
  );
}

function renderEdge(
  edge: MermaidSceneEdge,
  markerPrefix: string,
  isSequence: boolean,
  searchQuery?: string,
  searchActive?: boolean,
) {
  const pathD = buildPolylinePath(edge.points, !isSequence);
  const strokeWidth = edge.style === 'thick' ? 2.4 : 1.4;
  const strokeDasharray = edge.style === 'dashed' ? '5 4' : undefined;
  const stroke = edge.style === 'thick' ? 'var(--mx-accent)' : 'var(--mx-subtext)';
  const mStart = markerUrl(markerPrefix, edge.markerStart, 'start');
  const mEnd = markerUrl(markerPrefix, edge.markerEnd, 'end');
  const labelLines = edge.labelLines ?? [];
  const labelTextAnchor = edge.selfLoop || edge.isBackEdge ? 'start' : 'middle';
  const showBg = labelLines.length > 0 && edge.labelX !== undefined && edge.labelY !== undefined;
  const longestChars = labelLines.reduce((m, l) => Math.max(m, l.length), 0);
  const pillW = Math.max(24, longestChars * 6.8 + 12);
  const pillH = labelLines.length * 14 + 6;
  const pillX =
    labelTextAnchor === 'middle'
      ? (edge.labelX ?? 0) - pillW / 2
      : (edge.labelX ?? 0) - 4;
  const pillY = (edge.labelY ?? 0) - pillH / 2 - (isSequence && !edge.selfLoop ? 3 : 0);

  return (
    <g key={edge.id}>
      <path
        d={pathD}
        fill="none"
        stroke={stroke}
        strokeWidth={strokeWidth}
        strokeDasharray={strokeDasharray}
        strokeLinecap="round"
        strokeLinejoin="round"
        markerStart={mStart}
        markerEnd={mEnd}
      />
      {showBg ? (
        <g>
          <rect
            x={pillX}
            y={pillY}
            width={pillW}
            height={pillH}
            rx={5}
            fill="var(--mx-base)"
            fillOpacity="0.92"
            stroke="var(--mx-hairline)"
            strokeWidth="0.6"
          />
          <text
            x={edge.labelX}
            y={pillY + 13}
            textAnchor={labelTextAnchor}
            fill="var(--mx-text)"
            fontSize="11"
            fontFamily={FONT_SANS}
          >
            {labelLines.map((line, i) => (
              <tspan key={i} x={edge.labelX} dy={i === 0 ? 0 : 14}>
                <HighlightedSvgText text={line} query={searchQuery} active={searchActive} />
              </tspan>
            ))}
          </text>
        </g>
      ) : null}
      {edge.startLabel && edge.points.length >= 2 ? (
        <text
          x={edge.points[0].x + 10}
          y={edge.points[0].y - 6}
          fill="var(--mx-subtext)"
          fontSize="10.5"
          fontFamily={FONT_MONO}
        >
          {edge.startLabel}
        </text>
      ) : null}
      {edge.endLabel && edge.points.length >= 2 ? (
        <text
          x={edge.points[edge.points.length - 1].x - 10}
          y={edge.points[edge.points.length - 1].y - 6}
          textAnchor="end"
          fill="var(--mx-subtext)"
          fontSize="10.5"
          fontFamily={FONT_MONO}
        >
          {edge.endLabel}
        </text>
      ) : null}
    </g>
  );
}

function DiagramSvg({
  scene,
  markerPrefix,
  svgRef,
  searchQuery,
  searchActive,
  style,
}: {
  scene: MermaidScene;
  markerPrefix: string;
  svgRef?: RefObject<SVGSVGElement | null>;
  searchQuery?: string;
  searchActive?: boolean;
  style?: CSSProperties;
}) {
  const isSequence = scene.type === 'sequence';
  return (
    <svg
      ref={svgRef}
      xmlns="http://www.w3.org/2000/svg"
      role="img"
      aria-label={`${mermaidTypeBadge(scene.type)} diagram${scene.title ? `: ${scene.title}` : ''}`}
      viewBox={`0 0 ${scene.width} ${scene.height}`}
      width={scene.width}
      height={scene.height}
      style={{
        maxWidth: '100%',
        height: 'auto',
        display: 'block',
        fontFamily: FONT_SANS,
        ...style,
      }}
    >
      <MarkerDefs prefix={markerPrefix} />
      {scene.title ? (
        <text
          x={scene.width / 2}
          y={22}
          textAnchor="middle"
          fill="var(--mx-text)"
          fontSize="14"
          fontWeight="600"
          fontFamily={FONT_SANS}
        >
          <HighlightedSvgText text={scene.title} query={searchQuery} active={searchActive} />
        </text>
      ) : null}
      {/* Layer 1: Subgraphs / fragments */}
      {scene.groups.map((g) => renderGroup(g, searchQuery, searchActive))}
      {/* Layer 2: Sequence lifelines */}
      {scene.lifelines.map((ll) => (
        <line
          key={ll.id}
          x1={ll.x1}
          y1={ll.y1}
          x2={ll.x2}
          y2={ll.y2}
          stroke="var(--mx-hairline)"
          strokeWidth="1.2"
          strokeDasharray={ll.dashed ? '4 4' : undefined}
        />
      ))}
      {/* Layer 3: Sequence activation bars */}
      {scene.activations.map((act) => (
        <rect
          key={act.id}
          x={act.x}
          y={act.y}
          width={act.width}
          height={act.height}
          rx={2}
          fill="var(--mx-accent)"
          fillOpacity="0.24"
          stroke="var(--mx-accent)"
          strokeWidth="1"
        />
      ))}
      {/* Layer 4: Edges */}
      {scene.edges.map((e) => renderEdge(e, markerPrefix, isSequence, searchQuery, searchActive))}
      {/* Layer 5: Notes */}
      {scene.notes.map((n) => (
        <g key={n.id}>
          <rect
            x={n.x}
            y={n.y}
            width={n.width}
            height={n.height}
            rx={6}
            fill="var(--mx-primary-container, var(--mx-surface))"
            stroke="var(--mx-accent)"
            strokeWidth="1"
          />
          <text
            x={n.x + n.width / 2}
            y={n.y + 18}
            textAnchor="middle"
            fill="var(--mx-text)"
            fontSize="11.5"
            fontFamily={FONT_SANS}
          >
            {(n.lines ?? []).map((line, idx) => (
              <tspan key={idx} x={n.x + n.width / 2} dy={idx === 0 ? 0 : 15}>
                <HighlightedSvgText text={line} query={searchQuery} active={searchActive} />
              </tspan>
            ))}
          </text>
        </g>
      ))}
      {/* Layer 6: Nodes */}
      {scene.nodes.map((node) => renderNode(node, isSequence, searchQuery, searchActive))}
    </svg>
  );
}

function MermaidSourceView({
  code,
  searchQuery,
  searchActive,
}: {
  code: string;
  searchQuery?: string;
  searchActive?: boolean;
}) {
  const tokenizedLines = useMemo(() => tokenizeCode(code, 'text'), [code]);
  const needle = searchQuery?.trim() ?? '';
  return (
    <pre style={PRE_STYLE}>
      <code>
        {tokenizedLines.map((tokens, idx) => (
          <div key={idx}>
            {tokens.map((tok, tidx) => {
              const color = roleColorVar(tok.role);
              return (
                <span key={tidx} style={color ? { color } : undefined}>
                  {needle ? renderHighlightedText(tok.text, needle, searchActive) : tok.text}
                </span>
              );
            })}
            {tokens.length === 0 || (tokens.length === 1 && tokens[0].text.length === 0) ? '\n' : null}
          </div>
        ))}
      </code>
    </pre>
  );
}

function MermaidExpandModal({
  scene,
  markerPrefix,
  labels,
  badge,
  copied,
  onCopy,
  onClose,
  searchQuery,
  searchActive,
}: {
  scene: MermaidScene;
  markerPrefix: string;
  labels: MermaidLabels;
  badge: string;
  copied: boolean;
  onCopy: () => void;
  onClose: () => void;
  searchQuery?: string;
  searchActive?: boolean;
}) {
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const modalSvgRef = useRef<SVGSVGElement | null>(null);
  const dragRef = useRef<{ active: boolean; startX: number; startY: number; origX: number; origY: number }>({
    active: false,
    startX: 0,
    startY: 0,
    origX: 0,
    origY: 0,
  });
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState<MermaidPoint>({ x: 0, y: 0 });
  const [dragging, setDragging] = useState(false);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [onClose]);

  const handleFit = useCallback(() => {
    const vp = viewportRef.current;
    if (!vp) {
      setZoom(1);
      setPan({ x: 0, y: 0 });
      return;
    }
    const vw = Math.max(100, vp.clientWidth - 48);
    const vh = Math.max(100, vp.clientHeight - 48);
    const fitScale = Math.min(vw / scene.width, vh / scene.height, 2.5);
    setZoom(clampZoom(fitScale));
    setPan({ x: 0, y: 0 });
  }, [scene.height, scene.width]);

  useEffect(() => {
    const vp = viewportRef.current;
    if (!vp) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const factor = e.deltaY < 0 ? 1.12 : 0.9;
      setZoom((prev) => clampZoom(prev * factor));
    };
    vp.addEventListener('wheel', onWheel, { passive: false });
    return () => vp.removeEventListener('wheel', onWheel);
  }, []);

  const handlePointerDown = useCallback(
    (e: ReactPointerEvent<HTMLDivElement>) => {
      if (e.button !== 0) return;
      dragRef.current = {
        active: true,
        startX: e.clientX,
        startY: e.clientY,
        origX: pan.x,
        origY: pan.y,
      };
      setDragging(true);
      try {
        e.currentTarget.setPointerCapture?.(e.pointerId);
      } catch {
        // jsdom / synthetic pointer events may not support pointer capture
      }
    },
    [pan.x, pan.y],
  );

  const handlePointerMove = useCallback((e: ReactPointerEvent<HTMLDivElement>) => {
    if (!dragRef.current.active) return;
    setPan({
      x: dragRef.current.origX + (e.clientX - dragRef.current.startX),
      y: dragRef.current.origY + (e.clientY - dragRef.current.startY),
    });
  }, []);

  const handlePointerUp = useCallback((e: ReactPointerEvent<HTMLDivElement>) => {
    if (!dragRef.current.active) return;
    dragRef.current.active = false;
    setDragging(false);
    try {
      e.currentTarget.releasePointerCapture?.(e.pointerId);
    } catch {
      // ignore
    }
  }, []);

  const modalContent = (
    <div
      className="mx-mermaid-modal-backdrop"
      style={MODAL_BACKDROP_STYLE}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={`${badge} — ${labels.diagram}`}
        className="mx-mermaid-modal"
        style={MODAL_SHELL_STYLE}
      >
        <div className="mx-mermaid-modal-head" style={HEAD_STYLE}>
          <div style={HEAD_LEFT_STYLE}>
            <span className="mx-mermaid-badge" style={BADGE_STYLE}>
              <Workflow size={12} aria-hidden="true" />
              {badge}
            </span>
            <span className="tabular mono" style={{ fontSize: 11, color: 'var(--mx-subtext)' }}>
              {`${Math.round(zoom * 100)}%`}
            </span>
          </div>
          <div style={HEAD_ACTIONS_STYLE}>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={ICON_BTN_STYLE}
              aria-label={labels.zoomOut}
              title={labels.zoomOut}
              onClick={() => setZoom((z) => clampZoom(z - 0.2))}
            >
              <Minus size={13} />
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={ICON_BTN_STYLE}
              aria-label={labels.zoomIn}
              title={labels.zoomIn}
              onClick={() => setZoom((z) => clampZoom(z + 0.2))}
            >
              <Plus size={13} />
            </button>
            <button
              type="button"
              style={PILL_BTN_STYLE}
              aria-label={labels.resetZoom}
              onClick={() => {
                setZoom(1);
                setPan({ x: 0, y: 0 });
              }}
            >
              {labels.resetZoom}
            </button>
            <button type="button" style={PILL_BTN_STYLE} aria-label={labels.fit} onClick={handleFit}>
              {labels.fit}
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={ICON_BTN_STYLE}
              aria-label={copied ? labels.copied : labels.copy}
              title={copied ? labels.copied : labels.copy}
              onClick={onCopy}
            >
              {copied ? <Check size={13} /> : <Copy size={13} />}
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={ICON_BTN_STYLE}
              aria-label={labels.downloadSvg}
              title={labels.downloadSvg}
              onClick={() => triggerSvgDownload(modalSvgRef.current, badge)}
            >
              <Download size={13} />
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={ICON_BTN_STYLE}
              aria-label={labels.close}
              title={labels.close}
              onClick={onClose}
            >
              <X size={14} />
            </button>
          </div>
        </div>
        <div
          ref={viewportRef}
          className="mx-mermaid-modal-viewport"
          style={{
            ...MODAL_VIEWPORT_STYLE,
            cursor: dragging ? 'grabbing' : 'grab',
          }}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerUp}
          onPointerCancel={handlePointerUp}
        >
          <div
            style={{
              transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom})`,
              transformOrigin: 'center center',
              willChange: 'transform',
            }}
          >
            <DiagramSvg
              scene={scene}
              markerPrefix={markerPrefix}
              svgRef={modalSvgRef}
              searchQuery={searchQuery}
              searchActive={searchActive}
              style={{ maxWidth: 'none' }}
            />
          </div>
        </div>
      </div>
    </div>
  );

  return typeof document !== 'undefined' ? createPortal(modalContent, document.body) : modalContent;
}

export const MermaidDiagram = memo(function MermaidDiagram({
  code,
  t,
  searchQuery = '',
  searchActive = false,
}: MermaidDiagramProps) {
  const reactId = useId();
  const markerPrefix = useMemo(() => sanitizeSvgId(reactId), [reactId]);
  const svgRef = useRef<SVGSVGElement | null>(null);
  const copyTimerRef = useRef<number | null>(null);

  const trimmed = code.replace(/\n$/, '');
  const parsed = useMemo(() => parseMermaid(trimmed), [trimmed]);
  const labels = useMemo(() => getMermaidLabels(t), [t]);

  const [mode, setMode] = useState<'diagram' | 'source'>('diagram');
  const [copied, setCopied] = useState(false);
  const [expanded, setExpanded] = useState(false);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  const handleCopy = useCallback(() => {
    const write = navigator.clipboard?.writeText(trimmed);
    if (!write) return;
    void write
      .then(() => {
        setCopied(true);
        if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
        copyTimerRef.current = window.setTimeout(() => {
          setCopied(false);
          copyTimerRef.current = null;
        }, 1600);
      })
      .catch(() => undefined);
  }, [trimmed]);

  if (!parsed.ok) {
    return (
      <div className="mx-mermaid-card mx-mermaid-fallback" style={CARD_STYLE}>
        <div className="mx-mermaid-head" style={HEAD_STYLE}>
          <div style={HEAD_LEFT_STYLE}>
            <span className="mx-mermaid-badge" style={BADGE_STYLE}>
              <Code2 size={12} aria-hidden="true" />
              {parsed.type ? mermaidTypeBadge(parsed.type) : 'Mermaid'}
            </span>
            <span style={{ fontSize: 11, color: 'var(--mx-subtext)' }} title={parsed.reason}>
              {labels.fallbackNote}
            </span>
          </div>
          <div style={HEAD_ACTIONS_STYLE}>
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={ICON_BTN_STYLE}
              aria-label={copied ? labels.copied : labels.copy}
              title={copied ? labels.copied : labels.copy}
              onClick={handleCopy}
            >
              {copied ? <Check size={12} /> : <Copy size={12} />}
            </button>
          </div>
        </div>
        <MermaidSourceView code={trimmed} searchQuery={searchQuery} searchActive={searchActive} />
      </div>
    );
  }

  const badge = mermaidTypeBadge(parsed.scene.type);
  const segBtnStyle = (active: boolean): CSSProperties => ({
    border: 'none',
    borderRadius: 999,
    padding: '2px 9px',
    height: 22,
    fontSize: 11,
    fontWeight: active ? 600 : 500,
    cursor: 'pointer',
    background: active ? 'var(--mx-control-thumb, var(--mx-surface))' : 'transparent',
    color: active ? 'var(--mx-text)' : 'var(--mx-subtext)',
  });

  return (
    <div className="mx-mermaid-card" style={CARD_STYLE}>
      <div className="mx-mermaid-head" style={HEAD_STYLE}>
        <div style={HEAD_LEFT_STYLE}>
          <span className="mx-mermaid-badge" style={BADGE_STYLE}>
            <Workflow size={12} aria-hidden="true" />
            {badge}
          </span>
        </div>
        <div style={HEAD_ACTIONS_STYLE}>
          <div role="group" aria-label={`${badge} view`} style={SEGMENT_WRAP_STYLE}>
            <button
              type="button"
              aria-pressed={mode === 'diagram'}
              style={segBtnStyle(mode === 'diagram')}
              onClick={() => setMode('diagram')}
            >
              {labels.diagram}
            </button>
            <button
              type="button"
              aria-pressed={mode === 'source'}
              style={segBtnStyle(mode === 'source')}
              onClick={() => setMode('source')}
            >
              {labels.source}
            </button>
          </div>
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            style={ICON_BTN_STYLE}
            aria-label={copied ? labels.copied : labels.copy}
            title={copied ? labels.copied : labels.copy}
            onClick={handleCopy}
          >
            {copied ? <Check size={12} /> : <Copy size={12} />}
          </button>
          {mode === 'diagram' ? (
            <>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={ICON_BTN_STYLE}
                aria-label={labels.downloadSvg}
                title={labels.downloadSvg}
                onClick={() => triggerSvgDownload(svgRef.current, badge)}
              >
                <Download size={12} />
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={ICON_BTN_STYLE}
                aria-label={labels.expand}
                title={labels.expand}
                onClick={() => setExpanded(true)}
              >
                <Maximize2 size={12} />
              </button>
            </>
          ) : null}
        </div>
      </div>
      {mode === 'diagram' ? (
        <div className="mx-mermaid-canvas" style={CANVAS_STYLE}>
          <DiagramSvg
            scene={parsed.scene}
            markerPrefix={markerPrefix}
            svgRef={svgRef}
            searchQuery={searchQuery}
            searchActive={searchActive}
          />
        </div>
      ) : (
        <MermaidSourceView code={trimmed} searchQuery={searchQuery} searchActive={searchActive} />
      )}
      {expanded ? (
        <MermaidExpandModal
          scene={parsed.scene}
          markerPrefix={`${markerPrefix}-modal`}
          labels={labels}
          badge={badge}
          copied={copied}
          onCopy={handleCopy}
          onClose={() => setExpanded(false)}
          searchQuery={searchQuery}
          searchActive={searchActive}
        />
      ) : null}
    </div>
  );
});

export default MermaidDiagram;
