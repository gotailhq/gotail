package admin_test

import (
	"context"
	"database/sql/driver"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
)

type concertPage struct {
	page.BasePage
	Text   string                           `json:"text"`
	Extra  *string                          `json:"extra"`
	Seats  *int                             `json:"seats"`
	Price  float64                          `json:"price"`
	Sold   bool                             `json:"sold"`
	Starts time.Time                        `json:"starts"`
	Day    time.Time                        `json:"day" gotail:"date"`
	Doors  *time.Time                       `json:"doors" gotail:"time"`
	Cover  *media.ImageRef                  `json:"cover"`
	Maker  *snippet.Ref[author]             `json:"maker"`
	Body   streamfield.Schema[posterBlocks] `json:"body"`
	Plan   *string                          `json:"plan" gorm:"type:jsonb"`
	Buyers []string                         `json:"buyers" gorm:"serializer:json"` // not in the form
}

func (concertPage) ContentType() string          { return "test.ConcertPage" }
func (concertPage) TemplatePath() string         { return "" }
func (concertPage) AllowedParentTypes() []string { return nil }
func (concertPage) AllowedChildTypes() []string  { return nil }

func TestSomebodyElseSavedInTheMeantime(t *testing.T) {
	env := newEnv(t)
	page := fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.ConcertPage", "title": "Concert", "slug": "concert"})["id"])
	snippet := fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	for _, tc := range []struct {
		path, field, label string
		first, second      map[string]string
	}{
		{page, "text", "Text", map[string]string{
			"text": "First", "plan": `{"rows": 4, "aisles": [1, 2]}`, "extra": "", "seats": "7", "price": "12.10", "sold": "1", "starts": "2026-03-14T19:30:00", "day": "2026-03-14", "doors": "18:15", "cover": "3", "maker": "1",
			"body": streamBodyJSON(map[string]any{"type": "rich_text", "value": "<p>One & two</p>"}, map[string]any{"type": "integer", "value": 5})}, nil},
		{snippet, "name", "Full name", map[string]string{"name": "First"}, nil},
	} {
		if tc.path == page {
			tc.first["title"], tc.first["slug"] = "Concert", "concert"
		}
		answer := ask(t, env, "PUT", tc.path, tc.first)
		opened, saved := ask(t, env, "GET", tc.path, nil), answer["version"]
		if fmt.Sprint(answer) != fmt.Sprint(opened) || saved == nil {
			t.Errorf("%s: saving answers %v, opening it %v", tc.path, answer, opened)
		}
		if last := opened["changed"].(map[string]any); last["by"] != "Admin User" || last["own"] != true || last["at"] == "" {
			t.Errorf("%s: the last change is %v", tc.path, last)
		}
		mine := formValues(opened)
		theirs := formValues(opened)
		theirs[tc.field] = "Second"
		w, out := doJSON(t, env, "PUT", fmt.Sprintf("%s?version=%v", tc.path, saved), env.editor, theirs)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: a save of the version that is stored: %d %v", tc.path, w.Code, out)
		}
		newer := out["version"]

		w, out = doJSON(t, env, "PUT", fmt.Sprintf("%s?version=%v", tc.path, saved), env.admin, mine)
		if w.Code != http.StatusPreconditionFailed || !strings.Contains(fmt.Sprint(out["error"]), "since you opened it") {
			t.Errorf("%s: saving over it: %d %v", tc.path, w.Code, out)
		}
		now := ask(t, env, "GET", tc.path, nil)
		if fieldByName(t, now, tc.field)["value"] != "Second" || now["version"] != newer {
			t.Errorf("%s: the refused save has changed something: %v", tc.path, now)
		}
		if last := now["changed"].(map[string]any); last["by"] != "Ed Itor" || last["own"] != false {
			t.Errorf("%s: the last change is %v", tc.path, last)
		}
		if got, want := fmt.Sprint(ask(t, env, "POST", tc.path+"/changes", mine)["changes"]), fmt.Sprintf("[map[label:%s new:Second old:First status:changed]]", tc.label); got != want {
			t.Errorf("%s: what has changed: %s, want %s", tc.path, got, want)
		}
		ask(t, env, "PUT", fmt.Sprintf("%s?version=%v", tc.path, newer), mine)
		ask(t, env, "PUT", tc.path, theirs) // a script need not name a version
	}

	old := ask(t, env, "GET", page, nil)["version"]
	savePoster(t, env, page, map[string]string{"text": "Third"})
	if w, _ := doJSON(t, env, "POST", fmt.Sprintf("%s/publish?version=%v", page, old), env.admin, nil); w.Code != http.StatusPreconditionFailed {
		t.Errorf("publishing what nobody has seen: %d", w.Code)
	}
	if out := ask(t, env, "GET", page, nil); out["page"].(map[string]any)["live"] != false {
		t.Error("the refused page is online")
	}
	moderator := addAccount(t, env, "mod@test.dev", "moderator")
	for _, step := range []string{"publish", "unpublish", "publish"} {
		if w, out := doJSON(t, env, "POST", page+"/"+step, moderator, nil); w.Code != http.StatusOK {
			t.Fatalf("%s: %d %v", step, w.Code, out)
		}
	}
	if last := ask(t, env, "GET", page, nil)["changed"].(map[string]any); last["by"] != "Admin User" {
		t.Errorf("publishing counts as a change: %v", last)
	}
	if log := fmt.Sprint(ask(t, env, "GET", "/admin/api/audit?per_page=100", nil)["rows"]); strings.Contains(log, "changes") || strings.Contains(log, "ext.") {
		t.Errorf("comparing is in the audit log: %s", log)
	}
}

