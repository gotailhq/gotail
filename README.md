# GoTail

<img src="frontend/src/assets/gotail-logo.webp" alt="GoTail" width="180" align="right" />

GoTail is a content management system for Go, inspired heavily by Wagtail & Django. It provides a page tree with materialized paths, a StreamField block editor model, snippets, media handling with image renditions, versioning/revisions, search, i18n, RBAC via Casbin, and a React SPA admin (Vite bundle embedded via `go:embed`) — all in a single deployable binary.

## Requirements

- Go 1.26+
- SQLite (default; zero setup) or PostgreSQL (runtime only — see [Databases](#databases))

## Installation

Install the `gotail` CLI tool (for creating new projects) with:

```bash
go install github.com/gotailhq/gotail/cmd/gotail@latest
```

And then generate a new project anywhere with:

```bash
gotail init mysite
cd mysite
go mod tidy

go run .  
```

## Quickstart

Open `main.go` and edit the `gotail.Config` struct to your liking. Some example:

```go
app, err := gotail.New(gotail.Config{
    DatabaseURL: "sqlite.db",
    SiteName:    "My Blog",
    SecretKey:   "change-me",
    MediaDir:    "media",
    StaticDir:   "static",
    BaseURL:     "",
})
if err != nil { log.Fatal(err) }

app.RegisterPageType(&models.HomePage{}) // before SetupSite
app.RegisterSnippet(&models.Author{}) // before SetupAdmin
app.RegisterSetting(&models.SiteSettings{}) // before SetupAdmin

app.SetupAdmin() // /admin/* (migrates registered snippet tables)
app.SetupSite()  // /* (public, incl. /media/*, /static/*, /sitemap.xml, /robots.txt)
log.Fatal(app.Run(":8080"))
```

## Configuration

Configuration is explicit in your code — the `gotail.Config` struct passed to `gotail.New`:

| Field | Meaning | Default when empty |
|---|---|---|
| `DatabaseURL` | SQLite path/DSN or `postgres://...` | `:memory:` |
| `SiteName` | Name shown in admin chrome | `GoTail` |
| `SecretKey` | Reserved for signed tokens | — |
| `MediaDir` | Upload directory on disk | `media` |
| `StaticDir` | Project static assets, served at `/static/*` | `static` |
| `BaseURL` | Public base URL (sitemap/robots) | — |
| `AuditRetentionDays` | How long the audit log is kept (7 days by default, -1 = keep forever) | `7` |
| `DisableAudit` | Turns the audit log off: nothing is recorded, Settings hides it, the audit API answers 404 | `false` |


## Defining page types

A page type embeds `page.BasePage` and implements `page.PageInterface`:

```go
type HomePage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body" gorm:"size:2000;index"`
}

func (p HomePage) ContentType() string          { return "models.HomePage" }
func (p HomePage) TemplatePath() string         { return "templates/home_page.html" }
func (p HomePage) AllowedParentTypes() []string { return nil }
func (p HomePage) AllowedChildTypes() []string  { return nil }

// GetBasePage exposes the embedded BasePage to the core code; PageInterface cannot access fields directly.
func (p *HomePage) GetBasePage() *page.BasePage { return &p.BasePage }
```

Register with `page.RegisterPageType(&models.HomePage{})` **before** `SetupSite`. All page types share the single `pages` table; extra fields are stored as JSON in the `data` column and decoded via `page.MaterializePage`.

## Snippets

Any model implementing `snippet.SnippetInterface` gets a generic admin CRUD UI plus a typed repository:

```go
type Author struct {
    ID   uint   `gorm:"primarykey"`
    Name string  `json:"name" gorm:"size:200;index" label:"Full name" help:"The author's full name."`
    Bio  *string `json:"bio" gorm:"type:text" label:"Biography"`
}
func (Author) TableName() string              { return "authors" }
func (Author) DisplayName() string            { return "Authors" }
func (a Author) ListFields() []string         { return []string{"Name"} }
func (a Author) SearchFields() []string       { return []string{"Name", "Bio"} }

// EditFields lets you group fields into panels for the edit form; field names in display order; any field not listed is hidden from the form. If no panels are declared, every field is offered flat in struct order.
func (Author) EditFields() []snippet.FieldGroup  {
    return []snippet.FieldGroup{{Title: "Author", Fields: []string{"Name", "Bio"}}}
}

func (Author) Defaults() map[string]any {
    return map[string]any{"bio": "A short biography."}
}
func (Author) Meta() snippet.SnippetMeta      { return snippet.SnippetMeta{Description: "Reusable byline cards"} }
```

Register it in `main.go` before `SetupAdmin`:

```go
app.RegisterSnippet(&Author{})
```

## Settings

A setting type is a singleton: at most one editable row per registered type, managed under **Settings** in the admin — the place for project-specific configuration values (contact details, footer text, feature flags):

```go
type SiteSettings struct {
    ID                uint   `gorm:"primarykey"`
    ContactEmail      string  `json:"contact_email" gorm:"size:255" label:"Contact email"`
    FooterText        *string `json:"footer_text" gorm:"type:text" label:"Footer text"`
    NewsletterEnabled bool    `json:"newsletter_enabled"`
}

func (SiteSettings) TableName() string  { return "site_settings" }
func (SiteSettings) DisplayName() string { return "Site settings" }

// Icon is a path relative to the project's static directory (PNG or SVG);
// set DisableIcon to true to hide the icon in the admin. Direct makes the description appear in the
// sidebar directly; otherwise it appears in inside Settings.
func (SiteSettings) Meta() setting.SettingMeta {
    return setting.SettingMeta{Icon: "settings/site.png", Description: "Site-wide contact details and flags."}
}

func (SiteSettings) Defaults() map[string]any {
    return map[string]any{"newsletter_enabled": true}
}
```

Register it in `main.go` before `SetupAdmin`:

```go
app.RegisterSetting(&SiteSettings{})
```

## Audit log

Every change made in the admin is recorded: content, accounts, groups, sites,
settings — with who did it, when, from which address, and whether it succeeded.
Sign-ins, failed sign-ins and sign-outs are recorded too, as are refused attempts
("tried to publish, was not allowed"). Passwords are never written.

Read it in **Settings → Audit log**. The table pages through the entries and can
be filtered by text, action, date range and refusals only; anything a project
needs to keep can be downloaded as CSV, and the download follows the filters on
screen. Reading the log needs the `audit:view` permission (the `viewer` group has
it by default), which is separate from `settings:view` on purpose.

The text search reads one word at a time, in any order, and every word has to
match somewhere — action, object, details, address, or the account that acted:

- `page delete` finds `page.delete`, and so does `delete page`.
- `anna publish` finds what Anna published: `anna` matches her address, `publish`
  the action.
- `anna.svensson` finds everything Anna did, plus the failed sign-ins recorded
  against her address.

Actions are shown the way they are stored (`group.delete`, not "Group delete"),
so the screen, the filter, the search box and the CSV all use the same words.

Entries live in the `audit_log` table and are deleted after
`Config.AuditRetentionDays` (7 days by default, negative to keep everything), so
raise it if you need a longer trail.

A project that keeps its own trail turns the log off with `Config.DisableAudit`:
nothing is recorded, Settings stops offering the section, and `/admin/api/audit*`
answers 404. Entries already stored are left alone, so turning it back on shows
them again.

Recording is automatic: one middleware wraps the authenticated API and writes a row
for every state-changing request, so a new admin route is audited as soon as it
exists. Code that wants to say more than the route does adds one line:

```go
admin.Audit(c, "Published “Home”")
```

## Custom permissions

A project can add its own permissions that you can use in your APIs, in cases if you have a custom screen or feature that is not covered by the built-in permissions. Declare the section with `rbac.RegisterGroupsSection`, then add its permissions to it:

```go
package permissions

import "github.com/gotailhq/gotail/core/rbac"

// A section: slug is the stable identifier the code groups by, the label and
// description are what an editor reads in Settings → Groups.
var products = rbac.RegisterGroupsSection("products", "Products",
	"The product catalogue: publishing to the public shop.")

// Permissions in that section. Add returns the key, so the constant and its
// catalog entry are the same line.
var (
	PermView    = products.Add("product:view", "See products.")
	PermEdit    = products.Add("product:edit", "Create and change products.")
	PermPublish = products.Add("product:publish", "Publish products.",
		"Puts a product live in the public shop.") // optional longer explanation
)
```

Register from `init()` (or at the top of `main`), **before** `app.SetupAdmin()`:

```go
import _ "mysite/permissions" // side-effect import, like a plugin
```

Then enforce it wherever it matters — the permission key is an ordinary string, so
any of these work:

```go
// 1. Anywhere you hold the enforcer: "user:<id>" is the subject form the admin
//    uses when it links an account to its group.
if en.HasPerm("user:"+strconv.FormatUint(uint64(u.ID), 10), permissions.PermPublish) {
	// publish the product
}

// 2. On your own routes, as a middleware that does the same check — the admin's
//    own requirePerm is this, applied to the routes it registers. A superuser
//    bypasses groups, so allow that first:
func requirePerm(en *rbac.Enforcer, perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		sess := currentSession(c) // your app's way of resolving the signed-in account
		if sess == nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		if sess.Superuser || en.HasPerm("user:"+strconv.FormatUint(uint64(sess.UserID), 10), perm) {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "permission denied"})
	}
}

