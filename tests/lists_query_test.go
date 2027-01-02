package tests

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org"
	"gotail.org/core"
	"gotail.org/core/auth"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/internal/references"
	"gotail.org/internal/testutil"
)

type scribe struct {
	ID   uint
	Name string `json:"name"`
}

func (scribe) TableName() string   { return "scribes" }
func (scribe) DisplayName() string { return "Scribes" }

type deck string

func (deck) Choices() []deck { return []deck{"News", "Sport", "Weather"} }

// tale is a page, and tome a snippet, with the same lists.
type tale struct {
	page.BasePage
	Summary string                 `json:"summary"`
	Authors []snippet.Ref[*scribe] `json:"authors"`
	Topics  []deck                 `json:"topics"`
	Related []page.Ref[tale]       `json:"related"`
	Editor  *snippet.Ref[*scribe]  `json:"editor"`
}

func (tale) ContentType() string  { return "tests.Tale" }
func (tale) TemplatePath() string { return "templates/tale.html" }

type legend struct {
	page.BasePage
	Authors []snippet.Ref[*scribe] `json:"authors"`
}

func (legend) ContentType() string  { return "tests.Legend" }
func (legend) TemplatePath() string { return "templates/tale.html" }

type tome struct {
	ID        uint
	Name      string                 `json:"name"`
	Authors   []snippet.Ref[*scribe] `json:"authors" gorm:"json"`
	Topics    []deck                 `json:"topics" gorm:"json"`
	Own       plainDecks             `json:"own" gorm:"type:text"`
	Editor    *snippet.Ref[*scribe]  `json:"editor"`
	DeletedAt gorm.DeletedAt         `json:"-"`
}

func (tome) TableName() string   { return "tomes" }
func (tome) DisplayName() string { return "Tomes" }

// plainDecks are stored by the project itself, such as News,Sport.
type plainDecks []deck

func (all plainDecks) Value() (driver.Value, error) {
	var texts []string
	for _, d := range all {
		texts = append(texts, string(d))
	}
	return strings.Join(texts, ","), nil
}

func (all *plainDecks) Scan(stored any) error {
	*all = nil
	for text := range strings.SplitSeq(fmt.Sprint(stored), ",") {
		if text != "" {
			*all = append(*all, deck(text))
		}
	}
	return nil
}

type writer struct {
	auth.User
	Decks []deck `json:"decks" gorm:"json"`
}

type stillLife struct {
	media.Image
	By []snippet.Ref[*scribe] `json:"by" gorm:"json"`
}

func listsProject(t *testing.T) *gorm.DB {
	t.Helper()
	snippet.ResetSnippets()
	t.Cleanup(snippet.ResetSnippets)
	snippet.RegisterSnippet(&scribe{})
	snippet.RegisterSnippet(&tome{})
	t.Chdir(t.TempDir())
	cfg := gotail.Config{DB: testutil.NewTestDB(t), SecretKey: testutil.SecretKey, AuthUserModel: &writer{}, ImageModel: &stillLife{}}
	return startProject(t, cfg, map[string]string{"tale.html": "{{.Title}}"}, &tale{}, &legend{}).DB()
}

func refs(people ...*scribe) (all []snippet.Ref[*scribe]) {
	for _, p := range people {
		all = append(all, snippet.Ref[*scribe](p.ID))
	}
	return all
}

// named runs a query and returns the names of what it finds.
func named(t *testing.T, q *gorm.DB, model any, column string) string {
	t.Helper()
	var names []string
	ok(t, q.Model(model).Order(column).Pluck(column, &names).Error)
	return strings.Join(names, " ")
}

