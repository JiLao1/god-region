package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// The command-line member operations exist for one situation: the accounts used
// to set a space up have to disappear before the people who will actually use
// it arrive. So these tests are about the two things that makes true — a hidden
// account is invisible and holds no seat, and the space stays administrable
// afterwards.

func TestHiddenMemberIsInvisibleAndHoldsNoSeat(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	invite, _, _, err := s.AdminCreateInvite(ctx, "owner", time.Hour)
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	member, tokens, err := s.Register(ctx, invite, "resident", "室友甲", "member-password-1", "test")
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	if err := s.AdminSetMemberStatus(ctx, "resident", true, false); err != nil {
		t.Fatalf("hide: %v", err)
	}

	// The row survives, so the account can be brought back.
	var status string
	if err := s.db.QueryRowContext(ctx,
		`SELECT status FROM users WHERE id = ?`, member.ID).Scan(&status); err != nil {
		t.Fatalf("the account was removed rather than hidden: %v", err)
	}
	if status != StatusDisabled {
		t.Fatalf("status = %s, want DISABLED", status)
	}

	// The app decides what to show from this list, so the hidden account must
	// be marked there as well.
	var spaceID, ownerID string
	if err := s.db.QueryRowContext(ctx, `SELECT space_id FROM users WHERE id = ?`, member.ID).Scan(&spaceID); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT id FROM users WHERE username_normalized = 'owner'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	members, err := s.ListMembers(ctx, Principal{UserID: ownerID, SpaceID: spaceID, Role: RoleOwner})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, m := range members {
		if m.ID == member.ID && m.Status != StatusDisabled {
			t.Fatalf("the hidden member is listed as %s", m.Status)
		}
	}

	// Its sessions are revoked rather than merely blocked by the status check.
	// The difference shows up later: an account that is restored must not come
	// back with the old phone still signed in.
	var live int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sessions WHERE user_id = ? AND revoked_at IS NULL`, member.ID).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if live != 0 {
		t.Fatalf("%d session(s) survived hiding", live)
	}
	if _, err := s.VerifyAccessToken(ctx, tokens.AccessToken); err == nil {
		t.Fatal("a hidden member's token was still accepted")
	}
	if _, _, err := s.Login(ctx, "resident", "member-password-1", "test"); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("a hidden member could log in: %v", err)
	}

	// Restored accounts work again, but the old phone does not: the token from
	// before the hide stays dead.
	if err := s.AdminSetMemberStatus(ctx, "resident", false, false); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := s.VerifyAccessToken(ctx, tokens.AccessToken); err == nil {
		t.Fatal("the pre-hide token works again after restoring the account")
	}
	if _, _, err := s.Login(ctx, "resident", "member-password-1", "test"); err != nil {
		t.Fatalf("a restored member could not log in: %v", err)
	}

	// The seat is free again: with the hidden account out of the count, the cap
	// can be tightened to the number of people actually using the space, and a
	// second person still fits.
	if err := s.AdminSetMemberStatus(ctx, "resident", true, false); err != nil {
		t.Fatalf("hiding again: %v", err)
	}
	if _, err := s.AdminSetMemberLimit(ctx, 2); err != nil {
		t.Fatalf("setting the limit to the active count should succeed: %v", err)
	}
	invite2, _, _, err := s.AdminCreateInvite(ctx, "owner", time.Hour)
	if err != nil {
		t.Fatalf("second invite: %v", err)
	}
	if _, _, err := s.Register(ctx, invite2, "resident2", "室友乙", "member-password-2", "test"); err != nil {
		t.Fatalf("registering into the freed seat: %v", err)
	}
}

func TestHidingTheLastOwnerNeedsAnExplicitDecision(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	err := s.AdminSetMemberStatus(ctx, "owner", true, false)
	if err == nil {
		t.Fatal("hiding the only owner was allowed without force")
	}
	if !strings.Contains(err.Error(), "-force") {
		t.Fatalf("the refusal does not say how to proceed: %v", err)
	}
	var status string
	if err := s.db.QueryRowContext(ctx,
		`SELECT status FROM users WHERE username_normalized = 'owner'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != StatusActive {
		t.Fatalf("the owner was hidden despite the refusal: %s", status)
	}

	if err := s.AdminSetMemberStatus(ctx, "owner", true, true); err != nil {
		t.Fatalf("hiding with force: %v", err)
	}
	if _, _, err := s.Login(ctx, "owner", "owner-password-123", "test"); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("the hidden owner could still log in: %v", err)
	}
}

