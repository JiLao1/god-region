package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	synclog "github.com/godregion/server/internal/sync"
	"github.com/google/uuid"
)

const iso = "2006-01-02T15:04:05.000Z"

// Store persists terms, bell schedules, and member timetables.
type Store struct {
	db *sql.DB
}

// NewStore builds a schedule store.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// CreateTerm inserts a term for the space.
func (s *Store) CreateTerm(ctx context.Context, spaceID string, t *Term) (*Term, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO terms (id, space_id, label, start_monday, week_count, timezone, version, created_at)
VALUES (?,?,?,?,?,?,1,?)`,
		id, spaceID, t.Label, t.StartMonday, t.WeekCount, t.Timezone,
		time.Now().UTC().Format(iso)); err != nil {
		return nil, err
	}
	t.ID = id
	t.Version = 1
	return t, nil
}

// ListTerms returns the space's terms.
func (s *Store) ListTerms(ctx context.Context, spaceID string) ([]Term, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, label, start_monday, week_count, timezone, version
FROM terms WHERE space_id = ? ORDER BY start_monday DESC`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Term{}
	for rows.Next() {
		var t Term
		if err := rows.Scan(&t.ID, &t.Label, &t.StartMonday, &t.WeekCount, &t.Timezone, &t.Version); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTerm loads one term scoped to the space.
func (s *Store) GetTerm(ctx context.Context, spaceID, termID string) (*Term, error) {
	var t Term
	err := s.db.QueryRowContext(ctx, `
SELECT id, label, start_monday, week_count, timezone, version
FROM terms WHERE id = ? AND space_id = ?`, termID, spaceID).Scan(
		&t.ID, &t.Label, &t.StartMonday, &t.WeekCount, &t.Timezone, &t.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTermNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// CreateBellSchedule stores a bell schedule template.
func (s *Store) CreateBellSchedule(ctx context.Context, spaceID, label, campus string, periods []Period) (string, error) {
	if err := ValidatePeriods(periods); err != nil {
		return "", err
	}
	blob, err := json.Marshal(periods)
	if err != nil {
		return "", err
	}
	id := uuid.NewString()
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO bell_schedules (id, space_id, label, campus, periods_json, version, created_at)
VALUES (?,?,?,?,?,1,?)`,
		id, spaceID, label, campus, string(blob), time.Now().UTC().Format(iso)); err != nil {
		return "", err
	}
	return id, nil
}

// GetBellSchedule loads a bell schedule template.
func (s *Store) GetBellSchedule(ctx context.Context, spaceID, id string) ([]Period, string, error) {
	var blob, label string
	err := s.db.QueryRowContext(ctx, `
SELECT periods_json, label FROM bell_schedules WHERE id = ? AND space_id = ?`, id, spaceID).Scan(&blob, &label)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrScheduleNotFound
	}
	if err != nil {
		return nil, "", err
	}
	var periods []Period
	if err := json.Unmarshal([]byte(blob), &periods); err != nil {
		return nil, "", fmt.Errorf("%w: 节次模板数据损坏", ErrBellScheduleBad)
	}
	return periods, label, nil
}

// ListBellSchedules returns available templates.
func (s *Store) ListBellSchedules(ctx context.Context, spaceID string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, label, campus, periods_json, version
FROM bell_schedules WHERE space_id = ? ORDER BY label`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, label, campus, blob string
		var version int
		if err := rows.Scan(&id, &label, &campus, &blob, &version); err != nil {
			return nil, err
		}
		var periods []Period
		_ = json.Unmarshal([]byte(blob), &periods)
		out = append(out, map[string]any{
			"id": id, "label": label, "campus": campus,
			"periods": periods, "version": version,
		})
	}
	return out, rows.Err()
}

// ReplaceOwnSchedule applies a full-term replacement of the owner's timetable.
//
// The contract specifies replacement rather than a guessed merge, and the
// write must be all-or-nothing: a partially applied import would leave the
// member with a timetable that looks complete but is missing courses.
//
// expectedVersion is compared against the stored version; a mismatch means
// another device saved first, and the caller must re-check rather than
// silently overwrite that save.
func (s *Store) ReplaceOwnSchedule(
	ctx context.Context, spaceID, ownerID, termID, bellID string,
	draft *ImportDraft, expectedVersion int, completeness string,
) (*ScheduleMeta, error) {
	periods, _, err := s.GetBellSchedule(ctx, spaceID, bellID)
	if err != nil {
		return nil, err
	}
	return s.replaceOwnSchedule(ctx, spaceID, ownerID, termID, bellID, periods, draft, expectedVersion, completeness)
}

func (s *Store) replaceOwnSchedule(
	ctx context.Context, spaceID, ownerID, termID, bellID string, periods []Period,
	draft *ImportDraft, expectedVersion int, completeness string,
) (*ScheduleMeta, error) {
	// Resolve each period to absolute minutes once, here, so the stored
	// meetings carry concrete times rather than period numbers that would
	// shift if the template is later edited.
	periodByIndex := make(map[int]Period, len(periods))
	for _, p := range periods {
		periodByIndex[p.Index] = p
	}

	term, err := s.GetTerm(ctx, spaceID, termID)
	if err != nil {
		return nil, err
	}

	// Validate every meeting before opening a transaction so a bad import
	// cannot partially write.
	type preparedMeeting struct {
		src        Meeting
		start, end int
	}
	type preparedCourse struct {
		src      Course
		meetings []preparedMeeting
	}
	prepared := make([]preparedCourse, 0, len(draft.Courses))
	for _, c := range draft.Courses {
		pc := preparedCourse{src: c}
		for _, m := range c.Meetings {
			sp, ok := periodByIndex[m.StartPeriod]
			if !ok {
				return nil, fmt.Errorf("%w: 课程「%s」引用了不存在的节次 %d",
					ErrBellScheduleBad, c.Title, m.StartPeriod)
			}
			ep, ok := periodByIndex[m.EndPeriod]
			if !ok {
				return nil, fmt.Errorf("%w: 课程「%s」引用了不存在的节次 %d",
					ErrBellScheduleBad, c.Title, m.EndPeriod)
			}
			for _, w := range m.Weeks {
				if w < 1 || w > term.WeekCount {
					return nil, fmt.Errorf("%w: 课程「%s」的周次 %d 超出学期范围 1-%d",
						ErrInvalidTerm, c.Title, w, term.WeekCount)
				}
			}
			pc.meetings = append(pc.meetings, preparedMeeting{
				src: m, start: sp.StartMinute, end: ep.EndMinute,
			})
		}
		prepared = append(prepared, pc)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(iso)

	var (
		scheduleID         string
		curVersion         int
		currentTermVersion int
	)
	if err := tx.QueryRowContext(ctx, `SELECT version FROM terms WHERE id = ? AND space_id = ?`, termID, spaceID).Scan(&currentTermVersion); err != nil {
		return nil, err
	}
	if currentTermVersion != term.Version {
		return nil, ErrVersionConflict
	}
	err = tx.QueryRowContext(ctx,
		`SELECT id, version FROM schedules WHERE owner_id = ? AND term_id = ? AND space_id = ?`,
		ownerID, termID, spaceID).Scan(&scheduleID, &curVersion)

	firstCreate := errors.Is(err, sql.ErrNoRows)
	switch {
	case firstCreate:
		// A brand-new schedule has no prior version; anything other than 0
		// means the client believed it was editing an existing timetable.
		if expectedVersion != 0 {
			return nil, ErrVersionConflict
		}
		scheduleID = uuid.NewString()
		bellBlob, _ := json.Marshal(periods)
		// The row starts at version 0 and the import below advances it to 1, so
		// the first save reports version 1 rather than skipping a number.
		if _, err := tx.ExecContext(ctx, `
INSERT INTO schedules (id, space_id, owner_id, term_id, bell_schedule_id, bell_snapshot_json,
                       current_revision, version, completeness, source_type, imported_at, updated_at)
VALUES (?,?,?,?,?,?,0,0,?,?,?,?)`,
			scheduleID, spaceID, ownerID, termID, bellID, string(bellBlob),
			completeness, draft.SourceKind, now, now); err != nil {
			return nil, err
		}
		curVersion = 0
	case err != nil:
		return nil, err
	default:
		if expectedVersion != curVersion {
			return nil, ErrVersionConflict
		}
	}

	// Clearing then re-inserting inside one transaction keeps the replacement
	// atomic; cascading deletes remove the old meetings with their courses.
	if _, err := tx.ExecContext(ctx, `DELETE FROM courses WHERE schedule_id = ?`, scheduleID); err != nil {
		return nil, err
	}

	for _, pc := range prepared {
		courseID := uuid.NewString()
		if _, err := tx.ExecContext(ctx, `
INSERT INTO courses (id, schedule_id, logical_key, course_code, section_code, title, teacher, campus, note, source_course_id)
VALUES (?,?,?,?,?,?,?,?,?,?)`,
			courseID, scheduleID, pc.src.LogicalKey, pc.src.CourseCode, pc.src.SectionCode,
			pc.src.Title, pc.src.Teacher, pc.src.Campus, "", pc.src.SourceCourseID); err != nil {
			return nil, err
		}
		for _, pm := range pc.meetings {
			weeksBlob, err := json.Marshal(pm.src.Weeks)
			if err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `
INSERT INTO course_meetings (id, course_id, source_meeting_key, weekday, start_period, end_period,
                             start_minute, end_minute, weeks_json, location)
VALUES (?,?,?,?,?,?,?,?,?,?)`,
				uuid.NewString(), courseID, pm.src.SourceMeetingKey, pm.src.Weekday,
				pm.src.StartPeriod, pm.src.EndPeriod, pm.start, pm.end,
				string(weeksBlob), pm.src.Location); err != nil {
				return nil, err
			}
		}
	}

	newVersion := curVersion + 1
	var revisionNo int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(revision_no),0)+1 FROM schedule_revisions WHERE schedule_id = ?`,
		scheduleID).Scan(&revisionNo); err != nil {
		return nil, err
	}
	snapshot, err := json.Marshal(revisionSnapshot{ImportDraft: *draft, BellID: bellID, Periods: periods, Completeness: completeness})
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO schedule_revisions (id, schedule_id, revision_no, snapshot_json, adapter_version, source_digest, created_at)
VALUES (?,?,?,?,?,?,?)`,
		uuid.NewString(), scheduleID, revisionNo, string(snapshot),
		draft.AdapterVersion, "", now); err != nil {
		return nil, err
	}

	// Keep only the three most recent revisions, as the contract requires, so
	// the retention rule is enforced at write time rather than by a janitor.
	if _, err := tx.ExecContext(ctx, `
DELETE FROM schedule_revisions
WHERE schedule_id = ? AND revision_no <= ?`,
		scheduleID, revisionNo-3); err != nil {
		return nil, err
	}

	// The bell snapshot is stored alongside the schedule so already-imported
	// course times stay explainable even if the template is later edited.
	bellBlob, err := json.Marshal(periods)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE schedules SET version = ?, completeness = ?, source_type = ?, imported_at = ?, updated_at = ?,
                     bell_schedule_id = ?, bell_snapshot_json = ?, current_revision = ?
WHERE id = ?`,
		newVersion, completeness, draft.SourceKind, now, now,
		bellID, string(bellBlob), revisionNo, scheduleID); err != nil {
		return nil, err
	}

	if err := synclog.Append(ctx, tx, spaceID, synclog.EntitySchedule, scheduleID, newVersion,
		synclog.ActionUpdated, synclog.AudienceSpace, "", nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	meta, err := s.GetScheduleMeta(ctx, spaceID, ownerID, termID)
	if err != nil {
		return nil, err
	}
	return meta, nil
}

// GetScheduleMeta loads the summary of one member's schedule for a term.
func (s *Store) GetScheduleMeta(ctx context.Context, spaceID, ownerID, termID string) (*ScheduleMeta, error) {
	var m ScheduleMeta
	var importedAt sql.NullString
	err := s.db.QueryRowContext(ctx, `
SELECT sc.id, sc.owner_id, sc.term_id, sc.version, sc.completeness, sc.source_type,
       COALESCE(sc.imported_at,''), sc.updated_at,
       (SELECT COUNT(*) FROM courses c WHERE c.schedule_id = sc.id)
FROM schedules sc
WHERE sc.owner_id = ? AND sc.term_id = ? AND sc.space_id = ?`,
		ownerID, termID, spaceID).Scan(
		&m.ID, &m.OwnerID, &m.TermID, &m.Version, &m.Completeness, &m.SourceType,
		&importedAt, &m.UpdatedAt, &m.CourseCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScheduleNotFound
	}
	if err != nil {
		return nil, err
	}
	m.ImportedAt = importedAt.String
	return &m, nil
}

// ListTermSchedules returns every member's schedule metadata for a term,
// including members who have not imported one yet.
func (s *Store) ListTermSchedules(ctx context.Context, spaceID, termID string) ([]ScheduleMeta, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT u.id AS owner_id,
       COALESCE(sc.id,'') , COALESCE(sc.version,0), COALESCE(sc.completeness,'UNCONFIRMED'),
       COALESCE(sc.source_type,''), COALESCE(sc.imported_at,''), COALESCE(sc.updated_at,''),
       (SELECT COUNT(*) FROM courses c WHERE c.schedule_id = sc.id), COALESCE(sc.term_id, ?)
FROM users u
LEFT JOIN schedules sc ON sc.owner_id = u.id AND sc.term_id = ?
WHERE u.space_id = ? AND u.status = 'ACTIVE'
ORDER BY u.created_at`, termID, termID, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduleMeta{}
	for rows.Next() {
		var m ScheduleMeta
		if err := rows.Scan(&m.OwnerID, &m.ID, &m.Version, &m.Completeness,
			&m.SourceType, &m.ImportedAt, &m.UpdatedAt, &m.CourseCount, &m.TermID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// LoadSchedule reads one member's full timetable.
func (s *Store) LoadSchedule(ctx context.Context, spaceID, ownerID, termID string) (*StoredSchedule, error) {
	meta, err := s.GetScheduleMeta(ctx, spaceID, ownerID, termID)
	if err != nil {
		return nil, err
	}
	out := &StoredSchedule{Meta: *meta, Courses: []StoredCourse{}}

	rows, err := s.db.QueryContext(ctx, `
SELECT id, logical_key, course_code, section_code, title, teacher, campus, note
FROM courses WHERE schedule_id = ?
ORDER BY title, logical_key`, meta.ID)
	if err != nil {
		return nil, err
	}
	byID := map[string]*StoredCourse{}
	order := []string{}
	err = func() error {
		defer rows.Close()
		for rows.Next() {
			var c StoredCourse
			if err := rows.Scan(&c.ID, &c.LogicalKey, &c.CourseCode, &c.SectionCode,
				&c.Title, &c.Teacher, &c.Campus, &c.Note); err != nil {
				return err
			}
			c.Meetings = []StoredMeeting{}
			out.Courses = append(out.Courses, c)
			order = append(order, c.ID)
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	for i := range out.Courses {
		byID[out.Courses[i].ID] = &out.Courses[i]
	}
	if len(order) == 0 {
		return out, nil
	}

	mrows, err := s.db.QueryContext(ctx, `
SELECT m.id, m.course_id, m.weekday, m.start_period, m.end_period, m.start_minute, m.end_minute,
       m.weeks_json, m.location
FROM course_meetings m
JOIN courses c ON c.id = m.course_id
WHERE c.schedule_id = ?
ORDER BY m.weekday, m.start_period`, meta.ID)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var (
			id, courseID, weeksBlob, location string
			mt                                StoredMeeting
		)
		if err := mrows.Scan(&id, &courseID, &mt.Weekday, &mt.StartPeriod, &mt.EndPeriod,
			&mt.StartMinute, &mt.EndMinute, &weeksBlob, &location); err != nil {
			return nil, err
		}
		mt.ID = id
		mt.Location = location
		if err := json.Unmarshal([]byte(weeksBlob), &mt.Weeks); err != nil {
			return nil, fmt.Errorf("解析周次失败: %w", err)
		}
		if c, ok := byID[courseID]; ok {
			c.Meetings = append(c.Meetings, mt)
		}
	}
	return out, mrows.Err()
}

// ListBusyBlocks returns a member's personal commitments for a date range.
func (s *Store) ListBusyBlocks(ctx context.Context, spaceID, ownerID, from, to string) ([]BusyBlock, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, start_minute, end_minute, visibility, title
FROM busy_blocks
WHERE space_id = ? AND owner_id = ? AND local_date BETWEEN ? AND ?
ORDER BY start_minute`, spaceID, ownerID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BusyBlock{}
	for rows.Next() {
		var b BusyBlock
		if err := rows.Scan(&b.ID, &b.StartMinute, &b.EndMinute, &b.Visibility, &b.Title); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
