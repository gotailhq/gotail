package page_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/search"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

type shapeAuthor struct {
	ID   uint
	Name string
}

type shapeTag struct {
	ID   uint
	Name string
}

type shapePhoto struct {
	ID      uint
	ShapeID uint
}

type shapeAddress struct{ Street, City string }

type ShapeHero struct {
	HeroTitle string `json:"hero_title"`
}

func (ShapeHero) Loud() string { return "!" }

type shapePage struct {
	page.BasePage
	ShapeHero
	City     string
	Billing  shapeAddress `gorm:"embedded;embeddedPrefix:billing_"`
	Shipping shapeAddress `gorm:"embedded;embeddedPrefix:shipping_"`
	AuthorID *uint
	Author   *shapeAuthor
	Tags     []shapeTag   `gorm:"many2many:shape_page_tags"`
	Photos   []shapePhoto `gorm:"foreignKey:ShapeID"`
	Ignored  *shapeTag    `gorm:"-"`
	Body     string       `gorm:"Column:body_text"`
	Price    float64      `gorm:"type:decimal(10,2)"`
	Shown    bool         `gorm:"default:true"`
	Data     json.RawMessage
}

type shapeChildPage struct {
	ShapeBase
	Extra string
}

type ShapeBase struct {
	page.BasePage
	Intro string
}

func (shapePage) ContentType() string               { return "shape.Page" }
func (shapePage) AllowedParentTypes() []string      { return nil }
func (shapePage) AllowedChildTypes() []string       { return nil }
func (shapePage) TemplatePath() string              { return "" }
func (shapeChildPage) ContentType() string          { return "shape.Child" }
func (shapeChildPage) AllowedParentTypes() []string { return nil }
func (shapeChildPage) AllowedChildTypes() []string  { return nil }
func (shapeChildPage) TemplatePath() string         { return "" }

func TestPageTypesOfEveryShape(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&shapePage{})
	page.RegisterPageType(&shapeChildPage{})
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &shapeAuthor{}, &shapeTag{}, &shapePhoto{})
	for range 2 {
		if err := page.MigrateExtras(db); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	s := page.NewStore(db)
	root, err := s.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	author := shapeAuthor{Name: "Ada"}
	db.Create(&author)
	want := shapePage{
		ShapeHero: ShapeHero{HeroTitle: "Hello"}, City: "Paris", Billing: shapeAddress{"Bill street", "Kyiv"}, Shipping: shapeAddress{"Ship street", "Lviv"},
		AuthorID: &author.ID, Body: "text", Price: 9.99, Data: json.RawMessage(`{"longer":1,"b":2}`),
	}
	p := want
	p.Title, p.Slug = "Shop", "shop"
	if err := s.CreatePage(ctx, root, &p); err != nil {
		t.Fatal(err)
	}
	if !p.Shown {
		t.Error("the page does not know the default that was stored")
	}
	if err := s.Publish(ctx, &p); err != nil {
		t.Fatal(err)
	}
	p.Title = "Our shop"
	if err := s.SavePage(ctx, &p); err != nil {
		t.Fatal(err)
	}
	draft, err := s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, draft); err != nil {
		t.Fatal(err)
	}
	var got shapePage
	if err := db.Table(page.ViewName("shape.Page")).Preload("Author").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Title != "Our shop" || got.HeroTitle != want.HeroTitle || got.City != want.City || got.Billing != want.Billing || got.Shipping != want.Shipping ||
		got.Body != want.Body || got.Price != want.Price || !got.Shown || got.Author == nil || got.Author.Name != "Ada" {
		t.Errorf("published %+v", got)
	}
	if err := s.SavePage(ctx, &p); err != nil {
		t.Fatal(err)
	}
	if p.HasUnpublishedChanges {
		t.Error("the same content counts as a change")
	}

	child := &shapeChildPage{ShapeBase: ShapeBase{Intro: "in"}, Extra: "ex"}
	child.Title, child.Slug = "Child", "child"
	if err := s.CreatePage(ctx, root, child); err != nil {
		t.Fatal(err)
	}
	full, err := s.GetMaterialized(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c := full.(*shapeChildPage); c.Intro != "in" || c.Extra != "ex" {
		t.Errorf("a page type built on another one came back as %+v", c)
	}
}

type shapeShadow struct {
	page.BasePage
	SortOrder int `json:"priority"`
}

