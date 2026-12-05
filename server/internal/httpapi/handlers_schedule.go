package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/godregion/server/internal/schedule"
)

func (s *Server) handleCreateTerm(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req schedule.Term
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	t, err := s.sched.CreateTerm(r.Context(), p.SpaceID, &req)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, t)
}

func (s *Server) handleListTerms(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	terms, err := s.sched.ListTerms(r.Context(), p.SpaceID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取学期失败", nil)
		return
	}
	writeData(w, http.StatusOK, terms)
}

type createBellRequest struct {
	Label   string            `json:"label"`
	Campus  string            `json:"campus"`
	Periods []schedule.Period `json:"periods"`
}

func (s *Server) handleCreateBellSchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req createBellRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	id, err := s.sched.CreateBellSchedule(r.Context(), p.SpaceID, req.Label, req.Campus, req.Periods)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) handleListBellSchedules(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	out, err := s.sched.ListBellSchedules(r.Context(), p.SpaceID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取节次模板失败", nil)
		return
	}
	writeData(w, http.StatusOK, out)
}

type listSchedulesQuery struct {
	TermID string `json:"term_id"`
}

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	termID := r.URL.Query().Get("term_id")
	if termID == "" {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "缺少 term_id", nil)
		return
	}
	out, err := s.sched.ListTermSchedules(r.Context(), p.SpaceID, termID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取课表失败", nil)
		return
	}
	writeData(w, http.StatusOK, out)
}

// handleGetSchedule returns one member's timetable. Every member of the space
// can read every other member's timetable; that sharing is the point of the
// feature, so no ownership check applies beyond space membership.
func (s *Server) handleGetSchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id := chi.URLParam(r, "id")

	ownerID := r.URL.Query().Get("owner_id")
	termID := r.URL.Query().Get("term_id")
	if ownerID == "" || termID == "" {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "缺少 owner_id 或 term_id", nil)
		return
	}
	_ = id
	out, err := s.sched.LoadSchedule(r.Context(), p.SpaceID, ownerID, termID)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, out)
}

// importBody is the standard import draft plus the fields the endpoint needs.
type importBody struct {
	TermID         string         `json:"term_id"`
	BaseVersion    int            `json:"base_version"`
	BellScheduleID string         `json:"bell_schedule_id"`
	Completeness   string         `json:"completeness"`
	SourceKind     string         `json:"source_kind"`
	AdapterVersion string         `json:"adapter_version"`
	Courses        []importCourse `json:"courses"`
}

type importCourse struct {
	LogicalKey  string          `json:"logical_key"`
	CourseCode  string          `json:"course_code"`
	SectionCode string          `json:"section_code"`
	Title       string          `json:"title"`
	Teacher     string          `json:"teacher"`
	Campus      string          `json:"campus"`
	Meetings    []importMeeting `json:"meetings"`
}

type importMeeting struct {
	SourceMeetingKey string `json:"source_meeting_key"`
	Weekday          int    `json:"weekday"`
	StartPeriod      int    `json:"start_period"`
	EndPeriod        int    `json:"end_period"`
	Weeks            []int  `json:"weeks"`
	WeeksRaw         string `json:"weeks_raw"`
	Location         string `json:"location"`
}

// toDraft converts the wire format into the service model.
func (b *importBody) toDraft() *schedule.ImportDraft {
	d := &schedule.ImportDraft{
		AdapterVersion: b.AdapterVersion,
		SourceKind:     b.SourceKind,
		Courses:        make([]schedule.Course, 0, len(b.Courses)),
	}
	if d.SourceKind == "" {
		d.SourceKind = "MANUAL"
	}
	for _, c := range b.Courses {
		sc := schedule.Course{
			LogicalKey:  c.LogicalKey,
			CourseCode:  c.CourseCode,
			SectionCode: c.SectionCode,
			Title:       c.Title,
			Teacher:     c.Teacher,
			Campus:      c.Campus,
			Meetings:    make([]schedule.Meeting, 0, len(c.Meetings)),
		}
		// A course without a stable key falls back to its code pair; an empty
		// key would let two different courses collide on re-import.
		if sc.LogicalKey == "" {
			sc.LogicalKey = c.CourseCode + "-" + c.SectionCode
		}
		for _, m := range c.Meetings {
			sc.Meetings = append(sc.Meetings, schedule.Meeting{
				SourceMeetingKey: m.SourceMeetingKey,
				Weekday:          m.Weekday,
				StartPeriod:      m.StartPeriod,
				EndPeriod:        m.EndPeriod,
				Weeks:            m.Weeks,
				WeeksRaw:         m.WeeksRaw,
				Location:         m.Location,
			})
		}
		d.Courses = append(d.Courses, sc)
	}
	return d
}

