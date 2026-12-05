package app.godregion.mobile.data.update

import org.junit.Assert.*
import org.junit.Test

class ReleaseReminderTest {
    private val release = ReleaseInfo(id = "r16", versionCode = 16)
    @Test fun onlyNewerUnannouncedCompatibleBuildsAreNotified() {
        assertTrue(shouldAnnounceRelease(release, 15, 0, 34))
        assertFalse(shouldAnnounceRelease(release, 16, 0, 34))
        assertFalse(shouldAnnounceRelease(release, 17, 0, 34))
        assertFalse(shouldAnnounceRelease(release, 15, 16, 34))
        assertFalse(shouldAnnounceRelease(release, 15, 17, 34))
        assertFalse(shouldAnnounceRelease(release.copy(minSdk = 35), 15, 0, 34))
    }
    @Test fun newerReleaseAfterEarlierAnnouncementIsNotified() {
        assertTrue(shouldAnnounceRelease(release.copy(id = "r17", versionCode = 17), 15, 16, 34))
    }
    @Test fun noReleaseOrMalformedMetadataIsNotAnnounced() {
        assertFalse(shouldAnnounceRelease(null, 15, 0, 34))
        assertFalse(shouldAnnounceRelease(release.copy(id = ""), 15, 0, 34))
    }
}
