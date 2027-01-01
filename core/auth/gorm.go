package auth

import (
	"context"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"gotail.org/core/hooks"
	"gotail.org/internal/instead"
	"gotail.org/internal/refusal"
	"gotail.org/internal/rowlock"
	"gotail.org/internal/txctx"
)

// userHook does for an account what Path does for a page, see internal/instead. It works for the account model of a project as well.
type userHook struct{}

func (userHook) CreateClauses(*schema.Field) []clause.Interface { return accounts.Creates() }
func (userHook) UpdateClauses(*schema.Field) []clause.Interface { return accounts.Updates() }
func (userHook) DeleteClauses(*schema.Field) []clause.Interface { return accounts.Deletes() }

var accounts = instead.Rows[UserModel]{
	Table: UserTable, Before: prepare, In: alone,
	Ask: func(db *gorm.DB, end *instead.End, u UserModel) error { return ask(signals(db, end), end, u) },
	Add: addAccount, Change: changeAccount, Remove: removeAccount,
}

// GroupTable is the table of the groups. Package rbac sets it, which knows this one.
var GroupTable string

// alone lets one statement at a time change accounts or groups. The groups are locked before the accounts, as in package rbac, or two
// statements could wait for each other.
func alone(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	if !hasGroups(db) {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(NewUser()); err != nil {
			return err
		}
		return instead.Writing(db, stmt.Schema, fn)
	}
	return rowlock.Transaction(db, func(tx *gorm.DB) *gorm.DB { return tx.Table(GroupTable).Where("1 = 1").Order("name") }, "name", fn)
}

func hasGroups(db *gorm.DB) bool { return GroupTable != "" && db.Migrator().HasTable(GroupTable) }

// prepare does what takes a while, and lets the project see the accounts that a statement stores as a whole. Its signal may save something
// itself, which has to wait for everything that is locked.
func prepare(stmt *gorm.Statement, isNew bool) (isAsked bool, err error) {
	isSave := slices.Equal(stmt.Selects, []string{"*"}) && len(stmt.Omits) == 0 && reflect.TypeOf(stmt.Dest).Kind() == reflect.Pointer && stmt.Dest == stmt.Model
	if isNew || isSave {
		ctx := stmt.Context
		if _, inTx := stmt.ConnPool.(gorm.TxCommitter); inTx && !instead.IsGORMs(stmt) {
			ctx = txctx.With(ctx, instead.Handle(stmt))
		}
		for row := range instead.RowsOf(stmt) {
			if row.Kind() != reflect.Struct || !row.CanAddr() {
				return false, nil // GORM needs a pointer, as the error says
			}
			u := row.Addr().Interface().(UserModel)
			u.Base().tidy()
			if err := hooks.Fire(ctx, hooks.HookBeforeSave, u); err != nil {
				return false, err
			}
		}
		isAsked = true
	}
	return isAsked, takePassword(stmt)
}

// takePassword puts the hash of a new password into the statement.
func takePassword(stmt *gorm.Statement) error {
	isNamed := func(name string) bool { return strings.EqualFold(name, "password") }
	if slices.ContainsFunc(stmt.Omits, isNamed) {
		return nil
	}
	if len(stmt.Selects) > 0 && !slices.Contains(stmt.Selects, "*") {
		if !slices.ContainsFunc(stmt.Selects, isNamed) {
			return nil
		}
		stmt.Selects = append(slices.Clone(stmt.Selects), "password_hash")
	}
	values, isMap := stmt.Dest.(map[string]any)
	if at, ok := stmt.Dest.(*map[string]any); ok {
		values, isMap = *at, true
	}
	if isMap {
		values = maps.Clone(values)
		for name, value := range values {
			if !isNamed(name) {
				continue
			}
			password, isText := value.(string)
			if !isText {
				return refusal.On("password", "The password has to be a text.")
			}
			hash, err := newHash(password)
			if err != nil {
				return err
			}
			delete(values, name)
			values["password_hash"] = hash
		}
		stmt.Dest = values
		return nil
	}
	rows := reflect.Indirect(reflect.ValueOf(stmt.Dest))
	if rows.Kind() == reflect.Struct && !rows.CanAddr() { // db.Model(&ada).Updates(auth.User{…})
		own := reflect.New(rows.Type())
		own.Elem().Set(rows)
		stmt.Dest, rows = own.Interface(), own.Elem()
	}
	take := func(row reflect.Value) error {
		if row = reflect.Indirect(row); !row.IsValid() || !row.CanAddr() {
			return nil
		}
		u, isAccount := row.Addr().Interface().(UserModel)
		if !isAccount || u.Base().Password == "" {
			return nil
		}
		hash, err := newHash(u.Base().Password)
		if err == nil {
			u.Base().PasswordHash, u.Base().Password = hash, ""
		}
		return err
	}
	if k := rows.Kind(); k != reflect.Slice && k != reflect.Array {
		return take(rows)
	}
	for i := range rows.Len() {
		if err := take(rows.Index(i)); err != nil {
			return err
		}
	}
	return nil
}

