package app.godregion.mobile.ui.screens

import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.togetherWith
import androidx.compose.ui.draw.clipToBounds
import app.godregion.mobile.ui.components.dialogEntrance
import app.godregion.mobile.ui.components.pageEnter
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.FileDownload
import androidx.compose.material.icons.outlined.Restore
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.TabRow
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import app.godregion.mobile.data.model.AvailabilityResult
import app.godregion.mobile.data.model.CourseMatch
import app.godregion.mobile.data.model.Member
import app.godregion.mobile.data.model.MemberAvailability
import app.godregion.mobile.data.model.Period
import app.godregion.mobile.data.model.ScheduleMeta
import app.godregion.mobile.data.model.StoredCourse
import app.godregion.mobile.data.model.StoredSchedule
import app.godregion.mobile.data.model.Term
import app.godregion.mobile.data.model.selectScheduleTerm
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.repo.ScheduleRepository
import app.godregion.mobile.data.repo.PreviousSchedule
import app.godregion.mobile.data.widget.ScheduleWidgetWork
import app.godregion.mobile.ui.components.AppCard
import app.godregion.mobile.ui.components.EmptyState
import app.godregion.mobile.ui.components.Fmt
import app.godregion.mobile.ui.components.InlineError
import app.godregion.mobile.ui.components.LoadingState
import app.godregion.mobile.ui.components.MemberAvatar
import app.godregion.mobile.ui.components.PageAction
import app.godregion.mobile.ui.components.PageActionMenu
import app.godregion.mobile.ui.components.Tag
import app.godregion.mobile.ui.imports.ImportWizard
import app.godregion.mobile.ui.schedule.FreeSlot
import app.godregion.mobile.ui.schedule.FreeTimeGrid
import app.godregion.mobile.ui.schedule.GridBlock
import app.godregion.mobile.ui.schedule.WeekGrid
import app.godregion.mobile.ui.schedule.assignLanes
import app.godregion.mobile.ui.schedule.buildRows
import app.godregion.mobile.ui.schedule.freeSlotsFor
import app.godregion.mobile.ui.schedule.gridDate
import app.godregion.mobile.ui.schedule.previewCourses
import app.godregion.mobile.ui.schedule.scheduleCalendar
import app.godregion.mobile.ui.schedule.mergeSlots
import app.godregion.mobile.ui.schedule.spanLabel
import app.godregion.mobile.ui.schedule.toDays
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.coroutines.launch
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.CancellationException
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.debounce
import app.godregion.mobile.data.net.AppContainer
import app.godregion.mobile.ui.components.GlassSegments

/**
 * The timetable: per-member weekly view, common free time, and the term
 * settings that drive the week numbering.
 */
class ScheduleScreenState : androidx.lifecycle.ViewModel() {
    val loading = mutableStateOf(true)
    val members = mutableStateOf<List<Member>>(emptyList())
    val terms = mutableStateOf<List<Term>>(emptyList())
    val bellSchedules = mutableStateOf<List<app.godregion.mobile.data.model.BellSchedule>>(emptyList())
    val metas = mutableStateOf<List<ScheduleMeta>>(emptyList())
    val selectedTerm = mutableStateOf<Term?>(null)
    val selectedMember = mutableStateOf<String?>(null)
    val schedule = mutableStateOf<StoredSchedule?>(null)
    val matches = mutableStateOf<List<CourseMatch>>(emptyList())
    val matchesError = mutableStateOf(false)
    val week = mutableStateOf(1)
    val tab = mutableStateOf(0)
    val error = mutableStateOf("")
    val showWeekEditor = mutableStateOf(false)
    val showImport = mutableStateOf(false)
    val scheduleLoading = mutableStateOf(false)
    internal val content = ScheduleContentCache()
    private var metadataJob: Job? = null
    private var refreshAgain = false
    private var lastMetadataAt = 0L
    private var cacheGeneration = -1L

    fun refreshMetadata(container: AppContainer, force: Boolean = false) {
        val invalidated = cacheGeneration != container.api.readGeneration
        if (invalidated) {
            cacheGeneration = container.api.readGeneration
            content.clear()
            lastMetadataAt = 0L
        }
        if (metadataJob?.isActive == true) { if (force || invalidated) refreshAgain = true; return }
        if (!force && lastMetadataAt != 0L && System.nanoTime() / 1_000_000 - lastMetadataAt < 30_000) return
        metadataJob = viewModelScope.launch {
            do {
                refreshAgain = false
                try {
                    val repo = ScheduleRepository(container.api)
                    coroutineScope {
                        val people = async { app.godregion.mobile.data.repo.AuthRepository(container.api).members().filter { it.isActive } }
                        val allTerms = async { repo.terms() }
                        val bells = async { repo.bellSchedules() }
                        members.value = people.await()
                        terms.value = allTerms.await()
                        bellSchedules.value = bells.await()
                        val t = selectScheduleTerm(terms.value, container.session.selectedTerm(), Fmt.today())
                        if (t?.id != selectedTerm.value?.id) {
                            metas.value = emptyList()
                            matches.value = emptyList()
                            matchesError.value = false
                            t?.let { week.value = currentWeek(it) }
                        }
                        selectedTerm.value = t
                        if (selectedMember.value == null || members.value.none { it.id == selectedMember.value }) {
                            selectedMember.value = container.session.member()?.id
                        }
                        if (t != null) {
                            val meta = async { repo.schedules(t.id) }
                            val shared = async { fetchResult { repo.courseMatches(t.id) } }
                            val loadedMeta = meta.await()
                            val loadedMatches = shared.await()
                            if (selectedTerm.value?.id == t.id) {
                                metas.value = loadedMeta
                                loadedMatches.onSuccess { matches.value = it }
                                matchesError.value = loadedMatches.isFailure
                            }
                        }
                    }
                    lastMetadataAt = System.nanoTime() / 1_000_000
                    error.value = ""
                } catch (e: CancellationException) { throw e }
                catch (_: Exception) { error.value = "读取课表失败，请检查网络" }
                finally { loading.value = false }
            } while (refreshAgain)
        }
    }
}

