package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type syntaxTokenKind uint8

const (
	tokPlain syntaxTokenKind = iota
	tokKeyword
	tokString
	tokNumber
	tokComment
	tokType
	tokFunc
	tokAttr
	tokOp
	tokDiffAdd
	tokDiffDel
	tokDiffHunk
)

type syntaxSpan struct {
	Text string
	Kind syntaxTokenKind
}

const maxHighlightLineBytes = 8192

type lexerState uint8

const (
	stateNormal lexerState = iota
	stateBlockComment
	stateHTMLComment
	stateTripleDouble
	stateTripleSingle
	stateBacktickStr
)

func normalizeSyntaxLang(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexAny(s, " \t,;:({"); idx > 0 {
		s = s[:idx]
	}
	s = strings.TrimPrefix(s, ".")
	switch s {
	case "sh", "bash", "zsh", "shell", "fish", "console", "shellsession", "env", "dotenv":
		return "bash"
	case "ps1", "psm1", "powershell", "pwsh":
		return "powershell"
	case "ts", "tsx", "typescript", "mts", "cts":
		return "typescript"
	case "js", "jsx", "javascript", "mjs", "cjs", "node":
		return "javascript"
	case "py", "python", "python3", "pyi":
		return "python"
	case "go", "golang":
		return "go"
	case "rs", "rust":
		return "rust"
	case "kt", "kts", "kotlin":
		return "kotlin"
	case "java":
		return "java"
	case "c", "h":
		return "c"
	case "cpp", "cc", "cxx", "hpp", "hh", "hxx", "c++":
		return "cpp"
	case "cs", "csharp", "c#":
		return "csharp"
	case "swift":
		return "swift"
	case "rb", "ruby":
		return "ruby"
	case "php":
		return "php"
	case "sql", "sqlite", "postgres", "postgresql", "mysql":
		return "sql"
	case "json", "jsonc", "json5", "jsonl":
		return "json"
	case "yaml", "yml":
		return "yaml"
	case "toml":
		return "toml"
	case "ini", "conf", "cfg", "properties":
		return "ini"
	case "html", "htm", "xml", "svg", "xhtml":
		return "html"
	case "css", "scss", "sass", "less":
		return "css"
	case "dockerfile", "docker":
		return "dockerfile"
	case "makefile", "make", "mk":
		return "makefile"
	case "diff", "patch":
		return "diff"
	case "md", "markdown":
		return "markdown"
	case "txt", "plain", "plaintext", "text":
		return "text"
	default:
		return s
	}
}

