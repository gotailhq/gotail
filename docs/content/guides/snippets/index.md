---
title: Snippets
description: "Everything that is no page: authors, categories, orders."
meta:
  title: "Snippets: lists, filters and forms in Go"
  description: "A snippet is a Go struct that editors look after in the admin. Show it on pages, and give its list columns, names, filters and an icon."
weight: 2
also: snippet registersnippet author category tag product order reusable relation reference list columns listfields filter filters list_filter name title string __str__ search sidebar icon direct meta form panels editfields defaults templatepath trash bin history
thing: badge
things: [badge, browser, clipboard, switch, pencil, label, buoy, braces]
---

Pages are what visitors open. Snippets are everything else: the author below a story, the category above it, the order that came in last night. Describe one in Go, and the admin has a list and a form for it.

## Make one

A snippet is a struct with an `ID` and two methods. `TableName` is its table in the database, and `DisplayName` is what editors read:

```go {file="models/author.go"}
package models

import (
	"gorm.io/gorm"

	"gotail.org/core/media"
	"gotail.org/core/snippet"
)

type Author struct {
	ID       uint            `gorm:"primarykey"`
	Name     string          `json:"name"`
	Desk     Desk            `json:"desk"`
	Bio      *string         `json:"bio"`
	Portrait *media.ImageRef `json:"portrait"`

	DeletedAt gorm.DeletedAt `json:"-"`
}

func (Author) TableName() string   { return "authors" }
func (Author) DisplayName() string { return "Authors" }

type Desk string

func (Desk) Choices() []Desk {
	return []Desk{"News", "Harbour", "Culture"}
}
```

One line in `main.go` tells GoTail about it: `app.RegisterSnippet(&models.Author{})`.

