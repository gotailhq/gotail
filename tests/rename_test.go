package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/core/versioning"
	"gotail.org/internal/logs"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

// Report and Critic are embedded, so that every version of a project has them with the same table.
type Report struct{ page.BasePage }

func (Report) ContentType() string          { return "news.Report" }
func (Report) TemplatePath() string         { return "" }
func (Report) AllowedParentTypes() []string { return nil }
func (Report) AllowedChildTypes() []string  { return nil }

type Critic struct {
	ID   uint
	Name string
}

func (Critic) TableName() string   { return "critics" }
func (Critic) DisplayName() string { return "Critics" }

type (
	reportBefore struct {
		Report
		Summary string `json:"summary"`
		Words   int    `json:"words" gorm:"index"`
	}
	reportNow struct {
		Report
		Teaser string `json:"teaser" gotail:"was=summary"`
		Length int    `json:"length" gorm:"index" gotail:"min=0,was=words"`
	}
	reportForgetful struct {
		Report
		Teaser string `json:"teaser"`
		Length int    `json:"length" gorm:"index"`
	}
	reportWithBoth struct {
		Report
		Teaser  string `json:"teaser" gotail:"was=summary"`
		Summary string `json:"summary"`
		Words   int    `json:"words"`
	}
	criticBefore struct {
		Critic
		Bio string `json:"bio"`
	}
	criticNow struct {
		Critic
		About string `json:"about" gotail:"was=bio"`
	}
)

// In these the names for JSON are others than those of the columns.
type (
	letterBefore struct {
		Report
		Body string `json:"content"`
		Lead string `json:"lead"`
	}
	letterNow struct {
		Report
		Text string `json:"text" gotail:"was=body"`
		Lead string `json:"intro"` // which is still the same column
	}
	letterLater struct {
		Report
		Words string `json:"message" gotail:"was=text"`
		Lead  string `json:"beginning"`
	}
)

// versionOf starts another version of a project on the database that is there. log is what it says.
func versionOf(t *testing.T, db *gorm.DB, p page.PageInterface, critic snippet.SnippetInterface) (project *project, log string) {
	t.Helper()
	var out bytes.Buffer
	snippet.ResetSnippets()
	if critic != nil {
		snippet.RegisterSnippet(critic)
	}
	cfg := gotail.Config{DB: db, SecretKey: testutil.SecretKey, Logger: slog.New(slog.NewTextHandler(&out, nil))}
	project = startProject(t, cfg, nil, p)
	project.Close()
	logs.UseDefault(nil)
	return project, out.String()
}

