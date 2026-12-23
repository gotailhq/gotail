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
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
	"github.com/gotailhq/gotail/core/streamfield"
	"github.com/gotailhq/gotail/core/streamfield/blocks"
)

type articleParts struct{}

func (articleParts) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{}, blocks.RichTextBlock{}, shortText, anySnippet{}, card, box}
}

var shortText = blocks.RegisterRichTextBlock("rich_text.short", richtext.Only("bold", "link", "ul", "sign", "shout"))

var card = blocks.RegisterStructBlock("struct.card",
	blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
	blocks.StructField{Name: "tone", Block: blocks.CharBlock{}, Default: "calm"},
)

var box = blocks.RegisterStructBlock("struct.box",
	blocks.StructField{Name: "title", Block: blocks.CharBlock{}},
	blocks.StructField{Name: "parts", Block: blocks.RegisterStreamBlock("stream.group", blocks.CharBlock{})},
)

// anySnippet is a project's own block, edited with one of the admin's editors.
type anySnippet struct {
	SnippetType string `json:"snippet_type"`
	SnippetID   uint   `json:"snippet_id"`
}

func (anySnippet) Type() string                                        { return "any_snippet" }
func (anySnippet) Meta() streamfield.BlockMeta                         { return streamfield.BlockMeta{Label: "Any snippet"} }
func (anySnippet) Validate() error                                     { return nil }
func (anySnippet) RenderPublic(context.Context) (template.HTML, error) { return "", nil }
func (anySnippet) Describe() streamfield.BlockView {
	return streamfield.BlockView{Kind: "snippet_chooser", SnippetTypes: []string{"authors", "movies"}}
}

type article struct {
	page.BasePage `gorm:"embedded"`
	Headline      string                           `json:"headline"`
	Notes         string                           `json:"notes" gorm:"type:text"`
	Body          richtext.RichText                `json:"body"`
	Parts         streamfield.Schema[articleParts] `json:"parts"`
	Cover         media.ImageRef                   `json:"cover"`
	Rating        int                              `json:"rating" gotail:"min=1,max=5"`
	Price         float64                          `json:"price"`
	Starts        *time.Time                       `json:"starts" gotail:"date"`
}

func (article) ContentType() string          { return "models.Article" }
func (article) TemplatePath() string         { return "" }
func (article) AllowedParentTypes() []string { return nil }
func (article) AllowedChildTypes() []string  { return nil }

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
	ID   uint `gorm:"primaryKey"`
	Name string
}

func (author) TableName() string                { return "authors" }
func (author) DisplayName() string              { return "Authors" }
func (author) ListFields() []string             { return []string{"Name"} }
func (author) SearchFields() []string           { return []string{"Name"} }
func (author) EditFields() []snippet.FieldGroup { return nil }
func (author) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (author) Defaults() map[string]any         { return nil }

type movie struct {
	ID    uint `gorm:"primaryKey"`
	Name  string
	Maker snippet.Ref[author]
	Price float64
	Stars *int `gotail:"min=1,max=5"`
}

func (movie) TableName() string                { return "movies" }
func (movie) DisplayName() string              { return "Movies" }
func (movie) ListFields() []string             { return []string{"Name"} }
func (movie) SearchFields() []string           { return []string{"Name"} }
func (movie) EditFields() []snippet.FieldGroup { return nil }
func (movie) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{Direct: true} }
func (movie) Defaults() map[string]any         { return nil }

func main() {
	noAudit := flag.Bool("no-audit", false, "turn the audit log off")
	empty := flag.Bool("empty", false, "create no superuser")
	branded := flag.Bool("brand", false, "give the admin a name and a logo of its own")
	flag.Parse()
	dir, err := os.MkdirTemp("", "gotail-uitest-")
	check(err)
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "site.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	check(err)
	name, logo := "", ""
	if *branded {
		name, logo = "Harbour CMS", "/favicon.ico"
	}
	app, err := gotail.New(gotail.Config{
		AdminName:    name,
		AdminLogo:    logo,
		DB:           db,
		SiteName:     "UI test",
		SecretKey:    "a secret key that only the browser tests use",
		MediaDir:     filepath.Join(dir, "media"),
		DisableAudit: *noAudit,
	})
	check(err)
	streamfield.RegisterBlock(anySnippet{})
	app.RegisterPageType(&article{})
	app.RegisterSetting(&options{})
	app.RegisterSnippet(&author{})
	app.RegisterSnippet(&movie{})
	script, err := os.ReadFile("frontend/e2e/admin-extension.js")
	check(err)
	app.RegisterAdminScript("admin-extension.js", script)
	app.Setup()
	if !*empty {
		_, err = app.CreateSuperuser("admin@example.com", "secret123", "Ada", "Admin")
		check(err)
	}

	addPageWithRemovedBlock(db)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	go func() { check(http.Serve(l, app.Handler())) }()
	fmt.Println("http://" + l.Addr().String())
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = app.Close()
	_ = os.RemoveAll(dir)
}

func addPageWithRemovedBlock(db *gorm.DB) {
	old := &article{Headline: "Old", Notes: "Note", Body: "<p>Text</p>", Rating: 3}
	old.Title, old.Slug = "Old blocks", "old-blocks"
	old.Parts.Items = []streamfield.TypedBlock{
		{Type: "gone", Value: json.RawMessage(`{"a":1}`)},
		{Type: "char", Value: json.RawMessage(`"Stays"`)},
	}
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
