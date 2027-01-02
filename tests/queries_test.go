package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"image"
	"image/png"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
)

type sender struct {
	ID       uint           `gorm:"primarykey"`
	Name     string         `json:"name"`
	Portrait media.ImageRef `json:"portrait"`
}

func (sender) TableName() string   { return "senders" }
func (sender) DisplayName() string { return "Senders" }

type postcard struct {
	page.BasePage `gorm:"embedded"`
	Cover         media.ImageRef                   `json:"cover"`
	Map           media.DocumentRef                `json:"map"`
	Sender        snippet.Ref[sender]              `json:"sender"`
	Body          streamfield.Schema[longreadBody] `json:"body"`
	Text          richtext.RichText                `json:"text"`
}

func (postcard) ContentType() string          { return "news.Postcard" }
func (postcard) TemplatePath() string         { return "templates/postcard.html" }
func (postcard) AllowedParentTypes() []string { return nil }
func (postcard) AllowedChildTypes() []string  { return nil }

type album struct {
	page.BasePage `gorm:"embedded"`
	Subtitle      string                           `json:"subtitle"`
	Body          streamfield.Schema[longreadBody] `json:"body"`
}

func (album) ContentType() string          { return "news.Album" }
func (album) TemplatePath() string         { return "templates/album.html" }
func (album) AllowedParentTypes() []string { return nil }
func (album) AllowedChildTypes() []string  { return nil }

type albumContext struct {
	album
	Cards []postcard
}

func (a album) GetContext(request *gotail.Request) (any, error) {
	context := albumContext{album: a}
	return context, request.DB().Where("live").Order("id").Find(&context.Cards).Error
}

type post struct {
	*project
	album   *page.BasePage
	cards   int
	queries atomic.Int64
}

type stamp struct {
	Photo media.ImageRef
	By    snippet.Ref[sender]
	More  page.Ref[page.Any]
}

func (stamp) Type() string         { return "struct.stamp" }
func (stamp) TemplatePath() string { return "templates/blocks/struct.stamp.html" }

type sentBy struct{ Sender snippet.Ref[sender] }

func (sentBy) Type() string         { return "sent_by" }
func (sentBy) TemplatePath() string { return "templates/blocks/sent_by.html" }

type stampList struct{}

func (stampList) Blocks() []streamfield.Block { return []streamfield.Block{stamp{}} }

type stamps struct {
	List streamfield.Schema[stampList]
}

func (stamps) Type() string         { return "struct.stamps" }
func (stamps) TemplatePath() string { return "templates/blocks/struct.stamps.html" }

type logo struct {
	Picture media.ImageRef `gotail:"formats=png"`
}

func (logo) Type() string         { return "logo" }
func (logo) TemplatePath() string { return "templates/blocks/logo.html" }

type nextCard struct{ Card page.Ref[postcard] }

func (nextCard) Type() string         { return "next_card" }
func (nextCard) TemplatePath() string { return "templates/blocks/next_card.html" }

