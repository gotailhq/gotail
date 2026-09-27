package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// SessionCookieName is the HttpOnly cookie carrying the session token.
const SessionCookieName = "gotail_session"

// DefaultSessionTTL is the default session lifetime: a session that is used
// within it slides forward, and one that is left alone ends.
const DefaultSessionTTL = 12 * time.Hour

// RememberedSessionTTL is the lifetime of a session signed in with "remember
// me": long enough to survive a holiday, short enough that a browser nobody
// opened again does not stay signed in forever.
const RememberedSessionTTL = 30 * 24 * time.Hour

// touchInterval bounds how often a lookup rewrites a session's expiry. Sliding
// expiry on every read would be an UPDATE per API call, and one admin screen
// makes dozens of them; at most one write every five minutes is enough to keep a
// session alive for as long as it is used.
const touchInterval = 5 * time.Minute

// Session identifies an authenticated admin user for the duration of a browser
// session.
type Session struct {
	UserID    uint
	Email     string
	Superuser bool
	ExpiresAt time.Time
	// Token is the opaque cookie value this session was read from. It is here so
	// that a request which changes something about the session — a password
	// change rebinds the session rather than ending it (see Store.UpdateAuthKey) —
	// can name its own row without reading the cookie again.
	Token string
}

// sessionRow is how a session is stored. The token itself is not: the cookie
// carries that, and the table keeps only its SHA-256, so a copy of the database —
// a backup, a dump, a stolen file — holds no session that can be presented.
type sessionRow struct {
	TokenHash string    `gorm:"primaryKey;size:64"`
	UserID    uint      `gorm:"index"`
	Email     string    `gorm:"size:255"`
	Superuser bool      `gorm:"column:is_superuser"`
	ExpiresAt time.Time `gorm:"index"`
	// Remembered records which lifetime was granted, so the session keeps being
	// slid forward by that one rather than by the store's default.
	Remembered bool
	// AuthKey ties the session to the account's password as it was when the
	// session was created: change the password and this no longer matches, so
	// every other session ends (see Store.Get). It is an HMAC rather than the
	// stored hash itself, so a copy of this table is not a copy of anything that
	// can be presented to the sign-in form.
	AuthKey string `gorm:"size:64"`
}

func (sessionRow) TableName() string { return "sessions" }

// Migrate creates the sessions table. Like the audit log and the redirects, it
// is part of the core schema, created whether or not a project uses the feature:
// a session that is not stored is a session that ends when the process does.
func Migrate(db *gorm.DB) error { return db.AutoMigrate(&sessionRow{}) }

// Store keeps admin sessions in the database, keyed by the hash of an opaque
// random token. Storing them rather than holding them in memory is what makes a
// restart — a deploy, a crash, a `go run` you stopped and started again — cost
// nobody a sign-in, and what lets two processes serving the same database agree
// on who is signed in.
type Store struct {
	db  *gorm.DB
	ttl time.Duration
	// users loads the account a session names, for the password binding below.
	users *UserStore
	// secret keys the password binding. A session is only accepted while the
	// account's password still hashes to what the session recorded, so changing
	// a password ends every other session — the thing a person who has just
	// changed their password expects to happen.
	secret string
}

// NewStore builds a session store over db with the given TTL (zero = default).
//
// It also needs the accounts table and the project's signing secret, because a
// session is bound to the password it was created with: without that binding a
// stolen cookie would outlive the password change that was meant to revoke it.
// Configure sets both.
func NewStore(db *gorm.DB, ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &Store{db: db, ttl: ttl, users: NewUserStore(db)}
}

// Configure sets the signing secret the password binding is keyed with, and the
// account store it reads from. gotail.App calls it from New. A session store
// without a secret still works — the binding is then keyed by nothing, which is
// what a project using this package on its own gets — but an application that has
// a secret should hand it over, so that a copy of the sessions table cannot be
// turned into a valid session without it.
//
// It returns the store, so a caller can build and configure one in a single
// expression.
func (s *Store) Configure(users *UserStore, secret string) *Store {
	if users != nil {
		s.users = users
	}
	s.secret = secret
	return s
}

