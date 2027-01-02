package tests

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

type (
	// hall is a plain table of the project, which the admin does not know.
	hall struct {
		ID   uint
		Name string
	}
	// recital has keys with a pointer, without one, and with a name that only the tag knows. No recital is without a foyer, so an editor has to
	// say which one. And an editor can choose the singer.
	recital struct {
		page.BasePage
		Summary  string               `json:"summary"`
		RoomID   *uint                `json:"room_id"`
		Room     *hall                `json:"-"`
		FoyerID  uint                 `json:"foyer_id"`
		Foyer    hall                 `json:"-"`
		Spare    *uint                `json:"spare"`
		Reserve  *hall                `json:"-" gorm:"foreignKey:Spare"`
		SingerID *snippet.Ref[singer] `json:"singer_id"`
		Singer   *singer              `json:"-"`
		SeatsID  *uint                `json:"seats_id"` // which is no key
	}
	singer struct {
		ID     uint
		Name   string `json:"name"`
		RoomID *uint  `json:"room_id"`
		Room   *hall  `json:"-"`
		Spare  uint   `json:"spare"`
		Home   hall   `json:"-" gorm:"foreignKey:Spare"`
	}
	// matinee names one of its keys itself.
	matinee struct {
		page.BasePage
		RoomID  *uint `json:"room_id"`
		Room    *hall `json:"-"`
		FoyerID *uint `json:"foyer_id"`
		Foyer   *hall `json:"-"`
	}
	usher struct {
		ID     uint
		Name   string `json:"name"`
		RoomID *uint  `json:"room_id"`
		Room   *hall  `json:"-"`
		Spare  *uint  `json:"spare"`
		Home   *hall  `json:"-" gorm:"foreignKey:Spare"`
	}
	// InHall is for everything else that has a form.
	InHall struct {
		HallID *uint `json:"hall_id"`
		Hall   *hall `json:"-"`
		Floor  *int  `json:"floor"`
	}
	hallRules struct {
		ID uint
		InHall
	}
	// placard hangs in the second hall, unless code says more.
	placard struct {
		ID      uint
		Name    string `json:"name"`
		IsLarge bool   `json:"is_large" gorm:"default:true"`
		RoomID  *uint  `json:"room_id" gorm:"default:2"`
		Room    *hall  `json:"-"`
		Spare   *uint  `json:"spare" gorm:"default:3"`
		Home    *hall  `json:"-" gorm:"foreignKey:Spare"`
	}
	hallKeeper struct {
		auth.User
		InHall
	}
	hallPicture struct {
		media.Image
		InHall
	}
	hallPlan struct {
		media.Document
		InHall
	}
)

func (recital) ContentType() string   { return "tests.Recital" }
func (recital) TemplatePath() string  { return "templates/recital.html" }
func (matinee) ContentType() string   { return "tests.Matinee" }
func (matinee) TemplatePath() string  { return "templates/recital.html" }
func (singer) TableName() string      { return "singers" }
func (singer) DisplayName() string    { return "Singers" }
func (usher) TableName() string       { return "ushers" }
func (usher) DisplayName() string     { return "Ushers" }
func (placard) TableName() string     { return "placards" }
func (placard) DisplayName() string   { return "Placards" }
func (hallRules) TableName() string   { return "hall_rules" }
func (hallRules) DisplayName() string { return "Rules" }

func (matinee) EditFields() []page.FieldGroup {
	return []page.FieldGroup{{Fields: []string{"title", "RoomID"}}}
}
func (usher) ListFields() []string { return []string{"Name", "RoomID", "spare"} }
func (usher) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Fields: []string{"name", "room_id"}}}
}

