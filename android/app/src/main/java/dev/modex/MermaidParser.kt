package dev.modex

import java.util.Locale
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min

internal const val MERMAID_MAX_SOURCE_CHARS = 32_768
internal const val MERMAID_MAX_LINES = 600
internal const val MERMAID_MAX_NODES = 120
internal const val MERMAID_MAX_PARTICIPANTS = 60
internal const val MERMAID_MAX_EDGES = 300
internal const val MERMAID_MAX_DEPTH = 12
internal const val MERMAID_MAX_LABEL_CHARS = 160
internal const val MERMAID_MAX_MEMBERS_PER_BOX = 40

internal enum class MermaidDiagramKind(val displayName: String) {
    FLOWCHART("Flowchart"),
    SEQUENCE("Sequence"),
    STATE("State"),
    CLASS("Class"),
    ER("ER"),
}

internal sealed class MermaidParseResult {
    data class Success(val scene: MermaidScene) : MermaidParseResult()
    data class Failure(val reason: String, val kind: MermaidDiagramKind? = null) : MermaidParseResult()
}

internal data class MermaidPoint(val x: Float, val y: Float)

internal enum class MermaidNodeShape {
    RECT,
    ROUND,
    STADIUM,
    SUBROUTINE,
    DATABASE,
    CIRCLE,
    DIAMOND,
    HEXAGON,
    PARALLELOGRAM,
    ASYMMETRIC,
    STATE_START,
    STATE_END,
    STATE_BAR,
    CLASS_BOX,
    ER_ENTITY,
    ACTOR,
    PARTICIPANT,
}

internal enum class MermaidArrowHead {
    NONE,
    TRIANGLE,
    OPEN,
    CROSS,
    HOLLOW_TRIANGLE,
    FILLED_DIAMOND,
    HOLLOW_DIAMOND,
    ER_ONE,
    ER_ZERO_OR_ONE,
    ER_MANY,
    ER_ZERO_OR_MANY,
}

internal enum class MermaidStrokeStyle {
    SOLID,
    DASHED,
    THICK,
}

internal enum class MermaidColorTone {
    DEFAULT,
    ACCENT,
    SUBTLE,
    MUTED,
    SUCCESS,
    WARNING,
    DANGER,
    SPECIAL,
}

internal data class MermaidGroupDivider(
    val y: Float,
    val label: String = "",
)

internal data class MermaidGroup(
    val id: String,
    val label: String,
    val x: Float,
    val y: Float,
    val width: Float,
    val height: Float,
    val depth: Int = 0,
    val kindLabel: String = "",
    val dividers: List<MermaidGroupDivider> = emptyList(),
    val tone: MermaidColorTone = MermaidColorTone.SUBTLE,
)

internal data class MermaidActivation(
    val topY: Float,
    val bottomY: Float,
    val depth: Int = 0,
)

internal data class MermaidLifeline(
    val id: String,
    val x: Float,
    val topY: Float,
    val bottomY: Float,
    val activations: List<MermaidActivation> = emptyList(),
)

internal data class MermaidNode(
    val id: String,
    val label: String,
    val x: Float,
    val y: Float,
    val width: Float,
    val height: Float,
    val shape: MermaidNodeShape = MermaidNodeShape.RECT,
    val stereotype: String = "",
    val fields: List<String> = emptyList(),
    val methods: List<String> = emptyList(),
    val headerHeight: Float = 0f,
    val sectionSplitY: Float = 0f,
    val tone: MermaidColorTone = MermaidColorTone.DEFAULT,
)

internal data class MermaidNote(
    val text: String,
    val x: Float,
    val y: Float,
    val width: Float,
    val height: Float,
)

internal data class MermaidEdge(
    val fromId: String,
    val toId: String,
    val points: List<MermaidPoint>,
    val stroke: MermaidStrokeStyle = MermaidStrokeStyle.SOLID,
    val startHead: MermaidArrowHead = MermaidArrowHead.NONE,
    val endHead: MermaidArrowHead = MermaidArrowHead.TRIANGLE,
    val label: String = "",
    val labelX: Float = 0f,
    val labelY: Float = 0f,
    val isSelfLoop: Boolean = false,
    val isBackEdge: Boolean = false,
    val tone: MermaidColorTone = MermaidColorTone.DEFAULT,
)

internal data class MermaidScene(
    val kind: MermaidDiagramKind,
    val width: Float,
    val height: Float,
    val groups: List<MermaidGroup> = emptyList(),
    val lifelines: List<MermaidLifeline> = emptyList(),
    val nodes: List<MermaidNode> = emptyList(),
    val edges: List<MermaidEdge> = emptyList(),
    val notes: List<MermaidNote> = emptyList(),
)

private enum class GraphDirection { TD, BT, LR, RL }

private class MermaidAbortException(val reason: String, val kind: MermaidDiagramKind? = null) : RuntimeException(reason)

internal fun detectMermaidKind(source: String): MermaidDiagramKind? {
    val body = stripFrontmatterAndComments(source) ?: return null
    val first = body.firstOrNull { it.isNotBlank() }?.trim() ?: return null
    return classifyHeader(first)?.first
}

internal fun parseMermaid(source: String): MermaidParseResult {
    if (source.length > MERMAID_MAX_SOURCE_CHARS) {
        return MermaidParseResult.Failure("Diagram source exceeds ${MERMAID_MAX_SOURCE_CHARS / 1024} KB limit")
    }
    if (source.isBlank()) {
        return MermaidParseResult.Failure("Empty diagram")
    }
    val rawLines = source.replace("\r\n", "\n").replace('\r', '\n').split('\n')
    if (rawLines.size > MERMAID_MAX_LINES) {
        return MermaidParseResult.Failure("Diagram exceeds $MERMAID_MAX_LINES lines")
    }
    val cleaned = stripFrontmatterAndComments(source)
        ?: return MermaidParseResult.Failure("Unclosed frontmatter block")
    val nonEmpty = cleaned.map { it.trim() }.filter { it.isNotEmpty() }
    if (nonEmpty.isEmpty()) {
        return MermaidParseResult.Failure("Empty diagram")
    }
    val header = nonEmpty.first()
    val classified = classifyHeader(header)
        ?: return MermaidParseResult.Failure("Unsupported or unrecognized Mermaid diagram header")
    val (kind, direction) = classified
    val bodyLines = nonEmpty.drop(1)
    if (bodyLines.isEmpty()) {
        return MermaidParseResult.Failure("Diagram has no content yet", kind)
    }
    return try {
        val scene = when (kind) {
            MermaidDiagramKind.FLOWCHART -> parseFlowchart(bodyLines, direction)
            MermaidDiagramKind.SEQUENCE -> parseSequenceDiagram(bodyLines)
            MermaidDiagramKind.STATE -> parseStateDiagram(bodyLines)
            MermaidDiagramKind.CLASS -> parseClassDiagram(bodyLines)
            MermaidDiagramKind.ER -> parseErDiagram(bodyLines)
        }
        if (!isSceneFinite(scene)) {
            MermaidParseResult.Failure("Diagram layout produced invalid geometry", kind)
        } else {
            MermaidParseResult.Success(scene)
        }
    } catch (e: MermaidAbortException) {
        MermaidParseResult.Failure(e.reason, e.kind ?: kind)
    }
}

private fun isSceneFinite(scene: MermaidScene): Boolean {
    fun ok(v: Float): Boolean = v.isFinite()
    if (!ok(scene.width) || !ok(scene.height) || scene.width <= 0f || scene.height <= 0f) return false
    if (scene.groups.any { !ok(it.x) || !ok(it.y) || !ok(it.width) || !ok(it.height) }) return false
    if (scene.lifelines.any { !ok(it.x) || !ok(it.topY) || !ok(it.bottomY) }) return false
    if (scene.nodes.any { !ok(it.x) || !ok(it.y) || !ok(it.width) || !ok(it.height) }) return false
    if (scene.notes.any { !ok(it.x) || !ok(it.y) || !ok(it.width) || !ok(it.height) }) return false
    for (edge in scene.edges) {
        if (!ok(edge.labelX) || !ok(edge.labelY)) return false
        if (edge.points.any { !ok(it.x) || !ok(it.y) }) return false
    }
    return true
}

private fun stripFrontmatterAndComments(source: String): List<String>? {
    val lines = source.replace("\r\n", "\n").replace('\r', '\n').split('\n')
    var idx = 0
    while (idx < lines.size && lines[idx].isBlank()) idx++
    if (idx < lines.size && lines[idx].trim() == "---") {
        idx++
        var closed = false
        while (idx < lines.size) {
            if (lines[idx].trim() == "---") {
                closed = true
                idx++
                break
            }
            idx++
        }
        if (!closed) return null
    }
    val out = ArrayList<String>(lines.size)
    var inDirective = false
    for (i in idx until lines.size) {
        var line = lines[i]
        val trimmed = line.trim()
        if (inDirective) {
            val endDir = line.indexOf("}%%")
            if (endDir >= 0) {
                line = line.substring(endDir + 3)
                inDirective = false
            } else {
                continue
            }
        }
        if (trimmed.startsWith("%%{")) {
            val endDir = line.indexOf("}%%")
            if (endDir >= 0) {
                line = line.substring(0, line.indexOf("%%{")) + line.substring(endDir + 3)
            } else {
                inDirective = true
                continue
            }
        }
        val cleanTrimmed = line.trim()
        if (cleanTrimmed.startsWith("%%")) continue
        out += stripInlineComment(cleanTrimmed)
    }
    if (inDirective) return null
    return out
}

private fun stripInlineComment(line: String): String {
    var inDouble = false
    var inSingle = false
    var i = 0
    while (i + 1 < line.length) {
        val ch = line[i]
        if (ch == '\\' && (inDouble || inSingle)) {
            i += 2
            continue
        }
        if (ch == '"' && !inSingle) inDouble = !inDouble
        else if (ch == '\'' && !inDouble) inSingle = !inSingle
        else if (ch == '%' && line[i + 1] == '%' && !inDouble && !inSingle) {
            return line.substring(0, i).trimEnd()
        }
        i++
    }
    return line
}

private val FLOWCHART_HEADER_RE = Regex("""^(?:flowchart|graph)(?:\s+(TD|TB|BT|LR|RL))?\s*;?$""", RegexOption.IGNORE_CASE)
private val SEQUENCE_HEADER_RE = Regex("""^sequenceDiagram\s*;?$""", RegexOption.IGNORE_CASE)
private val STATE_HEADER_RE = Regex("""^stateDiagram(?:-v2)?\s*;?$""", RegexOption.IGNORE_CASE)
private val CLASS_HEADER_RE = Regex("""^classDiagram(?:-v2)?\s*;?$""", RegexOption.IGNORE_CASE)
private val ER_HEADER_RE = Regex("""^erDiagram\s*;?$""", RegexOption.IGNORE_CASE)

private fun classifyHeader(header: String): Pair<MermaidDiagramKind, GraphDirection>? {
    FLOWCHART_HEADER_RE.matchEntire(header)?.let { match ->
        val dir = when (match.groupValues[1].uppercase(Locale.ROOT)) {
            "BT" -> GraphDirection.BT
            "LR" -> GraphDirection.LR
            "RL" -> GraphDirection.RL
            else -> GraphDirection.TD
        }
        return MermaidDiagramKind.FLOWCHART to dir
    }
    if (SEQUENCE_HEADER_RE.matches(header)) return MermaidDiagramKind.SEQUENCE to GraphDirection.TD
    if (STATE_HEADER_RE.matches(header)) return MermaidDiagramKind.STATE to GraphDirection.TD
    if (CLASS_HEADER_RE.matches(header)) return MermaidDiagramKind.CLASS to GraphDirection.TD
    if (ER_HEADER_RE.matches(header)) return MermaidDiagramKind.ER to GraphDirection.TD
    return null
}

private val BR_TAG_RE = Regex("""<br\s*/?>""", RegexOption.IGNORE_CASE)
private val SIMPLE_HTML_TAG_RE = Regex("""</?(?:b|i|em|strong|small|sub|sup|code|u|span)[^>]*>""", RegexOption.IGNORE_CASE)

private fun normalizeLabel(raw: String): String {
    var s = raw.trim()
    if (s.length >= 2 && ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith('`') && s.endsWith('`')))) {
        s = s.substring(1, s.length - 1)
    }
    s = s.replace(BR_TAG_RE, "\n")
        .replace(SIMPLE_HTML_TAG_RE, "")
        .replace("&amp;", "&")
        .replace("&lt;", "<")
        .replace("&gt;", ">")
        .replace("&quot;", "\"")
        .replace("&#39;", "'")
        .replace("\\n", "\n")
        .trim()
    return if (s.length <= MERMAID_MAX_LABEL_CHARS) s else s.take(MERMAID_MAX_LABEL_CHARS - 1).trimEnd() + "…"
}

private fun stripTrailingSemicolon(line: String): String {
    var end = line.length
    while (end > 0 && line[end - 1].isWhitespace()) end--
    if (end > 0 && line[end - 1] == ';') end--
    return line.substring(0, end).trim()
}

