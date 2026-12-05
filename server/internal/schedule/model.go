package schedule

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

// Domain errors.
var (
	ErrTermNotFound      = errors.New("学期不存在")
	ErrScheduleNotFound  = errors.New("课表不存在")
	ErrVersionConflict   = errors.New("课表已在其他设备更新，请核对后重新保存")
	// TermErrVersionConflict is separate from the schedule conflict above so the
	// message points at the right object.
	TermErrVersionConflict = errors.New("学期设置已在其他设备更新，请刷新后重试")
	ErrInvalidTerm       = errors.New("学期配置无效")
	ErrBellScheduleBad   = errors.New("节次模板无效")
	ErrNotOwner          = errors.New("没有修改该课表的权限")
	ErrIncompleteMembers = errors.New("成员课表数据不完整")
)

// DateLayout is the local-date format used across the API.
const DateLayout = "2006-01-02"

// MinutesPerDay bounds a single day's schedule.
const MinutesPerDay = 1440

// Period is one entry of a bell schedule template.
type Period struct {
	Index       int `json:"index"`
	StartMinute int `json:"start_minute"`
	EndMinute   int `json:"end_minute"`
}

// Validate checks a bell schedule is internally consistent.
func ValidatePeriods(periods []Period) error {
	if len(periods) == 0 {
		return fmt.Errorf("%w: 节次不能为空", ErrBellScheduleBad)
	}
	seen := make(map[int]bool, len(periods))
	for _, p := range periods {
		if p.Index <= 0 {
			return fmt.Errorf("%w: 节次序号必须为正数", ErrBellScheduleBad)
		}
		if seen[p.Index] {
			return fmt.Errorf("%w: 节次序号重复: %d", ErrBellScheduleBad, p.Index)
		}
		seen[p.Index] = true
		if p.StartMinute < 0 || p.EndMinute > MinutesPerDay {
			return fmt.Errorf("%w: 节次 %d 时间超出当日范围", ErrBellScheduleBad, p.Index)
		}
		if p.EndMinute <= p.StartMinute {
			// Zero-length or reversed periods would make every downstream
			// overlap test meaningless.
			return fmt.Errorf("%w: 节次 %d 结束时间必须晚于开始时间", ErrBellScheduleBad, p.Index)
		}
	}
	return nil
}

// Term is one academic term.
type Term struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	StartMonday string `json:"start_monday"`
	WeekCount   int    `json:"week_count"`
	Timezone    string `json:"timezone"`
	Version     int    `json:"version"`
}

// Validate checks the term is usable for date arithmetic.
func (t *Term) Validate() error {
	if t.Label == "" {
		return fmt.Errorf("%w: 学期名称不能为空", ErrInvalidTerm)
	}
	if t.WeekCount < 1 || t.WeekCount > 60 {
		return fmt.Errorf("%w: 周数必须在 1 到 60 之间", ErrInvalidTerm)
	}
	day, err := time.Parse(DateLayout, t.StartMonday)
	if err != nil {
		return fmt.Errorf("%w: 第一教学周周一日期格式应为 YYYY-MM-DD", ErrInvalidTerm)
	}
	// Anchoring on Monday keeps week arithmetic unambiguous: week N always
	// starts on this weekday plus 7*(N-1) days.
	if day.Weekday() != time.Monday {
		return fmt.Errorf("%w: 第一教学周必须从星期一开始，实际为 %s",
			ErrInvalidTerm, day.Weekday())
	}
	if t.Timezone == "" {
		t.Timezone = "Asia/Shanghai"
	}
	return nil
}

// WeekStart returns the Monday that begins the given teaching week.
func (t *Term) WeekStart(week int) (time.Time, error) {
	if week < 1 || week > t.WeekCount {
		return time.Time{}, fmt.Errorf("%w: 教学周 %d 超出范围 1-%d", ErrInvalidTerm, week, t.WeekCount)
	}
	day, err := time.Parse(DateLayout, t.StartMonday)
	if err != nil {
		return time.Time{}, err
	}
	return day.AddDate(0, 0, 7*(week-1)), nil
}

