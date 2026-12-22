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

// DefaultSessionTTL is the default lifetime of a session. Using the session extends it.
const DefaultSessionTTL = 12 * time.Hour

// RememberedSessionTTL is the lifetime of a session signed in with "remember me".
const RememberedSessionTTL = 30 * 24 * time.Hour

// touchInterval bounds how often a lookup extends a session, so that not every read costs
// an UPDATE.
const touchInterval = 5 * time.Minute

// Session identifies an authenticated admin user.
type Session struct {
	UserID    uint
	Email     string
	Superuser bool
	// Role is the name of the account's group.
	Role      string
	ExpiresAt time.Time
	// Token is the cookie value this session was read from.
	Token string
}

// sessionRow is a stored session. Only the token's SHA-256 is kept, so a copy of the
// database holds no usable session.
type sessionRow struct {
	TokenHash string    `gorm:"primaryKey;size:64"`
	UserID    uint      `gorm:"index"`
	Email     string    `gorm:"size:255"`
	Superuser bool      `gorm:"column:is_superuser"`
	ExpiresAt time.Time `gorm:"index"`
	// Remembered picks the lifetime the session is extended by.
	Remembered bool
	// AuthKey ties the session to the account's password, so that changing the password
	// ends it. It is an HMAC, so the password hash is not copied here.
	AuthKey string `gorm:"size:64"`
}

func (sessionRow) TableName() string { return "sessions" }

// Migrate creates the sessions table.
func Migrate(db *gorm.DB) error { return db.AutoMigrate(&sessionRow{}) }

// Store keeps admin sessions in the database, so that they survive a restart and are
// shared between instances.
type Store struct {
	db    *gorm.DB
	ttl   time.Duration
	users *UserStore
	// secret is the project's signing secret.
	secret string
}

// NewStore builds a session store over db with the given TTL (zero = default).
// Configure sets the signing secret.
func NewStore(db *gorm.DB, ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &Store{db: db, ttl: ttl, users: NewUserStore(db)}
}

// Configure sets the accounts store and the project's signing secret, and returns s.
func (s *Store) Configure(users *UserStore, secret string) *Store {
	if users != nil {
		s.users = users
	}
	s.secret = secret
	return s
}

// Sign returns an HMAC of value under the project's signing secret, for Signed to check.
func (s *Store) Sign(value string) string {
	mac := hmac.New(sha256.New, []byte(s.secret))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// Signed reports whether signature is Sign's answer for value. Without a secret, never.
func (s *Store) Signed(value, signature string) bool {
	return s.secret != "" && hmac.Equal([]byte(signature), []byte(s.Sign(value)))
}

// authKey is an HMAC of the account's id and password hash. Get compares it with the
// session's own, so a password change ends old sessions.
func authKey(secret string, userID uint, passwordHash string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d:%s", userID, passwordHash)
	return hex.EncodeToString(mac.Sum(nil))
}

// accountFor loads the account a session names.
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

// passwordStillMatches reports whether the account's password is still the one this
// session was created under. An empty key was never tied to a password, and passes.
func (s *Store) passwordStillMatches(user UserModel, stored string) bool {
	if stored == "" {
		return true
	}
	if user == nil {
		return false
	}
	base := user.Base()
	return hmac.Equal([]byte(stored), []byte(authKey(s.secret, base.ID, base.PasswordHash)))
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

// Create starts a session for a user and returns its cookie token.
func (s *Store) Create(userID uint, email string, superuser bool) (string, error) {
	return s.create(userID, email, superuser, false)
}

// CreateRemembered is Create with RememberedSessionTTL as the lifetime. Pass the same TTL
// to SetSessionCookie.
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

// keyFor is the auth key to record for an account, or empty when the account cannot be
// read, which leaves the session tied to no password.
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

func (s *Store) lifetime(remember bool) time.Duration {
	if remember {
		return RememberedSessionTTL
	}
	return s.ttl
}

// Get returns the live session for token, and extends it when due. The account is read
// every time, so that a new password, a deactivation or another group takes effect at
// once. A database error counts as no session: this check must fail closed.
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
		s.db.Where("token_hash = ?", row.TokenHash).Delete(&sessionRow{})
		return nil, false
	}
	base := user.Base()

	sess := &Session{
		UserID:    base.ID,
		Email:     base.Email,
		Superuser: base.IsSuperuser,
		Role:      base.Role,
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

// UpdateAuthKey ties a session to the account's current password, so that the session
// that changed the password survives. The account's other sessions still end.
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

// DestroyUser ends every session of an account and returns how many it removed.
func (s *Store) DestroyUser(userID uint) int {
	res := s.db.Where("user_id = ?", userID).Delete(&sessionRow{})
	if res.Error != nil {
		return 0
	}
	return int(res.RowsAffected)
}

// PruneExpired deletes the expired sessions and returns how many it removed.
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

// ErrNotAuthenticated means that a request has no valid session. Unused.
var ErrNotAuthenticated = errors.New("auth: not authenticated")
