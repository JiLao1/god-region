// Package schedule holds the standard course model and the adapters that
// convert external timetable sources into it.
//
// The Tongji adapter reads the structured course data that the teaching
// system's own Vue instance holds after login. Extracting that data is
// preferable to scraping the rendered grid: the grid merges cells with
// rowSpan and can hold several records per position, while the underlying
// records are already normalised and, importantly, carry a real teaching-class
// identifier that course-code parsing alone cannot recover.
package schedule

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// AdapterVersion identifies the page structure this adapter was verified
// against. Import runs record it so a later site redesign is easy to trace.
const AdapterVersion = "tongji-webview/0.1.0"

// ErrPageUnrecognised is returned when the page does not look like the
// verified timetable page. Callers must treat this as a hard failure and
// never fall back to saving an empty schedule over the user's existing one.
var ErrPageUnrecognised = errors.New("课表页面结构不符合已验证的版本，已拒绝解析")

// ErrNoRecords means the page was recognised but contained no course records.
var ErrNoRecords = errors.New("未从页面中读取到任何课程记录")

// ValidationIssue describes one problem found while normalising a course.
// Issues are reported per course so the import wizard can point the user at
// the exact row instead of failing the whole import.
type ValidationIssue struct {
	CourseIndex int
	CourseTitle string
	Field       string
	Message     string
}

// Lesson mirrors one timetable record as published by the teaching system.
// Field names follow the upstream payload so the JSON can be decoded directly.
type Lesson struct {
	DayOfWeek        int    `json:"dayOfWeek"`
	TimeStart        int    `json:"timeStart"`
	TimeEnd          int    `json:"timeEnd"`
	Weeks            []int  `json:"weeks"`
	WeekNum          string `json:"weekNum"`
	Weekstr          string `json:"weekstr"`
	CourseName       string `json:"courseName"`
	CourseCode       string `json:"courseCode"`
	NewCourseCode    string `json:"newCourseCode"`
	ClassCode        string `json:"classCode"`
	NewClassCode     string `json:"newClassCode"`
	ClassName        string `json:"className"`
	TeachingClassID  int64  `json:"teachingClassId"`
	TeacherName      string `json:"teacherName"`
	RoomID           string `json:"roomId"`
	RoomName         string `json:"roomIdI18n"`
	Campus           string `json:"campus"`
	CampusName       string `json:"campusI18n"`
	// Present in the payload but deliberately unused:
	// popover, newPopover, timeAndRoom, timeTab, value, rowend, remove, redcolor.
	// They are display strings derived from the fields above; keeping them
	// would duplicate state that can drift out of sync.
}

// PageFingerprint carries the facts used to decide whether a page is the
// verified timetable page rather than something else entirely.
type PageFingerprint struct {
	URL          string `json:"url"`
	Title        string `json:"title"`
	LessonCount  int    `json:"lessonCount"`
	HasTableData bool   `json:"hasTableData"`
}

// verifiedHost is the only host the adapter accepts.
const verifiedHost = "1.tongji.edu.cn"

// verifiedPath is the entry point confirmed during P0.
const verifiedPath = "/GraduateStudentTimeTable"

// CheckFingerprint refuses any page that is not the verified timetable page.
func CheckFingerprint(fp PageFingerprint) error {
	if !strings.Contains(fp.URL, verifiedHost) {
		return fmt.Errorf("%w: 域名不匹配 (%s)", ErrPageUnrecognised, fp.URL)
	}
	if !strings.Contains(fp.URL, verifiedPath) {
		return fmt.Errorf("%w: 路径不匹配", ErrPageUnrecognised)
	}
	if fp.LessonCount <= 0 {
		return ErrNoRecords
	}
	return nil
}

// Meeting is one scheduled slot of a course with its own week set.
//
// A course legitimately has several meetings with *different* week sets: a
// lecture can run every week while its lab runs on odd weeks only. Merging
// the week sets would lose that distinction and produce wrong free-time
// results, so each meeting keeps its own.
type Meeting struct {
	SourceMeetingKey string `json:"source_meeting_key"`
	Weekday          int    `json:"weekday"`
	StartPeriod      int    `json:"start_period"`
	EndPeriod        int    `json:"end_period"`
	Weeks            []int  `json:"weeks"`
	WeeksRaw         string `json:"weeks_raw"`
	Location         string `json:"location"`
}

// Course is the standard model for one teaching class.
type Course struct {
	LogicalKey     string    `json:"logical_key"`
	CourseCode     string    `json:"course_code"`
	SectionCode    string    `json:"section_code"`
	Title          string    `json:"title"`
	Teacher        string    `json:"teacher"`
	Campus         string    `json:"campus"`
	Meetings       []Meeting `json:"meetings"`
	SourceCourseID int64     `json:"source_course_id"`
}

// ImportDraft is the normalised result handed to the import wizard.
type ImportDraft struct {
	AdapterVersion string            `json:"adapter_version"`
	SourceKind     string            `json:"source_kind"`
	Courses        []Course          `json:"courses"`
	Issues         []ValidationIssue `json:"issues"`
}

