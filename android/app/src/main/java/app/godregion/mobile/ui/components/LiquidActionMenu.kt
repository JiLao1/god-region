package app.godregion.mobile.ui.components

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.updateTransition
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.absoluteOffset
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.MoreHoriz
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.dismiss
import androidx.compose.ui.semantics.hideFromAccessibility
import androidx.compose.ui.semantics.paneTitle
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.util.lerp
import kotlin.math.pow

internal data class PageAction(
    val label: String,
    val icon: ImageVector,
    val enabled: Boolean = true,
    val onClick: () -> Unit,
)

private val TriggerSize = 48.dp
private val TriggerIcon = Icons.Outlined.MoreHoriz

@Composable
internal fun PageActionMenu(
    title: String,
    actions: List<PageAction>,
    content: @Composable (Modifier, @Composable () -> Unit) -> Unit,
) {
    if (actions.size <= 1) {
        content(Modifier) {
            actions.singleOrNull()?.let { action ->
                PageActionButton(action.icon, action.label, action.enabled, action.onClick)
            }
        }
        return
    }
    var expanded by remember { mutableStateOf(false) }
    var anchorBounds by remember { mutableStateOf<Rect?>(null) }
    val anchor = anchorBounds
    val transition = updateTransition(expanded, label = "action menu")
    val progress by transition.animateFloat(
        transitionSpec = {
            spring(
                dampingRatio = if (targetState) 0.74f else 0.93f,
                stiffness = if (targetState) 570f else 710f,
                visibilityThreshold = 0.001f,
            )
        },
        label = "menu bounds",
    ) { if (it) 1f else 0f }
    val visible = anchor != null && (expanded || transition.currentState || transition.isRunning)
    var hostOrigin by remember { mutableStateOf(Offset.Zero) }
    BackHandler(enabled = visible && expanded) { expanded = false }
    Box(Modifier.fillMaxSize().onGloballyPositioned { hostOrigin = it.positionInRoot() }) {
        val contentModifier = if (visible) Modifier.clearAndSetSemantics { hideFromAccessibility() } else Modifier
        content(contentModifier) {
            PageActionButton(
                icon = TriggerIcon,
                label = title,
                enabled = !visible,
                onClick = { expanded = true },
                modifier = Modifier.onGloballyPositioned { anchorBounds = it.boundsInRoot() }
                    .graphicsLayer { alpha = if (visible) 0f else 1f },
            )
        }
        if (visible) {
            Box(Modifier.matchParentSize().pointerInput(Unit) { detectTapGestures { expanded = false } })
            LiquidActionMenu(
                anchor = anchor.translate(-hostOrigin),
                title = title,
                expanded = expanded,
                progress = { progress },
                onDismiss = { expanded = false },
                actions = actions,
            )
        }
    }
}

@Composable
private fun PageActionButton(
    icon: ImageVector,
    label: String,
    enabled: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val pressScale by animateFloatAsState(
        if (pressed) 0.93f else 1f,
        spring(dampingRatio = 0.77f, stiffness = 800f),
        label = "page action press",
    )
    LiquidGlassSurface(
        radius = TriggerSize / 2,
        modifier = modifier.size(TriggerSize).graphicsLayer {
            scaleX = pressScale
            scaleY = pressScale
        },
        elevation = 1.dp,
    ) {
        Box(
            Modifier.fillMaxSize().clickable(
                enabled = enabled, role = Role.Button, interactionSource = interaction, indication = null,
                onClick = onClick,
            ),
            contentAlignment = Alignment.Center,
        ) {
            Icon(icon, contentDescription = label)
        }
    }
}

