package tests

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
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
	cfg.DB, cfg.SecretKey = testutil.NewTestDB(t), testutil.SecretKey
	return startProject(t, cfg, templates, types...)
}

// startProject starts a project in the folder and with the database that are there.
func startProject(t *testing.T, cfg gotail.Config, templates map[string]string, types ...page.PageInterface) *project {
	t.Helper()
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
	app, err := gotail.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app.Close()
		media.UseDefaultStore(nil)
		media.RegisterImageModel(nil)
		media.RegisterDocumentModel(nil)
		auth.RegisterUserModel(nil)
	})
	app.Setup()
	_, home, err := frontOf(context.Background(), app)
	if err != nil {
		t.Fatal(err)
	}
	return &project{App: app, t: t, home: home}
}

func (s *project) publish(parent *page.BasePage, slug string, p page.PageInterface) *page.BasePage {
	s.t.Helper()
	base, store := p.GetBasePage(), pagesOf(s)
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
	project := newProject(t, gotail.Config{ImageModel: &photo{}}, map[string]string{
		"gallery.html": `{{.Cover.HTML "fill-40x30|format-webp"}} {{.Cover.URL "width-20"}} {{.Cover.HTML}} by {{.Cover.Get.Credit}} {{.Program.Get.Title}}!`,
	}, &gallery{})
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	stored := testutil.Stored(t, project.DB(), media.Image{Title: "Crane", AltText: "A crane", OriginalFilename: "crane.png", Upload: &file})
	if err := project.DB().Model(&photo{}).Where("id = ?", stored.ID).Update("credit", "Ada").Error; err != nil {
		t.Fatal(err)
	}

	project.publish(project.home, "with", &gallery{Cover: media.ImageRef(stored.ID)})
	want := regexp.MustCompile(`^<img src="/media/\S+\.webp" alt="A crane" width="40" height="30"> /media/\S+width-20\.png <img src="/media/\S+crane\S*\.png" alt="A crane" width="80" height="40"> by Ada !$`)
	if code, body := project.visit("/with"); code != 200 || !want.MatchString(body) {
		t.Errorf("a visitor gets %d %s", code, body)
	}
	project.publish(project.home, "without", &gallery{})
	if code, body := project.visit("/without"); code != 200 || strings.TrimSpace(body) != "by  !" {
		t.Errorf("without a picture a visitor gets %d %q", code, body)
	}
}

type optional struct {
	page.BasePage `gorm:"embedded"`
	Cover         *media.ImageRef      `json:"cover"`
	Program       *media.DocumentRef   `json:"program"`
	Author        *snippet.Ref[author] `json:"author"`
	Subtitle      *string              `json:"subtitle"`
	Text          *richtext.RichText   `json:"text"`
	Ends          *time.Time           `json:"ends"`
	Price         *float64             `json:"price"`
}

func (optional) ContentType() string          { return "news.Optional" }
func (optional) TemplatePath() string         { return "templates/optional.html" }
func (optional) AllowedParentTypes() []string { return nil }
func (optional) AllowedChildTypes() []string  { return nil }

func TestAnOptionalFieldThatIsEmptyPrintsNothing(t *testing.T) {
	const one = `{{.Subtitle}}{{.Cover.HTML "width-10"}}{{.Cover.URL}}{{with .Cover}}{{.FocalPoint}}{{end}}{{.Cover.Get.AltText}}` +
		`{{.Program.HTML}}{{.Program.Get.Title}}{{if .Program}}has a program{{end}}{{.Author.Get.Name}}{{printf "%s" .Author.Get.Name}}{{$p := .}}{{$p.Author.Get.Name}}{{($p).Cover.URL "width-10"}}` +
		`{{.Text.HTML}}{{.Ends.Format "15:04"}}{{with .Ends.Year}}{{.}}{{end}}{{printf "%.2f" .Price}}{{.Subtitle | printf "%s"}}{{html .Subtitle}}{{shout .Subtitle}}{{.Subtitle | shout}}{{with len .Subtitle}}{{.}}{{end}}` +
		`{{template "line" .Subtitle}}{{date .Ends}}{{.Ends | date}}{{money 1 .Price}}{{template "line" (index (both .Subtitle .Ends) 0)}}`
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&author{})
	t.Cleanup(snippet.ResetSnippets)
	project := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{
		"shout": strings.ToUpper,
		"date":  func(t time.Time) string { return t.Format("2 Jan ") },
		"money": func(decimals int, n float64) string { return strconv.FormatFloat(n, 'f', decimals, 64) + " EUR" },
		"both":  func(all ...any) []any { return all },
	}}, map[string]string{
		"optional.html": one + `{{range .Children}}|` + one + `{{end}}{{define "line"}}{{with .}}-{{.}}{{end}}{{end}}`,
	}, &optional{})
	above := project.publish(project.home, "empty", &optional{})
	if code, body := project.visit("/empty"); code != 200 || body != "" {
		t.Errorf("without anything a visitor gets %d %q", code, body)
	}

	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	picture := testutil.Stored(t, project.DB(), media.Image{AltText: "A crane", OriginalFilename: "crane.png", Upload: &file})
	ada := author{Name: "Ada"}
	if err := project.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	project.publish(above, "full", &optional{
		Cover: new(media.ImageRef(picture.ID)), Author: new(snippet.Ref[author](ada.ID)), Subtitle: new("Sea"),
		Text: new(richtext.RichText("<p>Fog.</p>")), Ends: new(time.Date(2026, 10, 30, 21, 5, 0, 0, time.Local)), Price: new(2.5),
	})
	project.publish(above, "none", &optional{})
	want := regexp.MustCompile(`^\|Sea<img [^>]*width="10"[^>]*>/media/\S+\.png50% 50%A craneAdaAdaAda/media/\S+width-10\.png<p>Fog\.</p>21:0520262\.50SeaSeaSEASEA3-Sea30 Oct 30 Oct 2\.5 EUR-Sea\|$`)
	if code, body := project.visit("/empty"); code != 200 || !want.MatchString(body) {
		t.Errorf("a list with a full and an empty one gives %d %s", code, body)
	}
}

