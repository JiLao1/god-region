package schedule

import (
	"testing"
	"time"
)

// defaultReq builds a request with the documented defaults applied, mirroring
// what the HTTP layer does when fields are omitted. Negative values are the
// "unset" marker, so a test that wants defaults must not leave zeros behind.
func defaultReq(memberIDs []string, date string) AvailabilityRequest {
	return AvailabilityRequest{
		MemberIDs:    memberIDs,
		Date:         date,
		WindowStart:  -1,
		WindowEnd:    -1,
		MinDuration:  -1,
		BeforeBuffer: -1,
		AfterBuffer:  -1,
	}
}

// testTerm mirrors the confirmed 2026-2027 term: week 1 begins Monday
// 2026-09-14.
func testTerm(t *testing.T) *Term {
	t.Helper()
	term := &Term{
		ID: "term1", Label: "2026-2027学年第1学期",
		StartMonday: "2026-09-14", WeekCount: 16, Timezone: "Asia/Shanghai",
	}
	if err := term.Validate(); err != nil {
		t.Fatalf("term invalid: %v", err)
	}
	return term
}

func TestTermWeekMath(t *testing.T) {
	term := testTerm(t)

	cases := []struct {
		date string
		week int
		ok   bool
	}{
		{"2026-09-14", 1, true},  // Monday of week 1
		{"2026-09-20", 1, true},  // Sunday of week 1
		{"2026-09-21", 2, true},  // Monday of week 2
		{"2026-09-13", 0, false}, // day before the term
		{"2026-09-16", 1, true},  // Wednesday of week 1
	}
	for _, tc := range cases {
		d, err := time.Parse(DateLayout, tc.date)
		if err != nil {
			t.Fatal(err)
		}
		week, ok := term.WeekOf(d)
		if ok != tc.ok {
			t.Errorf("%s: ok=%v want %v", tc.date, ok, tc.ok)
			continue
		}
		if ok && week != tc.week {
			t.Errorf("%s: week=%d want %d", tc.date, week, tc.week)
		}
	}

	// The last valid day is the Sunday that closes the final week.
	last, err := term.WeekStart(16)
	if err != nil {
		t.Fatalf("week 16 start: %v", err)
	}
	if _, ok := term.WeekOf(last.AddDate(0, 0, 6)); !ok {
		t.Error("last day of week 16 reported outside the term")
	}
	if _, ok := term.WeekOf(last.AddDate(0, 0, 7)); ok {
		t.Error("day after the term reported as inside it")
	}
	// Out-of-range weeks are refused rather than silently clamped.
	if _, err := term.WeekStart(17); err == nil {
		t.Error("week 17 accepted for a 16-week term")
	}
}

func TestTermRequiresMondayStart(t *testing.T) {
	term := &Term{Label: "错误学期", StartMonday: "2026-09-15", WeekCount: 16}
	// 2026-09-15 is a Tuesday; anchoring weeks on it would shift every
	// subsequent week boundary.
	if err := term.Validate(); err == nil {
		t.Fatal("term starting on a non-Monday was accepted")
	}
}

func TestBellScheduleValidation(t *testing.T) {
	good := []Period{
		{Index: 1, StartMinute: 480, EndMinute: 525}, // 08:00-08:45
		{Index: 2, StartMinute: 530, EndMinute: 575}, // 08:50-09:35
	}
	if err := ValidatePeriods(good); err != nil {
		t.Fatalf("valid bell schedule rejected: %v", err)
	}

	bad := []struct {
		name    string
		periods []Period
	}{
		{"empty", nil},
		{"duplicate index", []Period{{Index: 1, StartMinute: 480, EndMinute: 525}, {Index: 1, StartMinute: 530, EndMinute: 575}}},
		{"reversed", []Period{{Index: 1, StartMinute: 575, EndMinute: 480}}},
		{"zero length", []Period{{Index: 1, StartMinute: 480, EndMinute: 480}}},
		{"beyond day", []Period{{Index: 1, StartMinute: 480, EndMinute: 1500}}},
		{"negative index", []Period{{Index: 0, StartMinute: 480, EndMinute: 525}}},
	}
	for _, tc := range bad {
		if err := ValidatePeriods(tc.periods); err == nil {
			t.Errorf("%s: invalid bell schedule accepted", tc.name)
		}
	}
}

