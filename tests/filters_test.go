package tests

import (
	"database/sql/driver"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

type stage int

func (stage) Choices() []stage { return []stage{1, 2, 3} }
func (s stage) String() string { return []string{"", "Open", "Sent", "Paid"}[s] }

type parcel struct {
	ID        uint
	Number    string                `json:"number"`
	Stage     stage                 `json:"stage" label:"How far it is"`
	Extra     *mood                 `json:"extra"`
	Moods     []mood                `json:"moods" gorm:"json"`
	Receiver  *snippet.Ref[*buyer]  `json:"receiver"`
	Others    []snippet.Ref[*buyer] `json:"others" gorm:"json"`
	About     page.Ref[chronicle]   `json:"about"`
	IsGift    bool                  `json:"is_gift"`
	IsHeavy   *bool                 `json:"is_heavy"`
	Due       time.Time             `json:"due" gotail:"date"`
	Page      bool                  `json:"page"`
	CreatedAt time.Time
	DeletedAt gorm.DeletedAt `json:"-"`
}

func (parcel) TableName() string    { return "parcels" }
func (parcel) DisplayName() string  { return "Parcels" }
func (parcel) ListFields() []string { return []string{"Number"} }
func (parcel) Filters() []snippet.Filter {
	return []snippet.Filter{
		{Field: "Stage"}, {Field: "extra"}, {Field: "Moods"}, {Field: "Receiver", Name: "Customer"}, {Field: "Others"}, {Field: "About"}, {Field: "IsGift"}, {Field: "IsHeavy"},
		{Field: "Due"}, {Field: "CreatedAt", Name: "Ordered"}, {Field: "Page"},
		{Name: "First or last", Where: func(db *gorm.DB) *gorm.DB { return db.Where("number = ?", "P1").Or("number = ?", "P4") }},
		{Name: "To Ada", Where: func(db *gorm.DB) *gorm.DB {
			return db.Joins("JOIN buyers ON buyers.id = parcels.receiver").Where("buyers.first = ?", "Ada")
		}},
		{Name: "Прострочені", Where: func(db *gorm.DB) *gorm.DB { return db.Scopes(search.For("p2")) }},
	}
}

func TestFiltersAboveAList(t *testing.T) {
	t.Chdir(t.TempDir())
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&buyer{})
	snippet.RegisterSnippet(&parcel{})
	p := startProject(t, gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey}, map[string]string{"gallery.html": `{{.Title}}`}, &chronicle{})
	db := p.DB()
	ada, bo := snippet.Ref[*buyer](testutil.Stored(t, db, buyer{First: "Ada"}).ID), snippet.Ref[*buyer](testutil.Stored(t, db, buyer{First: "Bo"}).ID)
	about := testutil.Stored(t, db, chronicle{BasePage: page.BasePage{Title: "The ferry"}})
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	day := time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)
	testutil.Stored(t, db, parcel{Number: "P1", Stage: 1, Extra: new(mood("calm")), Moods: []mood{"calm", "Sea & sun"}, Receiver: &ada, IsGift: true, Due: day, CreatedAt: today})
	testutil.Stored(t, db, parcel{Number: "P2", Stage: 2, Moods: []mood{`"loud"`}, Receiver: &bo, Others: []snippet.Ref[*buyer]{ada, bo}, IsHeavy: new(true), Due: day.AddDate(0, 0, 1), CreatedAt: today.AddDate(0, 0, -6)})
	testutil.Stored(t, db, parcel{Number: "P3", Stage: 3, About: page.Ref[chronicle](about.ID), IsHeavy: new(false), Page: true, CreatedAt: today.Add(-time.Second).AddDate(0, 0, -6)})
	testutil.Stored(t, db, parcel{Number: "P4", Stage: 1, Receiver: &ada, CreatedAt: today.AddDate(0, 0, 1).Add(-time.Second)})
	if _, err := newSuperuser(p, "admin@test.dev", "pw-admin", "Ed", "Itor"); err != nil {
		t.Fatal(err)
	}
	env := &testEnv{app: p.App, cookie: signIn(t, p.App, "admin@test.dev", "pw-admin")}

	var views []string
	for _, view := range env.must(t, "GET", "snippets/parcels", "")["filters"].([]any) {
		v := view.(map[string]any)
		views = append(views, strings.TrimSpace(fmt.Sprint(v["name"], " ", v["label"], " ", v["kind"])))
	}
	if got, want := strings.Join(views, "\n"), strings.Join([]string{
		"stage How far it is select", "extra Extra select", "moods Moods multi_choice", "receiver Customer snippet", "others Others snippet", "about About page", "isgift Is Gift checkbox",
		"isheavy Is Heavy checkbox", "due Due datetime", "createdat Ordered datetime", "page-is Page checkbox", "first-or-last First or last own", "to-ada To Ada own", "prostrocheni Прострочені own",
	}, "\n"); got != want {
		t.Errorf("the filters are\n%s\nwant\n%s", got, want)
	}

	date := func(d time.Time) string { return d.Format(time.DateOnly) }
	for query, want := range map[string]string{
		"": "P1 P2 P3 P4", "stage=1": "P1 P4", "stage=1&stage=3": "P1 P3 P4", "stage=": "P1 P2 P3 P4",
		"extra=calm": "P1", "moods=calm": "P1", "moods=Sea+%26+sun": "P1", "moods=%22loud%22": "P2", "moods=calm&moods=%22loud%22": "P1 P2",
		fmt.Sprint("receiver=", ada): "P1 P4", fmt.Sprint("others=", ada): "P2", fmt.Sprintf("others=%d1", ada): "", fmt.Sprint("about=", about.ID): "P3",
		"isgift=yes": "P1", "isgift=no": "P2 P3 P4", "isheavy=yes": "P2", "isheavy=no": "P1 P3 P4", "page-is=yes": "P3",
		"due=2027-01-31..2027-01-31": "P1", "due=2027-02-01..": "P2", "due=..2027-01-30": "P3 P4", "due=2027-01-01..2027-02-28": "P1 P2",
		"createdat=today": "P1 P4", "createdat=7-days": "P1 P2 P4", "createdat=30-days": "P1 P2 P3 P4",
		"createdat=" + date(today) + ".." + date(today): "P1 P4", "createdat=.." + date(today.AddDate(0, 0, -7)): "P3",
		"first-or-last=1": "P1 P4", "first-or-last=1&isgift=yes": "P1", "to-ada=1&stage=1": "P1 P4", "prostrocheni=1": "P2",
		"stage=1&q=p4": "P4", "stage=2&q=p4": "", "somebody=else": "P1 P2 P3 P4",
	} {
		out := env.must(t, "GET", "snippets/parcels?"+query, "")
		rows, _ := out["rows"].([]any)
		found := []string{}
		for _, row := range rows {
			found = append(found, fmt.Sprint(row.(map[string]any)["cells"].([]any)[0]))
		}
		if got := strings.Join(found, " "); got != want || out["total"] != float64(len(found)) {
			t.Errorf("%q finds %q, want %q, and %v in all", query, got, want, out["total"])
		}
	}
	for _, query := range []string{"stage=open", "due=tomorrow", "due=..", "createdat=2027-13-01..", "receiver=ada"} {
		if w, out := env.do(t, "GET", "/admin/api/snippets/parcels?"+query, ""); w.Code != 400 {
			t.Errorf("%s: %d %v", query, w.Code, out)
		}
	}
	if err := db.Delete(&parcel{}, 1).Error; err != nil {
		t.Fatal(err)
	}
	if out := env.must(t, "GET", "snippets/parcels?first-or-last=1", ""); out["total"] != 1.0 {
		t.Errorf("a filter finds what is in the trash bin: %v", out)
	}
}

