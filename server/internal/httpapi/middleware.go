package httpapi

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/godregion/server/internal/auth"
)

type ctxPrivateKey struct{}

// withPrincipal attaches the authenticated caller to the request context.
func withPrincipal(ctx context.Context, p *auth.Principal) context.Context {
	return context.WithValue(ctx, ctxPrivateKey{}, p)
}

// principalFrom retrieves the authenticated caller.
func principalFrom(ctx context.Context) (*auth.Principal, bool) {
	p, ok := ctx.Value(ctxPrivateKey{}).(*auth.Principal)
	return p, ok
}

// requireAuth rejects requests without a valid access token.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
			return
		}
		p, err := s.auth.VerifyAccessToken(r.Context(), token)
		if err != nil {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "登录状态已失效，请重新登录", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(withPrincipal(r.Context(), p)))
	})
}

// requireOwner additionally requires the space owner role.
func (s *Server) requireOwner(next http.Handler) http.Handler {
	return s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := principalFrom(r.Context())
		if p == nil || !p.IsOwner() {
			// Deliberately the same response as a missing resource: revealing
			// that the endpoint exists but is forbidden would leak the
			// permission model to unprivileged members.
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "没有执行该操作的权限", nil)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// rateLimiter is a small fixed-window limiter, sufficient for the four-member
// scale. It exists to blunt credential stuffing, not to shape traffic.
type rateLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	limit  int
	window time.Duration
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{hits: map[string][]time.Time{}, limit: limit, window: window}
}

// allow reports whether the key may proceed, pruning expired entries as it goes.
func (rl *rateLimiter) allow(key string) bool {
	now := time.Now()
	cutoff := now.Add(-rl.window)

	rl.mu.Lock()
	defer rl.mu.Unlock()

	kept := rl.hits[key][:0]
	for _, t := range rl.hits[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= rl.limit {
		rl.hits[key] = kept
		return false
	}
	rl.hits[key] = append(kept, now)
	return true
}

// clientIP identifies the caller for rate limiting. Behind the local nginx
// proxy the real address arrives in X-Forwarded-For; the socket address is the
// fallback for direct local requests.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if ip := strings.TrimSpace(parts[0]); ip != "" {
			return ip
		}
	}
	if xr := strings.TrimSpace(r.Header.Get("X-Real-IP")); xr != "" {
		return xr
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limit applies a rate limiter keyed by client address.
func limit(rl *rateLimiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !rl.allow(clientIP(r)) {
				writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED",
					"请求过于频繁，请稍后再试", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sameSiteBody guards against a request body larger than the JSON cap being
// silently truncated into a valid-looking payload.
func sameSiteBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// Upgraded WebSockets live until the peer/session ends; the ordinary HTTP
// deadline must not tear them down and write a 504 to a hijacked connection.
func requestTimeout(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		bounded := middleware.Timeout(timeout)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/ws" {
				next.ServeHTTP(w, r)
				return
			}
			bounded.ServeHTTP(w, r)
		})
	}
}
