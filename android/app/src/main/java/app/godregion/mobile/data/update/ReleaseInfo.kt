package app.godregion.mobile.data.update

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** A published build the client may upgrade to. */
@Serializable
data class ReleaseInfo(
    val id: String = "",
    @SerialName("version_code") val versionCode: Int = 0,
    @SerialName("version_name") val versionName: String = "",
    @SerialName("min_sdk") val minSdk: Int = 26,
    @SerialName("min_supported_code") val minSupportedCode: Int = 1,
    @SerialName("apk_media_id") val apkMediaId: String = "",
    val sha256: String = "",
    @SerialName("signing_cert_sha256") val signingCertSha256: String = "",
    val notes: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0,
    @SerialName("published_at") val publishedAt: String = "",
) {
    /** A human-readable size for the confirmation prompt. */
    val sizeLabel: String
        get() = when {
            sizeBytes >= 1 shl 20 -> "%.1f MB".format(sizeBytes / 1048576.0)
            sizeBytes > 0 -> "${sizeBytes / 1024} KB"
            else -> "未知大小"
        }
}
