package dev.modex

import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import java.util.Locale

internal const val SYNTAX_HIGHLIGHT_LIMIT = 32_768

internal data class SyntaxSpan(val start: Int, val end: Int, val style: SpanStyle)

private data class LangSpec(
    val keywords: Set<String>,
    val types: Set<String> = emptySet(),
    val constants: Set<String> = emptySet(),
    val builtins: Set<String> = emptySet(),
    val slashComments: Boolean = true,
    val hashComments: Boolean = false,
    val dashComments: Boolean = false,
    val singleQuoteStrings: Boolean = true,
    val backtickStrings: Boolean = false,
    val tripleQuoteStrings: Boolean = false,
    val atAnnotations: Boolean = false,
    val dollarVars: Boolean = false,
    val caseInsensitive: Boolean = false,
)

private val GO_SPEC = LangSpec(
    keywords = setOf(
        "break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough",
        "for", "func", "go", "goto", "if", "import", "interface", "map", "package", "range",
        "return", "select", "struct", "switch", "type", "var",
    ),
    types = setOf(
        "any", "bool", "byte", "comparable", "complex64", "complex128", "error", "float32", "float64",
        "int", "int8", "int16", "int32", "int64", "rune", "string", "uint", "uint8", "uint16",
        "uint32", "uint64", "uintptr",
    ),
    constants = setOf("true", "false", "nil", "iota"),
    builtins = setOf(
        "append", "cap", "clear", "close", "complex", "copy", "delete", "imag", "len",
        "make", "max", "min", "new", "panic", "print", "println", "real", "recover",
    ),
    backtickStrings = true,
)

private val KOTLIN_SPEC = LangSpec(
    keywords = setOf(
        "abstract", "actual", "annotation", "as", "break", "by", "catch", "class", "companion",
        "const", "constructor", "continue", "crossinline", "data", "do", "else", "enum", "expect",
        "external", "final", "finally", "for", "fun", "get", "if", "import", "in", "infix", "init",
        "inline", "inner", "interface", "internal", "is", "lateinit", "noinline", "object", "open",
        "operator", "out", "override", "package", "private", "protected", "public", "reified",
        "return", "sealed", "set", "super", "suspend", "tailrec", "this", "throw", "try",
        "typealias", "val", "var", "vararg", "when", "where", "while",
    ),
    types = setOf("Any", "Boolean", "Byte", "Char", "Double", "Float", "Int", "Long", "Nothing", "Short", "String", "Unit"),
    constants = setOf("true", "false", "null"),
    tripleQuoteStrings = true,
    atAnnotations = true,
)

private val RUST_SPEC = LangSpec(
    keywords = setOf(
        "as", "async", "await", "break", "const", "continue", "crate", "dyn", "else", "enum",
        "extern", "fn", "for", "if", "impl", "in", "let", "loop", "match", "mod", "move", "mut",
        "pub", "ref", "return", "self", "Self", "static", "struct", "super", "trait", "type",
        "unsafe", "use", "where", "while",
    ),
    types = setOf(
        "bool", "char", "f32", "f64", "i8", "i16", "i32", "i64", "i128", "isize", "str",
        "u8", "u16", "u32", "u64", "u128", "usize", "Box", "Option", "Result", "String", "Vec",
    ),
    constants = setOf("true", "false", "None", "Some", "Ok", "Err"),
    singleQuoteStrings = false, // Avoid treating Rust lifetimes ('a, 'static) as strings.
)

private val JAVA_SPEC = LangSpec(
    keywords = setOf(
        "abstract", "assert", "break", "case", "catch", "class", "continue", "default", "do",
        "else", "enum", "extends", "final", "finally", "for", "if", "implements", "import",
        "instanceof", "interface", "native", "new", "package", "private", "protected", "public",
        "record", "return", "sealed", "static", "super", "switch", "synchronized", "this",
        "throw", "throws", "transient", "try", "var", "volatile", "while", "yield",
    ),
    types = setOf("boolean", "byte", "char", "double", "float", "int", "long", "short", "void"),
    constants = setOf("true", "false", "null"),
    tripleQuoteStrings = true,
    atAnnotations = true,
)

private val CPP_SPEC = LangSpec(
    keywords = setOf(
        "alignas", "alignof", "asm", "auto", "break", "case", "catch", "class", "co_await",
        "co_return", "co_yield", "concept", "const", "consteval", "constexpr", "constinit",
        "continue", "decltype", "default", "delete", "do", "else", "enum", "explicit", "export",
        "extern", "final", "for", "friend", "goto", "if", "inline", "mutable", "namespace", "new",
        "noexcept", "operator", "override", "private", "protected", "public", "register",
        "requires", "return", "sizeof", "static", "static_assert", "struct", "switch", "template",
        "this", "throw", "try", "typedef", "typename", "union", "using", "virtual", "volatile", "while",
    ),
    types = setOf(
        "bool", "char", "char8_t", "char16_t", "char32_t", "double", "float", "int", "long",
        "short", "signed", "size_t", "uint8_t", "uint16_t", "uint32_t", "uint64_t",
        "int8_t", "int16_t", "int32_t", "int64_t", "unsigned", "void", "wchar_t",
    ),
    constants = setOf("true", "false", "nullptr", "NULL"),
    hashComments = false,
)

