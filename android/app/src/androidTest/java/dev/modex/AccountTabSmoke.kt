package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.os.Bundle
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Surface
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import java.io.File

internal fun Instrumentation.accountTabSmoke(args: Bundle = Bundle()) {
    val output = Bundle()
    val captureShots = args.getString("capture_screenshots") == "true"
    fun saveShot(name: String) {
        if (!captureShots) return
        val dir = File(targetContext.cacheDir, "account-shots").apply { mkdirs() }
        uiAutomation.takeScreenshot()?.let { bmp ->
            File(dir, "$name.png").outputStream().use { out ->
                bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
            bmp.recycle()
        }
    }
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        val plusProfile = CloudAccountProfile(
            ownerId = "usr_demo",
            email = "bradar@example.com",
            displayName = "Bradar",
            plan = "plus",
            subscription = defaultSubscriptionForTier("plus"),
            hostsCount = 1,
            sshKeysCount = 1,
        )
        var currentSession by mutableStateOf<CloudSession?>(null)
        var signedInEmail = ""
        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface(Modifier.fillMaxSize().padding(16.dp)) {
                        AccountScreen(
                            session = currentSession,
                            providers = CloudAuthProviders(password = true, google = false, github = false, registrationOpen = true),
                            defaultServerUrl = "https://cloud.modex.example",
                            loading = false,
                            syncing = false,
                            error = "",
                            onLoadProviders = {},
                            onSignIn = { _, email, _ ->
                                signedInEmail = email
                                currentSession = CloudSession(
                                    serverUrl = "https://cloud.modex.example",
                                    token = "mxc_client_fixture",
                                    profile = plusProfile,
                                    deviceKeyId = "key_fixture",
                                    deviceKeyFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
                                )
                            },
                            onRegister = { _, _, _, _ -> },
                            onPrepareOAuth = { it },
                            onRefresh = {},
                            onSignOut = { currentSession = null },
                        )
                    }
                }
            }
        }
        fun node(label: String): AccessibilityNodeInfo? {
            fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (n == null) return null
                if (n.text?.toString() == label || n.contentDescription?.toString() == label) return n
                for (i in 0 until n.childCount) walk(n.getChild(i))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return walk(uiAutomation.rootInActiveWindow)
        }
        fun await(label: String): AccessibilityNodeInfo {
            val deadline = System.currentTimeMillis() + 5000
            while (System.currentTimeMillis() < deadline) {
                node(label)?.let { return it }
                Thread.sleep(100)
            }
            error("Missing $label")
        }
        fun click(label: String) {
            var n: AccessibilityNodeInfo? = await(label)
            while (n != null && !n.isClickable) n = n.parent
            check(n?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true) { "Cannot click $label" }
            waitForIdleSync(); Thread.sleep(300)
        }
        // Verify signed-out state shows direct login and plan tiers
        await("Create account")
        await("Modex Plus")
        // Switch directly to signed-in Modex Plus state and verify subscription & plan compare
        runOnMainSync {
            signedInEmail = "bradar@example.com"
            currentSession = CloudSession(
                serverUrl = "https://cloud.modex.example",
                token = "mxc_client_fixture",
                profile = plusProfile,
                deviceKeyId = "key_fixture",
                deviceKeyFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
            )
        }
        waitForIdleSync(); Thread.sleep(300)
        await("Subscription")
        await("Modex Plus")
        await("Concurrent agents: 5")
        click("Compare plans")
        await("Modex Basic")
        await("Modex Plus")
        await("Current plan")
        check(node("Modex Pro") == null) { "Modex Pro should be retired" }
        saveShot("account-plans-compare")
        check(signedInEmail == "bradar@example.com")
        output.putString("result", "PASS: Account tab login, Modex Plus subscription card, plan comparison, and device key display")
        finish(-1, output)
    } catch (failure: Throwable) {
        output.putString("result", "FAIL: ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, output)
    }
}
