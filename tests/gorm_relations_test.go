package tests

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/rbac"
	"gotail.org/core/redirect"
	"gotail.org/internal/testutil"
)

// clubber is an account that belongs to a club.
type clubber struct {
	auth.User
	Visits  int      `json:"visits"`
	ClubID  *uint    `json:"club_id"`
	Parrots []parrot `json:"-"`
}

type parrot struct {
	ID        uint
	Name      string
	ClubberID uint
}

// essay is a page that an account has written.
type essay struct {
	page.BasePage
	Summary string    `json:"summary"`
	Version int       `json:"version"`
	ClubID  *uint     `json:"club_id"`
	ByID    *uint     `json:"by_id"`
	By      *clubber  `json:"-"`
	Notes   []endnote `json:"-" gorm:"foreignKey:EssayID"`
}

type endnote struct {
	ID      uint
	Text    string
	EssayID uint
}

func (essay) ContentType() string  { return "tests.Essay" }
func (essay) TemplatePath() string { return "templates/essay.html" }

// club and reaction are plain tables of the project, which lead to those of GoTail.
type club struct {
	ID      uint
	Name    string
	OwnerID *uint
	Owner   *clubber  `gorm:"foreignKey:OwnerID"`
	Members []clubber `gorm:"foreignKey:ClubID;constraint:-"`
	Friends []clubber `gorm:"many2many:club_friends"`
	Essays  []essay   `gorm:"foreignKey:ClubID;constraint:-"`
}

type reaction struct {
	ID     uint
	Text   string
	PageID uint
	Page   *page.BasePage
	SiteID *uint
	Site   *page.Site
}

func relationsProject(t *testing.T) *gorm.DB {
	t.Helper()
	t.Chdir(t.TempDir())
	cfg := gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey, AuthUserModel: &clubber{}}
	db := startProject(t, cfg, map[string]string{"essay.html": "{{.Title}}"}, &essay{}).DB()
	ok(t, db.AutoMigrate(&club{}, &reaction{}, &parrot{}))
	return db
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Error(err)
	}
}

func newClubber(email string) *clubber {
	return &clubber{User: auth.User{Email: email, Password: "a long password", IsActive: true}}
}

// signals counts those about accounts from now on.
func signals(t *testing.T) (before, after *int) {
	before, after = new(int), new(int)
	t.Cleanup(hooks.Reset)
	hooks.BeforeSave(func(context.Context, *clubber) error { *before++; return nil })
	hooks.AfterSave(func(context.Context, *clubber) error { *after++; return nil })
	return before, after
}

func TestWhatRefersToAnAccountIsSavedWithIt(t *testing.T) {
	db := relationsProject(t)
	ada, bo := newClubber("ada@example.com"), newClubber("bo@example.com")
	ok(t, db.Create(&[]*clubber{ada, bo}).Error)
	ok(t, db.Create(&essay{BasePage: page.BasePage{Title: "One"}, ByID: &ada.ID}).Error)
	before, after := signals(t)

	var e essay
	ok(t, db.Preload("By").First(&e, "title = ?", "One").Error)
	e.Summary = "changed"
	ok(t, db.Save(&e).Error)
	ok(t, db.Create(&club{Name: "By the whole account", Owner: ada}).Error)
	ok(t, db.Create(&club{Name: "By its ID", Owner: &clubber{User: auth.User{ID: bo.ID}}, Friends: []clubber{{User: auth.User{ID: ada.ID}}}}).Error)
	var clubs []club
	ok(t, db.Preload("Owner", func(db *gorm.DB) *gorm.DB { return db.Select("id", "first_name") }).Preload("Friends").Order("id").Find(&clubs).Error)
	for i := range clubs {
		clubs[i].Name += "!"
	}
	ok(t, db.Save(&clubs).Error)
	ok(t, db.Model(&clubs[1]).Association("Friends").Append(bo))

	if ok(t, db.First(&e, e.ID).Error); e.Summary != "changed" {
		t.Errorf("the summary is %q", e.Summary)
	}
	var names []string
	ok(t, db.Model(&club{}).Order("id").Pluck("name", &names).Error)
	if want := []string{"By the whole account!", "By its ID!"}; !slices.Equal(names, want) {
		t.Errorf("the clubs are %q", names)
	}
	if n := db.Model(&clubs[1]).Association("Friends").Count(); n != 2 {
		t.Errorf("%d friends, want 2", n)
	}
	var people []clubber
	ok(t, db.Order("id").Find(&people).Error)
	if len(people) != 2 || people[0].Email != "ada@example.com" || people[1].Email != "bo@example.com" {
		t.Errorf("the accounts are %+v", people)
	}
	if *before != 0 || *after != 0 {
		t.Errorf("nobody has changed an account, and there were %d and %d signals", *before, *after)
	}
}