func TestAQueryAsksForAList(t *testing.T) {
	db := listsProject(t)
	ada, bo, cy := testutil.Stored(t, db, scribe{Name: "Ada"}), testutil.Stored(t, db, scribe{Name: "Bo"}), testutil.Stored(t, db, scribe{Name: "Cy"})
	first := tale{BasePage: page.BasePage{Title: "A", PublishedAt: new(time.Now())}, Authors: refs(ada, bo), Topics: []deck{"News", "Sport"}, Editor: &refs(ada)[0]}
	ok(t, db.Create(&first).Error)
	ok(t, db.Create(&[]tale{
		{BasePage: page.BasePage{Title: "B"}, Authors: refs(bo, bo), Topics: []deck{"News"}, Related: []page.Ref[tale]{page.Ref[tale](first.ID)}, Editor: &refs(bo)[0]},
		{BasePage: page.BasePage{Title: "C"}},
	}).Error)
	ok(t, db.Create(&legend{BasePage: page.BasePage{Title: "L"}, Authors: refs(ada)}).Error)
	ok(t, db.Create(&[]tome{{Name: "A", Authors: refs(ada, bo), Topics: []deck{"News", "Sport"}, Own: plainDecks{"News", "Sport"}, Editor: &refs(ada)[0]},
		{Name: "B", Authors: refs(bo), Topics: []deck{"News"}, Own: plainDecks{"News"}, Editor: &refs(bo)[0]}, {Name: "C"}}).Error)

	where := func(column string, value any) func(db *gorm.DB) *gorm.DB {
		return func(db *gorm.DB) *gorm.DB { return db.Where(column, value) }
	}
	called := func(name string) *gorm.DB { return db.Model(&scribe{}).Where("name", name) }
	for what, check := range map[string]struct {
		q    func(db *gorm.DB) *gorm.DB
		want string
	}{
		"an author":                 {where("authors", *ada), "A"},
		"a pointer to one":          {where("authors", bo), "A B"},
		"an ID":                     {where("authors", ada.ID), "A"},
		"a reference":               {where("authors", refs(ada)[0]), "A"},
		"one of two":                {where("authors", []scribe{*ada, *cy}), "A"},
		"one of two, by ID":         {where("authors", []uint{ada.ID, bo.ID}), "A B"},
		"nobody of these":           {where("authors", []scribe{}), ""},
		"somebody without a story":  {where("authors", cy), ""},
		"none at all":               {where("authors", nil), "C"},
		"a choice":                  {where("topics", "Sport"), "A"},
		"a choice of the type":      {where("topics", deck("News")), "A B"},
		"two choices":               {where("topics", []deck{"Sport", "Weather"}), "A"},
		"a part of a word":          {where("topics", "New"), ""},
		"one editor":                {where("editor", ada), "A"},
		"two editors":               {where("editor", []*scribe{ada, bo}), "A B"},
		"two references":            {where("editor", refs(ada, bo)), "A B"},
		"two editors in a map":      {func(db *gorm.DB) *gorm.DB { return db.Where(map[string]any{"editor": []scribe{*ada, *bo}}) }, "A B"},
		"an editor by ID":           {where("editor", bo.ID), "B"},
		"not":                       {func(db *gorm.DB) *gorm.DB { return db.Not("authors", ada) }, "B C"},
		"not one and not the other": {func(db *gorm.DB) *gorm.DB { return db.Not(map[string]any{"authors": ada, "topics": "News"}) }, "C"},
		"or":                        {func(db *gorm.DB) *gorm.DB { return db.Where("authors", ada).Or("topics", "News") }, "A B"},
		"both":                      {func(db *gorm.DB) *gorm.DB { return db.Where("authors", bo).Where("topics", "Sport") }, "A"},
		"a map": {func(db *gorm.DB) *gorm.DB {
			return db.Where(map[string]any{"authors": bo.ID, "topics": []string{"Sport"}})
		}, "A"},
		"in brackets":            {func(db *gorm.DB) *gorm.DB { return db.Where(db.Where("authors", ada).Or("authors", nil)) }, "A C"},
		"an author by name":      {where("authors", called("Ada")), "A"},
		"an author nobody has":   {where("authors", called("Cy")), ""},
		"an editor by name":      {where("editor", called("Bo")), "B"},
		"not by name":            {func(db *gorm.DB) *gorm.DB { return db.Not("authors", called("Ada")) }, "B C"},
		"not the editor by name": {func(db *gorm.DB) *gorm.DB { return db.Not("editor", called("Ada")) }, "B"},
		"a map with names": {func(db *gorm.DB) *gorm.DB {
			return db.Where(map[string]any{"authors": called("Bo"), "editor": called("Ada")})
		}, "A"},
		"names in brackets":        {func(db *gorm.DB) *gorm.DB { return db.Where(db.Where("authors", called("Ada")).Or("authors", nil)) }, "A C"},
		"the last two by name":     {where("authors", db.Model(&scribe{}).Order("name DESC").Limit(2)), "A B"},
		"another column":           {where("authors", db.Model(&tome{}).Select("editor").Where("topics", "Sport")), "A"},
		"another column, for one":  {where("editor", db.Model(&tome{}).Select("editor").Where("topics", "News")), "A B"},
		"a choice by a query":      {where("topics", db.Raw("SELECT ?", "Sport")), "A"},
		"with its like, as before": {func(db *gorm.DB) *gorm.DB { return db.Where("topics LIKE ?", `%"Sport"%`) }, "A"},
	} {
		got := named(t, check.q(db.Session(&gorm.Session{})), &tale{}, "title")
		if got = strings.TrimSpace(strings.TrimSuffix(got, "Home")); got != check.want { // the front page comes with every project
			t.Errorf("pages with %s: %q, want %q", what, got, check.want)
		}
		if got := named(t, check.q(db.Session(&gorm.Session{})), &tome{}, "name"); got != check.want {
			t.Errorf("snippets with %s: %q, want %q", what, got, check.want)
		}
	}
	if a, b := named(t, db.Where(&tale{Authors: refs(ada)}), &tale{}, "title"), named(t, db.Where(&tome{Authors: refs(ada), Topics: []deck{"Sport"}}), &tome{}, "name"); a != "A" || b != "A" {
		t.Errorf("a struct: pages %q, snippets %q", a, b)
	}
	inside := db.Model(&tale{}).Select("id").Where("authors = ?", ada.ID)
	if err := db.Where("id IN (?)", inside).Find(&[]tale{}).Error; err == nil || !strings.Contains(err.Error(), `write db.Where("authors", …)`) {
		t.Errorf("a mistake in a query inside of another one: %v", err)
	}
	for _, right := range []*gorm.DB{ // SQL that speaks of something else
		db.Where("name <> 'topics = x'"), db.Where("EXISTS (SELECT 1 FROM tomes other WHERE other.topics = ?)", "x").Or("name = 'B'"),
		db.Joins("JOIN tomes AS other ON other.id = tomes.id").Where("other.topics <> ? OR other.topics IS NULL", "x"),
	} {
		if err := right.Find(&[]tome{}).Error; err != nil {
			t.Errorf("SQL of the project: %v", err)
		}
	}
	if got := named(t, db.Where("related", first), &tale{}, "title"); got != "B" {
		t.Errorf("a page: %q", got)
	}
	if got := named(t, db.Where("authors", ada), &page.BasePage{}, "title"); got != "A L" {
		t.Errorf("pages of all types: %q", got)
	}
	if got := named(t, db.Where("own", "News"), &tome{}, "name"); got != "B" { // stored is News,Sport for A
		t.Errorf("a list that the project stores itself: %q", got)
	}
	var some []tale
	if ok(t, db.Where("authors", bo).Where("live").Order("title").Limit(5).Find(&some).Error); len(some) != 1 || len(some[0].Authors) != 2 {
		t.Errorf("whole pages: %+v", some)
	}
	if ok(t, db.Find(&some, "authors", bo).Error); len(some) != 2 {
		t.Errorf("in Find: %d pages", len(some))
	}
	base := db.Where("authors", ada) // used more than once
	for range 2 {
		var n int64
		if ok(t, base.Session(&gorm.Session{}).Model(&tome{}).Count(&n).Error); n != 1 {
			t.Errorf("%d tomes of Ada", n)
		}
	}

	for what, err := range map[string]error{
		"authors = ?":    db.Where("authors = ?", ada.ID).Find(&[]tale{}).Error,
		"authors IN ?":   db.Where("live AND authors IN ?", []uint{ada.ID}).Find(&[]tome{}).Error,
		"another model":  db.Where("authors", first).Find(&[]tale{}).Error,
		"another model ": db.Where("editor", first).Find(&[]tome{}).Error,
	} {
		if err == nil || !strings.HasPrefix(err.Error(), "gotail: ") {
			t.Errorf("%s: %v, want an error that says what to write", what, err)
		}
	}
}

