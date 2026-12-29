package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.mapSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import org.json.JSONArray
import org.json.JSONObject

internal fun parseApprovalChanges(context: JSONObject): List<TurnFileDiff> {
    val changes = context.optJSONArray("changes") ?: return emptyList()
    return (0 until minOf(changes.length(), 16)).mapNotNull { index ->
        val item = changes.optJSONObject(index) ?: return@mapNotNull null
        val path = item.optCleanString("path")
        val rawDiff = item.optCleanString("diff", trim = false)
        if (path.isBlank() || rawDiff.isBlank()) return@mapNotNull null
        val (added, removed, rows) = parseUnifiedDiffRows(rawDiff)
        if (rows.none { it.kind == DiffRowKind.ADD || it.kind == DiffRowKind.DEL || (it.kind == DiffRowKind.CONTEXT && it.text.isNotBlank()) }) return@mapNotNull null
        val cleanName = path.substringAfterLast('/').substringAfterLast('\\').ifBlank { path }
        TurnFileDiff(path, cleanName, added, removed, rawDiff, rows.take(120))
    }
}

private val StringMapStateSaver = mapSaver<Map<String, String>>(
    save = { it },
    restore = { restored ->
        buildMap {
            restored.forEach { (k, v) -> if (v is String) put(k, v) }
        }
    },
)

