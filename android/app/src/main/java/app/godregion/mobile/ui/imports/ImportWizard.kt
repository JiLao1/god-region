package app.godregion.mobile.ui.imports

import android.webkit.WebView
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.togetherWith
import androidx.compose.ui.draw.clipToBounds
import app.godregion.mobile.ui.components.PageMotionMillis
import app.godregion.mobile.ui.components.pageEnter
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowBack
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import app.godregion.mobile.data.model.BellSchedule
import app.godregion.mobile.data.model.Period
import app.godregion.mobile.data.model.Term
import app.godregion.mobile.data.model.StoredSchedule
import app.godregion.mobile.data.model.selectScheduleTerm
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.repo.ScheduleRepository
import app.godregion.mobile.data.repo.UploadCourse
import app.godregion.mobile.data.repo.UploadMeeting
import app.godregion.mobile.data.tongji.AdapterCourse
import app.godregion.mobile.data.tongji.ExtractionScript
import app.godregion.mobile.data.tongji.PageFingerprint
import app.godregion.mobile.data.tongji.PageUnrecognisedException
import app.godregion.mobile.data.tongji.SchoolWebPolicy
import app.godregion.mobile.data.tongji.TongjiAdapter
import app.godregion.mobile.ui.components.AppCard
import app.godregion.mobile.ui.components.EmptyState
import app.godregion.mobile.ui.components.Fmt
import app.godregion.mobile.ui.components.InlineError
import app.godregion.mobile.ui.components.LoadingState
import app.godregion.mobile.ui.components.SectionTitle
import app.godregion.mobile.ui.components.Tag
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import app.godregion.mobile.ui.schedule.ScheduleDiff
import app.godregion.mobile.ui.schedule.compareSchedule
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject

/** The steps of the import, in order. */
private data class ImportBaseline(val termId: String, val schedule: StoredSchedule?)

private enum class Step(val label: String) {
    SOURCE("选择来源"),
    READ("登录并读取"),
    REVIEW("核对"),
    PREVIEW("预览"),
    DONE("完成"),
}

/**
 * The timetable import wizard.
 *
 * The main path is: open the school page in a restricted browser, log in by
 * hand, press read, then check and confirm. The school password and session stay
 * on the phone; only normalised course fields are ever sent to the server.
 *
 * A manual path exists for when the page cannot be read. It is presented as a
 * real alternative rather than a hidden fallback, because a user whose import
 * fails needs somewhere to go.
 */
