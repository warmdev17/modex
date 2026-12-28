package dev.modex

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun ConnectionIssueDialog(
    message: String,
    onClose: () -> Unit,
    hostName: String? = null,
    onEdit: (() -> Unit)? = null,
    onRetry: (() -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    ModexAlertDialog(
        onDismissRequest = onClose,
        titleContentColor = palette.danger,
        icon = {
            Surface(
                color = palette.danger.copy(alpha = 0.14f),
                shape = CircleShape,
                border = modexGlassBorder(palette, accent = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) palette.danger.copy(alpha = 0.35f) else null),
            ) {
                Box(
                    Modifier
                        .size(40.dp)
                        .modexGlassSheen(CircleShape, palette),
                    contentAlignment = Alignment.Center,
                ) {
                    ChatGlyph(ChatIcon.Error, color = palette.danger)
                }
            }
        },
        title = { Text(tr("Connection error", "Lỗi kết nối")) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (hostName != null) Text(
                    hostName, color = palette.subtext, style = MaterialTheme.typography.labelLarge,
                    maxLines = 2, overflow = TextOverflow.Ellipsis,
                )
                Text(message)
            }
        },
        confirmButton = {
            when {
                onEdit != null -> Button(onClick = onEdit) { Text(tr("Edit host", "Sửa máy chủ")) }
                onRetry != null -> Button(onClick = onRetry) { Text(tr("Retry", "Thử lại")) }
                else -> TextButton(onClick = onClose) { Text(tr("Close", "Đóng")) }
            }
        },
        dismissButton = if (onEdit != null || onRetry != null) {
            { TextButton(onClick = onClose) { Text(tr("Close", "Đóng"), color = palette.subtext) } }
        } else null,
    )
}
