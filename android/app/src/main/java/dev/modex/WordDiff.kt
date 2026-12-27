package dev.modex

/** Upper bound on either line length so minified lines skip O(N*M) token diffing. */
internal const val MAX_WORD_DIFF_LINE_CHARS = 600

/** Upper bound on trimmed middle-section token product (220 * 220 = 48,400 cells). */
internal const val MAX_WORD_DIFF_TOKENS = 220

private const val MAX_WORD_DIFF_LCS_CELLS = MAX_WORD_DIFF_TOKENS * MAX_WORD_DIFF_TOKENS

// Include \p{M} alongside \p{L} so decomposed Unicode/Vietnamese combining marks stay inside their word token.
private val WORD_DIFF_TOKEN_RE = Regex("""[\p{L}\p{M}\p{N}_]+|\s+|[^\s\p{L}\p{M}\p{N}_]""")

internal data class WordDiffSpan(
    val start: Int,
    val end: Int,
    val changed: Boolean,
)

internal data class WordDiffPair(
    val left: List<WordDiffSpan>,
    val right: List<WordDiffSpan>,
)

private data class WordDiffToken(
    val text: String,
    val start: Int,
    val end: Int,
)

private fun tokenizeForWordDiff(line: String): List<WordDiffToken> {
    if (line.isEmpty()) return emptyList()
    val tokens = ArrayList<WordDiffToken>()
    for (match in WORD_DIFF_TOKEN_RE.findAll(line)) {
        tokens.add(WordDiffToken(match.value, match.range.first, match.range.last + 1))
    }
    return if (tokens.isEmpty()) listOf(WordDiffToken(line, 0, line.length)) else tokens
}

private fun pushWordDiffSpan(
    out: MutableList<WordDiffSpan>,
    start: Int,
    end: Int,
    changed: Boolean,
) {
    if (end <= start) return
    val last = out.lastOrNull()
    if (last != null && last.changed == changed && last.end == start) {
        out[out.lastIndex] = last.copy(end = end)
    } else {
        out.add(WordDiffSpan(start = start, end = end, changed = changed))
    }
}

/**
 * Computes token-level inline diff spans for a paired removed/added line using
 * prefix/suffix trimming plus bounded LCS dynamic programming.
 * Returns `null` when either line exceeds [MAX_WORD_DIFF_LINE_CHARS] or the
 * trimmed token product exceeds [MAX_WORD_DIFF_TOKENS]^2.
 */