func TestIntervalOverlapIsHalfOpen(t *testing.T) {
	a := Interval{Start: 480, End: 525}
	// Back-to-back must not count as overlapping: classes end at 08:45 and the
	// next begins at 08:50 in the real schedule, and even a shared boundary is
	// a legitimate transition, not a conflict.
	if a.Overlaps(Interval{Start: 525, End: 575}) {
		t.Error("touching intervals reported as overlapping")
	}
	if !a.Overlaps(Interval{Start: 524, End: 575}) {
		t.Error("one-minute overlap not detected")
	}
	if a.Overlaps(Interval{Start: 600, End: 660}) {
		t.Error("disjoint intervals reported as overlapping")
	}
}

func TestComplementAndMerge(t *testing.T) {
	window := Interval{Start: 480, End: 1320} // 08:00-22:00

	merged := MergeIntervals([]Interval{
		{Start: 600, End: 700},
		{Start: 650, End: 720}, // overlaps the previous one
		{Start: 720, End: 800}, // touches it
	})
	if len(merged) != 1 || merged[0].Start != 600 || merged[0].End != 800 {
		t.Fatalf("merge failed: %+v", merged)
	}

	gaps := Complement(window, []Interval{{Start: 600, End: 700}, {Start: 800, End: 900}})
	want := []Interval{{Start: 480, End: 600}, {Start: 700, End: 800}, {Start: 900, End: 1320}}
	if len(gaps) != len(want) {
		t.Fatalf("gaps = %+v, want %+v", gaps, want)
	}
	for i := range want {
		if gaps[i] != want[i] {
			t.Fatalf("gap %d = %+v, want %+v", i, gaps[i], want[i])
		}
	}

	// Busy time covering the whole window leaves nothing free.
	if g := Complement(window, []Interval{{Start: 0, End: 1440}}); len(g) != 0 {
		t.Fatalf("expected no gaps, got %+v", g)
	}
}

// scheduleWith builds a StoredSchedule for one member.
func scheduleWith(ownerID string, meetings ...StoredMeeting) *StoredSchedule {
	return &StoredSchedule{
		Meta: ScheduleMeta{
			ID: "sched-" + ownerID, OwnerID: ownerID, Version: 1,
			Completeness: CompletenessComplete,
		},
		Courses: []StoredCourse{{
			ID: "course-" + ownerID, Title: "课程", Meetings: meetings,
		}},
	}
}

func TestAvailabilityExcludesClassesAndRespectsBuffers(t *testing.T) {
	term := testTerm(t)
	// Monday 2026-09-14 is week 1.
	const date = "2026-09-14"

	// A 10:00-11:35 class (periods 3-4) for both members.
	meetings := []StoredMeeting{{
		Weekday: 1, StartPeriod: 3, EndPeriod: 4,
		StartMinute: 600, EndMinute: 695, Weeks: []int{1, 2, 3, 4, 5, 6, 7, 8},
	}}

	res := ComputeAvailability(
		defaultReq([]string{"a", "b"}, date),
		[]MemberScheduleInput{
			{MemberID: "a", Schedule: scheduleWith("a", meetings...), Term: term, TermCovers: true},
			{MemberID: "b", Schedule: scheduleWith("b", meetings...), Term: term, TermCovers: true},
		})

	if !res.Complete {
		t.Fatalf("expected a complete result, got %+v", res.Missing)
	}
	if len(res.Confirmed) != 2 {
		t.Fatalf("expected 2 free slots around the class, got %+v", res.Confirmed)
	}
	// 08:00-09:45 and 11:50-22:00, once the 15-minute buffers are applied.
	if res.Confirmed[0].Start != 480 || res.Confirmed[0].End != 585 {
		t.Errorf("morning slot = %+v, want 480-585", res.Confirmed[0])
	}
	if res.Confirmed[1].Start != 710 || res.Confirmed[1].End != 1320 {
		t.Errorf("afternoon slot = %+v, want 710-1320", res.Confirmed[1])
	}
}