func newPost(t *testing.T, cfg gotail.Config) *post {
	t.Helper()
	snippet.ResetSnippets()
	snippet.RegisterSnippet(&sender{})
	streamfield.ResetBlocks()
	t.Cleanup(func() { snippet.ResetSnippets(); streamfield.ResetBlocks() })
	blocks.RegisterAll()
	longreadBlocks = []streamfield.Block{blocks.ImageChooserBlock{}, blocks.PageChooserBlock{}, blocks.DocumentChooserBlock{}, blocks.RichTextBlock{}, sentBy{}, stamp{}, stamps{}, logo{}, nextCard{}}
	p := &post{project: newProject(t, cfg, map[string]string{
		"album.html":                `{{range .Cards}}{{.Title}}: {{.Cover.HTML "width-10"}}{{.Cover.Get.AltText}} {{.Cover.URL "fill-10x10"}}, {{.Map.HTML}}{{.Map.Get.Title}}, {{.Sender.Get.Name}} {{.Sender.Get.Portrait.URL "width-10"}}{{.Sender.HTML}}, {{.Parent.Subtitle}} in {{.Home.Title}}{{range .Ancestors}}/{{.Slug}}{{end}}` + "\n{{end}}",
		"postcard.html":             `{{.Body.HTML}}|{{.Text.HTML}}`,
		"blocks/struct.stamp.html":  `<i>{{.Photo.HTML "width-10"}}{{.By.Get.Name}}{{.More.Get.Title}}</i>`,
		"blocks/struct.stamps.html": `{{.List.HTML}}`,
		"blocks/sent_by.html":       `{{.Sender.HTML}}`,
		"blocks/logo.html":          `{{.Picture.HTML}}`,
		"blocks/next_card.html":     `{{.Card.HTML}}`,
	}, &album{}, &postcard{})}
	p.album = p.publish(p.home, "album", &album{Subtitle: "From the sea"})
	err := p.DB().Callback().Query().After("gorm:query").Register("test:count", func(*gorm.DB) { p.queries.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// send adds cards. Number n has the picture, the document and the sender with this ID.
func (p *post) send(cards int) {
	p.t.Helper()
	var last page.PageInterface
	for ; cards > 0; cards-- {
		p.cards++
		n, name := p.cards, fmt.Sprint("n", p.cards)
		var file bytes.Buffer
		_ = png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 40, 20)))
		picture := testutil.Stored(p.t, p.DB(), media.Image{
			Title: name, AltText: "alt " + name, OriginalFilename: name + ".png", FocalPointX: new(n), FocalPointY: new(5), Upload: &file, // another point in every picture
		})
		document := testutil.Stored(p.t, p.DB(), media.Document{Title: "map " + name, DownloadFilename: name + ".txt", Upload: strings.NewReader(name)})
		if picture.ID != uint(n) || document.ID != uint(n) {
			p.t.Fatal(picture, document)
		}
		if err := p.DB().Create(&sender{Name: "Sender " + name, Portrait: media.ImageRef(n)}).Error; err != nil {
			p.t.Fatal(err)
		}
		card := &postcard{Cover: media.ImageRef(n), Map: media.DocumentRef(n), Sender: snippet.Ref[sender](n)}
		p.publish(p.album, name, card)
		last = card
	}
	card := last.(*postcard) // shows all others
	first := card.ID - uint(p.cards) + 1
	var items []string
	var text strings.Builder
	for i := range uint(p.cards) {
		id, pageID := i+1, first+i
		by := fmt.Sprintf(`{"snippet_type":"senders","snippet_id":%d}`, id)
		stamp := fmt.Sprintf(`{"photo":%d,"by":%s,"more":%d}`, id, by, pageID)
		link := fmt.Sprintf(`<p><a href=\"page:%d\">page</a> <a href=\"document:%d\">map</a> <img src=\"image:%d\"></p>`, pageID, id, id)
		items = append(items,
			fmt.Sprintf(`{"type":"image_chooser","value":%d}`, id), fmt.Sprintf(`{"type":"logo","value":{"picture":%d}}`, id),
			fmt.Sprintf(`{"type":"page_chooser","value":%d}`, pageID), fmt.Sprintf(`{"type":"next_card","value":{"card":%d}}`, pageID),
			fmt.Sprintf(`{"type":"document_chooser","value":%d}`, id), `{"type":"sent_by","value":{"sender":`+by+`}}`, `{"type":"struct.stamp","value":`+stamp+`}`,
			`{"type":"struct.stamps","value":{"list":{"items":[{"type":"struct.stamp","value":`+stamp+`}]}}}`, `{"type":"rich_text","value":"`+link+`"}`)
		text.WriteString(strings.ReplaceAll(link, `\"`, `"`))
	}
	if err := json.Unmarshal([]byte(`{"items":[`+strings.Join(items, ",")+`]}`), &card.Body); err != nil {
		p.t.Fatal(err)
	}
	card.Text = richtext.RichText(text.String())
	if err := pagesOf(p).SavePage(context.Background(), card); err != nil {
		p.t.Fatal(err)
	}
	if err := pagesOf(p).Publish(context.Background(), card); err != nil {
		p.t.Fatal(err)
	}
}

// count returns what a visitor gets who is not the first one, and how many queries that takes.
func (p *post) count(path string) (body string, queries int) {
	p.t.Helper()
	for range 2 {
		mediaOf(p).Wait() // the pictures that the visit before has begun to make ahead
		p.ReloadSite()
		p.queries.Store(0)
		var code int
		if code, body = p.visit(path); code != 200 {
			p.t.Fatalf("%s answers %d %s", path, code, body)
		}
	}
	return body, int(p.queries.Load())
}

