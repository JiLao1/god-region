package app.godregion.mobile.data.ddl

import kotlinx.serialization.Serializable
import kotlinx.serialization.SerialName
import java.time.Instant
import java.time.ZoneId

@Serializable
data class DdlAssignee(
    @SerialName("user_id") val userId: String = "",
    @SerialName("display_name") val displayName: String = "",
    @SerialName("completed_at") val completedAt: String = "",
)

@Serializable
data class DdlTask(
    val id: String = "",
    @SerialName("author_id") val authorId: String = "",
    @SerialName("author_name") val authorName: String = "",
    @SerialName("course_name") val courseName: String = "",
    val title: String = "",
    val notes: String = "",
    @SerialName("due_at") val dueAt: String = "",
    @SerialName("created_at") val createdAt: String = "",
    val version: Int = 1,
    val assignees: List<DdlAssignee> = emptyList(),
) {
    fun assignment(userId: String): DdlAssignee? = assignees.firstOrNull { it.userId == userId }
    fun pendingFor(userId: String): Boolean = assignment(userId)?.completedAt == ""
    fun due(): Instant? = runCatching { Instant.parse(dueAt) }.getOrNull()
}

@Serializable
data class DdlDraft(
    @SerialName("client_id") val clientId: String,
    @SerialName("course_name") val courseName: String,
    val title: String,
    val notes: String = "",
    @SerialName("due_at") val dueAt: String,
    @SerialName("member_ids") val memberIds: List<String>,
)

val ddlZone: ZoneId = ZoneId.of("Asia/Shanghai")

internal data class AlarmChanges(val cancel: Set<String>, val schedule: Set<String>)

/** Retain unchanged alarms; force rebuild after reboot or timing-permission changes. */
internal fun alarmChanges(previous: Set<String>, desired: Set<String>, force: Boolean = false) =
    AlarmChanges(if (force) previous else previous - desired, if (force) desired else desired - previous)

/** Both reminders belong to the due date. Never schedule one after the deadline. */
fun ddlReminderTimes(due: Instant): List<Instant> {
    val day = due.atZone(ddlZone).toLocalDate()
    val midnight = day.atStartOfDay(ddlZone).toInstant()
    val noon = day.atTime(12, 0).atZone(ddlZone).toInstant()
    val twoHours = maxOf(midnight, due.minusSeconds(2 * 3600))
    return listOf(noon, twoHours).distinct().filter { it < due }.sorted()
}

/** Do not replay noon for an assignment published after noon. A task published
 * after both reminder points gets one immediate reminder while still unexpired. */
fun ddlReminderTimes(task: DdlTask): List<Instant> {
    val due = task.due() ?: return emptyList()
    val times = ddlReminderTimes(due)
    val created = runCatching { Instant.parse(task.createdAt) }.getOrNull() ?: return times
    val future = times.filter { it >= created }
    return if (future.isEmpty() && times.isNotEmpty() && created < due) listOf(created) else future
}

/** Future work first; if none remains, keep the most recently overdue task visible. */
fun nearestDdl(tasks: List<DdlTask>, userId: String, now: Instant): DdlTask? {
    val pending = tasks.filter { it.pendingFor(userId) && it.due() != null }
    return pending.filter { it.due()!! > now }.minByOrNull { it.due()!! }
        ?: pending.maxByOrNull { it.due()!! }
}

/** Allow OS-delayed delivery until the end of the deadline day; never on a later day. */
internal fun ddlReminderWindow(task: DdlTask, now: Instant): Boolean {
    val due = task.due() ?: return false
    return due.atZone(ddlZone).toLocalDate() == now.atZone(ddlZone).toLocalDate()
}
