package app.godregion.mobile.data.notifications

import android.content.Context
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import app.godregion.mobile.R

/** Every notification uses the current app emblem, in Android's alpha-only format. */
internal object NotificationBranding {
    fun builder(context: Context, channel: String): NotificationCompat.Builder =
        NotificationCompat.Builder(context, channel)
            .setSmallIcon(R.drawable.ic_notification)
            .setColor(ContextCompat.getColor(context, R.color.launcher_background))
}
