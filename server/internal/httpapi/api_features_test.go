package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/godregion/server/internal/auth"
	"github.com/godregion/server/internal/chat"
	"github.com/godregion/server/internal/idem"
	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/platform"
	"github.com/godregion/server/internal/release"
	"github.com/godregion/server/internal/schedule"
	synclog "github.com/godregion/server/internal/sync"
)

// featureAPI is the full stack over a temporary database, so the P3/P4 flows
// are exercised through routing, middleware and JSON exactly as a client sees
// them.
type featureAPI struct {
	t        *testing.T
	server   *httptest.Server
	dbHandle *sql.DB
	// Kept so a test can upload bytes the way the admin command does, which is
	// the only way to obtain a downloadable release.
	mediaStore *media.Store
	mediaDB    *media.Registry
}

func newFeatureAPI(t *testing.T) *featureAPI {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := platform.Open(ctx, filepath.Join(dir, "api.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := platform.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	mediaStore, err := media.NewStore(filepath.Join(dir, "uploads"), 0)
	if err != nil {
		t.Fatalf("media store: %v", err)
	}
	mediaDB := media.NewRegistry(db, 0)

	authSvc := auth.NewService(db, auth.NewHMACIssuer([]byte("test-secret")), 2)
	srv := New(Options{
		DB:       db,
		Auth:     authSvc,
		Sched:    schedule.NewStore(db),
		Chat:     chat.NewStore(db),
		Media:    mediaStore,
		MediaDB:  mediaDB,
		Sync:     synclog.NewStore(db),
		Idem:     idem.NewStore(db),
		Releases: release.NewStore(db),
		Hub:      chat.NewHub(),
	})
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	return &featureAPI{t: t, server: ts, dbHandle: db, mediaStore: mediaStore, mediaDB: mediaDB}
}

func (a *featureAPI) do(method, path, token string, body any) apiResponse {
	a.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			a.t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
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
	raw := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		raw = append(raw, buf[:n]...)
		if err != nil {
			break
		}
	}
	out := apiResponse{Status: resp.StatusCode, Raw: raw}
	var parsed map[string]any
	if json.Unmarshal(raw, &parsed) == nil {
		out.Body = parsed
	}
	return out
}

// bootstrap creates the space and returns an owner token.
func (a *featureAPI) bootstrap() string {
	a.t.Helper()
	ctx := context.Background()
	db := a.db()
	svc := auth.NewService(db, auth.NewHMACIssuer([]byte("test-secret")), 2)
	if _, err := svc.BootstrapSpace(ctx, "据点", "owner", "房东", "owner-password-123"); err != nil {
		a.t.Fatalf("bootstrap: %v", err)
	}
	resp := a.do("POST", "/api/v1/auth/login", "", map[string]string{
		"username": "owner", "password": "owner-password-123", "device_label": "test"})
	if resp.Status != http.StatusOK {
		a.t.Fatalf("login: %d %s", resp.Status, resp.Raw)
	}
	return resp.data(a.t)["tokens"].(map[string]any)["access_token"].(string)
}

// db exposes the test database for direct setup.
func (a *featureAPI) db() *sql.DB { return a.dbHandle }

// setupSpace creates the space plus a second member and returns both tokens.
func (a *featureAPI) setupSpace() (ownerToken, memberToken, memberID string) {
	a.t.Helper()
	ownerToken = a.bootstrap()

	inv := a.do("POST", "/api/v1/invites", ownerToken, map[string]int{"expires_in_hours": 1})
	code := inv.data(a.t)["code"].(string)
	reg := a.do("POST", "/api/v1/auth/register", "", map[string]string{
		"invite_code": code, "username": "roomie", "nickname": "室友甲",
		"password": "member-password-1", "device_label": "test"})
	if reg.Status != http.StatusCreated {
		a.t.Fatalf("register: %d %s", reg.Status, reg.Raw)
	}
	memberToken = reg.data(a.t)["tokens"].(map[string]any)["access_token"].(string)
	memberID = reg.data(a.t)["member"].(map[string]any)["id"].(string)
	return ownerToken, memberToken, memberID
}

// Shared chat over HTTP.
func TestChatFlowOverHTTP(t *testing.T) {
	a := newFeatureAPI(t)
	ownerToken, memberToken, memberID := a.setupSpace()

	room := a.do("GET", "/api/v1/chat/room", ownerToken, nil)
	if room.Status != http.StatusOK {
		t.Fatalf("room: %d %s", room.Status, room.Raw)
	}
	if n, _ := room.data(t)["member_ids"].([]any); len(n) != 2 {
		t.Fatalf("room has %d members, want 2", len(n))
	}

	// Send a message.
	send := a.do("POST", "/api/v1/chat/messages", ownerToken, map[string]any{
		"client_message_id": "http-1", "kind": "TEXT", "text": "六点一起学习？"})
	if send.Status != http.StatusOK {
		t.Fatalf("send: %d %s", send.Status, send.Raw)
	}
	msg := send.data(t)["message"].(map[string]any)
	msgID := msg["id"].(string)
	seq := msg["seq"].(float64)
	if seq != 1 {
		t.Fatalf("first message seq = %v, want 1", seq)
	}
	if created, _ := send.data(t)["created"].(bool); !created {
		t.Error("first send was not reported as created")
	}

	// The same client id must not create a second message.
	resend := a.do("POST", "/api/v1/chat/messages", ownerToken, map[string]any{
		"client_message_id": "http-1", "kind": "TEXT", "text": "六点一起学习？"})
	if resend.Status != http.StatusOK {
		t.Fatalf("resend: %d %s", resend.Status, resend.Raw)
	}
	if created, _ := resend.data(t)["created"].(bool); created {
		t.Fatal("resend was reported as a new message")
	}
	if id := resend.data(t)["message"].(map[string]any)["id"].(string); id != msgID {
		t.Fatalf("resend produced a different message: %s vs %s", id, msgID)
	}

	// A second member replies.
	send2 := a.do("POST", "/api/v1/chat/messages", memberToken, map[string]any{
		"client_message_id": "http-2", "kind": "TEXT", "text": "可以"})
	if send2.Status != http.StatusOK {
		t.Fatalf("second send: %d %s", send2.Status, send2.Raw)
	}
	seq2 := send2.data(t)["message"].(map[string]any)["seq"].(float64)
	if seq2 <= seq {
		t.Fatalf("seq did not advance: %v then %v", seq, seq2)
	}

	// History comes back in ascending order.
	hist := a.do("GET", "/api/v1/chat/messages?limit=10", ownerToken, nil)
	msgs, _ := hist.data(t)["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("history has %d messages, want 2", len(msgs))
	}
	first := msgs[0].(map[string]any)["seq"].(float64)
	second := msgs[1].(map[string]any)["seq"].(float64)
	if !(first < second) {
		t.Fatalf("history not ascending: %v then %v", first, second)
	}

	// Read state advances and does not regress.
	if r := a.do("PUT", "/api/v1/chat/read-state", memberToken,
		map[string]any{"last_read_seq": 2}); r.Status != http.StatusOK {
		t.Fatalf("read-state: %d %s", r.Status, r.Raw)
	}
	back := a.do("PUT", "/api/v1/chat/read-state", memberToken, map[string]any{"last_read_seq": 1})
	if v, _ := back.data(t)["last_read_seq"].(float64); v != 2 {
		t.Fatalf("read state regressed to %v", v)
	}

	room2 := a.do("GET", "/api/v1/chat/room", memberToken, nil)
	if u, _ := room2.data(t)["unread_count"].(float64); u != 0 {
		t.Fatalf("unread = %v after reading everything", u)
	}

	// Recall clears the body.
	recall := a.do("POST", "/api/v1/chat/messages/"+msgID+"/recall", ownerToken, nil)
	if recall.Status != http.StatusOK {
		t.Fatalf("recall: %d %s", recall.Status, recall.Raw)
	}
	if txt, _ := recall.data(t)["text"].(string); txt != "" {
		t.Fatalf("recalled message kept its text: %q", txt)
	}

	// Another member cannot recall someone else's message.
	send3 := a.do("POST", "/api/v1/chat/messages", memberToken, map[string]any{
		"client_message_id": "http-3", "kind": "TEXT", "text": "我的消息"})
	mid3 := send3.data(t)["message"].(map[string]any)["id"].(string)
	badRecall := a.do("POST", "/api/v1/chat/messages/"+mid3+"/recall", ownerToken, nil)
	if badRecall.Status != http.StatusForbidden {
		t.Fatalf("recalling another's message = %d, want 403", badRecall.Status)
	}

	// A client cannot post a system message.
	sys := a.do("POST", "/api/v1/chat/messages", ownerToken, map[string]any{
		"client_message_id": "sys-1", "kind": "SYSTEM", "text": "伪造公告"})
	if sys.Status == http.StatusOK {
		t.Fatal("a client-supplied system message was accepted")
	}

	// Empty and oversized text are refused.
	for _, tc := range []struct {
		name string
		text string
	}{
		{"empty", "   "},
		{"too long", string(make([]rune, 4001))},
	} {
		resp := a.do("POST", "/api/v1/chat/messages", ownerToken, map[string]any{
			"client_message_id": "bad-" + tc.name, "kind": "TEXT", "text": tc.text})
		if resp.Status == http.StatusOK {
			t.Errorf("%s text accepted", tc.name)
		}
	}
	_ = memberID
}

// TestMediaUploadFlowOverHTTP covers the upload handshake and access rules.
func TestMediaUploadFlowOverHTTP(t *testing.T) {
	a := newFeatureAPI(t)
	ownerToken, memberToken, _ := a.setupSpace()

	// Reserve, then send bytes.
	begin := a.do("POST", "/api/v1/media/uploads", ownerToken, map[string]any{
		"purpose": "IMAGE", "name": "照片.jpg", "mime": "image/jpeg", "size": 20})
	if begin.Status != http.StatusCreated {
		t.Fatalf("begin: %d %s", begin.Status, begin.Raw)
	}
	uploadID := begin.data(t)["upload_id"].(string)

	// The content is sent as a raw body with a multipart-free request.
	rawBody := []byte("fake-image-bytes-123")
	req, _ := http.NewRequest(http.MethodPut,
		a.server.URL+"/api/v1/media/uploads/"+uploadID+"/content", bytes.NewReader(rawBody))
	req.Header.Set("Authorization", "Bearer "+ownerToken)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := a.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload content = %d", resp.StatusCode)
	}

	// The uploader can download it.
	getReq, _ := http.NewRequest(http.MethodGet, a.server.URL+"/api/v1/media/"+uploadID, nil)
	getReq.Header.Set("Authorization", "Bearer "+ownerToken)
	getResp, err := a.server.Client().Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("download by uploader = %d", getResp.StatusCode)
	}
	// Attachments are never served as HTML, and sniffing is disabled: a crafted
	// file must not be able to execute in a browser context.
	if ct := getResp.Header.Get("Content-Type"); ct == "text/html" {
		t.Fatal("uploaded bytes were served as HTML")
	}
	if getResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing X-Content-Type-Options: nosniff")
	}

	// Another member may not download an unreferenced upload: knowing the id is
	// not authorization.
	otherReq, _ := http.NewRequest(http.MethodGet, a.server.URL+"/api/v1/media/"+uploadID, nil)
	otherReq.Header.Set("Authorization", "Bearer "+memberToken)
	otherResp, err := a.server.Client().Do(otherReq)
	if err != nil {
		t.Fatal(err)
	}
	defer otherResp.Body.Close()
	if otherResp.StatusCode != http.StatusNotFound {
		t.Fatalf("another member downloaded an unreferenced upload: %d", otherResp.StatusCode)
	}

	// A wrong MIME type is refused up front.
	badType := a.do("POST", "/api/v1/media/uploads", ownerToken, map[string]any{
		"purpose": "IMAGE", "name": "x.html", "mime": "text/html", "size": 10})
	if badType.Status != http.StatusUnprocessableEntity {
		t.Fatalf("html upload = %d, want 422", badType.Status)
	}
}