// TestAvailabilityNeverTreatsUnknownAsFree is the rule the contract states
// most emphatically: a member with no timetable must not look like someone
// with nothing to do.
func TestAvailabilityNeverTreatsUnknownAsFree(t *testing.T) {
	term := testTerm(t)
	const date = "2026-09-14"

	res := ComputeAvailability(
		defaultReq([]string{"a", "b", "c"}, date),
		[]MemberScheduleInput{
			{MemberID: "a", Schedule: scheduleWith("a"), Term: term, TermCovers: true},
			{MemberID: "b", Schedule: nil, Term: term, TermCovers: true}, // never imported
			{MemberID: "c", Schedule: scheduleWith("c"), Term: term, TermCovers: true},
		})

	if res.Complete {
		t.Fatal("result claimed to be complete while a member has no timetable")
	}
	if len(res.Confirmed) != 0 {
		t.Fatalf("confirmed slots reported despite missing data: %+v", res.Confirmed)
	}
	if len(res.Missing) != 1 || res.Missing[0].UserID != "b" || res.Missing[0].Reason != "NO_SCHEDULE" {
		t.Fatalf("missing member not reported correctly: %+v", res.Missing)
	}
	// The gaps that hold for the two known members are still offered, but
	// explicitly as partial.
	if len(res.Partial) == 0 {
		t.Fatal("no partial slots reported")
	}
	for _, s := range res.Partial {
		if len(s.KnownMemberIDs) != 2 {
			t.Fatalf("partial slot claims to cover %d members: %+v", len(s.KnownMemberIDs), s)
		}
	}
}

func TestAvailabilityForDateOutsideTerm(t *testing.T) {
	term := testTerm(t)
	// A date before the term begins must be reported as uncovered rather than
	// silently treated as a free day.
	res := ComputeAvailability(
		defaultReq([]string{"a", "b"}, "2026-08-01"),
		[]MemberScheduleInput{
			{MemberID: "a", Schedule: scheduleWith("a"), Term: term, TermCovers: false},
			{MemberID: "b", Schedule: scheduleWith("b"), Term: term, TermCovers: false},
		})
	if res.Complete {
		t.Fatal("date outside the term reported as complete")
	}
	if len(res.Confirmed) != 0 {
		t.Fatalf("confirmed slots produced outside the term: %+v", res.Confirmed)
	}
	for _, m := range res.Missing {
		if m.Reason != "TERM_NOT_COVERED" {
			t.Errorf("expected TERM_NOT_COVERED, got %q", m.Reason)
		}
	}
}

func TestAvailabilityHonoursPerMeetingWeeks(t *testing.T) {
	term := testTerm(t)
	// A class that meets only on odd weeks: week 1 has it, week 2 does not.
	meetings := []StoredMeeting{{
		Weekday: 1, StartPeriod: 5, EndPeriod: 6,
		StartMinute: 810, EndMinute: 905, Weeks: []int{1, 3, 5, 7},
	}}
	member := MemberScheduleInput{
		MemberID: "a", Schedule: scheduleWith("a", meetings...), Term: term, TermCovers: true,
	}

	// Week 1: Monday 2026-09-14 — the class occupies 13:30-15:05.
	res1 := ComputeAvailability(
		defaultReq([]string{"a", "b"}, "2026-09-14"),
		[]MemberScheduleInput{member, {MemberID: "b", Schedule: scheduleWith("b"), Term: term, TermCovers: true}})
	for _, s := range res1.Confirmed {
		if s.Start < 905 && s.End > 810 {
			t.Fatalf("week 1 slot overlaps the odd-week class: %+v", s)
		}
	}

	// Week 2: Monday 2026-09-21 — the class does not meet, so the window is
	// free end to end.
	res2 := ComputeAvailability(
		defaultReq([]string{"a", "b"}, "2026-09-21"),
		[]MemberScheduleInput{member, {MemberID: "b", Schedule: scheduleWith("b"), Term: term, TermCovers: true}})
	if len(res2.Confirmed) != 1 {
		t.Fatalf("expected one continuous slot in week 2, got %+v", res2.Confirmed)
	}
	if res2.Confirmed[0].Start != 480 || res2.Confirmed[0].End != 1320 {
		t.Fatalf("week 2 slot = %+v, want the full window", res2.Confirmed[0])
	}
}

