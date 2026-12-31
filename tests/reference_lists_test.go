package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
)

// exhibition has several of what others have one of.
type exhibition struct {
	page.BasePage
	Pictures []media.ImageRef         `json:"pictures" gotail:"max=3"`
	Papers   []media.DocumentRef      `json:"papers" gotail:"formats=pdf"`
	Painters []snippet.Ref[painter]   `json:"painters" gotail:"min=1"`
	Related  []page.Ref[linked]       `json:"related"`
	Labels   []snippet.Ref[label]     `json:"labels" gotail:"tagby=Title"`
	Body     streamfield.Schema[rows] `json:"body"`
}

func (exhibition) ContentType() string  { return "tests.Exhibition" }
func (exhibition) TemplatePath() string { return "templates/exhibition.html" }

type rows struct{}

func (rows) Blocks() []streamfield.Block { return []streamfield.Block{row{}} }

// row is a block with the same lists.
type row struct {
	Pictures []media.ImageRef `gotail:"min=2,max=3"`
	Painters []snippet.Ref[painter]
	Labels   []snippet.Ref[label] `gotail:"tagby=Title"`
	Next     []page.Ref[page.Any]
}

func (row) Type() string         { return "row" }
func (row) TemplatePath() string { return "templates/row.html" }

type painter struct {
	ID     uint
	Name   string               `json:"name"`
	Labels []snippet.Ref[label] `json:"labels" gorm:"json" gotail:"tagby=Title"`
}

func (painter) TableName() string    { return "painters" }
func (painter) DisplayName() string  { return "Painters" }
func (painter) ListFields() []string { return []string{"Name", "Labels"} }

type label struct {
	ID    uint
	Title string `json:"title" gorm:"uniqueIndex"`
}

func (label) TableName() string    { return "labels" }
func (label) DisplayName() string  { return "Labels" }
func (label) ListFields() []string { return []string{"Title"} }

