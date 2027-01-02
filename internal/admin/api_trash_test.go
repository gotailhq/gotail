package admin_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/internal/trash"
)

// trashList returns the entries of the trash as "Kind title (user)", the newest first.
func trashList(t *testing.T, env *testEnv, cookie, query string) (string, map[string]any) {
	t.Helper()
	w, out := doJSON(t, env, "GET", "/admin/api/trash?"+query, cookie, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("listing the trash: %d %v", w.Code, out)
	}
	var lines []string
	for _, r := range out["rows"].([]any) {
		row := r.(map[string]any)
		lines = append(lines, fmt.Sprintf("%v %v (%v)", row["kind_label"], row["title"], row["deleted_by"]))
	}
	return strings.Join(lines, ", "), out
}

// throwAway deletes something and returns the address of its entry in the trash.
func throwAway(t *testing.T, env *testEnv, cookie, path string) string {
	t.Helper()
	w, out := doJSON(t, env, "DELETE", "/admin/api/"+path, cookie, nil)
	if w.Code != http.StatusOK || out["trashed"] == nil {
		t.Fatalf("DELETE %s: %d %v", path, w.Code, out)
	}
	return fmt.Sprintf("/admin/api/trash/%v", out["trashed"])
}

func restore(t *testing.T, env *testEnv, cookie, entry string, body any) map[string]any {
	t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	w, out := doJSON(t, env, "POST", entry+"/restore", cookie, body)
	if w.Code != http.StatusOK {
		t.Fatalf("restoring %s: %d %v", entry, w.Code, out)
	}
	return out
}

