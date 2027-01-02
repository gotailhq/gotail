package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
)

// lobby shows entries and another page in every way that a template has.
type lobby struct {
	page.BasePage `gorm:"embedded"`
	Teaser        snippet.Ref[teaser]              `json:"teaser"`
	More          []snippet.Ref[teaser]            `json:"more" gorm:"serializer:json"`
	Next          *page.Ref[lobby]                 `json:"next"`
	Body          streamfield.Schema[longreadBody] `json:"body"`
}

func (lobby) ContentType() string  { return "news.Lobby" }
func (lobby) TemplatePath() string { return "templates/lobby.html" }

// credit has a reference in it, and HTML of its own.
type credit struct {
	snippet.Ref[teaser]
	Role string
}

func (c credit) HTML() template.HTML { return template.HTML(c.Role) }

func (l lobby) Credit() credit { return credit{l.Teaser, "Editor"} }

type holdsTeaser struct{ One snippet.Ref[teaser] }

func (holdsTeaser) Type() string         { return "holds_teaser" }
func (holdsTeaser) TemplatePath() string { return "templates/blocks/holds_teaser.html" }

// asker says what it knows of the request.
type asker struct{ Word string }

func (asker) Type() string         { return "asker" }
func (asker) TemplatePath() string { return "templates/blocks/asker.html" }
func (asker) GetContext(request *gotail.Request) (any, error) {
	name := "stranger"
	if user := request.User(); user != nil {
		name = user.Base().FirstName
	}
	return fmt.Sprint(request.Site().Hostname, request.HTTP().URL.Path, " ", name), nil
}

func TestWhatAReferenceShowsKnowsTheVisitor(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&teaser{})
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	longreadBlocks = []streamfield.Block{asker{}, holdsTeaser{}}
	project := newProject(t, gotail.Config{}, map[string]string{
		"lobby.html": `{{.Teaser.HTML}}, {{.Teaser.Get.Body.HTML}}, {{range .More}}{{.HTML}}{{end}}, {{with $x := .Teaser}}{{$.Teaser.HTML}}{{$x.HTML}}{{end}}, ` +
			`{{template "part.html" .}}, {{template "one.html" .Teaser}}, {{with .Next.Get}}{{.Body.HTML}}{{end}}, {{.Body.HTML}} {{.Credit.HTML}}`,
		"part.html":                `{{(.Teaser).HTML}}`,
		"one.html":                 `{{if true}}{{.HTML}}{{end}}`,
		"snippets/teasers.html":    `{{.Body.HTML}}`,
		"blocks/asker.html":        `[{{.}}]`,
		"blocks/holds_teaser.html": `{{.One.HTML}}{{.One.Get.Body.HTML}}`,
	}, &lobby{})
	if _, err := newSuperuser(project, "ada@test.dev", "pw-ada-123", "Ada", "Marsh"); err != nil {
		t.Fatal(err)
	}
	shown, hall, attic := &teaser{}, &lobby{}, &lobby{}
	for _, body := range []*streamfield.Schema[longreadBody]{&shown.Body, &hall.Body} {
		if err := json.Unmarshal([]byte(`{"items":[{"type":"asker","value":{}}]}`), body); err != nil {
			t.Fatal(err)
		}
	}
	if err := project.DB().Create(shown).Error; err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "hall", hall)
	hall.Next = new(page.Ref[lobby](hall.ID)) // its list of the best pages has this one as well
	if err := pagesOf(project).Publish(context.Background(), hall); err != nil {
		t.Fatal(err)
	}
	one := snippet.Ref[teaser](shown.ID)
	attic.Teaser, attic.More, attic.Next = one, []snippet.Ref[teaser]{one}, new(page.Ref[lobby](hall.ID))
	if err := json.Unmarshal(fmt.Appendf(nil, `{"items":[{"type":"holds_teaser","value":{"one":%d}}]}`, shown.ID), &attic.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "attic", attic)
	sea := &lobby{Teaser: one}
	project.publish(project.home, "sea", sea)
	if err := project.DB().Create(&page.Site{Hostname: "sea.example", RootPageID: sea.ID}).Error; err != nil {
		t.Fatal(err)
	}
	project.Mux().HandleFunc("GET /own", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", r.FormValue("cache"))
		gotail.Render(w, r, "templates/one.html", one)
	})
	cookie := signIn(t, project.App, "ada@test.dev", "pw-ada-123")
	for asked, want := range map[string]string{"public": "private, no-cache", "no-store": "no-store"} {
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/own?cache="+asked, nil))
		if got := w.Header().Get("Cache-Control"); got != want {
			t.Errorf("a route that says %s is sent with %s, want %s", asked, got, want)
		}
	}
	for _, who := range []string{"stranger", "Ada", "stranger"} {
		for path, times := range map[string]int{"localhost/attic": 10, "localhost/hall": 2, "localhost/own": 1, "sea.example/": 6} {
			r := httptest.NewRequest("GET", "http://"+path, nil)
			if who == "Ada" {
				r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
			}
			w := httptest.NewRecorder()
			project.Handler().ServeHTTP(w, r)
			want := fmt.Sprintf("[%s %s]", path, who)
			if got := w.Body.String(); w.Code != 200 || strings.Count(got, want) != times || strings.Count(got, "[") != times || path == "localhost/attic" && !strings.HasSuffix(got, " Editor") {
				t.Errorf("%s gets %d %s, want %s %d times", who, w.Code, got, want, times)
			}
			if w.Header().Get("Cache-Control") != "private, no-cache" || w.Header().Get("Vary") != "Cookie" { // nobody else may get it
				t.Errorf("%s for %s is sent with %v", path, who, w.Header())
			}
		}
	}
}
