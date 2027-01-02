package tests

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/snippet"
	"gotail.org/internal/testutil"
)

// ticket has its rules where every GORM project has them.
type ticket struct {
	ID     uint
	Name   string `json:"name"`
	Places int    `json:"places"`
}

func (ticket) TableName() string   { return "tickets" }
func (ticket) DisplayName() string { return "Tickets" }

func (t *ticket) BeforeSave(*gorm.DB) error {
	if t.Places > 10 {
		return errors.New("There are only ten places.")
	}
	return nil
}

func (t *ticket) BeforeDelete(*gorm.DB) error {
	if t.Name == "Sold" {
		return errors.New("This ticket has been sold.")
	}
	return nil
}

func TestAnEditorReadsWhyAMethodOfTheModelHasRefused(t *testing.T) {
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&ticket{})
	project, env := trashEnv(t, gotail.Config{}, &section{})
	refuses := func(method, path, body, want string) {
		t.Helper()
		if w, out := env.do(t, method, "/admin/api/"+path, body); w.Code != http.StatusUnprocessableEntity || out["error"] != want {
			t.Errorf("%s %s: %d %v, want %s", method, path, w.Code, out["error"], want)
		}
	}
	refuses("POST", "snippets/tickets", `{"name":"Tour","places":"11"}`, "There are only ten places.")
	path := fmt.Sprint("snippets/tickets/", env.must(t, "POST", "snippets/tickets", `{"name":"Sold","places":"2"}`)["id"])
	refuses("PUT", path, `{"name":"Sold","places":"12"}`, "There are only ten places.")
	refuses("DELETE", path, "", "This ticket has been sold.")
	var stored ticket
	if err := project.DB().First(&stored).Error; err != nil || stored.Places != 2 {
		t.Errorf("stored is %+v, %v", stored, err)
	}
	// The project's own code gets the error as it is.
	if err := project.DB().Create(&ticket{Places: 20}).Error; err == nil || fmt.Sprintf("%T", err) != "*errors.errorString" {
		t.Errorf("Create gives a %T: %v", err, err)
	}
}

// loan is a picture that the project may not change.
type loan struct {
	media.Image
	From string `json:"from"`
}

var loansSaved []int // how wide they are

func (l *loan) BeforeSave(*gorm.DB) error {
	if l.From == "The museum" {
		return errors.New("The pictures of the museum stay as they are.")
	}
	return nil
}

func (l *loan) AfterSave(*gorm.DB) error {
	loansSaved = append(loansSaved, l.Width)
	return nil
}

func TestTheMethodsOfAModelHearOfAnotherFileOnce(t *testing.T) {
	project, env := trashEnv(t, gotail.Config{MediaDir: t.TempDir(), ImageModel: &loan{}}, &section{})
	drawing := func(width int) string {
		return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="10"/>`, width)
	}
	if w := sendFile(t, env, "media/upload", "quay.svg", drawing(10)); w.Code != http.StatusCreated {
		t.Fatal(w.Code, w.Body)
	}
	if w := sendFile(t, env, "media/1/file", "pier.svg", drawing(20)); w.Code != http.StatusOK || fmt.Sprint(loansSaved) != "[10 20]" {
		t.Errorf("%d, and AfterSave has heard of %v", w.Code, loansSaved)
	}
	if err := project.DB().Model(&loan{}).Where("1 = 1").UpdateColumn("from", "The museum").Error; err != nil {
		t.Fatal(err)
	}
	if w := sendFile(t, env, "media/1/file", "boat.svg", drawing(30)); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "The pictures of the museum stay as they are.") {
		t.Errorf("an editor does not read why it is refused: %d %s", w.Code, w.Body)
	}
}

// poster sets a column in a method of the model, in the way that GORM's own documentation shows.
type poster struct {
	media.Image
	Stamp string `json:"stamp"`
}

func (*poster) BeforeUpdate(tx *gorm.DB) error {
	tx.Statement.SetColumn("Stamp", "changed")
	return nil
}

func TestAMethodOfAPictureSetsAColumn(t *testing.T) {
	db := shop(t, gotail.Config{ImageModel: &poster{}}).DB()
	hooks.BeforeSave(func(_ context.Context, p *poster) error { p.Title = strings.TrimSpace(p.Title); return nil })
	drawing := func() io.Reader {
		return strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="10"/>`)
	}
	for name, with := range map[string]func() any{
		"a map":               func() any { return map[string]any{"title": " Pier "} },
		"a map with a file":   func() any { return map[string]any{"title": " Pier ", "Upload": drawing()} },
		"a struct":            func() any { return &poster{Image: media.Image{Title: " Pier "}} },
		"a struct and a file": func() any { return &poster{Image: media.Image{Title: " Pier ", Upload: drawing()}} },
	} {
		p := testutil.Stored(t, db, poster{Image: media.Image{Title: "Quay", OriginalFilename: "quay.svg", Upload: drawing()}})
		ok(t, db.Model(p).Updates(with()).Error)
		var stored poster
		if ok(t, db.First(&stored, p.ID).Error); stored.Stamp != "changed" || stored.Title != "Pier" {
			t.Errorf("Updates with %s: stored is %q with the stamp %q", name, stored.Title, stored.Stamp)
		}
	}
}