// In Go the pointer is nil, so a wrong name could be taken for a field that is empty.
func TestAWrongNameIsAnErrorAlsoOfAnEmptyField(t *testing.T) {
	for name, want := range map[string]string{
		`{{.Cover.Htlm}}`:                       "at <.Cover.Htlm>: can't evaluate field Htlm in type *media.ImageRef",
		`{{.Ends.Fromat "15:04"}}`:              "Fromat",
		`{{.Author.Get.Nmae}}`:                  "at <.Author.Get.Nmae>: can't evaluate field Nmae in type tests.author",
		`{{range .Children}}{{end}}{{.Coverr}}`: "can't evaluate field Coverr in type *tests.optional",
	} {
		t.Run(name, func(t *testing.T) {
			project := newProject(t, gotail.Config{}, map[string]string{"optional.html": name}, &optional{})
			project.publish(project.home, "empty", &optional{})
			var log bytes.Buffer
			defer captureDefaultLog(&log)()
			if code, _ := project.visit("/empty"); code != 500 || !strings.Contains(log.String(), want) || strings.Contains(log.String(), "_gotail") {
				t.Errorf("a visitor gets %d, and the log says %s", code, &log)
			}
		})
	}
}

// The base template of the starter stands under pages and under a 404 page alike.
func TestTheBaseTemplateOfTheStarter(t *testing.T) {
	base, err := os.ReadFile("../cmd/gotail/template/templates/base.html")
	if err != nil {
		t.Fatal(err)
	}
	project := newProject(t, gotail.Config{BaseURL: "https://www.example.com"}, map[string]string{
		"base.html":    string(base),
		"section.html": `{{define "body"}}{{.Intro}}{{end}}{{template "base.html" .}}`,
		"404.html":     `{{define "body"}}Not at {{.Path}}. Try{{range .Home.Children}} {{.Title}}{{end}}.{{end}}{{template "base.html" .}}`,
	}, &section{})
	var file bytes.Buffer
	if err := png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	picture := testutil.Stored(t, project.DB(), media.Image{OriginalFilename: "crane.png", Upload: &file})
	drawing := strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1200 630"><path/></svg>`)
	logo := testutil.Stored(t, project.DB(), media.Image{OriginalFilename: "logo.svg", Upload: drawing})
	news, other := &section{Intro: "Fresh"}, &section{Intro: "Drawn"}
	news.OGImageID, other.OGImageID = &picture.ID, &logo.ID
	project.publish(project.home, "news", news)
	project.publish(project.home, "drawn", other)
	project.publish(project.home, "plain", &section{})
	for path, want := range map[string]struct {
		code     int
		has, not []string
	}{
		"/news":           {200, []string{"<title>NEWS</title>", "Fresh", `property="og:image" content="https://www.example.com/media/`}, []string{"noindex"}},
		"/plain":          {200, []string{"<title>PLAIN</title>"}, []string{"og:image"}},
		"/drawn":          {200, []string{"<title>DRAWN</title>"}, []string{"og:image"}}, // Facebook and the others show no SVG
		"/nowhere/at-all": {404, []string{"<title>404 Not Found</title>", "Not at /nowhere/at-all. Try", " NEWS", "noindex"}, nil},
		"/No_such":        {404, []string{"Not at /No_such."}, nil},
	} {
		code, body := project.visit(path)
		for _, part := range want.has {
			if code != want.code || !strings.Contains(body, part) {
				t.Errorf("%s gives %d without %q:\n%s", path, code, part, body)
			}
		}
		for _, part := range want.not {
			if strings.Contains(body, part) {
				t.Errorf("%s has %q:\n%s", path, part, body)
			}
		}
	}
}

type author struct {
	ID   uint   `gorm:"primarykey"`
	Name string `json:"name"`

	DeletedAt gorm.DeletedAt `json:"-"`
}

func (author) TableName() string    { return "authors" }
func (author) TemplatePath() string { return "templates/snippets/authors.html" }
func (author) DisplayName() string  { return "Authors" }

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
	project := newProject(t, gotail.Config{}, map[string]string{"article.html": `{{if .Author}}by {{end}}{{.Author.Get.Name}}`}, &article{})
	ada := author{Name: "Ada"}
	if err := project.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	for slug, want := range map[string]struct {
		id   uint
		text string
	}{"ada": {ada.ID, "by Ada"}, "nobody": {0, ""}, "gone": {99, "by "}} {
		project.publish(project.home, slug, &article{Author: snippet.Ref[author](want.id)})
		if code, body := project.visit("/" + slug); code != 200 || body != want.text {
			t.Errorf("%s: a visitor gets %d %q, want %q", slug, code, body, want.text)
		}
	}
}

type editor struct {
	ID   uint   `gorm:"primarykey"`
	Name string `json:"name"`
}

func (*editor) TableName() string    { return "editors" }
func (*editor) TemplatePath() string { return "templates/snippets/editors.html" }
func (*editor) DisplayName() string  { return "Editors" }

type edited struct {
	page.BasePage `gorm:"embedded"`
	Editor        snippet.Ref[*editor] `json:"editor"`
}

func (edited) ContentType() string          { return "news.Edited" }
func (edited) TemplatePath() string         { return "templates/edited.html" }
func (edited) AllowedParentTypes() []string { return nil }
func (edited) AllowedChildTypes() []string  { return nil }

