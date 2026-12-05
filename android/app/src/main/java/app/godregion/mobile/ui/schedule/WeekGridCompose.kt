package app.godregion.mobile.ui.schedule

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.godregion.mobile.ui.components.Fmt
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing

/**
 * The weekly timetable grid.
 *
 * Drawn rather than listed because that is how a timetable is read: the shape of
 * a week — a heavy Tuesday, a free Friday afternoon — is visible at a glance,
 * whereas a list makes the reader reconstruct it. Columns are weekdays, rows are
 * periods whose heights follow the bell schedule, and the whole grid scrolls
 * vertically inside a fixed header so the day labels stay visible.
 *
 * The time gutter and the weekday header are static while the body scrolls
 * together, which is what keeps a course aligned with its own period.
 */
@Composable
fun WeekGrid(
    rows: List<GridRow>,
    days: List<GridDay>,
    week: Int,
    onBlockClick: (GridBlock) -> Unit,
    modifier: Modifier = Modifier,
    bottomContentPadding: Dp = 0.dp,
) {
    // Pastel per course, keyed by a stable id so a course keeps its colour
    // across weeks, members and relaunches.
    val palette = AppTheme.colors.coursePalette
    val colourFor = remember(days) {
        val ids = days.flatMap { it.blocks }.map { it.course.id }.distinct()
        ids.withIndex().associate { (i, id) -> id to palette[i % palette.size] }
    }

    val displayRows = rowsForFontScale(rows)
    GridScaffold(displayRows, days, week, bottomContentPadding, modifier) { columnWidth ->
        days.forEach { day ->
            DayColumn(
                day = day,
                rows = displayRows,
                width = columnWidth,
                colourFor = colourFor,
                onBlockClick = onBlockClick,
            )
        }
    }
}

/**
 * The same week grid, drawn with free time instead of courses.
 *
 * Shape is what makes the two readable together: the free windows sit in the
 * same columns and against the same period rows as the timetable, so "we are
 * all free Thursday afternoon" can be checked against the courses above it
 * without translating between two layouts.
 *
 * [partial] marks the difference between "everyone's timetable says free" and
 * "the timetables we have say free": the blocks are drawn lighter and the caller
 * says what is missing, because a dimmer green is a weaker claim, not a
 * different fact.
 */
@Composable
fun FreeTimeGrid(
    rows: List<GridRow>,
    days: List<GridDay>,
    week: Int,
    slotsByWeekday: Map<Int, List<FreeSlot>>,
    modifier: Modifier = Modifier,
    partial: Boolean = false,
    bottomContentPadding: Dp = 0.dp,
) {
    val displayRows = rowsForFontScale(rows)
    GridScaffold(displayRows, days, week, bottomContentPadding, modifier) { columnWidth ->
        days.forEach { day ->
            FreeDayColumn(
                slots = slotsByWeekday[day.weekday].orEmpty(),
                rows = displayRows,
                width = columnWidth,
                partial = partial,
            )
        }
    }
}

/** Keep all three gutter lines visible at large font sizes, with blocks aligned. */
@Composable
private fun rowsForFontScale(rows: List<GridRow>): List<GridRow> {
    val scale = LocalDensity.current.fontScale.coerceAtLeast(1f)
    return remember(rows, scale) { rows.map { it.copy(heightDp = it.heightDp * scale) } }
}

/**
 * The frame both grids share: weekday header, period gutter and the scrolling
 * body.
 *
 * Split out so the two views cannot drift apart — the whole point of drawing
 * free time this way is that it lines up with the timetable.
 */
@Composable
private fun GridScaffold(
    rows: List<GridRow>,
    days: List<GridDay>,
    week: Int,
    bottomContentPadding: Dp,
    modifier: Modifier = Modifier,
    columns: @Composable (columnWidth: Dp) -> Unit,
) {
    // A whole week fits a 360dp phone: 38dp of gutter plus seven 46dp columns.
    // Showing all seven matches how the school's own app reads, and a
    // weekend is not a swipe away.
    //
    // The widths grow with the system font scale. Fixed columns at 200% text
    // clipped the dates — "14" and "15" both rendered as "1" — which is worse
    // than cramped: two different days looked like the same day. The grid
    // already scrolls horizontally, so widening costs nothing but a swipe.
    val fontScale = LocalDensity.current.fontScale
    val columnWidth = 46.dp * fontScale.coerceIn(1f, 2.2f)
    val gutterWidth = 38.dp * fontScale.coerceIn(1f, 2.2f)
    val scroll = rememberScrollState()
    val hScroll = rememberScrollState()

    if (rows.isEmpty()) {
        Box(modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            Text(
                "这一周没有可显示的节次",
                style = MaterialTheme.typography.bodyMedium,
                color = AppTheme.colors.secondaryText,
            )
        }
        return
    }

    BoxWithConstraints(modifier) {
        // Compact layouts scroll the whole page. With a bounded viewport, scroll
        // the period rows here so the weekday header stays in view.
        val bodyModifier = if (constraints.hasBoundedHeight) {
            Modifier.fillMaxHeight().verticalScroll(scroll)
        } else {
            Modifier
        }
        Column(Modifier.fillMaxSize()) {
            if (hScroll.maxValue in 1 until Int.MAX_VALUE) {
                Text(
                    "左右滑动查看其他日期",
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                    modifier = Modifier.align(Alignment.End).padding(horizontal = Spacing.page, vertical = 4.dp),
                )
            }
            WeekdayHeader(
                days = days,
                week = week,
                gutterWidth = gutterWidth,
                columnWidth = columnWidth,
                hScroll = hScroll,
            )

            Row(
                modifier = bodyModifier.fillMaxWidth().padding(bottom = bottomContentPadding),
            ) {
                // The gutter scrolls with the body: a period label that stayed
                // fixed while rows moved would point at the wrong course.
                PeriodGutter(rows = rows, width = gutterWidth)

                Row(Modifier.weight(1f).horizontalScroll(hScroll)) {
                    columns(columnWidth)
                }
            }
        }
    }
}