private val CSHARP_SPEC = LangSpec(
    keywords = setOf(
        "abstract", "as", "async", "await", "base", "break", "case", "catch", "checked", "class",
        "const", "continue", "default", "delegate", "do", "else", "enum", "event", "explicit",
        "extern", "finally", "fixed", "for", "foreach", "goto", "if", "implicit", "in", "interface",
        "internal", "is", "lock", "namespace", "new", "operator", "out", "override", "params",
        "partial", "private", "protected", "public", "readonly", "record", "ref", "return",
        "sealed", "sizeof", "stackalloc", "static", "struct", "switch", "this", "throw", "try",
        "typeof", "unchecked", "unsafe", "using", "var", "virtual", "volatile", "where", "while", "yield",
    ),
    types = setOf("bool", "byte", "char", "decimal", "double", "dynamic", "float", "int", "long", "nint", "nuint", "object", "sbyte", "short", "string", "uint", "ulong", "ushort", "void"),
    constants = setOf("true", "false", "null"),
)

private val SWIFT_SPEC = LangSpec(
    keywords = setOf(
        "actor", "as", "associatedtype", "async", "await", "break", "case", "catch", "class",
        "continue", "default", "defer", "deinit", "do", "else", "enum", "extension", "fallthrough",
        "fileprivate", "for", "func", "guard", "if", "import", "in", "indirect", "infix", "init",
        "inout", "internal", "is", "lazy", "let", "mutating", "nonmutating", "open", "operator",
        "optional", "override", "private", "protocol", "public", "repeat", "required", "rethrows",
        "return", "self", "Self", "some", "static", "struct", "subscript", "super", "switch",
        "throw", "throws", "try", "typealias", "unowned", "var", "weak", "where", "while",
    ),
    types = setOf("Any", "Bool", "Character", "Double", "Float", "Int", "String", "Void"),
    constants = setOf("true", "false", "nil"),
    tripleQuoteStrings = true,
    atAnnotations = true,
)

private val PYTHON_SPEC = LangSpec(
    keywords = setOf(
        "and", "as", "assert", "async", "await", "break", "case", "class", "continue", "def",
        "del", "elif", "else", "except", "finally", "for", "from", "global", "if", "import",
        "in", "is", "lambda", "match", "nonlocal", "not", "or", "pass", "raise", "return",
        "try", "while", "with", "yield",
    ),
    types = setOf("bool", "bytes", "dict", "float", "frozenset", "int", "list", "object", "set", "str", "tuple", "type"),
    constants = setOf("True", "False", "None"),
    builtins = setOf("abs", "all", "any", "enumerate", "filter", "isinstance", "len", "map", "max", "min", "open", "print", "range", "reversed", "sorted", "sum", "super", "zip"),
    slashComments = false,
    hashComments = true,
    tripleQuoteStrings = true,
    atAnnotations = true,
)

private val JS_SPEC = LangSpec(
    keywords = setOf(
        "abstract", "as", "async", "await", "break", "case", "catch", "class", "const", "continue",
        "debugger", "declare", "default", "delete", "do", "else", "enum", "export", "extends",
        "finally", "for", "from", "function", "get", "if", "implements", "import", "in",
        "instanceof", "interface", "is", "keyof", "let", "namespace", "new", "of", "override",
        "package", "private", "protected", "public", "readonly", "return", "satisfies", "set",
        "static", "super", "switch", "this", "throw", "try", "type", "typeof", "var", "while",
        "with", "yield",
    ),
    types = setOf("any", "bigint", "boolean", "never", "number", "object", "string", "symbol", "unknown", "void"),
    constants = setOf("true", "false", "null", "undefined", "NaN", "Infinity"),
    backtickStrings = true,
    atAnnotations = true,
)

private val SHELL_SPEC = LangSpec(
    keywords = setOf(
        "case", "do", "done", "elif", "else", "esac", "fi", "for", "function", "if", "in",
        "select", "then", "time", "until", "while",
    ),
    builtins = setOf(
        "alias", "bg", "cd", "command", "echo", "eval", "exec", "exit", "export", "fg",
        "getopts", "jobs", "kill", "local", "printf", "pwd", "read", "readonly", "return",
        "set", "shift", "source", "test", "trap", "type", "ulimit", "umask", "unalias", "unset", "wait",
    ),
    constants = setOf("true", "false"),
    slashComments = false,
    hashComments = true,
    backtickStrings = true,
    dollarVars = true,
)

private val SQL_SPEC = LangSpec(
    keywords = setOf(
        "add", "all", "alter", "and", "as", "asc", "between", "by", "case", "cast", "check",
        "column", "commit", "constraint", "create", "cross", "default", "delete", "desc",
        "distinct", "drop", "else", "end", "except", "exists", "explain", "foreign", "from",
        "full", "group", "having", "in", "index", "inner", "insert", "intersect", "into", "is",
        "join", "key", "left", "like", "limit", "not", "offset", "on", "or", "order", "outer",
        "primary", "references", "returning", "right", "rollback", "select", "set", "table",
        "then", "transaction", "union", "unique", "update", "using", "values", "view", "when",
        "where", "with",
    ),
    types = setOf("bigint", "blob", "bool", "boolean", "char", "date", "decimal", "double", "float", "int", "integer", "json", "jsonb", "numeric", "real", "serial", "smallint", "text", "timestamp", "uuid", "varchar"),
    constants = setOf("null", "true", "false"),
    slashComments = false,
    dashComments = true,
    caseInsensitive = true,
)

