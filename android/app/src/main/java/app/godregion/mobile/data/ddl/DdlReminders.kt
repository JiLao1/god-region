package app.godregion.mobile.data.ddl

import android.Manifest
import android.app.AlarmManager
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import app.godregion.mobile.data.notifications.NotificationBranding
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import app.godregion.mobile.MainActivity
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.widget.DdlWidgetViews
import app.godregion.mobile.data.widget.ddlWidgetContent
import kotlinx.coroutines.*
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import java.time.Instant
import java.time.format.DateTimeFormatter

/** Durable local alarms, plus a persisted periodic job to discover changes made by roommates. */
object DdlReminders {
    private const val CHANNEL = "ddl_reminders"
    private const val JOB = 60620
    private const val REFRESH_JOB = 60621
    internal const val REMINDER_JOB = 60622
    private var channelReady = false
    private val json = Json { ignoreUnknownKeys = true }
    private fun prefs(context: Context) = context.getSharedPreferences("ddl_reminders", Context.MODE_PRIVATE)

    @Synchronized fun cached(context: Context, user: String): List<DdlTask> = cachedSnapshot(context, user).orEmpty()

    private fun cachedSnapshot(context: Context, user: String): List<DdlTask>? {
        val p = prefs(context)
        if (p.getString("user", "") != user) return null
        val encoded = p.getString("tasks", null) ?: return null
        return runCatching { json.decodeFromString(ListSerializer(DdlTask.serializer()), encoded) }.getOrNull()
    }

    @Synchronized internal fun renderWidget(context: Context) {
        if (!DdlWidgetViews.hasWidgets(context)) return
        val session = AppGraph.init(context).session
        val user = session.member()?.id?.takeIf { session.isSignedIn() }
        publishWidget(context, user, user?.let { cachedSnapshot(context, it) })
    }

    private fun publishWidget(context: Context, user: String?, tasks: List<DdlTask>?) {
        // A launcher or JobScheduler failure must not affect a successful DDL write.
        try {
            DdlWidgetViews.publish(context, if (user == null || tasks == null) null
                else ddlWidgetContent(tasks, user, Instant.now()), user != null)
        } catch (e: RuntimeException) {
            android.util.Log.w("DdlWidget", "Widget update failed", e)
        }
    }

    @Synchronized fun replace(context: Context, user: String, tasks: List<DdlTask>) {
        val session = AppGraph.require().session
        if (!session.isSignedIn() || session.member()?.id != user) return
        val p = prefs(context)
        val switchedUser = p.getString("user", "") != user
        if (switchedUser) clear(context)
        val encoded = json.encodeToString(ListSerializer(DdlTask.serializer()), tasks)
        if (switchedUser || p.getString("tasks", "[]") != encoded) {
            if (!switchedUser && p.getStringSet("notified", emptySet()).orEmpty().isNotEmpty()) {
                val before = cached(context, user).associateBy { it.id }
                val notifications = NotificationManagerCompat.from(context)
                tasks.forEach { task ->
                    val previous = before[task.id]
                    if (previous != null && (previous.dueAt != task.dueAt ||
                        previous.title != task.title || previous.courseName != task.courseName)) {
                        notifications.cancel("$user/${task.id}", 1)
                    }
                }
            }
            p.edit().putString("user", user).putString("tasks", encoded).commit()
            if (DdlWidgetViews.hasWidgets(context)) publishWidget(context, user, tasks)
        }
        rearm(context, user, tasks)
        // Clearing a previous account also cancels its background job.
        if (switchedUser) startSync(context)
    }