// The value can be a query of its own, which keeps all that it has.
func TestAQueryAsksForWhatAnotherOneFinds(t *testing.T) {
	db := listsProject(t)
	ada, bo := testutil.Stored(t, db, scribe{Name: "Ada"}), testutil.Stored(t, db, scribe{Name: "Bo"})
	first := tale{BasePage: page.BasePage{Title: "A", PublishedAt: new(time.Now())}, Authors: refs(ada), Topics: []deck{"News"}}
	draft := tale{BasePage: page.BasePage{Title: "B"}, Authors: refs(bo), Topics: []deck{"News"}}
	ok(t, errors.Join(db.Create(&first).Error, db.Create(&draft).Error))
	about := func(title string, related ...tale) {
		p := tale{BasePage: page.BasePage{Title: title}}
		for _, r := range related {
			p.Related = append(p.Related, page.Ref[tale](r.ID))
		}
		ok(t, db.Create(&p).Error)
	}
	about("about A", first)
	about("about B", draft)
	about("about both", first, draft)

	ofAda := db.Model(&scribe{}).Where("name", "Ada")
	for what, check := range map[string]struct {
		q    *gorm.DB
		want string
	}{
		"all pages":            {db.Model(&page.BasePage{}).Where("title", "B"), "about B about both"},
		"those that are live":  {db.Model(&tale{}).Where("live"), "about A about both"},
		"with a list inside":   {db.Model(&tale{}).Where("topics", "News").Where("authors", bo), "about B about both"},
		"with a query inside":  {db.Model(&tale{}).Where("authors", ofAda), "about A about both"},
		"and once more":        {db.Model(&tale{}).Not("authors", ofAda).Where("topics", "News"), "about B about both"},
		"of the newest of all": {db.Model(&tale{}).Where("topics", "News").Order("id DESC").Limit(1), "about B about both"},
	} {
		for range 2 {
			if got := named(t, db.Where("related", check.q), &tale{}, "title"); got != check.want {
				t.Errorf("%s: %q, want %q", what, got, check.want)
			}
		}
	}
	var people []scribe
	if ok(t, ofAda.Find(&people).Error); len(people) != 1 || named(t, db.Where("authors", ofAda), &tale{}, "title") != "A" {
		t.Errorf("a query that has run already finds something else than the pages of %v", people)
	}
	ok(t, db.Model(&tale{}).Where("authors", ofAda).Update("summary", "by Ada").Error)
	if got := named(t, db.Where("summary = ?", "by Ada"), &tale{}, "title"); got != "A" {
		t.Errorf("changed by a query: %q", got)
	}
	ok(t, db.Delete(&first).Error)
	if got := named(t, db.Where("related", db.Model(&tale{}).Where("topics", "News")), &tale{}, "title"); got != "about B about both" {
		t.Errorf("with one in the trash bin: %q", got)
	}

	for want, q := range map[string]*gorm.DB{
		"gotail: tests.tale cannot have a tests.tome in authors":       db.Where("authors", db.Model(&tome{})),
		"gotail: tests.tale cannot have a tests.tome in editor":        db.Where("editor", db.Model(&[]tome{})),
		"gotail: the query for topics needs a Select with one column":  db.Where("topics", db.Model(&scribe{})),
		"gotail: the query for authors needs a Select with one column": db.Where("authors", db.Model(&scribe{}).Select("id", "name")),
		"gotail: the query for editor needs a Select with one column":  db.Where("editor", db.Model(&scribe{}).Select("name", "id")),
		"gotail: the query for authors needs a Model, or a Select":     db.Where("authors", db.Where("name", "Ada")),
		`write db.Where("authors", …)`:                                 db.Where("related", db.Model(&tale{}).Where("authors = ?", ada.ID)),
		"cannot have a tests.scribe in related":                        db.Where("related", db.Model(&tale{}).Where("related", ofAda)),
		gorm.ErrInvalidTransaction.Error():                             db.Where("authors", withError(ofAda.Session(&gorm.Session{}).Where("id > 0"))),
	} {
		if err := q.Find(&[]tale{}).Error; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want an error with %s", err, want)
		}
	}
}

