package app.godregion.mobile.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

// Clear Glass: user-selected redesign, 2026-09-17. Complete surface tokens
// prevent Material defaults leaking purple/orange into the blue palette.
private val Green = Color(0xFF0866E8)
private val GreenContainer = Color(0xFFE8F0FF)
private val GreenDark = Color(0xFF8DBAFF)
private val GreenContainerDark = Color(0xFF203455)

private val LightScheme = lightColorScheme(
    primary = Green,
    onPrimary = Color.White,
    primaryContainer = GreenContainer,
    onPrimaryContainer = Color(0xFF111C30),
    secondary = Green,
    onSecondary = Color.White,
    secondaryContainer = GreenContainer,
    onSecondaryContainer = Color(0xFF111C30),
    background = Color(0xFFF7F9FF),
    onBackground = Color(0xFF111C30),
    surface = Color.White,
    onSurface = Color(0xFF111C30),
    surfaceVariant = Color(0xFFEDF2FA),
    onSurfaceVariant = Color(0xFF59677E),
    outline = Color(0xFFDCE5F1),
    outlineVariant = Color(0xFFE6EDF7),
    surfaceTint = Color.Transparent,
    surfaceContainer = Color(0xFFF1F5FC),
    surfaceContainerLow = Color(0xFFF8FAFF),
    surfaceContainerHigh = Color(0xFFEAF0FA),
    error = Color(0xFFB3261E),
    onError = Color.White,
)

private val DarkScheme = darkColorScheme(
    primary = GreenDark,
    onPrimary = Color(0xFF08204B),
    primaryContainer = GreenContainerDark,
    onPrimaryContainer = Color(0xFFECF2FF),
    secondary = GreenDark,
    onSecondary = Color(0xFF3C2A1B),
    secondaryContainer = GreenContainerDark,
    onSecondaryContainer = Color(0xFFECF2FF),
    background = Color(0xFF101725),
    onBackground = Color(0xFFECF2FF),
    surface = Color(0xFF1A2538),
    onSurface = Color(0xFFECF2FF),
    surfaceVariant = Color(0xFF24314A),
    onSurfaceVariant = Color(0xFFB1BFD5),
    outline = Color(0xFF42516A),
    outlineVariant = Color(0xFF2A3950),
    surfaceTint = Color.Transparent,
    surfaceContainer = Color(0xFF202D43),
    surfaceContainerLow = Color(0xFF182337),
    surfaceContainerHigh = Color(0xFF293954),
    error = Color(0xFFFFB4AB),
    onError = Color(0xFF690005),
)

// Additional tokens Material has no slot for.
data class GodRegionColors(
    val secondaryText: Color,
    val memberPalette: List<Color>,
    /**
     * Backgrounds for timetable blocks.
     *
     * Pastels rather than saturated colours because several blocks sit next to
     * each other and must stay readable; a course keeps the same colour it had
     * last time, so the grid is recognisable at a glance. Every entry takes the
     * same [courseInk], chosen for contrast against all of them, so the text
     * never depends on which colour a course happened to draw.
     */
    val coursePalette: List<Color>,
    val courseInk: Color,
    /**
     * Shared free time in the availability grid.
     *
     * One colour for every window, unlike the per-course palette: these blocks
     * all mean the same thing, and colouring them individually would suggest a
     * distinction that is not there. Green because that is what the user asked
     * for and what "free" reads as everywhere else.
     */
    val freeBlock: Color,
    val freeBlockInk: Color,
)

private val LightExtras = GodRegionColors(
    secondaryText = Color(0xFF59677E),
    // Member colours appear only on avatar rings and side bars; content text
    // always uses a high-contrast colour so the meaning never depends on hue.
    memberPalette = listOf(
        Color(0xFF0866E8),
        Color(0xFF458398),
        Color(0xFFAC7656),
        Color(0xFF7064AF),
    ),
    coursePalette = listOf(
        Color(0xFFFBEFC7),
        Color(0xFFE1DEF6),
        Color(0xFFDDF2E4),
        Color(0xFFFADDE7),
        Color(0xFFFBE3D0),
        Color(0xFFDBE8F8),
        Color(0xFFD5EEF0),
        Color(0xFFF6DCF2),
    ),
    courseInk = Color(0xFF263247),
    // A clear green, not the washed pastel of the course palette: this block is
    // the answer the page exists to give.
    freeBlock = Color(0xFFA8E0BC),
    freeBlockInk = Color(0xFF1C4630),
)

private val DarkExtras = GodRegionColors(
    secondaryText = Color(0xFFB1BFD5),
    memberPalette = listOf(
        Color(0xFF8DBAFF),
        Color(0xFF8CC7E8),
        Color(0xFFE0B183),
        Color(0xFFC7AEE8),
    ),
    // Same hues, deepened so light ink stays legible on a dark background.
    coursePalette = listOf(
        Color(0xFF3E3A22),
        Color(0xFF322F45),
        Color(0xFF233A2C),
        Color(0xFF40252F),
        Color(0xFF3E2E1F),
        Color(0xFF24303F),
        Color(0xFF1F3538),
        Color(0xFF3B2437),
    ),
    courseInk = Color(0xFFEAF0FC),
    freeBlock = Color(0xFF2F5C41),
    freeBlockInk = Color(0xFFDDF3E4),
)

val LocalGodRegionColors = staticCompositionLocalOf { LightExtras }

// Type scale from the specification: 24/32 titles, 18/26 sections, 16/24 body,
// 14/20 secondary, 12/16 labels. The system font is used, so no font files are
// bundled and Chinese glyph coverage is whatever the device already has.
private val AppTypography = Typography(
    headlineMedium = TextStyle(fontSize = 30.sp, lineHeight = 38.sp, fontWeight = FontWeight.Bold),
    titleLarge = TextStyle(fontSize = 18.sp, lineHeight = 26.sp, fontWeight = FontWeight.SemiBold),
    titleMedium = TextStyle(fontSize = 16.sp, lineHeight = 24.sp, fontWeight = FontWeight.Medium),
    bodyLarge = TextStyle(fontSize = 16.sp, lineHeight = 24.sp),
    bodyMedium = TextStyle(fontSize = 14.sp, lineHeight = 20.sp),
    labelLarge = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    labelSmall = TextStyle(fontSize = 12.sp, lineHeight = 16.sp),
)

// Spacing follows a 4dp base with the documented page and card values.
object Spacing {
    val page = 20.dp
    val card = 16.dp
    val cardGap = 12.dp
    val sectionGap = 20.dp
    val xs = 4.dp
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
    val xl = 24.dp
}

@Composable
fun GodRegionTheme(
    darkTheme: Boolean = isSystemInDarkTheme(),
    content: @Composable () -> Unit,
) {
    val scheme = if (darkTheme) DarkScheme else LightScheme
    val extras = if (darkTheme) DarkExtras else LightExtras
    CompositionLocalProvider(LocalGodRegionColors provides extras) {
        MaterialTheme(
            colorScheme = scheme,
            typography = AppTypography,
            content = content,
        )
    }
}

/** Convenience accessor for the extra tokens. */
object AppTheme {
    val colors: GodRegionColors
        @Composable get() = LocalGodRegionColors.current
}