func TestASnippetWithPointerMethods(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&editor{})
	project := newProject(t, gotail.Config{}, map[string]string{
		"edited.html":           `by {{.Editor.Get.Name}}, {{.Editor.HTML}}`,
		"snippets/editors.html": `<b>{{.Nmae}}</b>`,
	}, &edited{})
	ada := editor{Name: "Ada"}
	if err := project.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	for slug, want := range map[string]struct {
		id   uint
		text string
	}{"ada": {ada.ID, "by Ada, "}, "gone": {99, "by , "}, "nobody": {0, "by , "}} {
		project.publish(project.home, slug, &edited{Editor: snippet.Ref[*editor](want.id)})
		if code, body := project.visit("/" + slug); code != 200 || body != want.text {
			t.Errorf("%s: a visitor gets %d %q, want %q", slug, code, body, want.text)
		}
	}
	if !strings.Contains(log.String(), "Nmae") {
		t.Errorf("the log does not name the mistake in the template: %s", &log)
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
	project := newProject(t, gotail.Config{}, map[string]string{
		"section.html": `{{range .Ancestors}}{{.Title}} > {{end}}{{.Title}}:{{range .Children}} {{.Title}} {{.URL}} "{{.Intro}}"{{end}}` +
			`; up to {{with .Parent}}{{.URL}}{{end}}; menu{{range .Home.Children}} {{.Title}}{{end}}`,
	}, &section{})
	news := project.publish(project.home, "news", &section{Intro: "Fresh"})
	project.publish(project.home, "about", &section{})
	port := project.publish(news, "port", &section{Intro: "Ships"})
	project.publish(news, "arts", &section{})
	project.publish(port, "deep", &section{})
	draft := &section{}
	draft.Title, draft.Slug = "Draft", "draft"
	if err := pagesOf(project).CreatePage(context.Background(), news, draft); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/":               `Home: NEWS /news "Fresh" ABOUT /about ""; up to ; menu NEWS ABOUT`,
		"/news":           `Home > NEWS: PORT /news/port "Ships" ARTS /news/arts ""; up to /; menu NEWS ABOUT`,
		"/news/port/deep": `Home > NEWS > PORT > DEEP:; up to /news/port; menu NEWS ABOUT`,
	} {
		if code, body := project.visit(path); code != 200 || html.UnescapeString(body) != want {
			t.Errorf("%s gives %d\n%s, want\n%s", path, code, body, want)
		}
	}
	if err := pagesOf(project).Unpublish(context.Background(), &section{BasePage: *port}); err != nil {
		t.Fatal(err)
	}
	if _, body := project.visit("/news/port/deep"); html.UnescapeString(body) != `Home > NEWS > DEEP:; up to ; menu NEWS ABOUT` {
		t.Errorf("below a page that is not online: %s", body)
	}
	if err := pagesOf(project).Publish(context.Background(), draft); err != nil {
		t.Fatal(err)
	}
	if _, body := project.visit("/news"); !strings.Contains(body, "DRAFT") && !strings.Contains(body, "Draft /news/draft") {
		t.Errorf("a page that has just gone online is missing in %s", body)
	}
}

func TestAPageThatIsNotOnlinePrintsNothing(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{showsSection{}}
	project := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"shout": strings.ToUpper}}, map[string]string{
		"longread.html":             `{{.Body.HTML}}`,
		"blocks/shows_section.html": `{{with .Section.Get}}{{.Title}} in {{.Parent.Title}}{{with .Parent.URL}} at {{.}}{{end}}{{end}}`,
		"section.html": `{{.Title}} in {{.Parent.Title}} {{.Parent.URL}}{{range .Parent.Children}}, {{.Title}}{{end}}` +
			`; {{$p := .}}{{$p.Parent.Parent.Title}}; {{if eq .Parent.Title "PORT"}}ships{{end}}; {{.Home.Title}}:{{range .Home.Children}} {{.Title}}{{end}}` +
			`{{range .Children}}|{{.Title}} in {{.Parent.Title}}{{end}}` +
			`; {{$above := .Parent}}{{$above.Title}}{{(.Parent).Intro}}{{len .Parent.Children}}{{shout .Parent.Title}}{{printf "%s" .Parent.Intro}}{{.Parent.Title | html}}` +
			`{{if not .Parent}}{{.Parent.ID}}{{.Parent.CreatedAt.Format "/"}}{{range .Parent.Ancestors}}{{.Title}}{{end}}{{end}}` +
			`{{define "card"}}{{if .}}<{{end}}{{.Title}}{{.URL}}{{.Intro}}{{if .}}>{{end}}{{end}}{{template "card" .Parent}}`,
	}, &section{}, &longread{})
	port := project.publish(project.home, "port", &section{Intro: "Ships"})
	deep := project.publish(port, "deep", &section{})
	list := &longread{}
	if err := json.Unmarshal(fmt.Appendf(nil, `{"items":[{"type":"shows_section","value":{"section":%d}}]}`, deep.ID), &list.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(port, "list", list)
	check := func(want string) {
		t.Helper()
		if code, body := project.visit("/port/deep"); code != 200 || body != want {
			t.Errorf("a visitor gets %d %q, want %q", code, body, want)
		}
	}
	check("DEEP in PORT /port, DEEP, LIST; Home; ships; Home: PORT; PORTShips2PORTShipsPORT&lt;PORT/portShips>")
	if _, body := project.visit("/port/list"); body != "DEEP in PORT at /port" {
		t.Errorf("in a block a visitor gets %q", body)
	}
	for _, step := range []struct {
		offline *page.BasePage
		want    string
	}{
		{port, "DEEP in  ; ; ; Home:; 0"},
		{project.home, "DEEP in  ; ; ; :; 0"},
	} {
		if err := pagesOf(project).Unpublish(context.Background(), &section{BasePage: *step.offline}); err != nil {
			t.Fatal(err)
		}
		check(step.want)
	}
	if _, body := project.visit("/port/list"); body != "DEEP in " {
		t.Errorf("in a block a visitor gets %q when the page above is not online", body)
	}
}

func TestTemplateFuncs(t *testing.T) {
	project := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"shout": strings.ToUpper}}, map[string]string{
		"section.html": `{{template "base.html" .}}{{define "main"}}{{shout .Intro}}{{end}}`,
		"base.html":    `{{shout "news"}}: {{block "main" .}}{{end}}`,
		"404.html":     `{{shout "gone"}}`,
	}, &section{})
	project.publish(project.home, "port", &section{Intro: "ships"})
	if code, body := project.visit("/port"); code != 200 || body != "NEWS: SHIPS" {
		t.Errorf("a visitor gets %d %q", code, body)
	}
	if code, body := project.visit("/nowhere"); code != 404 || body != "GONE" {
		t.Errorf("a visitor of a missing page gets %d %q", code, body)
	}
}

type leaflet struct {
	page.BasePage `gorm:"embedded"`
	Subtitle      *string `json:"subtitle"`
	Price         *int    `json:"price"`
}

func (leaflet) ContentType() string          { return "news.Leaflet" }
func (leaflet) TemplatePath() string         { return "templates/leaflet.html" }
func (leaflet) AllowedParentTypes() []string { return nil }
func (leaflet) AllowedChildTypes() []string  { return nil }

func TestAnEmptyFieldPrintsNothing(t *testing.T) {
	project := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"same": func(v any) any { return v }}}, map[string]string{
		"leaflet.html": `<p title="{{.Subtitle}}">{{.Subtitle}}|{{.Price}}|{{same .Price}}|{{with $s := .Subtitle}}{{$s}}{{end}}|{{.Subtitle | html}}</p><script>let p = {{.Price}}</script>`,
	}, &leaflet{})
	subtitle, price := "A & B", 0
	project.publish(project.home, "empty", &leaflet{})
	project.publish(project.home, "full", &leaflet{Subtitle: &subtitle, Price: &price})
	for path, want := range map[string]string{
		"/empty": `<p title="">||||</p><script>let p =  null </script>`,
		"/full":  `<p title="A &amp; B">A &amp; B|0|0|A &amp; B|A &amp; B</p><script>let p =  0 </script>`,
	} {
		if code, body := project.visit(path); code != 200 || body != want {
			t.Errorf("%s gives %d\n%s, want\n%s", path, code, body, want)
		}
	}
}

