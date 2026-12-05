package app.godregion.mobile.ui.screens

import androidx.compose.foundation.Image
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.Assignment
import androidx.compose.material.icons.outlined.LocationOn
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.godregion.mobile.data.ddl.nearestDdl
import app.godregion.mobile.R
import app.godregion.mobile.data.model.*
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.ui.components.*
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing

@Composable
fun HomeScreen(onOpenSchedule: () -> Unit, onOpenMemberSchedule: (String) -> Unit, onOpenAvailability: () -> Unit, onOpenDdl: () -> Unit,
    onOpenChat: () -> Unit, onOpenSettings: () -> Unit, bottomContentPadding: Dp = 0.dp) {
    val container = remember { AppGraph.require() }
    val me = container.session.member()
    val model: HomeViewModel = viewModel(key = "home-${me?.id}")
    val d = model.data
    val ddls by container.ddl.tasks.collectAsStateWithLifecycle()
    var now by remember { mutableStateOf(java.time.ZonedDateTime.now(Fmt.zone)) }
    val today = now.toLocalDate()
    LaunchedEffect(Unit) { while (true) { kotlinx.coroutines.delay(60_000); now = java.time.ZonedDateTime.now(Fmt.zone) } }
    LaunchedEffect(today) { model.refresh(container, force = model.data.date.isNotEmpty() && model.data.date != today.toString()) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { model.refresh(container) }
    LaunchedEffect(Unit) {
        container.socket.hints.collect { hint ->
            if (hint.entityType !in setOf("chat_message", "read_state", "chat_read_state", "ddl")) model.refresh(container, force = true)
        }
    }
    PageActionMenu("主页操作", listOf(PageAction("设置", Icons.Outlined.Settings, onClick = onOpenSettings))) { backdrop, actionButton ->
        Surface(color = MaterialTheme.colorScheme.background, modifier = Modifier.fillMaxSize().then(backdrop)) {
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState())
                .padding(horizontal = Spacing.page).padding(top = 14.dp, bottom = 20.dp + bottomContentPadding),
                verticalArrangement = Arrangement.spacedBy(14.dp)) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp),
                    verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text("主页", fontSize = 38.sp, lineHeight = 44.sp, fontWeight = FontWeight.Bold)
                        Text("${today.monthValue}月${Fmt.dateWithWeekday(today)}${weekSuffix(d.term, today)}",
                            style = MaterialTheme.typography.bodyMedium, color = AppTheme.colors.secondaryText)
                    }
                    actionButton()
                }
                if (model.loading && d.members.isEmpty()) LinearProgressIndicator(Modifier.fillMaxWidth())
                if (model.error.isNotEmpty()) Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(model.error, modifier = Modifier.weight(1f), style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.error)
                    TextButton(onClick = { model.refresh(container) }) { Text("重试") }
                }
                if (d.members.isNotEmpty()) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
                    d.members.forEach { m ->
                        Column(Modifier.widthIn(min = 64.dp).clickable { onOpenMemberSchedule(m.id) },
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            MemberAvatar(if (m.id == me?.id) "我" else m.displayName, m.id, size = 44.dp,
                                avatarMediaId = m.avatarMediaId)
                            Text(m.displayName, style = MaterialTheme.typography.bodyMedium, maxLines = 1)
                            Tag(courseStatusLabel(d.metas.firstOrNull { it.ownerId == m.id }),
                                MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.65f))
                        }
                    }
                }
                val next = nextClassToday(d.schedule, d.term, today)
                GlassSurface(Modifier.fillMaxWidth().clickable(onClick = onOpenSchedule)) {
                    Image(painterResource(courseArtwork(next?.first?.title)), contentDescription = null,
                        modifier = Modifier.align(Alignment.BottomEnd).size(108.dp))
                    Column(Modifier.fillMaxWidth().padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                            Text("下一节课", style = MaterialTheme.typography.titleLarge)
                            Icon(Icons.Outlined.ChevronRight, null, tint = AppTheme.colors.secondaryText)
                        }
                        if (next != null) {
                            Text("${Fmt.minutes(next.second.startMinute)}–${Fmt.minutes(next.second.endMinute)}",
                                fontSize = 32.sp, lineHeight = 38.sp, fontWeight = FontWeight.Bold,
                                color = MaterialTheme.colorScheme.primary)
                            Text(next.first.title, style = MaterialTheme.typography.titleLarge,
                                fontWeight = FontWeight.SemiBold, modifier = Modifier.padding(end = 25.dp))
                            Row(Modifier.padding(end = 72.dp), verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                Icon(Icons.Outlined.LocationOn, null, Modifier.size(18.dp), tint = AppTheme.colors.secondaryText)
                                Text(next.second.location.ifBlank { "地点待补充" }, style = MaterialTheme.typography.bodyMedium,
                                    color = AppTheme.colors.secondaryText)
                            }
                        } else {
                            Text(if (d.schedule == null) "还没有导入课表" else "今天的已知课程已结束",
                                style = MaterialTheme.typography.titleLarge, modifier = Modifier.padding(end = 75.dp))
                            Text("查看完整课表", color = MaterialTheme.colorScheme.primary,
                                style = MaterialTheme.typography.bodyMedium)
                        }
                    }
                }
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically) {
                        Text("共同空闲时间", style = MaterialTheme.typography.titleLarge)
                        TextButton(onClick = onOpenAvailability) { Text("查看本周") }
                    }
                    val free = d.availability
                    val slots = if (free?.complete == true) free.confirmedSlots else free?.partialSlots.orEmpty()
                    if (slots.isNotEmpty()) {
                        val first = slots.first()
                        Text("${Fmt.minutes(first.start)}–${Fmt.minutes(first.end)}", style = MaterialTheme.typography.headlineSmall,
                            fontWeight = FontWeight.SemiBold)
                        Text(if (free?.complete == true) "根据已导入课表的共同无课时间"
                            else "部分成员课表未知 · 仅供参考", style = MaterialTheme.typography.labelSmall,
                            color = AppTheme.colors.secondaryText)
                    } else Text(if (free?.complete == true) "今天没有满足条件的连续空闲" else "课表信息尚不完整",
                        style = MaterialTheme.typography.bodyMedium, color = AppTheme.colors.secondaryText)
                }
                HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                val nearest = nearestDdl(ddls, me?.id.orEmpty(), now.toInstant())
                GlassSurface(Modifier.fillMaxWidth().clickable(onClick = onOpenDdl)) {
                    Column(Modifier.fillMaxWidth().padding(20.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                            Text("最近的 DDL", style = MaterialTheme.typography.titleLarge)
                            Icon(Icons.Outlined.ChevronRight, null, tint = AppTheme.colors.secondaryText)
                        }
                        if (nearest == null) {
                            Text("暂时没有待完成的作业", color = AppTheme.colors.secondaryText)
                            TextButton(onClick = onOpenDdl) { Text("查看 DDL") }
                        } else {
                            Text(nearest.courseName, color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.labelLarge)
                            Text(nearest.title, style = MaterialTheme.typography.titleLarge)
                            Text(ddlDeadlineLabel(nearest.dueAt, now.toInstant()), style = MaterialTheme.typography.bodyMedium,
                                color = if (nearest.due()!! <= now.toInstant()) MaterialTheme.colorScheme.error else AppTheme.colors.secondaryText)
                            TextButton(onClick = onOpenDdl) { Text("查看并标记完成") }
                        }
                    }
                }
            }
        }
    }
}

