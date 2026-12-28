package dev.modex

import androidx.core.content.edit

import android.content.Context
import android.content.SharedPreferences
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Fill
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.cos
import kotlin.math.sin
import org.json.JSONArray
import org.json.JSONObject

internal const val BOOKMARKS_PREFS_NAME = "modex-message-bookmarks"
internal const val BOOKMARKS_PREFS_KEY = "bookmarks_by_host_json"
internal const val MAX_BOOKMARKS_PER_HOST = 200
internal const val MAX_BOOKMARK_PREVIEW_CHARS = 240

internal data class MessageBookmark(
    val hostKey: String,
    val threadId: String,
    val messageId: String,
    val role: String,
    val preview: String,
    val createdAtMs: Long,
)

internal interface KeyValueStorage {
    fun getString(key: String, defaultValue: String? = null): String?
    fun putString(key: String, value: String)
    fun remove(key: String)
}

internal class SharedPreferencesKeyValueStorage(
    private val prefs: SharedPreferences,
) : KeyValueStorage {
    override fun getString(key: String, defaultValue: String?): String? =
        prefs.getString(key, defaultValue)

    override fun putString(key: String, value: String) {
        prefs.edit { putString(key, value) }
    }

    override fun remove(key: String) {
        prefs.edit { remove(key) }
    }
}

private val bookmarkWhitespaceRegex = Regex("\\s+")

internal fun formatBookmarkPreview(
    raw: String,
    maxCodePoints: Int = MAX_BOOKMARK_PREVIEW_CHARS,
): String {
    val collapsed = raw.trim().replace(bookmarkWhitespaceRegex, " ")
    if (collapsed.isEmpty()) return ""
    val limit = maxCodePoints.coerceAtLeast(1)
    if (collapsed.codePointCount(0, collapsed.length) <= limit) return collapsed
    var cut = truncateCodePoints(collapsed, (limit - 1).coerceAtLeast(1)).length
    // Avoid leaving a trailing combining diacritic detached from its base character.
    while (cut > 0 && cut < collapsed.length && collapsed[cut] in '\u0300'..'\u036f') {
        cut = collapsed.offsetByCodePoints(cut, -1)
    }
    return collapsed.substring(0, cut).trimEnd() + "…"
}

private fun bookmarkKey(threadId: String, messageId: String): String =
    "${threadId.length}:$threadId:${messageId}"

internal fun encodeBookmarksByHostJson(
    data: Map<String, List<MessageBookmark>>,
    maxPerHost: Int = MAX_BOOKMARKS_PER_HOST,
): String {
    val cap = maxPerHost.coerceAtLeast(1)
    val root = JSONObject()
    data.forEach { (hostKey, items) ->
        val cleanHost = hostKey.trim()
        if (cleanHost.isEmpty() || items.isEmpty()) return@forEach
        val seen = HashSet<String>()
        val sanitized = items
            .asSequence()
            .filter { it.threadId.isNotBlank() && it.messageId.isNotBlank() }
            .sortedByDescending { it.createdAtMs.coerceAtLeast(0L) }
            .filter { seen.add(bookmarkKey(it.threadId.trim(), it.messageId.trim())) }
            .take(cap)
            .toList()
        if (sanitized.isEmpty()) return@forEach
        val arr = JSONArray()
        sanitized.forEach { b ->
            arr.put(
                JSONObject()
                    .put("threadId", b.threadId.trim())
                    .put("messageId", b.messageId.trim())
                    .put("role", b.role.trim().take(64))
                    .put("preview", formatBookmarkPreview(b.preview))
                    .put("createdAtMs", b.createdAtMs.coerceAtLeast(0L)),
            )
        }
        root.put(cleanHost, arr)
    }
    return root.toString()
}

