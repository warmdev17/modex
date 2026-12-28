package dev.modex

import android.content.Intent
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID

internal const val EXTRA_ACTION_TOKEN = "modex.notify.action_token"
internal const val EXTRA_REPLY_TEXT = "modex.notify.reply_text"

internal data class PendingPlanMeta(
    val turnId: String,
    val itemId: String,
)

internal data class NotificationContextMeta(
    val workspace: String = "",
    val replySupported: Boolean = false,
    val preview: String = "",
    val pendingPlan: PendingPlanMeta? = null,
    val queuedItemId: String = "",
    val queuedQuestions: List<QueuedQuestion> = emptyList(),
)

internal sealed interface NotificationActionPayload {
    data class Decision(
        val decisionId: String,
        val fixedResultJson: String? = null,
        val questionForm: QuestionForm? = null,
        val questionId: String = "",
        val questionOtherId: String? = null,
    ) : NotificationActionPayload

    data class Plan(
        val turnId: String,
        val itemId: String,
        val action: String,
    ) : NotificationActionPayload

    data class Reply(
        val queuedCardJson: String? = null,
        val fixedAnswer: String? = null,
        val queuedQuestionId: String = "",
    ) : NotificationActionPayload

    data class Test(
        val testActionId: String,
    ) : NotificationActionPayload
}

internal data class OsNotificationAction(
    val id: String,
    val label: String,
    val isReply: Boolean = false,
    val replyHint: String = "",
    val replyChoices: List<String> = emptyList(),
    val payload: NotificationActionPayload,
)

internal data class RegisteredNotificationAction(
    val token: String,
    val tag: String,
    val notifyId: Int,
    val channel: String,
    val openIntent: Intent?,
    val heading: String,
    val profileId: String,
    val relayHostId: String,
    val hostKey: String,
    val threadId: String,
    val agent: String,
    val workspace: String,
    val lang: ResolvedLanguage,
    val osAction: OsNotificationAction,
    val isTest: Boolean = false,
)

internal fun parseNotificationContext(params: JSONObject?): NotificationContextMeta {
    val ctx = params?.optJSONObject("notification_context") ?: return NotificationContextMeta()
    val workspace = ctx.optCleanString("workspace").takeIf {
        it.isNotBlank() && it.length <= 4096 && it.none(Char::isISOControl)
    }.orEmpty()
    val replySupported = ctx.optBoolean("reply_supported", false)
    val preview = sanitizePushTitle(ctx.optCleanString("preview", trim = false), 140)
    val planObj = ctx.optJSONObject("pending_plan")
    val pendingPlan = planObj?.let { p ->
        val turnId = p.optCleanString("turn_id")
        val itemId = p.optCleanString("item_id")
        if (itemId.isNotBlank()) PendingPlanMeta(turnId = turnId, itemId = itemId) else null
    }
    val queuedObj = ctx.optJSONObject("queued_questions")
    val queuedItemId = queuedObj?.optCleanString("item_id").orEmpty()
    val queuedQuestions = if (queuedItemId.isNotBlank()) {
        readQueuedQuestions(queuedItemId, queuedObj?.optJSONArray("questions"))
    } else {
        emptyList()
    }
    return NotificationContextMeta(
        workspace = workspace,
        replySupported = replySupported,
        preview = preview,
        pendingPlan = pendingPlan,
        queuedItemId = if (queuedQuestions.isNotEmpty()) queuedItemId else "",
        queuedQuestions = queuedQuestions,
    )
}

