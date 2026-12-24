package auth

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"
)

type contextKey int

const sessionContextKey contextKey = iota

func WithSession(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, sessionContextKey, s)
}

func SessionFrom(ctx context.Context) *Session {
	s, _ := ctx.Value(sessionContextKey).(*Session)
	return s
}

// SetSessionCookie writes the session cookie. A ttl of zero makes it a browser-session
// cookie; pass RememberedSessionTTL for a remembered session. secure must be true on an
// HTTPS site and false on plain HTTP, where the cookie would not come back.
func SetSessionCookie(w http.ResponseWriter, token string, ttl time.Duration, secure bool) {
	c := &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
	if ttl > 0 {
		c.MaxAge = int(ttl.Seconds())
	}
	http.SetCookie(w, c)
}

// ClearSessionCookie removes the session cookie. Pass the same secure it was set with.
func ClearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

var defaultStore atomic.Pointer[Store]

// UseDefaultStore sets the process-wide sessions that UserOf asks.
func UseDefaultStore(s *Store) { defaultStore.Store(s) }

// UserOf is the account that is signed in to the admin, or nil. It is for your own routes.
func UserOf(r *http.Request) (UserModel, error) {
	s := defaultStore.Load()
	cookie, err := r.Cookie(SessionCookieName)
	if s == nil || err != nil {
		return nil, nil
	}
	sess, err := s.Get(cookie.Value)
	if errors.Is(err, ErrNoSession) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.users.ByID(r.Context(), sess.UserID)
}
