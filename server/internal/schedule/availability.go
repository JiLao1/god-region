package schedule

import (
	"sort"
	"time"
)

// AvailabilityRequest describes a common-free-time query.
type AvailabilityRequest struct {
	// MemberIDs are the members whose schedules are intersected.
	MemberIDs []string
	// Date is the single local date to analyse (YYYY-MM-DD).
	Date string
	// WindowStart/WindowEnd bound the search, in minutes from local midnight.
	WindowStart int
	WindowEnd   int
	// MinDuration filters out shorter gaps, in minutes.
	MinDuration int
	// BeforeBuffer/AfterBuffer pad each busy interval, approximating travel
	// and preparation time between commitments.
	BeforeBuffer int
	AfterBuffer  int
}

// Defaults from the contract.
const (
	DefaultWindowStart = 8 * 60  // 08:00
	DefaultWindowEnd   = 22 * 60 // 22:00
	DefaultMinDuration = 60
	DefaultBuffer      = 15
)

// WithDefaults fills fields the caller left unset.
//
// A negative value means "not specified". Zero is a legitimate setting for the
// buffers, the minimum duration and the window edges, so it must not double as
// "unset": a client asking for no buffer would otherwise silently receive the
// 15-minute default and see slots that do not exist.
func (r *AvailabilityRequest) WithDefaults() {
	if r.WindowStart < 0 {
		r.WindowStart = DefaultWindowStart
	}
	if r.WindowEnd <= 0 {
		r.WindowEnd = DefaultWindowEnd
	}
	if r.MinDuration < 0 {
		r.MinDuration = DefaultMinDuration
	}
	if r.BeforeBuffer < 0 {
		r.BeforeBuffer = DefaultBuffer
	}
	if r.AfterBuffer < 0 {
		r.AfterBuffer = DefaultBuffer
	}
}

// MemberAvailability is one member's contribution to the calculation.
type MemberAvailability struct {
	UserID       string `json:"user_id"`
	HasSchedule  bool   `json:"has_schedule"`
	Completeness string `json:"completeness"`
	// Reason explains why a member's data is unusable ("NO_SCHEDULE",
	// "TERM_NOT_COVERED", "UNCONFIRMED").
	Reason string `json:"reason,omitempty"`
	// Version is the schedule version the busy intervals were derived from, so
	// a client can tell whether its cached answer is still valid.
	Version int `json:"version,omitempty"`
}

// Slot is one continuous free span, in minutes from local midnight.
type Slot struct {
	Start int `json:"start"`
	End   int `json:"end"`
	// KnownMemberIDs lists whose schedules support this slot. A "confirmed"
	// slot is backed by every requested member; a partial one is not.
	KnownMemberIDs []string `json:"known_member_ids"`
}

// AvailabilityResult is the answer to an availability query.
type AvailabilityResult struct {
	Date       string              `json:"date"`
	Timezone   string              `json:"timezone"`
	Complete   bool                `json:"complete"`
	Missing    []MemberAvailability `json:"missing_members"`
	Confirmed  []Slot              `json:"confirmed_slots"`
	Partial    []Slot              `json:"partial_slots"`
	Window     Interval            `json:"window"`
	MinDuration int                `json:"min_duration"`
}

// MemberScheduleInput pairs a member with the data needed to compute them.
type MemberScheduleInput struct {
	MemberID     string
	Schedule     *StoredSchedule
	BusyBlocks   []BusyBlock
	Term         *Term
	BellPeriods  []Period
	// TermCovers reports whether the term covers the requested date at all.
	TermCovers bool
}

// BusyBlock is a personal commitment outside the timetable.
type BusyBlock struct {
	ID         string
	StartMinute int
	EndMinute   int
	Visibility  string
	Title       string
}

// Visibility values for busy blocks.
const (
	VisibilitySharedTitle = "SHARED_TITLE"
	VisibilityBusyOnly    = "BUSY_ONLY"
)

