package admin_test

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
)

// hidingPage has two fields that its panels do not show.
type hidingPage struct {
	page.BasePage `gorm:"embedded"`
	Headline      string  `json:"headline"`
	Rank          int     `json:"rank"`
	Source        *string `json:"source"`
}

func (hidingPage) ContentType() string          { return "panels.HidingPage" }
func (hidingPage) TemplatePath() string         { return "" }
func (hidingPage) AllowedParentTypes() []string { return nil }
func (hidingPage) AllowedChildTypes() []string  { return nil }
func (hidingPage) EditFields() []page.FieldGroup {
	return []page.FieldGroup{{Fields: []string{"title", "headline"}}}
}

// recipePage is for one person at least, so 0 stands for a number that nobody has typed yet.
type recipePage struct {
	page.BasePage `gorm:"embedded"`
	Servings      int     `json:"servings" gotail:"min=1"`
	IsVegan       bool    `json:"is_vegan"`
	Hint          *string `json:"hint" gorm:"size:20"`
}

func (recipePage) ContentType() string          { return "test.RecipePage" }
func (recipePage) TemplatePath() string         { return "" }
func (recipePage) AllowedParentTypes() []string { return nil }
func (recipePage) AllowedChildTypes() []string  { return nil }

// fieldSettings has a field of every shape that the forms support, and three that they do not.
type fieldSettings struct {
	ID     uint `gorm:"primaryKey"`
	Name   string
	Tagged *string    `json:"tagged,omitempty"`
	Count  *int       `json:"count"`
	Score  *float64   `json:"score"`
	Active *bool      `json:"active"`
	Small  int8       `json:"small"`
	Size   uint8      `json:"size" gotail:"min=1,max=5"`
	Ratio  float64    `json:"ratio"`
	Opens  time.Time  `json:"opens" gotail:"time"`
	Closes *time.Time `json:"closes" gotail:"time"`
	Starts time.Time  `json:"starts"`
	Day    time.Time  `json:"day" gotail:"date"`
	Ends   *time.Time `json:"ends"`
	Labels []string   `json:"labels" gorm:"serializer:json"`
	Tour   tour       `json:"tour" gorm:"serializer:json"`
	SharedFields
	Scratch string         `json:"scratch" gorm:"-"`
	Listed  bool           `json:"listed" gorm:"default:true"`
	Month   time.Month     `json:"month"` // says "May" for 5
	Length  *time.Duration `json:"length"`
}

// tour has Items, as a list of blocks has, but it is none.
type tour struct {
	Title string `json:"title"`
	Items []stop `json:"items"`
}

type stop struct {
	Name string `json:"name"`
}

type SharedFields struct {
	Note *string `json:"note" label:"Shared note"`
}

func (fieldSettings) TableName() string         { return "field_settings" }
func (fieldSettings) DisplayName() string       { return "Fields" }
func (fieldSettings) Meta() setting.SettingMeta { return setting.SettingMeta{} }
func (fieldSettings) Defaults() map[string]any {
	day := time.Date(2026, 10, 30, 9, 0, 0, 0, time.Local)
	return map[string]any{"Name": "New", "count": 3, "score": 2, "ratio": 1.5, "size": 2, "tagged": "yes", "opens": day, "starts": day, "day": day}
}

// formValues is what the admin sends for an untouched form.
func formValues(out map[string]any) map[string]string {
	vals := map[string]string{}
	for _, raw := range out["fields"].([]any) {
		f := raw.(map[string]any)
		v, _ := f["value"].(string)
		switch f["kind"] {
		case "checkbox":
			v = ""
			if f["checked"] == true {
				v = "1"
			}
		case "select":
			for _, o := range f["options"].([]any) {
				if option := o.(map[string]any); option["selected"] == true {
					v = option["value"].(string)
				}
			}
		}
		vals[f["name"].(string)] = v
	}
	return vals
}

const fieldSettingsURL = "/admin/api/settings/field_settings"