internal fun decodeBookmarksByHostJson(
    raw: String?,
    maxPerHost: Int = MAX_BOOKMARKS_PER_HOST,
): Map<String, List<MessageBookmark>> {
    if (raw.isNullOrBlank()) return emptyMap()
    val cap = maxPerHost.coerceAtLeast(1)
    return runCatching {
        val root = JSONObject(raw)
        val out = LinkedHashMap<String, List<MessageBookmark>>()
        val keys = root.keys()
        while (keys.hasNext()) {
            val hostKey = keys.next().trim()
            if (hostKey.isEmpty()) continue
            val arr = root.optJSONArray(hostKey) ?: continue
            val parsed = ArrayList<MessageBookmark>(minOf(arr.length(), cap))
            for (i in 0 until arr.length()) {
                val obj = arr.optJSONObject(i) ?: continue
                val threadId = (obj.opt("threadId") as? String)?.trim().orEmpty()
                val messageId = (obj.opt("messageId") as? String)?.trim().orEmpty()
                if (threadId.isEmpty() || messageId.isEmpty()) continue
                val role = (obj.opt("role") as? String)?.trim().orEmpty().take(64)
                val preview = formatBookmarkPreview((obj.opt("preview") as? String).orEmpty())
                val createdAtMs = ((obj.opt("createdAtMs") as? Number)?.toLong() ?: 0L).coerceAtLeast(0L)
                parsed += MessageBookmark(
                    hostKey = hostKey,
                    threadId = threadId,
                    messageId = messageId,
                    role = role,
                    preview = preview,
                    createdAtMs = createdAtMs,
                )
            }
            val seen = HashSet<String>()
            val cleaned = parsed
                .sortedByDescending { it.createdAtMs }
                .filter { seen.add(bookmarkKey(it.threadId, it.messageId)) }
                .take(cap)
            if (cleaned.isNotEmpty()) {
                out[hostKey] = cleaned
            }
        }
        out
    }.getOrDefault(emptyMap())
}

internal class MessageBookmarkStore(
    private val storage: KeyValueStorage,
    private val maxPerHost: Int = MAX_BOOKMARKS_PER_HOST,
) {
    constructor(
        context: Context,
        prefsName: String = BOOKMARKS_PREFS_NAME,
        maxPerHost: Int = MAX_BOOKMARKS_PER_HOST,
    ) : this(
        storage = SharedPreferencesKeyValueStorage(
            context.getSharedPreferences(prefsName, Context.MODE_PRIVATE),
        ),
        maxPerHost = maxPerHost,
    )

    private val cap = maxPerHost.coerceAtLeast(1)
    private var byHost: LinkedHashMap<String, List<MessageBookmark>> =
        LinkedHashMap(decodeBookmarksByHostJson(storage.getString(BOOKMARKS_PREFS_KEY), cap))

    var version by mutableIntStateOf(0)
        private set

    private fun persist() {
        storage.putString(BOOKMARKS_PREFS_KEY, encodeBookmarksByHostJson(byHost, cap))
        version++
    }

    /**
     * Toggles bookmark state for a message. Returns `true` when added, `false` when removed
     * or when any identifier is blank.
     */
    fun toggle(
        hostKey: String,
        threadId: String,
        messageId: String,
        role: String,
        preview: String,
        nowMs: Long = System.currentTimeMillis(),
    ): Boolean {
        val cleanHost = hostKey.trim()
        val cleanThread = threadId.trim()
        val cleanMessage = messageId.trim()
        if (cleanHost.isEmpty() || cleanThread.isEmpty() || cleanMessage.isEmpty()) return false

        val current = byHost[cleanHost].orEmpty()
        val existingIdx = current.indexOfFirst {
            it.threadId == cleanThread && it.messageId == cleanMessage
        }
        if (existingIdx >= 0) {
            val next = current.toMutableList().apply { removeAt(existingIdx) }
            if (next.isEmpty()) byHost.remove(cleanHost) else byHost[cleanHost] = next
            persist()
            return false
        }

        val entry = MessageBookmark(
            hostKey = cleanHost,
            threadId = cleanThread,
            messageId = cleanMessage,
            role = role.trim().take(64),
            preview = formatBookmarkPreview(preview),
            createdAtMs = nowMs.coerceAtLeast(0L),
        )
        // Prepend before stable descending sort so equal-timestamp inserts stay newest-first.
        val next = (listOf(entry) + current)
            .sortedByDescending { it.createdAtMs }
            .take(cap)
        byHost[cleanHost] = next
        persist()
        return true
    }

    fun remove(hostKey: String, threadId: String, messageId: String): Boolean {
        val cleanHost = hostKey.trim()
        val cleanThread = threadId.trim()
        val cleanMessage = messageId.trim()
        if (cleanHost.isEmpty() || cleanThread.isEmpty() || cleanMessage.isEmpty()) return false
        val current = byHost[cleanHost] ?: return false
        val next = current.filterNot { it.threadId == cleanThread && it.messageId == cleanMessage }
        if (next.size == current.size) return false
        if (next.isEmpty()) byHost.remove(cleanHost) else byHost[cleanHost] = next
        persist()
        return true
    }

    fun isBookmarked(hostKey: String, threadId: String, messageId: String): Boolean {
        val cleanHost = hostKey.trim()
        val cleanThread = threadId.trim()
        val cleanMessage = messageId.trim()
        if (cleanHost.isEmpty() || cleanThread.isEmpty() || cleanMessage.isEmpty()) return false
        return byHost[cleanHost]?.any {
            it.threadId == cleanThread && it.messageId == cleanMessage
        } == true
    }

    fun listForThread(hostKey: String, threadId: String): List<MessageBookmark> {
        val cleanHost = hostKey.trim()
        val cleanThread = threadId.trim()
        if (cleanHost.isEmpty() || cleanThread.isEmpty()) return emptyList()
        return byHost[cleanHost].orEmpty().filter { it.threadId == cleanThread }
    }

    fun listForHost(hostKey: String): List<MessageBookmark> {
        val cleanHost = hostKey.trim()
        if (cleanHost.isEmpty()) return emptyList()
        return byHost[cleanHost].orEmpty().toList()
    }

    fun pruneThread(hostKey: String, threadId: String): Int {
        val cleanHost = hostKey.trim()
        val cleanThread = threadId.trim()
        if (cleanHost.isEmpty() || cleanThread.isEmpty()) return 0
        val current = byHost[cleanHost] ?: return 0
        val next = current.filterNot { it.threadId == cleanThread }
        val removed = current.size - next.size
        if (removed == 0) return 0
        if (next.isEmpty()) byHost.remove(cleanHost) else byHost[cleanHost] = next
        persist()
        return removed
    }

    fun pruneHost(hostKey: String): Int {
        val cleanHost = hostKey.trim()
        if (cleanHost.isEmpty()) return 0
        val removed = byHost.remove(cleanHost)?.size ?: 0
        if (removed > 0) persist()
        return removed
    }
}

