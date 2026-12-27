package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import org.json.JSONObject

internal data class Goal(
    val threadId: String,
    val objective: String,
    val status: String,
    val tokenBudget: Long?,
    val tokensUsed: Long,
    val timeUsedSeconds: Long,
    val createdAt: Long,
    val updatedAt: Long,
)

private val goalStatuses = setOf("active", "paused", "blocked", "usageLimited", "budgetLimited", "complete")

private fun readGoal(value: JSONObject, expectedThread: String, native: Boolean): Goal {
    fun key(snake: String, camel: String) = if (native) camel else snake
    fun string(snake: String, camel: String): String {
        val name = key(snake, camel)
        require(value.has(name) && !value.isNull(name) && value.opt(name) is String)
        return value.getString(name)
    }
    fun number(snake: String, camel: String): Long {
        val name = key(snake, camel)
        require(value.has(name) && !value.isNull(name))
        return value.get(name).toString().toLongOrNull() ?: throw IllegalArgumentException("Invalid goal number")
    }
    val thread = string("thread_id", "threadId")
    val objective = string("objective", "objective")
    val status = string("status", "status")
    val budgetKey = key("token_budget", "tokenBudget")
    val budget = if (!value.has(budgetKey) || value.isNull(budgetKey)) null
        else value.get(budgetKey).toString().toLongOrNull()?.takeIf { it > 0 }
            ?: throw IllegalArgumentException("Invalid goal budget")
    val tokens = number("tokens_used", "tokensUsed")
    val time = number("time_used_seconds", "timeUsedSeconds")
    val created = number("created_at", "createdAt")
    val updated = number("updated_at", "updatedAt")
    require(thread == expectedThread && validGoalObjective(objective) && status in goalStatuses)
    require(tokens >= 0 && time >= 0 && created >= 0 && updated >= 0)
    return Goal(thread, objective, status, budget, tokens, time, created, updated)
}

internal fun readGoalResult(result: JSONObject, expectedThread: String): Goal? {
    require(result.has("goal"))
    if (result.isNull("goal")) return null
    return readGoal(result.getJSONObject("goal"), expectedThread, native = false)
}

internal fun readNativeGoal(params: JSONObject): Goal {
    val thread = params.optString("threadId")
    require(thread.isNotBlank())
    return readGoal(params.getJSONObject("goal"), thread, native = true)
}

internal fun validGoalObjective(value: String): Boolean =
    value.trim().isNotEmpty() && '\u0000' !in value && value.toByteArray().size <= 32768

internal fun validGoalBudget(value: String): Boolean =
    value.isBlank() || value.trim().toLongOrNull()?.let { it > 0 } == true

internal fun validGoalUpdateBudget(goal: Goal, value: String): Boolean =
    validGoalBudget(value) && (goal.status != "budgetLimited" ||
        value.trim().toLongOrNull()?.let { it > maxOf(goal.tokensUsed, goal.tokenBudget ?: 0L) } == true)

internal fun goalThreadParams(thread: String, workspace: String): JSONObject {
    require(thread.isNotBlank())
    return JSONObject().put("thread_id", thread).apply { if (workspace.isNotBlank()) put("workspace", workspace) }
}

internal fun goalSetParams(
    thread: String,
    workspace: String,
    objective: String = "",
    budget: String = "",
    status: String = "",
): JSONObject = goalThreadParams(thread, workspace).apply {
    require(objective.isNotBlank() || status.isNotBlank())
    if (objective.isNotBlank()) {
        require(validGoalObjective(objective))
        put("objective", objective.trim())
    }
    if (status.isNotBlank()) {
        require(status in setOf("active", "paused"))
        put("status", status)
    }
    require(validGoalBudget(budget))
    if (budget.isNotBlank()) put("token_budget", budget.trim().toLong())
}

private fun goalStatusLabel(
    status: String,
    lang: ResolvedLanguage = ModexI18n.current(),
) = when (status) {
    "active" -> trNow("Active", "Đang chạy", lang)
    "paused" -> trNow("Paused", "Đã tạm dừng", lang)
    "blocked" -> trNow("Blocked", "Bị chặn", lang)
    "usageLimited" -> trNow("Usage limited", "Đạt giới hạn sử dụng", lang)
    "budgetLimited" -> trNow("Budget reached", "Hết hạn mức token", lang)
    "complete" -> trNow("Complete", "Hoàn thành", lang)
    else -> trNow("Unknown", "Không rõ", lang)
}

