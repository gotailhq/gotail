package gotail

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// webFS holds the built admin SPA. frontend/dist is committed, so a plain `go build`
// includes it.
//
//go:embed all:frontend/dist
var webFS embed.FS

// adminFavicon is the admin's icon, for sites without a favicon.ico of their own.
func adminFavicon() []byte {
	icon, err := fs.ReadFile(webFS, "frontend/dist/favicon.ico")
	if err != nil {
		return nil
	}
	return icon
}

var embeddedAssets sync.Map // path in frontend/dist -> asset

// shellDev is index.html as built; shellBase has buildID in its asset paths.
var (
	bundleOnce sync.Once
	buildID    string
	shellDev   []byte
	shellBase  []byte
	shells     sync.Map // adminExtras.key -> shell
)

// shell is index.html as one app serves it.
type shell struct {
	html []byte
	etag string
}

// buildBundle derives the build id from the embedded files and puts it in the shell's
// asset paths. It goes in the path and not in a query string, so the chunks an entry
// imports by relative path carry it too and can be cached forever.
func buildBundle() {
	sum := sha256.New()
	_ = fs.WalkDir(webFS, "frontend/dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, err := fs.ReadFile(webFS, path)
		if err != nil {
			return nil
		}
		fmt.Fprintf(sum, "%s\n", path)
		sum.Write(b)
		return nil
	})
	buildID = hex.EncodeToString(sum.Sum(nil)[:6])

	html, err := fs.ReadFile(webFS, "frontend/dist/index.html")
	if err != nil {
		return
	}
	shellDev = html
	shellBase = []byte(strings.ReplaceAll(string(html), `"/admin/assets/`, `"/admin/assets/`+buildID+`/`))
}

// brand is what the sign-in screen shows before there is a session.
type brand struct{ site, name, logo string }

// write fills in the empty tags of frontend/index.html.
func (b brand) write(html []byte) []byte {
	fill := []string{`name="gotail-site" content=""`, `name="gotail-site" content="` + template.HTMLEscapeString(b.site) + `"`}
	if b.name != "" {
		name := template.HTMLEscapeString(b.name)
		fill = append(fill, `name="gotail-brand" content=""`, `name="gotail-brand" content="`+name+`"`, "<title>GoTail admin</title>", "<title>"+name+"</title>")
	}
	if b.logo != "" {
		logo := template.HTMLEscapeString(b.logo)
		fill = append(fill, `data-logo=""`, `data-logo="`+logo+`"`, `<link rel="icon" href="/admin/favicon.ico" />`, `<link rel="preload" as="image" href="`+logo+`" /><link rel="icon" href="`+logo+`" />`)
	}
	return []byte(strings.NewReplacer(fill...).Replace(string(html)))
}

// theShell returns the build id, one app's index.html and its ETag.
func theShell(shown brand, extras *adminExtras) (string, []byte, string) {
	bundleOnce.Do(buildBundle)
	key := fmt.Sprintf("%q", shown)
	base := shellBase
	if extras != nil {
		key += extras.key()
		if extras.dev {
			base = shellDev
		}
	}
	if v, ok := shells.Load(key); ok {
		s := v.(shell)
		return buildID, s.html, s.etag
	}
	html := shown.write(base)
	if extras != nil {
		html = extras.inject(html)
	}
	sum := sha256.Sum256(html)
	s := shell{html: html, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
	shells.Store(key, s)
	return buildID, s.html, s.etag
}

func setAdminCSP(w http.ResponseWriter, extras *adminExtras) {
	if extras == nil {
		w.Header().Set("Content-Security-Policy", DefaultAdminCSP)
		return
	}
	w.Header().Set("Content-Security-Policy", extras.csp())
}

// serveSPA serves the admin's assets, and index.html for every other /admin path so that
// the client-side router can handle it.
func serveSPA(w http.ResponseWriter, r *http.Request, shown brand, extras *adminExtras) {
	setAdminCSP(w, extras)
	rel := ""
	switch p := r.URL.Path; {
	case p == "/admin" || p == "/admin/":
		rel = "index.html"
	case strings.HasPrefix(p, "/admin/"):
		rel = strings.TrimPrefix(p, "/admin/")
	}
	id, html, etag := theShell(shown, extras)

	if strings.HasPrefix(rel, "ext/") && extras != nil && extras.serve(w, r, rel) {
		return
	}

	if rel != "" && rel != "index.html" && !strings.Contains(rel, "..") {
		path, versioned := assetPath(rel, id)
		if file, ok := embeddedAsset(path); ok {
			file.send(w, r, versioned)
			return
		}
	}

	if strings.HasPrefix(rel, "ext/") || strings.HasPrefix(rel, "assets/") {
		// Not the shell: the browser asked for a script or a style sheet.
		http.NotFound(w, r)
		return
	}
	if len(html) == 0 {
		http.Error(w, "admin SPA not built: run `npm run build` in frontend/", http.StatusInternalServerError)
		return
	}
	// The shell points at the current build, so it is always revalidated.
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html)
}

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

// asset is a file of the admin, as browsers get it.
type asset struct {
	mime    string
	sum     string // hash of body
	body    []byte
	gzipped []byte // nil when that saves little
}

func newAsset(body []byte, mime string) asset {
	sum := sha256.Sum256(body)
	a := asset{mime: mime, sum: hex.EncodeToString(sum[:8]), body: body}
	var small bytes.Buffer
	gz := gzip.NewWriter(&small)
	_, _ = gz.Write(body)
	_ = gz.Close()
	if small.Len() < len(body)*9/10 {
		a.gzipped = small.Bytes()
	}
	return a
}

// embeddedAsset returns a file of frontend/dist.
func embeddedAsset(path string) (asset, bool) {
	if v, ok := embeddedAssets.Load(path); ok {
		return v.(asset), true
	}
	body, err := fs.ReadFile(webFS, "frontend/dist/"+path)
	if err != nil {
		return asset{}, false
	}
	mime := assetMime(path)
	if mime == "" {
		mime = http.DetectContentType(body)
	}
	a := newAsset(body, mime)
	embeddedAssets.Store(path, a)
	return a, true
}

// send answers with the file. versioned says that the URL names these very bytes.
func (a asset) send(w http.ResponseWriter, r *http.Request, versioned bool) {
	h := w.Header()
	etag := `W/"` + a.sum + `"` // weak, because it stands for both encodings
	h.Set("ETag", etag)
	h.Set("Vary", "Accept-Encoding")
	if versioned {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := a.body
	if a.gzipped != nil && acceptsGzip(r) {
		h.Set("Content-Encoding", "gzip")
		body = a.gzipped
	}
	h.Set("Content-Type", a.mime)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func acceptsGzip(r *http.Request) bool {
	for _, coding := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, weight, _ := strings.Cut(strings.ReplaceAll(coding, " ", ""), ";")
		if strings.EqualFold(name, "gzip") {
			q, err := strconv.ParseFloat(strings.TrimPrefix(weight, "q="), 64)
			return err != nil || q > 0
		}
	}
	return false
}

// etagMatches reports whether an If-None-Match header covers the ETag.
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == etag || candidate == "*" || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

// assetMime returns the content type for a file's extension, or "" for an unknown one.
func assetMime(rel string) string {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".json":
		return "application/json"
	default:
		return ""
	}
}
