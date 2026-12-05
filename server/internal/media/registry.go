package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const iso = "2006-01-02T15:04:05.000Z"

// Registry records media objects and enforces the space quota.
//
// The bytes live in the Store; this type owns the metadata and the rules about
// who may read or delete them.
type Registry struct {
	db    *sql.DB
	quota int64
	now   func() time.Time
}

// NewRegistry builds a media registry.
func NewRegistry(db *sql.DB, quota int64) *Registry {
	if quota <= 0 {
		quota = DefaultSpaceQuotaBytes
	}
	return &Registry{db: db, quota: quota, now: time.Now}
}

// QuotaBytes reports the configured attachment budget.
func (r *Registry) QuotaBytes() int64 { return r.quota }

// UsedBytes sums the space's stored bytes.
//
// Objects still uploading are counted too, so a burst of concurrent uploads
// cannot each see the same free space and jointly overshoot the quota.
func (r *Registry) UsedBytes(ctx context.Context, spaceID string) (int64, error) {
	var total sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
SELECT SUM(size_bytes) FROM media_objects
WHERE space_id = ? AND state IN ('UPLOADING','READY','DELETING')`, spaceID).Scan(&total)
	return total.Int64, err
}

// Begin creates an UPLOADING record, reserving quota up front.
func (r *Registry) Begin(ctx context.Context, spaceID, uploaderID, purpose, name, mime string, declaredSize int64) (*Object, error) {
	limit := MaxBytesFor(purpose)
	if declaredSize > limit {
		return nil, fmt.Errorf("%w: 该类型上限 %d 字节", ErrTooLarge, limit)
	}
	used, err := r.UsedBytes(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	if used+declaredSize > r.quota {
		return nil, ErrQuotaExceeded
	}

	id := uuid.NewString()
	now := r.now().UTC().Format(iso)
	// The storage key is minted here, before any bytes arrive, so the upload
	// target cannot be influenced by the client.
	key, err := newStorageKey(purpose)
	if err != nil {
		return nil, err
	}
	if _, err := r.db.ExecContext(ctx, `
INSERT INTO media_objects (id, space_id, uploaded_by, storage_key, original_name, mime,
                           size_bytes, purpose, state, created_at)
VALUES (?,?,?,?,?,?,?,?,?,?)`,
		id, spaceID, uploaderID, key, SanitizeFilename(name), mime,
		declaredSize, purpose, StateUploading, now); err != nil {
		return nil, err
	}
	return &Object{
		ID: id, SpaceID: spaceID, UploadedBy: uploaderID, StorageKey: key,
		OriginalName: SanitizeFilename(name), MIME: mime, SizeBytes: declaredSize,
		Purpose: purpose, State: StateUploading, CreatedAt: now,
	}, nil
}

// Pending returns an upload awaiting its bytes.
func (r *Registry) Pending(ctx context.Context, spaceID, uploaderID, id string) (*Object, error) {
	o, err := r.get(ctx, id)
	if err != nil {
		return nil, err
	}
	if o.SpaceID != spaceID || o.UploadedBy != uploaderID {
		return nil, ErrNotFound
	}
	if o.State != StateUploading {
		return nil, fmt.Errorf("%w: 当前状态为 %s", ErrNotReady, o.State)
	}
	return o, nil
}

// Complete marks an upload READY with its verified size and digest.
func (r *Registry) Complete(ctx context.Context, id string, size int64, sha string) error {
	res, err := r.db.ExecContext(ctx, `
UPDATE media_objects SET state = ?, size_bytes = ?, sha256 = ?, completed_at = ?
WHERE id = ? AND state = ?`,
		StateReady, size, sha, r.now().UTC().Format(iso), id, StateUploading)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: 上传记录状态已变化", ErrNotReady)
	}
	return nil
}

// Cancel abandons an upload that never completed.
func (r *Registry) Cancel(ctx context.Context, spaceID, uploaderID, id string) error {
	o, err := r.get(ctx, id)
	if err != nil {
		return err
	}
	if o.SpaceID != spaceID || o.UploadedBy != uploaderID {
		return ErrNotFound
	}
	// Only an unreferenced upload may be cancelled; removing a referenced file
	// would break content that is already visible.
	var refs int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_refs WHERE media_id = ?`, id).Scan(&refs); err != nil {
		return err
	}
	if refs > 0 {
		return fmt.Errorf("该文件已被使用，无法取消")
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE media_objects SET state = ? WHERE id = ?`, StateDeleting, id)
	return err
}

func (r *Registry) get(ctx context.Context, id string) (*Object, error) {
	var o Object
	err := r.db.QueryRowContext(ctx, `
SELECT id, space_id, uploaded_by, storage_key, original_name, mime, size_bytes, sha256, purpose, state, created_at
FROM media_objects WHERE id = ?`, id).Scan(
		&o.ID, &o.SpaceID, &o.UploadedBy, &o.StorageKey, &o.OriginalName, &o.MIME,
		&o.SizeBytes, &o.SHA256, &o.Purpose, &o.State, &o.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// Get loads a media object.
func (r *Registry) Get(ctx context.Context, id string) (*Object, error) { return r.get(ctx, id) }

// CanRead decides whether a viewer may download an object.
//
// A file referenced by shared content is readable by the space. An unreferenced
// upload is readable only by whoever uploaded it, so a leaked id cannot be used
// to fetch someone else's pending file.
func (r *Registry) CanRead(ctx context.Context, o *Object, viewerSpace, viewerID string) (bool, error) {
	if o.SpaceID != viewerSpace {
		return false, nil
	}
	if o.State != StateReady {
		return false, nil
	}
	// Release ACLs apply before shared references or uploader privileges. This
	// also protects the generic /media endpoint from bypassing preview targeting.
	if o.Purpose == PurposeRelease {
		var allowed int
		err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_releases r WHERE r.apk_media_id=? AND r.status='PUBLISHED'
   AND (r.channel='STABLE' OR EXISTS(SELECT 1 FROM release_recipients a WHERE a.release_id=r.id AND a.user_id=?))`, o.ID, viewerID).Scan(&allowed)
		return allowed > 0, err
	}
	var refs int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM media_refs WHERE media_id = ?`, o.ID).Scan(&refs); err != nil {
		return false, err
	}
	if refs > 0 {
		return true, nil
	}
	return o.UploadedBy == viewerID, nil
}

// CollectOrphans deletes unreferenced uploads past the grace period.
//
// The grace period matters: an upload is legitimately unreferenced between the
// byte upload and the message that cites it, and deleting in that window would
// destroy a file the user is about to send.
func (r *Registry) CollectOrphans(ctx context.Context, store *Store, limit int) (int, error) {
	if limit <= 0 {
		limit = 50
	}
	cutoff := r.now().UTC().Add(-OrphanTTL).Format(iso)

	rows, err := r.db.QueryContext(ctx, `
