package app.godregion.mobile.data.update

import java.io.File

/**
 * Where an update attempt got to.
 *
 * The state is held by a process-wide manager rather than by the settings
 * screen, so it still describes reality after the user navigates away and
 * comes back: a download that is running when the screen closes is still
 * running, and the screen must find it rather than start over.
 */
sealed interface UpdateState {
    data object Idle : UpdateState

    data object Checking : UpdateState

    data object UpToDate : UpdateState

    /**
     * A newer build is published.
     *
     * [received] is how many bytes of it are already on disk, which is what
     * lets the button say "继续下载" instead of offering to start over.
     */
    data class Available(val release: ReleaseInfo, val received: Long = 0) : UpdateState {
        val resumable: Boolean get() = received > 0
    }

    data class Downloading(
        val release: ReleaseInfo,
        val received: Long,
        val total: Long,
        /** True when this attempt continued an earlier one. */
        val resumed: Boolean = false,
    ) : UpdateState {
        val fraction: Float
            get() = if (total > 0) (received.toFloat() / total).coerceIn(0f, 1f) else 0f

        val percent: Int get() = (fraction * 100).toInt()
    }

    /** Downloaded and verified; the system installer can be opened. */
    data class ReadyToInstall(
        val file: File,
        val release: ReleaseInfo,
        val certSha256: String,
    ) : UpdateState

    /** Verified, but this app is not allowed to hand APKs to the installer yet. */
    data class NeedsPermission(
        val file: File,
        val release: ReleaseInfo,
        val certSha256: String,
    ) : UpdateState

    /**
     * The transfer stopped part-way but the bytes are kept.
     *
     * Used for both a deliberate pause and a dropped connection: in each case
     * the useful thing to offer is to carry on from where it stopped.
     */
    data class Interrupted(
        val release: ReleaseInfo,
        val received: Long,
        val message: String,
    ) : UpdateState

    /** Nothing to keep: the attempt cannot be continued. */
    data class Failed(val message: String) : UpdateState
}