func newsPage(t *testing.T, env *testEnv) string {
	t.Helper()
	return fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.ReqPage", "title": "News", "slug": "news"})["id"])
}

func TestTwoSavesAtTheSameMoment(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	entry := fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	var reading sync.WaitGroup // until both have read the old version
	meet := func(name string) error {
		if strings.HasPrefix(name, "duet ") { // the hooks are those of all tests
			reading.Done()
			reading.Wait()
		}
		return nil
	}
	hooks.BeforeSave(func(_ context.Context, p *reqPage) error { return meet(p.Headline) })
	hooks.BeforeSave(func(_ context.Context, a *author) error { return meet(a.Name) })
	for path, field := range map[string]string{path: "headline", entry: "name"} {
		opened := ask(t, env, "GET", path, nil)
		codes := make([]int, 2)
		var saving sync.WaitGroup
		reading.Add(2)
		for i := range 2 {
			saving.Go(func() {
				vals := formValues(opened)
				vals[field] = fmt.Sprint("duet ", i)
				w, _ := doJSON(t, env, "PUT", fmt.Sprintf("%s?version=%v", path, opened["version"]), env.admin, vals)
				codes[i] = w.Code
			})
		}
		saving.Wait()
		first := slices.Index(codes, http.StatusOK)
		if first < 0 || codes[1-first] != http.StatusPreconditionFailed {
			t.Errorf("%s: the saves were answered with %v", path, codes)
			continue
		}
		if stored := fieldByName(t, ask(t, env, "GET", path, nil), field)["value"]; stored != fmt.Sprint("duet ", first) {
			t.Errorf("%s: %v is stored, and %d was accepted", path, stored, first)
		}
	}
}