func TestAWrongFunctionStopsTheStart(t *testing.T) {
	defer func() {
		if got := fmt.Sprint(recover()); !strings.Contains(got, "up-per") {
			t.Errorf("the start gives %q", got)
		}
	}()
	newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"up-per": strings.ToUpper}}, nil, &section{})
	t.Error("the app has started")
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

type showsPage struct{ Page page.Ref[longread] }

func (showsPage) Type() string         { return "shows_page" }
func (showsPage) TemplatePath() string { return "templates/blocks/shows_page.html" }

type showsSection struct{ Section page.Ref[section] }

func (showsSection) Type() string         { return "shows_section" }
func (showsSection) TemplatePath() string { return "templates/blocks/shows_section.html" }

type card struct {
	Text  string
	IsBig bool      `json:"big"`
	Stars int       `gotail:"max=5"`
	Day   time.Time `gotail:"date"`
	By    *snippet.Ref[author]
	Photo *media.ImageRef
	More  *page.Ref[page.Any]
	Video *blocks.EmbedBlock
	Shop  *blocks.URLBlock
	Table *blocks.RawHTMLBlock
}

func (card) Type() string         { return "struct.card" }
func (card) TemplatePath() string { return "templates/blocks/struct.card.html" }

type writtenBy struct{ Author snippet.Ref[author] }

func (writtenBy) Type() string         { return "written_by" }
func (writtenBy) TemplatePath() string { return "templates/blocks/written_by.html" }

func TestBlocksWithTemplates(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&author{})
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{blocks.BlockQuoteBlock{}, blocks.CharBlock{}, blocks.ImageChooserBlock{}, writtenBy{}, card{}, blocks.DateBlock{}}

	project := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"shout": strings.ToUpper}}, map[string]string{
		"longread.html":             `{{.Body.HTML}}`,
		"blocks/block_quote.html":   `<q>{{shout .Content}}</q>`,
		"blocks/struct.card.html":   `<i{{if .IsBig}} big{{end}}>{{.Text}} {{if gt .Stars 3}}{{.Stars}} {{end}}{{.Day.Format "2 January"}} {{.By.Get.Name}} {{with .More.Get}}{{.URL}}{{end}}{{.Photo.HTML "width-10"}}{{with .Video}} {{.Player}}{{end}}{{with .Shop}} <a href="{{.}}">{{.}}</a>{{end}}{{.Table}}</i>`,
		"blocks/date.html":          `[{{with .}}{{.}} {{.Format "2 January"}} {{.Time.Year}}{{end}}{{.Format "2006"}}]`,
		"blocks/written_by.html":    `{{.Author.HTML}}`,
		"snippets/authors.html":     `<b>{{.Name}}</b>`,
		"blocks/image_chooser.html": `<figure>{{.HTML}}</figure>`,
	}, &longread{})
	ada := author{Name: "Ada"}
	if err := project.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	story := &longread{}
	if err := json.Unmarshal(fmt.Appendf(nil, `{"items":[
		{"type":"block_quote","value":{"content":"ahoy"}},
		{"type":"char","value":"a & b"},
		{"type":"image_chooser","value":0},
		{"type":"written_by","value":{"author":{"snippet_type":"authors","snippet_id":%d}}},
		{"type":"struct.card","value":{"text":"<Hi>","big":true,"stars":4,"day":"2026-10-30","by":{"snippet_type":"authors","snippet_id":%d},"more":%d}},
		{"type":"struct.card","value":{"text":"Ho","day":"2026-10-31","video":"https://vimeo.com/1","shop":"/shop?a=1&b=2","table":"<table><tr><td onclick=\"x()\">1</td></tr></table>"}},
		{"type":"date","value":"2026-10-30"},
		{"type":"date","value":""}
	]}`, ada.ID, ada.ID, project.home.ID), &story.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "long", story)
	want := `<q>AHOY</q>` + `a &amp; b` + `<b>Ada</b>` + `<i big>&lt;Hi&gt; 4 30 October Ada /</i>` + `<i>Ho 31 October   https://player.vimeo.com/video/1 <a href="/shop?a=1&amp;b=2">/shop?a=1&amp;b=2</a><table><tr><td>1</td></tr></table></i>` +
		`[2026-10-30 30 October 20262026][]`
	if code, body := project.visit("/long"); code != 200 || body != want {
		t.Errorf("a visitor gets %d\n%s, want\n%s", code, body, want)
	}
}

// wave is a block of a project, and doesn't say how it looks. The others do.
type (
	wave struct {
		Height int `json:"height"`
	}
	namedWave   struct{ wave }
	drawnWave   struct{ wave }
	lostWave    struct{ wave }
	shippedWave struct{ drawnWave }
)

func (wave) Type() string                { return "wave" }
func (wave) Meta() streamfield.BlockMeta { return streamfield.BlockMeta{Label: "Wave"} }
func (wave) Validate() error             { return nil }
func (w wave) IsHigh() bool              { return w.Height > 2 }

func (namedWave) Type() string { return "named" }
func (w namedWave) TemplatePath() string {
	if w.IsHigh() {
		return "templates/high.html"
	}
	return "templates/low.html"
}

func (drawnWave) Type() string { return "drawn" }
func (w drawnWave) RenderPublic(context.Context) (template.HTML, error) {
	return template.HTML(fmt.Sprintf("<hr width=%d>", w.Height)), nil
}

func (lostWave) Type() string         { return "lost" }
func (lostWave) TemplatePath() string { return "templates/typo.html" }

// shippedWave is of another package, and the project may put a template there.
func (shippedWave) TemplatePath() string { return "templates/blocks/shipped.html" }
func (shippedWave) Type() string         { return "shipped" }

// A page may draw its blocks itself, such as in another way than the next page does.
func TestAPageDrawsABlockWithoutATemplate(t *testing.T) {
	longreadBlocks = []streamfield.Block{wave{}, namedWave{}}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	project := newProject(t, gotail.Config{}, map[string]string{
		"longread.html": `{{range .Body.Blocks}}{{if eq .Type "wave"}}~{{.Height}}{{end}}{{end}}`,
	}, &longread{})
	story := &longread{}
	story.Body.SetBlocks([]streamfield.Block{&wave{Height: 3}, &namedWave{}})
	project.publish(project.home, "waves", story)
	if code, body := project.visit("/waves"); code != 200 || body != "~3" || strings.Contains(log.String(), "block") {
		t.Errorf("a visitor gets %d %s, want ~3, and the log says:\n%s", code, body, &log)
	}
}