// authKey is what a session records about the password it was created with.
//
// It is keyed by the project's secret and salted with the account id, so the same
// password on two accounts does not produce the same value, and a leaked sessions
// table cannot be replayed against the sign-in form: what is stored is not the
// password hash, and without the secret it cannot be recomputed. The password
// hash is the input rather than the password, so a change to either one — the
// password, or the hashing — ends the sessions made under the old value.
func authKey(secret string, userID uint, passwordHash string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d:%s", userID, passwordHash)
	return hex.EncodeToString(mac.Sum(nil))
}

// accountFor loads the account a session names, for the checks Get makes: that the
// password is unchanged, and that the account is still there and still switched on.
func (s *Store) accountFor(userID uint) (UserModel, bool) {
	if s.users == nil {
		return nil, false
	}
	u, err := s.users.ByID(context.Background(), userID)
	if err != nil {
		return nil, false
	}
	return u, true
}

// passwordStillMatches reports whether the account's password is still the one
// this session was created under.
//
// A session with no recorded key is accepted: that is a session made by a store
// that was never configured, or one that predates the binding — both of which are
// rows whose meaning is "not bound to a password", which is what they get. Only a
// session that recorded a key has an expectation to fail.
func (s *Store) passwordStillMatches(user UserModel, stored string) bool {
	if stored == "" {
		return true
	}
	if user == nil {
		return false
	}
	return hmac.Equal([]byte(stored), []byte(authKey(s.secret, user.Base().ID, user.Base().PasswordHash)))
}

// tokenHash is what the database holds for a token.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// randomToken returns a URL-safe random token (32 bytes hex).
func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generating session token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Create starts a session for user and returns its cookie token: an ordinary
// session, with the lifetime NewStore was given. A visitor who asked to be
// remembered gets CreateRemembered instead.
func (s *Store) Create(userID uint, email string, superuser bool) (string, error) {
	return s.create(userID, email, superuser, false)
}

// CreateRemembered starts a session that is meant to outlive the browser window,
// with RememberedSessionTTL as its lifetime. The cookie written for it is
// persistent too (see SetSessionCookie), which is what makes "remember me" mean
// what it says.
func (s *Store) CreateRemembered(userID uint, email string, superuser bool) (string, error) {
	return s.create(userID, email, superuser, true)
}

func (s *Store) create(userID uint, email string, superuser, remember bool) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	row := sessionRow{
		TokenHash:  tokenHash(token),
		UserID:     userID,
		Email:      email,
		Superuser:  superuser,
		Remembered: remember,
		ExpiresAt:  time.Now().Add(s.lifetime(remember)),
		AuthKey:    s.keyFor(userID),
	}
	if err := s.db.Create(&row).Error; err != nil {
		return "", fmt.Errorf("auth: storing session: %w", err)
	}
	return token, nil
}

// keyFor is the auth key to record for an account, or empty when the account
// cannot be read. An empty key binds the session to nothing, which is what a
// caller that never configured the accounts store gets.
func (s *Store) keyFor(userID uint) string {
	if s.users == nil {
		return ""
	}
	u, err := s.users.ByID(context.Background(), userID)
	if err != nil {
		return ""
	}
	return authKey(s.secret, userID, u.Base().PasswordHash)
}

// lifetime is how long a session of this kind lasts. Each session is slid
// forward by its own lifetime (see Get), so a remembered session is not
// shortened to the ordinary one the first time it is used.
func (s *Store) lifetime(remember bool) time.Duration {
	if remember {
		return RememberedSessionTTL
	}
	return s.ttl
}