private val IntMapStateSaver = mapSaver<Map<String, Int>>(
    save = { it },
    restore = { restored ->
        buildMap {
            restored.forEach { (k, v) -> if (v is Int) put(k, v) }
        }
    },
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun InlineDecisionCard(decision: JSONObject, responding: Boolean, enabled: Boolean, respond: (JSONObject) -> Unit) {
    val fileMode = decision.optString("method") == "item/fileChange/requestApproval"
    val questionMode = decision.optString("method") == "item/tool/requestUserInput"
    val context = decision.optJSONObject("context") ?: JSONObject()
    val queuedQuestion = decision.optString("decision_id").startsWith("queued:")
    val identity = decision.toString()
    var answers by rememberSaveable(identity, stateSaver = StringMapStateSaver) {
        mutableStateOf<Map<String, String>>(emptyMap())
    }
    var selections by rememberSaveable(identity, stateSaver = IntMapStateSaver) {
        mutableStateOf<Map<String, Int>>(emptyMap())
    }
    fun select(id: String, index: Int) { selections = selections + (id to index) }
    fun answer(id: String, value: String) { answers = answers + (id to value) }
    val offered = context.optJSONArray("availableDecisions")
    fun offered(choice: String): Boolean = offered?.offersDecision(choice) ?: true

    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val cardDesc = if (questionMode) tr("Agent input request", "Yêu cầu nhập từ tác nhân") else tr("Pending approval", "Đang chờ duyệt")
    val lang = LocalAppLanguage.current
    ModexGlassCard(
        shape = MaterialTheme.shapes.medium,
        baseColor = palette.mantle,
        modifier = Modifier.fillMaxWidth().semantics { contentDescription = cardDesc },
    ) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                DecisionGlyph(questionMode)
                Column(Modifier.weight(1f)) {
                    Text(
                        if (queuedQuestion) tr("Queued question", "Câu hỏi đang chờ")
                        else if (questionMode) tr("Agent needs your input", "Tác nhân cần phản hồi của bạn")
                        else if (fileMode) tr("Review file access", "Xem xét quyền truy cập tệp")
                        else tr("Permission required", "Yêu cầu cấp quyền"),
                        style = MaterialTheme.typography.titleSmall,
                    )
                    if (!queuedQuestion || !enabled) Text(
                        if (enabled) tr("Agent is waiting", "Tác nhân đang chờ")
                        else tr("Reconnect to respond", "Kết nối lại để phản hồi"),
                        color = palette.subtext,
                        style = MaterialTheme.typography.labelSmall,
                    )
                }
                if (responding) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
            }
            if (questionMode) {
                val form = remember(identity) { parseQuestionForm(context) }
                val canRespond = enabled && !responding
                if (form == null) {
                    Text(tr("This question form could not be displayed.", "Không thể hiển thị biểu mẫu câu hỏi này."), color = palette.subtext, style = MaterialTheme.typography.bodyMedium)
                } else for (question in form.questions) {
                    val id = question.id
                    Text(question.prompt, style = MaterialTheme.typography.bodyMedium)
                    if (question.options.isNotEmpty()) {
                        question.options.forEachIndexed { index, option ->
                            QuestionOption(option.label, option.description, selections[id] == index, canRespond) { select(id, index) }
                        }
                        if (question.allowOther) QuestionOption(tr("Other", "Khác"), tr("Write your own answer", "Nhập câu trả lời của bạn"), selections[id] == -1,
                            canRespond) { select(id, -1) }
                    }
                    if (question.options.isEmpty() || question.allowOther && selections[id] == -1) {
                        val draft = answers[id].orEmpty()
                        val error = form.draftError(draft, lang)
                        OutlinedTextField(
                            draft, { answer(id, it) }, enabled = canRespond,
                            label = { Text(tr("Your answer", "Câu trả lời của bạn")) }, modifier = Modifier.fillMaxWidth().blockSidebarSwipe(), minLines = 2,
                            isError = error != null,
                            supportingText = if (error != null) ({ Text(error) }) else null
                        )
                    }
                }
                val result = form?.answerResult(selections, answers)
                val cancel = questionCancelResult(context)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End), verticalAlignment = Alignment.CenterVertically) {
                    if (cancel != null) TextButton(
                        enabled = canRespond,
                        onClick = { if (canRespond) respond(cancel) },
                        modifier = Modifier.heightIn(min = 48.dp)
                    ) { Text(tr("Cancel", "Hủy")) }
                    if (form != null) Button(
                        enabled = canRespond && result != null,
                        onClick = { if (canRespond && result != null) respond(result) },
                        modifier = Modifier.heightIn(min = 48.dp)
                    ) { Text(if (responding) tr("Sending…", "Đang gửi…") else tr("Submit answer", "Gửi câu trả lời")) }
                }
            } else {
                val fileChanges = remember(identity) { if (fileMode) parseApprovalChanges(context) else emptyList() }
                val allowFileWithDiff = fileMode && fileChanges.isNotEmpty()
                Text(
                    when {
                        fileMode && fileChanges.isEmpty() -> tr(
                            "File changes cannot be allowed until a diff viewer is available. You can decline or cancel this request.",
                            "Chưa thể cho phép thay đổi tệp khi chưa có trình xem diff. Bạn có thể từ chối hoặc hủy yêu cầu này.",
                        )
                        allowFileWithDiff -> tr(
                            "Review the proposed changes below before allowing once.",
                            "Xem trước các thay đổi bên dưới trước khi cho phép một lần.",
                        )
                        offered("acceptForSession") -> tr(
                            "Allow once, or allow for the rest of this session.",
                            "Cho phép một lần, hoặc cho phép suốt phiên này.",
                        )
                        else -> tr(
                            "Allow this action once. Future commands still require their own approval.",
                            "Cho phép thao tác này một lần. Các lệnh sau vẫn cần bạn duyệt riêng.",
                        )
                    },
                    color = palette.subtext, style = MaterialTheme.typography.bodySmall
                )
                for ((label, value) in approvalDetails(context)) {
                    val displayLabel = when (label) {
                        "Command" -> tr("Command", "Lệnh")
                        "Working directory" -> tr("Working directory", "Thư mục làm việc")
                        "Why approval is needed" -> tr("Why approval is needed", "Lý do cần duyệt")
                        "Action type" -> tr("Action type", "Loại thao tác")
                        "Auto-review trigger" -> tr("Escalation reason", "Lý do chuyển duyệt")
                        "Additional permissions" -> tr("Additional permissions", "Quyền bổ sung")
                        "Network access" -> tr("Network access", "Truy cập mạng")
                        "Requested directory access" -> tr("Requested directory access", "Quyền truy cập thư mục yêu cầu")
                        else -> label
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text(displayLabel, color = palette.subtext, style = MaterialTheme.typography.labelSmall)
                        if (label == "Command") Surface(
                            color = modexGlassSurfaceColor(palette.surface, palette, strong = false),
                            shape = MaterialTheme.shapes.small,
                            border = modexGlassBorder(palette),
                        ) {
                            SelectionContainer {
                                Text(
                                    value,
                                    Modifier
                                        .fillMaxWidth()
                                        .modexGlassSheen(MaterialTheme.shapes.small, palette, strong = false)
                                        .padding(10.dp),
                                    fontFamily = FontFamily.Monospace,
                                    style = MaterialTheme.typography.bodySmall,
                                )
                            }
                        } else SelectionContainer { Text(value, style = MaterialTheme.typography.bodySmall) }
                    }
                }
                if (fileChanges.isNotEmpty()) {
                    Column(
                        Modifier.fillMaxWidth().heightIn(max = 220.dp).verticalScroll(rememberScrollState()),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        fileChanges.forEach { file ->
                            val diffBoxShape = RoundedCornerShape(10.dp)
                            Surface(
                                color = modexGlassSurfaceColor(palette.base, palette, strong = true),
                                shape = diffBoxShape,
                                border = modexGlassBorder(palette),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Column(
                                    Modifier
                                        .fillMaxWidth()
                                        .modexGlassSheen(diffBoxShape, palette, strong = true),
                                ) {
                                    Row(
                                        Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 8.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Text(
                                            file.name,
                                            style = MaterialTheme.typography.labelMedium,
                                            fontWeight = FontWeight.Medium,
                                            color = palette.text,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        Text("+${file.added}", style = MaterialTheme.typography.labelSmall, color = syntax.diffAdd, fontFamily = FontFamily.Monospace)
                                        Text("-${file.removed}", style = MaterialTheme.typography.labelSmall, color = syntax.diffDel, fontFamily = FontFamily.Monospace)
                                    }
                                    if (file.rows.isNotEmpty()) {
                                        HorizontalDivider(color = palette.hairline)
                                        DiffRowsBox(file.rows)
                                    }
                                }
                            }
                        }
                    }
                }
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (offered("decline")) TextButton(onClick = { respond(JSONObject().put("decision", "decline")) }, enabled = enabled && !responding, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Decline", "Từ chối")) }
                    if (offered("cancel")) TextButton(onClick = { respond(JSONObject().put("decision", "cancel")) }, enabled = enabled && !responding, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Cancel", "Hủy")) }
                    if ((!fileMode || allowFileWithDiff) && offered("acceptForSession")) FilledTonalButton(onClick = { respond(JSONObject().put("decision", "acceptForSession")) }, enabled = enabled && !responding, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Allow session", "Cho phép phiên")) }
                    if ((!fileMode || allowFileWithDiff) && offered("accept")) Button(onClick = { respond(JSONObject().put("decision", "accept")) }, enabled = enabled && !responding, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Allow once", "Cho phép một lần")) }
                }
            }
        }
    }
}

@Composable
private fun DecisionGlyph(question: Boolean) {
    val color = LocalModexPalette.current.accent
    Canvas(Modifier.size(20.dp)) {
        val stroke = 1.7.dp.toPx()
        if (question) {
            drawCircle(color, size.minDimension / 2 - stroke, center, style = androidx.compose.ui.graphics.drawscope.Stroke(stroke))
            drawLine(color, Offset(size.width * .42f, size.height * .38f), Offset(size.width * .5f, size.height * .31f), stroke, StrokeCap.Round)
            drawLine(color, Offset(size.width * .5f, size.height * .31f), Offset(size.width * .62f, size.height * .4f), stroke, StrokeCap.Round)
            drawLine(color, Offset(size.width * .62f, size.height * .4f), Offset(size.width * .5f, size.height * .55f), stroke, StrokeCap.Round)
            drawCircle(color, stroke / 1.6f, Offset(size.width * .5f, size.height * .72f))
        } else {
            val path = androidx.compose.ui.graphics.Path().apply {
                moveTo(size.width * .5f, stroke)
                lineTo(size.width - stroke, size.height * .22f)
                lineTo(size.width * .83f, size.height * .68f)
                lineTo(size.width * .5f, size.height - stroke)
                lineTo(size.width * .17f, size.height * .68f)
                lineTo(stroke, size.height * .22f)
                close()
            }
            drawPath(path, color, style = androidx.compose.ui.graphics.drawscope.Stroke(stroke, join = androidx.compose.ui.graphics.StrokeJoin.Round))
            drawLine(color, Offset(size.width * .5f, size.height * .28f), Offset(size.width * .5f, size.height * .58f), stroke, StrokeCap.Round)
            drawCircle(color, stroke / 1.6f, Offset(size.width * .5f, size.height * .72f))
        }
    }
}

@Composable
private fun QuestionOption(label: String, description: String, selected: Boolean, enabled: Boolean, onClick: () -> Unit) {
    val palette = LocalModexPalette.current
    val optionShape = MaterialTheme.shapes.small
    Surface(
        color = modexGlassSurfaceColor(if (selected) palette.surface else palette.mantle, palette, strong = false),
        border = if (selected) BorderStroke(1.dp, palette.accent) else modexGlassBorder(palette),
        shape = optionShape,
    ) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp)
                .modexGlassSheen(optionShape, palette, strong = false)
                .selectable(selected = selected, enabled = enabled, role = Role.RadioButton, onClick = onClick)
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            RadioButton(selected = selected, onClick = null, enabled = enabled)
            Column(Modifier.weight(1f).padding(start = 8.dp)) {
                Text(label, color = if (selected) palette.accent else palette.text, style = MaterialTheme.typography.bodyMedium)
                if (description.isNotBlank()) Text(description, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
            }
        }
    }
}

