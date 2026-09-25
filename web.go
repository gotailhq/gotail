package gotail

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
)

// webFS embeds the compiled React admin SPA. The bundle is produced by
// `npm run build` in frontend/ (Vite output in frontend/dist) and committed
// so that a plain `go build` yields the complete single-binary deployment:
// Go server, JSON API, and admin UI in one executable.
//
//go:embed all:frontend/dist
var webFS embed.FS

// assetETags remembers the ETag of every embedded asset. The bytes cannot
// change while the process runs, so each file is hashed once and the answer is
// reused; a revalidation is then a header comparison rather than a body.
var assetETags sync.Map // path -> `"…"`

// theBundle is the embedded admin build: the digest that versions its URLs, and
// index.html with that digest in its asset paths. Both are computed once.
var (
	bundleOnce sync.Once
	buildID    string
	shellHTML  []byte
)

// buildBundle derives the build id and the shell that carries it. The id is a
// digest of the embedded files, so it changes when the bundle does and only
// then, and it is what makes an asset URL mean one set of bytes forever.
//
// It goes in the URL *path* rather than a query string, and that is the whole
// trick: a chunk is imported relative to the module that imports it, so a
// versioned entry (…/assets/<id>/index.js) pulls …/assets/<id>/pages-list.js
// with it. Every asset of a build is therefore cacheable forever, while the
// file names on disk stay what they are (see vite.config.ts).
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
	shellHTML = []byte(strings.ReplaceAll(string(html), `"/admin/assets/`, `"/admin/assets/`+buildID+`/`))
}

// theShell returns index.html with this build's asset URLs in it, and the build
// id those URLs carry.
func theShell() (string, []byte) {
	bundleOnce.Do(buildBundle)
	return buildID, shellHTML
}

// serveSPA serves the embedded SPA for /admin/* paths. A request matching an
// asset (JS, CSS, fonts, images) is served directly; anything else falls back
// to index.html so the client-side router can handle it.
func serveSPA(w http.ResponseWriter, r *http.Request) {
	rel := ""
	switch p := r.URL.Path; {
	case p == "/admin" || p == "/admin/":
		rel = "index.html"
	case strings.HasPrefix(p, "/admin/"):
		rel = strings.TrimPrefix(p, "/admin/")
	}
	id, shell := theShell()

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
				// The URL names a build, so these bytes are what that URL means
				// from now on: no revalidation, no expiry.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				// A URL without the build id — an image referenced by an
				// absolute path, or a tab left open across a deploy — may still
				// be asked for and is answered from the current bundle, but it
				// promises nothing, so it is revalidated.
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

	if len(shell) == 0 {
		http.Error(w, "admin SPA not built: run `npm run build` in frontend/", http.StatusInternalServerError)
		return
	}
	// The shell is the one file that must never be stale: it is what points at
	// the current build.
	if setETag(w, "frontend/dist/index.html", r) {
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(shell)
}

// assetPath maps a requested path onto the embedded file. /admin/assets/<id>/x
// is this build's x and is served immutable; anything else (an unversioned
// path, or a build id that is no longer the current one) is the same file
// without that promise — the names are stable, so the answer exists.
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

// setETag sets the ETag of an embedded file and reports whether it answered the
// request with a 304; when it returns false the response is untouched and the
// caller fills it in.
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

// assetETag returns the ETag of an embedded file, hashing it the first time it
// is asked for. An unreadable path has no ETag, and the caller serves the file
// without one.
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

// etagMatches reports whether an If-None-Match header covers the ETag. The
// client is our own bundle, so the header is the value we sent back; a list or
// a wildcard is still honoured, because a proxy may rewrite it.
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

// assetMime is the content type for an embedded asset by extension; empty for
// an unknown extension, which is served by sniffing the bytes instead.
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
