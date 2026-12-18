package dev.modex

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.ByteArrayInputStream
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.Collections
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

class AndroidConcurrencyHardeningTest {
    @get:Rule
    val tmp = TemporaryFolder()

    @Test
    fun journalStateCloneIsolatesAttachMutationsUntilCommitted() {
        val original = JournalState("inst-1", 42L)
        val staged = JournalState(original.instance, original.cursor)

        staged.hello(JSONObject().put("ready", true).put("instance", "inst-1"))
        staged.frame(
            JSONObject()
                .put("seq", 43L)
                .put("message", JSONObject().put("method", "status")),
        )

        assertEquals(42L, original.cursor)
        assertEquals("inst-1", original.instance)
        assertEquals(43L, staged.cursor)
    }

    @Test
    fun transportRpcQueuePreservesFifoOrderAndReportsFailuresWithoutStalling() = runBlocking {
        val sentOrder = Collections.synchronizedList(mutableListOf<Long>())
        val failedIds = Collections.synchronizedList(mutableListOf<Long>())
        val firstStarted = CountDownLatch(1)
        val releaseFirst = CountDownLatch(1)
        val allProcessed = CountDownLatch(4)
        val failureDelivered = CountDownLatch(1)

        val queue = TransportRpcQueue(
            sendFn = { cmd ->
                val id = cmd.getLong("id")
                if (id == 1L) {
                    firstStarted.countDown()
                    releaseFirst.await(5, TimeUnit.SECONDS)
                }
                if (id == 2L) {
                    allProcessed.countDown()
                    throw IOException("transient failure")
                }
                sentOrder.add(id)
                allProcessed.countDown()
            },
            scope = this,
            ioDispatcher = Dispatchers.IO,
            onSendFailed = { failed ->
                failedIds.add(failed.id)
                failureDelivered.countDown()
            },
        )

        assertTrue(queue.enqueue(1L, "threads/list", "", JSONObject().put("id", 1L)))
        assertTrue(firstStarted.await(5, TimeUnit.SECONDS))
        assertTrue(queue.enqueue(2L, "turn/start", "t1", JSONObject().put("id", 2L)))
        assertTrue(queue.enqueue(3L, "turn/steer", "t1", JSONObject().put("id", 3L)))
        assertTrue(queue.enqueue(4L, "threads/read", "t1", JSONObject().put("id", 4L)))
        releaseFirst.countDown()

        assertTrue(allProcessed.await(5, TimeUnit.SECONDS))
        assertTrue(failureDelivered.await(5, TimeUnit.SECONDS))
        assertEquals(listOf(1L, 3L, 4L), sentOrder)
        assertEquals(listOf(2L), failedIds)

        queue.close()
        assertFalse(queue.enqueue(5L, "status", "", JSONObject().put("id", 5L)))

        // Enqueue failure cleanup dispatched via non-immediate loop runs strictly after caller registers metadata.
        val events = mutableListOf<String>()
        val scopeDispatcher = coroutineContext[kotlin.coroutines.ContinuationInterceptor]!!
        if (!queue.enqueue(6L, "threads/options/set", "thr-1", JSONObject().put("id", 6L))) {
            launch(scopeDispatcher) { events.add("rollback-after-register") }
        }
        events.add("registered-request-metadata")
        kotlinx.coroutines.yield()
        assertEquals(listOf("registered-request-metadata", "rollback-after-register"), events)
    }

    @Test
    fun boundedTrackingStructuresCapGrowthAndPruneDeletedThreads() {
        var plans = emptySet<String>()
        for (i in 1..300) {
            plans = appendBoundedSet(plans, "plan-$i")
        }
        assertEquals(256, plans.size)
        assertFalse("plan-1" in plans)
        assertTrue("plan-300" in plans)

        var choices = emptyMap<String, ModelChoice>()
        for (i in 1..550) {
            choices = putBoundedMap(choices, "thr-$i", ModelChoice("m-$i", "medium"))
        }
        assertEquals(512, choices.size)
        assertFalse(choices.containsKey("thr-1"))
        assertTrue(choices.containsKey("thr-550"))

        val sessions = SessionState { 1000L }
        for (i in 1..530) {
            sessions.event(
                "turn/started",
                JSONObject()
                    .put("threadId", "thr-$i")
                    .put("turn", JSONObject().put("id", "turn-$i")),
            )
            sessions.event(
                "turn/completed",
                JSONObject()
                    .put("threadId", "thr-$i")
                    .put("turn", JSONObject().put("id", "turn-$i").put("status", "completed")),
            )
        }
        assertEquals(0L, sessions.activityVersion("thr-1"))
        assertTrue(sessions.activityVersion("thr-530") > 0L)

        sessions.remove("thr-530")
        assertEquals(0L, sessions.activityVersion("thr-530"))
        sessions.pruneThreadIds(setOf("thr-529"))
        assertEquals(0L, sessions.activityVersion("thr-529"))

        val cache = ModelCatalogueCache(freshTtlMs = 1_000L, maxEntries = 32)
        for (i in 1..40) {
            cache.put(
                RuntimeScope("codex", "/ws/$i"),
                listOf(ModelOption("m-$i", "m-$i", "medium", emptyList())),
                "",
                10_000L,
            )
        }
        assertNull(cache.get(RuntimeScope("codex", "/ws/1")))
        assertNotNull(cache.get(RuntimeScope("codex", "/ws/40")))
    }