r.POST("/products/:id/publish", requirePerm(en, permissions.PermPublish), publishProduct)
```

What you get for free, with no frontend change:

- the section and its permissions appear as a card of checkboxes in
  **Settings → Groups**, so any group can be granted them from the admin UI;
- `GET /admin/api/permissions` returns them with their slug, label and
  description, and every group form returns them in its matrix;
- `/admin/api/me` reports them for the signed-in account, so a custom admin
  screen can gate on them client-side too;
- a group's grants are stored in `role_permissions` and enforced by the same
  enforcer as the built-in keys — a permission you register stops being an
  unknown key that a reload would ignore.

What you provide yourself:

- **The screen.** Registering a permission does not add a sidebar entry or a
  route: serving it, behind your own `requirePerm`-style middleware, is up to
  you. If the screen lives in the React app, add its key to `PERM` in
  `frontend/src/auth.tsx` and wrap the route in `<RequirePermission perm={…}>`,
  which is how the built-in sections hide themselves.
- **The wording.** The label is a full sentence ("Publish products."), because it
  is read next to a checkbox; the description is the longer explanation.

Two rules worth knowing:

- **Keys are global and registered once.** `Add` panics on a duplicate key or
  slug, on a key that is not `object:action`, and on a missing label — the same
  fail-fast behaviour as the snippet and setting registries. Registration happens
  at process start, so it is not a runtime condition.
- **Deleting a permission constant does not delete its grants.** On the next
  start the key is no longer registered, so it grants nothing and is filtered out
  of every group's matrix; the leftover `role_permissions` rows are harmless and
  take effect again if the constant comes back.

## StreamField

A StreamField is an ordered list of typed blocks. A page type declares which blocks it allows with a marker schema; the field itself is `streamfield.Schema[YourSchema]`:

```go
type ArticleBody struct{}

