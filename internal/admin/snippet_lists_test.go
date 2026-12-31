package admin_test

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"gotail.org/core/media"
	"gotail.org/core/snippet"
)

type event struct {
	Number int64     `json:"number" gorm:"primaryKey;column:event_number"`
	Name   string    `json:"name"`
	Starts time.Time `json:"starts"`
	Doors  time.Time `json:"doors" gotail:"time"`
	Day    time.Time `json:"day" gotail:"date"`
	Open   bool      `json:"open"`
	Price  float64   `json:"price" gorm:"type:decimal(10,2)"`
	Config *string   `json:"config" gorm:"type:jsonb"`
}

func (event) TableName() string   { return "test_events" }
func (event) DisplayName() string { return "Events" }
func (event) ListFields() []string {
	return []string{"Name", "Starts", "Doors", "Day", "Open", "Price"}
}
func (event) SearchFields() []string           { return nil }
func (event) EditFields() []snippet.FieldGroup { return nil }
func (event) Meta() snippet.SnippetMeta        { return snippet.SnippetMeta{} }
func (event) Defaults() map[string]any         { return nil }

func TestSearchFindsWhatAListShows(t *testing.T) {
	env := newEnv(t)
	if env.db.Dialector.Name() == "postgres" { // its clock need not be the one of the admin
		var name string
		env.db.Raw("SELECT current_database()").Scan(&name)
		env.db.Exec("ALTER DATABASE " + name + " SET timezone TO 'America/New_York'")
		pool, _ := env.db.DB()
		pool.SetMaxIdleConns(0)
	}
	fair := map[string]string{"name": "Fair", "starts": "2026-03-14T01:30", "doors": "07:45", "day": "2026-05-06", "price": "1250000", "config": `{"b":1,"a":2}`}
	show := map[string]string{"name": "Show", "starts": "2027-11-01T20:00", "doors": "18:00", "day": "2027-11-02", "open": "1", "price": "9.5"}
	for _, values := range []map[string]string{fair, show} {
		if w, out := doJSON(t, env, "POST", "/admin/api/snippets/test_events", env.admin, values); w.Code != http.StatusCreated {
			t.Fatalf("%v: %d %v", values, w.Code, out)
		}
	}
	list := func(query string) []any {
		_, out := doJSON(t, env, "GET", "/admin/api/snippets/test_events?"+query, env.admin, nil)
		rows, _ := out["rows"].([]any)
		return rows
	}
	_, out := doJSON(t, env, "GET", "/admin/api/snippets/test_authors", env.admin, nil)
	if fmt.Sprint(out["headers"]) != "[Full name]" {
		t.Errorf("the columns of the authors are %v, want their labels", out["headers"])
	}
	if rows := list("ids=1"); len(rows) != 1 || fmt.Sprint(rows[0]) != "map[cells:[Fair 2026-03-14 01:30 07:45 2026-05-06 No 1250000] id:1]" {
		t.Errorf("the list shows %v", rows)
	}
	for text, want := range map[string]int{
		"fair": 1, "2026-03-14": 1, "2026-03": 1, "2026-03-14+01:30": 1, "07:45": 1, "2026-05-06": 1, "1250000": 1, "9.5": 1,
		"2026-03-13": 0, "2026-04": 0, "07:46": 0, "al": 0, "no": 0, "true": 0,
	} {
		if rows := list("q=" + text); len(rows) != want {
			t.Errorf("%q finds %v, want %d rows", text, rows, want)
		}
	}

	history := func() int { return len(revisionsOf(t, env, "/admin/api/snippets/test_events/1")) }
	_, out = doJSON(t, env, "GET", "/admin/api/snippets/test_events/1", env.admin, nil)
	fair["config"] = fieldByName(t, out, "config")["value"].(string)
	if w, out := doJSON(t, env, "PUT", "/admin/api/snippets/test_events/1", env.admin, fair); w.Code != http.StatusOK || history() != 1 {
		t.Errorf("saving the form unchanged: %d %v, and %d revisions", w.Code, out, history())
	}
	fair["name"] = "Big fair"
	doJSON(t, env, "PUT", "/admin/api/snippets/test_events/1", env.admin, fair)
	if n := history(); n != 2 {
		t.Errorf("after a change there are %d revisions, want 2", n)
	}
	if w := doRaw(t, env, "DELETE", "/admin/api/snippets/test_events/1", env.admin); w.Code != http.StatusNoContent || len(list("")) != 1 {
		t.Errorf("deleting: %d, and %v is left", w.Code, list(""))
	}
}

type loan struct {
	ID       uint
	By       snippet.Ref[author] `json:"by"`
	Photo    media.ImageRef      `json:"photo"`
	Contract *media.DocumentRef  `json:"contract"`
}

func (loan) TableName() string      { return "test_loans" }
func (loan) DisplayName() string    { return "Loans" }
func (loan) ListFields() []string   { return []string{"By", "Photo", "Contract"} }
func (loan) SearchFields() []string { return []string{"by", "photo"} }

func TestAListNamesWhatItRefersTo(t *testing.T) {
	env := newEnv(t)
	contract := media.DocumentRef(1)
	env.db.Create(&[]author{{Name: "Ada"}, {Name: "Yann"}})
	env.db.Create(&media.Image{Title: "Harbour", File: "images/original/quay.jpg"})
	env.db.Create(&media.Document{Title: "Terms", File: "documents/loan.pdf"})
	env.db.Create(&[]loan{{By: 2, Photo: 1, Contract: &contract}, {By: 1}, {By: 9}})
	ask := func(query, session string) string {
		_, out := doJSON(t, env, "GET", "/admin/api/snippets/test_loans"+query, session, nil)
		return fmt.Sprint(out["rows"])
	}
	if got, want := ask("", env.admin), "[map[cells:[Yann Harbour Terms] id:1] map[cells:[Ada  ] id:2] map[cells:[9  ] id:3]]"; got != want {
		t.Errorf("the list shows %s\nwant %s", got, want)
	}
	for text, want := range map[string]string{"yann": "[map[cells:[Yann Harbour Terms] id:1]]", "harb": "[map[cells:[Yann Harbour Terms] id:1]]", "ada": "[map[cells:[Ada  ] id:2]]", "nobody": "[]"} {
		if got := ask("?q="+text, env.admin); got != want {
			t.Errorf("%q finds %s, want %s", text, got, want)
		}
	}
}

func TestFirstSaveOfASettingByManyAtOnce(t *testing.T) {
	env := newEnv(t)
	pool, err := env.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxIdleConns(8)
	for _, method := range []string{"GET", "PUT"} { // reading opens the connections
		var requests sync.WaitGroup
		for i := range 8 {
			requests.Go(func() {
				doJSON(t, env, method, "/admin/api/settings/test_site_settings", env.admin, map[string]string{"contact_email": fmt.Sprintf("%d@test.dev", i)})
			})
		}
		requests.Wait()
	}
	var rows int64
	if err := env.db.Model(&testSiteSettings{}).Count(&rows).Error; err != nil || rows != 1 {
		t.Errorf("the setting has %d rows (%v), want 1", rows, err)
	}
}