func makeWordSet(words ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

var (
	kwBash = makeWordSet(
		"if", "then", "else", "elif", "fi", "for", "in", "do", "done",
		"while", "until", "case", "esac", "function", "select", "export",
		"local", "readonly", "unset", "return", "exit", "break", "continue",
		"sudo", "echo", "printf", "cd", "set", "source", "eval", "exec",
		"trap", "shift", "test", "true", "false", "declare", "typeset", "read",
	)
	kwPowerShell = makeWordSet(
		"if", "elseif", "else", "switch", "for", "foreach", "in", "while",
		"do", "until", "function", "param", "return", "break", "continue",
		"try", "catch", "finally", "throw", "begin", "process", "end",
		"class", "enum", "using", "true", "false", "null",
	)
	kwGo = makeWordSet(
		"package", "import", "func", "var", "const", "type", "struct", "interface",
		"map", "chan", "go", "defer", "return", "if", "else", "for", "range",
		"switch", "case", "default", "select", "break", "continue", "fallthrough",
		"goto", "true", "false", "nil", "iota",
	)
	kwGoTypes = makeWordSet(
		"string", "bool", "byte", "rune", "error", "any", "comparable",
		"int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"float32", "float64", "complex64", "complex128",
	)
	kwJS = makeWordSet(
		"import", "export", "from", "default", "const", "let", "var", "function",
		"return", "async", "await", "if", "else", "for", "while", "do", "switch",
		"case", "break", "continue", "try", "catch", "finally", "throw", "new",
		"class", "extends", "implements", "interface", "type", "enum", "namespace",
		"public", "private", "protected", "readonly", "static", "abstract", "override",
		"typeof", "instanceof", "keyof", "in", "of", "as", "is", "void", "delete",
		"yield", "super", "this", "true", "false", "null", "undefined", "NaN", "Infinity",
		"satisfies", "declare", "module",
	)
	kwJSTypes = makeWordSet("string", "number", "boolean", "bigint", "symbol", "object", "unknown", "never", "any")
	kwPython  = makeWordSet(
		"def", "class", "import", "from", "as", "return", "yield", "async", "await",
		"if", "elif", "else", "for", "in", "while", "break", "continue", "pass",
		"try", "except", "finally", "raise", "with", "lambda", "global", "nonlocal",
		"assert", "del", "and", "or", "not", "is", "match", "case",
		"True", "False", "None",
	)
	kwPyTypes = makeWordSet("int", "float", "str", "bytes", "bool", "list", "dict", "set", "tuple", "object", "type")
	kwRust    = makeWordSet(
		"fn", "let", "mut", "const", "static", "struct", "enum", "trait", "impl",
		"pub", "crate", "super", "self", "Self", "use", "mod", "where", "type",
		"as", "in", "for", "while", "loop", "if", "else", "match", "return",
		"break", "continue", "move", "async", "await", "unsafe", "extern", "dyn",
		"ref", "true", "false",
	)
	kwRustTypes = makeWordSet(
		"i8", "i16", "i32", "i64", "i128", "isize",
		"u8", "u16", "u32", "u64", "u128", "usize",
		"f32", "f64", "bool", "char", "str", "String", "Vec", "Option", "Result", "Box", "Arc", "Rc",
	)
	kwKotlin = makeWordSet(
		"package", "import", "fun", "val", "var", "class", "interface", "object",
		"data", "sealed", "enum", "annotation", "open", "abstract", "override",
		"private", "protected", "internal", "public", "companion", "suspend",
		"inline", "crossinline", "noinline", "reified", "return", "if", "else",
		"when", "for", "in", "while", "do", "break", "continue", "try", "catch",
		"finally", "throw", "is", "as", "this", "super", "null", "true", "false",
		"typealias", "by", "init", "constructor", "lateinit", "const",
	)
	kwJava = makeWordSet(
		"package", "import", "class", "interface", "enum", "record", "extends", "implements",
		"public", "private", "protected", "static", "final", "abstract", "synchronized",
		"volatile", "transient", "native", "default", "void", "return", "if", "else",
		"switch", "case", "for", "while", "do", "break", "continue", "try", "catch",
		"finally", "throw", "throws", "new", "this", "super", "instanceof", "true", "false", "null",
	)
	kwC = makeWordSet(
		"auto", "break", "case", "char", "const", "continue", "default", "do", "double",
		"else", "enum", "extern", "float", "for", "goto", "if", "inline", "int", "long",
		"register", "restrict", "return", "short", "signed", "sizeof", "static", "struct",
		"switch", "typedef", "union", "unsigned", "void", "volatile", "while", "NULL", "true", "false",
		"class", "namespace", "template", "typename", "using", "public", "private", "protected",
		"virtual", "override", "final", "new", "delete", "nullptr", "constexpr", "noexcept",
		"bool", "try", "catch", "throw", "operator", "explicit", "mutable",
	)
	kwCSharp = makeWordSet(
		"namespace", "using", "class", "struct", "record", "interface", "enum", "public",
		"private", "protected", "internal", "static", "readonly", "const", "virtual",
		"override", "abstract", "sealed", "async", "await", "var", "void", "return",
		"if", "else", "switch", "case", "default", "for", "foreach", "in", "while", "do",
		"break", "continue", "try", "catch", "finally", "throw", "new", "this", "base",
		"is", "as", "typeof", "true", "false", "null", "get", "set", "init",
	)
	kwSwift = makeWordSet(
		"import", "func", "let", "var", "struct", "class", "enum", "protocol", "extension",
		"init", "deinit", "return", "if", "else", "guard", "switch", "case", "default",
		"for", "in", "while", "repeat", "break", "continue", "do", "try", "catch", "throw",
		"throws", "async", "await", "public", "private", "internal", "fileprivate", "open",
		"static", "mutating", "self", "Self", "nil", "true", "false", "as", "is",
	)
	kwRuby = makeWordSet(
		"def", "class", "module", "end", "if", "elsif", "else", "unless", "case", "when",
		"for", "in", "while", "until", "do", "begin", "rescue", "ensure", "raise", "return",
		"yield", "break", "next", "require", "include", "extend", "attr_reader", "attr_writer",
		"attr_accessor", "true", "false", "nil", "self", "and", "or", "not",
	)
	kwPHP = makeWordSet(
		"php", "namespace", "use", "class", "interface", "trait", "enum", "function", "return",
		"public", "private", "protected", "static", "final", "abstract", "readonly", "const",
		"if", "elseif", "else", "switch", "case", "default", "match", "for", "foreach", "as",
		"while", "do", "break", "continue", "try", "catch", "finally", "throw", "new", "echo",
		"array", "true", "false", "null", "isset", "empty",
	)
	kwSQL = makeWordSet(
		"SELECT", "FROM", "WHERE", "INSERT", "INTO", "VALUES", "UPDATE", "SET", "DELETE",
		"CREATE", "ALTER", "DROP", "TABLE", "INDEX", "VIEW", "DATABASE", "PRIMARY", "KEY",
		"FOREIGN", "REFERENCES", "JOIN", "INNER", "LEFT", "RIGHT", "FULL", "OUTER", "ON",
		"GROUP", "BY", "ORDER", "ASC", "DESC", "HAVING", "LIMIT", "OFFSET", "UNION", "ALL",
		"DISTINCT", "AS", "AND", "OR", "NOT", "IN", "IS", "NULL", "TRUE", "FALSE", "LIKE",
		"BETWEEN", "EXISTS", "CASE", "WHEN", "THEN", "ELSE", "END", "BEGIN", "COMMIT",
		"ROLLBACK", "TRANSACTION", "PRAGMA", "VACUUM", "DEFAULT", "UNIQUE", "CHECK", "CONSTRAINT",
		"IF", "COUNT", "SUM", "AVG", "MIN", "MAX", "COALESCE", "CAST", "RETURNING",
	)
	kwDocker = makeWordSet(
		"FROM", "AS", "RUN", "CMD", "LABEL", "EXPOSE", "ENV", "ADD", "COPY",
		"ENTRYPOINT", "VOLUME", "USER", "WORKDIR", "ARG", "ONBUILD", "STOPSIGNAL",
		"HEALTHCHECK", "SHELL",
	)
	kwMake = makeWordSet(
		"ifeq", "ifneq", "ifdef", "ifndef", "else", "endif", "include", "export",
		"override", "define", "endef", "vpath",
	)
)

func highlightCodeLines(lines []string, rawLang string) [][]syntaxSpan {
	lang := normalizeSyntaxLang(rawLang)
	out := make([][]syntaxSpan, len(lines))
	state := stateNormal
	for i, line := range lines {
		if len(line) > maxHighlightLineBytes {
			out[i] = []syntaxSpan{{Text: line, Kind: tokPlain}}
			continue
		}
		var spans []syntaxSpan
		spans, state = tokenizeLineStateful(line, lang, state)
		out[i] = mergeAdjacentSpans(spans)
	}
	return out
}

func mergeAdjacentSpans(spans []syntaxSpan) []syntaxSpan {
	if len(spans) <= 1 {
		return spans
	}
	merged := spans[:0]
	for _, s := range spans {
		if s.Text == "" {
			continue
		}
		if len(merged) > 0 && merged[len(merged)-1].Kind == s.Kind {
			merged[len(merged)-1].Text += s.Text
		} else {
			merged = append(merged, s)
		}
	}
	return merged
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

func isBashWordPart(b byte) bool {
	return isIdentPart(b) || b == '-' || b == '.' || b == '/' || b == ':' || b == '+'
}

func scanQuoted(line string, start int, quote byte, allowEscape bool) (int, bool) {
	i := start + 1
	for i < len(line) {
		ch := line[i]
		if allowEscape && ch == '\\' && i+1 < len(line) {
			i += 2
			continue
		}
		if ch == quote {
			return i + 1, true
		}
		i++
	}
	return len(line), false
}

func scanNumber(line string, start int) int {
	i := start
	if line[i] == '0' && i+1 < len(line) {
		next := line[i+1]
		if next == 'x' || next == 'X' || next == 'b' || next == 'B' || next == 'o' || next == 'O' {
			i += 2
			for i < len(line) && (isIdentPart(line[i])) {
				i++
			}
			return i
		}
	}
	for i < len(line) && ((line[i] >= '0' && line[i] <= '9') || line[i] == '_') {
		i++
	}
	if i < len(line) && line[i] == '.' && i+1 < len(line) && line[i+1] >= '0' && line[i+1] <= '9' {
		i++
		for i < len(line) && ((line[i] >= '0' && line[i] <= '9') || line[i] == '_') {
			i++
		}
	}
	if i < len(line) && (line[i] == 'e' || line[i] == 'E') {
		j := i + 1
		if j < len(line) && (line[j] == '+' || line[j] == '-') {
			j++
		}
		if j < len(line) && line[j] >= '0' && line[j] <= '9' {
			i = j
			for i < len(line) && line[i] >= '0' && line[i] <= '9' {
				i++
			}
		}
	}
	return i
}

func tokenizeLineStateful(line, lang string, state lexerState) ([]syntaxSpan, lexerState) {
	if line == "" || lang == "" || lang == "text" {
		return []syntaxSpan{{Text: line, Kind: tokPlain}}, state
	}
	switch lang {
	case "diff":
		return tokenizeDiffLine(line), stateNormal
	case "bash":
		return tokenizeBashLine(line), stateNormal
	case "json":
		return tokenizeJSONLine(line, state)
	case "yaml":
		return tokenizeYAMLLine(line), stateNormal
	case "toml", "ini":
		return tokenizeTOMLLine(line), stateNormal
	case "html":
		return tokenizeHTMLLine(line, state)
	case "css":
		return tokenizeCSSLine(line, state)
	case "sql":
		return tokenizeSQLLine(line, state)
	case "dockerfile":
		return tokenizeDockerLine(line), stateNormal
	case "makefile":
		return tokenizeMakeLine(line), stateNormal
	case "markdown":
		return tokenizeMarkdownCodeLine(line), stateNormal
	default:
		return tokenizeCLikeLine(line, lang, state)
	}
}

func tokenizeDiffLine(line string) []syntaxSpan {
	switch {
	case strings.HasPrefix(line, "diff "), strings.HasPrefix(line, "index "),
		strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"),
		strings.HasPrefix(line, "new file"), strings.HasPrefix(line, "deleted file"):
		return []syntaxSpan{{Text: line, Kind: tokComment}}
	case strings.HasPrefix(line, "@@"):
		if end := strings.Index(line[2:], "@@"); end >= 0 {
			split := 2 + end + 2
			return []syntaxSpan{
				{Text: line[:split], Kind: tokDiffHunk},
				{Text: line[split:], Kind: tokComment},
			}
		}
		return []syntaxSpan{{Text: line, Kind: tokDiffHunk}}
	case strings.HasPrefix(line, "+"):
		return []syntaxSpan{{Text: line, Kind: tokDiffAdd}}
	case strings.HasPrefix(line, "-"):
		return []syntaxSpan{{Text: line, Kind: tokDiffDel}}
	default:
		return []syntaxSpan{{Text: line, Kind: tokPlain}}
	}
}

func tokenizeBashLine(line string) []syntaxSpan {
	var spans []syntaxSpan
	i := 0
	expectCmd := true
	n := len(line)

	for i < n {
		ch := line[i]
		// Whitespace
		if ch == ' ' || ch == '\t' {
			start := i
			for i < n && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[start:i], Kind: tokPlain})
			continue
		}
		// Comment (# at start or preceded by whitespace)
		if ch == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t' || line[i-1] == ';') {
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			break
		}
		// Prompt prefix like "$ "
		if expectCmd && i == 0 && ch == '$' && i+1 < n && line[i+1] == ' ' {
			spans = append(spans, syntaxSpan{Text: "$", Kind: tokOp})
			i++
			continue
		}
		// Quoted strings
		if ch == '"' || ch == '\'' || ch == '`' {
			end, _ := scanQuoted(line, i, ch, ch != '\'')
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokString})
			i = end
			expectCmd = false
			continue
		}
		// Variables $VAR / ${VAR} / $(...) / $1
		if ch == '$' {
			if i+1 < n && line[i+1] == '(' {
				spans = append(spans, syntaxSpan{Text: "$(", Kind: tokOp})
				i += 2
				expectCmd = true
				continue
			}
			start := i
			i++
			if i < n && line[i] == '{' {
				i++
				for i < n && line[i] != '}' {
					i++
				}
				if i < n {
					i++
				}
			} else if i < n && (isIdentStart(line[i]) || (line[i] >= '0' && line[i] <= '9') || strings.IndexByte("?*@#-!$", line[i]) >= 0) {
				if isIdentStart(line[i]) {
					for i < n && isIdentPart(line[i]) {
						i++
					}
				} else {
					i++
				}
			}
			spans = append(spans, syntaxSpan{Text: line[start:i], Kind: tokType})
			expectCmd = false
			continue
		}
		// Shell operators & redirects
		if ch == '|' || ch == '&' || ch == ';' || ch == '<' || ch == '>' || ch == '(' || ch == ')' {
			start := i
			if ch == '|' && i+1 < n && line[i+1] == '|' {
				i += 2
			} else if ch == '&' && i+1 < n && line[i+1] == '&' {
				i += 2
			} else if (ch == '>' || ch == '<') && i+1 < n && line[i+1] == ch {
				i += 2
			} else {
				i++
			}
			op := line[start:i]
			spans = append(spans, syntaxSpan{Text: op, Kind: tokOp})
			if op == "|" || op == "||" || op == "&&" || op == ";" || op == "(" {
				expectCmd = true
			}
			continue
		}
		// Redirect like 2>&1
		if ch >= '0' && ch <= '9' && i+1 < n && (line[i+1] == '>' || line[i+1] == '<') {
			start := i
			i += 2
			if i < n && line[i] == '&' {
				i++
				for i < n && line[i] >= '0' && line[i] <= '9' {
					i++
				}
			}
			spans = append(spans, syntaxSpan{Text: line[start:i], Kind: tokOp})
			continue
		}
		// Flags --long / -f
		if ch == '-' && !expectCmd && i+1 < n && (line[i+1] == '-' || isIdentStart(line[i+1])) {
			start := i
			i++
			for i < n && (isIdentPart(line[i]) || line[i] == '-') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[start:i], Kind: tokAttr})
			continue
		}
		// Assignment key=value before command
		if isIdentStart(ch) || ch == '.' || ch == '/' {
			start := i
			for i < n && isBashWordPart(line[i]) {
				i++
			}
			word := line[start:i]
			if i < n && line[i] == '=' && isIdentStart(word[0]) && !strings.ContainsAny(word, "-./:+") {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokType})
				spans = append(spans, syntaxSpan{Text: "=", Kind: tokOp})
				i++
				continue
			}
			if _, isKW := kwBash[word]; isKW {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokKeyword})
				expectCmd = word == "sudo" || word == "then" || word == "do" || word == "else" || word == "elif" || word == "exec" || word == "eval"
				continue
			}
			if expectCmd {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokFunc})
				expectCmd = word == "env" || word == "time" || word == "nohup" || word == "command"
				continue
			}
			// Pure numeric token
			if isAllDigits(word) {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokNumber})
			} else {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokPlain})
			}
			continue
		}
		if ch >= '0' && ch <= '9' {
			end := scanNumber(line, i)
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokNumber})
			i = end
			expectCmd = false
			continue
		}
		if ch == '=' || ch == '\\' {
			spans = append(spans, syntaxSpan{Text: string(ch), Kind: tokOp})
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		spans = append(spans, syntaxSpan{Text: line[i : i+size], Kind: tokPlain})
		i += size
		expectCmd = false
	}
	return spans
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func tokenizeJSONLine(line string, state lexerState) ([]syntaxSpan, lexerState) {
	var spans []syntaxSpan
	i := 0
	n := len(line)
	if state == stateBlockComment {
		if end := strings.Index(line, "*/"); end >= 0 {
			spans = append(spans, syntaxSpan{Text: line[:end+2], Kind: tokComment})
			i = end + 2
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokComment}}, stateBlockComment
		}
	}
	for i < n {
		ch := line[i]
		if ch == ' ' || ch == '\t' {
			start := i
			for i < n && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[start:i], Kind: tokPlain})
			continue
		}
		if ch == '/' && i+1 < n && line[i+1] == '/' {
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			break
		}
		if ch == '/' && i+1 < n && line[i+1] == '*' {
			if end := strings.Index(line[i+2:], "*/"); end >= 0 {
				spans = append(spans, syntaxSpan{Text: line[i : i+2+end+2], Kind: tokComment})
				i += 2 + end + 2
				continue
			}
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			return spans, stateBlockComment
		}
		if ch == '"' {
			end, _ := scanQuoted(line, i, '"', true)
			j := end
			for j < n && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			kind := tokString
			if j < n && line[j] == ':' {
				kind = tokFunc
			}
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: kind})
			i = end
			continue
		}
		if (ch >= '0' && ch <= '9') || (ch == '-' && i+1 < n && line[i+1] >= '0' && line[i+1] <= '9') {
			start := i
			if ch == '-' {
				i++
			}
			end := scanNumber(line, i)
			spans = append(spans, syntaxSpan{Text: line[start:end], Kind: tokNumber})
			i = end
			continue
		}
		if isIdentStart(ch) {
			start := i
			for i < n && isIdentPart(line[i]) {
				i++
			}
			word := line[start:i]
			if word == "true" || word == "false" || word == "null" {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokKeyword})
			} else {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokPlain})
			}
			continue
		}
		if strings.IndexByte("{}[]:,", ch) >= 0 {
			spans = append(spans, syntaxSpan{Text: string(ch), Kind: tokOp})
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		spans = append(spans, syntaxSpan{Text: line[i : i+size], Kind: tokPlain})
		i += size
	}
	return spans, state
}