// vote is a model of the project that GoTail knows nothing about, so its lists are in no index.
type vote struct {
	ID     uint
	Name   string
	Topics []deck     `gorm:"json"`
	Own    plainDecks `gorm:"type:text"`
}

func TestAListOfAnUnknownModelSaysWhatToDo(t *testing.T) {
	db := listsProject(t)
	ok(t, db.AutoMigrate(&vote{}))
	ok(t, db.Create(&[]vote{{Name: "A", Topics: []deck{"News"}, Own: plainDecks{"News"}}, {Name: "B"}}).Error)
	for what, q := range map[string]*gorm.DB{
		"a choice": db.Where("topics", "News"), "two": db.Where("topics", []deck{"News", "Sport"}), "a map": db.Where(map[string]any{"topics": "News"}),
		"Not": db.Not("topics", "News"), "in brackets": db.Where(db.Where("name", "A").Or("topics", "News")), "a query": db.Where("topics", db.Model(&tome{}).Select("name")),
		"in a query inside of another one": db.Where("id IN (?)", db.Model(&vote{}).Select("id").Where("topics", "News")),
	} {
		if err := q.Find(&[]vote{}).Error; err == nil || !strings.Contains(err.Error(), "gotail: tests.vote isn't registered, so GoTail can't look into its list topics: register it") {
			t.Errorf("%s: %v", what, err)
		}
	}
	for what, check := range map[string]struct { // what GORM does by itself
		q    *gorm.DB
		want string
	}{
		"another field":       {db.Where("name", "A"), "A"},
		"a list of its own":   {db.Where("own", "News"), "A"},
		"nothing in the list": {db.Where("topics", nil), "B"},
		"the same list":       {db.Where(&vote{Topics: []deck{"News"}}), "A"},
		"its text":            {db.Where("topics LIKE ?", `%"News"%`), "A"},
	} {
		if got := named(t, check.q, &vote{}, "name"); got != check.want {
			t.Errorf("%s: %q, want %q", what, got, check.want)
		}
	}
}

func withError(db *gorm.DB) *gorm.DB {
	_ = db.AddError(gorm.ErrInvalidTransaction)
	return db
}

// Nobody has to use app.DB(): all that GoTail adds counts for the handle that the project has given it as well.
func TestTheHandleOfTheProjectDoesTheSame(t *testing.T) {
	snippet.ResetSnippets()
	t.Cleanup(snippet.ResetSnippets)
	t.Cleanup(hooks.Reset)
	snippet.RegisterSnippet(&scribe{})
	snippet.RegisterSnippet(&tome{})
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	app := startProject(t, gotail.Config{DB: db, SecretKey: testutil.SecretKey}, map[string]string{"tale.html": "{{.Title}}"}, &tale{})
	heard := 0
	hooks.AfterSave(func(context.Context, *tome) error { heard++; return nil })
	ada := testutil.Stored(t, db, scribe{Name: "Ada"})
	ok(t, db.Create(&tome{Name: "S", Authors: refs(ada)}).Error)
	ok(t, db.Create(&tale{BasePage: page.BasePage{Title: "P"}, Authors: refs(ada)}).Error)
	ok(t, db.Transaction(func(tx *gorm.DB) error { return tx.Model(&tome{}).Where("authors", ada).Update("name", "T").Error }))
	if a, b := named(t, db.Where("authors", ada), &tome{}, "name"), named(t, db.Where("authors", ada), &tale{}, "title"); a != "T" || b != "P" || heard != 2 {
		t.Errorf("it finds %q and %q, and the signal came %d times", a, b, heard)
	}
	theirs, ours := db.ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Find(&[]scribe{}) }), app.DB().ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Find(&[]scribe{}) })
	if theirs != ours || strings.Contains(theirs, "*") {
		t.Errorf("it asks %s, and app.DB() asks %s", theirs, ours)
	}
}

