package httpapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/release"
)

// This file is the non-owner regression suite.
//
// The same defect class has shipped twice: the update package was downloadable
// only by the account that published it, and the client's optimistic-lock
// header was silently never sent. Both were invisible to tests written from the
// owner's point of view, because the owner is exactly the identity that can do
// everything. So every case below is written from a member's seat, and each one
// has a success path and a refused-or-stale path.
//
// Failures are meant to be attributable: the helper messages name whether the
// assertion was about a permission decision, a version guard, or a fixture that
// did not produce the state the test needed.

// memberAPI is the full stack plus a cast with different roles, so the same
// behaviour can be exercised as the owner, as two ordinary members and as a
// disabled account.
type memberAPI struct {
	*featureAPI

	ownerToken string
	ownerID    string

	memberAToken string
	memberAID    string

	memberBToken string
	memberBID    string

	// disabledToken was issued BEFORE the account was disabled, which is what
	// makes it useful: it is a real, unexpired token for a suspended member.
	disabledToken string
	disabledID    string

	termID string
	bellID string
}

// newMemberAPI boots a space with an owner, two ordinary members and a
// disabled member, plus the term and bell schedule a timetable needs.
func newMemberAPI(t *testing.T) *memberAPI {
	t.Helper()
	api := &memberAPI{featureAPI: newFeatureAPI(t)}
	api.ownerToken = api.bootstrap()
	api.ownerID = api.memberID(api.ownerToken, "owner")

	api.memberAToken, api.memberAID = api.addMember("member-a", "室友甲", "member-a-password-1")
	api.memberBToken, api.memberBID = api.addMember("member-b", "室友乙", "member-b-password-1")

	// A member who is registered and then suspended: the token stays valid in
	// form, so only the status check can reject it.
	api.disabledToken, api.disabledID = api.addMember("member-c", "室友丙", "member-c-password-1")
	if resp := api.do("POST", "/api/v1/members/"+api.disabledID+"/disable", api.ownerToken,
		map[string]string{"reason": "测试停用"}); resp.Status != http.StatusOK {
		t.Fatalf("fixture: disabling a member should succeed, got %d %s", resp.Status, resp.Raw)
	}

	term := api.do("POST", "/api/v1/terms", api.ownerToken, map[string]any{
		"label": "2026-2027学年第1学期", "start_monday": "2026-09-14",
		"week_count": 16, "timezone": "Asia/Shanghai"})
	if term.Status != http.StatusCreated {
		t.Fatalf("fixture: term creation failed: %d %s", term.Status, term.Raw)
	}
	api.termID = term.data(t)["id"].(string)

	bell := api.do("POST", "/api/v1/bell-schedules", api.ownerToken, map[string]any{
		"label": "嘉定校区节次", "campus": "嘉定校区",
		"periods": []map[string]int{
			{"index": 1, "start_minute": 480, "end_minute": 525},
			{"index": 2, "start_minute": 530, "end_minute": 575},
			{"index": 3, "start_minute": 600, "end_minute": 645},
		}})
	if bell.Status != http.StatusCreated {
		t.Fatalf("fixture: bell schedule creation failed: %d %s", bell.Status, bell.Raw)
	}
	api.bellID = bell.data(t)["id"].(string)

	// The chat room is created on first read, so any test that sends a message
	// needs it to exist first. Doing it here keeps that detail out of each test.
	if resp := api.do("GET", "/api/v1/chat/room", api.ownerToken, nil); resp.Status != http.StatusOK {
		t.Fatalf("fixture: chat room was not available: %d %s", resp.Status, resp.Raw)
	}

	return api
}

// addMember registers one member through a real invite and returns their token
// and id. Going through the invite path keeps the fixture honest: a member here
// is a member the product would actually admit.
func (m *memberAPI) addMember(username, nickname, password string) (token, id string) {
	m.t.Helper()
	inv := m.do("POST", "/api/v1/invites", m.ownerToken, map[string]int{"expires_in_hours": 1})
	if inv.Status != http.StatusCreated {
		m.t.Fatalf("fixture: invite failed: %d %s", inv.Status, inv.Raw)
	}
	reg := m.do("POST", "/api/v1/auth/register", "", map[string]string{
		"invite_code":  inv.data(m.t)["code"].(string),
		"username":     username,
		"nickname":     nickname,
		"password":     password,
		"device_label": "test",
	})
	if reg.Status != http.StatusCreated {
		m.t.Fatalf("fixture: registering %s failed: %d %s", username, reg.Status, reg.Raw)
	}
	data := reg.data(m.t)
	return data["tokens"].(map[string]any)["access_token"].(string),
		data["member"].(map[string]any)["id"].(string)
}

// memberID finds a member's id in the shared list, so assertions never depend
// on ids invented by the test.
func (m *memberAPI) memberID(token, username string) string {
	m.t.Helper()
	resp := m.do("GET", "/api/v1/members", token, nil)
	if resp.Status != http.StatusOK {
		m.t.Fatalf("fixture: member list failed: %d %s", resp.Status, resp.Raw)
	}
	for _, entry := range resp.Body["data"].([]any) {
		row := entry.(map[string]any)
		if row["username"] == username {
			return row["id"].(string)
		}
	}
	m.t.Fatalf("fixture: %s is not in the member list", username)
	return ""
}

