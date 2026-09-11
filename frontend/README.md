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
  `RequireAuth` (redirects to `/login`).
- `src/toast.tsx` — lightweight toast system replacing server flash messages.
- `src/chrome.tsx` — Wagtail-style chrome: full-height dark sidebar with the
  **goTails** logo, nav links, "View site", user email + logout at the bottom.
- `src/fields.tsx` — client `Field` renderer dispatching on `FieldView.kind`
  (text/email/password/number/checkbox/datetime/textarea/stream/select/file).
- `src/formstate.ts` — shared form state: initializes values from the API's
  field description and builds the raw-string payload the API expects.
- `src/ui.tsx` — shared Tailwind class strings (buttons, badges, cards, table).
- `src/pages/*.tsx` — one component per admin screen: login, dashboard,
  pages list/new/edit, snippets list/form, media list, users, settings,
  sites list/form.

## Build pipeline

1. `npm install` in `frontend/` (uses the local `.npmcache` when offline).
2. `npm run build` — `tsc --noEmit` then Vite → `frontend/dist/`
   (`index.html` + content-hashed assets).
3. `go build ./...` at the repo root — `gotail/web.go` embeds
   `all:frontend/dist` via `//go:embed`; the binary serves the SPA for
   `/admin/*` (asset → file, anything else → `index.html` fallback) and the
   JSON API under `/admin/api/*`.

The committed `dist/` keeps plain `go build` working; rebuild after changing
any source in `src/` and commit the new bundle.

## Routes (SPA-relative, under `/admin`)

| Path | Screen |
| --- | --- |
| `/login` | Sign in |
| `/` | Dashboard |
| `/pages`, `/pages?section=<id>` | Pages list (one tree level) |
| `/pages/new` | Add page |
| `/pages/:id` | Edit page (breadcrumbs, sticky action bar) |
| `/snippets/:table`, `/snippets/:table/new`, `/snippets/:table/:id` | Snippets |
| `/media` | Images (upload/delete) |
| `/users` | Users (create/toggle) |
| `/settings` | Settings overview |
| `/settings/sites`, `/settings/sites/new`, `/settings/sites/:id` | Sites |

## Conventions / gotchas

- All API responses are JSON; errors are `{"error": "..."}` with a proper
  status code (401 = not logged in, the router redirects to `/login`).
- Forms are **API-described**: the server sends `fields: FieldView[]` and the
  client renders them generically — adding a page type or snippet field
  requires no frontend change.
- StreamField editing is a raw JSON textarea in v1 (a rich block editor is
  future work).
- Asset URLs are rooted at `/admin/` (`base` in `vite.config.ts`); never hardcode
  absolute paths starting with `/` for assets.
