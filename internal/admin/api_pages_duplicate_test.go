package admin_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
)

// brochurePage has a field of every kind that a copy treats in its own way.
type brochurePage struct {
	page.BasePage
	Code     *string                          `json:"code" gorm:"uniqueIndex"`
	Season   *int                             `json:"season" gorm:"uniqueIndex:idx_test_brochures_issue"`
	Issue    *int                             `json:"issue" gorm:"uniqueIndex:idx_test_brochures_issue"`
	Lead     string                           `json:"lead"`
	IsFree   bool                             `json:"is_free" gorm:"default:true"`
	Copies   int                              `json:"copies" gorm:"default:16"`
	Place    *string                          `json:"place" gorm:"default:Quay"`
	Pictures []media.ImageRef                 `json:"pictures"`
	Makers   []snippet.Ref[author]            `json:"makers"`
	Body     streamfield.Schema[posterBlocks] `json:"body"`
	Score    *int                             `json:"score" gorm:"<-:update"`
	Views    int                              `json:"views"`
	BrochurePart
}

type BrochurePart struct {
	Printer *string `json:"printer"`
	Hidden  *string `json:"hidden" gorm:"default:plain"`
}

func (brochurePage) ContentType() string  { return "test.BrochurePage" }
func (brochurePage) TemplatePath() string { return "" }
func (brochurePage) EditFields() []page.FieldGroup {
	return []page.FieldGroup{{Fields: []string{"title", "code", "season", "issue", "lead", "is_free", "copies", "place", "pictures", "makers", "body", "score", "printer"}}}
}

// copyOf duplicates a page, and returns the path and the title of the copy.
func copyOf(t *testing.T, env *testEnv, path string) (copied, title string) {
	t.Helper()
	made := ask(t, env, "POST", path+"/duplicate", nil)
	return fmt.Sprint("/admin/api/pages/", made["id"]), fmt.Sprint(made["title"])
}