// countRows runs a single-value count against the test database, so a test can
// assert what was actually stored rather than only what a response claimed.
func (m *memberAPI) countRows(query string, args ...any) int {
	m.t.Helper()
	var n int
	if err := m.db().QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		m.t.Fatalf("fixture: counting rows failed: %v", err)
	}
	return n
}

// entryFor finds one member's row in a schedule list response by owner id.
func entryFor(t *testing.T, entries []any, ownerID string) map[string]any {
	t.Helper()
	for _, e := range entries {
		row := e.(map[string]any)
		if row["owner_id"] == ownerID {
			return row
		}
	}
	t.Fatalf("fixture: no schedule row for owner %s", ownerID)
	return nil
}

// scheduleBody is a one-course draft, parameterised so a test can tell two
// imports apart by course count.
func (m *memberAPI) scheduleBody(courses ...map[string]any) map[string]any {
	return map[string]any{
		"term_id": m.termID, "base_version": 0, "bell_schedule_id": m.bellID,
		"completeness": "COMPLETE", "source_kind": "MANUAL",
		"adapter_version": "manual/1.0",
		"courses":         courses,
	}
}

func course(title, key string) map[string]any {
	return map[string]any{
		"logical_key": key, "course_code": key, "section_code": key + "01",
		"title": title, "teacher": "老师(1)", "campus": "嘉定校区",
		"meetings": []map[string]any{{
			"weekday": 2, "start_period": 1, "end_period": 2,
			"weeks": []int{1, 2, 3, 4, 5, 6, 7, 8}, "location": "博楼B314",
		}},
	}
}

// ---------------------------------------------------------------------------
// Reading other members' timetables
// ---------------------------------------------------------------------------

// A member must be able to read another member's timetable: that sharing is the
// stated point of the feature. Reading is not the same as writing, which the
// next test covers.
func TestMemberReadsAnotherMembersTimetable(t *testing.T) {
	m := newMemberAPI(t)

	if resp := m.do("PUT", "/api/v1/me/schedules/"+m.termID, m.ownerToken,
		m.scheduleBody(course("机械原理", "CME2306"), course("高等数学", "MA1001"))); resp.Status != http.StatusOK {
		t.Fatalf("fixture: owner import failed: %d %s", resp.Status, resp.Raw)
	}

	read := m.do("GET", "/api/v1/schedules/x?owner_id="+m.ownerID+"&term_id="+m.termID, m.memberAToken, nil)
	if read.Status != http.StatusOK {
		t.Fatalf("permission: a member could not read another member's timetable: %d %s", read.Status, read.Raw)
	}
	courses, _ := read.data(t)["courses"].([]any)
	if len(courses) != 2 {
		t.Fatalf("fixture: expected the owner's two courses, got %d", len(courses))
	}

	// The list endpoint must show it too, otherwise the UI cannot discover it.
	// It reports one row per active member — a member who has not imported
	// appears with an empty schedule id, which is how the UI says 未导入.
	list := m.do("GET", "/api/v1/schedules?term_id="+m.termID, m.memberAToken, nil)
	if list.Status != http.StatusOK {
		t.Fatalf("permission: member schedule list failed: %d %s", list.Status, list.Raw)
	}
	entries, _ := list.Body["data"].([]any)
	if len(entries) != 3 {
		t.Fatalf("fixture: expected one row per active member (3), got %d", len(entries))
	}
	ownerRow, memberRow := entryFor(t, entries, m.ownerID), entryFor(t, entries, m.memberAID)
	if count, _ := ownerRow["course_count"].(float64); count != 2 {
		t.Errorf("fixture: the owner's row reports %v courses, want 2", count)
	}
	if id, _ := memberRow["id"].(string); id != "" {
		t.Errorf("a member who has not imported is reported as having a schedule")
	}

	matches := m.do("GET", "/api/v1/course-matches?term_id="+m.termID, m.memberAToken, nil)
	if matches.Status != http.StatusOK {
		t.Fatalf("permission: member could not read common courses: %d %s", matches.Status, matches.Raw)
	}
}

