package app.godregion.mobile.ui.schedule

import app.godregion.mobile.data.model.Period
import app.godregion.mobile.data.model.StoredCourse
import app.godregion.mobile.data.model.StoredMeeting
import app.godregion.mobile.data.model.Term
import app.godregion.mobile.ui.components.Fmt
import java.time.LocalDate

/**
 * One row of the grid's time gutter.
 *
 * [heightDp] is proportional to the period's length rather than a fixed step,
 * so a timetable with 40-minute and 55-minute periods is drawn to scale instead
 * of pretending every period takes the same time.
 */
data class GridRow(
    val period: Int,
    val label: String,
    val startMinute: Int,
    val endMinute: Int,
    val heightDp: Float,
)

/**
 * A timetable block after merging and placement.
 *
 * [lane] and [laneCount] express overlaps: when two courses occupy the same
 * time on the same day they are drawn side by side, because hiding one behind
 * the other would lose information the user came for.
 */
data class GridBlock(
    val course: StoredCourse,
    val weekday: Int,
    val startPeriod: Int,
    val endPeriod: Int,
    val startMinute: Int,
    val endMinute: Int,
    val location: String,
    val weeks: List<Int>,
    /** Whether this block occurs in the week being displayed. */
    val inWeek: Boolean,
    val lane: Int,
    val laneCount: Int,
) {
    /** "课程名@地点", the form the school's own app prints. */
    val label: String
        get() = if (location.isBlank()) course.title else "${course.title}@$location"
}

/** A column of the grid: one weekday and what falls on it. */
data class GridDay(
    val weekday: Int,
    val date: LocalDate?,
    val blocks: List<GridBlock>,
)

/** A window of shared free time on one weekday, in minutes from midnight. */
data class FreeSlot(
    val weekday: Int,
    val startMinute: Int,
    val endMinute: Int,
) {
    val minutes: Int get() = endMinute - startMinute
}

/** A course slot merged from every meeting that describes the same placement. */
internal data class MergedSlot(
    val course: StoredCourse,
    val weekday: Int,
    val startPeriod: Int,
    val endPeriod: Int,
    val startMinute: Int,
    val endMinute: Int,
    val location: String,
    val weeks: List<Int>,
)

/**
 * Collapses meetings that describe the same slot.
 *
 * The school publishes a course twice when it runs on different week sets — for
 * example weeks 1-8 in one record and 9-16 in another, same day and period. Left
 * apart they would draw two blocks in the same cell and imply a clash that does
 * not exist, so their week sets are merged and one block is drawn.
 */
internal fun mergeSlots(courses: List<StoredCourse>): List<MergedSlot> {
    val out = LinkedHashMap<String, MergedSlot>()
    for (course in courses) {
        for (m in course.meetings) {
            val key = listOf(
                course.id, m.weekday, m.startPeriod, m.endPeriod, m.location,
            ).joinToString("|")
            val existing = out[key]
            if (existing == null) {
                out[key] = MergedSlot(
                    course = course,
                    weekday = m.weekday,
                    startPeriod = m.startPeriod,
                    endPeriod = m.endPeriod,
                    startMinute = m.startMinute,
                    endMinute = m.endMinute,
                    location = m.location,
                    weeks = m.weeks,
                )
            } else {
                // Union of the week sets, so a course taught in both halves of
                // the term still reads as one block.
                out[key] = existing.copy(weeks = (existing.weeks + m.weeks).distinct().sorted())
            }
        }
    }
    return out.values.toList()
}

/**
 * Assigns each slot a lane so overlapping ones sit side by side.
 *
 * Two rules, both learned from how the school's own app reads:
 *
 *  - **Lanes are per weekday.** Treating the whole week as one pool was wrong in
 *    a way that showed on screen: a Monday course was counted as clashing with a
 *    Thursday one that merely crossed similar periods, so every block was
 *    narrowed to a sliver and its text wrapped to one character per line.
 *
 *  - **Only courses in the displayed week compete for width.** A course taught on
 *    the other parity week is still shown (dimmed), but it must not halve the
 *    column of the course that actually runs this week — which is exactly what
 *    happened on Wednesday 7-8, where 复变函数 (odd weeks) was squeezed beside the
 *    dimmed 机械制图 (even weeks).
 *
 * Greedy first-fit over start time, which is enough here: the number of
 * simultaneous courses on one day is small, and the property that matters is
 * that two overlapping blocks never share a lane.
 */
