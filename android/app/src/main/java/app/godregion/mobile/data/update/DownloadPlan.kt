package app.godregion.mobile.data.update

/**
 * What is already on disk for an interrupted download.
 *
 * [releaseId] and [sha256] are recorded with the bytes because a partial file is
 * only worth keeping if it is known to belong to the build being fetched: a
 * resume that appends new bytes to an unrelated leftover produces a file that
 * fails verification and wastes the whole transfer.
 */
data class PartialInfo(
    val bytes: Long,
    val releaseId: String,
    val sha256: String,
)

/** How the next attempt should use whatever is already on disk. */
sealed interface DownloadPlan {
    /** Start from zero. [reason] is diagnostic, not user-facing copy. */
    data class Fresh(val reason: String) : DownloadPlan

    /** Keep the existing bytes and ask the server for the rest. */
    data class Resume(val offset: Long) : DownloadPlan
}

/**
 * Decides whether an existing partial file may be resumed.
 *
 * Resuming is refused in every case where the remaining bytes could not be
 * shown to belong to the same build: trusting a partial that cannot be
 * identified would silently corrupt the download and only surface as a
 * checksum error at the very end.
 */
fun planDownload(
    releaseId: String,
    sha256: String,
    totalBytes: Long,
    partial: PartialInfo?,
): DownloadPlan {
    if (partial == null) return DownloadPlan.Fresh("没有未完成的下载")
    if (partial.releaseId != releaseId) return DownloadPlan.Fresh("未完成文件属于其他版本")
    if (sha256.isBlank()) return DownloadPlan.Fresh("缺少校验值，无法确认续传内容")
    if (!partial.sha256.equals(sha256, ignoreCase = true)) {
        return DownloadPlan.Fresh("未完成文件的校验值与当前版本不一致")
    }
    if (partial.bytes <= 0) return DownloadPlan.Fresh("未完成文件为空")
    // A file that already claims to be complete is not a resume candidate: it
    // either passed verification (and would have been renamed) or it is wrong,
    // in which case appending to it cannot help.
    if (totalBytes > 0 && partial.bytes >= totalBytes) {
        return DownloadPlan.Fresh("未完成文件已达到完整大小")
    }
    return DownloadPlan.Resume(partial.bytes)
}

/** The byte range a server reported for a partial-content response. */
data class ContentRange(val start: Long, val total: Long)

/**
 * Parses `Content-Range: bytes 100-999/1000`.
 *
 * The total may be `*` when the server does not know the final length; that is
 * reported as 0 so callers fall back to the length from the release metadata
 * rather than treating the file as zero bytes long.
 */
fun parseContentRange(value: String?): ContentRange? {
    if (value.isNullOrBlank()) return null
    val trimmed = value.trim()
    if (!trimmed.startsWith("bytes", ignoreCase = true)) return null
    val spec = trimmed.substring(5).trim()
    val slash = spec.indexOf('/')
    if (slash < 0) return null
    val range = spec.substring(0, slash).trim()
    val totalText = spec.substring(slash + 1).trim()
    val dash = range.indexOf('-')
    if (dash < 0) return null
    val start = range.substring(0, dash).trim().toLongOrNull() ?: return null
    val total = if (totalText == "*") 0L else totalText.toLongOrNull() ?: return null
    return ContentRange(start, total)
}
