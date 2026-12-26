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

    @Test fun stripLinkAnnotationsPreservesVisualStyleOffsetsAndPlainFastPath() {
        val plain = androidx.compose.ui.text.AnnotatedString("Just plain text")
        val plainPrepared = stripLinkAnnotationsForDirectHitTest(plain)
        assertSame(plain, plainPrepared.text)
        assertTrue(plainPrepared.links.isEmpty())

        val doc = markdownDocument(
            "Install [modex-0.1.0-dev.120-preview.6.apk](file:///home/warmdev/Workspace/modex/.modex/previews/modex-0.1.0-dev.120-preview.6.apk) " +
                "or `.modex/previews/modex-0.1.0-dev.120-preview.6.apk`.",
        )
        val styled = buildInlineMarkdown(
            node = doc.firstChild,
            palette = CatppuccinMochaPalette,
            workspace = "/home/warmdev/Workspace/modex",
            onOpenFile = {},
            inSurfaceBubble = true,
        )
        val origLinks = styled.getLinkAnnotations(0, styled.length)
        assertEquals(2, origLinks.size)

        val prepared = stripLinkAnnotationsForDirectHitTest(styled)
        assertEquals(styled.text, prepared.text.text)
        assertTrue(prepared.text.getLinkAnnotations(0, prepared.text.length).isEmpty())
        assertEquals(2, prepared.links.size)
        assertEquals(origLinks[0].start, prepared.links[0].start)
        assertEquals(origLinks[0].end, prepared.links[0].end)
        assertEquals(origLinks[1].start, prepared.links[1].start)
        assertEquals(origLinks[1].end, prepared.links[1].end)
        assertNotNull(prepared.links[0].pressedBackground)
        assertNotNull(prepared.links[1].pressedBackground)
        assertTrue(
            prepared.text.spanStyles.any {
                it.start == origLinks[0].start && it.end == origLinks[0].end &&
                    it.item.color == CatppuccinMochaPalette.accent &&
                    it.item.textDecoration == androidx.compose.ui.text.style.TextDecoration.Underline
            },
        )
        assertTrue(
            prepared.text.spanStyles.any {
                it.start == origLinks[1].start && it.end == origLinks[1].end &&
                    it.item.background == CatppuccinMochaPalette.mantle &&
                    it.item.color == CatppuccinMochaPalette.accent
            },
        )
    }

    @Test fun findNearestLinkHitIndexHandlesExactSlopMultilineAndAdjacentLinks() {
        val single = LinkRectHit(0, listOf(androidx.compose.ui.geometry.Rect(10f, 20f, 90f, 44f)))
        assertEquals(0, findNearestLinkHitIndex(50f, 30f, listOf(single), 6f, 10f))
        // Expanded thumb slop just above/below the line
        assertEquals(0, findNearestLinkHitIndex(50f, 12f, listOf(single), 6f, 10f))
        assertEquals(0, findNearestLinkHitIndex(50f, 52f, listOf(single), 6f, 10f))
        // Blank margin far to the right must NOT trigger the link
        assertNull(findNearestLinkHitIndex(140f, 30f, listOf(single), 6f, 10f))

        // Multi-line wrapped link (end of line 1 + start of line 2)
        val wrapped = LinkRectHit(
            1,
            listOf(
                androidx.compose.ui.geometry.Rect(180f, 20f, 320f, 44f),
                androidx.compose.ui.geometry.Rect(0f, 46f, 120f, 70f),
            ),
        )
        assertEquals(1, findNearestLinkHitIndex(250f, 30f, listOf(wrapped), 6f, 10f))
        assertEquals(1, findNearestLinkHitIndex(60f, 55f, listOf(wrapped), 6f, 10f))
        assertNull(findNearestLinkHitIndex(250f, 65f, listOf(wrapped), 6f, 10f))

        // Two adjacent links pick the strictly closer one inside slop
        val left = LinkRectHit(0, listOf(androidx.compose.ui.geometry.Rect(10f, 20f, 50f, 44f)))
        val right = LinkRectHit(1, listOf(androidx.compose.ui.geometry.Rect(60f, 20f, 100f, 44f)))
        assertEquals(0, findNearestLinkHitIndex(53f, 30f, listOf(left, right), 6f, 10f))
        assertEquals(1, findNearestLinkHitIndex(57f, 30f, listOf(left, right), 6f, 10f))
    }

    @Test fun invokeMarkdownLinkDispatchesClickableAndUrlFallbacks() {
        val events = mutableListOf<String>()
        val uriHandler = object : androidx.compose.ui.platform.UriHandler {
            override fun openUri(uri: String) {
                events += "uri:$uri"
            }
        }
        val clickable = androidx.compose.ui.text.LinkAnnotation.Clickable(
            tag = "file:/tmp/a.apk",
            linkInteractionListener = { events += "clickable" },
        )
        val urlWithListener = androidx.compose.ui.text.LinkAnnotation.Url(
            url = "https://modex.io.vn",
            linkInteractionListener = { events += "listener" },
        )
        val urlFallback = androidx.compose.ui.text.LinkAnnotation.Url(
            url = "https://example.com",
            linkInteractionListener = null,
        )

        invokeMarkdownLink(clickable, uriHandler)
        invokeMarkdownLink(urlWithListener, uriHandler)
        invokeMarkdownLink(urlFallback, uriHandler)

        assertEquals(listOf("clickable", "listener", "uri:https://example.com"), events)
    }

    @Test fun lineRangeColumnSuffixesTrailingColonsAndInlineSpecsDecodeCleanly() {
        assertEquals(175..195, parseMarkdownFileLineRange("hub.go#L175-L195"))
        assertEquals(175..195, parseMarkdownFileLineRange("hub.go#L175C1-L195C20"))
        assertEquals(175..195, parseMarkdownFileLineRange("internal/hub.go:175-195"))
        assertEquals(175..175, parseMarkdownFileLineRange("internal/hub.go:175:12"))
        assertEquals(175..175, parseMarkdownFileLineRange("file:///repo/internal/hub.go:175"))
        assertNull(parseMarkdownFileLineRange("C:/repo/main.go"))

        assertEquals("/repo/internal/hub.go#L175-L195", resolveMarkdownFileOpenSpec("internal/hub.go:175-195", "/repo"))
        assertEquals("/repo/internal/hub.go#L175-L195", resolveInlineFileCode("internal/hub.go:175-195", "/repo"))
        assertEquals("/repo/internal/hub.go#L175", resolveInlineFileCode("internal/hub.go:175:12", "/repo"))
        assertEquals(Triple("/repo/internal/hub.go", 175, 195), decodeFileOpenSpec("/repo/internal/hub.go#L175-L195"))
        assertEquals(Triple("/repo/internal/hub.go", 175, 175), decodeFileOpenSpec("/repo/internal/hub.go#L175"))

        val styled = androidx.compose.ui.text.buildAnnotatedString {
            append("line1\n")
            pushStyle(androidx.compose.ui.text.SpanStyle(color = CatppuccinMochaPalette.accent))
            append("line2")
            pop()
            append("\n")
        }
        val split = splitAnnotatedStringLines(styled)
        assertEquals(listOf("line1", "line2", ""), split.map { it.text })
        assertEquals(CatppuccinMochaPalette.accent, split[1].spanStyles.single().item.color)

        assertEquals("", formatViewerFileSize(0L))
        assertEquals("512 B", formatViewerFileSize(512L))
        assertEquals("13 kB", formatViewerFileSize(13 * 1024L))
        assertEquals("1.5 MB", formatViewerFileSize((1.5 * 1024 * 1024).toLong()))
    }
}
