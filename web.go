package gotail

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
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

// assetETags caches the ETag of each embedded file.
var assetETags sync.Map // path -> `"…"`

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

// siteMeta is the empty tag in frontend/index.html that the site's name goes into.
const siteMeta = `name="gotail-site" content=""`

// theShell returns the build id, one app's index.html and its ETag. The site's name is in
// it because the sign-in screen needs it before there is a session.
func theShell(siteName string, extras *adminExtras) (string, []byte, string) {
	bundleOnce.Do(buildBundle)
	key := siteName
	base := shellBase
	if extras != nil {
		key = extras.key(siteName)
		if extras.dev {
			base = shellDev
		}
	}
	if v, ok := shells.Load(key); ok {
		s := v.(shell)
		return buildID, s.html, s.etag
	}
	html := bytes.Replace(base, []byte(siteMeta),
		[]byte(`name="gotail-site" content="`+template.HTMLEscapeString(siteName)+`"`), 1)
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
func serveSPA(w http.ResponseWriter, r *http.Request, siteName string, extras *adminExtras) {
	setAdminCSP(w, extras)
	rel := ""
	switch p := r.URL.Path; {
	case p == "/admin" || p == "/admin/":
		rel = "index.html"
	case strings.HasPrefix(p, "/admin/"):
		rel = strings.TrimPrefix(p, "/admin/")
	}
	id, html, etag := theShell(siteName, extras)

	if strings.HasPrefix(rel, "ext/") && extras != nil && extras.serve(w, r, rel) {
		return
	}

	if rel != "" && rel != "index.html" && !strings.Contains(rel, "..") {
		path, versioned := assetPath(rel, id)
		if f, err := webFS.Open("frontend/dist/" + path); err == nil {
			defer f.Close()
			mime := assetMime(path)
			if mime == "" {
				// Unknown extension: let the content decide.
				b, err := io.ReadAll(f)
				if err != nil {
					http.Error(w, "reading asset", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", http.DetectContentType(b))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(b)
				return
			}
			if versioned {
				// The URL names this build, so its content never changes.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				// Without the build id the content can change, so it is revalidated.
				if setETag(w, "frontend/dist/"+path, r) {
					return
				}
				w.Header().Set("Cache-Control", "no-cache")
			}
			w.Header().Set("Content-Type", mime)
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, f)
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

// setETag sets the ETag of an embedded file and reports whether it answered with a 304.
func setETag(w http.ResponseWriter, path string, r *http.Request) bool {
	etag := assetETag(path)
	if etag == "" {
		return false
	}
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

// assetETag returns the ETag of an embedded file, or "" when it cannot be read.
func assetETag(path string) string {
	if v, ok := assetETags.Load(path); ok {
		return v.(string)
	}
	b, err := fs.ReadFile(webFS, path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	assetETags.Store(path, etag)
	return etag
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
