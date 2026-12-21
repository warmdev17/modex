package dev.modex

import android.content.Intent
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class Batch1AndroidPolishTest {
    @Test
    fun systemNotificationAccentFollowsOsShadeNotInAppOverride() {
        assertEquals(0xFF1E66F5.toInt(), resolveSystemNotificationAccentArgb(systemDark = false, accentId = "blue"))
        assertEquals(0xFF89B4FA.toInt(), resolveSystemNotificationAccentArgb(systemDark = true, accentId = "blue"))
    }

    @Test
    fun pendingNotificationActionStorePeekPreservesTokenUntilConsume() {
        val store = PendingNotificationActionStore()
        val entry = RegisteredNotificationAction(
            token = "tok-1",
            tag = "modex:turn:h:t1",
            notifyId = 1001,
            channel = TURN_UPDATES_CHANNEL_ID,
            openIntent = Intent(),
            heading = "Heading",
            profileId = "p1",
            relayHostId = "",
            hostKey = "h",
            threadId = "t1",
            agent = "codex",
            workspace = "/ws",
            lang = ResolvedLanguage.EN,
            osAction = OsNotificationAction(
                id = "reply",
                label = "Reply",
                isReply = true,
                payload = NotificationActionPayload.Reply(),
            ),
            isTest = false,
        )
        store.register(listOf(entry))
        assertNotNull(store.peek("tok-1"))
        assertNotNull(store.peek("tok-1"))
        assertEquals("tok-1", store.consume("tok-1")?.token)
        assertNull(store.peek("tok-1"))
        assertNull(store.consume("tok-1"))
    }

    @Test
    fun offlineCachedSessionSelectionRequiresOptInFlag() {
        assertTrue(
            shouldSelectSession(
                connected = false,
                targetId = "cached-thread",
                activeLoadId = "",
                historyLoading = false,
                switching = false,
                allowOfflineCached = true,
            ),
        )
        assertTrue(
            !shouldSelectSession(
                connected = false,
                targetId = "uncached-thread",
                activeLoadId = "",
                historyLoading = false,
                switching = false,
                allowOfflineCached = false,
            ),
        )
        assertTrue(
            !shouldSelectSession(
                connected = false,
                targetId = "   ",
                activeLoadId = "",
                historyLoading = false,
                switching = false,
                allowOfflineCached = true,
            ),
        )
    }

    @Test
    fun markdownFileLinksSupportLineRangesSpacesWindowsAndExtensionlessFiles() {
        assertEquals(10..20, parseMarkdownFileLineRange("src/App.kt#L10-L20"))
        assertEquals(42..42, parseMarkdownFileLineRange("file:///repo/main.go#L42"))
        assertNull(parseMarkdownFileLineRange("src/App.kt"))

        assertEquals(
            "/repo/my folder/App.kt",
            resolveMarkdownFileTarget("file:///repo/my folder/App.kt#L10-L20", "/repo"),
        )
        assertEquals(
            "C:/Users/dev/project/main.go",
            resolveMarkdownFileTarget("file:///C:/Users/dev/project/main.go#L12", "/repo"),
        )
        assertEquals("/repo/Makefile", resolveMarkdownFileTarget("Makefile", "/repo"))
        assertEquals("/repo/.env", resolveMarkdownFileTarget(".env", "/repo"))
        assertEquals("/repo/assets/logo.png", resolveMarkdownFileTarget("assets/logo.png", "/repo"))
        assertEquals("/repo/demo.mp4", resolveMarkdownFileTarget("demo.mp4", "/repo"))
        assertEquals("/repo/lib/main.dart", resolveMarkdownFileTarget("lib/main.dart", "/repo"))
        assertEquals("/repo/Makefile", resolveInlineFileCode("Makefile", "/repo"))
        assertNull(resolveMarkdownFileTarget("file:///repo/../secret", "/repo"))
    }
}
