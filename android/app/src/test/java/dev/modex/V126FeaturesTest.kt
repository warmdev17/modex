package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class V126FeaturesTest {
    @Test
    fun safeSharedContentUriFilteringAllowsOnlyContentSchemeWithAuthority() {
        assertTrue(isSafeSharedContentUriScheme("content"))
        assertTrue(isSafeSharedContentUriScheme("CONTENT"))
        assertFalse(isSafeSharedContentUriScheme("file"))
        assertFalse(isSafeSharedContentUriScheme("http"))
        assertFalse(isSafeSharedContentUriScheme("https"))
        assertFalse(isSafeSharedContentUriScheme(null))

        assertTrue(isSafeSharedContentUriString("content://media/external/images/media/42"))
        assertTrue(isSafeSharedContentUriString("CONTENT://com.example.provider/doc/1"))
        assertFalse(isSafeSharedContentUriString("file:///etc/passwd"))
        assertFalse(isSafeSharedContentUriString("http://example.com/image.png"))
        assertFalse(isSafeSharedContentUriString("https://example.com/image.png"))
        assertFalse(isSafeSharedContentUriString("android.resource://dev.modex/drawable/icon"))
        assertFalse(isSafeSharedContentUriString("content://"))
        assertFalse(isSafeSharedContentUriString("content:opaque"))
        assertFalse(isSafeSharedContentUriString("content://bad host/file"))
        assertFalse(isSafeSharedContentUriString("content://host/file\nline"))
        assertFalse(isSafeSharedContentUriString(null))
        assertFalse(isSafeSharedContentUriString("   "))
    }

    @Test
    fun parseSharePayloadStringsFiltersDeduplicatesAndCapsTextAndUris() {
        assertNull(parseSharePayloadStrings("android.intent.action.MAIN", "Sub", "Text", emptyList()))
        assertNull(parseSharePayloadStrings(ACTION_SEND_WIRE, "   ", "\n ", listOf("file:///a", "http://b")))

        val manyUris = buildList {
            add("file:///secret")
            add("https://evil.example/a")
            add("content://p/1")
            add("content://p/1")
            for (i in 2..12) add("content://p/$i")
        }
        val parsed = parseSharePayloadStrings(
            action = ACTION_SEND_MULTIPLE_WIRE,
            subject = "Ignored for SEND_MULTIPLE",
            text = "  Shared gallery  ",
            uriStrings = manyUris,
        )
        assertNotNull(parsed)
        assertEquals("Shared gallery", parsed!!.text)
        assertEquals(MAX_SHARED_URIS, parsed.uriStrings.size)
        assertEquals((1..8).map { "content://p/$it" }, parsed.uriStrings)

        val subjectMerged = parseSharePayloadStrings(
            action = ACTION_SEND_WIRE,
            subject = "Issue report",
            text = "Steps to reproduce",
            uriStrings = emptyList(),
        )
        assertEquals("Issue report\nSteps to reproduce", subjectMerged!!.text)

        val subjectDeduped = parseSharePayloadStrings(
            action = ACTION_SEND_WIRE,
            subject = "Issue",
            text = "Issue in login flow",
            uriStrings = emptyList(),
        )
        assertEquals("Issue in login flow", subjectDeduped!!.text)

        val oversized = combineSharedText(null, "a".repeat(MAX_SHARED_TEXT_CHARS + 500))
        assertEquals(MAX_SHARED_TEXT_CHARS, oversized.length)
        assertEquals(
            "Only subject",
            combineSharedText("  Only subject  ", "   "),
        )
    }

    @Test
    fun mergeSharedTextIntoDraftNeverOverwritesExistingDraft() {
        assertEquals("shared snippet", mergeSharedTextIntoDraft("", "  shared snippet  "))
        assertEquals("shared snippet", mergeSharedTextIntoDraft("   \n ", "shared snippet"))
        assertEquals("existing\n\nshared", mergeSharedTextIntoDraft("existing   ", "  shared  "))
        assertEquals("existing", mergeSharedTextIntoDraft("existing", "   "))
        assertEquals("", mergeSharedTextIntoDraft("", ""))
    }

    @Test
    fun buildDiffLineCommentDraftUsesDynamicBacktickFenceAndFileLine() {
        val simple = buildDiffLineCommentDraft(
            path = "android/app/App.kt",
            lineNumber = 42,
            kind = DiffRowKind.ADD,
            lineText = "+val count = 1",
        )
        assertTrue(simple.contains("`android/app/App.kt:42`"))
        assertTrue(simple.contains("(added line)"))
        assertTrue(simple.contains("```\n+val count = 1\n```"))
        assertTrue(simple.endsWith("Comment: "))

        val nestedTriple = buildDiffLineCommentDraft(
            path = "README.md",
            lineNumber = 7,
            kind = DiffRowKind.DEL,
            lineText = "-```kotlin",
        )
        assertTrue(nestedTriple.contains("`README.md:7`"))
        assertTrue(nestedTriple.contains("(removed line)"))
        assertTrue(nestedTriple.contains("````\n-```kotlin\n````"))

        val nestedQuad = buildDiffLineCommentDraft(
            path = " ",
            lineNumber = null,
            kind = DiffRowKind.CONTEXT,
            lineText = " ````md",
        )
        assertTrue(nestedQuad.contains("`file`"))
        assertTrue(nestedQuad.contains("(context line)"))
        assertTrue(nestedQuad.contains("`````\n ````md\n`````"))
    }

    @Test
    fun orchestratorPresetsCoverFourWorkflowsWithExpectedFlagsAndBilingualCopy() {
        assertEquals(4, ORCHESTRATOR_PRESETS.size)
        assertEquals(
            listOf(
                OrchestratorPresetId.BUGFIX,
                OrchestratorPresetId.AUDIT,
                OrchestratorPresetId.REFACTOR,
                OrchestratorPresetId.RELEASE,
            ),
            ORCHESTRATOR_PRESETS.map { it.id },
        )

        val byId = ORCHESTRATOR_PRESETS.associateBy { it.id }
        assertTrue(byId.getValue(OrchestratorPresetId.BUGFIX).includePlanner)
        assertFalse(byId.getValue(OrchestratorPresetId.BUGFIX).includeDeployer)
        assertTrue(byId.getValue(OrchestratorPresetId.AUDIT).includePlanner)
        assertFalse(byId.getValue(OrchestratorPresetId.AUDIT).includeDeployer)
        assertTrue(byId.getValue(OrchestratorPresetId.REFACTOR).includePlanner)
        assertFalse(byId.getValue(OrchestratorPresetId.REFACTOR).includeDeployer)
        assertTrue(byId.getValue(OrchestratorPresetId.RELEASE).includePlanner)
        assertTrue(byId.getValue(OrchestratorPresetId.RELEASE).includeDeployer)

        for (preset in ORCHESTRATOR_PRESETS) {
            assertTrue(preset.label(isVietnamese = false).isNotBlank())
            assertTrue(preset.label(isVietnamese = true).isNotBlank())
            assertTrue(preset.goal(isVietnamese = false).isNotBlank())
            assertTrue(preset.goal(isVietnamese = true).isNotBlank())
        }
    }
}
