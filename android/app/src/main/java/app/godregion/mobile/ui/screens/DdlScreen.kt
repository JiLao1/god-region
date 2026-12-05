package app.godregion.mobile.ui.screens

import android.Manifest
import android.app.DatePickerDialog
import android.app.TimePickerDialog
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.tween
import app.godregion.mobile.ui.components.ShortMotionMillis
import app.godregion.mobile.ui.components.dialogEntrance
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.automirrored.outlined.Assignment
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.RadioButtonUnchecked
import androidx.compose.material.icons.outlined.DeleteOutline
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.Dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import app.godregion.mobile.DdlNavigation
import app.godregion.mobile.DdlOpenRequest
import app.godregion.mobile.data.ddl.*
import app.godregion.mobile.data.model.Member
import app.godregion.mobile.data.model.selectScheduleTerm
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.repo.AuthRepository
import app.godregion.mobile.data.repo.ScheduleRepository
import app.godregion.mobile.ui.components.*
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import kotlinx.coroutines.*
import java.time.Instant
import java.time.LocalDate
import java.time.LocalTime
import java.time.format.DateTimeFormatter
import java.util.UUID

class DdlViewModel : ViewModel() {
    var loading by mutableStateOf(true); private set
    var error by mutableStateOf(""); private set
    var busy by mutableStateOf(""); private set
    private var refreshJob: Job? = null
    fun refresh() {
        if (refreshJob?.isActive == true) return
        loading = true
        refreshJob = viewModelScope.launch {
            try { AppGraph.require().ddl.refresh(); error = "" }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { error = "DDL 暂未更新，已保留本机记录，请联网重试" }
            finally { loading = false }
        }
    }
    suspend fun awaitRefresh() {
        refresh()
        refreshJob?.join()
    }

    fun complete(task: DdlTask, done: Boolean) = mutate(task.id) { AppGraph.require().ddl.complete(task.id, done) }
    fun delete(task: DdlTask) = mutate(task.id) { AppGraph.require().ddl.delete(task.id) }
    private fun mutate(id: String, action: suspend () -> Any) {
        if (busy.isNotEmpty()) return
        busy = id
        viewModelScope.launch {
            try { action(); error = "" }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { error = (e as? ApiException)?.message ?: "操作未确认，请联网后重试" }
            finally { busy = "" }
        }
    }
}

internal fun ddlDeadlineLabel(iso: String, now: Instant = Instant.now()): String {
    val due = runCatching { Instant.parse(iso) }.getOrNull() ?: return "截止时间待确认"
    val date = due.atZone(ddlZone).format(DateTimeFormatter.ofPattern("M月d日 HH:mm"))
    val seconds = due.epochSecond - now.epochSecond
    val remaining = when {
        seconds <= 0 -> "已截止"
        seconds < 3600 -> "还剩 ${(seconds + 59) / 60} 分钟"
        seconds < 86400 -> "还剩 ${(seconds + 3599) / 3600} 小时"
        else -> "还剩 ${(seconds + 86399) / 86400} 天"
    }
    return "$date 截止 · $remaining"
}

