package dev.modex

import org.junit.Assert.assertEquals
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

    @Test fun topVisibleDisplayIndexAndPreviousPromptTargetWorkWithReverseLayout() {
        val u1 = ChatEntry(id = "u1", role = "You", text = "First prompt")
        val a1 = ChatEntry(id = "a1", role = "Assistant", text = "Reply 1")
        val u2 = ChatEntry(id = "u2", role = "You", text = "Second prompt")
        val a2 = ChatEntry(id = "a2", role = "Assistant", text = "Reply 2")
        val display = buildTranscriptDisplayItems(listOf(u1, a1, u2, a2))
        val remote = PromptAnchor(id = "u0", preview = "Older remote prompt", cursor = "42")

        // Suppose footerItemCount = 2 (history-bottom + 1 decision card):
        // list 0..1 = footer, 2 = a2 (d3), 3 = u2 (d2), 4 = a1 (d1), 5 = u1 (d0), 6 = history-top loader.
        val topAtLatest = topVisibleDisplayIndex(listOf(0, 1, 2, 3, 4, 6), displayItemsSize = 4, footerItemCount = 2)
        assertEquals(1, topAtLatest)
        assertEquals(
            PreviousPromptTarget.Local(0, u1),
            resolvePreviousPromptTarget(display, firstVisibleItemIndex = topAtLatest, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )

        val topAtU1 = topVisibleDisplayIndex(listOf(2, 3, 4, 5, 6), displayItemsSize = 4, footerItemCount = 2)
        assertEquals(0, topAtU1)
        assertEquals(
            null,
            resolvePreviousPromptTarget(display, firstVisibleItemIndex = topAtU1, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )

        val topAtA2 = topVisibleDisplayIndex(listOf(0, 1, 2), displayItemsSize = 4, footerItemCount = 2)
        assertEquals(3, topAtA2)
        assertEquals(
            PreviousPromptTarget.Local(2, u2),
            resolvePreviousPromptTarget(display, firstVisibleItemIndex = topAtA2, headerOffset = 0, remoteAnchor = remote, hasOlderHistory = true),
        )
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
}
