package app.godregion.mobile.ui.schedule

import app.godregion.mobile.data.model.Period
import app.godregion.mobile.data.model.StoredCourse
import app.godregion.mobile.data.model.Slot
import app.godregion.mobile.data.model.StoredMeeting
import app.godregion.mobile.data.model.Term
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Tests for the timetable grid's placement rules.
 *
 * These decide what the user actually sees: which courses share a cell, which
 * sit side by side, and how tall each row is. A mistake here is not a crash but
 * a timetable that quietly misrepresents the week, so the rules are tested
 * directly rather than only through the rendered screen.
 */
class WeekGridTest {

    private fun course(
        id: String,
        title: String = "课程",
        meetings: List<StoredMeeting>,
    ) = StoredCourse(id = id, title = title, teacher = "老师", meetings = meetings)

    private fun meeting(
        weekday: Int,
        startPeriod: Int,
        endPeriod: Int,
        weeks: List<Int> = listOf(1, 2, 3),
        location: String = "广楼G205",
        startMinute: Int = startPeriod * 55,
        endMinute: Int = endPeriod * 55 + 45,
    ) = StoredMeeting(
        id = "$weekday-$startPeriod-$endPeriod-${weeks.joinToString()}",
        weekday = weekday,
        startPeriod = startPeriod,
        endPeriod = endPeriod,
        startMinute = startMinute,
        endMinute = endMinute,
        weeks = weeks,
        location = location,
    )

    private fun term(weekCount: Int = 16, startMonday: String = "2026-09-14") =
        Term(id = "t1", label = "2026-2027学年第1学期", startMonday = startMonday, weekCount = weekCount)

    // --- merging ---

    /**
     * The school publishes a course twice when it runs on different week sets.
     * Drawn separately they look like a clash; they are one course.
     */
    @Test
    fun `meetings of the same slot on different weeks merge into one block`() {
        val c = course(
            "c1",
            meetings = listOf(
                meeting(3, 3, 4, weeks = listOf(1, 2, 3, 4, 5, 6, 7, 8)),
                meeting(3, 3, 4, weeks = listOf(9, 10, 11, 12, 13, 14, 15, 16)),
            ),
        )
        val merged = mergeSlots(listOf(c))
        assertEquals(1, merged.size)
        assertEquals((1..16).toList(), merged[0].weeks)
    }

    @Test
    fun `meetings in different slots stay separate`() {
        val c = course(
            "c1",
            meetings = listOf(meeting(1, 1, 2), meeting(3, 5, 6)),
        )
        assertEquals(2, mergeSlots(listOf(c)).size)
    }

    @Test
    fun `a different room in the same period is a different block`() {
        // Same course, same time, different rooms: two real blocks, not one.
        val c = course(
            "c1",
            meetings = listOf(
                meeting(2, 3, 4, location = "博楼B304"),
                meeting(2, 3, 4, location = "安楼A106"),
            ),
        )
        assertEquals(2, mergeSlots(listOf(c)).size)
    }

    @Test
    fun `different courses in the same slot never merge`() {
        val a = course("a", "甲", listOf(meeting(1, 1, 2)))
        val b = course("b", "乙", listOf(meeting(1, 1, 2)))
        assertEquals(2, mergeSlots(listOf(a, b)).size)
    }

    // --- overlap placement ---

    @Test
    fun `overlapping courses get different lanes`() {
        val a = course("a", "甲", listOf(meeting(1, 1, 2)))
        val b = course("b", "乙", listOf(meeting(1, 2, 3)))
        val blocks = assignLanes(mergeSlots(listOf(a, b)), week = 1)
        assertEquals(2, blocks.size)
        // Period 2 is shared, so the two must not share a lane.
        assertTrue("lanes must differ", blocks[0].lane != blocks[1].lane)
        assertTrue("both must know they overlap", blocks.all { it.laneCount == 2 })
    }

