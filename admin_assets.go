package gotail

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
)

// adminBootstrap is the first script the admin shell loads. It defines
// window.gotailAdmin and the queue every later script registers into, so a
// script can register whether it runs before or after the SPA bundle: the bundle
// drains the queue when it mounts.
//
// The helpers the SPA provides are stubs here, so one called before the admin has
// loaded says so rather than failing as undefined somewhere else.
const adminBootstrap = `(function () {
  var g = (window.gotailAdmin = window.gotailAdmin || {});
  g.version = 5;
  g.queue = g.queue || [];
  function push(kind) {
    return function (spec) { g.queue.push({ kind: kind, spec: spec }); return spec; };
  }
  g.registerNavItem = push("nav");
  g.registerDashboardCard = push("card");
  g.registerBlockEditor = push("blockEditor");
  g.registerFieldEditor = push("fieldEditor");
  g.registerBlockAction = push("blockAction");
  g.registerRichTextAction = push("richTextAction");
  [
    ["pages", "Page"],
    ["media", "Media"],
    ["documents", "Document"],
    ["snippets", "Snippet"],
    ["redirects", "Redirect"],
    ["sites", "Site"],
    ["groups", "Group"],
    ["users", "User"],
    ["settings", "Setting"],
  ].forEach(function (screen) {
    g["register" + screen[1] + "Action"] = push("action:" + screen[0]);
  });
  g.registerSlot = function (name, slot) {
    g.queue.push({ kind: "slot", spec: { name: name, slot: slot } });
    return slot;
  };
  g.on = function (event, fn) {
    g.queue.push({ kind: "on", spec: { event: event, fn: fn } });
    return fn;
  };
  g.ready = function (fn) { g.queue.push({ kind: "ready", spec: fn }); };
  ["api", "hasPerm", "navigate", "toast", "ui"].forEach(function (name) {
    g[name] = function () {
      throw new Error("gotailAdmin." + name + " is available inside gotailAdmin.ready()");
    };
  });
})();
`

// adminExtras is what one app adds to its admin: the scripts and style sheets it
// serves itself, and the URLs Config points at. Each asset is served under the name it
// was registered with, versioned by the hash of its bytes, so registering the same bytes
// twice loads them once and an upgrade needs no version to bump.
type adminExtras struct {
	mu      sync.Mutex
	dev     bool                  // serve under the registered names, revalidated
	assets  map[string]adminAsset // path under /admin/, e.g. "ext/dashboard.js"
	sums    map[string]string     // content hash -> the one path that loads it
	scripts []string              // asset paths and URLs, in load order
	styles  []string
	tags    []byte // the tags the shell carries
	digest  string // of everything the shell depends on, for its cache key
}

type adminAsset struct {
	body []byte
	mime string
	sum  string // hash of the bytes, which is the version in the URL
}

// dev: serve under the registered names, revalidated instead of versioned
func newAdminExtras(dev bool) *adminExtras {
	x := &adminExtras{dev: dev, assets: map[string]adminAsset{}, sums: map[string]string{}}
	x.registerScript("gotail-bootstrap.js", []byte(adminBootstrap))
	return x
}

// Use the provided name as a filename.
func (a *App) RegisterAdminScript(name string, script []byte) {
	a.extras.registerScript(name, script)
}

// RegisterAdminScript for a style sheet.
func (a *App) RegisterAdminStyle(name string, style []byte) {
	a.extras.registerStyle(name, style)
}

// registerScript adds a script and returns the path it is served at.
func (x *adminExtras) registerScript(name string, body []byte) string {
	return x.add(name, body, "text/javascript; charset=utf-8", ".js")
}

// registerStyle adds a style sheet and returns the path it is served at.
func (x *adminExtras) registerStyle(name string, body []byte) string {
	return x.add(name, body, "text/css; charset=utf-8", ".css")
}