@OptIn(kotlinx.coroutines.FlowPreview::class)
@Composable
fun ScheduleScreen(
    requestedTab: Int? = null,
    requestedMemberId: String? = null,
    onTabOpened: () -> Unit = {},
    bottomContentPadding: Dp = 0.dp,
) {
    val container = remember { AppGraph.require() }
    val repo = remember { ScheduleRepository(container.api) }
    val scope = rememberCoroutineScope()
    val me = container.session.member()
    val context = LocalContext.current

    val state: ScheduleScreenState = androidx.lifecycle.viewmodel.compose.viewModel(key = "schedule-${me?.id}")
    var loading by state.loading
    var members by state.members
    var terms by state.terms
    var bellSchedules by state.bellSchedules
    var metas by state.metas
    var selectedTerm by state.selectedTerm
    var selectedMember by state.selectedMember
    var schedule by state.schedule
    var matches by state.matches
    var week by state.week
    var tab by state.tab
    LaunchedEffect(requestedTab, requestedMemberId) {
        if (requestedTab != null || requestedMemberId != null) {
            requestedMemberId?.let { memberId ->
                if (selectedMember != memberId) {
                    val preview = selectedTerm?.let { t -> state.content.peek(memberId, t.id) }
                    schedule = preview?.value
                    state.scheduleLoading.value = preview?.fresh != true
                }
                selectedMember = memberId
            }
            tab = requestedTab?.coerceIn(0, 3) ?: 0
            onTabOpened()
        }
    }
    var error by state.error
    var showWeekEditor by state.showWeekEditor
    var showImport by state.showImport
    var scheduleLoading by state.scheduleLoading
    var scheduleRetry by remember { androidx.compose.runtime.mutableIntStateOf(0) }

    LaunchedEffect(Unit) { state.refreshMetadata(container) }
    LaunchedEffect(Unit) {
        container.socket.hints.filter { it.entityType in setOf("schedule", "term", "bell_schedule", "member") }
            .debounce(250).collect {
                container.api.invalidateReads()
                state.content.clear()
                state.refreshMetadata(container, force = true)
                scheduleRetry++
            }
    }

    val expectedVersion = metas.firstOrNull { it.ownerId == selectedMember && it.termId == selectedTerm?.id }?.version
    // Warm switches use their own preview immediately; only cold or expired
    // entries need a request. Obsolete responses still cancel on selection change.
    LaunchedEffect(selectedMember, selectedTerm?.id, expectedVersion, scheduleRetry) {
        val t = selectedTerm ?: return@LaunchedEffect
        val m = selectedMember ?: return@LaunchedEffect
        val previous = state.content.peek(m, t.id)
        if (previous != null && expectedVersion != null && expectedVersion > (previous.value?.meta?.version ?: 0)) container.api.invalidateReads()
        val cached = state.content.peek(m, t.id, expectedVersion)
        if (schedule?.meta?.ownerId != m || schedule?.meta?.termId != t.id || (expectedVersion ?: 0) > (schedule?.meta?.version ?: 0)) schedule = cached?.value
        if (cached?.fresh == true) { schedule = cached.value; scheduleLoading = false; return@LaunchedEffect }
        scheduleLoading = true
        try {
            fetchResult { repo.schedule(m, t.id) }.onSuccess {
                state.content.put(m, t.id, it)
                schedule = it
            }.onFailure {
                if (it is ApiException && it.status == 404) {
                    state.content.put(m, t.id, null)
                    schedule = null
                } else error = "课表暂未更新，请检查网络"
            }
        } finally { scheduleLoading = false }
    }

    var showTermMenu by remember { mutableStateOf(false) }
    var restoreTerm by remember { mutableStateOf<Term?>(null) }
    var pendingCalendar by remember { mutableStateOf<Pair<StoredSchedule, Term>?>(null) }

    fun refreshAfterWrite() {
        state.content.clear()
        state.refreshMetadata(container, force = true)
        scheduleRetry++
        ScheduleWidgetWork.request(context, force = true)
    }

    val saveCalendar = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("text/calendar")) { uri ->
        val export = pendingCalendar
        pendingCalendar = null
        if (uri == null || export == null) return@rememberLauncherForActivityResult
        scope.launch {
            val result = fetchResult {
                withContext(Dispatchers.IO) {
                    val calendar = scheduleCalendar(export.first, export.second)
                        ?: error("本学期没有可导出的课程")
                    val output = context.contentResolver.openOutputStream(uri) ?: error("无法打开文件")
                    output.use { it.write(calendar.toByteArray(Charsets.UTF_8)) }
                }
            }
            Toast.makeText(context, if (result.isSuccess) "课表日历已保存" else "保存课表日历失败", Toast.LENGTH_SHORT).show()
        }
    }

    if (showImport) {
        Box(Modifier.fillMaxSize().padding(bottom = bottomContentPadding)) {
            ImportWizard(
                onClose = { showImport = false },
                onImported = {
                    showImport = false
                    refreshAfterWrite()
                },
            )
        }
        return
    }

    val actionTerm = selectedTerm?.takeIf { me != null && selectedMember == me.id }
    val ownSchedule = schedule?.takeIf { it.meta.ownerId == me?.id && it.meta.termId == actionTerm?.id }
    val actions = buildList {
        add(PageAction("导入课表", Icons.Outlined.Add) { showImport = true })
        if (selectedTerm != null) {
            add(PageAction("学期设置", Icons.Outlined.Settings) { showWeekEditor = true })
        }
        if (actionTerm != null) {
            add(PageAction("恢复上一版课表", Icons.Outlined.Restore) { restoreTerm = actionTerm })
            add(PageAction(
                "导出课表日历 (.ics)", Icons.Outlined.FileDownload,
                enabled = ownSchedule?.courses?.any { it.meetings.isNotEmpty() } == true && pendingCalendar == null,
            ) {
                if (ownSchedule != null) {
                    pendingCalendar = ownSchedule to actionTerm
                    saveCalendar.launch("课表-${actionTerm.startMonday}.ics")
                }
            })
        }
    }
    PageActionMenu(
        title = "课表操作",
        actions = actions,
    ) { backdropModifier, actionButton ->
        Surface(color = MaterialTheme.colorScheme.background, modifier = Modifier.fillMaxSize().then(backdropModifier)) {
            Column(Modifier.fillMaxSize()) {
                if (loading) {
                    LoadingState("正在读取课表…")
                    return@Column
                }

                Column(Modifier.padding(horizontal = Spacing.page, vertical = Spacing.md)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text("课表", Modifier.weight(1f), style = MaterialTheme.typography.headlineMedium)
                        actionButton()
                    }

                    Box {
                        Text(
                            (selectedTerm?.label ?: "尚未配置学期") + if (terms.isNotEmpty()) " ▾" else "",
                            modifier = Modifier.fillMaxWidth().clickable(enabled = terms.isNotEmpty()) { showTermMenu = true }.padding(vertical = 4.dp),
                            style = MaterialTheme.typography.bodyMedium,
                            color = AppTheme.colors.secondaryText,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        DropdownMenu(expanded = showTermMenu, onDismissRequest = { showTermMenu = false }) {
                            val choices = listOf(null) + terms
                            choices.forEach { choice ->
                                DropdownMenuItem(
                                    text = { Text(choice?.label ?: "自动选择当前学期") },
                                    onClick = {
                                        showTermMenu = false
                                        container.session.saveSelectedTerm(choice?.id)
                                        val next = selectScheduleTerm(terms, choice?.id, Fmt.today())
                                        if (next?.id != selectedTerm?.id) {
                                            selectedTerm = next
                                            week = next?.let(::currentWeek) ?: 1
                                            metas = emptyList()
                                            matches = emptyList()
                                            state.matchesError.value = false
                                            schedule = null
                                            scheduleLoading = true
                                            state.refreshMetadata(container, force = true)
                                        }
                                    },
                                )
                            }
                        }
                    }

                    Spacer(Modifier.height(Spacing.sm))
                    val labels = listOf("周视图", "日列表", "共同空闲", "共同课程")
                    val labelStyle = MaterialTheme.typography.labelLarge
                    val measurer = rememberTextMeasurer()
                    BoxWithConstraints {
                        val widestLabel = with(LocalDensity.current) {
                            labels.maxOf { measurer.measure(it, style = labelStyle, maxLines = 1).size.width }.toDp()
                        }
                        val columns = if ((widestLabel + 8.dp) * labels.size + 8.dp <= maxWidth) labels.size else 2
                        GlassSegments(labels, tab, { tab = it }, columns = columns)
                    }
                }

                if (error.isNotEmpty()) Row(Modifier.padding(horizontal = Spacing.page), verticalAlignment = Alignment.CenterVertically) {
                    InlineError(error, Modifier.weight(1f))
                    TextButton(onClick = {
                        container.api.invalidateReads()
                        state.content.clear()
                        state.refreshMetadata(container, force = true)
                        scheduleRetry++
                    }) { Text("重试") }
                }

                AnimatedContent(
                    targetState = tab,
                    modifier = Modifier.weight(1f).fillMaxWidth().clipToBounds(),
                    transitionSpec = { pageEnter(forward = targetState > initialState) togetherWith ExitTransition.None },
                    label = "schedule view",
                ) { view ->
                    when (view) {
                        0 -> WeekView(
                            members = members,
                            metas = metas,
                            selectedMember = selectedMember,
                            onSelectMember = { id ->
                                selectedMember = id
                                val preview = selectedTerm?.let { t -> state.content.peek(id, t.id, metas.firstOrNull { it.ownerId == id && it.termId == t.id }?.version) }
                                schedule = preview?.value
                                scheduleLoading = preview?.fresh != true
                            },
                            selectedTerm = selectedTerm,
                            week = week,
                            onWeekChange = { week = it },
                            schedule = schedule,
                            loading = scheduleLoading,
                            bellSchedules = bellSchedules,
                            onImport = { showImport = true },
                            onShowList = { tab = 1 },
                            bottomContentPadding = bottomContentPadding,
                        )
                        1 -> DayListView(
                            members = members,
                            selectedMember = selectedMember,
                            selectedTerm = selectedTerm,
                            week = week,
                            schedule = schedule,
                            loading = scheduleLoading,
                            onImport = { showImport = true },
                            bottomContentPadding = bottomContentPadding,
                        )
                        2 -> AvailabilityView(
                            repo = repo,
                            term = selectedTerm,
                            members = members,
                            bellSchedules = bellSchedules,
                            scheduleVersions = metas.map { it.ownerId to it.version },
                            week = week,
                            onWeekChange = { week = it },
                            bottomContentPadding = bottomContentPadding,
                        )
                        else -> if (state.matchesError.value && matches.isEmpty()) {
                            Row(Modifier.padding(horizontal = Spacing.page), verticalAlignment = Alignment.CenterVertically) {
                                InlineError("共同课程暂时无法读取", Modifier.weight(1f))
                                TextButton(onClick = {
                                    container.api.invalidateReads()
                                    state.refreshMetadata(container, force = true)
                                }) { Text("重试") }
                            }
                        } else MatchesView(matches, members, metas, bottomContentPadding)
                    }
                }
            }
        }
    }

    restoreTerm?.let { term ->
        RestoreScheduleDialog(term, repo, onDismiss = { restoreTerm = null }, onRestored = {
            restoreTerm = null
            refreshAfterWrite()
            Toast.makeText(context, "已恢复上一版课表", Toast.LENGTH_SHORT).show()
        })
    }

    if (showWeekEditor && selectedTerm != null) {
        WeekEditorDialog(
            term = selectedTerm!!,
            repo = repo,
            isOwner = me?.isOwner == true,
            onDismiss = { showWeekEditor = false },
            onSaved = { updated ->
                state.content.clear()
                selectedTerm = updated
                terms = terms.map { if (it.id == updated.id) updated else it }
                week = week.coerceIn(1, updated.weekCount)
                showWeekEditor = false
                scope.launch {
                    // A shorter term can invalidate the view; reload so the grid
                    // reflects what the server actually stores.
                    schedule = runCatching { repo.schedule(selectedMember ?: return@launch, updated.id) }.getOrNull()
                }
            },
        )
    }
}

