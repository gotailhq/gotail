package tests

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
)

// memo is for everybody, and secretMemo the same type after somebody has written the tags.
type memo struct {
	page.BasePage
	Summary string                       `json:"summary"`
	Notes   string                       `json:"notes"`
	Body    streamfield.Schema[memoBody] `json:"body"`
}

type secretMemo struct {
	page.BasePage
	Summary string                             `json:"summary"`
	Notes   string                             `json:"notes" gotail:"nosearch"`
	Body    streamfield.Schema[secretMemoBody] `json:"body"`
}

func (memo) ContentType() string        { return "tests.Memo" }
func (memo) TemplatePath() string       { return "templates/gallery.html" }
func (secretMemo) ContentType() string  { return "tests.Memo" }
func (secretMemo) TemplatePath() string { return "templates/gallery.html" }

type (
	memoBody       struct{}
	secretMemoBody struct{}
	memoBox        struct {
		Title, Source string
		origin
	}
	secretMemoBox struct {
		Title  string
		Source string `gotail:"nosearch"`
		secretOrigin
	}
	origin       struct{ Cellar string }
	secretOrigin struct {
		Cellar string `gotail:"nosearch"`
	}
)

func (memoBody) Blocks() []streamfield.Block { return []streamfield.Block{memoBox{}} }
func (secretMemoBody) Blocks() []streamfield.Block {
	return []streamfield.Block{secretMemoBox{}, blocks.CharBlock{}}
}
func (memoBox) Type() string               { return "memo_box" }
func (memoBox) TemplatePath() string       { return "templates/box.html" }
func (secretMemoBox) Type() string         { return "memo_box" }
func (secretMemoBox) TemplatePath() string { return "templates/box.html" }

type client struct {
	ID    uint
	Name  string `json:"name"`
	Phone string `json:"phone" gotail:"nosearch"`
}

func (client) TableName() string    { return "clients" }
func (client) DisplayName() string  { return "Clients" }
func (client) ListFields() []string { return []string{"Name", "Phone"} }

type office struct {
	ID    uint
	Place string `json:"place"`
	Code  string `json:"code" gotail:"nosearch"`
}

func (office) TableName() string   { return "office" }
func (office) DisplayName() string { return "Office" }

// A field with the tag nosearch is in no search, also for what was in the index before somebody has written the tag.
func TestFieldsThatNobodyFinds(t *testing.T) {
	t.Chdir(t.TempDir())
	defer func() { snippet.ResetSnippets(); setting.ResetSettings(); streamfield.ResetBlocks() }()
	cfg := gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey}
	templates := map[string]string{"gallery.html": `{{.Title}}`, "box.html": `{{.Title}}`}
	var p *project
	finds := func(when, word string, want int) {
		t.Helper()
		found, err := searchOf(p).Search(t.Context(), word, search.SearchOptions{})
		if err != nil || len(found) != want {
			t.Errorf("%s the search finds %d for %q, want %d, %v", when, len(found), word, want, err)
		}
	}
	isBuilt := func() {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if ok, err := searchOf(p).Built(t.Context()); err != nil || time.Now().After(end) {
				t.Fatal("the index is not built: ", err)
			} else if ok {
				return
			}
		}
	}

	p = startProject(t, cfg, templates, &memo{})
	isBuilt()
	first := memo{BasePage: page.BasePage{Title: "Ferry", PublishedAt: new(time.Now())}, Summary: "Late", Notes: "lawyer"}
	gone := memo{BasePage: page.BasePage{Title: "Bridge"}, Notes: "lawyer"}
	if err := errors.Join(first.Body.Append(memoBox{"Marie", "archive", origin{"vault"}}), p.DB().Create(&first).Error, p.DB().Create(&gone).Error, p.DB().Delete(&gone).Error); err != nil {
		t.Fatal(err)
	}
	finds("at first", "lawyer", 1)
	finds("at first", "archive", 1)
	finds("at first", "vault", 1)

	streamfield.ResetBlocks()
	snippet.RegisterSnippet(&client{})
	setting.RegisterSetting(&office{})
	p = startProject(t, cfg, templates, &secretMemo{})
	isBuilt()
	if err := errors.Join(p.DB().Create(&client{Name: "Ada", Phone: "5551234"}).Error, p.DB().Save(&office{ID: 1, Place: "Odesa", Code: "9876"}).Error); err != nil {
		t.Fatal(err)
	}
	for word, want := range map[string]int{"lawyer": 0, "archive": 0, "vault": 0, "late": 1, "marie": 1, "ada": 1, "5551234": 0, "odesa": 1, "9876": 0} {
		finds("with the tag", word, want)
	}
	if err := p.DB().Unscoped().Model(&secretMemo{BasePage: page.BasePage{ID: gone.ID}}).Update("deleted_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	finds("for what was in the trash bin,", "lawyer", 0)
	finds("for what was in the trash bin,", "bridge", 1)
	var found []secretMemo
	if err := p.DB().Scopes(search.For("lawyer")).Find(&found).Error; err != nil || len(found) != 0 {
		t.Errorf("visitors find %d, %v", len(found), err)
	}

	// Another server with the old program is still there for a while, and somebody saves a page on it.
	if err := p.DB().Exec("UPDATE gotail_content_index SET body_text = 'lawyer', state = ? WHERE object_id = ? AND page", first.UpdatedAt.UnixMicro(), first.ID).Error; err != nil {
		t.Fatal(err)
	}
	finds("after the other server", "lawyer", 1)
	if err := searchOf(p).Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	finds("after an hour", "lawyer", 0)
	finds("after an hour", "late", 1)

	// The box above a list looks in its columns, but not in this one.
	if _, err := newSuperuser(p, "admin@test.dev", "pw-admin", "Ada", "Lovelace"); err != nil {
		t.Fatal(err)
	}
	admin := &testEnv{app: p.App, cookie: signIn(t, p.App, "admin@test.dev", "pw-admin")}
	for word, want := range map[string]float64{"ada": 1, "5551234": 0} {
		if got := admin.must(t, "GET", "snippets/clients?q="+word, "")["total"]; got != want {
			t.Errorf("the list of clients has %v for %q, want %v", got, word, want)
		}
	}

	// Nothing is read again at a start without a change.
	if err := p.DB().Session(&gorm.Session{}).Exec("UPDATE gotail_content_index SET body_text = 'untouched' WHERE object_id = ? AND page", first.ID).Error; err != nil {
		t.Fatal(err)
	}
	streamfield.ResetBlocks()
	p = startProject(t, cfg, templates, &secretMemo{})
	isBuilt()
	finds("at the next start", "untouched", 1)
}
