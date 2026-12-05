package app.godregion.mobile.data.update

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Tests for the resume decision.
 *
 * These matter because appending to bytes that turn out to belong to something
 * else produces a corrupt file whose only symptom is a checksum error after the
 * whole download — the most expensive possible way to find out.
 */
class DownloadPlanTest {

    private val sha = "a".repeat(64)

    private fun partial(bytes: Long, id: String = "rel-1", digest: String = sha) =
        PartialInfo(bytes = bytes, releaseId = id, sha256 = digest)

    @Test
    fun `no partial file starts from zero`() {
        val plan = planDownload("rel-1", sha, 1000, null)
        assertTrue(plan is DownloadPlan.Fresh)
    }

    @Test
    fun `matching partial file resumes at its length`() {
        val plan = planDownload("rel-1", sha, 1000, partial(400))
        assertEquals(DownloadPlan.Resume(400), plan)
    }

    @Test
    fun `a partial file from another release is not resumed`() {
        // The digest check alone would not catch this: the server may reuse a
        // version's bytes, and the id is what identifies the build.
        val plan = planDownload("rel-2", sha, 1000, partial(400, id = "rel-1"))
        assertTrue(plan is DownloadPlan.Fresh)
    }

    @Test
    fun `a partial file with a different digest is not resumed`() {
        // This is the case a republished build hits: same version, new binary.
        val plan = planDownload("rel-1", sha, 1000, partial(400, digest = "b".repeat(64)))
        assertTrue(plan is DownloadPlan.Fresh)
    }

    @Test
    fun `a partial file is not resumed when the release has no digest`() {
        val plan = planDownload("rel-1", "", 1000, partial(400))
        assertTrue(plan is DownloadPlan.Fresh)
    }

    @Test
    fun `an empty partial file is not resumed`() {
        val plan = planDownload("rel-1", sha, 1000, partial(0))
        assertTrue(plan is DownloadPlan.Fresh)
    }

    @Test
    fun `a partial file already at full size is not resumed`() {
        // Appending a zero-byte remainder would "succeed" and leave a file that
        // fails verification, so it is restarted instead.
        val plan = planDownload("rel-1", sha, 1000, partial(1000))
        assertTrue(plan is DownloadPlan.Fresh)
    }

    @Test
    fun `an oversized partial file is not resumed`() {
        val plan = planDownload("rel-1", sha, 1000, partial(1200))
        assertTrue(plan is DownloadPlan.Fresh)
    }

    @Test
    fun `an unknown total still permits resuming`() {
        // Content-Length may be absent; the digest remains the arbiter.
        val plan = planDownload("rel-1", sha, 0, partial(400))
        assertEquals(DownloadPlan.Resume(400), plan)
    }

    @Test
    fun `digest comparison ignores case`() {
        val plan = planDownload("rel-1", sha.uppercase(), 1000, partial(400, digest = sha))
        assertEquals(DownloadPlan.Resume(400), plan)
    }
}

/** Tests for the `Content-Range` header the resume depends on. */
class ContentRangeTest {

    @Test
    fun `parses a standard range`() {
        val range = parseContentRange("bytes 100-999/1000")
        assertEquals(ContentRange(100, 1000), range)
    }

    @Test
    fun `parses an unknown total`() {
        val range = parseContentRange("bytes 100-999/*")
        assertEquals(ContentRange(100, 0), range)
    }

    @Test
    fun `tolerates spacing and case`() {
        assertEquals(ContentRange(0, 500), parseContentRange("BYTES 0-499/500"))
        assertEquals(ContentRange(10, 500), parseContentRange("  bytes   10-499/500  "))
    }

    @Test
    fun `rejects a malformed header instead of guessing`() {
        // A wrong offset silently corrupts the file, so anything unparseable
        // must be refused.
        assertEquals(null, parseContentRange(null))
        assertEquals(null, parseContentRange(""))
        assertEquals(null, parseContentRange("items 1-2/3"))
        assertEquals(null, parseContentRange("bytes 1-2"))
        assertEquals(null, parseContentRange("bytes /100"))
        assertEquals(null, parseContentRange("bytes abc-2/3"))
    }
}
