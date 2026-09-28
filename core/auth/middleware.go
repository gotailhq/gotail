package auth

import (
	"context"
	"net/http"
	"time"
)

type contextKey int

const sessionContextKey contextKey = iota

// WithSession returns a context carrying the signed-in session. Middleware that
// authenticates a request stores it here; SessionFrom reads it back.
func WithSession(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, sessionContextKey, s)
}

// SessionFrom returns the session stored in the request context, or nil.
func SessionFrom(ctx context.Context) *Session {
	s, _ := ctx.Value(sessionContextKey).(*Session)
	return s
}

// RequireAuth is middleware that loads the session from the cookie and stores it
// on the request context. Requests without a valid session receive 401.
//
// It is a plain func(http.Handler) http.Handler, so it composes with the
// standard library and with whatever router a project uses.
func RequireAuth(store *Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(SessionCookieName)
			if err != nil {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			sess, ok := store.Get(cookie.Value)
			if !ok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithSession(r.Context(), sess)))
		})
	}
}

// SetSessionCookie writes the session cookie for a new session. A ttl of zero
// writes a browser-session cookie — no Max-Age, so it is gone when the browser
// closes, which is what a sign-in without "remember me" means. Any other ttl
// makes it persistent for that long, so the visitor is still signed in after
// closing the browser: pass RememberedSessionTTL for one of those.
//
// secure marks the cookie Secure, which a browser then only returns over HTTPS.
// Pass it when the site is served over HTTPS (gotail.Config.BaseURL says); on a
// plain-HTTP deployment a Secure cookie would simply never come back, which is
// why it is the caller's decision rather than always on.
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

// ClearSessionCookie removes the session cookie (logout). Its attributes match
// the ones SetSessionCookie used — a cookie is identified by name, path and
// domain, and browsers have been known to be fussy about clearing one they would
// not have set — so pass the same secure the cookie was set with.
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
