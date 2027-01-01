package tests

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

// ticked has several of what a clipping has one of.
type ticked struct {
	page.BasePage
	Topics []column `json:"topics"`
	Stars  []stars
	Inside
}

type Inside struct{ Moods []mood }

// picked has to have some of them.
type picked struct {
	page.BasePage
	Topics []column `json:"topics" gotail:"min=1,max=2"`
	Pair   []stars  `json:"pair" gotail:"min=2"`
}

func (picked) ContentType() string  { return "tests.Picked" }
func (picked) TemplatePath() string { return "templates/ticked.html" }

type mood string

func (mood) Choices() []mood { return []mood{"calm", "Sea & sun", `"loud"`} }

func (ticked) ContentType() string  { return "tests.Ticked" }
func (ticked) TemplatePath() string { return "templates/ticked.html" }

func newTicked(t *testing.T, more ...page.PageInterface) *previewed {
	t.Helper()
	p := newProject(t, gotail.Config{}, map[string]string{"ticked.html": `{{range .Topics}}{{.}} {{end}}{{len .Stars}}{{range .Stars}} {{.}}{{end}}{{range .Moods}} {{.}}{{end}}`}, append(more, &ticked{})...)
	if _, err := p.CreateSuperuser("ada@test.dev", "a-long-password", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	return &previewed{p, signIn(t, p.App, "ada@test.dev", "a-long-password")}
}

func TestAListOfChoicesNeedsNoTag(t *testing.T) {
	p := newTicked(t)
	defer hooks.Reset()
	db := p.DB()
	must := func(r *gorm.DB) {
		t.Helper()
		if r.Error != nil {
			t.Fatal(r.Error)
		}
	}
	l := &ticked{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}, Topics: []column{sport, news}, Stars: []stars{2, 0}, Inside: Inside{Moods: []mood{"Sea & sun", `"loud"`}}}
	must(db.Create(l))
	must(db.Create(&ticked{BasePage: page.BasePage{Title: "Two", PublishedAt: new(time.Now())}}))
	read := func(when, want string) {
		t.Helper()
		var all []ticked
		must(db.Order("id").Find(&all, "title <> ?", "Home"))
		got := ""
		for _, l := range all {
			got += fmt.Sprintf("%s %q %d %q; ", l.Title, l.Topics, l.Stars, l.Moods)
		}
		if got != want {
			t.Errorf("%s they are %s\nwant %s", when, got, want)
		}
	}
	read("at first", `One ["Sport" "News"] [2 0] ["Sea & sun" "\"loud\""]; Two [] [] []; `)
	if code, body := p.visit("/one"); code != http.StatusOK || body != `Sport News 2 2 of 2 0 of 2 Sea &amp; sun &#34;loud&#34;` {
		t.Errorf("a visitor gets %d %s", code, body)
	}
	for text, want := range map[string]int64{`%"News"%`: 1, `%"Sea & sun"%`: 1, `%"Weather"%`: 0} {
		var n int64
		must(db.Model(&ticked{}).Where("topics LIKE ? OR moods LIKE ?", text, text).Count(&n))
		if n != want {
			t.Errorf("%d with %s, want %d", n, text, want)
		}
	}
	must(db.Model(l).Update("topics", []column{news}))
	read("after Update", `One ["News"] [2 0] ["Sea & sun" "\"loud\""]; Two [] [] []; `)
	must(db.Model(l).Updates(map[string]any{"topics": []column{sport, "Weather"}, "stars": nil}))
	read("after Updates with a map", `One ["Sport" "Weather"] [] ["Sea & sun" "\"loud\""]; Two [] [] []; `)
	must(db.Model(l).Updates(ticked{Stars: []stars{1}}))
	read("after Updates with a struct", `One ["Sport" "Weather"] [1] ["Sea & sun" "\"loud\""]; Two [] [] []; `)
	must(db.Model(&ticked{}).Where("title = ?", "Two").Update("moods", []mood{"calm"}))
	read("after Update for many", `One ["Sport" "Weather"] [1] ["Sea & sun" "\"loud\""]; Two [] [] ["calm"]; `)
	l = &ticked{}
	must(db.First(l, "title = ?", "One"))
	l.Topics = append(l.Topics, news)
	l.Moods = nil
	must(db.Save(l))
	read("after Save", `One ["Sport" "Weather" "News"] [1] []; Two [] [] ["calm"]; `)

	// A state that visitors do not see, and the one before it.
	l.Topics = []column{news}
	must(db.Scopes(page.Revision()).Save(l))
	read("with a draft", `One ["Sport" "Weather" "News"] [1] []; Two [] [] ["calm"]; `)
	var draft ticked
	must(db.Scopes(page.Revision()).First(&draft, l.ID))
	if fmt.Sprint(draft.Topics, draft.Stars) != "[News] [1 of 2]" {
		t.Errorf("the draft has %v %v", draft.Topics, draft.Stars)
	}
}