func TestABlockNamesItsTemplate(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{wave{}, namedWave{}, drawnWave{}, lostWave{}, shippedWave{}}
	for _, b := range longreadBlocks {
		streamfield.RegisterBlock(b)
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	project := newProject(t, gotail.Config{}, map[string]string{
		"longread.html":    `{{.Body.HTML}}`,
		"high.html":        `<b>{{.Height}}{{if .IsHigh}}!{{end}}</b>`,
		"low.html":         `<i>{{.Height}}</i>`,
		"blocks/wave.html": `Nobody has named this.`,
	}, &longread{})
	if strings.Contains(log.String(), "block") {
		t.Errorf("a block needs no template, and the start says:\n%s", &log)
	}
	story := &longread{}
	if err := json.Unmarshal([]byte(`{"items":[{"type":"named","value":{"height":4}},{"type":"named","value":{"height":1}},{"type":"drawn","value":{"height":2}},
		{"type":"shipped","value":{"height":3}},{"type":"lost","value":{}},{"type":"wave","value":{}}]}`), &story.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "waves", story)
	log.Reset()
	const want = `<b>4!</b><i>1</i><hr width=2><hr width=3>`
	if code, body := project.visit("/waves"); code != 200 || body != want {
		t.Errorf("a visitor gets %d %s, want %s", code, body, want)
	}
	for _, says := range []string{"block 5 (lost): its template templates/typo.html is not there", "block 6 (wave): it has neither a method TemplatePath nor RenderPublic"} {
		if !strings.Contains(log.String(), says) {
			t.Errorf("the log does not say %s:\n%s", says, &log)
		}
	}
}

type (
	careful struct {
		Text string
		Link *page.Ref[section]
	}
	careless   struct{ careful }
	typo       struct{ Text string }
	everything struct {
		Text    string
		Content streamfield.Schema[everyBlock]
	}
	everyBlock struct{}
)

func (careful) Type() string            { return "struct.careful" }
func (careful) TemplatePath() string    { return "templates/blocks/struct.careful.html" }
func (careless) Type() string           { return "struct.careless" }
func (careless) TemplatePath() string   { return "templates/blocks/struct.careless.html" }
func (typo) Type() string               { return "struct.typo" }
func (typo) TemplatePath() string       { return "templates/blocks/struct.typo.html" }
func (everything) Type() string         { return "struct.all" }
func (everything) TemplatePath() string { return "templates/blocks/struct.all.html" }

func (everyBlock) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{}, blocks.PageChooserBlock{}, blocks.ImageChooserBlock{}}
}

