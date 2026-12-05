// Package release publishes and serves app updates.
//
// The update channel is deliberately narrow: a release is created by a
// server-side admin command, never by an upload endpoint. A compromised member
// account must not be able to publish a build that the other phones will offer
// to install.
package release

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	synclog "github.com/godregion/server/internal/sync"
)

const iso = "2006-01-02T15:04:05.000Z"

// Status values for a release.
const (
	ChannelStable  = "STABLE"
	ChannelPreview = "PREVIEW"

	StatusDraft     = "DRAFT"
	StatusPublished = "PUBLISHED"
	StatusWithdrawn = "WITHDRAWN"
)

var (
	ErrNotFound      = errors.New("找不到该版本")
	ErrNoRelease     = errors.New("暂无可用更新")
	ErrVersionNotNew = errors.New("该版本号不高于已发布的最新版本")
	ErrNotPublished  = errors.New("该版本尚未发布")
)

// Release is one published build.
type Release struct {
	ID          string `json:"id"`
	Channel     string `json:"channel"`
	VersionCode int    `json:"version_code"`
	VersionName string `json:"version_name"`
	MinSDK      int    `json:"min_sdk"`
	// MinSupportedCode is the oldest client that is still allowed to talk to the
	// server. Only raised when a protocol change genuinely requires it.
	MinSupportedCode  int    `json:"min_supported_code"`
	APKMediaID        string `json:"apk_media_id,omitempty"`
	SHA256            string `json:"sha256"`
	SigningCertSHA256 string `json:"signing_cert_sha256"`
	Notes             string `json:"notes"`
	SizeBytes         int64  `json:"size_bytes"`
	PublishedAt       string `json:"published_at"`
	Status            string `json:"status"`
	// DownloadURL is computed for the client, not stored.
	DownloadURL string `json:"download_url,omitempty"`
}

// Store persists releases.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore builds a release store.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

// Publish records a build as the current release.
//
// version_code must strictly increase: Android refuses to install a lower
// version over a higher one, so accepting it here would publish an update that
// silently cannot be applied.
func (s *Store) Publish(ctx context.Context, r *Release) (*Release, error) {
	return s.publish(ctx, r, ChannelStable, nil)
}

// PublishPreview offers an APK only to explicitly selected active members.
func (s *Store) PublishPreview(ctx context.Context, r *Release, recipients []string) (*Release, error) {
	if len(recipients) == 0 {
		return nil, fmt.Errorf("预览版必须指定成员")
	}
	return s.publish(ctx, r, ChannelPreview, recipients)
}