// Get returns the live session for token. Expired sessions are deleted as they
// are found, and a session that is used is extended (see touchInterval).
//
// The account is read on every authenticated request, and everything this returns
// describes the account as it is *now*: a password change, a deactivation or a
// change to the superuser flag all take effect on the next request rather than at
// the session's expiry, which for a remembered session is a month away. A session
// that outlives the account's privileges is the failure this is shaped to avoid —
// revoking access is only worth doing if it actually revokes it.
//
// A database that cannot answer counts as no session: this is the one decision
// in the admin that has to fail closed, and an admin whose database is down
// cannot serve the request anyway.
func (s *Store) Get(token string) (*Session, bool) {
	if token == "" {
		return nil, false
	}
	var row sessionRow
	if err := s.db.Where("token_hash = ?", tokenHash(token)).First(&row).Error; err != nil {
		return nil, false
	}
	now := time.Now()
	if !row.ExpiresAt.After(now) {
		s.db.Where("token_hash = ?", row.TokenHash).Delete(&sessionRow{})
		return nil, false
	}

	user, ok := s.accountFor(row.UserID)
	if !ok || !user.Base().IsActive || !s.passwordStillMatches(user, row.AuthKey) {
		// The account is gone, switched off, or holding a different password than
		// the one this session was created under. Every one of those means the
		// session is over, and the row goes with it.
		s.db.Where("token_hash = ?", row.TokenHash).Delete(&sessionRow{})
		return nil, false
	}
	base := user.Base()

	sess := &Session{
		UserID:    base.ID,
		Email:     base.Email,
		Superuser: base.IsSuperuser,
		ExpiresAt: row.ExpiresAt,
		Token:     token,
	}
	if extended := now.Add(s.lifetime(row.Remembered)); extended.Sub(row.ExpiresAt) >= touchInterval {
		if err := s.db.Model(&sessionRow{}).Where("token_hash = ?", row.TokenHash).
			Update("expires_at", extended).Error; err == nil {
			sess.ExpiresAt = extended
		}
	}
	return sess, true
}

// Destroy ends a session.
func (s *Store) Destroy(token string) {
	if token == "" {
		return
	}
	s.db.Where("token_hash = ?", tokenHash(token)).Delete(&sessionRow{})
}

// UpdateAuthKey rebinds one session to the account's current password, so that a
// change made while holding the session does not end it.
//
// This is the equivalent of Django's update_session_auth_hash(), and it exists for
// the same reason: the person who just set a new password is standing on the
// screen they set it on, so the session they are using must survive the change. All
// the account's *other* sessions are left alone, and are refused by Get on their
// next request because their recorded key is now the old one.
//
// Token is the session's own cookie value, so the row updated is the caller's and
// not somebody else's.
func (s *Store) UpdateAuthKey(token string, userID uint) {
	if token == "" {
		return
	}
	key := s.keyFor(userID)
	if key == "" {
		return
	}
	s.db.Model(&sessionRow{}).Where("token_hash = ?", tokenHash(token)).Update("auth_key", key)
}

// DestroyUser ends every session belonging to userID and returns how many were
// removed. Used when an account is deleted or deactivated, so the change takes
// effect immediately instead of at cookie expiry.
func (s *Store) DestroyUser(userID uint) int {
	res := s.db.Where("user_id = ?", userID).Delete(&sessionRow{})
	if res.Error != nil {
		return 0
	}
	return int(res.RowsAffected)
}

// PruneExpired deletes the sessions that are past their expiry and returns how
// many went. An expired session is already refused, and deleted, the moment it is
// presented again; this is for the ones nobody presents: a browser that is never
// opened again leaves a row behind, and the table would keep it forever.
func (s *Store) PruneExpired() (int, error) {
	res := s.db.Where("expires_at <= ?", time.Now()).Delete(&sessionRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// Count returns the number of live sessions (for diagnostics/tests).
func (s *Store) Count() int {
	var n int64
	if err := s.db.Model(&sessionRow{}).Where("expires_at > ?", time.Now()).Count(&n).Error; err != nil {
		return 0
	}
	return int(n)
}

// ErrNotAuthenticated is returned by middleware when no valid session exists.
var ErrNotAuthenticated = errors.New("auth: not authenticated")
