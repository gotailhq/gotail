<p align="center">
  <br />
  <img alt="GoTail" src="frontend/src/assets/gotail-logo.svg" height="190">
</p>
<p align="center">
    <strong>A content management system for Go.</strong>
    <br />
    Made for both <em>developers</em> who want it fast and <em>editors</em> who need it simple.
</p>
<p align="center">
    <a href="#about">About</a>
    ·
    <a href="#installation">Installation</a>
    ·
    <a href="#usage">Usage</a>
    ·
    <a href="#configuration">Configuration</a>
    ·
    <a href="#development">Development</a>
</p>

<br />
<hr id="about" />
<br />

**Go** is incredible at building APIs and background services, it's fast and easy to deploy, and it has a great standard library. You can do a lot with it, and a lot of people do, but the moment your project is more than just a JSON API, your content is more than just a database table, and your client needs more than just a text area and a "Save" button, you switch to Django, Rails, or WordPress and tell yourself that Go is just not for that.

<b>Well, GoTail is for that.</b> It is a CMS framework just like any of the above: you declare your content as structs, and get an admin for managing them. If you build something simple, you can use templates (.html files w/ {{.Field}} tags) and have it render your pages. If your needs are more complex, those structs are just GORM models under the hood, so you can use them in your own APIs and services. <em>Fun, fast, and Go all the way down.</em>
<br />

## 🔥Features

- **Pages**: where your content lives, tree-structured, with a revision history and publishing workflow.
- **Snippets**: reusable content, something that appears in more than one place. Authors, books, movies, and everything in between.
- **Settings**: site-wide values, like contact details, footer text, and feature flags. Things you would otherwise hardcode.
- **Media library**: images and documents, with file pickers & drag-and-drop uploads. Resize, crop and convert images on the fly, without making a dozen copies yourself (Renditions). No more URL pasting from shady file hosts.
- **Accounts and groups**: sign-in, user management, and permissions.
- **Audit log**: every change in the admin is recorded — content, accounts, groups, sites, settings — with who, when, from where, and whether it succeeded. Sign-ins, failed sign-ins and refused attempts ("tried to publish, was not allowed") are in there too. Passwords are never written. Can be disabled.
- **Signals**: run your own code whenever something changes in the admin: pages get published, snippets created, etc.
- **Sitemap and robots.txt**: are generated automatically, and stay up to date as pages change.
- **Extensible**: your own user, image and document models, your own permissions, your own content blocks.


## ⚙️Installation

Install the CLI, which starts new projects. Go 1.26 or newer is required:

```sh
go install gotail.org/cmd/gotail@latest
```

Then:

```sh
gotail init mysite
cd mysite
go mod tidy
go run .
```

