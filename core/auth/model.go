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

	"github.com/gotailhq/gotail/internal/lookup"
	"github.com/gotailhq/gotail/internal/unique"
)

// UserModel is the account model. A project may bring its own: embed User, name the table
// and set it as gotail.Config.AuthUserModel.
//
//	type Account struct {
//	    auth.User `gorm:"embedded"`
//	    Timezone  string `json:"timezone" gorm:"size:64"`
//	}
//
//	func (Account) TableName() string { return "accounts" }
//
// Choose it before the project has accounts: existing rows are not moved to its table.
type UserModel interface {
	// Base returns the embedded account record. Embedding User provides it.
	Base() *User
	// TableName is where the accounts live. A custom model must declare its own.
	TableName() string
}

// userModel holds the registered account model. The last registration wins.
var userModel atomic.Pointer[UserModel]

// RegisterUserModel makes m the account model for this process, and panics when it cannot
// be used. gotail.New calls it with Config.AuthUserModel.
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

// elemType strips a pointer type.
func elemType(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// userModelType is the concrete type of the registered model (never a pointer).
func userModelType() reflect.Type { return elemType(reflect.TypeOf(UserPrototype())) }

func defaultUserModel() UserModel { return &User{} }

// UserPrototype returns the registered account model.
func UserPrototype() UserModel {
	if m := userModel.Load(); m != nil {
		return *m
	}
	return defaultUserModel()
}

// UserTable is the table accounts live in.
func UserTable() string { return UserPrototype().TableName() }

// NewUser allocates an empty, active account of the registered model.
func NewUser() UserModel {
	u := reflect.New(userModelType()).Interface().(UserModel)
	u.Base().IsActive = true
	return u
}

// ResetUserModel puts the built-in account model back.
func ResetUserModel() { userModel.Store(nil) }

// UserStore reads and writes accounts of the registered model.
type UserStore struct {
	db *gorm.DB
}

// NewUserStore builds a store over db.
func NewUserStore(db *gorm.DB) *UserStore { return &UserStore{db: db} }

// query starts a query on the registered model's table. It uses NewUser because the
// registered model itself is shared by all requests.
func (s *UserStore) query(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(NewUser())
}

// ByID loads one account.
func (s *UserStore) ByID(ctx context.Context, id uint) (UserModel, error) {
	u := NewUser()
	if err := lookup.First(s.db.WithContext(ctx), u, id); err != nil {
		return nil, err
	}
	return u, nil
}

// ByEmail loads one account by normalized email address.
func (s *UserStore) ByEmail(ctx context.Context, email string) (UserModel, error) {
	u := NewUser()
	if err := lookup.First(s.db.WithContext(ctx).Where("email = ?", NormalizeEmail(email)), u); err != nil {
		return nil, err
	}
	return u, nil
}

// Search returns the accounts with every word of text in the email address or the name, by
// email address, and how many match in total. A limit of 0 returns them all.
func (s *UserStore) Search(ctx context.Context, text string, limit, offset int) ([]UserModel, int, error) {
	build := func() *gorm.DB {
		q := s.query(ctx)
		for _, word := range lookup.Words(text) {
			q = q.Where(lookup.Contains(word, "email", "first_name", "last_name"))
		}
		return q
	}
	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	q := build().Order("email ASC")
	if limit > 0 {
		q = q.Limit(limit).Offset(offset)
	}
	found := reflect.New(reflect.SliceOf(userModelType()))
	if err := q.Find(found.Interface()).Error; err != nil {
		return nil, 0, err
	}
	out := make([]UserModel, found.Elem().Len())
	for i := range out {
		out[i] = found.Elem().Index(i).Addr().Interface().(UserModel)
	}
	return out, int(total), nil
}

// Create stores a new account.
func (s *UserStore) Create(ctx context.Context, u UserModel) error {
	if err := unique.Check(s.db.WithContext(ctx), u, "account"); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Create(u).Error; err != nil {
		return fmt.Errorf("auth: creating account: %w", err)
	}
	return nil
}

// Save writes an account's current values back.
func (s *UserStore) Save(ctx context.Context, u UserModel) error {
	if err := unique.Check(s.db.WithContext(ctx), u, "account"); err != nil {
		return err
	}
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

// Authenticate verifies email/password and returns the active account, recording the
// sign-in. An unknown email still costs one bcrypt comparison, so that the response time
// does not reveal which addresses have accounts.
func (s *UserStore) Authenticate(ctx context.Context, email, password string) (UserModel, error) {
	u, err := s.ByEmail(ctx, email)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		CheckPassword(absentPasswordHash(), password)
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("auth: reading the account: %w", err)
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

// absentPasswordHash is what Authenticate compares with when the account does not exist.
// It is made once: hashing on every attempt would itself show in the response time.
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