// The whole point of hiding the owner rather than deleting it: the space can
// still be administered from the server afterwards.
func TestInvitesStillWorkWhileTheOwnerIsHidden(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	if err := s.AdminSetMemberStatus(ctx, "owner", true, true); err != nil {
		t.Fatalf("hide owner: %v", err)
	}

	code, _, _, err := s.AdminCreateInvite(ctx, "", 24*time.Hour)
	if err != nil {
		t.Fatalf("invite creation broke once the owner was hidden: %v", err)
	}
	member, _, err := s.Register(ctx, code, "newcomer", "新室友", "member-password-9", "test")
	if err != nil {
		t.Fatalf("registering with an invite made while the owner was hidden: %v", err)
	}
	if member.Role != RoleMember {
		t.Fatalf("a registration took the %s role", member.Role)
	}
}

func TestHiddenAccountComesBackComplete(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)
	if err := s.AdminSetMemberStatus(ctx, "owner", true, true); err != nil {
		t.Fatalf("hide: %v", err)
	}
	if err := s.AdminSetMemberStatus(ctx, "owner", false, true); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, _, err := s.Login(ctx, "owner", "owner-password-123", "test"); err != nil {
		t.Fatalf("a restored account could not log in: %v", err)
	}
	// Hiding an account that is already hidden is a no-op, so a retry is safe.
	if err := s.AdminSetMemberStatus(ctx, "owner", false, true); err != nil {
		t.Fatalf("second restore: %v", err)
	}
}

func TestMemberLimitGuards(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	if before, err := s.AdminSetMemberLimit(ctx, 6); err != nil || before != 4 {
		t.Fatalf("raising the limit: before=%d err=%v", before, err)
	}

	invite, _, _, err := s.AdminCreateInvite(ctx, "owner", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Register(ctx, invite, "resident", "室友甲", "member-password-1", "test"); err != nil {
		t.Fatal(err)
	}

	// Below the number of active members is refused: it would not remove
	// anyone, it would only stop the next person from joining.
	if _, err := s.AdminSetMemberLimit(ctx, 1); err == nil {
		t.Fatal("a limit below the active member count was accepted")
	}
	var current int
	if err := s.db.QueryRowContext(ctx, `SELECT member_limit FROM spaces`).Scan(&current); err != nil {
		t.Fatal(err)
	}
	if current != 6 {
		t.Fatalf("the refused change was applied anyway: %d", current)
	}

	if _, err := s.AdminSetMemberLimit(ctx, 0); err == nil {
		t.Fatal("a zero limit was accepted")
	}
	if _, err := s.AdminSetMemberLimit(ctx, 500); err == nil {
		t.Fatal("an absurd limit was accepted")
	}
}

func TestInviteHonoursTheRequestedLifetime(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	_, id, expires, err := s.AdminCreateInvite(ctx, "", 72*time.Hour)
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	want := time.Now().UTC().Add(72 * time.Hour)
	if diff := expires.Sub(want); diff > time.Minute || diff < -time.Minute {
		t.Fatalf("expiry %s is not 72 hours out", expires)
	}
	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM invites WHERE id = ?`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, expires.Format("2006-01-02T15:04")) {
		t.Fatalf("stored expiry %s does not match the returned %s", stored, expires)
	}

	// A missing lifetime falls back to the default rather than never expiring.
	_, id2, shortExpires, err := s.AdminCreateInvite(ctx, "", 0)
	if err != nil {
		t.Fatalf("default invite: %v", err)
	}
	var storedShort string
	if err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM invites WHERE id = ?`, id2).Scan(&storedShort); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(storedShort, shortExpires.Format("2006-01-02T15:04")) {
		t.Fatalf("default invite expiry mismatch: %s vs %s", storedShort, shortExpires)
	}
}

