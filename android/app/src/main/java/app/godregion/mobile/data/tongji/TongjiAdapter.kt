package app.godregion.mobile.data.tongji

import org.json.JSONArray
import org.json.JSONObject

/**
 * Converts the teaching system's own records into the app's standard model.
 *
 * Why the adapter lives on the device rather than the server: the school's page
 * content never leaves the phone. The server receives only normalised course
 * fields, so a school password, session cookie or raw page body has no path to
 * the backend even by accident.
 */
object TongjiAdapter {

    /** Identifies the page structure this adapter was verified against. */
    const val ADAPTER_VERSION = "tongji-webview/0.1.0"

    /** The only host the adapter accepts. */
    private const val VERIFIED_HOST = "1.tongji.edu.cn"

    /** The entry point confirmed during research. */
    private const val VERIFIED_PATH = "/GraduateStudentTimeTable"

    /**
     * Refuses any page that is not the verified timetable page.
     *
     * A page that merely fails to parse must never look like a successful
     * import of an empty timetable, which would overwrite a real one.
     */
    @Throws(PageUnrecognisedException::class, NoRecordsException::class)
    fun checkFingerprint(fp: PageFingerprint) {
        if (!fp.url.contains(VERIFIED_HOST)) {
            throw PageUnrecognisedException("域名不匹配：${fp.url}")
        }
        if (!fp.url.contains(VERIFIED_PATH)) {
            throw PageUnrecognisedException("路径不是已验证的课表页面")
        }
        if (fp.lessonCount <= 0) {
            throw NoRecordsException("未从页面中读取到任何课程记录")
        }
    }

    /**
     * Parses the array of records the page exposes.
     *
     * Throws rather than returning an empty draft when nothing parses: an empty
     * result must not be indistinguishable from a page that was never read.
     */
    @Throws(NoRecordsException::class)
    fun convert(lessons: List<TongjiLesson>): ImportDraft {
        if (lessons.isEmpty()) throw NoRecordsException("未读取到课程记录")

        val issues = mutableListOf<AdapterIssue>()
        val order = mutableListOf<String>()
        val byKey = LinkedHashMap<String, MutableCourse>()

        lessons.forEachIndexed { index, lesson ->
            val title = lesson.courseName.trim()
            if (title.isEmpty()) {
                issues += AdapterIssue(index, "", "courseName", "课程名为空，已跳过该记录")
                return@forEachIndexed
            }
            if (lesson.dayOfWeek !in 1..7) {
                issues += AdapterIssue(index, title, "dayOfWeek", "星期取值非法：${lesson.dayOfWeek}")
                return@forEachIndexed
            }
            if (lesson.timeStart <= 0 || lesson.timeEnd <= 0 || lesson.timeEnd < lesson.timeStart) {
                issues += AdapterIssue(index, title, "period",
                    "节次范围非法：${lesson.timeStart}-${lesson.timeEnd}")
                return@forEachIndexed
            }

            val weeks = normaliseWeeks(lesson.weeks)
            if (weeks.isEmpty()) {
                // Kept rather than dropped: a course the student is enrolled in
                // must not silently disappear. An empty week set is visible in
                // the preview and blocks a clean save.
                issues += AdapterIssue(index, title, "weeks",
                    "周次为空或无法解析，该时段需要人工补全")
            }

            val code = lesson.newCourseCode.trim().ifEmpty { lesson.courseCode.trim() }
            val section = lesson.newClassCode.trim().ifEmpty { lesson.classCode.trim() }

            // The teaching-class id is the stable identity; codes are the
            // fallback so re-imports still line up.
            val key = when {
                code.isNotEmpty() && section.isNotEmpty() -> "$code-$section"
                code.isNotEmpty() -> code
                section.isNotEmpty() -> section
                else -> title
            }

            val acc = byKey.getOrPut(key) {
                order += key
                MutableCourse(
                    course = AdapterCourse(
                        logicalKey = key,
                        courseCode = code,
                        sectionCode = section,
                        title = title,
                        teacher = lesson.teacherName.trim(),
                        campus = lesson.campusName.trim(),
                        meetings = emptyList(),
                    ),
                )
            }
            if (acc.course.teacher.isEmpty() && lesson.teacherName.isNotBlank()) {
                acc.course = acc.course.copy(teacher = lesson.teacherName.trim())
            }
            acc.meetings += AdapterMeeting(
                sourceMeetingKey = meetingKey(lesson, weeks),
                weekday = lesson.dayOfWeek,
                startPeriod = lesson.timeStart,
                endPeriod = lesson.timeEnd,
                weeks = weeks,
                weeksRaw = lesson.weekNum.trim(),
                location = lesson.roomName.trim(),
            )
        }

        if (order.isEmpty()) throw NoRecordsException("未读取到有效课程记录")

        val courses = order.map { key ->
            val acc = byKey.getValue(key)
            // A stable meeting order keeps re-imports from reshuffling rows.
            val sorted = acc.meetings.sortedWith(
                compareBy({ it.weekday }, { it.startPeriod }, { it.weeksRaw }),
            )
            acc.course.copy(meetings = sorted)
        }
        return ImportDraft(
            adapterVersion = ADAPTER_VERSION,
            sourceKind = "TONGJI_WEBVIEW",
            courses = courses,
            issues = issues,
        )
    }

