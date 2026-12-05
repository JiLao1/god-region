package app.godregion.mobile.data.update

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import java.io.File
import java.security.MessageDigest

/**
 * Hands a verified APK to the system installer.
 *
 * Android has no silent-install path for an ordinary app, so the user always
 * confirms. This class only prepares the handoff; it never pretends an install
 * happened.
 */
class InstallSource(private val context: Context) {

    /** Opens the system installer for a downloaded APK. */
    fun install(apk: File) {
        // The file is shared through FileProvider: handing out a raw path would
        // fail on current Android versions and is not permitted anyway.
        val uri: Uri = FileProvider.getUriForFile(
            context,
            "${context.packageName}.fileprovider",
            apk,
        )
        val intent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "application/vnd.android.package-archive")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        runCatching { context.startActivity(intent) }
    }

    /**
     * Whether the user has allowed installs from this app.
     *
     * Reported rather than worked around: a button that appears to do nothing
     * because the permission is missing is worse than saying so.
     */
    fun canInstallPackages(): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return true
        return context.packageManager.canRequestPackageInstalls()
    }

    /** Opens the system setting where install permission is granted. */
    fun openInstallPermissionSettings() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val intent = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES).apply {
            data = Uri.parse("package:${context.packageName}")
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        runCatching { context.startActivity(intent) }
    }
}

/**
 * Reads and compares APK signing certificates.
 *
 * This is the check that makes an update channel safe: the digest published by
 * the same server that served the file cannot prove who built it. Comparing the
 * downloaded APK's certificate against the running app's own means only a build
 * signed with the same key can ever be offered for install.
 */
object UpdateCertificates {

    /**
     * The APK's signing certificate digest, or null when it cannot be read.
     *
     * `getPackageArchiveInfo` inspects the archive itself rather than trusting
     * anything the file claims about itself.
     */
    fun certSha256(context: Context, apk: File): String? = runCatching {
        val pm = context.packageManager
        val flags = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            PackageManager.GET_SIGNING_CERTIFICATES
        } else {
            @Suppress("DEPRECATION")
            PackageManager.GET_SIGNATURES
        }
        val info = pm.getPackageArchiveInfo(apk.absolutePath, flags) ?: return null
        val signatures = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            info.signingInfo?.apkContentsSigners
        } else {
            @Suppress("DEPRECATION")
            info.signatures
        }
        val sig = signatures?.firstOrNull() ?: return null
        MessageDigest.getInstance("SHA-256")
            .digest(sig.toByteArray())
            .joinToString("") { "%02x".format(it) }
    }.getOrNull()

    /**
     * Whether [apk] is signed by the same key as the installed app.
     *
     * A package with a different signature cannot upgrade this app; Android
     * refuses the install. Catching it here turns an opaque installer failure
     * into a clear message, and stops an unrelated APK from ever being offered.
     */
    fun matchesInstalledApp(context: Context, apk: File): Boolean {
        val candidate = certSha256(context, apk) ?: return false
        val installed = installedCertSha256(context) ?: return false
        return candidate.equals(installed, ignoreCase = true)
    }

    /** The running app's own signing certificate digest. */
    fun installedCertSha256(context: Context): String? = runCatching {
        val pm = context.packageManager
        val name = context.packageName
        val signatures = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            pm.getPackageInfo(name, PackageManager.GET_SIGNING_CERTIFICATES)
                .signingInfo?.apkContentsSigners
        } else {
            @Suppress("DEPRECATION")
            pm.getPackageInfo(name, PackageManager.GET_SIGNATURES).signatures
        }
        val sig = signatures?.firstOrNull() ?: return null
        MessageDigest.getInstance("SHA-256")
            .digest(sig.toByteArray())
            .joinToString("") { "%02x".format(it) }
    }.getOrNull()
}
