package dev.modex

import java.io.File
import org.junit.Assert.assertTrue
import org.junit.Test

class ModexDesignSystemGuardTest {
    private val forbiddenPattern = Regex(
        """androidx\.compose\.material3\.(Button|OutlinedButton|FilledTonalButton|TextButton|IconButton|FilledIconButton|FilterChip|InputChip|DropdownMenuItem)\b""",
    )

    private fun resolveSourceDir(): File {
        val candidates = listOf(
            File("src/main/java/dev/modex"),
            File("app/src/main/java/dev/modex"),
            File("android/app/src/main/java/dev/modex"),
        )
        return candidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${File(".").absolutePath}")
    }

    @Test
    fun noScreenBypassesModexButtonsWrappers() {
        val srcDir = resolveSourceDir()
        val offenders = mutableListOf<String>()
        val files = srcDir.listFiles { file -> file.extension == "kt" && file.name != "ModexButtons.kt" }
            ?.sortedBy { it.name }
            .orEmpty()
        assertTrue("Expected Kotlin source files under ${srcDir.path}", files.isNotEmpty())
        for (file in files) {
            file.readLines().forEachIndexed { idx, line ->
                val match = forbiddenPattern.find(line)
                if (match != null) {
                    offenders += "${file.name}:${idx + 1}: ${line.trim()}"
                }
            }
        }
        assertTrue(
            "Use dev.modex.* wrappers from ModexButtons.kt instead of raw Material 3 controls:\n" +
                offenders.joinToString("\n"),
            offenders.isEmpty(),
        )
    }

    @Test
    fun noButtonOverridesFullPillShapeWithRoundedCornerShape() {
        val srcDir = resolveSourceDir()
        val buttonStart = Regex("""\b(Button|OutlinedButton|FilledTonalButton|FilledIconButton)\s*\(""")
        val offenders = mutableListOf<String>()
        val files = srcDir.listFiles { file -> file.extension == "kt" && file.name != "ModexButtons.kt" }
            ?.sortedBy { it.name }
            .orEmpty()
        for (file in files) {
            val content = file.readText()
            buttonStart.findAll(content).forEach { match ->
                // Walk matched parentheses for this call's argument list, skipping strings/chars/comments.
                val openIdx = match.range.last
                var depth = 1
                var i = openIdx + 1
                var inLineComment = false
                var inBlockComment = false
                var inTripleQuote = false
                var inString = false
                var inChar = false
                val topLevel = StringBuilder()
                var nestedDepth = 0
                while (i < content.length && depth > 0) {
                    val ch = content[i]
                    val next = content.getOrNull(i + 1)
                    when {
                        inLineComment -> if (ch == '\n') inLineComment = false
                        inBlockComment -> if (ch == '*' && next == '/') { inBlockComment = false; i++ }
                        inTripleQuote -> if (ch == '"' && content.startsWith("\"\"\"", i)) { inTripleQuote = false; i += 2 }
                        inString -> if (ch == '\\') i++ else if (ch == '"') inString = false
                        inChar -> if (ch == '\\') i++ else if (ch == '\'') inChar = false
                        ch == '/' && next == '/' -> { inLineComment = true; i++ }
                        ch == '/' && next == '*' -> { inBlockComment = true; i++ }
                        ch == '"' && content.startsWith("\"\"\"", i) -> { inTripleQuote = true; i += 2 }
                        ch == '"' -> inString = true
                        ch == '\'' -> inChar = true
                        ch == '(' -> { depth++; nestedDepth++ }
                        ch == ')' -> {
                            depth--
                            if (depth > 0) nestedDepth = (nestedDepth - 1).coerceAtLeast(0)
                        }
                        ch == '{' -> nestedDepth++
                        ch == '}' -> nestedDepth = (nestedDepth - 1).coerceAtLeast(0)
                        else -> if (nestedDepth == 0) topLevel.append(ch)
                    }
                    i++
                }
                if (Regex("""\bshape\s*=\s*RoundedCornerShape\b""").containsMatchIn(topLevel)) {
                    val lineNo = content.substring(0, match.range.first).count { it == '\n' } + 1
                    offenders += "${file.name}:$lineNo: ${match.value.trim()} overrides shape with RoundedCornerShape"
                }
            }
        }
        assertTrue(
            "Buttons must inherit CircleShape Full-Pill default from ModexButtons.kt:\n" +
                offenders.joinToString("\n"),
            offenders.isEmpty(),
        )
    }
}
