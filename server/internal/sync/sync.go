// Package sync implements the space-wide event log that clients use to catch up
// after a disconnect.
//
// The log is the source of truth for "what changed"; the database rows are the
// source of truth for "what the state is". Every business transaction appends
// its event in the same transaction, so a crash between commit and broadcast
// cannot lose a change — the client simply re-reads the log.
package sync

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Entity types carried by events.
const (
	EntityMember       = "member"
	EntityTerm         = "term"
	EntityBellSchedule = "bell_schedule"
	EntitySchedule     = "schedule"
	EntityCourseMatch  = "course_match"
	EntityBusyBlock    = "busy_block"
	EntityMessage      = "chat_message"
	EntityReadState    = "read_state"
	EntityRelease      = "release"
)

// Event types.
const (
	ActionCreated  = "CREATED"
	ActionUpdated  = "UPDATED"
	ActionDeleted  = "DELETED"
	ActionRecalled = "RECALLED"
	ActionChanged  = "CHANGED"
)

// Audience determines who may receive an event.
const (
	AudienceSpace = "SPACE"
	AudienceUser  = "USER"
	AudienceOwner = "OWNER"
)

// Event is one entry in the log.
type Event struct {
	EventID       int64           `json:"event_id"`
	EntityType    string          `json:"entity_type"`
	EntityID      string          `json:"entity_id"`
	EntityVersion int             `json:"entity_version"`
	EventType     string          `json:"event_type"`
	Audience      string          `json:"audience"`
	Payload       json.RawMessage `json:"payload,omitempty"`
	CreatedAt     string          `json:"created_at"`
	// Seq is included for message events so a client can detect gaps without
	// fetching the message itself.
	Seq int64 `json:"seq,omitempty"`
}

// Cursor is a position in the event log.
//
// Next is the highest event id *scanned*, not the highest delivered: filtering
// by audience must not stall a client whose space is busy with other people's
// private events.
type Cursor struct {
	Next    int64 `json:"next_cursor"`
	HasMore bool  `json:"has_more"`
	Head    int64 `json:"head_cursor"`
}

// Appender writes events inside a caller's transaction.
type Appender struct{}

// Append records one event within an existing transaction.
//
// Taking the transaction as a parameter is what makes the event log reliable:
// there is no code path that can commit a business change without its event.
func Append(ctx context.Context, tx *sql.Tx, spaceID, entityType, entityID string, entityVersion int, eventType, audience, audienceUser string, payload any) error {
	blob := []byte("{}")
	if payload != nil {
		var err error
		blob, err = json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("编码事件负载: %w", err)
		}
	}
	var user any
	if audienceUser != "" {
		user = audienceUser
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO sync_events (space_id, entity_type, entity_id, entity_version, event_type, audience, audience_user, payload_json, created_at)
VALUES (?,?,?,?,?,?,?,?,?)`,
		spaceID, entityType, entityID, entityVersion, eventType, audience, user,
		string(blob), time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	return err
}

// Store reads the event log.
type Store struct {
	db *sql.DB
}

// NewStore builds a reader for the event log.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// Read returns events after the given cursor that the principal may see.
//
// Events are filtered by audience: a private event addressed to someone else is
// skipped, but the cursor still advances past it, so a client is never stuck
// re-reading the same page.
func (s *Store) Read(ctx context.Context, spaceID, userID, role string, after int64, limit int) ([]Event, Cursor, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT event_id, entity_type, entity_id, entity_version, event_type, audience,
       COALESCE(audience_user,''), payload_json, created_at
FROM sync_events
WHERE space_id = ? AND event_id > ?
ORDER BY event_id
LIMIT ?`, spaceID, after, limit)
	if err != nil {
		return nil, Cursor{}, err
	}
	defer rows.Close()

	out := []Event{}
	var scanned int64 = after
	count := 0
	for rows.Next() {
		var (
			e           Event
			audienceUsr string
			payload     string
		)
		if err := rows.Scan(&e.EventID, &e.EntityType, &e.EntityID, &e.EntityVersion,
			&e.EventType, &e.Audience, &audienceUsr, &payload, &e.CreatedAt); err != nil {
			return nil, Cursor{}, err
		}
		scanned = e.EventID
		count++
		if !visible(e, audienceUsr, userID, role) {
			continue
		}
		e.Payload = json.RawMessage(payload)
		// Surface the message sequence inside the payload so clients can detect
		// gaps without an extra request per event.
		if e.EntityType == EntityMessage {
			var meta struct {
				Seq int64 `json:"seq"`
			}
			if json.Unmarshal([]byte(payload), &meta) == nil {
				e.Seq = meta.Seq
			}
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, Cursor{}, err
	}

	var head int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(event_id),0) FROM sync_events WHERE space_id = ?`, spaceID).Scan(&head); err != nil {
		return nil, Cursor{}, err
	}

	return out, Cursor{
		Next:    scanned,
		HasMore: count == limit,
		Head:    head,
	}, nil
}

// visible applies the audience rule for one event.
func visible(e Event, audienceUser, userID, role string) bool {
	switch e.Audience {
	case AudienceSpace:
		return true
	case AudienceUser:
		return audienceUser == userID
	case AudienceOwner:
		return role == "OWNER"
	default:
		return false
	}
}

// MinCursor reports the oldest event id still present, so callers can tell a
// client its cursor is too old to replay.
func (s *Store) MinCursor(ctx context.Context, spaceID string) (int64, error) {
	var min int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(event_id),0) FROM sync_events WHERE space_id = ?`, spaceID).Scan(&min)
	return min, err
}

// PurgeBefore deletes events older than the retention window.
//
// Callers must record the new minimum so an expired cursor produces an explicit
// "rebuild from snapshot" response instead of an empty page that looks like a
// successful sync.
func (s *Store) PurgeBefore(ctx context.Context, spaceID string, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM sync_events WHERE space_id = ? AND created_at < ?`,
		spaceID, cutoff.UTC().Format("2006-01-02T15:04:05.000Z"))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