func TestAnAccountJoinsAList(t *testing.T) {
	db := relationsProject(t)
	ada, bo := newClubber("ada@example.com"), newClubber("bo@example.com")
	ok(t, db.Create(&[]*clubber{ada, bo}).Error)
	before, after := signals(t)

	c := club{Name: "Sailing", Members: []clubber{*ada, *newClubber("cy@example.com")}}
	ok(t, db.Create(&c).Error)
	if *before != 2 || *after != 2 {
		t.Errorf("one account has joined and one is new: %d and %d signals, want 2", *before, *after)
	}
	var read club
	ok(t, db.Preload("Members").First(&read, c.ID).Error)
	read.Name = "Rowing"
	ok(t, db.Save(&read).Error)
	if *before != 2 || *after != 2 {
		t.Errorf("only the name of the club has changed: %d and %d signals, want still 2", *before, *after)
	}
	ok(t, db.Model(&read).Association("Members").Append(bo))
	var emails []string
	ok(t, db.Model(&clubber{}).Where("club_id = ?", c.ID).Order("email").Pluck("email", &emails).Error)
	if want := []string{"ada@example.com", "bo@example.com", "cy@example.com"}; !slices.Equal(emails, want) {
		t.Errorf("the members are %q", emails)
	}
	ok(t, db.Model(&read).Association("Members").Replace(bo))
	if n := db.Model(&read).Association("Members").Count(); n != 1 {
		t.Errorf("%d members, want 1", n)
	}
	if ok(t, db.First(&read, c.ID).Error); read.Name != "Rowing" {
		t.Errorf("the club is called %q", read.Name)
	}
}

func TestARowLeadsToAPageOfAnyType(t *testing.T) {
	db := relationsProject(t)
	e := essay{BasePage: page.BasePage{Title: "One"}, Summary: "as it was"}
	ok(t, db.Create(&e).Error)
	var site page.Site
	ok(t, db.First(&site).Error)
	r := reaction{Text: "new", Page: e.GetBasePage(), Site: &site}
	ok(t, db.Create(&r).Error)
	r = reaction{}
	ok(t, db.Preload("Page").Preload("Site").First(&r).Error)
	r.Text = "changed"
	ok(t, db.Save(&r).Error)
	ok(t, db.Save(&[]reaction{r}).Error)
	ok(t, db.Model(&r).Update("text", "changed again").Error)
	r = reaction{}
	if ok(t, db.Joins("Page").First(&r).Error); r.Text != "changed again" || r.Page == nil || r.Page.Title != "One" {
		t.Errorf("stored is %+v", r)
	}
	if err := db.Create(&reaction{Page: &page.BasePage{Title: "Two"}}).Error; err == nil {
		t.Error("a page without a type was created")
	}
}

