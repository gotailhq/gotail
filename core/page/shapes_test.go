package page_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gotail.org/core/page"
	"gotail.org/core/redirect"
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

func TestTheViewHasThePagesOlderThanItsFields(t *testing.T) {
	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &redirect.Redirect{}, &versioning.Revision{}, &trash.Entry{})
	s := page.NewStore(db)
	root, err := s.EnsureAbstractRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	start := func(proto page.PageInterface) {
		page.ResetPageTypes()
		page.RegisterPageType(proto)
		if err := page.MigrateExtras(db); err != nil {
			t.Fatal(err)
		}
	}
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
	if err := db.Table(page.ViewName("shape.Later")).Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].Title != "old" {
		t.Errorf("the view has %+v, %v", rows, err)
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