internal fun notificationBodyDetail(
    ev: PushNotificationEvent,
    decParams: JSONObject?,
    notifCtx: NotificationContextMeta,
    lang: ResolvedLanguage,
): String {
    if (ev.kind == PUSH_KIND_DECISION_REQUIRED) {
        val context = decParams?.optJSONObject("context") ?: return ""
        if (ev.decisionKind == "question") {
            val form = parseQuestionForm(context) ?: return ""
            val first = form.questions.firstOrNull() ?: return ""
            val prompt = sanitizePushTitle(first.prompt, 140)
            return if (form.questions.size > 1 && prompt.isNotBlank()) {
                sanitizePushTitle("${form.questions.size} " + trNow("questions", "câu hỏi", lang) + " · $prompt", 140)
            } else {
                prompt
            }
        }
        val fileMode = decParams?.optString("method") == "item/fileChange/requestApproval"
        val details = approvalDetails(context)
        val preferred = details.firstOrNull { it.first == "Command" }?.second
            ?: details.firstOrNull { it.first == "Requested directory access" }?.second
            ?: details.firstOrNull { it.first == "Why approval is needed" }?.second
            ?: details.firstOrNull { it.first == "Auto-review trigger" }?.second
            ?: details.firstOrNull()?.second
            ?: ""
        val clean = sanitizePushTitle(preferred, 140)
        return when {
            fileMode && clean.isNotBlank() -> sanitizePushTitle(trNow("File change", "Sửa tệp", lang) + ": $clean", 140)
            fileMode -> trNow("File change review requested", "Yêu cầu xem xét thay đổi tệp", lang)
            else -> clean
        }
    }
    return notifCtx.preview
}

internal fun buildSyntheticQueuedCardJson(itemId: String, questions: List<QueuedQuestion>): String? {
    if (itemId.isBlank() || questions.isEmpty()) return null
    val form = JSONArray()
    questions.forEach { q ->
        form.put(
            JSONObject()
                .put("id", q.id)
                .put("question", q.title)
                .put("options", JSONArray(q.options.map { JSONObject().put("label", it) })),
        )
    }
    return JSONObject()
        .put("decision_id", "queued:$itemId")
        .put("method", "item/tool/requestUserInput")
        .put("context", JSONObject().put("questions", form))
        .toString()
}

private fun truncatePillLabel(raw: String, maxCodePoints: Int = 24): String =
    sanitizePushTitle(raw, maxCodePoints)