// handleValidateImport checks a draft without persisting anything, so the
// import wizard can show problems before the user commits.
func (s *Server) handleValidateImport(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body importBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	draft := body.toDraft()

	// Structural checks that need no database.
	problems := validateDraftShape(draft)
	if len(problems) > 0 {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD",
			"导入内容存在问题，请核对后再试", map[string]any{"problems": problems})
		return
	}

	// Cross-checks against this term's configuration.
	term, err := s.sched.GetTerm(r.Context(), p.SpaceID, body.TermID)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	periods, _, err := s.sched.GetBellSchedule(r.Context(), p.SpaceID, body.BellScheduleID)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	valid := map[int]bool{}
	for _, pd := range periods {
		valid[pd.Index] = true
	}
	for i, c := range draft.Courses {
		for _, m := range c.Meetings {
			if !valid[m.StartPeriod] || !valid[m.EndPeriod] {
				problems = append(problems, importProblem{
					CourseIndex: i, CourseTitle: c.Title, Field: "period",
					Message: "引用了节次模板中不存在的节次",
				})
			}
			for _, wk := range m.Weeks {
				if wk < 1 || wk > term.WeekCount {
					problems = append(problems, importProblem{
						CourseIndex: i, CourseTitle: c.Title, Field: "weeks",
						Message: "周次超出学期范围",
					})
					break
				}
			}
		}
	}

	writeData(w, http.StatusOK, map[string]any{
		"valid":         len(problems) == 0,
		"problems":      problems,
		"course_count":  len(draft.Courses),
		"meeting_count": countMeetings(draft),
	})
}

type importProblem struct {
	CourseIndex int    `json:"course_index"`
	CourseTitle string `json:"course_title"`
	Field       string `json:"field"`
	Message     string `json:"message"`
}

func validateDraftShape(d *schedule.ImportDraft) []importProblem {
	var out []importProblem
	for i, c := range d.Courses {
		if c.Title == "" {
			out = append(out, importProblem{CourseIndex: i, Field: "title", Message: "课程名不能为空"})
		}
		if len(c.Meetings) == 0 {
			out = append(out, importProblem{
				CourseIndex: i, CourseTitle: c.Title, Field: "meetings",
				Message: "课程没有任何时段",
			})
		}
		for _, m := range c.Meetings {
			if m.Weekday < 1 || m.Weekday > 7 {
				out = append(out, importProblem{
					CourseIndex: i, CourseTitle: c.Title, Field: "weekday",
					Message: "星期取值必须在 1 到 7 之间",
				})
			}
			if m.StartPeriod <= 0 || m.EndPeriod < m.StartPeriod {
				out = append(out, importProblem{
					CourseIndex: i, CourseTitle: c.Title, Field: "period",
					Message: "节次范围无效",
				})
			}
		}
	}
	return out
}

func countMeetings(d *schedule.ImportDraft) int {
	n := 0
	for _, c := range d.Courses {
		n += len(c.Meetings)
	}
	return n
}