@Composable
fun ImportWizard(
    onClose: () -> Unit,
    onImported: () -> Unit,
) {
    val container = remember { AppGraph.require() }
    val repo = remember { ScheduleRepository(container.api) }

    val scope = rememberCoroutineScope()
    var step by remember { mutableStateOf(Step.SOURCE) }
    var currentUrl by remember { mutableStateOf(SCHOOL_ENTRY) }
    var webView by remember { mutableStateOf<WebView?>(null) }
    var reading by remember { mutableStateOf(false) }
    var readError by remember { mutableStateOf("") }
    var readNote by remember { mutableStateOf("") }
    var draftCourses by remember { mutableStateOf<List<AdapterCourse>>(emptyList()) }
    val issues = remember { mutableStateListOf<String>() }
    var needsReview by remember { mutableStateOf(false) }
    // Whether the page currently loaded holds the school's own timetable
    // records. Kept in state because the read button's availability depends on
    // it, and it changes as the user navigates inside the school's app.
    var pageHasContent by remember { mutableStateOf(false) }

    var terms by remember { mutableStateOf<List<Term>>(emptyList()) }
    var bells by remember { mutableStateOf<List<BellSchedule>>(emptyList()) }
    var selectedTerm by remember { mutableStateOf<Term?>(null) }
    var selectedBell by remember { mutableStateOf<BellSchedule?>(null) }
    var submitting by remember { mutableStateOf(false) }
    var submitError by remember { mutableStateOf("") }
    var completedCount by remember { mutableStateOf(0) }

    LaunchedEffect(Unit) {
        runCatching {
            terms = repo.terms()
            bells = repo.bellSchedules()
            selectedTerm = selectScheduleTerm(terms, container.session.selectedTerm(), Fmt.today())
            selectedBell = bells.firstOrNull()
        }
    }

    val upload = remember(draftCourses) {
        draftCourses.map { course ->
            UploadCourse(
                logicalKey = course.logicalKey,
                courseCode = course.courseCode,
                sectionCode = course.sectionCode,
                title = course.title,
                teacher = course.teacher,
                campus = course.campus,
                meetings = course.meetings.map { meeting ->
                    UploadMeeting(meeting.weekday, meeting.startPeriod, meeting.endPeriod, meeting.weeks, meeting.location)
                },
            )
        }
    }
    var baseline by remember { mutableStateOf<ImportBaseline?>(null) }
    var baselineError by remember { mutableStateOf("") }
    var baselineRetry by remember { mutableStateOf(0) }
    LaunchedEffect(step, selectedTerm?.id, baselineRetry) {
        baseline = null
        baselineError = ""
        if (step != Step.PREVIEW) return@LaunchedEffect
        val term = selectedTerm ?: return@LaunchedEffect
        val user = container.session.member() ?: return@LaunchedEffect
        try {
            val current = try { repo.freshSchedule(user.id, term.id) }
                catch (e: ApiException) { if (e.status == 404) null else throw e }
            baseline = ImportBaseline(term.id, current)
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { baselineError = "暂时无法读取已有课表，请重试。" }
    }
    val checked = baseline?.takeIf { it.termId == selectedTerm?.id }
    val diff = remember(checked, upload, selectedBell) {
        val bell = selectedBell
        if (checked == null || bell == null) null else compareSchedule(checked.schedule, upload, bell.periods)
    }

    // The school's timetable is a single-page app: picking 个人课表 in its menu
    // swaps the content with no navigation the client can observe, so the page
    // is re-checked on an interval while the read step is open. Without this the
    // button stayed disabled in front of a fully rendered timetable.
    LaunchedEffect(step, webView) {
        if (step != Step.READ) return@LaunchedEffect
        while (true) {
            val view = webView
            if (view != null) probeForTimetable(view) { pageHasContent = it }
            delay(1500)
        }
    }

    Surface(color = MaterialTheme.colorScheme.background, modifier = Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize()) {
            // Header with progress, so the user always knows where they are and
            // can leave without losing what they have already corrected.
            Column(Modifier.padding(horizontal = Spacing.page, vertical = Spacing.md)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    IconButton(onClick = {
                        if (step == Step.SOURCE) {
                            // Clearing on exit is the documented default: the
                            // school session is not kept around.
                            webView?.clearSchoolSession()
                            onClose()
                        } else {
                            step = Step.SOURCE
                            readError = ""
                        }
                    }) {
                        Icon(Icons.Filled.ArrowBack, contentDescription = "返回")
                    }
                    Column(Modifier.weight(1f)) {
                        Text("导入课表", style = MaterialTheme.typography.titleLarge)
                        Text(
                            "第 ${step.ordinal + 1} / ${Step.entries.size} 步 · ${step.label}",
                            style = MaterialTheme.typography.bodyMedium,
                            color = AppTheme.colors.secondaryText,
                        )
                    }
                }
                Spacer(Modifier.height(Spacing.sm))
                val progress by animateFloatAsState(
                    (step.ordinal + 1f) / Step.entries.size,
                    animationSpec = tween(PageMotionMillis),
                    label = "import step progress",
                )
                LinearProgressIndicator(
                    progress = { progress },
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            AnimatedContent(
                targetState = step,
                modifier = Modifier.weight(1f).fillMaxWidth().clipToBounds(),
                transitionSpec = {
                    val enter = if (targetState == Step.READ) EnterTransition.None
                    else pageEnter(forward = targetState.ordinal > initialState.ordinal)
                    enter togetherWith ExitTransition.None
                },
                label = "import step",
            ) { visibleStep ->
                when (visibleStep) {
                    Step.SOURCE -> SourceStep(
                        hasTerms = terms.isNotEmpty(),
                        onOpenWeb = { step = Step.READ },
                        onManual = {
                            // Manual entry starts from an empty draft in the review
                            // step rather than a dead end.
                            draftCourses = emptyList()
                            needsReview = true
                            issues.clear()
                            issues.add("尚未读取到课程，请在此手工添加或改用浏览器读取")
                            step = Step.REVIEW
                        },
                    )

                    Step.READ -> ReadStep(
                        webViewRef = { webView = it },
                        currentUrl = currentUrl,
                        onPageChanged = { url -> currentUrl = url },
                        onProbe = { hasContent ->
                            // Reported by the embedded browser after each load, so
                            // the button reflects the page actually on screen
                            // rather than only its address.
                            pageHasContent = hasContent
                        },
                        hasContent = pageHasContent,
                        reading = reading,
                        error = readError,
                        note = readNote,
                        onRead = {
                            val view = webView ?: return@ReadStep
                            scope.launch {
                                reading = true
                                readError = ""
                                readNote = ""
                                try {
                                    val probeRaw = view.awaitScript(ExtractionScript.PROBE_PAGE)
                                    val probe = runCatching { JSONObject(probeRaw) }.getOrNull()
                                    val url = probe?.optString("url").orEmpty().ifEmpty { currentUrl }
                                    val count = probe?.optInt("lessonCount", 0) ?: 0
                                    val hasStructured = probe?.optBoolean("hasStructured", false) ?: false
                                    val hasGrid = probe?.optBoolean("hasGrid", false) ?: false
                                    pageHasContent = hasStructured || hasGrid

                                    // Confirm the page's identity before reading, so
                                    // an unrelated page cannot be mined for data.
                                    // The rendered grid counts as evidence too: it is
                                    // what the fallback reader works from, so
                                    // requiring structured data here would make the
                                    // fallback unreachable.
                                    if (!SchoolWebPolicy.canRead(url, hasStructured || hasGrid)) {
                                        readError = if (SchoolWebPolicy.isAllowedUrl(url)) {
                                            "请先打开本人的课表页面，然后点击读取"
                                        } else {
                                            "当前页面不是已确认的课表页面，未执行读取"
                                        }
                                        return@launch
                                    }

                                    // Read the structured records when present; fall
                                    // back to the rendered grid otherwise.
                                    val primary = if (hasStructured) {
                                        ExtractionScript.READ_STRUCTURED
                                    } else {
                                        ExtractionScript.READ_FROM_DOM
                                    }
                                    var payload = runCatching {
                                        JSONObject(view.awaitScript(primary))
                                    }.getOrNull()

                                    if (payload?.optBoolean("ok", false) != true && hasStructured) {
                                        // The structured read failed unexpectedly; the
                                        // grid may still be readable.
                                        payload = runCatching {
                                            JSONObject(view.awaitScript(ExtractionScript.READ_FROM_DOM))
                                        }.getOrNull()
                                    }

                                    // A recognised page with no records is refused here
                                    // rather than imported as an empty timetable.
                                    if (payload == null) {
                                        readError = "读取结果无法解析，请重试"
                                        return@launch
                                    }
                                    if (!payload.optBoolean("ok", false)) {
                                        readError = readFailureReason(payload.optString("reason"))
                                        return@launch
                                    }

                                    val lessons = TongjiAdapter.decodeLessons(payload.toString())
                                    if (lessons.isEmpty()) {
                                        readError = "页面返回了 0 条课程记录，未导入任何内容"
                                        return@launch
                                    }

                                    val draft = TongjiAdapter.convert(lessons)
                                    draftCourses = draft.courses
                                    issues.clear()
                                    draft.issues.forEach { issues.add("${it.courseTitle}：${it.message}") }
                                    needsReview = payload.optBoolean("needsReview", false)
                                    if (needsReview) {
                                        readNote = "来自页面表格，字段可能不完整，请逐条核对"
                                    }
                                    step = Step.REVIEW
                                } catch (e: Exception) {
                                    readError = e.message ?: "读取课表失败，请重试"
                                } finally {
                                    // Always clear the busy flag, so a failure cannot
                                    // leave the button stuck on "读取中".
                                    reading = false
                                }
                            }
                        },
                    )

                    Step.REVIEW -> ReviewStep(
                        courses = draftCourses,
                        issues = issues.toList(),
                        note = readNote,
                        onBack = { step = Step.READ },
                        onNext = { step = Step.PREVIEW },
                    )

                    Step.PREVIEW -> PreviewStep(
                        term = selectedTerm,
                        bell = selectedBell,
                        terms = terms,
                        bells = bells,
                        diff = diff,
                        baselineError = baselineError,
                        onRetry = { baselineRetry++ },
                        onSelectTerm = { selectedTerm = it; submitError = "" },
                        onSelectBell = { selectedBell = it; submitError = "" },
                        submitting = submitting,
                        error = submitError,
                        onBack = { step = Step.REVIEW },
                        onSubmit = {
                            val term = selectedTerm ?: return@PreviewStep
                            val bell = selectedBell ?: return@PreviewStep
                            val preview = checked ?: return@PreviewStep
                            submitting = true
                            submitError = ""
                            scope.launch {
                                try {
                                    val meta = repo.replaceSchedule(term.id, bell.id, preview.schedule?.meta?.version ?: 0, upload)
                                    completedCount = meta.courseCount
                                    step = Step.DONE
                                } catch (e: CancellationException) { throw e }
                                catch (e: ApiException) {
                                    submitError = if (e.status == 412) {
                                        baseline = null
                                        baselineRetry++
                                        "课表已变更，请核对更新后的预览再确认。"
                                    } else e.message
                                } catch (_: Exception) {
                                    submitError = "提交未确认，请重试读取已有课表后核对。"
                                    baseline = null
                                    baselineRetry++
                                } finally { submitting = false }
                            }
                        },
                    )

                    Step.DONE -> DoneStep(
                        courseCount = completedCount,
                        onFinish = {
                            webView?.clearSchoolSession()
                            onImported()
                        },
                    )
                }
            }
        }
    }
}

/** Turns an extraction failure reason into something a user can act on. */
private fun readFailureReason(reason: String): String = when (reason) {
    "NO_STRUCTURED_DATA" -> "页面中没有找到课程数据，请确认已打开本人的课表"
    "NO_GRID", "NO_ROWS" -> "页面上没有课表表格，请确认已登录并打开课表"
    "NO_RECORDS_IN_GRID" -> "表格中没有识别到课程，可能需要手工录入"
    "EXCEPTION" -> "读取时页面报错，请重试或改用手工录入"
    else -> if (reason.isBlank()) "未能读取课表，请重试" else "未能读取课表（$reason）"
}

/** The verified entry point; prefilled so the user starts from the right page. */
private const val SCHOOL_ENTRY = "https://1.tongji.edu.cn/GraduateStudentTimeTable"

@Composable
private fun SourceStep(
    hasTerms: Boolean,
    onOpenWeb: () -> Unit,
    onManual: () -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxSize().padding(Spacing.page),
        verticalArrangement = Arrangement.spacedBy(Spacing.md),
    ) {
        AppCard {
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                SectionTitle("在学校页面登录")
                Text(
                    "App 会打开同济教务页面，请在那里完成登录并打开本人的课表，" +
                        "然后回到这里点击读取。",
                    style = MaterialTheme.typography.bodyMedium,
                    color = AppTheme.colors.secondaryText,
                )
                Surface(
                    color = MaterialTheme.colorScheme.primaryContainer,
                    shape = androidx.compose.foundation.shape.RoundedCornerShape(8.dp),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(
                        "学校密码不会上传到本 App 服务器；只读取课程信息。",
                        style = MaterialTheme.typography.bodyMedium,
                        modifier = Modifier.padding(Spacing.md),
                    )
                }
                Button(onClick = onOpenWeb, modifier = Modifier.fillMaxWidth()) {
                    Text("打开学校页面")
                }
            }
        }

        if (!hasTerms) {
            AppCard {
                Text(
                    "还没有配置学期，导入前需要先由所有者在课表页设置学期。",
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.error,
                )
            }
        }

        AppCard {
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                SectionTitle("或手工录入")
                Text(
                    "无法读取时，可以先手工添加课程，之后随时可以在网页端重新导入。",
                    style = MaterialTheme.typography.bodyMedium,
                    color = AppTheme.colors.secondaryText,
                )
                OutlinedButton(onClick = onManual, modifier = Modifier.fillMaxWidth()) {
                    Text("手工录入")
                }
            }
        }
    }
}

