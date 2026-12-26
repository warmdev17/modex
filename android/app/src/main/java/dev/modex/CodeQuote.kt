package dev.modex

import java.util.Locale

internal const val MAX_QUOTE_LINES = 40
internal const val MAX_QUOTE_CHARS = 4_000
private const val QUOTE_TRUNCATION_MARKER = "… (truncated)"

internal fun normalizeQuotePath(path: String): String =
    path.replace("\r", "")
        .replace("\n", "")
        .trim()
        .replace('\\', '/')
        .removePrefix("./")

internal fun detectQuoteLanguage(path: String): String {
    val name = normalizeQuotePath(path).substringAfterLast('/').lowercase(Locale.ROOT)
    if (name == "dockerfile") return "dockerfile"
    if (name == "makefile") return "makefile"
    val ext = name.substringAfterLast('.', "")
    return when (ext) {
        "kt", "kts" -> "kt"
        "java" -> "java"
        "go" -> "go"
        "rs" -> "rust"
        "ts" -> "ts"
        "tsx" -> "tsx"
        "js", "mjs", "cjs" -> "js"
        "jsx" -> "jsx"
        "py", "pyi" -> "python"
        "rb" -> "ruby"
        "c", "h" -> "c"
        "cpp", "cc", "cxx", "hpp", "hh", "hxx" -> "cpp"
        "cs" -> "csharp"
        "swift" -> "swift"
        "dart" -> "dart"
        "sh", "bash", "zsh", "fish" -> "sh"
        "sql" -> "sql"
        "json", "jsonl" -> "json"
        "yml", "yaml" -> "yaml"
        "toml" -> "toml"
        "ini", "conf", "properties" -> "ini"
        "html", "htm" -> "html"
        "xml", "svg" -> "xml"
        "css" -> "css"
        "scss" -> "scss"
        "less" -> "less"
        "md", "markdown" -> "md"
        "diff", "patch" -> "diff"
        "graphql", "gql" -> "graphql"
        "proto" -> "protobuf"
        "gradle" -> "groovy"
        "vue" -> "vue"
        "svelte" -> "svelte"
        "php" -> "php"
        "lua" -> "lua"
        "zig" -> "zig"
        "ex", "exs" -> "elixir"
        else -> ""
    }
}

internal fun quoteFenceFor(content: String): String {
    var maxRun = 2
    var run = 0
    for (ch in content) {
        if (ch == '`') {
            run++
            if (run > maxRun) maxRun = run
        } else {
            run = 0
        }
    }
    return "`".repeat(maxRun + 1)
}

internal fun toggleQuoteSelection(current: Pair<Int, Int>?, tapped: Int): Pair<Int, Int>? = when {
    current == null -> tapped to tapped
    current.first == current.second && current.first == tapped -> null
    current.first == current.second -> minOf(current.first, tapped) to maxOf(current.first, tapped)
    else -> tapped to tapped
}

