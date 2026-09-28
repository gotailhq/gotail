package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/ratelimit"
)

// LoginRateLimitMax is how many consecutive failed sign-ins are allowed for one
// account before it must wait. It is the default for Config.LoginRateLimitMax.
const LoginRateLimitMax = 5

// The limit a failed sign-in is measured against. Only the account is counted:
// an account is what an attacker is trying to get into, and it is the one key a
// caller cannot choose for themselves.
//
// A per-address limit used to sit behind this, to bound one attacker spreading
// guesses over many accounts. It was dropped because the address has to come
// from the request — X-Forwarded-For is client-controlled, so a caller picked
// their own bucket, and the limit was decoration — and because an address is not
// a person: an office, a campus or anyone behind carrier NAT shares one, so the
// limit could put a whole building in a wait after somebody else's typos. A
// project that wants it can enforce it in front of the application, where the
// client's address is known rather than claimed.
//
// The delay is measured over a long enough quiet window that an account recovers
// on its own, and it is a delay rather than a lockout — the correct password
// always works, immediately.
const (
	loginAccountFailures = 5
	loginAccountBase     = time.Second
	loginQuietWindow     = time.Hour
)

// loginLimiter holds the failure history for sign-in attempts. It is not
// persisted: a restart clears it, which is the right trade for a delay measured
// in seconds — and the audit log, not this, is the durable record of attempts.
type loginLimiter struct {
	byAccount *ratelimit.Limiter
}

// newLoginLimiter builds the limiter. max at or below zero means the project did
// not choose a number, and the default applies; turning throttling off is
// SetLoginRateLimitEnabled's job, and the callers ask it first.
func newLoginLimiter(max int) *loginLimiter {
	if max <= 0 {
		max = LoginRateLimitMax
	}
	return &loginLimiter{byAccount: ratelimit.New(max, loginAccountBase, loginQuietWindow)}
}

// accountKey names the account a failed attempt was for. It is hashed rather
// than kept, so the limiter holds no email addresses at all — the audit log is
// where an attempt is attributed.
func accountKey(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:8])
}

// blocked reports whether this attempt must wait, and for how long.
func (l *loginLimiter) blocked(email string) (time.Duration, bool) {
	wait := l.byAccount.Retry(accountKey(email))
	return wait, wait > 0
}

// failed records a failed attempt and returns the delay it earned, which is what
// the client is told to wait.
func (l *loginLimiter) failed(email string) time.Duration {
	return l.byAccount.Fail(accountKey(email))
}

// succeeded clears the account's history: a correct password ends the episode
// rather than leaving the next typo to carry the whole delay.
func (l *loginLimiter) succeeded(email string) {
	l.byAccount.Succeeded(accountKey(email))
}

// retryAfterSeconds is what a throttled response tells the client: whole
// seconds, at least one, so a client never reads "wait 0 seconds" and retries
// immediately.
func retryAfterSeconds(d time.Duration) int {
	secs := int(d.Seconds())
	if secs < 1 {
		secs = 1
	}
	return secs
}
