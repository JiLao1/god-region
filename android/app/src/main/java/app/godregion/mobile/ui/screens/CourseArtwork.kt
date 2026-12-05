package app.godregion.mobile.ui.screens

import androidx.annotation.DrawableRes
import app.godregion.mobile.R

/** Unknown courses deliberately retain the original books illustration. */
@DrawableRes
internal fun courseArtwork(title: String?): Int {
    val normalized = title.orEmpty().filterNot { it.isWhitespace() || it == '\u3000' }
        .replace('（', '(').replace('）', ')')
    return when (normalized) {
        "复变函数与积分变换" -> R.drawable.course_complex
        "中药鉴赏" -> R.drawable.course_herbs
        "电工学电子技术", "电工学(电子技术)" -> R.drawable.course_electronics
        "机械制图" -> R.drawable.course_drawing
        "机械原理" -> R.drawable.course_mechanisms
        "工程实践" -> R.drawable.course_practice
        "理论力学" -> R.drawable.course_mechanics
        "概率论与数理统计" -> R.drawable.course_statistics
        else -> R.drawable.glass_books
    }
}
