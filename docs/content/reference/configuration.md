---
title: Configuration
description: Every setting of gotail.Config, and what it does.
meta:
  title: "Configuration: all settings of gotail.Config"
  description: "Every setting with its type and default: database, templates, uploads, sign-in, history, cache and more. Switch some on and copy the code."
layout: reference
weight: 1
thing: cog
things: [radish, folder, paint, puzzle, key, braces]
find:
  label: Find a setting
  like: upload, logo, history
# The switches: what stands in the code when one is on.
config:
  - { name: SecretKey, value: 'os.Getenv("SECRET_KEY")', on: true, required: true }
  - { name: DB, value: db, on: true }
  - { name: SiteName, value: '"The Harbour Post"', on: true }
  - { name: BaseURL, value: '"https://harbour.example"' }
  - { name: PreviewURL, value: '"/preview"' }
  - { name: Debug, value: "true" }
  - { name: Logger, value: logger }
  - { name: DisableUpdateCheck, value: "true" }
  - { name: MediaDir, value: '"media"' }
  - { name: StaticDir, value: '"static"' }
  - { name: Embed, value: files }
  - { name: TemplateFuncs, value: funcs }
  - { name: Custom, value: tools }
  - { name: MaxUploadSize, value: 64 << 20 }
  - { name: AdminName, value: '"Harbour Desk"' }
  - { name: AdminLogo, value: '"/static/logo.svg"', on: true }
  - { name: AdminStyles, value: styles }
  - { name: AdminScripts, value: scripts }
  - { name: AuthUserModel, value: "&Account{}" }
  - { name: ImageModel, value: "&Image{}" }
  - { name: DocumentModel, value: "&Document{}" }
  - { name: Storage, value: storage }
  - { name: Cache, value: cache }
  - { name: Search, value: search }
  - { name: RichText, value: editor }
  - { name: LoginRateLimitMax, value: "10" }
  - { name: DisableLoginRateLimit, value: "true" }
  - { name: RevisionMaxPerObject, value: "100" }
  - { name: AuditRetentionDays, value: "30" }
  - { name: DisableAudit, value: "true" }
  - { name: TrashRetentionDays, value: "90" }
  - { name: DisableTrash, value: "true" }
  - { name: DisableRedirects, value: "true" }
---

Every setting of `gotail.Config`, and what it does.

## The basics

### SecretKey

`string, required`

