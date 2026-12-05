package app.godregion.mobile.data.widget

import app.godregion.mobile.data.model.*
import org.junit.Assert.*
import org.junit.Test
import java.time.*

class ScheduleWidgetTest {
    private val term = Term(id = "t", startMonday = "2026-11-02", weekCount = 16)
    private fun now(date: String, time: String = "10:00") = LocalDateTime.parse("${date}T$time").atZone(widgetZone).toInstant()
    private fun schedule(vararg courses: StoredCourse, completeness: String = "COMPLETE") = StoredSchedule(
        meta = ScheduleMeta(ownerId = "me", termId = "t", completeness = completeness), courses = courses.toList())
    private fun course(title: String, day: Int, start: Int, end: Int, vararg weeks: Int) = StoredCourse(
        title = title, meetings = listOf(StoredMeeting(weekday = day, startMinute = start, endMinute = end, weeks = weeks.toList(), location = "教学楼 201")))
    @Test fun teachingWeekHasRealBoundaries() {
        assertNull(termWeek(term, LocalDate.parse("2026-11-01")))
        assertEquals(1, termWeek(term, LocalDate.parse("2026-11-08")))
        assertEquals(2, termWeek(term, LocalDate.parse("2026-11-09")))
        assertNull(termWeek(term, LocalDate.parse("2027-02-22")))
        assertNull(termWeek(term.copy(startMonday = "invalid"), LocalDate.parse("2026-11-05")))
    }
    @Test fun currentLessonRetainedUntilItsEndThenNextLessonSelected() {
        val s = schedule(course("A", 1, 540, 660, 1), course("B", 1, 840, 900, 1))
        assertEquals("A", nextWidgetLesson(s, term, now("2026-11-02"))?.title)
        assertEquals("B", nextWidgetLesson(s, term, now("2026-11-02", "11:00"))?.title)
    }
    @Test fun actualWeekListsAreRespectedAcrossWeekend() {
        val s = schedule(course("单周课", 1, 480, 540, 1, 3), course("双周课", 1, 600, 660, 2, 4))
        val next = nextWidgetLesson(s, term, now("2026-11-06"))!!
        assertEquals("双周课", next.title)
        assertEquals(now("2026-11-09", "10:00"), next.start)
    }
    @Test fun finishedTodayShowsTomorrowAndItsOwnTime() {
        val n = now("2026-11-05", "20:00")
        val content = widgetContent(WidgetSnapshot("me", term, schedule(course("明日课程", 5, 480, 570, 1)), n.toEpochMilli()), true, n)
        assertEquals("明天 08:00–09:30", content.time)
        assertEquals("第1周", content.week)
        assertEquals("11月5日", content.date)
    }
    @Test fun beforeTermCanShowTheFirstUpcomingLessonWithoutClaimingWeekOne() {
        val n = now("2026-11-01")
        val c = widgetContent(WidgetSnapshot("me", term, schedule(course("开学课", 1, 480, 540, 1)), n.toEpochMilli()), true, n)
        assertEquals("未开学", c.week)
        assertEquals("开学课", c.title)
    }
    @Test fun malformedMeetingsAndMismatchedTermsNeverProduceLessons() {
        val bad = schedule(course("invalid day", 8, 480, 540, 1), course("invalid time", 1, 600, 500, 1), course("invalid week", 1, 600, 660, 0, 100))
        assertNull(nextWidgetLesson(bad, term, now("2026-11-02")))
        assertNull(nextWidgetLesson(schedule(course("A", 1, 600, 660, 1)), term.copy(id = "other"), now("2026-11-02")))
    }
    @Test fun emptyScheduleDoesNotClaimTheWholeDayIsDefinitelyFree() {
        val c = widgetContent(WidgetSnapshot("me", term, schedule(), now("2026-11-05").toEpochMilli()), true, now("2026-11-05"))
        assertEquals("暂无已知课程", c.title)
    }
    @Test fun signedOutIgnoresEvenAProvidedOldSnapshot() {
        val old = WidgetSnapshot("previous", term, schedule(course("private", 4, 660, 720, 1)), now("2026-11-05").toEpochMilli())
        val c = widgetContent(old, false, now("2026-11-05"))
        assertEquals("登录后查看课程", c.title)
        assertEquals("未登录", c.week)
        assertEquals("", c.location)
    }
    @Test fun offlineCacheStillAdvancesToTheCurrentLesson() {
        val n = now("2026-11-05", "11:10")
        val c = widgetContent(WidgetSnapshot("me", term, schedule(course("A", 4, 600, 660, 1), course("B", 4, 660, 720, 1)), now("2026-11-05").toEpochMilli(), failed = true), true, n)
        assertEquals("B", c.title)
        assertEquals("正在上课 · 缓存", c.caption)
        assertEquals(now("2026-11-05", "12:00"), c.nextUpdate)
    }
    @Test fun nextUpdateOccursAtStartEndOrMidnightWhicheverComesFirst() {
        val s = schedule(course("A", 4, 660, 720, 1))
        fun content(n: Instant) = widgetContent(WidgetSnapshot("me", term, s, n.toEpochMilli()), true, n)
        assertEquals(now("2026-11-05", "11:00"), content(now("2026-11-05")).nextUpdate)
        assertEquals(now("2026-11-05", "12:00"), content(now("2026-11-05", "11:00")).nextUpdate)
        assertEquals(now("2026-11-06", "00:00"), content(now("2026-11-05", "12:00")).nextUpdate)
    }
    @Test fun activeTermChosenInsteadOfArbitraryServerOrder() {
        val old = term.copy(id = "old", startMonday = "2025-01-06")
        val future = term.copy(id = "future", startMonday = "2027-01-04")
        val date = LocalDate.parse("2026-11-05")
        assertEquals(term, selectScheduleTerm(listOf(future, old, term), null, date))
        assertEquals(future, selectScheduleTerm(listOf(term, future), "future", date))
        assertEquals(future, selectScheduleTerm(listOf(future, old), "deleted", date))
    }
    @Test fun failedFirstReadAndNoTimetableAreDifferentStates() {
        val n = now("2026-11-05")
        assertEquals("课表暂未同步", widgetContent(WidgetSnapshot("me", failed = true), true, n).title)
        assertEquals("还没有课表", widgetContent(WidgetSnapshot("me", term, syncedAt = n.toEpochMilli()), true, n).title)
    }
    @Test fun largeAgendaIsOrderedBoundedAndKeepsTeachers() {
        val later = course("后续课", 4, 840, 900, 1).copy(teacher = "李老师")
        val first = course("下一节", 4, 660, 720, 1).copy(teacher = "张老师")
        val tomorrow = course("明日课", 5, 480, 540, 1)
        val lessons = upcomingWidgetLessons(schedule(tomorrow, later, first), term, now("2026-11-05"), 2)
        assertEquals(listOf("下一节", "后续课"), lessons.map { it.title })
        assertEquals(listOf("张老师", "李老师"), lessons.map { it.teacher })
        assertEquals("老师待补充", upcomingWidgetLessons(schedule(tomorrow), term, now("2026-11-05")).single().teacher)
    }
    @Test fun duplicateOccurrencesDoNotFillEveryAgendaRow() {
        val same = course("同一节课", 4, 660, 720, 1, 1)
        assertEquals(1, upcomingWidgetLessons(schedule(same, same), term, now("2026-11-05"), 4).size)
        assertTrue(upcomingWidgetLessons(schedule(same), term, now("2026-11-05"), 0).isEmpty())
    }
    @Test fun overlappingAgendaLessonsHaveTheirOwnRefreshBoundaries() {
        val n = now("2026-11-05")
        val s = schedule(course("已开始", 4, 540, 720, 1), course("随后开始", 4, 630, 690, 1))
        val c = widgetContent(WidgetSnapshot("me", term, s, n.toEpochMilli()), true, n)
        assertEquals("已开始", c.title)
        assertEquals(2, c.lessons.size)
        assertEquals(now("2026-11-05", "10:30"), c.nextUpdate)
    }
    @Test fun signedOutLargeWidgetContainsNoAgendaOrTeacher() {
        val n = now("2026-11-05")
        val s = schedule(course("private", 4, 660, 720, 1).copy(teacher = "private teacher"))
        val c = widgetContent(WidgetSnapshot("me", term, s, n.toEpochMilli()), false, n)
        assertTrue(c.lessons.isEmpty())
        assertEquals("", c.teacher)
    }

