package dev.modex

import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.runtime.Composable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import kotlin.math.abs

internal fun sidebarSwipeDirectionMatches(sessionsOpen: Boolean, dx: Float): Boolean =
    if (sessionsOpen) dx < 0f else dx > 0f

internal fun isSidebarSwipeGesture(
    sessionsOpen: Boolean,
    totalDx: Float,
    totalDy: Float,
    touchSlop: Float,
): Boolean {
    val absX = abs(totalDx)
    if (absX <= touchSlop) return false
    if (!sidebarSwipeDirectionMatches(sessionsOpen, totalDx)) return false
    return absX > abs(totalDy) * 1.25f
}

internal fun sidebarSwipeInitialDragOffset(totalDx: Float, touchSlop: Float): Float {
    val absX = abs(totalDx)
    if (absX <= touchSlop) return 0f
    val overflow = absX - touchSlop
    return if (totalDx > 0f) overflow else -overflow
}

internal fun sidebarSwipeYieldsToChild(
    blocked: Boolean,
    canScrollBackward: Boolean,
    canScrollForward: Boolean,
    dx: Float,
): Boolean {
    if (blocked) return true
    return when {
        dx > 0f -> canScrollBackward
        dx < 0f -> canScrollForward
        else -> false
    }
}

internal fun sidebarSettleVelocity(velocityPxPerSec: Float, widthPx: Float): Float {
    if (!velocityPxPerSec.isFinite() || !widthPx.isFinite() || widthPx <= 0f) return 0f
    return (velocityPxPerSec / widthPx).coerceIn(-6f, 6f)
}

internal enum class WorkspaceDrawer {
    NONE,
    SESSIONS,
    SESSION_MENU,
}

internal const val RIGHT_EDGE_BACK_EXCLUSION_DP = 28f

internal fun isInRightEdgeBackExclusion(
    downX: Float,
    widthPx: Float,
    edgeExclusionPx: Float,
): Boolean = widthPx > 0f && edgeExclusionPx > 0f && downX >= (widthPx - edgeExclusionPx)

internal fun resolveWorkspaceSwipeDrawer(
    activeDrawer: WorkspaceDrawer,
    totalDx: Float,
    totalDy: Float,
    touchSlop: Float,
    downX: Float,
    widthPx: Float,
    rightEdgeExclusionPx: Float,
    allowSessionMenu: Boolean,
): Pair<WorkspaceDrawer, Boolean>? {
    val absX = abs(totalDx)
    if (absX <= touchSlop) return null
    if (absX <= abs(totalDy) * 1.25f) return null
    return when (activeDrawer) {
        WorkspaceDrawer.SESSIONS -> if (totalDx < 0f) WorkspaceDrawer.SESSIONS to false else null
        WorkspaceDrawer.SESSION_MENU -> if (totalDx > 0f) WorkspaceDrawer.SESSION_MENU to false else null
        WorkspaceDrawer.NONE -> when {
            totalDx > 0f -> WorkspaceDrawer.SESSIONS to true
            totalDx < 0f && allowSessionMenu && !isInRightEdgeBackExclusion(downX, widthPx, rightEdgeExclusionPx) ->
                WorkspaceDrawer.SESSION_MENU to true
            else -> null
        }
    }
}

internal fun shouldCommitRightDrawerSwipe(
    opening: Boolean,
    progress: Float,
    velocityPxPerSec: Float,
    flingThresholdPxPerSec: Float,
): Boolean = shouldCommitSidebarSwipe(
    opening = opening,
    progress = progress,
    velocityPxPerSec = -velocityPxPerSec,
    flingThresholdPxPerSec = flingThresholdPxPerSec,
)

internal class SidebarSwipeGuard {
    var blocked: Boolean = false
    var horizontalScroll: ScrollState? = null

    fun reset() {
        blocked = false
        horizontalScroll = null
    }

    fun shouldYield(dx: Float): Boolean {
        val scroll = horizontalScroll
        return sidebarSwipeYieldsToChild(
            blocked = blocked,
            canScrollBackward = scroll?.canScrollBackward == true,
            canScrollForward = scroll?.canScrollForward == true,
            dx = dx,
        )
    }
}

internal val LocalSidebarSwipeGuard = staticCompositionLocalOf<SidebarSwipeGuard?> { null }

@Composable
internal fun Modifier.blockSidebarSwipe(): Modifier {
    val guard = LocalSidebarSwipeGuard.current ?: return this
    return pointerInput(guard) {
        awaitEachGesture {
            awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
            guard.blocked = true
        }
    }
}

@Composable
internal fun Modifier.yieldSidebarSwipe(scrollState: ScrollState): Modifier {
    val guard = LocalSidebarSwipeGuard.current ?: return this
    return pointerInput(guard, scrollState) {
        awaitEachGesture {
            awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
            guard.horizontalScroll = scrollState
        }
    }
}

internal fun shouldCommitSidebarSwipe(
    opening: Boolean,
    progress: Float,
    velocityPxPerSec: Float,
    flingThresholdPxPerSec: Float,
): Boolean = if (opening) {
    when {
        velocityPxPerSec <= -flingThresholdPxPerSec -> false
        velocityPxPerSec >= flingThresholdPxPerSec -> true
        else -> progress >= 0.25f
    }
} else {
    when {
        velocityPxPerSec >= flingThresholdPxPerSec -> false
        velocityPxPerSec <= -flingThresholdPxPerSec -> true
        else -> progress <= 0.75f
    }
}
