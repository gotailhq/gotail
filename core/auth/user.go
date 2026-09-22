// Package auth provides user accounts, bcrypt password hashing, and cookie
// sessions for the admin.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// User is the admin account model.
type User struct {
	ID           uint      `gorm:"primarykey"`
	Email        string    `gorm:"size:255;uniqueIndex;not null"`
	PasswordHash string    `gorm:"size:255;not null"`
	FirstName    string    `gorm:"size:100"`
	LastName     string    `gorm:"size:100"`
	IsActive     bool      `gorm:"default:true"`
	IsSuperuser  bool      `gorm:"default:false"`
	// Role is the account's role name (see core/rbac for the built-in roles and
	// their permissions). It is a plain string so this package stays free of
	// policy semantics; the admin mirrors it into the permission enforcer when
	// an account is created, edited or the server starts.
	Role        string `gorm:"size:50"`
	LastLoginAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName pins the table name.
func (User) TableName() string { return "users" }

// Base returns the account record itself. A project's own account model embeds
// User, which promotes this method: that is what lets such a model satisfy
// UserModel without writing a line (see model.go).
func (u *User) Base() *User { return u }

// HashPassword returns the bcrypt hash of password.
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("auth: hashing password: %w", err)
	}
	return string(b), nil
}

// CheckPassword reports whether password matches hash.
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

var (
	// ErrInvalidCredentials is returned for unknown email or wrong password.
	ErrInvalidCredentials = errors.New("auth: invalid credentials")
	// ErrInactiveUser is returned when the account exists but is deactivated.
	ErrInactiveUser = errors.New("auth: user is inactive")
)

// NormalizeEmail lowercases and trims an address, so sign-in, account creation
// and the audit log all agree on what an email is.
func NormalizeEmail(email string) string {
	return strings.TrimSpace(strings.ToLower(email))
}

// Authenticate verifies email/password and returns the active account's record.
// It reads through the registered account model (see model.go), so a project
// that brought its own finds its accounts where it put them.
func Authenticate(db *gorm.DB, email, password string) (*User, error) {
	u, err := NewUserStore(db).Authenticate(context.Background(), email, password)
	if err != nil {
		return nil, err
	}
	return u.Base(), nil
}

// CreateSuperuser creates the first admin account (the createsuperuser
// command), of the registered account model, and returns its account record.
func CreateSuperuser(db *gorm.DB, email, password, firstName, lastName string) (*User, error) {
	email = NormalizeEmail(email)
	if email == "" || password == "" {
		return nil, errors.New("auth: email and password are required")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	u := NewUser()
	b := u.Base()
	b.Email = email
	b.PasswordHash = hash
	b.FirstName = firstName
	b.LastName = lastName
	b.IsActive = true
	b.IsSuperuser = true
	if err := NewUserStore(db).Create(context.Background(), u); err != nil {
		return nil, fmt.Errorf("auth: creating superuser: %w", err)
	}
	return b, nil
}

// CountSuperusers counts the superuser accounts of the registered model. Both
// the framework (the first-admin setup link) and the admin (the last-superuser
// guard) ask this of the table accounts actually live in, so it goes through the
// registry rather than naming a model.
func CountSuperusers(ctx context.Context, db *gorm.DB) (int64, error) {
	return NewUserStore(db).Count(ctx, "is_superuser = ?", true)
}