// Whatever changes a list, the query knows it at once, also in the middle of a transaction.
func TestAListIsFoundAfterEveryChange(t *testing.T) {
	db := listsProject(t)
	ada, bo := testutil.Stored(t, db, scribe{Name: "Ada"}), testutil.Stored(t, db, scribe{Name: "Bo"})
	by := func(db *gorm.DB, who *scribe) string {
		return named(t, db.Session(&gorm.Session{}).Where("authors", who), &tale{}, "title") + "|" + named(t, db.Session(&gorm.Session{}).Where("authors", who), &tome{}, "name")
	}
	expect := func(what, ofAda, ofBo string) {
		t.Helper()
		if a, b := by(db, ada), by(db, bo); a != ofAda || b != ofBo {
			t.Errorf("%s: of Ada %q, of Bo %q, want %q and %q", what, a, b, ofAda, ofBo)
		}
	}
	p, s := tale{BasePage: page.BasePage{Title: "P", PublishedAt: new(time.Now())}, Authors: refs(ada)}, tome{Name: "S", Authors: refs(ada)}
	ok(t, errors.Join(db.Create(&p).Error, db.Create(&s).Error))
	expect("Create", "P|S", "|")
	p.Authors, s.Authors = refs(bo), refs(bo)
	ok(t, errors.Join(db.Save(&p).Error, db.Save(&s).Error))
	expect("Save", "|", "P|S")
	ok(t, errors.Join(db.Model(&p).Updates(&tale{Authors: refs(ada, bo)}).Error, db.Model(&s).Updates(&tome{Authors: refs(ada, bo)}).Error))
	expect("Updates", "P|S", "P|S")
	ok(t, errors.Join(db.Model(&tale{}).Where("authors", ada).Update("summary", "x").Error, db.Model(&tome{}).Where("authors", ada).Update("name", "T").Error))
	expect("an Update of something else", "P|T", "P|T")
	p.Authors = refs(bo)
	ok(t, db.Scopes(page.Revision()).Save(&p).Error)
	expect("a draft, which visitors do not see", "P|T", "P|T")
	ok(t, errors.Join(db.Delete(&p).Error, db.Delete(&s).Error))
	expect("Delete", "|", "|")
	ok(t, errors.Join(db.Unscoped().Model(&p).Update("deleted_at", nil).Error, db.Unscoped().Model(&s).Update("deleted_at", nil).Error))
	expect("out of the trash bin", "P|T", "P|T")
	_ = db.Transaction(func(tx *gorm.DB) error {
		ok(t, tx.Create(&[]tale{{BasePage: page.BasePage{Title: "Q"}, Authors: refs(ada)}, {BasePage: page.BasePage{Title: "R"}, Authors: refs(ada)}}).Error)
		ok(t, tx.Create(&[]tome{{Name: "U", Authors: refs(ada)}}).Error)
		if got := by(tx, ada); got != "P Q R|T U" {
			t.Errorf("inside of the transaction: %q", got)
		}
		return errors.New("taken back")
	})
	expect("a transaction that was taken back", "P|T", "P|T")
	ok(t, errors.Join(db.Where("authors", ada).Delete(&tome{}).Error, db.Unscoped().Where("authors", ada).Delete(&tale{}).Error))
	expect("Delete by a list", "|", "|")
	ok(t, db.Unscoped().Where("1 = 1").Delete(&tome{}).Error)
	var left int64
	if ok(t, db.Table("gotail_references").Count(&left).Error); left != 0 {
		t.Errorf("%d lines are left of what is gone", left)
	}

	w := writer{User: auth.User{Email: "ada@example.com", Password: "a long password"}, Decks: []deck{"Sport"}}
	ok(t, db.Create(&w).Error)
	w.Decks = []deck{"News"}
	ok(t, db.Save(&w).Error)
	if a, b := named(t, db.Where("decks", "News"), &writer{}, "email"), named(t, db.Where("decks", "Sport"), &writer{}, "email"); a != "ada@example.com" || b != "" {
		t.Errorf("accounts: %q and %q", a, b)
	}
}

