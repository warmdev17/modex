package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class FollowUpQueuePersistenceTest {
    @Test
    fun roundTripPreservesItemsIdsTextCreatedAtAndPausedFlag() {
        val original = mapOf(
            "t1" to ThreadFollowUpQueue(
                items = listOf(
                    QueuedFollowUp("q1", "first task", 100L),
                    QueuedFollowUp("q2", "second\nmultiline", 200L),
                ),
                paused = true,
            ),
            "t2" to ThreadFollowUpQueue(
                items = listOf(QueuedFollowUp("q3", "ready now", 300L)),
                paused = false,
            ),
            "empty" to ThreadFollowUpQueue(items = emptyList(), paused = true),
            "   " to ThreadFollowUpQueue(items = listOf(QueuedFollowUp("q4", "ignored", 400L))),
        )

        val encoded = encodeFollowUpQueuesJson(original)
        val decoded = decodeFollowUpQueuesJson(encoded)

        assertEquals(2, decoded.size)
        assertEquals(original["t1"], decoded["t1"])
        assertEquals(original["t2"], decoded["t2"])
        assertTrue(decoded["t1"]!!.paused)
        assertFalse(decoded["t2"]!!.paused)
        assertFalse(decoded.containsKey("empty"))
        assertFalse(decoded.containsKey("   "))
    }

    @Test
    fun decodeSkipsMalformedAndBlankEntriesWithoutFailingValidOnes() {
        assertEquals(emptyMap<String, ThreadFollowUpQueue>(), decodeFollowUpQueuesJson(null))
        assertEquals(emptyMap<String, ThreadFollowUpQueue>(), decodeFollowUpQueuesJson(""))
        assertEquals(emptyMap<String, ThreadFollowUpQueue>(), decodeFollowUpQueuesJson("{bad json"))
        assertEquals(emptyMap<String, ThreadFollowUpQueue>(), decodeFollowUpQueuesJson("[]"))

        val root = JSONObject()
            .put("   ", JSONObject().put("items", JSONArray().put(JSONObject().put("id", "x").put("text", "hi"))))
            .put("not-object", "oops")
            .put("missing-items", JSONObject().put("paused", true))
            .put(
                "mixed",
                JSONObject()
                    .put("paused", true)
                    .put(
                        "items",
                        JSONArray()
                            .put("bad-string-entry")
                            .put(JSONObject().put("id", "  ").put("text", "blank id"))
                            .put(JSONObject().put("id", 123).put("text", "numeric id"))
                            .put(JSONObject().put("id", "b1").put("text", "   "))
                            .put(JSONObject().put("id", "b2").put("text", 456))
                            .put(JSONObject().put("id", "ok1").put("text", "  valid item  ").put("createdAtMs", 42L))
                            .put(JSONObject().put("id", "ok1").put("text", "duplicate id").put("createdAtMs", 43L))
                            .put(JSONObject().put("id", "ok2").put("text", "negative ts").put("createdAtMs", -9L)),
                    ),
            )
            .put(
                "all-invalid",
                JSONObject().put("paused", false).put("items", JSONArray().put(JSONObject().put("id", "a").put("text", ""))),
            )

        val decoded = decodeFollowUpQueuesJson(root.toString())
        assertEquals(setOf("mixed"), decoded.keys)
        val queue = decoded["mixed"]!!
        assertTrue(queue.paused)
        assertEquals(
            listOf(
                QueuedFollowUp("ok1", "valid item", 42L),
                QueuedFollowUp("ok2", "negative ts", 0L),
            ),
            queue.items,
        )
    }

    @Test
    fun enforcesMaxItemsPerThreadAndMaxPersistedThreads() {
        val overfullItems = (1..(MAX_FOLLOW_UP_QUEUE + 5)).map { i ->
            QueuedFollowUp("id-$i", "msg $i", i.toLong())
        }
        val manyThreads = (1..(MAX_PERSISTED_FOLLOW_UP_THREADS + 12)).associate { t ->
            "t-$t" to ThreadFollowUpQueue(
                items = listOf(QueuedFollowUp("q-$t", "prompt $t", t.toLong())),
                paused = (t % 2 == 0),
            )
        } + ("overfull" to ThreadFollowUpQueue(items = overfullItems, paused = false))

        val encoded = encodeFollowUpQueuesJson(manyThreads)
        val decoded = decodeFollowUpQueuesJson(encoded)

        assertEquals(MAX_PERSISTED_FOLLOW_UP_THREADS, decoded.size)
        // Newest threads (highest createdAtMs) are retained.
        val highestThread = "t-${MAX_PERSISTED_FOLLOW_UP_THREADS + 12}"
        assertTrue(decoded.containsKey(highestThread))
        assertFalse(decoded.containsKey("t-1"))

        val singleEncoded = encodeFollowUpQueuesJson(mapOf("overfull" to ThreadFollowUpQueue(items = overfullItems)))
        val singleDecoded = decodeFollowUpQueuesJson(singleEncoded)["overfull"]!!
        assertEquals(MAX_FOLLOW_UP_QUEUE, singleDecoded.items.size)
        assertEquals("id-1", singleDecoded.items.first().id)
        assertEquals("id-$MAX_FOLLOW_UP_QUEUE", singleDecoded.items.last().id)

        // Direct decode also enforces MAX_FOLLOW_UP_QUEUE even on hand-crafted oversized payloads.
        val rawArr = JSONArray()
        for (i in 1..(MAX_FOLLOW_UP_QUEUE + 4)) {
            rawArr.put(JSONObject().put("id", "raw-$i").put("text", "raw $i").put("createdAtMs", i.toLong()))
        }
        val rawJson = JSONObject().put("t", JSONObject().put("items", rawArr)).toString()
        val rawDecoded = decodeFollowUpQueuesJson(rawJson)["t"]!!
        assertEquals(MAX_FOLLOW_UP_QUEUE, rawDecoded.items.size)
    }

    @Test
    fun toggleQueuePausedFlipsOnlyNonEmptyQueues() {
        assertFalse(toggleQueuePaused(ThreadFollowUpQueue()).paused)
        val nonEmpty = enqueueFollowUp(ThreadFollowUpQueue(), "check tests", 1L, "q1")!!
        val paused = toggleQueuePaused(nonEmpty)
        assertTrue(paused.paused)
        val resumed = toggleQueuePaused(paused)
        assertFalse(resumed.paused)
    }

    @Test
    fun capsOversizedItemTextSafelyWithoutSplittingSurrogatePairs() {
        val longAscii = "a".repeat(MAX_FOLLOW_UP_ITEM_CHARS + 500)
        val splitEmoji = "x".repeat(MAX_FOLLOW_UP_ITEM_CHARS - 1) + "🚀tail"
        val oversizedBlank = "   " + "\n".repeat(MAX_FOLLOW_UP_ITEM_CHARS + 50)
        val queues = mapOf(
            "t1" to ThreadFollowUpQueue(
                items = listOf(
                    QueuedFollowUp("ascii", longAscii, 10L),
                    QueuedFollowUp("emoji", splitEmoji, 20L),
                    QueuedFollowUp("blank", oversizedBlank, 30L),
                ),
            ),
        )

        val encoded = encodeFollowUpQueuesJson(queues)
        val encodedObj = JSONObject(encoded).getJSONObject("t1").getJSONArray("items")
        assertEquals(2, encodedObj.length())
        assertEquals(MAX_FOLLOW_UP_ITEM_CHARS, encodedObj.getJSONObject(0).getString("text").length)
        val encodedEmoji = encodedObj.getJSONObject(1).getString("text")
        assertEquals(MAX_FOLLOW_UP_ITEM_CHARS - 1, encodedEmoji.length)
        assertFalse(Character.isHighSurrogate(encodedEmoji.last()))

        val rawJson = JSONObject().put(
            "t1",
            JSONObject().put(
                "items",
                JSONArray()
                    .put(JSONObject().put("id", "ascii").put("text", longAscii).put("createdAtMs", 10L))
                    .put(JSONObject().put("id", "emoji").put("text", splitEmoji).put("createdAtMs", 20L))
                    .put(JSONObject().put("id", "blank").put("text", oversizedBlank).put("createdAtMs", 30L)),
            ),
        ).toString()
        val decoded = decodeFollowUpQueuesJson(rawJson)["t1"]!!.items
        assertEquals(2, decoded.size)
        assertEquals(MAX_FOLLOW_UP_ITEM_CHARS, decoded[0].text.length)
        assertEquals(MAX_FOLLOW_UP_ITEM_CHARS - 1, decoded[1].text.length)
        assertFalse(Character.isHighSurrogate(decoded[1].text.last()))
    }

    @Test
    fun roundTripsAttachmentsAndHandlesLegacyOrMalformedPayloads() {
        val img = Attachment("/remote/screen.png", "screen.png", "image", 2048L)
        val snippet = Attachment("/remote/Main.kt", "Main.kt", "file", 512L, lineStart = 12, lineEnd = 24)
        val original = mapOf(
            "t-att" to ThreadFollowUpQueue(
                items = listOf(
                    QueuedFollowUp("q-img-only", "", 10L, attachments = listOf(img)),
                    QueuedFollowUp("q-both", "look here", 20L, attachments = listOf(img, snippet)),
                    QueuedFollowUp("q-text-only", "no files", 30L),
                ),
                paused = false,
            ),
        )
        val encoded = encodeFollowUpQueuesJson(original)
        val encodedItems = JSONObject(encoded).getJSONObject("t-att").getJSONArray("items")
        assertTrue(encodedItems.getJSONObject(0).has("attachments"))
        assertFalse(encodedItems.getJSONObject(2).has("attachments"))

        val decoded = decodeFollowUpQueuesJson(encoded)
        assertEquals(original, decoded)

        val noisyJson = JSONObject().put(
            "t-mix",
            JSONObject().put(
                "items",
                JSONArray()
                    .put(JSONObject().put("id", "legacy").put("text", "old entry").put("createdAtMs", 1L))
                    .put(
                        JSONObject()
                            .put("id", "bad-att-only")
                            .put("text", "   ")
                            .put("attachments", JSONArray().put("nope").put(JSONObject().put("path", ""))),
                    )
                    .put(
                        JSONObject()
                            .put("id", "partial-att")
                            .put("text", JSONObject.NULL)
                            .put(
                                "attachments",
                                JSONArray()
                                    .put("bad")
                                    .put(JSONObject().put("path", "/ok.png").put("name", "ok.png").put("kind", "image").put("size", 99)),
                            ),
                    ),
            ),
        ).toString()
        val mixed = decodeFollowUpQueuesJson(noisyJson)["t-mix"]!!.items
        assertEquals(2, mixed.size)
        assertEquals(emptyList<Attachment>(), mixed[0].attachments)
        assertEquals("", mixed[1].text)
        assertEquals(listOf(Attachment("/ok.png", "ok.png", "image", 99L)), mixed[1].attachments)
    }
}