internal fun planOsNotificationActions(
    ev: PushNotificationEvent,
    decParams: JSONObject?,
    notifCtx: NotificationContextMeta,
    isRemotePush: Boolean,
    lang: ResolvedLanguage,
): List<OsNotificationAction> {
    if (isRemotePush) return emptyList()

    if (ev.kind == PUSH_KIND_DECISION_REQUIRED) {
        val context = decParams?.optJSONObject("context") ?: return emptyList()
        if (ev.decisionKind == "question") {
            val form = parseQuestionForm(context) ?: return emptyList()
            if (form.questions.size != 1) return emptyList()
            val q = form.questions[0]
            if (q.options.isEmpty()) {
                return listOf(
                    OsNotificationAction(
                        id = "reply",
                        label = trNow("Reply", "Trả lời", lang),
                        isReply = true,
                        replyHint = trNow("Type your answer…", "Nhập câu trả lời…", lang),
                        payload = NotificationActionPayload.Decision(
                            decisionId = ev.decisionId,
                            questionForm = form,
                            questionId = q.id,
                        ),
                    ),
                )
            }
            if (q.options.size in 1..2 && q.allowOther) {
                val actions = q.options.mapIndexed { idx, opt ->
                    val answerResult = JSONObject().put(
                        "answers",
                        JSONObject().put(q.id, JSONObject().put("answers", JSONArray().put(opt.value))),
                    ).toString()
                    OsNotificationAction(
                        id = "opt_$idx",
                        label = truncatePillLabel(opt.label),
                        payload = NotificationActionPayload.Decision(
                            decisionId = ev.decisionId,
                            fixedResultJson = answerResult,
                        ),
                    )
                }.toMutableList()
                actions += OsNotificationAction(
                    id = "reply",
                    label = trNow("Reply…", "Trả lời…", lang),
                    isReply = true,
                    replyHint = trNow("Or type another answer…", "Hoặc nhập câu trả lời khác…", lang),
                    replyChoices = q.options.map { it.label },
                    payload = NotificationActionPayload.Decision(
                        decisionId = ev.decisionId,
                        questionForm = form,
                        questionId = q.id,
                        questionOtherId = q.otherId,
                    ),
                )
                return actions
            }
            if (q.options.size in 1..3 && !q.allowOther) {
                return q.options.mapIndexed { idx, opt ->
                    val answerResult = JSONObject().put(
                        "answers",
                        JSONObject().put(q.id, JSONObject().put("answers", JSONArray().put(opt.value))),
                    ).toString()
                    OsNotificationAction(
                        id = "opt_$idx",
                        label = truncatePillLabel(opt.label),
                        payload = NotificationActionPayload.Decision(
                            decisionId = ev.decisionId,
                            fixedResultJson = answerResult,
                        ),
                    )
                }
            }
            if (q.allowOther) {
                return listOf(
                    OsNotificationAction(
                        id = "reply",
                        label = trNow("Reply…", "Trả lời…", lang),
                        isReply = true,
                        replyHint = trNow("Type or pick an answer…", "Nhập hoặc chọn câu trả lời…", lang),
                        replyChoices = q.options.take(5).map { it.label },
                        payload = NotificationActionPayload.Decision(
                            decisionId = ev.decisionId,
                            questionForm = form,
                            questionId = q.id,
                            questionOtherId = q.otherId,
                        ),
                    ),
                )
            }
            return emptyList()
        }

        // Approval decision (command, directory, or fileChange)
        val fileMode = decParams.optString("method") == "item/fileChange/requestApproval"
        val offered = context.optJSONArray("availableDecisions")
        fun isOffered(choice: String): Boolean = offered?.offersDecision(choice) ?: true
        val actions = mutableListOf<OsNotificationAction>()
        if (!fileMode && isOffered("accept")) {
            actions += OsNotificationAction(
                id = "accept",
                label = trNow("Allow once", "Cho phép", lang),
                payload = NotificationActionPayload.Decision(
                    decisionId = ev.decisionId,
                    fixedResultJson = JSONObject().put("decision", "accept").toString(),
                ),
            )
        }
        if (isOffered("decline")) {
            actions += OsNotificationAction(
                id = "decline",
                label = trNow("Decline", "Từ chối", lang),
                payload = NotificationActionPayload.Decision(
                    decisionId = ev.decisionId,
                    fixedResultJson = JSONObject().put("decision", "decline").toString(),
                ),
            )
        }
        if (actions.size < 3 && isOffered("cancel")) {
            actions += OsNotificationAction(
                id = "cancel",
                label = trNow("Cancel", "Hủy", lang),
                payload = NotificationActionPayload.Decision(
                    decisionId = ev.decisionId,
                    fixedResultJson = JSONObject().put("decision", "cancel").toString(),
                ),
            )
        }
        return actions.take(3)
    }

    if (ev.kind == PUSH_KIND_TURN_COMPLETED) {
        notifCtx.pendingPlan?.let { plan ->
            return listOf(
                OsNotificationAction(
                    id = "plan_implement",
                    label = trNow("Implement", "Thực thi", lang),
                    payload = NotificationActionPayload.Plan(plan.turnId, plan.itemId, "implement"),
                ),
                OsNotificationAction(
                    id = "plan_fresh",
                    label = trNow("New chat", "Phiên mới", lang),
                    payload = NotificationActionPayload.Plan(plan.turnId, plan.itemId, "fresh"),
                ),
                OsNotificationAction(
                    id = "plan_stay",
                    label = trNow("Stay in Plan", "Giữ Plan", lang),
                    payload = NotificationActionPayload.Plan(plan.turnId, plan.itemId, "stay"),
                ),
            )
        }
        if (notifCtx.queuedQuestions.isNotEmpty()) {
            val cardJson = buildSyntheticQueuedCardJson(notifCtx.queuedItemId, notifCtx.queuedQuestions)
            if (notifCtx.queuedQuestions.size == 1 && cardJson != null) {
                val q = notifCtx.queuedQuestions[0]
                if (q.options.isEmpty()) {
                    return listOf(
                        OsNotificationAction(
                            id = "queued_reply",
                            label = trNow("Reply", "Trả lời", lang),
                            isReply = true,
                            replyHint = trNow("Type your answer…", "Nhập câu trả lời…", lang),
                            payload = NotificationActionPayload.Reply(
                                queuedCardJson = cardJson,
                                queuedQuestionId = q.id,
                            ),
                        ),
                    )
                }
                if (q.options.size in 1..2) {
                    val actions = q.options.mapIndexed { idx, opt ->
                        OsNotificationAction(
                            id = "queued_opt_$idx",
                            label = truncatePillLabel(opt),
                            payload = NotificationActionPayload.Reply(
                                queuedCardJson = cardJson,
                                fixedAnswer = opt,
                                queuedQuestionId = q.id,
                            ),
                        )
                    }.toMutableList()
                    actions += OsNotificationAction(
                        id = "queued_reply",
                        label = trNow("Reply…", "Trả lời…", lang),
                        isReply = true,
                        replyHint = trNow("Or type another answer…", "Hoặc nhập câu trả lời khác…", lang),
                        replyChoices = q.options,
                        payload = NotificationActionPayload.Reply(
                            queuedCardJson = cardJson,
                            queuedQuestionId = q.id,
                        ),
                    )
                    return actions
                }
                return listOf(
                    OsNotificationAction(
                        id = "queued_reply",
                        label = trNow("Reply…", "Trả lời…", lang),
                        isReply = true,
                        replyHint = trNow("Type or pick an answer…", "Nhập hoặc chọn câu trả lời…", lang),
                        replyChoices = q.options.take(5),
                        payload = NotificationActionPayload.Reply(
                            queuedCardJson = cardJson,
                            queuedQuestionId = q.id,
                        ),
                    ),
                )
            }
            return emptyList()
        }
        if (notifCtx.replySupported) {
            return listOf(
                OsNotificationAction(
                    id = "turn_reply",
                    label = trNow("Reply", "Nhắn tiếp", lang),
                    isReply = true,
                    replyHint = trNow("Send a follow-up…", "Nhắn tiếp cho agent…", lang),
                    payload = NotificationActionPayload.Reply(),
                ),
            )
        }
    }
    return emptyList()
}

