package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.os.Bundle
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Surface
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import org.json.JSONObject

internal fun Instrumentation.antigravityQuestionSmoke() {
    val report = Bundle()
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        val nativeForm = JSONObject("""{
            "decision_id":"agy-form","method":"item/tool/requestUserInput","context":{
                "availableDecisions":["cancel"],
                "questions":[
                    {"id":"color","question":"Color?","allowOther":false,
                        "options":[{"label":"Amber","value":"1"}]},
                    {"id":"fabric","question":"Fabric?","otherId":"fabric_other",
                        "options":[{"label":"Linen","value":"2"}]}
                ]
            }
        }""")
        val cancelForm = JSONObject(nativeForm.toString()).put("decision_id", "agy-cancel").apply {
            getJSONObject("context").getJSONArray("questions").remove(1)
        }
        val legacyForm = JSONObject("""{
            "decision_id":"legacy","method":"item/tool/requestUserInput","context":{"questions":[
                {"id":"style","question":"Style?","options":[{"label":"Classic"}]}
            ]}
        }""")
        val nativeTextForm = JSONObject("""{
            "decision_id":"agy-text","method":"item/tool/requestUserInput","context":{
                "availableDecisions":["cancel"],"questions":[{"id":"detail","question":"Details?"}]
            }
        }""")
        val malformedForm = JSONObject(cancelForm.toString()).put("decision_id", "agy-malformed").apply {
            getJSONObject("context").getJSONArray("questions").getJSONObject(0)
                .getJSONArray("options").put(JSONObject.NULL)
        }
        var decision by mutableStateOf(nativeForm)
        var responding by mutableStateOf(false)
        var connected by mutableStateOf(false)
        val results = mutableListOf<JSONObject>()
        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface {
                        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(12.dp)) {
                            InlineDecisionCard(decision, responding, connected) {
                                results += it
                                responding = true
                            }
                        }
                    }
                }
            }
        }

        fun nodes(start: AccessibilityNodeInfo?): List<AccessibilityNodeInfo> =
            if (start == null) emptyList() else listOf(start) + (0 until start.childCount).flatMap { nodes(start.getChild(it)) }
        fun await(description: String, find: (List<AccessibilityNodeInfo>) -> AccessibilityNodeInfo?): AccessibilityNodeInfo {
            repeat(50) {
                uiAutomation.serviceInfo = uiAutomation.serviceInfo
                find(nodes(uiAutomation.rootInActiveWindow))?.let { return it }
                Thread.sleep(100)
            }
            val state = nodes(uiAutomation.rootInActiveWindow).filter {
                it.text?.toString() in listOf("Amber", "Other", "Submit answer") || it.isCheckable || it.isSelected
            }.joinToString { "${it.text}:${it.className}:enabled=${it.isEnabled}:selected=${it.isSelected}:checked=${it.isChecked}:clickable=${it.isClickable}" }
            error("Timed out waiting for $description ($state)")
        }
        fun findControl(tree: List<AccessibilityNodeInfo>, label: String, enabled: Boolean): AccessibilityNodeInfo? {
            val text = tree.firstOrNull { it.text?.toString() == label } ?: return null
            return generateSequence(text) { it.parent }.firstOrNull {
                it.isClickable || it.isSelected || it.isCheckable || it.className == "android.widget.Button" || it.className == "android.widget.RadioButton"
            }?.takeIf { it.isEnabled == enabled }
        }
        fun control(label: String, enabled: Boolean) = await("$label enabled=$enabled") {
            findControl(it, label, enabled)
        }
        fun selected(label: String, enabled: Boolean) = await("$label selected") {
            findControl(it, label, enabled)?.takeIf { node -> node.isSelected || node.isChecked }
        }
        fun click(label: String) {
            check(control(label, enabled = true).performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
                "Cannot click $label"
            }
            waitForIdleSync()
        }
        fun editor(enabled: Boolean) = await("Answer editor enabled=$enabled") { tree ->
            tree.firstOrNull { it.className == "android.widget.EditText" && it.isEnabled == enabled }
        }
        fun enterAnswer(value: String) {
            val input = Bundle().apply {
                putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, value)
            }
            check(editor(enabled = true).performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, input))
            waitForIdleSync()
        }

        control("Amber", enabled = false)
        control("Cancel", enabled = false)
        runOnMainSync { connected = true }
        control("Submit answer", enabled = false)
        click("Amber")
        selected("Amber", enabled = true)
        control("Submit answer", enabled = false)
        click("Other")
        selected("Other", enabled = true)
        control("Submit answer", enabled = false)
        enterAnswer("Linen")
        click("Submit answer")

        selected("Amber", enabled = false)
        selected("Other", enabled = false)
        editor(enabled = false)
        control("Sending…", enabled = false).performAction(AccessibilityNodeInfo.ACTION_CLICK)
        control("Cancel", enabled = false).performAction(AccessibilityNodeInfo.ACTION_CLICK)
        waitForIdleSync()
        runOnMainSync {
            val result = results.single()
            val answers = result.getJSONObject("answers")
            check(result.length() == 1 && answers.length() == 2)
            check(answers.getJSONObject("color").getJSONArray("answers").getString(0) == "1")
            check(answers.getJSONObject("fabric_other").getJSONArray("answers").getString(0) == "Linen")
            decision = cancelForm
            responding = false
        }

        control("Submit answer", enabled = false)
        check(nodes(uiAutomation.rootInActiveWindow).none { it.text?.toString() == "Other" }) {
            "Fixed choices offered Other"
        }
        click("Cancel")
        control("Cancel", enabled = false).performAction(AccessibilityNodeInfo.ACTION_CLICK)
        waitForIdleSync()
        runOnMainSync {
            check(results.size == 2) { "Pending cancellation accepted another action" }
            val result = results.last()
            check(result.length() == 1 && result.getString("decision") == "cancel")
            decision = legacyForm
            responding = false
        }

        control("Other", enabled = true)
        check(nodes(uiAutomation.rootInActiveWindow).none { it.text?.toString() == "Cancel" }) {
            "Legacy question offered Cancel"
        }
        click("Classic")
        click("Submit answer")

        runOnMainSync {
            val answers = results[2].getJSONObject("answers")
            check(answers.getJSONObject("style").getJSONArray("answers").getString(0) == "Classic")
            decision = nativeTextForm
            responding = false
        }
        enterAnswer("line\u0000end")
        await("NUL explanation") { tree -> tree.firstOrNull { it.text?.toString() == "Remove the NUL character from your answer." } }
        control("Submit answer", enabled = false)
        enterAnswer("line end")
        control("Submit answer", enabled = true)

        runOnMainSync { decision = malformedForm }
        await("malformed form notice") { tree ->
            tree.firstOrNull { it.text?.toString() == "This question form could not be displayed." }
        }
        check(nodes(uiAutomation.rootInActiveWindow).none { it.text?.toString() in listOf("Amber", "Submit answer") }) {
            "Malformed form exposed answer controls"
        }
        click("Cancel")
        runOnMainSync {
            check(results.size == 4 && results.last().getString("decision") == "cancel") {
                "Malformed form did not send explicit Cancel"
            }
        }
        report.putString("result", "PASS: native values, Other key, checked and pending controls, draft validation, malformed form and explicit Cancel")
        finish(-1, report)
    } catch (error: Throwable) {
        report.putString("result", "FAIL: Antigravity questions: ${error.message} at ${error.stackTrace.firstOrNull()}")
        finish(0, report)
    }
}
