package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
)

// A project may bring its own account model. Embed User, add the fields the
// project needs, name the table, and hand it to gotail.Config.AuthUserModel.
//
//	type Account struct {
//	    auth.User                `gorm:"embedded"`
//	    Avatar   media.ImageRef  `json:"avatar"`
//	    Timezone string          `json:"timezone" gorm:"size:64"`
//	}
//
//	func (Account) TableName() string { return "accounts" }
//
// Embedding is what makes it cheap: Base() is promoted from User, so the project
// writes no methods, and every account field (email, password hash, name, role,
// superuser flag, timestamps) keeps its own type and its own meaning. The
// framework reads and writes base fields through Base(); anything it needs to
// address generically — loading a row, saving one, naming the table — goes
// through this package's accessors, so a custom model is a registration rather
// than a fork.
//
// Two rules. The base fields stay: they are the account. And the model has to be
// registered before gotail.New migrates the database (like a page type or a
// snippet), because swapping later means moving rows and rewriting the role
// links that point at them.
type UserModel interface {
	// Base is the embedded account record. It is promoted from User, so a model
	// that embeds it satisfies this interface without declaring anything.
	Base() *User
	// TableName is where the accounts live. It is GORM's own interface, so the
	// model must name its table (the default User would answer "users").
	TableName() string
}

// userModel holds the registered account model. Registration happens once, at
// startup, and reads happen on every request, so it is swapped atomically: last
// registration wins, which is also what lets a test build several apps in one
// process.
var userModel atomic.Pointer[UserModel]

// RegisterUserModel makes m the account model for this process. gotail.New calls
// it with Config.AuthUserModel; without one, accounts stay in the built-in
// users table. It panics on a model that cannot be used, because that is a
// programming error rather than a runtime condition.
func RegisterUserModel(m UserModel) {
	if m == nil {
		panic("auth: the account model is nil")
	}
	if m.TableName() == "" {
		panic("auth: an account model must name its table")
	}
	if m.Base() == nil {
		panic("auth: an account model must embed auth.User")
	}
	if m.TableName() == (&User{}).TableName() && elemType(reflect.TypeOf(m)) != reflect.TypeOf(User{}) {
		panic("auth: a custom account model must use its own table name, not " + (&User{}).TableName())
	}
	userModel.Store(&m)
}

// elemType strips a pointer type, which is how the registry looks at a model:
// whether it was registered as a value or as a pointer, rows are allocated as
// pointers to it.
func elemType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// userModelType is the concrete type of the registered model (never a pointer).
func userModelType() reflect.Type { return elemType(reflect.TypeOf(UserPrototype())) }

// defaultUserModel is the framework's own account model, used until a project
// registers one.
func defaultUserModel() UserModel { return &User{} }

// UserPrototype returns the registered account model, which is what the
// framework migrates and what new accounts are allocated from.
func UserPrototype() UserModel {
	if m := userModel.Load(); m != nil {
		return *m
	}
	return defaultUserModel()
}

// UserTable is the table accounts live in. The SQL that cannot go through GORM —
// rbac counts and reassignments name the table directly — reads it from here,
// so a custom model moves them along with it.
func UserTable() string { return UserPrototype().TableName() }

// NewUser allocates an empty account of the registered model.
func NewUser() UserModel {
	return reflect.New(userModelType()).Interface().(UserModel)
}

// ResetUserModel puts the built-in account model back. gotail.New calls it when
// Config names no model, which is what keeps a process that builds several apps
// (a test suite) from inheriting the previous one's accounts.
func ResetUserModel() { userModel.Store(nil) }

// UserStore reads and writes accounts of the registered model. Every row is
// allocated from that model, so custom fields come along; base fields are
// reached through Base().
type UserStore struct {
	db *gorm.DB
}

// NewUserStore builds a store over db. The account model itself is the
// process-wide registration, so the store follows it.
func NewUserStore(db *gorm.DB) *UserStore { return &UserStore{db: db} }

// DB exposes the underlying handle (for project queries against the same table).
func (s *UserStore) DB() *gorm.DB { return s.db }

// query is the model-shaped query builder, so every read targets the registered
// table rather than a hardcoded one. It allocates a fresh instance to model the
// query with: the registered prototype is shared and must not carry values into
// a condition.
func (s *UserStore) query(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(NewUser())
}