internal fun JSONArray.offersDecision(choice: String): Boolean =
    (0 until length()).any { opt(it) == choice }

internal fun questionCancelResult(context: JSONObject): JSONObject? =
    if (context.optJSONArray("availableDecisions")?.offersDecision("cancel") == true) {
        JSONObject().put("decision", "cancel")
    } else null

internal data class QuestionChoice(val label: String, val description: String, val value: String)

internal data class QuestionField(
    val id: String,
    val prompt: String,
    val options: List<QuestionChoice>,
    val allowOther: Boolean,
    val otherId: String?
)

internal class QuestionForm(val questions: List<QuestionField>, private val native: Boolean) {
    fun draftError(draft: String, lang: ResolvedLanguage = ModexI18n.current()): String? =
        if (native) nativeAnswerError(draft, lang) else null

    fun answerResult(selections: Map<String, Int>, drafts: Map<String, String>): JSONObject? {
        val answers = JSONObject()
        for (question in questions) {
            val id = question.id
            val selection = selections[id]
            var key = id
            val answer = if (question.options.isEmpty() || selection == -1 && question.allowOther) {
                key = question.otherId ?: id
                drafts[id]?.takeIf { draftError(it) == null }
            } else selection?.let { question.options.getOrNull(it)?.value }
            if (answer.isNullOrBlank()) return null
            answers.put(key, JSONObject().put("answers", JSONArray().put(answer)))
        }
        return JSONObject().put("answers", answers)
    }
}