// The import endpoint is scoped to the caller. A member replacing "their"
// timetable must not touch anyone else's rows — asserted against the database,
// because a response alone cannot prove which rows were written.
func TestMemberImportCannotTouchAnotherMembersTimetable(t *testing.T) {
	m := newMemberAPI(t)

	if resp := m.do("PUT", "/api/v1/me/schedules/"+m.termID, m.ownerToken,
		m.scheduleBody(course("机械原理", "CME2306"))); resp.Status != http.StatusOK {
		t.Fatalf("fixture: owner import failed: %d %s", resp.Status, resp.Raw)
	}
	if resp := m.do("PUT", "/api/v1/me/schedules/"+m.termID, m.memberAToken,
		m.scheduleBody(course("大学物理", "PH2001"), course("线性代数", "MA2001"))); resp.Status != http.StatusOK {
		t.Fatalf("member import into their own schedule failed: %d %s", resp.Status, resp.Raw)
	}

	// Two schedules now exist, each with its own course count.
	ownerCourses := m.countRows(`
SELECT COUNT(*) FROM courses c JOIN schedules s ON s.id = c.schedule_id
WHERE s.owner_id = ?`, m.ownerID)
	if ownerCourses != 1 {
		t.Errorf("permission: the owner's timetable changed to %d courses after a member imported their own", ownerCourses)
	}
	memberCourses := m.countRows(`
SELECT COUNT(*) FROM courses c JOIN schedules s ON s.id = c.schedule_id
WHERE s.owner_id = ?`, m.memberAID)
	if memberCourses != 2 {
		t.Errorf("fixture: the member's own import stored %d courses, want 2", memberCourses)
	}

	// The owner reading the member's timetable sees the member's courses, not a
	// copy of their own.
	read := m.do("GET", "/api/v1/schedules/x?owner_id="+m.memberAID+"&term_id="+m.termID, m.ownerToken, nil)
	if read.Status != http.StatusOK {
		t.Fatalf("owner could not read the member's timetable: %d %s", read.Status, read.Raw)
	}
	if courses, _ := read.data(t)["courses"].([]any); len(courses) != 2 {
		t.Fatalf("fixture: owner sees %d of the member's courses, want 2", len(courses))
	}
}

// ---------------------------------------------------------------------------
// Version guards
// ---------------------------------------------------------------------------

// The optimistic lock on a timetable import is the base_version field. A stale
// value must be refused, and the stored rows must be untouched afterwards.
//
// Note the contract here is 412 with SCHEDULE_VERSION_CONFLICT, not 409: the
// handoff described this loosely as "If-Match … 409", but the timetable import
// carries the version in the body and the term editor is the endpoint that uses
// the If-Match header. The tests assert what the server actually does.
func TestStaleTimetableImportIsRefused(t *testing.T) {
	m := newMemberAPI(t)

	if resp := m.do("PUT", "/api/v1/me/schedules/"+m.termID, m.memberAToken,
		m.scheduleBody(course("大学物理", "PH2001"))); resp.Status != http.StatusOK {
		t.Fatalf("fixture: first import failed: %d %s", resp.Status, resp.Raw)
	}

	// base_version 0 is now stale: the schedule exists at version 1.
	stale := m.scheduleBody(course("不该写进去", "XX0001"))
	stale["base_version"] = 0
	resp := m.do("PUT", "/api/v1/me/schedules/"+m.termID, m.memberAToken, stale)
	if resp.Status != http.StatusPreconditionFailed {
		t.Fatalf("version: a stale import returned %d, want 412 (body %s)", resp.Status, resp.Raw)
	}
	if code := resp.errCode(t); code != "SCHEDULE_VERSION_CONFLICT" {
		t.Errorf("version: error code is %q, want SCHEDULE_VERSION_CONFLICT", code)
	}
	if n := m.countRows(`
SELECT COUNT(*) FROM courses c JOIN schedules s ON s.id = c.schedule_id
WHERE s.owner_id = ? AND c.title = ?`, m.memberAID, "不该写进去"); n != 0 {
		t.Errorf("version: a refused import still wrote %d rows", n)
	}

	// The correct version is accepted, proving the guard is not simply failing
	// everything about this endpoint.
	current := m.do("GET", "/api/v1/schedules/x?owner_id="+m.memberAID+"&term_id="+m.termID, m.memberAToken, nil)
	version := int(current.data(t)["meta"].(map[string]any)["version"].(float64))
	ok := m.scheduleBody(course("大学物理", "PH2001"), course("线性代数", "MA2001"))
	ok["base_version"] = version
	if resp := m.do("PUT", "/api/v1/me/schedules/"+m.termID, m.memberAToken, ok); resp.Status != http.StatusOK {
		t.Fatalf("version: an import with the current version was refused: %d %s", resp.Status, resp.Raw)
	}
	if n := m.countRows(`
SELECT COUNT(*) FROM courses c JOIN schedules s ON s.id = c.schedule_id
WHERE s.owner_id = ?`, m.memberAID); n != 2 {
		t.Errorf("version: after the accepted import the member has %d courses, want 2", n)
	}
}