// A table from before GoTail has no AUTOINCREMENT, and SQLite gives the number of its last row away again. The history of a row that code has
// deleted is still there.
func TestANewEntryDoesNotGetTheNumberOfADeletedOne(t *testing.T) {
	env := newEnv(t)
	if env.db.Dialector.Name() == "sqlite" {
		for _, sql := range []string{"DROP TABLE test_authors", "CREATE TABLE test_authors (id INTEGER PRIMARY KEY, name text, bio text, active numeric, deleted_at datetime)"} {
			if err := env.db.Exec(sql).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	add := func(name string) string {
		w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": name, "bio": "Writer"})
		if w.Code != http.StatusCreated {
			t.Fatalf("adding %s: %d %v", name, w.Code, out)
		}
		return fmt.Sprint(out["id"])
	}
	add("Ada")
	ben := add("Ben")
	entry := throwAway(t, env, env.admin, "snippets/test_authors/"+ben)
	carl := add("Carl")
	if n := len(revisionsOf(t, env, "/admin/api/snippets/test_authors/"+carl)); carl == ben || n != 1 {
		t.Errorf("Carl has the number %s with %d versions, and the deleted Ben had %s", carl, n, ben)
	}
	restore(t, env, env.admin, entry, nil)
	if _, out := doJSON(t, env, "GET", "/admin/api/snippets/test_authors/"+ben, env.admin, nil); out["title"] != "Ben" {
		t.Errorf("%s is %v", ben, out["title"])
	}
	if err := env.db.Exec("DELETE FROM test_authors WHERE id = ?", carl).Error; err != nil {
		t.Fatal(err)
	}
	dora := add("Dora")
	if n := len(revisionsOf(t, env, "/admin/api/snippets/test_authors/"+dora)); dora == carl || n != 1 {
		t.Errorf("Dora has the number %s with %d versions, and Carl, whom code has deleted, had %s", dora, n, carl)
	}
}

// A table that GORM has made counts by itself, further than anything here remembers.
func TestATableThatCountsByItselfGoesOnWithThat(t *testing.T) {
	env := newEnv(t)
	add := func(name string) string {
		return fmt.Sprint(ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": name})["id"])
	}
	add("Ada")
	ben, carl := add("Ben"), add("Carl")
	if err := env.db.Exec("DELETE FROM test_authors WHERE id = ?", carl).Error; err != nil { // by the code of the project
		t.Fatal(err)
	}
	if err := env.db.Exec("DELETE FROM gotail_revisions WHERE object_id = ?", carl).Error; err != nil {
		t.Fatal(err)
	}
	throwAway(t, env, env.admin, "snippets/test_authors/"+ben)
	if dora := add("Dora"); dora == ben || dora == carl {
		t.Errorf("Dora gets %s, Ben had %s and Carl %s", dora, ben, carl)
	}
}

func TestTheTrashTakesEveryKindAndGivesItBack(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	about := createPage(t, env, home, "About", "about")
	createPage(t, env, about, "Team", "team")
	image := uploadFile(t, env, "/admin/api/media/upload", "quay.jpg", makeJPEG(t, 20, 20))
	document := uploadFile(t, env, "/admin/api/documents/upload", "menu.txt", []byte("Fish"))
	_, out := doJSON(t, env, "POST", "/admin/api/snippets/test_authors", env.admin, map[string]string{"name": "Ada"})

	things := []struct{ path, url string }{
		{fmt.Sprintf("pages/%d", about), fmt.Sprintf("/pages/%d", about)},
		{fmt.Sprintf("media/%d", image), fmt.Sprintf("/media/%d", image)},
		{fmt.Sprintf("documents/%d", document), fmt.Sprintf("/documents/%d", document)},
		{fmt.Sprintf("snippets/test_authors/%v", out["id"]), fmt.Sprintf("/snippets/test_authors/%v", out["id"])},
	}
	found := func(want bool) { // the others tell the search through their signals, which nobody hears in these tests
		t.Helper()
		_, out := doJSON(t, env, "GET", "/admin/api/search?q=Ada", env.admin, nil)
		if got := len(searchRows(t, out)) > 0; got != want {
			t.Errorf("the search finds Ada: %v, want %v", got, want)
		}
	}
	found(true)
	var entries []string
	viewer := viewerCookie(t, env)
	for i, thing := range things {
		entries = append(entries, throwAway(t, env, env.admin, thing.path))
		// Whoever has it open in a form can restore it from there, if they may.
		for who, want := range map[string]string{env.admin: entries[i], viewer: "/admin/api/trash/<nil>"} {
			if w, out := doJSON(t, env, "GET", "/admin/api/"+thing.path, who, nil); w.Code != http.StatusNotFound || fmt.Sprint("/admin/api/trash/", out["trashed"]) != want {
				t.Errorf("GET %s after it was deleted: %d %v, want %s", thing.path, w.Code, out, want)
			}
		}
	}
	found(false)

	list, out := trashList(t, env, env.admin, "")
	if want := "Authors Ada (Admin User), Document menu.txt (Admin User), Image quay.jpg (Admin User), Page About (Admin User)"; list != want {
		t.Errorf("the trash has %s, want %s", list, want)
	}
	row := out["rows"].([]any)[3].(map[string]any)
	if row["below"] != 1.0 || row["type_label"] != "Test page" || row["until"] == nil {
		t.Errorf("the page is %v", row)
	}
	if list, out = trashList(t, env, env.admin, "kind=image"); list != "Image quay.jpg (Admin User)" || out["total"] != 1.0 || out["all"] != 4.0 {
		t.Errorf("only images: %s of %v, all %v", list, out["total"], out["all"])
	}
	if list, _ = trashList(t, env, env.admin, "q=ABO"); list != "Page About (Admin User)" {
		t.Errorf("a search finds %s", list)
	}

	for i, thing := range things {
		if out := restore(t, env, env.admin, entries[i], nil); out["url"] != thing.url {
			t.Errorf("%s is back at %v", thing.path, out["url"])
		}
		if w, _ := doJSON(t, env, "GET", "/admin/api/"+thing.path, env.admin, nil); w.Code != http.StatusOK {
			t.Errorf("GET %s after it was restored: %d", thing.path, w.Code)
		}
		if w, out := doJSON(t, env, "POST", entries[i]+"/restore", env.admin, map[string]any{}); w.Code != http.StatusNotFound || out["error"] != "This is not in the trash bin any more." {
			t.Errorf("restoring %s again: %d %v", thing.path, w.Code, out)
		}
	}
	found(true)
}

func TestTheTrashNeedsThePermissionToDelete(t *testing.T) {
	env := newEnv(t)
	about := createPage(t, env, homePageID(t, env), "About", "about")
	pageEntry := throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", about))
	imageEntry := throwAway(t, env, env.admin, fmt.Sprintf("media/%d", uploadFile(t, env, "/admin/api/media/upload", "quay.jpg", makeJPEG(t, 20, 20))))

	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermMediaDelete)
	if list, out := trashList(t, env, env.editor, ""); list != "Image quay.jpg (Admin User)" || out["all"] != 1.0 || len(out["kinds"].([]any)) != 2 {
		t.Errorf("somebody who may delete images sees %s, %v", list, out)
	}
	for _, request := range []string{"POST " + pageEntry + "/restore", "DELETE " + pageEntry} {
		method, path, _ := strings.Cut(request, " ")
		if w, _ := doJSON(t, env, method, path, env.editor, map[string]any{}); w.Code != http.StatusForbidden {
			t.Errorf("%s answers %d", request, w.Code)
		}
	}
	if w, out := doJSON(t, env, "POST", "/admin/api/trash/empty", env.editor, map[string]any{"newest": 99}); w.Code != http.StatusOK || out["deleted"] != 1.0 {
		t.Errorf("emptying it: %d %v", w.Code, out)
	}
	if list, _ := trashList(t, env, env.admin, ""); list != "Page About (Admin User)" {
		t.Errorf("then it has %s", list)
	}
	if w, _ := doJSON(t, env, "DELETE", imageEntry, env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("deleting for good again: %d", w.Code)
	}
	if _, out := doJSON(t, env, "GET", "/admin/api/media/1", env.admin, nil); out["error"] != "This image no longer exists." || out["trashed"] != nil {
		t.Errorf("an image that is gone for good: %v", out)
	}

	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView)
	if w, _ := doJSON(t, env, "GET", "/admin/api/trash", env.editor, nil); w.Code != http.StatusForbidden {
		t.Errorf("somebody who may delete nothing: %d", w.Code)
	}
	if _, out := doJSON(t, env, "GET", "/admin/api/settings", env.editor, nil); out["trash"] != false {
		t.Errorf("the settings offer them the trash: %v", out)
	}
}

func TestWhatWasOnlineNeedsThePermissionToTakeItOffline(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	news := createPage(t, env, home, "News", "news")
	doJSON(t, env, "POST", fmt.Sprintf("/admin/api/pages/%d/publish", createPage(t, env, news, "Ferry", "ferry")), env.admin, nil)
	draft := throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", createPage(t, env, home, "Draft", "draft")))
	online := throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", news))
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageDelete)

	_, out := trashList(t, env, env.editor, "")
	rows := out["rows"].([]any)
	if out["all"] != 2.0 || out["may_delete"] != 1.0 || rows[0].(map[string]any)["may_delete"] != false || rows[1].(map[string]any)["may_delete"] != true {
		t.Errorf("an editor sees %v", out)
	}
	if w, out := doJSON(t, env, "DELETE", online, env.editor, nil); w.Code != http.StatusBadRequest || out["error"] != "“News” or a page below it was published, and your group may not take it offline." {
		t.Errorf("deleting what was online: %d %v", w.Code, out)
	}
	if _, out := doJSON(t, env, "POST", "/admin/api/trash/empty", env.editor, map[string]any{"newest": 99}); out["deleted"] != 1.0 {
		t.Errorf("emptying it: %v", out)
	}
	if w, _ := doJSON(t, env, "DELETE", draft, env.admin, nil); w.Code != http.StatusNotFound {
		t.Errorf("the draft is still there: %d", w.Code)
	}
	if w, _ := doJSON(t, env, "DELETE", online, env.admin, nil); w.Code != http.StatusNoContent {
		t.Errorf("an admin deletes it: %d", w.Code)
	}
}

