package dev.modex

import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.material3.LocalContentColor
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import java.util.concurrent.ConcurrentHashMap

internal enum class ChatIcon {
    New, Send, More, Close, ModelChoice, Folder, FolderPlus, Attach, File, Image, Phone, Computer, Cloud,
    Skill, Plugin, ChevronRight, ChevronDown, ChevronUp, Down, Stop, Error, Terminal, Settings, Activity,
    Archive, Restore, Fork, Delete, Edit, Copy, SelectText, Disconnect, Account,
    Mic, Search, Filter, Back, Forward, At, Check, Refresh, Preview, Annotate, Inspect, Undo, QrCode, Expand, Share, Wrap,
    ModeShield, ModeBolt, ModePlan, Volume, Pin, Queue,
}

private val chatIconCache = ConcurrentHashMap<ChatIcon, ImageVector>()
private val chatIconInk = SolidColor(Color.Black)

private fun buildChatIconVector(
    name: String,
    strokePaths: List<String> = emptyList(),
    filledPaths: List<String> = emptyList(),
): ImageVector {
    val builder = ImageVector.Builder(
        name = "Lucide.$name",
        defaultWidth = 24.dp,
        defaultHeight = 24.dp,
        viewportWidth = 24f,
        viewportHeight = 24f,
    )
    strokePaths.forEach { d ->
        builder.addPath(
            pathData = PathParser().parsePathString(d).toNodes(),
            fill = null,
            stroke = chatIconInk,
            strokeLineWidth = 1.85f,
            strokeLineCap = StrokeCap.Round,
            strokeLineJoin = StrokeJoin.Round,
        )
    }
    filledPaths.forEach { d ->
        builder.addPath(
            pathData = PathParser().parsePathString(d).toNodes(),
            fill = chatIconInk,
        )
    }
    return builder.build()
}

