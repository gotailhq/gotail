// Package updates opens the sites in the folder kept, which older versions of GoTail have made. Every later version has to show
// the same, and do the same with them, as with a site of its own.
//
// After a release its site is kept as well. At the tag of the release, once on each database:
//
//	go test ./tests/updates -keep v0.1.2
//	GOTAIL_TEST_POSTGRES=… go test ./tests/updates -keep v0.1.2 -pgdump "docker exec CONTAINER pg_dump -U postgres"
package updates

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/media"
	"gotail.org/core/page"
	"gotail.org/core/richtext"
	"gotail.org/core/setting"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/core/versioning"
	"gotail.org/internal/testutil"
	"gotail.org/internal/trash"
)

var (
	keep   = flag.String("keep", "", "the version whose site goes into the folder kept")
	pgDump = flag.String("pgdump", "pg_dump", "the command that writes a database of PostgreSQL as SQL")
)

func TestAnUpdateKeepsEverything(t *testing.T) {
	testutil.SetTimeZone(t, "Harbour", 2) // people type times in that of the server, and the kept sites are from there
	kind := "sqlite"
	if os.Getenv("GOTAIL_TEST_POSTGRES") != "" {
		kind = "postgres"
	}
	kept, err := filepath.Abs("kept")
	if err != nil {
		t.Fatal(err)
	}
	ours := open(t, kind, t.TempDir())
	ours.fill()
	if *keep != "" {
		ours.keep(filepath.Join(kept, *keep+"."+kind+".zip"))
		return
	}
	ours.signIn() // as they do below
	ours.emptyTrash()
	before := ours.everything()
	ours.goOn()
	after := ours.everything()

	files, _ := filepath.Glob(filepath.Join(kept, "*."+kind+".zip"))
	if len(files) == 0 {
		t.Skip("the folder kept is only in the repository") // see its go.mod
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), "."+kind+".zip"), func(t *testing.T) {
			dir := t.TempDir()
			unpack(t, file, dir)
			theirs := open(t, kind, dir)
			theirs.signIn()
			theirs.compare("right after the update", before)
			theirs.nothingIsLeft()
			theirs.goOn()
			theirs.compare("when people went on with it", after)
		})
	}
}

type story struct {
	page.BasePage `gorm:"embedded"`
	Summary       string                    `json:"summary" gorm:"type:text"`
	Body          richtext.RichText         `json:"body"`
	Parts         streamfield.Schema[parts] `json:"parts"`
	Cover         *media.ImageRef           `json:"cover"`
	Paper         *media.DocumentRef        `json:"paper"`
	Author        *snippet.Ref[author]      `json:"author"`
	Stars         int                       `json:"stars" gotail:"min=1,max=5"`
	Price         float64                   `json:"price" gorm:"type:decimal(8,2)"`
	Seats         *uint                     `json:"seats"`
	IsOpen        bool                      `json:"is_open"`
	Day           time.Time                 `json:"day" gotail:"date"`
	Hour          *time.Time                `json:"hour" gotail:"time"`
	Starts        *time.Time                `json:"starts"`
	Number        *string                   `json:"number" gorm:"uniqueIndex"`
}

func (story) ContentType() string          { return "updates.Story" }
func (story) TemplatePath() string         { return "templates/story.html" }
func (story) AllowedParentTypes() []string { return nil }
func (story) AllowedChildTypes() []string  { return nil }

type parts struct{}

func (parts) Blocks() []streamfield.Block {
	return []streamfield.Block{
		blocks.RichTextBlock{}, blocks.CharBlock{}, blocks.TextBlock{}, blocks.BlockQuoteBlock{}, blocks.RawHTMLBlock{}, blocks.IntegerBlock{},
		blocks.FloatBlock{}, blocks.DecimalBlock{}, blocks.BooleanBlock{}, blocks.DateBlock{}, blocks.TimeBlock{}, blocks.DateTimeBlock{},
		blocks.EmailBlock{}, blocks.URLBlock{}, blocks.EmbedBlock{}, blocks.ImageChooserBlock{}, blocks.DocumentChooserBlock{},
		blocks.PageChooserBlock{}, align, topics, writer, box{},
	}
}

