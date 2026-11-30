package dev.modex

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString

internal const val SYNTAX_HIGHLIGHT_LIMIT = 32_768

private val kotlinGoRustKeywords = Regex(
    """\b(?:fun|val|var|class|object|interface|enum|data|sealed|internal|private|public|protected|override|open|abstract|return|if|else|when|for|while|do|try|catch|finally|throw|import|package|suspend|inline|companion|null|true|false|this|super|is|in|as|by|func|type|struct|map|chan|go|defer|select|case|default|switch|range|const|fn|let|mut|pub|impl|trait|match|use|mod|async|await|break|continue)\b""",
)
private val pyKeywords = Regex(
    """\b(?:def|class|return|if|elif|else|for|while|try|except|finally|raise|import|from|as|with|yield|lambda|pass|break|continue|and|or|not|in|is|None|True|False|async|await|nonlocal|global)\b""",
)
private val jsKeywords = Regex(
    """\b(?:function|const|let|var|class|extends|return|if|else|switch|case|default|for|while|do|try|catch|finally|throw|import|export|from|new|this|super|typeof|instanceof|in|of|async|await|null|undefined|true|false|interface|type|enum|readonly)\b""",
)
private val shKeywords = Regex(
    """\b(?:if|then|else|elif|fi|for|in|do|done|while|case|esac|function|export|local|readonly|set|unset|return|exit|echo|printf|cd|source)\b""",
)
private val stringLiteral = Regex("""(?:"(?:[^"\\\r\n]|\\.)*"|'(?:[^'\\\r\n]|\\.)*'|`[^`\r\n]*`)""")
private val numberLiteral = Regex("""\b0x[0-9a-fA-F]+\b|\b[0-9]+(?:\.[0-9]+)?\b""")
private val slashComment = Regex("""//[^\r\n]*|/\*[\s\S]*?\*/""")
private val hashComment = Regex("""#[^\r\n]*""")
private val typeIdent = Regex("""\b[A-Z][A-Za-z0-9_]*\b""")
private val jsonKey = Regex(""""(?:[^"\\\r\n]|\\.)*"(?=\s*:)""")

internal fun detectSyntaxLanguage(nameOrHint: String): String {
    val clean = nameOrHint.trim().lowercase().substringAfterLast('/')
    val ext = clean.substringAfterLast('.', clean)
    return when (ext) {
        "kt", "kts", "kotlin" -> "kotlin"
        "go", "golang" -> "go"
        "rs", "rust" -> "rust"
        "java", "c", "h", "cpp", "hpp", "cs", "swift" -> "c-like"
        "py", "pyi", "python" -> "python"
        "js", "jsx", "ts", "tsx", "mjs", "cjs", "javascript", "typescript" -> "js"
        "sh", "bash", "zsh", "fish", "shell" -> "shell"
        "json", "jsonl" -> "json"
        "yml", "yaml", "toml" -> "yaml"
        "diff", "patch" -> "diff"
        "md", "markdown" -> "markdown"
        else -> ""
    }
}

internal fun highlightCode(
    code: String,
    languageHint: String,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
): AnnotatedString = buildAnnotatedString {
    append(code)
    if (code.isEmpty() || code.length > SYNTAX_HIGHLIGHT_LIMIT) return@buildAnnotatedString
    val lang = detectSyntaxLanguage(languageHint)
    if (lang == "diff") {
        var pos = 0
        code.split('\n').forEach { line ->
            val end = (pos + line.length).coerceAtMost(code.length)
            val style = when {
                line.startsWith("+++") || line.startsWith("---") -> SpanStyle(color = syntax.type)
                line.startsWith("@@") -> SpanStyle(color = syntax.diffHunk)
                line.startsWith("+") -> SpanStyle(color = syntax.diffAdd)
                line.startsWith("-") -> SpanStyle(color = syntax.diffDel)
                else -> null
            }
            if (style != null && end > pos) addStyle(style, pos, end)
            pos = end + 1
        }
        return@buildAnnotatedString
    }
    if (lang.isEmpty()) return@buildAnnotatedString

    fun apply(regex: Regex, color: Color) {
        for (m in regex.findAll(code)) {
            addStyle(SpanStyle(color = color), m.range.first, m.range.last + 1)
        }
    }

    when (lang) {
        "kotlin", "go", "rust", "c-like" -> {
            apply(typeIdent, syntax.type)
            apply(kotlinGoRustKeywords, syntax.keyword)
            apply(numberLiteral, syntax.number)
            apply(stringLiteral, syntax.string)
            apply(slashComment, syntax.comment)
        }
        "python" -> {
            apply(typeIdent, syntax.type)
            apply(pyKeywords, syntax.keyword)
            apply(numberLiteral, syntax.number)
            apply(stringLiteral, syntax.string)
            apply(hashComment, syntax.comment)
        }
        "js" -> {
            apply(typeIdent, syntax.type)
            apply(jsKeywords, syntax.keyword)
            apply(numberLiteral, syntax.number)
            apply(stringLiteral, syntax.string)
            apply(slashComment, syntax.comment)
        }
        "shell" -> {
            apply(shKeywords, syntax.keyword)
            apply(numberLiteral, syntax.number)
            apply(stringLiteral, syntax.string)
            apply(hashComment, syntax.comment)
        }
        "json" -> {
            apply(numberLiteral, syntax.number)
            apply(Regex("""\b(?:true|false|null)\b"""), syntax.keyword)
            apply(stringLiteral, syntax.string)
            apply(jsonKey, syntax.type)
        }
        "yaml" -> {
            apply(Regex("""(?m)^[ \t]*[A-Za-z0-9_.-]+(?=:)"""), syntax.type)
            apply(numberLiteral, syntax.number)
            apply(stringLiteral, syntax.string)
            apply(hashComment, syntax.comment)
        }
    }
}
