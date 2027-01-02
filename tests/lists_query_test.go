package tests

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/auth"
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
	for what, check := range map[string]struct {
		q    func(db *gorm.DB) *gorm.DB
		want string
	}{
		"an author":                {where("authors", *ada), "A"},
		"a pointer to one":         {where("authors", bo), "A B"},
		"an ID":                    {where("authors", ada.ID), "A"},
		"a reference":              {where("authors", refs(ada)[0]), "A"},
		"one of two":               {where("authors", []scribe{*ada, *cy}), "A"},
		"one of two, by ID":        {where("authors", []uint{ada.ID, bo.ID}), "A B"},
		"nobody of these":          {where("authors", []scribe{}), ""},
		"somebody without a story": {where("authors", cy), ""},
		"none at all":              {where("authors", nil), "C"},
		"a choice":                 {where("topics", "Sport"), "A"},
		"a choice of the type":     {where("topics", deck("News")), "A B"},
		"two choices":              {where("topics", []deck{"Sport", "Weather"}), "A"},
		"a part of a word":         {where("topics", "New"), ""},
		"one editor":               {where("editor", ada), "A"},
		"two editors":              {where("editor", []*scribe{ada, bo}), "A B"},
		"an editor by ID":          {where("editor", bo.ID), "B"},
		"not":                      {func(db *gorm.DB) *gorm.DB { return db.Not("authors", ada) }, "B C"},
		"or":                       {func(db *gorm.DB) *gorm.DB { return db.Where("authors", ada).Or("topics", "News") }, "A B"},
		"both":                     {func(db *gorm.DB) *gorm.DB { return db.Where("authors", bo).Where("topics", "Sport") }, "A"},
		"a map": {func(db *gorm.DB) *gorm.DB {
			return db.Where(map[string]any{"authors": bo.ID, "topics": []string{"Sport"}})
		}, "A"},
		"in brackets":              {func(db *gorm.DB) *gorm.DB { return db.Where(db.Where("authors", ada).Or("authors", nil)) }, "A C"},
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
	if got := named(t, db.Where("related", first), &tale{}, "title"); got != "B" {
		t.Errorf("a page: %q", got)
	}
	if got := named(t, db.Where("authors", ada), &page.BasePage{}, "title"); got != "A L" {
		t.Errorf("pages of all types: %q", got)
	}
	if got := named(t, db.Where("own", "News"), &tome{}, "name"); got != "A B" {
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
	ok(t, db.Plugins["gotail:references"].(*references.Book).Refresh(t.Context()))
	var left int64
	if ok(t, db.Table("gotail_references").Where("owner_table <> ?", "gotail:built").Count(&left).Error); left != 0 {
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

// The lines are made once for what was there before, and put right when somebody has changed a list without GORM.
func TestTheIndexOfListsIsMadeAnew(t *testing.T) {
	db := listsProject(t)
	ada, bo := testutil.Stored(t, db, scribe{Name: "Ada"}), testutil.Stored(t, db, scribe{Name: "Bo"})
	p := tale{BasePage: page.BasePage{Title: "P"}, Authors: refs(ada)}
	ok(t, errors.Join(db.Create(&p).Error, db.Create(&tome{Name: "S", Authors: refs(ada)}).Error))
	ok(t, db.Exec("UPDATE tests_tale SET authors = ? WHERE base_id = ?", fmt.Sprintf(`["%d"]`, bo.ID), p.ID).Error)
	ok(t, db.Exec("UPDATE tomes SET authors = ?", fmt.Sprintf("[%d]", bo.ID)).Error)
	ok(t, db.Exec("INSERT INTO gotail_references (owner_table, field, value, owner_id) VALUES ('tomes', 'authors', '1', 999), ('nothing', 'x', '1', 1)").Error)
	ok(t, db.Plugins["gotail:references"].(*references.Book).Refresh(t.Context()))
	if a, b := named(t, db.Where("authors", ada), &tale{}, "title"), named(t, db.Where("authors", bo), &tome{}, "name"); a != "" || b != "S" {
		t.Errorf("of Ada %q, and of Bo %q", a, b)
	}
	var lines []string
	ok(t, db.Table("gotail_references").Where("owner_table <> ?", "gotail:built").Order("owner_table").Pluck("owner_table", &lines).Error)
	if want := []string{"gotail_pages", "tomes"}; !slices.Equal(lines, want) {
		t.Errorf("the lines are of %q, want %q", lines, want)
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
