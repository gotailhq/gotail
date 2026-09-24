package search_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/search"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
	"github.com/gotailhq/gotail/internal/testutil"
)

// idxBodySchema is a StreamField schema with one text-carrying block and one
// chooser, so the walker's choices are visible: prose is indexed, an id is not.
type idxBodySchema struct{}

func (idxBodySchema) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.ImageChooserBlock{}}
}

type idxPage struct {
	page.BasePage `gorm:"embedded"`
	Subtitle      string                                `json:"subtitle"`
	Summary       richtext.RichText                     `json:"summary"`
	Hero          media.ImageRef                        `json:"hero"`
	Body          streamfield.Schema[idxBodySchema]     `json:"body"`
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

func (idxAuthor) TableName() string       { return "idx_authors" }
func (idxAuthor) DisplayName() string     { return "Authors" }
func (idxAuthor) ListFields() []string    { return []string{"Name"} }
func (idxAuthor) SearchFields() []string  { return []string{"Name", "Bio"} }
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

// TestIndexerIndexesEveryKind covers the write side: a page (with a StreamField
// body), a snippet, a setting, an image and a document all become findable, and
// an object that is removed stops being.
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
	backend := search.NewPortableBackend(db)
	indexer := search.NewIndexer(db, backend)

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
	if err := db.Create(&idxSettings{ContactEmail: "hello@example.com", Footer: "Built with goTail"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexSetting(ctx, "idx_settings"); err != nil {
		t.Fatal(err)
	}

	imgStore := media.NewStore(db, media.NewLocalStorage(t.TempDir()))
	img, err := imgStore.Upload(ctx, "Blue square", bytes.NewReader(makeJPEG(t)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := imgStore.UpdateImage(ctx, img.ID, "Blue square", "a calm blue tile"); err != nil {
		t.Fatal(err)
	}
	if err := indexer.IndexImage(ctx, img.ID); err != nil {
		t.Fatal(err)
	}
	doc, err := imgStore.UploadDocument(ctx, "Annual accounts", "accounts.txt", strings.NewReader("hello"), 0)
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

	// Title, a plain extra field, rich text (with its markup stripped) and a
	// StreamField body are all searchable.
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

	// Markup and ids are not words: a chooser's image id must not be findable,
	// and neither must a tag name.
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

	// Snippets, settings and the media library.
	authorHit := found(t, "wrote", search.SnippetKey("idx_authors"), "Ada")
	if authorHit.TypeLabel != "Snippet: Authors" {
		t.Errorf("snippet label = %q", authorHit.TypeLabel)
	}
	found(t, "goTail", search.SettingKey("idx_settings"), "Site settings")
	if hit := found(t, "tile", search.MediaImageKey, "Blue square"); hit.TypeLabel != "Image" {
		t.Errorf("image label = %q", hit.TypeLabel)
	}
	if hit := found(t, "Annual", search.MediaDocumentKey, "Annual accounts"); hit.TypeLabel != "Document" {
		t.Errorf("document label = %q", hit.TypeLabel)
	}

	// A removed object stops matching.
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

// TestIndexerIsIdempotentAndRebuilds covers the two properties the indexer has
// to have for saves and startups to be safe: indexing the same object twice
// replaces its row rather than adding one, and a rebuild arrives at the same
// place from an empty table.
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
	backend := search.NewPortableBackend(db)
	indexer := search.NewIndexer(db, backend)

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

	// The row's own text is replaced, not duplicated, and a rebuild arrives at
	// the same place from the content rather than from the index.
	if err := db.Create(&idxAuthor{Name: "Ada", Bio: strPtr("second")}).Error; err != nil {
		t.Fatal(err)
	}
	if hits, _ := backend.Search(ctx, "second", search.SearchOptions{Limit: 10}); len(hits) != 1 {
		t.Errorf("the stored row is not indexed: %+v", hits)
	}

	// A row that nothing owns any more goes on rebuild; a row that does stays.
	if err := db.Create(&search.ContentIndex{ContentType: "ghost.Type", ObjectID: 9, Title: "Orphan"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := indexer.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&search.ContentIndex{}).Count(&n).Error; err != nil {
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

// makeJPEG returns a tiny real JPEG: the media store sniffs the bytes, so an
// upload has to be an image rather than a placeholder.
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

// TestTextFlattening pins the shapes the walker has to get right on its own:
// rich text loses its markup, a reference contributes nothing, a pointer field
// is followed, and a nested struct's text is included.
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

// TestSettingEntrySkipsEmptyRows covers the singleton case: a setting that was
// never edited has no row, and a row with nothing in it has nothing to find.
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
	if _, ok := search.SettingEntry(reg, &idxSettings{Footer: "Built with goTail"}); !ok {
		t.Error("a setting row with text was not indexed")
	}
}
