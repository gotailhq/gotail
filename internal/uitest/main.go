// Command uitest serves a small site for the browser tests in frontend/e2e. It prints its
// address and stops when its standard input closes.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing/fstest"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

type articleParts struct{}

func (articleParts) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{}, blocks.RichTextBlock{}, short{}, anySnippet{}, card{Tone: new("calm")}, box{}, blocks.BlockQuoteBlock{}, columns{}}
}

type short struct {
	Line *richtext.RichText `gotail:"features=bold|link|ul|sign|shout"`
}

func (short) Type() string { return "struct.short" }

type card struct{ Title, Tone *string }

func (card) Type() string { return "struct.card" }

type words struct{}

func (words) Blocks() []streamfield.Block { return []streamfield.Block{blocks.CharBlock{}} }

type box struct {
	Title *string
	Parts streamfield.Schema[words]
}

func (box) Type() string { return "struct.box" }

type columns struct {
	Left, Right streamfield.Schema[words]
	Days        []day
	Pictures    []media.ImageRef
	Tags        []snippet.Ref[tag] `gotail:"tagby=Title,max=3"`
	Opens       *day
	Meets       *time.Time
	Button      *button
}

type button struct{ Words, Address string }

func (button) Type() string { return "struct.button" }

type day int

func (day) Choices() []day   { return []day{6, 7} }
func (d day) String() string { return map[day]string{6: "Saturday", 7: "Sunday"}[d] }

func (columns) Type() string { return "struct.columns" }

// anySnippet is a project's own block, edited with one of the admin's editors.
type anySnippet struct {
	SnippetType string `json:"snippet_type"`
	SnippetID   uint   `json:"snippet_id"`
}

func (anySnippet) Type() string                                        { return "any_snippet" }
func (anySnippet) Meta() streamfield.BlockMeta                         { return streamfield.BlockMeta{Label: "Any snippet"} }
func (anySnippet) RenderPublic(context.Context) (template.HTML, error) { return "", nil }
func (anySnippet) Describe() streamfield.BlockView {
	return streamfield.BlockView{Kind: "snippet_chooser", SnippetTypes: []string{"authors", "movies", "boats"}}
}

type article struct {
	page.BasePage
	Headline string                           `json:"headline"`
	Notes    string                           `json:"notes" gorm:"type:text"`
	Body     richtext.RichText                `json:"body"`
	Parts    streamfield.Schema[articleParts] `json:"parts"`
	Cover    *media.ImageRef                  `json:"cover"`
	Rating   int                              `json:"rating" gotail:"min=1,max=5"`
	Price    float64                          `json:"price"`
	Starts   *time.Time                       `json:"starts" gotail:"date"`
	Column   *column                          `json:"column"`
	Columns  []column                         `json:"columns" gotail:"max=2"`
	Related  *page.Ref[article]               `json:"related"`
	Gallery  []media.ImageRef                 `json:"gallery" gotail:"max=6"`
	Authors  []snippet.Ref[author]            `json:"authors"`
	See      []page.Ref[article]              `json:"see" label:"See also"`
	Tags     []snippet.Ref[tag]               `json:"tags" gotail:"tagby=Title"`
	Places   []snippet.Ref[place]             `json:"places" gotail:"tagby=Name"`
}

type tag struct {
	ID    uint   `gorm:"primaryKey"`
	Title string `gorm:"uniqueIndex"`
}

func (tag) TableName() string    { return "tags" }
func (tag) DisplayName() string  { return "Tags" }
func (tag) ListFields() []string { return []string{"Title"} }

// place needs more than its name.
type place struct {
	ID   uint `gorm:"primaryKey"`
	Name string
	Town string
}

func (place) TableName() string    { return "places" }
func (place) DisplayName() string  { return "Places" }
func (place) ListFields() []string { return []string{"Name", "Town"} }

// boat has a form of two panels.
type boat struct {
	ID     uint `gorm:"primaryKey"`
	Name   string
	Tags   []snippet.Ref[tag] `gorm:"json" gotail:"tagby=Title"`
	Length *int
	Kind   *boatKind
	Home   *harbour
	Owner  *snippet.Ref[author]
	Built  *time.Time `gotail:"date"`
	IsOut  bool
}

type boatKind string

