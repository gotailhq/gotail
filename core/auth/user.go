// Package auth provides user accounts, bcrypt password hashing, and cookie
// sessions for the admin.
package auth

import (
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

// Authenticate verifies email/password and returns the active user.
func Authenticate(db *gorm.DB, email, password string) (*User, error) {
	email = NormalizeEmail(email)
	var u User
	if err := db.Where("email = ?", email).First(&u).Error; err != nil {
		return nil, ErrInvalidCredentials
	}
	if !CheckPassword(u.PasswordHash, password) {
		return nil, ErrInvalidCredentials
	}
	if !u.IsActive {
		return nil, ErrInactiveUser
	}
	now := time.Now().UTC()
	u.LastLoginAt = &now
	_ = db.Model(&u).Update("last_login_at", now).Error
	return &u, nil
}

// CreateSuperuser creates the first admin account (the createsuperuser
// command). It returns an error if a user with that email
// already exists.
func CreateSuperuser(db *gorm.DB, email, password, firstName, lastName string) (*User, error) {
	email = NormalizeEmail(email)
	if email == "" || password == "" {
		return nil, errors.New("auth: email and password are required")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	u := &User{
		Email:        email,
		PasswordHash: hash,
		FirstName:    firstName,
		LastName:     lastName,
		IsActive:     true,
		IsSuperuser:  true,
	}
	if err := db.Create(u).Error; err != nil {
		return nil, fmt.Errorf("auth: creating superuser: %w", err)
	}
	return u, nil
}