func TestARenamedFieldKeepsItsContent(t *testing.T) {
	defer snippet.ResetSnippets()
	t.Chdir(t.TempDir())
	ctx, db := context.Background(), testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportBefore{}, &criticBefore{})
	fog, rain, gone := &reportBefore{Summary: "Fog", Words: 3}, &reportBefore{Summary: "Rain", Words: 5}, &reportBefore{Summary: "Hail", Words: 7}
	for slug, p := range map[string]*reportBefore{"fog": fog, "rain": rain, "gone": gone} {
		before.publish(before.home, slug, p)
	}
	for p, summary := range map[*reportBefore]string{rain: "Storm", gone: `A "summary" of hail`} {
		draft, err := pagesOf(before).GetDraft(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		draft.(*reportBefore).Summary = summary
		if err := pagesOf(before).SavePage(ctx, draft); err != nil {
			t.Fatal(err)
		}
	}
	if err := pagesOf(before).DeletePage(ctx, &gone.BasePage, false); err != nil {
		t.Fatal(err)
	}
	for _, summary := range []string{"Mist", "Fog"} {
		if _, err := versioning.NewStore(db).CreateRevision(ctx, "news.Report", fog.ID, map[string]any{"title": "Fog", "summary": summary, "words": 3}, 1, "", "draft"); err != nil {
			t.Fatal(err)
		}
	}
	ada := &criticBefore{Critic: Critic{Name: "Ada"}, Bio: "She has seen every play."}
	if err := db.Create(ada).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := versioning.NewStore(db).CreateRevision(ctx, search.SnippetKey("critics"), ada.ID, map[string]any{"name": "Ada", "bio": "New here."}, 1, "", ""); err != nil {
		t.Fatal(err)
	}

	for start := range 3 {
		now, log := versionOf(t, db, &reportNow{}, &criticNow{})
		if said := strings.Contains(log, "a field gets its new name"); said != (start == 0) {
			t.Errorf("at start %d the log has %s", start, log)
		}
		var pages []reportNow
		if err := db.Where("slug IN ?", []string{"fog", "rain"}).Order("slug").Find(&pages).Error; err != nil {
			t.Fatal(err)
		}
		if len(pages) != 2 || pages[0].Teaser != "Fog" || pages[0].Length != 3 || pages[1].Teaser != "Rain" {
			t.Errorf("visitors get %+v", pages)
		}
		draft, err := pagesOf(now).GetDraft(ctx, rain.ID)
		if err != nil {
			t.Fatal(err)
		}
		if d := draft.(*reportNow); d.Teaser != "Storm" || d.Length != 5 || !d.HasUnpublishedChanges {
			t.Errorf("the draft is %q with %d words", d.Teaser, d.Length)
		}
		var versions []versioning.Revision
		if err := db.Order("id").Find(&versions).Error; err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, v := range versions {
			var content map[string]any
			if err := json.Unmarshal(v.Data, &content); err != nil {
				t.Fatal(err)
			}
			if content["summary"] != nil || content["words"] != nil || content["bio"] != nil {
				t.Errorf("a version still has %s", v.Data)
			}
			for _, name := range []string{"teaser", "about"} {
				if text, ok := content[name].(string); ok {
					texts = append(texts, text)
				}
			}
		}
		if got := strings.Join(texts, ", "); got != "Mist, Fog, New here." {
			t.Errorf("the versions have %s", got)
		}
		var critic criticNow
		if err := db.First(&critic).Error; err != nil || critic.About != ada.Bio {
			t.Errorf("the critic is %q, %v", critic.About, err)
		}
	}

	now, _ := versionOf(t, db, &reportNow{}, &criticNow{})
	var e trash.Entry
	if err := db.Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	back, err := pagesOf(now).RestorePage(ctx, e.ID, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var restored reportNow
	if err := db.First(&restored, back.Page.ID).Error; err != nil || restored.Teaser != "Hail" || restored.Length != 7 {
		t.Errorf("from the trash comes %q with %d words, %v", restored.Teaser, restored.Length, err)
	}
	if draft, err := pagesOf(now).GetDraft(ctx, back.Page.ID); err != nil || draft.(*reportNow).Teaser != `A "summary" of hail` {
		t.Errorf("its draft is %+v, %v", draft, err)
	}

	// One start is enough. After it the tag does not need the old name any more.
	versionOf(t, db, &reportForgetful{}, nil)
	var plain reportForgetful
	if err := db.First(&plain, fog.ID).Error; err != nil || plain.Teaser != "Fog" || plain.Length != 3 {
		t.Errorf("without the old name in the tag the page has %q and %d words, %v", plain.Teaser, plain.Length, err)
	}

	// Whoever goes back to the old name does the same the other way round.
	type reportAgain struct {
		Report
		Summary string `json:"summary" gotail:"was=teaser"`
	}
	versionOf(t, db, &reportAgain{}, nil)
	var again reportAgain
	if err := db.First(&again, fog.ID).Error; err != nil || again.Summary != "Fog" {
		t.Errorf("the old name has %q, %v", again.Summary, err)
	}
}

func TestOldVersionsKnowTheirFieldsByTheirColumns(t *testing.T) {
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	cookie := ""
	project := func(p page.PageInterface) *testEnv {
		app := start(t, db, p)
		if cookie == "" {
			if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
				t.Fatal(err)
			}
			cookie = signIn(t, app, "admin@test.dev", "pw-admin")
		}
		return &testEnv{app: app, cookie: cookie}
	}
	valuesOf := func(answer map[string]any) map[string]string {
		values := map[string]string{}
		for _, f := range answer["fields"].([]any) {
			field := f.(map[string]any)
			values[field["name"].(string)], _ = field["value"].(string)
		}
		return values
	}
	e := project(&letterBefore{})
	id := fmt.Sprint(e.must(t, "POST", "pages", `{"parent":"2","content_type":"news.Report","title":"Fog","slug":"fog"}`)["id"])
	for _, n := range []string{"first", "second", "third"} {
		form := valuesOf(e.must(t, "GET", "pages/"+id, ""))
		form["content"], form["lead"] = n+" body", n+" lead"
		body, _ := json.Marshal(form)
		e.must(t, "PUT", "pages/"+id, string(body))
	}
	var versions []versioning.Revision
	if err := db.Order("id").Find(&versions, "content_type = ?", "news.Report").Error; err != nil || len(versions) < 4 {
		t.Fatal(len(versions), err)
	}
	first, second := versions[len(versions)-3], versions[len(versions)-2]
	if string(first.Columns) == "" { // PostgreSQL adds a space
		t.Error("a version does not have the column of content")
	}
	// One from before there were such columns.
	if err := db.Model(&first).UpdateColumn("columns", nil).Error; err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		project    page.PageInterface
		body, lead string
	}{{&letterNow{}, "text", "intro"}, {&letterLater{}, "message", "beginning"}} {
		e = project(step.project)
		for want, version := range map[string]versioning.Revision{"first": first, "second": second} {
			e.must(t, "POST", fmt.Sprintf("pages/%s/revisions/%d/restore", id, version.ID), "")
			form := valuesOf(e.must(t, "GET", "pages/"+id, ""))
			if form[step.body] != want+" body" || form[step.lead] != want+" lead" {
				t.Errorf("%T: the %s version has %q and %q", step.project, want, form[step.body], form[step.lead])
			}
		}
	}
}

