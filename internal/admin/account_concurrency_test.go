package admin_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/rbac"
	"gotail.org/internal/instead"
)

// blockedBody gives a request body only when release is closed. It lets a test hold a handler
// after it has read the URL and loaded the object, then let an administrator change that
// object before the body arrives.
type blockedBody struct {
	io.Reader
	once           sync.Once
	ready, release chan struct{}
}

func (g *blockedBody) Read(p []byte) (int, error) {
	g.once.Do(func() {
		close(g.ready)
		<-g.release
	})
	return g.Reader.Read(p)
}

// startStaleSave starts a save whose body waits until release is called.
func startStaleSave(t *testing.T, env *testEnv, path, cookie, body string) (release func(), done <-chan int) {
	t.Helper()
	return startStaleRequest(t, env, "PUT", path, cookie, body)
}

// startStaleRequest starts a request whose JSON body waits until release is called.
func startStaleRequest(t *testing.T, env *testEnv, method, path, cookie, body string) (release func(), done <-chan int) {
	t.Helper()
	g := &blockedBody{Reader: strings.NewReader(body), ready: make(chan struct{}), release: make(chan struct{})}
	req := httptest.NewRequest(method, path, g)
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	w := httptest.NewRecorder()
	ch := make(chan int, 1)
	go func() {
		env.server.Handler().ServeHTTP(w, req)
		ch <- w.Code
	}()
	select {
	case <-g.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the save never reached its body")
	}
	return func() { close(g.release) }, ch
}

func TestAStaleProfileSaveCannotUndoPasswordReset(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")
	path := fmt.Sprintf("/admin/api/users/%d", id)
	release, done := startStaleSave(t, env, path, env.editor, `{"first_name":"Stale"}`)
	if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"password": "a-brand-new-password"}); w.Code != http.StatusOK {
		t.Fatalf("admin password reset: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusUnauthorized {
		t.Errorf("stale self save after a password reset = %d, want 401", code)
	}
	var u auth.User
	if err := env.db.Where("id = ?", id).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	if auth.CheckPassword(u.PasswordHash, "pw-editor") || !auth.CheckPassword(u.PasswordHash, "a-brand-new-password") {
		t.Error("the stale save replaced the administrator's new password")
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", env.editor, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("the old session after the reset = %d, want 401", w.Code)
	}
}

func TestASelfPasswordChangeInFlightCannotOutrunAnAdminReset(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")
	path := fmt.Sprintf("/admin/api/users/%d", id)
	release, done := startStaleSave(t, env, path, env.editor, `{"password":"attacker-chosen-pw"}`)
	if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"password": "admin-chosen-pw-1"}); w.Code != http.StatusOK {
		t.Fatalf("admin password reset: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusUnauthorized {
		t.Errorf("stale self password change after a reset = %d, want 401", code)
	}
	var u auth.User
	if err := env.db.Where("id = ?", id).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	if auth.CheckPassword(u.PasswordHash, "attacker-chosen-pw") || !auth.CheckPassword(u.PasswordHash, "admin-chosen-pw-1") {
		t.Error("a stale self save changed the password chosen by the administrator")
	}
	if w, _ := doJSON(t, env, "GET", "/admin/api/me", env.editor, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("the old session after the reset = %d, want 401", w.Code)
	}
}

func TestAStaleProfileSaveCannotUndoDeactivation(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")
	path := fmt.Sprintf("/admin/api/users/%d", id)
	release, done := startStaleSave(t, env, path, env.editor, `{"first_name":"Stale"}`)
	if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"is_active": ""}); w.Code != http.StatusOK {
		t.Fatalf("admin deactivation: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusUnauthorized {
		t.Errorf("stale self save after deactivation = %d, want 401", code)
	}
	var u auth.User
	if err := env.db.Where("id = ?", id).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	if u.IsActive {
		t.Error("the stale save reactivated the deactivated account")
	}
}

func TestAStaleProfileSaveCannotUndoADemotion(t *testing.T) {
	env := newEnv(t)
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "boss@test.dev", "password": "pw-boss-1", "role": rbac.RoleAdmin, "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create admin-role account: %d %v", w.Code, out)
	}
	boss := signIn(t, env, "boss@test.dev", "pw-boss-1")
	id := accountID(t, env, "boss@test.dev")
	path := fmt.Sprintf("/admin/api/users/%d", id)
	release, done := startStaleSave(t, env, path, boss, `{"first_name":"Stale"}`)
	if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"role": rbac.RoleViewer}); w.Code != http.StatusOK {
		t.Fatalf("role demotion: %d %v", w.Code, out)
	}
	release()
	<-done
	var u auth.User
	if err := env.db.Where("id = ?", id).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	if u.Role != rbac.RoleViewer {
		t.Errorf("role after the stale save = %q, want %q", u.Role, rbac.RoleViewer)
	}
}

