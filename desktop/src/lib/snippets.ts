export const MAX_SNIPPETS = 200;
export const MAX_SNIPPET_BODY_BYTES = 32 * 1024;

const SNIPPET_NAME_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/;

export function normalizeSnippetName(raw: string): string | null {
  let clean = raw.trim();
  if (clean.startsWith('/')) {
    clean = clean.slice(1);
  }
  clean = clean.trim().toLowerCase();
  if (!SNIPPET_NAME_RE.test(clean)) {
    return null;
  }
  return clean;
}

export function expandSnippet(body: string, arg = ''): string {
  const cleanArg = arg.trim();
  if (body.includes('{{input}}') || body.includes('{{args}}')) {
    return body.split('{{input}}').join(cleanArg).split('{{args}}').join(cleanArg);
  }
  if (cleanArg) {
    return `${body}\n\n${cleanArg}`;
  }
  return body;
}

export function parseSnippetTagsCsv(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(',')) {
    const clean = part.replace(/[\x00\r\n\t]+/g, ' ').trim().toLowerCase().slice(0, 32);
    if (!clean || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
    if (out.length >= 8) break;
  }
  return out;
}