func TestARenamedFieldKeepsItsContentInALargeSection(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, db := context.Background(), testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportBefore{}, nil)
	first := &reportBefore{Summary: "Hail"}
	before.publish(before.home, "first", first)
	first.Summary = "Storm"
	if err := pagesOf(before).SavePage(ctx, first); err != nil {
		t.Fatal(err)
	}
	copies := " FROM gotail_pages p WHERE p.slug LIKE 'copy%'"
	for _, sql := range []string{
		`INSERT INTO gotail_pages (path, depth, title, slug, content_type) WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 250)
			SELECT '` + string(first.Path) + `.copy' || i, 2, 'Copy', 'copy' || i, 'news.Report' FROM n`,
		"INSERT INTO news_report (base_id, summary, words) SELECT p.id, 'Hail', 3" + copies,
		"INSERT INTO gotail_page_drafts (page_id, slug, data, updated_at) SELECT p.id, p.slug, (SELECT data FROM gotail_page_drafts), '2026-05-01'" + copies,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := pagesOf(before).DeletePage(ctx, &first.BasePage, true); err != nil {
		t.Fatal(err)
	}
	var e trash.Entry
	if err := db.Take(&e, "kind = ?", trash.Page).Error; err != nil {
		t.Fatal(err)
	}

	now, _ := versionOf(t, db, &reportNow{}, nil)
	if _, err := pagesOf(now).RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	var pages, drafts int64
	err := errors.Join(db.Table("news_report").Where("teaser = 'Hail'").Count(&pages).Error,
		db.Table("gotail_page_drafts").Where(`data LIKE '%"teaser":%Storm%' AND data NOT LIKE '%"summary":%'`).Count(&drafts).Error)
	if err != nil || pages != 251 || drafts != 251 {
		t.Errorf("%d pages and %d drafts have their text under the new name, %v, want 251", pages, drafts, err)
	}
}

