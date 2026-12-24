package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
	"github.com/gotailhq/gotail/internal/testutil"
)

// project is an app in a folder of its own, with templates.
type project struct {
	*gotail.App
	t    *testing.T
	home *page.BasePage
}

func newProject(t *testing.T, cfg gotail.Config, templates map[string]string, types ...page.PageInterface) *project {
	t.Helper()
	t.Chdir(t.TempDir())
	for name, text := range templates {
		file := filepath.Join("templates", name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	page.ResetPageTypes()
	for _, p := range types {
		page.RegisterPageType(p)
	}
	cfg.DB, cfg.SecretKey = testutil.NewTestDB(t), testutil.SecretKey
	app, err := gotail.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close(); media.UseDefaultStore(nil); media.ResetModels() })
	app.Setup()
	_, home, err := app.SiteRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return &project{App: app, t: t, home: home}
}

func (s *project) publish(parent *page.BasePage, slug string, p page.PageInterface) *page.BasePage {
	s.t.Helper()
	base, store := p.GetBasePage(), page.NewStore(s.DB())
	base.Title, base.Slug = strings.ToUpper(slug), slug
	if err := store.CreatePage(context.Background(), parent, p); err != nil {
		s.t.Fatal(err)
	}
	if err := store.Publish(context.Background(), p); err != nil {
		s.t.Fatal(err)
	}
	return base
}

func (s *project) visit(path string) (int, string) {
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w.Code, w.Body.String()
}

type photo struct {
	media.Image `gorm:"embedded"`
	Credit      string `json:"credit"`
}

func (photo) TableName() string { return "photos" }

type gallery struct {
	page.BasePage `gorm:"embedded"`
	Cover         media.ImageRef    `json:"cover"`
	Program       media.DocumentRef `json:"program"`
}

func (gallery) ContentType() string          { return "news.Gallery" }
func (gallery) TemplatePath() string         { return "templates/gallery.html" }
func (gallery) AllowedParentTypes() []string { return nil }
func (gallery) AllowedChildTypes() []string  { return nil }

func TestTemplateAsksForPictures(t *testing.T) {
	site := newProject(t, gotail.Config{ImageModel: &photo{}}, map[string]string{
		"gallery.html": `{{.Cover.HTML "fill-40x30|format-webp"}} {{.Cover.URL "width-20"}} {{.Cover.HTML}} by {{.Cover.Get.Credit}} {{.Program.Get.Title}}!`,
	}, &gallery{})
	store := media.NewStore(site.DB(), site.Config().MediaStorage())
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	stored, err := store.UploadImage(context.Background(), media.Image{Title: "Crane", AltText: "A crane", OriginalFilename: "crane.png"}, &file)
	if err != nil {
		t.Fatal(err)
	}
	if err := site.DB().Model(&photo{}).Where("id = ?", stored.ID).Update("credit", "Ada").Error; err != nil {
		t.Fatal(err)
	}

	site.publish(site.home, "with", &gallery{Cover: media.ImageRef(stored.ID)})
	want := regexp.MustCompile(`^<img src="/media/\S+\.webp" alt="A crane" width="40" height="30"> /media/\S+width-20\.png <img src="/media/\S+crane\S*\.png" alt="A crane" width="80" height="40"> by Ada !$`)
	if code, body := site.visit("/with"); code != 200 || !want.MatchString(body) {
		t.Errorf("a visitor gets %d %s", code, body)
	}
	site.publish(site.home, "without", &gallery{})
	if code, body := site.visit("/without"); code != 200 || strings.TrimSpace(body) != "by  !" {
		t.Errorf("without a picture a visitor gets %d %q", code, body)
	}
}

type author struct {
	ID   uint   `gorm:"primarykey"`
	Name string `json:"name"`
}