func TestAvailabilityMinDurationFilter(t *testing.T) {
	term := testTerm(t)
	// Two short classes leave only short gaps between them.
	meetings := []StoredMeeting{
		{Weekday: 1, StartPeriod: 1, EndPeriod: 1, StartMinute: 480, EndMinute: 525, Weeks: []int{1}},
		{Weekday: 1, StartPeriod: 2, EndPeriod: 2, StartMinute: 560, EndMinute: 605, Weeks: []int{1}},
	}
	inputs := []MemberScheduleInput{
		{MemberID: "a", Schedule: scheduleWith("a", meetings...), Term: term, TermCovers: true},
		{MemberID: "b", Schedule: scheduleWith("b", meetings...), Term: term, TermCovers: true},
	}

	// With no buffers the gap between the classes is 35 minutes.
	res := ComputeAvailability(
		AvailabilityRequest{MemberIDs: []string{"a", "b"}, Date: "2026-09-14",
			WindowStart: -1, WindowEnd: -1, BeforeBuffer: 0, AfterBuffer: 0, MinDuration: 30},
		inputs)
	var found bool
	for _, s := range res.Confirmed {
		if s.Start == 525 && s.End == 560 {
			found = true
		}
	}
	if !found {
		t.Fatalf("35-minute gap missing with a 30-minute minimum: %+v", res.Confirmed)
	}

	// Raising the minimum above the gap size must drop it.
	res2 := ComputeAvailability(
		AvailabilityRequest{MemberIDs: []string{"a", "b"}, Date: "2026-09-14",
			WindowStart: -1, WindowEnd: -1, BeforeBuffer: 0, AfterBuffer: 0, MinDuration: 40},
		inputs)
	for _, s := range res2.Confirmed {
		if s.Start == 525 && s.End == 560 {
			t.Fatal("gap shorter than the minimum was returned")
		}
	}
}

func TestAvailabilityIncludesPersonalBusyBlocks(t *testing.T) {
	term := testTerm(t)
	// An evening commitment outside the timetable must still block that time.
	res := ComputeAvailability(
		defaultReq([]string{"a", "b"}, "2026-09-14"),
		[]MemberScheduleInput{
			{MemberID: "a", Schedule: scheduleWith("a"), Term: term, TermCovers: true,
				BusyBlocks: []BusyBlock{{ID: "b1", StartMinute: 1080, EndMinute: 1140, Visibility: VisibilityBusyOnly}}},
			{MemberID: "b", Schedule: scheduleWith("b"), Term: term, TermCovers: true},
		})
	for _, s := range res.Confirmed {
		if s.Start < 1140 && s.End > 1080 {
			t.Fatalf("slot overlaps a personal busy block: %+v", s)
		}
	}
}

func TestAvailabilityWeekdayMapping(t *testing.T) {
	term := testTerm(t)
	// Saturday of week 1 is 2026-09-19; a Saturday-only class must block it.
	meetings := []StoredMeeting{{
		Weekday: 6, StartPeriod: 1, EndPeriod: 2,
		StartMinute: 480, EndMinute: 575, Weeks: []int{1},
	}}
	res := ComputeAvailability(
		defaultReq([]string{"a", "b"}, "2026-09-19"),
		[]MemberScheduleInput{
			{MemberID: "a", Schedule: scheduleWith("a", meetings...), Term: term, TermCovers: true},
			{MemberID: "b", Schedule: scheduleWith("b", meetings...), Term: term, TermCovers: true},
		})
	for _, s := range res.Confirmed {
		if s.Start < 575 && s.End > 480 {
			t.Fatalf("Saturday class not applied on the correct weekday: %+v", s)
		}
	}
	// The same class must not affect the Sunday.
	res2 := ComputeAvailability(
		defaultReq([]string{"a", "b"}, "2026-09-20"),
		[]MemberScheduleInput{
			{MemberID: "a", Schedule: scheduleWith("a", meetings...), Term: term, TermCovers: true},
			{MemberID: "b", Schedule: scheduleWith("b", meetings...), Term: term, TermCovers: true},
		})
	if len(res2.Confirmed) != 1 || res2.Confirmed[0].End-res2.Confirmed[0].Start != 840 {
		t.Fatalf("Sunday should be entirely free: %+v", res2.Confirmed)
	}
}
