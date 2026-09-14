# gotail admin frontend

A normal **React SPA** (Vite + React Router) that consumes the Go server's
JSON API (`/admin/api/*`) and is embedded into the Go binary for
single-binary deployment. The compiled bundle in `dist/` is committed, so a
plain `go build` at the repo root produces one executable containing the
server, the JSON API, and this admin UI — no runtime files needed.

## Layout

- `index.html` + `src/main.tsx` — Vite entry; mounts the router with
  `basename="/admin"` (the SPA is served under `/admin/`).
- `vite.config.ts` — `base: "/admin/"`, output to `dist/`.
- `src/api.ts` — fetch wrapper for the JSON API (`ApiError`, typed helpers,
  multipart upload). Same-origin requests carry the session cookie.
- `src/auth.tsx` — `AuthProvider` (resolves the session via `GET /me`) and
  `RequireAuth` (redirects to `/login`, shows the shell skeleton while the
  session is resolved).
- `src/toast.tsx` — lightweight toast system replacing server flash messages.
- `src/chrome.tsx` — Wagtail-style chrome: full-height dark sidebar with the
  goTail mark, grouped nav (Dashboard · Content · Team · Site) built from the
  registered types: snippet types marked `direct` get their own entry in
  Content and setting types marked `direct` get their own entry in Site, while
  the rest live behind the Snippets directory entry and the Settings page;
  those two entries disappear when no type is left there. The signed-in user
  + logout sit at the bottom; the profile row links to the user's own settings
  page. Below `lg` the sidebar becomes an off-canvas panel behind a compact
  top bar.
- `src/ui.tsx` — shared primitives: page headers, breadcrumbs, empty states,
  status chips, table surfaces, and the confirmation / unsaved-changes dialogs.
- `src/skeletons.tsx` — loading placeholders shaped like each screen (lists,
  forms, editor, shell) built from HeroUI's `Skeleton`, so nothing jumps when
  data arrives.
- `src/icons.tsx` — inline SVG icon set (no icon dependency); the project logo
  itself lives in `src/assets/` (`gotail-logo.webp` for the sign-in screens,
  `gotail-mark.png` for the chrome badge, both re-exported by `src/brand.ts`).
  The tab favicon is `public/favicon.png`, derived from the same artwork.
- `src/format.ts` — date/size/slug/type-name formatting helpers.
- `src/hooks.ts` — `useDocumentTitle`, `useUnsavedChanges` (router blocker +
  `beforeunload`).
- `src/fields.tsx` — client `Field` renderer dispatching on `FieldView.kind`
  (text/email/password/number/checkbox/datetime/textarea/stream/select/file).
- `src/pages/*.tsx` — one component per admin screen (see routes below).

## Build pipeline

1. `npm install` in `frontend/` (uses the local `.npmcache` when offline).
2. `npm run build` — `tsc --noEmit` then Vite → `frontend/dist/`
   (`index.html` + content-hashed assets).
3. `go build ./...` at the repo root — `gotail/web.go` embeds
   `all:frontend/dist` via `//go:embed`; the binary serves the SPA for
   `/admin/*` (asset → file, anything else → `index.html` fallback) and the
   JSON API under `/admin/api/*`.

The committed `dist/` keeps plain `go build` working; rebuild after changing
any source in `src/` and commit the new bundle. Restarting a running server is
required after a rebuild: the bundle is embedded at compile time.

## Routes (SPA-relative, under `/admin`)

| Path | Screen |
| --- | --- |
| `/login`, `/setup?token=…` | Sign in / create the first admin |
| `/` | Dashboard |
| `/pages`, `/pages?section=<id>` | Pages list (one tree level) |
| `/pages/new?parent=<id>` | Add page (parent, page type, title, slug) |
| `/pages/:id` | Edit page (breadcrumbs, view live, sticky action bar) |
| `/pages/:id/revisions` | Revision history, diff and restore |
| `/snippets` | Snippet types directory (every registered model) |
| `/snippets/:table`, `/snippets/:table/new`, `/snippets/:table/:id` | Snippets |
| `/media` | Images (upload, alt text, delete) |
| `/users`, `/users/new`, `/users/:id` | Users (create, edit profile, role, delete) |
| `/settings` | Settings overview |
| `/settings/sites`, `/settings/sites/new`, `/settings/sites/:id` | Sites |

## Conventions / gotchas

- All API responses are JSON; errors are `{"error": "..."}` with a proper
  status code (401 = not logged in, the router redirects to `/login`).
- Forms are **API-described**: the server sends `fields: FieldView[]` and the
  client renders them generically — adding a page type or snippet field
  requires no frontend change. Create-page (`/pages/new`) is described the same
  way, so new page types appear in its "Page type" select automatically.
- Styling is token-based on HeroUI v3 (`bg-surface`, `text-muted`,
  `border-separator`, `text-accent`, …). Avoid raw palette classes
  (`bg-white`, `text-slate-700`, `text-blue-600`) so the UI stays consistent
  and themeable.
- Icon-only buttons get an `aria-label`; a native tooltip comes from a wrapping
  `<span title=…>` because HeroUI's `Button` has no `title` prop.
- Editing screens track dirty state (`useFormState().dirty`) and warn before
  discarding edits — one navigation guard per screen, plus the sticky action
  bar's enable/disable logic. `Ctrl/Cmd+S` saves on every form screen
  (`useSaveShortcut`), and on the page editor "Publish" saves pending edits
  before publishing them.
- Asset URLs are rooted at `/admin/` (`base` in `vite.config.ts`); never hardcode
  absolute paths starting with `/` for assets.
- `verify-pages.ps1` (API + SPA shell smoke test) and `rev-e2e.ps1` (revision
  flow) run against a live server: `$env:GOTAIL_VERIFY_BASE` overrides the base
  URL (default `http://127.0.0.1:8080`; the demo app listens on `:8081`).
