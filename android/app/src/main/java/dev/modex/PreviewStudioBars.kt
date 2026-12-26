package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex

internal fun formatIssuesSummary(
    consoleCount: Int,
    networkCount: Int,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when {
    consoleCount > 0 && networkCount > 0 -> trNow(
        "${consoleCount + networkCount} issues ($consoleCount console · $networkCount network)",
        "${consoleCount + networkCount} sự cố ($consoleCount console · $networkCount mạng)",
        lang,
    )
    consoleCount > 0 -> trNow(
        "$consoleCount console ${if (consoleCount == 1) "error" else "errors"}",
        "$consoleCount lỗi console",
        lang,
    )
    networkCount > 0 -> trNow(
        "$networkCount network ${if (networkCount == 1) "error" else "errors"}",
        "$networkCount lỗi mạng",
        lang,
    )
    else -> ""
}

internal fun formatIssuesChipLabel(
    consoleCount: Int,
    networkCount: Int,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when {
    consoleCount > 0 && networkCount > 0 -> trNow(
        "+ ${consoleCount + networkCount} issues",
        "+ ${consoleCount + networkCount} sự cố",
        lang,
    )
    consoleCount > 0 -> trNow(
        "+ $consoleCount console ${if (consoleCount == 1) "error" else "errors"}",
        "+ $consoleCount lỗi console",
        lang,
    )
    networkCount > 0 -> trNow(
        "+ $networkCount network ${if (networkCount == 1) "error" else "errors"}",
        "+ $networkCount lỗi mạng",
        lang,
    )
    else -> ""
}

@Composable
internal fun PreviewStudioModeBar(
    mode: PreviewStudioMode,
    onSelectMode: (PreviewStudioMode) -> Unit,
) {
    val palette = LocalModexPalette.current
    Box(
        Modifier
            .fillMaxWidth()
            .background(modexGlassSurfaceColor(palette.mantle, palette, strong = true))
            .modexGlassSheen(RoundedCornerShape(0.dp), palette, strong = true)
            .padding(horizontal = 12.dp, vertical = 6.dp),
    ) {
        ModexSegmentedControl(
            options = listOf(
                PreviewStudioMode.LIVE to tr("Live App", "App đang chạy"),
                PreviewStudioMode.REFERENCE to tr("Reference", "Tham khảo"),
            ),
            selected = mode,
            onSelect = onSelectMode,
            compact = true,
        )
    }
    ModexGlassTopBarDivider()
}

@Composable
internal fun PreviewStudioHeaderBar(
    activeTunnel: PreviewTunnel?,
    compactHeaderPath: String,
    codeUpdated: Boolean,
    mode: PreviewStudioMode = PreviewStudioMode.LIVE,
    referenceCompactUrl: String = "",
    referenceActive: Boolean = false,
    onBack: () -> Unit,
    onToggleRouteBar: () -> Unit,
    onReload: () -> Unit,
    onOpenTargets: () -> Unit,
    onToggleReferenceUrlBar: () -> Unit = {},
) {
    val palette = LocalModexPalette.current
    val isRef = mode == PreviewStudioMode.REFERENCE
    val backToChatDesc = tr("Back to chat", "Quay lại cuộc trò chuyện")
    val toggleRouteBarDesc = if (isRef) {
        tr("Toggle reference URL bar", "Ẩn/hiện thanh URL tham khảo")
    } else {
        tr("Toggle route bar", "Ẩn/hiện thanh đường dẫn")
    }
    val headerClickable = if (isRef) referenceActive else activeTunnel != null
    // Compact 56dp header matching ChatHeader & DESIGN.md.
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 56.dp)
            .background(modexGlassSurfaceColor(palette.mantle, palette, strong = true))
            .modexGlassSheen(RoundedCornerShape(0.dp), palette, strong = true)
            .padding(horizontal = 8.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        ModexHeaderCircleButton(
            icon = ChatIcon.Back,
            description = backToChatDesc,
            onClick = onBack,
        )

        Column(
            Modifier
                .weight(1f)
                .heightIn(min = 48.dp)
                .clip(RoundedCornerShape(8.dp))
                .clickable(enabled = headerClickable, onClick = if (isRef) onToggleReferenceUrlBar else onToggleRouteBar)
                .padding(horizontal = 6.dp, vertical = 4.dp)
                .semantics {
                    if (headerClickable) contentDescription = toggleRouteBarDesc
                },
            verticalArrangement = Arrangement.Center,
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (isRef) {
                    val refShape = RoundedCornerShape(8.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.surface, palette),
                        shape = refShape,
                        border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.55f)),
                    ) {
                        Text(
                            "REF",
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.Bold,
                            color = palette.accent,
                            modifier = Modifier
                                .modexGlassSheen(refShape, palette)
                                .padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                }
                Text(
                    if (isRef) {
                        referenceCompactUrl.ifBlank { tr("UI Reference", "Tham khảo giao diện") }
                    } else {
                        activeTunnel?.target?.displayLabel ?: tr("Preview Studio", "Bản xem trước")
                    },
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
            }
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Text(
                    if (isRef) {
                        if (referenceActive) {
                            tr("External HTTPS · tap to change URL", "HTTPS bên ngoài · chạm để đổi URL")
                        } else {
                            tr("Read-only external reference", "Trang tham khảo chỉ đọc")
                        }
                    } else {
                        compactHeaderPath.ifBlank { tr("Loopback tunnel over SSH", "Đường hầm cục bộ qua SSH") }
                    },
                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                    color = if (headerClickable) palette.accent else palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (headerClickable) {
                    ChatGlyph(ChatIcon.ChevronDown, color = palette.subtext, glyphSize = 12.dp)
                }
            }
        }

        if (headerClickable) {
            IconButton(
                onClick = onReload,
                modifier = Modifier.size(48.dp),
            ) {
                Box {
                    ChatGlyph(
                        ChatIcon.Refresh,
                        description = tr("Reload preview", "Tải lại bản xem trước"),
                        color = if (!isRef && codeUpdated) palette.success else palette.text,
                    )
                    if (!isRef && codeUpdated) {
                        Box(
                            Modifier
                                .size(7.dp)
                                .align(Alignment.TopEnd)
                                .clip(CircleShape)
                                .background(palette.success),
                        )
                    }
                }
            }
        }

        FilledTonalButton(
            onClick = if (isRef) onToggleReferenceUrlBar else onOpenTargets,
            colors = ButtonDefaults.filledTonalButtonColors(
                containerColor = palette.surface,
                contentColor = palette.accent,
            ),
            modifier = Modifier.heightIn(min = 48.dp),
            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
        ) {
            Text(
                if (isRef) tr("URL", "URL") else tr("Servers", "Máy chủ"),
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
    ModexGlassTopBarDivider()
}

@Composable
internal fun PreviewStudioRouteBar(
    canGoBack: Boolean,
    canGoForward: Boolean,
    routeInput: String,
    routeError: String,
    placeholderText: String = "/route",
    barDescription: String? = null,
    inputDescription: String? = null,
    onGoBack: () -> Unit,
    onGoForward: () -> Unit,
    onRouteInputChange: (String) -> Unit,
    onSubmitRoute: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val routeBarDesc = barDescription ?: tr("Preview route bar", "Thanh đường dẫn xem trước")
    val routeInputDesc = inputDescription ?: tr("Preview route input", "Ô nhập đường dẫn xem trước")
    Column(
        Modifier
            .fillMaxWidth()
            .background(modexGlassSurfaceColor(palette.mantle, palette, strong = true))
            .modexGlassSheen(RoundedCornerShape(0.dp), palette, strong = true)
            .padding(horizontal = 8.dp, vertical = 6.dp)
            .semantics { contentDescription = routeBarDesc },
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        val fontScale = LocalDensity.current.fontScale
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val splitRouteRow = maxWidth < 380.dp || fontScale > 1.15f
            @Composable
            fun backBtn() {
                IconButton(
                    onClick = onGoBack,
                    enabled = canGoBack,
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Back,
                        description = tr("Preview back", "Quay lại"),
                        color = if (canGoBack) palette.text else palette.subtext.copy(alpha = 0.4f),
                        glyphSize = 18.dp,
                    )
                }
            }
            @Composable
            fun forwardBtn() {
                IconButton(
                    onClick = onGoForward,
                    enabled = canGoForward,
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Forward,
                        description = tr("Preview forward", "Tiến tới"),
                        color = if (canGoForward) palette.text else palette.subtext.copy(alpha = 0.4f),
                        glyphSize = 18.dp,
                    )
                }
            }
            @Composable
            fun routeField(fieldModifier: Modifier) {
                OutlinedTextField(
                    value = routeInput,
                    onValueChange = onRouteInputChange,
                    singleLine = true,
                    placeholder = {
                        Text(
                            placeholderText,
                            style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                        )
                    },
                    textStyle = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                    isError = routeError.isNotEmpty(),
                    shape = RoundedCornerShape(10.dp),
                    colors = modexOutlinedTextFieldColors(),
                    keyboardOptions = KeyboardOptions(
                        keyboardType = KeyboardType.Uri,
                        imeAction = ImeAction.Go,
                    ),
                    keyboardActions = KeyboardActions(onGo = { onSubmitRoute() }),
                    modifier = fieldModifier.semantics { contentDescription = routeInputDesc },
                )
            }
            @Composable
            fun goBtn() {
                FilledIconButton(
                    onClick = onSubmitRoute,
                    colors = IconButtonDefaults.filledIconButtonColors(
                        containerColor = palette.surface,
                        contentColor = palette.accent,
                    ),
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Check,
                        description = tr("Go", "Đi tới"),
                        color = palette.accent,
                        glyphSize = 18.dp,
                    )
                }
            }
            if (splitRouteRow) {
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        routeField(Modifier.weight(1f))
                        goBtn()
                    }
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        backBtn()
                        forwardBtn()
                    }
                }
            } else {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    backBtn()
                    forwardBtn()
                    routeField(Modifier.weight(1f))
                    goBtn()
                }
            }
        }
    }
    HorizontalDivider(color = palette.hairline)
    if (routeError.isNotEmpty()) {
        // Zero-height overlay below the divider so validation errors never resize the WebView viewport.
        Layout(
            modifier = Modifier
                .fillMaxWidth()
                .zIndex(2f),
            content = {
                val errShape = RoundedCornerShape(10.dp)
                Surface(
                    color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                    shape = errShape,
                    border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.5f)),
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 6.dp),
                ) {
                    Text(
                        routeError,
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.danger,
                        modifier = Modifier
                            .modexGlassSheen(errShape, palette, strong = true)
                            .padding(horizontal = 12.dp, vertical = 8.dp),
                    )
                }
            },
        ) { measurables, constraints ->
            val placeable = measurables.first().measure(constraints.copy(minHeight = 0, maxHeight = Constraints.Infinity))
            layout(width = placeable.width, height = 0) {
                placeable.placeRelative(0, 0)
            }
        }
    }
}