func TestAStaleProfileSaveCannotResurrectADeletedAccount(t *testing.T) {
	env := newEnv(t)
	id := accountID(t, env, "editor@test.dev")
	path := fmt.Sprintf("/admin/api/users/%d", id)
	release, done := startStaleSave(t, env, path, env.editor, `{"first_name":"Back"}`)
	if w, out := doJSON(t, env, "DELETE", path, env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatalf("admin delete: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusUnauthorized && code != http.StatusNotFound {
		t.Errorf("stale self save after delete = %d, want 401 or 404", code)
	}
	var n int64
	if err := env.db.Model(&auth.User{}).Where("id = ?", id).Count(&n).Error; err != nil || n != 0 {
		t.Errorf("rows with the deleted id = %d (%v), want none", n, err)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/login", "", map[string]string{"email": "editor@test.dev", "password": "pw-editor"}); w.Code == http.StatusOK {
		t.Error("the deleted account signed in again")
	}
}

func TestADemotedSuperuserCannotFinishAnOldPrivilegeGrant(t *testing.T) {
	env := newEnv(t)
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "second-admin@test.dev", "password": "pw-second-admin", "is_superuser": "1", "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create second superuser: %d %v", w.Code, out)
	}
	second := signIn(t, env, "second-admin@test.dev", "pw-second-admin")
	secondID := accountID(t, env, "second-admin@test.dev")
	editorID := accountID(t, env, "editor@test.dev")
	editorPath := fmt.Sprintf("/admin/api/users/%d", editorID)
	release, done := startStaleSave(t, env, editorPath, second, `{"is_superuser":"1"}`)
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", secondID), env.admin, map[string]string{"is_superuser": ""}); w.Code != http.StatusOK {
		t.Fatalf("demote second superuser: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusForbidden {
		t.Errorf("a demoted superuser finished a delayed privilege grant: %d, want 403", code)
	}
	var u auth.User
	if err := env.db.Where("id = ?", editorID).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	if u.IsSuperuser {
		t.Error("the delayed save made the editor a superuser after the caller was demoted")
	}
}

func TestAStaleRoleSaveCannotRestoreRemovedPermissions(t *testing.T) {
	env := newEnv(t)
	if w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, map[string]any{
		"name": "staff", "display_name": "Staff",
		"permissions": []string{rbac.PermAdminAccess.Key(), rbac.PermSettingsView.Key(), rbac.PermSettingsEdit.Key(), rbac.PermPageView.Key()},
	}); w.Code != http.StatusCreated {
		t.Fatalf("create staff: %d %v", w.Code, out)
	}
	staff := addAccount(t, env, "staff@test.dev", "staff")
	body := `{"name":"staff","display_name":"Staff","description":"keep","permissions":["admin:access","settings:view","settings:edit","page:view"]}`
	release, done := startStaleSave(t, env, "/admin/api/roles/staff", staff, body)
	if w, out := doJSON(t, env, "PUT", "/admin/api/roles/staff", env.admin, map[string]any{
		"name": "staff", "display_name": "Staff", "permissions": []string{rbac.PermAdminAccess.Key()},
	}); w.Code != http.StatusOK {
		t.Fatalf("strip staff: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusForbidden {
		t.Errorf("stale role save after the strip = %d, want 403", code)
	}
	role, err := rbac.NewStore(env.db, nil).Role("staff")
	if err != nil {
		t.Fatal(err)
	}
	if len(role.Permissions) != 1 || role.Permissions[0] != rbac.PermAdminAccess {
		t.Errorf("permissions after the stale save = %v, want just admin:access", rbac.Keys(role.Permissions))
	}
}