// Renaming is the one identity change that is possible: the username is the
// login identifier, so it has to survive untouched, and the person must be able
// to sign in and see the new name afterwards.
func TestAdminRenameKeepsTheLoginName(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	invite, _, _, err := s.AdminCreateInvite(ctx, "owner", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	member, _, err := s.Register(ctx, invite, "resident", "室友甲", "member-password-1", "test")
	if err != nil {
		t.Fatal(err)
	}

	before, err := s.AdminSetNickname(ctx, "resident", "  小明  ")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if before != "室友甲" {
		t.Fatalf("reported previous name %q", before)
	}

	// The stored name is trimmed, and the login name is unchanged.
	var display, username string
	if err := s.db.QueryRowContext(ctx,
		`SELECT display_name, username_normalized FROM users WHERE id = ?`, member.ID).
		Scan(&display, &username); err != nil {
		t.Fatal(err)
	}
	if display != "小明" {
		t.Fatalf("stored display name %q, want 小明", display)
	}
	if username != "resident" {
		t.Fatalf("the login name changed to %q", username)
	}

	// The old credentials still work, and report the new name.
	again, _, err := s.Login(ctx, "resident", "member-password-1", "test")
	if err != nil {
		t.Fatalf("login after rename: %v", err)
	}
	if again.DisplayName != "小明" {
		t.Fatalf("login reports %q, want 小明", again.DisplayName)
	}

	// The same name twice is a no-op rather than an error, so a retry is safe.
	if _, err := s.AdminSetNickname(ctx, "resident", "小明"); err != nil {
		t.Fatalf("second rename: %v", err)
	}

	// Empty or whitespace-only names are refused: they would leave a member
	// with no name in every list.
	for _, bad := range []string{"", "   ", "\t"} {
		if _, err := s.AdminSetNickname(ctx, "resident", bad); err == nil {
			t.Fatalf("an empty nickname (%q) was accepted", bad)
		}
	}
	if _, err := s.AdminSetNickname(ctx, "nobody", "小明"); err == nil {
		t.Fatal("renaming an unknown account was accepted")
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT display_name FROM users WHERE id = ?`, member.ID).Scan(&display); err != nil {
		t.Fatal(err)
	}
	if display != "小明" {
		t.Fatalf("a refused rename changed the name anyway: %q", display)
	}
}

// A rename must reach the other phones, not just the account's own device.
func TestAdminRenameIsAnnouncedToTheSpace(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)
	invite, _, _, err := s.AdminCreateInvite(ctx, "owner", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Register(ctx, invite, "resident", "室友甲", "member-password-1", "test"); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sync_events`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdminSetNickname(ctx, "resident", "小明"); err != nil {
		t.Fatal(err)
	}
	var after int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sync_events`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after <= before {
		t.Fatal("the rename emitted no sync event, so other phones would keep the old name")
	}
	// The event names the member, so a client can tell what changed.
	var entity, payload string
	if err := s.db.QueryRowContext(ctx, `
SELECT entity_type, payload_json FROM sync_events ORDER BY event_id DESC LIMIT 1`).
		Scan(&entity, &payload); err != nil {
		t.Fatal(err)
	}
	if entity != "member" || !strings.Contains(payload, "小明") {
		t.Fatalf("the event is %s / %s", entity, payload)
	}
}

// A session must stay alive while it is being used.
//
// The first version had a hard 30-day deadline counted from login, so an active
// phone was signed out mid-conversation exactly a month after it first signed
// in — which is what happened to all four members at once. Refreshing now moves
// the deadline, so only an unused session expires.
func TestRefreshingExtendsTheSession(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	_, pair, err := s.Login(ctx, "owner", "owner-password-123", "test")
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	sessionID, err := s.sessionIDFor(ctx, pair.AccessToken)
	if err != nil {
		t.Fatalf("session lookup: %v", err)
	}

	// Push the deadline close, the way a month of use does, then refresh.
	near := time.Now().UTC().Add(time.Hour).Format(iso)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET expires_at = ? WHERE id = ?`, near, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(ctx, pair.RefreshToken, "test"); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	var after string
	if err := s.db.QueryRowContext(ctx,
		`SELECT expires_at FROM sessions WHERE id = ?`, sessionID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	moved, err := time.Parse(iso, after)
	if err != nil {
		t.Fatalf("parse %q: %v", after, err)
	}
	want := time.Now().UTC().Add(SessionTTL)
	if diff := moved.Sub(want); diff > time.Minute || diff < -time.Minute {
		t.Fatalf("expiry moved to %s, want about %s", moved, want)
	}
}

// The expiry check still has to work, even though the default lifetime is now
// ten years: it is what rejects a row whose deadline has passed — after the
// lifetime is deliberately shortened, or when a stale session is restored from
// a backup.
func TestUnusedSessionStillExpires(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	_, pair, err := s.Login(ctx, "owner", "owner-password-123", "test")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	sessionID, err := s.sessionIDFor(ctx, pair.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().UTC().Add(-time.Minute).Format(iso)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET expires_at = ? WHERE id = ?`, expired, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(ctx, pair.RefreshToken, "test"); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("an expired session was refreshed: %v", err)
	}
}

// A device must not be signed out for being away.
//
// The space was locked out once by a 30-day deadline; the owner's decision is
// that the app never logs anyone out on a timer. This pins that decision, so a
// later "security" change cannot quietly bring the monthly sign-out back.
func TestSessionsDoNotExpireInPractice(t *testing.T) {
	ctx := context.Background()
	s := newTestService(t)
	mustBootstrap(t, s)

	_, pair, err := s.Login(ctx, "owner", "owner-password-123", "test")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	sessionID, err := s.sessionIDFor(ctx, pair.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	var expires string
	if err := s.db.QueryRowContext(ctx,
		`SELECT expires_at FROM sessions WHERE id = ?`, sessionID).Scan(&expires); err != nil {
		t.Fatal(err)
	}
	deadline, err := time.Parse(iso, expires)
	if err != nil {
		t.Fatalf("parse %q: %v", expires, err)
	}
	if left := time.Until(deadline); left < 5*365*24*time.Hour {
		t.Fatalf("a fresh session expires in %s; the app must not log people out on a timer", left.Round(time.Hour))
	}
}
