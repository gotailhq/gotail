package auth

import (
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
}

// NewStore builds a session store over db with the given TTL (zero = default).
func NewStore(db *gorm.DB, ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &Store{db: db, ttl: ttl}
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
	}
	if err := s.db.Create(&row).Error; err != nil {
		return "", fmt.Errorf("auth: storing session: %w", err)
	}
	return token, nil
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
	sess := &Session{UserID: row.UserID, Email: row.Email, Superuser: row.Superuser, ExpiresAt: row.ExpiresAt}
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
