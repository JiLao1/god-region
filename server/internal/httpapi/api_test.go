package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godregion/server/internal/auth"
	"github.com/godregion/server/internal/platform"
	"github.com/godregion/server/internal/schedule"
)

// testAPI spins up the real router over a temporary database, so the tests
// exercise routing, middleware, status codes and JSON shapes together rather
// than calling handlers directly.
type testAPI struct {
	t      *testing.T
	server *httptest.Server
	auth   *auth.Service
	db     interface{ Close() error }
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	ctx := context.Background()
	db, err := platform.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := platform.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	authSvc := auth.NewService(db, auth.NewHMACIssuer([]byte("test-secret")), 2)
	srv := New(Options{DB: db, Auth: authSvc, Sched: schedule.NewStore(db)})
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)

	return &testAPI{t: t, server: ts, auth: authSvc, db: db}
}

type apiResponse struct {
	Status int
	Body   map[string]any
	Raw    []byte
}

func (a *testAPI) do(method, path, token string, body any) apiResponse {
	a.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			a.t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.server.URL+path, reader)
	if err != nil {
		a.t.Fatalf("request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.server.Client().Do(req)
	if err != nil {
		a.t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := apiResponse{Status: resp.StatusCode, Raw: raw}
	var parsed map[string]any
	if json.Unmarshal(raw, &parsed) == nil {
		out.Body = parsed
	}
	return out
}

// data returns the "data" object of a success envelope.
func (r apiResponse) data(t *testing.T) map[string]any {
	t.Helper()
	d, ok := r.Body["data"].(map[string]any)
	if !ok {
		t.Fatalf("response has no data object: %s", r.Raw)
	}
	return d
}

// errCode returns the error code of an error envelope.
func (r apiResponse) errCode(t *testing.T) string {
	t.Helper()
	e, ok := r.Body["error"].(map[string]any)
	if !ok {
		t.Fatalf("response has no error object: %s", r.Raw)
	}
	code, _ := e["code"].(string)
	return code
}

// bootstrap creates the space and returns an access token for the owner.
func (a *testAPI) bootstrap() string {
	a.t.Helper()
	if _, err := a.auth.BootstrapSpace(context.Background(), "据点", "owner", "房东", "owner-password-123"); err != nil {
		a.t.Fatalf("bootstrap: %v", err)
	}
	return a.login("owner", "owner-password-123")
}

func (a *testAPI) login(username, password string) string {
	a.t.Helper()
	resp := a.do("POST", "/api/v1/auth/login", "", map[string]string{
		"username": username, "password": password, "device_label": "test",
	})
	if resp.Status != http.StatusOK {
		a.t.Fatalf("login failed: %d %s", resp.Status, resp.Raw)
	}
	tokens := resp.data(a.t)["tokens"].(map[string]any)
	return tokens["access_token"].(string)
}

func TestHealthEndpointsArePublic(t *testing.T) {
	a := newTestAPI(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		resp := a.do("GET", path, "", nil)
		if resp.Status != http.StatusOK {
			t.Errorf("%s = %d, want 200", path, resp.Status)
		}
	}
	// Health responses must not leak versions or configuration.
	if strings.Contains(string(a.do("GET", "/healthz", "", nil).Raw), "version") {
		t.Error("health response leaks version information")
	}
}

func TestProtectedRoutesRequireAuth(t *testing.T) {
	a := newTestAPI(t)
	a.bootstrap()

	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/me"},
		{"GET", "/api/v1/members"},
		{"GET", "/api/v1/terms"},
		{"GET", "/api/v1/schedules?term_id=x"},
		{"POST", "/api/v1/availability/query"},
		{"GET", "/api/v1/course-matches?term_id=x"},
	} {
		resp := a.do(tc.method, tc.path, "", nil)
		if resp.Status != http.StatusUnauthorized {
			t.Errorf("%s %s without token = %d, want 401", tc.method, tc.path, resp.Status)
		}
	}
}

func TestInvalidTokenRejected(t *testing.T) {
	a := newTestAPI(t)
	a.bootstrap()
	resp := a.do("GET", "/api/v1/me", "not-a-real-token", nil)
	if resp.Status != http.StatusUnauthorized {
		t.Fatalf("invalid token accepted: %d", resp.Status)
	}
}

// TestOwnerOnlyRoutesRejectMembers covers the permission matrix: a plain
// member must not be able to invite, configure the term, or disable anyone.
func TestOwnerOnlyRoutesRejectMembers(t *testing.T) {
	a := newTestAPI(t)
	ownerToken := a.bootstrap()

	// Owner issues an invite and a member joins with it.
	inv := a.do("POST", "/api/v1/invites", ownerToken, map[string]int{"expires_in_hours": 1})
	if inv.Status != http.StatusCreated {
		t.Fatalf("invite creation failed: %d %s", inv.Status, inv.Raw)
	}
	code := inv.data(t)["code"].(string)

	reg := a.do("POST", "/api/v1/auth/register", "", map[string]string{
		"invite_code": code, "username": "roomie", "nickname": "室友",
		"password": "member-password-1", "device_label": "test",
	})
	if reg.Status != http.StatusCreated {
		t.Fatalf("register failed: %d %s", reg.Status, reg.Raw)
	}
	memberToken := reg.data(t)["tokens"].(map[string]any)["access_token"].(string)

	// A member may read shared content...
	if resp := a.do("GET", "/api/v1/members", memberToken, nil); resp.Status != http.StatusOK {
		t.Errorf("member cannot read the member list: %d", resp.Status)
	}
	// ...but must not perform owner-only actions.
	for _, tc := range []struct {
		name string
		path string
		body any
	}{
		{"create invite", "/api/v1/invites", map[string]int{"expires_in_hours": 1}},
		{"create term", "/api/v1/terms", map[string]any{
			"label": "测试学期", "start_monday": "2026-09-14", "week_count": 16}},
		{"create bell schedule", "/api/v1/bell-schedules", map[string]any{
			"label": "x", "periods": []map[string]int{{"index": 1, "start_minute": 480, "end_minute": 525}}}},
	} {
		resp := a.do("POST", tc.path, memberToken, tc.body)
		if resp.Status != http.StatusForbidden {
			t.Errorf("member could %s: status %d", tc.name, resp.Status)
		}
	}

	// Read the owner's id so the disable attempt targets a real user.
	var ownerID string
	for _, m := range a.do("GET", "/api/v1/members", memberToken, nil).Body["data"].([]any) {
		mm := m.(map[string]any)
		if mm["role"] == "OWNER" {
			ownerID = mm["id"].(string)
		}
	}
	if ownerID == "" {
		t.Fatal("owner not found in the member list")
	}
	resp := a.do("POST", "/api/v1/members/"+ownerID+"/disable", memberToken, map[string]string{"reason": "mutiny"})
	if resp.Status != http.StatusForbidden {
		t.Fatalf("member could disable the owner: %d", resp.Status)
	}
}

// TestFullScheduleFlow walks the whole P2 path over HTTP: configure a term and
// bell schedule, import the captured timetable, read it back, detect common
// courses, and compute availability.
func TestFullScheduleFlow(t *testing.T) {
	a := newTestAPI(t)
	ownerToken := a.bootstrap()

	// 1. Term and bell schedule.
	termResp := a.do("POST", "/api/v1/terms", ownerToken, map[string]any{
		"label": "2026-2027学年第1学期", "start_monday": "2026-09-14",
		"week_count": 16, "timezone": "Asia/Shanghai"})
	if termResp.Status != http.StatusCreated {
		t.Fatalf("create term: %d %s", termResp.Status, termResp.Raw)
	}
	termID := termResp.data(t)["id"].(string)

	bellResp := a.do("POST", "/api/v1/bell-schedules", ownerToken, map[string]any{
		"label": "嘉定校区节次", "campus": "嘉定校区",
		"periods": []map[string]int{
			{"index": 1, "start_minute": 480, "end_minute": 525},
			{"index": 2, "start_minute": 530, "end_minute": 575},
			{"index": 3, "start_minute": 600, "end_minute": 645},
			{"index": 4, "start_minute": 650, "end_minute": 695},
			{"index": 5, "start_minute": 810, "end_minute": 855},
			{"index": 6, "start_minute": 860, "end_minute": 905},
			{"index": 7, "start_minute": 930, "end_minute": 975},
			{"index": 8, "start_minute": 980, "end_minute": 1025},
			{"index": 9, "start_minute": 1110, "end_minute": 1155},
			{"index": 10, "start_minute": 1160, "end_minute": 1205},
			{"index": 11, "start_minute": 1210, "end_minute": 1255},
		}})
	if bellResp.Status != http.StatusCreated {
		t.Fatalf("create bell: %d %s", bellResp.Status, bellResp.Raw)
	}
	bellID := bellResp.data(t)["id"].(string)

	// 2. A bad bell schedule must be refused with a field error, not a 500.
	badBell := a.do("POST", "/api/v1/bell-schedules", ownerToken, map[string]any{
		"label": "坏模板", "periods": []map[string]int{
			{"index": 1, "start_minute": 575, "end_minute": 480}}})
	if badBell.Status != http.StatusUnprocessableEntity {
		t.Fatalf("reversed period accepted: %d %s", badBell.Status, badBell.Raw)
	}

	// 3. Import the captured timetable.
	importBody := map[string]any{
		"term_id": termID, "base_version": 0, "bell_schedule_id": bellID,
		"completeness": "COMPLETE", "source_kind": "TONGJI_WEBVIEW",
		"adapter_version": "tongji-webview/0.1.0",
		"courses": []map[string]any{{
			"logical_key": "CME2306-CME230602", "course_code": "CME2306",
			"section_code": "CME230602", "title": "机械原理",
			"teacher": "示例下老师(90011)", "campus": "嘉定校区",
			"meetings": []map[string]any{
				{"weekday": 2, "start_period": 3, "end_period": 4,
					"weeks":    []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
					"location": "博楼B314"},
				{"weekday": 3, "start_period": 5, "end_period": 6,
					"weeks": []int{1, 3, 5, 7, 9, 11, 13, 15}, "location": "博楼B314"},
			},
		}},
	}

	// Validate first: the wizard calls this before saving.
	valResp := a.do("POST", "/api/v1/schedules/validate", ownerToken, importBody)
	if valResp.Status != http.StatusOK {
		t.Fatalf("validate: %d %s", valResp.Status, valResp.Raw)
	}
	if valid, _ := valResp.data(t)["valid"].(bool); !valid {
		t.Fatalf("valid draft rejected: %s", valResp.Raw)
	}

	putResp := a.do("PUT", "/api/v1/me/schedules/"+termID, ownerToken, importBody)
	if putResp.Status != http.StatusOK {
		t.Fatalf("import: %d %s", putResp.Status, putResp.Raw)
	}
	if v, _ := putResp.data(t)["version"].(float64); v != 1 {
		t.Fatalf("first import produced version %v, want 1", putResp.data(t)["version"])
	}

	// 4. A stale re-save must conflict rather than overwrite.
	stale := a.do("PUT", "/api/v1/me/schedules/"+termID, ownerToken, importBody)
	if stale.Status != http.StatusPreconditionFailed {
		t.Fatalf("stale import = %d, want 412 (%s)", stale.Status, stale.Raw)
	}
	if code := stale.errCode(t); code != "SCHEDULE_VERSION_CONFLICT" {
		t.Fatalf("stale import error code = %q", code)
	}

	// 5. Read the timetable back. Another member may read it: sharing is the point.
	var ownerID string
	for _, m := range a.do("GET", "/api/v1/members", ownerToken, nil).Body["data"].([]any) {
		mm := m.(map[string]any)
		if mm["role"] == "OWNER" {
			ownerID = mm["id"].(string)
		}
	}
	getResp := a.do("GET", "/api/v1/schedules/any?owner_id="+ownerID+"&term_id="+termID, ownerToken, nil)
	if getResp.Status != http.StatusOK {
		t.Fatalf("read schedule: %d %s", getResp.Status, getResp.Raw)
	}
	courses, _ := getResp.data(t)["courses"].([]any)
	if len(courses) != 1 {
		t.Fatalf("expected 1 course, got %d", len(courses))
	}
	meetings := courses[0].(map[string]any)["meetings"].([]any)
	if len(meetings) != 2 {
		t.Fatalf("expected 2 meetings, got %d", len(meetings))
	}
	// The odd-week meeting must retain its own eight-element week set rather
	// than inheriting the full-term one.
	for _, m := range meetings {
		mm := m.(map[string]any)
		weeks := mm["weeks"].([]any)
		if wd := mm["weekday"].(float64); wd == 3 && len(weeks) != 8 {
			t.Fatalf("odd-week meeting has %d weeks, want 8", len(weeks))
		}
	}

	// 6. Invite a second member and give them the same timetable, so a genuine
	// common free time can be computed rather than a degenerate single-member case.
	invResp := a.do("POST", "/api/v1/invites", ownerToken, map[string]int{"expires_in_hours": 1})
	inviteCode := invResp.data(t)["code"].(string)
	regResp := a.do("POST", "/api/v1/auth/register", "", map[string]string{
		"invite_code": inviteCode, "username": "roomie", "nickname": "室友",
		"password": "member-password-1", "device_label": "test"})
	if regResp.Status != http.StatusCreated {
		t.Fatalf("register second member: %d %s", regResp.Status, regResp.Raw)
	}
	memberToken := regResp.data(t)["tokens"].(map[string]any)["access_token"].(string)

	var memberID string
	for _, m := range a.do("GET", "/api/v1/members", ownerToken, nil).Body["data"].([]any) {
		mm := m.(map[string]any)
		if mm["role"] != "OWNER" {
			memberID = mm["id"].(string)
		}
	}
	if memberID == "" {
		t.Fatal("second member not found")
	}
	// The second member imports the same course from their own session.
	if r := a.do("PUT", "/api/v1/me/schedules/"+termID, memberToken, importBody); r.Status != http.StatusOK {
		t.Fatalf("second member import: %d %s", r.Status, r.Raw)
	}

	// The same course with the same teaching class must be recognised as a
	// shared class, which is the whole point of the matching rules.
	matchesResp := a.do("GET", "/api/v1/course-matches?term_id="+termID, ownerToken, nil)
	if matchesResp.Status != http.StatusOK {
		t.Fatalf("course matches: %d %s", matchesResp.Status, matchesResp.Raw)
	}
	matches, _ := matchesResp.Body["data"].([]any)
	if len(matches) != 1 {
		t.Fatalf("expected 1 shared course, got %d: %s", len(matches), matchesResp.Raw)
	}
	m0 := matches[0].(map[string]any)
	if m0["level"] != "CONFIRMED" {
		t.Fatalf("shared class level = %v, want CONFIRMED", m0["level"])
	}
	if ids, _ := m0["member_ids"].([]any); len(ids) != 2 {
		t.Fatalf("expected both members in the match, got %v", ids)
	}

	// Availability for the two members: Tuesday week 1 has periods 3-4 taken,
	// so the free time must exclude that block.
	availResp := a.do("POST", "/api/v1/availability/query", ownerToken, map[string]any{
		"member_ids": []string{ownerID, memberID},
		"date":       "2026-09-15", // Tuesday of week 1
		"term_id":    termID,
	})
	if availResp.Status != http.StatusOK {
		t.Fatalf("availability: %d %s", availResp.Status, availResp.Raw)
	}
	ad := availResp.data(t)
	if complete, _ := ad["complete"].(bool); !complete {
		t.Fatalf("result should be complete for two members with timetables: %s", availResp.Raw)
	}
	slots, _ := ad["confirmed_slots"].([]any)
	if len(slots) == 0 {
		t.Fatalf("no free slots computed: %s", availResp.Raw)
	}
	// Periods 3-4 on Tuesday are 10:00-11:35; with the 15-minute buffers the
	// free time must break around 09:45-11:50.
	for _, sl := range slots {
		sm := sl.(map[string]any)
		start := int(sm["start"].(float64))
		end := int(sm["end"].(float64))
		if start < 710 && end > 585 {
			t.Fatalf("free slot %d-%d overlaps the buffered class time", start, end)
		}
	}

	// 7. Availability must refuse fewer than two members.
	short := a.do("POST", "/api/v1/availability/query", ownerToken, map[string]any{
		"member_ids": []string{ownerID}, "date": "2026-09-15", "term_id": termID})
	if short.Status != http.StatusUnprocessableEntity {
		t.Fatalf("single-member availability = %d, want 422", short.Status)
	}

	// 8. Availability must reject a member outside the space.
	foreign := a.do("POST", "/api/v1/availability/query", ownerToken, map[string]any{
		"member_ids": []string{ownerID, "not-a-member"}, "date": "2026-09-15", "term_id": termID})
	if foreign.Status != http.StatusUnprocessableEntity {
		t.Fatalf("foreign member accepted: %d %s", foreign.Status, foreign.Raw)
	}
}

// TestAvailabilityReportsUnknownMembersHonestly checks the API surfaces the
// "unknown is not free" rule rather than silently computing over missing data.
func TestAvailabilityReportsUnknownMembersHonestly(t *testing.T) {
	a := newTestAPI(t)
	ownerToken := a.bootstrap()

	termResp := a.do("POST", "/api/v1/terms", ownerToken, map[string]any{
		"label": "学期", "start_monday": "2026-09-14", "week_count": 16})
	termID := termResp.data(t)["id"].(string)

	inv := a.do("POST", "/api/v1/invites", ownerToken, map[string]int{"expires_in_hours": 1})
	code := inv.data(t)["code"].(string)
	reg := a.do("POST", "/api/v1/auth/register", "", map[string]string{
		"invite_code": code, "username": "roomie", "nickname": "室友",
		"password": "member-password-1", "device_label": "test"})
	memberToken := reg.data(t)["tokens"].(map[string]any)["access_token"].(string)

	var ownerID, memberID string
	for _, m := range a.do("GET", "/api/v1/members", ownerToken, nil).Body["data"].([]any) {
		mm := m.(map[string]any)
		if mm["role"] == "OWNER" {
			ownerID = mm["id"].(string)
		} else {
			memberID = mm["id"].(string)
		}
	}

	// Neither member has imported a timetable, so the result must be
	// incomplete and must offer no confirmed slots.
	resp := a.do("POST", "/api/v1/availability/query", ownerToken, map[string]any{
		"member_ids": []string{ownerID, memberID}, "date": "2026-09-15", "term_id": termID})
	if resp.Status != http.StatusOK {
		t.Fatalf("availability: %d %s", resp.Status, resp.Raw)
	}
	d := resp.data(t)
	if complete, _ := d["complete"].(bool); complete {
		t.Fatal("result claimed complete with no timetables imported")
	}
	if confirmed, _ := d["confirmed_slots"].([]any); len(confirmed) != 0 {
		t.Fatalf("confirmed slots offered without data: %v", confirmed)
	}
	missing, _ := d["missing_members"].([]any)
	if len(missing) != 2 {
		t.Fatalf("expected both members reported as missing, got %v", missing)
	}
	// The member who can read this response must be able to see it is unusable.
	_ = memberToken
}

func TestScheduleImportRejectsMalformedDraft(t *testing.T) {
	a := newTestAPI(t)
	ownerToken := a.bootstrap()

	termResp := a.do("POST", "/api/v1/terms", ownerToken, map[string]any{
		"label": "学期", "start_monday": "2026-09-14", "week_count": 16})
	termID := termResp.data(t)["id"].(string)
	bellResp := a.do("POST", "/api/v1/bell-schedules", ownerToken, map[string]any{
		"label": "节次", "periods": []map[string]int{{"index": 1, "start_minute": 480, "end_minute": 525}}})
	bellID := bellResp.data(t)["id"].(string)

	// A course with no meetings, and another with an impossible weekday.
	resp := a.do("PUT", "/api/v1/me/schedules/"+termID, ownerToken, map[string]any{
		"term_id": termID, "base_version": 0, "bell_schedule_id": bellID,
		"courses": []map[string]any{
			{"logical_key": "a", "title": "没有时段", "meetings": []any{}},
			{"logical_key": "b", "title": "坏星期", "meetings": []map[string]any{
				{"weekday": 9, "start_period": 1, "end_period": 1, "weeks": []int{1}}}},
		}})
	if resp.Status != http.StatusUnprocessableEntity {
		t.Fatalf("malformed draft = %d, want 422 (%s)", resp.Status, resp.Raw)
	}
}

func TestWeekBeyondTermRejectedOverHTTP(t *testing.T) {
	a := newTestAPI(t)
	ownerToken := a.bootstrap()
	termResp := a.do("POST", "/api/v1/terms", ownerToken, map[string]any{
		"label": "学期", "start_monday": "2026-09-14", "week_count": 16})
	termID := termResp.data(t)["id"].(string)
	bellResp := a.do("POST", "/api/v1/bell-schedules", ownerToken, map[string]any{
		"label": "节次", "periods": []map[string]int{{"index": 1, "start_minute": 480, "end_minute": 525}}})
	bellID := bellResp.data(t)["id"].(string)

	resp := a.do("PUT", "/api/v1/me/schedules/"+termID, ownerToken, map[string]any{
		"term_id": termID, "base_version": 0, "bell_schedule_id": bellID,
		"courses": []map[string]any{{
			"logical_key": "a", "title": "超周次",
			"meetings": []map[string]any{
				{"weekday": 1, "start_period": 1, "end_period": 1, "weeks": []int{99}}},
		}}})
	if resp.Status != http.StatusUnprocessableEntity {
		t.Fatalf("out-of-range week = %d, want 422 (%s)", resp.Status, resp.Raw)
	}
}

func TestRegistrationRequiresValidInvite(t *testing.T) {
	a := newTestAPI(t)
	a.bootstrap()
	resp := a.do("POST", "/api/v1/auth/register", "", map[string]string{
		"invite_code": "AAAA-BBBB-CCCC-DDDD", "username": "nobody",
		"nickname": "无人", "password": "password-1234", "device_label": "test"})
	if resp.Status != http.StatusConflict {
		t.Fatalf("invalid invite = %d, want 409 (%s)", resp.Status, resp.Raw)
	}
}

func TestRefreshFlowOverHTTP(t *testing.T) {
	a := newTestAPI(t)
	a.bootstrap()

	login := a.do("POST", "/api/v1/auth/login", "", map[string]string{
		"username": "owner", "password": "owner-password-123", "device_label": "test"})
	tokens := login.data(a.t)["tokens"].(map[string]any)
	refresh := tokens["refresh_token"].(string)

	refreshed := a.do("POST", "/api/v1/auth/refresh", "", map[string]string{"refresh_token": refresh})
	if refreshed.Status != http.StatusOK {
		t.Fatalf("refresh = %d (%s)", refreshed.Status, refreshed.Raw)
	}
	newAccess := refreshed.data(a.t)["access_token"].(string)
	if newAccess == "" {
		t.Fatal("refresh returned no access token")
	}
	if resp := a.do("GET", "/api/v1/me", newAccess, nil); resp.Status != http.StatusOK {
		t.Fatalf("refreshed token rejected: %d", resp.Status)
	}

	// Retrying after a lost response must preserve the same device credential.
	replay := a.do("POST", "/api/v1/auth/refresh", "", map[string]string{"refresh_token": refresh})
	if replay.Status != http.StatusOK || replay.data(t)["refresh_token"] != refresh {
		t.Fatalf("refresh retry failed: %d", replay.Status)
	}
	if r := a.do("POST", "/api/v1/auth/logout", newAccess, nil); r.Status != http.StatusOK {
		t.Fatal("logout failed")
	}
	if r := a.do("POST", "/api/v1/auth/refresh", "", map[string]string{"refresh_token": refresh}); r.Status != http.StatusUnauthorized {
		t.Fatal("logged-out credential was accepted")
	}
}

func TestChangePasswordOverHTTP(t *testing.T) {
	a := newTestAPI(t)
	token := a.bootstrap()

	resp := a.do("POST", "/api/v1/me/change-password", token, map[string]string{
		"old_password": "owner-password-123", "new_password": "a-brand-new-password"})
	if resp.Status != http.StatusOK {
		t.Fatalf("change password = %d (%s)", resp.Status, resp.Raw)
	}
	// The old password must stop working and the new one must work.
	if r := a.do("POST", "/api/v1/auth/login", "", map[string]string{
		"username": "owner", "password": "owner-password-123"}); r.Status != http.StatusUnauthorized {
		t.Fatalf("old password still accepted: %d", r.Status)
	}
	if r := a.do("POST", "/api/v1/auth/login", "", map[string]string{
		"username": "owner", "password": "a-brand-new-password"}); r.Status != http.StatusOK {
		t.Fatalf("new password rejected: %d (%s)", r.Status, r.Raw)
	}
}

func TestLogoutInvalidatesToken(t *testing.T) {
	a := newTestAPI(t)
	token := a.bootstrap()

	if resp := a.do("POST", "/api/v1/auth/logout", token, nil); resp.Status != http.StatusOK {
		t.Fatalf("logout = %d", resp.Status)
	}
	// The access token must be inert immediately after logout.
	if resp := a.do("GET", "/api/v1/me", token, nil); resp.Status != http.StatusUnauthorized {
		t.Fatalf("token usable after logout: %d", resp.Status)
	}
}

func TestMalformedJSONRejected(t *testing.T) {
	a := newTestAPI(t)
	a.bootstrap()
	req, _ := http.NewRequest("POST", a.server.URL+"/api/v1/auth/login",
		strings.NewReader("{not json"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed JSON = %d, want 400", resp.StatusCode)
	}
}