func TestQueriesDoNotGrowWithAPage(t *testing.T) {
	p := newPost(t, gotail.Config{})
	p.send(3)
	few := map[string]int{}
	for _, path := range []string{"/album", "/album/n3"} {
		_, few[path] = p.count(path)
	}
	p.send(6)
	list, listed := p.count("/album")
	if listed != few["/album"] || listed > 19 {
		t.Errorf("a list of 3 cards takes %d queries, one of 9 cards %d", few["/album"], listed)
	}
	for n := range p.cards {
		name := fmt.Sprint("n", n+1)
		want := []string{`alt="alt ` + name + `" width="10" height="5" style="--focal-point: `, `">alt ` + name, fmt.Sprintf("%s.fill-10x10.at-%d-5.png", name, n+1), ">map " + name + "</a>map " + name, "Sender " + name + " /media/", "From the sea in " + p.home.Title + "/" + p.home.Slug + "/album"}
		line := strings.Split(list, "\n")[n]
		for _, part := range want {
			if !strings.Contains(line, part) {
				t.Errorf("card %s: %s lacks %q", name, line, part)
			}
		}
	}

	page, queries := p.count("/album/n9")
	if queries != few["/album/n3"] || queries > 25 {
		t.Errorf("a page with 3 of each block takes %d queries, one with 9 of each %d", few["/album/n3"], queries)
	}
	for n := range p.cards {
		name := fmt.Sprint("n", n+1)
		for part, times := range map[string]int{
			`alt="alt ` + name + `"`: 6, `href="/album/` + name + `"`: 4, ">map " + name + "</a>": 1, "Sender " + name + strings.ToUpper(name) + "</i>": 2,
		} {
			if got := strings.Count(page, part); got != times {
				t.Errorf("the page has %q %d times, want %d:\n%s", part, got, times, page)
			}
		}
	}
}

// brokenCache is a cache whose server cannot be reached.
type brokenCache struct{}

var errNoConnection = errors.New("no connection to the cache")

func (brokenCache) Get(context.Context, string) ([]byte, bool, error) {
	return nil, false, errNoConnection
}
func (brokenCache) Set(context.Context, string, []byte, time.Duration) error { return errNoConnection }
func (brokenCache) Incr(context.Context, string) (int64, error)              { return 0, errNoConnection }

func TestABrokenCacheDoesNotFloodTheDatabase(t *testing.T) {
	p := newPost(t, gotail.Config{Cache: brokenCache{}})
	p.send(12)
	if list, queries := p.count("/album"); queries > 60 || !strings.Contains(list, "Sender n12") {
		t.Errorf("a list of 12 cards takes %d queries:\n%s", queries, list)
	}
}

// The own fields of a type are in another table than the rest of the page.
func TestAParentIsReadAgainAfterAChange(t *testing.T) {
	p := newPost(t, gotail.Config{})
	p.send(2)
	var cards []postcard
	if err := p.DB().Order("id").Find(&cards).Error; err != nil {
		t.Fatal(err)
	}
	for i, change := range []func(text string) error{
		func(text string) error {
			return p.DB().Table(page.ExtrasTableName("news.Album")).Where("base_id = ?", p.album.ID).Update("subtitle", text).Error
		},
		func(text string) error {
			full, err := pagesOf(p).GetMaterialized(context.Background(), p.album.ID)
			if err != nil {
				return err
			}
			full.(*album).Subtitle = text
			return errors.Join(pagesOf(p).SavePage(context.Background(), full), pagesOf(p).Publish(context.Background(), full))
		},
	} {
		if _, err := cards[0].Parent(); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprint("Changed ", i)
		if err := change(want); err != nil {
			t.Fatal(err)
		}
		above, err := cards[1].Parent()
		if err != nil || above.(*album).Subtitle != want {
			t.Errorf("change %d: got %+v, %v", i, above, err)
		}
	}
}

func TestManyVisitorsGetTheSamePages(t *testing.T) {
	p := newPost(t, gotail.Config{})
	p.send(4)
	want := map[string]string{}
	for _, path := range []string{"/album", "/album/n4"} {
		want[path], _ = p.count(path)
	}
	var visitors sync.WaitGroup
	for i := range 6 {
		visitors.Go(func() {
			for n := range 8 {
				path := []string{"/album", "/album/n4"}[(i+n)%2]
				if code, body := p.visit(path); code != 200 || body != want[path] {
					t.Errorf("%s: got %d %s, want %s", path, code, body, want[path])
				}
				p.ReloadSite() // so that the page is made again
			}
		})
	}
	visitors.Wait()
}

