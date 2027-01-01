package tests

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/rbac"
)

type member struct {
	auth.User
	Phone string `json:"phone"`
	saved int
}

func (m *member) BeforeSave(*gorm.DB) error { m.saved++; return nil }

// signsIn returns the cookie of a new session, or "".
func signsIn(app *project, email, password string) string {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/api/login", strings.NewReader(fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)))
	r.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookieName && w.Code == 200 {
			return c.Value
		}
	}
	return ""
}

func may(app *project, cookie, path string) bool {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/admin/api"+path, nil)
	r.Header.Set("Cookie", auth.SessionCookieName+"="+cookie)
	app.Handler().ServeHTTP(w, r)
	return w.Code == 200
}

func TestAccountsWithGORM(t *testing.T) {
	const password = "a long password"
	p := newProject(t, gotail.Config{AuthUserModel: &member{}}, map[string]string{"section.html": ``}, &section{})
	defer hooks.Reset()
	db := p.DB()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var heard []string
	hooks.BeforeSave(func(_ context.Context, m *member) error {
		if m.Phone == "no" {
			return errors.New("this is no number")
		}
		return nil
	})
	hooks.AfterSave(func(_ context.Context, m *member) error { heard = append(heard, "saved "+m.Email+m.Phone); return nil })
	hooks.AfterDelete(func(_ context.Context, u *auth.User) error { heard = append(heard, "deleted "+u.Email); return nil })
	expect := func(want ...string) {
		t.Helper()
		if !slices.Equal(heard, want) {
			t.Errorf("the signals are %q, want %q", heard, want)
		}
		heard = nil
	}

	boss := member{User: auth.User{Email: " Boss@Example.com", Password: password, IsSuperuser: true, IsActive: true}, Phone: "1"}
	must(db.Create(&boss).Error)
	if boss.ID == 0 || boss.Email != "boss@example.com" || boss.Password != "" || boss.PasswordHash == "" || boss.saved != 1 {
		t.Errorf("the new account is %+v", boss)
	}
	expect("saved boss@example.com1")
	bosses := signsIn(p, "Boss@example.com", password)
	if !may(p, bosses, "/users") {
		t.Error("the first superuser cannot sign in")
	}
	ada := member{User: auth.User{Email: "ada@example.com", Password: password, Role: " Editor ", IsActive: true}, Phone: "2"}
	bob := member{User: auth.User{Email: "bob@example.com", Password: password, IsActive: true}}
	must(db.Create([]*member{&ada, &bob}).Error)
	expect("saved ada@example.com2", "saved bob@example.com")
	all := func() string {
		t.Helper()
		var found []member
		must(db.Order("id").Find(&found).Error)
		return fmt.Sprint(found)
	}
	before := all()

	change := func(of member, what func(m *member)) error { what(&of); return db.Save(&of).Error }
	fresh := func(what func(u *auth.User)) error {
		m := member{User: auth.User{Email: "new@example.com", Password: password, IsActive: true}}
		what(&m.User)
		err := db.Create(&m).Error
		if err != nil && (m.ID != 0 || m.PasswordHash != "") {
			t.Errorf("after an error the account looks as if it was stored: %+v", m)
		}
		return err
	}
	for what, c := range map[string]struct {
		err  error
		says string
	}{
		"no password":                 {fresh(func(u *auth.User) { u.Password = "" }), auth.NoPassword},
		"a short password":            {fresh(func(u *auth.User) { u.Password = "x" }), "at least 8 characters"},
		"no address":                  {fresh(func(u *auth.User) { u.Email = "ada" }), auth.NoEmail},
		"a taken address":             {fresh(func(u *auth.User) { u.Email = "ADA@example.com" }), "already taken"},
		"an unknown group":            {fresh(func(u *auth.User) { u.Role = "pilots" }), "Unknown group: pilots"},
		"no time zone":                {fresh(func(u *auth.User) { u.TimeZone = "Here & there" }), auth.NoTimeZone},
		"a signal refuses":            {change(ada, func(m *member) { m.Phone = "no" }), "this is no number"},
		"Save with a short password":  {change(ada, func(m *member) { m.Password = "y" }), "at least 8 characters"},
		"Save without the hash":       {change(ada, func(m *member) { m.PasswordHash = "" }), auth.NoPassword},
		"Update to a short password":  {db.Model(&ada).Update("password", "z").Error, "at least 8 characters"},
		"Update with a condition":     {db.Model(&member{}).Where("email = ?", ada.Email).Update("role", "pilots").Error, "Unknown group: pilots"},
		"UpdateColumn":                {db.Model(&ada).UpdateColumn("email", "nothing").Error, auth.NoEmail},
		"Updates with a struct":       {db.Model(&ada).Updates(auth.User{Email: "bob@example.com"}).Error, "already taken"},
		"a field that is not there":   {db.Model(&ada).Updates(map[string]any{"fon": "3"}).Error, `has no field "fon"`},
		"the last superuser inactive": {db.Model(&boss).Update("is_active", false).Error, "is the last superuser"},
		"the last superuser no more":  {change(boss, func(m *member) { m.IsSuperuser = false }), "is the last superuser"},
		"the last superuser deleted":  {db.Delete(&boss).Error, "is the last superuser"},
		"everybody deleted":           {db.Where("id > 0").Delete(&member{}).Error, "is the last superuser"},
		"a list with a wrong one":     {db.Create([]*member{{User: auth.User{Email: "c@example.com", Password: password}}, {User: auth.User{Email: "d@example.com"}}}).Error, auth.NoPassword},
	} {
		if c.err == nil || !strings.Contains(c.err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", what, c.err, c.says)
		}
	}
	if now := all(); now != before {
		t.Errorf("what was refused is stored:\n%s\nand before it was\n%s", now, before)
	}
	expect()

	// A new password ends the sessions, whichever way it comes.
	for i, set := range []func(password string) error{
		func(password string) error { ada.Password = password; return db.Save(&ada).Error },
		func(password string) error { return db.Model(&ada).Update("password", password).Error },
		func(password string) error { return db.Model(&ada).Updates(auth.User{Password: password}).Error },
		func(password string) error {
			return db.Model(&ada).Select("Password").Updates(&member{User: auth.User{Password: password, FirstName: "Nobody"}}).Error
		},
		func(password string) error {
			return db.Model(&member{}).Where("email = ?", ada.Email).Updates(map[string]any{"Password": password}).Error
		},
	} {
		must(db.First(&ada, ada.ID).Error)
		old := password
		if i > 0 {
			old = fmt.Sprint("another password ", i-1)
		}
		session, now := signsIn(p, ada.Email, old), fmt.Sprint("another password ", i)
		if !may(p, session, "/pages") {
			t.Fatalf("way %d: the old password does not work", i)
		}
		must(set(now))
		if may(p, session, "/pages") || signsIn(p, ada.Email, old) != "" || signsIn(p, ada.Email, now) == "" || ada.Password != "" || ada.FirstName != "" {
			t.Errorf("way %d: the password is not another one, or the session goes on, or there is more in %+v", i, ada)
		}
	}
	heard = nil

	must(db.First(&ada, ada.ID).Error)
	session := signsIn(p, ada.Email, "another password 4")
	must(db.Model(&ada).Updates(map[string]any{"role": "VIEWER", "phone": "4"}).Error)
	if ada.Role != "viewer" || !may(p, session, "/users") {
		t.Errorf("in another group, %q, she may not see the accounts", ada.Role)
	}
	expect("saved ada@example.com4")
	must(db.Model(&ada).Update("is_active", false).Error)
	var sessions int64
	must(db.Table("gotail_sessions").Where("user_id = ?", ada.ID).Count(&sessions).Error)
	if may(p, session, "/pages") || sessions != 0 {
		t.Errorf("an inactive account has %d sessions", sessions)
	}
	heard = nil
	must(db.Delete(&bob).Error)
	expect("deleted bob@example.com")

	// An account from another program comes with its hash, and the address may be there already.
	imported := []member{{User: auth.User{Email: "ada@example.com", PasswordHash: ada.PasswordHash}}, {User: auth.User{Email: "eve@example.com", PasswordHash: boss.PasswordHash, IsActive: true, Role: "editor"}}}
	must(db.Clauses(clause.OnConflict{DoNothing: true}).Create(&imported).Error)
	if imported[0].ID != 0 || imported[1].ID == 0 || signsIn(p, "eve@example.com", password) == "" {
		t.Errorf("imported: %+v", imported)
	}
}