internal fun detectSyntaxLanguage(nameOrHint: String): String {
    val clean = nameOrHint.trim().lowercase(Locale.ROOT).substringAfterLast('/')
    val ext = clean.substringAfterLast('.', clean)
    return when (ext) {
        "kt", "kts", "kotlin", "dart", "groovy", "gradle", "scala" -> "kotlin"
        "go", "golang", "graphql", "gql", "proto", "protobuf" -> "go"
        "rs", "rust", "zig" -> "rust"
        "java" -> "java"
        "c", "h", "cpp", "c++", "cc", "cxx", "hpp", "hh", "hxx" -> "cpp"
        "cs", "c#", "csharp" -> "csharp"
        "swift" -> "swift"
        "py", "pyi", "python", "rb", "ruby", "ex", "elixir" -> "python"
        "js", "jsx", "ts", "tsx", "mjs", "cjs", "javascript", "typescript", "vue", "svelte", "php", "lua" -> "js"
        "sh", "bash", "zsh", "fish", "shell", "dockerfile", "docker", "makefile", "make", "env" -> "shell"
        "sql", "sqlite", "postgres", "postgresql", "mysql" -> "sql"
        "json", "jsonl" -> "json"
        "yml", "yaml" -> "yaml"
        "toml", "ini", "conf", "properties" -> "toml"
        "html", "htm", "xml", "svg" -> "html"
        "css", "scss", "less" -> "css"
        "diff", "patch" -> "diff"
        "md", "markdown" -> "markdown"
        else -> ""
    }
}

internal fun inferSyntaxLanguage(code: String): String {
    val trimmed = code.trim()
    if (trimmed.isEmpty()) return ""
    val lines = trimmed.lineSequence().take(18).map { it.trimEnd() }.toList()
    val nonEmpty = lines.filter { it.isNotBlank() }
    if (nonEmpty.isEmpty()) return ""
    val first = nonEmpty.first().trimStart()
    val head = nonEmpty.joinToString("\n")

    // Diff / patch (require diff header, hunk header, or both --- and +++ lines)
    val hasDiffMarker = nonEmpty.any { it.startsWith("diff --git ") || it.startsWith("@@ ") } ||
        (nonEmpty.any { it.startsWith("--- ") } && nonEmpty.any { it.startsWith("+++ ") })
    if (hasDiffMarker) {
        return "diff"
    }
    // JSON object / array
    if ((first.startsWith("{") && trimmed.endsWith("}")) || (first.startsWith("[") && trimmed.endsWith("]"))) {
        if (trimmed.contains("\":") || trimmed.contains("\" :")) return "json"
    }
    // HTML / XML
    if (first.startsWith("<!DOCTYPE", ignoreCase = true) ||
        (first.startsWith("<") && trimmed.contains("</") && Regex("^<[a-zA-Z!?]").containsMatchIn(first))
    ) {
        return "html"
    }
    // CSS custom properties / rule blocks (exclude TypeScript interface/type blocks)
    if (!Regex("(?m)^\\s*(?:export\\s+)?(?:interface|type)\\s+\\w+").containsMatchIn(head) &&
        head.contains("{") && (head.contains("}") || trimmed.contains("}")) && (head.contains(";") || trimmed.contains(";")) &&
        (head.contains(":root") ||
            Regex("(?m)^\\s*[.#@a-zA-Z*][\\w\\s.,:#>*~\\[\\]=\"'-]*\\{").containsMatchIn(head) &&
            Regex("--[a-zA-Z0-9-]+:|\\b(?:color|background|display|padding|margin|font-|border|width|height)\\s*:").containsMatchIn(head))
    ) {
        return "css"
    }
    // SQL statements (avoid DOTALL prose false positives such as "Select an ... from Sessions.")
    if (Regex("^\\s*SELECT\\s+\\*\\s+FROM\\b", RegexOption.IGNORE_CASE).containsMatchIn(head) ||
        Regex("(?m)^\\s*(?:SELECT\\b[\\s\\S]*\\bFROM\\b|WITH\\s+\\w+\\s+AS\\s*\\(|INSERT\\s+INTO\\b|UPDATE\\s+\\w+\\s+SET\\b|DELETE\\s+FROM\\b|CREATE\\s+(?:TABLE|INDEX|VIEW)\\b)").containsMatchIn(head) ||
        (trimmed.endsWith(";") && Regex("(?im)^\\s*(?:SELECT|WITH|INSERT\\s+INTO|UPDATE|DELETE\\s+FROM|CREATE\\s+(?:TABLE|INDEX|VIEW))\\b").containsMatchIn(head))
    ) {
        return "sql"
    }
    // Kotlin
    if (Regex("(?m)^\\s*(?:data\\s+class\\s+|sealed\\s+(?:class|interface)|(?:private\\s+|internal\\s+|public\\s+)?(?:suspend\\s+)?fun\\s+\\w+\\s*\\(|val\\s+\\w+\\s*[:=])").containsMatchIn(head) &&
        !Regex("(?m)^\\s*package\\s+[\\w.]+;").containsMatchIn(head)
    ) {
        return "kotlin"
    }
    // Go (single-segment package line without semicolon, func, or struct)
    if (Regex("(?m)^\\s*(?:package\\s+[a-zA-Z_][a-zA-Z0-9_]*\\s*$|func\\s+(?:\\([^)]+\\)\\s*)?\\w+\\s*\\(|type\\s+\\w+\\s+struct\\b)").containsMatchIn(head) ||
        (head.contains(":=") && head.contains("return "))
    ) {
        return "go"
    }
    // Rust
    if (Regex("(?m)^\\s*(?:fn\\s+\\w+|pub\\s+fn\\s+|impl\\s+|let\\s+mut\\s+|use\\s+[\\w:]+;)").containsMatchIn(head)) {
        return "rust"
    }
    // Python
    if (Regex("(?m)^\\s*(?:def\\s+\\w+\\s*\\([^)]*\\)\\s*:|class\\s+\\w+.*:|async\\s+def\\s+\\w+|from\\s+[\\w.]+\\s+import\\s+|if\\s+__name__\\s*==)").containsMatchIn(head)) {
        return "python"
    }
    // JavaScript / TypeScript
    if (Regex("(?m)^\\s*(?:import\\s+.*\\s+from\\s+['\"]|export\\s+(?:default\\s+|const\\s+|function\\s+|class\\s+|interface\\s+|type\\s+)|interface\\s+\\w+\\s*\\{|const\\s+\\w+\\s*=|let\\s+\\w+\\s*=|function\\s+\\w+\\s*\\()").containsMatchIn(head) ||
        head.contains("=> {") || head.contains("console.log(")
    ) {
        return "js"
    }
    // Shell
    if (first.startsWith("#!/") ||
        Regex("(?m)^\\s*(?:\\$\\s+)?(?:git|rg|npm|pnpm|yarn|bun|cargo|./gradlew|adb|curl|docker|kubectl|systemctl|mvn|pip|uv)\\s+").containsMatchIn(head) ||
        Regex("(?m)^\\s*(?:\\$\\s+)?(?:go|node|export|cd|mkdir|chmod|rm|cp|mv|ls|cat|grep|sed|awk|python3?)\\s+(?:--?[a-zA-Z]|\\S*[/=~|><;])").containsMatchIn(head)
    ) {
        return "shell"
    }
    // TOML
    if (Regex("(?m)^\\[[a-zA-Z0-9_.-]+\\]\\s*$").containsMatchIn(head) &&
        Regex("(?m)^[a-zA-Z0-9_.-]+\\s*=\\s*.+$").containsMatchIn(head)
    ) {
        return "toml"
    }
    // YAML
    val yamlKVs = nonEmpty.count {
        Regex("^\\s*(?:-\\s+)?[a-zA-Z_][a-zA-Z0-9_.-]*\\s*:\\s*(?:\\S.*)?$").matches(it) &&
            !it.trimStart().startsWith("http:") &&
            !it.trimStart().startsWith("https:")
    }
    if (yamlKVs >= 2 && !head.contains(";")) {
        return "yaml"
    }
    return ""
}

