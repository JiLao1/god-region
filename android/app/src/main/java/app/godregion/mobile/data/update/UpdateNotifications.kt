package app.godregion.mobile.data.update

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import app.godregion.mobile.data.notifications.NotificationBranding
import androidx.core.app.NotificationCompat
import androidx.core.content.FileProvider
import app.godregion.mobile.MainActivity
import java.io.File

/**
 * Notification channels and builders for the update flow.
 *
 * Two channels rather than one: a progress bar that beeps every time it
 * advances would be a nuisance, whereas the finished download is something the
 * user asked for and should notice. Splitting them lets the progress stay
 * silent while completion alerts.
 */
object UpdateNotifications {

    /** Ongoing download progress. Low importance: visible, never audible. */
    const val CHANNEL_PROGRESS = "app_update_progress"

    /** "Download finished, ready to install". */
    const val CHANNEL_DONE = "app_update_done"

    const val ID_PROGRESS = 4001
    const val ID_DONE = 4002

    /** Creates the channels once; calling again only refreshes their wording. */
    fun ensureChannels(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        manager.createNotificationChannel(
            NotificationChannel(
                CHANNEL_PROGRESS,
                "应用更新下载",
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                description = "显示安装包下载进度，不发出声音"
                setShowBadge(false)
            },
        )
        manager.createNotificationChannel(
            NotificationChannel(
                CHANNEL_DONE,
                "应用更新",
                NotificationManager.IMPORTANCE_DEFAULT,
            ).apply {
                description = "安装包下载完成后提醒"
            },
        )
    }

    /** The ongoing progress notification shown while the service runs. */
    fun progress(context: Context, versionName: String, received: Long, total: Long): Notification {
        val percent = if (total > 0) ((received * 100) / total).toInt().coerceIn(0, 100) else 0
        val text = if (total > 0) {
            "$percent% · ${mb(received)} / ${mb(total)} MB"
        } else {
            "${mb(received)} MB"
        }
        return NotificationBranding.builder(context, CHANNEL_PROGRESS)
            .setContentTitle("正在下载更新 $versionName")
            .setContentText(text)
            .setProgress(100, percent, total <= 0)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setContentIntent(openApp(context))
            .build()
    }

    /** The finished-download notification, with a direct install action. */
    fun done(context: Context, release: ReleaseInfo, apk: File, canInstall: Boolean): Notification {
        val builder = NotificationBranding.builder(context, CHANNEL_DONE)
            .setContentTitle("更新已下载完成")
            .setContentText("God Region ${release.versionName} 可以安装了")
            .setAutoCancel(true)
            .setContentIntent(openApp(context))

        if (canInstall) {
            // Installing straight from the notification is the whole point of
            // downloading in the background; requiring the user to find the
            // settings screen again would defeat it.
            builder.addAction(
                android.R.drawable.stat_sys_download_done,
                "安装",
                installIntent(context, apk),
            )
        } else {
            builder.setContentText("需先在系统中允许安装，然后回到应用完成升级")
        }
        return builder.build()
    }

    /** A short line for the failure path, so a background failure is not silent. */
    fun failed(context: Context, message: String): Notification =
        NotificationBranding.builder(context, CHANNEL_DONE)
            .setContentTitle("更新下载中断")
            .setContentText(message)
            .setAutoCancel(true)
            .setContentIntent(openApp(context))
            .build()

    private fun openApp(context: Context): PendingIntent {
        val intent = Intent(context, MainActivity::class.java).apply {
            action = "app.godregion.OPEN_UPDATES"
            putExtra("open_updates", true)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        }
        return PendingIntent.getActivity(
            context, 0, intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
    }

    /**
     * The system-installer intent for a downloaded APK.
     *
     * The file travels through FileProvider: a raw path would be refused by the
     * installer on current Android versions.
     */
    fun installIntent(context: Context, apk: File): PendingIntent {
        val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", apk)
        val intent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "application/vnd.android.package-archive")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        return PendingIntent.getActivity(
            context, 1, intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
    }

    private fun mb(bytes: Long): String = "%.1f".format(bytes / 1048576.0)
}