func TestDuplicatingAPage(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	addPage(t, env, home, testPageType, "First", "first")
	path := addPage(t, env, home, "test.BrochurePage", "Harbour guide", "guide")
	addPage(t, env, home, testPageType, "Last", "last")
	full := map[string]string{
		"title": "Harbour guide", "slug": "guide", "meta_title": "Harbour", "meta_description": "All of it", "og_title": "Come", "og_description": "And see",
		"og_image_id": "4", "canonical_url": "https://main.test/guide", "no_index": "1",
		"code": "HG-1", "season": "2026", "issue": "3", "lead": "Online", "is_free": "", "copies": "0", "place": "", "pictures": `["5","2"]`, "makers": `["1"]`, "score": "7", "printer": "Ines",
		"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": "<p>One &amp; two</p>"}, map[string]any{"type": "integer", "value": 5}),
	}
	ask(t, env, "PUT", path, full)
	ask(t, env, "POST", path+"/publish", nil)
	table := page.ExtrasTableName("test.BrochurePage")
	if err := env.db.Table(table).Where("code = ?", "HG-1").Updates(map[string]any{"views": 900, "hidden": "seen"}).Error; err != nil {
		t.Fatal(err)
	}
	full["lead"] = "Draft"
	ask(t, env, "PUT", path, full)
	before := formValues(ask(t, env, "GET", path, nil))

	copied, title := copyOf(t, env, path)
	if title != "Harbour guide (copy)" {
		t.Errorf("the copy is called %q", title)
	}
	opened := ask(t, env, "GET", copied, nil)
	got, want := formValues(opened), map[string]string{
		"title": "Harbour guide (copy)", "slug": "harbour-guide-copy", "meta_title": "Harbour", "meta_description": "All of it", "og_title": "Come", "og_description": "And see",
		"og_image_id": "4", "canonical_url": "", "no_index": "1",
		"code": "", "season": "", "issue": "", "lead": "Draft", "is_free": "", "copies": "0", "place": "", "pictures": `["5","2"]`, "makers": `["1"]`, "score": "7", "printer": "Ines",
		"body": before["body"],
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the copy has\n%v, want\n%v", got, want)
	}
	if row := opened["page"].(map[string]any); row["live"] != false || row["has_unpublished_changes"] != nil || opened["published"] != nil {
		t.Errorf("the copy is %v, published %v", row, opened["published"])
	}
	var hidden struct {
		Views  int
		Hidden string
	}
	if err := env.db.Table(table).Where("base_id = ?", strings.TrimPrefix(copied, "/admin/api/pages/")).Scan(&hidden).Error; err != nil || hidden.Views != 0 || hidden.Hidden != "plain" {
		t.Errorf("what the form does not show is %+v, %v", hidden, err)
	}
	if got := statuses(revisionsOf(t, env, copied)); got != "Copied from “Harbour guide” (draft)" {
		t.Errorf("the history of the copy has %s", got)
	}
	if last := opened["changed"].(map[string]any); last["by"] != "Admin User" || last["own"] != true {
		t.Errorf("the last change of the copy is %v", last)
	}

	// The original is as it was, and a copy stands right behind what it is a copy of.
	now := ask(t, env, "GET", path, nil)
	if row := now["page"].(map[string]any); fmt.Sprint(formValues(now)) != fmt.Sprint(before) || row["live"] != true || row["has_unpublished_changes"] != true {
		t.Errorf("the original is %v with %v", row, formValues(now))
	}
	if _, title := copyOf(t, env, path); title != "Harbour guide (copy 2)" {
		t.Errorf("the second copy is called %q", title)
	}
	third, title := copyOf(t, env, copied)
	if title != "Harbour guide (copy 3)" || formValues(ask(t, env, "GET", third, nil))["slug"] != "harbour-guide-copy-3" {
		t.Errorf("a copy of the copy is called %q", title)
	}
	if got := strings.ReplaceAll(orderOf(t, env, home), "Harbour guide", "G"); got != "First G G (copy 2) G (copy) G (copy 3) Last" {
		t.Errorf("the order is %s", got)
	}

	// It can go online like any other page, and what it has is its own.
	ask(t, env, "PUT", copied, map[string]string{"title": "Harbour guide 2027", "slug": "guide-2027", "lead": "New", "pictures": `["2"]`})
	ask(t, env, "POST", copied+"/publish", nil)
	if now := formValues(ask(t, env, "GET", path, nil)); fmt.Sprint(now) != fmt.Sprint(before) {
		t.Errorf("a change of the copy has changed the original: %v", now)
	}
	log := fmt.Sprint(ask(t, env, "GET", "/admin/api/audit?per_page=100&action=page.duplicate", nil)["rows"])
	if !strings.Contains(log, "Duplicated page “Harbour guide”") {
		t.Errorf("the audit log has %s", log)
	}
}

