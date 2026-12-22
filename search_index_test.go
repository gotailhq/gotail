package gotail

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/gotailhq/gotail/core/hooks"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/internal/testutil"
)

type optionalPage struct {
	page.BasePage
	Intro *richtext.RichText `json:"intro"`
}

func (optionalPage) ContentType() string          { return "e2e.OptionalPage" }
func (optionalPage) AllowedParentTypes() []string { return nil }
func (optionalPage) AllowedChildTypes() []string  { return nil }
func (optionalPage) TemplatePath() string         { return "" }

func found(t *testing.T, app *App, query string) []string {
	t.Helper()
	hits, err := app.Search().Search(context.Background(), query, search.SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, h := range hits {
		titles = append(titles, h.Title)
	}
	slices.Sort(titles)
	return titles
}

func TestAnEmptyOptionalRichText(t *testing.T) {
	app := start(t, testutil.NewTestDB(t), &optionalPage{})
	if got := found(t, app, "home"); len(got) != 1 {
		t.Errorf("the home page is found as %v", got)
	}
}

func TestAnUnfinishedIndexIsBuiltAgain(t *testing.T) {
	db := testutil.NewTestDB(t)
	start(t, db, &e2ePage{})
	db.Exec("DELETE FROM content_index")
	db.Create(&search.ContentIndex{ContentType: "e2e.E2EPage", ObjectID: 99, Title: "A leftover"})
	if got := found(t, start(t, db, &e2ePage{}), "home"); len(got) != 1 {
		t.Errorf("after the next start the home page is found as %v", got)
	}

	page.ResetPageTypes()
	hooks.Reset()
	page.RegisterPageType(&e2ePage{})
	fake := newFakeSearch()
	app, err := New(Config{DB: db, SecretKey: testutil.SecretKey, Search: fake})
	if err != nil {
		t.Fatal(err)
	}
	app.Setup()
	if !fake.rebuilt || fake.indexedCount() != 1 {
		t.Errorf("another backend starts with %v", fake.indexed)
	}
}

type pickySearch struct{ *fakeSearch }

func (p pickySearch) Index(ctx context.Context, entries ...search.Entry) error {
	if slices.ContainsFunc(entries, func(e search.Entry) bool { return e.Title == "Bad" }) {
		return errors.New("refused")
	}
	return p.fakeSearch.Index(ctx, entries...)
}

func TestOneObjectThatCannotBeIndexed(t *testing.T) {
	picky := pickySearch{newFakeSearch()}
	x := search.NewIndexer(page.NewStore(testutil.NewTestDB(t)), picky)
	err := x.Index(context.Background(), search.Entry{Type: "a", ID: 1, Title: "Good"}, search.Entry{Type: "a", ID: 2, Title: "Bad"}, search.Entry{Type: "a", ID: 3, Title: "Fine"})
	if err == nil || picky.indexedCount() != 2 {
		t.Errorf("indexed %v, %v", picky.indexed, err)
	}
}

func TestPagesOfAProjectsOwnTransactionAreFound(t *testing.T) {
	db := testutil.NewTestDB(t)
	app := start(t, db, &e2ePage{})
	ctx := context.Background()
	stored, err := app.pages.GetMaterialized(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	home := stored.(*e2ePage)
	began := time.Now()
	err = db.Transaction(func(tx *gorm.DB) error {
		s := page.NewStore(tx)
		p := &e2ePage{Body: "about zebras"}
		p.Title, p.Slug = "Zoo", "zoo"
		if err := s.CreatePage(ctx, home.GetBasePage(), p); err != nil {
			return err
		}
		home.Body = "about giraffes"
		return s.Publish(ctx, home)
	})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the transaction waited for itself: %s", took)
	}
	if z, g := found(t, app, "zebras"), found(t, app, "giraffes"); len(z) != 1 || len(g) != 1 {
		t.Errorf("found %v and %v", z, g)
	}
	_ = db.Transaction(func(tx *gorm.DB) error {
		home.Body = "about elephants"
		_ = page.NewStore(tx).Publish(ctx, home)
		return errors.New("changed my mind")
	})
	if got := found(t, app, "elephants"); len(got) != 0 {
		t.Errorf("a change that was taken back is found: %v", got)
	}
}

type footerSetting struct {
	ID     uint
	Footer *string
}

func (footerSetting) TableName() string         { return "footers" }
func (footerSetting) DisplayName() string       { return "Footer" }
func (footerSetting) Meta() setting.SettingMeta { return setting.SettingMeta{} }
func (footerSetting) Defaults() map[string]any  { return nil }

func TestAnEmptiedSettingIsNoLongerFound(t *testing.T) {
	setting.ResetSettings()
	t.Cleanup(setting.ResetSettings)
	setting.RegisterSetting(&footerSetting{})
	env := newSearchEnv(t)
	for i, text := range []string{`{"Footer":"since 1911"}`, `{"Footer":""}`} {
		want := 1 - i
		if w, _ := env.do(t, "PUT", "/admin/api/settings/footers", text); w.Code != 200 {
			t.Fatalf("%s: %d %s", text, w.Code, w.Body)
		}
		if got := env.search(t, "1911"); len(got) != want {
			t.Errorf("after %s the search finds %v", text, got)
		}
	}
}