    fun notificationsAllowed(context: Context): Boolean {
        if (Build.VERSION.SDK_INT >= 33 && ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return false
        val manager = context.getSystemService(NotificationManager::class.java)
        return NotificationManagerCompat.from(context).areNotificationsEnabled() &&
            manager.getNotificationChannel(CHANNEL)?.importance != NotificationManager.IMPORTANCE_NONE
    }

    fun exactAllowed(context: Context): Boolean = Build.VERSION.SDK_INT < 31 ||
        context.getSystemService(AlarmManager::class.java).canScheduleExactAlarms()

    fun openExactSettings(context: Context) {
        if (Build.VERSION.SDK_INT >= 31) runCatching { context.startActivity(Intent(Settings.ACTION_REQUEST_SCHEDULE_EXACT_ALARM,
            Uri.parse("package:${context.packageName}")).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
    }

    fun openNotificationSettings(context: Context) {
        runCatching { context.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
    }

    private fun alarm(context: Context, uri: String): PendingIntent = PendingIntent.getBroadcast(context, 0,
        Intent(context, DdlAlarmReceiver::class.java).setAction("app.godregion.DDL_REMINDER").setData(Uri.parse(uri)),
        PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)

    /** Recompute from the latest durable snapshot, also catching reminders delayed by the OS. */
    @Synchronized fun rearm(context: Context, user: String, tasks: List<DdlTask> = cached(context, user), force: Boolean = false) {
        val session = AppGraph.require().session
        if (!session.isSignedIn() || session.member()?.id != user) { clear(context); return }
        val p = prefs(context)
        val alarms = context.getSystemService(AlarmManager::class.java)
        val previous = p.getStringSet("alarms", emptySet()).orEmpty().toSet()
        val previousDelivered = p.getStringSet("delivered", emptySet()).orEmpty().toSet()
        val previousNotified = p.getStringSet("notified", emptySet()).orEmpty().toSet()
        val exact = exactAllowed(context)
        val changedMode = !p.contains("exact") || p.getBoolean("exact", false) != exact
        val next = mutableSetOf<String>()
        val delivered = previousDelivered.toMutableSet()
        val now = Instant.now()
        ensureChannel(context)
        val notifications = NotificationManagerCompat.from(context)
        // Cancel a visible reminder when the task was deleted, unassigned or completed.
        val activeTags = tasks.filter { it.pendingFor(user) }.map { "$user/${it.id}" }.toSet()
        previousNotified.filterNot { it in activeTags }.forEach { notifications.cancel(it, 1) }
        val notified = previousNotified.intersect(activeTags).toMutableSet()
        for (task in tasks) {
            if (!task.pendingFor(user)) continue
            val due = task.due() ?: continue
            if (due.atZone(ddlZone).toLocalDate().isBefore(now.atZone(ddlZone).toLocalDate())) continue
            val times = ddlReminderTimes(task)
            val missed = times.filter { it <= now && "${task.id}/$it" !in delivered }
            if (missed.isNotEmpty() && ddlReminderWindow(task, now) && notificationsAllowed(context)) {
                val tag = "$user/${task.id}"
                if (notify(context, user, task)) {
                    // A late sync can discover both elapsed reminders: coalesce into one alert.
                    times.filter { it <= now }.forEach { delivered += "${task.id}/$it" }
                    notified += tag
                }
            }
            times.filter { it > now && "${task.id}/$it" !in delivered }.forEach { at ->
                val uri = Uri.Builder().scheme("godregion").authority("ddl-alarm").appendPath(user)
                    .appendPath(task.id).appendPath(at.toEpochMilli().toString()).build().toString()
                next += uri
            }
        }
        // Prune old ledger entries once their task has left the retained snapshot.
        val ids = tasks.map { it.id }.toSet()
        delivered.removeAll { it.substringBefore('/') !in ids }
        val changes = alarmChanges(previous, next, force || changedMode)
        changes.cancel.forEach { alarms.cancel(alarm(context, it)) }
        changes.schedule.forEach { uri ->
            val pending = alarm(context, uri)
            val at = Uri.parse(uri).lastPathSegment!!.toLong()
            try {
                if (exact) alarms.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, pending)
                else alarms.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, pending)
            } catch (_: SecurityException) {
                alarms.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, pending)
            }
        }
        scheduleFallback(context, next.map { Uri.parse(it).lastPathSegment!!.toLong() }.minOrNull())
        if (previous != next || previousDelivered != delivered || previousNotified != notified || changedMode) {
            p.edit().putStringSet("alarms", next).putStringSet("delivered", delivered)
                .putStringSet("notified", notified).putBoolean("exact", exact).commit()
        }
    }

    private fun ensureChannel(context: Context) {
        if (channelReady) return
        context.getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, "DDL 截止提醒", NotificationManager.IMPORTANCE_HIGH).apply {
                description = "仅提醒对你生效且尚未完成的作业"
            })
        channelReady = true
    }

    @android.annotation.SuppressLint("MissingPermission")
    private fun notify(context: Context, user: String, task: DdlTask): Boolean {
      return try {
        val intent = Intent(context, MainActivity::class.java).setAction(Intent.ACTION_VIEW)
            .setData(Uri.parse("godregion://ddl/${task.id}")).putExtra("open_ddl", true)
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        val tap = PendingIntent.getActivity(context, 0, intent, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        val deadline = task.due()!!.atZone(ddlZone).format(DateTimeFormatter.ofPattern("今天 HH:mm"))
        val body = if (task.due()!! <= Instant.now()) "${task.title} · $deadline 已截止，尚未标记完成"
            else "${task.title} · $deadline 截止，尚未标记完成"
        val notification = NotificationBranding.builder(context, CHANNEL).setContentTitle("${task.courseName} · DDL 提醒")
            .setContentText(body).setStyle(NotificationCompat.BigTextStyle().bigText(body))
            .setContentIntent(tap).setAutoCancel(true).setCategory(NotificationCompat.CATEGORY_REMINDER)
            .setVisibility(NotificationCompat.VISIBILITY_PRIVATE).build()
        NotificationManagerCompat.from(context).notify("$user/${task.id}", 1, notification)
        true
      } catch (_: SecurityException) { false }
        catch (_: RuntimeException) { false }
    }

    @Synchronized fun clear(context: Context) {
        val p = prefs(context)
        val alarms = context.getSystemService(AlarmManager::class.java)
        p.getStringSet("alarms", emptySet()).orEmpty().forEach { alarms.cancel(alarm(context, it)) }
        p.getStringSet("notified", emptySet()).orEmpty().forEach { NotificationManagerCompat.from(context).cancel(it, 1) }
        p.edit().clear().commit()
        if (DdlWidgetViews.hasWidgets(context)) publishWidget(context, null, null)
        app.godregion.mobile.data.update.ReleaseReminders.cancelVisible(context)
        context.getSystemService(JobScheduler::class.java).apply { cancel(JOB); cancel(REFRESH_JOB); cancel(REMINDER_JOB) }
    }

    /** Independent of network: repairs a missed alarm without waiting for a sync. */
    private fun scheduleFallback(context: Context, at: Long?) {
        val jobs = context.getSystemService(JobScheduler::class.java)
        if (at == null) { jobs.cancel(REMINDER_JOB); return }
        val previous = jobs.getPendingJob(REMINDER_JOB)
        if (previous?.extras?.getLong("at") == at) return
        val wait = (at - System.currentTimeMillis()).coerceAtLeast(0)
        val extras = android.os.PersistableBundle().apply { putLong("at", at) }
        jobs.schedule(JobInfo.Builder(REMINDER_JOB, ComponentName(context, DdlSyncService::class.java))
            .setMinimumLatency(wait).setOverrideDeadline(wait + 60_000)
            .setExtras(extras).setPersisted(true).build())
    }

    @android.annotation.SuppressLint("MissingPermission")
    fun sendTest(context: Context): Boolean {
        ensureChannel(context)
        if (!notificationsAllowed(context)) return false
        return try {
            val intent = Intent(context, MainActivity::class.java).setAction(Intent.ACTION_VIEW)
                .setData(Uri.parse("godregion://ddl/test")).putExtra("open_ddl", true)
                .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            val tap = PendingIntent.getActivity(context, 0, intent, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
            NotificationManagerCompat.from(context).notify("ddl-test", 1,
                NotificationBranding.builder(context, CHANNEL)
                    .setContentTitle("God Region · 通知测试").setContentText("通知可以正常显示，点击返回 DDL。")
                    .setContentIntent(tap).setAutoCancel(true).build())
            true
        } catch (_: SecurityException) { false }
    }

    fun startSync(context: Context, immediate: Boolean = false) {
        val component = ComponentName(context, DdlSyncService::class.java)
        val jobs = context.getSystemService(JobScheduler::class.java)
        if (jobs.getPendingJob(JOB) == null) {
            jobs.schedule(JobInfo.Builder(JOB, component).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .setPeriodic(15 * 60_000L).setPersisted(true).build())
        }
        if (immediate) jobs.schedule(JobInfo.Builder(REFRESH_JOB, component).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
            .setMinimumLatency(0).build())
    }
}

class DdlAlarmReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val result = goAsync()
        CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
            try {
                if (intent.action == Intent.ACTION_DATE_CHANGED) {
                    DdlReminders.renderWidget(context)
                    return@launch
                }
                val container = AppGraph.init(context)
                val user = container.session.member()?.id
                if (user == null || !container.session.isSignedIn()) { DdlReminders.clear(context); return@launch }
                if (intent.data?.authority == "ddl-alarm" && intent.data?.pathSegments?.firstOrNull() != user) return@launch
                // A broadcast has a short execution budget. Deliver from durable local
                // state first; a stalled network or repository mutex must not consume it.
                DdlReminders.rearm(context, user, force = intent.action != "app.godregion.DDL_REMINDER")
                if (intent.action != "app.godregion.DDL_REMINDER") DdlReminders.renderWidget(context)
                app.godregion.mobile.data.update.ReleaseReminders.clearObsolete(context)
                DdlReminders.startSync(context, immediate = true)
            } catch (e: Exception) {
                android.util.Log.e("DdlReminder", "Local reminder recovery failed", e)
            } finally { result.finish() }
        }
    }
}

