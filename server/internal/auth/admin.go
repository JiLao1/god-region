package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	synclog "github.com/godregion/server/internal/sync"
)

// AdminResetPassword sets a new password from the server-side admin command.
//
// This is the documented recovery path: there is no email or SMS reset, so the
// owner recovers access over SSH. Every session of that account is revoked,
// since a reset usually follows a suspected compromise.
func (s *Service) AdminResetPassword(ctx context.Context, username, newPassword string) error {
	username = NormalizeUsername(username)
	if username == "" {
		return ErrUsernameRequired
	}
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	hash, err := s.hashPassword(newPassword)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var userID, spaceID string
	err = tx.QueryRowContext(ctx,
		`SELECT id, space_id FROM users WHERE username_normalized = ?`, username).Scan(&userID, &spaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("找不到用户名 %q", username)
	}
	if err != nil {
		return err
	}

	now := time.Now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, password_changed_at = ?, status = ? WHERE id = ?`,
		hash, now, StatusActive, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, now, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE refresh_tokens SET revoked_at = ?
WHERE revoked_at IS NULL AND session_id IN (SELECT id FROM sessions WHERE user_id = ?)`,
		now, userID); err != nil {
		return err
	}
	if err := logAudit(ctx, tx, spaceID, userID, "PASSWORD_RESET_BY_ADMIN", "user", userID, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// AdminCreateInvite issues an invite without an HTTP caller, for the case where
// the owner is setting the space up from the server.
func (s *Service) AdminCreateInvite(ctx context.Context, ownerUsername string, ttl time.Duration) (string, string, time.Time, error) {
	ownerUsername = NormalizeUsername(ownerUsername)
	if ttl <= 0 {
		ttl = InviteTTL
	}

	var ownerID, spaceID, role, status string
	q := `SELECT id, space_id, role, status FROM users WHERE username_normalized = ?`
	err := s.db.QueryRowContext(ctx, q, ownerUsername).Scan(&ownerID, &spaceID, &role, &status)
	if errors.Is(err, sql.ErrNoRows) {
		// Fall back to the space's owner so a setup can proceed without
		// remembering which username was used.
		err = s.db.QueryRowContext(ctx,
			`SELECT id, space_id, role, status FROM users WHERE role = ? LIMIT 1`,
			RoleOwner).Scan(&ownerID, &spaceID, &role, &status)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", time.Time{}, ErrNotSetup
	}
	if err != nil {
		return "", "", time.Time{}, err
	}
	if role != RoleOwner {
		return "", "", time.Time{}, fmt.Errorf("%w: 只有所有者可以创建邀请码", ErrNotAuthorized)
	}

	code, digest, err := NewInviteCode()
	if err != nil {
		return "", "", time.Time{}, err
	}
	expiresAt := time.Now().UTC().Add(ttl)
	id := uuid.NewString()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO invites (id, space_id, code_hash, created_by, expires_at, created_at)
VALUES (?,?,?,?,?,?)`,
		id, spaceID, digest, ownerID,
		expiresAt.Format(iso), time.Now().UTC().Format(iso)); err != nil {
		return "", "", time.Time{}, err
	}
	if err := logAudit(ctx, tx, spaceID, ownerID, "INVITE_CREATED", "invite", id, "命令行创建"); err != nil {
		return "", "", time.Time{}, err
	}
	if err := tx.Commit(); err != nil {
		return "", "", time.Time{}, err
	}
	return code, id, expiresAt, nil
}

// AdminSetMemberStatus hides or restores an account from the server-side
// command.
//
// Hiding is the command-line counterpart of the in-app 停用: the account stops
// occupying a seat and disappears from every member list the app builds, while
// its row and its history stay behind. Three consequences are deliberate:
//
//   - Invite creation keeps working, because the command resolves the space's
//     owner by role and never checks whether that owner can log in.
//   - The owner can be hidden, which the in-app route refuses. Handing a space
//     over to new members means hiding the accounts used to set it up, and the
//     owner is usually one of them.
//   - Recovery is one command: AdminSetMemberStatus(with hide=false) or
//     AdminResetPassword, which reactivates the row as a side effect.
//
// allowLastOwner exists so that hiding the last owner is a decision rather than
// a slip: it costs in-app administration until someone restores it.
func (s *Service) AdminSetMemberStatus(ctx context.Context, username string, hide, allowLastOwner bool) error {
	username = NormalizeUsername(username)
	if username == "" {
		return ErrUsernameRequired
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var id, spaceID, role, status string
	err = tx.QueryRowContext(ctx,
		`SELECT id, space_id, role, status FROM users WHERE username_normalized = ?`, username).
		Scan(&id, &spaceID, &role, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("找不到用户名 %q", username)
	}
	if err != nil {
		return err
	}

	want := StatusActive
	if hide {
		want = StatusDisabled
	}
	if status == want {
		// Already in the requested state: report success so a retry is safe.
		return nil
	}

	if hide && role == RoleOwner {
		var activeOwners int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM users WHERE space_id = ? AND role = ? AND status = ?`,
			spaceID, RoleOwner, StatusActive).Scan(&activeOwners); err != nil {
			return err
		}
		if activeOwners <= 1 && !allowLastOwner {
			return fmt.Errorf("这是空间最后一个可登录的所有者账号；" +
				"隐藏后将无法在应用内发邀请码、建学期或停用成员。" +
				"确实要隐藏请加 -force，恢复用 enable-member 或 reset-password")
		}
	}

	now := time.Now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET status = ? WHERE id = ?`, want, id); err != nil {
		return err
	}
	if hide {
		// Sessions are revoked in the same transaction so the account stops
		// working immediately rather than when its access token expires.
		if _, err := tx.ExecContext(ctx,
			`UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, now, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE refresh_tokens SET revoked_at = ?
