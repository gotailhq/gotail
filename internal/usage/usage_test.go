package usage_test

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
	"gotail.org/internal/usage"
)

type author struct {
	ID       uint
	Name     string
	Portrait *media.ImageRef
}

func (author) TableName() string   { return "authors" }
func (author) DisplayName() string { return "Authors" }

type hours struct {
	ID   uint
	Text string
}

func (hours) TableName() string   { return "hours" }
func (hours) DisplayName() string { return "Opening hours" }

type footer struct {
	ID   uint
	Note richtext.RichText
}

func (footer) TableName() string   { return "footers" }
func (footer) DisplayName() string { return "Footer" }

type photo struct {
	media.Image `gorm:"embedded"`
	By          *snippet.Ref[author]
}

type story struct {
	page.BasePage
	Cover   *media.ImageRef
	Author  *snippet.Ref[author]
	Gallery []media.ImageRef `gorm:"serializer:json"`
	Intro   richtext.RichText
	Price   int
	More    string
	Body    streamfield.Schema[body]
}

func (*story) ContentType() string          { return "usage.Story" }
func (*story) AllowedParentTypes() []string { return nil }
func (*story) AllowedChildTypes() []string  { return nil }
func (*story) TemplatePath() string         { return "" }

type plain struct{ page.BasePage }

func (*plain) ContentType() string          { return "usage.Plain" }
func (*plain) AllowedParentTypes() []string { return nil }
func (*plain) AllowedChildTypes() []string  { return nil }
func (*plain) TemplatePath() string         { return "" }

type stream struct {
	page.BasePage
	Body *streamfield.Schema[inner]
}

func (*stream) ContentType() string          { return "usage.Stream" }
func (*stream) AllowedParentTypes() []string { return nil }
func (*stream) AllowedChildTypes() []string  { return nil }
func (*stream) TemplatePath() string         { return "" }

type inner struct{}

func (inner) Blocks() []streamfield.Block { return []streamfield.Block{teams{}} }

type body struct{}

type byline struct{ By snippet.Ref[author] }

func (byline) Type() string { return "usage_author" }

type figureList struct{}

func (figureList) Blocks() []streamfield.Block { return []streamfield.Block{figure{}} }

type figures struct {
	List streamfield.Schema[figureList]
}

func (figures) Type() string { return "usage_figures" }

type figure struct {
	Picture media.ImageRef
	Width   *int
}

func (figure) Type() string { return "usage_figure" }

type owns struct{ One own }

func (owns) Type() string { return "usage_owns" }

type team struct{ Lead *snippet.Ref[author] }

func (team) Type() string { return "usage_team" }

type teamList struct{}

func (teamList) Blocks() []streamfield.Block { return []streamfield.Block{team{}} }

type teams struct {
	List streamfield.Schema[teamList]
}

func (teams) Type() string { return "usage_teams" }

// own is a project's own block, which uses editors of the admin and does not say to what it refers.
type own struct {
	Picture media.ImageRef `json:"picture"`
	By      struct {
		Table string `json:"snippet_type"`
		ID    uint   `json:"snippet_id"`
	} `json:"by"`
}

func (own) Type() string                                        { return "usage_own" }
func (own) Meta() streamfield.BlockMeta                         { return streamfield.BlockMeta{} }
func (own) Validate() error                                     { return nil }
func (own) RenderPublic(context.Context) (template.HTML, error) { return "", nil }
func (own) Describe() streamfield.BlockView {
	return streamfield.BlockView{Kind: "struct", Fields: []streamfield.BlockField{
		{Name: "picture", Kind: "image_chooser"},
		{Name: "by", Block: streamfield.BlockView{Kind: "snippet_chooser", SnippetTypes: []string{"authors"}}},
	}}
}

// silent is one without an editor, which says to what it refers.
type silent struct {
	Films []uint `json:"films"`
}

func (silent) Type() string                                        { return "usage_silent" }
func (silent) Meta() streamfield.BlockMeta                         { return streamfield.BlockMeta{} }
func (silent) Validate() error                                     { return nil }
func (silent) RenderPublic(context.Context) (template.HTML, error) { return "", nil }
func (s silent) References(add func(kind string, id uint)) {
	for _, id := range s.Films {
		add("films", id)
	}
}

type film struct {
	ID   uint
	Name string
}

func (film) TableName() string   { return "films" }
func (film) DisplayName() string { return "Films" }

