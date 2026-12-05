package app.godregion.mobile.data.repo

import app.godregion.mobile.data.model.*
import app.godregion.mobile.data.net.ApiClient
import app.godregion.mobile.data.net.ApiException
import kotlinx.serialization.KSerializer
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

/**
 * Endpoint wrappers.
 *
 * Screens call these rather than building URLs, so a path change is a single
 * edit and the JSON shapes stay in one place.
 */

class AuthRepository(private val api: ApiClient) {
    suspend fun login(username: String, password: String, deviceLabel: String): AuthResult =
        api.post("/api/v1/auth/login",
            buildJsonObject {
                put("username", username)
                put("password", password)
                put("device_label", deviceLabel)
            }.toString(),
            AuthResult.serializer())

    suspend fun register(
        inviteCode: String,
        username: String,
        nickname: String,
        password: String,
        deviceLabel: String,
    ): AuthResult = api.post("/api/v1/auth/register",
        buildJsonObject {
            put("invite_code", inviteCode)
            put("username", username)
            put("nickname", nickname)
            put("password", password)
            put("device_label", deviceLabel)
        }.toString(),
        AuthResult.serializer())

    suspend fun logout() {
        // The local session is dropped whether or not the server call lands: a
        // device that cannot reach the server must still be able to sign out,
        // and a session the server still has can be revoked from the settings
        // screen of another device.
        runCatching { api.post("/api/v1/auth/logout", null, Unit.serializer()) }
        api.clearSession()
    }

    suspend fun logoutAll() {
        api.post("/api/v1/auth/logout-all", null, Unit.serializer())
        api.clearSession()
    }

    suspend fun me(): Member = api.get("/api/v1/me", Member.serializer())

    suspend fun updateProfile(nickname: String): Member =
        api.patch("/api/v1/me", buildJsonObject { put("nickname", nickname) }.toString(), Member.serializer())

    /** Points the account at an uploaded picture. */
    suspend fun setAvatar(mediaId: String): Member =
        api.put("/api/v1/me/avatar",
            buildJsonObject { put("media_id", mediaId) }.toString(), Member.serializer())

    /** Drops the picture, going back to the drawn initial. */
    suspend fun clearAvatar(): Member = api.deleteFor("/api/v1/me/avatar", Member.serializer())

    suspend fun changePassword(old: String, new: String): TokenPair =
        api.post("/api/v1/me/change-password",
            buildJsonObject {
                put("old_password", old)
                put("new_password", new)
            }.toString(),
            TokenPair.serializer())

    suspend fun members(): List<Member> = api.get("/api/v1/members", ListSerializer(Member.serializer()))

    suspend fun sessions(): List<Session> = api.get("/api/v1/me/sessions", ListSerializer(Session.serializer()))

    suspend fun revokeSession(id: String) = api.delete("/api/v1/me/sessions/$id")

    suspend fun createInvite(expiresInHours: Int = 48): InviteResult =
        api.post("/api/v1/invites",
            buildJsonObject { put("expires_in_hours", expiresInHours) }.toString(),
            InviteResult.serializer())

    suspend fun disableMember(id: String, reason: String) =
        api.post("/api/v1/members/$id/disable",
            buildJsonObject { put("reason", reason) }.toString(),
            Unit.serializer())
}

class ScheduleRepository(private val api: ApiClient) {
    suspend fun terms(): List<Term> = api.get("/api/v1/terms", ListSerializer(Term.serializer()))

    suspend fun termUsage(termId: String): TermUsage =
        api.get("/api/v1/terms/$termId/usage", TermUsage.serializer())

    /** Adjusts a term, used for the week-count editor. */
    suspend fun updateTerm(
        termId: String,
        weekCount: Int?,
        startMonday: String?,
        label: String?,
        allowBelowUsed: Boolean,
        expectedVersion: Int,
    ): Term {
        val body = buildJsonObject {
            label?.let { put("label", it) }
            startMonday?.let { put("start_monday", it) }
            weekCount?.let { put("week_count", it) }
            put("allow_week_count_below_used", allowBelowUsed)
        }
        return api.patch(
            "/api/v1/terms/$termId", body.toString(), Term.serializer(),
            ifMatch = expectedVersion.takeIf { it > 0 },
        )
    }

    suspend fun createTerm(label: String, startMonday: String, weekCount: Int): Term =
        api.post("/api/v1/terms",
            buildJsonObject {
                put("label", label)
                put("start_monday", startMonday)
                put("week_count", weekCount)
                put("timezone", "Asia/Shanghai")
            }.toString(),
            Term.serializer())

    suspend fun bellSchedules(): List<BellSchedule> =
        api.get("/api/v1/bell-schedules", ListSerializer(BellSchedule.serializer()))

    suspend fun createBellSchedule(label: String, campus: String, periods: List<Period>): JsonObject =
        api.post("/api/v1/bell-schedules",
            buildJsonObject {
                put("label", label)
                put("campus", campus)
                put("periods", api.json().encodeToJsonElement(ListSerializer(Period.serializer()), periods))
            }.toString(),
            JsonObject.serializer())

    suspend fun schedules(termId: String): List<ScheduleMeta> =
        api.get("/api/v1/schedules?term_id=$termId", ListSerializer(ScheduleMeta.serializer()))

    suspend fun schedule(ownerId: String, termId: String): StoredSchedule =
        api.get("/api/v1/schedules/x?owner_id=$ownerId&term_id=$termId", StoredSchedule.serializer())