// The term editor is guarded by the If-Match header, and only the owner may use
// it at all. Both halves matter: the first is the version guard, the second is
// the permission boundary.
func TestTermEditIsOwnerOnlyAndVersionGuarded(t *testing.T) {
	m := newMemberAPI(t)

	// A member must not change space-wide settings.
	refused := m.do("PATCH", "/api/v1/terms/"+m.termID, m.memberAToken, map[string]any{"week_count": 12})
	if refused.Status != http.StatusForbidden {
		t.Fatalf("permission: a member edited the term: %d %s", refused.Status, refused.Raw)
	}
	if n := m.countRows(`SELECT week_count FROM terms WHERE id = ?`, m.termID); n != 16 {
		t.Errorf("permission: the refused edit still changed week_count to %d", n)
	}

	// The owner is subject to the version guard.
	before := m.do("GET", "/api/v1/terms", m.ownerToken, nil).Body["data"].([]any)[0].(map[string]any)
	version := int(before["version"].(float64))

	stale := m.do("PATCH", "/api/v1/terms/"+m.termID, m.ownerToken, map[string]any{"week_count": 14})
	// No If-Match header at all means "unguarded" by design, so this one is
	// expected to succeed and bumps the version. The stale case is next.
	if stale.Status != http.StatusOK {
		t.Fatalf("fixture: an unguarded term edit failed: %d %s", stale.Status, stale.Raw)
	}

	guarded := m.patchWithVersion("/api/v1/terms/"+m.termID, m.ownerToken, version,
		map[string]any{"week_count": 13})
	if guarded.Status != http.StatusPreconditionFailed {
		t.Fatalf("version: a stale If-Match returned %d, want 412 (body %s)", guarded.Status, guarded.Raw)
	}
	if code := guarded.errCode(t); code != "TERM_VERSION_CONFLICT" {
		t.Errorf("version: error code is %q, want TERM_VERSION_CONFLICT", code)
	}
	if n := m.countRows(`SELECT week_count FROM terms WHERE id = ?`, m.termID); n != 14 {
		t.Errorf("version: the refused edit changed week_count to %d, want 14", n)
	}

	fresh := m.do("GET", "/api/v1/terms", m.ownerToken, nil).Body["data"].([]any)[0].(map[string]any)
	accepted := m.patchWithVersion("/api/v1/terms/"+m.termID, m.ownerToken,
		int(fresh["version"].(float64)), map[string]any{"week_count": 13})
	if accepted.Status != http.StatusOK {
		t.Fatalf("version: an edit with the current version was refused: %d %s", accepted.Status, accepted.Raw)
	}
	if n := m.countRows(`SELECT week_count FROM terms WHERE id = ?`, m.termID); n != 13 {
		t.Errorf("fixture: the accepted edit stored week_count %d, want 13", n)
	}
}

// ---------------------------------------------------------------------------
// Interactions that a retry must not turn into duplicates
// ---------------------------------------------------------------------------

func TestChatRemovalIsOwnerOnly(t *testing.T) {
	m := newMemberAPI(t)

	sent := m.do("POST", "/api/v1/chat/messages", m.memberAToken,
		map[string]any{"client_message_id": "member-a-1", "kind": "TEXT", "text": "大家好"})
	if sent.Status != http.StatusOK {
		t.Fatalf("fixture: sending a message failed: %d %s", sent.Status, sent.Raw)
	}
	msgID := sent.data(t)["message"].(map[string]any)["id"].(string)

	refused := m.do("POST", "/api/v1/admin/chat/messages/"+msgID+"/remove", m.memberAToken,
		map[string]string{"reason": "我不喜欢"})
	if refused.Status != http.StatusForbidden {
		t.Fatalf("permission: a member used the admin removal endpoint: %d %s", refused.Status, refused.Raw)
	}
	// A live message is one that has not been recalled by an administrator.
	if n := m.countRows(`SELECT COUNT(*) FROM chat_messages WHERE id = ? AND recalled_at IS NULL`, msgID); n != 1 {
		t.Errorf("permission: the refused admin removal still removed the message")
	}

	allowed := m.do("POST", "/api/v1/admin/chat/messages/"+msgID+"/remove", m.ownerToken,
		map[string]string{"reason": "测试移除"})
	if allowed.Status != http.StatusOK {
		t.Fatalf("the owner could not remove a message: %d %s", allowed.Status, allowed.Raw)
	}
	if n := m.countRows(`SELECT COUNT(*) FROM chat_messages WHERE id = ? AND recalled_at IS NULL`, msgID); n != 0 {
		t.Errorf("owner removal left the message live")
	}
	// The removal must record who did it and drop the text, so the tombstone
	// cannot keep the content it was meant to remove.
	if n := m.countRows(`
SELECT COUNT(*) FROM chat_messages WHERE id = ? AND removed_by = ? AND text = ''`,
		msgID, m.ownerID); n != 1 {
		t.Errorf("owner removal did not record the admin or left the text in place")
	}
}

// ---------------------------------------------------------------------------
// The update package
// ---------------------------------------------------------------------------