// The database keeps the lines itself, whoever changes a list, and with one statement for many rows.
func TestSQLChangesAList(t *testing.T) {
	db := listsProject(t)
	ada, bo := testutil.Stored(t, db, scribe{Name: "Ada"}), testutil.Stored(t, db, scribe{Name: "Bo"})
	p := tale{BasePage: page.BasePage{Title: "P"}, Authors: refs(ada)}
	ok(t, errors.Join(db.Create(&p).Error, db.Create(&[]tome{{Name: "S", Authors: refs(ada)}, {Name: "T", Authors: refs(ada, bo)}}).Error))
	by := func(who *scribe) string {
		t.Helper()
		return named(t, db.Where("authors", who), &tale{}, "title") + "|" + named(t, db.Where("authors", who), &tome{}, "name")
	}
	for _, step := range []struct{ sql, ofAda, ofBo string }{
		{fmt.Sprintf(`UPDATE tests_tale SET authors = '["%d"]' WHERE base_id = %d`, bo.ID, p.ID), "|S T", "P|T"},
		{fmt.Sprintf(`UPDATE tomes SET authors = '[%d, %[1]d]' WHERE name = 'S'`, bo.ID), "|T", "P|S T"},
		{`UPDATE tomes SET name = name`, "|T", "P|S T"},
		{fmt.Sprintf(`INSERT INTO tomes (id, name, authors) VALUES (70, 'U', '[%d]'), (71, 'V', NULL), (72, 'W', '[]')`, ada.ID), "|T U", "P|S T"},
		{`UPDATE tomes SET id = 80 WHERE id = 70`, "|T U", "P|S T"},
		{`UPDATE tomes SET authors = NULL WHERE name = 'T'`, "|U", "P|S"},
		{`DELETE FROM tomes`, "|", "P|"},
	} {
		if ok(t, db.Exec(step.sql).Error); by(ada) != step.ofAda || by(bo) != step.ofBo {
			t.Errorf("after %s: of Ada %q, of Bo %q, want %q and %q", step.sql, by(ada), by(bo), step.ofAda, step.ofBo)
		}
	}
	ok(t, db.Transaction(func(tx *gorm.DB) error { // no list any more, and the database must not refuse that
		return tx.Exec(`INSERT INTO tomes (name, topics) VALUES ('X', 'News'), ('Y', '{"a": 1}'), ('Z', '"News"')`).Error
	}))
	if got := named(t, db.Where("topics", "News"), &tome{}, "name"); got != "" {
		t.Errorf("something that is no list has News in %q", got)
	}
	ok(t, db.Exec("DELETE FROM tomes").Error)

	many := make([]tome, 1000)
	for i := range many {
		many[i] = tome{Name: "many", Authors: refs(ada, bo), Topics: []deck{"News"}}
	}
	ok(t, db.Create(&many).Error)
	statements := 0
	count := func(*gorm.DB) { statements++ }
	ok(t, errors.Join(db.Callback().Raw().After("*").Register("test:count", count), db.Callback().Query().After("*").Register("test:count", count), db.Callback().Delete().After("*").Register("test:count", count)))
	if ok(t, db.Where("name = ?", "many").Delete(&tome{}).Error); statements > 20 {
		t.Errorf("deleting 1,000 tomes takes %d statements", statements)
	}
}

// An API of its own has the models and the database, and no gotail.New. What it saves the site finds at once, and the other way round.
func TestAnotherProgramAsksForLists(t *testing.T) {
	if address := os.Getenv("GOTAIL_TEST_LISTS"); address != "" {
		theOtherAPI(t, address)
		return
	}
	db := listsProject(t)
	ada, bo := testutil.Stored(t, db, scribe{Name: "Ada"}), testutil.Stored(t, db, scribe{Name: "Bo"})
	ok(t, db.Create(&tale{BasePage: page.BasePage{Title: "Here", PublishedAt: new(time.Now())}, Authors: refs(ada, bo), Topics: []deck{"Sport"}, Editor: &refs(bo)[0]}).Error)
	ok(t, db.Create(&[]tome{{Name: "Here", Authors: refs(ada)}, {Name: "Moved", Authors: refs(bo)}}).Error)
	api := exec.Command(os.Args[0], "-test.run=^TestAnotherProgramAsksForLists$", "-test.v")
	api.Env = append(os.Environ(), "GOTAIL_TEST_LISTS="+addressOf(t, db))
	if said, err := api.CombinedOutput(); err != nil {
		t.Fatalf("the API: %v\n%s", err, said)
	}
	for who, want := range map[*scribe]string{ada: "Here There|Here Moved There", bo: "Here|"} {
		if got := named(t, db.Where("authors", who), &tale{}, "title") + "|" + named(t, db.Where("authors", who), &tome{}, "name"); got != want {
			t.Errorf("the site finds %q of %s, want %q", got, who.Name, want)
		}
	}
}