// WeekOf maps a calendar date to its teaching week.
//
// ok is false when the date falls outside the term, which callers must treat
// as "unknown", never as "free".
func (t *Term) WeekOf(date time.Time) (week int, ok bool) {
	start, err := time.Parse(DateLayout, t.StartMonday)
	if err != nil {
		return 0, false
	}
	// Compare at day granularity so a time-of-day component cannot shift the
	// result by a day.
	d := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	delta := int(d.Sub(start).Hours() / 24)
	if delta < 0 {
		return 0, false
	}
	w := delta/7 + 1
	if w > t.WeekCount {
		return 0, false
	}
	return w, true
}

// Completeness values describe how much of a member's schedule is known.
const (
	CompletenessComplete    = "COMPLETE"
	CompletenessPartial     = "PARTIAL"
	CompletenessUnconfirmed = "UNCONFIRMED"
)

// ScheduleMeta is the summary other members can read.
type ScheduleMeta struct {
	ID           string `json:"id"`
	OwnerID      string `json:"owner_id"`
	TermID       string `json:"term_id"`
	Version      int    `json:"version"`
	Completeness string `json:"completeness"`
	SourceType   string `json:"source_type"`
	ImportedAt   string `json:"imported_at"`
	UpdatedAt    string `json:"updated_at"`
	CourseCount  int    `json:"course_count"`
}

// StoredMeeting is a meeting as persisted, with absolute minutes resolved.
type StoredMeeting struct {
	ID         string `json:"id"`
	Weekday    int    `json:"weekday"`
	StartPeriod int   `json:"start_period"`
	EndPeriod  int    `json:"end_period"`
	StartMinute int   `json:"start_minute"`
	EndMinute   int   `json:"end_minute"`
	Weeks      []int  `json:"weeks"`
	Location   string `json:"location"`
}

// StoredCourse is a course with its meetings.
type StoredCourse struct {
	ID          string          `json:"id"`
	LogicalKey  string          `json:"logical_key"`
	CourseCode  string          `json:"course_code"`
	SectionCode string          `json:"section_code"`
	Title       string          `json:"title"`
	Teacher     string          `json:"teacher"`
	Campus      string          `json:"campus"`
	Note        string          `json:"note"`
	Meetings    []StoredMeeting `json:"meetings"`
}

// StoredSchedule is the full read model of one member's schedule.
type StoredSchedule struct {
	Meta    ScheduleMeta   `json:"meta"`
	Courses []StoredCourse `json:"courses"`
}

// Interval is a half-open time range [Start, End) within a single day.
type Interval struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Overlaps reports whether two intervals share any minute.
//
// Half-open comparison means back-to-back slots (one ending 08:45, the next
// starting 08:45) do not count as overlapping, matching the contract.
func (a Interval) Overlaps(b Interval) bool {
	return a.Start < b.End && b.Start < a.End
}

// MergeIntervals sorts and coalesces overlapping or touching intervals.
func MergeIntervals(in []Interval) []Interval {
	if len(in) == 0 {
		return nil
	}
	sorted := make([]Interval, len(in))
	copy(sorted, in)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Start != sorted[j].Start {
			return sorted[i].Start < sorted[j].Start
		}
		return sorted[i].End < sorted[j].End
	})
	out := []Interval{sorted[0]}
	for _, iv := range sorted[1:] {
		last := &out[len(out)-1]
		if iv.Start <= last.End {
			if iv.End > last.End {
				last.End = iv.End
			}
			continue
		}
		out = append(out, iv)
	}
	return out
}

// Complement returns the gaps of window not covered by busy.
func Complement(window Interval, busy []Interval) []Interval {
	merged := MergeIntervals(busy)
	var out []Interval
	cursor := window.Start
	for _, b := range merged {
		if b.End <= window.Start || b.Start >= window.End {
			continue
		}
		start := b.Start
		if start < window.Start {
			start = window.Start
		}
		if start > cursor {
			out = append(out, Interval{Start: cursor, End: start})
		}
		if b.End > cursor {
			cursor = b.End
		}
	}
	if cursor < window.End {
		out = append(out, Interval{Start: cursor, End: window.End})
	}
	return out
}

// ContainsWeek reports whether the week set includes a given week.
func ContainsWeek(weeks []int, week int) bool {
	for _, w := range weeks {
		if w == week {
			return true
		}
	}
	return false
}

// decodeIntSlice parses a JSON array of integers, as used for stored week sets.
func decodeIntSlice(blob string) ([]int, error) {
	var out []int
	if err := json.Unmarshal([]byte(blob), &out); err != nil {
		return nil, fmt.Errorf("解析周次: %w", err)
	}
	return out, nil
}
