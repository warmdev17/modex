package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.MutableState
import org.json.JSONObject
import java.io.File

internal fun Instrumentation.sharedAgentChatsSmoke() {
    val result = Bundle()
    try {
        nativeDiscoveryWarningReducerCheck()
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        var selectedScope = "" to ""
        var created = emptyList<String>()
        val ids = listOf("codex-fixture", "oc:fixture", "agy:fixture")
        val agents = listOf("codex", "opencode", "antigravity")
        val names = listOf("Codex", "OpenCode", "Antigravity")
        val workspace = "/fixture/modex"
        runOnMainSync {
            activity.setContent { ModexTheme { Surface {
                ChatWorkspace(
                    host = "fixture", connected = true, connecting = false, selected = "",
                    threads = ids, titles = ids.zip(names.map { "$it fixture chat" }).toMap(),
                    messages = emptyList(), busy = false, historyLoading = false, hasMore = false,
                    error = "", sessionSettings = "", sessionModel = "", decisions = emptyList(),
                    answeringDecisionIds = emptySet(), onSelect = {}, onRefresh = {}, onMore = {},
                    onCreate = { _, _, _ -> error("Agent selection lost") }, onSend = { _, _, _, _ -> false },
                    onAnswer = { _, _ -> }, onConnection = {}, onDisconnect = {},
                    hostModel = "local-fixture/fixture",
                    chatAgents = agents.zip(names).map { (id, name) -> ChatAgent(id, name, true) },
                    threadAgents = ids.zip(agents).toMap(),
                    threadWorkspaces = ids.associateWith { workspace },
                    projectMembership = ids.associateWith { "shared-project" },
                    registeredProjects = listOf(RemoteProject("shared-project", "Shared fixture", listOf(workspace))),
                    backendCapabilities = BackendCapabilities.LegacyCodex.copy(agentDiscovery = true, runtimeRouting = true),
                    newChatModels = listOf(ModelOption("local-fixture/fixture", "Fixture model", "", emptyList())),
                    newChatModelCatalogStatus = "",
                    onNewChatScope = { agent, path -> selectedScope = agent to path },
                    onCreateWithAgent = { agent, model, _, _, path, project -> created = listOf(agent, model, path, project) },
                )
            } } }
        }
        fun find(label: String): List<AccessibilityNodeInfo> {
            fun walk(node: AccessibilityNodeInfo?): List<AccessibilityNodeInfo> {
                if (node == null) return emptyList()
                val match = node.text?.toString() == label || node.contentDescription?.toString() == label
                return (if (match) listOf(node) else emptyList()) + (0 until node.childCount).flatMap { walk(node.getChild(it)) }
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return walk(uiAutomation.rootInActiveWindow)
        }
        fun await(label: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 5500
            while (SystemClock.elapsedRealtime() < deadline) {
                find(label).firstOrNull()?.let { return it }
                SystemClock.sleep(80)
            }
            error("Missing $label")
        }
        fun click(label: String) {
            var node: AccessibilityNodeInfo? = await(label)
            while (node != null && !node.isClickable) node = node.parent
            check(node?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true) { "Cannot click $label" }
            waitForIdleSync()
            SystemClock.sleep(280)
        }
        fun clickChip(label: String) {
            val matches = find(label)
            var node: AccessibilityNodeInfo? = matches.maxByOrNull { Rect().also(it::getBoundsInScreen).top } ?: await(label)
            while (node != null && !node.isClickable) node = node.parent
            check(node?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true) { "Cannot click chip $label" }
            waitForIdleSync()
            SystemClock.sleep(280)
        }
        click("Open sessions")
        await("Expand project Shared fixture")
        for (agent in names) {
            check(find("$agent fixture chat").isEmpty()) { "Project should default collapsed before expanding ($agent)" }
        }
        click("Expand project Shared fixture")
        for (agent in names) {
            await("$agent fixture chat")
            check(find("$agent fixture chat").size == 1) { "Duplicate $agent chat" }
        }
        click("Collapse project Shared fixture")
        await("Expand project Shared fixture")
        check(find("Codex fixture chat").isEmpty()) { "Project did not collapse" }
        check(find("All").isEmpty()) { "Top agent filter bar should be removed" }
        click("Filter sessions")
        await("All")
        uiAutomation.takeScreenshot()?.let { image ->
            File(targetContext.filesDir, "sidebar-clean-no-top-filter.png").outputStream().use {
                image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            image.recycle()
        }
        clickChip("OpenCode")
        await("OpenCode fixture chat")
        check(find("Codex fixture chat").isEmpty() && find("Antigravity fixture chat").isEmpty())
        clickChip("All")
        await("Expand project Shared fixture")
        check(find("Codex fixture chat").isEmpty()) { "Temporary filter expansion should not mutate saved collapsed state" }
        click("Expand project Shared fixture")
        await("Codex fixture chat")
        click("New chat in Shared fixture")
        click("OpenCode")
        runOnMainSync { check(selectedScope == ("opencode" to workspace)) }
        click("Create chat")
        runOnMainSync { check(created == listOf("opencode", "local-fixture/fixture", workspace, "shared-project")) }
        result.putString("result", "PASS: shared project rows, agent filter and scoped OpenCode chat creation")
        finish(-1, result)
    } catch (failure: Throwable) {
        result.putString("result", "FAIL: ${failure.message}")
        finish(0, result)
    }
}

private fun Instrumentation.nativeDiscoveryWarningReducerCheck() {
    val app = targetContext.applicationContext as ModexApplication
    val vm = ModexViewModel(app, "discovery-warning-fixture")
    fun field(name: String) = ModexViewModel::class.java.getDeclaredField(name).apply { isAccessible = true }
    runOnMainSync {
        @Suppress("UNCHECKED_CAST")
        fun <T> state(name: String, value: T) { (field(name + "\$delegate").get(vm) as MutableState<T>).value = value }
        try {
            field("config").set(vm, null)
            state("connected", true)
            state("backendCapabilities", BackendCapabilities.LegacyCodex.copy(runtimeRouting = true))
            vm.refreshThreads()
            @Suppress("UNCHECKED_CAST")
            val pending = field("pending").get(vm) as MutableMap<Long, Pair<String, String>>
            val apply = ModexViewModel::class.java.getDeclaredMethod("apply", JSONObject::class.java).apply { isAccessible = true }
            val request = pending.entries.first { it.value == ("threads/list" to ANTIGRAVITY_AGENT) }.key
            val saved = "agy:saved-discovery"
            val response = JSONObject().put("id", request).put("result", JSONObject("""{
                "data":[{"id":"$saved","agent":"antigravity","cwd":"/fixture","name":"Saved AGY chat"}],
                "next_cursor":null,"discovery_warning":"antigravity_unavailable"
            }"""))
            apply.invoke(vm, response)
            check(saved in vm.threads && vm.titles[saved] == "Saved AGY chat") { "Discovery warning discarded saved rows" }
            check(vm.threadListStatus == threadDiscoveryWarning(response.getJSONObject("result"))) { "Discovery warning was hidden" }

            // Complete Codex page so both Codex and AGY exist, then verify resume does not jump order
            // and reconnect (invalidateSessionRequests) does not drop AGY rows when Codex replies first.
            val codexReq = pending.entries.first { it.value == ("threads/list" to CODEX_AGENT) }.key
            apply.invoke(vm, JSONObject().put("id", codexReq).put("result", JSONObject("""{
                "data":[{"id":"c1","agent":"codex","cwd":"/fixture","name":"First"},{"id":"c2","agent":"codex","cwd":"/fixture","name":"Second"}],
                "next_cursor":null
            }""")))
            val openCodeReq = pending.entries.first { it.value == ("threads/list" to OPENCODE_AGENT) }.key
            apply.invoke(vm, JSONObject().put("id", openCodeReq).put("result", JSONObject("""{"data":[],"next_cursor":null}""")))
            check(vm.threads == listOf("c1", "c2", saved)) { "Unexpected initial order: ${vm.threads}" }

            vm.select("c2")
            val resumeReq = pending.entries.first { it.value == ("threads/resume" to "c2") }.key
            apply.invoke(vm, JSONObject().put("id", resumeReq).put("result", JSONObject("""{
                "thread":{"id":"c2","agent":"codex","cwd":"/fixture"}
            }""")))
            check(vm.threads == listOf("c1", "c2", saved)) { "Resuming c2 jumped it to the front: ${vm.threads}" }

            val invalidate = ModexViewModel::class.java.getDeclaredMethod("invalidateSessionRequests").apply { isAccessible = true }
            invalidate.invoke(vm)
            vm.refreshThreads()
            val codexReq2 = pending.entries.last { it.value == ("threads/list" to CODEX_AGENT) }.key
            apply.invoke(vm, JSONObject().put("id", codexReq2).put("result", JSONObject("""{
                "data":[{"id":"c1","agent":"codex","cwd":"/fixture","name":"First"},{"id":"c2","agent":"codex","cwd":"/fixture","name":"Second"}],
                "next_cursor":null
            }""")))
            check(saved in vm.threads) { "Codex reply after reconnect erased AGY session: ${vm.threads}" }
        } finally {
            state("connected", false)
            vm.forget()
        }
    }
}