// shelved has its lists in the columns that its tags name, as with any other field.
type shelved struct {
	page.BasePage
	Themes []column `gorm:"column:topics;not null"`
	Marks  []stars  `gorm:"type:jsonb"`
	Left   Shelf    `gorm:"embedded;embeddedPrefix:left_"`
	Right  Shelf    `gorm:"embedded;embeddedPrefix:right_"`
	Asked  []column `gorm:"-"`
}

type Shelf struct{ Pictures []media.ImageRef }

func (shelved) ContentType() string  { return "tests.Shelved" }
func (shelved) TemplatePath() string { return "" }

func TestAListHasTheColumnOfItsTags(t *testing.T) {
	p := newTicked(t, &shelved{})
	defer hooks.Reset()
	db := p.DB()
	one := &shelved{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}, Themes: []column{news}, Marks: []stars{2, 1},
		Left: Shelf{[]media.ImageRef{3}}, Right: Shelf{[]media.ImageRef{4, 5}}, Asked: []column{sport}}
	if err := db.Create(one).Error; err != nil {
		t.Fatal(err)
	}
	one.Right.Pictures = append(one.Right.Pictures, 6)
	if err := db.Scopes(page.Revision()).Save(one).Error; err != nil {
		t.Fatal(err)
	}
	for want, scope := range map[string]func(*gorm.DB) *gorm.DB{
		"[News] [2 of 2 1 of 2] [3] [4 5] []":   func(db *gorm.DB) *gorm.DB { return db },
		"[News] [2 of 2 1 of 2] [3] [4 5 6] []": page.Revision(),
	} {
		var again shelved
		err := db.Scopes(scope).First(&again, `topics LIKE '%"News"%' AND left_pictures LIKE '%"3"%' AND right_pictures NOT LIKE '%"3"%'`).Error
		if got := fmt.Sprint(again.Themes, again.Marks, again.Left.Pictures, again.Right.Pictures, again.Asked); err != nil || got != want {
			t.Errorf("it is %s, %v, want %s", got, err, want)
		}
	}
	if db.Migrator().HasColumn(page.ExtrasTableName("tests.Shelved"), "asked") {
		t.Error("a list that is not to be stored has a column")
	}
}

// keeper is a snippet, which GoTail is no part of. GORM has a tag for that.
type keeper struct {
	ID    uint
	Name  string
	Days  []stars  `gorm:"json"`
	Areas []column `gorm:"serializer:json"`
	Rank  *stars
	Moods []mood `gorm:"json"`
}

func (keeper) TableName() string    { return "keepers" }
func (keeper) DisplayName() string  { return "Keepers" }
func (keeper) ListFields() []string { return []string{"Name", "Days", "Areas"} }

func (keeper) SearchFields() []string { return []string{"Name", "Days", "Areas", "Rank", "Moods"} }

