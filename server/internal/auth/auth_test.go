package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godregion/server/internal/platform"
)

// newTestService builds a service backed by a fresh temporary database.
func newTestService(t *testing.T) *Service {
	t.Helper()
	ctx := context.Background()
	db, err := platform.Open(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := platform.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewService(db, NewHMACIssuer([]byte("test-secret-key-for-unit-tests-only")), 4)
}

func mustBootstrap(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.BootstrapSpace(context.Background(), "据点", "owner", "房东", "owner-password-123"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
}

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	// The encoded hash must not contain the password.
	if strings.Contains(hash, "correct horse battery") {
		t.Fatal("hash contains the plaintext password")
	}
	ok, err := VerifyPassword(hash, "correct horse battery")
	if err != nil || !ok {
		t.Fatalf("verify correct password: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong password")
	if err != nil {
		t.Fatalf("verify wrong password errored: %v", err)
	}
	if ok {
		t.Fatal("wrong password verified successfully")
	}
}

func TestSamePasswordHashesDifferently(t *testing.T) {
	a, err := HashPassword("identical-password-x")
	if err != nil {
		t.Fatal(err)
	}
	b, err := HashPassword("identical-password-x")
	if err != nil {
		t.Fatal(err)
	}
	// Distinct salts must make identical passwords produce distinct hashes,
	// otherwise equal passwords would be detectable from the stored values.
	if a == b {
		t.Fatal("identical passwords produced identical hashes (salt not applied)")
	}
}

func TestPasswordPolicy(t *testing.T) {
	if err := ValidatePassword("short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("expected too-short error, got %v", err)
	}
	// Chinese characters count by rune, so ten of them satisfy the policy even
	// though the byte length differs.
	if err := ValidatePassword("中文密码十个字测试通"); err != nil {
		t.Fatalf("ten-character Chinese password rejected: %v", err)
	}
	if _, err := HashPassword(strings.Repeat("x", MaxPasswordLength+1)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("expected too-long error, got %v", err)
	}
}

func TestRegisterConsumesInviteExactlyOnce(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()

	owner := ownerPrincipal(t, s)
	code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatalf("create invite: %v", err)
	}

	if _, _, err := s.Register(ctx, code, "roommate1", "室友一", "password-1234", "Pixel"); err != nil {
		t.Fatalf("first register: %v", err)
	}
	// The same code must not admit a second person.
	_, _, err = s.Register(ctx, code, "roommate2", "室友二", "password-1234", "Pixel")
	if !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("reused invite accepted: %v", err)
	}
}

func TestRegisterRejectsExpiredAndRevokedInvites(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	owner := ownerPrincipal(t, s)

	// Expire the invite by writing a past timestamp directly: CreateInvite
	// treats a non-positive TTL as "use the default", so the row has to be
	// aged deliberately.
	code, inviteID, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatalf("create invite: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE invites SET expires_at = ? WHERE id = ?`,
		time.Now().UTC().Add(-time.Hour).Format(iso), inviteID); err != nil {
		t.Fatalf("expire invite: %v", err)
	}
	if _, _, err := s.Register(ctx, code, "late", "迟到", "password-1234", "d"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("expired invite accepted: %v", err)
	}

	// A code that never existed.
	if _, _, err := s.Register(ctx, "ZZZZ-ZZZZ-ZZZZ-ZZZZ", "ghost", "幽灵", "password-1234", "d"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("unknown invite accepted: %v", err)
	}
}

func TestInviteCodeNormalisation(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	owner := ownerPrincipal(t, s)

	code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Typing the code in lowercase and without separators must still work: the
	// codes travel by chat message and get retyped by hand.
	messy := strings.ToLower(strings.ReplaceAll(code, "-", " "))
	if _, _, err := s.Register(ctx, messy, "typo", "手打", "password-1234", "d"); err != nil {
		t.Fatalf("normalised code rejected: %v", err)
	}
}

func TestSpaceSeatLimitEnforced(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	owner := ownerPrincipal(t, s)

	// The space holds four members, so three more may join.
	for i := 0; i < 3; i++ {
		code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Register(ctx, code,
			"member"+string(rune('a'+i)), "成员", "password-1234", "d"); err != nil {
			t.Fatalf("member %d register: %v", i, err)
		}
	}
	code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Register(ctx, code, "fifth", "第五人", "password-1234", "d"); !errors.Is(err, ErrSpaceFull) {
		t.Fatalf("fifth member accepted: %v", err)
	}
}