// ComputeAvailability intersects the members' busy time and returns the gaps.
//
// The guiding rule is that unknown data is never treated as free time: a
// member with no schedule, an incomplete schedule, or a term that does not
// cover the date contributes no evidence, so the result is reported as
// incomplete and their gaps are surfaced as partial rather than confirmed.
func ComputeAvailability(req AvailabilityRequest, members []MemberScheduleInput) *AvailabilityResult {
	req.WithDefaults()
	window := Interval{Start: req.WindowStart, End: req.WindowEnd}

	res := &AvailabilityResult{
		Date:        req.Date,
		Timezone:    "Asia/Shanghai",
		Missing:     []MemberAvailability{},
		Confirmed:   []Slot{},
		Partial:     []Slot{},
		Window:      window,
		MinDuration: req.MinDuration,
	}

	date, err := time.Parse(DateLayout, req.Date)
	if err != nil {
		// An unparseable date is a caller error; report nothing as available
		// rather than guessing.
		for _, m := range members {
			res.Missing = append(res.Missing, MemberAvailability{
				UserID: m.MemberID, HasSchedule: false, Reason: "INVALID_DATE",
			})
		}
		return res
	}

	var (
		knownIDs  []string
		unknown   []MemberAvailability
		allBusy   []Interval
		unknownBusy []Interval
	)

	for _, m := range members {
		avail := MemberAvailability{UserID: m.MemberID}

		switch {
		case m.Schedule == nil:
			avail.Reason = "NO_SCHEDULE"
		case !m.TermCovers:
			// The date sits outside the configured term, so the imported
			// timetable says nothing about it.
			avail.Reason = "TERM_NOT_COVERED"
			avail.HasSchedule = true
			avail.Completeness = m.Schedule.Meta.Completeness
			avail.Version = m.Schedule.Meta.Version
		case m.Schedule.Meta.Completeness == CompletenessUnconfirmed:
			avail.Reason = "UNCONFIRMED"
			avail.HasSchedule = true
			avail.Completeness = m.Schedule.Meta.Completeness
			avail.Version = m.Schedule.Meta.Version
		default:
			avail.HasSchedule = true
			avail.Completeness = m.Schedule.Meta.Completeness
			avail.Version = m.Schedule.Meta.Version
		}

		busy := busyOn(date, m)
		if avail.Reason != "" {
			unknown = append(unknown, avail)
			// Their known busy time still constrains the partial answer; a
			// course we do know about cannot be free just because other parts
			// of the schedule are unknown.
			unknownBusy = append(unknownBusy, busy...)
			continue
		}
		knownIDs = append(knownIDs, m.MemberID)
		allBusy = append(allBusy, busy...)
	}

	res.Missing = append(res.Missing, unknown...)
	res.Complete = len(unknown) == 0 && len(knownIDs) > 0

	if res.Complete {
		res.Confirmed = slotsFromGaps(window, allBusy, req, knownIDs)
		return res
	}

	// Partial result: gaps that hold even when every known commitment is
	// respected. These are honestly labelled as not covering everyone.
	partial := slotsFromGaps(window, append(append([]Interval{}, allBusy...), unknownBusy...), req, knownIDs)
	res.Partial = partial
	return res
}

// busyOn expands one member's commitments for a given date into intervals.
func busyOn(date time.Time, m MemberScheduleInput) []Interval {
	var busy []Interval

	if m.Schedule != nil && m.TermCovers && m.Term != nil {
		week, ok := m.Term.WeekOf(date)
		if ok {
			weekday := isoWeekday(date)
			for _, c := range m.Schedule.Courses {
				for _, mt := range c.Meetings {
					if mt.Weekday != weekday {
						continue
					}
					if !ContainsWeek(mt.Weeks, week) {
						continue
					}
					busy = append(busy, Interval{Start: mt.StartMinute, End: mt.EndMinute})
				}
			}
		}
	}

	for _, b := range m.BusyBlocks {
		busy = append(busy, Interval{Start: b.StartMinute, End: b.EndMinute})
	}
	return busy
}

// isoWeekday maps a date to ISO weekday numbering (Monday=1 … Sunday=7),
// which is what the course model uses.
func isoWeekday(t time.Time) int {
	wd := int(t.Weekday()) // Sunday=0
	if wd == 0 {
		return 7
	}
	return wd
}

// slotsFromGaps pads and clips busy intervals, then extracts gaps that meet
// the minimum duration.
func slotsFromGaps(window Interval, busy []Interval, req AvailabilityRequest, knownIDs []string) []Slot {
	padded := make([]Interval, 0, len(busy))
	for _, b := range busy {
		iv := Interval{Start: b.Start - req.BeforeBuffer, End: b.End + req.AfterBuffer}
		// Clip to the window so a buffer cannot create a phantom gap beyond
		// the search range.
		if iv.Start < window.Start {
			iv.Start = window.Start
		}
		if iv.End > window.End {
			iv.End = window.End
		}
		if iv.End <= iv.Start {
			continue
		}
		padded = append(padded, iv)
	}

	gaps := Complement(window, padded)
	out := make([]Slot, 0, len(gaps))
	for _, g := range gaps {
		if g.End-g.Start < req.MinDuration {
			continue
		}
		ids := make([]string, len(knownIDs))
		copy(ids, knownIDs)
		sort.Strings(ids)
		out = append(out, Slot{Start: g.Start, End: g.End, KnownMemberIDs: ids})
	}
	return out
}