    /**
     * Decodes the JSON the in-page script returns.
     *
     * org.json is used rather than kotlinx.serialization here because the payload
     * arrives as a raw string from the WebView and may carry fields the model
     * does not know about; this parses leniently by construction.
     */
    fun decodeLessons(json: String): List<TongjiLesson> {
        val root = JSONObject(json)
        val array = root.optJSONArray("lessons") ?: JSONArray()
        val out = ArrayList<TongjiLesson>(array.length())
        for (i in 0 until array.length()) {
            val o = array.optJSONObject(i) ?: continue
            out += TongjiLesson(
                dayOfWeek = o.optInt("dayOfWeek", 0),
                timeStart = o.optInt("timeStart", 0),
                timeEnd = o.optInt("timeEnd", 0),
                weeks = optIntList(o, "weeks"),
                weekNum = o.optString("weekNum", ""),
                weekstr = o.optString("weekstr", ""),
                courseName = o.optString("courseName", ""),
                courseCode = o.optString("courseCode", ""),
                newCourseCode = o.optString("newCourseCode", ""),
                classCode = o.optString("classCode", ""),
                newClassCode = o.optString("newClassCode", ""),
                className = o.optString("className", ""),
                teachingClassId = o.optLong("teachingClassId", 0),
                teacherName = o.optString("teacherName", ""),
                roomId = o.optString("roomId", ""),
                roomName = o.optString("roomIdI18n", ""),
                campus = o.optString("campus", ""),
                campusName = o.optString("campusI18n", ""),
            )
        }
        return out
    }

    private fun optIntList(o: JSONObject, key: String): List<Int> {
        val arr = o.optJSONArray(key) ?: return emptyList()
        val out = ArrayList<Int>(arr.length())
        for (i in 0 until arr.length()) {
            val v = arr.optInt(i, 0)
            if (v > 0) out += v
        }
        return out
    }

    /**
     * Builds a key that distinguishes meetings sharing a slot but carrying
     * different week sets.
     *
     * The real page publishes the same course in the same weekday and period
     * twice with different weeks, so the week set has to be part of the identity.
     */
    private fun meetingKey(lesson: TongjiLesson, weeks: List<Int>): String {
        val slot = "${lesson.dayOfWeek}:${lesson.timeStart}-${lesson.timeEnd}:"
        return if (lesson.weekNum.isNotBlank()) {
            slot + lesson.weekNum.replace(" ", "")
        } else {
            slot + weeks.joinToString(",")
        }
    }

    /** Sorts and de-duplicates a week set, dropping non-positive values. */
    fun normaliseWeeks(input: List<Int>): List<Int> =
        input.filter { it > 0 }.distinct().sorted()

    private class MutableCourse(var course: AdapterCourse) {
        val meetings = mutableListOf<AdapterMeeting>()
    }
}
