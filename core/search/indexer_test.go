package search_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
)

// idxBodySchema has one text block, which is indexed, and one chooser, which is not.
type idxBodySchema struct{}

func (idxBodySchema) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.ImageChooserBlock{}}
}

type idxPage struct {
	page.BasePage `gorm:"embedded"`
	Subtitle      string                            `json:"subtitle"`
	Summary       richtext.RichText                 `json:"summary"`
	Hero          media.ImageRef                    `json:"hero"`
	Body          streamfield.Schema[idxBodySchema] `json:"body"`
}

func (p idxPage) ContentType() string          { return "idx.IndexedPage" }
func (p idxPage) AllowedParentTypes() []string { return nil }
func (p idxPage) AllowedChildTypes() []string  { return nil }
func (p idxPage) TemplatePath() string         { return "" }

type idxAuthor struct {
	ID   uint    `gorm:"primarykey"`
	Name string  `json:"name"`
	Bio  *string `json:"bio"`
}

func (idxAuthor) TableName() string      { return "idx_authors" }
func (idxAuthor) DisplayName() string    { return "Authors" }
func (idxAuthor) ListFields() []string   { return []string{"Name"} }
func (idxAuthor) SearchFields() []string { return []string{"Name", "Bio"} }
func (idxAuthor) EditFields() []snippet.FieldGroup {
	return nil
}
func (idxAuthor) Meta() snippet.SnippetMeta { return snippet.SnippetMeta{} }

func (idxAuthor) Defaults() map[string]any { return nil }

type idxSettings struct {
	ID           uint   `gorm:"primarykey"`
	ContactEmail string `json:"contact_email"`
	Footer       string `json:"footer"`
}

func (idxSettings) TableName() string   { return "idx_settings" }
func (idxSettings) DisplayName() string { return "Site settings" }

func (idxSettings) Meta() setting.SettingMeta { return setting.SettingMeta{} }

func (idxSettings) Defaults() map[string]any { return nil }

