package app.godregion.mobile.ui.components

import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import kotlin.math.abs

/** Lightweight glass material: translucent fill + edge light, no live full-screen blur. */
@Composable
fun GlassSurface(modifier: Modifier = Modifier, content: @Composable BoxScope.() -> Unit) {
    val c = MaterialTheme.colorScheme
    Surface(
        modifier = modifier,
        shape = RoundedCornerShape(28.dp),
        color = c.surface,
        border = BorderStroke(1.dp, c.outlineVariant.copy(alpha = 0.7f)),
        shadowElevation = 2.dp,
    ) {
        Box(Modifier.background(Brush.linearGradient(listOf(
            c.primaryContainer.copy(alpha = 0.34f),
            c.surface.copy(alpha = 0.15f),
            c.primaryContainer.copy(alpha = 0.23f),
        ))), content = content)
    }
}

/** Segments keep native selected semantics and do not change the feature set. */
@Composable
fun GlassSegments(
    labels: List<String>,
    selectedIndex: Int,
    onSelect: (Int) -> Unit,
    modifier: Modifier = Modifier,
    columns: Int = labels.size.coerceAtLeast(1),
) {
    val colors = MaterialTheme.colorScheme
    val selection by animateFloatAsState(
        selectedIndex.toFloat(),
        animationSpec = tween(PageMotionMillis, easing = LinearOutSlowInEasing),
        label = "segment selection",
    )
    Column(
        modifier.fillMaxWidth().selectableGroup().clip(RoundedCornerShape(18.dp))
            .background(colors.surfaceVariant.copy(alpha = 0.75f)).padding(4.dp),
    ) {
        labels.chunked(columns).forEachIndexed { rowIndex, labelsInRow ->
            val firstIndex = rowIndex * columns
            Row(Modifier.fillMaxWidth().drawWithCache {
                val slotWidth = size.width / labelsInRow.size
                val radius = CornerRadius(14.dp.toPx())
                onDrawBehind {
                    val relative = selection - firstIndex
                    val clamped = relative.coerceIn(0f, labelsInRow.lastIndex.toFloat())
                    val visibility = (1f - abs(relative - clamped)).coerceIn(0f, 1f)
                    drawRoundRect(
                        colors.surface,
                        topLeft = Offset(clamped * slotWidth, 0f),
                        size = Size(slotWidth, size.height),
                        cornerRadius = radius,
                        alpha = visibility,
                    )
                }
            }) {
                labelsInRow.forEachIndexed { columnIndex, label ->
                    val index = firstIndex + columnIndex
                    val chosen = selectedIndex == index
                    Box(
                        Modifier.weight(1f).clip(RoundedCornerShape(14.dp))
                            .semantics { selected = chosen }
                            .clickable(role = Role.Tab) { onSelect(index) }
                            .heightIn(min = 48.dp).padding(horizontal = 4.dp, vertical = 10.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(label, style = MaterialTheme.typography.labelLarge, textAlign = TextAlign.Center,
                            color = if (chosen) colors.primary else colors.onSurfaceVariant)
                    }
                }
            }
        }
    }
}