func (author) TableName() string                { return "authors" }
func (author) DisplayName() string              { return "Authors" }
func (author) ListFields() []string             { return []string{"Name"} }
func (author) SearchFields() []string           { return nil }
func (author) EditFields() []snippet.FieldGroup { return nil }
func (author) Defaults() map[string]any         { return nil }
func (author) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }

type article struct {
	page.BasePage `gorm:"embedded"`
	Author        snippet.Ref[author] `json:"author"`
}

func (article) ContentType() string          { return "news.Article" }
func (article) TemplatePath() string         { return "templates/article.html" }
func (article) AllowedParentTypes() []string { return nil }
func (article) AllowedChildTypes() []string  { return nil }

func TestTemplatePrintsOneFieldOfASnippet(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&author{})
	site := newProject(t, gotail.Config{}, map[string]string{"article.html": `{{if .Author}}by {{end}}{{.Author.Get.Name}}`}, &article{})
	ada := author{Name: "Ada"}
	if err := site.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	for slug, want := range map[string]struct {
		id   uint
		text string
	}{"ada": {ada.ID, "by Ada"}, "nobody": {0, ""}, "gone": {99, "by "}} {
		site.publish(site.home, slug, &article{Author: snippet.Ref[author](want.id)})
		if code, body := site.visit("/" + slug); code != 200 || body != want.text {
			t.Errorf("%s: a visitor gets %d %q, want %q", slug, code, body, want.text)
		}
	}
}

type section struct {
	page.BasePage `gorm:"embedded"`
	Intro         string `json:"intro"`
}

func (section) ContentType() string          { return "news.Section" }
func (section) TemplatePath() string         { return "templates/section.html" }
func (section) AllowedParentTypes() []string { return nil }
func (section) AllowedChildTypes() []string  { return nil }

func TestTemplateListsOtherPages(t *testing.T) {
	site := newProject(t, gotail.Config{}, map[string]string{
		"section.html": `{{range .Ancestors}}{{.Title}} > {{end}}{{.Title}}:{{range .Children}} {{.Title}} {{.URL}} "{{.Intro}}"{{end}}` +
			`; up to {{with .Parent}}{{.URL}}{{end}}; menu{{range .Home.Children}} {{.Title}}{{end}}`,
	}, &section{})
	news := site.publish(site.home, "news", &section{Intro: "Fresh"})
	site.publish(site.home, "about", &section{})
	port := site.publish(news, "port", &section{Intro: "Ships"})
	site.publish(news, "arts", &section{})
	site.publish(port, "deep", &section{})
	draft := &section{}
	draft.Title, draft.Slug = "Draft", "draft"
	if err := page.NewStore(site.DB()).CreatePage(context.Background(), news, draft); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/":               `Home: NEWS /news "Fresh" ABOUT /about ""; up to ; menu NEWS ABOUT`,
		"/news":           `Home > NEWS: PORT /news/port "Ships" ARTS /news/arts ""; up to /; menu NEWS ABOUT`,
		"/news/port/deep": `Home > NEWS > PORT > DEEP:; up to /news/port; menu NEWS ABOUT`,
	} {
		if code, body := site.visit(path); code != 200 || html.UnescapeString(body) != want {
			t.Errorf("%s gives %d\n%s, want\n%s", path, code, body, want)
		}
	}
	if err := page.NewStore(site.DB()).Publish(context.Background(), draft); err != nil {
		t.Fatal(err)
	}
	if _, body := site.visit("/news"); !strings.Contains(body, "DRAFT") && !strings.Contains(body, "Draft /news/draft") {
		t.Errorf("a page that has just gone online is missing in %s", body)
	}
}

