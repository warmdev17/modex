export interface ParsedFileLink {
  path: string;
  isAbsolute: boolean;
  lineStart?: number;
  lineEnd?: number;
  displayName: string;
}

const KNOWN_EXTENSIONLESS_FILES = new Set([
  'makefile',
  'gnumakefile',
  'dockerfile',
  'readme',
  'changelog',
  'license',
  '.gitignore',
  '.gitattributes',
  '.editorconfig',
  '.env',
]);

const REJECTED_SCHEMES = /^(https?|mailto|tel|javascript|data|blob|conversation):/i;

function parseLineFragment(fragment: string): { lineStart?: number; lineEnd?: number } {
  if (!fragment) return {};
  const m = /^L?(\d+)(?:C\d+)?(?:-L?(\d+)(?:C\d+)?)?$/i.exec(fragment.trim());
  if (!m) return {};
  const start = Number.parseInt(m[1], 10);
  if (!Number.isFinite(start) || start <= 0) return {};
  const endRaw = m[2] ? Number.parseInt(m[2], 10) : undefined;
  const lineEnd = endRaw && Number.isFinite(endRaw) && endRaw >= start ? endRaw : undefined;
  return { lineStart: start, lineEnd };
}

function splitTrailingColonLines(raw: string): { base: string; lineStart?: number; lineEnd?: number } {
  const m = /^(.+?):(\d+)(?:-(\d+)|:(\d+))?$/.exec(raw);
  if (!m) return { base: raw };
  const base = m[1];
  if (!base || base.endsWith(':') || /^[A-Za-z]$/.test(base)) return { base: raw };
  const start = Number.parseInt(m[2], 10);
  if (!Number.isFinite(start) || start <= 0) return { base: raw };
  const endRaw = m[3] ? Number.parseInt(m[3], 10) : undefined;
  const lineEnd = endRaw && Number.isFinite(endRaw) && endRaw >= start ? endRaw : undefined;
  return { base, lineStart: start, lineEnd };
}

function fileDisplayName(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '');
  const idx = norm.lastIndexOf('/');
  return idx >= 0 ? norm.slice(idx + 1) : norm;
}

export function parseFileLinkHref(rawHref: string): ParsedFileLink | null {
  const trimmed = rawHref.trim();
  if (!trimmed || /[\r\n\0]/.test(trimmed)) return null;
  if (trimmed.startsWith('#') || trimmed.startsWith('//')) return null;

  const hashIdx = trimmed.indexOf('#');
  const rawBase = hashIdx >= 0 ? trimmed.slice(0, hashIdx) : trimmed;
  const fragment = hashIdx >= 0 ? trimmed.slice(hashIdx + 1) : '';
  if (!rawBase) return null;

  if (/^file:\/\//i.test(rawBase)) {
    let rest = rawBase.replace(/^file:\/\//i, '');
    if (/^localhost\//i.test(rest)) {
      rest = rest.slice('localhost'.length);
    }
    if (!rest.startsWith('/')) return null;
    let decoded: string;
    try {
      decoded = decodeURIComponent(rest);
    } catch {
      return null;
    }
    if (!decoded || /[\r\n\0]/.test(decoded)) return null;
    // Strip leading slash before Windows drive path: /C:/foo -> C:/foo
    if (/^\/[A-Za-z]:\//.test(decoded)) {
      decoded = decoded.slice(1);
    }
    const fragLines = parseLineFragment(fragment);
    const colonParts = fragLines.lineStart ? { base: decoded } : splitTrailingColonLines(decoded);
    const finalPath = colonParts.base;
    const lineStart = fragLines.lineStart ?? colonParts.lineStart;
    const lineEnd = fragLines.lineStart ? fragLines.lineEnd : colonParts.lineEnd;
    const displayName = fileDisplayName(finalPath);
    if (!displayName) return null;
    return {
      path: finalPath,
      isAbsolute: true,
      lineStart,
      lineEnd,
      displayName,
    };
  }

  if (REJECTED_SCHEMES.test(rawBase)) return null;
  // Reject any other unknown URI scheme (e.g. ftp:, ssh:), while allowing Windows drive letters C:\...
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(rawBase) && !/^[A-Za-z]:[\\/]/.test(rawBase)) {
    return null;
  }

  let decoded = rawBase;
  try {
    decoded = decodeURIComponent(rawBase);
  } catch {
    return null;
  }
  if (!decoded || /[\r\n\0]/.test(decoded)) return null;

  const fragLines = parseLineFragment(fragment);
  const colonParts = fragLines.lineStart ? { base: decoded } : splitTrailingColonLines(decoded);
  const lineStart = fragLines.lineStart ?? colonParts.lineStart;
  const lineEnd = fragLines.lineStart ? fragLines.lineEnd : colonParts.lineEnd;
  const pathCandidate = colonParts.base;

  const isWinAbs = /^[A-Za-z]:[\\/]/.test(pathCandidate);
  const isPosixAbs = pathCandidate.startsWith('/');
  const isAbsolute = isPosixAbs || isWinAbs;

  const cleaned = isAbsolute ? pathCandidate : pathCandidate.replace(/^\.\//, '');
  if (!cleaned || cleaned === '.' || cleaned === '..') return null;

  const displayName = fileDisplayName(cleaned);
  if (!displayName) return null;

  if (!isAbsolute) {
    const hasSlash = cleaned.includes('/') || cleaned.includes('\\');
    const hasExt = /\.[a-zA-Z0-9]{1,12}$/.test(displayName);
    const isKnown = KNOWN_EXTENSIONLESS_FILES.has(displayName.toLowerCase());
    if (!hasSlash && !hasExt && !isKnown) return null;
  }

  return {
    path: cleaned,
    isAbsolute,
    lineStart,
    lineEnd,
    displayName,
  };
}

function normalizeForPrefix(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '');
  return norm || '/';
}

export function resolveWorkspaceForFileLink(
  link: ParsedFileLink,
  candidateWorkspaces: Array<string | undefined | null>,
): { workspace: string; path: string } | null {
  const seen = new Set<string>();
  const candidates: string[] = [];
  for (const raw of candidateWorkspaces) {
    const trimmed = (raw ?? '').trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    candidates.push(trimmed);
  }
  if (candidates.length === 0) return null;

  if (!link.isAbsolute) {
    return { workspace: candidates[0], path: link.path };
  }

  const targetNorm = normalizeForPrefix(link.path);
  let bestWS = '';
  let bestNormLen = -1;
  for (const ws of candidates) {
    const wsNorm = normalizeForPrefix(ws);
    if (wsNorm === '/') {
      if (targetNorm.startsWith('/') && bestNormLen < 1) {
        bestWS = ws;
        bestNormLen = 1;
      }
      continue;
    }
    const lowerTarget = /^[A-Za-z]:\//.test(targetNorm) ? targetNorm.toLowerCase() : targetNorm;
    const lowerWS = /^[A-Za-z]:\//.test(wsNorm) ? wsNorm.toLowerCase() : wsNorm;
    if ((lowerTarget === lowerWS || lowerTarget.startsWith(`${lowerWS}/`)) && wsNorm.length > bestNormLen) {
      bestWS = ws;
      bestNormLen = wsNorm.length;
    }
  }

  if (bestWS) {
    return { workspace: bestWS, path: link.path };
  }
  return { workspace: candidates[0], path: link.path };
}