func TestAListOfChoicesInTheAdmin(t *testing.T) {
	snippet.RegisterSnippet(&keeper{})
	t.Cleanup(snippet.ResetSnippets)
	p := newTicked(t)
	defer hooks.Reset()
	db := p.DB()
	one := &ticked{BasePage: page.BasePage{Title: "One", PublishedAt: new(time.Now())}, Topics: []column{sport, "Crime"}, Stars: []stars{2}}
	if err := db.Create(one).Error; err != nil {
		t.Fatal(err)
	}
	var form struct {
		Fields []struct {
			Name, Kind, Value string
			Required          bool
			Options           []struct{ Value, Label string }
		}
	}
	path := fmt.Sprint("pages/", one.ID)
	p.reads(path, &form)
	got, vals := map[string]string{}, map[string]string{}
	for _, f := range form.Fields {
		got[f.Name], vals[f.Name] = fmt.Sprint(f.Kind, " ", f.Value, " ", f.Required, " ", f.Options), f.Value
	}
	for name, want := range map[string]string{
		"topics": `multi_choice ["Sport","Crime"] false [{News News} {Sport Sport} {Weather Weather}]`,
		"Stars":  `multi_choice ["2"] false [{0 0 of 2} {1 1 of 2} {2 2 of 2}]`,
		"Moods":  `multi_choice [] false [{calm calm} {Sea & sun Sea & sun} {"loud" "loud"}]`,
	} {
		if got[name] != want {
			t.Errorf("the form has %s as %s, want %s", name, got[name], want)
		}
	}
	for name, wrong := range map[string]string{"topics": `["News","Fashion"]`, "Stars": `["3"]`, "Moods": `calm`} {
		if w := p.ask("PUT", "/admin/api/"+path, map[string]string{"title": "One", "slug": "one", name: wrong}); w.Code != http.StatusBadRequest {
			t.Errorf("%s as %s is accepted: %d %s", name, wrong, w.Code, w.Body)
		}
	}

	// A choice that is gone from the code can stay, also when the page goes online again.
	vals["topics"], vals["Stars"], vals["Moods"] = `["News","Crime"]`, `["0","1"]`, `["Sea & sun"]`
	p.saves(one.ID, vals)
	if w := p.ask("POST", "/admin/api/"+path+"/publish", nil); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	var now ticked
	if err := db.First(&now, one.ID).Error; err != nil || fmt.Sprint(now.Topics, now.Stars, now.Moods) != "[News Crime] [0 of 2 1 of 2] [Sea & sun]" {
		t.Errorf("the page has %v %v %v, %v", now.Topics, now.Stars, now.Moods, err)
	}
	vals["topics"] = `["News","Sport"]`
	p.saves(one.ID, vals)
	if w := p.ask("GET", "/admin/api/"+path+"/revisions/diff?from=published&to=current", nil); !strings.Contains(w.Body.String(), `"old":"News, Crime","new":"News, Sport"`) {
		t.Errorf("the comparison is %d %s", w.Code, w.Body)
	}

	if w := p.ask("POST", "/admin/api/snippets/keepers", map[string]string{"Name": "Ada", "Days": `["1","2"]`, "Areas": `["News"]`}); w.Code != http.StatusCreated && w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	var ada keeper
	if err := db.First(&ada).Error; err != nil || fmt.Sprint(ada.Days, ada.Areas) != "[1 of 2 2 of 2] [News]" {
		t.Errorf("the snippet has %v %v, %v", ada.Days, ada.Areas, err)
	}
	if w := p.ask("GET", "/admin/api/snippets/keepers?q=News", nil); !strings.Contains(w.Body.String(), `["Ada","1 of 2, 2 of 2","News"]`) {
		t.Errorf("the list of snippets is %d %s", w.Code, w.Body)
	}
	if err := db.Create(&keeper{Name: "Eva", Days: []stars{0}, Rank: new(stars(1)), Moods: []mood{"Sea & sun"}}).Error; err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{"news": "Ada", "2 OF 2": "Ada", "0 of 2": "Eva", "1 of 2": "Ada Eva", "3 of 2": "", "sea & sun": "Eva"} { // as the list has them
		var list struct{ Rows []struct{ Cells []string } }
		p.reads("snippets/keepers?q="+url.QueryEscape(text), &list)
		var names []string
		for _, row := range list.Rows {
			names = append(names, row.Cells[0])
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("looking for %q finds %q, want %q", text, got, want)
		}
	}
}