func TestARestoredPageOnlyGoesLiveForSomebodyWhoMayPublish(t *testing.T) {
	env := newEnv(t)
	path := fmt.Sprintf("pages/%d", createPage(t, env, homePageID(t, env), "About", "about"))
	doJSON(t, env, "POST", "/admin/api/"+path+"/publish", env.admin, nil)
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageDelete)

	if out := restore(t, env, env.admin, throwAway(t, env, env.admin, path), nil); out["is_draft"] != false {
		t.Errorf("for an admin: %v", out)
	}
	if out := restore(t, env, env.editor, throwAway(t, env, env.admin, path), nil); out["is_draft"] != true {
		t.Errorf("for an editor: %v", out)
	}
	got := ask(t, env, "GET", "/admin/api/"+path, nil)["page"].(map[string]any)
	if got["live"] != false {
		t.Errorf("the page is %v", got)
	}
	if got := statuses(revisionsOf(t, env, "/admin/api/"+path)); !strings.HasPrefix(got, "Unpublished (unpublished)") {
		t.Errorf("its history says %s", got)
	}
}

func TestARestoredPageCanGetANewPlaceAndANewAddress(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	news := createPage(t, env, home, "News", "news")
	entry := throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", createPage(t, env, news, "Ferry", "ferry")))
	throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", news))
	createPage(t, env, home, "Another ferry", "ferry")

	w, out := doJSON(t, env, "POST", entry+"/restore", env.admin, map[string]any{})
	if w.Code != http.StatusBadRequest || fmt.Sprint(out["fields"]) != "[parent]" {
		t.Errorf("without its parent: %d %v", w.Code, out)
	}
	if out := restore(t, env, env.admin, entry, map[string]any{"parent": home}); out["slug"] != "ferry-2" {
		t.Errorf("its slug is %v", out["slug"])
	}
}

