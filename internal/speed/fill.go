package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/versioning"
	"gotail.org/internal/instead"
)

// The first section has 3,000 stories, and the nine others share the rest. Story n is /news/story-n for the first ones.
const (
	news       = 1000 // the ID of that section. Those of the others follow
	firstStory = 1100
	photos     = 12 // files that are there. The other images have the same
	fresh      = 40 // stories at the end, whose images have no smaller copies yet
)

// storyRow is the table of the own fields of a story, to write many at once.
type storyRow struct {
	BaseID   uint `gorm:"primaryKey"`
	Summary  string
	Author   snippet.Ref[Author]
	Cover    media.ImageRef
	Date     time.Time
	Featured bool
	Body     streamfield.Schema[StoryBody]
}

func (storyRow) TableName() string { return "models_story" }

// fill writes straight into the tables, because the ways of the library take hours for that.
func (s *site) fill(scale float64) {
	many := func(n int) int { return max(int(float64(n)*scale), 200) }
	stories, large, images, authors, entries := many(10_000), many(3_000), many(3_000), many(500), many(50_000)
	ctx, app, w := context.Background(), s.app, newWriter()
	db := app.DB().Session(&gorm.Session{SkipDefaultTransaction: true, CreateBatchSize: 200})
	insert := func(rows any) {
		must(db.Transaction(func(tx *gorm.DB) error { return instead.Own(tx).Create(rows).Error }))
	}
	_, err := auth.CreateSuperuser(app.DB(), "admin@example.com", "secret123", "Ada", "Admin")
	must(err)
	for _, cookie := range s.ask("POST", "/admin/api/login", map[string]string{"email": "admin@example.com", "password": "secret123"}).Result().Cookies() {
		if cookie.Name == auth.SessionCookieName {
			s.session = cookie
		}
	}
	home, err := page.NewStore(app.DB()).GetPage(ctx, 2)
	must(err)
	now := time.Now().UTC().Truncate(time.Second)

	for i := range photos {
		picture := bytes.NewReader(photo(uint64(i), 2400, 1600))
		must(db.Create(&media.Image{Title: w.some(3), AltText: w.some(8), OriginalFilename: "photo.jpg", Upload: picture}).Error)
		for _, spec := range []string{"fill-640x420|format-webp", "fill-1600x700|format-webp", "fill-128x128", "width-1200|format-webp"} {
			_, err := media.LibraryOf(app.DB()).MakeRendition(ctx, uint(i+1), spec)
			must(err)
		}
	}
	var pictures []media.Image
	must(db.Order("id").Find(&pictures).Error)
	for i := photos; i < images; i++ {
		copied := pictures[i%photos]
		copied.ID, copied.Title, copied.AltText = uint(i+1), w.some(3), w.some(8)
		pictures = append(pictures, copied)
	}
	insert(pictures[photos:])
	must(db.Exec(`INSERT INTO gotail_renditions (image_id, filter_spec, source, file, width, height)
		SELECT i.id, r.filter_spec, r.source, r.file, r.width, r.height FROM gotail_images i JOIN gotail_renditions r ON r.image_id = (i.id - 1) % ? + 1
		WHERE i.id > ? AND (i.id <= ? OR r.filter_spec LIKE 'max-%')`, photos, photos, images-fresh).Error)

	var people []Author
	for i := range authors {
		bio, portrait := w.paragraph(40), media.ImageRef(1+i%images)
		people = append(people, Author{Name: w.some(2), Bio: &bio, Portrait: &portrait})
	}
	insert(people)

	made := func(id uint, parent *page.BasePage, contentType, title, slug string, order int) page.BasePage {
		return page.BasePage{ID: id, ParentID: parent.ID, Path: parent.Path.ChildPath(slug), Depth: parent.Depth + 1, Title: title, Slug: slug, ContentType: contentType, Live: true,
			SortOrder: order, CreatedAt: now, UpdatedAt: now, PublishedAt: &now, FirstPublishedAt: &now, LastPublishedAt: &now}
	}
	var sections []page.BasePage
	for i, name := range strings.Fields("News Business Culture Sport Travel Food Weather Letters Archive Fresh") {
		sections = append(sections, made(news+uint(i), home, "models.Section", name, strings.ToLower(name), i))
	}
	var pages []page.BasePage
	var rows []storyRow
	var versions []versioning.Revision
	for i := range stories {
		at := 0
		if i >= large {
			at = 1 + i%8
		}
		cover, blocks := media.ImageRef(1+w.IntN(images-fresh)), 12
		switch {
		case i >= stories-fresh:
			at, cover = len(sections)-1, media.ImageRef(images-stories+i+1)
		case i == 0:
			blocks = 5
		case i == 1:
			blocks = 80
		}
		sections[at].NumChild++
		day := now.AddDate(0, 0, -w.IntN(3000)-1)
		p := made(firstStory+uint(i), &sections[at], "models.Story", w.some(4+w.IntN(5)), fmt.Sprint("story-", i), i)
		p.Live, p.CreatedAt, p.UpdatedAt, p.FirstPublishedAt, p.LastPublishedAt, p.MetaDescription = i%20 != 7, day, day, &day, &day, w.some(15)
		if p.PublishedAt = nil; p.Live {
			p.PublishedAt = &day
		}
		row := storyRow{BaseID: p.ID, Summary: w.some(18), Author: snippet.Ref[Author](1 + w.IntN(authors)), Cover: cover, Date: day.Truncate(24 * time.Hour),
			Featured: i%97 == 0, Body: w.body(blocks, stories, images-fresh)}
		if i%2000 == 5 {
			row.Summary += " quillwort" // a rare word
		}
		pages, rows = append(pages, p), append(rows, row)
		for age := range 3 {
			versions = append(versions, versioning.Revision{ContentType: p.ContentType, ObjectID: p.ID, Data: snapshot(&p, &row, 2-age), Comment: "Draft saved", CreatedBy: 1,
				CreatedAt: day.Add(time.Duration(age-2) * 7 * time.Hour), Status: []string{"draft", "draft", "published"}[age]})
		}
		if len(pages) == 1000 || i == stories-1 {
			insert(pages)
			insert(rows)
			insert(versions)
			pages, rows, versions = nil, nil, nil
		}
	}
	for _, p := range sections {
		insert(&p)
		must(db.Exec("INSERT INTO models_section (base_id, intro) VALUES (?, ?)", p.ID, w.some(12)).Error)
	}
	finder := made(news+uint(len(sections)), home, "models.SearchPage", "Search", "search", len(sections))
	insert(&finder)
	must(db.Exec("UPDATE gotail_pages SET numchild = ? WHERE id = ?", len(sections)+1, home.ID).Error)
	must(db.Exec("UPDATE gotail_pages SET latest_revision_id = (SELECT max(r.id) FROM gotail_revisions r WHERE r.content_type = gotail_pages.content_type AND r.object_id = gotail_pages.id) WHERE id >= ?", firstStory).Error)
	if db.Name() == "postgres" {
		for _, table := range []string{"gotail_images", "gotail_pages"} {
			must(db.Exec("SELECT setval(pg_get_serial_sequence('" + table + "', 'id'), (SELECT max(id) FROM " + table + "))").Error)
		}
	}

	var log []audit.Entry
	for i := range entries {
		action, object := []string{"page.update", "page.publish", "login", "media.upload", "page.move"}[w.IntN(5)], uint(firstStory+w.IntN(stories))
		log = append(log, audit.Entry{UserID: new(uint(1)), Action: action, ObjectType: "page", ObjectID: &object, IPAddress: "127.0.0.1", Status: http.StatusOK,
			CreatedAt: now.Add(time.Duration(i-entries) * time.Minute), Details: audit.Details("Saved the page “"+w.some(5)+"”", nil)})
	}
	insert(log)
	var old []redirect.Redirect
	for i := range 300 {
		old = append(old, redirect.Redirect{SiteID: 1, OldPath: fmt.Sprint("/old/", i), PageID: new(uint(firstStory + i*2))})
	}
	insert(old)
	must(search.IndexerOf(app.DB()).Rebuild(ctx))
	must(db.Exec("ANALYZE").Error)
	if db.Name() == "sqlite" { // or the first who saves something writes all of this back into the file
		must(db.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error)
	}
}

