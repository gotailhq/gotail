// Package auth provides user accounts, bcrypt password hashing, and cookie
// sessions for the admin.
package auth

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// User is the admin account model. To make an account, give it a password and create it:
//
//	db.Create(&auth.User{Email: "ada@example.com", Password: "…", Role: "editor", IsActive: true})
//
// Save, Update and Delete work, too. What the admin would refuse comes back as the error, and the signals are those of the admin.
type User struct {
	ID           uint   `gorm:"primarykey" json:"id"`
	Email        string `gorm:"uniqueIndex;not null" json:"email"`
	PasswordHash string `gorm:"not null" json:"-"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	IsActive     bool   `json:"is_active"`
	IsSuperuser  bool   `json:"is_superuser"`
	// Role is the name of the account's group, or empty for none.
	Role string `json:"role"`
	// TimeZone is the zone in which the admin says when something happens, such as "Europe/Kyiv", or empty for
	// that of the browser. The fields of a project stay in the zone of the server.
	TimeZone    string     `gorm:"size:64" json:"time_zone"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`

	// Password is a new password. Create and Save store only its hash, and it is empty again then. An account from another program may
	// come with its PasswordHash instead, if that is one of bcrypt. It has no column, so GORM passes over it in Attrs and Assign.
	Password string   `gorm:"-" json:"-"`
	Hook     userHook `gorm:"-" json:"-"` // lets GoTail check what GORM is going to store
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