internal fun tokenizeCode(
    code: String,
    languageHint: String,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
): List<SyntaxSpan> {
    if (code.isEmpty() || code.length > SYNTAX_HIGHLIGHT_LIMIT) return emptyList()
    val explicit = detectSyntaxLanguage(languageHint)
    val lang = when {
        explicit.isNotEmpty() -> explicit
        languageHint.isBlank() || languageHint.equals("code", ignoreCase = true) -> inferSyntaxLanguage(code)
        else -> ""
    }
    if (lang.isEmpty()) return emptyList()
    return when (lang) {
        "diff" -> tokenizeDiff(code, syntax)
        "json" -> tokenizeJson(code, syntax)
        "yaml" -> tokenizeYaml(code, syntax)
        "toml" -> tokenizeToml(code, syntax)
        "html" -> tokenizeHtml(code, syntax)
        "css" -> tokenizeCss(code, syntax)
        "markdown" -> tokenizeMarkdownCode(code, syntax)
        "go" -> tokenizeGeneric(code, GO_SPEC, syntax)
        "kotlin" -> tokenizeGeneric(code, KOTLIN_SPEC, syntax)
        "rust" -> tokenizeGeneric(code, RUST_SPEC, syntax)
        "java" -> tokenizeGeneric(code, JAVA_SPEC, syntax)
        "cpp" -> tokenizeGeneric(code, CPP_SPEC, syntax)
        "csharp" -> tokenizeGeneric(code, CSHARP_SPEC, syntax)
        "swift" -> tokenizeGeneric(code, SWIFT_SPEC, syntax)
        "python" -> tokenizeGeneric(code, PYTHON_SPEC, syntax)
        "js" -> tokenizeGeneric(code, JS_SPEC, syntax)
        "shell" -> tokenizeGeneric(code, SHELL_SPEC, syntax)
        "sql" -> tokenizeGeneric(code, SQL_SPEC, syntax)
        else -> emptyList()
    }
}

internal fun highlightCode(
    code: String,
    languageHint: String,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
): AnnotatedString = buildAnnotatedString {
    append(code)
    for (span in tokenizeCode(code, languageHint, syntax)) {
        addStyle(span.style, span.start, span.end)
    }
}

