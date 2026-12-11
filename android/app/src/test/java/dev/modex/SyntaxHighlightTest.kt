package dev.modex

import androidx.compose.ui.text.font.FontStyle
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SyntaxHighlightTest {
    private val syntax = CatppuccinMochaSyntax

    private fun tokenColor(code: String, lang: String, needle: String): androidx.compose.ui.graphics.Color? {
        val start = code.indexOf(needle)
        assertTrue("Needle '$needle' not found", start >= 0)
        val end = start + needle.length
        return tokenizeCode(code, lang, syntax).lastOrNull { it.start <= start && it.end >= end }?.style?.color
    }

    @Test
    fun goCodeHighlightsKeywordsBuiltinsFunctionsTypesAndConstantsAccurately() {
        val code = """
            func twoSum(nums []int, target int) []int {
                // don't break on apostrophe
                url := "https://example.com/a//b"
                seen := make(map[int]int, len(nums))
                fmt.Println(url)
                return nil
            }
        """.trimIndent()
        val spans = tokenizeCode(code, "go", syntax)
        assertTrue(spans.isNotEmpty())

        assertEquals(syntax.keyword, tokenColor(code, "go", "func"))
        assertEquals(syntax.keyword, tokenColor(code, "go", "return"))
        assertEquals(syntax.function, tokenColor(code, "go", "twoSum"))
        assertEquals(syntax.function, tokenColor(code, "go", "make"))
        assertEquals(syntax.function, tokenColor(code, "go", "len"))
        assertEquals(syntax.function, tokenColor(code, "go", "Println"))
        assertEquals(syntax.type, tokenColor(code, "go", "int"))
        assertEquals(syntax.number, tokenColor(code, "go", "nil"))

        // Double slashes inside a string literal must NEVER turn into a comment.
        val urlStart = code.indexOf("\"https://example.com/a//b\"")
        val urlEnd = urlStart + "\"https://example.com/a//b\"".length
        assertEquals(syntax.string, tokenColor(code, "go", "https://example.com/a//b"))
        assertFalse(spans.any { it.start >= urlStart && it.end <= urlEnd && it.style.color == syntax.comment })

        // Comment stays italic comment and apostrophe doesn't swallow the next line.
        val commentStart = code.indexOf("// don't")
        assertTrue(spans.any { it.start == commentStart && it.style.color == syntax.comment && it.style.fontStyle == FontStyle.Italic })
    }

    @Test
    fun languageIsolationAndBroadLanguageCoverageWorkWithoutBleed() {
        // C++ should highlight void/namespace, NOT Kotlin/Go keywords like fun/val/chan.
        val cpp = "namespace app { void run(int val, int chan) { return; } }"
        assertEquals(syntax.keyword, tokenColor(cpp, "c++", "namespace"))
        assertEquals(syntax.type, tokenColor(cpp, "c++", "void"))
        assertFalse(tokenColor(cpp, "c++", "val") == syntax.keyword)
        assertFalse(tokenColor(cpp, "c++", "chan") == syntax.keyword)

        // Python triple-quoted multiline string, decorator, and None.
        val py = "@cache\ndef fetch():\n    \"\"\"line1\n    # not comment\n    \"\"\"\n    return None"
        assertEquals(syntax.annotation, tokenColor(py, "python", "@cache"))
        assertEquals(syntax.keyword, tokenColor(py, "python", "def"))
        assertEquals(syntax.string, tokenColor(py, "python", "# not comment"))
        assertEquals(syntax.number, tokenColor(py, "python", "None"))

        // SQL case-insensitive keywords + -- comment.
        val sql = "select id from users where active = 1 -- only active"
        assertEquals(syntax.keyword, tokenColor(sql, "sql", "select"))
        assertEquals(syntax.keyword, tokenColor(sql, "sql", "where"))
        assertEquals(syntax.comment, tokenColor(sql, "sql", "-- only active"))

        // HTML comment + tag + attribute + string.
        val html = "<!-- header --><div class=\"hero\">Hello</div>"
        assertEquals(syntax.comment, tokenColor(html, "html", "<!-- header -->"))
        assertEquals(syntax.keyword, tokenColor(html, "html", "div"))
        assertEquals(syntax.string, tokenColor(html, "html", "\"hero\""))

        // TOML section + key + value.
        val toml = "[server]\nport = 8080\nenabled = true"
        assertEquals(syntax.type, tokenColor(toml, "toml", "[server]"))
        assertEquals(syntax.function, tokenColor(toml, "toml", "port"))
        assertEquals(syntax.number, tokenColor(toml, "toml", "8080"))
        assertEquals(syntax.number, tokenColor(toml, "toml", "true"))

        // Markdown fenced code block is no longer silently dropped.
        assertTrue(tokenizeCode("# Title\n**bold** and `code`", "markdown", syntax).isNotEmpty())
    }

    @Test
    fun languageAliasesAndInferenceFallbackWorkWithoutBleed() {
        assertEquals("shell", detectSyntaxLanguage("Dockerfile"))
        assertEquals("shell", detectSyntaxLanguage("Makefile"))
        assertEquals("toml", detectSyntaxLanguage("config.ini"))
        assertEquals("kotlin", detectSyntaxLanguage("main.dart"))
        assertEquals("python", detectSyntaxLanguage("app.rb"))
        assertEquals("rust", detectSyntaxLanguage("build.zig"))

        // Untagged fenced code blocks (or "code" info string) infer CSS/JS/JSON/Diff/SQL cleanly.
        val untaggedCss = ":root {\n  --bg: #050816;\n  --accent: #22d3ee;\n}"
        assertEquals("css", inferSyntaxLanguage(untaggedCss))
        assertTrue(tokenizeCode(untaggedCss, "", syntax).isNotEmpty())
        assertTrue(tokenizeCode(untaggedCss, "code", syntax).isNotEmpty())

        val untaggedJson = "{\"status\": \"ok\", \"count\": 2}"
        assertEquals("json", inferSyntaxLanguage(untaggedJson))
        assertEquals(syntax.number, tokenColor(untaggedJson, "", "2"))

        val untaggedDiff = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n+return nil"
        assertEquals("diff", inferSyntaxLanguage(untaggedDiff))
        assertEquals(syntax.string, tokenColor(untaggedDiff, "code", "+return nil"))

        // Plain prose & ambiguous lines must not be falsely highlighted as code or misclassified.
        assertEquals("", inferSyntaxLanguage("All checks passed cleanly for checkout flow."))
        assertEquals("", inferSyntaxLanguage("Select an Orchestrator run from Sessions."))
        assertEquals("", inferSyntaxLanguage("Check logs and\ngo back to home screen."))
        assertEquals("", inferSyntaxLanguage("--- Summary ---\nDone."))
        assertEquals("", inferSyntaxLanguage("package com.example;"))
        assertEquals("js", inferSyntaxLanguage("interface Box {\n  width: number;\n  height: number;\n}"))
        assertEquals("shell", inferSyntaxLanguage("go test ./...\nnode --check app.js"))
        assertTrue(tokenizeCode("All checks passed cleanly for checkout flow.", "code", syntax).isEmpty())
    }
}
