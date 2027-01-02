package tests

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"gotail.org"
	"gotail.org/core/audit"
	"gotail.org/core/auth"
	"gotail.org/core/cache"
	"gotail.org/core/page"
	"gotail.org/core/search"
	"gotail.org/core/snippet"
	"gotail.org/core/streamfield"
	"gotail.org/core/streamfield/blocks"
	"gotail.org/internal/testutil"
)

type front struct {
	page.BasePage `gorm:"embedded"`
	Greets        bool                             `json:"greets"`
	Body          streamfield.Schema[longreadBody] `json:"body"`
}

func (front) ContentType() string          { return "news.Front" }
func (front) TemplatePath() string         { return "templates/front.html" }
func (front) AllowedParentTypes() []string { return nil }
func (front) AllowedChildTypes() []string  { return nil }

type frontContext struct {
	front
	Latest []section
	Name   string
}

func (c *frontContext) Shout() string { return strings.ToUpper(c.Name) }

type tools struct{ asked func() }

func (f front) GetContext(request *gotail.Request) (any, error) {
	request.Config().Custom.(tools).asked()
	switch f.Slug {
	case "gone":
		return nil, page.ErrNotFound
	case "broken":
		return nil, errors.New("no ink")
	case "careless":
		var author *section
		return author.Intro, nil
	case "plain":
		return nil, nil
	}
	context := frontContext{front: f, Name: "nobody"}
	if f.Greets {
		if user := request.User(); user != nil {
			context.Name = user.Base().FirstName
		}
	}
	err := request.DB().Scopes(request.Site().Pages).Where("live").Order("id DESC").Limit(2).Find(&context.Latest).Error
	return context, err
}

func TestGetContext(t *testing.T) {
	asked := 0
	project := newProject(t, gotail.Config{Custom: tools{asked: func() { asked++ }}}, map[string]string{
		"front.html":   `{{.Title}}, {{with .Name}}{{.}}{{end}}{{range .Latest}} {{.Title}} {{.URL}} {{.Intro}};{{end}}`,
		"section.html": `{{.Title}}`,
	}, &front{}, &section{})
	for _, slug := range []string{"one", "two", "three"} {
		project.publish(project.home, slug, &section{Intro: "no " + slug})
	}
	for _, slug := range []string{"news", "gone", "broken", "careless"} {
		project.publish(project.home, slug, &front{})
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	for range 2 {
		if code, body := project.visit("/news"); code != 200 || body != "NEWS, nobody THREE /three no three; TWO /two no two;" {
			t.Errorf("a visitor gets %d %q", code, body)
		}
	}
	if asked != 1 {
		t.Errorf("the context of a page that is the same for all was made %d times", asked)
	}
	for path, want := range map[string]int{"/gone": 404, "/broken": 500, "/careless": 500} {
		if code, _ := project.visit(path); code != want {
			t.Errorf("%s gives %d, want %d", path, code, want)
		}
	}
	for _, why := range []string{"no ink", "nil pointer", "request_test.go"} {
		if !strings.Contains(log.String(), why) {
			t.Errorf("the log does not say why a page failed, %q is not in it: %s", why, &log)
		}
	}
	if key := gotail.GetApp().Config().SecretKey; key != "" {
		t.Errorf("a method gets the SecretKey %q", key)
	}
}

func TestAPageForOneIsNotKeptForOthers(t *testing.T) {
	asked := 0
	project := newProject(t, gotail.Config{Custom: tools{asked: func() { asked++ }}}, map[string]string{"front.html": `Hello {{.Shout}}!`}, &front{}, &section{})
	var sessions []string
	for _, name := range []string{"Ada", "Yann"} {
		email, password := strings.ToLower(name)+"@test.dev", "a-long-password"
		if _, err := auth.CreateSuperuser(project.DB(), email, password, name, ""); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, signIn(t, project.App, email, password))
	}
	project.publish(project.home, "club", &front{Greets: true})
	for _, step := range []struct {
		cookie, want, control string
		asked                 int
	}{
		{"", "Hello NOBODY!", "", 1},
		{"", "Hello NOBODY!", "", 0},
		{sessions[0], "Hello ADA!", "private, no-cache", 1},
		{sessions[1], "Hello YANN!", "private, no-cache", 1},
		{sessions[0], "Hello ADA!", "private, no-cache", 1},
		{"made-up", "Hello NOBODY!", "", 1},
		{"", "Hello NOBODY!", "", 0},
	} {
		asked = 0
		r := httptest.NewRequest("GET", "/club", nil)
		if step.cookie != "" {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: step.cookie})
		}
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, r)
		if w.Body.String() != step.want || asked != step.asked || w.Header().Get("Cache-Control") != step.control || w.Header().Get("Vary") != "Cookie" {
			t.Errorf("with the cookie %q: %q, made %d times, %v; want %+v", step.cookie, w.Body, asked, w.Header(), step)
		}
	}
}

