package schedule

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

// loadRealFixture reads the sanitized capture from the live Tongji page.
// Using the real fixture (rather than hand-written data) is what makes these
// tests meaningful: the week-set shapes and duplicate-slot records below were
// all observed on the actual page.
func loadRealFixture(t *testing.T) []Lesson {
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
	if len(doc.Lessons) == 0 {
		t.Fatal("fixture contained no lessons")
	}
	return doc.Lessons
}

func TestConvertRealFixture(t *testing.T) {
	draft, err := Convert(loadRealFixture(t))
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(draft.Courses) == 0 {
		t.Fatal("no courses produced")
	}
	if draft.AdapterVersion != AdapterVersion {
		t.Fatalf("adapter version not recorded: %q", draft.AdapterVersion)
	}

	// Every lesson must survive as a meeting. Losing one silently would hide
	// a course the user is actually enrolled in.
	var meetings int
	for _, c := range draft.Courses {
		if len(c.Meetings) == 0 {
			t.Fatalf("course %q has no meetings", c.Title)
		}
		meetings += len(c.Meetings)
	}
	if meetings != len(loadRealFixture(t)) {
		t.Fatalf("meeting count %d != lesson count %d", meetings, len(loadRealFixture(t)))
	}

	for _, c := range draft.Courses {
		if c.Title == "" || c.LogicalKey == "" {
			t.Fatalf("course missing identity: %+v", c)
		}
		if c.SectionCode == "" {
			t.Errorf("course %q lost its teaching-class code", c.Title)
		}
	}
}

// TestSameSlotDifferentWeeksAreKept is the core regression guard for the
// finding that drove this adapter's design: the live page publishes the same
// course in the same weekday/period twice with different week sets.
func TestSameSlotDifferentWeeksAreKept(t *testing.T) {
	draft, err := Convert(loadRealFixture(t))
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	// "复变函数与积分变换" appeared as 星期一 5-6节 [1-15] and 星期一 5-6节 [16].
	for _, c := range draft.Courses {
		var atSlot int
		weeksSeen := map[string]bool{}
		for _, m := range c.Meetings {
			if m.Weekday == 1 && m.StartPeriod == 5 && m.EndPeriod == 6 {
				atSlot++
				weeksSeen[m.WeeksRaw] = true
			}
		}
		if atSlot > 1 {
			if len(weeksSeen) != atSlot {
				t.Fatalf("course %q merged same-slot meetings with different weeks: %v", c.Title, weeksSeen)
			}
			return // found and verified the case
		}
	}
	t.Fatal("expected to find a course with two same-slot meetings of differing weeks")
}

func TestWeeksAreSortedAndDeduped(t *testing.T) {
	draft, err := Convert([]Lesson{{
		DayOfWeek: 1, TimeStart: 1, TimeEnd: 2,
		Weeks:      []int{5, 3, 3, 1, 0, -2},
		CourseName: "测试课程", NewCourseCode: "T1", NewClassCode: "T101",
		RoomName: "测试教室", CampusName: "测试校区",
	}})
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	got := draft.Courses[0].Meetings[0].Weeks
	want := []int{1, 3, 5}
	if len(got) != len(want) {
		t.Fatalf("weeks = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("weeks = %v, want %v", got, want)
		}
	}
}

func TestOddAndEvenWeekSetsPreserved(t *testing.T) {
	draft, err := Convert(loadRealFixture(t))
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	var foundOdd, foundEven bool
	for _, c := range draft.Courses {
		for _, m := range c.Meetings {
			if m.WeeksRaw == "[1, 3, 5, 7, 9, 11, 13, 15]" {
				foundOdd = true
				if len(m.Weeks) != 8 || m.Weeks[0] != 1 || m.Weeks[7] != 15 {
					t.Fatalf("odd-week set expanded wrongly: %v", m.Weeks)
				}
			}
			if m.WeeksRaw == "[2, 4, 6, 8, 10, 12, 14]" {
				foundEven = true
				if len(m.Weeks) != 7 {
					t.Fatalf("even-week set expanded wrongly: %v", m.Weeks)
				}
			}
		}
	}
	if !foundOdd || !foundEven {
		t.Fatalf("fixture should contain both odd and even week sets (odd=%v even=%v)", foundOdd, foundEven)
	}
}

func TestFingerprintRejectsForeignPage(t *testing.T) {
	cases := []struct {
		name string
		fp   PageFingerprint
		want error
	}{
		{"wrong host", PageFingerprint{URL: "https://evil.example.com/GraduateStudentTimeTable", LessonCount: 5}, ErrPageUnrecognised},
		{"wrong path", PageFingerprint{URL: "https://1.tongji.edu.cn/SomeOtherPage", LessonCount: 5}, ErrPageUnrecognised},
		{"no records", PageFingerprint{URL: "https://1.tongji.edu.cn/GraduateStudentTimeTable", LessonCount: 0}, ErrNoRecords},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckFingerprint(tc.fp)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}

	ok := PageFingerprint{URL: "https://1.tongji.edu.cn/GraduateStudentTimeTable", LessonCount: 20}
	if err := CheckFingerprint(ok); err != nil {
		t.Fatalf("valid page rejected: %v", err)
	}
}

// TestEmptyInputNeverYieldsEmptyDraft guards the rule that a failed parse must
// not look like a successful import of an empty timetable.
func TestEmptyInputNeverYieldsEmptyDraft(t *testing.T) {
	if _, err := Convert(nil); !errors.Is(err, ErrNoRecords) {
		t.Fatalf("got %v, want ErrNoRecords", err)
	}
}

func TestBadRecordsBecomeIssuesNotSilentDrops(t *testing.T) {
	draft, err := Convert([]Lesson{
		{DayOfWeek: 1, TimeStart: 1, TimeEnd: 2, Weeks: []int{1}, CourseName: "好课", NewCourseCode: "G1", NewClassCode: "G101"},
		{DayOfWeek: 9, TimeStart: 1, TimeEnd: 2, Weeks: []int{1}, CourseName: "坏星期", NewCourseCode: "B1", NewClassCode: "B101"},
		{DayOfWeek: 2, TimeStart: 5, TimeEnd: 3, Weeks: []int{1}, CourseName: "坏节次", NewCourseCode: "B2", NewClassCode: "B102"},
	})
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(draft.Courses) != 1 {
		t.Fatalf("expected 1 valid course, got %d", len(draft.Courses))
	}
	if len(draft.Issues) != 2 {
		t.Fatalf("expected 2 issues reported, got %d: %+v", len(draft.Issues), draft.Issues)
	}
}