@Composable
private fun ReadStep(
    webViewRef: (WebView) -> Unit,
    currentUrl: String,
    onPageChanged: (String) -> Unit,
    onProbe: (Boolean) -> Unit,
    hasContent: Boolean,
    reading: Boolean,
    error: String,
    note: String,
    onRead: () -> Unit,
) {
    // Content counts, not just the address: the teaching system swaps pages
    // without changing the URL, so a path-only check left the button disabled
    // on a timetable that was plainly on screen.
    val readable = SchoolWebPolicy.canRead(currentUrl, hasContent)
    Column(Modifier.fillMaxSize()) {
        SchoolWebView(
            initialUrl = SCHOOL_ENTRY,
            webViewRef = webViewRef,
            onPageChanged = onPageChanged,
            onProbe = onProbe,
            modifier = Modifier.weight(1f),
        )
        Surface(color = MaterialTheme.colorScheme.surface) {
            Column(
                modifier = Modifier.fillMaxWidth().padding(Spacing.md),
                verticalArrangement = Arrangement.spacedBy(Spacing.sm),
            ) {
                InlineError(error)
                if (note.isNotEmpty()) {
                    Text(note, style = MaterialTheme.typography.bodyMedium,
                        color = AppTheme.colors.secondaryText)
                }
                // The button states why it is disabled instead of just greying out.
                Button(
                    onClick = onRead,
                    enabled = readable && !reading,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(if (reading) "读取中…" else "读取当前课表")
                }
                if (readable) {
                    // Naming the page is how the user confirms it is their own
                    // timetable before anything is read from it.
                    Text(
                        if (hasContent) "已识别到课表页面，可以读取" else "当前页面可以读取",
                        style = MaterialTheme.typography.labelSmall,
                        color = AppTheme.colors.secondaryText,
                    )
                } else {
                    Text(
                        "请先在页面里打开「个人课表」，再回到这里读取（当前页面尚未识别为课表）",
                        style = MaterialTheme.typography.labelSmall,
                        color = AppTheme.colors.secondaryText,
                    )
                }
            }
        }
    }
}

