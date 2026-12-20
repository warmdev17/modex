export type SyntaxRole =
  | 'plain'
  | 'keyword'
  | 'string'
  | 'number'
  | 'comment'
  | 'type'
  | 'function'
  | 'annotation'
  | 'operator'
  | 'diffAdd'
  | 'diffDel'
  | 'diffHunk';

export interface SyntaxToken {
  text: string;
  role: SyntaxRole;
}

type LexerState =
  | 'normal'
  | 'blockComment'
  | 'htmlComment'
  | 'tripleDouble'
  | 'tripleSingle'
  | 'backtickStr';

const MAX_LINE_LEN = 10000;

const KW_BASH = new Set([
  'if', 'then', 'else', 'elif', 'fi', 'for', 'in', 'do', 'done',
  'while', 'until', 'case', 'esac', 'function', 'select', 'export',
  'local', 'readonly', 'unset', 'return', 'exit', 'break', 'continue',
  'sudo', 'echo', 'printf', 'cd', 'set', 'source', 'eval', 'exec',
  'trap', 'shift', 'test', 'true', 'false', 'declare', 'typeset', 'read',
]);
const KW_PS = new Set([
  'if', 'elseif', 'else', 'switch', 'for', 'foreach', 'in', 'while',
  'do', 'until', 'function', 'param', 'return', 'break', 'continue',
  'try', 'catch', 'finally', 'throw', 'begin', 'process', 'end',
  'class', 'enum', 'using', 'true', 'false', 'null',
]);
const KW_GO = new Set([
  'package', 'import', 'func', 'var', 'const', 'type', 'struct', 'interface',
  'map', 'chan', 'go', 'defer', 'return', 'if', 'else', 'for', 'range',
  'switch', 'case', 'default', 'select', 'break', 'continue', 'fallthrough',
  'goto', 'true', 'false', 'nil', 'iota',
]);
const TYPES_GO = new Set([
  'string', 'bool', 'byte', 'rune', 'error', 'any', 'comparable',
  'int', 'int8', 'int16', 'int32', 'int64',
  'uint', 'uint8', 'uint16', 'uint32', 'uint64', 'uintptr',
  'float32', 'float64', 'complex64', 'complex128',
]);
const KW_JS = new Set([
  'import', 'export', 'from', 'default', 'const', 'let', 'var', 'function',
  'return', 'async', 'await', 'if', 'else', 'for', 'while', 'do', 'switch',
  'case', 'break', 'continue', 'try', 'catch', 'finally', 'throw', 'new',
  'class', 'extends', 'implements', 'interface', 'type', 'enum', 'namespace',
  'public', 'private', 'protected', 'readonly', 'static', 'abstract', 'override',
  'typeof', 'instanceof', 'keyof', 'in', 'of', 'as', 'is', 'void', 'delete',
  'yield', 'super', 'this', 'true', 'false', 'null', 'undefined', 'NaN', 'Infinity',
  'satisfies', 'declare', 'module',
]);
const TYPES_JS = new Set(['string', 'number', 'boolean', 'bigint', 'symbol', 'object', 'unknown', 'never', 'any', 'Promise', 'Record', 'Array', 'Map', 'Set', 'React']);
const KW_PY = new Set([
  'def', 'class', 'import', 'from', 'as', 'return', 'yield', 'async', 'await',
  'if', 'elif', 'else', 'for', 'in', 'while', 'break', 'continue', 'pass',
  'try', 'except', 'finally', 'raise', 'with', 'lambda', 'global', 'nonlocal',
  'assert', 'del', 'and', 'or', 'not', 'is', 'match', 'case', 'True', 'False', 'None',
]);
const TYPES_PY = new Set(['int', 'float', 'str', 'bytes', 'bool', 'list', 'dict', 'set', 'tuple', 'object', 'type']);
const KW_RUST = new Set([
  'fn', 'let', 'mut', 'const', 'static', 'struct', 'enum', 'trait', 'impl',
  'pub', 'crate', 'super', 'self', 'Self', 'use', 'mod', 'where', 'type',
  'as', 'in', 'for', 'while', 'loop', 'if', 'else', 'match', 'return',
  'break', 'continue', 'move', 'async', 'await', 'unsafe', 'extern', 'dyn', 'ref', 'true', 'false',
]);
const TYPES_RUST = new Set([
  'i8', 'i16', 'i32', 'i64', 'i128', 'isize', 'u8', 'u16', 'u32', 'u64', 'u128', 'usize',
  'f32', 'f64', 'bool', 'char', 'str', 'String', 'Vec', 'Option', 'Result', 'Box', 'Arc', 'Rc',
]);
const KW_KT = new Set([
  'package', 'import', 'fun', 'val', 'var', 'class', 'interface', 'object',
  'data', 'sealed', 'enum', 'annotation', 'open', 'abstract', 'override',
  'private', 'protected', 'internal', 'public', 'companion', 'suspend',
  'inline', 'crossinline', 'noinline', 'reified', 'return', 'if', 'else',
  'when', 'for', 'in', 'while', 'do', 'break', 'continue', 'try', 'catch',
  'finally', 'throw', 'is', 'as', 'this', 'super', 'null', 'true', 'false',
  'typealias', 'by', 'init', 'constructor', 'lateinit', 'const',
]);
const KW_JAVA = new Set([
  'package', 'import', 'class', 'interface', 'enum', 'record', 'extends', 'implements',
  'public', 'private', 'protected', 'static', 'final', 'abstract', 'synchronized',
  'volatile', 'transient', 'native', 'default', 'void', 'return', 'if', 'else',
  'switch', 'case', 'for', 'while', 'do', 'break', 'continue', 'try', 'catch',
  'finally', 'throw', 'throws', 'new', 'this', 'super', 'instanceof', 'true', 'false', 'null',
]);
const KW_C = new Set([
  'auto', 'break', 'case', 'char', 'const', 'continue', 'default', 'do', 'double',
  'else', 'enum', 'extern', 'float', 'for', 'goto', 'if', 'inline', 'int', 'long',
  'register', 'restrict', 'return', 'short', 'signed', 'sizeof', 'static', 'struct',
  'switch', 'typedef', 'union', 'unsigned', 'void', 'volatile', 'while', 'NULL', 'true', 'false',
  'class', 'namespace', 'template', 'typename', 'using', 'public', 'private', 'protected',
  'virtual', 'override', 'final', 'new', 'delete', 'nullptr', 'constexpr', 'noexcept',
  'bool', 'try', 'catch', 'throw', 'operator', 'explicit', 'mutable',
]);
const KW_CS = new Set([
  'namespace', 'using', 'class', 'struct', 'record', 'interface', 'enum', 'public',
  'private', 'protected', 'internal', 'static', 'readonly', 'const', 'virtual',
  'override', 'abstract', 'sealed', 'async', 'await', 'var', 'void', 'return',
  'if', 'else', 'switch', 'case', 'default', 'for', 'foreach', 'in', 'while', 'do',
  'break', 'continue', 'try', 'catch', 'finally', 'throw', 'new', 'this', 'base',
  'is', 'as', 'typeof', 'true', 'false', 'null', 'get', 'set', 'init',
]);
const KW_SWIFT = new Set([
  'import', 'func', 'let', 'var', 'struct', 'class', 'enum', 'protocol', 'extension',
  'init', 'deinit', 'return', 'if', 'else', 'guard', 'switch', 'case', 'default',
  'for', 'in', 'while', 'repeat', 'break', 'continue', 'do', 'try', 'catch', 'throw',
  'throws', 'async', 'await', 'public', 'private', 'internal', 'fileprivate', 'open',
  'static', 'mutating', 'self', 'Self', 'nil', 'true', 'false', 'as', 'is',
]);
const KW_RUBY = new Set([
  'def', 'class', 'module', 'end', 'if', 'elsif', 'else', 'unless', 'case', 'when',
  'for', 'in', 'while', 'until', 'do', 'begin', 'rescue', 'ensure', 'raise', 'return',
  'yield', 'break', 'next', 'require', 'include', 'extend', 'attr_reader', 'attr_writer',
  'attr_accessor', 'true', 'false', 'nil', 'self', 'and', 'or', 'not',
]);
const KW_PHP = new Set([
  'php', 'namespace', 'use', 'class', 'interface', 'trait', 'enum', 'function', 'return',
  'public', 'private', 'protected', 'static', 'final', 'abstract', 'readonly', 'const',
  'if', 'elseif', 'else', 'switch', 'case', 'default', 'match', 'for', 'foreach', 'as',
  'while', 'do', 'break', 'continue', 'try', 'catch', 'finally', 'throw', 'new', 'echo',
  'array', 'true', 'false', 'null', 'isset', 'empty',
]);
const KW_SQL = new Set([
  'SELECT', 'FROM', 'WHERE', 'INSERT', 'INTO', 'VALUES', 'UPDATE', 'SET', 'DELETE',
  'CREATE', 'ALTER', 'DROP', 'TABLE', 'INDEX', 'VIEW', 'DATABASE', 'PRIMARY', 'KEY',
  'FOREIGN', 'REFERENCES', 'JOIN', 'INNER', 'LEFT', 'RIGHT', 'FULL', 'OUTER', 'ON',
  'GROUP', 'BY', 'ORDER', 'ASC', 'DESC', 'HAVING', 'LIMIT', 'OFFSET', 'UNION', 'ALL',
  'DISTINCT', 'AS', 'AND', 'OR', 'NOT', 'IN', 'IS', 'NULL', 'TRUE', 'FALSE', 'LIKE',
  'BETWEEN', 'EXISTS', 'CASE', 'WHEN', 'THEN', 'ELSE', 'END', 'BEGIN', 'COMMIT',
  'ROLLBACK', 'TRANSACTION', 'PRAGMA', 'VACUUM', 'DEFAULT', 'UNIQUE', 'CHECK', 'CONSTRAINT',
  'IF', 'COUNT', 'SUM', 'AVG', 'MIN', 'MAX', 'COALESCE', 'CAST', 'RETURNING',
]);
const KW_DOCKER = new Set([
  'FROM', 'AS', 'RUN', 'CMD', 'LABEL', 'EXPOSE', 'ENV', 'ADD', 'COPY',
  'ENTRYPOINT', 'VOLUME', 'USER', 'WORKDIR', 'ARG', 'ONBUILD', 'STOPSIGNAL', 'HEALTHCHECK', 'SHELL',
]);
const KW_MAKE = new Set([
  'ifeq', 'ifneq', 'ifdef', 'ifndef', 'else', 'endif', 'include', 'export', 'override', 'define', 'endef', 'vpath',
]);