internal fun chatIconVector(icon: ChatIcon): ImageVector = chatIconCache.getOrPut(icon) {
    when (icon) {
        ChatIcon.New -> buildChatIconVector("New", strokePaths = listOf("M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7", "M18.375 2.625a1 1 0 0 1 3 3l-9.013 9.014a2 2 0 0 1-.853.505l-2.873.84a.5.5 0 0 1-.62-.62l.84-2.873a2 2 0 0 1 .506-.852z"))
        ChatIcon.Send -> buildChatIconVector("Send", strokePaths = listOf("m5 12 7-7 7 7", "M12 19V5"))
        ChatIcon.More -> buildChatIconVector("More", filledPaths = listOf("M11 12a1 1 0 1 0 2 0a1 1 0 1 0 -2 0", "M18 12a1 1 0 1 0 2 0a1 1 0 1 0 -2 0", "M4 12a1 1 0 1 0 2 0a1 1 0 1 0 -2 0"))
        ChatIcon.Close -> buildChatIconVector("Close", strokePaths = listOf("M18 6 6 18", "m6 6 12 12"))
        ChatIcon.ModelChoice -> buildChatIconVector("ModelChoice", strokePaths = listOf("M6 4h12a2 2 0 0 1 2 2v12a2 2 0 0 1 -2 2h-12a2 2 0 0 1 -2 -2v-12a2 2 0 0 1 2 -2Z", "M10 9h4a1 1 0 0 1 1 1v4a1 1 0 0 1 -1 1h-4a1 1 0 0 1 -1 -1v-4a1 1 0 0 1 1 -1Z", "M15 2v2", "M15 20v2", "M2 15h2", "M2 9h2", "M20 15h2", "M20 9h2", "M9 2v2", "M9 20v2"))
        ChatIcon.Folder -> buildChatIconVector("Folder", strokePaths = listOf("M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"))
        ChatIcon.FolderPlus -> buildChatIconVector("FolderPlus", strokePaths = listOf("M12 10v6", "M9 13h6", "M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"))
        ChatIcon.Attach -> buildChatIconVector("Attach", strokePaths = listOf("M5 12h14", "M12 5v14"))
        ChatIcon.File -> buildChatIconVector("File", strokePaths = listOf("M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z", "M14 2v4a2 2 0 0 0 2 2h4", "M10 9H8", "M16 13H8", "M16 17H8"))
        ChatIcon.Image -> buildChatIconVector("Image", strokePaths = listOf("M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1 -2 2h-14a2 2 0 0 1 -2 -2v-14a2 2 0 0 1 2 -2Z", "M7 9a2 2 0 1 0 4 0a2 2 0 1 0 -4 0", "m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"))
        ChatIcon.Phone -> buildChatIconVector("Phone", strokePaths = listOf("M7 2h10a2 2 0 0 1 2 2v16a2 2 0 0 1 -2 2h-10a2 2 0 0 1 -2 -2v-16a2 2 0 0 1 2 -2Z", "M12 18h.01"))
        ChatIcon.Computer -> buildChatIconVector("Computer", strokePaths = listOf("M4 3h16a2 2 0 0 1 2 2v10a2 2 0 0 1 -2 2h-16a2 2 0 0 1 -2 -2v-10a2 2 0 0 1 2 -2Z", "M8 21L16 21", "M12 17L12 21"))
        ChatIcon.Cloud -> buildChatIconVector("Cloud", strokePaths = listOf("M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z"))
        ChatIcon.Skill -> buildChatIconVector("Skill", strokePaths = listOf("M12 7v14", "M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"))
        ChatIcon.Plugin -> buildChatIconVector("Plugin", strokePaths = listOf("M12 22v-5", "M9 8V2", "M15 8V2", "M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"))
        ChatIcon.ChevronRight -> buildChatIconVector("ChevronRight", strokePaths = listOf("m9 18 6-6-6-6"))
        ChatIcon.ChevronDown -> buildChatIconVector("ChevronDown", strokePaths = listOf("m6 9 6 6 6-6"))
        ChatIcon.ChevronUp -> buildChatIconVector("ChevronUp", strokePaths = listOf("m18 15-6-6-6 6"))
        ChatIcon.Down -> buildChatIconVector("Down", strokePaths = listOf("M12 5v14", "m19 12-7 7-7-7"))
        ChatIcon.Stop -> buildChatIconVector("Stop", filledPaths = listOf("M8.7 6.5h6.6a2.2 2.2 0 0 1 2.2 2.2v6.6a2.2 2.2 0 0 1 -2.2 2.2h-6.6a2.2 2.2 0 0 1 -2.2 -2.2v-6.6a2.2 2.2 0 0 1 2.2 -2.2Z"))
        ChatIcon.Error -> buildChatIconVector("Error", strokePaths = listOf("M2 12a10 10 0 1 0 20 0a10 10 0 1 0 -20 0", "M12 8L12 12", "M12 16L12.01 16"))
        ChatIcon.Terminal -> buildChatIconVector("Terminal", strokePaths = listOf("m7 11 2-2-2-2", "M11 13h4", "M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1 -2 2h-14a2 2 0 0 1 -2 -2v-14a2 2 0 0 1 2 -2Z"))
        ChatIcon.Settings -> buildChatIconVector("Settings", strokePaths = listOf("M21 4L14 4", "M10 4L3 4", "M21 12L12 12", "M8 12L3 12", "M21 20L16 20", "M12 20L3 20", "M14 2L14 6", "M8 10L8 14", "M16 18L16 22"))
        ChatIcon.Activity -> buildChatIconVector("Activity", strokePaths = listOf("M22 12h-2.48a2 2 0 0 0-1.93 1.46l-2.35 8.36a.25.25 0 0 1-.48 0L9.24 2.18a.25.25 0 0 0-.48 0l-2.35 8.36A2 2 0 0 1 4.49 12H2"))
        ChatIcon.Archive -> buildChatIconVector("Archive", strokePaths = listOf("M3 3h18a1 1 0 0 1 1 1v3a1 1 0 0 1 -1 1h-18a1 1 0 0 1 -1 -1v-3a1 1 0 0 1 1 -1Z", "M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8", "M10 12h4"))
        ChatIcon.Restore -> buildChatIconVector("Restore", strokePaths = listOf("M3 3h18a1 1 0 0 1 1 1v3a1 1 0 0 1 -1 1h-18a1 1 0 0 1 -1 -1v-3a1 1 0 0 1 1 -1Z", "M4 8v11a2 2 0 0 0 2 2h2", "M20 8v11a2 2 0 0 1-2 2h-2", "m9 15 3-3 3 3", "M12 12v9"))
        ChatIcon.Fork -> buildChatIconVector("Fork", strokePaths = listOf("M9 18a3 3 0 1 0 6 0a3 3 0 1 0 -6 0", "M3 6a3 3 0 1 0 6 0a3 3 0 1 0 -6 0", "M15 6a3 3 0 1 0 6 0a3 3 0 1 0 -6 0", "M18 9v2c0 .6-.4 1-1 1H7c-.6 0-1-.4-1-1V9", "M12 12v3"))
        ChatIcon.Delete -> buildChatIconVector("Delete", strokePaths = listOf("M3 6h18", "M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6", "M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2", "M10 11L10 17", "M14 11L14 17"))
        ChatIcon.Edit -> buildChatIconVector("Edit", strokePaths = listOf("M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z", "m15 5 4 4"))
        ChatIcon.Copy -> buildChatIconVector("Copy", strokePaths = listOf("M10 8h10a2 2 0 0 1 2 2v10a2 2 0 0 1 -2 2h-10a2 2 0 0 1 -2 -2v-10a2 2 0 0 1 2 -2Z", "M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"))
        ChatIcon.SelectText -> buildChatIconVector("SelectText", strokePaths = listOf("M5 3a2 2 0 0 0-2 2", "M19 3a2 2 0 0 1 2 2", "M21 19a2 2 0 0 1-2 2", "M5 21a2 2 0 0 1-2-2", "M9 3h1", "M9 21h1", "M14 3h1", "M14 21h1", "M3 9v1", "M21 9v1", "M3 14v1", "M21 14v1", "M7 8L15 8", "M7 12L17 12", "M7 16L13 16"))
        ChatIcon.Disconnect -> buildChatIconVector("Disconnect", strokePaths = listOf("M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4", "M16 17L21 12L16 7", "M21 12L9 12"))
        ChatIcon.Account -> buildChatIconVector("Account", strokePaths = listOf("M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2", "M8 7a4 4 0 1 0 8 0a4 4 0 1 0 -8 0"))
        ChatIcon.Mic -> buildChatIconVector("Mic", strokePaths = listOf("M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z", "M19 10v2a7 7 0 0 1-14 0v-2", "M12 19L12 22"))
        ChatIcon.Search -> buildChatIconVector("Search", strokePaths = listOf("M3 11a8 8 0 1 0 16 0a8 8 0 1 0 -16 0", "m21 21-4.3-4.3"))
        ChatIcon.Filter -> buildChatIconVector("Filter", strokePaths = listOf("M3 6h18", "M7 12h10", "M10 18h4"))
        ChatIcon.Back -> buildChatIconVector("Back", strokePaths = listOf("m15 18-6-6 6-6"))
        ChatIcon.Forward -> buildChatIconVector("Forward", strokePaths = listOf("m9 18 6-6-6-6"))
        ChatIcon.At -> buildChatIconVector("At", strokePaths = listOf("M8 12a4 4 0 1 0 8 0a4 4 0 1 0 -8 0", "M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8"))
        ChatIcon.Check -> buildChatIconVector("Check", strokePaths = listOf("M20 6 9 17l-5-5"))
        ChatIcon.Refresh -> buildChatIconVector("Refresh", strokePaths = listOf("M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8", "M21 3v5h-5", "M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16", "M8 16H3v5"))
        ChatIcon.Preview -> buildChatIconVector("Preview", strokePaths = listOf("M4 4h16a2 2 0 0 1 2 2v12a2 2 0 0 1 -2 2h-16a2 2 0 0 1 -2 -2v-12a2 2 0 0 1 2 -2Z", "M10 4v4", "M2 8h20", "M6 4v4"))
        ChatIcon.Annotate -> buildChatIconVector("Annotate", strokePaths = listOf("M15.707 21.293a1 1 0 0 1-1.414 0l-1.586-1.586a1 1 0 0 1 0-1.414l5.586-5.586a1 1 0 0 1 1.414 0l1.586 1.586a1 1 0 0 1 0 1.414z", "m18 13-1.375-6.874a1 1 0 0 0-.746-.776L3.235 2.028a1 1 0 0 0-1.207 1.207L5.35 15.879a1 1 0 0 0 .776.746L13 18", "m2.3 2.3 7.286 7.286", "M9 11a2 2 0 1 0 4 0a2 2 0 1 0 -4 0"))
        ChatIcon.Inspect -> buildChatIconVector("Inspect", strokePaths = listOf("M12.034 12.681a.498.498 0 0 1 .647-.647l9 3.5a.5.5 0 0 1-.033.943l-3.444 1.068a1 1 0 0 0-.66.66l-1.067 3.443a.5.5 0 0 1-.943.033z", "M21 11V5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h6"))
        ChatIcon.Undo -> buildChatIconVector("Undo", strokePaths = listOf("M9 14 4 9l5-5", "M4 9h10.5a5.5 5.5 0 0 1 5.5 5.5a5.5 5.5 0 0 1-5.5 5.5H11"))
        ChatIcon.QrCode -> buildChatIconVector("QrCode", strokePaths = listOf("M4 3h3a1 1 0 0 1 1 1v3a1 1 0 0 1 -1 1h-3a1 1 0 0 1 -1 -1v-3a1 1 0 0 1 1 -1Z", "M17 3h3a1 1 0 0 1 1 1v3a1 1 0 0 1 -1 1h-3a1 1 0 0 1 -1 -1v-3a1 1 0 0 1 1 -1Z", "M4 16h3a1 1 0 0 1 1 1v3a1 1 0 0 1 -1 1h-3a1 1 0 0 1 -1 -1v-3a1 1 0 0 1 1 -1Z", "M21 16h-3a2 2 0 0 0-2 2v3", "M21 21v.01", "M12 7v3a2 2 0 0 1-2 2H7", "M3 12h.01", "M12 3h.01", "M12 16v.01", "M16 12h1", "M21 12v.01", "M12 21v-1"))
        ChatIcon.Expand -> buildChatIconVector("Expand", strokePaths = listOf("M15 3L21 3L21 9", "M9 21L3 21L3 15", "M21 3L14 10", "M3 21L10 14"))
        ChatIcon.Share -> buildChatIconVector("Share", strokePaths = listOf("M15 5a3 3 0 1 0 6 0a3 3 0 1 0 -6 0", "M3 12a3 3 0 1 0 6 0a3 3 0 1 0 -6 0", "M15 19a3 3 0 1 0 6 0a3 3 0 1 0 -6 0", "M8.59 13.51L15.42 17.49", "M15.41 6.51L8.59 10.49"))
        ChatIcon.Wrap -> buildChatIconVector("Wrap", strokePaths = listOf("M3 6L21 6", "M3 12h15a3 3 0 1 1 0 6h-4", "M16 16L14 18L16 20", "M3 18L10 18"))
        ChatIcon.ModeShield -> buildChatIconVector("ModeShield", strokePaths = listOf("M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"))
        ChatIcon.ModeBolt -> buildChatIconVector("ModeBolt", strokePaths = listOf("M4 14a1 1 0 0 1-.78-1.63l9.9-10.2a.5.5 0 0 1 .86.46l-1.92 6.02A1 1 0 0 0 13 10h7a1 1 0 0 1 .78 1.63l-9.9 10.2a.5.5 0 0 1-.86-.46l1.92-6.02A1 1 0 0 0 11 14z"))
        ChatIcon.ModePlan -> buildChatIconVector("ModePlan", strokePaths = listOf("m3 17 2 2 4-4", "m3 7 2 2 4-4", "M13 6h8", "M13 12h8", "M13 18h8"))
        ChatIcon.Volume -> buildChatIconVector("Volume", strokePaths = listOf("M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z", "M16 9a5 5 0 0 1 0 6", "M19.364 18.364a9 9 0 0 0 0-12.728"))
        ChatIcon.Pin -> buildChatIconVector("Pin", strokePaths = listOf("M12 17v5", "M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"))
        ChatIcon.Queue -> buildChatIconVector("Queue", strokePaths = listOf("M11 12H3", "M16 6H3", "M16 18H3", "M18 9v6", "M21 12h-6"))
    }
}

@Composable
internal fun ChatGlyph(
    icon: ChatIcon,
    description: String? = null,
    color: Color = LocalContentColor.current,
    glyphSize: Dp = 20.dp,
) {
    Icon(
        imageVector = chatIconVector(icon),
        contentDescription = description,
        tint = color,
        modifier = Modifier.size(glyphSize),
    )
}