    @Test
    fun `non-overlapping courses share one lane and full width`() {
        val a = course("a", "甲", listOf(meeting(1, 1, 2)))
        val b = course("b", "乙", listOf(meeting(1, 3, 4)))
        val blocks = assignLanes(mergeSlots(listOf(a, b)), week = 1)
        assertEquals(listOf(0, 0), blocks.map { it.lane })
        // Each is alone in its span, so each uses the whole column.
        assertTrue(blocks.all { it.laneCount == 1 })
    }

    @Test
    fun `a three-way clash is spread across three lanes`() {
        val cs = listOf(
            course("a", "甲", listOf(meeting(2, 1, 4))),
            course("b", "乙", listOf(meeting(2, 2, 3))),
            course("c", "丙", listOf(meeting(2, 3, 5))),
        )
        val blocks = assignLanes(mergeSlots(cs), week = 1)
        assertEquals(3, blocks.map { it.lane }.distinct().size)
        assertTrue(blocks.all { it.laneCount == 3 })
    }

    @Test
    fun `a course alone in a busy day still uses the full width`() {
        // Two clashing courses in the morning must not shrink an afternoon one.
        val cs = listOf(
            course("a", "甲", listOf(meeting(1, 1, 2))),
            course("b", "乙", listOf(meeting(1, 1, 2))),
            course("c", "丙", listOf(meeting(1, 7, 8))),
        )
        val blocks = assignLanes(mergeSlots(cs), week = 1)
        val afternoon = blocks.first { it.course.title == "丙" }
        assertEquals(1, afternoon.laneCount)
        assertEquals(0, afternoon.lane)
    }

    /**
     * Lanes are per weekday. Counting clashes across the whole week narrowed
     * every block to a sliver, wrapping its text to one character per line —
     * which is how the bug was spotted on the device.
     */
    @Test
    fun `courses on different days are never treated as clashing`() {
        val cs = listOf(
            course("a", "甲", listOf(meeting(1, 1, 2))), // Monday
            course("b", "乙", listOf(meeting(2, 1, 2))), // Tuesday
            course("c", "丙", listOf(meeting(3, 1, 2))), // Wednesday
            course("d", "丁", listOf(meeting(4, 1, 2))), // Thursday
        )
        val blocks = assignLanes(mergeSlots(cs), week = 1)
        assertEquals(4, blocks.size)
        // Every one of them is alone on its own day, so all take full width.
        assertTrue(
            "expected every block to be full width, got ${blocks.map { it.laneCount }}",
            blocks.all { it.laneCount == 1 },
        )
        assertTrue("every block should sit in lane 0", blocks.all { it.lane == 0 })
    }

    @Test
    fun `a clash on one day does not affect another day`() {
        // Two overlapping on Monday, one alone on Tuesday: only Monday splits.
        val cs = listOf(
            course("a", "甲", listOf(meeting(1, 1, 4))),
            course("b", "乙", listOf(meeting(1, 2, 3))),
            course("c", "丙", listOf(meeting(2, 1, 2))),
        )
        val blocks = assignLanes(mergeSlots(cs), week = 1)
        val tuesday = blocks.single { it.weekday == 2 }
        assertEquals(1, tuesday.laneCount)
        assertTrue(
            "Monday blocks must split",
            blocks.filter { it.weekday == 1 }.all { it.laneCount == 2 },
        )
    }

    /**
     * A course taught on the other parity week is shown dimmed, but must not
     * halve the column of the course that actually runs this week. This was
     * visible on device: Wednesday 7-8 had 复变函数 (odd weeks) squeezed beside
     * the dimmed 机械制图 (even weeks).
     */
    @Test
    fun `a course from another week never narrows one that is running`() {
        val cs = listOf(
            course("a", "复变函数", listOf(meeting(3, 7, 8, weeks = listOf(1, 3, 5, 7)))),
            course("b", "机械制图", listOf(meeting(3, 7, 8, weeks = listOf(2, 4, 6, 8)))),
        )
        val blocks = assignLanes(mergeSlots(cs), week = 1)
        val running = blocks.single { it.course.title == "复变函数" }
        val other = blocks.single { it.course.title == "机械制图" }
        assertEquals(1, running.laneCount)
        assertEquals(0, running.lane)
        assertEquals(true, running.inWeek)
        // The other-week course is still drawn, just not competing for width.
        assertEquals(false, other.inWeek)
        assertEquals(1, other.laneCount)
    }

