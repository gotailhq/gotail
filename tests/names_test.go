package tests

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

// plainBuyer is a buyer before somebody has written String.
type plainBuyer struct {
	ID        uint
	First     string `json:"first"`
	Last      string `json:"last"`
	Notes     string `json:"notes"`
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt `json:"-"`
}

type buyer plainBuyer

func (plainBuyer) TableName() string   { return "buyers" }
func (plainBuyer) DisplayName() string { return "Buyers" }
func (buyer) TableName() string        { return "buyers" }
func (buyer) DisplayName() string      { return "Buyers" }
func (b *buyer) String() string        { return b.First + "\n " + b.Last }

type purchase struct {
	ID     uint
	Number string              `json:"number"`
	By     snippet.Ref[*buyer] `json:"by"`
	Day    time.Time           `json:"day" gotail:"date"`
}

func (purchase) TableName() string    { return "purchases" }
func (purchase) DisplayName() string  { return "Purchases" }
func (purchase) ListFields() []string { return []string{"Number", "By"} }
func (p purchase) String() string     { return "Order " + p.Number + " of " + p.Day.Format("2 January") }

// An entry is called everywhere what its String method says, and it is found by that.
func TestSnippetsSayWhatTheyAreCalled(t *testing.T) {
	t.Chdir(t.TempDir())
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	cfg := gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey}
	templates := map[string]string{"gallery.html": `{{.Title}}`}
	snippet.RegisterSnippet(&plainBuyer{})
	p := startProject(t, cfg, templates, &chronicle{})
	testutil.Stored(t, p.DB(), plainBuyer{First: "Ada", Last: "Lovelace"})

	snippet.ResetSnippets()
	snippet.RegisterSnippet(&buyer{})
	snippet.RegisterSnippet(&purchase{})
	p = startProject(t, cfg, templates, &chronicle{})
	db := p.DB()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if ok, err := searchOf(p).Built(t.Context()); err != nil || time.Now().After(end) {
			t.Fatal("the index does not notice the method: ", err)
		} else if ok {
			break
		}
	}
	day := time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC)
	testutil.Stored(t, db, buyer{First: "Bo", Last: "Lee", Notes: "A friend of Ada Lovelace"})
	testutil.Stored(t, db, buyer{First: "Adam", Last: "Smith"})
	testutil.Stored(t, db, purchase{Number: "A-1", By: 1, Day: day})
	testutil.Stored(t, db, purchase{Number: "A-2", By: 2, Day: day.AddDate(0, 1, 0)})
	if _, err := newSuperuser(p, "admin@test.dev", "pw-admin", "Ed", "Itor"); err != nil {
		t.Fatal(err)
	}
	env := &testEnv{app: p.App, cookie: signIn(t, p.App, "admin@test.dev", "pw-admin")}

	rows := func(path string) string {
		t.Helper()
		all, _ := env.must(t, "GET", path, "")["rows"].([]any)
		var said []string
		for _, row := range all {
			row := row.(map[string]any)
			name, _ := row["name"].(string)
			said = append(said, name+fmt.Sprint(row["cells"]))
		}
		return strings.Join(said, " | ")
	}
	for path, want := range map[string]string{
		"snippets/buyers":                                   "[Ada Lovelace] | [Bo Lee] | [Adam Smith]",
		"snippets/buyers?ids=2":                             "[Bo Lee]",
		"snippets/buyers?q=ada":                             "[Ada Lovelace] | [Adam Smith] | [Bo Lee]",
		"snippets/buyers?q=ada+lovelace":                    "[Ada Lovelace] | [Bo Lee]",
		"snippets/buyers?q=lovelace":                        "[Ada Lovelace] | [Bo Lee]",
		"snippets/buyers?by=last&q=l":                       "[Lee] | [Lovelace]",
		"snippets/purchases":                                "Order A-1 of 1 May[A-1 Ada Lovelace] | Order A-2 of 1 June[A-2 Bo Lee]",
		"snippets/purchases?q=june":                         "Order A-2 of 1 June[A-2 Bo Lee]",
		"snippets/purchases?q=lovelace":                     "Order A-1 of 1 May[A-1 Ada Lovelace]",
		"snippets/purchases?q=a-2":                          "Order A-2 of 1 June[A-2 Bo Lee]",
		"snippets/purchases?q=" + url.QueryEscape("friend"): "",
	} {
		if got := rows(path); got != want {
			t.Errorf("%s: %s\nwant %s", path, got, want)
		}
	}
	if got := strings.Join(env.search(t, "june"), ", "); got != "Order A-2 of 1 June" {
		t.Errorf("the search of the admin finds %s", got)
	}
	if got := env.must(t, "GET", "snippets/buyers/1", "")["title"]; got != "Ada Lovelace" {
		t.Errorf("the form is that of %v", got)
	}
	var found []buyer
	if err := db.Scopes(search.For("ada lovelace")).Find(&found).Error; err != nil || len(found) != 2 || found[0].First != "Ada" {
		t.Errorf("code finds %+v, %v", found, err)
	}
	env.must(t, "DELETE", "snippets/buyers/3", "")
	if got := fmt.Sprint(env.must(t, "GET", "trash", "")); !strings.Contains(got, "title:Adam Smith") {
		t.Errorf("the trash bin has %s", got)
	}
}
