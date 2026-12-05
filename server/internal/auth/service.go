package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Domain errors. Handlers map these to HTTP status codes; business rules live
// here rather than in the transport layer.
var (
	ErrInvalidCredentials = errors.New("用户名或密码不正确")
	ErrInviteInvalid      = errors.New("邀请码无效、已过期或已被使用")
	ErrSpaceFull          = errors.New("成员名额已满")
	ErrUsernameTaken      = errors.New("用户名已被占用")
	ErrSessionRevoked     = errors.New("会话已被撤销")
	ErrSessionLimit       = errors.New("活跃会话数已达上限")
	ErrNotAuthorized      = errors.New("没有执行该操作的权限")
	ErrUserDisabled       = errors.New("账号已被停用")
	ErrAlreadySetup       = errors.New("空间已完成初始化")
	ErrNotSetup           = errors.New("空间尚未初始化")
	ErrUsernameRequired   = errors.New("用户名不能为空")
)

// Role and status values mirror the schema CHECK constraints.
const (
	RoleOwner  = "OWNER"
	RoleMember = "MEMBER"

	StatusActive   = "ACTIVE"
	StatusDisabled = "DISABLED"
)

// Principal is the authenticated caller for a request.
type Principal struct {
	UserID      string
	SpaceID     string
	DisplayName string
	Role        string
	SessionID   string
}

// IsOwner reports whether the caller owns the space.
func (p Principal) IsOwner() bool { return p.Role == RoleOwner }

// Member is the public view of a user. Password material never appears here.
type Member struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
	// AvatarMediaID is empty for a member who has not chosen a picture, which
	// is what tells the client to draw an initial instead of fetching one.
	AvatarMediaID string `json:"avatar_media_id,omitempty"`
}

// Session is the public view of a device session.
type Session struct {
	ID          string `json:"id"`
	DeviceLabel string `json:"device_label"`
	CreatedAt   string `json:"created_at"`
	LastSeenAt  string `json:"last_seen_at"`
	Current     bool   `json:"current"`
}

// TokenPair is what login and refresh return.
type TokenPair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

// Service holds the auth use cases.
type Service struct {
	db   *sql.DB
	tt   TokenIssuer
	sem  chan struct{} // caps concurrent Argon2 work
	now  func() time.Time
}

// TokenIssuer signs and verifies access tokens.
type TokenIssuer interface {
	Issue(userID, sessionID, spaceID, role string, ttl time.Duration) (string, error)
	Verify(token string) (*jwt.RegisteredClaims, map[string]string, error)
}

// hmacIssuer is the production TokenIssuer.
type hmacIssuer struct {
	secret []byte
}

// NewService builds the auth service. hashConcurrency bounds simultaneous
// Argon2 computations: the deployment host has limited memory and also serves
// unrelated workloads, so unbounded parallel logins must not be able to
// exhaust it.
func NewService(db *sql.DB, issuer TokenIssuer, hashConcurrency int) *Service {
	if hashConcurrency < 1 {
		hashConcurrency = 1
	}
	return &Service{
		db:  db,
		tt:  issuer,
		sem: make(chan struct{}, hashConcurrency),
		now: time.Now,
	}
}

// NewHMACIssuer creates the JWT issuer used for access tokens.
func NewHMACIssuer(secret []byte) TokenIssuer { return &hmacIssuer{secret: secret} }

func (i *hmacIssuer) Issue(userID, sessionID, spaceID, role string, ttl time.Duration) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{
		"sub":      userID,
		"sid":      sessionID,
		"space_id": spaceID,
		"role":     role,
		"iat":      now.Unix(),
		"exp":      now.Add(ttl).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(i.secret)
}

func (i *hmacIssuer) Verify(token string) (*jwt.RegisteredClaims, map[string]string, error) {
	parsed, err := jwt.Parse(token, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return i.secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !parsed.Valid {
		return nil, nil, ErrTokenInvalid
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return nil, nil, ErrTokenInvalid
	}
	reg, err := claims.GetAudience()
	_ = reg
	if err != nil {
		return nil, nil, ErrTokenInvalid
	}

	extra := map[string]string{}
	for _, k := range []string{"sid", "space_id", "role"} {
		if v, ok := claims[k].(string); ok {
			extra[k] = v
		}
	}
	sub, _ := claims.GetSubject()
	exp, _ := claims.GetExpirationTime()
	iat, _ := claims.GetIssuedAt()
	rc := &jwt.RegisteredClaims{Subject: sub}
	if exp != nil {
		rc.ExpiresAt = exp
	}
	if iat != nil {
		rc.IssuedAt = iat
	}
	return rc, extra, nil
}

func (s *Service) hashPassword(password string) (string, error) {
	s.sem <- struct{}{}
	defer func() { <-s.sem }()
	return HashPassword(password)
}

func (s *Service) verifyPassword(encoded, password string) (bool, error) {
	s.sem <- struct{}{}
	defer func() { <-s.sem }()
	return VerifyPassword(encoded, password)
}

const iso = "2006-01-02T15:04:05.000Z"

// decoyHash is verified when a username does not exist so that a failed login
// costs the same work whether or not the account is real. Without this, login
// latency reveals which usernames are registered.
var decoyHash string

func init() {
	h, err := hashWith("decoy-password-for-timing-equalisation", DefaultArgonParams)
	if err != nil {
		panic(err)
	}
	decoyHash = h
}

// forEachRow is a small helper that keeps row iteration error handling terse.
func forEachRow(rows *sql.Rows, fn func() error) error {
	defer rows.Close()
	for rows.Next() {
		if err := fn(); err != nil {
			return err
		}
	}
	return rows.Err()
}

// logAudit records an administrative action. Message bodies and credentials
// must never be passed here.
func logAudit(ctx context.Context, tx execer, spaceID, actorID, action, targetType, targetID, details string) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO audit_logs (id, space_id, actor_id, action, target_type, target_id, details, created_at)
VALUES (?,?,?,?,?,?,?,?)`,
		uuid.NewString(), spaceID, nullable(actorID), action, targetType, targetID, details,
		time.Now().UTC().Format(iso))
	return err
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// trimName normalises a display name for storage.
func trimName(s string) string { return strings.TrimSpace(s) }