/**
 * Term settings, including the teaching week count.
 *
 * The count is adjustable because it cannot be derived from the timetable: the
 * data only shows which weeks courses use, so the real length has to come from
 * the person who knows. Shrinking below weeks already in use is refused by the
 * server unless explicitly acknowledged, and the reason is shown here.
 */
@Composable
private fun RestoreScheduleDialog(
    term: Term,
    repo: ScheduleRepository,
    onDismiss: () -> Unit,
    onRestored: () -> Unit,
) {
    var previous by remember(term.id) { mutableStateOf<PreviousSchedule?>(null) }
    var loading by remember(term.id) { mutableStateOf(true) }
    var busy by remember(term.id) { mutableStateOf(false) }
    var error by remember(term.id) { mutableStateOf("") }
    var retry by remember(term.id) { mutableStateOf(0) }
    val scope = rememberCoroutineScope()

    LaunchedEffect(term.id, retry) {
        loading = true
        previous = null
        fetchResult { repo.previousSchedule(term.id) }.onSuccess { previous = it; error = "" }
            .onFailure { error = if (it is ApiException && it.status == 404) "没有可恢复的上一版课表。"
                else "暂时无法读取上一版课表，请重试。" }
        loading = false
    }
    AlertDialog(
        modifier = Modifier.dialogEntrance(),
        onDismissRequest = { if (!busy) onDismiss() },
        title = { Text("恢复上一版课表") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                if (loading) Text("正在读取上一版课表…")
                val revision = previous
                if (revision != null) {
                    val courses = remember(revision) { previewCourses(revision.courses, revision.periods).values.sortedBy { it.title } }
                    Text("${term.label} · ${Fmt.isoTime(revision.savedAt)} · ${courses.size} 门课")
                    if (revision.legacy) Text("旧快照只有课程和节次，以下时间按现有模板推算。恢复后请核对课表。")
                    LazyColumn(Modifier.heightIn(max = 300.dp), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        items(courses) { course ->
                            Text(course.title, style = MaterialTheme.typography.titleSmall)
                            if (course.details.isNotBlank()) Text(course.details, style = MaterialTheme.typography.bodySmall)
                        }
                    }
                }
                if (error.isNotEmpty()) {
                    InlineError(error)
                    if (previous == null && !loading) TextButton(onClick = { retry++ }) { Text("重新读取") }
                }
            }
        },
        confirmButton = {
            Button(enabled = previous != null && !busy && !loading, onClick = {
                val revision = previous ?: return@Button
                busy = true
                error = ""
                scope.launch {
                    try { repo.restoreSchedule(term.id, revision); onRestored() }
                    catch (e: CancellationException) { throw e }
                    catch (e: ApiException) {
                        error = e.message
                        if (e.status == 412) previous = null
                    } catch (_: Exception) {
                        previous = null
                        error = "恢复结果未确认，请重新读取核对。"
                    } finally { busy = false }
                }
            }) { Text(if (busy) "恢复中…" else "确认恢复") }
        },
        dismissButton = { TextButton(enabled = !busy, onClick = onDismiss) { Text("取消") } },
    )
}