const IMAGE_EXTS = new Set(['.png', '.jpg', '.jpeg', '.gif', '.webp', '.bmp', '.avif', '.svg']);
const VIDEO_EXTS = new Set(['.mp4', '.webm', '.mov', '.m4v', '.ogv', '.ogg']);

function fileExtLower(filePath: string): string {
  const norm = filePath.replace(/\\/g, '/');
  const base = norm.slice(norm.lastIndexOf('/') + 1).toLowerCase();
  const dot = base.lastIndexOf('.');
  return dot >= 0 ? base.slice(dot) : '';
}

export function isImageExtension(filePath: string): boolean {
  return IMAGE_EXTS.has(fileExtLower(filePath));
}

export function isVideoExtension(filePath: string): boolean {
  return VIDEO_EXTS.has(fileExtLower(filePath));
}

export function normalizeSyntaxLang(lang?: string): string {
  let s = (lang ?? '').trim().toLowerCase();
  const stop = s.search(/[\s,;:({]/);
  if (stop > 0) s = s.slice(0, stop);
  s = s.replace(/^\./, '');
  switch (s) {
    case 'sh': case 'bash': case 'zsh': case 'shell': case 'fish': case 'console': case 'shellsession': case 'env': case 'dotenv':
      return 'bash';
    case 'ps1': case 'psm1': case 'powershell': case 'pwsh':
      return 'powershell';
    case 'ts': case 'tsx': case 'typescript': case 'mts': case 'cts':
      return 'typescript';
    case 'js': case 'jsx': case 'javascript': case 'mjs': case 'cjs': case 'node':
      return 'javascript';
    case 'py': case 'python': case 'python3': case 'pyi':
      return 'python';
    case 'go': case 'golang':
      return 'go';
    case 'rs': case 'rust':
      return 'rust';
    case 'kt': case 'kts': case 'kotlin': case 'gradle':
      return 'kotlin';
    case 'java':
      return 'java';
    case 'c': case 'h':
      return 'c';
    case 'cpp': case 'cc': case 'cxx': case 'hpp': case 'hh': case 'hxx': case 'c++':
      return 'cpp';
    case 'cs': case 'csharp': case 'c#':
      return 'csharp';
    case 'swift':
      return 'swift';
    case 'rb': case 'ruby':
      return 'ruby';
    case 'php':
      return 'php';
    case 'sql': case 'sqlite': case 'postgres': case 'postgresql': case 'mysql':
      return 'sql';
    case 'json': case 'jsonc': case 'json5': case 'jsonl':
      return 'json';
    case 'yaml': case 'yml':
      return 'yaml';
    case 'toml':
      return 'toml';
    case 'ini': case 'conf': case 'cfg': case 'properties':
      return 'ini';
    case 'html': case 'htm': case 'xml': case 'svg': case 'xhtml':
      return 'html';
    case 'css': case 'scss': case 'sass': case 'less':
      return 'css';
    case 'dockerfile': case 'docker':
      return 'dockerfile';
    case 'makefile': case 'make': case 'mk':
      return 'makefile';
    case 'diff': case 'patch':
      return 'diff';
    case 'md': case 'markdown':
      return 'markdown';
    case 'txt': case 'plain': case 'plaintext':
      return 'text';
    default:
      return s;
  }
}

export function detectLanguageFromPath(filePath: string): string {
  const norm = filePath.replace(/\\/g, '/');
  const base = norm.slice(norm.lastIndexOf('/') + 1).toLowerCase();
  if (base === 'dockerfile' || base.startsWith('dockerfile.')) return 'dockerfile';
  if (base === 'makefile' || base === 'gnumakefile') return 'makefile';
  if (base === 'cmakelists.txt') return 'cmake';
  if (base === '.bashrc' || base === '.zshrc' || base === '.profile' || base === '.env' || base.startsWith('.env.')) {
    return 'bash';
  }
  const ext = fileExtLower(base).replace(/^\./, '');
  if (!ext) return 'text';
  return normalizeSyntaxLang(ext) || 'text';
}

function isIdentStart(ch: string): boolean {
  const c = ch.charCodeAt(0);
  return (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95;
}

function isIdentPart(ch: string): boolean {
  const c = ch.charCodeAt(0);
  return isIdentStart(ch) || (c >= 48 && c <= 57);
}

function isDigit(ch: string): boolean {
  const c = ch.charCodeAt(0);
  return c >= 48 && c <= 57;
}

function isBashWordPart(ch: string): boolean {
  return isIdentPart(ch) || ch === '-' || ch === '.' || ch === '/' || ch === ':' || ch === '+';
}

function scanQuoted(line: string, start: number, quote: string, allowEscape: boolean): [number, boolean] {
  let i = start + 1;
  while (i < line.length) {
    const ch = line[i];
    if (allowEscape && ch === '\\' && i + 1 < line.length) {
      i += 2;
      continue;
    }
    if (ch === quote) return [i + 1, true];
    i++;
  }
  return [line.length, false];
}

function scanNumber(line: string, start: number): number {
  let i = start;
  if (line[i] === '0' && i + 1 < line.length && /[xXbBoO]/.test(line[i + 1])) {
    i += 2;
    while (i < line.length && isIdentPart(line[i])) i++;
    return i;
  }
  while (i < line.length && (isDigit(line[i]) || line[i] === '_')) i++;
  if (i < line.length && line[i] === '.' && i + 1 < line.length && isDigit(line[i + 1])) {
    i++;
    while (i < line.length && (isDigit(line[i]) || line[i] === '_')) i++;
  }
  if (i < line.length && (line[i] === 'e' || line[i] === 'E')) {
    let j = i + 1;
    if (j < line.length && (line[j] === '+' || line[j] === '-')) j++;
    if (j < line.length && isDigit(line[j])) {
      i = j;
      while (i < line.length && isDigit(line[i])) i++;
    }
  }
  return i;
}

function mergeTokens(tokens: SyntaxToken[]): SyntaxToken[] {
  if (tokens.length <= 1) return tokens;
  const out: SyntaxToken[] = [];
  for (const t of tokens) {
    if (!t.text) continue;
    const prev = out[out.length - 1];
    if (prev && prev.role === t.role) {
      prev.text += t.text;
    } else {
      out.push({ text: t.text, role: t.role });
    }
  }
  return out;
}

function tokenizeDiffLine(line: string): SyntaxToken[] {
  if (
    line.startsWith('diff ') ||
    line.startsWith('index ') ||
    line.startsWith('+++') ||
    line.startsWith('---') ||
    line.startsWith('new file') ||
    line.startsWith('deleted file')
  ) {
    return [{ text: line, role: 'comment' }];
  }
  if (line.startsWith('@@')) {
    const end = line.indexOf('@@', 2);
    if (end >= 0) {
      const split = end + 2;
      return [
        { text: line.slice(0, split), role: 'diffHunk' },
        { text: line.slice(split), role: 'comment' },
      ];
    }
    return [{ text: line, role: 'diffHunk' }];
  }
  if (line.startsWith('+')) return [{ text: line, role: 'diffAdd' }];
  if (line.startsWith('-')) return [{ text: line, role: 'diffDel' }];
  return [{ text: line, role: 'plain' }];
}

function tokenizeBashLine(line: string): SyntaxToken[] {
  const tokens: SyntaxToken[] = [];
  let i = 0;
  let expectCmd = true;
  const n = line.length;

  while (i < n) {
    const ch = line[i];
    if (ch === ' ' || ch === '\t') {
      const s = i;
      while (i < n && (line[i] === ' ' || line[i] === '\t')) i++;
      tokens.push({ text: line.slice(s, i), role: 'plain' });
      continue;
    }
    if (ch === '#' && (i === 0 || line[i - 1] === ' ' || line[i - 1] === '\t' || line[i - 1] === ';')) {
      tokens.push({ text: line.slice(i), role: 'comment' });
      break;
    }
    if (expectCmd && i === 0 && ch === '$' && i + 1 < n && line[i + 1] === ' ') {
      tokens.push({ text: '$', role: 'operator' });
      i++;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === '`') {
      const [end] = scanQuoted(line, i, ch, ch !== "'");
      tokens.push({ text: line.slice(i, end), role: 'string' });
      i = end;
      expectCmd = false;
      continue;
    }
    if (ch === '$') {
      if (i + 1 < n && line[i + 1] === '(') {
        tokens.push({ text: '$(', role: 'operator' });
        i += 2;
        expectCmd = true;
        continue;
      }
      const s = i;
      i++;
      if (i < n && line[i] === '{') {
        i++;
        while (i < n && line[i] !== '}') i++;
        if (i < n) i++;
      } else if (i < n && (isIdentStart(line[i]) || isDigit(line[i]) || '?*@#-!$'.includes(line[i]))) {
        if (isIdentStart(line[i])) {
          while (i < n && isIdentPart(line[i])) i++;
        } else {
          i++;
        }
      }
      tokens.push({ text: line.slice(s, i), role: 'type' });
      expectCmd = false;
      continue;
    }
    if ('|&;<>()'.includes(ch)) {
      const s = i;
      if ((ch === '|' && line[i + 1] === '|') || (ch === '&' && line[i + 1] === '&') || ((ch === '>' || ch === '<') && line[i + 1] === ch)) {
        i += 2;
      } else {
        i++;
      }
      const op = line.slice(s, i);
      tokens.push({ text: op, role: 'operator' });
      if (op === '|' || op === '||' || op === '&&' || op === ';' || op === '(') {
        expectCmd = true;
      }
      continue;
    }
    if (isDigit(ch) && i + 1 < n && (line[i + 1] === '>' || line[i + 1] === '<')) {
      const s = i;
      i += 2;
      if (i < n && line[i] === '&') {
        i++;
        while (i < n && isDigit(line[i])) i++;
      }
      tokens.push({ text: line.slice(s, i), role: 'operator' });
      continue;
    }
    if (ch === '-' && !expectCmd && i + 1 < n && (line[i + 1] === '-' || isIdentStart(line[i + 1]))) {
      const s = i;
      i++;
      while (i < n && (isIdentPart(line[i]) || line[i] === '-')) i++;
      tokens.push({ text: line.slice(s, i), role: 'annotation' });
      continue;
    }
    if (isIdentStart(ch) || ch === '.' || ch === '/') {
      const s = i;
      while (i < n && isBashWordPart(line[i])) i++;
      const word = line.slice(s, i);
      if (i < n && line[i] === '=' && isIdentStart(word[0]) && !/[-./:+]/.test(word)) {
        tokens.push({ text: word, role: 'type' });
        tokens.push({ text: '=', role: 'operator' });
        i++;
        continue;
      }
      if (KW_BASH.has(word)) {
        tokens.push({ text: word, role: 'keyword' });
        expectCmd = ['sudo', 'then', 'do', 'else', 'elif', 'exec', 'eval'].includes(word);
        continue;
      }
      if (expectCmd) {
        tokens.push({ text: word, role: 'function' });
        expectCmd = ['env', 'time', 'nohup', 'command'].includes(word);
        continue;
      }
      tokens.push({ text: word, role: /^\d+$/.test(word) ? 'number' : 'plain' });
      continue;
    }
    if (isDigit(ch)) {
      const end = scanNumber(line, i);
      tokens.push({ text: line.slice(i, end), role: 'number' });
      i = end;
      expectCmd = false;
      continue;
    }
    if (ch === '=' || ch === '\\') {
      tokens.push({ text: ch, role: 'operator' });
      i++;
      continue;
    }
    tokens.push({ text: ch, role: 'plain' });
    i++;
    expectCmd = false;
  }
  return tokens;
}

function tokenizeScalarValue(val: string, hashComment: boolean): SyntaxToken[] {
  const tokens: SyntaxToken[] = [];
  let i = 0;
  const n = val.length;
  while (i < n) {
    const ch = val[i];
    if (ch === ' ' || ch === '\t') {
      const s = i;
      while (i < n && (val[i] === ' ' || val[i] === '\t')) i++;
      tokens.push({ text: val.slice(s, i), role: 'plain' });
      continue;
    }
    if (hashComment && ch === '#' && (i === 0 || val[i - 1] === ' ' || val[i - 1] === '\t')) {
      tokens.push({ text: val.slice(i), role: 'comment' });
      break;
    }
    if (ch === '"' || ch === "'") {
      const [end] = scanQuoted(val, i, ch, ch === '"');
      tokens.push({ text: val.slice(i, end), role: 'string' });
      i = end;
      continue;
    }
    if (isDigit(ch) || (ch === '-' && i + 1 < n && isDigit(val[i + 1]))) {
      const s = i;
      if (ch === '-') i++;
      const end = scanNumber(val, i);
      tokens.push({ text: val.slice(s, end), role: 'number' });
      i = end;
      continue;
    }
    if (isIdentStart(ch)) {
      const s = i;
      while (i < n && (isIdentPart(val[i]) || val[i] === '-')) i++;
      const w = val.slice(s, i);
      tokens.push({
        text: w,
        role: ['true', 'false', 'null', 'none', 'yes', 'no'].includes(w.toLowerCase()) ? 'keyword' : 'string',
      });
      continue;
    }
    if ('{}[],:'.includes(ch)) {
      tokens.push({ text: ch, role: 'operator' });
      i++;
      continue;
    }
    tokens.push({ text: ch, role: 'plain' });
    i++;
  }
  return tokens;
}

function tokenizeJSONLine(line: string, state: LexerState): [SyntaxToken[], LexerState] {
  const tokens: SyntaxToken[] = [];
  let i = 0;
  const n = line.length;
  if (state === 'blockComment') {
    const end = line.indexOf('*/');
    if (end >= 0) {
      tokens.push({ text: line.slice(0, end + 2), role: 'comment' });
      i = end + 2;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'comment' }], 'blockComment'];
    }
  }
  while (i < n) {
    const ch = line[i];
    if (ch === ' ' || ch === '\t') {
      const s = i;
      while (i < n && (line[i] === ' ' || line[i] === '\t')) i++;
      tokens.push({ text: line.slice(s, i), role: 'plain' });
      continue;
    }
    if (ch === '/' && line[i + 1] === '/') {
      tokens.push({ text: line.slice(i), role: 'comment' });
      break;
    }
    if (ch === '/' && line[i + 1] === '*') {
      const end = line.indexOf('*/', i + 2);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 2), role: 'comment' });
        i = end + 2;
        continue;
      }
      tokens.push({ text: line.slice(i), role: 'comment' });
      return [tokens, 'blockComment'];
    }
    if (ch === '"') {
      const [end] = scanQuoted(line, i, '"', true);
      let j = end;
      while (j < n && (line[j] === ' ' || line[j] === '\t')) j++;
      tokens.push({ text: line.slice(i, end), role: line[j] === ':' ? 'function' : 'string' });
      i = end;
      continue;
    }
    if (isDigit(ch) || (ch === '-' && i + 1 < n && isDigit(line[i + 1]))) {
      const s = i;
      if (ch === '-') i++;
      const end = scanNumber(line, i);
      tokens.push({ text: line.slice(s, end), role: 'number' });
      i = end;
      continue;
    }
    if (isIdentStart(ch)) {
      const s = i;
      while (i < n && isIdentPart(line[i])) i++;
      const w = line.slice(s, i);
      tokens.push({ text: w, role: w === 'true' || w === 'false' || w === 'null' ? 'keyword' : 'plain' });
      continue;
    }
    if ('{}[]:,'.includes(ch)) {
      tokens.push({ text: ch, role: 'operator' });
      i++;
      continue;
    }
    tokens.push({ text: ch, role: 'plain' });
    i++;
  }
  return [tokens, state];
}