    @Test
    fun `two courses in the same week still split the column`() {
        // The rule above must not suppress genuine clashes.
        val cs = listOf(
            course("a", "甲", listOf(meeting(3, 7, 8, weeks = listOf(1, 3)))),
            course("b", "乙", listOf(meeting(3, 7, 8, weeks = listOf(1, 3)))),
        )
        val blocks = assignLanes(mergeSlots(cs), week = 1)
        assertTrue(blocks.all { it.laneCount == 2 })
        assertEquals(2, blocks.map { it.lane }.distinct().size)
    }

    // --- week filtering ---

    @Test
    fun `blocks outside the displayed week are marked, not dropped`() {
        // They are still drawn (greyed) so the week reads as the school's own
        // app shows it, rather than the column looking empty.
        val c = course("c1", meetings = listOf(meeting(4, 1, 2, weeks = listOf(3, 4))))
        val blocks = assignLanes(mergeSlots(listOf(c)), week = 1)
        assertEquals(false, blocks[0].inWeek)
        val shown = assignLanes(mergeSlots(listOf(c)), week = 3)
        assertEquals(true, shown[0].inWeek)
    }

    @Test
    fun `a meeting with no week set is treated as always present`() {
        // Empty weeks means the source did not say; hiding it would silently
        // remove a course from every week.
        val c = course("c1", meetings = listOf(meeting(5, 1, 2, weeks = emptyList())))
        val blocks = assignLanes(mergeSlots(listOf(c)), week = 7)
        assertEquals(true, blocks[0].inWeek)
    }

    // --- rows ---

    @Test
    fun `rows follow the bell schedule when one is configured`() {
        val periods = listOf(
            Period(index = 1, startMinute = 480, endMinute = 525), // 45 min
            Period(index = 2, startMinute = 530, endMinute = 575),
        )
        val rows = buildRows(periods, emptyList())
        assertEquals(listOf(1, 2), rows.map { it.period })
        assertEquals("08:00", app.godregion.mobile.ui.components.Fmt.minutes(rows[0].startMinute))
        assertEquals(rows[0].heightDp, rows[1].heightDp, 0.01f)
    }

    @Test
    fun `rows fall back to the periods the timetable uses`() {
        // With no bell schedule the grid still has to be drawable.
        val c = course("c1", meetings = listOf(meeting(1, 3, 5)))
        val blocks = assignLanes(mergeSlots(listOf(c)), week = 1)
        val rows = buildRows(emptyList(), blocks)
        assertEquals(listOf(3, 4, 5), rows.map { it.period })
    }

    @Test
    fun `a long period is taller than a short one`() {
        val periods = listOf(
            Period(index = 1, startMinute = 480, endMinute = 520), // 40
            Period(index = 2, startMinute = 520, endMinute = 595), // 75
        )
        val rows = buildRows(periods, emptyList())
        assertTrue("longer period must be taller", rows[1].heightDp > rows[0].heightDp)
    }

    @Test
    fun `offset accumulates the rows above`() {
        val rows = listOf(
            GridRow(1, "1", 0, 0, 50f),
            GridRow(2, "2", 0, 0, 60f),
            GridRow(3, "3", 0, 0, 70f),
        )
        assertEquals(0f, offsetForPeriod(rows, 1), 0.01f)
        assertEquals(50f, offsetForPeriod(rows, 2), 0.01f)
        assertEquals(110f, offsetForPeriod(rows, 3), 0.01f)
    }

    @Test
    fun `span height covers every period it crosses`() {
        val rows = listOf(
            GridRow(1, "1", 0, 0, 50f),
            GridRow(2, "2", 0, 0, 60f),
            GridRow(3, "3", 0, 0, 70f),
        )
        assertEquals(110f, heightForSpan(rows, 1, 2), 0.01f)
        assertEquals(180f, heightForSpan(rows, 1, 3), 0.01f)
    }