// hallEnv is a project with three halls.
func hallEnv(t *testing.T) (env *testEnv, db *gorm.DB) {
	t.Helper()
	t.Chdir(t.TempDir())
	snippet.ResetSnippets()
	setting.ResetSettings()
	t.Cleanup(snippet.ResetSnippets)
	t.Cleanup(setting.ResetSettings)
	snippet.RegisterSnippet(&singer{})
	snippet.RegisterSnippet(&usher{})
	snippet.RegisterSnippet(&placard{})
	setting.RegisterSetting(&hallRules{})
	cfg := gotail.Config{DB: testutil.NewTestDB(t, &hall{}), SecretKey: testutil.SecretKey, AuthUserModel: &hallKeeper{}, ImageModel: &hallPicture{}, DocumentModel: &hallPlan{}}
	ok(t, cfg.DB.Create(&[]hall{{Name: "One"}, {Name: "Two"}, {Name: "Three"}}).Error)
	p := startProject(t, cfg, map[string]string{"recital.html": "{{.Title}}"}, &section{}, &recital{}, &matinee{})
	if _, err := newSuperuser(p, "admin@test.dev", "pw-admin", "Ed", "Itor"); err != nil {
		t.Fatal(err)
	}
	return &testEnv{app: p.App, cookie: signIn(t, p.App, "admin@test.dev", "pw-admin")}, p.DB()
}

// inForm are the names of the fields that an editor sees at path, without those of every page.
func inForm(t *testing.T, env *testEnv, path string) string {
	t.Helper()
	var names []string
	for _, f := range env.must(t, "GET", path, "")["fields"].([]any) {
		names = append(names, f.(map[string]any)["name"].(string))
	}
	if i := slices.Index(names, "slug"); i >= 0 {
		names = names[:i]
	}
	return strings.Join(names, " ")
}

func TestTheKeyOfARelationIsNotInTheFormOfAPage(t *testing.T) {
	env, db := hallEnv(t)
	ada := testutil.Stored(t, db, singer{Name: "Ada", Spare: 1})
	r := testutil.Stored(t, db, recital{BasePage: page.BasePage{Title: "Songs"}, Summary: "first", RoomID: new(uint(1)), FoyerID: 2, Spare: new(uint(3))})
	path := fmt.Sprint("pages/", r.ID)
	if got := inForm(t, env, path); got != "title summary foyer_id singer_id seats_id" {
		t.Errorf("an editor sees %s", got)
	}
	has := func(when string, id any, want string) {
		t.Helper()
		var is recital
		ok(t, db.Preload("Room").Preload("Foyer").Preload("Reserve").First(&is, id).Error)
		if got := fmt.Sprint(is.Summary, " ", is.Room, " ", is.Foyer, " ", is.Reserve); got != want {
			t.Errorf("%s it has %s, want %s", when, got, want)
		}
	}
	save := func(summary string) {
		t.Helper()
		env.must(t, "PUT", path, fmt.Sprintf(`{"title":"Songs","slug":"songs","summary":%q,"singer_id":"%d","seats_id":"40","room_id":"999","foyer_id":"2","spare":"999"}`, summary, ada.ID))
	}
	save("second")
	has("saved", r.ID, "second &{1 One} {2 Two} &{3 Three}")
	env.must(t, "POST", path+"/publish", "")
	has("published", r.ID, "second &{1 One} {2 Two} &{3 Three}")

	ok(t, db.Model(&recital{}).Where("id = ?", r.ID).Updates(map[string]any{"room_id": 2, "spare": nil}).Error)
	save("third")
	versions := env.must(t, "GET", path+"/revisions", "")["rows"].([]any)
	first := fmt.Sprint(versions[len(versions)-1].(map[string]any)["id"])
	if changes := fmt.Sprint(env.must(t, "GET", path+"/revisions/diff?from="+first+"&to=current", "")["changes"]); changes != "[map[label:Summary new:third old:second status:changed]]" {
		t.Errorf("between the versions, this has changed: %s", changes)
	}
	env.must(t, "POST", path+"/revisions/"+first+"/restore", "")
	env.must(t, "POST", path+"/publish", "")
	has("restored", r.ID, "second &{2 Two} {2 Two} <nil>")
	copied := env.must(t, "POST", path+"/duplicate", "")["id"]
	has("copied", copied, "second &{2 Two} {2 Two} <nil>")
	has("afterwards", r.ID, "second &{2 Two} {2 Two} <nil>")
}