func (shapeShadow) ContentType() string          { return "shape.Shadow" }
func (shapeShadow) AllowedParentTypes() []string { return nil }
func (shapeShadow) AllowedChildTypes() []string  { return nil }
func (shapeShadow) TemplatePath() string         { return "" }

type shapeTitled struct {
	page.BasePage
	Teaser string `json:"title"`
}

func (shapeTitled) ContentType() string          { return "shape.Titled" }
func (shapeTitled) AllowedParentTypes() []string { return nil }
func (shapeTitled) AllowedChildTypes() []string  { return nil }
func (shapeTitled) TemplatePath() string         { return "" }

func TestAFieldNamedLikeOneOfEveryPage(t *testing.T) {
	for field, proto := range map[string]page.PageInterface{"SortOrder": &shapeShadow{}, "Teaser": &shapeTitled{}} {
		func() {
			page.ResetPageTypes()
			defer func() {
				if said := fmt.Sprint(recover()); !strings.Contains(said, field) {
					t.Errorf("registering %T says %q", proto, said)
				}
			}()
			page.RegisterPageType(proto)
		}()
	}
}

type shapeBefore struct{ page.BasePage }

type shapeAfter struct {
	page.BasePage
	Intro string
}

func (shapeBefore) ContentType() string          { return "shape.Later" }
func (shapeBefore) AllowedParentTypes() []string { return nil }
func (shapeBefore) AllowedChildTypes() []string  { return nil }
func (shapeBefore) TemplatePath() string         { return "" }
func (shapeAfter) ContentType() string           { return "shape.Later" }
func (shapeAfter) AllowedParentTypes() []string  { return nil }
func (shapeAfter) AllowedChildTypes() []string   { return nil }
func (shapeAfter) TemplatePath() string          { return "" }