    suspend fun freshSchedule(ownerId: String, termId: String): StoredSchedule =
        api.getFresh("/api/v1/schedules/x?owner_id=$ownerId&term_id=$termId", StoredSchedule.serializer())

    suspend fun courseMatches(termId: String): List<CourseMatch> = try {
        api.get("/api/v1/course-matches?term_id=$termId", ListSerializer(CourseMatch.serializer()))
    } catch (e: ApiException) {
        // Older servers encode an empty Go slice as null.
        if (e.status == 200 && e.code == "EMPTY") emptyList() else throw e
    }

    suspend fun previousSchedule(termId: String): PreviousSchedule =
        api.get("/api/v1/me/schedules/$termId/previous", PreviousSchedule.serializer())

    suspend fun restoreSchedule(termId: String, previous: PreviousSchedule): ScheduleMeta =
        api.post("/api/v1/me/schedules/$termId/restore", buildJsonObject {
            put("revision", previous.revision)
            put("base_version", previous.currentVersion)
        }.toString(), ScheduleMeta.serializer())

    suspend fun availability(
        memberIds: List<String>,
        date: String,
        termId: String,
    ): AvailabilityResult = api.post("/api/v1/availability/query",
        buildJsonObject {
            put("member_ids", api.json().encodeToJsonElement(ListSerializer(String.serializer()), memberIds))
            put("date", date)
            put("term_id", termId)
        }.toString(),
        AvailabilityResult.serializer())

    suspend fun validateImport(termId: String, bellId: String, courses: List<UploadCourse>): JsonObject =
        api.post("/api/v1/schedules/validate", importBody(termId, bellId, 0, courses), JsonObject.serializer())

    suspend fun replaceSchedule(
        termId: String,
        bellId: String,
        baseVersion: Int,
        courses: List<UploadCourse>,
    ): ScheduleMeta = api.put(
        "/api/v1/me/schedules/$termId",
        importBody(termId, bellId, baseVersion, courses),
        ScheduleMeta.serializer(),
    )

    private fun importBody(
        termId: String,
        bellId: String,
        baseVersion: Int,
        courses: List<UploadCourse>,
    ): String = buildJsonObject {
        put("term_id", termId)
        put("base_version", baseVersion)
        put("bell_schedule_id", bellId)
        put("completeness", "COMPLETE")
        put("source_kind", "MANUAL")
        put("adapter_version", "manual/1.0")
        put("courses", api.json().encodeToJsonElement(ListSerializer(UploadCourse.serializer()), courses))
    }.toString()
}

@kotlinx.serialization.Serializable
data class PreviousSchedule(
    val revision: Int,
    @kotlinx.serialization.SerialName("current_version") val currentVersion: Int,
    @kotlinx.serialization.SerialName("saved_at") val savedAt: String,
    val courses: List<UploadCourse>,
    val periods: List<Period>,
    val legacy: Boolean = false,
)

/** The import wire shape; mirrors the server's expected body. */
@kotlinx.serialization.Serializable
data class UploadMeeting(
    val weekday: Int,
    @kotlinx.serialization.SerialName("start_period") val startPeriod: Int,
    @kotlinx.serialization.SerialName("end_period") val endPeriod: Int,
    val weeks: List<Int>,
    val location: String = "",
)

@kotlinx.serialization.Serializable
data class UploadCourse(
    @kotlinx.serialization.SerialName("logical_key") val logicalKey: String,
    @kotlinx.serialization.SerialName("course_code") val courseCode: String = "",
    @kotlinx.serialization.SerialName("section_code") val sectionCode: String = "",
    val title: String,
    val teacher: String = "",
    val campus: String = "",
    val meetings: List<UploadMeeting>,
)

class ChatRepository(private val api: ApiClient) {
    suspend fun room(): ChatRoom = api.get("/api/v1/chat/room", ChatRoom.serializer())

    suspend fun history(beforeSeq: Long? = null, limit: Int = 50, afterSeq: Long? = null): MessagePage {
        val suffix = when {
            beforeSeq != null -> "?before_seq=$beforeSeq&limit=$limit"
            afterSeq != null -> "?after_seq=$afterSeq&limit=$limit"
            else -> "?limit=$limit"
        }
        return api.get("/api/v1/chat/messages$suffix", MessagePage.serializer())
    }

    suspend fun sendText(clientMessageId: String, text: String): SendResult =
        api.post("/api/v1/chat/messages",
            buildJsonObject {
                put("client_message_id", clientMessageId)
                put("kind", "TEXT")
                put("text", text)
                put("media_ids", JsonArray(emptyList()))
            }.toString(),
            SendResult.serializer())

    suspend fun setReadState(seq: Long): Long =
        api.put("/api/v1/chat/read-state", buildJsonObject { put("last_read_seq", seq) }.toString(),
            JsonObject.serializer()).let { 0L }
}

class MediaRepository(private val api: ApiClient) {
    suspend fun requestUpload(purpose: String, name: String, mime: String, size: Long): UploadTicket =
        api.post("/api/v1/media/uploads",
            buildJsonObject {
                put("purpose", purpose)
                put("name", name)
                put("mime", mime)
                put("size", size)
            }.toString(),
            UploadTicket.serializer())

    suspend fun upload(ticket: UploadTicket, bytes: ByteArray): UploadedMedia =
        api.uploadBytes(ticket.uploadId, bytes)
}
