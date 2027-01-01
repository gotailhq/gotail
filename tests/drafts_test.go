package tests

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
)

// voyage has a field of every kind that the edit form has.
type voyage struct {
	page.BasePage `gorm:"embedded"`
	Harbour       string                      `json:"harbour"`
	Notes         richtext.RichText           `json:"notes"`
	Day           time.Time                   `json:"day" gotail:"date"`
	Leaves        *time.Time                  `json:"leaves"`
	At            time.Time                   `json:"at" gotail:"time"`
	Places        int                         `json:"places"`
	Price         *float64                    `json:"price"`
	Open          bool                        `json:"open"`
	Cover         *media.ImageRef             `json:"cover"`
	Captain       *snippet.Ref[captain]       `json:"captain"`
	Class         class                       `json:"class"`
	Back          *page.Ref[voyage]           `json:"back"`
	Body          streamfield.Schema[logbook] `json:"body"`
}

func (voyage) ContentType() string          { return "tests.Voyage" }
func (voyage) TemplatePath() string         { return "templates/voyage.html" }
func (voyage) AllowedParentTypes() []string { return nil }
func (voyage) AllowedChildTypes() []string  { return nil }

type class int

func (class) Choices() []class { return []class{0, 1, 2} }

type logbook struct{}

func (logbook) Blocks() []streamfield.Block { return []streamfield.Block{blocks.RichTextBlock{}} }

type captain struct {
	ID   uint
	Name string `json:"name"`
}

func (captain) TableName() string   { return "captains" }
func (captain) DisplayName() string { return "Captains" }

func newVoyages(t *testing.T) *previewed {
	t.Helper()
	snippet.RegisterSnippet(&captain{})
	t.Cleanup(snippet.ResetSnippets)
	p := newProject(t, gotail.Config{}, map[string]string{"voyage.html": "{{.Title}} from {{.Harbour}}"}, &voyage{})
	if _, err := newSuperuser(p, "ada@test.dev", "a-long-password", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	return &previewed{p, signIn(t, p.App, "ada@test.dev", "a-long-password")}
}

func (p *previewed) saves(id uint, vals map[string]string) {
	p.t.Helper()
	if w := p.ask("PUT", fmt.Sprintf("/admin/api/pages/%d", id), vals); w.Code != http.StatusOK {
		p.t.Fatal(w.Code, w.Body)
	}
}

func TestTheNewestRevisionWithGORM(t *testing.T) {
	p := newVoyages(t)
	defer hooks.Reset()
	db, ctx := p.DB(), context.Background()
	must := func(r *gorm.DB) {
		t.Helper()
		if r.Error != nil {
			t.Fatal(r.Error)
		}
	}
	shows := func(when, want string) {
		t.Helper()
		if code, body := p.visit("/north"); code != 200 || body != want {
			t.Errorf("%s: visitors get %d %q, want %q", when, code, body, want)
		}
	}
	v := &voyage{BasePage: page.BasePage{Title: "North", PublishedAt: new(time.Now())}, Harbour: "Odesa"}
	must(db.Create(v))
	shows("at first", "North from Odesa")

	// Code writes a draft, reads it again and puts it online.
	v.Harbour = "Izmail"
	must(db.Scopes(page.Revision()).Save(v))
	shows("with a draft", "North from Odesa")
	var draft, online voyage
	must(db.Scopes(page.Revision()).First(&draft, v.ID))
	must(db.First(&online, v.ID))
	if draft.Harbour != "Izmail" || online.Harbour != "Odesa" || !online.HasUnpublishedChanges || !draft.Live {
		t.Errorf("the draft is %+v, and online is %+v", draft, online)
	}
	var list []voyage
	must(db.Scopes(page.Revision()).Where("harbour = ?", "Odesa").Order("id").Find(&list)) // a condition looks at what is online
	var n int64
	must(db.Scopes(page.Revision()).Model(&voyage{}).Where("parent_id = ?", p.home.ID).Count(&n))
	if len(list) != 1 || list[0].Harbour != "Izmail" || n != 1 {
		t.Errorf("a list has %+v, and there are %d", list, n)
	}
	must(db.Save(&draft))
	shows("published", "North from Izmail")
	online = voyage{}
	if must(db.First(&online, v.ID)); online.HasUnpublishedChanges {
		t.Error("the draft is still there")
	}
	must(db.Scopes(page.Revision()).Model(&voyage{}).Where("id = ?", v.ID).Updates(map[string]any{"harbour": "Yalta", "title": "South"}))
	shows("with a draft by Update", "North from Izmail")
	must(db.Scopes(page.Revision()).First(&draft, v.ID))
	if draft.Harbour != "Yalta" || draft.Title != "South" {
		t.Errorf("the draft is %+v", draft)
	}

	// An editor asks for a review, and code publishes that draft.
	if err := pagesOf(p).Submit(ctx, &draft, 1, ""); err != nil {
		t.Fatal(err)
	}
	must(db.Save(&draft))
	if open, err := pagesOf(p).OpenReviews(ctx, []uint{v.ID}); err != nil || len(open) != 0 {
		t.Errorf("a review of nothing is open: %v, %v", open, err)
	}
	next := &voyage{BasePage: page.BasePage{Title: "East", PublishedAt: new(time.Now())}}
	must(db.Scopes(page.Revision()).Create(next))
	if next.Live || next.PublishedAt != nil {
		t.Errorf("a new draft is online: %+v", next)
	}
	must(db.Scopes(page.Revision()).Save([]*voyage{next, {BasePage: page.BasePage{Title: "West"}}}))

	var names []string
	for want, err := range map[string]error{
		"reads whole pages":      db.Scopes(page.Revision()).Model(&voyage{}).Pluck("title", &names).Error,
		"leave out Select":       db.Scopes(page.Revision()).Select("title").First(&online).Error,
		"only for reading it":    db.Scopes(page.Revision()).Delete(next).Error,
		"for reading and saving": db.Scopes(page.Revision(1)).Save(next).Error,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the error is %v, want one with %q", err, want)
		}
	}
}