private fun isIdentStart(c: Char): Boolean = c == '_' || c.isLetter()
private fun isIdentPart(c: Char): Boolean = c == '_' || c.isLetterOrDigit()
private fun isHexDigit(c: Char): Boolean = c in '0'..'9' || c in 'a'..'f' || c in 'A'..'F'

private fun scanQuotedString(code: String, start: Int, quote: Char, allowNewline: Boolean): Int {
    val n = code.length
    var i = start + 1
    while (i < n) {
        val ch = code[i]
        if (ch == '\\' && quote != '`' && i + 1 < n) {
            i += 2
            continue
        }
        if (ch == quote) return i + 1
        if (!allowNewline && (ch == '\n' || ch == '\r')) return i
        i++
    }
    return n
}

private fun scanTripleQuotedString(code: String, start: Int, quote: Char): Int {
    val n = code.length
    var i = start + 3
    while (i < n) {
        if (code[i] == '\\' && i + 1 < n) {
            i += 2
            continue
        }
        if (i + 2 < n && code[i] == quote && code[i + 1] == quote && code[i + 2] == quote) {
            return i + 3
        }
        i++
    }
    return n
}

private fun scanNumber(code: String, start: Int): Int {
    val n = code.length
    var i = start
    if (code[i] == '0' && i + 1 < n && (code[i + 1] == 'x' || code[i + 1] == 'X')) {
        i += 2
        while (i < n && (isHexDigit(code[i]) || code[i] == '_')) i++
        return i
    }
    if (code[i] == '0' && i + 1 < n && (code[i + 1] == 'b' || code[i + 1] == 'B' || code[i + 1] == 'o' || code[i + 1] == 'O')) {
        i += 2
        while (i < n && (code[i].isDigit() || code[i] == '_')) i++
        return i
    }
    while (i < n && (code[i].isDigit() || code[i] == '_')) i++
    if (i < n && code[i] == '.' && i + 1 < n && code[i + 1].isDigit()) {
        i++
        while (i < n && (code[i].isDigit() || code[i] == '_')) i++
    }
    if (i < n && (code[i] == 'e' || code[i] == 'E')) {
        val expStart = i
        i++
        if (i < n && (code[i] == '+' || code[i] == '-')) i++
        if (i < n && code[i].isDigit()) {
            while (i < n && (code[i].isDigit() || code[i] == '_')) i++
        } else {
            i = expStart
        }
    }
    while (i < n && code[i] in "uUlLfFdD") i++
    return i
}

private fun nextNonSpaceChar(code: String, from: Int): Char? {
    var i = from
    val n = code.length
    while (i < n && (code[i] == ' ' || code[i] == '\t')) i++
    return if (i < n) code[i] else null
}

