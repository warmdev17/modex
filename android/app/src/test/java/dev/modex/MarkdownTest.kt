package dev.modex

import org.commonmark.node.*
import org.commonmark.ext.gfm.tables.TableBlock
import org.junit.Assert.*
import org.junit.Test

class MarkdownTest {
    @Test fun fencedCodePreservesWhitespaceAndLanguage() {
        val code = markdownDocument("```kotlin\n  val x = 1\n\n  println(x)\n```").firstChild as FencedCodeBlock
        assertEquals("kotlin", code.info)
        assertEquals("  val x = 1\n\n  println(x)\n", code.literal)
    }
    @Test fun streamingFenceStillRendersCode() {
        assertEquals("echo hi\n", (markdownDocument("```sh\necho hi").firstChild as FencedCodeBlock).literal)
    }
    @Test fun parsesNestedListsAndTable() {
        val doc = markdownDocument("- one\n  - two\n\n| A | B |\n| --- | --- |\n| 1 | 2 |")
        assertTrue(doc.firstChild is BulletList)
        assertTrue(doc.lastChild is TableBlock)
        assertTrue(doc.firstChild.firstChild.firstChild.next is BulletList)
    }
    @Test fun unsafeLinkDoesNotBecomeClickable() {
        assertFalse(isSafeMarkdownLink("javascript:alert(1)"))
        assertFalse(isSafeMarkdownLink("file:///etc/passwd"))
        assertTrue(isSafeMarkdownLink("https://example.com"))
    }
    @Test fun htmlRemainsAnInertNode() {
        assertTrue(markdownDocument("<script>alert(1)</script>").firstChild is HtmlBlock)
    }
    @Test fun workspaceFileLinksResolveSafelyAndBlockTraversal() {
        assertEquals("/repo/taolao.sh", resolveMarkdownFileTarget("taolao.sh", "/repo"))
        assertEquals("/repo/taolao.sh", resolveMarkdownFileTarget("./taolao.sh", "/repo"))
        assertEquals("/repo/android/App.kt", resolveMarkdownFileTarget("file:///repo/android/App.kt#L12-L20", "/repo"))
        assertEquals("/repo/taolao.sh", resolveInlineFileCode("taolao.sh", "/repo"))
        assertNull(resolveMarkdownFileTarget("../secret.txt", "/repo"))
        assertNull(resolveMarkdownFileTarget("javascript:alert(1)", "/repo"))
        assertNull(resolveMarkdownFileTarget("https://example.com/a.kt", "/repo"))
        assertNull(resolveInlineFileCode("chmod +x", "/repo"))
    }

    @Test fun surfaceBubbleInlineCodeUsesRecessedMantleBackgroundForContrast() {
        val doc = markdownDocument("Run `gradle` and check `app/Main.kt`")
        val paragraph = doc.firstChild

        val defaultStyled = buildInlineMarkdown(paragraph, CatppuccinMochaPalette, workspace = "/repo", onOpenFile = {})
        val bubbleStyled = buildInlineMarkdown(paragraph, CatppuccinMochaPalette, workspace = "/repo", onOpenFile = {}, inSurfaceBubble = true)

        assertTrue(defaultStyled.spanStyles.any { it.item.background == CatppuccinMochaPalette.surface })
        assertTrue(bubbleStyled.spanStyles.any { it.item.background == CatppuccinMochaPalette.mantle })
        assertFalse(bubbleStyled.spanStyles.any { it.item.background == CatppuccinMochaPalette.surface })
        val fileLink = bubbleStyled.getLinkAnnotations(0, bubbleStyled.length).single()
        assertEquals(CatppuccinMochaPalette.mantle, fileLink.item.styles?.style?.background)
    }

    @Test fun markdownPlainPreviewStripsSyntaxForSingleLineBanner() {
        assertEquals("Fix sidebar flicker", markdownPlainPreview("## Fix **sidebar** `flicker`\nSecond line"))
        assertEquals("Check PR #90 now", markdownPlainPreview("- Check [PR #90](https://example.com) now"))
        assertEquals("Quote with italic", markdownPlainPreview("> Quote with *italic*"))
        assertEquals("val x = 1", markdownPlainPreview("```kotlin\nval x = 1\nprintln(x)\n```"))
        assertEquals("hello world", markdownPlainPreview("hello world"))
        assertEquals("", markdownPlainPreview("   \n  "))
        val emojiBoundary = "a".repeat(2047) + "\uD83D\uDE80" + "tail"
        val preview = markdownPlainPreview(emojiBoundary)
        assertEquals(2047, preview.length)
        assertFalse(Character.isHighSurrogate(preview.last()))
    }

