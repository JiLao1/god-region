// Package idem implements request replay protection.
//
// A client that times out cannot know whether its request took effect, so it
// retries. Without a record of the first attempt, a retried draw would create a
// second card and a retried message would post twice.
package idem

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// DefaultTTL is how long a recorded response is honoured.
const DefaultTTL = 7 * 24 * time.Hour

// ErrMismatch means the key was reused with a different body.
//
// Returning the original response here would silently answer a different
// question, so the caller must surface a conflict instead.
var ErrMismatch = errors.New("相同的幂等键被用于不同的请求内容")

// Record is a stored response.
type Record struct {
	Status int
	Body   json.RawMessage
}

// Store persists idempotency records.
type Store struct {
	db *sql.DB
}

// NewStore builds an idempotency store.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// HashBody digests a request body for mismatch detection.
func HashBody(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Lookup returns a previously recorded response for this key.
//
// found is false when the key is unknown, which is the normal case for a first
// attempt and not an error.
func (s *Store) Lookup(ctx context.Context, actorID, operation, key, requestHash string) (rec Record, found bool, err error) {
	var (
		storedHash string
		status     int
		body       string
	)
	err = s.db.QueryRowContext(ctx, `
SELECT request_hash, response_status, response_json
FROM idempotency_records
WHERE actor_id = ? AND operation = ? AND key = ?`, actorID, operation, key).Scan(&storedHash, &status, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	if storedHash != requestHash {
		return Record{}, false, ErrMismatch
	}
	return Record{Status: status, Body: json.RawMessage(body)}, true, nil
}

// Save records a response inside the caller's transaction.
//
// Storing it in the same transaction as the action is what makes the guarantee
// real: if the transaction fails, neither the action nor its record exists, and
// the retry starts from a clean slate.
func Save(ctx context.Context, tx *sql.Tx, actorID, operation, key, requestHash string, status int, body any, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	blob, err := json.Marshal(body)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `
INSERT INTO idempotency_records (actor_id, operation, key, request_hash, response_status, response_json, created_at, expires_at)
VALUES (?,?,?,?,?,?,?,?)`,
		actorID, operation, key, requestHash, status, string(blob),
		now.Format("2006-01-02T15:04:05.000Z"),
		now.Add(ttl).Format("2006-01-02T15:04:05.000Z"))
	return err
}

// PurgeExpired removes records past their retention.
func (s *Store) PurgeExpired(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM idempotency_records WHERE expires_at < ?`,
		time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