private fun tokenizeGeneric(code: String, spec: LangSpec, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(64)
    val commentStyle = SpanStyle(color = syntax.comment, fontStyle = FontStyle.Italic)
    val stringStyle = SpanStyle(color = syntax.string)
    val numberStyle = SpanStyle(color = syntax.number)
    val keywordStyle = SpanStyle(color = syntax.keyword)
    val typeStyle = SpanStyle(color = syntax.type)
    val functionStyle = SpanStyle(color = syntax.function)
    val annotationStyle = SpanStyle(color = syntax.annotation)
    val operatorStyle = SpanStyle(color = syntax.operator)

    val n = code.length
    var i = 0
    while (i < n) {
        val ch = code[i]

        // 1. Line & block comments (consumed before strings/identifiers).
        if (spec.slashComments && ch == '/' && i + 1 < n) {
            if (code[i + 1] == '/') {
                val nl = code.indexOf('\n', i + 2).let { if (it < 0) n else it }
                out += SyntaxSpan(i, nl, commentStyle)
                i = nl
                continue
            }
            if (code[i + 1] == '*') {
                val close = code.indexOf("*/", i + 2)
                val end = if (close < 0) n else close + 2
                out += SyntaxSpan(i, end, commentStyle)
                i = end
                continue
            }
        }
        if (spec.hashComments && ch == '#') {
            val nl = code.indexOf('\n', i + 1).let { if (it < 0) n else it }
            out += SyntaxSpan(i, nl, commentStyle)
            i = nl
            continue
        }
        if (spec.dashComments && ch == '-' && i + 1 < n && code[i + 1] == '-') {
            val nl = code.indexOf('\n', i + 2).let { if (it < 0) n else it }
            out += SyntaxSpan(i, nl, commentStyle)
            i = nl
            continue
        }
        if (spec.dashComments && ch == '/' && i + 1 < n && code[i + 1] == '*') {
            val close = code.indexOf("*/", i + 2)
            val end = if (close < 0) n else close + 2
            out += SyntaxSpan(i, end, commentStyle)
            i = end
            continue
        }

        // 2. Strings (triple-quoted, double-quoted, single-quoted, backtick raw/template).
        if (spec.tripleQuoteStrings && (ch == '"' || ch == '\'') && i + 2 < n && code[i + 1] == ch && code[i + 2] == ch) {
            val end = scanTripleQuotedString(code, i, ch)
            out += SyntaxSpan(i, end, stringStyle)
            i = end
            continue
        }
        if (ch == '"') {
            val end = scanQuotedString(code, i, '"', allowNewline = false)
            out += SyntaxSpan(i, end, stringStyle)
            i = end
            continue
        }
        if (spec.singleQuoteStrings && ch == '\'') {
            val end = scanQuotedString(code, i, '\'', allowNewline = false)
            out += SyntaxSpan(i, end, stringStyle)
            i = end
            continue
        }
        if (spec.backtickStrings && ch == '`') {
            val end = scanQuotedString(code, i, '`', allowNewline = true)
            out += SyntaxSpan(i, end, stringStyle)
            i = end
            continue
        }

        // 3. Annotations / decorators / shell $VAR / C++ preprocessor directives.
        if (spec.atAnnotations && ch == '@' && i + 1 < n && isIdentStart(code[i + 1])) {
            var end = i + 2
            while (end < n && (isIdentPart(code[end]) || code[end] == '.')) end++
            out += SyntaxSpan(i, end, annotationStyle)
            i = end
            continue
        }
        if (spec.dollarVars && ch == '$' && i + 1 < n) {
            if (code[i + 1] == '{') {
                val close = code.indexOf('}', i + 2)
                val end = if (close < 0) n else close + 1
                out += SyntaxSpan(i, end, annotationStyle)
                i = end
                continue
            }
            if (isIdentStart(code[i + 1]) || code[i + 1].isDigit() || code[i + 1] in "?#@*$!") {
                var end = i + 2
                if (isIdentStart(code[i + 1])) {
                    while (end < n && isIdentPart(code[end])) end++
                }
                out += SyntaxSpan(i, end, annotationStyle)
                i = end
                continue
            }
        }
        if (spec === CPP_SPEC && ch == '#' && (i == 0 || code[i - 1] == '\n' || code[i - 1] == ' ' || code[i - 1] == '\t')) {
            var end = i + 1
            while (end < n && isIdentPart(code[end])) end++
            if (end > i + 1) {
                out += SyntaxSpan(i, end, annotationStyle)
                i = end
                continue
            }
        }

        // 4. Numbers.
        if (ch.isDigit() && (i == 0 || !isIdentPart(code[i - 1]))) {
            val end = scanNumber(code, i)
            out += SyntaxSpan(i, end, numberStyle)
            i = end
            continue
        }

        // 5. Identifiers: keywords, constants, builtin types, function calls, capitalized types.
        if (isIdentStart(ch)) {
            var end = i + 1
            while (end < n && isIdentPart(code[end])) end++
            val rawWord = code.substring(i, end)
            val word = if (spec.caseInsensitive) rawWord.lowercase(Locale.ROOT) else rawWord
            val nextCh = nextNonSpaceChar(code, end)
            val style = when {
                word in spec.keywords -> keywordStyle
                word in spec.constants -> numberStyle
                word in spec.types -> typeStyle
                word in spec.builtins -> functionStyle
                nextCh == '(' -> functionStyle
                rawWord[0].isUpperCase() && rawWord.any { it.isLowerCase() } -> typeStyle
                rawWord.length >= 2 && rawWord.all { it.isUpperCase() || it.isDigit() || it == '_' } -> numberStyle
                else -> null
            }
            if (style != null) out += SyntaxSpan(i, end, style)
            i = end
            continue
        }

        // 6. Multi-character operators.
        if (i + 1 < n) {
            val two = code.substring(i, i + 2)
            if (two in MULTI_CHAR_OPERATORS) {
                out += SyntaxSpan(i, i + 2, operatorStyle)
                i += 2
                continue
            }
        }

        i++
    }
    return out
}

private val MULTI_CHAR_OPERATORS = setOf(":=", "->", "=>", "==", "!=", "<=", ">=", "&&", "||", "::", "..", "<<", ">>", "+=", "-=", "*=", "/=")

private fun tokenizeDiff(code: String, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(32)
    var pos = 0
    val n = code.length
    while (pos < n) {
        val nl = code.indexOf('\n', pos).let { if (it < 0) n else it }
        val style = when {
            code.startsWith("+++", pos) || code.startsWith("---", pos) -> SpanStyle(color = syntax.type)
            code.startsWith("@@", pos) -> SpanStyle(color = syntax.diffHunk)
            code[pos] == '+' -> SpanStyle(color = syntax.diffAdd)
            code[pos] == '-' -> SpanStyle(color = syntax.diffDel)
            else -> null
        }
        if (style != null && nl > pos) out += SyntaxSpan(pos, nl, style)
        pos = nl + 1
    }
    return out
}

private fun tokenizeJson(code: String, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(32)
    val keyStyle = SpanStyle(color = syntax.function)
    val stringStyle = SpanStyle(color = syntax.string)
    val numberStyle = SpanStyle(color = syntax.number)
    val n = code.length
    var i = 0
    while (i < n) {
        val ch = code[i]
        if (ch == '"') {
            val end = scanQuotedString(code, i, '"', allowNewline = false)
            val isKey = nextNonSpaceChar(code, end) == ':'
            out += SyntaxSpan(i, end, if (isKey) keyStyle else stringStyle)
            i = end
            continue
        }
        if (ch == '-' && i + 1 < n && code[i + 1].isDigit()) {
            val end = scanNumber(code, i + 1)
            out += SyntaxSpan(i, end, numberStyle)
            i = end
            continue
        }
        if (ch.isDigit()) {
            val end = scanNumber(code, i)
            out += SyntaxSpan(i, end, numberStyle)
            i = end
            continue
        }
        if (isIdentStart(ch)) {
            var end = i + 1
            while (end < n && isIdentPart(code[end])) end++
            val word = code.substring(i, end)
            if (word == "true" || word == "false" || word == "null") {
                out += SyntaxSpan(i, end, numberStyle)
            }
            i = end
            continue
        }
        i++
    }
    return out
}