// Convert turns raw lesson records into the standard model.
//
// Every record becomes its own meeting. Records are never merged by
// (course, weekday, period) because the same course can publish two records
// for the same slot with different week sets — confirmed on the real page,
// where a course had separate [1-15] and [16] records for one weekday.
func Convert(lessons []Lesson) (*ImportDraft, error) {
	if len(lessons) == 0 {
		return nil, ErrNoRecords
	}

	type courseAcc struct {
		course   Course
		meetings []Meeting
	}
	order := make([]string, 0, len(lessons))
	byKey := make(map[string]*courseAcc, len(lessons))
	var issues []ValidationIssue

	for i, l := range lessons {
		title := strings.TrimSpace(l.CourseName)
		if title == "" {
			issues = append(issues, ValidationIssue{
				CourseIndex: i, Field: "courseName",
				Message: "课程名为空，已跳过该记录",
			})
			continue
		}

		if l.DayOfWeek < 1 || l.DayOfWeek > 7 {
			issues = append(issues, ValidationIssue{
				CourseIndex: i, CourseTitle: title, Field: "dayOfWeek",
				Message: fmt.Sprintf("星期取值非法：%d", l.DayOfWeek),
			})
			continue
		}
		if l.TimeStart <= 0 || l.TimeEnd <= 0 || l.TimeEnd < l.TimeStart {
			issues = append(issues, ValidationIssue{
				CourseIndex: i, CourseTitle: title, Field: "period",
				Message: fmt.Sprintf("节次范围非法：%d-%d", l.TimeStart, l.TimeEnd),
			})
			continue
		}

		weeks := normaliseWeeks(l.Weeks)
		if len(weeks) == 0 {
			issues = append(issues, ValidationIssue{
				CourseIndex: i, CourseTitle: title, Field: "weeks",
				Message: "周次为空或无法解析，该时段需要人工补全",
			})
			// Keep the meeting: dropping it would silently lose a course the
			// user is enrolled in. An empty week set is visible in the preview
			// and blocks a clean save rather than hiding the problem.
		}

		// Prefer the display course code; fall back to the internal one.
		code := strings.TrimSpace(l.NewCourseCode)
		if code == "" {
			code = strings.TrimSpace(l.CourseCode)
		}
		section := strings.TrimSpace(l.NewClassCode)
		if section == "" {
			section = strings.TrimSpace(l.ClassCode)
		}

		// The teaching-class id is the stable identity for a course. When it
		// is absent, fall back to the codes so re-imports still line up.
		key := code
		if section != "" {
			key += "-" + section
		}
		if key == "" {
			key = title
		}

		acc, ok := byKey[key]
		if !ok {
			acc = &courseAcc{
				course: Course{
					LogicalKey:     key,
					CourseCode:     code,
					SectionCode:    section,
					Title:          title,
					Teacher:        strings.TrimSpace(l.TeacherName),
					Campus:         strings.TrimSpace(l.CampusName),
					SourceCourseID: l.TeachingClassID,
				},
			}
			byKey[key] = acc
			order = append(order, key)
		} else if acc.course.Teacher == "" && l.TeacherName != "" {
			acc.course.Teacher = strings.TrimSpace(l.TeacherName)
		}

		acc.meetings = append(acc.meetings, Meeting{
			SourceMeetingKey: meetingKey(l, weeks),
			Weekday:          l.DayOfWeek,
			StartPeriod:      l.TimeStart,
			EndPeriod:        l.TimeEnd,
			Weeks:            weeks,
			WeeksRaw:         strings.TrimSpace(l.WeekNum),
			Location:         strings.TrimSpace(l.RoomName),
		})
	}

	if len(order) == 0 {
		return nil, ErrNoRecords
	}

	draft := &ImportDraft{
		AdapterVersion: AdapterVersion,
		SourceKind:     "TONGJI_WEBVIEW",
		Courses:        make([]Course, 0, len(order)),
		Issues:         issues,
	}
	for _, k := range order {
		acc := byKey[k]
		// A stable meeting order keeps re-imports from reshuffling rows.
		sort.SliceStable(acc.meetings, func(i, j int) bool {
			if acc.meetings[i].Weekday != acc.meetings[j].Weekday {
				return acc.meetings[i].Weekday < acc.meetings[j].Weekday
			}
			if acc.meetings[i].StartPeriod != acc.meetings[j].StartPeriod {
				return acc.meetings[i].StartPeriod < acc.meetings[j].StartPeriod
			}
			return acc.meetings[i].WeeksRaw < acc.meetings[j].WeeksRaw
		})
		acc.course.Meetings = acc.meetings
		draft.Courses = append(draft.Courses, acc.course)
	}
	return draft, nil
}

// meetingKey builds a key that distinguishes meetings sharing a slot but
// carrying different week sets.
func meetingKey(l Lesson, weeks []int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d:%d-%d:", l.DayOfWeek, l.TimeStart, l.TimeEnd)
	if l.WeekNum != "" {
		b.WriteString(strings.ReplaceAll(l.WeekNum, " ", ""))
	} else {
		for i, w := range weeks {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "%d", w)
		}
	}
	return b.String()
}

// normaliseWeeks sorts and de-duplicates a week set. The page already
// publishes integers, so this only guards against duplicates and ordering.
func normaliseWeeks(in []int) []int {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(in))
	out := make([]int, 0, len(in))
	for _, w := range in {
		if w <= 0 {
			continue
		}
		if _, dup := seen[w]; dup {
			continue
		}
		seen[w] = struct{}{}
		out = append(out, w)
	}
	sort.Ints(out)
	return out
}
