package spa

import (
	"bytes"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

// bootstrap is the first script on an admin page. It defines window.gotailAdmin and queues the
// calls that scripts make until the React app (frontend/src/extensions.ts) repeats them.
const bootstrap = `(function () {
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

// AddScript loads a script on every admin page. name is its file name.
func (a *App) AddScript(name string, body []byte) {
	a.add(name, body, "text/javascript; charset=utf-8", ".js")
}

func (a *App) AddStyle(name string, body []byte) {
	a.add(name, body, "text/css; charset=utf-8", ".css")
}

// add stores a file under its name. The next one with that name gets a number, and the same
// bytes are only loaded once.
func (a *App) add(name string, body []byte, mime, ext string) {
	if len(body) == 0 {
		return
	}
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	base = strings.TrimSuffix(base, path.Ext(base))
	if base == "" || base == "." || base == ".." {
		base = "asset"
	}
	added := newAsset(body, mime)

	a.mu.Lock()
	defer a.mu.Unlock()
	for _, known := range a.added {
		if known.sum == added.sum && known.mime == mime {
			return
		}
	}
	at := "ext/" + base + ext
	for n := 2; a.added[at].sum != ""; n++ {
		at = fmt.Sprintf("ext/%s-%d%s", base, n, ext)
	}
	a.added[at], a.index = added, nil
	if ext == ".css" {
		a.styles = append(a.styles, at)
	} else {
		a.scripts = append(a.scripts, at)
	}
}

// AddURLs adds scripts and style sheets that are linked but not served from here.
func (a *App) AddURLs(scripts, styles []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	given := func(urls []string) (trimmed []string) {
		for _, u := range urls {
			if u = strings.TrimSpace(u); u != "" {
				trimmed = append(trimmed, u)
			}
		}
		return trimmed
	}
	a.scripts, a.styles, a.index = append(a.scripts, given(scripts)...), append(a.styles, given(styles)...), nil
}

// urlOf is the address of something added, versioned by its hash unless in dev.
func (a *App) urlOf(s string) string {
	if u, err := url.Parse(s); err == nil && (u.Host != "" || strings.HasPrefix(s, "/")) {
		return s
	}
	if added, ok := a.added[s]; ok && !a.dev {
		return "/admin/" + s + "?v=" + added.sum
	}
	return "/admin/" + s
}

// ownScript is the script tag of the bundle. A link that preloads one of its files is none.
var ownScript = regexp.MustCompile(`<script[^>]*/admin/assets/`)

// inject puts the scripts before the bundle's own, so the bootstrap runs first, and the style
// sheets after its own, so theirs win.
func (a *App) inject(html []byte) []byte {
	var first, last bytes.Buffer
	for _, s := range a.scripts {
		fmt.Fprintf(&first, "<script type=\"module\" src=\"%s\"></script>\n", a.urlOf(s))
	}
	for _, s := range a.styles {
		fmt.Fprintf(&last, "<link rel=\"stylesheet\" href=\"%s\">\n", a.urlOf(s))
	}
	end := bytes.Index(html, []byte("</head>"))
	if end < 0 {
		return html
	}
	start := end
	if own := ownScript.FindIndex(html); own != nil {
		start = own[0]
	}
	return slices.Concat(html[:start], first.Bytes(), html[start:end], last.Bytes(), html[end:])
}

// csp is the admin's content security policy. Inline styles are allowed because the admin sets
// them on elements. Inline script is not: the rich text editor renders stored HTML into the page.
const csp = "default-src 'self'; script-src 'self'; script-src-attr 'none'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; " +
	"connect-src 'self' ws:; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'"

// policy is csp plus the origins of scripts, style sheets, images and previews from elsewhere.
func (a *App) policy() string {
	a.mu.Lock()
	scripts, styles := origins(a.scripts), origins(a.styles)
	a.mu.Unlock()
	policy := strings.NewReplacer(
		"script-src 'self'", "script-src 'self'"+scripts,
		"style-src 'self' 'unsafe-inline'", "style-src 'self' 'unsafe-inline'"+styles,
		"img-src 'self' data: blob:", "img-src 'self' data: blob:"+origins(a.Images),
	).Replace(csp)
	if frames := origins(a.Frames()); frames != "" {
		policy += "; frame-src 'self'" + frames
	}
	return policy
}

// origins returns the origins a policy has to allow for the given URLs.
func origins(urls []string) string {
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