    @Test fun localPreviewUrlsInLinksInlineCodeAndBareTextInterceptIntoPreview() {
        val openedLocal = mutableListOf<PreviewLoopbackLink>()
        val openedExternal = mutableListOf<String>()

        val doc = markdownDocument(
            "Open [Shop](http://localhost:3001/shop), `http://127.0.0.1:5173/cart`, `localhost:3000/login`, " +
                "or visit http://localhost:3001/about. Ignore http://127.0.0.1:5432 and [Docs](https://example.com).",
        )
        val styled = buildInlineMarkdown(
            node = doc.firstChild,
            palette = CatppuccinMochaPalette,
            workspace = "/repo",
            onOpenFile = {},
            onOpenUrl = { openedExternal += it },
            onOpenLocalPreviewUrl = { openedLocal += it },
        )

        val annotations = styled.getLinkAnnotations(0, styled.length)
        assertEquals(5, annotations.size)
        annotations.forEach { range ->
            val ann = range.item
            ann.linkInteractionListener?.onClick(ann)
        }

        assertEquals(
            listOf(
                PreviewLoopbackLink("localhost", 3001, "/shop"),
                PreviewLoopbackLink("127.0.0.1", 5173, "/cart"),
                PreviewLoopbackLink("localhost", 3000, "/login"),
                PreviewLoopbackLink("localhost", 3001, "/about"),
            ),
            openedLocal,
        )
        assertEquals(listOf("https://example.com"), openedExternal)
    }

    @Test fun externalAndWwwLinksInTextInlineCodeAndMarkdownLinksAreAutolinkedSafely() {
        val openedExternal = mutableListOf<String>()
        val openedFiles = mutableListOf<String>()
        val openedLocal = mutableListOf<PreviewLoopbackLink>()

        val doc = markdownDocument(
            "Visit https://modex.io.vn. Also check (www.facebook.com) and www.youtube.com/watch?v=abc, " +
                "wiki https://en.wikipedia.org/wiki/Rust_(programming_language). " +
                "Inline: `https://relay.modex.io.vn/login`, `www.facebook.com`, and `www.modex.sh` vs `app/Main.kt`. " +
                "Markdown: [FB](www.facebook.com). " +
                "Ignore http://127.0.0.1:5432, https://user:pass@evil.com, foo.www.bar.com, user@www.example.com, and `modex.io.vn`.",
        )
        val styled = buildInlineMarkdown(
            node = doc.firstChild,
            palette = CatppuccinMochaPalette,
            workspace = "/repo",
            onOpenFile = { openedFiles += it },
            onOpenUrl = { openedExternal += it },
            onOpenLocalPreviewUrl = { openedLocal += it },
            inSurfaceBubble = true,
        )

        val annotations = styled.getLinkAnnotations(0, styled.length)
        annotations.forEach { range ->
            val ann = range.item
            ann.linkInteractionListener?.onClick(ann)
        }

        assertEquals(
            listOf(
                "https://modex.io.vn",
                "https://www.facebook.com",
                "https://www.youtube.com/watch?v=abc",
                "https://en.wikipedia.org/wiki/Rust_(programming_language)",
                "https://relay.modex.io.vn/login",
                "https://www.facebook.com",
                "https://www.modex.sh",
                "https://www.facebook.com",
            ),
            openedExternal,
        )
        assertEquals(listOf("/repo/app/Main.kt"), openedFiles)
        assertTrue(openedLocal.isEmpty())

        val inlineWwwAnnotation = annotations.first { styled.substring(it.start, it.end) == "www.modex.sh" }
        assertEquals(CatppuccinMochaPalette.mantle, inlineWwwAnnotation.item.styles?.style?.background)

        assertNull(resolveExternalWebUrl("javascript:alert(1)"))
        assertNull(resolveExternalWebUrl("http://127.0.0.1:5432"))
        assertNull(resolveExternalWebUrl("http://localhost:9999"))
        assertNull(resolveExternalWebUrl("http://[::1]:5432"))
        assertNull(resolveExternalWebUrl("https://user:pass@evil.com"))
        assertNull(resolveExternalWebUrl("modex.io.vn"))
        assertEquals("https://www.facebook.com", resolveExternalWebUrl("WWW.facebook.com"))
    }

    @Test fun apkMarkdownLinkAndInlineCodeResolveWithPressedFeedback() {
        val openedFiles = mutableListOf<String>()
        val doc = markdownDocument(
            "Install [modex-0.1.0-dev.118-preview.1.apk](file:///home/warmdev/Workspace/modex/.modex/previews/modex-0.1.0-dev.118-preview.1.apk) " +
                "or `.modex/previews/modex-0.1.0-dev.118-preview.1.apk`.",
        )
        val styled = buildInlineMarkdown(
            node = doc.firstChild,
            palette = CatppuccinMochaPalette,
            workspace = "/home/warmdev/Workspace/modex",
            onOpenFile = { openedFiles += it },
            inSurfaceBubble = true,
        )

        val annotations = styled.getLinkAnnotations(0, styled.length)
        assertEquals(2, annotations.size)
        annotations.forEach { range ->
            val ann = range.item
            ann.linkInteractionListener?.onClick(ann)
            assertNotNull(ann.styles?.style)
            val pressedBg = ann.styles?.pressedStyle?.background
            assertNotNull(pressedBg)
            assertNotEquals(androidx.compose.ui.graphics.Color.Unspecified, pressedBg)
        }
        assertEquals(CatppuccinMochaPalette.mantle, annotations[1].item.styles?.style?.background)
        assertEquals(
            listOf(
                "/home/warmdev/Workspace/modex/.modex/previews/modex-0.1.0-dev.118-preview.1.apk",
                "/home/warmdev/Workspace/modex/.modex/previews/modex-0.1.0-dev.118-preview.1.apk",
            ),
            openedFiles,
        )
    }
}
