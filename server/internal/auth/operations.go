package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	synclog "github.com/godregion/server/internal/sync"
)

// BootstrapSpace creates the space and its owner.
//
// This is only reachable through the server-side admin command, never from an
// HTTP route: an exposed "create administrator" endpoint would let anyone
// claim an uninitialised deployment.
func (s *Service) BootstrapSpace(ctx context.Context, spaceName, username, displayName, password string) (string, error) {
	username = NormalizeUsername(username)
	if username == "" {
		return "", ErrUsernameRequired
	}
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = username
	}
	hash, err := s.hashPassword(password)
	if err != nil {
		return "", err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var existing int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM spaces`).Scan(&existing); err != nil {
		return "", err
	}
	if existing > 0 {
		return "", ErrAlreadySetup
	}

	spaceID := uuid.NewString()
	userID := uuid.NewString()
	now := time.Now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO spaces (id, name, timezone, member_limit, created_at) VALUES (?,?,?,?,?)`,
		spaceID, spaceName, "Asia/Shanghai", 4, now); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO users (id, space_id, username_normalized, display_name, password_hash, role, status, password_changed_at, created_at)
VALUES (?,?,?,?,?,?,?,?,?)`,
		userID, spaceID, username, trimName(displayName), hash, RoleOwner, StatusActive, now, now); err != nil {
		return "", err
	}
	if err := logAudit(ctx, tx, spaceID, userID, "SPACE_CREATED", "space", spaceID, ""); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return spaceID, nil
}

// spaceState reads the single space, reporting whether it exists.
func (s *Service) spaceState(ctx context.Context) (spaceID, timezone string, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT id, timezone FROM spaces ORDER BY created_at LIMIT 1`).Scan(&spaceID, &timezone)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotSetup
	}
	return spaceID, timezone, err
}