    @Test fun futureDateIsPreservedBesideCaptionWhenTimeRangeStandsAlone() {
        val n = now("2026-11-05", "20:00")
        val c = widgetContent(WidgetSnapshot("me", term, schedule(course("明日课程", 5, 480, 570, 1)), n.toEpochMilli()), true, n)
        assertEquals("周四", c.weekday)
        assertEquals("明天 · 下一节课", widgetDisplayCaption(c, n))
        assertEquals("08:00–09:30", widgetLessonTime(c.lessons.first(), n, includeDay = false))
        assertEquals("明天 08:00–09:30", c.time)
    }
    @Test fun timelineRowsDecreaseForSmallHostsAndLargeFonts() {
        assertEquals(1, widgetAgendaRowCount(308, 1f))
        assertEquals(2, widgetAgendaRowCount(340, 1f))
        assertEquals(0, widgetAgendaRowCount(308, 1.3f))
        assertEquals(1, widgetAgendaRowCount(340, 1.3f))
        assertEquals(0, widgetAgendaRowCount(234, 1f))
        assertEquals(3, widgetAgendaRowCount(500, 1f))
    }
    @Test fun importedTeacherCodesDoNotClutterWidgetNames() {
        assertEquals("示例与老师", widgetTeacherName("示例与老师(90014)"))
        assertEquals("示例上老师", widgetTeacherName(" 示例上老师（04086） "))
        assertEquals("老师（代课）", widgetTeacherName("老师（代课）"))
    }
    @Test fun missingOrZeroHostDimensionsUseConservativeFallback() {
        assertEquals(110, widgetHostDimension(0, 0, 110))
        assertEquals(144, widgetHostDimension(0, 144, 110))
        assertEquals(132, widgetHostDimension(132, 220, 110))
        assertEquals(250, widgetHostDimension(-1, -20, 250))
    }
}