func (boatKind) Choices() []boatKind {
	return []boatKind{"Ferry", "Tug", "Yacht", "Museum ship that never leaves the harbour"}
}

// harbour has so many choices that they are a list with a search.
type harbour string

func (harbour) Choices() []harbour {
	return []harbour{"Bergen", "Bremen", "Cork", "Dover", "Gdansk", "Genoa", "Hamburg", "Hull", "Lisbon", "Odesa", "Oslo", "Porto", "Rotterdam", "Varna"}
}

func (boat) TableName() string    { return "boats" }
func (boat) DisplayName() string  { return "Boats" }
func (boat) ListFields() []string { return []string{"Name"} }
func (boat) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "What it is", Fields: []string{"Name", "Tags"}}, {Title: "Size", Fields: []string{"Length", "Kind", "Home", "Owner", "Built", "IsOut"}}}
}
func (boat) Filters() []snippet.Filter {
	return []snippet.Filter{{Field: "Kind"}, {Field: "Home", Name: "Home port"}, {Field: "Owner"}, {Field: "Built"}, {Field: "IsOut", Name: "At sea"}, {Name: "Long", Where: func(db *gorm.DB) *gorm.DB {
		return db.Where("length >= ?", 20)
	}}}
}

type column string

func (column) Choices() []column { return []column{"News", "Sport", "Weather"} }

// articleTemplate is empty, unless GoTail shows the articles itself.
var articleTemplate string

func (article) ContentType() string  { return "models.Article" }
func (article) TemplatePath() string { return articleTemplate }

type options struct {
	ID    uint `gorm:"primaryKey"`
	Motto string
	Notes string `gorm:"type:text"`
}

func (options) TableName() string         { return "options" }
func (options) DisplayName() string       { return "Options" }
func (options) Meta() setting.SettingMeta { return setting.SettingMeta{} }
func (options) Defaults() map[string]any  { return map[string]any{"Motto": "First", "Notes": "Note"} }

type author struct {
	ID        uint `gorm:"primaryKey"`
	Name      string
	Bio       *richtext.RichText
	DeletedAt gorm.DeletedAt
}

func (author) TableName() string                { return "authors" }
func (author) DisplayName() string              { return "Authors" }
func (author) ListFields() []string             { return []string{"Name"} }
func (author) EditFields() []snippet.FieldGroup { return nil }
func (author) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (author) Defaults() map[string]any         { return nil }

type movie struct {
	ID    uint `gorm:"primaryKey"`
	Name  string
	Maker *snippet.Ref[author]
	Price float64
	Stars *int `gotail:"min=1,max=5"`

	DeletedAt gorm.DeletedAt
}

func (movie) TableName() string                { return "movies" }
func (movie) DisplayName() string              { return "Movies" }
func (movie) ListFields() []string             { return []string{"Name"} }
func (movie) EditFields() []snippet.FieldGroup { return nil }
func (movie) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{Direct: true} }
func (movie) Defaults() map[string]any         { return nil }

// articleHTML has what matters to a preview: a width, a height, links and a form.
const articleHTML = `<!doctype html>
<html><head><meta name="viewport" content="width=device-width"><title>{{.Title}}</title><style>
	body { margin: 0 } main { display: block; min-height: 3000px }
	i::after { content: "wide" } @media (max-width: 1000px) { i::after { content: "medium" } } @media (max-width: 500px) { i::after { content: "small" } }
</style></head>
<body><main><h1>{{.Title}}</h1><h2>{{.Headline}}</h2><i></i>{{if .IsPreview}}<b>A draft</b>{{end}} <output>{{.Price}}</output>
{{.Body.HTML}}{{.Parts.HTML}}
<p><a href="#end">Down</a> <a href="?page=2#end">Page 2</a> <a href="/other">Another page</a></p>
<form method="post"><input name="email" aria-label="Email"><button>Send</button></form>
</main><p id="end">The end</p></body></html>`