func tokenizeYAMLLine(line string) []syntaxSpan {
	trimmed := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(trimmed)]
	var spans []syntaxSpan
	if indent != "" {
		spans = append(spans, syntaxSpan{Text: indent, Kind: tokPlain})
	}
	if trimmed == "" {
		return spans
	}
	if strings.HasPrefix(trimmed, "#") {
		return append(spans, syntaxSpan{Text: trimmed, Kind: tokComment})
	}
	if trimmed == "---" || trimmed == "..." {
		return append(spans, syntaxSpan{Text: trimmed, Kind: tokKeyword})
	}
	rest := trimmed
	if strings.HasPrefix(rest, "- ") {
		spans = append(spans, syntaxSpan{Text: "- ", Kind: tokOp})
		rest = rest[2:]
	}
	if colon := findUnquotedColon(rest); colon > 0 {
		spans = append(spans,
			syntaxSpan{Text: rest[:colon], Kind: tokFunc},
			syntaxSpan{Text: ":", Kind: tokOp},
		)
		val := rest[colon+1:]
		return append(spans, tokenizeScalarValue(val, true)...)
	}
	return append(spans, tokenizeScalarValue(rest, true)...)
}

func findUnquotedColon(s string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(s) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '#' {
			return -1
		}
		if ch == ':' && (i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t') {
			return i
		}
	}
	return -1
}