function findUnquotedColon(s: string): number {
  let quote = '';
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (quote) {
      if (ch === '\\' && quote === '"' && i + 1 < s.length) {
        i++;
        continue;
      }
      if (ch === quote) quote = '';
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      continue;
    }
    if (ch === '#') return -1;
    if (ch === ':' && (i + 1 === s.length || s[i + 1] === ' ' || s[i + 1] === '\t')) return i;
  }
  return -1;
}

function tokenizeYAMLLine(line: string): SyntaxToken[] {
  const trimmed = line.replace(/^[ \t]+/, '');
  const indent = line.slice(0, line.length - trimmed.length);
  const tokens: SyntaxToken[] = indent ? [{ text: indent, role: 'plain' }] : [];
  if (!trimmed) return tokens;
  if (trimmed.startsWith('#')) return [...tokens, { text: trimmed, role: 'comment' }];
  if (trimmed === '---' || trimmed === '...') return [...tokens, { text: trimmed, role: 'keyword' }];
  let rest = trimmed;
  if (rest.startsWith('- ')) {
    tokens.push({ text: '- ', role: 'operator' });
    rest = rest.slice(2);
  }
  const colon = findUnquotedColon(rest);
  if (colon > 0) {
    tokens.push({ text: rest.slice(0, colon), role: 'function' }, { text: ':', role: 'operator' });
    return [...tokens, ...tokenizeScalarValue(rest.slice(colon + 1), true)];
  }
  return [...tokens, ...tokenizeScalarValue(rest, true)];
}