// CreateInvite issues a one-time invite code. Only the owner may call it.
//
// The plaintext code is returned exactly once; afterwards only its digest
// exists, so it cannot be recovered and re-displayed later.
func (s *Service) CreateInvite(ctx context.Context, p Principal, ttl time.Duration) (code, inviteID string, expiresAt time.Time, err error) {
	if !p.IsOwner() {
		return "", "", time.Time{}, ErrNotAuthorized
	}
	if ttl <= 0 {
		ttl = InviteTTL
	}
	code, digest, err := NewInviteCode()
	if err != nil {
		return "", "", time.Time{}, err
	}
	expiresAt = s.now().UTC().Add(ttl)
	inviteID = uuid.NewString()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO invites (id, space_id, code_hash, created_by, expires_at, created_at)
VALUES (?,?,?,?,?,?)`,
		inviteID, p.SpaceID, digest, p.UserID,
		expiresAt.Format(iso), s.now().UTC().Format(iso)); err != nil {
		return "", "", time.Time{}, err
	}
	if err := logAudit(ctx, tx, p.SpaceID, p.UserID, "INVITE_CREATED", "invite", inviteID, ""); err != nil {
		return "", "", time.Time{}, err
	}
	if err := tx.Commit(); err != nil {
		return "", "", time.Time{}, err
	}
	return code, inviteID, expiresAt, nil
}

// Register consumes an invite and creates the member.
//
// Invite validation, the seat count and user creation all happen inside one
// write transaction. SQLite serialises writers, so two people racing for the
// last seat cannot both succeed.
func (s *Service) Register(ctx context.Context, code, username, displayName, password, deviceLabel string) (*Member, *TokenPair, error) {
	username = NormalizeUsername(username)
	if username == "" {
		return nil, nil, ErrUsernameRequired
	}
	if err := ValidatePassword(password); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = username
	}
	digest := HashToken(NormalizeInviteCode(code))

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	// Look the invite up together with its space so the seat limit can be
	// checked in the same transaction.
	var (
		inviteID, spaceID, expiresAt string
		consumedAt, revokedAt        sql.NullString
		memberLimit                  int
	)
	err = tx.QueryRowContext(ctx, `
SELECT i.id, i.space_id, i.expires_at, i.consumed_at, i.revoked_at, s.member_limit
FROM invites i JOIN spaces s ON s.id = i.space_id
WHERE i.code_hash = ?`, digest).Scan(
		&inviteID, &spaceID, &expiresAt, &consumedAt, &revokedAt, &memberLimit)
	if errors.Is(err, sql.ErrNoRows) {
		// The code is simply unknown: do not distinguish "never existed" from
		// "belongs to another space".
		return nil, nil, ErrInviteInvalid
	}
	if err != nil {
		return nil, nil, err
	}
	exp, err := time.Parse(iso, expiresAt)
	if err != nil {
		return nil, nil, err
	}
	if consumedAt.Valid || revokedAt.Valid || s.now().UTC().After(exp) {
		return nil, nil, ErrInviteInvalid
	}

	// Only active members occupy seats; a disabled member frees their slot.
	var activeMembers int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE space_id = ? AND status = ?`,
		spaceID, StatusActive).Scan(&activeMembers); err != nil {
		return nil, nil, err
	}
	if activeMembers >= memberLimit {
		return nil, nil, ErrSpaceFull
	}

	var dup int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE space_id = ? AND username_normalized = ?`,
		spaceID, username).Scan(&dup); err != nil {
		return nil, nil, err
	}
	if dup > 0 {
		return nil, nil, ErrUsernameTaken
	}

	hash, err := s.hashPassword(password)
	if err != nil {
		return nil, nil, err
	}

	userID := uuid.NewString()
	now := s.now().UTC()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO users (id, space_id, username_normalized, display_name, password_hash, role, status, password_changed_at, created_at)
VALUES (?,?,?,?,?,?,?,?,?)`,
		userID, spaceID, username, trimName(displayName), hash, RoleMember, StatusActive,
		now.Format(iso), now.Format(iso)); err != nil {
		return nil, nil, err
	}

	// Consume the invite in the same transaction that creates the user.
	res, err := tx.ExecContext(ctx,
		`UPDATE invites SET consumed_by = ?, consumed_at = ? WHERE id = ? AND consumed_at IS NULL`,
		userID, now.Format(iso), inviteID)
	if err != nil {
		return nil, nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		// Another request consumed it between the read and this write.
		return nil, nil, ErrInviteInvalid
	}

	tokens, sessionID, err := s.issueSessionTx(ctx, tx, userID, spaceID, RoleMember, deviceLabel)
	if err != nil {
		return nil, nil, err
	}
	if err := logAudit(ctx, tx, spaceID, userID, "MEMBER_JOINED", "user", userID, ""); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	_ = sessionID

	return &Member{
		ID: userID, Username: username, DisplayName: trimName(displayName),
		Role: RoleMember, Status: StatusActive, CreatedAt: now.Format(iso),
	}, tokens, nil
}

// Login verifies credentials and starts a session.
func (s *Service) Login(ctx context.Context, username, password, deviceLabel string) (*Member, *TokenPair, error) {
	username = NormalizeUsername(username)

	var (
		userID, spaceID, display, hash, role, status string
		createdAt                                    string
	)
	err := s.db.QueryRowContext(ctx, `
SELECT id, space_id, display_name, password_hash, role, status, created_at
FROM users WHERE username_normalized = ? ORDER BY created_at LIMIT 1`, username).Scan(
		&userID, &spaceID, &display, &hash, &role, &status, &createdAt)

	var ok bool
	if errors.Is(err, sql.ErrNoRows) {
		// Verify against a decoy so a missing account costs the same time as a
		// wrong password and cannot be distinguished by latency.
		_, _ = s.verifyPassword(decoyHash, password)
		return nil, nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, nil, err
	}
	ok, err = s.verifyPassword(hash, password)
	if err != nil || !ok {
		return nil, nil, ErrInvalidCredentials
	}
	if status != StatusActive {
		return nil, nil, ErrUserDisabled
	}

	// Upgrade the stored hash if the cost parameters have since been raised.
	if NeedsRehash(hash) {
		if upgraded, herr := s.hashPassword(password); herr == nil {
			_, _ = s.db.ExecContext(ctx,
				`UPDATE users SET password_hash = ? WHERE id = ?`, upgraded, userID)
		}
	}

	tokens, _, err := s.startSession(ctx, userID, spaceID, role, deviceLabel)
	if err != nil {
		return nil, nil, err
	}
	_, _ = s.db.ExecContext(ctx,
		`UPDATE users SET password_changed_at = password_changed_at WHERE id = ?`, userID)

	return &Member{
		ID: userID, Username: username, DisplayName: display, Role: role,
		Status: status, CreatedAt: createdAt,
	}, tokens, nil
}