// This is the regression guard for the defect that shipped: publishing an APK
// created no media reference, and an unreferenced upload is readable only by
// its uploader — so the update 404'd for exactly the three people who needed
// it. The guard lives here as well as in internal/release because the handler
// makes its own decision about who may read the file.
func TestPublishedReleaseIsDownloadableByNonPublisher(t *testing.T) {
	m := newMemberAPI(t)
	ctx := context.Background()

	const payload = "APK-BYTES-FOR-TEST"
	obj, err := m.mediaDB.Begin(ctx, spaceOf(t, m), m.ownerID, media.PurposeRelease,
		"god-region.apk", "application/vnd.android.package-archive", int64(len(payload)))
	if err != nil {
		t.Fatalf("fixture: reserving the upload failed: %v", err)
	}
	written, err := m.mediaStore.WriteTo(obj.StorageKey, strings.NewReader(payload),
		media.MaxBytesFor(media.PurposeRelease))
	if err != nil {
		t.Fatalf("fixture: writing the APK failed: %v", err)
	}
	if err := m.mediaDB.Complete(ctx, obj.ID, written.SizeBytes, written.SHA256); err != nil {
		t.Fatalf("fixture: completing the upload failed: %v", err)
	}
	published, err := release.NewStore(m.db()).Publish(ctx, &release.Release{
		VersionCode: 2, VersionName: "0.1.0", APKMediaID: obj.ID,
	})
	if err != nil {
		t.Fatalf("fixture: publishing failed: %v", err)
	}

	// A member who did not publish must see the release. The version code is
	// published as 2 because a client on 1 is the smallest valid "needs an
	// update" question the endpoint accepts — 0 is refused as a missing field.
	latest := m.do("GET", "/api/v1/releases/latest?current_version_code=1", m.memberAToken, nil)
	if latest.Status != http.StatusOK {
		t.Fatalf("permission: a member could not see the release: %d %s", latest.Status, latest.Raw)
	}
	if got := latest.data(t)["version_name"]; got != "0.1.0" {
		t.Errorf("fixture: release metadata is wrong: %v", got)
	}

	// ...and must be able to download it.
	download := m.do("GET", "/api/v1/releases/"+published.ID+"/apk", m.memberAToken, nil)
	if download.Status != http.StatusOK {
		t.Fatalf("permission: a member could not download the update (the shipped bug): %d %s",
			download.Status, download.Raw)
	}
	if string(download.Raw) != payload {
		t.Errorf("download returned different bytes than were published")
	}

	// A suspended member is stopped by the session check, before the file is
	// considered at all.
	if resp := m.do("GET", "/api/v1/releases/"+published.ID+"/apk", m.disabledToken, nil); resp.Status != http.StatusUnauthorized {
		t.Errorf("a disabled member downloaded the update: %d (want 401)", resp.Status)
	}
}

// spaceOf reads the space id from the database, since the release store needs
// it and the API does not expose it directly.
func spaceOf(t *testing.T, m *memberAPI) string {
	t.Helper()
	var id string
	if err := m.db().QueryRow(`SELECT id FROM spaces LIMIT 1`).Scan(&id); err != nil {
		t.Fatalf("fixture: reading the space id failed: %v", err)
	}
	return id
}

// ---------------------------------------------------------------------------
// Suspended members
// ---------------------------------------------------------------------------

// Disabling a member must take effect immediately for tokens already issued.
// Anything else would leave a removed roommate with working access until their
// token happened to expire.
//
// Two independent defences are checked here, because they fail differently:
//
//  1. Disabling revokes the member's sessions, which is what rejects the token
//     they already hold. This is the path that runs in practice.
//  2. The access-token check re-reads the account status and refuses a session
//     belonging to a suspended member even when the session itself is still
//     live. The second case below revives the session row directly to prove
//     that check stands on its own — otherwise a future change that stops
//     revoking sessions would silently reopen access with no test failing.
func TestDisabledMemberSessionIsRejected(t *testing.T) {
	m := newMemberAPI(t)

	for _, path := range []string{
		"/api/v1/members",
		"/api/v1/me",
		"/api/v1/schedules?term_id=" + m.termID,
		"/api/v1/chat/messages",
	} {
		resp := m.do("GET", path, m.disabledToken, nil)
		if resp.Status != http.StatusUnauthorized {
			t.Errorf("a disabled member reached %s: %d (want 401)", path, resp.Status)
		}
		if code := resp.errCode(t); code != "UNAUTHENTICATED" {
			t.Errorf("%s returned code %q, want UNAUTHENTICATED", path, code)
		}
	}

	// A write is refused too — the check is on the session, not on the verb.
	write := m.do("POST", "/api/v1/chat/messages", m.disabledToken,
		map[string]any{"kind": "TEXT", "text": "还在这"})
	if write.Status != http.StatusUnauthorized {
		t.Errorf("a disabled member could send a message: %d", write.Status)
	}
	if n := m.countRows(`SELECT COUNT(*) FROM chat_messages WHERE text = ?`, "还在这"); n != 0 {
		t.Errorf("a disabled member's message was stored: %d rows", n)
	}

	// The status in the database is what the check reads.
	if n := m.countRows(`SELECT COUNT(*) FROM users WHERE id = ? AND status = 'DISABLED'`, m.disabledID); n != 1 {
		t.Errorf("fixture: the member is not marked disabled in the database")
	}
	if n := m.countRows(`SELECT COUNT(*) FROM sessions WHERE user_id = ? AND revoked_at IS NULL`, m.disabledID); n != 0 {
		t.Errorf("fixture: disabling did not revoke the member's sessions")
	}

	// Revive the session row, leaving the account disabled. The token is now
	// rejected only because the status check refuses it.
	if _, err := m.db().Exec(
		`UPDATE sessions SET revoked_at = NULL WHERE user_id = ?`, m.disabledID); err != nil {
		t.Fatalf("fixture: could not revive the session: %v", err)
	}
	revived := m.do("GET", "/api/v1/me", m.disabledToken, nil)
	if revived.Status != http.StatusUnauthorized {
		t.Errorf("a suspended member's live session was accepted: %d (want 401 from the status check)",
			revived.Status)
	}

	// An active member is unaffected, proving the rejection is about status and
	// not about the route being broken for everyone.
	if resp := m.do("GET", "/api/v1/me", m.memberBToken, nil); resp.Status != http.StatusOK {
		t.Errorf("an active member was rejected: %d", resp.Status)
	}
}