func TestTwoSuperusersCannotDeactivateEachOther(t *testing.T) {
	env := newEnv(t)
	if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
		"email": "second-admin@test.dev", "password": "pw-second-admin", "is_superuser": "1", "is_active": "1",
	}); w.Code != http.StatusCreated {
		t.Fatalf("create second superuser: %d %v", w.Code, out)
	}
	second := signIn(t, env, "second-admin@test.dev", "pw-second-admin")
	firstID, secondID := accountID(t, env, "admin@test.dev"), accountID(t, env, "second-admin@test.dev")
	for attempt := range 10 {
		if err := env.db.Table("gotail_users").Where("id IN ?", []uint{firstID, secondID}).
			Updates(map[string]any{"is_superuser": true, "is_active": true}).Error; err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		codes := make([]int, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			w, _ := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", secondID), env.admin, map[string]string{"is_active": ""})
			codes[0] = w.Code
		}()
		go func() {
			defer wg.Done()
			<-start
			w, _ := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", firstID), second, map[string]string{"is_active": ""})
			codes[1] = w.Code
		}()
		close(start)
		wg.Wait()
		var active int64
		if err := env.db.Model(&auth.User{}).Where("is_superuser = ? AND is_active = ?", true, true).Count(&active).Error; err != nil {
			t.Fatal(err)
		}
		if active == 0 {
			t.Fatalf("attempt %d: both superusers deactivated, codes %v", attempt, codes)
		}
	}
}

func TestAPageEditCannotFinishAfterDeactivation(t *testing.T) {
	env := newEnv(t)
	editorID := accountID(t, env, "editor@test.dev")
	id := newTestPage(t, env, "alpha")
	path := "/admin/api/pages/" + id
	release, done := startStaleRequest(t, env, "PUT", path, env.editor,
		`{"title":"After deactivation","slug":"alpha","body":"stream-json"}`)
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", editorID), env.admin, map[string]string{"is_active": ""}); w.Code != http.StatusOK {
		t.Fatalf("deactivate editor: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusUnauthorized {
		t.Errorf("page edit after deactivation = %d, want 401", code)
	}
	var title string
	if err := env.db.Table("gotail_pages").Where("id = ?", id).Select("title").Scan(&title).Error; err != nil {
		t.Fatal(err)
	}
	if title == "After deactivation" {
		t.Error("a page edit by a deactivated account was saved")
	}
}

func TestABulkPublishCannotFinishAfterDemotion(t *testing.T) {
	env := newEnv(t)
	boss := addAccount(t, env, "boss@test.dev", rbac.RoleAdmin)
	bossID := accountID(t, env, "boss@test.dev")
	id := newTestPage(t, env, "delta")
	release, done := startStaleRequest(t, env, "POST", "/admin/api/pages/bulk", boss,
		fmt.Sprintf(`{"action":"publish","ids":[%s]}`, id))
	if w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", bossID), env.admin, map[string]string{"role": rbac.RoleViewer}); w.Code != http.StatusOK {
		t.Fatalf("demote boss: %d %v", w.Code, out)
	}
	release()
	if code := <-done; code != http.StatusForbidden {
		t.Errorf("bulk publish after demotion = %d, want 403", code)
	}
	var live bool
	if err := env.db.Table("gotail_pages").Where("id = ?", id).Select("live").Scan(&live).Error; err != nil {
		t.Fatal(err)
	}
	if live {
		t.Error("a bulk publish by an account moved to viewer made the page live")
	}
}

// A project may use a single connection, and a signal may use the database: neither may wait for
// the lock on the accounts.
func TestAnAccountIsNotLockedWhileASignalRuns(t *testing.T) {
	env := newEnv(t)
	addAccount(t, env, "signal@test.dev", rbac.RoleEditor)
	hooks.BeforeSave(func(ctx context.Context, u *auth.User) error {
		if u.Email != "signal@test.dev" {
			return nil // of another test
		}
		return env.db.WithContext(ctx).Create(&author{Name: "a note about " + u.Email}).Error
	})
	pool, err := env.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	path := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "signal@test.dev"))
	for _, change := range []map[string]string{{"first_name": "Ann"}, {"role": rbac.RoleViewer}, {"password": "another-long-one"}} {
		code := make(chan int, 1)
		go func() {
			w, _ := doJSON(t, env, "PUT", path, env.admin, change)
			code <- w.Code
		}()
		select {
		case got := <-code:
			if got != http.StatusOK {
				t.Errorf("saving %v: %d", change, got)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("saving %v waits for itself", change)
		}
	}
}