@Composable
fun DdlScreen(request: DdlOpenRequest?, onOpenSettings: () -> Unit, bottomContentPadding: Dp = 0.dp) {
    val context = LocalContext.current
    val container = remember { AppGraph.require() }
    val me = container.session.member()
    val tasks by container.ddl.tasks.collectAsStateWithLifecycle()
    val model: DdlViewModel = androidx.lifecycle.viewmodel.compose.viewModel(key = "ddl-${me?.id}")
    var filter by rememberSaveable { mutableIntStateOf(0) }
    var showPublish by rememberSaveable { mutableStateOf(false) }
    var deleting by remember { mutableStateOf<DdlTask?>(null) }
    var editing by remember { mutableStateOf<DdlTask?>(null) }
    var focusedTaskId by remember { mutableStateOf<String?>(null) }
    var scrollTarget by remember { mutableStateOf<String?>(null) }
    var focusError by remember { mutableStateOf("") }
    val listState = rememberLazyListState()
    var now by remember { mutableStateOf(Instant.now()) }
    var notificationsAllowed by remember { mutableStateOf(DdlReminders.notificationsAllowed(context)) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) {
        notificationsAllowed = DdlReminders.notificationsAllowed(context)
        model.refresh()
    }
    LaunchedEffect(Unit) { while (true) { now = Instant.now(); delay(30_000) } }
    val mine = me?.id.orEmpty()
    val visible = remember(tasks, filter, mine) {
        val deadlineOrder = if (filter == 0) compareBy<DdlTask> { it.dueAt }
            else compareByDescending<DdlTask> { it.dueAt }
        tasks.filter { task ->
            when (filter) {
                0 -> task.pendingFor(mine)
                1 -> task.assignment(mine)?.completedAt?.isNotEmpty() == true
                else -> true
            }
        }.sortedWith(deadlineOrder.thenBy { it.id })
    }

    LaunchedEffect(request) {
        val open = request ?: return@LaunchedEffect
        focusError = ""
        val id = open.taskId
        if (id != null) {
            if (container.ddl.tasks.value.none { it.id == id }) model.awaitRefresh()
            val target = container.ddl.tasks.value.firstOrNull { it.id == id }
            if (target == null) {
                focusError = if (model.error.isEmpty()) "这条 DDL 已删除或暂不可查看。"
                    else "暂时无法定位这条 DDL，请刷新后再试。"
            } else {
                if (visible.none { it.id == id }) filter = 2
                focusedTaskId = id
                scrollTarget = id
            }
        }
        DdlNavigation.consume(open)
    }
    LaunchedEffect(scrollTarget, visible, notificationsAllowed) {
        val target = scrollTarget ?: return@LaunchedEffect
        val index = visible.indexOfFirst { it.id == target }
        if (index >= 0) {
            listState.scrollToItem(index + if (notificationsAllowed) 0 else 1)
            scrollTarget = null
        }
    }

    PageActionMenu("DDL 操作", listOf(PageAction("发布 DDL", Icons.Outlined.Add) { showPublish = true })) { backdrop, actionButton ->
        Column(Modifier.fillMaxSize().then(backdrop)) {
            Row(Modifier.fillMaxWidth().padding(horizontal = Spacing.page, vertical = Spacing.md),
                horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("DDL", style = MaterialTheme.typography.headlineMedium)
                    Text("把作业记下来，一件件完成", style = MaterialTheme.typography.bodyMedium, color = AppTheme.colors.secondaryText)
                }
                actionButton()
            }
            GlassSegments(listOf("待完成", "已完成", "全部"), filter, { filter = it; focusedTaskId = null; focusError = "" }, Modifier.padding(horizontal = Spacing.page))
            if (model.loading && tasks.isEmpty()) LinearProgressIndicator(Modifier.fillMaxWidth().padding(top = 12.dp))
            if (model.error.isNotEmpty()) Row(Modifier.padding(horizontal = Spacing.page), verticalAlignment = Alignment.CenterVertically) {
                InlineError(model.error, Modifier.weight(1f)); TextButton(onClick = model::refresh) { Text("重试") }
            }
            if (focusError.isNotEmpty()) InlineError(focusError, Modifier.padding(horizontal = Spacing.page))
            LazyColumn(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                state = listState,
                contentPadding = PaddingValues(
                    start = Spacing.page, top = 14.dp, end = Spacing.page, bottom = 14.dp + bottomContentPadding,
                ),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (!notificationsAllowed) item(key = "reminders") {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            "系统通知尚未开启，可能错过截止提醒。",
                            modifier = Modifier.weight(1f),
                            style = MaterialTheme.typography.bodySmall,
                            color = AppTheme.colors.secondaryText,
                        )
                        TextButton(onClick = onOpenSettings) { Text("通知设置") }
                    }
                }
                if (visible.isEmpty() && !model.loading) item(key = "empty") {
                    AppCard(Modifier.animateItem(fadeInSpec = tween(ShortMotionMillis), fadeOutSpec = tween(ShortMotionMillis))) {
                        Column(Modifier.fillMaxWidth().padding(vertical = 18.dp), horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            Icon(Icons.AutoMirrored.Outlined.Assignment, null, Modifier.size(32.dp), tint = MaterialTheme.colorScheme.primary)
                            Text(when (filter) { 0 -> "暂时没有待完成的 DDL"; 1 -> "完成的作业会留在这里"; else -> "还没有人发布 DDL" }, style = MaterialTheme.typography.titleMedium)
                            TextButton(onClick = { showPublish = true }) { Text("发布一份作业") }
                        }
                    }
                }
                items(visible, key = { it.id }) { task ->
                    val assignment = task.assignment(mine)
                    val done = assignment?.completedAt?.isNotEmpty() == true
                    val highlight = if (task.id == focusedTaskId)
                        Modifier.border(2.dp, MaterialTheme.colorScheme.primary, RoundedCornerShape(24.dp))
                    else Modifier
                    AppCard(Modifier.animateItem(
                        fadeInSpec = tween(ShortMotionMillis),
                        fadeOutSpec = tween(ShortMotionMillis),
                    ).then(highlight)) {
                        Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                                Text(task.courseName, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary, modifier = Modifier.weight(1f))
                                if (task.authorId == mine) IconButton(onClick = { editing = task }, enabled = model.busy.isEmpty()) {
                                    Icon(Icons.Outlined.Edit, "编辑 ${task.title}", Modifier.size(20.dp))
                                }
                                if (task.authorId == mine || me?.isOwner == true) IconButton(onClick = { deleting = task }, enabled = model.busy.isEmpty()) {
                                    Icon(Icons.Outlined.DeleteOutline, "删除 ${task.title}", Modifier.size(20.dp), tint = AppTheme.colors.secondaryText)
                                }
                            }
                            Text(task.title, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
                            Text(ddlDeadlineLabel(task.dueAt, now), style = MaterialTheme.typography.bodyMedium,
                                color = if (!done && task.due()?.let { it <= now } == true) MaterialTheme.colorScheme.error else AppTheme.colors.secondaryText)
                            if (task.notes.isNotBlank()) Text(task.notes, style = MaterialTheme.typography.bodyMedium)
                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                            Text("${task.authorName} 发布 · ${task.assignees.count { it.completedAt.isNotEmpty() }}/${task.assignees.size} 人已完成",
                                style = MaterialTheme.typography.labelMedium, color = AppTheme.colors.secondaryText)
                            // Wrapping names remain readable with large fonts and six members.
                            task.assignees.forEach { member ->
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    Icon(if (member.completedAt.isNotEmpty()) Icons.Outlined.CheckCircle else Icons.Outlined.RadioButtonUnchecked, null, Modifier.size(16.dp),
                                        tint = if (member.completedAt.isNotEmpty()) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant)
                                    Text("${member.displayName}${if (member.userId == mine) "（我）" else ""} · ${if (member.completedAt.isEmpty()) "待完成" else "已完成"}",
                                        style = MaterialTheme.typography.bodySmall)
                                }
                            }
                            if (assignment == null) Text("此 DDL 未对你生效", style = MaterialTheme.typography.bodySmall, color = AppTheme.colors.secondaryText)
                            else if (done) OutlinedButton(onClick = { model.complete(task, false) }, enabled = model.busy.isEmpty(), modifier = Modifier.fillMaxWidth()) {
                                Text(if (model.busy == task.id) "更新中…" else "已完成 · 撤销标记")
                            } else Button(onClick = { model.complete(task, true) }, enabled = model.busy.isEmpty(), modifier = Modifier.fillMaxWidth()) {
                                Icon(Icons.Outlined.CheckCircle, null, Modifier.size(18.dp)); Spacer(Modifier.width(8.dp))
                                Text(if (model.busy == task.id) "更新中…" else "我已完成")
                            }
                        }
                    }
                }
            }
        }
    }
    if (showPublish) DdlEditorDialog(onDismiss = { showPublish = false }, onPublished = { showPublish = false; filter = 0 })
    editing?.let { task ->
        key(task.id, task.version) {
            DdlEditorDialog(original = task, onDismiss = { editing = null }, onPublished = { editing = null },
                onReload = { editing = container.ddl.tasks.value.firstOrNull { it.id == task.id } })
        }
    }
    deleting?.let { task ->
        AlertDialog(modifier = Modifier.dialogEntrance(), onDismissRequest = { deleting = null }, title = { Text("删除这条 DDL？") },
            text = { Text("${task.courseName} · ${task.title}\n删除后，所有成员将不再看到它或收到提醒。") },
            confirmButton = { TextButton(onClick = { model.delete(task); deleting = null }) { Text("删除") } },
            dismissButton = { TextButton(onClick = { deleting = null }) { Text("取消") } })
    }
}