func TestARestoredPageTellsWhichAddressItsDraftGets(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	path := fmt.Sprintf("pages/%d", createPage(t, env, home, "News", "news"))
	doJSON(t, env, "POST", "/admin/api/"+path+"/publish", env.admin, nil)
	ask(t, env, "PUT", "/admin/api/"+path, map[string]string{"title": "News", "slug": "election"})
	if out := restore(t, env, env.admin, throwAway(t, env, env.admin, path), nil); out["draft_slug"] != nil {
		t.Errorf("nobody has its address, and the answer is %v", out)
	}
	entry := throwAway(t, env, env.admin, path)
	createPage(t, env, home, "Election", "election")
	if out := restore(t, env, env.admin, entry, nil); out["slug"] != nil || out["draft_slug"] != "election-2" {
		t.Errorf("the answer is %v", out)
	}
}

func TestRestoringIsNoWayToMoveAPage(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	news, other := createPage(t, env, home, "News", "news"), createPage(t, env, home, "Other", "other")
	story := createPage(t, env, news, "Story", "story")
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView, rbac.PermPageDelete)
	entry := throwAway(t, env, env.editor, fmt.Sprint("pages/", story))
	elsewhere := map[string]any{"parent": other}
	if w, out := doJSON(t, env, "POST", entry+"/restore", env.editor, elsewhere); w.Code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(out["error"]), "may not move pages") {
		t.Errorf("another place while the old one is there: %d %v", w.Code, out)
	}
	restore(t, env, env.editor, entry, nil)

	entry = throwAway(t, env, env.editor, fmt.Sprint("pages/", story))
	throwAway(t, env, env.admin, fmt.Sprint("pages/", news))
	restore(t, env, env.editor, entry, elsewhere) // it has to go somewhere
}

// The list still has them, so that somebody can see which addresses lead nowhere now.
func TestARedirectToAPageInTheTrashBin(t *testing.T) {
	env := newEnv(t)
	site, home := createTestSite(t, env)
	about := createPage(t, env, mustID(t, home), "About", "about")
	doJSON(t, env, "POST", fmt.Sprintf("/admin/api/pages/%d/publish", about), env.admin, nil)
	w, out := doJSON(t, env, "POST", "/admin/api/redirects", env.admin, map[string]string{"site": site, "old_path": "/old", "page": fmt.Sprint(about)})
	if w.Code != http.StatusCreated {
		t.Fatalf("a redirect: %d %v", w.Code, out)
	}
	list := func() (row map[string]any) {
		t.Helper()
		if _, out := doJSON(t, env, "GET", "/admin/api/redirects", env.admin, nil); len(redirectRows(t, out)) > 0 {
			row = redirectRows(t, out)[0]
		}
		return row
	}
	if row := list(); row["to"] != "About" || row["to_url"] != "/about" || row["broken"] != nil {
		t.Errorf("before that the list has %v", row)
	}
	entry := throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", about))
	if row := list(); row["to"] != "About" || row["to_url"] != nil || row["broken"] != true || row["trashed"] != true {
		t.Errorf("while the page is in the trash bin the list has %v", row)
	}
	restore(t, env, env.admin, entry, nil)
	if row := list(); row["to_url"] != "/about" || row["broken"] != nil || row["trashed"] != nil {
		t.Errorf("after that the list has %v", row)
	}
	entry = throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", about))
	if w, out := doJSON(t, env, "DELETE", entry, env.admin, nil); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, out)
	}
	if row := list(); row != nil {
		t.Errorf("the page is gone for good, and the list has %v", row)
	}
}