WHERE revoked_at IS NULL AND session_id IN (SELECT id FROM sessions WHERE user_id = ?)`,
			now, id); err != nil {
			return err
		}
	}

	action := "MEMBER_ENABLED_BY_ADMIN"
	if hide {
		action = "MEMBER_DISABLED_BY_ADMIN"
	}
	if err := logAudit(ctx, tx, spaceID, "", action, "user", id, "命令行操作"); err != nil {
		return err
	}
	return tx.Commit()
}

// AdminSetMemberLimit changes how many active members the space admits.
//
// The limit only ever counts ACTIVE members, so hidden accounts do not hold
// seats. A limit below the current active count is refused: it would not remove
// anyone, it would only block the next person from joining, which is never what
// the caller meant.
func (s *Service) AdminSetMemberLimit(ctx context.Context, limit int) (before int, err error) {
	if limit < 1 || limit > 64 {
		return 0, fmt.Errorf("上限必须在 1 到 64 之间")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var spaceID string
	if err := tx.QueryRowContext(ctx,
		`SELECT id, member_limit FROM spaces ORDER BY created_at LIMIT 1`).
		Scan(&spaceID, &before); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotSetup
		}
		return 0, err
	}
	var active int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE space_id = ? AND status = ?`, spaceID, StatusActive).
		Scan(&active); err != nil {
		return 0, err
	}
	if limit < active {
		return before, fmt.Errorf("当前有 %d 个启用中的成员，上限不能低于这个数", active)
	}
	if limit == before {
		return before, nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE spaces SET member_limit = ? WHERE id = ?`, limit, spaceID); err != nil {
		return before, err
	}
	if err := logAudit(ctx, tx, spaceID, "", "MEMBER_LIMIT_CHANGED", "space", spaceID,
		fmt.Sprintf("%d -> %d（命令行操作）", before, limit)); err != nil {
		return before, err
	}
	return before, tx.Commit()
}

// AdminSetNickname changes a member's display name from the server-side
// command.
//
// The nickname is the only part of an identity that can be changed: the
// username is the login identifier, so renaming that would mean a different
// account. The rule applied here is deliberately the same one a member gets
// from the app's own profile update — non-empty after trimming — so the
// command is not a second, looser policy surface.
func (s *Service) AdminSetNickname(ctx context.Context, username, nickname string) (before string, err error) {
	username = NormalizeUsername(username)
	if username == "" {
		return "", ErrUsernameRequired
	}
	nickname = trimName(nickname)
	if nickname == "" {
		return "", errors.New("昵称不能为空")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var id, spaceID string
	err = tx.QueryRowContext(ctx,
		`SELECT id, space_id, display_name FROM users WHERE username_normalized = ?`, username).
		Scan(&id, &spaceID, &before)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("找不到用户名 %q", username)
	}
	if err != nil {
		return "", err
	}
	if before == nickname {
		// Already what was asked for: report success so a retry is safe.
		return before, nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET display_name = ? WHERE id = ?`, nickname, id); err != nil {
		return before, err
	}
	// The other three phones learn about the new name from this event.
	if err := synclog.Append(ctx, tx, spaceID, synclog.EntityMember, id, 0,
		synclog.ActionUpdated, synclog.AudienceSpace, "",
		map[string]any{"display_name": nickname}); err != nil {
		return before, err
	}
	if err := logAudit(ctx, tx, spaceID, "", "MEMBER_RENAMED_BY_ADMIN", "user", id,
		fmt.Sprintf("%s -> %s（命令行操作）", before, nickname)); err != nil {
		return before, err
	}
	return before, tx.Commit()
}