func TestABlockThatFailsLeavesThePageWhole(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{careful{}, careless{}, typo{}, everything{}}
	project := newProject(t, gotail.Config{TemplateFuncs: template.FuncMap{"shout": strings.ToUpper, "join": strings.Join}}, map[string]string{
		"section.html":               `{{.Title}}`,
		"longread.html":              `<main>{{.Body.HTML}}</main>`,
		"blocks/struct.careful.html": `<p>{{.Text}}{{with .Link.Get}} {{.URL}}{{end}}</p>`,
		"blocks/struct.careless.html": `{{$to := .Link.Get}}<p>{{.Text}} <a href="{{$to.URL}}">more</a>{{.Link.Get.Intro}}{{$to.LastPublishedAt.Format "/"}}{{with $to.LastPublishedAt.Year}}!{{end}}</p>` +
			`{{$to.Title}}{{shout $to.Intro}}{{range $to.Ancestors}}{{.Title}}{{end}}{{range $n, $p := $to.Children}}{{$n}}{{end}}` +
			`{{template "to" .Link.Get}}{{if ne .Link.Get.URL ""}}.{{end}}{{define "to"}}<i>{{.Intro}}{{.URL}}</i>{{end}}`,
		"blocks/struct.typo.html": `<p>{{.Txet}}</p>`,
		"blocks/struct.all.html":  `<div>{{.Text}} {{.Content.HTML}}</div>`,
	}, &longread{}, &section{})
	other := &section{Intro: "Far"}
	project.publish(project.home, "other", other)
	story := &longread{}
	if err := json.Unmarshal(fmt.Appendf(nil, `{"items":[
		{"type":"struct.careful","value":{"text":"A","link":%[1]d}},
		{"type":"struct.careless","value":{"text":"B","link":%[1]d}},
		{"type":"struct.typo","value":{"text":"C"}},
		{"type":"struct.all","value":{"text":"D","content":{"items":[{"type":"char","value":"E"},{"type":"page_chooser","value":%[1]d},{"type":"image_chooser","value":99}]}}}
	]}`, other.ID), &story.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "long", story)

	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	want := `<main><p>A /other</p><p>B <a href="/other">more</a>Far/!</p>OTHERFARHome<i>Far/other</i>.<div>D E<a class="page-link" href="/other">OTHER</a></div></main>`
	if code, body := project.visit("/long"); code != 200 || body != want {
		t.Errorf("a visitor gets %d\n%s, want\n%s", code, body, want)
	}
	if !strings.Contains(log.String(), "Txet") {
		t.Errorf("the log does not name the wrong field:\n%s", &log)
	}
	if err := pagesOf(project).Unpublish(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	want = `<main><p>A</p><p>B <a href="">more</a></p><i></i><div>D E</div></main>`
	if code, body := project.visit("/long"); code != 200 || body != want {
		t.Errorf("with a link to a page that went offline a visitor gets %d\n%s, want\n%s", code, body, want)
	}
}

func TestALinkToAPageOutsideOfTheSiteIsLeftOut(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	longreadBlocks = []streamfield.Block{blocks.CharBlock{}, blocks.PageChooserBlock{}}
	project := newProject(t, gotail.Config{}, map[string]string{"longread.html": `{{.Body.HTML}}`}, &longread{}, &section{})
	root, err := pagesOf(project).EnsureAbstractRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	outside := project.publish(root, "outside", &section{})
	story := &longread{}
	if err := json.Unmarshal(fmt.Appendf(nil, `{"items":[{"type":"char","value":"Before"},{"type":"page_chooser","value":%d}]}`, outside.ID), &story.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "long", story)
	if code, body := project.visit("/long"); code != 200 || body != "Before" {
		t.Errorf("a visitor gets %d %s", code, body)
	}
}

type friend struct {
	ID     uint                `gorm:"primarykey"`
	Name   string              `json:"name"`
	Friend snippet.Ref[friend] `json:"friend"`
}

func (friend) TableName() string    { return "friends" }
func (friend) TemplatePath() string { return "templates/snippets/friends.html" }
func (friend) DisplayName() string  { return "Friends" }

type showsFriend struct{ Friend snippet.Ref[friend] }

func (showsFriend) Type() string         { return "shows_friend" }
func (showsFriend) TemplatePath() string { return "templates/blocks/shows_friend.html" }

func TestWhatShowsItselfComesToAnEnd(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&friend{})
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{blocks.CharBlock{}, showsPage{}, showsFriend{}}
	project := newProject(t, gotail.Config{}, map[string]string{
		"longread.html":            `{{.Title}}: {{.Body.HTML}}`,
		"blocks/shows_page.html":   `{{with .Page.Get}}<a href="{{.URL}}">{{.Body.HTML}}</a>{{end}}`,
		"blocks/shows_friend.html": `{{.Friend.HTML}}`,
		"snippets/friends.html":    `{{.Name}}{{.Friend.HTML}}`,
	}, &longread{})
	one, two, three := &longread{}, &longread{}, &longread{}
	for slug, p := range map[string]*longread{"one": one, "two": two, "three": three} {
		project.publish(project.home, slug, p)
	}
	ada := friend{Name: "A"}
	if err := project.DB().Create(&ada).Error; err != nil {
		t.Fatal(err)
	}
	ada.Friend = snippet.Ref[friend](ada.ID)
	if err := project.DB().Save(&ada).Error; err != nil {
		t.Fatal(err)
	}
	for p, body := range map[*longread]string{
		one:   fmt.Sprintf(`{"items":[{"type":"char","value":"1"},{"type":"shows_page","value":{"page":%[1]d}},{"type":"shows_page","value":{"page":%[1]d}},{"type":"shows_page","value":{"page":%[2]d}}]}`, one.ID, two.ID),
		two:   fmt.Sprintf(`{"items":[{"type":"char","value":"2"},{"type":"shows_page","value":{"page":%d}}]}`, one.ID),
		three: fmt.Sprintf(`{"items":[{"type":"shows_friend","value":{"friend":{"snippet_type":"friends","snippet_id":%d}}}]}`, ada.ID),
	} {
		if err := json.Unmarshal([]byte(body), &p.Body); err != nil {
			t.Fatal(err)
		}
		if err := pagesOf(project).Publish(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	want := `ONE: 1<a href="/one"></a><a href="/one"></a><a href="/two">2<a href="/one"></a></a>`
	if code, body := project.visit("/one"); code != 200 || body != want {
		t.Errorf("a visitor gets %d\n%s, want\n%s", code, body, want)
	}
	if !strings.Contains(log.String(), "inside itself") {
		t.Errorf("the log does not say what is missing: %s", &log)
	}
	if code, body := project.visit("/three"); code != 200 || body != "THREE: A" {
		t.Errorf("a visitor gets %d %.200s", code, body)
	}
	if !strings.Contains(log.String(), "without the others in it") {
		t.Errorf("the log does not say that a friend is missing: %s", &log)
	}
}

type term struct {
	ID   uint                             `gorm:"primarykey"`
	Name string                           `json:"name"`
	Body streamfield.Schema[longreadBody] `json:"body"`
	Next *snippet.Ref[term]               `json:"next"`
	Prev *snippet.Ref[term]               `json:"prev"`
}

func (term) TableName() string    { return "terms" }
func (term) TemplatePath() string { return "templates/snippets/terms.html" }
func (term) DisplayName() string  { return "Terms" }

type showsTerm struct{ Term snippet.Ref[term] }

func (showsTerm) Type() string         { return "term" }
func (showsTerm) TemplatePath() string { return "templates/blocks/term.html" }

type linksTerm struct{ Term snippet.Ref[term] }

func (linksTerm) Type() string         { return "link" }
func (linksTerm) TemplatePath() string { return "templates/blocks/link.html" }

// Editors make a glossary where every entry shows those that belong to it, and a series where every part has a next and a previous one.
func TestEntriesThatShowEachOther(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&term{})
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{showsTerm{}, linksTerm{}}
	project := newProject(t, gotail.Config{}, map[string]string{
		"longread.html":       `{{.Body.HTML}}`,
		"snippets/terms.html": `({{.Name}}{{.Body.HTML}}{{.Next.HTML}}{{.Prev.HTML}})`,
		"blocks/term.html":    `{{.Term.HTML}}`,
		"blocks/link.html":    `{{with .Term.Get}}[{{.Name}}{{.Body.HTML}}]{{end}}`,
	}, &longread{})
	show := func(kind string, id uint) streamfield.TypedBlock {
		return streamfield.TypedBlock{Type: kind, Value: json.RawMessage(fmt.Sprintf(`{"term":{"snippet_type":"terms","snippet_id":%d}}`, id))}
	}
	// entries makes n of them, change says what each one shows, and a page that shows the first.
	entries := func(slug string, n int, change func(all []term, i int)) (body, log string) {
		t.Helper()
		all := make([]term, n)
		for i := range all {
			all[i].Name = string(rune('a' + i))
		}
		if err := project.DB().Create(&all).Error; err != nil {
			t.Fatal(err)
		}
		for i := range all {
			change(all, i)
		}
		if err := project.DB().Save(&all).Error; err != nil {
			t.Fatal(err)
		}
		p := &longread{}
		p.Body = testutil.Blocks[longreadBody](show("term", all[0].ID))
		project.publish(project.home, slug, p)
		var said bytes.Buffer
		defer captureDefaultLog(&said)()
		code, body := project.visit("/" + slug)
		if code != 200 {
			t.Fatalf("/%s answers %d", slug, code)
		}
		return body, said.String()
	}
	others := func(kind string) func(all []term, i int) {
		return func(all []term, i int) {
			for j := range all {
				if j != i {
					shown := testutil.Blocks[longreadBody](show(kind, all[j].ID))
					all[i].Body.SetBlocks(append(all[i].Body.Blocks(), shown.Blocks()...))
				}
			}
		}
	}

	if body, log := entries("three", 3, others("term")); body != "(a(b(a)(c(a)(b)))(c(a)(b(a)(c))))" || strings.Count(log, "\n") != 1 || !strings.Contains(log, "terms 1 would be shown inside itself") {
		t.Errorf("three that show each other are\n%s, and the log says\n%s", body, log)
	}
	if body, log := entries("links", 3, others("link")); body != "(a[b[a][c[a][b]]][c[a][b[a][c]]])" || strings.Count(log, "\n") != 1 {
		t.Errorf("with a template of the block they are\n%s, and the log says\n%s", body, log)
	}
	if body, log := entries("chain", 7, func(all []term, i int) {
		if i < len(all)-1 {
			all[i].Body = testutil.Blocks[longreadBody](show("term", all[i+1].ID))
		}
	}); body != "(a(b(c(d(e(f))))))" || !strings.Contains(log, "too deep") {
		t.Errorf("seven in a row are\n%s, and the log says\n%s", body, log)
	}
	if body, log := entries("all", 6, others("term")); strings.Count(body, "(") != 1031 || strings.Count(log, "\n") != 1 {
		t.Errorf("six that show each other are %d, and the log says\n%s", strings.Count(body, "("), log)
	}
	if body, log := entries("series", 7, func(all []term, i int) {
		if i > 0 {
			all[i].Prev = new(snippet.Ref[term](all[i-1].ID))
		}
		if i < len(all)-1 {
			all[i].Next = new(snippet.Ref[term](all[i+1].ID))
		}
	}); body != "(a)" || strings.Count(log, "\n") != 1 || !strings.Contains(log, "without the others in it") || strings.Contains(log, "_gotail") {
		t.Errorf("a series is\n%s, and the log says\n%s", body, log)
	}
	if body, log := entries("part", 6, func(all []term, i int) {
		if i < len(all)-1 {
			all[i].Next = new(snippet.Ref[term](all[i+1].ID))
		}
	}); body != "(a(b(c(d(e(f))))))" || log != "" {
		t.Errorf("one that leads to the next is\n%s, and the log says\n%s", body, log)
	}
}

type facts struct{ Text string }

func (facts) Type() string         { return "facts" }
func (facts) TemplatePath() string { return "templates/blocks/facts.html" }

func TestTheLogNamesThePageThatLacksABlock(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&teaser{})
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{facts{}, showsPage{}, tease{}}
	project := newProject(t, gotail.Config{}, map[string]string{
		"longread.html":          `{{.Body.HTML}}`,
		"blocks/facts.html":      `{{.Text}}`,
		"blocks/shows_page.html": `{{.Page.HTML}}`,
		"blocks/tease.html":      `{{.Teaser.HTML}}`,
		"snippets/teasers.html":  `{{.Body.HTML}}`,
		"section.html":           `{{.Title}}`,
	}, &longread{}, &section{})
	other := project.publish(project.home, "other", &section{})
	draft, broken := &longread{BasePage: page.BasePage{Title: "Draft", Slug: "draft"}}, &longread{}
	if err := pagesOf(project).CreatePage(context.Background(), project.home, draft); err != nil {
		t.Fatal(err)
	}
	teased := &teaser{Body: testutil.Blocks[longreadBody](streamfield.TypedBlock{Type: "gone", Value: []byte("1")})}
	if err := project.DB().Create(teased).Error; err != nil {
		t.Fatal(err)
	}
	// The other page has a type that is not allowed. The draft is nobody's mistake, so the log does not have it.
	items := fmt.Sprintf(`{"items":[{"type":"gone","value":1},{"type":"facts","value":{"text":1}},{"type":"shows_page","value":{"page":%d}},{"type":"shows_page","value":{"page":%d}},{"type":"tease","value":{"teaser":{"snippet_type":"teasers","snippet_id":%d}}}]}`,
		other.GetBasePage().ID, draft.ID, teased.ID)
	if err := json.Unmarshal([]byte(items), &broken.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "broken", broken)
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	project.visit("/broken")
	project.Mux().HandleFunc("GET /own", func(w http.ResponseWriter, r *http.Request) {
		var found longread
		if err := gotail.RequestOf(r).DB().First(&found, broken.ID).Error; err != nil {
			t.Error(err)
		}
		found.Body.HTML()
	})
	project.visit("/own")
	page, entry := fmt.Sprintf("page=%d", broken.ID), fmt.Sprintf("snippet=teasers/%d", teased.ID)
	if n := strings.Count(log.String(), "\n"); n != 6 || strings.Count(log.String(), page) != 4 || strings.Count(log.String(), entry) != 2 {
		t.Errorf("the log does not say for each block where it is: %s", &log)
	}
}