func TestOldRevisionsWithGORM(t *testing.T) {
	p := newVoyages(t)
	db := p.DB()
	v := &voyage{BasePage: page.BasePage{Title: "North", PublishedAt: new(time.Now())}, Harbour: "Odesa"}
	if err := db.Create(v).Error; err != nil {
		t.Fatal(err)
	}
	full := map[string]string{
		"title": "North", "slug": "north", "harbour": " Odesa ", "notes": "<p>Take a <b>coat</b>.</p>", "day": "2026-05-01", "leaves": "2026-05-01T08:30", "at": "09:15",
		"places": "120", "price": "12.5", "open": "true", "cover": "3", "captain": "2", "class": "2", "back": "2", "meta_title": "To the north", "no_index": "true", "og_image_id": "4",
		"body": `{"items":[{"id":"a","type":"rich_text","value":"<p>Fog.</p>"}]}`,
	}
	empty := map[string]string{"title": "South", "slug": "south", "harbour": "Yalta", "notes": "", "day": "2026-06-01", "leaves": "", "at": "10:00", "places": "1", "price": "",
		"open": "", "cover": "", "captain": "0", "class": "0", "back": "0", "meta_title": "", "no_index": "", "og_image_id": "", "body": `{"items":[]}`}
	var want []voyage
	for _, vals := range []map[string]string{full, empty} {
		p.saves(v.ID, vals)
		var draft voyage
		if err := db.Scopes(page.Revision()).First(&draft, v.ID).Error; err != nil {
			t.Fatal(err)
		}
		want = append(want, draft)

		// What code saves is in the history like what an editor saves.
		if err := db.Scopes(page.Revision()).Save(&draft).Error; err != nil {
			t.Fatal(err)
		}
		var last []versioning.Revision
		if err := db.Order("id DESC").Limit(2).Find(&last).Error; err != nil || len(last) != 2 {
			t.Fatal(len(last), err)
		}
		byCode, _ := last[0].Content()
		byEditor, _ := last[1].Content()
		if diff := versioning.Diff(byEditor, byCode); len(diff) > 0 || len(byCode) != len(byEditor) || last[0].Comment != "Saved by a program" || last[0].Status != last[1].Status {
			t.Errorf("the editor has saved %s (%s), and the program %s (%s)", last[1].Data, last[1].Status, last[0].Data, last[0].Status)
		}
		if err := db.Delete(&last[0]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if first := want[0]; first.Places != 120 || first.Cover == nil || first.Leaves == nil || len(first.Body.Blocks()) != 1 {
		t.Fatalf("the editor has saved %+v", first)
	}
	var versions []versioning.Revision
	if err := db.Where("content_type = ? AND object_id = ?", v.ContentType(), v.ID).Order("id").Find(&versions).Error; err != nil || len(versions) != 2 {
		t.Fatal(len(versions), err)
	}
	for i, version := range versions {
		var got voyage
		if err := db.Scopes(page.Revision(version.ID)).First(&got, v.ID).Error; err != nil {
			t.Fatal(err)
		}
		if is, was := contentText(&got), contentText(&want[i]); is != was {
			t.Errorf("version %d is\n%s\nwant\n%s", i, is, was)
		}
	}
	var old voyage
	if err := db.Scopes(page.Revision(versions[0].ID)).First(&old, v.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Save(&old).Error; err != nil {
		t.Fatal(err)
	}
	if code, body := p.visit("/north"); code != 200 || body != "North from  Odesa " {
		t.Errorf("an old version is online as %d %q", code, body)
	}
	if err := db.Scopes(page.Revision(4711)).First(&old, v.ID).Error; err == nil || !strings.Contains(err.Error(), "has no revision 4711") {
		t.Errorf("a version that is not there: %v", err)
	}
}

// contentText is all that an editor can change.
func contentText(v *voyage) string {
	var b strings.Builder
	for _, name := range []string{"Title", "Slug", "MetaTitle", "NoIndex", "Harbour", "Notes", "Day", "At", "Places", "Open", "Body"} {
		value := fmt.Sprintf("%+v", map[string]any{"Title": v.Title, "Slug": v.Slug, "MetaTitle": v.MetaTitle, "NoIndex": v.NoIndex, "Harbour": v.Harbour, "Notes": v.Notes,
			"Day": v.Day.UTC(), "At": v.At.UTC(), "Places": v.Places, "Open": v.Open, "Body": testutil.ItemsOf(v.Body)}[name])
		fmt.Fprintf(&b, "%s: %s\n", name, value)
	}
	fmt.Fprintln(&b, v.Class, v.Back != nil && *v.Back == 2)
	if v.Leaves != nil && v.Price != nil && v.Cover != nil && v.Captain != nil && v.OGImageID != nil {
		fmt.Fprintln(&b, v.Leaves.UTC(), *v.Price, *v.Cover, *v.Captain, *v.OGImageID)
	} else {
		fmt.Fprintln(&b, v.Leaves, v.Price, v.Cover, v.Captain, v.OGImageID)
	}
	return b.String()
}