// handlePutMySchedule replaces the caller's timetable for a term.
func (s *Server) handlePutMySchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	termID := chi.URLParam(r, "termID")

	var body importBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	if body.BellScheduleID == "" {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "缺少节次模板", nil)
		return
	}
	if problems := validateDraftShape(body.toDraft()); len(problems) > 0 {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD",
			"导入内容存在问题", map[string]any{"problems": problems})
		return
	}

	completeness := body.Completeness
	switch completeness {
	case schedule.CompletenessComplete, schedule.CompletenessPartial, schedule.CompletenessUnconfirmed:
	default:
		completeness = schedule.CompletenessComplete
	}

	meta, err := s.sched.ReplaceOwnSchedule(r.Context(), p.SpaceID, p.UserID, termID,
		body.BellScheduleID, body.toDraft(), body.BaseVersion, completeness)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	s.notify(p.SpaceID, "schedule", meta.ID, "UPDATED", meta.Version)
	writeData(w, http.StatusOK, meta)
}

func (s *Server) handlePreviousSchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	previous, err := s.sched.PreviousRevision(r.Context(), p.SpaceID, p.UserID, chi.URLParam(r, "termID"))
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, previous)
}

func (s *Server) handleRestoreSchedule(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body struct {
		Revision    int `json:"revision"`
		BaseVersion int `json:"base_version"`
	}
	if err := decodeJSON(w, r, &body); err != nil || body.Revision < 1 || body.BaseVersion < 1 {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "缺少课表版本", nil)
		return
	}
	meta, err := s.sched.RestorePrevious(r.Context(), p.SpaceID, p.UserID, chi.URLParam(r, "termID"), body.Revision, body.BaseVersion)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	s.notify(p.SpaceID, "schedule", meta.ID, "UPDATED", meta.Version)
	writeData(w, http.StatusOK, meta)
}

// handleUpdateTerm applies a partial update, notably the teaching week count.
//
// The week count is adjustable because it is not knowable from the timetable
// alone: courses only reveal the weeks they use, so the true term length has to
// come from the person who knows it.
func (s *Server) handleUpdateTerm(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	termID := chi.URLParam(r, "id")

	var upd schedule.TermUpdate
	if err := decodeJSON(w, r, &upd); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	expected, _, _ := parseVersionHeader(r)

	term, err := s.sched.UpdateTerm(r.Context(), p.SpaceID, termID, upd, expected)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, term)
}

// handleTermUsage reports how many weeks the imported timetables actually use,
// so the UI can warn before a shrink would invalidate them.
func (s *Server) handleTermUsage(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	termID := chi.URLParam(r, "id")

	term, err := s.sched.GetTerm(r.Context(), p.SpaceID, termID)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	maxUsed, err := s.sched.MaxWeekUsed(r.Context(), p.SpaceID, termID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取使用情况失败", nil)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"term_id":               term.ID,
		"week_count":            term.WeekCount,
		"max_week_used":         maxUsed,
		"can_shrink_to":         maxUsed,
		"shrink_needs_reimport": maxUsed > 0,
	})
}

// handleCourseMatches reports common-course relationships for a term.
func (s *Server) handleCourseMatches(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	termID := r.URL.Query().Get("term_id")
	if termID == "" {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "缺少 term_id", nil)
		return
	}
	metas, err := s.sched.ListTermSchedules(r.Context(), p.SpaceID, termID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取课表失败", nil)
		return
	}

	refs := []schedule.CourseRef{}
	for _, m := range metas {
		if m.ID == "" {
			continue // member has not imported a timetable yet
		}
		full, err := s.sched.LoadSchedule(r.Context(), p.SpaceID, m.OwnerID, termID)
		if err != nil {
			logErr(r, err)
			writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取课表失败", nil)
			return
		}
		for _, c := range full.Courses {
			refs = append(refs, schedule.CourseRef{OwnerID: m.OwnerID, Course: c})
		}
	}
	writeData(w, http.StatusOK, schedule.FindMatches(refs))
}

type availabilityRequest struct {
	MemberIDs []string `json:"member_ids"`
	Date      string   `json:"date"`
	// These are pointers so an omitted field can be told apart from an
	// explicit zero: a client that asks for no buffer must get none, while one
	// that says nothing gets the documented default.
	WindowStart  *int   `json:"window_start"`
	WindowEnd    *int   `json:"window_end"`
	MinDuration  *int   `json:"min_duration"`
	BeforeBuffer *int   `json:"before_buffer"`
	AfterBuffer  *int   `json:"after_buffer"`
	TermID       string `json:"term_id"`
}