func (body) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.ImageChooserBlock{}, blocks.DocumentChooserBlock{}, blocks.PageChooserBlock{}, blocks.IntegerBlock{}, blocks.URLBlock{}, blocks.RawHTMLBlock{}, byline{}, figures{}, own{}, owns{}, silent{}}
}

func items(t *testing.T, typesAndValues ...string) (s streamfield.Schema[body]) {
	t.Helper()
	var stored []streamfield.TypedBlock
	for i := 0; i < len(typesAndValues); i += 2 {
		stored = append(stored, streamfield.TypedBlock{Type: typesAndValues[i], Value: []byte(typesAndValues[i+1])})
	}
	s = testutil.Blocks[body](stored...)
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	return s
}

func newSite(t *testing.T) (*gorm.DB, *page.Store) {
	t.Helper()
	page.ResetPageTypes()
	page.RegisterPageType(&story{})
	page.RegisterPageType(&plain{})
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&author{})
	snippet.RegisterSnippet(&hours{})
	snippet.RegisterSnippet(&film{})
	setting.ResetSettings()
	setting.RegisterSetting(&footer{})
	media.RegisterImageModel(&photo{})
	t.Cleanup(func() { media.RegisterImageModel(nil) })
	db := testutil.NewTestDB(t, &search.ContentIndex{}, &page.BasePage{}, &page.Site{}, &author{}, &hours{}, &film{}, &footer{}, &photo{}, &media.StoredRendition{}, &media.FormerFile{}, &media.Document{}, &auth.User{}, &redirect.Redirect{}, &versioning.Revision{})
	if err := errors.Join(page.MigrateExtras(db), page.CreateViews(db), page.ReadTypes(db)); err != nil {
		t.Fatal(err)
	}
	return db, page.NewStore(db)
}

