package app.godregion.mobile.data.update

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat

/**
 * Keeps an in-progress update download alive while the app is in the
 * background.
 *
 * A download started from the settings screen would otherwise be subject to
 * background limits the moment the user switches away: the process can be
 * frozen, and a 22 MB transfer over a phone connection is long enough for that
 * to matter. Running it in a foreground service with a visible progress
 * notification is the supported way to say "this is still happening", and the
 * notification is also how the user can tell.
 *
 * The service deliberately owns no state. The download lives in
 * [UpdateManager]; this only holds the process up and shows the notification,
 * so the service stopping can never lose progress.
 */
class UpdateDownloadService : Service() {

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_START -> start()
            ACTION_STOP -> stopSelf()
        }
        // Not sticky: if the process is killed the transfer is over anyway, and
        // a restarted service with no work would leave a stuck notification.
        return START_NOT_STICKY
    }

    private fun start() {
        UpdateNotifications.ensureChannels(this)
        val manager = UpdateManager.get(this)
        val snapshot = manager.state.value
        val versionName = when (snapshot) {
            is UpdateState.Downloading -> snapshot.release.versionName
            is UpdateState.Available -> snapshot.release.versionName
            else -> ""
        }
        val notification = UpdateNotifications.progress(
            this,
            versionName,
            received = (snapshot as? UpdateState.Downloading)?.received ?: 0,
            total = (snapshot as? UpdateState.Downloading)?.total ?: 0,
        )
        ServiceCompat.startForeground(
            this,
            UpdateNotifications.ID_PROGRESS,
            notification,
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                // dataSync is the documented type for a user-initiated file
                // transfer. It is declared in the manifest and is what this
                // service actually does — no stand-in type is used to buy
                // indefinite runtime.
                ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC
            } else {
                0
            },
        )
    }

    override fun onDestroy() {
        // The notification is tied to the work: leaving it behind after the
        // transfer stops would show progress that is not happening.
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        super.onDestroy()
    }

    companion object {
        const val ACTION_START = "app.godregion.mobile.update.START"
        const val ACTION_STOP = "app.godregion.mobile.update.STOP"

        /**
         * Brings the service up.
         *
         * Failures are swallowed on purpose: a device that refuses the service
         * start (some custom ROMs restrict foreground services) must still be
         * able to download while the app is open, so this is an upgrade to the
         * transfer's survival, not a precondition for it.
         */
        fun start(context: Context) {
            val intent = Intent(context, UpdateDownloadService::class.java).setAction(ACTION_START)
            runCatching { ContextCompat.startForegroundService(context, intent) }
        }

        /**
         * Takes the service (and its notification) down.
         *
         * Sent as a message rather than started: on Android 8+ a background
         * app may not call startService at all, and starting a foreground
         * service only to stop it would flash a notification.
         */
        fun stop(context: Context) {
            runCatching {
                // The notification is cancelled here rather than relying only on
                // onDestroy, so it disappears even if the service was never
                // actually started.
                androidx.core.app.NotificationManagerCompat.from(context)
                    .cancel(UpdateNotifications.ID_PROGRESS)
                context.stopService(Intent(context, UpdateDownloadService::class.java))
            }
        }

        /** Updates the progress notification without restarting the service. */
        fun update(context: Context, state: UpdateState) {
            val manager = context.getSystemService(android.app.NotificationManager::class.java)
                ?: return
            if (state !is UpdateState.Downloading) return
            runCatching {
                manager.notify(
                    UpdateNotifications.ID_PROGRESS,
                    UpdateNotifications.progress(
                        context, state.release.versionName, state.received, state.total,
                    ),
                )
            }
        }
    }
}
