package app.godregion.mobile.data.media

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * The sampling rule is the only part of the avatar pipeline that can be tested
 * off-device, and it is the part that decides whether a 12-megapixel photo is
 * decoded as 48 MB of pixels or as a few hundred kilobytes.
 */
class AvatarImageTest {

    @Test
    fun `a small image is not downsampled`() {
        assertEquals(1, AvatarImage.sampleSizeFor(400, 300))
        assertEquals(1, AvatarImage.sampleSizeFor(512, 512))
    }

    @Test
    fun `a camera photo is downsampled to roughly the target`() {
        // Both sides have to stay at or above the target, so 4000x3000 is
        // halved twice (to 1000x750) and never further.
        assertEquals(4, AvatarImage.sampleSizeFor(4000, 3000))
        assertEquals(8, AvatarImage.sampleSizeFor(8000, 6000))
        assertEquals(2, AvatarImage.sampleSizeFor(2048, 1536))
        // Already small enough on its short side: decoded as it is, then scaled.
        assertEquals(1, AvatarImage.sampleSizeFor(1024, 768))
    }

    @Test
    fun `the sampled result never falls below the target side`() {
        val sizes = listOf(
            400 to 300, 512 to 512, 1024 to 768, 3000 to 4000, 4000 to 3000,
            4032 to 3024, 8000 to 6000, 1 to 1, 500 to 4000,
        )
        for ((w, h) in sizes) {
            val sample = AvatarImage.sampleSizeFor(w, h)
            assertTrue("sample size must be at least 1 for ${w}x$h", sample >= 1)
            // The longest side after sampling has to stay at or above the
            // target, otherwise the avatar would be blurrier than it needs to
            // be; the exact size is reached by scaling afterwards.
            val longestAfter = maxOf(w, h) / sample
            assertTrue(
                "sampling ${w}x$h by $sample left $longestAfter, below the target",
                longestAfter >= AvatarImage.MAX_SIDE || sample == 1,
            )
        }
    }

    @Test
    fun `a degenerate dimension does not divide by zero`() {
        assertEquals(1, AvatarImage.sampleSizeFor(0, 0))
        assertEquals(1, AvatarImage.sampleSizeFor(-5, 100))
    }

    @Test
    fun `the limit matches what the server accepts`() {
        // The reservation is refused with a 413 above this, so the client has to
        // shrink below it before sending rather than discovering it afterwards.
        assertEquals(1L shl 20, AvatarImage.MAX_BYTES)
    }
}