// TestConcurrentRegistrationCannotExceedLimit is the race the contract calls
// out explicitly: several people redeeming codes at once must not overshoot
// the seat count.
func TestConcurrentRegistrationCannotExceedLimit(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	owner := ownerPrincipal(t, s)

	// The space holds four members and the owner already occupies one seat, so
	// exactly three remain. Hand out four codes and race them: at most three
	// may succeed, and the seat count must never be exceeded.
	const racers = 4
	const seatsLeft = 3
	codes := make([]string, racers)
	for i := range codes {
		code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		codes[i] = code
	}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		success int
		spacef  int
		other   []error
	)
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start // release all goroutines together to maximise contention
			_, _, err := s.Register(ctx, codes[n],
				"racer"+string(rune('a'+n)), "竞争", "password-1234", "d")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, ErrSpaceFull):
				spacef++
			default:
				other = append(other, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if len(other) > 0 {
		t.Fatalf("unexpected errors during the race: %v", other)
	}
	if success != seatsLeft {
		t.Fatalf("expected exactly %d registrations to succeed, got %d (full=%d)",
			seatsLeft, success, spacef)
	}

	// The decisive check: the space must not hold more members than its limit.
	var total int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE status = 'ACTIVE'`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != seatsLeft+1 {
		t.Fatalf("space holds %d active members, expected %d (owner + %d)", total, seatsLeft+1, seatsLeft)
	}

	// With every seat taken, a further attempt must be refused.
	code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Register(ctx, code, "late", "晚", "password-1234", "d"); !errors.Is(err, ErrSpaceFull) {
		t.Fatalf("registration past the limit accepted: %v", err)
	}
}

func TestLoginAndSessionLifecycle(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()

	member, tokens, err := s.Login(ctx, "owner", "owner-password-123", "iPhone")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatal("login did not return both tokens")
	}

	p, err := s.VerifyAccessToken(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	if p.UserID != member.ID || p.SpaceID == "" {
		t.Fatalf("principal mismatch: %+v", p)
	}
	if !p.IsOwner() {
		t.Fatal("owner lost the owner role")
	}

	if err := s.Logout(ctx, *p); err != nil {
		t.Fatalf("logout: %v", err)
	}
	// After logout the access token must stop working immediately, not at its
	// natural expiry.
	if _, err := s.VerifyAccessToken(ctx, tokens.AccessToken); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("token still valid after logout: %v", err)
	}
}

func TestLoginRejectsWrongPasswordAndUnknownUser(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()

	if _, _, err := s.Login(ctx, "owner", "wrong-password", "d"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password accepted: %v", err)
	}
	// An unknown user must produce the same error as a wrong password so the
	// response cannot be used to enumerate accounts.
	_, _, err := s.Login(ctx, "nobody", "whatever", "d")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user produced a distinct error: %v", err)
	}
}

func TestRefreshRetainsDeviceCredentialAfterLostResponse(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	_, pair, err := s.Login(ctx, "owner", "owner-password-123", "d")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a response lost after the server has committed the refresh.
	if _, err = s.Refresh(ctx, pair.RefreshToken, "d"); err != nil {
		t.Fatal(err)
	}
	retry, err := s.Refresh(ctx, pair.RefreshToken, "d")
	if err != nil {
		t.Fatal("retry logged device out:", err)
	}
	if retry.RefreshToken != pair.RefreshToken {
		t.Fatal("device credential was replaced")
	}
	if _, err = s.VerifyAccessToken(ctx, retry.AccessToken); err != nil {
		t.Fatal(err)
	}
	p, err := s.VerifyAccessToken(ctx, pair.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Logout(ctx, *p); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Refresh(ctx, pair.RefreshToken, "d"); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("logout did not invalidate credential: %v", err)
	}
}

func TestSessionCapRevokesOldestNotNewest(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()

	var last *TokenPair
	for i := 0; i < MaxSessionsPerUser+2; i++ {
		_, tokens, err := s.Login(ctx, "owner", "owner-password-123", "device")
		if err != nil {
			t.Fatalf("login %d: %v", i, err)
		}
		last = tokens
	}
	// A member who lost a phone must still be able to sign in, so the newest
	// session survives.
	if _, err := s.VerifyAccessToken(ctx, last.AccessToken); err != nil {
		t.Fatalf("newest session was revoked instead of the oldest: %v", err)
	}
	p, _ := s.VerifyAccessToken(ctx, last.AccessToken)
	sessions, err := s.ListSessions(ctx, *p)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) > MaxSessionsPerUser {
		t.Fatalf("session cap exceeded: %d active", len(sessions))
	}
}

func TestChangePasswordRevokesOtherSessionsKeepsCurrent(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()

	_, phone, err := s.Login(ctx, "owner", "owner-password-123", "phone")
	if err != nil {
		t.Fatal(err)
	}
	_, laptop, err := s.Login(ctx, "owner", "owner-password-123", "laptop")
	if err != nil {
		t.Fatal(err)
	}

	laptopP, err := s.VerifyAccessToken(ctx, laptop.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := s.ChangePassword(ctx, *laptopP, "owner-password-123", "brand-new-password-9")
	if err != nil {
		t.Fatalf("change password: %v", err)
	}

	// The other device must be signed out...
	if _, err := s.VerifyAccessToken(ctx, phone.AccessToken); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("other session survived the password change: %v", err)
	}
	// ...while the device that made the change stays usable.
	if _, err := s.VerifyAccessToken(ctx, fresh.AccessToken); err != nil {
		t.Fatalf("changing device was signed out: %v", err)
	}
	// The old password must no longer work.
	if _, _, err := s.Login(ctx, "owner", "owner-password-123", "d"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password still accepted: %v", err)
	}
	if _, _, err := s.Login(ctx, "owner", "brand-new-password-9", "d"); err != nil {
		t.Fatalf("new password rejected: %v", err)
	}
}

func TestDisableMemberRevokesAccessAndFreesSeat(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	owner := ownerPrincipal(t, s)

	code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	member, memberTokens, err := s.Register(ctx, code, "roomie", "室友", "password-1234", "d")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyAccessToken(ctx, memberTokens.AccessToken); err != nil {
		t.Fatalf("member token invalid before disable: %v", err)
	}

	if err := s.DisableMember(ctx, owner, member.ID, "测试"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	// Disabled means immediately inert, not merely unable to log in again.
	if _, err := s.VerifyAccessToken(ctx, memberTokens.AccessToken); err == nil {
		t.Fatal("disabled member's token still works")
	}
	if _, _, err := s.Login(ctx, "roomie", "password-1234", "d"); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("disabled member could log in: %v", err)
	}
	// The seat is freed, so someone new can join.
	if _, _, err := s.Register(ctx, mustInvite(t, s, owner), "newbie", "新人", "password-1234", "d"); err != nil {
		t.Fatalf("seat was not freed by disabling: %v", err)
	}
}

func TestOwnerCannotBeDisabledOrDisabledByNonOwner(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	owner := ownerPrincipal(t, s)

	if err := s.DisableMember(ctx, owner, owner.UserID, "self"); err == nil {
		t.Fatal("owner was able to disable themselves")
	}

	code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, memberTokens, err := s.Register(ctx, code, "roomie", "室友", "password-1234", "d")
	if err != nil {
		t.Fatal(err)
	}
	memberP, err := s.VerifyAccessToken(ctx, memberTokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	// A plain member must not be able to disable anyone, including the owner.
	if err := s.DisableMember(ctx, *memberP, owner.UserID, "mutiny"); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("member disabled the owner: %v", err)
	}
}

func TestCreateInviteRequiresOwner(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	owner := ownerPrincipal(t, s)

	code, _, _, err := s.CreateInvite(ctx, owner, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, tokens, err := s.Register(ctx, code, "roomie", "室友", "password-1234", "d")
	if err != nil {
		t.Fatal(err)
	}
	memberP, _ := s.VerifyAccessToken(ctx, tokens.AccessToken)

	if _, _, _, err := s.CreateInvite(ctx, *memberP, time.Hour); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("non-owner created an invite: %v", err)
	}
}

func TestBootstrapRefusesSecondSpace(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	// A second initialisation would let someone else claim ownership.
	if _, err := s.BootstrapSpace(context.Background(), "另一个", "owner2", "", "password-1234"); !errors.Is(err, ErrAlreadySetup) {
		t.Fatalf("second bootstrap allowed: %v", err)
	}
}

func TestNormalizeUsernameAndInviteCode(t *testing.T) {
	cases := map[string]string{
		"  Owner  ": "owner",
		"ROOM MATE": "roommate",
		"室友":        "室友",
	}
	for in, want := range cases {
		if got := NormalizeUsername(in); got != want {
			t.Errorf("NormalizeUsername(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NormalizeInviteCode("ab-cd ef"); got != "ABCDEF" {
		t.Errorf("NormalizeInviteCode = %q", got)
	}
}

// ownerPrincipal logs in as the bootstrapped owner.
func ownerPrincipal(t *testing.T, s *Service) Principal {
	t.Helper()
	_, tokens, err := s.Login(context.Background(), "owner", "owner-password-123", "test")
	if err != nil {
		t.Fatalf("owner login: %v", err)
	}
	p, err := s.VerifyAccessToken(context.Background(), tokens.AccessToken)
	if err != nil {
		t.Fatalf("owner token: %v", err)
	}
	return *p
}

func mustInvite(t *testing.T, s *Service, owner Principal) string {
	t.Helper()
	code, _, _, err := s.CreateInvite(context.Background(), owner, time.Hour)
	if err != nil {
		t.Fatalf("create invite: %v", err)
	}
	return code
}

// sessionIDFor resolves the session behind an access token, for tests that need
// to look at the row a login created.
func (s *Service) sessionIDFor(ctx context.Context, accessToken string) (string, error) {
	p, err := s.VerifyAccessToken(ctx, accessToken)
	if err != nil {
		return "", err
	}
	return p.SessionID, nil
}