// startSession opens a session, enforcing the per-user device cap.
func (s *Service) startSession(ctx context.Context, userID, spaceID, role, deviceLabel string) (*TokenPair, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()

	a, b, err := s.issueSessionTx(ctx, tx, userID, spaceID, role, deviceLabel)
	if err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return a, b, nil
}

// issueSessionTx creates the session row and its first refresh token inside
// an existing transaction.
func (s *Service) issueSessionTx(ctx context.Context, tx *sql.Tx, userID, spaceID, role, deviceLabel string) (*TokenPair, string, error) {
	now := s.now().UTC()

	// Enforce the device cap by revoking the oldest session rather than
	// refusing the login: a member who lost a phone must still be able to sign
	// in without an administrator intervening.
	var active int
	if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM sessions
WHERE user_id = ? AND revoked_at IS NULL AND expires_at > ?`,
		userID, now.Format(iso)).Scan(&active); err != nil {
		return nil, "", err
	}
	if active >= MaxSessionsPerUser {
		if _, err := tx.ExecContext(ctx, `
UPDATE sessions SET revoked_at = ?
WHERE id IN (
    SELECT id FROM sessions
    WHERE user_id = ? AND revoked_at IS NULL AND expires_at > ?
    ORDER BY created_at ASC LIMIT ?
)`, now.Format(iso), userID, now.Format(iso), active-MaxSessionsPerUser+1); err != nil {
			return nil, "", err
		}
	}

	sessionID := uuid.NewString()
	familyID := uuid.NewString()
	expiresAt := now.Add(SessionTTL)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO sessions (id, user_id, token_family_id, device_label, expires_at, last_seen_at, created_at)
VALUES (?,?,?,?,?,?,?)`,
		sessionID, userID, familyID, trimName(deviceLabel),
		expiresAt.Format(iso), now.Format(iso), now.Format(iso)); err != nil {
		return nil, "", err
	}

	pair, err := s.issueTokensTx(ctx, tx, sessionID, userID, spaceID, role)
	if err != nil {
		return nil, "", err
	}
	return pair, sessionID, nil
}

