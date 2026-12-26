// Package spa serves the admin's React app: its files, the scripts and style sheets that a
// project adds, and index.html for every other address, where the app finds its own way.
package spa

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"sync"

	"gotail.org/frontend"
)

// App is the React app as one GoTail app serves it.
type App struct {
	// Images and Frames are URLs whose origins may show images, and pages in a frame. They are
	// set before the first visit.
	Images []string
	Frames func() []string

	brand   Brand
	dev     bool // serve under the registered names, revalidated
	mu      sync.Mutex
	added   map[string]asset // path under /admin/, e.g. "ext/dashboard.js"
	scripts []string         // paths of what is added, and URLs, in load order
	styles  []string
	index   *asset // made when somebody asks for it
}

// Brand is what the sign-in screen shows before there is a session.
type Brand struct{ Site, Name, Logo string }

func New(brand Brand, dev bool) *App {
	a := &App{Frames: func() []string { return nil }, brand: brand, dev: dev, added: map[string]asset{}}
	a.AddScript("gotail-bootstrap.js", []byte(bootstrap))
	return a
}

// Favicon is the admin's icon, for sites without a favicon.ico of their own.
func Favicon() []byte {
	icon, _ := frontend.Dist.ReadFile("dist/favicon.ico")
	return icon
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", a.policy())
	rel := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/admin"), "/")
	if added, ok := a.lookup(rel); ok {
		added.send(w, r, !a.dev && r.URL.Query().Get("v") == added.sum)
		return
	}
	if rel != "" && rel != "index.html" {
		path, versioned := assetPath(rel, build())
		if file, ok := built(path); ok {
			file.send(w, r, versioned)
			return
		}
	}
	if strings.HasPrefix(rel, "ext/") || strings.HasPrefix(rel, "assets/") {
		// Not index.html: the browser asked for a script or a style sheet.
		http.NotFound(w, r)
		return
	}
	page, err := a.page()
	if err != nil {
		http.Error(w, notBuilt, http.StatusServiceUnavailable)
		return
	}
	page.send(w, r, false)
}

const notBuilt = `The admin is missing in this program. It is made of the source of GoTail, and not of a release.

Take a release:         go get gotail.org@latest
Or build the admin:     cd frontend && npm ci && npm run build
`

func (a *App) lookup(path string) (asset, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	added, ok := a.added[path]
	return added, ok
}

// build is an id of the built files. It goes into the path of the assets and not into a query
// string, so the chunks that an entry imports by relative path carry it too, and can be cached
// forever.
var build = sync.OnceValue(func() string {
	sum := sha256.New()
	_ = fs.WalkDir(frontend.Dist, "dist", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			body, _ := frontend.Dist.ReadFile(path)
			fmt.Fprintf(sum, "%s\n%s", path, body)
		}
		return nil
	})
	return hex.EncodeToString(sum.Sum(nil)[:6])
})

// assetPath maps a request path to a file, and reports whether it names this build.
func assetPath(rel, id string) (string, bool) {
	rest, isAsset := strings.CutPrefix(rel, "assets/")
	if !isAsset {
		return rel, false
	}
	if after, ok := strings.CutPrefix(rest, id+"/"); ok {
		return "assets/" + after, true
	}
	return "assets/" + rest, false
}

// page is index.html with the brand, the scripts and the style sheets of this app.
func (a *App) page() (asset, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.index == nil {
		html, err := frontend.Dist.ReadFile("dist/index.html")
		if err != nil {
			return asset{}, err
		}
		if !a.dev {
			html = bytes.ReplaceAll(html, []byte(`"/admin/assets/`), []byte(`"/admin/assets/`+build()+`/`))
		}
		made := newAsset(a.inject(a.brand.write(html)), "text/html; charset=utf-8")
		a.index = &made
	}
	return *a.index, nil
}

// write fills in the empty tags of frontend/index.html.
func (b Brand) write(html []byte) []byte {
	fill := []string{`name="gotail-site" content=""`, `name="gotail-site" content="` + template.HTMLEscapeString(b.Site) + `"`}
	if b.Name != "" {
		name := template.HTMLEscapeString(b.Name)
		fill = append(fill, `name="gotail-brand" content=""`, `name="gotail-brand" content="`+name+`"`, "<title>GoTail admin</title>", "<title>"+name+"</title>")
	}
	if b.Logo != "" {
		logo := template.HTMLEscapeString(b.Logo)
		fill = append(fill, `data-logo=""`, `data-logo="`+logo+`"`, `<link rel="icon" href="/admin/favicon.ico" />`, `<link rel="preload" as="image" href="`+logo+`" /><link rel="icon" href="`+logo+`" />`)
	}
	return []byte(strings.NewReplacer(fill...).Replace(string(html)))
}
