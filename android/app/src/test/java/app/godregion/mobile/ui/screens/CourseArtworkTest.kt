package app.godregion.mobile.ui.screens

import app.godregion.mobile.R
import org.junit.Assert.*
import org.junit.Test

class CourseArtworkTest {
    @Test fun eightCoursesHaveDistinctArtwork() {
        val names = listOf("复变函数与积分变换", "中药鉴赏", "电工学电子技术", "机械制图", "机械原理", "工程实践", "理论力学", "概率论与数理统计")
        val images = names.map(::courseArtwork)
        assertEquals(8, images.toSet().size)
        assertFalse(images.contains(R.drawable.glass_books))
    }
    @Test fun unknownAndAbsentCoursesKeepBooks() {
        listOf(null, "", "高等数学", "机械制图专题").forEach {
            assertEquals(R.drawable.glass_books, courseArtwork(it))
        }
    }
    @Test fun whitespaceAndElectronicsParenthesesAreAccepted() {
        assertEquals(courseArtwork("复变函数与积分变换"), courseArtwork(" 复变函数 与积分变换　"))
        assertEquals(courseArtwork("电工学电子技术"), courseArtwork("电工学（电子技术）"))
    }
}
