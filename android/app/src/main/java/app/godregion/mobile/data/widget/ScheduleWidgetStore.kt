package app.godregion.mobile.data.widget

import android.content.Context
import kotlinx.serialization.json.Json

/** Only the signed-in member's timetable; no credentials or other members' schedules. */
internal object ScheduleWidgetStore {
    private val json = Json { ignoreUnknownKeys = true }
    private var generation = 0L
    private fun prefs(context: Context) = context.getSharedPreferences("schedule_widget", Context.MODE_PRIVATE)
    @Synchronized fun <T> atomic(block: () -> T): T = block()
    @Synchronized fun epoch(): Long = generation
    @Synchronized fun read(context: Context, user: String): WidgetSnapshot? = runCatching {
        prefs(context).getString("snapshot", null)?.let { json.decodeFromString(WidgetSnapshot.serializer(), it) }
    }.getOrNull()?.takeIf { it.userId == user }
    @Synchronized fun save(context: Context, epoch: Long, snapshot: WidgetSnapshot, stillCurrent: () -> Boolean): Boolean {
        if (generation != epoch || !stillCurrent()) return false
        prefs(context).edit().putString("snapshot", json.encodeToString(WidgetSnapshot.serializer(), snapshot)).commit()
        return true
    }
    @Synchronized fun clear(context: Context) {
        generation++
        prefs(context).edit().clear().commit()
    }
}