/** Week number label for the header, or empty when the term does not cover today. */
private fun weekSuffix(term: Term?, today: java.time.LocalDate): String {
    val t = term ?: return ""
    val start = runCatching { java.time.LocalDate.parse(t.startMonday) }.getOrNull() ?: return ""
    val days = java.time.temporal.ChronoUnit.DAYS.between(start, today)
    if (days < 0) return ""
    val week = (days / 7).toInt() + 1
    if (week > t.weekCount) return ""
    return " · 第 $week 教学周"
}

/** Course status wording, deliberately limited to what the timetable proves. */
private fun courseStatusLabel(meta: ScheduleMeta?): String = when {
    meta == null || meta.id.isEmpty() -> "未导入"
    meta.completeness == "PARTIAL" -> "不完整"
    meta.completeness == "UNCONFIRMED" -> "未确认"
    else -> "已导入"
}

private fun reasonLabel(reason: String): String = when (reason) {
    "NO_SCHEDULE" -> "未导入课表"
    "TERM_NOT_COVERED" -> "学期未覆盖"
    "UNCONFIRMED" -> "课表未确认"
    else -> "数据不足"
}

/** Finds the next class later today from the member's own timetable. */
private fun nextClassToday(
    schedule: StoredSchedule?,
    term: Term?,
    today: java.time.LocalDate,
): Pair<app.godregion.mobile.data.model.StoredCourse, app.godregion.mobile.data.model.StoredMeeting>? {
    val s = schedule ?: return null
    val t = term ?: return null
    val start = runCatching { java.time.LocalDate.parse(t.startMonday) }.getOrNull() ?: return null
    val days = java.time.temporal.ChronoUnit.DAYS.between(start, today)
    if (days < 0) return null
    val week = (days / 7).toInt() + 1
    if (week > t.weekCount) return null
    val weekday = today.dayOfWeek.value
    val nowMinutes = java.time.LocalTime.now(Fmt.zone).let { it.hour * 60 + it.minute }

    return s.courses
        .flatMap { c -> c.meetings.filter { it.weekday == weekday && it.weeks.contains(week) }.map { c to it } }
        .filter { it.second.endMinute > nowMinutes }
        .minByOrNull { it.second.startMinute }
}