private fun estimateTextWidth(text: String, fontSize: Float = 12f): Float {
    var width = 0f
    for (ch in text) {
        width += when {
            ch.code >= 0x1100 -> fontSize * 0.96f
            ch == ' ' || ch == '.' || ch == ',' || ch == ':' || ch == ';' || ch == '!' || ch == '|' || ch == '\'' || ch == '`' -> fontSize * 0.34f
            ch == 'i' || ch == 'l' || ch == 'I' || ch == '1' || ch == 'j' -> fontSize * 0.36f
            ch == 'f' || ch == 'r' || ch == 't' || ch == '(' || ch == ')' || ch == '[' || ch == ']' || ch == '{' || ch == '}' -> fontSize * 0.44f
            ch == 'm' || ch == 'w' || ch == 'M' || ch == 'W' || ch == '@' || ch == '%' || ch == '&' -> fontSize * 0.80f
            ch.isUpperCase() -> fontSize * 0.66f
            else -> fontSize * 0.56f
        }
    }
    return width
}

private fun wrapLabel(raw: String, maxCharsPerLine: Int = 22, maxLines: Int = 4): String {
    if (raw.isEmpty()) return ""
    val out = ArrayList<String>(maxLines)
    val paragraphs = raw.split('\n')
    for (para in paragraphs) {
        if (out.size >= maxLines) break
        val trimmed = para.trim()
        if (trimmed.isEmpty()) {
            if (out.isNotEmpty()) out += ""
            continue
        }
        if (trimmed.length <= maxCharsPerLine) {
            out += trimmed
            continue
        }
        val words = trimmed.split(Regex("\\s+"))
        val current = StringBuilder()
        for (word in words) {
            if (current.isEmpty()) {
                if (word.length > maxCharsPerLine + 6) {
                    var offset = 0
                    while (offset < word.length && out.size < maxLines) {
                        val takeEnd = min(word.length, offset + maxCharsPerLine)
                        out += word.substring(offset, takeEnd)
                        offset = takeEnd
                    }
                } else {
                    current.append(word)
                }
            } else if (current.length + 1 + word.length <= maxCharsPerLine) {
                current.append(' ').append(word)
            } else {
                out += current.toString()
                current.setLength(0)
                if (out.size >= maxLines) break
                if (word.length > maxCharsPerLine + 6) {
                    var offset = 0
                    while (offset < word.length && out.size < maxLines) {
                        val takeEnd = min(word.length, offset + maxCharsPerLine)
                        out += word.substring(offset, takeEnd)
                        offset = takeEnd
                    }
                } else {
                    current.append(word)
                }
            }
        }
        if (current.isNotEmpty() && out.size < maxLines) {
            out += current.toString()
        }
    }
    if (out.isEmpty()) return raw.take(maxCharsPerLine)
    return out.joinToString("\n")
}

private fun measureMultiline(text: String, fontSize: Float = 12f, lineHeight: Float = 16f): Pair<Float, Float> {
    if (text.isEmpty()) return 0f to 0f
    val lines = text.split('\n')
    var maxW = 0f
    for (line in lines) {
        maxW = max(maxW, estimateTextWidth(line, fontSize))
    }
    return maxW to (lines.size * lineHeight)
}

// ---------------------------------------------------------------------------
// Shared Graph Model & Cycle-Safe Layered Layout Engine (Flowchart/State/Class/ER)
// ---------------------------------------------------------------------------

private data class GraphNodeSpec(
    val id: String,
    var label: String,
    var shape: MermaidNodeShape = MermaidNodeShape.RECT,
    var stereotype: String = "",
    val fields: MutableList<String> = mutableListOf(),
    val methods: MutableList<String> = mutableListOf(),
    var tone: MermaidColorTone = MermaidColorTone.DEFAULT,
    var groupId: String? = null,
    val order: Int = 0,
)

private data class GraphEdgeSpec(
    val fromId: String,
    val toId: String,
    val stroke: MermaidStrokeStyle = MermaidStrokeStyle.SOLID,
    val startHead: MermaidArrowHead = MermaidArrowHead.NONE,
    val endHead: MermaidArrowHead = MermaidArrowHead.TRIANGLE,
    val label: String = "",
    val tone: MermaidColorTone = MermaidColorTone.DEFAULT,
)

private data class GraphGroupSpec(
    val id: String,
    val label: String,
    val parentId: String? = null,
    val depth: Int = 0,
    val kindLabel: String = "",
    val tone: MermaidColorTone = MermaidColorTone.SUBTLE,
)

private data class GraphNoteSpec(
    val targetId: String,
    val text: String,
    val side: String, // "left" or "right"
)

private class GraphBuilder(private val kind: MermaidDiagramKind) {
    val nodes = LinkedHashMap<String, GraphNodeSpec>()
    val edges = ArrayList<GraphEdgeSpec>()
    val groups = LinkedHashMap<String, GraphGroupSpec>()
    val notes = ArrayList<GraphNoteSpec>()

    fun ensureNode(
        id: String,
        label: String? = null,
        shape: MermaidNodeShape? = null,
        groupId: String? = null,
        tone: MermaidColorTone? = null,
    ): GraphNodeSpec {
        val cleanId = id.trim()
        if (cleanId.isEmpty()) throw MermaidAbortException("Encountered empty node id", kind)
        val existing = nodes[cleanId]
        if (existing != null) {
            if (!label.isNullOrEmpty() && (existing.label == existing.id || existing.label.isEmpty())) {
                existing.label = label
            } else if (!label.isNullOrEmpty() && label != cleanId && shape != null) {
                existing.label = label
            }
            if (shape != null && (existing.shape == MermaidNodeShape.RECT || shape != MermaidNodeShape.RECT)) {
                existing.shape = shape
            }
            if (groupId != null && existing.groupId == null) {
                existing.groupId = groupId
            }
            if (tone != null && existing.tone == MermaidColorTone.DEFAULT) {
                existing.tone = tone
            }
            return existing
        }
        if (nodes.size >= MERMAID_MAX_NODES) {
            throw MermaidAbortException("Diagram exceeds $MERMAID_MAX_NODES nodes", kind)
        }
        val created = GraphNodeSpec(
            id = cleanId,
            label = if (!label.isNullOrEmpty()) label else cleanId,
            shape = shape ?: MermaidNodeShape.RECT,
            tone = tone ?: MermaidColorTone.DEFAULT,
            groupId = groupId,
            order = nodes.size,
        )
        nodes[cleanId] = created
        return created
    }

    fun addEdge(edge: GraphEdgeSpec) {
        if (edges.size >= MERMAID_MAX_EDGES) {
            throw MermaidAbortException("Diagram exceeds $MERMAID_MAX_EDGES connections", kind)
        }
        edges += edge
    }

    fun addGroup(spec: GraphGroupSpec) {
        if (groups.size >= MERMAID_MAX_NODES) {
            throw MermaidAbortException("Diagram exceeds group limit", kind)
        }
        groups.putIfAbsent(spec.id, spec)
    }

    fun build(direction: GraphDirection): MermaidScene {
        if (nodes.isEmpty()) {
            throw MermaidAbortException("Diagram contains no nodes", kind)
        }
        return layoutGraph(kind, direction, nodes.values.toList(), edges, groups.values.toList(), notes)
    }
}

private fun measureGraphNode(spec: GraphNodeSpec): Triple<Float, Float, Float> {
    // Returns Triple(width, height, headerHeight)
    return when (spec.shape) {
        MermaidNodeShape.STATE_START, MermaidNodeShape.STATE_END -> Triple(22f, 22f, 0f)
        MermaidNodeShape.STATE_BAR -> Triple(76f, 10f, 0f)
        MermaidNodeShape.CLASS_BOX -> {
            val titleW = estimateTextWidth(spec.label, 12.5f)
            val stereoW = if (spec.stereotype.isNotEmpty()) estimateTextWidth(spec.stereotype, 10f) else 0f
            var maxW = max(max(titleW, stereoW), 108f)
            for (f in spec.fields) maxW = max(maxW, estimateTextWidth(f, 11f))
            for (m in spec.methods) maxW = max(maxW, estimateTextWidth(m, 11f))
            val width = (maxW + 28f).coerceIn(132f, 280f)
            val headerH = if (spec.stereotype.isNotEmpty()) 44f else 30f
            val fieldsH = if (spec.fields.isNotEmpty()) spec.fields.size * 17f + 12f else 0f
            val methodsH = if (spec.methods.isNotEmpty()) spec.methods.size * 17f + 12f else 0f
            val totalH = headerH + max(fieldsH + methodsH, if (spec.fields.isEmpty() && spec.methods.isEmpty()) 12f else 0f)
            Triple(width, totalH, headerH)
        }
        MermaidNodeShape.ER_ENTITY -> {
            val titleW = estimateTextWidth(spec.label, 12.5f)
            var maxW = max(titleW, 108f)
            for (f in spec.fields) maxW = max(maxW, estimateTextWidth(f, 11f))
            val width = (maxW + 28f).coerceIn(132f, 290f)
            val headerH = 30f
            val attrsH = if (spec.fields.isNotEmpty()) spec.fields.size * 17f + 12f else 14f
            Triple(width, headerH + attrsH, headerH)
        }
        else -> {
            val wrapped = wrapLabel(spec.label, maxCharsPerLine = if (spec.shape == MermaidNodeShape.DIAMOND) 16 else 24)
            val (tw, th) = measureMultiline(wrapped, fontSize = 12f, lineHeight = 16f)
            when (spec.shape) {
                MermaidNodeShape.DIAMOND -> {
                    val w = max(92f, tw * 1.45f + 44f)
                    val h = max(64f, th * 1.55f + 36f)
                    Triple(w, h, 0f)
                }
                MermaidNodeShape.CIRCLE -> {
                    val d = max(56f, max(tw, th) + 26f)
                    Triple(d, d, 0f)
                }
                MermaidNodeShape.HEXAGON -> {
                    Triple(max(96f, tw + 44f), max(44f, th + 22f), 0f)
                }
                MermaidNodeShape.PARALLELOGRAM, MermaidNodeShape.ASYMMETRIC -> {
                    Triple(max(96f, tw + 42f), max(42f, th + 20f), 0f)
                }
                MermaidNodeShape.DATABASE -> {
                    Triple(max(86f, tw + 30f), max(54f, th + 32f), 0f)
                }
                MermaidNodeShape.SUBROUTINE -> {
                    Triple(max(92f, tw + 40f), max(42f, th + 20f), 0f)
                }
                MermaidNodeShape.STADIUM -> {
                    Triple(max(88f, tw + 34f), max(40f, th + 20f), 0f)
                }
                else -> {
                    Triple(max(84f, tw + 28f), max(40f, th + 20f), 0f)
                }
            }
        }
    }
}

private data class MutableBox(
    val spec: GraphNodeSpec,
    val displayLabel: String,
    var x: Float = 0f,
    var y: Float = 0f,
    val width: Float,
    val height: Float,
    val headerHeight: Float,
    val sectionSplitY: Float,
    var layer: Int = 0,
    var orderInLayer: Int = 0,
)