// ---------------------------------------------------------------------------
// Avatars
// ---------------------------------------------------------------------------

// uploadAvatar reserves and sends one picture under the avatar purpose, the way
// the client does, and returns the media id the server assigned.
func (m *memberAPI) uploadAvatar(token, name, mime string, content []byte) string {
	m.t.Helper()
	begin := m.do("POST", "/api/v1/media/uploads", token, map[string]any{
		"purpose": "AVATAR", "name": name, "mime": mime, "size": len(content)})
	if begin.Status != http.StatusCreated {
		m.t.Fatalf("fixture: reserving an avatar failed: %d %s", begin.Status, begin.Raw)
	}
	id := begin.data(m.t)["upload_id"].(string)

	req, _ := http.NewRequest(http.MethodPut,
		m.server.URL+"/api/v1/media/uploads/"+id+"/content", bytes.NewReader(content))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := m.server.Client().Do(req)
	if err != nil {
		m.t.Fatalf("fixture: sending avatar bytes failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		m.t.Fatalf("fixture: avatar content upload = %d", resp.StatusCode)
	}
	return id
}

// getMedia fetches a stored file as the given member.
func (m *memberAPI) getMedia(token, mediaID string) int {
	m.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, m.server.URL+"/api/v1/media/"+mediaID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := m.server.Client().Do(req)
	if err != nil {
		m.t.Fatalf("fixture: media request failed: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// An avatar must be visible to the other members, not only to the one who set
// it. This is the same rule that once made an update package return 404 for
// everyone except the account that published it: an upload with no reference
// row is readable only by its uploader, and the other three phones would show
// the fallback initial forever.
func TestAvatarIsReadableByEveryMember(t *testing.T) {
	m := newMemberAPI(t)
	image := []byte("pretend-jpeg-bytes-for-an-avatar")

	mediaID := m.uploadAvatar(m.memberAToken, "头像.jpg", "image/jpeg", image)

	set := m.do("PUT", "/api/v1/me/avatar", m.memberAToken, map[string]string{"media_id": mediaID})
	if set.Status != http.StatusOK {
		t.Fatalf("setting an avatar failed: %d %s", set.Status, set.Raw)
	}
	if got := set.data(t)["avatar_media_id"]; got != mediaID {
		t.Fatalf("the response reported avatar %v, want %s", got, mediaID)
	}

	// The other member sees the id in the shared member list.
	list := m.do("GET", "/api/v1/members", m.memberBToken, nil)
	if list.Status != http.StatusOK {
		t.Fatalf("member list failed: %d %s", list.Status, list.Raw)
	}
	var seen any
	for _, entry := range list.Body["data"].([]any) {
		row := entry.(map[string]any)
		if row["id"] == m.memberAID {
			seen = row["avatar_media_id"]
		}
	}
	if seen != mediaID {
		t.Errorf("the member list shows avatar %v for the other member, want %s", seen, mediaID)
	}

	// And can actually download the picture.
	if code := m.getMedia(m.memberBToken, mediaID); code != http.StatusOK {
		t.Errorf("another member got %d for the avatar, want 200", code)
	}

	// The reference is what grants that read, so assert it exists rather than
	// trusting the status code alone.
	if n := m.countRows(
		`SELECT COUNT(*) FROM media_refs WHERE media_id = ? AND entity_type = 'avatar' AND entity_id = ?`,
		mediaID, m.memberAID); n != 1 {
		t.Errorf("the avatar has no reference row; other members would lose access: %d rows", n)
	}

	// The owner of the account sees it on /me as well, which is what the
	// settings screen reads.
	me := m.do("GET", "/api/v1/me", m.memberAToken, nil)
	if me.Status != http.StatusOK || me.data(t)["avatar_media_id"] != mediaID {
		t.Errorf("/me did not report the avatar: %d %v", me.Status, me.data(t)["avatar_media_id"])
	}
}

// A member must not be able to adopt someone else's upload as their avatar.
func TestAvatarRejectsSomeoneElsesUpload(t *testing.T) {
	m := newMemberAPI(t)
	theirs := m.uploadAvatar(m.memberBToken, "别人的头像.jpg", "image/jpeg", []byte("someone-elses-picture"))

	resp := m.do("PUT", "/api/v1/me/avatar", m.memberAToken, map[string]string{"media_id": theirs})
	if resp.Status != http.StatusUnprocessableEntity {
		t.Fatalf("adopting another member's upload = %d, want 422", resp.Status)
	}
	if n := m.countRows(`SELECT COUNT(*) FROM users WHERE id = ? AND avatar_media_id = ?`,
		m.memberAID, theirs); n != 0 {
		t.Errorf("the avatar was stored despite the refusal")
	}
	if n := m.countRows(
		`SELECT COUNT(*) FROM media_refs WHERE media_id = ? AND entity_type = 'avatar' AND entity_id = ?`,
		theirs, m.memberAID); n != 0 {
		t.Errorf("a reference was written for an upload the member does not own")
	}

	// The other member's own picture is untouched and still theirs to use.
	if set := m.do("PUT", "/api/v1/me/avatar", m.memberBToken,
		map[string]string{"media_id": theirs}); set.Status != http.StatusOK {
		t.Errorf("the owner of the upload could not use it: %d %s", set.Status, set.Raw)
	}
}

// The avatar purpose carries the 1 MiB limit, so an upload that declares itself
// an avatar cannot smuggle a full-size photo in.
func TestAvatarOverTheSizeLimitIsRefused(t *testing.T) {
	m := newMemberAPI(t)

	// The refusal lands at reservation, before any bytes are sent, so the
	// uploader does not spend data on a picture that would be discarded.
	oversized := bytes.Repeat([]byte("x"), (1<<20)+1)
	begin := m.do("POST", "/api/v1/media/uploads", m.memberAToken, map[string]any{
		"purpose": "AVATAR", "name": "太大.jpg", "mime": "image/jpeg", "size": len(oversized)})
	if begin.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("reserving a 1 MiB + 1 avatar = %d, want 413", begin.Status)
	}
	if n := m.countRows(`SELECT COUNT(*) FROM media_objects WHERE original_name = ?`, "太大.jpg"); n != 0 {
		t.Errorf("a refused reservation still wrote a row: %d", n)
	}

	// Exactly at the limit is accepted, and works end to end — otherwise the
	// test above would pass just as well if avatars were broken entirely.
	atLimit := bytes.Repeat([]byte("x"), 1<<20)
	beginOK := m.do("POST", "/api/v1/media/uploads", m.memberAToken, map[string]any{
		"purpose": "AVATAR", "name": "刚好.jpg", "mime": "image/jpeg", "size": len(atLimit)})
	if beginOK.Status != http.StatusCreated {
		t.Fatalf("an avatar of exactly 1 MiB was refused: %d %s", beginOK.Status, beginOK.Raw)
	}
	id := beginOK.data(t)["upload_id"].(string)
	req, _ := http.NewRequest(http.MethodPut,
		m.server.URL+"/api/v1/media/uploads/"+id+"/content", bytes.NewReader(atLimit))
	req.Header.Set("Authorization", "Bearer "+m.memberAToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := m.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sending exactly 1 MiB = %d, want 200", resp.StatusCode)
	}
	if set := m.do("PUT", "/api/v1/me/avatar", m.memberAToken,
		map[string]string{"media_id": id}); set.Status != http.StatusOK {
		t.Fatalf("an avatar of exactly 1 MiB could not be set: %d %s", set.Status, set.Raw)
	}

	// The same picture under the general image purpose is still allowed, which
	// proves the refusal is the avatar limit and not a broken upload path.
	beginImage := m.do("POST", "/api/v1/media/uploads", m.memberAToken, map[string]any{
		"purpose": "IMAGE", "name": "大图.jpg", "mime": "image/jpeg", "size": len(oversized)})
	if beginImage.Status != http.StatusCreated {
		t.Fatalf("an image upload of the same size was refused: %d %s", beginImage.Status, beginImage.Raw)
	}
}

// An upload made for another purpose must not be adoptable as an avatar: the
// purpose is what carries the size limit and the inline rendering rule.
func TestAvatarRejectsOtherPurposes(t *testing.T) {
	m := newMemberAPI(t)

	// Two uploads, each of which only the purpose rule can refuse: this one is
	// a plain image. It is the member's own and small enough, so if the purpose
	// were not checked it would be accepted and every phone would then fetch it
	// as an avatar.
	begin := m.do("POST", "/api/v1/media/uploads", m.memberAToken, map[string]any{
		"purpose": "IMAGE", "name": "聊天图.jpg", "mime": "image/jpeg", "size": 18})
	if begin.Status != http.StatusCreated {
		t.Fatalf("fixture: image reservation failed: %d %s", begin.Status, begin.Raw)
	}
	id := begin.data(t)["upload_id"].(string)
	req, _ := http.NewRequest(http.MethodPut,
		m.server.URL+"/api/v1/media/uploads/"+id+"/content", bytes.NewReader([]byte("an-ordinary-image")))
	req.Header.Set("Authorization", "Bearer "+m.memberAToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := m.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fixture: image upload = %d", resp.StatusCode)
	}

	set := m.do("PUT", "/api/v1/me/avatar", m.memberAToken, map[string]string{"media_id": id})
	if set.Status != http.StatusUnprocessableEntity {
		t.Fatalf("adopting an IMAGE upload as an avatar = %d, want 422", set.Status)
	}
	if n := m.countRows(`SELECT COUNT(*) FROM users WHERE id = ? AND avatar_media_id = ?`,
		m.memberAID, id); n != 0 {
		t.Errorf("the image was stored as an avatar despite the refusal")
	}
	// The general image upload is otherwise fine, so the refusal is about the
	// purpose and not about that upload being broken.
	if code := m.getMedia(m.memberAToken, id); code != http.StatusOK {
		t.Errorf("fixture: the image upload is not readable by its uploader: %d", code)
	}
}

// Clearing an avatar must drop the reference, so the old picture is no longer
// readable by the other members and the collector may eventually remove it.
func TestClearingAvatarFreesTheOldPicture(t *testing.T) {
	m := newMemberAPI(t)

	mediaID := m.uploadAvatar(m.memberAToken, "头像.png", "image/png", []byte("png-bytes-here"))
	if set := m.do("PUT", "/api/v1/me/avatar", m.memberAToken,
		map[string]string{"media_id": mediaID}); set.Status != http.StatusOK {
		t.Fatalf("fixture: setting the avatar failed: %d %s", set.Status, set.Raw)
	}

	clear := m.do("DELETE", "/api/v1/me/avatar", m.memberAToken, nil)
	if clear.Status != http.StatusOK {
		t.Fatalf("clearing the avatar = %d %s", clear.Status, clear.Raw)
	}
	if got := clear.data(t)["avatar_media_id"]; got != nil && got != "" {
		t.Errorf("the avatar survived clearing: %v", got)
	}
	if n := m.countRows(
		`SELECT COUNT(*) FROM media_refs WHERE media_id = ? AND entity_type = 'avatar'`,
		mediaID); n != 0 {
		t.Errorf("the reference row survived clearing: %d rows", n)
	}
	if code := m.getMedia(m.memberBToken, mediaID); code != http.StatusNotFound {
		t.Errorf("another member can still read a cleared avatar: %d, want 404", code)
	}

	// Replacing rather than clearing behaves the same way for the old picture.
	first := m.uploadAvatar(m.memberAToken, "第一张.jpg", "image/jpeg", []byte("first-avatar"))
	second := m.uploadAvatar(m.memberAToken, "第二张.jpg", "image/jpeg", []byte("second-avatar"))
	if set := m.do("PUT", "/api/v1/me/avatar", m.memberAToken,
		map[string]string{"media_id": first}); set.Status != http.StatusOK {
		t.Fatalf("fixture: first avatar failed: %d %s", set.Status, set.Raw)
	}
	if set := m.do("PUT", "/api/v1/me/avatar", m.memberAToken,
		map[string]string{"media_id": second}); set.Status != http.StatusOK {
		t.Fatalf("replacing the avatar failed: %d %s", set.Status, set.Raw)
	}
	if n := m.countRows(`SELECT COUNT(*) FROM media_refs WHERE media_id = ? AND entity_type = 'avatar'`,
		first); n != 0 {
		t.Errorf("the replaced avatar is still referenced: %d rows", n)
	}
	if n := m.countRows(`SELECT COUNT(*) FROM users WHERE id = ? AND avatar_media_id = ?`,
		m.memberAID, second); n != 1 {
		t.Errorf("the replacement was not stored")
	}
}

// One member's avatar change must not touch anyone else's.
func TestAvatarChangeDoesNotAffectOtherMembers(t *testing.T) {
	m := newMemberAPI(t)

	theirs := m.uploadAvatar(m.memberBToken, "乙.jpg", "image/jpeg", []byte("member-b-avatar"))
	if set := m.do("PUT", "/api/v1/me/avatar", m.memberBToken,
		map[string]string{"media_id": theirs}); set.Status != http.StatusOK {
		t.Fatalf("fixture: member B avatar failed: %d %s", set.Status, set.Raw)
	}
	mine := m.uploadAvatar(m.memberAToken, "甲.jpg", "image/jpeg", []byte("member-a-avatar"))
	if set := m.do("PUT", "/api/v1/me/avatar", m.memberAToken,
		map[string]string{"media_id": mine}); set.Status != http.StatusOK {
		t.Fatalf("member A avatar failed: %d %s", set.Status, set.Raw)
	}

	if n := m.countRows(`SELECT COUNT(*) FROM users WHERE id = ? AND avatar_media_id = ?`,
		m.memberBID, theirs); n != 1 {
		t.Errorf("member B's avatar was changed by member A's update")
	}
	if code := m.getMedia(m.memberAToken, theirs); code != http.StatusOK {
		t.Errorf("member A cannot read member B's avatar: %d", code)
	}
}
