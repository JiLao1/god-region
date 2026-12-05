package app.godregion.mobile.ui.components

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import coil3.compose.AsyncImage

/** A card with the spec's 16dp radius, background grouping and thin border. */
@Composable
fun AppCard(
    modifier: Modifier = Modifier,
    content: @Composable () -> Unit,
) {
    Surface(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(24.dp),
        color = MaterialTheme.colorScheme.surface,
        shadowElevation = 1.dp,
        border = androidx.compose.foundation.BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
        content = { Box(Modifier.padding(Spacing.card)) { content() } },
    )
}

/** A small tag, used for areas, prices and status badges. */
@Composable
fun Tag(
    text: String,
    container: Color = MaterialTheme.colorScheme.surfaceVariant,
    contentColor: Color = MaterialTheme.colorScheme.onSurfaceVariant,
) {
    Surface(
        shape = RoundedCornerShape(8.dp),
        color = container,
    ) {
        Text(
            text = text,
            style = MaterialTheme.typography.labelSmall,
            color = contentColor,
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
        )
    }
}

/**
 * A member avatar.
 *
 * Draws the member's uploaded picture when they have one and the derived
 * initial otherwise. The colour is derived from the user id so it is stable
 * across screens, and both forms are decoration: the name or initial carries
 * the actual meaning.
 */
@Composable
fun MemberAvatar(
    name: String,
    seed: String,
    size: Dp = 40.dp,
    ringed: Boolean = false,
    /** Media id of the member's picture, empty for the drawn initial. */
    avatarMediaId: String = "",
    /**
     * Spoken label, for the places where the avatar is the only thing naming
     * the member.
     *
     * Left null the avatar is decoration and stays out of the accessibility
     * tree: it draws a single initial, which a screen reader would otherwise
     * announce as a stray character ("房") right before the name it abbreviates.
     * Where a name or a status is already written beside it — the member row, a
     * message bubble — saying it twice is noise, so silence is the default. The
     * chat header has no names at all, and the settings button says nothing
     * about what it opens, so those two pass a label.
     */
    contentDescription: String? = null,
) {
    val palette = AppTheme.colors.memberPalette
    val colour = palette[(seed.hashCode() and Int.MAX_VALUE) % palette.size]
    val initial = name.trim().take(1).ifEmpty { "?" }
    val semantics = Modifier.clearAndSetSemantics {
        if (contentDescription != null) this.contentDescription = contentDescription
    }
    Box(
        modifier = Modifier
            .size(size)
            .clip(CircleShape)
            .background(colour.copy(alpha = 0.18f))
            .then(if (ringed) Modifier.border(2.dp, colour, CircleShape) else Modifier)
            .then(semantics),
        contentAlignment = Alignment.Center,
    ) {
        Text(
            text = initial,
            style = if (size >= 40.dp) MaterialTheme.typography.titleMedium else MaterialTheme.typography.labelLarge,
            color = MaterialTheme.colorScheme.onSurface,
        )
        if (avatarMediaId.isNotBlank()) {
            // Drawn over the initial rather than instead of it: until the bytes
            // arrive — and if the request ever fails — the initial is what
            // shows, so the row never has a hole in it.
            val container = remember { AppGraph.require() }
            AsyncImage(
                model = container.api.mediaUrl(avatarMediaId),
                contentDescription = null,
                contentScale = ContentScale.Crop,
                modifier = Modifier.matchParentSize(),
            )
        }
    }
}

/** Empty state with a reason and a next step, never a bare "no data". */
@Composable
fun EmptyState(
    title: String,
    detail: String = "",
    actionLabel: String? = null,
    onAction: (() -> Unit)? = null,
) {
    Column(
        modifier = Modifier.fillMaxWidth().padding(Spacing.xl),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Spacing.sm),
    ) {
        Text(title, style = MaterialTheme.typography.titleMedium, textAlign = TextAlign.Center)
        if (detail.isNotEmpty()) {
            Text(
                detail,
                style = MaterialTheme.typography.bodyMedium,
                color = AppTheme.colors.secondaryText,
                textAlign = TextAlign.Center,
            )
        }
        if (actionLabel != null && onAction != null) {
            TextButton(onClick = onAction) { Text(actionLabel) }
        }
    }
}

/** Inline error, kept next to the field it belongs to rather than as a toast. */
@Composable
fun InlineError(message: String, modifier: Modifier = Modifier) {
    if (message.isEmpty()) return
    Text(
        text = message,
        style = MaterialTheme.typography.bodyMedium,
        color = MaterialTheme.colorScheme.error,
        modifier = modifier.fillMaxWidth(),
    )
}

/** Full-screen loading with a label, used while a screen's first load runs. */
@Composable
fun LoadingState(label: String = "加载中…") {
    Column(
        modifier = Modifier.fillMaxWidth().padding(Spacing.xl),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Spacing.md),
    ) {
        CircularProgressIndicator()
        Text(label, style = MaterialTheme.typography.bodyMedium, color = AppTheme.colors.secondaryText)
    }
}

/** Section heading used above grouped content. */
@Composable
fun SectionTitle(text: String, trailing: @Composable (() -> Unit)? = null) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.SpaceBetween,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(text, style = MaterialTheme.typography.titleLarge)
        trailing?.invoke()
    }
}