private fun tokenizeYaml(code: String, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(32)
    val keyStyle = SpanStyle(color = syntax.function)
    val stringStyle = SpanStyle(color = syntax.string)
    val numberStyle = SpanStyle(color = syntax.number)
    val commentStyle = SpanStyle(color = syntax.comment, fontStyle = FontStyle.Italic)
    val n = code.length
    var pos = 0
    while (pos < n) {
        val nl = code.indexOf('\n', pos).let { if (it < 0) n else it }
        var i = pos
        while (i < nl && (code[i] == ' ' || code[i] == '\t' || code[i] == '-')) i++
        if (i < nl && code[i] == '#') {
            out += SyntaxSpan(i, nl, commentStyle)
            pos = nl + 1
            continue
        }
        val keyStart = i
        var colon = -1
        while (i < nl && code[i] != '#' && code[i] != '"' && code[i] != '\'') {
            if (code[i] == ':' && (i + 1 == nl || code[i + 1] == ' ' || code[i + 1] == '\t')) {
                colon = i
                break
            }
            i++
        }
        if (colon > keyStart) {
            out += SyntaxSpan(keyStart, colon, keyStyle)
            i = colon + 1
        } else {
            i = keyStart
        }
        while (i < nl) {
            val ch = code[i]
            if (ch == '#') {
                out += SyntaxSpan(i, nl, commentStyle)
                break
            }
            if (ch == '"' || ch == '\'') {
                val end = scanQuotedString(code, i, ch, allowNewline = false).coerceAtMost(nl)
                out += SyntaxSpan(i, end, stringStyle)
                i = end
                continue
            }
            if (ch.isDigit() && (i == 0 || !isIdentPart(code[i - 1]))) {
                val end = scanNumber(code, i).coerceAtMost(nl)
                out += SyntaxSpan(i, end, numberStyle)
                i = end
                continue
            }
            if (isIdentStart(ch)) {
                var end = i + 1
                while (end < nl && isIdentPart(code[end])) end++
                val word = code.substring(i, end).lowercase(Locale.ROOT)
                if (word == "true" || word == "false" || word == "null") {
                    out += SyntaxSpan(i, end, numberStyle)
                }
                i = end
                continue
            }
            i++
        }
        pos = nl + 1
    }
    return out
}

private fun tokenizeToml(code: String, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(32)
    val sectionStyle = SpanStyle(color = syntax.type)
    val keyStyle = SpanStyle(color = syntax.function)
    val stringStyle = SpanStyle(color = syntax.string)
    val numberStyle = SpanStyle(color = syntax.number)
    val commentStyle = SpanStyle(color = syntax.comment, fontStyle = FontStyle.Italic)
    val n = code.length
    var pos = 0
    while (pos < n) {
        val nl = code.indexOf('\n', pos).let { if (it < 0) n else it }
        var i = pos
        while (i < nl && (code[i] == ' ' || code[i] == '\t')) i++
        if (i < nl && code[i] == '#') {
            out += SyntaxSpan(i, nl, commentStyle)
            pos = nl + 1
            continue
        }
        if (i < nl && code[i] == '[') {
            val close = code.indexOf(']', i + 1).let { if (it in (i + 1) until nl) it + 1 else nl }
            val sectionEnd = if (close < nl && code[close] == ']') close + 1 else close
            out += SyntaxSpan(i, sectionEnd, sectionStyle)
            pos = nl + 1
            continue
        }
        val keyStart = i
        val eq = code.indexOf('=', i).let { if (it in (keyStart + 1) until nl) it else -1 }
        if (eq > keyStart) {
            var keyEnd = eq
            while (keyEnd > keyStart && (code[keyEnd - 1] == ' ' || code[keyEnd - 1] == '\t')) keyEnd--
            if (keyEnd > keyStart) out += SyntaxSpan(keyStart, keyEnd, keyStyle)
            i = eq + 1
        }
        while (i < nl) {
            val ch = code[i]
            if (ch == '#') {
                out += SyntaxSpan(i, nl, commentStyle)
                break
            }
            if (ch == '"' || ch == '\'') {
                val end = scanQuotedString(code, i, ch, allowNewline = false).coerceAtMost(nl)
                out += SyntaxSpan(i, end, stringStyle)
                i = end
                continue
            }
            if (ch.isDigit() && (i == 0 || !isIdentPart(code[i - 1]))) {
                val end = scanNumber(code, i).coerceAtMost(nl)
                out += SyntaxSpan(i, end, numberStyle)
                i = end
                continue
            }
            if (isIdentStart(ch)) {
                var end = i + 1
                while (end < nl && isIdentPart(code[end])) end++
                val word = code.substring(i, end)
                if (word == "true" || word == "false") out += SyntaxSpan(i, end, numberStyle)
                i = end
                continue
            }
            i++
        }
        pos = nl + 1
    }
    return out
}