// Somebody else is a moment faster: the signal does what they do, after the account has been read.
func TestASaveUndoesNothingThatHasHappenedMeanwhile(t *testing.T) {
	env := newEnv(t)
	var meanwhile func()
	hooks.BeforeSave(func(_ context.Context, u *auth.User) error {
		if u.Email == "slow@test.dev" {
			meanwhile()
		}
		return nil
	})
	users := func(email string) *auth.User {
		t.Helper()
		u, err := auth.NewUserStore(env.db).ByEmail(t.Context(), email)
		if err != nil {
			t.Fatal(err)
		}
		return u.Base()
	}
	set := func(email string, values map[string]any) {
		if err := instead.Own(env.db).Model(&auth.User{}).Where("email = ?", email).UpdateColumns(values).Error; err != nil {
			t.Error(err)
		}
	}
	const slow, caller = "slow@test.dev", "caller@test.dev"
	for what, c := range map[string]struct {
		email  string
		values map[string]any
		want   int
	}{
		"deactivated":            {slow, map[string]any{"is_active": false}, http.StatusPreconditionFailed},
		"another group":          {slow, map[string]any{"role": rbac.RoleViewer}, http.StatusPreconditionFailed},
		"a new password":         {slow, map[string]any{"password_hash": "new"}, http.StatusPreconditionFailed},
		"a superuser":            {slow, map[string]any{"is_superuser": true}, http.StatusPreconditionFailed},
		"deleted":                {slow, nil, http.StatusNotFound},
		"the caller is demoted":  {caller, map[string]any{"is_superuser": false}, http.StatusPreconditionFailed},
		"the caller is put out":  {caller, map[string]any{"is_active": false}, http.StatusUnauthorized},
		"the caller is deleted":  {caller, nil, http.StatusUnauthorized},
		"only the name, by them": {slow, map[string]any{"last_name": "Later"}, http.StatusOK},
	} {
		for email, superuser := range map[string]string{slow: "", caller: "1"} {
			if err := env.db.Where("email = ?", email).Delete(&auth.User{}).Error; err != nil {
				t.Fatal(err)
			}
			meanwhile = func() {}
			if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
				"email": email, "password": "long-enough", "role": rbac.RoleEditor, "is_active": "1", "is_superuser": superuser,
			}); w.Code != http.StatusCreated {
				t.Fatalf("%s: %d %v", email, w.Code, out)
			}
		}
		asks, path := signIn(t, env, caller, "long-enough"), fmt.Sprintf("/admin/api/users/%d", users(slow).ID)
		meanwhile = func() {
			if c.values == nil {
				instead.Own(env.db).Where("email = ?", c.email).Delete(&auth.User{})
			} else {
				set(c.email, c.values)
			}
		}
		if w, out := doJSON(t, env, "PUT", path, asks, map[string]string{"first_name": "Slow"}); w.Code != c.want {
			t.Errorf("%s: %d %v, want %d", what, w.Code, out, c.want)
		}
		var now auth.User
		env.db.Where("email = ?", slow).Limit(1).Find(&now)
		if saved := now.FirstName == "Slow"; saved != (c.want == http.StatusOK) {
			t.Errorf("%s: the account is %+v", what, now)
		}
		if c.email == slow && (now.ID != 0) != (c.values != nil) {
			t.Errorf("%s: the account is %+v", what, now)
		}
		if name := c.values["last_name"]; name != nil && now.LastName != name {
			t.Errorf("%s: the last name is %q", what, now.LastName)
		}
	}
}

func TestManySuperusersSaveAtOnce(t *testing.T) {
	env := newEnv(t)
	if env.db.Dialector.Name() != "postgres" {
		t.Skip("SQLite lets one of them write at a time, whatever they lock")
	}
	const many = 6
	var ids [many]uint
	var sessions [many]string
	for i := range many {
		email := fmt.Sprintf("super%d@test.dev", i)
		if w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
			"email": email, "password": "long-enough", "is_superuser": "1", "is_active": "1",
		}); w.Code != http.StatusCreated {
			t.Fatalf("%s: %d %v", email, w.Code, out)
		}
		ids[i], sessions[i] = accountID(t, env, email), signIn(t, env, email, "long-enough")
	}
	var wg sync.WaitGroup
	for i := range many {
		wg.Go(func() {
			for n := range 4 * many {
				w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", ids[(i+n)%many]), sessions[i], map[string]string{"first_name": fmt.Sprint("n", n)})
				if w.Code != http.StatusOK {
					t.Errorf("superuser %d: %d %v", i, w.Code, out)
				}
			}
		})
	}
	wg.Wait()
}

// atOnce sends requests of the first superuser at the same moment, and returns their answers.
func atOnce(t *testing.T, env *testEnv, requests ...[3]any) []string {
	t.Helper()
	answers, start := make([]string, len(requests)), make(chan struct{})
	var asking sync.WaitGroup
	for i, r := range requests {
		asking.Go(func() {
			<-start
			w, out := doJSON(t, env, r[0].(string), r[1].(string), env.admin, r[2])
			answers[i] = fmt.Sprint(w.Code, " ", out["error"])
			if w.Code >= http.StatusInternalServerError {
				t.Errorf("%v %v: %s", r[0], r[1], answers[i])
			}
		})
	}
	close(start)
	asking.Wait()
	return answers
}