func theOtherAPI(t *testing.T, address string) {
	open := sqlite.Open(address)
	if strings.HasPrefix(address, "postgres") {
		open = postgres.Open(address)
	}
	db, err := gorm.Open(open, &gorm.Config{Logger: logger.Discard})
	ok(t, err)
	var ada, bo scribe
	ok(t, errors.Join(db.First(&ada, "name = ?", "Ada").Error, db.First(&bo, "name = ?", "Bo").Error))
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	is("the first question of all is about a list", named(t, db.Where("authors", ada), &tale{}, "title"), "Here")
	ok(t, db.Create(&tale{BasePage: page.BasePage{Title: "There", PublishedAt: new(time.Now())}, Authors: refs(&ada), Topics: []deck{"News"}}).Error)
	is("pages by an author", named(t, db.Where("authors", ada), &tale{}, "title"), "Here There")
	is("by an ID", named(t, db.Where("authors", bo.ID), &tale{}, "title"), "Here")
	is("by none", named(t, db.Not("authors", bo).Where("authors", ada), &tale{}, "title"), "There")
	is("with a choice", named(t, db.Where("topics", "News"), &tale{}, "title"), "There")
	is("with an editor", named(t, db.Where("editor", bo), &tale{}, "title"), "Here")
	is("by a name", named(t, db.Where("authors", db.Model(&scribe{}).Where("name", "Bo")), &tale{}, "title"), "Here")
	is("with an editor by name", named(t, db.Where("editor", db.Model(&scribe{}).Where("name", "Bo")), &tale{}, "title"), "Here")
	ok(t, db.Model(&tale{}).Where("authors", bo).Update("summary", "by both").Error)
	is("changed by a list", named(t, db.Where("summary = ?", "by both"), &tale{}, "title"), "Here")

	ok(t, db.Use(core.Plugin{}))
	ok(t, db.Create(&tome{Name: "There", Authors: refs(&ada), Topics: []deck{"News"}}).Error)
	ok(t, db.Model(&tome{}).Where("authors", bo).Updates(&tome{Name: "Moved", Authors: refs(&ada)}).Error)
	is("snippets by an author", named(t, db.Where("authors", ada), &tome{}, "name"), "Here Moved There")
	is("with a choice", named(t, db.Where("topics", []deck{"News", "Sport"}), &tome{}, "name"), "There")
	is("snippets by a name", named(t, db.Where("authors", db.Model(&scribe{}).Where("name", "Ada")), &tome{}, "name"), "Here Moved There")
	if err := db.Where("authors = ?", ada.ID).Find(&[]tome{}).Error; err == nil || !strings.HasPrefix(err.Error(), "gotail: ") {
		t.Errorf("a comparison that finds nothing: %v", err)
	}
}

// rulesOf returns the rules that the database has for lists, and the lines that they have made.
func rulesOf(t *testing.T, db *gorm.DB) (rules, lines []string) {
	t.Helper()
	query := "SELECT name FROM sqlite_master WHERE type = 'trigger' AND name LIKE 'gotail_references%' ORDER BY name"
	if db.Dialector.Name() == "postgres" {
		query = "SELECT t.tgname FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema() AND t.tgname LIKE 'gotail_references%' ORDER BY t.tgname"
	}
	ok(t, db.Raw(query).Scan(&rules).Error)
	ok(t, db.Raw("SELECT owner_table || ' ' || field || ' ' || value FROM gotail_references ORDER BY 1").Scan(&lines).Error)
	return rules, lines
}

// early is the tome of a project before it had topics.
type early struct {
	ID      uint
	Name    string                 `json:"name"`
	Authors []snippet.Ref[*scribe] `json:"writers" gorm:"json;column:writers"`
}

func (early) TableName() string   { return "tomes" }
func (early) DisplayName() string { return "Tomes" }

type later struct {
	ID      uint
	Name    string                 `json:"name"`
	Authors []snippet.Ref[*scribe] `json:"authors" gorm:"json" gotail:"was=writers"`
	Topics  []deck                 `json:"topics" gorm:"json"`
}

func (later) TableName() string   { return "tomes" }
func (later) DisplayName() string { return "Tomes" }