@Composable
private fun LiquidActionMenu(
    anchor: Rect,
    title: String,
    expanded: Boolean,
    progress: () -> Float,
    onDismiss: () -> Unit,
    actions: List<PageAction>,
) {
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val density = LocalDensity.current
        val anchorWidth = with(density) { anchor.width.toDp() }
        val anchorHeight = with(density) { anchor.height.toDp() }
        val menuWidth = minOf(240.dp, maxWidth - 24.dp).coerceAtLeast(anchorWidth)
        val anchorTop = with(density) { anchor.top.toDp() }
        val roomBelow = (maxHeight - anchorTop - 12.dp).coerceAtLeast(anchorHeight)
        val finalRight = minOf(with(density) { anchor.right.toDp() }, maxWidth - 12.dp)
        val finalLeft = maxOf(12.dp, finalRight - menuWidth)
        val colors = MaterialTheme.colorScheme
        val dark = colors.surface.luminance() < 0.5f
        val ready = remember(expanded) {
            derivedStateOf { expanded && progress() >= 0.92f }
        }
        val focus = remember { FocusRequester() }
        LaunchedEffect(ready.value) { if (ready.value) focus.requestFocus() }
        Box(
            Modifier.absoluteOffset(finalLeft, anchorTop).width(menuWidth)
                .drawWithCache {
                    val outline = Path()
                    // The menu is laid out at its final size. Only this outline
                    // and the painted position of its contents move per frame.
                    val initial = anchor.translate(Offset(-finalLeft.toPx(), -anchorTop.toPx()))
                    val endX = size.width / 2f
                    val endY = size.height / 2f
                    val panel = Brush.verticalGradient(listOf(
                        colors.surface.copy(alpha = if (dark) 0.97f else 0.96f),
                        colors.surfaceVariant.copy(alpha = if (dark) 0.94f else 0.90f),
                    ), 0f, size.height)
                    val rim = Brush.verticalGradient(listOf(
                        Color.White.copy(alpha = if (dark) 0.26f else 0.96f),
                        colors.outline.copy(alpha = if (dark) 0.28f else 0.42f),
                    ), 0f, size.height)
                    val stroke = Stroke(1.dp.toPx())
                    val shadowColor = Color.Black.copy(alpha = if (dark) 0.048f else 0.024f)

                    onDrawWithContent {
                        val raw = progress()
                        val fraction = raw.coerceIn(0f, 1f)
                        val rebound = (raw - 1f).coerceIn(0f, 0.07f)
                        val arc = 4f * fraction * (1f - fraction)
                        val width = lerp(initial.width, size.width, fraction.pow(1.6f)) +
                            12.dp.toPx() * arc + 105.dp.toPx() * rebound
                        val height = lerp(initial.height, size.height, fraction.pow(1.5f)) +
                            8.dp.toPx() * arc + 70.dp.toPx() * rebound
                        val x = lerp(initial.center.x, endX, raw)
                        val y = lerp(initial.center.y, endY, raw) + 16.dp.toPx() * arc
                        val topLeft = Offset(x - width / 2, y - height / 2)
                        val radius = lerp(minOf(width, height) / 2f, 24.dp.toPx(), fraction * fraction)
                        val round = CornerRadius(radius)
                        val bounds = Rect(topLeft, Size(width, height))
                        outline.reset()
                        outline.addRoundRect(RoundRect(
                            bounds,
                            topLeft = CornerRadius(radius * (1f + 0.08f * arc)),
                            topRight = CornerRadius(radius * (1f - 0.22f * arc)),
                            bottomRight = round,
                            bottomLeft = CornerRadius(radius * (1f + 0.14f * arc)),
                        ))
                        val shadow = (3f + 8f * fraction).dp.toPx()
                        for (band in 5 downTo 1) {
                            val spread = shadow * band / 5f
                            drawRoundRect(
                                shadowColor,
                                topLeft + Offset(-spread, shadow / 3 - spread),
                                Size(width + 2 * spread, height + 2 * spread),
                                CornerRadius(radius + spread),
                            )
                        }
                        clipPath(outline) {
                            drawRect(panel, topLeft = bounds.topLeft, size = bounds.size)
                            this@onDrawWithContent.drawContent()
                        }
                        // Draw the highlight on the same outline as the content clip.
                        drawPath(outline, rim, style = stroke)
                    }
                },
        ) {
            Column(
                Modifier.fillMaxWidth().heightIn(max = roomBelow)
                    .then(if (ready.value) Modifier.semantics {
                        paneTitle = title
                        dismiss { onDismiss(); true }
                    }.onPreviewKeyEvent {
                        if (it.key == Key.Escape && it.type == KeyEventType.KeyUp) {
                            onDismiss()
                            true
                        } else false
                    }.focusRequester(focus).focusable()
                    else Modifier.clearAndSetSemantics { hideFromAccessibility() })
                    .verticalScroll(rememberScrollState())
                    .padding(vertical = 6.dp),
            ) {
                actions.forEachIndexed { index, action ->
                    DropdownMenuItem(
                        text = { Text(action.label) },
                        leadingIcon = { Icon(action.icon, contentDescription = null) },
                        enabled = ready.value && action.enabled,
                        modifier = Modifier.graphicsLayer {
                            val fraction = progress()
                            val delay = (index * 0.035f).coerceAtMost(0.13f)
                            val reveal = ((fraction - 0.30f - delay) / 0.56f).coerceIn(0f, 1f)
                            alpha = reveal * reveal * (3f - 2f * reveal)
                            translationX = 24.dp.toPx() * (1f - reveal)
                            translationY = 10.dp.toPx() * (1f - reveal)
                            scaleX = 0.94f + 0.06f * reveal
                            scaleY = scaleX
                        },
                        onClick = {
                            onDismiss()
                            action.onClick()
                        },
                    )
                }
            }
            Icon(
                TriggerIcon, contentDescription = null,
                modifier = Modifier.align(Alignment.TopStart).size(24.dp).graphicsLayer {
                    val fraction = progress().coerceIn(0f, 1f)
                    translationX = anchor.center.x - finalLeft.toPx() - size.width / 2 - 22.dp.toPx() * fraction
                    translationY = anchor.height / 2 - size.height / 2 + 17.dp.toPx() * fraction
                    alpha = (1f - 3.2f * fraction).coerceIn(0f, 1f)
                    scaleX = 1f - 0.14f * fraction
                    scaleY = scaleX
                },
            )
        }
    }
}
