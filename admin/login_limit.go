package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/gotailhq/gotail/core/ratelimit"
)

// LoginRateLimitMax is how many consecutive failed sign-ins are allowed, per
// account and per client address, before that key has to wait. It is the
// default for Config.LoginRateLimitMax.
const LoginRateLimitMax = 5

// The two limits a failed sign-in is measured against.
//
// They answer different attacks and neither replaces the other. The account
// limit is the one that stops a password from being guessed: an attacker with
// one address and one account still has to wait. The address limit is what stops
// the same attacker from spreading the guesses over many accounts, which the
// account limit alone would treat as unrelated first attempts.
//
// Both are delays rather than lockouts and both are measured over a long enough
// quiet window that a shared address (an office, a train) recovers on its own.
// The account limit is the tighter of the two because it can only ever be hit by
// someone failing on that one account.
const (
	loginAccountFailures = 5
	loginAddressFailures = 20
	loginAccountBase     = time.Second
	loginAddressBase     = time.Second
	loginQuietWindow     = time.Hour
)

// loginLimiter holds the failure history for sign-in attempts. It is not
// persisted: a restart clears it, which is the right trade for a delay measured
// in seconds — and the audit log, not this, is the durable record of attempts.
type loginLimiter struct {
	byAccount *ratelimit.Limiter
	byAddress *ratelimit.Limiter
}

// newLoginLimiter builds the limiter. max at or below zero means the caller
// turned throttling off; newLoginLimiter is still called, and the callers check
// enabled() first.
func newLoginLimiter(max int) *loginLimiter {
	if max <= 0 {
		max = LoginRateLimitMax
	}
	return &loginLimiter{
		byAccount: ratelimit.New(max, loginAccountBase, loginQuietWindow),
		byAddress: ratelimit.New(loginAddressFailures, loginAddressBase, loginQuietWindow),
	}
}

// accountKey names the account a failed attempt was for. It is hashed rather
// than kept, so the limiter holds no email addresses at all — the audit log is
// where an attempt is attributed to an address, and it says so.
func accountKey(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:8])
}

// addressKey names the client a failed attempt came from.
func addressKey(ip string) string { return strings.TrimSpace(ip) }

// blocked reports whether this attempt must wait, and for how long. Both keys
// are checked: whichever is still paying a delay decides.
func (l *loginLimiter) blocked(email, ip string) (time.Duration, bool) {
	wait := l.byAccount.Retry(accountKey(email))
	if w := l.byAddress.Retry(addressKey(ip)); w > wait {
		wait = w
	}
	return wait, wait > 0
}

// failed records a failed attempt for both keys and returns the longer of the
// two delays, which is what the client is told to wait.
func (l *loginLimiter) failed(email, ip string) time.Duration {
	wait := l.byAccount.Fail(accountKey(email))
	if w := l.byAddress.Fail(addressKey(ip)); w > wait {
		wait = w
	}
	return wait
}

// succeeded clears both keys: a correct password ends the episode for the
// account and for the address it came from.
func (l *loginLimiter) succeeded(email, ip string) {
	l.byAccount.Succeeded(accountKey(email))
	l.byAddress.Succeeded(addressKey(ip))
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
