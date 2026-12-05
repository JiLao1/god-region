package schedule

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	synclog "github.com/godregion/server/internal/sync"
)

// MaxWeekUsed reports the highest teaching week referenced by any imported
// timetable in this term.
//
// It exists so the week count cannot be shrunk below data that already exists:
// doing so would leave courses referencing weeks the term no longer contains,
// and the validity checks in this package would then reject the very schedules
// that are already stored.
func (s *Store) MaxWeekUsed(ctx context.Context, spaceID, termID string) (int, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT m.weeks_json
FROM course_meetings m
JOIN courses c ON c.id = m.course_id
JOIN schedules sc ON sc.id = c.schedule_id
WHERE sc.space_id = ? AND sc.term_id = ?`, spaceID, termID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	max := 0
	for rows.Next() {
		var blob string
		if err := rows.Scan(&blob); err != nil {
			return 0, err
		}
		weeks, err := decodeWeeks(blob)
		if err != nil {
			// A malformed week set is a data problem worth surfacing, but it
			// should not block an unrelated term edit; skip it.
			continue
		}
		for _, w := range weeks {
			if w > max {
				max = w
			}
		}
	}
	return max, rows.Err()
}

// TermUpdate describes the fields a caller wants to change.
//
// Pointers distinguish "leave unchanged" from "set to zero", which matters for
// week_count: a caller that omits it must not accidentally shrink the term.
type TermUpdate struct {
	Label       *string `json:"label"`
	StartMonday *string `json:"start_monday"`
	WeekCount   *int    `json:"week_count"`
	// AllowWeekCountBelowUsed acknowledges that shrinking below existing course
	// weeks is intentional and will require re-importing those timetables.
	AllowWeekCountBelowUsed bool `json:"allow_week_count_below_used"`
}

// UpdateTerm applies a partial update to a term.
//
// Changing the start Monday shifts every derived date, so clients must rebuild
// their cached course instances; a sync event is emitted for that reason.
func (s *Store) UpdateTerm(ctx context.Context, spaceID, termID string, upd TermUpdate, expectedVersion int) (*Term, error) {
	current, err := s.GetTerm(ctx, spaceID, termID)
	if err != nil {
		return nil, err
	}
	if expectedVersion != 0 && expectedVersion != current.Version {
		return nil, TermErrVersionConflict
	}

	next := *current
	if upd.Label != nil {
		next.Label = *upd.Label
	}
	if upd.StartMonday != nil {
		next.StartMonday = *upd.StartMonday
	}
	if upd.WeekCount != nil {
		next.WeekCount = *upd.WeekCount
	}
	if err := next.Validate(); err != nil {
		return nil, err
	}

	// Shrinking the week count can invalidate stored timetables, so it needs an
	// explicit acknowledgement once data exists.
	shrinking := next.WeekCount < current.WeekCount
	if shrinking && !upd.AllowWeekCountBelowUsed {
		maxUsed, err := s.MaxWeekUsed(ctx, spaceID, termID)
		if err != nil {
			return nil, err
		}
		if next.WeekCount < maxUsed {
			return nil, fmt.Errorf(
				"%w: 已导入课表用到第 %d 周，不能缩短到 %d 周；"+
					"如确认要缩短，需要重新导入相关课表",
				ErrInvalidTerm, maxUsed, next.WeekCount)
		}
	}

	changedStart := next.StartMonday != current.StartMonday

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	newVersion := current.Version + 1
	res, err := tx.ExecContext(ctx, `
UPDATE terms SET label = ?, start_monday = ?, week_count = ?, timezone = ?, version = ?
WHERE id = ? AND space_id = ? AND version = ?`,
		next.Label, next.StartMonday, next.WeekCount, next.Timezone,
		newVersion, termID, spaceID, current.Version)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// The row moved between the read and the write.
		return nil, TermErrVersionConflict
	}

	// A start-date change moves every course instance, so clients are told to
	// invalidate their derived caches rather than just refresh metadata.
	action := synclog.ActionUpdated
	payload := map[string]any{"term_id": termID}
	if changedStart {
		action = synclog.ActionChanged
		payload["start_monday_changed"] = true
		payload["start_monday"] = next.StartMonday
	}
	if err := synclog.Append(ctx, tx, spaceID, synclog.EntityTerm, termID, newVersion,
		action, synclog.AudienceSpace, "", payload); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetTerm(ctx, spaceID, termID)
}

// decodeWeeks parses a stored week set.
func decodeWeeks(blob string) ([]int, error) {
	return decodeIntSlice(blob)
}

// termExists is a small guard used by callers that only need existence.
func (s *Store) termExists(ctx context.Context, spaceID, termID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM terms WHERE id = ? AND space_id = ?`, termID, spaceID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return n > 0, err
}

var _ = time.Now
