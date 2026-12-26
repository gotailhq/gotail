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

For the database, a field with a new name is a new field, and it is empty. To keep the old texts, say what the field is called there:

```go
Teaser string `json:"summary" gorm:"column:summary"`
```

`column` is the name in the database, and `json` the one in old versions of a page. The admin shows the new name.

## Remove a field

Delete the line. The content stays in the database, and it is back when you put the line back.

To delete the content as well, remove its column. The view of the page type uses it, so that goes first, and GoTail makes it again at the next start:

```sql
DROP VIEW IF EXISTS page_models_story;
ALTER TABLE models_story DROP COLUMN teaser;
```

## Give a field another type

A text can become a [rich text](../reference/fields-and-tags.md#richtextrichtext), and both can become [blocks](../tutorial/blocks/index.md#use-them-in-the-story). The text is the first block then.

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

The struct and its package may get any name. Only [ContentType](../reference/page-types.md#contenttype) has to stay the same. What the admin shows comes from [DisplayName](../reference/fields-and-tags.md#displayname).

A block has a name of its own, and there is [a way to change it](blocks.md#change-a-block-that-is-in-use).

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

They are the same pages as before, so their addresses, their history and all links to them stay. Only the search has to read them again: call `app.Search().Rebuild(context.Background())` once, below `app.Setup()`.

## Keep old addresses

When a page moves or gets another slug, its old address no longer works. An editor can make a redirect for it under **Settings**. Your program can also make all of them, with a [signal](../reference/signals.md#aftermove):

```go {file="addresses.go"}
package main

import (
	"context"
	"errors"
	"strings"

	"gotail.org"
	"gotail.org/core/hooks"
	"gotail.org/core/page"
	"gotail.org/core/redirect"
)

func keepAddresses(app *gotail.App) {
	hooks.AfterMove(func(
		ctx context.Context, p *page.BasePage, from, to string,
	) error {
		moved, err := app.Pages().GetDescendants(ctx, p)
		if err != nil {
			return err
		}
		for _, m := range append(moved, *p) {
			if !m.Live {
				continue
			}
			lead := &redirect.Redirect{SiteID: p.Site().ID, PageID: &m.ID}
			lead.OldPath = from + strings.TrimPrefix(m.URL(), to)
			err := app.Redirects().Create(ctx, lead)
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

The signal comes once, for the page that somebody has moved, and `GetDescendants` finds the pages below it. A redirect leads to its page, wherever that goes next. If a new page gets an old address, visitors see the new page.