// voucher counts how many of them there are, as a method of the model can.
type voucher struct {
	ID        uint
	Name      string `json:"name"`
	DeletedAt gorm.DeletedAt
}

var vouchersDeleted []string

func (voucher) TableName() string   { return "vouchers" }
func (voucher) DisplayName() string { return "Vouchers" }

func (v *voucher) AfterDelete(*gorm.DB) error {
	vouchersDeleted = append(vouchersDeleted, v.Name)
	return nil
}

// GORM calls the methods of a model when somebody deletes an entry, and not once more a month later, when that leaves the trash bin.
func TestTheMethodsOfAModelHearOfADeletionOnce(t *testing.T) {
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&voucher{})
	project, env := trashEnv(t, gotail.Config{}, &section{})
	var entry any
	for _, name := range []string{"Boat", "Quay", "Tour"} {
		made := env.must(t, "POST", "snippets/vouchers", fmt.Sprintf(`{"name":%q}`, name))
		entry = env.must(t, "DELETE", fmt.Sprint("snippets/vouchers/", made["id"]), "")["trashed"]
	}
	if w, out := env.do(t, "DELETE", fmt.Sprint("/admin/api/trash/", entry), ""); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, out)
	}
	if out := env.must(t, "POST", "trash/empty", `{"newest":1000}`); out["deleted"] != 2.0 {
		t.Errorf("emptying the trash bin answers %v", out)
	}
	var left int64
	if err := project.DB().Unscoped().Model(&voucher{}).Count(&left).Error; err != nil || left != 0 || fmt.Sprint(vouchersDeleted) != "[Boat Quay Tour]" {
		t.Errorf("%d are left, and AfterDelete has heard of %q, %v", left, vouchersDeleted, err)
	}
}

type footnote struct {
	ID        uint
	Text      string
	SectionID uint
	Section   section `gorm:"constraint:OnDelete:CASCADE"`
}

// This is how guides/code.md writes a table that refers to a page. GORM would give the table of all pages the fields of this type.
func TestATableOfTheProjectRefersToAPage(t *testing.T) {
	p := newProject(t, gotail.Config{}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	columns := func() (n int) {
		found, err := p.DB().Migrator().ColumnTypes("gotail_pages")
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	before := columns()
	if err := p.DB().AutoMigrate(&footnote{}); err != nil || columns() != before {
		t.Errorf("%v, and the pages have %d columns instead of %d", err, columns(), before)
	}
	news := testutil.Stored(t, p.DB(), section{BasePage: page.BasePage{Title: "News"}})
	testutil.Stored(t, p.DB(), footnote{Text: "Nice", SectionID: news.ID})
	var found footnote
	if err := p.DB().Preload("Section").First(&found).Error; err != nil || found.Section.Title != "News" {
		t.Errorf("%+v, %v", found, err)
	}
}
