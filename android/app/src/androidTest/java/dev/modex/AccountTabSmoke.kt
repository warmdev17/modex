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
        val demoProfile = CloudAccountProfile(
            ownerId = "usr_demo",
            email = "bradar@example.com",
            displayName = "Bradar",
            hostsCount = 1,
            sshKeysCount = 1,
        )
        var currentSession by mutableStateOf<CloudSession?>(null)
        var currentProviders by mutableStateOf(
            CloudAuthProviders(
                password = true,
                passwordRegistration = true,
                google = false,
                github = false,
                registrationOpen = true,
            ),
        )
        var signedInEmail = ""
        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface(Modifier.fillMaxSize().padding(16.dp)) {
                        AccountScreen(
                            session = currentSession,
                            providers = currentProviders,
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
                                    profile = demoProfile,
                                    deviceKeyId = "key_fixture",
                                    deviceKeyFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
                                )
                            },
                            onRegister = { _, _, _, _ -> },
                            onPrepareOAuth = { url, provider -> buildOAuthStartUrl(url, provider, "fixture-state-0123456789") },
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
        // 1. Self-hosted password + registration state shows Create account + Zero-Trust overview and zero plan tiers
        await("Create account")
        await("Zero-Trust BYO Host")
        check(node("Modex Basic") == null && node("Modex Plus") == null && node("Modex Pro") == null && node("Subscription") == null) {
            "Plan tier cards should be completely removed"
        }
        // 2. Community Relay OAuth-only state shows primary GitHub login + Server URL toggle and hides Email/Password
        runOnMainSync {
            currentProviders = CloudAuthProviders(
                password = false,
                passwordRegistration = false,
                google = false,
                github = true,
                registrationOpen = true,
            )
        }
        waitForIdleSync(); Thread.sleep(300)
        await("Continue with GitHub")
        await("Server URL")
        await("Zero-Trust BYO Host")
        check(node("Create account") == null && node("Email") == null && node("Password") == null) {
            "OAuth-only community relay mode must hide Email/Password and Create account UI"
        }
        saveShot("account-oauth-community")
        // 3. Signed-in state shows clean Zero-Trust profile + SSH device key
        runOnMainSync {
            signedInEmail = "bradar@example.com"
            currentSession = CloudSession(
                serverUrl = "https://cloud.modex.example",
                token = "mxc_client_fixture",
                profile = demoProfile,
                deviceKeyId = "key_fixture",
                deviceKeyFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
            )
        }
        waitForIdleSync(); Thread.sleep(300)
        await("Bradar")
        await("Zero-Trust")
        await("End-to-end SSH device key")
        check(
            node("Modex Basic") == null &&
                node("Modex Plus") == null &&
                node("Modex Pro") == null &&
                node("Subscription") == null &&
                node("Compare plans") == null,
        ) { "Subscription and plan compare UI should be removed" }
        saveShot("account-clean")
        check(signedInEmail == "bradar@example.com")
        output.putString("result", "PASS: Account tab clean Zero-Trust overview, profile, and SSH device key display")
        finish(-1, output)
    } catch (failure: Throwable) {
        output.putString("result", "FAIL: ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, output)
    }
}
