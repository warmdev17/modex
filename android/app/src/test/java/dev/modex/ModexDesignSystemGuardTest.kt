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
        val buttonStart = Regex("""\b(Button|OutlinedButton|FilledTonalButton|FilledIconButton|FilterChip|InputChip)\s*\(""")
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
            "Buttons and chips must inherit CircleShape Full-Pill default from ModexButtons.kt:\n" +
                offenders.joinToString("\n"),
            offenders.isEmpty(),
        )
    }

    @Test
    fun segmentedControlAndPickerUseConcentricFullPill() {
        val sheetsFile = File(resolveSourceDir(), "ModexSheets.kt")
        val content = sheetsFile.readText()

        fun extractFunctionBody(signature: String): String {
            val start = content.indexOf(signature)
            assertTrue("Expected $signature in ${sheetsFile.name}", start >= 0)
            val braceStart = content.indexOf('{', start)
            assertTrue("Expected opening brace for $signature", braceStart >= 0)
            var depth = 0
            var i = braceStart
            var inLineComment = false
            var inBlockComment = false
            var inString = false
            var inChar = false
            while (i < content.length) {
                val ch = content[i]
                val next = content.getOrNull(i + 1)
                when {
                    inLineComment -> if (ch == '\n') inLineComment = false
                    inBlockComment -> if (ch == '*' && next == '/') { inBlockComment = false; i++ }
                    inString -> if (ch == '\\') i++ else if (ch == '"') inString = false
                    inChar -> if (ch == '\\') i++ else if (ch == '\'') inChar = false
                    ch == '/' && next == '/' -> { inLineComment = true; i++ }
                    ch == '/' && next == '*' -> { inBlockComment = true; i++ }
                    ch == '"' -> inString = true
                    ch == '\'' -> inChar = true
                    ch == '{' -> depth++
                    ch == '}' -> {
                        depth--
                        if (depth == 0) return content.substring(braceStart, i + 1)
                    }
                }
                i++
            }
            error("Unbalanced braces in $signature")
        }

        val segmentedBody = extractFunctionBody("internal fun <T> ModexSegmentedControl(")
        val pickerBody = extractFunctionBody("internal fun ModexPickerButton(")

        assertTrue(
            "ModexSegmentedControl must use CircleShape instead of RoundedCornerShape",
            !segmentedBody.contains("RoundedCornerShape") && segmentedBody.contains("CircleShape"),
        )
        assertTrue(
            "ModexSegmentedControl must not use clickable Surface(onClick = ...) to avoid M3 minimumInteractiveComponentSize vertical padding distortion",
            !Regex("""Surface\s*\([^)]*\bonClick\s*=""").containsMatchIn(segmentedBody),
        )
        assertTrue(
            "ModexSegmentedControl must use exactly one outer Surface track (never nest an inner Surface inside segments)",
            Regex("""\bSurface\s*\(""").findAll(segmentedBody).count() == 1,
        )
        assertTrue(
            "ModexPickerButton must use CircleShape instead of RoundedCornerShape",
            !pickerBody.contains("RoundedCornerShape") && pickerBody.contains("CircleShape"),
        )
    }
}
