package gotail

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
)

// adminBootstrap is the first script on an admin page. It defines window.gotailAdmin and
// queues the calls that scripts make until the SPA (frontend/src/extensions.tsx) repeats them.
const adminBootstrap = `(function () {
  var g = (window.gotailAdmin = window.gotailAdmin || {});
  g.version = 5;
  g.queue = [];
  [
    "registerNavItem", "registerDashboardCard", "registerSlot",
    "registerBlockEditor", "registerFieldEditor",
    "registerPageAction", "registerMediaAction", "registerDocumentAction",
    "registerSnippetAction", "registerRedirectAction", "registerSiteAction",
    "registerGroupAction", "registerUserAction", "registerSettingAction",
    "registerBlockAction", "registerRichTextAction", "registerRichTextEditor",
    "on", "ready",
  ].forEach(function (name) {
    g[name] = function () { g.queue.push([name, Array.from(arguments)]); };
  });
  ["api", "hasPerm", "navigate", "toast", "ui"].forEach(function (name) {
    g[name] = function () {
      throw new Error("gotailAdmin." + name + " is available inside gotailAdmin.ready()");
    };
  });
})();
`

// adminExtras holds the scripts and style sheets one app adds to its admin. Assets are
// versioned by their hash, and the same bytes are loaded once.
type adminExtras struct {
	mu      sync.Mutex
	dev     bool             // serve under the registered names, revalidated
	assets  map[string]asset // path under /admin/, e.g. "ext/dashboard.js"
	scripts []string         // asset paths and URLs, in load order
	styles  []string
	images  []string        // URLs whose origins may serve images
	frames  func() []string // URLs whose origins may be shown in a frame
	first   []byte          // the tags before the bundle's own, and those after it
	last    []byte
	digest  string // of everything the shell depends on, for its cache key
}

func newAdminExtras(dev bool) *adminExtras {
	x := &adminExtras{dev: dev, assets: map[string]asset{}, frames: func() []string { return nil }}
	x.registerScript("gotail-bootstrap.js", []byte(adminBootstrap))
	return x
}

// RegisterAdminScript loads script on every admin page. name is its file name.
func (a *App) RegisterAdminScript(name string, script []byte) {
	a.extras.registerScript(name, script)
}

// RegisterAdminStyle is RegisterAdminScript for a style sheet.
func (a *App) RegisterAdminStyle(name string, style []byte) {
	a.extras.registerStyle(name, style)
}

func (x *adminExtras) registerScript(name string, body []byte) {
	x.add(name, body, "text/javascript; charset=utf-8", ".js")
}

func (x *adminExtras) registerStyle(name string, body []byte) {
	x.add(name, body, "text/css; charset=utf-8", ".css")
}

func (x *adminExtras) registerEditor(script, style []byte) {
	if len(script) > 0 {
		x.registerScript("rich-text.js", script)
	}
	if len(style) > 0 {
		x.registerStyle("rich-text.css", style)
	}
}

// add stores an asset under its file name. The next one with that name gets a number, and
// the same bytes are only loaded once.
func (x *adminExtras) add(name string, body []byte, mime, ext string) {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	base = strings.TrimSuffix(base, path.Ext(base))
	if base == "" || base == "." || base == ".." {
		base = "asset"
	}
	added := newAsset(body, mime)

	x.mu.Lock()
	defer x.mu.Unlock()
	for _, a := range x.assets {
		if a.sum == added.sum && a.mime == mime {
			return
		}
	}
	p := "ext/" + base + ext
	for n := 2; x.assets[p].sum != ""; n++ {
		p = fmt.Sprintf("ext/%s-%d%s", base, n, ext)
	}
	x.assets[p] = added
	if ext == ".css" {
		x.styles = append(x.styles, p)
	} else {
		x.scripts = append(x.scripts, p)
	}
	x.rebuildLocked()
}

// addURLs adds the URLs from Config, which are linked but not served from here.
func (x *adminExtras) addURLs(scripts, styles []string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, u := range scripts {
		if u = strings.TrimSpace(u); u != "" {
			x.scripts = append(x.scripts, u)
		}
	}
	for _, u := range styles {
		if u = strings.TrimSpace(u); u != "" {
			x.styles = append(x.styles, u)
		}
	}
	x.rebuildLocked()
}