SELECT m.id, m.storage_key FROM media_objects m
WHERE m.state = 'READY'
  AND m.created_at < ?
  AND NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.media_id = m.id)
LIMIT ?`, cutoff, limit)
	if err != nil {
		return 0, err
	}
	type victim struct{ id, key string }
	var victims []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.id, &v.key); err != nil {
			rows.Close()
			return 0, err
		}
		victims = append(victims, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	removed := 0
	for _, v := range victims {
		// Mark first so a concurrent reference creation sees a non-READY object
		// and cannot adopt it; the row is only marked DELETED after the bytes
		// are gone, so a crash leaves a retryable state.
		res, err := r.db.ExecContext(ctx, `
UPDATE media_objects SET state = ? WHERE id = ? AND state = 'READY'
  AND NOT EXISTS (SELECT 1 FROM media_refs r WHERE r.media_id = ?)`,
			StateDeleting, v.id, v.id)
		if err != nil {
			return removed, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // a reference appeared; leave it alone
		}
		if err := store.Remove(v.key); err != nil {
			return removed, err
		}
		if _, err := r.db.ExecContext(ctx,
			`UPDATE media_objects SET state = ? WHERE id = ?`, StateDeleted, v.id); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// CleanupAbandonedUploads removes UPLOADING records that never received bytes.
func (r *Registry) CleanupAbandonedUploads(ctx context.Context, store *Store) (int, error) {
	cutoff := r.now().UTC().Add(-OrphanTTL).Format(iso)
	rows, err := r.db.QueryContext(ctx, `
SELECT id, storage_key FROM media_objects WHERE state = 'UPLOADING' AND created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	type victim struct{ id, key string }
	var victims []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.id, &v.key); err != nil {
			rows.Close()
			return 0, err
		}
		victims = append(victims, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, v := range victims {
		_ = store.Remove(v.key)
		if _, err := r.db.ExecContext(ctx,
			`UPDATE media_objects SET state = ? WHERE id = ? AND state = 'UPLOADING'`,
			StateDeleted, v.id); err != nil {
			return 0, err
		}
	}
	return len(victims), nil
}

// Stats summarises storage for the owner status view.
func (r *Registry) Stats(ctx context.Context, spaceID string) (map[string]any, error) {
	var (
		count int
		bytes sql.NullInt64
	)
	err := r.db.QueryRowContext(ctx, `
SELECT COUNT(*), SUM(size_bytes) FROM media_objects
WHERE space_id = ? AND state IN ('UPLOADING','READY','DELETING')`, spaceID).Scan(&count, &bytes)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"object_count": count,
		"used_bytes":   bytes.Int64,
		"quota_bytes":  r.quota,
	}, nil
}