func (ArticleBody) Blocks() []streamfield.Block {
	return []streamfield.Block{
		blocks.RichTextBlock{},
		blocks.ImageChooserBlock{},
		authorCard, // custom block, registered below
	}
}

type ArticlePage struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[ArticleBody] `json:"body"`
}
```

Custom composition and choice blocks are registered by name (once per process):

```go
var authorCard = blocks.RegisterStructBlock("struct.author_card",
	blocks.StructField{Name: "name", Block: blocks.CharBlock{}},
	blocks.StructField{Name: "featured", Block: blocks.BooleanBlock{}, Default: true}, // or func() any { return true }
)

var callouts = blocks.RegisterStreamBlock("stream.callouts",
	blocks.RichTextBlock{},
	blocks.BlockQuoteBlock{},
)
```

Built-in blocks: field primitives (char, text, email, integer, float, decimal, regex, url, boolean, date, time, datetime, rich text, raw HTML, block quote), choosers (page, document, image, snippet, embed), and the configurable struct / stream / choice / multiple-choice blocks.

In public templates, `{{.Body.Content}}` renders every block in order; choosers resolve through resolvers installed by `SetupSite`, so no extra wiring is needed.

## Databases

- **SQLite** is the default and the database used by all tests: no server, fully portable SQL only in core paths.
- **PostgreSQL** works at runtime via `DATABASE_URL=postgres://...`. Postgres-only features are isolated and never exercised by tests: full-text search (`core/search/postgres_fts.go`, tsvector + GIN) and ltree indexes for the page tree.