/** The weekday and date strip, fixed above the scrolling body. */
@Composable
private fun WeekdayHeader(
    days: List<GridDay>,
    week: Int,
    gutterWidth: Dp,
    columnWidth: Dp,
    hScroll: androidx.compose.foundation.ScrollState,
) {
    Column(Modifier.fillMaxWidth()) {
        Row(Modifier.fillMaxWidth()) {
            // The month sits over the gutter so the header rows stay aligned
            // with the columns below.
            Box(
                modifier = Modifier.width(gutterWidth).height(28.dp),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    monthLabel(days.firstOrNull()?.date),
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                )
            }
            Row(Modifier.horizontalScroll(hScroll)) {
                days.forEachIndexed { index, day ->
                    Column(
                        modifier = Modifier.width(columnWidth),
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Text(
                            Fmt.weekdayShort(day.weekday),
                            style = MaterialTheme.typography.labelLarge,
                            color = AppTheme.colors.secondaryText,
                        )
                        Spacer(Modifier.height(2.dp))
                        val today = day.date != null && day.date == Fmt.today()
                        // Scales with the font too: a fixed 24dp circle clipped
                        // two-digit dates at 200% ("14" and "15" both read "1").
                        Box(
                            modifier = Modifier
                                .size(24.dp * LocalDensity.current.fontScale.coerceIn(1f, 2.2f))
                                .clip(RoundedCornerShape(50))
                                .background(
                                    if (today) MaterialTheme.colorScheme.primary
                                    else Color.Transparent,
                                ),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                dayNumber(day.date),
                                style = MaterialTheme.typography.labelSmall,
                                // Today is marked because it is the anchor for
                                // reading the week; the week number is already
                                // shown above.
                                color = if (today) MaterialTheme.colorScheme.onPrimary
                                else AppTheme.colors.secondaryText,
                                fontWeight = if (today) FontWeight.SemiBold else null,
                            )
                        }
                    }
                }
            }
        }
        Spacer(Modifier.height(Spacing.xs))
    }
}

/** Period numbers and times down the left edge. */
@Composable
private fun PeriodGutter(rows: List<GridRow>, width: Dp) {
    Column(Modifier.width(width)) {
        rows.forEach { row ->
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .height(row.heightDp.dp)
                    .padding(vertical = 2.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text(
                    row.label,
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                )
                if (row.endMinute > row.startMinute) {
                    // Times are what let the grid be compared with a real
                    // clock; period numbers alone do not say when 第 5 节 is.
                    Text(
                        Fmt.minutes(row.startMinute),
                        fontSize = 9.sp,
                        lineHeight = 11.sp,
                        color = AppTheme.colors.secondaryText,
                    )
                    Text(
                        Fmt.minutes(row.endMinute),
                        fontSize = 9.sp,
                        lineHeight = 11.sp,
                        color = AppTheme.colors.secondaryText,
                    )
                }
            }
        }
    }
}

/** One weekday column: grid lines plus the blocks that fall on it. */
@Composable
private fun DayColumn(
    day: GridDay,
    rows: List<GridRow>,
    width: Dp,
    colourFor: Map<String, Color>,
    onBlockClick: (GridBlock) -> Unit,
) {
    val totalHeight = rows.sumOf { it.heightDp.toDouble() }.dp
    Box(modifier = Modifier.width(width).height(totalHeight)) {
        // Row separators, drawn faintly: they orient the eye without competing
        // with the course blocks.
        Column(Modifier.fillMaxSize()) {
            rows.forEach { row ->
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(row.heightDp.dp)
                        .border(
                            width = 0.5.dp,
                            color = MaterialTheme.colorScheme.outlineVariant,
                        ),
                )
            }
        }

        // Out-of-week courses are drawn first so a real course for this week
        // sits on top of them rather than behind.
        day.blocks.sortedBy { if (it.inWeek) 1 else 0 }.forEach { block ->
            val top = offsetForPeriod(rows, block.startPeriod).dp
            val height = heightForSpan(rows, block.startPeriod, block.endPeriod).dp
            val laneWidth = (width - 4.dp) / block.laneCount
            CourseBlock(
                block = block,
                colour = colourFor[block.course.id] ?: AppTheme.colors.coursePalette.first(),
                modifier = Modifier
                    .offset(
                        x = 2.dp + laneWidth * block.lane,
                        y = top,
                    )
                    .width(laneWidth - 2.dp)
                    .height(height - 2.dp),
                onClick = { onBlockClick(block) },
            )
        }
    }
}