internal class PendingNotificationActionStore(private val maxEntries: Int = 128) {
    private val byToken = LinkedHashMap<String, RegisteredNotificationAction>()

    fun register(entries: List<RegisteredNotificationAction>) {
        if (entries.isEmpty()) return
        val tag = entries[0].tag
        byToken.entries.removeIf { it.value.tag == tag }
        entries.forEach { entry ->
            byToken[entry.token] = entry
        }
        while (byToken.size > maxEntries) {
            val eldest = byToken.keys.firstOrNull() ?: break
            byToken.remove(eldest)
        }
    }

    fun peek(token: String): RegisteredNotificationAction? {
        val clean = token.trim()
        if (clean.isBlank()) return null
        return byToken[clean]
    }

    fun consume(token: String): RegisteredNotificationAction? {
        val clean = token.trim()
        if (clean.isBlank()) return null
        val found = byToken.remove(clean) ?: return null
        byToken.entries.removeIf { it.value.tag == found.tag }
        return found
    }

    fun purgeTag(tag: String) {
        if (tag.isBlank()) return
        byToken.entries.removeIf { it.value.tag == tag }
    }

    fun purgeThread(hostKey: String, threadId: String) {
        if (threadId.isBlank()) return
        byToken.entries.removeIf { it.value.hostKey == hostKey && it.value.threadId == threadId }
    }

    fun purgeHost(hostKey: String) {
        if (hostKey.isBlank()) return
        byToken.entries.removeIf { it.value.hostKey == hostKey }
    }

    fun clear() {
        byToken.clear()
    }
}

internal fun newActionToken(): String = UUID.randomUUID().toString()

internal fun buildDecisionReplyResultJson(
    payload: NotificationActionPayload.Decision,
    replyText: String,
): JSONObject? {
    if (payload.fixedResultJson != null) {
        return runCatching { JSONObject(payload.fixedResultJson) }.getOrNull()
    }
    val q = payload.questionForm?.questions?.firstOrNull()
    val matchedOpt = q?.options?.firstOrNull { it.label.equals(replyText, ignoreCase = true) }
    val (answerKey, answerVal) = if (matchedOpt != null) {
        payload.questionId to matchedOpt.value
    } else {
        (payload.questionOtherId ?: payload.questionId) to replyText
    }
    if (answerKey.isBlank() || answerVal.isBlank()) return null
    return JSONObject().put(
        "answers",
        JSONObject().put(answerKey, JSONObject().put("answers", JSONArray().put(answerVal))),
    )
}