type talkTopic string

func (talkTopic) Choices() []talkTopic {
	return []talkTopic{"Kyiv", "Kyiv, region", "5%", "50%", "on_hold", "on-hold", "Sea", "Sea & sun"}
}

// plainTopics are stored by the project itself, such as Kyiv,Sea.
type plainTopics []talkTopic

func (all plainTopics) Value() (driver.Value, error) {
	var texts []string
	for _, topic := range all {
		texts = append(texts, string(topic))
	}
	return strings.Join(texts, ","), nil
}

func (all *plainTopics) Scan(stored any) error {
	*all = nil
	for text := range strings.SplitSeq(fmt.Sprint(stored), ",") {
		*all = append(*all, talkTopic(text))
	}
	return nil
}

type talk struct {
	ID       uint
	Name     string                `json:"name"`
	Topic    *talkTopic            `json:"topic"`
	Topics   []talkTopic           `json:"topics" gorm:"json"`
	InJSONB  []talkTopic           `json:"in_jsonb" gorm:"serializer:json;type:jsonb"`
	Own      plainTopics           `json:"own" gorm:"type:text"`
	Speaker  *snippet.Ref[*buyer]  `json:"speaker"`
	Speakers []snippet.Ref[*buyer] `json:"speakers" gorm:"json"`
	At       time.Time             `json:"at"`
	Day      time.Time             `json:"day" gotail:"date"`
}

