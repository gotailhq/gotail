package tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
)

type column string

const (
	news  column = "News"
	sport column = "Sport"
)

func (column) Choices() []column { return []column{news, sport, "Weather"} }

type stars int

func (stars) Choices() []stars { return []stars{0, 1, 2} }
func (s stars) String() string { return fmt.Sprintf("%d of 2", int(s)) }

// linked are the pages that a clipping may point to.
type linked struct{}

func (linked) Pages() []page.PageInterface { return []page.PageInterface{&clipping{}, &section{}} }

type clipping struct {
	page.BasePage
	Column  column               `json:"column"`
	Second  *column              `json:"second"`
	Stars   stars                `json:"stars"`
	Related *page.Ref[clipping]  `json:"related"`
	Teaser  *page.Ref[linked]    `json:"teaser"`
	Next    *page.Ref[page.Any]  `json:"next"`
	Critic  *snippet.Ref[critic] `json:"critic"`
}

func (clipping) ContentType() string  { return "tests.Clipping" }
func (clipping) TemplatePath() string { return "templates/clipping.html" }

type critic struct {
	ID     uint
	Name   string              `json:"name"`
	Writes *column             `json:"writes"`
	Best   *page.Ref[clipping] `json:"best"`
}

func (critic) TableName() string    { return "critics" }
func (critic) DisplayName() string  { return "Critics" }
func (critic) ListFields() []string { return []string{"Name", "Writes", "Best"} }