    @Test
    fun `a span outside the bell schedule still gets a height`() {
        // Otherwise a course at an unconfigured period would be invisible.
        val rows = listOf(GridRow(1, "1", 0, 0, 50f))
        assertTrue(heightForSpan(rows, 9, 10) > 0f)
    }

    // --- dates ---

    @Test
    fun `dates follow the term start and the displayed week`() {
        val t = term(startMonday = "2026-09-14")
        assertEquals("2026-09-14", gridDate(t, 1, 1).toString()) // Monday of week 1
        assertEquals("2026-09-17", gridDate(t, 1, 4).toString()) // Thursday
        assertEquals("2026-09-20", gridDate(t, 1, 7).toString()) // Sunday
        assertEquals("2026-09-21", gridDate(t, 2, 1).toString()) // next Monday
        assertEquals("14", dayNumber(gridDate(t, 1, 1)))
        assertEquals("9月", monthLabel(gridDate(t, 1, 1)))
        // Crossing into the next month must be reflected in the header.
        assertEquals("10月", monthLabel(gridDate(term(startMonday = "2026-09-28"), 1, 6)))
    }

    @Test
    fun `an unusable term start yields no dates rather than a wrong week`() {
        // Guessing a date would mislabel every column.
        assertNull(gridDate(term(startMonday = ""), 1, 1))
        assertNull(gridDate(term(startMonday = "not-a-date"), 1, 1))
        assertNull(gridDate(null, 1, 1))
        assertEquals("", dayNumber(null))
    }

    @Test
    fun `a date maps back to its week only inside the term`() {
        val t = term(weekCount = 16, startMonday = "2026-09-14")
        assertEquals(1, weekOfDate(t, java.time.LocalDate.parse("2026-09-14")))
        assertEquals(1, weekOfDate(t, java.time.LocalDate.parse("2026-09-20")))
        assertEquals(2, weekOfDate(t, java.time.LocalDate.parse("2026-09-21")))
        // Before the term, and past its end, there is no valid week.
        assertNull(weekOfDate(t, java.time.LocalDate.parse("2026-09-13")))
        assertNull(weekOfDate(t, java.time.LocalDate.parse("2027-02-01")))
        assertNull(weekOfDate(null, java.time.LocalDate.parse("2026-09-14")))
    }

    // --- assembly ---

    @Test
    fun `days are Monday-first and carry the right blocks`() {
        val cs = listOf(
            course("a", "甲", listOf(meeting(1, 1, 2))),
            course("b", "乙", listOf(meeting(3, 5, 6))),
            course("c", "丙", listOf(meeting(7, 1, 2))),
        )
        val days = toDays(assignLanes(mergeSlots(cs), week = 1), term(), week = 1)
        assertEquals(7, days.size)
        assertEquals(listOf(1, 2, 3, 4, 5, 6, 7), days.map { it.weekday })
        assertEquals("甲", days[0].blocks.single().course.title)
        assertEquals("乙", days[2].blocks.single().course.title)
        assertEquals("丙", days[6].blocks.single().course.title)
        assertTrue(days[1].blocks.isEmpty())
    }

    @Test
    fun `the block label uses the school's course-at-room form`() {
        val c = course("c1", "机械原理", listOf(meeting(3, 3, 4, location = "博楼B304")))
        val block = assignLanes(mergeSlots(listOf(c)), week = 1).single()
        assertEquals("机械原理@博楼B304", block.label)
    }

    @Test
    fun `a block with no room shows only the course name`() {
        // An "@" with nothing after it reads as a defect.
        val c = course("c1", "体育(3)", listOf(meeting(5, 3, 4, location = "")))
        val block = assignLanes(mergeSlots(listOf(c)), week = 1).single()
        assertEquals("体育(3)", block.label)
    }

    // ---------------------------------------------------------------------
    // The availability grid: free time is given in clock minutes, not periods
    // ---------------------------------------------------------------------