func TestTheDatabaseCalculatesAValueOfAnAccount(t *testing.T) {
	db := relationsProject(t)
	ada := newClubber("ada@example.com")
	ok(t, db.Create(ada).Error)
	ok(t, db.Create(&essay{BasePage: page.BasePage{Title: "Marsh"}}).Error)
	_, after := signals(t)
	for range 3 {
		ok(t, db.Model(&clubber{}).Where("email = ?", ada.Email).Update("visits", gorm.Expr("visits + ?", 1)).Error)
	}
	ok(t, db.Model(ada).Updates(map[string]any{"visits": gorm.Expr("visits * 2"), "first_name": "Ada"}).Error)
	ok(t, db.Model(ada).Update("last_name", db.Model(&essay{}).Select("title").Where("title = ?", "Marsh")).Error)
	var stored clubber
	ok(t, db.First(&stored, ada.ID).Error)
	if stored.Visits != 6 || stored.FirstName+stored.LastName != "AdaMarsh" || *after != 5 {
		t.Errorf("stored is %+v, and %d signals came", stored, *after)
	}
	if ada.Visits != 6 || ada.FirstName+ada.LastName != "AdaMarsh" {
		t.Errorf("in hand is %+v", ada)
	}
	if err := db.Model(ada).Update("email", gorm.Expr("'no address'")).Error; err == nil {
		t.Error("an account got an address that is none")
	}
	ok(t, db.Model(ada).Update("last_login_at", gorm.Expr("CURRENT_TIMESTAMP")).Error)
	if ok(t, db.First(&stored, ada.ID).Error); stored.LastLoginAt == nil || time.Since(*stored.LastLoginAt).Abs() > time.Minute {
		t.Errorf("the time that the database has calculated is %v", stored.LastLoginAt)
	}
}

// A Create that changes what it is in conflict with works by the ID, as in a Save with a list. By an email it could be the wrong account.
func TestAnUpsertIsAboutTheID(t *testing.T) {
	db := relationsProject(t)
	ada := newClubber("ada@example.com")
	ada.Visits = 1
	ok(t, db.Create(ada).Error)
	people := []clubber{*ada, *newClubber("bo@example.com")}
	people[0].Visits, people[0].UpdatedAt = 7, time.Now().AddDate(-1, 0, 0)
	ok(t, db.Save(&people).Error)
	var stored clubber
	ok(t, db.First(&stored, ada.ID).Error)
	if stored.Visits != 7 || time.Since(stored.UpdatedAt) > time.Minute || stored.CreatedAt.Sub(ada.CreatedAt).Abs() > time.Millisecond {
		t.Errorf("stored is %+v", stored)
	}
	byEmail := clause.OnConflict{Columns: []clause.Column{{Name: "email"}}, DoUpdates: clause.AssignmentColumns([]string{"visits"})}
	again := newClubber("ada@example.com")
	if err := db.Clauses(byEmail).Create(again).Error; err == nil || !strings.Contains(err.Error(), "read that, change it and save it") {
		t.Errorf("an upsert by the email: %v", err)
	}
	if ok(t, db.First(&stored, ada.ID).Error); stored.Visits != 7 || again.ID != 0 {
		t.Errorf("stored is %+v, and the ID of the new one %d", stored, again.ID)
	}
}

func TestAnImportCountsWhatIsNew(t *testing.T) {
	db := relationsProject(t)
	var site page.Site
	ok(t, db.First(&site).Error)
	lists := map[string]func() any{
		"redirects": func() any {
			return &[]redirect.Redirect{{SiteID: site.ID, OldPath: "/a", URL: "/x"}, {SiteID: site.ID, OldPath: "/b", URL: "/x"}}
		},
		"accounts": func() any { return &[]*clubber{newClubber("ada@example.com"), newClubber("bo@example.com")} },
		"pages": func() any {
			return &[]essay{{BasePage: page.BasePage{Title: "A"}}, {BasePage: page.BasePage{Title: "B"}}}
		},
	}
	for name, list := range lists {
		for _, want := range []int64{2, 0} {
			if done := db.Clauses(clause.OnConflict{DoNothing: true}).Create(list()); done.Error != nil || done.RowsAffected != want {
				t.Errorf("%s: %d are new, want %d: %v", name, done.RowsAffected, want, done.Error)
			}
		}
	}
}