@Composable
private fun ReviewStep(
    courses: List<AdapterCourse>,
    issues: List<String>,
    note: String,
    onBack: () -> Unit,
    onNext: () -> Unit,
) {
    val meetingCount = courses.sumOf { it.meetings.size }
    Column(Modifier.fillMaxSize()) {
        Column(Modifier.padding(horizontal = Spacing.page)) {
            Text(
                "识别到 ${courses.size} 门课、$meetingCount 个时段",
                style = MaterialTheme.typography.titleLarge,
            )
            if (note.isNotEmpty()) {
                Text(note, style = MaterialTheme.typography.bodyMedium,
                    color = AppTheme.colors.secondaryText)
            }
            if (issues.isNotEmpty()) {
                Spacer(Modifier.height(Spacing.sm))
                AppCard {
                    Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        Text("需要核对 ${issues.size} 条", style = MaterialTheme.typography.titleMedium,
                            color = MaterialTheme.colorScheme.error)
                        issues.take(6).forEach {
                            Text("· $it", style = MaterialTheme.typography.bodyMedium)
                        }
                        if (issues.size > 6) {
                            Text("…以及另外 ${issues.size - 6} 条",
                                style = MaterialTheme.typography.labelSmall,
                                color = AppTheme.colors.secondaryText)
                        }
                    }
                }
            }
        }
        Spacer(Modifier.height(Spacing.sm))

        if (courses.isEmpty()) {
            EmptyState(
                title = "还没有课程",
                detail = "可以返回上级用浏览器读取，或稍后在网页端导入。",
            )
        } else {
            LazyColumn(
                modifier = Modifier.weight(1f),
                contentPadding = androidx.compose.foundation.layout.PaddingValues(
                    start = Spacing.page, end = Spacing.page, bottom = Spacing.md,
                ),
                verticalArrangement = Arrangement.spacedBy(Spacing.sm),
            ) {
                items(courses, key = { it.logicalKey }) { c ->
                    AppCard {
                        Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                            Text(c.title, style = MaterialTheme.typography.titleMedium)
                            Text(
                                listOfNotNull(
                                    c.teacher.takeIf { it.isNotBlank() },
                                    c.sectionCode.takeIf { it.isNotBlank() },
                                ).joinToString(" · "),
                                style = MaterialTheme.typography.bodyMedium,
                                color = AppTheme.colors.secondaryText,
                            )
                            c.meetings.forEach { m ->
                                Row(
                                    horizontalArrangement = Arrangement.spacedBy(Spacing.sm),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Tag(Fmt.weekdayFull(m.weekday))
                                    Text(
                                        "第 ${m.startPeriod}-${m.endPeriod} 节",
                                        style = MaterialTheme.typography.bodyMedium,
                                    )
                                    Tag("${Fmt.weeks(m.weeks)} 周")
                                }
                            }
                        }
                    }
                }
            }
        }

        Surface(color = MaterialTheme.colorScheme.surface) {
            Row(
                modifier = Modifier.fillMaxWidth().padding(Spacing.md),
                horizontalArrangement = Arrangement.spacedBy(Spacing.sm),
            ) {
                OutlinedButton(onClick = onBack, modifier = Modifier.weight(1f)) { Text("返回") }
                Button(
                    onClick = onNext,
                    enabled = courses.isNotEmpty(),
                    modifier = Modifier.weight(1f),
                ) { Text("下一步") }
            }
        }
    }
}