@Composable
private fun WeekEditorDialog(
    term: Term,
    repo: ScheduleRepository,
    isOwner: Boolean,
    onDismiss: () -> Unit,
    onSaved: (Term) -> Unit,
) {
    val scope = rememberCoroutineScope()
    var weeks by remember { mutableStateOf(term.weekCount.toString()) }
    var usage by remember { mutableStateOf<app.godregion.mobile.data.model.TermUsage?>(null) }
    var allowShrink by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }

    LaunchedEffect(term.id) {
        usage = runCatching { repo.termUsage(term.id) }.getOrNull()
    }

    val parsed = weeks.toIntOrNull()
    val tooLow = usage != null && parsed != null && usage!!.maxWeekUsed > 0 && parsed < usage!!.maxWeekUsed

    AlertDialog(
        modifier = Modifier.dialogEntrance(),
        onDismissRequest = onDismiss,
        title = { Text("学期设置") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                Text(term.label, style = MaterialTheme.typography.bodyMedium)
                Text(
                    "第一教学周周一：${term.startMonday}",
                    style = MaterialTheme.typography.bodyMedium,
                    color = AppTheme.colors.secondaryText,
                )
                OutlinedTextField(
                    value = weeks,
                    onValueChange = { weeks = it.filter { c -> c.isDigit() }.take(2) },
                    label = { Text("教学周数") },
                    singleLine = true,
                    enabled = isOwner,
                    supportingText = {
                        val u = usage
                        Text(
                            when {
                                u == null -> "用于计算周次与课程实例"
                                u.maxWeekUsed > 0 -> "已导入课表最多用到第 ${u.maxWeekUsed} 周"
                                else -> "尚未导入课表，可自由调整"
                            },
                        )
                    },
                    modifier = Modifier.fillMaxWidth(),
                )
                if (!isOwner) {
                    Text(
                        "只有房东可以修改学期设置",
                        style = MaterialTheme.typography.labelSmall,
                        color = AppTheme.colors.secondaryText,
                    )
                }
                if (tooLow) {
                    // Explain the consequence rather than just blocking.
                    Text(
                        "缩短到 $parsed 周会让已导入课表中第 ${usage!!.maxWeekUsed} 周的课程失效，需要重新导入。",
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.error,
                    )
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        androidx.compose.material3.Checkbox(
                            checked = allowShrink,
                            onCheckedChange = { allowShrink = it },
                        )
                        Text("我确认，稍后重新导入课表", style = MaterialTheme.typography.bodyMedium)
                    }
                }
                InlineError(error)
            }
        },
        confirmButton = {
            Button(
                enabled = isOwner && !busy && parsed != null && parsed in 1..60 && (!tooLow || allowShrink),
                onClick = {
                    busy = true
                    error = ""
                    scope.launch {
                        try {
                            val updated = repo.updateTerm(
                                termId = term.id,
                                weekCount = parsed,
                                startMonday = null,
                                label = null,
                                allowBelowUsed = allowShrink,
                                expectedVersion = term.version,
                            )
                            busy = false
                            onSaved(updated)
                        } catch (e: ApiException) {
                            busy = false
                            error = e.message
                        } catch (e: CancellationException) { throw e } catch (e: Exception) {
                            busy = false
                            error = "保存失败，请稍后重试"
                        }
                    }
                },
            ) { Text(if (busy) "保存中…" else "保存") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("取消") } },
    )
}