func (s *Store) publish(ctx context.Context, r *Release, channel string, recipients []string) (*Release, error) {
	r.VersionName = strings.TrimSpace(r.VersionName)
	if r.VersionName == "" {
		return nil, fmt.Errorf("版本名称不能为空")
	}
	if r.VersionCode <= 0 {
		return nil, fmt.Errorf("版本号必须为正整数")
	}
	if r.APKMediaID == "" {
		return nil, fmt.Errorf("缺少 APK 文件")
	}
	if r.MinSDK <= 0 {
		r.MinSDK = 26
	}
	if r.MinSupportedCode <= 0 {
		r.MinSupportedCode = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var (
		maxCode int
		dup     int
	)
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version_code),0) FROM app_releases`).Scan(&maxCode); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM app_releases WHERE version_code = ?`, r.VersionCode).Scan(&dup); err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, fmt.Errorf("该版本号已存在")
	}
	if r.VersionCode <= maxCode {
		return nil, fmt.Errorf("%w: 最新为 versionCode %d", ErrVersionNotNew, maxCode)
	}

	// The APK must exist, be finished uploading, and belong to the space.
	var (
		state, spaceID, sha, purpose string
		size                         int64
	)
	err = tx.QueryRowContext(ctx, `
SELECT state, space_id, sha256, size_bytes, purpose FROM media_objects WHERE id = ?`,
		r.APKMediaID).Scan(&state, &spaceID, &sha, &size, &purpose)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("APK 文件不存在")
	}
	if err != nil {
		return nil, err
	}
	if purpose != "RELEASE" {
		return nil, fmt.Errorf("文件用途必须为 RELEASE")
	}
	if state != "READY" {
		return nil, fmt.Errorf("APK 文件尚未上传完成")
	}
	// The stored digest wins: it is what the download is verified against.
	if sha == "" {
		return nil, fmt.Errorf("APK 文件缺少校验值")
	}
	r.SHA256 = sha
	r.SizeBytes = size

	unique := make(map[string]bool)
	for _, user := range recipients {
		if user == "" {
			return nil, fmt.Errorf("预览成员不能为空")
		}
		if unique[user] {
			continue
		}
		var valid int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id=? AND space_id=? AND status='ACTIVE'`, user, spaceID).Scan(&valid); err != nil {
			return nil, err
		}
		if valid != 1 {
			return nil, fmt.Errorf("预览成员不存在、已停用或不属于该空间")
		}
		unique[user] = true
	}
	id := uuid.NewString()
	now := s.now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO app_releases (id, version_code, version_name, min_sdk, min_supported_code,
                          apk_media_id, sha256, signing_cert_sha256, notes, size_bytes,
                          published_at, status, channel)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, r.VersionCode, r.VersionName, r.MinSDK, r.MinSupportedCode,
		r.APKMediaID, r.SHA256, r.SigningCertSHA256, r.Notes, r.SizeBytes,
		now, StatusPublished, channel); err != nil {
		return nil, err
	}

	// A preview must never retire the stable build offered to everyone else.
	if channel == ChannelStable {
		if _, err := tx.ExecContext(ctx, `UPDATE app_releases SET status=? WHERE version_code < ? AND status=?`, StatusWithdrawn, r.VersionCode, StatusPublished); err != nil {
			return nil, err
		}
	}
	for user := range unique {
		if _, err := tx.ExecContext(ctx, `INSERT INTO release_recipients(release_id,user_id) VALUES(?,?)`, id, user); err != nil {
			return nil, err
		}
	}

	// A reference is recorded so the APK counts as content shared with the
	// space. Without it the media access rule treats the file as an unreferenced
	// upload, which only its uploader may read — and that made the update
	// endpoint return 404 for every member except the one who published it,
	// i.e. for exactly the three people who need it.
	if _, err := tx.ExecContext(ctx, `
INSERT INTO media_refs (media_id, entity_type, entity_id, ref_role) VALUES (?,?,?,?)
ON CONFLICT DO NOTHING`, r.APKMediaID, "release", id, "apk"); err != nil {
		return nil, err
	}

	if err := appendReleaseEvents(ctx, tx, spaceID, id, r.VersionCode, r.VersionName, channel, unique, synclog.ActionCreated); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	r.ID = id
	r.PublishedAt = now
	r.Status = StatusPublished
	r.Channel = channel
	return r, nil
}

// Latest returns the newest published release that the client can run.
//
// A client below min_supported_code still receives the release: the update is
// exactly how it is expected to recover, so refusing to tell it about one would
// strand it.
func (s *Store) Latest(ctx context.Context, currentCode int) (*Release, error) {
	return s.LatestFor(ctx, currentCode, "", "")
}

// LatestFor uses the authenticated identity, never a recipient supplied by the client.
func (s *Store) LatestFor(ctx context.Context, currentCode int, spaceID, userID string) (*Release, error) {
	var (
		r         Release
		mediaID   sql.NullString
		published sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
SELECT r.id, r.version_code, r.version_name, r.min_sdk, r.min_supported_code, r.apk_media_id,
       r.sha256, r.signing_cert_sha256, r.notes, r.size_bytes, r.published_at, r.status, r.channel
FROM app_releases r JOIN media_objects m ON m.id=r.apk_media_id
WHERE r.status = ? AND r.version_code > ? AND r.min_sdk <= ?
 AND (? = '' OR m.space_id=?)
 AND (r.channel='STABLE' OR EXISTS(SELECT 1 FROM release_recipients a WHERE a.release_id=r.id AND a.user_id=?))
ORDER BY r.version_code DESC LIMIT 1`,
		StatusPublished, currentCode, s.clientSDK(ctx), spaceID, spaceID, userID).Scan(
		&r.ID, &r.VersionCode, &r.VersionName, &r.MinSDK, &r.MinSupportedCode,
		&mediaID, &r.SHA256, &r.SigningCertSHA256, &r.Notes, &r.SizeBytes, &published, &r.Status, &r.Channel)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoRelease
	}
	if err != nil {
		return nil, err
	}
	if mediaID.Valid {
		r.APKMediaID = mediaID.String
	}
	if published.Valid {
		r.PublishedAt = published.String
	}
	return &r, nil
}

// Get loads one release by id, used by the download endpoint.
func (s *Store) Get(ctx context.Context, id string) (*Release, error) {
	var r Release
	var mediaID, published sql.NullString
	err := s.db.QueryRowContext(ctx, `
SELECT id, version_code, version_name, min_sdk, min_supported_code, apk_media_id,
       sha256, signing_cert_sha256, notes, size_bytes, published_at, status, channel
FROM app_releases WHERE id = ?`, id).Scan(
		&r.ID, &r.VersionCode, &r.VersionName, &r.MinSDK, &r.MinSupportedCode,
		&mediaID, &r.SHA256, &r.SigningCertSHA256, &r.Notes, &r.SizeBytes, &published, &r.Status, &r.Channel)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if mediaID.Valid {
		r.APKMediaID = mediaID.String
	}
	if published.Valid {
		r.PublishedAt = published.String
	}
	return &r, nil
}

