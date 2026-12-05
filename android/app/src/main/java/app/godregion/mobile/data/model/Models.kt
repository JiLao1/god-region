package app.godregion.mobile.data.model

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Wire models mirroring the server's JSON.
 *
 * Every optional field has a default so a server that adds a field does not
 * break an older client, which the interface contract requires.
 */

@Serializable
data class Envelope<T>(
    val data: T? = null,
    @SerialName("server_time") val serverTime: String? = null,
)

@Serializable
data class ApiErrorBody(
    val code: String = "UNKNOWN",
    val message: String = "请求失败",
    val retryable: Boolean = false,
)

@Serializable
data class ErrorEnvelope(val error: ApiErrorBody = ApiErrorBody())

// --- auth ---

@Serializable
data class Member(
    val id: String = "",
    val username: String = "",
    @SerialName("display_name") val displayName: String = "",
    val role: String = "MEMBER",
    val status: String = "ACTIVE",
    @SerialName("created_at") val createdAt: String = "",
    /** Empty when the member has no picture, which means "draw the initial". */
    @SerialName("avatar_media_id") val avatarMediaId: String = "",
) {
    val isOwner: Boolean get() = role == "OWNER"
    val isActive: Boolean get() = status == "ACTIVE"
}

@Serializable
data class TokenPair(
    @SerialName("access_token") val accessToken: String = "",
    @SerialName("refresh_token") val refreshToken: String = "",
    @SerialName("expires_in") val expiresIn: Int = 900,
)

@Serializable
data class AuthResult(val member: Member? = null, val tokens: TokenPair? = null)

@Serializable
data class Session(
    val id: String = "",
    @SerialName("device_label") val deviceLabel: String = "",
    @SerialName("created_at") val createdAt: String = "",
    @SerialName("last_seen_at") val lastSeenAt: String = "",
    val current: Boolean = false,
)

@Serializable
data class InviteResult(
    val id: String = "",
    val code: String = "",
    @SerialName("expires_at") val expiresAt: String = "",
)

// --- schedule ---

@Serializable
data class Term(
    val id: String = "",
    val label: String = "",
    @SerialName("start_monday") val startMonday: String = "",
    @SerialName("week_count") val weekCount: Int = 16,
    val timezone: String = "Asia/Shanghai",
    val version: Int = 1,
)

@Serializable
data class TermUsage(
    @SerialName("term_id") val termId: String = "",
    @SerialName("week_count") val weekCount: Int = 0,
    @SerialName("max_week_used") val maxWeekUsed: Int = 0,
    @SerialName("can_shrink_to") val canShrinkTo: Int = 0,
    @SerialName("shrink_needs_reimport") val shrinkNeedsReimport: Boolean = false,
)

@Serializable
data class Period(
    val index: Int = 0,
    @SerialName("start_minute") val startMinute: Int = 0,
    @SerialName("end_minute") val endMinute: Int = 0,
)

@Serializable
data class BellSchedule(
    val id: String = "",
    val label: String = "",
    val campus: String = "",
    val periods: List<Period> = emptyList(),
    val version: Int = 1,
)

@Serializable
data class ScheduleMeta(
    val id: String = "",
    @SerialName("owner_id") val ownerId: String = "",
    @SerialName("term_id") val termId: String = "",
    val version: Int = 0,
    val completeness: String = "UNCONFIRMED",
    @SerialName("source_type") val sourceType: String = "",
    @SerialName("imported_at") val importedAt: String = "",
    @SerialName("updated_at") val updatedAt: String = "",
    @SerialName("course_count") val courseCount: Int = 0,
)

@Serializable
data class StoredMeeting(
    val id: String = "",
    val weekday: Int = 1,
    @SerialName("start_period") val startPeriod: Int = 0,
    @SerialName("end_period") val endPeriod: Int = 0,
    @SerialName("start_minute") val startMinute: Int = 0,
    @SerialName("end_minute") val endMinute: Int = 0,
    val weeks: List<Int> = emptyList(),
    val location: String = "",
)

@Serializable
data class StoredCourse(
    val id: String = "",
    @SerialName("logical_key") val logicalKey: String = "",
    @SerialName("course_code") val courseCode: String = "",
    @SerialName("section_code") val sectionCode: String = "",
    val title: String = "",
    val teacher: String = "",
    val campus: String = "",
    val note: String = "",
    val meetings: List<StoredMeeting> = emptyList(),
)