The first start gives you a one-shot setup link. Open it, and create a superuser account, then use it to log in to the admin at [http://localhost:8080/admin/](http://localhost:8080/admin/).

## Usage

Open `main.go` and edit the gotail.Config struct to your liking. Some example:

```go
import (
	"log"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gotail.org"

	"mysite/models"
)

func main() {
	db, err := gorm.Open(sqlite.Open("gotail.db"), &gorm.Config{})
	if err != nil {
		log.Fatal(err)
	}

	app, err := gotail.New(gotail.Config{
		DB:        db,
		SiteName:  "My Site",
		SecretKey: "change-me",
		MediaDir:  "media",
		StaticDir: "static",
		BaseURL:   "",
	})
	if err != nil {
		log.Fatal(err)
	}

	app.RegisterPageType(&models.HomePage{})
	app.RegisterSnippet(&models.Author{})
	app.RegisterSetting(&models.SiteSettings{})

	// migrates what is registered, then wires /admin/*, sitemap.xml, robots.txt and the
	// public site (if at least one page type has a template, otherwise headless).
	app.Setup()

	if err := app.Run("localhost:8080"); err != nil {
		log.Fatal(err)
	}
}
```

Every field of `Config` is listed under [Configuration](#configuration).


### Pages

Pages are the content of your website. A page must embed `page.BasePage` and add the fields it needs. `BasePage` provides common fields such as the title, slug, URL, publish state, SEO fields, and page order.

```go
type HomePage struct {
	page.BasePage `gorm:"embedded"`
	Body          string `json:"body" gorm:"size:2000"`
}

func (p HomePage) ContentType() string          { return "models.HomePage" }
func (p HomePage) TemplatePath() string         { return "templates/home_page.html" }
func (p HomePage) AllowedParentTypes() []string { return nil }
func (p HomePage) AllowedChildTypes() []string  { return nil }
```

Then register each page type before calling `Setup`:

```go
app.RegisterPageType(&models.HomePage{})
app.Setup()
```

### Snippets

Snippets are reusable, multi-row content records that can be edited in the admin and referenced by pages or StreamField blocks. An example:

```go
type Author struct {
	ID   uint    `gorm:"primarykey"`
	Name string  `json:"name" gorm:"size:200;index" label:"Full name" help:"The author's full name."`
	Bio  *string `json:"bio" gorm:"type:text" label:"Biography"`
}

func (Author) TableName() string        { return "authors" }
func (Author) DisplayName() string      { return "Authors" }
func (Author) ListFields() []string     { return []string{"Name"} }
func (Author) SearchFields() []string   { return []string{"Name", "Bio"} }

// EditFields groups the form into panels, in display order. Unlisted fields are
// hidden; with no panels declared, every field is offered flat in struct order.
func (Author) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{{Title: "Author", Fields: []string{"Name", "Bio"}}}
}

func (Author) Defaults() map[string]any {
	return map[string]any{"bio": "A short biography."}
}

func (Author) Meta() snippet.SnippetMeta {
	return snippet.SnippetMeta{Description: "Reusable byline cards"}
}
```

Then `app.RegisterSnippet(&Author{})`, before `Setup`. Only `TableName` and `DisplayName` are required.


### Settings

Settings store values for the whole project, such as contact details or feature flags. Each setting type has only one record (singleton). Example:

```go
type SiteSettings struct {
	ID                uint    `gorm:"primarykey"`
	ContactEmail      string  `json:"contact_email" gorm:"size:255" label:"Contact email"`
	FooterText        *string `json:"footer_text" gorm:"type:text" label:"Footer text"`
	NewsletterEnabled bool    `json:"newsletter_enabled"`
}

func (SiteSettings) TableName() string   { return "site_settings" }
func (SiteSettings) DisplayName() string { return "Site settings" }

// Icon is a path relative to the static directory; Direct=true puts the entry in the
// sidebar instead of nesting it under Settings.
func (SiteSettings) Meta() setting.SettingMeta {
	return setting.SettingMeta{Icon: "settings/site.png", Description: "Site-wide contact details and flags."}
}

func (SiteSettings) Defaults() map[string]any {
	return map[string]any{"newsletter_enabled": true}
}
```

Register with `app.RegisterSetting(&SiteSettings{})`, before `Setup`. `Meta` and `Defaults` are optional.


### Rich text

`richtext.RichText` is a field for formatted text, in pages, snippets and settings. By default the editor offers everything it has, but you can narrow it down for each field:

```go
Body  richtext.RichText `json:"body"`
Story richtext.RichText `json:"story" gotail:"without=table|image"`       // everything but these
Intro richtext.RichText `json:"intro" gotail:"features=bold|italic|link"` // only these
```

In a template it is printed with `{{.Body.HTML}}`.

The features are `h2`, `h3`, `h4`, `bold`, `italic`, `underline`, `strikethrough`, `code`, `superscript`, `subscript`, `link`, `ul`, `ol`, `blockquote`, `code-block`, `image`, `table`, `hr`, `html` for the button that shows the source, and the `key` of every action you add with [`registerRichTextAction`](#admin-extensions).


### StreamField

Some fields are more than just a string or a number. A long-form article might have an image, a blockquote, and a callout in the middle of the text, and you want to let the editor add, remove and reorder those blocks however they like. Streamfield is perfect for that:


```go
type ArticleBody struct{}

func (ArticleBody) Blocks() []streamfield.Block {
	return []streamfield.Block{
		blocks.RichTextBlock{},
		blocks.ImageChooserBlock{}, // any image
		articleCard,                // registered below: any article
		heroImage,                  // registered below: specified formats only
		authorCard,                 // registered below
	}
}

type ArticlePage struct {
	page.BasePage `gorm:"embedded"`
	Body          streamfield.Schema[ArticleBody] `json:"body"`
}

func (p ArticlePage) ContentType() string          { return "models.ArticlePage" }
func (p ArticlePage) TemplatePath() string         { return "templates/article_page.html" }
func (p ArticlePage) AllowedParentTypes() []string { return nil }
func (p ArticlePage) AllowedChildTypes() []string  { return nil }
```

Define your own blocks:

```go
var (
	articleCard = blocks.RegisterPageChooser("page_chooser.article", &ArticlePage{}) // or use blocks.PageChooserBlock{} for all types
	heroImage   = blocks.RegisterImageChooser("image_chooser.raster", "jpeg", "png", "webp") // or use blocks.ImageChooserBlock{} for all formats
	pdfFile     = blocks.RegisterDocumentChooser("document_chooser.pdf", "pdf") // or use blocks.DocumentChooserBlock{} for all formats
	authorRef   = blocks.RegisterSnippetChooser("snippet_ref.author", &Author{})
	shortText   = blocks.RegisterRichTextBlock("rich_text.short", richtext.Only("bold", "link")) // or richtext.Without("table"), or use blocks.RichTextBlock{} for all features

	authorCard = blocks.RegisterStructBlock("struct.author_card",
		blocks.StructField{Name: "name", Block: blocks.CharBlock{}},
		blocks.StructField{Name: "featured", Block: blocks.BooleanBlock{}, Default: true}, // or func() any
	)
)
```

In a template it is printed with `{{.Body.HTML}}`. To give a block HTML of your own, name a template after its type, such as `templates/blocks/struct.author_card.html`:

```html
<p class="author">{{.name}}{{if .featured}} ★{{end}}</p>
```


### Audit log

On by default, every change in the admin is recorded — content, accounts, groups, sites, settings — with who, when, from where, and whether it succeeded. Helpful for debugging, compliance, and security audits.

Read it under **Settings → Audit log**. In an admin route of yours, you can say what the entry is about:

```go
admin.Audit(r, "Published “Home”")
```

`AuditRetentionDays` decides how long entries are kept, `DisableAudit` turns the whole thing off and hides the screen.


### Signals

Signals run your own code when content changes: a page is published, a snippet is saved, an image is uploaded, an account is created. Anything you might need:

```go
// One model: the handler receives that model, so all of its own fields are there.
hooks.BeforeSave(requireSummary, &models.ArticlePage{})

func requireSummary(ctx context.Context, p *models.ArticlePage) error {
	if p.Summary == "" {
		return errors.New("an article needs a summary")
	}
	return nil
}

// Multiple types in one handler: the receiver is `any`, so it can hold both,
// and the model names decide which ones reach it. If you register only pages,
// you can use `p *page.BasePage` instead of `m any`.
hooks.AfterSave(audit, &models.ArticlePage{}, &models.AuthorSnippet{})

func audit(ctx context.Context, m any) error {
	switch v := m.(type) {
	case *models.ArticlePage: ...
	case *models.AuthorSnippet: ...
	}
	return nil
}
```

| hook | what it does |
| --- | --- |
| `BeforeSave` | runs before a model is written. Returning an error refuses the save, and the editor is shown your message. |
| `AfterSave` | runs after a model has been written: a page draft, a snippet, a setting, an image, a document, an account. Creating and updating are the same event. |
| `AfterDelete` | runs after a model has been deleted, with it as it was just before it went. |
| `AfterPublish` | runs after a page goes live. |
| `AfterUnpublish` | runs after a page is taken offline. |
| `AfterMove` | runs after a page's URL changes, by a move or a new slug, with the URL it left behind. |
| `AfterSubmit` | runs after a page is submitted for review. |
| `AfterApprove` | runs after a submitted page is approved, which publishes it. |
| `AfterSendBack` | runs after a submitted page is sent back to its editor. |

Publishing a page that has unsaved edits saves them first, so that publish runs
`BeforeSave`, `AfterSave` and `AfterPublish`.

Saving a page that is already live keeps the changes as a draft. Visitors see them once the page is published.

### Your own permissions

A project can add its own permissions that you can use in your APIs, in cases if you have a custom screen or feature that is not covered by the built-in permissions. Declare the section with rbac.RegisterGroupsSection, then add its permissions to it:

```go
// permissions/permissions.go
var Products = rbac.RegisterGroupsSection("products", "Products",
	"The product catalogue and its publishing screen.")

var (
	PermProductView    = Products.Add("product:view", "See products.")
	PermProductPublish = Products.Add("product:publish", "Publish products.")
)
```

Then check the permission in your code:

```go
account, err := auth.UserOf(r) // who is signed in, or nil
if account != nil && permissions.PermProductPublish.Allows(account.Base()) {
	// publish the product
}
```


### Custom account, image and document models

The three built-in models can all be extended, and the admin will use yours instead: sign-in and user management, the media library and the permission checks all follow the model you pass in.

```go
type Account struct {
	auth.User `gorm:"embedded"`
	JobTitle  string         `json:"job_title" label:"Job title"`
	Timezone  *string        `json:"timezone" gorm:"size:64"`
	Avatar    media.ImageRef `json:"avatar"`
}

func (Account) TableName() string { return "accounts" }

type MediaImage struct {
	media.Image `gorm:"embedded"`
	Credit      *string `json:"credit" label:"Credit"`
	Licence     *string `json:"license" gorm:"size:64"`
}

func (MediaImage) TableName() string { return "media_images" }

type MediaDocument struct {
	media.Document `gorm:"embedded"`
	Category       *string `json:"category"`
	Confidential   bool    `json:"confidential"`
}

func (MediaDocument) TableName() string { return "media_documents" }
```

```go
app, err := gotail.New(gotail.Config{
	AuthUserModel: &models.Account{},
	ImageModel:    &models.MediaImage{},
	DocumentModel: &models.MediaDocument{},
})
```


### Renditions

A rendition is a derived copy of an image — a size, a crop, or a format — made on demand and cached. Ask for one with a filter spec, chaining filters with `|`:

| Filter | Meaning |
|---|---|
| `width-800` | 800px wide, height follows |
| `height-400` | 400px tall, width follows |
| `fill-300x200` | covers the box, cropped to exactly 300×200 |
| `max-800x600` | fits inside the box; never enlarges |
| `format-webp\|jpeg\|png` | convert (jpeg flattens transparency onto white) |
| `quality-70` | jpeg and webp quality (png ignores it) |

In a template you ask the field for it:

```html
{{.Cover.HTML "fill-800x450|format-webp"}}
<div style="background-image: url({{.Cover.URL "width-1600"}})">
```

And in Go:

```go
img, err := app.Media().GetImage(r.Context(), imageID)

url, err := img.Rendition(r.Context(), "fill-300x200|format-webp|quality-70")
// /media/images/renditions/team-photo.fill-300x200.format-webp.quality-70.webp
```

Or several sizes in one call:

```go
urls, err := img.Renditions(r.Context(), "width-400", "width-800", "width-1600")
```

## Configuration

| Field | Meaning | Default |
|---|---|---|
| `SecretKey` | Signing secret for session authentication; changing it ends every session | — |
| `DB` | `*gorm.DB`, the database the app runs on: SQLite or PostgreSQL | SQLite at `gotail.db` |
| `Storage` | `media.StorageBackend`, for uploaded files | `media.LocalBackend` |
| `Search` | `search.SearchBackend`, for indexing and search inside the admin | `search.SimpleBackend` |
| `Cache` | `cache.Cache`, for rendered pages and a few counters | `cache.Memory` |
| `RichText` | `richtext.Backend`, for editing rich text and showing it on the site | `richtext.TiptapBackend` |
| `AdminScripts` | URLs the admin loads on every page | — |
| `AdminStyles` | Style sheet URLs the admin loads | — |
| `MaxUploadSize` | Largest file that can be uploaded, in bytes | 32 MiB (`-1` for no limit) |
| `LoginRateLimitMax` | Failed sign-ins before an account has to wait | `5` |
| `DisableLoginRateLimit` | Never makes an account wait | `false` |
| `SiteName` | Name shown across the admin | `AdminName`, or `GoTail` |
| `AdminName` | Your own name for the admin, in place of "GoTail" | — |
| `AdminLogo` | URL of your own logo for the admin, such as `/static/logo.svg` | — |
| `MediaDir` | Upload directory on disk | `media` |
| `StaticDir` | Project static assets, served at `/static/*` | `static` |
| `Embed` | `fs.FS` with your templates and static folder, packed into the program with `go:embed`; files on disk go first | — |
| `TemplateFuncs` | `template.FuncMap` with functions of your own for the templates | — |
| `Custom` | Anything of your own, such as a mail client, for the methods of your pages and blocks | — |
| `BaseURL` | Public base URL, used for sitemap and robots | — |
| `PreviewURL` | Where your own front end shows a page while it is edited, such as `/preview`; page types with a template don't need it | — |
| `AuditRetentionDays` | How long the audit log is kept | `7` (`-1` keeps everything) |
| `DisableAudit` | Records nothing, hides the screen, answers 404 on the audit API | `false` |
| `DisableRedirects` | Serves no redirects, hides the screen, answers 404 on the redirects API | `false` |
| `RevisionMaxPerObject` | Revisions kept per page or snippet, newest win | `50` (`-1` keeps all) |
| `AuthUserModel` | Your account model, embedding `auth.User` | built-in `gotail_users` |
| `ImageModel` | Your image model, embedding `media.Image` | built-in `gotail_images` |
| `DocumentModel` | Your document model, embedding `media.Document` | built-in `gotail_documents` |
| `Debug` | Prints every request (method, path, status, duration), and informs about what the framework is doing | `false` |



## Admin extensions

The admin loads scripts you give it, so a project — or a library the project imports — can add to the admin without rebuilding it.

A project points at files it serves in static folder:

```go
gotail.Config{
	AdminScripts: []string{"/static/charts.js"},
	AdminStyles:  []string{"/static/charts.css"},
}
```

Or pass bytes directly with:

```go
app.RegisterAdminScript("charts.js", chartsJS)
app.RegisterAdminStyle("charts.css", chartsCSS)
```

Either way the script registers and you have access to `gotailAdmin.` in your JS:

```js
gotailAdmin.registerNavItem({ label: "Reports", to: "/reports", perm: "page:view", render: (el, { api }) => { … } });
gotailAdmin.registerDashboardCard({ title: "Sales", render: (el, { api }) => { … } });
gotailAdmin.registerBlockEditor("struct.chart", { render: (el, { value, onChange }) => { … } });
gotailAdmin.registerFieldEditor("number", { render: (el, { value, onChange, view }) => { … } });
gotailAdmin.registerRichTextEditor({ render: (el, { value, onChange, actions }) => { … } });
gotailAdmin.registerSlot("page.header", (el, { pageId, type, api }) => { … });
gotailAdmin.on("screen", ({ path }) => { … });

gotailAdmin.ready(({ api, hasPerm, navigate, toast, ui }) => { … });
```

`api`, `hasPerm`, `navigate` and `toast` are the ones the admin's own screens use, and `ui.mount(el, element)` renders with the admin's React — a script that brings its own React breaks hooks and context. None of it authorizes anything: the API decides, and `hasPerm` only keeps the UI honest.

Actions can be registered for any screen, in any of three places — the toolbar above a selection (on the Pages screen), a row's own icons, and the action bar of a form. Each screen has its own function — `registerPageAction`, `registerMediaAction`, `registerDocumentAction`, `registerSnippetAction`, `registerRedirectAction`, `registerSiteAction`, `registerGroupAction`, `registerUserAction`, `registerSettingAction` — so a script says which screen it means by the name it calls:

```js
gotailAdmin.registerPageAction({
  key: "export",
  label: "Export",
  description: "Download as JSON.",      // the tooltip, and the menu item's second line
  place: ["toolbar", "row", "form"],     // the selection toolbar, the row's icons, the form's action bar
  perm: "page:view",
  types: ["models.ArticlePage"],
  why: ({ pages }) => "",                // disables the action if any message returned
  when: ({ pages }) => pages.some((p) => p.live),  // hides it completely unless a live page is selected
  confirm: ({ pages }) => `Export ${pages.length} page(s)?`,
  run: async ({ pages, api, toast, refresh, data, save }) => {
    if (save) await save();              // the form's own save, the one Publish uses
    const { results } = await api.post("/ext/charts/export", { ids: pages.map((p) => p.id) });
    return { results };                  // reported per page; the failures stay selected
  },
});
```

`registerBlockAction` and `registerRichTextAction` are the same, but for blocks and rich text editors instead of whole screens.

You can register your own admin APIs with the app, and inherit the admin's session, permission and audit handling:

```go
var chartsView = rbac.RegisterGroupsSection("charts", "Charts", "The sales charts.").
	Add("charts:view", "See the sales charts.")

app.RegisterAdminRoute("charts", chartsView, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	// Mounted at /admin/api/ext/charts/…, which the admin's own client reaches
	// as api.get("/ext/charts/sales").
}))
```


## Development

```sh
go test ./...                                      # everything
go test ./core/streamfield/...                     # one package tree, while working in it
go test ./admin -run TestFormDefaults -v           # one test, verbose
go test ./core/page -run TestValidateSlug -v       # another one
go test ./... -race                                # with the race detector
go test ./... -count=1                             # ignore cached results
```

The tests use SQLite. To run them on PostgreSQL, set `GOTAIL_TEST_POSTGRES` to the URL of a server, such as `postgres://postgres:secret@localhost:5432/postgres`. Each test creates a database of its own there, and removes it.

The admin UI is a React app in `frontend/`. Its compiled bundle in `frontend/dist` is committed and embedded into the Go binary, so it only needs rebuilding when the UI changes:

```sh
cd frontend
npm install
npm run build   # tsc --noEmit && vite build
```

Then compile the server again (`go build`, or restart `go run .`) so the new bundle is embedded.

The admin has tests of its own, next to the code in `src/` and, for the ones that need a real browser, in `e2e/`. The browser tests build and start a small site by themselves, so they need only Go, Node and Chrome:

```sh
cd frontend
npm test                                # the React code
npm run test:browser                    # the admin in a real browser
npm run test:browser -- -g "chooser"    # the browser tests with this in their name
```
