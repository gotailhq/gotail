---
title: Fields and tags
description: Which Go type becomes which field in the admin, and the tags that change it.
layout: reference
weight: 3
also: types required optional validation
thing: label
things: [pencil, switch, frame, label, barrel, clipboard]
find:
  label: Find a type or a tag
  like: date, optional, picture
---

Which Go type becomes which field in the admin, and the tags that change it. This is the same for page types, snippets, settings, and your own account, image and document models.

## Text

### string

A line of text. It has to be filled in.

### *string

A line of text that may stay empty. A pointer makes any field optional, unless its `gorm` tag says `not null`.

### richtext.RichText

A text editor with headings, lists, links, pictures and tables. It has to be filled in; a `*richtext.RichText` may stay empty. In a template: `{{.Body.HTML}}`.

## Numbers, switches, dates

### int, uint, float64

A number, of any size that Go has. What does not fit the type is refused.

### bool

A switch.

### time.Time

A date and a time, in the time zone of the server. It has to be filled in, unless the column has a `default:`; a `*time.Time` may stay empty. What GORM sets by itself, with `autoCreateTime` or `autoUpdateTime`, is not in the form. With `gotail:"date"` it is only a day, with `gotail:"time"` only a time of day.

## Pictures and other content

### media.ImageRef

A picture from the library, or none. In a template: `{{.Cover.HTML}}`, in another size `{{.Cover.HTML "fill-800x450"}}`, only the address `{{.Cover.URL "width-1200"}}`, and the record itself `{{.Cover.Get.AltText}}`.

### media.DocumentRef

A document from the library. `{{.Menu.HTML}}` is a link to it, and `{{.Menu.Get.URL}}` only the address.

### snippet.Ref[Author]

One entry of a snippet type of yours. `{{.Author.Get.Name}}` prints one of its fields.

### streamfield.Schema[StoryBody]

A list of blocks that editors put together. In a template: `{{.Body.HTML}}`. Which blocks it offers is up to `StoryBody`; all of them are in [Blocks](blocks.md).

## Tags

### label

`label:"Phone number"`

The name of the field in the admin.

Default: the Go name in words, so `PhoneNumber` is "Phone Number"

### help

`help:"With the country code."`

A line of help below the field.

### json

`json:"phone_number"`

The name of the field in the admin's API. It is also a name you can use in `EditFields` and `Defaults`.

### date, time

`gotail:"date"`

For a `time.Time`: only a day, or with `gotail:"time"` only a time of day.

### min, max, step

`gotail:"min=1,max=5,step=0.5"`

The limits of a number. `step` is only for the arrows beside it.

### features, without

`gotail:"features=bold|link"`

What the editor of a rich text offers: only these, or with `gotail:"without=table|image"` everything but these. The names are `h2`, `h3`, `h4`, `bold`, `italic`, `underline`, `strikethrough`, `code`, `superscript`, `subscript`, `link`, `ul`, `ol`, `blockquote`, `code-block`, `image`, `table`, `hr` and `html`, and the `key` of every button you [add yourself](admin-scripts.md).

## GORM's tags

### type:text

`gorm:"type:text"`

A box with several lines in place of a single one.

### size

`gorm:"size:200"`

The most characters that a text may have. The admin counts along.

### uniqueIndex

`gorm:"uniqueIndex"`

No two may have the same value. In a page type use it for a `*string`, because a new page starts without a value.

### -

`gorm:"-"`

Not stored, and not in the form.

## The form

### EditFields

`EditFields() []page.FieldGroup`

A method of your type that arranges the fields in panels:

```go {file="models/story.go" at="at the end"}
func (Story) EditFields() []page.FieldGroup {
	return []page.FieldGroup{
		{Title: "Story", Fields: []string{"title", "summary", "body"}},
		{Title: "Around it", Fields: []string{"cover", "date", "author"}},
	}
}
```

What it does not list is hidden. The title and every field that has to be filled in must be there, or the program stops at the start and says which one is missing. Snippets have the same with `snippet.FieldGroup`.

### PromoteFields

`PromoteFields() []page.FieldGroup`

The same for the tab **Promote** of a page, where the slug and the fields for search engines are.

### Defaults

`Defaults() map[string]any`

What a new snippet, or a setting that nobody has saved yet, starts with.

### DisplayName

`DisplayName() string`

What the type is called in the admin.

Default: for a page type its name in words, so `HomePage` is "Home page"
