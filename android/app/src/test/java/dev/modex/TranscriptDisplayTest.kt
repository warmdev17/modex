package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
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
}
