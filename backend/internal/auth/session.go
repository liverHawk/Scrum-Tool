package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
	"jira/backend/internal/db"
)

const (
	CookieName = "jira_session"
	SessionTTL = 30 * 24 * time.Hour
	tokenBytes = 32
	timeLayout = time.RFC3339
)

type ctxKey struct{}

// UserFromContext returns the authenticated user injected by the interceptor.
func UserFromContext(ctx context.Context) (*jirav1.User, bool) {
	u, ok := ctx.Value(ctxKey{}).(*jirav1.User)
	return u, ok
}

// MustUser returns the authenticated user or a CodeUnauthenticated error.
func MustUser(ctx context.Context) (*jirav1.User, error) {
	u, ok := UserFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	return u, nil
}

// TokenFromHeader extracts a session token from the Authorization Bearer header or the session cookie.
func TokenFromHeader(h http.Header) string {
	if a := h.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(a, "Bearer "))
	}
	r := http.Request{Header: h}
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

// CreateSession stores a new session for the user and returns its token.
func CreateSession(ctx context.Context, s *db.Store, userID string) (string, time.Time, error) {
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	token := hex.EncodeToString(buf)
	now := time.Now().UTC()
	expires := now.Add(SessionTTL)
	_, err := s.Exec(ctx,
		`INSERT INTO sessions (id, user_id, token, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		uuid.NewString(), userID, token, expires.Format(timeLayout), now.Format(timeLayout))
	if err != nil {
		return "", time.Time{}, err
	}
	// Expired rows are otherwise only removed when their token is presented again, which an abandoned
	// browser never does. Sweeping on sign-in keeps the table bounded. Both sides are fixed-width UTC
	// RFC 3339, so the string comparison is chronological. Best effort: a failure doesn't block sign-in.
	_, _ = s.Exec(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now.Format(timeLayout))
	return token, expires, nil
}

// DeleteSession removes the session with the given token.
func DeleteSession(ctx context.Context, s *db.Store, token string) error {
	_, err := s.Exec(ctx, `DELETE FROM sessions WHERE token = ?`, token)
	return err
}

// CookieHeader builds a Set-Cookie value for the session token. A zero expiry clears the cookie.
func CookieHeader(token string, expires time.Time, secure bool) string {
	c := http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
	if expires.IsZero() {
		c.MaxAge = -1
	} else {
		c.Expires = expires
	}
	return c.String()
}

// LookupUser resolves a session token to a user. Expired sessions are removed.
func LookupUser(ctx context.Context, s *db.Store, token string) (*jirav1.User, error) {
	var u jirav1.User
	var expires string
	err := s.QueryRow(ctx, `
		SELECT u.id, u.email, u.name, u.avatar_url, u.created_at, se.expires_at
		FROM sessions se JOIN users u ON u.id = se.user_id
		WHERE se.token = ?`, token).
		Scan(&u.Id, &u.Email, &u.Name, &u.AvatarUrl, &u.CreatedAt, &expires)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if t, perr := time.Parse(timeLayout, expires); perr != nil || time.Now().After(t) {
		_ = DeleteSession(ctx, s, token)
		return nil, nil
	}
	return &u, nil
}

// publicProcedures are callable without a session.
var publicProcedures = map[string]bool{
	jirav1connect.AuthServiceGetAuthConfigProcedure: true,
}

// NewInterceptor returns a unary interceptor that authenticates requests.
// Public procedures pass through; all others require a valid session. When allow is non-nil, a session
// whose user's email no longer passes it is revoked and rejected, so shrinking ALLOWED_EMAILS locks
// people out on their next request instead of when their session expires.
func NewInterceptor(s *db.Store, allow func(email string) bool) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			token := TokenFromHeader(req.Header())
			if token != "" {
				user, err := LookupUser(ctx, s, token)
				if err != nil {
					return nil, connect.NewError(connect.CodeInternal, err)
				}
				if user != nil && allow != nil && !allow(user.Email) {
					// Revoke all of the user's sessions, not just this one, so re-adding the address later
					// can't revive an old device's session.
					if _, derr := s.Exec(ctx, `DELETE FROM sessions WHERE user_id = ?`, user.Id); derr != nil {
						log.Printf("auth: revoking sessions of %s failed: %v", user.Id, derr)
					}
					user = nil
				}
				if user != nil {
					ctx = context.WithValue(ctx, ctxKey{}, user)
					ctx = context.WithValue(ctx, tokenKey{}, token)
				}
			}
			if _, ok := UserFromContext(ctx); !ok && !publicProcedures[req.Spec().Procedure] {
				return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
			}
			return next(ctx, req)
		}
	}
}

type tokenKey struct{}

// TokenFromContext returns the session token the interceptor authenticated with.
func TokenFromContext(ctx context.Context) string {
	t, _ := ctx.Value(tokenKey{}).(string)
	return t
}