// saveFields changes some values of the settings form, saves it and returns the row.
func saveFields(t *testing.T, env *testEnv, changes map[string]string) fieldSettings {
	t.Helper()
	w, out := doJSON(t, env, "GET", fieldSettingsURL, env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("load the form: %d %s", w.Code, w.Body)
	}
	vals := formValues(out)
	for name, v := range changes {
		if _, offered := vals[name]; !offered {
			t.Fatalf("the form has no field %q: %v", name, vals)
		}
		vals[name] = v
	}
	if w, _ := doJSON(t, env, "PUT", fieldSettingsURL, env.admin, vals); w.Code != http.StatusOK {
		t.Fatalf("save the form: %d %s", w.Code, w.Body)
	}
	return storedFields(t, env)
}

func storedFields(t *testing.T, env *testEnv) fieldSettings {
	t.Helper()
	var row fieldSettings
	if err := env.db.First(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

func TestPageSaveKeepsHiddenFields(t *testing.T) {
	env := newEnv(t)
	formOf(t, env, "panels.HidingPage", "hiding")
	source, table := "imported", page.ExtrasTableName("panels.HidingPage")
	if err := env.db.Table(table).Where("1 = 1").Updates(map[string]any{"rank": 7, "source": source}).Error; err != nil {
		t.Fatal(err)
	}
	var id uint
	env.db.Table("gotail_pages").Where("slug = ?", "hiding").Select("id").Scan(&id)

	url := fmt.Sprintf("/admin/api/pages/%d", id)
	_, out := doJSON(t, env, "GET", url, env.admin, nil)
	vals := formValues(out)
	vals["headline"] = "Edited"
	if w, _ := doJSON(t, env, "PUT", url, env.admin, vals); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var row struct {
		Headline string
		Rank     int
		Source   *string
	}
	env.db.Table(table).Scan(&row)
	if row.Headline != "Edited" || row.Rank != 7 || row.Source == nil || *row.Source != source {
		t.Errorf("stored %+v, want the new headline and the hidden values", row)
	}
}

func TestSettingSaveKeepsMissingFields(t *testing.T) {
	env := newEnv(t)
	saveFields(t, env, map[string]string{"count": "12", "tagged": "kept"})
	if w, _ := doJSON(t, env, "PUT", fieldSettingsURL, env.admin, map[string]string{"Name": "Only this"}); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	row := storedFields(t, env)
	if row.Name != "Only this" || row.Count == nil || *row.Count != 12 || row.Tagged == nil || *row.Tagged != "kept" {
		t.Errorf("stored %+v, want the other fields kept", row)
	}
}

func TestFormDefaults(t *testing.T) {
	env := newEnv(t)
	row := saveFields(t, env, nil)
	if row.Name != "New" || *row.Tagged != "yes" || *row.Count != 3 || *row.Score != 2 || row.Ratio != 1.5 || row.Size != 2 {
		t.Errorf("stored %+v, want the declared defaults", row)
	}
	if row.Ends != nil || row.Closes != nil {
		t.Errorf("stored %v and %v for the empty times, want nil", row.Ends, row.Closes)
	}
}

func TestFormOffersOnlyFieldsItCanEdit(t *testing.T) {
	env := newEnv(t)
	_, out := doJSON(t, env, "GET", fieldSettingsURL, env.admin, nil)
	vals := formValues(out)
	for _, name := range []string{"labels", "tour", "scratch", "tagged,omitempty"} {
		if v, offered := vals[name]; offered {
			t.Errorf("the form offers %q with the value %q", name, v)
		}
	}
	now := time.Now()
	env.db.Create(&fieldSettings{Name: "x", Labels: []string{"a"}, Size: 1, Opens: now, Starts: now, Day: now})
	if row := saveFields(t, env, nil); len(row.Labels) != 1 {
		t.Errorf("labels = %v after a save, want them kept", row.Labels)
	}
}

func TestAStructWithItemsIsNoListOfBlocks(t *testing.T) {
	env := newEnv(t)
	now, harbour := time.Now(), tour{Title: "Harbour", Items: []stop{{"Pier"}}}
	env.db.Create(&fieldSettings{Name: "x", Tour: harbour, Size: 1, Opens: now, Starts: now, Day: now})
	body := map[string]string{"Name": "y", "tour": `{"items":[{"name":"Pier"}]}`} // what is left of it as a list of blocks
	if w, _ := doJSON(t, env, "PUT", fieldSettingsURL, env.admin, body); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if row := storedFields(t, env); row.Name != "y" || !reflect.DeepEqual(row.Tour, harbour) {
		t.Errorf("stored %+v, want the tour as it was", row)
	}
}

func TestPointerFieldsCanBeSetAndCleared(t *testing.T) {
	env := newEnv(t)
	row := saveFields(t, env, map[string]string{
		"tagged": "a", "count": "0", "score": "4.25", "active": "1", "ends": "2026-03-14T09:30:00", "closes": "18:15", "day": "2026-03-14",
	})
	if *row.Tagged != "a" || row.Count == nil || *row.Count != 0 || *row.Score != 4.25 || !*row.Active {
		t.Errorf("stored %+v", row)
	}
	if !row.Ends.Equal(time.Date(2026, 3, 14, 9, 30, 0, 0, time.Local)) || row.Ends.Format("15:04") != "09:30" {
		t.Errorf("ends = %v, want 09:30 on the server's clock", row.Ends)
	}
	if day, closes := row.Day.Format("2006-01-02"), row.Closes.Format("15:04"); day != "2026-03-14" || closes != "18:15" {
		t.Errorf("day = %s and closes = %s", day, closes)
	}
	_, out := doJSON(t, env, "GET", fieldSettingsURL, env.admin, nil)
	if vals := formValues(out); vals["closes"] != "18:15" || vals["count"] != "0" || vals["day"] != "2026-03-14" || vals["ends"] != "2026-03-14T09:30:00" {
		t.Errorf("the form shows %v", vals)
	}
	row = saveFields(t, env, map[string]string{"tagged": "", "count": "", "score": "", "active": "", "ends": "", "closes": ""})
	if row.Tagged != nil || row.Count != nil || row.Score != nil || row.Ends != nil || row.Closes != nil {
		t.Errorf("stored %+v after clearing, want nil", row)
	}
	if row.Active == nil || *row.Active {
		t.Errorf("active = %v after unticking, want false", row.Active)
	}
}

func TestANumberThatHasANameIsANumberInTheForm(t *testing.T) {
	env := newEnv(t)
	if row := saveFields(t, env, map[string]string{"month": "5", "length": "90"}); row.Month != time.May || row.Length == nil || *row.Length != 90 {
		t.Errorf("stored %v and %v", row.Month, row.Length)
	}
	_, out := doJSON(t, env, "GET", fieldSettingsURL, env.admin, nil)
	if vals := formValues(out); vals["month"] != "5" || vals["length"] != "90" {
		t.Errorf("the form shows %q and %q", vals["month"], vals["length"])
	}
	if row := saveFields(t, env, nil); row.Month != time.May {
		t.Errorf("a save of the form as it is makes %v of it", row.Month)
	}
}

func TestFormRefusesValuesThatDoNotFit(t *testing.T) {
	env := newEnv(t)
	saveFields(t, env, map[string]string{"small": "127", "size": "5"})
	for _, c := range []struct{ name, value, want string }{
		{"Name", "", "Name is required."},
		{"small", "300", "Small must be at most 127."},
		{"size", "256", "Size must be at most 5."},
		{"count", "9223372036854775808", "Count must be at most 9223372036854775807."},
		{"count", "99999999999999999999", "Count must be at most 9223372036854775807."},
		{"count", "-99999999999999999999", "Count must be at least -9223372036854775808."},
		{"size", "0", "Size must be at least 1."},
		{"size", "", "Size is required."},
		{"size", "-1", "Size must be at least 1."},
		{"small", "1.5", "Small must be a whole number."},
		{"ratio", "NaN", "Ratio must be a number."},
		{"starts", "tomorrow", "Starts must be a date and time."},
		{"day", "", "Day is required."},
	} {
		w, out := doJSON(t, env, "PUT", fieldSettingsURL, env.admin, map[string]string{c.name: c.value})
		if w.Code != http.StatusBadRequest || out["error"] != c.want || fmt.Sprint(out["fields"]) != "["+c.name+"]" {
			t.Errorf("%s = %q answered %d %s, want %q", c.name, c.value, w.Code, strings.TrimSpace(w.Body.String()), c.want)
		}
	}
	if row := storedFields(t, env); row.Small != 127 || row.Size != 5 {
		t.Errorf("a refused value was stored: %+v", row)
	}
}

func TestADraftMayLackANumberThatCannotBe0(t *testing.T) {
	env := newEnv(t)
	values := map[string]string{"title": "Soup", "slug": "soup"}
	id := ask(t, env, "POST", "/admin/api/pages", map[string]string{"parent": fmt.Sprint(homePageID(t, env)), "content_type": "test.RecipePage", "title": "Soup", "slug": "soup"})["id"]
	path := fmt.Sprintf("/admin/api/pages/%v", id)
	servings := func() any { return fieldByName(t, ask(t, env, "GET", path, nil), "servings")["value"] }
	if got := servings(); got != nil {
		t.Errorf("a new page is for %v", got)
	}
	values["servings"] = ""
	ask(t, env, "PUT", path, values)
	if w, out := doJSON(t, env, "POST", path+"/publish", env.admin, nil); w.Code != http.StatusBadRequest || out["error"] != "Servings is required." {
		t.Errorf("publishing it: %d %v", w.Code, out)
	}
	values["servings"] = "4"
	ask(t, env, "PUT", path, values)
	ask(t, env, "POST", path+"/publish", nil)
	created := revisionsOf(t, env, path)
	ask(t, env, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, created[len(created)-1]["id"]), nil)
	if got := servings(); got != nil {
		t.Errorf("the first version was for %v", got)
	}
}

// A database may return times in the server's own zone.
func TestTimesKeepTheirValueInAnyZone(t *testing.T) {
	env := newEnv(t)
	east := time.FixedZone("east", 5*3600)
	ends := time.Date(2026, 3, 14, 2, 0, 0, 123456000, east)
	env.db.Create(&fieldSettings{Name: "x", Size: 1, Opens: ends, Starts: ends, Day: ends, Ends: &ends})
	row := saveFields(t, env, nil)
	if !row.Starts.Equal(ends) || !row.Ends.Equal(ends) {
		t.Errorf("a save moved %v to %v and %v", ends.UTC(), row.Starts.UTC(), row.Ends.UTC())
	}
}

func TestMidnightIsATime(t *testing.T) {
	env := newEnv(t)
	saveFields(t, env, map[string]string{"opens": "00:00"})
	_, out := doJSON(t, env, "GET", fieldSettingsURL, env.admin, nil)
	if got := formValues(out)["opens"]; got != "00:00" {
		t.Errorf("opens = %q after saving 00:00", got)
	}
}

func TestFieldsOfAnEmbeddedStruct(t *testing.T) {
	env := newEnv(t)
	row := saveFields(t, env, map[string]string{"note": "hello"})
	if row.Note == nil || *row.Note != "hello" {
		t.Errorf("stored %+v", row)
	}
	_, out := doJSON(t, env, "GET", fieldSettingsURL, env.admin, nil)
	if f := fieldByName(t, out, "note"); f["label"] != "Shared note" || f["value"] != "hello" {
		t.Errorf("the form has %v", f)
	}
}

type letter struct {
	ID      uint      `gorm:"primaryKey"`
	Text    string    `json:"text"`
	Arrived time.Time `json:"arrived" gorm:"autoCreateTime"`
	Touched time.Time `json:"touched" gorm:"autoUpdateTime"`
	Opened  time.Time `json:"opened" gorm:"default:CURRENT_TIMESTAMP"`
}

func (letter) TableName() string    { return "test_letters" }
func (letter) DisplayName() string  { return "Letters" }
func (letter) ListFields() []string { return []string{"Text", "arrived"} }

type poster struct {
	ID       uint                 `gorm:"primaryKey"`
	Text     string               `json:"text"`
	Note     *string              `json:"note"`
	Copies   int                  `json:"copies"`
	Price    *float64             `json:"price"`
	Picture  media.ImageRef       `json:"picture"`
	Back     *media.ImageRef      `json:"back"`
	File     media.DocumentRef    `json:"file"`
	Contract *media.DocumentRef   `json:"contract"`
	By       snippet.Ref[author]  `json:"by"`
	With     *snippet.Ref[author] `json:"with"`
	Sold     bool                 `json:"sold"`
}

func (poster) TableName() string   { return "test_posters" }
func (poster) DisplayName() string { return "Posters" }

func TestAPointerMakesAFieldOptional(t *testing.T) {
	env := newEnv(t)
	const url = "/admin/api/snippets/test_posters"
	_, form := doJSON(t, env, "GET", url+"/new", env.admin, nil)
	var required []string
	for _, raw := range form["fields"].([]any) {
		if f := raw.(map[string]any); f["required"] == true {
			required = append(required, f["name"].(string))
		}
	}
	if fmt.Sprint(required) != "[text copies picture file by]" {
		t.Errorf("the form asks for %v", required)
	}

	values := map[string]string{"text": "Ferry", "copies": "0", "picture": "1", "file": "2", "by": "3"}
	for name, want := range map[string]string{"text": "Text is required.", "copies": "Copies is required.", "picture": "Picture is required.", "file": "File is required.", "by": "By is required."} {
		for _, empty := range []string{"", "0"} {
			if name == "text" && empty == "0" || name == "copies" && empty == "0" {
				continue
			}
			sent := maps.Clone(values)
			sent[name] = empty
			if w, out := doJSON(t, env, "POST", url, env.admin, sent); w.Code != http.StatusBadRequest || out["error"] != want || fmt.Sprint(out["fields"]) != "["+name+"]" {
				t.Errorf("%s = %q: %d %v, want %q", name, empty, w.Code, out, want)
			}
		}
	}
	if _, out := doJSON(t, env, "POST", url, env.admin, map[string]string{"copies": "0", "picture": "1"}); out["error"] != "Text, File and By are required." || fmt.Sprint(out["fields"]) != "[text file by]" {
		t.Errorf("with three fields empty: %v", out)
	}
	if w, _ := doJSON(t, env, "POST", url, env.admin, values); w.Code != http.StatusCreated {
		t.Fatalf("a poster with all that has to be there: %d %s", w.Code, w.Body)
	}
	var row poster
	if err := env.db.First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Note != nil || row.Price != nil || row.Back != nil || row.Contract != nil || row.With != nil || row.Copies != 0 || row.Picture != 1 {
		t.Errorf("stored %+v", row)
	}
	values["back"], values["with"] = "4", "5"
	if w, _ := doJSON(t, env, "PUT", url+"/1", env.admin, values); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	values["back"], values["with"] = "0", ""
	if w, _ := doJSON(t, env, "PUT", url+"/1", env.admin, values); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	if row = (poster{}); env.db.First(&row).Error != nil || row.Back != nil || row.With != nil {
		t.Errorf("after clearing them the optional ones are %v and %v, want nil", row.Back, row.With)
	}
}

func TestTimesThatFillThemselvesIn(t *testing.T) {
	env := newEnv(t)
	const url = "/admin/api/snippets/test_letters"
	required := func(path string) map[string]any {
		out := map[string]any{}
		_, form := doJSON(t, env, "GET", path, env.admin, nil)
		for _, raw := range form["fields"].([]any) {
			f := raw.(map[string]any)
			out[f["name"].(string)] = f["required"]
		}
		return out
	}
	if got := required(url + "/new"); fmt.Sprint(got) != "map[opened:<nil> text:true]" {
		t.Errorf("a new letter asks for %v", got)
	}
	if w, _ := doJSON(t, env, "POST", url, env.admin, map[string]string{"text": "Ahoy", "opened": ""}); w.Code != http.StatusCreated {
		t.Fatalf("a letter without times: %d %s", w.Code, w.Body)
	}
	var row letter
	env.db.First(&row)
	for name, at := range map[string]time.Time{"arrived": row.Arrived, "touched": row.Touched, "opened": row.Opened} {
		if since := time.Since(at); since < -time.Minute || since > 24*time.Hour {
			t.Errorf("%s = %v", name, at)
		}
	}
	if got := required(url + "/1"); fmt.Sprint(got) != "map[opened:true text:true]" {
		t.Errorf("a stored letter asks for %v", got)
	}
	if w, out := doJSON(t, env, "PUT", url+"/1", env.admin, map[string]string{"text": "Ahoy", "opened": ""}); out["error"] != "Opened is required." {
		t.Errorf("a stored time was emptied: %d %v", w.Code, out)
	}
	if w, _ := doJSON(t, env, "GET", url, env.admin, nil); !strings.Contains(w.Body.String(), row.Arrived.Local().Format("2006-01-02 15:04")) {
		t.Errorf("the list does not show when it arrived: %s", w.Body)
	}
}
