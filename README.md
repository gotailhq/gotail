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

# First admin (auto-migrates the database on the way)
gotail createsuperuser     # interactive, or: --email x@y.z --password ...

# Run (admin SPA at /admin/, site at /)
gotail runserver           # default localhost:8080, override with --addr
```

Inside a GoTail project, `gotail` delegates to the project's own main package — run through `go run .`, so no persistent binary is built and Go's build cache keeps reruns fast. That package registers the project's page types and snippets (the manage.py model), so every command operates on the real application. Outside a project, `gotail runserver` falls back to a built-in default server. For deployment, `gotail build` produces the production binary of the current project.

The admin UI is a React SPA whose compiled bundle (`frontend/dist`) is committed and embedded into the binary — `go build` alone produces the complete deployment. To change the UI: `cd frontend && npm install && npm run build`, then rebuild the Go binary. See [`frontend/README.md`](./frontend/README.md).

Or from Go code directly (see `cmd/gotail` and the spec §15 example):

```go
app, err := gotail.New(gotail.Config{
    DatabaseURL: os.Getenv("DATABASE_URL"), // "" => in-memory SQLite
    SiteName:    "My Blog",
    SecretKey:   os.Getenv("SECRET_KEY"),
})
if err != nil { log.Fatal(err) }

page.RegisterPageType(&models.HomePage{})   // before SetupSite
snippet.RegisterSnippet(&models.Author{}, snippet.WithDisplayName("Authors"))

app.SetupAdmin() // /admin/*
app.SetupSite()  // /* (public, incl. /media/*, /sitemap.xml, /robots.txt)
log.Fatal(app.Run(":8080"))
```

## Configuration

`config.yaml` in the working directory (YAML), with environment-variable overrides:

| Key | Env var | Default | Meaning |
|---|---|---|---|
| `database_url` | `DATABASE_URL` | `:memory:` | SQLite path/DSN or `postgres://...` |
| `site_name` | `SITE_NAME` | `GoTail` | Name shown in admin chrome |
| `secret_key` | `SECRET_KEY` | — | Reserved for signed tokens |
| `media_dir` | `MEDIA_DIR` | `media` | Upload directory on disk |
| `base_url` | `BASE_URL` | — | Public base URL (sitemap/robots) |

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
| `gotail init <name>` | Scaffold a new project anywhere (go.mod with local replace, main.go, models/, config.yaml) |
| `gotail createsuperuser` | Interactive admin creation (`--email/--password/...` flags) |
| `gotail runserver [--addr :8080]` | Start the server — inside a project this runs the project itself; outside one it uses the built-in default page type |
| `gotail build [-o name]` | Build the production binary of the current project |
| `gotail shell` | Interactive SQL REPL against the configured database |
| `gotail collectstatic [-src static]` | Copy static assets into `<media_dir>/static` |
| `gotail rebuildindex` | Rebuild the search index |
| `gotail check` | Validate config, DB connectivity, and RBAC setup |

Migrations: `gotail.New` auto-migrates the core tables plus any registered snippet tables on every start (GORM AutoMigrate), so there is no separate migrate step. Page-type extra columns live in the shared JSON `data` column; versioned migration files are a production concern (see spec §13).

## Databases

- **SQLite** is the default and the database used by all tests: no server, fully portable SQL only in core paths.
- **PostgreSQL** works at runtime via `DATABASE_URL=postgres://...`. Postgres-only features are isolated and never exercised by tests: full-text search (`core/search/postgres_fts.go`, tsvector + GIN) and ltree indexes for the page tree.

## Architecture

```
gotail/            top-level wiring: Config, App, New, SetupAdmin, SetupSite, SetupNoRoute, Run, RunCLI (project command runner), LoadConfig; web.go embeds the SPA bundle
cmd/gotail/        CLI: init/build/collectstatic plus delegation of project commands to the project's main package via go run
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