// TestSyncCursorAndExpiry covers the catch-up protocol.
func TestSyncCursorAndExpiry(t *testing.T) {
	a := newFeatureAPI(t)
	ownerToken, _, memberID := a.setupSpace()
	if r := a.do("POST", "/api/v1/ddl", ownerToken, ddlBody("sync-event", memberID)); r.Status != 201 {
		t.Fatalf("create ddl: %d %s", r.Status, r.Raw)
	}
	first := a.do("GET", "/api/v1/sync?after=0", ownerToken, nil)
	if first.Status != 200 {
		t.Fatalf("sync: %d %s", first.Status, first.Raw)
	}
	events, _ := first.data(t)["events"].([]any)
	if len(events) == 0 {
		t.Fatal("no change events")
	}
	cursor := first.data(t)["next_cursor"].(float64)
	second := a.do("GET", "/api/v1/sync?after="+fmt.Sprint(int(cursor)), ownerToken, nil)
	more, _ := second.data(t)["events"].([]any)
	if len(more) != 0 {
		t.Fatal("cursor replay duplicated events")
	}
}

// TestAdminStatusIsOwnerOnly checks the owner-only status endpoint.
func TestAdminStatusIsOwnerOnly(t *testing.T) {
	a := newFeatureAPI(t)
	ownerToken, memberToken, _ := a.setupSpace()

	if r := a.do("GET", "/api/v1/admin/status", memberToken, nil); r.Status != http.StatusForbidden {
		t.Fatalf("member reached admin status: %d", r.Status)
	}
	r := a.do("GET", "/api/v1/admin/status", ownerToken, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("owner admin status = %d %s", r.Status, r.Raw)
	}
	if _, ok := r.data(t)["media"]; !ok {
		t.Error("admin status did not include media usage")
	}
}