func tokenizeTOMLLine(line string) []syntaxSpan {
	trimmed := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(trimmed)]
	var spans []syntaxSpan
	if indent != "" {
		spans = append(spans, syntaxSpan{Text: indent, Kind: tokPlain})
	}
	if trimmed == "" {
		return spans
	}
	if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return append(spans, syntaxSpan{Text: trimmed, Kind: tokComment})
	}
	if strings.HasPrefix(trimmed, "[") {
		if end := strings.LastIndex(trimmed, "]"); end > 0 {
			spans = append(spans, syntaxSpan{Text: trimmed[:end+1], Kind: tokType})
			if end+1 < len(trimmed) {
				spans = append(spans, tokenizeScalarValue(trimmed[end+1:], true)...)
			}
			return spans
		}
	}
	if eq := strings.IndexByte(trimmed, '='); eq > 0 {
		spans = append(spans,
			syntaxSpan{Text: trimmed[:eq], Kind: tokFunc},
			syntaxSpan{Text: "=", Kind: tokOp},
		)
		return append(spans, tokenizeScalarValue(trimmed[eq+1:], true)...)
	}
	return append(spans, syntaxSpan{Text: trimmed, Kind: tokPlain})
}

func tokenizeScalarValue(val string, hashComment bool) []syntaxSpan {
	var spans []syntaxSpan
	i := 0
	n := len(val)
	for i < n {
		ch := val[i]
		if ch == ' ' || ch == '\t' {
			start := i
			for i < n && (val[i] == ' ' || val[i] == '\t') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: val[start:i], Kind: tokPlain})
			continue
		}
		if hashComment && ch == '#' && (i == 0 || val[i-1] == ' ' || val[i-1] == '\t') {
			spans = append(spans, syntaxSpan{Text: val[i:], Kind: tokComment})
			break
		}
		if ch == '"' || ch == '\'' {
			end, _ := scanQuoted(val, i, ch, ch == '"')
			spans = append(spans, syntaxSpan{Text: val[i:end], Kind: tokString})
			i = end
			continue
		}
		if (ch >= '0' && ch <= '9') || (ch == '-' && i+1 < n && val[i+1] >= '0' && val[i+1] <= '9') {
			start := i
			if ch == '-' {
				i++
			}
			end := scanNumber(val, i)
			spans = append(spans, syntaxSpan{Text: val[start:end], Kind: tokNumber})
			i = end
			continue
		}
		if isIdentStart(ch) {
			start := i
			for i < n && (isIdentPart(val[i]) || val[i] == '-') {
				i++
			}
			w := val[start:i]
			switch strings.ToLower(w) {
			case "true", "false", "null", "none", "yes", "no":
				spans = append(spans, syntaxSpan{Text: w, Kind: tokKeyword})
			default:
				spans = append(spans, syntaxSpan{Text: w, Kind: tokString})
			}
			continue
		}
		if strings.IndexByte("{}[],:", ch) >= 0 {
			spans = append(spans, syntaxSpan{Text: string(ch), Kind: tokOp})
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(val[i:])
		spans = append(spans, syntaxSpan{Text: val[i : i+size], Kind: tokPlain})
		i += size
	}
	return spans
}

