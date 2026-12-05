package app.godregion.mobile.ui.components

import java.time.LocalDate
import java.time.LocalTime
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle
import java.util.Locale

/** Formatting helpers shared by screens. */
object Fmt {
    /** Local timezone for all date reasoning, matching the server. */
    val zone: ZoneId = ZoneId.of("Asia/Shanghai")

    private val timeFormatter = DateTimeFormatter.ofPattern("HH:mm")

    /** Renders minutes-from-midnight as HH:mm. */
    fun minutes(m: Int): String {
        val h = (m / 60).coerceIn(0, 23)
        val min = (m % 60).coerceIn(0, 59)
        return "%02d:%02d".format(h, min)
    }

    /** Renders an RFC 3339 timestamp in local time, or the input on failure. */
    fun isoTime(iso: String): String {
        if (iso.isBlank()) return ""
        return runCatching {
            OffsetDateTime.parse(iso).atZoneSameInstant(zone).format(timeFormatter)
        }.getOrElse { iso.take(16).replace('T', ' ') }
    }

    /** Day of month plus weekday, e.g. "16日 周三". */
    fun dateWithWeekday(date: LocalDate): String {
        val wd = date.dayOfWeek.getDisplayName(TextStyle.SHORT, Locale.SIMPLIFIED_CHINESE)
        return "${date.dayOfMonth}日 $wd"
    }

    fun today(): LocalDate = LocalDate.now(zone)

    fun todayString(): String = today().format(DateTimeFormatter.ISO_DATE)

    /** Weekday label for ISO numbering (1 = Monday). */
    fun weekdayShort(iso: Int): String = when (iso) {
        1 -> "一"; 2 -> "二"; 3 -> "三"; 4 -> "四"; 5 -> "五"; 6 -> "六"; else -> "日"
    }

    fun weekdayFull(iso: Int): String = "周" + weekdayShort(iso)

    /** Compresses a week set for display: [1..16] becomes "1-16". */
    fun weeks(sorted: List<Int>): String {
        if (sorted.isEmpty()) return "周次未知"
        if (sorted.size == 1) return "${sorted.first()}"
        val asc = sorted.sorted()
        val runs = mutableListOf<Pair<Int, Int>>()
        var start = asc.first()
        var prev = asc.first()
        for (w in asc.drop(1)) {
            if (w == prev + 1) {
                prev = w
            } else {
                runs += start to prev
                start = w
                prev = w
            }
        }
        runs += start to prev
        return runs.joinToString(",") { (a, b) -> if (a == b) "$a" else "$a-$b" }
    }

    /** Relative day description for a message or post timestamp. */
    fun relativeDay(iso: String): String {
        if (iso.isBlank()) return ""
        val date = runCatching {
            OffsetDateTime.parse(iso).atZoneSameInstant(zone).toLocalDate()
        }.getOrNull() ?: return ""
        val today = today()
        return when (date) {
            today -> "今天"
            today.minusDays(1) -> "昨天"
            today.plusDays(1) -> "明天"
            else -> dateWithWeekday(date)
        }
    }
}