type newest struct {
	Count int `json:"count"`
}

func (newest) Type() string                { return "newest" }
func (newest) Meta() streamfield.BlockMeta { return streamfield.BlockMeta{Label: "Newest"} }
func (newest) Validate() error             { return nil }
func (newest) TemplatePath() string        { return "templates/blocks/newest.html" }

func (n newest) GetContext(request *gotail.Request) (any, error) {
	var found []section
	err := request.DB().Scopes(request.Site().Pages).Where("live").Order("id DESC").Limit(n.Count).Find(&found).Error
	return found, err
}

func TestABlockOnTwoSites(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	streamfield.RegisterBlock(newest{})
	longreadBlocks = []streamfield.Block{newest{}}
	project := newProject(t, gotail.Config{BaseURL: "https://land.example"}, map[string]string{
		"longread.html":      `{{if eq .Site.Hostname "sea.example"}}Ahoy! {{end}}{{.Title}}:{{.Body.HTML}}{{range .Children}} ({{.Title}}{{.Body.HTML}}){{end}}`,
		"section.html":       `{{.Title}}`,
		"404.html":           `{{.Title}} on {{.Site.Hostname}}`,
		"blocks/newest.html": `{{range .}} {{.Title}}{{end}}`,
	}, &longread{}, &section{})
	list := func() *longread {
		p := &longread{}
		if err := json.Unmarshal([]byte(`{"items":[{"type":"newest","value":{"count":2}}]}`), &p.Body); err != nil {
			t.Fatal(err)
		}
		return p
	}
	root, err := pagesOf(project).GetPageByPath(context.Background(), page.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	sea := project.publish(root, "sea", &section{})
	if err := project.DB().Create(&page.Site{Hostname: "sea.example", RootPageID: sea.ID}).Error; err != nil {
		t.Fatal(err)
	}
	for _, at := range []struct {
		parent *page.BasePage
		names  []string
	}{{project.home, []string{"field", "wood"}}, {sea, []string{"fog", "tide"}}} {
		project.publish(project.publish(at.parent, "list", list()), "inner", list())
		for _, name := range at.names {
			project.publish(at.parent, name, &section{})
		}
	}
	project.Mux().HandleFunc("GET /own", func(w http.ResponseWriter, r *http.Request) {
		request := gotail.RequestOf(r)
		var found []*longread
		if err := request.DB().Scopes(request.Site().Pages).Where("title = ?", "INNER").Find(&found).Error; err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, len(found), found[0].Body.HTML())
	})
	project.Mux().HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		for _, site := range []page.SiteTree{{}, gotail.RequestOf(r).Site()} {
			found, err := searchOf(project).Search(r.Context(), "inner", search.SearchOptions{Site: site})
			if err != nil {
				t.Error(err)
			}
			for _, hit := range found {
				fmt.Fprint(w, hit.URL, "@", hit.Site.Hostname, " ")
			}
			fmt.Fprint(w, "| ")
		}
	})
	for url, want := range map[string]string{
		"land.example/list": "LIST: WOOD FIELD (INNER WOOD FIELD)",
		"sea.example/list":  "Ahoy! LIST: TIDE FOG (INNER TIDE FOG)",
		"land.example/own":  "1 WOOD FIELD",
		"sea.example/own":   "1 TIDE FOG",
		"sea.example/search": "https://land.example/list/inner@land.example https://sea.example/list/inner@sea.example | " +
			"https://sea.example/list/inner@sea.example | ",
		"sea.example/deep": "404 Not Found on sea.example",
	} {
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, httptest.NewRequest("GET", "https://"+url, nil))
		if w.Body.String() != want {
			t.Errorf("%s gives %d %q, want %q", url, w.Code, w.Body, want)
		}
	}
}

