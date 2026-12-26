package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.withTransform
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextMeasurer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import java.util.Locale
import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sin
import kotlinx.coroutines.delay

private enum class MermaidViewTab { DIAGRAM, SOURCE }

private data class MermaidRenderPalette(
    val canvasBg: Color,
    val nodeFill: Color,
    val nodeHeaderFill: Color,
    val nodeBorder: Color,
    val nodeText: Color,
    val nodeSubtext: Color,
    val edgeStroke: Color,
    val edgeLabelBg: Color,
    val edgeLabelBorder: Color,
    val edgeLabelText: Color,
    val groupFill: Color,
    val groupBorder: Color,
    val groupTabFill: Color,
    val groupText: Color,
    val noteFill: Color,
    val noteBorder: Color,
    val noteText: Color,
    val accent: Color,
    val success: Color,
    val warning: Color,
    val danger: Color,
    val special: Color,
    val lifelineStroke: Color,
    val activationFill: Color,
    val activationBorder: Color,
    val isDark: Boolean,
)

private fun buildMermaidRenderPalette(
    palette: ModexPalette,
    syntax: SyntaxPalette,
    uiStyle: ModexUiStyle,
): MermaidRenderPalette {
    val isGlassy = uiStyle == ModexUiStyle.GLASSY
    val nodeBase = if (palette.isDark) palette.surface else palette.base
    val nodeFill = if (isGlassy) {
        lerp(nodeBase, Color.White, if (palette.isDark) 0.04f else 0.25f).copy(alpha = if (palette.isDark) 0.90f else 0.95f)
    } else {
        nodeBase
    }
    val headerFill = lerp(nodeBase, palette.accent, if (palette.isDark) 0.22f else 0.14f)
    val noteBase = lerp(nodeBase, palette.warning, if (palette.isDark) 0.14f else 0.18f)
    val groupFill = palette.accent.copy(alpha = if (palette.isDark) 0.07f else 0.055f)
    val groupTabFill = lerp(nodeBase, palette.accent, if (palette.isDark) 0.24f else 0.16f)
    val edgeBg = if (palette.isDark) palette.mantle.copy(alpha = 0.94f) else palette.base.copy(alpha = 0.96f)
    return MermaidRenderPalette(
        canvasBg = Color.Transparent,
        nodeFill = nodeFill,
        nodeHeaderFill = headerFill,
        nodeBorder = if (palette.isDark) palette.overlay else palette.hairline,
        nodeText = palette.text,
        nodeSubtext = palette.subtext,
        edgeStroke = palette.subtext.copy(alpha = if (palette.isDark) 0.88f else 0.92f),
        edgeLabelBg = edgeBg,
        edgeLabelBorder = palette.hairline.copy(alpha = 0.72f),
        edgeLabelText = palette.text,
        groupFill = groupFill,
        groupBorder = palette.accent.copy(alpha = if (palette.isDark) 0.42f else 0.48f),
        groupTabFill = groupTabFill,
        groupText = palette.text,
        noteFill = noteBase,
        noteBorder = palette.warning.copy(alpha = if (palette.isDark) 0.55f else 0.65f),
        noteText = palette.text,
        accent = palette.accent,
        success = palette.success,
        warning = palette.warning,
        danger = palette.danger,
        special = syntax.keyword,
        lifelineStroke = palette.hairline.copy(alpha = if (palette.isDark) 0.85f else 0.90f),
        activationFill = lerp(nodeBase, palette.accent, if (palette.isDark) 0.30f else 0.22f),
        activationBorder = palette.accent.copy(alpha = 0.85f),
        isDark = palette.isDark,
    )
}

private fun toneColor(tone: MermaidColorTone, p: MermaidRenderPalette): Color = when (tone) {
    MermaidColorTone.ACCENT -> p.accent
    MermaidColorTone.SUCCESS -> p.success
    MermaidColorTone.WARNING -> p.warning
    MermaidColorTone.DANGER -> p.danger
    MermaidColorTone.SPECIAL -> p.special
    MermaidColorTone.MUTED -> p.nodeSubtext
    MermaidColorTone.SUBTLE -> p.groupBorder
    MermaidColorTone.DEFAULT -> p.nodeBorder
}

// ---------------------------------------------------------------------------
// Precomputed Draw-Phase Scene (zero allocations per frame)
// ---------------------------------------------------------------------------

private class PreparedGroupDivider(
    val y: Float,
    val labelLayout: TextLayoutResult?,
    val labelX: Float,
    val labelY: Float,
)

private class PreparedGroup(
    val x: Float,
    val y: Float,
    val width: Float,
    val height: Float,
    val fill: Color,
    val border: Color,
    val tabPath: Path?,
    val tabFill: Color,
    val tabText: TextLayoutResult?,
    val tabTextPos: Offset,
    val titleLayout: TextLayoutResult?,
    val titlePos: Offset,
    val cornerRadius: Float,
    val dividers: List<PreparedGroupDivider>,
    val isSequenceFrame: Boolean,
)

private class PreparedActivation(
    val topLeft: Offset,
    val size: Size,
)

private class PreparedLifeline(
    val start: Offset,
    val end: Offset,
    val activations: List<PreparedActivation>,
)

private class PreparedNode(
    val shape: MermaidNodeShape,
    val x: Float,
    val y: Float,
    val width: Float,
    val height: Float,
    val fill: Color,
    val headerFill: Color,
    val border: Color,
    val cornerRadius: Float,
    val outlinePath: Path?,
    val extraStrokePath: Path?,
    val headerClipPath: Path?,
    val headerLineY: Float,
    val sectionSplitY: Float,
    val titleLayout: TextLayoutResult?,
    val titlePos: Offset,
    val stereoLayout: TextLayoutResult?,
    val stereoPos: Offset,
    val fieldLayouts: List<Pair<TextLayoutResult, Offset>>,
    val methodLayouts: List<Pair<TextLayoutResult, Offset>>,
    val isStartEnd: Boolean,
    val center: Offset,
    val radius: Float,
    val accentColor: Color,
)

private class PreparedEdge(
    val linePath: Path,
    val strokeStyle: MermaidStrokeStyle,
    val strokeWidth: Float,
    val strokeColor: Color,
    val startHeadPath: Path?,
    val startHeadFilled: Boolean,
    val endHeadPath: Path?,
    val endHeadFilled: Boolean,
    val labelLayout: TextLayoutResult?,
    val labelBgTopLeft: Offset,
    val labelBgSize: Size,
    val labelTextPos: Offset,
)

private class PreparedNote(
    val bodyPath: Path,
    val foldPath: Path,
    val textLayout: TextLayoutResult,
    val textPos: Offset,
)

private class PreparedMermaidScene(
    val widthPx: Float,
    val heightPx: Float,
    val dashedEffect: PathEffect,
    val lifelineDashEffect: PathEffect,
    val groupDashEffect: PathEffect,
    val baseStrokeWidth: Float,
    val thickStrokeWidth: Float,
    val cornerRadius: Float,
    val groups: List<PreparedGroup>,
    val lifelines: List<PreparedLifeline>,
    val edges: List<PreparedEdge>,
    val nodes: List<PreparedNode>,
    val notes: List<PreparedNote>,
)