func TestTemplateFuncs(t *testing.T) {
	site := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"shout": strings.ToUpper}}, map[string]string{
		"section.html": `{{template "base.html" .}}{{define "main"}}{{shout .Intro}}{{end}}`,
		"base.html":    `{{shout "news"}}: {{block "main" .}}{{end}}`,
		"404.html":     `{{shout "gone"}}`,
	}, &section{})
	site.publish(site.home, "port", &section{Intro: "ships"})
	if code, body := site.visit("/port"); code != 200 || body != "NEWS: SHIPS" {
		t.Errorf("a visitor gets %d %q", code, body)
	}
	if code, body := site.visit("/nowhere"); code != 404 || body != "GONE" {
		t.Errorf("a visitor of a missing page gets %d %q", code, body)
	}
}

type longread struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[longreadBody] `json:"body"`
}

func (longread) ContentType() string          { return "news.Longread" }
func (longread) TemplatePath() string         { return "templates/longread.html" }
func (longread) AllowedParentTypes() []string { return nil }
func (longread) AllowedChildTypes() []string  { return nil }

type longreadBody struct{}

var longreadBlocks []streamfield.Block

func (longreadBody) Blocks() []streamfield.Block { return longreadBlocks }

func TestBlocksWithTemplates(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&author{})
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	byline := blocks.RegisterSnippetChooser("byline", &author{})
	card := blocks.RegisterStructBlock("struct.card",
		blocks.StructField{Name: "text", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "big", Block: blocks.BooleanBlock{}},
		blocks.StructField{Name: "day", Block: blocks.DateBlock{}},
		blocks.StructField{Name: "by", Block: byline},
		blocks.StructField{Name: "photo", Block: blocks.ImageChooserBlock{}},
		blocks.StructField{Name: "more", Block: blocks.PageChooserBlock{}},
	)
	plain := blocks.RegisterStructBlock("struct.fact", blocks.StructField{Name: "text", Block: blocks.CharBlock{}}, blocks.StructField{Name: "big", Block: blocks.BooleanBlock{}})
	longreadBlocks = []streamfield.Block{blocks.BlockQuoteBlock{}, blocks.CharBlock{}, blocks.ImageChooserBlock{}, byline, card, plain}

	site := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"shout": strings.ToUpper}}, map[string]string{
		"longread.html":             `{{.Body.HTML}}`,
		"blocks/block_quote.html":   `<q>{{shout .Content}}</q>`,
		"blocks/struct.card.html":   `<i{{if .big}} big{{end}}>{{.text}} {{.day.Format "2 January"}} {{.by.Name}} {{with .more}}{{.URL}}{{end}}{{.photo.HTML "width-10"}}</i>`,
		"snippets/authors.html":     `<b>{{.Name}}</b>`,
		"blocks/image_chooser.html": `<figure>{{.HTML}}</figure>`,
	}, &longread{})
	ada := author{Name: "Ada"}
	if err := site.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	story := &longread{}
	if err := json.Unmarshal(fmt.Appendf(nil, `{"items":[
		{"type":"block_quote","value":{"content":"ahoy"}},
		{"type":"char","value":"a & b"},
		{"type":"image_chooser","value":0},
		{"type":"byline","value":{"snippet_type":"authors","snippet_id":%d}},
		{"type":"struct.card","value":{"text":"<Hi>","big":true,"day":"2026-10-30","by":{"snippet_type":"authors","snippet_id":%d},"more":%d}},
		{"type":"struct.card","value":{"text":"Ho","day":"2026-10-31"}},
		{"type":"struct.fact","value":{"text":"42 & more","big":true}}
	]}`, ada.ID, ada.ID, site.home.ID), &story.Body); err != nil {
		t.Fatal(err)
	}
	site.publish(site.home, "long", story)
	want := `<q>AHOY</q>` + `a &amp; b` + `<b>Ada</b>` + `<i big>&lt;Hi&gt; 30 October Ada /</i>` + `<i>Ho 31 October  </i>` +
		`<div class="fact"><div class="text">42 &amp; more</div></div>`
	if code, body := site.visit("/long"); code != 200 || body != want {
		t.Errorf("a visitor gets %d\n%s, want\n%s", code, body, want)
	}
}
