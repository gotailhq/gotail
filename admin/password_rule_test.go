package admin_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gotailhq/gotail/core/auth"
)

func TestPasswordRule(t *testing.T) {
	env := newEnv(t)
	editor := fmt.Sprintf("/admin/api/users/%d", accountID(t, env, "editor@test.dev"))
	for name, c := range map[string]struct {
		password string
		ok       bool
	}{
		"seven characters":    {"1234567", false},
		"seven wide letters":  {"ööööööö", false},
		"eight characters":    {"12345678", true},
		"72 bytes":            {strings.Repeat("x", 72), true},
		"73 bytes":            {strings.Repeat("x", 73), false},
		"spaces are a choice": {"  long  enough  ", true},
	} {
		created, updated := http.StatusCreated, http.StatusOK
		if !c.ok {
			created, updated = http.StatusBadRequest, http.StatusBadRequest
		}
		w, out := doJSON(t, env, "POST", "/admin/api/users", env.admin, map[string]string{
			"email": strings.ReplaceAll(name, " ", "-") + "@test.dev", "password": c.password,
		})
		if w.Code != created {
			t.Errorf("%s, new account: %d %v, want %d", name, w.Code, out, created)
		}
		if w, out := doJSON(t, env, "PUT", editor, env.admin, map[string]string{"password": c.password}); w.Code != updated {
			t.Errorf("%s, changed password: %d %v, want %d", name, w.Code, out, updated)
		}
	}
}

func TestSetupCreatesOneSuperuser(t *testing.T) {
	env := newEnv(t)
	if err := env.db.Where("1 = 1").Delete(&auth.User{}).Error; err != nil {
		t.Fatal(err)
	}
	env.server.SetSetupToken("tok")
	setup := func(i int, password string) int {
		w, _ := doJSON(t, env, "POST", "/admin/api/setup", "", map[string]string{
			"token": "tok", "email": fmt.Sprintf("first%d@test.dev", i), "password": password,
		})
		return w.Code
	}
	if code := setup(0, "short"); code != http.StatusBadRequest {
		t.Errorf("a short password: %d, want 400", code)
	}
	var created atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if setup(i, "long-enough") == http.StatusNoContent {
				created.Add(1)
			}
		})
	}
	wg.Wait()
	if n, err := auth.CountSuperusers(t.Context(), env.db); err != nil || n != 1 || created.Load() != 1 {
		t.Errorf("%d requests succeeded and made %d superusers (%v), want 1", created.Load(), n, err)
	}
}
