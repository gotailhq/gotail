package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
)

type gazette struct {
	page.BasePage
	Body streamfield.Schema[gazetteBody] `json:"body"`
}

func (gazette) ContentType() string  { return "tests.Gazette" }
func (gazette) TemplatePath() string { return "templates/gazette.html" }

type gazetteBody struct{}

func (gazetteBody) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.RichTextBlock{}, blocks.ImageChooserBlock{}, shipBox{}}
}

type shipBox struct {
	Title string
	Crew  int
	Aside streamfield.Schema[shipNotes]
}

func (shipBox) Type() string         { return "ship_box" }
func (shipBox) TemplatePath() string { return "templates/ship.html" }

type shipNotes struct{}

func (shipNotes) Blocks() []streamfield.Block { return []streamfield.Block{blocks.CharBlock{}} }

// Blocks are structs of the project: it reads them, changes them, and saves the page.
func TestBlocksWithGORM(t *testing.T) {
	db := newProject(t, gotail.Config{}, map[string]string{"gazette.html": `{{.Body.HTML}}`, "ship.html": `({{.Title}} {{.Crew}}{{.Aside.HTML}})`}, &gazette{}).DB()
	defer hooks.Reset()
	g := gazette{BasePage: page.BasePage{Title: "Harbour", PublishedAt: new(time.Now())}}
	marie := shipBox{Title: "The Marie", Crew: 3}
	if err := errors.Join(marie.Aside.Append(blocks.CharBlock{Value: "Old"}), g.Body.Append(blocks.RichTextBlock{HTML: "<p>Fog.</p>"}), g.Body.Append(marie), db.Create(&g).Error); err != nil {
		t.Fatal(err)
	}
	// What is in the database from before: a type that is gone, one with a field that is gone, and a value of another kind.
	const gone, more, wrong = `{"type":"gone","value":{"a":1}}`, `{"type":"ship_box","value":{"aside":{"items":[{"type":"gone","value":2}]},"crew":5,"flag":"red","title":"The Anna"}}`, `{"type":"ship_box","value":{"crew":"many","title":"The Ida"}}`
	stored := func() (raw string) {
		t.Helper()
		if err := db.Table("tests_gazette").Where("base_id = ?", g.ID).Select("CAST(body AS text)").Scan(&raw).Error; err != nil {
			t.Fatal(err)
		}
		var content any // PostgreSQL has its own spaces, and its own order of the names
		if err := json.Unmarshal([]byte(raw), &content); err != nil {
			t.Fatal(err)
		}
		same, _ := json.Marshal(content)
		return string(same)
	}
	read := func() (now gazette) {
		t.Helper()
		if err := db.First(&now, g.ID).Error; err != nil {
			t.Fatal(err)
		}
		return now
	}
	titles := func(of gazette) (all []string) {
		for _, block := range of.Body.Blocks() {
			switch b := block.(type) {
			case *shipBox:
				all = append(all, fmt.Sprintf("%s %d", b.Title, b.Crew))
			case *blocks.RichTextBlock:
				all = append(all, b.HTML)
			default:
				all = append(all, "?"+b.Type())
			}
		}
		return all
	}
	old := read()
	if got := titles(old); !slices.Equal(got, []string{"<p>Fog.</p>", "The Marie 3"}) {
		t.Errorf("it is read as %q", got)
	}
	if err := old.Body.Scan(strings.Replace(stored(), `"items":[`, `"items":[`+gone+","+more+","+wrong+",", 1)); err != nil {
		t.Fatal(err)
	}
	if err := db.Save(&old).Error; err != nil {
		t.Fatal(err)
	}
	has := func(what string, want ...string) {
		t.Helper()
		raw := stored()
		for _, part := range want {
			if !strings.Contains(raw, part) {
				t.Errorf("%s: stored is %s, without %s", what, raw, part)
			}
		}
	}
	has("old content", gone, more, wrong)

	now := read()
	if got := titles(now); !slices.Equal(got, []string{"?gone", "The Anna 5", "The Ida 0", "<p>Fog.</p>", "The Marie 3"}) {
		t.Errorf("with old content it is read as %q", got)
	}
	now.Body.Blocks()[1].(*shipBox).Title = "The Anna II" // and its flag stays, which the program does not know any more
	now.Body.Blocks()[4].(*shipBox).Title = "The Marie II"
	now.Body.Blocks()[4].(*shipBox).Aside.Blocks()[0].(*blocks.CharBlock).Value = "New"
	list := append(now.Body.Blocks(), shipBox{Title: "The Eva"})
	slices.Reverse(list)
	now.Body.SetBlocks(slices.DeleteFunc(list, func(b streamfield.Block) bool { return b.Type() == "rich_text" }))
	if eva, ok := now.Body.Blocks()[0].(*shipBox); !ok || eva.Title != "The Eva" {
		t.Errorf("the new one is a %T, and no pointer as the others", now.Body.Blocks()[0])
	}
	if err := db.Save(&now).Error; err != nil {
		t.Fatal(err)
	}
	has("changed, moved and one less", gone, strings.Replace(more, "Anna", "Anna II", 1), wrong, `{"type":"ship_box","value":{"aside":{"items":[{"type":"char","value":"New"}]},"crew":3,"title":"The Marie II"}}`)
	if got := titles(read()); !slices.Equal(got, []string{"The Eva 0", "The Marie II 3", "The Ida 0", "The Anna II 5", "?gone"}) {
		t.Errorf("after that it is read as %q", got)
	}
	var found []gazette
	if err := db.Scopes(search.For("Marie II")).Find(&found).Error; err != nil || len(found) != 1 {
		t.Errorf("the search finds %d, %v", len(found), err)
	}

	// A signal can do it as well, and many visitors may look at the same page.
	hooks.BeforeSave(func(_ context.Context, g *gazette) error {
		for _, block := range g.Body.Blocks() {
			if box, ok := block.(*shipBox); ok {
				box.Title = strings.TrimSuffix(box.Title, " II")
			}
		}
		return nil
	})
	if err := db.Transaction(func(tx *gorm.DB) error { return tx.Model(&now).Update("meta_title", "Ships").Error }); err != nil {
		t.Fatal(err)
	}
	now = read()
	if got := titles(now); got[1] != "The Marie 3" {
		t.Errorf("after the signal it is read as %q", got)
	}
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if out := string(now.Body.HTML()); !strings.HasPrefix(out, "(The Eva 0)(The Marie 3New") {
				t.Errorf("visitors see %q", out)
			}
		})
	}
	all.Wait()

	// The signals come later and get what was stored, while the project goes on with its blocks.
	var heard []string
	hooks.AfterUpdate(func(_ context.Context, g *gazette) error {
		if all := titles(*g); len(all) > 1 {
			heard = append(heard, all[1])
		}
		return nil
	})
	if err := db.Transaction(func(tx *gorm.DB) error {
		box := now.Body.Blocks()[1].(*shipBox)
		box.Crew = 4
		err := tx.Save(&now).Error
		box.Crew = 99
		return err
	}); err != nil || !slices.Equal(heard, []string{"The Marie 4"}) {
		t.Errorf("the signal said %q, %v", heard, err)
	}

	for what, block := range map[string]streamfield.Block{"is not allowed": blocks.URLBlock{}, "is nil": nil} {
		now.Body.SetBlocks([]streamfield.Block{block})
		if err := db.Save(&now).Error; err == nil {
			t.Errorf("a block that %s was stored", what)
		}
	}
	now.Body.SetBlocks(nil)
	if err := db.Save(&now).Error; err != nil || stored() != `{"items":[]}` {
		t.Errorf("without blocks: %v", err)
	}
}