// ByID loads one account.
func (s *UserStore) ByID(ctx context.Context, id uint) (UserModel, error) {
	u := NewUser()
	if err := s.db.WithContext(ctx).First(u, id).Error; err != nil {
		return nil, err
	}
	return u, nil
}

// ByEmail loads one account by normalized email address.
func (s *UserStore) ByEmail(ctx context.Context, email string) (UserModel, error) {
	u := NewUser()
	if err := s.db.WithContext(ctx).Where("email = ?", NormalizeEmail(email)).First(u).Error; err != nil {
		return nil, err
	}
	return u, nil
}

// List returns accounts in the given order (by default, id ascending).
func (s *UserStore) List(ctx context.Context, order string) ([]UserModel, error) {
	if order == "" {
		order = "id ASC"
	}
	slice := reflect.New(reflect.SliceOf(userModelType()))
	if err := s.query(ctx).Order(order).Find(slice.Interface()).Error; err != nil {
		return nil, err
	}
	elem := slice.Elem()
	out := make([]UserModel, 0, elem.Len())
	for i := 0; i < elem.Len(); i++ {
		out = append(out, elem.Index(i).Addr().Interface().(UserModel))
	}
	return out, nil
}

// Create stores a new account.
func (s *UserStore) Create(ctx context.Context, u UserModel) error {
	if err := s.db.WithContext(ctx).Create(u).Error; err != nil {
		return fmt.Errorf("auth: creating account: %w", err)
	}
	return nil
}

// Save writes an account's current values back.
func (s *UserStore) Save(ctx context.Context, u UserModel) error {
	if err := s.db.WithContext(ctx).Save(u).Error; err != nil {
		return fmt.Errorf("auth: saving account: %w", err)
	}
	return nil
}

// Delete removes an account.
func (s *UserStore) Delete(ctx context.Context, id uint) error {
	return s.db.WithContext(ctx).Delete(NewUser(), id).Error
}

// Count counts accounts matching a condition ("" counts them all).
func (s *UserStore) Count(ctx context.Context, where string, args ...any) (int64, error) {
	q := s.query(ctx)
	if where != "" {
		q = q.Where(where, args...)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// TouchLastLogin records a successful sign-in.
func (s *UserStore) TouchLastLogin(ctx context.Context, id uint, at time.Time) error {
	return s.db.WithContext(ctx).Model(NewUser()).Where("id = ?", id).
		Update("last_login_at", at).Error
}

// Authenticate verifies email/password and returns the active account, recording
// the sign-in. It is the registry-aware form of Authenticate.
//
// An account that does not exist still pays for a bcrypt comparison (see
// absentPasswordHash): the answer is the same either way, and it has to take the
// same time either way, or the response time tells an attacker which addresses
// have accounts.
func (s *UserStore) Authenticate(ctx context.Context, email, password string) (UserModel, error) {
	u, err := s.ByEmail(ctx, email)
	if err != nil {
		// Burn the same work an existing account would have cost.
		CheckPassword(absentPasswordHash(), password)
		return nil, ErrInvalidCredentials
	}
	base := u.Base()
	if !CheckPassword(base.PasswordHash, password) {
		return nil, ErrInvalidCredentials
	}
	if !base.IsActive {
		return nil, ErrInactiveUser
	}
	now := time.Now().UTC()
	base.LastLoginAt = &now
	if err := s.TouchLastLogin(ctx, base.ID, now); err != nil {
		return nil, err
	}
	return u, nil
}

// absentPasswordHash is a real bcrypt hash of a value nobody can supply, compared
// against when the account does not exist so that a missing account and a wrong
// password cost the same. It is computed once, at first use, because generating
// it per attempt would itself be a difference.
var absentPasswordHash = sync.OnceValue(func() string {
	// The password is random and thrown away: only the cost matters.
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	hash, err := HashPassword(hex.EncodeToString(buf))
	if err != nil {
		panic(err)
	}
	return hash
})

// ErrNoAccountModel is returned when an account model is required but none could
// be allocated (a mistake in a custom model's definition).
var ErrNoAccountModel = errors.New("auth: no account model registered")