// uses says what has the record, in a word for each.
func uses(t *testing.T, db *gorm.DB, kind string, id uint) string {
	t.Helper()
	found, err := usage.Of(t.Context(), db, kind, id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, use := range found {
		name := fmt.Sprint(use.Kind, " ", use.ID)
		if base, ok := use.Row.(*page.BasePage); ok {
			name = base.Slug
		}
		if use.IsDraft {
			name += " (draft)"
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func TestARecordIsFoundWhereverItIsUsed(t *testing.T) {
	db, store := newSite(t)
	ctx := context.Background()
	root, err := store.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pic := func(id media.ImageRef) *media.ImageRef { return &id }
	create := func(slug string, p page.PageInterface) page.PageInterface {
		t.Helper()
		p.GetBasePage().Title, p.GetBasePage().Slug = slug, slug
		if err := store.CreatePage(ctx, root, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	twelve, by := uint(12), snippet.Ref[author](3)
	create("cover", &story{Cover: pic(12)})
	create("gallery", &story{Gallery: []media.ImageRef{4, 12}})
	create("intro", &story{Intro: `<p>Look: <img src="image:12"></p>`})
	create("block", &story{Body: items(t, "image_chooser", "12")})
	create("nested", &story{Body: items(t, "usage_figures", `{"list":{"items":[{"type":"usage_figure","value":{"picture":12,"width":3}}]}}`)})
	create("text-block", &story{Body: items(t, "rich_text", `"<p><img src=\"image:12\"></p>"`)})
	create("shared", &plain{})
	if err := db.Model(&page.BasePage{}).Where("slug = ?", "shared").UpdateColumn("og_image_id", twelve).Error; err != nil {
		t.Fatal(err)
	}
	create("document", &story{Intro: `<a href="document:12">Read</a>`, Body: items(t, "document_chooser", "12")})
	create("link", &story{Intro: `<a href="page:12#prices">There</a>`})
	create("by", &story{Author: &by, Body: items(t, "usage_author", `{"by":{"snippet_type":"authors","snippet_id":3}}`)})
	create("typed", &story{More: "https://harbour.example/media/documents/menu.pdf"})
	create("typed-block", &story{Body: items(t, "url", `"/media/documents/menu.pdf"`)})
	create("typed-text", &story{Intro: `<a href="/media/documents/menu.pdf#page=2">Menu</a>`})
	create("own", &story{Body: items(t, "usage_own", `{"picture":12,"by":{"snippet_type":"authors","snippet_id":3}}`)})
	create("own-inside", &story{Body: items(t, "usage_owns", `{"one":{"picture":12,"by":{"snippet_type":"authors","snippet_id":3}}}`)})
	create("silent", &story{Body: items(t, "usage_silent", `{"films":[4,12]}`)})
	create("quotes", &story{Intro: `<img src='image:12'>`})
	create("no-quotes", &story{Intro: `<img alt="" src=image:12>`})
	create("html", &story{Body: items(t, "raw_html", `"<img src=\"image:12\"> <a href='page:12'>There</a>"`)})
	create("copied", &story{Intro: `<img src="https://harbour.example/media/images/renditions/pier.max-1600x1600.format-webp.webp" alt="The pier">`})
	create("former", &story{Intro: `<img src="/media/images/original/old-pier.png"> <a href="/media/documents/old-menu.pdf">`})
	create("copied-block", &story{Body: items(t, "rich_text", `"<img src=\"/media/images/renditions/pier.width-400.webp\">"`)})
	// None of these is picture 12.
	create("other", &story{Cover: pic(112), Gallery: []media.ImageRef{120, 1}, Price: 12, More: "/media/images/renditions/pier.width-400_k3j2h1a.webp",
		Intro: `12 <img src="image:121"> image:12 "image:12" <img src="/media/images/renditions/pier-2.width-400.webp">`, Body: items(t, "integer", "12", "usage_figures", `{"list":{"items":[{"type":"usage_figure","value":{"picture":1,"width":12}}]}}`)})

	online := create("online", &story{Cover: pic(12)}).(*story)
	if err := store.Publish(ctx, online); err != nil {
		t.Fatal(err)
	}
	online.Cover = pic(13)
	if err := store.SavePage(ctx, online); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{&author{ID: 5, Name: "Ada", Portrait: pic(12)}, &author{ID: 6, Name: "Ines"}, &footer{ID: 1, Note: `<img src="image:12">`}, &photo{Image: media.Image{ID: 7, Title: "By Ada", File: "images/original/quay.jpg"}, By: &by},
		&photo{Image: media.Image{ID: 12, File: "images/original/pier.jpg"}},
		&media.StoredRendition{ImageID: 12, FilterSpec: "a", File: "images/renditions/pier.max-1600x1600.format-webp.webp"}, &media.StoredRendition{ImageID: 12, FilterSpec: "b", File: "images/renditions/pier.width-400.webp"},
		&media.StoredRendition{ImageID: 13, FilterSpec: "b", File: "images/renditions/pier.width-400_k3j2h1a.webp"}, &media.Document{ID: 12, File: "documents/menu.pdf"},
		&media.FormerFile{Kind: "image", ObjectID: 12, File: "images/original/old-pier.png"}, &media.FormerFile{Kind: "document", ObjectID: 12, File: "documents/old-menu.pdf"}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("INSERT INTO gotail_redirects (id, site_id, old_path, url) VALUES (2, 1, '/menu', '/media/documents/menu.pdf')").Error; err != nil { // there is no site
		t.Fatal(err)
	}

	for _, c := range []struct {
		kind string
		id   uint
		want string
	}{
		{"image", 12, "authors 5, block, copied, copied-block, cover, footers 1, former, gallery, html, intro, nested, no-quotes, online, own, own-inside, quotes, shared, text-block"},
		{"image", 13, "online (draft), other"},
		{"image", 1, "other"},
		{"image", 2, ""},
		{"document", 12, "document, former, redirect 2, typed, typed-block, typed-text"},
		{"page", 12, "html, link"},
		{"authors", 3, "by, image 7, own, own-inside"},
		{"films", 12, "silent"},
	} {
		if got := uses(t, db, c.kind, c.id); got != c.want {
			t.Errorf("%s %d is used by %q, want %q", c.kind, c.id, got, c.want)
		}
	}
	if err := store.DeletePage(ctx, online.GetBasePage(), true); err != nil {
		t.Fatal(err)
	}
	if got := uses(t, db, "image", 13); got != "other" {
		t.Errorf("a page that is gone still uses a picture: %q", got)
	}
}

func TestASnippetHasAPlaceInOtherContent(t *testing.T) {
	newSite(t)
	for table, want := range map[string]bool{"authors": true, "hours": false, "footers": false, "films": false} {
		if got := usage.HasPlaceFor(table); got != want {
			t.Errorf("something takes one of %q: %v, want %v", table, got, want)
		}
	}
	page.ResetPageTypes()
	media.RegisterImageModel(nil)
	if usage.HasPlaceFor("authors") {
		t.Error("something takes an author after the pages and the photos are gone")
	}
	page.RegisterPageType(&stream{})
	if !usage.HasPlaceFor("authors") {
		t.Error("a chooser inside of another block does not count")
	}
}