// newVersions gives a store, and a function that starts a version of the project with another type.
func newVersions(t *testing.T) (s *page.Store, root *page.BasePage, start func(page.PageInterface)) {
	t.Helper()
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{}, &versioning.Revision{}, &search.ContentIndex{}, &trash.Entry{})
	s = page.NewStore(db)
	root, err := s.EnsureAbstractRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s, root, func(proto page.PageInterface) {
		t.Helper()
		page.ResetPageTypes()
		page.RegisterPageType(proto)
		if err := page.MigrateExtras(db); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheViewHasThePagesOlderThanItsFields(t *testing.T) {
	s, root, start := newVersions(t)
	start(&shapeBefore{})
	for _, slug := range []string{"old", "gone"} {
		p := &shapeBefore{}
		p.Title, p.Slug = slug, slug
		if err := s.CreatePage(context.Background(), root, p); err != nil {
			t.Fatal(err)
		}
		if slug == "gone" {
			if err := s.DeletePage(context.Background(), p.GetBasePage(), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	start(&shapeAfter{})
	var rows []shapeAfter
	if err := s.DB().Table(page.ViewName("shape.Later")).Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].Title != "old" {
		t.Errorf("the view has %+v, %v", rows, err)
	}
}

type shapeOther struct {
	page.BasePage
	Place string
}

func (shapeOther) ContentType() string          { return "shape.Later" }
func (shapeOther) AllowedParentTypes() []string { return nil }
func (shapeOther) AllowedChildTypes() []string  { return nil }
func (shapeOther) TemplatePath() string         { return "" }

// While servers get a new version one after the other, two versions read the same pages.
func TestTwoVersionsReadTheirFieldsAtTheSameTime(t *testing.T) {
	s, root, start := newVersions(t)
	start(&shapeAfter{})
	p := &shapeAfter{Intro: "in"}
	p.Title, p.Slug = "Old", "old"
	if err := s.CreatePage(context.Background(), root, p); err != nil {
		t.Fatal(err)
	}
	// PostgreSQL keeps ours as it is while one of the project reads it.
	if err := s.DB().Exec("CREATE VIEW intros AS SELECT title, intro FROM " + page.ViewName("shape.Later")).Error; err != nil {
		t.Fatal(err)
	}
	for _, next := range []page.PageInterface{&shapeOther{}, &shapeAfter{}} {
		start(next)
		var before shapeAfter
		var after shapeOther
		view := page.ViewName("shape.Later")
		if err := s.DB().Table(view).First(&before).Error; err != nil || before.Intro != "in" {
			t.Errorf("after the start of %T one version reads %q, %v", next, before.Intro, err)
		}
		if err := s.DB().Table(view).First(&after).Error; err != nil {
			t.Errorf("after the start of %T the other version cannot read: %v", next, err)
		}
	}
}

func TestADraftKeepsTheFieldsOfAnotherVersion(t *testing.T) {
	s, root, start := newVersions(t)
	ctx := context.Background()
	start(&shapeAfter{})
	p := &shapeAfter{Intro: "online"}
	p.Title, p.Slug = "Old", "old"
	if err := errors.Join(s.CreatePage(ctx, root, p), s.Publish(ctx, p)); err != nil {
		t.Fatal(err)
	}
	p.Intro = "draft"
	if err := s.SavePage(ctx, p); err != nil {
		t.Fatal(err)
	}
	start(&shapeOther{})
	other, err := s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	other.(*shapeOther).Place = "the dock"
	if err := s.SavePage(ctx, other); err != nil {
		t.Fatal(err)
	}
	start(&shapeBefore{}) // without a field of its own
	if other, err = s.GetDraft(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	other.GetBasePage().Title = "New"
	if err := s.SavePage(ctx, other); err != nil {
		t.Fatal(err)
	}
	start(&shapeAfter{})
	if draft, err := s.GetDraft(ctx, p.ID); err != nil || draft.(*shapeAfter).Intro != "draft" {
		t.Errorf("the draft has %+v, %v", draft, err)
	}
}

type shapeBoth struct {
	page.BasePage
	Intro, Place string
}

func (shapeBoth) ContentType() string          { return "shape.Later" }
func (shapeBoth) AllowedParentTypes() []string { return nil }
func (shapeBoth) AllowedChildTypes() []string  { return nil }
func (shapeBoth) TemplatePath() string         { return "" }

// The program goes back to an older version for a while, which does not have the field for the place yet.
func TestAnOlderVersionLeavesInADraftWhatItDoesNotKnow(t *testing.T) {
	s, root, start := newVersions(t)
	ctx := context.Background()
	for i, tc := range []struct {
		name string
		do   func(p *shapeAfter) error
		want string // in the editor of the newer version
	}{
		{"saving it offline", func(p *shapeAfter) error {
			p.Intro = "older"
			return errors.Join(s.Unpublish(ctx, p), s.SavePage(ctx, p))
		}, "older, at the dock, unpublished changes: false"},
		{"going back to what is online", func(p *shapeAfter) error {
			p.Intro = "online"
			return s.SavePage(ctx, p)
		}, "online, at the dock, unpublished changes: true"},
		// Nothing goes online that nobody could see. The place is only in the history then.
		{"publishing it", func(p *shapeAfter) error { return s.Publish(ctx, p) }, "draft, at the pier, unpublished changes: false"},
	} {
		start(&shapeBoth{})
		p := &shapeBoth{Intro: "online", Place: "at the pier"}
		p.Title, p.Slug = tc.name, fmt.Sprint("page-", i)
		if err := errors.Join(s.CreatePage(ctx, root, p), s.Publish(ctx, p)); err != nil {
			t.Fatal(err)
		}
		p.Intro, p.Place = "draft", "at the dock"
		if err := s.SavePage(ctx, p); err != nil {
			t.Fatal(err)
		}
		start(&shapeAfter{})
		older, err := s.GetDraft(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := tc.do(older.(*shapeAfter)); err != nil {
			t.Fatal(tc.name, err)
		}
		start(&shapeBoth{})
		again, err := s.GetDraft(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SavePage(ctx, again); err != nil {
			t.Fatal(err)
		}
		now := again.(*shapeBoth)
		if got := fmt.Sprintf("%s, %s, unpublished changes: %v", now.Intro, now.Place, now.HasUnpublishedChanges); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	var drafts int64
	if err := s.DB().Table("gotail_page_drafts").Count(&drafts).Error; err != nil || drafts != 1 {
		t.Errorf("the newer version leaves %d drafts (%v), want the one with unpublished changes", drafts, err)
	}
}

// While the servers get a new version one after the other, an old one may publish what somebody has planned with the new one.
func TestAPlannedPageGoesOnlineWithWhatOnlyTheNewerVersionKnows(t *testing.T) {
	s, root, start := newVersions(t)
	ctx := context.Background()
	start(&shapeBoth{})
	p := &shapeBoth{Intro: "online", Place: "at the pier"}
	p.Title, p.Slug = "Tide", "tide"
	if err := errors.Join(s.CreatePage(ctx, root, p), s.Publish(ctx, p)); err != nil {
		t.Fatal(err)
	}
	p.Intro, p.Place = "draft", "at the dock"
	if err := errors.Join(s.SavePage(ctx, p), s.SchedulePublish(ctx, p, time.Now().Add(time.Hour), 0)); err != nil {
		t.Fatal(err)
	}
	start(&shapeAfter{})
	older, err := s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, due := range comeDue(t, s) {
		if err := s.PublishScheduled(ctx, older, due); err != nil {
			t.Fatal(err)
		}
	}
	start(&shapeBoth{})
	live, err := s.GetMaterialized(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if now := live.(*shapeBoth); now.Intro != "draft" || now.Place != "at the dock" || now.HasUnpublishedChanges {
		t.Errorf("online are %q and %q, unpublished changes: %v", now.Intro, now.Place, now.HasUnpublishedChanges)
	}
	var drafts int64
	if err := s.DB().Table("gotail_page_drafts").Count(&drafts).Error; err != nil || drafts != 0 {
		t.Errorf("%d drafts are left, %v", drafts, err)
	}
}

type (
	shapeBare  struct{ page.BasePage }
	shapeFirst struct {
		page.BasePage
		Intro string `gorm:"not null"`
		Data  json.RawMessage
	}
)

func (shapeBare) ContentType() string           { return "shape.First" }
func (shapeBare) AllowedParentTypes() []string  { return nil }
func (shapeBare) AllowedChildTypes() []string   { return nil }
func (shapeBare) TemplatePath() string          { return "" }
func (shapeFirst) ContentType() string          { return "shape.First" }
func (shapeFirst) AllowedParentTypes() []string { return nil }
func (shapeFirst) AllowedChildTypes() []string  { return nil }
func (shapeFirst) TemplatePath() string         { return "" }

// The same with the first fields that a type gets: the page has no row for them while only the old program has seen it.
func TestAPlannedPageGoesOnlineWithTheFirstFieldsOfItsType(t *testing.T) {
	s, root, start := newVersions(t)
	ctx := context.Background()
	use := func(p page.PageInterface) { page.ResetPageTypes(); page.RegisterPageType(p) } // a program that runs already
	start(&shapeBare{})
	start(&shapeFirst{})
	use(&shapeBare{})
	p := &shapeBare{}
	p.Title, p.Slug = "Tide", "tide"
	if err := errors.Join(s.CreatePage(ctx, root, p), s.Publish(ctx, p)); err != nil {
		t.Fatal(err)
	}
	use(&shapeFirst{})
	draft, err := s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	newer := draft.(*shapeFirst)
	newer.Intro, newer.Data = "planned", json.RawMessage(`{"tide":[1,2]}`)
	if err := errors.Join(s.SavePage(ctx, newer), s.SchedulePublish(ctx, newer, time.Now().Add(time.Hour), 0)); err != nil {
		t.Fatal(err)
	}
	use(&shapeBare{})
	older, err := s.GetDraft(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, due := range comeDue(t, s) {
		if err := s.PublishScheduled(ctx, older, due); err != nil {
			t.Fatal(err)
		}
	}
	use(&shapeFirst{})
	live, err := s.GetMaterialized(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if now := live.(*shapeFirst); now.Intro != "planned" || string(now.Data) != `{"tide":[1,2]}` && string(now.Data) != `{"tide": [1, 2]}` {
		t.Errorf("online are %q and %s", now.Intro, now.Data)
	}
}

type shapeHidden struct {
	page.BasePage
	hiddenGroup
}

type hiddenGroup struct{ Lost string }

func (shapeHidden) ContentType() string          { return "shape.Hidden" }
func (shapeHidden) AllowedParentTypes() []string { return nil }
func (shapeHidden) AllowedChildTypes() []string  { return nil }
func (shapeHidden) TemplatePath() string         { return "" }

func TestAGroupOfFieldsThatGORMIgnores(t *testing.T) {
	page.ResetPageTypes()
	defer func() {
		if said := fmt.Sprint(recover()); !strings.Contains(said, "hiddenGroup") {
			t.Errorf("registering it says %q", said)
		}
	}()
	page.RegisterPageType(&shapeHidden{})
}