func tokenizeHTMLLine(line string, state lexerState) ([]syntaxSpan, lexerState) {
	var spans []syntaxSpan
	i := 0
	n := len(line)
	if state == stateHTMLComment {
		if end := strings.Index(line, "-->"); end >= 0 {
			spans = append(spans, syntaxSpan{Text: line[:end+3], Kind: tokComment})
			i = end + 3
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokComment}}, stateHTMLComment
		}
	}
	for i < n {
		if strings.HasPrefix(line[i:], "<!--") {
			if end := strings.Index(line[i+4:], "-->"); end >= 0 {
				spans = append(spans, syntaxSpan{Text: line[i : i+4+end+3], Kind: tokComment})
				i += 4 + end + 3
				continue
			}
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			return spans, stateHTMLComment
		}
		if line[i] == '<' {
			start := i
			i++
			if i < n && (line[i] == '/' || line[i] == '!' || line[i] == '?') {
				i++
			}
			for i < n && (isIdentPart(line[i]) || line[i] == '-' || line[i] == ':') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[start:i], Kind: tokKeyword})
			// Inside tag until '>'
			for i < n && line[i] != '>' {
				ch := line[i]
				if ch == ' ' || ch == '\t' {
					s := i
					for i < n && (line[i] == ' ' || line[i] == '\t') {
						i++
					}
					spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokPlain})
					continue
				}
				if ch == '"' || ch == '\'' {
					end, _ := scanQuoted(line, i, ch, true)
					spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokString})
					i = end
					continue
				}
				if ch == '=' || ch == '/' {
					spans = append(spans, syntaxSpan{Text: string(ch), Kind: tokOp})
					i++
					continue
				}
				if isIdentStart(ch) || ch == '@' || ch == ':' {
					s := i
					i++
					for i < n && (isIdentPart(line[i]) || line[i] == '-' || line[i] == ':') {
						i++
					}
					spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokAttr})
					continue
				}
				_, size := utf8.DecodeRuneInString(line[i:])
				spans = append(spans, syntaxSpan{Text: line[i : i+size], Kind: tokPlain})
				i += size
			}
			if i < n && line[i] == '>' {
				spans = append(spans, syntaxSpan{Text: ">", Kind: tokKeyword})
				i++
			}
			continue
		}
		start := i
		for i < n && line[i] != '<' {
			i++
		}
		spans = append(spans, syntaxSpan{Text: line[start:i], Kind: tokPlain})
	}
	return spans, state
}

