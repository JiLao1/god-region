package app.godregion.mobile.data.update

import android.content.Context
import androidx.core.app.NotificationManagerCompat
import app.godregion.mobile.BuildConfig
import app.godregion.mobile.data.model.Envelope
import app.godregion.mobile.data.net.awaitResponse
import app.godregion.mobile.data.net.ApiClient
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.net.SessionExpiredException
import app.godregion.mobile.data.net.TokenStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import okhttp3.Request
import java.io.File
import java.time.OffsetDateTime
import java.util.concurrent.TimeUnit

/**
 * Owns the update state for the whole process.
 *
 * This is the piece that makes a download survive leaving the settings screen.
 * Previously the state and the coroutine both belonged to the screen's
 * composition, so navigating away cancelled the transfer and discarded what had
 * been fetched. Here the scope outlives every screen and the state is
 * observable, so a screen that comes back attaches to whatever is already
 * happening rather than starting over.
 *
 * Surviving the screen is the point, not a side effect: the user is expected to
 * walk away from a 22 MB download. The transfer continues in a foreground
 * service with a progress notification and announces completion.
 */
class UpdateManager private constructor(
    context: Context,
    api: ApiClient,
    baseUrl: String,
    private val tokens: TokenStore,
) {

    private val appContext = context.applicationContext
    private val downloader = UpdateDownloader(appContext, api, baseUrl, tokens)
    private val checker = ReleaseCheck(api, baseUrl, tokens)

    // Supervisor so one failed attempt cannot cancel unrelated work; IO because
    // both checking and downloading are I/O bound.
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    private val _state = MutableStateFlow<UpdateState>(UpdateState.Idle)
    val state: StateFlow<UpdateState> = _state.asStateFlow()

    private val _lastCheckedAt = MutableStateFlow("")
    val lastCheckedAt: StateFlow<String> = _lastCheckedAt.asStateFlow()

    // Separate slots: an in-flight check must not make the download button
    // silently do nothing, and vice versa.
    private var checkJob: Job? = null
    private var downloadJob: Job? = null

    /** The build currently being offered or fetched. */
    private var current: ReleaseInfo? = null

    private val installSource = InstallSource(appContext)

    /**
     * Asks the server whether a newer build exists.
     *
     * An already-downloaded build resolves straight to the install step: the
     * file on disk is verified, so re-fetching it would waste the transfer.
     */
    fun check() {
        if (checkJob?.isActive == true || downloadJob?.isActive == true) return
        checkJob = scope.launch { runCheck() }
    }

    /**
     * Called when the settings screen appears.
     *
     * Re-entering while a download runs changes nothing — that transfer belongs
     * to the process. Otherwise it re-reads the disk so the screen shows the
     * true situation: a finished download reads as ready to install, a partial
     * one as resumable. The server is only asked when nothing is known yet, so
     * that re-opening the screen is cheap.
     */
    fun onScreenOpened() {
        if (checkJob?.isActive == true || downloadJob?.isActive == true) return
        checkJob = scope.launch {
            val release = current
            if (release == null) {
                runCheck()
            } else {
                val next = stateOnDiskFor(release)
                // A failure the user has not seen yet is not overwritten by a
                // quieter state.
                if (isNeutral(_state.value)) _state.value = next
            }
        }
    }

    /**
     * Starts or continues the download.
     *
     * @param restart discard what is on disk and fetch from the beginning.
     */
    fun download(restart: Boolean = false) {
        val release = current ?: (_state.value as? UpdateState.Available)?.release ?: return
        val previous = downloadJob
        if (previous?.isActive == true) return

        // Raised before the transfer starts so locking the screen or switching
        // apps does not suspend it half way.
        UpdateDownloadService.start(appContext)

        downloadJob = scope.launch {
            // A cancelled attempt may still be unwinding — its socket is
            // aborted, but the file handle is closed on its own schedule.
            // Waiting here is what stops the new transfer from writing to the
            // same file as the old one.
            previous?.join()
            if (restart) downloader.discardPartial(release)
            try {
                val file = downloader.download(release) { received, total, resumed ->
                    val next = UpdateState.Downloading(release, received, total, resumed)
                    _state.value = next
                    UpdateDownloadService.update(appContext, next)
                }
                onDownloaded(release, file)
            } catch (e: CancellationException) {
                // Paused by the user: the bytes stay, and the sidecar keeps them
                // identifiable so the next attempt continues.
                settleInterrupted(release, "已暂停，进度已保留")
                throw e
            } catch (e: ApiException) {
                // A dropped connection is the normal case on a phone, and the
                // bytes already fetched are still usable, so it becomes a
                // resumable interruption rather than a dead end.
                val partial = downloader.partial(release)
                if (e.retryable && partial != null && partial.bytes > 0) {
                    _state.value = UpdateState.Interrupted(release, partial.bytes, e.message)
                    UpdateDownloadService.stop(appContext)
                } else {
                    _state.value = UpdateState.Failed(e.message)
                    UpdateDownloadService.stop(appContext)
                    notifyFailure(e.message)
                }
            } catch (e: Exception) {
                _state.value = UpdateState.Failed("下载失败，请稍后重试")
                UpdateDownloadService.stop(appContext)
                notifyFailure("下载失败，请稍后重试")
            }
        }
    }

    /** Stops an in-flight download, keeping what has been fetched. */
    fun pause() {
        val active = downloadJob?.takeIf { it.isActive }
        if (active == null) {
            // Nothing running: still report what is on disk so the screen does
            // not keep showing stale progress.
            current?.let { settleInterrupted(it, "已暂停，进度已保留") }
            return
        }
        active.cancel(CancellationException("paused by user"))
        // The reference is kept rather than cleared: the next download joins it,
        // which is what keeps two attempts off the same file.
        current?.let { settleInterrupted(it, "已暂停，进度已保留") }
        UpdateDownloadService.stop(appContext)
    }

    /** Hands a verified APK to the system installer. */
    fun install(file: File) = installSource.install(file)

    fun canInstallPackages(): Boolean = installSource.canInstallPackages()

    fun openInstallPermissionSettings() = installSource.openInstallPermissionSettings()

    private suspend fun runCheck() {
        _state.value = UpdateState.Checking
        try {
            val release = checker.latest()
            current = release
            if (release == null) {
                _state.value = UpdateState.UpToDate
                return
            }
            _lastCheckedAt.value = OffsetDateTime.now().toString()
            downloader.pruneExcept(release)
            _state.value = stateOnDiskFor(release)
        } catch (e: SessionExpiredException) {
            _state.value = UpdateState.Failed("登录状态已失效，请重新登录")
        } catch (e: ApiException) {
            _state.value = UpdateState.Failed(e.message)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            _state.value = UpdateState.Failed("无法连接服务器，请检查网络")
        }
    }

    /**
     * Verifies a finished download and moves to the install step.
     *
     * The signature is checked before the file is offered at all. A digest
     * published by the same server that served the bytes cannot establish who
     * built them; the certificate can, and a mismatch means the download is not
     * an upgrade of this app.
     */
    private suspend fun onDownloaded(release: ReleaseInfo, file: File) {
        UpdateDownloadService.stop(appContext)
        val cert = UpdateCertificates.certSha256(appContext, file)
        if (cert == null) {
            file.delete()
            _state.value = UpdateState.Failed("无法读取安装包签名，已丢弃，请重试")
            notifyFailure("无法读取安装包签名，已丢弃，请重试")
            return
        }
        if (!UpdateCertificates.matchesInstalledApp(appContext, file)) {
            // Wrong key: the installer would refuse it, or worse, it is an
            // unrelated app wearing this one's name.
            file.delete()
            _state.value = UpdateState.Failed("安装包签名与本机应用不一致，已拒绝安装")
            notifyFailure("安装包签名与本机应用不一致，已拒绝安装")
            return
        }
        _state.value = if (installSource.canInstallPackages()) {
            UpdateState.ReadyToInstall(file, release, cert)
        } else {
            UpdateState.NeedsPermission(file, release, cert)
        }
        notifyDone(release, file)
    }

    /** Records an interruption, keeping the bytes already on disk. */
    private fun settleInterrupted(release: ReleaseInfo, message: String) {
        val partial = downloader.partial(release)
        _state.value = if (partial != null && partial.bytes > 0) {
            UpdateState.Interrupted(release, partial.bytes, message)
        } else {
            UpdateState.Available(release)
        }
    }

    /** The state implied by what is already on disk for [release]. */
    private fun stateOnDiskFor(release: ReleaseInfo): UpdateState {
        val done = downloader.completedFile(release)
        if (done != null) {
            val cert = UpdateCertificates.certSha256(appContext, done)
            return if (installSource.canInstallPackages()) {
                UpdateState.ReadyToInstall(done, release, cert ?: "")
            } else {
                UpdateState.NeedsPermission(done, release, cert ?: "")
            }
        }
        val partial = downloader.partial(release)
        return if (partial != null && partial.bytes > 0) {
            UpdateState.Available(release, received = partial.bytes)
        } else {
            UpdateState.Available(release)
        }
    }

    private fun isNeutral(state: UpdateState): Boolean =
        state is UpdateState.Idle ||
            state is UpdateState.Available ||
            state is UpdateState.Interrupted ||
            state is UpdateState.ReadyToInstall ||
            state is UpdateState.NeedsPermission

    @android.annotation.SuppressLint("MissingPermission")
    private fun notifyDone(release: ReleaseInfo, file: File) {
        if (!notificationsAllowed()) return
        runCatching {
            NotificationManagerCompat.from(appContext).notify(
                UpdateNotifications.ID_DONE,
                UpdateNotifications.done(appContext, release, file, installSource.canInstallPackages()),
            )
        }
    }

    @android.annotation.SuppressLint("MissingPermission")
    private fun notifyFailure(message: String) {
        if (!notificationsAllowed()) return
        runCatching {
            NotificationManagerCompat.from(appContext).notify(
                UpdateNotifications.ID_DONE,
                UpdateNotifications.failed(appContext, message),
            )
        }
    }

    /**
     * Whether notifications may be posted.
     *
     * Checked rather than assumed: on Android 13+ posting without the
     * permission is a silent no-op, and the transfer itself must keep working
     * regardless.
     */
    private fun notificationsAllowed(): Boolean =
        (android.os.Build.VERSION.SDK_INT < 33 || androidx.core.content.ContextCompat.checkSelfPermission(appContext,
            android.Manifest.permission.POST_NOTIFICATIONS) == android.content.pm.PackageManager.PERMISSION_GRANTED) &&
            NotificationManagerCompat.from(appContext).areNotificationsEnabled()

    companion object {
        @Volatile
        private var instance: UpdateManager? = null

        /**
         * The process-wide manager.
         *
         * Created once because outliving the screens is its entire purpose; a
         * per-screen instance would reintroduce the lost-progress bug this
         * class exists to fix.
         */
        fun get(context: Context): UpdateManager {
            instance?.let { return it }
            return synchronized(this) {
                instance ?: run {
                    val container = AppGraph.require()
                    UpdateManager(
                        context.applicationContext,
                        container.api,
                        container.baseUrl,
                        container.session,
                    ).also { instance = it }
                }
            }
        }
    }
}