function tokenizeTOMLLine(line: string): SyntaxToken[] {
  const trimmed = line.replace(/^[ \t]+/, '');
  const indent = line.slice(0, line.length - trimmed.length);
  const tokens: SyntaxToken[] = indent ? [{ text: indent, role: 'plain' }] : [];
  if (!trimmed) return tokens;
  if (trimmed.startsWith('#') || trimmed.startsWith(';')) return [...tokens, { text: trimmed, role: 'comment' }];
  if (trimmed.startsWith('[')) {
    const end = trimmed.lastIndexOf(']');
    if (end > 0) {
      tokens.push({ text: trimmed.slice(0, end + 1), role: 'type' });
      if (end + 1 < trimmed.length) tokens.push(...tokenizeScalarValue(trimmed.slice(end + 1), true));
      return tokens;
    }
  }
  const eq = trimmed.indexOf('=');
  if (eq > 0) {
    tokens.push({ text: trimmed.slice(0, eq), role: 'function' }, { text: '=', role: 'operator' });
    return [...tokens, ...tokenizeScalarValue(trimmed.slice(eq + 1), true)];
  }
  return [...tokens, { text: trimmed, role: 'plain' }];
}

function tokenizeHTMLLine(line: string, state: LexerState): [SyntaxToken[], LexerState] {
  const tokens: SyntaxToken[] = [];
  let i = 0;
  const n = line.length;
  if (state === 'htmlComment') {
    const end = line.indexOf('-->');
    if (end >= 0) {
      tokens.push({ text: line.slice(0, end + 3), role: 'comment' });
      i = end + 3;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'comment' }], 'htmlComment'];
    }
  }
  while (i < n) {
    if (line.startsWith('<!--', i)) {
      const end = line.indexOf('-->', i + 4);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 3), role: 'comment' });
        i = end + 3;
        continue;
      }
      tokens.push({ text: line.slice(i), role: 'comment' });
      return [tokens, 'htmlComment'];
    }
    if (line[i] === '<') {
      const s = i;
      i++;
      if (i < n && '/!?'.includes(line[i])) i++;
      while (i < n && (isIdentPart(line[i]) || line[i] === '-' || line[i] === ':')) i++;
      tokens.push({ text: line.slice(s, i), role: 'keyword' });
      while (i < n && line[i] !== '>') {
        const ch = line[i];
        if (ch === ' ' || ch === '\t') {
          const ws = i;
          while (i < n && (line[i] === ' ' || line[i] === '\t')) i++;
          tokens.push({ text: line.slice(ws, i), role: 'plain' });
          continue;
        }
        if (ch === '"' || ch === "'") {
          const [end] = scanQuoted(line, i, ch, true);
          tokens.push({ text: line.slice(i, end), role: 'string' });
          i = end;
          continue;
        }
        if (ch === '=' || ch === '/') {
          tokens.push({ text: ch, role: 'operator' });
          i++;
          continue;
        }
        if (isIdentStart(ch) || ch === '@' || ch === ':') {
          const as = i;
          i++;
          while (i < n && (isIdentPart(line[i]) || line[i] === '-' || line[i] === ':')) i++;
          tokens.push({ text: line.slice(as, i), role: 'annotation' });
          continue;
        }
        tokens.push({ text: ch, role: 'plain' });
        i++;
      }
      if (i < n && line[i] === '>') {
        tokens.push({ text: '>', role: 'keyword' });
        i++;
      }
      continue;
    }
    const s = i;
    while (i < n && line[i] !== '<') i++;
    tokens.push({ text: line.slice(s, i), role: 'plain' });
  }
  return [tokens, state];
}