internal fun parseQuestionForm(context: JSONObject): QuestionForm? {
    val questions = context.optJSONArray("questions") ?: return null
    if (questions.length() == 0) return null
    // Only native forms offer Cancel, including forms with no choices to carry native metadata.
    var native = context.optJSONArray("availableDecisions")?.offersDecision("cancel") == true
    val usedKeys = mutableSetOf<String>()
    val fields = List(questions.length()) { index ->
        val question = questions.optJSONObject(index) ?: return null
        val id = question.opt("id") as? String ?: return null
        if (id.isBlank() || !usedKeys.add(id)) return null
        val prompt = (question.opt("question") as? String)?.takeIf { it.isNotEmpty() } ?: return null
        val otherId = if (question.has("otherId")) question.opt("otherId") as? String ?: return null else null
        if (otherId != null && (otherId.isBlank() || !usedKeys.add(otherId))) return null
        val allowOther = question.opt("allowOther")
        if (question.has("allowOther") && allowOther !is Boolean) return null
        val rawOptions = question.optJSONArray("options")
        if (rawOptions == null && !question.isNull("options")) return null
        val count = rawOptions?.length() ?: 0
        if (otherId != null && (count == 0 || allowOther == false)) return null
        if (otherId != null || allowOther == false) native = true
        val options = List(count) { optionIndex ->
            val option = rawOptions?.optJSONObject(optionIndex) ?: return null
            val label = (option.opt("label") as? String)?.takeIf { it.isNotBlank() } ?: return null
            val description = if (option.isNull("description")) "" else option.opt("description") as? String ?: return null
            val value = if (option.has("value")) {
                native = true
                (option.opt("value") as? String)?.takeIf { it.isNotBlank() && nativeAnswerError(it) == null } ?: return null
            } else {
                label
            }
            QuestionChoice(label, description, value)
        }
        QuestionField(id, prompt, options, allowOther != false, otherId)
    }
    return QuestionForm(fields, native)
}

private const val maxNativeAnswerBytes = 4096

private fun nativeAnswerError(answer: String, lang: ResolvedLanguage = ModexI18n.current()): String? = when {
    '\u0000' in answer -> trNow(
        "Remove the NUL character from your answer.",
        "Xóa ký tự NUL khỏi câu trả lời của bạn.",
        lang,
    )
    answer.length > maxNativeAnswerBytes || answer.encodeToByteArray().size > maxNativeAnswerBytes ->
        trNow(
            "Shorten your answer to 4,096 UTF-8 bytes or fewer.",
            "Rút gọn câu trả lời xuống tối đa 4.096 byte UTF-8.",
            lang,
        )
    else -> null
}