private fun layoutGraph(
    kind: MermaidDiagramKind,
    direction: GraphDirection,
    nodeSpecs: List<GraphNodeSpec>,
    edgeSpecs: List<GraphEdgeSpec>,
    groupSpecs: List<GraphGroupSpec>,
    noteSpecs: List<GraphNoteSpec>,
): MermaidScene {
    val nodeCount = nodeSpecs.size
    val idToIdx = HashMap<String, Int>(nodeCount * 2)
    nodeSpecs.forEachIndexed { idx, s -> idToIdx[s.id] = idx }

    // 1. Iterative 3-color DFS to detect back-edges safely without recursion overflow.
    val adj = Array(nodeCount) { ArrayList<Int>() }
    val edgeIsBack = BooleanArray(edgeSpecs.size)
    val edgeIsSelf = BooleanArray(edgeSpecs.size)
    for (i in edgeSpecs.indices) {
        val e = edgeSpecs[i]
        val u = idToIdx[e.fromId] ?: continue
        val v = idToIdx[e.toId] ?: continue
        if (u == v) {
            edgeIsSelf[i] = true
            edgeIsBack[i] = false
        } else {
            adj[u].add(v)
        }
    }
    // 0 = unvisited, 1 = on stack, 2 = done
    val color = IntArray(nodeCount)
    val backEdgePairs = HashSet<Long>()
    val stackNode = IntArray(nodeCount + 4)
    val stackNext = IntArray(nodeCount + 4)
    for (start in 0 until nodeCount) {
        if (color[start] != 0) continue
        var sp = 0
        color[start] = 1
        stackNode[0] = start
        stackNext[0] = 0
        while (sp >= 0) {
            val u = stackNode[sp]
            val ni = stackNext[sp]
            if (ni < adj[u].size) {
                stackNext[sp] = ni + 1
                val v = adj[u][ni]
                if (color[v] == 0) {
                    color[v] = 1
                    sp++
                    stackNode[sp] = v
                    stackNext[sp] = 0
                } else if (color[v] == 1) {
                    backEdgePairs.add((u.toLong() shl 32) or (v.toLong() and 0xffffffffL))
                }
            } else {
                color[u] = 2
                sp--
            }
        }
    }
    for (i in edgeSpecs.indices) {
        val e = edgeSpecs[i]
        val u = idToIdx[e.fromId] ?: continue
        val v = idToIdx[e.toId] ?: continue
        if (u != v && backEdgePairs.contains((u.toLong() shl 32) or (v.toLong() and 0xffffffffL))) {
            edgeIsBack[i] = true
        }
    }

    // 2. Bounded longest-path layering on the DAG (ignoring self-loops & back-edges).
    val layer = IntArray(nodeCount)
    val maxRelaxIters = nodeCount + 1
    var iter = 0
    while (iter < maxRelaxIters) {
        var changed = false
        for (i in edgeSpecs.indices) {
            if (edgeIsSelf[i] || edgeIsBack[i]) continue
            val u = idToIdx[edgeSpecs[i].fromId] ?: continue
            val v = idToIdx[edgeSpecs[i].toId] ?: continue
            val candidate = layer[u] + 1
            if (candidate > layer[v] && candidate <= nodeCount) {
                layer[v] = candidate
                changed = true
            }
        }
        if (!changed) break
        iter++
    }
    val maxLayer = layer.maxOrNull() ?: 0

    // 3. Build MutableBox list and group into layers.
    val boxes = nodeSpecs.mapIndexed { idx, spec ->
        val displayLabel = when (spec.shape) {
            MermaidNodeShape.CLASS_BOX, MermaidNodeShape.ER_ENTITY, MermaidNodeShape.STATE_START,
            MermaidNodeShape.STATE_END, MermaidNodeShape.STATE_BAR,
            -> spec.label
            MermaidNodeShape.DIAMOND -> wrapLabel(spec.label, maxCharsPerLine = 16)
            else -> wrapLabel(spec.label, maxCharsPerLine = 24)
        }
        val (w, h, headerH) = measureGraphNode(spec)
        val splitY = if (spec.shape == MermaidNodeShape.CLASS_BOX && spec.fields.isNotEmpty() && spec.methods.isNotEmpty()) {
            headerH + spec.fields.size * 17f + 12f
        } else 0f
        MutableBox(
            spec = spec,
            displayLabel = displayLabel,
            width = w,
            height = h,
            headerHeight = headerH,
            sectionSplitY = splitY,
            layer = layer[idx],
            orderInLayer = idx,
        )
    }

    val layers = Array(maxLayer + 1) { ArrayList<MutableBox>() }
    boxes.forEach { layers[it.layer].add(it) }

    // Keep members of the same group contiguous initially.
    for (l in layers) {
        l.sortWith(compareBy<MutableBox> { it.spec.groupId ?: "" }.thenBy { it.spec.order })
        l.forEachIndexed { idx, b -> b.orderInLayer = idx }
    }

    // 4. Bounded barycenter crossing reduction (4 sweeps max).
    val parents = Array(nodeCount) { ArrayList<Int>() }
    val children = Array(nodeCount) { ArrayList<Int>() }
    for (i in edgeSpecs.indices) {
        if (edgeIsSelf[i] || edgeIsBack[i]) continue
        val u = idToIdx[edgeSpecs[i].fromId] ?: continue
        val v = idToIdx[edgeSpecs[i].toId] ?: continue
        children[u].add(v)
        parents[v].add(u)
    }
    repeat(4) {
        for (li in 1..maxLayer) {
            val row = layers[li]
            if (row.size <= 1) continue
            row.sortWith(
                compareBy<MutableBox> { box ->
                    val idx = idToIdx[box.spec.id] ?: 0
                    val ps = parents[idx]
                    if (ps.isEmpty()) box.orderInLayer.toFloat()
                    else ps.sumOf { boxes[it].orderInLayer.toDouble() }.toFloat() / ps.size
                }.thenBy { it.spec.groupId ?: "" }.thenBy { it.spec.order },
            )
            row.forEachIndexed { idx, b -> b.orderInLayer = idx }
        }
        for (li in maxLayer - 1 downTo 0) {
            val row = layers[li]
            if (row.size <= 1) continue
            row.sortWith(
                compareBy<MutableBox> { box ->
                    val idx = idToIdx[box.spec.id] ?: 0
                    val cs = children[idx]
                    if (cs.isEmpty()) box.orderInLayer.toFloat()
                    else cs.sumOf { boxes[it].orderInLayer.toDouble() }.toFloat() / cs.size
                }.thenBy { it.spec.groupId ?: "" }.thenBy { it.spec.order },
            )
            row.forEachIndexed { idx, b -> b.orderInLayer = idx }
        }
    }

    // 5. Assign coordinates along primary axis (top-down initially, then transform for BT/LR/RL).
    val horizontal = direction == GraphDirection.LR || direction == GraphDirection.RL
    val crossGap = if (horizontal) 34f else 36f
    val layerGap = if (horizontal) 64f else 56f
    val groupExtraGap = 24f

    val layerCrossSize = FloatArray(maxLayer + 1)
    val layerMainSize = FloatArray(maxLayer + 1)
    for (li in 0..maxLayer) {
        val row = layers[li]
        var cross = 0f
        var main = 0f
        var prevGroup: String? = null
        row.forEachIndexed { i, b ->
            val bCross = if (horizontal) b.height else b.width
            val bMain = if (horizontal) b.width else b.height
            if (i > 0) {
                cross += crossGap
                if (prevGroup != b.spec.groupId && (prevGroup != null || b.spec.groupId != null)) {
                    cross += groupExtraGap
                }
            }
            cross += bCross
            main = max(main, bMain)
            prevGroup = b.spec.groupId
        }
        layerCrossSize[li] = cross
        layerMainSize[li] = main
    }
    val maxCross = layerCrossSize.maxOrNull() ?: 0f

    var mainCursor = 0f
    for (li in 0..maxLayer) {
        val row = layers[li]
        var crossCursor = (maxCross - layerCrossSize[li]) / 2f
        val rowMain = layerMainSize[li]
        var prevGroup: String? = null
        row.forEachIndexed { i, b ->
            if (i > 0) {
                crossCursor += crossGap
                if (prevGroup != b.spec.groupId && (prevGroup != null || b.spec.groupId != null)) {
                    crossCursor += groupExtraGap
                }
            }
            if (horizontal) {
                b.x = mainCursor + (rowMain - b.width) / 2f
                b.y = crossCursor
                crossCursor += b.height
            } else {
                b.x = crossCursor
                b.y = mainCursor + (rowMain - b.height) / 2f
                crossCursor += b.width
            }
            prevGroup = b.spec.groupId
        }
        mainCursor += rowMain + layerGap
    }

    // Mirror for BT / RL
    if (direction == GraphDirection.BT) {
        val maxY = boxes.maxOf { it.y + it.height }
        boxes.forEach { it.y = maxY - (it.y + it.height) }
    } else if (direction == GraphDirection.RL) {
        val maxX = boxes.maxOf { it.x + it.width }
        boxes.forEach { it.x = maxX - (it.x + it.width) }
    }

    // 6. Compute group bounding boxes bottom-up (deepest first).
    val groupMap = groupSpecs.associateBy { it.id }
    val groupChildren = HashMap<String, MutableList<GraphGroupSpec>>()
    groupSpecs.forEach { g ->
        if (g.parentId != null) groupChildren.getOrPut(g.parentId) { mutableListOf() }.add(g)
    }
    val groupBoxes = LinkedHashMap<String, MermaidGroup>()
    val sortedGroups = groupSpecs.sortedByDescending { it.depth }
    val padSide = 18f
    val padTop = 30f
    val padBottom = 16f
    for (g in sortedGroups) {
        var minX = Float.POSITIVE_INFINITY
        var minY = Float.POSITIVE_INFINITY
        var maxX = Float.NEGATIVE_INFINITY
        var maxY = Float.NEGATIVE_INFINITY
        for (b in boxes) {
            if (b.spec.groupId == g.id) {
                minX = min(minX, b.x)
                minY = min(minY, b.y)
                maxX = max(maxX, b.x + b.width)
                maxY = max(maxY, b.y + b.height)
            }
        }
        for (child in groupChildren[g.id].orEmpty()) {
            val cg = groupBoxes[child.id] ?: continue
            minX = min(minX, cg.x)
            minY = min(minY, cg.y)
            maxX = max(maxX, cg.x + cg.width)
            maxY = max(maxY, cg.y + cg.height)
        }
        if (minX.isFinite()) {
            val labelW = estimateTextWidth(g.label, 11f) + 28f
            val rawW = (maxX - minX) + padSide * 2f
            val finalW = max(rawW, labelW)
            val extra = (finalW - rawW) / 2f
            groupBoxes[g.id] = MermaidGroup(
                id = g.id,
                label = g.label,
                x = minX - padSide - extra,
                y = minY - padTop,
                width = finalW,
                height = (maxY - minY) + padTop + padBottom,
                depth = g.depth,
                kindLabel = g.kindLabel,
                tone = g.tone,
            )
        }
    }
    // Preserve outer-before-inner render order
    val orderedGroups = groupSpecs.mapNotNull { groupBoxes[it.id] }

    // 7. Attach notes near target nodes (right or left side).
    val boxById = boxes.associateBy { it.spec.id }
    val laidOutNotes = ArrayList<MermaidNote>(noteSpecs.size)
    for (note in noteSpecs) {
        val target = boxById[note.targetId] ?: continue
        val wrapped = wrapLabel(note.text, maxCharsPerLine = 22, maxLines = 4)
        val (nw, nh) = measureMultiline(wrapped, fontSize = 11f, lineHeight = 15f)
        val boxW = max(72f, nw + 22f)
        val boxH = max(32f, nh + 16f)
        val nx = if (note.side == "left") target.x - boxW - 22f else target.x + target.width + 22f
        val ny = target.y + (target.height - boxH) / 2f
        laidOutNotes += MermaidNote(wrapped, nx, ny, boxW, boxH)
    }

    // 8. Route edges with back-edge / self-loop separation.
    val globalRight = max(
        boxes.maxOf { it.x + it.width },
        max(
            orderedGroups.maxOfOrNull { it.x + it.width } ?: 0f,
            laidOutNotes.maxOfOrNull { it.x + it.width } ?: 0f,
        ),
    )
    val globalBottom = max(
        boxes.maxOf { it.y + it.height },
        max(
            orderedGroups.maxOfOrNull { it.y + it.height } ?: 0f,
            laidOutNotes.maxOfOrNull { it.y + it.height } ?: 0f,
        ),
    )

    var backLane = 0
    val selfLoopCounts = HashMap<String, Int>()
    val laidOutEdges = ArrayList<MermaidEdge>(edgeSpecs.size)
    for (i in edgeSpecs.indices) {
        val e = edgeSpecs[i]
        val from = boxById[e.fromId] ?: continue
        val to = boxById[e.toId] ?: continue
        val isSelf = edgeIsSelf[i]
        val isBack = edgeIsBack[i]
        val label = if (e.label.isNotEmpty()) wrapLabel(e.label, maxCharsPerLine = 20, maxLines = 2) else ""
        if (isSelf) {
            val idx = selfLoopCounts.getOrDefault(from.spec.id, 0)
            selfLoopCounts[from.spec.id] = idx + 1
            val off = 28f + idx * 18f
            val yTop = from.y + from.height * 0.30f
            val yBot = from.y + from.height * 0.72f
            val rightX = from.x + from.width
            val pts = listOf(
                MermaidPoint(rightX, yTop),
                MermaidPoint(rightX + off, yTop),
                MermaidPoint(rightX + off, yBot),
                MermaidPoint(rightX, yBot),
            )
            laidOutEdges += MermaidEdge(
                fromId = e.fromId,
                toId = e.toId,
                points = pts,
                stroke = e.stroke,
                startHead = e.startHead,
                endHead = e.endHead,
                label = label,
                labelX = rightX + off + 8f,
                labelY = (yTop + yBot) / 2f,
                isSelfLoop = true,
                isBackEdge = false,
                tone = e.tone,
            )
        } else if (isBack) {
            val laneOffset = 26f + backLane * 22f
            backLane++
            val pts = if (horizontal) {
                val laneY = globalBottom + laneOffset
                listOf(
                    MermaidPoint(from.x + from.width / 2f, from.y + from.height),
                    MermaidPoint(from.x + from.width / 2f, laneY),
                    MermaidPoint(to.x + to.width / 2f, laneY),
                    MermaidPoint(to.x + to.width / 2f, to.y + to.height),
                )
            } else {
                val laneX = globalRight + laneOffset
                listOf(
                    MermaidPoint(from.x + from.width, from.y + from.height / 2f),
                    MermaidPoint(laneX, from.y + from.height / 2f),
                    MermaidPoint(laneX, to.y + to.height / 2f),
                    MermaidPoint(to.x + to.width, to.y + to.height / 2f),
                )
            }
            val labelX = if (horizontal) (pts[1].x + pts[2].x) / 2f else pts[1].x
            val labelY = if (horizontal) pts[1].y else (pts[1].y + pts[2].y) / 2f
            laidOutEdges += MermaidEdge(
                fromId = e.fromId,
                toId = e.toId,
                points = pts,
                stroke = e.stroke,
                startHead = e.startHead,
                endHead = e.endHead,
                label = label,
                labelX = labelX,
                labelY = labelY,
                isSelfLoop = false,
                isBackEdge = true,
                tone = e.tone,
            )
        } else {
            val pts = routeForwardEdge(from, to, direction)
            val (lx, ly) = computeEdgeLabelAnchor(pts)
            laidOutEdges += MermaidEdge(
                fromId = e.fromId,
                toId = e.toId,
                points = pts,
                stroke = e.stroke,
                startHead = e.startHead,
                endHead = e.endHead,
                label = label,
                labelX = lx,
                labelY = ly,
                isSelfLoop = false,
                isBackEdge = false,
                tone = e.tone,
            )
        }
    }

    // 9. Normalize bounds with outer padding so every coordinate is cleanly positive.
    var minX = Float.POSITIVE_INFINITY
    var minY = Float.POSITIVE_INFINITY
    var maxX = Float.NEGATIVE_INFINITY
    var maxY = Float.NEGATIVE_INFINITY
    fun includeRect(x: Float, y: Float, w: Float, h: Float) {
        minX = min(minX, x)
        minY = min(minY, y)
        maxX = max(maxX, x + w)
        maxY = max(maxY, y + h)
    }
    boxes.forEach { includeRect(it.x, it.y, it.width, it.height) }
    orderedGroups.forEach { includeRect(it.x, it.y, it.width, it.height) }
    laidOutNotes.forEach { includeRect(it.x, it.y, it.width, it.height) }
    laidOutEdges.forEach { edge ->
        edge.points.forEach { p -> includeRect(p.x - 8f, p.y - 8f, 16f, 16f) }
        if (edge.label.isNotEmpty()) {
            val (lw, lh) = measureMultiline(edge.label, 10.5f, 14f)
            includeRect(edge.labelX - lw / 2f - 8f, edge.labelY - lh / 2f - 6f, lw + 16f, lh + 12f)
        }
    }
    val outerPad = 24f
    val shiftX = outerPad - minX
    val shiftY = outerPad - minY

    val finalNodes = boxes.map { b ->
        MermaidNode(
            id = b.spec.id,
            label = b.displayLabel,
            x = b.x + shiftX,
            y = b.y + shiftY,
            width = b.width,
            height = b.height,
            shape = b.spec.shape,
            stereotype = b.spec.stereotype,
            fields = b.spec.fields.toList(),
            methods = b.spec.methods.toList(),
            headerHeight = b.headerHeight,
            sectionSplitY = b.sectionSplitY,
            tone = b.spec.tone,
        )
    }
    val finalGroups = orderedGroups.map { g ->
        g.copy(x = g.x + shiftX, y = g.y + shiftY)
    }
    val finalNotes = laidOutNotes.map { n ->
        n.copy(x = n.x + shiftX, y = n.y + shiftY)
    }
    val finalEdges = laidOutEdges.map { e ->
        e.copy(
            points = e.points.map { MermaidPoint(it.x + shiftX, it.y + shiftY) },
            labelX = e.labelX + shiftX,
            labelY = e.labelY + shiftY,
        )
    }
    val width = (maxX - minX) + outerPad * 2f
    val height = (maxY - minY) + outerPad * 2f
    // suppress unused var warning for groupMap in case future expansions inspect parent metadata
    groupMap.size
    return MermaidScene(
        kind = kind,
        width = max(width, 120f),
        height = max(height, 80f),
        groups = finalGroups,
        nodes = finalNodes,
        edges = finalEdges,
        notes = finalNotes,
    )
}