func TestAnyUndoOfABulkDeletion(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	news := createPage(t, env, home, "News", "news")
	ferry := createPage(t, env, news, "Ferry", "ferry")
	about := createPage(t, env, home, "About", "about")
	_, _, out := bulk(t, env, env.admin, "delete", []uint{news, ferry, about}, nil)
	var trashed []any
	for _, r := range out["results"].([]any) {
		trashed = append(trashed, r.(map[string]any)["trashed"])
	}
	if fmt.Sprint(trashed) != "[1 <nil> 2]" { // the second one went with the first
		t.Errorf("the entries are %v", trashed)
	}
}

func TestEmptyingLeavesWhatOneHasNotSeen(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	remove := func(slug string) {
		throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", createPage(t, env, home, slug, slug)))
	}
	remove("one")
	remove("two")
	_, seen := trashList(t, env, env.admin, "q=one")
	remove("three")
	if w, out := doJSON(t, env, "POST", "/admin/api/trash/empty", env.admin, map[string]any{"newest": seen["newest"]}); w.Code != http.StatusOK || out["deleted"] != 2.0 {
		t.Errorf("emptying: %d %v", w.Code, out)
	}
	if list, _ := trashList(t, env, env.admin, ""); list != "Page three (Admin User)" {
		t.Errorf("then the trash has %s", list)
	}
}

func TestTheAuditLogKnowsTheTrash(t *testing.T) {
	env := newEnv(t)
	about := createPage(t, env, homePageID(t, env), "About", "about")
	image := uploadFile(t, env, "/admin/api/media/upload", "quay.jpg", makeJPEG(t, 20, 20))
	last := func(want string) {
		t.Helper()
		rows, _ := auditRows(t, env, env.admin, "per_page=1")
		if got := fmt.Sprintf("%v %v #%v: %v", rows[0]["action"], rows[0]["object_type"], rows[0]["object_id"], rows[0]["summary"]); got != want {
			t.Errorf("logged is\n  %s, want\n  %s", got, want)
		}
	}
	entry := throwAway(t, env, env.admin, fmt.Sprintf("pages/%d", about))
	last(fmt.Sprintf("page.delete page #%d: Deleted page “About”", about))
	restore(t, env, env.admin, entry, nil)
	last(fmt.Sprintf("trash_bin.restore page #%d: Restored from the trash bin: page “About”", about))
	doJSON(t, env, "DELETE", throwAway(t, env, env.admin, fmt.Sprintf("media/%d", image)), env.admin, nil)
	last(fmt.Sprintf("trash_bin.delete media #%d: Deleted for good: image “quay.jpg”", image))
	doJSON(t, env, "POST", "/admin/api/trash/empty", env.admin, map[string]any{"newest": 9})
	last("trash_bin.empty trash_bin #<nil>: Emptied the trash bin")
}

func TestPagesDeletedByCodeAreInTheTrash(t *testing.T) {
	env := newEnv(t)
	about := createPage(t, env, homePageID(t, env), "About", "about")
	err := env.db.Transaction(func(tx *gorm.DB) error {
		return page.NewStore(tx).DeletePage(context.Background(), &page.BasePage{ID: about}, false)
	})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := trashList(t, env, env.admin, ""); list != "Page About (<nil>)" {
		t.Errorf("the trash has %s", list)
	}
	var e trash.Entry
	if err := env.db.Take(&e).Error; err != nil || e.DeletedBy != 0 {
		t.Errorf("it was deleted by %d, %v", e.DeletedBy, err)
	}
}
