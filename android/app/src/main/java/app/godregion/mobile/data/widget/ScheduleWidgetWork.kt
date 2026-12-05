package app.godregion.mobile.data.widget

import android.app.job.*
import android.content.ComponentName
import android.content.Context
import android.os.PersistableBundle
import kotlinx.coroutines.*

internal object ScheduleWidgetWork {
    const val LOCAL = 60630
    const val PERIODIC = 60631
    const val REFRESH = 60632
    private fun jobs(context: Context) = context.getSystemService(JobScheduler::class.java)
    private fun builder(context: Context, id: Int) = JobInfo.Builder(id, ComponentName(context, ScheduleWidgetService::class.java))

    fun requestLocal(context: Context) {
        if (ScheduleWidgetViews.ids(context).isEmpty()) return
        jobs(context).schedule(builder(context, LOCAL).setMinimumLatency(0).setOverrideDeadline(1_000).build())
    }
    fun request(context: Context, force: Boolean = false) {
        if (ScheduleWidgetViews.ids(context).isEmpty()) return
        val previous = jobs(context).getPendingJob(REFRESH)
        if (previous != null && (!force || previous.extras.getBoolean("force"))) return
        jobs(context).schedule(builder(context, REFRESH).setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
            .setMinimumLatency(0).setExtras(PersistableBundle().apply { putBoolean("force", force) }).build())
    }

    fun schedule(context: Context, state: WidgetRendered) {
        val jobs = jobs(context)
        if (ScheduleWidgetViews.ids(context).isEmpty()) { cancel(context); return }
        if (state.signedIn) {
            if (jobs.getPendingJob(PERIODIC) == null) jobs.schedule(builder(context, PERIODIC)
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY).setPeriodic(30 * 60_000L).setPersisted(true).build())
        } else { jobs.cancel(PERIODIC); jobs.cancel(REFRESH) }
        val at = state.nextUpdate.toEpochMilli()
        if (jobs.getPendingJob(LOCAL)?.extras?.getLong("at") == at) return
        val delay = (at - System.currentTimeMillis()).coerceAtLeast(1_000)
        jobs.schedule(builder(context, LOCAL).setMinimumLatency(delay).setOverrideDeadline(delay + 60_000)
            .setPersisted(true).setExtras(PersistableBundle().apply { putLong("at", at) }).build())
    }
    fun cancel(context: Context) { jobs(context).apply { cancel(LOCAL); cancel(PERIODIC); cancel(REFRESH) } }
}

class ScheduleWidgetService : JobService() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val running = mutableMapOf<Int, Job>()
    override fun onStartJob(params: JobParameters): Boolean {
        running[params.jobId] = scope.launch {
            var retry = false
            var state: WidgetRendered? = null
            try {
                if (ScheduleWidgetViews.ids(this@ScheduleWidgetService).isEmpty()) return@launch
                state = ScheduleWidgetCoordinator.render(this@ScheduleWidgetService)
                if (params.jobId != ScheduleWidgetWork.LOCAL) {
                    try { withTimeout(25_000) { ScheduleWidgetCoordinator.sync(this@ScheduleWidgetService, params.extras.getBoolean("force")) } }
                    catch (e: TimeoutCancellationException) { retry = true }
                    catch (e: CancellationException) { throw e }
                    catch (_: Exception) { retry = true }
                    state = ScheduleWidgetCoordinator.render(this@ScheduleWidgetService)
                }
            } finally {
                // Finish before replacing the local timer job so it cannot cancel itself.
                jobFinished(params, retry)
                state?.let { ScheduleWidgetWork.schedule(this@ScheduleWidgetService, it) }
            }
        }
        return true
    }
    override fun onStopJob(params: JobParameters): Boolean { running.remove(params.jobId)?.cancel(); return true }
    override fun onDestroy() { scope.cancel(); super.onDestroy() }
}