private fun routeForwardEdge(from: MutableBox, to: MutableBox, direction: GraphDirection): List<MermaidPoint> {
    return when (direction) {
        GraphDirection.TD -> {
            val x1 = from.x + from.width / 2f
            val y1 = from.y + from.height
            val x2 = to.x + to.width / 2f
            val y2 = to.y
            if (abs(x1 - x2) < 4f || y2 <= y1) {
                listOf(MermaidPoint(x1, y1), MermaidPoint(x2, y2))
            } else {
                val midY = y1 + (y2 - y1) * 0.5f
                listOf(
                    MermaidPoint(x1, y1),
                    MermaidPoint(x1, midY),
                    MermaidPoint(x2, midY),
                    MermaidPoint(x2, y2),
                )
            }
        }
        GraphDirection.BT -> {
            val x1 = from.x + from.width / 2f
            val y1 = from.y
            val x2 = to.x + to.width / 2f
            val y2 = to.y + to.height
            if (abs(x1 - x2) < 4f || y1 <= y2) {
                listOf(MermaidPoint(x1, y1), MermaidPoint(x2, y2))
            } else {
                val midY = y1 + (y2 - y1) * 0.5f
                listOf(
                    MermaidPoint(x1, y1),
                    MermaidPoint(x1, midY),
                    MermaidPoint(x2, midY),
                    MermaidPoint(x2, y2),
                )
            }
        }
        GraphDirection.LR -> {
            val x1 = from.x + from.width
            val y1 = from.y + from.height / 2f
            val x2 = to.x
            val y2 = to.y + to.height / 2f
            if (abs(y1 - y2) < 4f || x2 <= x1) {
                listOf(MermaidPoint(x1, y1), MermaidPoint(x2, y2))
            } else {
                val midX = x1 + (x2 - x1) * 0.5f
                listOf(
                    MermaidPoint(x1, y1),
                    MermaidPoint(midX, y1),
                    MermaidPoint(midX, y2),
                    MermaidPoint(x2, y2),
                )
            }
        }
        GraphDirection.RL -> {
            val x1 = from.x
            val y1 = from.y + from.height / 2f
            val x2 = to.x + to.width
            val y2 = to.y + to.height / 2f
            if (abs(y1 - y2) < 4f || x1 <= x2) {
                listOf(MermaidPoint(x1, y1), MermaidPoint(x2, y2))
            } else {
                val midX = x1 + (x2 - x1) * 0.5f
                listOf(
                    MermaidPoint(x1, y1),
                    MermaidPoint(midX, y1),
                    MermaidPoint(midX, y2),
                    MermaidPoint(x2, y2),
                )
            }
        }
    }
}

private fun computeEdgeLabelAnchor(points: List<MermaidPoint>): Pair<Float, Float> {
    if (points.size == 2) {
        return ((points[0].x + points[1].x) / 2f) to ((points[0].y + points[1].y) / 2f)
    }
    if (points.size >= 4) {
        return ((points[1].x + points[2].x) / 2f) to ((points[1].y + points[2].y) / 2f)
    }
    val mid = points[points.size / 2]
    return mid.x to mid.y
}

// ---------------------------------------------------------------------------
// 1. Flowchart / Graph Parser
// ---------------------------------------------------------------------------

private val SUBGRAPH_RE = Regex("""^subgraph\s+(.+)$""", RegexOption.IGNORE_CASE)
private val STYLE_DIRECTIVE_RE = Regex("""^(?:classDef|class|style|linkStyle|click|direction|accTitle|accDescr)\b""", RegexOption.IGNORE_CASE)

private data class ParsedNodeRef(
    val id: String,
    val label: String?,
    val shape: MermaidNodeShape?,
)

private data class FlowArrowToken(
    val start: Int,
    val end: Int,
    val stroke: MermaidStrokeStyle,
    val startHead: MermaidArrowHead,
    val endHead: MermaidArrowHead,
    val label: String,
)

private fun parseFlowchart(lines: List<String>, direction: GraphDirection): MermaidScene {
    val builder = GraphBuilder(MermaidDiagramKind.FLOWCHART)
    val groupStack = ArrayDeque<String>()
    var autoGroupSeq = 0

    for (raw in lines) {
        val line = stripTrailingSemicolon(raw)
        if (line.isEmpty()) continue
        if (line.equals("end", ignoreCase = true)) {
            if (groupStack.isEmpty()) {
                throw MermaidAbortException("Unexpected 'end' without matching subgraph", MermaidDiagramKind.FLOWCHART)
            }
            groupStack.removeLast()
            continue
        }
        val subMatch = SUBGRAPH_RE.matchEntire(line)
        if (subMatch != null) {
            if (groupStack.size >= MERMAID_MAX_DEPTH) {
                throw MermaidAbortException("Subgraph nesting exceeds depth limit", MermaidDiagramKind.FLOWCHART)
            }
            val rest = subMatch.groupValues[1].trim()
            val (gid, gLabel) = parseSubgraphHeader(rest, ++autoGroupSeq)
            val parent = groupStack.lastOrNull()
            builder.addGroup(
                GraphGroupSpec(
                    id = gid,
                    label = gLabel,
                    parentId = parent,
                    depth = groupStack.size,
                    tone = MermaidColorTone.SUBTLE,
                ),
            )
            groupStack.addLast(gid)
            continue
        }
        if (STYLE_DIRECTIVE_RE.containsMatchIn(line)) continue

        val currentGroup = groupStack.lastOrNull()
        parseFlowchartStatement(line, builder, currentGroup)
    }
    if (groupStack.isNotEmpty()) {
        throw MermaidAbortException("Unclosed subgraph block", MermaidDiagramKind.FLOWCHART)
    }
    return builder.build(direction)
}

private fun parseSubgraphHeader(rest: String, seq: Int): Pair<String, String> {
    if (rest.startsWith('"')) {
        val close = findClosingQuote(rest, 0, '"')
        if (close > 0) {
            val label = normalizeLabel(rest.substring(0, close + 1))
            return "sg_$seq" to label
        }
    }
    val bracketIdx = rest.indexOf('[')
    if (bracketIdx > 0 && rest.endsWith(']')) {
        val id = rest.substring(0, bracketIdx).trim()
        val label = normalizeLabel(rest.substring(bracketIdx + 1, rest.length - 1))
        return id to label.ifEmpty { id }
    }
    val cleaned = normalizeLabel(rest)
    val safeId = cleaned.replace(Regex("[^A-Za-z0-9_.-]+"), "_").trim('_').ifEmpty { "sg_$seq" }
    return (if (cleaned.contains(' ')) "sg_$seq" else safeId) to cleaned
}

private fun parseFlowchartStatement(
    line: String,
    builder: GraphBuilder,
    currentGroup: String?,
) {
    val segments = ArrayList<String>()
    val arrows = ArrayList<FlowArrowToken>()
    var cursor = 0
    while (true) {
        val arrow = findNextFlowArrow(line, cursor) ?: break
        val seg = line.substring(cursor, arrow.start).trim()
        if (seg.isEmpty()) {
            throw MermaidAbortException("Missing source node before arrow", MermaidDiagramKind.FLOWCHART)
        }
        segments += seg
        arrows += arrow
        cursor = arrow.end
    }
    val tail = line.substring(cursor).trim()
    if (arrows.isEmpty()) {
        val refs = splitFanOutNodes(tail)
        if (refs.isEmpty()) throw MermaidAbortException("Unparseable flowchart line", MermaidDiagramKind.FLOWCHART)
        for (rawNode in refs) {
            val ref = parseFlowNodeToken(rawNode)
            builder.ensureNode(ref.id, ref.label, ref.shape, currentGroup)
        }
        return
    }
    if (tail.isEmpty()) {
        throw MermaidAbortException("Incomplete edge missing target node", MermaidDiagramKind.FLOWCHART)
    }
    segments += tail

    val nodeGroups = segments.map { seg ->
        val rawNodes = splitFanOutNodes(seg)
        if (rawNodes.isEmpty()) throw MermaidAbortException("Empty node list in edge", MermaidDiagramKind.FLOWCHART)
        rawNodes.map { raw ->
            val ref = parseFlowNodeToken(raw)
            builder.ensureNode(ref.id, ref.label, ref.shape, currentGroup)
        }
    }

    for (i in arrows.indices) {
        val arrow = arrows[i]
        val left = nodeGroups[i]
        val right = nodeGroups[i + 1]
        if (builder.edges.size + left.size * right.size > MERMAID_MAX_EDGES) {
            throw MermaidAbortException("Edge expansion exceeds $MERMAID_MAX_EDGES connections", MermaidDiagramKind.FLOWCHART)
        }
        for (u in left) {
            for (v in right) {
                builder.addEdge(
                    GraphEdgeSpec(
                        fromId = u.id,
                        toId = v.id,
                        stroke = arrow.stroke,
                        startHead = arrow.startHead,
                        endHead = arrow.endHead,
                        label = arrow.label,
                    ),
                )
            }
        }
    }
}

private fun splitFanOutNodes(segment: String): List<String> {
    val parts = ArrayList<String>(2)
    var inQuote = false
    var paren = 0
    var bracket = 0
    var brace = 0
    var start = 0
    var i = 0
    while (i < segment.length) {
        val ch = segment[i]
        if (ch == '\\' && inQuote) {
            i += 2
            continue
        }
        if (ch == '"') inQuote = !inQuote
        else if (!inQuote) {
            when (ch) {
                '(' -> paren++
                ')' -> if (paren > 0) paren--
                '[' -> bracket++
                ']' -> if (bracket > 0) bracket--
                '{' -> brace++
                '}' -> if (brace > 0) brace--
                '&' -> if (paren == 0 && bracket == 0 && brace == 0) {
                    val piece = segment.substring(start, i).trim()
                    if (piece.isNotEmpty()) parts += piece
                    start = i + 1
                }
            }
        }
        i++
    }
    if (inQuote || paren != 0 || bracket != 0 || brace != 0) {
        throw MermaidAbortException("Unclosed bracket or quote in flowchart node", MermaidDiagramKind.FLOWCHART)
    }
    val last = segment.substring(start).trim()
    if (last.isNotEmpty()) parts += last
    return parts
}

