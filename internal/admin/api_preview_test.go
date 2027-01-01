package admin_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
)

// newPreviewEnv has a front end for previews, and a page with something in every field.
func newPreviewEnv(t *testing.T) (env *testEnv, api string) {
	env = newEnv(t)
	at, _ := url.Parse("http://front.test/preview?lang=en")
	env.server.PreviewURL = func(*page.BasePage) *url.URL { return at }
	api = fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": "0", "content_type": "test.ConcertPage", "title": "Concert", "slug": "concert"})["id"])
	ask(t, env, "PUT", api, map[string]string{
		"title": "Concert", "slug": "concert", "text": "Saved", "seats": "7", "starts": "2026-03-14T19:30:00", "day": "2026-03-14",
		"body": streamBodyJSON(map[string]any{"type": "integer", "value": 5})})
	return env, api
}

func keepPreview(t *testing.T, env *testEnv, cookie, api string, vals map[string]string) (link string) {
	t.Helper()
	w, out := doJSON(t, env, "PUT", api+"/preview", cookie, vals)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT %s/preview: %d %s", api, w.Code, w.Body)
	}
	return fmt.Sprint(out["url"])
}

// behind is the page that a link shows, or nil when it has ended.
func behind(t *testing.T, env *testEnv, link string) *concertPage {
	t.Helper()
	at, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	contentType, token, _ := page.PreviewAsked(at)
	p, err := page.NewStore(env.db).GetPreview(context.Background(), contentType, token)
	if errors.Is(err, page.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatalf("%s: %v", link, err)
	}
	return p.(*concertPage)
}

func TestAPreviewTakesAHalfFilledForm(t *testing.T) {
	env, api := newPreviewEnv(t)
	before := ask(t, env, "GET", api, nil)
	_, audited := auditRows(t, env, env.admin, "per_page=1")
	link := keepPreview(t, env, env.editor, api, map[string]string{
		"title": " ", "slug": "Not A Slug", "meta_title": "For search engines", "text": "Typed", "seats": "a lot", "day": "2026-13-45",
		"body": streamBodyJSON(
			map[string]any{"type": "block_quote", "value": map[string]string{"content": ""}},
			map[string]any{"type": "rich_text", "value": "<p>Typed</p>"})})
	if at, _ := url.Parse(link); at.Host != "front.test" || at.Path != "/preview" || at.Query().Get("lang") != "en" || at.Query().Get("content_type") != "test.ConcertPage" {
		t.Errorf("the link is %s", link)
	}
	p := behind(t, env, link)
	if p.Title != "" || p.MetaTitle != "For search engines" || p.Text != "Typed" {
		t.Errorf("the link does not show what is in the form: %+v", p)
	}
	if p.Seats == nil || *p.Seats != 7 || p.Day.Format("2006-01-02") != "2026-03-14" {
		t.Errorf("a value that cannot be saved took the place of the saved one: %v seats, %v", p.Seats, p.Day)
	}
	if len(p.Body.Blocks()) != 1 || p.Body.Blocks()[0].Type() != "rich_text" {
		t.Errorf("the blocks are %+v, want the finished one", p.Body.Blocks())
	}

	after := ask(t, env, "GET", api, nil)
	if after["preview"] != true || fmt.Sprint(before) != fmt.Sprint(after) {
		t.Errorf("a preview changed the page:\n%v\n%v", before, after)
	}
	if _, now := auditRows(t, env, env.admin, "per_page=1"); now != audited {
		t.Errorf("a preview left %d entries in the audit log", now-audited)
	}
}

func TestWhoMayPreview(t *testing.T) {
	env, api := newPreviewEnv(t)
	made := map[string]string{"title": "Made up", "text": "Made up"}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView)
	if p := behind(t, env, keepPreview(t, env, env.editor, api, made)); p.Title != "Concert" || p.Text != "Saved" {
		t.Errorf("an account that may not edit made up a page: %+v", p)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess)
	for cookie, want := range map[string]int{env.editor: http.StatusForbidden, "": http.StatusUnauthorized} {
		if w, _ := doJSON(t, env, "PUT", api+"/preview", cookie, made); w.Code != want {
			t.Errorf("without the permission: %d, want %d", w.Code, want)
		}
	}
	if w, _ := doJSON(t, env, "PUT", "/admin/api/pages/999999/preview", env.admin, made); w.Code != http.StatusNotFound {
		t.Errorf("a page that is not there: %d", w.Code)
	}
}

func TestNoPreviewWithoutAPlaceForIt(t *testing.T) {
	env, api := newPreviewEnv(t)
	refused := func(why string) {
		t.Helper()
		if shown := ask(t, env, "GET", api, nil)["preview"]; shown != false {
			t.Errorf("%s: the editor offers a preview", why)
		}
		if w, _ := doJSON(t, env, "PUT", api+"/preview", env.admin, map[string]string{}); w.Code != http.StatusNotFound {
			t.Errorf("%s: a preview is answered with %d", why, w.Code)
		}
	}
	env.server.PreviewURL = nil
	refused("without a front end")
	env.server.PreviewURL = func(*page.BasePage) *url.URL { return &url.URL{Path: "/preview"} }
	if err := env.db.Exec("UPDATE gotail_pages SET content_type = 'test.Gone' WHERE slug = 'concert'").Error; err != nil {
		t.Fatal(err)
	}
	refused("of a type that is gone")
}