/**
 * The weekly grid: the default view.
 *
 * It is the default because a timetable is a shape, and the shape is the point —
 * seeing that Tuesday is full and Friday afternoon is free is what the screen is
 * for. A list makes the reader rebuild that in their head.
 */
@Composable
private fun WeekView(
    members: List<Member>,
    metas: List<ScheduleMeta>,
    selectedMember: String?,
    onSelectMember: (String) -> Unit,
    selectedTerm: Term?,
    week: Int,
    onWeekChange: (Int) -> Unit,
    schedule: StoredSchedule?,
    loading: Boolean,
    bellSchedules: List<app.godregion.mobile.data.model.BellSchedule>,
    onImport: () -> Unit,
    onShowList: () -> Unit,
    bottomContentPadding: Dp,
) {
    var detail by remember { mutableStateOf<GridBlock?>(null) }

    BoxWithConstraints(Modifier.fillMaxSize()) {
        // A short viewport — landscape, or a very large font — can leave less
        // room than the member strip and week stepper above the grid need. The
        // grid then received zero height and the timetable was simply
        // unreachable. In that case the page scrolls and the grid is given its
        // natural height, so every period stays reachable.
        //
        // In a tall viewport, the grid scrolls with its date row pinned.
        val compact = maxHeight - bottomContentPadding < 520.dp

        Column(
            Modifier.fillMaxSize().then(
                if (compact) Modifier.verticalScroll(rememberScrollState()) else Modifier,
            ),
        ) {
            MemberStrip(members, metas, selectedMember, onSelectMember)

            if (selectedTerm != null) {
                WeekStepper(term = selectedTerm, week = week, onWeekChange = onWeekChange)
            }

            val s = schedule
            if (loading && s == null) { LoadingState("正在读取课表…"); return@Column }
            if (s == null || s.courses.isEmpty()) {
                EmptyState(
                    title = "还没有课表",
                    detail = "导入或手工录入课表后，这里会显示每周课程；四人可以互相查看。",
                    actionLabel = "导入课表",
                    onAction = onImport,
                )
                return@Column
            }

            // Slots are merged before placement so a course published twice with
            // different week sets is one block rather than an apparent clash.
            val merged = remember(s.courses) { mergeSlots(s.courses) }
            val blocks = remember(merged, week) { assignLanes(merged, week) }
            val periods = bellSchedules.firstOrNull()?.periods.orEmpty()
            val rows = remember(periods, blocks) { buildRows(periods, blocks) }
            val days = remember(blocks, selectedTerm, week) { toDays(blocks, selectedTerm, week) }

            // A member whose timetable does not cover this week is told so,
            // instead of being shown an empty grid that looks like a free week.
            val anyThisWeek = blocks.any { it.inWeek }
            if (!anyThisWeek && selectedTerm != null) {
                Text(
                    "第 $week 周没有课程；课表覆盖第 ${s.courses.flatMap { c -> c.meetings }.flatMap { it.weeks }.distinct().sorted().let { Fmt.weeks(it) }} 周。",
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                    modifier = Modifier.padding(horizontal = Spacing.page, vertical = Spacing.sm),
                )
            }

            WeekGrid(
                rows = rows,
                days = days,
                week = week,
                onBlockClick = { detail = it },
                modifier = if (compact) Modifier.fillMaxWidth() else Modifier.weight(1f),
                bottomContentPadding = bottomContentPadding,
            )
        }
    }

    detail?.let { block ->
        CourseDetailSheet(
            block = block,
            term = selectedTerm,
            week = week,
            onDismiss = { detail = null },
            onShowList = {
                detail = null
                onShowList()
            },
        )
    }
}