func tokenizeCSSLine(line string, state lexerState) ([]syntaxSpan, lexerState) {
	var spans []syntaxSpan
	i := 0
	n := len(line)
	if state == stateBlockComment {
		if end := strings.Index(line, "*/"); end >= 0 {
			spans = append(spans, syntaxSpan{Text: line[:end+2], Kind: tokComment})
			i = end + 2
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokComment}}, stateBlockComment
		}
	}
	for i < n {
		ch := line[i]
		if ch == '/' && i+1 < n && line[i+1] == '*' {
			if end := strings.Index(line[i+2:], "*/"); end >= 0 {
				spans = append(spans, syntaxSpan{Text: line[i : i+2+end+2], Kind: tokComment})
				i += 2 + end + 2
				continue
			}
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			return spans, stateBlockComment
		}
		if ch == '"' || ch == '\'' {
			end, _ := scanQuoted(line, i, ch, true)
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokString})
			i = end
			continue
		}
		if ch == '@' {
			s := i
			i++
			for i < n && (isIdentPart(line[i]) || line[i] == '-') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokAttr})
			continue
		}
		if ch == '#' {
			s := i
			i++
			for i < n && isIdentPart(line[i]) {
				i++
			}
			hexPart := line[s+1 : i]
			if len(hexPart) == 3 || len(hexPart) == 4 || len(hexPart) == 6 || len(hexPart) == 8 {
				spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokNumber})
			} else {
				spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokType})
			}
			continue
		}
		if ch >= '0' && ch <= '9' {
			end := scanNumber(line, i)
			for end < n && (isIdentStart(line[end]) || line[end] == '%') {
				end++
			}
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokNumber})
			i = end
			continue
		}
		if isIdentStart(ch) || (ch == '-' && i+1 < n && line[i+1] == '-') {
			s := i
			i++
			for i < n && (isIdentPart(line[i]) || line[i] == '-') {
				i++
			}
			j := i
			for j < n && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if j < n && line[j] == ':' && !strings.Contains(line[j:], "{") {
				spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokFunc})
			} else {
				spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokPlain})
			}
			continue
		}
		if strings.IndexByte("{}:;,()!", ch) >= 0 {
			spans = append(spans, syntaxSpan{Text: string(ch), Kind: tokOp})
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		spans = append(spans, syntaxSpan{Text: line[i : i+size], Kind: tokPlain})
		i += size
	}
	return spans, state
}

func tokenizeSQLLine(line string, state lexerState) ([]syntaxSpan, lexerState) {
	var spans []syntaxSpan
	i := 0
	n := len(line)
	if state == stateBlockComment {
		if end := strings.Index(line, "*/"); end >= 0 {
			spans = append(spans, syntaxSpan{Text: line[:end+2], Kind: tokComment})
			i = end + 2
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokComment}}, stateBlockComment
		}
	}
	for i < n {
		ch := line[i]
		if ch == '-' && i+1 < n && line[i+1] == '-' {
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			break
		}
		if ch == '/' && i+1 < n && line[i+1] == '*' {
			if end := strings.Index(line[i+2:], "*/"); end >= 0 {
				spans = append(spans, syntaxSpan{Text: line[i : i+2+end+2], Kind: tokComment})
				i += 2 + end + 2
				continue
			}
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			return spans, stateBlockComment
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			end, _ := scanQuoted(line, i, ch, true)
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokString})
			i = end
			continue
		}
		if ch >= '0' && ch <= '9' {
			end := scanNumber(line, i)
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokNumber})
			i = end
			continue
		}
		if isIdentStart(ch) {
			s := i
			for i < n && isIdentPart(line[i]) {
				i++
			}
			word := line[s:i]
			if _, ok := kwSQL[strings.ToUpper(word)]; ok {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokKeyword})
			} else if i < n && line[i] == '(' {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokFunc})
			} else {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokPlain})
			}
			continue
		}
		if strings.IndexByte("=<>!+-*/%,;()", ch) >= 0 {
			spans = append(spans, syntaxSpan{Text: string(ch), Kind: tokOp})
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		spans = append(spans, syntaxSpan{Text: line[i : i+size], Kind: tokPlain})
		i += size
	}
	return spans, state
}

func tokenizeDockerLine(line string) []syntaxSpan {
	trimmed := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(trimmed)]
	var spans []syntaxSpan
	if indent != "" {
		spans = append(spans, syntaxSpan{Text: indent, Kind: tokPlain})
	}
	if strings.HasPrefix(trimmed, "#") {
		return append(spans, syntaxSpan{Text: trimmed, Kind: tokComment})
	}
	sp := strings.IndexAny(trimmed, " \t")
	if sp < 0 {
		if _, ok := kwDocker[strings.ToUpper(trimmed)]; ok {
			return append(spans, syntaxSpan{Text: trimmed, Kind: tokKeyword})
		}
		return append(spans, syntaxSpan{Text: trimmed, Kind: tokPlain})
	}
	first := trimmed[:sp]
	if _, ok := kwDocker[strings.ToUpper(first)]; ok {
		spans = append(spans, syntaxSpan{Text: first, Kind: tokKeyword})
		return append(spans, tokenizeBashLine(trimmed[sp:])...)
	}
	return append(spans, tokenizeBashLine(trimmed)...)
}

func tokenizeMakeLine(line string) []syntaxSpan {
	trimmed := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(trimmed)]
	if strings.HasPrefix(trimmed, "#") {
		return []syntaxSpan{{Text: indent, Kind: tokPlain}, {Text: trimmed, Kind: tokComment}}
	}
	if indent == "" {
		if colon := strings.IndexByte(line, ':'); colon > 0 && !strings.HasPrefix(line, ".") && (colon+1 >= len(line) || line[colon+1] != '=') {
			return append(
				[]syntaxSpan{{Text: line[:colon], Kind: tokFunc}, {Text: ":", Kind: tokOp}},
				tokenizeBashLine(line[colon+1:])...,
			)
		}
		for _, w := range strings.Fields(line) {
			if _, ok := kwMake[w]; ok {
				return []syntaxSpan{{Text: line, Kind: tokKeyword}}
			}
			break
		}
	}
	return tokenizeBashLine(line)
}

func tokenizeMarkdownCodeLine(line string) []syntaxSpan {
	trimmed := strings.TrimLeft(line, " \t")
	switch {
	case strings.HasPrefix(trimmed, "#"):
		return []syntaxSpan{{Text: line, Kind: tokKeyword}}
	case strings.HasPrefix(trimmed, "- "), strings.HasPrefix(trimmed, "* "), strings.HasPrefix(trimmed, "> "):
		return []syntaxSpan{{Text: line[:len(line)-len(trimmed)+2], Kind: tokOp}, {Text: trimmed[2:], Kind: tokPlain}}
	default:
		return []syntaxSpan{{Text: line, Kind: tokPlain}}
	}
}