func (x *adminExtras) rebuildLocked() {
	var first, last bytes.Buffer
	h := sha256.New()
	for _, s := range x.styles {
		href := x.assetURL(s)
		last.WriteString(`<link rel="stylesheet" href="` + href + `">` + "\n")
		h.Write([]byte("css:" + href + "\n"))
	}
	for _, s := range x.scripts {
		src := x.assetURL(s)
		first.WriteString(`<script type="module" src="` + src + `"></script>` + "\n")
		h.Write([]byte("js:" + src + "\n"))
	}
	x.first, x.last = first.Bytes(), last.Bytes()
	x.digest = hex.EncodeToString(h.Sum(nil)[:6])
}

// assetURL returns the URL of an asset, versioned by its hash unless in dev.
func (x *adminExtras) assetURL(s string) string {
	if u, err := url.Parse(s); err == nil && (u.Host != "" || strings.HasPrefix(s, "/")) {
		return s
	}
	if a, ok := x.assets[s]; ok && a.sum != "" && !x.dev {
		return "/admin/" + s + "?v=" + a.sum
	}
	return "/admin/" + s
}

// inject puts the scripts before the bundle's own, so the bootstrap runs first, and the style
// sheets after its own, so theirs win.
func (x *adminExtras) inject(html []byte) []byte {
	x.mu.Lock()
	first, last := x.first, x.last
	x.mu.Unlock()
	end := bytes.Index(html, []byte("</head>"))
	if end < 0 {
		return html
	}
	start := bundleScriptStart(html)
	if start < 0 {
		start = end
	}
	return slices.Concat(html[:start], first, html[start:end], last, html[end:])
}

// bundleScriptStart returns where the SPA bundle's own script tag begins, or -1. A link
// that preloads an asset does not count.
func bundleScriptStart(html []byte) int {
	for i := 0; i < len(html); {
		j := bytes.Index(html[i:], []byte("<script"))
		if j < 0 {
			return -1
		}
		j += i
		end := bytes.IndexByte(html[j:], '>')
		if end < 0 {
			return -1
		}
		if bytes.Contains(html[j:j+end], []byte("/admin/assets/")) {
			return j
		}
		i = j + len("<script")
	}
	return -1
}

// serve answers a request for one of the app's assets, and reports whether there is one.
func (x *adminExtras) serve(w http.ResponseWriter, r *http.Request, path string) bool {
	x.mu.Lock()
	a, ok := x.assets[path]
	x.mu.Unlock()
	if !ok {
		return false
	}
	a.send(w, r, !x.dev && r.URL.Query().Get("v") == a.sum)
	return true
}

// key is part of the shell's cache key: apps in one process can have different shells.
func (x *adminExtras) key() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.digest
}

// csp is DefaultAdminCSP plus the origins of scripts, style sheets, images and previews from
// elsewhere.
func (x *adminExtras) csp() string {
	x.mu.Lock()
	scripts, styles := append([]string(nil), x.scripts...), append([]string(nil), x.styles...)
	x.mu.Unlock()
	policy := DefaultAdminCSP
	if s := cspSources(scripts); s != "" {
		policy = strings.Replace(policy, "script-src 'self'", "script-src 'self'"+s, 1)
	}
	if s := cspSources(styles); s != "" {
		policy = strings.Replace(policy, "style-src 'self' 'unsafe-inline'", "style-src 'self' 'unsafe-inline'"+s, 1)
	}
	if s := cspSources(x.frames()); s != "" {
		policy += "; frame-src 'self'" + s
	}
	return strings.Replace(policy, "img-src 'self' data: blob:", "img-src 'self' data: blob:"+cspSources(x.images), 1)
}

// cspSources returns the origins a policy has to allow for the given URLs.
func cspSources(urls []string) string {
	var b strings.Builder
	seen := map[string]bool{}
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		origin := strings.TrimPrefix(u.Scheme+"://"+u.Host, "://")
		if seen[origin] {
			continue
		}
		seen[origin] = true
		b.WriteString(" " + origin)
	}
	return b.String()
}

// DefaultAdminCSP is the admin's content security policy. Inline styles are allowed
// because the admin sets them on elements. Inline script is not: the rich text editor
// renders stored HTML into the page.
const DefaultAdminCSP = "default-src 'self'; script-src 'self'; script-src-attr 'none'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; " +
	"connect-src 'self' ws:; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'"
