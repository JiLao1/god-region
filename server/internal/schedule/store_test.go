package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/godregion/server/internal/platform"
)

// newTestStore builds a store on a fresh database with one space and two users,
// so schedules can be written and compared across members.
func newTestStore(t *testing.T) (*Store, string, string, string) {
	t.Helper()
	ctx := context.Background()
	db, err := platform.Open(ctx, filepath.Join(t.TempDir(), "sched.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := platform.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const spaceID = "space-1"
	if _, err := db.ExecContext(ctx,
		`INSERT INTO spaces (id, name) VALUES (?, ?)`, spaceID, "据点"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct{ id, name string }{{"user-a", "A"}, {"user-b", "B"}} {
		if _, err := db.ExecContext(ctx, `
INSERT INTO users (id, space_id, username_normalized, display_name, password_hash, role, status)
VALUES (?,?,?,?,'x','MEMBER','ACTIVE')`, u.id, spaceID, u.name, u.name); err != nil {
			t.Fatal(err)
		}
	}
	return NewStore(db), spaceID, "user-a", "user-b"
}

// confirmedTerm is the real 2026-2027 term as recorded in the research notes.
func confirmedTerm() *Term {
	return &Term{
		Label: "2026-2027学年第1学期", StartMonday: "2026-09-14",
		WeekCount: 16, Timezone: "Asia/Shanghai",
	}
}

// confirmedPeriods is the 11-period day read from the user's timetable screenshot.
func confirmedPeriods() []Period {
	return []Period{
		{Index: 1, StartMinute: 480, EndMinute: 525},  // 08:00-08:45
		{Index: 2, StartMinute: 530, EndMinute: 575},  // 08:50-09:35
		{Index: 3, StartMinute: 600, EndMinute: 645},  // 10:00-10:45
		{Index: 4, StartMinute: 650, EndMinute: 695},  // 10:50-11:35
		{Index: 5, StartMinute: 810, EndMinute: 855},  // 13:30-14:15
		{Index: 6, StartMinute: 860, EndMinute: 905},  // 14:20-15:05
		{Index: 7, StartMinute: 930, EndMinute: 975},  // 15:30-16:15
		{Index: 8, StartMinute: 980, EndMinute: 1025}, // 16:20-17:05
		{Index: 9, StartMinute: 1110, EndMinute: 1155}, // 18:30-19:15
		{Index: 10, StartMinute: 1160, EndMinute: 1205}, // 19:20-20:05
		{Index: 11, StartMinute: 1210, EndMinute: 1255}, // 20:10-20:55
	}
}

// realDraft converts the captured fixture through the adapter, so the stored
// data traces back to the actual page rather than hand-written input.
func realDraft(t *testing.T) *ImportDraft {
	t.Helper()
	raw, err := os.ReadFile("testdata/tongji-timetable.sample.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var doc struct {
		Lessons []Lesson `json:"lessons"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	draft, err := Convert(doc.Lessons)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	return draft
}

func seedTermAndBell(t *testing.T, st *Store, spaceID string) (termID, bellID string) {
	t.Helper()
	ctx := context.Background()
	term, err := st.CreateTerm(ctx, spaceID, confirmedTerm())
	if err != nil {
		t.Fatalf("create term: %v", err)
	}
	bellID, err = st.CreateBellSchedule(ctx, spaceID, "嘉定校区节次", "嘉定校区", confirmedPeriods())
	if err != nil {
		t.Fatalf("create bell: %v", err)
	}
	return term.ID, bellID
}

// TestImportRoundTripStoresEveryMeeting is the core storage guarantee: the
// captured timetable must survive a write/read cycle with no course or meeting
// lost, and with each meeting's own week set intact.
func TestImportRoundTripStoresEveryMeeting(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()
	draft := realDraft(t)

	meta, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, 0, CompletenessComplete)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if meta.CourseCount != len(draft.Courses) {
		t.Fatalf("stored %d courses, expected %d", meta.CourseCount, len(draft.Courses))
	}
	if meta.Version != 1 {
		t.Fatalf("first version = %d, want 1", meta.Version)
	}

	loaded, err := st.LoadSchedule(ctx, spaceID, owner, termID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	wantMeetings := 0
	for _, c := range draft.Courses {
		wantMeetings += len(c.Meetings)
	}
	gotMeetings := 0
	for _, c := range loaded.Courses {
		gotMeetings += len(c.Meetings)
		for _, m := range c.Meetings {
			if len(m.Weeks) == 0 {
				t.Errorf("course %q lost its week set", c.Title)
			}
			if m.StartMinute == 0 && m.EndMinute == 0 {
				t.Errorf("course %q meeting has unresolved minutes", c.Title)
			}
		}
	}
	if gotMeetings != wantMeetings {
		t.Fatalf("stored %d meetings, expected %d", gotMeetings, wantMeetings)
	}

	// Verify the odd-week distinction survived: a course must still be able to
	// hold two meetings in the same slot with different weeks.
	var dupSlotFound bool
	for _, c := range loaded.Courses {
		type slot struct{ wd, sp, ep int }
		seen := map[slot][]int{}
		for _, m := range c.Meetings {
			s := slot{m.Weekday, m.StartPeriod, m.EndPeriod}
			seen[s] = append(seen[s], len(m.Weeks))
		}
		for _, lens := range seen {
			if len(lens) > 1 {
				dupSlotFound = true
			}
		}
	}
	if !dupSlotFound {
		t.Fatal("no course retained two same-slot meetings with different weeks")
	}
}

func TestImportResolvesPeriodsToMinutes(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	// Period 1 is 08:00-08:45 in the confirmed template.
	draft := &ImportDraft{
		AdapterVersion: "test",
		SourceKind:     "MANUAL",
		Courses: []Course{{
			LogicalKey: "k1", Title: "早课",
			Meetings: []Meeting{{Weekday: 1, StartPeriod: 1, EndPeriod: 1, Weeks: []int{1}}},
		}},
	}
	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, 0, CompletenessComplete); err != nil {
		t.Fatalf("replace: %v", err)
	}
	loaded, err := st.LoadSchedule(ctx, spaceID, owner, termID)
	if err != nil {
		t.Fatal(err)
	}
	m := loaded.Courses[0].Meetings[0]
	if m.StartMinute != 480 || m.EndMinute != 525 {
		t.Fatalf("period 1 resolved to %d-%d, want 480-525", m.StartMinute, m.EndMinute)
	}
}

func TestImportRejectsUnknownPeriod(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	// Period 99 does not exist in the template; storing it would produce
	// courses with meaningless times.
	draft := &ImportDraft{
		SourceKind: "MANUAL",
		Courses: []Course{{
			LogicalKey: "k1", Title: "越界课程",
			Meetings: []Meeting{{Weekday: 1, StartPeriod: 99, EndPeriod: 99, Weeks: []int{1}}},
		}},
	}
	_, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, 0, CompletenessComplete)
	if !errors.Is(err, ErrBellScheduleBad) {
		t.Fatalf("unknown period accepted: %v", err)
	}
}

func TestImportRejectsWeekBeyondTerm(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	draft := &ImportDraft{
		SourceKind: "MANUAL",
		Courses: []Course{{
			LogicalKey: "k1", Title: "超周次课程",
			Meetings: []Meeting{{Weekday: 1, StartPeriod: 1, EndPeriod: 1, Weeks: []int{20}}},
		}},
	}
	_, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, 0, CompletenessComplete)
	if !errors.Is(err, ErrInvalidTerm) {
		t.Fatalf("out-of-range week accepted: %v", err)
	}
}

// TestVersionConflictPreventsSilentOverwrite covers the contract's rule that a
// stale save must fail loudly rather than discard another device's changes.
func TestVersionConflictPreventsSilentOverwrite(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()
	draft := realDraft(t)

	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, 0, CompletenessComplete); err != nil {
		t.Fatalf("first import: %v", err)
	}

	// A client that still believes the version is 0 must be refused.
	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, 0, CompletenessComplete); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale import accepted: %v", err)
	}
	// A client holding the current version succeeds and the version advances.
	meta, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, 1, CompletenessComplete)
	if err != nil {
		t.Fatalf("current-version import: %v", err)
	}
	if meta.Version != 2 {
		t.Fatalf("version = %d, want 2", meta.Version)
	}
}

// TestReplacementIsAtomicOnFailure guards against a partially applied import
// leaving a timetable that looks complete but is missing courses.
func TestReplacementIsAtomicOnFailure(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	good := realDraft(t)
	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, good, 0, CompletenessComplete); err != nil {
		t.Fatalf("initial import: %v", err)
	}
	before, err := st.LoadSchedule(ctx, spaceID, owner, termID)
	if err != nil {
		t.Fatal(err)
	}

	// A draft whose second course is invalid must not destroy the first draft.
	bad := &ImportDraft{
		SourceKind: "MANUAL",
		Courses: []Course{
			{LogicalKey: "ok", Title: "正常课程",
				Meetings: []Meeting{{Weekday: 1, StartPeriod: 1, EndPeriod: 1, Weeks: []int{1}}}},
			{LogicalKey: "bad", Title: "越界课程",
				Meetings: []Meeting{{Weekday: 2, StartPeriod: 99, EndPeriod: 99, Weeks: []int{1}}}},
		},
	}
	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, bad, 1, CompletenessComplete); err == nil {
		t.Fatal("invalid draft accepted")
	}

	after, err := st.LoadSchedule(ctx, spaceID, owner, termID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Courses) != len(before.Courses) {
		t.Fatalf("failed import changed the stored timetable: %d courses before, %d after",
			len(before.Courses), len(after.Courses))
	}
}

func TestRevisionHistoryKeepsThreeVersions(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		draft := &ImportDraft{
			SourceKind: "MANUAL",
			Courses: []Course{{
				LogicalKey: "k", Title: "课程",
				Meetings: []Meeting{{Weekday: 1, StartPeriod: 1, EndPeriod: 1, Weeks: []int{1}}},
			}},
		}
		if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, draft, i, CompletenessComplete); err != nil {
			t.Fatalf("import %d: %v", i, err)
		}
	}

	var count int
	if err := st.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM schedule_revisions r
JOIN schedules s ON s.id = r.schedule_id
WHERE s.owner_id = ?`, owner).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("kept %d revisions, expected 3", count)
	}
}

func TestListTermSchedulesIncludesMembersWithoutTimetables(t *testing.T) {
	st, spaceID, owner, other := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, realDraft(t), 0, CompletenessComplete); err != nil {
		t.Fatal(err)
	}

	metas, err := st.ListTermSchedules(ctx, spaceID, termID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(metas) != 2 {
		t.Fatalf("expected both members, got %d", len(metas))
	}
	byOwner := map[string]ScheduleMeta{}
	for _, m := range metas {
		byOwner[m.OwnerID] = m
	}
	// The member who has not imported anything must still be listed, so the UI
	// can show them as unknown rather than silently omitting them.
	if got := byOwner[other]; got.ID != "" || got.Version != 0 {
		t.Fatalf("member without a timetable was not reported as empty: %+v", got)
	}
	if got := byOwner[owner]; got.ID == "" || got.Version != 1 {
		t.Fatalf("member with a timetable reported incorrectly: %+v", got)
	}
}

func TestBusyBlocksRespectRange(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	ctx := context.Background()

	for _, b := range []struct {
		date       string
		start, end int
	}{
		{"2026-09-14", 1080, 1140},
		{"2026-09-15", 600, 660},
		{"2026-09-20", 480, 540},
	} {
		if _, err := st.db.ExecContext(ctx, `
INSERT INTO busy_blocks (id, space_id, owner_id, local_date, start_minute, end_minute, visibility, title)
VALUES (?,?,?,?,?,?,'BUSY_ONLY','')`,
			"block-"+b.date, spaceID, owner, b.date, b.start, b.end); err != nil {
			t.Fatal(err)
		}
	}

	blocks, err := st.ListBusyBlocks(ctx, spaceID, owner, "2026-09-14", "2026-09-15")
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 2 {
		t.Fatalf("range query returned %d blocks, expected 2", len(blocks))
	}
}