func langKeywords(lang string) (kw map[string]struct{}, types map[string]struct{}, hashComment bool, hasBacktick bool) {
	switch lang {
	case "go":
		return kwGo, kwGoTypes, false, true
	case "typescript", "javascript":
		return kwJS, kwJSTypes, false, true
	case "python":
		return kwPython, kwPyTypes, true, false
	case "rust":
		return kwRust, kwRustTypes, false, false
	case "kotlin":
		return kwKotlin, nil, false, false
	case "java":
		return kwJava, nil, false, false
	case "c", "cpp":
		return kwC, nil, false, false
	case "csharp":
		return kwCSharp, nil, false, false
	case "swift":
		return kwSwift, nil, false, false
	case "ruby":
		return kwRuby, nil, true, true
	case "php":
		return kwPHP, nil, true, true
	case "powershell":
		return kwPowerShell, nil, true, false
	default:
		return kwJS, kwJSTypes, false, true
	}
}

func tokenizeCLikeLine(line, lang string, state lexerState) ([]syntaxSpan, lexerState) {
	kws, types, hashComment, hasBacktick := langKeywords(lang)
	var spans []syntaxSpan
	i := 0
	n := len(line)

	// Continue multi-line states.
	switch state {
	case stateBlockComment:
		if end := strings.Index(line, "*/"); end >= 0 {
			spans = append(spans, syntaxSpan{Text: line[:end+2], Kind: tokComment})
			i = end + 2
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokComment}}, stateBlockComment
		}
	case stateTripleDouble:
		if end := strings.Index(line, `"""`); end >= 0 {
			spans = append(spans, syntaxSpan{Text: line[:end+3], Kind: tokString})
			i = end + 3
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokString}}, stateTripleDouble
		}
	case stateTripleSingle:
		if end := strings.Index(line, `'''`); end >= 0 {
			spans = append(spans, syntaxSpan{Text: line[:end+3], Kind: tokString})
			i = end + 3
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokString}}, stateTripleSingle
		}
	case stateBacktickStr:
		end, closed := scanQuoted(line, -1, '`', lang != "go")
		if closed {
			spans = append(spans, syntaxSpan{Text: line[:end], Kind: tokString})
			i = end
			state = stateNormal
		} else {
			return []syntaxSpan{{Text: line, Kind: tokString}}, stateBacktickStr
		}
	}

	for i < n {
		ch := line[i]
		// Whitespace
		if ch == ' ' || ch == '\t' {
			s := i
			for i < n && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokPlain})
			continue
		}
		// Comments
		if ch == '/' && i+1 < n && line[i+1] == '/' {
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			break
		}
		if ch == '/' && i+1 < n && line[i+1] == '*' {
			if end := strings.Index(line[i+2:], "*/"); end >= 0 {
				spans = append(spans, syntaxSpan{Text: line[i : i+2+end+2], Kind: tokComment})
				i += 2 + end + 2
				continue
			}
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			return spans, stateBlockComment
		}
		if hashComment && ch == '#' {
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokComment})
			break
		}
		// C/C++ preprocessor or Rust attribute #[...]
		if ch == '#' && (lang == "c" || lang == "cpp") {
			s := i
			i++
			for i < n && isIdentPart(line[i]) {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokAttr})
			continue
		}
		if ch == '#' && lang == "rust" && i+1 < n && (line[i+1] == '[' || line[i+1] == '!') {
			s := i
			if end := strings.IndexByte(line[i:], ']'); end >= 0 {
				i += end + 1
				spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokAttr})
				continue
			}
		}
		// Annotations / decorators
		if ch == '@' && i+1 < n && isIdentStart(line[i+1]) {
			s := i
			i++
			for i < n && (isIdentPart(line[i]) || line[i] == '.') {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokAttr})
			continue
		}
		// Python triple-quoted strings
		if lang == "python" && strings.HasPrefix(line[i:], `"""`) {
			if end := strings.Index(line[i+3:], `"""`); end >= 0 {
				spans = append(spans, syntaxSpan{Text: line[i : i+3+end+3], Kind: tokString})
				i += 3 + end + 3
				continue
			}
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokString})
			return spans, stateTripleDouble
		}
		if lang == "python" && strings.HasPrefix(line[i:], `'''`) {
			if end := strings.Index(line[i+3:], `'''`); end >= 0 {
				spans = append(spans, syntaxSpan{Text: line[i : i+3+end+3], Kind: tokString})
				i += 3 + end + 3
				continue
			}
			spans = append(spans, syntaxSpan{Text: line[i:], Kind: tokString})
			return spans, stateTripleSingle
		}
		// Strings
		if ch == '"' || ch == '\'' {
			// Rust lifetime 'a is not a char literal.
			if lang == "rust" && ch == '\'' && i+1 < n && isIdentStart(line[i+1]) && (i+2 >= n || line[i+2] != '\'') {
				s := i
				i++
				for i < n && isIdentPart(line[i]) {
					i++
				}
				spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokAttr})
				continue
			}
			end, _ := scanQuoted(line, i, ch, true)
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokString})
			i = end
			continue
		}
		if hasBacktick && ch == '`' {
			end, closed := scanQuoted(line, i, '`', lang != "go")
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokString})
			if !closed {
				return spans, stateBacktickStr
			}
			i = end
			continue
		}
		// Numbers
		if ch >= '0' && ch <= '9' {
			end := scanNumber(line, i)
			spans = append(spans, syntaxSpan{Text: line[i:end], Kind: tokNumber})
			i = end
			continue
		}
		// PowerShell / PHP variables
		if ch == '$' && (lang == "php" || lang == "powershell") && i+1 < n && isIdentStart(line[i+1]) {
			s := i
			i++
			for i < n && isIdentPart(line[i]) {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokType})
			continue
		}
		// Identifiers
		if isIdentStart(ch) {
			s := i
			for i < n && isIdentPart(line[i]) {
				i++
			}
			word := line[s:i]
			if _, ok := kws[word]; ok {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokKeyword})
			} else if types != nil {
				if _, ok := types[word]; ok {
					spans = append(spans, syntaxSpan{Text: word, Kind: tokType})
				} else if i < n && line[i] == '(' {
					spans = append(spans, syntaxSpan{Text: word, Kind: tokFunc})
				} else if len(word) > 1 && unicode.IsUpper(rune(word[0])) && strings.ToUpper(word) != word {
					spans = append(spans, syntaxSpan{Text: word, Kind: tokType})
				} else {
					spans = append(spans, syntaxSpan{Text: word, Kind: tokPlain})
				}
			} else if i < n && line[i] == '(' {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokFunc})
			} else if len(word) > 1 && unicode.IsUpper(rune(word[0])) && strings.ToUpper(word) != word {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokType})
			} else {
				spans = append(spans, syntaxSpan{Text: word, Kind: tokPlain})
			}
			continue
		}
		// Operators
		if strings.IndexByte("=+-*/%&|!<>^~?:;.,", ch) >= 0 {
			s := i
			for i < n && strings.IndexByte("=+-*/%&|!<>^~?:", line[i]) >= 0 && i-s < 3 {
				i++
			}
			if i == s {
				i++
			}
			spans = append(spans, syntaxSpan{Text: line[s:i], Kind: tokOp})
			continue
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		spans = append(spans, syntaxSpan{Text: line[i : i+size], Kind: tokPlain})
		i += size
	}
	return spans, state
}

