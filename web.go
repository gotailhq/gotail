package gotail

import (
	"embed"
	"io"
	"net/http"
	"path/filepath"
	"strings"
)

// webFS embeds the compiled React admin SPA. The bundle is produced by
// `npm run build` in frontend/ (Vite output in frontend/dist) and committed
// so that a plain `go build` yields the complete single-binary deployment:
// Go server, JSON API, and admin UI in one executable.
//
//go:embed all:frontend/dist
var webFS embed.FS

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

	if rel != "" && !strings.Contains(rel, "..") {
		f, err := webFS.Open("frontend/dist/" + rel)
		if err == nil {
			defer f.Close()
			mime := assetMime(rel)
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
			// Vite emits content-hashed asset names, so they can be cached
			// aggressively; index.html is never cached (it references them).
			if rel != "index.html" {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			w.Header().Set("Content-Type", mime)
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, f)
			return
		}
	}

	b, err := webFS.ReadFile("frontend/dist/index.html")
	if err != nil {
		http.Error(w, "admin SPA not built: run `npm run build` in frontend/", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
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