private fun prepareMermaidScene(
    scene: MermaidScene,
    unitPx: Float,
    fontScaleFactor: Float,
    rp: MermaidRenderPalette,
    measurer: TextMeasurer,
): PreparedMermaidScene {
    val u = unitPx.coerceAtLeast(0.5f)
    val fsScale = fontScaleFactor.coerceIn(0.85f, 1.15f)
    val baseStroke = 1.45f * u
    val thickStroke = 2.6f * u
    val nodeRadius = 8f * u
    val groupRadius = 10f * u
    val dashedEffect = PathEffect.dashPathEffect(floatArrayOf(6f * u, 4f * u), 0f)
    val lifelineDash = PathEffect.dashPathEffect(floatArrayOf(5f * u, 5f * u), 0f)
    val groupDash = PathEffect.dashPathEffect(floatArrayOf(5f * u, 3.5f * u), 0f)

    val titleStyle = TextStyle(
        color = rp.nodeText,
        fontSize = (11.5f * fsScale).sp,
        fontWeight = FontWeight.Medium,
        lineHeight = (15f * fsScale).sp,
        textAlign = TextAlign.Center,
    )
    val boxHeaderStyle = TextStyle(
        color = rp.nodeText,
        fontSize = (11.5f * fsScale).sp,
        fontWeight = FontWeight.SemiBold,
        lineHeight = (14.5f * fsScale).sp,
        textAlign = TextAlign.Center,
    )
    val stereoStyle = TextStyle(
        color = rp.nodeSubtext,
        fontSize = (9.5f * fsScale).sp,
        fontStyle = FontStyle.Italic,
        lineHeight = (12f * fsScale).sp,
        textAlign = TextAlign.Center,
    )
    val memberStyle = TextStyle(
        color = rp.nodeText,
        fontSize = (10f * fsScale).sp,
        fontFamily = FontFamily.Monospace,
        lineHeight = (13.5f * fsScale).sp,
        textAlign = TextAlign.Start,
    )
    val edgeLabelStyle = TextStyle(
        color = rp.edgeLabelText,
        fontSize = (9.8f * fsScale).sp,
        fontWeight = FontWeight.Medium,
        lineHeight = (13f * fsScale).sp,
        textAlign = TextAlign.Center,
    )
    val groupTitleStyle = TextStyle(
        color = rp.groupText,
        fontSize = (10.2f * fsScale).sp,
        fontWeight = FontWeight.SemiBold,
        lineHeight = (13f * fsScale).sp,
        textAlign = TextAlign.Start,
    )
    val noteStyle = TextStyle(
        color = rp.noteText,
        fontSize = (10f * fsScale).sp,
        lineHeight = (13.5f * fsScale).sp,
        textAlign = TextAlign.Start,
    )

    // 1. Groups & Sequence Fragments
    val preparedGroups = scene.groups.map { g ->
        val gx = g.x * u
        val gy = g.y * u
        val gw = g.width * u
        val gh = g.height * u
        val isSeq = scene.kind == MermaidDiagramKind.SEQUENCE && g.kindLabel.isNotEmpty()
        val toneCol = if (g.tone == MermaidColorTone.SUBTLE) rp.accent else toneColor(g.tone, rp)
        val fill = if (g.tone == MermaidColorTone.SUBTLE) rp.groupFill else toneCol.copy(alpha = if (rp.isDark) 0.08f else 0.06f)
        val border = toneCol.copy(alpha = if (rp.isDark) 0.48f else 0.56f)
        val tabFill = lerp(rp.nodeFill.copy(alpha = 1f), toneCol, if (rp.isDark) 0.24f else 0.16f)

        var tabPath: Path? = null
        var tabText: TextLayoutResult? = null
        var tabTextPos = Offset.Zero
        var titleLayout: TextLayoutResult? = null
        var titlePos = Offset.Zero

        if (isSeq) {
            val tag = g.kindLabel.uppercase(Locale.ROOT)
            val tRes = measurer.measure(tag, style = groupTitleStyle, maxLines = 1)
            val tabW = (tRes.size.width + 18f * u).coerceAtMost(gw * 0.55f)
            val tabH = max(20f * u, tRes.size.height + 6f * u)
            val notch = 6f * u
            tabPath = Path().apply {
                moveTo(gx, gy)
                lineTo(gx + tabW, gy)
                lineTo(gx + tabW, gy + tabH - notch)
                lineTo(gx + tabW - notch, gy + tabH)
                lineTo(gx, gy + tabH)
                close()
            }
            tabText = tRes
            tabTextPos = Offset(gx + 7f * u, gy + (tabH - tRes.size.height) / 2f)
            if (g.label.isNotEmpty()) {
                val maxCondW = (gw - tabW - 14f * u).roundToInt().coerceAtLeast(20)
                val cond = measurer.measure("[${g.label}]", style = groupTitleStyle.copy(fontWeight = FontWeight.Medium, color = rp.nodeSubtext), maxLines = 1, overflow = TextOverflow.Ellipsis, constraints = Constraints(maxWidth = maxCondW))
                titleLayout = cond
                titlePos = Offset(gx + tabW + 8f * u, gy + (tabH - cond.size.height) / 2f)
            }
        } else {
            val heading = if (g.kindLabel.isNotEmpty() && g.label.isNotEmpty()) g.label else g.label.ifEmpty { g.kindLabel }
            if (heading.isNotEmpty()) {
                val maxTitleW = (gw - 20f * u).roundToInt().coerceAtLeast(20)
                val hRes = measurer.measure(heading, style = groupTitleStyle, maxLines = 1, overflow = TextOverflow.Ellipsis, constraints = Constraints(maxWidth = maxTitleW))
                titleLayout = hRes
                titlePos = Offset(gx + 10f * u, gy + 7f * u)
            }
        }

        val divs = g.dividers.map { d ->
            val dy = d.y * u
            val dRes = if (d.label.isNotEmpty()) {
                measurer.measure(
                    "[${d.label}]",
                    style = groupTitleStyle.copy(fontWeight = FontWeight.Medium, color = rp.nodeSubtext),
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    constraints = Constraints(maxWidth = (gw - 24f * u).roundToInt().coerceAtLeast(20)),
                )
            } else null
            PreparedGroupDivider(dy, dRes, gx + 10f * u, dy + 4f * u)
        }
        PreparedGroup(gx, gy, gw, gh, fill, border, tabPath, tabFill, tabText, tabTextPos, titleLayout, titlePos, groupRadius, divs, isSeq)
    }

    // 2. Lifelines & Activations
    val preparedLifelines = scene.lifelines.map { lf ->
        val lx = lf.x * u
        val acts = lf.activations.map { a ->
            val actW = 10f * u
            val offX = a.depth * 4f * u
            PreparedActivation(
                topLeft = Offset(lx - actW / 2f + offX, a.topY * u),
                size = Size(actW, max(10f * u, (a.bottomY - a.topY) * u)),
            )
        }
        PreparedLifeline(
            start = Offset(lx, lf.topY * u),
            end = Offset(lx, lf.bottomY * u),
            activations = acts,
        )
    }

    // 3. Edges & Arrowheads
    val preparedEdges = scene.edges.map { e ->
        val pts = e.points.map { Offset(it.x * u, it.y * u) }
        val path = Path()
        if (pts.isNotEmpty()) {
            path.moveTo(pts.first().x, pts.first().y)
            if (pts.size == 2) {
                path.lineTo(pts[1].x, pts[1].y)
            } else if (pts.size == 4 && !e.isSelfLoop) {
                // Smooth orthogonal corners using tiny quadratic fillets.
                val corner = 6f * u
                for (i in 1 until pts.size - 1) {
                    val prev = pts[i - 1]
                    val curr = pts[i]
                    val next = pts[i + 1]
                    val d1 = (curr - prev).getDistance()
                    val d2 = (next - curr).getDistance()
                    val c = min(corner, min(d1, d2) * 0.45f)
                    if (c > 0.5f && d1 > 0.1f && d2 > 0.1f) {
                        val before = Offset(curr.x - (curr.x - prev.x) / d1 * c, curr.y - (curr.y - prev.y) / d1 * c)
                        val after = Offset(curr.x + (next.x - curr.x) / d2 * c, curr.y + (next.y - curr.y) / d2 * c)
                        path.lineTo(before.x, before.y)
                        path.quadraticTo(curr.x, curr.y, after.x, after.y)
                    } else {
                        path.lineTo(curr.x, curr.y)
                    }
                }
                path.lineTo(pts.last().x, pts.last().y)
            } else {
                for (i in 1 until pts.size) path.lineTo(pts[i].x, pts[i].y)
            }
        }
        val (endHeadPath, endFilled) = if (pts.size >= 2 && e.endHead != MermaidArrowHead.NONE) {
            buildArrowHeadPath(e.endHead, pts[pts.size - 2], pts.last(), u)
        } else null to false
        val (startHeadPath, startFilled) = if (pts.size >= 2 && e.startHead != MermaidArrowHead.NONE) {
            buildArrowHeadPath(e.startHead, pts[1], pts.first(), u)
        } else null to false

        var labelRes: TextLayoutResult? = null
        var bgTopLeft = Offset.Zero
        var bgSize = Size.Zero
        var textPos = Offset.Zero
        if (e.label.isNotEmpty()) {
            val lRes = measurer.measure(e.label, style = edgeLabelStyle, maxLines = 3)
            val padX = 5f * u
            val padY = 2.5f * u
            val lw = lRes.size.width + padX * 2f
            val lh = lRes.size.height + padY * 2f
            val cx = e.labelX * u
            val cy = e.labelY * u
            val left = if (e.isSelfLoop) cx else cx - lw / 2f
            labelRes = lRes
            bgTopLeft = Offset(left, cy - lh / 2f)
            bgSize = Size(lw, lh)
            textPos = Offset(left + padX, cy - lh / 2f + padY)
        }
        val edgeColor = when {
            e.tone != MermaidColorTone.DEFAULT -> toneColor(e.tone, rp)
            e.isBackEdge -> rp.accent.copy(alpha = 0.85f)
            e.stroke == MermaidStrokeStyle.THICK -> rp.accent
            else -> rp.edgeStroke
        }
        PreparedEdge(
            linePath = path,
            strokeStyle = e.stroke,
            strokeWidth = if (e.stroke == MermaidStrokeStyle.THICK) thickStroke else baseStroke,
            strokeColor = edgeColor,
            startHeadPath = startHeadPath,
            startHeadFilled = startFilled,
            endHeadPath = endHeadPath,
            endHeadFilled = endFilled,
            labelLayout = labelRes,
            labelBgTopLeft = bgTopLeft,
            labelBgSize = bgSize,
            labelTextPos = textPos,
        )
    }

    // 4. Nodes
    val preparedNodes = scene.nodes.map { n ->
        val nx = n.x * u
        val ny = n.y * u
        val nw = n.width * u
        val nh = n.height * u
        val cx = nx + nw / 2f
        val cy = ny + nh / 2f
        val accentCol = if (n.tone == MermaidColorTone.DEFAULT) rp.accent else toneColor(n.tone, rp)
        val borderCol = when (n.shape) {
            MermaidNodeShape.DIAMOND -> rp.special.copy(alpha = 0.82f)
            MermaidNodeShape.DATABASE -> rp.accent.copy(alpha = 0.82f)
            MermaidNodeShape.CLASS_BOX, MermaidNodeShape.ER_ENTITY -> rp.accent.copy(alpha = 0.58f)
            MermaidNodeShape.PARTICIPANT, MermaidNodeShape.ACTOR -> rp.accent.copy(alpha = 0.65f)
            MermaidNodeShape.STATE_START -> rp.accent
            MermaidNodeShape.STATE_END -> rp.danger
            MermaidNodeShape.STATE_BAR -> rp.nodeText
            else -> rp.nodeBorder
        }
        val fillCol = when (n.shape) {
            MermaidNodeShape.DIAMOND -> lerp(rp.nodeFill.copy(alpha = 1f), rp.special, if (rp.isDark) 0.14f else 0.10f)
            MermaidNodeShape.DATABASE -> lerp(rp.nodeFill.copy(alpha = 1f), rp.accent, if (rp.isDark) 0.14f else 0.10f)
            MermaidNodeShape.STATE_START -> rp.accent
            MermaidNodeShape.STATE_END -> rp.nodeFill
            MermaidNodeShape.STATE_BAR -> rp.nodeText
            else -> rp.nodeFill
        }
        var outlinePath: Path? = null
        var extraPath: Path? = null
        var headerClipPath: Path? = null
        var headerLineY = 0f
        var splitY = 0f
        var titleRes: TextLayoutResult? = null
        var titlePos = Offset.Zero
        var stereoRes: TextLayoutResult? = null
        var stereoPos = Offset.Zero
        val fieldLayouts = ArrayList<Pair<TextLayoutResult, Offset>>(n.fields.size)
        val methodLayouts = ArrayList<Pair<TextLayoutResult, Offset>>(n.methods.size)

        when (n.shape) {
            MermaidNodeShape.DIAMOND -> {
                outlinePath = Path().apply {
                    moveTo(cx, ny)
                    lineTo(nx + nw, cy)
                    lineTo(cx, ny + nh)
                    lineTo(nx, cy)
                    close()
                }
            }
            MermaidNodeShape.HEXAGON -> {
                val inset = min(14f * u, nw * 0.22f)
                outlinePath = Path().apply {
                    moveTo(nx + inset, ny)
                    lineTo(nx + nw - inset, ny)
                    lineTo(nx + nw, cy)
                    lineTo(nx + nw - inset, ny + nh)
                    lineTo(nx + inset, ny + nh)
                    lineTo(nx, cy)
                    close()
                }
            }
            MermaidNodeShape.PARALLELOGRAM -> {
                val skew = min(13f * u, nw * 0.18f)
                outlinePath = Path().apply {
                    moveTo(nx + skew, ny)
                    lineTo(nx + nw, ny)
                    lineTo(nx + nw - skew, ny + nh)
                    lineTo(nx, ny + nh)
                    close()
                }
            }
            MermaidNodeShape.ASYMMETRIC -> {
                val notch = min(12f * u, nw * 0.18f)
                outlinePath = Path().apply {
                    moveTo(nx, ny)
                    lineTo(nx + nw, ny)
                    lineTo(nx + nw, ny + nh)
                    lineTo(nx, ny + nh)
                    lineTo(nx + notch, cy)
                    close()
                }
            }
            MermaidNodeShape.DATABASE -> {
                val ry = min(8.5f * u, nh * 0.19f)
                outlinePath = Path().apply {
                    moveTo(nx, ny + ry)
                    cubicTo(nx, ny - ry * 0.2f, nx + nw, ny - ry * 0.2f, nx + nw, ny + ry)
                    lineTo(nx + nw, ny + nh - ry)
                    cubicTo(nx + nw, ny + nh + ry * 0.2f, nx, ny + nh + ry * 0.2f, nx, ny + nh - ry)
                    close()
                }
                extraPath = Path().apply {
                    moveTo(nx, ny + ry)
                    cubicTo(nx, ny + ry * 2.15f, nx + nw, ny + ry * 2.15f, nx + nw, ny + ry)
                }
            }
            MermaidNodeShape.SUBROUTINE -> {
                val side = 8f * u
                extraPath = Path().apply {
                    moveTo(nx + side, ny)
                    lineTo(nx + side, ny + nh)
                    moveTo(nx + nw - side, ny)
                    lineTo(nx + nw - side, ny + nh)
                }
            }
            MermaidNodeShape.ACTOR -> {
                // Crisp stick-figure actor silhouette above label.
                val headR = 7f * u
                val headCy = ny + 10f * u
                extraPath = Path().apply {
                    // shoulders & arms
                    moveTo(cx - 12f * u, headCy + headR + 8f * u)
                    lineTo(cx + 12f * u, headCy + headR + 8f * u)
                    // torso
                    moveTo(cx, headCy + headR)
                    lineTo(cx, headCy + headR + 18f * u)
                    // legs
                    moveTo(cx, headCy + headR + 18f * u)
                    lineTo(cx - 9f * u, headCy + headR + 29f * u)
                    moveTo(cx, headCy + headR + 18f * u)
                    lineTo(cx + 9f * u, headCy + headR + 29f * u)
                }
            }
            MermaidNodeShape.CLASS_BOX, MermaidNodeShape.ER_ENTITY -> {
                val hh = n.headerHeight * u
                headerLineY = ny + hh
                if (n.sectionSplitY > 0f) {
                    splitY = ny + n.sectionSplitY * u
                }
                headerClipPath = Path().apply {
                    moveTo(nx, ny + nodeRadius)
                    quadraticTo(nx, ny, nx + nodeRadius, ny)
                    lineTo(nx + nw - nodeRadius, ny)
                    quadraticTo(nx + nw, ny, nx + nw, ny + nodeRadius)
                    lineTo(nx + nw, ny + hh)
                    lineTo(nx, ny + hh)
                    close()
                }
                val maxTextW = (nw - 16f * u).roundToInt().coerceAtLeast(24)
                var headerCursorY = ny + 6f * u
                if (n.stereotype.isNotEmpty()) {
                    val sRes = measurer.measure(n.stereotype, style = stereoStyle, maxLines = 1, overflow = TextOverflow.Ellipsis, constraints = Constraints(maxWidth = maxTextW))
                    stereoRes = sRes
                    stereoPos = Offset(cx - sRes.size.width / 2f, headerCursorY)
                    headerCursorY += sRes.size.height + 2f * u
                }
                val tRes = measurer.measure(n.label, style = boxHeaderStyle, maxLines = 1, overflow = TextOverflow.Ellipsis, constraints = Constraints(maxWidth = maxTextW))
                titleRes = tRes
                val titleTop = if (n.stereotype.isNotEmpty()) headerCursorY else ny + (hh - tRes.size.height) / 2f
                titlePos = Offset(cx - tRes.size.width / 2f, titleTop)

                var rowY = headerLineY + 6f * u
                for (field in n.fields) {
                    val fRes = measurer.measure(field, style = memberStyle, maxLines = 1, overflow = TextOverflow.Ellipsis, constraints = Constraints(maxWidth = maxTextW))
                    fieldLayouts += fRes to Offset(nx + 10f * u, rowY)
                    rowY += 17f * u
                }
                if (n.methods.isNotEmpty()) {
                    if (n.fields.isNotEmpty()) rowY = splitY + 6f * u
                    for (method in n.methods) {
                        val mRes = measurer.measure(method, style = memberStyle, maxLines = 1, overflow = TextOverflow.Ellipsis, constraints = Constraints(maxWidth = maxTextW))
                        methodLayouts += mRes to Offset(nx + 10f * u, rowY)
                        rowY += 17f * u
                    }
                }
            }
            else -> Unit
        }

        if (n.shape != MermaidNodeShape.CLASS_BOX &&
            n.shape != MermaidNodeShape.ER_ENTITY &&
            n.shape != MermaidNodeShape.STATE_START &&
            n.shape != MermaidNodeShape.STATE_END &&
            n.shape != MermaidNodeShape.STATE_BAR &&
            n.label.isNotEmpty()
        ) {
            val horizPad = when (n.shape) {
                MermaidNodeShape.DIAMOND -> nw * 0.24f
                MermaidNodeShape.HEXAGON, MermaidNodeShape.PARALLELOGRAM, MermaidNodeShape.SUBROUTINE -> 18f * u
                MermaidNodeShape.ACTOR -> 4f * u
                else -> 12f * u
            }
            val maxW = (nw - horizPad * 2f).roundToInt().coerceAtLeast(24)
            val tRes = measurer.measure(
                n.label,
                style = if (n.shape == MermaidNodeShape.PARTICIPANT) boxHeaderStyle else titleStyle,
                overflow = TextOverflow.Ellipsis,
                constraints = Constraints(maxWidth = maxW),
            )
            titleRes = tRes
            titlePos = when (n.shape) {
                MermaidNodeShape.ACTOR -> Offset(cx - tRes.size.width / 2f, ny + nh - tRes.size.height - 2f * u)
                MermaidNodeShape.DATABASE -> Offset(cx - tRes.size.width / 2f, cy - tRes.size.height / 2f + 4f * u)
                else -> Offset(cx - tRes.size.width / 2f, cy - tRes.size.height / 2f)
            }
        }

        PreparedNode(
            shape = n.shape,
            x = nx,
            y = ny,
            width = nw,
            height = nh,
            fill = fillCol,
            headerFill = rp.nodeHeaderFill,
            border = borderCol,
            cornerRadius = when (n.shape) {
                MermaidNodeShape.ROUND -> 14f * u
                MermaidNodeShape.STADIUM -> nh / 2f
                MermaidNodeShape.PARTICIPANT -> 8f * u
                else -> nodeRadius
            },
            outlinePath = outlinePath,
            extraStrokePath = extraPath,
            headerClipPath = headerClipPath,
            headerLineY = headerLineY,
            sectionSplitY = splitY,
            titleLayout = titleRes,
            titlePos = titlePos,
            stereoLayout = stereoRes,
            stereoPos = stereoPos,
            fieldLayouts = fieldLayouts,
            methodLayouts = methodLayouts,
            isStartEnd = n.shape == MermaidNodeShape.STATE_START || n.shape == MermaidNodeShape.STATE_END,
            center = Offset(cx, cy),
            radius = min(nw, nh) / 2f,
            accentColor = accentCol,
        )
    }

    // 5. Notes (folded top-right corner)
    val preparedNotes = scene.notes.map { note ->
        val nx = note.x * u
        val ny = note.y * u
        val nw = note.width * u
        val nh = note.height * u
        val fold = 8f * u
        val bodyPath = Path().apply {
            moveTo(nx, ny)
            lineTo(nx + nw - fold, ny)
            lineTo(nx + nw, ny + fold)
            lineTo(nx + nw, ny + nh)
            lineTo(nx, ny + nh)
            close()
        }
        val foldPath = Path().apply {
            moveTo(nx + nw - fold, ny)
            lineTo(nx + nw - fold, ny + fold)
            lineTo(nx + nw, ny + fold)
        }
        val tRes = measurer.measure(
            note.text,
            style = noteStyle,
            overflow = TextOverflow.Ellipsis,
            constraints = Constraints(maxWidth = (nw - 18f * u).roundToInt().coerceAtLeast(24)),
        )
        PreparedNote(
            bodyPath = bodyPath,
            foldPath = foldPath,
            textLayout = tRes,
            textPos = Offset(nx + 9f * u, ny + (nh - tRes.size.height) / 2f),
        )
    }

    return PreparedMermaidScene(
        widthPx = scene.width * u,
        heightPx = scene.height * u,
        dashedEffect = dashedEffect,
        lifelineDashEffect = lifelineDash,
        groupDashEffect = groupDash,
        baseStrokeWidth = baseStroke,
        thickStrokeWidth = thickStroke,
        cornerRadius = nodeRadius,
        groups = preparedGroups,
        lifelines = preparedLifelines,
        edges = preparedEdges,
        nodes = preparedNodes,
        notes = preparedNotes,
    )
}