function tokenizeCSSLine(line: string, state: LexerState): [SyntaxToken[], LexerState] {
  const tokens: SyntaxToken[] = [];
  let i = 0;
  const n = line.length;
  if (state === 'blockComment') {
    const end = line.indexOf('*/');
    if (end >= 0) {
      tokens.push({ text: line.slice(0, end + 2), role: 'comment' });
      i = end + 2;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'comment' }], 'blockComment'];
    }
  }
  while (i < n) {
    const ch = line[i];
    if (ch === '/' && line[i + 1] === '*') {
      const end = line.indexOf('*/', i + 2);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 2), role: 'comment' });
        i = end + 2;
        continue;
      }
      tokens.push({ text: line.slice(i), role: 'comment' });
      return [tokens, 'blockComment'];
    }
    if (ch === '"' || ch === "'") {
      const [end] = scanQuoted(line, i, ch, true);
      tokens.push({ text: line.slice(i, end), role: 'string' });
      i = end;
      continue;
    }
    if (ch === '@') {
      const s = i;
      i++;
      while (i < n && (isIdentPart(line[i]) || line[i] === '-')) i++;
      tokens.push({ text: line.slice(s, i), role: 'annotation' });
      continue;
    }
    if (ch === '#') {
      const s = i;
      i++;
      while (i < n && isIdentPart(line[i])) i++;
      const hexLen = i - s - 1;
      tokens.push({ text: line.slice(s, i), role: [3, 4, 6, 8].includes(hexLen) ? 'number' : 'type' });
      continue;
    }
    if (isDigit(ch)) {
      let end = scanNumber(line, i);
      while (end < n && (isIdentStart(line[end]) || line[end] === '%')) end++;
      tokens.push({ text: line.slice(i, end), role: 'number' });
      i = end;
      continue;
    }
    if (isIdentStart(ch) || (ch === '-' && line[i + 1] === '-')) {
      const s = i;
      i++;
      while (i < n && (isIdentPart(line[i]) || line[i] === '-')) i++;
      let j = i;
      while (j < n && (line[j] === ' ' || line[j] === '\t')) j++;
      tokens.push({
        text: line.slice(s, i),
        role: line[j] === ':' && !line.slice(j).includes('{') ? 'function' : 'plain',
      });
      continue;
    }
    if ('{}:;,()!'.includes(ch)) {
      tokens.push({ text: ch, role: 'operator' });
      i++;
      continue;
    }
    tokens.push({ text: ch, role: 'plain' });
    i++;
  }
  return [tokens, state];
}