func TestALinkFollowsWhatItsEditorSaves(t *testing.T) {
	env, api := newPreviewEnv(t)
	first := fmt.Sprint(revisionsOf(t, env, api)[0]["id"])
	mine, theirs := keepPreview(t, env, env.admin, api, nil), keepPreview(t, env, env.editor, api, nil)
	shows := func(when, wantMine, wantTheirs string) {
		t.Helper()
		if my, their := behind(t, env, mine).Text, behind(t, env, theirs).Text; my != wantMine || their != wantTheirs {
			t.Errorf("%s: the links show %q and %q, want %q and %q", when, my, their, wantMine, wantTheirs)
		}
	}
	shows("at first", "Saved", "Saved")
	ask(t, env, "PUT", api, map[string]string{"title": "Concert", "slug": "concert", "starts": "2026-03-14T19:30:00", "day": "2026-03-14", "text": "Later"})
	shows("after a save", "Later", "Saved")
	ask(t, env, "POST", api+"/revisions/"+first+"/restore", nil)
	shows("after going back to an earlier version", "Saved", "Saved")

	ask(t, env, "POST", api+"/publish", nil)
	if behind(t, env, mine) != nil || behind(t, env, theirs) != nil {
		t.Error("a link goes on after the page was published")
	}
	ask(t, env, "PUT", api, map[string]string{"title": "Concert", "slug": "concert", "starts": "2026-03-14T19:30:00", "day": "2026-03-14", "text": "Secret"})
	if behind(t, env, mine) != nil {
		t.Error("saving again brought an old link back")
	}
}

func TestALinkNeverShowsWhatSomebodyElseSaved(t *testing.T) {
	env, api := newPreviewEnv(t)
	saves := func(cookie, text string) {
		t.Helper()
		w, _ := doJSON(t, env, "PUT", api, cookie, map[string]string{"title": "Concert", "slug": "concert", "starts": "2026-03-14T19:30:00", "day": "2026-03-14", "text": text})
		if w.Code != http.StatusOK {
			t.Fatalf("saving: %d %s", w.Code, w.Body)
		}
	}
	types := func(text string) string {
		return keepPreview(t, env, env.admin, api, map[string]string{"text": text})
	}
	ask(t, env, "POST", api+"/publish", nil)
	id := strings.TrimPrefix(api, "/admin/api/pages/")
	for name, offline := range map[string]func(){
		"the button": func() { ask(t, env, "POST", api+"/unpublish", nil) },
		"the list": func() {
			n, _ := strconv.Atoi(id)
			ask(t, env, "POST", "/admin/api/pages/bulk", map[string]any{"action": "unpublish", "ids": []int{n}})
		},
	} {
		link := types("Ada writes")
		saves(env.editor, "Ed's secret")
		offline()
		if p := behind(t, env, link); p == nil || p.Text != "Ada writes" {
			t.Errorf("after taking the page offline with %s the link shows %+v", name, p)
		}
		ask(t, env, "POST", api+"/publish", nil)
	}

	// Edits are thrown away: the link goes back to the version that the form began with.
	version := fmt.Sprint(ask(t, env, "GET", api, nil)["version"])
	link := types("Not for others")
	if w, _ := doJSON(t, env, "PUT", api+"/preview?version="+version, env.admin, map[string]string{}); w.Code != http.StatusOK {
		t.Errorf("going back: %d %s", w.Code, w.Body)
	}
	if p := behind(t, env, link); p == nil || p.Text != "Ed's secret" {
		t.Errorf("after throwing the edits away the link shows %+v, want what is saved", p)
	}
	link = types("Not for others")
	saves(env.editor, "Another secret")
	if w, _ := doJSON(t, env, "PUT", api+"/preview?version="+version, env.admin, map[string]string{}); w.Code != http.StatusPreconditionFailed {
		t.Errorf("going back to a version that is gone: %d %s", w.Code, w.Body)
	}
	if p := behind(t, env, link); p != nil {
		t.Errorf("the link shows %q, which somebody else has saved", p.Text)
	}
}

func TestAnAccountThatIsLockedOutHasNoLinks(t *testing.T) {
	env, api := newPreviewEnv(t)
	var ed auth.User
	if err := env.db.First(&ed, "email = ?", "editor@test.dev").Error; err != nil {
		t.Fatal(err)
	}
	account := fmt.Sprint("/admin/api/users/", ed.ID)
	stays, link := keepPreview(t, env, env.admin, api, nil), keepPreview(t, env, env.editor, api, nil)
	ask(t, env, "PUT", account, map[string]string{"email": "editor@test.dev", "first_name": "Edna", "role": rbac.RoleEditor, "is_active": "1"})
	if behind(t, env, link) == nil {
		t.Error("a new name ended the links of an account")
	}
	ask(t, env, "PUT", account, map[string]string{"email": "editor@test.dev", "role": rbac.RoleEditor, "is_active": ""})
	if behind(t, env, link) != nil {
		t.Error("the link of an account that is switched off still works")
	}
	if _, err := page.NewStore(env.db).KeepPreview(context.Background(), &concertPage{BasePage: page.BasePage{ID: 2}}, ed.ID, false); err != nil {
		t.Fatal(err)
	}
	ask(t, env, "DELETE", account, nil)
	var left int64
	if err := env.db.Table("gotail_page_previews").Where("account_id = ?", ed.ID).Count(&left).Error; err != nil || left != 0 {
		t.Errorf("a deleted account has %d links, %v", left, err)
	}
	if behind(t, env, stays) == nil {
		t.Error("the link of another account ended too")
	}
}

// Publishing ends every link to a preview, so an open editor has to notice it.
func TestAnEditorNoticesEveryPublication(t *testing.T) {
	env, api := newPreviewEnv(t)
	seen := map[any]bool{}
	for range 3 {
		ask(t, env, "POST", api+"/publish", nil)
		seen[ask(t, env, "GET", api, nil)["published"]] = true
	}
	if len(seen) != 3 {
		t.Errorf("three publications look like %d: %v", len(seen), seen)
	}
}