`Desk` is new since the tutorial. It is a type with [`Choices`](../../reference/fields-and-tags.md#a-type-with-choices), so an editor picks one of the three. Everything else that a field can be is in [Fields and struct tags](../../reference/fields-and-tags.md), and an entry can have [blocks](../blocks.md), too.

If there is only one of something, such as the opening hours, make it a [setting](../code.md#keep-one-of-a-kind) instead.

## Show it on pages

A page or a block refers to an author with a field, and to several of them with a list:

```go
Author  snippet.Ref[Author]   `json:"author"`
Authors []snippet.Ref[Author] `json:"authors"`
```

In a template, `Get` is the author with all of the fields:

```go-html-template
{{with .Author.Get.Name}}<p>By {{.}}</p>{{end}}
<p>With {{range .Authors}}{{.Get.Name}} {{end}}</p>
```

If authors look the same everywhere, give them a template of their own. Then `{{.Author.HTML}}` is all that a page needs:

```go {file="models/author.go" at="at the end"}
func (Author) TemplatePath() string {
	return "templates/author.html"
}
```

```go-html-template {file="templates/author.html"}
<div class="author">
{{.Portrait.HTML "fill-128x128"}}
<p><strong>{{.Name}}</strong>{{with .Bio}}<br>{{.}}{{end}}</p>
</div>
```

A snippet has no draft. What an editor saves is online at once, on every page that shows it.

## Shape the list

`ListFields` names the columns. Without it there is only one, with the first text of an entry:

```go {file="models/author.go" at="at the end"}
func (Author) ListFields() []string {
	return []string{"Name", "Desk"}
}
```

The first column is also what an entry is called in the rest of the admin, such as in choosers, in the search and in the trash bin. If that doesn't tell two of them apart, Go's own `String` can say more:

```go {file="models/author.go" at="at the end"}
func (a Author) String() string {
	return a.Name + ", " + string(a.Desk)
}
```

Whoever chooses an author now reads "Ada Marsh, Harbour". Use only fields of the author itself there, because lists and choosers call `String` for every entry.

The search above the list looks at all texts of an entry, also at those without a column. Names come first. If it should skip a field, give that the tag [`nosearch`](../../reference/fields-and-tags.md#nosearch).

## Add filters

In a long list, editors often want to see only some of the entries:

```go {file="models/author.go" at="at the end"}
func (Author) Filters() []snippet.Filter {
	return []snippet.Filter{
		{Field: "Desk"},
		{Name: "Without a portrait", Where: WithoutPortrait},
	}
}

func WithoutPortrait(db *gorm.DB) *gorm.DB {
	return db.Where("portrait IS NULL")
}
```

![The list of authors. The filters are open, and only those of the harbour desk are left.](filters.webp)

A filter for a field offers what fits its type:

| Field | What an editor chooses |
|---|---|
| A type with `Choices` | One or several of them |
| `bool` | Yes or no |
| `time.Time` | The days from and to |
| A reference, such as `snippet.Ref[Author]` | One entry, in the same chooser as in a form |

A filter with a `Where` is a switch. Its function is a scope of GORM, so your own code can use it as well: `db.Scopes(models.WithoutPortrait).Find(&authors)`.

GoTail tries each of them when your program starts. If there is a mistake in one, such as a column that doesn't exist, the program stops and says which filter it is. So if a filter asks a table of your own, call `db.AutoMigrate` for that before `app.Setup()`.

The address of the list has what is chosen, so editors can bookmark it or send it to each other.

## Shape the form

`EditFields` arranges the form in panels, and `Defaults` is what a new entry starts with:

```go {file="models/author.go" at="at the end"}
func (Author) EditFields() []snippet.FieldGroup {
	return []snippet.FieldGroup{
		{Title: "Who it is", Fields: []string{"Name", "Desk"}},
		{Title: "On the site", Fields: []string{"Bio", "Portrait"}},
	}
}

func (Author) Defaults() map[string]any {
	return map[string]any{"Desk": "News"}
}
```

![The form of an author, in two panels. Below it are the pages that show her.](form.webp)

What `EditFields` does not list is hidden. A field that has to be filled in must be there, or the program stops at the start and says which one is missing. What editors read at a field is up to its tags [`label`](../../reference/fields-and-tags.md#label) and [`help`](../../reference/fields-and-tags.md#help).

## Put it into the sidebar

`Direct` gives a type an entry of its own in the sidebar. The others share the entry **Snippets**, which disappears when all of them are direct:

```go {file="models/author.go" at="at the end"}
func (Author) Meta() snippet.SnippetMeta {
	return snippet.SnippetMeta{
		Direct:      true,
		Icon:        "icons/person.svg",
		Description: "Who writes for the Harbour Post.",
	}
}
```

- They stand in the order in which you register them.
- `Icon` is an SVG or a PNG in your `static` folder: `icons/person.svg` is `static/icons/person.svg`. The sidebar is always dark, so take a light gray such as `#a1a1aa`.
- `Description` is the line below the title of the list.

This is the icon for the authors:

[person.svg](person.svg)

## Delete one, and get it back

`DeletedAt` gives a type a trash bin. What somebody deletes stays there for [30 days](../../reference/configuration.md#trashretentiondays), and can come back. Without this field, it is gone right away.

Before anything is deleted, the admin says which pages show it. Below the form, **Used on** lists them all the time. While an author is in the trash bin, their stories stay online without them: `{{.Author.HTML}}` shows nothing, and the `with` from above leaves out the rest.

**History** has every version that somebody has saved. An editor can compare them, and bring an old one back.

## Use it in Go

An author is a row like any other, so GORM reads, creates and changes it:

```go
var authors []models.Author
err := db.Where("desk = ?", "Harbour").Find(&authors).Error

ada := models.Author{Name: "Ada Marsh", Desk: "Harbour"}
err = db.Create(&ada).Error
```

Visitors see that at once, and your [signals](../../reference/signals.md) are called, as if an editor had done it. This finds all stories by Ada:

```go
var stories []models.Story
err := db.Where("live").Where("author", ada).Find(&stories).Error
```

More about that is in [Your content in Go](../code.md), and about JSON for an app in [An API of your own](../api.md).