private fun findNextFlowArrow(line: String, fromIndex: Int): FlowArrowToken? {
    var inQuote = false
    var paren = 0
    var bracket = 0
    var brace = 0
    var i = fromIndex
    val n = line.length
    while (i < n) {
        val ch = line[i]
        if (ch == '\\' && inQuote) {
            i += 2
            continue
        }
        if (ch == '"') {
            inQuote = !inQuote
            i++
            continue
        }
        if (inQuote) {
            i++
            continue
        }
        when (ch) {
            '(' -> { paren++; i++; continue }
            ')' -> { if (paren > 0) paren--; i++; continue }
            '[' -> { bracket++; i++; continue }
            ']' -> { if (bracket > 0) bracket--; i++; continue }
            '{' -> { brace++; i++; continue }
            '}' -> { if (brace > 0) brace--; i++; continue }
        }
        if (paren > 0 || bracket > 0 || brace > 0) {
            i++
            continue
        }
        // Recognize arrow tokens preceded by whitespace/terminator, or directly after an id for compact forms like `A-->B`.
        val prevOk = i == fromIndex || line[i - 1].isWhitespace() || line[i - 1] in ")]}\"'`>"
        val compactPrevOk = i > fromIndex && (line[i - 1].isLetterOrDigit() || line[i - 1] == '_')
        // Try labeled inline arrows first: -- text -->, -. text .->, == text ==>
        if (prevOk && ch == '-' && i + 1 < n && line[i + 1] == '-') {
            val endSolid = tryLabeledArrow(line, i, "-->", "---", MermaidStrokeStyle.SOLID, MermaidArrowHead.TRIANGLE, MermaidArrowHead.NONE)
            if (endSolid != null) return endSolid
            val token = matchPlainArrow(line, i)
            if (token != null) return token
        }
        if (prevOk && ch == '-' && i + 1 < n && line[i + 1] == '.') {
            val endDot = tryLabeledArrow(line, i, ".->", ".-", MermaidStrokeStyle.DASHED, MermaidArrowHead.TRIANGLE, MermaidArrowHead.NONE)
            if (endDot != null) return endDot
            val token = matchPlainArrow(line, i)
            if (token != null) return token
        }
        if (prevOk && ch == '=' && i + 1 < n && line[i + 1] == '=') {
            val endThick = tryLabeledArrow(line, i, "==>", "===", MermaidStrokeStyle.THICK, MermaidArrowHead.TRIANGLE, MermaidArrowHead.NONE)
            if (endThick != null) return endThick
            val token = matchPlainArrow(line, i)
            if (token != null) return token
        }
        if (prevOk && (ch == '<' || ch == 'o' || ch == 'x' || ch == '-')) {
            val token = matchPlainArrow(line, i)
            if (token != null) return token
        }
        if (!prevOk && compactPrevOk && (ch == '-' || ch == '=' || ch == '<')) {
            val sub = line.substring(i)
            val isExplicitCompactArrow = sub.startsWith("-->") || sub.startsWith("-.->") ||
                sub.startsWith("==>") || sub.startsWith("---") || sub.startsWith("===") ||
                sub.startsWith("<-->") || sub.startsWith("--o") || sub.startsWith("--x")
            if (isExplicitCompactArrow) {
                val token = matchPlainArrow(line, i)
                if (token != null) return token
            }
        }
        i++
    }
    return null
}

private fun tryLabeledArrow(
    line: String,
    start: Int,
    withHead: String,
    withoutHead: String,
    stroke: MermaidStrokeStyle,
    headType: MermaidArrowHead,
    noHeadType: MermaidArrowHead,
): FlowArrowToken? {
    // Only treat as labeled form when followed by whitespace then non-arrow text (not immediately -->).
    val openerLen = 2
    if (start + openerLen >= line.length || !line[start + openerLen].isWhitespace()) return null
    val contentStart = start + openerLen
    val headIdx = line.indexOf(withHead, contentStart)
    val plainIdx = line.indexOf(withoutHead, contentStart)
    val (closeIdx, closeLen, endHead) = when {
        headIdx > contentStart && (plainIdx < 0 || headIdx <= plainIdx) -> Triple(headIdx, withHead.length, headType)
        plainIdx > contentStart -> Triple(plainIdx, withoutHead.length, noHeadType)
        else -> return null
    }
    val labelText = normalizeLabel(line.substring(contentStart, closeIdx))
    if (labelText.isEmpty()) return null
    return FlowArrowToken(
        start = start,
        end = closeIdx + closeLen,
        stroke = stroke,
        startHead = MermaidArrowHead.NONE,
        endHead = endHead,
        label = labelText,
    )
}

private fun matchPlainArrow(line: String, start: Int): FlowArrowToken? {
    val sub = line.substring(start)
    val spec: Triple<Int, MermaidStrokeStyle, Pair<MermaidArrowHead, MermaidArrowHead>> = when {
        sub.startsWith("<-->") -> Triple(4, MermaidStrokeStyle.SOLID, MermaidArrowHead.TRIANGLE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("o--o") -> Triple(4, MermaidStrokeStyle.SOLID, MermaidArrowHead.HOLLOW_DIAMOND to MermaidArrowHead.HOLLOW_DIAMOND)
        sub.startsWith("x--x") -> Triple(4, MermaidStrokeStyle.SOLID, MermaidArrowHead.CROSS to MermaidArrowHead.CROSS)
        sub.startsWith("-.->") -> Triple(4, MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("-..->") -> Triple(5, MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("---->") -> Triple(5, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("--->") -> Triple(4, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("===>") -> Triple(4, MermaidStrokeStyle.THICK, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("==>") -> Triple(3, MermaidStrokeStyle.THICK, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("-->") -> Triple(3, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        sub.startsWith("--o") -> Triple(3, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.HOLLOW_DIAMOND)
        sub.startsWith("--x") -> Triple(3, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.CROSS)
        sub.startsWith("-.-") -> Triple(3, MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE to MermaidArrowHead.NONE)
        sub.startsWith("----") -> Triple(4, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.NONE)
        sub.startsWith("---") -> Triple(3, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.NONE)
        sub.startsWith("===") -> Triple(3, MermaidStrokeStyle.THICK, MermaidArrowHead.NONE to MermaidArrowHead.NONE)
        sub.startsWith("->") -> Triple(2, MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE to MermaidArrowHead.TRIANGLE)
        else -> return null
    }
    var end = start + spec.first
    val afterOk = end == line.length || line[end].isWhitespace() || line[end] == '|' || line[end].isLetterOrDigit() || line[end] == '_' || line[end] == '"'
    if (!afterOk) return null
    // Guard against matching `o--o` prefix inside an identifier like `foo--bar`
    if (sub[0] == 'o' || sub[0] == 'x') {
        if (start > 0 && line[start - 1].isLetterOrDigit()) return null
    }
    // Consume optional pipe label `|...|`
    var label = ""
    var wsEnd = end
    while (wsEnd < line.length && line[wsEnd].isWhitespace()) wsEnd++
    if (wsEnd < line.length && line[wsEnd] == '|') {
        val closePipe = findClosingPipe(line, wsEnd + 1)
            ?: throw MermaidAbortException("Unclosed edge label pipe", MermaidDiagramKind.FLOWCHART)
        label = normalizeLabel(line.substring(wsEnd + 1, closePipe))
        end = closePipe + 1
    }
    return FlowArrowToken(
        start = start,
        end = end,
        stroke = spec.second,
        startHead = spec.third.first,
        endHead = spec.third.second,
        label = label,
    )
}

private fun findClosingPipe(line: String, start: Int): Int? {
    var inQuote = false
    var i = start
    while (i < line.length) {
        val ch = line[i]
        if (ch == '\\' && inQuote) {
            i += 2
            continue
        }
        if (ch == '"') inQuote = !inQuote
        else if (ch == '|' && !inQuote) return i
        i++
    }
    return null
}

private fun findClosingQuote(line: String, start: Int, quote: Char): Int {
    var i = start + 1
    while (i < line.length) {
        val ch = line[i]
        if (ch == '\\') {
            i += 2
            continue
        }
        if (ch == quote) return i
        i++
    }
    return -1
}

private val NODE_CLASS_SUFFIX_RE = Regex(""":::[A-Za-z0-9_-]+$""")

private fun parseFlowNodeToken(rawToken: String): ParsedNodeRef {
    val token = rawToken.trim().replace(NODE_CLASS_SUFFIX_RE, "").trim()
    if (token.isEmpty()) throw MermaidAbortException("Empty flowchart node token", MermaidDiagramKind.FLOWCHART)
    val delimIdx = token.indexOfFirst { it == '[' || it == '(' || it == '{' || it == '>' }
    if (delimIdx < 0) {
        if (token.contains(' ')) {
            throw MermaidAbortException("Invalid bare node id", MermaidDiagramKind.FLOWCHART)
        }
        return ParsedNodeRef(id = token, label = null, shape = null)
    }
    if (delimIdx == 0) {
        throw MermaidAbortException("Node missing id before shape delimiter", MermaidDiagramKind.FLOWCHART)
    }
    val id = token.substring(0, delimIdx).trim()
    val shapePart = token.substring(delimIdx).trim()
    val (shape, inner) = when {
        shapePart.startsWith("([") && shapePart.endsWith("])") && shapePart.length >= 4 ->
            MermaidNodeShape.STADIUM to shapePart.substring(2, shapePart.length - 2)
        shapePart.startsWith("[[") && shapePart.endsWith("]]") && shapePart.length >= 4 ->
            MermaidNodeShape.SUBROUTINE to shapePart.substring(2, shapePart.length - 2)
        shapePart.startsWith("[(") && shapePart.endsWith(")]") && shapePart.length >= 4 ->
            MermaidNodeShape.DATABASE to shapePart.substring(2, shapePart.length - 2)
        shapePart.startsWith("(((") && shapePart.endsWith(")))") && shapePart.length >= 6 ->
            MermaidNodeShape.CIRCLE to shapePart.substring(3, shapePart.length - 3)
        shapePart.startsWith("((") && shapePart.endsWith("))") && shapePart.length >= 4 ->
            MermaidNodeShape.CIRCLE to shapePart.substring(2, shapePart.length - 2)
        shapePart.startsWith("{{") && shapePart.endsWith("}}") && shapePart.length >= 4 ->
            MermaidNodeShape.HEXAGON to shapePart.substring(2, shapePart.length - 2)
        (shapePart.startsWith("[/") && shapePart.endsWith("/]")) ||
            (shapePart.startsWith("[\\") && shapePart.endsWith("\\]")) ||
            (shapePart.startsWith("[/") && shapePart.endsWith("\\]")) ||
            (shapePart.startsWith("[\\") && shapePart.endsWith("/]")) ->
            MermaidNodeShape.PARALLELOGRAM to shapePart.substring(2, shapePart.length - 2)
        shapePart.startsWith("[") && shapePart.endsWith("]") && shapePart.length >= 2 ->
            MermaidNodeShape.RECT to shapePart.substring(1, shapePart.length - 1)
        shapePart.startsWith("(") && shapePart.endsWith(")") && shapePart.length >= 2 ->
            MermaidNodeShape.ROUND to shapePart.substring(1, shapePart.length - 1)
        shapePart.startsWith("{") && shapePart.endsWith("}") && shapePart.length >= 2 ->
            MermaidNodeShape.DIAMOND to shapePart.substring(1, shapePart.length - 1)
        shapePart.startsWith(">") && shapePart.endsWith("]") && shapePart.length >= 2 ->
            MermaidNodeShape.ASYMMETRIC to shapePart.substring(1, shapePart.length - 1)
        else -> throw MermaidAbortException("Unclosed or invalid node shape syntax", MermaidDiagramKind.FLOWCHART)
    }
    return ParsedNodeRef(id = id, label = normalizeLabel(inner).ifEmpty { id }, shape = shape)
}

// ---------------------------------------------------------------------------
// 2. Sequence Diagram Parser & Layout
// ---------------------------------------------------------------------------

private data class SeqParticipant(
    val id: String,
    var label: String,
    var isActor: Boolean = false,
)

private sealed class SeqEvent {
    data class Message(
        val fromId: String,
        val toId: String,
        val label: String,
        val stroke: MermaidStrokeStyle,
        val startHead: MermaidArrowHead,
        val endHead: MermaidArrowHead,
        val activateTarget: Boolean,
        val deactivateSource: Boolean,
    ) : SeqEvent()

    data class Note(val position: String, val ids: List<String>, val text: String) : SeqEvent()
    data class FrameStart(val kindLabel: String, val label: String) : SeqEvent()
    data class FrameDivider(val label: String) : SeqEvent()
    data object FrameEnd : SeqEvent()
    data class Activate(val id: String) : SeqEvent()
    data class Deactivate(val id: String) : SeqEvent()
}

private val SEQ_PARTICIPANT_RE = Regex(
    """^(?:create\s+)?(participant|actor)\s+([^\s]+)(?:\s+as\s+(.+))?$""",
    RegexOption.IGNORE_CASE,
)
private val SEQ_NOTE_RE = Regex(
    """^Note\s+(left of|right of|over)\s+([^:]+):\s*(.*)$""",
    RegexOption.IGNORE_CASE,
)
private val SEQ_FRAME_START_RE = Regex(
    """^(alt|opt|loop|par|critical|break|rect)\b\s*(.*)$""",
    RegexOption.IGNORE_CASE,
)
private val SEQ_FRAME_DIV_RE = Regex(
    """^(else|and|option)\b\s*(.*)$""",
    RegexOption.IGNORE_CASE,
)
private val SEQ_ACTIVATE_RE = Regex("""^(activate|deactivate)\s+(.+)$""", RegexOption.IGNORE_CASE)
private val SEQ_MSG_RE = Regex(
    """^([^\s:<>=-]+)\s*(<<-->>|<<->>|-->>|->>|--x|-x|--\)|-\)|-->|->)\s*([+-])?\s*([^\s:]+)\s*:\s*(.*)$""",
)

private fun parseSequenceDiagram(lines: List<String>): MermaidScene {
    val participants = LinkedHashMap<String, SeqParticipant>()
    val events = ArrayList<SeqEvent>()
    var frameDepth = 0
    var autonumber = false
    var msgCount = 0

    fun ensureParticipant(id: String, label: String? = null, isActor: Boolean = false): SeqParticipant {
        val cleanId = id.trim()
        val existing = participants[cleanId]
        if (existing != null) {
            if (!label.isNullOrEmpty()) existing.label = label
            if (isActor) existing.isActor = true
            return existing
        }
        if (participants.size >= MERMAID_MAX_PARTICIPANTS) {
            throw MermaidAbortException("Sequence diagram exceeds $MERMAID_MAX_PARTICIPANTS participants", MermaidDiagramKind.SEQUENCE)
        }
        return SeqParticipant(cleanId, label?.ifEmpty { cleanId } ?: cleanId, isActor).also {
            participants[cleanId] = it
        }
    }

    for (raw in lines) {
        val line = stripTrailingSemicolon(raw)
        if (line.isEmpty()) continue
        if (line.equals("autonumber", ignoreCase = true)) {
            autonumber = true
            continue
        }
        if (line.startsWith("title", ignoreCase = true) && (line.length == 5 || line[5].isWhitespace() || line[5] == ':')) {
            continue
        }
        if (line.equals("end", ignoreCase = true)) {
            if (frameDepth <= 0) {
                throw MermaidAbortException("Unexpected 'end' in sequenceDiagram", MermaidDiagramKind.SEQUENCE)
            }
            frameDepth--
            events += SeqEvent.FrameEnd
            continue
        }
        val participantMatch = SEQ_PARTICIPANT_RE.matchEntire(line)
        if (participantMatch != null) {
            val isActor = participantMatch.groupValues[1].equals("actor", ignoreCase = true)
            val id = participantMatch.groupValues[2].trim()
            val alias = participantMatch.groupValues[3].takeIf { it.isNotBlank() }?.let(::normalizeLabel)
            ensureParticipant(id, alias, isActor)
            continue
        }

        val activateMatch = SEQ_ACTIVATE_RE.matchEntire(line)
        if (activateMatch != null) {
            val isActivate = activateMatch.groupValues[1].equals("activate", ignoreCase = true)
            val id = activateMatch.groupValues[2].trim()
            ensureParticipant(id)
            events += if (isActivate) SeqEvent.Activate(id) else SeqEvent.Deactivate(id)
            continue
        }

        val noteMatch = SEQ_NOTE_RE.matchEntire(line)
        if (noteMatch != null) {
            val pos = noteMatch.groupValues[1].lowercase(Locale.ROOT)
            val ids = noteMatch.groupValues[2].split(',').map { it.trim() }.filter { it.isNotEmpty() }
            if (ids.isEmpty()) throw MermaidAbortException("Note missing participant", MermaidDiagramKind.SEQUENCE)
            ids.forEach { ensureParticipant(it) }
            events += SeqEvent.Note(pos, ids, normalizeLabel(noteMatch.groupValues[3]))
            continue
        }

        val frameStartMatch = SEQ_FRAME_START_RE.matchEntire(line)
        if (frameStartMatch != null) {
            if (frameDepth >= MERMAID_MAX_DEPTH) {
                throw MermaidAbortException("Sequence fragment nesting exceeds depth limit", MermaidDiagramKind.SEQUENCE)
            }
            val kindLabel = frameStartMatch.groupValues[1].lowercase(Locale.ROOT)
            val label = normalizeLabel(frameStartMatch.groupValues[2])
            frameDepth++
            events += SeqEvent.FrameStart(kindLabel, label)
            continue
        }

        val frameDivMatch = SEQ_FRAME_DIV_RE.matchEntire(line)
        if (frameDivMatch != null) {
            if (frameDepth <= 0) {
                throw MermaidAbortException("Unexpected '${frameDivMatch.groupValues[1]}' outside sequence fragment", MermaidDiagramKind.SEQUENCE)
            }
            events += SeqEvent.FrameDivider(normalizeLabel(frameDivMatch.groupValues[2]))
            continue
        }

        val msgMatch = SEQ_MSG_RE.matchEntire(line)
            ?: throw MermaidAbortException("Unparseable sequenceDiagram line", MermaidDiagramKind.SEQUENCE)
        if (++msgCount > MERMAID_MAX_EDGES) {
            throw MermaidAbortException("Sequence diagram exceeds $MERMAID_MAX_EDGES messages", MermaidDiagramKind.SEQUENCE)
        }
        val fromId = msgMatch.groupValues[1].trim()
        val arrowRaw = msgMatch.groupValues[2]
        val shorthand = msgMatch.groupValues[3]
        val toId = msgMatch.groupValues[4].trim()
        val rawLabel = normalizeLabel(msgMatch.groupValues[5])
        val label = if (autonumber) "$msgCount. $rawLabel".trim() else rawLabel
        ensureParticipant(fromId)
        ensureParticipant(toId)
        val (stroke, startHead, endHead) = when (arrowRaw) {
            "<<-->>" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.TRIANGLE, MermaidArrowHead.TRIANGLE)
            "<<->>" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.TRIANGLE, MermaidArrowHead.TRIANGLE)
            "-->>" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE, MermaidArrowHead.TRIANGLE)
            "->>" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.TRIANGLE)
            "--x" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE, MermaidArrowHead.CROSS)
            "-x" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.CROSS)
            "--)" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE, MermaidArrowHead.OPEN)
            "-)" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.OPEN)
            "-->" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE, MermaidArrowHead.OPEN)
            else -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.OPEN)
        }
        events += SeqEvent.Message(
            fromId = fromId,
            toId = toId,
            label = label,
            stroke = stroke,
            startHead = startHead,
            endHead = endHead,
            activateTarget = shorthand == "+",
            deactivateSource = shorthand == "-",
        )
    }

    if (frameDepth != 0) {
        throw MermaidAbortException("Unclosed sequence fragment block", MermaidDiagramKind.SEQUENCE)
    }
    if (participants.isEmpty()) {
        throw MermaidAbortException("Sequence diagram contains no participants", MermaidDiagramKind.SEQUENCE)
    }

    return layoutSequenceDiagram(participants.values.toList(), events)
}

