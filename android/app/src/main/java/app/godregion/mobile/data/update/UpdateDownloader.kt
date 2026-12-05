package app.godregion.mobile.data.update

import android.content.Context
import app.godregion.mobile.data.net.ApiClient
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.TokenStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

/** Bookkeeping stored next to a partial download so it can be identified later. */
@Serializable
private data class PartialMeta(
    val releaseId: String = "",
    val sha256: String = "",
    val versionCode: Int = 0,
)

/**
 * Downloads and verifies a release's APK.
 *
 * Two properties matter more than speed here:
 *
 *  - an interrupted transfer keeps its bytes, so returning to the screen (or a
 *    dropped connection) continues instead of restarting a 22 MB download;
 *  - nothing is handed to the installer until the digest and the file's own
 *    signing certificate have both been checked.
 *
 * Progress is reported as an absolute byte count rather than a delta so the
 * caller never has to reconstruct where the transfer is.
 */
class UpdateDownloader(
    context: Context,
    private val api: ApiClient,
    private val baseUrl: String,
    private val tokens: TokenStore,
) {

    private val appContext = context.applicationContext
    private val json = Json { ignoreUnknownKeys = true }

    private val dir: File
        get() = File(appContext.cacheDir, "updates").apply { mkdirs() }

    /** The finished, verified APK. */
    fun finalFile(release: ReleaseInfo): File =
        File(dir, "god-region-${release.versionCode}.apk")

    private fun partFile(release: ReleaseInfo): File =
        File(dir, "god-region-${release.versionCode}.apk.part")

    private fun metaFile(release: ReleaseInfo): File =
        File(dir, "god-region-${release.versionCode}.apk.part.meta")

    /**
     * Describes an existing partial download, or null when there is none that
     * can be trusted.
     *
     * A `.part` file whose sidecar is missing or unreadable is deleted rather
     * than guessed at: bytes that cannot be identified cannot be safely
     * appended to.
     */
    fun partial(release: ReleaseInfo): PartialInfo? {
        val part = partFile(release)
        if (!part.exists()) return null
        val meta = readMeta(release)
        if (meta == null) {
            // Unidentifiable leftovers are removed so they cannot later be
            // mistaken for a usable resume point (or fill the cache forever).
            part.delete()
            return null
        }
        return PartialInfo(bytes = part.length(), releaseId = meta.releaseId, sha256 = meta.sha256)
    }

    /**
     * Returns the finished APK if a verified one is already on disk.
     *
     * This is what makes leaving and re-entering the settings screen show
     * "ready to install" instead of offering the download again.
     */
    fun completedFile(release: ReleaseInfo): File? {
        val file = finalFile(release)
        if (!file.exists()) return null
        if (release.sizeBytes > 0 && file.length() != release.sizeBytes) {
            file.delete()
            return null
        }
        val actual = sha256Of(file)
        if (release.sha256.isNotBlank() && !actual.equals(release.sha256, ignoreCase = true)) {
            file.delete()
            return null
        }
        return file
    }

    /** Drops a partial download, e.g. when the user asks to start over. */
    fun discardPartial(release: ReleaseInfo) {
        partFile(release).delete()
        metaFile(release).delete()
    }

    /** The digest of a file, or an empty string when it cannot be read. */
    fun sha256Of(file: File): String = runCatching {
        val digest = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { input ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(buf)
                if (n <= 0) break
                digest.update(buf, 0, n)
            }
        }
        digest.digest().joinToString("") { "%02x".format(it) }
    }.getOrDefault("")

    /**
     * Fetches the APK, resuming from whatever is already on disk.
     *
     * @param onProgress called with (bytes on disk, total bytes, resumed).
     * @throws ApiException when the transfer cannot be continued.
     */
    suspend fun download(
        release: ReleaseInfo,
        onProgress: (received: Long, total: Long, resumed: Boolean) -> Unit,
    ): File = withContext(Dispatchers.IO) {
        // A previous run may already have produced the verified file; that is
        // the whole point of the state surviving the screen.
        completedFile(release)?.let { return@withContext it }

        val plan = planDownload(
            releaseId = release.id,
            sha256 = release.sha256,
            totalBytes = release.sizeBytes,
            partial = partial(release),
        )

        val part = partFile(release)
        var offset = when (plan) {
            is DownloadPlan.Fresh -> 0L
            is DownloadPlan.Resume -> plan.offset
        }
        // Restarting deletes here rather than at the start of the attempt, so a
        // fresh start is deliberate instead of accidental.
        if (offset == 0L && part.exists()) part.delete()

        // The digest is seeded with the bytes already on disk so the value
        // computed at the end covers the whole file, not just this attempt's
        // share. Seeding into a scratch instance keeps a failed seed from
        // leaving stale bytes in the digest that would fail verification.
        var digest = MessageDigest.getInstance("SHA-256")
        if (offset > 0) {
            val seeded = MessageDigest.getInstance("SHA-256")
            if (seedDigest(part, offset, seeded)) {
                digest = seeded
            } else {
                // The file no longer holds what it claimed; start over rather
                // than append to bytes that cannot be accounted for.
                offset = 0
                part.delete()
            }
        }
        var resumed = offset > 0

        writeMeta(release, PartialMeta(release.id, release.sha256, release.versionCode))

        val request = Request.Builder()
            .url("$baseUrl/api/v1/releases/${release.id}/apk")
            .apply {
                tokens.accessToken()?.let { header("Authorization", "Bearer $it") }
                if (offset > 0) header("Range", "bytes=$offset-")
            }
            .get()
            .build()

        val call = api.httpClient().newBuilder()
            .readTimeout(60, TimeUnit.SECONDS)
            .build()
            .newCall(request)

        // Cancellation must abort the socket promptly, otherwise a paused
        // transfer would hold the connection — and its notification — open
        // until the next timeout.
        val job = currentCoroutineContext()[Job]
        val cancelHandle = job?.invokeOnCompletion { cause ->
            if (cause is CancellationException) call.cancel()
        }

        try {
            call.execute().use { resp ->
                when (resp.code) {
                    200 -> {
                        // The server ignored the Range header: the body is the
                        // whole file, so earlier bytes are discarded instead of
                        // being appended to.
                        offset = 0
                        resumed = false
                        digest.reset()
                        part.delete()
                    }
                    206 -> {
                        val range = parseContentRange(resp.header("Content-Range"))
                        // Appending a body that does not begin where the file
                        // ends would corrupt it silently, so a mismatched range
                        // is refused rather than trusted.
                        if (range == null || range.start != offset) {
                            throw ApiException(0, "RANGE_MISMATCH",
                                "服务器返回的续传位置不符，请重试")
                        }
                    }
                    401 -> throw ApiException(401, "SESSION_EXPIRED", "登录状态已失效，请重新登录")
                    416 -> {
                        // "Range not satisfiable" while holding the full length
                        // usually means the file is already complete; let the
                        // digest decide instead of failing blindly.
                        if (matchesRelease(release, part)) {
                            return@withContext promote(release, part)
                        }
                        discardPartial(release)
                        throw ApiException(0, "DOWNLOAD_FAILED", "下载中断，请重新下载")
                    }
                    else -> throw ApiException(resp.code, "DOWNLOAD_FAILED", "下载失败（${resp.code}）")
                }

                var total = release.sizeBytes
                if (resp.code == 206) {
                    val range = parseContentRange(resp.header("Content-Range"))
                    if (range != null && range.total > 0) total = range.total
                }
                val body = resp.body
                if (total <= 0) total = body.contentLength().takeIf { it > 0 } ?: 0

                var received = offset
                onProgress(received, total, resumed)

                FileOutputStream(part, offset > 0).use { out ->
                    val buf = ByteArray(64 * 1024)
                    val input = body.byteStream()
                    while (true) {
                        // Checked between chunks so a pause stops at a chunk
                        // boundary rather than after the entire file.
                        currentCoroutineContext().ensureActive()
                        val n = input.read(buf)
                        if (n <= 0) break
                        out.write(buf, 0, n)
                        digest.update(buf, 0, n)
                        received += n
                        onProgress(received, total, resumed)
                    }
                    out.flush()
                    out.fd.sync()
                }

                // A body that ends early is a truncated transfer, not a bad
                // build: the bytes received so far are exactly the prefix of the
                // file, so they are kept and the next attempt continues from
                // them. Discarding here would throw away a mostly-complete
                // download because the server or the network stopped talking.
                if (total > 0 && received < total) {
                    throw ApiException(0, "TRUNCATED",
                        "网络中断，已保留进度，可继续下载", retryable = true)
                }

                val actual = digest.digest().joinToString("") { "%02x".format(it) }
                if (release.sha256.isNotBlank() && !actual.equals(release.sha256, ignoreCase = true)) {
                    // The length was right but the content was not, so this is
                    // not a partial of the expected build: keeping it would only
                    // mislead the next resume.
                    discardPartial(release)
                    throw ApiException(0, "CHECKSUM_MISMATCH", "安装包校验失败，可能下载不完整，请重试")
                }
                if (release.sizeBytes > 0 && part.length() != release.sizeBytes) {
                    discardPartial(release)
                    throw ApiException(0, "SIZE_MISMATCH", "安装包大小不符，可能下载不完整")
                }
            }
        } catch (e: CancellationException) {
            // Paused on purpose: the bytes stay, and the sidecar keeps them
            // identifiable for the next attempt.
            throw e
        } catch (e: IOException) {
            // A socket error caused by our own cancellation must not surface as
            // a download failure.
            currentCoroutineContext().ensureActive()
            throw ApiException(0, "NETWORK", "网络中断，已保留进度，可继续下载", retryable = true)
        } finally {
            cancelHandle?.dispose()
        }

        promote(release, part)
    }

    /**
     * Feeds the first [length] bytes of [part] into [digest].
     *
     * Returns false when the file is shorter than expected, which means the
     * digest no longer describes what is on disk.
     */
    private fun seedDigest(part: File, length: Long, digest: MessageDigest): Boolean {
        if (!part.exists() || part.length() < length) return false
        var left = length
        part.inputStream().use { input ->
            val buf = ByteArray(64 * 1024)
            while (left > 0) {
                val n = input.read(buf, 0, minOf(buf.size.toLong(), left).toInt())
                if (n <= 0) return false
                digest.update(buf, 0, n)
                left -= n
            }
        }
        return true
    }

    /** Whether a file on disk matches the published digest and length. */
    private fun matchesRelease(release: ReleaseInfo, file: File): Boolean {
        if (!file.exists()) return false
        if (release.sizeBytes > 0 && file.length() != release.sizeBytes) return false
        if (release.sha256.isBlank()) return false
        return sha256Of(file).equals(release.sha256, ignoreCase = true)
    }

    /** Moves a verified `.part` file into place and clears its sidecar. */
    private fun promote(release: ReleaseInfo, part: File): File {
        val target = finalFile(release)
        target.delete()
        if (!part.renameTo(target)) {
            discardPartial(release)
            throw ApiException(0, "DOWNLOAD_FAILED", "无法保存安装包")
        }
        metaFile(release).delete()
        return target
    }

    private fun readMeta(release: ReleaseInfo): PartialMeta? = runCatching {
        val f = metaFile(release)
        if (!f.exists()) return@runCatching null
        json.decodeFromString(PartialMeta.serializer(), f.readText())
    }.getOrNull()

    private fun writeMeta(release: ReleaseInfo, meta: PartialMeta) {
        runCatching {
            metaFile(release).writeText(json.encodeToString(PartialMeta.serializer(), meta))
        }
    }

    /** Removes leftover files from superseded versions, keeping [release]. */
    fun pruneExcept(release: ReleaseInfo) {
        val keepPrefix = "god-region-${release.versionCode}.apk"
        runCatching {
            dir.listFiles()?.forEach { f ->
                if (f.name.startsWith("god-region-") && !f.name.startsWith(keepPrefix)) f.delete()
            }
        }
    }
}
