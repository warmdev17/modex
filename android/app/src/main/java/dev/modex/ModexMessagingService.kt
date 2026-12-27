package dev.modex

import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage

internal class ModexMessagingService : FirebaseMessagingService() {
    override fun onNewToken(token: String) {
        (application as? ModexApplication)?.pushManager?.onFcmToken(token)
    }

    override fun onMessageReceived(message: RemoteMessage) {
        val app = application as? ModexApplication ?: return
        val event = parsePushNotificationMap(message.data) ?: return
        if (event.eventId.isNotBlank()) {
            val baseUrl = app.pushManager.resolveBaseUrlForEvent(event)
            app.pushManager.recordReceivedEventId(event.eventId, baseUrl)
        }
        app.notifier.onRemotePushEvent(event)
    }
}