/**
 * One course block.
 *
 * A block outside the displayed week is drawn dimmed with a 非本周 label rather
 * than removed: the school's own app shows the whole week's shape, and an empty
 * column would suggest the course does not exist at all. Saying so explicitly
 * matters because the block is still occupying the cell visually.
 */
@Composable
private fun CourseBlock(
    block: GridBlock,
    colour: Color,
    modifier: Modifier,
    onClick: () -> Unit,
) {
    val ink = AppTheme.colors.courseInk
    Box(
        modifier = modifier
            .clip(RoundedCornerShape(6.dp))
            .background(colour.copy(alpha = if (block.inWeek) 1f else 0.30f))
            .clickable(onClick = onClick)
            .padding(horizontal = 4.dp, vertical = 3.dp),
    ) {
        Column {
            if (!block.inWeek) {
                Text(
                    "非本周",
                    fontSize = 9.sp,
                    lineHeight = 11.sp,
                    color = ink.copy(alpha = 0.55f),
                    maxLines = 1,
                )
            }
            // The course name leads; the room follows it, matching how the
            // school prints "课程名@地点".
            Text(
                block.course.title,
                style = MaterialTheme.typography.labelSmall,
                color = ink.copy(alpha = if (block.inWeek) 1f else 0.55f),
                fontWeight = FontWeight.Medium,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
            if (block.location.isNotBlank()) {
                Text(
                    "@${block.location}",
                    fontSize = 9.sp,
                    lineHeight = 12.sp,
                    color = ink.copy(alpha = if (block.inWeek) 0.75f else 0.4f),
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

/**
 * One weekday column of the availability grid: the same row lines, with green
 * blocks where everyone is free.
 *
 * There are no lanes here. Free windows never overlap each other — they are
 * disjoint intervals of one day — so the overlap machinery the course grid
 * needs would only add width that nothing uses.
 */
@Composable
private fun FreeDayColumn(
    slots: List<FreeSlot>,
    rows: List<GridRow>,
    width: Dp,
    partial: Boolean,
) {
    val totalHeight = rows.sumOf { it.heightDp.toDouble() }.dp
    Box(modifier = Modifier.width(width).height(totalHeight)) {
        Column(Modifier.fillMaxSize()) {
            rows.forEach { row ->
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(row.heightDp.dp)
                        .border(
                            width = 0.5.dp,
                            color = MaterialTheme.colorScheme.outlineVariant,
                        ),
                )
            }
        }

        slots.forEach { slot ->
            FreeSlotBlock(
                slot = slot,
                rows = rows,
                partial = partial,
                modifier = Modifier
                    .offset(y = offsetForMinute(rows, slot.startMinute).dp)
                    .padding(horizontal = 2.dp)
                    .fillMaxWidth()
                    .height(heightForMinutes(rows, slot.startMinute, slot.endMinute).dp - 2.dp),
            )
        }
    }
}

/**
 * One window of shared free time.
 *
 * The card says when it starts and how long it lasts because those are the two
 * things a question like "shall we eat then" needs; the end time follows from
 * them and would not fit a 46dp column.
 */
@Composable
private fun FreeSlotBlock(
    slot: FreeSlot,
    rows: List<GridRow>,
    partial: Boolean,
    modifier: Modifier,
) {
    val green = AppTheme.colors.freeBlock
    val ink = AppTheme.colors.freeBlockInk
    // Tall blocks get the duration; a 20-minute window is only as tall as its
    // own text and would clip a second line.
    val tall = heightForMinutes(rows, slot.startMinute, slot.endMinute) >= MIN_TWO_LINE_DP
    Box(
        modifier = modifier
            .clip(RoundedCornerShape(6.dp))
            .background(green.copy(alpha = if (partial) 0.45f else 1f))
            .padding(horizontal = 3.dp, vertical = 2.dp),
    ) {
        Column {
            Text(
                Fmt.minutes(slot.startMinute),
                fontSize = 9.sp,
                lineHeight = 11.sp,
                color = ink.copy(alpha = if (partial) 0.7f else 1f),
                fontWeight = FontWeight.Medium,
                maxLines = 1,
            )
            if (tall) {
                Text(
                    "${slot.minutes}分",
                    fontSize = 9.sp,
                    lineHeight = 11.sp,
                    color = ink.copy(alpha = if (partial) 0.6f else 0.8f),
                    maxLines = 1,
                )
            }
        }
    }
}

/** Below this the second line of a free block would be clipped. */
private const val MIN_TWO_LINE_DP = 26f