// On SQLite only one can write at a time, and a signal may write something as well.
func TestASignalSavesSomethingForANewAccount(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"section.html": ``}, &section{})
	defer hooks.Reset()
	db := p.DB()
	type welcome struct {
		ID   uint
		Name string
	}
	if err := db.AutoMigrate(&welcome{}); err != nil {
		t.Fatal(err)
	}
	hooks.BeforeSave(func(ctx context.Context, u *auth.User) error {
		return db.WithContext(ctx).Create(&welcome{Name: u.FirstName}).Error
	})
	ada := auth.User{Email: "ada@example.com", Password: "a long password", FirstName: "Ada"}
	err := db.Create(&ada).Error
	ada.FirstName = "Eve"
	err = errors.Join(err, db.Save(&ada).Error)
	var names []string
	if err := errors.Join(err, db.Model(&welcome{}).Order("id").Pluck("name", &names).Error); err != nil || !slices.Equal(names, []string{"Ada", "Eve"}) {
		t.Errorf("%v, and the signal has stored %q", err, names)
	}
}

func TestGroupsWithGORM(t *testing.T) {
	const password = "a long password"
	p := newProject(t, gotail.Config{}, map[string]string{"section.html": ``}, &section{})
	db := p.DB()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	press := rbac.Role{Name: " Press ", DisplayName: "Press", Permissions: []rbac.Perm{rbac.PermPageView, rbac.PermAdminAccess, rbac.PermPageView}}
	must(db.Create(&press).Error)
	read := func(name string) string {
		t.Helper()
		var found []rbac.Role
		must(db.Where("name = ?", name).Find(&found).Error)
		if len(found) == 0 {
			return "nothing"
		}
		return fmt.Sprint(found[0].DisplayName, " ", found[0].Permissions)
	}
	if got := read("press"); press.Name != "press" || got != "Press [admin:access page:view]" {
		t.Errorf("the new group %q is %s", press.Name, got)
	}
	eve := auth.User{Email: "eve@example.com", Password: password, IsActive: true, Role: "press"}
	must(db.Create(&eve).Error)
	session := signsIn(p, eve.Email, password)
	if !may(p, session, "/pages") || may(p, session, "/users") {
		t.Error("the new group does not count at once")
	}

	for what, c := range map[string]struct {
		err  error
		says string
	}{
		"a taken name":           {db.Create(&rbac.Role{Name: "editor"}).Error, "already uses that identifier"},
		"no name":                {db.Create(&rbac.Role{Name: "1 & 2"}).Error, "must start with a letter"},
		"an unknown permission":  {db.Create(&rbac.Role{Name: "wizards", Permissions: []rbac.Perm{"wizard:cast"}}).Error, "There is no permission “wizard:cast”"},
		"Save with an unknown":   {db.Save(&rbac.Role{Name: "press", Permissions: []rbac.Perm{"wizard:cast"}}).Error, "There is no permission"},
		"permissions as a text":  {db.Model(&press).Update("permissions", "page:view").Error, "are a []rbac.Perm"},
		"renamed to a taken one": {db.Model(&rbac.Role{Name: "press"}).Update("name", "editor").Error, "already uses that identifier"},
		"deleted while in use":   {db.Delete(&press).Error, "1 account(s) still use this group"},
	} {
		if c.err == nil || !strings.Contains(c.err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", what, c.err, c.says)
		}
	}
	if got := read("press"); got != "Press [admin:access page:view]" {
		t.Errorf("after what was refused the group is %s", got)
	}

	press = rbac.Role{}
	must(db.Where("name = ?", "press").First(&press).Error)
	press.Permissions = append(press.Permissions, rbac.PermUserView)
	must(db.Save(&press).Error)
	if got := read("press"); got != "Press [admin:access page:view user:view]" || !may(p, session, "/users") {
		t.Errorf("with one more permission the group is %s", got)
	}
	must(db.Model(&press).Update("display_name", "The press").Error)
	if got := read("press"); got != "The press [admin:access page:view user:view]" {
		t.Errorf("another label: %s", got)
	}
	must(db.Model(&press).Updates(rbac.Role{Permissions: []rbac.Perm{rbac.PermAdminAccess, rbac.PermUserView}}).Error)
	if got := read("press"); got != "The press [admin:access user:view]" || may(p, session, "/pages") {
		t.Errorf("with other permissions: %s", got)
	}
	must(db.Model(&press).Update("name", "News-desk").Error)
	must(db.First(&eve, eve.ID).Error)
	if press.Name != "news-desk" || eve.Role != "news-desk" || read("press") != "nothing" || read("news-desk") != "The press [admin:access user:view]" || !may(p, session, "/users") {
		t.Errorf("renamed: %q with %s, and the account is in %q", press.Name, read("news-desk"), eve.Role)
	}

	// At every start of a program.
	for range 2 {
		again := rbac.Role{Name: "pilots", DisplayName: "Pilots", Permissions: []rbac.Perm{rbac.PermAdminAccess}}
		must(db.FirstOrCreate(&again).Error)
		if got := read("pilots"); got != "Pilots [admin:access]" {
			t.Errorf("FirstOrCreate: %s", got)
		}
	}
	must(db.Where("name = ?", "pilots").Delete(&rbac.Role{}).Error)
	var left int64
	must(db.Model(&rbac.RolePermission{}).Where("role_name IN ?", []string{"pilots", "press"}).Count(&left).Error)
	if left != 0 || read("pilots") != "nothing" {
		t.Errorf("%d permissions are left of groups that are gone", left)
	}

	err := db.Transaction(func(tx *gorm.DB) error {
		return errors.Join(tx.Create(&rbac.Role{Name: "half"}).Error, tx.Create(&auth.User{Email: "half@example.com", Password: password, Role: "half"}).Error, errors.New("something else has failed"))
	})
	var half int64
	must(db.Model(&auth.User{}).Where("email = ?", "half@example.com").Count(&half).Error)
	if err == nil || err.Error() != "something else has failed" || half != 0 || read("half") != "nothing" {
		t.Errorf("a transaction that fails: %v, and %d accounts", err, half)
	}
}