func TestAnOldNameThatIsUsedAgain(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, db := context.Background(), testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportBefore{}, nil)
	fog := &reportBefore{Summary: "Fog"}
	before.publish(before.home, "fog", fog)
	for start := range 3 {
		now, _ := versionOf(t, db, &reportWithBoth{}, nil)
		var p reportWithBoth
		if err := db.First(&p, fog.ID).Error; err != nil || p.Teaser != "Fog" || start > 0 && p.Summary != "Another text" {
			t.Fatalf("at start %d the page has %q and %q, %v", start, p.Teaser, p.Summary, err)
		}
		p.Summary = "Another text"
		if err := pagesOf(now).Publish(ctx, &p); err != nil {
			t.Fatal(err)
		}
	}
}

// People work with the new version for a while, before anybody tells it the old name. Nothing of theirs is online in the new field.
func TestAnOldNameThatComesLate(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, db := context.Background(), testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportBefore{}, nil)
	pages := map[string]uint{}
	for _, slug := range []string{"saved", "corrected", "published", "deleted", "anew", "left-alone"} {
		p := &reportBefore{Summary: slug + " online"}
		before.publish(before.home, slug, p)
		pages[slug] = p.ID
		if slug == "corrected" { // which has no draft yet
			continue
		}
		p.Summary = slug + " draft"
		if err := pagesOf(before).SavePage(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	then, _ := versionOf(t, db, &reportForgetful{}, nil)
	drafts := map[string]*reportForgetful{}
	for slug, id := range pages {
		p, err := pagesOf(then).GetDraft(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		drafts[slug] = p.(*reportForgetful)
		drafts[slug].Title = "Another title"
	}
	drafts["anew"].Teaser = "written anew"
	if err := errors.Join(
		pagesOf(then).SavePage(ctx, drafts["saved"]),
		pagesOf(then).SavePage(ctx, drafts["corrected"]),
		pagesOf(then).Publish(ctx, drafts["published"]),
		pagesOf(then).DeletePage(ctx, &drafts["deleted"].BasePage, false),
		pagesOf(then).SavePage(ctx, drafts["anew"]),
	); err != nil {
		t.Fatal(err)
	}

	now, _ := versionOf(t, db, &reportNow{}, nil)
	var e trash.Entry
	if err := db.Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := pagesOf(now).RestorePage(ctx, e.ID, nil, true); err != nil {
		t.Fatal(err)
	}
	for slug, want := range map[string][2]string{
		"saved":      {"saved online", "saved draft"},
		"corrected":  {"corrected online", "corrected online"},
		"published":  {"published online", "published online"},
		"deleted":    {"deleted online", "deleted draft"},
		"anew":       {"anew online", "written anew"},
		"left-alone": {"left-alone online", "left-alone draft"},
	} {
		var online reportNow
		draft, err := pagesOf(now).GetDraft(ctx, pages[slug])
		if err := errors.Join(err, db.First(&online, pages[slug]).Error); err != nil {
			t.Fatal(err)
		}
		if got := [2]string{online.Teaser, draft.(*reportNow).Teaser}; got != want {
			t.Errorf("the page %q has %q, want %q", slug, got, want)
		}
	}
}

// The guide says what to do then.
func TestAnOldNameAndANewOneWithContent(t *testing.T) {
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportBefore{}, nil)
	before.publish(before.home, "fog", &reportBefore{Summary: "Fog", Words: 3})
	then, _ := versionOf(t, db, &reportForgetful{}, nil)
	then.publish(then.home, "mist", &reportForgetful{Teaser: "Mist"})
	for _, want := range []string{"fog, mist Mist", "fog Fog, mist Mist"} {
		_, log := versionOf(t, db, &reportNow{}, nil)
		var pages []reportNow
		if err := db.Order("slug").Find(&pages, "slug IN ?", []string{"fog", "mist"}).Error; err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range pages {
			got = append(got, strings.TrimSpace(p.Slug+" "+p.Teaser))
		}
		if strings.Join(got, ", ") != want || pages[0].Length != 3 {
			t.Errorf("the pages are %q, want %s", got, want)
		}
		if said := strings.Contains(log, "because it has some already"); said != (want == "fog, mist Mist") {
			t.Errorf("the log has %s", log)
		}
		if want == "fog, mist Mist" {
			for _, sql := range []string{"DROP VIEW IF EXISTS page_news_report", "UPDATE news_report SET summary = teaser WHERE teaser <> ''", "ALTER TABLE news_report DROP COLUMN teaser"} {
				if err := db.Exec(sql).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

// A project may open its database with other settings than ours.
func TestAChangeThatNeedsASecondTry(t *testing.T) {
	type reportInMinutes struct {
		Report
		Teaser  string  `json:"teaser" gotail:"was=summary"`
		Minutes float64 `json:"minutes" gotail:"was=words"` // for a column with another type our view has to go first
	}
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t).Session(&gorm.Session{DisableNestedTransaction: true, SkipDefaultTransaction: true, PrepareStmt: true})
	before, _ := versionOf(t, db, &reportBefore{}, nil)
	fog := &reportBefore{Summary: "Fog", Words: 3}
	before.publish(before.home, "fog", fog)
	versionOf(t, db, &reportInMinutes{}, nil)
	var p reportInMinutes
	if err := db.First(&p, fog.ID).Error; err != nil || p.Teaser != "Fog" || p.Minutes != 3 {
		t.Errorf("the page has %q and %v, %v", p.Teaser, p.Minutes, err)
	}
}

// Play is embedded in every version of a snippet that refers to a critic. It comes first in the order of the types.
type Play struct{ ID uint }

func (Play) TableName() string   { return "all_plays" }
func (Play) DisplayName() string { return "Plays" }

func TestARenamedFieldThatAnotherModelRefersTo(t *testing.T) {
	type playBefore struct {
		Play
		CriticID uint
		Critic   criticBefore `json:"-" gorm:"constraint:OnDelete:CASCADE"`
	}
	type playNow struct {
		Play
		CriticID uint
		Critic   criticNow `json:"-" gorm:"constraint:OnDelete:CASCADE"`
	}
	defer snippet.ResetSnippets()
	t.Chdir(t.TempDir())
	ctx, db := context.Background(), testutil.NewTestDB(t)
	start := func(types ...snippet.SnippetInterface) {
		snippet.ResetSnippets()
		for _, s := range types {
			snippet.RegisterSnippet(s)
		}
		startProject(t, gotail.Config{DB: db, SecretKey: testutil.SecretKey}, nil, &reportBefore{}).Close()
	}
	start(&playBefore{}, &criticBefore{})
	ada := &criticBefore{Critic: Critic{Name: "Ada"}, Bio: "She has seen every play."}
	if err := db.Create(ada).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := versioning.NewStore(db).CreateRevision(ctx, search.SnippetKey("critics"), ada.ID, map[string]any{"bio": "New here."}, 1, "", ""); err != nil {
		t.Fatal(err)
	}
	start(&playNow{}, &criticNow{})
	var critic criticNow
	var version string
	if err := errors.Join(db.First(&critic).Error, db.Raw("SELECT CAST(data AS text) FROM gotail_revisions WHERE content_type = ?", search.SnippetKey("critics")).Scan(&version).Error); err != nil {
		t.Fatal(err)
	}
	if critic.About != ada.Bio || !strings.Contains(version, "about") {
		t.Errorf("the critic is %q, and an old version %s", critic.About, version)
	}
}

type (
	reportByOne struct {
		Report
		Author snippet.Ref[Critic] `json:"author"`
		Column column              `json:"column"`
		Cover  *media.ImageRef     `json:"cover"`
	}
	reportByMany struct {
		Report
		Authors []snippet.Ref[Critic] `json:"authors" gotail:"was=author"`
		Column  []column              `json:"column"`
		Cover   []media.ImageRef      `json:"cover"`
	}
	reportInJSON struct {
		Report
		Authors []snippet.Ref[Critic] `json:"authors" gorm:"type:jsonb"`
		Column  []column              `json:"column" gorm:"type:jsonb"`
	}
	reportInStars struct {
		Report
		Column []stars `json:"column"`
	}
	criticOfOne struct {
		Critic
		Column column
	}
	criticOfMany struct {
		Critic
		Column []column `gorm:"json"`
		Dots   []dot    `gorm:"json"` // JSON has a text for them: "AQM="
	}
	dot   uint8
	ratio float64
)

func (dot) Choices() []dot     { return []dot{1, 2, 3} }
func (ratio) Choices() []ratio { return []ratio{0.5, 1.5} }

// A story had one author, and now it can have several: the one from before is the first of them.
func TestOneValueBecomesAList(t *testing.T) {
	defer snippet.ResetSnippets()
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportByOne{}, &criticOfOne{})
	if err := db.Create(&criticOfOne{Critic: Critic{Name: "Ada"}, Column: sport}).Error; err != nil {
		t.Fatal(err)
	}
	fog := &reportByOne{Author: 7, Column: news, Cover: new(media.ImageRef(3))}
	before.publish(before.home, "fog", fog)
	fog.Author, fog.Column = 8, "Crime" // which is gone from the code
	if err := db.Scopes(page.Revision()).Save(fog).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		versionOf(t, db, &reportByMany{}, &criticOfMany{})
		var online, draft, version reportByMany
		var critic criticOfMany
		var rev versioning.Revision
		if err := errors.Join(
			db.First(&online, `authors LIKE '%"7"%' AND "column" LIKE '%"News"%'`).Error, // as the reference says that one can look for them
			db.Scopes(page.Revision()).First(&draft, fog.ID).Error,
			db.Last(&rev, "object_id = ?", fog.ID).Error,
			db.Scopes(page.Revision(rev.ID)).First(&version, fog.ID).Error,
			db.First(&critic).Error,
		); err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprint(online.Authors, online.Column, online.Cover, draft.Authors, draft.Column, draft.Cover, version.Authors, version.Column, version.Cover, critic.Column)
		if want := "[7] [News] [3] [8] [Crime] [3] [8] [Crime] [3] [Sport]"; got != want {
			t.Errorf("they are %s, want %s", got, want)
		}
		critic.Dots = []dot{1, 3}
		if err := db.Save(&critic).Error; err != nil {
			t.Fatal(err)
		}
	}
	var home reportByMany
	if err := db.First(&home, before.home.ID).Error; err != nil || len(home.Authors)+len(home.Column)+len(home.Cover) > 0 {
		t.Errorf("a page without any has %+v, %v", home, err)
	}
	defer func() {
		if why := fmt.Sprint(recover()); !strings.Contains(why, `the column "column" of "news_report" is []tests.stars now, and "[\"News\"]" does not fit`) {
			t.Errorf("a start with numbers in place of texts says %s", why)
		}
	}()
	versionOf(t, db, &reportInStars{}, &criticOfMany{})
}

// On a page a list needs no tag, but it may have one.
func TestOneValueInADraftBecomesAListWithATag(t *testing.T) {
	type reportBefore struct {
		Report
		Author snippet.Ref[Critic] `json:"author"`
		Column column              `json:"column"`
		Cover  *media.ImageRef     `json:"cover"`
		Ratio  ratio               `json:"ratio"`
	}
	type reportNow struct {
		Report
		Authors []snippet.Ref[Critic] `json:"authors" gorm:"json" gotail:"was=author"`
		Column  []column              `json:"column" gorm:"json"`
		Cover   []media.ImageRef      `json:"cover" gorm:"serializer:json"`
		Ratio   []ratio               `json:"ratio"`
	}
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportBefore{}, nil)
	fog := &reportBefore{Author: 7, Column: news, Cover: new(media.ImageRef(3)), Ratio: 0.5}
	before.publish(before.home, "fog", fog)
	fog.Author, fog.Column, fog.Cover, fog.Ratio = 8, sport, nil, 1.5
	if err := db.Scopes(page.Revision()).Save(fog).Error; err != nil {
		t.Fatal(err)
	}
	versionOf(t, db, &reportNow{}, nil)
	var online, draft reportNow
	if err := errors.Join(db.First(&online, fog.ID).Error, db.Scopes(page.Revision()).First(&draft, fog.ID).Error); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(online.Authors, online.Column, online.Cover, online.Ratio, draft.Authors, draft.Column, draft.Cover, draft.Ratio)
	if want := "[7] [News] [3] [0.5] [8] [Sport] [] [1.5]"; got != want {
		t.Errorf("they are %s, want %s", got, want)
	}
}

// Several topics cannot become one, and visitors do not read ["News"].
func TestAListDoesNotFitInOneValue(t *testing.T) {
	type reportWithList struct {
		Report
		Column []column `json:"column"`
	}
	type reportWithOne struct {
		Report
		Column *column `json:"column"`
	}
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportWithList{}, nil)
	fog := &reportWithList{Column: []column{news}}
	before.publish(before.home, "fog", fog)
	fog.Column = []column{sport}
	if err := db.Scopes(page.Revision()).Save(fog).Error; err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if why := fmt.Sprint(recover()); !strings.Contains(why, `the column "column" of "news_report" is tests.column now, and "[\"News\"]" does not fit`) {
				t.Errorf("a start with one choice in place of a list says %s", why)
			}
		}()
		versionOf(t, db, &reportWithOne{}, nil)
	}()
	if err := db.Exec(`UPDATE news_report SET "column" = CASE "column" WHEN '["News"]' THEN 'News' END`).Error; err != nil {
		t.Fatal(err)
	}
	versionOf(t, db, &reportWithOne{}, nil)
	var online, draft reportWithOne
	if err := errors.Join(db.First(&online, fog.ID).Error, db.Scopes(page.Revision()).First(&draft, fog.ID).Error); err != nil || *online.Column != news || *draft.Column != news {
		t.Errorf("then the page has %v and its draft %v, %v", online.Column, draft.Column, err)
	}
}