class DdlSyncService : JobService() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val jobs = mutableMapOf<Int, Job>()
    override fun onStartJob(params: JobParameters): Boolean {
        jobs[params.jobId] = scope.launch {
            if (params.jobId == DdlWidgetViews.LOCAL_JOB) {
                // Finish the current job before rendering reschedules this same ID.
                jobFinished(params, false)
                DdlReminders.renderWidget(this@DdlSyncService)
                return@launch
            }
            var retry = false
            try {
                val container = AppGraph.init(this@DdlSyncService)
                val user = container.session.member()?.id
                if (user == null || !container.session.isSignedIn()) { DdlReminders.clear(this@DdlSyncService); return@launch }
                DdlReminders.rearm(this@DdlSyncService, user)
                if (params.jobId == DdlReminders.REMINDER_JOB) return@launch
                // Failures in one source do not prevent checking the other.
                supervisorScope {
                    val ddl = async { attempt { withTimeout(25_000) { container.ddl.refresh() } } }
                    val release = async { attempt { withTimeout(25_000) { app.godregion.mobile.data.update.ReleaseReminders.check(this@DdlSyncService, force = true) } } }
                    retry = !ddl.await() || !release.await()
                }
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { retry = true }
            finally { jobFinished(params, retry) }
        }
        return true
    }
    private suspend fun attempt(block: suspend () -> Unit): Boolean = try { block(); true }
        catch (e: TimeoutCancellationException) { false }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { false }
    override fun onStopJob(params: JobParameters): Boolean { jobs.remove(params.jobId)?.cancel(); return true }
    override fun onDestroy() { scope.cancel(); super.onDestroy() }
}
