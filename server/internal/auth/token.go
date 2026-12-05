package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Token lifetimes. Access tokens are short-lived because a revoked session
// must stop working quickly; refresh tokens carry the long-lived trust.
const (
	AccessTokenTTL = 15 * time.Minute
	// RefreshTokenTTL is effectively "does not expire".
	//
	// It used to be 30 days, and the whole space was signed out on the day that
	// month ran out — four people who had used the app daily, none of whom
	// remembered the password they set a month earlier. A session now ends only
	// when someone ends it: signing out, changing the password, disabling the
	// account, or revoking that device session. The owner explicitly accepted
	// this trade-off ("losing a phone will not happen"); if one is lost, the
	// session is revoked from the server in one command.
	RefreshTokenTTL = 10 * 365 * 24 * time.Hour
	// SessionTTL bounds how long a device stays signed in without refreshing.
	// It matches the refresh token, and every refresh moves it forward, so an
	// active device never reaches it.
	SessionTTL = RefreshTokenTTL
	// MaxSessionsPerUser matches the contract's three-device cap.
	MaxSessionsPerUser = 3
)

// InviteTTL is the default validity of a generated invite code.
const InviteTTL = 48 * time.Hour

var (
	ErrTokenInvalid = errors.New("令牌无效或已过期")
	ErrTokenReused  = errors.New("该旧登录凭据已被替换")
)

// randomToken returns a URL-safe token with 256 bits of entropy.
//
// Tokens are generated from a cryptographic source and stored only as SHA-256
// digests. A plain hash is appropriate here (unlike for passwords) because the
// input is already high-entropy and unguessable, so there is nothing for an
// attacker to brute-force from the digest.
func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashToken returns the hex-encoded SHA-256 digest used for storage lookups.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewInviteCode returns a human-transcribable invite code and its digest.
//
// The alphabet omits characters that are easily confused when read aloud or
// retyped (0/O, 1/I/L), because these codes get passed between housemates by
// message rather than pasted.
func NewInviteCode() (string, string, error) {
	const alphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	const groups, groupLen = 4, 4

	buf := make([]byte, groups*groupLen)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate invite code: %w", err)
	}
	out := make([]rune, 0, groups*groupLen+groups-1)
	for i, b := range buf {
		if i > 0 && i%groupLen == 0 {
			out = append(out, '-')
		}
		out = append(out, rune(alphabet[int(b)%len(alphabet)]))
	}
	code := string(out)
	// Hash the normalised form, not the dashed display form: redemption
	// normalises whatever the user typed, so both sides must hash the same
	// canonical string.
	return code, HashToken(NormalizeInviteCode(code)), nil
}

// NormalizeInviteCode strips separators and case so a code retyped from a
// message still matches.
func NormalizeInviteCode(code string) string {
	out := make([]rune, 0, len(code))
	for _, r := range code {
		switch r {
		case '-', ' ', '\t', '\n', '\r':
			continue
		}
		if r >= 'a' && r <= 'z' {
			r = r - 'a' + 'A'
		}
		out = append(out, r)
	}
	return string(out)
}

// NormalizeUsername canonicalises a username for uniqueness checks and lookup.
func NormalizeUsername(name string) string {
	out := make([]rune, 0, len(name))
	for _, r := range name {
		switch r {
		case ' ', '\t', '\n', '\r':
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r = r - 'A' + 'a'
		}
		out = append(out, r)
	}
	return string(out)
}