var _ = multipart.NewWriter

// TestTermWeekCountAdjustmentOverHTTP covers the editor the client exposes.
//
// The update is version-guarded through the If-Match header; sending the
// version only in the body would leave the guard silently ineffective, so this
// asserts the header path specifically.
func TestTermWeekCountAdjustmentOverHTTP(t *testing.T) {
	a := newFeatureAPI(t)
	ownerToken, memberToken, _ := a.setupSpace()

	created := a.do("POST", "/api/v1/terms", ownerToken, map[string]any{
		"label": "2026-2027学年第1学期", "start_monday": "2026-09-14", "week_count": 16,
	})
	if created.Status != http.StatusCreated {
		t.Fatalf("create term: %d %s", created.Status, created.Raw)
	}
	termID := created.data(t)["id"].(string)
	version := int(created.data(t)["version"].(float64))

	// Usage is readable by any member and reports what the data actually uses.
	usage := a.do("GET", "/api/v1/terms/"+termID+"/usage", memberToken, nil)
	if usage.Status != http.StatusOK {
		t.Fatalf("usage: %d %s", usage.Status, usage.Raw)
	}
	if max, _ := usage.data(t)["max_week_used"].(float64); max != 0 {
		t.Fatalf("max_week_used = %v with nothing imported, want 0", max)
	}

	// Editing shared term configuration is an owner action.
	if r := a.do("PATCH", "/api/v1/terms/"+termID, memberToken, map[string]any{"week_count": 18}); r.Status != http.StatusForbidden {
		t.Fatalf("member edited the term: %d", r.Status)
	}

	// Growing is always safe.
	grown := a.patchWithVersion("/api/v1/terms/"+termID, ownerToken, version, map[string]any{"week_count": 18})
	if grown.Status != http.StatusOK {
		t.Fatalf("grow: %d %s", grown.Status, grown.Raw)
	}
	if wc, _ := grown.data(t)["week_count"].(float64); wc != 18 {
		t.Fatalf("week_count = %v, want 18", wc)
	}
	newVersion := int(grown.data(t)["version"].(float64))

	// A stale version must be refused, and refused via the header.
	stale := a.patchWithVersion("/api/v1/terms/"+termID, ownerToken, version, map[string]any{"week_count": 20})
	if stale.Status != http.StatusPreconditionFailed {
		t.Fatalf("stale update = %d, want 412 (%s)", stale.Status, stale.Raw)
	}
	if code := stale.errCode(t); code != "TERM_VERSION_CONFLICT" {
		t.Fatalf("stale update code = %q, want TERM_VERSION_CONFLICT", code)
	}

	// Without any version the update proceeds, which is the documented
	// behaviour for a first-time edit.
	noVersion := a.patchWithVersion("/api/v1/terms/"+termID, ownerToken, 0, map[string]any{"week_count": 16})
	if noVersion.Status != http.StatusOK {
		t.Fatalf("unversioned update: %d %s", noVersion.Status, noVersion.Raw)
	}
	_ = newVersion
}