func TestAListGetsAColumnWithJSONB(t *testing.T) {
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	before, _ := versionOf(t, db, &reportByMany{}, nil)
	before.publish(before.home, "fog", &reportByMany{Authors: []snippet.Ref[Critic]{7, 8}, Column: []column{news}})
	versionOf(t, db, &reportInJSON{}, nil)
	var fog reportInJSON
	if err := db.First(&fog, "slug = ?", "fog").Error; err != nil || fmt.Sprint(fog.Authors, fog.Column) != "[7 8] [News]" {
		t.Errorf("the lists are %v and %v, %v", fog.Authors, fog.Column, err)
	}
}

func TestAnOldVersionWithOneValueComesBackAsAList(t *testing.T) {
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	app := start(t, db, &reportByOne{})
	if _, err := app.CreateSuperuser("admin@test.dev", "pw-admin", "Admin", "User"); err != nil {
		t.Fatal(err)
	}
	e := &testEnv{app: app, cookie: signIn(t, app, "admin@test.dev", "pw-admin")}
	path := fmt.Sprint("pages/", e.must(t, "POST", "pages", `{"parent":"2","content_type":"news.Report","title":"Fog","slug":"fog"}`)["id"])
	e.must(t, "PUT", path, `{"author":"7","column":"News"}`)
	e.must(t, "PUT", path, `{"author":"8","column":"Sport"}`)
	var versions []versioning.Revision
	if err := db.Order("id DESC").Limit(2).Find(&versions).Error; err != nil {
		t.Fatal(err)
	}
	e.app = start(t, db, &reportByMany{})
	first := fmt.Sprint(versions[1].ID)
	if changes := fmt.Sprint(e.must(t, "GET", path+"/revisions/diff?from="+first+"&to=current", "")["changes"]); !strings.Contains(changes, "new:Sport old:News") {
		t.Errorf("the comparison says %s", changes)
	}
	e.must(t, "POST", path+"/revisions/"+first+"/restore", "")
	if fields := fmt.Sprint(e.must(t, "GET", path, "")["fields"]); !strings.Contains(fields, `value:["7"]`) || !strings.Contains(fields, `value:["News"]`) {
		t.Errorf("the form has %s", fields)
	}
}

