package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// SessionCookieName is the HttpOnly cookie carrying the session token.
const SessionCookieName = "gotail_session"

// DefaultSessionTTL is the default session lifetime.
const DefaultSessionTTL = 12 * time.Hour

// Session identifies an authenticated admin user for the duration of a
// browser session.
type Session struct {
	UserID    uint
	Email     string
	Superuser bool
	ExpiresAt time.Time
}

// Store is an in-memory session store keyed by opaque random tokens.
// Sessions are per-process and expire on restart.
type Store struct {
	mu       sync.RWMutex
	sessions map[string]Session
	ttl      time.Duration
	now      func() time.Time
}

// NewStore builds a session store with the given TTL (zero = default).
func NewStore(ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &Store{
		sessions: map[string]Session{},
		ttl:      ttl,
		now:      time.Now,
	}
}

// randomToken returns a URL-safe random token (32 bytes hex).
func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generating session token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Create starts a session for user and returns its cookie token.
func (s *Store) Create(userID uint, email string, superuser bool) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[token] = Session{
		UserID:    userID,
		Email:     email,
		Superuser: superuser,
		ExpiresAt: s.now().Add(s.ttl),
	}
	return token, nil
}

// Get returns the live session for token. Expired sessions are evicted.
func (s *Store) Get(token string) (*Session, bool) {
	if token == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[token]
	if !ok || sess.ExpiresAt.Before(s.now()) {
		delete(s.sessions, token)
		return nil, false
	}
	// Sliding expiry: each access extends the session.
	sess.ExpiresAt = s.now().Add(s.ttl)
	s.sessions[token] = sess
	out := sess
	return &out, true
}

// Destroy ends a session.
func (s *Store) Destroy(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
}

// DestroyUser ends every session belonging to userID and returns how many were
// removed. Used when an account is deleted or deactivated, so the change takes
// effect immediately instead of at cookie expiry.
func (s *Store) DestroyUser(userID uint) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for token, sess := range s.sessions {
		if sess.UserID == userID {
			delete(s.sessions, token)
			n++
		}
	}
	return n
}

// Count returns the number of live sessions (for diagnostics/tests).
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, sess := range s.sessions {
		if !sess.ExpiresAt.Before(s.now()) {
			n++
		}
	}
	return n
}

// ErrNotAuthenticated is returned by middleware when no valid session exists.
var ErrNotAuthenticated = errors.New("auth: not authenticated")