func newClippings(t *testing.T) *previewed {
	t.Helper()
	snippet.RegisterSnippet(&critic{})
	t.Cleanup(snippet.ResetSnippets)
	p := newProject(t, gotail.Config{}, map[string]string{
		"clipping.html": `{{.Column}}{{if eq .Column "Sport"}}!{{end}} {{.Second}} {{.Stars}} [{{.Related.HTML}}] [{{with .Teaser.Get}}{{.Title}} {{.URL}}{{end}}] [{{with .Next.Get}}{{.Title}}{{end}}]`,
		"section.html":  `{{.Intro}}`,
	}, &clipping{}, &section{})
	if _, err := p.CreateSuperuser("ada@test.dev", "a-long-password", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	return &previewed{p, signIn(t, p.App, "ada@test.dev", "a-long-password")}
}

func (p *previewed) reads(path string, into any) {
	p.t.Helper()
	w := p.ask("GET", "/admin/api/"+path, nil)
	if err := json.Unmarshal(w.Body.Bytes(), into); err != nil || w.Code != http.StatusOK {
		p.t.Fatal(path, w.Code, w.Body)
	}
}

func TestChoicesAndLinksToPages(t *testing.T) {
	p := newClippings(t)
	defer hooks.Reset()
	db := p.DB()
	must := func(r *gorm.DB) {
		t.Helper()
		if r.Error != nil {
			t.Fatal(r.Error)
		}
	}
	now := func() *time.Time { return new(time.Now()) }
	old := &clipping{BasePage: page.BasePage{Title: "Old", PublishedAt: now()}, Column: news}
	must(db.Create(old))
	place := &section{BasePage: page.BasePage{Title: "Boats & more", PublishedAt: now()}}
	must(db.Create(place))
	c := &clipping{BasePage: page.BasePage{Title: "New", PublishedAt: now()}, Column: sport, Second: new(news), Stars: 1,
		Related: new(page.Ref[clipping](old.ID)), Teaser: new(page.Ref[linked](place.ID)), Next: new(page.Ref[page.Any](p.home.ID))}
	must(db.Create(c))
	shows := func(when, want string) {
		t.Helper()
		if code, body := p.visit("/new"); code != http.StatusOK || body != want {
			t.Errorf("%s it shows %d %s\nwant %s", when, code, body, want)
		}
	}
	shows("at first", `Sport! News 1 of 2 [<a class="page-link" href="/old">Old</a>] [Boats &amp; more /boats-more] [Home]`)
	place.PublishedAt = nil
	must(db.Save(place))
	must(db.Delete(old))
	shows("when they are gone", `Sport! News 1 of 2 [] [] [Home]`)
	must(db.Model(c).Updates(map[string]any{"related": place.ID, "second": nil})) // which no editor could choose
	place.PublishedAt = now()
	must(db.Save(place))
	shows("with a page of another type", `Sport!  1 of 2 [] [Boats &amp; more /boats-more] [Home]`)

	// The form.
	var form struct {
		Fields []struct {
			Name, Kind, Value string
			Required          bool
			Options           []struct {
				Value, Label string
				Selected     bool
			}
			PageTypes []string `json:"page_types"`
			LiveOnly  bool     `json:"live_only"`
		}
	}
	path := fmt.Sprint("pages/", c.ID)
	p.reads(path, &form)
	got := map[string]string{}
	vals := map[string]string{}
	for _, f := range form.Fields {
		got[f.Name] = fmt.Sprint(f.Kind, " ", f.Value, " ", f.Required, " ", f.Options, " ", f.PageTypes, " ", f.LiveOnly)
		vals[f.Name] = f.Value
	}
	for name, want := range map[string]string{
		"column":  "select Sport true [{News News false} {Sport Sport true} {Weather Weather false}] [] false",
		"second":  "select  false [{ None true} {News News false} {Sport Sport false} {Weather Weather false}] [] false",
		"stars":   "select 1 true [{0 0 of 2 false} {1 1 of 2 true} {2 2 of 2 false}] [] false",
		"related": fmt.Sprintf("page %d false [] [tests.Clipping] true", place.ID),
		"teaser":  fmt.Sprintf("page %d false [] [tests.Clipping news.Section] true", place.ID),
		"next":    fmt.Sprintf("page %d false [] [] true", p.home.ID),
	} {
		if got[name] != want {
			t.Errorf("the form has %s as %s, want %s", name, got[name], want)
		}
	}
	vals["column"], vals["second"], vals["stars"], vals["related"], vals["teaser"] = "Weather", "Sport", "0", "0", ""
	p.saves(c.ID, vals)
	var draft clipping
	must(db.Scopes(page.Revision()).First(&draft, c.ID))
	if draft.Column != "Weather" || draft.Second == nil || *draft.Second != sport || draft.Stars != 0 || draft.Related != nil || draft.Teaser != nil || draft.Next == nil {
		t.Errorf("the editor has saved %+v", draft)
	}
	for name, wrong := range map[string]string{"column": "Crime", "second": "crime", "stars": "3"} {
		sent := map[string]string{"title": "New", "slug": "new", name: wrong}
		if w := p.ask("PUT", "/admin/api/"+path, sent); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "cannot be “"+wrong+"”") {
			t.Errorf("%s as %s: %d %s", name, wrong, w.Code, w.Body)
		}
	}
	var versions []versioning.Revision
	must(db.Where("object_id = ?", c.ID).Order("id DESC").Limit(1).Find(&versions))
	var again clipping
	must(db.Scopes(page.Revision(versions[0].ID)).First(&again, c.ID))
	if again.Column != "Weather" || again.Stars != 0 || again.Related != nil || again.Next == nil || *again.Next != *draft.Next {
		t.Errorf("the revision is %+v", again)
	}

	// A choice that is gone from the code stays, until somebody chooses another one.
	must(db.Model(c).Update("column", "Crime"))
	form.Fields = nil
	p.reads(path, &form)
	for _, f := range form.Fields {
		vals[f.Name] = f.Value
		if f.Name == "column" && fmt.Sprint(f.Value, f.Options) != "Crime[{News News false} {Sport Sport false} {Weather Weather false} {Crime Crime true}]" {
			t.Errorf("a choice that is gone: %+v", f)
		}
	}
	vals["title"] = "Newer"
	p.saves(c.ID, vals)
	if w := p.ask("POST", "/admin/api/"+path+"/publish", vals); w.Code != http.StatusOK {
		t.Errorf("publishing it: %d %s", w.Code, w.Body)
	}
	must(db.First(&again, c.ID))
	if again.Column != "Crime" || again.Title != "Newer" {
		t.Errorf("it is %+v", again)
	}
}

// grade has no 0, which is what a new page has in its column.
type grade int

func (grade) Choices() []grade { return []grade{1, 2, 3} }

type graded struct {
	page.BasePage
	Grade grade   `json:"grade"`
	Must  *grade  `json:"must" gorm:"not null"`
	Mood  *column `json:"mood" gorm:"not null"`
	Seats int     `json:"seats" gotail:"min=1"`
	Price *int    `json:"price"`
}