// Store the asset under the sanitized name, keyed by the hash of its bytes.
func (x *adminExtras) add(name string, body []byte, mime, ext string) string {
	clean := strings.ReplaceAll(name, "\\", "/")
	base := strings.TrimSuffix(path.Base(clean), path.Ext(path.Base(clean)))
	if base == "" || base == "." || base == ".." {
		base = "asset"
	}
	p := "ext/" + base + ext

	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:8])

	x.mu.Lock()
	defer x.mu.Unlock()
	x.assets[p] = adminAsset{body: body, mime: mime, sum: sumHex}
	if _, loaded := x.sums[sumHex]; loaded {
		// Already loaded under another name: served here too, asked for once.
		return p
	}
	x.sums[sumHex] = p
	list := &x.scripts
	if ext == ".css" {
		list = &x.styles
	}
	if !slices.Contains(*list, p) {
		*list = append(*list, p)
	}
	x.rebuildLocked()
	return p
}

// addURLs records the URLs Config points at. They are served elsewhere — the
// project's own route, a CDN — so they are linked and not stored.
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

// rebuildLocked recomputes the shell's tags. Styles come first so the admin is
// styled before the bundle paints; the scripts keep their order, which starts
// with the bootstrap.
func (x *adminExtras) rebuildLocked() {
	var b strings.Builder
	h := sha256.New()
	for _, s := range x.styles {
		href := x.assetURL(s)
		b.WriteString(`<link rel="stylesheet" href="` + href + `">` + "\n")
		h.Write([]byte("css:" + href + "\n"))
	}
	for _, s := range x.scripts {
		src := x.assetURL(s)
		b.WriteString(`<script type="module" src="` + src + `"></script>` + "\n")
		h.Write([]byte("js:" + src + "\n"))
	}
	x.tags = []byte(b.String())
	x.digest = hex.EncodeToString(h.Sum(nil)[:6])
}

// The registered path, with the hash of its bytes as the version unless in dev.
func (x *adminExtras) assetURL(s string) string {
	if u, err := url.Parse(s); err == nil && (u.Host != "" || strings.HasPrefix(s, "/")) {
		return s
	}
	if a, ok := x.assets[s]; ok && a.sum != "" && !x.dev {
		return "/admin/" + s + "?v=" + a.sum
	}
	return "/admin/" + s
}

// inject puts the tags in the shell, before its closing head: the SPA bundle's
// own tag is in the body, so the bootstrap is defined before anything the app or
// a library registered runs.
func (x *adminExtras) inject(html []byte) []byte {
	x.mu.Lock()
	tags := append([]byte(nil), x.tags...)
	x.mu.Unlock()
	if len(tags) == 0 {
		return html
	}
	// Immediately before the bundle's own script tag, so the bootstrap and
	// everything registered are defined — and, being module scripts, executed —
	// before the bundle runs. A shell without that tag gets them at the end of
	// the head.
	if start := bundleScriptStart(html); start >= 0 {
		out := make([]byte, 0, len(html)+len(tags))
		out = append(out, html[:start]...)
		out = append(out, tags...)
		return append(out, html[start:]...)
	}
	return bytes.Replace(html, []byte("</head>"), append(tags, []byte("</head>")...), 1)
}

// bundleScriptStart is where the SPA bundle's own script tag begins, or -1. The
// tag is found by what it loads rather than by the first mention of an asset
// path: a link that preloads one is not the script, and putting the tags after
// the bundle would leave the bootstrap undefined when it runs.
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

// serve answers a request for one of the app's own assets — path is what follows
// /admin/ — and reports whether it was one.
func (x *adminExtras) serve(w http.ResponseWriter, r *http.Request, path string) bool {
	x.mu.Lock()
	a, ok := x.assets[path]
	x.mu.Unlock()
	if !ok {
		return false
	}
	etag := `"` + a.sum + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", a.mime)
	// Keep a versioned URL; revalidate one without a version.
	if !x.dev && r.URL.Query().Get("v") == a.sum {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return true
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(a.body)
	return true
}

// key is what the shell cache is keyed by: the site's name and everything the
// shell's bytes depend on, so two apps in one process do not answer with each
// other's shell.
func (x *adminExtras) key(siteName string) string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return siteName + "\x00" + x.digest
}

// csp is the admin's policy: the default, plus the origins of the scripts and
// style sheets that are not served from here. A relative URL needs nothing —
// 'self' already covers it.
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
	return policy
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
		origin := u.Scheme + "://" + u.Host
		if seen[origin] {
			continue
		}
		seen[origin] = true
		b.WriteString(" " + origin)
	}
	return b.String()
}
