package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TranscriptLoadingOverlayTest {
    @Test
    fun `shows loading screen when history is loading and pane is empty`() {
        assertTrue(
            shouldShowTranscriptLoadingScreen(
                historyLoading = true,
                olderHistoryLoading = false,
                hasOlderHistory = false,
                connecting = false,
                reconnecting = false,
                hasTargetThread = true,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = true,
                promptJumpActive = false,
            ),
        )
    }

    @Test
    fun `hides loading screen when cached history is already visible`() {
        assertFalse(
            shouldShowTranscriptLoadingScreen(
                historyLoading = true,
                olderHistoryLoading = false,
                hasOlderHistory = false,
                connecting = false,
                reconnecting = false,
                hasTargetThread = true,
                displayItemsEmpty = false,
                selectedDecisionsEmpty = true,
                promptJumpActive = false,
            ),
        )
    }

    @Test
    fun `shows loading screen during auto-backfill of older history`() {
        assertTrue(
            shouldShowTranscriptLoadingScreen(
                historyLoading = false,
                olderHistoryLoading = true,
                hasOlderHistory = true,
                connecting = false,
                reconnecting = false,
                hasTargetThread = true,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = true,
                promptJumpActive = false,
            ),
        )
    }

    @Test
    fun `shows loading screen when connecting or reconnecting with a target thread`() {
        assertTrue(
            shouldShowTranscriptLoadingScreen(
                historyLoading = false,
                olderHistoryLoading = false,
                hasOlderHistory = false,
                connecting = true,
                reconnecting = false,
                hasTargetThread = true,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = true,
                promptJumpActive = false,
            ),
        )
        assertTrue(
            shouldShowTranscriptLoadingScreen(
                historyLoading = false,
                olderHistoryLoading = false,
                hasOlderHistory = false,
                connecting = false,
                reconnecting = true,
                hasTargetThread = true,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = true,
                promptJumpActive = false,
            ),
        )
    }

    @Test
    fun `hides loading screen on blank new chat without target thread`() {
        assertFalse(
            shouldShowTranscriptLoadingScreen(
                historyLoading = false,
                olderHistoryLoading = false,
                hasOlderHistory = false,
                connecting = true,
                reconnecting = true,
                hasTargetThread = false,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = true,
                promptJumpActive = false,
            ),
        )
    }

    @Test
    fun `hides loading screen when decisions are visible`() {
        assertFalse(
            shouldShowTranscriptLoadingScreen(
                historyLoading = true,
                olderHistoryLoading = false,
                hasOlderHistory = false,
                connecting = false,
                reconnecting = false,
                hasTargetThread = true,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = false,
                promptJumpActive = false,
            ),
        )
    }

    @Test
    fun `hides loading screen during older load when prompt jump is active`() {
        assertFalse(
            shouldShowTranscriptLoadingScreen(
                historyLoading = false,
                olderHistoryLoading = true,
                hasOlderHistory = true,
                connecting = false,
                reconnecting = false,
                hasTargetThread = true,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = true,
                promptJumpActive = true,
            ),
        )
    }

    @Test
    fun `hides loading screen for settled empty conversation`() {
        assertFalse(
            shouldShowTranscriptLoadingScreen(
                historyLoading = false,
                olderHistoryLoading = false,
                hasOlderHistory = false,
                connecting = false,
                reconnecting = false,
                hasTargetThread = true,
                displayItemsEmpty = true,
                selectedDecisionsEmpty = true,
                promptJumpActive = false,
            ),
        )
    }

    @Test
    fun `history cache serves cached entries for pending selected thread and stays empty when uncached`() {
        val cache = HistoryCache()
        val cachedEntry = ChatEntry(id = "m1", role = "You", text = "hello cached")
        cache.remember("thread-cached", CachedHistory(listOf(cachedEntry), cursor = "", revision = "r1"))

        assertEquals(listOf(cachedEntry), cache.get("thread-cached")?.entries.orEmpty())
        assertTrue(cache.get("thread-uncached")?.entries.orEmpty().isEmpty())
    }

    @Test
    fun `emits TurnSummary without empty-reply placeholder for activity-only completed turn`() {
        val prompt = ChatEntry(id = "u1", role = "You", text = "check host", turnId = "t1", status = "completed")
        val cmd = ChatEntry(id = "c1", role = "command", text = "ls", turnId = "t1", status = "completed")
        val reply = ChatEntry(id = "a1", role = "Assistant", text = "Done!", turnId = "t1", status = "completed")

        val emptyEntries = listOf(prompt, cmd)
        val emptyItems = buildConsolidatedTranscriptItems(emptyEntries, extractTurnActivities(emptyEntries), "", busy = false)
        assertEquals(2, emptyItems.size)
        assertTrue(emptyItems[0] is TranscriptDisplayItem.Entry)
        assertTrue(emptyItems[1] is TranscriptDisplayItem.TurnSummary)

        val repliedEntries = listOf(prompt, cmd, reply)
        val repliedItems = buildConsolidatedTranscriptItems(repliedEntries, extractTurnActivities(repliedEntries), "", busy = false)
        assertEquals(3, repliedItems.size)
        assertTrue(repliedItems[1] is TranscriptDisplayItem.TurnSummary)

        val activeItems = buildConsolidatedTranscriptItems(emptyEntries, extractTurnActivities(emptyEntries), "t1", busy = true)
        assertTrue(activeItems.filterIsInstance<TranscriptDisplayItem.TurnSummary>().isEmpty())
    }
}