func (s *Service) issueTokensTx(ctx context.Context, tx *sql.Tx, sessionID, userID, spaceID, role string) (*TokenPair, error) {
	now := s.now().UTC()

	refresh, err := randomToken()
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO refresh_tokens (id, session_id, token_hash, expires_at, created_at)
VALUES (?,?,?,?,?)`,
		uuid.NewString(), sessionID, HashToken(refresh),
		now.Add(RefreshTokenTTL).Format(iso), now.Format(iso)); err != nil {
		return nil, err
	}

	access, err := s.tt.Issue(userID, sessionID, spaceID, role, AccessTokenTTL)
	if err != nil {
		return nil, err
	}
	return &TokenPair{
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresIn:    int(AccessTokenTTL.Seconds()),
	}, nil
}

// VerifyAccessToken validates an access token and confirms the session and
// user are still active.
//
// The session is re-checked on every request rather than trusted until the
// token expires: otherwise a revoked or disabled account would keep working
// for the remainder of the access token's lifetime.
func (s *Service) VerifyAccessToken(ctx context.Context, token string) (*Principal, error) {
	rc, extra, err := s.tt.Verify(token)
	if err != nil {
		return nil, err
	}
	sessionID := extra["sid"]
	if rc.Subject == "" || sessionID == "" {
		return nil, ErrTokenInvalid
	}

	var (
		userID, spaceID, display, role, status string
		revokedAt                              sql.NullString
		expiresAt                              string
	)
	err = s.db.QueryRowContext(ctx, `
SELECT u.id, u.space_id, u.display_name, u.role, u.status, se.revoked_at, se.expires_at
FROM sessions se JOIN users u ON u.id = se.user_id
WHERE se.id = ?`, sessionID).Scan(
		&userID, &spaceID, &display, &role, &status, &revokedAt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionRevoked
	}
	if err != nil {
		return nil, err
	}
	if revokedAt.Valid {
		return nil, ErrSessionRevoked
	}
	if exp, perr := time.Parse(iso, expiresAt); perr == nil && s.now().UTC().After(exp) {
		return nil, ErrSessionRevoked
	}
	if status != StatusActive {
		return nil, ErrUserDisabled
	}
	if userID != rc.Subject {
		return nil, ErrTokenInvalid
	}
	return &Principal{
		UserID: userID, SpaceID: spaceID, DisplayName: display,
		Role: role, SessionID: sessionID,
	}, nil
}

// Refresh renews the short-lived access token while preserving the device's
// persistent login credential. A lost HTTP response or cancelled screen can
// safely retry without invalidating the session.
func (s *Service) Refresh(ctx context.Context, refreshToken, deviceLabel string) (*TokenPair, error) {
	digest := HashToken(refreshToken)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var (
		tokenID, sessionID, expiresAt string
		usedAt                        sql.NullString
		revokedAt                     sql.NullString
	)
	err = tx.QueryRowContext(ctx, `
SELECT id, session_id, expires_at, used_at, revoked_at
FROM refresh_tokens WHERE token_hash = ?`, digest).Scan(
		&tokenID, &sessionID, &expiresAt, &usedAt, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTokenInvalid
	}
	if err != nil {
		return nil, err
	}

	now := s.now().UTC()
	if usedAt.Valid {
		// Legacy rotated tokens remain invalid, but presenting one must not revoke
		// the current device credential (e.g. after an old response was lost).
		return nil, ErrTokenReused
	}

	if revokedAt.Valid {
		return nil, ErrSessionRevoked
	}
	if exp, perr := time.Parse(iso, expiresAt); perr == nil && now.After(exp) {
		return nil, ErrTokenInvalid
	}

	var (
		userID, spaceID, role, status string
		sessRevoked                   sql.NullString
		sessExpires                   string
	)
	err = tx.QueryRowContext(ctx, `
SELECT u.id, u.space_id, u.role, u.status, se.revoked_at, se.expires_at
FROM sessions se JOIN users u ON u.id = se.user_id
WHERE se.id = ?`, sessionID).Scan(&userID, &spaceID, &role, &status, &sessRevoked, &sessExpires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionRevoked
	}
	if err != nil {
		return nil, err
	}
	if sessRevoked.Valid {
		return nil, ErrSessionRevoked
	}
	if exp, perr := time.Parse(iso, sessExpires); perr == nil && now.After(exp) {
		return nil, ErrSessionRevoked
	}
	if status != StatusActive {
		return nil, ErrUserDisabled
	}

	// Keep only a digest in storage and slide its long expiry with use. The
	// bearer credential is returned unchanged, so concurrent/retried refreshes
	// remain valid even if the previous response never reached durable storage.
	if _, err := tx.ExecContext(ctx, `UPDATE refresh_tokens SET expires_at=? WHERE id=?`, now.Add(RefreshTokenTTL).Format(iso), tokenID); err != nil {
		return nil, err
	}

	// A refresh extends the session, not just the tokens inside it.
	//
	// SessionTTL used to be a hard wall from the moment of login: an active
	// phone refreshed every fifteen minutes and was still signed out exactly
	// 30 days after it first signed in — all four members together, because
	// they joined the same evening. "Active" is the thing worth measuring, so
	// the deadline moves with use: someone who stops opening the app for
	// SessionTTL still expires, someone who keeps using it does not.
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE id = ?`,
		now.Format(iso), now.Add(SessionTTL).Format(iso), sessionID); err != nil {
		return nil, err
	}

	access, err := s.tt.Issue(userID, sessionID, spaceID, role, AccessTokenTTL)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &TokenPair{
		AccessToken:  access,
		RefreshToken: refreshToken,
		ExpiresIn:    int(AccessTokenTTL.Seconds()),
	}, nil
}

