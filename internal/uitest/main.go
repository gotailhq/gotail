// Command uitest serves a small site for frontend/tests/forms.mjs. It prints its address and
// stops when its standard input closes.
package main

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gotailhq/gotail"
	"github.com/gotailhq/gotail/core/media"
	"github.com/gotailhq/gotail/core/page"
	"github.com/gotailhq/gotail/core/richtext"
	"github.com/gotailhq/gotail/core/setting"
	"github.com/gotailhq/gotail/core/snippet"
)

type article struct {
	page.BasePage `gorm:"embedded"`
	Headline      string            `json:"headline"`
	Notes         string            `json:"notes" gorm:"type:text"`
	Body          richtext.RichText `json:"body"`
	Cover         media.ImageRef    `json:"cover"`
	Rating        int               `json:"rating" gotail:"min=1,max=5"`
	Price         float64           `json:"price"`
	Starts        *time.Time        `json:"starts" gotail:"date"`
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

func main() {
	dir, err := os.MkdirTemp("", "gotail-uitest-")
	check(err)
	db, err := gotail.OpenSQLite(filepath.Join(dir, "site.db"))
	check(err)
	app, err := gotail.New(gotail.Config{
		DB:        db,
		SiteName:  "UI test",
		SecretKey: "a secret key that only the browser tests use",
		MediaDir:  filepath.Join(dir, "media"),
	})
	check(err)
	app.RegisterPageType(&article{})
	app.RegisterSetting(&options{})
	app.RegisterSnippet(&author{})
	script, err := os.ReadFile("frontend/tests/forms-extension.js")
	check(err)
	app.RegisterAdminScript("forms-extension.js", script)
	app.Setup()
	_, err = app.CreateSuperuser("admin@example.com", "secret123", "Ada", "Admin")
	check(err)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(err)
	go func() { check(http.Serve(l, app.Handler())) }()
	fmt.Println("http://" + l.Addr().String())
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = app.Close()
	_ = os.RemoveAll(dir)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
