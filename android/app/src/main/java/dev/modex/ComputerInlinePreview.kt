package dev.modex

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.animation.Crossfade
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

@Composable
internal fun rememberDecodedBase64Bitmap(key: String, rawBase64: String): ImageBitmap? {
    var bitmap by remember { mutableStateOf<ImageBitmap?>(null) }
    LaunchedEffect(key, rawBase64) {
        if (rawBase64.isBlank()) {
            bitmap = null
            return@LaunchedEffect
        }
        val decoded = withContext(Dispatchers.Default) {
            runCatching {
                val bytes = Base64.decode(rawBase64, Base64.DEFAULT)
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
            }.getOrNull()
        }
        if (decoded != null) bitmap = decoded
    }
    return bitmap
}

private fun compactBrowserActionLabel(kind: String): String = when (kind.lowercase()) {
    "observe" -> "Observe"
    "click" -> "Click"
    "type" -> "Type"
    "key" -> "Key"
    "scroll" -> "Scroll"
    "navigate" -> "Navigate"
    "select" -> "Select"
    "fill_form" -> "Form"
    "upload" -> "Upload"
    else -> kind.replaceFirstChar { it.uppercaseChar() }.ifBlank { "Step" }
}

@Composable
internal fun ChatInlineBrowserPreviewCard(
    preview: TurnBrowserPreviewState,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val imageKey = preview.liveFrame?.takeIf { it.dataBase64.isNotBlank() }?.let { "f:${it.sessionId}:${it.seq}" }
        ?: "a:${preview.latestAction.seq}"
    val imageB64 = preview.liveFrame?.dataBase64?.takeIf { it.isNotBlank() }
        ?: preview.latestAction.thumbnailBase64
    val bitmap = rememberDecodedBase64Bitmap(imageKey, imageB64)
    val openDesc = tr("Open Computer View for ${preview.title}", "Mở Computer View cho ${preview.title}")
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()

    ModexGlassCard(
        shape = RoundedCornerShape(16.dp),
        baseColor = palette.mantle,
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(Modifier.fillMaxWidth()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(if (pressed) palette.surface.copy(alpha = 0.5f) else Color.Transparent)
                    .clickable(
                        interactionSource = interaction,
                        indication = null,
                        role = Role.Button,
                        enabled = preview.onOpenComputerView != null,
                        onClick = { preview.onOpenComputerView?.invoke() },
                    )
                    .semantics { contentDescription = openDesc }
                    .padding(horizontal = 12.dp, vertical = 9.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                BrowserBrandLogo(brand = preview.brand, size = 16.dp)
                Column(Modifier.weight(1f)) {
                    Text(
                        preview.title.ifBlank { tr("Browser preview", "Xem trước trình duyệt") },
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (preview.host.isNotBlank()) {
                        Text(
                            preview.host,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                if (preview.isLive) {
                    Row(
                        modifier = Modifier
                            .clip(CircleShape)
                            .background(
                                if (preview.isFrozen) palette.danger.copy(alpha = 0.16f)
                                else if (preview.isTakeover) palette.warning.copy(alpha = 0.16f)
                                else palette.accent.copy(alpha = 0.14f),
                            )
                            .padding(horizontal = 8.dp, vertical = 3.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        Box(
                            Modifier
                                .size(6.dp)
                                .clip(CircleShape)
                                .background(
                                    if (preview.isFrozen) palette.danger
                                    else if (preview.isTakeover) palette.warning
                                    else palette.accent,
                                ),
                        )
                        Text(
                            when {
                                preview.isFrozen -> tr("Frozen", "Đã dừng")
                                preview.isTakeover -> tr("Take Over", "Tiếp quản")
                                else -> tr("Live", "Trực tiếp")
                            },
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.Medium,
                            color = when {
                                preview.isFrozen -> palette.danger
                                preview.isTakeover -> palette.warning
                                else -> palette.accent
                            },
                            maxLines = 1,
                        )
                    }
                } else if (preview.steps.isNotEmpty()) {
                    Text(
                        tr("${preview.steps.size} steps", "${preview.steps.size} bước"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                        maxLines = 1,
                    )
                }
            }

            // Fixed-height viewport avoids layout shift as frames stream in.
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(148.dp)
                    .padding(horizontal = 10.dp)
                    .clip(RoundedCornerShape(12.dp))
                    .background(palette.surface.copy(alpha = 0.45f))
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                        role = Role.Button,
                        enabled = preview.onOpenComputerView != null,
                        onClick = { preview.onOpenComputerView?.invoke() },
                    ),
                contentAlignment = Alignment.Center,
            ) {
                Crossfade(
                    targetState = bitmap,
                    animationSpec = tween(durationMillis = 160),
                    label = "browser-inline-frame",
                ) { img ->
                    if (img != null) {
                        Image(
                            bitmap = img,
                            contentDescription = preview.summary.ifBlank { preview.title },
                            contentScale = ContentScale.Crop,
                            modifier = Modifier.fillMaxSize(),
                        )
                    } else {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ChatGlyph(ChatIcon.Computer, color = palette.subtext, glyphSize = 18.dp)
                            Text(
                                tr("Waiting for browser frame…", "Đang chờ khung hình trình duyệt…"),
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                            )
                        }
                    }
                }
                if (preview.summary.isNotBlank()) {
                    Box(
                        modifier = Modifier
                            .align(Alignment.BottomCenter)
                            .fillMaxWidth()
                            .background(
                                Brush.verticalGradient(
                                    listOf(Color.Transparent, Color.Black.copy(alpha = 0.68f)),
                                ),
                            )
                            .padding(horizontal = 10.dp, vertical = 7.dp),
                    ) {
                        Text(
                            preview.summary,
                            style = MaterialTheme.typography.labelSmall,
                            color = Color.White,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }

            if (preview.isLive && (preview.onTakeOver != null || preview.onPanicStop != null)) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 10.dp, vertical = 8.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    preview.onTakeOver?.let { onTakeOver ->
                        FilledTonalButton(
                            onClick = onTakeOver,
                            shape = CircleShape,
                            modifier = Modifier.weight(1f).heightIn(min = 40.dp),
                        ) {
                            Text(
                                if (preview.isTakeover) tr("Open Control", "Mở điều khiển")
                                else tr("Take Over", "Tiếp quản"),
                                maxLines = 1,
                                style = MaterialTheme.typography.labelMedium,
                            )
                        }
                    }
                    preview.onPanicStop?.let { onPanicStop ->
                        FilledTonalButton(
                            onClick = onPanicStop,
                            shape = CircleShape,
                            colors = ButtonDefaults.filledTonalButtonColors(
                                containerColor = if (preview.isFrozen) palette.danger else palette.danger.copy(alpha = 0.16f),
                                contentColor = if (preview.isFrozen) Color.White else palette.danger,
                            ),
                            modifier = Modifier.heightIn(min = 40.dp),
                        ) {
                            ChatGlyph(
                                if (preview.isFrozen) ChatIcon.Delete else ChatIcon.Stop,
                                color = if (preview.isFrozen) Color.White else palette.danger,
                                glyphSize = 14.dp,
                            )
                            Spacer(Modifier.width(5.dp))
                            Text(
                                if (preview.isFrozen) tr("Close", "Tắt") else tr("Stop", "Dừng"),
                                maxLines = 1,
                                style = MaterialTheme.typography.labelMedium,
                            )
                        }
                    }
                }
            } else {
                Spacer(Modifier.height(10.dp))
            }
        }
    }
}

@Composable
internal fun TurnSummaryBrowserThumb(
    preview: TurnBrowserPreviewState,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val thumbAction = preview.steps.lastOrNull() ?: preview.latestAction
    if (thumbAction.thumbnailBase64.isBlank()) return
    val bitmap = rememberDecodedBase64Bitmap("sum:${thumbAction.seq}", thumbAction.thumbnailBase64)
    val desc = tr("Open browser snapshots for ${preview.title}", "Mở ảnh chụp trình duyệt cho ${preview.title}")
    Box(
        modifier = modifier
            .size(width = 80.dp, height = 45.dp)
            .clip(RoundedCornerShape(8.dp))
            .background(palette.surface.copy(alpha = 0.55f))
            .border(0.5.dp, palette.hairline.copy(alpha = 0.7f), RoundedCornerShape(8.dp))
            .clickable(
                interactionSource = remember { MutableInteractionSource() },
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics { contentDescription = desc },
    ) {
        if (bitmap != null) {
            Image(
                bitmap = bitmap,
                contentDescription = null,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize(),
            )
        }
        Box(
            modifier = Modifier
                .align(Alignment.BottomStart)
                .padding(3.dp)
                .size(16.dp)
                .clip(CircleShape)
                .background(Color.Black.copy(alpha = 0.55f)),
            contentAlignment = Alignment.Center,
        ) {
            BrowserBrandLogo(brand = preview.brand, size = 11.dp)
        }
    }
}

@Composable
internal fun TurnActivityBrowserFilmstrip(
    preview: TurnBrowserPreviewState,
    onOpenComputerView: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    if (preview.steps.isEmpty()) return
    val palette = LocalModexPalette.current
    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(vertical = 6.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 2.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            BrowserBrandLogo(brand = preview.brand, size = 14.dp)
            Text(
                tr("Browser snapshots", "Ảnh chụp trình duyệt"),
                style = MaterialTheme.typography.labelMedium,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
                maxLines = 1,
                modifier = Modifier.weight(1f),
            )
            if (onOpenComputerView != null) {
                Text(
                    tr("Open", "Mở"),
                    style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight.Medium,
                    color = palette.accent,
                    modifier = Modifier
                        .clip(CircleShape)
                        .clickable(
                            interactionSource = remember { MutableInteractionSource() },
                            indication = null,
                            role = Role.Button,
                            onClick = onOpenComputerView,
                        )
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                )
            }
        }
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            preview.steps.forEachIndexed { idx, step ->
                val bmp = rememberDecodedBase64Bitmap("fs:${step.seq}", step.thumbnailBase64)
                Column(
                    modifier = Modifier
                        .width(144.dp)
                        .clip(RoundedCornerShape(10.dp))
                        .background(palette.mantle)
                        .border(0.5.dp, palette.hairline.copy(alpha = 0.65f), RoundedCornerShape(10.dp))
                        .clickable(
                            interactionSource = remember { MutableInteractionSource() },
                            indication = null,
                            enabled = onOpenComputerView != null,
                            role = Role.Button,
                        ) {
                            onOpenComputerView?.invoke()
                        },
                ) {
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(81.dp)
                            .background(palette.surface.copy(alpha = 0.45f)),
                        contentAlignment = Alignment.Center,
                    ) {
                        if (bmp != null) {
                            Image(
                                bitmap = bmp,
                                contentDescription = step.summary,
                                contentScale = ContentScale.Crop,
                                modifier = Modifier.fillMaxSize(),
                            )
                        }
                        Box(
                            modifier = Modifier
                                .align(Alignment.TopStart)
                                .padding(5.dp)
                                .clip(CircleShape)
                                .background(Color.Black.copy(alpha = 0.62f))
                                .padding(horizontal = 6.dp, vertical = 2.dp),
                        ) {
                            Text(
                                "${idx + 1}",
                                style = MaterialTheme.typography.labelSmall,
                                color = Color.White,
                                maxLines = 1,
                            )
                        }
                    }
                    Text(
                        compactBrowserActionLabel(step.kind),
                        style = MaterialTheme.typography.labelSmall,
                        fontWeight = FontWeight.Medium,
                        color = palette.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.padding(start = 8.dp, end = 8.dp, top = 5.dp),
                    )
                    Text(
                        step.summary.ifBlank { preview.host },
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.padding(start = 8.dp, end = 8.dp, bottom = 6.dp),
                    )
                }
            }
        }
    }
}