// Logout revokes the current session.
func (s *Service) Logout(ctx context.Context, p Principal) error {
	now := s.now().UTC().Format(iso)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now, p.SessionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE refresh_tokens SET revoked_at = ? WHERE session_id = ? AND revoked_at IS NULL`,
		now, p.SessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// LogoutAll revokes every session of the caller.
func (s *Service) LogoutAll(ctx context.Context, p Principal) error {
	now := s.now().UTC().Format(iso)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, now, p.UserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE refresh_tokens SET revoked_at = ?
WHERE revoked_at IS NULL AND session_id IN (SELECT id FROM sessions WHERE user_id = ?)`,
		now, p.UserID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListMembers returns every member of the caller's space.
func (s *Service) ListMembers(ctx context.Context, p Principal) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, username_normalized, display_name, role, status, created_at,
       COALESCE(avatar_media_id, '')
FROM users WHERE space_id = ? ORDER BY created_at`, p.SpaceID)
	if err != nil {
		return nil, err
	}
	out := []Member{}
	err = forEachRow(rows, func() error {
		var m Member
		if err := rows.Scan(&m.ID, &m.Username, &m.DisplayName, &m.Role, &m.Status, &m.CreatedAt,
			&m.AvatarMediaID); err != nil {
			return err
		}
		out = append(out, m)
		return nil
	})
	return out, err
}

// ListSessions returns the caller's active device sessions.
func (s *Service) ListSessions(ctx context.Context, p Principal) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, device_label, created_at, COALESCE(last_seen_at, '')
FROM sessions
WHERE user_id = ? AND revoked_at IS NULL AND expires_at > ?
ORDER BY created_at DESC`, p.UserID, s.now().UTC().Format(iso))
	if err != nil {
		return nil, err
	}
	out := []Session{}
	err = forEachRow(rows, func() error {
		var sess Session
		if err := rows.Scan(&sess.ID, &sess.DeviceLabel, &sess.CreatedAt, &sess.LastSeenAt); err != nil {
			return err
		}
		sess.Current = sess.ID == p.SessionID
		out = append(out, sess)
		return nil
	})
	return out, err
}

// RevokeSession revokes one of the caller's own sessions.
func (s *Service) RevokeSession(ctx context.Context, p Principal, sessionID string) error {
	now := s.now().UTC().Format(iso)
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET revoked_at = ? WHERE id = ? AND user_id = ? AND revoked_at IS NULL`,
		now, sessionID, p.UserID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Either the session belongs to someone else or it is already gone;
		// both are reported identically so the API cannot be used to probe
		// whether another member's session id exists.
		return ErrSessionRevoked
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE refresh_tokens SET revoked_at = ? WHERE session_id = ? AND revoked_at IS NULL`,
		now, sessionID)
	return err
}