func TestTheRulesForListsFollowTheProject(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Cleanup(snippet.ResetSnippets)
	db := testutil.NewTestDB(t)
	start := func(model snippet.SnippetInterface) *gorm.DB {
		t.Helper()
		snippet.ResetSnippets()
		snippet.RegisterSnippet(&scribe{})
		snippet.RegisterSnippet(model)
		return startProject(t, gotail.Config{DB: db, SecretKey: testutil.SecretKey}, map[string]string{"section.html": "{{.Title}}"}, &section{}).DB()
	}
	now := start(&early{})
	ada := testutil.Stored(t, now, scribe{Name: "Ada"})
	ok(t, now.Create(&early{Name: "Old", Authors: refs(ada)}).Error)
	first, _ := rulesOf(t, now)

	now = start(&early{})
	if again, lines := rulesOf(t, now); !slices.Equal(again, first) || !slices.Equal(lines, []string{"tomes writers 1"}) {
		t.Errorf("the next start has the rules %q with %q, and the first had %q", again, lines, first)
	}

	now = start(&later{}) // the column has another name, and there is one more list
	ok(t, now.Create(&later{Name: "New", Authors: refs(ada), Topics: []deck{"News"}}).Error)
	second, lines := rulesOf(t, now)
	if want := []string{"tomes authors 1", "tomes authors 1", "tomes topics News"}; !slices.Equal(lines, want) || len(second) != len(first) || slices.Equal(second, first) {
		t.Errorf("after a change of the type the lines are %q, want %q, and the rules %q, before %q", lines, want, second, first)
	}
	if got := named(t, now.Where("authors", ada), &later{}, "name"); got != "New Old" {
		t.Errorf("of Ada: %q", got)
	}

	ok(t, now.Exec("DROP TABLE tomes").Error) // while somebody builds a site, and the IDs begin again
	now = start(&later{})
	ok(t, now.Create(&later{Name: "Fresh", Topics: []deck{"Sport"}}).Error)
	if _, lines := rulesOf(t, now); !slices.Equal(lines, []string{"tomes topics Sport"}) {
		t.Errorf("after DROP TABLE the lines are %q", lines)
	}

	if now.Dialector.Name() == "sqlite" { // where GORM changes a table by making a copy, without its triggers
		ok(t, now.Migrator().AlterColumn(&later{}, "Name"))
		ok(t, now.Create(&later{Name: "Unseen", Topics: []deck{"News"}}).Error)
		ok(t, now.Plugins["gotail:references"].(*references.Book).Keep(now)) // as every hour, and at the start
		ok(t, now.Create(&later{Name: "Seen", Topics: []deck{"News"}}).Error)
		if got := named(t, now.Where("topics", "News"), &later{}, "name"); got != "Seen Unseen" {
			t.Errorf("after a copy of the table, News is in %q", got)
		}
	}
}

func TestAReferenceHasAnIndex(t *testing.T) {
	db := listsProject(t)
	for table, column := range map[string]string{"tests_tale": "editor", "tomes": "editor"} {
		if indexes, err := db.Migrator().GetIndexes(table); err != nil || !slices.ContainsFunc(indexes, func(i gorm.Index) bool { return slices.Equal(i.Columns(), []string{column}) }) {
			t.Errorf("%s has no index for %s: %v", table, column, err)
		}
	}
}

// GORM writes what Updates has in a map as it is, and a list would become each of its values.
func TestAnUpdateStoresAList(t *testing.T) {
	db := listsProject(t)
	ada, bo := &scribe{Name: "Ada"}, &scribe{Name: "Bo"}
	ok(t, db.Create([]*scribe{ada, bo}).Error)
	b := testutil.Stored(t, db, tome{Name: "One", Authors: refs(ada), Topics: []deck{"News"}})
	heard := ""
	t.Cleanup(hooks.Reset)
	hooks.BeforeSave(func(_ context.Context, b *tome) error {
		b.Name = fmt.Sprint("by ", b.Authors, " about ", b.Topics)
		return nil
	})
	hooks.AfterSave(func(_ context.Context, b *tome) error { heard = b.Name; return nil })
	given := map[string]any{"Authors": refs(bo), "topics": []deck{"Sport", "News"}}
	for _, step := range []struct {
		do   func() *gorm.DB
		want string
	}{
		{func() *gorm.DB { return db.Model(b).Update("authors", refs(bo, ada)) }, "by [2 1] about [News]"},
		{func() *gorm.DB { return db.Model(b).Update("topics", []deck{"Sport"}) }, "by [2 1] about [Sport]"},
		{func() *gorm.DB { return db.Model(&tome{}).Where("topics", "Sport").Updates(given) }, "by [2] about [Sport News]"},
		{func() *gorm.DB { return db.Model(b).Updates(&map[string]any{"authors": nil, "topics": []deck{}}) }, "by [] about []"},
	} {
		done := step.do()
		ok(t, done.Error)
		var is tome
		ok(t, db.First(&is, b.ID).Error)
		if is.Name != step.want || heard != step.want || done.RowsAffected != 1 {
			t.Errorf("%d rows, it is %s, and the signal has heard of %s, want %s", done.RowsAffected, is.Name, heard, step.want)
		}
	}
	if fmt.Sprint(given) != fmt.Sprint(map[string]any{"Authors": refs(bo), "topics": []deck{"Sport", "News"}}) {
		t.Errorf("the project has given %v by now", given)
	}
	for column, wrong := range map[string]any{"topics": "News", "authors": 2} {
		if err := db.Model(b).Update(column, wrong).Error; err == nil || !strings.Contains(strings.ToLower(err.Error()), column) {
			t.Errorf("%v in %s: %v", wrong, column, err)
		}
	}
	hooks.Reset()
	if err := db.Model(b).Update("topics", "News").Error; err == nil || err.Error() != "gotail: tests.tome cannot have a string in topics" {
		t.Errorf("without a signal: %v", err)
	}
	ok(t, db.Model(b).Update("topics", gorm.Expr("?", `["Sport"]`)).Error)
	if got := named(t, db.Where("topics", "Sport"), &tome{}, "name"); got != "by [] about []" {
		t.Errorf("written by the database itself: %q", got)
	}
}