func TestNoAccountGetsAGroupThatIsDeletedOrRenamedAtTheSameMoment(t *testing.T) {
	env := newEnv(t)
	group := func(name string) map[string]any {
		return map[string]any{"name": name, "display_name": "Crew", "permissions": []string{"admin:access"}}
	}
	editor := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "editor@test.dev"))
	for n := range 20 {
		ask(t, env, "POST", "/admin/api/roles", group("crew"))
		change := [3]any{"DELETE", "/admin/api/roles/crew", nil}
		if n%2 == 1 {
			change = [3]any{"PUT", "/admin/api/roles/crew", group("sailors")}
		}
		answers := atOnce(t, env, change, [3]any{"PUT", editor, map[string]string{"role": "crew"}},
			[3]any{"POST", "/admin/api/users", map[string]string{"email": fmt.Sprintf("new%d@test.dev", n), "password": "long-enough", "role": "crew", "is_active": "1"}})
		var lost []string
		exists := env.db.Model(&rbac.Role{}).Select("name")
		if err := env.db.Model(&auth.User{}).Where("role <> '' AND role NOT IN (?)", exists).Pluck("email", &lost).Error; err != nil || len(lost) > 0 {
			t.Fatalf("round %d: %v have a group that does not exist, %v: %q", n, lost, err, answers)
		}
		if err := errors.Join(
			env.db.Model(&auth.User{}).Where("role IN ?", []string{"crew", "sailors"}).Update("role", rbac.RoleEditor).Error,
			env.db.Where("name IN ?", []string{"crew", "sailors"}).Delete(&rbac.Role{}).Error,
		); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAGroupIsDeletedWhileSomebodySavesOrRenamesIt(t *testing.T) {
	env := newEnv(t)
	for range 20 {
		crew := map[string]any{"name": "crew", "display_name": "Crew", "permissions": []string{"admin:access", "page:view"}}
		ask(t, env, "POST", "/admin/api/roles", crew)
		renamed := maps.Clone(crew)
		renamed["name"] = "sailors"
		atOnce(t, env, [3]any{"PUT", "/admin/api/roles/crew", crew}, [3]any{"DELETE", "/admin/api/roles/crew", nil}, [3]any{"PUT", "/admin/api/roles/crew", renamed})
		for _, name := range []string{"crew", "sailors"} {
			doJSON(t, env, "DELETE", "/admin/api/roles/"+name, env.admin, nil)
		}
	}
}

func TestAGroupIsRenamedWhileItsMembersAreSaved(t *testing.T) {
	env := newEnv(t)
	if env.db.Dialector.Name() != "postgres" {
		t.Skip("SQLite lets one of them write at a time, whatever they lock")
	}
	group := func(n int) map[string]any {
		return map[string]any{"name": fmt.Sprint("crew-", n), "display_name": "Crew", "permissions": []string{"admin:access", "user:view", "user:manage"}}
	}
	if w, out := doJSON(t, env, "POST", "/admin/api/roles", env.admin, group(0)); w.Code != http.StatusCreated {
		t.Fatalf("create the group: %d %v", w.Code, out)
	}
	const many = 4
	var ids [many]uint
	var sessions [many]string
	for i := range many {
		email := fmt.Sprintf("crew%d@test.dev", i)
		sessions[i] = addAccount(t, env, email, "crew-0")
		ids[i] = accountID(t, env, email)
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	for i := range many {
		wg.Go(func() {
			for n := 0; !stop.Load(); n++ {
				w, out := doJSON(t, env, "PUT", fmt.Sprintf("/admin/api/users/%d", ids[(i+n)%many]), sessions[i], map[string]string{"first_name": fmt.Sprint("n", n)})
				if w.Code >= http.StatusInternalServerError { // it may be refused, in the moment of a rename
					t.Errorf("member %d: %d %v", i, w.Code, out)
				}
			}
		})
	}
	for n := range 60 {
		if w, out := doJSON(t, env, "PUT", fmt.Sprint("/admin/api/roles/crew-", n), env.admin, group(n+1)); w.Code != http.StatusOK {
			t.Errorf("rename %d: %d %v", n, w.Code, out)
			break
		}
	}
	stop.Store(true)
	wg.Wait()
}