internal data class NotificationReplyPlan(
    val method: String,
    val params: JSONObject,
    val queuedDecisionId: String,
    val shouldMarkForegroundSent: Boolean,
    val outboundText: String,
)

internal sealed interface NotificationReplyPlanResult {
    data class Ready(val plan: NotificationReplyPlan) : NotificationReplyPlanResult
    data class Rejected(val reason: String) : NotificationReplyPlanResult
}

internal fun planNotificationReplyDispatch(
    threadId: String,
    text: String,
    queuedCardJson: String?,
    queuedQuestionId: String,
    caps: BackendCapabilities,
    isTargetBusy: Boolean,
    isTargetStopping: Boolean,
    targetActiveTurnId: String,
    isForegroundOwned: Boolean,
    modelChoice: ModelChoice?,
): NotificationReplyPlanResult {
    val cleanThread = threadId.trim()
    val cleanText = text.trim()
    if (cleanThread.isBlank() || cleanText.isBlank()) {
        return NotificationReplyPlanResult.Rejected("Unavailable")
    }
    var queuedDecId = ""
    val outboundText = if (queuedCardJson != null) {
        val card = runCatching { JSONObject(queuedCardJson) }.getOrNull()
        queuedDecId = card?.optCleanString("decision_id", trim = false).orEmpty()
        val qId = queuedQuestionId.ifBlank {
            card?.optJSONObject("context")?.optJSONArray("questions")?.optJSONObject(0)?.optCleanString("id", trim = false).orEmpty()
        }
        val resultJson = JSONObject().put(
            "answers",
            JSONObject().put(qId, JSONObject().put("answers", JSONArray().put(cleanText))),
        )
        val encoded = card?.let { queuedQuestionReply(it, resultJson) }
        if (encoded.isNullOrBlank()) {
            return NotificationReplyPlanResult.Rejected("Invalid queued question")
        }
        encoded
    } else {
        cleanText
    }
    if (isTargetBusy && (isTargetStopping || !caps.steer || targetActiveTurnId.isBlank())) {
        return NotificationReplyPlanResult.Rejected("Session busy")
    }
    val useSteer = isTargetBusy && caps.steer && targetActiveTurnId.isNotBlank() && !isTargetStopping
    val method = if (useSteer) "turn/steer" else "turn/start"
    val params = JSONObject().put("thread_id", cleanThread).put("text", outboundText)
    if (useSteer) {
        params.put("turn_id", targetActiveTurnId)
    } else if (caps.turnModelOverride && modelChoice != null) {
        if (modelChoice.model.isNotBlank() && validModelId(modelChoice.model)) {
            params.put("model", modelChoice.model)
        }
        if (modelChoice.effort.isNotBlank() && validEffort(modelChoice.effort)) {
            params.put("effort", modelChoice.effort)
        }
    }
    return NotificationReplyPlanResult.Ready(
        NotificationReplyPlan(
            method = method,
            params = params,
            queuedDecisionId = queuedDecId,
            shouldMarkForegroundSent = !useSteer && queuedCardJson == null && isForegroundOwned && !caps.sessionOptions && !isTargetBusy,
            outboundText = outboundText,
        ),
    )
}

internal class NotificationCallbackTracker {
    private val callbacks = mutableMapOf<Long, (Boolean, String) -> Unit>()

    fun register(requestId: Long, callback: (Boolean, String) -> Unit) {
        callbacks[requestId] = callback
    }

    fun take(requestId: Long): ((Boolean, String) -> Unit)? = callbacks.remove(requestId)

    fun fail(requestId: Long, reason: String): Boolean {
        val cb = callbacks.remove(requestId) ?: return false
        cb(false, reason)
        return true
    }

    fun failAll(reason: String) {
        if (callbacks.isEmpty()) return
        val copy = callbacks.values.toList()
        callbacks.clear()
        copy.forEach { it(false, reason) }
    }
}