@Composable
internal fun PreviewStudioStatusBanners(
    activeTunnel: PreviewTunnel?,
    loadProgress: Int,
    tunnelConnecting: Boolean,
    codeUpdated: Boolean,
    blockedNotice: String,
    pageError: String,
    targetsError: String,
    showTargetSheet: Boolean,
    consoleErrorCount: Int,
    networkErrorCount: Int,
    onReloadUpdated: () -> Unit,
    onDismissCodeUpdated: () -> Unit,
    onDismissBlockedNotice: () -> Unit,
    onRetryPage: () -> Unit,
    onOpenTargets: () -> Unit,
    onOpenIssues: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val totalIssues = consoleErrorCount + networkErrorCount
    val hasProgress = loadProgress in 1..99 || tunnelConnecting
    val hasCodeUpdated = activeTunnel != null && codeUpdated
    val hasBlocked = blockedNotice.isNotBlank()
    val hasPageError = pageError.isNotBlank()
    val hasTargetsError = targetsError.isNotBlank() && !showTargetSheet
    val hasIssues = activeTunnel != null && totalIssues > 0
    if (!hasProgress && !hasCodeUpdated && !hasBlocked && !hasPageError && !hasTargetsError && !hasIssues) {
        return
    }

    // Zero-height overlay drawn above the sibling WebView Box (zIndex = 1f) so progress/notices never resize the viewport.
    Layout(
        modifier = Modifier
            .fillMaxWidth()
            .zIndex(1f),
        content = {
            Column(Modifier.fillMaxWidth()) {
                if (hasProgress) {
                    LinearProgressIndicator(
                        progress = { if (tunnelConnecting) 0.35f else loadProgress / 100f },
                        modifier = Modifier.fillMaxWidth(),
                        color = palette.accent,
                        trackColor = palette.surface.copy(alpha = 0.35f),
                    )
                }

                if (hasCodeUpdated) {
                    val codeUpdatedDesc = tr("Code updated banner", "Thông báo mã đã cập nhật")
                    val bannerShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                        shape = bannerShape,
                        border = modexGlassBorder(palette, accent = palette.success.copy(alpha = 0.6f)),
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 6.dp)
                            .semantics { contentDescription = codeUpdatedDesc },
                    ) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(bannerShape, palette, strong = true)
                                .padding(start = 12.dp, end = 4.dp, top = 2.dp, bottom = 2.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Box(Modifier.size(8.dp).clip(CircleShape).background(palette.success))
                            Text(
                                tr("Code updated · Reload to see changes", "Mã đã cập nhật · Tải lại để xem thay đổi"),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.text,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f).padding(vertical = 4.dp),
                            )
                            TextButton(
                                onClick = onReloadUpdated,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Reload", "Tải lại"), color = palette.success)
                            }
                            IconButton(onClick = onDismissCodeUpdated, modifier = Modifier.size(48.dp)) {
                                ChatGlyph(ChatIcon.Close, description = tr("Dismiss reload banner", "Ẩn thông báo tải lại"), color = palette.subtext, glyphSize = 18.dp)
                            }
                        }
                    }
                }

                if (hasBlocked) {
                    val bannerShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                        shape = bannerShape,
                        border = modexGlassBorder(palette, accent = palette.warning.copy(alpha = 0.6f)),
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(bannerShape, palette, strong = true)
                                .padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                blockedNotice,
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.warning,
                                modifier = Modifier.weight(1f),
                            )
                            IconButton(onClick = onDismissBlockedNotice, modifier = Modifier.size(48.dp)) {
                                ChatGlyph(ChatIcon.Close, description = tr("Dismiss notice", "Ẩn thông báo"), color = palette.subtext, glyphSize = 18.dp)
                            }
                        }
                    }
                }

                if (hasPageError) {
                    val bannerShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                        shape = bannerShape,
                        border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.5f)),
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(bannerShape, palette, strong = true)
                                .padding(start = 12.dp, end = 8.dp, top = 10.dp, bottom = 4.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            Text(
                                pageError,
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.danger,
                                modifier = Modifier.fillMaxWidth(),
                            )
                            Row(
                                Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                TextButton(
                                    onClick = onRetryPage,
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Retry", "Thử lại"), color = palette.accent, maxLines = 1, softWrap = false)
                                }
                                TextButton(
                                    onClick = onOpenTargets,
                                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Servers", "Máy chủ"), color = palette.subtext, maxLines = 1, softWrap = false)
                                }
                            }
                        }
                    }
                }

                if (hasTargetsError) {
                    val bannerShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                        shape = bannerShape,
                        border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.5f)),
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
                    ) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(bannerShape, palette, strong = true)
                                .padding(start = 12.dp, end = 8.dp, top = 8.dp, bottom = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                targetsError,
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.danger,
                                modifier = Modifier.weight(1f),
                            )
                            TextButton(
                                onClick = onOpenTargets,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Servers", "Máy chủ"), color = palette.accent)
                            }
                        }
                    }
                }

                if (hasIssues) {
                    val viewIssuesDesc = tr("View preview issues", "Xem sự cố bản xem trước")
                    val bannerShape = RoundedCornerShape(10.dp)
                    Surface(
                        onClick = onOpenIssues,
                        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                        shape = bannerShape,
                        border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.55f)),
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 6.dp)
                            .heightIn(min = 48.dp)
                            .semantics { contentDescription = viewIssuesDesc },
                    ) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(bannerShape, palette, strong = true)
                                .padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ChatGlyph(ChatIcon.Error, color = palette.danger, glyphSize = 16.dp)
                            Text(
                                formatIssuesSummary(consoleErrorCount, networkErrorCount, lang),
                                style = MaterialTheme.typography.labelMedium,
                                color = palette.danger,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            Text(tr("View", "Xem"), style = MaterialTheme.typography.labelSmall, color = palette.accent)
                        }
                    }
                }
            }
        },
    ) { measurables, constraints ->
        val placeable = measurables.first().measure(constraints.copy(minHeight = 0, maxHeight = Constraints.Infinity))
        layout(width = placeable.width, height = 0) {
            placeable.placeRelative(0, 0)
        }
    }
}

