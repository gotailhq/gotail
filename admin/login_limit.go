package admin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/auth"
)

// LoginRateLimitMax is the default number of failed sign-ins in a row before a wait.
const LoginRateLimitMax = 5

const (
	loginWait        = time.Second
	loginQuietWindow = time.Hour
	deviceCookieName = "gotail_device"
)

// loginKey is what a sign-in attempt is counted under: the account, and not the address,
// since X-Forwarded-For can be forged and a whole office may share one address. A browser
// that has signed in to the account before is counted on its own, so that somebody who
// keeps guessing cannot keep the owner waiting.
func (s *Server) loginKey(r *http.Request, email string) string {
	key := accountKey(email)
	if c, err := r.Cookie(deviceCookieName); err == nil {
		device, signature, _ := strings.Cut(c.Value, ".")
		if s.sessions.Signed("device:"+key+":"+device, signature) {
			return key + ":" + device
		}
	}
	return key
}

// rememberDevice gives the browser the cookie that loginKey looks for.
func (s *Server) rememberDevice(w http.ResponseWriter, r *http.Request, email string) {
	key := accountKey(email)
	if s.loginKey(r, email) != key {
		return
	}
	device := rand.Text()
	http.SetCookie(w, &http.Cookie{
		Name:     deviceCookieName,
		Value:    device + "." + s.sessions.Sign("device:"+key+":"+device),
		Path:     "/admin/api/login",
		MaxAge:   int((365 * 24 * time.Hour).Seconds()),
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
	})
}

// accountKey names an account by a hash, so that the limiter holds no email addresses.
func accountKey(email string) string {
	sum := sha256.Sum256([]byte(auth.NormalizeEmail(email)))
	return hex.EncodeToString(sum[:8])
}

// retryAfterSeconds is d in whole seconds, rounded up.
func retryAfterSeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}