    private val bellRows = listOf(
        GridRow(period = 1, label = "1", startMinute = 8 * 60, endMinute = 8 * 60 + 45, heightDp = 45f),
        GridRow(period = 2, label = "2", startMinute = 8 * 60 + 50, endMinute = 9 * 60 + 35, heightDp = 45f),
        GridRow(period = 3, label = "3", startMinute = 10 * 60, endMinute = 10 * 60 + 45, heightDp = 45f),
    )

    @Test
    fun `a minute inside a row is interpolated, not rounded to the row`() {
        // 08:20 is 20 of the first row's 45 minutes, so it sits partway down.
        val offset = offsetForMinute(bellRows, 8 * 60 + 20)
        assertEquals(20f, offset, 0.01f)
    }

    @Test
    fun `a minute at a row boundary lands on the boundary`() {
        assertEquals(0f, offsetForMinute(bellRows, 8 * 60), 0.01f)
        assertEquals(45f, offsetForMinute(bellRows, 8 * 60 + 45), 0.01f)
        // The gap between 09:35 and 10:00 belongs to no row, so it adds nothing.
        assertEquals(90f, offsetForMinute(bellRows, 9 * 60 + 50), 0.01f)
        assertEquals(90f, offsetForMinute(bellRows, 10 * 60), 0.01f)
    }

    @Test
    fun `a minute past the last row stops at the bottom`() {
        assertEquals(135f, offsetForMinute(bellRows, 23 * 60), 0.01f)
    }

    @Test
    fun `a free window's height covers only the time it spans`() {
        // 10:00-10:45 is exactly the third row.
        assertEquals(45f, heightForMinutes(bellRows, 10 * 60, 10 * 60 + 45), 0.01f)
        // 08:20-08:40 is 20 minutes of the first row.
        assertEquals(20f, heightForMinutes(bellRows, 8 * 60 + 20, 8 * 60 + 40), 0.01f)
    }

    @Test
    fun `a very short window still gets a drawable height`() {
        val h = heightForMinutes(bellRows, 8 * 60, 8 * 60 + 1)
        assertTrue("a one-minute window must still be visible, got $h", h >= 16f)
    }

    @Test
    fun `rows without times cannot place anything`() {
        val untimed = listOf(GridRow(period = 1, label = "1", startMinute = 0, endMinute = 0, heightDp = 52f))
        assertNull(rowsTimeRange(untimed))
        assertTrue(freeSlotsFor(1, listOf(Slot(start = 600, end = 700)), untimed).isEmpty())
    }

    @Test
    fun `the drawable range is the span of the timed rows`() {
        val range = rowsTimeRange(bellRows)
        assertEquals(8 * 60, range?.first)
        assertEquals(10 * 60 + 45, range?.last)
    }

    @Test
    fun `a window is clipped to the rows the grid draws`() {
        // The query window is 08:00-22:00 while the grid ends at 10:45.
        val clipped = freeSlotsFor(2, listOf(Slot(start = 7 * 60, end = 22 * 60)), bellRows).single()
        assertEquals(2, clipped.weekday)
        assertEquals(8 * 60, clipped.startMinute)
        assertEquals(10 * 60 + 45, clipped.endMinute)
    }

    @Test
    fun `a window entirely outside the drawn rows is dropped, not squashed`() {
        // 19:00-20:00 has no row; drawing it as a zero-height sliver would put a
        // block on the grid at a time the grid cannot express.
        assertTrue(freeSlotsFor(1, listOf(Slot(start = 19 * 60, end = 20 * 60)), bellRows).isEmpty())
    }

    @Test
    fun `free windows come back in time order with their length`() {
        val slots = freeSlotsFor(
            3,
            listOf(Slot(start = 10 * 60, end = 10 * 60 + 45), Slot(start = 8 * 60, end = 8 * 60 + 45)),
            bellRows,
        )
        assertEquals(listOf(8 * 60, 10 * 60), slots.map { it.startMinute })
        assertEquals(listOf(45, 45), slots.map { it.minutes })
    }
}