// What all pages of a project have may be a struct in between, blocks included.
type House struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[longreadBody] `json:"body"`
}

type room struct {
	House `gorm:"embedded"`
	Aside *streamfield.Schema[longreadBody] `json:"aside"`
}

func (room) ContentType() string          { return "news.Room" }
func (room) TemplatePath() string         { return "templates/room.html" }
func (room) AllowedParentTypes() []string { return nil }
func (room) AllowedChildTypes() []string  { return nil }

type path struct{ newest }

func (path) Type() string         { return "path" }
func (path) TemplatePath() string { return "templates/blocks/path.html" }
func (path) GetContext(request *gotail.Request) (any, error) {
	return request.HTTP().URL.Path, nil
}

type paths struct{}

func (paths) Blocks() []streamfield.Block { return []streamfield.Block{path{}} }

type inFrame struct {
	Inner streamfield.Schema[paths]
}

type frame struct{ inFrame }

func (frame) Type() string         { return "frame" }
func (frame) TemplatePath() string { return "templates/blocks/frame.html" }

func TestTheBlocksOfAnEmbeddedStructGetTheRequest(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	streamfield.RegisterBlock(path{})
	longreadBlocks = []streamfield.Block{path{}, frame{}}
	project := newProject(t, gotail.Config{}, map[string]string{"room.html": `{{.Body.HTML}}{{with .Aside}} {{.HTML}}{{end}}`, "blocks/path.html": `{{.}}`, "blocks/frame.html": `[{{.Inner.HTML}}]`}, &room{})
	attic := &room{}
	if err := json.Unmarshal([]byte(`{"items":[{"type":"path","value":{}}]}`), &attic.Body); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "cellar", &room{House: House{Body: attic.Body}})
	attic.Aside = &attic.Body
	project.publish(project.home, "attic", attic)
	hall, picture := &room{}, frame{}
	if err := errors.Join(picture.Inner.Append(path{}), hall.Body.Append(picture)); err != nil {
		t.Fatal(err)
	}
	project.publish(project.home, "hall", hall)
	for path, want := range map[string]string{"/attic": "/attic /attic", "/cellar": "/cellar", "/hall": "[/hall]"} {
		if code, body := project.visit(path); code != 200 || body != want {
			t.Errorf("%s gives %d %q, want %q", path, code, body, want)
		}
	}
}

type teaser struct {
	ID   uint                             `gorm:"primarykey"`
	Body streamfield.Schema[longreadBody] `json:"body"`
}

func (teaser) TableName() string    { return "teasers" }
func (teaser) TemplatePath() string { return "templates/snippets/teasers.html" }
func (teaser) DisplayName() string  { return "Teasers" }

type tease struct{ Teaser snippet.Ref[teaser] }

func (tease) Type() string         { return "tease" }
func (tease) TemplatePath() string { return "templates/blocks/tease.html" }

