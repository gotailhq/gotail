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
	ID           uint   `gorm:"primarykey"`
	Email        string `gorm:"size:255;uniqueIndex;not null"`
	PasswordHash string `gorm:"size:255;not null"`
	FirstName    string `gorm:"size:100"`
	LastName     string `gorm:"size:100"`
	IsActive     bool   `gorm:"default:true"`
	IsSuperuser  bool   `gorm:"default:false"`
	// Role is the name of the account's group. The admin copies it into the permission
	// enforcer when the account is saved there, at sign-in and at startup.
	Role        string `gorm:"size:50"`
	LastLoginAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName pins the table name.
func (User) TableName() string { return "users" }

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

// CountSuperusers counts the superuser accounts.
func CountSuperusers(ctx context.Context, db *gorm.DB) (int64, error) {
	return NewUserStore(db).Count(ctx, "is_superuser = ?", true)
}
