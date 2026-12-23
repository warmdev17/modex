package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.io.File
import org.json.JSONObject

/** Real option reducer and Compose rendering checks with synthetic session data. */
internal fun Instrumentation.antigravityModeSmoke() {
    val output = Bundle()
    val app = targetContext.applicationContext as ModexApplication
    val previous = app.session
    val storage = "antigravity-mode-fixture"
    val vm = ModexViewModel(app, storage)
    try {
        fun field(name: String) = ModexViewModel::class.java.getDeclaredField(name).apply { isAccessible = true }
        @Suppress("UNCHECKED_CAST")
        fun <T> state(name: String, value: T) { (field(name + "\$delegate").get(vm) as MutableState<T>).value = value }
        val apply = ModexViewModel::class.java.getDeclaredMethod("apply", JSONObject::class.java).apply { isAccessible = true }
        @Suppress("UNCHECKED_CAST")
        val pending = field("pending").get(vm) as MutableMap<Long, Pair<String, String>>
        fun id(method: String) = pending.entries.last { it.value.first == method }.key
        fun sendBlocked() {
            vm.send("Keep this draft", "")
            check(pending.values.none { it.first == "turn/start" }) { "Unconfirmed mode admitted a prompt" }
        }
        fun snapshot(thread: String, current: String, recovery: Boolean) = """{
            "thread_id":"$thread","mode_restore_required":$recovery,"options":[
                {"id":"mode","name":"Mode","currentValue":"$current","options":[
                    {"value":"default","name":"Default","description":"Ask before applying changes"},
                    {"value":"plan","name":"Plan","description":"Plan before editing"},
                    {"value":"runtime-extra","name":"Runtime extra","description":"Runtime-defined choice"}]},
                {"id":"model","name":"Model","currentValue":"fixture","options":[
                    {"value":"fixture","name":"Fixture"},{"value":"alternate","name":"Alternate"}]}
            ]} """
        fun reply(request: Long, result: String, failed: Boolean = false) {
            apply.invoke(vm, JSONObject().put("id", request).put(if (failed) "error" else "result", JSONObject(result)))
        }
        fun event(thread: String, current: String, recovery: Boolean) {
            apply.invoke(vm, JSONObject().put("event", "thread/options/updated").put("params", JSONObject(snapshot(thread, current, recovery))))
        }
        val host = BackendCapabilities.fromReady(JSONObject("""{
            "backend":"codex","capabilities":["antigravity_session_options","antigravity_session_modes","antigravity_attachments"]
        }"""))
        val thread = "agy:mode"
        runOnMainSync {
            field("config").set(vm, null)
            state("connected", true)
            state("backendCapabilities", host)
            state("threadAgents", mapOf(thread to ANTIGRAVITY_AGENT))
            state("selectedWorkspace", "/fixture")
            (field("sessions").get(vm) as SessionState).open(thread)
            field("ownedThread").set(vm, thread)
            vm.promptDrafts.update(thread, PromptDraft("Keep this draft"))
            vm.attachments.addRemote(thread, RemoteFile("note.txt", "/fixture/note.txt", directory = false, size = 1))

            vm.refreshAntigravityOptions()
            reply(id("threads/options"), snapshot(thread, "default", recovery = true))
            check(vm.agyModeRestoreRequired && vm.agyOptions.single { it.id == "mode" }.current == "default")
            sendBlocked()
            check(vm.promptDrafts[thread]?.text == "Keep this draft" && vm.attachments.drafts[thread]?.single()?.name == "note.txt")

            vm.setAntigravityOption("mode", "default")
            val recoverySet = id("threads/options/set")
            check(vm.agyOptionsUncertain && vm.agyOptions.single { it.id == "mode" }.current == "default")
            event(thread, "plan", recovery = true)
            check(vm.agyModeRestoreRequired && vm.agyOptionsUncertain && vm.agyOptions.single { it.id == "mode" }.current == "default") {
                "Pre-save event appeared as the confirmed mode"
            }
            event(thread, "default", recovery = false)
            event(thread, "runtime-extra", recovery = false)
            check(!vm.agyModeRestoreRequired && vm.agyOptionsUncertain) { "Uncorrelated live event cleared mutation uncertainty" }
            sendBlocked()
            reply(recoverySet, snapshot(thread, "default", recovery = false))
            check(vm.agyOptions.single { it.id == "mode" }.current == "runtime-extra" && !vm.agyOptionsUncertain) {
                "Valid but stale ACK replaced a newer live event"
            }

            vm.refreshAntigravityOptions()
            val staleRead = id("threads/options")
            event(thread, "plan", recovery = false)
            reply(staleRead, snapshot(thread, "default", recovery = false))
            check(vm.agyOptions.single { it.id == "mode" }.current == "plan") { "Stale GET replaced live catalog state" }
            event("agy:other", "default", recovery = true)
            check(vm.agyOptions.single { it.id == "mode" }.current == "plan" && !vm.agyModeRestoreRequired) { "Foreign event changed selected chat" }

            vm.setAntigravityOption("model", "alternate")
            reply(id("threads/options/set"), "{\"message\":\"request_rejected\"}", failed = true)
            event(thread, "plan", recovery = true)
            vm.setAntigravityOption("mode", "plan")
            check(vm.agyModeRestoreRequired && vm.agyOptionsUncertain && pending.values.none { it.first == "threads/options/set" }) {
                "Mode recovery bypassed an uncertain model change"
            }
            vm.refreshAntigravityOptions()
            reply(id("threads/options"), snapshot(thread, "plan", recovery = true))
            vm.setAntigravityOption("mode", "plan")
            reply(id("threads/options/set"), snapshot(thread, "plan", recovery = false))
            check(!vm.agyModeRestoreRequired && !vm.agyOptionsUncertain)

            vm.setAntigravityOption("mode", "runtime-extra")
            val uncertainSet = id("threads/options/set")
            check(vm.agyOptions.single { it.id == "mode" }.current == "plan") { "Selection updated before ACK" }
            reply(uncertainSet, "{\"message\":\"request_rejected\"}", failed = true)
            event(thread, "default", recovery = false)
            check(vm.agyOptionsUncertain) { "Live event cleared failed mutation uncertainty" }
            sendBlocked()
            check(vm.promptDrafts[thread]?.text == "Keep this draft" && vm.attachments.drafts[thread]?.single()?.name == "note.txt")
            vm.refreshAntigravityOptions()
            reply(id("threads/options"), snapshot(thread, "default", recovery = true))
            check(!vm.agyOptionsUncertain && vm.agyModeRestoreRequired)

            vm.setAntigravityOption("mode", "default")
            val oldSet = id("threads/options/set")
            val nextThread = "agy:switched"
            vm.select(nextThread)
            reply(id("threads/resume"), """{"thread":{"id":"$nextThread","agent":"antigravity","cwd":"/fixture"}}""")
            check(vm.selected == nextThread && vm.agyOptions.isEmpty() && !vm.agyModeRestoreRequired)
            reply(oldSet, snapshot(thread, "default", recovery = false))
            reply(id("threads/options"), snapshot(nextThread, "default", recovery = false))
            reply(id("threads/read"), """{"messages":[],"history_revision":"fixture"}""")
            check(vm.agyOptions.single { it.id == "mode" }.current == "default" && !vm.agyOptionsUncertain)
            vm.setAntigravityOption("mode", "plan")
            val late = id("threads/options/set")
            vm.disconnect()
            reply(late, snapshot(nextThread, "plan", recovery = false))
            check(vm.selected.isBlank() && vm.agyOptions.isEmpty() && !vm.agyModeRestoreRequired) { "Late ACK restored disconnected mode" }
        }
        antigravityModePresentationChecks(host)
        output.putString("result", "PASS: AGY mode picker, compact layout, ACK, recovery, isolation and draft retention")
        finish(-1, output)
    } catch (failure: Throwable) {
        output.putString("result", "FAIL: AGY mode: ${failure.message}")
        finish(0, output)
    } finally {
        runOnMainSync {
            @Suppress("UNCHECKED_CAST")
            ((ModexViewModel::class.java.getDeclaredField("connected\$delegate").apply { isAccessible = true }.get(vm)) as MutableState<Boolean>).value = false
            vm.forget()
            app.sessions.remove(storage)
            app.session = previous
        }
    }
}