func newExhibitions(t *testing.T) *previewed {
	t.Helper()
	snippet.RegisterSnippet(&painter{})
	snippet.RegisterSnippet(&label{})
	t.Cleanup(snippet.ResetSnippets)
	p := newProject(t, gotail.Config{}, map[string]string{
		"exhibition.html": `{{range .Pictures}}{{.Get.Base.Title}},{{end}}{{range .Painters}}{{.Get.Name}},{{end}}{{range .Related}}{{with .Get}}{{.Title}},{{end}}{{end}}{{range .Labels}}{{.Get.Title}},{{end}}|{{.Body.HTML}}`,
		"row.html":        `{{range .Pictures}}{{.Get.Base.Title}},{{end}}{{range .Painters}}{{.Get.Name}},{{end}}{{range .Next}}{{.HTML}},{{end}}{{range .Labels}}{{.Get.Title}},{{end}}`,
	}, &exhibition{}, &clipping{}, &section{})
	if _, err := p.CreateSuperuser("ada@test.dev", "a-long-password", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	db := p.DB()
	for _, title := range []string{"Crane", "Ferry", "Nets", "Fish"} {
		add(t, db, &media.Image{Title: title, File: strings.ToLower(title) + ".png"})
	}
	add(t, db, &media.Document{Title: "Plan", File: "plan.pdf"})
	for _, title := range []string{"harbour", "Ferries", "night ferry"} {
		add(t, db, &label{Title: title})
	}
	add(t, db, &painter{Name: "Ada", Labels: []snippet.Ref[label]{2, 1}})
	add(t, db, &painter{Name: "Tomas"})
	return &previewed{p, signIn(t, p.App, "ada@test.dev", "a-long-password")}
}

func add(t *testing.T, db *gorm.DB, row any) {
	t.Helper()
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
}

func TestListsOfWhatIsChosen(t *testing.T) {
	p := newExhibitions(t)
	defer hooks.Reset()
	db := p.DB()
	first := &clipping{BasePage: page.BasePage{Title: "First", PublishedAt: new(time.Now())}, Column: news}
	add(t, db, first)
	draft := &clipping{BasePage: page.BasePage{Title: "Draft"}, Column: news}
	add(t, db, draft)
	body := fmt.Sprintf(`{"items":[{"type":"row","value":{"pictures":[4,1],"painters":[2],"labels":[1],"next":[%d]}}]}`, first.ID)
	one := &exhibition{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())},
		Pictures: []media.ImageRef{3, 1}, Papers: []media.DocumentRef{1}, Painters: []snippet.Ref[painter]{2, 1},
		Related: []page.Ref[linked]{page.Ref[linked](first.ID), page.Ref[linked](draft.ID)}, Labels: []snippet.Ref[label]{3}}
	if err := json.Unmarshal([]byte(body), &one.Body); err != nil {
		t.Fatal(err)
	}
	add(t, db, one)
	shows := func(when, want string) {
		t.Helper()
		if code, body := p.visit("/one"); code != http.StatusOK || body != want {
			t.Errorf("%s it shows %d %s\nwant %s", when, code, body, want)
		}
	}
	shows("at first", `Nets,Crane,Tomas,Ada,First,night ferry,|Fish,Crane,Tomas,<a class="page-link" href="/first">First</a>,harbour,`)

	// Everything that an exhibition shows is asked for once, however many there are of it.
	asked := map[string]int{}
	if err := db.Callback().Query().After("*").Register("count", func(db *gorm.DB) { asked[db.Statement.Table]++ }); err != nil {
		t.Fatal(err)
	}
	var again exhibition
	if err := db.First(&again, one.ID).Error; err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // answers are known for a second
	clear(asked)
	p.visit("/one")
	if asked["gotail_images"] != 2 || asked["painters"] != 1 || asked["labels"] != 2 { // the fields of a page, and then its blocks
		t.Errorf("to show it takes these questions: %v", asked)
	}

	// Columns that a query can look into.
	for where, want := range map[string]int64{`pictures LIKE '%"3"%'`: 1, `pictures LIKE '%"2"%'`: 0, `painters LIKE '%"1"%'`: 1} {
		var n int64
		if err := db.Model(&exhibition{}).Where(where).Count(&n).Error; err != nil || n != want {
			t.Errorf("%d with %s, %v, want %d", n, where, err, want)
		}
	}

	// The form.
	var form struct {
		Fields []struct {
			Name, Kind, Value, Of string
			Required              bool
			TagBy                 string   `json:"tag_by"`
			Table                 string   `json:"snippet_table"`
			Types                 []string `json:"page_types"`
			LiveOnly              bool     `json:"live_only"`
			Formats               []string
			Min, Max              *float64
			Blocks                []streamfield.BlockView `json:"allowed_blocks"`
		}
	}
	path := fmt.Sprint("pages/", one.ID)
	p.reads(path, &form)
	got, vals := map[string]string{}, map[string]string{}
	for _, f := range form.Fields {
		got[f.Name], vals[f.Name] = fmt.Sprint(f.Kind, " of ", f.Of, " ", f.Value, " ", f.Required, " ", f.TagBy, f.Table, f.Types, f.LiveOnly, f.Formats, f.Min != nil, f.Max != nil), f.Value
		for _, b := range f.Blocks {
			for _, in := range b.Fields {
				got["row."+in.Name] = fmt.Sprint(in.Block.Kind, " of ", in.Block.Of, " ", in.Required, " ", in.Block.TagBy, in.Block.SnippetTypes, in.Block.PageTypes, in.Block.ImageTypes, in.Block.Min != nil, in.Block.Max != nil)
			}
		}
	}
	for name, want := range map[string]string{
		"pictures":     `list of image ["3","1"] false [] false [png jpeg gif webp] false true`,
		"papers":       `list of document ["1"] false [] false [pdf] false false`,
		"painters":     `list of snippet ["2","1"] true painters[] false [] true false`,
		"related":      fmt.Sprintf(`list of page ["%d","%d"] false [tests.Clipping news.Section] true [] false false`, first.ID, draft.ID),
		"labels":       `list of snippet ["3"] false titlelabels[] false [] false false`,
		"row.pictures": `list of image_chooser true [] [] [png jpeg gif webp] true true`,
		"row.painters": `list of snippet_chooser false [painters] [] [] false false`,
		"row.labels":   `list of snippet_chooser false title[labels] [] [] false false`,
		"row.next":     `list of page_chooser false [] [] [] false false`,
	} {
		if got[name] != want {
			t.Errorf("the form has %s as\n%s, want\n%s", name, got[name], want)
		}
	}
	for name, wrong := range map[string]string{"pictures": `["1","2","3","4"]`, "papers": `["plan"]`, "painters": `7`, "labels": `["-1"]`,
		"body": `{"items":[{"type":"row","value":{"pictures":["x"]}}]}`} {
		if w := p.ask("PUT", "/admin/api/"+path, map[string]string{"title": "One", "slug": "one", name: wrong}); w.Code != http.StatusBadRequest {
			t.Errorf("%s as %s is accepted: %d %s", name, wrong, w.Code, w.Body)
		}
	}
	vals["pictures"], vals["painters"], vals["labels"] = `["2","3","1"]`, `[]`, `["1","2"]`
	vals["body"] = `{"items":[{"type":"row","value":{"pictures":[4],"painters":[],"labels":[],"next":[]}}]}`
	p.saves(one.ID, vals)
	if w := p.ask("POST", "/admin/api/"+path+"/publish", nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Painters is required") && !strings.Contains(w.Body.String(), "at least 2") {
		t.Errorf("without painters and with one picture in a row: %d %s", w.Code, w.Body)
	}
	vals["painters"] = `["1"]`
	vals["body"] = `{"items":[{"type":"row","value":{"pictures":[4,2],"painters":[],"labels":[],"next":[]}}]}`
	p.saves(one.ID, vals)
	if w := p.ask("GET", "/admin/api/"+path+"/revisions/diff?from=published&to=current", nil); !strings.Contains(w.Body.String(), `"old":"Nets (#3), Crane (#1)","new":"Ferry (#2), Nets (#3), Crane (#1)"`) || !strings.Contains(w.Body.String(), `Tomas (#2), Ada (#1)`) {
		t.Errorf("the comparison is %d %s", w.Code, w.Body)
	}
	if w := p.ask("POST", "/admin/api/"+path+"/publish", nil); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	shows("when it is saved", `Ferry,Nets,Crane,Ada,First,harbour,Ferries,|Fish,Ferry,`)
	var old exhibition
	if err := db.Scopes(page.Revision(1)).First(&old, one.ID).Error; err != nil && !strings.Contains(err.Error(), "no revision") {
		t.Error(err)
	}
}