private data class OpenSeqFrame(
    val id: String,
    val kindLabel: String,
    val label: String,
    val depth: Int,
    val topY: Float,
    val dividers: MutableList<MermaidGroupDivider> = mutableListOf(),
)

private fun layoutSequenceDiagram(
    participants: List<SeqParticipant>,
    events: List<SeqEvent>,
): MermaidScene {
    val pIdx = HashMap<String, Int>(participants.size * 2)
    participants.forEachIndexed { i, p -> pIdx[p.id] = i }

    val pWidths = participants.map { p ->
        val wrapped = wrapLabel(p.label, 18, 2)
        val (tw, _) = measureMultiline(wrapped, 12f, 15f)
        max(88f, tw + 26f)
    }
    val pHeights = participants.map { p -> if (p.isActor) 58f else 42f }
    val headerBottom = pHeights.maxOrNull() ?: 42f

    // Compute horizontal center spacings, expanded when adjacent message labels are wide.
    val gaps = FloatArray(max(0, participants.size - 1)) { i ->
        max(132f, (pWidths[i] + pWidths[i + 1]) * 0.5f + 34f)
    }
    for (ev in events) {
        if (ev is SeqEvent.Message && ev.fromId != ev.toId && ev.label.isNotEmpty()) {
            val a = pIdx[ev.fromId] ?: continue
            val b = pIdx[ev.toId] ?: continue
            val lo = min(a, b)
            val hi = max(a, b)
            if (hi == lo + 1) {
                val (lw, _) = measureMultiline(wrapLabel(ev.label, 28, 2), 11f, 14f)
                gaps[lo] = max(gaps[lo], lw + 36f)
            }
        }
    }

    val centerX = FloatArray(participants.size)
    var cx = pWidths[0] / 2f + 24f
    centerX[0] = cx
    for (i in 1 until participants.size) {
        cx += gaps[i - 1]
        centerX[i] = cx
    }

    val topY = 24f
    var cursorY = topY + headerBottom + 24f
    val edges = ArrayList<MermaidEdge>()
    val notes = ArrayList<MermaidNote>()
    val completedFrames = ArrayList<MermaidGroup>()
    val frameStack = ArrayDeque<OpenSeqFrame>()
    val activeStacks = participants.associate { it.id to ArrayDeque<Float>() }
    val completedActivations = participants.associate { it.id to ArrayList<MermaidActivation>() }
    var frameSeq = 0

    var minX = 24f
    var maxX = centerX.last() + pWidths.last() / 2f + 24f

    for (ev in events) {
        when (ev) {
            is SeqEvent.Activate -> {
                activeStacks[ev.id]?.addLast(cursorY - 6f)
            }
            is SeqEvent.Deactivate -> {
                val stack = activeStacks[ev.id]
                if (stack != null && stack.isNotEmpty()) {
                    val startY = stack.removeLast()
                    completedActivations[ev.id]?.add(
                        MermaidActivation(startY, max(startY + 14f, cursorY + 4f), stack.size),
                    )
                }
            }
            is SeqEvent.FrameStart -> {
                frameStack.addLast(
                    OpenSeqFrame(
                        id = "seq_frame_${++frameSeq}",
                        kindLabel = ev.kindLabel,
                        label = ev.label,
                        depth = frameStack.size,
                        topY = cursorY,
                    ),
                )
                cursorY += 32f
            }
            is SeqEvent.FrameDivider -> {
                val top = frameStack.lastOrNull()
                if (top != null) {
                    top.dividers += MermaidGroupDivider(y = cursorY, label = ev.label)
                    cursorY += 28f
                }
            }
            is SeqEvent.FrameEnd -> {
                val frame = frameStack.removeLastOrNull()
                if (frame != null) {
                    val bottom = cursorY + 8f
                    val inset = 14f + frame.depth * 10f
                    val fx = max(12f, inset)
                    val fw = max(120f, (maxX - fx) - inset)
                    val tone = when (frame.kindLabel) {
                        "critical", "break" -> MermaidColorTone.DANGER
                        "loop" -> MermaidColorTone.ACCENT
                        "alt", "opt" -> MermaidColorTone.SPECIAL
                        "par" -> MermaidColorTone.SUCCESS
                        else -> MermaidColorTone.SUBTLE
                    }
                    completedFrames += MermaidGroup(
                        id = frame.id,
                        label = frame.label,
                        x = fx,
                        y = frame.topY,
                        width = fw,
                        height = max(36f, bottom - frame.topY),
                        depth = frame.depth,
                        kindLabel = frame.kindLabel,
                        dividers = frame.dividers.toList(),
                        tone = tone,
                    )
                    cursorY = bottom + 14f
                }
            }
            is SeqEvent.Note -> {
                val wrapped = wrapLabel(ev.text, 24, 4)
                val (nw, nh) = measureMultiline(wrapped, 11f, 15f)
                val boxW = max(84f, nw + 22f)
                val boxH = max(32f, nh + 16f)
                val firstX = centerX[pIdx[ev.ids.first()] ?: 0]
                val nx = when {
                    ev.position == "left of" -> firstX - boxW - 18f
                    ev.position == "right of" -> firstX + 18f
                    ev.ids.size >= 2 -> {
                        val lastX = centerX[pIdx[ev.ids.last()] ?: 0]
                        val lo = min(firstX, lastX)
                        val hi = max(firstX, lastX)
                        val spanW = max(boxW, hi - lo + 32f)
                        notes += MermaidNote(wrapped, (lo + hi) / 2f - spanW / 2f, cursorY, spanW, boxH)
                        minX = min(minX, (lo + hi) / 2f - spanW / 2f - 16f)
                        maxX = max(maxX, (lo + hi) / 2f + spanW / 2f + 16f)
                        cursorY += boxH + 18f
                        continue
                    }
                    else -> firstX - boxW / 2f
                }
                notes += MermaidNote(wrapped, nx, cursorY, boxW, boxH)
                minX = min(minX, nx - 16f)
                maxX = max(maxX, nx + boxW + 16f)
                cursorY += boxH + 18f
            }
            is SeqEvent.Message -> {
                val fi = pIdx[ev.fromId] ?: continue
                val ti = pIdx[ev.toId] ?: continue
                val fx = centerX[fi]
                val tx = centerX[ti]
                val wrapped = if (ev.label.isNotEmpty()) wrapLabel(ev.label, 28, 2) else ""
                val (lw, lh) = measureMultiline(wrapped, 11f, 14f)
                if (fi == ti) {
                    val loopW = max(46f, 40f)
                    val y1 = cursorY + 12f
                    val y2 = y1 + max(24f, lh + 10f)
                    edges += MermaidEdge(
                        fromId = ev.fromId,
                        toId = ev.toId,
                        points = listOf(
                            MermaidPoint(fx, y1),
                            MermaidPoint(fx + loopW, y1),
                            MermaidPoint(fx + loopW, y2),
                            MermaidPoint(fx, y2),
                        ),
                        stroke = ev.stroke,
                        startHead = ev.startHead,
                        endHead = ev.endHead,
                        label = wrapped,
                        labelX = fx + loopW + 10f,
                        labelY = (y1 + y2) / 2f,
                        isSelfLoop = true,
                    )
                    maxX = max(maxX, fx + loopW + lw + 36f)
                    cursorY = y2 + 22f
                } else {
                    val yLine = cursorY + (if (wrapped.isNotEmpty()) lh + 6f else 12f)
                    val midX = (fx + tx) / 2f
                    edges += MermaidEdge(
                        fromId = ev.fromId,
                        toId = ev.toId,
                        points = listOf(MermaidPoint(fx, yLine), MermaidPoint(tx, yLine)),
                        stroke = ev.stroke,
                        startHead = ev.startHead,
                        endHead = ev.endHead,
                        label = wrapped,
                        labelX = midX,
                        labelY = yLine - lh * 0.5f - 6f,
                    )
                    if (ev.activateTarget) {
                        activeStacks[ev.toId]?.addLast(yLine)
                    }
                    if (ev.deactivateSource) {
                        val stack = activeStacks[ev.fromId]
                        if (stack != null && stack.isNotEmpty()) {
                            val startY = stack.removeLast()
                            completedActivations[ev.fromId]?.add(
                                MermaidActivation(startY, max(startY + 14f, yLine + 2f), stack.size),
                            )
                        }
                    }
                    cursorY = yLine + 26f
                }
            }
        }
    }

    val lifelineBottom = cursorY + 12f
    // Close any un-deactivated activations gracefully at lifeline end.
    for (p in participants) {
        val stack = activeStacks[p.id] ?: continue
        while (stack.isNotEmpty()) {
            val startY = stack.removeLast()
            completedActivations[p.id]?.add(MermaidActivation(startY, lifelineBottom - 6f, stack.size))
        }
    }

    // Shift everything right if a left-of note went past 24f.
    val shiftX = if (minX < 24f) 24f - minX else 0f
    val nodes = participants.mapIndexed { i, p ->
        val w = pWidths[i]
        val h = pHeights[i]
        MermaidNode(
            id = p.id,
            label = wrapLabel(p.label, 18, 2),
            x = centerX[i] - w / 2f + shiftX,
            y = topY + (headerBottom - h) / 2f,
            width = w,
            height = h,
            shape = if (p.isActor) MermaidNodeShape.ACTOR else MermaidNodeShape.PARTICIPANT,
        )
    }
    val lifelines = participants.mapIndexed { i, p ->
        MermaidLifeline(
            id = p.id,
            x = centerX[i] + shiftX,
            topY = topY + headerBottom,
            bottomY = lifelineBottom,
            activations = completedActivations[p.id].orEmpty().sortedBy { it.topY },
        )
    }
    val shiftedFrames = completedFrames.sortedBy { it.depth }.map { f ->
        val availW = (maxX + shiftX - 16f - (f.x + shiftX)).coerceAtLeast(80f)
        f.copy(x = f.x + shiftX, width = max(f.width, (maxX - minX) - (f.depth * 20f) - 24f).coerceAtMost(availW))
    }
    val shiftedNotes = notes.map { it.copy(x = it.x + shiftX) }
    val shiftedEdges = edges.map { e ->
        e.copy(
            points = e.points.map { MermaidPoint(it.x + shiftX, it.y) },
            labelX = e.labelX + shiftX,
        )
    }
    return MermaidScene(
        kind = MermaidDiagramKind.SEQUENCE,
        width = max(maxX + shiftX, 180f),
        height = lifelineBottom + 24f,
        groups = shiftedFrames,
        lifelines = lifelines,
        nodes = nodes,
        edges = shiftedEdges,
        notes = shiftedNotes,
    )
}