func (talk) TableName() string    { return "talks" }
func (talk) DisplayName() string  { return "Talks" }
func (talk) ListFields() []string { return []string{"Name", "Speaker", "Speakers", "At"} }
func (talk) Filters() []snippet.Filter {
	return []snippet.Filter{{Field: "Topic"}, {Field: "Topics"}, {Field: "InJSONB"}, {Field: "Own"}, {Field: "At"}, {Field: "Day"}}
}

func talksEnv(t *testing.T) (db *gorm.DB, list func(query string) [][]any) {
	t.Helper()
	t.Chdir(t.TempDir())
	snippet.ResetSnippets()
	t.Cleanup(snippet.ResetSnippets)
	snippet.RegisterSnippet(&buyer{})
	snippet.RegisterSnippet(&talk{})
	p := startProject(t, gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey}, map[string]string{"gallery.html": `{{.Title}}`}, &chronicle{})
	if _, err := newSuperuser(p, "admin@test.dev", "pw-admin", "Ed", "Itor"); err != nil {
		t.Fatal(err)
	}
	env := &testEnv{app: p.App, cookie: signIn(t, p.App, "admin@test.dev", "pw-admin")}
	return p.DB(), func(query string) (cells [][]any) {
		t.Helper()
		rows, _ := env.must(t, "GET", "snippets/talks?"+query, "")["rows"].([]any)
		for _, row := range rows {
			cells = append(cells, row.(map[string]any)["cells"].([]any))
		}
		return cells
	}
}

func TestAFilterTellsChoicesApartThatLookAlike(t *testing.T) {
	db, list := talksEnv(t)
	for _, topic := range talkTopic("").Choices() {
		testutil.Stored(t, db, talk{Name: string(topic), Topic: &topic, Topics: []talkTopic{topic}, InJSONB: []talkTopic{topic}})
	}
	for _, field := range []string{"topic", "topics", "injsonb"} {
		for _, topic := range talkTopic("").Choices() {
			if found := list(url.Values{field: {string(topic)}}.Encode()); len(found) != 1 || found[0][0] != string(topic) {
				t.Errorf("%s=%s finds %v", field, topic, found)
			}
		}
	}
}

func TestAFilterFindsWhatTheProjectStoresItself(t *testing.T) {
	db, list := talksEnv(t)
	testutil.Stored(t, db, talk{Name: "Both", Own: plainTopics{"Kyiv", "Sea"}})
	for topic, want := range map[string]int{"Kyiv": 1, "Sea": 1, "on_hold": 0} {
		if found := list("own=" + topic); len(found) != want {
			t.Errorf("own=%s finds %v, want %d", topic, found, want)
		}
	}
}