// The image model of a project, in two versions with the same table.
type (
	photoBefore struct {
		media.Image `gorm:"embedded"`
		Credit      string `json:"credit"`
	}
	photoNow struct {
		media.Image  `gorm:"embedded"`
		Photographer string `json:"photographer" gotail:"was=credit"`
	}
)

func (photoBefore) TableName() string { return "photos" }
func (photoNow) TableName() string    { return "photos" }

func TestARenamedFieldOfAnImage(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, db := context.Background(), testutil.NewTestDB(t)
	start := func(model media.ImageModel) *project {
		p := startProject(t, gotail.Config{DB: db, SecretKey: testutil.SecretKey, ImageModel: model}, nil, &reportBefore{})
		p.Close()
		return p
	}
	before := start(&photoBefore{})
	var ids []uint
	for range 2 {
		var picture bytes.Buffer
		if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		uploaded := testutil.Stored(t, before.DB(), media.Image{Title: "Quay", Upload: &picture})
		if err := db.Model(&photoBefore{}).Where("id = ?", uploaded.ID).Update("credit", "Yann").Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, uploaded.ID)
	}
	if err := mediaOf(before).Delete(ctx, ids[1]); err != nil {
		t.Fatal(err)
	}
	now := start(&photoNow{})
	var e trash.Entry
	if err := db.Take(&e).Error; err != nil {
		t.Fatal(err)
	}
	if err := mediaOf(now).Restore(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	var photos []photoNow
	if err := db.Find(&photos, ids).Error; err != nil || len(photos) != 2 || photos[0].Photographer != "Yann" || photos[1].Photographer != "Yann" {
		t.Errorf("the pictures are %+v, %v", photos, err)
	}
}