func (graded) ContentType() string  { return "tests.Graded" }
func (graded) TemplatePath() string { return "templates/ticked.html" }

func TestAMenuInWhichNothingIsChosenYet(t *testing.T) {
	p := newTicked(t, &graded{})
	defer hooks.Reset()
	one := &graded{BasePage: page.BasePage{Title: "One"}, Price: new(0)}
	if err := errors.Join(p.DB().Create(one).Error, p.DB().Scopes(page.Revision()).Save(one).Error); err != nil {
		t.Fatal(err)
	}
	var form struct {
		Fields []struct {
			Name, Value string
			Options     []struct {
				Value    string
				Selected bool
			}
		}
	}
	path := fmt.Sprint("pages/", one.ID)
	p.reads(path, &form)
	got := map[string]string{}
	for _, f := range form.Fields {
		got[f.Name] = fmt.Sprint(f.Value, f.Options)
	}
	const numbers, words = "[{1 false} {2 false} {3 false}]", "[{News false} {Sport false} {Weather false}]"
	if got["grade"] != numbers || got["must"] != numbers || got["mood"] != words {
		t.Errorf("the menus have %s, %s and %s", got["grade"], got["must"], got["mood"])
	}
	if got["seats"] != "[]" || got["price"] != "0[]" {
		t.Errorf("the numbers are %s and %s", got["seats"], got["price"])
	}
	if w := p.ask("GET", "/admin/api/"+path+"/revisions/diff?from=1&to=current", nil); !strings.Contains(w.Body.String(), `"changes":[]`) {
		t.Errorf("since code has saved it, this has changed: %s", w.Body)
	}
	if w := p.ask("POST", "/admin/api/"+path+"/publish", nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Grade, Must, Mood and Seats are required.") {
		t.Errorf("publishing it answers %d %s", w.Code, w.Body)
	}
	p.saves(one.ID, map[string]string{"grade": "3", "must": "1", "mood": "News", "seats": "4"})
	if w := p.ask("POST", "/admin/api/"+path+"/publish", nil); w.Code != http.StatusOK {
		t.Errorf("publishing it answers %d %s", w.Code, w.Body)
	}
}

func TestALinkToAPageIsKnownEverywhere(t *testing.T) {
	p := newClippings(t)
	db := p.DB()
	must := func(r *gorm.DB) {
		t.Helper()
		if r.Error != nil {
			t.Fatal(r.Error)
		}
	}
	first := &clipping{BasePage: page.BasePage{Title: "First", PublishedAt: new(time.Now())}, Column: news}
	must(db.Create(first))
	var list []*clipping
	for i := range 12 {
		c := &clipping{BasePage: page.BasePage{Title: fmt.Sprint("Clipping ", i), PublishedAt: new(time.Now())}, Column: news}
		c.Related = new(page.Ref[clipping](first.ID + uint(i%3)))
		list = append(list, c)
	}
	must(db.Create(&list))
	ada := &critic{Name: "Ada", Writes: new(sport), Best: new(page.Ref[clipping](first.ID))}
	must(db.Create(ada))

	var uses struct {
		Uses []struct{ Title string }
	}
	p.reads(fmt.Sprint("pages/uses?ids=", first.ID), &uses)
	if len(uses.Uses) != 5 { // four clippings and Ada
		t.Errorf("it is used by %+v", uses)
	}
	w := p.ask("GET", "/admin/api/snippets/critics", nil)
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, "Ada") || !strings.Contains(body, "Sport") || !strings.Contains(body, "First") {
		t.Errorf("the list of critics: %d %s", w.Code, body)
	}

	// What a list refers to is read at once.
	asked := 0
	if err := db.Callback().Query().After("*").Register("count", func(*gorm.DB) { asked++ }); err != nil {
		t.Fatal(err)
	}
	var all []clipping
	must(db.Where("related IS NOT NULL").Find(&all))
	for _, c := range all {
		if got, err := c.Related.Get(); err != nil || got == nil || got.(*clipping).Column != news {
			t.Fatal(got, err)
		}
	}
	if len(all) != 12 || asked > 5 {
		t.Errorf("%d clippings and their links take %d questions", len(all), asked)
	}
}