// ---------------------------------------------------------------------------
// 3. State Diagram Parser
// ---------------------------------------------------------------------------

private val STATE_DECL_ALIAS_RE = Regex("""^state\s+"([^"]+)"\s+as\s+([A-Za-z0-9_.-]+)\s*$""", RegexOption.IGNORE_CASE)
private val STATE_COMPOSITE_ALIAS_RE = Regex("""^state\s+"([^"]+)"\s+as\s+([A-Za-z0-9_.-]+)\s*\{\s*$""", RegexOption.IGNORE_CASE)
private val STATE_COMPOSITE_RE = Regex("""^state\s+([A-Za-z0-9_.-]+)\s*\{\s*$""", RegexOption.IGNORE_CASE)
private val STATE_STEREOTYPE_RE = Regex("""^state\s+([A-Za-z0-9_.-]+)\s*<<\s*(fork|join|choice)\s*>>\s*$""", RegexOption.IGNORE_CASE)
private val STATE_NOTE_RE = Regex("""^note\s+(left of|right of)\s+([A-Za-z0-9_.-]+)\s*:\s*(.*)$""", RegexOption.IGNORE_CASE)
private val STATE_DIR_RE = Regex("""^direction\s+(TD|TB|BT|LR|RL)\s*$""", RegexOption.IGNORE_CASE)
private val STATE_TRANSITION_RE = Regex("""^(\[\*\]|[A-Za-z0-9_.-]+)\s*-->\s*(\[\*\]|[A-Za-z0-9_.-]+)(?:\s*:\s*(.*))?$""")
private val STATE_DESC_RE = Regex("""^([A-Za-z0-9_.-]+)\s*:\s*(.+)$""")

private fun parseStateDiagram(lines: List<String>): MermaidScene {
    val builder = GraphBuilder(MermaidDiagramKind.STATE)
    val groupStack = ArrayDeque<String>()
    var direction = GraphDirection.TD
    var startSeq = 0
    var endSeq = 0

    fun ensureStateNode(id: String, label: String? = null, shape: MermaidNodeShape? = null, grp: String? = null, tone: MermaidColorTone? = null): GraphNodeSpec {
        val existing = builder.nodes[id.trim()]
        if (existing != null) {
            if (!label.isNullOrEmpty() && (existing.label == existing.id || existing.label.isEmpty())) {
                existing.label = label
            }
            if (shape != null) {
                existing.shape = shape
            }
            return existing
        }
        return builder.ensureNode(
            id = id,
            label = label ?: id,
            shape = shape ?: MermaidNodeShape.ROUND,
            groupId = grp,
            tone = tone,
        )
    }

    for (raw in lines) {
        val line = stripTrailingSemicolon(raw)
        if (line.isEmpty() || line == "--") continue
        if (line == "}") {
            if (groupStack.isEmpty()) {
                throw MermaidAbortException("Unexpected '}' in stateDiagram", MermaidDiagramKind.STATE)
            }
            groupStack.removeLast()
            continue
        }
        val dirMatch = STATE_DIR_RE.matchEntire(line)
        if (dirMatch != null) {
            if (groupStack.isEmpty()) {
                direction = when (dirMatch.groupValues[1].uppercase(Locale.ROOT)) {
                    "BT" -> GraphDirection.BT
                    "LR" -> GraphDirection.LR
                    "RL" -> GraphDirection.RL
                    else -> GraphDirection.TD
                }
            }
            continue
        }

        val compAliasMatch = STATE_COMPOSITE_ALIAS_RE.matchEntire(line)
        if (compAliasMatch != null) {
            if (groupStack.size >= MERMAID_MAX_DEPTH) {
                throw MermaidAbortException("Composite state nesting exceeds depth limit", MermaidDiagramKind.STATE)
            }
            val label = normalizeLabel(compAliasMatch.groupValues[1])
            val id = compAliasMatch.groupValues[2]
            builder.addGroup(GraphGroupSpec(id, label, groupStack.lastOrNull(), groupStack.size, kindLabel = "state"))
            groupStack.addLast(id)
            continue
        }

        val compMatch = STATE_COMPOSITE_RE.matchEntire(line)
        if (compMatch != null) {
            if (groupStack.size >= MERMAID_MAX_DEPTH) {
                throw MermaidAbortException("Composite state nesting exceeds depth limit", MermaidDiagramKind.STATE)
            }
            val id = compMatch.groupValues[1]
            builder.addGroup(GraphGroupSpec(id, id, groupStack.lastOrNull(), groupStack.size, kindLabel = "state"))
            groupStack.addLast(id)
            continue
        }

        val aliasMatch = STATE_DECL_ALIAS_RE.matchEntire(line)
        if (aliasMatch != null) {
            val label = normalizeLabel(aliasMatch.groupValues[1])
            val id = aliasMatch.groupValues[2]
            ensureStateNode(id, label, MermaidNodeShape.ROUND, groupStack.lastOrNull()).label = label
            continue
        }

        val stereoMatch = STATE_STEREOTYPE_RE.matchEntire(line)
        if (stereoMatch != null) {
            val id = stereoMatch.groupValues[1]
            val kind = stereoMatch.groupValues[2].lowercase(Locale.ROOT)
            val shape = if (kind == "choice") MermaidNodeShape.DIAMOND else MermaidNodeShape.STATE_BAR
            val node = ensureStateNode(id, if (kind == "choice") "?" else "", shape, groupStack.lastOrNull())
            node.label = if (kind == "choice") "?" else ""
            node.shape = shape
            continue
        }

        val noteMatch = STATE_NOTE_RE.matchEntire(line)
        if (noteMatch != null) {
            val side = if (noteMatch.groupValues[1].startsWith("left", ignoreCase = true)) "left" else "right"
            val target = noteMatch.groupValues[2]
            val text = normalizeLabel(noteMatch.groupValues[3])
            ensureStateNode(target, grp = groupStack.lastOrNull())
            builder.notes += GraphNoteSpec(target, text, side)
            continue
        }

        val transMatch = STATE_TRANSITION_RE.matchEntire(line)
        if (transMatch != null) {
            val rawFrom = transMatch.groupValues[1]
            val rawTo = transMatch.groupValues[2]
            val label = normalizeLabel(transMatch.groupValues[3])
            val grp = groupStack.lastOrNull()
            val fromId = if (rawFrom == "[*]") {
                val sid = "${grp ?: "root"}__start_${++startSeq}"
                builder.ensureNode(sid, "", MermaidNodeShape.STATE_START, grp, MermaidColorTone.ACCENT).id
            } else {
                ensureStateNode(rawFrom, grp = grp).id
            }
            val toId = if (rawTo == "[*]") {
                val eid = "${grp ?: "root"}__end_${++endSeq}"
                builder.ensureNode(eid, "", MermaidNodeShape.STATE_END, grp, MermaidColorTone.DANGER).id
            } else {
                ensureStateNode(rawTo, grp = grp).id
            }
            builder.addEdge(
                GraphEdgeSpec(
                    fromId = fromId,
                    toId = toId,
                    stroke = MermaidStrokeStyle.SOLID,
                    endHead = MermaidArrowHead.TRIANGLE,
                    label = label,
                ),
            )
            continue
        }

        val descMatch = STATE_DESC_RE.matchEntire(line)
        if (descMatch != null) {
            val id = descMatch.groupValues[1]
            val desc = normalizeLabel(descMatch.groupValues[2])
            val node = ensureStateNode(id, desc, grp = groupStack.lastOrNull())
            node.label = desc
            continue
        }

        throw MermaidAbortException("Unparseable stateDiagram line", MermaidDiagramKind.STATE)
    }

    if (groupStack.isNotEmpty()) {
        throw MermaidAbortException("Unclosed composite state block", MermaidDiagramKind.STATE)
    }
    return builder.build(direction)
}

// ---------------------------------------------------------------------------
// 4. Class Diagram Parser
// ---------------------------------------------------------------------------