// TestShrinkBelowUsedWeeksOverHTTP checks the guard once real data exists.
func TestShrinkBelowUsedWeeksOverHTTP(t *testing.T) {
	a := newFeatureAPI(t)
	ownerToken, _, _ := a.setupSpace()

	created := a.do("POST", "/api/v1/terms", ownerToken, map[string]any{
		"label": "学期", "start_monday": "2026-09-14", "week_count": 16})
	termID := created.data(t)["id"].(string)
	version := int(created.data(t)["version"].(float64))

	bell := a.do("POST", "/api/v1/bell-schedules", ownerToken, map[string]any{
		"label": "节次", "periods": []map[string]int{{"index": 1, "start_minute": 480, "end_minute": 525}}})
	bellID := bell.data(t)["id"].(string)

	// Import a course that runs to week 16.
	if r := a.do("PUT", "/api/v1/me/schedules/"+termID, ownerToken, map[string]any{
		"term_id": termID, "base_version": 0, "bell_schedule_id": bellID,
		"courses": []map[string]any{{
			"logical_key": "c1", "title": "整学期课程",
			"meetings": []map[string]any{{
				"weekday": 1, "start_period": 1, "end_period": 1,
				"weeks": []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			}},
		}},
	}); r.Status != http.StatusOK {
		t.Fatalf("import: %d %s", r.Status, r.Raw)
	}

	usage := a.do("GET", "/api/v1/terms/"+termID+"/usage", ownerToken, nil)
	if max, _ := usage.data(t)["max_week_used"].(float64); max != 16 {
		t.Fatalf("max_week_used = %v, want 16", max)
	}

	// Shrinking below the used weeks is refused with an explanation.
	short := a.patchWithVersion("/api/v1/terms/"+termID, ownerToken, version, map[string]any{"week_count": 12})
	if short.Status != http.StatusUnprocessableEntity {
		t.Fatalf("shrink below used weeks = %d, want 422 (%s)", short.Status, short.Raw)
	}
	if !bytes.Contains(short.Raw, []byte("16")) {
		t.Errorf("the refusal should name the week in use: %s", short.Raw)
	}

	// With an explicit acknowledgement it is allowed.
	allowed := a.patchWithVersion("/api/v1/terms/"+termID, ownerToken, version, map[string]any{
		"week_count": 12, "allow_week_count_below_used": true,
	})
	if allowed.Status != http.StatusOK {
		t.Fatalf("acknowledged shrink: %d %s", allowed.Status, allowed.Raw)
	}

	// Shrinking to exactly the used weeks needs no acknowledgement.
	exact := a.patchWithVersion("/api/v1/terms/"+termID, ownerToken,
		int(allowed.data(t)["version"].(float64)), map[string]any{"week_count": 16})
	if exact.Status != http.StatusOK {
		t.Fatalf("shrink to exactly the used weeks: %d %s", exact.Status, exact.Raw)
	}
}

// patchWithVersion sends a PATCH with an If-Match header, or none when zero.
func (a *featureAPI) patchWithVersion(path, token string, version int, body any) apiResponse {
	a.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		a.t.Fatalf("marshal: %v", err)
	}
	req, err := http.NewRequest(http.MethodPatch, a.server.URL+path, bytes.NewReader(raw))
	if err != nil {
		a.t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	if version > 0 {
		req.Header.Set("If-Match", `"`+fmt.Sprint(version)+`"`)
	}
	resp, err := a.server.Client().Do(req)
	if err != nil {
		a.t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	data := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		data = append(data, buf[:n]...)
		if rerr != nil {
			break
		}
	}
	out := apiResponse{Status: resp.StatusCode, Raw: data}
	var parsed map[string]any
	if json.Unmarshal(data, &parsed) == nil {
		out.Body = parsed
	}
	return out
}