private fun goalDuration(
    seconds: Long,
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    val hours = seconds / 3600
    val minutes = seconds % 3600 / 60
    val remaining = seconds % 60
    return listOfNotNull(
        trNow("${hours}h", "$hours giờ", lang).takeIf { hours > 0 },
        trNow("${minutes}m", "$minutes phút", lang).takeIf { minutes > 0 },
        trNow("${remaining}s", "$remaining giây", lang).takeIf { remaining > 0 || seconds == 0L },
    ).joinToString(" ")
}

@Composable
internal fun GoalDialog(
    goal: Goal?,
    loading: Boolean,
    working: Boolean,
    uncertain: Boolean,
    error: String,
    connected: Boolean,
    onRefresh: () -> Unit,
    onSet: (String, String, String) -> Unit,
    onClear: () -> Unit,
    onClose: () -> Unit,
) {
    val lang = LocalAppLanguage.current
    var objective by rememberSaveable(goal?.threadId) { mutableStateOf("") }
    var budget by rememberSaveable(goal?.threadId) { mutableStateOf("") }
    var editing by rememberSaveable(goal?.threadId) { mutableStateOf(false) }
    var confirmClear by rememberSaveable(goal?.threadId) { mutableStateOf(false) }
    val palette = LocalModexPalette.current
    val fieldShape = androidx.compose.foundation.shape.RoundedCornerShape(10.dp)
    val fieldColors = modexOutlinedTextFieldColors()
    val canAct = connected && !loading && !working && !uncertain
    if (confirmClear && goal != null) ModexAlertDialog(
        onDismissRequest = { confirmClear = false },
        title = { Text(tr("Clear goal?", "Xóa mục tiêu?")) },
        text = { Text(tr("This removes the goal and stops future continuation. It does not interrupt the current turn.", "Thao tác này sẽ xóa mục tiêu và dừng tự động chạy tiếp. Lượt chạy hiện tại không bị ngắt.")) },
        confirmButton = { TextButton(enabled = canAct, onClick = { confirmClear = false; onClear() }) { Text(tr("Clear", "Xóa"), color = palette.danger) } },
        dismissButton = { TextButton(onClick = { confirmClear = false }) { Text(tr("Cancel", "Hủy"), color = palette.subtext) } },
    )
    ModexAlertDialog(
        onDismissRequest = onClose,
        title = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (working || (loading && goal != null)) {
                    val progressDesc = if (working) tr("Updating goal", "Đang cập nhật mục tiêu") else tr("Refreshing goal", "Đang làm mới mục tiêu")
                    CircularProgressIndicator(
                        Modifier.size(18.dp).semantics { contentDescription = progressDesc },
                        strokeWidth = 2.dp,
                    )
                }
                Text(tr("Goal", "Mục tiêu"))
            }
        },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (error.isNotBlank()) Text(error, color = palette.danger, style = MaterialTheme.typography.bodySmall)
                if (!connected) Text(tr("Reconnect to manage this goal.", "Kết nối lại để quản lý mục tiêu này."), color = palette.subtext)
                if (uncertain) Text(tr("Refresh to confirm the current goal before making another change.", "Hãy làm mới để xác nhận mục tiêu hiện tại trước khi thay đổi tiếp."), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                if (goal == null && loading) {
                    SkeletonCard(
                        lines = listOf(0.88f, 0.60f, 0.44f),
                        showButton = true,
                        contentDesc = tr("Loading goal", "Đang tải mục tiêu"),
                    )
                } else if (goal == null) {
                    Text(tr("No goal is configured for this chat.", "Chưa thiết lập mục tiêu cho cuộc trò chuyện này."), color = palette.subtext)
                    OutlinedTextField(
                        objective, { objective = it }, enabled = canAct, label = { Text(tr("Objective", "Nội dung mục tiêu")) },
                        supportingText = { if (objective.isNotEmpty() && !validGoalObjective(objective)) Text(tr("Enter an objective up to 32 KiB.", "Nhập mục tiêu tối đa 32 KiB.")) },
                        minLines = 2, maxLines = 5, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        budget, { budget = it }, enabled = canAct, label = { Text(tr("Token budget (optional)", "Hạn mức token (tùy chọn)")) }, singleLine = true,
                        supportingText = { if (budget.isNotEmpty() && !validGoalBudget(budget)) Text(tr("Enter a positive whole number.", "Nhập một số nguyên dương.")) },
                        shape = fieldShape, colors = fieldColors,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), modifier = Modifier.fillMaxWidth(),
                    )
                    Button(
                        enabled = canAct && validGoalObjective(objective) && validGoalBudget(budget),
                        onClick = { onSet(objective, budget, "") }, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) { Text(tr("Create goal", "Tạo mục tiêu")) }
                } else {
                    Text(goalStatusLabel(goal.status, lang), style = MaterialTheme.typography.titleSmall, color = if (goal.status == "active") palette.accent else palette.text)
                    if (editing) {
                        OutlinedTextField(
                            objective, { objective = it }, enabled = canAct, label = { Text(tr("Objective", "Nội dung mục tiêu")) },
                            supportingText = { if (!validGoalObjective(objective)) Text(tr("Enter an objective up to 32 KiB.", "Nhập mục tiêu tối đa 32 KiB.")) },
                            minLines = 2, maxLines = 5, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            budget, { budget = it }, enabled = canAct, label = { Text(tr("Token budget (optional)", "Hạn mức token (tùy chọn)")) }, singleLine = true,
                            supportingText = {
                                when {
                                    goal.status == "budgetLimited" && !validGoalUpdateBudget(goal, budget) -> {
                                        val minBudget = java.text.NumberFormat.getIntegerInstance().format(maxOf(goal.tokensUsed, goal.tokenBudget ?: 0L))
                                        Text(tr("Enter a new budget above $minBudget tokens.", "Nhập hạn mức mới lớn hơn $minBudget token."))
                                    }
                                    !validGoalBudget(budget) -> Text(tr("Enter a positive whole number.", "Nhập một số nguyên dương."))
                                    budget.isBlank() && goal.tokenBudget != null -> Text(tr("Leave blank to keep the current budget.", "Để trống để giữ nguyên hạn mức hiện tại."))
                                }
                            },
                            shape = fieldShape, colors = fieldColors,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), modifier = Modifier.fillMaxWidth(),
                        )
                        Button(
                            enabled = canAct && validGoalObjective(objective) && validGoalUpdateBudget(goal, budget),
                            onClick = {
                                onSet(objective, budget, if (goal.status == "budgetLimited") "active" else "")
                                editing = false
                            },
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) { Text(if (goal.status == "budgetLimited") tr("Update & resume", "Cập nhật & tiếp tục") else tr("Save changes", "Lưu thay đổi")) }
                        TextButton(onClick = { editing = false }, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Cancel edit", "Hủy chỉnh sửa")) }
                    } else Text(goal.objective)
                    HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                    val format = java.text.NumberFormat.getIntegerInstance()
                    val usedText = format.format(goal.tokensUsed)
                    Text(
                        if (goal.tokenBudget == null) tr("$usedText tokens used", "Đã dùng $usedText token")
                        else tr("$usedText / ${format.format(goal.tokenBudget)} tokens", "$usedText / ${format.format(goal.tokenBudget)} token"),
                    )
                    Text(goalDuration(goal.timeUsedSeconds, lang), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                    Text(
                        tr(
                            "Active goals may continue when reopening this chat; Pause stops future continuation, Stop interrupts the current turn.",
                            "Mục tiêu đang chạy có thể tự chạy tiếp khi mở lại cuộc trò chuyện này; Tạm dừng sẽ ngừng chạy tiếp về sau, Dừng sẽ ngắt lượt chạy hiện tại.",
                        ),
                        color = palette.subtext, style = MaterialTheme.typography.bodySmall,
                    )
                    if (!editing) Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (goal.status == "active") OutlinedButton(
                            enabled = canAct, onClick = { onSet("", "", "paused") }, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) { Text(tr("Pause", "Tạm dừng")) }
                        else if (goal.status in setOf("paused", "blocked", "usageLimited")) Button(
                            enabled = canAct, onClick = { onSet("", "", "active") }, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) { Text(tr("Resume", "Tiếp tục")) }
                        OutlinedButton(
                            enabled = canAct, onClick = {
                                objective = goal.objective
                                budget = goal.tokenBudget?.toString().orEmpty()
                                editing = true
                            }, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) { Text(if (goal.status == "budgetLimited") tr("Increase budget", "Tăng hạn mức") else tr("Edit goal", "Sửa mục tiêu")) }
                        OutlinedButton(
                            enabled = canAct, onClick = { confirmClear = true }, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) { Text(tr("Clear goal", "Xóa mục tiêu"), color = if (canAct) palette.danger else palette.subtext) }
                    }
                }
                TextButton(enabled = connected && !loading && !working, onClick = onRefresh, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Refresh", "Làm mới")) }
            }
        },
        confirmButton = { TextButton(onClick = onClose) { Text(tr("Close", "Đóng")) } },
    )
}