private fun Instrumentation.antigravityModePresentationChecks(host: BackendCapabilities) {
    val activity = startActivitySync(Intent(targetContext, MainActivity::class.java)
        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
    val requests = mutableListOf<Pair<String, String>>()
    var refreshes = 0
    var capabilities by mutableStateOf(host.copy(planMode = true))
    var agent by mutableStateOf(ANTIGRAVITY_AGENT)
    var mode by mutableStateOf(AntigravityOption(
        "mode", "default",
        linkedMapOf("default" to "Default", "plan" to "Plan", "custom" to "Native custom"),
        mapOf("plan" to "Plan before editing", "custom" to "Runtime-defined choice"),
    ))
    var changing by mutableStateOf(false)
    var recovery by mutableStateOf(false)
    var failure by mutableStateOf("")
    var codexMode by mutableStateOf("default")
    val chat = "agy:fixture"
    val invocation = AgentActivity("completed", listOf(AgentTarget("agy-call:one", "Reviewer", "invocationCompleted")))
    try {
        runOnMainSync {
            activity.setContent { ModexTheme { Surface {
                ChatWorkspace(
                    host = "Mode fixture", connected = true, connecting = false, selected = chat,
                    threads = listOf(chat), titles = emptyMap(),
                    messages = listOf(
                        ChatEntry(id = "prompt", role = "You", text = "Fixture prompt", status = "completed", durationMs = 12_000),
                        ChatEntry(id = "invocation", role = "agent_activity", agentActivity = invocation),
                    ),
                    busy = false, historyLoading = false, hasMore = false, error = "",
                    sessionModel = "", decisions = emptyList(), answeringDecisionIds = emptySet(),
                    onSelect = {}, onRefresh = {}, onMore = {}, onCreate = { _, _, _ -> },
                    onSend = { _, _, _, _ -> error("Fixture must not send prompts") },
                    onAnswer = { _, _ -> }, onConnection = {}, onDisconnect = {},
                    sessionAgent = agent, backendCapabilities = capabilities,
                    sessionCapabilities = runtimeCapabilities(capabilities, emptyList(), agent),
                    agyOptions = listOf(mode), agyOptionsLoading = changing, agyModeChanging = changing,
                    agyModeRestoreRequired = recovery, agyOptionsUncertain = changing || failure.isNotBlank(),
                    agyOptionsError = failure,
                    onSetAgyOption = { id, value -> requests += id to value; changing = true },
                    onRefreshAgyOptions = { refreshes++; failure = ""; recovery = true },
                    sessionStatus = SessionStatus(mode = codexMode),
                    onSessionMode = { codexMode = it },
                    attachments = listOf(Attachment("/fixture/note.txt", "note.txt", "file", 1)),
                )
            } } }
        }

        fun node(label: String): AccessibilityNodeInfo? {
            fun walk(info: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (info == null) return null
                if (info.isVisibleToUser &&
                    (info.text?.split(',', '\n')?.any { it.trim() == label } == true ||
                        info.text?.toString() == label || info.contentDescription?.toString() == label)) return info
                for (index in 0 until info.childCount) walk(info.getChild(index))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return walk(uiAutomation.rootInActiveWindow)
        }
        fun await(label: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 6500
            while (SystemClock.elapsedRealtime() < deadline) {
                node(label)?.let { return it }
                SystemClock.sleep(100)
            }
            error("Missing $label")
        }
        fun button(label: String): AccessibilityNodeInfo {
            var target = await(label)
            while (!target.isClickable && target.isEnabled) target = target.parent ?: break
            return target
        }
        fun tap(label: String, step: String = label) {
            val deadline = SystemClock.elapsedRealtime() + 6500
            do {
                val target = button(label)
                if (target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
                    waitForIdleSync()
                    return
                }
                SystemClock.sleep(100)
            } while (SystemClock.elapsedRealtime() < deadline)
            val target = button(label)
            error("Cannot click $label during $step (class=${target.className}, enabled=${target.isEnabled}, state=${target.stateDescription})")
        }
        fun bounds(target: AccessibilityNodeInfo) = Rect().also(target::getBoundsInScreen)
        fun send() = button("Send message")
        fun captureScreen(screenshot: String? = null, verify: (Bitmap) -> Unit = {}) {
            waitForIdleSync()
            val image = uiAutomation.takeScreenshot() ?: error("No screenshot")
            try {
                verify(image)
                screenshot?.let { File(targetContext.filesDir, it).outputStream().use { stream ->
                    image.compress(Bitmap.CompressFormat.PNG, 100, stream)
                } }
            } finally { image.recycle() }
        }
        fun sendColor(expected: Int, screenshot: String? = null) {
            val rect = bounds(send())
            captureScreen(screenshot) { image ->
                val actual = image.getPixel(rect.left + rect.width() / 8, rect.centerY()) and 0xffffff
                check(actual == expected) { "Unexpected Send accent ${actual.toString(16)}" }
            }
        }

        // Idle Default mode hides the collapsed status strip; expand the composer to access the mode pill.
        check(node("Default") == null) { "Idle Default mode should not render a floating status block above composer" }
        await("Worked · 12s")
        tap("Message Codex", "expand composer to show mode pill")
        val modeRect = bounds(button("Default"))
        val composerRect = bounds(await("Message input container"))
        check(
            modeRect.top >= composerRect.top && modeRect.bottom <= composerRect.bottom &&
                modeRect.height() >= (48 * activity.resources.displayMetrics.density).toInt() - 1,
        ) { "Expected execution mode pill inside expanded composer with 48 dp touch target: mode=$modeRect composer=$composerRect" }
        sendColor(0x89b4fa)
        tap("Default", "open mode picker")
        await("Execution mode")
        await("Plan before editing")
        await("Native custom")
        await("Runtime-defined choice")
        check(node("Submit") == null)
        captureScreen("antigravity-mode-picker.png")
        tap("Plan")
        check(!send().isEnabled && node("Plan") == null)
        val pending = button("Default")
        check(!pending.isEnabled && pending.stateDescription?.toString() == "Changing mode")
        runOnMainSync {
            check(requests == listOf("mode" to "plan"))
            changing = false
            failure = "Settings change unconfirmed. Refresh before sending."
        }

        tap("Default", "open mode picker after rejected change")
        await("Settings change unconfirmed. Refresh before sending.")
        check(!button("Plan").isEnabled)
        tap("Refresh")
        await("Choose an execution mode to resume sending. You can choose the current mode.")
        val currentChoice = button("Default")
        check(currentChoice.isEnabled && currentChoice.actionList.any { it.id == AccessibilityNodeInfo.ACTION_CLICK }) {
            "Current execution mode must offer an accessibility click during recovery"
        }
        tap("Default", "recover with the current mode")
        check(!send().isEnabled)
        runOnMainSync {
            check(refreshes == 1 && requests == listOf("mode" to "plan", "mode" to "default"))
            changing = false
            recovery = false
        }
        tap("Default", "reopen mode picker after recovery")
        tap("Plan")
        runOnMainSync {
            check(requests.last() == ("mode" to "plan"))
            mode = mode.copy(current = "plan")
            changing = false
        }
        await("Plan")
        check(send().isEnabled)
        sendColor(0xf5c2e7, "antigravity-mode-plan.png")

        runOnMainSync { capabilities = capabilities.copy(sessionModes = false, legacyHostCapabilities = capabilities.legacyHostCapabilities - "antigravity_session_modes") }
        val fallbackDeadline = SystemClock.elapsedRealtime() + 6500
        while (node("Plan") != null && SystemClock.elapsedRealtime() < fallbackDeadline) SystemClock.sleep(100)
        check(node("Plan") == null && node("Default") == null && node("Execution mode") == null)
        sendColor(0x89b4fa)
        runOnMainSync { agent = CODEX_AGENT }
        tap("Default", "toggle Codex Plan")
        await("Plan")
        check(node("Execution mode") == null)
        sendColor(0xf5c2e7)
    } finally { runOnMainSync { activity.finish() } }
}