// The guide promises that the version from before still runs when a new one does not start.
func TestARefusedStartLeavesTheImagesAsTheyWere(t *testing.T) {
	type reportWithATime struct {
		Report
		Summary *time.Time `json:"summary"`
	}
	t.Chdir(t.TempDir())
	db := testutil.NewTestDB(t)
	var log bytes.Buffer
	start := func(model media.ImageModel, report page.PageInterface) *project {
		cfg := gotail.Config{DB: db, SecretKey: testutil.SecretKey, ImageModel: model, Logger: slog.New(slog.NewTextHandler(&log, nil))}
		p := startProject(t, cfg, nil, report)
		p.Close()
		return p
	}
	defer logs.UseDefault(nil)
	before := start(&photoBefore{}, &reportBefore{})
	before.publish(before.home, "market", &reportBefore{Summary: "Saturday at eight"})
	if err := db.Create(&photoBefore{Image: media.Image{Title: "Quay", File: "quay.png"}, Credit: "Yann"}).Error; err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if why := fmt.Sprint(recover()); !strings.Contains(why, "does not fit") {
				t.Errorf("the start says %s", why)
			}
		}()
		start(&photoNow{}, &reportWithATime{})
	}()
	start(&photoBefore{}, &reportBefore{})
	var photo photoBefore
	if err := db.Take(&photo).Error; err != nil || photo.Credit != "Yann" {
		t.Errorf("the version from before has %+v, %v", photo, err)
	}

	// The log of the project hears of the images as well.
	if err := db.Exec("ALTER TABLE photos ADD COLUMN photographer text").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE photos SET photographer = 'Ada'").Error; err != nil {
		t.Fatal(err)
	}
	log.Reset()
	start(&photoNow{}, &reportBefore{})
	if !strings.Contains(log.String(), "photographer") {
		t.Errorf("the log does not say why the photographers are not who they were: %s", &log)
	}
}
