package app.godregion.mobile.ui.components

import android.app.ActivityManager
import android.graphics.RenderEffect as PlatformRenderEffect
import android.graphics.RuntimeShader
import android.os.Build
import androidx.annotation.RequiresApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.geometry.isSpecified
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.RenderEffect
import androidx.compose.ui.graphics.asComposeRenderEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipPath
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import kotlin.math.roundToInt

internal class LiquidBackdrop(val layer: GraphicsLayer) {
    var origin by mutableStateOf(Offset.Unspecified)
}

@Composable
internal fun rememberLiquidBackdrop(): LiquidBackdrop? {
    val context = LocalContext.current
    val refractionAvailable = remember(context) {
        Build.VERSION.SDK_INT >= 33 &&
            context.getSystemService(ActivityManager::class.java)?.isLowRamDevice != true
    }
    if (!refractionAvailable) return null
    val layer = rememberGraphicsLayer()
    return remember(layer) { LiquidBackdrop(layer) }
}

/** The glass surfaces are siblings of this layer so it never samples itself. */
internal fun Modifier.liquidBackdrop(backdrop: LiquidBackdrop?): Modifier {
    if (backdrop == null) return this
    return onGloballyPositioned { backdrop.origin = it.positionInRoot() }
        // The sibling lens can move without invalidating the page display list.
        .graphicsLayer()
        .drawWithContent {
            backdrop.layer.record { this@drawWithContent.drawContent() }
            drawLayer(backdrop.layer)
        }
}

@Composable
internal fun GlassNavigationBackground(backdrop: LiquidBackdrop?, modifier: Modifier = Modifier) {
    val colors = MaterialTheme.colorScheme
    val dark = colors.surface.luminance() < 0.5f
    val sample = if (backdrop != null) rememberGraphicsLayer() else null
    var position by remember { mutableStateOf(Offset.Unspecified) }

    Box(
        modifier.onGloballyPositioned { position = it.positionInRoot() }
            .graphicsLayer()
            .drawWithCache {
                // Only this fixed strip receives a render effect. Its display list is independent
                // of selection animations, and the parent page remains a shared drawing source.
                val resolution = 0.62f
                val texture = IntSize(
                    (size.width * resolution).roundToInt().coerceAtLeast(1),
                    (size.height * resolution).roundToInt().coerceAtLeast(1),
                )
                val refraction = if (Build.VERSION.SDK_INT >= 33 && sample != null &&
                    size.width > 1f && size.height > 1f
                ) {
                    sample.apply {
                        renderEffect = glassEdgeEffect(texture, 13.dp.toPx() * resolution, 7.dp.toPx() * resolution)
                    }
                } else null
                val radius = CornerRadius(minOf(size.width, size.height) / 2f)
                val capsule = Path().apply {
                    addRoundRect(RoundRect(0f, 0f, size.width, size.height, radius))
                }
                val fill = Brush.verticalGradient(
                    listOf(
                        colors.surface.copy(alpha = 0.66f),
                        colors.surface.copy(alpha = if (dark) 0.55f else 0.49f),
                        colors.surfaceVariant.copy(alpha = if (dark) 0.72f else 0.60f),
                    ),
                )
                val rim = Brush.verticalGradient(
                    listOf(Color.White.copy(alpha = if (dark) 0.27f else 0.71f),
                        colors.outline.copy(alpha = if (dark) 0.30f else 0.34f)),
                )
                val rimStroke = Stroke(0.75.dp.toPx())
                val shadowStroke = Stroke(2.dp.toPx())
                val shadowOffset = Offset(0f, 1.5.dp.toPx())
                onDrawBehind {
                    drawRoundRect(Color.Black.copy(alpha = if (dark) 0.16f else 0.08f),
                        topLeft = shadowOffset, size = size, cornerRadius = radius, style = shadowStroke)
                    if (refraction != null && backdrop != null && backdrop.origin.isSpecified &&
                        position.isSpecified && backdrop.layer.size.width > 0
                    ) {
                        val offset = backdrop.origin - position
                        val scaleX = texture.width / size.width
                        val scaleY = texture.height / size.height
                        refraction.record(size = texture) {
                            scale(scaleX, scaleY, pivot = Offset.Zero) {
                                translate(offset.x, offset.y) { drawLayer(backdrop.layer) }
                            }
                        }
                        clipPath(capsule) {
                            scale(1f / scaleX, 1f / scaleY, pivot = Offset.Zero) { drawLayer(refraction) }
                        }
                    }
                    drawRoundRect(fill, cornerRadius = radius)
                    drawRoundRect(rim, cornerRadius = radius, style = rimStroke)
                }
            },
    )
}

@Composable
internal fun LiquidGlassSurface(
    radius: Dp,
    modifier: Modifier = Modifier,
    elevation: Dp = 6.dp,
    content: @Composable BoxScope.() -> Unit,
) {
    val colors = MaterialTheme.colorScheme
    val dark = colors.surface.luminance() < 0.5f
    val shape = RoundedCornerShape(radius)
    val finish = Brush.verticalGradient(listOf(colors.surface.copy(alpha = 0.98f), colors.surfaceVariant.copy(alpha = 0.94f)))
    val rim = Brush.linearGradient(listOf(
        Color.White.copy(alpha = if (dark) 0.36f else 0.99f),
        colors.outline.copy(alpha = if (dark) 0.24f else 0.63f),
        colors.outline.copy(alpha = 0.76f),
    ))
    Surface(
        modifier = modifier,
        shape = shape,
        color = Color.Transparent,
        contentColor = colors.onSurface,
        shadowElevation = elevation,
    ) {
        Box {
            Box(Modifier.matchParentSize().background(finish).border(1.dp, rim, shape))
            content()
        }
    }
}

@RequiresApi(33)
private fun glassEdgeEffect(size: IntSize, bevel: Float, depth: Float): RenderEffect {
    val shader = RuntimeShader(GlassEdgeShader)
    shader.setFloatUniform("extent", size.width.toFloat(), size.height.toFloat())
    shader.setFloatUniform("bevel", bevel)
    shader.setFloatUniform("depth", depth)
    return PlatformRenderEffect.createRuntimeShaderEffect(shader, "scene").asComposeRenderEffect()
}

// A capsule bends the page samples only along the bevel. Its output is
// transparent outside the curved outline, even on a rectangular GPU layer.
private const val GlassEdgeShader = """
    uniform shader scene;
    uniform float2 extent;
    uniform float bevel;
    uniform float depth;

    half4 main(float2 pixel) {
        float2 halfSize = extent * 0.5;
        float radius = min(halfSize.x, halfSize.y);
        float2 center = pixel - halfSize;
        float2 edge = abs(center) - (halfSize - radius);
        float2 arc = max(edge, 0.0);
        float lengthArc = length(arc);
        float distance = lengthArc + min(max(edge.x, edge.y), 0.0) - radius;
        float2 axis = edge.x > edge.y ? float2(1, 0) : float2(0, 1);
        float2 normal = sign(center) * (lengthArc > 0.001 ? arc / lengthArc : axis);
        float bend = 1.0 - smoothstep(0.0, bevel, abs(distance));
        float2 samplePoint = pixel - normal * depth * bend * bend;
        float coverage = 1.0 - smoothstep(-0.65, 0.35, distance);
        return scene.eval(clamp(samplePoint, float2(0.5), extent - 0.5)) * half(coverage);
    }
"""