internal fun assignLanes(slots: List<MergedSlot>, week: Int): List<GridBlock> {
    val out = mutableListOf<GridBlock>()

    for ((_, daySlots) in slots.groupBy { it.weekday }) {
        val inWeek = daySlots.filter { it.weeks.isEmpty() || it.weeks.contains(week) }
        val otherWeeks = daySlots.filterNot { it.weeks.isEmpty() || it.weeks.contains(week) }

        // Highest end period currently occupied in each lane.
        val laneEnds = mutableListOf<Int>()
        val assigned = mutableListOf<Pair<MergedSlot, Int>>()
        for (slot in inWeek.sortedWith(compareBy({ it.startPeriod }, { it.endPeriod }))) {
            val lane = laneEnds.indexOfFirst { it < slot.startPeriod }
            if (lane == -1) {
                laneEnds.add(slot.endPeriod)
                assigned.add(slot to laneEnds.size - 1)
            } else {
                laneEnds[lane] = slot.endPeriod
                assigned.add(slot to lane)
            }
        }

        for ((slot, lane) in assigned) {
            // Width is shared only with the lanes this block actually overlaps,
            // so a lone afternoon course keeps the full column even on a day
            // that has a clash in the morning.
            val lanesInUse = assigned
                .filter { (other, _) ->
                    other.startPeriod <= slot.endPeriod && other.endPeriod >= slot.startPeriod
                }
                .map { (_, l) -> l }
                .distinct()
                .size
            out.add(block(slot, week, lane, lanesInUse.coerceAtLeast(1)))
        }

        // Out-of-week courses are drawn full width in the background. They are
        // context, not content, so they never take width from a real course.
        for (slot in otherWeeks) {
            out.add(block(slot, week, lane = 0, laneCount = 1))
        }
    }

    return out.sortedWith(compareBy({ it.weekday }, { it.startPeriod }, { it.lane }))
}

private fun block(slot: MergedSlot, week: Int, lane: Int, laneCount: Int) = GridBlock(
    course = slot.course,
    weekday = slot.weekday,
    startPeriod = slot.startPeriod,
    endPeriod = slot.endPeriod,
    startMinute = slot.startMinute,
    endMinute = slot.endMinute,
    location = slot.location,
    weeks = slot.weeks,
    inWeek = slot.weeks.isEmpty() || slot.weeks.contains(week),
    lane = lane,
    laneCount = laneCount,
)

/**
 * Builds the gutter rows.
 *
 * The bell schedule supplies the rows when one is configured. When it is not,
 * the periods actually appearing in the timetable are used instead, so an
 * imported timetable is still drawable rather than showing an empty grid.
 */
internal fun buildRows(periods: List<Period>, blocks: List<GridBlock>): List<GridRow> {
    val source = if (periods.isNotEmpty()) {
        periods.sortedBy { it.index }
    } else {
        val seen = sortedSetOf<Int>()
        blocks.forEach { for (p in it.startPeriod..it.endPeriod) seen.add(p) }
        seen.map { Period(index = it, startMinute = 0, endMinute = 0) }
    }
    return source.map { p ->
        val minutes = (p.endMinute - p.startMinute)
        GridRow(
            period = p.index,
            label = p.index.toString(),
            startMinute = p.startMinute,
            endMinute = p.endMinute,
            // A floor keeps short periods usable; without it a 5-minute period
            // would collapse to a sliver that cannot hold its label.
            heightDp = if (minutes > 0) (minutes * ROW_DP_PER_MINUTE).coerceAtLeast(MIN_ROW_DP)
            else DEFAULT_ROW_DP,
        )
    }
}

/** Distance from the top of the grid to the start of [period]. */
internal fun offsetForPeriod(rows: List<GridRow>, period: Int): Float {
    var y = 0f
    for (row in rows) {
        if (row.period >= period) break
        y += row.heightDp
    }
    return y
}

/**
 * Distance from the top of the grid to [minute].
 *
 * Free time arrives as clock minutes, not as periods, so it cannot be placed by
 * [offsetForPeriod]; a gap can start halfway through 第 5 节. Row heights are
 * already proportional to their length, so the position inside a row is
 * interpolated rather than rounded — a block that started at 12:10 would
 * otherwise look like it started at 12:00.
 */
internal fun offsetForMinute(rows: List<GridRow>, minute: Int): Float {
    var y = 0f
    for (row in rows) {
        val span = row.endMinute - row.startMinute
        if (span <= 0) {
            // A row without times (no bell schedule) can only be stepped over.
            y += row.heightDp
            continue
        }
        if (minute <= row.startMinute) return y
        if (minute < row.endMinute) {
            return y + row.heightDp * (minute - row.startMinute).toFloat() / span
        }
        y += row.heightDp
    }
    return y
}