private val CLASS_BLOCK_OPEN_RE = Regex("""^class\s+([A-Za-z0-9_~.-]+)(?:\["([^"]+)"\])?(?:\s+([A-Za-z0-9_]+))?\s*\{\s*$""")
private val CLASS_BLOCK_INLINE_RE = Regex("""^class\s+([A-Za-z0-9_~.-]+)\s*\{(.*)\}\s*$""")
private val CLASS_DECL_ONLY_RE = Regex("""^class\s+([A-Za-z0-9_~.-]+)(?:\["([^"]+)"\])?\s*$""")
private val CLASS_NAMESPACE_RE = Regex("""^namespace\s+([A-Za-z0-9_.-]+)\s*\{\s*$""")
private val CLASS_STEREOTYPE_RE = Regex("""^<<\s*([^>]+)\s*>>\s*([A-Za-z0-9_~.-]+)?\s*$""")
private val CLASS_INLINE_MEMBER_RE = Regex("""^([A-Za-z0-9_~.-]+)\s*:\s*(.+)$""")
private val CLASS_RELATION_RE = Regex(
    """^([A-Za-z0-9_~.-]+)(?:\s+"([^"]*)")?\s*(<\|--|--\|>|<\|\.\.|\.\.\|>|\*--|--\*|o--|--o|<-->|-->|<--|\.\.>|\.\.<|<\.\.|--|\.\.)\s*(?:"([^"]*)"\s+)?([A-Za-z0-9_~.-]+)(?:\s*:\s*(.*))?$""",
)

private fun parseClassDiagram(lines: List<String>): MermaidScene {
    val builder = GraphBuilder(MermaidDiagramKind.CLASS)
    var activeClass: GraphNodeSpec? = null
    val nsStack = ArrayDeque<String>()

    fun addMember(node: GraphNodeSpec, rawMember: String) {
        val m = rawMember.trim()
        if (m.isEmpty()) return
        val stereo = Regex("""^<<\s*([^>]+)\s*>>$""").matchEntire(m)
        if (stereo != null) {
            node.stereotype = "«${stereo.groupValues[1].trim()}»"
            return
        }
        val clean = if (m.length > 52) m.take(51) + "…" else m
        val looksMethod = clean.contains('(') && clean.contains(')')
        if (looksMethod) {
            if (node.methods.size < MERMAID_MAX_MEMBERS_PER_BOX) node.methods += clean
        } else {
            if (node.fields.size < MERMAID_MAX_MEMBERS_PER_BOX) node.fields += clean
        }
    }

    for (raw in lines) {
        val line = stripTrailingSemicolon(raw)
        if (line.isEmpty()) continue
        if (line.startsWith("note ", ignoreCase = true) || line.startsWith("direction ", ignoreCase = true)) continue

        if (activeClass != null) {
            if (line == "}") {
                activeClass = null
                continue
            }
            addMember(activeClass, line)
            continue
        }

        if (line == "}") {
            if (nsStack.isEmpty()) {
                throw MermaidAbortException("Unexpected '}' in classDiagram", MermaidDiagramKind.CLASS)
            }
            nsStack.removeLast()
            continue
        }

        val nsMatch = CLASS_NAMESPACE_RE.matchEntire(line)
        if (nsMatch != null) {
            if (nsStack.size >= MERMAID_MAX_DEPTH) {
                throw MermaidAbortException("Namespace nesting exceeds depth limit", MermaidDiagramKind.CLASS)
            }
            val ns = nsMatch.groupValues[1]
            builder.addGroup(GraphGroupSpec(ns, ns, nsStack.lastOrNull(), nsStack.size, kindLabel = "namespace"))
            nsStack.addLast(ns)
            continue
        }

        val inlineBlockMatch = CLASS_BLOCK_INLINE_RE.matchEntire(line)
        if (inlineBlockMatch != null) {
            val id = inlineBlockMatch.groupValues[1]
            val node = builder.ensureNode(id, id, MermaidNodeShape.CLASS_BOX, nsStack.lastOrNull())
            node.shape = MermaidNodeShape.CLASS_BOX
            inlineBlockMatch.groupValues[2].split(';').forEach { addMember(node, it) }
            continue
        }

        val openBlockMatch = CLASS_BLOCK_OPEN_RE.matchEntire(line)
        if (openBlockMatch != null) {
            val id = openBlockMatch.groupValues[1]
            val alias = openBlockMatch.groupValues[2].takeIf { it.isNotBlank() }?.let(::normalizeLabel)
            val node = builder.ensureNode(id, alias ?: id, MermaidNodeShape.CLASS_BOX, nsStack.lastOrNull())
            node.shape = MermaidNodeShape.CLASS_BOX
            activeClass = node
            continue
        }

        val declMatch = CLASS_DECL_ONLY_RE.matchEntire(line)
        if (declMatch != null) {
            val id = declMatch.groupValues[1]
            val alias = declMatch.groupValues[2].takeIf { it.isNotBlank() }?.let(::normalizeLabel)
            val node = builder.ensureNode(id, alias ?: id, MermaidNodeShape.CLASS_BOX, nsStack.lastOrNull())
            node.shape = MermaidNodeShape.CLASS_BOX
            continue
        }

        val stereoMatch = CLASS_STEREOTYPE_RE.matchEntire(line)
        if (stereoMatch != null) {
            val stereo = stereoMatch.groupValues[1].trim()
            val target = stereoMatch.groupValues[2].trim()
            if (target.isNotEmpty()) {
                val node = builder.ensureNode(target, target, MermaidNodeShape.CLASS_BOX, nsStack.lastOrNull())
                node.shape = MermaidNodeShape.CLASS_BOX
                node.stereotype = "«$stereo»"
            }
            continue
        }

        val relMatch = CLASS_RELATION_RE.matchEntire(line)
        if (relMatch != null) {
            val leftId = relMatch.groupValues[1]
            val leftMult = relMatch.groupValues[2].trim()
            val op = relMatch.groupValues[3]
            val rightMult = relMatch.groupValues[4].trim()
            val rightId = relMatch.groupValues[5]
            val rawLabel = normalizeLabel(relMatch.groupValues[6])
            builder.ensureNode(leftId, leftId, MermaidNodeShape.CLASS_BOX, nsStack.lastOrNull()).shape = MermaidNodeShape.CLASS_BOX
            builder.ensureNode(rightId, rightId, MermaidNodeShape.CLASS_BOX, nsStack.lastOrNull()).shape = MermaidNodeShape.CLASS_BOX
            val (stroke, startHead, endHead) = when (op) {
                "<|--" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.HOLLOW_TRIANGLE, MermaidArrowHead.NONE)
                "--|>" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.HOLLOW_TRIANGLE)
                "<|.." -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.HOLLOW_TRIANGLE, MermaidArrowHead.NONE)
                "..|>" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE, MermaidArrowHead.HOLLOW_TRIANGLE)
                "*--" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.FILLED_DIAMOND, MermaidArrowHead.NONE)
                "--*" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.FILLED_DIAMOND)
                "o--" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.HOLLOW_DIAMOND, MermaidArrowHead.NONE)
                "--o" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.HOLLOW_DIAMOND)
                "<-->" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.TRIANGLE, MermaidArrowHead.TRIANGLE)
                "-->" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.TRIANGLE)
                "<--" -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.TRIANGLE, MermaidArrowHead.NONE)
                "..>" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE, MermaidArrowHead.TRIANGLE)
                "<..", "..<" -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.TRIANGLE, MermaidArrowHead.NONE)
                ".." -> Triple(MermaidStrokeStyle.DASHED, MermaidArrowHead.NONE, MermaidArrowHead.NONE)
                else -> Triple(MermaidStrokeStyle.SOLID, MermaidArrowHead.NONE, MermaidArrowHead.NONE)
            }
            val combinedLabel = listOf(leftMult, rawLabel, rightMult).filter { it.isNotEmpty() }.joinToString(" · ")
            builder.addEdge(
                GraphEdgeSpec(
                    fromId = leftId,
                    toId = rightId,
                    stroke = stroke,
                    startHead = startHead,
                    endHead = endHead,
                    label = combinedLabel,
                ),
            )
            continue
        }

        val memberMatch = CLASS_INLINE_MEMBER_RE.matchEntire(line)
        if (memberMatch != null) {
            val id = memberMatch.groupValues[1]
            val node = builder.ensureNode(id, id, MermaidNodeShape.CLASS_BOX, nsStack.lastOrNull())
            node.shape = MermaidNodeShape.CLASS_BOX
            addMember(node, memberMatch.groupValues[2])
            continue
        }

        throw MermaidAbortException("Unparseable classDiagram line", MermaidDiagramKind.CLASS)
    }

    if (activeClass != null) {
        throw MermaidAbortException("Unclosed class block", MermaidDiagramKind.CLASS)
    }
    if (nsStack.isNotEmpty()) {
        throw MermaidAbortException("Unclosed namespace block", MermaidDiagramKind.CLASS)
    }
    return builder.build(GraphDirection.TD)
}

// ---------------------------------------------------------------------------
// 5. ER Diagram Parser
// ---------------------------------------------------------------------------

private val ER_BLOCK_OPEN_RE = Regex("""^("?[A-Za-z0-9_.-]+"?)\s*\{\s*$""")
private val ER_BLOCK_INLINE_RE = Regex("""^("?[A-Za-z0-9_.-]+"?)\s*\{\s*\}\s*$""")
private val ER_ENTITY_ONLY_RE = Regex("""^"?([A-Za-z0-9_.-]+)"?$""")
private val ER_REL_RE = Regex(
    """^("?[A-Za-z0-9_.-]+"?)\s+(\|\||\|o|o\||\}\||\|\{|\}o|o\{|1|0\+|1\+)\s*(--|\.\.)\s*(\|\||o\||\|o|\|\{|\}\||\}o|o\{|1|0\+|1\+)\s+("?[A-Za-z0-9_.-]+"?)(?:\s*:\s*(.*))?$""",
)

private fun erCardHead(token: String): MermaidArrowHead = when (token) {
    "||", "1" -> MermaidArrowHead.ER_ONE
    "|o", "o|" -> MermaidArrowHead.ER_ZERO_OR_ONE
    "}|", "|{", "1+" -> MermaidArrowHead.ER_MANY
    "}o", "o{", "0+" -> MermaidArrowHead.ER_ZERO_OR_MANY
    else -> MermaidArrowHead.ER_ONE
}

private fun parseErDiagram(lines: List<String>): MermaidScene {
    val builder = GraphBuilder(MermaidDiagramKind.ER)
    var activeEntity: GraphNodeSpec? = null

    for (raw in lines) {
        val line = stripTrailingSemicolon(raw)
        if (line.isEmpty()) continue
        if (activeEntity != null) {
            if (line == "}") {
                activeEntity = null
                continue
            }
            if (activeEntity.fields.size < MERMAID_MAX_MEMBERS_PER_BOX) {
                val formatted = line.replace(Regex("""\s+"""), " ")
                    .replace(Regex("""\s+"[^"]*"$"""), "")
                    .trim()
                if (formatted.isNotEmpty()) {
                    activeEntity.fields += if (formatted.length > 48) formatted.take(47) + "…" else formatted
                }
            }
            continue
        }

        val inlineErMatch = ER_BLOCK_INLINE_RE.matchEntire(line)
        if (inlineErMatch != null) {
            val name = normalizeLabel(inlineErMatch.groupValues[1])
            builder.ensureNode(name, name, MermaidNodeShape.ER_ENTITY).shape = MermaidNodeShape.ER_ENTITY
            continue
        }

        val openErMatch = ER_BLOCK_OPEN_RE.matchEntire(line)
        if (openErMatch != null) {
            val name = normalizeLabel(openErMatch.groupValues[1])
            val node = builder.ensureNode(name, name, MermaidNodeShape.ER_ENTITY)
            node.shape = MermaidNodeShape.ER_ENTITY
            activeEntity = node
            continue
        }

        val erRelMatch = ER_REL_RE.matchEntire(line)
        if (erRelMatch != null) {
            val leftName = normalizeLabel(erRelMatch.groupValues[1])
            val leftCard = erRelMatch.groupValues[2]
            val lineOp = erRelMatch.groupValues[3]
            val rightCard = erRelMatch.groupValues[4]
            val rightName = normalizeLabel(erRelMatch.groupValues[5])
            val label = normalizeLabel(erRelMatch.groupValues[6])
            builder.ensureNode(leftName, leftName, MermaidNodeShape.ER_ENTITY).shape = MermaidNodeShape.ER_ENTITY
            builder.ensureNode(rightName, rightName, MermaidNodeShape.ER_ENTITY).shape = MermaidNodeShape.ER_ENTITY
            builder.addEdge(
                GraphEdgeSpec(
                    fromId = leftName,
                    toId = rightName,
                    stroke = if (lineOp == "..") MermaidStrokeStyle.DASHED else MermaidStrokeStyle.SOLID,
                    startHead = erCardHead(leftCard),
                    endHead = erCardHead(rightCard),
                    label = label,
                ),
            )
            continue
        }

        val entityOnlyMatch = ER_ENTITY_ONLY_RE.matchEntire(line)
        if (entityOnlyMatch != null) {
            val name = normalizeLabel(entityOnlyMatch.groupValues[1])
            builder.ensureNode(name, name, MermaidNodeShape.ER_ENTITY).shape = MermaidNodeShape.ER_ENTITY
            continue
        }

        throw MermaidAbortException("Unparseable erDiagram line", MermaidDiagramKind.ER)
    }

    if (activeEntity != null) {
        throw MermaidAbortException("Unclosed ER entity block", MermaidDiagramKind.ER)
    }
    return builder.build(GraphDirection.TD)
}
