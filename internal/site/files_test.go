package site

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func newEmbeddedSite(t *testing.T, files map[string]string) (*Handler, *http.ServeMux) {
	t.Helper()
	t.Chdir(t.TempDir())
	return startEmbeddedSite(files)
}

// startEmbeddedSite starts it in the folder that is there.
func startEmbeddedSite(files map[string]string) (*Handler, *http.ServeMux) {
	embedded := fstest.MapFS{}
	for name, body := range files {
		embedded[name] = &fstest.MapFile{Data: []byte(body)}
	}
	h := New(Options{StaticDir: "static", Embed: embedded, Favicon: []byte("built in")})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if !h.serveStaticFile(w, r, r.PathValue("path")) {
			w.WriteHeader(http.StatusNotFound)
		}
	})
	mux.HandleFunc("GET /favicon.ico", h.serveFavicon)
	return h, mux
}

func onDisk(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedTemplates(t *testing.T) {
	files := map[string]string{
		"templates/page.html":          `{{define "content"}}{{template "partials/card.html" .}}{{end}}{{template "base.html" .}}`,
		"templates/base.html":          `({{block "content" .}}{{end}})`,
		"templates/partials/card.html": `card`,
		"templates/404.html":           `gone`,
	}
	t.Chdir(t.TempDir())
	onDisk(t, "templates/notes.txt", "The folder is there, as it is while somebody works on the site.")
	h, _ := startEmbeddedSite(files)
	rendered := func() (string, string) {
		t.Helper()
		set, err := h.pageTemplate("templates/page.html")
		if err != nil {
			t.Fatal(err)
		}
		body, err := set.render(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(body), set.stamp
	}
	body, stamp := rendered()
	if body != "(card)" {
		t.Errorf("rendered %q", body)
	}
	if h.modTime("templates/404.html").IsZero() || !h.modTime("templates/500.html").IsZero() {
		t.Error("the embedded 404.html is not the error page")
	}
	onDisk(t, "templates/partials/card.html", "edited")
	edited, editedStamp := rendered()
	if edited != "(edited)" || editedStamp == stamp {
		t.Errorf("after an edit on the disk: %q, same stamp %v", edited, editedStamp == stamp)
	}
	if err := os.RemoveAll("templates"); err != nil {
		t.Fatal(err)
	}
	if again, sameStamp := rendered(); again != "(card)" || sameStamp != stamp {
		t.Errorf("without the disk again: %q, same stamp %v", again, sameStamp == stamp)
	}
	files["templates/base.html"] = `[{{block "content" .}}{{end}}]`
	h, _ = newEmbeddedSite(t, files)
	if _, next := rendered(); next == stamp {
		t.Error("the next version of the program would reuse the pages of this one")
	}
}

// On a server there is only the program. Nobody edits a file there, so nobody has to look for one with every block of every page.
func TestTheDiskIsNotAskedForAFolderThatOnlyTheProgramHas(t *testing.T) {
	h, mux := newEmbeddedSite(t, map[string]string{"templates/page.html": "packed", "static/style.css": "packed", "static/new.css": "packed"})
	onDisk(t, "templates/page.html", "later")
	onDisk(t, "static/style.css", "later")
	set, err := h.pageTemplate("templates/page.html")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := set.render(t.Context(), nil); err != nil || string(body) != "packed" {
		t.Errorf("the page is %q, %v", body, err)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/style.css", nil))
	if w.Body.String() != "packed" {
		t.Errorf("the style is %q", w.Body)
	}
}

func TestEmbeddedStaticFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	onDisk(t, "static/notes.txt", "The folder is there, as it is while somebody works on the site.")
	_, mux := startEmbeddedSite(map[string]string{
		"static/css/style.css": "body{}", "static/favicon.ico": "own", "templates/page.html": "secret", "main.go": "secret"})
	get := func(path string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		for i := 0; i < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	w := get("/static/css/style.css")
	if w.Code != http.StatusOK || w.Body.String() != "body{}" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
		t.Errorf("style.css: %d %q %q", w.Code, w.Body, w.Header().Get("Content-Type"))
	}
	if kept := w.Header().Get("Cache-Control"); kept != "no-cache" {
		t.Errorf("a browser may keep a style that has changed: Cache-Control %q", kept)
	}
	tag := w.Header().Get("ETag")
	if again := get("/static/css/style.css", "If-None-Match", tag); tag == "" || again.Code != http.StatusNotModified {
		t.Errorf("asked again with the tag %q: %d", tag, again.Code)
	}
	if got := get("/favicon.ico").Body.String(); got != "own" {
		t.Errorf("favicon.ico = %q", got)
	}
	for _, path := range []string{"/static/css", "/static/none.css", "/static/%2e%2e/main.go", "/static/..%2ftemplates%2fpage.html", "/static/..%5cmain.go", "/static/"} {
		if w := get(path); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s: %d %q", path, w.Code, w.Body)
		}
	}
	onDisk(t, "static/css/style.css", "edited")
	if w := get("/static/css/style.css", "If-None-Match", tag); w.Body.String() != "edited" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("after an edit on the disk: %d %q %v", w.Code, w.Body, w.Header())
	}

	seen := get("/static/css/style.css").Header()
	onDisk(t, "static/css/style.css", "an older release")
	before := time.Now().Add(-time.Hour)
	if err := os.Chtimes("static/css/style.css", before, before); err != nil {
		t.Fatal(err)
	}
	if w := get("/static/css/style.css", "If-None-Match", seen.Get("ETag"), "If-Modified-Since", seen.Get("Last-Modified")); w.Body.String() != "an older release" {
		t.Errorf("after going back to an older release: %d %q", w.Code, w.Body)
	}
}

func TestEmbeddedFilesWithATime(t *testing.T) {
	h, mux := newEmbeddedSite(t, nil)
	changed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	h.Embed = fstest.MapFS{"static/a.txt": {Data: []byte("a"), ModTime: changed}}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/a.txt", nil))
	if w.Header().Get("ETag") == "" || w.Header().Get("Last-Modified") != changed.Format(http.TimeFormat) {
		t.Errorf("headers %v", w.Header())
	}
}
