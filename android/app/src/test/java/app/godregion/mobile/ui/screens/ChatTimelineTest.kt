package app.godregion.mobile.ui.screens

import app.godregion.mobile.data.model.ChatMessage
import org.junit.Assert.*
import org.junit.Test

class ChatTimelineTest {
    private fun msg(seq: Long, version: Int = 1, recalled: Boolean = false) =
        ChatMessage(id = "m$seq", seq = seq, version = version, recalled = recalled)

    @Test fun acknowledgementDoesNotSkipConcurrentIncomingMessages() {
        val progress = HistoryProgress()
        var timeline = listOf(msg(10))
        progress.acceptHistory(timeline)
        timeline = mergeTimeline(timeline, listOf(msg(12))) // our send acknowledgement
        assertEquals(10L, progress.through) // fetch after 10, not after 12
        val fetched = listOf(msg(11), msg(12))
        timeline = mergeTimeline(timeline, fetched)
        progress.acceptHistory(fetched)
        assertEquals(listOf(10L, 11L, 12L), timeline.map { it.seq })
        assertEquals(12L, progress.through)
    }

    @Test fun stalePageCannotResurrectRecall() {
        val recalled = msg(7, 2, true)
        assertEquals(listOf(recalled), mergeTimeline(listOf(recalled), listOf(msg(7))))
    }

    @Test fun olderPagesKeepNewerHistoryWithoutDuplicates() {
        val result = mergeTimeline(listOf(msg(3), msg(4)), listOf(msg(1), msg(2), msg(3)))
        assertEquals(listOf(1L, 2L, 3L, 4L), result.map { it.seq })
    }

    @Test fun cursorResetRequiresFreshHistory() {
        val progress = HistoryProgress()
        progress.acceptHistory(listOf(msg(20)))
        progress.reset()
        assertEquals(0L, progress.through)
    }
}
