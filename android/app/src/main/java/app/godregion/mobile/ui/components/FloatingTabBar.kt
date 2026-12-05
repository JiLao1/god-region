package app.godregion.mobile.ui.components

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.interaction.collectIsHoveredAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.mandatorySystemGestures
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Assignment
import androidx.compose.material.icons.automirrored.outlined.Chat
import androidx.compose.material.icons.outlined.CalendarMonth
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.roundToInt

private val tabItems = listOf(
    "主页" to Icons.Outlined.Home,
    "课表" to Icons.Outlined.CalendarMonth,
    "DDL" to Icons.AutoMirrored.Outlined.Assignment,
    "群聊" to Icons.AutoMirrored.Outlined.Chat,
)
private val tabInset = 5.dp
private const val PressLift = 0.16f
private const val MaximumTabVelocity = 9f
private val tabTapSpring = spring<Float>(dampingRatio = 0.88f, stiffness = 850f, visibilityThreshold = 0.008f)
private val tabSettleSpring = spring<Float>(dampingRatio = 0.79f, stiffness = 560f, visibilityThreshold = 0.008f)

@Composable
internal fun FloatingTabBar(tab: Int, unread: Int, backdrop: LiquidBackdrop?, onSelect: (Int) -> Unit) {
    val selectTab by rememberUpdatedState(onSelect)
    val currentTab by rememberUpdatedState(tab)
    val scope = rememberCoroutineScope()
    val indicator = remember { Animatable(tab.toFloat()) }
    val lift = remember { Animatable(0f) }
    var heldPosition by remember { mutableFloatStateOf(Float.NaN) }
    var dragVelocity by remember { mutableFloatStateOf(0f) }
    val lensPosition: () -> Float = remember(indicator) {
        { if (heldPosition.isNaN()) indicator.value else heldPosition }
    }
    val lensSpeed: () -> Float = remember(indicator) {
        { if (heldPosition.isNaN()) indicator.velocity else dragVelocity }
    }
    val highlightedTab by remember {
        derivedStateOf { lensPosition().roundToInt().coerceIn(tabItems.indices) }
    }
    var handlingTouch by remember { mutableStateOf(false) }
    var pressedTab by remember { mutableIntStateOf(-1) }
    LaunchedEffect(tab) {
        // Widget links and the system Back action can change the selected page.
        if (!handlingTouch && indicator.targetValue != tab.toFloat()) {
            indicator.animateTo(tab.toFloat(), tabSettleSpring)
        }
    }

    val colors = MaterialTheme.colorScheme
    val dark = colors.surface.luminance() < 0.5f
    Box(
        Modifier.fillMaxWidth().windowInsetsPadding(
            WindowInsets.navigationBars.union(WindowInsets.mandatorySystemGestures.only(WindowInsetsSides.Bottom)),
        ).padding(start = 20.dp, top = 6.dp, end = 20.dp, bottom = 10.dp),
        contentAlignment = Alignment.Center,
    ) {
        Box(
            Modifier.widthIn(max = 360.dp).fillMaxWidth()
                .pointerInput(Unit) {
                    var selectionJob: Job? = null
                    var liftJob: Job? = null
                    val velocityTracker = VelocityTracker()

                    awaitEachGesture {
                        val down = awaitFirstDown(pass = PointerEventPass.Initial)
                        down.consume()
                        selectionJob?.cancel()
                        val inset = tabInset.toPx()
                        val slot = ((size.width - inset * 2) / tabItems.size).coerceAtLeast(1f)
                        fun positionAt(x: Float): Float = (x - inset) / slot - 0.5f
                        pressedTab = positionAt(down.position.x).roundToInt().coerceIn(tabItems.indices)
                        val grabbedAt = lensPosition() - positionAt(down.position.x)
                        val grabOffset = if (abs(grabbedAt) <= 0.56f) grabbedAt else 0f
                        fun dragPositionAt(x: Float): Float {
                            val raw = positionAt(x) + grabOffset
                            val inside = raw.coerceIn(0f, tabItems.lastIndex.toFloat())
                            return inside + ((raw - inside) * 0.28f).coerceIn(-0.16f, 0.16f)
                        }
                        dragVelocity = 0f
                        handlingTouch = true
                        liftJob?.cancel()
                        liftJob = scope.launch(start = CoroutineStart.UNDISPATCHED) {
                            indicator.stop()
                            lift.animateTo(PressLift, tween(60, easing = LinearOutSlowInEasing))
                        }

                        var dragging = false
                        var selected: Int? = null
                        try {
                            while (true) {
                                val event = awaitPointerEvent(PointerEventPass.Initial)
                                val change = event.changes.firstOrNull { it.id == down.id } ?: break
                                if (event.changes.any { it.id != down.id && it.pressed }) break
                                val x = change.position.x
                                val delta = change.position - down.position
                                if (dragging) velocityTracker.addPosition(change.uptimeMillis, change.position)
                                if (!change.pressed) {
                                    if (!change.isConsumed && (dragging || (x >= 0f && x <= size.width &&
                                            change.position.y >= 0f && change.position.y <= size.height))) {
                                        if (dragging) {
                                            heldPosition = dragPositionAt(x)
                                            dragVelocity = (velocityTracker.calculateVelocity().x / slot)
                                                .coerceIn(-MaximumTabVelocity, MaximumTabVelocity)
                                        }
                                        val destination = if (dragging) {
                                            heldPosition + (dragVelocity * 0.032f).coerceIn(-0.20f, 0.20f)
                                        } else positionAt(x)
                                        selected = destination.roundToInt().coerceIn(tabItems.indices)
                                    }
                                    change.consume()
                                    break
                                }
                                if (change.isConsumed) break
                                if (!dragging && abs(delta.x) > viewConfiguration.touchSlop && abs(delta.x) > abs(delta.y)) {
                                    dragging = true
                                    pressedTab = -1
                                    velocityTracker.resetTracking()
                                    velocityTracker.addPosition(down.uptimeMillis, down.position)
                                    velocityTracker.addPosition(change.uptimeMillis, change.position)
                                    liftJob?.cancel()
                                    liftJob = scope.launch {
                                        lift.animateTo(1f, spring(dampingRatio = 0.82f, stiffness = 950f))
                                    }
                                } else if (!dragging && abs(delta.y) > viewConfiguration.touchSlop) {
                                    break
                                }
                                if (dragging) {
                                    heldPosition = dragPositionAt(x)
                                    val speed = (velocityTracker.calculateVelocity().x / slot)
                                        .coerceIn(-MaximumTabVelocity, MaximumTabVelocity)
                                    dragVelocity += (speed - dragVelocity) * 0.45f
                                    change.consume()
                                }
                            }
                        } finally {
                            pressedTab = -1
                            val destination = selected ?: currentTab
                            val changed = selected != null && destination != currentTab
                            val releasePosition = heldPosition
                            val releaseVelocity = when {
                                dragging && selected != null -> dragVelocity
                                changed -> ((destination - lensPosition()) * 12f).coerceIn(-MaximumTabVelocity, MaximumTabVelocity)
                                else -> 0f
                            }

                            // Commit while handling the up event, independently of the lens settling.
                            handlingTouch = false
                            if (changed) selectTab(destination)
                            selectionJob = scope.launch(start = CoroutineStart.UNDISPATCHED) {
                                if (!releasePosition.isNaN()) indicator.snapTo(releasePosition)
                                heldPosition = Float.NaN
                                indicator.animateTo(
                                    destination.toFloat(),
                                    if (changed && !dragging) tabTapSpring else tabSettleSpring,
                                    initialVelocity = releaseVelocity,
                                )
                            }
                            liftJob?.cancel()
                            liftJob = scope.launch {
                                lift.animateTo(0f, spring(dampingRatio = 0.80f, stiffness = 440f, visibilityThreshold = 0.004f))
                            }
                        }
                    }
                },
        ) {
            GlassNavigationBackground(backdrop, Modifier.matchParentSize())
            Row(
                Modifier.fillMaxWidth().drawWithCache {
                    val inset = tabInset.toPx()
                    val slot = (size.width - inset * 2).coerceAtLeast(1f) / tabItems.size
                    val barHeight = size.height
                    val edgeAllowance = 11.dp.toPx()
                    val outline = Path()
                    val resting = Brush.verticalGradient(
                        listOf(
                            colors.surface.copy(alpha = if (dark) 0.45f else 0.63f),
                            colors.primaryContainer.copy(alpha = if (dark) 0.52f else 0.70f),
                            colors.primary.copy(alpha = if (dark) 0.21f else 0.12f),
                        ),
                        inset, barHeight - inset,
                    )
                    val rim = Brush.verticalGradient(
                        listOf(Color.White.copy(alpha = if (dark) 0.36f else 0.74f),
                            colors.outline.copy(alpha = if (dark) 0.29f else 0.26f)),
                        0f, barHeight,
                    )
                    val gloss = Brush.verticalGradient(
                        listOf(Color.White.copy(alpha = if (dark) 0.16f else 0.68f), Color.Transparent),
                        startY = -8.dp.toPx(), endY = barHeight * 0.52f,
                    )
                    val stroke = Stroke(0.85.dp.toPx())
                    onDrawWithContent {
                        val amount = lift.value.coerceIn(0f, 1f)
                        val drag = ((amount - PressLift) / (1f - PressLift)).coerceIn(0f, 1f)
                        val position = lensPosition()
                        val velocity = (lensSpeed() / MaximumTabVelocity).coerceIn(-1f, 1f)
                        val stretch = abs(velocity)
                        val width = slot * (0.96f + 0.13f * drag)
                        val lift = 11.dp.toPx() * drag + 7.dp.toPx() * stretch
                        val lensHeight = (barHeight - inset * 2) * (0.94f - 0.045f * amount) + lift
                        val tail = 14.dp.toPx() * velocity
                        val leftExtra = tail.coerceAtLeast(0f)
                        val rightExtra = (-tail).coerceAtLeast(0f)
                        val centerX = inset + slot * (position + 0.5f)
                        val centerY = barHeight / 2 - lift * 0.40f
                        val bounds = Rect(
                            (centerX - width / 2 - leftExtra).coerceAtLeast(-edgeAllowance),
                            centerY - lensHeight / 2,
                            (centerX + width / 2 + rightExtra).coerceAtMost(size.width + edgeAllowance),
                            centerY + lensHeight / 2,
                        )
                        val leftRadius = CornerRadius(lensHeight * (0.5f - 0.16f * velocity.coerceAtLeast(0f)))
                        val rightRadius = CornerRadius(lensHeight * (0.5f - 0.16f * (-velocity).coerceAtLeast(0f)))
                        outline.reset()
                        outline.addRoundRect(RoundRect(bounds, leftRadius, rightRadius, rightRadius, leftRadius))
                        drawPath(outline, resting, alpha = 1f - 0.32f * maxOf(drag, stretch))
                        drawPath(outline, gloss, alpha = maxOf(drag * 0.55f, stretch))
                        drawPath(outline, rim, alpha = 0.22f + 0.58f * maxOf(drag, stretch), style = stroke)
                        drawContent()
                    }
                }.graphicsLayer().padding(tabInset).selectableGroup(),
            ) {
                tabItems.forEachIndexed { index, (label, icon) ->
                    val chosen = tab == index
                    val interaction = remember { MutableInteractionSource() }
                    val focused by interaction.collectIsFocusedAsState()
                    val hovered by interaction.collectIsHoveredAsState()
                    val ink = if (index == highlightedTab) colors.primary else colors.onSurfaceVariant
                    val feedback = when {
                        focused -> 0.10f
                        hovered -> 0.05f
                        else -> 0f
                    }
                    Column(
                        Modifier.weight(1f)
                            .background(colors.onSurface.copy(alpha = feedback), CircleShape)
                            .selectable(
                                selected = chosen, role = Role.Tab,
                                interactionSource = interaction, indication = null,
                                onClick = { selectTab(index) },
                            ).heightIn(min = 54.dp)
                                .graphicsLayer {
                                    val drag = ((lift.value - PressLift) / (1f - PressLift)).coerceIn(0f, 1f)
                                    val stretch = (abs(lensSpeed()) / MaximumTabVelocity).coerceAtMost(1f)
                                    val separation = index - lensPosition()
                                    val influence = (1f - abs(separation)).coerceAtLeast(0f) * maxOf(drag, stretch)
                                    val pressScale = if (index == pressedTab) 0.94f else 1f
                                    scaleX = pressScale + 0.09f * influence
                                    scaleY = pressScale + 0.10f * influence
                                    translationX = -2.dp.toPx() * separation * influence
                                }.padding(vertical = 7.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(3.dp, Alignment.CenterVertically),
                    ) {
                        BadgedBox(badge = {
                            if (index == tabItems.lastIndex && unread > 0) {
                                Badge { Text(if (unread > 99) "99+" else "$unread") }
                            }
                        }) {
                            Icon(icon, null, Modifier.size(22.dp), tint = ink)
                        }
                        Text(label, style = MaterialTheme.typography.labelSmall, color = ink, maxLines = 1)
                    }
                }
            }
            // The parent owns touch input. Each tab retains keyboard and accessibility selection.
        }
    }
}