// The project holds a block of a page, and goes on with it after the page was saved.
func TestABlockStaysTheOneOfItsPage(t *testing.T) {
	db := newProject(t, gotail.Config{}, map[string]string{"gazette.html": ``}, &gazette{}).DB()
	stored := func(id uint) (crews []int) {
		t.Helper()
		var g gazette
		if err := db.First(&g, id).Error; err != nil {
			t.Fatal(err)
		}
		for _, b := range g.Body.Blocks() {
			crews = append(crews, b.(*shipBox).Crew)
		}
		return crews
	}
	twice := func(db *gorm.DB, title string) (id uint, err error) {
		box, g := &shipBox{Crew: 1}, gazette{BasePage: page.BasePage{Title: title}}
		g.Body.SetBlocks([]streamfield.Block{box})
		err = db.Create(&g).Error
		box.Crew = 2
		err = errors.Join(err, db.Save(&g).Error)
		box.Crew = 3
		return g.ID, errors.Join(err, db.Save(&g).Error)
	}
	alone, err := twice(db, "Alone")
	var inOne uint
	err = errors.Join(err, db.Transaction(func(tx *gorm.DB) (err error) { inOne, err = twice(tx, "In one"); return err }))
	if got := fmt.Sprint(stored(alone), stored(inOne)); err != nil || got != "[3] [3]" {
		t.Errorf("stored are %s, %v", got, err)
	}

	// One struct for several blocks.
	g, box := gazette{BasePage: page.BasePage{Title: "Three"}}, &shipBox{}
	for i := range 3 {
		if box.Crew = i; len(g.Body.Blocks()) != i {
			t.Errorf("there are %d blocks, and not %d", len(g.Body.Blocks()), i)
		}
		if err := g.Body.Append(box); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&g).Error; err != nil || fmt.Sprint(stored(g.ID)) != "[0 1 2]" {
		t.Errorf("stored are %v, %v", stored(g.ID), err)
	}

	// Nobody has read the blocks here, so they stay, also after somebody has asked for them.
	var some gazette
	ctx := context.WithValue(t.Context(), t, 1)
	if err := db.WithContext(ctx).Select("id", "title", "meta_title").First(&some, g.ID).Error; err != nil || len(some.Body.Blocks()) != 0 {
		t.Fatal(err, some.Body.Blocks())
	}
	some.MetaTitle = "Changed"
	if err := db.Updates(&some).Error; err != nil || fmt.Sprint(stored(g.ID)) != "[0 1 2]" {
		t.Errorf("after an Updates of something else the blocks are %v, %v", stored(g.ID), err)
	}
}

