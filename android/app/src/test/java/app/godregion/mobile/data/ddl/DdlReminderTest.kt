package app.godregion.mobile.data.ddl

import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class DdlReminderTest {
    @Test fun unchangedRemindersDoNotCancelOrScheduleSystemAlarms() {
        val reminders = (1..100).map { "task-$it/noon" }.toSet()
        val changes = alarmChanges(reminders, reminders)
        assertTrue(changes.cancel.isEmpty())
        assertTrue(changes.schedule.isEmpty())
    }
    @Test fun completingOneTaskRetainsOtherTasksAlarms() {
        val before = setOf("a/noon", "a/two-hours", "b/noon", "b/two-hours")
        val after = setOf("b/noon", "b/two-hours")
        val changes = alarmChanges(before, after)
        assertEquals(setOf("a/noon", "a/two-hours"), changes.cancel)
        assertTrue(changes.schedule.isEmpty())
    }
    @Test fun rebootOrPermissionChangeRestoresEveryDesiredAlarm() {
        val before = setOf("a/noon", "deleted/noon")
        val after = setOf("a/noon", "new/noon")
        val changes = alarmChanges(before, after, force = true)
        assertEquals(before, changes.cancel)
        assertEquals(after, changes.schedule)
    }
    @Test fun delayedAlarmCanStillNotifyAfterDeadlineOnSameDay() {
        val task = DdlTask(dueAt = "2026-11-02T15:00:00+08:00")
        assertTrue(ddlReminderWindow(task, at("2026-11-02T15:05:00+08:00")))
        assertTrue(ddlReminderWindow(task, at("2026-11-02T23:59:59+08:00")))
    }
    @Test fun delayedAlarmDoesNotLeakIntoAnotherDay() {
        val task = DdlTask(dueAt = "2026-11-02T15:00:00+08:00")
        assertFalse(ddlReminderWindow(task, at("2026-11-03T00:00:00+08:00")))
        assertFalse(ddlReminderWindow(task, at("2026-11-01T23:59:59+08:00")))
        assertFalse(ddlReminderWindow(task.copy(dueAt = "invalid"), at("2026-11-02T15:00:00+08:00")))
    }
    private fun at(value: String) = java.time.OffsetDateTime.parse(value).toInstant()
    @Test fun normalDeadlineHasNoonAndTwoHoursBefore() {
        assertEquals(listOf(at("2026-10-28T12:00:00+08:00"), at("2026-10-28T21:59:00+08:00")),
            ddlReminderTimes(at("2026-10-28T23:59:00+08:00")))
    }
    @Test fun overlappingRemindersAreDeduplicated() {
        assertEquals(listOf(at("2026-10-28T12:00:00+08:00")), ddlReminderTimes(at("2026-10-28T14:00:00+08:00")))
    }
    @Test fun noonIsSkippedAfterEarlyDeadline() {
        assertEquals(listOf(at("2026-10-28T08:00:00+08:00")), ddlReminderTimes(at("2026-10-28T10:00:00+08:00")))
    }
    @Test fun overnightReminderStaysOnDueDate() {
        assertEquals(listOf(at("2026-10-28T00:00:00+08:00")), ddlReminderTimes(at("2026-10-28T01:00:00+08:00")))
        assertTrue(ddlReminderTimes(at("2026-10-28T00:00:00+08:00")).isEmpty())
    }
    @Test fun nearestExcludesOtherMembersAndCompletedTasks() {
        val now = at("2026-10-28T10:00:00+08:00")
        fun task(id: String, due: Instant, user: String, completed: String = "") =
            DdlTask(id = id, dueAt = due.toString(), assignees = listOf(DdlAssignee(user, user, completed)))
        val pending = task("next", now.plusSeconds(7200), "me")
        val tasks = listOf(task("done", now.plusSeconds(10), "me", now.toString()), task("other", now.plusSeconds(20), "other"), pending,
            task("overdue", now.minusSeconds(20), "me"))
        assertEquals(pending, nearestDdl(tasks, "me", now))
        assertEquals("overdue", nearestDdl(tasks.filterNot { it == pending }, "me", now)?.id)
        assertNull(nearestDdl(tasks, "unassigned", now))
    }
    @Test fun latePublishDoesNotReplayNoonButStillRemindsInsideTwoHours() {
        val due = at("2026-10-28T23:59:00+08:00")
        val task = DdlTask(dueAt = due.toString(), createdAt = at("2026-10-28T18:00:00+08:00").toString())
        assertEquals(listOf(at("2026-10-28T21:59:00+08:00")), ddlReminderTimes(task))
        val late = task.copy(createdAt = at("2026-10-28T23:00:00+08:00").toString())
        assertEquals(listOf(at("2026-10-28T23:00:00+08:00")), ddlReminderTimes(late))
    }
}