internal fun formatBookmarkTimestamp(
    createdAtMs: Long,
    nowMs: Long = System.currentTimeMillis(),
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    if (createdAtMs <= 0L) return ""
    val diffMs = (nowMs - createdAtMs).coerceAtLeast(0L)
    val mins = diffMs / 60_000L
    val hours = diffMs / 3_600_000L
    val days = diffMs / 86_400_000L
    return when {
        mins < 1L -> trNow("Just now", "Vừa xong", lang)
        mins < 60L -> trNow("${mins}m ago", "$mins phút trước", lang)
        hours < 24L -> trNow("${hours}h ago", "$hours giờ trước", lang)
        days == 1L -> trNow("Yesterday", "Hôm qua", lang)
        else -> {
            val pattern = if (lang == ResolvedLanguage.VI) "d/M" else "MMM d"
            val locale = if (lang == ResolvedLanguage.VI) Locale.forLanguageTag("vi-VN") else Locale.US
            SimpleDateFormat(pattern, locale).format(Date(createdAtMs))
        }
    }
}

@Composable
internal fun BookmarkStarGlyph(
    filled: Boolean,
    color: Color,
    glyphSize: Dp = 18.dp,
    description: String? = null,
) {
    Canvas(
        Modifier
            .size(glyphSize)
            .semantics { if (description != null) contentDescription = description },
    ) {
        val cx = size.width / 2f
        val cy = size.height / 2f
        val outerR = size.minDimension * 0.44f
        val innerR = outerR * 0.45f
        val path = Path()
        for (i in 0 until 10) {
            val radius = if (i % 2 == 0) outerR else innerR
            val angle = Math.toRadians((-90.0 + i * 36.0))
            val x = cx + (radius * cos(angle)).toFloat()
            val y = cy + (radius * sin(angle)).toFloat()
            if (i == 0) path.moveTo(x, y) else path.lineTo(x, y)
        }
        path.close()
        if (filled) {
            drawPath(path, color = color, style = Fill)
        }
        drawPath(
            path,
            color = color,
            style = Stroke(
                width = (size.width / 24f) * 1.7f,
                cap = StrokeCap.Round,
                join = StrokeJoin.Round,
            ),
        )
    }
}