@Serializable
data class StoredSchedule(
    val meta: ScheduleMeta = ScheduleMeta(),
    val courses: List<StoredCourse> = emptyList(),
)

@Serializable
data class CourseMatch(
    val level: String = "",
    // The server sends snake_case; without the annotation the list parsed as
    // empty and the match lost the very thing that makes it a match — who is in
    // it together. A second field was added beside it to carry the data, which
    // left two lists where one was meant.
    @SerialName("member_ids") val memberIds: List<String> = emptyList(),
    @SerialName("course_ids") val courseIds: List<String> = emptyList(),
    val title: String = "",
    val evidence: List<String> = emptyList(),
)

@Serializable
data class Slot(
    val start: Int = 0,
    val end: Int = 0,
    @SerialName("known_member_ids") val knownMemberIds: List<String> = emptyList(),
)

@Serializable
data class MemberAvailability(
    @SerialName("user_id") val userId: String = "",
    @SerialName("has_schedule") val hasSchedule: Boolean = false,
    val completeness: String = "",
    val reason: String = "",
    val version: Int = 0,
)

@Serializable
data class AvailabilityResult(
    val date: String = "",
    val timezone: String = "Asia/Shanghai",
    val complete: Boolean = false,
    @SerialName("missing_members") val missingMembers: List<MemberAvailability> = emptyList(),
    @SerialName("confirmed_slots") val confirmedSlots: List<Slot> = emptyList(),
    @SerialName("partial_slots") val partialSlots: List<Slot> = emptyList(),
    val window: Slot = Slot(),
    @SerialName("min_duration") val minDuration: Int = 60,
)

// --- chat ---

@Serializable
data class ChatRoom(
    val id: String = "",
    val name: String = "宿舍群聊",
    @SerialName("latest_seq") val latestSeq: Long = 0,
    @SerialName("member_ids") val memberIds: List<String> = emptyList(),
    @SerialName("read_states") val readStates: Map<String, Long> = emptyMap(),
    @SerialName("unread_count") val unreadCount: Long = 0,
)

@Serializable
data class ChatMessage(
    val id: String = "",
    val seq: Long = 0,
    @SerialName("author_id") val authorId: String = "",
    @SerialName("author_name") val authorName: String = "",
    @SerialName("client_message_id") val clientMessageId: String = "",
    val kind: String = "TEXT",
    val text: String = "",
    @SerialName("media_ids") val mediaIds: List<String> = emptyList(),
    @SerialName("sent_at") val sentAt: String = "",
    @SerialName("recalled_at") val recalledAt: String = "",
    val recalled: Boolean = false,
    @SerialName("removed_by") val removedBy: String = "",
    val version: Int = 1,
)

@Serializable
data class MessagePage(
    val messages: List<ChatMessage> = emptyList(),
    @SerialName("has_more") val hasMore: Boolean = false,
)

@Serializable
data class SendResult(
    val message: ChatMessage = ChatMessage(),
    val created: Boolean = false,
)

// --- media / sync ---

@Serializable
data class UploadTicket(
    @SerialName("upload_id") val uploadId: String = "",
    @SerialName("max_bytes") val maxBytes: Long = 0,
)

@Serializable
data class UploadedMedia(
    @SerialName("media_id") val mediaId: String = "",
    @SerialName("size_bytes") val sizeBytes: Long = 0,
    val sha256: String = "",
    @SerialName("original_name") val originalName: String = "",
    val mime: String = "",
)

@Serializable
data class SyncEvent(
    @SerialName("event_id") val eventId: Long = 0,
    @SerialName("entity_type") val entityType: String = "",
    @SerialName("entity_id") val entityId: String = "",
    @SerialName("entity_version") val entityVersion: Int = 0,
    @SerialName("event_type") val eventType: String = "",
    val audience: String = "SPACE",
    val seq: Long = 0,
    @SerialName("created_at") val createdAt: String = "",
)

@Serializable
data class SyncResult(
    val events: List<SyncEvent> = emptyList(),
    @SerialName("next_cursor") val nextCursor: Long = 0,
    @SerialName("has_more") val hasMore: Boolean = false,
    @SerialName("head_cursor") val headCursor: Long = 0,
)