// A block shows an entry as the template of the entry has it, or as the template of the block does.
func TestTheBlocksOfASnippetGetTheRequest(t *testing.T) {
	for _, text := range []string{`{{.Teaser.HTML}}`, `{{.Teaser.Get.Body.HTML}}`} {
		snippet.ResetSnippets()
		defer snippet.ResetSnippets()
		snippet.RegisterSnippet(&teaser{})
		streamfield.ResetBlocks()
		defer streamfield.ResetBlocks()
		streamfield.RegisterBlock(path{})
		longreadBlocks = []streamfield.Block{path{}, tease{}}
		project := newProject(t, gotail.Config{}, map[string]string{"longread.html": `{{.Body.HTML}}`, "blocks/path.html": `{{.}}`, "snippets/teasers.html": `{{.Body.HTML}}`, "blocks/tease.html": text}, &longread{})
		shown, attic := &teaser{}, &longread{}
		if err := json.Unmarshal([]byte(`{"items":[{"type":"path","value":{}}]}`), &shown.Body); err != nil {
			t.Fatal(err)
		}
		if err := project.DB().Create(shown).Error; err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(fmt.Appendf(nil, `{"items":[{"type":"tease","value":{"teaser":{"snippet_type":"teasers","snippet_id":%d}}}]}`, shown.ID), &attic.Body); err != nil {
			t.Fatal(err)
		}
		project.publish(project.home, "attic", attic)
		if code, body := project.visit("/attic"); code != 200 || body != "/attic" {
			t.Errorf("with %s a visitor gets %d %q", text, code, body)
		}
	}
}

// What only one site has is a field of its front page, and every page shows it, also this one.
func TestTheBlocksOfTheFrontPageAreOnEveryPage(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	blocks.RegisterAll()
	streamfield.RegisterBlock(newest{})
	longreadBlocks = []streamfield.Block{newest{}, showsPage{}}
	const footer = `{{.Title}} |{{.Home.Body.HTML}}`
	project := newProject(t, gotail.Config{BaseURL: "https://land.example"}, map[string]string{
		"longread.html":          footer,
		"section.html":           footer,
		"404.html":               footer,
		"blocks/newest.html":     `{{range .}} {{.Title}}{{end}}`,
		"blocks/shows_page.html": `{{with .Page.Get}}[{{.Title}}{{.Home.Body.HTML}}{{.Body.HTML}}]{{end}}`,
	}, &longread{}, &section{})
	ctx := context.Background()
	root, err := pagesOf(project).GetPageByPath(ctx, page.RootPath)
	if err != nil {
		t.Fatal(err)
	}
	sea := project.publish(root, "sea", &longread{})
	if err := project.DB().Create(&page.Site{Hostname: "sea.example", RootPageID: sea.ID}).Error; err != nil {
		t.Fatal(err)
	}
	for front, below := range map[*page.BasePage]string{project.home: "wood", sea: "tide"} {
		project.publish(front, below, &section{})
		p := &longread{BasePage: *front}
		items := fmt.Sprintf(`{"items":[{"type":"newest","value":{"count":2}},{"type":"shows_page","value":{"page":%d}}]}`, front.ID)
		if err := json.Unmarshal([]byte(items), &p.Body); err != nil {
			t.Fatal(err)
		}
		if err := pagesOf(project).Publish(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for url, want := range map[string]string{
		"land.example/":     "Home | WOOD[Home]",
		"land.example/wood": "WOOD | WOOD[Home]",
		"land.example/gone": "404 Not Found | WOOD[Home]",
		"sea.example/":      "SEA | TIDE[SEA]",
		"sea.example/tide":  "TIDE | TIDE[SEA]",
		"sea.example/gone":  "404 Not Found | TIDE[SEA]",
	} {
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, httptest.NewRequest("GET", "https://"+url, nil))
		if w.Body.String() != want {
			t.Errorf("%s gives %d %q, want %q", url, w.Code, w.Body, want)
		}
	}
}

func TestARouteHasTheRequest(t *testing.T) {
	project := newProject(t, gotail.Config{SiteName: "The Harbour Post"}, map[string]string{"section.html": `{{.Title}}`}, &section{})
	if _, err := newSuperuser(project, "ada@test.dev", "pw-ada-123", "Ada", "Marsh"); err != nil {
		t.Fatal(err)
	}
	project.Mux().HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
		request := gotail.RequestOf(r)
		name := "stranger"
		if user := request.User(); user != nil {
			name = user.Base().FirstName
		}
		fmt.Fprintf(w, "%s, %s, %s, %d", name, request.Config().SiteName, request.HTTP().FormValue("q"), request.Site().RootPageID)
	})
	cookie := signIn(t, project.App, "ada@test.dev", "pw-ada-123")
	for value, name := range map[string]string{"": "stranger", cookie: "Ada"} {
		r := httptest.NewRequest("GET", "/hello?q=fog", nil)
		if value != "" {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: value})
		}
		w := httptest.NewRecorder()
		project.Handler().ServeHTTP(w, r)
		if want := fmt.Sprintf("%s, The Harbour Post, fog, %d", name, project.home.ID); w.Body.String() != want {
			t.Errorf("a route says %q, want %q", w.Body, want)
		}
	}
}