func TestCodeCanTellThatAValueIsTaken(t *testing.T) {
	db := relationsProject(t)
	var site page.Site
	ok(t, db.First(&site).Error)
	for name, create := range map[string]func() any{
		"account":  func() any { return newClubber("ada@example.com") },
		"redirect": func() any { return &redirect.Redirect{SiteID: site.ID, OldPath: "/a", URL: "/x"} },
		"group":    func() any { return &rbac.Role{Name: "press", DisplayName: "Press"} },
		"site":     func() any { return &page.Site{Hostname: "example.org", RootPageID: site.RootPageID} },
		"page":     func() any { return &essay{BasePage: page.BasePage{Title: "A", Slug: "a"}} },
	} {
		ok(t, db.Create(create()).Error)
		if err := db.Create(create()).Error; !errors.Is(err, gorm.ErrDuplicatedKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := db.Create(newClubber("nobody")).Error; err == nil || errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Errorf("an address that is none: %v", err)
	}
}

func TestAnUpdateAlsoCountsForTheStructInHand(t *testing.T) {
	db := relationsProject(t)
	press := rbac.Role{Name: "press", DisplayName: "Press", Permissions: []rbac.Perm{rbac.PermAdminAccess, rbac.PermPagePublish}}
	ok(t, db.Create(&press).Error)
	less := []rbac.Perm{rbac.PermAdminAccess}
	ok(t, db.Model(&press).Update("permissions", less).Error)
	press.Description = "Writes"
	ok(t, db.Save(&press).Error)
	var stored rbac.Role
	if ok(t, db.First(&stored, "name = ?", "press").Error); !reflect.DeepEqual(stored.Permissions, less) || stored.Description != "Writes" {
		t.Errorf("stored is %+v", stored)
	}

	ok(t, db.Create(&[]essay{{BasePage: page.BasePage{Title: "A"}}, {BasePage: page.BasePage{Title: "B"}}}).Error)
	var all []essay
	ok(t, db.Find(&all, "title IN ?", []string{"A", "B"}).Error)
	ok(t, db.Model(&all).Update("summary", "new").Error)
	ok(t, db.Save(&all).Error)
	var titles []string
	if ok(t, db.Model(&essay{}).Where("summary = ?", "new").Order("title").Pluck("title", &titles).Error); !slices.Equal(titles, []string{"A", "B"}) {
		t.Errorf("the pages %q have the new summary", titles)
	}
}

func TestASaveWithAConditionLeavesOthersAlone(t *testing.T) {
	db := relationsProject(t)
	e := essay{BasePage: page.BasePage{Title: "One"}, Version: 1}
	ok(t, db.Create(&e).Error)
	first, second := e, e
	first.Summary, first.Version, second.Summary, second.Version = "first", 2, "second", 2
	save := func(e *essay) int64 {
		done := db.Select("*").Where("version = ?", 1).Updates(e)
		ok(t, done.Error)
		return done.RowsAffected
	}
	if a, b := save(&first), save(&second); a != 1 || b != 0 {
		t.Errorf("%d and %d rows, want 1 and 0", a, b)
	}
	if ok(t, db.First(&e, e.ID).Error); e.Summary != "first" {
		t.Errorf("stored is the %s", e.Summary)
	}
}

// GORM writes the new value of an optional field behind the pointer that is there.
func TestAnUpdateChangesAnOptionalField(t *testing.T) {
	db := relationsProject(t)
	ada, bo := newClubber("ada@example.com"), newClubber("bo@example.com")
	ok(t, db.Create(&[]*clubber{ada, bo}).Error)
	pages := []essay{{BasePage: page.BasePage{Title: "A"}, ByID: &ada.ID}, {BasePage: page.BasePage{Title: "B"}, ByID: &ada.ID}, {BasePage: page.BasePage{Title: "Draft"}}}
	pages[0].PublishedAt = new(time.Now())
	ok(t, db.Create(&pages).Error)
	ok(t, db.Model(&essay{}).Where("by_id = ?", ada.ID).Update("by_id", bo.ID).Error)
	var n int64
	if ok(t, db.Model(&essay{}).Where("by_id = ?", bo.ID).Count(&n).Error); n != 2 {
		t.Errorf("%d pages are by Bo, want 2", n)
	}

	var site page.Site
	ok(t, db.First(&site).Error)
	online := redirect.Redirect{SiteID: site.ID, OldPath: "/old", PageID: &pages[0].ID}
	ok(t, db.Create(&online).Error)
	for what, id := range map[string]uint{"a draft": pages[2].ID, "a page that is not there": 999} {
		if db.Model(&redirect.Redirect{}).Where("old_path = ?", "/old").Update("page_id", id).Error == nil || db.Model(&redirect.Redirect{}).Where("1 = 1").Updates(map[string]any{"page_id": id}).Error == nil {
			t.Errorf("a redirect leads to %s", what)
		}
	}
}

func TestABasePageComesBackBelowAnotherPage(t *testing.T) {
	db := relationsProject(t)
	pages := []essay{{BasePage: page.BasePage{Title: "A"}}, {BasePage: page.BasePage{Title: "B"}}}
	ok(t, db.Create(&pages).Error)
	ok(t, db.Delete(&pages[0]).Error)
	ok(t, db.Unscoped().Model(&page.BasePage{}).Where("id = ?", pages[0].ID).Updates(map[string]any{"deleted_at": nil, "parent_id": pages[1].ID}).Error)
	var back essay
	if ok(t, db.First(&back, pages[0].ID).Error); back.ParentID != pages[1].ID {
		t.Errorf("it is below %d, want %d", back.ParentID, pages[1].ID)
	}
}

func TestAPageTypeHasAListOfRows(t *testing.T) {
	db := relationsProject(t)
	columns := func() int {
		all, err := db.Migrator().ColumnTypes("gotail_pages")
		ok(t, err)
		return len(all)
	}
	before := columns()
	for range 2 { // as in main.go, and at the next start once more
		ok(t, db.AutoMigrate(&endnote{}))
	}
	e := essay{BasePage: page.BasePage{Title: "One"}, Notes: []endnote{{Text: "a"}, {Text: "b"}}}
	ok(t, db.Create(&e).Error)
	var read essay
	if ok(t, db.Preload("Notes").First(&read, e.ID).Error); len(read.Notes) != 2 {
		t.Errorf("the notes are %+v", read.Notes)
	}
	read.Summary = "changed"
	ok(t, db.Save(&read).Error)
	if now := columns(); now != before {
		t.Errorf("the table of the pages has %d columns, and had %d", now, before)
	}
}

// What an editor has typed wrong is no error of the database.
func TestARefusalIsNotInTheLog(t *testing.T) {
	db := relationsProject(t)
	var site page.Site
	ok(t, db.First(&site).Error)
	ok(t, db.Create(newClubber("ada@example.com")).Error)
	log := &written{Interface: logger.Discard}
	quiet := db.Session(&gorm.Session{Logger: log})
	for name, err := range map[string]error{
		"the same site":     quiet.Create(&page.Site{Hostname: site.Hostname, RootPageID: site.RootPageID}).Error,
		"the default site":  quiet.Delete(&site).Error,
		"the same account":  quiet.Create(newClubber("ada@example.com")).Error,
		"no account at all": quiet.Model(&clubber{}).Where("1 = 1").Update("email", "nobody").Error,
	} {
		if err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	if len(log.failed) > 0 {
		t.Errorf("the log has %q", log.failed)
	}
	if quiet.Exec("SELECT nothing FROM nowhere"); len(log.failed) != 1 {
		t.Errorf("the log has %q, want the error of the database", log.failed)
	}
}

// written has the statements with an error.
type written struct {
	logger.Interface
	failed []string
}

func (w *written) LogMode(logger.LogLevel) logger.Interface { return w }

func (w *written) Trace(_ context.Context, _ time.Time, what func() (string, int64), err error) {
	if err != nil {
		query, _ := what()
		w.failed = append(w.failed, query+": "+err.Error())
	}
}

// Somebody reads a club with its essays and saves it, and an editor has changed one of these meanwhile.
func TestPagesInAListKeepWhatAnEditorHasChanged(t *testing.T) {
	db := relationsProject(t)
	c := club{Name: "Sailing", Essays: []essay{{BasePage: page.BasePage{Title: "One"}, Summary: "old"}, {BasePage: page.BasePage{Title: "Two"}}}}
	ok(t, db.Create(&c).Error)
	other := essay{BasePage: page.BasePage{Title: "Three"}, Summary: "stays"}
	ok(t, db.Create(&other).Error)
	var read club
	ok(t, db.Preload("Essays").First(&read, c.ID).Error)
	ok(t, db.Model(&essay{}).Where("title = ?", "One").Update("summary", "new").Error)
	heard := 0
	t.Cleanup(hooks.Reset)
	hooks.AfterSave(func(context.Context, *essay) error { heard++; return nil })
	read.Name = "Rowing"
	ok(t, db.Save(&read).Error)
	if heard != 0 {
		t.Errorf("nobody has changed a page, and %d signals came", heard)
	}
	ok(t, db.Model(&read).Association("Essays").Append(&essay{BasePage: page.BasePage{ID: other.ID}}))
	var all []essay
	ok(t, db.Where("club_id = ?", c.ID).Order("title").Find(&all).Error)
	got := ""
	for _, e := range all {
		got += e.Title + ": " + e.Summary + "; "
	}
	if want := "One: new; Three: stays; Two: ; "; got != want || heard != 1 {
		t.Errorf("the essays of the club are %q, want %q, and %d signals came", got, want, heard)
	}
}

// One list leads to a page that is there, which somebody has renamed since, and to a new one.
func TestAListLeadsToAStoredPageAndToANewOne(t *testing.T) {
	db := relationsProject(t)
	type quote struct {
		ID      uint
		EssayID uint
		Essay   *essay `gorm:"constraint:-"`
	}
	ok(t, db.Exec("CREATE TABLE quotes (id integer PRIMARY KEY "+map[string]string{"postgres": "GENERATED BY DEFAULT AS IDENTITY"}[db.Name()]+", essay_id integer)").Error)
	old := essay{BasePage: page.BasePage{Title: "One"}}
	ok(t, db.Create(&old).Error)
	ok(t, db.Model(&essay{}).Where("id = ?", old.ID).Update("slug", "renamed").Error)
	ok(t, db.Create(&[]quote{{Essay: &old}, {Essay: &essay{BasePage: page.BasePage{Title: "Two"}}}, {Essay: &essay{BasePage: page.BasePage{ID: old.ID}}}}).Error)
	var ids []uint
	if ok(t, db.Model(&quote{}).Order("id").Pluck("essay_id", &ids).Error); len(ids) != 3 || ids[0] != old.ID || ids[1] == 0 || ids[1] == old.ID || ids[2] != old.ID {
		t.Errorf("the quotes lead to %v", ids)
	}
	var slug string
	if ok(t, db.Model(&essay{}).Where("id = ?", old.ID).Pluck("slug", &slug).Error); slug != "renamed" {
		t.Errorf("the page that was there has the slug %q now", slug)
	}
}

func TestASaveWithAConditionBringsAPageBack(t *testing.T) {
	db := relationsProject(t)
	e := essay{BasePage: page.BasePage{Title: "One"}}
	ok(t, db.Create(&e).Error)
	ok(t, db.Delete(&e).Error)
	ok(t, db.Unscoped().First(&e, e.ID).Error)
	e.DeletedAt = gorm.DeletedAt{}
	if done := db.Unscoped().Where("title = ?", "One").Save(&e); done.Error != nil || done.RowsAffected != 1 {
		t.Errorf("%d rows, %v", done.RowsAffected, done.Error)
	}
	ok(t, db.First(&essay{}, e.ID).Error)
}

func TestAnAccountIsStoredWithoutWhatIsLeftOut(t *testing.T) {
	db := relationsProject(t)
	ada := newClubber("ada@example.com")
	ada.Parrots = []parrot{{Name: "Rex"}}
	ok(t, db.Omit(clause.Associations).Create(ada).Error)
	bo := newClubber("bo@example.com")
	bo.Parrots = []parrot{{Name: "Max"}}
	ok(t, db.Create(bo).Error)
	var names []string
	if ok(t, db.Model(&parrot{}).Pluck("name", &names).Error); len(names) != 1 || names[0] != "Max" {
		t.Errorf("the parrots are %q, want only that of Bo", names)
	}
}