/** The `GET /releases/latest` call, kept apart from the transfer logic. */
internal class ReleaseCheck(
    private val api: ApiClient,
    private val baseUrl: String,
    private val tokens: TokenStore,
) {
    /**
     * Returns the newer release, or null when already current.
     *
     * 204 is a normal answer meaning "nothing newer", not an error: treating it
     * as one would show a spurious failure on every check.
     */
    suspend fun latest(retried: Boolean = false): ReleaseInfo? {
        val url = "$baseUrl/api/v1/releases/latest?current_version_code=${BuildConfig.VERSION_CODE}"
        val usedToken = tokens.accessToken()
        val request = Request.Builder()
            .url(url)
            .apply { tokens.accessToken()?.let { header("Authorization", "Bearer $it") } }
            .get()
            .build()

        val client = api.httpClient().newBuilder().readTimeout(30, TimeUnit.SECONDS).build()
        client.newCall(request).awaitResponse().use { resp ->
            when (resp.code) {
                204 -> return null
                200 -> {
                    val body = resp.body.string()
                    return runCatching {
                        api.json().decodeFromString(
                            Envelope.serializer(ReleaseInfo.serializer()),
                            body,
                        ).data
                    }.getOrNull()
                }
                401 -> {
                    // The token may simply be stale; one refresh is worth a try
                    // before declaring the session over.
                    if (retried) throw app.godregion.mobile.data.net.SessionExpiredException()
                    resp.close()
                    api.refreshSession(usedToken)
                    return latest(retried = true)
                }
                else -> throw ApiException(
                    resp.code, "UPDATE_CHECK_FAILED", "检查更新失败（${resp.code}）",
                )
            }
        }
    }
}