    @Test
    fun previewOpenTargetResetsTunnelConnectingOnStaleEarlyReturnAndReset() = runBlocking {
        var connected = true
        val activeTransport = SshTransport()
        val holder = PreviewStateHolder(
            PreviewHostBridge(
                scope = this,
                isConnected = { connected },
                activeTransport = { activeTransport },
                activeConfig = { null },
                selectedThread = { "thr-1" },
                ownedThread = { "thr-1" },
                selectedWorkspace = { "/ws" },
                selectionGeneration = { 1L },
                connectionGeneration = { 1L },
                isSwitching = { false },
                isBusy = { false },
                isStopping = { false },
                isSteerSending = { false },
                isHistoryLoading = { false },
                isModeChanging = { false },
                isPermissionsWorking = { false },
                isPlanResponding = { false },
                isAttachmentWorking = { false },
                activeTurnId = { "" },
                messages = { emptyList() },
                decisions = { emptyList() },
                backendCapabilities = { BackendCapabilities.LegacyCodex },
                sessionCapabilities = {
                    BackendCapabilities.fromReady(
                        JSONObject()
                            .put("backend", "codex")
                            .put("capabilities", JSONArray().put("preview_tunnel")),
                    )
                },
                sessionAgent = { "codex" },
                sessionModel = { "" },
                sessionEffort = { "" },
                models = { emptyList() },
                runtimeDefaultModel = { ModelChoice() },
                agyOptionsUncertain = { false },
                agyModeRestoreRequired = { false },
                agyOptionsLoading = { false },
                hasJumpedHistory = { false },
                returnToLatestHistory = {},
                onRequest = { _, _, _ -> null },
                onRecordLocalPromptAndSteering = { _, _, _, _ -> },
                onSetMainError = {},
                orchestratorRuns = { emptyList() },
                isOrchestratorRunActionBusy = { false },
                sendOrchestratorFollowUp = { _, _, _ -> },
                sendOrchestratorAnnotationFollowUp = { null },
                onSetOrchestratorActionBusy = {},
                onSetOrchestratorRunError = {},
            ),
        )

        val tunnelMutexField = PreviewStateHolder::class.java.getDeclaredField("tunnelMutex").apply { isAccessible = true }
        val tunnelMutex = tunnelMutexField.get(holder) as Mutex
        tunnelMutex.lock()
        val target = PreviewTarget(
            id = "t1",
            url = "http://127.0.0.1:4173",
            host = "127.0.0.1",
            port = 4173,
            label = "dev",
            source = "detected",
            listening = true,
        )

        holder.openTarget(target)
        assertTrue(holder.previewTunnelConnectingOrFalse())

        // Disconnect before mutex is released so openTarget takes the stale pre-open early return.
        connected = false
        tunnelMutex.unlock()
        kotlinx.coroutines.yield()

        assertFalse("tunnelConnecting must clear on stale pre-open early return", holder.previewTunnelConnectingOrFalse())

        // Second scenario: resetTransientState(closeTunnel = false) must clear tunnelConnecting and bump generation.
        connected = true
        tunnelMutex.lock()
        holder.openTarget(target)
        assertTrue(holder.previewTunnelConnectingOrFalse())
        holder.resetTransientState(closeTunnel = false)
        assertFalse(holder.previewTunnelConnectingOrFalse())
        tunnelMutex.unlock()
        kotlinx.coroutines.yield()
        assertFalse(holder.previewTunnelConnectingOrFalse())
    }