## Architecture

```
gotail/            top-level wiring: Config, App, New(cfg), RegisterPageType/RegisterSnippet (on App), SetupAdmin, SetupSite, SetupNoRoute, Run; web.go embeds the SPA bundle
cmd/gotail/        CLI: init (scaffolds a new project)
admin/             JSON admin API under /admin/api/* (session auth + RBAC middleware; forms described as FieldView JSON)
frontend/          React SPA (Vite + React Router), built to frontend/dist and embedded by web.go; served at /admin/*
site/              public site handler (pages by URL path, media serving, sitemap/robots)
core/page/         BasePage, PageInterface registry, tree ops (create/move/delete/reorder), queries
core/streamfield/  StreamField Schema[T BlockList], blocks package (Wagtail primitives + choosers)
core/snippet/      snippet registry + generic repository
core/media/        storage backends, image filters/renditions (jpeg/png/gif/webp)
core/versioning/   revisions, field + stream diffs, restore
core/search/       portable content index backend (+ isolated Postgres FTS backend)
core/i18n/         message catalog, language negotiation, URL variants
core/auth/         users (bcrypt), session store, gin middleware
core/audit/        the admin audit log: entries, filters, retention purge
core/rbac/         Casbin v3 model; groups and their permissions (roles + role_permissions tables, editable in the admin); permission catalog; enforcer
core/seo/          SEO fields (meta title/description/og image)
core/hooks/        hook registration + execution (first error aborts)
internal/testutil/ SQLite test-DB helper
```

## Testing

All tests run on in-memory/file SQLite:

```bash
go test ./...
```

Three scripts exercise the running application end to end. Start the demo
(`cd demo && go run .`), then:

```powershell
# JSON API + SPA shell smoke test (override the base with $env:GOTAIL_VERIFY_BASE)
frontend/verify-pages.ps1

# Renders the real admin in headless Chrome and asserts on the DOM
node frontend/ui-smoke.mjs http://localhost:8081

# Signs in as a media-only account and asserts that the sidebar hides what the
# group cannot open and that gated routes show the "No access" screen
node frontend/ui-permissions.mjs http://localhost:8081

# Drives the audit log screen: the date filter row and its calendar popover
node frontend/ui-audit.mjs http://localhost:8081

# The same script against a server built with Config.DisableAudit: Settings must
# not offer the log and the audit API must answer 404
$env:UI_AUDIT_DISABLED = "1"; node frontend/ui-audit.mjs http://localhost:8082
```

The three `ui-*.mjs` scripts need Chrome listening on port 9333:

```powershell
& "C:\Program Files\Google\Chrome\Application\chrome.exe" --headless=new `
  --remote-debugging-port=9333 --user-data-dir="$env:TEMP\gotail-cdp" about:blank
```