func TestASaveAnswersWhatAHookHasMadeOfIt(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	hooks.AfterSave(func(_ context.Context, p *reqPage) error {
		if p.Headline != "Rated by a hook" {
			return nil
		}
		return env.db.Table(page.ExtrasTableName("test.ReqPage")).Where("base_id = ?", p.ID).Update("rating", len(p.Headline)).Error
	})
	saved := ask(t, env, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": "Rated by a hook", "rating": "1"})
	if got := fieldByName(t, saved, "rating")["value"]; got != "15" {
		t.Errorf("the answer has the rating %v", got)
	}
	ask(t, env, "POST", fmt.Sprintf("%s/publish?version=%v", path, saved["version"]), nil)
}

func TestNobodyIsBlamedForWhatCodeHasChanged(t *testing.T) {
	env := newEnv(t)
	path, entry := newsPage(t, env), fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	pages := page.NewStore(env.db)
	p, err := pages.GetDraft(t.Context(), mustID(t, strings.TrimPrefix(path, "/admin/api/pages/")))
	if err != nil {
		t.Fatal(err)
	}
	p.(*reqPage).Headline = "From an import"
	if err := pages.SavePage(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := env.db.Model(&author{}).Where("name = ?", "Ines").Update("bio", "From an import").Error; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{path, entry} {
		if got := ask(t, env, "GET", path, nil)["changed"]; got != nil {
			t.Errorf("%s was changed by %v", path, got)
		}
	}
}

// meanwhile runs do when the request has read a row of table and has not changed anything yet.
func meanwhile(t *testing.T, env *testEnv, table string, do, request func()) {
	t.Helper()
	const name = "test:meanwhile"
	waits, reading := true, env.db.Callback().Query()
	err := reading.After("gorm:query").Register(name, func(db *gorm.DB) {
		if waits && db.Statement.Table == table {
			waits = false
			do()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	request()
	if err := reading.Remove(name); err != nil || waits {
		t.Fatalf("the request has not read %s (%v)", table, err)
	}
}

// refusal is what a request is refused with, or "".
func refusal(t *testing.T, env *testEnv, method, path string, body any) string {
	t.Helper()
	w, out := doJSON(t, env, method, path, env.admin, body)
	if w.Code < 300 {
		return ""
	}
	return fmt.Sprint(out["error"])
}

func TestWhatIsSavedMeanwhileStays(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	id := mustID(t, strings.TrimPrefix(path, "/admin/api/pages/"))
	save := func(headline string) {
		t.Helper()
		ask(t, env, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": headline})
	}
	inList := func(action string) string {
		_, results, _ := bulk(t, env, env.admin, action, []uint{id}, nil)
		return results[0].Error
	}
	save("Online")
	ask(t, env, "POST", path+"/publish", nil)
	save("Draft")
	older := fmt.Sprintf("%s/revisions/%v", path, revisionsOf(t, env, path)[1]["id"])
	for i, tc := range []struct {
		name          string
		writesContent bool
		do            func() string
	}{
		{"publishing it in the list", true, func() string { return inList("publish") }},
		{"publishing it from a script", true, func() string { return refusal(t, env, "POST", path+"/publish", nil) }},
		{"restoring an old version", true, func() string { return refusal(t, env, "POST", older+"/restore", nil) }},
		{"discarding the draft", true, func() string { return refusal(t, env, "POST", path+"/discard", nil) }},
		{"saving another field from a script", true, func() string { return refusal(t, env, "PUT", path, map[string]string{"rating": "3"}) }},
		{"moving it in the list", false, func() string { return inList("move") }},
		{"taking it offline in the list", false, func() string { return inList("unpublish") }},
		{"deleting it in the list", false, func() string { return inList("delete") }},
	} {
		newer, answer := fmt.Sprint("Newer ", i), ""
		meanwhile(t, env, page.ExtrasTableName("test.ReqPage"), func() { save(newer) }, func() { answer = tc.do() })
		if isRefused := strings.HasPrefix(answer, "This has changed since you opened it."); isRefused != tc.writesContent || answer != "" && !isRefused {
			t.Errorf("%s: the answer is %q", tc.name, answer)
		}
		if tc.name == "deleting it in the list" {
			trashed := ask(t, env, "GET", "/admin/api/trash", nil)["newest"]
			ask(t, env, "POST", fmt.Sprintf("/admin/api/trash/%v/restore", trashed), map[string]any{})
		}
		if got := fieldByName(t, ask(t, env, "GET", path, nil), "headline")["value"]; got != newer {
			t.Errorf("%s: the editor has %v, and %s was saved", tc.name, got, newer)
		}
		if got := changesOf(t, env, path, "published", "current"); tc.writesContent && got != "Headline changed: Online > "+newer {
			t.Errorf("%s: publishing would change %q", tc.name, got)
		}
	}
}

func TestADraftThatIsDiscardedMeanwhileDoesNotGoOnline(t *testing.T) {
	env := newEnv(t)
	path := newsPage(t, env)
	id := mustID(t, strings.TrimPrefix(path, "/admin/api/pages/"))
	for _, headline := range []string{"Online", "Draft"} {
		ask(t, env, "PUT", path, map[string]string{"title": "News", "slug": "news", "headline": headline})
		if headline == "Online" {
			ask(t, env, "POST", path+"/publish", nil)
		}
	}
	meanwhile(t, env, page.ExtrasTableName("test.ReqPage"), func() { ask(t, env, "POST", path+"/discard", nil) }, func() {
		if _, results, _ := bulk(t, env, env.admin, "publish", []uint{id}, nil); results[0].OK {
			t.Error("the list says that the page was published")
		}
	})
	if got := changesOf(t, env, path, "published", revisionsOf(t, env, path)[0]["id"]); got != "" {
		t.Errorf("visitors see something else than after discarding the draft: %s", got)
	}
}

func TestWhatIsSavedMeanwhileStaysInASnippet(t *testing.T) {
	env := newEnv(t)
	path := fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	ask(t, env, "PUT", path, map[string]string{"name": "Ines Crane"})
	older := fmt.Sprintf("%s/revisions/%v", path, revisionsOf(t, env, path)[1]["id"])
	for name, do := range map[string]func() string{
		"restoring an old version":           func() string { return refusal(t, env, "POST", older+"/restore", nil) },
		"saving another field from a script": func() string { return refusal(t, env, "PUT", path, map[string]string{"bio": "Sailor"}) },
	} {
		newer, answer := "Newer, before "+name, ""
		meanwhile(t, env, "test_authors", func() { ask(t, env, "PUT", path, map[string]string{"name": newer}) }, func() { answer = do() })
		if got := fieldByName(t, ask(t, env, "GET", path, nil), "name")["value"]; !strings.HasPrefix(answer, "This has changed since you opened it.") || got != newer {
			t.Errorf("%s: the answer is %q, and the name %v", name, answer, got)
		}
	}
}

// A shop notes who has bought a ticket, which is not in the form, while somebody in the admin does something with the concert.
func TestWhatCodeChangesMeanwhileStays(t *testing.T) {
	env := newEnv(t)
	editor, pages := addAccount(t, env, "writer@test.dev", "editor"), page.NewStore(env.db)
	path := fmt.Sprint("/admin/api/pages/", ask(t, env, "POST", "/admin/api/pages", map[string]string{
		"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.ConcertPage", "title": "Concert", "slug": "concert"})["id"])
	id := mustID(t, strings.TrimPrefix(path, "/admin/api/pages/"))
	form := func(text string) map[string]string {
		return map[string]string{"title": "Concert", "slug": "concert", "text": text, "price": "5", "starts": "2026-03-14T19:30", "day": "2026-03-14"}
	}
	var buyers []string
	during := func(method, path string, body any) {
		t.Helper()
		buyers = append(buyers, fmt.Sprint("Buyer ", len(buyers)))
		meanwhile(t, env, page.ExtrasTableName("test.ConcertPage"), func() {
			if err := env.db.Model(&concertPage{}).Where("id = ?", id).Updates(&concertPage{Buyers: buyers}).Error; err != nil {
				t.Error(err)
			}
		}, func() { ask(t, env, method, path, body) })
		for who, read := range map[string]func(context.Context, uint) (page.PageInterface, error){"visitors": pages.GetMaterialized, "editors": pages.GetDraft} {
			p, err := read(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if got := p.(*concertPage).Buyers; !slices.Equal(got, buyers) {
				t.Errorf("after %s %s, %s get the buyers %q, want %q", method, path, who, got, buyers)
			}
		}
	}
	during("PUT", path, form("One"))
	during("POST", path+"/publish", nil)
	during("PUT", path, form("Two"))
	during("POST", fmt.Sprintf("%s/revisions/%v/restore", path, revisionsOf(t, env, path)[0]["id"]), nil)
	during("POST", path+"/discard", nil)
	during("PUT", path, form("Three"))
	if w, out := doJSON(t, env, "POST", path+"/submit", editor, map[string]string{}); w.Code != http.StatusOK {
		t.Fatalf("submit: %d %v", w.Code, out)
	}
	during("POST", fmt.Sprintf("%s/approve?version=%v", path, ask(t, env, "GET", path, nil)["version"]), nil)
}

func TestWhatCodeChangesMeanwhileStaysInASnippet(t *testing.T) {
	env := newEnv(t)
	path := fmt.Sprint("/admin/api/snippets/test_authors/", ask(t, env, "POST", "/admin/api/snippets/test_authors", map[string]string{"name": "Ines"})["id"])
	older := fmt.Sprintf("%s/revisions/%v/restore", path, revisionsOf(t, env, path)[0]["id"])
	for request, do := range map[string]func(){
		"saving it":                func() { ask(t, env, "PUT", path, map[string]string{"name": "Ines Crane"}) },
		"restoring an old version": func() { ask(t, env, "POST", older, nil) },
	} {
		set := func(active bool) {
			if err := env.db.Model(&author{}).Where("name <> ''").Update("active", active).Error; err != nil {
				t.Error(err)
			}
		}
		set(false)
		meanwhile(t, env, "test_authors", func() { set(true) }, do)
		var stored author
		if err := env.db.First(&stored).Error; err != nil || !stored.Active {
			t.Errorf("%s: %+v is stored (%v), and code had made it active", request, stored, err)
		}
	}
}

// The forms of these send only what was edited.
func TestTwoPeopleSaveDifferentFieldsAtTheSameMoment(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/media/upload", "photo.png", makePNG(t, 8, 8))
	upload(t, env, "/admin/api/documents/upload", "notes.txt", []byte("notes"))
	for _, tc := range []struct{ path, table, mine, theirs string }{
		{fieldSettingsURL, "field_settings", "tagged", "note"}, // for the first time
		{fieldSettingsURL, "field_settings", "note", "tagged"},
		{"/admin/api/media/1", "gotail_images", "title", "alt_text"},
		{"/admin/api/documents/1", "gotail_documents", "download_filename", "title"},
	} {
		meanwhile(t, env, tc.table,
			func() { ask(t, env, "PUT", tc.path, map[string]string{tc.theirs: "Theirs, not " + tc.mine}) },
			func() { ask(t, env, "PUT", tc.path, map[string]string{tc.mine: "Mine"}) })
		stored := ask(t, env, "GET", tc.path, nil)
		if mine, theirs := fieldByName(t, stored, tc.mine)["value"], fieldByName(t, stored, tc.theirs)["value"]; mine != "Mine" || theirs != "Theirs, not "+tc.mine {
			t.Errorf("%s: %s is %v and %s is %v", tc.path, tc.mine, mine, tc.theirs, theirs)
		}
	}
}

// Its two numbers are one field: whoever comes last has chosen both.
func TestTwoPeopleMoveAFocalPointAtTheSameMoment(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/media/upload", "photo.png", makePNG(t, 8, 8))
	move := func(to string) { ask(t, env, "PUT", "/admin/api/media/1", map[string]string{"focal_point": to}) }
	move("5,5")
	meanwhile(t, env, "gotail_images", func() { move("6,6") }, func() { move("5,7") })
	if got := fieldByName(t, ask(t, env, "GET", "/admin/api/media/1", nil), "focal_point")["value"]; got != "5,7" {
		t.Errorf("the focal point is %v", got)
	}
}

func TestTwoPeopleSaveASettingForTheFirstTime(t *testing.T) {
	env := newEnv(t)
	for range 20 {
		if err := env.db.Where("1 = 1").Delete(&fieldSettings{}).Error; err != nil {
			t.Fatal(err)
		}
		var saving sync.WaitGroup
		for _, values := range []map[string]string{{"tagged": "One"}, {"note": "Two"}} {
			saving.Go(func() {
				if w, out := doJSON(t, env, "PUT", fieldSettingsURL, env.admin, values); w.Code != http.StatusOK {
					t.Errorf("%v: %d %v", values, w.Code, out)
				}
			})
		}
		saving.Wait()
		if got := storedFields(t, env); *got.Tagged != "One" || got.Note == nil || *got.Note != "Two" || got.Name != "New" || got.Listed {
			t.Fatalf("what is stored is %+v", got)
		}
	}
}

// level refuses to be empty, as a column with a few allowed words does.
type level string

func (l level) Value() (driver.Value, error) {
	if l != "gold" && l != "silver" {
		return nil, fmt.Errorf("there is no level %q", string(l))
	}
	return string(l), nil
}

type clubSettings struct {
	ID    uint
	Level level   `json:"level"`
	Best  *level  `json:"best"`
	Motto *string `json:"motto"`
}

func (clubSettings) TableName() string         { return "club_settings" }
func (clubSettings) DisplayName() string       { return "Club" }
func (clubSettings) Meta() setting.SettingMeta { return setting.SettingMeta{} }
func (clubSettings) Defaults() map[string]any  { return nil }

func TestAFieldThatRefusesToBeEmptyIsSaved(t *testing.T) {
	env := newEnv(t)
	for _, values := range []map[string]string{{"level": "gold", "motto": "Ahoy"}, {"level": "silver", "best": "gold"}, {"best": "silver"}} {
		ask(t, env, "PUT", "/admin/api/settings/club_settings", values)
	}
	var got clubSettings
	if err := env.db.First(&got).Error; err != nil || got.Level != "silver" || got.Best == nil || *got.Best != "silver" || got.Motto == nil || *got.Motto != "Ahoy" {
		t.Errorf("%+v is stored, %v", got, err)
	}
}

func TestWhatASignalChangesInASettingIsSaved(t *testing.T) {
	env := newEnv(t)
	hooks.BeforeSave(func(_ context.Context, s *fieldSettings) error {
		if s.Name == "Loud" {
			*s.Tagged += "!"
		}
		return nil
	})
	for _, values := range []map[string]string{{"tagged": "Ahoy"}, {"Name": "Loud"}} {
		ask(t, env, "PUT", fieldSettingsURL, values)
	}
	if got := storedFields(t, env); *got.Tagged != "Ahoy!" {
		t.Errorf("%q is stored", *got.Tagged)
	}
}

func TestWhatIsDeletedWhileSomebodySavesItStaysDeleted(t *testing.T) {
	env := newEnv(t)
	upload(t, env, "/admin/api/media/upload", "photo.png", makePNG(t, 8, 8))
	upload(t, env, "/admin/api/documents/upload", "notes.txt", []byte("notes"))
	for path, table := range map[string]string{"/admin/api/media/1": "gotail_images", "/admin/api/documents/1": "gotail_documents"} {
		meanwhile(t, env, table, func() { ask(t, env, "DELETE", path, nil) }, func() {
			if w, out := doJSON(t, env, "PUT", path, env.admin, map[string]string{"title": "Late"}); w.Code != http.StatusNotFound {
				t.Errorf("%s: saving what is gone: %d %v", path, w.Code, out)
			}
		})
		trashed := ask(t, env, "GET", "/admin/api/trash", nil)["newest"]
		ask(t, env, "POST", fmt.Sprintf("/admin/api/trash/%v/restore", trashed), map[string]any{})
	}
}