// intOr returns the pointed-to value, or the fallback when absent.
func intOr(p *int, fallback int) int {
	if p == nil {
		return fallback
	}
	return *p
}

// handleAvailability computes common free time for the selected members.
func (s *Server) handleAvailability(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req availabilityRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	if len(req.MemberIDs) < 2 {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD",
			"至少需要选择两名成员", nil)
		return
	}
	if _, err := time.Parse(schedule.DateLayout, req.Date); err != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD",
			"日期格式应为 YYYY-MM-DD", nil)
		return
	}
	if req.TermID == "" {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "缺少学期", nil)
		return
	}
	term, err := s.sched.GetTerm(r.Context(), p.SpaceID, req.TermID)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}

	date, _ := time.Parse(schedule.DateLayout, req.Date)
	_, termCovers := term.WeekOf(date)

	// Confirm every requested member belongs to this space before using their
	// id: the member list is the authority, not the request body.
	all, err := s.auth.ListMembers(r.Context(), *p)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取成员失败", nil)
		return
	}
	inSpace := map[string]bool{}
	for _, m := range all {
		if m.Status == "ACTIVE" {
			inSpace[m.ID] = true
		}
	}

	inputs := make([]schedule.MemberScheduleInput, 0, len(req.MemberIDs))
	for _, id := range req.MemberIDs {
		if !inSpace[id] {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD",
				"成员不属于本空间或已停用", map[string]any{"member_id": id})
			return
		}
		input := schedule.MemberScheduleInput{
			MemberID:   id,
			Term:       term,
			TermCovers: termCovers,
		}
		full, err := s.sched.LoadSchedule(r.Context(), p.SpaceID, id, req.TermID)
		switch {
		case err == nil:
			input.Schedule = full
		case errors.Is(err, schedule.ErrScheduleNotFound):
			// No timetable: contributes no evidence, which is reported rather
			// than treated as an empty (fully free) schedule.
			input.Schedule = nil
		default:
			logErr(r, err)
			writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取课表失败", nil)
			return
		}

		blocks, err := s.sched.ListBusyBlocks(r.Context(), p.SpaceID, id, req.Date, req.Date)
		if err != nil {
			logErr(r, err)
			writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取占用失败", nil)
			return
		}
		input.BusyBlocks = blocks
		inputs = append(inputs, input)
	}

	result := schedule.ComputeAvailability(schedule.AvailabilityRequest{
		MemberIDs: req.MemberIDs,
		Date:      req.Date,
		// Omitted values stay at 0 here and are converted to the "unset"
		// marker below, so ComputeAvailability applies the documented default.
		WindowStart:  intOr(req.WindowStart, -1),
		WindowEnd:    intOr(req.WindowEnd, 0),
		MinDuration:  intOr(req.MinDuration, -1),
		BeforeBuffer: intOr(req.BeforeBuffer, -1),
		AfterBuffer:  intOr(req.AfterBuffer, -1),
	}, inputs)

	writeData(w, http.StatusOK, result)
}

// writeScheduleError maps schedule domain errors onto status codes.
func writeScheduleError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, schedule.ErrTermNotFound),
		errors.Is(err, schedule.ErrScheduleNotFound),
		errors.Is(err, schedule.ErrRevisionNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", err.Error(), nil)
	case errors.Is(err, schedule.TermErrVersionConflict):
		writeError(w, r, http.StatusPreconditionFailed, "TERM_VERSION_CONFLICT",
			err.Error(), nil)
	case errors.Is(err, schedule.ErrVersionConflict):
		writeError(w, r, http.StatusPreconditionFailed, "SCHEDULE_VERSION_CONFLICT",
			err.Error(), nil)
	case errors.Is(err, schedule.ErrNotOwner):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", err.Error(), nil)
	case errors.Is(err, schedule.ErrInvalidTerm),
		errors.Is(err, schedule.ErrBellScheduleBad):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
	default:
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "服务器暂时无法处理该请求", nil)
	}
}

// Ensure the json package is referenced; draft decoding uses it indirectly.
var _ = json.Marshal