private fun buildFencedQuote(
    header: String,
    lang: String,
    selectedLines: List<String>,
    alreadyTruncated: Boolean,
): String {
    var bodyLines = selectedLines
    var truncated = alreadyTruncated
    val body = buildString {
        append(bodyLines.joinToString("\n"))
    }
    val initialFence = quoteFenceFor(body)
    val safeLang = lang.trim().lowercase(Locale.ROOT).filter { it.isLetterOrDigit() || it == '_' || it == '-' || it == '+' }

    fun assemble(text: String, isTruncated: Boolean): String {
        val withMarker = if (isTruncated) {
            if (text.isEmpty()) QUOTE_TRUNCATION_MARKER else "$text\n$QUOTE_TRUNCATION_MARKER"
        } else {
            text
        }
        val fence = quoteFenceFor(withMarker)
        return "$header\n$fence$safeLang\n$withMarker\n$fence"
    }

    val full = assemble(body, truncated)
    if (full.length <= MAX_QUOTE_CHARS) return full

    truncated = true
    val overhead = "$header\n$initialFence$safeLang\n\n$QUOTE_TRUNCATION_MARKER\n$initialFence".length
    val maxBodyChars = (MAX_QUOTE_CHARS - overhead).coerceAtLeast(0)
    // Trim whole lines first so snippets break cleanly when possible.
    if (bodyLines.size > 1) {
        val fitted = mutableListOf<String>()
        var used = 0
        for (line in bodyLines) {
            val extra = if (fitted.isEmpty()) line.length else line.length + 1
            if (used + extra > maxBodyChars) break
            fitted += line
            used += extra
        }
        if (fitted.isNotEmpty()) {
            val candidate = assemble(fitted.joinToString("\n"), true)
            if (candidate.length <= MAX_QUOTE_CHARS) return candidate
        }
    }
    // Single very long line or fence expansion: slice strictly by code-unit budget without splitting surrogate pairs.
    var budget = maxBodyChars
    var slice = body.take(budget)
    if (slice.isNotEmpty() && Character.isHighSurrogate(slice.last())) {
        slice = slice.dropLast(1)
    }
    var result = assemble(slice, true)
    while (result.length > MAX_QUOTE_CHARS && budget > 0) {
        budget = (budget - (result.length - MAX_QUOTE_CHARS).coerceAtLeast(1)).coerceAtLeast(0)
        slice = body.take(budget)
        if (slice.isNotEmpty() && Character.isHighSurrogate(slice.last())) {
            slice = slice.dropLast(1)
        }
        result = assemble(slice, true)
    }
    return result.take(MAX_QUOTE_CHARS)
}

internal fun formatCodeQuote(
    path: String,
    startLine: Int,
    endLine: Int,
    text: String,
    language: String = detectQuoteLanguage(path),
): String {
    if (text.isEmpty()) return ""
    val normalized = text.replace("\r\n", "\n").replace('\r', '\n')
    val allLines = normalized.split('\n')
    if (allLines.isEmpty()) return ""
    val lo = minOf(startLine, endLine).coerceIn(1, allLines.size)
    val hi = maxOf(startLine, endLine).coerceIn(lo, allLines.size)
    val rawSlice = allLines.subList(lo - 1, hi)
    val truncatedByLines = rawSlice.size > MAX_QUOTE_LINES
    val capped = if (truncatedByLines) rawSlice.take(MAX_QUOTE_LINES) else rawSlice
    val cleanPath = normalizeQuotePath(path).ifBlank { "file" }
    val rangeRef = if (lo == hi) "#L$lo" else "#L$lo-L$hi"
    return buildFencedQuote(
        header = "@$cleanPath$rangeRef",
        lang = language,
        selectedLines = capped,
        alreadyTruncated = truncatedByLines,
    )
}

internal fun formatDiffQuote(
    path: String,
    staged: Boolean,
    lines: List<String>,
    startIdx: Int,
    endIdx: Int,
): String {
    if (lines.isEmpty()) return ""
    val lo = minOf(startIdx, endIdx).coerceIn(0, lines.lastIndex)
    val hi = maxOf(startIdx, endIdx).coerceIn(lo, lines.lastIndex)
    val rawSlice = lines.subList(lo, hi + 1).map { it.removeSuffix("\r") }
    val truncatedByLines = rawSlice.size > MAX_QUOTE_LINES
    val capped = if (truncatedByLines) rawSlice.take(MAX_QUOTE_LINES) else rawSlice
    val cleanPath = normalizeQuotePath(path).ifBlank { "diff" }
    val label = if (staged) "staged diff" else "unstaged diff"
    return buildFencedQuote(
        header = "@$cleanPath ($label)",
        lang = "diff",
        selectedLines = capped,
        alreadyTruncated = truncatedByLines,
    )
}

internal fun appendQuoteToDraft(currentDraft: String, quote: String): String {
    val cleanQuote = quote.trim()
    if (cleanQuote.isEmpty()) return currentDraft
    if (currentDraft.isBlank()) return "$cleanQuote\n\n"
    return "${currentDraft.trimEnd()}\n\n$cleanQuote\n\n"
}
