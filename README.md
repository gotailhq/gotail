# GoTails

GoTails is a content management system for Go, inspired heavily by Wagtail & Django. It provides a page tree with materialized paths, a StreamField block editor model, snippets, media handling with image renditions, versioning/revisions, search, i18n, RBAC via Casbin, and a React SPA admin (Vite bundle embedded via `go:embed`) — all in a single deployable binary.

## Requirements

- Go 1.26+
- SQLite (default; zero setup) or PostgreSQL (runtime only — see [Databases](#databases))

## Quickstart

```bash
# Scaffold a project (works from any directory)
gotail init mysite
cd mysite
go mod tidy

# Run (admin SPA at /admin/, site at /) — plain Go, no extra tooling
go run .                   # default localhost:8080
# On first start (no admin account yet) it prints a one-time setup link —
# open it in your browser and create the first admin there.
```

The project's main package registers its page types and snippets (the manage.py model), so `go run .` runs the complete app; `go build .` in the project directory produces the production binary.

The admin UI is a React SPA whose compiled bundle (`frontend/dist`) is committed and embedded into the binary — `go build` alone produces the complete deployment. To change the UI: `cd frontend && npm install && npm run build`, then rebuild the Go binary. See [`frontend/README.md`](./frontend/README.md).

Or from Go code directly (see `cmd/gotail` and the spec §15 example):

```go
app, err := gotails.New(gotails.Config{
    DatabaseURL: "sqlite.db",
    SiteName:    "My Blog",
    SecretKey:   "change-me",
    MediaDir:    "media",
    StaticDir:   "static",
    BaseURL:     "",
})
if err != nil { log.Fatal(err) }

app.RegisterPageType(&models.HomePage{}) // before SetupSite
app.RegisterSnippet(&models.Author{}, gotails.SnippetMeta{
    Icon:        "users",
    Description: "Reusable byline cards",
}) // before SetupAdmin

app.SetupAdmin() // /admin/* (migrates registered snippet tables)
app.SetupSite()  // /* (public, incl. /media/*, /static/*, /sitemap.xml, /robots.txt)
log.Fatal(app.Run(":8080"))
```

## Configuration

Configuration is explicit in your code — the `gotails.Config` struct passed to `gotails.New`:

| Field | Meaning | Default when empty |
|---|---|---|
| `DatabaseURL` | SQLite path/DSN or `postgres://...` | `:memory:` |
| `SiteName` | Name shown in admin chrome | `GoTail` |
| `SecretKey` | Reserved for signed tokens | — |
| `MediaDir` | Upload directory on disk | `media` |
| `StaticDir` | Project static assets, served at `/static/*` | `static` |
| `BaseURL` | Public base URL (sitemap/robots) | — |

If you want environment-driven config, read the variables yourself in your main package (`os.Getenv("DATABASE_URL")`, etc.). The `gotail` command reads no environment variables at all — configuration has exactly one source of truth: the `gotails.Config` in your code.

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
    Name string `gorm:"size:100" json:"name"`
    Bio  string `gorm:"type:text" json:"bio"`
}
func (Author) TableName() string              { return "authors" }
func (Author) DisplayName() string            { return "Authors" }
func (a Author) ListFields() []string         { return []string{"Name"} }
func (a Author) SearchFields() []string       { return []string{"Name", "Bio"} }
func (a Author) EditFields() []snippet.FieldGroup { return nil }

snippet.RegisterSnippet(&Author{}, snippet.WithDisplayName("Authors"))
```

## StreamField

Blocks are registered per spec §5.2; the core ships Wagtail-style primitives plus `StructBlock`/`StreamBlock` composition, rendered server-side with a media resolver in context (`streamfield.WithMediaResolver`).

## CLI reference

| Command | Description |
|---|---|
| `gotail init <name>` | Scaffold a new project anywhere (go.mod with local replace, main.go, models/) |

The development server is not a `gotail` command: run `go run .` in the project directory. On first start (no superuser yet) it prints a one-time setup link to stdout — open it in your browser to create the first admin account; after that the endpoint disappears. Without terminal access, `app.CreateSuperuser(email, password, firstName, lastName)` does the same from code and returns `gotails.ErrSuperuserExists` if a superuser already exists.

Migrations: `gotail.New` auto-migrates the core tables and `SetupAdmin` migrates registered snippet tables on every start (GORM AutoMigrate), so there is no separate migrate step. Page-type extra columns live in the shared JSON `data` column; versioned migration files are a production concern (see spec §13).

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
core/rbac/         Casbin v3 policy model, roles, permission checks
core/seo/          SEO fields (meta title/description/og image)
core/hooks/        hook registration + execution (first error aborts)
internal/testutil/ SQLite test-DB helper
```

## Testing

All tests run on in-memory/file SQLite:

```bash
go test ./...
```