function tokenizeSQLLine(line: string, state: LexerState): [SyntaxToken[], LexerState] {
  const tokens: SyntaxToken[] = [];
  let i = 0;
  const n = line.length;
  if (state === 'blockComment') {
    const end = line.indexOf('*/');
    if (end >= 0) {
      tokens.push({ text: line.slice(0, end + 2), role: 'comment' });
      i = end + 2;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'comment' }], 'blockComment'];
    }
  }
  while (i < n) {
    const ch = line[i];
    if (ch === '-' && line[i + 1] === '-') {
      tokens.push({ text: line.slice(i), role: 'comment' });
      break;
    }
    if (ch === '/' && line[i + 1] === '*') {
      const end = line.indexOf('*/', i + 2);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 2), role: 'comment' });
        i = end + 2;
        continue;
      }
      tokens.push({ text: line.slice(i), role: 'comment' });
      return [tokens, 'blockComment'];
    }
    if (ch === "'" || ch === '"' || ch === '`') {
      const [end] = scanQuoted(line, i, ch, true);
      tokens.push({ text: line.slice(i, end), role: 'string' });
      i = end;
      continue;
    }
    if (isDigit(ch)) {
      const end = scanNumber(line, i);
      tokens.push({ text: line.slice(i, end), role: 'number' });
      i = end;
      continue;
    }
    if (isIdentStart(ch)) {
      const s = i;
      while (i < n && isIdentPart(line[i])) i++;
      const w = line.slice(s, i);
      if (KW_SQL.has(w.toUpperCase())) tokens.push({ text: w, role: 'keyword' });
      else if (line[i] === '(') tokens.push({ text: w, role: 'function' });
      else tokens.push({ text: w, role: 'plain' });
      continue;
    }
    if ('=<>!+-*/%,;()'.includes(ch)) {
      tokens.push({ text: ch, role: 'operator' });
      i++;
      continue;
    }
    tokens.push({ text: ch, role: 'plain' });
    i++;
  }
  return [tokens, state];
}

function tokenizeDockerLine(line: string): SyntaxToken[] {
  const trimmed = line.replace(/^[ \t]+/, '');
  const indent = line.slice(0, line.length - trimmed.length);
  const tokens: SyntaxToken[] = indent ? [{ text: indent, role: 'plain' }] : [];
  if (trimmed.startsWith('#')) return [...tokens, { text: trimmed, role: 'comment' }];
  const sp = trimmed.search(/[ \t]/);
  if (sp < 0) {
    return [...tokens, { text: trimmed, role: KW_DOCKER.has(trimmed.toUpperCase()) ? 'keyword' : 'plain' }];
  }
  const first = trimmed.slice(0, sp);
  if (KW_DOCKER.has(first.toUpperCase())) {
    return [...tokens, { text: first, role: 'keyword' }, ...tokenizeBashLine(trimmed.slice(sp))];
  }
  return [...tokens, ...tokenizeBashLine(trimmed)];
}