type contact struct {
	page.BasePage `gorm:"embedded"`
	Thanks        string `json:"thanks"`
}

func (contact) ContentType() string          { return "news.Contact" }
func (contact) TemplatePath() string         { return "templates/contact.html" }
func (contact) AllowedParentTypes() []string { return nil }
func (contact) AllowedChildTypes() []string  { return nil }

type contactContext struct {
	contact
	Sent  bool
	Error string
}

func (c contact) GetContext(request *gotail.Request) (any, error) {
	return contactContext{contact: c, Sent: request.HTTP().FormValue("sent") != ""}, nil
}

func (c contact) Post(request *gotail.Request) (any, error) {
	switch request.HTTP().FormValue("message") {
	case "":
		return contactContext{contact: c, Error: "Say something."}, nil
	case "vcard":
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "BEGIN:VCARD") }), nil
	case "lost":
		return nil, page.ErrNotFound
	}
	return gotail.Redirect(c.URL() + "?sent=1"), nil
}

func TestAPageAnswersItsForm(t *testing.T) {
	project := newProject(t, gotail.Config{}, map[string]string{
		"contact.html": `{{.Title}}: {{if .Sent}}{{.Thanks}}{{else}}{{.Error}}<form method="post">{{end}}`,
		"section.html": `{{.Title}}`,
		"search.html":  `{{.}} found`,
	}, &contact{}, &section{})
	project.publish(project.home, "contact", &contact{Thanks: "Thank you!"})
	project.publish(project.home, "news", &section{})
	project.Mux().HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		gotail.Render(w, r, "templates/search.html", 3)
	})
	for _, tc := range []struct {
		method, path, body, from string
		code                     int
		want                     string
	}{
		{"GET", "/contact", "", "", 200, `CONTACT: <form method="post">`},
		{"POST", "/contact", "message=", "same-origin", 200, `CONTACT: Say something.<form method="post">`},
		{"POST", "/contact", "message=Ahoy", "same-origin", 303, ""},
		{"GET", "/contact?sent=1", "", "", 200, `CONTACT: Thank you!`},
		{"POST", "/contact", "message=Ahoy", "cross-site", 403, "This form was sent from another site.\n"},
		{"POST", "/contact", "message=vcard", "same-origin", 200, "BEGIN:VCARD"},
		{"PUT", "/contact", "message=Ahoy", "same-origin", 405, "Method Not Allowed\n"},
		{"POST", "/news", "message=Ahoy", "same-origin", 405, "Method Not Allowed\n"},
		{"HEAD", "/news", "", "", 200, "NEWS"}, // from now on it is kept
		{"DELETE", "/news", "", "same-origin", 405, "Method Not Allowed\n"},
		{"GET", "/search", "", "", 200, "3 found"},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", cmp.Or(tc.from, "none"))
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, r)
		if w.Code != tc.code || w.Body.String() != tc.want {
			t.Errorf("%s %s %q: %d %q, want %d %q", tc.method, tc.path, tc.body, w.Code, w.Body.String(), tc.code, tc.want)
		}
		if allowed := map[string]string{"/contact": "GET, HEAD, POST", "/news": "GET, HEAD"}[tc.path]; tc.code == 405 && w.Header().Get("Allow") != allowed {
			t.Errorf("%s %s: Allow is %q, want %q", tc.method, tc.path, w.Header().Get("Allow"), allowed)
		}
	}
}