@Composable
fun NotificationReminderSettings() {
    val context = LocalContext.current
    var notifications by remember { mutableStateOf(DdlReminders.notificationsAllowed(context)) }
    var exact by remember { mutableStateOf(DdlReminders.exactAllowed(context)) }
    var releases by remember { mutableStateOf(app.godregion.mobile.data.update.ReleaseReminders.notificationsAllowed(context)) }
    var testResult by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    fun refresh() {
        notifications = DdlReminders.notificationsAllowed(context)
        exact = DdlReminders.exactAllowed(context)
        releases = app.godregion.mobile.data.update.ReleaseReminders.notificationsAllowed(context)
        scope.launch {
            fetchResult { AppGraph.require().ddl.reconcileReminders() }
            fetchResult { app.godregion.mobile.data.update.ReleaseReminders.check(context, force = true) }
        }
    }
    val permissionPrefs = remember { context.getSharedPreferences("ddl_permission_ui", android.content.Context.MODE_PRIVATE) }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { refresh() }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { refresh() }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text("截止当天 12:00、截止前 2 小时提醒；已完成则不提醒。", style = MaterialTheme.typography.bodySmall, color = AppTheme.colors.secondaryText)
        if (!notifications) Row(verticalAlignment = Alignment.CenterVertically) {
            Text("系统通知尚未开启", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
            TextButton(onClick = {
                if (Build.VERSION.SDK_INT >= 33 && ContextCompatCompat.notificationPermissionMissing(context) && !permissionPrefs.getBoolean("asked", false)) {
                    permissionPrefs.edit().putBoolean("asked", true).apply()
                    permission.launch(Manifest.permission.POST_NOTIFICATIONS)
                } else DdlReminders.openNotificationSettings(context)
            }) { Text("开启通知") }
        }
        if (notifications && !releases) Row(verticalAlignment = Alignment.CenterVertically) {
            Text("新版本发布通知已关闭", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
            TextButton(onClick = { DdlReminders.openNotificationSettings(context) }) { Text("去开启") }
        }
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("有新版本时也会通知；不会自动下载或安装。", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
            TextButton(onClick = { scope.launch {
                val sent = kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.IO) { DdlReminders.sendTest(context) }
                testResult = if (sent) "测试通知已提交，请查看通知栏。" else "通知未开启，请先允许系统通知。"
            } }) { Text("发送测试通知") }
        }
        if (testResult.isNotEmpty()) Text(testResult, style = MaterialTheme.typography.bodySmall)
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("锁屏收不到时，请将电池/后台运行设为不受限制。", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
            TextButton(onClick = {
                runCatching { context.startActivity(android.content.Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                    android.net.Uri.parse("package:${context.packageName}"))) }
            }) { Text("后台设置") }
        }
        if (!exact) Row(verticalAlignment = Alignment.CenterVertically) {
            Text("允许准时提醒可减少系统延迟", style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
            TextButton(onClick = { DdlReminders.openExactSettings(context) }) { Text("去设置") }
        }
    }
}

