package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TranscriptDisplayTest {
    private fun displayKeys(entries: List<ChatEntry>) = buildTranscriptDisplayItems(entries).map { it.key }

    @Test fun duplicateRestoredMessagesKeepEveryRowWithUniqueKeys() {
        val duplicateId = "assistant-d7601680-3791-4654-b9fd-ac0d77ed8941-11"
        val first = ChatEntry(duplicateId, "Codex", "Xin chao", turnId = "d7601680-3791-4654-b9fd-ac0d77ed8941")
        val second = first.copy(text = "Toi co the giup gi?")

        val items = buildTranscriptDisplayItems(listOf(first, second))
        val keys = items.map { it.key }

        assertEquals(2, keys.size)
        assertEquals(2, keys.toSet().size)
        assertEquals(listOf("Xin chao", "Toi co the giup gi?"), items.map { (it as TranscriptDisplayItem.Entry).entry.text })
    }

    @Test fun structuredIdentityAvoidsDelimiterAndBlankFallbackCollisions() {
        val delimited = listOf(
            ChatEntry("c/d", "b", "first", turnId = "a"),
            ChatEntry("d", "b/c", "second", turnId = "a"),
            ChatEntry(role = "Codex", text = "blank one"),
            ChatEntry(role = "Codex", text = "blank two"),
            ChatEntry(role = "Codex", text = "same blank"),
            ChatEntry(role = "Codex", text = "same blank"),
        )

        val keys = displayKeys(delimited)

        assertEquals(delimited.size, keys.size)
        assertEquals(delimited.size, keys.toSet().size)
    }

    @Test fun prependingUnrelatedHistoryKeepsExistingMessageKeyStable() {
        val current = ChatEntry("answer", "Codex", "Current", turnId = "turn")
        val key = displayKeys(listOf(current)).single()

        val afterPrepend = displayKeys(listOf(ChatEntry("older", "You", "Older", turnId = "old"), current)).last()

        assertNotEquals("", key)
        assertEquals(key, afterPrepend)
    }

    @Test fun fileChangesStayInChronologicalEditBatchesWithoutPinningPastLaterEvents() {
        val fc1 = ChatEntry("fc1", "file_change", "+a", status = "completed", command = "a.go", turnId = "t1")
        val fc2 = ChatEntry("fc2", "file_change", "+b", status = "completed", command = "b.go", turnId = "t1")
        val read = ChatEntry("cmd1", "command", "", status = "completed", command = "Read c.go", turnId = "t1")
        val fc3 = ChatEntry("fc3", "file_change", "+c", status = "completed", command = "c.go", turnId = "t1")

        // Parallel edits fc1 + fc2 collapse into one DiffSummary with a stable key as fc2 joins.
        val beforeSecond = buildTranscriptDisplayItems(listOf(fc1))
        val afterSecond = buildTranscriptDisplayItems(listOf(fc1, fc2))
        assertEquals(1, beforeSecond.size)
        assertEquals(1, afterSecond.size)
        assertEquals(beforeSecond.single().key, afterSecond.single().key)

        // Later command/read events append AFTER the diff summary instead of wedging above it,
        // and a later edit wave creates a second distinct DiffSummary card.
        val full = buildTranscriptDisplayItems(listOf(fc1, fc2, read, fc3))
        assertEquals(3, full.size)
        assertTrue(full[0] is TranscriptDisplayItem.DiffSummary)
        assertTrue(full[1] is TranscriptDisplayItem.Entry)
        assertTrue(full[2] is TranscriptDisplayItem.DiffSummary)
        assertEquals(afterSecond.single().key, full[0].key)
        assertNotEquals(full[0].key, full[2].key)

        // Transitioning fc2 from inProgress -> completed keeps fc1's DiffSummary key stable.
        val fc2Running = fc2.copy(status = "inProgress")
        val withRunning = buildTranscriptDisplayItems(listOf(fc1, fc2Running))
        assertEquals(2, withRunning.size)
        assertEquals(afterSecond.single().key, withRunning[0].key)
    }

    @Test fun autoLoadEarlierAndPrependAnchorGuardAgainstCascadesAndJumps() {
        // Following latest at bottom with visible items (even when <= 4 items fit on screen) must NOT spam loadEarlier.
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 4, firstVisibleItemIndex = 0, displayItemsEmpty = false, openAtLatest = false, followLatest = true, allowAutoLoadEarlier = false, requestingOlder = false))
        // Expanding a diff pauses followLatest without user scrolling up -> must NOT trigger loadEarlier.
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 4, firstVisibleItemIndex = 0, displayItemsEmpty = false, openAtLatest = false, followLatest = false, allowAutoLoadEarlier = false, requestingOlder = false))
        // User scrolled up near top -> auto-load triggers once (caller clears allowAutoLoadEarlier).
        assertTrue(shouldAutoLoadEarlier(totalItemsCount = 12, firstVisibleItemIndex = 2, displayItemsEmpty = false, openAtLatest = false, followLatest = false, allowAutoLoadEarlier = true, requestingOlder = false))
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 12, firstVisibleItemIndex = 5, displayItemsEmpty = false, openAtLatest = false, followLatest = false, allowAutoLoadEarlier = true, requestingOlder = false))
        // Empty visible display (e.g. hidden reasoning-only page) still loads earlier automatically.
        assertTrue(shouldAutoLoadEarlier(totalItemsCount = 1, firstVisibleItemIndex = 0, displayItemsEmpty = true, openAtLatest = true, followLatest = true, allowAutoLoadEarlier = false, requestingOlder = false))
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 1, firstVisibleItemIndex = 0, displayItemsEmpty = true, openAtLatest = true, followLatest = true, allowAutoLoadEarlier = false, requestingOlder = true))

        // Prepend anchor restoration computes exact post-prepend LazyColumn index with/without history-top.
        val oldFirst = ChatEntry("m10", "Codex", "Existing first", turnId = "t10")
        val prepended = buildTranscriptDisplayItems(listOf(
            ChatEntry("m8", "You", "Older 1", turnId = "t8"),
            ChatEntry("m9", "Codex", "Older 2", turnId = "t9"),
            oldFirst,
        ))
        val anchorKey = buildTranscriptDisplayItems(listOf(oldFirst)).single().key
        assertEquals(3, resolvePrependAnchorTarget(prepended, anchorKey, hasOlderHistory = true))
        assertEquals(2, resolvePrependAnchorTarget(prepended, anchorKey, hasOlderHistory = false))
        assertEquals(null, resolvePrependAnchorTarget(buildTranscriptDisplayItems(listOf(oldFirst)), anchorKey, hasOlderHistory = true))
    }
}
