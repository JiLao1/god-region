package app.godregion.mobile.ui.components

import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.slideInHorizontally
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer

internal const val ShortMotionMillis = 120
internal const val PageMotionMillis = 135

internal fun pageEnter(forward: Boolean) =
    slideInHorizontally(tween(PageMotionMillis, easing = LinearOutSlowInEasing)) { width ->
        (if (forward) 1 else -1) * (width / 24)
    }

@Composable
internal fun Modifier.dialogEntrance(): Modifier {
    var ready by remember { mutableStateOf(false) }
    val progress by animateFloatAsState(
        targetValue = if (ready) 1f else 0f,
        animationSpec = tween(ShortMotionMillis, easing = LinearOutSlowInEasing),
        label = "dialog entrance",
    )
    LaunchedEffect(Unit) { ready = true }
    return graphicsLayer {
        scaleX = 0.975f + 0.025f * progress
        scaleY = scaleX
        alpha = 0.90f + 0.10f * progress
    }
}