private fun buildArrowHeadPath(
    head: MermaidArrowHead,
    from: Offset,
    tip: Offset,
    u: Float,
): Pair<Path?, Boolean> {
    val dx = tip.x - from.x
    val dy = tip.y - from.y
    val len = kotlin.math.hypot(dx, dy)
    if (len < 0.01f) return null to false
    val ux = dx / len
    val uy = dy / len
    val px = -uy
    val py = ux
    val angle = atan2(dy, dx)
    val size = 8.5f * u

    fun wing(offsetAngle: Float, dist: Float): Offset =
        Offset(tip.x - dist * cos(angle + offsetAngle), tip.y - dist * sin(angle + offsetAngle))

    return when (head) {
        MermaidArrowHead.NONE -> null to false
        MermaidArrowHead.TRIANGLE -> {
            val p1 = wing(0.46f, size)
            val p2 = wing(-0.46f, size)
            Path().apply {
                moveTo(tip.x, tip.y); lineTo(p1.x, p1.y); lineTo(p2.x, p2.y); close()
            } to true
        }
        MermaidArrowHead.HOLLOW_TRIANGLE -> {
            val big = 10.5f * u
            val p1 = wing(0.48f, big)
            val p2 = wing(-0.48f, big)
            Path().apply {
                moveTo(tip.x, tip.y); lineTo(p1.x, p1.y); lineTo(p2.x, p2.y); close()
            } to false
        }
        MermaidArrowHead.OPEN -> {
            val p1 = wing(0.50f, size)
            val p2 = wing(-0.50f, size)
            Path().apply {
                moveTo(p1.x, p1.y); lineTo(tip.x, tip.y); lineTo(p2.x, p2.y)
            } to false
        }
        MermaidArrowHead.CROSS -> {
            val c = 5.5f * u
            val back = 4f * u
            val cx = tip.x - ux * back
            val cy = tip.y - uy * back
            Path().apply {
                moveTo(cx - c * 0.7f, cy - c * 0.7f); lineTo(cx + c * 0.7f, cy + c * 0.7f)
                moveTo(cx + c * 0.7f, cy - c * 0.7f); lineTo(cx - c * 0.7f, cy + c * 0.7f)
            } to false
        }
        MermaidArrowHead.FILLED_DIAMOND, MermaidArrowHead.HOLLOW_DIAMOND -> {
            val d = 6.5f * u
            val halfW = 4.6f * u
            val midX = tip.x - ux * d
            val midY = tip.y - uy * d
            val backX = tip.x - ux * d * 2f
            val backY = tip.y - uy * d * 2f
            Path().apply {
                moveTo(tip.x, tip.y)
                lineTo(midX + px * halfW, midY + py * halfW)
                lineTo(backX, backY)
                lineTo(midX - px * halfW, midY - py * halfW)
                close()
            } to (head == MermaidArrowHead.FILLED_DIAMOND)
        }
        MermaidArrowHead.ER_ONE -> {
            val bar = 5.5f * u
            val b1 = 5f * u
            val b2 = 9.5f * u
            Path().apply {
                moveTo(tip.x - ux * b1 + px * bar, tip.y - uy * b1 + py * bar)
                lineTo(tip.x - ux * b1 - px * bar, tip.y - uy * b1 - py * bar)
                moveTo(tip.x - ux * b2 + px * bar, tip.y - uy * b2 + py * bar)
                lineTo(tip.x - ux * b2 - px * bar, tip.y - uy * b2 - py * bar)
            } to false
        }
        MermaidArrowHead.ER_ZERO_OR_ONE -> {
            val bar = 5.5f * u
            val b1 = 5f * u
            val cr = 3.2f * u
            val ccx = tip.x - ux * 11.5f * u
            val ccy = tip.y - uy * 11.5f * u
            Path().apply {
                moveTo(tip.x - ux * b1 + px * bar, tip.y - uy * b1 + py * bar)
                lineTo(tip.x - ux * b1 - px * bar, tip.y - uy * b1 - py * bar)
                addOval(androidx.compose.ui.geometry.Rect(ccx - cr, ccy - cr, ccx + cr, ccy + cr))
            } to false
        }
        MermaidArrowHead.ER_MANY -> {
            val spread = 5.8f * u
            val back = 9.5f * u
            val barBack = 10.5f * u
            Path().apply {
                moveTo(tip.x - ux * back, tip.y - uy * back)
                lineTo(tip.x + px * spread, tip.y + py * spread)
                moveTo(tip.x - ux * back, tip.y - uy * back)
                lineTo(tip.x - px * spread, tip.y - py * spread)
                moveTo(tip.x - ux * barBack + px * spread, tip.y - uy * barBack + py * spread)
                lineTo(tip.x - ux * barBack - px * spread, tip.y - uy * barBack - py * spread)
            } to false
        }
        MermaidArrowHead.ER_ZERO_OR_MANY -> {
            val spread = 5.8f * u
            val back = 9.5f * u
            val cr = 3.2f * u
            val ccx = tip.x - ux * 13.5f * u
            val ccy = tip.y - uy * 13.5f * u
            Path().apply {
                moveTo(tip.x - ux * back, tip.y - uy * back)
                lineTo(tip.x + px * spread, tip.y + py * spread)
                moveTo(tip.x - ux * back, tip.y - uy * back)
                lineTo(tip.x - px * spread, tip.y - py * spread)
                addOval(androidx.compose.ui.geometry.Rect(ccx - cr, ccy - cr, ccx + cr, ccy + cr))
            } to false
        }
    }
}