private object ContextCompatCompat {
    @androidx.annotation.RequiresApi(33)
    fun notificationPermissionMissing(context: android.content.Context) = androidx.core.content.ContextCompat.checkSelfPermission(
        context, Manifest.permission.POST_NOTIFICATIONS) != android.content.pm.PackageManager.PERMISSION_GRANTED
}

@Composable
private fun DdlEditorDialog(
    onDismiss: () -> Unit,
    onPublished: () -> Unit,
    original: DdlTask? = null,
    onReload: () -> Unit = {},
) {
    val context = LocalContext.current
    val container = remember { AppGraph.require() }
    val scope = rememberCoroutineScope()
    val originalDeadline = original?.due()?.atZone(ddlZone)
    val originalDate = originalDeadline?.toLocalDate()?.toString()
    val originalTime = originalDeadline?.format(DateTimeFormatter.ofPattern("HH:mm", java.util.Locale.ROOT))
    var course by rememberSaveable { mutableStateOf(original?.courseName.orEmpty()) }
    var title by rememberSaveable { mutableStateOf(original?.title.orEmpty()) }
    var notes by rememberSaveable { mutableStateOf(original?.notes.orEmpty()) }
    var date by rememberSaveable { mutableStateOf(originalDate ?: LocalDate.now(ddlZone).toString()) }
    var time by rememberSaveable { mutableStateOf(originalTime ?: "23:59") }
    var selected by rememberSaveable {
        mutableStateOf(original?.assignees?.map { it.userId } ?: listOfNotNull(container.session.member()?.id))
    }
    var clientId by rememberSaveable { mutableStateOf(UUID.randomUUID().toString()) }
    var members by remember { mutableStateOf<List<Member>>(emptyList()) }
    var courses by remember { mutableStateOf<List<String>>(emptyList()) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var loadError by remember { mutableStateOf("") }
    var conflict by remember { mutableStateOf(false) }
    var retry by remember { mutableIntStateOf(0) }
    fun changed() { clientId = UUID.randomUUID().toString(); error = "" }
    LaunchedEffect(retry) {
        fetchResult { AuthRepository(container.api).members().filter { it.isActive } }.onSuccess {
            val activeIds = it.map { member -> member.id }.toSet()
            members = it + original?.assignees.orEmpty().filter { assignee -> assignee.userId !in activeIds }
                .map { assignee -> Member(id = assignee.userId, displayName = assignee.displayName, status = "DISABLED") }
            selected = selected.filter { id -> members.any { member -> member.id == id } }
            loadError = ""
        }.onFailure { loadError = "成员列表加载失败，请重试" }
        fetchResult {
            val repo = ScheduleRepository(container.api)
            val terms = repo.terms()
            val term = selectScheduleTerm(terms, container.session.selectedTerm(), LocalDate.now(ddlZone))
            val user = container.session.member()
            if (term != null && user != null) repo.schedule(user.id, term.id).courses.map { it.title }.distinct().sorted()
            else emptyList()
        }.onSuccess { courses = it }
    }
    AlertDialog(modifier = Modifier.dialogEntrance(), onDismissRequest = { if (!busy) onDismiss() }, title = { Text(if (original == null) "发布 DDL" else "编辑 DDL") },
        text = {
            Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedTextField(course, { course = it.take(100); changed() }, label = { Text("课程名称") }, singleLine = true, enabled = !busy, modifier = Modifier.fillMaxWidth())
                if (courses.isNotEmpty()) Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    courses.forEach { name -> SuggestionChip(onClick = { course = name; changed() }, label = { Text(name) }, enabled = !busy) }
                }
                OutlinedTextField(title, { title = it.take(200); changed() }, label = { Text("作业名称") }, enabled = !busy, modifier = Modifier.fillMaxWidth())
                OutlinedTextField(notes, { notes = it.take(4000); changed() }, label = { Text("补充说明（选填）") }, minLines = 2, maxLines = 5, enabled = !busy, modifier = Modifier.fillMaxWidth())
                Text("截止时间 · 北京时间", style = MaterialTheme.typography.labelLarge)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(onClick = {
                        val day = LocalDate.parse(date)
                        DatePickerDialog(context, { _, y, m, d -> date = LocalDate.of(y, m + 1, d).toString(); changed() }, day.year, day.monthValue - 1, day.dayOfMonth).show()
                    }, enabled = !busy, modifier = Modifier.weight(1f)) { Text(date) }
                    OutlinedButton(onClick = {
                        val clock = LocalTime.parse(time)
                        TimePickerDialog(context, { _, h, m -> time = String.format(java.util.Locale.ROOT, "%02d:%02d", h, m); changed() }, clock.hour, clock.minute, true).show()
                    }, enabled = !busy) { Text(time) }
                }
                Text("对哪些成员生效", style = MaterialTheme.typography.labelLarge)
                if (loadError.isNotEmpty()) { InlineError(loadError); TextButton(onClick = { retry++ }) { Text("重试成员列表") } }
                members.forEach { member ->
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(member.id in selected, onCheckedChange = { checked -> selected = if (checked) selected + member.id else selected - member.id; changed() }, enabled = !busy)
                        MemberAvatar(member.displayName, member.id, 28.dp, avatarMediaId = member.avatarMediaId)
                        Spacer(Modifier.width(8.dp))
                        Text(member.displayName + if (member.isActive) "" else "（已停用）")
                    }
                }
                Text("每位成员单独标记完成，仅提醒仍未完成的人。", style = MaterialTheme.typography.bodySmall, color = AppTheme.colors.secondaryText)
                InlineError(error)
                if (conflict) TextButton(enabled = !busy, onClick = {
                    busy = true
                    scope.launch {
                        try { container.ddl.refresh(); onReload() }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { error = "读取最新版本失败，请重试。" }
                        finally { busy = false }
                    }
                }) { Text("放弃本次编辑并读取最新版本") }
            }
        },
        confirmButton = {
            Button(enabled = !busy && !conflict && course.isNotBlank() && title.isNotBlank() && selected.isNotEmpty() && loadError.isEmpty() && members.isNotEmpty(), onClick = {
                val deadlineUnchanged = original != null && date == originalDate && time == originalTime
                val due = if (deadlineUnchanged) requireNotNull(original?.due())
                    else LocalDate.parse(date).atTime(LocalTime.parse(time)).atZone(ddlZone).toInstant()
                if (!deadlineUnchanged && due <= Instant.now()) { error = "新截止时间必须晚于现在"; return@Button }
                busy = true
                error = ""
                scope.launch {
                    val draft = DdlDraft(clientId, course.trim(), title.trim(), notes.trim(), due.toString(), selected)
                    try {
                        if (original == null) container.ddl.publish(draft) else container.ddl.edit(original, draft)
                        onPublished()
                    } catch (e: CancellationException) { throw e }
                    catch (e: ApiException) {
                        conflict = original != null && e.status == 409
                        error = if (conflict) "这条 DDL 已被更新。请先读取最新版本。" else e.message
                    } catch (_: Exception) { error = "操作未确认，内容已保留，可直接重试。" }
                    finally { busy = false }
                }
            }) { Text(if (busy) "保存中…" else if (original == null) "发布" else "保存") }
        },
        dismissButton = { TextButton(onClick = onDismiss, enabled = !busy) { Text("取消") } })
}