func TestIndexerIndexesEveryKind(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&idxPage{})
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&idxAuthor{})
	setting.ResetSettings()
	setting.RegisterSetting(&idxSettings{})

	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Document{},
		&search.ContentIndex{}, &idxAuthor{}, &idxSettings{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	store := page.NewStore(db)
	backend := search.NewSimpleBackend(db)
	indexer := search.NewIndexer(page.NewStore(db), backend)

	root, err := store.EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := &idxPage{}
	p.Title = "Quarterly report"
	p.Slug = "quarterly"
	p.Subtitle = "Numbers for the spring"
	p.Summary = richtext.RichText("<p>A <strong>summary</strong> with an &amp; entity.</p>")
	p.Hero = media.ImageRef(7)
	body := &p.Body
	if err := body.Append(blocks.RichTextBlock{HTML: "<p>The body mentions <em>aardvarks</em> once.</p>"}); err != nil {
		t.Fatal(err)
	}
	if err := body.Append(blocks.ImageChooserBlock{ImageID: 4242}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreatePage(ctx, root, p); err != nil {
		t.Fatal(err)
	}
	if err := store.Publish(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexPage(ctx, p.GetBasePage()); err != nil {
		t.Fatal(err)
	}

	bio := "Wrote the report"
	if err := db.Create(&idxAuthor{Name: "Ada", Bio: &bio}).Error; err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexSnippet(ctx, "idx_authors", 1); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&idxSettings{ContactEmail: "hello@example.com", Footer: "Built with GoTail"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexSetting(ctx, "idx_settings"); err != nil {
		t.Fatal(err)
	}

	imgStore := media.NewStore(db, media.NewLocalBackend(t.TempDir()))
	img, err := imgStore.UploadImage(ctx, media.Image{Title: "Blue square"}, bytes.NewReader(makeJPEG(t)))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(img).Update("alt_text", "a calm blue tile").Error; err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexImage(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	doc, err := imgStore.UploadDocument(ctx, media.Document{Title: "Annual accounts", DownloadFilename: "accounts.txt"}, strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexDocument(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}

	found := func(t *testing.T, q, wantType, wantTitle string) search.SearchResult {
		t.Helper()
		hits, err := backend.Search(ctx, q, search.SearchOptions{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.ContentType == wantType && h.Title == wantTitle {
				return h
			}
		}
		t.Fatalf("searching %q did not find %s %q; got %+v", q, wantType, wantTitle, hits)
		return search.SearchResult{}
	}

	// Title, plain field, rich text and StreamField body.
	found(t, "quarterly", "idx.IndexedPage", "Quarterly report")
	found(t, "spring", "idx.IndexedPage", "Quarterly report")
	found(t, "entity", "idx.IndexedPage", "Quarterly report")
	bodyHit := found(t, "aardvarks", "idx.IndexedPage", "Quarterly report")
	if bodyHit.Snippet == "" {
		t.Error("a body hit came back without an excerpt")
	}
	if !bodyHit.Page || !bodyHit.Live {
		t.Errorf("a live page hit = page %v, live %v", bodyHit.Page, bodyHit.Live)
	}

	for _, q := range []string{"4242", "strong", "p>"} {
		hits, err := backend.Search(ctx, q, search.SearchOptions{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			if h.ContentType == "idx.IndexedPage" {
				t.Errorf("%q matched the page; markup and ids must not be indexed (title %q)", q, h.Title)
			}
		}
	}

	authorHit := found(t, "wrote", search.SnippetKey("idx_authors"), "Ada")
	if authorHit.TypeLabel != "Snippet: Authors" {
		t.Errorf("snippet label = %q", authorHit.TypeLabel)
	}
	found(t, "GoTail", "setting:idx_settings", "Site settings")
	if hit := found(t, "tile", search.MediaImageKey, "Blue square"); hit.TypeLabel != "Image" {
		t.Errorf("image label = %q", hit.TypeLabel)
	}
	if hit := found(t, "Annual", search.MediaDocumentKey, "Annual accounts"); hit.TypeLabel != "Document" {
		t.Errorf("document label = %q", hit.TypeLabel)
	}

	if err := indexer.Remove(ctx, search.SnippetKey("idx_authors"), 1); err != nil {
		t.Fatal(err)
	}
	hits, err := backend.Search(ctx, "wrote", search.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Errorf("a removed snippet still matches: %+v", hits)
	}
}

func TestIndexerIsIdempotentAndRebuilds(t *testing.T) {
	page.ResetPageTypes()
	page.RegisterPageType(&idxPage{})
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&idxAuthor{})
	setting.ResetSettings()

	db := testutil.NewTestDB(t, &page.BasePage{}, &page.Site{}, &media.Image{}, &media.Document{},
		&search.ContentIndex{}, &idxAuthor{}, &idxSettings{})
	if err := page.MigrateExtras(db); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	backend := search.NewSimpleBackend(db)
	indexer := search.NewIndexer(page.NewStore(db), backend)

	entry := search.Entry{Type: search.SnippetKey("idx_authors"), ID: 1, Title: "Ada", Body: "first", TypeLabel: "Snippet: Authors"}
	if err := indexer.Index(ctx, entry); err != nil {
		t.Fatal(err)
	}
	entry.Body = "second"
	if err := indexer.Index(ctx, entry); err != nil {
		t.Fatal(err)
	}

	var n int64
	if err := db.Model(&search.ContentIndex{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("indexing the same object twice left %d rows, want 1", n)
	}
	hits, err := backend.Search(ctx, "second", search.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("the second save did not replace the first: %+v", hits)
	}
	if stale, _ := backend.Search(ctx, "first", search.SearchOptions{Limit: 10}); len(stale) != 0 {
		t.Errorf("the replaced text still matches: %+v", stale)
	}

	// The rebuild below reads this row.
	if err := db.Create(&idxAuthor{Name: "Ada", Bio: strPtr("second")}).Error; err != nil {
		t.Fatal(err)
	}
	if hits, _ := backend.Search(ctx, "second", search.SearchOptions{Limit: 10}); len(hits) != 1 {
		t.Errorf("the stored row is not indexed: %+v", hits)
	}

	// A rebuild drops an index row that has no object.
	if err := db.Create(&search.ContentIndex{ContentType: "ghost.Type", ObjectID: 9, Title: "Orphan"}).Error; err != nil {
		t.Fatal(err)
	}
	if built, err := indexer.Built(ctx); err != nil || built {
		t.Errorf("before a rebuild the index counts as built: %v, %v", built, err)
	}
	if err := indexer.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if built, err := indexer.Built(ctx); err != nil || !built {
		t.Errorf("after a rebuild the index counts as unfinished: %v, %v", built, err)
	}
	if err := db.Model(&search.ContentIndex{}).Where("title <> ''").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("after a rebuild the index holds %d rows, want 1", n)
	}
	if hits, _ := backend.Search(ctx, "Orphan", search.SearchOptions{Limit: 10}); len(hits) != 0 {
		t.Errorf("a rebuild kept an orphan: %+v", hits)
	}
	if hits, _ := backend.Search(ctx, "Ada", search.SearchOptions{Limit: 10}); len(hits) != 1 {
		t.Errorf("a rebuild lost an indexed row: %+v", hits)
	}
}

func strPtr(s string) *string { return &s }

// makeJPEG returns a real JPEG, because an upload is checked by its bytes.
func makeJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTextFlattening(t *testing.T) {
	type nested struct {
		Heading string
	}
	type model struct {
		Title  string
		Body   richtext.RichText
		Hero   media.ImageRef
		Nested nested
		Note   *string
		Count  int
		Flag   bool
	}
	note := "a closing thought"
	got := search.Text(model{
		Title:  "Report",
		Body:   richtext.RichText("<p>Rich <strong>text</strong> here &amp; now</p>"),
		Hero:   media.ImageRef(9),
		Nested: nested{Heading: "Sub heading"},
		Note:   &note,
		Count:  42,
		Flag:   true,
	})
	for _, want := range []string{"Report", "Rich", "text", "here", "&", "now", "Sub heading", "a closing thought"} {
		if !strings.Contains(got, want) {
			t.Errorf("flattened text %q is missing %q", got, want)
		}
	}
	for _, unwanted := range []string{"<", "strong", "42", "true"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("flattened text %q should not contain %q", got, unwanted)
		}
	}
}

func TestPlainTextIsIndexedAsItIs(t *testing.T) {
	const plain = "if a <b and c> d, children < 12 pay nothing"
	p := &idxPage{Subtitle: plain, Summary: "<p>5 &lt; 6 and 7 &gt; 6</p>"}
	if got, want := search.PageEntry(p.GetBasePage(), p).Body, plain+" 5 < 6 and 7 > 6"; got != want {
		t.Errorf("a page: %q, want %q", got, want)
	}
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&idxAuthor{})
	reg, _ := snippet.LookupSnippet("idx_authors")
	bio := plain
	if got, _ := search.SnippetEntry(reg, &idxAuthor{Name: plain, Bio: &bio}); got.Title != plain || got.Body != plain {
		t.Errorf("a snippet: %+v", got)
	}
	setting.ResetSettings()
	setting.RegisterSetting(&idxSettings{})
	settings, _ := setting.LookupSetting("idx_settings")
	if got, _ := search.SettingEntry(settings, &idxSettings{Footer: plain}); got.Body != plain {
		t.Errorf("a setting: %+v", got)
	}
	if got := search.ImageEntry(&media.Image{Title: plain, AltText: plain}); got.Title != plain || got.Body != plain {
		t.Errorf("an image: %+v", got)
	}
	if got := search.DocumentEntry(&media.Document{Title: plain}); got.Title != plain {
		t.Errorf("a document: %+v", got)
	}
}

// credited and dated are models of a project, as in the guide about users and files.
type credited struct {
	media.Image `gorm:"embedded"`
	Credit      string `gorm:"-"`
}

type dated struct {
	media.Document `gorm:"embedded"`
	Season         string `gorm:"-"`
}

func TestAnImageOfTheProjectIsFoundByItsAltText(t *testing.T) {
	photo := &credited{media.Image{Title: "Quay", AltText: "A zebra on a boat", OriginalFilename: "dsc42.jpg"}, "Yann"}
	if got := search.ImageEntry(photo); got.Title != "Quay" || got.Body != "A zebra on a boat dsc42.jpg Yann" {
		t.Errorf("an image: %+v", got)
	}
	menu := &dated{media.Document{Title: "Menu", DownloadFilename: "menu.pdf"}, "Winter"}
	if got := search.DocumentEntry(menu); got.Title != "Menu" || got.Body != "menu.pdf Winter" {
		t.Errorf("a document: %+v", got)
	}
}

func TestSettingEntrySkipsEmptyRows(t *testing.T) {
	setting.ResetSettings()
	setting.RegisterSetting(&idxSettings{})
	reg, ok := setting.LookupSetting("idx_settings")
	if !ok {
		t.Fatal("the setting was not registered")
	}
	if _, ok := search.SettingEntry(reg, &idxSettings{}); ok {
		t.Error("an empty setting row was indexed")
	}
	if _, ok := search.SettingEntry(reg, &idxSettings{Footer: "Built with GoTail"}); !ok {
		t.Error("a setting row with text was not indexed")
	}
}

func TestABlockWithoutWordsHasNone(t *testing.T) {
	p := &idxPage{Subtitle: "Harbour"}
	if err := p.Body.Append(blocks.ImageChooserBlock{ImageID: 7}); err != nil {
		t.Fatal(err)
	}
	if got := search.PageEntry(p.GetBasePage(), p).Body; got != "Harbour" {
		t.Errorf("a page with a picture is found by %q", got)
	}
}