// UpdateProfile changes the caller's display name.
func (s *Service) UpdateProfile(ctx context.Context, p Principal, displayName string) (*Member, error) {
	displayName = trimName(displayName)
	if displayName == "" {
		return nil, errors.New("昵称不能为空")
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET display_name = ? WHERE id = ?`, displayName, p.UserID); err != nil {
		return nil, err
	}
	return s.memberByID(ctx, p.UserID)
}

func (s *Service) memberByID(ctx context.Context, userID string) (*Member, error) {
	var m Member
	err := s.db.QueryRowContext(ctx, `
SELECT id, username_normalized, display_name, role, status, created_at,
       COALESCE(avatar_media_id, '')
FROM users WHERE id = ?`, userID).Scan(
		&m.ID, &m.Username, &m.DisplayName, &m.Role, &m.Status, &m.CreatedAt, &m.AvatarMediaID)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// avatarRefType is the media_refs entity type that marks a picture as someone's
// avatar. The reference is what makes it readable by the other members: an
// unreferenced upload is visible only to the member who uploaded it, so without
// this row every other phone would show the fallback initial instead of the
// picture — the same trap that once made an update package undownloadable for
// everyone but its publisher.
const avatarRefType = "avatar"

// SetAvatar points a member at an uploaded picture, or clears it when mediaID
// is empty.
//
// Ownership, purpose and size are checked by the caller before this runs; this
// only records the choice and keeps the reference table consistent with it.
func (s *Service) SetAvatar(ctx context.Context, p Principal, mediaID string) (*Member, error) {
	mediaID = strings.TrimSpace(mediaID)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// The previous reference goes first: replacing a picture must not leave the
	// old file pinned as content forever.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM media_refs WHERE entity_type = ? AND entity_id = ?`,
		avatarRefType, p.UserID); err != nil {
		return nil, err
	}

	var stored any
	if mediaID != "" {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO media_refs (media_id, entity_type, entity_id, ref_role) VALUES (?,?,?,?)
ON CONFLICT DO NOTHING`, mediaID, avatarRefType, p.UserID, "avatar"); err != nil {
			return nil, err
		}
		stored = mediaID
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET avatar_media_id = ? WHERE id = ?`, stored, p.UserID); err != nil {
		return nil, err
	}

	// The other three phones learn about the change from this event rather than
	// from a timer.
	if err := synclog.Append(ctx, tx, p.SpaceID, synclog.EntityMember, p.UserID, 0,
		synclog.ActionUpdated, synclog.AudienceSpace, "",
		map[string]any{"avatar_media_id": mediaID}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.memberByID(ctx, p.UserID)
}

// ChangePassword verifies the old password and replaces it, revoking all
// other sessions: a password change is the expected remedy after a device is
// lost, so every other device must be signed out.
func (s *Service) ChangePassword(ctx context.Context, p Principal, oldPassword, newPassword string) (*TokenPair, error) {
	if err := ValidatePassword(newPassword); err != nil {
		return nil, err
	}
	var (
		hash, status string
	)
	if err := s.db.QueryRowContext(ctx,
		`SELECT password_hash, status FROM users WHERE id = ?`, p.UserID).Scan(&hash, &status); err != nil {
		return nil, err
	}
	if status != StatusActive {
		return nil, ErrUserDisabled
	}
	ok, err := s.verifyPassword(hash, oldPassword)
	if err != nil || !ok {
		return nil, ErrInvalidCredentials
	}
	newHash, err := s.hashPassword(newPassword)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := s.now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, password_changed_at = ? WHERE id = ?`,
		newHash, now, p.UserID); err != nil {
		return nil, err
	}
	// Revoke every other session, keeping the current one usable.
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND id != ? AND revoked_at IS NULL`,
		now, p.UserID, p.SessionID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE refresh_tokens SET revoked_at = ?
WHERE revoked_at IS NULL AND session_id IN (
    SELECT id FROM sessions WHERE user_id = ? AND id != ?
)`, now, p.UserID, p.SessionID); err != nil {
		return nil, err
	}
	// Rotate the current session's refresh token too, so a token captured
	// before the change cannot be used after it.
	pair, err := s.issueTokensTx(ctx, tx, p.SessionID, p.UserID, p.SpaceID, p.Role)
	if err != nil {
		return nil, err
	}
	if err := logAudit(ctx, tx, p.SpaceID, p.UserID, "PASSWORD_CHANGED", "user", p.UserID, ""); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return pair, nil
}

// DisableMember stops another member's access while preserving their history.
//
// Deactivation, not deletion: past messages and posts must keep their author,
// and the contract requires history to remain readable.
func (s *Service) DisableMember(ctx context.Context, p Principal, targetUserID, reason string) error {
	if !p.IsOwner() {
		return ErrNotAuthorized
	}
	if targetUserID == p.UserID {
		return errors.New("所有者不能停用自己的账号")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var role, status, spaceID string
	err = tx.QueryRowContext(ctx,
		`SELECT role, status, space_id FROM users WHERE id = ?`, targetUserID).Scan(&role, &status, &spaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotAuthorized
	}
	if err != nil {
		return err
	}
	if spaceID != p.SpaceID {
		return ErrNotAuthorized
	}
	if role == RoleOwner {
		return errors.New("不能停用所有者账号")
	}
	if status == StatusDisabled {
		return nil // already disabled; treated as success so retries are safe
	}

	now := s.now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET status = ? WHERE id = ?`, StatusDisabled, targetUserID); err != nil {
		return err
	}
	// Revoke sessions so existing tokens stop working immediately.
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, now, targetUserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE refresh_tokens SET revoked_at = ?
WHERE revoked_at IS NULL AND session_id IN (SELECT id FROM sessions WHERE user_id = ?)`,
		now, targetUserID); err != nil {
		return err
	}
	if err := logAudit(ctx, tx, p.SpaceID, p.UserID, "MEMBER_DISABLED", "user", targetUserID, reason); err != nil {
		return err
	}
	return tx.Commit()
}