type pennant struct {
	ID   uint
	Name string                          `json:"name"`
	Body streamfield.Schema[gazetteBody] `json:"body"`
}

func (pennant) TableName() string   { return "pennants" }
func (pennant) DisplayName() string { return "Pennants" }

type billboard struct {
	page.BasePage
	Pennant snippet.Ref[pennant]            `json:"pennant"`
	Body    streamfield.Schema[gazetteBody] `json:"body"`
}

func (billboard) ContentType() string  { return "tests.Billboard" }
func (billboard) TemplatePath() string { return "templates/billboard.html" }

// A template can ask for the blocks wherever they are, and it may be one that several visitors see at the same time.
func TestBlocksInATemplate(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&pennant{})
	p := newProject(t, gotail.Config{}, map[string]string{
		"billboard.html": `{{range .Body.Blocks}}{{.Title}}{{.Aside.HTML}}{{end}} {{range .Pennant.Get.Body.Blocks}}{{.Title}}{{end}}`,
	}, &billboard{})
	var flag pennant
	b := billboard{BasePage: page.BasePage{Title: "Board", PublishedAt: new(time.Now())}}
	marie := shipBox{Title: "Marie"}
	err := errors.Join(marie.Aside.Append(blocks.CharBlock{Value: "!"}), flag.Body.Append(shipBox{Title: "Anna"}), p.DB().Create(&flag).Error, b.Body.Append(marie))
	b.Pennant = snippet.Ref[pennant](flag.ID)
	if err = errors.Join(err, p.DB().Create(&b).Error); err != nil {
		t.Fatal(err)
	}
	if code, body := p.visit("/board"); code != 200 || body != "Marie! Anna" {
		t.Errorf("%d %q", code, body)
	}
	var shared billboard
	if err := p.DB().First(&shared, b.ID).Error; err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			if got := shared.Body.Blocks(); len(got) != 1 || got[0].(*shipBox).Title != "Marie" {
				t.Errorf("the blocks are %v", got)
			}
		})
	}
	all.Wait()
}