// The line for a template in the reference shows nothing of a tag that somebody has deleted, not even its #.
func TestADeletedTagIsNotOnThePage(t *testing.T) {
	_, tagby, _ := strings.Cut(read(t, docs+"reference/fields-and-tags.md"), "\n### tagby\n")
	line := regexp.MustCompile("In a template: `([^`]+)`").FindStringSubmatch(tagby)
	if line == nil {
		t.Fatal("the reference has no line for a template")
	}
	p := newExhibitions(t)
	defer hooks.Reset()
	template := strings.NewReplacer(".Tags", ".Labels").Replace(line[1])
	if err := os.WriteFile("templates/exhibition.html", []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	add(t, p.DB(), &exhibition{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}, Labels: []snippet.Ref[label]{1, 2, 3}})
	if code, body := p.visit("/one"); code != http.StatusOK || body != "#harbour #Ferries #night ferry " {
		t.Errorf("it shows %d %s", code, body)
	}
	if w := p.ask("DELETE", "/admin/api/snippets/labels/2", nil); w.Code >= 300 {
		t.Fatal(w.Code, w.Body)
	}
	if code, body := p.visit("/one"); code != http.StatusOK || body != "#harbour #night ferry " {
		t.Errorf("without a tag it shows %d %s", code, body)
	}
}