type (
	untagged  struct{ Areas []column }
	misplaced struct {
		Areas []column
		page.BasePage
	}
	oddlyTagged struct {
		page.BasePage
		Areas []column `gotail:"choices"`
	}
	unnamed struct {
		page.BasePage
		Areas []area
	}
	misnamed struct {
		page.BasePage
		Areas []zone
	}
	starred struct {
		page.BasePage
		Areas *[]column
	}
	noted struct {
		page.BasePage
		Areas inLines
		Notes []string `gorm:"serializer:json"`
		Raw   []byte
		Words []string
	}

	area string // without choices
	zone string // and with some of another type
)

func (zone) Choices() []string { return []string{"North"} }

// inLines is a list that a project stores in a way of its own.
type inLines []string

func (l inLines) Value() (driver.Value, error) { return strings.Join(l, "\n"), nil }
func (l *inLines) Scan(value any) error        { *l = strings.Split(fmt.Sprint(value), "\n"); return nil }

func (untagged) TableName() string       { return "untagged" }
func (untagged) DisplayName() string     { return "Untagged" }
func (misplaced) ContentType() string    { return "tests.Misplaced" }
func (misplaced) TemplatePath() string   { return "" }
func (oddlyTagged) ContentType() string  { return "tests.OddlyTagged" }
func (oddlyTagged) TemplatePath() string { return "" }
func (unnamed) ContentType() string      { return "tests.Unnamed" }
func (unnamed) TemplatePath() string     { return "" }
func (misnamed) ContentType() string     { return "tests.Misnamed" }
func (misnamed) TemplatePath() string    { return "" }
func (starred) ContentType() string      { return "tests.Starred" }
func (starred) TemplatePath() string     { return "" }
func (noted) ContentType() string        { return "tests.Noted" }
func (noted) TemplatePath() string       { return "" }

func TestHowManyChoicesThereHaveToBe(t *testing.T) {
	p := newTicked(t, &picked{})
	defer hooks.Reset()
	one := &picked{BasePage: page.BasePage{Title: "Some"}}
	if err := p.DB().Create(one).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprint("/admin/api/pages/", one.ID)
	for _, tc := range []struct{ topics, pair, draft, online string }{
		{`[]`, `[]`, "", "Topics and Pair are required."},
		{`["News"]`, `["1"]`, "", "Pair needs at least 2."},
		{`["News","Sport","Weather"]`, `["1","2"]`, "Topics cannot have more than 2.", ""},
		{`["News","Sport"]`, `["1","2"]`, "", ""},
	} {
		w := p.ask("PUT", path, map[string]string{"title": "Some", "slug": "some", "topics": tc.topics, "pair": tc.pair})
		if tc.draft != "" {
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.draft) {
				t.Errorf("a draft with %s and %s: %d %s", tc.topics, tc.pair, w.Code, w.Body)
			}
			continue
		}
		if w.Code != http.StatusOK {
			t.Errorf("a draft with %s and %s: %d %s", tc.topics, tc.pair, w.Code, w.Body)
		}
		if w = p.ask("POST", path+"/publish", nil); (w.Code == http.StatusOK) != (tc.online == "") || !strings.Contains(w.Body.String(), tc.online) {
			t.Errorf("publishing %s and %s: %d %s, want %s", tc.topics, tc.pair, w.Code, w.Body, tc.online)
		}
	}
	if w := p.ask("GET", path, nil); !strings.Contains(w.Body.String(), `"name":"topics"`) || strings.Count(w.Body.String(), `"min":`) != 2 || strings.Count(w.Body.String(), `"max":2`) != 1 {
		t.Errorf("the form does not say how many: %s", w.Body)
	}
}