func newHash(password string) (string, error) {
	if problem := PasswordProblem(password); problem != "" {
		return "", refusal.On("password", "%s", problem)
	}
	return HashPassword(password)
}

// PasswordProblem says why a password is refused, or "". bcrypt cannot take over 72 bytes.
func PasswordProblem(password string) string {
	switch {
	case utf8.RuneCountInString(password) < 8:
		return "The password must have at least 8 characters."
	case len(password) > 72:
		return "The password is too long. Use at most 72 characters, or fewer with accents or emoji."
	}
	return ""
}

const (
	NoEmail    = "Enter an email address such as ada@example.com."
	NoPassword = "Password is required."
	NoTimeZone = "There is no such time zone."
)

// A server need not know the time zones, so this is only what the name of one looks like. The browser knows which there are.
var timeZoneName = regexp.MustCompile(`^[A-Za-z0-9_+/-]{0,64}$`)

func ValidTimeZone(name string) bool { return timeZoneName.MatchString(name) }

func (u *User) tidy() {
	u.Email, u.Role = NormalizeEmail(u.Email), strings.ToLower(strings.TrimSpace(u.Role))
	u.FirstName, u.LastName = strings.TrimSpace(u.FirstName), strings.TrimSpace(u.LastName)
}

// check refuses an account that could not be used. before is what is stored, or nil for a new one.
func check(tx *gorm.DB, u, before *User) error {
	switch {
	case !ValidEmail(u.Email):
		return refusal.On("email", NoEmail)
	case u.PasswordHash == "":
		return refusal.On("password", NoPassword)
	case !ValidTimeZone(u.TimeZone):
		return refusal.On("time_zone", NoTimeZone)
	}
	if u.Role != "" && (before == nil || u.Role != before.Role) && hasGroups(tx) {
		var n int64
		if err := tx.Table(GroupTable).Where("name = ?", u.Role).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return refusal.On("role", "Unknown group: %s", u.Role)
		}
	}
	if before != nil && !(u.IsSuperuser && u.IsActive) {
		return notTheLast(tx, before)
	}
	return nil
}

// notTheLast refuses a change after which nobody could do everything any more.
func notTheLast(tx *gorm.DB, u *User) error {
	if !u.IsSuperuser || !u.IsActive {
		return nil
	}
	var others int64
	if err := tx.Model(NewUser()).Where("is_superuser = ? AND is_active = ? AND id <> ?", true, true, u.ID).Count(&others).Error; err != nil {
		return err
	}
	if others == 0 {
		return refusal.New("%s is the last superuser. Make somebody else a superuser first.", u.Email)
	}
	return nil
}

// stored is a store for a row whose statement has called the methods of the project's model already.
func stored(tx *gorm.DB) *UserStore {
	return NewUserStore(tx.Session(&gorm.Session{SkipHooks: true}))
}

// signals is the context for those of a statement, which see what a transaction of the project has written so far.
func signals(tx *gorm.DB, end *instead.End) context.Context {
	if end.In != nil {
		return txctx.With(tx.Statement.Context, end.In)
	}
	return tx.Statement.Context
}

// ask lets the project look at an account, unless prepare has done that.
func ask(ctx context.Context, end *instead.End, u UserModel) error {
	u.Base().tidy()
	if end.IsAsked {
		return nil
	}
	err := hooks.Fire(ctx, hooks.HookBeforeSave, u)
	u.Base().tidy()
	return err
}

func addAccount(tx *gorm.DB, end *instead.End, u UserModel) error {
	ctx := signals(tx, end)
	if err := ask(ctx, end, u); err != nil {
		return err
	}
	if err := check(tx, u.Base(), nil); err != nil {
		return err
	}
	if err := stored(tx).Create(tx.Statement.Context, u); err != nil {
		return err
	}
	end.Stored(func() { _ = hooks.Fire(ctx, hooks.HookAfterSave, u) })
	return nil
}

func changeAccount(tx *gorm.DB, end *instead.End, u, before UserModel) error {
	ctx := signals(tx, end)
	if err := ask(ctx, end, u); err != nil {
		return err
	}
	if err := check(tx, u.Base(), before.Base()); err != nil {
		return err
	}
	if err := stored(tx).Save(tx.Statement.Context, u); err != nil {
		return err
	}
	end.Stored(func() { _ = hooks.Fire(ctx, hooks.HookAfterSave, u) })
	return nil
}

func removeAccount(tx *gorm.DB, end *instead.End, u UserModel) error {
	if err := notTheLast(tx, u.Base()); err != nil {
		return err
	}
	if err := stored(tx).Delete(tx.Statement.Context, u.Base().ID); err != nil {
		return err
	}
	ctx := signals(tx, end)
	end.Stored(func() { _ = hooks.Fire(ctx, hooks.HookAfterDelete, u) })
	return nil
}
