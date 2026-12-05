package app.godregion.mobile.data.media

import android.content.ContentResolver
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.ImageDecoder
import android.graphics.Matrix
import android.graphics.Paint
import android.net.Uri
import android.os.Build
import androidx.exifinterface.media.ExifInterface
import java.io.ByteArrayOutputStream

/**
 * Turns whatever the picker hands back into an avatar the server will accept.
 *
 * Two facts drive this. The avatar upload is capped at 1 MiB, and a phone
 * camera picture is several megabytes of pixels that will never be drawn larger
 * than a circle some 52dp across. So the image is decoded downsampled, rotated
 * upright, drawn onto an opaque background and re-encoded as JPEG, and the
 * result is measured rather than assumed — the reservation is refused with a
 * 413 if the bytes are too big, so the size has to be right before sending.
 */
object AvatarImage {
    /** Mirrors media.MaxAvatarBytes on the server. */
    const val MAX_BYTES = 1L shl 20

    /** Plenty for a circle that is never drawn wider than ~72dp. */
    const val MAX_SIDE = 512

    /** JPEG quality ladder, largest first, used until the result fits. */
    private val QUALITY_STEPS = intArrayOf(88, 78, 68, 55, 42)

    /**
     * Power-of-two factor that keeps both sides at or above [maxSide].
     *
     * Rounding down to a power of two is what `inSampleSize` requires; the exact
     * final size is reached afterwards by scaling the decoded bitmap.
     */
    fun sampleSizeFor(width: Int, height: Int, maxSide: Int = MAX_SIDE): Int {
        if (width <= 0 || height <= 0) return 1
        var w = width
        var h = height
        var sample = 1
        while (w / 2 >= maxSide && h / 2 >= maxSide) {
            w /= 2
            h /= 2
            sample *= 2
        }
        return sample
    }

    /**
     * Decodes, rotates, scales and compresses one picture.
     *
     * Returns the encoded bytes, or null when the URI cannot be read as an
     * image at all — an unreadable selection is a user-facing error, not a
     * crash, so the caller reports it instead.
     */
    fun encode(resolver: ContentResolver, uri: Uri, maxBytes: Long = MAX_BYTES): ByteArray? {
        val decoded = decodeUpright(resolver, uri) ?: return null
        // Each step hands its input to the next: scaleToFit and flatten recycle
        // what they replace, so only the last bitmap is left to free here.
        val opaque = flatten(scaleToFit(decoded))
        return try {
            compressToFit(opaque, maxBytes)
        } finally {
            opaque.recycle()
        }
    }

    /** Decodes the URI at a reduced size and applies the EXIF rotation. */
    private fun decodeUpright(resolver: ContentResolver, uri: Uri): Bitmap? {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            val source = ImageDecoder.createSource(resolver, uri)
            // ImageDecoder applies the orientation itself, so no matrix is
            // needed here; the sample size is set for the same memory reason.
            return runCatching {
                ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
                    decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
                    val size = info.size
                    decoder.setTargetSampleSize(
                        sampleSizeFor(size.width, size.height),
                    )
                }
            }.getOrNull()
        }
        // Android 8 and 9: bounds first, then one decode at the right scale.
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) } ?: return null
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
        val options = BitmapFactory.Options().apply {
            inSampleSize = sampleSizeFor(bounds.outWidth, bounds.outHeight)
        }
        val bitmap = resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, options) }
            ?: return null
        return rotate(bitmap, resolver, uri)
    }

    /** Applies the EXIF orientation that BitmapFactory ignores before API 28. */
    private fun rotate(bitmap: Bitmap, resolver: ContentResolver, uri: Uri): Bitmap {
        val orientation = runCatching {
            resolver.openInputStream(uri)?.use { ExifInterface(it).getAttributeInt(
                ExifInterface.TAG_ORIENTATION, ExifInterface.ORIENTATION_NORMAL,
            ) }
        }.getOrNull() ?: ExifInterface.ORIENTATION_NORMAL

        val matrix = Matrix()
        when (orientation) {
            ExifInterface.ORIENTATION_ROTATE_90 -> matrix.postRotate(90f)
            ExifInterface.ORIENTATION_ROTATE_180 -> matrix.postRotate(180f)
            ExifInterface.ORIENTATION_ROTATE_270 -> matrix.postRotate(270f)
            ExifInterface.ORIENTATION_FLIP_HORIZONTAL -> matrix.postScale(-1f, 1f)
            ExifInterface.ORIENTATION_FLIP_VERTICAL -> matrix.postScale(1f, -1f)
            else -> return bitmap
        }
        val rotated = runCatching {
            Bitmap.createBitmap(bitmap, 0, 0, bitmap.width, bitmap.height, matrix, true)
        }.getOrNull() ?: return bitmap
        if (rotated != bitmap) bitmap.recycle()
        return rotated
    }

    /** Brings the longest side down to [MAX_SIDE], keeping the aspect ratio. */
    private fun scaleToFit(bitmap: Bitmap): Bitmap {
        val longest = maxOf(bitmap.width, bitmap.height)
        if (longest <= MAX_SIDE) return bitmap
        val ratio = MAX_SIDE.toFloat() / longest
        val target = Bitmap.createScaledBitmap(
            bitmap,
            (bitmap.width * ratio).toInt().coerceAtLeast(1),
            (bitmap.height * ratio).toInt().coerceAtLeast(1),
            true,
        )
        if (target != bitmap) bitmap.recycle()
        return target
    }

    /**
     * Draws the picture onto white.
     *
     * JPEG has no transparency, and the encoder turns a transparent pixel black.
     * A PNG avatar with a transparent background would come out with black
     * corners, so the alpha is resolved deliberately instead.
     */
    private fun flatten(bitmap: Bitmap): Bitmap {
        val opaque = Bitmap.createBitmap(bitmap.width, bitmap.height, Bitmap.Config.ARGB_8888)
        val paint = Paint().apply { isFilterBitmap = true }
        Canvas(opaque).apply {
            drawColor(Color.WHITE)
            drawBitmap(bitmap, 0f, 0f, paint)
        }
        bitmap.recycle()
        return opaque
    }

    /** Re-encodes as JPEG, stepping the quality down until it fits [maxBytes]. */
    private fun compressToFit(bitmap: Bitmap, maxBytes: Long): ByteArray {
        var smallest: ByteArray? = null
        for (quality in QUALITY_STEPS) {
            val out = ByteArrayOutputStream()
            bitmap.compress(Bitmap.CompressFormat.JPEG, quality, out)
            val bytes = out.toByteArray()
            if (smallest == null || bytes.size < smallest.size) smallest = bytes
            if (bytes.size <= maxBytes) return bytes
        }
        // Every step was too large. Returning the smallest at least gives the
        // server something to judge: it refuses with a clear message rather
        // than the upload failing for an unexplained reason.
        return smallest ?: ByteArray(0)
    }
}