Signs the sessions, so it has to be a text that nobody knows and nobody can guess. Never invent one: `gotail secret` prints a long random one, and so does `openssl rand -base64 48`. Then keep it [out of your code](../tutorial/online/index.md#two-values-from-outside).

A new key signs everybody out, and nothing else is lost.

### DB

`*gorm.DB`

The database, SQLite or PostgreSQL. If it has tables of your own already, [make a backup first](../guides/without-pages/index.md#use-the-database-that-you-have). To try something out it can live in memory, and it is empty again after every restart: `gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})`.

GoTail creates a new SQLite database in WAL mode. Saving takes half the time with it, and nobody waits while somebody else saves. SQLite keeps two more files beside `gotail.db` while your program runs, so [make your backups](../tutorial/online/index.md#keep-it-safe) with `sqlite3`, or stop the program first.

If your database is older than v0.1.3, put this line below `gorm.Open` to switch it. SQLite remembers it, so once is enough:

```go
db.Exec("PRAGMA journal_mode = WAL")
```

Default: SQLite in `gotail.db`

### SiteName

`string`

The name shown across the admin.

Default: `AdminName`, or else `"GoTail"`

### BaseURL

`string`

The public address of the site, such as `https://harbour.example`, without a path. `AbsoluteURL()`, the sitemap and `robots.txt` are built from it, and a project with several sites needs it. With `https://` the sign-in works over HTTPS only, and browsers are told for a year to use nothing but HTTPS for this name and every name below it.

### PreviewURL

`string`

Where a front end of your own shows a page while somebody writes it: a path on the site of the page, such as `/preview`, or the whole address when it has another one. It is for page types without a template. The others need nothing for it: [Previews](../guides/previews/index.md).

### Debug

`bool`

Prints every request, and tells what GoTail is doing.

### Logger

`*slog.Logger`

Gets everything that GoTail writes to the log, such as why a page could not be shown. Its own level decides what is kept. The requests that `Debug` prints are not part of it.

Default: `slog.Default()`, with warnings and errors only unless `Debug` is on

### DisableUpdateCheck

`bool`

Does not look for a newer GoTail. Otherwise your program asks `proxy.golang.org`, the server that `go get` uses, once a day, and superusers see on the dashboard when there is a newer version. The request says nothing about your site.

## Files and templates

### MediaDir

`string`

Where uploads are stored.

Default: `"media"`

### StaticDir

`string`

Your own files, served at `/static/`.

Default: `"static"`

### Embed

`fs.FS`

Your templates and your static folder, packed into the binary with `go:embed`. If a folder is on the disk as well when the program starts, its files go first, so an edit shows at once. On a server you need only the binary, and GoTail does not look at the disk for them.

Default: read from the disk

### TemplateFuncs

`template.FuncMap`

Functions of your own that every template can call. With `"upper": strings.ToUpper` in it, `{{upper .Title}}` prints a title in capitals. What belongs to one type of page, such as a list of the newest stories, is better off in its [GetContext](../guides/request.md).

### Custom

`any`

Whatever your own code needs, such as a mail client. The `request` gives it back in every method: [Something of your own](../guides/request.md#something-of-your-own).

### MaxUploadSize

`int64`

The largest file that can be uploaded, in bytes. `-1` for no limit.

Default: 32 MiB

## Your own look

### AdminName

`string`

Your name for the admin in place of "GoTail".

### AdminLogo

`string`

The address of your logo, such as `/static/logo.svg`.

### AdminStyles

`[]string`

The addresses of style sheets that the admin loads after its own.

### AdminScripts

`[]string`

The addresses of scripts that the admin loads. What they can do is in [Admin scripts](admin-scripts.md).

## Your own parts

### AuthUserModel

`auth.UserModel`

Your own type for accounts: a struct that embeds `auth.User` and has more fields. [Extend users, images and documents](../guides/users-and-files/index.md) shows how.

Default: `auth.User`

### ImageModel

`media.ImageModel`

The same for [pictures](../guides/users-and-files/index.md#say-who-took-a-picture), with `media.Image`.

Default: `media.Image`

### DocumentModel

`media.DocumentModel`

The same for [documents](../guides/users-and-files/index.md#the-same-for-documents), with `media.Document`.

Default: `media.Document`

### Storage

`media.StorageBackend`

Keeps uploads somewhere else. `URL` returns `/media/` and the path if GoTail serves the file, or else its whole address. With a whole address, old links to a file that was replaced lead nowhere, because nobody asks GoTail for them. If there is a file at the path already, `Save` can return `fs.ErrExist`, and GoTail takes another path. When `Get` fails, GoTail asks `Exists`: visitors get a 404 if the file is not there, and a 503 if the storage does not answer. Deleted files are below `trash/`, which should not be public. When you move to another storage, copy every file with the path that it has in `media`.

Default: files on disk

### Cache

`cache.Cache`

Keeps finished pages and a few counters. Several servers can share one.

Default: `cache.Memory`

### Search

`search.SearchBackend`

Finds things in the admin, and on a search page of yours.

Default: `search.SimpleBackend`

### RichText

`richtext.Backend`

The text editor, and what the site shows for its texts.

Default: `richtext.TiptapBackend`

## Sign-in and history

### LoginRateLimitMax

`int`

Failed attempts before an account has to wait.

Default: `5`

### DisableLoginRateLimit

`bool`

Never makes anybody wait.

### RevisionMaxPerObject

`int`

How many versions of a page or a snippet are kept, at least 2. `-1` keeps all.

Default: `50`

### AuditRetentionDays

`int`

How long the audit log is kept, in days. `-1` keeps everything.

Default: `7`

### DisableAudit

`bool`

Records nothing and hides the screen.

### TrashRetentionDays

`int`

How long the trash bin keeps what was deleted, in days. Then it is gone for good, with its files and its history. `-1` keeps it until somebody empties the trash bin. When somebody replaces the file of a picture or a document, the old one is kept just as long.

Default: `30`

### DisableTrash

`bool`

There is no trash bin: what somebody deletes is gone right away, and so is a file that somebody replaces. What is in it already goes when its time is over.

A project without pages has no trash bin either, unless one of its snippets has a [`DeletedAt`](fields-and-tags.md#gormdeletedat).

### DisableRedirects

`bool`

Serves no redirects and hides their screen. GoTail makes none by itself: [Keep old addresses](../guides/changes.md#keep-old-addresses).

## Example

What you have switched on, as code for your `main.go`.