/** Member selector, so switching people keeps the same week. */
@Composable
private fun MemberStrip(
    members: List<Member>,
    metas: List<ScheduleMeta>,
    selectedMember: String?,
    onSelectMember: (String) -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .padding(horizontal = Spacing.page),
        horizontalArrangement = Arrangement.spacedBy(Spacing.sm),
    ) {
        members.forEach { m ->
            val meta = metas.firstOrNull { it.ownerId == m.id }
            FilterChip(
                selected = m.id == selectedMember,
                onClick = { onSelectMember(m.id) },
                label = {
                    Text(if (meta == null || meta.id.isEmpty()) "${m.displayName}（未导入）" else m.displayName)
                },
            )
        }
    }
}

/**
 * Week stepper with a jump back to the current week.
 *
 * The "今天" action appears only when the displayed week is not the current one,
 * so the common case is not cluttered by a button that would do nothing.
 */
@Composable
private fun WeekStepper(term: Term, week: Int, onWeekChange: (Int) -> Unit) {
    val current = currentWeek(term)
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = Spacing.page, vertical = Spacing.sm),
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        // The arrows are punctuation: spoken aloud they are a stray glyph with no
        // meaning. Each button names the move it performs instead, and the two
        // ends of the term disable rather than silently doing nothing.
        TextButton(
            onClick = { onWeekChange(week - 1) },
            enabled = week > 1,
            modifier = Modifier.semantics { contentDescription = "上一周" },
        ) { Text("‹") }
        AnimatedContent(
            targetState = week,
            transitionSpec = { pageEnter(forward = targetState > initialState) togetherWith ExitTransition.None },
            label = "schedule week number",
        ) { displayWeek ->
            Text("第 $displayWeek 周 / 共 ${term.weekCount} 周", style = MaterialTheme.typography.titleMedium)
        }
        TextButton(
            onClick = { onWeekChange(week + 1) },
            enabled = week < term.weekCount,
            modifier = Modifier.semantics { contentDescription = "下一周" },
        ) { Text("›") }
        if (week != current) {
            TextButton(onClick = { onWeekChange(current) }) { Text("今天") }
        }
    }
}

/**
 * Details for one block.
 *
 * Everything the grid cannot show is collected here rather than crammed into a
 * cell: full title, time, periods, weeks, teacher, campus and room.
 */
@Composable
private fun CourseDetailSheet(
    block: GridBlock,
    term: Term?,
    week: Int,
    onDismiss: () -> Unit,
    onShowList: () -> Unit,
) {
    val course = block.course
    val date = gridDate(term, week, block.weekday)
    androidx.compose.material3.AlertDialog(
        modifier = Modifier.dialogEntrance(),
        onDismissRequest = onDismiss,
        title = { Text(course.title) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                Text(
                    listOfNotNull(
                        date?.let { "${Fmt.dateWithWeekday(it)} · 第 $week 周" },
                        "${Fmt.weekdayFull(block.weekday)} 第 ${block.startPeriod}-${block.endPeriod} 节",
                        spanLabel(block),
                    ).joinToString("\n"),
                    style = MaterialTheme.typography.bodyMedium,
                )
                if (block.location.isNotBlank()) {
                    Text("地点：${block.location}", style = MaterialTheme.typography.bodyMedium)
                }
                if (course.teacher.isNotBlank()) {
                    Text("教师：${course.teacher}", style = MaterialTheme.typography.bodyMedium)
                }
                if (course.campus.isNotBlank()) {
                    Text("校区：${course.campus}", style = MaterialTheme.typography.bodyMedium)
                }
                Text("周次：${Fmt.weeks(block.weeks)}", style = MaterialTheme.typography.bodyMedium)
                val code = listOfNotNull(
                    course.courseCode.takeIf { it.isNotBlank() }?.let { "课程代码 $it" },
                    course.sectionCode.takeIf { it.isNotBlank() }?.let { "教学班 $it" },
                ).joinToString(" · ")
                if (code.isNotEmpty()) {
                    Text(code, style = MaterialTheme.typography.labelSmall,
                        color = AppTheme.colors.secondaryText)
                }
                if (!block.inWeek) {
                    Text(
                        "这一周没有安排（该课程在上面的周次内上课）",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.error,
                    )
                }
            }
        },
        confirmButton = { TextButton(onClick = onDismiss) { Text("关闭") } },
        dismissButton = { TextButton(onClick = onShowList) { Text("按天查看") } },
    )
}

/**
 * The same week as a list, one weekday at a time.
 *
 * Kept as an explicit alternative rather than a hidden fallback: it is the
 * better shape for a screen reader and for very large text, where a dense grid
 * cannot be read reliably.
 */
@Composable
private fun DayListView(
    members: List<Member>,
    selectedMember: String?,
    selectedTerm: Term?,
    week: Int,
    schedule: StoredSchedule?,
    loading: Boolean,
    onImport: () -> Unit,
    bottomContentPadding: Dp,
) {
    Column(Modifier.fillMaxSize()) {
        val name = members.firstOrNull { it.id == selectedMember }?.displayName ?: "本人"
        Text(
            "$name · 第 $week 周",
            style = MaterialTheme.typography.titleMedium,
            modifier = Modifier.padding(horizontal = Spacing.page),
        )
        Spacer(Modifier.height(Spacing.sm))

        val s = schedule
        if (loading && s == null) { LoadingState("正在读取课表…"); return }
        if (s == null || s.courses.isEmpty()) {
            EmptyState(
                title = "还没有课表",
                detail = "导入或手工录入课表后，这里会按天列出课程。",
                actionLabel = "导入课表",
                onAction = onImport,
            )
            return
        }

        val merged = remember(s.courses) { mergeSlots(s.courses) }
        val blocks = remember(merged, week) {
            assignLanes(merged, week).filter { it.inWeek }.sortedWith(compareBy({ it.weekday }, { it.startPeriod }))
        }

        if (blocks.isEmpty()) {
            EmptyState(
                title = "第 $week 周没有课",
                detail = "可能这一周确实无课，也可能课表未覆盖该周。",
            )
            return
        }

        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = androidx.compose.foundation.layout.PaddingValues(
                start = Spacing.page, end = Spacing.page, bottom = Spacing.xl + bottomContentPadding,
            ),
            verticalArrangement = Arrangement.spacedBy(Spacing.sm),
        ) {
            blocks.groupBy { it.weekday }.forEach { (weekday, entries) ->
                item {
                    Text(
                        Fmt.weekdayFull(weekday),
                        style = MaterialTheme.typography.titleLarge,
                        modifier = Modifier.padding(top = Spacing.sm),
                    )
                }
                items(entries, key = { "${it.course.id}-${it.startPeriod}-${it.location}" }) { block ->
                    CourseRow(block)
                }
            }
        }
    }
}