type visitorKey struct{}

type greeting struct {
	Word string `json:"word"`
}

func (greeting) Type() string                { return "greeting" }
func (greeting) Meta() streamfield.BlockMeta { return streamfield.BlockMeta{Label: "Greeting"} }
func (greeting) Validate() error             { return nil }
func (g greeting) RenderPublic(ctx context.Context) (template.HTML, error) {
	return template.HTML(fmt.Sprint(g.Word, " ", ctx.Value(visitorKey{}))), nil
}

func TestWhatVisitorsShareGreetsEachOfThem(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	streamfield.RegisterBlock(greeting{})
	longreadBlocks = []streamfield.Block{greeting{}}
	project := newProject(t, gotail.Config{}, nil, &album{}, &postcard{})
	above := &album{}
	if err := json.Unmarshal([]byte(`{"items":[{"type":"greeting","value":{"word":"Ahoy"}}]}`), &above.Body); err != nil {
		t.Fatal(err)
	}
	parent := project.publish(project.home, "album", above)
	for _, slug := range []string{"one", "two"} {
		project.publish(parent, slug, &postcard{})
	}
	visitors := []string{"Ada", "Yann"}
	cards := make([][]postcard, 2)
	for i, name := range visitors {
		db := project.DB().WithContext(context.WithValue(context.Background(), visitorKey{}, name))
		if err := db.Order("id").Find(&cards[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	_ = cards[0][0].URL() // reads the sites
	asked := 0
	if err := project.DB().Callback().Query().After("gorm:query").Register("test:count", func(*gorm.DB) { asked++ }); err != nil {
		t.Fatal(err)
	}
	for i, name := range visitors {
		for _, card := range cards[i] {
			found, err := card.Parent()
			if err != nil {
				t.Fatal(err)
			}
			if got := string(found.(*album).Body.HTML()); got != "Ahoy "+name {
				t.Errorf("%s reads %q", name, got)
			}
			found.(*album).Subtitle += "changed by " + name
			if got := found.(*album).Subtitle; got != "changed by "+name {
				t.Errorf("%s sees the change of another one: %q", name, got)
			}
		}
	}
	if asked != 2 {
		t.Errorf("one parent of four cards took %d queries, want 2", asked)
	}
}

type logEntry struct {
	page.BasePage
	Day time.Time `gotail:"date" gorm:"index"`
}

func (logEntry) ContentType() string          { return "tests.LogEntry" }
func (logEntry) TemplatePath() string         { return "" }
func (logEntry) AllowedParentTypes() []string { return nil }
func (logEntry) AllowedChildTypes() []string  { return nil }

// A list of the newest pages must not read and sort all of them, neither by a field of every page nor by one of the type.
func TestTheNewestPagesAreReadInOrder(t *testing.T) {
	app := newProject(t, gotail.Config{}, nil, &logEntry{})
	db := app.DB()
	run := func(sql string, args ...any) {
		t.Helper()
		if err := db.Exec(sql, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	const numbers = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 5000) "
	run(numbers + "INSERT INTO gotail_pages (id, path, title, slug, content_type, live, published_at) " +
		"SELECT 100 + i, 'root.home.d' || i, 'Entry', 'd' || i, 'tests.LogEntry', true, CURRENT_TIMESTAMP FROM n")
	run(numbers + "INSERT INTO tests_log_entry (base_id, day) SELECT 100 + i, CURRENT_TIMESTAMP FROM n")
	app.StartJobs()
	explain, sorting := "EXPLAIN QUERY PLAN ", "TEMP B-TREE"
	if db.Dialector.Name() == "postgres" {
		explain, sorting = "EXPLAIN ", "Sort"
		run("ANALYZE")
	}
	for _, order := range []string{"published_at DESC", "day DESC"} {
		sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB { return tx.Where("live").Order(order).Limit(10).Find(&[]logEntry{}) })
		var plan []map[string]any
		if err := db.Raw(explain + sql).Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		for _, step := range plan { // the last one of SQLite, which has no parent, sorts the ten that were found
			if strings.Contains(fmt.Sprint(step), sorting) && fmt.Sprint(step["parent"]) != "0" {
				t.Errorf("ORDER BY %s sorts all of them: %v", order, plan)
			}
		}
	}
}
