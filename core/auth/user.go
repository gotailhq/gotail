// Package auth provides user accounts, bcrypt password hashing, and cookie
// sessions for the admin.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// User is the admin account model.
type User struct {
	ID           uint   `gorm:"primarykey" json:"id"`
	Email        string `gorm:"uniqueIndex;not null" json:"email"`
	PasswordHash string `gorm:"not null" json:"-"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	IsActive     bool   `json:"is_active"`
	IsSuperuser  bool   `json:"is_superuser"`
	// Role is the name of the account's group, or empty for none.
	Role        string     `json:"role"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (User) TableName() string { return "gotail_users" }

// Base returns the account record itself. A model that embeds User inherits it.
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

// NormalizeEmail lowercases and trims an email address.
func NormalizeEmail(email string) string {
	return strings.TrimSpace(strings.ToLower(email))
}

func ValidEmail(email string) bool {
	address, err := mail.ParseAddress(email)
	return err == nil && address.Address == email && len(email) <= 254
}

// Authenticate verifies email/password and returns the active account's record.
func Authenticate(db *gorm.DB, email, password string) (*User, error) {
	u, err := NewUserStore(db).Authenticate(context.Background(), email, password)
	if err != nil {
		return nil, err
	}
	return u.Base(), nil
}

// CreateSuperuser creates a superuser account of the registered account model.
func CreateSuperuser(db *gorm.DB, email, password, firstName, lastName string) (*User, error) {
	email = NormalizeEmail(email)
	if !ValidEmail(email) || password == "" {
		return nil, errors.New("auth: an email address and a password are required")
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
	b.IsSuperuser = true
	if err := NewUserStore(db).Create(context.Background(), u); err != nil {
		return nil, fmt.Errorf("auth: creating superuser: %w", err)
	}
	return b, nil
}

// CountSuperusers counts the superuser accounts.
func CountSuperusers(ctx context.Context, db *gorm.DB) (int64, error) {
	return NewUserStore(db).Count(ctx, "is_superuser = ?", true)
}