func TestTheNameOfACopy(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	section := createPage(t, env, home, "Section", "section")
	long := strings.Repeat("Harbour ", 40)
	for _, tc := range []struct{ title, slug, copied, slugOfCopy string }{
		{"What's on?", "whats-on", "What's on? (copy)", "whats-on-copy"},
		{"About us", "about", "About us (copy)", "about-us-copy"}, // typed by hand
		{"港", "gang", "港 (copy)", "gang-copy"},
		{"港 (copy)", "port-copy", "港 (copy 2)", "port-copy-2"},
		{"Гавань", "havan", "Гавань (copy)", "gavan-copy"},
		{strings.TrimSpace(long), "long", strings.TrimSpace(long) + " (copy)", strings.TrimRight(strings.Repeat("harbour-", 30), "-") + "-copy"},
		{strings.Repeat("a", 255), strings.Repeat("a", 255), strings.Repeat("a", 255) + " (copy)", strings.Repeat("a", 240) + "-copy"},
	} {
		copied, title := copyOf(t, env, addPage(t, env, section, testPageType, tc.title, tc.slug))
		if slug := formValues(ask(t, env, "GET", copied, nil))["slug"]; title != tc.copied || slug != tc.slugOfCopy {
			t.Errorf("a copy of %.40s at %.40s is %q at %q, want %q at %q", tc.title, tc.slug, title, slug, tc.copied, tc.slugOfCopy)
		}
	}

	// The draft of another page has taken the first one, and a page somewhere else has not.
	other := addPage(t, env, home, testPageType, "Boats", "boats")
	ask(t, env, "POST", other+"/publish", nil)
	ask(t, env, "PUT", other, map[string]string{"title": "Boats", "slug": "news-copy"})
	addPage(t, env, section, testPageType, "News", "news-copy-2")
	news := addPage(t, env, home, testPageType, "News", "news")
	if copied, title := copyOf(t, env, news); title != "News (copy 2)" || formValues(ask(t, env, "GET", copied, nil))["slug"] != "news-copy-2" {
		t.Errorf("beside a draft with the slug news-copy the copy is called %q", title)
	}

	// The form of this type has no slug, so nobody could give the copy another one.
	copied, _ := copyOf(t, env, addPage(t, env, home, "panels.PromoteOnlyPage", "The first ferry", "ferry"))
	ask(t, env, "PUT", copied, map[string]string{"title": "The night ferry"})
	if url := ask(t, env, "GET", copied, nil)["page"].(map[string]any)["url"]; url != "/home/the-night-ferry" {
		t.Errorf("the copy with another title is at %v", url)
	}
}

func TestDuplicatingSeveralPages(t *testing.T) {
	env := newEnv(t)
	home := homePageID(t, env)
	section := createPage(t, env, home, "Section", "section")
	below := createPage(t, env, section, "Below", "below")
	last := createPage(t, env, home, "Last", "last")
	refused := createPage(t, env, home, "Refused", "refused")
	gone := createPage(t, env, home, "Gone", "gone")
	hooks.BeforeSave(func(_ context.Context, p *testPage) error {
		if p.Title == "Refused (copy)" {
			return errors.New("One of these is enough.")
		}
		return nil
	})
	if err := env.db.Exec("UPDATE gotail_pages SET content_type = 'test.Gone' WHERE id = ?", gone).Error; err != nil {
		t.Fatal(err)
	}
	code, results, body := bulk(t, env, env.editor, "duplicate", []uint{section, below, refused, home, gone, last, 9999}, nil)
	var got []string
	for _, r := range results {
		got = append(got, fmt.Sprintf("%s: %s%s", r.Title, r.Message, r.Error))
	}
	want := []string{
		"Section: duplicated", "Below: duplicated", "Refused: One of these is enough.", "Home: duplicated",
		"Gone: The project no longer has the type of this page. It can only be moved or deleted.", "Last: duplicated",
		": This no longer exists: it may have been deleted in the meantime.",
	}
	if code != http.StatusOK || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%d %v, want\n%v", code, body, strings.Join(want, "\n"))
	}
	for parent, want := range map[uint]string{home: "Section Section (copy) Last Last (copy) Refused Gone", section: "Below Below (copy)"} {
		if got := orderOf(t, env, parent); got != want {
			t.Errorf("the order is %s, want %s", got, want)
		}
	}
	top := ask(t, env, "GET", "/admin/api/pages", nil)["rows"].([]any)
	if len(top) != 2 || top[1].(map[string]any)["title"] != "Home (copy)" || top[1].(map[string]any)["numchild"] != 0.0 {
		t.Errorf("at the top level there is %v", top)
	}
	rows, total := auditRows(t, env, env.admin, "action=page.duplicate")
	if total != 7 || rows[6]["summary"] != "Duplicated page “Section”" || rows[4]["summary"] != "Could not duplicate page “Refused”" {
		t.Errorf("the audit log has %v", rows)
	}

	path := fmt.Sprintf("/admin/api/pages/%d/duplicate", last)
	if w, out := doJSON(t, env, "POST", fmt.Sprintf("/admin/api/pages/%d/duplicate", refused), env.editor, nil); w.Code != http.StatusUnprocessableEntity || out["error"] != "One of these is enough." {
		t.Errorf("a signal refuses it with %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "POST", "/admin/api/pages/9999/duplicate", env.editor, nil); w.Code != http.StatusNotFound {
		t.Errorf("a page that is gone: %d", w.Code)
	}
	setGroup(t, env, "editor@test.dev", rbac.PermAdminAccess, rbac.PermPageView, rbac.PermPageEdit, rbac.PermPagePublish)
	if w, _ := doJSON(t, env, "POST", path, env.editor, nil); w.Code != http.StatusForbidden {
		t.Errorf("without page:create: %d", w.Code)
	}
	if code, _, _ := bulk(t, env, env.editor, "duplicate", []uint{last}, nil); code != http.StatusForbidden {
		t.Errorf("several without page:create: %d", code)
	}
}