@Composable
internal fun SavedMessagesSheet(
    bookmarks: List<MessageBookmark>,
    onJump: (MessageBookmark) -> Unit,
    onRemove: (MessageBookmark) -> Unit,
    onDismiss: () -> Unit,
    threadTitle: String = "",
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val nowMs = remember(bookmarks) { System.currentTimeMillis() }

    ModexBottomSheet(
        title = tr("Saved messages", "Tin nhắn đã lưu"),
        onDismiss = onDismiss,
    ) {
        if (threadTitle.isNotBlank()) {
            Text(
                threadTitle,
                style = MaterialTheme.typography.labelSmall,
                color = palette.subtext,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.padding(horizontal = 4.dp),
            )
        }

        if (bookmarks.isEmpty()) {
            ModexGlassCard(
                shape = RoundedCornerShape(16.dp),
                baseColor = if (palette.isDark) palette.surface else palette.mantle,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    BookmarkStarGlyph(filled = false, color = palette.subtext, glyphSize = 20.dp)
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            tr("No saved messages yet", "Chưa có tin nhắn đã lưu"),
                            style = MaterialTheme.typography.titleSmall,
                            color = palette.text,
                        )
                        Text(
                            tr(
                                "Long-press any message in this chat and choose Save to bookmark it here.",
                                "Nhấn giữ tin nhắn trong hội thoại rồi chọn Lưu để ghim vào đây.",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                }
            }
        } else {
            ModexGlassCard(
                shape = RoundedCornerShape(16.dp),
                baseColor = if (palette.isDark) palette.surface else palette.mantle,
                modifier = Modifier.fillMaxWidth(),
            ) {
                LazyColumn(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 420.dp),
                    contentPadding = PaddingValues(vertical = 2.dp),
                ) {
                    itemsIndexed(
                        items = bookmarks,
                        key = { _, item -> "${item.threadId}:${item.messageId}" },
                    ) { index, bookmark ->
                        if (index > 0) {
                            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                        }
                        val rowInteraction = remember(bookmark.threadId, bookmark.messageId) {
                            MutableInteractionSource()
                        }
                        val rowPressed by rowInteraction.collectModexPressedAsState()
                        val roleLabel = chatRoleDisplayLabel(bookmark.role, lang)
                        val timestamp = formatBookmarkTimestamp(bookmark.createdAtMs, nowMs, lang)
                        val removeInteraction = remember(bookmark.threadId, bookmark.messageId) {
                            MutableInteractionSource()
                        }
                        val removePressed by removeInteraction.collectModexPressedAsState()
                        val removeDesc = tr("Remove saved message", "Bỏ lưu tin nhắn")
                        val jumpDesc = "$roleLabel: ${bookmark.preview}"

                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 56.dp)
                                .background(
                                    if (rowPressed) palette.overlay.copy(alpha = 0.22f) else Color.Transparent,
                                )
                                .clickable(
                                    interactionSource = rowInteraction,
                                    indication = null,
                                    role = Role.Button,
                                    onClick = { onJump(bookmark) },
                                )
                                .padding(start = 14.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Column(
                                modifier = Modifier
                                    .weight(1f)
                                    .semantics { contentDescription = jumpDesc },
                                verticalArrangement = Arrangement.spacedBy(3.dp),
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        roleLabel,
                                        style = MaterialTheme.typography.labelSmall,
                                        fontWeight = FontWeight.SemiBold,
                                        color = if (bookmark.role == "You") palette.accent else palette.subtext,
                                        maxLines = 1,
                                        softWrap = false,
                                    )
                                    if (timestamp.isNotEmpty()) {
                                        Text(
                                            timestamp,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = palette.subtext.copy(alpha = 0.8f),
                                            maxLines = 1,
                                            softWrap = false,
                                        )
                                    }
                                }
                                Text(
                                    bookmark.preview.ifBlank { tr("(Empty message)", "(Tin nhắn trống)") },
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.text,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            Box(
                                modifier = Modifier
                                    .size(48.dp)
                                    .clip(CircleShape)
                                    .background(
                                        if (removePressed) palette.overlay.copy(alpha = 0.25f) else Color.Transparent,
                                    )
                                    .clickable(
                                        interactionSource = removeInteraction,
                                        indication = null,
                                        role = Role.Button,
                                        onClick = { onRemove(bookmark) },
                                    )
                                    .semantics { contentDescription = removeDesc },
                                contentAlignment = Alignment.Center,
                            ) {
                                BookmarkStarGlyph(
                                    filled = true,
                                    color = palette.warning,
                                    glyphSize = 18.dp,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