// restlessHTML does what templates of other people do: it takes the focus, scrolls in a box, has
// a base address and steps of its own, and leads away with scripts and pictures.
const restlessHTML = `<!doctype html>
<html><head><base href="/"><title>{{.Title}}</title></head>
<body><main><h1>{{.Title}}</h1><h2>{{.Headline}}</h2>{{.Body.HTML}}
<input aria-label="Search"><script>
	const search = document.querySelector("input"), take = () => search.focus();
	take(); addEventListener("load", () => { take(); requestAnimationFrame(take); setTimeout(take, 300) });
	history.pushState({}, "");
	if ({{.Headline}} === "Leads on") setInterval(() => { open("/other"); location.href = "/other" }, 200);
</script><dialog>Do you like cookies? <button>Yes</button></dialog>
<p><a href="#end">Down</a> <svg width="90" height="20"><a href="/other"><text y="15">A picture</text></a></svg>
<button onclick="location.href = '/other'">Card</button></p>
<div class="box" style="height: 200px; overflow: auto"><p style="height: 900px">In a box</p></div>
<p style="height: 2000px"></p></main><p id="end">The end</p></body></html>`

// front answers a front end on another origin, see frontend/e2e/preview.spec.ts.
func front(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	var a article
	if err := gotail.RequestOf(r).Preview(&a); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"title": a.Title, "headline": a.Headline})
}

func main() {
	noAudit := flag.Bool("no-audit", false, "turn the audit log off")
	noTrash := flag.Bool("no-trash", false, "delete everything right away")
	empty := flag.Bool("empty", false, "create no superuser, and print the link for the first one")
	branded := flag.Bool("brand", false, "give the admin a name and a logo of its own")
	templates := flag.Bool("templates", false, "give the articles a template")
	restless := flag.Bool("restless", false, "and one that does a lot by itself")
	previewURL := flag.String("preview-url", "", "let a front end at this address show them")
	baseURL := flag.String("base-url", "", "the address of the first site, which others need")
	flag.Parse()
	dir, err := os.MkdirTemp("", "gotail-uitest-")
	check(err)
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "site.db")+"?_pragma=synchronous(0)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	check(err)
	name, logo := "", ""
	if *branded {
		name, logo = "Harbour CMS", "/favicon.ico"
	}
	if *templates {
		articleTemplate = "templates/article.html"
	}
	if *restless {
		articleTemplate = "templates/restless.html"
	}
	gotail.Embed(fstest.MapFS{"templates/article.html": {Data: []byte(articleHTML)}, "templates/restless.html": {Data: []byte(restlessHTML)}})
	app, err := gotail.New(gotail.Config{
		BaseURL:      *baseURL,
		PreviewURL:   *previewURL,
		AdminName:    name,
		AdminLogo:    logo,
		DB:           db,
		SiteName:     "UI test",
		SecretKey:    "a secret key that only the browser tests use",
		MediaDir:     filepath.Join(dir, "media"),
		DisableAudit: *noAudit,
		DisableTrash: *noTrash,
	})
	check(err)
	app.RegisterPageType(&article{})
	app.RegisterSetting(&options{})
	app.RegisterSnippet(&author{})
	app.RegisterSnippet(&movie{})
	app.RegisterSnippet(&tag{})
	app.RegisterSnippet(&place{})
	app.RegisterSnippet(&boat{})
	script, err := os.ReadFile("frontend/e2e/admin-extension.js")
	check(err)
	app.RegisterAdminScript("admin-extension.js", script)
	app.Setup()
	app.Mux().HandleFunc("GET /api/preview", front)
	if !*empty {
		_, err = auth.CreateSuperuser(app.DB(), "admin@example.com", "secret123", "Ada", "Admin")
		check(err)
	}

	addPageWithRemovedBlock(db)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	fmt.Println("http://" + l.Addr().String())
	if *empty { // Run prints the link for the first account
		check(l.Close())
		go func() { check(app.Run(l.Addr().String())) }()
	} else {
		app.StartJobs()
		go func() { check(http.Serve(l, app.Handler())) }()
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = app.Close()
	if open, err := db.DB(); err == nil {
		_ = open.Close() // or Windows would keep the files
	}
	check(os.RemoveAll(dir))
}

func addPageWithRemovedBlock(db *gorm.DB) {
	old := &article{Headline: "Old", Notes: "Note", Body: "<p>Text</p>", Rating: 3}
	old.Title, old.Slug = "Old blocks", "old-blocks"
	check(old.Parts.Scan(`{"items":[{"type":"gone","value":{"a":1}},{"type":"char","value":"Stays"}]}`))
	pages := page.NewStore(db)
	root, err := pages.EnsureAbstractRoot(context.Background())
	check(err)
	check(pages.CreatePage(context.Background(), root, old))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