@Composable
private fun PreviewStep(
    term: Term?,
    bell: BellSchedule?,
    terms: List<Term>,
    bells: List<BellSchedule>,
    diff: ScheduleDiff?,
    baselineError: String,
    onRetry: () -> Unit,
    onSelectTerm: (Term) -> Unit,
    onSelectBell: (BellSchedule) -> Unit,
    submitting: Boolean,
    error: String,
    onBack: () -> Unit,
    onSubmit: () -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxSize().padding(Spacing.page),
        verticalArrangement = Arrangement.spacedBy(Spacing.md),
    ) {
        Column(
            Modifier.weight(1f).verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(Spacing.md),
        ) {
            AppCard {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    SectionTitle("学期")
                    if (terms.isEmpty()) {
                        Text("尚未配置学期，请先由所有者在课表页创建。",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.error)
                    }
                    terms.forEach { t ->
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            androidx.compose.material3.RadioButton(
                                selected = t.id == term?.id,
                                onClick = { onSelectTerm(t) },
                                enabled = !submitting,
                            )
                            Column {
                                Text(t.label, style = MaterialTheme.typography.bodyLarge)
                                Text("起始 ${t.startMonday} · 共 ${t.weekCount} 周",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = AppTheme.colors.secondaryText)
                            }
                        }
                    }
                }
            }

            AppCard {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    SectionTitle("节次模板")
                    if (bells.isEmpty()) {
                        Text("尚未配置节次模板。", style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.error)
                    }
                    bells.forEach { b ->
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            androidx.compose.material3.RadioButton(
                                selected = b.id == bell?.id,
                                onClick = { onSelectBell(b) },
                                enabled = !submitting,
                            )
                            Column {
                                Text(b.label, style = MaterialTheme.typography.bodyLarge)
                                Text("${b.campus} · ${b.periods.size} 节",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = AppTheme.colors.secondaryText)
                            }
                        }
                    }
                }
            }

            AppCard {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    SectionTitle("导入变化")
                    when {
                        baselineError.isNotEmpty() -> {
                            InlineError(baselineError)
                            TextButton(onClick = onRetry) { Text("重试读取现有课表") }
                        }
                        diff != null -> {
                            Text("新增 ${diff.added.size} 门 · 移除 ${diff.removed.size} 门 · 变更 ${diff.changed.size} 门")
                            diff.added.forEach { Text("新增 · ${it.title}\n${it.details}") }
                            diff.removed.forEach { Text("移除 · ${it.title}\n${it.details}") }
                            diff.changed.forEach {
                                Text("变更 · ${it.next.title}", style = MaterialTheme.typography.titleSmall)
                                Text("原来 · ${it.previous.title}\n${it.previous.details}", style = MaterialTheme.typography.bodySmall)
                                Text("导入 · ${it.next.title}\n${it.next.details}", style = MaterialTheme.typography.bodySmall)
                            }
                        }
                        term != null && bell != null -> Text("正在读取已有课表…")
                        else -> Text("请选择学期和节次模板。")
                    }
                }
            }

        }
        InlineError(error)
        Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
            OutlinedButton(onClick = onBack, enabled = !submitting, modifier = Modifier.weight(1f)) {
                Text("返回")
            }
            Button(
                onClick = onSubmit,
                enabled = !submitting && diff != null,
                modifier = Modifier.weight(1f),
            ) { Text(if (submitting) "提交中…" else "确认导入") }
        }
    }
}

@Composable
private fun DoneStep(courseCount: Int, onFinish: () -> Unit) {
    Column(
        modifier = Modifier.fillMaxSize().padding(Spacing.page),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text("导入完成", style = MaterialTheme.typography.headlineMedium)
        Spacer(Modifier.height(Spacing.sm))
        Text(
            "已保存 $courseCount 门课程。其他三位成员现在可以看到你的课表。",
            style = MaterialTheme.typography.bodyMedium,
            color = AppTheme.colors.secondaryText,
            textAlign = androidx.compose.ui.text.style.TextAlign.Center,
        )
        Spacer(Modifier.height(Spacing.xl))
        Button(onClick = onFinish, modifier = Modifier.fillMaxWidth()) { Text("查看课表") }
    }
}