// snapshot is what the admin keeps of a page when somebody saves it. An older one has a block less.
func snapshot(p *page.BasePage, row *storyRow, age int) versioning.Snapshot {
	body := row.Body
	body.Items = body.Items[:len(body.Items)-age]
	raw, err := json.Marshal(map[string]any{
		"title": p.Title, "slug": p.Slug, "summary": row.Summary, "author": fmt.Sprint(uint(row.Author)), "cover": fmt.Sprint(uint(row.Cover)),
		"date": row.Date.Format(time.DateOnly), "featured": fmt.Sprint(row.Featured), "body": body,
		"meta_title": "", "meta_description": p.MetaDescription, "og_title": "", "og_description": "", "og_image_id": "", "canonical_url": "", "no_index": "false",
	})
	must(err)
	return versioning.Snapshot(raw)
}

// photo has large shapes and the grain of a camera, so that it takes as much work as a real one.
func photo(seed uint64, width, height int) []byte {
	r, img := rand.New(rand.NewPCG(seed, 3)), image.NewRGBA(image.Rect(0, 0, width, height))
	a, b := 2+r.Float64()*5, 2+r.Float64()*5
	for y := range height {
		for x := range width {
			fx, fy := float64(x)/float64(width), float64(y)/float64(height)
			v := 110 + 70*math.Sin(fx*a)*math.Cos(fy*b) + 25*math.Sin((fx+fy)*37) + float64(r.IntN(24))
			img.SetRGBA(x, y, color.RGBA{uint8(v), uint8(v + 30*fy), uint8(230 - v), 255})
		}
	}
	var out bytes.Buffer
	must(jpeg.Encode(&out, img, &jpeg.Options{Quality: 88}))
	return out.Bytes()
}