internal fun computeWordDiff(oldLine: String, newLine: String): WordDiffPair? {
    if (oldLine.length > MAX_WORD_DIFF_LINE_CHARS || newLine.length > MAX_WORD_DIFF_LINE_CHARS) {
        return null
    }

    if (oldLine == newLine) {
        return WordDiffPair(
            left = if (oldLine.isNotEmpty()) listOf(WordDiffSpan(0, oldLine.length, changed = false)) else emptyList(),
            right = if (newLine.isNotEmpty()) listOf(WordDiffSpan(0, newLine.length, changed = false)) else emptyList(),
        )
    }

    val oldTokens = tokenizeForWordDiff(oldLine)
    val newTokens = tokenizeForWordDiff(newLine)

    var prefixLen = 0
    val minLen = minOf(oldTokens.size, newTokens.size)
    while (prefixLen < minLen && oldTokens[prefixLen].text == newTokens[prefixLen].text) {
        prefixLen++
    }

    var suffixLen = 0
    val maxSuffix = minLen - prefixLen
    while (
        suffixLen < maxSuffix &&
        oldTokens[oldTokens.size - 1 - suffixLen].text == newTokens[newTokens.size - 1 - suffixLen].text
    ) {
        suffixLen++
    }

    val oldMidEnd = oldTokens.size - suffixLen
    val newMidEnd = newTokens.size - suffixLen
    val m = oldMidEnd - prefixLen
    val n = newMidEnd - prefixLen
    if (m.toLong() * n.toLong() > MAX_WORD_DIFF_LCS_CELLS.toLong()) {
        return null
    }

    val left = ArrayList<WordDiffSpan>()
    val right = ArrayList<WordDiffSpan>()

    if (prefixLen > 0) {
        val prefixEnd = oldTokens[prefixLen - 1].end
        pushWordDiffSpan(left, 0, prefixEnd, changed = false)
        pushWordDiffSpan(right, 0, prefixEnd, changed = false)
    }

    when {
        m == 0 && n > 0 -> {
            pushWordDiffSpan(right, newTokens[prefixLen].start, newTokens[newMidEnd - 1].end, changed = true)
        }
        n == 0 && m > 0 -> {
            pushWordDiffSpan(left, oldTokens[prefixLen].start, oldTokens[oldMidEnd - 1].end, changed = true)
        }
        m > 0 && n > 0 -> {
            val cols = n + 1
            val dp = IntArray((m + 1) * cols)
            for (i in m - 1 downTo 0) {
                val rowOffset = i * cols
                val nextRowOffset = (i + 1) * cols
                val oldText = oldTokens[prefixLen + i].text
                for (j in n - 1 downTo 0) {
                    if (oldText == newTokens[prefixLen + j].text) {
                        dp[rowOffset + j] = dp[nextRowOffset + j + 1] + 1
                    } else {
                        val down = dp[nextRowOffset + j]
                        val rightVal = dp[rowOffset + j + 1]
                        dp[rowOffset + j] = if (down >= rightVal) down else rightVal
                    }
                }
            }

            var i = 0
            var j = 0
            while (i < m && j < n) {
                val oldTok = oldTokens[prefixLen + i]
                val newTok = newTokens[prefixLen + j]
                if (oldTok.text == newTok.text) {
                    pushWordDiffSpan(left, oldTok.start, oldTok.end, changed = false)
                    pushWordDiffSpan(right, newTok.start, newTok.end, changed = false)
                    i++
                    j++
                } else if (dp[(i + 1) * cols + j] >= dp[i * cols + (j + 1)]) {
                    pushWordDiffSpan(left, oldTok.start, oldTok.end, changed = true)
                    i++
                } else {
                    pushWordDiffSpan(right, newTok.start, newTok.end, changed = true)
                    j++
                }
            }
            while (i < m) {
                val oldTok = oldTokens[prefixLen + i]
                pushWordDiffSpan(left, oldTok.start, oldTok.end, changed = true)
                i++
            }
            while (j < n) {
                val newTok = newTokens[prefixLen + j]
                pushWordDiffSpan(right, newTok.start, newTok.end, changed = true)
                j++
            }
        }
    }

    if (suffixLen > 0) {
        pushWordDiffSpan(left, oldTokens[oldMidEnd].start, oldLine.length, changed = false)
        pushWordDiffSpan(right, newTokens[newMidEnd].start, newLine.length, changed = false)
    }

    return WordDiffPair(left = left, right = right)
}

/**
 * Pairs consecutive [DiffRowKind.DEL] and [DiffRowKind.ADD] runs within [rows]
 * and maps each paired row index to its inline [WordDiffSpan] list.
 * Runs are flushed at [DiffRowKind.CONTEXT], [DiffRowKind.HUNK], or when a new
 * [DiffRowKind.DEL] begins after an [DiffRowKind.ADD] run.
 */
internal fun computeWordDiffByRowIndex(rows: List<DiffRow>): Map<Int, List<WordDiffSpan>> {
    if (rows.isEmpty()) return emptyMap()
    val result = HashMap<Int, List<WordDiffSpan>>()
    val pendingDels = ArrayList<Int>()
    val pendingAdds = ArrayList<Int>()

    fun flushPairs() {
        val pairCount = minOf(pendingDels.size, pendingAdds.size)
        for (k in 0 until pairCount) {
            val delIdx = pendingDels[k]
            val addIdx = pendingAdds[k]
            val delBody = diffRowSignAndContent(rows[delIdx]).second
            val addBody = diffRowSignAndContent(rows[addIdx]).second
            val pair = computeWordDiff(delBody, addBody)
            if (pair != null) {
                result[delIdx] = pair.left
                result[addIdx] = pair.right
            }
        }
        pendingDels.clear()
        pendingAdds.clear()
    }

    for (i in rows.indices) {
        when (rows[i].kind) {
            DiffRowKind.DEL -> {
                if (pendingAdds.isNotEmpty()) flushPairs()
                pendingDels.add(i)
            }
            DiffRowKind.ADD -> pendingAdds.add(i)
            DiffRowKind.CONTEXT, DiffRowKind.HUNK -> flushPairs()
        }
    }
    flushPairs()
    return result
}
