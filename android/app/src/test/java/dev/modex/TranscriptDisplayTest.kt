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
        assertTrue(full[1] is TranscriptDisplayItem.ActivityGroup)
        assertTrue(full[2] is TranscriptDisplayItem.DiffSummary)
        assertEquals(afterSecond.single().key, full[0].key)
        assertNotEquals(full[0].key, full[2].key)

        // Transitioning fc2 from inProgress -> completed keeps fc1's DiffSummary key stable.
        val fc2Running = fc2.copy(status = "inProgress")
        val withRunning = buildTranscriptDisplayItems(listOf(fc1, fc2Running))
        assertEquals(2, withRunning.size)
        assertEquals(afterSecond.single().key, withRunning[0].key)
    }

    @Test fun autoLoadEarlierAndReversedIndexHelpersSupportReverseLayoutPagination() {
        // Following latest at bottom (lastVisibleIndex far from tail) must NOT spam loadEarlier.
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 20, lastVisibleItemIndex = 4, displayItemsEmpty = false, openAtLatest = false, followLatest = true, allowAutoLoadEarlier = false, requestingOlder = false))
        // Expanding a diff pauses followLatest without user scrolling up -> must NOT trigger loadEarlier.
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 20, lastVisibleItemIndex = 18, displayItemsEmpty = false, openAtLatest = false, followLatest = false, allowAutoLoadEarlier = false, requestingOlder = false))
        // User scrolled up within prefetch threshold (remaining <= 12) -> auto-load triggers once.
        assertTrue(shouldAutoLoadEarlier(totalItemsCount = 20, lastVisibleItemIndex = 7, displayItemsEmpty = false, openAtLatest = false, followLatest = false, allowAutoLoadEarlier = true, requestingOlder = false))
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 20, lastVisibleItemIndex = 6, displayItemsEmpty = false, openAtLatest = false, followLatest = false, allowAutoLoadEarlier = true, requestingOlder = false))
        // Empty visible display (e.g. hidden reasoning-only page) still loads earlier automatically.
        assertTrue(shouldAutoLoadEarlier(totalItemsCount = 1, lastVisibleItemIndex = 0, displayItemsEmpty = true, openAtLatest = true, followLatest = true, allowAutoLoadEarlier = false, requestingOlder = false))
        assertFalse(shouldAutoLoadEarlier(totalItemsCount = 1, lastVisibleItemIndex = 0, displayItemsEmpty = true, openAtLatest = true, followLatest = true, allowAutoLoadEarlier = false, requestingOlder = true))

        // Reverse index mapping maps display item 0 (oldest) to tail and last item (newest) to footerItemCount.
        assertEquals(3, resolveReversedDisplayIndex(displayItemsSize = 3, footerItemCount = 1, displayItemIndex = 0))
        assertEquals(2, resolveReversedDisplayIndex(displayItemsSize = 3, footerItemCount = 1, displayItemIndex = 1))
        assertEquals(1, resolveReversedDisplayIndex(displayItemsSize = 3, footerItemCount = 1, displayItemIndex = 2))
        assertEquals(0, resolveReversedDisplayIndex(displayItemsSize = 0, footerItemCount = 1, displayItemIndex = 0))
        // Without a dummy history-bottom spacer (footerItemCount = 0), newest maps directly to index 0.
        assertEquals(2, resolveReversedDisplayIndex(displayItemsSize = 3, footerItemCount = 0, displayItemIndex = 0))
        assertEquals(1, resolveReversedDisplayIndex(displayItemsSize = 3, footerItemCount = 0, displayItemIndex = 1))
        assertEquals(0, resolveReversedDisplayIndex(displayItemsSize = 3, footerItemCount = 0, displayItemIndex = 2))
        assertEquals(0, resolveReversedDisplayIndex(displayItemsSize = 0, footerItemCount = 0, displayItemIndex = 0))

        // resolveTopVisibleDisplayIndex scans visual top-down by item key, ignoring footer and history-top keys.
        val keyMap = mapOf("k0" to 0, "k1" to 1, "k2" to 2)
        assertEquals(1, resolveTopVisibleDisplayIndex(listOf("history-bottom", "k2", "k1", "history-top"), keyMap, displayItemsSize = 3))
        assertEquals(0, resolveTopVisibleDisplayIndex(listOf("history-bottom", "k0", "history-top"), keyMap, displayItemsSize = 3))
        assertEquals(2, resolveTopVisibleDisplayIndex(listOf("k2"), keyMap, displayItemsSize = 3))
        assertEquals(3, resolveTopVisibleDisplayIndex(listOf("history-bottom", "history-top"), keyMap, displayItemsSize = 3))
    }

    @Test fun groupedModeSplitsInterleavedWorkAndEditsChronologicallyAndPropagatesErrors() {
        val you = ChatEntry("u1", "You", "Fix bug", turnId = "t1")
        val cmd1 = ChatEntry("c1", "command", "", status = "completed", command = "Read a.kt", turnId = "t1")
        val fc1 = ChatEntry("fc1", "file_change", "+a", status = "completed", command = "a.kt", turnId = "t1")
        val cmd2 = ChatEntry("c2", "command", "", status = "failed", command = "gradle test", exitCode = 1, turnId = "t1")
        val fc2 = ChatEntry("fc2", "file_change", "+b", status = "completed", command = "b.kt", turnId = "t1")
        val answer = ChatEntry("a1", "Assistant", "Done.", turnId = "t1")

        val groupedBeforeMore = buildTranscriptDisplayItems(listOf(you, cmd1))
        val grouped = buildTranscriptDisplayItems(listOf(you, cmd1, fc1, cmd2, fc2, answer))
        assertEquals(6, grouped.size)
        val grp1 = grouped[1] as TranscriptDisplayItem.ActivityGroup
        assertEquals((groupedBeforeMore[1] as TranscriptDisplayItem.ActivityGroup).key, grp1.key)
        assertEquals(listOf("c1"), grp1.entries.map { it.id })
        val diff1 = grouped[2] as TranscriptDisplayItem.DiffSummary
        assertEquals(listOf("fc1"), diff1.sourceEntries.map { it.id })
        val grp2 = grouped[3] as TranscriptDisplayItem.ActivityGroup
        assertEquals(listOf("c2"), grp2.entries.map { it.id })
        assertFalse(grp2.running)
        assertTrue(grp2.hasError)
        assertEquals(1, grp2.errorCount)
        val diff2 = grouped[4] as TranscriptDisplayItem.DiffSummary
        assertEquals(listOf("fc2"), diff2.sourceEntries.map { it.id })
        assertEquals("a1", (grouped[5] as TranscriptDisplayItem.Entry).entry.id)
    }

    @Test fun alwaysGroupsWorkLogsAndCompactsCompletedDiffsChronologically() {
        val timeline = listOf(
            ChatEntry("u1", "You", "Check status", turnId = "t1"),
            ChatEntry("c1", "command", "", status = "completed", command = "git status", turnId = "t1"),
            ChatEntry("w1", "web", "", status = "completed", command = "search docs", turnId = "t1"),
            ChatEntry("fc1", "file_change", "+x", status = "completed", command = "a.kt", turnId = "t1"),
            ChatEntry("a1", "Assistant", "All clean.", turnId = "t1"),
        )
        val items = buildTranscriptDisplayItems(timeline)
        assertEquals(4, items.size)
        assertEquals("u1", (items[0] as TranscriptDisplayItem.Entry).entry.id)
        val group = items[1] as TranscriptDisplayItem.ActivityGroup
        assertEquals(listOf("c1", "w1"), group.entries.map { it.id })
        val diff = items[2] as TranscriptDisplayItem.DiffSummary
        assertEquals(listOf("fc1"), diff.sourceEntries.map { it.id })
        assertEquals("a1", (items[3] as TranscriptDisplayItem.Entry).entry.id)
    }

    @Test fun groupedModePlacesDiffBeforeRunningWorkGroupOrWhenDiffStartedFirst() {
        val you = ChatEntry("u1", "You", "Edit then run tests", turnId = "t1")
        val fc1 = ChatEntry("fc1", "file_change", "+fix", status = "completed", command = "app.kt", turnId = "t1")
        val cmdDone = ChatEntry("c1", "command", "ok", status = "completed", command = "read app.kt", turnId = "t1")
        val cmdRunning = ChatEntry("c2", "command", "", status = "inProgress", command = "gradle test", turnId = "t1")
        val answer = ChatEntry("a1", "Assistant", "Running tests now.", turnId = "t1")

        // Diff started first, then a command started running.
        val diffFirst = buildTranscriptDisplayItems(listOf(you, fc1, cmdRunning, answer))
        assertEquals(4, diffFirst.size)
        assertTrue(diffFirst[1] is TranscriptDisplayItem.DiffSummary)
        assertTrue(diffFirst[2] is TranscriptDisplayItem.ActivityGroup)
        assertTrue((diffFirst[2] as TranscriptDisplayItem.ActivityGroup).running)
        assertEquals("a1", (diffFirst[3] as TranscriptDisplayItem.Entry).entry.id)

        // Work started first, completed a diff, and a follow-up command is currently still inProgress.
        val runningAfterDiff = buildTranscriptDisplayItems(listOf(you, cmdDone, fc1, cmdRunning))
        assertEquals(4, runningAfterDiff.size)
        assertTrue(runningAfterDiff[1] is TranscriptDisplayItem.ActivityGroup)
        assertFalse((runningAfterDiff[1] as TranscriptDisplayItem.ActivityGroup).running)
        assertTrue(runningAfterDiff[2] is TranscriptDisplayItem.DiffSummary)
        assertTrue(runningAfterDiff[3] is TranscriptDisplayItem.ActivityGroup)
        assertTrue((runningAfterDiff[3] as TranscriptDisplayItem.ActivityGroup).running)
    }
}
