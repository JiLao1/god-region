package app.godregion.mobile.data.widget

import app.godregion.mobile.data.ddl.DdlAssignee
import app.godregion.mobile.data.ddl.DdlTask
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.time.Instant

class DdlWidgetTest {
    private val mine = DdlAssignee(userId = "mine")
    private val now = Instant.parse("2026-11-21T10:00:00Z")

    private fun task(id: String, due: String, assignee: DdlAssignee = mine) =
        DdlTask(id = id, title = id, courseName = "学术英语", dueAt = due, assignees = listOf(assignee))

    @Test fun showsOnlyMyIncompleteDatedTasksAndCountsThoseOutsideTheWidget() {
        val content = ddlWidgetContent(listOf(
            task("overdue", "2026-11-20T10:00:00Z"),
            task("tomorrow", "2026-11-22T01:00:00Z"),
            task("later", "2026-11-23T12:00:00Z"),
            task("today", "2026-11-21T15:59:00Z"),
            task("completed", "2026-11-21T11:00:00Z", mine.copy(completedAt = now.toString())),
            task("someone else", "2026-11-21T12:00:00Z", DdlAssignee(userId = "other")),
            task("invalid", "unparseable"),
        ), "mine", now)

        assertEquals(listOf("today", "tomorrow", "later"), content.entries.map { it.id })
        assertEquals(4, content.count)
        assertEquals(DdlWidgetDeadline.TODAY, content.entries.first().status)
        assertEquals("23:59", content.entries.first().time)
        assertEquals(Instant.parse("2026-11-21T15:59:00Z"), content.nextUpdate)
    }

    @Test fun prioritizesMostRecentlyOverdueWhenThereIsNoUpcomingWork() {
        val content = ddlWidgetContent(listOf(
            task("earlier", "2026-11-20T10:00:00Z"),
            task("latest", now.toString()),
        ), "mine", now)

        assertEquals(listOf("latest", "earlier"), content.entries.map { it.id })
        assertEquals(DdlWidgetDeadline.OVERDUE, content.entries.first().status)
        assertEquals("11月21日", content.entries.first().date)
        assertNull(content.nextUpdate)
    }

    @Test fun updatesAtBeijingMidnightBeforeTheNextDaysDeadline() {
        val tasks = listOf(task("tomorrow", "2026-11-21T18:00:00Z"))
        val before = ddlWidgetContent(tasks, "mine", now)
        val midnight = Instant.parse("2026-11-21T16:00:00Z")
        assertEquals(DdlWidgetDeadline.UPCOMING, before.entries.single().status)
        assertEquals(midnight, before.nextUpdate)
        assertEquals(DdlWidgetDeadline.TODAY, ddlWidgetContent(tasks, "mine", midnight).entries.single().status)
    }
}
