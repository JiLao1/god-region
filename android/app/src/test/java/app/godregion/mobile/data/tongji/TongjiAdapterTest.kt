package app.godregion.mobile.data.tongji

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/**
 * Tests for the timetable adapter, run on the JVM.
 *
 * The fixture is the sanitized capture from the real page, which is what makes
 * these tests meaningful: the week-set shapes and duplicate-slot records below
 * were all observed on the actual teaching system.
 */
class TongjiAdapterTest {

    private fun fixtureJson(): String =
        javaClass.classLoader!!.getResourceAsStream("tongji-timetable.sample.json")!!
            .bufferedReader().use { it.readText() }

    private fun fixtureLessons(): List<TongjiLesson> =
        TongjiAdapter.decodeLessons(fixtureJson())

    // --- decoding ---

    @Test
    fun `decodes every lesson from the real fixture`() {
        val lessons = fixtureLessons()
        assertEquals("fixture should hold 20 records", 20, lessons.size)
        // Spot-check that the fields the app displays actually arrive.
        val first = lessons.first()
        assertTrue("course name decoded", first.courseName.isNotBlank())
        assertTrue("weeks decoded as integers", first.weeks.isNotEmpty())
        assertTrue("weekday decoded", first.dayOfWeek in 1..7)
        assertTrue("room decoded", first.roomName.isNotBlank())
        assertTrue("teaching class code decoded", first.newClassCode.isNotBlank())
    }

    // --- converting ---

    @Test
    fun `converts the fixture into courses without losing any meeting`() {
        val lessons = fixtureLessons()
        val draft = TongjiAdapter.convert(lessons)

        assertEquals("TONGJI_WEBVIEW", draft.sourceKind)
        assertEquals(TongjiAdapter.ADAPTER_VERSION, draft.adapterVersion)
        assertTrue("courses produced", draft.courses.isNotEmpty())

        val meetings = draft.courses.sumOf { it.meetings.size }
        assertEquals("every lesson must survive as a meeting", lessons.size, meetings)

        draft.courses.forEach { c ->
            assertTrue("course has a title", c.title.isNotBlank())
            assertTrue("course has a logical key", c.logicalKey.isNotBlank())
            assertTrue("course keeps its teaching-class code", c.sectionCode.isNotBlank())
            assertTrue("course has meetings", c.meetings.isNotEmpty())
        }
    }

    @Test
    fun `groups records of the same teaching class into one course`() {
        val draft = TongjiAdapter.convert(fixtureLessons())
        // The fixture holds 20 records covering 13 teaching classes.
        assertEquals("expected 13 teaching classes", 13, draft.courses.size)
    }

    /**
     * The finding that drove this adapter's design: the live page publishes the
     * same course in the same weekday and period twice with different week sets.
     * Merging them by slot would silently drop weeks.
     */
    @Test
    fun `keeps same-slot meetings that differ only by week set`() {
        val draft = TongjiAdapter.convert(fixtureLessons())

        var found = false
        draft.courses.forEach { c ->
            val bySlot = c.meetings.groupBy { Triple(it.weekday, it.startPeriod, it.endPeriod) }
            bySlot.forEach { (slot, meetings) ->
                if (meetings.size > 1) {
                    found = true
                    val rawSets = meetings.map { it.weeksRaw }.toSet()
                    assertEquals(
                        "same-slot meetings at $slot must have distinct week sets",
                        meetings.size, rawSets.size,
                    )
                }
            }
        }
        assertTrue("fixture should contain a course with two same-slot meetings", found)
    }

    @Test
    fun `keeps each meeting's own week set`() {
        val draft = TongjiAdapter.convert(fixtureLessons())

        var oddWeeks = 0
        var evenWeeks = 0
        draft.courses.forEach { c ->
            c.meetings.forEach { m ->
                when (m.weeksRaw) {
                    "[1, 3, 5, 7, 9, 11, 13, 15]" -> {
                        oddWeeks++
                        assertEquals("odd-week set expanded wrongly", 8, m.weeks.size)
                        assertEquals(1, m.weeks.first())
                        assertEquals(15, m.weeks.last())
                    }
                    "[2, 4, 6, 8, 10, 12, 14]" -> {
                        evenWeeks++
                        assertEquals("even-week set expanded wrongly", 7, m.weeks.size)
                    }
                }
            }
        }
        assertTrue("fixture has an odd-week meeting", oddWeeks > 0)
        assertTrue("fixture has an even-week meeting", evenWeeks > 0)
    }

    @Test
    fun `normalises weeks by sorting and de-duplicating`() {
        assertEquals(listOf(1, 3, 5), TongjiAdapter.normaliseWeeks(listOf(5, 3, 3, 1)))
        assertEquals(listOf(1), TongjiAdapter.normaliseWeeks(listOf(1, 1, 1)))
        // Non-positive values are dropped rather than stored.
        assertEquals(listOf(2, 4), TongjiAdapter.normaliseWeeks(listOf(0, -1, 4, 2)))
        assertTrue(TongjiAdapter.normaliseWeeks(emptyList()).isEmpty())
    }

    @Test
    fun `orders meetings deterministically`() {
        val draft = TongjiAdapter.convert(fixtureLessons())
        draft.courses.forEach { c ->
            val sorted = c.meetings.sortedWith(
                compareBy({ it.weekday }, { it.startPeriod }, { it.weeksRaw }),
            )
            assertEquals("meeting order should be stable", sorted, c.meetings)
        }
    }

    // --- refusing bad input ---