// List returns the release history, newest first.
func (s *Store) List(ctx context.Context, limit int) ([]Release, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, version_code, version_name, min_sdk, min_supported_code, apk_media_id,
       sha256, signing_cert_sha256, notes, size_bytes, published_at, status, channel
FROM app_releases ORDER BY version_code DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Release{}
	for rows.Next() {
		var (
			r         Release
			mediaID   sql.NullString
			published sql.NullString
		)
		if err := rows.Scan(&r.ID, &r.VersionCode, &r.VersionName, &r.MinSDK, &r.MinSupportedCode,
			&mediaID, &r.SHA256, &r.SigningCertSHA256, &r.Notes, &r.SizeBytes, &published, &r.Status, &r.Channel); err != nil {
			return nil, err
		}
		if mediaID.Valid {
			r.APKMediaID = mediaID.String
		}
		if published.Valid {
			r.PublishedAt = published.String
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// clientSDK is a fixed placeholder.
//
// The client's SDK is not trusted from the request: a caller could understate it
// to be offered a build its device cannot run. Comparing against the oldest
// supported SDK is enough for a four-person app and avoids trusting input.
func (s *Store) clientSDK(ctx context.Context) int {
	var min int
	// Oldest min_sdk ever shipped is the safe floor.
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(min_sdk), 26) FROM app_releases`).Scan(&min); err != nil || min <= 0 {
		return 26
	}
	return min
}

// ParseVersionCode reads a version code from a string, for the admin command.
func ParseVersionCode(s string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("版本号必须为正整数")
	}
	return v, nil
}

// SpaceOwner resolves the single space and its owner.
//
// The admin command needs both to create the media record for an APK: media
// rows are space-scoped, so the publishing owner is recorded as the uploader.
func (s *Store) SpaceOwner(ctx context.Context) (spaceID, ownerID string, err error) {
	err = s.db.QueryRowContext(ctx, `
SELECT s.id, u.id FROM spaces s
JOIN users u ON u.space_id = s.id AND u.role = 'OWNER'
ORDER BY s.created_at LIMIT 1`).Scan(&spaceID, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", fmt.Errorf("空间尚未初始化")
	}
	return spaceID, ownerID, err
}

// GetFor hides both metadata and bytes from members outside a preview audience.
func (s *Store) GetFor(ctx context.Context, id, spaceID, userID string) (*Release, error) {
	var allowed int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_releases r JOIN media_objects m ON m.id=r.apk_media_id
 WHERE r.id=? AND r.status='PUBLISHED' AND m.space_id=?
 AND (r.channel='STABLE' OR EXISTS(SELECT 1 FROM release_recipients a WHERE a.release_id=r.id AND a.user_id=?))`, id, spaceID, userID).Scan(&allowed)
	if err != nil {
		return nil, err
	}
	if allowed == 0 {
		return nil, ErrNotFound
	}
	return s.Get(ctx, id)
}

func appendReleaseEvents(ctx context.Context, tx *sql.Tx, spaceID, id string, code int, name, channel string, recipients map[string]bool, action string) error {
	payload := map[string]any{"version_code": code, "version_name": name, "channel": channel}
	if channel == ChannelStable {
		return synclog.Append(ctx, tx, spaceID, synclog.EntityRelease, id, code, action, synclog.AudienceSpace, "", payload)
	}
	for user := range recipients {
		if err := synclog.Append(ctx, tx, spaceID, synclog.EntityRelease, id, code, action, synclog.AudienceUser, user, payload); err != nil {
			return err
		}
	}
	return nil
}

// Promote exposes the tested APK to everyone without uploading or changing its code.
func (s *Store) Promote(ctx context.Context, id, notes string) (*Release, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var channel, status, spaceID, name string
	var code int
	err = tx.QueryRowContext(ctx, `SELECT r.channel,r.status,r.version_code,m.space_id,r.version_name FROM app_releases r JOIN media_objects m ON m.id=r.apk_media_id WHERE r.id=?`, id).Scan(&channel, &status, &code, &spaceID, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if status != StatusPublished || channel != ChannelPreview {
		return nil, fmt.Errorf("只能将已发布的预览版转为正式版")
	}
	var latest int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version_code),0) FROM app_releases WHERE channel='STABLE' AND status='PUBLISHED'`).Scan(&latest); err != nil {
		return nil, err
	}
	if code <= latest {
		return nil, ErrVersionNotNew
	}
	if _, err := tx.ExecContext(ctx, `UPDATE app_releases SET channel='STABLE',notes=?,published_at=? WHERE id=?`, notes, s.now().UTC().Format(iso), id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE app_releases SET status='WITHDRAWN' WHERE version_code < ? AND status='PUBLISHED'`, code); err != nil {
		return nil, err
	}
	if err := appendReleaseEvents(ctx, tx, spaceID, id, code, name, ChannelStable, nil, synclog.ActionUpdated); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}
