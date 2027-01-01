package auth

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org/internal/cleancommit"
	"gotail.org/internal/instead"
	"gotail.org/internal/lookup"
	"gotail.org/internal/unique"
)

// UserStore reads and writes accounts of the registered model.
type UserStore struct {
	db *gorm.DB
}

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
	q := s.query(ctx)
	for _, word := range lookup.Words(text) {
		q = q.Where(lookup.Contains(word, "email", "first_name", "last_name"))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if limit > 0 {
		q = q.Limit(limit).Offset(offset)
	}
	found := reflect.New(reflect.SliceOf(reflect.TypeOf(UserPrototype()).Elem()))
	if err := q.Order("email ASC").Find(found.Interface()).Error; err != nil {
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
	if err := cleancommit.ErrorOf(instead.Own(s.db.WithContext(ctx)).Omit(clause.Associations).Create(u)); err != nil {
		return fmt.Errorf("auth: creating account: %w", err)
	}
	return nil
}

// Save writes an account's current values back.
func (s *UserStore) Save(ctx context.Context, u UserModel) error {
	if err := unique.Check(s.db.WithContext(ctx), u, "account"); err != nil {
		return err
	}
	if err := lookup.Save(instead.Own(s.db.WithContext(ctx)), u); err != nil {
		return fmt.Errorf("auth: saving account: %w", err)
	}
	return nil
}

// Delete removes an account.
func (s *UserStore) Delete(ctx context.Context, id uint) error {
	return instead.Own(s.db.WithContext(ctx)).Delete(NewUser(), id).Error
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
	return instead.Own(s.db.WithContext(ctx)).Model(NewUser()).Where("id = ?", id).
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
	hash, err := HashPassword(randomToken()) // thrown away: only the cost matters
	if err != nil {
		panic(err)
	}
	return hash
})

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
	b.FirstName = strings.TrimSpace(firstName)
	b.LastName = strings.TrimSpace(lastName)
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
