package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gotail.org"
	"gotail.org/core/auth"
	"gotail.org/core/page"
	"gotail.org/core/streamfield"
	"gotail.org/internal/testutil"
)

type report struct {
	page.BasePage `gorm:"embedded"`
	Summary       string  `json:"summary"`
	Leads         *string `json:"leads"`
}

func (report) ContentType() string          { return "news.Report" }
func (report) TemplatePath() string         { return "templates/report.html" }
func (report) AllowedParentTypes() []string { return nil }
func (report) AllowedChildTypes() []string  { return nil }

type reportContext struct {
	report
	On     string
	Counts bool
}

func (r report) GetContext(request *gotail.Request) (any, error) {
	if r.Leads != nil {
		return gotail.Redirect(*r.Leads), nil
	}
	if r.Summary == "broken" {
		return nil, errors.New("no ink")
	}
	return reportContext{report: r, On: request.Site().Hostname, Counts: !request.IsPreview()}, nil
}

func (r report) Post(*gotail.Request) (any, error) { panic("a form of a preview was sent") }

const reportTemplate = `{{.Title}}, {{.Summary}} on {{.On}}{{if .Counts}}, counted{{end}}{{if .IsPreview}}, a draft{{end}}`

// previewed is a project with a signed-in admin, who looks at pages while editing them.
type previewed struct {
	*project
	cookie string
}

func newPreviewed(t *testing.T, cfg gotail.Config, types ...page.PageInterface) *previewed {
	t.Helper()
	p := newProject(t, cfg, map[string]string{"report.html": reportTemplate}, types...)
	if _, err := p.CreateSuperuser("ada@test.dev", "a-long-password", "Ada", ""); err != nil {
		t.Fatal(err)
	}
	return &previewed{p, signIn(t, p.App, "ada@test.dev", "a-long-password")}
}

func (p *previewed) ask(method, path string, body any) *httptest.ResponseRecorder {
	p.t.Helper()
	sent, err := json.Marshal(body)
	if err != nil {
		p.t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(sent))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: p.cookie})
	w := httptest.NewRecorder()
	p.Handler().ServeHTTP(w, r)
	return w
}