func tokenColor(kind syntaxTokenKind, pal tuiPalette) lipgloss.Color {
	fallback := func(c, fb lipgloss.Color) lipgloss.Color {
		if c != "" {
			return c
		}
		return fb
	}
	switch kind {
	case tokKeyword:
		return fallback(pal.Keyword, pal.Mauve)
	case tokString:
		return fallback(pal.CodeStr, pal.Green)
	case tokNumber:
		return fallback(pal.CodeNum, pal.Peach)
	case tokComment:
		return fallback(pal.Comment, pal.Overlay0)
	case tokType:
		return fallback(pal.CodeType, pal.Yellow)
	case tokFunc:
		return fallback(pal.CodeFunc, pal.Accent)
	case tokAttr:
		return fallback(pal.CodeAttr, pal.Yellow)
	case tokOp:
		return fallback(pal.CodeOp, pal.Subtext)
	case tokDiffAdd:
		return fallback(pal.DiffAdd, pal.Green)
	case tokDiffDel:
		return fallback(pal.DiffDel, pal.Red)
	case tokDiffHunk:
		return fallback(pal.DiffHunk, pal.Accent)
	default:
		return pal.Text
	}
}

func wrapStyledSpans(spans []syntaxSpan, maxWidth int) [][]syntaxSpan {
	if maxWidth < 1 {
		maxWidth = 1
	}
	if len(spans) == 0 {
		return [][]syntaxSpan{{{Text: "", Kind: tokPlain}}}
	}
	var (
		lines   [][]syntaxSpan
		current []syntaxSpan
		curW    int
	)
	flush := func() {
		lines = append(lines, mergeAdjacentSpans(current))
		current = nil
		curW = 0
	}
	for _, sp := range spans {
		if sp.Text == "" {
			continue
		}
		// Fast path: whole span fits on current line.
		if w := ansi.StringWidth(sp.Text); curW+w <= maxWidth {
			current = append(current, sp)
			curW += w
			continue
		}
		var buf strings.Builder
		for _, r := range sp.Text {
			rw := ansi.StringWidth(string(r))
			if rw < 0 {
				rw = 0
			}
			if curW > 0 && curW+rw > maxWidth {
				if buf.Len() > 0 {
					current = append(current, syntaxSpan{Text: buf.String(), Kind: sp.Kind})
					buf.Reset()
				}
				flush()
			}
			buf.WriteRune(r)
			curW += rw
			if curW >= maxWidth {
				current = append(current, syntaxSpan{Text: buf.String(), Kind: sp.Kind})
				buf.Reset()
				flush()
			}
		}
		if buf.Len() > 0 {
			current = append(current, syntaxSpan{Text: buf.String(), Kind: sp.Kind})
		}
	}
	if len(current) > 0 || len(lines) == 0 {
		flush()
	}
	return lines
}

func expandTabsInSpans(spans []syntaxSpan) []syntaxSpan {
	out := make([]syntaxSpan, len(spans))
	for i, sp := range spans {
		if strings.ContainsRune(sp.Text, '\t') {
			sp.Text = strings.ReplaceAll(sp.Text, "\t", "    ")
		}
		out[i] = sp
	}
	return out
}

func renderHighlightedCodeLine(
	spans []syntaxSpan,
	pal tuiPalette,
	innerWidth int,
	fullWidth int,
	codeBar lipgloss.Style,
) []string {
	wrapped := wrapStyledSpans(expandTabsInSpans(spans), innerWidth)
	out := make([]string, 0, len(wrapped))
	if pal.Transparent {
		bar := codeBar.Render("│ ")
		for _, seg := range wrapped {
			var b strings.Builder
			b.WriteString(bar)
			for _, sp := range seg {
				if sp.Text == "" {
					continue
				}
				fg := tokenColor(sp.Kind, pal)
				b.WriteString(lipgloss.NewStyle().Foreground(fg).Render(sp.Text))
			}
			out = append(out, b.String())
		}
		return out
	}

	padStyle := lipgloss.NewStyle().Background(pal.Crust)
	leftPad := padStyle.Render(" ")
	for _, seg := range wrapped {
		var b strings.Builder
		b.WriteString(leftPad)
		used := 1
		for _, sp := range seg {
			if sp.Text == "" {
				continue
			}
			fg := tokenColor(sp.Kind, pal)
			b.WriteString(lipgloss.NewStyle().Foreground(fg).Background(pal.Crust).Render(sp.Text))
			used += ansi.StringWidth(sp.Text)
		}
		if rem := fullWidth - used; rem > 0 {
			b.WriteString(padStyle.Render(strings.Repeat(" ", rem)))
		}
		out = append(out, b.String())
	}
	return out
}