private fun DrawScope.drawPreparedMermaidScene(
    prepared: PreparedMermaidScene,
    rp: MermaidRenderPalette,
    unitPx: Float,
) {
    val u = unitPx.coerceAtLeast(0.5f)
    val baseStroke = prepared.baseStrokeWidth

    // 1. Groups / Subgraphs / Sequence Frames
    for (g in prepared.groups) {
        val corner = CornerRadius(g.cornerRadius, g.cornerRadius)
        drawRoundRect(
            color = g.fill,
            topLeft = Offset(g.x, g.y),
            size = Size(g.width, g.height),
            cornerRadius = corner,
        )
        drawRoundRect(
            color = g.border,
            topLeft = Offset(g.x, g.y),
            size = Size(g.width, g.height),
            cornerRadius = corner,
            style = Stroke(width = 1.1f * u, pathEffect = if (g.isSequenceFrame) null else prepared.groupDashEffect),
        )
        if (g.tabPath != null) {
            drawPath(g.tabPath, color = g.tabFill)
            drawPath(g.tabPath, color = g.border, style = Stroke(width = 1.0f * u, join = StrokeJoin.Round))
        }
        g.tabText?.let { drawText(it, topLeft = g.tabTextPos) }
        g.titleLayout?.let { drawText(it, topLeft = g.titlePos) }
        for (div in g.dividers) {
            drawLine(
                color = g.border,
                start = Offset(g.x, div.y),
                end = Offset(g.x + g.width, div.y),
                strokeWidth = 1.0f * u,
                pathEffect = prepared.groupDashEffect,
            )
            div.labelLayout?.let { drawText(it, topLeft = Offset(div.labelX, div.labelY)) }
        }
    }

    // 2. Lifelines & Activations
    for (lf in prepared.lifelines) {
        drawLine(
            color = rp.lifelineStroke,
            start = lf.start,
            end = lf.end,
            strokeWidth = 1.2f * u,
            pathEffect = prepared.lifelineDashEffect,
        )
        for (act in lf.activations) {
            drawRoundRect(
                color = rp.activationFill,
                topLeft = act.topLeft,
                size = act.size,
                cornerRadius = CornerRadius(2.5f * u, 2.5f * u),
            )
            drawRoundRect(
                color = rp.activationBorder,
                topLeft = act.topLeft,
                size = act.size,
                cornerRadius = CornerRadius(2.5f * u, 2.5f * u),
                style = Stroke(width = 1.0f * u),
            )
        }
    }

    // 3. Edges & Arrowheads (labels drawn after node fills for legibility)
    for (e in prepared.edges) {
        val effect = if (e.strokeStyle == MermaidStrokeStyle.DASHED) prepared.dashedEffect else null
        drawPath(
            path = e.linePath,
            color = e.strokeColor,
            style = Stroke(width = e.strokeWidth, cap = StrokeCap.Round, join = StrokeJoin.Round, pathEffect = effect),
        )
        e.startHeadPath?.let { head ->
            if (e.startHeadFilled) {
                drawPath(head, color = e.strokeColor)
            } else {
                drawPath(head, color = rp.nodeFill.copy(alpha = 1f))
                drawPath(head, color = e.strokeColor, style = Stroke(width = baseStroke, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
        }
        e.endHeadPath?.let { head ->
            if (e.endHeadFilled) {
                drawPath(head, color = e.strokeColor)
            } else {
                drawPath(head, color = rp.nodeFill.copy(alpha = 1f))
                drawPath(head, color = e.strokeColor, style = Stroke(width = baseStroke, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
        }
    }

    // 4. Nodes
    for (n in prepared.nodes) {
        when (n.shape) {
            MermaidNodeShape.STATE_START -> {
                drawCircle(color = n.fill, radius = n.radius * 0.85f, center = n.center)
            }
            MermaidNodeShape.STATE_END -> {
                drawCircle(color = rp.nodeFill.copy(alpha = 1f), radius = n.radius * 0.92f, center = n.center)
                drawCircle(color = n.border, radius = n.radius * 0.92f, center = n.center, style = Stroke(width = 1.6f * u))
                drawCircle(color = n.border, radius = n.radius * 0.50f, center = n.center)
            }
            MermaidNodeShape.STATE_BAR -> {
                drawRoundRect(
                    color = n.fill,
                    topLeft = Offset(n.x, n.y),
                    size = Size(n.width, n.height),
                    cornerRadius = CornerRadius(n.height / 2f, n.height / 2f),
                )
            }
            MermaidNodeShape.CIRCLE -> {
                drawCircle(color = n.fill, radius = n.radius, center = n.center)
                drawCircle(color = n.border, radius = n.radius, center = n.center, style = Stroke(width = baseStroke))
            }
            MermaidNodeShape.ACTOR -> {
                drawCircle(color = n.fill, radius = 7f * u, center = Offset(n.center.x, n.y + 10f * u))
                drawCircle(color = n.border, radius = 7f * u, center = Offset(n.center.x, n.y + 10f * u), style = Stroke(width = baseStroke))
                n.extraStrokePath?.let {
                    drawPath(it, color = n.border, style = Stroke(width = baseStroke, cap = StrokeCap.Round, join = StrokeJoin.Round))
                }
            }
            MermaidNodeShape.CLASS_BOX, MermaidNodeShape.ER_ENTITY -> {
                val cr = CornerRadius(n.cornerRadius, n.cornerRadius)
                drawRoundRect(color = n.fill, topLeft = Offset(n.x, n.y), size = Size(n.width, n.height), cornerRadius = cr)
                n.headerClipPath?.let { drawPath(it, color = n.headerFill) }
                drawRoundRect(color = n.border, topLeft = Offset(n.x, n.y), size = Size(n.width, n.height), cornerRadius = cr, style = Stroke(width = baseStroke))
                drawLine(color = n.border, start = Offset(n.x, n.headerLineY), end = Offset(n.x + n.width, n.headerLineY), strokeWidth = 1.0f * u)
                if (n.sectionSplitY > 0f) {
                    drawLine(color = n.border.copy(alpha = 0.72f), start = Offset(n.x, n.sectionSplitY), end = Offset(n.x + n.width, n.sectionSplitY), strokeWidth = 0.9f * u)
                }
            }
            else -> {
                val custom = n.outlinePath
                if (custom != null) {
                    drawPath(custom, color = n.fill)
                    drawPath(custom, color = n.border, style = Stroke(width = baseStroke, join = StrokeJoin.Round))
                } else {
                    val cr = CornerRadius(n.cornerRadius, n.cornerRadius)
                    drawRoundRect(color = n.fill, topLeft = Offset(n.x, n.y), size = Size(n.width, n.height), cornerRadius = cr)
                    drawRoundRect(color = n.border, topLeft = Offset(n.x, n.y), size = Size(n.width, n.height), cornerRadius = cr, style = Stroke(width = baseStroke))
                }
                n.extraStrokePath?.let {
                    drawPath(it, color = n.border, style = Stroke(width = 1.15f * u, cap = StrokeCap.Round))
                }
            }
        }
        n.stereoLayout?.let { drawText(it, topLeft = n.stereoPos) }
        n.titleLayout?.let { drawText(it, topLeft = n.titlePos) }
        for ((layout, pos) in n.fieldLayouts) drawText(layout, topLeft = pos)
        for ((layout, pos) in n.methodLayouts) drawText(layout, topLeft = pos)
    }

    // 5. Edge labels above lines & shapes
    for (e in prepared.edges) {
        val lRes = e.labelLayout ?: continue
        val cr = CornerRadius(5f * u, 5f * u)
        drawRoundRect(color = rp.edgeLabelBg, topLeft = e.labelBgTopLeft, size = e.labelBgSize, cornerRadius = cr)
        drawRoundRect(color = rp.edgeLabelBorder, topLeft = e.labelBgTopLeft, size = e.labelBgSize, cornerRadius = cr, style = Stroke(width = 0.75f * u))
        drawText(lRes, topLeft = e.labelTextPos)
    }

    // 6. Notes
    for (note in prepared.notes) {
        drawPath(note.bodyPath, color = rp.noteFill)
        drawPath(note.bodyPath, color = rp.noteBorder, style = Stroke(width = 1.05f * u, join = StrokeJoin.Round))
        drawPath(note.foldPath, color = rp.noteBorder, style = Stroke(width = 0.9f * u, join = StrokeJoin.Round))
        drawText(note.textLayout, topLeft = note.textPos)
    }
}

// ---------------------------------------------------------------------------
// Mermaid Source Highlighting (reusing SyntaxHighlight.kt + SyntaxPalette)
// ---------------------------------------------------------------------------

private val MERMAID_KEYWORDS = setOf(
    "flowchart", "graph", "sequenceDiagram", "stateDiagram", "stateDiagram-v2",
    "classDiagram", "classDiagram-v2", "erDiagram",
    "subgraph", "end", "direction", "participant", "actor", "as", "create", "autonumber",
    "Note", "note", "left", "right", "over", "of", "activate", "deactivate",
    "alt", "else", "opt", "loop", "par", "and", "critical", "option", "break", "rect",
    "state", "class", "namespace", "title", "classDef", "style", "linkStyle", "click",
    "gantt", "pie", "gitGraph", "mindmap", "timeline", "journey", "quadrantChart",
    "TD", "TB", "BT", "LR", "RL", "PK", "FK", "UK",
)
private val MERMAID_ARROW_RE = Regex("""(<<-->>|<<->>|-->>|->>|<\|--|--\|>|<\|\.\.|\.\.\|>|\*--|--\*|o--|--o|\|\|--o\{|\|\|--\|\{|\|\|--\|\||\}o--o\{|\|\|\.\.o\{|-.->|==>|<-->|-->|---|===|--x|-x|--\)|-\)|\.->|\.\.>|<--|->)""")
private val MERMAID_WORD_RE = Regex("""\b[A-Za-z][A-Za-z0-9_-]*\b""")
private val MERMAID_STRING_RE = Regex(""""(?:\\.|[^"\\])*"""")

private fun highlightMermaidSource(code: String, syntax: SyntaxPalette): AnnotatedString {
    val base = highlightCode(code, "mermaid", syntax)
    if (code.isEmpty() || code.length > SYNTAX_HIGHLIGHT_LIMIT) return base
    val kwStyle = SpanStyle(color = syntax.keyword, fontWeight = FontWeight.Medium)
    val commentStyle = SpanStyle(color = syntax.comment, fontStyle = FontStyle.Italic)
    val stringStyle = SpanStyle(color = syntax.string)
    val opStyle = SpanStyle(color = syntax.operator)
    return buildAnnotatedString {
        append(base)
        // Comments first (`%% ...`)
        var pos = 0
        val n = code.length
        while (pos < n) {
            val nl = code.indexOf('\n', pos).let { if (it < 0) n else it }
            val line = code.substring(pos, nl)
            val cIdx = line.indexOf("%%")
            val codeEnd = if (cIdx >= 0) cIdx else line.length
            if (cIdx >= 0) {
                addStyle(commentStyle, pos + cIdx, nl)
            }
            val codePart = line.substring(0, codeEnd)
            MERMAID_WORD_RE.findAll(codePart).forEach { m ->
                if (m.value in MERMAID_KEYWORDS) {
                    addStyle(kwStyle, pos + m.range.first, pos + m.range.last + 1)
                }
            }
            MERMAID_ARROW_RE.findAll(codePart).forEach { m ->
                addStyle(opStyle, pos + m.range.first, pos + m.range.last + 1)
            }
            MERMAID_STRING_RE.findAll(codePart).forEach { m ->
                addStyle(stringStyle, pos + m.range.first, pos + m.range.last + 1)
            }
            pos = nl + 1
        }
    }
}

// ---------------------------------------------------------------------------
// Public Card & Fullscreen Viewer
// ---------------------------------------------------------------------------

@Composable
internal fun MermaidDiagramCard(
    code: String,
    modifier: Modifier = Modifier,
    onCopy: ((String) -> Unit)? = null,
) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val uiStyle = LocalModexUiStyle.current
    val trimmed = remember(code) { code.removeSuffix("\n") }
    val parseResult = remember(trimmed) { parseMermaid(trimmed) }
    val parsedScene = (parseResult as? MermaidParseResult.Success)?.scene
    val detectedKind = remember(trimmed, parseResult) {
        parsedScene?.kind ?: (parseResult as? MermaidParseResult.Failure)?.kind ?: detectMermaidKind(trimmed)
    }

    var activeTab by remember(trimmed) { mutableStateOf(MermaidViewTab.DIAGRAM) }
    var copied by remember(trimmed) { mutableStateOf(false) }
    var fullscreenOpen by remember(trimmed) { mutableStateOf(false) }

    LaunchedEffect(copied) {
        if (copied) {
            delay(1800L)
            copied = false
        }
    }

    val handleCopy: () -> Unit = {
        if (onCopy != null) {
            onCopy(code)
            copied = true
        } else {
            if (copyToClipboard(context, "Mermaid", code)) copied = true else notifyCopyFailed(context)
        }
    }

    val badgeLabel = detectedKind?.let { kind ->
        when (kind) {
            MermaidDiagramKind.FLOWCHART -> "Flowchart"
            MermaidDiagramKind.SEQUENCE -> "Sequence"
            MermaidDiagramKind.STATE -> "State"
            MermaidDiagramKind.CLASS -> "Class"
            MermaidDiagramKind.ER -> "ER"
        }
    } ?: "Mermaid"

    val cardShape = RoundedCornerShape(14.dp)
    val borderColor = softHairline(palette)
    val cardFill = modexGlassSurfaceColor(palette.mantle, palette, strong = true)
    val borderStroke = modexGlassBorder(palette)

    val density = LocalDensity.current
    val unitPx = with(density) { 1.dp.toPx() }
    val textMeasurer = rememberTextMeasurer()
    val renderPalette = remember(palette, syntax, uiStyle) { buildMermaidRenderPalette(palette, syntax, uiStyle) }
    val preparedScene = remember(parsedScene, unitPx, density.fontScale, renderPalette, textMeasurer) {
        parsedScene?.let { prepareMermaidScene(it, unitPx, density.fontScale, renderPalette, textMeasurer) }
    }

    Surface(
        color = cardFill,
        contentColor = palette.text,
        shape = cardShape,
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        border = borderStroke,
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(Modifier.modexGlassSheen(cardShape, palette, strong = true)) {
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val wideHeader = maxWidth >= 420.dp && parsedScene != null
                Column(Modifier.fillMaxWidth()) {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .padding(start = 12.dp, end = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        DiagramKindBadge(label = badgeLabel, accent = palette.accent, palette = palette)
                        if (parsedScene == null) {
                            Spacer(Modifier.width(8.dp))
                            Text(
                                tr("Source preview", "Xem trước mã nguồn"),
                                color = palette.subtext,
                                style = MaterialTheme.typography.labelSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        Spacer(Modifier.weight(1f))
                        if (wideHeader) {
                            ModexSegmentedControl(
                                options = listOf(
                                    MermaidViewTab.DIAGRAM to tr("Diagram", "Sơ đồ"),
                                    MermaidViewTab.SOURCE to tr("Source", "Nguồn"),
                                ),
                                selected = activeTab,
                                onSelect = { activeTab = it },
                                compact = true,
                                modifier = Modifier.width(168.dp),
                            )
                            Spacer(Modifier.width(4.dp))
                        }
                        ModexHeaderCircleButton(
                            icon = if (copied) ChatIcon.Check else ChatIcon.Copy,
                            description = if (copied) tr("Copied", "Đã sao chép") else tr("Copy diagram source", "Chép mã sơ đồ"),
                            onClick = handleCopy,
                            tint = if (copied) palette.success else palette.subtext,
                            buttonSize = 48.dp,
                            circleSize = 34.dp,
                            glyphSize = 16.dp,
                        )
                        if (parsedScene != null) {
                            ModexHeaderCircleButton(
                                icon = ChatIcon.Expand,
                                description = tr("Expand diagram", "Phóng to sơ đồ"),
                                onClick = { fullscreenOpen = true },
                                tint = palette.subtext,
                                buttonSize = 48.dp,
                                circleSize = 34.dp,
                                glyphSize = 16.dp,
                            )
                        }
                    }
                    if (!wideHeader && parsedScene != null) {
                        Box(
                            Modifier
                                .fillMaxWidth()
                                .padding(start = 12.dp, end = 12.dp, bottom = 8.dp),
                        ) {
                            ModexSegmentedControl(
                                options = listOf(
                                    MermaidViewTab.DIAGRAM to tr("Diagram", "Sơ đồ"),
                                    MermaidViewTab.SOURCE to tr("Source", "Nguồn"),
                                ),
                                selected = activeTab,
                                onSelect = { activeTab = it },
                                compact = true,
                            )
                        }
                    }
                }
            }

            HorizontalDivider(color = borderColor)

            if (preparedScene != null && parsedScene != null && activeTab == MermaidViewTab.DIAGRAM) {
                val diagramDesc = tr(
                    "${badgeLabel} diagram with ${parsedScene.nodes.size} nodes and ${parsedScene.edges.size} connections. Tap to expand.",
                    "Sơ đồ ${badgeLabel} gồm ${parsedScene.nodes.size} nút và ${parsedScene.edges.size} liên kết. Chạm để phóng to.",
                )
                BoxWithConstraints(
                    Modifier
                        .fillMaxWidth()
                        .clipToBounds()
                        .clickable(
                            interactionSource = remember { MutableInteractionSource() },
                            indication = null,
                            role = Role.Button,
                            onClick = { fullscreenOpen = true },
                        )
                        .semantics { contentDescription = diagramDesc },
                ) {
                    val availWidthPx = with(density) { maxWidth.toPx() }.coerceAtLeast(1f)
                    val maxHeightPx = with(density) { 360.dp.toPx() }
                    val fitWScale = (availWidthPx / preparedScene.widthPx.coerceAtLeast(1f)).coerceAtMost(1.0f)
                    val fitHScale = (maxHeightPx / preparedScene.heightPx.coerceAtLeast(1f)).coerceAtMost(1.0f)
                    val inlineScale = min(fitWScale, fitHScale).coerceAtLeast(0.15f)
                    val displayW = (preparedScene.widthPx * inlineScale)
                    val displayH = (preparedScene.heightPx * inlineScale)
                    val canvasHeightDp = with(density) { displayH.toDp() }.coerceIn(96.dp, 360.dp)
                    val needsHint = inlineScale < 0.92f || displayW > availWidthPx + 2f || displayH > maxHeightPx + 2f

                    Column(Modifier.fillMaxWidth()) {
                        Canvas(
                            Modifier
                                .fillMaxWidth()
                                .height(canvasHeightDp)
                                .clipToBounds(),
                        ) {
                            val offsetX = (size.width - displayW) / 2f
                            val offsetY = (size.height - displayH) / 2f
                            withTransform({
                                translate(left = offsetX, top = offsetY)
                                scale(scaleX = inlineScale, scaleY = inlineScale, pivot = Offset.Zero)
                            }) {
                                drawPreparedMermaidScene(preparedScene, renderPalette, unitPx)
                            }
                        }
                        if (needsHint) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 6.dp),
                                horizontalArrangement = Arrangement.Center,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    tr("Tap to zoom & pan", "Chạm để phóng to & kéo"),
                                    color = palette.subtext,
                                    style = MaterialTheme.typography.labelSmall,
                                )
                            }
                        }
                    }
                }
            } else {
                val highlighted = remember(trimmed, syntax) { highlightMermaidSource(trimmed, syntax) }
                val searchHighlight = LocalTranscriptSearchHighlight.current
                val displaySource = remember(highlighted, searchHighlight, palette) {
                    if (searchHighlight.query.isEmpty()) highlighted
                    else applySearchHighlight(
                        highlighted,
                        searchHighlight.query,
                        searchHighlightSpanStyle(palette, searchHighlight.isActiveMatch),
                    )
                }
                val codeScroll = rememberScrollState()
                Text(
                    displaySource,
                    fontFamily = FontFamily.Monospace,
                    style = MaterialTheme.typography.bodyMedium,
                    color = palette.text,
                    modifier = Modifier
                        .fillMaxWidth()
                        .yieldSidebarSwipe(codeScroll)
                        .horizontalScroll(codeScroll)
                        .padding(14.dp),
                )
            }
        }
    }

    if (fullscreenOpen && preparedScene != null && parsedScene != null) {
        MermaidFullscreenDialog(
            badgeLabel = badgeLabel,
            scene = parsedScene,
            prepared = preparedScene,
            renderPalette = renderPalette,
            unitPx = unitPx,
            copied = copied,
            onCopy = handleCopy,
            onDismiss = { fullscreenOpen = false },
        )
    }
}

@Composable
private fun DiagramKindBadge(
    label: String,
    accent: Color,
    palette: ModexPalette,
) {
    val bg = modexGlassInnerControlColor(
        basicFallback = lerp(palette.surface, accent, if (palette.isDark) 0.18f else 0.12f),
        palette = palette,
        accent = accent,
    )
    Box(
        modifier = Modifier
            .clip(CircleShape)
            .background(bg, CircleShape)
            .border(BorderStroke(0.5.dp, accent.copy(alpha = if (palette.isDark) 0.45f else 0.55f)), CircleShape)
            .padding(horizontal = 10.dp, vertical = 4.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(
            label,
            color = palette.text,
            style = MaterialTheme.typography.labelMedium,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
        )
    }
}

@Composable
private fun MermaidFullscreenDialog(
    badgeLabel: String,
    scene: MermaidScene,
    prepared: PreparedMermaidScene,
    renderPalette: MermaidRenderPalette,
    unitPx: Float,
    copied: Boolean,
    onCopy: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val minZoom = 0.35f
    val maxZoom = 4.5f

    var zoom by remember { mutableFloatStateOf(1f) }
    var panX by remember { mutableFloatStateOf(0f) }
    var panY by remember { mutableFloatStateOf(0f) }

    fun clampPan(px: Float, py: Float, z: Float, baseScale: Float, vw: Float, vh: Float): Offset {
        val scaledW = prepared.widthPx * baseScale * z
        val scaledH = prepared.heightPx * baseScale * z
        val maxX = max(vw * 0.45f, scaledW * 0.5f)
        val maxY = max(vh * 0.45f, scaledH * 0.5f)
        return Offset(px.coerceIn(-maxX, maxX), py.coerceIn(-maxY, maxY))
    }

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        SyncDialogSystemBars(palette, clearDimBehind = true)
        Box(Modifier.fillMaxSize().modexAmbientGlassBackdrop()) {
            Surface(
                modifier = Modifier.fillMaxSize(),
                color = Color.Transparent,
                contentColor = palette.text,
                tonalElevation = 0.dp,
            ) {
                Column(Modifier.fillMaxSize()) {
                    ModexGlassTopBar {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .heightIn(min = 52.dp)
                                .padding(start = 16.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            DiagramKindBadge(label = badgeLabel, accent = palette.accent, palette = palette)
                            Spacer(Modifier.width(10.dp))
                            Text(
                                "${(zoom * 100f).roundToInt()}%",
                                color = palette.subtext,
                                style = MaterialTheme.typography.labelLarge,
                                maxLines = 1,
                            )
                            Spacer(Modifier.weight(1f))
                            ModexHeaderCircleButton(
                                icon = if (copied) ChatIcon.Check else ChatIcon.Copy,
                                description = if (copied) tr("Copied", "Đã sao chép") else tr("Copy diagram source", "Chép mã sơ đồ"),
                                onClick = onCopy,
                                tint = if (copied) palette.success else palette.text,
                            )
                            ModexHeaderCircleButton(
                                icon = ChatIcon.Close,
                                description = tr("Close", "Đóng"),
                                onClick = onDismiss,
                            )
                        }
                    }

                    BoxWithConstraints(
                        Modifier
                            .weight(1f)
                            .fillMaxWidth()
                            .clipToBounds(),
                    ) {
                        val density = LocalDensity.current
                        val vw = with(density) { maxWidth.toPx() }.coerceAtLeast(1f)
                        val vh = with(density) { maxHeight.toPx() }.coerceAtLeast(1f)
                        val padPx = with(density) { 24.dp.toPx() }
                        val baseScale = min(
                            (vw - padPx * 2f).coerceAtLeast(1f) / prepared.widthPx.coerceAtLeast(1f),
                            (vh - padPx * 2f).coerceAtLeast(1f) / prepared.heightPx.coerceAtLeast(1f),
                        ).coerceIn(0.10f, 2.0f)

                        val canvasDesc = tr(
                            "${badgeLabel} fullscreen diagram with ${scene.nodes.size} nodes and ${scene.edges.size} connections. Pinch to zoom, drag to pan, double-tap to reset.",
                            "Sơ đồ ${badgeLabel} toàn màn hình gồm ${scene.nodes.size} nút và ${scene.edges.size} liên kết. Chụm để phóng to, kéo để di chuyển, chạm đúp để đặt lại.",
                        )

                        Canvas(
                            Modifier
                                .fillMaxSize()
                                .semantics { contentDescription = canvasDesc }
                                .pointerInput(prepared, baseScale, vw, vh) {
                                    detectTapGestures(
                                        onDoubleTap = { tapPos ->
                                            if (abs(zoom - 1f) > 0.08f || abs(panX) > 6f || abs(panY) > 6f) {
                                                zoom = 1f
                                                panX = 0f
                                                panY = 0f
                                            } else {
                                                val nextZ = 2.0f
                                                val ratio = nextZ / zoom
                                                val cx = vw / 2f
                                                val cy = vh / 2f
                                                val nextPan = clampPan(
                                                    (panX - (tapPos.x - cx)) * ratio + (tapPos.x - cx),
                                                    (panY - (tapPos.y - cy)) * ratio + (tapPos.y - cy),
                                                    nextZ,
                                                    baseScale,
                                                    vw,
                                                    vh,
                                                )
                                                zoom = nextZ
                                                panX = nextPan.x
                                                panY = nextPan.y
                                            }
                                        },
                                    )
                                }
                                .pointerInput(prepared, baseScale, vw, vh) {
                                    detectTransformGestures { centroid, pan, gestureZoom, _ ->
                                        val prevZ = zoom
                                        val nextZ = (prevZ * gestureZoom).coerceIn(minZoom, maxZoom)
                                        val scaleRatio = nextZ / prevZ
                                        val cx = vw / 2f
                                        val cy = vh / 2f
                                        val rawX = (panX - (centroid.x - cx)) * scaleRatio + (centroid.x - cx) + pan.x
                                        val rawY = (panY - (centroid.y - cy)) * scaleRatio + (centroid.y - cy) + pan.y
                                        val clamped = clampPan(rawX, rawY, nextZ, baseScale, vw, vh)
                                        zoom = nextZ
                                        panX = clamped.x
                                        panY = clamped.y
                                    }
                                },
                        ) {
                            val totalScale = baseScale * zoom
                            val drawW = prepared.widthPx * totalScale
                            val drawH = prepared.heightPx * totalScale
                            val left = (size.width - drawW) / 2f + panX
                            val top = (size.height - drawH) / 2f + panY
                            withTransform({
                                translate(left = left, top = top)
                                scale(scaleX = totalScale, scaleY = totalScale, pivot = Offset.Zero)
                            }) {
                                drawPreparedMermaidScene(prepared, renderPalette, unitPx)
                            }
                        }

                        // Bottom floating zoom toolbar
                        val barFill = modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = true, enhancedEffects = enhanced)
                        val barBorder = modexGlassBorder(palette, uiStyle, enhancedEffects = enhanced)
                        Row(
                            modifier = Modifier
                                .align(Alignment.BottomCenter)
                                .navigationBarsPadding()
                                .modexSymmetricCutoutHorizontalPadding()
                                .padding(bottom = 16.dp)
                                .clip(CircleShape)
                                .background(barFill, CircleShape)
                                .modexGlassSheen(CircleShape, palette, uiStyle, enhancedEffects = enhanced, strong = true)
                                .border(barBorder, CircleShape)
                                .padding(horizontal = 6.dp, vertical = 2.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            ZoomControlPillButton(
                                label = "−",
                                contentDesc = tr("Zoom out", "Thu nhỏ"),
                                enabled = zoom > minZoom + 0.01f,
                                onClick = {
                                    val nextZ = (zoom / 1.25f).coerceIn(minZoom, maxZoom)
                                    val clamped = clampPan(panX, panY, nextZ, baseScale, vw, vh)
                                    zoom = nextZ
                                    panX = clamped.x
                                    panY = clamped.y
                                },
                            )
                            Box(
                                modifier = Modifier
                                    .heightIn(min = 48.dp)
                                    .widthIn(min = 64.dp)
                                    .clip(CircleShape)
                                    .clickable(
                                        interactionSource = remember { MutableInteractionSource() },
                                        indication = null,
                                        role = Role.Button,
                                        onClick = {
                                            zoom = 1f
                                            panX = 0f
                                            panY = 0f
                                        },
                                    )
                                    .padding(horizontal = 16.dp),
                                contentAlignment = Alignment.Center,
                            ) {
                                Text(
                                    tr("Fit", "Vừa"),
                                    color = palette.text,
                                    style = MaterialTheme.typography.labelLarge,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                )
                            }
                            ZoomControlPillButton(
                                label = "+",
                                contentDesc = tr("Zoom in", "Phóng to"),
                                enabled = zoom < maxZoom - 0.01f,
                                onClick = {
                                    val nextZ = (zoom * 1.25f).coerceIn(minZoom, maxZoom)
                                    val clamped = clampPan(panX, panY, nextZ, baseScale, vw, vh)
                                    zoom = nextZ
                                    panX = clamped.x
                                    panY = clamped.y
                                },
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ZoomControlPillButton(
    label: String,
    contentDesc: String,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val baseFill = modexGlassInnerControlColor(palette.surface, palette)
    val fill = if (pressed && enabled) pressedContainerColor(baseFill, palette) else baseFill
    Box(
        modifier = Modifier
            .size(48.dp)
            .clip(CircleShape)
            .clickable(
                enabled = enabled,
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics { contentDescription = contentDesc },
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(36.dp)
                .clip(CircleShape)
                .background(fill, CircleShape)
                .border(modexGlassBorder(palette), CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                label,
                color = if (enabled) palette.text else palette.subtext.copy(alpha = 0.45f),
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
            )
        }
    }
}
