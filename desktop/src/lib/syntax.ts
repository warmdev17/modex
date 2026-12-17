export interface SyntaxToken {
  text: string;
  role: 'plain' | 'keyword' | 'string' | 'number' | 'comment' | 'type' | 'function' | 'operator' | 'diffAdd' | 'diffDel' | 'diffHunk';
}

const KEYWORDS = new Set([
  'as', 'async', 'await', 'break', 'case', 'catch', 'chan', 'class', 'const', 'continue',
  'default', 'defer', 'else', 'enum', 'export', 'extends', 'false', 'fn', 'for', 'from',
  'func', 'function', 'go', 'if', 'impl', 'import', 'in', 'interface', 'let', 'loop',
  'map', 'match', 'mod', 'mut', 'new', 'nil', 'null', 'package', 'private', 'pub',
  'public', 'range', 'return', 'select', 'self', 'struct', 'super', 'switch', 'throw',
  'trait', 'true', 'try', 'type', 'typeof', 'undefined', 'use', 'val', 'var', 'void',
  'when', 'while', 'with', 'yield',
]);

const TYPES = new Set([
  'any', 'bool', 'boolean', 'byte', 'char', 'error', 'f32', 'f64', 'float', 'float64',
  'i32', 'i64', 'int', 'int64', 'number', 'object', 'rune', 'string', 'String', 'u32',
  'u64', 'uint', 'usize', 'void', 'Promise', 'Record', 'JSONObject', 'React',
]);

const TOKEN_RE = /(\/\/[^\n]*|#[^\n]*|\/\*[\s\S]*?\*\/|`(?:\\.|[^`])*`|"(?:\\.|[^"])*"|'(?:\\.|[^'])*'|\b0x[0-9a-fA-F]+\b|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b|[=<>!+\-*/%&|^~?:]+|[^A-Za-z0-9_"'`#/=<>!+\-*/%&|^~?:]+|.)/g;

export function tokenizeCodeLine(line: string, lang?: string): SyntaxToken[] {
  const normLang = (lang ?? '').trim().toLowerCase();
  if (!normLang || normLang === 'text' || normLang === 'txt' || normLang === 'plain' || normLang === 'plaintext') {
    return [{ text: line, role: 'plain' }];
  }
  if (normLang === 'diff' || normLang === 'patch') {
    if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('@@')) {
      return [{ text: line, role: 'diffHunk' }];
    }
    if (line.startsWith('+')) {
      return [{ text: line, role: 'diffAdd' }];
    }
    if (line.startsWith('-')) {
      return [{ text: line, role: 'diffDel' }];
    }
  }

  const tokens: SyntaxToken[] = [];
  const matches = line.match(TOKEN_RE);
  if (!matches) return [{ text: line, role: 'plain' }];

  for (let i = 0; i < matches.length; i++) {
    const tok = matches[i];
    if (tok.startsWith('//') || tok.startsWith('/*') || (tok.startsWith('#') && !['css', 'html'].includes(normLang))) {
      tokens.push({ text: tok, role: 'comment' });
    } else if (tok.startsWith('"') || tok.startsWith("'") || tok.startsWith('`')) {
      tokens.push({ text: tok, role: 'string' });
    } else if (/^(0x[0-9a-fA-F]+|\d+(\.\d+)?)$/.test(tok)) {
      tokens.push({ text: tok, role: 'number' });
    } else if (KEYWORDS.has(tok)) {
      tokens.push({ text: tok, role: 'keyword' });
    } else if (TYPES.has(tok) || /^[A-Z][A-Za-z0-9_]*$/.test(tok)) {
      tokens.push({ text: tok, role: 'type' });
    } else if (/^[A-Za-z_][A-Za-z0-9_]*$/.test(tok) && matches[i + 1]?.startsWith('(')) {
      tokens.push({ text: tok, role: 'function' });
    } else if (/^[=<>!+\-*/%&|^~?:]+$/.test(tok)) {
      tokens.push({ text: tok, role: 'operator' });
    } else {
      tokens.push({ text: tok, role: 'plain' });
    }
  }
  return tokens;
}

export function roleColorVar(role: SyntaxToken['role']): string | undefined {
  switch (role) {
    case 'keyword': return 'var(--mx-syn-keyword)';
    case 'string': return 'var(--mx-syn-string)';
    case 'number': return 'var(--mx-syn-number)';
    case 'comment': return 'var(--mx-syn-comment)';
    case 'type': return 'var(--mx-syn-type)';
    case 'function': return 'var(--mx-syn-function)';
    case 'operator': return 'var(--mx-syn-operator)';
    case 'diffAdd': return 'var(--mx-syn-diff-add)';
    case 'diffDel': return 'var(--mx-syn-diff-del)';
    case 'diffHunk': return 'var(--mx-syn-diff-hunk)';
    default: return undefined;
  }
}