@Composable
private fun CourseRow(block: GridBlock) {
    AppCard {
        Row(verticalAlignment = Alignment.CenterVertically) {
            // Time column, fixed width so rows align like a timetable.
            Column(Modifier.width(64.dp)) {
                Text(Fmt.minutes(block.startMinute), style = MaterialTheme.typography.labelLarge)
                Text(
                    Fmt.minutes(block.endMinute),
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                )
            }
            Spacer(Modifier.width(Spacing.md))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(block.course.title, style = MaterialTheme.typography.titleMedium)
                Text(
                    listOfNotNull(
                        block.course.teacher.takeIf { it.isNotBlank() },
                        block.location.takeIf { it.isNotBlank() },
                    ).joinToString(" · "),
                    style = MaterialTheme.typography.bodyMedium,
                    color = AppTheme.colors.secondaryText,
                )
                Text(
                    "第 ${block.startPeriod}-${block.endPeriod} 节 · ${Fmt.weeks(block.weeks)} 周",
                    style = MaterialTheme.typography.labelSmall,
                    color = AppTheme.colors.secondaryText,
                )
            }
        }
    }
}

/**
 * Shared free time, drawn on the same week grid as the timetable.
 *
 * The page used to list one day's windows at a time, which answered "when are we
 * free today" but not "when are we free this week" — the question the four of
 * them actually ask when they want to eat together. Laying the windows out on
 * the timetable's own grid answers both at once, and the answer is comparable
 * with the courses above it.
 *
 * The week is fetched as seven day-queries: the availability endpoint is
 * per-date by design (it takes a date, a window and a minimum duration), and
 * seven small parallel requests stay well inside what the app already does.
 */