var (
	align  = blocks.RegisterChoiceBlock("align", blocks.ChoiceOption{Value: "left", Label: "On the left"}, blocks.ChoiceOption{Value: "right", Label: "On the right"})
	topics = blocks.RegisterMultipleChoiceBlock("topics", blocks.ChoiceOption{Value: "sea", Label: "The sea"}, blocks.ChoiceOption{Value: "town", Label: "The town"})
	writer = blocks.RegisterSnippetChooser("writer", &author{})
)

// box was made with blocks.RegisterStructBlock until v0.1.3.
type box struct {
	Title string
	Facts streamfield.Schema[facts]
}

func (box) Type() string { return "box" }
func (b box) RenderPublic(context.Context) (template.HTML, error) {
	return template.HTML("<b>"+template.HTMLEscapeString(b.Title)+"</b>") + b.Facts.HTML(), nil
}

type facts struct{}

func (facts) Blocks() []streamfield.Block {
	return []streamfield.Block{blocks.CharBlock{}, blocks.ImageChooserBlock{}}
}

type author struct {
	ID       uint              `gorm:"primaryKey"`
	Name     string            `json:"name"`
	Bio      richtext.RichText `json:"bio"`
	Portrait *media.ImageRef   `json:"portrait"`
	Born     *time.Time        `json:"born" gotail:"date"`

	DeletedAt gorm.DeletedAt `json:"-"` // new in v0.1.4
}

func (author) TableName() string   { return "authors" }
func (author) DisplayName() string { return "Authors" }

type contact struct {
	ID    uint                      `gorm:"primaryKey"`
	Phone string                    `json:"phone"`
	Opens *time.Time                `json:"opens" gotail:"time"`
	Parts streamfield.Schema[parts] `json:"parts"`
}

func (contact) TableName() string   { return "contact" }
func (contact) DisplayName() string { return "Contact" }

const storyHTML = `<html><title>{{.Title}}</title><p>{{.Summary}}</p>{{.Body.HTML}}{{.Parts.HTML}}
{{with .Cover}}{{.HTML "width-200"}}{{end}}{{with .Paper}}{{.HTML}}{{end}}{{with .Author}}{{.Get.Name}}{{.Get.Bio.HTML}}{{end}}
{{.Stars}} {{.Price}} {{with .Seats}}{{.}}{{end}} {{.IsOpen}} {{.Day.Format "2 January 2006"}} {{with .Hour}}{{.Format "15:04"}}{{end}}
{{with .Starts}}{{.Format "2 January 2006 15:04"}}{{end}} {{with .Number}}{{.}}{{end}}</html>`

type site struct {
	*testing.T
	db      *gorm.DB
	dir     string
	app     *gotail.App
	session *http.Cookie
}

// open starts the program in dir, where the database and the pictures of a site are, or none yet.
func open(t *testing.T, kind, dir string) *site {
	t.Helper()
	page.ResetPageTypes()
	snippet.ResetSnippets()
	setting.ResetSettings()
	s := &site{T: t, dir: dir}
	if kind == "postgres" {
		s.db = testutil.NewMemoryDB(t) // it has nothing in it
		s.runSQL(filepath.Join(dir, "site.sql"))
	} else {
		db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "site.db")+"?_pragma=synchronous(0)&_pragma=journal_mode(MEMORY)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		s.must(err)
		t.Cleanup(s.close)
		s.db = db
	}
	gotail.Embed(fstest.MapFS{"templates/story.html": {Data: []byte(storyHTML)}})
	app, err := gotail.New(gotail.Config{
		DB: s.db, SecretKey: testutil.SecretKey, SiteName: "The Harbour Post", BaseURL: "https://harbour.example", MediaDir: filepath.Join(dir, "media"),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		// Nothing goes because it is old.
		AuditRetentionDays: -1, TrashRetentionDays: -1, DisableUpdateCheck: true,
	})
	s.must(err)
	app.RegisterPageType(&story{})
	app.RegisterSnippet(&author{})
	app.RegisterSetting(&contact{})
	app.Setup()
	app.StartJobs()
	t.Cleanup(func() { _ = app.Close() })
	s.app = app
	return s
}

func (s *site) close() {
	if pool, err := s.db.DB(); err == nil {
		_ = pool.Close()
	}
}

func (s *site) must(err error) {
	s.Helper()
	if err != nil {
		s.Fatal(err)
	}
}