// Code may store a time in any time zone, such as an order from the JSON of a shop. It is found at the day that the list shows.
func TestAFilterFindsATimeOfAnyZone(t *testing.T) {
	db, list := talksEnv(t)
	at := time.Date(2026, 11, 30, 1, 0, 0, 0, time.Local)
	for name, stored := range map[string]time.Time{"here": at, "UTC": at.UTC(), "Tokyo": at.Add(20 * time.Hour).In(time.FixedZone("", 9*3600)), "New York": at.In(time.FixedZone("", -5*3600))} {
		testutil.Stored(t, db, talk{Name: name, At: stored, Day: time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)})
	}
	for days, want := range map[string]int{
		"2026-11-29..2026-11-29": 0, "2026-11-30..2026-11-30": 4, "2026-12-01..2026-12-01": 0, "..2026-11-29": 0, "..2026-11-30": 4, "2026-11-30..": 4, "2026-12-01..": 0,
	} {
		if found := list("at=" + days); len(found) != want {
			t.Errorf("%s finds %v, want %d", days, found, want)
		}
	}
	for text, want := range map[string]int{"2026-11-29": 0, "2026-11-30": 4, "2026-11-30 01:00": 3} {
		if found := list("q=" + url.QueryEscape(text)); len(found) != want {
			t.Errorf("the search for %q finds %v, want %d", text, found, want)
		}
	}
}

func TestAListDoesNotShowABareID(t *testing.T) {
	db, list := talksEnv(t)
	ada, bo := testutil.Stored(t, db, buyer{First: "Ada"}), testutil.Stored(t, db, buyer{First: "Bo"})
	to, other := snippet.Ref[*buyer](ada.ID), snippet.Ref[*buyer](bo.ID)
	testutil.Stored(t, db, talk{Name: "Ropes", Speaker: &to, Speakers: []snippet.Ref[*buyer]{to, other}})
	testutil.Stored(t, db, talk{Name: "Nobody"})
	ok(t, db.Delete(&buyer{}, ada.ID).Error)
	gone := fmt.Sprint("#", ada.ID)
	if got, want := fmt.Sprintf("%q", list("")), fmt.Sprintf("%q", [][]any{{"Ropes", gone, gone + ", Bo", ""}, {"Nobody", "", "", ""}}); got != want {
		t.Errorf("the list shows %s, want %s", got, want)
	}
}

// quay has whatever filters a test gives it.
type quay struct {
	ID      uint
	Name    string
	Topics  []talkTopic `gorm:"json"`
	Since   time.Time
	filters func() []snippet.Filter
}

func (quay) TableName() string           { return "quays" }
func (quay) DisplayName() string         { return "Quays" }
func (q quay) Filters() []snippet.Filter { return q.filters() }

func TestAMistakeInAFilterStopsTheStart(t *testing.T) {
	defer snippet.ResetSnippets()
	start := func(filters func() []snippet.Filter) (said string) {
		defer func() {
			if why := recover(); why != nil {
				said = fmt.Sprint(why)
			}
		}()
		snippet.ResetSnippets()
		page.ResetPageTypes()
		app, err := gotail.New(gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey})
		if err != nil {
			t.Fatal(err)
		}
		defer app.Close()
		app.RegisterSnippet(quay{filters: filters})
		app.Setup()
		return "nothing"
	}
	where := func(query string, values ...any) func() []snippet.Filter {
		return func() []snippet.Filter {
			return []snippet.Filter{{Field: "Since"}, {Name: "Without a name", Where: func(db *gorm.DB) *gorm.DB { return db.Where(query, values...) }}}
		}
	}
	for _, c := range []struct {
		filters func() []snippet.Filter
		want    []string
	}{
		{where("name IS NULL OR name = ''"), []string{"nothing"}},
		{where("topics", "Sea"), []string{"nothing"}},
		{func() []snippet.Filter {
			return []snippet.Filter{{Name: "Mine", Where: func(db *gorm.DB) *gorm.DB {
				return db.Where("name = ?", auth.SessionFrom(db.Statement.Context).Email)
			}}}
		}, []string{"nothing"}},
		{where("nmae IS NULL"), []string{"gotail: the filter “Without a name” of tests.quay: ", "nmae"}},
		{where("topics = ?", "Sea"), []string{"gotail: the filter “Without a name” of tests.quay: ", "topics is a list"}},
		{func() []snippet.Filter { // a list of filters that is made from what is in the table, which is not there when the type is registered
			if gotail.GetApp().DB().Find(&[]quay{}).Error != nil {
				return nil
			}
			return where("nmae IS NULL")()
		}, []string{"gotail: the filter “Without a name” of tests.quay: "}},
	} {
		said := start(c.filters)
		for _, want := range c.want {
			if !strings.Contains(said, want) {
				t.Errorf("the start says %s, want %s", said, want)
			}
		}
	}
}