/** Height of the span from [startMinute] to [endMinute]. */
internal fun heightForMinutes(rows: List<GridRow>, startMinute: Int, endMinute: Int): Float =
    (offsetForMinute(rows, endMinute) - offsetForMinute(rows, startMinute))
        .coerceAtLeast(MIN_FREE_DP)

/**
 * The time span the rows can express, or null when they carry no times at all.
 *
 * The availability grid has nothing to draw when this is null: without the bell
 * schedule there is no scale to place a free window against, and drawing the
 * blocks anyway would put them at arbitrary heights that look authoritative.
 */
internal fun rowsTimeRange(rows: List<GridRow>): IntRange? {
    val timed = rows.filter { it.endMinute > it.startMinute }
    val first = timed.firstOrNull() ?: return null
    val last = timed.last()
    // Inclusive on both ends: the last minute the grid can draw is the end of
    // its last period, not one before it.
    return first.startMinute..last.endMinute
}

/**
 * Turns the server's free windows for one day into grid blocks.
 *
 * Windows are clipped to the rows the grid draws: the availability window is
 * 08:00–22:00 while the bell schedule may end earlier, and a block extending
 * past the last period would be drawn outside the grid. A window that falls
 * entirely outside the drawn rows is dropped rather than clamped to a
 * zero-height sliver.
 */
internal fun freeSlotsFor(
    weekday: Int,
    windows: List<app.godregion.mobile.data.model.Slot>,
    rows: List<GridRow>,
): List<FreeSlot> {
    val range = rowsTimeRange(rows) ?: return emptyList()
    val top = range.first
    val bottom = range.last
    return windows.mapNotNull { w ->
        val start = maxOf(w.start, top)
        val end = minOf(w.end, bottom)
        if (end - start <= 0) null else FreeSlot(weekday, start, end)
    }.sortedBy { it.startMinute }
}

/** Height of the span from [startPeriod] through [endPeriod]. */
internal fun heightForSpan(rows: List<GridRow>, startPeriod: Int, endPeriod: Int): Float {
    var h = 0f
    for (row in rows) {
        if (row.period in startPeriod..endPeriod) h += row.heightDp
    }
    // A meeting whose periods are outside the configured bell schedule would
    // otherwise be invisible; give it one row's height so it still shows.
    return if (h > 0f) h else DEFAULT_ROW_DP
}

/** The calendar date of one day in [week], or null when the term is unusable. */
internal fun gridDate(term: Term?, week: Int, weekday: Int): LocalDate? {
    val start = term?.startMonday?.let { runCatching { LocalDate.parse(it) }.getOrNull() }
        ?: return null
    return start.plusWeeks((week - 1).toLong()).plusDays((weekday - 1).toLong())
}

/** Groups blocks into seven weekday columns, Monday first. */
internal fun toDays(blocks: List<GridBlock>, term: Term?, week: Int): List<GridDay> =
    (1..7).map { weekday ->
        GridDay(
            weekday = weekday,
            date = gridDate(term, week, weekday),
            blocks = blocks.filter { it.weekday == weekday }
                .sortedWith(compareBy({ it.startPeriod }, { it.lane })),
        )
    }

/** The week number a date falls in, or null when it is outside the term. */
internal fun weekOfDate(term: Term?, date: LocalDate): Int? {
    val start = term?.startMonday?.let { runCatching { LocalDate.parse(it) }.getOrNull() }
        ?: return null
    val days = java.time.temporal.ChronoUnit.DAYS.between(start, date)
    if (days < 0) return null
    val week = (days / 7).toInt() + 1
    return if (week in 1..term.weekCount) week else null
}

/** A short header label such as "14". */
internal fun dayNumber(date: LocalDate?): String = date?.dayOfMonth?.toString() ?: ""

/** The month label shown above the weekday headers, e.g. "9月". */
internal fun monthLabel(date: LocalDate?): String =
    date?.let { "${it.monthValue}月" } ?: ""

/** Formats a block's time range for the detail sheet. */
internal fun spanLabel(block: GridBlock): String =
    "${Fmt.minutes(block.startMinute)}–${Fmt.minutes(block.endMinute)}"

private const val ROW_DP_PER_MINUTE = 1.05f
private const val MIN_ROW_DP = 40f
private const val DEFAULT_ROW_DP = 52f

/** A free block shorter than this is still drawn: a sliver is better than nothing. */
private const val MIN_FREE_DP = 16f
