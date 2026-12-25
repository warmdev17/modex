package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

class Phase12PolishTest {
    @Test fun relaySocketCallbackAbortsBlockedHttpGetQuickly() {
        ServerSocket(0, 4, InetAddress.getByName("127.0.0.1")).use { server ->
            val port = server.localPort
            val acceptedLatch = CountDownLatch(1)
            val serverThread = Thread({
                runCatching {
                    server.accept().use { client ->
                        acceptedLatch.countDown()
                        Thread.sleep(5_000)
                    }
                }
            }, "test-relay-stall-server").apply { isDaemon = true; start() }

            val createdSocket = AtomicReference<Socket?>(null)
            val startedMs = System.currentTimeMillis()
            val killer = Thread({
                if (acceptedLatch.await(2, TimeUnit.SECONDS)) {
                    Thread.sleep(40)
                    runCatching { createdSocket.get()?.close() }
                }
            }, "test-relay-abort").apply { isDaemon = true; start() }

            var failed: Throwable? = null
            try {
                RelayClient.httpGetJson(
                    url = "http://127.0.0.1:$port/v1/relays",
                    tlsPin = "",
                    token = "test-token",
                    timeoutMs = 10_000,
                    onSocketCreated = { sock -> createdSocket.set(sock) },
                )
            } catch (err: IOException) {
                failed = err
            } finally {
                killer.join(1_000)
                serverThread.interrupt()
            }

            val elapsedMs = System.currentTimeMillis() - startedMs
            assertNotNull("Expected aborted IOException", failed)
            assertNotNull("Expected onSocketCreated callback to register socket", createdSocket.get())
            assertTrue("Expected fast abort < 500ms, got ${elapsedMs}ms", elapsedMs < 500L)
        }
    }

    @Test fun relayClearCacheCompletesSafely() {
        RelayClient.clearCache()
        RelayClient.clearCache()
    }