// writer invents texts, in which some words are frequent and most are rare. They are the same every time.
type writer struct {
	*rand.Rand
	words  []string
	weight []float64
}

func newWriter() *writer {
	w := &writer{Rand: rand.New(rand.NewPCG(1, 7))}
	w.words = strings.Fields(`the of and a to in is was he for it with as his on be at by had not are but from or have an they which one you were all her she there would
		their we him been has when who will no more if out so up water quay ferry captain market council street winter morning evening school church bridge boat nets
		storm tide island coast museum library mayor festival concert ticket price budget vote repair road harvest bread fish oyster crab kitchen recipe hotel guest`)
	sounds := strings.Fields("ka lo mi ren sta vor ti bel dun gra hol ne sil tor wen ba cor dell fen gar har ith jo kel lum mar nor ost pel quen ros sal ter ul ven wil yar zen")
	for len(w.words) < 6000 {
		word := ""
		for range 2 + w.IntN(3) {
			word += sounds[w.IntN(len(sounds))]
		}
		w.words = append(w.words, word)
	}
	total := 0.0
	for i := range w.words {
		total += 1 / math.Pow(float64(i+3), 0.95)
		w.weight = append(w.weight, total)
	}
	return w
}

func (w *writer) some(n int) string {
	out := make([]string, n)
	for i := range out {
		at, _ := slices.BinarySearch(w.weight, w.Float64()*w.weight[len(w.weight)-1])
		out[i] = w.words[at]
	}
	text := strings.Join(out, " ")
	return strings.ToUpper(text[:1]) + text[1:]
}

func (w *writer) paragraph(n int) (text string) {
	for ; n > 0; n -= 14 {
		text += w.some(min(n, 14)) + ". "
	}
	return strings.TrimSpace(text)
}

// body is a story of n blocks: half of them are texts of about 1,500 letters, the others images, quotes and boxes.
func (w *writer) body(n, stories, images int) (body streamfield.Schema[StoryBody]) {
	for i := range n {
		kind, value := "rich_text", any(fmt.Sprintf(`<h2>%s</h2><p>%s <a href="page:%d">%s</a> %s</p><p><strong>%s</strong> %s</p><ul><li><p>%s</p></li><li><p>%s</p></li></ul>`,
			w.some(5), w.paragraph(100), firstStory+w.IntN(stories), w.some(3), w.paragraph(20), w.some(4), w.paragraph(80), w.some(8), w.some(6)))
		switch i % 6 {
		case 1:
			kind, value = "image_chooser", 1+w.IntN(images)
		case 3:
			kind, value = "block_quote", map[string]any{"content": w.paragraph(20), "citation": w.some(2)}
		case 5:
			kind, value = "fact_box", map[string]any{"title": w.some(3), "text": w.paragraph(30), "important": i%4 == 1}
		}
		raw, err := json.Marshal(value)
		must(err)
		body.Items = append(body.Items, streamfield.TypedBlock{Type: kind, Value: raw})
	}
	return body
}