function tokenizeMakeLine(line: string): SyntaxToken[] {
  const trimmed = line.replace(/^[ \t]+/, '');
  const indent = line.slice(0, line.length - trimmed.length);
  if (trimmed.startsWith('#')) {
    return [...(indent ? [{ text: indent, role: 'plain' as const }] : []), { text: trimmed, role: 'comment' }];
  }
  if (!indent) {
    const colon = line.indexOf(':');
    if (colon > 0 && !line.startsWith('.') && line[colon + 1] !== '=') {
      return [
        { text: line.slice(0, colon), role: 'function' },
        { text: ':', role: 'operator' },
        ...tokenizeBashLine(line.slice(colon + 1)),
      ];
    }
    const first = line.trim().split(/\s+/)[0];
    if (first && KW_MAKE.has(first)) {
      return [{ text: line, role: 'keyword' }];
    }
  }
  return tokenizeBashLine(line);
}

function langConfig(lang: string): { kw: Set<string>; types: Set<string> | null; hashComment: boolean; hasBacktick: boolean } {
  switch (lang) {
    case 'go': return { kw: KW_GO, types: TYPES_GO, hashComment: false, hasBacktick: true };
    case 'typescript':
    case 'javascript': return { kw: KW_JS, types: TYPES_JS, hashComment: false, hasBacktick: true };
    case 'python': return { kw: KW_PY, types: TYPES_PY, hashComment: true, hasBacktick: false };
    case 'rust': return { kw: KW_RUST, types: TYPES_RUST, hashComment: false, hasBacktick: false };
    case 'kotlin': return { kw: KW_KT, types: null, hashComment: false, hasBacktick: false };
    case 'java': return { kw: KW_JAVA, types: null, hashComment: false, hasBacktick: false };
    case 'c':
    case 'cpp': return { kw: KW_C, types: null, hashComment: false, hasBacktick: false };
    case 'csharp': return { kw: KW_CS, types: null, hashComment: false, hasBacktick: false };
    case 'swift': return { kw: KW_SWIFT, types: null, hashComment: false, hasBacktick: false };
    case 'ruby': return { kw: KW_RUBY, types: null, hashComment: true, hasBacktick: true };
    case 'php': return { kw: KW_PHP, types: null, hashComment: true, hasBacktick: true };
    case 'powershell': return { kw: KW_PS, types: null, hashComment: true, hasBacktick: false };
    case 'cmake': return { kw: new Set(['cmake_minimum_required', 'project', 'add_executable', 'add_library', 'target_link_libraries', 'set', 'if', 'else', 'endif', 'foreach', 'endforeach', 'find_package', 'include', 'install']), types: null, hashComment: true, hasBacktick: false };
    default: return { kw: KW_JS, types: TYPES_JS, hashComment: false, hasBacktick: true };
  }
}

function tokenizeCLikeLine(line: string, lang: string, state: LexerState): [SyntaxToken[], LexerState] {
  const { kw, types, hashComment, hasBacktick } = langConfig(lang);
  const tokens: SyntaxToken[] = [];
  let i = 0;
  const n = line.length;

  if (state === 'blockComment') {
    const end = line.indexOf('*/');
    if (end >= 0) {
      tokens.push({ text: line.slice(0, end + 2), role: 'comment' });
      i = end + 2;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'comment' }], 'blockComment'];
    }
  } else if (state === 'tripleDouble') {
    const end = line.indexOf('"""');
    if (end >= 0) {
      tokens.push({ text: line.slice(0, end + 3), role: 'string' });
      i = end + 3;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'string' }], 'tripleDouble'];
    }
  } else if (state === 'tripleSingle') {
    const end = line.indexOf("'''");
    if (end >= 0) {
      tokens.push({ text: line.slice(0, end + 3), role: 'string' });
      i = end + 3;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'string' }], 'tripleSingle'];
    }
  } else if (state === 'backtickStr') {
    const [end, closed] = scanQuoted(line, -1, '`', lang !== 'go');
    if (closed) {
      tokens.push({ text: line.slice(0, end), role: 'string' });
      i = end;
      state = 'normal';
    } else {
      return [[{ text: line, role: 'string' }], 'backtickStr'];
    }
  }

  while (i < n) {
    const ch = line[i];
    if (ch === ' ' || ch === '\t') {
      const s = i;
      while (i < n && (line[i] === ' ' || line[i] === '\t')) i++;
      tokens.push({ text: line.slice(s, i), role: 'plain' });
      continue;
    }
    if (ch === '/' && line[i + 1] === '/') {
      tokens.push({ text: line.slice(i), role: 'comment' });
      break;
    }
    if (ch === '/' && line[i + 1] === '*') {
      const end = line.indexOf('*/', i + 2);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 2), role: 'comment' });
        i = end + 2;
        continue;
      }
      tokens.push({ text: line.slice(i), role: 'comment' });
      return [tokens, 'blockComment'];
    }
    if (hashComment && ch === '#') {
      tokens.push({ text: line.slice(i), role: 'comment' });
      break;
    }
    if (ch === '#' && (lang === 'c' || lang === 'cpp')) {
      const s = i;
      i++;
      while (i < n && isIdentPart(line[i])) i++;
      tokens.push({ text: line.slice(s, i), role: 'annotation' });
      continue;
    }
    if (ch === '#' && lang === 'rust' && (line[i + 1] === '[' || line[i + 1] === '!')) {
      const end = line.indexOf(']', i);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 1), role: 'annotation' });
        i = end + 1;
        continue;
      }
    }
    if (ch === '@' && i + 1 < n && isIdentStart(line[i + 1])) {
      const s = i;
      i++;
      while (i < n && (isIdentPart(line[i]) || line[i] === '.')) i++;
      tokens.push({ text: line.slice(s, i), role: 'annotation' });
      continue;
    }
    if (lang === 'python' && line.startsWith('"""', i)) {
      const end = line.indexOf('"""', i + 3);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 3), role: 'string' });
        i = end + 3;
        continue;
      }
      tokens.push({ text: line.slice(i), role: 'string' });
      return [tokens, 'tripleDouble'];
    }
    if (lang === 'python' && line.startsWith("'''", i)) {
      const end = line.indexOf("'''", i + 3);
      if (end >= 0) {
        tokens.push({ text: line.slice(i, end + 3), role: 'string' });
        i = end + 3;
        continue;
      }
      tokens.push({ text: line.slice(i), role: 'string' });
      return [tokens, 'tripleSingle'];
    }
    if (ch === '"' || ch === "'") {
      if (lang === 'rust' && ch === "'" && i + 1 < n && isIdentStart(line[i + 1]) && line[i + 2] !== "'") {
        const s = i;
        i++;
        while (i < n && isIdentPart(line[i])) i++;
        tokens.push({ text: line.slice(s, i), role: 'annotation' });
        continue;
      }
      const [end] = scanQuoted(line, i, ch, true);
      tokens.push({ text: line.slice(i, end), role: 'string' });
      i = end;
      continue;
    }
    if (hasBacktick && ch === '`') {
      const [end, closed] = scanQuoted(line, i, '`', lang !== 'go');
      tokens.push({ text: line.slice(i, end), role: 'string' });
      if (!closed) return [tokens, 'backtickStr'];
      i = end;
      continue;
    }
    if (isDigit(ch)) {
      const end = scanNumber(line, i);
      tokens.push({ text: line.slice(i, end), role: 'number' });
      i = end;
      continue;
    }
    if (ch === '$' && (lang === 'php' || lang === 'powershell') && i + 1 < n && isIdentStart(line[i + 1])) {
      const s = i;
      i++;
      while (i < n && isIdentPart(line[i])) i++;
      tokens.push({ text: line.slice(s, i), role: 'type' });
      continue;
    }
    if (isIdentStart(ch)) {
      const s = i;
      while (i < n && isIdentPart(line[i])) i++;
      const w = line.slice(s, i);
      if (kw.has(w)) tokens.push({ text: w, role: 'keyword' });
      else if (types && types.has(w)) tokens.push({ text: w, role: 'type' });
      else if (line[i] === '(') tokens.push({ text: w, role: 'function' });
      else if (w.length > 1 && w[0] >= 'A' && w[0] <= 'Z' && w.toUpperCase() !== w) tokens.push({ text: w, role: 'type' });
      else tokens.push({ text: w, role: 'plain' });
      continue;
    }
    if ('=+-*/%&|!<>^~?:;.,'.includes(ch)) {
      const s = i;
      while (i < n && '=+-*/%&|!<>^~?:'.includes(line[i]) && i - s < 3) i++;
      if (i === s) i++;
      tokens.push({ text: line.slice(s, i), role: 'operator' });
      continue;
    }
    tokens.push({ text: ch, role: 'plain' });
    i++;
  }
  return [tokens, state];
}

