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
    <a href="https://gotail.org">Website</a>
    ·
    <a href="https://gotail.org/start/">Get started</a>
    ·
    <a href="https://gotail.org/tutorial/">Tutorial</a>
    ·
    <a href="https://gotail.org/guides/">Guides</a>
    ·
    <a href="https://gotail.org/reference/">Reference</a>
</p>

<br />
<hr id="about" />
<br />

**Go** is incredible at building APIs and background services, it's fast and easy to deploy, and it has a great standard library. You can do a lot with it, and a lot of people do, but the moment your project is more than just a JSON API, your content is more than just a database table, and your needs are more than just a text area and a "Save" button, you switch to Django, Rails, or WordPress and tell yourself that Go is just not for that.

<b>Well, GoTail is for that.</b> It is a CMS framework just like any of the above: you declare your content as structs, and get an admin for managing them. If you build something simple, you can use templates (.html files w/ {{.Field}} tags) and have it render your pages. If your needs are more complex, those structs are just GORM models under the hood, so you can use them in your own APIs and services. <em>Fun, fast, and Go all the way down.</em>
<br />

## 🔥Features

- **Pages**: where your content lives, tree-structured, with a revision history and publishing workflow.
- **Previews**: see a page the way your visitors will, right next to its form while you are typing. Or copy a link, and show it to somebody who has no account.
- **StreamField**: some fields are more than just a string or a number. Text, images, quotes and blocks of your own, and editors can add, remove and reorder them however they like.
- **Snippets**: reusable content, something that appears in more than one place. Authors, books, movies, and everything in between.
- **Settings**: site-wide values, like contact details, footer text, and feature flags. Things you would otherwise hardcode.
- **Media library**: images and documents, with file pickers & drag-and-drop uploads. Resize, crop and convert images on the fly, without making a dozen copies yourself. Click on what matters in a picture, and it stays in view. No more URL pasting from shady file hosts.
- **Accounts and groups**: sign-in, user management, and permissions. Editors write a page and submit it, moderators check it and publish it or send it back, and viewers just look. If your team works differently, change these groups or make your own, and pick what each of them can do.
- **Several sites**: one program and one admin, for as many addresses as you need.
- **Audit log**: every change in the admin is recorded — content, accounts, groups, sites, settings — with who, when, from where, and whether it succeeded. Sign-ins, failed sign-ins and refused attempts ("tried to publish, was not allowed") are in there too. Passwords are never written. Can be disabled.
- **Signals**: run your own code whenever something changes in the admin: pages get published, snippets created, etc.
- **Sitemap and robots.txt**: are generated automatically, and stay up to date as pages change.
- **Extensible**: your own user, image and document models, your own permissions, your own content blocks, your own buttons and screens in the admin.

The admin, your templates, your styles: all in one binary, no Node required on the server. GoTail works natively with SQLite and PostgreSQL.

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

What comes next is in [Your first site](https://gotail.org/start/first-site/).

## 👀What it looks like

You declare your content as a struct:

```go
type Story struct {
	page.BasePage `gorm:"embedded"`

	Summary  string                        `json:"summary"`
	Author   snippet.Ref[Author]           `json:"author"`
	Cover    media.ImageRef                `json:"cover"`
	Date     time.Time                     `json:"date" gotail:"date"`
	Featured bool                          `json:"featured"`
	Body     streamfield.Schema[StoryBody] `json:"body"`
}
```

And get an admin for managing it:

![The form of a story in the admin, and next to it the story as it looks on a phone.](docs/content/guides/previews/panel.webp)

If you build something simple, a template shows it to your visitors:

```html
{{.Cover.HTML "fill-1600x700|format-webp"}}
<h1>{{.Title}}</h1>
<p>{{.Summary}}</p>
{{.Body.HTML}}
```

If your needs are more complex, it's just a GORM model under the hood, so you can use it in your own APIs and services:

```go
var stories []models.Story
err := db.Where("live").Order("date DESC").Limit(10).Find(&stories).Error
```

## 📖Documentation

Everything else is at [gotail.org](https://gotail.org):

- [**Get started**](https://gotail.org/start/): from an empty folder to a page you have changed yourself.
- [**Tutorial**](https://gotail.org/tutorial/): build a small newspaper, from its first page type until it's online.
- [**Guides**](https://gotail.org/guides/): one task per page, like [forms](https://gotail.org/guides/forms/), [several sites](https://gotail.org/guides/sites/), [an API of your own](https://gotail.org/guides/api/), [the admin without pages](https://gotail.org/guides/without-pages/) or [PostgreSQL](https://gotail.org/guides/postgresql/).
- [**Reference**](https://gotail.org/reference/): every [setting](https://gotail.org/reference/configuration/), [field and struct tag](https://gotail.org/reference/fields-and-tags/), [block](https://gotail.org/reference/blocks/), [signal](https://gotail.org/reference/signals/) and [admin script](https://gotail.org/reference/admin-scripts/).

## 🔧Development

```sh
go test ./...
```

The tests use SQLite. To run them on PostgreSQL, set `GOTAIL_TEST_POSTGRES` to the URL of a server, such as `postgres://postgres:secret@localhost:5432/postgres`. Each test creates a database of its own there, and removes it.

The admin UI is a React app in `frontend/`. Its compiled bundle in `frontend/dist` is committed and embedded into the Go binary, so it only needs rebuilding when the UI changes:

```sh
cd frontend
npm install
npm run build
npm test                # the React code
npm run test:browser    # the admin in a real browser, needs Go and Chrome
```

Then compile the server again (`go build`, or restart `go run .`) so the new bundle is embedded.

The website is made with [Hugo](https://gohugo.io/) from the files in `docs/`. Run `hugo server` there to see your changes.

## License

GoTail is released under the [MIT license](LICENSE).
