package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestConcurrentRefreshesDoNotReplaceOrRevokeDevice(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	_, pair, err := s.Login(ctx, "owner", "owner-password-123", "d")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, e := s.Refresh(ctx, pair.RefreshToken, "d")
			if e == nil && p.RefreshToken != pair.RefreshToken {
				e = errors.New("credential changed")
			}
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	p, err := s.VerifyAccessToken(ctx, pair.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	var count, used int
	if err = s.db.QueryRow(`SELECT COUNT(*),SUM(CASE WHEN used_at IS NOT NULL THEN 1 ELSE 0 END) FROM refresh_tokens WHERE session_id=?`, p.SessionID).Scan(&count, &used); err != nil {
		t.Fatal(err)
	}
	if count != 1 || used != 0 {
		t.Fatalf("refresh creates/discards credentials: rows=%d used=%d", count, used)
	}
}

func TestLegacySpentCredentialCannotRevokeCurrentDevice(t *testing.T) {
	s := newTestService(t)
	mustBootstrap(t, s)
	ctx := context.Background()
	_, old, err := s.Login(ctx, "owner", "owner-password-123", "d")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.VerifyAccessToken(ctx, old.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	current, err := randomToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err = s.db.Exec(`UPDATE refresh_tokens SET used_at=?,replaced_by='replacement' WHERE token_hash=?`, now.Format(iso), HashToken(old.RefreshToken)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO refresh_tokens(id,session_id,token_hash,expires_at) VALUES(?,?,?,?)`, uuid.NewString(), p.SessionID, HashToken(current), now.Add(RefreshTokenTTL).Format(iso)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Refresh(ctx, old.RefreshToken, "d"); !errors.Is(err, ErrTokenReused) {
		t.Fatalf("spent legacy credential accepted: %v", err)
	}
	if _, err = s.Refresh(ctx, current, "d"); err != nil {
		t.Fatal("legacy retry revoked current login:", err)
	}
}
