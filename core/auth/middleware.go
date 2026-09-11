package auth

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

type contextKey int

const sessionContextKey contextKey = iota

// SessionContextKey is the Gin context key under which RequireAuth stores
// the session (for handlers that read via c.Get).
const SessionContextKey = "gotail.session"

// SessionFrom returns the session stored in the request context, or nil.
func SessionFrom(ctx context.Context) *Session {
	s, _ := ctx.Value(sessionContextKey).(*Session)
	return s
}

// RequireAuth is a Gin middleware that loads the session from the cookie and
// stores it in both the Gin context and the request context. Requests without
// a valid session receive 401.
func RequireAuth(store *Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := c.Cookie(SessionCookieName)
		if err != nil {
			abortUnauthenticated(c)
			return
		}
		sess, ok := store.Get(token)
		if !ok {
			abortUnauthenticated(c)
			return
		}
		c.Set(SessionContextKey, sess)
		ctx := context.WithValue(c.Request.Context(), sessionContextKey, sess)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// SetSessionCookie writes the session cookie for a new/refreshed session.
func SetSessionCookie(c *gin.Context, token string) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(SessionCookieName, token, int(DefaultSessionTTL.Seconds()), "/", "", false, true)
}

// ClearSessionCookie removes the session cookie (logout).
func ClearSessionCookie(c *gin.Context) {
	c.SetCookie(SessionCookieName, "", -1, "/", "", false, true)
}

func abortUnauthenticated(c *gin.Context) {
	c.AbortWithStatus(http.StatusUnauthorized)
}