@Composable
private fun AvailabilityView(
    repo: ScheduleRepository,
    term: Term?,
    members: List<Member>,
    bellSchedules: List<app.godregion.mobile.data.model.BellSchedule>,
    scheduleVersions: List<Pair<String, Int>>,
    week: Int,
    onWeekChange: (Int) -> Unit,
    bottomContentPadding: Dp,
) {
    val activeMembers = members.filter { it.isActive }
    val periods = bellSchedules.firstOrNull()?.periods.orEmpty()
    val rows = remember(periods) { buildRows(periods, emptyList()) }
    val days = remember(term, week) { toDays(emptyList(), term, week) }

    // Query context owns the result. Switching week/term/people never reuses
    // another week's slots, and a new template recomputes minute positions.
    val queryKey = listOf(term?.id, term?.version, week, activeMembers.map { it.id }, periods, scheduleVersions)
    var loaded by remember(queryKey) { mutableStateOf<Map<Int, AvailabilityResult>>(emptyMap()) }
    var busy by remember(queryKey) { mutableStateOf(true) }
    var retry by remember(queryKey) { mutableStateOf(0) }
    val complete = loaded.size == 7 && loaded.values.all { it.complete }
    val missing = loaded.values.flatMap { it.missingMembers }.distinctBy { it.userId }
    val slots = remember(loaded, rows) { loaded.mapValues { (day, result) ->
        freeSlotsFor(day, if (result.complete) result.confirmedSlots else result.partialSlots, rows)
    } }
    val error = if (!busy && loaded.size < 7)
        if (loaded.isEmpty()) "共同空闲加载失败，请重试"
        else "${7 - loaded.size} 天未能加载，空白日期不代表有空" else ""

    LaunchedEffect(queryKey, retry) {
        val t = term
        if (t == null || activeMembers.size < 2 || periods.isEmpty()) { busy = false; return@LaunchedEffect }
        // Wait for this term's metadata to avoid fetching the week twice when switching terms.
        if (scheduleVersions.isEmpty()) return@LaunchedEffect
        busy = true
        try {
            loaded = loadWeekDays(loaded) { weekday ->
                val date = requireNotNull(gridDate(t, week, weekday))
                repo.availability(activeMembers.map { it.id }, date.toString(), t.id)
            }
        } finally { busy = false }
    }

    Column(Modifier.fillMaxSize()) {
        if (term == null) {
            EmptyState("尚未配置学期", "配置学期后才能查看共同空闲。")
            return@Column
        }
        if (activeMembers.size < 2) {
            EmptyState(
                title = "还差一份课表",
                detail = "至少两位成员加入后，才能算出四人共同空闲的时间。",
                )
            return@Column
        }
        if (periods.isEmpty()) {
            EmptyState(
                title = "还没有节次模板",
                detail = "共同空闲要画在课表的行上，先设置节次模板才能按时间显示。",
            )
            return@Column
        }

        WeekStepper(term = term, week = week, onWeekChange = onWeekChange)

        when {
            busy -> LoadingState("正在计算…")
            error.isNotEmpty() && loaded.isEmpty() -> Row(
                Modifier.padding(horizontal = Spacing.page),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                InlineError(error, Modifier.weight(1f))
                TextButton(onClick = { retry++ }) { Text("重试") }
            }

            else -> {
                if (error.isNotEmpty()) Row(
                    Modifier.padding(horizontal = Spacing.page),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    InlineError(error, Modifier.weight(1f))
                    TextButton(onClick = { retry++ }) { Text("重试失败日期") }
                }
                // Say whose timetable is missing instead of quietly presenting a
                // partial answer as a full one: a dimmer block is a weaker
                // claim, and the reason belongs next to it.
                Row(
                    modifier = Modifier.padding(horizontal = Spacing.page, vertical = Spacing.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(
                        Modifier
                            .size(12.dp)
                            .clip(RoundedCornerShape(3.dp))
                            .background(
                                if (complete) AppTheme.colors.freeBlock
                                else AppTheme.colors.freeBlock.copy(alpha = 0.45f),
                            ),
                    )
                    Spacer(Modifier.width(6.dp))
                    Text(
                        if (complete) "${activeMembers.size} 人共同无课时间"
                        else if (missing.isNotEmpty()) "共同无课（部分成员课表未知 · 仅供参考）"
                        else "共同无课（部分日期未加载 · 仅供参考）",
                        style = MaterialTheme.typography.labelMedium,
                        color = AppTheme.colors.secondaryText,
                    )
                }
                if (!complete && missing.isNotEmpty()) {
                    Text(
                        missing.joinToString("、") { m ->
                            val name = members.firstOrNull { it.id == m.userId }?.displayName ?: "某人"
                            "$name（${reasonText(m.reason)}）"
                        },
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.error,
                        modifier = Modifier.padding(horizontal = Spacing.page),
                    )
                }
                BoxWithConstraints {
                    // Same adaptation as the course grid: a short viewport takes
                    // the grid's natural height and scrolls the page, so every
                    // period stays reachable in landscape.
                    val compact = maxHeight - bottomContentPadding < 520.dp
                    Column(
                        Modifier.fillMaxSize().then(
                            if (compact) Modifier.verticalScroll(rememberScrollState()) else Modifier,
                        ),
                    ) {
                        FreeTimeGrid(
                            rows = rows,
                            days = days,
                            week = week,
                            slotsByWeekday = slots,
                            partial = !complete,
                            modifier = if (compact) Modifier.fillMaxWidth() else Modifier.weight(1f),
                            bottomContentPadding = bottomContentPadding,
                        )
                    }
                }
            }
        }
    }
}

private fun reasonText(reason: String): String = when (reason) {
    "NO_SCHEDULE" -> "未导入"
    "TERM_NOT_COVERED" -> "学期未覆盖"
    "UNCONFIRMED" -> "未确认"
    else -> "数据不足"
}

@Composable
private fun MatchesView(
    matches: List<CourseMatch>,
    members: List<Member>,
    metas: List<ScheduleMeta>,
    bottomContentPadding: Dp,
) {
    // A match is shown only when at least two of its members are still visible.
    // The server computes matches from every timetable it holds, which includes
    // accounts that have been hidden since — and a "common course" whose other
    // member cannot be named is not a common course.
    val visible = matches.mapNotNull { m ->
        val shared = matchingMembers(m.memberIds, members)
        if (shared.size >= 2) Triple(m, shared, m.courseIds.joinToString() + "|" + m.title) else null
    }
    if (visible.isEmpty()) {
        EmptyState(
            title = "没有发现共同课程",
            detail = "四人课表中课程代码与教学班一致的课程会显示在这里。",
        )
        return
    }
    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = androidx.compose.foundation.layout.PaddingValues(
            start = Spacing.page, end = Spacing.page, bottom = Spacing.xl + bottomContentPadding,
        ),
        verticalArrangement = Arrangement.spacedBy(Spacing.sm),
    ) {
        items(visible, key = { it.third }) { (m, shared, _) ->
            AppCard {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        // Reserve the full remaining width for title + avatars;
                        // the trailing level tag always ends at the card edge.
                        Row(
                            modifier = Modifier.weight(1f),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            // The name leads, and the people in it follow it: a match
                            // of two and a match of four are different facts, and the
                            // count alone would not say who.
                            Text(
                                m.title,
                                style = MaterialTheme.typography.titleMedium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            Spacer(Modifier.width(6.dp))
                            Row(horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                                shared.forEach { member ->
                                    MemberAvatar(
                                        name = member.displayName,
                                        seed = member.id,
                                        size = 22.dp,
                                        avatarMediaId = member.avatarMediaId,
                                        // Beside each other with no names, so each
                                        // avatar has to carry its own label.
                                        contentDescription = member.displayName,
                                    )
                                }
                            }
                        }
                        Spacer(Modifier.width(8.dp))
                        Tag(
                            text = levelLabel(m.level),
                            container = if (m.level == "CONFIRMED")
                                MaterialTheme.colorScheme.primaryContainer
                            else MaterialTheme.colorScheme.surfaceVariant,
                        )
                    }
                    Text(
                        m.evidence.firstOrNull() ?: "",
                        style = MaterialTheme.typography.bodyMedium,
                        color = AppTheme.colors.secondaryText,
                    )
                }
            }
        }
    }
}

private fun levelLabel(level: String): String = when (level) {
    "CONFIRMED" -> "同班"
    "SAME_COURSE" -> "同课程"
    "PROBABLE" -> "可能同班"
    else -> "仅重名"
}

/** Current teaching week, or 1 when outside the term. */
private fun currentWeek(term: Term): Int {
    val start = runCatching { java.time.LocalDate.parse(term.startMonday) }.getOrNull() ?: return 1
    val days = java.time.temporal.ChronoUnit.DAYS.between(start, Fmt.today())
    if (days < 0) return 1
    return ((days / 7).toInt() + 1).coerceIn(1, term.weekCount)
}
