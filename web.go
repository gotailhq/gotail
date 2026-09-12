package gotails

import (
	"embed"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// webFS embeds the compiled React admin SPA. The bundle is produced by
// `npm run build` in frontend/ (Vite output in frontend/dist) and committed
// so that a plain `go build` yields the complete single-binary deployment:
// Go server, JSON API, and admin UI in one executable.
//
//go:embed all:frontend/dist
var webFS embed.FS

// serveSPA serves the embedded SPA for /admin/* paths. A request matching an
// asset (JS, CSS, fonts, images) is served directly; anything else falls
// back to index.html so the client-side router can handle it.
func serveSPA(c *gin.Context) {
	p := c.Request.URL.Path
	rel := ""
	switch {
	case p == "/admin" || p == "/admin/":
		rel = "index.html"
	case strings.HasPrefix(p, "/admin/"):
		rel = strings.TrimPrefix(p, "/admin/")
	}

	if rel != "" && !strings.Contains(rel, "..") {
		f, err := webFS.Open("frontend/dist/" + rel)
		if err == nil {
			defer f.Close()
			ext := strings.ToLower(filepath.Ext(rel))
			mime := ""
			switch ext {
			case ".js", ".mjs":
				mime = "text/javascript; charset=utf-8"
			case ".css":
				mime = "text/css; charset=utf-8"
			case ".svg":
				mime = "image/svg+xml"
			case ".png":
				mime = "image/png"
			case ".jpg", ".jpeg":
				mime = "image/jpeg"
			case ".woff2":
				mime = "font/woff2"
			default:
				b, err := io.ReadAll(f)
				if err != nil {
					http.Error(c.Writer, "reading asset", http.StatusInternalServerError)
					return
				}
				c.Data(http.StatusOK, http.DetectContentType(b), b)
				return
			}
			// Vite emits content-hashed asset names, so they can be cached
			// aggressively; index.html is never cached (it references them).
			if rel != "index.html" {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			}
			// gin pre-sets 404 for NoRoute requests; reset it.
			c.Status(http.StatusOK)
			c.Header("Content-Type", mime)
			_, _ = io.Copy(c.Writer, f)
			return
		}
	}

	b, err := webFS.ReadFile("frontend/dist/index.html")
	if err != nil {
		http.Error(c.Writer, "admin SPA not built: run `npm run build` in frontend/", http.StatusInternalServerError)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", b)
}
