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

	"gotail.org/internal/lookup"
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
	TokenHash string    `gorm:"primaryKey"`
	UserID    uint      `gorm:"index"`
	ExpiresAt time.Time `gorm:"index"`
	// Remembered picks the lifetime the session is extended by.
	Remembered bool
	// AuthKey ties the session to the account's password, so that changing the password
	// ends it. It is an HMAC, so the password hash is not copied here.
	AuthKey string
}

func (sessionRow) TableName() string { return "gotail_sessions" }

// Migrate creates the sessions table.
func Migrate(db *gorm.DB) error { return db.AutoMigrate(&sessionRow{}) }

// Store keeps admin sessions in the database, so that they survive a restart and are
// shared between instances.
type Store struct {
	db     *gorm.DB
	ttl    time.Duration
	users  *UserStore
	secret string
}

// NewStore builds a session store over db. secret is the project's signing secret, and ttl
// the lifetime of a session that is not remembered, or 0 for DefaultSessionTTL.
func NewStore(db *gorm.DB, secret string, ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &Store{db: db, ttl: ttl, users: NewUserStore(db), secret: secret}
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
func (s *Store) authKey(user UserModel) string {
	return s.Sign(fmt.Sprintf("%d:%s", user.Base().ID, user.Base().PasswordHash))
}

// tokenHash is what the database holds for a token.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// randomToken returns a URL-safe random token (32 bytes hex).
func randomToken() string {
	buf := make([]byte, 32)
	rand.Read(buf) // never fails
	return hex.EncodeToString(buf)
}

// Create starts a session for an account and returns its cookie token. A remembered one
// lasts RememberedSessionTTL, which SetSessionCookie then needs too.
func (s *Store) Create(userID uint, remember bool) (string, error) {
	user, err := s.users.ByID(context.Background(), userID)
	if err != nil {
		return "", fmt.Errorf("auth: reading the account: %w", err)
	}
	token := randomToken()
	row := sessionRow{
		TokenHash:  tokenHash(token),
		UserID:     userID,
		Remembered: remember,
		ExpiresAt:  time.Now().Add(s.lifetime(remember)),
		AuthKey:    s.authKey(user),
	}
	if err := s.db.Create(&row).Error; err != nil {
		return "", fmt.Errorf("auth: storing session: %w", err)
	}
	return token, nil
}

func (s *Store) lifetime(remember bool) time.Duration {
	if remember {
		return RememberedSessionTTL
	}
	return s.ttl
}

// ErrNoSession is returned for a token that belongs to no live session.
var ErrNoSession = errors.New("auth: no such session")

// Get returns the live session for token, and extends it when due. The account is read
// every time, so that a new password, a deactivation or another group takes effect at
// once. Any error means that the request must not go on.
func (s *Store) Get(token string) (*Session, error) {
	sess, row, err := s.read(s.db, token)
	if errors.Is(err, ErrNoSession) && row.TokenHash != "" { // it has ended
		s.db.Where("token_hash = ?", row.TokenHash).Delete(&sessionRow{})
	}
	if err != nil {
		return nil, err
	}
	if extended := time.Now().Add(s.lifetime(row.Remembered)); extended.Sub(row.ExpiresAt) >= touchInterval {
		if err := s.db.Model(&sessionRow{}).Where("token_hash = ?", row.TokenHash).
			Update("expires_at", extended).Error; err == nil {
			sess.ExpiresAt = extended
		}
	}
	return sess, nil
}

// GetIn is Get as db sees it, such as a transaction. It only reads.
func (s *Store) GetIn(db *gorm.DB, token string) (*Session, error) {
	sess, _, err := s.read(db, token)
	return sess, err
}

func (s *Store) read(db *gorm.DB, token string) (*Session, sessionRow, error) {
	var row sessionRow
	err := lookup.First(db.Where("token_hash = ?", tokenHash(token)), &row)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, row, ErrNoSession
	}
	if err != nil {
		return nil, row, fmt.Errorf("auth: reading the session: %w", err)
	}
	user, err := NewUserStore(db).ByID(context.Background(), row.UserID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, row, fmt.Errorf("auth: reading the account: %w", err)
	}
	if err != nil || !row.ExpiresAt.After(time.Now()) || !user.Base().IsActive || !hmac.Equal([]byte(row.AuthKey), []byte(s.authKey(user))) {
		return nil, row, ErrNoSession
	}
	base := user.Base()
	return &Session{
		UserID:    base.ID,
		Email:     base.Email,
		Superuser: base.IsSuperuser,
		Role:      base.Role,
		ExpiresAt: row.ExpiresAt,
		Token:     token,
	}, row, nil
}

// Destroy ends a session.
func (s *Store) Destroy(token string) error {
	return s.db.Where("token_hash = ?", tokenHash(token)).Delete(&sessionRow{}).Error
}

// UpdateAuthKey ties a session to the account's current password, so that the session
// that changed the password survives. The account's other sessions still end.
func (s *Store) UpdateAuthKey(token string, userID uint) {
	if user, err := s.users.ByID(context.Background(), userID); err == nil {
		s.db.Model(&sessionRow{}).Where("token_hash = ?", tokenHash(token)).Update("auth_key", s.authKey(user))
	}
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
func (s *Store) PruneExpired(ctx context.Context) (int64, error) {
	res := s.db.WithContext(ctx).Where("expires_at <= ?", time.Now()).Delete(&sessionRow{})
	return res.RowsAffected, res.Error
}
