package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/ratelimit"
)

// LoginRateLimitMax is the default number of failed sign-ins in a row before a wait.
const LoginRateLimitMax = 5

// Failures are counted per account, not per address: X-Forwarded-For can be forged, and a
// whole office may share one address. The right password has to wait too, but one wait is
// never more than two minutes.
const (
	loginAccountFailures = 5
	loginAccountBase     = time.Second
	loginQuietWindow     = time.Hour
)

// loginLimiter counts failed sign-ins in memory, so a restart clears them.
type loginLimiter struct {
	byAccount *ratelimit.Limiter
}

// newLoginLimiter builds the limiter. Zero or less means LoginRateLimitMax.
func newLoginLimiter(max int) *loginLimiter {
	if max <= 0 {
		max = LoginRateLimitMax
	}
	return &loginLimiter{byAccount: ratelimit.New(max, loginAccountBase, loginQuietWindow)}
}

// accountKey names an account by a hash, so that the limiter holds no email addresses.
func accountKey(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:8])
}

// blocked reports whether this attempt must wait, and for how long.
func (l *loginLimiter) blocked(email string) (time.Duration, bool) {
	wait := l.byAccount.Retry(accountKey(email))
	return wait, wait > 0
}

// failed records a failed attempt and returns the wait it earned.
func (l *loginLimiter) failed(email string) time.Duration {
	return l.byAccount.Fail(accountKey(email))
}

func (l *loginLimiter) succeeded(email string) {
	l.byAccount.Succeeded(accountKey(email))
}

// retryAfterSeconds is d in whole seconds, at least one.
func retryAfterSeconds(d time.Duration) int {
	secs := int(d.Seconds())
	if secs < 1 {
		secs = 1
	}
	return secs
}