func (s *site) serve(r *http.Request) *httptest.ResponseRecorder {
	if s.session != nil {
		r.AddCookie(s.session)
	}
	w := httptest.NewRecorder()
	s.app.Handler().ServeHTTP(w, r)
	return w
}

type values = map[string]any

func (s *site) ask(method, path string, in any) (int, values) {
	s.Helper()
	body, err := json.Marshal(in)
	s.must(err)
	r := httptest.NewRequest(method, "https://harbour.example/admin/api"+path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := s.serve(r)
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName {
			s.session = cookie
		}
	}
	out := values{}
	if w.Body.Len() > 0 {
		s.must(json.Unmarshal(w.Body.Bytes(), &out))
	}
	return w.Code, out
}

// do is ask for what has to work. It answers with the address of what was made, such as /pages/5.
func (s *site) do(method, path string, in any) string {
	s.Helper()
	code, out := s.ask(method, path, in)
	if code >= 300 {
		s.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return fmt.Sprint(path, "/", out["id"])
}

func (s *site) signIn() {
	s.Helper()
	s.do("POST", "/login", values{"email": "ada@example.com", "password": "secret123"})
}

func (s *site) upload(what, name string, content []byte) {
	s.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", name)
	s.must(err)
	_, _ = part.Write(content)
	s.must(form.Close())
	r := httptest.NewRequest("POST", "https://harbour.example/admin/api/"+what+"/upload", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	if w := s.serve(r); w.Code >= 300 {
		s.Fatalf("%s: %d %s", name, w.Code, w.Body)
	}
}

// The pictures are as they were packed once, because Go packs them in another way now and then. The first has 400 x 200 pixels.
const (
	quay  = "iVBORw0KGgoAAAANSUhEUgAAAZAAAADIAQAAAADubopPAAAAOklEQVR42u3LIQEAAAwCMPpHISUZLu42v/QsiqIoiqIoiqIoiqIoiqIoiqIoiqIoiqIoiqIoiqL8lAEktPIYsNm1tAAAAABJRU5ErkJggg=="
	crane = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
)

func unpacked(picture string) []byte {
	content, _ := base64.StdEncoding.DecodeString(picture)
	return content
}

// form is what the form of a page, a snippet or a setting sends, with some of it changed.
func (s *site) form(path string, changes values) values {
	s.Helper()
	code, out := s.ask("GET", path, nil)
	if code != http.StatusOK {
		s.Fatalf("GET %s: %d %v", path, code, out)
	}
	form := values{}
	for _, f := range out["fields"].([]any) {
		field := f.(map[string]any)
		form[field["name"].(string)] = cmp.Or(field["value"], any(""))
	}
	maps.Copy(form, changes)
	return form
}

func (s *site) save(path string, changes values) {
	s.Helper()
	s.do("PUT", path, s.form(path, changes))
}

// story makes a page.
func (s *site) story(parent, title string) string {
	s.Helper()
	slug := strings.ReplaceAll(strings.ToLower(title), " ", "-")
	path := s.do("POST", "/pages", values{"parent": strings.TrimPrefix(parent, "/pages/"), "content_type": "updates.Story", "title": title, "slug": slug})
	s.write(path, title)
	return path
}

// write puts something into every field of a page.
func (s *site) write(path, title string) {
	s.Helper()
	s.save(path, values{
		"summary": "Two lines about\n\"" + title + "\" & <more>.", "body": `<h2>The quay</h2><p>With <strong>bold</strong> words and a <a href="https://example.com/?a=1&amp;b=2">link</a>.</p>`,
		"parts": everyBlock, "cover": "1", "paper": "1", "author": "1", "stars": "4", "price": "19.75", "seats": "120", "is_open": "true",
		"day": "2012-12-24", "hour": "18:30", "starts": "2012-05-04T09:30", "number": "No. " + title,
		"meta_title": "For the search: " + title, "meta_description": "What the results say.", "og_image_id": "1", "no_index": fmt.Sprint(title == "Changed"),
	})
}

const everyBlock = `{"items":[
	{"type":"rich_text","value":"<p>A text with <em>emphasis</em>.</p>"}, {"type":"char","value":"One line"}, {"type":"text","value":"Two\nlines"},
	{"type":"block_quote","value":{"content":"The sea is patient.","citation":"Ada"}}, {"type":"raw_html","value":"<table><tr><td>1</td></tr></table>"},
	{"type":"integer","value":14}, {"type":"float","value":2.5}, {"type":"decimal","value":"4.50"}, {"type":"boolean","value":true},
	{"type":"date","value":"2012-10-30"}, {"type":"time","value":"07:15"}, {"type":"datetime","value":"2012-10-30T07:15:00Z"},
	{"type":"email","value":"ada@example.com"}, {"type":"url","value":"https://example.com/a?b=c&d"}, {"type":"embed","value":"https://www.youtube.com/watch?v=dQw4w9WgXcQ"},
	{"type":"image_chooser","value":1}, {"type":"document_chooser","value":1}, {"type":"page_chooser","value":3}, {"type":"align","value":"right"},
	{"type":"topics","value":["sea","town"]}, {"type":"writer","value":{"snippet_type":"authors","snippet_id":1}},
	{"type":"box","value":{"title":"Facts","facts":{"items":[{"type":"char","value":"Built in 1911"},{"type":"image_chooser","value":1}]}}}
]}`

// fill makes one of everything that is stored. It stays as it is, because the kept sites have come from it. What later versions store
// in addition belongs into goOn.
func (s *site) fill() {
	s.Helper()
	_, err := s.app.CreateSuperuser("ada@example.com", "secret123", "Ada", "Marsh")
	s.must(err)
	s.signIn()

	s.upload("media", "quay.png", unpacked(quay))
	s.upload("media", "crane.png", unpacked(crane))
	s.upload("documents", "menu.txt", []byte("Fish on Friday"))
	s.upload("documents", "tides.txt", []byte("High at noon"))
	s.do("PUT", "/media/1", values{"title": "The quay", "alt_text": `A quay "at night"`, "focal_point": "10,20"})
	s.do("DELETE", "/media/2", nil)
	s.do("DELETE", "/documents/2", nil)

	ada := s.do("POST", "/snippets/authors", values{"name": "Ada", "bio": "<p>Writes about <em>ships</em>.</p>", "portrait": "1", "born": "2001-02-03"})
	s.save(ada, values{"name": "Ada Marsh"})
	s.do("DELETE", s.do("POST", "/snippets/authors", values{"name": "Tomas", "bio": "<p>Gone.</p>"}), nil)
	s.do("PUT", "/settings/contact", values{"phone": "123", "opens": "08:00", "parts": everyBlock})
	s.save("/settings/contact", values{"phone": "456"})

	home := "/pages/2"
	s.write(home, "Home")
	s.do("POST", home+"/publish", nil)
	news := s.story(home, "News")
	s.do("POST", news+"/publish", nil)
	live := func(title string) string {
		path := s.story(news, title)
		s.do("POST", path+"/publish", nil)
		return path
	}
	changed := live("Changed")
	s.save(changed, values{"title": "Changed again", "summary": "Not online yet"})
	s.story(news, "Never online")
	s.do("POST", s.story(news, "Planned")+"/schedule", values{"at": "2096-05-04T09:30:00Z"})
	replaced := live("Replaced later")
	s.save(replaced, values{"parts": `{"items":[{"type":"char","value":"Only this"}]}`})
	s.do("POST", replaced+"/schedule", values{"at": "2096-06-04T09:30:00Z"})
	s.do("POST", s.story(news, "For review")+"/submit", values{"note": "Please look"})
	back := live("Sent back")
	s.save(back, values{"stars": "2"})
	s.do("POST", back+"/submit", nil)
	s.do("POST", back+"/send-back", values{"comment": "Two stars?"})
	renamed := live("Renamed")
	s.save(renamed, values{"slug": "another-name"})
	s.do("POST", renamed+"/publish", nil)
	s.do("POST", live("Offline")+"/unpublish", nil)
	moved := s.story(home, "Moved")
	s.do("POST", "/pages/bulk", values{"action": "move", "ids": []int{number(moved)}, "parent": number(news)})
	s.do("PUT", moved+"/position", values{"index": 1})
	gone := live("Deleted section")
	s.do("POST", s.story(gone, "Deleted page")+"/publish", nil)
	s.story(gone, "Deleted draft")
	s.do("DELETE", gone, nil)

	s.do("POST", "/roles", values{"name": "helpers", "display_name": "Helpers", "description": "They help.", "permissions": []string{"admin:access", "page:view", "page:edit"}})
	s.do("POST", "/users", values{"email": "bob@example.com", "password": "secret1234", "first_name": "Bob", "last_name": "O'Hara", "role": "helpers", "is_active": "1"})
	s.do("POST", "/sites", values{"hostname": "second.example", "site_name": "Second", "root_page": strings.TrimPrefix(news, "/pages/")})
	s.do("POST", "/redirects", values{"site": "1", "old_path": "/old", "url": "https://example.com/new", "temporary": "1"})
	s.do("POST", "/redirects", values{"site": "1", "old_path": "/older", "page": strings.TrimPrefix(news, "/pages/")})
}

// emptyTrash does what happens in the kept sites: before v0.1.4 the trash bin had copies, and an update leaves them behind.
func (s *site) emptyTrash() {
	s.Helper()
	deleted := s.app.DB().Unscoped().Where("deleted_at IS NOT NULL").Session(&gorm.Session{})
	for _, all := range []any{&story{}, &media.Image{}, &media.Document{}, &author{}} {
		s.must(deleted.Delete(all).Error)
	}
	s.must(errors.Join(s.app.DB().Migrator().DropTable(&trash.Entry{}), trash.Migrate(s.app.DB())))
}

// nothingIsLeft says that the versions and the files of what was in the trash bin are gone with it.
func (s *site) nothingIsLeft() {
	s.Helper()
	s.must(media.LibraryOf(s.app.DB()).FinishDeleting(s.Context())) // the first job of the program may be at it still
	files, err := filepath.Glob(filepath.Join(s.dir, "media", "trash", "*"))
	s.must(err)
	var versions []versioning.Revision
	s.must(s.app.DB().Select("content_type", "object_id").Where("content_type = 'updates.Story' AND object_id NOT IN (SELECT id FROM gotail_pages)").
		Or("content_type = 'snippet:authors' AND object_id NOT IN (SELECT id FROM authors)").Find(&versions).Error)
	if len(files)+len(versions) > 0 {
		s.Errorf("of what was in the trash bin there are still the files %v and the versions %v", files, versions)
	}
}

func number(path string) (n int) {
	_, _ = fmt.Sscan(path[strings.LastIndex(path, "/")+1:], &n)
	return n
}

// goOn does what people do next: everything that was left half done is finished, and all that was deleted comes back.
func (s *site) goOn() {
	s.Helper()
	_, trash := s.ask("GET", "/trash?per_page=100", nil)
	for _, entry := range slices.Backward(trash["rows"].([]any)) {
		s.do("POST", fmt.Sprintf("/trash/%v/restore", entry.(map[string]any)["id"]), nil)
	}
	_, list := s.ask("GET", "/pages?flat=true&per_page=100", nil)
	for _, row := range list["rows"].([]any) {
		path := fmt.Sprint("/pages/", row.(map[string]any)["id"])
		_, history := s.ask("GET", path+"/revisions?per_page=100", nil)
		if old := history["rows"].([]any); len(old) > 2 { // the very first one has only a title
			s.do("POST", fmt.Sprintf("%s/revisions/%v/restore", path, old[len(old)-2].(map[string]any)["id"]), nil)
		}
		s.save(path, values{"summary": "Later"})
		s.do("POST", path+"/publish", nil)
	}
	s.save("/snippets/authors/1", values{"name": "Ada M."})
	s.save("/settings/contact", values{"phone": "789"})
	s.do("DELETE", "/media/1", nil)
}

// recent is a time since the first version. Those in the content of the site are older, or far away.
var recent = regexp.MustCompile(`20[2-8]\d-\d\d-\d\d([T ]\d\d:\d\d(:[\d.]+)?(Z|[+-]\d\d:\d\d)?)?`)

// everything is what the admin and the site answer at every address.
func (s *site) everything() map[string]string {
	s.Helper()
	out := map[string]string{}
	get := func(path string) values {
		s.Helper()
		code, answer := s.ask("GET", path, nil)
		delete(answer, "version") // it is made from the time of the last change
		text, _ := json.MarshalIndent(answer, "", " ")
		out["admin "+path] = recent.ReplaceAllString(fmt.Sprintln(code, string(text)), "some day")
		return answer
	}
	rows := func(list string) (paths []string) {
		s.Helper()
		path, _, _ := strings.Cut(list, "?")
		found, _ := get(list)["rows"].([]any)
		for _, row := range found {
			paths = append(paths, fmt.Sprint(path, "/", row.(map[string]any)["id"]))
		}
		return paths
	}
	history := func(path string) {
		for _, version := range rows(path + "/revisions?per_page=100") {
			get(fmt.Sprintf("%s/revisions/diff?from=%d&to=current", path, number(version)))
			get(fmt.Sprintf("%s/revisions/diff?from=previous&to=%d", path, number(version)))
		}
	}
	urls := []string{"/", "/old", "/older", "/nowhere", "/sitemap.xml", "/robots.txt"}
	for _, path := range rows("/pages?flat=true&per_page=100") {
		info, _ := get(path)["page"].(map[string]any)
		if url, _ := info["url"].(string); url != "" {
			urls = append(urls, url)
		}
		get(path + "/reviews")
		history(path)
	}
	for _, path := range rows("/snippets/authors?per_page=100") {
		get(path)
		get(path + "/uses")
		history(path)
	}
	for _, path := range strings.Fields(`/dashboard /pages /pages?parent=2&per_page=100 /pages/uses?ids=3 /reviews /snippet-types /media /media/1 /media/1/uses /media/2 /documents
		/documents/1 /documents/1/uses /documents/2 /users /users/1 /users/2 /roles /roles/helpers /roles/editor /settings-types /settings/contact /trash?per_page=100
		/audit?per_page=200 /sites /sites/1 /sites/2 /redirects /redirects/1 /redirects/2 /search?q=Changed /search?q=patient`) {
		get(path)
	}
	for _, url := range urls {
		for _, host := range []string{"https://harbour.example", "https://second.example"} {
			w := s.serve(httptest.NewRequest("GET", host+strings.TrimPrefix(url, "https://harbour.example"), nil))
			out["site "+host+" "+url] = recent.ReplaceAllString(fmt.Sprintln(w.Code, w.Header().Get("Location"), w.Body), "some day")
		}
	}
	return out
}

func (s *site) compare(when string, want map[string]string) {
	s.Helper()
	got := s.everything()
	for _, at := range slices.Sorted(maps.Keys(want)) {
		if got[at] == want[at] {
			continue
		}
		a, b := strings.Split(got[at], "\n"), strings.Split(want[at], "\n")
		i := 0
		for i < len(a)-1 && i < len(b)-1 && a[i] == b[i] {
			i++
		}
		s.Errorf("%s, %s, line %d: %.300s\nA site of this version has: %.300s", when, at, i, a[i], b[i])
	}
	for at := range got {
		if _, ok := want[at]; !ok {
			s.Errorf("%s there is %s, and a site of this version has no such thing", when, at)
		}
	}
}

func (s *site) keep(file string) {
	_ = s.app.Close()
	if name := s.db.Name(); name == "postgres" {
		var db string
		s.must(s.db.Raw("SELECT current_database()").Scan(&db).Error)
		args := append(strings.Fields(*pgDump), "--inserts", "--no-owner", "--no-privileges", db)
		dump, err := exec.Command(args[0], args[1:]...).Output()
		s.must(err)
		s.must(os.WriteFile(filepath.Join(s.dir, "site.sql"), dump, 0o644))
	}
	s.close()
	s.must(os.MkdirAll(filepath.Dir(file), 0o755))
	f, err := os.Create(file)
	s.must(err)
	packed := zip.NewWriter(f)
	s.must(packed.AddFS(os.DirFS(s.dir)))
	s.must(packed.Close())
	s.must(f.Close())
}

func unpack(t *testing.T, file, dir string) {
	t.Helper()
	packed, err := zip.OpenReader(file)
	if err == nil {
		defer packed.Close()
		err = os.CopyFS(dir, packed)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// runSQL runs what pg_dump has written, if there is such a file. Its settings are for a connection of its own.
func (s *site) runSQL(file string) {
	dump, err := os.ReadFile(file)
	if err != nil {
		return
	}
	for _, statement := range strings.Split(string(dump), ";\n") {
		var lines []string
		for line := range strings.Lines(statement) {
			if !strings.HasPrefix(line, "--") && !strings.HasPrefix(line, `\`) {
				lines = append(lines, line)
			}
		}
		text := strings.TrimSpace(strings.Join(lines, ""))
		if text != "" && !strings.HasPrefix(text, "SET ") && !strings.Contains(text, "set_config") {
			s.must(s.db.Exec(text).Error)
		}
	}
}