@Composable
internal fun PreviewStudioBottomBar(
    viewportPreset: PreviewViewportPreset,
    tunnelActive: Boolean,
    tunnelConnecting: Boolean,
    connected: Boolean,
    inspectMode: Boolean,
    capturing: Boolean,
    annotationSending: Boolean,
    onSelectViewport: (PreviewViewportPreset) -> Unit,
    onToggleInspect: () -> Unit,
    onAnnotate: () -> Unit,
) {
    val palette = LocalModexPalette.current
    // Bottom Studio Bar (viewport toggle + Inspect toggle + Annotate CTA) on base surface so mantle controls pop cleanly.
    HorizontalDivider(color = palette.hairline)
    val inspectElementDesc = tr("Inspect element", "Soi phần tử")
    val inspectStateDesc = if (inspectMode) tr("On", "Bật") else tr("Off", "Tắt")
    val annotatePreviewDesc = tr("Annotate preview", "Khoanh sửa bản xem trước")
    val fontScale = LocalDensity.current.fontScale
    BoxWithConstraints(
        Modifier
            .fillMaxWidth()
            .background(modexGlassSurfaceColor(palette.base, palette, strong = true))
            .modexGlassSheen(RoundedCornerShape(0.dp), palette, strong = true),
    ) {
        val stackRows = maxWidth < 380.dp || fontScale > 1.15f
        @Composable
        fun viewportToggle(toggleModifier: Modifier) {
            ModexSegmentedControl(
                options = listOf(
                    PreviewViewportPreset.MOBILE to tr(PreviewViewportPreset.MOBILE.label, "Di động"),
                    PreviewViewportPreset.DESKTOP to tr(PreviewViewportPreset.DESKTOP.label, "Máy tính"),
                ),
                selected = viewportPreset,
                onSelect = onSelectViewport,
                enabled = tunnelActive && !tunnelConnecting,
                modifier = toggleModifier,
                compact = true,
            )
        }
        @Composable
        fun inspectBtn(btnModifier: Modifier) {
            val inspectBorder = if (inspectMode) {
                BorderStroke(1.dp, palette.accent)
            } else {
                modexGlassBorder(palette)
            }
            Surface(
                onClick = onToggleInspect,
                enabled = tunnelActive && !tunnelConnecting && !capturing && !annotationSending,
                color = modexGlassSurfaceColor(if (inspectMode) palette.surface else palette.mantle, palette),
                shape = CircleShape,
                border = inspectBorder,
                modifier = btnModifier
                    .heightIn(min = 48.dp)
                    .semantics {
                        contentDescription = inspectElementDesc
                        stateDescription = inspectStateDesc
                    },
            ) {
                Row(
                    Modifier
                        .modexGlassSheen(CircleShape, palette)
                        .padding(horizontal = 14.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
                ) {
                    ChatGlyph(
                        ChatIcon.Inspect,
                        color = if (inspectMode) palette.accent else palette.text,
                        glyphSize = 16.dp,
                    )
                    Text(
                        tr("Inspect", "Soi"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.Medium,
                        color = if (inspectMode) palette.accent else palette.text,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
        @Composable
        fun annotateBtn(btnModifier: Modifier) {
            Button(
                onClick = onAnnotate,
                enabled = tunnelActive && connected && !tunnelConnecting && !capturing && !annotationSending,
                modifier = btnModifier.heightIn(min = 48.dp).semantics { contentDescription = annotatePreviewDesc },
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
            ) {
                if (capturing) {
                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.onAccent)
                    Spacer(Modifier.width(6.dp))
                    Text(
                        tr("Capturing…", "Đang chụp…"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                } else {
                    ChatGlyph(ChatIcon.Annotate, color = palette.onAccent, glyphSize = 16.dp)
                    Spacer(Modifier.width(4.dp))
                    Text(
                        tr("Annotate", "Khoanh sửa"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
        if (stackRows) {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                viewportToggle(Modifier.fillMaxWidth())
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    inspectBtn(Modifier.weight(1f))
                    annotateBtn(Modifier.weight(1f))
                }
            }
        } else {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                viewportToggle(Modifier.weight(1f))
                inspectBtn(Modifier)
                annotateBtn(Modifier)
            }
        }
    }
}