func TestTwoCopiesAtTheSameMoment(t *testing.T) {
	env := newEnv(t)
	path := addPage(t, env, homePageID(t, env), testPageType, "Ferry", "ferry")
	var isFirst atomic.Bool
	hooks.BeforeSave(func(_ context.Context, p *testPage) error {
		if p.Title == "Ferry (copy)" && isFirst.CompareAndSwap(false, true) {
			copyOf(t, env, path) // somebody else is a moment faster
		}
		return nil
	})
	copied, title := copyOf(t, env, path)
	if slug := formValues(ask(t, env, "GET", copied, nil))["slug"]; title != "Ferry (copy 2)" || slug != "ferry-copy-2" {
		t.Errorf("the second copy is %q at %q", title, slug)
	}
}

func TestSignalsHearOfACopy(t *testing.T) {
	env := newEnv(t)
	var mu sync.Mutex
	var heard []string
	hear := func(signal string) func(context.Context, *brochurePage) error {
		return func(_ context.Context, p *brochurePage) error {
			if strings.HasPrefix(p.Title, "Leaflet") {
				mu.Lock()
				defer mu.Unlock()
				heard = append(heard, fmt.Sprintf("%s %s %q free=%v copies=%d blocks=%d", signal, p.Title, p.Lead, p.IsFree, p.Copies, len(p.Body.Blocks())))
				if signal == "before" && p.ID == 0 {
					p.Lead += " by a signal"
				}
			}
			return nil
		}
	}
	hooks.BeforeSave(hear("before"))
	hooks.AfterSave(hear("after"))
	path := addPage(t, env, homePageID(t, env), "test.BrochurePage", "Leaflet", "leaflet")
	ask(t, env, "PUT", path, map[string]string{"lead": "Short", "is_free": "", "copies": "0", "body": streamBodyJSON(map[string]any{"type": "integer", "value": 5})})
	withGone := streamBodyJSON(map[string]any{"type": "gone", "value": 1}, map[string]any{"type": "integer", "value": 5}) // which the form does not show
	if err := env.db.Table(page.ExtrasTableName("test.BrochurePage")).Where("lead = ?", "Short by a signal").Update("body", withGone).Error; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	heard = nil
	mu.Unlock()
	copied, _ := copyOf(t, env, path)
	mu.Lock()
	defer mu.Unlock()
	if got, want := strings.Join(heard, "\n"), "before Leaflet (copy) \"Short\" free=false copies=0 blocks=1\nafter Leaflet (copy) \"Short by a signal\" free=false copies=0 blocks=1"; got != want {
		t.Errorf("the signals hear\n%s, want\n%s", got, want)
	}
	if got := formValues(ask(t, env, "GET", copied, nil)); got["lead"] != "Short by a signal" || got["copies"] != "0" {
		t.Errorf("the copy has %v", got)
	}
}
