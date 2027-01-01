---
title: Change things later
description: Rename a field, give it another type, turn stories into events, and keep old addresses alive.
meta:
  title: Change a Go struct that already has content
  description: "What happens to your pages when a struct changes: new, renamed and removed fields, another type, and redirects for addresses that have moved."
weight: 14
also: migration migrate rename field column type schema change remove delete redirect redirects old address moved slug split convert
thing: signpost
things: [paper, label, folder, braces, block, clipboard, signpost]
---

Your site has content, and now you want to change a struct. When your program starts, GoTail adds new fields to the database. It never deletes anything by itself.

## Add a field

Old stories have the new field, too, and there it is empty. Stories that are online stay online, even if the field is required. Whoever publishes one of them next is asked to fill it in.

## Rename a field

Change the name, in your templates as well, and say what it was before:

```go
Teaser string `json:"teaser" gotail:"was=summary"`
```

At the next start GoTail renames the field in the database, in drafts, in old versions and in the trash bin. All content stays. Keep `was=summary` until your server has started with it as well. If your computer and your server share one database, put the new version online right after that, because the old one cannot read the field any more.

If the new field already has content, GoTail does not rename it. In that case, move that content to the old column, drop the new one, and start again:

```sql
DROP VIEW IF EXISTS page_models_story;
UPDATE models_story SET summary = teaser WHERE teaser <> '';
ALTER TABLE models_story DROP COLUMN teaser;
```

If you go back to an older version of your program, its field will be empty. Give it `was=teaser` then.

## Remove a field

Delete the line, and take the field out of your templates. The content stays in the database, and it is back when you put the line back. If the field has `gorm:"not null"`, remove its column as well. Otherwise no new page can be saved.

Before you delete the [`DeletedAt`](../reference/fields-and-tags.md#gormdeletedat) of a snippet, empty the trash bin. Without that field, all entries that are still in there would be on your site again.

To delete the content as well, remove its column. The view of the page type uses it, so that goes first, and GoTail makes it again at the next start:

```sql
DROP VIEW IF EXISTS page_models_story;
ALTER TABLE models_story DROP COLUMN teaser;
```

## Give a field another type

A text can become a [rich text](../reference/fields-and-tags.md#richtextrichtext), and both can become [blocks](../tutorial/blocks/index.md#use-them-in-the-story). The text is the first block then.

One value can become a list, so that a story has several authors. The author from before is the first of them:

```go
Authors []snippet.Ref[Author] `json:"authors" gotail:"was=author"`
```

When a date gets a time, it begins at midnight. The other way round the day stays, and the time is gone.

Any other type has to fit what is stored. When "Saturday at eight" is in a field that is a `time.Time` now, the program does not start, and says so. The database stays as it was, so the version from before still runs. Give the field a new column, and it begins empty:

```go
Starts *time.Time `json:"starts" gorm:"column:starts_at"`
```

You can fill the new column from the old one. Do that below `app.Setup()`, start the program once, and take the lines out again:

```go
app.DB().Table("models_story").
	Where("price IS NULL AND price_cents IS NOT NULL").
	Update("price", gorm.Expr("price_cents / 100.0"))
```

## Rename a type

The struct and its package may get any name. Only the [ContentType](../reference/page-types.md#contenttype) of a page type and the `TableName` of a snippet have to stay the same. What the admin shows comes from [DisplayName](../reference/fields-and-tags.md#displayname).

What becomes of old blocks is in [Rename or remove a block](blocks.md#rename-or-remove-a-block).

## Turn stories into events

You have a new page type for events, and some of your stories should become one. Register the type, start the program once, stop it, and [make a backup](../tutorial/online/index.md#keep-it-safe). The fields of a page type are in a table with the name of its `ContentType`, so those of `models.Story` are in `models_story`. This is for the pages 12 and 15:

```sql
INSERT INTO models_event (base_id, summary, cover, body)
  SELECT base_id, summary, cover, body
  FROM models_story WHERE base_id IN (12, 15);
DELETE FROM models_story WHERE base_id IN (12, 15);
UPDATE gotail_pages SET content_type = 'models.Event'
  WHERE id IN (12, 15);
UPDATE gotail_revisions SET content_type = 'models.Event'
  WHERE content_type = 'models.Story' AND object_id IN (12, 15);
```

They are the same pages as before, so their addresses, their history and all links to them stay. The search notices the change when the program starts again. A search backend of your own does not, so call `app.Search().Rebuild(ctx)` for that.

## Keep old addresses

When a page moves or gets another slug, its old address no longer works. An editor can make a redirect for it under **Settings**. Your program can also make all of them, with a [signal](../reference/signals.md#aftermove):

```go {file="addresses.go"}
package main

import (
	"context"
	"errors"
	"net/url"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
)

func keepAddresses(app *gotail.App) {
	hooks.AfterMove(func(
		ctx context.Context, p *page.BasePage, from, to string,
	) error {
		if from == "" {
			return nil // it was not online anywhere
		}
		old, err := url.Parse(from)
		if err != nil {
			return err
		}
		db := app.DB().WithContext(ctx)
		var site page.Site
		err = db.Where("hostname = ? OR is_default_site", old.Hostname()).
			Order("is_default_site").First(&site).Error
		if err != nil {
			return err
		}
		var moved []page.BasePage
		err = db.Scopes(p.Below).Find(&moved).Error
		if err != nil {
			return err
		}
		for _, m := range append(moved, *p) {
			if !m.Live {
				continue
			}
			lead := redirect.Redirect{SiteID: site.ID, PageID: &m.ID}
			lead.OldPath = from + page.RelativeURL(p.Path, m.Path)
			err := db.Create(&lead).Error
			if err != nil && !errors.Is(err, redirect.ErrExists) {
				return err
			}
		}
		return nil
	})
}
```

```go {file="main.go" at="above // Setup creates"}
	keepAddresses(app)

```

The signal comes once, for the page that somebody has moved, and `Below` finds the pages below it. `RelativeURL` is the way from one to the other. With [several sites](sites.md), `from` is a whole address, and its name says which site the page has left. If no site has that name, it is the default one. A redirect leads to its page, wherever that goes next. If a new page gets an old address, visitors see the new page.

A document that is gone can have a redirect as well: its old path is that of the file, such as `/media/documents/menu.pdf`.