type feed struct {
	page.BasePage `gorm:"embedded"`
}

func (feed) ContentType() string          { return "news.Feed" }
func (feed) TemplatePath() string         { return "" }
func (feed) AllowedParentTypes() []string { return nil }
func (feed) AllowedChildTypes() []string  { return nil }

func (f feed) GetContext(request *gotail.Request) (any, error) {
	switch request.HTTP().FormValue("as") {
	case "elsewhere":
		return gotail.Redirect("/elsewhere"), nil
	case "page":
		return nil, nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<rss>", f.Title) }), nil
}

func TestAPageWithoutATemplateAnswers(t *testing.T) {
	project := newProject(t, gotail.Config{}, nil, &section{}, &feed{})
	project.publish(project.home, "feed", &feed{})
	if code, body := project.visit("/feed"); code != 200 || body != "<rss>FEED" {
		t.Errorf("a visitor gets %d %q", code, body)
	}
	w := httptest.NewRecorder()
	project.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/feed?as=elsewhere", nil))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/elsewhere" {
		t.Errorf("a redirect is %d to %q", w.Code, w.Header().Get("Location"))
	}
	if _, body := project.visit("/sitemap.xml"); !strings.Contains(body, "/feed<") {
		t.Errorf("the sitemap lacks the page: %s", body)
	}
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	if code, _ := project.visit("/feed?as=page"); code != 500 || !strings.Contains(log.String(), "no template") {
		t.Errorf("a page that has neither gives %d, and the log %s", code, &log)
	}
}

type (
	wrongContext struct{ front }
	wrongPost    struct{ front }
)

func (wrongContext) GetContext(context.Context) any       { return nil }
func (wrongPost) Post(http.ResponseWriter, *http.Request) {}

func TestAWrongMethodIsRefused(t *testing.T) {
	project := newProject(t, gotail.Config{Custom: tools{}}, nil, &section{})
	for want, p := range map[string]page.PageInterface{"GetContext has to be func(*gotail.Request)": &wrongContext{}, "Post has to be func(*gotail.Request)": &wrongPost{}} {
		func() {
			defer func() {
				if got := fmt.Sprint(recover()); !strings.Contains(got, want) {
					t.Errorf("registering gives %q, want %q", got, want)
				}
			}()
			project.RegisterPageType(p)
		}()
	}
}

func TestATypeThatComesTooLate(t *testing.T) {
	project := newProject(t, gotail.Config{}, nil, &section{})
	for name, register := range map[string]func(){
		"RegisterPageType": func() { project.RegisterPageType(&feed{}) },
		"RegisterSnippet":  func() { project.RegisterSnippet(&lateSnippet{}) },
		"RegisterSetting":  func() { project.RegisterSetting(&lateSetting{}) },
	} {
		func() {
			defer func() {
				if got := fmt.Sprint(recover()); !strings.Contains(got, name) || !strings.Contains(got, "before app.Setup()") {
					t.Errorf("%s after Setup gives %q", name, got)
				}
			}()
			register()
		}()
	}
}

type (
	lateSnippet struct{ ID uint }
	lateSetting struct{ ID uint }
)

func (lateSnippet) TableName() string   { return "late_snippets" }
func (lateSnippet) DisplayName() string { return "Late" }
func (lateSetting) TableName() string   { return "late_settings" }
func (lateSetting) DisplayName() string { return "Late" }

// fragile is a page type with a mistake in what it answers itself.
type fragile struct {
	page.BasePage `gorm:"embedded"`
	Intro         string `json:"intro"`
}

func (fragile) ContentType() string          { return "news.Fragile" }
func (fragile) TemplatePath() string         { return "templates/fragile.html" }
func (fragile) AllowedParentTypes() []string { return nil }
func (fragile) AllowedChildTypes() []string  { return nil }

func (f *fragile) GetContext(*gotail.Request) (any, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("Content-Length", "2000")
		if f.Intro == "half" {
			fmt.Fprint(w, "one half")
			w.(http.Flusher).Flush()
		}
		if f.Intro != "" {
			panic("and no more")
		}
	}), nil
}