    @Test
    fun `empty input never yields an empty draft`() {
        try {
            TongjiAdapter.convert(emptyList())
            fail("an empty import was accepted")
        } catch (expected: NoRecordsException) {
            // A failed parse must never look like a successful empty import,
            // which would overwrite the user's real timetable.
        }
    }

    @Test
    fun `malformed records become issues rather than silent drops`() {
        val draft = TongjiAdapter.convert(
            listOf(
                TongjiLesson(
                    dayOfWeek = 1, timeStart = 1, timeEnd = 2, weeks = listOf(1),
                    courseName = "正常课程", newCourseCode = "A1", newClassCode = "A101",
                ),
                TongjiLesson(
                    dayOfWeek = 9, timeStart = 1, timeEnd = 2, weeks = listOf(1),
                    courseName = "坏星期", newCourseCode = "B1", newClassCode = "B101",
                ),
                TongjiLesson(
                    dayOfWeek = 2, timeStart = 5, timeEnd = 3, weeks = listOf(1),
                    courseName = "坏节次", newCourseCode = "B2", newClassCode = "B102",
                ),
            ),
        )
        assertEquals("only the valid course is kept", 1, draft.courses.size)
        assertEquals("both bad records are reported", 2, draft.issues.size)
        draft.issues.forEach { assertTrue("issue names its field", it.field.isNotBlank()) }
    }

    @Test
    fun `a record with unusable weeks is kept and flagged`() {
        val draft = TongjiAdapter.convert(
            listOf(
                TongjiLesson(
                    dayOfWeek = 3, timeStart = 1, timeEnd = 2, weeks = emptyList(),
                    courseName = "缺周次", newCourseCode = "C1", newClassCode = "C101",
                ),
            ),
        )
        // Dropping it would hide a course the student is actually enrolled in.
        assertEquals(1, draft.courses.size)
        assertTrue("missing weeks flagged", draft.issues.any { it.field == "weeks" })
        assertTrue("meeting kept with an empty week set",
            draft.courses.first().meetings.first().weeks.isEmpty())
    }

    @Test
    fun `falls back to internal codes when display codes are absent`() {
        val draft = TongjiAdapter.convert(
            listOf(
                TongjiLesson(
                    dayOfWeek = 1, timeStart = 1, timeEnd = 1, weeks = listOf(1),
                    courseName = "无展示码", courseCode = "041060", classCode = "04106002",
                ),
            ),
        )
        val c = draft.courses.single()
        assertEquals("041060", c.courseCode)
        assertEquals("04106002", c.sectionCode)
    }

    @Test
    fun `falls back to the title when no code exists at all`() {
        val draft = TongjiAdapter.convert(
            listOf(
                TongjiLesson(
                    dayOfWeek = 1, timeStart = 1, timeEnd = 1, weeks = listOf(1),
                    courseName = "只有名字",
                ),
            ),
        )
        assertEquals("只有名字", draft.courses.single().logicalKey)
    }

    // --- page fingerprint ---

    @Test
    fun `fingerprint accepts the verified page`() {
        TongjiAdapter.checkFingerprint(
            PageFingerprint(
                url = "https://1.tongji.edu.cn/GraduateStudentTimeTable",
                title = "同济大学-教学管理信息系统",
                lessonCount = 20,
            ),
        )
    }

    @Test
    fun `fingerprint rejects a foreign host`() {
        try {
            TongjiAdapter.checkFingerprint(
                PageFingerprint(
                    url = "https://evil.example.com/GraduateStudentTimeTable",
                    title = "x", lessonCount = 5,
                ),
            )
            fail("a foreign host was accepted")
        } catch (expected: PageUnrecognisedException) {
        }
    }

    @Test
    fun `fingerprint rejects the wrong path`() {
        try {
            TongjiAdapter.checkFingerprint(
                PageFingerprint(url = "https://1.tongji.edu.cn/SomeOtherPage", title = "x", lessonCount = 5),
            )
            fail("a non-timetable path was accepted")
        } catch (expected: PageUnrecognisedException) {
        }
    }

    @Test
    fun `fingerprint rejects a page with no records`() {
        try {
            TongjiAdapter.checkFingerprint(
                PageFingerprint(
                    url = "https://1.tongji.edu.cn/GraduateStudentTimeTable",
                    title = "x", lessonCount = 0,
                ),
            )
            fail("a page with no records was accepted")
        } catch (expected: NoRecordsException) {
        }
    }

    // --- decoding robustness ---

    @Test
    fun `decoding tolerates missing and unknown fields`() {
        // A server-side page change that adds a field must not break the client.
        val json = """
            {"lessons":[{"courseName":"测试","dayOfWeek":2,"timeStart":3,"timeEnd":4,
            "weeks":[1,2],"brandNewField":"ignored"}],"extraTopLevel":true}
        """.trimIndent()
        val lessons = TongjiAdapter.decodeLessons(json)
        assertEquals(1, lessons.size)
        assertEquals("测试", lessons.first().courseName)
        assertEquals(listOf(1, 2), lessons.first().weeks)
        // Absent fields fall back to safe defaults rather than throwing.
        assertEquals("", lessons.first().teacherName)
        assertEquals(0, lessons.first().teachingClassId)
    }

    @Test
    fun `decoding an empty lesson array yields no lessons`() {
        assertTrue(TongjiAdapter.decodeLessons("""{"lessons":[]}""").isEmpty())
    }

    @Test
    fun `decoding ignores non-object entries`() {
        val lessons = TongjiAdapter.decodeLessons("""{"lessons":[1,"x",{"courseName":"有效"}]}""")
        assertEquals(1, lessons.size)
        assertEquals("有效", lessons.first().courseName)
    }
}