function tokenizeLineStateful(line: string, normLang: string, state: LexerState): [SyntaxToken[], LexerState] {
  if (!line) return [[{ text: '', role: 'plain' }], state];
  if (normLang === 'text' || !normLang) return [[{ text: line, role: 'plain' }], state];
  switch (normLang) {
    case 'diff': return [tokenizeDiffLine(line), 'normal'];
    case 'bash': return [tokenizeBashLine(line), 'normal'];
    case 'json': return tokenizeJSONLine(line, state);
    case 'yaml': return [tokenizeYAMLLine(line), 'normal'];
    case 'toml':
    case 'ini': return [tokenizeTOMLLine(line), 'normal'];
    case 'html': return tokenizeHTMLLine(line, state);
    case 'css': return tokenizeCSSLine(line, state);
    case 'sql': return tokenizeSQLLine(line, state);
    case 'dockerfile': return [tokenizeDockerLine(line), 'normal'];
    case 'makefile': return [tokenizeMakeLine(line), 'normal'];
    case 'markdown': {
      const t = line.replace(/^[ \t]+/, '');
      if (t.startsWith('#')) return [[{ text: line, role: 'keyword' }], 'normal'];
      if (t.startsWith('- ') || t.startsWith('* ') || t.startsWith('> ')) {
        const prefixLen = line.length - t.length + 2;
        return [[{ text: line.slice(0, prefixLen), role: 'operator' }, { text: t.slice(2), role: 'plain' }], 'normal'];
      }
      return [[{ text: line, role: 'plain' }], 'normal'];
    }
    default: return tokenizeCLikeLine(line, normLang, state);
  }
}

export function tokenizeCode(code: string, lang?: string): SyntaxToken[][] {
  const normLang = normalizeSyntaxLang(lang);
  const lines = code.split('\n');
  let state: LexerState = 'normal';
  return lines.map((line) => {
    if (line.length > MAX_LINE_LEN) {
      return [{ text: line, role: 'plain' }];
    }
    const [tokens, nextState] = tokenizeLineStateful(line, normLang, state);
    state = nextState;
    return mergeTokens(tokens);
  });
}

export function tokenizeCodeLine(line: string, lang?: string): SyntaxToken[] {
  const normLang = normalizeSyntaxLang(lang);
  if (line.length > MAX_LINE_LEN) return [{ text: line, role: 'plain' }];
  const [tokens] = tokenizeLineStateful(line, normLang, 'normal');
  return mergeTokens(tokens);
}

export function roleColorVar(role: SyntaxRole): string | undefined {
  switch (role) {
    case 'keyword': return 'var(--mx-syn-keyword)';
    case 'string': return 'var(--mx-syn-string)';
    case 'number': return 'var(--mx-syn-number)';
    case 'comment': return 'var(--mx-syn-comment)';
    case 'type': return 'var(--mx-syn-type)';
    case 'function': return 'var(--mx-syn-function)';
    case 'annotation': return 'var(--mx-syn-annotation)';
    case 'operator': return 'var(--mx-syn-operator)';
    case 'diffAdd': return 'var(--mx-syn-diff-add)';
    case 'diffDel': return 'var(--mx-syn-diff-del)';
    case 'diffHunk': return 'var(--mx-syn-diff-hunk)';
    default: return undefined;
  }
}