private fun tokenizeHtml(code: String, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(32)
    val commentStyle = SpanStyle(color = syntax.comment, fontStyle = FontStyle.Italic)
    val tagStyle = SpanStyle(color = syntax.keyword)
    val attrStyle = SpanStyle(color = syntax.type)
    val stringStyle = SpanStyle(color = syntax.string)
    val n = code.length
    var i = 0
    while (i < n) {
        if (code.startsWith("<!--", i)) {
            val close = code.indexOf("-->", i + 4)
            val end = if (close < 0) n else close + 3
            out += SyntaxSpan(i, end, commentStyle)
            i = end
            continue
        }
        if (code[i] == '<') {
            var j = i + 1
            if (j < n && (code[j] == '/' || code[j] == '!')) j++
            val nameStart = j
            while (j < n && (isIdentPart(code[j]) || code[j] == '-' || code[j] == ':')) j++
            if (j > nameStart) out += SyntaxSpan(nameStart, j, tagStyle)
            while (j < n && code[j] != '>') {
                val ch = code[j]
                if (ch == '"' || ch == '\'') {
                    val end = scanQuotedString(code, j, ch, allowNewline = false)
                    out += SyntaxSpan(j, end, stringStyle)
                    j = end
                    continue
                }
                if (isIdentStart(ch)) {
                    val attrStart = j
                    while (j < n && (isIdentPart(code[j]) || code[j] == '-' || code[j] == ':')) j++
                    out += SyntaxSpan(attrStart, j, attrStyle)
                    continue
                }
                j++
            }
            i = if (j < n) j + 1 else n
            continue
        }
        i++
    }
    return out
}

private fun tokenizeCss(code: String, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(32)
    val commentStyle = SpanStyle(color = syntax.comment, fontStyle = FontStyle.Italic)
    val propStyle = SpanStyle(color = syntax.function)
    val ruleStyle = SpanStyle(color = syntax.annotation)
    val stringStyle = SpanStyle(color = syntax.string)
    val numberStyle = SpanStyle(color = syntax.number)
    val n = code.length
    var i = 0
    while (i < n) {
        val ch = code[i]
        if (ch == '/' && i + 1 < n && code[i + 1] == '*') {
            val close = code.indexOf("*/", i + 2)
            val end = if (close < 0) n else close + 2
            out += SyntaxSpan(i, end, commentStyle)
            i = end
            continue
        }
        if (ch == '"' || ch == '\'') {
            val end = scanQuotedString(code, i, ch, allowNewline = false)
            out += SyntaxSpan(i, end, stringStyle)
            i = end
            continue
        }
        if (ch == '@' && i + 1 < n && isIdentStart(code[i + 1])) {
            var end = i + 2
            while (end < n && (isIdentPart(code[end]) || code[end] == '-')) end++
            out += SyntaxSpan(i, end, ruleStyle)
            i = end
            continue
        }
        if (ch == '#' && i + 1 < n && isHexDigit(code[i + 1])) {
            var end = i + 1
            while (end < n && isHexDigit(code[end])) end++
            out += SyntaxSpan(i, end, numberStyle)
            i = end
            continue
        }
        if (ch.isDigit() && (i == 0 || !isIdentPart(code[i - 1]))) {
            var end = scanNumber(code, i)
            while (end < n && (code[end].isLetter() || code[end] == '%')) end++
            out += SyntaxSpan(i, end, numberStyle)
            i = end
            continue
        }
        if (isIdentStart(ch) || (ch == '-' && i + 1 < n && code[i + 1] == '-')) {
            var end = i + 1
            while (end < n && (isIdentPart(code[end]) || code[end] == '-')) end++
            if (nextNonSpaceChar(code, end) == ':') {
                out += SyntaxSpan(i, end, propStyle)
            }
            i = end
            continue
        }
        i++
    }
    return out
}

private fun tokenizeMarkdownCode(code: String, syntax: SyntaxPalette): List<SyntaxSpan> {
    val out = ArrayList<SyntaxSpan>(32)
    val headingStyle = SpanStyle(color = syntax.function)
    val codeStyle = SpanStyle(color = syntax.string)
    val markerStyle = SpanStyle(color = syntax.keyword)
    val n = code.length
    var pos = 0
    while (pos < n) {
        val nl = code.indexOf('\n', pos).let { if (it < 0) n else it }
        var i = pos
        while (i < nl && code[i] == ' ') i++
        if (i < nl && code[i] == '#') {
            out += SyntaxSpan(i, nl, headingStyle)
            pos = nl + 1
            continue
        }
        while (i < nl) {
            when (code[i]) {
                '`' -> {
                    val close = code.indexOf('`', i + 1)
                    if (close in (i + 1) until nl) {
                        out += SyntaxSpan(i, close + 1, codeStyle)
                        i = close + 1
                    } else i++
                }
                '*', '_' -> {
                    val mark = code[i]
                    var end = i
                    while (end < nl && code[end] == mark) end++
                    out += SyntaxSpan(i, end, markerStyle)
                    i = end
                }
                else -> i++
            }
        }
        pos = nl + 1
    }
    return out
}