    @Test
    fun appUpdaterDownloadCancelsCheckAndPreventsCheckOverwrite() = runBlocking {
        val cache = tmp.newFolder("updater-race")
        val apkBytes = "apk-content".toByteArray()
        val apkSha = MessageDigest.getInstance("SHA-256").digest(apkBytes).joinToString("") { "%02x".format(it) }
        val releasesJson = """
        [
          {
            "tag_name": "v0.1.0-dev.95",
            "draft": false,
            "prerelease": true,
            "assets": [
              {"name": "modex-0.1.0-dev.95.apk", "size": ${apkBytes.size}},
              {"name": "checksums.txt", "size": 120}
            ]
          }
        ]
        """.trimIndent().toByteArray()
        val checksumBytes = "$apkSha  modex-0.1.0-dev.95.apk\n".toByteArray()

        val releaseCount = AtomicInteger(0)
        val blockingCheckStarted = CountDownLatch(1)
        val releaseCheck = CountDownLatch(1)
        val apkStarted = CountDownLatch(1)
        val releaseApk = CountDownLatch(1)
        val stateLock = Any()

        val host = object : AppUpdateHost {
            override val cacheDir: File = cache
            override fun dispatchState(block: () -> Unit) { synchronized(stateLock) { block() } }
            override fun readInstalledVersion(): Pair<String, Long> = "0.1.0-dev.94" to 1004L
            override fun canRequestPackageInstalls(): Boolean = true
            override fun readLastCheckedAtMs(): Long = 0L
            override fun writeLastCheckedAtMs(timestampMs: Long) {}
            override fun openConnection(url: URL): HttpURLConnection {
                val u = url.toString()
                return when {
                    u == MODEX_GITHUB_RELEASES_API -> {
                        if (releaseCount.incrementAndGet() == 1) {
                            fixedConn(url, releasesJson)
                        } else {
                            object : HttpURLConnection(url) {
                                override fun getResponseCode(): Int = 200
                                override fun getContentLengthLong(): Long = releasesJson.size.toLong()
                                override fun getInputStream(): InputStream = object : InputStream() {
                                    private val inner = ByteArrayInputStream(releasesJson)
                                    override fun read(): Int {
                                        blockingCheckStarted.countDown()
                                        releaseCheck.await(5, TimeUnit.SECONDS)
                                        return inner.read()
                                    }
                                }
                                override fun disconnect() { releaseCheck.countDown() }
                                override fun usingProxy(): Boolean = false
                                override fun connect() {}
                            }
                        }
                    }
                    u.endsWith("/checksums.txt") -> fixedConn(url, checksumBytes)
                    u.endsWith("/modex-0.1.0-dev.95.apk") -> object : HttpURLConnection(url) {
                        override fun getResponseCode(): Int = 200
                        override fun getContentLengthLong(): Long = apkBytes.size.toLong()
                        override fun getInputStream(): InputStream = object : InputStream() {
                            private val inner = ByteArrayInputStream(apkBytes)
                            override fun read(): Int {
                                apkStarted.countDown()
                                releaseApk.await(5, TimeUnit.SECONDS)
                                return inner.read()
                            }
                        }
                        override fun disconnect() { releaseApk.countDown() }
                        override fun usingProxy(): Boolean = false
                        override fun connect() {}
                    }
                    else -> throw IOException("unexpected $u")
                }
            }
        }

        val manager = AppUpdateManager(null, host)
        manager.checkForUpdates(force = true)
        manager.awaitIdleForTest()
        assertEquals(AppUpdatePhase.AVAILABLE, manager.state.phase)

        // Start a second background check, wait until it's mid-flight, then trigger download.
        manager.checkForUpdates(force = true)
        assertTrue(blockingCheckStarted.await(5, TimeUnit.SECONDS))
        manager.downloadAndVerifyUpdate()
        assertEquals(AppUpdatePhase.DOWNLOADING, manager.state.phase)
        releaseCheck.countDown()
        assertTrue(apkStarted.await(5, TimeUnit.SECONDS))
        // In-flight check must NOT revert phase from DOWNLOADING back to AVAILABLE.
        assertEquals(AppUpdatePhase.DOWNLOADING, manager.state.phase)

        releaseApk.countDown()
        manager.awaitIdleForTest()
        assertEquals(AppUpdatePhase.READY_TO_INSTALL, manager.state.phase)
    }

    @Test
    fun promptDraftsFlushAsyncPersistsOffCallingThreadWithoutBlocking() {
        val callerThread = Thread.currentThread()
        val writeStarted = CountDownLatch(1)
        val allowWriteFinish = CountDownLatch(1)
        val writeCompleted = CountDownLatch(1)
        var savedJson: JSONObject? = null
        var writerThread: Thread? = null
        val scope = kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + Dispatchers.Default)

        try {
            val drafts = PromptDrafts(
                loadFn = { null },
                saveFn = { json ->
                    writerThread = Thread.currentThread()
                    writeStarted.countDown()
                    allowWriteFinish.await(5, TimeUnit.SECONDS)
                    savedJson = json
                    writeCompleted.countDown()
                },
                clearFn = {},
                scope = scope,
            )

            drafts.update("thr-1", PromptDraft("queued message"))
            drafts.flushAsync()

            assertTrue(writeStarted.await(5, TimeUnit.SECONDS))
            assertTrue("flushAsync must run disk IO off caller thread", writerThread !== callerThread)
            allowWriteFinish.countDown()
            assertTrue(writeCompleted.await(5, TimeUnit.SECONDS))
            assertEquals("queued message", savedJson?.getJSONObject("thr-1")?.getString("text"))
        assertFalse(shouldMarkSessionSettingUncertain(sendFailure = true))
        assertTrue(shouldMarkSessionSettingUncertain(sendFailure = false))
        } finally {
            scope.coroutineContext[kotlinx.coroutines.Job]?.cancel()
        }
    }

    private fun PreviewStateHolder.previewTunnelConnectingOrFalse(): Boolean = tunnelConnecting

    private fun fixedConn(url: URL, payload: ByteArray): HttpURLConnection = object : HttpURLConnection(url) {
        override fun getResponseCode(): Int = 200
        override fun getContentLengthLong(): Long = payload.size.toLong()
        override fun getInputStream(): InputStream = ByteArrayInputStream(payload)
        override fun disconnect() {}
        override fun usingProxy(): Boolean = false
        override fun connect() {}
    }
}
