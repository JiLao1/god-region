package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

var ErrRevisionNotFound = errors.New("没有可恢复的上一版课表")

// Added fields are embedded in the existing snapshot JSON so old rows and
// databases remain readable without a schema change.
type revisionSnapshot struct {
	ImportDraft
	BellID       string   `json:"saved_bell_id"`
	Periods      []Period `json:"saved_periods"`
	Completeness string   `json:"saved_completeness"`
}

type PreviousRevision struct {
	Revision       int      `json:"revision"`
	CurrentVersion int      `json:"current_version"`
	SavedAt        string   `json:"saved_at"`
	Courses        []Course `json:"courses"`
	Periods        []Period `json:"periods"`
	Legacy         bool     `json:"legacy"`
	snapshot       revisionSnapshot
}

func (s *Store) PreviousRevision(ctx context.Context, spaceID, ownerID, termID string) (*PreviousRevision, error) {
	var result PreviousRevision
	var snapshot, currentBell, currentPeriods string
	err := s.db.QueryRowContext(ctx, `
SELECT r.revision_no, sc.version, r.created_at, r.snapshot_json, sc.bell_schedule_id, sc.bell_snapshot_json
FROM schedules sc JOIN schedule_revisions r ON r.schedule_id = sc.id
WHERE sc.space_id = ? AND sc.owner_id = ? AND sc.term_id = ? AND r.revision_no < sc.current_revision
ORDER BY r.revision_no DESC LIMIT 1`, spaceID, ownerID, termID).
		Scan(&result.Revision, &result.CurrentVersion, &result.SavedAt, &snapshot, &currentBell, &currentPeriods)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRevisionNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(snapshot), &result.snapshot); err != nil {
		return nil, err
	}
	if result.snapshot.BellID == "" {
		// Legacy rows saved course periods but not the template that resolved
		// them. Preview explicitly labels the current template as a fallback.
		result.Legacy = true
		result.snapshot.BellID = currentBell
		result.snapshot.Completeness = CompletenessUnconfirmed
		if err := json.Unmarshal([]byte(currentPeriods), &result.snapshot.Periods); err != nil {
			return nil, err
		}
	}
	result.Courses = result.snapshot.Courses
	if result.Courses == nil {
		result.Courses = []Course{}
	}
	result.Periods = result.snapshot.Periods
	return &result, nil
}

func (s *Store) RestorePrevious(ctx context.Context, spaceID, ownerID, termID string, revision, expectedVersion int) (*ScheduleMeta, error) {
	prev, err := s.PreviousRevision(ctx, spaceID, ownerID, termID)
	if err != nil {
		return nil, err
	}
	if prev.Revision != revision || prev.CurrentVersion != expectedVersion {
		return nil, ErrVersionConflict
	}
	snap := prev.snapshot
	return s.replaceOwnSchedule(ctx, spaceID, ownerID, termID, snap.BellID, snap.Periods,
		&snap.ImportDraft, expectedVersion, snap.Completeness)
}
