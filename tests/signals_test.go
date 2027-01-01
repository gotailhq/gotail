package tests

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

type diary struct {
	ID   uint
	Text string
}

// SQLite lets one transaction write at a time. So GoTail calls no signal inside of its own, or one that saves something would wait
// for the save that waits for it.
func TestEverySignalMaySaveSomething(t *testing.T) {
	defer hooks.Reset()
	hooks.Reset()
	snippet.RegisterSnippet(&author{})
	defer snippet.ResetSnippets()
	setting.RegisterSetting(&footerSetting{})
	defer setting.ResetSettings()
	page.ResetPageTypes()
	page.RegisterPageType(&section{})
	app := adminApp(t, gotail.Config{})
	ctx := context.Background()
	if err := app.DB().AutoMigrate(&diary{}); err != nil {
		t.Fatal(err)
	}
	ada, err := app.CreateSuperuser("ada@test.dev", "pw-ada-123", "Ada", "Marsh")
	if err != nil {
		t.Fatal(err)
	}

	write := func(event string) func(context.Context, any) error {
		return func(_ context.Context, m any) error {
			if err := app.DB().Create(&diary{Text: fmt.Sprintf("%s %T", event, m)}).Error; err != nil {
				t.Errorf("%s of %T cannot save: %v", event, m, err)
			}
			return nil
		}
	}
	review := func(event string) func(context.Context, any, hooks.Review) error {
		return func(ctx context.Context, m any, _ hooks.Review) error { return write(event)(ctx, m) }
	}
	hooks.BeforeSave(write("BeforeSave"))
	hooks.AfterSave(write("AfterSave"))
	hooks.AfterDelete(write("AfterDelete"))
	hooks.AfterPublish(write("AfterPublish"))
	hooks.AfterUnpublish(write("AfterUnpublish"))
	hooks.AfterMove(func(ctx context.Context, m any, _, _ string) error { return write("AfterMove")(ctx, m) })
	hooks.AfterSubmit(review("AfterSubmit"))
	hooks.AfterApprove(review("AfterApprove"))
	hooks.AfterSendBack(review("AfterSendBack"))

	cookie := signIn(t, app, "ada@test.dev", "pw-ada-123")
	ask := func(method, path string, body map[string]string) (out map[string]any) {
		t.Helper()
		sent, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "/admin/api"+path, strings.NewReader(string(sent)))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		if w.Code >= 300 || w.Body.Len() > 0 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Errorf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return out
	}
	deleteAndUndo := func(path string) {
		t.Helper()
		ask("DELETE", path, nil)
		var entry uint
		if err := app.DB().Table("gotail_trash").Select("MAX(id)").Scan(&entry).Error; err != nil {
			t.Fatal(err)
		}
		ask("POST", fmt.Sprintf("/trash/%d/restore", entry), nil)
	}

	writer := fmt.Sprint("/snippets/authors/", ask("POST", "/snippets/authors", map[string]string{"name": "Yann"})["id"])
	ask("PUT", writer, map[string]string{"name": "Yann Le Goff"})
	deleteAndUndo(writer)
	ask("PUT", "/settings/footers", map[string]string{"text": "The end"})
	picture := testutil.Stored(t, app.DB(), media.Image{Title: "Logo", Upload: strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg"/>`)})
	ask("PUT", fmt.Sprint("/media/", picture.ID), map[string]string{"title": "Anchor"})
	picture.Upload = strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" width="9"/>`)
	if err := app.DB().Save(picture).Error; err != nil {
		t.Error(err)
	}
	if former, err := mediaOf(app).FormerFiles(ctx, "image", picture.ID); err != nil || len(former) != 1 || mediaOf(app).UseAgain(ctx, former[0].ID) != nil {
		t.Errorf("the former files are %+v, %v", former, err)
	}
	deleteAndUndo(fmt.Sprint("/media/", picture.ID))
	menu := testutil.Stored(t, app.DB(), media.Document{Title: "Menu", Upload: strings.NewReader("Fish")})
	ask("PUT", fmt.Sprint("/documents/", menu.ID), map[string]string{"title": "Menu of the day"})
	deleteAndUndo(fmt.Sprint("/documents/", menu.ID))
	ask("PUT", fmt.Sprint("/users/", ada.ID), map[string]string{"first_name": "Ada", "email": "ada@test.dev"})
	yann := ask("POST", "/users", map[string]string{"email": "yann@test.dev", "password": "pw-yann-123"})
	ask("DELETE", fmt.Sprint("/users/", yann["id"]), nil)

	_, home, err := frontOf(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	form := map[string]string{"parent": fmt.Sprint(home.ID), "content_type": "news.Section", "title": "Quay", "slug": "quay"}
	news := ask("POST", "/pages", map[string]string{"parent": form["parent"], "content_type": "news.Section", "title": "News", "slug": "news"})
	quay := fmt.Sprint("/pages/", ask("POST", "/pages", form)["id"])
	edit := func(intro string) {
		t.Helper()
		ask("PUT", quay, map[string]string{"title": "Quay", "slug": "quay", "intro": intro})
	}
	edit("Fog")
	ask("POST", quay+"/submit", nil)
	ask("POST", quay+"/send-back", map[string]string{"comment": "Longer, please"})
	var base page.BasePage
	if err := app.DB().First(&base, "slug = 'quay'").Error; err != nil {
		t.Fatal(err)
	}
	if err := pagesOf(app).Submit(ctx, &section{BasePage: base}, ada.ID+1, ""); err != nil { // nobody approves a page of their own
		t.Fatal(err)
	}
	ask("POST", fmt.Sprint(quay, "/approve?version=", ask("GET", quay, nil)["version"]), nil)
	edit("Rain")
	ask("POST", quay+"/publish", nil)
	edit("Sun")
	ask("POST", quay+"/discard", nil)
	below, err := pagesOf(app).GetPage(ctx, uint(news["id"].(float64)))
	if err != nil {
		t.Fatal(err)
	}
	if err := pagesOf(app).MovePage(ctx, &base, below); err != nil {
		t.Fatal(err)
	}
	deleteAndUndo(quay)
	ask("POST", quay+"/unpublish", nil)

	var heard []string
	if err := app.DB().Model(&diary{}).Distinct("text").Order("text").Pluck("text", &heard).Error; err != nil {
		t.Fatal(err)
	}
	for event, kinds := range map[string][]string{
		"BeforeSave":   {"*tests.section", "*tests.author", "*tests.footerSetting", "*media.Image", "*media.Document", "*auth.User"},
		"AfterSave":    {"*tests.section", "*tests.author", "*tests.footerSetting", "*media.Image", "*media.Document", "*auth.User"},
		"AfterDelete":  {"*tests.section", "*tests.author", "*media.Image", "*media.Document", "*auth.User"},
		"AfterPublish": {"*tests.section"}, "AfterUnpublish": {"*tests.section"}, "AfterMove": {"*tests.section"},
		"AfterSubmit": {"*tests.section"}, "AfterApprove": {"*tests.section"}, "AfterSendBack": {"*tests.section"},
	} {
		for _, kind := range kinds {
			if !slices.Contains(heard, event+" "+kind) {
				t.Errorf("nobody has heard %s of %s; there were %q", event, kind, heard)
			}
		}
	}
}

// The guide has a transaction with a store of its own, and a signal sends the address of a new page to a chat.
func TestASignalInATransactionKnowsTheAddressOfTheSite(t *testing.T) {
	project := newProject(t, gotail.Config{BaseURL: "https://harbour.example"}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	defer hooks.Reset()
	var told []string
	hooks.AfterPublish(func(_ context.Context, p *section) error {
		told = append(told, p.AbsoluteURL())
		return nil
	})
	err := project.DB().Transaction(func(tx *gorm.DB) error {
		pages, p := page.NewStore(tx), &section{BasePage: page.BasePage{Title: "News", Slug: "news"}}
		return cmp.Or(pages.CreatePage(t.Context(), project.home, p), pages.Publish(t.Context(), p))
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(told) != 1 || told[0] != "https://harbour.example/news" {
		t.Errorf("the signal hears of %v", told)
	}
}
