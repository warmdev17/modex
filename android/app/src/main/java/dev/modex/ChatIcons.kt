package dev.modex

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.material3.LocalContentColor
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

internal enum class ChatIcon {
    New, Send, More, Close, ModelChoice, Folder, FolderPlus, Attach, File, Image, Phone, Computer, Cloud,
    Skill, Plugin, ChevronRight, ChevronDown, ChevronUp, Down, Stop, Error, Terminal, Settings, Activity,
    Archive, Restore, Fork, Delete, Edit, Copy, SelectText, Disconnect, Account,
    Mic, Search, Filter, Back, Forward, At, Check, Refresh, Preview, Annotate, Inspect, Undo, QrCode, Expand, Share, Wrap,
    ModeShield, ModeBolt, ModePlan, Volume, Pin, Queue,
}

@Composable
internal fun ChatGlyph(
    icon: ChatIcon,
    description: String? = null,
    color: Color = LocalContentColor.current,
    glyphSize: Dp = 20.dp,
) {
    Canvas(Modifier.size(glyphSize).semantics { if (description != null) contentDescription = description }) {
        val u = size.width / 24
        fun line(x: Float, y: Float, x2: Float, y2: Float) =
            drawLine(color, Offset(x * u, y * u), Offset(x2 * u, y2 * u), 1.8f * u, StrokeCap.Round)
        when (icon) {
            ChatIcon.Back -> { line(15f, 5f, 8f, 12f); line(8f, 12f, 15f, 19f) }
            ChatIcon.Forward -> { line(9f, 5f, 16f, 12f); line(16f, 12f, 9f, 19f) }
            ChatIcon.New -> { line(10f, 4f, 5f, 4f); line(5f, 4f, 4f, 5f); line(4f, 5f, 4f, 19f); line(4f, 19f, 5f, 20f); line(5f, 20f, 19f, 20f); line(19f, 20f, 20f, 19f); line(20f, 19f, 20f, 14f); line(10f, 14f, 14f, 13f); line(14f, 13f, 21f, 6f); line(21f, 6f, 18f, 3f); line(18f, 3f, 11f, 10f); line(11f, 10f, 10f, 14f); line(16f, 5f, 19f, 8f) }
            ChatIcon.Send -> { line(12f, 19f, 12f, 5f); line(6f, 11f, 12f, 5f); line(12f, 5f, 18f, 11f) }
            ChatIcon.ChevronRight -> { line(9f, 6f, 15f, 12f); line(15f, 12f, 9f, 18f) }
            ChatIcon.ChevronDown -> { line(6f, 9f, 12f, 15f); line(12f, 15f, 18f, 9f) }
            ChatIcon.ChevronUp -> { line(6f, 15f, 12f, 9f); line(12f, 9f, 18f, 15f) }
            ChatIcon.Down -> { line(12f, 5f, 12f, 19f); line(6f, 13f, 12f, 19f); line(12f, 19f, 18f, 13f) }
            ChatIcon.Stop -> drawRoundRect(color, Offset(6.5f * u, 6.5f * u), Size(11f * u, 11f * u), CornerRadius(2f * u, 2f * u))
            ChatIcon.Error -> {
                drawCircle(color, 9.5f * u, style = Stroke(1.8f * u))
                line(12f, 7f, 12f, 12f)
                drawCircle(color, 1.1f * u, Offset(12f * u, 16f * u))
            }
            ChatIcon.Close -> { line(6f, 6f, 18f, 18f); line(18f, 6f, 6f, 18f) }
            ChatIcon.More -> for (x in listOf(6f, 12f, 18f)) drawCircle(color, 1.4f * u, Offset(x * u, 12f * u))
            ChatIcon.Folder -> { line(3f, 7f, 3f, 19f); line(3f, 19f, 21f, 19f); line(21f, 19f, 21f, 8f); line(21f, 8f, 11f, 8f); line(11f, 8f, 9f, 5f); line(9f, 5f, 3f, 5f); line(3f, 5f, 3f, 7f) }
            ChatIcon.FolderPlus -> {
                line(3f, 7f, 3f, 19f); line(3f, 19f, 21f, 19f); line(21f, 19f, 21f, 8f)
                line(21f, 8f, 11f, 8f); line(11f, 8f, 9f, 5f); line(9f, 5f, 3f, 5f); line(3f, 5f, 3f, 7f)
                line(9.3f, 13.5f, 14.7f, 13.5f); line(12f, 10.8f, 12f, 16.2f)
            }
            ChatIcon.Plugin -> { line(8f, 3f, 8f, 8f); line(16f, 3f, 16f, 8f); line(5f, 8f, 19f, 8f); line(5f, 8f, 5f, 13f); line(19f, 8f, 19f, 13f); line(5f, 13f, 9f, 17f); line(19f, 13f, 15f, 17f); line(9f, 17f, 15f, 17f); line(12f, 17f, 12f, 22f) }
            ChatIcon.Skill -> { line(4f, 4f, 10f, 4f); line(10f, 4f, 12f, 6f); line(12f, 6f, 14f, 4f); line(14f, 4f, 20f, 4f); line(20f, 4f, 20f, 19f); line(20f, 19f, 14f, 19f); line(14f, 19f, 12f, 21f); line(12f, 21f, 10f, 19f); line(10f, 19f, 4f, 19f); line(4f, 19f, 4f, 4f); line(12f, 6f, 12f, 21f) }
            ChatIcon.Activity -> { line(3f, 12f, 7f, 12f); line(7f, 12f, 10f, 5f); line(10f, 5f, 14f, 19f); line(14f, 19f, 17f, 12f); line(17f, 12f, 21f, 12f) }
            ChatIcon.Terminal -> { line(3f, 4f, 21f, 4f); line(21f, 4f, 21f, 20f); line(21f, 20f, 3f, 20f); line(3f, 20f, 3f, 4f); line(7f, 8f, 11f, 12f); line(11f, 12f, 7f, 16f); line(13f, 16f, 17f, 16f) }
            ChatIcon.Settings -> { line(4f, 6f, 8f, 6f); line(12f, 6f, 20f, 6f); line(4f, 12f, 14f, 12f); line(18f, 12f, 20f, 12f); line(4f, 18f, 6f, 18f); line(10f, 18f, 20f, 18f); for ((x, y) in listOf(10f to 6f, 16f to 12f, 8f to 18f)) drawCircle(color, 2f * u, Offset(x * u, y * u), style = Stroke(width = 1.8f * u)) }
            ChatIcon.ModelChoice -> { line(6f, 6f, 18f, 6f); line(18f, 6f, 18f, 18f); line(18f, 18f, 6f, 18f); line(6f, 18f, 6f, 6f); for (v in listOf(9f, 12f, 15f)) { line(v, 3f, v, 6f); line(v, 18f, v, 21f); line(3f, v, 6f, v); line(18f, v, 21f, v) } }
            ChatIcon.Attach -> { line(5f, 12f, 19f, 12f); line(12f, 5f, 12f, 19f) }
            ChatIcon.File -> { line(5f, 3f, 14f, 3f); line(14f, 3f, 19f, 8f); line(19f, 8f, 19f, 21f); line(19f, 21f, 5f, 21f); line(5f, 21f, 5f, 3f); line(14f, 3f, 14f, 8f); line(14f, 8f, 19f, 8f) }
            ChatIcon.Image -> { line(3f, 4f, 21f, 4f); line(21f, 4f, 21f, 20f); line(21f, 20f, 3f, 20f); line(3f, 20f, 3f, 4f); line(3f, 17f, 9f, 11f); line(9f, 11f, 15f, 17f); line(13f, 15f, 17f, 11f); line(17f, 11f, 21f, 15f); drawCircle(color, 1.5f * u, Offset(16f * u, 8f * u)) }
            ChatIcon.Phone -> { line(7f, 3f, 17f, 3f); line(17f, 3f, 17f, 21f); line(17f, 21f, 7f, 21f); line(7f, 21f, 7f, 3f); line(11f, 18f, 13f, 18f) }
            ChatIcon.Computer -> { line(3f, 4f, 21f, 4f); line(21f, 4f, 21f, 16f); line(21f, 16f, 3f, 16f); line(3f, 16f, 3f, 4f); line(12f, 16f, 12f, 21f); line(8f, 21f, 16f, 21f) }
            ChatIcon.Cloud -> {
                val path = Path().apply {
                    moveTo(6.5f * u, 18.5f * u)
                    cubicTo(3.5f * u, 18.5f * u, 2f * u, 16.3f * u, 2f * u, 14f * u)
                    cubicTo(2f * u, 11.7f * u, 3.8f * u, 9.9f * u, 6.2f * u, 9.7f * u)
                    cubicTo(7.1f * u, 6.6f * u, 9.9f * u, 4.8f * u, 13f * u, 5.2f * u)
                    cubicTo(16f * u, 5.6f * u, 18.2f * u, 8f * u, 18.5f * u, 10.8f * u)
                    cubicTo(20.6f * u, 11.2f * u, 22f * u, 12.8f * u, 22f * u, 14.7f * u)
                    cubicTo(22f * u, 16.9f * u, 20.2f * u, 18.5f * u, 17.8f * u, 18.5f * u)
                    close()
                }
                drawPath(path, color, style = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
            ChatIcon.Archive -> { line(4f, 7f, 20f, 7f); line(5f, 7f, 6f, 20f); line(6f, 20f, 18f, 20f); line(18f, 20f, 19f, 7f); line(3f, 4f, 21f, 4f); line(10f, 11f, 14f, 11f) }
            ChatIcon.Restore -> { line(4f, 7f, 20f, 7f); line(5f, 7f, 6f, 20f); line(6f, 20f, 18f, 20f); line(18f, 20f, 19f, 7f); line(3f, 4f, 21f, 4f); line(12f, 16f, 12f, 10f); line(9f, 13f, 12f, 10f); line(12f, 10f, 15f, 13f) }
            ChatIcon.Fork -> { line(7f, 4f, 7f, 9f); line(17f, 4f, 17f, 8f); line(17f, 8f, 12f, 13f); line(12f, 13f, 12f, 20f); line(7f, 9f, 12f, 14f); drawCircle(color, 1.7f * u, Offset(7f * u, 4f * u)); drawCircle(color, 1.7f * u, Offset(17f * u, 4f * u)); drawCircle(color, 1.7f * u, Offset(12f * u, 20f * u)) }
            ChatIcon.Delete -> { line(5f, 7f, 19f, 7f); line(8f, 7f, 8f, 20f); line(8f, 20f, 16f, 20f); line(16f, 20f, 16f, 7f); line(9f, 4f, 15f, 4f); line(11f, 10f, 11f, 17f); line(13f, 10f, 13f, 17f) }
            ChatIcon.Edit -> { line(5f, 19f, 9f, 18f); line(9f, 18f, 20f, 7f); line(20f, 7f, 17f, 4f); line(17f, 4f, 6f, 15f); line(6f, 15f, 5f, 19f); line(15f, 6f, 18f, 9f) }
            ChatIcon.Copy -> { line(8f, 7f, 20f, 7f); line(20f, 7f, 20f, 20f); line(20f, 20f, 8f, 20f); line(8f, 20f, 8f, 7f); line(4f, 16f, 4f, 4f); line(4f, 4f, 16f, 4f) }
            ChatIcon.SelectText -> { line(5f, 4f, 5f, 20f); line(5f, 4f, 8f, 4f); line(5f, 20f, 8f, 20f); line(19f, 4f, 19f, 20f); line(16f, 4f, 19f, 4f); line(16f, 20f, 19f, 20f); line(9f, 8f, 15f, 8f); line(9f, 12f, 15f, 12f); line(9f, 16f, 15f, 16f) }
            ChatIcon.Disconnect -> { line(4f, 4f, 11f, 4f); line(4f, 4f, 4f, 20f); line(4f, 20f, 11f, 20f); line(12f, 12f, 21f, 12f); line(17f, 8f, 21f, 12f); line(21f, 12f, 17f, 16f) }
            ChatIcon.Account -> {
                drawCircle(color, 3.6f * u, Offset(12f * u, 8f * u), style = Stroke(1.8f * u))
                drawArc(color, startAngle = 195f, sweepAngle = 150f, useCenter = false, topLeft = Offset(4.5f * u, 14f * u), size = Size(15f * u, 11f * u), style = Stroke(1.8f * u, cap = StrokeCap.Round))
            }
            ChatIcon.Mic -> {
                drawRoundRect(color, Offset(9f * u, 3.5f * u), Size(6f * u, 10.5f * u), CornerRadius(3f * u, 3f * u), style = Stroke(1.8f * u))
                drawArc(color, startAngle = 0f, sweepAngle = 180f, useCenter = false, topLeft = Offset(5.5f * u, 8f * u), size = Size(13f * u, 9.5f * u), style = Stroke(1.8f * u, cap = StrokeCap.Round))
                line(12f, 17.5f, 12f, 21f)
                line(8.5f, 21f, 15.5f, 21f)
            }
            ChatIcon.Search -> {
                drawCircle(color, 6.5f * u, Offset(10.5f * u, 10.5f * u), style = Stroke(1.8f * u))
                line(15.5f, 15.5f, 20.5f, 20.5f)
            }
            ChatIcon.Filter -> {
                line(4f, 6f, 20f, 6f)
                line(7f, 12f, 17f, 12f)
                line(10f, 18f, 14f, 18f)
            }
            ChatIcon.At -> {
                drawCircle(color, 3.4f * u, Offset(12f * u, 12f * u), style = Stroke(1.7f * u))
                drawArc(color, startAngle = 35f, sweepAngle = 295f, useCenter = false, topLeft = Offset(4f * u, 4f * u), size = Size(16f * u, 16f * u), style = Stroke(1.7f * u, cap = StrokeCap.Round))
                line(15.4f, 9f, 15.4f, 14f)
                drawArc(color, startAngle = 0f, sweepAngle = 150f, useCenter = false, topLeft = Offset(15.4f * u, 11.5f * u), size = Size(4.6f * u, 4.2f * u), style = Stroke(1.7f * u, cap = StrokeCap.Round))
            }
            ChatIcon.Check -> {
                line(5f, 12.5f, 10f, 17.5f)
                line(10f, 17.5f, 19.5f, 7f)
            }
            ChatIcon.Refresh -> {
                val path = Path().apply {
                    arcTo(
                        rect = Rect(5f * u, 5f * u, 19f * u, 19f * u),
                        startAngleDegrees = 20f,
                        sweepAngleDegrees = 305f,
                        forceMoveTo = true,
                    )
                    lineTo(18.6f * u, 8.6f * u)
                }
                val arrow = Path().apply {
                    moveTo(18.6f * u, 4.6f * u)
                    lineTo(18.6f * u, 8.6f * u)
                    lineTo(14.6f * u, 8.6f * u)
                }
                val stroke = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
                drawPath(path, color, style = stroke)
                drawPath(arrow, color, style = stroke)
            }
            ChatIcon.Preview -> {
                drawRoundRect(
                    color,
                    Offset(3f * u, 4f * u),
                    Size(18f * u, 16f * u),
                    CornerRadius(2.5f * u, 2.5f * u),
                    style = Stroke(1.8f * u),
                )
                line(3f, 9f, 21f, 9f)
                drawCircle(color, 1f * u, Offset(6.2f * u, 6.5f * u))
                drawCircle(color, 1f * u, Offset(9.2f * u, 6.5f * u))
                val play = Path().apply {
                    moveTo(10.2f * u, 12f * u)
                    lineTo(15.2f * u, 14.5f * u)
                    lineTo(10.2f * u, 17f * u)
                    close()
                }
                drawPath(play, color)
            }
            ChatIcon.Annotate -> {
                drawCircle(color, 7.5f * u, Offset(11.5f * u, 12.5f * u), style = Stroke(1.8f * u))
                line(13.5f, 10.5f, 19.5f, 4.5f)
                line(16.5f, 4.5f, 19.5f, 4.5f)
                line(19.5f, 4.5f, 19.5f, 7.5f)
            }
            ChatIcon.Inspect -> {
                // Corner reticle + pointer arrow inside for Tap-to-Inspect.
                line(4f, 8f, 4f, 4f); line(4f, 4f, 8f, 4f)
                line(16f, 4f, 20f, 4f); line(20f, 4f, 20f, 8f)
                line(4f, 16f, 4f, 20f); line(4f, 20f, 8f, 20f)
                val cursor = Path().apply {
                    moveTo(11f * u, 10f * u)
                    lineTo(19f * u, 13.5f * u)
                    lineTo(15.2f * u, 15.2f * u)
                    lineTo(13.5f * u, 19f * u)
                    close()
                }
                drawPath(cursor, color)
            }
            ChatIcon.Undo -> {
                val path = Path().apply {
                    moveTo(9f * u, 9f * u)
                    lineTo(14.5f * u, 9f * u)
                    cubicTo(18.5f * u, 9f * u, 20f * u, 11.5f * u, 20f * u, 14.5f * u)
                    cubicTo(20f * u, 17.5f * u, 17.5f * u, 19f * u, 14.5f * u, 19f * u)
                    lineTo(8f * u, 19f * u)
                }
                val stroke = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
                drawPath(path, color, style = stroke)
                line(9f, 9f, 12.5f, 5.5f)
                line(9f, 9f, 12.5f, 12.5f)
            }
            ChatIcon.QrCode -> {
                val stroke = Stroke(width = 1.6f * u, join = StrokeJoin.Round)
                drawRoundRect(color, Offset(4f * u, 4f * u), Size(6.5f * u, 6.5f * u), CornerRadius(1f * u, 1f * u), style = stroke)
                drawRect(color, Offset(6.5f * u, 6.5f * u), Size(1.6f * u, 1.6f * u))
                drawRoundRect(color, Offset(13.5f * u, 4f * u), Size(6.5f * u, 6.5f * u), CornerRadius(1f * u, 1f * u), style = stroke)
                drawRect(color, Offset(16f * u, 6.5f * u), Size(1.6f * u, 1.6f * u))
                drawRoundRect(color, Offset(4f * u, 13.5f * u), Size(6.5f * u, 6.5f * u), CornerRadius(1f * u, 1f * u), style = stroke)
                drawRect(color, Offset(6.5f * u, 16f * u), Size(1.6f * u, 1.6f * u))
                line(13.8f, 14f, 16.5f, 14f)
                line(19.2f, 14f, 19.2f, 16.5f)
                line(14f, 17.2f, 14f, 20f)
                line(16.8f, 17.2f, 19.8f, 17.2f)
                line(17f, 20f, 19.8f, 20f)
            }
            ChatIcon.Expand -> {
                line(14f, 4f, 20f, 4f)
                line(20f, 4f, 20f, 10f)
                line(20f, 4f, 13.5f, 10.5f)
                line(4f, 14f, 4f, 20f)
                line(4f, 20f, 10f, 20f)
                line(4f, 20f, 10.5f, 13.5f)
            }
            ChatIcon.Share -> {
                drawCircle(color, 2.5f * u, Offset(18f * u, 5.5f * u), style = Stroke(1.8f * u))
                drawCircle(color, 2.5f * u, Offset(6f * u, 12f * u), style = Stroke(1.8f * u))
                drawCircle(color, 2.5f * u, Offset(18f * u, 18.5f * u), style = Stroke(1.8f * u))
                line(8.2f, 10.8f, 15.8f, 6.7f)
                line(8.2f, 13.2f, 15.8f, 17.3f)
            }
            ChatIcon.Wrap -> {
                line(4f, 6f, 20f, 6f)
                line(4f, 12f, 17f, 12f)
                drawArc(color, startAngle = -90f, sweepAngle = 180f, useCenter = false, topLeft = Offset(14f * u, 12f * u), size = Size(6f * u, 6f * u), style = Stroke(1.8f * u, cap = StrokeCap.Round))
                line(17f, 18f, 12f, 18f)
                line(14f, 16f, 12f, 18f)
                line(14f, 20f, 12f, 18f)
                line(4f, 18f, 9f, 18f)
            }
            ChatIcon.ModeShield -> {
                val shield = Path().apply {
                    moveTo(12f * u, 3f * u)
                    lineTo(19f * u, 6f * u)
                    lineTo(19f * u, 12f * u)
                    cubicTo(19f * u, 16.2f * u, 16f * u, 19.3f * u, 12f * u, 21f * u)
                    cubicTo(8f * u, 19.3f * u, 5f * u, 16.2f * u, 5f * u, 12f * u)
                    lineTo(5f * u, 6f * u)
                    close()
                }
                drawPath(shield, color, style = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
            ChatIcon.ModeBolt -> {
                val bolt = Path().apply {
                    moveTo(13f * u, 2.5f * u)
                    lineTo(5.5f * u, 13f * u)
                    lineTo(11.5f * u, 13f * u)
                    lineTo(10.5f * u, 21.5f * u)
                    lineTo(18.5f * u, 11f * u)
                    lineTo(12.5f * u, 11f * u)
                    close()
                }
                drawPath(bolt, color, style = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
            ChatIcon.ModePlan -> {
                val stroke = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
                val check1 = Path().apply {
                    moveTo(4.5f * u, 7f * u)
                    lineTo(6.5f * u, 9f * u)
                    lineTo(9.5f * u, 5.5f * u)
                }
                val check2 = Path().apply {
                    moveTo(4.5f * u, 13f * u)
                    lineTo(6.5f * u, 15f * u)
                    lineTo(9.5f * u, 11.5f * u)
                }
                drawPath(check1, color, style = stroke)
                drawPath(check2, color, style = stroke)
                line(12f, 7.5f, 20f, 7.5f)
                line(12f, 13.5f, 20f, 13.5f)
                drawCircle(color, 1.2f * u, Offset(6.5f * u, 18.5f * u))
                line(12f, 18.5f, 18.5f, 18.5f)
            }
            ChatIcon.Volume -> {
                val stroke = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
                val speaker = Path().apply {
                    moveTo(4f * u, 9.5f * u)
                    lineTo(8f * u, 9.5f * u)
                    lineTo(13f * u, 5.5f * u)
                    lineTo(13f * u, 18.5f * u)
                    lineTo(8f * u, 14.5f * u)
                    lineTo(4f * u, 14.5f * u)
                    close()
                }
                drawPath(speaker, color, style = stroke)
                drawArc(
                    color = color,
                    startAngle = -45f,
                    sweepAngle = 90f,
                    useCenter = false,
                    topLeft = Offset(13.5f * u, 8.5f * u),
                    size = Size(5f * u, 7f * u),
                    style = stroke,
                )
                drawArc(
                    color = color,
                    startAngle = -50f,
                    sweepAngle = 100f,
                    useCenter = false,
                    topLeft = Offset(14.5f * u, 5.5f * u),
                    size = Size(7.5f * u, 13f * u),
                    style = stroke,
                )
            }
            ChatIcon.Pin -> {
                line(12f, 17f, 12f, 22f)
                val pinHead = Path().apply {
                    moveTo(9f * u, 3f * u)
                    lineTo(15f * u, 3f * u)
                    lineTo(15f * u, 9f * u)
                    lineTo(18f * u, 13f * u)
                    lineTo(18f * u, 16f * u)
                    lineTo(6f * u, 16f * u)
                    lineTo(6f * u, 13f * u)
                    lineTo(9f * u, 9f * u)
                    close()
                }
                drawPath(pinHead, color, style = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
            ChatIcon.Queue -> {
                line(4f, 7f, 15f, 7f)
                line(4f, 12f, 13f, 12f)
                line(4f, 17f, 11f, 17f)
                line(18f, 12f, 18f, 20f)
                line(14f, 16f, 22f, 16f)
            }
        }
    }
}