func TestAListOfChoicesThatCannotBeStored(t *testing.T) {
	t.Cleanup(func() { snippet.ResetSnippets(); page.ResetPageTypes() })
	for want, register := range map[string]func(){
		`tests.untagged: the field Areas needs the tag gorm:"json"`:                                                                      func() { snippet.RegisterSnippet(&untagged{}) },
		`tests.misplaced: put page.BasePage above the field Areas`:                                                                       func() { page.RegisterPageType(&misplaced{}) },
		`tests.oddlyTagged: the field Areas has the tag gotail:"choices"`:                                                                func() { page.RegisterPageType(&oddlyTagged{}) },
		`tests.unnamed: GORM has no column for the field Areas, a []tests.area: give tests.area a method Choices() []area for an editor`: func() { page.RegisterPageType(&unnamed{}) },
		`tests.misnamed: the type of Areas has to have the method Choices() []zone`:                                                      func() { page.RegisterPageType(&misnamed{}) },
		`tests.starred: the field Areas has to be a []tests.column: without a pointer, it may stay empty as well`:                        func() { page.RegisterPageType(&starred{}) },
		`tests.noted: GORM has no column for the field Words, a []string: store it with the tag gorm:"serializer:json"`:                  func() { page.RegisterPageType(&noted{}) },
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

// inWords is a list of choices that a project stores in a way of its own, and wordsOf does it as a serializer.
type inWords []column

func (l inWords) Value() (driver.Value, error) {
	words := make([]string, len(l))
	for i, one := range l {
		words[i] = string(one)
	}
	return strings.Join(words, " "), nil
}

func (l *inWords) Scan(value any) error {
	*l = nil
	for word := range strings.FieldsSeq(fmt.Sprintf("%s", value)) {
		*l = append(*l, column(word))
	}
	return nil
}

type wordsOf struct{}

func (wordsOf) Value(_ context.Context, _ *schema.Field, _ reflect.Value, list any) (any, error) {
	return inWords(list.([]column)).Value()
}

func (wordsOf) Scan(ctx context.Context, f *schema.Field, row reflect.Value, value any) error {
	var words inWords
	err := words.Scan(value)
	f.ReflectValueOf(ctx, row).Set(reflect.ValueOf([]column(words)))
	return err
}

type (
	worded struct {
		page.BasePage
		Areas  inWords
		Others []column `gorm:"serializer:words"`
	}
	wordedSnippet struct {
		ID     uint
		Areas  inWords  `gorm:"type:text"`
		Others []column `gorm:"serializer:words"`
	}
)

func (worded) ContentType() string         { return "tests.Worded" }
func (worded) TemplatePath() string        { return "" }
func (wordedSnippet) TableName() string    { return "worded" }
func (wordedSnippet) DisplayName() string  { return "Worded" }
func (wordedSnippet) ListFields() []string { return []string{"Areas"} }

func TestAListThatAProjectStoresItself(t *testing.T) {
	schema.RegisterSerializer("words", wordsOf{})
	defer snippet.ResetSnippets()
	defer hooks.Reset()
	t.Chdir(t.TempDir())
	ctx, db := context.Background(), testutil.NewTestDB(t)
	first, _ := versionOf(t, db, &worded{}, &wordedSnippet{})
	one, two := &worded{Areas: inWords{news, sport}, Others: []column{sport}}, &wordedSnippet{Areas: inWords{news}, Others: []column{news, sport}}
	first.publish(first.home, "one", one)
	if err := db.Create(two).Error; err != nil {
		t.Fatal(err)
	}
	one.Areas = inWords{sport}
	if err := pagesOf(first).SavePage(ctx, one); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		now, _ := versionOf(t, db, &worded{}, &wordedSnippet{})
		var online worded
		var entry wordedSnippet
		draft, err := pagesOf(now).GetDraft(ctx, one.ID)
		if err := errors.Join(err, db.First(&online, one.ID).Error, db.First(&entry, `areas = 'News' AND others = 'News Sport'`).Error); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(online.Areas, online.Others, draft.(*worded).Areas, draft.(*worded).Others, entry.Areas, entry.Others); got != "[News Sport] [Sport] [Sport] [Sport] [News] [News Sport]" {
			t.Errorf("the lists are %s", got)
		}
	}
}