// ship is a snippet with a mistake in a hook of GORM.
type ship struct {
	ID   uint
	Name string `json:"name"`
}

func (ship) TableName() string   { return "ships" }
func (ship) DisplayName() string { return "Ships" }

func (s *ship) AfterFind(*gorm.DB) error {
	if s.Name == "broken" {
		panic("no such ship")
	}
	return nil
}

type panickyCache struct {
	cache.Cache
	isBroken *atomic.Bool
}

func (c panickyCache) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if c.isBroken.Load() {
		panic("no such cache")
	}
	return c.Cache.Get(ctx, key)
}

func TestAPanicInTheProjectIsAnAnswer(t *testing.T) {
	snippet.ResetSnippets()
	defer snippet.ResetSnippets()
	snippet.RegisterSnippet(&ship{})
	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	kept := panickyCache{cache.NewMemory(), new(atomic.Bool)}
	project := newProject(t, gotail.Config{Cache: kept}, map[string]string{"fragile.html": ``, "500.html": `Sorry`}, &fragile{})
	for _, intro := range []string{"", "early", "half"} {
		project.publish(project.home, cmp.Or(intro, "fine"), &fragile{Intro: intro})
	}
	for path, want := range map[string][2]string{"/fine": {"no such cache", "Internal Server Error\n"}, "/early": {"and no more", "Sorry"}} {
		log.Reset()
		kept.isBroken.Store(path == "/fine")
		if code, body := project.visit(path); code != 500 || body != want[1] || !strings.Contains(log.String(), want[0]) {
			t.Errorf("%s answers %d %q, and the log says %.300s", path, code, body, &log)
		}
	}
	kept.isBroken.Store(false)
	w := httptest.NewRecorder()
	project.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/early", nil))
	if w.Header().Get("Cache-Control") != "" || w.Header().Get("Content-Length") != "5" {
		t.Errorf("the page for errors comes with the headers of what was to be answered: %v", w.Header())
	}
	server := httptest.NewUnstartedServer(project.Handler())
	server.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	server.Start()
	defer server.Close()
	res, err := http.Get(server.URL + "/half")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err == nil {
		t.Errorf("half of an answer looks complete: %q", body)
	}

	if _, err := newSuperuser(project, "admin@test.dev", "pw-admin", "Ada", "Marsh"); err != nil {
		t.Fatal(err)
	}
	token, err := auth.NewStore(project.DB(), testutil.SecretKey, 0).Create(1, false)
	if err != nil {
		t.Fatal(err)
	}
	env := &testEnv{app: project.App, cookie: token}
	if err := project.DB().Create(&ship{Name: "broken"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		log.Reset()
		if w, out := env.do(t, method, "/admin/api/snippets/ships/1", `{"name":"A"}`); w.Code != 500 || out["error"] != "Something went wrong on the server. Its log has the details." || !strings.Contains(log.String(), "no such ship") {
			t.Errorf("%s answers %d %v, and the log says %.300s", method, w.Code, out, &log)
		}
	}
	var failed audit.Entry
	if err := project.DB().Where("action = ?", "snippet.update").Take(&failed).Error; err != nil || failed.Status != 500 {
		t.Errorf("the audit log has %+v, %v", failed, err)
	}
}