// types is the link to a page with these values in its form.
func (p *previewed) types(id uint, vals map[string]string) string {
	p.t.Helper()
	w := p.ask("PUT", fmt.Sprintf("/admin/api/pages/%d/preview", id), vals)
	var out struct{ URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK || out.URL == "" {
		p.t.Fatalf("previewing page %d: %d %s", id, w.Code, w.Body)
	}
	return out.URL
}

func (p *previewed) get(method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	p.Handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func (p *previewed) wantPreview(link, want string) {
	p.t.Helper()
	w := p.get("GET", link)
	if w.Code != http.StatusOK || w.Body.String() != want {
		p.t.Errorf("%s gives %d %q, want %q", link, w.Code, w.Body, want)
	}
	p.wantPreviewHeaders(w)
}

func (p *previewed) wantPreviewHeaders(w *httptest.ResponseRecorder) {
	p.t.Helper()
	for name, want := range map[string]string{
		"X-Frame-Options": "SAMEORIGIN", "Cache-Control": "no-store", "X-Robots-Tag": "noindex, nofollow", "Referrer-Policy": "strict-origin",
	} {
		if got := w.Header().Values(name); len(got) != 1 || got[0] != want {
			p.t.Errorf("the header %s is %q, want %q", name, got, want)
		}
	}
}

func TestPreviewWithATemplate(t *testing.T) {
	p := newPreviewed(t, gotail.Config{}, &report{})
	storm := p.publish(p.home, "storm", &report{Summary: "It was windy"})
	public := func(when string) {
		t.Helper()
		for range 2 {
			w := p.get("GET", "/storm")
			if want := "STORM, It was windy on localhost, counted"; w.Code != 200 || w.Body.String() != want || w.Header().Get("X-Frame-Options") != "DENY" {
				t.Errorf("%s visitors get %d %q %v", when, w.Code, w.Body, w.Header())
			}
		}
	}
	public("before")
	p.wantPreview(p.types(storm.ID, nil), "STORM, It was windy on localhost, a draft")
	public("during a preview of the same content")
	link := p.types(storm.ID, map[string]string{"title": "Storm!", "summary": "It is windy"})
	if !strings.HasPrefix(link, "/storm?content_type=news.Report&token=") {
		t.Errorf("the link is %s", link)
	}
	p.wantPreview(link, "Storm!, It is windy on localhost, a draft")
	public("during a preview")
	if again := p.types(storm.ID, map[string]string{"title": "Storm!!"}); again != link {
		t.Errorf("the link changed from %s to %s", link, again)
	}
	p.wantPreview(link, "Storm!!, It was windy on localhost, a draft")
	p.wantPreview("/anywhere/else"+link[strings.Index(link, "?"):], "Storm!!, It was windy on localhost, a draft")
	if w := p.get("HEAD", link); w.Code != 200 {
		t.Errorf("HEAD gives %d", w.Code)
	}

	w := p.get("POST", link)
	if w.Code != http.StatusMethodNotAllowed || !strings.Contains(w.Body.String(), "Nothing was sent") {
		t.Errorf("a form on a preview gives %d %s", w.Code, w.Body)
	}
	p.wantPreviewHeaders(w)

	if w := p.ask("POST", fmt.Sprintf("/admin/api/pages/%d/publish", storm.ID), nil); w.Code != 200 {
		t.Fatalf("publishing: %d %s", w.Code, w.Body)
	}
	w = p.get("GET", link)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "This preview has ended") || !strings.Contains(w.Body.String(), `<a href="/storm">`) {
		t.Errorf("after publishing the link gives %d %s", w.Code, w.Body)
	}
	p.wantPreviewHeaders(w)
	public("afterwards")
}

func TestPreviewOfAPageThatNobodySees(t *testing.T) {
	p := newPreviewed(t, gotail.Config{}, &report{})
	draft := &report{Summary: "soon"}
	draft.Title, draft.Slug = "Draft", "draft"
	if err := p.Pages().CreatePage(context.Background(), p.home, draft); err != nil {
		t.Fatal(err)
	}
	link := p.types(draft.ID, nil)
	p.wantPreview(link, "Draft, soon on localhost, a draft")
	// Until the page is online, its address follows its title. A link that somebody has got still works.
	if w := p.ask("PUT", fmt.Sprintf("/admin/api/pages/%d", draft.ID), map[string]string{"title": "Sketch", "slug": "sketch", "summary": "soon"}); w.Code != 200 {
		t.Fatalf("a new address: %d %s", w.Code, w.Body)
	}
	p.wantPreview(link, "Sketch, soon on localhost, a draft")
	for _, path := range []string{"/draft", strings.Replace(link, "news.Report", "news.Other", 1), "/draft?token=" + link[strings.Index(link, "token=")+6:]} {
		if w := p.get("GET", path); w.Code != 404 {
			t.Errorf("%s gives %d %s", path, w.Code, w.Body)
		}
	}
	w := p.get("GET", "/draft?content_type=news.Report&token=00000000-0000-4000-8000-000000000000")
	if body := w.Body.String(); w.Code != 404 || !strings.Contains(body, "This preview has ended") || strings.Contains(body, "<a ") {
		t.Errorf("a made-up link gives %d %s", w.Code, body)
	}

	link = p.types(draft.ID, map[string]string{"leads": "https://else.test/?a=1&b=2"})
	w = p.get("GET", link)
	if body := w.Body.String(); w.Code != 200 || w.Header().Get("Location") != "" || !strings.Contains(body, `<a href="https://else.test/?a=1&amp;b=2">`) {
		t.Errorf("a page that leads on gives %d %v %s", w.Code, w.Header(), body)
	}
	p.wantPreviewHeaders(w)

	var log bytes.Buffer
	defer captureDefaultLog(&log)()
	w = p.get("GET", p.types(draft.ID, map[string]string{"summary": "broken"}))
	if w.Code != 500 {
		t.Errorf("a page that fails gives %d %s", w.Code, w.Body)
	}
	p.wantPreviewHeaders(w)
}

// The admin may be open on one site while the page belongs to another one.
func TestPreviewOfAPageOnAnotherSite(t *testing.T) {
	p := newPreviewed(t, gotail.Config{BaseURL: "https://main.test"}, &report{})
	ctx := context.Background()
	root, err := p.Pages().EnsureAbstractRoot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	blog := p.publish(root, "blog", &report{})
	if err := p.Pages().CreateSite(ctx, &page.Site{Hostname: "blog.test", Port: 443, RootPageID: blog.ID}); err != nil {
		t.Fatal(err)
	}
	entry := p.publish(blog, "entry", &report{Summary: "one"})
	link := p.types(entry.ID, map[string]string{"summary": "two"})
	if !strings.HasPrefix(link, "/entry?") {
		t.Errorf("the link is %s", link)
	}
	p.wantPreview("https://main.test"+link, "ENTRY, two on blog.test, a draft")
	outside := p.publish(root, "outside", &report{Summary: "nowhere"})
	for id, path := range map[uint]string{blog.ID: "/?", outside.ID: "/~preview?"} {
		if link := p.types(id, nil); !strings.HasPrefix(link, path) || p.get("GET", link).Code != 200 {
			t.Errorf("the link is %s, want one at %s", link, path)
		}
	}
}

// The imprint in the footer is a field of the front page, and its editor wants to see the new one.
func TestPreviewOfAPageThatShowsItself(t *testing.T) {
	p := newPreviewed(t, gotail.Config{BaseURL: "https://main.test"}, &section{})
	template := `{{.Title}}:{{range .Children}} {{.Title}} in {{.Parent.Title}}{{end}}; {{.Home.Title}}, {{.Home.Intro}}{{range .Home.Children}}, {{.Title}}{{end}}`
	if err := os.WriteFile("templates/section.html", []byte(template), 0o644); err != nil {
		t.Fatal(err)
	}
	p.publish(p.home, "port", &section{})
	link := p.types(p.home.ID, map[string]string{"title": "Harbour", "intro": "Printed on the quay"})
	p.wantPreview(link, "Harbour: PORT in Harbour; Harbour, Printed on the quay, PORT")
	if w := p.get("GET", "/"); w.Body.String() != "Home: PORT in Home; Home, , PORT" {
		t.Errorf("during the preview visitors get %d %s", w.Code, w.Body)
	}

	root, err := p.Pages().EnsureAbstractRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	blog := &section{Intro: "Printed at sea"}
	blog.Title, blog.Slug = "Blog", "blog"
	if err := p.Pages().CreatePage(context.Background(), root, blog); err != nil {
		t.Fatal(err)
	}
	if err := p.Pages().CreateSite(context.Background(), &page.Site{Hostname: "blog.test", RootPageID: blog.ID}); err != nil {
		t.Fatal(err)
	}
	p.wantPreview(p.types(blog.ID, nil), "Blog:; Blog, Printed at sea")
}

// dispatch is a page type for a front end of the project's own.
type dispatch struct {
	page.BasePage `gorm:"embedded"`
	Summary       string                           `json:"summary"`
	Body          streamfield.Schema[longreadBody] `json:"body"`
}

func (dispatch) ContentType() string          { return "news.Dispatch" }
func (dispatch) TemplatePath() string         { return "" }
func (dispatch) AllowedParentTypes() []string { return nil }
func (dispatch) AllowedChildTypes() []string  { return nil }

type counter struct{ newest }

func (counter) Type() string         { return "counter" }
func (counter) TemplatePath() string { return "templates/blocks/counter.html" }
func (counter) GetContext(request *gotail.Request) (any, error) {
	return map[bool]string{false: "counted", true: "not counted"}[request.IsPreview()], nil
}

func TestPreviewForAFrontEnd(t *testing.T) {
	streamfield.ResetBlocks()
	defer streamfield.ResetBlocks()
	streamfield.RegisterBlock(counter{})
	longreadBlocks = []streamfield.Block{counter{}}
	p := newPreviewed(t, gotail.Config{PreviewURL: "http://localhost:3000/preview"}, &report{}, &dispatch{})
	if err := os.MkdirAll("templates/blocks", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("templates/blocks/counter.html", []byte(`{{.}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p.Mux().HandleFunc("GET /api/preview", func(w http.ResponseWriter, r *http.Request) {
		request := gotail.RequestOf(r)
		var d dispatch
		var other report
		err := request.Preview(&d)
		if errors.Is(err, page.ErrNotFound) {
			err = request.Preview(&other)
		}
		if errors.Is(err, page.ErrNotFound) {
			http.Error(w, "ended", http.StatusNotFound)
			return
		}
		fmt.Fprint(w, d.Title, other.Title, " ", d.Summary, " ", d.Body.HTML(), " ", d.IsPreview() || other.IsPreview(), " ", request.IsPreview(), " ", err)
	})
	news := p.publish(p.home, "news", &dispatch{Summary: "one"})
	link := p.types(news.ID, map[string]string{"title": "News", "summary": "two", "body": `{"items":[{"type":"counter","value":{}}]}`})
	if !strings.HasPrefix(link, "http://localhost:3000/preview?content_type=news.Dispatch&token=") {
		t.Errorf("the link is %s", link)
	}
	api := func(link, want string) {
		t.Helper()
		if w := p.get("GET", "/api/preview"+link[strings.Index(link, "?"):]); strings.TrimSpace(w.Body.String()) != want {
			t.Errorf("the API gives %d %q, want %q", w.Code, w.Body, want)
		}
	}
	api(link, "News two not counted true true <nil>")
	var typed dispatch
	err := p.DB().Scopes(page.Preview(link[strings.Index(link, "token=")+6:])).First(&typed).Error
	if err != nil || typed.Title != "News" || typed.Summary != "two" || typed.Body.HTML() != "not counted" || !typed.IsPreview() {
		t.Errorf("GORM finds %+v with %q, %v", typed, typed.Body.HTML(), err)
	}
	if csp := p.get("GET", "/admin/").Header().Get("Content-Security-Policy"); !strings.HasSuffix(csp, "; frame-src 'self' http://localhost:3000") {
		t.Errorf("the admin may not show the front end: %s", csp)
	}

	storm := p.publish(p.home, "storm", &report{Summary: "It was windy"})
	drawn := p.types(storm.ID, nil)
	if !strings.HasPrefix(drawn, "/storm?") {
		t.Errorf("a page with a template is previewed at %s", drawn)
	}
	p.wantPreview(drawn, "STORM, It was windy on localhost, a draft")
	api(drawn, "STORM   true true <nil>")

	api("?content_type=news.Report&token="+link[strings.Index(link, "token=")+6:], "ended")
	api("?", "ended")
	if err := p.Pages().Publish(context.Background(), &dispatch{BasePage: *news}); err != nil {
		t.Fatal(err)
	}
	api(link, "ended")
}

// "Open the page" in the admin leads to where visitors see it.
func TestThePagesOfAFrontEndAreOpenedThere(t *testing.T) {
	longreadBlocks = nil
	for previews, want := range map[string]string{"http://localhost:3000/preview": "http://localhost:3000/news", "/preview": "/news", "": "/news"} {
		p := newPreviewed(t, gotail.Config{PreviewURL: previews}, &report{}, &dispatch{})
		news, storm := p.publish(p.home, "news", &dispatch{}), p.publish(p.home, "storm", &report{})
		for id, want := range map[uint]string{news.ID: want, storm.ID: "/storm"} {
			var answer struct{ Page struct{ URL, Link string } }
			if err := json.Unmarshal(p.ask("GET", fmt.Sprint("/admin/api/pages/", id), nil).Body.Bytes(), &answer); err != nil {
				t.Fatal(err)
			}
			if path := want[strings.LastIndex(want, "/"):]; answer.Page.Link != want || answer.Page.URL != path {
				t.Errorf("with previews at %q a page has the address %q and is opened at %q, want %q", previews, answer.Page.URL, answer.Page.Link, want)
			}
		}
	}
}

type notADispatch struct{ dispatch }

func TestPreviewNeedsTheRegisteredType(t *testing.T) {
	longreadBlocks = nil
	p := newPreviewed(t, gotail.Config{PreviewURL: "/preview"}, &dispatch{})
	news := p.publish(p.home, "news", &dispatch{})
	r := httptest.NewRequest("GET", p.types(news.ID, nil), nil)
	if err := gotail.RequestOf(r).Preview(&notADispatch{}); err == nil || !strings.Contains(err.Error(), "needs a *tests.dispatch") {
		t.Errorf("another type with the same name gives %v", err)
	}
}

// A path is one of the site that the page is on, so every site can have a front end of its own.
func TestPreviewURLIsAPathOfTheSite(t *testing.T) {
	longreadBlocks = nil
	policy := func(p *previewed) string {
		_, frames, _ := strings.Cut(p.get("GET", "/admin/").Header().Get("Content-Security-Policy"), "; frame-src ")
		return frames
	}
	alone := newPreviewed(t, gotail.Config{PreviewURL: "/preview"}, &dispatch{})
	if link := alone.types(alone.publish(alone.home, "news", &dispatch{}).ID, nil); !strings.HasPrefix(link, "/preview?content_type=") || policy(alone) != "" {
		t.Errorf("without a base URL the link is %s, and the admin shows frames from %q", link, policy(alone))
	}

	root, err := alone.Pages().EnsureAbstractRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second := alone.publish(root, "second", &dispatch{})
	if err := alone.Pages().CreateSite(context.Background(), &page.Site{Hostname: "blog.test", Port: 443, RootPageID: second.ID}); err != nil {
		t.Fatal(err)
	}
	if link := alone.types(second.ID, nil); !strings.HasPrefix(link, "/preview?content_type=") || policy(alone) != "" {
		t.Errorf("nor with a second site: %s, %q", link, policy(alone))
	}

	p := newPreviewed(t, gotail.Config{BaseURL: "https://main.test/", PreviewURL: "/preview?lang=en"}, &dispatch{})
	news := p.publish(p.home, "news", &dispatch{})
	if link := p.types(news.ID, nil); !strings.HasPrefix(link, "https://main.test/preview?content_type=news.Dispatch&lang=en&token=") {
		t.Errorf("the link is %s", link)
	}
	if got := policy(p); got != "'self' https://main.test" {
		t.Errorf("the admin shows frames from %s", got)
	}
	ctx := context.Background()
	if root, err = p.Pages().EnsureAbstractRoot(ctx); err != nil {
		t.Fatal(err)
	}
	blog := p.publish(root, "blog", &dispatch{})
	if err := p.Pages().CreateSite(ctx, &page.Site{Hostname: "blog.test", Port: 443, RootPageID: blog.ID}); err != nil {
		t.Fatal(err)
	}
	entry, outside := p.publish(blog, "entry", &dispatch{}), p.publish(root, "outside", &dispatch{})
	for id, want := range map[uint]string{news.ID: "https://main.test/preview?", entry.ID: "https://blog.test/preview?", outside.ID: "https://main.test/preview?"} {
		if link := p.types(id, nil); !strings.HasPrefix(link, want) {
			t.Errorf("the link is %s, want one at %s", link, want)
		}
	}
	if got := policy(p); got != "'self' https://main.test https://blog.test" {
		t.Errorf("with a second site the admin shows frames from %s", got)
	}
}

// A route of the same program can show the previews, with whatever makes its pages. It is there
// on every host, also on the one where the admin is open.
func TestPreviewOnARouteOfTheProject(t *testing.T) {
	longreadBlocks = nil
	for address, path := range map[string]string{"/preview": "", "https://main.test/preview": "https://main.test"} {
		p := newPreviewed(t, gotail.Config{BaseURL: "https://main.test", PreviewURL: address}, &dispatch{})
		p.Mux().HandleFunc("GET /preview", func(w http.ResponseWriter, r *http.Request) {
			var d dispatch
			if err := gotail.RequestOf(r).Preview(&d); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, d.Title)
		})
		news := p.publish(p.home, "news", &dispatch{})
		link := p.types(news.ID, map[string]string{"title": "Typed"})
		if !strings.HasPrefix(link, path+"/preview?") {
			t.Errorf("the link is %s", link)
		}
		p.wantPreview(link, "Typed")
	}
}

func TestBaseURLHasToBeAnAddress(t *testing.T) {
	for _, wrong := range []string{"example.com", "localhost:8080", "127.0.0.1:8080", "/", "//example.com", "https://"} {
		app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, BaseURL: wrong})
		if err == nil {
			app.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "BaseURL") {
			t.Errorf("%q gives %v", wrong, err)
		}
	}
}

func TestThePathOfABaseURLIsLeftOut(t *testing.T) {
	for baseURL, noted := range map[string]bool{"https://main.test/": false, "https://main.test/blog/": true, "https://main.test?from=here": true} {
		var logged bytes.Buffer
		restore := captureDefaultLog(&logged)
		p := newProject(t, gotail.Config{BaseURL: baseURL}, map[string]string{"section.html": `{{.AbsoluteURL}}`}, &section{})
		p.publish(p.home, "news", &section{})
		if _, body := p.visit("/news"); body != "https://main.test/news" {
			t.Errorf("with %s the address of a page is %s", baseURL, body)
		}
		if said := logged.String(); strings.Contains(said, "BaseURL") != noted {
			t.Errorf("with %s the log says %q", baseURL, said)
		}
		restore()
	}
}

func TestPreviewURLHasToBeAnAddress(t *testing.T) {
	for _, wrong := range []string{"localhost:3000/preview", "preview", "//front.test/preview", "ftp://front.test", "http://", "javascript:alert(1)", "http://[::1"} {
		app, err := gotail.New(gotail.Config{DB: testutil.NewMemoryDB(t), SecretKey: testutil.SecretKey, PreviewURL: wrong})
		if err == nil {
			app.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "PreviewURL") {
			t.Errorf("%q gives %v", wrong, err)
		}
	}
}

// answering is a page type whose own handler answers, in all the ways that a handler can.
type answering struct {
	page.BasePage `gorm:"embedded"`
}

func (answering) ContentType() string          { return "news.Answering" }
func (answering) TemplatePath() string         { return "" }
func (answering) AllowedParentTypes() []string { return nil }
func (answering) AllowedChildTypes() []string  { return nil }

func (a answering) GetContext(*gotail.Request) (any, error) {
	return map[string]http.HandlerFunc{
		"nothing": func(w http.ResponseWriter, r *http.Request) {},
		"flushes": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "public, max-age=600")
			_ = http.NewResponseController(w).Flush()
			fmt.Fprint(w, "in parts")
		},
		"flusher": func(w http.ResponseWriter, r *http.Request) { w.(http.Flusher).Flush() },
		"early": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusGone)
		},
		"leads": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Set("Location", "https://else.test/")
			w.Header().Set("Content-Length", "3")
			w.WriteHeader(http.StatusFound)
			w.(http.Flusher).Flush()
			fmt.Fprint(w, "off")
		},
	}[a.Slug], nil
}

func TestPreviewOfAPageThatAnswersItself(t *testing.T) {
	p := newPreviewed(t, gotail.Config{}, &answering{})
	server := httptest.NewServer(p.Handler())
	defer server.Close()
	for slug, want := range map[string]struct {
		status int
		body   string
	}{"nothing": {200, ""}, "flushes": {200, "in parts"}, "flusher": {200, ""}, "early": {410, ""}, "leads": {200, "https://else.test/"}} {
		link := p.types(p.publish(p.home, slug, &answering{}).ID, nil)
		res, err := http.Get(server.URL + link)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != want.status || !strings.Contains(string(body), want.body) || res.Header.Get("Location") != "" {
			t.Errorf("%s gives %d %q %v, %v", slug, res.StatusCode, body, res.Header, err)
		}
		p.wantPreviewHeaders(&httptest.ResponseRecorder{HeaderMap: res.Header})
	}
}

type layouts struct {
	page.BasePage `gorm:"embedded"`
	Layout        string `json:"layout"`
}

func (layouts) ContentType() string          { return "news.Layouts" }
func (layouts) AllowedParentTypes() []string { return nil }
func (layouts) AllowedChildTypes() []string  { return nil }
func (l layouts) TemplatePath() string {
	if l.Layout == "" {
		return ""
	}
	return "templates/" + l.Layout + ".html"
}

func TestPreviewOfAPageThatChoosesItsTemplate(t *testing.T) {
	p := newPreviewed(t, gotail.Config{}, &report{}, &layouts{})
	for _, layout := range []string{"wide", "slim"} {
		if err := os.WriteFile("templates/"+layout+".html", []byte(layout+" {{.Title}}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	id := p.publish(p.home, "x", &layouts{Layout: "wide"}).ID
	link := p.types(id, map[string]string{"title": "Typed", "layout": "slim"})
	p.wantPreview(link, "slim Typed")

	// Somebody saves it without a template. The link ends all the same when the edits are thrown away.
	if w := p.ask("PUT", fmt.Sprintf("/admin/api/pages/%d", id), map[string]string{"title": "X", "slug": "x", "layout": ""}); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	if w := p.ask("PUT", fmt.Sprintf("/admin/api/pages/%d/preview?version=before", id), map[string]string{}); w.Code != http.StatusPreconditionFailed {
		t.Errorf("throwing the edits away: %d %s", w.Code, w.Body)
	}
	if w := p.get("GET", link); w.Code != http.StatusNotFound {
		t.Errorf("the link still shows %d %s", w.Code, w.Body)
	}
}

// The two parameters make an answer a preview, wherever a route of the project gives it.
func TestOnlyPreviewsHaveTheirHeaders(t *testing.T) {
	longreadBlocks = nil
	p := newPreviewed(t, gotail.Config{PreviewURL: "/"}, &dispatch{})
	p.Mux().HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {})
	p.Mux().HandleFunc("GET /api/preview", func(w http.ResponseWriter, r *http.Request) {})
	link := p.types(p.publish(p.home, "news", &dispatch{}).ID, nil)
	p.wantPreviewHeaders(p.get("GET", link))
	p.wantPreviewHeaders(p.get("GET", "/api/preview"+link[strings.Index(link, "?"):]))
	for _, path := range []string{"/", "/api/preview", "/?content_type=news.Dispatch", "/?token=1"} {
		if h := p.get("GET", path).Header(); h.Get("X-Robots-Tag") != "" || h.Get("Cache-Control") != "" || h.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s has the headers of a preview: %v", path, h)
		}
	}
}