func TestARouteWhoseTemplateFails(t *testing.T) {
	defer captureDefaultLog(new(bytes.Buffer))()
	project := newProject(t, gotail.Config{}, map[string]string{"section.html": ``, "shop.html": `{{.Nothing}}`, "500.html": `Sorry`}, &section{})
	project.Mux().HandleFunc("GET /shop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		gotail.Render(w, r, "templates/shop.html", section{})
	})
	w := httptest.NewRecorder()
	project.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/shop", nil))
	if w.Code != 500 || w.Body.String() != "Sorry" || w.Header().Get("Cache-Control") != "" {
		t.Errorf("the answer is %d %q with %v", w.Code, w.Body, w.Header())
	}
}

func TestAFormThatIsTooLarge(t *testing.T) {
	project := newProject(t, gotail.Config{MaxUploadSize: 1 << 20}, map[string]string{"contact.html": `{{.Error}}`}, &contact{})
	project.publish(project.home, "contact", &contact{})
	server := httptest.NewServer(project.Handler())
	defer server.Close()
	for size, want := range map[int]int{4: 303, 10 << 20: 413} {
		conn, err := net.Dial("tcp", server.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		// Like a browser: in small pieces, and all of it before the answer is read.
		fmt.Fprintf(conn, "POST /contact HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: %d\r\n\r\nmessage=", 8+size)
		if _, err := io.Copy(conn, struct{ io.Reader }{strings.NewReader(strings.Repeat("a", size))}); err != nil {
			t.Errorf("a form of %d bytes cannot be sent: %v", size, err)
		} else if answer, err := http.ReadResponse(bufio.NewReader(conn), nil); err != nil || answer.StatusCode != want {
			t.Errorf("a form of %d bytes gets %v (%v), want %d", size, answer, err, want)
		}
	}
}

// A proxy that passes on its own host, and a browser that sends no more than the origin.
func TestAFormBehindAProxy(t *testing.T) {
	project := newProject(t, gotail.Config{BaseURL: "http://www.example.com"}, map[string]string{"contact.html": `{{.Error}}`}, &contact{})
	project.publish(project.home, "contact", &contact{})
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	for origin, want := range map[string]int{"http://www.example.com": 303, "http://elsewhere.example": 403, "null": 403, "": 303} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080/contact", strings.NewReader("message=Ahoy"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("a form from %q gets %d %q, want %d", origin, w.Code, w.Body, want)
		}
	}
	if !strings.Contains(log.String(), "http://elsewhere.example") {
		t.Errorf("the log does not say why a form was refused: %s", &log)
	}
}

func TestARouteKnowsWhoIsSignedIn(t *testing.T) {
	project := newProject(t, gotail.Config{}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	if _, err := newSuperuser(project, "ada@test.dev", "pw-ada-123", "Ada", "Marsh"); err != nil {
		t.Fatal(err)
	}
	project.Mux().HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
		user, err := auth.UserOf(r)
		if err != nil {
			t.Error(err)
		}
		if user == nil {
			fmt.Fprint(w, "nobody")
			return
		}
		fmt.Fprint(w, user.Base().FirstName, " ", rbac.PermPageEdit.Allows(user.Base()))
	})
	cookie := signIn(t, project.App, "ada@test.dev", "pw-ada-123")
	for value, want := range map[string]string{"": "nobody", "made-up": "nobody", cookie: "Ada true"} {
		r := httptest.NewRequest("GET", "/hello", nil)
		if value != "" {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: value})
		}
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, r)
		if w.Body.String() != want {
			t.Errorf("with the cookie %q: %q, want %q", value, w.Body.String(), want)
		}
	}
}

type quoted struct{ From *page.Ref[longread] }

func (quoted) Type() string         { return "quoted" }
func (quoted) TemplatePath() string { return "templates/blocks/quoted.html" }

func TestTwoPagesWhoseBlocksShowEachOther(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	longreadBlocks = []streamfield.Block{blocks.CharBlock{}, quoted{}}
	project := newProject(t, gotail.Config{}, map[string]string{
		"longread.html":      `{{.Title}}:{{.Body.HTML}}`,
		"blocks/quoted.html": `({{with .From.Get}}{{.Title}} {{.Body.HTML}}{{end}})`,
	}, &longread{})
	pages := [2]*longread{{}, {}}
	for i, p := range pages {
		project.publish(project.home, fmt.Sprint("page-", i), p)
	}
	for i, p := range pages {
		if err := errors.Join(p.Body.Append(blocks.CharBlock{Value: fmt.Sprint("text ", i)}), p.Body.Append(quoted{From: new(page.Ref[longread](pages[1-i].ID))}), project.DB().Save(p).Error); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	if code, body := project.visit("/page-0"); code != http.StatusOK || body != "PAGE-0:text 0(PAGE-1 text 1(PAGE-0 ))" || !strings.Contains(log.String(), "would be shown inside itself") {
		t.Errorf("a visitor gets %d with %d bytes: %.300s\nand the log says %.600s", code, len(body), body, &log)
	}
}
