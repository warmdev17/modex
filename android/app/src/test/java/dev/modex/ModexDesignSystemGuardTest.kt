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
}