func TestWhatIsInAListIsInUse(t *testing.T) {
	p := newExhibitions(t)
	defer hooks.Reset()
	db := p.DB()
	first := &clipping{BasePage: page.BasePage{Title: "First", PublishedAt: new(time.Now())}, Column: news}
	add(t, db, first)
	one := &exhibition{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}, Pictures: []media.ImageRef{3, 1}, Painters: []snippet.Ref[painter]{1}, Related: []page.Ref[linked]{page.Ref[linked](first.ID)}}
	add(t, db, one)
	two := &exhibition{BasePage: page.BasePage{Title: "Two", PublishedAt: new(time.Now())}, Painters: []snippet.Ref[painter]{2}}
	if err := json.Unmarshal([]byte(`{"items":[{"type":"row","value":{"pictures":[4,3],"painters":[1],"labels":[3]}}]}`), &two.Body); err != nil {
		t.Fatal(err)
	}
	add(t, db, two)
	three := &exhibition{BasePage: page.BasePage{Title: "Three", PublishedAt: new(time.Now())}, Painters: []snippet.Ref[painter]{2}}
	add(t, db, three)
	three.Pictures = []media.ImageRef{2}
	if err := db.Scopes(page.Revision()).Save(three).Error; err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"media/3/uses":                          "One Two",
		"media/1/uses":                          "One",
		"media/2/uses":                          "Three",
		"media/4/uses":                          "Two",
		"documents/1/uses":                      "",
		"snippets/painters/1/uses":              "One Two",
		"snippets/painters/2/uses":              "Three Two",
		"snippets/labels/3/uses":                "Two",
		"snippets/labels/1/uses":                "Ada", // a painter
		fmt.Sprint("pages/uses?ids=", first.ID): "One",
	} {
		var uses struct{ Uses []struct{ Title string } }
		p.reads(path, &uses)
		var titles []string
		for _, u := range uses.Uses {
			titles = append(titles, u.Title)
		}
		if got := strings.Join(slices.Sorted(slices.Values(titles)), " "); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

// A list in a snippet is stored by GORM, which knows it by its tag. This is how the reference says to change it, and to look into it.
func TestAListThatGORMStores(t *testing.T) {
	p := newExhibitions(t)
	defer hooks.Reset()
	db, want := p.DB(), []snippet.Ref[label]{3, 2}
	for how, change := range map[string]func(ada *painter) error{
		"Save":                  func(ada *painter) error { ada.Labels = want; return db.Save(ada).Error },
		"Updates with a struct": func(ada *painter) error { return db.Model(ada).Updates(painter{Labels: want}).Error },
	} {
		ada := &painter{Name: how}
		add(t, db, ada)
		if err := change(ada); err != nil {
			t.Errorf("%s: %v", how, err)
		}
		var stored painter
		if err := db.First(&stored, ada.ID).Error; err != nil || !slices.Equal(stored.Labels, want) {
			t.Errorf("after %s it has %v, %v", how, stored.Labels, err)
		}
	}
	add(t, db, &painter{Name: "Yann", Labels: []snippet.Ref[label]{13}})
	for id, want := range map[int]int{3: 2, 2: 3, 13: 1} { // Ada has 2 and 1
		var found []painter
		if err := db.Where("',' || trim(labels, '[]') || ',' LIKE ?", fmt.Sprintf("%%,%d,%%", id)).Find(&found).Error; err != nil || len(found) != want {
			t.Errorf("%d painters have the label %d, %v, want %d", len(found), id, err, want)
		}
	}
}

func TestTheAdminAsksForSeveralAtOnce(t *testing.T) {
	p := newExhibitions(t)
	defer hooks.Reset()
	for path, want := range map[string]string{
		"media?ids=3,1,77":                         "Nets Crane",
		"documents?ids=1,5":                        "Plan",
		"pages?flat=true&ids=1,2,3":                "Home",
		"snippets/painters?ids=2,1":                "Ada|Ferries, harbour Tomas|",
		"snippets/painters?q=harb":                 "Ada|Ferries, harbour",
		"snippets/painters?q=night":                "",
		"snippets/labels?by=title&q=fer":           "Ferries night ferry",
		"snippets/labels?by=title&q=FERRY":         "night ferry",
		"snippets/labels?by=title&q=*":             "",
		"snippets/labels?by=title&ids=3,1":         "harbour night ferry",
		"snippets/labels?by=title&q=r&per_page=2":  "Ferries harbour",
		"snippets/labels?by=nothing&per_page=1":    "harbour",
		"snippets/labels?by=Title&q=harbour&page=": "harbour",
	} {
		var list struct {
			Images, Documents []struct{ Title string }
			Rows              []struct {
				Title string
				Cells []string
			}
		}
		p.reads(path, &list)
		var got []string
		for _, r := range append(list.Images, list.Documents...) {
			got = append(got, r.Title)
		}
		for _, r := range list.Rows {
			got = append(got, r.Title+strings.Join(r.Cells, "|"))
		}
		if got := strings.Join(got, " "); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	for title, want := range map[string]string{"winter": `"id":4`, "harbour": "already"} {
		if w := p.ask("POST", "/admin/api/snippets/labels", map[string]string{"title": title}); !strings.Contains(w.Body.String(), want) {
			t.Errorf("a new label %q: %d %s, want %s", title, w.Code, w.Body, want)
		}
	}
	p.ask("POST", "/admin/api/snippets/labels", map[string]string{"title": "Harbour wall"})
	if w := p.ask("GET", "/admin/api/snippets/labels?by=title&q=HARBOUR&page=1&per_page=1", nil); !strings.Contains(w.Body.String(), `["harbour"]`) {
		t.Errorf("a label that is there already is not the first one: %s", w.Body)
	}
}

type (
	noList struct {
		page.BasePage
		By snippet.Ref[label] `gotail:"tagby=Title"`
	}
	noField struct {
		page.BasePage
		By []snippet.Ref[label] `gotail:"tagby=Name"`
	}
	noText struct {
		page.BasePage
		By []snippet.Ref[painter] `gotail:"tagby=Labels"`
	}
	several struct {
		page.BasePage
		By []snippet.Ref[label] `gotail:"tagby=Title|ID"`
	}
	picture struct {
		page.BasePage
		By []media.ImageRef `gotail:"tagby=Title"`
	}
	noPage struct {
		page.BasePage
		To []page.Ref[label]
	}
	bare struct{ By []snippet.Ref[label] }
)

func (noList) ContentType() string   { return "tests.NoList" }
func (noList) TemplatePath() string  { return "" }
func (noField) ContentType() string  { return "tests.NoField" }
func (noField) TemplatePath() string { return "" }
func (noText) ContentType() string   { return "tests.NoText" }
func (noText) TemplatePath() string  { return "" }
func (several) ContentType() string  { return "tests.Several" }
func (several) TemplatePath() string { return "" }
func (picture) ContentType() string  { return "tests.Picture" }
func (picture) TemplatePath() string { return "" }
func (noPage) ContentType() string   { return "tests.NoPage" }
func (noPage) TemplatePath() string  { return "" }
func (bare) TableName() string       { return "bare" }
func (bare) DisplayName() string     { return "Bare" }

func TestATagByThatCannotWork(t *testing.T) {
	t.Cleanup(func() { snippet.ResetSnippets(); page.ResetPageTypes() })
	for want, register := range map[string]func(){
		`tests.noList: the field By has the tag gotail:"tagby=Title", which is for a list of snippets, such as []snippet.Ref[Tag]`: func() { page.RegisterPageType(&noList{}) },
		`tests.noField: the field By has the tag gotail:"tagby=Name", but tests.label has no text field "Name"`:                    func() { page.RegisterPageType(&noField{}) },
		`tests.noText: the field By has the tag gotail:"tagby=Labels", but tests.painter has no text field "Labels"`:               func() { page.RegisterPageType(&noText{}) },
		`tagby= takes the name of one field of tests.label`:                                                                        func() { page.RegisterPageType(&several{}) },
		`tests.picture: the field By has the tag gotail:"tagby=Title", which is for a list of snippets`:                            func() { page.RegisterPageType(&picture{}) },
		`tests.noPage: the field To cannot be a page.Ref[tests.label]`:                                                             func() { page.RegisterPageType(&noPage{}) },
		`tests.bare: the field By needs the tag gorm:"json"`:                                                                       func() { snippet.RegisterSnippet(&bare{}) },
	} {
		func() {
			defer func() {
				if said := fmt.Sprint(recover()); !strings.Contains(said, want) {
					t.Errorf("registering it says %q, want %q", said, want)
				}
			}()
			register()
		}()
	}
}