    @Test fun resolveTopVisibleDisplayIndexAndPreviousPromptTargetHandleGrowthFrameWithoutFlicker() {
        val u0 = ChatEntry(id = "u0", role = "You", text = "Older prompt")
        val u1 = ChatEntry(id = "u1", role = "You", text = "First prompt")
        val a1 = ChatEntry(id = "a1", role = "Assistant", text = "Reply 1")
        val u2 = ChatEntry(id = "u2", role = "You", text = "Second prompt")
        val a2 = ChatEntry(id = "a2", role = "Assistant", text = "Reply 2")
        val display = buildTranscriptDisplayItems(listOf(u1, a1, u2, a2))
        val indexByKey = display.withIndex().associate { (i, item) -> item.key to i }
        val remote = PromptAnchor(id = "u0", preview = "Older remote prompt", cursor = "42")

        // Visible keys in reverseLayout go from visual bottom (footer) to visual top ("history-top").
        val kU1 = display[0].key
        val kA1 = display[1].key
        val kU2 = display[2].key
        val kA2 = display[3].key

        val topAtLatest = resolveTopVisibleDisplayIndex(listOf("history-bottom", "decision-1", kA2, kU2, kA1, "history-top"), indexByKey, display.size)
        assertEquals(1, topAtLatest)
        assertEquals(
            PreviousPromptTarget.Local(0, u1),
            resolvePreviousPromptTarget(display, firstVisibleItemIndex = topAtLatest, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )

        val topAtU1 = resolveTopVisibleDisplayIndex(listOf(kA2, kU2, kA1, kU1, "history-top"), indexByKey, display.size)
        assertEquals(0, topAtU1)
        assertEquals(
            null,
            resolvePreviousPromptTarget(display, firstVisibleItemIndex = topAtU1, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )

        val topAtA2 = resolveTopVisibleDisplayIndex(listOf("history-bottom", "decision-1", kA2), indexByKey, display.size)
        assertEquals(3, topAtA2)
        assertEquals(
            PreviousPromptTarget.Local(2, u2),
            resolvePreviousPromptTarget(display, firstVisibleItemIndex = topAtA2, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )

        // Growth-frame race: displayItems grew (u0 prepended), but LazyColumn still reports old visibleKeys including stale "history-top".
        val grown = buildTranscriptDisplayItems(listOf(u0, u1, a1, u2, a2))
        val grownMap = grown.withIndex().associate { (i, item) -> item.key to i }
        val topOnGrowthFrame = resolveTopVisibleDisplayIndex(listOf("history-bottom", kA2, kU2, kA1, "history-top"), grownMap, grown.size)
        assertEquals(2, topOnGrowthFrame)
        assertEquals(
            PreviousPromptTarget.Local(1, u1),
            resolvePreviousPromptTarget(grown, firstVisibleItemIndex = topOnGrowthFrame, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )

        // Footer-only visible keys scan from bottom so a valid local prompt is still found instead of falling to index 0.
        val footerOnlyTop = resolveTopVisibleDisplayIndex(listOf("history-bottom", "history-top"), grownMap, grown.size)
        assertEquals(grown.size, footerOnlyTop)
        assertEquals(
            PreviousPromptTarget.Local(3, u2),
            resolvePreviousPromptTarget(grown, firstVisibleItemIndex = footerOnlyTop, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )
    }

    @Test fun resolveOlderPromptAnchorPreservesUnloadedAnchorUntilLoadedOrExhausted() {
        val prev = PromptAnchor(id = "u0", preview = "Initial prompt", cursor = "10")
        val newer = PromptAnchor(id = "u0-alt", preview = "Newer anchor", cursor = "8")
        val withoutU0 = listOf(ChatEntry(id = "c1", role = "command", command = "ls"))
        val withU0 = listOf(ChatEntry(id = "u0", role = "You", text = "Initial prompt"))

        // Incoming anchor always wins.
        assertEquals(newer, resolveOlderPromptAnchor(newer, prev, nextCursor = "8", mergedEntries = withoutU0))
        // Omitted anchor preserves previous while cursor remains non-blank and anchor id is not yet loaded.
        assertEquals(prev, resolveOlderPromptAnchor(null, prev, nextCursor = "12", mergedEntries = withoutU0))
        // Cleared once the anchor id is loaded or cursor is exhausted.
        assertEquals(null, resolveOlderPromptAnchor(null, prev, nextCursor = "12", mergedEntries = withU0))
        assertEquals(null, resolveOlderPromptAnchor(null, prev, nextCursor = "", mergedEntries = withoutU0))
    }

    @Test fun clearCompletedSubagentsHidesTerminalAndResurfacesWhenActiveOrNewMilestone() {
        val done = AgentTimeline(id = "ag-done", label = "Research", status = "completed", milestones = listOf("m1"))
        val failed = AgentTimeline(id = "ag-fail", label = "Build", status = "errored", milestones = listOf("m1", "m2"))
        val running = AgentTimeline(id = "ag-run", label = "Review", status = "running", milestones = listOf("m1"))

        val dismissed = markCompletedSubagentsDismissed(emptyMap(), "t-1", listOf(done, failed, running))
        val visibleAfterClear = filterVisibleSubagents(dismissed, "t-1", listOf(done, failed, running))
        assertEquals(listOf("ag-run"), visibleAfterClear.map { it.id })

        // Resurface if a previously completed agent becomes active again.
        val reactivated = done.copy(status = "running")
        assertEquals(
            listOf("ag-done", "ag-run"),
            filterVisibleSubagents(dismissed, "t-1", listOf(reactivated, failed, running)).map { it.id },
        )

        // Resurface if a previously completed agent gains a new milestone.
        val extended = failed.copy(milestones = listOf("m1", "m2", "m3"))
        assertEquals(
            listOf("ag-fail", "ag-run"),
            filterVisibleSubagents(dismissed, "t-1", listOf(done, extended, running)).map { it.id },
        )

        // Other threads remain unaffected.
        assertEquals(
            listOf("ag-done", "ag-fail", "ag-run"),
            filterVisibleSubagents(dismissed, "t-2", listOf(done, failed, running)).map { it.id },
        )
    }

    @Test fun dismissedSubagentsRoundTripsJsonFiltersMalformedAndCapsAt32Threads() {
        val raw = LinkedHashMap<String, Map<String, Int>>()
        for (i in 1..35) {
            raw["t-$i"] = mapOf("ag-$i" to i)
        }
        val json = dismissedSubagentsToJson(raw)
        assertEquals(32, json.length())
        // Inject malformed entries to verify reader ignores them safely
        json.put("", org.json.JSONObject().put("ag-x", 1))
        json.put("t-bad-obj", "not-an-object")
        json.put(
            "t-mixed",
            org.json.JSONObject()
                .put("ok", 2)
                .put("neg", -1)
                .put("str", "bad")
                .put("", 5),
        )
        val restored = readDismissedSubagents(json)
        assertFalse(restored.containsKey("t-1"))
        assertFalse(restored.containsKey("t-2"))
        assertFalse(restored.containsKey("t-3"))
        assertFalse(restored.containsKey(""))
        assertFalse(restored.containsKey("t-bad-obj"))
        assertEquals(mapOf("ag-35" to 35), restored["t-35"])
        assertEquals(mapOf("ok" to 2), restored["t-mixed"])
        assertEquals(32, restored.size)
        assertTrue(readDismissedSubagents(null).isEmpty())
    }
}
