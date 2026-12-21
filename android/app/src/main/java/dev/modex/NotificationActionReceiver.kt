package dev.modex

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Handler
import android.os.Looper
import androidx.core.app.RemoteInput
import java.util.concurrent.atomic.AtomicBoolean

internal class NotificationActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        val safeIntent = intent ?: return
        val app = context.applicationContext as? ModexApplication ?: return
        val token = safeIntent.getStringExtra(EXTRA_ACTION_TOKEN).orEmpty().trim()
        if (token.isBlank()) return
        val registered = app.notifier.peekAction(token) ?: return

        val replyText = if (registered.osAction.isReply) {
            RemoteInput.getResultsFromIntent(safeIntent)?.getCharSequence(EXTRA_REPLY_TEXT)?.toString()?.trim().orEmpty()
        } else ""

        if (registered.isTest) {
            app.notifier.consumeAction(token)
            val summary = if (registered.osAction.isReply) {
                if (replyText.isBlank()) {
                    trNow("Reply was empty — type text to test Direct Reply.", "Nội dung trống — hãy gõ chữ để thử Trả lời nhanh.", registered.lang)
                } else {
                    trNow("Direct Reply worked: \"$replyText\"", "Đã nhận phản hồi trực tiếp: \"$replyText\"", registered.lang)
                }
            } else {
                trNow("Action pill tapped: ${registered.osAction.label}", "Đã bấm nút thao tác: ${registered.osAction.label}", registered.lang)
            }
            app.notifier.updateNotificationStatus(
                tag = registered.tag,
                notifyId = registered.notifyId,
                channel = registered.channel,
                openIntent = registered.openIntent,
                heading = registered.heading,
                body = summary,
                autoCancel = true,
            )
            return
        }

        if (registered.osAction.isReply && replyText.isBlank()) {
            app.notifier.updateNotificationStatus(
                tag = registered.tag,
                notifyId = registered.notifyId,
                channel = registered.channel,
                openIntent = registered.openIntent,
                heading = registered.heading,
                body = trNow("Empty reply ignored — tap to open Modex.", "Đã bỏ qua câu trả lời trống — chạm để mở Modex.", registered.lang),
                autoCancel = true,
            )
            return
        }

        val payload = registered.osAction.payload
        if (payload is NotificationActionPayload.Decision && registered.osAction.isReply && payload.questionForm != null) {
            val validationError = payload.questionForm.draftError(replyText, registered.lang)
            if (validationError != null) {
                app.notifier.updateNotificationStatus(
                    tag = registered.tag,
                    notifyId = registered.notifyId,
                    channel = registered.channel,
                    openIntent = registered.openIntent,
                    heading = registered.heading,
                    body = "$validationError " + trNow("Tap to open Modex.", "Chạm để mở Modex.", registered.lang),
                    autoCancel = true,
                )
                return
            }
        }

        val pendingResult = goAsync()
        val mainHandler = Handler(Looper.getMainLooper())
        val finished = AtomicBoolean(false)
        fun finishOnce() {
            if (finished.compareAndSet(false, true)) {
                pendingResult.finish()
            }
        }
        mainHandler.postDelayed({
            if (finished.compareAndSet(false, true)) {
                app.notifier.updateNotificationStatus(
                    tag = registered.tag,
                    notifyId = registered.notifyId,
                    channel = registered.channel,
                    openIntent = registered.openIntent,
                    heading = registered.heading,
                    body = trNow("Request timed out — tap to open Modex.", "Hết thời gian chờ — chạm để mở Modex.", registered.lang),
                    autoCancel = true,
                )
                pendingResult.finish()
            }
        }, 8_000L)

        mainHandler.post {
            val profileId = app.connections.resolveHostProfileId(registered.profileId, registered.relayHostId)
            val vm = app.sessions[profileId]
            if (vm == null || !vm.connected) {
                app.notifier.updateNotificationStatus(
                    tag = registered.tag,
                    notifyId = registered.notifyId,
                    channel = registered.channel,
                    openIntent = registered.openIntent,
                    heading = registered.heading,
                    body = trNow("Host disconnected — tap to open Modex.", "Mất kết nối máy chủ — chạm để mở Modex.", registered.lang),
                    autoCancel = true,
                )
                finishOnce()
                return@post
            }

            if (app.notifier.consumeAction(token) == null) {
                finishOnce()
                return@post
            }

            app.notifier.updateNotificationStatus(
                tag = registered.tag,
                notifyId = registered.notifyId,
                channel = registered.channel,
                openIntent = registered.openIntent,
                heading = registered.heading,
                body = trNow("Sending…", "Đang gửi…", registered.lang),
                autoCancel = false,
            )

            val callback: (Boolean, String) -> Unit = { ok, _ ->
                if (ok) {
                    app.notifier.cancelNotificationTag(registered.tag, registered.notifyId)
                } else {
                    app.notifier.updateNotificationStatus(
                        tag = registered.tag,
                        notifyId = registered.notifyId,
                        channel = registered.channel,
                        openIntent = registered.openIntent,
                        heading = registered.heading,
                        body = trNow("Could not send — tap to open Modex.", "Không thể gửi — chạm để mở Modex.", registered.lang),
                        autoCancel = true,
                    )
                }
                finishOnce()
            }

            when (payload) {
                is NotificationActionPayload.Decision -> {
                    val resultJson = buildDecisionReplyResultJson(payload, replyText)
                    if (resultJson == null) {
                        callback(false, "Invalid payload")
                    } else {
                        vm.dispatchNotificationDecision(payload.decisionId, resultJson, callback)
                    }
                }
                is NotificationActionPayload.Plan -> {
                    vm.dispatchNotificationPlan(
                        threadId = registered.threadId,
                        turnId = payload.turnId,
                        itemId = payload.itemId,
                        workspace = registered.workspace,
                        action = payload.action,
                        agent = registered.agent,
                        callback = callback,
                    )
                }
                is NotificationActionPayload.Reply -> {
                    val answerText = payload.fixedAnswer ?: replyText
                    vm.dispatchNotificationReply(
                        threadId = registered.threadId,
                        text = answerText,
                        workspace = registered.workspace,
                        agent = registered.agent,
                        queuedCardJson = payload.queuedCardJson,
                        queuedQuestionId = payload.queuedQuestionId,
                        callback = callback,
                    )
                }
                is NotificationActionPayload.Test -> callback(true, "")
            }
        }
    }
}