func TestTheKeyOfARelationIsNotInTheFormOfASnippet(t *testing.T) {
	env, db := hallEnv(t)
	s := testutil.Stored(t, db, singer{Name: "Ada", RoomID: new(uint(1)), Spare: 3})
	path := fmt.Sprint("snippets/singers/", s.ID)
	for _, at := range []string{path, "snippets/singers/new"} {
		if got := inForm(t, env, at); got != "name spare" {
			t.Errorf("at %s an editor sees %s", at, got)
		}
	}
	has := func(when, want string) {
		t.Helper()
		var is singer
		ok(t, db.Preload("Room").Preload("Home").First(&is, s.ID).Error)
		if got := fmt.Sprint(is.Name, " ", is.Room, " ", is.Home); got != want {
			t.Errorf("%s it has %s, want %s", when, got, want)
		}
	}
	env.must(t, "POST", "snippets/singers", `{"name":"Dora","spare":"2"}`)
	env.must(t, "PUT", path, `{"name":"Bo","room_id":"999","spare":"3"}`)
	has("saved", "Bo &{1 One} {3 Three}")
	env.must(t, "PUT", path, `{"name":"Cleo"}`)
	first := env.must(t, "GET", path+"/revisions", "")["rows"].([]any)[1].(map[string]any)["id"]
	ok(t, db.Model(&singer{}).Where("id = ?", s.ID).Update("room_id", 2).Error)
	env.must(t, "POST", fmt.Sprintf("%s/revisions/%v/restore", path, first), "")
	has("restored", "Bo &{2 Two} {3 Three}")
}

func TestANewEntryHasTheDefaultOfAKey(t *testing.T) {
	env, db := hallEnv(t)
	path := fmt.Sprint("snippets/placards/", env.must(t, "POST", "snippets/placards", `{"name":"Songs","is_large":""}`)["id"])
	has := func(want string) {
		t.Helper()
		var is placard
		ok(t, db.Preload("Room").Preload("Home").First(&is).Error)
		if got := fmt.Sprint(is.Name, " ", is.IsLarge, " ", is.Room, " ", is.Home); got != want {
			t.Errorf("it has %s, want %s", got, want)
		}
	}
	has("Songs false &{2 Two} &{3 Three}")
	ok(t, db.Model(&placard{}).Where("1 = 1").Updates(map[string]any{"room_id": 1, "spare": nil}).Error)
	env.must(t, "PUT", path, `{"name":"Dances","is_large":""}`)
	has("Dances false &{1 One} <nil>")
}

func TestAProjectCanAskForTheKeyOfARelation(t *testing.T) {
	env, db := hallEnv(t)
	m := testutil.Stored(t, db, matinee{BasePage: page.BasePage{Title: "Songs"}, FoyerID: new(uint(3))})
	path := fmt.Sprint("pages/", m.ID)
	if got := inForm(t, env, path); got != "title room_id" {
		t.Errorf("an editor of a page sees %s", got)
	}
	env.must(t, "PUT", path, `{"title":"Songs","slug":"songs","room_id":"2","foyer_id":"1"}`)
	ok(t, db.First(m, m.ID).Error)
	if *m.RoomID != 2 || *m.FoyerID != 3 {
		t.Errorf("the page has %d and %d", *m.RoomID, *m.FoyerID)
	}
	u := testutil.Stored(t, db, usher{Name: "Ada", RoomID: new(uint(1)), Spare: new(uint(3))})
	path = fmt.Sprint("snippets/ushers/", u.ID)
	if got := inForm(t, env, path); got != "name room_id" {
		t.Errorf("an editor of a snippet sees %s", got)
	}
	env.must(t, "PUT", path, `{"name":"Ada","room_id":"2","spare":"1"}`)
	ok(t, db.First(u, u.ID).Error)
	if *u.RoomID != 2 || *u.Spare != 3 {
		t.Errorf("the snippet has %d and %d", *u.RoomID, *u.Spare)
	}
	if rows := fmt.Sprint(env.must(t, "GET", "snippets/ushers", "")["rows"]); !strings.Contains(rows, "cells:[Ada 2 3]") {
		t.Errorf("the list shows %s", rows)
	}
}

func TestTheKeyOfARelationIsInNoOtherForm(t *testing.T) {
	env, db := hallEnv(t)
	testutil.Stored(t, db, hallPicture{Image: media.Image{Title: "Stage", File: "stage.png"}})
	testutil.Stored(t, db, hallPlan{Document: media.Document{Title: "Plan", File: "plan.pdf"}})
	for _, path := range []string{"settings/hall_rules", "users/1", "media/1", "documents/1"} {
		if got := inForm(t, env, path); strings.Contains(got, "hall_id") || !strings.HasSuffix(got, "floor") {
			t.Errorf("at %s an editor sees %s", path, got)
		}
	}
}
