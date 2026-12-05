package app.godregion.mobile.data.tongji

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * One timetable record exactly as the teaching system publishes it.
 *
 * Field names mirror the page's own payload so a fixture copied from the real
 * page decodes without translation. Everything is optional because the page
 * omits fields it has no value for.
 */
@Serializable
data class TongjiLesson(
    @SerialName("dayOfWeek") val dayOfWeek: Int = 0,
    @SerialName("timeStart") val timeStart: Int = 0,
    @SerialName("timeEnd") val timeEnd: Int = 0,
    // The page already publishes weeks as integers, so nothing has to parse
    // "[1, 3, 5]" here. weekNum keeps the original text for display and for
    // distinguishing two same-slot records that differ only by week set.
    val weeks: List<Int> = emptyList(),
    @SerialName("weekNum") val weekNum: String = "",
    @SerialName("weekstr") val weekstr: String = "",
    @SerialName("courseName") val courseName: String = "",
    @SerialName("courseCode") val courseCode: String = "",
    @SerialName("newCourseCode") val newCourseCode: String = "",
    @SerialName("classCode") val classCode: String = "",
    @SerialName("newClassCode") val newClassCode: String = "",
    @SerialName("className") val className: String = "",
    @SerialName("teachingClassId") val teachingClassId: Long = 0,
    @SerialName("teacherName") val teacherName: String = "",
    @SerialName("roomId") val roomId: String = "",
    @SerialName("roomIdI18n") val roomName: String = "",
    val campus: String = "",
    @SerialName("campusI18n") val campusName: String = "",
    // Deliberately ignored: popover/newPopover/timeAndRoom/timeTab/value/rowend/
    // remove/redcolor are display strings derived from the fields above. Keeping
    // them would duplicate state that can drift out of sync.
)

/** One scheduled slot with its own week set. */
@Serializable
data class AdapterMeeting(
    @SerialName("source_meeting_key") val sourceMeetingKey: String,
    val weekday: Int,
    @SerialName("start_period") val startPeriod: Int,
    @SerialName("end_period") val endPeriod: Int,
    val weeks: List<Int>,
    @SerialName("weeks_raw") val weeksRaw: String = "",
    val location: String = "",
)

/** One teaching class, assembled from its records. */
@Serializable
data class AdapterCourse(
    @SerialName("logical_key") val logicalKey: String,
    @SerialName("course_code") val courseCode: String = "",
    @SerialName("section_code") val sectionCode: String = "",
    val title: String,
    val teacher: String = "",
    val campus: String = "",
    val meetings: List<AdapterMeeting>,
)

/** A problem found in one course, reported per row rather than failing all. */
data class AdapterIssue(
    val courseIndex: Int,
    val courseTitle: String,
    val field: String,
    val message: String,
)

/** The normalised result handed to the import wizard. */
data class ImportDraft(
    val adapterVersion: String,
    val sourceKind: String,
    val courses: List<AdapterCourse>,
    val issues: List<AdapterIssue>,
)

/** Facts used to decide whether a page is really the verified timetable page. */
data class PageFingerprint(
    val url: String,
    val title: String,
    val lessonCount: Int,
)

/** Raised when a page does not look like the verified timetable page. */
class PageUnrecognisedException(message: String) : Exception(message)

/** Raised when a recognised page yields no records at all. */
class NoRecordsException(message: String) : Exception(message)
